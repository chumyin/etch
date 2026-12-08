package ui

import (
	"github.com/ekesti/etch/gfx/scene"
	"github.com/ekesti/etch/rt/engine"
	"github.com/ekesti/etch/sys/input"
	"time"
)

type commitScrollCtx struct {
	scrollNode      NodeID
	vpW             float32
	vpH             float32
	relX            float32
	relY            float32
	invalid         bool
	hasZoomOrRotate bool
}

func (v *View) onAnimate(s *engine.Surface, now time.Duration) bool {
	if v == nil || v.detached.Load() {
		return false
	}
	v.frameNow = now
	if len(v.activeStateLookNodes) > 0 {
		v.reclaimSettledStateLooks()
	}
	reclaimedTrans := false
	if len(v.activeTransitionNodes) > 0 {
		reclaimedTrans = v.reclaimSettledTransitions()
	}
	scopeSpringsActive := v.stepScopeSprings(s)
	if len(v.deferredSubtrees) > 0 {
		v.syncDeferredSubtrees()
	}
	if len(v.flowContainers) > 0 {
		v.syncFlowWindows()
	}
	if len(v.windowedTexts) > 0 {
		v.syncWindowedTexts(true)
	}
	if len(v.deferredTexts) > 0 {
		v.syncDeferredTexts()
	}
	if len(v.scrollOffsetNodes) > 0 {
		v.dispatchScrollOffsetHooks()
	}
	v.syncPaintOrdersIfNeeded()
	return reclaimedTrans || scopeSpringsActive
}

func (v *View) stepScopeSprings(s *engine.Surface) bool {
	if len(v.scopeSpringScopes) == 0 || s == nil {
		return false
	}
	mot := s.Motion()
	if mot == nil {
		v.scopeSpringScopes = v.scopeSpringScopes[:0]
		return false
	}
	l1 := s.LockL1()
	defer s.UnlockL1(l1)

	write := 0
	anyActive := false
	for _, scID := range v.scopeSpringScopes {
		if scID == 0 || int(scID) >= v.scopes.len() || !v.scopes.at(int(scID)).alive {
			continue
		}
		ss := v.scopes.at(int(scID))
		scopeActive := false
		dirty := false
		for i := range ss.motions {
			ms := &ss.motions[i]
			if !ms.drivesScope || !ms.track.IsValid() {
				continue
			}
			if val, ok := mot.Value(ms.track); ok && !almostEqual32(val, ms.curVal) {
				dirty = true
			}
			if mot.IsActive(ms.track) {
				scopeActive = true
				anyActive = true
			}
		}
		if dirty {
			s.MarkScopeDirty(uint32(scID))
		}
		if scopeActive {
			v.scopeSpringScopes[write] = scID
			write++
		}
	}
	v.scopeSpringScopes = v.scopeSpringScopes[:write]
	return anyActive
}

func (v *View) onCommit(s *engine.Surface, dirty input.DirtyScope) {
	if v == nil || v.detached.Load() || s == nil || s.Scene() == nil {
		return
	}
	v.goMotionFrameSeq++
	v.subCommitNodes = 0
	v.subTextShapesCold = 0
	v.subTextShapeNS = 0
	v.enterFramePass()
	defer func() {
		if s.ProbeEnabled() {
			s.AddCommitSubCounters(v.subCommitNodes, v.subTextShapesCold, v.subTextShapeNS)
		}
		v.exitFramePass()
	}()
	v.drainAsyncDrawRequests()
	if len(v.activeStateLookNodes) > 0 {
		v.reclaimSettledStateLooks()
	}
	if len(v.activeTransitionNodes) > 0 {
		v.reclaimSettledTransitions()
	}
	// Flush direct State[Color] token and State[float32] scalar queues right before
	// binding.Table.Flush runs in engine.Surface.
	v.flushTokenAndScalarQueues()

	if v.rootNode == 0 || !v.nodes.at(int(v.rootNode)).isAlive() {
		return
	}
	if v.dev != nil && v.dev.hasOverrides {
		v.applyDevCommitOverrides()
	}
	curScale := v.commitScale()
	scaleChanged := v.lastCommitScale != curScale
	if scaleChanged {
		v.lastCommitScale = curScale
		v.fullLayoutNeeded = true
	}
	if v.liveDraws > 0 && (scaleChanged || (dirty&input.DirtyPaint != 0 && v.atlasRepackEpoch() != v.lastDrawRepackEpoch)) {
		v.invalidateDrawNodes()
	}
	if v.liveRtAnchors > 0 && scaleChanged {
		v.invalidateAnchorNodes()
	}

	// If only GPU motion updated cleanly and anchored overlays exist, re-resolve
	// anchor positions before checking the early-out clean gate so moving anchors commit locally.
	if dirty&(input.DirtyTree|input.DirtyLayout) == 0 && !scaleChanged &&
		dirty&input.DirtyMotion != 0 && len(v.coldAnchors) > 1 {
		v.resolveAnchors(v.nodes.at(int(v.rootNode)).rect[2], v.nodes.at(int(v.rootNode)).rect[3])
	}

	// If only GPU param/motion/paint updated cleanly without structural/layout changes, skip arena walk.
	if dirty&(input.DirtyTree|input.DirtyLayout) == 0 && !scaleChanged &&
		v.nodes.at(int(v.rootNode)).dirty&(nodeDirtyBuild|nodeDirtyCommit|nodeDirtySubtreeCommit) == 0 {
		if v.liveRtAnchors > 0 && (dirty&input.DirtyMotion != 0 || (dirty&input.DirtyPaint != 0 && v.atlasRepackEpoch() != v.lastAnchorRepackEpoch)) {
			v.refreshAnchorsOnMotion()
		}
		if v.layoutHoverCount > 0 && dirty&input.DirtyMotion != 0 {
			if px, py, ok := s.LastPointerPos(); ok {
				v.refreshLayoutHover(px, py)
			} else if v.hasPointerPos {
				v.refreshLayoutHover(v.lastPointerX, v.lastPointerY)
			}
		}
		if v.imeActive && dirty&input.DirtyMotion != 0 {
			v.syncTextInput()
		}
		if v.dev != nil && dirty != 0 {
			v.syncDevOverlayIfActive(false)
		}
		v.flushFrameRequests()
		return
	}
	if !v.fullLayoutNeeded && v.scopeLocalDirty && len(v.rebuiltScopes) > 0 &&
		v.nodes.at(int(v.rootNode)).dirty&(nodeDirtyBuild|nodeDirtyLayout|nodeDirtyCommit) == 0 &&
		!v.dirtyCommitOverflow {
		if v.tryScopeLocalCommit() {
			v.rebuiltScopes = v.rebuiltScopes[:0]
			v.scopeLocalDirty = false
			v.fullLayoutNeeded = false
			v.dirtyCommitNodes = v.dirtyCommitNodes[:0]
			v.dirtyCommitOverflow = false
			v.finishCommitFrame(dirty)
			return
		}
	}
	if !v.fullLayoutNeeded && len(v.rebuiltScopes) == 0 &&
		!v.dirtyCommitOverflow && len(v.dirtyCommitNodes) > 0 &&
		v.nodes.at(int(v.rootNode)).dirty&(nodeDirtyBuild|nodeDirtyLayout|nodeDirtyCommit) == 0 {
		if v.tryLocalNodeCommit() {
			v.dirtyCommitNodes = v.dirtyCommitNodes[:0]
			v.dirtyCommitOverflow = false
			v.fullLayoutNeeded = false
			v.finishCommitFrame(dirty)
			return
		}
	}
	v.rebuiltScopes = v.rebuiltScopes[:0]
	v.scopeLocalDirty = false
	v.fullLayoutNeeded = false
	v.dirtyCommitNodes = v.dirtyCommitNodes[:0]
	v.dirtyCommitOverflow = false
	fullPaintDFS := false
	if v.surf != nil {
		if idx := v.surf.Hit(); idx != nil && idx.Len() == 0 {
			v.hitRegionOrder = 0
			v.hitOrderFullDFS = true
		}
		if sc := v.surf.Scene(); sc != nil && sc.Slab().Stats().LiveChunks == 0 {
			fullPaintDFS = true
		}
	}
	v.commitSubtree(v.rootNode, 0, 0, 0, commitScrollCtx{}, false)
	v.hitOrderFullDFS = false
	if fullPaintDFS && v.surf != nil && v.surf.Scene() != nil {
		sc := v.surf.Scene()
		v.lastPaintAllocSeq = sc.Slab().AllocSeq()
		v.lastLayerAllocSeq = sc.Layers().AllocSeq()
	}
	v.finishCommitFrame(dirty)
}

func (v *View) finishCommitFrame(dirty input.DirtyScope) {
	if len(v.deferredSubtrees) > 0 {
		if dirty&(input.DirtyTree|input.DirtyLayout) != 0 {
			v.deferredSubtreesDirty = true
		}
		v.syncDeferredSubtrees()
	}
	if len(v.flowContainers) > 0 {
		v.syncFlowWindows()
	}
	if v.hitOrderDirty {
		v.syncHitRegionOrders()
	}
	v.syncWindowedTexts(true)
	v.syncPaintOrdersIfNeeded()
	if v.liveRtAnchors > 0 && dirty&input.DirtyPaint != 0 && v.atlasRepackEpoch() != v.lastAnchorRepackEpoch {
		v.refreshAnchorsOnMotion()
	}
	if v.layoutHoverCount > 0 && v.hasPointerPos {
		v.refreshLayoutHover(v.lastPointerX, v.lastPointerY)
	}
	v.reconcileFocusState()
	v.syncTextInput()
	v.syncPortalModals()
	v.syncDropFormats()
	if v.dev != nil {
		v.syncDevOverlayIfActive(false)
	}
	v.flushFrameRequests()
}

const goMotionSettleDelay = 48 * time.Millisecond

func (v *View) hasActiveGoMotion() bool {
	if len(v.scopeSpringScopes) > 0 {
		return true
	}
	return v.surf != nil && v.surf.Motion() != nil && v.surf.Motion().ActiveCount() > 0
}

func (v *View) armGoMotionLayer(id scene.LayerID) {
	if id == 0 {
		return
	}
	if v.goMotionPrevMoved == nil {
		v.goMotionPrevMoved = make(map[scene.LayerID]uint64, 8)
	}
	v.goMotionPrevMoved[id] = v.goMotionFrameSeq
	if v.goMotionLayers == nil {
		v.goMotionLayers = make(map[scene.LayerID]struct{}, 8)
	}
	v.goMotionLayers[id] = struct{}{}
	if v.goMotionSettleID == 0 && v.surf != nil {
		v.goMotionMovedSinceArm = false
		v.goMotionSettleID = v.surf.AddTimer(goMotionSettleDelay, 0, v.onGoMotionSettleTimer)
	} else {
		v.goMotionMovedSinceArm = true
	}
}

func (v *View) trackGoMotionLayer(id scene.LayerID, desc *scene.LayerDesc, transformChanged bool) {
	if desc == nil {
		return
	}
	if desc.Flags&scene.LayerInMotion != 0 {
		// Caller explicitly manages LayerInMotion; do not auto-strip it on settle.
		delete(v.goMotionLayers, id)
		return
	}
	if transformChanged {
		if v.goMotionPrevMoved == nil {
			v.goMotionPrevMoved = make(map[scene.LayerID]uint64, 8)
		} else if len(v.goMotionPrevMoved) > 256 {
			for k, seq := range v.goMotionPrevMoved {
				if v.goMotionFrameSeq-seq > 4 {
					delete(v.goMotionPrevMoved, k)
				}
			}
		}
		prevSeq, seen := v.goMotionPrevMoved[id]
		v.goMotionPrevMoved[id] = v.goMotionFrameSeq
		consecutive := seen && v.goMotionFrameSeq-prevSeq <= 2
		if v.hasActiveGoMotion() || consecutive {
			desc.Flags |= scene.LayerInMotion
			v.armGoMotionLayer(id)
			return
		}
	}
	if _, moving := v.goMotionLayers[id]; moving {
		desc.Flags |= scene.LayerInMotion
	}
}

func (v *View) onGoMotionSettleTimer() {
	if v == nil {
		return
	}
	v.goMotionSettleID = 0
	if v.detached.Load() || v.surf == nil {
		return
	}
	if v.goMotionMovedSinceArm {
		v.goMotionMovedSinceArm = false
		if len(v.goMotionLayers) > 0 {
			v.goMotionSettleID = v.surf.AddTimer(goMotionSettleDelay, 0, v.onGoMotionSettleTimer)
		}
		return
	}
	if len(v.goMotionLayers) == 0 {
		return
	}
	changed := false
	if sc := v.surf.Scene(); sc != nil {
		for id := range v.goMotionLayers {
			if d, ok := sc.Layers().Get(id); ok && d.Flags&scene.LayerInMotion != 0 {
				sc.Layers().SetInMotion(id, false)
				changed = true
			}
		}
	}
	clear(v.goMotionLayers)
	clear(v.goMotionPrevMoved)
	if changed {
		v.surf.RequestNextFrame(input.DirtyPaint)
	}
}

func (v *View) drainAsyncDrawRequests() {
	v.frameReqMu.Lock()
	if len(v.asyncDrawReqKeys) == 0 && len(v.asyncDrawReqRefs) == 0 {
		v.frameReqMu.Unlock()
		return
	}
	keys := v.asyncDrawReqKeys
	v.asyncDrawReqKeys = nil
	refs := v.asyncDrawReqRefs
	v.asyncDrawReqRefs = nil
	v.frameReqMu.Unlock()
	for _, k := range keys {
		v.markKeyDrawDirty(k, false)
	}
	for _, r := range refs {
		v.markRefDrawDirty(r, false)
	}
}

func (v *View) flushFrameRequests() {
	v.frameReqMu.Lock()
	var drawKeys []NodeKey
	if len(v.drawReqKeys) > 0 {
		drawKeys = append([]NodeKey(nil), v.drawReqKeys...)
		v.drawReqKeys = v.drawReqKeys[:0]
	}
	var drawRefs []drawReqRef
	if len(v.drawReqRefs) > 0 {
		drawRefs = append([]drawReqRef(nil), v.drawReqRefs...)
		v.drawReqRefs = v.drawReqRefs[:0]
	}
	wantTree := v.nextFrameReq
	v.nextFrameReq = false
	var scopes []ScopeID
	if wantTree && len(v.frameReqScopes) > 0 {
		scopes = append([]ScopeID(nil), v.frameReqScopes...)
	}
	v.frameReqScopes = v.frameReqScopes[:0]
	v.frameReqMu.Unlock()

	if (len(drawKeys) > 0 || len(drawRefs) > 0) && v.surf != nil && !v.detached.Load() {
		for _, k := range drawKeys {
			v.markKeyDrawDirty(k, true)
		}
		for _, r := range drawRefs {
			v.markRefDrawDirty(r, true)
		}
	}
	if !wantTree || v.surf == nil || v.detached.Load() {
		return
	}
	for _, sc := range scopes {
		v.surf.MarkScopeDirty(uint32(sc))
	}
	v.surf.RequestNextFrame(input.DirtyTree)
}

func (v *View) tryScopeLocalCommit() bool {
	for _, scID := range v.rebuiltScopes {
		if int(scID) >= v.scopes.len() || !v.scopes.at(int(scID)).alive {
			return false
		}
		node := v.scopes.at(int(scID)).node
		if node == 0 || int(node) >= v.nodes.len() || !v.nodes.at(int(node)).isAlive() {
			return false
		}
		cn := v.nodes.at(int(node))
		if evicted, _ := v.isInsideEvictedFlowItem(node); evicted {
			v.clearEvictedDirtyBits(node)
			continue
		}
		if cn.layer != 0 || v.nodeNeedsLayer(node, cn) || cn.hasVisualPaint() || v.nodeHasDraw(cn) || cn.firstChild == 0 || cn.chunk != 0 {
			return false
		}
		memo, ok := v.getChunkMemo(node)
		if !ok || memo.count != 0 {
			return false
		}
	}
	var targets [16]NodeID
	nTargets, ok := v.collectLocalCommitTargets(&targets, true)
	if !ok {
		return false
	}
	for _, scID := range v.rebuiltScopes {
		node := v.scopes.at(int(scID)).node
		cn := v.nodes.at(int(node))
		if cn.dirty == 0 {
			continue
		}
		if evicted, _ := v.isInsideEvictedFlowItem(node); evicted {
			v.clearEvictedDirtyBits(node)
			continue
		}
		memo, _ := v.getChunkMemo(node)
		sctx := v.resolveScrollCtxForContainer(node)
		hasLayer := v.commitChildList(node, memo.layer, memo.ox+cn.rect[0], memo.oy+cn.rect[1], sctx)
		if hasLayer != memo.hasChildLayer {
			memo.hasChildLayer = hasLayer
			v.setChunkMemo(node, memo)
			if p := v.nodes.at(int(node)).parent; p != 0 {
				v.syncTrailingFloatLayers(node, memo.layer, memo.ox, memo.oy, v.resolveScrollCtxForContainer(p))
			}
		}
		v.nodes.at(int(node)).dirty = 0
		for p := v.nodes.at(int(node)).parent; p != 0 && int(p) < v.nodes.len(); p = v.nodes.at(int(p)).parent {
			v.nodes.at(int(p)).dirty &^= nodeDirtySubtreeCommit
		}
	}
	if nTargets > 0 {
		v.commitLocalTargets(targets[:nTargets])
	}
	return true
}

func (v *View) isUnderRebuiltScope(id NodeID) bool {
	if len(v.rebuiltScopes) == 0 {
		return false
	}
	for p := id; p != 0 && int(p) < v.nodes.len(); p = v.nodes.at(int(p)).parent {
		pn := v.nodes.at(int(p))
		if pn.kind == nodeScope && pn.ownedScope != 0 {
			for _, scID := range v.rebuiltScopes {
				if pn.ownedScope == scID {
					return true
				}
			}
		}
	}
	return false
}

func (v *View) collectLocalCommitTargets(targets *[16]NodeID, skipRebuilt bool) (int, bool) {
	if v.dirtyCommitOverflow {
		return 0, false
	}
	nTargets := 0
	for _, nid := range v.dirtyCommitNodes {
		if nid == 0 || int(nid) >= v.nodes.len() || !v.nodes.at(int(nid)).isAlive() || nid == v.rootNode {
			return 0, false
		}
		if skipRebuilt && v.isUnderRebuiltScope(nid) {
			continue
		}
		cn := v.nodes.at(int(nid))
		if cn.dirty&(nodeDirtyBuild|nodeDirtyLayout|nodeDirtyCommit|nodeDirtySubtreeCommit) == 0 {
			continue
		}
		if evicted, _ := v.isInsideEvictedFlowItem(nid); evicted {
			v.clearEvictedDirtyBits(nid)
			continue
		}
		if !cn.isVisible() || v.isPortalNode(nid) || v.isTransitionPromoted(nid) {
			return 0, false
		}
		memo, hasMemo := v.getChunkMemo(nid)
		if !hasMemo || memo.count != 0 || memo.zOrder == hiddenMemoZ {
			return 0, false
		}
		ancestorDirty := false
		for p := cn.parent; p != 0 && int(p) < v.nodes.len(); p = v.nodes.at(int(p)).parent {
			pn := v.nodes.at(int(p))
			if !pn.isAlive() || !pn.isVisible() {
				return 0, false
			}
			if pn.dirty&(nodeDirtyBuild|nodeDirtyLayout|nodeDirtyCommit) != 0 {
				if skipRebuilt && v.isUnderRebuiltScope(p) {
					ancestorDirty = true
					break
				}
				inList := false
				for _, other := range v.dirtyCommitNodes {
					if other == p {
						inList = true
						break
					}
				}
				if !inList {
					return 0, false
				}
				ancestorDirty = true
				break
			}
			pm, pok := v.getChunkMemo(p)
			if !pok || pm.zOrder == hiddenMemoZ || pm.count != 0 {
				return 0, false
			}
		}
		if ancestorDirty {
			continue
		}
		targets[nTargets] = nid
		nTargets++
	}
	return nTargets, true
}

func (v *View) commitLocalTargets(targets []NodeID) {
	for _, nid := range targets {
		cn := v.nodes.at(int(nid))
		if cn.dirty&(nodeDirtyBuild|nodeDirtyLayout|nodeDirtyCommit|nodeDirtySubtreeCommit) == 0 {
			continue
		}
		if evicted, _ := v.isInsideEvictedFlowItem(nid); evicted {
			v.clearEvictedDirtyBits(nid)
			continue
		}
		memo, _ := v.getChunkMemo(nid)
		sctx := v.resolveScrollCtxForContainer(cn.parent)
		if !v.nodeNeedsLayer(nid, cn) && cn.layer == 0 && cn.kind != nodeText && !v.nodeHasDraw(cn) && cn.firstChild != 0 {
			v.subCommitNodes++
			v.commitUnlayeredContainer(nid, memo.layer, memo.ox, memo.oy, sctx)
		} else {
			forceLayer := cn.layer != 0 && !v.nodeNeedsLayer(nid, cn) && !v.isPortalNode(nid) && !v.isTransitionPromoted(nid)
			v.commitSubtree(nid, memo.layer, memo.ox, memo.oy, sctx, forceLayer)
		}
		for p := v.nodes.at(int(nid)).parent; p != 0 && int(p) < v.nodes.len(); p = v.nodes.at(int(p)).parent {
			v.nodes.at(int(p)).dirty &^= nodeDirtySubtreeCommit
		}
	}
}

func (v *View) tryLocalNodeCommit() bool {
	if len(v.dirtyCommitNodes) == 0 || v.dirtyCommitOverflow {
		return false
	}
	var targets [16]NodeID
	nTargets, ok := v.collectLocalCommitTargets(&targets, false)
	if !ok {
		return false
	}
	if nTargets > 0 {
		v.commitLocalTargets(targets[:nTargets])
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
		if idx == 0 || int(idx) >= v.coldTexts.len() {
			continue
		}
		ct := v.coldTexts.at(int(idx))
		ex := v.coldTextExtraOf(ct)
		if ct.gen != gen || ct.node == 0 || int(ct.node) >= v.nodes.len() || ex == nil {
			continue
		}
		n := v.nodes.at(int(ct.node))
		if !n.isAlive() || n.coldText != idx || (ct.block == nil && !ex.deferredSync) {
			continue
		}
		if ex.st == nil {
			continue
		}
		next := ex.st.Peek()
		if next == ct.str {
			continue
		}
		if ct.block == nil || ex.deferredSync {
			ct.str = next
			ct.invalidate()
			if ct.block != nil {
				ct.block.SetText(next)
			}
			v.scopeLocalDirty = false
			if n.sizeKind(0) == SizeAuto || n.sizeKind(0) == SizeHug || n.sizeKind(1) == SizeAuto || n.sizeKind(1) == SizeHug {
				v.markNodeDirty(ct.node, nodeDirtyLayout|nodeDirtyCommit)
			}
			continue
		}
		needsSizeCheck := n.sizeKind(0) == SizeAuto || n.sizeKind(0) == SizeHug || n.sizeKind(1) == SizeAuto || n.sizeKind(1) == SizeHug
		var oldW, oldH float32
		if needsSizeCheck {
			oldW, oldH = ct.block.Size()
		}
		ct.str = next
		ct.hasMeas = false
		ct.block.SetText(next)
		if ex.scrollAnc != 0 {
			v.updateTextVisibleWindow(idx, ct, false)
		}
		ct.block.Sync()
		v.scopeLocalDirty = false
		if needsSizeCheck {
			newW, newH := ct.block.Size()
			if newW != oldW || newH != oldH {
				if !v.tryPatchFixedBoxTextLeaf(ct, ex, n, oldH, newW, newH) {
					v.markNodeDirty(ct.node, nodeDirtyLayout|nodeDirtyCommit)
				}
			}
		}
	}
}

// tryPatchFixedBoxTextLeaf repositions a sole auto/hug TextState child inside a
// fixed-dimension Box/ZStack when only its inline text width changes, avoiding a
// tree relayout pass across hundreds of reactive dashboard/grid cells.
func (v *View) tryPatchFixedBoxTextLeaf(ct *coldText, ex *coldTextExtra, n *hotNode, oldH, newW, newH float32) bool {
	if v.accessSync != nil || ct.block == nil || n.kind != nodeText || n.layer != 0 ||
		n.flags&nodeFlagExplicitPos != 0 || n.chunk != 0 || n.coldLayout != 0 || n.coldPaint != 0 ||
		n.hasVisualPaint() || v.isEffectiveFloat(ct.node) || v.nodeNeedsLayer(ct.node, n) ||
		v.nodeHasDraw(n) || v.nodeHasAnchor(n) || ct.block.Params().Width > 0 {
		return false
	}
	p := n.parent
	if p == 0 || int(p) >= v.nodes.len() {
		return false
	}
	pn := v.nodes.at(int(p))
	if !pn.isAlive() || (pn.kind != nodeBox && pn.kind != nodeZStack) ||
		pn.firstChild != ct.node || n.nextSibling != 0 ||
		pn.sizeKind(0) != SizeFixed || pn.sizeKind(1) != SizeFixed ||
		pn.layoutFlags&(layoutFlagCustom|layoutFlagOnLayout|layoutFlagScroll) != 0 ||
		(pn.coldLayout != 0 && v.coldLayouts.at(int(pn.coldLayout)).scrollIdx != 0) {
		return false
	}
	if newH != oldH && pn.parent != 0 && int(pn.parent) < v.nodes.len() && v.nodes.at(int(pn.parent)).crossAlign() == AlignBaseline {
		return false
	}
	memo, ok := v.getChunkMemo(ct.node)
	if !ok || memo.count != 0 || memo.zOrder == hiddenMemoZ {
		return false
	}

	rtl := v.effectiveDir(p) == DirRTL
	var insets Edge
	if pn.coldLayout != 0 || pn.coldPaint != 0 {
		insets = v.nodeContentInsets(p, rtl)
	}
	finInnerW := max(pn.rect[2]-insets.Left-insets.Right, 0)
	finInnerH := max(pn.rect[3]-insets.Top-insets.Bottom, 0)

	axH := pn.mainAlign()
	axV := pn.crossAlign()
	if sa, ok := n.alignSelf(); ok {
		axH = sa
		axV = sa
	}
	axH = flipRTLAlign(axH, rtl)
	nx := insets.Left + crossAlignOffset(axH, newW, finInnerW)
	ny := insets.Top + crossAlignOffset(axV, newH, finInnerH)

	oldX, oldY := n.rect[0], n.rect[1]
	n.rect = [4]float32{nx, ny, newW, newH}
	if ex != nil {
		ex.scrollRelX += nx - oldX
		ex.scrollRelY += ny - oldY
		ex.scrollW = newW
		ex.scrollH = newH
	}
	sc := v.commitScale()
	ct.block.SetOrigin(snapEdgeDIP(memo.ox+nx, sc), snapEdgeDIP(memo.oy+ny, sc))
	ct.block.Sync()
	return true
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

// commitSubtree walks a container/scope subtree, updating layers, static sibling
// ChunkID packing runs, and TextBlocks with zero allocations on steady updates.
func (v *View) commitSubtree(id NodeID, parentLayer scene.LayerID, ox, oy float32, sctx commitScrollCtx, forceLayer bool) bool {
	v.subCommitNodes++
	n := v.nodes.at(int(id))
	if !n.isVisible() {
		v.hideSubtreeResources(id)
		return false
	}
	isPortal := v.isPortalNode(id)
	isPromoted := v.isTransitionPromoted(id)
	needsLayer := v.nodeNeedsLayer(id, n) || forceLayer
	prevMemo, hasMemo := v.getChunkMemo(id)
	if n.dirty&(nodeDirtyBuild|nodeDirtyLayout|nodeDirtyCommit|nodeDirtySubtreeCommit) == 0 && !isPortal && !isPromoted && needsLayer == (n.layer != 0) {
		if hasMemo && prevMemo.count == 0 && prevMemo.zOrder != hiddenMemoZ && prevMemo.layer == parentLayer && prevMemo.ox == ox && prevMemo.oy == oy {
			if needsLayer {
				return !isPortal
			}
			return prevMemo.hasChildLayer
		}
	}
	if hasMemo && prevMemo.zOrder == hiddenMemoZ {
		v.restoreUnhiddenResources(id)
	}
	v.pruneDroppedDrawAndAnchor(id)
	if n.dirty&nodeDirtyBuild != 0 {
		v.pruneDroppedScroll(id)
	}

	cx := ox + n.rect[0]
	cy := oy + n.rect[1]
	layerParent := parentLayer
	if isPortal || isPromoted {
		layerParent = 0
		cx, cy = v.nodeWorldOrigin(id)
	}

	var effLayer scene.LayerID
	var childOX, childOY float32

	clippedOuterShadow := false
	splitBackdropIsolate := false
	var layerW, layerH float32
	var clipFlags scene.LayerFlags
	if needsLayer {
		hasClip := (n.coldLayer != 0 && v.coldLayers.at(int(n.coldLayer)).clip != ClipNone) ||
			n.layoutFlags&layoutFlagScroll != 0 ||
			v.nodeHasAnchor(n) ||
			v.transitionUsesClip(n)
		hasOuterShadow := v.nodeHasOuterShadow(n)
		clippedOuterShadow = hasClip && hasOuterShadow
		splitBackdropIsolate = v.nodeHasBackdropEffect(n) && v.nodeHasPassIsolation(n)
		var sx float32
		var sy float32
		sx, sy, layerW, layerH, clipFlags = v.syncNodeLayer(id, layerParent, cx, cy, clippedOuterShadow, splitBackdropIsolate)
		if isPortal {
			v.setPortalLayer(id, v.nodes.at(int(id)).layer, v.portalEffectiveZ(id))
		}
		if n.coldLayout != 0 && v.coldLayouts.at(int(n.coldLayout)).stickyIdx != 0 {
			if v.coldStickies[v.coldLayouts.at(int(n.coldLayout)).stickyIdx].flags&stickyActive != 0 {
				v.syncStickyLinks(id, sx, sy)
			} else {
				v.freeColdSticky(v.coldLayouts.at(int(n.coldLayout)))
			}
		}
		// Keep transform/opacity bindings on n.layer while hosting the outer shadow
		// unclipped inside n.layer (z = -1) and moving node clipping onto cs.clipLayer (z = 0).
		effLayer = v.syncClippedOuterShadow(id, n.layer, layerW, layerH, clipFlags, v.nodeRadii(n), clippedOuterShadow)
		effLayer = v.syncBackdropIsolateSplit(id, effLayer, layerW, layerH, splitBackdropIsolate)
		childOX, childOY = 0, 0
	} else {
		v.cleanupUnlayered(id)
		if n.coldLayout != 0 && v.coldLayouts.at(int(n.coldLayout)).stickyIdx != 0 {
			v.freeColdSticky(v.coldLayouts.at(int(n.coldLayout)))
		}
		effLayer = parentLayer
		childOX, childOY = cx, cy
	}

	childZoomRot := sctx.hasZoomOrRotate || v.nodeHasZoomOrRotate(n)
	if isPortal {
		childZoomRot = v.nodeHasZoomOrRotate(n)
	}

	if n.firstChild == 0 {
		v.syncClippedBorderChildren(id, effLayer, 0, 0, 0, [4]float32{}, false)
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
		if needsLayer || id == v.rootNode || (n.kind == nodeText && n.hasVisualPaint()) || (hasDraw && n.hasVisualPaint()) || (v.nodeHasStatePaint(n) && n.hasVisualPaint()) {
			v.primBuf = v.primBuf[:0]
			if needsLayer {
				v.appendNodePrimitivesBox(id, effLayer, 0, 0, layerW, layerH, clippedOuterShadow, splitBackdropIsolate)
			} else {
				v.appendNodePrimitives(id, effLayer, childOX, childOY, clippedOuterShadow, false)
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
			textSctx.hasZoomOrRotate = childZoomRot
			if isPortal {
				textSctx = commitScrollCtx{hasZoomOrRotate: childZoomRot}
			} else if !textSctx.invalid && textSctx.scrollNode != 0 && v.nodeInvalidatesScrollWindow(n) {
				textSctx.invalid = true
			}
			v.syncTextNode(id, effLayer, childOX, childOY, textSctx)
		}
		if hasAnchor {
			v.syncNodeAnchor(id, effLayer, n.rect[2], n.rect[3])
		}
		if clIdx := n.coldLayout; clIdx != 0 {
			cl := v.coldLayouts.at(int(clIdx))
			if cl.hookIdx != 0 || cl.scrollIdx != 0 {
				if needsLayer {
					v.syncNodeHitRegion(id, effLayer, 0, 0, layerW, layerH, bgZ)
				} else {
					v.syncNodeHitRegion(id, effLayer, childOX, childOY, n.rect[2], n.rect[3], n.zOrder)
				}
			}
		}
		n.dirty = 0
		memoHasLayer := needsLayer && !isPortal
		v.setChunkMemo(id, chunkCommitMemo{layer: parentLayer, ox: ox, oy: oy, hasChildLayer: memoHasLayer})
		return memoHasLayer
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
		memo, ok := v.getChunkMemo(id)
		if n.dirty&(nodeDirtyBuild|nodeDirtyLayout|nodeDirtyCommit) != 0 || !ok || memo.count != 0 ||
			memo.layer != parentLayer || memo.ox != ox || memo.oy != oy || memo.zOrder != bgZ {
			v.primBuf = v.primBuf[:0]
			v.appendNodePrimitivesBox(id, effLayer, 0, 0, layerW, layerH, clippedOuterShadow, splitBackdropIsolate)
			v.syncSingleChunk(id, effLayer, bgZ)
		}
	} else if id == v.rootNode && n.hasVisualPaint() {
		memo, ok := v.getChunkMemo(id)
		if n.dirty&(nodeDirtyBuild|nodeDirtyLayout|nodeDirtyCommit) != 0 || !ok || memo.count != 0 ||
			memo.layer != parentLayer || memo.ox != ox || memo.oy != oy || memo.zOrder != bgZ {
			v.primBuf = v.primBuf[:0]
			v.appendNodePrimitives(id, effLayer, cx, cy, false, false)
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
		cl := v.coldLayouts.at(int(clIdx))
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
	childSctx.hasZoomOrRotate = childZoomRot
	if isPortal {
		childSctx = commitScrollCtx{hasZoomOrRotate: childZoomRot}
	}
	childLayer := effLayer
	if needsLayer {
		hasBorderClip := clipFlags != 0 && v.activeColdTransition(n) == nil && v.nodeHasActiveBorder(n)
		childLayer = v.syncClippedBorderChildren(id, effLayer, layerW, layerH, clipFlags, v.nodeRadii(n), hasBorderClip)
	}
	if n.layoutFlags&layoutFlagScroll != 0 && n.coldLayout != 0 && v.coldLayouts.at(int(n.coldLayout)).scrollIdx != 0 {
		effLayer = v.syncScrollContentLayer(id, childLayer, n.coldLayout)
		childOX, childOY = 0, 0
		childSctx = commitScrollCtx{scrollNode: id, vpW: n.rect[2], vpH: n.rect[3], hasZoomOrRotate: childZoomRot}
	} else {
		effLayer = childLayer
		if !isPortal && childSctx.scrollNode != 0 && !childSctx.invalid {
			if v.nodeInvalidatesScrollWindow(n) {
				childSctx.invalid = true
			} else {
				childSctx.relX += n.rect[0]
				childSctx.relY += n.rect[1]
			}
		}
	}
	subHasLayer := v.commitChildList(id, effLayer, childOX, childOY, childSctx)
	v.nodes.at(int(id)).dirty = 0
	memoHasLayer := subHasLayer
	if needsLayer {
		memoHasLayer = !isPortal
	}
	v.setChunkMemo(id, chunkCommitMemo{layer: parentLayer, zOrder: bgZ, ox: ox, oy: oy, hasChildLayer: memoHasLayer})
	return memoHasLayer
}

func (v *View) trySkipCleanRun(runHead NodeID, effLayer scene.LayerID, memo chunkCommitMemo) (NodeID, bool) {
	runScope := v.nodes.at(int(runHead)).scope
	cur := runHead
	var last NodeID
	for i := uint32(0); i < memo.count; i++ {
		if cur == 0 {
			return 0, false
		}
		cn := v.nodes.at(int(cur))
		if !cn.isVisible() || v.nodeNeedsLayer(cur, cn) || cn.kind == nodeText || v.nodeHasDraw(cn) || v.nodeHasStatePaint(cn) || cn.firstChild != 0 ||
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
		nx := v.nodes.at(int(cur))
		if nx.isVisible() && !v.nodeNeedsLayer(cur, nx) && nx.kind != nodeText && !v.nodeHasDraw(nx) && !v.nodeHasStatePaint(nx) && nx.firstChild == 0 &&
			nx.scope == runScope && nx.zOrder == memo.zOrder {
			return 0, false
		}
	}
	return cur, true
}

func (v *View) commitChildList(parent NodeID, effLayer scene.LayerID, ox, oy float32, sctx commitScrollCtx) bool {
	if hasLayer, handled := v.tryCommitFlowWindow(parent, effLayer, ox, oy, sctx); handled {
		return hasLayer
	}
	sc := v.surf.Scene()
	var runHead, runLast NodeID
	var runScope ScopeID
	var runZ int32
	var runCount uint32
	seenChildLayer := false
	v.primBuf = v.primBuf[:0]

	flushRun := func() {
		if runHead == 0 {
			return
		}
		if len(v.primBuf) > 0 {
			v.syncSingleChunk(runHead, effLayer, runZ)
			v.setChunkMemo(runHead, chunkCommitMemo{
				layer:  effLayer,
				zOrder: runZ,
				ox:     ox,
				oy:     oy,
				first:  runHead,
				last:   runLast,
				count:  runCount,
			})
		} else if v.nodes.at(int(runHead)).chunk != 0 {
			sc.FreeChunk(v.nodes.at(int(runHead)).chunk)
			v.nodes.at(int(runHead)).chunk = 0
			v.delChunkMemo(runHead)
		}
		v.primBuf = v.primBuf[:0]
		runHead, runLast, runCount = 0, 0, 0
	}

	for ch := v.nodes.at(int(parent)).firstChild; ch != 0; {
		cn := v.nodes.at(int(ch))
		if !cn.isVisible() {
			flushRun()
			v.hideSubtreeResources(ch)
			ch = v.nodes.at(int(ch)).nextSibling
			continue
		}
		if cn.dirty&nodeDirtyBuild != 0 && cn.coldLayout != 0 {
			if v.liveDraws > 0 || v.liveRtAnchors > 0 {
				v.pruneDroppedDrawAndAnchor(ch)
			}
			v.pruneDroppedScroll(ch)
		}
		chNeedsLayer := v.nodeNeedsLayer(ch, cn)
		forceLayer := seenChildLayer && cn.isFloat() && !v.isPortalNode(ch) && !v.isTransitionPromoted(ch)
		chHasDraw := v.nodeHasDraw(cn)
		if !forceLayer && !chNeedsLayer && cn.kind != nodeText && !chHasDraw && !v.nodeHasStatePaint(cn) && cn.firstChild == 0 {
			if runHead == 0 && cn.chunk != 0 && cn.dirty&(nodeDirtyBuild|nodeDirtyLayout|nodeDirtyCommit) == 0 {
				if memo, ok := v.getChunkMemo(ch); ok && memo.count > 0 &&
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
				v.primBuf = v.primBuf[:0]
				runHead = ch
				runScope = cn.scope
				runZ = cn.zOrder
				runCount = 0
			} else if cn.chunk != 0 {
				sc.FreeChunk(cn.chunk)
				cn.chunk = 0
				v.delChunkMemo(ch)
			}
			v.appendNodePrimitives(ch, effLayer, ox+cn.rect[0], oy+cn.rect[1], false, false)
			if clIdx := cn.coldLayout; clIdx != 0 {
				cl := v.coldLayouts.at(int(clIdx))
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
			var subLayer bool
			if !forceLayer && !chNeedsLayer && cn.kind != nodeText && !chHasDraw && cn.firstChild != 0 {
				subLayer = v.commitUnlayeredContainer(ch, effLayer, ox, oy, sctx)
			} else {
				subLayer = v.commitSubtree(ch, effLayer, ox, oy, sctx, forceLayer)
			}
			if subLayer {
				seenChildLayer = true
			}
			ch = v.nodes.at(int(ch)).nextSibling
		}
	}
	flushRun()
	return seenChildLayer
}

func (v *View) syncTrailingFloatLayers(fromNode NodeID, parentLayer scene.LayerID, ox, oy float32, sctx commitScrollCtx) {
	parent := v.nodes.at(int(fromNode)).parent
	if parent == 0 {
		return
	}
	if v.nodes.at(int(parent)).layer == parentLayer && v.nodes.at(int(parent)).firstChild != 0 {
		v.commitChildList(parent, parentLayer, ox, oy, sctx)
		return
	}
	for p := parent; p != 0 && int(p) < v.nodes.len(); p = v.nodes.at(int(p)).parent {
		pn := v.nodes.at(int(p))
		if pn.layer != 0 || v.nodeNeedsLayer(p, pn) {
			break
		}
		if m, ok := v.getChunkMemo(p); ok && m.count == 0 {
			m.hasChildLayer = true
			v.setChunkMemo(p, m)
		}
	}
	for ch := v.nodes.at(int(fromNode)).nextSibling; ch != 0; ch = v.nodes.at(int(ch)).nextSibling {
		cn := v.nodes.at(int(ch))
		if cn.isVisible() && cn.isFloat() && !v.isPortalNode(ch) && !v.isTransitionPromoted(ch) && cn.layer == 0 {
			v.commitSubtree(ch, parentLayer, ox, oy, sctx, true)
		}
	}
}

func (v *View) commitUnlayeredContainer(ch NodeID, effLayer scene.LayerID, ox, oy float32, sctx commitScrollCtx) bool {
	cn := v.nodes.at(int(ch))
	prevMemo, hasMemo := v.getChunkMemo(ch)
	if cn.dirty&(nodeDirtyBuild|nodeDirtyLayout|nodeDirtyCommit|nodeDirtySubtreeCommit) == 0 {
		if hasMemo && prevMemo.count == 0 && prevMemo.zOrder != hiddenMemoZ && prevMemo.layer == effLayer && prevMemo.ox == ox && prevMemo.oy == oy {
			return prevMemo.hasChildLayer
		}
	}
	if hasMemo && prevMemo.zOrder == hiddenMemoZ {
		v.restoreUnhiddenResources(ch)
	}
	if cn.dirty == nodeDirtyCommit|nodeDirtyStatePaint && hasMemo && prevMemo.count == 0 && prevMemo.zOrder != hiddenMemoZ &&
		prevMemo.layer == effLayer && prevMemo.ox == ox && prevMemo.oy == oy && prevMemo.zOrder == cn.zOrder &&
		(cn.coldLayout == 0 || v.coldLayouts.at(int(cn.coldLayout)).layoutState&coldLayoutDeferred == 0) {
		if cn.hasVisualPaint() {
			v.primBuf = v.primBuf[:0]
			v.appendNodePrimitives(ch, effLayer, ox+cn.rect[0], oy+cn.rect[1], false, false)
			v.syncSingleChunk(ch, effLayer, cn.zOrder)
		} else if cn.chunk != 0 {
			v.surf.Scene().FreeChunk(cn.chunk)
			cn.chunk = 0
		}
		cn.dirty = 0
		return prevMemo.hasChildLayer
	}
	v.cleanupUnlayered(ch)
	if cn.coldLayout != 0 && v.coldLayouts.at(int(cn.coldLayout)).layoutState&coldLayoutDeferred != 0 {
		if cn.chunk != 0 {
			v.surf.Scene().FreeChunk(cn.chunk)
			cn.chunk = 0
		}
		v.upsertDeferredSubtree(deferredSubtreeEntry{
			node:      ch,
			scrollAnc: sctx.scrollNode,
			relX:      sctx.relX + cn.rect[0],
			relY:      sctx.relY + cn.rect[1],
			w:         cn.rect[2],
			h:         cn.rect[3],
			ox:        ox,
			oy:        oy,
			layer:     effLayer,
			invalid:   sctx.invalid,
		})
		cn.dirty = 0
		v.setChunkMemo(ch, chunkCommitMemo{layer: effLayer, zOrder: cn.zOrder, ox: ox, oy: oy})
		return false
	}
	if cn.hasVisualPaint() {
		memo, ok := v.getChunkMemo(ch)
		if cn.dirty&(nodeDirtyBuild|nodeDirtyLayout|nodeDirtyCommit) != 0 || !ok || memo.count != 0 ||
			memo.layer != effLayer || memo.ox != ox || memo.oy != oy || memo.zOrder != cn.zOrder {
			v.primBuf = v.primBuf[:0]
			v.appendNodePrimitives(ch, effLayer, ox+cn.rect[0], oy+cn.rect[1], false, false)
			v.syncSingleChunk(ch, effLayer, cn.zOrder)
		}
	} else if cn.chunk != 0 {
		v.surf.Scene().FreeChunk(cn.chunk)
		cn.chunk = 0
	}
	if clIdx := v.nodes.at(int(ch)).coldLayout; clIdx != 0 {
		cl := v.coldLayouts.at(int(clIdx))
		if cl.hookIdx != 0 || cl.scrollIdx != 0 {
			v.syncNodeHitRegion(ch, effLayer, ox+cn.rect[0], oy+cn.rect[1], v.nodes.at(int(ch)).rect[2], v.nodes.at(int(ch)).rect[3], cn.zOrder)
		}
	}
	childSctx := sctx
	if childSctx.scrollNode != 0 && !childSctx.invalid {
		if v.nodeInvalidatesScrollWindow(v.nodes.at(int(ch))) {
			childSctx.invalid = true
		} else {
			childSctx.relX += v.nodes.at(int(ch)).rect[0]
			childSctx.relY += v.nodes.at(int(ch)).rect[1]
		}
	}
	subHasLayer := v.commitChildList(ch, effLayer, ox+cn.rect[0], oy+cn.rect[1], childSctx)
	v.nodes.at(int(ch)).dirty = 0
	v.setChunkMemo(ch, chunkCommitMemo{layer: effLayer, zOrder: cn.zOrder, ox: ox, oy: oy, hasChildLayer: subHasLayer})
	return subHasLayer
}

func (v *View) syncSingleChunk(owner NodeID, layer scene.LayerID, zOrder int32) {
	sc := v.surf.Scene()
	n := v.nodes.at(int(owner))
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
