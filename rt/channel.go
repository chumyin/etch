package rt

import (
	"math"
	"slices"
	"sync"
	"time"

	"github.com/ekesti/etch/gfx/geom"
	"github.com/ekesti/etch/gfx/scene"
	"github.com/ekesti/etch/rt/motion"
	"github.com/ekesti/etch/sys/input"
)

// channelSlot is 100% Go-pointer-free so ChannelBank.slots triggers zero GC scan work.
type channelSlot struct {
	gen, scrollIdx                     int32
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

type hoverLease struct {
	nodeID     uint64
	nodeGen    uint32
	bindIdx    int
	subIdx     uint16
	targetKind TargetKind
	spring     motion.SpringState
	target     float32
	lastColor  [4]float32
	hasApplied bool
}

type flipEntry struct {
	key       uint64
	parentKey uint64
	bounds    geom.RectF
	bindIdx   int
}

type activeFLIP struct {
	key       uint64
	parentKey uint64
	bindIdx   int
	springX   motion.SpringState
	springY   motion.SpringState
}

// ChannelBank owns L1's flat pointer-free channel slots, topological ChanExpr graph,
// Transient Hover Leases, hierarchical TransformNode evaluation, and 2D L1 FLIP transitions.
type ChannelBank struct {
	mu         sync.Mutex
	slots      []channelSlot // index 0 reserved sentinel; ZERO Go pointers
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

	xfDirtyGen   []uint32
	xfStepGen    uint32
	anyXFMutated bool
	xfBindIdx    []int
	xfFlipIdx    []int
	xfAnimating  []bool

	hoverBindByNode     map[uint64]int
	hoverBindNext       []int
	hoverLeases         []hoverLease
	hoverChanBindByNode map[uint64]int
	activeHoverChans    []uint64

	directBinds  []int
	boundSnap    uint64
	boundApplied bool

	lastLayoutW, lastLayoutH float32
	prevXFBounds             map[uint64]geom.RectF
	activeXFKeys             map[uint64]struct{}
	flipPrev                 map[uint64]flipEntry
	flipCurr                 map[uint64]flipEntry
	flips                    []activeFLIP

	settledChannels []ChannelID

	ActiveChannelCount int
	ActiveHoverLeases  int
	DroppedStaleBinds  uint64
}

// NewChannelBank creates a ChannelBank with reserved slot 0.
func NewChannelBank() *ChannelBank {
	return &ChannelBank{
		slots:               make([]channelSlot, 1, 64),
		inActive:            make([]bool, 1, 64),
		scrolls:             make([]motion.ScrollState, 1, 8),
		hoverBindByNode:     make(map[uint64]int, 32),
		hoverChanBindByNode: make(map[uint64]int, 16),
		prevXFBounds:        make(map[uint64]geom.RectF, 16),
		activeXFKeys:        make(map[uint64]struct{}, 16),
		flipPrev:            make(map[uint64]flipEntry, 32),
		flipCurr:            make(map[uint64]flipEntry, 32),
	}
}

// ActiveCounts returns the active channel and hover-lease counts safely under lock.
func (b *ChannelBank) ActiveCounts() (activeChannels, activeHoverLeases int) {
	if b == nil {
		return 0, 0
	}
	b.mu.Lock()
	ac, hl := b.ActiveChannelCount, b.ActiveHoverLeases
	b.mu.Unlock()
	return ac, hl
}

// IsActive reports whether id currently resolves to an actively animating channel slot.
func (b *ChannelBank) IsActive(id ChannelID) bool {
	if b == nil || !id.Valid() {
		return false
	}
	b.mu.Lock()
	s, _ := b.resolve(id)
	active := s != nil && s.active
	b.mu.Unlock()
	return active
}

// HasPendingChanges reports whether any channel slot or expression mutated its value in the current step.
func (b *ChannelBank) HasPendingChanges() bool {
	if b == nil {
		return false
	}
	b.mu.Lock()
	changed := len(b.changed) > 0
	b.mu.Unlock()
	return changed
}

// HasImmediateMotion reports whether any active animation requires display-rate ticks
// (excludes ambient-paced Tween tracks so headless/test loops can rest between samples).
func (b *ChannelBank) HasImmediateMotion() bool {
	if b == nil {
		return false
	}
	b.mu.Lock()
	defer b.mu.Unlock()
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

// RetireFrame is a no-op retained for benchmark compatibility; channel slots are recycled immediately on Release.
func (b *ChannelBank) RetireFrame() {}

// SetNotifySettle arms or disarms a one-shot settle event when id becomes inactive.
func (b *ChannelBank) SetNotifySettle(id ChannelID, enable bool) {
	b.mu.Lock()
	defer b.mu.Unlock()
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
	b.mu.Lock()
	dst = append(dst, b.settledChannels...)
	b.settledChannels = b.settledChannels[:0]
	b.mu.Unlock()
	return dst
}

func (b *ChannelBank) markXFDirty(slot uint32) {
	if slot != 0 && int(slot) < len(b.xfDirtyGen) {
		b.xfDirtyGen[slot] = b.xfStepGen
		b.anyXFMutated = true
	}
}

func (b *ChannelBank) isXFDirty(slot uint16) bool {
	return slot != 0 && int(slot) < len(b.xfDirtyGen) && b.xfDirtyGen[slot] == b.xfStepGen
}

// AnyXFMutated reports whether any transform slot mutated during the most recent ApplyToScene call.
func (b *ChannelBank) AnyXFMutated() bool {
	if b == nil {
		return false
	}
	b.mu.Lock()
	v := b.anyXFMutated
	b.mu.Unlock()
	return v
}

// XFWasMutated reports whether transform slot changed during the most recent ApplyToScene call.
func (b *ChannelBank) XFWasMutated(slot uint16) bool {
	if b == nil {
		return false
	}
	b.mu.Lock()
	v := b.xfStepGen != 0 && b.isXFDirty(slot)
	b.mu.Unlock()
	return v
}

// Create allocates or recycles a channel slot with initial value and returns its ChannelID.
func (b *ChannelBank) Create(kind ChannelKind, initial float32) ChannelID {
	b.mu.Lock()
	defer b.mu.Unlock()
	var slot uint32
	if n := len(b.freeSlots); n > 0 {
		slot = b.freeSlots[n-1]
		b.freeSlots = b.freeSlots[:n-1]
	} else {
		slot = uint32(len(b.slots))
		b.slots = append(b.slots, channelSlot{gen: 1})
		b.inActive = append(b.inActive, false)
	}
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
}

// Release immediately recycles a channel slot, bumping its 12-bit generation to prevent ABA reuse.
func (b *ChannelBank) Release(id ChannelID) bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	s, slot := b.resolve(id)
	if s == nil {
		return false
	}
	if s.kind == ChanExpr {
		b.topoDirty = true
	}
	if s.scrollIdx > 0 {
		b.scrolls[s.scrollIdx] = motion.ScrollState{}
		b.freeScrolls = append(b.freeScrolls, s.scrollIdx)
	}
	nextGen := (s.gen + 1) & 0xFFF
	if nextGen == 0 {
		nextGen = 1
	}
	*s = channelSlot{gen: nextGen}
	b.freeSlots = append(b.freeSlots, slot)
	return true
}

// Valid reports whether id currently resolves to a live generation-matching slot.
func (b *ChannelBank) Valid(id ChannelID) bool {
	if b == nil || !id.Valid() {
		return false
	}
	b.mu.Lock()
	s, _ := b.resolve(id)
	ok := s != nil
	b.mu.Unlock()
	return ok
}

// Value returns the current scalar value and validity of id.
func (b *ChannelBank) Value(id ChannelID) (float32, bool) {
	if b == nil || !id.Valid() {
		return 0, false
	}
	b.mu.Lock()
	v, ok := b.valueLocked(id)
	b.mu.Unlock()
	return v, ok
}

func (b *ChannelBank) valueLocked(id ChannelID) (float32, bool) {
	s, _ := b.resolve(id)
	if s == nil {
		return 0, false
	}
	return s.value, true
}

// Set assigns an immediate scalar value on a channel, stopping active motion.
func (b *ChannelBank) Set(id ChannelID, v float32) bool {
	b.mu.Lock()
	ok := b.setLocked(id, v)
	b.mu.Unlock()
	return ok
}

func (b *ChannelBank) setLocked(id ChannelID, v float32) bool {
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
		b.markChanged(slot)
	}
	return true
}

// Animate starts a zero-allocation Spring, Tween, or Transition on id.
func (b *ChannelBank) Animate(id ChannelID, target float32, spec AnimSpec) bool {
	b.mu.Lock()
	ok := b.animateLocked(id, target, spec)
	b.mu.Unlock()
	return ok
}

func (b *ChannelBank) animateLocked(id ChannelID, target float32, spec AnimSpec) bool {
	s, slot := b.resolve(id)
	if s == nil {
		return false
	}
	if s.kind == ChanScroll && s.scrollIdx > 0 {
		sc := &b.scrolls[s.scrollIdx]
		prev := sc.Offset
		active := sc.AnimateTo(target)
		s.active = sc.Active()
		if sc.Offset != prev {
			s.prevValue, s.value, s.dirty = prev, sc.Offset, true
			b.markChanged(slot)
		}
		if s.active {
			s.dirty = true
			b.markChanged(slot)
			b.markActive(slot)
		}
		return active || sc.Offset != prev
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
			}
		}
	case ChanTween:
		s.kind = ChanTween
		s.tween.Start(s.value, target, spec.Tween)
		s.active = s.tween.Active
		if !s.active && s.tween.Value != s.value {
			s.prevValue, s.value = s.value, s.tween.Value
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
		}
	default:
		return b.setLocked(id, target)
	}
	s.dirty = true
	b.markChanged(slot)
	b.markActive(slot)
	return true
}

// ConfigureScroll configures a ChanScroll channel's bounds and spec.
func (b *ChannelBank) ConfigureScroll(id ChannelID, spec motion.ScrollSpec) bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	s, slot := b.resolve(id)
	if s == nil || s.kind != ChanScroll || s.scrollIdx <= 0 {
		return false
	}
	sc := &b.scrolls[s.scrollIdx]
	prev := sc.Offset
	sc.Configure(spec)
	if sc.Offset != prev {
		s.prevValue, s.value, s.dirty = prev, sc.Offset, true
		b.markChanged(slot)
		return true
	}
	return false
}

// ApplyWheel feeds a wheel event delta into a ChanScroll slot.
func (b *ChannelBank) ApplyWheel(id ChannelID, delta float32, precise bool, phase input.ScrollPhase) bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	s, slot := b.resolve(id)
	if s == nil || s.kind != ChanScroll || s.scrollIdx <= 0 {
		return false
	}
	sc := &b.scrolls[s.scrollIdx]
	active := sc.ApplyWheel(delta, precise, phase)
	if sc.Offset != s.value || active {
		s.prevValue, s.value, s.dirty, s.active = s.value, sc.Offset, true, active
		b.markChanged(slot)
		if active {
			b.markActive(slot)
		}
	}
	return active
}

// SetExpr binds a topological ChanExpr slot (`value = op(argA, argB, argT)`).
func (b *ChannelBank) SetExpr(id ChannelID, op ExprOp, argA, argB, argT ChannelID, valA, valB float32) bool {
	b.mu.Lock()
	defer b.mu.Unlock()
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

func bindStableKey(cb *ChannelBind) uint64 {
	if cb.NodeID != 0 {
		return cb.NodeID
	}
	if cb.FLIPKey != 0 {
		return cb.FLIPKey | (uint64(1) << 63)
	}
	if cb.Channel != 0 {
		return uint64(cb.Channel) | (uint64(2) << 62)
	}
	if cb.ChannelY != 0 {
		return uint64(cb.ChannelY) | (uint64(3) << 62)
	}
	return uint64(cb.TargetSlot) | (uint64(1) << 61)
}

func removeActiveFLIP(flips []activeFLIP, key uint64) []activeFLIP {
	kept := flips[:0]
	for _, fl := range flips {
		if fl.key != key {
			kept = append(kept, fl)
		}
	}
	return kept
}

func sceneLayoutMetrics(snap *FrameSnapshot, work *scene.GPUScene) (layoutW, layoutH float32, nWorkXF int) {
	if work != nil {
		layoutW, layoutH, nWorkXF = work.LayoutWidth, work.LayoutHeight, len(work.Transforms)
	}
	if snap != nil {
		if layoutW <= 0 {
			layoutW = snap.Scene.LayoutWidth
		}
		if layoutH <= 0 {
			layoutH = snap.Scene.LayoutHeight
		}
		if n := len(snap.Scene.Transforms); n > nWorkXF {
			nWorkXF = n
		}
	}
	return layoutW, layoutH, nWorkXF
}

// InstallSnapshot indexes binds once upon L2->L1 FrameSnapshot publish and detects
// L1-owned FLIP layout transitions (`FLIPKey != 0`) without calling L2.
func (b *ChannelBank) InstallSnapshot(snap *FrameSnapshot) {
	b.installSnapshotWithScene(snap, nil)
}

func (b *ChannelBank) installSnapshotWithScene(snap *FrameSnapshot, work *scene.GPUScene) {
	layoutW, layoutH, nWorkXF := sceneLayoutMetrics(snap, work)
	b.mu.Lock()
	b.installSnapshotLocked(snap, layoutW, layoutH, nWorkXF)
	b.mu.Unlock()
}

func (b *ChannelBank) installSnapshotLocked(snap *FrameSnapshot, layoutW, layoutH float32, nWorkXF int) {
	if snap == nil || (snap.SnapGen == b.boundSnap && b.boundSnap != 0) {
		return
	}
	resized := b.lastLayoutW > 0 && b.lastLayoutH > 0 && (layoutW != b.lastLayoutW || layoutH != b.lastLayoutH)
	b.lastLayoutW, b.lastLayoutH = layoutW, layoutH
	if resized {
		b.flips = b.flips[:0]
	}

	b.boundSnap, b.boundApplied = snap.SnapGen, false
	clear(b.hoverBindByNode)
	clear(b.flipCurr)
	clear(b.activeXFKeys)
	b.directBinds = b.directBinds[:0]
	clear(b.hoverChanBindByNode)

	nXF := max(len(snap.TransformNodes), nWorkXF)
	if cap(b.xfBindIdx) < nXF {
		b.xfBindIdx = make([]int, nXF)
	} else {
		b.xfBindIdx = b.xfBindIdx[:nXF]
	}
	for i := range b.xfBindIdx {
		b.xfBindIdx[i] = -1
	}

	nBinds := len(snap.ChannelBinds)
	if cap(b.hoverBindNext) < nBinds {
		b.hoverBindNext = make([]int, nBinds)
	} else {
		b.hoverBindNext = b.hoverBindNext[:nBinds]
	}
	for i := range b.hoverBindNext {
		b.hoverBindNext[i] = -1
	}

	for i := nBinds - 1; i >= 0; i-- {
		cb := &snap.ChannelBinds[i]
		if cb.TargetKind == TargetHoverChannel {
			if cb.NodeID != 0 && cb.Channel.Valid() {
				b.hoverChanBindByNode[cb.NodeID] = i
			}
			continue
		}
		isXF := cb.TargetKind == TargetTransform2D || cb.TargetKind == TargetTransform3D
		hasCh := cb.Channel != 0 || cb.ChannelY != 0 || cb.ChannelScale != 0 || cb.ChannelScaleY != 0 || cb.ChannelRot != 0 || cb.ParentXF != 0
		if cb.EventMask != EventDirect && !hasCh && cb.NodeID != 0 {
			if prev, exists := b.hoverBindByNode[cb.NodeID]; exists {
				b.hoverBindNext[i] = prev
			}
			b.hoverBindByNode[cb.NodeID] = i
		}
		if isXF && cb.TargetSlot != 0 && int(cb.TargetSlot) < len(b.xfBindIdx) {
			b.xfBindIdx[cb.TargetSlot] = i
			b.activeXFKeys[bindStableKey(cb)] = struct{}{}
		} else if hasCh {
			b.directBinds = append(b.directBinds, i)
		}
		if cb.FLIPKey != 0 && cb.TargetKind == TargetTransform2D && cb.TargetSlot != 0 {
			relRect := cb.FLIPRelRect
			if relRect.W <= 0 && relRect.H <= 0 {
				relRect = cb.Bounds
			}
			b.flipCurr[cb.FLIPKey] = flipEntry{key: cb.FLIPKey, parentKey: cb.FLIPParentKey, bounds: relRect, bindIdx: i}
			if (cb.HasFLIPSpec && cb.FLIPInstant) || resized {
				b.flips = removeActiveFLIP(b.flips, cb.FLIPKey)
			} else if prev, ok := b.flipPrev[cb.FLIPKey]; ok && prev.parentKey == cb.FLIPParentKey {
				dx, dy := float32(prev.bounds.X-relRect.X), float32(prev.bounds.Y-relRect.Y)
				spec := motion.SpringSpec{Stiffness: 320, Damping: 32, Mass: 1}
				if cb.HasFLIPSpec {
					spec = motion.SpringSpec{
						Stiffness: float64(cb.SpringStiffness),
						Damping:   float64(cb.SpringDamping),
						Mass:      float64(cb.SpringMass),
					}
				}
				foundActive := false
				for fi := range b.flips {
					if b.flips[fi].key == cb.FLIPKey {
						fl := &b.flips[fi]
						fl.bindIdx = i
						fl.parentKey = cb.FLIPParentKey
						fl.springX.Value += float64(dx)
						fl.springY.Value += float64(dy)
						fl.springX.SetTarget(0, spec)
						fl.springY.SetTarget(0, spec)
						foundActive = true
						break
					}
				}
				if !foundActive && (math.Abs(float64(dx)) > 0.5 || math.Abs(float64(dy)) > 0.5) {
					sx := motion.NewSpringState(float64(dx), spec)
					sx.SetTarget(0, spec)
					sy := motion.NewSpringState(float64(dy), spec)
					sy.SetTarget(0, spec)
					b.flips = append(b.flips, activeFLIP{key: cb.FLIPKey, parentKey: cb.FLIPParentKey, bindIdx: i, springX: sx, springY: sy})
				}
			}
		}
	}
	for k := range b.prevXFBounds {
		if _, ok := b.activeXFKeys[k]; !ok {
			delete(b.prevXFBounds, k)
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
		head, ok := b.hoverBindByNode[hl.nodeID]
		if !ok {
			continue
		}
		matchedIdx := -1
		var sub uint16
		for bi := head; bi >= 0 && bi < len(snap.ChannelBinds); bi = b.hoverBindNext[bi] {
			if snap.ChannelBinds[bi].NodeGen == hl.nodeGen {
				if sub == hl.subIdx && snap.ChannelBinds[bi].TargetKind == hl.targetKind {
					matchedIdx = bi
					break
				}
				sub++
			}
		}
		if matchedIdx < 0 {
			continue
		}
		hl.bindIdx = matchedIdx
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
	b.mu.Lock()
	defer b.mu.Unlock()
	if hoveredNode == 0 {
		return b.setHoverChainLocked(snap, nil, hoveredGen)
	}
	var one [1]uint64
	one[0] = hoveredNode
	return b.setHoverChainLocked(snap, one[:], hoveredGen)
}

// SetHoverChain updates Transient Hover Leasing for the top hovered node and drives
// Group/HoverFloat ChannelBinds for any node present anywhere in hoveredChain.
func (b *ChannelBank) SetHoverChain(snap *FrameSnapshot, hoveredChain []uint64) bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.setHoverChainLocked(snap, hoveredChain, 0)
}

func (b *ChannelBank) setHoverChainLocked(snap *FrameSnapshot, hoveredChain []uint64, hoveredGen uint32) bool {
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
		head, ok := b.hoverBindByNode[nid]
		if !ok || head < 0 || head >= len(snap.ChannelBinds) {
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
		var sub uint16
		for bi := head; bi >= 0 && bi < len(snap.ChannelBinds); bi = b.hoverBindNext[bi] {
			cb := snap.ChannelBinds[bi]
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
				nodeID: nid, nodeGen: cb.NodeGen, bindIdx: bi, subIdx: sub, targetKind: cb.TargetKind,
				spring: sp, target: 1, lastColor: cb.FromColor,
			})
			sub++
			woke = true
		}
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
		b.setLocked(cb.Channel, target)
		return
	}
	b.animateLocked(cb.Channel, target, AnimSpec{
		Kind:   ChanSpring,
		Spring: motion.SpringSpec{Stiffness: float64(cb.SpringStiffness), Damping: float64(cb.SpringDamping), Mass: float64(cb.SpringMass)},
	})
}

// StepAll advances active channels, topological ChanExpr nodes, transient hover leases,
// and L1 FLIP springs, returning whether another animation frame is active.
func (b *ChannelBank) StepAll(dt time.Duration, reducedMotion bool) bool {
	b.mu.Lock()
	defer b.mu.Unlock()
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
				sc.Step(dtSec, reducedMotion)
				s.active, s.value = sc.Active(), sc.Offset
			} else {
				s.active = false
			}
		default:
			s.active = false
		}
		if s.value != prev {
			s.prevValue, s.dirty = prev, true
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
		ax := b.flips[i].springX.Step(dtSec, reducedMotion)
		ay := b.flips[i].springY.Step(dtSec, reducedMotion)
		if ax || ay {
			stillActive = true
		}
	}
	return stillActive
}

// ApplyToScene mutates work in-place via topological TransformNode evaluation,
// changed channels, transient hover leases, and 2D L1 FLIP transitions, emitting minimal
// PatchRecs and marking world-projected bounds on DirtyGrid.
func (b *ChannelBank) ApplyToScene(snap *FrameSnapshot, work *scene.GPUScene, grid *DirtyGrid) (mutated int, damage geom.RectF) {
	return b.applyToScene(snap, work, grid, true)
}

func (b *ChannelBank) applyToScene(snap *FrameSnapshot, work *scene.GPUScene, grid *DirtyGrid, resetPatches bool) (mutated int, damage geom.RectF) {
	if snap == nil || work == nil {
		return 0, geom.RectF{}
	}
	layoutW, layoutH, nWorkXF := sceneLayoutMetrics(snap, work)
	b.mu.Lock()
	defer b.mu.Unlock()
	b.installSnapshotLocked(snap, layoutW, layoutH, nWorkXF)
	forceAll := !b.boundApplied
	b.boundApplied = true
	if resetPatches {
		work.Patches = work.Patches[:0]
	}
	markDamage := func(r geom.RectF) {
		if r.W > 0 && r.H > 0 {
			damage = unionRectF(damage, r)
			if grid != nil {
				grid.MarkRect(r)
			}
		}
	}
	projectDamage := func(xfIdx uint16, r geom.RectF) {
		if r.W <= 0 || r.H <= 0 {
			return
		}
		if int(xfIdx) < len(work.Transforms) {
			if pr, ok := scene.ProjectRectH(work.Transforms[xfIdx], r); ok {
				markDamage(pr)
				return
			}
		}
		markDamage(r)
	}
	itemXF := func(cb *ChannelBind) uint16 {
		if int(cb.ItemSlot) < len(work.Items) {
			xf, _ := scene.UnpackXFFlags(work.Items[cb.ItemSlot].XFFlags)
			return xf
		}
		return cb.ParentXF
	}

	b.anyXFMutated = false
	b.xfStepGen++
	if b.xfStepGen == 0 {
		clear(b.xfDirtyGen)
		b.xfStepGen = 1
	}
	if need := len(work.Transforms); len(b.xfDirtyGen) < need {
		b.xfDirtyGen = append(b.xfDirtyGen, make([]uint32, need-len(b.xfDirtyGen))...)
	}

	nXFs := len(work.Transforms)
	if cap(b.xfFlipIdx) < nXFs {
		b.xfFlipIdx = make([]int, nXFs)
	} else {
		b.xfFlipIdx = b.xfFlipIdx[:nXFs]
	}
	if cap(b.xfAnimating) < nXFs {
		b.xfAnimating = make([]bool, nXFs)
	} else {
		b.xfAnimating = b.xfAnimating[:nXFs]
	}
	for i := range b.xfFlipIdx {
		b.xfFlipIdx[i] = -1
		b.xfAnimating[i] = false
	}
	for fi := range b.flips {
		bi := b.flips[fi].bindIdx
		if bi >= 0 && bi < len(snap.ChannelBinds) {
			if slot := int(snap.ChannelBinds[bi].TargetSlot); slot > 0 && slot < len(b.xfFlipIdx) {
				b.xfFlipIdx[slot] = fi
			}
		}
	}

	// 1. Single topological pass over TransformNodes (evaluates hierarchical parents, binds, & FLIPs in order).
	for i := 1; i < nXFs; i++ {
		var node TransformNode
		if i < len(snap.TransformNodes) {
			node = snap.TransformNodes[i]
		} else {
			node = TransformNodeFromGPU(work.Transforms[i], false)
		}
		bindIdx := -1
		if i < len(b.xfBindIdx) {
			bindIdx = b.xfBindIdx[i]
		}
		var cb *ChannelBind
		if bindIdx >= 0 && bindIdx < len(snap.ChannelBinds) {
			cb = &snap.ChannelBinds[bindIdx]
			if node.Parent == 0 && cb.ParentXF != 0 {
				node.Parent = cb.ParentXF
			}
		}
		flipIdx := b.xfFlipIdx[i]
		var fl *activeFLIP
		if flipIdx >= 0 {
			fl = &b.flips[flipIdx]
		}

		var s, sY, sScale, sScaleY, sRot *channelSlot
		var chanDirty, isAnimating, isScroll bool
		if cb != nil {
			s, _ = b.resolve(cb.Channel)
			sY, _ = b.resolve(cb.ChannelY)
			sScale, _ = b.resolve(cb.ChannelScale)
			sScaleY, _ = b.resolve(cb.ChannelScaleY)
			sRot, _ = b.resolve(cb.ChannelRot)
			chanDirty = (s != nil && s.dirty) || (sY != nil && sY.dirty) || (sScale != nil && sScale.dirty) || (sScaleY != nil && sScaleY.dirty) || (sRot != nil && sRot.dirty)
			isAnimating = (s != nil && s.active) || (sY != nil && sY.active) || (sScale != nil && sScale.active) || (sScaleY != nil && sScaleY.active) || (sRot != nil && sRot.active)
			isScroll = (s != nil && s.kind == ChanScroll) || (sY != nil && sY.kind == ChanScroll)
		}
		if fl != nil && (fl.springX.Active || fl.springY.Active) {
			isAnimating = true
		}
		if int(node.Parent) < len(b.xfAnimating) && b.xfAnimating[node.Parent] {
			isAnimating = true
		}
		b.xfAnimating[i] = isAnimating

		parentDirty := b.isXFDirty(node.Parent)
		if forceAll || parentDirty || chanDirty || fl != nil {
			evalNode := node
			if cb != nil && cb.TargetKind == TargetTransform2D && !evalNode.Is3D {
				xf2d := cb.BaseTransform
				if xf2d == (scene.Transform2D{}) && evalNode.Local2D != (scene.Transform2D{}) {
					xf2d = evalNode.Local2D
				}
				scaleValCh := sScale
				if scaleValCh == nil && cb.HasScale && sScaleY == nil && !cb.IndependentScale {
					scaleValCh = s
				}
				if scaleValCh != nil || sScaleY != nil || sRot != nil {
					baseSX := float32(math.Hypot(float64(xf2d[0]), float64(xf2d[1])))
					if baseSX <= 1e-4 {
						baseSX = 1
					}
					baseSY := float32(math.Hypot(float64(xf2d[2]), float64(xf2d[3])))
					if baseSY <= 1e-4 {
						baseSY = 1
					}
					evalScale := func(v float32) float32 {
						sp := cb.ScaleSpan
						if sp == 0 && cb.ScaleBase == 0 {
							sp = 1
						}
						return max(cb.ScaleBase+sp*v, 1e-4)
					}
					sx, sy := baseSX, baseSY
					if scaleValCh != nil {
						sx = evalScale(scaleValCh.value)
						if !cb.IndependentScale && sScaleY == nil {
							sy = baseSY * (sx / baseSX)
						}
					}
					if sScaleY != nil {
						sy = evalScale(sScaleY.value)
					}
					c, sn := float32(1), float32(0)
					if sRot != nil {
						c = float32(math.Cos(float64(sRot.value)))
						sn = float32(math.Sin(float64(sRot.value)))
					} else if baseSX > 1e-4 {
						c, sn = xf2d[0]/baseSX, xf2d[1]/baseSX
					}
					xf2d[0], xf2d[1], xf2d[2], xf2d[3] = c*sx, sn*sx, -sn*sy, c*sy
				}
				tx, ty := xf2d[4], xf2d[5]
				if cb.HasSticky {
					if cb.FromScalar[3] != 0 {
						sxVal := float32(0)
						if s != nil {
							sxVal = s.value
						}
						tx += min(max(sxVal+cb.FromScalar[0], cb.FromScalar[1]), cb.FromScalar[2])
					}
					if cb.ToScalar[3] != 0 {
						syVal := float32(0)
						if sY != nil {
							syVal = sY.value
						}
						ty += min(max(syVal+cb.ToScalar[0], cb.ToScalar[1]), cb.ToScalar[2])
					}
				} else {
					if s != nil {
						tx += cb.AxisX * s.value
						if sY == nil {
							ty += cb.AxisY * s.value
						}
					}
					if sY != nil {
						ty += cb.AxisY * sY.value
					}
				}
				if fl != nil {
					tx += float32(fl.springX.Value)
					ty += float32(fl.springY.Value)
				}
				xf2d[4], xf2d[5] = tx, ty
				if cb.HasOrigin && (sScale != nil || sScaleY != nil || sRot != nil || cb.HasScale || cb.HasRot) {
					xf2d[4] += cb.OriginX - (xf2d[0]*cb.OriginX + xf2d[2]*cb.OriginY)
					xf2d[5] += cb.OriginY - (xf2d[1]*cb.OriginX + xf2d[3]*cb.OriginY)
				}
				evalNode.Local2D = xf2d
			} else if fl != nil && !evalNode.Is3D {
				evalNode.Local2D[4] += float32(fl.springX.Value)
				evalNode.Local2D[5] += float32(fl.springY.Value)
			}

			var parGPU scene.TransformGPU
			if int(evalNode.Parent) < len(work.Transforms) {
				parGPU = work.Transforms[evalNode.Parent]
			} else {
				parGPU = scene.TransformGPUFrom2D(scene.IdentityTransform(), work.Scale, false)
			}
			// Gate pixel snapping strictly when settled (!isAnimating).
			snapPermitted := evalNode.SnapPixels && !isAnimating
			xfGPU := ComposeTransformGPU(parGPU, evalNode, work.Scale, snapPermitted)
			recordXFBounds := func(alwaysDamage bool) {
				if cb == nil || cb.Bounds.W <= 0 || cb.Bounds.H <= 0 {
					return
				}
				key := bindStableKey(cb)
				prevB, hasPrev := b.prevXFBounds[key]
				projXF := xfGPU
				if isScroll && !cb.HasSticky {
					projXF = parGPU
				}
				curBounds := cb.Bounds
				if pr, okProj := scene.ProjectRectH(projXF, cb.Bounds); okProj {
					curBounds = pr
				}
				b.prevXFBounds[key] = curBounds
				if alwaysDamage || (hasPrev && prevB != curBounds) {
					if hasPrev {
						markDamage(prevB)
					}
					markDamage(curBounds)
				}
			}
			if work.Transforms[i] != xfGPU {
				work.Transforms[i] = xfGPU
				b.markXFDirty(uint32(i))
				mutated++
				recordXFBounds(true)
			} else if forceAll {
				recordXFBounds(false)
			}
		}
	}
	// Compact settled/out-of-range FLIPs in a separate forward sweep so slot-order
	// traversal above never aliases or overwrites unvisited b.flips entries.
	keptFlips := b.flips[:0]
	for _, fl := range b.flips {
		bi := fl.bindIdx
		if bi < 0 || bi >= len(snap.ChannelBinds) {
			continue
		}
		if slot := int(snap.ChannelBinds[bi].TargetSlot); slot <= 0 || slot >= nXFs {
			continue
		}
		if fl.springX.Active || fl.springY.Active || math.Abs(fl.springX.Value) > 1e-4 || math.Abs(fl.springY.Value) > 1e-4 {
			keptFlips = append(keptFlips, fl)
		}
	}
	b.flips = keptFlips

	// 2. Apply non-transform direct ChannelBinds with world-projected damage.
	for _, bindIdx := range b.directBinds {
		if bindIdx >= len(snap.ChannelBinds) {
			continue
		}
		cb := snap.ChannelBinds[bindIdx]
		if cb.TargetKind == TargetRectSize {
			var sW, sH *channelSlot
			if cb.Channel != 0 {
				sW, _ = b.resolve(cb.Channel)
			}
			if cb.ChannelY != 0 {
				sH, _ = b.resolve(cb.ChannelY)
			}
			if sW == nil && sH == nil {
				b.DroppedStaleBinds++
				continue
			}
			if !forceAll && (sW == nil || !sW.dirty) && (sH == nil || !sH.dirty) {
				continue
			}
			if int(cb.ItemSlot) < len(work.Items) && int(cb.ItemSlot) < len(work.Bounds) {
				it := &work.Items[cb.ItemSlot]
				bd := &work.Bounds[cb.ItemSlot]
				oldW, oldH := it.Geom[2], it.Geom[3]
				newW, newH := oldW, oldH
				if sW != nil {
					newW = max(sW.value+cb.FromScalar[0], 0)
				}
				if sH != nil {
					newH = max(sH.value+cb.FromScalar[1], 0)
				}
				if newW != oldW || newH != oldH {
					oldLocal := cullBoundsRect(bd)
					padR := max(bd.LX1-(it.Geom[0]+oldW), 0)
					padB := max(bd.LY1-(it.Geom[1]+oldH), 0)
					it.Geom[2], it.Geom[3] = newW, newH
					bd.LX1 = it.Geom[0] + newW + padR
					bd.LY1 = it.Geom[1] + newH + padB
					b.emitItemPatch(work, cb.ItemSlot)
					mutated++
					xfIdx := itemXF(&cb)
					projectDamage(xfIdx, oldLocal)
					projectDamage(xfIdx, cullBoundsRect(bd))
				}
			}
			continue
		}
		s, _ := b.resolve(cb.Channel)
		if s == nil {
			b.DroppedStaleBinds++
			continue
		}
		if !forceAll && !s.dirty {
			continue
		}
		val := s.value
		switch cb.TargetKind {
		case TargetParamColor:
			col := mix4(cb.FromColor, cb.ToColor, val)
			xfIdx := itemXF(&cb)
			if pid := scene.ParamID(cb.TargetSlot); pid > 0 && int(pid) < len(work.Params) && work.Params[pid].Color != col {
				work.Params[pid].Color = col
				mutated++
				projectDamage(xfIdx, cb.Bounds)
			}
			if int(cb.ItemSlot) < len(work.Items) && work.Items[cb.ItemSlot].Color0 != col {
				work.Items[cb.ItemSlot].Color0 = col
				b.emitItemPatch(work, cb.ItemSlot)
				mutated++
				projectDamage(xfIdx, cb.Bounds)
			}
		case TargetParamScalar:
			sc := mix4(cb.FromScalar, cb.ToScalar, val)
			if pid := scene.ParamID(cb.TargetSlot); pid > 0 && int(pid) < len(work.Params) && work.Params[pid].Scalars != sc {
				work.Params[pid].Scalars = sc
				mutated++
				projectDamage(cb.ParentXF, cb.Bounds)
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
						projectDamage(cb.ParentXF, dmg)
					} else {
						markDamage(dmg)
					}
				}
			}
		case TargetClipRect:
			if int(cb.TargetSlot) < len(work.Clips) {
				work.Clips[cb.TargetSlot].Rect = mix4(cb.FromScalar, cb.ToScalar, val)
				mutated++
				projectDamage(uint16(work.Clips[cb.TargetSlot].XFIdx), cb.Bounds)
			}
		}
	}

	// 3. Apply Transient Hover Leases with live item transform-projected damage.
	keptHover := b.hoverLeases[:0]
	for i := range b.hoverLeases {
		hl := b.hoverLeases[i]
		if hl.bindIdx < len(snap.ChannelBinds) {
			cb := snap.ChannelBinds[hl.bindIdx]
			if hl.nodeGen != cb.NodeGen {
				b.DroppedStaleBinds++
			} else {
				hv := float32(min(max(hl.spring.Value, 0), 1))
				switch cb.TargetKind {
				case TargetBorderColor:
					col := mix4(cb.FromColor, cb.ToColor, hv)
					if !hl.hasApplied || col != hl.lastColor {
						hl.lastColor, hl.hasApplied = col, true
						if int(cb.ItemSlot) < len(work.Items) {
							it := &work.Items[cb.ItemSlot]
							it.Param[1], it.Param[2], it.Param[3] = col[0], col[1], col[2]
							k, pid, _ := scene.UnpackItemKind(it.Kind)
							it.Kind = scene.PackItemKind(k, pid, scene.PackBorderAlpha(col[3]))
							b.emitItemPatch(work, cb.ItemSlot)
							mutated++
							projectDamage(itemXF(&cb), cb.Bounds)
						}
					}
				case TargetLayerOpacity:
					opVal := min(max(cb.FromScalar[0]+(cb.ToScalar[0]-cb.FromScalar[0])*hv, 0), 1)
					valVec := [4]float32{opVal}
					if !hl.hasApplied || valVec != hl.lastColor {
						hl.lastColor, hl.hasApplied = valVec, true
						if int(cb.TargetSlot) < len(work.LayerOps) && work.LayerOps[cb.TargetSlot].Opacity != opVal {
							work.LayerOps[cb.TargetSlot].Opacity = opVal
							mutated++
							dmg := work.LayerOps[cb.TargetSlot].Bounds
							if dmg.W <= 0 || dmg.H <= 0 {
								projectDamage(cb.ParentXF, cb.Bounds)
							} else {
								markDamage(dmg)
							}
						}
					}
				default:
					col := mix4(cb.FromColor, cb.ToColor, hv)
					if !hl.hasApplied || col != hl.lastColor {
						hl.lastColor, hl.hasApplied = col, true
						if int(cb.ItemSlot) < len(work.Items) {
							work.Items[cb.ItemSlot].Color0 = col
							b.emitItemPatch(work, cb.ItemSlot)
							mutated++
							projectDamage(itemXF(&cb), cb.Bounds)
						}
					}
				}
			}
		}
		if hl.target == 0 && !hl.spring.Active && hl.spring.Value <= 1e-4 {
			continue
		}
		keptHover = append(keptHover, hl)
	}
	b.hoverLeases = keptHover
	b.ActiveHoverLeases = len(b.hoverLeases)

	// 4. Reproject active LayerOp bounding boxes through updated live transforms.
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

// ViewportNeeds evaluates virtualized scroll windows against current ChanScroll values.
func (b *ChannelBank) ViewportNeeds(snap *FrameSnapshot, dst []ViewportNeed) []ViewportNeed {
	dst = dst[:0]
	if snap == nil {
		return dst
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	for _, vp := range snap.Viewports {
		ox, _ := b.valueLocked(vp.ScrollChannelX)
		oy, _ := b.valueLocked(vp.ScrollChannelY)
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
	b.mu.Lock()
	for i := range b.hoverLeases {
		b.hoverLeases[i].hasApplied = false
	}
	b.boundApplied = false
	b.mu.Unlock()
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
