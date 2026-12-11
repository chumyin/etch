package rt

import (
	"errors"
	"math"
	"sync"
	"sync/atomic"
	"time"

	"github.com/ekesti/etch/gfx/geom"
	"github.com/ekesti/etch/gfx/gpu"
	"github.com/ekesti/etch/gfx/scene"
	"github.com/ekesti/etch/internal/os/content"
	"github.com/ekesti/etch/rt/hit"
	"github.com/ekesti/etch/rt/motion"
	"github.com/ekesti/etch/rt/pacing"
	"github.com/ekesti/etch/rt/probe"
	"github.com/ekesti/etch/sys/input"
)

// ErrDeviceLost mirrors GPU backend device-lost recovery signals.
var ErrDeviceLost = errors.New("gpu device lost")

// Surface is the L1 compositor owning ChannelBank, HitIndex, Router, DirtyGrid,
// Pacer, Residency, RDGCompiler, SceneStore, and L0 gpu.Renderer.
type Surface struct {
	bank         *ChannelBank
	hitIdx       *hit.Index
	router       *hit.Router
	dirty        DirtyGrid
	pacerMu      sync.Mutex // wake() may run on any goroutine and hits the pacer directly when Conn.Post is nil
	pacer        pacing.Pacer
	clockZero    time.Time
	hasClockZero bool
	lastPacerNow time.Duration
	residency    pacing.Residency
	rdg          gpu.RDGCompiler
	plan         gpu.RDGPlan
	access       *AccessSync
	renderer     gpu.Renderer
	connPtr      atomic.Pointer[content.Conn]

	store        SceneStore
	txnBuf       SceneTxn
	dirtyAccum   bool
	hasCommitted bool
	sceneMeta    SceneMeta
	curMeta      *SceneMeta
	workScene    scene.GPUScene
	dirtyRects   []geom.RectF
	vpNeeds      []ViewportNeed
	compScratch  []scene.CompositorLayer
	ovScratch    []scene.DriverOverlayLayer
	hadCompSync  bool
	hadOvSync    bool

	lastPtrValid bool
	lastPtrX     float64
	lastPtrY     float64

	events           []Event
	vpPending        []ViewportNeed
	eventSink        func(Event)
	viewportNeedSink func(ViewportNeed)
	settledChans     []ChannelID
	hoverChainTmp    []uint64

	wakeFn            atomic.Pointer[func()]
	wakeDrawableFn    func()
	postWakeFn        func()
	postFrameNowFn    func()
	defFn             func(text string, x, y float64, family string, size float64, weight int, italic bool) bool
	wakePosted        atomic.Bool
	wakeDiscrete      atomic.Bool
	frameNowPosted    atomic.Bool
	inStepFrame       atomic.Bool
	nextFrameFollowUp bool
	lastMotionHint    bool
	onEnvHook         func(input.Env, input.EnvMask)
	onEventHook       func(input.SurfaceEvent) input.EventOutcome
	onDetachHook      func()
	onAttachHook      func()

	width, height, scale                     float32
	env                                      input.Env
	res                                      gpu.Resources
	cursor                                   input.Cursor
	textInput                                input.TextInputState
	reducedMotion                            bool
	motionPaused                             bool
	motionScale                              float64
	motionStepPending                        time.Duration
	lastAccessFlush                          time.Duration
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
		access:    NewAccessSync(), renderer: r, dirtyRects: make([]geom.RectF, 0, 16),
		width: w, height: h, scale: scale,
	}
	s.postFrameNowFn = func() {
		s.frameNowPosted.Store(false)
		if c := s.connPtr.Load(); c != nil && c.Surface != nil {
			c.Surface.FrameNow()
		}
	}
	s.wakeDrawableFn = func() {
		if s.invokeWakeFn() {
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
	s.dirty.Resize(w, h)
	if r != nil {
		r.Resize(physPixels(w, scale), physPixels(h, scale), scale)
	}
	return s
}

func (s *Surface) ChannelBank() *ChannelBank  { return s.bank }
func (s *Surface) HitIndex() *hit.Index       { return s.hitIdx }
func (s *Surface) Router() *hit.Router        { return s.router }
func (s *Surface) WorkScene() *scene.GPUScene { return &s.workScene }
func (s *Surface) ActiveMeta() *SceneMeta     { return s.curMeta }
func (s *Surface) Env() input.Env             { return s.env }
func (s *Surface) Scale() float32             { return s.scale }
func (s *Surface) AccessibilityOn() bool      { return s.accessActive.Load() }

func (s *Surface) refreshAccessBounds() {
	if s == nil || !s.accessActive.Load() || !s.accessBoundsDirty || s.access == nil {
		return
	}
	s.accessBoundsDirty = false
	s.access.UpdateBounds(func(id uint64) (geom.RectF, bool) {
		if local, xfIdx, ok := s.lookupNodeGeo(id, 0, false, true); ok {
			return s.projectWithXF(xfIdx, local), true
		}
		return geom.RectF{}, false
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
	if s != nil && msg != "" {
		s.access.Announce(msg)
	}
}
func (s *Surface) Alert(msg string) {
	if s != nil && msg != "" {
		s.access.Alert(msg)
	}
}
func (s *Surface) TakeNotices() (announces, alerts []string) {
	if s == nil {
		return nil, nil
	}
	return s.access.TakeNotices()
}
func (s *Surface) DIPViewport() geom.RectF {
	return geom.RectF{
		W: float64(s.width),
		H: float64(s.height),
	}
}
func (s *Surface) RequestWake() { s.wake() }
func (s *Surface) SetWakeFunc(fn func()) {
	if fn == nil {
		s.wakeFn.Store(nil)
		return
	}
	s.wakeFn.Store(&fn)
}
func (s *Surface) invokeWakeFn() bool {
	if p := s.wakeFn.Load(); p != nil {
		(*p)()
		return true
	}
	return false
}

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
	s.requestFrame(input.FramePaced, true)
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

// BeginScene returns Surface's reusable synchronous SceneTxn bound to SceneStore,
// reset for a fresh direct-to-store frame build.
func (s *Surface) BeginScene() *SceneTxn {
	return s.store.BeginTxn(&s.txnBuf)
}

// AbortScene resets an uncommitted SceneTxn, returning any open/staged payloads to SceneStore.
func (s *Surface) AbortScene(txn *SceneTxn) {
	if txn != nil {
		txn.Reset()
	}
}

// CommitScene synchronously applies txn into L1 SceneStore, HitIndex, AccessSync, and ChannelBank.
func (s *Surface) CommitScene(txn *SceneTxn) CommitResult {
	if s == nil || txn == nil {
		return CommitResult{}
	}
	if !s.dirtyAccum {
		s.workScene.BeginPoolEpoch(scene.DirtyTrackAll)
	}
	dst := &s.sceneMeta
	res := s.store.ApplyTxn(txn, &s.workScene, dst, s.hitIdx, s.access, &s.dirty, s.dirtyAccum)
	s.curMeta = dst
	s.mergeResources(txn.Resources)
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
	if res.StructuralBindsDiff && s.curMeta != nil {
		s.bank.InstallMeta(s.curMeta, &s.workScene)
		s.bank.ReapplyActiveLeases()
	}
	if res.DropTargetsChanged && s.curMeta != nil {
		s.rebuildDropTargets(s.curMeta.DropTargets)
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
	txn := s.BeginScene()
	s.store.ingestSnapshot(txn, snap, segID)
	return s.CommitScene(txn)
}

// CreateChannel allocates or recycles a channel slot directly in L1's ChannelBank.
func (s *Surface) CreateChannel(kind ChannelKind, initial float32) ChannelID {
	if s == nil {
		return 0
	}
	return s.bank.Create(kind, initial)
}

func (s *Surface) SetChannel(id ChannelID, v float32) bool {
	if s == nil || !id.Valid() {
		return false
	}
	if !s.bank.Set(id, v) {
		return false
	}
	s.wake()
	return true
}

func (s *Surface) AnimateChannel(id ChannelID, target float32, spec AnimSpec) bool {
	if s == nil || !id.Valid() {
		return false
	}
	if !s.bank.Animate(id, target, spec) {
		return false
	}
	s.wake()
	return true
}

func (s *Surface) ReleaseChannel(id ChannelID) bool {
	if s == nil || !id.Valid() {
		return false
	}
	return s.bank.Release(id)
}

func (s *Surface) SetExpr(id ChannelID, op ExprOp, argA, argB, argT ChannelID, valA, valB float32) bool {
	if s == nil || !id.Valid() {
		return false
	}
	if !s.bank.SetExpr(id, op, argA, argB, argT, valA, valB) {
		return false
	}
	s.wake()
	return true
}

func (s *Surface) ConfigureScroll(id ChannelID, spec motion.ScrollSpec) bool {
	if s == nil || !id.Valid() {
		return false
	}
	return s.bank.ConfigureScroll(id, spec)
}

func (s *Surface) ApplyWheel(id ChannelID, delta float32, precise bool, phase input.ScrollPhase) bool {
	if s == nil || !id.Valid() {
		return false
	}
	if !s.bank.ApplyWheel(id, delta, precise, phase) {
		return false
	}
	s.wake()
	return true
}

func (s *Surface) SetChannelNotifySettle(id ChannelID, enable bool) bool {
	if s == nil || !id.Valid() {
		return false
	}
	s.bank.SetNotifySettle(id, enable)
	return true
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
		if w <= 0 || h <= 0 {
			if c := s.connPtr.Load(); c != nil && c.Surface != nil {
				sw, sh, ssc := c.Surface.Size()
				if sw > 0 && sh > 0 {
					w, h = float32(sw), float32(sh)
				}
				if sc <= 0 && ssc > 0 {
					sc = float32(ssc)
				}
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
				s.bank.ApplyWheel(chY, float32(ev.DY), ev.Precise, ev.ScrollPhase)
			}
			if chX := ChannelID(res.ScrollChX); chX.Valid() && (ev.DX != 0 || ev.ScrollPhase != input.ScrollPhaseNone) {
				s.bank.ApplyWheel(chX, float32(ev.DX), ev.Precise, ev.ScrollPhase)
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
		if s.curMeta != nil && res.HoverChanged {
			s.hoverChainTmp = s.router.HoveredChain(s.hoverChainTmp[:0])
			if s.bank.SetHoverChainMeta(s.curMeta, s.hoverChainTmp) {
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
	s.requestFrame(u, true)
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

func (s *Surface) requestFrame(urgency input.FrameUrgency, triggerWakeFn bool) {
	if p := s.wakeFn.Load(); p != nil {
		if triggerWakeFn {
			(*p)()
		}
		return
	}
	if c := s.connPtr.Load(); c != nil && c.Surface != nil {
		c.Surface.RequestFrame(urgency)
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
	if !s.dirtyAccum {
		s.workScene.BeginPoolEpoch(scene.DirtyTrackAll)
		s.workScene.FullPoolDirty = false
		s.workScene.DirtyItemRanges = s.workScene.DirtyItemRanges[:0]
		s.workScene.DirtyGlyphRanges = s.workScene.DirtyGlyphRanges[:0]
	}
	s.workScene.Patches = s.workScene.Patches[:0]
	mutated, damage := s.bank.applyMetaToScene(s.curMeta, &s.workScene, &s.dirty, false)
	xfMutated := s.bank.AnyXFMutated()
	if probeOn {
		animDur = time.Since(animStart)
	}
	if hadCommits {
		s.store.FlushLocalDamage(&s.workScene, &s.dirty)
	}
	if (hadCommits || xfMutated) && s.lastPtrValid && s.curMeta != nil {
		vp := geom.RectF{W: float64(s.width), H: float64(s.height)}
		hres := s.router.RefreshHover(s.lastPtrX, s.lastPtrY, s.hitIdx, s.workScene.Transforms, s.workScene.Clips, vp)
		if hres.HoverChanged {
			s.hoverChainTmp = s.router.HoveredChain(s.hoverChainTmp[:0])
			if s.bank.SetHoverChainMeta(s.curMeta, s.hoverChainTmp) {
				s.dirtyRender = true
				anim2 := s.bank.StepAll(0, s.reducedMotion)
				mut2, dmg2 := s.bank.applyMetaToScene(s.curMeta, &s.workScene, &s.dirty, false)
				xfMutated = xfMutated || s.bank.AnyXFMutated()
				if !s.motionPaused {
					animating = animating || anim2
				}
				motionHint = animating || scrollActive || l2FollowUp
				mutated += mut2
				if dmg2.W > 0 && dmg2.H > 0 {
					damage = unionRectF(damage, dmg2)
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

	if !s.dirtyRender && !bankChanged && mutated == 0 && damage.W <= 0 && !s.forceRender {
		s.dirtyAccum = false
		s.IdleSkips++
		s.syncMotionHint(motionHint)
		if animating || l2FollowUp || s.bank.HasPendingChanges() {
			s.requestFrame(input.FramePaced, l2FollowUp || s.bank.HasPendingChanges() || s.bank.HasImmediateMotion())
		} else {
			if s.pendingAccessFlush || !s.accessActive.Load() {
				s.syncAccess(now, false)
			}
			s.applyResidency(now)
		}
		s.flushSettledEvents()
		return false, nil
	}

	s.pacerMu.Lock()
	s.pacer.BeginFrame(now, 0)
	s.pacerMu.Unlock()
	s.syncMotionHint(motionHint)
	s.dirtyRender, s.forceRender = false, false

	scheduleFollowUp := func(retry bool) {
		if animating || l2FollowUp || s.dirtyRender || s.bank.HasPendingChanges() || retry {
			var u input.FrameUrgency
			if animating || l2FollowUp {
				u = input.FramePaced
			} else {
				u = s.requestUrgency()
			}
			s.requestFrame(u, l2FollowUp || s.dirtyRender || s.bank.HasPendingChanges() || retry || s.bank.HasImmediateMotion())
		}
	}

	if s.renderer != nil && s.curMeta != nil {
		if s.hasConn.Load() {
			if !s.firstPresented && !s.layoutMatchesSurface() {
				s.dirtyRender = true
				s.requestFrame(s.requestUrgency(), true)
				s.pacerMu.Lock()
				s.pacer.EndFrame(now + time.Since(stepWallStart))
				s.pacerMu.Unlock()
				s.flushSettledEvents()
				return false, nil
			}
		}
		compileDur, renderDur, presentDur, err = s.renderCurrentTimed(probeOn)
		if err != nil {
			skipped := errors.Is(err, gpu.ErrFrameSkipped)
			if skipped {
				s.dirtyRender = true
			} else {
				s.dirtyAccum = false
			}
			s.pacerMu.Lock()
			s.pacer.EndFrame(now + time.Since(stepWallStart))
			s.pacerMu.Unlock()
			scheduleFollowUp(skipped)
			s.flushSettledEvents()
			return false, err
		}
		s.dirtyAccum = false
	} else {
		s.dirtyAccum = false
	}
	s.FramesRendered++
	s.pacerMu.Lock()
	s.pacer.EndFrame(now + time.Since(stepWallStart))
	s.pacerMu.Unlock()
	var accessStart time.Time
	if probeOn {
		accessStart = time.Now()
	}
	s.syncPlatformAndViewports(now, motionHint)
	s.flushSettledEvents()
	if probeOn {
		accessDur = time.Since(accessStart)
		s.recordProbeStepFrame(now, frameStart, animDur, compileDur, renderDur, presentDur, accessDur, hadCommits, bankChanged, mutated, damage)
	}
	scheduleFollowUp(false)
	return true, nil
}

func (s *Surface) layoutMatchesSurface() bool {
	if s.curMeta == nil {
		return false
	}
	if s.workScene.LayoutWidth <= 0 || s.workScene.LayoutHeight <= 0 {
		return true
	}
	return math.Abs(float64(s.workScene.LayoutWidth-s.width)) <= 1 &&
		math.Abs(float64(s.workScene.LayoutHeight-s.height)) <= 1 &&
		math.Abs(float64(s.workScene.Scale-s.scale)) <= 0.01
}

// SetEventSink registers a synchronous L1->L2 event callback.
// When nil, events fall back to buffering for DrainEvents.
func (s *Surface) SetEventSink(fn func(Event)) {
	if s != nil {
		s.eventSink = fn
	}
}

// SetViewportNeedSink registers a synchronous L1->L2 viewport prefetch callback.
// When nil, viewport needs fall back to buffering for DrainViewportNeeds.
func (s *Surface) SetViewportNeedSink(fn func(ViewportNeed)) {
	if s != nil {
		s.viewportNeedSink = fn
	}
}

func (s *Surface) DrainEvents(dst []Event) []Event {
	if len(s.events) == 0 {
		return dst
	}
	dst = append(dst, s.events...)
	clear(s.events)
	s.events = s.events[:0]
	return dst
}

func (s *Surface) DrainViewportNeeds(dst []ViewportNeed) []ViewportNeed {
	if len(s.vpPending) == 0 {
		return dst
	}
	dst = append(dst, s.vpPending...)
	s.vpPending = s.vpPending[:0]
	return dst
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
	if devR, ok := s.renderer.(interface{ SetDevItemToNode([]uint64) }); ok && s.curMeta != nil {
		devR.SetDevItemToNode(s.curMeta.DevItemToNode)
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
		if c := s.connPtr.Load(); c != nil && c.Ready != nil {
			c.Ready()
		}
	}
	return compileDur, renderDur, presentDur, nil
}

func (s *Surface) syncPlatformAndViewports(now time.Duration, scrollOrMotion bool) {
	if s.curMeta != nil {
		s.vpNeeds = s.bank.ViewportNeedsMeta(s.curMeta, s.vpNeeds[:0])
		for _, n := range s.vpNeeds {
			s.pushViewportNeed(n)
		}
	}
	c := s.connPtr.Load()
	if c == nil {
		return
	}
	if c.SyncCompositor != nil {
		if len(s.workScene.CompositorLayers) > 0 {
			s.compScratch = s.projectCompositorLayers(s.compScratch[:0], s.workScene.CompositorLayers)
			c.SyncCompositor(s.compScratch)
			s.hadCompSync = true
		} else if s.hadCompSync {
			c.SyncCompositor(nil)
			s.hadCompSync = false
		}
	}
	if c.SyncOverlays != nil && s.curMeta != nil {
		if len(s.curMeta.DriverOverlays) > 0 {
			s.ovScratch = s.projectDriverOverlays(s.ovScratch[:0], s.curMeta.DriverOverlays)
			c.SyncOverlays(s.ovScratch)
			s.hadOvSync = true
		} else if s.hadOvSync {
			c.SyncOverlays(nil)
			s.hadOvSync = false
		}
	}
	s.syncAccess(now, scrollOrMotion)
}

func (s *Surface) projectCompositorLayers(dst []scene.CompositorLayer, src []scene.CompositorLayer) []scene.CompositorLayer {
	for _, cl := range src {
		if cl.XFIdx != 0 && int(cl.XFIdx) < len(s.workScene.Transforms) {
			xf := s.workScene.Transforms[cl.XFIdx]
			if pr, ok := scene.ProjectRectH(xf, cl.Rect); ok {
				cl.Rect = pr
			}
			if cl.Flags&scene.CompositorFlagClipped != 0 {
				if pr, ok := scene.ProjectRectH(xf, cl.Clip); ok {
					cl.Clip = pr
				}
			}
		}
		dst = append(dst, cl)
	}
	return dst
}

func (s *Surface) projectDriverOverlays(dst []scene.DriverOverlayLayer, src []scene.DriverOverlayLayer) []scene.DriverOverlayLayer {
	for _, ov := range src {
		if ov.XFIdx != 0 && int(ov.XFIdx) < len(s.workScene.Transforms) {
			xf := s.workScene.Transforms[ov.XFIdx]
			if pr, ok := scene.ProjectRectH(xf, ov.Rect); ok {
				ov.Rect = pr
			}
			if ov.HasClip {
				if pr, ok := scene.ProjectRectH(xf, ov.ClipRect); ok {
					ov.ClipRect = pr
				}
			}
		}
		dst = append(dst, ov)
	}
	return dst
}

func (s *Surface) syncAccess(now time.Duration, scrollOrMotion bool) {
	c := s.connPtr.Load()
	if c == nil || c.Surface == nil {
		return
	}
	const accessThrottleInterval = 100 * time.Millisecond
	active := s.accessActive.Load()
	if !active {
		s.hasAccessFlushed = false
		s.pendingAccessFlush = false
		s.access.flush(false, c.Surface)
		return
	}
	if scrollOrMotion && s.hasAccessFlushed && now-s.lastAccessFlush < accessThrottleInterval {
		s.pendingAccessFlush = true
		return
	}
	s.refreshAccessBounds()
	s.access.flush(true, c.Surface)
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
	if s.eventSink != nil {
		s.eventSink(ev)
		return
	}
	s.events = append(s.events, ev)
}
func (s *Surface) pushViewportNeed(vp ViewportNeed) {
	if s.viewportNeedSink != nil {
		s.viewportNeedSink(vp)
		return
	}
	s.vpPending = append(s.vpPending, vp)
}
func (s *Surface) flushSettledEvents() {
	for i := 0; i < len(s.settledChans); i++ {
		s.pushEvent(Event{Kind: EventKindChannelSettled, Channel: s.settledChans[i]})
	}
	s.settledChans = s.settledChans[:0]
}

func (s *Surface) wake() {
	s.wakeWithUrgency(false)
}

func (s *Surface) wakeWithUrgency(discrete bool) {
	if s.inStepFrame.Load() {
		return
	}
	if s.invokeWakeFn() {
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
