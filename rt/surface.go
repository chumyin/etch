package rt

import (
	"errors"
	"math"
	"runtime"
	"sync"
	"sync/atomic"
	"time"

	"github.com/ekesti/etch/gfx/geom"
	"github.com/ekesti/etch/gfx/gpu"
	"github.com/ekesti/etch/gfx/scene"
	"github.com/ekesti/etch/internal/os/content"
	"github.com/ekesti/etch/internal/os/driver"
	"github.com/ekesti/etch/rt/hit"
	"github.com/ekesti/etch/rt/motion"
	"github.com/ekesti/etch/rt/pacing"
	"github.com/ekesti/etch/rt/probe"
	"github.com/ekesti/etch/sys/input"
	"github.com/ekesti/etch/sys/transfer"
)

const (
	eventRingSize    = 1024
	eventRingMask    = eventRingSize - 1
	viewportRingSize = 256
	viewportRingMask = viewportRingSize - 1
	freeIDRingSize   = 4096
	freeIDRingMask   = freeIDRingSize - 1
)

// ErrDeviceLost mirrors GPU backend device-lost recovery signals.
var ErrDeviceLost = errors.New("gpu device lost")

type chanCmdOp uint8

const (
	cmdCreate chanCmdOp = iota
	cmdSet
	cmdAnimate
	cmdRelease
	cmdSetExpr
	cmdConfigScroll
	cmdApplyWheel
	cmdSetNotifySettle
)

type chanCmd struct {
	op         chanCmdOp
	id         ChannelID
	kind       ChannelKind
	val, valB  float32
	exprOp     ExprOp
	argA, argB ChannelID
	argT       ChannelID
	spec       AnimSpec
	scrollSpec motion.ScrollSpec
	precise    bool
	phase      input.ScrollPhase
}

type freeIDSlot struct {
	seq atomic.Uint64
	id  atomic.Uint32
}

type cmdQueue struct {
	mu    sync.Mutex
	buf   []chanCmd
	head  int
	count int
	seq   atomic.Uint64
}

func (q *cmdQueue) init(capHint int) {
	q.buf = make([]chanCmd, capHint)
}

func (q *cmdQueue) push(c chanCmd) uint64 {
	q.mu.Lock()
	if q.count == len(q.buf) {
		newCap := max(len(q.buf)*2, 64)
		nb := make([]chanCmd, newCap)
		if q.count > 0 {
			first := min(q.count, len(q.buf)-q.head)
			copy(nb, q.buf[q.head:q.head+first])
			if first < q.count {
				copy(nb[first:], q.buf[:q.count-first])
			}
		}
		q.buf = nb
		q.head = 0
	}
	tail := (q.head + q.count) % len(q.buf)
	q.buf[tail] = c
	q.count++
	seq := q.seq.Add(1)
	q.mu.Unlock()
	return seq
}

func (q *cmdQueue) drainInto(dst []chanCmd) ([]chanCmd, uint64) {
	q.mu.Lock()
	dst = dst[:0]
	if q.count > 0 {
		first := min(q.count, len(q.buf)-q.head)
		dst = append(dst, q.buf[q.head:q.head+first]...)
		if first < q.count {
			dst = append(dst, q.buf[:q.count-first]...)
		}
		clear(q.buf)
		q.head = 0
		q.count = 0
	}
	seq := q.seq.Load()
	q.mu.Unlock()
	return dst, seq
}

// Surface is the always-on lock-free L1 compositor owning ChannelBank, HitIndex,
// Router, 16x10 DirtyGrid, Pacer, Residency, RDGCompiler, and L0 gpu.Renderer.
// L2 communicates solely via atomic FrameSnapshot swaps and wait-free ring buffers.
type Surface struct {
	bank      *ChannelBank
	hitIdx    *hit.Index
	router    *hit.Router
	dirty     DirtyGrid
	pacerMu      sync.Mutex
	pacer        pacing.Pacer
	clockZero    time.Time
	hasClockZero bool
	lastPacerNow time.Duration
	residency pacing.Residency
	rdg       gpu.RDGCompiler
	plan      gpu.RDGPlan
	access    *AccessSync
	renderer  gpu.Renderer
	conn      *content.Conn
	connPtr   atomic.Pointer[content.Conn]

	store        SceneStore
	commitBuf    CommitBatch
	dirtyAccum   bool
	hasCommitted bool
	activeSnap   FrameSnapshot
	curSnap      *FrameSnapshot
	workScene    scene.GPUScene
	dirtyRects   []geom.RectF
	vpNeeds      []ViewportNeed

	nextChanSlot atomic.Uint32
	freeIDs      [freeIDRingSize]freeIDSlot
	freeHead     atomic.Uint64
	freeTail     atomic.Uint64
	cmds         cmdQueue
	cmdScratch   []chanCmd
	cmdsDrained  atomic.Uint64

	lastPtrValid bool
	lastPtrX     float64
	lastPtrY     float64

	events         [eventRingSize]Event
	evHead, evTail atomic.Uint64
	vpRing         [viewportRingSize]ViewportNeed
	vpHead, vpTail atomic.Uint64
	retiredID      []ChannelID
	settledChans   []ChannelID
	hoverChainTmp  []uint64

	wakeFn         func()
	wakeDrawableFn func()
	postWakeFn     func()
	postFrameNowFn func()
	defFn          func(text string, x, y float64, family string, size float64, weight int, italic bool) bool
	wakePosted         atomic.Bool
	wakeDiscrete       atomic.Bool
	frameNowPosted     atomic.Bool
	inStepFrame        atomic.Bool
	nextFrameFollowUp  bool
	lastMotionHint     bool
	onEvent        func(Event)
	onViewportNeed func(ViewportNeed)
	onEnvHook      func(input.Env, input.EnvMask)
	onEventHook    func(input.SurfaceEvent) input.EventOutcome
	onDetachHook   func()
	onAttachHook   func()

	width, height, scale                     float32
	widthBits, heightBits, scaleBits         atomic.Uint32
	env                                      input.Env
	envPtr                                   atomic.Pointer[input.Env]
	resMu                                    sync.Mutex
	resInit                                  atomic.Bool
	res                                      gpu.Resources
	cursor                                   input.Cursor
	textInput                                input.TextInputState
	announces, alerts                        []string
	reducedMotion     bool
	motionPaused      bool
	motionScale       float64
	motionStepPending time.Duration
	lastAccessFlush   time.Duration
	accessActive, hasConn, motionActive      atomic.Bool
	dirtyRender, forceRender, firstPresented bool
	hasAccessFlushed, pendingAccessFlush     bool
	accessBoundsDirty                        bool

	FramesRendered  uint64
	IdleSkips       uint64
	DeviceLostCount uint64
	LastStats       gpu.FrameStats

	dev       *surfaceDevState
	anchorIdx map[uint64]int

	dropTargetByNode   map[uint64]DropTargetDesc
	dropTargetHitsBuf  []hit.Region
	internalDragActive atomic.Bool
}

func physPixels(v, scale float32) int {
	return max(int(math.Round(float64(v)*float64(max(scale, 1)))), 1)
}

// NewSurface creates an L1 Surface hosting r at logical DIP size (w, h) and DPI scale.
func NewSurface(r gpu.Renderer, w, h, scale float32) *Surface {
	if scale <= 0 {
		scale = 1
	}
	s := &Surface{
		bank: NewChannelBank(), hitIdx: hit.NewIndex(), router: hit.NewRouter(),
		pacer: pacing.NewPacer(pacing.Config{}), clockZero: time.Now(), hasClockZero: true,
		residency: pacing.NewResidency(pacing.ResidencyConfig{}),
		access: NewAccessSync(), renderer: r, dirtyRects: make([]geom.RectF, 0, 16),
		width: w, height: h, scale: scale,
	}
	s.cmds.init(64)
	for i := range s.freeIDs {
		s.freeIDs[i].seq.Store(uint64(i))
	}
	s.postFrameNowFn = func() {
		s.frameNowPosted.Store(false)
		if c := s.connPtr.Load(); c != nil && c.Surface != nil {
			c.Surface.FrameNow()
		}
	}
	s.wakeDrawableFn = func() {
		if s.wakeFn != nil {
			s.wakeFn()
			return
		}
		conn := s.connPtr.Load()
		if conn == nil || conn.Surface == nil {
			return
		}
		if conn.Post != nil {
			if s.frameNowPosted.CompareAndSwap(false, true) {
				conn.Post(s.postFrameNowFn)
			}
			return
		}
		conn.Surface.FrameNow()
	}
	s.postWakeFn = func() {
		s.wakePosted.Store(false)
		discrete := s.wakeDiscrete.Swap(false)
		if c := s.connPtr.Load(); c != nil && c.Surface != nil {
			u := s.requestUrgency()
			if discrete {
				u = s.requestDiscreteUrgency()
			}
			c.Surface.RequestFrame(u)
		}
	}
	s.syncMetaAtomics()
	s.dirty.Resize(w, h)
	if r != nil {
		r.Resize(physPixels(w, scale), physPixels(h, scale), scale)
	}
	return s
}

func (s *Surface) syncMetaAtomics() {
	s.widthBits.Store(math.Float32bits(s.width))
	s.heightBits.Store(math.Float32bits(s.height))
	s.scaleBits.Store(math.Float32bits(s.scale))
	envCopy := s.env
	s.envPtr.Store(&envCopy)
}

func (s *Surface) ChannelBank() *ChannelBank  { return s.bank }
func (s *Surface) CmdHeadSeq() uint64         { return s.cmds.seq.Load() }
func (s *Surface) CmdDrainedSeq() uint64      { return s.cmdsDrained.Load() }
func (s *Surface) HitIndex() *hit.Index       { return s.hitIdx }
func (s *Surface) Router() *hit.Router        { return s.router }
func (s *Surface) WorkScene() *scene.GPUScene { return &s.workScene }
func (s *Surface) Env() input.Env {
	if p := s.envPtr.Load(); p != nil {
		return *p
	}
	return input.Env{}
}
func (s *Surface) Scale() float32             { return math.Float32frombits(s.scaleBits.Load()) }
func (s *Surface) AccessibilityOn() bool      { return s.accessActive.Load() }
func (s *Surface) HostSurface() any {
	if c := s.connPtr.Load(); c != nil {
		return c.Surface
	}
	return nil
}
func (s *Surface) StartWindowDrag() bool {
	if s.conn == nil || s.conn.StartDrag == nil {
		return false
	}
	s.conn.StartDrag()
	return true
}
func (s *Surface) TitleBarDoubleClick() bool {
	if s.conn == nil || s.conn.TitleBarDoubleClicked == nil {
		return false
	}
	s.conn.TitleBarDoubleClicked()
	return true
}
func (s *Surface) ResolvedResources() gpu.Resources {
	var res gpu.Resources
	if s.curSnap != nil {
		res = s.curSnap.Resources
	}
	if !s.resInit.Load() {
		return res
	}
	s.resMu.Lock()
	sres := s.res
	s.resMu.Unlock()
	if res.MaskAtlas == nil {
		res.MaskAtlas = sres.MaskAtlas
	}
	if res.ShapeAtlas == nil {
		res.ShapeAtlas = sres.ShapeAtlas
	}
	if res.ColorAtlas == nil {
		res.ColorAtlas = sres.ColorAtlas
	}
	if res.Images == nil {
		res.Images = sres.Images
	}
	if res.Textures == nil {
		res.Textures = sres.Textures
	}
	if res.Materials == nil {
		res.Materials = sres.Materials
	}
	if res.AtlasLocker == nil {
		res.AtlasLocker = sres.AtlasLocker
	}
	return res
}

func (s *Surface) ensureResourcesLocked() {
	if s.res.Images == nil {
		s.res.Images = gpu.NewImageCache(0)
	}
	if s.res.Textures == nil {
		s.res.Textures = gpu.NewTextureRegistry()
	}
	if s.res.Materials == nil {
		s.res.Materials = gpu.NewMaterialRegistry()
	}
	s.resInit.Store(true)
}

// ResourcesIfInit returns L0 GPU resource registries if already initialized, without eagerly allocating them.
func (s *Surface) ResourcesIfInit() gpu.Resources {
	if s == nil || !s.resInit.Load() {
		return gpu.Resources{}
	}
	s.resMu.Lock()
	r := s.res
	s.resMu.Unlock()
	return r
}

// Resources returns the L0 GPU resource registries associated with this Surface.
func (s *Surface) Resources() gpu.Resources {
	if s == nil {
		return gpu.Resources{}
	}
	s.resMu.Lock()
	s.ensureResourcesLocked()
	r := s.res
	s.resMu.Unlock()
	return r
}

func (s *Surface) SetResources(r gpu.Resources) {
	if s == nil {
		return
	}
	s.resMu.Lock()
	if r.Images == nil {
		r.Images = s.res.Images
	}
	if r.Textures == nil {
		r.Textures = s.res.Textures
	}
	if r.Materials == nil {
		r.Materials = s.res.Materials
	}
	s.res = r
	hasAny := r.Images != nil || r.Textures != nil || r.Materials != nil ||
		r.MaskAtlas != nil || r.ShapeAtlas != nil || r.ColorAtlas != nil || r.AtlasLocker != nil
	s.resInit.Store(hasAny)
	s.resMu.Unlock()
}

// PopupMenuAt presents an opaque driver popup menu (constructed by sys/menu)
// at surface DIP coordinates (x, y).
func (s *Surface) PopupMenuAt(driverMenu any, x, y float64, chosen func(id int)) bool {
	if s == nil {
		return false
	}
	m, ok := driverMenu.(*driver.Menu)
	if !ok || m == nil {
		return false
	}
	c := s.connPtr.Load()
	if c == nil || c.PopupMenu == nil {
		return false
	}
	c.PopupMenu(m, x, y, chosen)
	return true
}

// CanShowDefinition reports whether the surface or its test hook can present
// native dictionary Look Up definitions.
func (s *Surface) CanShowDefinition() bool {
	if s == nil {
		return false
	}
	if s.defFn != nil {
		return true
	}
	c := s.connPtr.Load()
	if c == nil || c.Surface == nil {
		return false
	}
	_, ok := c.Surface.(driver.DefinitionSurface)
	return ok
}

// ShowDefinition presents a native dictionary Look Up definition for word at
// surface DIP coordinates (x, y) styled with the given font metadata.
func (s *Surface) ShowDefinition(word string, x, y float64, family string, size float64, weight int, italic bool) bool {
	if s == nil || word == "" {
		return false
	}
	if s.defFn != nil {
		return s.defFn(word, x, y, family, size, weight, italic)
	}
	c := s.connPtr.Load()
	if c == nil || c.Surface == nil {
		return false
	}
	ds, ok := c.Surface.(driver.DefinitionSurface)
	if !ok {
		return false
	}
	font := driver.DefinitionFont{
		Family: family,
		Size:   size,
		Weight: weight,
		Italic: italic,
	}
	if c.Post != nil {
		c.Post(func() {
			_ = ds.ShowDefinition(word, x, y, font)
		})
		return true
	}
	return ds.ShowDefinition(word, x, y, font)
}
func (s *Surface) TextInputState() input.TextInputState { return s.textInput }
func (s *Surface) Cursor() input.Cursor                 { return s.cursor }

// HitCursorAtTarget returns the cursor shape of the captured or hovered hit region.
func (s *Surface) HitCursorAtTarget() input.Cursor {
	if s == nil || s.router == nil || s.hitIdx == nil {
		return input.CursorDefault
	}
	tid := s.router.Captured()
	if tid == 0 {
		tid = s.router.Hovered()
	}
	if tid != 0 {
		if reg, ok := s.hitIdx.LookupNode(tid); ok {
			return reg.Cursor
		}
	}
	return input.CursorDefault
}
func (s *Surface) SetTextInput(t input.TextInputState) {
	s.textInput = t
	if s.conn != nil && s.conn.Surface != nil {
		s.conn.Surface.SetTextInput(t)
	}
}
func (s *Surface) SetCursor(c input.Cursor) {
	s.cursor = c
	if s.conn != nil && s.conn.Surface != nil {
		s.conn.Surface.SetCursor(c)
	}
}
func (s *Surface) refreshAccessBounds() {
	if s == nil || !s.accessActive.Load() || !s.accessBoundsDirty || s.access == nil {
		return
	}
	s.accessBoundsDirty = false
	xfs := s.workScene.Transforms
	s.access.UpdateBounds(func(id uint64) (geom.RectF, bool) {
		if g, ok := s.access.LookupGeo(id); ok {
			if int(g.XFIdx) < len(xfs) {
				if pr, okP := scene.ProjectRectH(xfs[g.XFIdx], g.Local); okP {
					return pr, true
				}
			}
			return g.Local, true
		}
		if s.hitIdx == nil {
			return geom.RectF{}, false
		}
		reg, ok := s.hitIdx.LookupNode(id)
		if !ok {
			return geom.RectF{}, false
		}
		if int(reg.XFIdx) < len(xfs) {
			if pr, okP := scene.ProjectRectH(xfs[reg.XFIdx], reg.Bounds); okP {
				return pr, true
			}
		}
		return reg.Bounds, true
	})
}

func (s *Surface) AccessTree() *input.AccessTree {
	if s == nil || !s.accessActive.Load() {
		return nil
	}
	s.refreshAccessBounds()
	return s.access.SnapshotTree()
}
func (s *Surface) Announce(msg string) {
	if msg != "" {
		s.announces = append(s.announces, msg)
		s.access.Announce(msg)
	}
}
func (s *Surface) Alert(msg string) {
	if msg != "" {
		s.alerts = append(s.alerts, msg)
		s.access.Alert(msg)
	}
}
func (s *Surface) TakeNotices() (announces, alerts []string) {
	announces, alerts = append([]string(nil), s.announces...), append([]string(nil), s.alerts...)
	s.announces, s.alerts = s.announces[:0], s.alerts[:0]
	return announces, alerts
}
func (s *Surface) DIPViewport() geom.RectF {
	return geom.RectF{
		W: float64(math.Float32frombits(s.widthBits.Load())),
		H: float64(math.Float32frombits(s.heightBits.Load())),
	}
}
func (s *Surface) SetEnv(env input.Env, mask input.EnvMask) {
	s.env = env
	s.accessActive.Store(env.AccessibilityOn)
	envCopy := env
	s.envPtr.Store(&envCopy)
	if env.Scale > 0 && float32(env.Scale) != s.scale {
		s.Resize(s.width, s.height, float32(env.Scale))
	}
	if env.Preferences.ReduceMotion != s.reducedMotion {
		s.reducedMotion = env.Preferences.ReduceMotion
	}
	if s.onEnvHook != nil {
		s.onEnvHook(env, mask)
	}
}
func (s *Surface) Post(fn func()) {
	if fn == nil {
		return
	}
	if c := s.connPtr.Load(); c != nil && c.Post != nil {
		c.Post(fn)
		return
	}
	fn()
}
func (s *Surface) RequestWake()          { s.wake() }
func (s *Surface) SetWakeFunc(fn func()) { s.wakeFn = fn }

// BeginSyncFrame marks the start of a synchronous L2+L1 frame tick so in-frame
// Commits and wakes do not enqueue duplicate immediate frames onto the main loop.
func (s *Surface) BeginSyncFrame() {
	if s != nil {
		s.inStepFrame.Store(true)
	}
}

// EndSyncFrame marks the end of a synchronous L2+L1 frame tick.
func (s *Surface) EndSyncFrame() {
	if s != nil {
		s.inStepFrame.Store(false)
	}
}

// SetNextFrameFollowUp informs StepFrame whether L2 has already queued follow-up
// work (such as Ref.RequestDraw or Ctx.RequestFrame) that needs the next VSync tick.
func (s *Surface) SetNextFrameFollowUp(followUp bool) {
	if s != nil {
		s.nextFrameFollowUp = followUp
	}
}

// SetRefreshPeriod updates L1's display refresh period estimate when known (> 0).
func (s *Surface) SetRefreshPeriod(period time.Duration) {
	if s == nil || period <= 0 {
		return
	}
	s.pacerMu.Lock()
	s.pacer.SetRefreshPeriod(period)
	s.pacerMu.Unlock()
}

// RequestPacedFrame schedules a display-link-aligned follow-up frame on the host surface.
func (s *Surface) RequestPacedFrame() {
	if s == nil {
		return
	}
	s.requestMotionFrame(input.FramePaced, true)
}

// SetDefinitionFunc installs a test/offscreen hook for ShowDefinition.
func (s *Surface) SetDefinitionFunc(fn func(text string, x, y float64, family string, size float64, weight int, italic bool) bool) {
	if s != nil {
		s.defFn = fn
	}
}
func (s *Surface) SetReducedMotion(r bool) { s.reducedMotion = r }

// SetMotionPaused pauses or resumes advancing L1 ChannelBank time on this Surface.
func (s *Surface) SetMotionPaused(paused bool) {
	if s == nil {
		return
	}
	s.motionPaused = paused
	if !paused {
		s.motionStepPending = 0
		s.wake()
	}
}

// SetMotionScale sets the playback timescale for L1 animations (<= 0 resets to 1.0).
func (s *Surface) SetMotionScale(scale float64) {
	if s == nil {
		return
	}
	if scale <= 0 || math.IsNaN(scale) || math.IsInf(scale, 0) {
		scale = 1
	}
	s.motionScale = scale
	if !s.motionPaused {
		s.wake()
	}
}

// StepMotion advances L1 motion channels by dt (default 16.67ms) while paused.
func (s *Surface) StepMotion(dt time.Duration) {
	if s == nil {
		return
	}
	if dt <= 0 {
		dt = 16666667 * time.Nanosecond
	}
	s.motionPaused = true
	s.motionStepPending += dt
	s.dirtyRender = true
	s.wake()
}

// ResetMotionClock restores normal unpaused 1.0x playback.
func (s *Surface) ResetMotionClock() {
	if s == nil {
		return
	}
	s.motionPaused = false
	s.motionScale = 1
	s.motionStepPending = 0
	s.wake()
}

// MotionClockState returns the current pause flag and playback timescale.
func (s *Surface) MotionClockState() (paused bool, scale float64) {
	if s == nil {
		return false, 1
	}
	sc := s.motionScale
	if sc <= 0 {
		sc = 1
	}
	return s.motionPaused, sc
}
func (s *Surface) SetRenderer(r gpu.Renderer) {
	s.renderer = r
	s.lastMotionHint = false
	if r != nil {
		if s.width > 0 && s.height > 0 {
			r.Resize(physPixels(s.width, s.scale), physPixels(s.height, s.scale), s.scale)
		}
		if s.motionActive.Load() {
			if mh, ok := r.(gpu.MotionHint); ok {
				mh.SetMotionActive(true)
				s.lastMotionHint = true
			}
		}
	}
	s.dirty.MarkFull()
	s.dirtyRender = true
}

// SetContentHooks binds L2 content lifecycle callbacks onto L1 Surface without importing internal/*.
func (s *Surface) SetContentHooks(onAttach func(), onEnv func(input.Env, input.EnvMask), onEvent func(input.SurfaceEvent) input.EventOutcome, onDetach func()) {
	s.onAttachHook = onAttach
	s.onEnvHook = onEnv
	s.onEventHook = onEvent
	s.onDetachHook = onDetach
}

// HasConn reports whether this Surface is attached to an OS platform window Conn.
func (s *Surface) HasConn() bool { return s.hasConn.Load() }

// AttachConn wires content.Conn onto this L1 Surface.
func (s *Surface) AttachConn(conn *content.Conn) {
	s.conn = conn
	s.connPtr.Store(conn)
	s.hasConn.Store(conn != nil)
	if conn != nil {
		s.env = conn.Env
		s.accessActive.Store(conn.Env.AccessibilityOn)
		s.syncMetaAtomics()
		s.reducedMotion = conn.Env.Preferences.ReduceMotion
		conn.Invalidate = s.wake
	}
}

// AttachContent implements etch.Content so *rt.Surface attaches directly to etch.Window.
func (s *Surface) AttachContent(conn *content.Conn) {
	if s == nil || conn == nil {
		return
	}
	s.AttachConn(conn)
	if conn.Surface != nil {
		if s.renderer == nil {
			if r := attachDefaultHostRenderer(conn.Surface); r != nil {
				s.SetRenderer(r)
			}
		}
		if w, h, sc := conn.Surface.Size(); w > 0 && h > 0 {
			s.Resize(float32(w), float32(h), float32(sc))
		}
	}
	if s.onEnvHook != nil {
		conn.EnvChanged = s.SetEnv
	}
	if s.onEventHook != nil {
		conn.Event = s.onEventHook
	}
	if s.onDetachHook != nil {
		conn.Detach = func() {
			s.DetachDev()
			s.onDetachHook()
		}
	} else {
		conn.Detach = s.DetachDev
	}
	s.AttachDevControl()
	if s.onAttachHook != nil {
		s.onAttachHook()
	}
}

// BeginCommit returns Surface's reusable synchronous CommitBatch, reset for a fresh frame build.
func (s *Surface) BeginCommit() *CommitBatch {
	s.commitBuf.Reset()
	return &s.commitBuf
}

// AbortCommit resets an uncommitted batch (for instance on mid-frame atlas repack retry).
func (s *Surface) AbortCommit(b *CommitBatch) {
	if b != nil {
		b.Reset()
	}
}

// Commit synchronously applies b into L1 SceneStore, HitIndex, AccessSync, and ChannelBank.
func (s *Surface) Commit(b *CommitBatch) CommitResult {
	if s == nil || b == nil {
		return CommitResult{}
	}
	if s.drainCmds() {
		s.dirtyRender = true
	}
	dst := &s.activeSnap
	res := s.store.ApplyBatch(b, &s.workScene, dst, s.hitIdx, s.access, &s.dirty, s.dirtyAccum)
	s.curSnap = dst
	if len(s.workScene.Anchors) > 0 {
		if s.anchorIdx == nil {
			s.anchorIdx = make(map[uint64]int, max(len(s.workScene.Anchors), 8))
		} else {
			clear(s.anchorIdx)
		}
		for i, a := range s.workScene.Anchors {
			s.anchorIdx[a.NodeID] = i
		}
	} else if len(s.anchorIdx) > 0 {
		clear(s.anchorIdx)
	}
	if res.StructuralBindsDiff && s.curSnap != nil {
		s.bank.InstallSnapshot(s.curSnap)
		s.bank.ReapplyActiveLeases()
	}
	if res.DropTargetsChanged && s.curSnap != nil {
		s.rebuildDropTargets(s.curSnap.DropTargets)
	}
	if res.AnyChange {
		s.dirtyRender = true
		s.dirtyAccum = true
		s.hasCommitted = true
		s.accessBoundsDirty = true
		if !s.inStepFrame.Load() {
			s.wakeWithUrgency(true)
		}
	}
	return res
}

// CommitSnapshot commits a complete FrameSnapshot synchronously as a single segment.
func (s *Surface) CommitSnapshot(snap *FrameSnapshot, segID SegmentID) CommitResult {
	b := s.BeginCommit()
	CommitFromSnapshot(b, snap, segID)
	return s.Commit(b)
}

// CreateChannel wait-free issues a unique ChannelID and schedules slot init on L1.
func (s *Surface) CreateChannel(kind ChannelKind, initial float32) ChannelID {
	id, _ := s.CreateChannelSeq(kind, initial)
	return id
}

// CreateChannelSeq issues a unique ChannelID and returns its command queue sequence number.
func (s *Surface) CreateChannelSeq(kind ChannelKind, initial float32) (ChannelID, uint64) {
	id := s.popFreeChannelID()
	if !id.Valid() {
		id = MakeChannelID(s.nextChanSlot.Add(1), 1)
	}
	seq := s.cmds.push(chanCmd{op: cmdCreate, id: id, kind: kind, val: initial})
	return id, seq
}

func (s *Surface) pushCmdSeq(c chanCmd, wake bool) uint64 {
	if !c.id.Valid() {
		return 0
	}
	seq := s.cmds.push(c)
	if wake {
		s.wake()
	}
	return seq
}

func (s *Surface) SetChannelSeq(id ChannelID, v float32) uint64 {
	return s.pushCmdSeq(chanCmd{op: cmdSet, id: id, val: v}, true)
}

func (s *Surface) SetChannel(id ChannelID, v float32) bool {
	return s.SetChannelSeq(id, v) != 0
}

func (s *Surface) AnimateChannelSeq(id ChannelID, target float32, spec AnimSpec) uint64 {
	return s.pushCmdSeq(chanCmd{op: cmdAnimate, id: id, val: target, spec: spec}, true)
}

func (s *Surface) AnimateChannel(id ChannelID, target float32, spec AnimSpec) bool {
	return s.AnimateChannelSeq(id, target, spec) != 0
}

func (s *Surface) ReleaseChannel(id ChannelID) bool {
	return s.pushCmdSeq(chanCmd{op: cmdRelease, id: id}, false) != 0
}

func (s *Surface) SetExpr(id ChannelID, op ExprOp, argA, argB, argT ChannelID, valA, valB float32) bool {
	return s.pushCmdSeq(chanCmd{op: cmdSetExpr, id: id, exprOp: op, argA: argA, argB: argB, argT: argT, val: valA, valB: valB}, true) != 0
}

func (s *Surface) ConfigureScrollSeq(id ChannelID, spec motion.ScrollSpec) uint64 {
	return s.pushCmdSeq(chanCmd{op: cmdConfigScroll, id: id, scrollSpec: spec}, false)
}

func (s *Surface) ConfigureScroll(id ChannelID, spec motion.ScrollSpec) bool {
	return s.ConfigureScrollSeq(id, spec) != 0
}

func (s *Surface) ApplyWheel(id ChannelID, delta float32, precise bool, phase input.ScrollPhase) bool {
	return s.pushCmdSeq(chanCmd{op: cmdApplyWheel, id: id, val: delta, precise: precise, phase: phase}, true) != 0
}

func (s *Surface) SetNotifySettleSeq(id ChannelID, enable bool) uint64 {
	return s.pushCmdSeq(chanCmd{op: cmdSetNotifySettle, id: id, precise: enable}, false)
}

func (s *Surface) SetChannelNotifySettle(id ChannelID, enable bool) bool {
	return s.SetNotifySettleSeq(id, enable) != 0
}

// Resize updates surface logical DIP dimensions & scale, forcing a full redraw.
func (s *Surface) Resize(w, h, scale float32) {
	if w <= 0 || h <= 0 {
		return
	}
	if scale <= 0 {
		scale = s.scale
	}
	if w == s.width && h == s.height && scale == s.scale {
		return
	}
	s.width, s.height, s.scale = w, h, scale
	s.syncMetaAtomics()
	s.dirty.Resize(w, h)
	if s.renderer != nil {
		s.renderer.Resize(physPixels(w, scale), physPixels(h, scale), scale)
	}
	s.dirtyRender = true
	s.wake()
}

// HandleEvent processes a single OS/input SurfaceEvent synchronously in L1.
func (s *Surface) HandleEvent(ev input.SurfaceEvent, now time.Duration) input.EventOutcome {
	rec := probe.Default()
	wantInput := rec != nil && rec.Has(probe.MaskInput)
	var evStart time.Time
	if wantInput {
		evStart = time.Now()
	}
	s.residency.MarkActive(now)
	s.pacerMu.Lock()
	if ev.RefreshPeriod > 0 {
		s.pacer.SetRefreshPeriod(ev.RefreshPeriod)
	}
	if now > s.lastPacerNow {
		s.lastPacerNow = now
	}
	s.pacerMu.Unlock()
	switch ev.Kind {
	case input.SurfaceResize:
		w, h, sc := float32(ev.Width), float32(ev.Height), float32(ev.Scale)
		if (w <= 0 || h <= 0) && s.conn != nil && s.conn.Surface != nil {
			sw, sh, ssc := s.conn.Surface.Size()
			if sw > 0 && sh > 0 {
				w, h = float32(sw), float32(sh)
			}
			if sc <= 0 && ssc > 0 {
				sc = float32(ssc)
			}
		}
		if sc <= 0 {
			sc = s.scale
		}
		if w > 0 && h > 0 {
			s.Resize(w, h, sc)
		}
		if wantInput {
			s.recordProbeInput(ev, evStart, input.OutcomeHandled, 0, false, false, false, false)
		}
		return input.OutcomeHandled
	case input.SurfaceFocus:
		s.residency.SetFocused(true, now)
		s.applyResidency(now)
	case input.SurfaceBlur:
		s.lastPtrValid = false
		s.residency.SetFocused(false, now)
		s.applyResidency(now)
	case input.SurfaceHidden:
		s.residency.SetHidden(true, now)
		s.applyResidency(now)
	case input.SurfaceShown:
		s.residency.SetHidden(false, now)
		s.applyResidency(now)
	case input.SurfaceLowMemory:
		s.residency.SetLowMemory(true, now)
		s.applyResidency(now)
	case input.AccessibilityOn, input.AccessibilityOff:
		on := ev.Kind == input.AccessibilityOn
		s.accessActive.Store(on)
		s.env.AccessibilityOn = on
		envCopy := s.env
		s.envPtr.Store(&envCopy)
		if s.onEnvHook != nil {
			s.onEnvHook(s.env, input.EnvAccessibility)
		}
		if wantInput {
			s.recordProbeInput(ev, evStart, input.OutcomeHandled, 0, false, false, false, false)
		}
		return input.OutcomeHandled
	case input.KeyPressed:
		s.pushEvent(Event{Kind: EventKindInput, Input: ev})
		out := input.OutcomeHandled
		if s.textInput.Active && keyMayProduceTextInput(ev) {
			out = input.OutcomeTextInput
		}
		if wantInput {
			s.recordProbeInput(ev, evStart, out, 0, false, false, false, true)
		}
		return out
	case input.KeyReleased, input.ModifiersChanged, input.RawKeyPressed, input.RawKeyReleased,
		input.TextInput, input.TextComposition, input.AccessAction, input.SurfaceCommand, input.SurfaceCommandEnabled,
		input.PointerZoom, input.TouchDown, input.TouchMove, input.TouchUp, input.TouchCancel:
		s.pushEvent(Event{Kind: EventKindInput, Input: ev})
	case input.FileDragOver, input.FileDragLeave, input.FileDrop, input.DataDragOver, input.DataDragLeave, input.DataDrop:
		out := s.handleDragEventL1(ev)
		if wantInput {
			s.recordProbeInput(ev, evStart, out, 0, false, false, false, true)
		}
		return out
	case input.PointerScroll:
		if ev.X == ev.X && ev.Y == ev.Y {
			s.lastPtrX, s.lastPtrY, s.lastPtrValid = ev.X, ev.Y, true
		}
		vp := geom.RectF{W: float64(s.width), H: float64(s.height)}
		res := s.router.Handle(ev, s.hitIdx, s.workScene.Transforms, s.workScene.Clips, vp)
		if res.ScrollHandled {
			if chY := ChannelID(res.ScrollChY); chY.Valid() && (ev.DY != 0 || ev.ScrollPhase != input.ScrollPhaseNone) {
				s.cmds.push(chanCmd{op: cmdApplyWheel, id: chY, val: float32(ev.DY), precise: ev.Precise, phase: ev.ScrollPhase})
			}
			if chX := ChannelID(res.ScrollChX); chX.Valid() && (ev.DX != 0 || ev.ScrollPhase != input.ScrollPhaseNone) {
				s.cmds.push(chanCmd{op: cmdApplyWheel, id: chX, val: float32(ev.DX), precise: ev.Precise, phase: ev.ScrollPhase})
			}
			s.noteScrollFrame(now, ev.ScrollPhase)
			if wantInput {
				s.recordProbeInput(ev, evStart, input.OutcomeHandled, res.ScrollTarget, false, false, false, false)
			}
			return input.OutcomeHandled
		}
		if res.NeedsL2 {
			s.noteScrollFrame(now, ev.ScrollPhase)
			s.pushEvent(Event{Kind: EventKindScroll, NodeID: res.ScrollTarget, NodeGen: res.ScrollGen, Input: ev, RouterRes: res})
			if wantInput {
				s.recordProbeInput(ev, evStart, input.OutcomeHandled, res.ScrollTarget, false, false, false, true)
			}
			return input.OutcomeHandled
		}
	}

	switch ev.Kind {
	case input.PointerMove, input.PointerDown, input.PointerUp, input.PointerCancel, input.PointerLeave, input.PointerLookUp:
		if ev.Kind == input.PointerLeave {
			s.lastPtrValid = false
		} else if ev.Kind != input.PointerCancel && ev.X == ev.X && ev.Y == ev.Y {
			s.lastPtrX, s.lastPtrY, s.lastPtrValid = ev.X, ev.Y, true
		}
		vp := geom.RectF{W: float64(s.width), H: float64(s.height)}
		res := s.router.Handle(ev, s.hitIdx, s.workScene.Transforms, s.workScene.Clips, vp)
		if s.curSnap != nil && res.HoverChanged {
			s.hoverChainTmp = s.router.HoveredChain(s.hoverChainTmp[:0])
			if s.bank.SetHoverChain(s.curSnap, s.hoverChainTmp) {
				s.dirtyRender = true
				s.wake()
			}
		}
		if res.CursorChanged {
			s.SetCursor(res.Cursor)
		}
		internalDrag := s.internalDragActive.Load() && (ev.Kind == input.PointerMove || ev.Kind == input.PointerUp)
		attachDropHits := (internalDrag || res.DragExceeded || (ev.Buttons&1 != 0 && len(s.dropTargetByNode) > 0)) &&
			(ev.Kind == input.PointerMove || ev.Kind == input.PointerUp)
		if res.ClickedNode != 0 || res.PressChanged || res.DismissedModal != 0 || res.NeedsL2 || internalDrag || res.DragExceeded || ev.Kind == input.PointerDown || ev.Kind == input.PointerUp {
			kind, nid, ngen := EventKindInput, res.Hit.NodeID, res.Hit.Gen
			if res.ClickedNode != 0 {
				kind, nid, ngen = EventKindClick, res.ClickedNode, res.ClickedGen
			} else if res.DismissedModal != 0 {
				kind, nid, ngen = EventKindModalDismiss, res.DismissedModal, 0
			}
			outEv := Event{Kind: kind, NodeID: nid, NodeGen: ngen, Input: ev, RouterRes: res}
			if attachDropHits {
				var hitsTmp [4]DropHit
				hits := s.HitDropTargets(ev.X, ev.Y, nil, true, hitsTmp[:0])
				outEv.DropHitCount = uint8(min(len(hits), len(outEv.DropHits)))
				copy(outEv.DropHits[:], hits[:outEv.DropHitCount])
			}
			s.pushEvent(outEv)
		}
		if res.HasHit || res.HoverChanged || res.PressChanged || res.FocusChanged || res.CursorChanged || res.NeedsL2 || res.ClickedNode != 0 || internalDrag || res.DragExceeded {
			if wantInput {
				s.recordProbeInput(ev, evStart, input.OutcomeHandled, res.Hit.NodeID, res.HoverChanged, res.PressChanged, res.FocusChanged, res.NeedsL2)
			}
			return input.OutcomeHandled
		}
		if wantInput {
			s.recordProbeInput(ev, evStart, input.OutcomeIgnored, res.Hit.NodeID, res.HoverChanged, res.PressChanged, res.FocusChanged, res.NeedsL2)
		}
	}
	return input.OutcomeIgnored
}

func (s *Surface) syncMotionHint(animating bool) {
	s.motionActive.Store(animating)
	s.pacerMu.Lock()
	s.pacer.SetMotionActive(animating)
	s.pacerMu.Unlock()
	if s.renderer != nil && s.lastMotionHint != animating {
		s.lastMotionHint = animating
		if mh, ok := s.renderer.(gpu.MotionHint); ok {
			mh.SetMotionActive(animating)
		}
	}
}

func (s *Surface) noteScrollFrame(now time.Duration, phase input.ScrollPhase) {
	active := phase != input.ScrollPhaseEnded && phase != input.ScrollPhaseCancelled
	s.pacerMu.Lock()
	s.pacer.NoteScrollGesture(now, active)
	if now > s.lastPacerNow {
		s.lastPacerNow = now
	}
	scrollActive := s.pacer.ScrollGestureActive(now)
	u := s.pacer.Request(now)
	s.pacerMu.Unlock()
	s.dirtyRender = true
	s.syncMotionHint(s.motionActive.Load() || scrollActive)
	s.requestFrameOnMain(u)
}

func (s *Surface) pacerNowLocked() time.Duration {
	now := s.lastPacerNow
	if s.hasClockZero {
		if wall := time.Since(s.clockZero); wall > now {
			now = wall
		}
	}
	return now
}

func (s *Surface) requestUrgency() input.FrameUrgency {
	s.pacerMu.Lock()
	u := s.pacer.Request(s.pacerNowLocked())
	s.pacerMu.Unlock()
	return u
}

func (s *Surface) requestDiscreteUrgency() input.FrameUrgency {
	s.pacerMu.Lock()
	u := s.pacer.RequestDiscrete(s.pacerNowLocked())
	s.pacerMu.Unlock()
	return u
}

func (s *Surface) requestFrameOnMain(urgency input.FrameUrgency) {
	if s.wakeFn != nil {
		s.wakeFn()
		return
	}
	if s.conn != nil && s.conn.Surface != nil {
		s.conn.Surface.RequestFrame(urgency)
	}
}

func (s *Surface) requestMotionFrame(urgency input.FrameUrgency, immediate bool) {
	if s.wakeFn != nil {
		if immediate {
			s.wakeFn()
		}
		return
	}
	if s.conn != nil && s.conn.Surface != nil {
		s.conn.Surface.RequestFrame(urgency)
	}
}

// ReadyForPacedFrame reports whether the renderer swapchain can accept a paced frame without blocking.
func (s *Surface) ReadyForPacedFrame() bool {
	if s == nil || s.renderer == nil || !s.hasConn.Load() {
		return true
	}
	if !s.dirtyRender && !s.forceRender && !s.motionActive.Load() && !s.bank.HasPendingChanges() {
		return true
	}
	if fw, ok := s.renderer.(gpu.FrameWaiter); ok {
		return fw.Ready(s.wakeDrawableFn)
	}
	return true
}

// StepFrame executes one L1 frame tick, skipping all GPU work when completely idle.
func (s *Surface) StepFrame(dt, now time.Duration) (rendered bool, err error) {
	rec := probe.Default()
	probeOn := rec != nil && rec.Enabled()
	stepWallStart := time.Now()
	var frameStart time.Time
	var animDur, compileDur, renderDur, presentDur, accessDur time.Duration
	if probeOn {
		frameStart = stepWallStart
	}

	cmdChanged := s.drainCmds()
	hadCommits := s.hasCommitted
	s.hasCommitted = false
	var animStart time.Time
	if probeOn {
		animStart = time.Now()
	}
	stepDT := dt
	if s.motionPaused {
		if s.motionStepPending > 0 {
			stepDT = s.motionStepPending
			s.motionStepPending = 0
		} else {
			stepDT = 0
		}
	} else if s.motionScale > 0 && s.motionScale != 1 {
		stepDT = time.Duration(float64(dt) * s.motionScale)
	}
	animating := s.bank.StepAll(stepDT, s.reducedMotion)
	if s.motionPaused {
		animating = false
	}
	s.settledChans = s.bank.TakeSettledChannels(s.settledChans[:0])
	for _, ch := range s.settledChans {
		s.pushEvent(Event{Kind: EventKindChannelSettled, Channel: ch})
	}
	s.pacerMu.Lock()
	if now > s.lastPacerNow {
		s.lastPacerNow = now
	}
	scrollActive := s.pacer.ScrollGestureActive(now)
	s.pacerMu.Unlock()
	l2FollowUp := s.nextFrameFollowUp
	s.nextFrameFollowUp = false
	motionHint := animating || scrollActive || l2FollowUp
	bankChanged := s.bank.HasPendingChanges()
	mutated, damage := s.bank.ApplyToScene(s.curSnap, &s.workScene, &s.dirty)
	xfMutated := s.bank.AnyXFMutated()
	if probeOn {
		animDur = time.Since(animStart)
	}
	if hadCommits {
		s.store.FlushLocalDamage(&s.workScene, &s.dirty)
	}
	if (hadCommits || xfMutated) && s.lastPtrValid && s.curSnap != nil {
		vp := geom.RectF{W: float64(s.width), H: float64(s.height)}
		hres := s.router.RefreshHover(s.lastPtrX, s.lastPtrY, s.hitIdx, s.workScene.Transforms, s.workScene.Clips, vp)
		if hres.HoverChanged {
			s.hoverChainTmp = s.router.HoveredChain(s.hoverChainTmp[:0])
			if s.bank.SetHoverChain(s.curSnap, s.hoverChainTmp) {
				s.dirtyRender = true
				anim2 := s.bank.StepAll(0, s.reducedMotion)
				mut2, dmg2 := s.bank.ApplyToScene(s.curSnap, &s.workScene, &s.dirty)
				xfMutated = xfMutated || s.bank.AnyXFMutated()
				if !s.motionPaused {
					animating = animating || anim2
				}
				motionHint = animating || scrollActive || l2FollowUp
				mutated += mut2
				if dmg2.W > 0 && dmg2.H > 0 {
					damage = dmg2
				}
				bankChanged = bankChanged || s.bank.HasPendingChanges()
			}
		}
		if hres.CursorChanged {
			s.SetCursor(hres.Cursor)
		}
	}
	if hadCommits || xfMutated {
		s.accessBoundsDirty = true
	}

	if !s.dirtyRender && !cmdChanged && !bankChanged && mutated == 0 && damage.W <= 0 && !s.forceRender {
		s.dirtyAccum = false
		s.IdleSkips++
		hasPendingCmds := s.cmds.seq.Load() > s.cmdsDrained.Load()
		s.syncMotionHint(motionHint)
		if animating || l2FollowUp || hasPendingCmds {
			s.requestMotionFrame(input.FramePaced, l2FollowUp || hasPendingCmds || s.bank.HasImmediateMotion())
		} else {
			if s.pendingAccessFlush || !s.accessActive.Load() {
				s.syncAccess(now, false)
			}
			s.applyResidency(now)
		}
		s.bank.RetireFrame()
		s.recycleRetiredChannelIDs()
		return false, nil
	}

	s.pacerMu.Lock()
	s.pacer.BeginFrame(now, 0)
	s.pacerMu.Unlock()
	s.syncMotionHint(motionHint)
	s.dirtyRender, s.forceRender = false, false

	if s.renderer != nil && s.curSnap != nil {
		if s.hasConn.Load() {
			if !s.firstPresented && !s.layoutMatchesSurface() {
				s.dirtyRender = true
				s.requestFrameOnMain(s.requestUrgency())
				s.pacerMu.Lock()
				s.pacer.EndFrame(now + time.Since(stepWallStart))
				s.pacerMu.Unlock()
				s.bank.RetireFrame()
				s.recycleRetiredChannelIDs()
				return false, nil
			}
		}
		compileDur, renderDur, presentDur, err = s.renderCurrentTimed(probeOn)
		if errors.Is(err, gpu.ErrFrameSkipped) {
			s.dirtyRender = true
		} else {
			s.dirtyAccum = false
		}
	} else {
		s.dirtyAccum = false
	}
	s.FramesRendered++
	s.pacerMu.Lock()
	s.pacer.EndFrame(now + time.Since(stepWallStart))
	refreshP := s.pacer.RefreshPeriod()
	s.pacerMu.Unlock()
	s.bank.RetireFrame()
	s.recycleRetiredChannelIDs()
	var accessStart time.Time
	if probeOn {
		accessStart = time.Now()
	}
	s.syncPlatformAndViewports(now, motionHint)
	if probeOn {
		accessDur = time.Since(accessStart)
		s.recordProbeStepFrame(now, frameStart, animDur, compileDur, renderDur, presentDur, accessDur, cmdChanged, bankChanged, mutated, damage)
	}
	hasPendingCmds := s.cmds.seq.Load() > s.cmdsDrained.Load()
	if animating || l2FollowUp || hasPendingCmds || s.dirtyRender || s.bank.HasPendingChanges() || errors.Is(err, gpu.ErrFrameSkipped) {
		var u input.FrameUrgency
		if animating || l2FollowUp {
			s.pacerMu.Lock()
			_ = s.pacer.JITStart(now, now+refreshP)
			s.pacerMu.Unlock()
			u = input.FramePaced
		} else {
			u = s.requestUrgency()
		}
		s.requestMotionFrame(u, l2FollowUp || hasPendingCmds || s.dirtyRender || s.bank.HasPendingChanges() || errors.Is(err, gpu.ErrFrameSkipped) || s.bank.HasImmediateMotion())
	}
	return true, err
}

func (s *Surface) layoutMatchesSurface() bool {
	if s.curSnap == nil {
		return false
	}
	if s.workScene.LayoutWidth <= 0 || s.workScene.LayoutHeight <= 0 {
		return true
	}
	return math.Abs(float64(s.workScene.LayoutWidth-s.width)) <= 1 &&
		math.Abs(float64(s.workScene.LayoutHeight-s.height)) <= 1 &&
		math.Abs(float64(s.workScene.Scale-s.scale)) <= 0.01
}

// ResolveAnchor projects nodeID's layout anchor through live L1 transforms into surface DIPs.
func (s *Surface) ResolveAnchor(nodeID uint64) (geom.RectF, bool) {
	if s == nil || nodeID == 0 {
		return geom.RectF{}, false
	}
	anchors := s.workScene.Anchors
	xfs := s.workScene.Transforms
	if idx, ok := s.anchorIdx[nodeID]; ok && idx < len(anchors) && anchors[idx].NodeID == nodeID {
		a := anchors[idx]
		if a.Visible && int(a.XFIdx) < len(xfs) {
			return scene.ProjectRectH(xfs[a.XFIdx], a.LocalRect)
		}
		return geom.RectF{}, false
	}
	for _, a := range anchors {
		if a.NodeID == nodeID {
			if a.Visible && int(a.XFIdx) < len(xfs) {
				return scene.ProjectRectH(xfs[a.XFIdx], a.LocalRect)
			}
			return geom.RectF{}, false
		}
	}
	return geom.RectF{}, false
}

// ResolveNodeBoundsSync returns nodeID's live L1-transformed surface bounds for synchronous L1/L2 callers.
func (s *Surface) ResolveNodeBoundsSync(nodeID uint64, gen uint32) (geom.RectF, bool) {
	if s == nil || nodeID == 0 {
		return geom.RectF{}, false
	}
	if r, ok := s.ResolveAnchor(nodeID); ok {
		return r, true
	}
	xfs := s.workScene.Transforms
	applySizeBind := func(r geom.RectF) (geom.RectF, uint16, bool) {
		var xf uint16
		var matched bool
		if s.curSnap != nil {
			for i := range s.curSnap.ChannelBinds {
				cb := &s.curSnap.ChannelBinds[i]
				if cb.TargetKind == TargetRectSize && cb.NodeID == nodeID && cb.NodeGen == gen && int(cb.ItemSlot) < len(s.workScene.Items) {
					it := &s.workScene.Items[cb.ItemSlot]
					r.W = float64(max(it.Geom[2]-cb.FromScalar[0], 0))
					r.H = float64(max(it.Geom[3]-cb.FromScalar[1], 0))
					xf, _ = scene.UnpackXFFlags(it.XFFlags)
					matched = true
					break
				}
			}
		}
		return r, xf, matched
	}
	if s.hitIdx != nil {
		if reg, ok := s.hitIdx.Lookup(nodeID, gen); ok {
			b, _, _ := applySizeBind(reg.Bounds)
			if int(reg.XFIdx) < len(xfs) {
				if pr, okP := scene.ProjectRectH(xfs[reg.XFIdx], b); okP {
					return pr, true
				}
			}
			return b, true
		}
	}
	if s.access != nil {
		if g, ok := s.access.LookupGeo(nodeID); ok {
			b, _, _ := applySizeBind(g.Local)
			if int(g.XFIdx) < len(xfs) {
				if pr, okP := scene.ProjectRectH(xfs[g.XFIdx], b); okP {
					return pr, true
				}
			}
			return b, true
		}
	}
	if s.curSnap != nil {
		for i := range s.curSnap.ChannelBinds {
			cb := &s.curSnap.ChannelBinds[i]
			if cb.TargetKind == TargetRectSize && cb.NodeID == nodeID && cb.NodeGen == gen && int(cb.ItemSlot) < len(s.workScene.Items) {
				it := &s.workScene.Items[cb.ItemSlot]
				b := geom.RectF{
					X: cb.Bounds.X, Y: cb.Bounds.Y,
					W: float64(max(it.Geom[2]-cb.FromScalar[0], 0)),
					H: float64(max(it.Geom[3]-cb.FromScalar[1], 0)),
				}
				xf, _ := scene.UnpackXFFlags(it.XFFlags)
				if int(xf) < len(xfs) {
					if pr, okP := scene.ProjectRectH(xfs[xf], b); okP {
						return pr, true
					}
				}
				return b, true
			}
		}
	}
	return geom.RectF{}, false
}

func (s *Surface) DrainEvents(dst []Event) []Event {
	for tail := s.evTail.Load(); tail != s.evHead.Load(); tail++ {
		dst = append(dst, s.events[tail&eventRingMask])
		s.evTail.Store(tail + 1)
	}
	return dst
}

func (s *Surface) DrainViewportNeeds(dst []ViewportNeed) []ViewportNeed {
	for tail := s.vpTail.Load(); tail != s.vpHead.Load(); tail++ {
		dst = append(dst, s.vpRing[tail&viewportRingMask])
		s.vpTail.Store(tail + 1)
	}
	return dst
}

func (s *Surface) drainCmds() bool {
	var drainedSeq uint64
	s.cmdScratch, drainedSeq = s.cmds.drainInto(s.cmdScratch)
	if len(s.cmdScratch) == 0 {
		if drainedSeq > s.cmdsDrained.Load() {
			s.cmdsDrained.Store(drainedSeq)
		}
		return false
	}
	changed := false
	for _, cmd := range s.cmdScratch {
		switch cmd.op {
		case cmdCreate:
			s.bank.EnsureSlot(cmd.id, cmd.kind, cmd.val)
		case cmdSet:
			changed = s.bank.Set(cmd.id, cmd.val) || changed
		case cmdAnimate:
			changed = s.bank.Animate(cmd.id, cmd.val, cmd.spec) || changed
		case cmdRelease:
			s.bank.Release(cmd.id)
		case cmdSetExpr:
			changed = s.bank.SetExpr(cmd.id, cmd.exprOp, cmd.argA, cmd.argB, cmd.argT, cmd.val, cmd.valB) || changed
		case cmdConfigScroll:
			changed = s.bank.ConfigureScroll(cmd.id, cmd.scrollSpec) || changed
		case cmdApplyWheel:
			changed = s.bank.ApplyWheel(cmd.id, cmd.val, cmd.precise, cmd.phase) || changed
		case cmdSetNotifySettle:
			s.bank.SetNotifySettle(cmd.id, cmd.precise)
		}
	}
	clear(s.cmdScratch)
	s.cmdScratch = s.cmdScratch[:0]
	s.cmdsDrained.Store(drainedSeq)
	return changed
}

// CommitDirtyRects resolves accumulated frame damage for bufferAge using Surface's DirtyGrid.
func (s *Surface) CommitDirtyRects(bufferAge uint32, dst []geom.RectF) (rects []geom.RectF, areaFrac float32, full bool) {
	s.store.FlushLocalDamage(&s.workScene, &s.dirty)
	return s.dirty.CommitAndResolve(bufferAge, dst)
}

func (s *Surface) renderCurrentTimed(measure bool) (compileDur, renderDur, presentDur time.Duration, err error) {
	age := s.renderer.BufferAge()
	rects, areaFrac, full := s.dirty.Resolve(age, s.dirtyRects[:0])
	s.dirtyRects = rects
	if s.dev != nil {
		s.dev.mu.Lock()
		s.dev.lastAreaFrac = areaFrac
		s.dev.mu.Unlock()
	}
	s.workScene.DirtyRects = append(s.workScene.DirtyRects[:0], rects...)
	cull := SelectSceneCullMode(s.renderer.Caps(), &s.workScene, areaFrac, full)
	vp := geom.RectF{W: float64(s.width), H: float64(s.height)}
	var t0 time.Time
	if measure {
		t0 = time.Now()
	}
	s.rdg.Compile(&s.workScene, s.renderer.Caps(), cull, vp, &s.plan)
	if measure {
		compileDur = time.Since(t0)
		t0 = time.Now()
	}

	res := s.ResolvedResources()
	if devR, ok := s.renderer.(interface{ SetDevItemToNode([]uint64) }); ok && s.curSnap != nil {
		devR.SetDevItemToNode(s.curSnap.DevItemToNode)
	}
	stats, err := s.renderer.Render(&s.workScene, &s.plan, res)
	if err != nil {
		if errors.Is(err, ErrDeviceLost) {
			s.DeviceLostCount++
			s.workScene.Patches = s.workScene.Patches[:0]
			s.dirty.MarkFull()
			s.workScene.DirtyRects = s.workScene.DirtyRects[:0]
			s.rdg.Compile(&s.workScene, s.renderer.Caps(), scene.CullGPU, vp, &s.plan)
			stats, err = s.renderer.Render(&s.workScene, &s.plan, res)
		}
		if err != nil {
			return compileDur, renderDur, presentDur, err
		}
	}
	if measure {
		renderDur = time.Since(t0)
		t0 = time.Now()
	}
	s.dirty.Commit()
	s.LastStats = stats
	s.renderer.Present()
	if measure {
		presentDur = time.Since(t0)
	}
	if !s.firstPresented {
		s.firstPresented = true
		if s.conn != nil && s.conn.Ready != nil {
			s.conn.Ready()
		}
	}
	return compileDur, renderDur, presentDur, nil
}

func (s *Surface) syncPlatformAndViewports(now time.Duration, scrollOrMotion bool) {
	if s.curSnap != nil {
		s.vpNeeds = s.bank.ViewportNeeds(s.curSnap, s.vpNeeds[:0])
		for _, n := range s.vpNeeds {
			s.pushViewportNeed(n)
		}
	}
	if s.conn == nil {
		return
	}
	if s.conn.SyncCompositor != nil && len(s.workScene.CompositorLayers) > 0 {
		s.conn.SyncCompositor(s.workScene.CompositorLayers)
	}
	if s.conn.SyncOverlays != nil && s.curSnap != nil && len(s.curSnap.DriverOverlays) > 0 {
		s.conn.SyncOverlays(s.curSnap.DriverOverlays)
	}
	s.syncAccess(now, scrollOrMotion)
}

func (s *Surface) syncAccess(now time.Duration, scrollOrMotion bool) {
	if s.conn == nil || s.conn.Surface == nil {
		return
	}
	const accessThrottleInterval = 100 * time.Millisecond
	active := s.accessActive.Load()
	if !active {
		s.hasAccessFlushed = false
		s.pendingAccessFlush = false
		s.access.flush(false, s.conn.Surface)
		return
	}
	if scrollOrMotion && s.hasAccessFlushed && now-s.lastAccessFlush < accessThrottleInterval {
		s.pendingAccessFlush = true
		return
	}
	s.refreshAccessBounds()
	s.access.flush(true, s.conn.Surface)
	s.hasAccessFlushed = true
	s.pendingAccessFlush = false
	s.lastAccessFlush = now
}

func (s *Surface) applyResidency(now time.Duration) {
	if s.renderer == nil {
		return
	}
	if tier, _, changed := s.residency.Eval(now); changed {
		s.renderer.SetResidency(tier)
	}
}
func (s *Surface) pushEvent(ev Event) {
	if s.onEvent != nil {
		s.onEvent(ev)
	}
	if head := s.evHead.Load(); head-s.evTail.Load() < eventRingSize {
		s.events[head&eventRingMask] = ev
		s.evHead.Store(head + 1)
	}
}
func (s *Surface) pushViewportNeed(vp ViewportNeed) {
	if s.onViewportNeed != nil {
		s.onViewportNeed(vp)
	}
	if head := s.vpHead.Load(); head-s.vpTail.Load() < viewportRingSize {
		s.vpRing[head&viewportRingMask] = vp
		s.vpHead.Store(head + 1)
	}
}

func (s *Surface) popFreeChannelID() ChannelID {
	for {
		pos := s.freeTail.Load()
		slot := &s.freeIDs[pos&freeIDRingMask]
		seq := slot.seq.Load()
		diff := int64(seq) - int64(pos+1)
		if diff == 0 {
			if s.freeTail.CompareAndSwap(pos, pos+1) {
				id := ChannelID(slot.id.Load())
				slot.seq.Store(pos + freeIDRingSize)
				return id
			}
		} else if diff < 0 {
			return 0
		} else {
			runtime.Gosched()
		}
	}
}

func (s *Surface) pushFreeChannelID(id ChannelID) bool {
	for {
		pos := s.freeHead.Load()
		slot := &s.freeIDs[pos&freeIDRingMask]
		seq := slot.seq.Load()
		diff := int64(seq) - int64(pos)
		if diff == 0 {
			if s.freeHead.CompareAndSwap(pos, pos+1) {
				slot.id.Store(uint32(id))
				slot.seq.Store(pos + 1)
				return true
			}
		} else if diff < 0 {
			return false
		} else {
			runtime.Gosched()
		}
	}
}

func (s *Surface) recycleRetiredChannelIDs() {
	s.retiredID = s.bank.TakeRetiredChannels(s.retiredID[:0])
	for _, id := range s.retiredID {
		if !s.pushFreeChannelID(id) {
			break
		}
	}
}

func (s *Surface) wake() {
	s.wakeWithUrgency(false)
}

func (s *Surface) wakeWithUrgency(discrete bool) {
	if s.inStepFrame.Load() {
		return
	}
	if s.wakeFn != nil {
		s.wakeFn()
		return
	}
	conn := s.connPtr.Load()
	if conn == nil || conn.Surface == nil {
		return
	}
	if discrete {
		s.wakeDiscrete.Store(true)
	}
	if conn.Post != nil {
		if s.wakePosted.CompareAndSwap(false, true) {
			conn.Post(s.postWakeFn)
		}
		return
	}
	u := s.requestUrgency()
	if s.wakeDiscrete.Swap(false) {
		u = s.requestDiscreteUrgency()
	}
	conn.Surface.RequestFrame(u)
}

func keyMayProduceTextInput(ev input.SurfaceEvent) bool {
	if ev.Text != "" {
		return true
	}
	if ev.Mods&(input.ModCtrl|input.ModSuper) != 0 {
		return false
	}
	switch ev.Key {
	case input.KeyUnknown, input.KeySpace, input.KeyMinus, input.KeyEqual, input.KeyComma, input.KeyPeriod,
		input.KeySlash, input.KeySemicolon, input.KeyQuote, input.KeyBracketLeft, input.KeyBracketRight, input.KeyBackslash, input.KeyBackquote:
		return true
	}
	return (ev.Key >= input.Key0 && ev.Key <= input.Key9) || (ev.Key >= input.KeyA && ev.Key <= input.KeyZ)
}

func (s *Surface) rebuildDropTargets(targets []DropTargetDesc) {
	if len(targets) == 0 {
		if s.dropTargetByNode != nil {
			clear(s.dropTargetByNode)
		}
		return
	}
	if s.dropTargetByNode == nil {
		s.dropTargetByNode = make(map[uint64]DropTargetDesc, max(len(targets), 8))
	} else {
		clear(s.dropTargetByNode)
	}
	for _, dt := range targets {
		if dt.NodeID != 0 {
			s.dropTargetByNode[dt.NodeID] = dt
		}
	}
}

// SetInternalDragActive informs L1 whether an internal L2 pointer drag is in progress
// so PointerMove/PointerUp events carry L1-resolved DropHits without extra L2 queries.
func (s *Surface) SetInternalDragActive(active bool) {
	if s != nil {
		s.internalDragActive.Store(active)
	}
}

// ProjectNodeRect transforms node-local bounds through live L1 transforms into surface DIPs.
func (s *Surface) ProjectNodeRect(nodeID uint64, gen uint32, local geom.RectF) (geom.RectF, bool) {
	if s == nil || nodeID == 0 {
		return geom.RectF{}, false
	}
	xfs := s.workScene.Transforms
	if s.hitIdx != nil {
		if reg, ok := s.hitIdx.Lookup(nodeID, gen); ok {
			xfLocal := geom.RectF{X: reg.Bounds.X + local.X, Y: reg.Bounds.Y + local.Y, W: local.W, H: local.H}
			if int(reg.XFIdx) < len(xfs) {
				if pr, okP := scene.ProjectRectH(xfs[reg.XFIdx], xfLocal); okP {
					return pr, true
				}
			}
			return xfLocal, true
		}
	}
	if s.access != nil {
		if g, ok := s.access.LookupGeo(nodeID); ok {
			xfLocal := geom.RectF{X: g.Local.X + local.X, Y: g.Local.Y + local.Y, W: local.W, H: local.H}
			if int(g.XFIdx) < len(xfs) {
				if pr, okP := scene.ProjectRectH(xfs[g.XFIdx], xfLocal); okP {
					return pr, true
				}
			}
			return xfLocal, true
		}
	}
	return geom.RectF{}, false
}

// WorldToLocalNode maps surface coordinates into nodeID's local coordinate space using live L1 transforms.
func (s *Surface) WorldToLocalNode(nodeID uint64, wx, wy float64) (float64, float64, bool) {
	if s == nil || nodeID == 0 || s.hitIdx == nil || wx != wx || wy != wy {
		return 0, 0, false
	}
	return s.hitIdx.WorldToLocal(nodeID, wx, wy, s.workScene.Transforms)
}

func dropTargetAccepts(desc DropTargetDesc, formats []transfer.Format, isLocal bool) bool {
	if len(desc.AcceptFormats) == 0 {
		return isLocal || len(formats) > 0
	}
	if len(formats) == 0 {
		return isLocal
	}
	_, ok := transfer.PreferredFormat(formats, desc.AcceptFormats...)
	return ok
}

// QueryDropTargets queries matching drop targets at (wx, wy) in front-to-back hit order.
func (s *Surface) QueryDropTargets(wx, wy float64, formats []transfer.Format, isLocal bool, dst []DropHit) []DropHit {
	return s.HitDropTargets(wx, wy, formats, isLocal, dst)
}

// HitDropTargets queries live L1 hit geometry at (wx, wy) and returns matching DropHits front-to-back.
func (s *Surface) HitDropTargets(wx, wy float64, formats []transfer.Format, isLocal bool, dst []DropHit) []DropHit {
	out := dst[:0]
	if s == nil || s.hitIdx == nil || len(s.dropTargetByNode) == 0 {
		return out
	}
	vp := geom.RectF{W: float64(s.width), H: float64(s.height)}
	s.dropTargetHitsBuf = s.router.QueryHits(s.hitIdx, s.workScene.Transforms, s.workScene.Clips, vp, wx, wy, false, s.dropTargetHitsBuf[:0])
	for _, h := range s.dropTargetHitsBuf {
		desc, ok := s.dropTargetByNode[h.NodeID]
		if !ok {
			if h.Flags&hit.FlagOpaque != 0 && h.ZOrder > 0 {
				break
			}
			continue
		}
		if !dropTargetAccepts(desc, formats, isLocal) {
			continue
		}
		lx, ly, okL := s.hitIdx.WorldToLocal(h.NodeID, wx, wy, s.workScene.Transforms)
		if !okL {
			lx, ly = wx-h.Bounds.X, wy-h.Bounds.Y
		}
		out = append(out, DropHit{
			NodeID: h.NodeID,
			Gen:    desc.Gen,
			LocalX: float32(lx),
			LocalY: float32(ly),
		})
	}
	return out
}

func (s *Surface) handleDragEventL1(ev input.SurfaceEvent) input.EventOutcome {
	if ev.Kind == input.DataDragLeave || ev.Kind == input.FileDragLeave {
		s.pushEvent(Event{Kind: EventKindInput, Input: ev})
		return input.OutcomeHandled
	}

	var formats []transfer.Format
	var offered transfer.Offer
	isLocal := false
	if ev.Kind == input.FileDragOver || ev.Kind == input.FileDrop {
		formats = []transfer.Format{transfer.FileList, transfer.URIList}
		if ev.Drag != nil {
			offered = ev.Drag.Offer
			isLocal = ev.Drag.Local != nil || ev.Drag.Session != ""
		}
	} else if ev.Drag != nil {
		offered = ev.Drag.Offer
		formats = offered.Formats
		if len(formats) == 0 {
			formats = ev.Drag.Formats
		}
		isLocal = ev.Drag.Local != nil || ev.Drag.Session != ""
	}

	var hitsTmp [4]DropHit
	hits := s.HitDropTargets(ev.X, ev.Y, formats, isLocal, hitsTmp[:0])
	outEv := Event{Kind: EventKindInput, Input: ev}
	outEv.DropHitCount = uint8(min(len(hits), len(outEv.DropHits)))
	copy(outEv.DropHits[:], hits[:outEv.DropHitCount])

	if len(hits) > 0 {
		desc := s.dropTargetByNode[hits[0].NodeID]
		srcOps := offered.Operations.Allowed()
		op := transfer.Negotiate(srcOps, transfer.None, offered.Suggested)
		if ev.Drag != nil {
			ev.Drag.Resolved = true
			ev.Drag.Operation = op
			if len(desc.AcceptFormats) == 0 {
				ev.Drag.Formats = offered.Formats
			} else if len(offered.Formats) > 0 {
				var matched []transfer.Format
				for _, want := range desc.AcceptFormats {
					for _, have := range offered.Formats {
						if want == have {
							matched = append(matched, want)
							break
						}
					}
				}
				ev.Drag.Formats = matched
			}
		}
		s.pushEvent(outEv)
		return input.OutcomeHandled
	}

	if ev.Drag != nil {
		ev.Drag.Resolved = true
		ev.Drag.Operation = transfer.None
		ev.Drag.Formats = nil
	}
	s.pushEvent(outEv)
	return input.OutcomeIgnored
}
