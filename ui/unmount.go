package ui

func (v *View) freeSubtree(id NodeID) {
	if id == 0 || int(id) >= len(v.headers) || !v.headers[id].isAlive() {
		return
	}
	v.freeSubtreeRec(id)
}

func (v *View) freeSubtreeRec(id NodeID) {
	if id == 0 || int(id) >= len(v.headers) || !v.headers[id].isAlive() {
		return
	}
	h := &v.headers[id]
	if sc := h.OwnedScope; sc != 0 && int(sc) < len(v.scopes) {
		v.scopes[sc].unmounting = true
	}
	for ch := h.FirstChild; ch != 0; {
		nxt := v.headers[ch].NextSibling
		v.freeSubtreeRec(ch)
		ch = nxt
	}

	h = &v.headers[id]
	if v.hasEmittedOnce && h.Flags&nodeFlagEmitted != 0 && v.boxes[id].Rect[2] > 0 && v.boxes[id].Rect[3] > 0 {
		vis := &v.visuals[id]
		if vis.HasBg || vis.HasBorder || vis.HasShadow || vis.HasBrush || h.Kind == nodeText || v.draws[id] != nil || v.images[id] != nil || v.svgs[id] != nil || vis.BlurRadius > 0 || vis.BackdropBlur > 0 {
			v.recordNodeScreenDamage(id, v.boxes[id].Rect[2], v.boxes[id].Rect[3])
		}
	}
	if h.OwnedScope != 0 {
		v.freeScope(h.OwnedScope)
		h.OwnedScope = 0
	}
	if h.ZOrder < 0 && h.Parent != 0 {
		v.adjustNegZParent(h.Parent, false)
	}
	delete(v.negZParents, id)
	v.clearSparseNodeState(id)

	gen := h.Gen + 1
	if gen == 0 {
		gen = 1
	}
	*h = NodeHeader{Gen: gen}
	v.styles[id] = LayoutStyle{}
	v.boxes[id] = LayoutBox{}
	v.visuals[id] = VisualFacet{}
	v.caches[id] = measureCacheSlot{}
	if v.dev != nil {
		v.deleteNodeCallsite(id)
	}
	v.freeNodes = append(v.freeNodes, id)
	v.liveNodes--
	v.hoverChainDirty = true
}

func delSparse[V any](m map[NodeID]V, id NodeID) {
	if len(m) > 0 {
		delete(m, id)
	}
}

func (v *View) clearSparseNodeState(id NodeID) {
	v.freeText(id)
	v.freeInteract(id)
	delSparse(v.borders, id)
	delSparse(v.shadows, id)
	delSparse(v.brushes, id)
	delSparse(v.transforms, id)
	delSparse(v.colorBinds, id)
	delSparse(v.filters, id)
	delSparse(v.grids, id)
	delSparse(v.customs, id)
	delSparse(v.draws, id)
	delSparse(v.images, id)
	delSparse(v.svgs, id)
	delSparse(v.shaders, id)
	delSparse(v.scrolls, id)
	delSparse(v.viewports, id)
	delSparse(v.accesses, id)
	delSparse(v.accessProviders, id)
	delSparse(v.testIDs, id)
	delSparse(v.accessRels, id)
	delSparse(v.portals, id)
	delSparse(v.anchors, id)
	delSparse(v.textInputs, id)
	delSparse(v.dragSources, id)
	delSparse(v.dropTargets, id)
	delSparse(v.onLayouts, id)
}

func (v *View) freeScope(scID ScopeID) {
	if scID == 0 || int(scID) >= len(v.scopes) || !v.scopes[scID].alive {
		return
	}
	ss := &v.scopes[scID]
	if v.hasEmittedOnce && ss.chunk != nil && ss.chunk.HasBounds {
		v.recordEmitDamage(ss.chunk.Bounds)
	}
	ss.chunk = nil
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
	if v.surf != nil {
		for i := range ss.motions {
			if ss.motions[i].ch.Valid() {
				v.surf.ReleaseChannel(ss.motions[i].ch)
			}
		}
	}
	if ss.forBox != nil && ss.parent != 0 && int(ss.parent) < len(v.scopes) {
		parent := &v.scopes[ss.parent]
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
