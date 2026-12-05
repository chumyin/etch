//go:build linux && !android && (amd64 || arm64)

package linux

import (
	"errors"
	"fmt"
	"image"
	"math"
	"strings"
	"time"

	"github.com/ekesti/wlx"
	"github.com/ekesti/wlx/proto/core"
	"github.com/ekesti/wlx/proto/wlr"
	"github.com/ekesti/wlx/proto/wp"
	wlxdg "github.com/ekesti/wlx/proto/xdg"
	wlshm "github.com/ekesti/wlx/shm"
	wlsurf "github.com/ekesti/wlx/surface"

	"github.com/ekesti/etch/internal/os/driver"
	"github.com/ekesti/etch/sys/transfer"
)

const (
	xdgConstraintAll = wlxdg.PositionerConstraintAdjustmentSlideX |
		wlxdg.PositionerConstraintAdjustmentSlideY |
		wlxdg.PositionerConstraintAdjustmentFlipX |
		wlxdg.PositionerConstraintAdjustmentFlipY |
		wlxdg.PositionerConstraintAdjustmentResizeX |
		wlxdg.PositionerConstraintAdjustmentResizeY
	xdgConstraintSubmenu = wlxdg.PositionerConstraintAdjustmentSlideY |
		wlxdg.PositionerConstraintAdjustmentFlipX |
		wlxdg.PositionerConstraintAdjustmentFlipY |
		wlxdg.PositionerConstraintAdjustmentResizeY
	layerAnchorTopLeft = wlr.LayerSurfaceV1AnchorTop | wlr.LayerSurfaceV1AnchorLeft
)

type window struct {
	b    *Backend
	id   uint64
	opts *driver.WindowOptions
	h    driver.WindowHandler

	surface         core.Surface
	xdgSurface      wlxdg.Surface
	xdgToplevel     wlxdg.Toplevel
	xdgPopup        wlxdg.Popup
	layerSurface    wlr.LayerSurfaceV1
	decoration      wlxdg.ToplevelDecorationV1
	fractionalScale wp.FractionalScaleV1
	viewport        wp.Viewport
	frameCallback   core.Callback
	unmapSync       core.Callback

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
	lastIMESurr    string
	lastIMECur     int
	lastIMEAnc     int
	hasLastIMESurr bool

	// Software presentation fallback.
	shm        *wlshm.Ring
	pendingShm *pendingShmFrame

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
	pendingExports map[uint64]func()
	nextExportID   uint64

	// Outputs the surface currently overlaps (keyed by wl_output object ID).
	outputs map[uint32]bool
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
	return !w.xdgToplevel.IsZero() && !w.undecorated() && !w.fullscreen && w.csdMode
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
	if !focused && !w.closed && w.opts != nil && w.opts.Flyout != nil && w.opts.Flyout.Focusable && w.xdgPopup.IsZero() {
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
		outputs:     map[uint32]bool{},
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

	surf, err := b.wl.Compositor.CreateSurface()
	if err != nil {
		return nil, fmt.Errorf("wayland: wl_compositor.create_surface: %w", err)
	}
	w.surface = surf
	b.windows[surf.ID()] = w

	surf.SetListener(core.SurfaceListener{
		Enter: func(out core.Output) {
			if out.IsZero() {
				return
			}
			w.outputs[out.ID()] = true
			if w.fractionalScale.IsZero() {
				w.syncOutputScale()
			}
		},
		Leave: func(out core.Output) {
			if out.IsZero() {
				return
			}
			delete(w.outputs, out.ID())
			if w.fractionalScale.IsZero() {
				w.syncOutputScale()
			}
		},
		PreferredBufferScale: func(factor int32) {
			if w.fractionalScale.IsZero() && factor > 0 {
				w.updateScale(float64(factor))
			}
		},
	})

	if !b.wl.FractionalScaleMgr.IsZero() {
		if fs, err := b.wl.FractionalScaleMgr.GetFractionalScale(w.surface); err == nil {
			w.fractionalScale = fs
			fs.SetListener(wp.FractionalScaleV1Listener{
				PreferredScale: func(scale uint32) {
					if s := float64(scale) / 120.0; s > 0 {
						w.updateScale(s)
					}
				},
			})
		}
	}
	if !b.wl.Viewporter.IsZero() {
		w.viewport, _ = b.wl.Viewporter.GetViewport(w.surface)
	}

	if (opts.Panel || overlayWindow(opts)) && !b.wl.LayerShell.IsZero() {
		w.createLayerSurface()
	} else {
		xs, err := b.wl.XdgWmBase.GetXdgSurface(w.surface)
		if err != nil {
			w.Close()
			return nil, fmt.Errorf("wayland: xdg_wm_base.get_xdg_surface: %w", err)
		}
		w.xdgSurface = xs
		xs.SetListener(wlxdg.SurfaceListener{
			Configure: w.handleXdgSurfaceConfigure,
		})

		if opts.Flyout != nil {
			w.createPopup(*opts.Flyout)
		} else {
			w.createToplevel()
		}
	}

	w.applyOpaqueRegion()
	w.initTitleBarControls()
	_ = w.surface.Commit()
	// Roundtrip so the compositor sends the initial xdg_surface.configure
	// (and fractional scale) before callers attach a Vulkan swapchain or
	// software wl_shm buffer (xdg-shell requires ack_configure before attach).
	if err := b.conn.Roundtrip(); err != nil {
		err = fmt.Errorf("wayland: newWindow roundtrip: %w", err)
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
	top, err := w.xdgSurface.GetToplevel()
	if err != nil {
		return
	}
	w.xdgToplevel = top
	top.SetListener(wlxdg.ToplevelListener{
		Configure: w.handleToplevelConfigure,
		Close: func() {
			if w.closed {
				return
			}
			if w.h == nil || w.h.ShouldClose() {
				w.Close()
			}
		},
	})

	if !w.b.wl.DecorationMgr.IsZero() {
		if dec, err := w.b.wl.DecorationMgr.GetToplevelDecoration(w.xdgToplevel); err == nil {
			w.decoration = dec
			dec.SetListener(wlxdg.ToplevelDecorationV1Listener{
				Configure: func(mode uint32) {
					if !w.closed {
						w.pendingCSD = mode == wlxdg.ToplevelDecorationV1ModeClientSide
						w.hasPendingCSD = true
					}
				},
			})
		}
	} else if !w.undecorated() {
		// Compositor lacks zxdg_decoration_manager_v1 (e.g. GNOME/Mutter):
		// draw fallback client-side titlebar so windows have title & controls.
		w.csdMode = true
	}

	w.replayToplevelState(w.opts != nil && w.opts.Maximized, w.opts != nil && w.opts.FullScreen)
}

func (w *window) replayToplevelState(maximized, fullscreen bool) {
	if w.closed || w.xdgToplevel.IsZero() {
		return
	}
	if w.title != "" {
		_ = w.xdgToplevel.SetTitle(w.title)
	}
	if appID := strings.TrimSuffix(w.b.appID, ".desktop"); appID != "" {
		_ = w.xdgToplevel.SetAppId(appID)
	}
	if w.opts != nil {
		if parent, ok := w.opts.Parent.(*window); ok && parent != nil && !parent.closed && !parent.xdgToplevel.IsZero() {
			_ = w.xdgToplevel.SetParent(parent.xdgToplevel)
		}
	}
	if !w.decoration.IsZero() {
		mode := uint32(wlxdg.ToplevelDecorationV1ModeServerSide)
		if w.undecorated() {
			mode = wlxdg.ToplevelDecorationV1ModeClientSide
		}
		_ = w.decoration.SetMode(mode)
	}
	w.applySizeLimits(false)
	if maximized {
		_ = w.xdgToplevel.SetMaximized()
	}
	if fullscreen {
		_ = w.xdgToplevel.SetFullscreen(core.Output{})
	}
}

func (w *window) createLayerSurface() {
	w.isOverlay = overlayWindow(w.opts)
	// Layer overlay: above fullscreen windows, out of taskbar.
	ls, err := w.b.wl.LayerShell.GetLayerSurface(w.surface, core.Output{}, wlr.LayerShellV1LayerOverlay, "etch-panel")
	if err != nil {
		return
	}
	w.layerSurface = ls
	if w.opts != nil && !w.opts.Center && (w.opts.X != 0 || w.opts.Y != 0) {
		w.layerX, w.layerY, w.hasLayerPos = w.opts.X, w.opts.Y, true
	}
	w.replayLayerState(!w.isOverlay && w.opts != nil && w.opts.Focusable)

	ls.SetListener(wlr.LayerSurfaceV1Listener{
		Configure: func(serial, width, height uint32) {
			if w.closed || !w.unmapSync.IsZero() {
				return
			}
			cw, ch := int(width), int(height)
			_ = w.layerSurface.AckConfigure(serial)
			first := !w.configured
			w.configured = true
			resized := false
			if cw > 0 && ch > 0 && (cw != w.width || ch != w.height) {
				w.width, w.height = cw, ch
				resized = true
			}
			w.finishConfigure(first, resized)
		},
		Closed: func() {
			w.Close()
		},
	})
}

func (w *window) replayLayerState(takeKeyboard bool) {
	if w.layerSurface.IsZero() || w.closed {
		return
	}
	_ = w.layerSurface.SetSize(uint32(max(w.width, 1)), uint32(max(w.height, 1)))
	if w.isOverlay {
		// Overlays ignore panel exclusive zones so they can sit anywhere on the output.
		_ = w.layerSurface.SetExclusiveZone(-1)
	}
	if w.hasLayerPos {
		_ = w.layerSurface.SetAnchor(layerAnchorTopLeft)
		_ = w.layerSurface.SetMargin(int32(w.layerY), 0, 0, int32(w.layerX))
	}
	w.applyLayerKeyboard(takeKeyboard)
}

func (w *window) applyLayerKeyboard(take bool) {
	if w.layerSurface.IsZero() || w.closed {
		return
	}
	ver := w.layerSurface.Version()
	var kbd uint32
	switch {
	case w.isOverlay:
		if ver >= 4 {
			kbd = wlr.LayerSurfaceV1KeyboardInteractivityOnDemand
		}
	case take:
		kbd = wlr.LayerSurfaceV1KeyboardInteractivityExclusive
	case ver >= 4:
		kbd = wlr.LayerSurfaceV1KeyboardInteractivityOnDemand
	}
	_ = w.layerSurface.SetKeyboardInteractivity(kbd)
}

func (w *window) createPopup(f driver.Flyout) {
	parent, _ := w.opts.Parent.(*window)
	var parentXdg wlxdg.Surface
	var parentLayer wlr.LayerSurfaceV1
	if parent != nil && !parent.closed {
		parentXdg = parent.xdgSurface
		parentLayer = parent.layerSurface
	}
	if parentXdg.IsZero() && parentLayer.IsZero() {
		// xdg_popup requires either an xdg_surface parent or a layer_surface
		// parent; fall back to a toplevel rather than triggering a protocol error.
		w.createToplevel()
		return
	}
	w.b.abortActivePopup()
	if f.Focusable {
		for _, other := range w.b.windows {
			if other != w && !other.closed && !other.xdgPopup.IsZero() &&
				other.opts != nil && other.opts.Flyout != nil && other.opts.Flyout.Focusable {
				other.Close()
			}
		}
	}
	if parent != nil && !parent.closed {
		f.Anchor.Y += parent.csdHeight()
	}
	pos, err := w.b.buildPositioner(f, w.width, w.height)
	if err != nil {
		return
	}
	pop, err := w.xdgSurface.GetPopup(parentXdg, pos)
	_ = pos.Destroy()
	if err != nil {
		return
	}
	w.xdgPopup = pop
	if parentXdg.IsZero() && !parentLayer.IsZero() {
		_ = parentLayer.GetPopup(w.xdgPopup)
	}
	if serial, seat := w.b.grabSerial(), w.b.seat(); f.Focusable && !seat.IsZero() && serial != 0 {
		_ = w.xdgPopup.Grab(seat, serial)
	}
	pop.SetListener(wlxdg.PopupListener{
		Configure: func(_, _, width, height int32) {
			pw, ph := int(width), int(height)
			if pw > 0 && ph > 0 {
				w.pendingW, w.pendingH = pw, ph
				w.pendingConf = true
			}
		},
		PopupDone: func() {
			if w.closed {
				return
			}
			if w.h == nil || w.h.ShouldClose() {
				w.Close()
			} else {
				w.Hide()
			}
		},
	})
}

func xdgPositionerAnchor(g driver.Gravity) uint32 {
	switch {
	case g.X < 0 && g.Y < 0:
		return wlxdg.PositionerAnchorTopLeft
	case g.X == 0 && g.Y < 0:
		return wlxdg.PositionerAnchorTop
	case g.X > 0 && g.Y < 0:
		return wlxdg.PositionerAnchorTopRight
	case g.X < 0 && g.Y == 0:
		return wlxdg.PositionerAnchorLeft
	case g.X > 0 && g.Y == 0:
		return wlxdg.PositionerAnchorRight
	case g.X < 0 && g.Y > 0:
		return wlxdg.PositionerAnchorBottomLeft
	case g.X == 0 && g.Y > 0:
		return wlxdg.PositionerAnchorBottom
	case g.X > 0 && g.Y > 0:
		return wlxdg.PositionerAnchorBottomRight
	default:
		return wlxdg.PositionerAnchorNone
	}
}

func (b *Backend) buildPositioner(f driver.Flyout, width, height int) (wlxdg.Positioner, error) {
	pos, err := b.wl.XdgWmBase.CreatePositioner()
	if err != nil {
		return wlxdg.Positioner{}, err
	}
	_ = pos.SetSize(int32(max(width, 1)), int32(max(height, 1)))
	ax, ay := int32(f.Anchor.X), int32(f.Anchor.Y)
	aw, ah := int32(max(f.Anchor.Width, 1)), int32(max(f.Anchor.Height, 1))
	_ = pos.SetAnchorRect(ax, ay, aw, ah)
	ra, wa, dx, dy := f.Gravities()
	// xdg_positioner.gravity is the direction the popup extends toward, which is
	// opposite the popup corner (wa) pinned to the anchor point (ra).
	_ = pos.SetAnchor(xdgPositionerAnchor(ra))
	_ = pos.SetGravity(xdgPositionerAnchor(driver.Gravity{X: -wa.X, Y: -wa.Y}))
	_ = pos.SetConstraintAdjustment(xdgConstraintAll)
	if dx != 0 || dy != 0 {
		_ = pos.SetOffset(int32(dx), int32(dy))
	}
	return pos, nil
}

func (w *window) syncOutputScale() {
	if len(w.outputs) == 0 {
		w.updateScale(1)
		return
	}
	if w.b.outputs != nil {
		w.updateScale(float64(w.b.outputs.MaxScale(w.outputs)))
	}
}

func (w *window) updateScale(s float64) {
	if s <= 0 || math.Abs(s-w.scale) < 1e-4 {
		return
	}
	w.scale = s
	w.pendingShm = nil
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
	if w.closed {
		return
	}
	wlsurf.ApplyViewport(w.surface, w.viewport, int32(w.width), int32(w.height), w.scale)
}

func (w *window) handleToplevelConfigure(width, height int32, states []byte) {
	st := wlsurf.DecodeToplevelStates(states)
	w.pendingW = int(width)
	w.pendingH = int(height)
	w.pendingMax = st.Maximized
	w.pendingFS = st.Fullscreen
	w.pendingAct = st.Activated
	w.pendingTiled = st.Tiled
	w.pendingSusp = st.Suspended
	w.pendingConf = true
}

func (w *window) handleXdgSurfaceConfigure(serial uint32) {
	if w.closed {
		return
	}
	if !w.unmapSync.IsZero() {
		// Ignore stale configures sent by the compositor before it processed
		// our unmap commit (prevents Sway wrong_configure_serial disconnects).
		w.pendingConf = false
		w.hasPendingCSD = false
		return
	}
	_ = w.xdgSurface.AckConfigure(serial)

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
	if w.closed {
		return
	}
	if !w.opaque {
		wlsurf.ClearOpaqueRegion(w.surface)
		return
	}
	wlsurf.SetOpaqueRegion(w.b.wl.Compositor, w.surface, int32(w.width), int32(w.height))
}

func (w *window) armFrameCallback() {
	if w.closed || w.surface.IsZero() || !w.configured {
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
		if w.b.frameTimer != nil {
			w.b.frameTimer.ArmOnce(time.Microsecond)
		}
		return
	}
	if !w.frameCallback.IsZero() {
		return
	}
	cb, err := w.surface.Frame()
	if err != nil {
		return
	}
	w.frameCallback = cb
	cb.SetListener(core.CallbackListener{
		Done: func(uint32) {
			if w.frameCallback.ID() == cb.ID() {
				w.frameCallback = core.Callback{}
			}
			cb.DestroyProxy()
			w.deliverFrame(true)
		},
	})
	_ = w.surface.Commit()
	w.b.flush()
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
	if w == nil || w.closed || !w.visible || w.surface.IsZero() || w.xdgToplevel.IsZero() || w.b.wl.ExporterV2.IsZero() {
		ready("", nil)
		return
	}
	w.nextExportID++
	id := w.nextExportID
	cancel := wlsurf.ExportToplevel(w.b.conn, w.b.wl.ExporterV2, w.surface, func(handle string, unexport func()) {
		delete(w.pendingExports, id)
		if handle == "" {
			ready("", nil)
			return
		}
		ready("wayland:"+handle, unexport)
	})
	if cancel != nil {
		if w.pendingExports == nil {
			w.pendingExports = map[uint64]func(){}
		}
		w.pendingExports[id] = cancel
	}
}

// --- driver.Window implementation ---

func (w *window) Handle() uintptr {
	if w.closed || w.surface.IsZero() {
		return 0
	}
	if nh, ok := w.b.conn.(wlx.NativeHandles); ok {
		return nh.RawSurface(w.surface.Object)
	}
	return uintptr(w.surface.ID())
}

func (w *window) Surface() driver.Surface {
	if w.opts != nil && w.opts.Surface {
		return w
	}
	return nil
}

func (w *window) SetTitle(title string) {
	w.title = title
	if w.closed || w.xdgToplevel.IsZero() {
		return
	}
	_ = w.xdgToplevel.SetTitle(title)
	w.csdBar.render()
	w.b.flush()
}

func (w *window) Title() string           { return w.title }
func (*window) SetRepresentedFile(string) {}
func (*window) SetDocumentEdited(bool)    {}
func (w *window) SetBounds(r driver.Rect) {
	if !w.layerSurface.IsZero() && !w.closed {
		_ = w.layerSurface.SetAnchor(layerAnchorTopLeft)
		_ = w.layerSurface.SetMargin(int32(r.Y), 0, 0, int32(r.X))
		w.layerX, w.layerY, w.hasLayerPos = r.X, r.Y, true
		if r.Width > 0 && r.Height > 0 {
			_ = w.layerSurface.SetSize(uint32(r.Width), uint32(r.Height))
		}
		_ = w.surface.Commit()
		w.b.flush()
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
	if !w.resizable && !w.xdgToplevel.IsZero() {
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
	if w.closed || w.xdgToplevel.IsZero() {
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
	_ = w.xdgToplevel.SetMinSize(int32(minW), int32(minH))
	_ = w.xdgToplevel.SetMaxSize(int32(maxW), int32(maxH))
	if commit && w.configured && !w.surface.IsZero() {
		_ = w.surface.Commit()
		w.b.flush()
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
	if !w.layerSurface.IsZero() && !w.closed {
		_ = w.layerSurface.SetAnchor(0)
		w.hasLayerPos = false
		_ = w.surface.Commit()
		w.b.flush()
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
	if !w.unmapSync.IsZero() {
		// Wait for the compositor to process the preceding unmap commit before
		// sending the remap commit, avoiding stale-configure protocol errors.
		w.pendingShow = true
		w.pendingShowAct = activate
		return
	}
	if !w.configured && !w.surface.IsZero() {
		w.completeRemap(activate, true)
	} else {
		if !w.layerSurface.IsZero() {
			w.applyLayerKeyboard(activate && !w.isOverlay && w.opts != nil && w.opts.Focusable)
			if !w.surface.IsZero() {
				_ = w.surface.Commit()
				w.b.flush()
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
	if w.closed || w.surface.IsZero() {
		return
	}
	// Remapping an unmapped xdg_surface / layer_surface requires replaying
	// desired role state and issuing a fresh bufferless commit + configure +
	// ack_configure sequence before attaching a new buffer.
	if w.opts != nil && w.opts.Flyout != nil && w.xdgPopup.IsZero() && !w.xdgSurface.IsZero() {
		w.createPopup(*w.opts.Flyout)
	} else if !w.xdgToplevel.IsZero() {
		w.replayToplevelState(w.maximized, w.fullscreen)
	} else if !w.layerSurface.IsZero() {
		w.replayLayerState(activate && !w.isOverlay && w.opts != nil && w.opts.Focusable)
	}
	w.applyOpaqueRegion()
	_ = w.surface.Commit()
	if roundtrip && w.b.conn != nil {
		_ = w.b.conn.Roundtrip()
	} else {
		w.b.flush()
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
		if other != w && !other.closed && !other.xdgPopup.IsZero() && other.opts != nil && other.opts.Parent == driver.Window(w) {
			other.Close()
		}
	}
	w.visible = false
	w.pendingShow = false
	w.pendingShm = nil
	w.frameImmediate = false
	w.frameDeferred = false
	if !w.frameCallback.IsZero() {
		w.frameCallback.DestroyProxy()
		w.frameCallback = core.Callback{}
	}
	w.controls.setVisible(false)
	w.csdBar.setVisible(false)
	if !w.xdgPopup.IsZero() {
		// Destroy the xdg_popup role on Hide so a reusable flyout creates a
		// fresh popup on Show() instead of remapping a defunct role.
		_ = w.xdgPopup.Destroy()
		w.xdgPopup = wlxdg.Popup{}
		w.configured = false
		w.unmapped = true
	}
	// Detach buffer to unmap surface on Wayland; once a buffer has been mapped,
	// both xdg-shell and wlr-layer-shell reset configured state on unmap and
	// require a fresh commit + configure + ack_configure before remapping.
	needSync := (!w.xdgSurface.IsZero() || !w.layerSurface.IsZero()) && w.firstFrameDone
	if needSync {
		w.configured = false
		w.unmapped = true
	}
	w.b.unmapSurface(w.surface)
	if needSync && w.b.conn != nil {
		if !w.unmapSync.IsZero() {
			w.unmapSync.DestroyProxy()
			w.unmapSync = core.Callback{}
		}
		if cb, err := core.DisplayFromObject(w.b.conn.Display()).Sync(); err == nil {
			w.unmapSync = cb
			cb.SetListener(core.CallbackListener{
				Done: func(uint32) {
					if w.unmapSync.ID() == cb.ID() {
						w.unmapSync = core.Callback{}
					}
					cb.DestroyProxy()
					if !w.closed && w.pendingShow {
						act := w.pendingShowAct
						w.pendingShow = false
						w.completeRemap(act, false)
					}
				},
			})
			w.b.flush()
		}
	}
	w.send(driver.SurfaceEvent{Kind: driver.SurfaceHidden})
}

func (w *window) Focus() {
	if w.closed || w.surface.IsZero() {
		return
	}
	w.b.activateWithPendingToken(w)
}

func (w *window) Minimize() {
	if w.closed || w.xdgToplevel.IsZero() {
		return
	}
	wasMin := w.minimized
	w.minimized = true
	_ = w.xdgToplevel.SetMinimized()
	w.b.flush()
	if !wasMin && w.h != nil && !w.closed {
		w.h.Minimized()
	}
}

func (w *window) Maximize() {
	if w.closed || w.xdgToplevel.IsZero() {
		return
	}
	_ = w.xdgToplevel.SetMaximized()
	w.b.flush()
}

func (w *window) Unmaximize() {
	if w.closed || w.xdgToplevel.IsZero() {
		return
	}
	_ = w.xdgToplevel.UnsetMaximized()
	w.b.flush()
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
	if w.closed || w.xdgToplevel.IsZero() {
		return
	}
	if v {
		_ = w.xdgToplevel.SetFullscreen(core.Output{})
	} else {
		_ = w.xdgToplevel.UnsetFullscreen()
	}
	w.b.flush()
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
	if w.closed || w.surface.IsZero() || w.b.wl.Compositor.IsZero() {
		return
	}
	if !w.ignoreMouse && !w.hasInputRegion {
		wlsurf.ClearInputRegion(w.surface)
	} else {
		var rects []wlsurf.Rect
		if !w.ignoreMouse {
			rects = make([]wlsurf.Rect, 0, len(w.inputRegion))
			for _, r := range w.inputRegion {
				rects = append(rects, wlsurf.Rect{X: int32(r.X), Y: int32(r.Y), W: int32(r.Width), H: int32(r.Height)})
			}
		}
		wlsurf.SetInputRegion(w.b.wl.Compositor, w.surface, rects)
	}
	_ = w.surface.Commit()
	w.b.flush()
}

func (w *window) undecorated() bool {
	if w.opts == nil {
		return false
	}
	return w.opts.Frameless || w.opts.TitleBarStyle == "hidden" || w.opts.TitleBarStyle == "hiddenInset"
}

func (w *window) resizeEdgeAt(x, y float64) uint32 {
	csd := w != nil && w.wantsCSD()
	if w == nil || w.closed || w.xdgToplevel.IsZero() || (!w.undecorated() && !csd) || !w.resizable || w.maximized || w.fullscreen || w.tiled {
		return wlxdg.ToplevelResizeEdgeNone
	}
	const inset, corner = 6.0, 14.0
	fw, fh := float64(w.width), float64(w.height)
	top, bottom := !csd && y < inset, y >= fh-inset
	left, right := x < inset, x >= fw-inset
	if !top && !bottom && !left && !right {
		return wlxdg.ToplevelResizeEdgeNone
	}
	top = !csd && (top || (left || right) && y < corner)
	bottom = bottom || (left || right) && y >= fh-corner
	left = left || (top || bottom) && x < corner
	right = right || (top || bottom) && x >= fw-corner
	var edge uint32
	if top {
		edge |= wlxdg.ToplevelResizeEdgeTop
	} else if bottom {
		edge |= wlxdg.ToplevelResizeEdgeBottom
	}
	if left {
		edge |= wlxdg.ToplevelResizeEdgeLeft
	} else if right {
		edge |= wlxdg.ToplevelResizeEdgeRight
	}
	return edge
}

func resizeEdgeCursor(edge uint32) driver.Cursor {
	switch edge {
	case wlxdg.ToplevelResizeEdgeTop:
		return driver.CursorResizeN
	case wlxdg.ToplevelResizeEdgeBottom:
		return driver.CursorResizeS
	case wlxdg.ToplevelResizeEdgeLeft:
		return driver.CursorResizeW
	case wlxdg.ToplevelResizeEdgeRight:
		return driver.CursorResizeE
	case wlxdg.ToplevelResizeEdgeTopLeft, wlxdg.ToplevelResizeEdgeBottomRight:
		return driver.CursorResizeNWSE
	case wlxdg.ToplevelResizeEdgeTopRight, wlxdg.ToplevelResizeEdgeBottomLeft:
		return driver.CursorResizeNESW
	default:
		return driver.CursorDefault
	}
}

func (w *window) startResize(edge uint32) {
	seat := w.b.seat()
	if w.closed || w.xdgToplevel.IsZero() || edge == wlxdg.ToplevelResizeEdgeNone || seat.IsZero() || w.b.lastButtonSerial == 0 {
		return
	}
	_ = w.xdgToplevel.Resize(seat, w.b.lastButtonSerial, edge)
	w.b.flush()
}

func (w *window) SetProgressBar(state string, value float64) {
	w.b.setProgress(state, value)
}

func (w *window) StartDrag() {
	seat := w.b.seat()
	if w.closed || !w.movable || w.xdgToplevel.IsZero() || seat.IsZero() || w.b.lastButtonSerial == 0 {
		return
	}
	_ = w.xdgToplevel.Move(seat, w.b.lastButtonSerial)
	w.b.flush()
}

func (w *window) TitleBarDoubleClicked() {
	if w.maximized {
		w.Unmaximize()
	} else if w.maximizable {
		w.Maximize()
	}
}

func (w *window) PlaceFlyout(f driver.Flyout, size driver.Size) {
	if w.closed || w.xdgPopup.IsZero() {
		return
	}
	reqW, reqH := w.width, w.height
	if size.Width > 0 && size.Height > 0 {
		reqW, reqH = size.Width, size.Height
	}
	if w.xdgPopup.Version() >= 3 {
		if parent, ok := w.opts.Parent.(*window); ok && parent != nil && !parent.closed {
			f.Anchor.Y += parent.csdHeight()
		}
		pos, err := w.b.buildPositioner(f, reqW, reqH)
		if err != nil {
			return
		}
		w.b.popupRepositionToken++
		_ = w.xdgPopup.Reposition(pos, w.b.popupRepositionToken)
		_ = pos.Destroy()
		w.b.flush()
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
		if other != w && !other.closed && !other.xdgPopup.IsZero() && other.opts != nil && other.opts.Parent == driver.Window(w) {
			other.Close()
		}
	}
	wasFocused := w.focused
	w.focused = false
	w.closed = true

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
	if !w.surface.IsZero() {
		delete(w.b.windows, w.surface.ID())
	}
	w.pendingShow = false
	w.pendingShm = nil

	if !w.frameCallback.IsZero() {
		w.frameCallback.DestroyProxy()
		w.frameCallback = core.Callback{}
	}
	if !w.unmapSync.IsZero() {
		w.unmapSync.DestroyProxy()
		w.unmapSync = core.Callback{}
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
		w.shm.Close()
		w.shm = nil
	}
	if !w.decoration.IsZero() {
		_ = w.decoration.Destroy()
		w.decoration = wlxdg.ToplevelDecorationV1{}
	}
	if !w.fractionalScale.IsZero() {
		_ = w.fractionalScale.Destroy()
		w.fractionalScale = wp.FractionalScaleV1{}
	}
	if !w.viewport.IsZero() {
		_ = w.viewport.Destroy()
		w.viewport = wp.Viewport{}
	}
	if !w.xdgToplevel.IsZero() {
		_ = w.xdgToplevel.Destroy()
		w.xdgToplevel = wlxdg.Toplevel{}
	}
	if !w.xdgPopup.IsZero() {
		_ = w.xdgPopup.Destroy()
		w.xdgPopup = wlxdg.Popup{}
	}
	if !w.layerSurface.IsZero() {
		_ = w.layerSurface.Destroy()
		w.layerSurface = wlr.LayerSurfaceV1{}
	}
	if !w.xdgSurface.IsZero() {
		_ = w.xdgSurface.Destroy()
		w.xdgSurface = wlxdg.Surface{}
	}
	if !w.surface.IsZero() {
		_ = w.surface.Destroy()
		w.surface = core.Surface{}
	}
	w.b.flush()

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
	if w.closed || w.surface.IsZero() {
		return driver.SurfaceNative{}
	}
	var rawDisp, rawSurf uintptr
	if nh, ok := w.b.conn.(wlx.NativeHandles); ok {
		rawDisp = nh.RawDisplay()
		rawSurf = nh.RawSurface(w.surface.Object)
	}
	return driver.SurfaceNative{
		Composed:       w.opts != nil && (w.opts.Transparent || w.opts.Flyout != nil),
		WaylandDisplay: rawDisp,
		WaylandSurface: rawSurf,
	}
}

func (w *window) Size() (width, height, scale float64) {
	return float64(w.width), float64(w.height), w.scale
}

func (w *window) RefreshRate() float64 {
	if w.b.outputs != nil {
		return w.b.outputs.MaxRefreshHz(w.outputs)
	}
	return 0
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
		if w.b.frameTimer != nil {
			w.b.frameTimer.ArmOnce(time.Microsecond)
		}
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
	if w.closed || !w.configured || w.surface.IsZero() || w.b.wl.Shm.IsZero() || width <= 0 || height <= 0 {
		return
	}
	if w.shm == nil {
		w.shm = wlshm.NewRing(w.b.wl.Shm, 4)
		w.shm.SetOnRelease(w.flushPendingShm)
	}
	effDamage := damage
	if w.pendingShm != nil {
		if w.pendingShm.fullDirty || len(damage) == 0 || w.pendingShm.width != width || w.pendingShm.height != height {
			effDamage = nil
		} else {
			effDamage = append(append([]image.Rectangle(nil), w.pendingShm.damage...), damage...)
		}
	}
	w.applyViewport()
	err := w.shm.Present(w.surface, pix, stride, width, height, w.opaque, effDamage)
	if errors.Is(err, wlshm.ErrBusy) {
		w.pendingShm = w.pendingShm.store(pix, stride, width, height, w.opaque, effDamage, int32(w.width), int32(w.height), w.scale)
		return
	}
	w.pendingShm = nil
	w.b.flush()
}

func (w *window) flushPendingShm() {
	if w.pendingShm == nil || w.closed || !w.configured || w.surface.IsZero() || w.shm == nil {
		return
	}
	p := w.pendingShm
	// Discard stale frames queued before a window resize or scale change so we
	// never attach an old buffer size under a new viewport/buffer_scale.
	if p.logW != int32(w.width) || p.logH != int32(w.height) || p.scale != w.scale {
		w.pendingShm = nil
		return
	}
	var dmg []image.Rectangle
	if !p.fullDirty {
		dmg = p.damage
	}
	w.applyViewport()
	if err := w.shm.Present(w.surface, p.pix, p.width*4, p.width, p.height, p.opaque, dmg); err == nil {
		w.pendingShm = nil
		w.b.flush()
	}
}

// --- driver.SurfaceInput implementation ---

func (w *window) SetCursor(c driver.Cursor) {
	w.cursor = c
	if w.b.pointerFocus == w && w.resizeEdge == wlxdg.ToplevelResizeEdgeNone {
		w.b.applyCursor(c)
	}
}

func (w *window) SetTextInput(t driver.TextInputState) {
	prev := w.textInputState
	switched := prev.Active && (!t.Active || prev.Client != t.Client || prev.Purpose != t.Purpose || t.NoInputMethod)
	if switched {
		w.clientComposition.Reset()
		w.hasLastIMESurr = false
	}
	w.textInputState = t
	if w.b.textInputFocus == w {
		w.b.syncTextInput(w, switched && t.Active && !t.NoInputMethod)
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
