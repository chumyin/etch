package engine

import (
	"errors"
	"image"
	"math"
	"sync"
	"sync/atomic"
	"time"

	"github.com/ekesti/etch/gfx/geom"
	"github.com/ekesti/etch/gfx/gpu"
	"github.com/ekesti/etch/gfx/scene"
	"github.com/ekesti/etch/gfx/text"
	"github.com/ekesti/etch/internal/content"
	"github.com/ekesti/etch/internal/gpu/backend"
	"github.com/ekesti/etch/internal/gpu/software"
	"github.com/ekesti/etch/internal/platform"
	"github.com/ekesti/etch/rt/binding"
	"github.com/ekesti/etch/rt/hit"
	"github.com/ekesti/etch/rt/motion"
	"github.com/ekesti/etch/rt/pacing"
	"github.com/ekesti/etch/rt/probe"
	"github.com/ekesti/etch/transfer"
)

const residencyTimerSlack = 100 * time.Millisecond

// Callbacks connects upper layers (or direct L1 callers) to Surface events,
// animation ticks, scoped build/layout/commit hooks, and accessibility sync.
type Callbacks struct {
	OnEvent      func(s *Surface, ev geom.SurfaceEvent) geom.EventOutcome
	OnEnvChanged func(s *Surface, env geom.Env, mask geom.EnvMask)
	OnAnimate    func(s *Surface, now time.Duration) (motionActive bool)
	OnBuild      func(s *Surface, dirty geom.DirtyScope)
	OnLayout     func(s *Surface, dirty geom.DirtyScope)
	OnCommit     func(s *Surface, dirty geom.DirtyScope)
	OnAccess     func(s *Surface)
	OnFit        func(s *Surface) bool
	OnDetach     func(s *Surface)
}

// SurfaceOptions configures a retained L1 Surface.
type SurfaceOptions struct {
	Runtime          *Runtime
	Callbacks        Callbacks
	Scene            *scene.Scene
	Renderer         gpu.Renderer
	Factory          gpu.RendererFactory
	Now              func() time.Duration
	NoResidencyTimer bool
}

// SurfaceTarget binds Surface rendering, input, and frame pacing without requiring OS window chrome.
type SurfaceTarget struct {
	host              platform.RenderHost
	input             platform.SurfaceInput
	Post              func(func())
	OnReady           func()
	SyncCompositor    func([]geom.CompositorLayer) bool
	OnShortcutCapture func(bool)
	InitialEnv        geom.Env
	InitialWidth      float64 // DIPs; used when host == nil
	InitialHeight     float64 // DIPs; used when host == nil
	InitialScale      float32 // DPI scale; used when host == nil
}

// Surface implements content.Content (and standalone SurfaceTarget driving) for
// an OS window, flyout, offscreen target, or harness surface.
type Surface struct {
	rt                 *Runtime
	ownsRT             bool
	cb                 Callbacks
	conn               atomic.Pointer[content.Conn]
	target             atomic.Pointer[SurfaceTarget]
	sc                 *scene.Scene
	driver             *gpu.SurfaceDriver
	initR              gpu.Renderer
	factory            gpu.RendererFactory
	pacer              pacing.Pacer
	residency          pacing.Residency
	motion             *motion.Manager
	bindings           *binding.Table
	hitIndex           *hit.Index
	router             *hit.Router
	lastHit            hit.RouterResult
	overlay            probeOverlay
	nowFn              func() time.Duration
	noResTimer         bool
	pendingInputNS     time.Duration
	frameRebuiltScopes uint32
	frameSeq           uint64
	coldResumeNext     bool
	lastMemSample      probe.MemSample
	hasLastMemSample   bool
	lastRepackEpoch    uint64

	env            content.Env
	viewport       image.Rectangle
	scale          float32
	driverW        int
	driverH        int
	driverScale    float32
	visible         bool
	focused         bool
	accessOn        bool
	shortcutCapture bool
	hasPointerPos   bool
	lastPointerX    float32
	lastPointerY    float32
	builtOnce       bool
	presentedFirst  bool
	hadCompLayers   bool

	frameRequested     atomic.Bool
	framePosted        atomic.Bool
	drawableWaitPosted atomic.Bool
	inRenderFrame      atomic.Bool
	dirtyBits          atomic.Uint32
	wakeReason         atomic.Uint32
	resTier            atomic.Uint32
	detached           atomic.Bool
	nextHitOwner       atomic.Uint32

	postFrameFn     func()
	postDrawableFn  func()
	wakeDrawableFn  func()
	evalResidencyFn func()

	timerMu      sync.Mutex
	resTimer     *time.Timer
	resDeadline  time.Duration
	timerGen     uint64
	timerActive  bool
	timerStopped atomic.Bool

	captureBuf      []byte
	textPrimScratch []scene.Primitive
	textSelScratch  []scene.Primitive
	textRectScratch []text.Rect

	scopeMu       sync.Mutex
	pendingScopes binding.ScopeSet
}

var _ content.Content = (*Surface)(nil)

// NewSurface creates an unattached Surface bound to opts.Runtime (creating an
// owned Runtime if nil that closes on Detach).
func NewSurface(opts SurfaceOptions) *Surface {
	rt := opts.Runtime
	ownsRT := false
	if rt == nil {
		rt = NewRuntime(RuntimeOptions{})
		ownsRT = true
	}
	sc := opts.Scene
	if sc == nil {
		sc = scene.NewScene(rt.AtlasPool)
	}
	nowFn := opts.Now
	if nowFn == nil {
		nowFn = platform.MonotonicNow
	}
	s := &Surface{
		rt:             rt,
		ownsRT:         ownsRT,
		cb:             opts.Callbacks,
		sc:             sc,
		initR:          opts.Renderer,
		factory:        opts.Factory,
		residency:      pacing.NewResidency(rt.ResidencyCfg),
		motion:         motion.NewManager(),
		bindings:       binding.NewTable(),
		hitIndex:       hit.NewIndex(),
		router:         hit.NewRouter(),
		nowFn:          nowFn,
		noResTimer:     opts.NoResidencyTimer,
		visible:        true,
		scale:          1,
		coldResumeNext: true,
		timerGen:       1,
	}
	if rt != nil && rt.AtlasPool != nil {
		s.lastRepackEpoch = rt.AtlasPool.RepackEpoch()
	}
	s.postFrameFn = s.postRequestFrame
	s.postDrawableFn = s.callFrameNow
	s.wakeDrawableFn = s.wakeDrawableReady
	s.evalResidencyFn = func() { s.EvalResidency() }
	return s
}

// Runtime returns the shared Runtime associated with s.
func (s *Surface) Runtime() *Runtime { return s.rt }

// attachedConn returns the attached content.Conn, or nil before AttachContent.
func (s *Surface) attachedConn() *content.Conn {
	if s == nil {
		return nil
	}
	return s.conn.Load()
}

// Scene returns the Surface's retained scene.Scene.
func (s *Surface) Scene() *scene.Scene { return s.sc }

// Driver returns the active gpu.SurfaceDriver.
func (s *Surface) Driver() *gpu.SurfaceDriver { return s.driver }

// Pacer returns s's latency-first frame Pacer.
func (s *Surface) Pacer() *pacing.Pacer { return &s.pacer }

// Residency returns s's monotonic residency state machine.
func (s *Surface) Residency() *pacing.Residency { return &s.residency }

// Motion returns s's Tier-1/Tier-3 animation & scroll physics manager.
func (s *Surface) Motion() *motion.Manager { return s.motion }

// Bindings returns s's Oklab/palette/look/link GPU binding table.
func (s *Surface) Bindings() *binding.Table { return s.bindings }

// Hit returns s's retained spatial HitIndex.
func (s *Surface) Hit() *hit.Index { return s.hitIndex }

// AllocHitOwner allocates a unique non-zero hit-region owner ID scoped to s.
func (s *Surface) AllocHitOwner() uint32 { return s.allocHitOwner() }

func (s *Surface) allocHitOwner() uint32 {
	if s == nil {
		return 0
	}
	for {
		if id := s.nextHitOwner.Add(1); id != 0 {
			return id
		}
	}
}

// Router returns s's pointer/focus Router.
func (s *Surface) Router() *hit.Router { return s.router }

// LastHit returns the RouterResult from the most recent pointer/blur event.
func (s *Surface) LastHit() hit.RouterResult { return s.lastHit }

// SetCursor updates the host pointer cursor shape.
func (s *Surface) SetCursor(c geom.Cursor) {
	if s == nil || s.detached.Load() {
		return
	}
	if inp := s.input(); inp != nil {
		inp.SetCursor(c)
	}
}

// SetTextInput pushes active IME state and caret geometry to the host.
func (s *Surface) SetTextInput(st geom.TextInputState) {
	if s == nil || s.detached.Load() {
		return
	}
	if inp := s.input(); inp != nil {
		inp.SetTextInput(st)
	}
}

// StartDataDrag begins an OS data drag operation on the main thread.
func (s *Surface) StartDataDrag(req geom.DragRequest) {
	if s == nil || s.detached.Load() {
		return
	}
	if inp := s.input(); inp != nil {
		inp.StartDataDrag(req)
	}
}

// CancelDataDrag cancels any OS data drag owned by this surface.
func (s *Surface) CancelDataDrag() {
	if s == nil || s.detached.Load() {
		return
	}
	if inp := s.input(); inp != nil {
		inp.CancelDataDrag()
	}
}

// SetDropFormats registers the transfer formats accepted by this surface.
func (s *Surface) SetDropFormats(formats []transfer.Format) {
	if s == nil || s.detached.Load() {
		return
	}
	if inp := s.input(); inp != nil {
		inp.SetDropFormats(formats)
	}
}

// SetShortcutCapture toggles keyboard shortcut capture mode on the host target.
func (s *Surface) SetShortcutCapture(active bool) {
	if s == nil || s.detached.Load() || s.shortcutCapture == active {
		return
	}
	s.shortcutCapture = active
	if t := s.target.Load(); t != nil && t.OnShortcutCapture != nil {
		t.OnShortcutCapture(active)
	}
}

// ShortcutCapture reports whether shortcut capture mode is active on s.
func (s *Surface) ShortcutCapture() bool {
	if s == nil {
		return false
	}
	return s.shortcutCapture
}

// FitWidths returns the platform-constrained (minW, maxW) DIPs if hosted in a FitContent flyout.
func (s *Surface) FitWidths() (minW, maxW float64) {
	if s == nil {
		return 0, 0
	}
	if c := s.conn.Load(); c != nil && c.FitWidth != nil {
		return c.FitWidth()
	}
	return 0, 0
}

// ReportContentSize informs a FitContent host of the surface's measured DIP content size.
func (s *Surface) ReportContentSize(w, h float64) {
	if s == nil || s.detached.Load() {
		return
	}
	if c := s.conn.Load(); c != nil && c.ContentSize != nil {
		c.ContentSize(w, h)
	}
}

// AccessibilityOn reports whether assistive technology is currently active for s.
func (s *Surface) AccessibilityOn() bool {
	return s != nil && s.accessOn
}

// LastPointerPos returns the most recent surface-local pointer DIP coordinates and
// whether the pointer is currently tracked inside the surface.
func (s *Surface) LastPointerPos() (x, y float32, ok bool) {
	if s == nil || !s.hasPointerPos {
		return 0, 0, false
	}
	return s.lastPointerX, s.lastPointerY, true
}

// DIPViewport returns the logical DIP bounds [0, 0, w, h] corresponding to s's viewport.
func (s *Surface) DIPViewport() geom.RectF {
	if s == nil {
		return geom.RectF{}
	}
	sc := float64(s.scale)
	if sc <= 0 {
		sc = 1
	}
	return geom.RectF{
		W: float64(s.viewport.Dx()) / sc,
		H: float64(s.viewport.Dy()) / sc,
	}
}

// ResidencyTier returns s's latest observed ResidencyTier safely from any goroutine.
func (s *Surface) ResidencyTier() geom.ResidencyTier {
	if s == nil {
		return geom.ResidencyLowMemory
	}
	return geom.ResidencyTier(s.resTier.Load())
}

// Viewport returns the current physical pixel viewport.
func (s *Surface) Viewport() image.Rectangle { return s.viewport }

// Scale returns the current DPI scale factor.
func (s *Surface) Scale() float32 { return s.scale }

// Env returns the current Surface environment snapshot.
func (s *Surface) Env() geom.Env {
	if s == nil {
		return geom.Env{}
	}
	return s.env
}

// input returns the attached platform.SurfaceInput (from SurfaceTarget or Conn), if any.
func (s *Surface) input() platform.SurfaceInput {
	if s == nil {
		return nil
	}
	if t := s.target.Load(); t != nil && t.input != nil {
		return t.input
	}
	if c := s.conn.Load(); c != nil {
		return c.Surface
	}
	return nil
}

func (s *Surface) host() platform.RenderHost {
	if s == nil {
		return nil
	}
	if t := s.target.Load(); t != nil && t.host != nil {
		return t.host
	}
	if c := s.conn.Load(); c != nil {
		return c.Host
	}
	return nil
}

// Post schedules fn onto the UI/host main thread associated with s.
func (s *Surface) Post(fn func()) bool {
	if s == nil || fn == nil || s.detached.Load() {
		return false
	}
	if post := s.postFn(); post != nil {
		post(fn)
		return true
	}
	return false
}

func (s *Surface) postFn() func(func()) {
	if s == nil {
		return nil
	}
	if t := s.target.Load(); t != nil && t.Post != nil {
		return t.Post
	}
	if c := s.conn.Load(); c != nil {
		return c.Post
	}
	return nil
}

// AttachContent implements content.Content and adapts conn onto AttachTarget.
func (s *Surface) AttachContent(conn *content.Conn) {
	if s == nil || s.detached.Load() {
		return
	}
	var target SurfaceTarget
	if conn != nil {
		target = SurfaceTarget{
			host:           conn.Host,
			input:          conn.Surface,
			Post:           conn.Post,
			OnReady:        conn.Ready,
			SyncCompositor: conn.SyncCompositor,
			InitialEnv:     conn.Env,
		}
		if pre := content.DirtyScope(s.dirtyBits.Swap(0)); pre != content.DirtyNone {
			conn.MarkDirty(pre)
		}
		conn.Changed = func() {
			if conn.Dirty() == content.DirtyNone {
				s.markDirtyOnMain(content.DirtyTree, probe.WakeDirty)
			} else {
				s.requestFrameOnMain(probe.WakeDirty)
			}
		}
		conn.Event = s.handleEvent
		conn.EnvChanged = s.handleEnvChanged
		conn.Capture = s.Capture
		if s.cb.OnFit != nil {
			conn.Fit = func() bool { return s.cb.OnFit(s) }
		}
		conn.Detach = s.Detach
	}
	s.conn.Store(conn)
	s.AttachTarget(target)
}

// AttachTarget attaches a standalone SurfaceTarget (with optional RenderHost and no window chrome).
func (s *Surface) AttachTarget(target SurfaceTarget) {
	if s == nil || s.detached.Load() {
		return
	}
	if !s.rt.RegisterSurface(s) {
		s.Detach()
		return
	}
	tCopy := target
	s.target.Store(&tCopy)
	s.env = tCopy.InitialEnv
	s.accessOn = tCopy.InitialEnv.AccessibilityOn
	s.syncTextEnv(tCopy.InitialEnv, content.EnvAll)
	if s.motion != nil {
		s.motion.SetReducedMotion(tCopy.InitialEnv.Preferences.ReduceMotion)
	}

	refreshPeriod := time.Second / 60
	if tCopy.InitialEnv.RefreshPeriod > 0 {
		refreshPeriod = tCopy.InitialEnv.RefreshPeriod
	}
	s.pacer = pacing.NewPacer(pacing.Config{
		RefreshPeriod: refreshPeriod,
		Uncapped:      pacing.Uncapped,
	})
	if tCopy.host != nil {
		s.syncGeometryFromHost(tCopy.host)
	} else {
		dw := tCopy.InitialWidth
		if dw <= 0 {
			dw = 1
		}
		dh := tCopy.InitialHeight
		if dh <= 0 {
			dh = 1
		}
		ds := float64(tCopy.InitialScale)
		if ds <= 0 {
			ds = tCopy.InitialEnv.Scale
		}
		if ds <= 0 {
			ds = 1
		}
		s.viewport = image.Rect(0, 0, max(int(math.Round(dw*ds)), 1), max(int(math.Round(dh*ds)), 1))
		s.scale = float32(ds)
	}

	r := s.initR
	s.initR = nil
	host := tCopy.host
	initW, initH, initS := max(s.viewport.Dx(), 1), max(s.viewport.Dy(), 1), maxFloat32(s.scale, 1)
	if r == nil {
		var err error
		if host != nil {
			r, err = backend.OpenWithPreference(host, s.rt.Backend)
		} else {
			r, err = backend.OpenOffscreen(s.rt.Backend, initW, initH, initS)
		}
		if err != nil {
			if host != nil {
				r = software.NewHostRenderer(host)
			} else {
				r = software.NewRenderer(initW, initH, initS)
			}
		}
	}
	factory := s.factory
	if factory == nil {
		pref := s.rt.Backend
		factory = func(width, height int, scale float32) (gpu.Renderer, error) {
			var next gpu.Renderer
			var err error
			if host != nil {
				next, err = backend.OpenWithPreference(host, pref)
			} else {
				next, err = backend.OpenOffscreen(pref, width, height, scale)
			}
			if err != nil {
				return nil, err
			}
			_ = next.Resize(width, height, scale)
			return next, nil
		}
	}
	if s.driver != nil {
		s.driver.Destroy()
		s.driver = nil
	}
	s.driverW, s.driverH, s.driverScale = 0, 0, 0
	s.driver = gpu.NewSurfaceDriver(s.sc, s.rt.Resources(), r, factory)
	s.resizeDriverIfNeeded(initW, initH, initS)

	s.visible = !tCopy.InitialEnv.Occluded
	s.focused = tCopy.InitialEnv.Focused
	if tCopy.InitialEnv.Scale > 0 && s.scale <= 0 {
		s.scale = float32(tCopy.InitialEnv.Scale)
	}
	now := s.nowFn()
	tier, nextCheck, _ := s.residency.SetHidden(tCopy.InitialEnv.Occluded, now)
	if t2, nc2, ch2 := s.residency.SetFocused(tCopy.InitialEnv.Focused, now); ch2 || t2 != tier {
		tier = t2
		nextCheck = nc2
	}
	s.resTier.Store(uint32(tier))
	if host != nil {
		host.SetResidency(tier)
	}
	s.driver.SetResidency(tier)
	s.rt.SyncResidency()
	s.scheduleResidencyTimer(nextCheck)
}

// DispatchEvent feeds one SurfaceEvent directly into a Surface without a content.Conn.
func (s *Surface) DispatchEvent(ev geom.SurfaceEvent) geom.EventOutcome {
	if s == nil {
		return platform.OutcomeIgnored
	}
	return s.handleEvent(ev)
}

// StepFrame executes one frame render directly against the Surface's driver.
func (s *Surface) StepFrame(ev geom.SurfaceEvent) {
	if s == nil {
		return
	}
	ev.Kind = geom.SurfaceFrame
	s.renderFrame(ev)
}

// Resize updates a standalone Surface's logical size and DPI scale cleanly.
func (s *Surface) Resize(widthDIP, heightDIP float64, scale float32) {
	if s == nil || s.detached.Load() {
		return
	}
	if widthDIP <= 0 {
		widthDIP = 1
	}
	if heightDIP <= 0 {
		heightDIP = 1
	}
	ds := float64(scale)
	if ds <= 0 {
		ds = float64(s.scale)
	}
	if ds <= 0 {
		ds = 1
	}
	vp := image.Rect(0, 0, max(int(math.Round(widthDIP*ds)), 1), max(int(math.Round(heightDIP*ds)), 1))
	sc := float32(ds)
	if vp == s.viewport && sc == s.scale {
		return
	}
	s.viewport = vp
	s.scale = sc
	s.resizeDriverIfNeeded(max(vp.Dx(), 1), max(vp.Dy(), 1), maxFloat32(sc, 1))
	s.coldResumeNext = true
	s.markDirtyOnMain(content.DirtyLayout, probe.WakeResize)
}

// SetEnv applies an updated geom.Env snapshot directly to a standalone Surface.
func (s *Surface) SetEnv(env geom.Env, mask geom.EnvMask) {
	if s == nil {
		return
	}
	s.handleEnvChanged(env, mask)
}

// SetResidency applies an explicit geom.ResidencyTier to a Surface and its driver/runtime.
func (s *Surface) SetResidency(tier geom.ResidencyTier) {
	if s == nil || s.detached.Load() {
		return
	}
	s.applyResidency(tier, true)
}

func (s *Surface) resizeDriverIfNeeded(w, h int, scale float32) bool {
	if s.driver == nil || (s.driverW == w && s.driverH == h && s.driverScale == scale) {
		return false
	}
	if err := s.driver.Resize(w, h, scale); err != nil {
		return false
	}
	s.driverW, s.driverH, s.driverScale = w, h, scale
	return true
}

func maxFloat32(a, b float32) float32 {
	if a > b {
		return a
	}
	return b
}

func (s *Surface) syncGeometryFromHost(host platform.RenderHost) {
	if host == nil {
		if s.viewport.Empty() {
			s.viewport = image.Rect(0, 0, 1, 1)
		}
		if s.scale <= 0 {
			s.scale = 1
		}
		return
	}
	dw, dh, ds := host.Size()
	if ds <= 0 {
		ds = s.env.Scale
	}
	if ds <= 0 {
		ds = 1
	}
	w := max(int(math.Round(dw*ds)), 1)
	h := max(int(math.Round(dh*ds)), 1)
	s.viewport = image.Rect(0, 0, w, h)
	s.scale = float32(ds)
}

// MarkDirty marks scoped dirty bits on s thread-safely and schedules one frame if needed.
func (s *Surface) MarkDirty(scope geom.DirtyScope) {
	s.markDirtyWithWake(scope, probe.WakeDirty, false)
}

func (s *Surface) markDirtyOnMain(scope content.DirtyScope, reason probe.WakeReason) {
	s.markDirtyWithWake(scope, reason, true)
}

func (s *Surface) hasDirty() bool {
	if c := s.conn.Load(); c != nil {
		return c.Dirty() != content.DirtyNone || s.dirtyBits.Load() != 0
	}
	return s.dirtyBits.Load() != 0
}

func (s *Surface) markDirtyWithWake(scope content.DirtyScope, reason probe.WakeReason, onMain bool) {
	if s == nil || scope == content.DirtyNone || s.detached.Load() {
		return
	}
	for {
		old := s.dirtyBits.Load()
		next := old | uint32(scope)
		if next == old || s.dirtyBits.CompareAndSwap(old, next) {
			break
		}
	}
	s.wakeReason.CompareAndSwap(uint32(probe.WakeNone), uint32(reason))
	if s.inRenderFrame.Load() {
		return
	}
	if onMain {
		s.requestFrameOnMain(reason)
		return
	}
	var postFn func(func())
	if t := s.target.Load(); t != nil && t.Post != nil {
		postFn = t.Post
	} else if c := s.conn.Load(); c != nil && c.Post != nil {
		postFn = c.Post
	}
	if postFn != nil {
		if !s.framePosted.Swap(true) {
			postFn(s.postFrameFn)
		}
		return
	}
	s.requestFrameOnMain(reason)
}

func (s *Surface) postRequestFrame() {
	s.framePosted.Store(false)
	if s.detached.Load() {
		return
	}
	if s.hasDirty() || s.wakeReason.Load() != uint32(probe.WakeNone) {
		reason := probe.WakeReason(s.wakeReason.Load())
		if reason == probe.WakeNone {
			reason = probe.WakeDirty
		}
		s.requestFrameOnMain(reason)
	}
}

func (s *Surface) wakeDrawableReady() {
	if s.detached.Load() {
		return
	}
	if !s.drawableWaitPosted.CompareAndSwap(false, true) {
		return
	}
	var postFn func(func())
	if t := s.target.Load(); t != nil && t.Post != nil {
		postFn = t.Post
	} else if c := s.conn.Load(); c != nil && c.Post != nil {
		postFn = c.Post
	}
	if postFn != nil {
		postFn(s.postDrawableFn)
		return
	}
	s.callFrameNow()
}

func (s *Surface) callFrameNow() {
	s.drawableWaitPosted.Store(false)
	if s.detached.Load() {
		return
	}
	if h := s.host(); h != nil {
		h.FrameNow()
	}
}

// RequestFrame asks the attached RenderHost for the next frame on the main thread,
// coalescing duplicate requests until the next SurfaceFrame executes.
func (s *Surface) RequestFrame(reason probe.WakeReason) {
	if s == nil {
		return
	}
	s.requestFrameOnMain(reason)
}

func (s *Surface) requestFrameOnMain(reason probe.WakeReason) {
	if s.detached.Load() || s.inRenderFrame.Load() || s.frameRequested.Swap(true) {
		return
	}
	s.wakeReason.CompareAndSwap(uint32(probe.WakeNone), uint32(reason))
	var host platform.RenderHost
	if t := s.target.Load(); t != nil {
		host = t.host
	} else if c := s.conn.Load(); c != nil {
		host = c.Host
	}
	if host == nil {
		s.frameRequested.Store(false)
		return
	}
	now := s.nowFn()
	if pm := s.probeMask(); pm != probe.MaskOff {
		s.rt.Probe.NoteWakeupReason(reason)
	}
	urgency := s.pacer.Request(now)
	host.RequestFrame(urgency)
}

func (s *Surface) probeMask() probe.Mask {
	if s == nil || s.rt == nil || s.rt.Probe == nil {
		return probe.MaskOff
	}
	return s.rt.Probe.Mask()
}

func isPointerOrBlurEvent(k platform.SurfaceEventKind) bool {
	switch k {
	case platform.PointerMove, platform.PointerDown, platform.PointerUp,
		platform.PointerScroll, platform.PointerLeave, platform.PointerCancel, platform.SurfaceBlur:
		return true
	default:
		return false
	}
}

func memSampleMetricsChanged(a, b probe.MemSample) bool {
	return a.AtlasMaskBytes != b.AtlasMaskBytes ||
		a.AtlasShapeBytes != b.AtlasShapeBytes ||
		a.AtlasColorBytes != b.AtlasColorBytes ||
		a.ImageCacheBytes != b.ImageCacheBytes ||
		a.PurgeableBytes != b.PurgeableBytes ||
		a.ResidencyTier != b.ResidencyTier ||
		a.LiveChunks != b.LiveChunks ||
		a.LivePrims != b.LivePrims ||
		a.LiveLayers != b.LiveLayers ||
		a.LiveParams != b.LiveParams ||
		a.LiveBindings != b.LiveBindings ||
		a.ActiveMotions != b.ActiveMotions ||
		a.HitRegions != b.HitRegions
}

// SnapshotMemory captures an immediate point-in-time residency, cardinality, and
// optional Go runtime heap/GC snapshot without perturbing frame latency timing.
func (s *Surface) SnapshotMemory(includeGoMemStats bool) probe.MemSample {
	var now time.Duration
	if s != nil && s.nowFn != nil {
		now = s.nowFn()
	}
	var seq uint64
	if s != nil {
		seq = s.frameSeq
	}
	sample := s.buildMemSample(now, seq, 0)
	if includeGoMemStats {
		probe.FillGoMemStats(&sample)
	}
	return sample
}

func (s *Surface) buildMemSample(sampleNow time.Duration, frame, purgeableBytes uint64) probe.MemSample {
	if s == nil {
		return probe.MemSample{Timestamp: sampleNow, Frame: frame, PurgeableBytes: purgeableBytes}
	}
	m := probe.MemSample{
		Frame:          frame,
		Timestamp:      sampleNow,
		PurgeableBytes: purgeableBytes,
		ResidencyTier:  uint8(s.resTier.Load()),
	}
	if s.rt != nil {
		if s.rt.AtlasPool != nil {
			m.AtlasMaskBytes = s.rt.AtlasPool.Mask.BackingBytes()
			m.AtlasShapeBytes = s.rt.AtlasPool.Shape.BackingBytes()
			m.AtlasColorBytes = s.rt.AtlasPool.Color.BackingBytes()
		}
		if s.rt.Images != nil {
			m.ImageCacheBytes = s.rt.Images.UsedBytes()
		}
	}
	if s.sc != nil {
		if sl := s.sc.Slab(); sl != nil {
			m.LiveChunks = uint32(sl.LiveChunks())
			m.LivePrims = uint32(sl.LivePrims())
		}
		if lt := s.sc.Layers(); lt != nil {
			m.LiveLayers = uint32(lt.LiveCount())
		}
		if pt := s.sc.Params(); pt != nil {
			m.LiveParams = uint32(pt.LiveCount())
		}
		if s.overlay.active() {
			if m.LiveChunks > 0 {
				m.LiveChunks--
			}
			ovPrims := s.overlay.primCount()
			if m.LivePrims >= ovPrims {
				m.LivePrims -= ovPrims
			} else {
				m.LivePrims = 0
			}
		}
		if s.overlay.layer != 0 && m.LiveLayers > 0 {
			m.LiveLayers--
		}
	}
	if s.bindings != nil {
		m.LiveBindings = uint32(s.bindings.LiveBindings())
	}
	if s.motion != nil {
		m.ActiveMotions = uint32(s.motion.ActiveCount())
	}
	if s.hitIndex != nil {
		m.HitRegions = uint32(s.hitIndex.Len())
	}
	return m
}

func (s *Surface) applyVisibility(visible bool, now time.Duration) {
	prevTier := s.residency.Tier()
	wasVisible := s.visible
	if wasVisible == visible && !(visible && prevTier == platform.ResidencyLowMemory) {
		return
	}
	s.visible = visible
	s.env.Occluded = !visible
	tier, nextCheck, changed := s.residency.SetHidden(!visible, now)
	if changed {
		s.applyResidency(tier, true)
	}
	s.scheduleResidencyTimer(nextCheck)
	if visible {
		if prevTier == platform.ResidencyHidden || prevTier == platform.ResidencyLowMemory {
			s.sc.ResetSwapchainHistory()
			s.coldResumeNext = true
			s.markDirtyOnMain(content.DirtyPaint, probe.WakeExplicit)
		} else {
			s.requestFrameOnMain(probe.WakeExplicit)
		}
	}
}

func (s *Surface) applyFocus(focused bool, now time.Duration) {
	if s.focused == focused {
		return
	}
	s.focused = focused
	s.env.Focused = focused
	tier, nextCheck, changed := s.residency.SetFocused(focused, now)
	if changed {
		s.applyResidency(tier, true)
	}
	s.scheduleResidencyTimer(nextCheck)
}

func (s *Surface) applyAccessibility(on bool, wake probe.WakeReason, notify bool) {
	if s.accessOn == on {
		return
	}
	s.accessOn = on
	s.env.AccessibilityOn = on
	if on {
		s.markDirtyOnMain(content.DirtyAccess, wake)
	}
	if notify && s.cb.OnEnvChanged != nil && !s.detached.Load() {
		s.cb.OnEnvChanged(s, s.env, content.EnvAccessibility)
	}
}

func (s *Surface) handleEnvChanged(env content.Env, mask content.EnvMask) {
	if s.detached.Load() {
		return
	}
	s.env = env
	now := s.nowFn()
	if mask&content.EnvRefreshPeriod != 0 && env.RefreshPeriod > 0 {
		s.pacer.SetRefreshPeriod(env.RefreshPeriod)
	}
	if mask&content.EnvScale != 0 && env.Scale > 0 {
		var host platform.RenderHost
		if t := s.target.Load(); t != nil {
			host = t.host
		} else if c := s.conn.Load(); c != nil {
			host = c.Host
		}
		prevVP, prevScale := s.viewport, s.scale
		s.syncGeometryFromHost(host)
		if host == nil {
			s.scale = float32(env.Scale)
		}
		if s.resizeDriverIfNeeded(max(s.viewport.Dx(), 1), max(s.viewport.Dy(), 1), maxFloat32(s.scale, 1)) ||
			s.viewport != prevVP || s.scale != prevScale {
			s.coldResumeNext = true
			s.markDirtyOnMain(content.DirtyLayout, probe.WakeEnv)
		}
	}
	if mask&content.EnvOccluded != 0 {
		s.applyVisibility(!env.Occluded, now)
	}
	if mask&content.EnvFocused != 0 {
		s.applyFocus(env.Focused, now)
	}
	if mask&content.EnvAccessibility != 0 {
		s.applyAccessibility(env.AccessibilityOn, probe.WakeEnv, false)
	}
	s.syncTextEnv(env, mask)
	if mask&content.EnvPreferences != 0 && s.motion != nil {
		s.motion.SetReducedMotion(env.Preferences.ReduceMotion)
	}
	if s.cb.OnEnvChanged != nil {
		s.cb.OnEnvChanged(s, env, mask)
		if s.detached.Load() {
			return
		}
	}
	var dirty content.DirtyScope
	if mask&(content.EnvDark|content.EnvWideGamut|content.EnvVibrancy|content.EnvActive|content.EnvContentCorners|content.EnvPreferences) != 0 {
		dirty |= content.DirtyParam
	}
	if mask&(content.EnvUIFont|content.EnvFontRendering|content.EnvLocale|content.EnvRegion|content.EnvRightToLeft|content.EnvPreferences|content.EnvTitleBar|content.EnvWindowButtons|content.EnvContentCorners) != 0 {
		dirty |= content.DirtyLayout
	}
	if dirty != 0 {
		s.markDirtyOnMain(dirty, probe.WakeEnv)
	}
}

func (s *Surface) syncTextEnv(env content.Env, mask content.EnvMask) {
	if s.rt == nil || s.rt.Text == nil {
		return
	}
	if mask&content.EnvUIFont != 0 {
		s.rt.Text.SetUIFamily(env.UIFont)
	}
	if mask&content.EnvLocale != 0 {
		s.rt.Text.SetLanguage(env.Locale)
	}
	if mask&content.EnvFontRendering != 0 {
		fr := env.FontRendering
		s.rt.Text.SetFontRendering(fr.Antialias, fr.Hinting, fr.Subpixels)
		s.rt.Text.TextParams()
	}
}

func (s *Surface) handleEvent(ev platform.SurfaceEvent) platform.EventOutcome {
	if s.detached.Load() {
		return platform.OutcomeIgnored
	}
	if ev.Kind == platform.SurfaceFrame {
		return s.renderFrame(ev)
	}
	now := pacing.EventTime(ev, s.nowFn)
	pm := s.probeMask()
	if pm&(probe.MaskPhases|probe.MaskInput) != 0 {
		t0 := platform.MonotonicNow()
		out := s.handleNonFrameEvent(ev, now)
		dur := max(platform.MonotonicNow()-t0, 0)
		if pm&probe.MaskPhases != 0 {
			s.pendingInputNS += dur
		}
		if pm&probe.MaskInput != 0 {
			ir := probe.InputRecord{
				Timestamp: now,
				Duration:  dur,
				Kind:      uint8(ev.Kind),
				Outcome:   uint8(out),
				X:         float32(ev.X),
				Y:         float32(ev.Y),
			}
			if isPointerOrBlurEvent(ev.Kind) {
				if s.lastHit.HasHit {
					ir.Flags |= probe.InputFlagHasHit
					ir.HitNodeID = s.lastHit.Hit.NodeID
					ir.LayerID = uint32(s.lastHit.Hit.Layer)
					ir.ZOrder = s.lastHit.Hit.ZOrder
				}
				if s.lastHit.NeedsL2 {
					ir.Flags |= probe.InputFlagNeedsL2
				}
				if s.lastHit.HoverChanged {
					ir.Flags |= probe.InputFlagHoverChanged
				}
				if s.lastHit.PressChanged {
					ir.Flags |= probe.InputFlagPressChanged
				}
				if s.lastHit.FocusChanged {
					ir.Flags |= probe.InputFlagFocusChanged
				}
			}
			if s.router != nil {
				ir.Captured = s.router.Captured()
				ir.Focused = s.router.Focused()
			}
			s.rt.Probe.RecordInput(ir)
		}
		return out
	}
	return s.handleNonFrameEvent(ev, now)
}

func (s *Surface) handleNonFrameEvent(ev platform.SurfaceEvent, now time.Duration) platform.EventOutcome {
	host := s.host()
	switch ev.Kind {
	case platform.SurfaceResize:
		s.syncGeometryFromHost(host)
		s.resizeDriverIfNeeded(max(s.viewport.Dx(), 1), max(s.viewport.Dy(), 1), maxFloat32(s.scale, 1))
		s.coldResumeNext = true
		s.markDirtyOnMain(content.DirtyLayout, probe.WakeResize)
	case platform.SurfaceRenew:
		if s.driver != nil {
			_ = s.driver.Renew()
			s.driverW, s.driverH, s.driverScale = 0, 0, 0
			s.resizeDriverIfNeeded(max(s.viewport.Dx(), 1), max(s.viewport.Dy(), 1), maxFloat32(s.scale, 1))
		}
		s.coldResumeNext = true
		s.markDirtyOnMain(content.DirtyLayout, probe.WakeResize)
	case platform.SurfaceShown:
		s.applyVisibility(true, now)
	case platform.SurfaceHidden:
		s.applyVisibility(false, now)
	case platform.SurfaceFocus, platform.SurfaceBlur:
		s.applyFocus(ev.Kind == platform.SurfaceFocus, now)
	case platform.AccessibilityOn:
		s.applyAccessibility(true, probe.WakeExplicit, true)
	case platform.AccessibilityOff:
		s.applyAccessibility(false, probe.WakeExplicit, true)
	case platform.SurfaceLowMemory:
		s.MemoryWarning()
	default:
		if tier, nextCheck, changed := s.residency.MarkActive(now); changed {
			s.applyResidency(tier, true)
			s.scheduleResidencyTimer(nextCheck)
		} else if nextCheck > 0 {
			s.scheduleResidencyTimer(nextCheck)
		}
	}

	switch ev.Kind {
	case platform.PointerMove, platform.PointerDown, platform.PointerUp:
		s.lastPointerX = float32(ev.X)
		s.lastPointerY = float32(ev.Y)
		s.hasPointerPos = true
	case platform.PointerLeave, platform.SurfaceBlur:
		s.hasPointerPos = false
	}

	out := platform.OutcomeIgnored
	if s.router != nil && s.hitIndex != nil {
		hadRegions := s.hitIndex.Len() > 0
		switch ev.Kind {
		case platform.PointerMove, platform.PointerDown, platform.PointerUp,
			platform.PointerScroll, platform.PointerLeave, platform.PointerCancel, platform.SurfaceBlur:
			planPtr := s.sc.LastPlan()
			res := s.router.HandleEvent(ev, s.hitIndex, planPtr, s.DIPViewport(), s.bindings, s.motion)
			s.lastHit = res
			if res.CursorChanged {
				if inp := s.input(); inp != nil {
					inp.SetCursor(res.Cursor)
				}
			}
			if res.HoverChanged || res.PressChanged || res.FocusChanged || res.ScrollHandled {
				dirtyMark := content.DirtyMotion
				if res.FocusChanged && s.AccessibilityOn() {
					dirtyMark |= content.DirtyAccess
				}
				s.markDirtyOnMain(dirtyMark, probe.WakeInput)
			}
			if ev.Kind == platform.PointerMove && hadRegions && !res.NeedsL2 {
				return platform.OutcomeHandled
			}
			if ev.Kind == platform.PointerDown && s.router.ModalDepth() > 0 && !res.HasHit && !res.NeedsL2 {
				return platform.OutcomeHandled
			}
			if ev.Kind == platform.PointerScroll && !res.NeedsL2 && (res.ScrollHandled || (s.router.ModalDepth() > 0 && !res.HasHit)) {
				return platform.OutcomeHandled
			}
		}
	}

	if s.cb.OnEvent != nil && !s.detached.Load() {
		out = s.cb.OnEvent(s, ev)
		if s.detached.Load() {
			return out
		}
		if out.Consumed() && !s.hasDirty() {
			s.requestFrameOnMain(probe.WakeInput)
		}
	}
	return out
}

func (s *Surface) restoreDirty(dirty content.DirtyScope) {
	if dirty == 0 || s.detached.Load() {
		return
	}
	for {
		old := s.dirtyBits.Load()
		next := old | uint32(dirty)
		if next == old || s.dirtyBits.CompareAndSwap(old, next) {
			break
		}
	}
}

func (s *Surface) drainDirty() content.DirtyScope {
	d := content.DirtyScope(s.dirtyBits.Swap(0))
	if c := s.conn.Load(); c != nil {
		d |= c.DrainDirty()
	}
	return d
}

func (s *Surface) drainDirtyMask(mask content.DirtyScope) content.DirtyScope {
	if mask == content.DirtyNone {
		return content.DirtyNone
	}
	var d content.DirtyScope
	for {
		old := s.dirtyBits.Load()
		hit := old & uint32(mask)
		if hit == 0 {
			break
		}
		if s.dirtyBits.CompareAndSwap(old, old&^uint32(mask)) {
			d |= content.DirtyScope(hit)
			break
		}
	}
	if c := s.conn.Load(); c != nil {
		d |= c.DrainDirtyMask(mask)
	}
	return d
}

// NoteScopeRebuilt records a retained scope rebuild on the current frame when Probe is enabled.
func (s *Surface) NoteScopeRebuilt(scopeID uint32, reason probe.AttributionReason) {
	pm := s.probeMask()
	if pm == probe.MaskOff {
		return
	}
	s.frameRebuiltScopes++
	if pm&probe.MaskAttribution != 0 {
		s.rt.Probe.RecordScope(s.frameSeq, scopeID, reason)
	}
}

// MarkScopeDirty marks scopeID dirty from any goroutine and schedules a DirtyTree frame.
func (s *Surface) MarkScopeDirty(scopeID uint32) {
	if s == nil || s.detached.Load() || scopeID == 0 {
		return
	}
	s.scopeMu.Lock()
	s.pendingScopes.Mark(scopeID)
	s.scopeMu.Unlock()
	s.MarkDirty(geom.DirtyTree)
}

// DrainDirtyScopes merges goroutine-pending dirty scopes and L1 Watch*-dirtied
// binding scopes into dst[:0] in ascending order with zero steady-state allocations.
func (s *Surface) DrainDirtyScopes(dst []uint32) []uint32 {
	if s == nil {
		return dst[:0]
	}
	var merged *binding.ScopeSet
	if s.bindings != nil {
		merged = &s.bindings.Scopes
	}
	s.scopeMu.Lock()
	if s.pendingScopes.HasDirty() {
		if merged != nil {
			out := s.pendingScopes.Drain(dst)
			s.scopeMu.Unlock()
			for _, id := range out {
				merged.Mark(id)
			}
			return merged.Drain(out[:0])
		}
		out := s.pendingScopes.Drain(dst)
		s.scopeMu.Unlock()
		return out
	}
	s.scopeMu.Unlock()
	if merged != nil {
		return merged.Drain(dst)
	}
	return dst[:0]
}

func (s *Surface) renderFrame(ev platform.SurfaceEvent) platform.EventOutcome {
	if s.detached.Load() || s.driver == nil {
		return platform.OutcomeHandled
	}
	s.inRenderFrame.Store(true)
	s.drawableWaitPosted.Store(false)
	s.frameRequested.Store(false)
	if ev.Paced && s.visible && (s.hasDirty() || (s.motion != nil && s.motion.ActiveCount() > 0) || s.cb.OnAnimate != nil) {
		if !s.driver.Ready(s.wakeDrawableFn) {
			s.inRenderFrame.Store(false)
			return platform.OutcomeDeferred
		}
	}
	wallNow := s.nowFn()
	animNow := s.pacer.FrameSampleTime(ev, wallNow)
	s.pacer.BeginFrame(wallNow, ev.RefreshPeriod)

	wake := probe.WakeReason(s.wakeReason.Swap(uint32(probe.WakeNone)))
	pm := s.probeMask()
	const frameMask = probe.MaskFrame | probe.MaskPhases | probe.MaskJank | probe.MaskAttribution | probe.MaskGPU | probe.MaskMemory
	wantFrame := pm&frameMask != 0
	wantPhases := pm&probe.MaskPhases != 0
	wantGPU := pm&probe.MaskGPU != 0
	wantMem := pm&probe.MaskMemory != 0

	var t0 time.Duration
	var rec probe.FrameRecord
	if wantFrame {
		s.frameSeq++
		t0 = platform.MonotonicNow()
		rec.Frame = s.frameSeq
		rec.Timestamp = animNow
		rec.Wake = wake
		if ev.RefreshPeriod > 0 {
			rec.FrameBudget = ev.RefreshPeriod
		} else {
			rec.FrameBudget = s.env.RefreshPeriod
		}
		if wantPhases {
			rec.Phases[probe.PhaseInput] = s.pendingInputNS
		}
		s.pendingInputNS = 0
		s.frameRebuiltScopes = 0
	} else if s.pendingInputNS != 0 {
		s.pendingInputNS = 0
	}

	dirty := s.drainDirty()

	var motActiveCnt int
	var motChanged bool
	var tAnimate time.Duration
	if wantPhases && (s.motion != nil || s.cb.OnAnimate != nil) {
		tAnimate = platform.MonotonicNow()
	}
	if s.motion != nil {
		motActiveCnt, motChanged = s.motion.Step(animNow, s.env.Preferences.ReduceMotion)
		if motChanged {
			dirty |= content.DirtyMotion
		}
		if s.detached.Load() {
			s.inRenderFrame.Store(false)
			return platform.OutcomeHandled
		}
	}
	var cbMotionActive bool
	if s.cb.OnAnimate != nil {
		cbMotionActive = s.cb.OnAnimate(s, animNow)
		if s.detached.Load() {
			s.inRenderFrame.Store(false)
			return platform.OutcomeHandled
		}
	}
	if wantPhases && (s.motion != nil || s.cb.OnAnimate != nil) {
		rec.Phases[probe.PhaseAnimate] = max(platform.MonotonicNow()-tAnimate, 0)
	}

	dirty |= s.drainDirty()
	if s.rt != nil && s.rt.AtlasPool != nil {
		if epoch := s.rt.AtlasPool.RepackEpoch(); epoch != s.lastRepackEpoch {
			s.lastRepackEpoch = epoch
			dirty |= content.DirtyPaint
		}
	}

	beganPool := false
	if (dirty != 0 || cbMotionActive || motChanged) && s.rt != nil && s.rt.AtlasPool != nil {
		s.rt.AtlasPool.BeginFrame()
		beganPool = true
	}
	if s.rt != nil && s.rt.Images != nil {
		s.rt.Images.AdvanceFrame()
	}

	var dirtyScopesBefore uint32
	if wantFrame && s.bindings != nil {
		dirtyScopesBefore = s.bindings.Scopes.Count()
	}

	if s.cb.OnLayout != nil {
		if dirty&content.DirtyTree != 0 && s.cb.OnBuild != nil {
			var tPhase time.Duration
			if wantPhases {
				tPhase = platform.MonotonicNow()
			}
			s.cb.OnBuild(s, dirty)
			if s.detached.Load() {
				if beganPool {
					s.rt.AtlasPool.EndFrame()
				}
				s.inRenderFrame.Store(false)
				return platform.OutcomeHandled
			}
			if wantPhases {
				rec.Phases[probe.PhaseBuild] = max(platform.MonotonicNow()-tPhase, 0)
			}
			dirty |= s.drainDirtyMask(content.DirtyLayout | content.DirtyPaint | content.DirtyParam | content.DirtyAccess | content.DirtyMotion)
		}
		if dirty&(content.DirtyTree|content.DirtyLayout) != 0 {
			var tPhase time.Duration
			if wantPhases {
				tPhase = platform.MonotonicNow()
			}
			s.cb.OnLayout(s, dirty)
			s.builtOnce = true
			if s.detached.Load() {
				if beganPool {
					s.rt.AtlasPool.EndFrame()
				}
				s.inRenderFrame.Store(false)
				return platform.OutcomeHandled
			}
			if wantPhases {
				rec.Phases[probe.PhaseLayout] = max(platform.MonotonicNow()-tPhase, 0)
			}
			dirty |= s.drainDirtyMask(content.DirtyPaint | content.DirtyParam | content.DirtyAccess | content.DirtyMotion)
		}
	} else if dirty&(content.DirtyTree|content.DirtyLayout) != 0 && s.cb.OnBuild != nil {
		var tPhase time.Duration
		if wantPhases {
			tPhase = platform.MonotonicNow()
		}
		s.cb.OnBuild(s, dirty)
		s.builtOnce = true
		if s.detached.Load() {
			if beganPool {
				s.rt.AtlasPool.EndFrame()
			}
			s.inRenderFrame.Store(false)
			return platform.OutcomeHandled
		}
		if wantPhases {
			dur := max(platform.MonotonicNow()-tPhase, 0)
			if dirty&content.DirtyTree != 0 {
				rec.Phases[probe.PhaseBuild] = dur
			} else {
				rec.Phases[probe.PhaseLayout] = dur
			}
		}
		dirty |= s.drainDirtyMask(content.DirtyPaint | content.DirtyParam | content.DirtyAccess | content.DirtyMotion)
	} else if s.cb.OnBuild == nil {
		s.builtOnce = true
	}

	if wantFrame {
		rec.RebuiltScopes = s.frameRebuiltScopes
		if rec.RebuiltScopes == 0 && s.bindings != nil {
			dirtyScopesAfter := s.bindings.Scopes.Count()
			if dirtyScopesBefore > dirtyScopesAfter {
				rec.RebuiltScopes = dirtyScopesBefore - dirtyScopesAfter
			}
		}
	}

	if (dirty != 0 || cbMotionActive || motChanged) && s.cb.OnCommit != nil {
		var tPhase time.Duration
		if wantPhases {
			tPhase = platform.MonotonicNow()
		}
		s.cb.OnCommit(s, dirty)
		if s.detached.Load() {
			if beganPool {
				s.rt.AtlasPool.EndFrame()
			}
			s.inRenderFrame.Store(false)
			return platform.OutcomeHandled
		}
		if wantPhases {
			rec.Phases[probe.PhaseCommit] = max(platform.MonotonicNow()-tPhase, 0)
		}
		dirty |= s.drainDirtyMask(content.DirtyPaint | content.DirtyParam | content.DirtyAccess)
	}

	if s.bindings != nil {
		var tFlush time.Duration
		if wantPhases {
			tFlush = platform.MonotonicNow()
		}
		pChg, bChg, lChg := s.bindings.Flush(s.sc, s.motion, animNow)
		if pChg || bChg {
			dirty |= content.DirtyParam
		}
		if lChg {
			dirty |= content.DirtyMotion
		}
		if wantPhases {
			rec.Phases[probe.PhaseAnimate] += max(platform.MonotonicNow()-tFlush, 0)
		}
	}

	motionActive := cbMotionActive || (s.motion != nil && (motActiveCnt > 0 || s.motion.ActiveCount() > 0 || s.motion.PendingSettleCount() > 0))
	s.pacer.SetMotionActive(motionActive)

	s.overlay.syncBeforeFrame(s, dirty, motionActive)

	if s.visible {
		clearedLow := false
		if s.residency.Tier() == platform.ResidencyLowMemory {
			_, _, clearedLow = s.residency.SetLowMemory(false, wallNow)
		}
		if tier, _, changed := s.residency.MarkActive(wallNow); changed || clearedLow {
			s.applyResidency(tier, true)
		}
	}

	isColdResume := s.coldResumeNext
	stats, err := s.driver.FrameWithTiming(s.viewport, s.scale, wantPhases)
	if err == nil {
		s.coldResumeNext = false
		s.overlay.recordDamage(s, dirty, motionActive)
	}
	if s.rt != nil && s.rt.AtlasPool != nil {
		if beganPool {
			s.rt.AtlasPool.EndFrame()
			if s.rt.Text != nil {
				s.rt.Text.EndFrame()
			}
			if s.rt.AtlasPool.Full() {
				s.rt.AtlasPool.MakeRoom()
				s.restoreDirty(content.DirtyPaint)
			}
		}
		if epoch := s.rt.AtlasPool.RepackEpoch(); epoch != s.lastRepackEpoch {
			s.lastRepackEpoch = epoch
			s.restoreDirty(content.DirtyPaint)
		}
	}

	if wantPhases {
		rec.Phases[probe.PhaseCompile] = time.Duration(max(stats.CompileNS, 0))
		rec.Phases[probe.PhaseGPUEncode] = time.Duration(max(stats.EncodeNS, 0))
		rec.Phases[probe.PhaseGPUPresent] = time.Duration(max(stats.PresentNS, 0))
	}

	if err == nil {
		var syncComp func([]platform.CompositorLayer) bool
		if t := s.target.Load(); t != nil && t.SyncCompositor != nil {
			syncComp = t.SyncCompositor
		} else if c := s.conn.Load(); c != nil {
			syncComp = c.SyncCompositor
		}
		if syncComp != nil {
			if plan := s.sc.LastPlan(); plan != nil {
				layers := plan.CompositorLayers
				if len(layers) > 0 || s.hadCompLayers {
					syncComp(layers)
					if s.detached.Load() {
						s.inRenderFrame.Store(false)
						return platform.OutcomeHandled
					}
					s.hadCompLayers = len(layers) > 0
				}
			}
		}
	}

	if err != nil {
		s.restoreDirty(dirty)
		if errors.Is(err, gpu.ErrFrameSkipped) {
			rec.Skipped = true
		}
	} else if !s.presentedFirst && s.builtOnce {
		s.presentedFirst = true
		var onReady func()
		if t := s.target.Load(); t != nil && t.OnReady != nil {
			onReady = t.OnReady
		} else if c := s.conn.Load(); c != nil {
			onReady = c.Ready
		}
		if onReady != nil {
			onReady()
			if s.detached.Load() {
				s.inRenderFrame.Store(false)
				return platform.OutcomeHandled
			}
		}
	}

	if s.AccessibilityOn() && s.cb.OnAccess != nil &&
		dirty&(content.DirtyTree|content.DirtyLayout|content.DirtyAccess) != 0 {
		var tAccess time.Duration
		if wantPhases {
			tAccess = platform.MonotonicNow()
		}
		s.cb.OnAccess(s)
		if s.detached.Load() {
			s.inRenderFrame.Store(false)
			return platform.OutcomeHandled
		}
		if wantPhases {
			rec.Phases[probe.PhaseAccess] = max(platform.MonotonicNow()-tAccess, 0)
		}
	}

	s.pacer.EndFrame(s.nowFn())
	if s.visible && !s.detached.Load() {
		_, nextCheck, _ := s.residency.Eval(wallNow)
		s.scheduleResidencyTimer(nextCheck)
	}

	s.inRenderFrame.Store(false)
	if motionActive {
		s.requestFrameOnMain(probe.WakeMotion)
	} else if s.hasDirty() {
		s.requestFrameOnMain(probe.WakeDirty)
	}

	if wantFrame {
		rec.DirtyMask = uint8(dirty)
		rec.RootRebuild = dirty&content.DirtyTree != 0
		rec.Draws = stats.Draws
		inst := stats.Instances
		if s.overlay.active() {
			rec.Flags |= probe.FrameFlagOverlayActive
			ovPrims := s.overlay.primCount()
			if ovPrims > 0 && rec.Draws > 0 {
				rec.Draws--
			}
			if inst >= ovPrims {
				inst -= ovPrims
			} else {
				inst = 0
			}
		}
		if isColdResume {
			rec.Flags |= probe.FrameFlagColdResume
		}
		rec.Instances = inst
		rec.UploadedBytes = stats.UploadedBytes
		rec.DamageRects = stats.DamageRects
		rec.BlurPasses = stats.BlurPasses
		rec.FullDamage = stats.FullDamage
		rec.ResidencyTier = uint8(s.resTier.Load())
		if wantGPU {
			rec.PurgeableBytes = stats.PurgeableBytes
			if plan := s.sc.LastPlan(); plan != nil {
				rec.ClipTiers = plan.Stats.ClipTiers
			}
		}
		if s.rt != nil {
			if s.rt.AtlasPool != nil {
				rec.AtlasMaskBytes = s.rt.AtlasPool.Mask.BackingBytes()
				rec.AtlasShapeBytes = s.rt.AtlasPool.Shape.BackingBytes()
				rec.AtlasColorBytes = s.rt.AtlasPool.Color.BackingBytes()
			}
			if s.rt.Images != nil {
				rec.ImageCacheBytes = s.rt.Images.UsedBytes()
			}
		}
		rec.Total = max(platform.MonotonicNow()-t0, 0)
		s.rt.Probe.Record(rec)

		// Post-stopwatch memory snapshot so optional strided ReadMemStats never pollutes frame timing.
		// Record into memRing only when metrics change, Go ReadMemStats fires, or >= 1s elapsed.
		if wantMem {
			ms := s.buildMemSample(wallNow, rec.Frame, stats.PurgeableBytes)
			stride := s.rt.Probe.MemSampleStride()
			readGo := stride > 0 && rec.Frame%stride == 0
			if !s.hasLastMemSample || readGo || memSampleMetricsChanged(s.lastMemSample, ms) || wallNow-s.lastMemSample.Timestamp >= time.Second {
				s.rt.Probe.RecordMemory(ms, readGo)
				s.lastMemSample = ms
				s.hasLastMemSample = true
			}
		}
	}
	return platform.OutcomeHandled
}

func (s *Surface) applyResidency(tier platform.ResidencyTier, syncRuntime bool) {
	s.resTier.Store(uint32(tier))
	if host := s.host(); host != nil {
		host.SetResidency(tier)
	}
	if s.driver != nil {
		s.driver.SetResidency(tier)
	}
	if syncRuntime && s.rt != nil {
		s.rt.SyncResidency()
	}
}

func (s *Surface) onResidencyTimer(gen uint64) {
	if s.timerStopped.Load() || s.detached.Load() {
		return
	}
	s.timerMu.Lock()
	if s.timerStopped.Load() || !s.timerActive || gen != s.timerGen {
		s.timerMu.Unlock()
		return
	}
	s.timerActive = false
	s.timerMu.Unlock()
	if post := s.postFn(); post != nil {
		post(s.evalResidencyFn)
	}
}

func (s *Surface) scheduleResidencyTimer(nextCheck time.Duration) {
	if s.noResTimer || s.timerStopped.Load() || s.detached.Load() {
		return
	}
	s.timerMu.Lock()
	defer s.timerMu.Unlock()
	if s.timerStopped.Load() || s.detached.Load() {
		return
	}
	if nextCheck <= 0 {
		if s.timerActive && s.resTimer != nil {
			if !s.resTimer.Stop() {
				s.timerGen++
				s.resTimer = nil
			}
			s.timerActive = false
		}
		return
	}
	deadline := s.nowFn() + nextCheck
	if s.timerActive && s.resTimer != nil {
		delta := deadline - s.resDeadline
		if delta < 0 {
			delta = -delta
		}
		if delta < residencyTimerSlack {
			return
		}
		if !s.resTimer.Stop() {
			// Previous timer already fired and its callback may still be waiting on timerMu.
			// Supersede it with a fresh generation so the stale callback is ignored.
			s.timerGen++
			s.resTimer = nil
		}
	}
	s.resDeadline = deadline
	s.timerActive = true
	if s.resTimer == nil {
		gen := s.timerGen
		s.resTimer = time.AfterFunc(nextCheck, func() { s.onResidencyTimer(gen) })
	} else {
		s.resTimer.Reset(nextCheck)
	}
}

// EvalResidency evaluates scheduled idle/hidden residency transitions using s.nowFn().
func (s *Surface) EvalResidency() geom.ResidencyTier {
	if s == nil || s.detached.Load() {
		return s.ResidencyTier()
	}
	tier, nextCheck, changed := s.residency.Eval(s.nowFn())
	if changed {
		s.applyResidency(tier, true)
	}
	s.scheduleResidencyTimer(nextCheck)
	return tier
}

// MemoryWarning drops caches under OS memory pressure immediately.
func (s *Surface) MemoryWarning() {
	if s == nil {
		return
	}
	s.setMemoryWarning(true)
}

func (s *Surface) setMemoryWarning(syncRuntime bool) {
	if s == nil || s.detached.Load() {
		return
	}
	tier, nextCheck, changed := s.residency.SetLowMemory(true, s.nowFn())
	if changed {
		s.applyResidency(tier, syncRuntime)
	}
	s.scheduleResidencyTimer(nextCheck)
}

// ClearMemoryWarning exits low-memory pressure state cleanly.
func (s *Surface) ClearMemoryWarning() {
	if s == nil || s.detached.Load() {
		return
	}
	tier, nextCheck, changed := s.residency.SetLowMemory(false, s.nowFn())
	if changed {
		s.applyResidency(tier, true)
	}
	s.scheduleResidencyTimer(nextCheck)
}

// Capture returns the latest rendered surface pixels in premultiplied RGBA8
// without mutating the live Scene's incremental dirty tracking or DamageTracker.
func (s *Surface) Capture() (width, height int, rgba []byte) {
	if s == nil || s.detached.Load() || s.driver == nil {
		return 0, 0, nil
	}
	w, h := max(s.viewport.Dx(), 1), max(s.viewport.Dy(), 1)
	r := s.driver.Renderer()
	if rr, ok := r.(gpu.ReadbackRenderer); ok {
		if rw, rh, out, readOK := captureReadbackTight(rr, w, h, &s.captureBuf); readOK {
			return rw, rh, out
		}
	}
	// Fallback for live swapchain renderers without CPU readback: use a read-only
	// SnapshotPlan of the live Scene so incremental DamageTracker state stays intact.
	scale := maxFloat32(s.scale, 1)
	snap, ok := s.sc.SnapshotPlan(image.Rect(0, 0, w, h), scale)
	if !ok {
		return 0, 0, nil
	}
	sw := software.NewRenderer(w, h, scale)
	defer sw.Destroy()
	if _, err := sw.Render(&snap, s.rt.Resources()); err != nil {
		return 0, 0, nil
	}
	if rw, rh, out, readOK := captureReadbackTight(sw, w, h, &s.captureBuf); readOK {
		return rw, rh, out
	}
	return 0, 0, nil
}

func captureReadbackTight(rr gpu.ReadbackRenderer, w, h int, scratch *[]byte) (rw, rh int, out []byte, ok bool) {
	out = make([]byte, w*h*4)
	stride, rw, rh, readOK := rr.Readback(out)
	if readOK && rw == w && rh == h && stride == rw*4 && rw > 0 && rh > 0 {
		return rw, rh, out, true
	}
	var buf []byte
	if readOK && rw > 0 && rh > 0 && stride >= rw*4 && len(out) >= (rh-1)*stride+rw*4 {
		buf = out
	} else if !readOK && stride > 0 && rw > 0 && rh > 0 && stride >= rw*4 {
		need := stride * rh
		if cap(*scratch) < need {
			*scratch = make([]byte, need)
		}
		buf = (*scratch)[:need]
		stride, rw, rh, readOK = rr.Readback(buf)
		if !readOK || rw <= 0 || rh <= 0 || stride < rw*4 || len(buf) < (rh-1)*stride+rw*4 {
			return 0, 0, nil, false
		}
	} else {
		return 0, 0, nil, false
	}
	tight := make([]byte, rw*rh*4)
	if stride == rw*4 {
		copy(tight, buf[:rw*rh*4])
	} else {
		for y := range rh {
			copy(tight[y*rw*4:(y+1)*rw*4], buf[y*stride:y*stride+rw*4])
		}
	}
	return rw, rh, tight, true
}

// Detach releases the SurfaceDriver, cancels any residency timer, unregisters from
// Runtime, and closes owned Runtime resources if NewSurface allocated it.
func (s *Surface) Detach() {
	if s == nil || s.detached.Swap(true) {
		return
	}
	if s.shortcutCapture {
		s.shortcutCapture = false
		if t := s.target.Load(); t != nil && t.OnShortcutCapture != nil {
			t.OnShortcutCapture(false)
		}
	}
	s.timerStopped.Store(true)
	s.timerMu.Lock()
	if s.resTimer != nil {
		s.resTimer.Stop()
		s.resTimer = nil
	}
	s.timerGen++
	s.timerActive = false
	s.timerMu.Unlock()

	s.frameRequested.Store(false)
	s.framePosted.Store(false)
	s.drawableWaitPosted.Store(false)

	onDetach := s.cb.OnDetach
	s.cb = Callbacks{}
	if onDetach != nil {
		onDetach(s)
	}
	if s.driver != nil {
		s.driver.Destroy()
		s.driver = nil
	}
	s.driverW, s.driverH, s.driverScale = 0, 0, 0
	s.overlay.free(s.sc)
	if s.hitIndex != nil {
		s.hitIndex.Reset()
	}
	if s.motion != nil {
		s.motion.Reset()
	}
	if s.bindings != nil {
		s.bindings.Reset()
	}
	s.scopeMu.Lock()
	s.pendingScopes.Drain(nil)
	s.scopeMu.Unlock()
	s.lastHit = hit.RouterResult{}
	s.hasPointerPos = false
	s.lastPointerX = 0
	s.lastPointerY = 0
	s.pendingInputNS = 0
	s.frameRebuiltScopes = 0
	s.coldResumeNext = true
	s.hasLastMemSample = false
	s.lastMemSample = probe.MemSample{}
	s.captureBuf = nil
	s.textPrimScratch = nil
	s.textSelScratch = nil
	s.textRectScratch = nil
	s.target.Store(nil)
	if c := s.conn.Swap(nil); c != nil {
		c.Changed = nil
		c.Event = nil
		c.EnvChanged = nil
		c.Capture = nil
		c.Detach = nil
		c.Fit = nil
	}
	if s.rt != nil {
		s.rt.UnregisterSurface(s)
		if s.ownsRT {
			s.rt.Close()
		} else {
			s.rt.SyncResidency()
		}
	}
}
