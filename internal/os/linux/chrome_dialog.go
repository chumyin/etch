//go:build linux && !android && (amd64 || arm64)

package linux

import (
	"image"
	"slices"

	wlxdg "ekesti.dev/wlx/proto/xdg"

	"ekesti.dev/etch/internal/os/driver"
)

const (
	msgBoxMinWidth         = 440
	msgBoxMinHeight        = 148
	msgBoxMaxHeight        = 640
	msgBoxMinClampedHeight = 320
	msgBoxScreenMarginY    = 120
	msgBoxPadX             = 24
	msgBoxPadTop           = 24
	msgBoxDetailGap        = 10
	msgBoxCheckRowH        = 36
	msgBoxFooterReserve    = 70
	msgBoxFooterPadTop     = 10
	msgBoxCheckPadTop      = 8
	msgBoxBtnHeight        = 32
	msgBoxBtnMinWidth      = 80
	msgBoxBtnPadX          = 30
	msgBoxBtnGap           = 10
	msgBoxBtnRightPad      = 20
	msgBoxBtnBottomOff     = 48
	msgBoxCornerRadius     = 6
	msgBoxCheckSize        = 16
	msgBoxCheckRadius      = 4
	msgBoxCheckTopPad      = 4
	msgBoxCheckLabelX      = 24
	msgBoxCheckAboveTop    = 34
	msgBoxCheckAboveBot    = 10
)

type msgBoxButton struct {
	idx         int
	label       string
	labelW      int
	x, y, w, h  int
	isDefault   bool
	destructive bool
}

func (btn msgBoxButton) contains(x, y int) bool {
	return x >= btn.x && x < btn.x+btn.w && y >= btn.y && y < btn.y+btn.h
}

type messageBox struct {
	b          *Backend
	parent     *window
	layer      chromeLayer
	opts       *driver.MessageBoxOptions
	xdgTop     wlxdg.Toplevel
	decoration wlxdg.ToplevelDecorationV1

	width        int
	height       int
	scale        float64
	msgText      string
	msgLines     []string
	msgH         int
	detailText   string
	detailLines  []string
	detailH      int
	buttons      []msgBoxButton // right-to-left display order
	hoverBtn     int
	pressedBtn   int
	pressedCheck bool
	focusIdx     int // -1 = none; if checkbox present, 0 = checkbox, 1..N = buttons left-to-right; else 0..N-1
	checkRect    image.Rectangle
	checked      bool
	done         bool
	response     int
	dark         bool
}

func (b *Backend) showMessageBox(parent driver.Window, opts *driver.MessageBoxOptions, cb func(driver.MessageBoxResult, error)) {
	if opts == nil {
		cb(driver.MessageBoxResult{}, nil)
		return
	}
	cancelRes := driver.MessageBoxResult{Response: opts.CancelID, CheckboxChecked: opts.CheckboxChecked}
	if b.wl.Compositor.IsZero() || b.wl.XdgWmBase.IsZero() || b.wl.Shm.IsZero() {
		cb(cancelRes, driver.ErrUnsupported)
		return
	}

	buttons := opts.Buttons
	if len(buttons) == 0 {
		buttons = []string{"OK"}
	}
	pw, _ := parent.(*window)
	mb := &messageBox{
		b:          b,
		parent:     pw,
		opts:       opts,
		width:      msgBoxMinWidth,
		scale:      chromeScaleFor(b, pw),
		hoverBtn:   -1,
		pressedBtn: -1,
		focusIdx:   -1,
		checked:    opts.CheckboxChecked,
		response:   opts.CancelID,
		dark:       theme{b}.IsDark(),
	}
	mb.layout(buttons)

	if err := mb.initToplevel(opts.Title); err != nil {
		cb(cancelRes, err)
		return
	}

	prevModal := b.activeModal
	b.activeModal = mb
	b.runChromeLoop(&mb.done)
	b.activeModal = prevModal
	mb.destroy()

	cb(driver.MessageBoxResult{Response: mb.response, CheckboxChecked: mb.checked}, nil)
}

func (mb *messageBox) layout(btnLabels []string) {
	// Build buttons in right-to-left display order and ensure dialog holds all of them.
	mb.buttons = make([]msgBoxButton, 0, len(btnLabels))
	totalBtnW := 2 * msgBoxPadX
	for i := len(btnLabels) - 1; i >= 0; i-- {
		lw := measureChromeLine(btnLabels[i], false)
		bw := max(lw+msgBoxBtnPadX, msgBoxBtnMinWidth)
		mb.buttons = append(mb.buttons, msgBoxButton{
			idx:         i,
			label:       btnLabels[i],
			labelW:      lw,
			w:           bw,
			h:           msgBoxBtnHeight,
			isDefault:   i == mb.opts.DefaultID,
			destructive: slices.Contains(mb.opts.DestructiveIDs, i),
		})
		totalBtnW += bw
		if i > 0 {
			totalBtnW += msgBoxBtnGap
		}
	}
	mb.width = max(mb.width, totalBtnW)

	mb.msgText = mb.opts.Message
	if mb.msgText == "" {
		mb.msgText = mb.opts.Title
	}
	mb.detailText = mb.opts.Detail
	mb.measureBody()

	contentH := msgBoxPadTop + mb.msgH
	if mb.detailH > 0 {
		contentH += msgBoxDetailGap + mb.detailH
	}
	if mb.hasCheckbox() {
		contentH += msgBoxCheckRowH
	}
	maxH := msgBoxMaxHeight
	if mb.b.outputs != nil {
		for _, out := range mb.b.outputs.List() {
			_, _, _, h := out.LogicalBounds()
			if h > 0 {
				maxH = min(maxH, max(h-msgBoxScreenMarginY, msgBoxMinClampedHeight))
			}
		}
	}
	mb.height = min(max(msgBoxMinHeight, contentH+msgBoxFooterReserve), maxH)
	mb.layoutFooter()

	defIdx := mb.opts.DefaultID
	if defIdx < 0 || defIdx >= len(btnLabels) {
		defIdx = 0
	}
	mb.focusIdx = defIdx + mb.checkOffset()
}

func (mb *messageBox) measureBody() {
	textMaxW := mb.width - 2*msgBoxPadX
	mb.msgLines, _, mb.msgH = wrapAndMeasureChromeText(mb.msgText, textMaxW, false)
	mb.msgH = max(mb.msgH, chromeLineHeightBody)
	if mb.detailText != "" {
		mb.detailLines, _, mb.detailH = wrapAndMeasureChromeText(mb.detailText, textMaxW, true)
	} else {
		mb.detailLines, mb.detailH = nil, 0
	}
}

func (mb *messageBox) initToplevel(title string) error {
	b := mb.b
	if err := mb.layer.initXdgSurface(b, mb, mb.render); err != nil {
		return err
	}
	xdgTop, err := mb.layer.xdgSurf.GetToplevel()
	if err != nil {
		mb.destroy()
		return err
	}
	mb.xdgTop = xdgTop
	if title == "" {
		title = b.appName
	}
	_ = mb.xdgTop.SetTitle(title)
	_ = mb.xdgTop.SetMinSize(int32(mb.width), int32(mb.height))
	_ = mb.xdgTop.SetMaxSize(int32(mb.width), int32(mb.height))
	if mb.parent != nil && !mb.parent.xdgToplevel.IsZero() {
		_ = mb.xdgTop.SetParent(mb.parent.xdgToplevel)
	}
	if !b.wl.DecorationMgr.IsZero() {
		if dec, err := b.wl.DecorationMgr.GetToplevelDecoration(mb.xdgTop); err == nil {
			mb.decoration = dec
			_ = mb.decoration.SetMode(wlxdg.ToplevelDecorationV1ModeServerSide)
		}
	}
	mb.xdgTop.SetListener(wlxdg.ToplevelListener{
		Configure: func(w, h int32, _ []byte) {
			newW, newH := mb.width, mb.height
			if cw := int(w); cw > 0 {
				newW = cw
			}
			if ch := int(h); ch > 0 {
				newH = ch
			}
			if newW != mb.width || newH != mb.height {
				widthChanged := newW != mb.width
				mb.width, mb.height = newW, newH
				if widthChanged {
					mb.measureBody()
				}
				mb.layoutFooter()
			}
		},
		Close: func() {
			mb.response = mb.opts.CancelID
			mb.done = true
		},
	})
	mb.layer.commit()
	return nil
}

func (mb *messageBox) destroy() {
	if !mb.decoration.IsZero() {
		_ = mb.decoration.Destroy()
		mb.decoration = wlxdg.ToplevelDecorationV1{}
	}
	if !mb.xdgTop.IsZero() {
		_ = mb.xdgTop.Destroy()
		mb.xdgTop = wlxdg.Toplevel{}
	}
	mb.layer.destroy(mb)
}

func (mb *messageBox) hasCheckbox() bool { return mb.opts != nil && mb.opts.CheckboxLabel != "" }

func (mb *messageBox) checkOffset() int {
	if mb.hasCheckbox() {
		return 1
	}
	return 0
}

func (mb *messageBox) focusedButtonIdx() int {
	if bi := mb.focusIdx - mb.checkOffset(); bi >= 0 && bi < len(mb.buttons) {
		return bi
	}
	return -1
}

func (mb *messageBox) buttonAt(x, y int) int {
	for i, btn := range mb.buttons {
		if btn.contains(x, y) {
			return i
		}
	}
	return -1
}

func (mb *messageBox) toggleCheckbox() {
	mb.checked = !mb.checked
	mb.render()
}

func (mb *messageBox) layoutFooter() {
	bx := mb.width - msgBoxBtnRightPad
	by := mb.height - msgBoxBtnBottomOff
	for i := range mb.buttons {
		bx -= mb.buttons[i].w
		mb.buttons[i].x = bx
		mb.buttons[i].y = by
		bx -= msgBoxBtnGap
	}
	if mb.hasCheckbox() {
		mb.checkRect = image.Rect(msgBoxPadX, by-msgBoxCheckAboveTop, mb.width-msgBoxPadX, by-msgBoxCheckAboveBot)
	}
}

func (mb *messageBox) render() {
	if !mb.layer.canRender() {
		return
	}
	pal := paletteFor(mb.dark)
	bg := pal.bg
	bg.A = 255
	c := mb.layer.acquireCanvas(mb.width, mb.height, mb.scale, false)
	c.fillRect(0, 0, mb.width, mb.height, bg)

	footerTop := mb.height - msgBoxBtnBottomOff - msgBoxFooterPadTop
	if mb.hasCheckbox() {
		footerTop = min(footerTop, mb.checkRect.Min.Y-msgBoxCheckPadTop)
	}
	y := msgBoxPadTop
	if len(mb.msgLines) > 0 {
		c.drawChromeLines(msgBoxPadX, y, mb.msgLines, false, pal.text)
		y += mb.msgH
	} else if mb.msgText != "" {
		c.drawChromeText(msgBoxPadX, y, mb.width-2*msgBoxPadX, mb.msgText, false, pal.text)
		y += mb.msgH
	}
	if len(mb.detailLines) > 0 {
		y += msgBoxDetailGap
		c.drawChromeLines(msgBoxPadX, y, mb.detailLines, true, pal.muted)
	} else if mb.detailText != "" {
		y += msgBoxDetailGap
		c.drawChromeText(msgBoxPadX, y, mb.width-2*msgBoxPadX, mb.detailText, true, pal.muted)
	}
	// Keep the footer area clean if a very long message was clamped to max height.
	if footerTop > 0 && footerTop < mb.height {
		c.fillRect(0, footerTop, mb.width, mb.height-footerTop, bg)
	}
	if mb.hasCheckbox() {
		bx, by := mb.checkRect.Min.X, mb.checkRect.Min.Y+msgBoxCheckTopPad
		half := float64(msgBoxCheckSize) / 2.0
		if mb.checked {
			c.fillRoundRect(bx, by, msgBoxCheckSize, msgBoxCheckSize, msgBoxCheckRadius, pal.accent)
			c.drawCheckmark(float64(bx)+half, float64(by)+half, pal.accentText)
		} else {
			c.fillRoundRect(bx, by, msgBoxCheckSize, msgBoxCheckSize, msgBoxCheckRadius, pal.surface)
			c.strokeRoundRect(bx, by, msgBoxCheckSize, msgBoxCheckSize, msgBoxCheckRadius, pal.border)
		}
		if mb.focusIdx == 0 {
			c.strokeFocusRing(bx, by, msgBoxCheckSize, msgBoxCheckSize, msgBoxCheckRadius, pal.accent)
		}
		c.drawChromeTextCentered(bx+msgBoxCheckLabelX, float64(by)+half, mb.opts.CheckboxLabel, true, pal.text)
	}

	focusedBtn := mb.focusedButtonIdx()
	for i, btn := range mb.buttons {
		bg, fg := pal.surface, pal.text
		switch {
		case btn.destructive:
			bg, fg = pal.destructive, pal.accentText
		case btn.isDefault:
			bg, fg = pal.accent, pal.accentText
		case i == mb.hoverBtn:
			bg = pal.hover
		}
		c.fillRoundRect(btn.x, btn.y, btn.w, btn.h, msgBoxCornerRadius, bg)
		if !btn.isDefault && !btn.destructive {
			c.strokeRoundRect(btn.x, btn.y, btn.w, btn.h, msgBoxCornerRadius, pal.border)
		}
		if btn.idx == focusedBtn {
			ringCol := pal.accent
			if btn.isDefault || btn.destructive {
				ringCol = pal.accentText
			}
			c.strokeFocusRing(btn.x, btn.y, btn.w, btn.h, msgBoxCornerRadius, ringCol)
		}
		tw := btn.labelW
		if tw == 0 {
			tw = measureChromeLine(btn.label, false)
		}
		c.drawChromeTextCentered(btn.x+(btn.w-tw)/2, float64(btn.y)+float64(btn.h)/2.0, btn.label, false, fg)
	}

	mb.layer.present(c, true)
}

func (mb *messageBox) onPointerMove(x, y float64) {
	if hover := mb.buttonAt(int(x), int(y)); hover != mb.hoverBtn {
		mb.hoverBtn = hover
		mb.render()
	}
}

func (mb *messageBox) onPointerLeave() {
	mb.pressedBtn = -1
	mb.pressedCheck = false
	if mb.hoverBtn != -1 {
		mb.hoverBtn = -1
		mb.render()
	}
}

func (mb *messageBox) onPointerButton(btn int, pressed bool, x, y float64, _ uint32) {
	if btn != etchMouseLeft {
		return
	}
	xi, yi := int(x), int(y)
	if pressed {
		mb.pressedCheck = mb.hasCheckbox() && image.Pt(xi, yi).In(mb.checkRect)
		mb.pressedBtn = -1
		if !mb.pressedCheck {
			mb.pressedBtn = mb.buttonAt(xi, yi)
		}
		return
	}
	wasCheck, wasBtn := mb.pressedCheck, mb.pressedBtn
	mb.pressedCheck, mb.pressedBtn = false, -1
	if wasCheck && mb.hasCheckbox() && image.Pt(xi, yi).In(mb.checkRect) {
		mb.focusIdx = 0
		mb.toggleCheckbox()
		return
	}
	if wasBtn >= 0 && wasBtn < len(mb.buttons) && mb.buttons[wasBtn].contains(xi, yi) {
		mb.response = mb.buttons[wasBtn].idx
		mb.done = true
	}
}

func (mb *messageBox) moveFocus(delta int) {
	if n := len(mb.buttons) + mb.checkOffset(); n > 0 {
		mb.focusIdx = wrapIndex(mb.focusIdx, n, delta)
		mb.render()
	}
}

func (mb *messageBox) onKey(key driver.Key, pressed bool) {
	if !pressed {
		return
	}
	switch key {
	case driver.KeyEscape:
		mb.response = mb.opts.CancelID
		mb.done = true
	case driver.KeyTab:
		if mb.b != nil && mb.b.mods&driver.ModShift != 0 {
			mb.moveFocus(-1)
		} else {
			mb.moveFocus(1)
		}
	case driver.KeyLeft:
		mb.moveFocus(-1)
	case driver.KeyRight:
		mb.moveFocus(1)
	case driver.KeyEnter:
		if bi := mb.focusedButtonIdx(); bi >= 0 {
			mb.response = bi
		} else if mb.opts.DefaultID >= 0 && mb.opts.DefaultID < len(mb.buttons) {
			mb.response = mb.opts.DefaultID
		} else {
			mb.response = 0
		}
		mb.done = true
	case driver.KeySpace:
		if bi := mb.focusedButtonIdx(); bi >= 0 {
			mb.response = bi
			mb.done = true
		} else if mb.hasCheckbox() {
			mb.toggleCheckbox()
		}
	}
}
