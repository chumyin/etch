package ui

import (
	"math"

	"github.com/ekesti/etch/gfx/scene"
	"github.com/ekesti/etch/rt/binding"
	"github.com/ekesti/etch/rt/motion"
)

func (v *View) sharedSlotFor(key uint64) (uint32, *sharedElementSlot) {
	if key == 0 || v.sharedMap == nil {
		return 0, nil
	}
	idx := v.sharedMap[key]
	if idx == 0 || int(idx) >= len(v.sharedSlots) {
		return 0, nil
	}
	return idx, &v.sharedSlots[idx]
}

func (v *View) acquireSharedSlot(key uint64) (uint32, *sharedElementSlot) {
	if idx, sl := v.sharedSlotFor(key); sl != nil {
		return idx, sl
	}
	if v.sharedMap == nil {
		v.sharedMap = make(map[uint64]uint32, 8)
	}
	var idx uint32
	if c := len(v.freeSharedSlots); c > 0 {
		idx = v.freeSharedSlots[c-1]
		v.freeSharedSlots = v.freeSharedSlots[:c-1]
	} else {
		idx = uint32(len(v.sharedSlots))
		v.sharedSlots = append(v.sharedSlots, sharedElementSlot{})
	}
	v.sharedSlots[idx] = sharedElementSlot{key: key}
	v.sharedMap[key] = idx
	return idx, &v.sharedSlots[idx]
}

func (v *View) queueSharedPending(key uint64) {
	if key == 0 {
		return
	}
	for _, k := range v.sharedPending {
		if k == key {
			return
		}
	}
	v.sharedPending = append(v.sharedPending, key)
}

func (v *View) attachNodeToSharedSlot(id NodeID, key uint64) {
	_, sl := v.acquireSharedSlot(key)
	for i := 0; i < int(sl.nodeCount); i++ {
		if sl.nodes[i] == id {
			v.queueSharedPending(key)
			return
		}
	}
	if int(sl.nodeCount) < len(sl.nodes) {
		sl.nodes[sl.nodeCount] = id
		sl.nodeCount++
	} else {
		sl.nodes[len(sl.nodes)-1] = id
	}
	v.queueSharedPending(key)
}

func (v *View) releaseSharedSlotIfEmpty(idx uint32) {
	if idx == 0 || int(idx) >= len(v.sharedSlots) {
		return
	}
	sl := &v.sharedSlots[idx]
	if sl.nodeCount == 0 && !sl.hasDepart {
		if v.sharedMap != nil && sl.key != 0 {
			delete(v.sharedMap, sl.key)
		}
		*sl = sharedElementSlot{}
		v.freeSharedSlots = append(v.freeSharedSlots, idx)
	}
}

func (v *View) unhideSharedSource(srcID NodeID) {
	if srcID == 0 || int(srcID) >= v.nodes.len() || !v.nodes.at(int(srcID)).isAlive() {
		return
	}
	n := v.nodes.at(int(srcID))
	if n.coldLayout == 0 || v.coldLayouts.at(int(n.coldLayout)).transIdx == 0 {
		return
	}
	ct := &v.coldTransitions[v.coldLayouts.at(int(n.coldLayout)).transIdx]
	if ct.flags&transFlagHiddenSource != 0 {
		ct.flags &^= transFlagHiddenSource
		v.markTransitionNodeAndParentDirty(srcID)
	}
}

func (v *View) detachNodeFromSharedSlot(id NodeID, key uint64) {
	idx, sl := v.sharedSlotFor(key)
	if sl == nil {
		return
	}
	if sl.hiddenSource == id {
		sl.hiddenSource = 0
	}
	w := 0
	for i := 0; i < int(sl.nodeCount); i++ {
		if sl.nodes[i] != id {
			sl.nodes[w] = sl.nodes[i]
			w++
		}
	}
	for i := w; i < len(sl.nodes); i++ {
		sl.nodes[i] = 0
	}
	sl.nodeCount = uint8(w)
	if sl.hiddenSource != 0 && sl.nodeCount <= 1 {
		srcID := sl.hiddenSource
		sl.hiddenSource = 0
		v.unhideSharedSource(srcID)
	}
	v.releaseSharedSlotIfEmpty(idx)
}

func (v *View) nodeIsUnderScope(id NodeID, targetScope ScopeID) bool {
	if id == 0 || targetScope == 0 || int(id) >= v.nodes.len() {
		return false
	}
	for sc := v.nodes.at(int(id)).scope; sc != 0 && int(sc) < v.scopes.len(); sc = v.scopes.at(int(sc)).parent {
		if sc == targetScope {
			return true
		}
	}
	return false
}

func (v *View) onScopeExitingPresenceChanged(scID ScopeID, exiting bool) {
	if len(v.transitionNodes) == 0 || scID == 0 {
		return
	}
	for _, id := range v.transitionNodes {
		if !v.nodeIsUnderScope(id, scID) {
			continue
		}
		n := v.nodes.at(int(id))
		if !n.isAlive() || n.coldLayout == 0 {
			continue
		}
		idx := v.coldLayouts.at(int(n.coldLayout)).transIdx
		if idx == 0 {
			continue
		}
		ct := &v.coldTransitions[idx]
		if ct.flags&transFlagShared == 0 {
			continue
		}
		if exiting {
			ct.flags &^= transFlagNeedReenterFlight
			ct.flags |= transFlagExiting | transFlagNeedExitFlight
		} else {
			wasExiting := ct.flags&transFlagExiting != 0
			ct.flags &^= transFlagExiting | transFlagNeedExitFlight | transFlagHiddenSource
			if wasExiting {
				ct.flags |= transFlagNeedReenterFlight
			}
		}
	}
}

func (v *View) findLiveSharedSource(id NodeID, key uint64) NodeID {
	_, sl := v.sharedSlotFor(key)
	if sl == nil {
		return 0
	}
	if src := sl.hiddenSource; src != 0 && src != id && int(src) < v.nodes.len() && v.nodes.at(int(src)).isAlive() && !v.nodes.at(int(src)).isCollapsed() && !v.isNodeInExitingPresence(src) {
		return src
	}
	for i := 0; i < int(sl.nodeCount); i++ {
		nid := sl.nodes[i]
		if nid != 0 && nid != id && int(nid) < v.nodes.len() && v.nodes.at(int(nid)).isAlive() && !v.nodes.at(int(nid)).isCollapsed() && !v.isNodeInExitingPresence(nid) {
			return nid
		}
	}
	return 0
}

func (v *View) startExitingSharedFlight(id NodeID, ct *coldTransition, mot *motion.Manager) {
	n := v.nodes.at(int(id))
	wx, wy := v.nodeWorldOrigin(id)
	anchorRect := [4]float32{wx, wy, n.rect[2], n.rect[3]}
	anchorR := v.nodeUniformRadius(n)

	fromRect := anchorRect
	fromR := anchorR
	var vx, vy float32
	if ct.flags&transFlagActive != 0 && ct.flags&transFlagHasPrev != 0 {
		fromRect, fromR, vx, vy = v.currentTransitionVisualRect(ct, ct.lastRect, ct.lastRadius, mot)
	}

	srcID := v.findLiveSharedSource(id, ct.sharedKey)
	if srcID == 0 {
		return
	}
	srcNode := v.nodes.at(int(srcID))
	swx, swy := v.nodeWorldOrigin(srcID)
	destRect := [4]float32{swx, swy, srcNode.rect[2], srcNode.rect[3]}
	destR := v.nodeUniformRadius(srcNode)

	promote := ct.flags&transFlagNoPromote == 0
	v.startFlightWithTarget(ct, fromRect, fromR, anchorRect, anchorR, destRect, destR, vx, vy, promote)
	if ct.flags&transFlagCrossfade != 0 && ct.flags&transFlagActive != 0 && mot != nil && !mot.ReducedMotion() && !ct.spec.Instant {
		ct.trAlpha = mot.AddSpring(toUnitTransitionSpec(ct.spec, 0), 1, 0, nil)
	}
}

func (v *View) snapshotSharedDepart(id NodeID, ct *coldTransition, mot *motion.Manager) {
	if ct == nil || ct.sharedKey == 0 || ct.flags&transFlagHasPrev == 0 {
		return
	}
	_, sl := v.acquireSharedSlot(ct.sharedKey)
	baseRect := v.worldRectForNode(id, ct)
	baseR := v.nodeUniformRadius(v.nodes.at(int(id)))
	rect, r, vx, vy := v.currentTransitionVisualRect(ct, baseRect, baseR, mot)
	if rect[2] <= 0 && ct.lastRect[2] > 0 {
		rect = ct.lastRect
		r = ct.lastRadius
	}
	sl.departRect = rect
	sl.departRadius = r
	sl.departVelX = vx
	sl.departVelY = vy
	sl.departFrame = v.frameSeq
	sl.hasDepart = true
	v.queueSharedPending(ct.sharedKey)
}

func (v *View) startOrRetargetFlight(ct *coldTransition, fromRect [4]float32, fromR float32, toRect [4]float32, toR float32, seedVelX, seedVelY float32, promote bool) {
	v.startFlightWithTarget(ct, fromRect, fromR, toRect, toR, toRect, toR, seedVelX, seedVelY, promote)
}

func (v *View) startFlightWithTarget(ct *coldTransition, fromRect [4]float32, fromR float32, anchorRect [4]float32, anchorR float32, destRect [4]float32, destR float32, seedVelX, seedVelY float32, promote bool) {
	var mot *motion.Manager
	if v.surf != nil {
		mot = v.surf.Motion()
	}
	wasActive := ct.flags&transFlagActive != 0
	sameFromTo := !transitionRectDiffer(fromRect, destRect, fromR, destR) &&
		!transitionRectDiffer(destRect, anchorRect, destR, anchorR) &&
		math.Abs(float64(seedVelX)) <= 1 && math.Abs(float64(seedVelY)) <= 1
	if mot == nil || mot.ReducedMotion() || ct.spec.Instant || sameFromTo {
		v.releaseTransitionTracks(ct, mot)
		ct.lastRect = anchorRect
		ct.lastRadius = anchorR
		ct.flags &^= transFlagActive | transFlagPromoted | transFlagUseClip | transFlagUniformScale | transFlagScaleChanged
		if wasActive {
			removeNodeIDFromSlice(&v.activeTransitionNodes, ct.node)
			ct.epoch++
			v.markTransitionNodeAndParentDirty(ct.node)
		}
		return
	}

	var curSXVel, curSYVel float32
	if wasActive {
		if ct.trSX.IsValid() {
			curSXVel, _ = mot.SpringVelocity(ct.trSX)
		}
		if ct.trSY.IsValid() {
			curSYVel, _ = mot.SpringVelocity(ct.trSY)
		}
	}
	v.releaseTransitionTracks(ct, mot)
	ct.flags &^= transFlagPromoted | transFlagUseClip | transFlagUniformScale | transFlagScaleChanged
	if promote {
		ct.flags |= transFlagPromoted
	}

	dx0 := fromRect[0] - anchorRect[0]
	dx1 := destRect[0] - anchorRect[0]
	if math.Abs(float64(dx0-dx1)) > 0.5 || math.Abs(float64(dx1)) > 0.5 || math.Abs(float64(seedVelX)) > 1 {
		ct.trDX = mot.AddSpring(toDIPTransitionSpec(ct.spec, seedVelX), dx0, dx1, nil)
	}
	dy0 := fromRect[1] - anchorRect[1]
	dy1 := destRect[1] - anchorRect[1]
	if math.Abs(float64(dy0-dy1)) > 0.5 || math.Abs(float64(dy1)) > 0.5 || math.Abs(float64(seedVelY)) > 1 {
		ct.trDY = mot.AddSpring(toDIPTransitionSpec(ct.spec, seedVelY), dy0, dy1, nil)
	}

	mode := v.effectiveTransitionMode(ct.node, ct)
	sizeChanged := anchorRect[2] > 0.5 && anchorRect[3] > 0.5 &&
		fromRect[2] > 0.5 && fromRect[3] > 0.5 &&
		destRect[2] > 0.5 && destRect[3] > 0.5 &&
		(math.Abs(float64(fromRect[2]-destRect[2])) > 0.5 ||
			math.Abs(float64(fromRect[3]-destRect[3])) > 0.5 ||
			math.Abs(float64(destRect[2]-anchorRect[2])) > 0.5 ||
			math.Abs(float64(destRect[3]-anchorRect[3])) > 0.5)
	radiusChanged := math.Abs(float64(fromR-destR)) > 0.5 || math.Abs(float64(destR-anchorR)) > 0.5

	if mode != SharedPosition {
		switch mode {
		case SharedEnvelope:
			if sizeChanged {
				rw0, rh0 := fromRect[2]/anchorRect[2], fromRect[3]/anchorRect[3]
				s0 := max(max(rw0, rh0), 0.01)
				rw1, rh1 := destRect[2]/anchorRect[2], destRect[3]/anchorRect[3]
				s1 := max(max(rw1, rh1), 0.01)

				ct.flags |= transFlagUniformScale | transFlagScaleChanged
				ct.trSX = mot.AddSpring(toUnitTransitionSpec(ct.spec, curSXVel), s0, s1, nil)
				cw0 := min(fromRect[2]/s0, anchorRect[2])
				ch0 := min(fromRect[3]/s0, anchorRect[3])
				cw1 := min(destRect[2]/s1, anchorRect[2])
				ch1 := min(destRect[3]/s1, anchorRect[3])
				needClip := math.Abs(float64(cw0-anchorRect[2])) > 0.5 ||
					math.Abs(float64(ch0-anchorRect[3])) > 0.5 ||
					math.Abs(float64(cw1-anchorRect[2])) > 0.5 ||
					math.Abs(float64(ch1-anchorRect[3])) > 0.5 ||
					radiusChanged
				if needClip {
					ct.flags |= transFlagUseClip
					ct.trClipW = mot.AddSpring(toDIPTransitionSpec(ct.spec, 0), cw0, cw1, nil)
					ct.trClipH = mot.AddSpring(toDIPTransitionSpec(ct.spec, 0), ch0, ch1, nil)
					if radiusChanged || fromR > 0 || destR > 0 || anchorR > 0 {
						ct.trClipR = mot.AddSpring(toDIPTransitionSpec(ct.spec, 0), fromR/s0, destR/s1, nil)
					}
				}
			} else if radiusChanged {
				ct.flags |= transFlagUseClip
				ct.trClipW = mot.AddSpring(toDIPTransitionSpec(ct.spec, 0), anchorRect[2], anchorRect[2], nil)
				ct.trClipH = mot.AddSpring(toDIPTransitionSpec(ct.spec, 0), anchorRect[3], anchorRect[3], nil)
				ct.trClipR = mot.AddSpring(toDIPTransitionSpec(ct.spec, 0), fromR, destR, nil)
			}
		case SharedStretch:
			if sizeChanged {
				sx0 := fromRect[2] / anchorRect[2]
				sy0 := fromRect[3] / anchorRect[3]
				sx1 := destRect[2] / anchorRect[2]
				sy1 := destRect[3] / anchorRect[3]
				ct.flags |= transFlagScaleChanged
				ct.trSX = mot.AddSpring(toUnitTransitionSpec(ct.spec, curSXVel), sx0, sx1, nil)
				ct.trSY = mot.AddSpring(toUnitTransitionSpec(ct.spec, curSYVel), sy0, sy1, nil)
			}
			if radiusChanged {
				ct.flags |= transFlagUseClip
				ct.trClipW = mot.AddSpring(toDIPTransitionSpec(ct.spec, 0), anchorRect[2], anchorRect[2], nil)
				ct.trClipH = mot.AddSpring(toDIPTransitionSpec(ct.spec, 0), anchorRect[3], anchorRect[3], nil)
				ct.trClipR = mot.AddSpring(toDIPTransitionSpec(ct.spec, 0), fromR, destR, nil)
			}
		}
	}

	hasAny := ct.trDX.IsValid() || ct.trDY.IsValid() ||
		ct.trSX.IsValid() || ct.trSY.IsValid() ||
		ct.trClipW.IsValid() || ct.trClipH.IsValid() ||
		ct.trClipR.IsValid() || ct.trAlpha.IsValid()
	if !hasAny {
		ct.lastRect = anchorRect
		ct.lastRadius = anchorR
		ct.flags &^= transFlagActive | transFlagPromoted | transFlagUseClip | transFlagUniformScale | transFlagScaleChanged
		if wasActive {
			removeNodeIDFromSlice(&v.activeTransitionNodes, ct.node)
			ct.epoch++
			v.markTransitionNodeAndParentDirty(ct.node)
		}
		return
	}

	ct.lastRect = anchorRect
	ct.lastRadius = anchorR
	ct.flags |= transFlagActive
	ct.epoch++
	v.activeTransitionNodes = appendUniqueNodeID(v.activeTransitionNodes, ct.node)
	v.markTransitionNodeAndParentDirty(ct.node)
}

func (v *View) matchSharedSlot(key uint64, mot *motion.Manager) {
	_, sl := v.sharedSlotFor(key)
	if sl == nil || sl.nodeCount == 0 {
		return
	}

	// Find any newly mounted shared node (transFlagHasPrev == 0) in this slot,
	// plus an established source node (transFlagHasPrev != 0) for dual-mount hero pairs.
	var newID, srcID NodeID
	for i := 0; i < int(sl.nodeCount); i++ {
		id := sl.nodes[i]
		if id == 0 || int(id) >= v.nodes.len() || !v.nodes.at(int(id)).isAlive() || v.nodes.at(int(id)).isCollapsed() {
			continue
		}
		n := v.nodes.at(int(id))
		if n.coldLayout == 0 || v.coldLayouts.at(int(n.coldLayout)).transIdx == 0 {
			continue
		}
		ct := &v.coldTransitions[v.coldLayouts.at(int(n.coldLayout)).transIdx]
		if ct.flags&transFlagHasPrev == 0 {
			newID = id
		} else if srcID == 0 && ct.flags&transFlagExiting == 0 && !v.isNodeInExitingPresence(id) {
			srcID = id
		}
	}
	if newID == 0 {
		return
	}

	dstNode := v.nodes.at(int(newID))
	dstCT := &v.coldTransitions[v.coldLayouts.at(int(dstNode.coldLayout)).transIdx]
	wx, wy := v.nodeWorldOrigin(newID)
	toRect := [4]float32{wx, wy, dstNode.rect[2], dstNode.rect[3]}
	toR := v.nodeUniformRadius(dstNode)

	if srcID != 0 {
		// Dual-mount hero morph: fly dstID from live srcID geometry while hiding srcID.
		srcNode := v.nodes.at(int(srcID))
		srcCT := &v.coldTransitions[v.coldLayouts.at(int(srcNode.coldLayout)).transIdx]
		srcWX, srcWY := v.nodeWorldOrigin(srcID)
		srcBase := [4]float32{srcWX, srcWY, srcNode.rect[2], srcNode.rect[3]}
		srcR := v.nodeUniformRadius(srcNode)
		fromRect, fromR, vx, vy := v.currentTransitionVisualRect(srcCT, srcBase, srcR, mot)
		if dstCT.velX != 0 || dstCT.velY != 0 {
			vx, vy = dstCT.velX, dstCT.velY
		}
		promote := dstCT.flags&transFlagNoPromote == 0
		v.startOrRetargetFlight(dstCT, fromRect, fromR, toRect, toR, vx, vy, promote)
		if dstCT.flags&transFlagCrossfade != 0 && dstCT.flags&transFlagActive != 0 && mot != nil && !mot.ReducedMotion() && !dstCT.spec.Instant {
			dstCT.trAlpha = mot.AddSpring(toUnitTransitionSpec(dstCT.spec, 0), 0, 1, nil)
		}
		dstCT.flags |= transFlagHasPrev
		if !promote {
			lx, ly := v.nodeTransitionOrigin(newID, false)
			dstCT.lastRect = [4]float32{lx, ly, dstNode.rect[2], dstNode.rect[3]}
		}

		// Hide paired source card so there is zero double-card ghosting until hero closes.
		if sl.hiddenSource != 0 && sl.hiddenSource != srcID {
			prevSrc := sl.hiddenSource
			sl.hiddenSource = 0
			v.unhideSharedSource(prevSrc)
		}
		sl.hiddenSource = srcID
		if srcCT.flags&transFlagHiddenSource == 0 {
			srcCT.flags |= transFlagHiddenSource
			v.markTransitionNodeAndParentDirty(srcID)
		}
		sl.hasDepart = false
		return
	}

	if sl.hasDepart && v.frameSeq <= sl.departFrame+1 {
		// Single-mount cross-tree handoff (e.g., active tab indicator).
		vx, vy := sl.departVelX, sl.departVelY
		if dstCT.velX != 0 || dstCT.velY != 0 {
			vx, vy = dstCT.velX, dstCT.velY
		}
		promote := dstCT.flags&transFlagNoPromote == 0
		v.startOrRetargetFlight(dstCT, sl.departRect, sl.departRadius, toRect, toR, vx, vy, promote)
		dstCT.flags |= transFlagHasPrev
		if !promote || dstCT.flags&transFlagActive == 0 {
			lx, ly := v.nodeTransitionOrigin(newID, false)
			dstCT.lastRect = [4]float32{lx, ly, dstNode.rect[2], dstNode.rect[3]}
		}
		sl.hasDepart = false
		return
	}

	// First mount with no outgoing source: record baseline without animation.
	lx, ly := v.nodeTransitionOrigin(newID, false)
	dstCT.lastRect = [4]float32{lx, ly, dstNode.rect[2], dstNode.rect[3]}
	dstCT.lastRadius = toR
	dstCT.flags |= transFlagHasPrev
}

func (v *View) applyColdTransitionLinks(n *hotNode, cl *coldLayer, lb binding.LayerBindingID) {
	ct := v.activeColdTransition(n)
	if ct == nil || v.surf == nil {
		return
	}
	tbl := v.surf.Bindings()
	if tbl == nil || lb == 0 {
		return
	}
	addTrackLink := func(tr motion.TrackID, kind binding.LinkTargetKind) {
		if !tr.IsValid() {
			return
		}
		ll := v.allocColdLayerLinks(cl)
		lk := tbl.AddLink(binding.LinkSpec{
			Motion:     tr,
			TargetKind: kind,
			LayerBind:  lb,
			InMax:      1,
			OutMax:     1,
		})
		if lk != 0 && int(ll.linkCount) < len(ll.links) {
			ll.links[ll.linkCount] = lk
			ll.linkCount++
		}
	}
	addTrackLink(ct.trDX, binding.LinkLayerDX)
	addTrackLink(ct.trDY, binding.LinkLayerDY)
	if ct.flags&transFlagUniformScale != 0 {
		addTrackLink(ct.trSX, binding.LinkLayerScale)
	} else {
		addTrackLink(ct.trSX, binding.LinkLayerScaleX)
		addTrackLink(ct.trSY, binding.LinkLayerScaleY)
	}
	addTrackLink(ct.trClipW, binding.LinkLayerClipW)
	addTrackLink(ct.trClipH, binding.LinkLayerClipH)
	addTrackLink(ct.trClipR, binding.LinkLayerClipRadius)
	addTrackLink(ct.trAlpha, binding.LinkLayerOpacity)
}

func appendLayerBindingFlagsForTransition(flags scene.LayerFlags, hasClip bool, ct *coldTransition, radii [4]float32) (scene.LayerFlags, bool) {
	if ct != nil && ct.flags&transFlagUseClip != 0 {
		hasClip = true
		if flags&(scene.LayerClipRect|scene.LayerClipRounded) == 0 {
			if ct.trClipR.IsValid() || radii != ([4]float32{}) {
				flags |= scene.LayerClipRounded
			} else {
				flags |= scene.LayerClipRect
			}
		}
	}
	return flags, hasClip
}
