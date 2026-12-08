package ui

import (
	"math"

	"github.com/ekesti/etch/gfx/geom"
	"github.com/ekesti/etch/gfx/scene"
	"github.com/ekesti/etch/rt/binding"
	"github.com/ekesti/etch/rt/canvas"
	"github.com/ekesti/etch/rt/hit"
	"github.com/ekesti/etch/rt/motion"
)

const hiddenMemoZ = int32(-1 << 30)

func (n *hotNode) isVisible() bool {
	return !n.isHidden() && !n.isCollapsed()
}

func (v *View) cleanupLayerSidecars(n *hotNode) {
	if n.coldLayer != 0 {
		v.freeColdLayerBindingsOnly(v.coldLayers.at(int(n.coldLayer)))
	}
	if n.coldPaint != 0 {
		cp := v.coldPaints.at(int(n.coldPaint))
		if cp.shadowIdx != 0 {
			cs := v.coldShadows.at(int(cp.shadowIdx))
			if cs.shadowChunk != 0 {
				v.surf.Scene().FreeChunk(cs.shadowChunk)
				cs.shadowChunk = 0
			}
			if cs.clipLayer != 0 {
				v.surf.Scene().Layers().Free(cs.clipLayer)
				cs.clipLayer = 0
			}
		}
		if cp.borderIdx != 0 {
			cb := v.coldBorders.at(int(cp.borderIdx))
			if cb.clipLayer != 0 {
				v.surf.Scene().Layers().Free(cb.clipLayer)
				cb.clipLayer = 0
			}
		}
		if cp.backdropChunk != 0 {
			v.surf.Scene().FreeChunk(cp.backdropChunk)
			cp.backdropChunk = 0
		}
		if cp.isolateLayer != 0 {
			v.surf.Scene().Layers().Free(cp.isolateLayer)
			cp.isolateLayer = 0
		}
	}
}

func (v *View) cleanupUnlayered(id NodeID) {
	n := v.nodes.at(int(id))
	if n.layer != 0 {
		v.surf.Scene().Layers().Free(n.layer)
		n.layer = 0
	}
	if n.coldLayer != 0 {
		cl := v.coldLayers.at(int(n.coldLayer))
		if cl.effectIdx != 0 && v.coldCustomEffects[cl.effectIdx].matID == 0 {
			v.freeCustomEffectSlot(&cl.effectIdx)
		}
	}
	if n.coldPaint != 0 {
		cp := v.coldPaints.at(int(n.coldPaint))
		if cp.backdropEffectIdx != 0 && v.coldCustomEffects[cp.backdropEffectIdx].matID == 0 {
			v.freeCustomEffectSlot(&cp.backdropEffectIdx)
		}
	}
	v.cleanupLayerSidecars(n)
}

func (v *View) hideLayerInPlace(id NodeID) {
	n := v.nodes.at(int(id))
	if n.layer != 0 {
		sc := v.surf.Scene()
		if cur, ok := sc.Layers().Get(n.layer); ok && cur.Flags&scene.LayerVisible != 0 {
			cur.Flags &^= scene.LayerVisible
			sc.Layers().Set(n.layer, cur)
		}
	}
	v.cleanupLayerSidecars(n)
}

func (v *View) nodeHasOuterShadow(n *hotNode) bool {
	if n.coldPaint == 0 {
		return false
	}
	for sIdx := v.coldPaints.at(int(n.coldPaint)).shadowIdx; sIdx != 0; sIdx = v.coldShadows.at(int(sIdx)).next {
		sh := v.coldShadows.at(int(sIdx)).shadow
		if sh.active() && !sh.Inset {
			return true
		}
	}
	return false
}

func (v *View) syncClippedOuterShadow(id NodeID, outerLayer scene.LayerID, sw, sh float32, clipFlags scene.LayerFlags, radii [4]float32, active bool) scene.LayerID {
	n := v.nodes.at(int(id))
	if n.coldPaint == 0 || v.coldPaints.at(int(n.coldPaint)).shadowIdx == 0 {
		return outerLayer
	}
	headIdx := v.coldPaints.at(int(n.coldPaint)).shadowIdx
	cs := v.coldShadows.at(int(headIdx))
	sc := v.surf.Scene()
	if !active || sw <= 0 || sh <= 0 {
		if cs.shadowChunk != 0 {
			sc.FreeChunk(cs.shadowChunk)
			cs.shadowChunk = 0
		}
		if cs.clipLayer != 0 {
			sc.Layers().Free(cs.clipLayer)
			cs.clipLayer = 0
		}
		return outerLayer
	}
	v.primBuf = v.primBuf[:0]
	corner := v.coldPaints.at(int(n.coldPaint)).cornerStyle()
	wasBuilt := n.dirty&nodeDirtyBuild != 0
	for sIdx := headIdx; sIdx != 0; {
		item := v.coldShadows.at(int(sIdx))
		if item.shadow.active() && !item.shadow.Inset {
			v.appendOuterShadowPrimitive(item, radii, corner, outerLayer, 0, 0, sw, sh, wasBuilt)
		}
		sIdx = item.next
	}
	if len(v.primBuf) == 0 {
		if cs.shadowChunk != 0 {
			sc.FreeChunk(cs.shadowChunk)
			cs.shadowChunk = 0
		}
		if cs.clipLayer != 0 {
			sc.Layers().Free(cs.clipLayer)
			cs.clipLayer = 0
		}
		return outerLayer
	}
	if cs.shadowChunk == 0 {
		cs.shadowChunk = sc.AllocChunk(outerLayer, -1, v.primBuf)
	} else {
		sc.SetChunkLayer(cs.shadowChunk, outerLayer, -1)
		sc.UpdateChunk(cs.shadowChunk, v.primBuf)
	}
	clipDesc := scene.LayerDesc{
		Parent:     outerLayer,
		Flags:      scene.LayerVisible | scene.LayerSnapOnSettle | clipFlags,
		ZOrder:     0,
		Opacity:    1,
		Transform:  scene.Transform2D{1, 0, 0, 1, 0, 0},
		ClipBounds: geom.RectF{X: 0, Y: 0, W: float64(sw), H: float64(sh)},
		ClipRadii:  radii,
	}
	if cs.clipLayer == 0 {
		cs.clipLayer, _ = sc.Layers().Alloc(clipDesc)
	} else {
		sc.Layers().Set(cs.clipLayer, clipDesc)
	}
	return cs.clipLayer
}

func (v *View) applyLayerCustomEffect(n *hotNode, desc *scene.LayerDesc) bool {
	if n.coldLayer == 0 {
		return false
	}
	cl := v.coldLayers.at(int(n.coldLayer))
	if cl.effectIdx == 0 {
		return false
	}
	ce := &v.coldCustomEffects[cl.effectIdx]
	if ce.matID == 0 {
		v.freeCustomEffectSlot(&cl.effectIdx)
		return false
	}
	desc.EffectMaterial = ce.matID
	desc.EffectPad = ce.pad
	desc.EffectTint = ce.tint
	desc.EffectU0 = ce.u0
	desc.EffectU1 = ce.u1
	desc.EffectU2 = ce.u2
	desc.EffectTex = ce.tex
	desc.EffectFilterNearest = ce.filterNearest
	dirty := ce.dirty
	ce.dirty = false
	return dirty
}

func (v *View) nodeHasPassIsolation(n *hotNode) bool {
	if n.coldLayer != 0 {
		cl := v.coldLayers.at(int(n.coldLayer))
		if cl.isolate || cl.blend != scene.BlendNormal ||
			(cl.effectIdx != 0 && v.coldCustomEffects[cl.effectIdx].matID != 0) {
			return true
		}
	}
	if n.coldPaint != 0 {
		cp := v.coldPaints.at(int(n.coldPaint))
		if cp.blurIdx != 0 {
			bl := v.coldBlurs[cp.blurIdx].blur
			if !bl.Backdrop && bl.Radius > 0 {
				return true
			}
		}
		if v.nodeFilterBlurRadius(cp, false) > 0 {
			return true
		}
		if _, hasCF := v.nodeColorFilter(cp, false); hasCF {
			return true
		}
	}
	return false
}

func (v *View) syncBackdropIsolateSplit(id NodeID, preIsolateLayer scene.LayerID, sw, sh float32, active bool) scene.LayerID {
	n := v.nodes.at(int(id))
	if n.coldPaint == 0 {
		return preIsolateLayer
	}
	cp := v.coldPaints.at(int(n.coldPaint))
	sc := v.surf.Scene()
	if !active || sw <= 0 || sh <= 0 {
		if cp.backdropChunk != 0 {
			sc.FreeChunk(cp.backdropChunk)
			cp.backdropChunk = 0
		}
		if cp.isolateLayer != 0 {
			sc.Layers().Free(cp.isolateLayer)
			cp.isolateLayer = 0
		}
		return preIsolateLayer
	}

	v.primBuf = v.primBuf[:0]
	v.appendNodeBackdropPrimitives(id, preIsolateLayer, 0, 0, sw, sh)
	if len(v.primBuf) == 0 {
		if cp.backdropChunk != 0 {
			sc.FreeChunk(cp.backdropChunk)
			cp.backdropChunk = 0
		}
		if cp.isolateLayer != 0 {
			sc.Layers().Free(cp.isolateLayer)
			cp.isolateLayer = 0
		}
		return preIsolateLayer
	}
	if cp.backdropChunk == 0 {
		cp.backdropChunk = sc.AllocChunk(preIsolateLayer, -1, v.primBuf)
	} else {
		sc.SetChunkLayer(cp.backdropChunk, preIsolateLayer, -1)
		sc.UpdateChunk(cp.backdropChunk, v.primBuf)
	}

	elemFlags := scene.LayerVisible | scene.LayerSnapOnSettle
	var blend scene.BlendMode
	if n.coldLayer != 0 {
		cl := v.coldLayers.at(int(n.coldLayer))
		blend = cl.blend
		if cl.isolate {
			elemFlags |= scene.LayerIsolate
		}
	}
	var blurR float32
	if cp.blurIdx != 0 {
		bl := v.coldBlurs[cp.blurIdx].blur
		if !bl.Backdrop {
			blurR = bl.Radius
		}
	}
	if blurR == 0 && cp.filterIdx != 0 {
		if r := v.nodeFilterBlurRadius(cp, false); r > 0 {
			blurR = r
		}
	}
	cf, hasCF := v.nodeColorFilter(cp, false)

	isoDesc := scene.LayerDesc{
		Parent:         preIsolateLayer,
		Flags:          elemFlags,
		ZOrder:         0,
		Opacity:        1,
		Transform:      scene.Transform2D{1, 0, 0, 1, 0, 0},
		Blend:          blend,
		BlurRadius:     blurR,
		ColorFilter:    cf,
		HasColorFilter: hasCF,
	}
	fxDirty := v.applyLayerCustomEffect(n, &isoDesc)
	if cp.isolateLayer == 0 {
		cp.isolateLayer, _ = sc.Layers().Alloc(isoDesc)
	} else {
		sc.Layers().Set(cp.isolateLayer, isoDesc)
		if fxDirty {
			sc.Layers().MarkDirty(cp.isolateLayer)
		}
	}
	return cp.isolateLayer
}

func (v *View) nodeHasActiveBorder(n *hotNode) bool {
	if n.coldPaint == 0 {
		return false
	}
	bIdx := v.coldPaints.at(int(n.coldPaint)).borderIdx
	return bIdx != 0 && v.coldBorders.at(int(bIdx)).border.active()
}

func (v *View) syncClippedBorderChildren(id NodeID, parentLayer scene.LayerID, sw, sh float32, clipFlags scene.LayerFlags, radii [4]float32, active bool) scene.LayerID {
	n := v.nodes.at(int(id))
	if n.coldPaint == 0 || v.coldPaints.at(int(n.coldPaint)).borderIdx == 0 {
		return parentLayer
	}
	cb := v.coldBorders.at(int(v.coldPaints.at(int(n.coldPaint)).borderIdx))
	sc := v.surf.Scene()
	if !active || sw <= 0 || sh <= 0 || !cb.border.active() {
		if cb.clipLayer != 0 {
			sc.Layers().Free(cb.clipLayer)
			cb.clipLayer = 0
		}
		return parentLayer
	}

	inFactor := borderInwardFactor(cb.border.Position)
	if inFactor <= 0 {
		if cb.clipLayer != 0 {
			sc.Layers().Free(cb.clipLayer)
			cb.clipLayer = 0
		}
		return parentLayer
	}
	bt, br, bb, bl := cb.border.Width, cb.border.Width, cb.border.Width, cb.border.Width
	if cb.border.Sides != ([4]float32{}) {
		bt, br, bb, bl = cb.border.Sides[0], cb.border.Sides[1], cb.border.Sides[2], cb.border.Sides[3]
	}
	bt = max(bt, 0) * inFactor
	br = max(br, 0) * inFactor
	bb = max(bb, 0) * inFactor
	bl = max(bl, 0) * inFactor
	inW := max(sw-bl-br, 0)
	inH := max(sh-bt-bb, 0)
	inRadii := [4]float32{
		max(radii[0]-max(bt, bl), 0),
		max(radii[1]-max(bt, br), 0),
		max(radii[2]-max(bb, br), 0),
		max(radii[3]-max(bb, bl), 0),
	}
	clipDesc := scene.LayerDesc{
		Parent:     parentLayer,
		Flags:      scene.LayerVisible | scene.LayerSnapOnSettle | clipFlags,
		ZOrder:     0,
		Opacity:    1,
		Transform:  scene.Transform2D{1, 0, 0, 1, 0, 0},
		ClipBounds: geom.RectF{X: float64(bl), Y: float64(bt), W: float64(inW), H: float64(inH)},
		ClipRadii:  inRadii,
	}
	if cb.clipLayer == 0 {
		cb.clipLayer, _ = sc.Layers().Alloc(clipDesc)
	} else {
		sc.Layers().Set(cb.clipLayer, clipDesc)
	}
	return cb.clipLayer
}

func (v *View) minBgZForContainer(n *hotNode) int32 {
	bgZ := int32(-1)
	for ch := n.firstChild; ch != 0; ch = v.nodes.at(int(ch)).nextSibling {
		if z := v.nodes.at(int(ch)).zOrder; z <= bgZ {
			bgZ = z - 1
		}
	}
	return bgZ
}

func (v *View) maxOverZForContainer(n *hotNode) int32 {
	overZ := int32(1)
	for ch := n.firstChild; ch != 0; ch = v.nodes.at(int(ch)).nextSibling {
		if z := v.nodes.at(int(ch)).zOrder; z >= overZ {
			overZ = z + 1
		}
	}
	return overZ
}

func (v *View) hideSubtreeResources(id NodeID) {
	n := v.nodes.at(int(id))
	if n.dirty == 0 && n.chunk == 0 && n.layer == 0 && n.coldLayer == 0 && n.coldText == 0 && n.coldLayout == 0 {
		if memo, ok := v.getChunkMemo(id); ok && memo.zOrder == hiddenMemoZ {
			return
		}
	}
	sc := v.surf.Scene()
	if n.chunk != 0 {
		sc.FreeChunk(n.chunk)
		n.chunk = 0
	}
	if v.nodeHasAnchor(n) {
		v.hideLayerInPlace(id)
	} else {
		v.cleanupUnlayered(id)
	}
	if n.coldLayout != 0 {
		v.removeDeferredSubtree(id)
		v.coldLayouts.at(int(n.coldLayout)).layoutState &^= coldLayoutDeferred
		v.removeNodeHitRegion(id)
		v.cleanupScrollLayer(n.coldLayout)
		v.cleanupStickyLinks(n.coldLayout)
		v.clearNodeDrawOnHide(id)
		v.hideNodeAnchor(id)
		if flowIdx := v.coldLayouts.at(int(n.coldLayout)).flowIdx; flowIdx != 0 {
			v.clearFlowWindowState(id, &v.flowIndices[flowIdx])
		}
	}
	if n.coldText != 0 {
		ct := v.coldTexts.at(int(n.coldText))
		if ex := v.coldTextExtraOf(ct); ex != nil {
			if ex.inWindowList {
				v.removeWindowedText(n.coldText)
			}
			if ex.deferredIdx != 0 {
				v.removeDeferredText(n.coldText)
			}
			ex.winActive = false
			ex.deferredSync = false
		}
		if ct.block != nil {
			ct.block.Free()
			ct.block = nil
		}
	}
	for ch := n.firstChild; ch != 0; ch = v.nodes.at(int(ch)).nextSibling {
		v.hideSubtreeResources(ch)
	}
	v.removeFromHoverChains(id, true)
	v.onNodeHiddenFocus(id)
	v.onNodeRemovedDrag(id)
	if n.coldLayout != 0 {
		if in := v.nodeInteractIf(id); in != nil {
			if in.hasDropTarget {
				v.dropFormatsDirty = true
			}
			if in.hasPortal {
				v.removePortalEntry(id)
			}
		}
	}
	n.dirty = 0
	v.setChunkMemo(id, chunkCommitMemo{zOrder: hiddenMemoZ})
}

func (v *View) restoreUnhiddenResources(id NodeID) {
	if v.nodes.at(int(id)).coldLayout == 0 {
		return
	}
	in := v.nodeInteractIf(id)
	if in == nil {
		return
	}
	if in.hasPortal {
		if po := in.portalAt(v); po != nil {
			v.upsertPortalStack(id, *po)
		}
	}
	if in.focusTrap {
		v.ensureTrapEntry(id, in.focus.RestoreFocus)
	}
	if in.hasDropTarget {
		v.dropFormatsDirty = true
	}
}

func (v *View) syncPaintOrdersIfNeeded() {
	if v.surf == nil || v.rootNode == 0 {
		v.paintOrderDirty = false
		return
	}
	sc := v.surf.Scene()
	if sc == nil {
		v.paintOrderDirty = false
		return
	}
	if !v.paintOrderDirty && sc.Slab().AllocSeq() == v.lastPaintAllocSeq && sc.Layers().AllocSeq() == v.lastLayerAllocSeq {
		return
	}
	v.paintOrderDirty = false
	if sc.Slab().Stats().LiveChunks > 1 || sc.Layers().Len() > 2 {
		v.paintOrderSync.Reset()
		v.syncPaintOrderSubtree(v.rootNode, sc)
	}
	v.lastPaintAllocSeq = sc.Slab().AllocSeq()
	v.lastLayerAllocSeq = sc.Layers().AllocSeq()
}

func (v *View) syncPaintOrderSubtree(id NodeID, sc *scene.Scene) {
	n := v.nodes.at(int(id))
	if !n.isAlive() || !n.isVisible() {
		return
	}
	if n.layer != 0 {
		v.paintOrderSync.VisitLayer(sc, n.layer)
	}
	if n.chunk.Valid() {
		v.paintOrderSync.Visit(sc, n.chunk)
	}
	var drawCanvas *canvas.Canvas
	var overLayer scene.LayerID
	if v.liveDraws > 0 && n.coldLayout != 0 {
		if hkIdx := v.coldLayouts.at(int(n.coldLayout)).hookIdx; hkIdx != 0 {
			if drawIdx := v.nodeHooks.at(int(hkIdx)).drawIdx; drawIdx != 0 {
				nd := &v.drawNodes[drawIdx]
				drawCanvas = nd.canvas
				overLayer = nd.overLayer
			}
		}
	}
	if drawCanvas != nil {
		drawCanvas.SyncBasePaintOrder(&v.paintOrderSync)
	}
	if n.coldText != 0 {
		if tb := v.coldTexts.at(int(n.coldText)).block; tb != nil {
			tb.SyncPaintOrder(&v.paintOrderSync)
		}
	}
	if n.coldLayout != 0 {
		if flowIdx := v.coldLayouts.at(int(n.coldLayout)).flowIdx; flowIdx != 0 && v.flowIndices[flowIdx].windowed {
			for _, ch := range v.flowIndices[flowIdx].liveNodes {
				v.syncPaintOrderSubtree(ch, sc)
			}
			goto afterPaintChildren
		}
	}
	for ch := n.firstChild; ch != 0; ch = v.nodes.at(int(ch)).nextSibling {
		v.syncPaintOrderSubtree(ch, sc)
	}
afterPaintChildren:
	if overLayer != 0 {
		v.paintOrderSync.VisitLayer(sc, overLayer)
	}
	if drawCanvas != nil {
		drawCanvas.SyncOverPaintOrder(&v.paintOrderSync)
	}
}

func (v *View) syncHitRegionOrders() {
	v.hitOrderDirty = false
	if v.surf == nil || v.rootNode == 0 {
		return
	}
	idx := v.surf.Hit()
	if idx == nil || idx.Len() <= 1 {
		return
	}
	var order uint32
	v.syncHitOrderSubtree(v.rootNode, idx, &order)
	v.hitRegionOrder = order
}

func (v *View) syncHitOrderSubtree(id NodeID, idx *hit.Index, order *uint32) bool {
	if !v.hasHitSubtree(id) {
		return false
	}
	n := v.nodes.at(int(id))
	if !n.isAlive() || !n.isVisible() {
		return false
	}
	found := false
	if n.coldLayout != 0 {
		cl := v.coldLayouts.at(int(n.coldLayout))
		if (cl.hookIdx != 0 && v.nodeHooks.at(int(cl.hookIdx)).hasHitRegion) || (cl.scrollIdx != 0 && v.coldScrolls[cl.scrollIdx].hitSynced) {
			*order++
			idx.SetOrder(uint64(id), *order)
			found = true
		}
	}
	if n.coldLayout != 0 && v.coldLayouts.at(int(n.coldLayout)).flowIdx != 0 && v.flowIndices[v.coldLayouts.at(int(n.coldLayout)).flowIdx].windowed {
		for _, ch := range v.flowIndices[v.coldLayouts.at(int(n.coldLayout)).flowIdx].liveNodes {
			if v.syncHitOrderSubtree(ch, idx, order) {
				found = true
			}
		}
	} else {
		for ch := n.firstChild; ch != 0; ch = v.nodes.at(int(ch)).nextSibling {
			if v.syncHitOrderSubtree(ch, idx, order) {
				found = true
			}
		}
	}
	if !found {
		v.clearHitSubtreeBit(id)
	}
	return found
}

func (v *View) setNodeZOrder(id NodeID, z int32) {
	if id == 0 || int(id) >= v.nodes.len() {
		return
	}
	n := v.nodes.at(int(id))
	old := n.zOrder
	if old == z {
		return
	}
	n.zOrder = z
	if (old < 0) != (z < 0) && n.parent != 0 {
		v.adjustNegZParent(n.parent, z < 0)
	}
}

func (v *View) adjustNegZParent(parent NodeID, add bool) {
	if parent == 0 || int(parent) >= v.nodes.len() {
		return
	}
	if add {
		if v.negZParents == nil {
			v.negZParents = make(map[NodeID]uint32, 4)
		}
		prev := v.negZParents[parent]
		v.negZParents[parent] = prev + 1
		if prev == 0 && v.nodes.at(int(parent)).isAlive() {
			v.markNodeDirty(parent, nodeDirtyCommit)
		}
		return
	}
	if len(v.negZParents) == 0 {
		return
	}
	cur, ok := v.negZParents[parent]
	if !ok {
		return
	}
	if cur <= 1 {
		delete(v.negZParents, parent)
		if v.nodes.at(int(parent)).isAlive() {
			v.markNodeDirty(parent, nodeDirtyCommit)
		}
	} else {
		v.negZParents[parent] = cur - 1
	}
}

func (v *View) nodeNeedsLayer(id NodeID, n *hotNode) bool {
	if n.firstChild != 0 && (n.zOrder != 0 || (len(v.negZParents) > 0 && v.negZParents[id] > 0)) {
		return true
	}
	if n.layoutFlags&layoutFlagScroll != 0 {
		return true
	}
	if n.coldLayout != 0 {
		cl := v.coldLayouts.at(int(n.coldLayout))
		if cl.stickyIdx != 0 && v.coldStickies[cl.stickyIdx].flags&stickyActive != 0 {
			return true
		}
		if cl.transIdx != 0 && v.coldTransitions[cl.transIdx].flags&(transFlagActive|transFlagHiddenSource) != 0 {
			return true
		}
		if cl.hookIdx != 0 {
			hk := v.nodeHooks.at(int(cl.hookIdx))
			if hk.interactIdx != 0 && v.interacts.at(int(hk.interactIdx)).hasPortal {
				return true
			}
			if v.liveRtAnchors > 0 && hk.rtAnchorIdx != 0 && v.rtAnchors[hk.rtAnchorIdx].fn != nil {
				return true
			}
			if v.liveDraws > 0 && hk.drawIdx != 0 {
				nd := &v.drawNodes[hk.drawIdx]
				if (nd.drawFn != nil || nd.overFn != nil) && (n.firstChild != 0 || n.hasVisualPaint() || (nd.drawFn != nil && nd.overFn != nil)) {
					return true
				}
			}
		}
	}
	if n.coldLayer != 0 {
		cl := v.coldLayers.at(int(n.coldLayer))
		if cl.opacity < 1 || cl.clip != ClipNone || cl.isolate || cl.has3D || cl.exportID != 0 || cl.exportOnly ||
			(cl.effectIdx != 0 && v.coldCustomEffects[cl.effectIdx].matID != 0) ||
			cl.tx.handle != 0 || cl.tx.val != 0 ||
			cl.ty.handle != 0 || cl.ty.val != 0 ||
			cl.sx.handle != 0 || !almostEqual32(cl.sx.val, 1) ||
			cl.sy.handle != 0 || !almostEqual32(cl.sy.val, 1) ||
			cl.rot.handle != 0 || cl.rot.val != 0 ||
			cl.op.handle != 0 || !almostEqual32(cl.op.val, 1) {
			return true
		}
	}
	if n.coldPaint != 0 {
		cp := v.coldPaints.at(int(n.coldPaint))
		if cp.blurIdx != 0 {
			bl := v.coldBlurs[cp.blurIdx].blur
			if bl.Radius > 0 {
				return true
			}
		}
		if cp.filterIdx != 0 {
			for fIdx := cp.filterIdx; fIdx != 0; fIdx = v.coldFilters[fIdx].next {
				cf := v.coldFilters[fIdx]
				if cf.filter.Kind == FilterKindBlur && cf.filter.Value > 0 {
					return true
				}
			}
			if _, hasCF := v.nodeColorFilter(cp, false); hasCF {
				return true
			}
		}
		if cp.stateIdx != 0 && cspHasMask(v.coldStatePaints.at(int(cp.stateIdx)), stateMaskOpacity) {
			return true
		}
		if cp.backdropEffectIdx != 0 && v.coldCustomEffects[cp.backdropEffectIdx].matID != 0 {
			return true
		}
	}
	return false
}

func (v *View) syncNodeLayer(id NodeID, parentLayer scene.LayerID, x, y float32, splitOuterShadowClip, splitBackdropIsolate bool) (sx, sy, sw, sh float32, clipFlags scene.LayerFlags) {
	sc := v.surf.Scene()
	tbl := v.surf.Bindings()
	n := v.nodes.at(int(id))
	sx, sy, sw, sh = v.snapRectDIP(x, y, n.rect[2], n.rect[3])
	hasSticky := n.coldLayout != 0 && v.coldLayouts.at(int(n.coldLayout)).stickyIdx != 0 && v.coldStickies[v.coldLayouts.at(int(n.coldLayout)).stickyIdx].flags&stickyActive != 0
	layerZ := n.zOrder
	if hasSticky && layerZ == 0 {
		layerZ = 1
	}
	if v.isPortalNode(id) {
		parentLayer = 0
		layerZ = v.portalEffectiveZ(id)
	}
	ct := v.activeColdTransition(n)
	if ct != nil && ct.flags&transFlagPromoted != 0 && !v.isPortalNode(id) {
		parentLayer = 0
		if layerZ < 1_000_000 {
			layerZ = 1_000_000
		}
	}

	flags := scene.LayerVisible | scene.LayerSnapOnSettle
	if hasSticky {
		flags |= scene.LayerIgnoreParentSnap
	}
	radii := v.nodeRadii(n)
	if n.coldPaint != 0 {
		switch v.coldPaints.at(int(n.coldPaint)).cornerStyle() {
		case CornerContinuous:
			flags |= scene.LayerClipSquircle
		case CornerBevel:
			flags |= scene.LayerClipBevel
		}
	}
	var cl *coldLayer
	if n.coldLayer != 0 {
		cl = v.coldLayers.at(int(n.coldLayer))
		switch cl.clip {
		case ClipRect:
			flags |= scene.LayerClipRect
		case ClipRounded:
			flags |= scene.LayerClipRounded
		}
		if cl.isolate {
			flags |= scene.LayerIsolate
		}
		if cl.exportID != 0 {
			flags |= scene.LayerExportTexture
			if cl.exportOnly {
				flags |= scene.LayerExportOnly
			}
		}
	}
	if (n.layoutFlags&layoutFlagScroll != 0 || v.nodeHasAnchor(n)) && flags&(scene.LayerClipRect|scene.LayerClipRounded) == 0 {
		if radii != ([4]float32{}) {
			flags |= scene.LayerClipRounded
		} else {
			flags |= scene.LayerClipRect
		}
	}
	const layerClipMask = scene.LayerClipRect | scene.LayerClipRounded | scene.LayerClipSquircle | scene.LayerClipBevel
	flags, clipFromTrans := appendLayerBindingFlagsForTransition(flags, false, ct, radii)
	clipFlags = flags & layerClipMask
	hasClip := !splitOuterShadowClip && (clipFlags != 0 || clipFromTrans)
	if splitOuterShadowClip {
		flags &^= layerClipMask
	}
	if splitBackdropIsolate {
		flags &^= scene.LayerIsolate
	}

	txVal, tyVal := float32(0), float32(0)
	sxVal, syVal := float32(1), float32(1)
	rotVal := float32(0)
	baseOp := float32(1)
	if cl != nil {
		if cl.tx.handle == 0 {
			txVal = cl.tx.val
		}
		if cl.ty.handle == 0 {
			tyVal = cl.ty.val
		}
		if cl.sx.handle == 0 {
			sxVal = cl.sx.val
		}
		if cl.sy.handle == 0 {
			syVal = cl.sy.val
		}
		if cl.rot.handle == 0 {
			rotVal = cl.rot.val
		}
		if cl.op.handle == 0 {
			baseOp = cl.opacity
		}
	}

	csp, cse := v.nodeStatePaint(id)
	hasStateOp := csp != nil && cspHasMask(csp, stateMaskOpacity)
	var stateLook binding.LookID
	var stateOpMask uint8
	var stateOps [4]float32
	if hasStateOp {
		if csp.hasTrans && cse != nil && cse.look != 0 {
			stateLook = cse.look
			for _, ch := range statePrecedenceAsc {
				if csp.masks[ch]&stateMaskOpacity != 0 {
					stateOpMask |= 1 << ch
					stateOps[ch] = csp.opacity[ch]
				}
			}
		} else {
			baseOp = resolveInstantStateOpacity(baseOp, csp)
		}
	}
	if v.isTransitionHiddenSource(n) {
		baseOp = 0
	}

	baseX := sx + txVal
	baseY := sy + tyVal
	var origX, origY float32
	if cl != nil && ct == nil {
		origX = cl.originX * sw
		origY = cl.originY * sh
	}

	var a, b, c, d float32
	if rotVal == 0 {
		a, b, c, d = sxVal, 0, 0, syVal
	} else {
		sn, cs := math.Sincos(float64(rotVal))
		s32, c32 := float32(sn), float32(cs)
		a, b, c, d = c32*sxVal, s32*sxVal, -s32*syVal, c32*syVal
	}
	trX, trY := baseX, baseY
	if origX != 0 || origY != 0 {
		trX = baseX + origX - (a*origX + c*origY)
		trY = baseY + origY - (b*origX + d*origY)
	}
	tr := scene.Transform2D{a, b, c, d, trX, trY}
	descFlags := flags
	if tr == (scene.Transform2D{}) {
		descFlags |= scene.LayerExplicitTransform
	}

	desc := scene.LayerDesc{
		Parent:     parentLayer,
		Flags:      descFlags,
		ZOrder:     layerZ,
		Opacity:    baseOp,
		Transform:  tr,
		ClipBounds: geom.RectF{X: 0, Y: 0, W: float64(sw), H: float64(sh)},
		ClipRadii:  radii,
	}
	var fxDirty bool
	if cl != nil {
		if cl.exportID != 0 {
			desc.ExportID = cl.exportID
		}
		if !splitBackdropIsolate {
			desc.Blend = cl.blend
			fxDirty = v.applyLayerCustomEffect(n, &desc)
		}
	}
	if n.coldPaint != 0 && !splitBackdropIsolate {
		cp := v.coldPaints.at(int(n.coldPaint))
		if cp.blurIdx != 0 {
			bl := v.coldBlurs[cp.blurIdx].blur
			if !bl.Backdrop {
				desc.BlurRadius = bl.Radius
			}
		}
		if desc.BlurRadius == 0 && cp.filterIdx != 0 {
			if r := v.nodeFilterBlurRadius(cp, false); r > 0 {
				desc.BlurRadius = r
			}
		}
		if cf, hasCF := v.nodeColorFilter(cp, false); hasCF {
			desc.ColorFilter = cf
			desc.HasColorFilter = true
		}
	}

	hasBindings := tbl != nil && ((cl != nil && (v.coldLayerHasBindings(cl) || stateLook != 0)) || ct != nil)
	if hasBindings && cl == nil {
		cl = v.allocColdLayer(n)
	}
	hasStickyBind := hasSticky && v.coldStickies[v.coldLayouts.at(int(n.coldLayout)).stickyIdx].layerBind != 0
	if n.layer == 0 {
		initialMoving := desc.Flags&scene.LayerInMotion == 0 && v.builtOnce &&
			desc.Transform != scene.IdentityTransform() && v.hasActiveGoMotion()
		if initialMoving {
			desc.Flags |= scene.LayerInMotion
		}
		n.layer, _ = sc.Layers().Alloc(desc)
		if initialMoving && n.layer != 0 {
			v.armGoMotionLayer(n.layer)
		}
	} else if (hasBindings && cl.layerBind != 0) || hasStickyBind {
		// Preserve live/settled LayerBinding Transform, Opacity, Clip, and LayerInMotion;
		// update only structural/non-binding layer attributes in place.
		if cur, ok := sc.Layers().Get(n.layer); ok {
			motionBit := cur.Flags & scene.LayerInMotion
			cur.Parent = parentLayer
			cur.ZOrder = layerZ
			cur.Blend = desc.Blend
			cur.BlurRadius = desc.BlurRadius
			cur.ColorFilter = desc.ColorFilter
			cur.HasColorFilter = desc.HasColorFilter
			cur.ExportID = desc.ExportID
			cur.EffectMaterial = desc.EffectMaterial
			cur.EffectPad = desc.EffectPad
			cur.EffectTint = desc.EffectTint
			cur.EffectU0 = desc.EffectU0
			cur.EffectU1 = desc.EffectU1
			cur.EffectU2 = desc.EffectU2
			cur.EffectTex = desc.EffectTex
			cur.EffectFilterNearest = desc.EffectFilterNearest
			cur.Flags = flags | motionBit
			if cur.Transform == (scene.Transform2D{}) {
				cur.Flags |= scene.LayerExplicitTransform
			}
			sc.Layers().Set(n.layer, cur)
			if fxDirty {
				sc.Layers().MarkDirty(n.layer)
			}
		}
	} else {
		prevDesc, hadPrev := sc.Layers().Get(n.layer)
		transformChanged := hadPrev && prevDesc.Transform != desc.Transform
		v.trackGoMotionLayer(n.layer, &desc, transformChanged)
		sc.Layers().Set(n.layer, desc)
		if fxDirty {
			sc.Layers().MarkDirty(n.layer)
		}
	}

	if cl != nil && cl.has3D && cl.tr3dIdx != 0 {
		sc.Layers().SetTransform3D(n.layer, v.coldTransforms3D[cl.tr3dIdx].m3d)
	} else if n.layer != 0 {
		sc.Layers().ClearTransform3D(n.layer)
	}

	if !hasBindings {
		if cl != nil && cl.layerBind != 0 {
			v.freeColdLayerBindingsOnly(cl)
		}
		return sx, sy, sw, sh, clipFlags
	}

	var transEpoch uint32
	if ct != nil {
		transEpoch = ct.epoch
	}
	if n.dirty&nodeDirtyBuild == 0 && cl.layerBind != 0 &&
		cl.lastSig.look == stateLook && cl.lastSig.stateOpacityMask == stateOpMask &&
		cl.lastSig.transEpoch == transEpoch {
		tbl.SetLayerBaseExact(cl.layerBind, baseX, baseY, sxVal, syVal, rotVal, baseOp)
		tbl.SetLayerOrigin(cl.layerBind, origX, origY)
		tbl.SetLayerClip(cl.layerBind, hasClip, flags, desc.ClipBounds, radii, 0)
		return sx, sy, sw, sh, clipFlags
	}

	spec := binding.LayerBindingSpec{
		Target:            n.layer,
		BaseX:             baseX,
		BaseY:             baseY,
		BaseScaleX:        sxVal,
		BaseScaleY:        syVal,
		ExplicitBaseScale: true,
		BaseRot:           rotVal,
		BaseOpacity:       baseOp,
		OriginX:           origX,
		OriginY:           origY,
		Look:              stateLook,
		StateOpacity:      stateOps,
		StateOpacityMask:  stateOpMask,
		HasClip:           hasClip,
		ClipFlags:         flags,
		BaseClip:          desc.ClipBounds,
		BaseClipRadii:     radii,
	}
	v.bindFloatAxis(cl.tx, &spec.TranslateX)
	v.bindFloatAxis(cl.ty, &spec.TranslateY)
	v.bindFloatAxis(cl.sx, &spec.ScaleX)
	v.bindFloatAxis(cl.sy, &spec.ScaleY)
	v.bindFloatAxis(cl.rot, &spec.Rotation)
	v.bindFloatAxis(cl.op, &spec.Opacity)

	hasLinks := v.floatUsesLink(cl.tx) || v.floatUsesLink(cl.ty) || v.floatUsesLink(cl.sx) || v.floatUsesLink(cl.sy) || v.floatUsesLink(cl.rot) || v.floatUsesLink(cl.op)
	var exprHash uint64
	if hasLinks {
		exprHash = fnvOffset64
		exprHash = fnvMixU64(exprHash, v.hashFloatExpr(cl.tx))
		exprHash = fnvMixU64(exprHash, v.hashFloatExpr(cl.ty))
		exprHash = fnvMixU64(exprHash, v.hashFloatExpr(cl.sx))
		exprHash = fnvMixU64(exprHash, v.hashFloatExpr(cl.sy))
		exprHash = fnvMixU64(exprHash, v.hashFloatExpr(cl.rot))
		exprHash = fnvMixU64(exprHash, v.hashFloatExpr(cl.op))
	}
	sig := layerBindSig{
		tx: spec.TranslateX, ty: spec.TranslateY,
		sx: spec.ScaleX, sy: spec.ScaleY,
		rot: spec.Rotation, op: spec.Opacity,
		look:             stateLook,
		stateOpacityMask: stateOpMask,
		hasLinks:         hasLinks,
		transEpoch:       transEpoch,
		exprHash:         exprHash,
	}
	if cl.layerBind != 0 && cl.lastSig == sig && !hasLinks {
		tbl.SetLayerBinding(cl.layerBind, spec)
		return sx, sy, sw, sh, clipFlags
	}

	v.freeColdLayerBindingsOnly(cl)
	cl.lastSig = sig
	cl.layerBind = tbl.AddLayerBinding(spec)
	// Attach Tier-2 Links for StateFloat or Lerp expressions.
	v.attachFloatLink(cl, cl.layerBind, binding.LinkLayerDX, cl.tx)
	v.attachFloatLink(cl, cl.layerBind, binding.LinkLayerDY, cl.ty)
	v.attachFloatLink(cl, cl.layerBind, binding.LinkLayerScaleX, cl.sx)
	v.attachFloatLink(cl, cl.layerBind, binding.LinkLayerScaleY, cl.sy)
	v.attachFloatLink(cl, cl.layerBind, binding.LinkLayerRot, cl.rot)
	v.attachFloatLink(cl, cl.layerBind, binding.LinkLayerOpacity, cl.op)
	v.applyColdTransitionLinks(n, cl, cl.layerBind)
	return sx, sy, sw, sh, clipFlags
}

func (v *View) coldLayerHasBindings(cl *coldLayer) bool {
	return cl.tx.handle != 0 || cl.ty.handle != 0 || cl.sx.handle != 0 || cl.sy.handle != 0 || cl.rot.handle != 0 || cl.op.handle != 0
}

func (v *View) floatUsesLink(f Float) bool {
	if f.handle == 0 {
		return false
	}
	fe, ok := v.ctx.floatExprAt(f.handle)
	if !ok {
		return false
	}
	switch fe.kind {
	case floatExprState, floatExprLerp, floatExprScrollX, floatExprScrollProgressX, floatExprScrollY, floatExprScrollProgressY, floatExprLook, floatExprOp:
		return true
	}
	return false
}

func (v *View) bindFloatAxis(f Float, outTrack *motion.TrackID) {
	if f.handle == 0 {
		return
	}
	if fe, ok := v.ctx.floatExprAt(f.handle); ok && fe.kind == floatExprTrack {
		*outTrack = fe.track
	}
}

func (v *View) attachFloatLink(cl *coldLayer, lb binding.LayerBindingID, kind binding.LinkTargetKind, f Float) {
	if f.handle == 0 || lb == 0 {
		return
	}
	fe, ok := v.ctx.floatExprAt(f.handle)
	if !ok {
		return
	}
	tbl := v.surf.Bindings()
	switch fe.kind {
	case floatExprState:
		if fe.state == nil {
			return
		}
		scSlot, scID := v.acquireStateScalarSlot(fe.state)
		ll := v.allocColdLayerLinks(cl)
		if int(ll.scalarCount) < len(ll.scalarSlots) {
			ll.scalarSlots[ll.scalarCount] = scSlot
			ll.scalarCount++
		}
		lk := tbl.AddLink(binding.LinkSpec{
			Scalar:     scID,
			TargetKind: kind,
			LayerBind:  lb,
			InMin:      0,
			InMax:      1,
			OutMin:     0,
			OutMax:     1,
		})
		if int(ll.linkCount) < len(ll.links) {
			ll.links[ll.linkCount] = lk
			ll.linkCount++
		}
	case floatExprLerp:
		ls := binding.LinkSpec{
			TargetKind: kind,
			LayerBind:  lb,
			InMin:      0,
			InMax:      1,
			OutMin:     fe.a,
			OutMax:     fe.b,
		}
		var scSlot uint32
		if fe.tKind == floatExprState && fe.tSt != nil {
			scSlot, ls.Scalar = v.acquireStateScalarSlot(fe.tSt)
		} else if fe.tKind == floatExprTrack && fe.tTrk.IsValid() {
			ls.Motion = fe.tTrk
		} else {
			return
		}
		ll := v.allocColdLayerLinks(cl)
		if scSlot != 0 && int(ll.scalarCount) < len(ll.scalarSlots) {
			ll.scalarSlots[ll.scalarCount] = scSlot
			ll.scalarCount++
		}
		lk := tbl.AddLink(ls)
		if int(ll.linkCount) < len(ll.links) {
			ll.links[ll.linkCount] = lk
			ll.linkCount++
		}
	case floatExprScrollX, floatExprScrollProgressX, floatExprScrollY, floatExprScrollProgressY, floatExprLook, floatExprOp:
		ll := v.allocColdLayerLinks(cl)
		addExpr := func(id binding.ExprID) {
			if id != 0 && int(ll.exprCount) < len(ll.exprs) {
				ll.exprs[ll.exprCount] = id
				ll.exprCount++
			}
		}
		addScalar := func(slot uint32) {
			if slot != 0 && int(ll.scalarCount) < len(ll.scalarSlots) {
				ll.scalarSlots[ll.scalarCount] = slot
				ll.scalarCount++
			}
		}
		exprID := v.compileFloatExpr(tbl, f, addExpr, addScalar)
		if exprID == 0 {
			return
		}
		lk := tbl.AddLink(binding.LinkSpec{
			Expr:       exprID,
			TargetKind: kind,
			LayerBind:  lb,
		})
		if int(ll.linkCount) < len(ll.links) {
			ll.links[ll.linkCount] = lk
			ll.linkCount++
		}
	}
}

func (v *View) freeColdLayerBindingsOnly(cl *coldLayer) {
	if v.surf == nil {
		return
	}
	tbl := v.surf.Bindings()
	if cl.linksIdx != 0 {
		ll := &v.coldLayerLinks[cl.linksIdx]
		if tbl != nil {
			for i := 0; i < int(ll.linkCount); i++ {
				if ll.links[i] != 0 {
					tbl.FreeLink(ll.links[i])
				}
			}
			for i := int(ll.exprCount) - 1; i >= 0; i-- {
				if ll.exprs[i] != 0 {
					tbl.RemoveExpr(ll.exprs[i])
				}
			}
		}
		for i := 0; i < int(ll.scalarCount); i++ {
			if ll.scalarSlots[i] != 0 {
				v.releaseStateScalarSlot(ll.scalarSlots[i])
			}
		}
		*ll = coldLayerLinks{}
		v.freeLayerLinks = append(v.freeLayerLinks, cl.linksIdx)
		cl.linksIdx = 0
	}
	if tbl != nil && cl.layerBind != 0 {
		tbl.FreeLayerBinding(cl.layerBind)
	}
	cl.layerBind = 0
	cl.lastSig = layerBindSig{}
}
