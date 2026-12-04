//go:build linux && !android && (amd64 || arm64)

package linux

import (
	"image"
	"slices"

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
	layer      chromeLayer
	opts       *driver.MessageBoxOptions
	xdgSurf    uintptr
	xdgTop     uintptr
	decoration uintptr

	width      int
	height     int
	scale      float64
	msgText    string
	msgH       int
	detailText string
	detailH    int
	buttons    []msgBoxButton
	hoverBtn   int
	checkRect  image.Rectangle
	checked    bool
	configured bool
	done       bool
	response   int
	dark       bool
}

func (b *Backend) showMessageBox(parent driver.Window, opts *driver.MessageBoxOptions, cb func(driver.MessageBoxResult, error)) {
	if opts == nil {
		cb(driver.MessageBoxResult{}, nil)
		return
	}
	if b.compositor == 0 || b.xdgWmBase == 0 || b.shm == 0 {
		cb(driver.MessageBoxResult{Response: opts.CancelID, CheckboxChecked: opts.CheckboxChecked}, driver.ErrUnsupported)
		return
	}

	buttons := opts.Buttons
	if len(buttons) == 0 {
		buttons = []string{"OK"}
	}
	pw, _ := parent.(*window)
	mb := &messageBox{
		opts:     opts,
		width:    msgBoxMinWidth,
		scale:    chromeScaleFor(b, pw),
		hoverBtn: -1,
		checked:  opts.CheckboxChecked,
		response: opts.CancelID,
		dark:     theme{b}.IsDark(),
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
	mb.height = max(msgBoxMinHeight, contentH+msgBoxFooterReserve)

	// Layout buttons right-aligned along bottom bar.
	bx := mb.width - msgBoxBtnRightPad
	by := mb.height - msgBoxBtnBottomOff
	for i := len(buttons) - 1; i >= 0; i-- {
		bw := btnWidths[i]
		bx -= bw
		mb.buttons = append(mb.buttons, msgBoxButton{
			idx:         i,
			label:       buttons[i],
			x:           bx,
			y:           by,
			w:           bw,
			h:           msgBoxBtnHeight,
			isDefault:   i == opts.DefaultID,
			destructive: slices.Contains(opts.DestructiveIDs, i),
		})
		bx -= msgBoxBtnGap
	}
	if opts.CheckboxLabel != "" {
		mb.checkRect = image.Rect(msgBoxPadX, by-msgBoxCheckAboveTop, mb.width-msgBoxPadX, by-msgBoxCheckAboveBot)
	}

	if !mb.layer.initSurface(b, mb) {
		cb(driver.MessageBoxResult{Response: opts.CancelID, CheckboxChecked: opts.CheckboxChecked}, errWayland("message box surface failed"))
		return
	}
	wl := b.wl
	mb.xdgSurf = wl.create(b.xdgWmBase, xdgWmBaseGetXdgSurface, wl.ifaceXdgSurface, uint64(mb.layer.surface))
	wl.listen(mb.xdgSurf, func(op uint32, a []uint64) {
		if op == xdgSurfaceEvConfigure && len(a) > 0 {
			wl.call(mb.xdgSurf, xdgSurfaceAckConfigure, a[0])
			mb.configured = true
			mb.render()
		}
	})

	mb.xdgTop = wl.create(mb.xdgSurf, xdgSurfaceGetToplevel, wl.ifaceXdgToplevel)
	title := opts.Title
	if title == "" {
		title = b.appName
	}
	wl.marshalStr(mb.xdgTop, xdgToplevelSetTitle, title)
	wl.call(mb.xdgTop, xdgToplevelSetMinSize, int32Arg(int32(mb.width)), int32Arg(int32(mb.height)))
	wl.call(mb.xdgTop, xdgToplevelSetMaxSize, int32Arg(int32(mb.width)), int32Arg(int32(mb.height)))
	if pw != nil && pw.xdgToplevel != 0 {
		wl.call(mb.xdgTop, xdgToplevelSetParent, uint64(pw.xdgToplevel))
	}
	if b.decorationMgr != 0 {
		mb.decoration = wl.create(b.decorationMgr, xdgDecorationMgrGet, wl.ifaceXdgToplevelDecoration, uint64(mb.xdgTop))
		wl.call(mb.decoration, xdgDecorationSetMode, xdgDecorationServerSide)
	}
	wl.listen(mb.xdgTop, func(op uint32, _ []uint64) {
		if op == xdgToplevelEvClose {
			mb.response = opts.CancelID
			mb.done = true
		}
	})

	wl.commit(mb.layer.surface)
	wl.displayFlush(b.display)

	b.runChromeLoop(&mb.done)
	mb.layer.destroy(mb, mb.decoration, mb.xdgTop, mb.xdgSurf)

	cb(driver.MessageBoxResult{
		Response:        mb.response,
		CheckboxChecked: mb.checked,
	}, nil)
}

func (mb *messageBox) render() {
	if !mb.configured || mb.layer.surface == 0 {
		return
	}
	pal := paletteFor(mb.dark)
	c := newBGRACanvasScaled(mb.width, mb.height, mb.scale)
	c.fillRect(0, 0, mb.width, mb.height, pal.bg)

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
	if mb.opts.CheckboxLabel != "" {
		bx, by := mb.checkRect.Min.X, mb.checkRect.Min.Y+msgBoxCheckTopPad
		half := float64(msgBoxCheckSize) / 2.0
		if mb.checked {
			c.fillRoundRect(bx, by, msgBoxCheckSize, msgBoxCheckSize, msgBoxCheckRadius, pal.accent)
			c.drawCheckmark(float64(bx)+half, float64(by)+half, pal.accentText)
		} else {
			c.fillRoundRect(bx, by, msgBoxCheckSize, msgBoxCheckSize, msgBoxCheckRadius, pal.surface)
			c.strokeRoundRect(bx, by, msgBoxCheckSize, msgBoxCheckSize, msgBoxCheckRadius, pal.border)
		}
		c.drawChromeTextCentered(bx+msgBoxCheckLabelX, float64(by)+half, mb.opts.CheckboxLabel, true, pal.text)
	}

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
	if mb.hoverBtn != -1 {
		mb.hoverBtn = -1
		mb.render()
	}
}

func (mb *messageBox) onPointerButton(btn int, pressed bool, x, y float64) {
	if btn != etchMouseLeft || pressed {
		return
	}
	xi, yi := int(x), int(y)
	if mb.opts.CheckboxLabel != "" && image.Pt(xi, yi).In(mb.checkRect) {
		mb.checked = !mb.checked
		mb.render()
		return
	}
	for _, b := range mb.buttons {
		if b.contains(xi, yi) {
			mb.response = b.idx
			mb.done = true
			return
		}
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
	case driver.KeyEnter:
		if mb.opts.DefaultID >= 0 && mb.opts.DefaultID < len(mb.buttons) {
			mb.response = mb.opts.DefaultID
		} else {
			mb.response = 0
		}
		mb.done = true
	case driver.KeySpace:
		if mb.opts.CheckboxLabel != "" {
			mb.checked = !mb.checked
			mb.render()
		}
	}
}
