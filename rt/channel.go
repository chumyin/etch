package rt

import (
	"math"
	"slices"
	"sync/atomic"
	"time"

	"github.com/ekesti/etch/gfx/geom"
	"github.com/ekesti/etch/gfx/scene"
	"github.com/ekesti/etch/rt/motion"
	"github.com/ekesti/etch/sys/input"
)

// channelSlot is 100% Go-pointer-free so ChannelBank.slots triggers zero GC scan work.
type channelSlot struct {
	gen, kindVal, exprOpVal, scrollIdx int32
	alive, active, dirty, notifySettle bool
	kind                               ChannelKind
	exprOp                             ExprOp
	value, prevValue                   float32
	exprArgA, exprArgB, exprArgT       ChannelID
	exprValA, exprValB                 float32
	spring                             motion.SpringState
	tween                              motion.TweenState
	trans                              motion.TransitionState
}

type retireKind uint8

const (
	retireChannel retireKind = iota
	retireParam
)

type retireEntry struct {
	frame uint64
	kind  retireKind
	val   uint32
}

type hoverLease struct {
	nodeID     uint64
	nodeGen    uint32
	bindIdx    int
	leasedID   scene.ParamID
	spring     motion.SpringState
	target     float32
	lastColor  [4]float32
	hasApplied bool
}

type flipEntry struct {
	key     uint64
	bounds  geom.RectF
	bindIdx int
}

type activeFLIP struct {
	key              uint64
	bindIdx          int
	startDX, startDY float32
	spring           motion.SpringState
}

// ChannelBank owns L1's flat pointer-free channel slots, topological ChanExpr graph,
// Transient Hover Leases, 1.25x glyph scale-lock state, L1 FLIP transitions, and
// 3-frame swapchain retirement leases.
type ChannelBank struct {
	slots      []channelSlot // index 0 reserved sentinel; ZERO Go pointers
	pubVals    atomic.Pointer[[]atomic.Uint64]
	freeSlots  []uint32
	activeList []uint32
	inActive   []bool
	changed    []uint32

	// ScrollState contains SnapPoints []float32 so it lives outside pointer-free slots.
	scrolls     []motion.ScrollState
	freeScrolls []int32

	exprOrder []uint32
	topoDirty bool
	topoState []uint8

	xfDirtyGen       []uint32
	xfStepGen        uint32
	parentXFBinds    []int
	flipMutatedSlots []uint16

	hoverBindByNode     map[uint64]int
	hoverLeases         []hoverLease
	hoverChanBindByNode map[uint64]int
	activeHoverChans    []uint64
	leasePool           []scene.ParamID
	nextLeaseID         scene.ParamID

	directBinds  []int
	scrollBinds  []int
	boundSnap    uint64
	boundApplied bool

	lockedScales map[uint32]float32
	prevXFBounds map[uint32]geom.RectF
	flipPrev     map[uint64]flipEntry
	flipCurr     map[uint64]flipEntry
	flips        []activeFLIP

	retireRing      []retireEntry
	retiredChannels []ChannelID
	settledChannels []ChannelID
	frameSeq        uint64

	ActiveChannelCount int
	ActiveHoverLeases  int
	DroppedStaleBinds  uint64
}

// NewChannelBank creates a ChannelBank with reserved slot 0.
func NewChannelBank() *ChannelBank {
	b := &ChannelBank{
		slots:           make([]channelSlot, 1, 64),
		inActive:        make([]bool, 1, 64),
		scrolls:         make([]motion.ScrollState, 1, 8),
		hoverBindByNode:     make(map[uint64]int, 32),
		hoverChanBindByNode: make(map[uint64]int, 16),
		nextLeaseID:         50000,
		lockedScales:    make(map[uint32]float32, 16),
		prevXFBounds:    make(map[uint32]geom.RectF, 16),
		flipPrev:        make(map[uint64]flipEntry, 32),
		flipCurr:        make(map[uint64]flipEntry, 32),
	}
	pub := make([]atomic.Uint64, 256)
	b.pubVals.Store(&pub)
	return b
}

func (b *ChannelBank) ensurePubVals(minLen int) {
	pv := b.pubVals.Load()
	if pv != nil && minLen <= len(*pv) {
		return
	}
	oldLen := 0
	if pv != nil {
		oldLen = len(*pv)
	}
	next := make([]atomic.Uint64, max(minLen, oldLen*2, 256))
	if pv != nil {
		for i := range *pv {
			next[i].Store((*pv)[i].Load())
		}
	}
	b.pubVals.Store(&next)
}

func (b *ChannelBank) publishSlot(slot uint32) {
	if int(slot) >= len(b.slots) {
		return
	}
	s := &b.slots[slot]
	var v uint64
	if s.alive && s.gen > 0 {
		v = (uint64(uint32(s.gen)) << 32) | uint64(math.Float32bits(s.value))
	}
	if pv := b.pubVals.Load(); pv != nil && int(slot) < len(*pv) {
		(*pv)[slot].Store(v)
	}
}

// FrameSeq returns the monotonic frame retirement tick.
func (b *ChannelBank) FrameSeq() uint64 { return b.frameSeq }

// HasPendingChanges reports whether any channel slot or expression mutated its value in the current step.
func (b *ChannelBank) HasPendingChanges() bool { return b != nil && len(b.changed) > 0 }

// HasImmediateMotion reports whether any active animation requires display-rate ticks
// (excludes ambient-paced Tween tracks so headless/test loops can rest between samples).
func (b *ChannelBank) HasImmediateMotion() bool {
	if b == nil {
		return false
	}
	if len(b.flips) > 0 {
		return true
	}
	for i := range b.hoverLeases {
		if b.hoverLeases[i].spring.Active {
			return true
		}
	}
	for _, slot := range b.activeList {
		if int(slot) >= len(b.slots) {
			continue
		}
		s := &b.slots[slot]
		if !s.alive || !s.active {
			continue
		}
		if s.kind == ChanTween && s.tween.IsAmbientPaced() {
			continue
		}
		return true
	}
	return false
}

// RetireFrame advances the retirement clock and frees slots/params past the 3-frame lease.
func (b *ChannelBank) RetireFrame() {
	b.frameSeq++
	keep := b.retireRing[:0]
	for _, r := range b.retireRing {
		if b.frameSeq < r.frame {
			keep = append(keep, r)
			continue
		}
		if r.kind == retireChannel {
			slot := r.val
			if int(slot) > 0 && int(slot) < len(b.slots) {
				s := &b.slots[slot]
				if s.scrollIdx > 0 {
					b.scrolls[s.scrollIdx] = motion.ScrollState{}
					b.freeScrolls = append(b.freeScrolls, s.scrollIdx)
				}
				nextGen := (s.gen + 1) & 0xFFF
				if nextGen == 0 {
					nextGen = 1
				}
				*s = channelSlot{gen: nextGen}
				b.publishSlot(slot)
				b.freeSlots = append(b.freeSlots, slot)
				b.retiredChannels = append(b.retiredChannels, MakeChannelID(slot, uint32(nextGen)))
			}
		} else {
			b.leasePool = append(b.leasePool, scene.ParamID(r.val))
		}
	}
	b.retireRing = keep
}

// TakeRetiredChannels appends newly recycled ChannelIDs to dst and clears the buffer.
func (b *ChannelBank) TakeRetiredChannels(dst []ChannelID) []ChannelID {
	dst = append(dst, b.retiredChannels...)
	b.retiredChannels = b.retiredChannels[:0]
	return dst
}

// SetNotifySettle arms or disarms a one-shot settle event when id becomes inactive.
func (b *ChannelBank) SetNotifySettle(id ChannelID, enable bool) {
	s, _ := b.resolve(id)
	if s == nil {
		return
	}
	if !enable {
		s.notifySettle = false
		return
	}
	if !s.active {
		s.notifySettle = false
		b.settledChannels = append(b.settledChannels, id)
		return
	}
	s.notifySettle = true
}

// TakeSettledChannels appends channels that settled since the last drain to dst and clears the buffer.
func (b *ChannelBank) TakeSettledChannels(dst []ChannelID) []ChannelID {
	dst = append(dst, b.settledChannels...)
	b.settledChannels = b.settledChannels[:0]
	return dst
}

// HasHoverChannelBinds reports whether the current snapshot declares any Group/HoverFloat bindings.
func (b *ChannelBank) HasHoverChannelBinds() bool {
	return b != nil && len(b.hoverChanBindByNode) > 0
}

func (b *ChannelBank) markXFDirty(slot uint32) {
	if slot != 0 && int(slot) < len(b.xfDirtyGen) {
		b.xfDirtyGen[slot] = b.xfStepGen
	}
}

func (b *ChannelBank) isXFDirty(slot uint16) bool {
	return slot != 0 && int(slot) < len(b.xfDirtyGen) && b.xfDirtyGen[slot] == b.xfStepGen
}

// XFWasMutated reports whether transform slot changed during the most recent ApplyToScene call.
func (b *ChannelBank) XFWasMutated(slot uint16) bool {
	return b != nil && b.xfStepGen != 0 && b.isXFDirty(slot)
}

// EnsureSlot registers a pre-assigned ChannelID allocated wait-free by L2.
func (b *ChannelBank) EnsureSlot(id ChannelID, kind ChannelKind, initial float32) {
	if !id.Valid() {
		return
	}
	slot := int(id.Slot())
	if slot >= len(b.slots) {
		grow := make([]channelSlot, slot+1)
		copy(grow, b.slots)
		b.slots = grow
		growAct := make([]bool, slot+1)
		copy(growAct, b.inActive)
		b.inActive = growAct
	}
	b.ensurePubVals(len(b.slots))
	s := &b.slots[slot]
	if s.alive && uint32(s.gen) == id.Gen() {
		return
	}
	b.initSlot(uint32(slot), id.Gen(), kind, initial)
}

// Create allocates or recycles a channel slot with initial value and returns its ChannelID.
func (b *ChannelBank) Create(kind ChannelKind, initial float32) ChannelID {
	var slot uint32
	if n := len(b.freeSlots); n > 0 {
		slot = b.freeSlots[n-1]
		b.freeSlots = b.freeSlots[:n-1]
	} else {
		slot = uint32(len(b.slots))
		b.slots = append(b.slots, channelSlot{gen: 1})
		b.inActive = append(b.inActive, false)
	}
	b.ensurePubVals(len(b.slots))
	gen := uint32(b.slots[slot].gen)
	if gen == 0 {
		gen = 1
	}
	b.initSlot(slot, gen, kind, initial)
	return MakeChannelID(slot, gen)
}

func (b *ChannelBank) initSlot(slot, gen uint32, kind ChannelKind, initial float32) {
	s := &b.slots[slot]
	if s.scrollIdx > 0 {
		b.scrolls[s.scrollIdx] = motion.ScrollState{}
		b.freeScrolls = append(b.freeScrolls, s.scrollIdx)
	}
	var scrollIdx int32
	if kind == ChanScroll {
		scrollIdx = b.allocScroll()
	}
	*s = channelSlot{
		gen:       int32(gen),
		alive:     true,
		kind:      kind,
		value:     initial,
		prevValue: initial,
		scrollIdx: scrollIdx,
	}
	if kind == ChanExpr {
		b.topoDirty = true
	}
	b.publishSlot(slot)
}

// Release retires a channel through the 3-frame GPU swapchain RetireRing.
func (b *ChannelBank) Release(id ChannelID) bool {
	s, slot := b.resolve(id)
	if s == nil {
		return false
	}
	s.alive, s.active, s.notifySettle = false, false, false
	b.publishSlot(slot)
	if s.kind == ChanExpr {
		b.topoDirty = true
	}
	b.retireRing = append(b.retireRing, retireEntry{frame: b.frameSeq + RetireFrames, kind: retireChannel, val: slot})
	return true
}

// Valid reports whether id currently resolves to a live generation-matching slot.
func (b *ChannelBank) Valid(id ChannelID) bool {
	_, ok := b.Value(id)
	return ok
}

// Value returns the current scalar value and validity of id wait-free.
func (b *ChannelBank) Value(id ChannelID) (float32, bool) {
	if b == nil || !id.Valid() {
		return 0, false
	}
	pv := b.pubVals.Load()
	slot := int(id.Slot())
	if pv == nil || slot >= len(*pv) {
		return 0, false
	}
	packed := (*pv)[slot].Load()
	if packed>>32 != uint64(id.Gen()) {
		return 0, false
	}
	return math.Float32frombits(uint32(packed)), true
}

// Set assigns an immediate scalar value on a channel, stopping active motion.
func (b *ChannelBank) Set(id ChannelID, v float32) bool {
	s, slot := b.resolve(id)
	if s == nil {
		return false
	}
	s.active, s.spring.Active, s.tween.Active, s.trans.Active = false, false, false, false
	s.spring.Value, s.spring.Target, s.spring.Velocity = float64(v), float64(v), 0
	s.trans.From, s.trans.Target, s.trans.Value, s.trans.Elapsed, s.trans.Initialized = v, v, v, 0, true
	if s.kind == ChanScroll && s.scrollIdx > 0 {
		sc := &b.scrolls[s.scrollIdx]
		sc.Offset, sc.Target, sc.Velocity = v, v, 0
		sc.WheelSmoothing, sc.Bouncing, sc.Flinging = false, false, false
	}
	if s.value != v {
		s.prevValue, s.value, s.dirty = s.value, v, true
		b.publishSlot(slot)
		b.markChanged(slot)
	}
	return true
}

// Animate starts a zero-allocation Spring, Tween, or Transition on id.
func (b *ChannelBank) Animate(id ChannelID, target float32, spec AnimSpec) bool {
	s, slot := b.resolve(id)
	if s == nil {
		return false
	}
	switch spec.Kind {
	case ChanSpring:
		s.kind = ChanSpring
		if !s.spring.Active {
			s.spring = motion.NewSpringState(float64(s.value), spec.Spring)
		}
		s.spring.SetTarget(float64(target), spec.Spring)
		s.active = s.spring.Active
		if !s.active {
			if nv := float32(s.spring.Value); nv != s.value {
				s.prevValue, s.value = s.value, nv
				b.publishSlot(slot)
			}
		}
	case ChanTween:
		s.kind = ChanTween
		s.tween.Start(s.value, target, spec.Tween)
		s.active = s.tween.Active
		if !s.active && s.tween.Value != s.value {
			s.prevValue, s.value = s.value, s.tween.Value
			b.publishSlot(slot)
		}
	case ChanTransition:
		s.kind = ChanTransition
		if !s.trans.Initialized {
			s.trans = motion.TransitionState{From: s.value, Target: s.value, Value: s.value, Initialized: true}
		}
		s.trans.SetTarget(target, spec.Transition)
		s.active = s.trans.Active
		if !s.active && s.trans.Value != s.value {
			s.prevValue, s.value = s.value, s.trans.Value
			b.publishSlot(slot)
		}
	default:
		return b.Set(id, target)
	}
	s.dirty = true
	b.markChanged(slot)
	b.markActive(slot)
	return true
}

// ConfigureScroll configures a ChanScroll channel's bounds and spec.
func (b *ChannelBank) ConfigureScroll(id ChannelID, spec motion.ScrollSpec) bool {
	s, slot := b.resolve(id)
	if s == nil || s.kind != ChanScroll || s.scrollIdx <= 0 {
		return false
	}
	sc := &b.scrolls[s.scrollIdx]
	prev := sc.Offset
	sc.Configure(spec)
	if sc.Offset != prev {
		s.prevValue, s.value, s.dirty = prev, sc.Offset, true
		b.publishSlot(slot)
		b.markChanged(slot)
		return true
	}
	return false
}

// ApplyWheel feeds a wheel event delta into a ChanScroll slot.
func (b *ChannelBank) ApplyWheel(id ChannelID, delta float32, precise bool, phase input.ScrollPhase) bool {
	s, slot := b.resolve(id)
	if s == nil || s.kind != ChanScroll || s.scrollIdx <= 0 {
		return false
	}
	sc := &b.scrolls[s.scrollIdx]
	active := sc.ApplyWheel(delta, precise, phase)
	if sc.Offset != s.value || active {
		s.prevValue, s.value, s.dirty, s.active = s.value, sc.Offset, true, active
		b.publishSlot(slot)
		b.markChanged(slot)
		if active {
			b.markActive(slot)
		}
	}
	return active
}

// SetExpr binds a topological ChanExpr slot (`value = op(argA, argB, argT)`).
func (b *ChannelBank) SetExpr(id ChannelID, op ExprOp, argA, argB, argT ChannelID, valA, valB float32) bool {
	s, slot := b.resolve(id)
	if s == nil {
		return false
	}
	s.kind, s.exprOp = ChanExpr, op
	s.exprArgA, s.exprArgB, s.exprArgT = argA, argB, argT
	s.exprValA, s.exprValB = valA, valB
	s.dirty, b.topoDirty = true, true
	b.markChanged(slot)
	return true
}

// InstallSnapshot indexes binds once upon L2->L1 FrameSnapshot publish and detects
// L1-owned FLIP layout transitions (`FLIPKey != 0`) without calling L2.
func (b *ChannelBank) InstallSnapshot(snap *FrameSnapshot) {
	if snap == nil || (snap.SnapGen == b.boundSnap && b.boundSnap != 0) {
		return
	}
	b.boundSnap, b.boundApplied = snap.SnapGen, false
	clear(b.hoverBindByNode)
	clear(b.flipCurr)
	b.directBinds, b.scrollBinds = b.directBinds[:0], b.scrollBinds[:0]
	b.parentXFBinds = b.parentXFBinds[:0]
	clear(b.hoverChanBindByNode)

	for i := range snap.ChannelBinds {
		cb := &snap.ChannelBinds[i]
		if cb.TargetKind == TargetHoverChannel {
			if cb.NodeID != 0 && cb.Channel.Valid() {
				b.hoverChanBindByNode[cb.NodeID] = i
			}
			continue
		}
		hasCh := cb.Channel != 0 || cb.ChannelY != 0 || cb.ChannelScale != 0 || cb.ChannelRot != 0 || cb.ParentXF != 0
		if cb.EventMask != EventDirect && !hasCh && cb.NodeID != 0 {
			b.hoverBindByNode[cb.NodeID] = i
		}
		if hasCh {
			b.directBinds = append(b.directBinds, i)
			if cb.TargetKind == TargetTransform2D && cb.ParentXF != 0 {
				b.parentXFBinds = append(b.parentXFBinds, i)
			}
			if s, _ := b.resolve(cb.Channel); s != nil && s.kind == ChanScroll {
				b.scrollBinds = append(b.scrollBinds, i)
			} else if sY, _ := b.resolve(cb.ChannelY); sY != nil && sY.kind == ChanScroll {
				b.scrollBinds = append(b.scrollBinds, i)
			}
		}
		if cb.FLIPKey != 0 && cb.TargetKind == TargetTransform2D && cb.TargetSlot != 0 {
			b.flipCurr[cb.FLIPKey] = flipEntry{key: cb.FLIPKey, bounds: cb.Bounds, bindIdx: i}
			if cb.HasFLIPSpec && cb.FLIPInstant {
				kept := b.flips[:0]
				for _, fl := range b.flips {
					if fl.key != cb.FLIPKey {
						kept = append(kept, fl)
					}
				}
				b.flips = kept
			} else if prev, ok := b.flipPrev[cb.FLIPKey]; ok {
				dx, dy := float32(prev.bounds.X-cb.Bounds.X), float32(prev.bounds.Y-cb.Bounds.Y)
				if math.Abs(float64(dx)) > 0.5 || math.Abs(float64(dy)) > 0.5 {
					spec := motion.SpringSpec{Stiffness: 320, Damping: 32, Mass: 1}
					if cb.HasFLIPSpec {
						spec = motion.SpringSpec{
							Stiffness: float64(cb.SpringStiffness),
							Damping:   float64(cb.SpringDamping),
							Mass:      float64(cb.SpringMass),
						}
					}
					sp := motion.NewSpringState(1.0, spec)
					sp.SetTarget(0, sp.Spec)
					updated := false
					for fi := range b.flips {
						if b.flips[fi].key == cb.FLIPKey {
							b.flips[fi] = activeFLIP{key: cb.FLIPKey, bindIdx: i, startDX: dx, startDY: dy, spring: sp}
							updated = true
							break
						}
					}
					if !updated {
						b.flips = append(b.flips, activeFLIP{key: cb.FLIPKey, bindIdx: i, startDX: dx, startDY: dy, spring: sp})
					}
				}
			}
		}
	}
	keptFlips := b.flips[:0]
	for _, fl := range b.flips {
		entry, ok := b.flipCurr[fl.key]
		if !ok || entry.bindIdx < 0 || entry.bindIdx >= len(snap.ChannelBinds) {
			continue
		}
		cb := &snap.ChannelBinds[entry.bindIdx]
		if cb.TargetKind != TargetTransform2D || cb.TargetSlot == 0 || cb.FLIPKey != fl.key {
			continue
		}
		fl.bindIdx = entry.bindIdx
		keptFlips = append(keptFlips, fl)
	}
	b.flips = keptFlips
	kept := b.hoverLeases[:0]
	for _, hl := range b.hoverLeases {
		bindIdx, ok := b.hoverBindByNode[hl.nodeID]
		if !ok || snap.ChannelBinds[bindIdx].NodeGen != hl.nodeGen {
			if hl.leasedID != 0 {
				b.retireLeaseParam(hl.leasedID)
			}
			continue
		}
		hl.bindIdx = bindIdx
		kept = append(kept, hl)
	}
	b.hoverLeases = kept
	if len(b.hoverChanBindByNode) == 0 {
		b.activeHoverChans = b.activeHoverChans[:0]
	} else if len(b.activeHoverChans) > 0 {
		keptActiveHover := b.activeHoverChans[:0]
		for _, nid := range b.activeHoverChans {
			if _, alive := b.hoverChanBindByNode[nid]; alive {
				keptActiveHover = append(keptActiveHover, nid)
			}
		}
		b.activeHoverChans = keptActiveHover
	}
	b.flipPrev, b.flipCurr = b.flipCurr, b.flipPrev
}

// SetHoverTarget notifies L1's Transient Hover Leasing of the currently hovered node.
func (b *ChannelBank) SetHoverTarget(snap *FrameSnapshot, hoveredNode uint64, hoveredGen uint32) bool {
	if hoveredNode == 0 {
		return b.setHoverChainWithGen(snap, nil, hoveredGen)
	}
	var one [1]uint64
	one[0] = hoveredNode
	return b.setHoverChainWithGen(snap, one[:], hoveredGen)
}

// SetHoverChain updates Transient Hover Leasing for the top hovered node and drives
// Group/HoverFloat ChannelBinds for any node present anywhere in hoveredChain.
func (b *ChannelBank) SetHoverChain(snap *FrameSnapshot, hoveredChain []uint64) bool {
	return b.setHoverChainWithGen(snap, hoveredChain, 0)
}

func (b *ChannelBank) setHoverChainWithGen(snap *FrameSnapshot, hoveredChain []uint64, hoveredGen uint32) bool {
	if snap == nil {
		return false
	}
	woke := false
	for i := range b.hoverLeases {
		hl := &b.hoverLeases[i]
		target := float32(0)
		for _, nid := range hoveredChain {
			if nid != 0 && hl.nodeID == nid {
				target = 1
				break
			}
		}
		if hl.target != target {
			hl.target = target
			hl.spring.SetTarget(float64(target), hl.spring.Spec)
			woke = true
		}
	}
	for i, nid := range hoveredChain {
		if nid == 0 {
			continue
		}
		bindIdx, ok := b.hoverBindByNode[nid]
		if !ok || bindIdx >= len(snap.ChannelBinds) {
			continue
		}
		already := false
		for j := range b.hoverLeases {
			if b.hoverLeases[j].nodeID == nid {
				already = true
				break
			}
		}
		if already {
			continue
		}
		cb := snap.ChannelBinds[bindIdx]
		if i == 0 && hoveredGen != 0 && cb.NodeGen != hoveredGen {
			b.DroppedStaleBinds++
			continue
		}
		spec := motion.SpringSpec{Stiffness: float64(cb.SpringStiffness), Damping: float64(cb.SpringDamping), Mass: float64(cb.SpringMass)}
		if spec.Stiffness <= 0 {
			spec = motion.SpringSpec{Instant: true}
		}
		sp := motion.NewSpringState(0, spec)
		sp.SetTarget(1, spec)
		b.hoverLeases = append(b.hoverLeases, hoverLease{
			nodeID: nid, nodeGen: cb.NodeGen, bindIdx: bindIdx,
			leasedID: b.allocLeaseParam(), spring: sp, target: 1, lastColor: cb.FromColor,
		})
		woke = true
	}
	b.ActiveHoverLeases = len(b.hoverLeases)

	if len(b.hoverChanBindByNode) > 0 {
		keptActive := b.activeHoverChans[:0]
		for _, nid := range b.activeHoverChans {
			if slices.Contains(hoveredChain, nid) {
				keptActive = append(keptActive, nid)
				continue
			}
			if bindIdx, ok := b.hoverChanBindByNode[nid]; ok && bindIdx < len(snap.ChannelBinds) {
				b.driveHoverChannel(&snap.ChannelBinds[bindIdx], false)
				woke = true
			}
		}
		b.activeHoverChans = keptActive
		for _, nid := range hoveredChain {
			if nid == 0 {
				continue
			}
			bindIdx, ok := b.hoverChanBindByNode[nid]
			if !ok || bindIdx >= len(snap.ChannelBinds) {
				continue
			}
			if !slices.Contains(b.activeHoverChans, nid) {
				b.activeHoverChans = append(b.activeHoverChans, nid)
				b.driveHoverChannel(&snap.ChannelBinds[bindIdx], true)
				woke = true
			}
		}
	}
	return woke
}

func (b *ChannelBank) driveHoverChannel(cb *ChannelBind, hovered bool) {
	target := float32(0)
	if hovered {
		target = 1
	}
	if cb.SpringStiffness <= 0 {
		b.Set(cb.Channel, target)
		return
	}
	b.Animate(cb.Channel, target, AnimSpec{
		Kind:   ChanSpring,
		Spring: motion.SpringSpec{Stiffness: float64(cb.SpringStiffness), Damping: float64(cb.SpringDamping), Mass: float64(cb.SpringMass)},
	})
}

// StepAll advances active channels, topological ChanExpr nodes, transient hover leases,
// and L1 FLIP springs, returning whether another animation frame is active.
func (b *ChannelBank) StepAll(dt time.Duration, reducedMotion bool) bool {
	if b.topoDirty {
		b.rebuildTopo()
	}
	dtSec := dt.Seconds()
	stillActive := false
	keptActive := b.activeList[:0]
	for _, slot := range b.activeList {
		if int(slot) >= len(b.slots) {
			continue
		}
		s := &b.slots[slot]
		if !s.alive || !s.active {
			b.inActive[slot] = false
			continue
		}
		prev := s.value
		switch s.kind {
		case ChanSpring:
			s.spring.Step(dtSec, reducedMotion)
			s.active, s.value = s.spring.Active, float32(s.spring.Value)
		case ChanTween:
			s.tween.Step(dt, reducedMotion)
			s.active, s.value = s.tween.Active, s.tween.Value
		case ChanTransition:
			s.trans.Step(dt, reducedMotion)
			s.active, s.value = s.trans.Active, s.trans.Value
		case ChanScroll:
			if s.scrollIdx > 0 {
				sc := &b.scrolls[s.scrollIdx]
				s.active, s.value = sc.Step(dtSec, reducedMotion), sc.Offset
			} else {
				s.active = false
			}
		default:
			s.active = false
		}
		if s.value != prev {
			s.prevValue, s.dirty = prev, true
			b.publishSlot(slot)
			b.markChanged(slot)
		}
		if s.active {
			stillActive = true
			keptActive = append(keptActive, slot)
		} else {
			b.inActive[slot] = false
			if s.notifySettle {
				s.notifySettle = false
				b.settledChannels = append(b.settledChannels, MakeChannelID(slot, uint32(s.gen)))
			}
		}
	}
	b.activeList = keptActive
	b.ActiveChannelCount = len(b.activeList)

	for _, slot := range b.exprOrder {
		s := &b.slots[slot]
		if !s.alive || s.kind != ChanExpr {
			continue
		}
		a, bv, t := b.evalOperand(s.exprArgA, s.exprValA), b.evalOperand(s.exprArgB, s.exprValB), b.evalOperand(s.exprArgT, 0)
		var out float32
		switch s.exprOp {
		case ExprLerp:
			out = a + (bv-a)*t
		case ExprClamp:
			out = min(max(t, a), bv)
		case ExprSmoothstep:
			var u float32
			if bv != a {
				u = min(max((t-a)/(bv-a), 0), 1)
			}
			out = u * u * (3 - 2*u)
		case ExprMixColor:
			out = min(max(t, 0), 1)
		case ExprAdd:
			out = a + bv
		case ExprMul:
			out = a * bv
		}
		if out != s.value {
			s.prevValue, s.value, s.dirty = s.value, out, true
			b.publishSlot(slot)
			b.markChanged(slot)
		}
	}

	keptHover := b.hoverLeases[:0]
	for i := range b.hoverLeases {
		hl := b.hoverLeases[i]
		if hl.spring.Active {
			hl.spring.Step(dtSec, reducedMotion)
		}
		if hl.target == 0 && !hl.spring.Active && hl.spring.Value <= 1e-4 && !hl.hasApplied {
			if hl.leasedID != 0 {
				b.retireLeaseParam(hl.leasedID)
			}
			continue
		}
		if hl.spring.Active {
			stillActive = true
		}
		keptHover = append(keptHover, hl)
	}
	b.hoverLeases = keptHover
	b.ActiveHoverLeases = len(b.hoverLeases)

	for i := range b.flips {
		if b.flips[i].spring.Step(dtSec, reducedMotion) {
			stillActive = true
		}
	}
	return stillActive
}

// ApplyToScene mutates work in-place from changed channels, transient hover leases,
// and L1 FLIP transitions, emitting minimal PatchRecs and marking both prior and new bounds on DirtyGrid.
func (b *ChannelBank) ApplyToScene(snap *FrameSnapshot, work *scene.GPUScene, grid *DirtyGrid) (mutated int, damage geom.RectF) {
	if snap == nil || work == nil {
		return 0, geom.RectF{}
	}
	b.InstallSnapshot(snap)
	forceAll := !b.boundApplied
	b.boundApplied = true
	work.Patches = work.Patches[:0]
	markDamage := func(r geom.RectF) {
		if r.W > 0 && r.H > 0 {
			damage = unionRectF(damage, r)
			if grid != nil {
				grid.MarkRect(r)
			}
		}
	}

	b.xfStepGen++
	if b.xfStepGen == 0 {
		clear(b.xfDirtyGen)
		b.xfStepGen = 1
	}
	if need := len(work.Transforms); len(b.xfDirtyGen) < need {
		b.xfDirtyGen = append(b.xfDirtyGen, make([]uint32, need-len(b.xfDirtyGen))...)
	}

	for _, bindIdx := range b.directBinds {
		if bindIdx >= len(snap.ChannelBinds) {
			continue
		}
		cb := snap.ChannelBinds[bindIdx]
		s, _ := b.resolve(cb.Channel)
		sY, _ := b.resolve(cb.ChannelY)
		sScale, _ := b.resolve(cb.ChannelScale)
		sRot, _ := b.resolve(cb.ChannelRot)
		if s == nil && sY == nil && sScale == nil && sRot == nil {
			if cb.ParentXF == 0 {
				b.DroppedStaleBinds++
				continue
			}
		}
		if !forceAll && (s == nil || !s.dirty) && (sY == nil || !sY.dirty) && (sScale == nil || !sScale.dirty) && (sRot == nil || !sRot.dirty) {
			if cb.ParentXF == 0 || !b.isXFDirty(cb.ParentXF) {
				continue
			}
		}
		var val float32
		if s != nil {
			val = s.value
		}
		switch cb.TargetKind {
		case TargetParamColor:
			col := mix4(cb.FromColor, cb.ToColor, val)
			if pid := scene.ParamID(cb.TargetSlot); pid > 0 && int(pid) < len(work.Params) && work.Params[pid].Color != col {
				work.Params[pid].Color = col
				mutated++
				markDamage(cb.Bounds)
			}
			if int(cb.ItemSlot) < len(work.Items) && work.Items[cb.ItemSlot].Color0 != col {
				work.Items[cb.ItemSlot].Color0 = col
				b.emitItemPatch(work, cb.ItemSlot)
				mutated++
				markDamage(cb.Bounds)
			}
		case TargetParamScalar:
			sc := mix4(cb.FromScalar, cb.ToScalar, val)
			if pid := scene.ParamID(cb.TargetSlot); pid > 0 && int(pid) < len(work.Params) && work.Params[pid].Scalars != sc {
				work.Params[pid].Scalars = sc
				mutated++
				markDamage(cb.Bounds)
			}
		case TargetLayerOpacity:
			if int(cb.TargetSlot) < len(work.LayerOps) {
				opVal := min(max(val, 0), 1)
				if work.LayerOps[cb.TargetSlot].Opacity != opVal {
					work.LayerOps[cb.TargetSlot].Opacity = opVal
					mutated++
					dmg := work.LayerOps[cb.TargetSlot].Bounds
					if dmg.W <= 0 || dmg.H <= 0 {
						dmg = cb.Bounds
					}
					markDamage(dmg)
				}
			}
		case TargetTransform2D:
			if b.applyTransform2DBind(&cb, s, sY, sScale, sRot, work, forceAll, markDamage) {
				mutated++
			}
		case TargetClipRect:
			if int(cb.TargetSlot) < len(work.Clips) {
				work.Clips[cb.TargetSlot].Rect = mix4(cb.FromScalar, cb.ToScalar, val)
				mutated++
				markDamage(cb.Bounds)
			}
		}
	}

	keptHover := b.hoverLeases[:0]
	for i := range b.hoverLeases {
		hl := b.hoverLeases[i]
		if hl.bindIdx < len(snap.ChannelBinds) {
			cb := snap.ChannelBinds[hl.bindIdx]
			if hl.nodeGen != cb.NodeGen {
				b.DroppedStaleBinds++
			} else {
				col := mix4(cb.FromColor, cb.ToColor, float32(min(max(hl.spring.Value, 0), 1)))
				if !hl.hasApplied || col != hl.lastColor {
					hl.lastColor, hl.hasApplied = col, true
					if int(cb.ItemSlot) < len(work.Items) {
						work.Items[cb.ItemSlot].Color0 = col
						b.emitItemPatch(work, cb.ItemSlot)
						mutated++
						markDamage(cb.Bounds)
					}
				}
			}
		}
		if hl.target == 0 && !hl.spring.Active && hl.spring.Value <= 1e-4 {
			if hl.leasedID != 0 {
				b.retireLeaseParam(hl.leasedID)
			}
			continue
		}
		keptHover = append(keptHover, hl)
	}
	b.hoverLeases = keptHover
	b.ActiveHoverLeases = len(b.hoverLeases)

	b.flipMutatedSlots = b.flipMutatedSlots[:0]
	keptFlips := b.flips[:0]
	for _, fl := range b.flips {
		if fl.bindIdx >= 0 && fl.bindIdx < len(snap.ChannelBinds) {
			cb := snap.ChannelBinds[fl.bindIdx]
			if cb.TargetKind == TargetTransform2D && cb.TargetSlot != 0 && cb.FLIPKey == fl.key && int(cb.TargetSlot) < len(work.Transforms) {
				t := float32(max(fl.spring.Value, 0))
				xf2d := cb.BaseTransform
				xf2d[4] += fl.startDX * t
				xf2d[5] += fl.startDY * t
				if cb.ParentXF != 0 && int(cb.ParentXF) < len(work.Transforms) {
					p := work.Transforms[cb.ParentXF]
					p2d := scene.Transform2D{p.H[0][0], p.H[1][0], p.H[0][1], p.H[1][1], p.H[0][3], p.H[1][3]}
					xf2d = scene.MulTransform(p2d, xf2d)
				}
				xfGPU := scene.TransformGPUFrom2D(xf2d, work.Scale, false)
				if work.Transforms[cb.TargetSlot] != xfGPU {
					work.Transforms[cb.TargetSlot] = xfGPU
					b.markXFDirty(cb.TargetSlot)
					b.flipMutatedSlots = append(b.flipMutatedSlots, uint16(cb.TargetSlot))
					mutated++
					markDamage(cb.Bounds)
				}
			}
		}
		if fl.spring.Active || fl.spring.Value > 1e-4 {
			keptFlips = append(keptFlips, fl)
		}
	}
	b.flips = keptFlips

	if len(b.flipMutatedSlots) > 0 && len(b.parentXFBinds) > 0 {
		for _, bindIdx := range b.parentXFBinds {
			if bindIdx >= len(snap.ChannelBinds) {
				continue
			}
			cb := snap.ChannelBinds[bindIdx]
			if !slices.Contains(b.flipMutatedSlots, cb.ParentXF) || slices.Contains(b.flipMutatedSlots, uint16(cb.TargetSlot)) {
				continue
			}
			s, _ := b.resolve(cb.Channel)
			sY, _ := b.resolve(cb.ChannelY)
			sScale, _ := b.resolve(cb.ChannelScale)
			sRot, _ := b.resolve(cb.ChannelRot)
			if b.applyTransform2DBind(&cb, s, sY, sScale, sRot, work, forceAll, markDamage) {
				b.flipMutatedSlots = append(b.flipMutatedSlots, uint16(cb.TargetSlot))
				mutated++
			}
		}
	}

	if len(snap.LayerGeos) > 0 && (forceAll || mutated > 0) {
		for _, lg := range snap.LayerGeos {
			if !forceAll && !b.isXFDirty(lg.XFIdx) {
				continue
			}
			if lg.Local.W <= 0 || lg.Local.H <= 0 || int(lg.OpIdx) >= len(work.LayerOps) || int(lg.XFIdx) >= len(work.Transforms) {
				continue
			}
			if pr, okProj := scene.ProjectRectH(work.Transforms[lg.XFIdx], lg.Local); okProj {
				op := &work.LayerOps[lg.OpIdx]
				if op.Bounds != pr {
					markDamage(op.Bounds)
					markDamage(pr)
					op.Bounds = pr
					if int(op.SpanIdx) < len(work.Spans) {
						work.Spans[op.SpanIdx].Bounds = pr
					}
					mutated++
				}
			}
		}
	}

	for _, slot := range b.changed {
		if int(slot) < len(b.slots) {
			b.slots[slot].dirty = false
		}
	}
	b.changed = b.changed[:0]
	return mutated, damage
}

func (b *ChannelBank) applyTransform2DBind(
	cb *ChannelBind,
	s, sY, sScale, sRot *channelSlot,
	work *scene.GPUScene,
	forceAll bool,
	markDamage func(geom.RectF),
) bool {
	if cb.TargetSlot == 0 || int(cb.TargetSlot) >= len(work.Transforms) {
		return false
	}
	var val float32
	if s != nil {
		val = s.value
	}
	xf2d := cb.BaseTransform
	if sScale != nil || sRot != nil {
		baseLen := float32(math.Hypot(float64(xf2d[0]), float64(xf2d[1])))
		sc := baseLen
		if sScale != nil {
			sc = max(sScale.value, 1e-4)
		} else if sc <= 0 {
			sc = 1
		}
		var c, sn float32 = 1, 0
		if sRot != nil {
			c = float32(math.Cos(float64(sRot.value)))
			sn = float32(math.Sin(float64(sRot.value)))
		} else if baseLen > 1e-4 {
			c, sn = xf2d[0]/baseLen, xf2d[1]/baseLen
		}
		xf2d[0], xf2d[1], xf2d[2], xf2d[3] = c*sc, sn*sc, -sn*sc, c*sc
	}
	tx, ty := xf2d[4], xf2d[5]
	if s != nil {
		tx += cb.AxisX * val
		if sY == nil {
			ty += cb.AxisY * val
		}
	}
	if sY != nil {
		ty += cb.AxisY * sY.value
	}
	xf2d[4], xf2d[5] = tx, ty
	if cb.HasOrigin && (sScale != nil || sRot != nil || cb.HasScale || cb.HasRot) {
		xf2d[4] += cb.OriginX - (xf2d[0]*cb.OriginX + xf2d[2]*cb.OriginY)
		xf2d[5] += cb.OriginY - (xf2d[1]*cb.OriginX + xf2d[3]*cb.OriginY)
	}
	if cb.HasScale && cb.SnapText {
		scVal := val
		if sScale != nil {
			scVal = sScale.value
		}
		effScale := max(work.Scale*(cb.ScaleBase+cb.ScaleSpan*scVal), 0.1)
		prev := b.lockedScales[cb.TargetSlot]
		if prev <= 0 || effScale/prev >= ScaleHysteresisRatio || prev/effScale >= ScaleHysteresisRatio {
			b.lockedScales[cb.TargetSlot] = effScale
		}
	}
	if cb.ParentXF != 0 && int(cb.ParentXF) < len(work.Transforms) {
		p := work.Transforms[cb.ParentXF]
		p2d := scene.Transform2D{p.H[0][0], p.H[1][0], p.H[0][1], p.H[1][1], p.H[0][3], p.H[1][3]}
		xf2d = scene.MulTransform(p2d, xf2d)
	}
	xfGPU := scene.TransformGPUFrom2D(xf2d, work.Scale, cb.SnapText)
	changedXF := work.Transforms[cb.TargetSlot] != xfGPU
	if changedXF {
		b.markXFDirty(cb.TargetSlot)
	}
	work.Transforms[cb.TargetSlot] = xfGPU
	isScroll := (s != nil && s.kind == ChanScroll) || (sY != nil && sY.kind == ChanScroll)
	prevB, hasPrev := b.prevXFBounds[cb.TargetSlot]
	curBounds := geom.RectF{}
	if cb.Bounds.W > 0 {
		if isScroll {
			curBounds = cb.Bounds
		} else {
			var okProj bool
			curBounds, okProj = scene.ProjectRectH(xfGPU, cb.Bounds)
			if !okProj {
				curBounds = geom.RectF{X: cb.Bounds.X + float64(tx), Y: cb.Bounds.Y + float64(ty), W: cb.Bounds.W, H: cb.Bounds.H}
			}
		}
		b.prevXFBounds[cb.TargetSlot] = curBounds
	}
	if !forceAll || (hasPrev && curBounds != prevB) {
		if hasPrev {
			markDamage(prevB)
		}
		if curBounds.W > 0 {
			markDamage(curBounds)
		}
		return changedXF || !forceAll
	}
	return false
}

// ViewportNeeds evaluates virtualized scroll windows against current ChanScroll values.
func (b *ChannelBank) ViewportNeeds(snap *FrameSnapshot, dst []ViewportNeed) []ViewportNeed {
	dst = dst[:0]
	if snap == nil {
		return dst
	}
	for _, vp := range snap.Viewports {
		ox, _ := b.Value(vp.ScrollChannelX)
		oy, _ := b.Value(vp.ScrollChannelY)
		if vp.TriggerThresholdPx > 0 {
			thresh := float64(vp.TriggerThresholdPx)
			if math.Abs(float64(ox-vp.OriginX)) <= thresh && math.Abs(float64(oy-vp.OriginY)) <= thresh {
				continue
			}
		}
		dst = append(dst, ViewportNeed{ViewportID: vp.ViewportID, OffsetX: ox, OffsetY: oy, ViewportW: vp.ViewportW, ViewportH: vp.ViewportH})
	}
	return dst
}

// ReapplyActiveLeases marks active hover/direct binds to re-apply over freshly patched scene items.
func (b *ChannelBank) ReapplyActiveLeases() {
	for i := range b.hoverLeases {
		b.hoverLeases[i].hasApplied = false
	}
	b.boundApplied = false
}

func (b *ChannelBank) emitItemPatch(work *scene.GPUScene, slot uint32) {
	if int(slot) < len(work.Items) {
		work.Patches = append(work.Patches, scene.PatchRec{Item: work.Items[slot], Slot: slot, Flags: uint32(scene.PatchItem)})
	}
}

func (b *ChannelBank) resolve(id ChannelID) (*channelSlot, uint32) {
	if !id.Valid() {
		return nil, 0
	}
	slot := id.Slot()
	if int(slot) >= len(b.slots) {
		return nil, 0
	}
	s := &b.slots[slot]
	if !s.alive || uint32(s.gen) != id.Gen() {
		return nil, 0
	}
	return s, slot
}

func (b *ChannelBank) markActive(slot uint32) {
	if int(slot) < len(b.inActive) && !b.inActive[slot] {
		b.inActive[slot] = true
		b.activeList = append(b.activeList, slot)
		b.ActiveChannelCount = len(b.activeList)
	}
}

func (b *ChannelBank) markChanged(slot uint32) { b.changed = append(b.changed, slot) }

func (b *ChannelBank) allocScroll() int32 {
	if n := len(b.freeScrolls); n > 0 {
		idx := b.freeScrolls[n-1]
		b.freeScrolls = b.freeScrolls[:n-1]
		b.scrolls[idx] = motion.ScrollState{}
		return idx
	}
	idx := int32(len(b.scrolls))
	b.scrolls = append(b.scrolls, motion.ScrollState{})
	return idx
}

func (b *ChannelBank) allocLeaseParam() scene.ParamID {
	if n := len(b.leasePool); n > 0 {
		id := b.leasePool[n-1]
		b.leasePool = b.leasePool[:n-1]
		return id
	}
	id := b.nextLeaseID
	b.nextLeaseID++
	return id
}

func (b *ChannelBank) retireLeaseParam(id scene.ParamID) {
	b.retireRing = append(b.retireRing, retireEntry{frame: b.frameSeq + RetireFrames, kind: retireParam, val: uint32(id)})
}

func (b *ChannelBank) evalOperand(id ChannelID, fallback float32) float32 {
	if s, _ := b.resolve(id); s != nil {
		return s.value
	}
	return fallback
}

func (b *ChannelBank) rebuildTopo() {
	b.topoDirty = false
	b.exprOrder = b.exprOrder[:0]
	if cap(b.topoState) < len(b.slots) {
		b.topoState = make([]uint8, len(b.slots))
	} else {
		b.topoState = b.topoState[:len(b.slots)]
		clear(b.topoState)
	}
	for slot := 1; slot < len(b.slots); slot++ {
		if s := &b.slots[slot]; s.alive && s.kind == ChanExpr && b.topoState[slot] == 0 {
			b.visitExpr(uint32(slot))
		}
	}
}

func (b *ChannelBank) visitExpr(slot uint32) {
	if int(slot) >= len(b.slots) || b.topoState[slot] != 0 {
		return
	}
	b.topoState[slot] = 1
	s := &b.slots[slot]
	if s.alive && s.kind == ChanExpr {
		for _, dep := range [3]ChannelID{s.exprArgA, s.exprArgB, s.exprArgT} {
			if ds, dSlot := b.resolve(dep); ds != nil && ds.kind == ChanExpr && b.topoState[dSlot] == 0 {
				b.visitExpr(dSlot)
			}
		}
		b.exprOrder = append(b.exprOrder, slot)
	}
	b.topoState[slot] = 2
}

func mix4(a, b [4]float32, t float32) [4]float32 {
	return [4]float32{a[0] + (b[0]-a[0])*t, a[1] + (b[1]-a[1])*t, a[2] + (b[2]-a[2])*t, a[3] + (b[3]-a[3])*t}
}
