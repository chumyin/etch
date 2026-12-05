//go:build linux && !android && (amd64 || arm64)

package linux

import (
	"image"
	"slices"

	wlxdg "github.com/ekesti/wlx/proto/xdg"

	"github.com/ekesti/etch/internal/os/driver"
)

const (
	msgBoxMinWidth      = 440
	msgBoxMinHeight     = 148
	msgBoxPadX          = 24
	msgBoxPadTop        = 24
	msgBoxDetailGap     = 10
	msgBoxCheckRowH     = 36
	msgBoxFooterReserve = 70
	msgBoxBtnHeight     = 32
	msgBoxBtnMinWidth   = 80
	msgBoxBtnPadX       = 30
	msgBoxBtnGap        = 10
	msgBoxBtnRightPad   = 20
	msgBoxBtnBottomOff  = 48
	msgBoxCornerRadius  = 6
	msgBoxCheckSize     = 16
	msgBoxCheckRadius   = 4
	msgBoxCheckTopPad   = 4
	msgBoxCheckLabelX   = 24
	msgBoxCheckAboveTop = 34
	msgBoxCheckAboveBot = 10
)

type msgBoxButton struct {
	idx         int
	label       string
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
	xdgSurf    wlxdg.Surface
	xdgTop     wlxdg.Toplevel
	decoration wlxdg.ToplevelDecorationV1

	width        int
	height       int
	scale        float64
	msgText      string
	msgH         int
	detailText   string
	detailH      int
	btnLabels    []string
	btnWidths    []int
	buttons      []msgBoxButton
	hoverBtn     int
	pressedBtn   int
	pressedCheck bool
	focusIdx     int // -1 = none; if checkbox present, 0 = checkbox, 1..N = buttons left-to-right; else 0..N-1
	checkRect    image.Rectangle
	checked      bool
	configured   bool
	done         bool
	response     int
	dark         bool
}

func (b *Backend) showMessageBox(parent driver.Window, opts *driver.MessageBoxOptions, cb func(driver.MessageBoxResult, error)) {
	if opts == nil {
		cb(driver.MessageBoxResult{}, nil)
		return
	}
	if b.wl.Compositor.IsZero() || b.wl.XdgWmBase.IsZero() || b.wl.Shm.IsZero() {
		cb(driver.MessageBoxResult{Response: opts.CancelID, CheckboxChecked: opts.CheckboxChecked}, driver.ErrUnsupported)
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
		btnLabels:  buttons,
		hoverBtn:   -1,
		pressedBtn: -1,
		focusIdx:   -1,
		checked:    opts.CheckboxChecked,
		response:   opts.CancelID,
		dark:       theme{b}.IsDark(),
	}

	// Ensure dialog is wide enough to hold all buttons without overflowing left.
	btnWidths := make([]int, len(buttons))
	totalBtnW := 2 * msgBoxPadX
	for i, lbl := range buttons {
		tw, _ := measureChromeText(lbl, 0, false)
		btnWidths[i] = max(tw+msgBoxBtnPadX, msgBoxBtnMinWidth)
		totalBtnW += btnWidths[i]
		if i > 0 {
			totalBtnW += msgBoxBtnGap
		}
	}
	mb.btnWidths = btnWidths
	mb.width = max(mb.width, totalBtnW)

	msg := opts.Message
	if msg == "" {
		msg = opts.Title
	}
	textMaxW := mb.width - 2*msgBoxPadX
	mb.msgText = msg
	_, mb.msgH = measureChromeText(msg, textMaxW, false)
	mb.msgH = max(mb.msgH, chromeLineHeightBody)

	mb.detailText = opts.Detail
	if mb.detailText != "" {
		_, mb.detailH = measureChromeText(mb.detailText, textMaxW, true)
	}

	contentH := msgBoxPadTop + mb.msgH
	if mb.detailH > 0 {
		contentH += msgBoxDetailGap + mb.detailH
	}
	if opts.CheckboxLabel != "" {
		contentH += msgBoxCheckRowH
	}
	maxH := 640
	if b.outputs != nil {
		for _, out := range b.outputs.List() {
			_, _, _, h := out.LogicalBounds()
			if h > 0 {
				maxH = min(maxH, max(h-120, 320))
			}
		}
	}
	mb.height = min(max(msgBoxMinHeight, contentH+msgBoxFooterReserve), maxH)
	mb.layoutFooter()

	defIdx := opts.DefaultID
	if defIdx < 0 || defIdx >= len(buttons) {
		defIdx = 0
	}
	mb.focusIdx = mb.focusIndexForButton(defIdx)

	if !mb.layer.initSurface(b, mb) {
		cb(driver.MessageBoxResult{Response: opts.CancelID, CheckboxChecked: opts.CheckboxChecked}, errWayland("message box surface failed"))
		return
	}
	xdgSurf, err := b.wl.XdgWmBase.GetXdgSurface(mb.layer.surface)
	if err != nil {
		mb.layer.destroy(mb)
		cb(driver.MessageBoxResult{Response: opts.CancelID, CheckboxChecked: opts.CheckboxChecked}, err)
		return
	}
	mb.xdgSurf = xdgSurf
	mb.xdgSurf.SetListener(wlxdg.SurfaceListener{
		Configure: func(serial uint32) {
			_ = mb.xdgSurf.AckConfigure(serial)
			mb.configured = true
			mb.render()
		},
	})

	xdgTop, err := mb.xdgSurf.GetToplevel()
	if err != nil {
		_ = mb.xdgSurf.Destroy()
		mb.xdgSurf = wlxdg.Surface{}
		mb.layer.destroy(mb)
		cb(driver.MessageBoxResult{Response: opts.CancelID, CheckboxChecked: opts.CheckboxChecked}, err)
		return
	}
	mb.xdgTop = xdgTop
	title := opts.Title
	if title == "" {
		title = b.appName
	}
	_ = mb.xdgTop.SetTitle(title)
	_ = mb.xdgTop.SetMinSize(int32(mb.width), int32(mb.height))
	_ = mb.xdgTop.SetMaxSize(int32(mb.width), int32(mb.height))
	if pw != nil && !pw.xdgToplevel.IsZero() {
		_ = mb.xdgTop.SetParent(pw.xdgToplevel)
	}
	if !b.wl.DecorationMgr.IsZero() {
		if dec, err := b.wl.DecorationMgr.GetToplevelDecoration(mb.xdgTop); err == nil {
			mb.decoration = dec
			_ = mb.decoration.SetMode(wlxdg.ToplevelDecorationV1ModeServerSide)
		}
	}
	mb.xdgTop.SetListener(wlxdg.ToplevelListener{
		Configure: func(w, h int32, _ []byte) {
			cw, ch := int(w), int(h)
			if cw > 0 && ch > 0 && (cw != mb.width || ch != mb.height) {
				mb.width, mb.height = cw, ch
				mb.layoutFooter()
			}
		},
		Close: func() {
			mb.response = opts.CancelID
			mb.done = true
		},
	})

	_ = mb.layer.surface.Commit()
	b.flush()

	prevModal := b.activeModal
	b.activeModal = mb
	b.runChromeLoop(&mb.done)
	b.activeModal = prevModal
	if !mb.decoration.IsZero() {
		_ = mb.decoration.Destroy()
		mb.decoration = wlxdg.ToplevelDecorationV1{}
	}
	if !mb.xdgTop.IsZero() {
		_ = mb.xdgTop.Destroy()
		mb.xdgTop = wlxdg.Toplevel{}
	}
	if !mb.xdgSurf.IsZero() {
		_ = mb.xdgSurf.Destroy()
		mb.xdgSurf = wlxdg.Surface{}
	}
	mb.layer.destroy(mb)

	cb(driver.MessageBoxResult{
		Response:        mb.response,
		CheckboxChecked: mb.checked,
	}, nil)
}

func (mb *messageBox) hasCheckbox() bool {
	return mb.opts != nil && mb.opts.CheckboxLabel != ""
}

func (mb *messageBox) focusCount() int {
	n := len(mb.buttons)
	if mb.hasCheckbox() {
		n++
	}
	return n
}

func (mb *messageBox) focusIndexForButton(btnIdx int) int {
	if mb.hasCheckbox() {
		return btnIdx + 1
	}
	return btnIdx
}

func (mb *messageBox) focusedButtonIdx() int {
	if mb.focusIdx < 0 {
		return -1
	}
	if mb.hasCheckbox() {
		if mb.focusIdx == 0 {
			return -1
		}
		return mb.focusIdx - 1
	}
	return mb.focusIdx
}

func (mb *messageBox) layoutFooter() {
	mb.buttons = mb.buttons[:0]
	bx := mb.width - msgBoxBtnRightPad
	by := mb.height - msgBoxBtnBottomOff
	for i := len(mb.btnLabels) - 1; i >= 0; i-- {
		bw := mb.btnWidths[i]
		bx -= bw
		mb.buttons = append(mb.buttons, msgBoxButton{
			idx:         i,
			label:       mb.btnLabels[i],
			x:           bx,
			y:           by,
			w:           bw,
			h:           msgBoxBtnHeight,
			isDefault:   i == mb.opts.DefaultID,
			destructive: slices.Contains(mb.opts.DestructiveIDs, i),
		})
		bx -= msgBoxBtnGap
	}
	if mb.hasCheckbox() {
		mb.checkRect = image.Rect(msgBoxPadX, by-msgBoxCheckAboveTop, mb.width-msgBoxPadX, by-msgBoxCheckAboveBot)
	}
}

func (mb *messageBox) render() {
	if !mb.configured || mb.layer.surface.IsZero() {
		return
	}
	pal := paletteFor(mb.dark)
	c := newBGRACanvasScaled(mb.width, mb.height, mb.scale)
	c.fillRect(0, 0, mb.width, mb.height, pal.bg)

	footerTop := mb.height - msgBoxBtnBottomOff - 10
	if mb.hasCheckbox() {
		footerTop = min(footerTop, mb.checkRect.Min.Y-8)
	}
	textMaxW := mb.width - 2*msgBoxPadX
	y := msgBoxPadTop
	if mb.msgText != "" {
		c.drawChromeText(msgBoxPadX, y, textMaxW, mb.msgText, false, pal.text)
		y += mb.msgH
	}
	if mb.detailText != "" {
		y += msgBoxDetailGap
		c.drawChromeText(msgBoxPadX, y, textMaxW, mb.detailText, true, pal.muted)
	}
	// Keep the footer area clean if a very long message was clamped to max height.
	if footerTop > 0 && footerTop < mb.height {
		c.fillRect(0, footerTop, mb.width, mb.height-footerTop, pal.bg)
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
			c.strokeRoundRect(bx-2, by-2, msgBoxCheckSize+4, msgBoxCheckSize+4, msgBoxCheckRadius+1, pal.accent)
		}
		c.drawChromeTextCentered(bx+msgBoxCheckLabelX, float64(by)+half, mb.opts.CheckboxLabel, true, pal.text)
	}

	focusedBtn := mb.focusedButtonIdx()
	for i, btn := range mb.buttons {
		bg := pal.surface
		fg := pal.text
		switch {
		case btn.destructive:
			bg = pal.destructive
			fg = pal.accentText
		case btn.isDefault:
			bg = pal.accent
			fg = pal.accentText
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
			c.strokeRoundRect(btn.x-2, btn.y-2, btn.w+4, btn.h+4, msgBoxCornerRadius+1, ringCol)
		}
		tw, _ := measureChromeText(btn.label, 0, false)
		c.drawChromeTextCentered(btn.x+(btn.w-tw)/2, float64(btn.y)+float64(btn.h)/2.0, btn.label, false, fg)
	}

	mb.layer.present(c, true)
}

func (mb *messageBox) onPointerMove(x, y float64) {
	xi, yi := int(x), int(y)
	hover := -1
	for i, btn := range mb.buttons {
		if btn.contains(xi, yi) {
			hover = i
			break
		}
	}
	if hover != mb.hoverBtn {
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

func (mb *messageBox) onPointerButton(btn int, pressed bool, x, y float64) {
	if btn != etchMouseLeft {
		return
	}
	xi, yi := int(x), int(y)
	if pressed {
		mb.pressedCheck = mb.hasCheckbox() && image.Pt(xi, yi).In(mb.checkRect)
		mb.pressedBtn = -1
		if !mb.pressedCheck {
			for i, b := range mb.buttons {
				if b.contains(xi, yi) {
					mb.pressedBtn = i
					break
				}
			}
		}
		return
	}
	wasCheck := mb.pressedCheck
	wasBtn := mb.pressedBtn
	mb.pressedCheck = false
	mb.pressedBtn = -1
	if wasCheck && mb.hasCheckbox() && image.Pt(xi, yi).In(mb.checkRect) {
		mb.focusIdx = 0
		mb.checked = !mb.checked
		mb.render()
		return
	}
	if wasBtn >= 0 && wasBtn < len(mb.buttons) && mb.buttons[wasBtn].contains(xi, yi) {
		mb.response = mb.buttons[wasBtn].idx
		mb.done = true
	}
}

func (mb *messageBox) moveFocus(delta int) {
	n := mb.focusCount()
	if n == 0 {
		return
	}
	if mb.focusIdx < 0 || mb.focusIdx >= n {
		if delta > 0 {
			mb.focusIdx = 0
		} else {
			mb.focusIdx = n - 1
		}
	} else {
		mb.focusIdx = ((mb.focusIdx+delta)%n + n) % n
	}
	mb.render()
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
		if bi := mb.focusedButtonIdx(); bi >= 0 && bi < len(mb.buttons) {
			mb.response = bi
		} else if mb.opts.DefaultID >= 0 && mb.opts.DefaultID < len(mb.buttons) {
			mb.response = mb.opts.DefaultID
		} else {
			mb.response = 0
		}
		mb.done = true
	case driver.KeySpace:
		if mb.hasCheckbox() && mb.focusIdx == 0 {
			mb.checked = !mb.checked
			mb.render()
		} else if bi := mb.focusedButtonIdx(); bi >= 0 && bi < len(mb.buttons) {
			mb.response = bi
			mb.done = true
		} else if mb.hasCheckbox() {
			mb.checked = !mb.checked
			mb.render()
		}
	}
}
