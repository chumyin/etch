//go:build linux && !android && (amd64 || arm64)

package linux

import (
	"image"
	"math"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/ebitengine/purego"

	"github.com/ekesti/etch/internal/os/driver"
)

// The surface of a window that shows content Etch draws itself is a
// GtkDrawingArea: frames drawn in memory are painted with cairo in the
// draw signal, while native Wayland handles (wl_display and wl_surface)
// are exposed on SurfaceNative for direct Vulkan presentation. Vulkan
// surfaces on Wayland pace against compositor wl_surface.frame callbacks;
// software/X11 surfaces use GTK's frame clock. Keys go through a
// GtkIMContext while a text input has the focus.
//
// Frames drawn in memory are drawn in the frame clock's update phase, by a
// tick callback, before GTK paints: the area then asks GTK to repaint what
// they changed, which GTK paints from them, keeping the rest of its buffer
// and telling the compositor only that changed. A draw GTK asks for by
// itself, as when the window is resized or uncovered, draws a frame there.
//
// GTK paints, and its frame clock ticks for, only a window that shows: the
// first frame of a window made hidden is drawn while it is hidden, from an
// idle callback (drawHidden), which makes it ready to show
// (OnReadyToShow).

var (
	surfaceOnce                 sync.Once
	gtkDrawingAreaNew           func() ptr
	gtkWidgetSetCanFocus        func(w ptr, v bool)
	gtkWidgetAddEvents          func(w ptr, mask int32)
	gtkWidgetQueueDraw          func(w ptr)
	gtkWidgetQueueDrawArea      func(w ptr, x, y, width, height int32)
	gtkWidgetGetHasWindow       func(w ptr) bool
	gtkWidgetAddTickCallback    func(w, callback, data, notify ptr) uint32
	cairoClipExtents            func(cr ptr, x1, y1, x2, y2 *float64)
	gtkWidgetGetAllocatedWidth  func(w ptr) int32
	gtkWidgetGetAllocatedHeight func(w ptr) int32
	gtkWidgetGetScaleFactor     func(w ptr) int32
	gtkWidgetGetDisplay         func(w ptr) ptr
	gtkWidgetHasFocus           func(w ptr) bool
	gtkIMMulticontextNew        func() ptr
	gtkIMContextSetClientWindow func(im, win ptr)
	gtkIMContextFilterKeypress  func(im, event ptr) bool
	gtkIMContextFocusIn         func(im ptr)
	gtkIMContextFocusOut        func(im ptr)
	gtkIMContextReset           func(im ptr)
	gtkIMContextSetCursorLoc    func(im ptr, r *gdkRectangle)
	gtkIMContextGetPreedit      func(im ptr, str *ptr, attrs *ptr, cursor *int32)
	gdkKeyvalToUnicode          func(keyval uint32) uint32
	cairoImageSurfaceForData    func(data *byte, format, width, height, stride int32) ptr
	cairoSurfaceSetDeviceScale  func(s ptr, x, y float64)
	cairoSetSourceSurface       func(cr, s ptr, x, y float64)
	cairoSetOperator            func(cr ptr, op int32)
	cairoPaint                  func(cr ptr)
	gdkEventGetSourceDevice     func(e ptr) ptr
	gdkDeviceGetSource          func(d ptr) int32
	gdkEventGetAxis             func(e ptr, use int32, value *float64) bool
	gdkEventIsScrollStop        func(e ptr) bool
	gdkFrameClockGetFrameTime   func(clock ptr) int64
	gdkFrameClockGetRefreshInfo func(clock ptr, baseTime int64, refreshInterval, presentationTime *int64)

	cbSurfaceDraw, cbSurfaceSize, cbSurfaceRealize, cbSurfaceButton ptr
	cbSurfaceMotion, cbSurfaceLeave, cbSurfaceScroll, cbSurfaceKey  ptr
	cbSurfaceFocusIn, cbSurfaceFocusOut, cbSurfaceScale, cbIMCommit ptr
	cbIMPreedit, cbIMPreeditEnd                                     ptr
	cbSurfaceUnrealize, cbSurfaceTick, cbSurfaceGesture             ptr
	cbDrawHidden, cbWLFrameIdle, cbWLFrameDone                      ptr
	surfaceCursors                                                  = map[driver.Cursor]ptr{}

	wlOnce                         sync.Once
	wlAvailable                    bool
	libWaylandClient               ptr
	wlProxyMarshalArrayConstructor func(proxy ptr, opcode uint32, args *uintptr, iface ptr) ptr
	wlProxyAddListener             func(proxy ptr, impl *ptr, data ptr) int32
	wlProxyDestroy                 func(proxy ptr)
	wlCallbackInterface            ptr
	wlCallbackListener             [1]ptr

	// Hookable for deterministic unit tests in package linux.
	wlSurfaceFrameHook func(wlSurf, data ptr) ptr
	wlDestroyCBHook    func(cb ptr)
	wlFrameAvailHook   func() bool
)

func loadSurface() {
	surfaceOnce.Do(func() {
		t, d, c := libGTK, libGDK, libCairo
		mustBind(t, &gtkDrawingAreaNew, "gtk_drawing_area_new")
		mustBind(t, &gtkWidgetSetCanFocus, "gtk_widget_set_can_focus")
		mustBind(t, &gtkWidgetAddEvents, "gtk_widget_add_events")
		mustBind(t, &gtkWidgetQueueDraw, "gtk_widget_queue_draw")
		mustBind(t, &gtkWidgetQueueDrawArea, "gtk_widget_queue_draw_area")
		mustBind(t, &gtkWidgetGetHasWindow, "gtk_widget_get_has_window")
		mustBind(t, &gtkWidgetAddTickCallback, "gtk_widget_add_tick_callback")
		mustBind(c, &cairoClipExtents, "cairo_clip_extents")
		mustBind(t, &gtkWidgetGetAllocatedWidth, "gtk_widget_get_allocated_width")
		mustBind(t, &gtkWidgetGetAllocatedHeight, "gtk_widget_get_allocated_height")
		mustBind(t, &gtkWidgetGetScaleFactor, "gtk_widget_get_scale_factor")
		mustBind(t, &gtkWidgetGetDisplay, "gtk_widget_get_display")
		mustBind(t, &gtkWidgetHasFocus, "gtk_widget_has_focus")
		mustBind(t, &gtkIMMulticontextNew, "gtk_im_multicontext_new")
		mustBind(t, &gtkIMContextSetClientWindow, "gtk_im_context_set_client_window")
		mustBind(t, &gtkIMContextFilterKeypress, "gtk_im_context_filter_keypress")
		mustBind(t, &gtkIMContextFocusIn, "gtk_im_context_focus_in")
		mustBind(t, &gtkIMContextFocusOut, "gtk_im_context_focus_out")
		mustBind(t, &gtkIMContextReset, "gtk_im_context_reset")
		mustBind(t, &gtkIMContextSetCursorLoc, "gtk_im_context_set_cursor_location")
		mustBind(t, &gtkIMContextGetPreedit, "gtk_im_context_get_preedit_string")
		mustBind(d, &gdkKeyvalToUnicode, "gdk_keyval_to_unicode")
		mustBind(d, &gdkFrameClockGetFrameTime, "gdk_frame_clock_get_frame_time")
		mustBind(d, &gdkFrameClockGetRefreshInfo, "gdk_frame_clock_get_refresh_info")
		mustBind(c, &cairoImageSurfaceForData, "cairo_image_surface_create_for_data")
		mustBind(c, &cairoSurfaceSetDeviceScale, "cairo_surface_set_device_scale")
		mustBind(c, &cairoSetSourceSurface, "cairo_set_source_surface")
		mustBind(c, &cairoSetOperator, "cairo_set_operator")
		mustBind(c, &cairoPaint, "cairo_paint")
		mustBind(d, &gdkEventGetSourceDevice, "gdk_event_get_source_device")
		mustBind(d, &gdkDeviceGetSource, "gdk_device_get_source")
		mustBind(d, &gdkEventGetAxis, "gdk_event_get_axis")
		bind(d, &gdkEventIsScrollStop, "gdk_event_is_scroll_stop_event")
	})
}

type surface struct {
	clientComposition driver.InputComposition
	w                 *window
	area              ptr // GtkDrawingArea
	im                ptr // GtkIMContext
	cr                ptr // the cairo context of the draw signal in progress
	cursor            driver.Cursor
	// tick is the tick callback drawing frames in memory, while one is
	// asked for (RequestFrame); again tells that another was asked for
	// while it drew one, and ticking that it draws one.
	tick           uint32
	again, ticking bool
	// Native Wayland Vulkan frame-callback pacing (bypasses GTK 3's 60 Hz fallback timer).
	usedSoftware       bool
	wlFrameCB          ptr
	wlFrameIdle        uint32
	wlFrameDirty       bool
	wlArmedThisPresent bool
	// drawn tells that the content's first frame reached the surface
	// (FirstFrame), and hiddenFrame that the first frame of a window
	// hidden, which GTK never paints, waits for its idle callback
	// (drawHidden).
	drawn, hiddenFrame bool
	residency          driver.ResidencyTier
	opaque, opaqueSet  bool
	scrolling          bool
	hadNative          bool
	lastNative         driver.SurfaceNative
	// staged is the frame the tick callback drew, which the draw signal
	// paints in the same frame of the frame clock: the host's memory,
	// valid until it draws or frees another (see Idle).
	staged struct {
		pix                   []byte
		stride, width, height int
	}

	// held are the keys the content got pressed and not yet released,
	// whose releases the input method may take (cbSurfaceKey).
	held driver.HeldKeys
	// pinch is the scale of the touchpad's pinch in progress at its last
	// event, from 1 as it began.
	pinch float64
	// touch follows the fingers on the area; touched tells that GDK
	// gave it touches, which the mouse GTK made of them must not repeat.
	touch   driver.TouchGesture
	touched bool
	// points numbers the fingers, for the views that follow each.
	points touchPoints

	textInput bool
	composing bool
	caret     driver.RectF
	input     driver.TextInputState
	// lastKey is a copy of the last key press, which a context menu the
	// key opens shows for.
	lastKey ptr
	// down are the keys held, which tell a press's auto-repeat.
	down         keysDown
	lastPointer  ptr
	curEvent     ptr
	clicks       driver.ClickCounter
	buttons      uint8
	dragContext  ptr
	dragRequest  *driver.DragRequest
	dragError    error
	dragCanceled bool
	dragEscaped  bool
	dataDrop     *gtkDataDrop
}

// GDK event masks of the drawing area: pointer motion, button press and
// release, key press and release, enter and leave, focus, scroll, touch,
// smooth scroll and touchpad gestures.
const surfaceEvents = 1<<2 | 1<<8 | 1<<9 | 1<<10 | 1<<11 | 1<<12 | 1<<13 | 1<<14 | 1<<21 | 1<<22 | 1<<23 | 1<<24

func (w *window) createSurface() {
	loadSurface()
	data := ptr(w.id)
	s := &surface{w: w}
	s.im = gtkIMMulticontextNew()
	s.newArea()
	connect(s.im, "commit", cbIMCommit, data)
	connect(s.im, "preedit-changed", cbIMPreedit, data)
	connect(s.im, "preedit-end", cbIMPreeditEnd, data)
	s.connectSystem(data)
	w.surface = s
}

// newArea creates the surface's widget, a GtkDrawingArea that assistive
// technology sees the content of, and connects its input.
func (s *surface) newArea() {
	data := ptr(s.w.id)
	s.area = newSurfaceArea()
	gtkWidgetSetCanFocus(s.area, true)
	gtkWidgetAddEvents(s.area, surfaceEvents)
	// The edges of a frameless window resize it, as over a page.
	connect(s.area, "button-press-event", cbButtonPress, data)
	if s.w.undecorated() {
		connect(s.area, "motion-notify-event", cbMotion, data)
	}
	connect(s.area, "draw", cbSurfaceDraw, data)
	connect(s.area, "size-allocate", cbSurfaceSize, data)
	connect(s.area, "realize", cbSurfaceRealize, data)
	connect(s.area, "unrealize", cbSurfaceUnrealize, data)
	connect(s.area, "notify::scale-factor", cbSurfaceScale, data)
	connect(s.area, "button-press-event", cbSurfaceButton, data)
	connect(s.area, "button-release-event", cbSurfaceButton, data)
	connect(s.area, "motion-notify-event", cbSurfaceMotion, data)
	connect(s.area, "leave-notify-event", cbSurfaceLeave, data)
	connect(s.area, "scroll-event", cbSurfaceScroll, data)
	connect(s.area, "event", cbSurfaceGesture, data)
	connect(s.area, "key-press-event", cbSurfaceKey, data)
	connect(s.area, "key-release-event", cbSurfaceKey, data)
	connect(s.area, "focus-in-event", cbSurfaceFocusIn, data)
	connect(s.area, "focus-out-event", cbSurfaceFocusOut, data)
}

// contentWidget returns the widget showing the window's content.
func (w *window) contentWidget() ptr {
	if s := w.surface; s != nil {
		return s.area
	}
	return 0
}

// contentWindow returns the GdkWindow that receives the input of the
// window's content.
func (w *window) contentWindow() ptr {
	if w.surface != nil {
		return w.surface.eventWindow()
	}
	return 0
}

func (s *surface) destroy() {
	s.cancelPendingDrop()
	s.CancelDataDrag()
	s.cancelWLFrame()
	if s.lastPointer != 0 {
		gdkEventFree(s.lastPointer)
		s.lastPointer = 0
	}
	if s.im != 0 {
		gtkIMContextSetClientWindow(s.im, 0)
		gObjectUnref(s.im)
		s.im = 0
	}
	if s.lastKey != 0 {
		gdkEventFree(s.lastKey)
		s.lastKey = 0
	}
}

// popupTrigger returns the last press of a button or, in a surface, of a
// key in the window's content: the event a context menu shows for, whose
// time and serial GTK grabs the pointer with.
func (w *window) popupTrigger() ptr {
	ev := w.press.event
	if s := w.surface; s != nil && s.lastKey != 0 {
		// GdkEventButton and GdkEventKey: time 20.
		if ev == 0 || field[uint32](s.lastKey, 20)-field[uint32](ev, 20) < 1<<31 {
			ev = s.lastKey
		}
	}
	return ev
}

// Surface returns the surface of a window created with
// WindowOptions.Surface.
func (w *window) Surface() driver.Surface {
	if w.surface == nil {
		return nil
	}
	return w.surface
}

func (s *surface) Native() driver.SurfaceNative {
	n := driver.SurfaceNative{
		Widget:   s.area,
		Composed: s.w != nil && s.w.opts != nil && (s.w.opts.Transparent || s.w.opts.Flyout != nil),
	}
	if s.w != nil && s.w.b != nil {
		b := s.w.b
		n.WaylandDisplay = uintptr(b.waylandDisplay)
		if b.waylandSurface != nil && !s.w.closed {
			if gw := gtkWidgetGetWindow(s.w.win); gw != 0 {
				n.WaylandSurface = uintptr(b.waylandSurface(gw))
			}
		}
		n.X11Display = uintptr(b.x11Display)
		if b.x11WindowXID != nil && !s.w.closed {
			gw := gtkWidgetGetWindow(s.area)
			if gw == 0 {
				gw = gtkWidgetGetWindow(s.w.win)
			}
			if gw != 0 {
				n.X11Window = b.x11WindowXID(gw)
			}
		}
	}
	return n
}

// eventWindow returns the GdkWindow that receives the surface's input.
func (s *surface) eventWindow() ptr {
	if s.area == 0 {
		return 0
	}
	return gtkWidgetGetWindow(s.area)
}

func (s *surface) Size() (float64, float64, float64) {
	return float64(gtkWidgetGetAllocatedWidth(s.area)), float64(gtkWidgetGetAllocatedHeight(s.area)), float64(max(gtkWidgetGetScaleFactor(s.area), 1))
}

func (s *surface) Caps() driver.HostCaps {
	return driver.CapNativeDamage | driver.CapDisplayLink
}

func (s *surface) WideGamut() bool     { return false }
func (s *surface) ShowsMaterial() bool { return false }

func (s *surface) RequestFrame(_ driver.FrameUrgency) {
	if !s.drawn && !s.hiddenFrame && !s.w.closed && !s.w.IsVisible() {
		s.hiddenFrame = true
		gIdleAddFull(0, cbDrawHidden, ptr(s.w.id), 0)
	}
	if s.w.closed {
		return
	}
	if s.w.IsVisible() && s.useWaylandFrame() {
		s.wlFrameDirty = true
		if s.wlFrameCB == 0 {
			s.scheduleWLFrameIdle()
		}
		return
	}
	s.again = true
	if s.tick == 0 {
		s.tick = gtkWidgetAddTickCallback(s.area, cbSurfaceTick, ptr(s.w.id), 0)
	}
}

func (s *surface) FrameNow()                  { s.RequestFrame(driver.FrameImmediate) }
func (s *surface) SetFrameRate(float64)       {}
func (s *surface) SetBackground(driver.Color) {}

func (s *surface) SetResidency(tier driver.ResidencyTier) {
	s.residency = tier
	switch tier {
	case driver.ResidencyTier1A, driver.ResidencyTier1B, driver.ResidencyHidden, driver.ResidencyLowMemory:
		s.staged.pix = nil
		s.staged.width, s.staged.height, s.staged.stride = 0, 0, 0
	}
}

func (s *surface) SetOpaque(opaque bool) {
	if s.opaqueSet && s.opaque == opaque {
		return
	}
	s.opaque = opaque
	s.opaqueSet = true
}

func (s *surface) frameEvent(paced bool, ts, targetPresent, refreshPeriod time.Duration) driver.SurfaceEvent {
	if ts <= 0 {
		ts = driver.MonotonicNow()
	}
	if refreshPeriod <= 0 {
		if hz := s.RefreshRate(); hz > 0 && !math.IsInf(hz, 0) {
			refreshPeriod = time.Duration(float64(time.Second) / hz)
		}
	}
	if refreshPeriod > 0 && targetPresent <= ts {
		targetPresent = ts + refreshPeriod
	}
	return driver.SurfaceEvent{
		Kind:          driver.SurfaceFrame,
		Paced:         paced,
		Timestamp:     ts,
		TargetPresent: targetPresent,
		RefreshPeriod: refreshPeriod,
	}
}

// FirstFrame tells that the content's first frame reached the surface.
func (s *surface) FirstFrame() { s.drawn = true }

var (
	_ driver.RenderHost      = (*surface)(nil)
	_ driver.Surface         = (*surface)(nil)
	_ driver.DamageHost      = (*surface)(nil)
	_ driver.PresentNotifier = (*surface)(nil)
)

const (
	wlSurfaceFrameOpcode = 3
	gPriorityRedraw      = 120
)

func loadWaylandFrame() bool {
	if wlFrameAvailHook != nil {
		return wlFrameAvailHook()
	}
	wlOnce.Do(func() {
		lib, err := open("libwayland-client.so.0")
		if err != nil {
			return
		}
		libWaylandClient = lib
		if !bind(lib, &wlProxyMarshalArrayConstructor, "wl_proxy_marshal_array_constructor") ||
			!bind(lib, &wlProxyAddListener, "wl_proxy_add_listener") ||
			!bind(lib, &wlProxyDestroy, "wl_proxy_destroy") {
			return
		}
		iface, err := purego.Dlsym(lib, "wl_callback_interface")
		if err != nil || iface == 0 {
			return
		}
		wlCallbackInterface = iface
		if cbWLFrameDone != 0 {
			wlCallbackListener[0] = cbWLFrameDone
			wlAvailable = true
		}
	})
	return wlAvailable
}

func createWLFrameCB(wlSurf, data ptr) ptr {
	if wlSurfaceFrameHook != nil {
		return wlSurfaceFrameHook(wlSurf, data)
	}
	if !loadWaylandFrame() || wlSurf == 0 {
		return 0
	}
	var arg uintptr
	cb := wlProxyMarshalArrayConstructor(wlSurf, wlSurfaceFrameOpcode, &arg, wlCallbackInterface)
	if cb == 0 {
		return 0
	}
	if wlProxyAddListener(cb, &wlCallbackListener[0], data) != 0 {
		wlProxyDestroy(cb)
		return 0
	}
	return cb
}

func destroyWLFrameCB(cb ptr) {
	if cb == 0 {
		return
	}
	if wlDestroyCBHook != nil {
		wlDestroyCBHook(cb)
		return
	}
	if wlProxyDestroy != nil {
		wlProxyDestroy(cb)
	}
}

func (s *surface) waylandSurfaceHandle() ptr {
	if s == nil || s.w == nil || s.w.b == nil || s.w.closed {
		return 0
	}
	b := s.w.b
	if b.waylandDisplay == 0 || b.waylandSurface == nil {
		return 0
	}
	if gw := gtkWidgetGetWindow(s.w.win); gw != 0 {
		return b.waylandSurface(gw)
	}
	return 0
}

func (s *surface) useWaylandFrame() bool {
	return s != nil && !s.usedSoftware && s.waylandSurfaceHandle() != 0 && loadWaylandFrame()
}

func (s *surface) scheduleWLFrameIdle() {
	if s.wlFrameIdle == 0 && !s.w.closed {
		s.wlFrameIdle = gIdleAddFull(gPriorityRedraw, cbWLFrameIdle, ptr(s.w.id), 0)
	}
}

func (s *surface) cancelWLFrameCB() {
	if s.wlFrameCB != 0 {
		cb := s.wlFrameCB
		s.wlFrameCB = 0
		destroyWLFrameCB(cb)
	}
}

func (s *surface) cancelWLFrame() {
	s.cancelWLFrameCB()
	if s.wlFrameIdle != 0 && gSourceRemove != nil {
		id := s.wlFrameIdle
		s.wlFrameIdle = 0
		gSourceRemove(id)
	}
	s.wlFrameDirty = false
	s.wlArmedThisPresent = false
}

// WillPresent arms a Wayland wl_surface.frame callback before Vulkan commits
// the surface, so frame pacing tracks the actual compositor refresh rate.
func (s *surface) WillPresent() {
	s.wlArmedThisPresent = false
	if s.wlFrameCB != 0 || !s.useWaylandFrame() {
		return
	}
	wlSurf := s.waylandSurfaceHandle()
	if wlSurf == 0 {
		return
	}
	if cb := createWLFrameCB(wlSurf, ptr(s.w.id)); cb != 0 {
		s.wlFrameCB = cb
		s.wlArmedThisPresent = true
	}
}

// DidPresent cancels a newly armed Wayland callback if the present failed.
func (s *surface) DidPresent(committed bool) {
	if !committed && s.wlArmedThisPresent {
		s.cancelWLFrameCB()
	}
	s.wlArmedThisPresent = false
}

func (s *surface) onWLFrameDone(cb ptr) {
	destroyWLFrameCB(cb)
	if s == nil || s.wlFrameCB != cb {
		return
	}
	s.wlFrameCB = 0
	if s.wlFrameDirty && s.w != nil && !s.w.closed && s.w.IsVisible() {
		s.scheduleWLFrameIdle()
	}
}

func (s *surface) onWLFrameIdle() {
	s.wlFrameIdle = 0
	if s.w == nil || s.w.closed || !s.w.IsVisible() || !s.wlFrameDirty || s.wlFrameCB != 0 {
		return
	}
	s.wlFrameDirty = false
	s.send(s.frameEvent(true, driver.MonotonicNow(), 0, 0))
}

// drawHidden draws the content's first frame in a window hidden, which GTK
// neither paints nor ticks the frame clock of: the window is then ready to
// show. Realizing the window, without showing it, gives the area the size
// it shows at. A window shown since draws as GTK paints it.
func (s *surface) drawHidden() {
	s.hiddenFrame = false
	if s.drawn || s.w.closed || s.w.IsVisible() {
		return
	}
	gtkWidgetRealize(s.w.win)
	s.send(s.frameEvent(false, 0, 0, 0))
}

// queueDraw has the area paint again.
func (s *surface) queueDraw() {
	gtkWidgetQueueDraw(s.area)
}

// drawing tells that the area draws a frame: in its tick callback or its
// draw signal.
func (s *surface) drawing() bool { return s.ticking || s.cr != 0 }

// PresentDamage shows a frame drawn in memory that changed the last one
// only within damage. Drawn by the tick callback, it is painted where GTK
// repaints what changed; in the draw signal, it is painted whole, and what
// it changed outside GTK's clip is repainted in the next frame.
func (s *surface) PresentDamage(pix []byte, stride, width, height int, damage []image.Rectangle) {
	s.usedSoftware = true
	scale := max(int(gtkWidgetGetScaleFactor(s.area)), 1)
	// GTK takes the area to repaint in the coordinates of the widget's
	// GdkWindow: when the widget has none of its own, its parent's starts
	// above and left of it, by the title bar GTK draws, its shadow, or the menu bar.
	var at gdkRectangle
	if !gtkWidgetGetHasWindow(s.area) {
		gtkWidgetGetAllocation(s.area, &at)
	}
	queue := func(d image.Rectangle) {
		x0, y0 := d.Min.X/scale, d.Min.Y/scale
		gtkWidgetQueueDrawArea(s.area, at.X+int32(x0), at.Y+int32(y0), int32((d.Max.X+scale-1)/scale-x0), int32((d.Max.Y+scale-1)/scale-y0))
	}
	if !s.ticking {
		s.PresentPixels(pix, stride, width, height)
		if s.cr != 0 {
			var x0, y0, x1, y1 float64
			cairoClipExtents(s.cr, &x0, &y0, &x1, &y1)
			clip := image.Rect(int(math.Floor(x0))*scale, int(math.Floor(y0))*scale, int(math.Ceil(x1))*scale, int(math.Ceil(y1))*scale)
			for _, d := range damage {
				if !d.In(clip) {
					queue(d)
				}
			}
		}
		return
	}
	s.staged.pix, s.staged.stride, s.staged.width, s.staged.height = pix, stride, width, height
	for _, d := range damage {
		queue(d)
	}
}

// RefreshRate returns the refresh rate of the monitor showing the area.
func (s *surface) RefreshRate() float64 { return float64(s.refreshMilliHz()) / 1000 }

// Occluded reports whether nothing of the window shows on screen: while it
// is minimized or hidden.
func (s *surface) Occluded() bool { return s.w.state&stateIconified != 0 || !s.w.IsVisible() }

// refreshMilliHz returns the refresh rate of the monitor showing the area,
// in millihertz as GDK knows it, 0 when unknown: on Wayland the output the
// window last entered, on X11 the monitor with most of it.
func (s *surface) refreshMilliHz() int32 {
	if s.w == nil || s.w.closed || s.area == 0 {
		return 0
	}
	win := gtkWidgetGetWindow(s.area)
	if win == 0 {
		return 0
	}
	d := gdkWindowGetDisplay(win)
	if d == 0 {
		return 0
	}
	m := gdkDisplayGetMonitorAtWin(d, win)
	if m == 0 {
		return 0
	}
	return max(gdkMonitorGetRefreshRate(m), 0)
}

func (s *surface) PresentPixels(pix []byte, stride, width, height int) {
	s.usedSoftware = true
	if s.cr == 0 {
		// Frames are drawn in the draw signal; outside of it, ask for one.
		s.queueDraw()
		return
	}
	if width <= 0 || height <= 0 || stride < width*4 || len(pix) < stride*(height-1)+width*4 {
		return
	}
	const formatARGB32, operatorSource, operatorOver = 0, 1, 2 // premultiplied, native endian: BGRA
	img := cairoImageSurfaceForData(&pix[0], formatARGB32, int32(width), int32(height), int32(stride))
	scale := float64(max(gtkWidgetGetScaleFactor(s.area), 1))
	cairoSurfaceSetDeviceScale(img, scale, scale)
	cairoSetSourceSurface(s.cr, img, 0, 0)
	cairoSetOperator(s.cr, operatorSource)
	cairoPaint(s.cr)
	cairoSurfaceDestroy(img)
}

var cursorNames = map[driver.Cursor]string{
	driver.CursorDefault: "default", driver.CursorPointer: "pointer", driver.CursorText: "text",
	driver.CursorMove: "move", driver.CursorResizeEW: "ew-resize", driver.CursorResizeNS: "ns-resize",
	driver.CursorResizeNWSE: "nwse-resize", driver.CursorResizeNESW: "nesw-resize",
	driver.CursorNotAllowed: "not-allowed", driver.CursorCrosshair: "crosshair",
	driver.CursorGrab: "grab", driver.CursorGrabbing: "grabbing",
	driver.CursorResizeN: "n-resize", driver.CursorResizeE: "e-resize", driver.CursorResizeS: "s-resize",
	driver.CursorResizeW: "w-resize", driver.CursorResizeColumn: "col-resize", driver.CursorResizeRow: "row-resize",
	driver.CursorVerticalText: "vertical-text", driver.CursorCopy: "copy", driver.CursorAlias: "alias",
	driver.CursorContextMenu: "context-menu", driver.CursorNone: "none",
	driver.CursorProgress: "progress", driver.CursorWait: "wait", driver.CursorHelp: "help", driver.CursorCell: "cell",
	driver.CursorZoomIn: "zoom-in", driver.CursorZoomOut: "zoom-out", driver.CursorAllScroll: "all-scroll",
	driver.CursorNoDrop: "no-drop",
}

// cursorFallbacks are the nearest cursors for those a cursor theme may
// lack, which GDK finds no X cursor for either.
var cursorFallbacks = map[driver.Cursor]string{
	driver.CursorProgress: "wait", driver.CursorCell: "crosshair",
	driver.CursorAllScroll: "move", driver.CursorNoDrop: "not-allowed",
}

func (s *surface) SetCursor(c driver.Cursor) {
	s.cursor = c
	win := s.eventWindow()
	if win == 0 || s.w.cursor.on {
		return // a resize cursor of the edges shows
	}
	cur, ok := surfaceCursors[c]
	if !ok {
		name := cursorNames[c]
		if name == "" {
			name = "default"
		}
		cur = gdkCursorNewFromName(gtkWidgetGetDisplay(s.area), cs(name))
		if fallback := cursorFallbacks[c]; cur == 0 && fallback != "" {
			cur = gdkCursorNewFromName(gtkWidgetGetDisplay(s.area), cs(fallback))
		}
		surfaceCursors[c] = cur
	}
	gdkWindowSetCursor(win, cur)
}

func (s *surface) SetTextInput(t driver.TextInputState) {
	active, caret := t.Active, t.Caret
	if s.textInput && (!active || s.input.Client != t.Client || t.NoInputMethod) {
		s.clientComposition.Reset()
		s.composing = false
		gtkIMContextReset(s.im)
	}
	// Without input methods, the input context loses the focus, as a
	// Wayland compositor's input method grabs the keys while it has it,
	// and keys type the layout's characters (typed), as winit's do.
	if was, raw := s.rawInput(), active && t.NoInputMethod; raw != was {
		if raw {
			gtkIMContextFocusOut(s.im)
		} else if gtkWidgetHasFocus(s.area) {
			gtkIMContextFocusIn(s.im)
		}
	}
	s.input = t
	s.textInput, s.caret = active, caret
	if active {
		r := gdkRectangle{X: int32(caret.X), Y: int32(caret.Y), Width: max(int32(caret.W), 1), Height: int32(caret.H + 0.5)}
		gtkIMContextSetCursorLoc(s.im, &r)
	}
}

// rawInput reports whether the focused element takes text with input
// methods off (NoInputMethod).
func (s *surface) rawInput() bool { return s.textInput && s.input.NoInputMethod }

// typed sends the text a key press types with input methods off: the
// character of its keyval, unless a modifier makes it a shortcut, as
// GtkIMContextSimple has it.
func (s *surface) typed(event ptr) {
	if event == 0 {
		return
	}
	if gdkMods(field[uint32](event, 24))&(driver.ModCtrl|driver.ModAlt|driver.ModSuper) != 0 {
		return
	}
	r := rune(gdkKeyvalToUnicode(field[uint32](event, 28)))
	if r < 0x20 || r == 0x7F {
		return
	}
	s.commit(string(r))
}

// commit sends text typed or committed by an input method.
func (s *surface) commit(text string) {
	if c := s.input.Client; c != nil {
		s.clientComposition.Replace(c, nil, text)
		return
	}
	if text != "" {
		s.send(driver.SurfaceEvent{Kind: driver.TextInput, Text: text})
	}
}

func (s *surface) send(ev driver.SurfaceEvent) driver.EventOutcome {
	if ev.Kind == driver.PointerDown || ev.Kind == driver.SurfaceBlur {
		s.clientComposition.Reset()
	}
	if !s.held.Track(ev) {
		return driver.OutcomeIgnored
	}
	if s.w.closed {
		return driver.OutcomeIgnored
	}
	if ev.Timestamp == 0 {
		ev.Timestamp = driver.MonotonicNow()
	}
	return s.w.h.SurfaceEvent(ev)
}

// grabBroken handles a GdkEventGrabBroken (GDK_GRAB_BROKEN, 35: type 0,
// keyboard 20): the pointer's grab of a press, implicit or not, went to
// another window, as a menu popping up, or ended as the window hid, and
// the release will not come here. The press ends with none
// (platform.PointerCancel), unless it starts a data drag (StartDataDrag),
// whose end ends it.
func (s *surface) grabBroken(event ptr) {
	if event == 0 || field[int32](event, 20) != 0 || s.dragRequest != nil {
		return // the keyboard's grab, or the drag's
	}
	if s.lastPointer != 0 {
		gdkEventFree(s.lastPointer)
		s.lastPointer = 0
	}
	s.send(driver.SurfaceEvent{Kind: driver.PointerCancel})
}

// touchEvent gives a GdkEventTouch (GDK_TOUCH_BEGIN 37, UPDATE 38, END
// 39, CANCEL 40) to the surface's gesture and sends what it does.
// GdkEventTouch, as GdkEventButton up to state: type 0, time 20, x 24,
// y 32, state 48, sequence 56, emulating_pointer 64.
func (s *surface) touchEvent(typ int32, event ptr) {
	if event == 0 {
		return
	}
	s.touched = true
	seq, x, y, t := field[ptr](event, 56), field[float64](event, 24), field[float64](event, 32), field[uint32](event, 20)
	// Each finger, for the views that follow each, besides what the
	// gesture makes of them. GDK tells no size of their contact: Width
	// and Height stay 0.
	finger := driver.SurfaceEvent{Kind: driver.TouchCancel}
	if typ == 37 && field[int32](event, 64) != 0 {
		for _, finger.ID = range s.points.reset() {
			s.send(finger)
		}
	}
	if kind, id, ok := s.points.event(typ, seq); ok {
		finger.Kind, finger.ID, finger.X, finger.Y = kind, id, x, y
		finger.Mods, finger.Pressure = gdkMods(field[uint32](event, 48)), eventPressure(event)
		s.send(finger)
	}
	var evs []driver.SurfaceEvent
	switch typ {
	case 37:
		if field[int32](event, 64) != 0 {
			// The first finger of new touches: no other is down, whatever
			// ended unseen, as under a grab.
			s.touch.Reset()
		}
		evs = s.touch.Begin(seq, x, y, t)
	case 38:
		evs = s.touch.Move(seq, x, y)
	default:
		evs = s.touch.End(seq, x, y, t, typ == 40)
	}
	mods := gdkMods(field[uint32](event, 48))
	pressure := eventPressure(event)
	for _, ev := range evs {
		ev.Mods = mods
		ev.Pointer, ev.Pressure = driver.PointerTouch, pressure
		ev.Buttons = s.buttons
		if ev.Kind == driver.PointerScroll && ev.ScrollPhase == driver.ScrollPhaseNone {
			ev.ScrollPhase = driver.ScrollPhaseChanged
		}
		if ev.Kind == driver.PointerDown {
			if !gtkWidgetHasFocus(s.area) {
				gtkWidgetGrabFocus(s.area)
			}
			// Taps land further apart than clicks.
			dc := doubleClick()
			dc.DX, dc.DY = max(dc.DX, driver.TouchSlop), max(dc.DY, driver.TouchSlop)
			ev.Clicks = s.clicks.Press(ev.Button, ev.X, ev.Y, t, dc)
			// A menu the tap opens shows for it.
			if s.w.press.event != 0 {
				gdkEventFree(s.w.press.event)
			}
			s.w.press.event = gdkEventCopy(event)
		}
		s.send(ev)
	}
}

// eventDevice returns the device of a button or motion event, by its
// source device, and the pressure of its axes: a tablet's pen or eraser,
// or a touchscreen's finger GTK makes a mouse of, else a mouse or a
// touchpad, whose pressure the content leaves to Pointer Events' default.
func eventDevice(event ptr) (driver.PointerKind, float64) {
	if event == 0 {
		return driver.PointerMouse, 0
	}
	k := driver.PointerMouse
	if d := gdkEventGetSourceDevice(event); d != 0 {
		switch gdkDeviceGetSource(d) {
		case 1, 2: // GDK_SOURCE_PEN, GDK_SOURCE_ERASER
			k = driver.PointerPen
		case 5: // GDK_SOURCE_TOUCHSCREEN
			k = driver.PointerTouch
		}
	}
	if k == driver.PointerMouse {
		return k, 0
	}
	return k, eventPressure(event)
}

// eventPressure returns the pressure of an event's axes, which GDK
// scales from 0 to 1 (GDK_AXIS_PRESSURE), or 0 for none.
func eventPressure(event ptr) float64 {
	if event == 0 {
		return 0
	}
	var v float64
	if !gdkEventGetAxis(event, 3, &v) {
		return 0
	}
	return v
}

// emulated tells that a button or motion event is the mouse GTK makes of
// a finger, once the area has had touches of its own.
func (s *surface) emulated(event ptr) bool {
	if !s.touched || event == 0 {
		return false
	}
	d := gdkEventGetSourceDevice(event)
	return d != 0 && gdkDeviceGetSource(d) == 5 // GDK_SOURCE_TOUCHSCREEN
}

// scrollEvent converts a GdkEventScroll to the content's scroll, at its
// point moved by ox, oy: from the window it came to, a web view's, to the
// area's. GdkEventScroll: x 24, y 32, state 40, direction 44, delta_x 72,
// delta_y 80.
func scrollEvent(event ptr, ox, oy float64) driver.SurfaceEvent {
	if event == 0 {
		return driver.SurfaceEvent{Kind: driver.PointerScroll, X: ox, Y: oy}
	}
	state := field[uint32](event, 40)
	ev := driver.SurfaceEvent{
		Kind:    driver.PointerScroll,
		X:       ox + field[float64](event, 24),
		Y:       oy + field[float64](event, 32),
		Buttons: gdkButtons(state),
		Mods:    gdkMods(state),
	}
	const step = 50
	switch field[int32](event, 44) {
	case 0:
		ev.DY = -step
	case 1:
		ev.DY = step
	case 2:
		ev.DX = -step
	case 3:
		ev.DX = step
	case 4: // smooth
		dx, dy := field[float64](event, 72), field[float64](event, 80)
		ev.DX, ev.DY = dx*step, dy*step
		ev.Precise = dx != float64(int64(dx)) || dy != float64(int64(dy))
		if gdkEventIsScrollStop != nil && gdkEventIsScrollStop(event) {
			ev.ScrollPhase = driver.ScrollPhaseEnded
		} else {
			ev.ScrollPhase = driver.ScrollPhaseChanged
		}
	}
	return ev
}

func gdkButtons(state uint32) uint8 {
	var b uint8
	if state&(1<<8) != 0 { // GDK_BUTTON1_MASK (primary)
		b |= 1 << 0
	}
	if state&(1<<10) != 0 { // GDK_BUTTON3_MASK (secondary)
		b |= 1 << 1
	}
	if state&(1<<9) != 0 { // GDK_BUTTON2_MASK (middle)
		b |= 1 << 2
	}
	return b
}

func gdkMods(state uint32) driver.Modifiers {
	var m driver.Modifiers
	if state&1 != 0 {
		m |= driver.ModShift
	}
	if state&(1<<2) != 0 {
		m |= driver.ModCtrl
	}
	if state&(1<<3) != 0 {
		m |= driver.ModAlt
	}
	if state&(1<<26|1<<28) != 0 {
		m |= driver.ModSuper
	}
	return m
}

// modifierKeyval is the modifier a GDK keyval presses: Shift_L/R, Control_L/R,
// Alt_L/R and Meta_L/R, Super_L/R and Hyper_L/R; 0 for other keys.
func modifierKeyval(keyval uint32) driver.Modifiers {
	switch keyval {
	case 0xffe1, 0xffe2:
		return driver.ModShift
	case 0xffe3, 0xffe4:
		return driver.ModCtrl
	case 0xffe9, 0xffea, 0xffe7, 0xffe8:
		return driver.ModAlt
	case 0xffeb, 0xffec, 0xffed, 0xffee:
		return driver.ModSuper
	}
	return 0
}

var gdkKeys = map[uint32]driver.Key{
	0xff0d: driver.KeyEnter, 0xff8d: driver.KeyEnter, 0xff1b: driver.KeyEscape, 0xff08: driver.KeyBackspace,
	0xff09: driver.KeyTab, 0xfe20: driver.KeyTab, 0x20: driver.KeySpace, 0xffff: driver.KeyDelete,
	0xff9f: driver.KeyDelete, 0xff63: driver.KeyInsert, 0xff50: driver.KeyHome, 0xff95: driver.KeyHome,
	0xff57: driver.KeyEnd, 0xff9c: driver.KeyEnd, 0xff55: driver.KeyPageUp, 0xff9a: driver.KeyPageUp,
	0xff56: driver.KeyPageDown, 0xff9b: driver.KeyPageDown, 0xff51: driver.KeyLeft, 0xff96: driver.KeyLeft,
	0xff52: driver.KeyUp, 0xff97: driver.KeyUp, 0xff53: driver.KeyRight, 0xff98: driver.KeyRight,
	0xff54: driver.KeyDown, 0xff99: driver.KeyDown, 0xff67: driver.KeyContextMenu,
	0x1008ff26: driver.KeyBack, 0x1008ff27: driver.KeyForward, // XF86Back, XF86Forward
}

func keyvalKey(keyval uint32) driver.Key {
	if k, ok := gdkKeys[keyval]; ok {
		return k
	}
	if keyval >= 0xffbe && keyval <= 0xffc9 {
		return driver.KeyF1 + driver.Key(keyval-0xffbe)
	}
	if r := gdkKeyvalToUnicode(keyval); r != 0 {
		return driver.KeyForRune(rune(r))
	}
	return driver.KeyUnknown
}

// eventPhysicalKey reads GdkEventKey.hardware_keycode on the supported
// 64-bit GTK ABI. X11 and Wayland expose the evdev code plus 8 here.
func eventPhysicalKey(event ptr) driver.Key {
	if event == 0 {
		return driver.KeyUnknown
	}
	if code := field[uint16](event, 48); code >= 8 {
		return driver.KeyForScancode(code - 8)
	}
	return driver.KeyUnknown
}

// eventKeyCode reads the key by position from GdkEventKey.hardware_keycode,
// as eventPhysicalKey does, on any keyboard.
func eventKeyCode(event ptr) driver.KeyCode {
	if event == 0 {
		return driver.CodeUnknown
	}
	if code := field[uint16](event, 48); code >= 8 {
		return driver.KeyCodeForEvdev(code - 8)
	}
	return driver.CodeUnknown
}

// keyEvent handles a GdkEventKey (type 0, state 24, keyval 28,
// hardware_keycode 48), and reports whether it stops there.
func (s *surface) keyEvent(event ptr) bool {
	if event == 0 {
		return false
	}
	kind := driver.KeyPressed
	repeat := false
	keycode := field[uint16](event, 48)
	if field[int32](event, 0) == 9 { // GDK_KEY_RELEASE
		kind = driver.KeyReleased
		s.down.release(keycode)
	} else {
		// Before the input method sees it, which may take the press
		// or the release.
		repeat = s.down.press(keycode)
		s.clientComposition.Reset()
		if s.lastKey != 0 {
			gdkEventFree(s.lastKey)
		}
		s.lastKey = gdkEventCopy(event)
	}
	keyval := field[uint32](event, 28)
	// A modifier key on its own: the state is the one before the
	// event, so the key's own bit goes in or out, unless the same
	// modifier of the other side stays held.
	if bit := modifierKeyval(keyval); bit != 0 {
		state := gdkMods(field[uint32](event, 24))
		if kind == driver.KeyPressed || s.down.otherSideHeld(keycode) {
			state |= bit
		} else {
			state &^= bit
		}
		s.send(driver.SurfaceEvent{Kind: driver.ModifiersChanged, Mods: state})
		_, taken := s.rawKey(kind, event, state, repeat)
		return taken
	}
	// Let the IM consume key releases or active-composition presses before KeyPressed.
	if s.textInput && !s.rawInput() && s.im != 0 && (kind == driver.KeyReleased || s.composing) {
		if gtkIMContextFilterKeypress(s.im, event) {
			if kind == driver.KeyReleased {
				// The input method took the release of a key the content
				// got pressed, as the focus moved to a text input while
				// the key was held: the key goes up all the same. One it
				// hands back, as IBus and Fcitx do the keys they leave,
				// comes again, which held keeps from the content.
				s.held.Lift(keyvalKey(keyval), eventPhysicalKey(event), gdkMods(field[uint32](event, 24)), s.send)
			}
			return true
		}
	}
	k := keyvalKey(keyval)
	mods := gdkMods(field[uint32](event, 24))
	physical := eventPhysicalKey(event)
	code := eventKeyCode(event)
	// A key the layout types no US key for, as S on a Cyrillic layout,
	// still reaches shortcuts by its position.
	// A release is sent whatever the modifiers held now, so that a press
	// sent as a chord is let go of even after Ctrl was.
	if k == driver.KeyUnknown {
		switch {
		case kind == driver.KeyReleased && physical != driver.KeyUnknown:
			s.send(driver.SurfaceEvent{Kind: kind, PhysicalKey: physical, Code: code, Mods: mods})
			return false
		case !driver.KeyByPosition(k, physical, mods):
			outcome, taken := s.rawKey(kind, event, mods, repeat)
			if kind == driver.KeyPressed && outcome != driver.OutcomeHandled {
				if s.rawInput() {
					s.typed(event)
				} else if s.textInput && !s.composing && s.im != 0 {
					gtkIMContextFilterKeypress(s.im, event)
				}
			}
			return taken
		}
	}
	outcome := s.send(driver.SurfaceEvent{Kind: kind, Key: k, PhysicalKey: physical, Code: code, Mods: mods, Repeat: repeat})
	if kind == driver.KeyPressed && outcome != driver.OutcomeHandled {
		if s.rawInput() {
			s.typed(event)
		} else if s.textInput && !s.composing && s.im != 0 {
			gtkIMContextFilterKeypress(s.im, event)
		}
	}
	return true
}

// rawKey sends a key shortcuts have no name for, whose keyval tells nothing
// (a modifier, a lock key, one the layout types no US key for), by its
// position, and reports its outcome and whether the content consumed it.
func (s *surface) rawKey(kind driver.SurfaceEventKind, event ptr, mods driver.Modifiers, repeat bool) (driver.EventOutcome, bool) {
	code := eventKeyCode(event)
	if code == driver.CodeUnknown {
		return driver.OutcomeIgnored, false
	}
	raw := driver.RawKeyPressed
	if kind == driver.KeyReleased {
		raw = driver.RawKeyReleased
	}
	out := s.send(driver.SurfaceEvent{Kind: raw, PhysicalKey: eventPhysicalKey(event), Code: code, Mods: mods, Repeat: repeat})
	return out, out.Consumed()
}

func (b *Backend) surfaceOf(data ptr) *surface {
	if w := b.window(data); w != nil {
		return w.surface
	}
	return nil
}

func initSurfaceCallbacks() {
	b := func() *Backend { return theBackend }
	cbSurfaceDraw = purego.NewCallback(func(widget, cr, data ptr) bool {
		s := b().surfaceOf(data)
		if s == nil {
			return true
		}
		if cr == 0 {
			return true
		}
		s.cr = cr
		// The frame the tick callback drew, unless GTK resized the area
		// since; else GTK asked for this draw by itself, and the content
		// draws a frame now.
		st := &s.staged
		w, h, scale := s.Size()
		if st.pix != nil && st.width == int(math.Ceil(w*scale)) && st.height == int(math.Ceil(h*scale)) {
			s.PresentPixels(st.pix, st.stride, st.width, st.height)
		} else {
			s.send(s.frameEvent(false, 0, 0, 0))
		}
		st.pix = nil
		s.cr = 0
		return true
	})
	// The tick callback draws the frames asked for in memory, before GTK
	// paints, as long as they are asked for.
	cbSurfaceTick = purego.NewCallback(func(widget, clock, data ptr) bool {
		s := b().surfaceOf(data)
		if s == nil {
			return false
		}
		s.again, s.ticking, s.staged.pix = false, true, nil
		ts := driver.MonotonicNow()
		var targetPresent, refreshPeriod time.Duration
		if clock != 0 {
			base := gdkFrameClockGetFrameTime(clock)
			var intervalUS, presUS int64
			gdkFrameClockGetRefreshInfo(clock, base, &intervalUS, &presUS)
			if intervalUS > 0 {
				refreshPeriod = time.Duration(intervalUS) * time.Microsecond
			}
			if base > 0 && presUS > base {
				targetPresent = ts + time.Duration(presUS-base)*time.Microsecond
			}
		}
		s.send(s.frameEvent(true, ts, targetPresent, refreshPeriod))
		s.ticking = false
		if !s.again {
			s.tick = 0
		}
		return s.again
	})
	cbDrawHidden = purego.NewCallback(func(data ptr) int32 {
		if s := b().surfaceOf(data); s != nil {
			s.drawHidden()
		}
		return 0 // G_SOURCE_REMOVE
	})
	cbWLFrameIdle = purego.NewCallback(func(data ptr) int32 {
		if s := b().surfaceOf(data); s != nil {
			s.onWLFrameIdle()
		}
		return 0 // G_SOURCE_REMOVE
	})
	cbWLFrameDone = purego.NewCallback(func(data, cb ptr, _ uint32) {
		if s := b().surfaceOf(data); s != nil {
			s.onWLFrameDone(cb)
		} else {
			destroyWLFrameCB(cb)
		}
	})
	cbSurfaceSize = purego.NewCallback(func(widget, allocation, data ptr) {
		if s := b().surfaceOf(data); s != nil {
			s.send(driver.SurfaceEvent{Kind: driver.SurfaceResize})
		}
	})
	cbSurfaceScale = purego.NewCallback(func(widget, pspec, data ptr) {
		if s := b().surfaceOf(data); s != nil {
			s.send(driver.SurfaceEvent{Kind: driver.SurfaceResize})
			s.queueDraw()
		}
	})
	// Input methods let go of the GdkWindow before it goes, as GtkEntry
	// has them: fcitx5's disconnects from it.
	cbSurfaceUnrealize = purego.NewCallback(func(widget, data ptr) {
		if s := b().surfaceOf(data); s != nil {
			s.cancelWLFrame()
			s.hadNative = false
			s.lastNative = driver.SurfaceNative{}
			s.scrolling = false
			gtkIMContextSetClientWindow(s.im, 0)
		}
	})
	cbSurfaceRealize = purego.NewCallback(func(widget, data ptr) {
		if s := b().surfaceOf(data); s != nil {
			gw := s.eventWindow()
			gtkIMContextSetClientWindow(s.im, gw)
			if s.w != nil && s.w.b != nil && s.w.b.gdkWindowEnsureNative != nil && gw != 0 && s.w.b.x11Display != 0 {
				s.w.b.gdkWindowEnsureNative(gw)
			}
			nat := s.Native()
			hasHandle := nat.WaylandSurface != 0 || nat.X11Window != 0
			if hasHandle && (!s.hadNative ||
				nat.WaylandSurface != s.lastNative.WaylandSurface ||
				nat.X11Window != s.lastNative.X11Window ||
				nat.Widget != s.lastNative.Widget) {
				s.hadNative = true
				s.lastNative = nat
				s.send(driver.SurfaceEvent{Kind: driver.SurfaceRenew})
			}
			if s.cursor != driver.CursorDefault {
				s.SetCursor(s.cursor) // on the area that took another's place
			}
		}
	})
	// GdkEventButton: type 0, time 20, x 24, y 32, state 48, button 52.
	cbSurfaceButton = purego.NewCallback(func(widget, event, data ptr) bool {
		s := b().surfaceOf(data)
		if s == nil || event == 0 {
			return false
		}
		typ := field[int32](event, 0)
		if typ != 4 && typ != 7 || s.emulated(event) { // GDK_BUTTON_PRESS, GDK_BUTTON_RELEASE: GTK's own double click events add nothing
			return true
		}
		n, mods := field[uint32](event, 52), gdkMods(field[uint32](event, 48))
		if n == 8 || n == 9 {
			// The side buttons go back and forward, as keys do.
			kind, k := driver.KeyPressed, driver.KeyBack
			if typ == 7 {
				kind = driver.KeyReleased
			}
			if n == 9 {
				k = driver.KeyForward
			}
			s.send(driver.SurfaceEvent{Kind: kind, Key: k, Mods: mods})
			return true
		}
		button, ok := mouseButton(n)
		if !ok {
			return true
		}
		prev := s.curEvent
		s.curEvent = event
		defer func() { s.curEvent = prev }()
		kind := driver.PointerDown
		if typ == 7 {
			kind = driver.PointerUp
		} else if !gtkWidgetHasFocus(s.area) {
			gtkWidgetGrabFocus(s.area)
		}
		if kind == driver.PointerDown && button == 0 {
			if s.lastPointer != 0 {
				gdkEventFree(s.lastPointer)
			}
			s.lastPointer = gdkEventCopy(event)
		}
		x, y := field[float64](event, 24), field[float64](event, 32)
		clicks := 0
		if kind == driver.PointerDown {
			clicks = s.clicks.Press(button, x, y, field[uint32](event, 20), doubleClick())
		}
		pointer, pressure := eventDevice(event)
		if kind == driver.PointerDown {
			s.buttons |= 1 << uint(min(max(button, 0), 7))
		} else if kind == driver.PointerUp {
			s.buttons &^= 1 << uint(min(max(button, 0), 7))
		}
		s.send(driver.SurfaceEvent{Kind: kind, X: x, Y: y, Button: button, Buttons: s.buttons, Clicks: clicks, Mods: mods, Pointer: pointer, Pressure: pressure})
		if kind == driver.PointerUp && button == 0 && s.dragRequest == nil && s.lastPointer != 0 {
			gdkEventFree(s.lastPointer)
			s.lastPointer = 0
		}
		return true
	})
	// GdkEventMotion: x 24, y 32, state 48.
	cbSurfaceMotion = purego.NewCallback(func(widget, event, data ptr) bool {
		if s := b().surfaceOf(data); s != nil && event != 0 && !s.emulated(event) {
			prev := s.curEvent
			s.curEvent = event
			defer func() { s.curEvent = prev }()
			state := field[uint32](event, 48)
			pointer, pressure := eventDevice(event)
			s.buttons = gdkButtons(state)
			s.send(driver.SurfaceEvent{Kind: driver.PointerMove, X: field[float64](event, 24), Y: field[float64](event, 32), Buttons: s.buttons, Mods: gdkMods(state), Pointer: pointer, Pressure: pressure})
		}
		return false
	})
	// GdkEventCrossing: mode 72; only normal crossings leave.
	cbSurfaceLeave = purego.NewCallback(func(widget, event, data ptr) bool {
		if s := b().surfaceOf(data); s != nil && event != 0 && field[int32](event, 72) == 0 {
			s.send(driver.SurfaceEvent{Kind: driver.PointerLeave})
		}
		return false
	})
	cbSurfaceScroll = purego.NewCallback(func(widget, event, data ptr) bool {
		s := b().surfaceOf(data)
		if s == nil || event == 0 {
			return false
		}
		ev := scrollEvent(event, 0, 0)
		switch ev.ScrollPhase {
		case driver.ScrollPhaseEnded:
			s.scrolling = false
		case driver.ScrollPhaseChanged:
			if !s.scrolling {
				s.scrolling = true
				ev.ScrollPhase = driver.ScrollPhaseBegan
			}
		default:
			s.scrolling = false
		}
		s.send(ev)
		return true
	})
	// The touchscreen's touches, before GTK's touch-event handler, the
	// touchpad's pinches, which have no signal of their own in GTK 3, and
	// the pointer's grab broken.
	cbSurfaceGesture = purego.NewCallback(func(widget, event, data ptr) bool {
		if event == 0 {
			return false
		}
		typ := field[int32](event, 0)
		if typ == 35 {
			if s := b().surfaceOf(data); s != nil {
				s.grabBroken(event)
			}
			return false
		}
		if typ < 37 || typ > 40 && typ != 42 {
			return false
		}
		s := b().surfaceOf(data)
		if s == nil {
			return false
		}
		if typ != 42 {
			// Taken here, the touch reaches no touch-event handler: GTK's
			// own makes the first finger the mouse.
			s.touchEvent(typ, event)
			return true
		}
		// GdkEventTouchpadPinch (GDK_TOUCHPAD_PINCH, 42): type 0, phase 17,
		// x 24, y 32, scale 64 (from 1 as the pinch began), state 88. GDK
		// reports pinches on Wayland; X11 has none.
		scale := field[float64](event, 64)
		switch field[int8](event, 17) {
		case 0: // begin
			s.pinch = 1
		case 1: // update
			if s.pinch > 0 && scale > 0 {
				s.send(driver.SurfaceEvent{Kind: driver.PointerZoom, X: field[float64](event, 24), Y: field[float64](event, 32), Scale: scale / s.pinch, Mods: gdkMods(field[uint32](event, 88))})
			}
			s.pinch = scale
		default: // end, cancel
			s.pinch = 0
		}
		return true
	})
	cbSurfaceKey = purego.NewCallback(func(widget, event, data ptr) bool {
		s := b().surfaceOf(data)
		return s != nil && event != 0 && s.keyEvent(event)
	})
	cbSurfaceFocusIn = purego.NewCallback(func(widget, event, data ptr) bool {
		if s := b().surfaceOf(data); s != nil {
			if !s.rawInput() {
				gtkIMContextFocusIn(s.im)
			}
			s.send(driver.SurfaceEvent{Kind: driver.SurfaceFocus})
		}
		return false
	})
	cbSurfaceFocusOut = purego.NewCallback(func(widget, event, data ptr) bool {
		if s := b().surfaceOf(data); s != nil {
			s.buttons = 0
			s.composing = false
			gtkIMContextFocusOut(s.im)
			s.down.clear()
			s.send(driver.SurfaceEvent{Kind: driver.SurfaceBlur})
		}
		return false
	})
	cbIMCommit = purego.NewCallback(func(im, str, data ptr) {
		if s := b().surfaceOf(data); s != nil {
			s.composing = false
			s.commit(goStr(str))
		}
	})
	cbIMPreedit = purego.NewCallback(func(im, data ptr) {
		s := b().surfaceOf(data)
		if s == nil || s.im == 0 {
			return
		}
		var str ptr
		var cursor int32
		gtkIMContextGetPreedit(s.im, &str, nil, &cursor)
		text := takeStr(str)
		s.composing = text != ""
		if c := s.input.Client; c != nil {
			s.clientComposition.Reset()
			runes := []rune(text)
			pos := max(min(int(cursor), len(runes)), 0)
			caret := driver.UTF16Len(string(runes[:pos]))
			c.SetMarkedText(nil, text, driver.TextRange{Start: caret, End: caret})
			return
		}
		s.send(driver.SurfaceEvent{Kind: driver.TextComposition, Text: text, Caret: max(min(int(cursor), utf8.RuneCountInString(text)), 0)})
	})
	cbIMPreeditEnd = purego.NewCallback(func(im, data ptr) {
		if s := b().surfaceOf(data); s != nil {
			s.composing = false
			if c := s.input.Client; c != nil {
				s.clientComposition.End(c)
				return
			}
			s.send(driver.SurfaceEvent{Kind: driver.TextComposition})
		}
	})
}

func mouseButton(n uint32) (int, bool) {
	switch n {
	case 1:
		return 0, true
	case 2:
		return 2, true
	case 3:
		return 1, true
	default:
		return 0, false
	}
}
