package enginetest

import (
	"fmt"
	"github.com/ekesti/etch/gfx/gpu"
	"github.com/ekesti/etch/gfx/scene"
	backend "github.com/ekesti/etch/internal/gpu"
	"github.com/ekesti/etch/internal/gpu/software"
	"github.com/ekesti/etch/internal/os/content"
	"github.com/ekesti/etch/internal/os/driver"
	"github.com/ekesti/etch/internal/os/mock"
	"github.com/ekesti/etch/rt/engine"
	"github.com/ekesti/etch/rt/probe"
	"github.com/ekesti/etch/sys/input"
	"github.com/ekesti/etch/sys/transfer"
	"time"
)

// HarnessOptions configures a deterministic virtual-clock L1 test/benchmark harness.
type HarnessOptions struct {
	Width         int
	Height        int
	Scale         float64
	RefreshHz     float64
	Backend       string // "software" (default), "noop", "metal", "vulkan"
	Runtime       *engine.Runtime
	Callbacks     engine.Callbacks
	Probe         *probe.Recorder
	Renderer      gpu.Renderer
	Factory       gpu.RendererFactory
	AsyncPipeline bool
}

// Harness binds a fake.Backend/Window/Surface to an L1 engine.Surface using
// a deterministic virtual clock and headless GPU or software renderer.
type Harness struct {
	backend *mock.Backend
	window  *mock.Window
	fake    *mock.Surface
	Runtime *engine.Runtime
	Surface *engine.Surface
	conn    *content.Conn

	ownsRT     bool
	backendStr string
	width      int
	height     int
	scale      float32
}

type harnessAppHandler struct{}

func (harnessAppHandler) Ready()                              {}
func (harnessAppHandler) Dispatch()                           {}
func (harnessAppHandler) Post(fn func()) bool                 { fn(); return true }
func (harnessAppHandler) QuitRequested() bool                 { return true }
func (harnessAppHandler) Terminating()                        {}
func (harnessAppHandler) Activated(bool)                      {}
func (harnessAppHandler) DidBecomeActive()                    {}
func (harnessAppHandler) DidResignActive()                    {}
func (harnessAppHandler) OpenURLs([]string)                   {}
func (harnessAppHandler) OpenFiles([]string)                  {}
func (harnessAppHandler) MenuItemClicked(int)                 {}
func (harnessAppHandler) ThemeChanged()                       {}
func (harnessAppHandler) DisplaysChanged()                    {}
func (harnessAppHandler) LocaleChanged()                      {}
func (harnessAppHandler) PowerEvent(string)                   {}
func (harnessAppHandler) NetworkChanged(driver.NetworkStatus) {}
func (harnessAppHandler) HotkeyPressed(int)                   {}
func (harnessAppHandler) HotkeyBound(int, string)             {}
func (harnessAppHandler) NotificationClicked(string)          {}
func (harnessAppHandler) MemoryWarning()                      {}

type harnessWindowHandler struct {
	surface *engine.Surface
	conn    *content.Conn
	onClose func()
}

func (h *harnessWindowHandler) ShouldClose() bool { return true }
func (h *harnessWindowHandler) Closed() {
	if h.onClose != nil {
		h.onClose()
	}
}
func (h *harnessWindowHandler) Focused()            {}
func (h *harnessWindowHandler) Blurred()            {}
func (h *harnessWindowHandler) MenuItemClicked(int) {}
func (h *harnessWindowHandler) Resized()            {}
func (h *harnessWindowHandler) Moved()              {}
func (h *harnessWindowHandler) Minimized()          {}
func (h *harnessWindowHandler) Restored()           {}
func (h *harnessWindowHandler) Maximized()          {}
func (h *harnessWindowHandler) Unmaximized()        {}
func (h *harnessWindowHandler) EnteredFullScreen()  {}
func (h *harnessWindowHandler) LeftFullScreen()     {}
func (h *harnessWindowHandler) TitleBarChanged()    {}
func (h *harnessWindowHandler) SurfaceEvent(ev driver.SurfaceEvent) driver.EventOutcome {
	if h.conn != nil && h.conn.Event != nil {
		return h.conn.Event(ev)
	}
	return driver.OutcomeIgnored
}

// AvailableBackends returns the offscreen/rendering backends available on this host
// in capability order, always including "software".
func AvailableBackends() []string {
	out := []string{"software"}
	for _, cand := range []string{"metal", "vulkan", "d3d11"} {
		if r, err := backend.OpenOffscreen(cand, 64, 64, 1); err == nil {
			r.Destroy()
			out = append(out, cand)
		}
	}
	return out
}

// NewHarness creates an isolated virtual-clock L1 harness backed by fake.Surface
// and the requested offscreen/software renderer ("software", "metal", "vulkan").
func NewHarness(opts HarnessOptions) (*Harness, error) {
	if opts.Width <= 0 {
		opts.Width = 128
	}
	if opts.Height <= 0 {
		opts.Height = 128
	}
	if opts.Scale <= 0 {
		opts.Scale = 1
	}
	if opts.RefreshHz <= 0 {
		opts.RefreshHz = 60
	}
	pref := opts.Backend
	if pref == "" {
		pref = "software"
	}

	rt := opts.Runtime
	ownsRT := false
	if rt == nil {
		rt = engine.NewRuntime(engine.RuntimeOptions{
			Backend: pref,
			Probe:   opts.Probe,
		})
		ownsRT = true
	}

	fb := mock.New()
	_ = fb.Init(harnessAppHandler{}, driver.AppOptions{})
	wh := &harnessWindowHandler{}
	pw, err := fb.NewWindow(&driver.WindowOptions{
		Width:   opts.Width,
		Height:  opts.Height,
		Surface: true,
	}, wh)
	if err != nil {
		if ownsRT {
			rt.Close()
		}
		return nil, err
	}
	fw := pw.(*mock.Window)
	fs := fw.FakeSurface()
	fs.Scale = opts.Scale
	fs.SetRefreshRate(opts.RefreshHz)

	physW := max(int(float64(opts.Width)*opts.Scale+0.5), 1)
	physH := max(int(float64(opts.Height)*opts.Scale+0.5), 1)
	scaleF := float32(opts.Scale)

	r := opts.Renderer
	if r == nil {
		switch pref {
		case "software":
			r = software.NewHostRenderer(fs)
		case "noop":
			r = noopRenderer{}
		default:
			r, err = backend.OpenOffscreen(pref, physW, physH, scaleF)
			if err != nil {
				if ownsRT {
					rt.Close()
				}
				return nil, fmt.Errorf("engine harness open %q: %w", pref, err)
			}
		}
	}
	factory := opts.Factory
	if factory == nil {
		factory = func(w, h int, sc float32) (gpu.Renderer, error) {
			switch pref {
			case "software":
				nr := software.NewHostRenderer(fs)
				_ = nr.Resize(w, h, sc)
				return nr, nil
			case "noop":
				return noopRenderer{}, nil
			default:
				return backend.OpenOffscreen(pref, w, h, sc)
			}
		}
	}

	surf := engine.NewSurface(engine.SurfaceOptions{
		Runtime:          rt,
		Callbacks:        opts.Callbacks,
		Renderer:         r,
		Factory:          factory,
		Now:              fs.Clock,
		NoResidencyTimer: true,
		AsyncPipeline:    opts.AsyncPipeline,
	})

	conn := &content.Conn{
		Surface: fs,
		Host:    fs,
		Env: content.Env{
			Scale:         opts.Scale,
			RefreshPeriod: time.Duration(float64(time.Second) / opts.RefreshHz),
			Active:        true,
			Focused:       true,
		},
		Post:       func(fn func()) { fn() },
		Invalidate: func() { surf.MarkDirty(content.DirtyTree) },
	}
	wh.surface = surf
	wh.conn = conn
	surf.AttachContent(conn)

	return &Harness{
		backend:    fb,
		window:     fw,
		fake:       fs,
		Runtime:    rt,
		Surface:    surf,
		conn:       conn,
		ownsRT:     ownsRT,
		backendStr: pref,
		width:      physW,
		height:     physH,
		scale:      scaleF,
	}, nil
}

// Advance moves the virtual clock by dt and evaluates scheduled timers and residency transitions.
func (h *Harness) Advance(dt time.Duration) time.Duration {
	now := h.fake.Advance(dt)
	h.Surface.EvalTimers()
	h.Surface.EvalResidency()
	return now
}

// StepFrame advances virtual time by dt, evaluates due timers, and dispatches any pending SurfaceFrame.
func (h *Harness) StepFrame(dt time.Duration) bool {
	if dt > 0 {
		h.fake.Advance(dt)
	}
	h.Surface.EvalTimers()
	fired := h.fake.StepFrame(0)
	h.Surface.EvalResidency()
	return fired
}

// SendEvent delivers ev through the fake surface into engine.Surface.
func (h *Harness) SendEvent(ev input.SurfaceEvent) input.EventOutcome {
	if ev.Timestamp == 0 {
		ev.Timestamp = h.fake.Clock()
	}
	return h.fake.Send(ev)
}

// PushEnv mutates conn.Env via fn and notifies Surface.EnvChanged(env, mask).
func (h *Harness) PushEnv(mask input.EnvMask, fn func(*input.Env)) {
	if fn != nil {
		fn(&h.conn.Env)
	}
	if h.conn.EnvChanged != nil {
		h.conn.EnvChanged(h.conn.Env, mask)
	}
}

// Resize updates the virtual window & surface size and triggers SurfaceResize.
func (h *Harness) Resize(width, height int, scale float64) {
	if scale > 0 {
		h.fake.Scale = scale
		h.scale = float32(scale)
		h.conn.Env.Scale = scale
	}
	h.window.Opts.Width = width
	h.window.Opts.Height = height
	h.window.SetBounds(driver.Rect{Width: width, Height: height})
	h.width = max(int(float64(width)*h.fake.Scale+0.5), 1)
	h.height = max(int(float64(height)*h.fake.Scale+0.5), 1)
	h.SendEvent(driver.SurfaceEvent{Kind: driver.SurfaceResize})
}

// LastUrgency returns the urgency passed to the most recent RequestFrame call.
func (h *Harness) LastUrgency() input.FrameUrgency {
	if h == nil || h.fake == nil {
		return input.FramePaced
	}
	return h.fake.LastUrgency()
}

// SetReady registers the Ready callback on the harness content connection.
func (h *Harness) SetReady(fn func()) {
	if h != nil && h.conn != nil {
		h.conn.Ready = fn
	}
}

// SetSyncCompositor registers the SyncCompositor callback on the harness content connection.
func (h *Harness) SetSyncCompositor(fn func([]scene.CompositorLayer) bool) {
	if h != nil && h.conn != nil {
		h.conn.SyncCompositor = fn
	}
}

// OverlayLayerInfo describes one mock OS-lowered compositor overlay installed on the harness.
type OverlayLayerInfo struct {
	ID        uint64
	AnimCount int
}

// EnableMockOverlays wires mock overlay lowering onto the harness content connection.
func (h *Harness) EnableMockOverlays(accept bool) {
	if h == nil || h.fake == nil {
		return
	}
	h.fake.SetOverlayAccept(accept)
	if h.conn != nil {
		h.conn.SyncOverlays = h.fake.SyncOverlays
	}
}

// FrameRate returns the latest preferred frame rate configured on the mock surface.
func (h *Harness) FrameRate() float64 {
	if h == nil || h.fake == nil {
		return 0
	}
	return h.fake.FrameRate()
}

// Frames returns the number of frames rendered on the mock surface.
func (h *Harness) Frames() int {
	if h == nil || h.fake == nil {
		return 0
	}
	return h.fake.Frames()
}

// OverlayLayers returns snapshots of the currently lowered mock overlay layers.
func (h *Harness) OverlayLayers() []OverlayLayerInfo {
	if h == nil || h.fake == nil {
		return nil
	}
	raw := h.fake.OverlayLayers()
	if len(raw) == 0 {
		return nil
	}
	out := make([]OverlayLayerInfo, len(raw))
	for i, l := range raw {
		out[i] = OverlayLayerInfo{ID: l.ID, AnimCount: len(l.Anims)}
	}
	return out
}

// MarkConnDirty marks dirty scope directly on the harness content connection.
func (h *Harness) MarkConnDirty(scope input.DirtyScope) bool {
	if h == nil || h.conn == nil {
		return false
	}
	return h.conn.MarkDirty(scope)
}

// NotifyConnChanged invokes conn.Changed() if wired.
func (h *Harness) NotifyConnChanged() {
	if h != nil && h.conn != nil && h.conn.Changed != nil {
		h.conn.Changed()
	}
}

// ConnDirty returns the pending DirtyScope flags on the harness content connection.
func (h *Harness) ConnDirty() input.DirtyScope {
	if h == nil || h.conn == nil {
		return input.DirtyNone
	}
	return h.conn.Dirty()
}

// HasConnFit reports whether conn.Fit is wired.
func (h *Harness) HasConnFit() bool {
	return h != nil && h.conn != nil && h.conn.Fit != nil
}

// CallConnFit invokes conn.Fit if wired.
func (h *Harness) CallConnFit() bool {
	if h == nil || h.conn == nil || h.conn.Fit == nil {
		return false
	}
	return h.conn.Fit()
}

// Readback returns the current frame pixels in premultiplied RGBA8.
func (h *Harness) Readback() (w, hPx int, rgba []byte) {
	if h != nil && h.backendStr == "noop" && h.Surface != nil {
		h.Surface.FlushPipeline()
		px, err := engine.RenderSceneOffscreen("software", h.Surface.Scene(), h.Runtime.Resources(), h.width, h.height, h.scale)
		if err != nil {
			return 0, 0, nil
		}
		return h.width, h.height, px
	}
	return h.Surface.Capture()
}

type noopRenderer struct{}

func (noopRenderer) Caps() gpu.Caps {
	return gpu.Caps{
		Backend:         gpu.BackendSoftware,
		UnifiedMemory:   true,
		PartialDamage:   true,
		SubpixelText:    true,
		BackdropBlur:    true,
		ExternalTexture: true,
		ExternalYCbCr:   true,
		SubtreeExport:   true,
		CustomShaders:   true,
		MaxTextureSize:  16384,
		MaxInFlight:     1,
	}
}

func (noopRenderer) BufferAge() int { return 0 }
func (noopRenderer) Render(*scene.FramePlan, gpu.Resources) (gpu.FrameStats, error) {
	return gpu.FrameStats{}, nil
}
func (noopRenderer) Present() error                  { return nil }
func (noopRenderer) Resize(int, int, float32) error  { return nil }
func (noopRenderer) SetResidency(gpu.ResidencyTier)  {}
func (noopRenderer) Destroy()                        {}

// Cursor returns the latest cursor shape pushed to the fake surface.
func (h *Harness) Cursor() input.Cursor {
	if h == nil || h.fake == nil {
		return input.CursorDefault
	}
	return h.fake.Cursor()
}

// TextInputState returns the latest IME TextInputState pushed to the fake surface.
func (h *Harness) TextInputState() input.TextInputState {
	if h == nil || h.fake == nil {
		return input.TextInputState{}
	}
	return h.fake.TextInputState()
}

// AccessTree returns the latest synchronized accessibility tree and update count.
func (h *Harness) AccessTree() (*input.AccessTree, int) {
	if h == nil || h.fake == nil {
		return nil, 0
	}
	if h.Surface != nil {
		h.Surface.FlushPipeline()
	}
	return h.fake.Accessibility()
}

// Announcements returns all non-empty accessibility announcements recorded by the harness.
func (h *Harness) Announcements() []string {
	if h == nil || h.fake == nil {
		return nil
	}
	if h.Surface != nil {
		h.Surface.FlushPipeline()
	}
	ann, _ := h.fake.Announcements()
	return ann
}

// Alerts returns all non-empty accessibility alerts recorded by the harness.
func (h *Harness) Alerts() []string {
	if h == nil || h.fake == nil {
		return nil
	}
	if h.Surface != nil {
		h.Surface.FlushPipeline()
	}
	_, alerts := h.fake.Announcements()
	return alerts
}

// ClearAnnouncements clears recorded announcements and alerts on the mock surface.
func (h *Harness) ClearAnnouncements() {
	if h == nil || h.fake == nil {
		return
	}
	h.fake.ClearAnnouncements()
}

// DataDrag returns the active OS DragRequest started by the surface, if any.
func (h *Harness) DataDrag() *input.DragRequest {
	if h == nil || h.fake == nil {
		return nil
	}
	return h.fake.DataDrag()
}

// FinishDataDrag completes the fake surface's active DragRequest with r.
func (h *Harness) FinishDataDrag(r transfer.Result) {
	if h == nil || h.fake == nil {
		return
	}
	h.fake.FinishDataDrag(r)
}

// ShortcutCapture returns whether shortcut capture mode is active on the surface.
func (h *Harness) ShortcutCapture() bool {
	if h == nil || h.Surface == nil {
		return false
	}
	return h.Surface.ShortcutCapture()
}

// DropFormats returns the drop transfer formats registered on the fake surface.
func (h *Harness) DropFormats() []transfer.Format {
	if h == nil || h.fake == nil {
		return nil
	}
	return h.fake.DropFormats()
}

// DefinitionFont mirrors Font metadata passed to Surface.ShowDefinition.
type DefinitionFont struct {
	Family string
	Size   float64
	Weight int
	Italic bool
}

// DefinitionRecord records a single Surface.ShowDefinition invocation.
type DefinitionRecord struct {
	Text string
	X, Y float64
	Font DefinitionFont
}

// Definitions returns recorded ShowDefinition calls from the fake surface.
func (h *Harness) Definitions() []DefinitionRecord {
	if h == nil || h.fake == nil {
		return nil
	}
	raw := h.fake.Definitions()
	out := make([]DefinitionRecord, len(raw))
	for i, r := range raw {
		out[i] = DefinitionRecord{
			Text: r.Text,
			X:    r.X,
			Y:    r.Y,
			Font: DefinitionFont{
				Family: r.Font.Family,
				Size:   r.Font.Size,
				Weight: r.Font.Weight,
				Italic: r.Font.Italic,
			},
		}
	}
	return out
}

// FramePending reports whether the harness surface has another frame queued.
func (h *Harness) FramePending() bool {
	return h != nil && h.Surface != nil && h.Surface.NeedsFrame()
}

// SetAccessibility enables or disables accessibility on the virtual harness surface.
func (h *Harness) SetAccessibility(on bool) {
	if h == nil || h.fake == nil {
		return
	}
	kind := input.AccessibilityOff
	if on {
		kind = input.AccessibilityOn
	}
	h.SendEvent(input.SurfaceEvent{Kind: kind})
}

// CompareAuditParity renders rebuildFull cleanly and returns any mismatch error.
func (h *Harness) CompareAuditParity(rebuildFull func(*scene.Scene), maxDelta int) error {
	w, hPx, got := h.Readback()
	if w <= 0 || hPx <= 0 || len(got) == 0 {
		return fmt.Errorf("audit: failed to read back incremental surface")
	}
	fullSc := scene.NewScene(nil)
	rebuildFull(fullSc)
	want, err := engine.RenderSceneOffscreen(h.backendStr, fullSc, h.Runtime.Resources(), w, hPx, h.scale)
	if err != nil {
		return err
	}
	return engine.ComparePixels("incremental-vs-full", got, want, w, hPx, maxDelta)
}

// AssertAuditParity compares the Harness's live incremental frame against a fresh
// clean full scene built via rebuildFull and rendered with the same backend.
func (h *Harness) AssertAuditParity(t interface {
	Helper()
	Fatal(...any)
}, rebuildFull func(*scene.Scene), maxDelta int) {
	t.Helper()
	if err := h.CompareAuditParity(rebuildFull, maxDelta); err != nil {
		t.Fatal(err)
	}
}

// SetWindowDragHooks installs callbacks for Surface.StartDrag and TitleBarDoubleClicked in tests.
func (h *Harness) SetWindowDragHooks(onStartDrag, onDoubleClick func()) {
	if h != nil && h.conn != nil {
		h.conn.StartDrag = onStartDrag
		h.conn.TitleBarDoubleClicked = onDoubleClick
	}
}

// Close detaches the Surface and releases Runtime resources if owned by h.
func (h *Harness) Close() {
	if h == nil {
		return
	}
	if h.Surface != nil {
		h.Surface.Detach()
		h.Surface = nil
	}
	if h.ownsRT && h.Runtime != nil {
		h.Runtime.Close()
		h.Runtime = nil
	}
}
