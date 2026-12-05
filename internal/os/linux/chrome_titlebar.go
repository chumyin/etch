//go:build linux && !android && (amd64 || arm64)

package linux

import (
	"os"
	"strings"

	"github.com/ekesti/etch/internal/os/driver"
)

const (
	winBtnMinimize = "minimize"
	winBtnMaximize = "maximize"
	winBtnClose    = "close"

	titleBarDefaultHeight = 34
	csdTitleBarHeight     = titleBarDefaultHeight
	winBtnStep            = 30
	winBtnHoverRadius     = 11.0
	winBtnIconHalf        = 4
	winBtnStripPad        = 6
	csdEdgePad            = 8
	csdTitleGap           = 6
	csdMinTitleWidth      = 20
)

func isTilingDesktop() bool {
	d := strings.ToLower(os.Getenv("XDG_CURRENT_DESKTOP") + ":" + os.Getenv("XDG_SESSION_DESKTOP"))
	for _, wm := range []string{"niri", "hyprland", "sway", "river", "i3", "bspwm", "dwm", "awesome"} {
		if strings.Contains(d, wm) {
			return true
		}
	}
	return false
}

func (w *window) controlButtonEnabled(kind string) bool {
	if w == nil {
		return false
	}
	switch kind {
	case winBtnMinimize:
		return w.minimizable
	case winBtnMaximize:
		return w.maximizable && w.resizable
	case winBtnClose:
		return w.closable
	default:
		return false
	}
}

func (w *window) invokeControlButton(kind string) {
	if w == nil || !w.controlButtonEnabled(kind) {
		return
	}
	switch kind {
	case winBtnMinimize:
		w.Minimize()
	case winBtnMaximize:
		if w.maximized {
			w.Unmaximize()
		} else {
			w.Maximize()
		}
	case winBtnClose:
		if w.h == nil || w.h.ShouldClose() {
			w.Close()
		}
	}
}

// --- Hidden TitleBar Window Controls Overlay (wl_subsurface) ---

type windowButtonsOverlay struct {
	w           *window
	layer       chromeLayer
	buttons     []string
	leading     bool
	width       int
	height      int
	hoverIdx    int
	pressedIdx  int
	themeSource string
}

func resolveWindowButtons(b *Backend) (buttons []string, leading bool) {
	lead, trail := b.WindowButtons()
	switch {
	case len(trail) > 0:
		return trail, false
	case len(lead) > 0:
		return lead, true
	default:
		return nil, false
	}
}

func (w *window) initTitleBarControls() {
	if w.opts == nil || w.opts.HideWindowButtons || w.opts.Frameless || w.opts.Flyout != nil || w.opts.Panel {
		return
	}
	if w.opts.TitleBarStyle != "hidden" && w.opts.TitleBarStyle != "hiddenInset" {
		return
	}
	if isTilingDesktop() {
		return
	}
	btns, isLeading := resolveWindowButtons(w.b)
	if len(btns) == 0 {
		return
	}

	h := w.opts.TitleBarHeight
	if h <= 0 {
		h = titleBarDefaultHeight
	}
	ov := &windowButtonsOverlay{
		w:          w,
		buttons:    btns,
		leading:    isLeading,
		width:      len(btns)*winBtnStep + 2*winBtnStripPad,
		height:     h,
		hoverIdx:   -1,
		pressedIdx: -1,
	}
	if !ov.layer.initSubsurface(w.b, w.surface, ov) {
		return
	}
	w.controls = ov
	if w.ignoreMouse {
		ov.setIgnoreMouse(true)
	}
	ov.reposition()
	ov.render()
}

func (ov *windowButtonsOverlay) reposition() {
	if ov == nil {
		return
	}
	x := 0
	if !ov.leading {
		x = max(ov.w.width-ov.width, 0)
	}
	ov.layer.setPosition(x, 0)
}

func (ov *windowButtonsOverlay) setVisible(visible bool) {
	if ov == nil || ov.layer.surface == 0 {
		return
	}
	if visible {
		ov.render()
		return
	}
	ov.hoverIdx = -1
	ov.pressedIdx = -1
	ov.layer.unmap()
}

func (ov *windowButtonsOverlay) setIgnoreMouse(ignore bool) {
	if ov == nil || ov.layer.surface == 0 || ov.w == nil || ov.w.b.compositor == 0 {
		return
	}
	wl := ov.w.b.wl
	if !ignore {
		wl.call(ov.layer.surface, wlSurfaceSetInputRegion, 0)
	} else {
		reg := wl.create(ov.w.b.compositor, wlCompositorCreateRegion, wl.ifaceRegion)
		if reg == 0 {
			return
		}
		wl.call(ov.layer.surface, wlSurfaceSetInputRegion, uint64(reg))
		wl.marshalDestroy(reg, wlOpDestroy)
	}
	wl.commit(ov.layer.surface)
	wl.displayFlush(ov.w.b.display)
}

func (ov *windowButtonsOverlay) reloadLayout() {
	if ov == nil || ov.w == nil {
		return
	}
	ov.buttons, ov.leading = resolveWindowButtons(ov.w.b)
	ov.hoverIdx = -1
	ov.pressedIdx = -1
	if len(ov.buttons) == 0 {
		ov.width = 0
		ov.setVisible(false)
		return
	}
	ov.width = len(ov.buttons)*winBtnStep + 2*winBtnStripPad
	ov.reposition()
	ov.render()
	if ov.w.surface != 0 {
		// wl_subsurface.set_position takes effect on the next parent commit.
		ov.w.b.wl.commit(ov.w.surface)
		ov.w.b.wl.displayFlush(ov.w.b.display)
	}
}

func (ov *windowButtonsOverlay) render() {
	if ov == nil || ov.layer.surface == 0 || ov.w.fullscreen || len(ov.buttons) == 0 {
		return
	}
	dark := theme{ov.w.b}.IsDark()
	switch ov.themeSource {
	case "light":
		dark = false
	case "dark":
		dark = true
	}
	pal := paletteFor(dark)
	c := newBGRACanvasScaled(ov.width, ov.height, chromeScaleFor(ov.w.b, ov.w))
	cy := float64(ov.height) / 2.0
	for i, kind := range ov.buttons {
		cx := float64(winBtnStripPad+i*winBtnStep) + float64(winBtnStep)/2.0
		enabled := ov.w.controlButtonEnabled(kind)
		c.drawWindowControlButton(cx, cy, kind, enabled, enabled && i == ov.hoverIdx, false, pal)
	}
	ov.layer.present(c, false)
}

func (ov *windowButtonsOverlay) destroy() {
	if ov == nil {
		return
	}
	ov.layer.destroy(ov)
}

func (ov *windowButtonsOverlay) buttonAt(x, y float64) int {
	if y < 0 || y >= float64(ov.height) || x < winBtnStripPad {
		return -1
	}
	idx := int(x-winBtnStripPad) / winBtnStep
	if idx < 0 || idx >= len(ov.buttons) {
		return -1
	}
	return idx
}

func (ov *windowButtonsOverlay) onPointerMove(x, y float64) {
	idx := ov.buttonAt(x, y)
	if idx >= 0 && !ov.w.controlButtonEnabled(ov.buttons[idx]) {
		idx = -1
	}
	if idx != ov.hoverIdx {
		ov.hoverIdx = idx
		ov.render()
	}
}

func (ov *windowButtonsOverlay) onPointerLeave() {
	ov.pressedIdx = -1
	if ov.hoverIdx != -1 {
		ov.hoverIdx = -1
		ov.render()
	}
}

func (ov *windowButtonsOverlay) onPointerButton(btn int, pressed bool, x, y float64) {
	if btn != etchMouseLeft {
		return
	}
	idx := ov.buttonAt(x, y)
	if pressed {
		ov.pressedIdx = idx
		return
	}
	downIdx := ov.pressedIdx
	ov.pressedIdx = -1
	if idx >= 0 && idx == downIdx {
		ov.w.invokeControlButton(ov.buttons[idx])
	}
}

func (*windowButtonsOverlay) onKey(driver.Key, bool) {}

// --- Fallback Client-Side Decoration (CSD) TitleBar (wl_subsurface) ---
// Shown for TitleBarDefault windows when the compositor requests client-side
// decorations (zxdg_toplevel_decoration_v1.configure(client_side)) or does not
// advertise zxdg_decoration_manager_v1. Positioned at (0, -csdTitleBarHeight)
// with xdg_surface.set_window_geometry covering both bar and content.

type csdTitleBar struct {
	w           *window
	layer       chromeLayer
	leading     []string
	trailing    []string
	width       int
	height      int
	visible     bool
	hoverKind   string
	pressedKind string
	resizeEdge  uint32
	clicks      driver.ClickCounter
}

func resolveCSDButtons(b *Backend) (leading, trailing []string) {
	start, end := b.portal.ButtonLayout()
	leading = parseButtonTokens(start, true)
	trailing = parseButtonTokens(end, true)
	if len(leading) == 0 && len(trailing) == 0 {
		trailing = []string{winBtnMinimize, winBtnMaximize, winBtnClose}
	}
	return leading, trailing
}

func (w *window) syncCSD() {
	if w.closed || w.surface == 0 || w.xdgSurface == 0 || w.xdgToplevel == 0 {
		return
	}
	wl := w.b.wl
	if !w.wantsCSD() || !w.visible {
		if w.csdBar != nil {
			w.csdBar.setVisible(false)
		}
		wl.call(w.xdgSurface, xdgSurfaceSetWindowGeometry,
			0, 0, int32Arg(int32(max(w.width, 1))), int32Arg(int32(max(w.height, 1))),
		)
		return
	}
	if w.csdBar == nil {
		lead, trail := resolveCSDButtons(w.b)
		bar := &csdTitleBar{
			w:        w,
			leading:  lead,
			trailing: trail,
			height:   csdTitleBarHeight,
		}
		if !bar.layer.initSubsurface(w.b, w.surface, bar) {
			return
		}
		w.csdBar = bar
	}
	bar := w.csdBar
	bar.width = max(w.width, 1)
	bar.visible = true
	bar.layer.setPosition(0, -bar.height)
	wl.call(w.xdgSurface, xdgSurfaceSetWindowGeometry,
		0,
		int32Arg(-int32(bar.height)),
		int32Arg(int32(bar.width)),
		int32Arg(int32(max(w.height, 1)+bar.height)),
	)
	bar.render()
}

func (bar *csdTitleBar) setVisible(visible bool) {
	if bar == nil || bar.layer.surface == 0 || visible == bar.visible {
		return
	}
	bar.visible = visible
	if visible {
		bar.render()
		return
	}
	bar.hoverKind = ""
	bar.layer.unmap()
}

func (bar *csdTitleBar) reloadLayout() {
	if bar == nil || bar.w == nil {
		return
	}
	bar.leading, bar.trailing = resolveCSDButtons(bar.w.b)
	bar.hoverKind = ""
	bar.render()
}

type csdButtonRect struct {
	kind string
	cx   float64
	x0   float64
	x1   float64
}

func (bar *csdTitleBar) buttonRects() []csdButtonRect {
	const step = float64(winBtnStep)
	const pad = float64(csdEdgePad)
	out := make([]csdButtonRect, 0, len(bar.leading)+len(bar.trailing))
	for i, kind := range bar.leading {
		x0 := pad + float64(i)*step
		out = append(out, csdButtonRect{kind: kind, cx: x0 + step/2, x0: x0, x1: x0 + step})
	}
	startX := float64(bar.width) - pad - float64(len(bar.trailing))*step
	for i, kind := range bar.trailing {
		x0 := startX + float64(i)*step
		out = append(out, csdButtonRect{kind: kind, cx: x0 + step/2, x0: x0, x1: x0 + step})
	}
	return out
}

func (bar *csdTitleBar) buttonAt(x, y float64) string {
	if y < 0 || y >= float64(bar.height) {
		return ""
	}
	for _, b := range bar.buttonRects() {
		if x >= b.x0 && x < b.x1 {
			return b.kind
		}
	}
	return ""
}

func (bar *csdTitleBar) render() {
	if bar == nil || !bar.visible || bar.layer.surface == 0 || bar.width <= 0 || bar.height <= 0 {
		return
	}
	pal := paletteFor(theme{bar.w.b}.IsDark())
	c := newBGRACanvasScaled(bar.width, bar.height, chromeScaleFor(bar.w.b, bar.w))
	bg := pal.surface
	if !bar.w.focused {
		bg = pal.bg
	}
	bg.A = 255
	c.fillRect(0, 0, bar.width, bar.height, bg)
	c.fillHairlineH(0, bar.height-1, bar.width, pal.separator)

	cy := float64(bar.height) / 2.0
	for _, b := range bar.buttonRects() {
		enabled := bar.w.controlButtonEnabled(b.kind)
		c.drawWindowControlButton(b.cx, cy, b.kind, enabled, enabled && b.kind == bar.hoverKind, !bar.w.focused, pal)
	}

	title := bar.w.title
	if title == "" {
		title = bar.w.b.appName
	}
	if title != "" {
		leftMargin := csdEdgePad + len(bar.leading)*winBtnStep + csdTitleGap
		rightMargin := csdEdgePad + len(bar.trailing)*winBtnStep + csdTitleGap
		avail := bar.width - leftMargin - rightMargin
		if avail > csdMinTitleWidth {
			title = truncateChromeText(title, avail, false)
			tw, _ := measureChromeText(title, 0, false)
			tx := max((bar.width-tw)/2, leftMargin)
			if tx+tw > bar.width-rightMargin {
				tx = leftMargin
			}
			tc := pal.text
			if !bar.w.focused {
				tc = pal.muted
			}
			c.drawChromeTextCentered(tx, cy, title, false, tc)
		}
	}

	bar.layer.present(c, true)
}

func (bar *csdTitleBar) destroy() {
	if bar == nil {
		return
	}
	bar.visible = false
	bar.layer.destroy(bar)
}

func (bar *csdTitleBar) resizeEdgeAt(x, y float64) uint32 {
	w := bar.w
	if w == nil || w.closed || w.xdgToplevel == 0 || !w.resizable || w.maximized || w.fullscreen || w.tiled {
		return xdgResizeEdgeNone
	}
	const inset, corner = 5.0, 14.0
	fw := float64(bar.width)
	top := y < inset
	left := x < inset
	right := x >= fw-inset
	if !top && !left && !right {
		return xdgResizeEdgeNone
	}
	top = top || ((left || right) && y < corner)
	left = left || (top && x < corner)
	right = right || (top && x >= fw-corner)
	var edge uint32
	if top {
		edge |= xdgResizeEdgeTop
	}
	if left {
		edge |= xdgResizeEdgeLeft
	} else if right {
		edge |= xdgResizeEdgeRight
	}
	return edge
}

func (bar *csdTitleBar) onPointerMove(x, y float64) {
	edge := bar.resizeEdgeAt(x, y)
	if edge != bar.resizeEdge {
		bar.resizeEdge = edge
		if bar.w != nil {
			bar.w.b.applyCursor(resizeEdgeCursor(edge))
		}
	}
	kind := ""
	if edge == xdgResizeEdgeNone {
		kind = bar.buttonAt(x, y)
		if kind != "" && !bar.w.controlButtonEnabled(kind) {
			kind = ""
		}
	}
	if kind != bar.hoverKind {
		bar.hoverKind = kind
		bar.render()
	}
}

func (bar *csdTitleBar) onPointerLeave() {
	bar.pressedKind = ""
	bar.resizeEdge = xdgResizeEdgeNone
	if bar.hoverKind != "" {
		bar.hoverKind = ""
		bar.render()
	}
}

func (bar *csdTitleBar) onPointerButton(btn int, pressed bool, x, y float64) {
	if bar.w == nil || bar.w.closed || bar.w.xdgToplevel == 0 {
		return
	}
	b := bar.w.b
	if btn == etchMouseRight && pressed && b.seat != 0 && b.lastButtonSerial != 0 {
		b.wl.call(bar.w.xdgToplevel, xdgToplevelShowWindowMenu,
			uint64(b.seat),
			uint64(b.lastButtonSerial),
			int32Arg(int32(x)),
			int32Arg(int32(y)-int32(bar.height)),
		)
		b.wl.displayFlush(b.display)
		return
	}
	if btn != etchMouseLeft {
		return
	}
	if pressed {
		if edge := bar.resizeEdgeAt(x, y); edge != xdgResizeEdgeNone {
			bar.pressedKind = ""
			bar.w.startResize(edge)
			return
		}
		kind := bar.buttonAt(x, y)
		if kind == "" {
			bar.pressedKind = ""
			ms := uint32(driver.MonotonicNow().Milliseconds())
			if bar.clicks.Press(btn, x, y, ms, b.doubleClick()) >= 2 {
				bar.clicks = driver.ClickCounter{}
				bar.w.invokeControlButton(winBtnMaximize)
				return
			}
			if bar.w.movable && b.seat != 0 && b.lastButtonSerial != 0 {
				b.wl.call(bar.w.xdgToplevel, xdgToplevelMove, uint64(b.seat), uint64(b.lastButtonSerial))
				b.wl.displayFlush(b.display)
			}
			return
		}
		bar.pressedKind = kind
		return
	}
	downKind := bar.pressedKind
	bar.pressedKind = ""
	if downKind != "" && bar.buttonAt(x, y) == downKind {
		bar.w.invokeControlButton(downKind)
	}
}

func (*csdTitleBar) onKey(driver.Key, bool) {}
