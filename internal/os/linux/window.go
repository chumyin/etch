//go:build linux && !android && (amd64 || arm64)

package linux

import (
	"image"
	"math"
	"runtime"
	"strconv"
	"strings"
	"time"
	"unsafe"

	"github.com/ekesti/etch/internal/os/driver"
	"github.com/ekesti/etch/sys/transfer"
)

type window struct {
	b    *Backend
	id   uint64
	opts *driver.WindowOptions
	h    driver.WindowHandler

	surface         uintptr
	xdgSurface      uintptr
	xdgToplevel     uintptr
	xdgPopup        uintptr
	layerSurface    uintptr
	decoration      uintptr
	fractionalScale uintptr
	viewport        uintptr
	frameCallback   uintptr
	unmapSync       uintptr

	title       string
	width       int
	height      int
	normalW     int
	normalH     int
	scale       float64 // exact scale factor (e.g. 1.0, 1.25, 1.5, 2.0)
	minSize     driver.Size
	maxSize     driver.Size
	configured  bool
	visible     bool
	focused     bool
	minimized   bool
	maximized   bool
	fullscreen  bool
	tiled       bool
	suspended   bool
	appHid      bool
	resizable   bool
	movable     bool
	minimizable bool
	maximizable bool
	closable    bool
	alwaysOnTop bool
	hasShadow   bool
	opacity     float64
	ignoreMouse bool
	opaque      bool
	closed      bool

	inputRegion    []driver.Rect
	hasInputRegion bool
	layerX         int
	layerY         int
	hasLayerPos    bool
	isOverlay      bool

	pendingW      int
	pendingH      int
	pendingMax    bool
	pendingFS     bool
	pendingAct    bool
	pendingTiled  bool
	pendingSusp   bool
	pendingConf   bool
	csdMode       bool
	pendingCSD    bool
	hasPendingCSD bool

	// Frame pacing state.
	frameRequested bool
	frameImmediate bool
	frameDeferred  bool
	firstFrameDone bool
	unmapped       bool
	pendingShow    bool
	pendingShowAct bool
	cursor         driver.Cursor
	resizeEdge     uint32
	textInputState driver.TextInputState

	// Software presentation fallback.
	shm *shmSwapchain

	// Optional hidden-titlebar window buttons overlay and fallback CSD titlebar.
	controls *windowButtonsOverlay
	csdBar   *csdTitleBar

	// Input tracking state.
	clicks            driver.ClickCounter
	touch             driver.TouchGesture
	held              driver.HeldKeys
	clientComposition driver.InputComposition
	scrolling         bool
	scrollActiveX     bool
	scrollActiveY     bool

	// Pending zxdg_exported_v2 handles awaiting compositor handle events.
	pendingExports map[uintptr]func()

	// Outputs the surface currently overlaps.
	outputs map[uintptr]bool
}

func (w *window) send(ev driver.SurfaceEvent) driver.EventOutcome {
	if w == nil || w.h == nil || w.closed {
		return driver.OutcomeIgnored
	}
	if ev.Kind == driver.PointerDown || ev.Kind == driver.SurfaceBlur {
		w.clientComposition.Reset()
	}
	if !w.held.Track(ev) {
		return driver.OutcomeIgnored
	}
	if ev.Timestamp == 0 {
		ev.Timestamp = driver.MonotonicNow()
	}
	return w.h.SurfaceEvent(ev)
}

func (w *window) commitText(text string) {
	if w == nil || w.closed {
		return
	}
	if c := w.textInputState.Client; c != nil {
		w.clientComposition.Replace(c, nil, text)
		return
	}
	if text != "" {
		w.send(driver.SurfaceEvent{Kind: driver.TextInput, Text: text})
	}
}

func (w *window) wantsCSD() bool {
	return w.xdgToplevel != 0 && !w.undecorated() && !w.fullscreen && w.csdMode
}

func (w *window) csdHeight() int {
	if w.wantsCSD() {
		return csdTitleBarHeight
	}
	return 0
}

func (w *window) renderChrome() {
	w.controls.render()
	w.csdBar.render()
}

func (w *window) setFocused(focused bool) {
	if w == nil || w.closed || w.focused == focused {
		return
	}
	wasActive := appController{w.b}.IsActive()
	w.focused = focused
	w.csdBar.render()
	if w.h != nil {
		if focused {
			w.h.Focused()
			w.send(driver.SurfaceEvent{Kind: driver.SurfaceFocus})
		} else {
			w.h.Blurred()
			w.send(driver.SurfaceEvent{Kind: driver.SurfaceBlur})
		}
	}
	if w.b.h != nil {
		nowActive := appController{w.b}.IsActive()
		if nowActive != wasActive {
			if nowActive {
				w.b.h.DidBecomeActive()
			} else {
				w.b.h.DidResignActive()
			}
		}
	}
	if !focused && !w.closed && w.opts != nil && w.opts.Flyout != nil && w.opts.Flyout.Focusable && w.xdgPopup == 0 {
		if w.h == nil || w.h.ShouldClose() {
			w.Close()
		}
	}
}

// overlayWindow reports whether opts describes an OSD/overlay surface that
// should use zwlr_layer_shell_v1 (frameless, always-on-top, out of taskbar,
// with no parent or other dedicated role).
func overlayWindow(opts *driver.WindowOptions) bool {
	return opts != nil && opts.AlwaysOnTop && opts.SkipTaskbar && opts.Frameless &&
		!opts.Panel && opts.Flyout == nil && opts.Parent == nil
}

var (
	_ driver.Window             = (*window)(nil)
	_ driver.InputRegionWindow  = (*window)(nil)
	_ driver.Surface            = (*window)(nil)
	_ driver.DamageHost         = (*window)(nil)
	_ driver.DeltaAccessSurface = (*window)(nil)
)

func (b *Backend) newWindow(opts *driver.WindowOptions, h driver.WindowHandler) (*window, error) {
	b.nextWinID++
	w := &window{
		b:           b,
		id:          b.nextWinID,
		opts:        opts,
		h:           h,
		title:       opts.Title,
		width:       max(opts.Width, 1),
		height:      max(opts.Height, 1),
		scale:       1.0,
		minSize:     opts.MinSize,
		maxSize:     opts.MaxSize,
		resizable:   opts.Resizable,
		movable:     opts.Movable,
		minimizable: opts.Minimizable,
		maximizable: opts.Maximizable,
		closable:    opts.Closable,
		alwaysOnTop: opts.AlwaysOnTop,
		hasShadow:   opts.HasShadow,
		opacity:     opts.Opacity,
		opaque:      !opts.Transparent && opts.Flyout == nil,
		cursor:      driver.CursorDefault,
		outputs:     map[uintptr]bool{},
	}
	if opts.StateBounds != nil && opts.StateBounds.Width > 0 && opts.StateBounds.Height > 0 {
		w.width = opts.StateBounds.Width
		w.height = opts.StateBounds.Height
	}
	w.normalW = w.width
	w.normalH = w.height
	if w.opacity <= 0 {
		w.opacity = 1
	}

	wl := b.wl
	w.surface = wl.create(b.compositor, wlCompositorCreateSurface, wl.ifaceSurface)
	if w.surface == 0 {
		return nil, errWayland("wl_compositor_create_surface failed")
	}
	b.windows[w.surface] = w

	wl.listen(w.surface, w.handleSurfaceEvent)

	if b.fractionalScaleMgr != 0 {
		w.fractionalScale = wl.create(b.fractionalScaleMgr, wpFractionalScaleMgrGetScale, wl.ifaceFractionalScale, uint64(w.surface))
		wl.listen(w.fractionalScale, func(opcode uint32, args []uint64) {
			if opcode == 0 && len(args) > 0 { // preferred_scale (scale * 120)
				if s := float64(argU32(args[0])) / 120.0; s > 0 {
					w.updateScale(s)
				}
			}
		})
	}
	if b.viewporter != 0 {
		w.viewport = wl.create(b.viewporter, wpViewporterGetViewport, wl.ifaceViewport, uint64(w.surface))
	}

	if (opts.Panel || overlayWindow(opts)) && b.layerShell != 0 {
		w.createLayerSurface()
	} else {
		w.xdgSurface = wl.create(b.xdgWmBase, xdgWmBaseGetXdgSurface, wl.ifaceXdgSurface, uint64(w.surface))
		wl.listen(w.xdgSurface, w.handleXdgSurfaceEvent)

		if opts.Flyout != nil {
			w.createPopup(*opts.Flyout)
		} else {
			w.createToplevel()
		}
	}

	w.applyOpaqueRegion()
	w.initTitleBarControls()
	wl.commit(w.surface)
	// Roundtrip so the compositor sends the initial xdg_surface.configure
	// (and fractional scale) before callers attach a Vulkan swapchain or
	// software wl_shm buffer (xdg-shell requires ack_configure before attach).
	if wl.displayRoundtrip(b.display) < 0 {
		err := errWayland("newWindow wl_display_roundtrip failed (error " + strconv.Itoa(int(wl.displayGetError(b.display))) + ")")
		b.loopErr = err
		w.Close()
		return nil, err
	}

	if b.atspi != nil {
		b.atspi.RegisterWindow(w.id, w.title, func(ev driver.SurfaceEvent) {
			w.send(ev)
		})
		if b.atspi.Enabled() {
			w.send(driver.SurfaceEvent{Kind: driver.AccessibilityOn})
		}
	}

	return w, nil
}

func (w *window) createToplevel() {
	wl := w.b.wl
	w.xdgToplevel = wl.create(w.xdgSurface, xdgSurfaceGetToplevel, wl.ifaceXdgToplevel)
	wl.listen(w.xdgToplevel, w.handleToplevelEvent)

	if w.b.decorationMgr != 0 {
		w.decoration = wl.create(w.b.decorationMgr, xdgDecorationMgrGet, wl.ifaceXdgToplevelDecoration, uint64(w.xdgToplevel))
		wl.listen(w.decoration, func(opcode uint32, args []uint64) {
			if opcode == xdgDecorationEvConfig && len(args) > 0 && !w.closed {
				w.pendingCSD = argU32(args[0]) == xdgDecorationClientSide
				w.hasPendingCSD = true
			}
		})
	} else if !w.undecorated() {
		// Compositor lacks zxdg_decoration_manager_v1 (e.g. GNOME/Mutter):
		// draw fallback client-side titlebar so windows have title & controls.
		w.csdMode = true
	}

	w.replayToplevelState(w.opts != nil && w.opts.Maximized, w.opts != nil && w.opts.FullScreen)
}

func (w *window) replayToplevelState(maximized, fullscreen bool) {
	if w.closed || w.xdgToplevel == 0 {
		return
	}
	wl := w.b.wl
	if w.title != "" {
		wl.marshalStr(w.xdgToplevel, xdgToplevelSetTitle, w.title)
	}
	if appID := strings.TrimSuffix(w.b.appID, ".desktop"); appID != "" {
		wl.marshalStr(w.xdgToplevel, xdgToplevelSetAppID, appID)
	}
	if w.opts != nil {
		if parent, ok := w.opts.Parent.(*window); ok && parent != nil && !parent.closed && parent.xdgToplevel != 0 {
			wl.call(w.xdgToplevel, xdgToplevelSetParent, uint64(parent.xdgToplevel))
		}
	}
	if w.decoration != 0 {
		mode := uint32(xdgDecorationServerSide)
		if w.undecorated() {
			mode = xdgDecorationClientSide
		}
		wl.call(w.decoration, xdgDecorationSetMode, uint64(mode))
	}
	w.applySizeLimits(false)
	if maximized {
		wl.call(w.xdgToplevel, xdgToplevelSetMaximized)
	}
	if fullscreen {
		wl.call(w.xdgToplevel, xdgToplevelSetFullscreen, 0)
	}
}

func (w *window) createLayerSurface() {
	wl := w.b.wl
	w.isOverlay = overlayWindow(w.opts)
	ns := cstring("etch-panel")
	var pin runtime.Pinner
	pin.Pin(&ns[0])
	// Layer 3 = overlay (above fullscreen windows, out of taskbar).
	w.layerSurface = wl.create(w.b.layerShell, layerShellGetLayerSurface, wl.ifaceLayerSurface,
		uint64(w.surface),
		0, // nil output = compositor chooses focused output
		3, // ZWLR_LAYER_SHELL_V1_LAYER_OVERLAY
		uint64(uintptr(unsafe.Pointer(&ns[0]))),
	)
	pin.Unpin()
	if w.layerSurface == 0 {
		return
	}
	if w.opts != nil && !w.opts.Center && (w.opts.X != 0 || w.opts.Y != 0) {
		w.layerX, w.layerY, w.hasLayerPos = w.opts.X, w.opts.Y, true
	}
	w.replayLayerState(!w.isOverlay && w.opts != nil && w.opts.Focusable)

	wl.listen(w.layerSurface, func(opcode uint32, args []uint64) {
		switch opcode {
		case 0: // configure(serial, width, height)
			if len(args) < 3 || w.closed || w.unmapSync != 0 {
				return
			}
			serial := argU32(args[0])
			cw, ch := int(argU32(args[1])), int(argU32(args[2]))
			wl.call(w.layerSurface, layerSurfaceAckConfigure, uint64(serial))
			first := !w.configured
			w.configured = true
			resized := false
			if cw > 0 && ch > 0 && (cw != w.width || ch != w.height) {
				w.width, w.height = cw, ch
				resized = true
			}
			w.finishConfigure(first, resized)
		case 1: // closed
			w.Close()
		}
	})
}

func (w *window) replayLayerState(takeKeyboard bool) {
	if w.layerSurface == 0 || w.closed {
		return
	}
	wl := w.b.wl
	wl.call(w.layerSurface, layerSurfaceSetSize, uint64(uint32(max(w.width, 1))), uint64(uint32(max(w.height, 1))))
	if w.isOverlay {
		// Overlays ignore panel exclusive zones so they can sit anywhere on the output.
		wl.call(w.layerSurface, layerSurfaceSetExclusiveZone, int32Arg(-1))
	}
	if w.hasLayerPos {
		wl.call(w.layerSurface, layerSurfaceSetAnchor, layerAnchorTopLeft)
		wl.call(w.layerSurface, layerSurfaceSetMargin, int32Arg(int32(w.layerY)), 0, 0, int32Arg(int32(w.layerX)))
	}
	w.applyLayerKeyboard(takeKeyboard)
}

func (w *window) applyLayerKeyboard(take bool) {
	if w.layerSurface == 0 || w.closed {
		return
	}
	wl := w.b.wl
	ver := wl.proxyGetVersion(w.layerSurface)
	var kbd uint32
	switch {
	case w.isOverlay:
		if ver >= 4 {
			kbd = 2 // on_demand: overlays never steal focus automatically
		}
	case take:
		kbd = 1 // exclusive: launcher panels take keyboard when shown
	case ver >= 4:
		kbd = 2 // on_demand for ShowInactive
	}
	wl.call(w.layerSurface, layerSurfaceSetKeyboardInter, uint64(kbd))
}

func (w *window) createPopup(f driver.Flyout) {
	wl := w.b.wl
	parent, _ := w.opts.Parent.(*window)
	var parentXdg, parentLayer uintptr
	if parent != nil && !parent.closed {
		parentXdg = parent.xdgSurface
		parentLayer = parent.layerSurface
	}
	if parentXdg == 0 && parentLayer == 0 {
		// xdg_popup requires either an xdg_surface parent or a layer_surface
		// parent; fall back to a toplevel rather than triggering a protocol error.
		w.createToplevel()
		return
	}
	w.b.abortActivePopup()
	if f.Focusable {
		for _, other := range w.b.windows {
			if other != w && !other.closed && other.xdgPopup != 0 &&
				other.opts != nil && other.opts.Flyout != nil && other.opts.Flyout.Focusable {
				other.Close()
			}
		}
	}
	if parent != nil && !parent.closed {
		f.Anchor.Y += parent.csdHeight()
	}
	pos := w.b.buildPositioner(f, w.width, w.height)
	w.xdgPopup = wl.create(w.xdgSurface, xdgSurfaceGetPopup, wl.ifaceXdgPopup, uint64(parentXdg), uint64(pos))
	wl.marshalDestroy(pos, wlOpDestroy)
	if parentXdg == 0 && parentLayer != 0 {
		wl.call(parentLayer, layerSurfaceGetPopup, uint64(w.xdgPopup))
	}
	if serial := w.b.grabSerial(); f.Focusable && w.b.seat != 0 && serial != 0 {
		wl.call(w.xdgPopup, xdgPopupGrab, uint64(w.b.seat), uint64(serial))
	}
	wl.listen(w.xdgPopup, func(opcode uint32, args []uint64) {
		switch opcode {
		case xdgPopupEvConfigure:
			if len(args) >= 4 {
				pw, ph := int(argI32(args[2])), int(argI32(args[3]))
				if pw > 0 && ph > 0 {
					w.pendingW, w.pendingH = pw, ph
					w.pendingConf = true
				}
			}
		case xdgPopupEvDone:
			if w.closed {
				return
			}
			if w.h == nil || w.h.ShouldClose() {
				w.Close()
			} else {
				w.Hide()
			}
		}
	})
}

func xdgPositionerAnchor(g driver.Gravity) uint32 {
	switch {
	case g.X < 0 && g.Y < 0:
		return 5 // top_left
	case g.X == 0 && g.Y < 0:
		return 1 // top
	case g.X > 0 && g.Y < 0:
		return 7 // top_right
	case g.X < 0 && g.Y == 0:
		return 3 // left
	case g.X > 0 && g.Y == 0:
		return 4 // right
	case g.X < 0 && g.Y > 0:
		return 6 // bottom_left
	case g.X == 0 && g.Y > 0:
		return 2 // bottom
	case g.X > 0 && g.Y > 0:
		return 8 // bottom_right
	default:
		return 0 // none (center)
	}
}

func (b *Backend) buildPositioner(f driver.Flyout, width, height int) uintptr {
	wl := b.wl
	pos := wl.create(b.xdgWmBase, xdgWmBaseCreatePositioner, wl.ifaceXdgPositioner)
	wl.call(pos, xdgPositionerSetSize, int32Arg(int32(max(width, 1))), int32Arg(int32(max(height, 1))))
	ax, ay := int32(f.Anchor.X), int32(f.Anchor.Y)
	aw, ah := int32(max(f.Anchor.Width, 1)), int32(max(f.Anchor.Height, 1))
	wl.call(pos, xdgPositionerSetAnchorRect, int32Arg(ax), int32Arg(ay), int32Arg(aw), int32Arg(ah))
	ra, wa, dx, dy := f.Gravities()
	// xdg_positioner.gravity is the direction the popup extends toward, which is
	// opposite the popup corner (wa) pinned to the anchor point (ra).
	wl.call(pos, xdgPositionerSetAnchor, uint64(xdgPositionerAnchor(ra)))
	wl.call(pos, xdgPositionerSetGravity, uint64(xdgPositionerAnchor(driver.Gravity{X: -wa.X, Y: -wa.Y})))
	wl.call(pos, xdgPositionerSetConstraintAdjustment, xdgConstraintAll)
	if dx != 0 || dy != 0 {
		wl.call(pos, xdgPositionerSetOffset, int32Arg(int32(dx)), int32Arg(int32(dy)))
	}
	return pos
}

func (w *window) handleSurfaceEvent(opcode uint32, args []uint64) {
	switch opcode {
	case 0: // enter(output)
		if len(args) > 0 {
			out := argPtr(args[0])
			w.outputs[out] = true
			if w.fractionalScale == 0 {
				w.syncOutputScale()
			}
		}
	case 1: // leave(output)
		if len(args) > 0 {
			delete(w.outputs, argPtr(args[0]))
			if w.fractionalScale == 0 {
				w.syncOutputScale()
			}
		}
	case 2: // preferred_buffer_scale(factor)
		if w.fractionalScale == 0 && len(args) > 0 {
			if f := argI32(args[0]); f > 0 {
				w.updateScale(float64(f))
			}
		}
	}
}

func (w *window) syncOutputScale() {
	best := int32(1)
	for outPtr := range w.outputs {
		if o := w.b.outputs[outPtr]; o != nil && o.scale > best {
			best = o.scale
		}
	}
	w.updateScale(float64(best))
}

func (w *window) updateScale(s float64) {
	if s <= 0 || math.Abs(s-w.scale) < 1e-4 {
		return
	}
	w.scale = s
	w.applyViewport()
	w.renderChrome()
	if w.configured {
		w.send(driver.SurfaceEvent{
			Kind:   driver.SurfaceResize,
			Width:  float64(w.width),
			Height: float64(w.height),
			Scale:  w.scale,
		})
	}
}

func (w *window) applyViewport() {
	if w.closed || w.surface == 0 {
		return
	}
	wl := w.b.wl
	if w.viewport != 0 {
		wl.call(w.viewport, wpViewportSetDestination, int32Arg(int32(w.width)), int32Arg(int32(w.height)))
	} else if wl.proxyGetVersion(w.surface) >= 3 {
		sc := max(int32(math.Round(w.scale)), 1)
		wl.call(w.surface, wlSurfaceSetBufferScale, int32Arg(sc))
	}
}

func (w *window) handleToplevelEvent(opcode uint32, args []uint64) {
	switch opcode {
	case 0: // configure(width, height, states)
		if len(args) < 3 {
			return
		}
		w.pendingW = int(argI32(args[0]))
		w.pendingH = int(argI32(args[1]))
		states := readWLArrayU32(argPtr(args[2]))
		w.pendingMax = false
		w.pendingFS = false
		w.pendingAct = false
		w.pendingTiled = false
		w.pendingSusp = false
		for _, st := range states {
			switch st {
			case xdgStateMaximized:
				w.pendingMax = true
			case xdgStateFullscreen:
				w.pendingFS = true
			case xdgStateActivated:
				w.pendingAct = true
			case xdgStateTiledLeft, xdgStateTiledRight, xdgStateTiledTop, xdgStateTiledBottom:
				w.pendingTiled = true
			case xdgStateSuspended:
				w.pendingSusp = true
			}
		}
		w.pendingConf = true
	case 1: // close
		if w.closed {
			return
		}
		if w.h == nil || w.h.ShouldClose() {
			w.Close()
		}
	}
}

func (w *window) handleXdgSurfaceEvent(opcode uint32, args []uint64) {
	if opcode != 0 || len(args) < 1 || w.closed {
		return
	}
	if w.unmapSync != 0 {
		// Ignore stale configures sent by the compositor before it processed
		// our unmap commit (prevents Sway wrong_configure_serial disconnects).
		w.pendingConf = false
		w.hasPendingCSD = false
		return
	}
	serial := argU32(args[0])
	w.b.wl.call(w.xdgSurface, xdgSurfaceAckConfigure, uint64(serial))

	firstConfigure := !w.configured
	w.configured = true

	resized := false
	prevCSDH := w.csdHeight()
	if w.hasPendingCSD {
		w.hasPendingCSD = false
		w.csdMode = w.pendingCSD
	}
	if w.pendingConf {
		w.pendingConf = false
		wasMax, wasFS := w.maximized, w.fullscreen
		w.maximized = w.pendingMax
		w.fullscreen = w.pendingFS
		w.tiled = w.pendingTiled
		w.suspended = w.pendingSusp

		csdH := w.csdHeight()
		if w.pendingW > 0 && w.pendingH > 0 {
			contentW := w.pendingW
			contentH := max(w.pendingH-csdH, 1)
			if contentW != w.width || contentH != w.height {
				w.width = contentW
				w.height = contentH
				resized = true
			}
			if !w.maximized && !w.fullscreen {
				w.normalW = w.width
				w.normalH = w.height
			}
		} else if (wasMax || wasFS) && !w.maximized && !w.fullscreen && w.normalW > 0 && w.normalH > 0 {
			if w.normalW != w.width || w.normalH != w.height {
				w.width = w.normalW
				w.height = w.normalH
				resized = true
			}
		}
		if w.pendingAct && w.minimized {
			w.minimized = false
			if w.h != nil && !w.closed {
				w.h.Restored()
			}
		}

		if w.h != nil {
			if w.maximized != wasMax {
				if w.maximized {
					w.h.Maximized()
				} else {
					w.h.Unmaximized()
				}
			}
			if w.fullscreen != wasFS {
				if w.controls != nil {
					w.controls.setVisible(w.visible && !w.fullscreen)
				}
				if w.fullscreen {
					w.h.EnteredFullScreen()
				} else {
					w.h.LeftFullScreen()
				}
				if w.controls != nil && !w.closed && w.h != nil {
					w.h.TitleBarChanged()
				}
			}
		}
		w.setFocused(w.pendingAct)
	}

	if w.csdHeight() != prevCSDH {
		w.applySizeLimits(false)
	}
	w.finishConfigure(firstConfigure, resized)
}

func (w *window) finishConfigure(first, resized bool) {
	w.applyViewport()
	w.applyOpaqueRegion()
	w.controls.reposition()
	if w.visible && w.controls != nil {
		w.controls.setVisible(!w.fullscreen)
	}
	w.syncCSD()
	if first || resized {
		if resized && w.h != nil && !w.closed {
			w.h.Resized()
		}
		w.send(driver.SurfaceEvent{
			Kind:   driver.SurfaceResize,
			Width:  float64(w.width),
			Height: float64(w.height),
			Scale:  w.scale,
		})
	}
	if first && w.visible {
		w.send(driver.SurfaceEvent{Kind: driver.SurfaceShown})
	}
	if w.frameRequested {
		w.armFrameCallback()
	}
}

func (w *window) applyOpaqueRegion() {
	if w.closed || w.surface == 0 || w.b.compositor == 0 {
		return
	}
	wl := w.b.wl
	if !w.opaque {
		wl.call(w.surface, wlSurfaceSetOpaqueRegion, 0)
		return
	}
	reg := wl.create(w.b.compositor, wlCompositorCreateRegion, wl.ifaceRegion)
	if reg == 0 {
		return
	}
	wl.call(reg, wlRegionAdd, 0, 0, int32Arg(int32(w.width)), int32Arg(int32(w.height)))
	wl.call(w.surface, wlSurfaceSetOpaqueRegion, uint64(reg))
	wl.marshalDestroy(reg, wlOpDestroy)
}

func (w *window) armFrameCallback() {
	if w.closed || w.surface == 0 || !w.configured {
		return
	}
	if !w.visible && w.firstFrameDone {
		// Already-mapped windows unmap on Hide(); never present while hidden
		// or Wayland kills the connection with xdg_surface error 3.
		return
	}
	// On Wayland, wl_surface.frame never fires for an unmapped/bufferless surface
	// (initial map before FirstFrame, or remap after Hide()). Drive those frames
	// with the loop timer so the surface attaches a buffer and maps immediately.
	if driver.PacingUncapped || !w.firstFrameDone || w.unmapped {
		w.frameImmediate = true
		w.b.loop.armFrameTimer(time.Microsecond)
		return
	}
	if w.frameCallback != 0 {
		return
	}
	wl := w.b.wl
	cb := wl.create(w.surface, wlSurfaceFrame, wl.ifaceCallback)
	w.frameCallback = cb
	wl.listen(cb, func(opcode uint32, _ []uint64) {
		if opcode != 0 {
			return
		}
		wl.destroyProxy(cb)
		if w.frameCallback == cb {
			w.frameCallback = 0
		}
		w.deliverFrame(true)
	})
	wl.commit(w.surface)
	wl.displayFlush(w.b.display)
}

func (w *window) deliverFrame(paced bool) {
	if w.closed || !w.frameRequested || w.h == nil || !w.configured {
		return
	}
	if !w.visible && w.firstFrameDone {
		return
	}
	w.frameRequested = false
	w.frameImmediate = false
	if w.visible {
		w.unmapped = false
	}
	ts := driver.MonotonicNow()
	var period, targetPresent time.Duration
	if rr := w.RefreshRate(); rr > 0 {
		period = time.Duration(float64(time.Second) / rr)
		targetPresent = ts + period
	}
	out := w.h.SurfaceEvent(driver.SurfaceEvent{
		Kind:          driver.SurfaceFrame,
		Paced:         paced,
		Timestamp:     ts,
		TargetPresent: targetPresent,
		RefreshPeriod: period,
	})
	w.frameDeferred = out == driver.OutcomeDeferred
}

// exportForeignHandle requests a zxdg_exported_v2 handle for Portal dialogs.
func (w *window) exportForeignHandle(ready func(parentID string, unexport func())) {
	if w == nil || w.closed || !w.visible || w.surface == 0 || w.xdgToplevel == 0 || w.b.exporterV2 == 0 {
		ready("", nil)
		return
	}
	wl := w.b.wl
	exp := wl.create(w.b.exporterV2, xdgExporterExportToplevel, wl.ifaceXdgExportedV2, uint64(w.surface))
	if exp == 0 {
		ready("", nil)
		return
	}
	var done, unexported bool
	unexport := func() {
		if unexported {
			return
		}
		unexported = true
		delete(w.pendingExports, exp)
		if w.b.display != 0 {
			wl.marshalDestroy(exp, wlOpDestroy)
			wl.displayFlush(w.b.display)
		}
	}
	if w.pendingExports == nil {
		w.pendingExports = map[uintptr]func(){}
	}
	w.pendingExports[exp] = func() {
		if done {
			return
		}
		done = true
		unexport()
		ready("", nil)
	}
	wl.listen(exp, func(opcode uint32, args []uint64) {
		if opcode != 0 || done || len(args) == 0 {
			return
		}
		done = true
		delete(w.pendingExports, exp)
		handle := goString(argPtr(args[0]))
		if handle == "" {
			unexport()
			ready("", nil)
			return
		}
		ready("wayland:"+handle, unexport)
	})
	wl.displayFlush(w.b.display)
}

// --- driver.Window implementation ---

func (w *window) Handle() uintptr { return w.surface }

func (w *window) Surface() driver.Surface {
	if w.opts != nil && w.opts.Surface {
		return w
	}
	return nil
}

func (w *window) SetTitle(title string) {
	w.title = title
	if w.closed || w.xdgToplevel == 0 {
		return
	}
	w.b.wl.marshalStr(w.xdgToplevel, xdgToplevelSetTitle, title)
	w.csdBar.render()
	w.b.wl.displayFlush(w.b.display)
}

func (w *window) Title() string           { return w.title }
func (*window) SetRepresentedFile(string) {}
func (*window) SetDocumentEdited(bool)    {}
func (w *window) SetBounds(r driver.Rect) {
	if w.layerSurface != 0 && !w.closed {
		wl := w.b.wl
		wl.call(w.layerSurface, layerSurfaceSetAnchor, layerAnchorTopLeft)
		wl.call(w.layerSurface, layerSurfaceSetMargin, int32Arg(int32(r.Y)), 0, 0, int32Arg(int32(r.X)))
		w.layerX, w.layerY, w.hasLayerPos = r.X, r.Y, true
		if r.Width > 0 && r.Height > 0 {
			wl.call(w.layerSurface, layerSurfaceSetSize, uint64(uint32(r.Width)), uint64(uint32(r.Height)))
		}
		wl.commit(w.surface)
		wl.displayFlush(w.b.display)
	}
	w.SetContentBounds(r)
}
func (w *window) Bounds() driver.Rect {
	if w.hasLayerPos {
		return driver.Rect{X: w.layerX, Y: w.layerY, Width: w.width, Height: w.height}
	}
	return driver.Rect{Width: w.width, Height: w.height}
}
func (w *window) ContentBounds() driver.Rect { return w.Bounds() }

func (w *window) SetContentBounds(r driver.Rect) {
	if r.Width <= 0 || r.Height <= 0 {
		return
	}
	w.width = r.Width
	w.height = r.Height
	if !w.maximized && !w.fullscreen {
		w.normalW = r.Width
		w.normalH = r.Height
	}
	w.applyViewport()
	w.applyOpaqueRegion()
	if !w.resizable && w.xdgToplevel != 0 {
		w.applySizeLimits(true)
	}
	w.controls.reposition()
	w.syncCSD()
	if w.configured && !w.closed {
		if w.h != nil {
			w.h.Resized()
		}
		w.send(driver.SurfaceEvent{
			Kind:   driver.SurfaceResize,
			Width:  float64(w.width),
			Height: float64(w.height),
			Scale:  w.scale,
		})
	}
}

func (w *window) applySizeLimits(commit bool) {
	if w.closed || w.xdgToplevel == 0 {
		return
	}
	minS, maxS := w.minSize, w.maxSize
	if !w.resizable {
		minS = driver.Size{Width: w.width, Height: w.height}
		maxS = minS
	}
	csdH := w.csdHeight()
	if minS.Height > 0 {
		minS.Height += csdH
	}
	if maxS.Height > 0 {
		maxS.Height += csdH
	}
	minW, minH := max(minS.Width, 0), max(minS.Height, 0)
	maxW, maxH := max(maxS.Width, 0), max(maxS.Height, 0)
	if maxW > 0 && minW > maxW {
		maxW = minW
	}
	if maxH > 0 && minH > maxH {
		maxH = minH
	}
	wl := w.b.wl
	wl.call(w.xdgToplevel, xdgToplevelSetMinSize,
		int32Arg(int32(minW)), int32Arg(int32(minH)),
	)
	wl.call(w.xdgToplevel, xdgToplevelSetMaxSize,
		int32Arg(int32(maxW)), int32Arg(int32(maxH)),
	)
	if commit && w.configured && w.surface != 0 {
		wl.commit(w.surface)
		wl.displayFlush(w.b.display)
	}
}

func (w *window) SetMinimumSize(s driver.Size) {
	w.minSize = s
	w.applySizeLimits(true)
}

func (w *window) SetMaximumSize(s driver.Size) {
	w.maxSize = s
	w.applySizeLimits(true)
}

func (w *window) SetResizable(v bool) {
	w.resizable = v
	w.applySizeLimits(true)
	w.renderChrome()
}
func (w *window) IsResizable() bool     { return w.resizable }
func (w *window) SetMovable(v bool)     { w.movable = v }
func (w *window) IsMovable() bool       { return w.movable }
func (w *window) SetMinimizable(v bool) { w.minimizable = v; w.renderChrome() }
func (w *window) IsMinimizable() bool   { return w.minimizable }
func (w *window) SetMaximizable(v bool) { w.maximizable = v; w.renderChrome() }
func (w *window) IsMaximizable() bool   { return w.maximizable }
func (w *window) SetClosable(v bool)    { w.closable = v; w.renderChrome() }
func (w *window) IsClosable() bool      { return w.closable }
func (w *window) SetAlwaysOnTop(v bool) { w.alwaysOnTop = v }
func (w *window) IsAlwaysOnTop() bool   { return w.alwaysOnTop }
func (w *window) ShowInactive() {
	w.show(false)
}
func (w *window) IsVisible() bool       { return w.visible && !w.closed }
func (w *window) Blur()                 {}
func (w *window) IsFocused() bool       { return w.focused }
func (w *window) CornerRadius() float64 { return 0 }
func (w *window) IsMinimized() bool     { return w.minimized }
func (w *window) IsMaximized() bool     { return w.maximized }
func (w *window) IsFullScreen() bool    { return w.fullscreen }
func (w *window) Center() {
	if w.layerSurface != 0 && !w.closed {
		wl := w.b.wl
		wl.call(w.layerSurface, layerSurfaceSetAnchor, 0)
		w.hasLayerPos = false
		wl.commit(w.surface)
		wl.displayFlush(w.b.display)
	}
}
func (w *window) SetBackgroundColor(driver.Color) {}
func (w *window) SetOpacity(v float64)            { w.opacity = v }
func (w *window) Opacity() float64                { return w.opacity }
func (w *window) SetHasShadow(v bool)             { w.hasShadow = v }
func (w *window) HasShadow() bool                 { return w.hasShadow }
func (w *window) IgnoresMouseEvents() bool        { return w.ignoreMouse }
func (w *window) SetContentProtection(bool)       {}
func (w *window) SetVibrancy(string)              {}
func (w *window) SetVibrancyTint(*driver.Color)   {}
func (w *window) SetActiveAppearance(bool)        {}
func (w *window) SetWindowButtonsTheme(source string) {
	if w.controls != nil {
		w.controls.themeSource = source
		w.controls.render()
	}
}
func (w *window) SetSkipTaskbar(bool)            {}
func (w *window) SetVisibleOnAllWorkspaces(bool) {}
func (w *window) SetIcon([]byte) error           { return nil }
func (w *window) SetMenu(*driver.Menu)           {}
func (w *window) SetAutoHideMenu(bool)           {}
func (w *window) TitleBar() driver.TitleBar {
	if w.controls == nil || w.fullscreen {
		return driver.TitleBar{}
	}
	tb := driver.TitleBar{Height: w.controls.height, Bottom: w.controls.height}
	if w.controls.leading {
		tb.Left = w.controls.width
	} else {
		tb.Right = w.controls.width
	}
	return tb
}
func (w *window) FlashFrame(bool) {}

func (w *window) Show() {
	w.show(true)
}

func (w *window) show(activate bool) {
	if w.closed {
		return
	}
	wasVisible := w.visible
	w.visible = true
	w.appHid = false
	w.b.appHidden = false
	if w.unmapSync != 0 {
		// Wait for the compositor to process the preceding unmap commit before
		// sending the remap commit, avoiding stale-configure protocol errors.
		w.pendingShow = true
		w.pendingShowAct = activate
		return
	}
	if !w.configured && w.surface != 0 {
		w.completeRemap(activate, true)
	} else {
		if w.layerSurface != 0 {
			w.applyLayerKeyboard(activate && !w.isOverlay && w.opts != nil && w.opts.Focusable)
			if w.surface != 0 {
				w.b.wl.commit(w.surface)
				w.b.wl.displayFlush(w.b.display)
			}
		}
		if w.configured && !wasVisible {
			if w.controls != nil {
				w.controls.setVisible(!w.fullscreen)
			}
			w.syncCSD()
			w.send(driver.SurfaceEvent{Kind: driver.SurfaceShown})
		}
	}
	if activate {
		w.b.activateWithPendingToken(w)
	}
	if w.frameRequested {
		w.armFrameCallback()
	}
}

func (w *window) completeRemap(activate, roundtrip bool) {
	if w.closed || w.surface == 0 {
		return
	}
	// Remapping an unmapped xdg_surface / layer_surface requires replaying
	// desired role state and issuing a fresh bufferless commit + configure +
	// ack_configure sequence before attaching a new buffer.
	if w.opts != nil && w.opts.Flyout != nil && w.xdgPopup == 0 && w.xdgSurface != 0 {
		w.createPopup(*w.opts.Flyout)
	} else if w.xdgToplevel != 0 {
		w.replayToplevelState(w.maximized, w.fullscreen)
	} else if w.layerSurface != 0 {
		w.replayLayerState(activate && !w.isOverlay && w.opts != nil && w.opts.Focusable)
	}
	w.applyOpaqueRegion()
	w.b.wl.commit(w.surface)
	if roundtrip {
		w.b.wl.displayRoundtrip(w.b.display)
	} else {
		w.b.wl.displayFlush(w.b.display)
	}
	if activate {
		w.b.activateWithPendingToken(w)
	}
	if w.frameRequested {
		w.armFrameCallback()
	}
}

func (w *window) Hide() {
	if w.closed || !w.visible {
		return
	}
	if pm := w.b.activePopup; pm != nil && pm.parent == w {
		pm.abort()
	}
	for _, other := range w.b.windows {
		if other != w && !other.closed && other.xdgPopup != 0 && other.opts != nil && other.opts.Parent == driver.Window(w) {
			other.Close()
		}
	}
	w.visible = false
	w.pendingShow = false
	w.frameImmediate = false
	w.frameDeferred = false
	wl := w.b.wl
	if w.frameCallback != 0 {
		wl.destroyProxy(w.frameCallback)
		w.frameCallback = 0
	}
	w.controls.setVisible(false)
	w.csdBar.setVisible(false)
	if w.xdgPopup != 0 {
		// Destroy the xdg_popup role on Hide so a reusable flyout creates a
		// fresh popup on Show() instead of remapping a defunct role.
		wl.marshalDestroy(w.xdgPopup, wlOpDestroy)
		w.xdgPopup = 0
		w.configured = false
		w.unmapped = true
	}
	// Detach buffer to unmap surface on Wayland; once a buffer has been mapped,
	// both xdg-shell and wlr-layer-shell reset configured state on unmap and
	// require a fresh commit + configure + ack_configure before remapping.
	needSync := (w.xdgSurface != 0 || w.layerSurface != 0) && w.firstFrameDone
	if needSync {
		w.configured = false
		w.unmapped = true
	}
	wl.unmap(w.b.display, w.surface)
	if needSync {
		if w.unmapSync != 0 {
			wl.destroyProxy(w.unmapSync)
			w.unmapSync = 0
		}
		if cb := wl.sync(w.b.display); cb != 0 {
			w.unmapSync = cb
			wl.listen(cb, func(opcode uint32, _ []uint64) {
				if opcode != 0 {
					return
				}
				wl.destroyProxy(cb)
				if w.unmapSync == cb {
					w.unmapSync = 0
				}
				if !w.closed && w.pendingShow {
					act := w.pendingShowAct
					w.pendingShow = false
					w.completeRemap(act, false)
				}
			})
			wl.displayFlush(w.b.display)
		}
	}
	w.send(driver.SurfaceEvent{Kind: driver.SurfaceHidden})
}

func (w *window) Focus() {
	if w.closed || w.surface == 0 {
		return
	}
	w.b.activateWithPendingToken(w)
}

func (w *window) Minimize() {
	if w.closed || w.xdgToplevel == 0 {
		return
	}
	wasMin := w.minimized
	w.minimized = true
	w.b.wl.call(w.xdgToplevel, xdgToplevelSetMinimized)
	w.b.wl.displayFlush(w.b.display)
	if !wasMin && w.h != nil && !w.closed {
		w.h.Minimized()
	}
}

func (w *window) Maximize() {
	if w.closed || w.xdgToplevel == 0 {
		return
	}
	w.b.wl.call(w.xdgToplevel, xdgToplevelSetMaximized)
	w.b.wl.displayFlush(w.b.display)
}

func (w *window) Unmaximize() {
	if w.closed || w.xdgToplevel == 0 {
		return
	}
	w.b.wl.call(w.xdgToplevel, xdgToplevelUnsetMaximized)
	w.b.wl.displayFlush(w.b.display)
}

func (w *window) Restore() {
	if w.fullscreen {
		w.SetFullScreen(false)
	}
	if w.maximized {
		w.Unmaximize()
	}
	if w.minimized {
		w.minimized = false
		w.b.activateWithPendingToken(w)
		if w.h != nil && !w.closed {
			w.h.Restored()
		}
	}
}

func (w *window) SetFullScreen(v bool) {
	if w.closed || w.xdgToplevel == 0 {
		return
	}
	if v {
		w.b.wl.call(w.xdgToplevel, xdgToplevelSetFullscreen, 0)
	} else {
		w.b.wl.call(w.xdgToplevel, xdgToplevelUnsetFullscreen)
	}
	w.b.wl.displayFlush(w.b.display)
}

func (w *window) SetIgnoreMouseEvents(v bool) {
	w.ignoreMouse = v
	w.applyInputRegion()
}

// SetInputRegion implements driver.InputRegionWindow via wl_surface.set_input_region.
// SetIgnoreMouseEvents(true) takes precedence while enabled.
func (w *window) SetInputRegion(region []driver.Rect) {
	if region == nil {
		w.inputRegion = nil
		w.hasInputRegion = false
	} else {
		w.inputRegion = append([]driver.Rect(nil), region...)
		w.hasInputRegion = true
	}
	w.applyInputRegion()
}

func (w *window) applyInputRegion() {
	if w.controls != nil {
		w.controls.setIgnoreMouse(w.ignoreMouse)
	}
	if w.closed || w.surface == 0 || w.b.compositor == 0 {
		return
	}
	wl := w.b.wl
	if !w.ignoreMouse && !w.hasInputRegion {
		wl.call(w.surface, wlSurfaceSetInputRegion, 0)
		wl.commit(w.surface)
		wl.displayFlush(w.b.display)
		return
	}
	reg := wl.create(w.b.compositor, wlCompositorCreateRegion, wl.ifaceRegion)
	if reg == 0 {
		return
	}
	if !w.ignoreMouse {
		for _, r := range w.inputRegion {
			if r.Width > 0 && r.Height > 0 {
				wl.call(reg, wlRegionAdd,
					int32Arg(int32(r.X)), int32Arg(int32(r.Y)),
					int32Arg(int32(r.Width)), int32Arg(int32(r.Height)),
				)
			}
		}
	}
	wl.call(w.surface, wlSurfaceSetInputRegion, uint64(reg))
	wl.marshalDestroy(reg, wlOpDestroy)
	wl.commit(w.surface)
	wl.displayFlush(w.b.display)
}

func (w *window) undecorated() bool {
	if w.opts == nil {
		return false
	}
	return w.opts.Frameless || w.opts.TitleBarStyle == "hidden" || w.opts.TitleBarStyle == "hiddenInset"
}

func (w *window) resizeEdgeAt(x, y float64) uint32 {
	csd := w != nil && w.wantsCSD()
	if w == nil || w.closed || w.xdgToplevel == 0 || (!w.undecorated() && !csd) || !w.resizable || w.maximized || w.fullscreen || w.tiled {
		return xdgResizeEdgeNone
	}
	const inset, corner = 6.0, 14.0
	fw, fh := float64(w.width), float64(w.height)
	top, bottom := !csd && y < inset, y >= fh-inset
	left, right := x < inset, x >= fw-inset
	if !top && !bottom && !left && !right {
		return xdgResizeEdgeNone
	}
	top = !csd && (top || (left || right) && y < corner)
	bottom = bottom || (left || right) && y >= fh-corner
	left = left || (top || bottom) && x < corner
	right = right || (top || bottom) && x >= fw-corner
	var edge uint32
	if top {
		edge |= xdgResizeEdgeTop
	} else if bottom {
		edge |= xdgResizeEdgeBottom
	}
	if left {
		edge |= xdgResizeEdgeLeft
	} else if right {
		edge |= xdgResizeEdgeRight
	}
	return edge
}

func resizeEdgeCursor(edge uint32) driver.Cursor {
	switch edge {
	case xdgResizeEdgeTop:
		return driver.CursorResizeN
	case xdgResizeEdgeBottom:
		return driver.CursorResizeS
	case xdgResizeEdgeLeft:
		return driver.CursorResizeW
	case xdgResizeEdgeRight:
		return driver.CursorResizeE
	case xdgResizeEdgeTopLeft, xdgResizeEdgeBottomRight:
		return driver.CursorResizeNWSE
	case xdgResizeEdgeTopRight, xdgResizeEdgeBottomLeft:
		return driver.CursorResizeNESW
	default:
		return driver.CursorDefault
	}
}

func (w *window) startResize(edge uint32) {
	if w.closed || w.xdgToplevel == 0 || edge == xdgResizeEdgeNone || w.b.seat == 0 || w.b.lastButtonSerial == 0 {
		return
	}
	w.b.wl.call(w.xdgToplevel, xdgToplevelResize, uint64(w.b.seat), uint64(w.b.lastButtonSerial), uint64(edge))
	w.b.wl.displayFlush(w.b.display)
}

func (w *window) SetProgressBar(state string, value float64) {
	w.b.setProgress(state, value)
}

func (w *window) StartDrag() {
	if w.closed || !w.movable || w.xdgToplevel == 0 || w.b.seat == 0 || w.b.lastButtonSerial == 0 {
		return
	}
	w.b.wl.call(w.xdgToplevel, xdgToplevelMove, uint64(w.b.seat), uint64(w.b.lastButtonSerial))
	w.b.wl.displayFlush(w.b.display)
}

func (w *window) TitleBarDoubleClicked() {
	if w.maximized {
		w.Unmaximize()
	} else if w.maximizable {
		w.Maximize()
	}
}

func (w *window) PlaceFlyout(f driver.Flyout, size driver.Size) {
	if w.closed || w.xdgPopup == 0 {
		return
	}
	reqW, reqH := w.width, w.height
	if size.Width > 0 && size.Height > 0 {
		reqW, reqH = size.Width, size.Height
	}
	wl := w.b.wl
	if wl.proxyGetVersion(w.xdgPopup) >= 3 {
		if parent, ok := w.opts.Parent.(*window); ok && parent != nil && !parent.closed {
			f.Anchor.Y += parent.csdHeight()
		}
		pos := w.b.buildPositioner(f, reqW, reqH)
		w.b.popupRepositionToken++
		wl.call(w.xdgPopup, xdgPopupReposition, uint64(pos), uint64(w.b.popupRepositionToken))
		wl.marshalDestroy(pos, wlOpDestroy)
		wl.displayFlush(w.b.display)
	}
}

func (w *window) Close() {
	if w.closed {
		return
	}
	// Close any active context popup menu or child xdg_popup first so Wayland
	// never sees a parent destroyed while a child xdg_popup is still alive.
	if pm := w.b.activePopup; pm != nil && pm.parent == w {
		pm.abort()
	}
	for _, other := range w.b.windows {
		if other != w && !other.closed && other.xdgPopup != 0 && other.opts != nil && other.opts.Parent == driver.Window(w) {
			other.Close()
		}
	}
	wasFocused := w.focused
	w.focused = false
	w.closed = true
	wl := w.b.wl

	for _, cancel := range w.pendingExports {
		cancel()
	}
	w.pendingExports = nil
	w.b.touchPts.removeWindow(w)

	if w.b.pointerFocus == w {
		w.b.pointerFocus = nil
	}
	if w.b.keyboardFocus == w {
		w.b.stopKeyRepeat()
		w.b.keyboardFocus = nil
	}
	if w.b.textInputFocus == w {
		w.b.textInputFocus = nil
	}
	if w.b.clip != nil {
		w.b.clip.cancelDrag(w)
		if w.b.clip.dndWindow == w {
			w.b.clip.dndWindow = nil
		}
	}
	if w.b.atspi != nil {
		w.b.atspi.UnregisterWindow(w.id)
	}
	delete(w.b.windows, w.surface)
	w.pendingShow = false

	if w.frameCallback != 0 {
		wl.destroyProxy(w.frameCallback)
		w.frameCallback = 0
	}
	if w.unmapSync != 0 {
		wl.destroyProxy(w.unmapSync)
		w.unmapSync = 0
	}
	if w.controls != nil {
		w.controls.destroy()
		w.controls = nil
	}
	if w.csdBar != nil {
		w.csdBar.destroy()
		w.csdBar = nil
	}
	if w.shm != nil {
		w.shm.destroy(wl)
		w.shm = nil
	}
	for _, p := range []*uintptr{
		&w.decoration, &w.fractionalScale, &w.viewport,
		&w.xdgToplevel, &w.xdgPopup,
	} {
		wl.marshalDestroy(*p, wlOpDestroy)
		*p = 0
	}
	wl.marshalDestroy(w.layerSurface, layerSurfaceDestroy)
	w.layerSurface = 0
	wl.marshalDestroy(w.xdgSurface, wlOpDestroy)
	w.xdgSurface = 0
	wl.marshalDestroy(w.surface, wlOpDestroy)
	w.surface = 0
	wl.displayFlush(w.b.display)

	if w.h != nil {
		w.h.Closed()
	}
	if wasFocused && w.b.h != nil && !(appController{w.b}).IsActive() {
		w.b.h.DidResignActive()
	}
}

// --- driver.RenderHost & driver.DamageHost implementation ---

func (w *window) Caps() driver.HostCaps {
	return driver.CapDisplayLink | driver.CapNativeDamage | driver.CapImmediateFrames
}

func (w *window) Native() driver.SurfaceNative {
	if w.closed {
		return driver.SurfaceNative{}
	}
	return driver.SurfaceNative{
		Composed:       w.opts != nil && (w.opts.Transparent || w.opts.Flyout != nil),
		WaylandDisplay: w.b.display,
		WaylandSurface: w.surface,
	}
}

func (w *window) Size() (width, height, scale float64) {
	return float64(w.width), float64(w.height), w.scale
}

func (w *window) RefreshRate() float64 {
	best := 0.0
	for outPtr := range w.outputs {
		if o := w.b.outputs[outPtr]; o != nil && o.refreshHz > best {
			best = o.refreshHz
		}
	}
	if best == 0 {
		for _, o := range w.b.outputs {
			if o.refreshHz > best {
				best = o.refreshHz
			}
		}
	}
	return best
}

func (w *window) Occluded() bool                  { return !w.visible || w.minimized || w.suspended }
func (*window) WideGamut() bool                   { return false }
func (*window) ShowsMaterial() bool               { return false }
func (*window) SetFrameRate(float64)              {}
func (*window) SetResidency(driver.ResidencyTier) {}
func (*window) SetBackground(driver.Color)        {}

func (w *window) SetOpaque(opaque bool) {
	if w.opaque == opaque {
		return
	}
	w.opaque = opaque
	w.applyOpaqueRegion()
}

func (w *window) FirstFrame() { w.firstFrameDone = true }

func (w *window) RequestFrame(urgency driver.FrameUrgency) {
	if w.closed {
		return
	}
	w.frameRequested = true
	if !w.configured || (!w.visible && w.firstFrameDone) {
		// Hold the request until Show() -> ack_configure completes; firing
		// while hidden/unconfigured causes Vulkan to attach a buffer to an
		// unconfigured xdg_surface (fatal Wayland protocol error 3).
		return
	}
	if urgency == driver.FrameImmediate {
		w.frameImmediate = true
		w.b.loop.armFrameTimer(time.Microsecond)
		return
	}
	w.armFrameCallback()
}

func (w *window) FrameNow() {
	if w.closed || !w.frameDeferred {
		return
	}
	w.frameDeferred = false
	w.frameRequested = true
	w.deliverFrame(false)
}

func (w *window) PresentPixels(pix []byte, stride, width, height int) {
	w.PresentDamage(pix, stride, width, height, nil)
}

func (w *window) PresentDamage(pix []byte, stride, width, height int, damage []image.Rectangle) {
	if w.closed || !w.configured || w.surface == 0 || w.b.shm == 0 || width <= 0 || height <= 0 {
		return
	}
	if w.shm == nil {
		w.shm = newShmSwapchain()
	}
	w.applyViewport()
	w.shm.present(w.b.wl, w.b.shm, w.surface, pix, stride, width, height, w.opaque, damage)
	w.b.wl.displayFlush(w.b.display)
}

// --- driver.SurfaceInput implementation ---

func (w *window) SetCursor(c driver.Cursor) {
	w.cursor = c
	if w.b.pointerFocus == w && w.resizeEdge == xdgResizeEdgeNone {
		w.b.applyCursor(c)
	}
}

func (w *window) SetTextInput(t driver.TextInputState) {
	if w.textInputState.Active && (!t.Active || w.textInputState.Client != t.Client || t.NoInputMethod) {
		w.clientComposition.Reset()
	}
	w.textInputState = t
	if w.b.textInputFocus == w {
		w.b.syncTextInput(w)
	}
}

func (w *window) UpdateAccessibility(tree *driver.AccessTree) {
	if w.b.atspi != nil && !w.closed {
		w.b.atspi.UpdateTree(w.id, w.title, tree)
	}
}

func (w *window) ApplyAccessibilityDelta(delta *driver.AccessDelta) {
	if w.b.atspi != nil && !w.closed {
		w.b.atspi.ApplyDelta(w.id, w.title, delta)
	}
}

func (w *window) StartDataDrag(req driver.DragRequest) { w.b.clip.startDrag(w, req) }
func (w *window) CancelDataDrag()                      { w.b.clip.cancelDrag(w) }
func (*window) SetDropFormats([]transfer.Format)       {}
