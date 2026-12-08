package rt

import (
	"errors"
	"runtime"
	"sync/atomic"
	"time"

	"github.com/ekesti/etch/gfx/geom"
	"github.com/ekesti/etch/gfx/gpu"
	"github.com/ekesti/etch/gfx/scene"
	"github.com/ekesti/etch/internal/os/content"
	"github.com/ekesti/etch/rt/hit"
	"github.com/ekesti/etch/rt/motion"
	"github.com/ekesti/etch/rt/pacing"
	"github.com/ekesti/etch/sys/input"
)

const (
	cmdRingSize      = 4096
	cmdRingMask      = cmdRingSize - 1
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

type cmdSlot struct {
	seq atomic.Uint64
	cmd chanCmd
}

type vyukovCmdQueue struct {
	buf  [cmdRingSize]cmdSlot
	head atomic.Uint64
	tail uint64
}

func (q *vyukovCmdQueue) init() {
	for i := range q.buf {
		q.buf[i].seq.Store(uint64(i))
	}
}

func (q *vyukovCmdQueue) push(c chanCmd) bool {
	for {
		pos := q.head.Load()
		slot := &q.buf[pos&cmdRingMask]
		diff := int64(slot.seq.Load()) - int64(pos)
		if diff == 0 {
			if q.head.CompareAndSwap(pos, pos+1) {
				slot.cmd = c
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

func (q *vyukovCmdQueue) pop() (chanCmd, bool) {
	pos := q.tail
	slot := &q.buf[pos&cmdRingMask]
	if int64(slot.seq.Load())-int64(pos+1) < 0 {
		return chanCmd{}, false
	}
	cmd := slot.cmd
	slot.seq.Store(pos + cmdRingSize)
	q.tail = pos + 1
	return cmd, true
}

// Surface is the always-on lock-free L1 compositor owning ChannelBank, HitIndex,
// Router, 16x10 DirtyGrid, Pacer, Residency, RDGCompiler, and L0 gpu.Renderer.
// L2 communicates solely via atomic FrameSnapshot swaps and wait-free ring buffers.
type Surface struct {
	bank      *ChannelBank
	hitIdx    *hit.Index
	router    *hit.Router
	dirty     DirtyGrid
	pacer     pacing.Pacer
	residency pacing.Residency
	rdg       gpu.RDGCompiler
	plan      gpu.RDGPlan
	access    *AccessSync
	renderer  gpu.Renderer
	conn      *content.Conn

	pendingSnap atomic.Pointer[FrameSnapshot]
	snapPool    [8]atomic.Pointer[FrameSnapshot]
	activeSnap  FrameSnapshot
	curSnap     *FrameSnapshot
	workScene   scene.GPUScene
	dirtyRects  []geom.RectF
	vpNeeds     []ViewportNeed
	scrollChan  ChannelID

	nextChanSlot atomic.Uint32
	freeIDs      [freeIDRingSize]atomic.Uint32
	freeHead     atomic.Uint64
	freeTail     atomic.Uint64
	cmds         vyukovCmdQueue

	events         [eventRingSize]Event
	evHead, evTail atomic.Uint64
	vpRing         [viewportRingSize]ViewportNeed
	vpHead, vpTail atomic.Uint64
	retiredID      []ChannelID

	wakeFn         func()
	onEvent        func(Event)
	onViewportNeed func(ViewportNeed)
	onEnvHook      func(input.Env, input.EnvMask)
	onEventHook    func(input.SurfaceEvent) input.EventOutcome
	onDetachHook   func()
	onAttachHook   func()

	width, height, scale                     float32
	env                                      input.Env
	reducedMotion, accessActive              bool
	dirtyRender, forceRender, firstPresented bool
	motionActive                             atomic.Bool

	FramesRendered  uint64
	IdleSkips       uint64
	DeviceLostCount uint64
	LastStats       gpu.FrameStats
}

// NewSurface constructs a lock-free L1 Surface. r may be nil for headless testing.
func NewSurface(r gpu.Renderer, w, h, scale float32) *Surface {
	if scale <= 0 {
		scale = 1
	}
	s := &Surface{
		bank:       NewChannelBank(),
		hitIdx:     hit.NewIndex(),
		router:     hit.NewRouter(),
		pacer:      pacing.NewPacer(pacing.Config{}),
		residency:  pacing.NewResidency(pacing.ResidencyConfig{}),
		access:     NewAccessSync(),
		renderer:   r,
		dirtyRects: make([]geom.RectF, 0, 16),
		width:      w,
		height:     h,
		scale:      scale,
	}
	s.cmds.init()
	s.dirty.Resize(w, h)
	if r != nil {
		r.Resize(int(w), int(h), scale)
	}
	return s
}

func (s *Surface) ChannelBank() *ChannelBank  { return s.bank }
func (s *Surface) HitIndex() *hit.Index       { return s.hitIdx }
func (s *Surface) Router() *hit.Router        { return s.router }
func (s *Surface) WorkScene() *scene.GPUScene { return &s.workScene }
func (s *Surface) Env() input.Env             { return s.env }
func (s *Surface) Scale() float32             { return s.scale }
func (s *Surface) AccessibilityOn() bool      { return s.accessActive }
func (s *Surface) Conn() *content.Conn        { return s.conn }
func (s *Surface) DIPViewport() geom.RectF {
	return geom.RectF{W: float64(s.width), H: float64(s.height)}
}
func (s *Surface) SetEnv(env input.Env, _ input.EnvMask) {
	s.env = env
	if env.AccessibilityOn != s.accessActive {
		s.accessActive = env.AccessibilityOn
	}
	if env.Scale > 0 && float32(env.Scale) != s.scale {
		s.Resize(s.width, s.height, float32(env.Scale))
	}
	if env.Preferences.ReduceMotion != s.reducedMotion {
		s.reducedMotion = env.Preferences.ReduceMotion
	}
}
func (s *Surface) Post(fn func()) {
	if fn == nil {
		return
	}
	if s.conn != nil && s.conn.Post != nil {
		s.conn.Post(fn)
		return
	}
	fn()
}
func (s *Surface) RequestWake()            { s.wake() }
func (s *Surface) SetWakeFunc(fn func())   { s.wakeFn = fn }
func (s *Surface) SetReducedMotion(r bool) { s.reducedMotion = r }
func (s *Surface) SetRenderer(r gpu.Renderer) {
	s.renderer = r
	if r != nil && s.width > 0 && s.height > 0 {
		r.Resize(int(s.width), int(s.height), s.scale)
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
func (s *Surface) HasConn() bool { return s.conn != nil }

// AttachConn wires content.Conn onto this L1 Surface.
func (s *Surface) AttachConn(conn *content.Conn) {
	s.conn = conn
	if conn != nil {
		s.env = conn.Env
		s.accessActive = conn.Env.AccessibilityOn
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
		if w, h, sc := conn.Surface.Size(); w > 0 && h > 0 {
			s.Resize(float32(w), float32(h), float32(sc))
		}
	}
	if s.onEnvHook != nil {
		conn.EnvChanged = s.onEnvHook
	}
	if s.onEventHook != nil {
		conn.Event = s.onEventHook
	}
	if s.onDetachHook != nil {
		conn.Detach = s.onDetachHook
	}
	if s.onAttachHook != nil {
		s.onAttachHook()
	}
}

// AcquireSnapshot returns a clean FrameSnapshot retired by L1 (or allocates one if pool empty).
func (s *Surface) AcquireSnapshot() *FrameSnapshot {
	for i := range s.snapPool {
		if p := s.snapPool[i].Swap(nil); p != nil {
			p.Reset()
			return p
		}
	}
	return &FrameSnapshot{}
}

func (s *Surface) recycleSnap(snap *FrameSnapshot) {
	if snap == nil {
		return
	}
	for i := range s.snapPool {
		if s.snapPool[i].CompareAndSwap(nil, snap) {
			return
		}
	}
}

// Publish atomically swaps in a newly built L2 FrameSnapshot without blocking L1.
func (s *Surface) Publish(snap *FrameSnapshot) {
	if snap != nil {
		if prev := s.pendingSnap.Swap(snap); prev != nil {
			s.recycleSnap(prev)
		}
		s.wake()
	}
}

// CreateChannel wait-free issues a unique ChannelID and schedules slot init on L1.
func (s *Surface) CreateChannel(kind ChannelKind, initial float32) ChannelID {
	id := s.popFreeChannelID()
	if !id.Valid() {
		id = MakeChannelID(s.nextChanSlot.Add(1), 1)
	}
	s.cmds.push(chanCmd{op: cmdCreate, id: id, kind: kind, val: initial})
	s.wake()
	return id
}

func (s *Surface) pushCmd(c chanCmd, wake bool) bool {
	if !c.id.Valid() {
		return false
	}
	ok := s.cmds.push(c)
	if wake {
		s.wake()
	}
	return ok
}

func (s *Surface) SetChannel(id ChannelID, v float32) bool {
	return s.pushCmd(chanCmd{op: cmdSet, id: id, val: v}, true)
}

func (s *Surface) AnimateChannel(id ChannelID, target float32, spec AnimSpec) bool {
	return s.pushCmd(chanCmd{op: cmdAnimate, id: id, val: target, spec: spec}, true)
}

func (s *Surface) ReleaseChannel(id ChannelID) bool {
	return s.pushCmd(chanCmd{op: cmdRelease, id: id}, false)
}

func (s *Surface) SetExpr(id ChannelID, op ExprOp, argA, argB, argT ChannelID, valA, valB float32) bool {
	return s.pushCmd(chanCmd{op: cmdSetExpr, id: id, exprOp: op, argA: argA, argB: argB, argT: argT, val: valA, valB: valB}, true)
}

func (s *Surface) ConfigureScroll(id ChannelID, spec motion.ScrollSpec) bool {
	return s.pushCmd(chanCmd{op: cmdConfigScroll, id: id, scrollSpec: spec}, true)
}

// Resize updates surface logical DIP dimensions & scale, forcing a full redraw.
func (s *Surface) Resize(w, h, scale float32) {
	if scale <= 0 {
		scale = s.scale
	}
	if w == s.width && h == s.height && scale == s.scale {
		return
	}
	s.width, s.height, s.scale = w, h, scale
	s.dirty.Resize(w, h)
	if s.renderer != nil {
		s.renderer.Resize(int(w), int(h), scale)
	}
	s.dirtyRender = true
	s.wake()
}

// HandleEvent processes a single OS/input SurfaceEvent synchronously in L1.
func (s *Surface) HandleEvent(ev input.SurfaceEvent, now time.Duration) input.EventOutcome {
	s.residency.MarkActive(now)
	switch ev.Kind {
	case input.SurfaceResize:
		s.Resize(float32(ev.Width), float32(ev.Height), s.scale)
		return input.OutcomeHandled
	case input.SurfaceFocus:
		s.residency.SetFocused(true, now)
		s.applyResidency(now)
	case input.SurfaceBlur:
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
	case input.AccessibilityOn:
		s.accessActive = true
	case input.AccessibilityOff:
		s.accessActive = false
	case input.PointerScroll:
		vp := geom.RectF{W: float64(s.width), H: float64(s.height)}
		res := s.router.Handle(ev, s.hitIdx, s.workScene.Transforms, s.workScene.Clips, vp)
		if res.ScrollHandled {
			if chY := ChannelID(res.ScrollChY); chY.Valid() && ev.DY != 0 {
				s.cmds.push(chanCmd{op: cmdApplyWheel, id: chY, val: float32(ev.DY), precise: ev.Precise, phase: ev.ScrollPhase})
			} else if chX := ChannelID(res.ScrollChX); chX.Valid() && ev.DX != 0 {
				s.cmds.push(chanCmd{op: cmdApplyWheel, id: chX, val: float32(ev.DX), precise: ev.Precise, phase: ev.ScrollPhase})
			} else if s.scrollChan.Valid() {
				s.cmds.push(chanCmd{op: cmdApplyWheel, id: s.scrollChan, val: float32(ev.DY), precise: ev.Precise, phase: ev.ScrollPhase})
			}
			s.dirtyRender = true
			s.wake()
			return input.OutcomeHandled
		}
		if res.NeedsL2 {
			s.pushEvent(Event{Kind: EventKindScroll, NodeID: res.ScrollTarget, NodeGen: res.ScrollGen, Input: ev, RouterRes: res})
			return input.OutcomeHandled
		}
		if s.scrollChan.Valid() {
			s.cmds.push(chanCmd{op: cmdApplyWheel, id: s.scrollChan, val: float32(ev.DY), precise: ev.Precise, phase: ev.ScrollPhase})
			s.dirtyRender = true
			s.wake()
			return input.OutcomeHandled
		}
	}

	switch ev.Kind {
	case input.PointerMove, input.PointerDown, input.PointerUp, input.PointerCancel, input.PointerLeave, input.PointerLookUp:
		vp := geom.RectF{W: float64(s.width), H: float64(s.height)}
		res := s.router.Handle(ev, s.hitIdx, s.workScene.Transforms, s.workScene.Clips, vp)
		if s.curSnap != nil && res.HoverChanged {
			if s.bank.SetHoverTarget(s.curSnap, s.router.Hovered(), 0) {
				s.dirtyRender = true
				s.wake()
			}
		}
		if res.ClickedNode != 0 || res.PressChanged || res.DismissedModal != 0 || res.NeedsL2 {
			kind, nid, ngen := EventKindInput, res.Hit.NodeID, res.Hit.Gen
			if res.ClickedNode != 0 {
				kind, nid, ngen = EventKindClick, res.ClickedNode, res.ClickedGen
			} else if res.DismissedModal != 0 {
				kind, nid, ngen = EventKindModalDismiss, res.DismissedModal, 0
			}
			s.pushEvent(Event{Kind: kind, NodeID: nid, NodeGen: ngen, Input: ev, RouterRes: res})
		}
		if res.HasHit || res.HoverChanged || res.PressChanged || res.FocusChanged || res.CursorChanged || res.NeedsL2 || res.ClickedNode != 0 {
			return input.OutcomeHandled
		}
	}
	return input.OutcomeIgnored
}

// StepFrame executes one L1 frame tick, skipping all GPU work when completely idle.
func (s *Surface) StepFrame(dt, now time.Duration) (rendered bool, err error) {
	s.consumeSnapshot()
	cmdChanged := s.drainCmds()
	animating := s.bank.StepAll(dt, s.reducedMotion)
	mutated, damage := s.bank.ApplyToScene(s.curSnap, &s.workScene, &s.dirty)

	if !s.dirtyRender && !cmdChanged && mutated == 0 && damage.W <= 0 && !s.forceRender {
		s.IdleSkips++
		s.motionActive.Store(false)
		s.pacer.SetMotionActive(false)
		s.applyResidency(now)
		s.bank.RetireFrame()
		s.recycleRetiredChannelIDs()
		return false, nil
	}

	s.pacer.BeginFrame(now, 0)
	s.pacer.SetMotionActive(animating)
	s.motionActive.Store(animating)
	s.dirtyRender, s.forceRender = false, false

	if s.renderer != nil && s.curSnap != nil {
		err = s.renderCurrent()
	}
	s.FramesRendered++
	s.pacer.EndFrame(now + dt)
	s.bank.RetireFrame()
	s.recycleRetiredChannelIDs()
	s.syncPlatformAndViewports()
	return true, err
}

// ResolveAnchor projects nodeID's layout anchor through live L1 transforms into surface DIPs.
func (s *Surface) ResolveAnchor(nodeID uint64) (geom.RectF, bool) {
	for _, a := range s.workScene.Anchors {
		if a.NodeID == nodeID && a.Visible && int(a.XFIdx) < len(s.workScene.Transforms) {
			return scene.ProjectRectH(s.workScene.Transforms[a.XFIdx], a.LocalRect)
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

func (s *Surface) consumeSnapshot() {
	pending := s.pendingSnap.Swap(nil)
	if pending == nil {
		return
	}
	// Copy snapshot slices into L1-private storage so L2 can safely recycle pending.
	dst := &s.activeSnap
	dst.SnapGen = pending.SnapGen
	dst.Resources = pending.Resources
	dst.Opaque = pending.Opaque
	dst.ChannelBinds = append(dst.ChannelBinds[:0], pending.ChannelBinds...)
	dst.DriverOverlays = append(dst.DriverOverlays[:0], pending.DriverOverlays...)
	dst.Viewports = append(dst.Viewports[:0], pending.Viewports...)
	dst.DevItemToNode = append(dst.DevItemToNode[:0], pending.DevItemToNode...)
	copyGPUScene(&s.workScene, &pending.Scene)
	s.hitIdx.Load(pending.Hits)
	s.access.Reset()
	for _, an := range pending.AccessNodes {
		s.access.Upsert(an)
	}
	s.recycleSnap(pending)

	s.curSnap = dst
	s.bank.InstallSnapshot(dst)
	s.dirty.MarkFull()
	s.dirtyRender = true
}

func (s *Surface) drainCmds() bool {
	changed := false
	for {
		cmd, ok := s.cmds.pop()
		if !ok {
			return changed
		}
		switch cmd.op {
		case cmdCreate:
			s.bank.EnsureSlot(cmd.id, cmd.kind, cmd.val)
			if cmd.kind == ChanScroll {
				s.scrollChan = cmd.id
			}
			changed = true
		case cmdSet:
			changed = s.bank.Set(cmd.id, cmd.val) || changed
		case cmdAnimate:
			changed = s.bank.Animate(cmd.id, cmd.val, cmd.spec) || changed
		case cmdRelease:
			s.bank.Release(cmd.id)
		case cmdSetExpr:
			changed = s.bank.SetExpr(cmd.id, cmd.exprOp, cmd.argA, cmd.argB, cmd.argT, cmd.val, cmd.valB) || changed
		case cmdConfigScroll:
			s.scrollChan = cmd.id
			changed = s.bank.ConfigureScroll(cmd.id, cmd.scrollSpec) || changed
		case cmdApplyWheel:
			changed = s.bank.ApplyWheel(cmd.id, cmd.val, cmd.precise, cmd.phase) || changed
		}
	}
}

func (s *Surface) renderCurrent() error {
	age := s.renderer.BufferAge()
	rects, areaFrac, full := s.dirty.CommitAndResolve(age, s.dirtyRects[:0])
	s.dirtyRects = rects
	s.workScene.DirtyRects = append(s.workScene.DirtyRects[:0], rects...)
	cull := SelectSceneCullMode(s.renderer.Caps(), &s.workScene, areaFrac, full)
	vp := geom.RectF{W: float64(s.width), H: float64(s.height)}
	s.rdg.Compile(&s.workScene, s.renderer.Caps(), cull, vp, &s.plan)

	stats, err := s.renderer.Render(&s.workScene, &s.plan, s.curSnap.Resources)
	if err != nil {
		if errors.Is(err, ErrDeviceLost) {
			s.DeviceLostCount++
			s.workScene.Patches = s.workScene.Patches[:0]
			s.dirty.MarkFull()
			s.rdg.Compile(&s.workScene, s.renderer.Caps(), scene.CullGPU, vp, &s.plan)
			stats, err = s.renderer.Render(&s.workScene, &s.plan, s.curSnap.Resources)
		}
		if err != nil {
			return err
		}
	}
	s.LastStats = stats
	s.renderer.Present()
	if !s.firstPresented {
		s.firstPresented = true
		if s.conn != nil && s.conn.Ready != nil {
			s.conn.Ready()
		}
	}
	return nil
}

func (s *Surface) syncPlatformAndViewports() {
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
	if s.conn.Surface != nil {
		s.access.Flush(s.accessActive, s.conn.Surface)
	}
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
	head := s.evHead.Load()
	if head-s.evTail.Load() < eventRingSize {
		s.events[head&eventRingMask] = ev
		s.evHead.Store(head + 1)
	}
}

func (s *Surface) pushViewportNeed(vp ViewportNeed) {
	if s.onViewportNeed != nil {
		s.onViewportNeed(vp)
	}
	head := s.vpHead.Load()
	if head-s.vpTail.Load() < viewportRingSize {
		s.vpRing[head&viewportRingMask] = vp
		s.vpHead.Store(head + 1)
	}
}

func (s *Surface) popFreeChannelID() ChannelID {
	for {
		tail := s.freeTail.Load()
		if tail == s.freeHead.Load() {
			return 0
		}
		if s.freeTail.CompareAndSwap(tail, tail+1) {
			return ChannelID(s.freeIDs[tail&freeIDRingMask].Swap(0))
		}
	}
}

func (s *Surface) recycleRetiredChannelIDs() {
	s.retiredID = s.bank.TakeRetiredChannels(s.retiredID[:0])
	for _, id := range s.retiredID {
		head := s.freeHead.Load()
		if head-s.freeTail.Load() >= freeIDRingSize {
			break
		}
		if s.freeIDs[head&freeIDRingMask].CompareAndSwap(0, uint32(id)) {
			s.freeHead.Store(head + 1)
		}
	}
}

func (s *Surface) wake() {
	if s.wakeFn != nil {
		s.wakeFn()
		return
	}
	if s.conn != nil && s.conn.Surface != nil {
		urgency := input.FramePaced
		if !s.motionActive.Load() {
			urgency = input.FrameImmediate
		}
		s.conn.Surface.RequestFrame(urgency)
	}
}

func copyGPUScene(dst, src *scene.GPUScene) {
	dst.SnapGen, dst.LayoutWidth, dst.LayoutHeight, dst.Scale, dst.ClearColor = src.SnapGen, src.LayoutWidth, src.LayoutHeight, src.Scale, src.ClearColor
	dst.Items = append(dst.Items[:0], src.Items...)
	dst.Bounds = append(dst.Bounds[:0], src.Bounds...)
	dst.Params = append(dst.Params[:0], src.Params...)
	dst.Transforms = append(dst.Transforms[:0], src.Transforms...)
	dst.Clips = append(dst.Clips[:0], src.Clips...)
	dst.Glyphs = append(dst.Glyphs[:0], src.Glyphs...)
	dst.GlyphMetrics = append(dst.GlyphMetrics[:0], src.GlyphMetrics...)
	dst.CurveShapes = append(dst.CurveShapes[:0], src.CurveShapes...)
	dst.CurveBands = append(dst.CurveBands[:0], src.CurveBands...)
	dst.CurveIndices = append(dst.CurveIndices[:0], src.CurveIndices...)
	dst.CurveSegs = append(dst.CurveSegs[:0], src.CurveSegs...)
	dst.Brushes = append(dst.Brushes[:0], src.Brushes...)
	dst.GradStops = append(dst.GradStops[:0], src.GradStops...)
	dst.CustomBindings = append(dst.CustomBindings[:0], src.CustomBindings...)
	dst.Patches = append(dst.Patches[:0], src.Patches...)
	dst.Spans = append(dst.Spans[:0], src.Spans...)
	dst.LayerOps = append(dst.LayerOps[:0], src.LayerOps...)
	dst.DirtyRects = append(dst.DirtyRects[:0], src.DirtyRects...)
	dst.CompositorLayers = append(dst.CompositorLayers[:0], src.CompositorLayers...)
	dst.OverlayLayers = append(dst.OverlayLayers[:0], src.OverlayLayers...)
	dst.Anchors = append(dst.Anchors[:0], src.Anchors...)
}
