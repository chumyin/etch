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

type nodeReadGeo struct {
	hitGen    uint32
	hitXF     uint16
	hitBounds geom.RectF
	hasHit    bool
	accXF     uint16
	accBounds geom.RectF
	hasAcc    bool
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
	commitMu     sync.Mutex
	commitQ      []*CommitBatch
	commitHead   int
	commitCount  int
	commitPend   atomic.Bool
	pendingBats  []*CommitBatch
	consumedBats []*CommitBatch
	batchPool    [4]atomic.Pointer[CommitBatch]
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

	readMu   sync.RWMutex
	readXFs  []scene.TransformGPU
	readGeos map[uint64]nodeReadGeo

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
	wakePosted     atomic.Bool
	wakeDiscrete   atomic.Bool
	frameNowPosted atomic.Bool
	lastMotionHint bool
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
	reducedMotion                            bool
	resizeGraceUntil                         time.Time
	lastAccessFlush                          time.Duration
	accessActive, hasConn, motionActive      atomic.Bool
	dirtyRender, forceRender, firstPresented bool
	hasAccessFlushed, pendingAccessFlush     bool
	accessBoundsDirty                        bool
	pendingReadGeosDiff                      bool

	FramesRendered  uint64
	IdleSkips       uint64
	DeviceLostCount uint64
	LastStats       gpu.FrameStats

	dev           *surfaceDevState
	hasAnchorSnap atomic.Bool
	anchorSnapMu  sync.RWMutex
	anchorSnapBuf []resolvedAnchor
	anchorSnapIdx map[uint64]int

	dropTargetByNode   map[uint64]DropTargetDesc
	readDropTargets    []DropTargetDesc
	dropTargetHitsBuf  []hit.Region
	internalDragActive atomic.Bool
	dragFeedbackNode   atomic.Uint64
	dragFeedbackOp     atomic.Uint32
}

type resolvedAnchor struct {
	nodeID uint64
	rect   geom.RectF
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
		commitQ: make([]*CommitBatch, 64),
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
func (s *Surface) HasPendingL2Signals() bool {
	return s.evHead.Load() != s.evTail.Load() || s.vpHead.Load() != s.vpTail.Load()
}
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

// SetDefinitionFunc installs a test/offscreen hook for ShowDefinition.
func (s *Surface) SetDefinitionFunc(fn func(text string, x, y float64, family string, size float64, weight int, italic bool) bool) {
	if s != nil {
		s.defFn = fn
	}
}
func (s *Surface) SetReducedMotion(r bool) { s.reducedMotion = r }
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

// AcquireCommit returns a reusable CommitBatch retired by L1 (or allocates one if pool empty).
func (s *Surface) AcquireCommit() *CommitBatch {
	for i := range s.batchPool {
		if b := s.batchPool[i].Swap(nil); b != nil {
			b.Reset()
			return b
		}
	}
	return &CommitBatch{pooled: true}
}

func (s *Surface) recycleCommit(b *CommitBatch) {
	if b == nil || !b.pooled {
		return
	}
	for i := range s.batchPool {
		if s.batchPool[i].CompareAndSwap(nil, b) {
			return
		}
	}
}

// PublishCommit enqueues a newly built CommitBatch onto L1 losslessly in FIFO order.
func (s *Surface) PublishCommit(b *CommitBatch) {
	if b == nil {
		return
	}
	s.commitMu.Lock()
	if s.commitCount == len(s.commitQ) {
		newCap := max(len(s.commitQ)*2, 64)
		nq := make([]*CommitBatch, newCap)
		if s.commitCount > 0 {
			first := min(s.commitCount, len(s.commitQ)-s.commitHead)
			copy(nq, s.commitQ[s.commitHead:s.commitHead+first])
			if first < s.commitCount {
				copy(nq[first:], s.commitQ[:s.commitCount-first])
			}
		}
		s.commitQ = nq
		s.commitHead = 0
	}
	tail := (s.commitHead + s.commitCount) % len(s.commitQ)
	s.commitQ[tail] = b
	s.commitCount++
	s.commitPend.Store(true)
	s.commitMu.Unlock()
	s.wakeWithUrgency(true)
}

// DiscardCommit recycles an uncommitted batch back to the pool without publishing it.
func (s *Surface) DiscardCommit(b *CommitBatch) {
	if s == nil || b == nil {
		return
	}
	s.recycleCommit(b)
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
	if s.hasConn.Load() {
		s.resizeGraceUntil = time.Now().Add(3 * time.Millisecond)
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
		return s.handleDragEventL1(ev)
		if wantInput {
			s.recordProbeInput(ev, evStart, input.OutcomeHandled, 0, false, false, false, true)
		}
		return input.OutcomeHandled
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
	if !s.dirtyRender && !s.forceRender && !s.motionActive.Load() && !s.commitPend.Load() && !s.bank.HasPendingChanges() {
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
	s.consumeCommits()
	var animStart time.Time
	if probeOn {
		animStart = time.Now()
	}
	animating := s.bank.StepAll(dt, s.reducedMotion)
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
	motionHint := animating || scrollActive
	bankChanged := s.bank.HasPendingChanges()
	mutated, damage := s.bank.ApplyToScene(s.curSnap, &s.workScene, &s.dirty)
	xfMutated := s.bank.AnyXFMutated()
	if probeOn {
		animDur = time.Since(animStart)
	}
	hadCommits := len(s.consumedBats) > 0
	if hadCommits {
		for _, b := range s.consumedBats {
			s.store.MarkLocalDamage(b, &s.workScene, &s.dirty)
			s.recycleCommit(b)
		}
		clear(s.consumedBats)
		s.consumedBats = s.consumedBats[:0]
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
				animating = animating || anim2
				motionHint = animating || scrollActive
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
	s.publishAnchorSnap(hadCommits, xfMutated)

	if !s.dirtyRender && !cmdChanged && !bankChanged && mutated == 0 && damage.W <= 0 && !s.forceRender {
		if hadCommits || xfMutated || s.pendingReadGeosDiff {
			s.syncReadState(s.pendingReadGeosDiff)
			s.pendingReadGeosDiff = false
		}
		s.IdleSkips++
		s.syncMotionHint(motionHint)
		if animating {
			s.requestMotionFrame(input.FramePaced, s.bank.HasImmediateMotion())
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
				if hadCommits || xfMutated || s.pendingReadGeosDiff {
					s.syncReadState(s.pendingReadGeosDiff)
					s.pendingReadGeosDiff = false
				}
				s.dirtyRender = true
				s.requestFrameOnMain(s.requestUrgency())
				s.pacerMu.Lock()
				s.pacer.EndFrame(now + time.Since(stepWallStart))
				s.pacerMu.Unlock()
				s.bank.RetireFrame()
				s.recycleRetiredChannelIDs()
				return false, nil
			}
			if !s.resizeGraceUntil.IsZero() && !s.layoutMatchesSurface() && time.Now().Before(s.resizeGraceUntil) {
				if hadCommits || xfMutated || s.pendingReadGeosDiff {
					s.syncReadState(s.pendingReadGeosDiff)
					s.pendingReadGeosDiff = false
				}
				s.dirtyRender = true
				s.requestFrameOnMain(s.requestUrgency())
				s.pacerMu.Lock()
				s.pacer.EndFrame(now + time.Since(stepWallStart))
				s.pacerMu.Unlock()
				s.bank.RetireFrame()
				s.recycleRetiredChannelIDs()
				return false, nil
			}
			s.resizeGraceUntil = time.Time{}
		}
		compileDur, renderDur, presentDur, err = s.renderCurrentTimed(probeOn)
		if errors.Is(err, gpu.ErrFrameSkipped) {
			s.dirtyRender = true
		}
	}
	s.FramesRendered++
	s.pacerMu.Lock()
	s.pacer.EndFrame(now + time.Since(stepWallStart))
	refreshP := s.pacer.RefreshPeriod()
	s.pacerMu.Unlock()
	s.bank.RetireFrame()
	s.recycleRetiredChannelIDs()
	if hadCommits || xfMutated || s.pendingReadGeosDiff {
		s.syncReadState(s.pendingReadGeosDiff)
		s.pendingReadGeosDiff = false
	}
	var accessStart time.Time
	if probeOn {
		accessStart = time.Now()
	}
	s.syncPlatformAndViewports(now, motionHint)
	if probeOn {
		accessDur = time.Since(accessStart)
		s.recordProbeStepFrame(now, frameStart, animDur, compileDur, renderDur, presentDur, accessDur, cmdChanged, bankChanged, mutated, damage)
	}
	if animating || s.dirtyRender || s.bank.HasPendingChanges() || errors.Is(err, gpu.ErrFrameSkipped) {
		var u input.FrameUrgency
		if animating {
			s.pacerMu.Lock()
			_ = s.pacer.JITStart(now, now+refreshP)
			s.pacerMu.Unlock()
			u = input.FramePaced
		} else {
			u = s.requestUrgency()
		}
		s.requestMotionFrame(u, s.dirtyRender || s.bank.HasPendingChanges() || errors.Is(err, gpu.ErrFrameSkipped) || s.bank.HasImmediateMotion())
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

func (s *Surface) publishAnchorSnap(topologyChanged, xfMaybeChanged bool) {
	anchors := s.workScene.Anchors
	if len(anchors) == 0 {
		if s.hasAnchorSnap.Load() {
			s.anchorSnapMu.Lock()
			s.anchorSnapBuf = s.anchorSnapBuf[:0]
			clear(s.anchorSnapIdx)
			s.hasAnchorSnap.Store(false)
			s.anchorSnapMu.Unlock()
		}
		return
	}
	if !topologyChanged && s.hasAnchorSnap.Load() {
		if !xfMaybeChanged {
			return
		}
		anyAnchorXF := false
		for _, a := range anchors {
			if a.Visible && s.bank.XFWasMutated(a.XFIdx) {
				anyAnchorXF = true
				break
			}
		}
		if !anyAnchorXF {
			return
		}
	}
	xfs := s.workScene.Transforms
	s.anchorSnapMu.Lock()
	s.anchorSnapBuf = s.anchorSnapBuf[:0]
	if s.anchorSnapIdx == nil {
		s.anchorSnapIdx = make(map[uint64]int, max(len(anchors), 8))
	} else if topologyChanged {
		clear(s.anchorSnapIdx)
	}
	for _, a := range anchors {
		if a.Visible && int(a.XFIdx) < len(xfs) {
			if pr, ok := scene.ProjectRectH(xfs[a.XFIdx], a.LocalRect); ok {
				s.anchorSnapIdx[a.NodeID] = len(s.anchorSnapBuf)
				s.anchorSnapBuf = append(s.anchorSnapBuf, resolvedAnchor{nodeID: a.NodeID, rect: pr})
			}
		}
	}
	s.hasAnchorSnap.Store(true)
	s.anchorSnapMu.Unlock()
}

// ResolveAnchor projects nodeID's layout anchor through live L1 transforms into surface DIPs.
func (s *Surface) ResolveAnchor(nodeID uint64) (geom.RectF, bool) {
	if s == nil || nodeID == 0 {
		return geom.RectF{}, false
	}
	if s.hasAnchorSnap.Load() {
		s.anchorSnapMu.RLock()
		if idx, ok := s.anchorSnapIdx[nodeID]; ok && idx < len(s.anchorSnapBuf) && s.anchorSnapBuf[idx].nodeID == nodeID {
			r := s.anchorSnapBuf[idx].rect
			s.anchorSnapMu.RUnlock()
			return r, true
		}
		s.anchorSnapMu.RUnlock()
		return geom.RectF{}, false
	}
	for _, a := range s.workScene.Anchors {
		if a.NodeID == nodeID && a.Visible && int(a.XFIdx) < len(s.workScene.Transforms) {
			return scene.ProjectRectH(s.workScene.Transforms[a.XFIdx], a.LocalRect)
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
	if s.hitIdx != nil {
		if reg, ok := s.hitIdx.Lookup(nodeID, gen); ok {
			if int(reg.XFIdx) < len(xfs) {
				if pr, okP := scene.ProjectRectH(xfs[reg.XFIdx], reg.Bounds); okP {
					return pr, true
				}
			}
			return reg.Bounds, true
		}
	}
	if s.access != nil {
		if g, ok := s.access.LookupGeo(nodeID); ok {
			if int(g.XFIdx) < len(xfs) {
				if pr, okP := scene.ProjectRectH(xfs[g.XFIdx], g.Local); okP {
					return pr, true
				}
			}
			return g.Local, true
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

func (s *Surface) consumeCommits() {
	s.pendingBats = s.pendingBats[:0]
	s.commitMu.Lock()
	if s.commitCount > 0 {
		first := min(s.commitCount, len(s.commitQ)-s.commitHead)
		s.pendingBats = append(s.pendingBats, s.commitQ[s.commitHead:s.commitHead+first]...)
		if first < s.commitCount {
			s.pendingBats = append(s.pendingBats, s.commitQ[:s.commitCount-first]...)
		}
		clear(s.commitQ)
		s.commitHead = 0
		s.commitCount = 0
	}
	s.commitPend.Store(false)
	s.commitMu.Unlock()

	s.consumedBats = s.consumedBats[:0]
	structDiff := false
	dropsDiff := false
	geosDiff := false
	for _, b := range s.pendingBats {
		if b == nil {
			continue
		}
		dst := &s.activeSnap
		res := s.store.ApplyBatch(b, &s.workScene, dst, s.hitIdx, s.access, &s.dirty, len(s.consumedBats) > 0)
		s.curSnap = dst
		if res.StructuralBindsDiff {
			structDiff = true
		}
		if res.DropTargetsChanged {
			dropsDiff = true
		}
		if res.HitsChanged || res.AccessChanged || res.DropTargetsChanged {
			geosDiff = true
		}
		if res.AnyChange {
			s.dirtyRender = true
		}
		s.consumedBats = append(s.consumedBats, b)
	}
	s.pendingReadGeosDiff = s.pendingReadGeosDiff || geosDiff
	clear(s.pendingBats)
	s.pendingBats = s.pendingBats[:0]
	if structDiff && s.curSnap != nil {
		s.bank.InstallSnapshot(s.curSnap)
		s.bank.ReapplyActiveLeases()
	}
	if dropsDiff && s.curSnap != nil {
		s.rebuildDropTargets(s.curSnap.DropTargets)
	}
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

// SetDragOverFeedback caches L2's latest OnDragOver target and negotiated effect for L1.
func (s *Surface) SetDragOverFeedback(target uint64, op transfer.Operation) {
	if s == nil {
		return
	}
	s.dragFeedbackNode.Store(target)
	s.dragFeedbackOp.Store(uint32(op))
}

// PushIMEEvent enqueues a TextInputClient mutation from the OS main thread to L2.
func (s *Surface) PushIMEEvent(nodeID uint64, gen uint32, ev IMEEvent) {
	if s == nil || nodeID == 0 {
		return
	}
	s.pushEvent(Event{Kind: EventKindIME, NodeID: nodeID, NodeGen: gen, IME: ev})
	s.wake()
}

func (s *Surface) syncReadState(rebuildGeos bool) {
	s.readMu.Lock()
	if rebuildGeos {
		if s.readGeos == nil {
			s.readGeos = make(map[uint64]nodeReadGeo, 64)
		} else {
			clear(s.readGeos)
		}
		if s.access != nil {
			s.access.ForEachGeo(func(id uint64, g AccessGeo) {
				entry := s.readGeos[id]
				entry.accXF, entry.accBounds, entry.hasAcc = g.XFIdx, g.Local, true
				s.readGeos[id] = entry
			})
		}
		if s.hitIdx != nil {
			s.hitIdx.ForEachNodeGeo(func(id uint64, gen uint32, xf uint16, r geom.RectF) {
				entry := s.readGeos[id]
				entry.hitGen, entry.hitXF, entry.hitBounds, entry.hasHit = gen, xf, r, true
				s.readGeos[id] = entry
			})
		}
		s.readDropTargets = s.readDropTargets[:0]
		for _, dt := range s.dropTargetByNode {
			if dt.NodeID != 0 {
				s.readDropTargets = append(s.readDropTargets, dt)
			}
		}
		for i := 1; i < len(s.readDropTargets); i++ {
			cur := s.readDropTargets[i]
			j := i - 1
			for j >= 0 && s.readDropTargets[j].NodeID < cur.NodeID {
				s.readDropTargets[j+1] = s.readDropTargets[j]
				j--
			}
			s.readDropTargets[j+1] = cur
		}
	}
	n := len(s.workScene.Transforms)
	if cap(s.readXFs) < n {
		s.readXFs = make([]scene.TransformGPU, n)
	}
	s.readXFs = s.readXFs[:n]
	copy(s.readXFs, s.workScene.Transforms)
	s.readMu.Unlock()
}

// ProjectNodeRect transforms node-local bounds through live L1 transforms into surface DIPs.
func (s *Surface) ProjectNodeRect(nodeID uint64, gen uint32, local geom.RectF) (geom.RectF, bool) {
	if s == nil || nodeID == 0 {
		return geom.RectF{}, false
	}
	s.readMu.RLock()
	defer s.readMu.RUnlock()
	g, ok := s.readGeos[nodeID]
	if !ok {
		return geom.RectF{}, false
	}
	if g.hasHit && (gen == 0 || g.hitGen == gen) {
		xfLocal := geom.RectF{X: g.hitBounds.X + local.X, Y: g.hitBounds.Y + local.Y, W: local.W, H: local.H}
		if int(g.hitXF) < len(s.readXFs) {
			if pr, okP := scene.ProjectRectH(s.readXFs[g.hitXF], xfLocal); okP {
				return pr, true
			}
		}
		return xfLocal, true
	}
	if g.hasAcc {
		xfLocal := geom.RectF{X: g.accBounds.X + local.X, Y: g.accBounds.Y + local.Y, W: local.W, H: local.H}
		if int(g.accXF) < len(s.readXFs) {
			if pr, okP := scene.ProjectRectH(s.readXFs[g.accXF], xfLocal); okP {
				return pr, true
			}
		}
		return xfLocal, true
	}
	return geom.RectF{}, false
}

// WorldToLocalNode maps surface coordinates into nodeID's local coordinate space using live L1 transforms.
func (s *Surface) WorldToLocalNode(nodeID uint64, wx, wy float64) (float64, float64, bool) {
	if s == nil || nodeID == 0 || wx != wx || wy != wy {
		return 0, 0, false
	}
	s.readMu.RLock()
	defer s.readMu.RUnlock()
	g, ok := s.readGeos[nodeID]
	if !ok || !g.hasHit {
		return 0, 0, false
	}
	if len(s.readXFs) == 0 {
		if g.hitXF == 0 {
			return wx - g.hitBounds.X, wy - g.hitBounds.Y, true
		}
		return 0, 0, false
	}
	if int(g.hitXF) >= len(s.readXFs) || s.readXFs[g.hitXF].FrontFacing == 0 {
		return 0, 0, false
	}
	lx, ly, okU := scene.UnprojectPoint(s.readXFs[g.hitXF], float32(wx), float32(wy))
	return float64(lx) - g.hitBounds.X, float64(ly) - g.hitBounds.Y, okU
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

// QueryDropTargets queries drop targets safely from any goroutine using the published read snapshot.
func (s *Surface) QueryDropTargets(wx, wy float64, formats []transfer.Format, isLocal bool, dst []DropHit) []DropHit {
	out := dst[:0]
	if s == nil || wx != wx || wy != wy {
		return out
	}
	s.readMu.RLock()
	defer s.readMu.RUnlock()
	if len(s.readDropTargets) == 0 {
		return out
	}
	for _, desc := range s.readDropTargets {
		if !dropTargetAccepts(desc, formats, isLocal) {
			continue
		}
		g, ok := s.readGeos[desc.NodeID]
		if !ok || !g.hasHit || (desc.Gen != 0 && g.hitGen != desc.Gen) {
			continue
		}
		lx, ly := wx-g.hitBounds.X, wy-g.hitBounds.Y
		if len(s.readXFs) > 0 {
			if int(g.hitXF) >= len(s.readXFs) || s.readXFs[g.hitXF].FrontFacing == 0 {
				continue
			}
			px, py, okU := scene.UnprojectPoint(s.readXFs[g.hitXF], float32(wx), float32(wy))
			if !okU {
				continue
			}
			lx, ly = float64(px)-g.hitBounds.X, float64(py)-g.hitBounds.Y
		} else if g.hitXF != 0 {
			continue
		}
		if lx < 0 || ly < 0 || lx >= g.hitBounds.W || ly >= g.hitBounds.H {
			continue
		}
		out = append(out, DropHit{
			NodeID: desc.NodeID,
			Gen:    desc.Gen,
			LocalX: float32(lx),
			LocalY: float32(ly),
		})
	}
	return out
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
		s.SetDragOverFeedback(0, transfer.None)
		outEv := Event{Kind: EventKindInput, Input: ev}
		if ev.Drag != nil {
			dragCopy := *ev.Drag
			outEv.Input.Drag = &dragCopy
		}
		s.pushEvent(outEv)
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
		var op transfer.Operation
		if s.dragFeedbackNode.Load() == hits[0].NodeID {
			fb := transfer.Operation(s.dragFeedbackOp.Load())
			if fb&srcOps != 0 {
				op = fb & srcOps
			}
		}
		if op == transfer.None {
			op = transfer.Negotiate(srcOps, transfer.None, offered.Suggested)
		}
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
			dragCopy := *ev.Drag
			outEv.Input.Drag = &dragCopy
		}
		s.pushEvent(outEv)
		return input.OutcomeHandled
	}

	s.SetDragOverFeedback(0, transfer.None)
	if ev.Drag != nil {
		ev.Drag.Resolved = true
		ev.Drag.Operation = transfer.None
		ev.Drag.Formats = nil
		dragCopy := *ev.Drag
		outEv.Input.Drag = &dragCopy
	}
	s.pushEvent(outEv)
	return input.OutcomeIgnored
}
