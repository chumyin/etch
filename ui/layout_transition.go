package ui

import (
	"math"

	"github.com/ekesti/etch/gfx/scene"
	"github.com/ekesti/etch/rt/binding"
	"github.com/ekesti/etch/rt/motion"
	"github.com/ekesti/etch/sys/input"
)

// SharedMode selects how a cross-tree shared-element transition morphs bounds
// when source and destination sizes or aspect ratios differ.
type SharedMode uint8

const (
	// SharedAuto uses SharedEnvelope when the element hosts children or
	// crossfades, and SharedStretch for simple solid shapes and indicators.
	SharedAuto SharedMode = iota
	// SharedEnvelope maintains 1:1 aspect ratio via uniform scale and animated
	// clip bounds and corner radius so child text and imagery stay crisp.
	SharedEnvelope
	// SharedStretch applies independent FLIP X and Y scale transforms.
	SharedStretch
	// SharedPosition animates translation only without scaling or clipping.
	SharedPosition
)

// SharedOpts configures a cross-tree shared-element transition attached via
// Handle.Shared or Handle.SharedInt. Zero values use ergonomic defaults.
type SharedOpts struct {
	Spring    motion.SpringSpec
	Mode      SharedMode
	Crossfade bool
	NoPromote bool
	VelocityX float32
	VelocityY float32
}

type sharedElementSlot struct {
	key          uint64
	nodes        [4]NodeID
	nodeCount    uint8
	hiddenSource NodeID
	departRect   [4]float32
	departRadius float32
	departVelX   float32
	departVelY   float32
	departFrame  uint64
	hasDepart    bool
}

// LayoutTransitionOpts configures an automatic layout FLIP transition attached
// via Handle.LayoutTransitionOpts.
type LayoutTransitionOpts struct {
	Spring motion.SpringSpec
	Mode   SharedMode
}

// LayoutTransition opts the node into automatic lazy FLIP animations whenever
// its layout position, size, or corner radius changes across frames.
// At rest it holds zero GPU layers, bindings, links, or motion tracks.
func (h Handle) LayoutTransition(spec ...motion.SpringSpec) Handle {
	if h.id != 0 {
		h.c.v.setNodeLayoutTransition(h.id, resolveTransitionSpringSpec(spec...))
	}
	return h
}

// LayoutTransitionOpts configures a lazy FLIP transition with an explicit Spring
// and morph Mode (e.g. SharedEnvelope or SharedPosition).
func (h Handle) LayoutTransitionOpts(opts LayoutTransitionOpts) Handle {
	if h.id != 0 {
		h.c.v.setNodeLayoutTransitionOpts(h.id, resolveTransitionSpringSpec(opts.Spring), opts.Mode)
	}
	return h
}

// Shared registers a cross-tree shared-element transition under a string
// identifier. Switching tabs or opening a detail hero carrying the same id
// morphs smoothly from the outgoing/source geometry using a lazy GPU layer.
func (h Handle) Shared(id string, opts ...SharedOpts) Handle {
	if h.id != 0 {
		h.c.v.setNodeShared(h.id, hashSharedStringKey(id), opts...)
	}
	return h
}

// SharedInt registers a cross-tree shared-element transition under an integer
// identifier without string key formatting allocations.
func (h Handle) SharedInt(id int, opts ...SharedOpts) Handle {
	if h.id != 0 {
		h.c.v.setNodeShared(h.id, hashSharedIntKey(id), opts...)
	}
	return h
}

func hashSharedStringKey(id string) uint64 {
	const (
		offset64 = uint64(14695981039346656037)
		prime64  = uint64(1099511628211)
		tag      = uint64(0x53485253) // "SHRS"
	)
	h := offset64 ^ tag
	for i := 0; i < len(id); i++ {
		h ^= uint64(id[i])
		h *= prime64
	}
	if h == 0 {
		return 1
	}
	return h
}

func hashSharedIntKey(id int) uint64 {
	x := uint64(id) ^ 0x534852499e3779b9 // "SHRI" + golden ratio
	x = (x ^ (x >> 30)) * 0xbf58476d1ce4e5b9
	x = (x ^ (x >> 27)) * 0x94d049bb133111eb
	x ^= x >> 31
	if x == 0 {
		return 1
	}
	return x
}

func resolveTransitionSpringSpec(spec ...motion.SpringSpec) motion.SpringSpec {
	if len(spec) > 0 && spec[0] != (motion.SpringSpec{}) {
		return spec[0]
	}
	s := motion.SpringSnappy.ForDIP()
	s.RetargetMode = motion.RetargetPreserveVelocity
	return s
}

func toDIPTransitionSpec(s motion.SpringSpec, initVel float32) motion.SpringSpec {
	out := s
	if out.SettleEps <= 0 || out.SettleEps <= 0.01 {
		out.SettleEps = 0.25
	}
	if out.VelocityEps <= 0 || out.VelocityEps <= 0.01 {
		out.VelocityEps = 1.0
	}
	out.InitialVelocity = float64(initVel)
	return out
}

func toUnitTransitionSpec(s motion.SpringSpec, initVel float32) motion.SpringSpec {
	out := s
	if out.SettleEps <= 0 {
		out.SettleEps = 0.001
	}
	if out.VelocityEps <= 0 {
		out.VelocityEps = 0.001
	}
	out.InitialVelocity = float64(initVel)
	return out
}

func (v *View) setNodeLayoutTransition(id NodeID, spec motion.SpringSpec) {
	v.setNodeLayoutTransitionOpts(id, spec, SharedAuto)
}

func (v *View) setNodeLayoutTransitionOpts(id NodeID, spec motion.SpringSpec, mode SharedMode) {
	ct := v.allocColdTransition(id)
	ct.flags |= transFlagLayout
	if ct.flags&transFlagShared == 0 {
		ct.spec = spec
		ct.mode = mode
	}
}

func (v *View) setNodeShared(id NodeID, key uint64, opts ...SharedOpts) {
	ct := v.allocColdTransition(id)
	if ct.sharedKey != 0 && ct.sharedKey != key {
		v.detachNodeFromSharedSlot(id, ct.sharedKey)
		ct.flags &^= transFlagHasPrev
	}
	ct.sharedKey = key
	ct.flags |= transFlagShared
	ct.flags &^= transFlagNoPromote | transFlagCrossfade
	ct.mode = SharedAuto
	ct.velX = 0
	ct.velY = 0
	ct.spec = resolveTransitionSpringSpec()
	if len(opts) > 0 {
		o := opts[0]
		ct.mode = o.Mode
		ct.velX = o.VelocityX
		ct.velY = o.VelocityY
		if o.NoPromote {
			ct.flags |= transFlagNoPromote
		}
		if o.Crossfade {
			ct.flags |= transFlagCrossfade
		}
		if o.Spring != (motion.SpringSpec{}) {
			ct.spec = o.Spring
		}
	}
	v.attachNodeToSharedSlot(id, key)
}

func (v *View) sharedSlotFor(key uint64) (uint32, *sharedElementSlot) {
	if key == 0 || v.sharedMap == nil {
		return 0, nil
	}
	idx := v.sharedMap[key]
	if idx == 0 || int(idx) >= len(v.sharedSlots) {
		return 0, nil
	}
	return idx, &v.sharedSlots[idx]
}

func (v *View) acquireSharedSlot(key uint64) (uint32, *sharedElementSlot) {
	if idx, sl := v.sharedSlotFor(key); sl != nil {
		return idx, sl
	}
	if v.sharedMap == nil {
		v.sharedMap = make(map[uint64]uint32, 8)
	}
	var idx uint32
	if c := len(v.freeSharedSlots); c > 0 {
		idx = v.freeSharedSlots[c-1]
		v.freeSharedSlots = v.freeSharedSlots[:c-1]
	} else {
		idx = uint32(len(v.sharedSlots))
		v.sharedSlots = append(v.sharedSlots, sharedElementSlot{})
	}
	v.sharedSlots[idx] = sharedElementSlot{key: key}
	v.sharedMap[key] = idx
	return idx, &v.sharedSlots[idx]
}

func (v *View) queueSharedPending(key uint64) {
	if key == 0 {
		return
	}
	for _, k := range v.sharedPending {
		if k == key {
			return
		}
	}
	v.sharedPending = append(v.sharedPending, key)
}

func (v *View) attachNodeToSharedSlot(id NodeID, key uint64) {
	_, sl := v.acquireSharedSlot(key)
	for i := 0; i < int(sl.nodeCount); i++ {
		if sl.nodes[i] == id {
			v.queueSharedPending(key)
			return
		}
	}
	if int(sl.nodeCount) < len(sl.nodes) {
		sl.nodes[sl.nodeCount] = id
		sl.nodeCount++
	} else {
		sl.nodes[len(sl.nodes)-1] = id
	}
	v.queueSharedPending(key)
}

func (v *View) releaseSharedSlotIfEmpty(idx uint32) {
	if idx == 0 || int(idx) >= len(v.sharedSlots) {
		return
	}
	sl := &v.sharedSlots[idx]
	if sl.nodeCount == 0 && !sl.hasDepart {
		if v.sharedMap != nil && sl.key != 0 {
			delete(v.sharedMap, sl.key)
		}
		*sl = sharedElementSlot{}
		v.freeSharedSlots = append(v.freeSharedSlots, idx)
	}
}

func (v *View) unhideSharedSource(srcID NodeID) {
	if srcID == 0 || int(srcID) >= len(v.nodes) || !v.nodes[srcID].isAlive() {
		return
	}
	n := &v.nodes[srcID]
	if n.coldLayout == 0 || v.coldLayouts[n.coldLayout].transIdx == 0 {
		return
	}
	ct := &v.coldTransitions[v.coldLayouts[n.coldLayout].transIdx]
	if ct.flags&transFlagHiddenSource != 0 {
		ct.flags &^= transFlagHiddenSource
		v.markTransitionNodeAndParentDirty(srcID)
	}
}

func (v *View) detachNodeFromSharedSlot(id NodeID, key uint64) {
	idx, sl := v.sharedSlotFor(key)
	if sl == nil {
		return
	}
	if sl.hiddenSource == id {
		sl.hiddenSource = 0
	}
	w := 0
	for i := 0; i < int(sl.nodeCount); i++ {
		if sl.nodes[i] != id {
			sl.nodes[w] = sl.nodes[i]
			w++
		}
	}
	for i := w; i < len(sl.nodes); i++ {
		sl.nodes[i] = 0
	}
	sl.nodeCount = uint8(w)
	if sl.hiddenSource != 0 && sl.nodeCount <= 1 {
		srcID := sl.hiddenSource
		sl.hiddenSource = 0
		v.unhideSharedSource(srcID)
	}
	v.releaseSharedSlotIfEmpty(idx)
}

func (v *View) activeColdTransition(n *hotNode) *coldTransition {
	if n == nil || n.coldLayout == 0 {
		return nil
	}
	idx := v.coldLayouts[n.coldLayout].transIdx
	if idx == 0 || int(idx) >= len(v.coldTransitions) {
		return nil
	}
	ct := &v.coldTransitions[idx]
	if ct.flags&transFlagActive == 0 {
		return nil
	}
	return ct
}

func (v *View) isTransitionHiddenSource(n *hotNode) bool {
	if n == nil || n.coldLayout == 0 {
		return false
	}
	idx := v.coldLayouts[n.coldLayout].transIdx
	if idx == 0 || int(idx) >= len(v.coldTransitions) {
		return false
	}
	return v.coldTransitions[idx].flags&transFlagHiddenSource != 0
}

func (v *View) isTransitionPromoted(id NodeID) bool {
	if id == 0 || int(id) >= len(v.nodes) {
		return false
	}
	ct := v.activeColdTransition(&v.nodes[id])
	return ct != nil && ct.flags&transFlagPromoted != 0
}

func (v *View) transitionUsesClip(n *hotNode) bool {
	ct := v.activeColdTransition(n)
	return ct != nil && ct.flags&transFlagUseClip != 0
}

func (v *View) resetColdTransitionOnReuse(idx uint32) {
	if idx == 0 || int(idx) >= len(v.coldTransitions) {
		return
	}
	ct := &v.coldTransitions[idx]
	ct.flags &^= transFlagLayout | transFlagShared | transFlagNoPromote | transFlagCrossfade
	ct.velX = 0
	ct.velY = 0
}

func (v *View) nodeIsUnderScope(id NodeID, targetScope ScopeID) bool {
	if id == 0 || targetScope == 0 || int(id) >= len(v.nodes) {
		return false
	}
	for sc := v.nodes[id].scope; sc != 0 && int(sc) < len(v.scopes); sc = v.scopes[sc].parent {
		if sc == targetScope {
			return true
		}
	}
	return false
}

func (v *View) onScopeExitingPresenceChanged(scID ScopeID, exiting bool) {
	if len(v.transitionNodes) == 0 || scID == 0 {
		return
	}
	for _, id := range v.transitionNodes {
		if !v.nodeIsUnderScope(id, scID) {
			continue
		}
		n := &v.nodes[id]
		if !n.isAlive() || n.coldLayout == 0 {
			continue
		}
		idx := v.coldLayouts[n.coldLayout].transIdx
		if idx == 0 {
			continue
		}
		ct := &v.coldTransitions[idx]
		if ct.flags&transFlagShared == 0 {
			continue
		}
		if exiting {
			ct.flags &^= transFlagNeedReenterFlight
			ct.flags |= transFlagExiting | transFlagNeedExitFlight
		} else {
			wasExiting := ct.flags&transFlagExiting != 0
			ct.flags &^= transFlagExiting | transFlagNeedExitFlight | transFlagHiddenSource
			if wasExiting {
				ct.flags |= transFlagNeedReenterFlight
			}
		}
	}
}

func (v *View) findLiveSharedSource(id NodeID, key uint64) NodeID {
	_, sl := v.sharedSlotFor(key)
	if sl == nil {
		return 0
	}
	if src := sl.hiddenSource; src != 0 && src != id && int(src) < len(v.nodes) && v.nodes[src].isAlive() && !v.nodes[src].isCollapsed() && !v.isNodeInExitingPresence(src) {
		return src
	}
	for i := 0; i < int(sl.nodeCount); i++ {
		nid := sl.nodes[i]
		if nid != 0 && nid != id && int(nid) < len(v.nodes) && v.nodes[nid].isAlive() && !v.nodes[nid].isCollapsed() && !v.isNodeInExitingPresence(nid) {
			return nid
		}
	}
	return 0
}

func (v *View) startExitingSharedFlight(id NodeID, ct *coldTransition, mot *motion.Manager) {
	n := &v.nodes[id]
	wx, wy := v.nodeWorldOrigin(id)
	anchorRect := [4]float32{wx, wy, n.rect[2], n.rect[3]}
	anchorR := v.nodeUniformRadius(n)

	fromRect := anchorRect
	fromR := anchorR
	var vx, vy float32
	if ct.flags&transFlagActive != 0 && ct.flags&transFlagHasPrev != 0 {
		fromRect, fromR, vx, vy = v.currentTransitionVisualRect(ct, ct.lastRect, ct.lastRadius, mot)
	}

	srcID := v.findLiveSharedSource(id, ct.sharedKey)
	if srcID == 0 {
		return
	}
	srcNode := &v.nodes[srcID]
	swx, swy := v.nodeWorldOrigin(srcID)
	destRect := [4]float32{swx, swy, srcNode.rect[2], srcNode.rect[3]}
	destR := v.nodeUniformRadius(srcNode)

	promote := ct.flags&transFlagNoPromote == 0
	v.startFlightWithTarget(ct, fromRect, fromR, anchorRect, anchorR, destRect, destR, vx, vy, promote)
	if ct.flags&transFlagCrossfade != 0 && ct.flags&transFlagActive != 0 && mot != nil && !mot.ReducedMotion() && !ct.spec.Instant {
		ct.trAlpha = mot.AddSpring(toUnitTransitionSpec(ct.spec, 0), 1, 0, nil)
	}
}

func (v *View) releaseTransitionTracks(ct *coldTransition, mot *motion.Manager) {
	if ct == nil {
		return
	}
	rel := func(tr *motion.TrackID) {
		if tr.IsValid() {
			if mot != nil {
				mot.Release(*tr)
			}
			*tr = motion.TrackID{}
		}
	}
	rel(&ct.trDX)
	rel(&ct.trDY)
	rel(&ct.trSX)
	rel(&ct.trSY)
	rel(&ct.trClipW)
	rel(&ct.trClipH)
	rel(&ct.trClipR)
	rel(&ct.trAlpha)
}

func (v *View) snapshotSharedDepart(id NodeID, ct *coldTransition, mot *motion.Manager) {
	if ct == nil || ct.sharedKey == 0 || ct.flags&transFlagHasPrev == 0 {
		return
	}
	_, sl := v.acquireSharedSlot(ct.sharedKey)
	baseRect := v.worldRectForNode(id, ct)
	baseR := v.nodeUniformRadius(&v.nodes[id])
	rect, r, vx, vy := v.currentTransitionVisualRect(ct, baseRect, baseR, mot)
	if rect[2] <= 0 && ct.lastRect[2] > 0 {
		rect = ct.lastRect
		r = ct.lastRadius
	}
	sl.departRect = rect
	sl.departRadius = r
	sl.departVelX = vx
	sl.departVelY = vy
	sl.departFrame = v.frameSeq
	sl.hasDepart = true
	v.queueSharedPending(ct.sharedKey)
}

func (v *View) freeColdTransition(id NodeID, cl *coldLayout) {
	if cl == nil || cl.transIdx == 0 {
		return
	}
	idx := cl.transIdx
	if int(idx) >= len(v.coldTransitions) {
		cl.transIdx = 0
		return
	}
	ct := &v.coldTransitions[idx]
	var mot *motion.Manager
	if v.surf != nil {
		mot = v.surf.Motion()
	}
	if ct.sharedKey != 0 {
		if ct.flags&transFlagShared != 0 && ct.flags&transFlagHasPrev != 0 && ct.flags&transFlagExiting == 0 {
			v.snapshotSharedDepart(id, ct, mot)
		}
		v.detachNodeFromSharedSlot(id, ct.sharedKey)
	}
	v.releaseTransitionTracks(ct, mot)
	removeNodeIDFromSlice(&v.transitionNodes, id)
	removeNodeIDFromSlice(&v.activeTransitionNodes, id)
	*ct = coldTransition{}
	v.freeTransitions = append(v.freeTransitions, idx)
	cl.transIdx = 0
}

func (v *View) nodeUniformRadius(n *hotNode) float32 {
	r := v.nodeRadii(n)
	if r[0] == r[1] && r[0] == r[2] && r[0] == r[3] {
		return r[0]
	}
	return (r[0] + r[1] + r[2] + r[3]) * 0.25
}

func (v *View) worldRectForNode(id NodeID, ct *coldTransition) [4]float32 {
	n := &v.nodes[id]
	if ct != nil && ct.flags&transFlagPromoted != 0 && ct.flags&transFlagHasPrev != 0 {
		return ct.lastRect
	}
	wx, wy := v.nodeWorldOrigin(id)
	return [4]float32{wx, wy, n.rect[2], n.rect[3]}
}

// nodeTransitionOrigin returns the node's layout origin relative to its layer
// ancestor tree without subtracting scroll offsets when unpromoted, so user
// scroll never triggers spurious FLIP animations on LayoutTransition rows.
func (v *View) nodeTransitionOrigin(id NodeID, worldSpace bool) (ox, oy float32) {
	if worldSpace {
		return v.nodeWorldOrigin(id)
	}
	for cur := id; cur != 0 && int(cur) < len(v.nodes); cur = v.nodes[cur].parent {
		if v.isPortalNode(cur) {
			wx, wy := v.nodeWorldOrigin(cur)
			return ox + wx, oy + wy
		}
		ox += v.nodes[cur].rect[0]
		oy += v.nodes[cur].rect[1]
	}
	return ox, oy
}

func (v *View) currentTransitionVisualRect(ct *coldTransition, targetRect [4]float32, targetR float32, mot *motion.Manager) (rect [4]float32, rad float32, velX, velY float32) {
	rect = targetRect
	rad = targetR
	if ct == nil || ct.flags&transFlagActive == 0 || mot == nil {
		return rect, rad, 0, 0
	}
	if ct.trDX.IsValid() {
		if dx, ok := mot.Value(ct.trDX); ok {
			rect[0] += dx
		}
		if vx, ok := mot.SpringVelocity(ct.trDX); ok {
			velX = vx
		}
	}
	if ct.trDY.IsValid() {
		if dy, ok := mot.Value(ct.trDY); ok {
			rect[1] += dy
		}
		if vy, ok := mot.SpringVelocity(ct.trDY); ok {
			velY = vy
		}
	}
	if ct.flags&transFlagUniformScale != 0 {
		s := float32(1)
		if ct.trSX.IsValid() {
			if sv, ok := mot.Value(ct.trSX); ok && sv > 0 {
				s = sv
			}
		}
		cw, ch := targetRect[2], targetRect[3]
		if ct.trClipW.IsValid() {
			if cv, ok := mot.Value(ct.trClipW); ok {
				cw = max(cv, 0)
			}
		}
		if ct.trClipH.IsValid() {
			if cv, ok := mot.Value(ct.trClipH); ok {
				ch = max(cv, 0)
			}
		}
		rect[2] = cw * s
		rect[3] = ch * s
		cr := targetR
		if ct.trClipR.IsValid() {
			if cv, ok := mot.Value(ct.trClipR); ok {
				cr = max(cv, 0)
			}
		}
		rad = cr * s
		return rect, rad, velX, velY
	}
	if ct.trSX.IsValid() {
		if sx, ok := mot.Value(ct.trSX); ok {
			rect[2] *= sx
		}
	}
	if ct.trSY.IsValid() {
		if sy, ok := mot.Value(ct.trSY); ok {
			rect[3] *= sy
		}
	}
	if ct.trClipR.IsValid() {
		if r, ok := mot.Value(ct.trClipR); ok {
			rad = max(r, 0)
		}
	}
	return rect, rad, velX, velY
}

func transitionRectDiffer(a, b [4]float32, ra, rb float32) bool {
	return math.Abs(float64(a[0]-b[0])) > 0.5 ||
		math.Abs(float64(a[1]-b[1])) > 0.5 ||
		math.Abs(float64(a[2]-b[2])) > 0.5 ||
		math.Abs(float64(a[3]-b[3])) > 0.5 ||
		math.Abs(float64(ra-rb)) > 0.5
}

func (v *View) effectiveTransitionMode(id NodeID, ct *coldTransition) SharedMode {
	if ct.flags&transFlagShared == 0 {
		if ct.mode != SharedAuto {
			return ct.mode
		}
		return SharedStretch
	}
	if ct.mode != SharedAuto {
		return ct.mode
	}
	if v.nodes[id].firstChild != 0 || ct.flags&transFlagCrossfade != 0 {
		return SharedEnvelope
	}
	return SharedStretch
}

func (v *View) markTransitionNodeAndParentDirty(id NodeID) {
	if id == 0 || int(id) >= len(v.nodes) || !v.nodes[id].isAlive() {
		return
	}
	v.markNodeDirty(id, nodeDirtyCommit)
	if p := v.nodes[id].parent; p != 0 && int(p) < len(v.nodes) && v.nodes[p].isAlive() {
		v.markNodeDirty(p, nodeDirtyCommit)
	}
	if v.surf != nil {
		v.surf.MarkDirty(input.DirtyPaint)
	}
}

func appendUniqueNodeID(dst []NodeID, id NodeID) []NodeID {
	for _, x := range dst {
		if x == id {
			return dst
		}
	}
	return append(dst, id)
}

func (v *View) startOrRetargetFlight(ct *coldTransition, fromRect [4]float32, fromR float32, toRect [4]float32, toR float32, seedVelX, seedVelY float32, promote bool) {
	v.startFlightWithTarget(ct, fromRect, fromR, toRect, toR, toRect, toR, seedVelX, seedVelY, promote)
}

func (v *View) startFlightWithTarget(ct *coldTransition, fromRect [4]float32, fromR float32, anchorRect [4]float32, anchorR float32, destRect [4]float32, destR float32, seedVelX, seedVelY float32, promote bool) {
	var mot *motion.Manager
	if v.surf != nil {
		mot = v.surf.Motion()
	}
	wasActive := ct.flags&transFlagActive != 0
	sameFromTo := !transitionRectDiffer(fromRect, destRect, fromR, destR) &&
		!transitionRectDiffer(destRect, anchorRect, destR, anchorR) &&
		math.Abs(float64(seedVelX)) <= 1 && math.Abs(float64(seedVelY)) <= 1
	if mot == nil || mot.ReducedMotion() || ct.spec.Instant || sameFromTo {
		v.releaseTransitionTracks(ct, mot)
		ct.lastRect = anchorRect
		ct.lastRadius = anchorR
		ct.flags &^= transFlagActive | transFlagPromoted | transFlagUseClip | transFlagUniformScale | transFlagScaleChanged
		if wasActive {
			removeNodeIDFromSlice(&v.activeTransitionNodes, ct.node)
			ct.epoch++
			v.markTransitionNodeAndParentDirty(ct.node)
		}
		return
	}

	var curSXVel, curSYVel float32
	if wasActive {
		if ct.trSX.IsValid() {
			curSXVel, _ = mot.SpringVelocity(ct.trSX)
		}
		if ct.trSY.IsValid() {
			curSYVel, _ = mot.SpringVelocity(ct.trSY)
		}
	}
	v.releaseTransitionTracks(ct, mot)
	ct.flags &^= transFlagPromoted | transFlagUseClip | transFlagUniformScale | transFlagScaleChanged
	if promote {
		ct.flags |= transFlagPromoted
	}

	dx0 := fromRect[0] - anchorRect[0]
	dx1 := destRect[0] - anchorRect[0]
	if math.Abs(float64(dx0-dx1)) > 0.5 || math.Abs(float64(dx1)) > 0.5 || math.Abs(float64(seedVelX)) > 1 {
		ct.trDX = mot.AddSpring(toDIPTransitionSpec(ct.spec, seedVelX), dx0, dx1, nil)
	}
	dy0 := fromRect[1] - anchorRect[1]
	dy1 := destRect[1] - anchorRect[1]
	if math.Abs(float64(dy0-dy1)) > 0.5 || math.Abs(float64(dy1)) > 0.5 || math.Abs(float64(seedVelY)) > 1 {
		ct.trDY = mot.AddSpring(toDIPTransitionSpec(ct.spec, seedVelY), dy0, dy1, nil)
	}

	mode := v.effectiveTransitionMode(ct.node, ct)
	sizeChanged := anchorRect[2] > 0.5 && anchorRect[3] > 0.5 &&
		fromRect[2] > 0.5 && fromRect[3] > 0.5 &&
		destRect[2] > 0.5 && destRect[3] > 0.5 &&
		(math.Abs(float64(fromRect[2]-destRect[2])) > 0.5 ||
			math.Abs(float64(fromRect[3]-destRect[3])) > 0.5 ||
			math.Abs(float64(destRect[2]-anchorRect[2])) > 0.5 ||
			math.Abs(float64(destRect[3]-anchorRect[3])) > 0.5)
	radiusChanged := math.Abs(float64(fromR-destR)) > 0.5 || math.Abs(float64(destR-anchorR)) > 0.5

	if mode != SharedPosition {
		switch mode {
		case SharedEnvelope:
			if sizeChanged {
				rw0, rh0 := fromRect[2]/anchorRect[2], fromRect[3]/anchorRect[3]
				s0 := max(max(rw0, rh0), 0.01)
				rw1, rh1 := destRect[2]/anchorRect[2], destRect[3]/anchorRect[3]
				s1 := max(max(rw1, rh1), 0.01)

				ct.flags |= transFlagUniformScale | transFlagScaleChanged
				ct.trSX = mot.AddSpring(toUnitTransitionSpec(ct.spec, curSXVel), s0, s1, nil)
				cw0 := min(fromRect[2]/s0, anchorRect[2])
				ch0 := min(fromRect[3]/s0, anchorRect[3])
				cw1 := min(destRect[2]/s1, anchorRect[2])
				ch1 := min(destRect[3]/s1, anchorRect[3])
				needClip := math.Abs(float64(cw0-anchorRect[2])) > 0.5 ||
					math.Abs(float64(ch0-anchorRect[3])) > 0.5 ||
					math.Abs(float64(cw1-anchorRect[2])) > 0.5 ||
					math.Abs(float64(ch1-anchorRect[3])) > 0.5 ||
					radiusChanged
				if needClip {
					ct.flags |= transFlagUseClip
					ct.trClipW = mot.AddSpring(toDIPTransitionSpec(ct.spec, 0), cw0, cw1, nil)
					ct.trClipH = mot.AddSpring(toDIPTransitionSpec(ct.spec, 0), ch0, ch1, nil)
					if radiusChanged || fromR > 0 || destR > 0 || anchorR > 0 {
						ct.trClipR = mot.AddSpring(toDIPTransitionSpec(ct.spec, 0), fromR/s0, destR/s1, nil)
					}
				}
			} else if radiusChanged {
				ct.flags |= transFlagUseClip
				ct.trClipW = mot.AddSpring(toDIPTransitionSpec(ct.spec, 0), anchorRect[2], anchorRect[2], nil)
				ct.trClipH = mot.AddSpring(toDIPTransitionSpec(ct.spec, 0), anchorRect[3], anchorRect[3], nil)
				ct.trClipR = mot.AddSpring(toDIPTransitionSpec(ct.spec, 0), fromR, destR, nil)
			}
		case SharedStretch:
			if sizeChanged {
				sx0 := fromRect[2] / anchorRect[2]
				sy0 := fromRect[3] / anchorRect[3]
				sx1 := destRect[2] / anchorRect[2]
				sy1 := destRect[3] / anchorRect[3]
				ct.flags |= transFlagScaleChanged
				ct.trSX = mot.AddSpring(toUnitTransitionSpec(ct.spec, curSXVel), sx0, sx1, nil)
				ct.trSY = mot.AddSpring(toUnitTransitionSpec(ct.spec, curSYVel), sy0, sy1, nil)
			}
			if radiusChanged {
				ct.flags |= transFlagUseClip
				ct.trClipW = mot.AddSpring(toDIPTransitionSpec(ct.spec, 0), anchorRect[2], anchorRect[2], nil)
				ct.trClipH = mot.AddSpring(toDIPTransitionSpec(ct.spec, 0), anchorRect[3], anchorRect[3], nil)
				ct.trClipR = mot.AddSpring(toDIPTransitionSpec(ct.spec, 0), fromR, destR, nil)
			}
		}
	}

	hasAny := ct.trDX.IsValid() || ct.trDY.IsValid() ||
		ct.trSX.IsValid() || ct.trSY.IsValid() ||
		ct.trClipW.IsValid() || ct.trClipH.IsValid() ||
		ct.trClipR.IsValid() || ct.trAlpha.IsValid()
	if !hasAny {
		ct.lastRect = anchorRect
		ct.lastRadius = anchorR
		ct.flags &^= transFlagActive | transFlagPromoted | transFlagUseClip | transFlagUniformScale | transFlagScaleChanged
		if wasActive {
			removeNodeIDFromSlice(&v.activeTransitionNodes, ct.node)
			ct.epoch++
			v.markTransitionNodeAndParentDirty(ct.node)
		}
		return
	}

	ct.lastRect = anchorRect
	ct.lastRadius = anchorR
	ct.flags |= transFlagActive
	ct.epoch++
	v.activeTransitionNodes = appendUniqueNodeID(v.activeTransitionNodes, ct.node)
	v.markTransitionNodeAndParentDirty(ct.node)
}

func (v *View) syncLayoutTransitions() {
	var mot *motion.Manager
	if v.surf != nil {
		mot = v.surf.Motion()
	}

	// Pass 1: prune dropped transitions and detect layout changes on existing nodes.
	write := 0
	for _, id := range v.transitionNodes {
		if id == 0 || int(id) >= len(v.nodes) || !v.nodes[id].isAlive() {
			continue
		}
		n := &v.nodes[id]
		if n.coldLayout == 0 || v.coldLayouts[n.coldLayout].transIdx == 0 {
			continue
		}
		cl := &v.coldLayouts[n.coldLayout]
		ct := &v.coldTransitions[cl.transIdx]
		if ct.flags&(transFlagLayout|transFlagShared) == 0 {
			// Node dropped transition modifiers during last rebuild: snapshot if it had .Shared before cleanup.
			if ct.sharedKey != 0 {
				if ct.flags&transFlagHasPrev != 0 {
					v.snapshotSharedDepart(id, ct, mot)
				}
				v.detachNodeFromSharedSlot(id, ct.sharedKey)
			}
			v.releaseTransitionTracks(ct, mot)
			wasActive := ct.flags&transFlagActive != 0
			removeNodeIDFromSlice(&v.activeTransitionNodes, id)
			*ct = coldTransition{}
			v.freeTransitions = append(v.freeTransitions, cl.transIdx)
			cl.transIdx = 0
			if wasActive {
				v.markTransitionNodeAndParentDirty(id)
			}
			continue
		}
		v.transitionNodes[write] = id
		write++

		if n.isCollapsed() {
			if ct.flags&transFlagActive != 0 {
				v.releaseTransitionTracks(ct, mot)
				ct.flags &^= transFlagActive | transFlagPromoted | transFlagUseClip | transFlagUniformScale | transFlagScaleChanged
				removeNodeIDFromSlice(&v.activeTransitionNodes, id)
				ct.epoch++
				v.markTransitionNodeAndParentDirty(id)
			}
			ct.flags &^= transFlagHasPrev
			continue
		}

		if ct.flags&transFlagHasPrev == 0 {
			// Newly mounted transition node: Shared slots are matched in Pass 2 below;
			// plain LayoutTransition initializes its baseline rect cleanly here.
			if ct.flags&transFlagShared == 0 {
				ox, oy := v.nodeTransitionOrigin(id, false)
				ct.lastRect = [4]float32{ox, oy, n.rect[2], n.rect[3]}
				ct.lastRadius = v.nodeUniformRadius(n)
				ct.flags |= transFlagHasPrev
			}
			continue
		}

		if ct.flags&transFlagNeedExitFlight != 0 {
			ct.flags &^= transFlagNeedExitFlight
			v.startExitingSharedFlight(id, ct, mot)
			continue
		}
		if ct.flags&transFlagNeedReenterFlight != 0 {
			ct.flags &^= transFlagNeedReenterFlight
			wx, wy := v.nodeWorldOrigin(id)
			toRect := [4]float32{wx, wy, n.rect[2], n.rect[3]}
			toR := v.nodeUniformRadius(n)
			fromRect, fromR := toRect, toR
			var vx, vy float32
			srcID := v.findLiveSharedSource(id, ct.sharedKey)
			if ct.flags&transFlagActive != 0 {
				fromRect, fromR, vx, vy = v.currentTransitionVisualRect(ct, ct.lastRect, ct.lastRadius, mot)
			} else if srcID != 0 {
				srcNode := &v.nodes[srcID]
				swx, swy := v.nodeWorldOrigin(srcID)
				fromRect = [4]float32{swx, swy, srcNode.rect[2], srcNode.rect[3]}
				fromR = v.nodeUniformRadius(srcNode)
			}
			if srcID != 0 {
				if _, sl := v.sharedSlotFor(ct.sharedKey); sl != nil {
					sl.hiddenSource = srcID
				}
				if srcCL := v.nodes[srcID].coldLayout; srcCL != 0 && v.coldLayouts[srcCL].transIdx != 0 {
					srcCT := &v.coldTransitions[v.coldLayouts[srcCL].transIdx]
					if srcCT.flags&transFlagHiddenSource == 0 {
						srcCT.flags |= transFlagHiddenSource
						v.markTransitionNodeAndParentDirty(srcID)
					}
				}
			}
			promote := ct.flags&transFlagNoPromote == 0
			v.startOrRetargetFlight(ct, fromRect, fromR, toRect, toR, vx, vy, promote)
			continue
		}

		// Established node: compare in world space only while promoted to root Layer 0.
		worldSpace := ct.flags&transFlagPromoted != 0
		ox, oy := v.nodeTransitionOrigin(id, worldSpace)
		toRect := [4]float32{ox, oy, n.rect[2], n.rect[3]}
		toR := v.nodeUniformRadius(n)
		if transitionRectDiffer(ct.lastRect, toRect, ct.lastRadius, toR) {
			fromRect := ct.lastRect
			fromR := ct.lastRadius
			var vx, vy float32
			if ct.flags&transFlagActive != 0 {
				fromRect, fromR, vx, vy = v.currentTransitionVisualRect(ct, ct.lastRect, ct.lastRadius, mot)
			}
			v.startOrRetargetFlight(ct, fromRect, fromR, toRect, toR, vx, vy, ct.flags&transFlagPromoted != 0)
		}
	}
	v.transitionNodes = v.transitionNodes[:write]

	// Pass 2: match cross-tree .Shared single-mount handoffs and dual-mount hero pairs.
	if len(v.sharedPending) > 0 {
		for _, key := range v.sharedPending {
			v.matchSharedSlot(key, mot)
		}
		v.sharedPending = v.sharedPending[:0]
	}

	// Prune stale single-mount depart snapshots older than 1 build frame.
	if len(v.sharedSlots) > 1 {
		for i := 1; i < len(v.sharedSlots); i++ {
			sl := &v.sharedSlots[i]
			if sl.key != 0 && sl.hasDepart && v.frameSeq > sl.departFrame+1 {
				sl.hasDepart = false
				v.releaseSharedSlotIfEmpty(uint32(i))
			}
		}
	}
}

func (v *View) matchSharedSlot(key uint64, mot *motion.Manager) {
	_, sl := v.sharedSlotFor(key)
	if sl == nil || sl.nodeCount == 0 {
		return
	}

	// Find any newly mounted shared node (transFlagHasPrev == 0) in this slot,
	// plus an established source node (transFlagHasPrev != 0) for dual-mount hero pairs.
	var newID, srcID NodeID
	for i := 0; i < int(sl.nodeCount); i++ {
		id := sl.nodes[i]
		if id == 0 || int(id) >= len(v.nodes) || !v.nodes[id].isAlive() || v.nodes[id].isCollapsed() {
			continue
		}
		n := &v.nodes[id]
		if n.coldLayout == 0 || v.coldLayouts[n.coldLayout].transIdx == 0 {
			continue
		}
		ct := &v.coldTransitions[v.coldLayouts[n.coldLayout].transIdx]
		if ct.flags&transFlagHasPrev == 0 {
			newID = id
		} else if srcID == 0 {
			srcID = id
		}
	}
	if newID == 0 {
		return
	}

	dstNode := &v.nodes[newID]
	dstCT := &v.coldTransitions[v.coldLayouts[dstNode.coldLayout].transIdx]
	wx, wy := v.nodeWorldOrigin(newID)
	toRect := [4]float32{wx, wy, dstNode.rect[2], dstNode.rect[3]}
	toR := v.nodeUniformRadius(dstNode)

	if srcID != 0 {
		// Dual-mount hero morph: fly dstID from live srcID geometry while hiding srcID.
		srcNode := &v.nodes[srcID]
		srcCT := &v.coldTransitions[v.coldLayouts[srcNode.coldLayout].transIdx]
		srcWX, srcWY := v.nodeWorldOrigin(srcID)
		srcBase := [4]float32{srcWX, srcWY, srcNode.rect[2], srcNode.rect[3]}
		srcR := v.nodeUniformRadius(srcNode)
		fromRect, fromR, vx, vy := v.currentTransitionVisualRect(srcCT, srcBase, srcR, mot)
		if dstCT.velX != 0 || dstCT.velY != 0 {
			vx, vy = dstCT.velX, dstCT.velY
		}
		promote := dstCT.flags&transFlagNoPromote == 0
		v.startOrRetargetFlight(dstCT, fromRect, fromR, toRect, toR, vx, vy, promote)
		if dstCT.flags&transFlagCrossfade != 0 && dstCT.flags&transFlagActive != 0 && mot != nil && !mot.ReducedMotion() && !dstCT.spec.Instant {
			dstCT.trAlpha = mot.AddSpring(toUnitTransitionSpec(dstCT.spec, 0), 0, 1, nil)
		}
		dstCT.flags |= transFlagHasPrev
		if !promote {
			lx, ly := v.nodeTransitionOrigin(newID, false)
			dstCT.lastRect = [4]float32{lx, ly, dstNode.rect[2], dstNode.rect[3]}
		}

		// Hide paired source card so there is zero double-card ghosting until hero closes.
		if sl.hiddenSource != 0 && sl.hiddenSource != srcID {
			prevSrc := sl.hiddenSource
			sl.hiddenSource = 0
			v.unhideSharedSource(prevSrc)
		}
		sl.hiddenSource = srcID
		if srcCT.flags&transFlagHiddenSource == 0 {
			srcCT.flags |= transFlagHiddenSource
			v.markTransitionNodeAndParentDirty(srcID)
		}
		sl.hasDepart = false
		return
	}

	if sl.hasDepart && v.frameSeq <= sl.departFrame+1 {
		// Single-mount cross-tree handoff (e.g., active tab indicator).
		vx, vy := sl.departVelX, sl.departVelY
		if dstCT.velX != 0 || dstCT.velY != 0 {
			vx, vy = dstCT.velX, dstCT.velY
		}
		promote := dstCT.flags&transFlagNoPromote == 0
		v.startOrRetargetFlight(dstCT, sl.departRect, sl.departRadius, toRect, toR, vx, vy, promote)
		dstCT.flags |= transFlagHasPrev
		if !promote || dstCT.flags&transFlagActive == 0 {
			lx, ly := v.nodeTransitionOrigin(newID, false)
			dstCT.lastRect = [4]float32{lx, ly, dstNode.rect[2], dstNode.rect[3]}
		}
		sl.hasDepart = false
		return
	}

	// First mount with no outgoing source: record baseline without animation.
	lx, ly := v.nodeTransitionOrigin(newID, false)
	dstCT.lastRect = [4]float32{lx, ly, dstNode.rect[2], dstNode.rect[3]}
	dstCT.lastRadius = toR
	dstCT.flags |= transFlagHasPrev
}

func (v *View) reclaimSettledTransitions() bool {
	if len(v.activeTransitionNodes) == 0 {
		return false
	}
	var mot *motion.Manager
	if v.surf != nil {
		mot = v.surf.Motion()
	}
	anyReclaimed := false
	write := 0
	for _, id := range v.activeTransitionNodes {
		if id == 0 || int(id) >= len(v.nodes) || !v.nodes[id].isAlive() {
			continue
		}
		n := &v.nodes[id]
		if n.coldLayout == 0 || v.coldLayouts[n.coldLayout].transIdx == 0 {
			continue
		}
		ct := &v.coldTransitions[v.coldLayouts[n.coldLayout].transIdx]
		if ct.flags&transFlagActive == 0 {
			continue
		}
		stillActive := false
		if mot != nil {
			stillActive = (ct.trDX.IsValid() && mot.IsActive(ct.trDX)) ||
				(ct.trDY.IsValid() && mot.IsActive(ct.trDY)) ||
				(ct.trSX.IsValid() && mot.IsActive(ct.trSX)) ||
				(ct.trSY.IsValid() && mot.IsActive(ct.trSY)) ||
				(ct.trClipW.IsValid() && mot.IsActive(ct.trClipW)) ||
				(ct.trClipH.IsValid() && mot.IsActive(ct.trClipH)) ||
				(ct.trClipR.IsValid() && mot.IsActive(ct.trClipR)) ||
				(ct.trAlpha.IsValid() && mot.IsActive(ct.trAlpha))
		}
		if stillActive {
			v.activeTransitionNodes[write] = id
			write++
			continue
		}
		v.releaseTransitionTracks(ct, mot)
		if ct.flags&transFlagExiting != 0 {
			// Exiting hero reached source card: unhide source and hide exiting hero
			// smoothly without snapping hero back to its open full-screen frame.
			if srcID := v.findLiveSharedSource(id, ct.sharedKey); srcID != 0 {
				if _, sl := v.sharedSlotFor(ct.sharedKey); sl != nil && sl.hiddenSource == srcID {
					sl.hiddenSource = 0
				}
				v.unhideSharedSource(srcID)
			}
			ct.flags |= transFlagHiddenSource
			ct.flags &^= transFlagActive | transFlagPromoted | transFlagUseClip | transFlagUniformScale | transFlagScaleChanged
		} else {
			ct.flags &^= transFlagActive | transFlagPromoted | transFlagUseClip | transFlagUniformScale | transFlagScaleChanged
			if ct.flags&transFlagShared != 0 {
				lx, ly := v.nodeTransitionOrigin(id, false)
				ct.lastRect = [4]float32{lx, ly, n.rect[2], n.rect[3]}
			}
		}
		ct.epoch++
		v.markTransitionNodeAndParentDirty(id)
		anyReclaimed = true
	}
	v.activeTransitionNodes = v.activeTransitionNodes[:write]
	return anyReclaimed
}

func (v *View) applyColdTransitionLinks(n *hotNode, cl *coldLayer, lb binding.LayerBindingID) {
	ct := v.activeColdTransition(n)
	if ct == nil || v.surf == nil {
		return
	}
	tbl := v.surf.Bindings()
	if tbl == nil || lb == 0 {
		return
	}
	addTrackLink := func(tr motion.TrackID, kind binding.LinkTargetKind) {
		if !tr.IsValid() {
			return
		}
		ll := v.allocColdLayerLinks(cl)
		lk := tbl.AddLink(binding.LinkSpec{
			Motion:     tr,
			TargetKind: kind,
			LayerBind:  lb,
			InMax:      1,
			OutMax:     1,
		})
		if lk != 0 && int(ll.linkCount) < len(ll.links) {
			ll.links[ll.linkCount] = lk
			ll.linkCount++
		}
	}
	addTrackLink(ct.trDX, binding.LinkLayerDX)
	addTrackLink(ct.trDY, binding.LinkLayerDY)
	if ct.flags&transFlagUniformScale != 0 {
		addTrackLink(ct.trSX, binding.LinkLayerScale)
	} else {
		addTrackLink(ct.trSX, binding.LinkLayerScaleX)
		addTrackLink(ct.trSY, binding.LinkLayerScaleY)
	}
	addTrackLink(ct.trClipW, binding.LinkLayerClipW)
	addTrackLink(ct.trClipH, binding.LinkLayerClipH)
	addTrackLink(ct.trClipR, binding.LinkLayerClipRadius)
	addTrackLink(ct.trAlpha, binding.LinkLayerOpacity)
}

func appendLayerBindingFlagsForTransition(flags scene.LayerFlags, hasClip bool, ct *coldTransition, radii [4]float32) (scene.LayerFlags, bool) {
	if ct != nil && ct.flags&transFlagUseClip != 0 {
		hasClip = true
		if flags&(scene.LayerClipRect|scene.LayerClipRounded) == 0 {
			if ct.trClipR.IsValid() || radii != ([4]float32{}) {
				flags |= scene.LayerClipRounded
			} else {
				flags |= scene.LayerClipRect
			}
		}
	}
	return flags, hasClip
}
