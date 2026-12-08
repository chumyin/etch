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
	if bits&(nodeDirtyBuild|nodeDirtySubtreeEmit) != 0 {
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
	v.headers[id] = NodeHeader{
		Key:   key,
		Scope: scope,
		Gen:   gen,
		Kind:  kind,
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
	cold := len(v.scopes)*int(unsafe.Sizeof(scopeSlot{})) +
		len(v.texts)*int(unsafe.Sizeof(textNodeState{})) +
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
