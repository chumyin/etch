package ui

func (v *View) freeSubtree(id NodeID) {
	if id == 0 || int(id) >= v.nodeLen() || !v.hdr(id).isAlive() {
		return
	}
	v.freeSubtreeRec(id)
}

func (v *View) freeSubtreeRec(id NodeID) {
	if id == 0 || int(id) >= v.nodeLen() || !v.hdr(id).isAlive() {
		return
	}
	h := v.hdr(id)
	if sc := h.OwnedScope; sc != 0 && int(sc) < len(v.scopes) {
		v.scopes[sc].unmounting = true
	}
	for ch := h.FirstChild; ch != 0; {
		nxt := v.hdr(ch).NextSibling
		v.freeSubtreeRec(ch)
		ch = nxt
	}

	h = v.hdr(id)
	mask := h.SparseMask
	if v.hasEmittedOnce && h.Flags&nodeFlagEmitted != 0 && v.box(id).Rect[2] > 0 && v.box(id).Rect[3] > 0 {
		vis := v.vis(id)
		if vis.HasBg || vis.HasBorder || vis.HasShadow || vis.HasBrush || h.Kind == nodeText || mask&sparsePaintMask != 0 || vis.BlurRadius > 0 || vis.BackdropBlur > 0 {
			v.recordNodeScreenDamage(id, v.box(id).Rect[2], v.box(id).Rect[3])
		}
	}
	if h.OwnedScope != 0 {
		v.freeScope(h.OwnedScope)
		h.OwnedScope = 0
	}
	if h.ZOrder < 0 && h.Parent != 0 {
		v.adjustNegZParent(h.Parent, false)
	}
	if mask&sparseNegZParent != 0 {
		delete(v.negZParents, id)
	}
	if h.TextIdx != 0 || h.InteractIdx != 0 || mask != 0 {
		v.clearSparseNodeState(id, mask)
	}

	gen := h.Gen + 1
	if gen == 0 {
		gen = 1
	}
	*h = NodeHeader{Gen: gen}
	*v.sty(id) = LayoutStyle{}
	*v.box(id) = LayoutBox{}
	*v.vis(id) = VisualFacet{}
	*v.cache(id) = measureCacheSlot{}
	if v.dev != nil {
		v.deleteNodeCallsite(id)
		v.deleteNodeWorldBounds(id)
	}
	v.freeNodes = append(v.freeNodes, id)
	v.liveNodes--
	v.hoverChainDirty = true
	v.focusOrderDirty = true
}

func delSparse[V any](m map[NodeID]V, id NodeID) {
	if len(m) > 0 {
		delete(m, id)
	}
}

func (v *View) clearSparseNodeState(id NodeID, mask uint32) {
	if v.hdr(id).TextIdx != 0 {
		v.freeText(id)
	}
	if v.hdr(id).InteractIdx != 0 {
		v.freeInteract(id)
	}
	if mask == 0 {
		return
	}
	if mask&sparseBorder != 0 {
		delSparse(v.borders, id)
	}
	if mask&sparseShadow != 0 {
		if s := v.shadows[id]; s != nil {
			if cap(s) <= 8 && len(v.freeShadowSlices) < 4096 {
				v.freeShadowSlices = append(v.freeShadowSlices, s[:0])
			}
			delete(v.shadows, id)
		}
	}
	if mask&sparseBrush != 0 {
		delSparse(v.brushes, id)
	}
	if mask&sparseTransform != 0 {
		delSparse(v.transforms, id)
	}
	if mask&sparseColorBind != 0 {
		delSparse(v.colorBinds, id)
	}
	if mask&sparseFilter != 0 {
		delSparse(v.filters, id)
	}
	if mask&sparseGrid != 0 {
		delSparse(v.grids, id)
	}
	if mask&sparseCustom != 0 {
		delSparse(v.customs, id)
	}
	if mask&sparseDraw != 0 {
		if ds := v.draws[id]; ds != nil && ds.segID != 0 && v.hasEmittedOnce {
			v.deletedSegIDs = append(v.deletedSegIDs, ds.segID)
		}
		delSparse(v.draws, id)
	}
	if mask&sparseImage != 0 {
		delSparse(v.images, id)
	}
	if mask&sparseSVG != 0 {
		delSparse(v.svgs, id)
	}
	if mask&sparseScroll != 0 {
		delSparse(v.scrolls, id)
	}
	if mask&sparseViewport != 0 {
		delSparse(v.viewports, id)
	}
	if mask&sparseAccess != 0 {
		delSparse(v.accesses, id)
	}
	if mask&sparseAccessProvider != 0 {
		delSparse(v.accessProviders, id)
	}
	if mask&sparseTestID != 0 {
		delSparse(v.testIDs, id)
	}
	if mask&sparseAccessRel != 0 {
		delSparse(v.accessRels, id)
	}
	if mask&sparsePortal != 0 {
		delSparse(v.portals, id)
	}
	if mask&sparseAnchor != 0 {
		delSparse(v.anchors, id)
	}
	if mask&sparseTextInput != 0 {
		delSparse(v.textInputs, id)
	}
	if mask&sparseDragSource != 0 {
		delSparse(v.dragSources, id)
	}
	if mask&sparseDropTarget != 0 {
		delSparse(v.dropTargets, id)
		v.hasDropTargets.Store(len(v.dropTargets) > 0)
	}
	if mask&sparseOnLayout != 0 {
		delSparse(v.onLayouts, id)
	}
	if mask&sparseHoverChannel != 0 {
		delSparse(v.hoverChannels, id)
	}
	if mask&sparseFLIPSpec != 0 {
		delSparse(v.flipSpecs, id)
	}
}

func (v *View) freeScope(scID ScopeID) {
	if scID == 0 || int(scID) >= len(v.scopes) || !v.scopes[scID].alive {
		return
	}
	ss := &v.scopes[scID]
	if v.hasEmittedOnce && ss.segHasBounds {
		v.recordEmitDamage(ss.segBounds)
	}
	if ss.segID != 0 {
		v.deletedSegIDs = append(v.deletedSegIDs, ss.segID)
		v.orderEmitDirty = true
	}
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
			if ch := ss.motions[i].ch; ch.Valid() {
				if v.settleScopes != nil {
					if e, ok := v.settleScopes[ch]; ok && e.scope == scID {
						delete(v.settleScopes, ch)
					}
				}
				v.surf.ReleaseChannel(ch)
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
