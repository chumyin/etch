package engine

import (
	"github.com/ekesti/etch/gfx/geom"
	"github.com/ekesti/etch/gfx/gpu"
	"github.com/ekesti/etch/gfx/scene"
	backend "github.com/ekesti/etch/internal/gpu"
	"github.com/ekesti/etch/internal/gpu/software"
	"github.com/ekesti/etch/internal/os/content"
	platform "github.com/ekesti/etch/internal/os/driver"
	"github.com/ekesti/etch/internal/os/host"
	"github.com/ekesti/etch/rt/binding"
	"github.com/ekesti/etch/rt/hit"
	"github.com/ekesti/etch/rt/motion"
	"github.com/ekesti/etch/rt/pacing"
	"github.com/ekesti/etch/rt/probe"
	sysinput "github.com/ekesti/etch/sys/input"
	sysmenu "github.com/ekesti/etch/sys/menu"
	"image"
	"math"
	"sync"
	"sync/atomic"
	"time"
)

// Callbacks connects upper layers (or direct L1 callers) to Surface events,
// animation ticks, scoped build/layout/commit hooks, and accessibility sync.
type Callbacks struct {
	OnEvent      func(s *Surface, ev sysinput.SurfaceEvent) sysinput.EventOutcome
	OnEnvChanged func(s *Surface, env sysinput.Env, mask sysinput.EnvMask)
	OnResize     func(s *Surface)
	OnAnimate    func(s *Surface, now time.Duration) (motionActive bool)
	OnBuild      func(s *Surface, dirty sysinput.DirtyScope)
	OnLayout     func(s *Surface, dirty sysinput.DirtyScope)
	OnCommit     func(s *Surface, dirty sysinput.DirtyScope)
	OnAccess     func(s *Surface)
	OnFit        func(s *Surface) bool
	OnResidency  func(s *Surface, tier gpu.ResidencyTier)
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
	AsyncPipeline    bool
}

// SurfaceTarget binds Surface rendering, input, and frame pacing without requiring OS window chrome.
type SurfaceTarget struct {
	host              platform.RenderHost
	input             platform.SurfaceInput
	Post              func(func())
	OnReady           func()
	OnRequestFrame    func()
	OnCursor          func(sysinput.Cursor)
	OnTextInput       func(sysinput.TextInputState)
	OnAccessDelta     func(*sysinput.AccessDelta)
	OnAccessTree      func(*sysinput.AccessTree)
	SyncCompositor    func([]scene.CompositorLayer) bool
	syncOverlays      func([]platform.OverlayLayer) bool
	OnShortcutCapture func(bool)
	InitialEnv        sysinput.Env
	InitialWidth      float64 // DIPs; used when host == nil
	InitialHeight     float64 // DIPs; used when host == nil
	InitialScale      float32 // DPI scale; used when host == nil
}

// OffscreenSurfaceOptions configures a standalone GPU- or software-backed
// offscreen Surface with full cursor, text-input, accessibility, and texture export parity.
type OffscreenSurfaceOptions struct {
	Runtime          *Runtime
	Callbacks        Callbacks
	Scene            *scene.Scene
	Renderer         gpu.Renderer
	Factory          gpu.RendererFactory
	Backend          string
	Width            float64
	Height           float64
	Scale            float32
	InitialEnv       sysinput.Env
	Post             func(func())
	OnRequestFrame   func()
	OnReady          func()
	OnCursor         func(sysinput.Cursor)
	OnTextInput      func(sysinput.TextInputState)
	OnAccessDelta    func(*sysinput.AccessDelta)
	OnAccessTree     func(*sysinput.AccessTree)
	Now              func() time.Duration
	NoResidencyTimer bool
	AsyncPipeline    bool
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
	overlayUnsub       func()
	dev                *surfaceDevState
	nowFn              func() time.Duration
	noResTimer         bool
	pendingInputNS     time.Duration
	frameRebuiltScopes  atomic.Uint32
	frameLayoutNodes    atomic.Uint32
	frameCommitNodes    atomic.Uint32
	frameTextShapesCold atomic.Uint32
	frameTextShapeNS    atomic.Int64
	frameSeq            atomic.Uint64
	coldResumeNext     bool
	lastMemSample      probe.MemSample
	hasLastMemSample   bool
	lastRepackEpoch    uint64

	env             content.Env
	viewport        image.Rectangle
	scale           float32
	driverW         int
	driverH         int
	driverScale     float32
	visible             bool
	focused             bool
	accessOn            bool
	lastMotionAccessNS  time.Duration
	pendingMotionAccess bool
	shortcutCapture     bool
	hasPointerPos   bool
	lastPointerX    float32
	lastPointerY    float32
	builtOnce       atomic.Bool
	presentedFirst  bool
	hadCompLayers   bool

	asyncPipeline    atomic.Bool
	uiMu             sync.Mutex
	l1Mu             sync.Mutex
	pipeMu           sync.Mutex
	pipeCond         *sync.Cond
	pipeWg           sync.WaitGroup
	pipePendingDirty content.DirtyScope
	pipeWorking      bool
	pipeStopping     bool
	pipeRunning      bool

	frameRequested     atomic.Bool
	framePosted        atomic.Bool
	drawableWaitPosted atomic.Bool
	inRenderFrame      atomic.Bool
	dirtyBits          atomic.Uint32
	nextFrameDirty     atomic.Uint32
	wakeReason         atomic.Uint32
	lastWake           atomic.Uint32
	pendingWakeScope   atomic.Uint32
	hasWakeSrc         atomic.Bool
	wakeSrcMu          sync.Mutex
	evalTimerSrc       string
	pendingWakeSrc     string
	resTier            atomic.Uint32
	pendingResidencyTrim atomic.Uint32
	detached            atomic.Bool
	nextHitOwner       atomic.Uint32

	postFrameFn     func()
	postDrawableFn  func()
	wakeDrawableFn  func()
	evalResidencyFn func()
	hostIdleTimerFn func()
	evalTimersFn    func()

	timerMu      sync.Mutex
	resTimer     *time.Timer
	resDeadline  time.Duration
	timerGen     uint64
	timerActive     bool
	timers          surfaceTimers
	timerStopped    atomic.Bool
	lastTargetFPS   float64
	ambientTimerID  atomic.Uint64
	ambientSleeping atomic.Bool
	overlaysActive  atomic.Bool
	loweredLayers   []scene.LayerID

	captureBuf []byte

	scopeMu       sync.Mutex
	pendingScopes binding.ScopeSet

	headlessInput    offscreenSurfaceInput
	curCursor        sysinput.Cursor
	curTextInput     sysinput.TextInputState
	curAccessTree    *sysinput.AccessTree
	axNodeCount      atomic.Int32
	axLastSyncNS     atomic.Int64
	axSyncMu         sync.Mutex
	axLastSyncReason string
	pendingAccessWhy string
}

var _ content.Content = (*Surface)(nil)

// NewOffscreenSurface creates and attaches a headless offscreen Surface using
// opts.Backend (or opts.Runtime.Backend) with full input, cursor, IME,
// accessibility, and zero-copy texture export parity.
func NewOffscreenSurface(opts OffscreenSurfaceOptions) *Surface {
	rt := opts.Runtime
	ownsRT := false
	if rt == nil {
		rt = NewRuntime(RuntimeOptions{Backend: opts.Backend})
		ownsRT = true
	}
	prefBackend := opts.Backend
	if prefBackend == "" && rt != nil {
		prefBackend = rt.Backend
	}
	w := opts.Width
	if w <= 0 {
		w = 1
	}
	h := opts.Height
	if h <= 0 {
		h = 1
	}
	sc := float64(opts.Scale)
	if sc <= 0 {
		sc = opts.InitialEnv.Scale
	}
	if sc <= 0 {
		sc = 1
	}
	initW := max(int(math.Round(w*sc)), 1)
	initH := max(int(math.Round(h*sc)), 1)
	initS := float32(sc)

	r := opts.Renderer
	if r == nil {
		if opened, err := backend.OpenOffscreen(prefBackend, initW, initH, initS); err == nil {
			r = opened
		} else {
			r = software.NewRenderer(initW, initH, initS)
		}
	}
	factory := opts.Factory
	if factory == nil {
		factory = func(width, height int, scale float32) (gpu.Renderer, error) {
			next, err := backend.OpenOffscreen(prefBackend, width, height, scale)
			if err != nil {
				return nil, err
			}
			_ = next.Resize(width, height, scale)
			return next, nil
		}
	}

	s := NewSurface(SurfaceOptions{
		Runtime:          rt,
		Callbacks:        opts.Callbacks,
		Scene:            opts.Scene,
		Renderer:         r,
		Factory:          factory,
		Now:              opts.Now,
		NoResidencyTimer: opts.NoResidencyTimer,
		AsyncPipeline:    opts.AsyncPipeline,
	})
	s.ownsRT = ownsRT
	s.AttachTarget(SurfaceTarget{
		Post:           opts.Post,
		OnReady:        opts.OnReady,
		OnRequestFrame: opts.OnRequestFrame,
		OnCursor:       opts.OnCursor,
		OnTextInput:    opts.OnTextInput,
		OnAccessDelta:  opts.OnAccessDelta,
		OnAccessTree:   opts.OnAccessTree,
		InitialEnv:     opts.InitialEnv,
		InitialWidth:   w,
		InitialHeight:  h,
		InitialScale:   initS,
	})
	return s
}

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
		timers:         surfaceTimers{gen: 1},
	}
	if rt != nil && rt.AtlasPool != nil {
		s.lastRepackEpoch = rt.AtlasPool.RepackEpoch()
	}
	s.pipeCond = sync.NewCond(&s.pipeMu)
	s.headlessInput = offscreenSurfaceInput{s: s}
	if opts.AsyncPipeline {
		s.SetAsyncPipeline(true)
	}
	s.postFrameFn = s.postRequestFrame
	s.postDrawableFn = s.callFrameNow
	s.wakeDrawableFn = s.wakeDrawableReady
	s.evalResidencyFn = func() { s.EvalResidency() }
	s.hostIdleTimerFn = s.onHostIdleTimer
	s.evalTimersFn = func() { s.EvalTimers() }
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

// StartDrag initiates a native frameless window drag for the active primary press.
func (s *Surface) StartDrag() {
	if s == nil || s.detached.Load() {
		return
	}
	if c := s.conn.Load(); c != nil && c.StartDrag != nil {
		c.StartDrag()
	}
}

// TitleBarDoubleClicked triggers the platform's native title-bar double-click action.
func (s *Surface) TitleBarDoubleClicked() {
	if s == nil || s.detached.Load() {
		return
	}
	if c := s.conn.Load(); c != nil && c.TitleBarDoubleClicked != nil {
		c.TitleBarDoubleClicked()
	}
}

// AccessibilityOn reports whether assistive technology is currently active for s.
func (s *Surface) AccessibilityOn() bool {
	return s != nil && s.accessOn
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

// Viewport returns the current physical pixel viewport.
func (s *Surface) Viewport() image.Rectangle { return s.viewport }

// Scale returns the current DPI scale factor.
func (s *Surface) Scale() float32 { return s.scale }

// Env returns the current Surface environment snapshot.
func (s *Surface) Env() sysinput.Env {
	if s == nil {
		return sysinput.Env{}
	}
	return s.env
}

// input returns the attached platform.SurfaceInput (from SurfaceTarget or Conn),
// falling back to an inline offscreen adapter when attached to a headless target.
func (s *Surface) input() platform.SurfaceInput {
	if s == nil {
		return nil
	}
	if t := s.target.Load(); t != nil {
		if t.input != nil {
			return t.input
		}
		return &s.headlessInput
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

func (s *Surface) syncCompositorFn() func([]platform.CompositorLayer) bool {
	if s == nil {
		return nil
	}
	if t := s.target.Load(); t != nil && t.SyncCompositor != nil {
		return t.SyncCompositor
	}
	if c := s.conn.Load(); c != nil {
		return c.SyncCompositor
	}
	return nil
}

func (s *Surface) syncOverlaysFn() func([]platform.OverlayLayer) bool {
	if s == nil {
		return nil
	}
	if t := s.target.Load(); t != nil && t.syncOverlays != nil {
		return t.syncOverlays
	}
	if c := s.conn.Load(); c != nil {
		return c.SyncOverlays
	}
	return nil
}

func (s *Surface) onReadyFn() func() {
	if s == nil {
		return nil
	}
	if t := s.target.Load(); t != nil && t.OnReady != nil {
		return t.OnReady
	}
	if c := s.conn.Load(); c != nil {
		return c.Ready
	}
	return nil
}

func (s *Surface) probeMask() probe.Mask {
	if s == nil || s.rt == nil || s.rt.Probe == nil {
		return probe.MaskOff
	}
	return s.rt.Probe.Mask()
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
			syncOverlays:   conn.SyncOverlays,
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
			conn.Fit = func() bool {
				s.FlushPipeline()
				uiLocked := s.lockUI()
				ok := s.cb.OnFit(s)
				s.unlockUI(uiLocked)
				return ok
			}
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
	if s.dev != nil {
		s.dev.setRawEnv(tCopy.InitialEnv)
		eff := s.dev.applyEnvOverride(tCopy.InitialEnv)
		tCopy.InitialEnv = eff
	}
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
	if s.rt != nil && s.rt.Probe != nil && s.overlayUnsub == nil {
		s.overlayUnsub = s.rt.Probe.OnOverlayChange(func(_ probe.OverlayMode) {
			s.MarkDirty(sysinput.DirtyPaint)
		})
	}
	s.attachDevControl()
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
func (s *Surface) SetEnv(env sysinput.Env, mask sysinput.EnvMask) {
	if s == nil {
		return
	}
	s.handleEnvChanged(env, mask)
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

func (s *Surface) handleEnvChanged(env content.Env, mask content.EnvMask) {
	if s.detached.Load() {
		return
	}
	if s.dev != nil {
		if !s.dev.applyingEnv {
			s.dev.setRawEnv(env)
		}
		if s.dev.hasEnvOverride {
			env = s.dev.applyEnvOverride(env)
			mask |= s.dev.overrideMask()
		}
	}
	s.env = env
	now := s.nowFn()
	if mask&content.EnvRefreshPeriod != 0 && env.RefreshPeriod > 0 {
		s.pacer.SetRefreshPeriod(env.RefreshPeriod)
	}
	if mask&content.EnvScale != 0 && env.Scale > 0 {
		host := s.host()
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
		l1Locked := s.LockL1()
		s.motion.SetReducedMotion(env.Preferences.ReduceMotion)
		s.UnlockL1(l1Locked)
	}
	if s.cb.OnEnvChanged != nil {
		uiLocked := s.lockUI()
		s.cb.OnEnvChanged(s, env, mask)
		s.unlockUI(uiLocked)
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

// ExportTexture exports a zero-copy GPU or software descriptor for the rendered offscreen surface.
func (s *Surface) ExportTexture() (gpu.ExternalTextureDesc, bool) {
	if s == nil || s.detached.Load() || s.driver == nil {
		return gpu.ExternalTextureDesc{}, false
	}
	l1Locked := s.LockL1()
	defer s.UnlockL1(l1Locked)
	if exp, ok := s.driver.Renderer().(gpu.OffscreenTargetExporter); ok {
		return exp.ExportOffscreenTexture()
	}
	return gpu.ExternalTextureDesc{}, false
}

// ExportPassTexture returns a zero-copy descriptor for a LayerExportTexture subtree pass.
func (s *Surface) ExportPassTexture(exportID uint16) (gpu.ExternalTextureDesc, bool) {
	if s == nil || s.detached.Load() || s.driver == nil {
		return gpu.ExternalTextureDesc{}, false
	}
	l1Locked := s.LockL1()
	defer s.UnlockL1(l1Locked)
	if pr, ok := s.driver.Renderer().(gpu.ExportPassReader); ok {
		return pr.ExportPassTexture(exportID)
	}
	return gpu.ExternalTextureDesc{}, false
}

// ReadbackExportPass copies a LayerExportTexture subtree pass into dst as RGBA8 pixels.
func (s *Surface) ReadbackExportPass(exportID uint16, dst []byte) (stride, width, height int, ok bool) {
	if s == nil || s.detached.Load() || s.driver == nil {
		return 0, 0, 0, false
	}
	l1Locked := s.LockL1()
	defer s.UnlockL1(l1Locked)
	if pr, ok := s.driver.Renderer().(gpu.ExportPassReader); ok {
		return pr.ReadbackExportPass(exportID, dst)
	}
	return 0, 0, 0, false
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
	s.ambientTimerID.Store(0)
	s.ambientSleeping.Store(false)
	s.timers.stopLocked()
	s.timerMu.Unlock()
	if ith, ok := s.host().(platform.IdleTimerHost); ok {
		ith.CancelIdleTimer()
	}
	s.demoteOverlays(false)
	s.syncHostFrameRate(0)

	s.frameRequested.Store(false)
	s.framePosted.Store(false)
	s.drawableWaitPosted.Store(false)
	s.stopPipeline()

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
	if s.overlayUnsub != nil {
		s.overlayUnsub()
		s.overlayUnsub = nil
	}
	s.detachDev()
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
	s.frameRebuiltScopes.Store(0)
	s.lastWake.Store(uint32(probe.WakeNone))
	s.coldResumeNext = true
	s.hasLastMemSample = false
	s.lastMemSample = probe.MemSample{}
	s.captureBuf = nil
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

// PopupMenu displays a native OS popup menu at surface-local DIP coordinates (x, y).
// Returns false when no native popup menu host is attached (e.g. headless/offscreen).
func (s *Surface) PopupMenu(m *sysmenu.Menu, x, y float64) bool {
	if s == nil || m == nil || s.detached.Load() {
		return false
	}
	conn := s.attachedConn()
	if conn == nil || conn.PopupMenu == nil || host.MenuSnapshot == nil {
		return false
	}
	snap := host.MenuSnapshot(m)
	if snap == nil {
		return false
	}
	// Hold a strong reference to m in chosen so weak item entries stay alive
	// while the asynchronous native menu tracking loop runs.
	conn.PopupMenu(snap, x, y, func(origID int) {
		_ = m
		if host.MenuItemClicked != nil {
			host.MenuItemClicked(origID, nil)
		}
	})
	return true
}
