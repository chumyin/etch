package ui

import (
	"math"
	"unsafe"
)


func (v *View) markScopeDirtyFlag(scID ScopeID) {
	if int(scID) >= v.scopes.len() || !v.scopes.at(int(scID)).alive {
		return
	}
	ss := v.scopes.at(int(scID))
	if !ss.dirty {
		ss.dirty = true
		v.dirtyScopes = append(v.dirtyScopes, scID)
	}
}


func (v *View) markNodeDirty(id NodeID, bits uint8) {
	if id == 0 || int(id) >= v.nodes.len() || !v.nodes.at(int(id)).isAlive() {
		return
	}
	v.nodes.at(int(id)).dirty |= bits
	}
	stopLayout := v.nodes.at(int(id)).isRelayoutBoundary() && bits&nodeDirtyBuild == 0
	var prop uint8
	if bits&nodeDirtyLayout != 0 {
		if stopLayout {
			if v.nodes.at(int(id)).dirty&nodeDirtyBoundary == 0 {
				v.nodes.at(int(id)).dirty |= nodeDirtyBoundary
				v.dirtyBoundaries = append(v.dirtyBoundaries, id)
			}
		} else {
			prop |= nodeDirtySubtreeLayout
		}
	}
		prop |= nodeDirtySubtreeCommit
	}
	if prop == 0 {
		return
	}
	for p := v.nodes.at(int(id)).parent; p != 0 && int(p) < v.nodes.len(); p = v.nodes.at(int(p)).parent {
		pn := v.nodes.at(int(p))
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
		id = NodeID(v.nodes.len())
		v.nodeGen.push(0)
	}
	for v.nodeGen.len() <= int(id) {
		v.nodeGen.push(0)
	}
	gen := *v.nodeGen.at(int(id)) + 1
	if gen == 0 {
		gen = 1
	}
	*v.nodeGen.at(int(id)) = gen
		key:   key,
		scope: scope,
		kind:  kind,
		flags: nodeFlagAlive,
	}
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
		id = ScopeID(v.scopes.len())
		v.scopes.push(scopeSlot{})
	}
	*v.scopes.at(int(id)) = scopeSlot{alive: true, dirty: true}
	v.liveScopes++
	return id
}


func almostEqual32(a, b float32) bool { return math.Abs(float64(a-b)) <= 1e-6 }
