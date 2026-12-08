package ui

import (
	"github.com/ekesti/etch/rt/motion"
)

func (v *View) freeSubtree(id NodeID) {
	if id == 0 || int(id) >= v.nodes.len() || !v.nodes.at(int(id)).isAlive() {
		return
	}
	batch := v.beginUnmountHitBatch()
	if v.surf != nil {
		v.freeSubtreeRec(id)
		if batch {
			v.flushUnmountHitBatch()
		}
		return
	}
	v.freeSubtreeRec(id)
	if batch {
		v.flushUnmountHitBatch()
	}
}

func (v *View) freeSubtreeRec(id NodeID) {
	if id == 0 || int(id) >= v.nodes.len() || !v.nodes.at(int(id)).isAlive() {
		return
	}
	if sc := v.nodes.at(int(id)).ownedScope; sc != 0 && int(sc) < v.scopes.len() {
		v.scopes.at(int(sc)).unmounting = true
	}
	for ch := v.nodes.at(int(id)).firstChild; ch != 0; {
		nxt := v.nodes.at(int(ch)).nextSibling
		v.freeSubtreeRec(ch)
		ch = nxt
	}
	n := v.nodes.at(int(id))

		if n.ownedScope != 0 {
			v.freeScope(n.ownedScope)
			n.ownedScope = 0
		}
			n.chunk = 0
		}
			v.clearEffectWatch(id, true)
				v.removeDeferredSubtree(id)
			}
			if cl.transIdx|cl.measIdx|cl.extraIdx|cl.gridIdx|cl.anchorIdx|cl.scrollIdx|cl.stickyIdx|cl.hookIdx|cl.flowIdx != 0 {
					v.removeNodeHitRegion(id)
				v.freeFlowIndex(id, cl)
			}
	if int(id) < v.nodeGen.len() {
		gen := *v.nodeGen.at(int(id)) + 1
		if gen == 0 {
			gen = 1
		}
		*v.nodeGen.at(int(id)) = gen
	}

	if n.zOrder < 0 && n.parent != 0 {
		v.adjustNegZParent(n.parent, false)
	}
	if len(v.negZParents) > 0 {
		delete(v.negZParents, id)
	}
	if v.dev != nil {
		v.deleteNodeCallsite(id)
	}
	v.clearHitSubtreeBit(id)
	v.clearDeferBlockerBit(id)
	v.freeNodes = append(v.freeNodes, id)
	v.liveNodes--
	v.hoverChainDirty = true
}

func (v *View) freeScope(scID ScopeID) {
	if scID == 0 || int(scID) >= v.scopes.len() || !v.scopes.at(int(scID)).alive {
		return
	}
	ss := v.scopes.at(int(scID))
	for _, sub := range ss.unsubs {
		if sub.unsub != nil {
			sub.unsub(v, scID)
		}
	}
	for i := len(ss.uses) - 1; i >= 0; i-- {
		if ss.uses[i].dispose != nil {
			ss.uses[i].dispose()
		}
	}
		for i := range ss.motions {
			if ss.motions[i].track.IsValid() {
				mot.Release(ss.motions[i].track)
			}
		}
			}
		}
	}
	if ss.forBox != nil && ss.parent != 0 && int(ss.parent) < v.scopes.len() {
		parent := v.scopes.at(int(ss.parent))
		if parent.alive && !parent.unmounting && len(parent.forBoxFree) < 4096 {
			if cb, ok := ss.forBox.(forBoxClearer); ok {
				cb.clearItem()
			}
			parent.forBoxFree = append(parent.forBoxFree, ss.forBox)
		}
	}
	if len(ss.forBoxFree) > 0 {
		clear(ss.forBoxFree)
	}
	*ss = scopeSlot{}
	if scID != 1 {
		v.freeScopes = append(v.freeScopes, scID)
	}
	v.liveScopes--
}

