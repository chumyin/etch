package ui

import (
	"math"
	"time"

	"github.com/ekesti/etch/gfx/geom"
	"github.com/ekesti/etch/gfx/scene"
	"github.com/ekesti/etch/rt/binding"
	"github.com/ekesti/etch/rt/engine"
	"github.com/ekesti/etch/rt/hit"
	"github.com/ekesti/etch/rt/motion"
)

type commitScrollCtx struct {
	scrollNode NodeID
	vpH        float32
	relY       float32
	invalid    bool
}

func (v *View) onAnimate(s *engine.Surface, _ time.Duration) bool {
	if v == nil || v.detached.Load() || len(v.windowedTexts) == 0 {
		return false
	}
	v.syncWindowedTexts(true)
	return false
}

func (v *View) onCommit(s *engine.Surface, dirty geom.DirtyScope) {
	if v == nil || v.detached.Load() || s == nil || s.Scene() == nil {
		return
	}
	// Flush direct State[Color] token and State[float32] scalar queues right before
	// binding.Table.Flush runs in engine.Surface.
	v.flushTokenAndScalarQueues()

	if v.rootNode == 0 || !v.nodes[v.rootNode].isAlive() {
		return
	}
	curScale := v.commitScale()
	scaleChanged := v.lastCommitScale != curScale
	if scaleChanged {
		v.lastCommitScale = curScale
		v.fullLayoutNeeded = true
	}
	if v.liveDraws > 0 && (scaleChanged || (dirty&geom.DirtyPaint != 0 && v.atlasRepackEpoch() != v.lastDrawRepackEpoch)) {
		v.invalidateDrawNodes()
	}

	// If only GPU param/motion/paint updated cleanly without structural/layout changes, skip arena walk.
	if dirty&(geom.DirtyTree|geom.DirtyLayout) == 0 && !scaleChanged &&
		v.nodes[v.rootNode].dirty&(nodeDirtyBuild|nodeDirtyCommit|nodeDirtySubtreeCommit) == 0 {
		if v.liveRtAnchors > 0 && dirty&geom.DirtyMotion != 0 {
			v.refreshAnchorsOnMotion()
		}
		if v.layoutHoverCount > 0 && dirty&geom.DirtyMotion != 0 {
			if px, py, ok := s.LastPointerPos(); ok {
				v.refreshLayoutHover(px, py)
			} else if v.hasPointerPos {
				v.refreshLayoutHover(v.lastPointerX, v.lastPointerY)
			}
		}
		if v.imeActive && dirty&geom.DirtyMotion != 0 {
			v.syncTextInput()
		}
		if dirty&geom.DirtyMotion != 0 && dirty&geom.DirtyAccess == 0 && s.AccessibilityOn() {
			v.onAccess(s)
		}
		return
	}
	if !v.fullLayoutNeeded && v.scopeLocalDirty && len(v.rebuiltScopes) > 0 &&
		v.nodes[v.rootNode].dirty&(nodeDirtyBuild|nodeDirtyLayout|nodeDirtyCommit) == 0 {
		if v.tryScopeLocalCommit() {
			v.rebuiltScopes = v.rebuiltScopes[:0]
			v.scopeLocalDirty = false
			v.fullLayoutNeeded = false
			if v.hitOrderDirty {
				v.syncHitRegionOrders()
			}
			v.syncWindowedTexts(true)
			if v.layoutHoverCount > 0 && v.hasPointerPos {
				v.refreshLayoutHover(v.lastPointerX, v.lastPointerY)
			}
			v.reconcileFocusState()
			v.syncTextInput()
			v.syncPortalModals()
			v.syncDropFormats()
			return
		}
	}
	v.rebuiltScopes = v.rebuiltScopes[:0]
	v.scopeLocalDirty = false
	v.fullLayoutNeeded = false
	if v.surf != nil {
		if idx := v.surf.Hit(); idx != nil && idx.Len() == 0 {
			v.hitRegionOrder = 0
			v.hitOrderFullDFS = true
		}
	}
	v.commitSubtree(v.rootNode, 0, 0, 0, commitScrollCtx{})
	v.hitOrderFullDFS = false
	if v.hitOrderDirty {
		v.syncHitRegionOrders()
	}
	v.syncWindowedTexts(true)
	if v.layoutHoverCount > 0 && v.hasPointerPos {
		v.refreshLayoutHover(v.lastPointerX, v.lastPointerY)
	}
	v.reconcileFocusState()
	v.syncTextInput()
	v.syncPortalModals()
	v.syncDropFormats()
}

func (v *View) tryScopeLocalCommit() bool {
	for _, scID := range v.rebuiltScopes {
		if int(scID) >= len(v.scopes) || !v.scopes[scID].alive {
			return false
		}
		node := v.scopes[scID].node
		if node == 0 || int(node) >= len(v.nodes) || !v.nodes[node].isAlive() {
			return false
		}
		cn := &v.nodes[node]
		if v.nodeNeedsLayer(cn) || cn.hasVisualPaint() || v.nodeHasDraw(cn) || cn.firstChild == 0 || cn.chunk != 0 {
			return false
		}
		memo, ok := v.chunkMemos[node]
		if !ok || memo.count != 0 {
			return false
		}
	}
	for _, scID := range v.rebuiltScopes {
		node := v.scopes[scID].node
		cn := &v.nodes[node]
		if cn.dirty == 0 {
			continue
		}
		memo := v.chunkMemos[node]
		sctx := v.resolveScrollCtxForContainer(node)
		v.commitChildList(node, memo.layer, memo.ox+cn.rect[0], memo.oy+cn.rect[1], sctx)
		v.nodes[node].dirty = 0
		for p := v.nodes[node].parent; p != 0 && int(p) < len(v.nodes); p = v.nodes[p].parent {
			v.nodes[p].dirty &^= nodeDirtySubtreeCommit
		}
	}
	return true
}

func (v *View) flushTextLeaves() {
	v.pendingMu.Lock()
	nTxt := len(v.pendingTxtSlots)
	if nTxt > 0 {
		v.txtDrainBuf = append(v.txtDrainBuf[:0], v.pendingTxtSlots...)
		for _, target := range v.pendingTxtSlots {
			idx := uint32(target)
			if int(idx) < len(v.pendingTxtQueued) {
				v.pendingTxtQueued[idx] = false
			}
		}
		v.pendingTxtSlots = v.pendingTxtSlots[:0]
	}
	v.pendingMu.Unlock()

	if nTxt == 0 {
		return
	}
	for _, target := range v.txtDrainBuf {
		idx, gen := unpackSlotGen(target)
		if idx == 0 || int(idx) >= len(v.coldTexts) {
			continue
		}
		ct := &v.coldTexts[idx]
		if ct.gen != gen || ct.node == 0 || int(ct.node) >= len(v.nodes) {
			continue
		}
		n := &v.nodes[ct.node]
		if !n.isAlive() || n.coldText != idx || ct.st == nil || ct.block == nil {
			continue
		}
		next := ct.st.Peek()
		if next == ct.str {
			continue
		}
		var oldW, oldH float32
		if l := ct.block.Layout(); l != nil {
			oldW, oldH = l.Width, l.Height
		}
		ct.str = next
		ct.block.SetText(next)
		v.updateTextVisibleWindow(idx, ct, false)
		ct.block.Sync()
		v.scopeLocalDirty = false
		if l := ct.block.Layout(); l != nil && (l.Width != oldW || l.Height != oldH) {
			if n.sizeKind(0) == SizeAuto || n.sizeKind(0) == SizeHug || n.sizeKind(1) == SizeAuto || n.sizeKind(1) == SizeHug {
				v.markNodeDirty(ct.node, nodeDirtyLayout|nodeDirtyCommit)
			}
		}
	}
}

func (v *View) flushTokenAndScalarQueues() {
	tbl := v.surf.Bindings()

	v.pendingMu.Lock()
	var nTok, nSc int
	if len(v.pendingTokIDs) > 0 {
		v.tokDrainBuf = append(v.tokDrainBuf[:0], v.pendingTokIDs...)
		for _, target := range v.pendingTokIDs {
			idx := uint32(target)
			if int(idx) < len(v.pendingTokQueued) {
				v.pendingTokQueued[idx] = false
			}
		}
		v.pendingTokIDs = v.pendingTokIDs[:0]
		nTok = len(v.tokDrainBuf)
	}
	if len(v.pendingScIDs) > 0 {
		v.scDrainBuf = append(v.scDrainBuf[:0], v.pendingScIDs...)
		for _, target := range v.pendingScIDs {
			idx := uint32(target)
			if int(idx) < len(v.pendingScQueued) {
				v.pendingScQueued[idx] = false
			}
		}
		v.pendingScIDs = v.pendingScIDs[:0]
		nSc = len(v.scDrainBuf)
	}
	v.pendingMu.Unlock()

	if tbl == nil {
		return
	}
	if nTok > 0 {
		for _, target := range v.tokDrainBuf {
			idx, gen := unpackSlotGen(target)
			if int(idx) < len(v.sharedTokens) {
				sl := &v.sharedTokens[idx]
				if sl.alive && sl.gen == gen && sl.state != nil {
					tbl.SetTokenColor(sl.token, sl.state.Peek().Premul())
				}
			}
		}
	}
	if nSc > 0 {
		for _, target := range v.scDrainBuf {
			idx, gen := unpackSlotGen(target)
			if int(idx) < len(v.sharedScalars) {
				sl := &v.sharedScalars[idx]
				if sl.alive && sl.gen == gen && sl.state != nil {
					tbl.SetScalar(sl.scalar, sl.state.Peek())
				}
			}
		}
	}
}

func (v *View) nodeRadii(n *hotNode) [4]float32 {
	if n.coldPaint != 0 {
		cp := &v.coldPaints[n.coldPaint]
		if cp.flags&paintFlagCorners != 0 {
			return cp.radii
		}
	}
	if n.radius != 0 {
		r := n.radius
		return [4]float32{r, r, r, r}
	}
	return [4]float32{}
}

func (v *View) cleanupLayerSidecars(n *hotNode) {
	if n.coldLayer != 0 {
		v.freeColdLayerBindingsOnly(&v.coldLayers[n.coldLayer])
	}
	if n.coldPaint != 0 && v.coldPaints[n.coldPaint].shadowIdx != 0 {
		cs := &v.coldShadows[v.coldPaints[n.coldPaint].shadowIdx]
		if cs.shadowChunk != 0 {
			v.surf.Scene().FreeChunk(cs.shadowChunk)
			cs.shadowChunk = 0
		}
		if cs.clipLayer != 0 {
			v.surf.Scene().Layers().Free(cs.clipLayer)
			cs.clipLayer = 0
		}
	}
}

func (v *View) cleanupUnlayered(id NodeID) {
	n := &v.nodes[id]
	if n.layer != 0 {
		v.surf.Scene().Layers().Free(n.layer)
		n.layer = 0
	}
	v.cleanupLayerSidecars(n)
}

func (v *View) hideLayerInPlace(id NodeID) {
	n := &v.nodes[id]
	if n.layer != 0 {
		sc := v.surf.Scene()
		if cur, ok := sc.Layers().Get(n.layer); ok && cur.Flags&scene.LayerVisible != 0 {
			cur.Flags &^= scene.LayerVisible
			sc.Layers().Set(n.layer, cur)
		}
	}
	v.cleanupLayerSidecars(n)
}

func (v *View) commitScale() float32 {
	if v.surf != nil {
		if s := float32(v.surf.Scale()); s > 0 {
			return s
		}
	}
	return 1
}

func snapEdgeDIP(val, scale float32) float32 {
	return float32(math.Round(float64(val)*float64(scale))) / scale
}

func (v *View) snapRectDIP(x, y, w, h float32) (sx, sy, sw, sh float32) {
	s := v.commitScale()
	x0 := snapEdgeDIP(x, s)
	y0 := snapEdgeDIP(y, s)
	x1 := snapEdgeDIP(x+w, s)
	y1 := snapEdgeDIP(y+h, s)
	sw = max(x1-x0, 0)
	sh = max(y1-y0, 0)
	if w > 0 && sw == 0 {
		sw = 1 / s
	}
	if h > 0 && sh == 0 {
		sh = 1 / s
	}
	return x0, y0, sw, sh
}

func (v *View) syncClippedOuterShadow(id NodeID, outerLayer scene.LayerID, sw, sh float32, clipFlags scene.LayerFlags, radii [4]float32, active bool) scene.LayerID {
	n := &v.nodes[id]
	if n.coldPaint == 0 || v.coldPaints[n.coldPaint].shadowIdx == 0 {
		return outerLayer
	}
	cs := &v.coldShadows[v.coldPaints[n.coldPaint].shadowIdx]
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
	v.appendOuterShadowPrimitive(cs, radii, outerLayer, 0, 0, sw, sh, n.dirty&nodeDirtyBuild != 0)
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

func (v *View) minBgZForContainer(n *hotNode) int32 {
	bgZ := int32(-1)
	for ch := n.firstChild; ch != 0; ch = v.nodes[ch].nextSibling {
		if z := v.nodes[ch].zOrder; z <= bgZ {
			bgZ = z - 1
		}
	}
	return bgZ
}

func (v *View) maxOverZForContainer(n *hotNode) int32 {
	overZ := int32(1)
	for ch := n.firstChild; ch != 0; ch = v.nodes[ch].nextSibling {
		if z := v.nodes[ch].zOrder; z >= overZ {
			overZ = z + 1
		}
	}
	return overZ
}

const hiddenMemoZ = int32(-1 << 30)

func (n *hotNode) isVisible() bool {
	return !n.isHidden() && !n.isCollapsed()
}

func (v *View) hideSubtreeResources(id NodeID) {
	n := &v.nodes[id]
	if n.dirty == 0 && n.chunk == 0 && n.layer == 0 && n.coldLayer == 0 && n.coldText == 0 && n.coldLayout == 0 {
		if memo, ok := v.chunkMemos[id]; ok && memo.zOrder == hiddenMemoZ {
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
		v.removeNodeHitRegion(id)
		v.cleanupScrollLayer(n.coldLayout)
		v.cleanupStickyLinks(n.coldLayout)
		v.clearNodeDrawOnHide(id)
		v.hideNodeAnchor(id)
	}
	if n.coldText != 0 {
		ct := &v.coldTexts[n.coldText]
		if ct.inWindowList {
			v.removeWindowedText(n.coldText)
		}
		ct.winActive = false
		if ct.block != nil {
			ct.block.Free()
			ct.block = nil
		}
	}
	for ch := n.firstChild; ch != 0; ch = v.nodes[ch].nextSibling {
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
	v.chunkMemos[id] = chunkCommitMemo{zOrder: hiddenMemoZ}
}

func (v *View) restoreUnhiddenResources(id NodeID) {
	if v.nodes[id].coldLayout == 0 {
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
	n := &v.nodes[id]
	if !n.isAlive() || !n.isVisible() {
		return false
	}
	found := false
	if n.coldLayout != 0 {
		cl := &v.coldLayouts[n.coldLayout]
		if (cl.hookIdx != 0 && v.nodeHooks[cl.hookIdx].hasHitRegion) || (cl.scrollIdx != 0 && v.coldScrolls[cl.scrollIdx].hitSynced) {
			*order++
			idx.SetOrder(uint64(id), *order)
			found = true
		}
	}
	for ch := n.firstChild; ch != 0; ch = v.nodes[ch].nextSibling {
		if v.syncHitOrderSubtree(ch, idx, order) {
			found = true
		}
	}
	if !found {
		v.clearHitSubtreeBit(id)
	}
	return found
}

// commitSubtree walks a container/scope subtree, updating layers, static sibling
// ChunkID packing runs, and TextBlocks with zero allocations on steady updates.
func (v *View) commitSubtree(id NodeID, parentLayer scene.LayerID, ox, oy float32, sctx commitScrollCtx) {
	n := &v.nodes[id]
	if !n.isVisible() {
		v.hideSubtreeResources(id)
		return
	}
	isPortal := v.isPortalNode(id)
	prevMemo, hasMemo := v.chunkMemos[id]
	if n.dirty&(nodeDirtyBuild|nodeDirtyLayout|nodeDirtyCommit|nodeDirtySubtreeCommit) == 0 && !isPortal {
		if hasMemo && prevMemo.count == 0 && prevMemo.zOrder != hiddenMemoZ && prevMemo.layer == parentLayer && prevMemo.ox == ox && prevMemo.oy == oy {
			return
		}
	}
	if hasMemo && prevMemo.zOrder == hiddenMemoZ {
		v.restoreUnhiddenResources(id)
	}
	v.pruneDroppedDrawAndAnchor(id)

	cx := ox + n.rect[0]
	cy := oy + n.rect[1]
	layerParent := parentLayer
	if isPortal {
		layerParent = 0
		cx, cy = v.nodeWorldOrigin(id)
	}

	needsLayer := v.nodeNeedsLayer(n)
	var effLayer scene.LayerID
	var childOX, childOY float32

	clippedOuterShadow := false
	var layerW, layerH float32
	if needsLayer {
		hasClip := (n.coldLayer != 0 && v.coldLayers[n.coldLayer].clip != ClipNone) ||
			n.layoutFlags&layoutFlagScroll != 0 ||
			v.nodeHasAnchor(n)
		hasOuterShadow := n.coldPaint != 0 && v.coldPaints[n.coldPaint].shadowIdx != 0 &&
			v.coldShadows[v.coldPaints[n.coldPaint].shadowIdx].shadow.Blur > 0 &&
			!v.coldShadows[v.coldPaints[n.coldPaint].shadowIdx].shadow.Inset
		clippedOuterShadow = hasClip && hasOuterShadow
		var sx float32
		var sy float32
		var clipFlags scene.LayerFlags
		sx, sy, layerW, layerH, clipFlags = v.syncNodeLayer(id, layerParent, cx, cy, clippedOuterShadow)
		if isPortal {
			v.setPortalLayer(id, v.nodes[id].layer, v.portalEffectiveZ(id))
		}
		if n.coldLayout != 0 && v.coldLayouts[n.coldLayout].stickyIdx != 0 {
			if v.coldStickies[v.coldLayouts[n.coldLayout].stickyIdx].flags&stickyActive != 0 {
				v.syncStickyLinks(id, sx, sy)
			} else {
				v.freeColdSticky(&v.coldLayouts[n.coldLayout])
			}
		}
		// Keep transform/opacity bindings on n.layer while hosting the outer shadow
		// unclipped inside n.layer (z = -1) and moving node clipping onto cs.clipLayer (z = 0).
		effLayer = v.syncClippedOuterShadow(id, n.layer, layerW, layerH, clipFlags, v.nodeRadii(n), clippedOuterShadow)
		childOX, childOY = 0, 0
	} else {
		v.cleanupUnlayered(id)
		if n.coldLayout != 0 && v.coldLayouts[n.coldLayout].stickyIdx != 0 {
			v.freeColdSticky(&v.coldLayouts[n.coldLayout])
		}
		effLayer = parentLayer
		childOX, childOY = cx, cy
	}

	if n.firstChild == 0 {
		hasDraw := v.nodeHasDraw(n)
		hasAnchor := v.nodeHasAnchor(n)
		bgZ := n.zOrder
		drawZ := n.zOrder
		overZ := n.zOrder
		if needsLayer {
			bgZ = -1
			if hasDraw {
				bgZ = -2
			}
			drawZ = -1
			overZ = 1
		}
		if needsLayer || id == v.rootNode || (n.kind == nodeText && n.hasVisualPaint()) || (hasDraw && n.hasVisualPaint()) {
			v.primBuf = v.primBuf[:0]
			if needsLayer {
				v.appendNodePrimitivesBox(id, effLayer, 0, 0, layerW, layerH, clippedOuterShadow)
			} else {
				v.appendNodePrimitives(id, effLayer, childOX, childOY, clippedOuterShadow)
			}
			v.syncSingleChunk(id, effLayer, bgZ)
		} else if n.chunk != 0 {
			v.surf.Scene().FreeChunk(n.chunk)
			n.chunk = 0
		}
		if hasDraw {
			if needsLayer {
				v.syncNodeDraw(id, effLayer, 0, 0, n.rect[2], n.rect[3], drawZ, overZ)
			} else {
				v.syncNodeDraw(id, effLayer, childOX, childOY, n.rect[2], n.rect[3], drawZ, overZ)
			}
		}
		if n.kind == nodeText {
			textSctx := sctx
			if isPortal {
				textSctx = commitScrollCtx{}
			} else if !textSctx.invalid && textSctx.scrollNode != 0 && v.nodeInvalidatesScrollWindow(n) {
				textSctx.invalid = true
			}
			v.syncTextNode(id, effLayer, childOX, childOY, textSctx)
		}
		if hasAnchor {
			v.syncNodeAnchor(id, effLayer, n.rect[2], n.rect[3])
		}
		if clIdx := n.coldLayout; clIdx != 0 {
			cl := &v.coldLayouts[clIdx]
			if cl.hookIdx != 0 || cl.scrollIdx != 0 {
				if needsLayer {
					v.syncNodeHitRegion(id, effLayer, 0, 0, layerW, layerH, bgZ)
				} else {
					v.syncNodeHitRegion(id, effLayer, childOX, childOY, n.rect[2], n.rect[3], n.zOrder)
				}
			}
		}
		n.dirty = 0
		v.chunkMemos[id] = chunkCommitMemo{layer: parentLayer, ox: ox, oy: oy}
		return
	}

	hasDraw := v.nodeHasDraw(n)
	hasAnchor := v.nodeHasAnchor(n)
	drawZ := v.minBgZForContainer(n)
	var overZ int32
	if hasDraw {
		overZ = v.maxOverZForContainer(n)
	}
	bgZ := drawZ
	if hasDraw {
		bgZ = drawZ - 1
	}
	if needsLayer {
		memo, ok := v.chunkMemos[id]
		if n.dirty&(nodeDirtyBuild|nodeDirtyLayout|nodeDirtyCommit) != 0 || !ok || memo.count != 0 ||
			memo.layer != parentLayer || memo.ox != ox || memo.oy != oy || memo.zOrder != bgZ {
			v.primBuf = v.primBuf[:0]
			v.appendNodePrimitivesBox(id, effLayer, 0, 0, layerW, layerH, clippedOuterShadow)
			v.syncSingleChunk(id, effLayer, bgZ)
		}
	} else if id == v.rootNode && n.hasVisualPaint() {
		bgZ = drawZ
		if hasDraw {
			bgZ = drawZ - 1
		}
		memo, ok := v.chunkMemos[id]
		if n.dirty&(nodeDirtyBuild|nodeDirtyLayout|nodeDirtyCommit) != 0 || !ok || memo.count != 0 ||
			memo.layer != parentLayer || memo.ox != ox || memo.oy != oy || memo.zOrder != bgZ {
			v.primBuf = v.primBuf[:0]
			v.appendNodePrimitives(id, effLayer, cx, cy, false)
			v.syncSingleChunk(id, effLayer, bgZ)
		}
	} else if n.chunk != 0 {
		v.surf.Scene().FreeChunk(n.chunk)
		n.chunk = 0
	}
	if hasDraw {
		if needsLayer {
			v.syncNodeDraw(id, effLayer, 0, 0, n.rect[2], n.rect[3], drawZ, overZ)
		} else {
			v.syncNodeDraw(id, effLayer, cx, cy, n.rect[2], n.rect[3], drawZ, overZ)
		}
	}

	if clIdx := n.coldLayout; clIdx != 0 {
		cl := &v.coldLayouts[clIdx]
		if cl.hookIdx != 0 || cl.scrollIdx != 0 {
			if needsLayer {
				v.syncNodeHitRegion(id, effLayer, 0, 0, layerW, layerH, bgZ)
			} else {
				v.syncNodeHitRegion(id, effLayer, cx, cy, n.rect[2], n.rect[3], n.zOrder)
			}
		}
	}
	if hasAnchor {
		v.syncNodeAnchor(id, effLayer, n.rect[2], n.rect[3])
	}
	childSctx := sctx
	if isPortal {
		childSctx = commitScrollCtx{}
	}
	if n.layoutFlags&layoutFlagScroll != 0 && n.coldLayout != 0 && v.coldLayouts[n.coldLayout].scrollIdx != 0 {
		effLayer = v.syncScrollContentLayer(id, effLayer, n.coldLayout)
		childOX, childOY = 0, 0
		childSctx = commitScrollCtx{scrollNode: id, vpH: n.rect[3]}
	} else {
		if n.layoutFlags&layoutFlagScroll == 0 && n.coldLayout != 0 && v.coldLayouts[n.coldLayout].scrollIdx != 0 {
			v.freeColdScroll(&v.coldLayouts[n.coldLayout])
		}
		if !isPortal && childSctx.scrollNode != 0 && !childSctx.invalid {
			if v.nodeInvalidatesScrollWindow(n) {
				childSctx.invalid = true
			} else {
				childSctx.relY += n.rect[1]
			}
		}
	}
	v.commitChildList(id, effLayer, childOX, childOY, childSctx)
	v.nodes[id].dirty = 0
	v.chunkMemos[id] = chunkCommitMemo{layer: parentLayer, zOrder: bgZ, ox: ox, oy: oy}
}

func (v *View) trySkipCleanRun(runHead NodeID, effLayer scene.LayerID, memo chunkCommitMemo) (NodeID, bool) {
	runScope := v.nodes[runHead].scope
	cur := runHead
	var last NodeID
	for i := uint32(0); i < memo.count; i++ {
		if cur == 0 {
			return 0, false
		}
		cn := &v.nodes[cur]
		if !cn.isVisible() || v.nodeNeedsLayer(cn) || cn.kind == nodeText || v.nodeHasDraw(cn) || cn.firstChild != 0 ||
			cn.scope != runScope || cn.zOrder != memo.zOrder ||
			cn.dirty&(nodeDirtyBuild|nodeDirtyLayout|nodeDirtyCommit) != 0 {
			return 0, false
		}
		if i == 0 && cn.chunk == 0 {
			return 0, false
		}
		if i > 0 && cn.chunk != 0 {
			return 0, false
		}
		last = cur
		cur = cn.nextSibling
	}
	if last != memo.last {
		return 0, false
	}
	if cur != 0 {
		nx := &v.nodes[cur]
		if nx.isVisible() && !v.nodeNeedsLayer(nx) && nx.kind != nodeText && !v.nodeHasDraw(nx) && nx.firstChild == 0 &&
			nx.scope == runScope && nx.zOrder == memo.zOrder {
			return 0, false
		}
	}
	return cur, true
}

func (v *View) commitChildList(parent NodeID, effLayer scene.LayerID, ox, oy float32, sctx commitScrollCtx) {
	sc := v.surf.Scene()
	var runHead, runLast NodeID
	var runScope ScopeID
	var runZ int32
	var runCount uint32
	v.primBuf = v.primBuf[:0]

	flushRun := func() {
		if runHead == 0 {
			return
		}
		if len(v.primBuf) > 0 {
			v.syncSingleChunk(runHead, effLayer, runZ)
			v.chunkMemos[runHead] = chunkCommitMemo{
				layer:  effLayer,
				zOrder: runZ,
				ox:     ox,
				oy:     oy,
				first:  runHead,
				last:   runLast,
				count:  runCount,
			}
		} else if v.nodes[runHead].chunk != 0 {
			sc.FreeChunk(v.nodes[runHead].chunk)
			v.nodes[runHead].chunk = 0
			delete(v.chunkMemos, runHead)
		}
		v.primBuf = v.primBuf[:0]
		runHead, runLast, runCount = 0, 0, 0
	}

	for ch := v.nodes[parent].firstChild; ch != 0; {
		cn := &v.nodes[ch]
		if !cn.isVisible() {
			flushRun()
			v.hideSubtreeResources(ch)
			ch = v.nodes[ch].nextSibling
			continue
		}
		if (v.liveDraws > 0 || v.liveRtAnchors > 0) && cn.dirty&nodeDirtyBuild != 0 && cn.coldLayout != 0 && v.coldLayouts[cn.coldLayout].hookIdx != 0 {
			v.pruneDroppedDrawAndAnchor(ch)
		}
		chNeedsLayer := v.nodeNeedsLayer(cn)
		chHasDraw := v.nodeHasDraw(cn)
		if !chNeedsLayer && cn.kind != nodeText && !chHasDraw && cn.firstChild == 0 {
			if runHead == 0 && cn.chunk != 0 && cn.dirty&(nodeDirtyBuild|nodeDirtyLayout|nodeDirtyCommit) == 0 {
				if memo, ok := v.chunkMemos[ch]; ok && memo.count > 0 &&
					memo.layer == effLayer && memo.ox == ox && memo.oy == oy && memo.zOrder == cn.zOrder {
					if nextCh, skipped := v.trySkipCleanRun(ch, effLayer, memo); skipped {
						ch = nextCh
						continue
					}
				}
			}
			v.cleanupUnlayered(ch)
			if runHead == 0 || cn.scope != runScope || cn.zOrder != runZ {
				flushRun()
				runHead = ch
				runScope = cn.scope
				runZ = cn.zOrder
				runCount = 0
			} else if cn.chunk != 0 {
				sc.FreeChunk(cn.chunk)
				cn.chunk = 0
				delete(v.chunkMemos, ch)
			}
			v.appendNodePrimitives(ch, effLayer, ox+cn.rect[0], oy+cn.rect[1], false)
			if clIdx := cn.coldLayout; clIdx != 0 {
				cl := &v.coldLayouts[clIdx]
				if cl.hookIdx != 0 || cl.scrollIdx != 0 {
					v.syncNodeHitRegion(ch, effLayer, ox+cn.rect[0], oy+cn.rect[1], cn.rect[2], cn.rect[3], cn.zOrder)
				}
			}
			cn.dirty = 0
			runLast = ch
			runCount++
			ch = cn.nextSibling
		} else {
			flushRun()
			if !chNeedsLayer && cn.kind != nodeText && !chHasDraw && cn.firstChild != 0 {
				prevMemo, hasMemo := v.chunkMemos[ch]
				if cn.dirty&(nodeDirtyBuild|nodeDirtyLayout|nodeDirtyCommit|nodeDirtySubtreeCommit) == 0 {
					if hasMemo && prevMemo.count == 0 && prevMemo.zOrder != hiddenMemoZ && prevMemo.layer == effLayer && prevMemo.ox == ox && prevMemo.oy == oy {
						ch = cn.nextSibling
						continue
					}
				}
				if hasMemo && prevMemo.zOrder == hiddenMemoZ {
					v.restoreUnhiddenResources(ch)
				}
				v.cleanupUnlayered(ch)
				if cn.hasVisualPaint() {
					memo, ok := v.chunkMemos[ch]
					if cn.dirty&(nodeDirtyBuild|nodeDirtyLayout|nodeDirtyCommit) != 0 || !ok || memo.count != 0 ||
						memo.layer != effLayer || memo.ox != ox || memo.oy != oy || memo.zOrder != cn.zOrder {
						v.primBuf = v.primBuf[:0]
						v.appendNodePrimitives(ch, effLayer, ox+cn.rect[0], oy+cn.rect[1], false)
						v.syncSingleChunk(ch, effLayer, cn.zOrder)
					}
				} else if cn.chunk != 0 {
					sc.FreeChunk(cn.chunk)
					cn.chunk = 0
				}
				if clIdx := v.nodes[ch].coldLayout; clIdx != 0 {
					cl := &v.coldLayouts[clIdx]
					if cl.hookIdx != 0 || cl.scrollIdx != 0 {
						v.syncNodeHitRegion(ch, effLayer, ox+cn.rect[0], oy+cn.rect[1], v.nodes[ch].rect[2], v.nodes[ch].rect[3], cn.zOrder)
					}
				}
				childSctx := sctx
				if childSctx.scrollNode != 0 && !childSctx.invalid {
					if v.nodeInvalidatesScrollWindow(&v.nodes[ch]) {
						childSctx.invalid = true
					} else {
						childSctx.relY += v.nodes[ch].rect[1]
					}
				}
				v.commitChildList(ch, effLayer, ox+cn.rect[0], oy+cn.rect[1], childSctx)
				v.nodes[ch].dirty = 0
				v.chunkMemos[ch] = chunkCommitMemo{layer: effLayer, zOrder: cn.zOrder, ox: ox, oy: oy}
			} else {
				v.commitSubtree(ch, effLayer, ox, oy, sctx)
			}
			ch = v.nodes[ch].nextSibling
		}
	}
	flushRun()
}

func (n *hotNode) hasVisualPaint() bool {
	return n.flags&nodeFlagHasBg != 0 || n.coldPaint != 0
}

func (v *View) nodeNeedsLayer(n *hotNode) bool {
	if n.layoutFlags&layoutFlagScroll != 0 {
		return true
	}
	if n.coldLayout != 0 {
		cl := &v.coldLayouts[n.coldLayout]
		if cl.stickyIdx != 0 && v.coldStickies[cl.stickyIdx].flags&stickyActive != 0 {
			return true
		}
		if cl.hookIdx != 0 {
			hk := &v.nodeHooks[cl.hookIdx]
			if hk.interactIdx != 0 && v.interacts[hk.interactIdx].hasPortal {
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
		cl := &v.coldLayers[n.coldLayer]
		if cl.opacity < 1 || cl.clip != ClipNone || cl.isolate || cl.has3D ||
			cl.tx.handle != 0 || cl.tx.val != 0 ||
			cl.ty.handle != 0 || cl.ty.val != 0 ||
			cl.sx.handle != 0 || !almostEqual32(cl.sx.val, 1) ||
			cl.sy.handle != 0 || !almostEqual32(cl.sy.val, 1) ||
			cl.rot.handle != 0 || cl.rot.val != 0 ||
			cl.op.handle != 0 || !almostEqual32(cl.op.val, 1) {
			return true
		}
	}
	if n.coldPaint != 0 && v.coldPaints[n.coldPaint].blurIdx != 0 {
		bl := v.coldBlurs[v.coldPaints[n.coldPaint].blurIdx].blur
		if bl.Radius > 0 {
			return true
		}
	}
	return false
}

func (v *View) syncSingleChunk(owner NodeID, layer scene.LayerID, zOrder int32) {
	sc := v.surf.Scene()
	n := &v.nodes[owner]
	if len(v.primBuf) == 0 {
		if n.chunk != 0 {
			sc.FreeChunk(n.chunk)
			n.chunk = 0
		}
		return
	}
	if n.chunk == 0 {
		n.chunk = sc.AllocChunk(layer, zOrder, v.primBuf)
		return
	}
	sc.SetChunkLayer(n.chunk, layer, zOrder)
	sc.UpdateChunk(n.chunk, v.primBuf)
}

func colorResActive(res *colorBindingRes) bool {
	return res.param != 0 || res.bind != 0 || res.link != 0 || res.ownTok != 0 ||
		res.mixTok != 0 || res.baseTokSlot != 0 || res.mixTokSlot != 0 ||
		res.scSlot != 0 || res.opSlot != 0 || res.scalar != 0 || res.opSc != 0
}

func (v *View) slotStateColor(slot uint32) *State[Color] {
	if slot == 0 || int(slot) >= len(v.sharedTokens) || !v.sharedTokens[slot].alive {
		return nil
	}
	return v.sharedTokens[slot].state
}

func (v *View) slotStateScalar(slot uint32) *State[float32] {
	if slot == 0 || int(slot) >= len(v.sharedScalars) || !v.sharedScalars[slot].alive {
		return nil
	}
	return v.sharedScalars[slot].state
}

func (v *View) materializeColorSlot(slot *uint32, col Color, allowBuild bool) (param scene.ParamID, literalRGBA uint32, isLiteral bool) {
	if col.handle == 0 {
		if *slot == 0 {
			return 0, col.PackRGBA8(), true
		}
		res := &v.colorBinds[*slot]
		if allowBuild && colorResActive(res) {
			v.freeColorBind(slot)
		} else if !allowBuild && res.param != 0 {
			return res.param, 0, !res.isInterned && !res.isSharedParam
		}
		return 0, col.PackRGBA8(), true
	}
	if !allowBuild {
		if *slot != 0 && v.colorBinds[*slot].param != 0 {
			return v.colorBinds[*slot].param, 0, false
		}
		return 0, col.PackRGBA8(), true
	}
	res := v.allocColorBind(slot)
	p, lit, isLit := v.materializeColor(res, col, true)
	if !colorResActive(res) {
		v.freeColorBind(slot)
	}
	return p, lit, isLit
}

func (v *View) appendOuterShadowPrimitive(cs *coldShadow, radii [4]float32, layer scene.LayerID, x, y, w, h float32, wasBuilt bool) {
	if cs == nil || !(cs.shadow.Blur > 0) || cs.shadow.Inset {
		return
	}
	sp, spRGBA, isLit := v.materializeColorSlot(&cs.colorRes, cs.shadow.Color, wasBuilt)
	if !isLit && sp == 0 {
		spRGBA = cs.shadow.Color.PackRGBA8()
		isLit = true
	}
	if sp == 0 && spRGBA == 0 {
		return
	}
	pr := scene.ShadowPrimitive(
		layer,
		x+cs.shadow.OffsetX, y+cs.shadow.OffsetY, w, h,
		radii, cs.shadow.Blur, cs.shadow.Spread, sp,
	)
	if sp == 0 {
		pr = pr.WithInlineColor(spRGBA)
	}
	v.primBuf = append(v.primBuf, pr)
}

func (v *View) appendNodePrimitives(id NodeID, layer scene.LayerID, x, y float32, skipOuterShadow bool) {
	n := &v.nodes[id]
	sx, sy, sw, sh := v.snapRectDIP(x, y, n.rect[2], n.rect[3])
	v.appendNodePrimitivesBox(id, layer, sx, sy, sw, sh, skipOuterShadow)
}

func (v *View) appendNodePrimitivesBox(id NodeID, layer scene.LayerID, x, y, w, h float32, skipOuterShadow bool) {
	n := &v.nodes[id]
	if w <= 0 || h <= 0 {
		return
	}
	if !n.hasVisualPaint() {
		return
	}
	var cp *coldPaint
	var cs *coldShadow
	var cb *coldBorder
	var bl *Blur
	if n.coldPaint != 0 {
		cp = &v.coldPaints[n.coldPaint]
		if cp.shadowIdx != 0 {
			cs = &v.coldShadows[cp.shadowIdx]
		}
		if cp.borderIdx != 0 {
			cb = &v.coldBorders[cp.borderIdx]
		}
		if cp.blurIdx != 0 {
			bl = &v.coldBlurs[cp.blurIdx].blur
		}
	}

	wasBuilt := n.dirty&nodeDirtyBuild != 0
	radii := v.nodeRadii(n)
	squircle := cp != nil && cp.flags&paintFlagSquircle != 0

	// Clean up shadow resources only when shadow is genuinely absent (NOT when shadow is Inset).
	if cs != nil && !(cs.shadow.Blur > 0) && cs.colorRes != 0 {
		v.freeColorBind(&cs.colorRes)
	}

	// 1. Outer shadow (drawn before backdrop blur and fill, unless already placed outside clip layer).
	if !skipOuterShadow && cs != nil && cs.shadow.Blur > 0 && !cs.shadow.Inset {
		v.appendOuterShadowPrimitive(cs, radii, layer, x, y, w, h, wasBuilt)
	}

	// 2. Backdrop blur primitive (samples scene behind this node before its translucent Bg + crisp Border draw on top).
	if bl != nil && bl.Radius > 0 && bl.Backdrop {
		var blurFlags scene.PrimitiveFlags
		if squircle {
			blurFlags |= scene.PrimFlagSquircle
		}
		if bl.Progressive {
			v.primBuf = append(v.primBuf, scene.ProgressiveBackdropBlurPrimitive(
				layer, x, y, w, h, radii, bl.Radius, bl.DirX, bl.DirY, bl.StartFrac, blurFlags,
			))
		} else {
			pr := scene.BackdropBlurPrimitive(
				layer, x, y, w, h, radii, bl.Radius,
			)
			pr.Flags |= blurFlags
			v.primBuf = append(v.primBuf, pr)
		}
	}

	// 3. Background + Border.
	hasBg := n.flags&nodeFlagHasBg != 0 && (n.bgRGBA != 0 || (cp != nil && cp.bgHandle != 0))
	hasBorder := cb != nil && cb.border.active()

	if !hasBg && cp != nil && cp.bgRes != 0 {
		v.freeColorBind(&cp.bgRes)
	}
	if !hasBorder && cb != nil {
		if cb.colorRes != 0 {
			v.freeColorBind(&cb.colorRes)
		}
		if cb.internedParam != 0 {
			v.surf.Scene().Params().ReleaseColor(cb.internedParam)
			cb.internedParam = 0
		}
	}

	if hasBg || hasBorder {
		var fillParam scene.ParamID
		var fillLitRGBA uint32
		if hasBg {
			if cp != nil && cp.bgHandle != 0 {
				fillParam, fillLitRGBA, _ = v.materializeColorSlot(&cp.bgRes, Color{handle: cp.bgHandle}, wasBuilt)
				if fillParam == 0 && fillLitRGBA == 0 {
					fillLitRGBA = n.bgRGBA
				}
			} else {
				fillLitRGBA = n.bgRGBA
				if cp != nil && cp.bgRes != 0 {
					if wasBuilt {
						v.freeColorBind(&cp.bgRes)
					} else if v.colorBinds[cp.bgRes].param != 0 {
						fillParam = v.colorBinds[cp.bgRes].param
					}
				}
			}
		}

		var borderParam scene.ParamID
		if hasBorder {
			if cb.border.Color.handle == 0 {
				if wasBuilt && cb.colorRes != 0 {
					v.freeColorBind(&cb.colorRes)
				}
				if wasBuilt || cb.internedParam == 0 {
					nextP, _ := v.surf.Scene().Params().InternColor(cb.border.Color.Premul())
					if prevP := cb.internedParam; prevP != 0 {
						v.surf.Scene().Params().ReleaseColor(prevP)
					}
					cb.internedParam = nextP
				}
				borderParam = cb.internedParam
			} else {
				if cb.internedParam != 0 {
					v.surf.Scene().Params().ReleaseColor(cb.internedParam)
					cb.internedParam = 0
				}
				bp, _, okLit := v.materializeColorSlot(&cb.colorRes, cb.border.Color, wasBuilt)
				if bp == 0 && okLit {
					bp, _ = v.surf.Scene().Params().InternColor(cb.border.Color.Premul())
					if bp != 0 {
						res := v.allocColorBind(&cb.colorRes)
						res.param = bp
						res.isInterned = true
					}
				}
				borderParam = bp
			}
		}

		if hasBorder && cb.border.Sides != [4]float32{} {
			var flags scene.PrimitiveFlags
			if squircle {
				flags |= scene.PrimFlagSquircle
			}
			pr := scene.PerSideBorderRectPrimitive(
				layer, x, y, w, h, radii, cb.border.Sides, fillParam, borderParam, flags,
			)
			if fillParam == 0 {
				pr = pr.WithInlineColor(fillLitRGBA)
			}
			v.primBuf = append(v.primBuf, pr)
		} else if hasBorder && cb.border.Style != 0 {
			var flags scene.PrimitiveFlags
			if squircle {
				flags |= scene.PrimFlagSquircle
			}
			pr := scene.StyledBorderRectPrimitive(
				layer, x, y, w, h, radii, cb.border.Style,
				cb.border.Width, cb.border.DashPeriod, cb.border.DashLen, cb.border.DashPhase,
				fillParam, borderParam, flags,
			)
			if fillParam == 0 {
				pr = pr.WithInlineColor(fillLitRGBA)
			}
			v.primBuf = append(v.primBuf, pr)
		} else if squircle {
			var bw float32
			if hasBorder {
				bw = cb.border.Width
			}
			if fillParam != 0 || borderParam != 0 || fillLitRGBA != 0 {
				pr := scene.SquircleRectPrimitive(
					layer, x, y, w, h, radii, bw, fillParam, borderParam,
				)
				if fillParam == 0 {
					pr = pr.WithInlineColor(fillLitRGBA)
				}
				v.primBuf = append(v.primBuf, pr)
			}
		} else if fillParam != 0 || borderParam != 0 {
			var bw float32
			if hasBorder {
				bw = cb.border.Width
			}
			if fillParam == 0 && fillLitRGBA != 0 {
				v.primBuf = append(v.primBuf, scene.InlineRectPrimitiveBorder(
					layer, x, y, w, h, radii, bw, fillLitRGBA, borderParam,
				))
			} else {
				v.primBuf = append(v.primBuf, scene.RectPrimitive(
					layer, x, y, w, h, radii, bw, fillParam, borderParam,
				))
			}
		} else if fillLitRGBA != 0 {
			v.primBuf = append(v.primBuf, scene.InlineRectPrimitive(
				layer, x, y, w, h, radii, 0, fillLitRGBA,
			))
		}
	}

	// 4. Inset shadow (drawn after fill).
	if cs != nil && cs.shadow.Blur > 0 && cs.shadow.Inset {
		sp, spRGBA, isLit := v.materializeColorSlot(&cs.colorRes, cs.shadow.Color, wasBuilt)
		if !isLit && sp == 0 {
			spRGBA = cs.shadow.Color.PackRGBA8()
			isLit = true
		}
		if sp != 0 || spRGBA != 0 {
			pr := scene.InsetShadowPrimitive(
				layer, x, y, w, h, radii,
				cs.shadow.Blur, cs.shadow.Spread, cs.shadow.OffsetX, cs.shadow.OffsetY,
				sp, 0,
			)
			if sp == 0 {
				pr = pr.WithInlineColor(spRGBA)
			}
			v.primBuf = append(v.primBuf, pr)
		}
	}
}

func (v *View) resolveFloatBinding(f Float) (st *State[float32], trk motion.TrackID, linkKind floatExprKind, linkA, linkB float32, okLink bool) {
	if f.handle == 0 {
		return nil, motion.TrackID{}, 0, 0, 0, false
	}
	fe, ok := v.ctx.floatExprAt(f.handle)
	if !ok {
		return nil, motion.TrackID{}, 0, 0, 0, false
	}
	switch fe.kind {
	case floatExprState:
		return fe.state, motion.TrackID{}, 0, 0, 0, false
	case floatExprTrack:
		return nil, fe.track, 0, 0, 0, false
	case floatExprLerp:
		return fe.tSt, fe.tTrk, fe.tKind, fe.a, fe.b, true
	}
	return nil, motion.TrackID{}, 0, 0, 0, false
}

// materializeColor realizes reactive Color into a retained ParamID + binding.ColorBindingID
// when col.handle != 0, reusing existing bindings whenever structural signature matches.
func (v *View) materializeColor(res *colorBindingRes, col Color, allowBuild bool) (param scene.ParamID, literalRGBA uint32, isLiteral bool) {
	if col.handle == 0 {
		if allowBuild && colorResActive(res) {
			v.freeColorRes(res)
		} else if !allowBuild && res.param != 0 {
			return res.param, 0, !res.isInterned && !res.isSharedParam
		}
		return 0, col.PackRGBA8(), true
	}
	if !allowBuild {
		if res.param != 0 {
			return res.param, 0, false
		}
		return 0, col.PackRGBA8(), true
	}
	expr, ok := v.ctx.colorExprAt(col.handle)
	if !ok {
		return 0, col.PackRGBA8(), true
	}

	sc := v.surf.Scene()
	tbl := v.surf.Bindings()

	if expr.kind == colorExprState {
		if expr.baseState == nil {
			return 0, col.PackRGBA8(), true
		}
		if res.param != 0 && res.isSharedParam && v.slotStateColor(res.baseTokSlot) == expr.baseState && res.sig.kind == colorExprState {
			return res.param, 0, false
		}
		v.freeColorRes(res)
		tokSlot, _, p := v.acquireStateColorSlot(expr.baseState)
		if p == 0 {
			v.releaseStateColorSlot(tokSlot)
			return 0, col.PackRGBA8(), true
		}
		*res = colorBindingRes{
			param:         p,
			baseTokSlot:   tokSlot,
			isSharedParam: true,
			sig:           colorSig{kind: colorExprState},
		}
		return p, 0, false
	}

	// Unified reactive Mix / Alpha / MixAlpha binding via ColorBindingSpec.
	hasMix := expr.kind == colorExprMix || expr.kind == colorExprMixAlpha
	mixSt, mixMot, _, _, _, _ := v.resolveFloatBinding(expr.mixFloat)
	opSt, opMot, opLinkKind, opLinkA, opLinkB, hasOpLink := v.resolveFloatBinding(expr.alphaFloat)

	mixVal := clamp01(expr.mixFloat.val)
	alphaVal := clamp01(expr.alphaFloat.val)
	wantAlphaScalar := expr.hasAlpha && !hasOpLink && opSt == nil && !opMot.IsValid() && alphaVal != 1
	litHash := hashColorPair(expr.baseLit, expr.mixLit)

	// Reuse existing ColorBindingID in place when expression shape matches!
	canReuseInPlace := res.param != 0 && !res.isSharedParam && !res.isInterned && res.bind != 0 &&
		res.sig.kind == expr.kind &&
		v.slotStateColor(res.baseTokSlot) == expr.baseState &&
		v.slotStateColor(res.mixTokSlot) == expr.mixState &&
		v.slotStateScalar(res.scSlot) == mixSt &&
		v.slotStateScalar(res.opSlot) == opSt &&
		res.sig.space == expr.space &&
		res.sig.hasMix == hasMix &&
		res.sig.mixMot == mixMot &&
		res.sig.opMotion == opMot &&
		res.sig.linkKind == opLinkKind &&
		res.sig.litHash == litHash &&
		(!hasOpLink || (res.sig.linkA == opLinkA && res.sig.linkB == opLinkB))

	if canReuseInPlace {
		if hasMix && mixSt == nil && !mixMot.IsValid() && res.scalar != 0 {
			tbl.SetScalar(res.scalar, mixVal)
		}
		if wantAlphaScalar && res.opSc != 0 {
			tbl.SetScalar(res.opSc, alphaVal)
		} else if !wantAlphaScalar && expr.hasAlpha && !hasOpLink && opSt == nil && !opMot.IsValid() && res.opSc != 0 {
			tbl.SetScalar(res.opSc, 1)
		}
		return res.param, 0, false
	}

	v.freeColorRes(res)

	var baseTokSlot, mixTokSlot uint32
	var baseTok, mixTok binding.TokenID
	if expr.baseState != nil {
		baseTokSlot, baseTok, _ = v.acquireStateColorSlot(expr.baseState)
	}
	if hasMix && expr.mixState != nil {
		mixTokSlot, mixTok, _ = v.acquireStateColorSlot(expr.mixState)
	}
	var scSlot, opSlot uint32
	var mixScID, opScID binding.ScalarID
	if hasMix {
		if mixSt != nil {
			scSlot, mixScID = v.acquireStateScalarSlot(mixSt)
		} else if !mixMot.IsValid() {
			mixScID = tbl.AddScalar(mixVal)
		}
	}
	if opSt != nil && !hasOpLink {
		opSlot, opScID = v.acquireStateScalarSlot(opSt)
	} else if wantAlphaScalar {
		opScID = tbl.AddScalar(alphaVal)
	}

	p, okAlloc := sc.Params().Alloc(scene.ParamEntry{Color: col.Premul()})
	if !okAlloc {
		v.releaseStateColorSlot(baseTokSlot)
		v.releaseStateColorSlot(mixTokSlot)
		if scSlot != 0 {
			v.releaseStateScalarSlot(scSlot)
		} else if mixScID != 0 {
			tbl.FreeScalar(nil, mixScID)
		}
		if opSlot != 0 {
			v.releaseStateScalarSlot(opSlot)
		} else if opScID != 0 {
			tbl.FreeScalar(nil, opScID)
		}
		return 0, col.PackRGBA8(), true
	}

	spec := binding.ColorBindingSpec{
		Target:        p,
		Base:          baseTok,
		BaseColor:     expr.baseLit,
		MixTarget:     mixTok,
		MixColor:      expr.mixLit,
		HasMixColor:   hasMix && mixTok == 0,
		Mix:           expr.space,
		MixScalar:     mixScID,
		MixMotion:     mixMot,
		OpacityScalar: opScID,
		OpacityMotion: opMot,
	}
	bind := tbl.AddColorBinding(spec)

	var lk binding.LinkID
	if hasOpLink {
		ls := binding.LinkSpec{
			TargetKind: binding.LinkParamAlpha,
			ColorBind:  bind,
			InMin:      0,
			InMax:      1,
			OutMin:     opLinkA,
			OutMax:     opLinkB,
			Clamp:      true,
		}
		if opLinkKind == floatExprState && opSt != nil {
			opSlot, ls.Scalar = v.acquireStateScalarSlot(opSt)
		} else if opLinkKind == floatExprTrack && opMot.IsValid() {
			ls.Motion = opMot
		}
		if ls.Scalar != 0 || ls.Motion.IsValid() {
			lk = tbl.AddLink(ls)
		}
	}

	*res = colorBindingRes{
		param:       p,
		bind:        bind,
		link:        lk,
		baseTokSlot: baseTokSlot,
		mixTokSlot:  mixTokSlot,
		scalar:      mixScID,
		scSlot:      scSlot,
		opSc:        opScID,
		opSlot:      opSlot,
		sig: colorSig{
			kind:     expr.kind,
			baseTok:  baseTok,
			mixTok:   mixTok,
			litHash:  litHash,
			space:    expr.space,
			scalar:   mixScID,
			opScalar: opScID,
			opMotion: opMot,
			mixMot:   mixMot,
			hasMix:   hasMix,
			linkKind: opLinkKind,
			linkA:    opLinkA,
			linkB:    opLinkB,
		},
	}
	return p, 0, false
}

func (v *View) syncNodeLayer(id NodeID, parentLayer scene.LayerID, x, y float32, splitOuterShadowClip bool) (sx, sy, sw, sh float32, clipFlags scene.LayerFlags) {
	sc := v.surf.Scene()
	tbl := v.surf.Bindings()
	n := &v.nodes[id]
	sx, sy, sw, sh = v.snapRectDIP(x, y, n.rect[2], n.rect[3])
	hasSticky := n.coldLayout != 0 && v.coldLayouts[n.coldLayout].stickyIdx != 0 && v.coldStickies[v.coldLayouts[n.coldLayout].stickyIdx].flags&stickyActive != 0
	layerZ := n.zOrder
	if hasSticky && layerZ == 0 {
		layerZ = 1
	}
	if v.isPortalNode(id) {
		parentLayer = 0
		layerZ = v.portalEffectiveZ(id)
	}

	flags := scene.LayerVisible | scene.LayerSnapOnSettle
	radii := v.nodeRadii(n)
	if n.coldPaint != 0 && v.coldPaints[n.coldPaint].flags&paintFlagSquircle != 0 {
		flags |= scene.LayerClipSquircle
	}
	var cl *coldLayer
	if n.coldLayer != 0 {
		cl = &v.coldLayers[n.coldLayer]
		switch cl.clip {
		case ClipRect:
			flags |= scene.LayerClipRect
		case ClipRounded:
			flags |= scene.LayerClipRounded
		case ClipSquircle:
			flags |= scene.LayerClipRounded | scene.LayerClipSquircle
		}
		if cl.isolate {
			flags |= scene.LayerIsolate
		}
	}
	if (n.layoutFlags&layoutFlagScroll != 0 || v.nodeHasAnchor(n)) && flags&(scene.LayerClipRect|scene.LayerClipRounded) == 0 {
		if radii != ([4]float32{}) {
			flags |= scene.LayerClipRounded
		} else {
			flags |= scene.LayerClipRect
		}
	}
	const layerClipMask = scene.LayerClipRect | scene.LayerClipRounded | scene.LayerClipSquircle
	clipFlags = flags & layerClipMask
	hasClip := !splitOuterShadowClip && clipFlags != 0
	if splitOuterShadowClip {
		flags &^= layerClipMask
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

	baseX := sx + txVal
	baseY := sy + tyVal
	var origX, origY float32
	if cl != nil {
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
	if cl != nil {
		desc.Blend = cl.blend
	}
	if n.coldPaint != 0 && v.coldPaints[n.coldPaint].blurIdx != 0 {
		bl := v.coldBlurs[v.coldPaints[n.coldPaint].blurIdx].blur
		if !bl.Backdrop {
			desc.BlurRadius = bl.Radius
		}
	}

	hasBindings := tbl != nil && cl != nil && v.coldLayerHasBindings(cl)
	hasStickyBind := hasSticky && v.coldStickies[v.coldLayouts[n.coldLayout].stickyIdx].layerBind != 0
	if n.layer == 0 {
		n.layer, _ = sc.Layers().Alloc(desc)
	} else if (hasBindings && cl.layerBind != 0) || hasStickyBind {
		// Preserve live/settled LayerBinding Transform, Opacity, Clip, and LayerInMotion;
		// update only structural/non-binding layer attributes in place.
		if cur, ok := sc.Layers().Get(n.layer); ok {
			motionBit := cur.Flags & scene.LayerInMotion
			cur.Parent = parentLayer
			cur.ZOrder = layerZ
			cur.Blend = desc.Blend
			cur.BlurRadius = desc.BlurRadius
			cur.Flags = flags | motionBit
			if cur.Transform == (scene.Transform2D{}) {
				cur.Flags |= scene.LayerExplicitTransform
			}
			sc.Layers().Set(n.layer, cur)
		}
	} else {
		sc.Layers().Set(n.layer, desc)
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

	if n.dirty&nodeDirtyBuild == 0 && cl.layerBind != 0 {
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
	sig := layerBindSig{
		tx: spec.TranslateX, ty: spec.TranslateY,
		sx: spec.ScaleX, sy: spec.ScaleY,
		rot: spec.Rotation, op: spec.Opacity,
		hasLinks: hasLinks,
	}
	if cl.layerBind != 0 && cl.lastSig == sig && !hasLinks {
		tbl.SetLayerBinding(cl.layerBind, spec)
		return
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
	return ok && (fe.kind == floatExprState || fe.kind == floatExprLerp)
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

func (v *View) syncTextNode(id NodeID, layer scene.LayerID, ox, oy float32, sctx commitScrollCtx) {
	n := &v.nodes[id]
	if n.coldText == 0 {
		return
	}
	var insets Edge
	if n.coldLayout != 0 || n.coldPaint != 0 {
		insets = v.nodeContentInsets(id, v.effectiveDir(id) == DirRTL)
		ox += insets.Left
		oy += insets.Top
	}
	sc := v.commitScale()
	ox = snapEdgeDIP(ox, sc)
	oy = snapEdgeDIP(oy, sc)
	ct := &v.coldTexts[n.coldText]
	ct.scrollAnc = sctx.scrollNode
	ct.scrollRelY = sctx.relY + n.rect[1] + insets.Top
	ct.scrollInvalid = sctx.invalid
	fgParam, fgLit, _ := v.materializeColorSlot(&ct.colorRes, ct.color, n.dirty&nodeDirtyBuild != 0)
	maxW := ct.lastMaxW
	if maxW <= 0 {
		maxW = max(n.rect[2]-insets.Left-insets.Right, 0)
	}
	if ct.block == nil {
		params := v.textParamsFor(id, ct, maxW)
		spec := engine.TextBlockSpec{
			Layer:      layer,
			ZOrder:     n.zOrder,
			OriginX:    ox,
			OriginY:    oy,
			FgParam:    fgParam,
			InlineRGBA: fgLit,
			Params:     params,
			JoinedRuns: true,
		}
		if fgParam != 0 {
			spec.InlineRGBA = 0
		}
		ct.block = engine.NewTextBlock(v.surf, spec)
		ct.lastFgParam = fgParam
		ct.lastInlineRGBA = fgLit
		ct.lastMaxW = maxW
		ct.dirty = false
	} else {
		ct.block.SetLayer(layer)
		ct.block.SetZOrder(n.zOrder)
		ct.block.SetOrigin(ox, oy)
		if fgParam != 0 {
			ct.block.SetColor(fgParam, 0)
		} else {
			ct.block.SetColor(0, fgLit)
		}
		ct.lastFgParam = fgParam
		ct.lastInlineRGBA = fgLit
		params := v.textParamsFor(id, ct, maxW)
		if ct.dirty || ct.block.Layout() == nil || ct.lastMaxW != maxW || ct.block.Layout().Params != params {
			ct.lastMaxW = maxW
			ct.block.SetParams(params)
			ct.dirty = false
		}
	}
	v.updateTextVisibleWindow(n.coldText, ct, false)
	ct.block.Sync()
}

func (v *View) nodeInvalidatesScrollWindow(n *hotNode) bool {
	if n.coldLayer != 0 {
		cl := &v.coldLayers[n.coldLayer]
		if cl.has3D ||
			cl.tx.handle != 0 || cl.tx.val != 0 ||
			cl.ty.handle != 0 || cl.ty.val != 0 ||
			cl.sx.handle != 0 || !almostEqual32(cl.sx.val, 1) ||
			cl.sy.handle != 0 || !almostEqual32(cl.sy.val, 1) ||
			cl.rot.handle != 0 || cl.rot.val != 0 {
			return true
		}
	}
	if n.coldLayout != 0 && v.coldLayouts[n.coldLayout].stickyIdx != 0 &&
		v.coldStickies[v.coldLayouts[n.coldLayout].stickyIdx].flags&stickyActive != 0 {
		return true
	}
	return false
}

func (v *View) resolveScrollCtxForContainer(id NodeID) commitScrollCtx {
	var relY float32
	invalid := false
	cur := id
	for cur != 0 && int(cur) < len(v.nodes) {
		n := &v.nodes[cur]
		if v.isPortalNode(cur) {
			return commitScrollCtx{}
		}
		if n.layoutFlags&layoutFlagScroll != 0 && n.coldLayout != 0 && v.coldLayouts[n.coldLayout].scrollIdx != 0 {
			return commitScrollCtx{
				scrollNode: cur,
				vpH:        n.rect[3],
				relY:       relY,
				invalid:    invalid,
			}
		}
		if v.nodeInvalidatesScrollWindow(n) {
			invalid = true
		}
		relY += n.rect[1]
		cur = n.parent
	}
	return commitScrollCtx{}
}

func (v *View) addWindowedText(idx uint32) {
	if idx == 0 || int(idx) >= len(v.coldTexts) || v.coldTexts[idx].inWindowList {
		return
	}
	v.coldTexts[idx].inWindowList = true
	v.windowedTexts = append(v.windowedTexts, idx)
}

func (v *View) removeWindowedText(idx uint32) {
	if idx == 0 || int(idx) >= len(v.coldTexts) || !v.coldTexts[idx].inWindowList {
		return
	}
	v.coldTexts[idx].inWindowList = false
	for i, w := range v.windowedTexts {
		if w == idx {
			last := len(v.windowedTexts) - 1
			v.windowedTexts[i] = v.windowedTexts[last]
			v.windowedTexts = v.windowedTexts[:last]
			return
		}
	}
}

func (v *View) syncWindowedTexts(syncBlock bool) {
	for i := 0; i < len(v.windowedTexts); {
		idx := v.windowedTexts[i]
		if int(idx) >= len(v.coldTexts) {
			last := len(v.windowedTexts) - 1
			v.windowedTexts[i] = v.windowedTexts[last]
			v.windowedTexts = v.windowedTexts[:last]
			continue
		}
		ct := &v.coldTexts[idx]
		if ct.node == 0 || int(ct.node) >= len(v.nodes) || !v.nodes[ct.node].isAlive() || v.nodes[ct.node].coldText != idx || ct.block == nil {
			ct.winActive = false
			ct.inWindowList = false
			last := len(v.windowedTexts) - 1
			v.windowedTexts[i] = v.windowedTexts[last]
			v.windowedTexts = v.windowedTexts[:last]
			continue
		}
		v.updateTextVisibleWindow(idx, ct, syncBlock)
		if len(v.windowedTexts) <= i || v.windowedTexts[i] != idx {
			continue
		}
		i++
	}
}

func (v *View) updateTextVisibleWindow(idx uint32, ct *coldText, syncBlock bool) {
	if ct == nil || ct.block == nil {
		return
	}
	disable := func() {
		if ct.winActive {
			ct.winActive = false
			ct.block.SetVisibleWindow(0, 0)
			if syncBlock {
				ct.block.Sync()
			}
		}
		if ct.inWindowList {
			v.removeWindowedText(idx)
		}
	}
	if ct.scrollAnc == 0 || ct.scrollInvalid || int(ct.scrollAnc) >= len(v.nodes) || !v.nodes[ct.scrollAnc].isAlive() {
		disable()
		return
	}
	vpH := v.nodes[ct.scrollAnc].rect[3]
	if vpH <= 0 {
		disable()
		return
	}
	l := ct.block.Layout()
	if l == nil || len(l.Lines) == 0 {
		disable()
		return
	}
	overscan := max(vpH*0.5, 256)
	if l.Height <= vpH+2*overscan {
		disable()
		return
	}

	v.addWindowedText(idx)
	_, sy := v.nodeScrollOffset(ct.scrollAnc)
	visY0 := sy - ct.scrollRelY
	visY1 := visY0 + vpH
	hyst := overscan * 0.25
	needUpdate := !ct.winActive ||
		(visY0 < ct.winY0+hyst && ct.winY0 > 0) ||
		(visY1 > ct.winY1-hyst && ct.winY1 < l.Height) ||
		ct.winY1 > l.Height+overscan
	if !needUpdate {
		return
	}

	wantY0 := max(visY0-overscan, 0)
	wantY1 := min(visY1+overscan, l.Height)
	if wantY1 <= wantY0 {
		wantY1 = wantY0 + 1
	}
	ct.winY0 = wantY0
	ct.winY1 = wantY1
	ct.winActive = true
	ct.block.SetVisibleWindow(wantY0, wantY1)
	if syncBlock {
		ct.block.Sync()
	}
}
