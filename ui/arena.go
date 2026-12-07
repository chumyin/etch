package ui

import (
	"math"
	"unsafe"
)

func growSlab[T any](s []T, minCap int) []T {
	newCap := max(cap(s)*2, max(minCap, 16))
	grown := make([]T, len(s), newCap)
	copy(grown, s)
	return grown
}

func appendSlab[T any](s []T, elem T) []T {
	if len(s) == cap(s) {
		s = growSlab(s, len(s)+1)
	}
	return append(s, elem)
}

func (v *View) markScopeDirtyFlag(scID ScopeID) {
	if int(scID) >= len(v.scopes) || !v.scopes[scID].alive {
		return
	}
	ss := &v.scopes[scID]
	if !ss.dirty {
		ss.dirty = true
		v.dirtyScopes = append(v.dirtyScopes, scID)
	}
}

func (v *View) noteCommitDirty(id NodeID) {
	if v.ctx.curScope != 0 || v.dirtyCommitOverflow {
		return
	}
	for _, existing := range v.dirtyCommitNodes {
		if existing == id {
			return
		}
	}
	if len(v.dirtyCommitNodes) >= 16 {
		v.dirtyCommitOverflow = true
		v.dirtyCommitNodes = v.dirtyCommitNodes[:0]
		return
	}
	v.dirtyCommitNodes = append(v.dirtyCommitNodes, id)
}

func (v *View) markNodeDirty(id NodeID, bits uint8) {
	if id == 0 || int(id) >= len(v.nodes) || !v.nodes[id].isAlive() {
		return
	}
	v.nodes[id].dirty |= bits
	if bits&nodeDirtyCommit != 0 {
		v.noteCommitDirty(id)
	}
	stopLayout := v.nodes[id].isRelayoutBoundary() && bits&nodeDirtyBuild == 0
	var prop uint8
	if bits&nodeDirtyLayout != 0 {
		if stopLayout {
			if v.nodes[id].dirty&nodeDirtyBoundary == 0 {
				v.nodes[id].dirty |= nodeDirtyBoundary
				v.dirtyBoundaries = append(v.dirtyBoundaries, id)
			}
		} else {
			prop |= nodeDirtySubtreeLayout
		}
	}
	if bits&nodeDirtyCommit != 0 {
		prop |= nodeDirtySubtreeCommit
	}
	if prop == 0 {
		return
	}
	for p := v.nodes[id].parent; p != 0 && int(p) < len(v.nodes); p = v.nodes[p].parent {
		pn := &v.nodes[p]
		if !pn.isAlive() || pn.dirty&prop == prop {
			break
		}
		pn.dirty |= prop
		if prop&nodeDirtySubtreeLayout != 0 && pn.isRelayoutBoundary() {
			if pn.dirty&nodeDirtyBoundary == 0 {
				pn.dirty |= nodeDirtyBoundary
				v.dirtyBoundaries = append(v.dirtyBoundaries, p)
			}
			prop &^= nodeDirtySubtreeLayout
			if prop == 0 {
				break
			}
		}
	}
}

func (v *View) allocNode(scope ScopeID, key NodeKey, kind nodeKind) NodeID {
	var id NodeID
	if n := len(v.freeNodes); n > 0 {
		id = v.freeNodes[n-1]
		v.freeNodes = v.freeNodes[:n-1]
	} else {
		id = NodeID(len(v.nodes))
		v.nodes = appendSlab(v.nodes, hotNode{})
		v.nodeGen = appendSlab(v.nodeGen, uint32(0))
	}
	for len(v.nodeGen) <= int(id) {
		v.nodeGen = appendSlab(v.nodeGen, uint32(0))
	}
	gen := v.nodeGen[id] + 1
	if gen == 0 {
		gen = 1
	}
	v.nodeGen[id] = gen
	v.nodes[id] = hotNode{
		key:   key,
		scope: scope,
		kind:  kind,
		flags: nodeFlagAlive,
		dirty: nodeDirtyBuild | nodeDirtyLayout | nodeDirtyCommit,
	}
	v.liveNodes++
	if v.dev != nil && v.dev.callsitesEnabled.Load() {
		v.captureNodeCallsite(id)
	}
	return id
}

func (v *View) hasKeyIndexedBit(id NodeID) bool {
	w := int(id >> 6)
	return w < len(v.keyIndexedBits) && (v.keyIndexedBits[w]&(uint64(1)<<(id&63))) != 0
}

func (v *View) setKeyIndexedBit(id NodeID) {
	if need := int(len(v.nodes)>>6) + 1; len(v.keyIndexedBits) < need {
		grown := make([]uint64, need)
		copy(grown, v.keyIndexedBits)
		v.keyIndexedBits = grown
	}
	v.keyIndexedBits[id>>6] |= uint64(1) << (id & 63)
}

func (v *View) clearKeyIndexedBit(id NodeID) {
	w := int(id >> 6)
	if w < len(v.keyIndexedBits) {
		v.keyIndexedBits[w] &^= uint64(1) << (id & 63)
	}
}

func (v *View) ensureNodeKeyIndexed(id NodeID) {
	if v == nil || id == 0 || int(id) >= len(v.nodes) || !v.nodes[id].isAlive() {
		return
	}
	if v.hasKeyIndexedBit(id) && v.keyToNode != nil && v.keyToNode[v.nodes[id].key] == id {
		return
	}
	if v.keyToNode == nil {
		v.keyToNode = make(map[NodeKey]NodeID, 8)
	}
	v.keyToNode[v.nodes[id].key] = id
	v.setKeyIndexedBit(id)
}

func (v *View) allocScope() ScopeID {
	var id ScopeID
	if n := len(v.freeScopes); n > 0 {
		id = v.freeScopes[n-1]
		v.freeScopes = v.freeScopes[:n-1]
	} else {
		id = ScopeID(len(v.scopes))
		v.scopes = appendSlab(v.scopes, scopeSlot{})
	}
	v.scopes[id] = scopeSlot{alive: true, dirty: true}
	v.liveScopes++
	return id
}

func (v *View) allocColdPaint(n *hotNode) *coldPaint {
	if n.coldPaint != 0 {
		return &v.coldPaints[n.coldPaint]
	}
	var idx uint32
	if c := len(v.freePaints); c > 0 {
		idx = v.freePaints[c-1]
		v.freePaints = v.freePaints[:c-1]
	} else {
		idx = uint32(len(v.coldPaints))
		v.coldPaints = appendSlab(v.coldPaints, coldPaint{})
	}
	v.coldPaints[idx] = coldPaint{}
	n.coldPaint = idx
	return &v.coldPaints[idx]
}

func (v *View) allocColdStatePaint(cp *coldPaint) *coldStatePaint {
	if cp.stateIdx != 0 {
		return &v.coldStatePaints[cp.stateIdx]
	}
	var idx uint32
	if c := len(v.freeStatePaints); c > 0 {
		idx = v.freeStatePaints[c-1]
		v.freeStatePaints = v.freeStatePaints[:c-1]
	} else {
		idx = uint32(len(v.coldStatePaints))
		v.coldStatePaints = appendSlab(v.coldStatePaints, coldStatePaint{})
	}
	v.coldStatePaints[idx] = coldStatePaint{}
	cp.stateIdx = idx
	return &v.coldStatePaints[idx]
}

func (v *View) allocColdStateExtra(csp *coldStatePaint) *coldStateExtra {
	if csp.extraIdx != 0 {
		return &v.coldStateExtras[csp.extraIdx]
	}
	var idx uint32
	if c := len(v.freeStateExtras); c > 0 {
		idx = v.freeStateExtras[c-1]
		v.freeStateExtras = v.freeStateExtras[:c-1]
	} else {
		idx = uint32(len(v.coldStateExtras))
		v.coldStateExtras = append(v.coldStateExtras, coldStateExtra{})
	}
	v.coldStateExtras[idx] = coldStateExtra{}
	csp.extraIdx = idx
	return &v.coldStateExtras[idx]
}

func (v *View) allocBrushSlot(slot *uint32) *nodeBrushSlot {
	if *slot != 0 {
		return &v.brushSlots[*slot]
	}
	var idx uint32
	if n := len(v.freeBrushSlots); n > 0 {
		idx = v.freeBrushSlots[n-1]
		v.freeBrushSlots = v.freeBrushSlots[:n-1]
	} else {
		idx = uint32(len(v.brushSlots))
		v.brushSlots = append(v.brushSlots, nodeBrushSlot{})
	}
	v.brushSlots[idx] = nodeBrushSlot{}
	*slot = idx
	return &v.brushSlots[idx]
}

func (v *View) freeBrushSlot(slot *uint32) {
	idx := *slot
	if idx == 0 {
		return
	}
	bs := &v.brushSlots[idx]
	if bs.brushID != 0 && v.surf != nil && v.surf.Scene() != nil {
		v.surf.Scene().Brushes().Free(bs.brushID)
	}
	*bs = nodeBrushSlot{}
	v.freeBrushSlots = append(v.freeBrushSlots, idx)
	*slot = 0
}

func (v *View) allocColdBorder(cp *coldPaint) *coldBorder {
	if cp.borderIdx != 0 {
		return &v.coldBorders[cp.borderIdx]
	}
	var idx uint32
	if c := len(v.freeBorders); c > 0 {
		idx = v.freeBorders[c-1]
		v.freeBorders = v.freeBorders[:c-1]
	} else {
		idx = uint32(len(v.coldBorders))
		v.coldBorders = append(v.coldBorders, coldBorder{})
	}
	v.coldBorders[idx] = coldBorder{}
	cp.borderIdx = idx
	return &v.coldBorders[idx]
}

func (v *View) allocColdShadowSlot() uint32 {
	var idx uint32
	if c := len(v.freeShadows); c > 0 {
		idx = v.freeShadows[c-1]
		v.freeShadows = v.freeShadows[:c-1]
	} else {
		idx = uint32(len(v.coldShadows))
		v.coldShadows = append(v.coldShadows, coldShadow{})
	}
	v.coldShadows[idx] = coldShadow{}
	return idx
}

func (v *View) allocColdShadow(cp *coldPaint) *coldShadow {
	if cp.shadowIdx != 0 {
		return &v.coldShadows[cp.shadowIdx]
	}
	idx := v.allocColdShadowSlot()
	cp.shadowIdx = idx
	return &v.coldShadows[idx]
}

func (v *View) allocColdBlur(cp *coldPaint) *coldBlur {
	if cp.blurIdx != 0 {
		return &v.coldBlurs[cp.blurIdx]
	}
	var idx uint32
	if c := len(v.freeBlurs); c > 0 {
		idx = v.freeBlurs[c-1]
		v.freeBlurs = v.freeBlurs[:c-1]
	} else {
		idx = uint32(len(v.coldBlurs))
		v.coldBlurs = append(v.coldBlurs, coldBlur{})
	}
	v.coldBlurs[idx] = coldBlur{}
	cp.blurIdx = idx
	return &v.coldBlurs[idx]
}

func (v *View) allocColdFilterSlot() uint32 {
	var idx uint32
	if c := len(v.freeFilters); c > 0 {
		idx = v.freeFilters[c-1]
		v.freeFilters = v.freeFilters[:c-1]
	} else {
		idx = uint32(len(v.coldFilters))
		v.coldFilters = append(v.coldFilters, coldFilter{})
	}
	v.coldFilters[idx] = coldFilter{}
	return idx
}

func (v *View) allocColdCustomEffectSlot() uint32 {
	var idx uint32
	if c := len(v.freeCustomEffects); c > 0 {
		idx = v.freeCustomEffects[c-1]
		v.freeCustomEffects = v.freeCustomEffects[:c-1]
	} else {
		idx = uint32(len(v.coldCustomEffects))
		v.coldCustomEffects = append(v.coldCustomEffects, coldCustomEffect{})
	}
	v.coldCustomEffects[idx] = coldCustomEffect{}
	return idx
}

func (v *View) allocColdCustomEffectForLayer(cl *coldLayer) *coldCustomEffect {
	if cl.effectIdx != 0 {
		return &v.coldCustomEffects[cl.effectIdx]
	}
	idx := v.allocColdCustomEffectSlot()
	cl.effectIdx = idx
	return &v.coldCustomEffects[idx]
}

func (v *View) allocColdCustomEffectForPaint(cp *coldPaint) *coldCustomEffect {
	if cp.backdropEffectIdx != 0 {
		return &v.coldCustomEffects[cp.backdropEffectIdx]
	}
	idx := v.allocColdCustomEffectSlot()
	cp.backdropEffectIdx = idx
	return &v.coldCustomEffects[idx]
}

func (v *View) allocColdTransform3D(cl *coldLayer) *coldTransform3D {
	if cl.tr3dIdx != 0 {
		return &v.coldTransforms3D[cl.tr3dIdx]
	}
	var idx uint32
	if c := len(v.freeTransforms3D); c > 0 {
		idx = v.freeTransforms3D[c-1]
		v.freeTransforms3D = v.freeTransforms3D[:c-1]
	} else {
		idx = uint32(len(v.coldTransforms3D))
		v.coldTransforms3D = append(v.coldTransforms3D, coldTransform3D{})
	}
	v.coldTransforms3D[idx] = coldTransform3D{}
	cl.tr3dIdx = idx
	return &v.coldTransforms3D[idx]
}

func (v *View) allocColdLayerLinks(cl *coldLayer) *coldLayerLinks {
	if cl.linksIdx != 0 {
		return &v.coldLayerLinks[cl.linksIdx]
	}
	var idx uint32
	if c := len(v.freeLayerLinks); c > 0 {
		idx = v.freeLayerLinks[c-1]
		v.freeLayerLinks = v.freeLayerLinks[:c-1]
	} else {
		idx = uint32(len(v.coldLayerLinks))
		v.coldLayerLinks = append(v.coldLayerLinks, coldLayerLinks{})
	}
	v.coldLayerLinks[idx] = coldLayerLinks{}
	cl.linksIdx = idx
	return &v.coldLayerLinks[idx]
}

func (v *View) allocColdLayer(n *hotNode) *coldLayer {
	if n.coldLayer != 0 {
		return &v.coldLayers[n.coldLayer]
	}
	var idx uint32
	if c := len(v.freeLayers); c > 0 {
		idx = v.freeLayers[c-1]
		v.freeLayers = v.freeLayers[:c-1]
	} else {
		idx = uint32(len(v.coldLayers))
		v.coldLayers = appendSlab(v.coldLayers, coldLayer{})
	}
	v.coldLayers[idx] = coldLayer{sx: Float{val: 1}, sy: Float{val: 1}, op: Float{val: 1}, opacity: 1}
	n.coldLayer = idx
	return &v.coldLayers[idx]
}

func (v *View) allocColdTransition(id NodeID) *coldTransition {
	cl := v.allocColdLayout(&v.nodes[id])
	if cl.transIdx != 0 {
		return &v.coldTransitions[cl.transIdx]
	}
	var idx uint32
	if c := len(v.freeTransitions); c > 0 {
		idx = v.freeTransitions[c-1]
		v.freeTransitions = v.freeTransitions[:c-1]
	} else {
		idx = uint32(len(v.coldTransitions))
		v.coldTransitions = append(v.coldTransitions, coldTransition{})
	}
	v.coldTransitions[idx] = coldTransition{node: id}
	cl.transIdx = idx
	v.transitionNodes = append(v.transitionNodes, id)
	return &v.coldTransitions[idx]
}

func (v *View) allocColdText(n *hotNode) *coldText {
	if n.coldText != 0 {
		return &v.coldTexts[n.coldText]
	}
	var idx uint32
	if c := len(v.freeTexts); c > 0 {
		idx = v.freeTexts[c-1]
		v.freeTexts = v.freeTexts[:c-1]
	} else {
		idx = uint32(len(v.coldTexts))
		v.coldTexts = appendSlab(v.coldTexts, coldText{})
		v.pendingMu.Lock()
		v.pendingTxtQueued = appendSlab(v.pendingTxtQueued, false)
		v.pendingMu.Unlock()
	}
	gen := v.coldTexts[idx].gen + 1
	if gen == 0 {
		gen = 1
	}
	v.coldTexts[idx] = coldText{gen: gen}
	n.coldText = idx
	v.liveTexts++
	return &v.coldTexts[idx]
}

func (v *View) coldTextExtraOf(ct *coldText) *coldTextExtra {
	if ct == nil || ct.extraIdx == 0 {
		return nil
	}
	return &v.coldTextExtras[ct.extraIdx]
}

func (v *View) allocColdTextExtra(ct *coldText) *coldTextExtra {
	if ct.extraIdx != 0 {
		return &v.coldTextExtras[ct.extraIdx]
	}
	var idx uint32
	if c := len(v.freeTextExtras); c > 0 {
		idx = v.freeTextExtras[c-1]
		v.freeTextExtras = v.freeTextExtras[:c-1]
	} else {
		idx = uint32(len(v.coldTextExtras))
		v.coldTextExtras = appendSlab(v.coldTextExtras, coldTextExtra{})
	}
	v.coldTextExtras[idx] = coldTextExtra{}
	ct.extraIdx = idx
	return &v.coldTextExtras[idx]
}

func (v *View) freeColdTextExtra(ct *coldText) {
	if ct == nil || ct.extraIdx == 0 {
		return
	}
	idx := ct.extraIdx
	v.coldTextExtras[idx] = coldTextExtra{}
	v.freeTextExtras = append(v.freeTextExtras, idx)
	ct.extraIdx = 0
}

func (v *View) allocColdLayout(n *hotNode) *coldLayout {
	if n.coldLayout != 0 {
		return &v.coldLayouts[n.coldLayout]
	}
	var idx uint32
	if c := len(v.freeLayouts); c > 0 {
		idx = v.freeLayouts[c-1]
		v.freeLayouts = v.freeLayouts[:c-1]
	} else {
		idx = uint32(len(v.coldLayouts))
		v.coldLayouts = appendSlab(v.coldLayouts, coldLayout{})
	}
	v.coldLayouts[idx] = coldLayout{}
	n.coldLayout = idx
	return &v.coldLayouts[idx]
}

func (v *View) allocColdMeasureCache(cl *coldLayout) *coldMeasureCache {
	if cl.measIdx != 0 {
		return &v.coldMeasureCaches[cl.measIdx]
	}
	var idx uint32
	if c := len(v.freeMeasureCaches); c > 0 {
		idx = v.freeMeasureCaches[c-1]
		v.freeMeasureCaches = v.freeMeasureCaches[:c-1]
	} else {
		idx = uint32(len(v.coldMeasureCaches))
		v.coldMeasureCaches = appendSlab(v.coldMeasureCaches, coldMeasureCache{})
	}
	v.coldMeasureCaches[idx] = coldMeasureCache{}
	cl.measIdx = idx
	return &v.coldMeasureCaches[idx]
}

func (v *View) freeColdMeasureCache(cl *coldLayout) {
	if cl.measIdx == 0 {
		return
	}
	idx := cl.measIdx
	v.coldMeasureCaches[idx] = coldMeasureCache{}
	v.freeMeasureCaches = append(v.freeMeasureCaches, idx)
	cl.measIdx = 0
}

func (v *View) allocColdLayoutExtra(cl *coldLayout) *coldLayoutExtra {
	if cl.extraIdx != 0 {
		return &v.coldLayoutExtras[cl.extraIdx]
	}
	var idx uint32
	if c := len(v.freeLayoutExtras); c > 0 {
		idx = v.freeLayoutExtras[c-1]
		v.freeLayoutExtras = v.freeLayoutExtras[:c-1]
	} else {
		idx = uint32(len(v.coldLayoutExtras))
		v.coldLayoutExtras = appendSlab(v.coldLayoutExtras, coldLayoutExtra{})
	}
	v.coldLayoutExtras[idx] = coldLayoutExtra{}
	cl.extraIdx = idx
	return &v.coldLayoutExtras[idx]
}

func (v *View) allocColdGrid(cl *coldLayout) *coldGrid {
	if cl.gridIdx != 0 {
		return &v.coldGrids[cl.gridIdx]
	}
	var idx uint32
	if c := len(v.freeGrids); c > 0 {
		idx = v.freeGrids[c-1]
		v.freeGrids = v.freeGrids[:c-1]
	} else {
		idx = uint32(len(v.coldGrids))
		v.coldGrids = append(v.coldGrids, coldGrid{})
	}
	v.coldGrids[idx] = coldGrid{}
	v.liveGrids++
	cl.gridIdx = idx
	return &v.coldGrids[idx]
}

func (v *View) setGridTracks(off *uint32, curLen, curCap *uint16, tracks []Track) bool {
	if len(tracks) == 0 {
		changed := *curLen != 0
		*curLen = 0
		return changed
	}
	if len(tracks) <= int(*curCap) {
		dst := v.gridTracks[*off : *off+uint32(len(tracks))]
		changed := int(*curLen) != len(tracks)
		if !changed {
			for i := range tracks {
				if dst[i] != tracks[i] {
					changed = true
					break
				}
			}
		}
		copy(dst, tracks)
		*curLen = uint16(len(tracks))
		return changed
	}
	*off = uint32(len(v.gridTracks))
	v.gridTracks = append(v.gridTracks, tracks...)
	*curLen = uint16(len(tracks))
	*curCap = uint16(len(tracks))
	return true
}

func (v *View) allocColdAnchor(cl *coldLayout) *coldAnchor {
	if cl.anchorIdx != 0 {
		return &v.coldAnchors[cl.anchorIdx]
	}
	var idx uint32
	if c := len(v.freeAnchors); c > 0 {
		idx = v.freeAnchors[c-1]
		v.freeAnchors = v.freeAnchors[:c-1]
	} else {
		idx = uint32(len(v.coldAnchors))
		v.coldAnchors = append(v.coldAnchors, coldAnchor{})
	}
	v.coldAnchors[idx] = coldAnchor{}
	if int(idx) < len(v.coldAnchorRefs) {
		v.coldAnchorRefs[idx] = nil
	}
	v.liveAnchors++
	cl.anchorIdx = idx
	return &v.coldAnchors[idx]
}

func (v *View) setColdAnchorRef(idx uint32, target *Ref) {
	if idx == 0 {
		return
	}
	if target == nil {
		if int(idx) < len(v.coldAnchorRefs) {
			v.coldAnchorRefs[idx] = nil
		}
		return
	}
	for len(v.coldAnchorRefs) <= int(idx) {
		v.coldAnchorRefs = append(v.coldAnchorRefs, nil)
	}
	v.coldAnchorRefs[idx] = target
}

func (v *View) allocNodeHook(id NodeID, cl *coldLayout) *nodeHook {
	if cl.hookIdx != 0 {
		hk := &v.nodeHooks[cl.hookIdx]
		hk.node = id
		return hk
	}
	var idx uint32
	if c := len(v.freeHooks); c > 0 {
		idx = v.freeHooks[c-1]
		v.freeHooks = v.freeHooks[:c-1]
	} else {
		idx = uint32(len(v.nodeHooks))
		v.nodeHooks = appendSlab(v.nodeHooks, nodeHook{})
	}
	v.nodeHooks[idx] = nodeHook{node: id}
	cl.hookIdx = idx
	return &v.nodeHooks[idx]
}

func (v *View) allocColorBind(slot *uint32) *colorBindingRes {
	if *slot != 0 {
		return &v.colorBinds[*slot]
	}
	var idx uint32
	if n := len(v.freeColorBinds); n > 0 {
		idx = v.freeColorBinds[n-1]
		v.freeColorBinds = v.freeColorBinds[:n-1]
	} else {
		idx = uint32(len(v.colorBinds))
		v.colorBinds = appendSlab(v.colorBinds, colorBindingRes{})
	}
	v.colorBinds[idx] = colorBindingRes{}
	*slot = idx
	return &v.colorBinds[idx]
}

// ArenaStats returns live node/scope counts, hot+cold slab memory, and hotNode size.
func (dv DevView) ArenaStats() DevArenaStats {
	v := dv.v
	if v == nil {
		return DevArenaStats{}
	}
	hotB := len(v.nodes) * int(unsafe.Sizeof(hotNode{}))
	coldB := len(v.coldLayouts)*int(unsafe.Sizeof(coldLayout{})) +
		len(v.coldMeasureCaches)*int(unsafe.Sizeof(coldMeasureCache{})) +
		len(v.coldLayoutExtras)*int(unsafe.Sizeof(coldLayoutExtra{})) +
		len(v.coldGrids)*int(unsafe.Sizeof(coldGrid{})) +
		len(v.gridTracks)*int(unsafe.Sizeof(Track{})) +
		len(v.coldAnchors)*int(unsafe.Sizeof(coldAnchor{})) +
		len(v.coldScrolls)*int(unsafe.Sizeof(coldScroll{})) +
		len(v.coldStickies)*int(unsafe.Sizeof(coldSticky{})) +
		len(v.coldPaints)*int(unsafe.Sizeof(coldPaint{})) +
		len(v.brushSlots)*int(unsafe.Sizeof(nodeBrushSlot{})) +
		len(v.coldStatePaints)*int(unsafe.Sizeof(coldStatePaint{})) +
		len(v.coldStateExtras)*int(unsafe.Sizeof(coldStateExtra{})) +
		len(v.coldBorders)*int(unsafe.Sizeof(coldBorder{})) +
		len(v.coldShadows)*int(unsafe.Sizeof(coldShadow{})) +
		len(v.coldBlurs)*int(unsafe.Sizeof(coldBlur{})) +
		len(v.coldFilters)*int(unsafe.Sizeof(coldFilter{})) +
		len(v.coldCustomEffects)*int(unsafe.Sizeof(coldCustomEffect{})) +
		len(v.coldLayers)*int(unsafe.Sizeof(coldLayer{})) +
		len(v.coldLayerLinks)*int(unsafe.Sizeof(coldLayerLinks{})) +
		len(v.coldTransforms3D)*int(unsafe.Sizeof(coldTransform3D{})) +
		len(v.coldTransitions)*int(unsafe.Sizeof(coldTransition{})) +
		len(v.coldTexts)*int(unsafe.Sizeof(coldText{})) +
		len(v.coldTextExtras)*int(unsafe.Sizeof(coldTextExtra{})) +
		len(v.colorBinds)*int(unsafe.Sizeof(colorBindingRes{})) +
		len(v.chunkMemoIdx)*int(unsafe.Sizeof(uint32(0))) +
		len(v.chunkMemos)*int(unsafe.Sizeof(chunkCommitMemo{})) +
		len(v.nodeHooks)*int(unsafe.Sizeof(nodeHook{})) +
		len(v.drawNodes)*int(unsafe.Sizeof(nodeDraw{})) +
		len(v.rtAnchors)*int(unsafe.Sizeof(nodeSurfaceAnchor{})) +
		len(v.interacts)*int(unsafe.Sizeof(nodeInteract{})) +
		len(v.accessNodes)*int(unsafe.Sizeof(nodeAccess{})) +
		len(v.dragSources)*int(unsafe.Sizeof(DragSource{})) +
		len(v.dropTargets)*int(unsafe.Sizeof(DropTarget{})) +
		len(v.portalConfigs)*int(unsafe.Sizeof(PortalOpts{})) +
		len(v.textInputs)*int(unsafe.Sizeof(TextInputOpts{})) +
		len(v.scopes)*int(unsafe.Sizeof(scopeSlot{}))
	tot := hotB + coldB
	per := 0.0
	if v.liveNodes > 0 {
		per = float64(tot) / float64(v.liveNodes)
	}
	return DevArenaStats{
		LiveNodes:     v.liveNodes,
		LiveScopes:    v.liveScopes,
		HotBytes:      hotB,
		ColdBytes:     coldB,
		TotalBytes:    tot,
		BytesPerNode:  per,
		HotNodeSizeOf: int(unsafe.Sizeof(hotNode{})),
	}
}

func almostEqual32(a, b float32) bool { return math.Abs(float64(a-b)) <= 1e-6 }
