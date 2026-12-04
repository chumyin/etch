//go:build linux && !android && (amd64 || arm64)

package linux

import (
	"image"
	"math"
	"runtime"
	"strings"
	"time"
	"unsafe"

	"github.com/ekesti/etch/internal/os/driver"
	"github.com/ekesti/etch/sys/transfer"
)

const (
	// xdg_toplevel::state values.
	xdgStateMaximized  = 1
	xdgStateFullscreen = 2
	xdgStateResizing   = 3
	xdgStateActivated  = 4

	// zxdg_toplevel_decoration_v1::mode values.
	xdgDecorationClientSide = 1
	xdgDecorationServerSide = 2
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

	title       string
	width       int
	height      int
	scale       float64 // exact scale factor (e.g. 1.0, 1.25, 1.5, 2.0)
	configured  bool
	visible     bool
	focused     bool
	minimized   bool
	maximized   bool
	fullscreen  bool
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

	pendingW    int
	pendingH    int
	pendingMax  bool
	pendingFS   bool
	pendingAct  bool
	pendingConf bool

	// Frame pacing state.
	frameRequested bool
	frameDeferred  bool
	cursor         driver.Cursor
	textInputOn    bool
	textInputState driver.TextInputState

	// Software presentation fallback.
	shm *shmSwapchain

	// Optional hidden-titlebar window buttons overlay.
	controls *windowButtonsOverlay

	// Touch gesture synthesizer (tap/scroll/pinch).
	touch driver.TouchGesture

	// Outputs the surface currently overlaps.
	outputs map[uintptr]bool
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
	if w.opacity <= 0 {
		w.opacity = 1
	}

	wl := b.wl
	w.surface = wl.marshal(b.compositor, 0 /* WL_COMPOSITOR_CREATE_SURFACE */, wl.ifaceSurface, wl.proxyGetVersion(b.compositor), 0, 0)
	if w.surface == 0 {
		return nil, errWayland("wl_compositor_create_surface failed")
	}
	b.windows[w.surface] = w

	wl.listen(w.surface, w.handleSurfaceEvent)

	if b.fractionalScaleMgr != 0 {
		w.fractionalScale = wl.marshal(b.fractionalScaleMgr, 1 /* get_fractional_scale */, wl.ifaceFractionalScale, 1, 0,
			0, uint64(w.surface),
		)
		wl.listen(w.fractionalScale, func(opcode uint32, args []uint64) {
			if opcode == 0 && len(args) > 0 { // preferred_scale (scale * 120)
				if s := float64(argU32(args[0])) / 120.0; s > 0 {
					w.updateScale(s)
				}
			}
		})
	}
	if b.viewporter != 0 {
		w.viewport = wl.marshal(b.viewporter, 1 /* get_viewport */, wl.ifaceViewport, 1, 0,
			0, uint64(w.surface),
		)
	}

	if (opts.Panel || overlayWindow(opts)) && b.layerShell != 0 {
		w.createLayerSurface()
	} else {
		w.xdgSurface = wl.marshal(b.xdgWmBase, 2 /* get_xdg_surface */, wl.ifaceXdgSurface, wl.proxyGetVersion(b.xdgWmBase), 0,
			0, uint64(w.surface),
		)
		wl.listen(w.xdgSurface, w.handleXdgSurfaceEvent)

		if opts.Flyout != nil {
			w.createPopup(*opts.Flyout)
		} else {
			w.createToplevel()
		}
	}

	w.applyOpaqueRegion()
	w.initTitleBarControls()
	wl.marshal(w.surface, 6 /* WL_SURFACE_COMMIT */, 0, wl.proxyGetVersion(w.surface), 0)
	// Roundtrip so the compositor sends the initial xdg_surface.configure
	// (and fractional scale) before callers attach a Vulkan swapchain or
	// software wl_shm buffer (xdg-shell requires ack_configure before attach).
	wl.displayRoundtrip(b.display)

	if b.atspi != nil {
		b.atspi.RegisterWindow(w.id, w.title, func(ev driver.SurfaceEvent) {
			if !w.closed && w.h != nil {
				w.h.SurfaceEvent(ev)
			}
		})
		if b.atspi.Enabled() && w.h != nil {
			w.h.SurfaceEvent(driver.SurfaceEvent{Kind: driver.AccessibilityOn})
		}
	}

	return w, nil
}

func (w *window) createToplevel() {
	wl := w.b.wl
	w.xdgToplevel = wl.marshal(w.xdgSurface, 1 /* get_toplevel */, wl.ifaceXdgToplevel, wl.proxyGetVersion(w.xdgSurface), 0, 0)
	wl.listen(w.xdgToplevel, w.handleToplevelEvent)

	if w.title != "" {
		w.SetTitle(w.title)
	}
	appID := strings.TrimSuffix(w.b.appID, ".desktop")
	if appID != "" {
		wl.marshalStr(w.xdgToplevel, 3 /* set_app_id */, appID)
	}
	if parent, ok := w.opts.Parent.(*window); ok && parent != nil && parent.xdgToplevel != 0 {
		wl.marshal(w.xdgToplevel, 1 /* set_parent */, 0, wl.proxyGetVersion(w.xdgToplevel), 0,
			uint64(parent.xdgToplevel),
		)
	}
	if w.opts.MinSize.Width > 0 || w.opts.MinSize.Height > 0 {
		w.SetMinimumSize(w.opts.MinSize)
	}
	if w.opts.MaxSize.Width > 0 || w.opts.MaxSize.Height > 0 {
		w.SetMaximumSize(w.opts.MaxSize)
	}

	if w.b.decorationMgr != 0 {
		w.decoration = wl.marshal(w.b.decorationMgr, 1 /* get_toplevel_decoration */, wl.ifaceXdgToplevelDecoration, 1, 0,
			0, uint64(w.xdgToplevel),
		)
		mode := uint32(xdgDecorationServerSide)
		if w.opts.Frameless || w.opts.TitleBarStyle == "hidden" || w.opts.TitleBarStyle == "hiddenInset" {
			mode = xdgDecorationClientSide
		}
		wl.marshal(w.decoration, 1 /* set_mode */, 0, 1, 0, uint64(mode))
	}

	if w.opts.Maximized {
		w.Maximize()
	}
	if w.opts.FullScreen {
		w.SetFullScreen(true)
	}
}

func (w *window) createLayerSurface() {
	wl := w.b.wl
	ns := cstring("etch-panel")
	// Layer 3 = overlay (above fullscreen windows, out of taskbar).
	w.layerSurface = wl.marshal(w.b.layerShell, 0 /* get_layer_surface */, wl.ifaceLayerSurface, wl.proxyGetVersion(w.b.layerShell), 0,
		0,
		uint64(w.surface),
		0, // nil output = compositor chooses focused output
		3, // ZWLR_LAYER_SHELL_V1_LAYER_OVERLAY
		uint64(uintptr(unsafe.Pointer(&ns[0]))),
	)
	runtime.KeepAlive(ns)
	if w.layerSurface == 0 {
		return
	}
	wl.marshal(w.layerSurface, 0 /* set_size */, 0, wl.proxyGetVersion(w.layerSurface), 0,
		uint64(uint32(max(w.width, 1))),
		uint64(uint32(max(w.height, 1))),
	)
	// Keyboard interactivity: 2 = on_demand when focusable (v4+), 1 = exclusive on older, 0 = none.
	var kbd uint32
	if w.opts != nil && w.opts.Focusable {
		if wl.proxyGetVersion(w.layerSurface) >= 4 {
			kbd = 2 // on_demand
		} else {
			kbd = 1 // exclusive
		}
	}
	wl.marshal(w.layerSurface, 4 /* set_keyboard_interactivity */, 0, wl.proxyGetVersion(w.layerSurface), 0, uint64(kbd))

	wl.listen(w.layerSurface, func(opcode uint32, args []uint64) {
		switch opcode {
		case 0: // configure(serial, width, height)
			if len(args) < 3 || w.closed {
				return
			}
			serial := argU32(args[0])
			cw, ch := int(argU32(args[1])), int(argU32(args[2]))
			wl.marshal(w.layerSurface, 6 /* ack_configure */, 0, wl.proxyGetVersion(w.layerSurface), 0, uint64(serial))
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
	pos := w.b.buildPositioner(f, w.width, w.height)
	w.xdgPopup = wl.marshal(w.xdgSurface, 2 /* get_popup */, wl.ifaceXdgPopup, wl.proxyGetVersion(w.xdgSurface), 0,
		0, uint64(parentXdg), uint64(pos),
	)
	wl.marshalDestroy(pos, 0 /* xdg_positioner.destroy */)
	if parentXdg == 0 && parentLayer != 0 {
		wl.marshal(parentLayer, 5 /* get_popup */, 0, wl.proxyGetVersion(parentLayer), 0, uint64(w.xdgPopup))
	}
	wl.listen(w.xdgPopup, func(opcode uint32, args []uint64) {
		switch opcode {
		case 0: // configure(x, y, width, height)
			if len(args) >= 4 {
				pw, ph := int(argI32(args[2])), int(argI32(args[3]))
				if pw > 0 && ph > 0 {
					w.pendingW, w.pendingH = pw, ph
					w.pendingConf = true
				}
			}
		case 1: // popup_done
			w.Close()
		}
	})
}

func (b *Backend) buildPositioner(f driver.Flyout, width, height int) uintptr {
	wl := b.wl
	pos := wl.marshal(b.xdgWmBase, 1 /* create_positioner */, wl.ifaceXdgPositioner, wl.proxyGetVersion(b.xdgWmBase), 0, 0)
	wl.marshal(pos, 1 /* set_size */, 0, wl.proxyGetVersion(pos), 0, int32Arg(int32(max(width, 1))), int32Arg(int32(max(height, 1))))
	ax, ay := int32(f.Anchor.X), int32(f.Anchor.Y)
	aw, ah := int32(max(f.Anchor.Width, 1)), int32(max(f.Anchor.Height, 1))
	wl.marshal(pos, 2 /* set_anchor_rect */, 0, wl.proxyGetVersion(pos), 0, int32Arg(ax), int32Arg(ay), int32Arg(aw), int32Arg(ah))
	// Anchor bottom-left, gravity bottom-right, allow slide/flip adjustments.
	wl.marshal(pos, 3 /* set_anchor */, 0, wl.proxyGetVersion(pos), 0, 6 /* bottom_left */)
	wl.marshal(pos, 4 /* set_gravity */, 0, wl.proxyGetVersion(pos), 0, 8 /* bottom_right */)
	wl.marshal(pos, 5 /* set_constraint_adjustment */, 0, wl.proxyGetVersion(pos), 0, 0x3f /* slide|flip|resize */)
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
	if w.configured && w.h != nil && !w.closed {
		w.h.SurfaceEvent(driver.SurfaceEvent{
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
		wl.marshal(w.viewport, 2 /* set_destination */, 0, 1, 0, int32Arg(int32(w.width)), int32Arg(int32(w.height)))
	} else {
		sc := int32(math.Round(w.scale))
		if sc < 1 {
			sc = 1
		}
		wl.marshal(w.surface, 8 /* WL_SURFACE_SET_BUFFER_SCALE */, 0, wl.proxyGetVersion(w.surface), 0, int32Arg(sc))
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
		for _, st := range states {
			switch st {
			case xdgStateMaximized:
				w.pendingMax = true
			case xdgStateFullscreen:
				w.pendingFS = true
			case xdgStateActivated:
				w.pendingAct = true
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
	serial := argU32(args[0])
	wl := w.b.wl
	wl.marshal(w.xdgSurface, 4 /* ack_configure */, 0, wl.proxyGetVersion(w.xdgSurface), 0, uint64(serial))

	firstConfigure := !w.configured
	w.configured = true

	resized := false
	if w.pendingConf {
		w.pendingConf = false
		if w.pendingW > 0 && w.pendingH > 0 && (w.pendingW != w.width || w.pendingH != w.height) {
			w.width = w.pendingW
			w.height = w.pendingH
			resized = true
		}
		wasMax, wasFS, wasAct := w.maximized, w.fullscreen, w.focused
		w.maximized = w.pendingMax
		w.fullscreen = w.pendingFS
		w.focused = w.pendingAct

		if w.h != nil {
			if w.maximized != wasMax {
				if w.maximized {
					w.h.Maximized()
				} else {
					w.h.Unmaximized()
				}
			}
			if w.fullscreen != wasFS {
				if w.fullscreen {
					w.h.EnteredFullScreen()
				} else {
					w.h.LeftFullScreen()
				}
			}
			if w.focused != wasAct {
				if w.focused {
					w.h.Focused()
					w.h.SurfaceEvent(driver.SurfaceEvent{Kind: driver.SurfaceFocus})
				} else {
					w.h.Blurred()
					w.h.SurfaceEvent(driver.SurfaceEvent{Kind: driver.SurfaceBlur})
				}
			}
		}
	}

	w.finishConfigure(firstConfigure, resized)
}

func (w *window) finishConfigure(first, resized bool) {
	w.applyViewport()
	w.applyOpaqueRegion()
	if w.controls != nil {
		w.controls.reposition()
	}
	if w.h != nil && (first || resized) {
		if resized {
			w.h.Resized()
		}
		w.h.SurfaceEvent(driver.SurfaceEvent{
			Kind:   driver.SurfaceResize,
			Width:  float64(w.width),
			Height: float64(w.height),
			Scale:  w.scale,
		})
	}
	if first && w.visible && w.h != nil {
		w.h.SurfaceEvent(driver.SurfaceEvent{Kind: driver.SurfaceShown})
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
		wl.marshal(w.surface, 4 /* WL_SURFACE_SET_OPAQUE_REGION */, 0, wl.proxyGetVersion(w.surface), 0, 0)
		return
	}
	reg := wl.marshal(w.b.compositor, 1 /* WL_COMPOSITOR_CREATE_REGION */, wl.ifaceRegion, 1, 0, 0)
	if reg == 0 {
		return
	}
	wl.marshal(reg, 1 /* WL_REGION_ADD */, 0, 1, 0, 0, 0, int32Arg(int32(w.width)), int32Arg(int32(w.height)))
	wl.marshal(w.surface, 4 /* WL_SURFACE_SET_OPAQUE_REGION */, 0, wl.proxyGetVersion(w.surface), 0, uint64(reg))
	wl.marshalDestroy(reg, 0 /* WL_REGION_DESTROY */)
}

func (w *window) armFrameCallback() {
	if w.closed || w.surface == 0 || !w.configured {
		return
	}
	if driver.PacingUncapped {
		w.b.loop.armFrameTimer(time.Microsecond)
		return
	}
	if w.frameCallback != 0 {
		return
	}
	wl := w.b.wl
	cb := wl.marshal(w.surface, 3 /* WL_SURFACE_FRAME */, wl.ifaceCallback, 1, 0, 0)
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
	wl.marshal(w.surface, 6 /* WL_SURFACE_COMMIT */, 0, wl.proxyGetVersion(w.surface), 0)
	wl.displayFlush(w.b.display)
}

func (w *window) deliverFrame(paced bool) {
	if w.closed || !w.frameRequested || w.h == nil {
		return
	}
	w.frameRequested = false
	var period time.Duration
	if rr := w.RefreshRate(); rr > 0 {
		period = time.Duration(float64(time.Second) / rr)
	}
	out := w.h.SurfaceEvent(driver.SurfaceEvent{
		Kind:          driver.SurfaceFrame,
		Paced:         paced,
		Timestamp:     driver.MonotonicNow(),
		RefreshPeriod: period,
	})
	if out == driver.OutcomeDeferred {
		w.frameDeferred = true
	} else {
		w.frameDeferred = false
	}
}

// exportForeignHandle requests a zxdg_exported_v2 handle for Portal dialogs.
func (w *window) exportForeignHandle(ready func(parentID string, unexport func())) {
	if w == nil || w.closed || w.surface == 0 || w.b.exporterV2 == 0 {
		ready("", nil)
		return
	}
	wl := w.b.wl
	exp := wl.marshal(w.b.exporterV2, 1 /* export_toplevel */, wl.ifaceXdgExportedV2, 1, 0,
		0, uint64(w.surface),
	)
	if exp == 0 {
		ready("", nil)
		return
	}
	var done bool
	wl.listen(exp, func(opcode uint32, args []uint64) {
		if opcode != 0 || done || len(args) == 0 {
			return
		}
		done = true
		handle := goString(argPtr(args[0]))
		unexport := func() {
			wl.marshalDestroy(exp, 0 /* destroy */)
		}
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
	w.b.wl.marshalStr(w.xdgToplevel, 2 /* set_title */, title)
	w.b.wl.displayFlush(w.b.display)
}

func (w *window) Title() string           { return w.title }
func (*window) SetRepresentedFile(string) {}
func (*window) SetDocumentEdited(bool)    {}
func (w *window) SetBounds(r driver.Rect) {
	if w.layerSurface != 0 && !w.closed {
		wl := w.b.wl
		ver := wl.proxyGetVersion(w.layerSurface)
		// Anchor top|left (1|4 = 5) and apply margin (top, right, bottom, left).
		wl.marshal(w.layerSurface, 1 /* set_anchor */, 0, ver, 0, 5)
		wl.marshal(w.layerSurface, 3 /* set_margin */, 0, ver, 0, int32Arg(int32(r.Y)), 0, 0, int32Arg(int32(r.X)))
		if r.Width > 0 && r.Height > 0 {
			wl.marshal(w.layerSurface, 0 /* set_size */, 0, ver, 0, uint64(uint32(r.Width)), uint64(uint32(r.Height)))
		}
		wl.marshal(w.surface, 6 /* WL_SURFACE_COMMIT */, 0, wl.proxyGetVersion(w.surface), 0)
		wl.displayFlush(w.b.display)
	}
	w.SetContentBounds(r)
}
func (w *window) Bounds() driver.Rect        { return driver.Rect{Width: w.width, Height: w.height} }
func (w *window) ContentBounds() driver.Rect { return driver.Rect{Width: w.width, Height: w.height} }

func (w *window) SetContentBounds(r driver.Rect) {
	if r.Width <= 0 || r.Height <= 0 {
		return
	}
	w.width = r.Width
	w.height = r.Height
	w.applyViewport()
	if w.configured && w.h != nil && !w.closed {
		w.h.Resized()
		w.h.SurfaceEvent(driver.SurfaceEvent{
			Kind:   driver.SurfaceResize,
			Width:  float64(w.width),
			Height: float64(w.height),
			Scale:  w.scale,
		})
	}
}

func (w *window) SetMinimumSize(s driver.Size) {
	if w.closed || w.xdgToplevel == 0 {
		return
	}
	w.b.wl.marshal(w.xdgToplevel, 8 /* set_min_size */, 0, w.b.wl.proxyGetVersion(w.xdgToplevel), 0,
		int32Arg(int32(max(s.Width, 0))), int32Arg(int32(max(s.Height, 0))),
	)
}

func (w *window) SetMaximumSize(s driver.Size) {
	if w.closed || w.xdgToplevel == 0 {
		return
	}
	w.b.wl.marshal(w.xdgToplevel, 7 /* set_max_size */, 0, w.b.wl.proxyGetVersion(w.xdgToplevel), 0,
		int32Arg(int32(max(s.Width, 0))), int32Arg(int32(max(s.Height, 0))),
	)
}

func (w *window) SetResizable(v bool) {
	w.resizable = v
	if !v {
		w.SetMinimumSize(driver.Size{Width: w.width, Height: w.height})
		w.SetMaximumSize(driver.Size{Width: w.width, Height: w.height})
	}
}
func (w *window) IsResizable() bool               { return w.resizable }
func (w *window) SetMovable(v bool)               { w.movable = v }
func (w *window) IsMovable() bool                 { return w.movable }
func (w *window) SetMinimizable(v bool)           { w.minimizable = v }
func (w *window) IsMinimizable() bool             { return w.minimizable }
func (w *window) SetMaximizable(v bool)           { w.maximizable = v }
func (w *window) IsMaximizable() bool             { return w.maximizable }
func (w *window) SetClosable(v bool)              { w.closable = v }
func (w *window) IsClosable() bool                { return w.closable }
func (w *window) SetAlwaysOnTop(v bool)           { w.alwaysOnTop = v }
func (w *window) IsAlwaysOnTop() bool             { return w.alwaysOnTop }
func (w *window) ShowInactive()                   { w.Show() }
func (w *window) IsVisible() bool                 { return w.visible && !w.closed }
func (w *window) Blur()                           {}
func (w *window) IsFocused() bool                 { return w.focused }
func (w *window) CornerRadius() float64           { return 0 }
func (w *window) IsMinimized() bool               { return w.minimized }
func (w *window) IsMaximized() bool               { return w.maximized }
func (w *window) IsFullScreen() bool              { return w.fullscreen }
func (w *window) Center()                         {}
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
	tb := driver.TitleBar{Height: w.controls.height}
	if w.controls.leading {
		tb.Left = w.controls.width
	} else {
		tb.Right = w.controls.width
	}
	return tb
}
func (w *window) FlashFrame(bool) {}

func (w *window) Show() {
	if w.closed {
		return
	}
	wasVisible := w.visible
	w.visible = true
	if w.configured && !wasVisible && w.h != nil {
		w.h.SurfaceEvent(driver.SurfaceEvent{Kind: driver.SurfaceShown})
	}
	w.b.activateWithPendingToken(w)
	if w.frameRequested {
		w.armFrameCallback()
	}
}

func (w *window) Hide() {
	if w.closed || !w.visible {
		return
	}
	w.visible = false
	// Detach buffer to unmap surface on Wayland.
	wl := w.b.wl
	wl.marshal(w.surface, 1 /* WL_SURFACE_ATTACH */, 0, wl.proxyGetVersion(w.surface), 0, 0, 0, 0)
	wl.marshal(w.surface, 6 /* WL_SURFACE_COMMIT */, 0, wl.proxyGetVersion(w.surface), 0)
	wl.displayFlush(w.b.display)
	if w.h != nil {
		w.h.SurfaceEvent(driver.SurfaceEvent{Kind: driver.SurfaceHidden})
	}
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
	w.minimized = true
	w.b.wl.marshal(w.xdgToplevel, 13 /* set_minimized */, 0, w.b.wl.proxyGetVersion(w.xdgToplevel), 0)
	w.b.wl.displayFlush(w.b.display)
}

func (w *window) Maximize() {
	if w.closed || w.xdgToplevel == 0 {
		return
	}
	w.b.wl.marshal(w.xdgToplevel, 9 /* set_maximized */, 0, w.b.wl.proxyGetVersion(w.xdgToplevel), 0)
	w.b.wl.displayFlush(w.b.display)
}

func (w *window) Unmaximize() {
	if w.closed || w.xdgToplevel == 0 {
		return
	}
	w.b.wl.marshal(w.xdgToplevel, 10 /* unset_maximized */, 0, w.b.wl.proxyGetVersion(w.xdgToplevel), 0)
	w.b.wl.displayFlush(w.b.display)
}

func (w *window) Restore() {
	if w.fullscreen {
		w.SetFullScreen(false)
	}
	if w.maximized {
		w.Unmaximize()
	}
	w.minimized = false
}

func (w *window) SetFullScreen(v bool) {
	if w.closed || w.xdgToplevel == 0 {
		return
	}
	if v {
		w.b.wl.marshal(w.xdgToplevel, 11 /* set_fullscreen */, 0, w.b.wl.proxyGetVersion(w.xdgToplevel), 0, 0)
	} else {
		w.b.wl.marshal(w.xdgToplevel, 12 /* unset_fullscreen */, 0, w.b.wl.proxyGetVersion(w.xdgToplevel), 0)
	}
	w.b.wl.displayFlush(w.b.display)
}

func (w *window) SetIgnoreMouseEvents(v bool) {
	w.ignoreMouse = v
	if v {
		w.SetInputRegion([]driver.Rect{})
	} else {
		w.SetInputRegion(nil)
	}
}

// SetInputRegion implements driver.InputRegionWindow via wl_surface.set_input_region.
func (w *window) SetInputRegion(region []driver.Rect) {
	if w.closed || w.surface == 0 || w.b.compositor == 0 {
		return
	}
	wl := w.b.wl
	if region == nil {
		wl.marshal(w.surface, 5 /* WL_SURFACE_SET_INPUT_REGION */, 0, wl.proxyGetVersion(w.surface), 0, 0)
		wl.marshal(w.surface, 6 /* WL_SURFACE_COMMIT */, 0, wl.proxyGetVersion(w.surface), 0)
		return
	}
	reg := wl.marshal(w.b.compositor, 1 /* WL_COMPOSITOR_CREATE_REGION */, wl.ifaceRegion, 1, 0, 0)
	if reg == 0 {
		return
	}
	for _, r := range region {
		if r.Width > 0 && r.Height > 0 {
			wl.marshal(reg, 1 /* WL_REGION_ADD */, 0, 1, 0,
				int32Arg(int32(r.X)), int32Arg(int32(r.Y)),
				int32Arg(int32(r.Width)), int32Arg(int32(r.Height)),
			)
		}
	}
	wl.marshal(w.surface, 5 /* WL_SURFACE_SET_INPUT_REGION */, 0, wl.proxyGetVersion(w.surface), 0, uint64(reg))
	wl.marshalDestroy(reg, 0 /* WL_REGION_DESTROY */)
	wl.marshal(w.surface, 6 /* WL_SURFACE_COMMIT */, 0, wl.proxyGetVersion(w.surface), 0)
	wl.displayFlush(w.b.display)
}

func (w *window) SetProgressBar(state string, value float64) {
	w.b.setProgress(state, value)
}

func (w *window) StartDrag() {
	if w.closed || w.xdgToplevel == 0 || w.b.seat == 0 || w.b.lastButtonSerial == 0 {
		return
	}
	w.b.wl.marshal(w.xdgToplevel, 5 /* move */, 0, w.b.wl.proxyGetVersion(w.xdgToplevel), 0,
		uint64(w.b.seat), uint64(w.b.lastButtonSerial),
	)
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
	if size.Width > 0 && size.Height > 0 {
		w.width = size.Width
		w.height = size.Height
	}
	wl := w.b.wl
	if wl.proxyGetVersion(w.xdgPopup) >= 3 {
		pos := w.b.buildPositioner(f, w.width, w.height)
		w.b.popupRepositionToken++
		wl.marshal(w.xdgPopup, 2 /* reposition */, 0, wl.proxyGetVersion(w.xdgPopup), 0,
			uint64(pos), uint64(w.b.popupRepositionToken),
		)
		wl.marshalDestroy(pos, 0)
		wl.displayFlush(w.b.display)
	}
}

func (w *window) Close() {
	if w.closed {
		return
	}
	w.closed = true
	wl := w.b.wl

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
	if w.b.atspi != nil {
		w.b.atspi.UnregisterWindow(w.id)
	}
	delete(w.b.windows, w.surface)

	if w.frameCallback != 0 {
		wl.destroyProxy(w.frameCallback)
		w.frameCallback = 0
	}
	if w.controls != nil {
		w.controls.destroy()
		w.controls = nil
	}
	if w.shm != nil {
		w.shm.destroy(wl)
		w.shm = nil
	}
	if w.decoration != 0 {
		wl.marshalDestroy(w.decoration, 0)
		w.decoration = 0
	}
	if w.fractionalScale != 0 {
		wl.marshalDestroy(w.fractionalScale, 0)
		w.fractionalScale = 0
	}
	if w.viewport != 0 {
		wl.marshalDestroy(w.viewport, 0)
		w.viewport = 0
	}
	if w.xdgToplevel != 0 {
		wl.marshalDestroy(w.xdgToplevel, 0)
		w.xdgToplevel = 0
	}
	if w.xdgPopup != 0 {
		wl.marshalDestroy(w.xdgPopup, 0)
		w.xdgPopup = 0
	}
	if w.layerSurface != 0 {
		wl.marshalDestroy(w.layerSurface, 7 /* destroy */)
		w.layerSurface = 0
	}
	if w.xdgSurface != 0 {
		wl.marshalDestroy(w.xdgSurface, 0)
		w.xdgSurface = 0
	}
	if w.surface != 0 {
		wl.marshalDestroy(w.surface, 0)
		w.surface = 0
	}
	wl.displayFlush(w.b.display)

	if w.h != nil {
		w.h.Closed()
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

func (w *window) Occluded() bool                  { return !w.visible || w.minimized }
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

func (*window) FirstFrame() {}

func (w *window) RequestFrame(urgency driver.FrameUrgency) {
	if w.closed {
		return
	}
	w.frameRequested = true
	if urgency == driver.FrameImmediate {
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
	if w.b.pointerFocus == w {
		w.b.applyCursor(c)
	}
}

func (w *window) SetTextInput(t driver.TextInputState) {
	w.textInputState = t
	w.textInputOn = t.Active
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
