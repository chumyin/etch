package ui

import (
	"math"
	"unsafe"
)

func (v *View) nodeAlive(id NodeID) bool {
	return v != nil && id != 0 && int(id) < len(v.headers) && v.headers[id].isAlive()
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

func (v *View) markNodeDirty(id NodeID, bits uint8) {
	if id == 0 || int(id) >= len(v.headers) || !v.headers[id].isAlive() {
		return
	}
	v.headers[id].Dirty |= bits
	if bits&(nodeDirtyBuild|nodeDirtyLayout|nodeDirtySubtreeEmit) != 0 {
		v.headers[id].Dirty |= nodeDirtyEmitSelf
	}
	var prop uint8
	if bits&nodeDirtyLayout != 0 {
		if v.headers[id].isRelayoutBoundary() && bits&nodeDirtyBuild == 0 {
			if v.headers[id].Dirty&nodeDirtyBoundary == 0 {
				v.headers[id].Dirty |= nodeDirtyBoundary
				v.dirtyBoundaries = append(v.dirtyBoundaries, id)
			}
		} else {
			prop |= nodeDirtySubtreeLayout
		}
	}
	if bits&(nodeDirtyBuild|nodeDirtyLayout|nodeDirtySubtreeEmit|nodeDirtyEmitSelf) != 0 {
		prop |= nodeDirtySubtreeEmit
	}
	if prop == 0 {
		return
	}
	for p := v.headers[id].Parent; p != 0 && int(p) < len(v.headers); p = v.headers[p].Parent {
		pn := &v.headers[p]
		if !pn.isAlive() || pn.Dirty&prop == prop {
			break
		}
		pn.Dirty |= prop
		if prop&nodeDirtySubtreeLayout != 0 && pn.isRelayoutBoundary() {
			if pn.Dirty&nodeDirtyBoundary == 0 {
				pn.Dirty |= nodeDirtyBoundary
				v.dirtyBoundaries = append(v.dirtyBoundaries, p)
			}
			prop &^= nodeDirtySubtreeLayout
			if prop == 0 {
				break
			}
		}
	}
	if !v.inScopeBuild && bits&nodeDirtyLayout != 0 && !v.headers[id].isRelayoutBoundary() && (id == v.rootNode || prop&nodeDirtySubtreeLayout != 0) {
		v.nonScopeLayoutDirty = true
	}
}

func (v *View) allocNode(scope ScopeID, key NodeKey, kind nodeKind) NodeID {
	var id NodeID
	if n := len(v.freeNodes); n > 0 {
		id = v.freeNodes[n-1]
		v.freeNodes = v.freeNodes[:n-1]
	} else {
		id = NodeID(len(v.headers))
		v.headers = append(v.headers, NodeHeader{})
		v.styles = append(v.styles, LayoutStyle{})
		v.boxes = append(v.boxes, LayoutBox{})
		v.visuals = append(v.visuals, VisualFacet{})
		v.caches = append(v.caches, measureCacheSlot{})
	}
	gen := v.headers[id].Gen + 1
	if gen == 0 {
		gen = 1
	}
	var dirtyInit uint8
	if v.hasEmittedOnce {
		dirtyInit = nodeDirtyEmitSelf
	}
	v.headers[id] = NodeHeader{
		Key:   key,
		Scope: scope,
		Gen:   gen,
		Kind:  kind,
		Dirty: dirtyInit,
		Flags: nodeFlagAlive,
	}
	v.styles[id] = LayoutStyle{}
	v.boxes[id] = LayoutBox{}
	v.visuals[id] = VisualFacet{Opacity: 1}
	v.caches[id] = measureCacheSlot{}
	v.liveNodes++
	if v.dev != nil && v.dev.callsitesEnabled.Load() {
		v.captureNodeCallsite(id)
	}
	return id
}

func (v *View) allocScope() ScopeID {
	var id ScopeID
	if n := len(v.freeScopes); n > 0 {
		id = v.freeScopes[n-1]
		v.freeScopes = v.freeScopes[:n-1]
	} else {
		id = ScopeID(len(v.scopes))
		v.scopes = append(v.scopes, scopeSlot{})
	}
	v.scopes[id] = scopeSlot{alive: true, dirty: true}
	v.liveScopes++
	return id
}

// DevArenaStats computes live memory footprint across the 5 core Lavender tables.
func (dv DevView) ArenaStats() DevArenaStats {
	v := dv.v
	if v == nil {
		return DevArenaStats{}
	}
	hotPer := int(unsafe.Sizeof(NodeHeader{}) + unsafe.Sizeof(LayoutStyle{}) + unsafe.Sizeof(LayoutBox{}) + unsafe.Sizeof(VisualFacet{}) + unsafe.Sizeof(measureCacheSlot{}))
	hot := len(v.headers) * hotPer
	liveText := max(len(v.textPool)-1-len(v.textFree), 0)
	liveInteract := max(len(v.interactPool)-1-len(v.interactFree), 0)
	cold := len(v.scopes)*int(unsafe.Sizeof(scopeSlot{})) +
		liveText*int(unsafe.Sizeof(textNodeState{})) +
		liveInteract*int(unsafe.Sizeof(interactNodeState{})) +
		len(v.borders)*int(unsafe.Sizeof(Border{})) +
		len(v.transforms)*int(unsafe.Sizeof(transformNodeState{}))
	var bpn float64
	if v.liveNodes > 0 {
		bpn = float64(hot+cold) / float64(v.liveNodes)
	}
	return DevArenaStats{
		LiveNodes:     v.liveNodes,
		LiveScopes:    v.liveScopes,
		HotBytes:      hot,
		ColdBytes:     cold,
		TotalBytes:    hot + cold,
		BytesPerNode:  bpn,
		HotNodeSizeOf: int(unsafe.Sizeof(NodeHeader{})),
	}
}

func almostEqual32(a, b float32) bool { return math.Abs(float64(a-b)) <= 1e-6 }

func (v *View) nodeText(id NodeID) *textNodeState {
	if v == nil || id == 0 || int(id) >= len(v.headers) {
		return nil
	}
	idx := v.headers[id].TextIdx
	if idx == 0 || int(idx) >= len(v.textPool) {
		return nil
	}
	return &v.textPool[idx]
}

func allocPooled[T any](pool *[]T, free *[]uint32, slotIdx *uint32) *T {
	if *slotIdx != 0 {
		return &(*pool)[*slotIdx]
	}
	if len(*pool) == 0 {
		*pool = append(*pool, *new(T))
	}
	var idx uint32
	if n := len(*free); n > 0 {
		idx, *free = (*free)[n-1], (*free)[:n-1]
	} else {
		idx = uint32(len(*pool))
		*pool = append(*pool, *new(T))
	}
	*slotIdx = idx
	return &(*pool)[idx]
}

func setSparse[V any](m *map[NodeID]V, id NodeID, val V) {
	if *m == nil {
		*m = make(map[NodeID]V, 8)
	}
	(*m)[id] = val
}

func ensureSparsePtr[V any](m *map[NodeID]*V, id NodeID) *V {
	if *m == nil {
		*m = make(map[NodeID]*V, 8)
	}
	p := (*m)[id]
	if p == nil {
		p = new(V)
		(*m)[id] = p
	}
	return p
}

func (v *View) ensureText(id NodeID) *textNodeState {
	return allocPooled(&v.textPool, &v.textFree, &v.headers[id].TextIdx)
}

func (v *View) freeText(id NodeID) {
	idx := v.headers[id].TextIdx
	if idx == 0 || int(idx) >= len(v.textPool) {
		return
	}
	v.headers[id].TextIdx = 0
	v.textPool[idx] = textNodeState{}
	v.textFree = append(v.textFree, idx)
}

func (v *View) freeInteract(id NodeID) {
	idx := v.headers[id].InteractIdx
	if idx == 0 || int(idx) >= len(v.interactPool) {
		return
	}
	v.headers[id].InteractIdx = 0
	slot := &v.interactPool[idx]
	if slot.captureShortcuts || (slot.hasFocusNode && slot.focusNode.CaptureShortcuts) {
		v.shortcutCapCount = max(v.shortcutCapCount-1, 0)
	}
	if slot.hasInput && slot.input.OnLayoutHover != nil {
		v.layoutHoverCount = max(v.layoutHoverCount-1, 0)
	}
	*slot = interactNodeState{}
	v.interactFree = append(v.interactFree, idx)
}
