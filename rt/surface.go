package rt

import (
	"bytes"
	"errors"
	"math"
	"runtime"
	"sync/atomic"
	"time"
	"unsafe"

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

	pendingSnap    atomic.Pointer[FrameSnapshot]
	snapPool       [2]atomic.Pointer[FrameSnapshot]
	activeSnap     FrameSnapshot
	curSnap        *FrameSnapshot
	workScene      scene.GPUScene
	baseTransforms []scene.TransformGPU
	baseParams     []scene.ParamEntry
	pendingPatches []scene.PatchRec
	dirtyRects     []geom.RectF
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
	widthBits, heightBits, scaleBits         atomic.Uint32
	env                                      input.Env
	envPtr                                   atomic.Pointer[input.Env]
	res                                      gpu.Resources
	cursor                                   input.Cursor
	textInput                                input.TextInputState
	announces, alerts                        []string
	reducedMotion                            bool
	resizeGraceUntil                         time.Time
	accessActive, hasConn, motionActive      atomic.Bool
	dirtyRender, forceRender, firstPresented bool

	FramesRendered  uint64
	IdleSkips       uint64
	DeviceLostCount uint64
	LastStats       gpu.FrameStats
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
		pacer: pacing.NewPacer(pacing.Config{}), residency: pacing.NewResidency(pacing.ResidencyConfig{}),
		access: NewAccessSync(), renderer: r, dirtyRects: make([]geom.RectF, 0, 16),
		width: w, height: h, scale: scale,
	}
	s.cmds.init()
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
	if s.conn == nil {
		return nil
	}
	return s.conn.Surface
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
	if res.MaskAtlas == nil {
		res.MaskAtlas = s.res.MaskAtlas
	}
	if res.ShapeAtlas == nil {
		res.ShapeAtlas = s.res.ShapeAtlas
	}
	if res.ColorAtlas == nil {
		res.ColorAtlas = s.res.ColorAtlas
	}
	if res.Images == nil {
		res.Images = s.res.Images
	}
	if res.Textures == nil {
		res.Textures = s.res.Textures
	}
	if res.Materials == nil {
		res.Materials = s.res.Materials
	}
	if res.AtlasLocker == nil {
		res.AtlasLocker = s.res.AtlasLocker
	}
	return res
}

func (s *Surface) SetResources(r gpu.Resources)         { s.res = r }
func (s *Surface) TextInputState() input.TextInputState { return s.textInput }
func (s *Surface) Cursor() input.Cursor                 { return s.cursor }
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
func (s *Surface) AccessTree() *input.AccessTree {
	if s == nil || !s.accessActive.Load() {
		return nil
	}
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
		r.Resize(physPixels(s.width, s.scale), physPixels(s.height, s.scale), s.scale)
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
	return &FrameSnapshot{pooled: true}
}

func (s *Surface) recycleSnap(snap *FrameSnapshot) {
	if snap == nil || !snap.pooled {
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

func (s *Surface) ApplyWheel(id ChannelID, delta float32, precise bool, phase input.ScrollPhase) bool {
	return s.pushCmd(chanCmd{op: cmdApplyWheel, id: id, val: delta, precise: precise, phase: phase}, true)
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
	case input.AccessibilityOn, input.AccessibilityOff:
		on := ev.Kind == input.AccessibilityOn
		s.accessActive.Store(on)
		s.env.AccessibilityOn = on
		envCopy := s.env
		s.envPtr.Store(&envCopy)
		if s.onEnvHook != nil {
			s.onEnvHook(s.env, input.EnvAccessibility)
		}
		return input.OutcomeHandled
	case input.KeyPressed, input.KeyReleased, input.ModifiersChanged, input.RawKeyPressed, input.RawKeyReleased,
		input.TextInput, input.TextComposition, input.AccessAction, input.SurfaceCommand, input.SurfaceCommandEnabled,
		input.FileDragOver, input.FileDragLeave, input.FileDrop, input.DataDragOver, input.DataDragLeave, input.DataDrop,
		input.PointerZoom, input.TouchDown, input.TouchMove, input.TouchUp, input.TouchCancel:
		s.pushEvent(Event{Kind: EventKindInput, Input: ev})
		return input.OutcomeHandled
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
		if res.CursorChanged {
			s.SetCursor(res.Cursor)
		}
		if res.ClickedNode != 0 || res.PressChanged || res.DismissedModal != 0 || res.NeedsL2 || ev.Kind == input.PointerDown || ev.Kind == input.PointerUp {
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
	bankChanged := s.bank.HasPendingChanges()
	mutated, damage := s.bank.ApplyToScene(s.curSnap, &s.workScene, &s.dirty)
	if len(s.pendingPatches) > 0 {
		s.workScene.Patches = append(s.workScene.Patches, s.pendingPatches...)
		s.pendingPatches = s.pendingPatches[:0]
		mutated++
	}

	if !s.dirtyRender && !cmdChanged && !bankChanged && mutated == 0 && damage.W <= 0 && !s.forceRender {
		s.IdleSkips++
		s.motionActive.Store(animating)
		s.pacer.SetMotionActive(animating)
		if !animating {
			s.applyResidency(now)
		}
		s.bank.RetireFrame()
		s.recycleRetiredChannelIDs()
		return false, nil
	}

	s.pacer.BeginFrame(now, 0)
	s.pacer.SetMotionActive(animating)
	s.motionActive.Store(animating)
	s.dirtyRender, s.forceRender = false, false

	if s.renderer != nil && s.curSnap != nil {
		if s.hasConn.Load() {
			if !s.firstPresented && !s.layoutMatchesSurface() {
				s.pacer.EndFrame(now + dt)
				s.bank.RetireFrame()
				s.recycleRetiredChannelIDs()
				return false, nil
			}
			if !s.resizeGraceUntil.IsZero() && !s.layoutMatchesSurface() && time.Now().Before(s.resizeGraceUntil) {
				s.dirtyRender = true
				s.pacer.EndFrame(now + dt)
				s.bank.RetireFrame()
				s.recycleRetiredChannelIDs()
				return false, nil
			}
			s.resizeGraceUntil = time.Time{}
		}
		err = s.renderCurrent()
	}
	s.FramesRendered++
	s.pacer.EndFrame(now + dt)
	s.bank.RetireFrame()
	s.recycleRetiredChannelIDs()
	s.syncPlatformAndViewports()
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
	dst := &s.activeSnap
	bindsSame := s.curSnap != nil && sliceBytesEqual(dst.ChannelBinds, pending.ChannelBinds)
	dst.Resources, dst.Opaque = pending.Resources, pending.Opaque
	dst.ChannelBinds = append(dst.ChannelBinds[:0], pending.ChannelBinds...)
	dst.DriverOverlays = append(dst.DriverOverlays[:0], pending.DriverOverlays...)
	dst.Viewports = append(dst.Viewports[:0], pending.Viewports...)
	dst.DevItemToNode = append(dst.DevItemToNode[:0], pending.DevItemToNode...)
	s.hitIdx.Load(pending.Hits)
	s.access.Reset()
	for _, an := range pending.AccessNodes {
		s.access.Upsert(an)
	}
	if pending.AccessFocus != 0 || len(pending.AccessNodes) > 0 {
		s.access.SetFocus(pending.AccessFocus)
	}

	patchOnly, anyChange := s.diffAndApplyScene(&pending.Scene, bindsSame)
	if !patchOnly {
		dst.SnapGen = pending.SnapGen
		if pending.pooled {
			pending.Scene, s.workScene = s.workScene, pending.Scene
		} else {
			s.workScene = pending.Scene
		}
		s.baseTransforms = append(s.baseTransforms[:0], s.workScene.Transforms...)
		s.baseParams = append(s.baseParams[:0], s.workScene.Params...)
	} else {
		dst.SnapGen = s.workScene.SnapGen
	}
	s.recycleSnap(pending)
	s.curSnap = dst
	s.bank.InstallSnapshot(dst)
	if anyChange {
		s.bank.ReapplyActiveLeases()
		s.dirtyRender = true
	}
}

func sliceBytesEqual[T any](a, b []T) bool {
	if len(a) != len(b) {
		return false
	}
	if len(a) == 0 {
		return true
	}
	var z T
	n := len(a) * int(unsafe.Sizeof(z))
	return bytes.Equal(unsafe.Slice((*byte)(unsafe.Pointer(&a[0])), n), unsafe.Slice((*byte)(unsafe.Pointer(&b[0])), n))
}

func (s *Surface) markItemDirty(b scene.CullBounds, xforms []scene.TransformGPU) {
	localR := geom.RectF{X: float64(b.LX0), Y: float64(b.LY0), W: float64(b.LX1 - b.LX0), H: float64(b.LY1 - b.LY0)}
	if localR.W <= 0 || localR.H <= 0 {
		return
	}
	xfIdx, _ := scene.UnpackXFFlags(b.XFFlags)
	if int(xfIdx) < len(xforms) {
		if pr, ok := scene.ProjectRectH(xforms[xfIdx], localR); ok {
			s.dirty.MarkRect(pr)
			return
		}
	}
	s.dirty.MarkRect(localR)
}

func itemVisualEqual(oldSc, newSc *scene.GPUScene, oldParams []scene.ParamEntry, a, b scene.Item, ba, bb scene.CullBounds, glyphsSame, paramsSame bool) bool {
	if a.Color0 != b.Color0 || a.Kind != b.Kind || a.ClipIdx != b.ClipIdx || a.XFFlags != b.XFFlags || a.Extra0 != b.Extra0 || ba != bb {
		return false
	}
	kind, pid, _ := scene.UnpackItemKind(a.Kind)
	if !paramsSame && pid != 0 {
		if int(pid) >= len(oldParams) || int(pid) >= len(newSc.Params) || oldParams[pid] != newSc.Params[pid] {
			return false
		}
	}
	if kind != scene.KindGlyphRun {
		return a.Geom == b.Geom && a.Param == b.Param
	}
	if glyphsSame && a.Geom == b.Geom && a.Param == b.Param {
		return true
	}
	if a.Geom[0] != b.Geom[0] || a.Geom[1] != b.Geom[1] || a.Param[1] != b.Param[1] {
		return false
	}
	cnt := int(a.Param[1])
	sa, sb := int(math.Float32bits(a.Param[0])), int(math.Float32bits(b.Param[0]))
	if sa < 0 || sb < 0 || sa+cnt > len(oldSc.Glyphs) || sb+cnt > len(newSc.Glyphs) {
		return false
	}
	for k := range cnt {
		ga, gb := oldSc.Glyphs[sa+k], newSc.Glyphs[sb+k]
		if ga.DXQ4 != gb.DXQ4 || ga.DYQ4 != gb.DYQ4 || ga.Flags != gb.Flags {
			return false
		}
		if int(ga.MetricIdx) >= len(oldSc.GlyphMetrics) || int(gb.MetricIdx) >= len(newSc.GlyphMetrics) {
			return false
		}
		if oldSc.GlyphMetrics[ga.MetricIdx] != newSc.GlyphMetrics[gb.MetricIdx] {
			return false
		}
	}
	return true
}

func (s *Surface) diffAndApplyScene(newSc *scene.GPUScene, bindsSame bool) (patchOnly, anyChange bool) {
	old := &s.workScene
	s.pendingPatches = s.pendingPatches[:0]
	if s.curSnap == nil ||
		old.LayoutWidth != newSc.LayoutWidth || old.LayoutHeight != newSc.LayoutHeight ||
		old.Scale != newSc.Scale || old.ClearColor != newSc.ClearColor ||
		old.SceneFlags != newSc.SceneFlags ||
		!sliceBytesEqual(old.Clips, newSc.Clips) ||
		!sliceBytesEqual(old.LayerOps, newSc.LayerOps) ||
		len(old.Spans) != len(newSc.Spans) ||
		!sliceBytesEqual(s.baseTransforms, newSc.Transforms) ||
		!sliceBytesEqual(old.Brushes, newSc.Brushes) ||
		!sliceBytesEqual(old.GradStops, newSc.GradStops) ||
		!sliceBytesEqual(old.CurveShapes, newSc.CurveShapes) ||
		!sliceBytesEqual(old.CurveSegs, newSc.CurveSegs) ||
		!sliceBytesEqual(old.CurveBands, newSc.CurveBands) ||
		!sliceBytesEqual(old.CurveIndices, newSc.CurveIndices) ||
		!sliceBytesEqual(old.CompositorLayers, newSc.CompositorLayers) ||
		!sliceBytesEqual(old.CustomBindings, newSc.CustomBindings) {
		s.dirty.MarkFull()
		return false, true
	}

	glyphsSame := sliceBytesEqual(old.Glyphs, newSc.Glyphs) && sliceBytesEqual(old.GlyphMetrics, newSc.GlyphMetrics)
	paramsSame := sliceBytesEqual(s.baseParams, newSc.Params)
	nOld, nNew := len(old.Items), len(newSc.Items)
	if nOld == nNew && len(old.Bounds) == nOld && len(newSc.Bounds) == nNew {
		var patchIdxs [64]uint32
		changed := 0
		for i := range nOld {
			eq := false
			if glyphsSame && paramsSame {
				eq = old.Items[i] == newSc.Items[i] && old.Bounds[i] == newSc.Bounds[i]
			} else {
				eq = itemVisualEqual(old, newSc, s.baseParams, old.Items[i], newSc.Items[i], old.Bounds[i], newSc.Bounds[i], glyphsSame, paramsSame)
			}
			if !eq {
				s.markItemDirty(old.Bounds[i], old.Transforms)
				s.markItemDirty(newSc.Bounds[i], newSc.Transforms)
				if changed < len(patchIdxs) {
					patchIdxs[changed] = uint32(i)
				}
				changed++
			}
		}
		if changed == 0 && bindsSame && sliceBytesEqual(old.Anchors, newSc.Anchors) {
			return true, false
		}
		if changed > 0 && changed <= len(patchIdxs) && glyphsSame && paramsSame && bindsSame {
			for k := range changed {
				idx := patchIdxs[k]
				nb := newSc.Bounds[idx]
				old.Items[idx] = newSc.Items[idx]
				old.Bounds[idx] = nb
				s.pendingPatches = append(s.pendingPatches, scene.PatchRec{
					Item: newSc.Items[idx], Bounds: [4]float32{nb.LX0, nb.LY0, nb.LX1, nb.LY1},
					Slot: idx, SpanID: nb.SpanID, GlyphCount: nb.GlyphCount,
					Flags: uint32(scene.PatchItem | scene.PatchBounds),
				})
			}
			old.Anchors = append(old.Anchors[:0], newSc.Anchors...)
			return true, true
		}
		if changed == 0 {
			return false, false
		}
		return false, true
	}

	minN := min(nOld, nNew)
	p := 0
	for p < minN && p < len(old.Bounds) && p < len(newSc.Bounds) &&
		itemVisualEqual(old, newSc, s.baseParams, old.Items[p], newSc.Items[p], old.Bounds[p], newSc.Bounds[p], glyphsSame, paramsSame) {
		p++
	}
	q := 0
	for p+q < minN &&
		itemVisualEqual(old, newSc, s.baseParams, old.Items[nOld-1-q], newSc.Items[nNew-1-q], old.Bounds[nOld-1-q], newSc.Bounds[nNew-1-q], glyphsSame, paramsSame) {
		q++
	}
	for i := p; i < nOld-q && i < len(old.Bounds); i++ {
		s.markItemDirty(old.Bounds[i], old.Transforms)
	}
	for i := p; i < nNew-q && i < len(newSc.Bounds); i++ {
		s.markItemDirty(newSc.Bounds[i], newSc.Transforms)
	}
	return false, true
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

	res := s.ResolvedResources()
	stats, err := s.renderer.Render(&s.workScene, &s.plan, res)
	if err != nil {
		if errors.Is(err, ErrDeviceLost) {
			s.DeviceLostCount++
			s.workScene.Patches = s.workScene.Patches[:0]
			s.dirty.MarkFull()
			s.rdg.Compile(&s.workScene, s.renderer.Caps(), scene.CullGPU, vp, &s.plan)
			stats, err = s.renderer.Render(&s.workScene, &s.plan, res)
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
		s.access.flush(s.accessActive.Load(), s.conn.Surface)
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
