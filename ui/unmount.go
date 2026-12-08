package ui

import (
	"github.com/ekesti/etch/gfx/scene"
	"github.com/ekesti/etch/rt/binding"
	"github.com/ekesti/etch/rt/motion"
)

func (v *View) freeColdBorder(cp *coldPaint) {
	if cp.borderIdx == 0 {
		return
	}
	idx := cp.borderIdx
	cb := v.coldBorders.at(int(idx))
	v.freeBrushSlot(&cb.brushIdx)
	v.freeColorBind(&cb.colorRes)
	if cb.internedParam != 0 && v.surf != nil && v.surf.Scene() != nil {
		v.surf.Scene().Params().ReleaseColor(cb.internedParam)
	}
	if cb.clipLayer != 0 && v.surf != nil && v.surf.Scene() != nil {
		v.surf.Scene().Layers().Free(cb.clipLayer)
	}
	*cb = coldBorder{}
	v.freeBorders = append(v.freeBorders, idx)
	cp.borderIdx = 0
}

func (v *View) freeColdShadowChain(idx uint32) {
	for idx != 0 {
		cs := v.coldShadows.at(int(idx))
		next := cs.next
		v.freeColorBind(&cs.colorRes)
		if cs.shadowChunk != 0 && v.surf != nil && v.surf.Scene() != nil {
			v.surf.Scene().FreeChunk(cs.shadowChunk)
		}
		if cs.clipLayer != 0 && v.surf != nil && v.surf.Scene() != nil {
			v.surf.Scene().Layers().Free(cs.clipLayer)
		}
		*cs = coldShadow{}
		v.freeShadows = append(v.freeShadows, idx)
		idx = next
	}
}

func (v *View) freeColdShadow(cp *coldPaint) {
	if cp.shadowIdx == 0 {
		return
	}
	v.freeColdShadowChain(cp.shadowIdx)
	cp.shadowIdx = 0
}

func (v *View) freeColdBlur(cp *coldPaint) {
	if cp.blurIdx == 0 {
		return
	}
	idx := cp.blurIdx
	v.coldBlurs[idx] = coldBlur{}
	v.freeBlurs = append(v.freeBlurs, idx)
	cp.blurIdx = 0
}

func (v *View) freeColdFilterChain(idx uint32) {
	for idx != 0 {
		cf := &v.coldFilters[idx]
		next := cf.next
		*cf = coldFilter{}
		v.freeFilters = append(v.freeFilters, idx)
		idx = next
	}
}

func (v *View) freeColdFilters(cp *coldPaint) {
	if cp.backdropFilterParam != 0 {
		if v.surf != nil && v.surf.Scene() != nil {
			v.surf.Scene().Params().Free(cp.backdropFilterParam)
		}
		cp.backdropFilterParam = 0
	}
	if cp.filterIdx == 0 {
		return
	}
	v.freeColdFilterChain(cp.filterIdx)
	cp.filterIdx = 0
}

func (v *View) freeCustomEffectSlot(slot *uint32) {
	if *slot == 0 {
		return
	}
	idx := *slot
	ce := &v.coldCustomEffects[idx]
	if v.surf != nil && v.surf.Scene() != nil {
		sc := v.surf.Scene()
		if ce.paramID != 0 {
			sc.Params().Free(ce.paramID)
		}
		if ce.bindingID != 0 {
			sc.CustomBindings().Free(ce.bindingID)
		}
	}
	*ce = coldCustomEffect{}
	v.freeCustomEffects = append(v.freeCustomEffects, idx)
	*slot = 0
}

func (v *View) freeColdLayoutExtra(cl *coldLayout) {
	if cl.extraIdx == 0 {
		return
	}
	idx := cl.extraIdx
	*v.coldLayoutExtras.at(int(idx)) = coldLayoutExtra{}
	v.freeLayoutExtras = append(v.freeLayoutExtras, idx)
	cl.extraIdx = 0
}

func (v *View) freeColdGrid(cl *coldLayout) {
	if cl.gridIdx == 0 {
		return
	}
	idx := cl.gridIdx
	v.coldGrids[idx] = coldGrid{}
	v.freeGrids = append(v.freeGrids, idx)
	cl.gridIdx = 0
	if v.liveGrids > 0 {
		v.liveGrids--
		if v.liveGrids == 0 {
			v.gridTracks = v.gridTracks[:0]
		}
	}
}

func (v *View) freeColdAnchor(cl *coldLayout) {
	if cl.anchorIdx == 0 {
		return
	}
	idx := cl.anchorIdx
	v.coldAnchors[idx] = coldAnchor{}
	if int(idx) < len(v.coldAnchorRefs) {
		v.coldAnchorRefs[idx] = nil
	}
	v.freeAnchors = append(v.freeAnchors, idx)
	cl.anchorIdx = 0
	if v.liveAnchors > 0 {
		v.liveAnchors--
	}
}

func (v *View) freeNodeHook(cl *coldLayout) {
	if cl.hookIdx == 0 {
		return
	}
	idx := cl.hookIdx
	hk := v.nodeHooks.at(int(idx))
	if hk.onLayout != nil {
		removeNodeIDFromSlice(&v.onLayoutNodes, hk.node)
	}
	if hk.onScrollOffset != nil {
		removeNodeIDFromSlice(&v.scrollOffsetNodes, hk.node)
	}
	if hk.hasHitRegion {
		v.removeNodeHitRegion(hk.node)
	}
	if hk.interactIdx != 0 {
		v.freeNodeInteract(hk)
	}
	if hk.drawIdx != 0 {
		v.freeNodeDraw(hk)
	}
	if hk.rtAnchorIdx != 0 {
		v.freeNodeAnchor(hk)
	}
	*hk = nodeHook{}
	v.freeHooks = append(v.freeHooks, idx)
	cl.hookIdx = 0
}

func (v *View) freeSubtree(id NodeID) {
	if id == 0 || int(id) >= v.nodes.len() || !v.nodes.at(int(id)).isAlive() {
		return
	}
	batch := v.beginUnmountHitBatch()
	if v.surf != nil {
		l1 := v.surf.LockL1()
		v.freeSubtreeRec(id)
		if batch {
			v.flushUnmountHitBatch()
		}
		v.surf.UnlockL1(l1)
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

	if (uint64(n.ownedScope) | uint64(n.chunk) | uint64(n.coldText) | uint64(n.coldPaint) | uint64(n.coldLayer) | uint64(n.coldLayout) | uint64(n.layer)) != 0 {
		if n.ownedScope != 0 {
			v.freeScope(n.ownedScope)
			n.ownedScope = 0
		}
		if n.chunk != 0 && v.surf != nil && v.surf.Scene() != nil {
			v.surf.Scene().FreeChunk(n.chunk)
			n.chunk = 0
		}
		if n.coldText != 0 {
			v.freeColdText(n)
		}
		if n.coldPaint != 0 {
			v.freeColdPaint(id, n)
		}
		if n.coldLayer != 0 {
			v.clearEffectWatch(id, true)
			v.freeColdLayer(n)
		}
		if n.coldLayout != 0 {
			if len(v.deferredSubtrees) > 0 {
				v.removeDeferredSubtree(id)
			}
			cl := v.coldLayouts.at(int(n.coldLayout))
			if cl.transIdx|cl.measIdx|cl.extraIdx|cl.gridIdx|cl.anchorIdx|cl.scrollIdx|cl.stickyIdx|cl.hookIdx|cl.flowIdx != 0 {
				if cl.scrollIdx != 0 && v.coldScrolls[cl.scrollIdx].hitSynced {
					v.removeNodeHitRegion(id)
					v.coldScrolls[cl.scrollIdx].hitSynced = false
				}
				v.freeColdTransition(id, cl)
				v.freeColdMeasureCache(cl)
				v.freeColdLayoutExtra(cl)
				v.freeColdGrid(cl)
				v.freeColdAnchor(cl)
				v.freeColdScroll(cl)
				v.freeColdSticky(cl)
				v.freeNodeHook(cl)
				v.freeFlowIndex(id, cl)
			}
			*cl = coldLayout{}
			v.freeLayouts = append(v.freeLayouts, n.coldLayout)
			n.coldLayout = 0
		}
		if n.layer != 0 && v.surf != nil && v.surf.Scene() != nil {
			v.surf.Scene().Layers().Free(n.layer)
			n.layer = 0
		}
	}
	v.delChunkMemo(id)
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
	*n = hotNode{}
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
	if ss.exitingPresence && v.exitingPresenceCount > 0 {
		v.exitingPresenceCount--
	}
	if v.surf != nil && v.surf.Motion() != nil {
		mot := v.surf.Motion()
		for i := range ss.motions {
			if ss.motions[i].track.IsValid() {
				mot.Release(ss.motions[i].track)
			}
		}
		for i := range ss.presences {
			if ss.presences[i].track.IsValid() {
				mot.Release(ss.presences[i].track)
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

func (v *View) freeColorBind(slot *uint32) {
	if *slot == 0 {
		return
	}
	idx := *slot
	res := &v.colorBinds[idx]
	v.freeColorRes(res)
	v.freeColorBinds = append(v.freeColorBinds, idx)
	*slot = 0
}

func (v *View) freeColorRes(res *colorBindingRes) {
	if v.surf == nil {
		*res = colorBindingRes{}
		return
	}
	sc := v.surf.Scene()
	tbl := v.surf.Bindings()
	if tbl != nil && res.link != 0 {
		tbl.FreeLink(res.link)
	}
	if tbl != nil && res.bind != 0 {
		tbl.FreeColorBinding(res.bind)
	}
	if tbl != nil {
		for i := int(res.exprCount) - 1; i >= 0; i-- {
			if res.exprs[i] != 0 {
				tbl.RemoveExpr(res.exprs[i])
			}
		}
	}
	for i := 0; i < int(res.extraScalarCount); i++ {
		if res.extraScalarSlots[i] != 0 {
			v.releaseStateScalarSlot(res.extraScalarSlots[i])
		}
	}
	if tbl != nil && res.ownTok != 0 {
		tbl.FreeToken(res.ownTok)
	}
	if tbl != nil && res.mixTok != 0 {
		tbl.FreeToken(res.mixTok)
	}
	if res.baseTokSlot != 0 {
		v.releaseStateColorSlot(res.baseTokSlot)
	}
	if res.mixTokSlot != 0 {
		v.releaseStateColorSlot(res.mixTokSlot)
	}
	if res.scSlot != 0 {
		v.releaseStateScalarSlot(res.scSlot)
	} else if tbl != nil && res.scalar != 0 {
		tbl.FreeScalar(nil, res.scalar)
	}
	if res.opSlot != 0 {
		v.releaseStateScalarSlot(res.opSlot)
	} else if tbl != nil && res.opSc != 0 {
		tbl.FreeScalar(nil, res.opSc)
	}
	if sc != nil && res.param != 0 && !res.isSharedParam {
		if res.isInterned {
			sc.Params().ReleaseColor(res.param)
		} else {
			sc.Params().Free(res.param)
		}
	}
	*res = colorBindingRes{}
}

func (v *View) freeColdStateLookBindings(cse *coldStateExtra) {
	if cse == nil {
		return
	}
	if v.surf != nil {
		tbl := v.surf.Bindings()
		sc := v.surf.Scene()
		var mot *motion.Manager
		mot = v.surf.Motion()
		if tbl != nil {
			if cse.bgBind != 0 {
				tbl.FreeColorBinding(cse.bgBind)
			}
			if cse.borderBind != 0 {
				tbl.FreeColorBinding(cse.borderBind)
			}
			if cse.fgBind != 0 {
				tbl.FreeColorBinding(cse.fgBind)
			}
			if cse.look != 0 {
				tbl.FreeLook(mot, cse.look)
			}
		}
		if sc != nil {
			if cse.bgParam != 0 {
				sc.Params().Free(cse.bgParam)
			}
			if cse.borderParam != 0 {
				sc.Params().Free(cse.borderParam)
			}
			if cse.fgParam != 0 {
				sc.Params().Free(cse.fgParam)
			}
		}
	}
	cse.bgBind = 0
	cse.borderBind = 0
	cse.fgBind = 0
	cse.bgParam = 0
	cse.borderParam = 0
	cse.fgParam = 0
	cse.look = 0
}

func (v *View) releaseInstantStateBorderParam(cse *coldStateExtra) {
	if cse == nil || cse.stateBorderParam == 0 {
		return
	}
	if v.surf != nil && v.surf.Scene() != nil {
		v.surf.Scene().Params().ReleaseColor(cse.stateBorderParam)
	}
	cse.stateBorderParam = 0
	cse.stateBorderRGBA = 0
}

func (v *View) freeColdStatePaint(id NodeID, cp *coldPaint) {
	if cp.stateIdx == 0 {
		return
	}
	idx := cp.stateIdx
	csp := v.coldStatePaints.at(int(idx))
	if csp.extraIdx != 0 {
		eIdx := csp.extraIdx
		cse := &v.coldStateExtras[eIdx]
		if cse.inActiveList {
			removeNodeIDFromSlice(&v.activeStateLookNodes, id)
			cse.inActiveList = false
		}
		v.freeColdStateLookBindings(cse)
		v.releaseInstantStateBorderParam(cse)
		*cse = coldStateExtra{}
		v.freeStateExtras = append(v.freeStateExtras, eIdx)
		csp.extraIdx = 0
	}
	*csp = coldStatePaint{}
	v.freeStatePaints = append(v.freeStatePaints, idx)
	cp.stateIdx = 0
}

func (v *View) freeColdPaint(id NodeID, n *hotNode) {
	idx := n.coldPaint
	cp := v.coldPaints.at(int(idx))
	v.freeBrushSlot(&cp.brushIdx)
	v.freeColorBind(&cp.bgRes)
	v.freeColdBorder(cp)
	v.freeColdShadow(cp)
	v.freeColdBlur(cp)
	v.freeColdFilters(cp)
	v.freeCustomEffectSlot(&cp.backdropEffectIdx)
	v.clearEffectWatch(id, false)
	v.freeColdStatePaint(id, cp)
	if v.surf != nil && v.surf.Scene() != nil {
		sc := v.surf.Scene()
		if cp.backdropChunk != 0 {
			sc.FreeChunk(cp.backdropChunk)
		}
		if cp.isolateLayer != 0 {
			sc.Layers().Free(cp.isolateLayer)
		}
	}
	*cp = coldPaint{}
	v.freePaints = append(v.freePaints, idx)
	n.coldPaint = 0
}

func (v *View) freeColdLayer(n *hotNode) {
	idx := n.coldLayer
	cl := v.coldLayers.at(int(idx))
	v.freeColdLayerBindingsOnly(cl)
	if cl.effectIdx != 0 {
		v.freeCustomEffectSlot(&cl.effectIdx)
	}
	if cl.tr3dIdx != 0 {
		v.coldTransforms3D[cl.tr3dIdx] = coldTransform3D{}
		v.freeTransforms3D = append(v.freeTransforms3D, cl.tr3dIdx)
		cl.tr3dIdx = 0
	}
	if v.surf != nil && cl.blurParam != 0 {
		if sc := v.surf.Scene(); sc != nil {
			sc.Params().Free(cl.blurParam)
		}
	}
	*cl = coldLayer{}
	v.freeLayers = append(v.freeLayers, idx)
	n.coldLayer = 0
}

func (v *View) freeColdText(n *hotNode) {
	idx := n.coldText
	ct := v.coldTexts.at(int(idx))
	if ex := v.coldTextExtraOf(ct); ex != nil {
		if ex.inWindowList {
			v.removeWindowedText(idx)
		}
		if ex.deferredIdx != 0 {
			v.removeDeferredText(idx)
		}
		if ex.st != nil {
			ex.st.detachLeaf(v, packSlotGen(idx, ct.gen))
		}
		if ex.selParam != 0 && v.surf != nil && v.surf.Scene() != nil {
			v.surf.Scene().Params().ReleaseColor(ex.selParam)
			ex.selParam = 0
		}
		v.freeColdTextExtra(ct)
	}
	if ct.block != nil {
		if len(v.textBlockPool) < maxTextBlockPool {
			ct.block.Recycle()
			v.textBlockPool = append(v.textBlockPool, ct.block)
		} else {
			ct.block.Free()
		}
	}
	v.freeColorBind(&ct.colorRes)
	gen := ct.gen
	*ct = coldText{gen: gen}
	v.freeTexts = append(v.freeTexts, idx)
	n.coldText = 0
	if v.liveTexts > 0 {
		v.liveTexts--
	}
}

func (v *View) resetNodePaintOnReuse(id NodeID) {
	n := v.nodes.at(int(id))
	n.bgRGBA = 0
	n.radius = 0
	n.flags &^= nodeFlagHasBg | nodeFlagExplicitPos | nodeFlagHidden | nodeFlagCollapsed | nodeFlagFloat | nodeFlagRelayoutBound
	n.sizeKinds = 0
	n.sizeVal = [2]float32{}
	n.align = 0
	n.layoutFlags = 0
	v.setNodeZOrder(id, 0)
	if n.coldPaint != 0 {
		cp := v.coldPaints.at(int(n.coldPaint))
		cp.bgHandle = 0
		if cp.brushIdx != 0 {
			v.brushSlots[cp.brushIdx].active = false
		}
		cp.radii = [4]float32{}
		cp.flags = 0
		if cp.borderIdx != 0 {
			cb := v.coldBorders.at(int(cp.borderIdx))
			cb.border = borderSpec{}
			if cb.brushIdx != 0 {
				v.brushSlots[cb.brushIdx].active = false
			}
		}
		if cp.shadowIdx != 0 {
			for sIdx := cp.shadowIdx; sIdx != 0; {
				cs := v.coldShadows.at(int(sIdx))
				cs.shadow = Shadow{}
				sIdx = cs.next
			}
		}
		if cp.blurIdx != 0 {
			v.coldBlurs[cp.blurIdx] = coldBlur{}
		}
		for fIdx := cp.filterIdx; fIdx != 0; {
			cf := &v.coldFilters[fIdx]
			cf.filter = Filter{}
			fIdx = cf.next
		}
		if cp.backdropEffectIdx != 0 {
			ce := &v.coldCustomEffects[cp.backdropEffectIdx]
			ce.matID = 0
			ce.matGen = 0
		}
		v.clearEffectWatch(id, false)
		if cp.stateIdx != 0 {
			csp := v.coldStatePaints.at(int(cp.stateIdx))
			csp.bgRGBA = [4]uint32{}
			csp.fgRGBA = [4]uint32{}
			csp.opacity = [4]float32{}
			csp.masks = [4]uint8{}
			csp.hasTrans = false
			csp.activeFlags &^= binding.LookDisabled
			if csp.extraIdx != 0 {
				cse := &v.coldStateExtras[csp.extraIdx]
				cse.borders = [4]borderSpec{}
				cse.spec = binding.LookSpec{}
			}
		}
	}
	if n.coldLayer != 0 {
		v.clearEffectWatch(id, true)
		cl := v.coldLayers.at(int(n.coldLayer))
		cl.clip = ClipNone
		cl.blend = scene.BlendNormal
		cl.exportID = 0
		cl.exportOnly = false
		cl.isolate = false
		cl.opacity = 1
		cl.tx, cl.ty = Float{}, Float{}
		cl.sx, cl.sy = Float{val: 1}, Float{val: 1}
		cl.rot = Float{}
		cl.op = Float{val: 1}
		cl.originX = 0
		cl.originY = 0
		cl.has3D = false
		if cl.effectIdx != 0 {
			ce := &v.coldCustomEffects[cl.effectIdx]
			ce.matID = 0
			ce.matGen = 0
		}
		if cl.tr3dIdx != 0 {
			v.coldTransforms3D[cl.tr3dIdx] = coldTransform3D{}
		}
	}
	if n.coldLayout != 0 {
		v.removeDeferredSubtree(id)
		cl := v.coldLayouts.at(int(n.coldLayout))
		cl.pad = Edge{}
		cl.gap = [2]float32{}
		cl.posX = 0
		cl.posY = 0
		cl.baseline = 0
		cl.cacheGen = 0
		if cl.measIdx != 0 {
			mc := v.coldMeasureCaches.at(int(cl.measIdx))
			mc.intrGen = 0
			mc.cacheLen = 0
			mc.cacheNext = 0
		}
		if cl.extraIdx != 0 {
			*v.coldLayoutExtras.at(int(cl.extraIdx)) = coldLayoutExtra{}
		}
		if cl.gridIdx != 0 {
			g := &v.coldGrids[cl.gridIdx]
			g.colLen = 0
			g.rowLen = 0
			g.autoRow = Track{}
			g.autoCol = Track{}
			g.flow = 0
			g.flags = 0
		}
		if cl.anchorIdx != 0 {
			v.freeColdAnchor(cl)
		}
		if cl.stickyIdx != 0 {
			v.coldStickies[cl.stickyIdx].flags &^= stickyActive
		}
		if cl.transIdx != 0 {
			v.resetColdTransitionOnReuse(cl.transIdx)
		}
		if cl.hookIdx != 0 {
			hk := v.nodeHooks.at(int(cl.hookIdx))
			hk.custom = nil
			if hk.onLayout != nil {
				hk.onLayout = nil
				removeNodeIDFromSlice(&v.onLayoutNodes, hk.node)
			}
			if hk.onScrollOffset != nil {
				hk.onScrollOffset = nil
				hk.scrollOffsetInit = false
				removeNodeIDFromSlice(&v.scrollOffsetNodes, hk.node)
			}
			if hk.interactIdx != 0 {
				v.resetNodeInteractOnReuse(hk)
			}
			if hk.drawIdx != 0 {
				nd := &v.drawNodes[hk.drawIdx]
				nd.drawFn = nil
				nd.overFn = nil
				nd.dirty = true
			}
			if hk.rtAnchorIdx != 0 {
				sa := &v.rtAnchors[hk.rtAnchorIdx]
				sa.fn = nil
				sa.dirty = true
			}
		}
	}
	if n.coldText != 0 {
		ct := v.coldTexts.at(int(n.coldText))
		changedOpts := v.setColdTextOpts(n, ct, TextOpts{})
		if ct.color != (Color{}) || changedOpts {
			ct.color = Color{}
			ct.invalidate()
			n.dirty |= nodeDirtyLayout | nodeDirtyCommit
		}
	}
}
