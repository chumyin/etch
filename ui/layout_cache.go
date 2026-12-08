package ui

func (v *View) layoutAll() {
	if v == nil || v.rootNode == 0 || !v.nodes.at(int(v.rootNode)).isAlive() {
		return
	}
	vp := v.surf.DIPViewport()
	w, h := float32(vp.W), float32(vp.H)
	if w <= 0 {
		w = 1
	}
	if h <= 0 {
		h = 1
	}
	root := v.nodes.at(int(v.rootNode))
	rootRTL := v.surf != nil && v.surf.Env().RightToLeft
	sameViewport := v.lastLayoutW == w && v.lastLayoutH == h
	if sameViewport && !v.fullLayoutNeeded && !v.viewportResized &&
		root.dirty&(nodeDirtyBuild|nodeDirtyLayout|nodeDirtySubtreeLayout) == 0 &&
		len(v.dirtyBoundaries) == 0 && len(v.rebuiltScopes) == 0 {
		if v.liveAnchors > 0 {
			v.resolveAnchors(w, h)
		}
		v.flushPendingFocus()
		v.flushScrollIntoView()
		return
	}

	v.layoutGen++
	if v.layoutGen == 0 {
		v.layoutGen = 1
	}

	if sameViewport && !v.fullLayoutNeeded && root.dirty&(nodeDirtyBuild|nodeDirtyLayout) == 0 {
		if v.scopeLocalDirty && len(v.rebuiltScopes) > 0 && v.tryScopeLocalRelayout() {
			if len(v.dirtyBoundaries) == 0 || (root.dirty&nodeDirtySubtreeLayout == 0 && v.tryDirtyBoundariesRelayout()) {
				v.clearDirtyBoundaries()
				if v.liveAnchors > 0 {
					v.resolveAnchors(w, h)
				}
				v.flushPendingFocus()
				v.flushScrollIntoView()
				return
			}
		}
		if root.dirty&nodeDirtySubtreeLayout == 0 && len(v.dirtyBoundaries) > 0 && v.tryDirtyBoundariesRelayout() {
			if v.liveAnchors > 0 {
				v.resolveAnchors(w, h)
			}
			v.flushPendingFocus()
			v.flushScrollIntoView()
			return
		}
	}

	v.propagateDirtyBoundariesUp()
	v.clearDirtyBoundaries()
	if v.lastLayoutW > 0 && v.lastLayoutH > 0 && !sameViewport {
		v.viewportResized = true
	}
	v.lastLayoutW = w
	v.lastLayoutH = h
	if v.layoutScratchHint > cap(v.layoutChildScratch) {
		v.layoutChildScratch = make([]layoutChildItem, 0, v.layoutScratchHint)
	}
	v.layoutNodeAt(v.rootNode, 0, 0, w, h, true, true, true, rootRTL)
	if v.liveAnchors > 0 {
		v.resolveAnchors(w, h)
	}
	v.flushPendingFocus()
	v.flushScrollIntoView()
}

func (v *View) clearDirtyBoundaries() {
	for _, bid := range v.dirtyBoundaries {
		if int(bid) < v.nodes.len() {
			v.nodes.at(int(bid)).dirty &^= nodeDirtyBoundary
		}
	}
	v.dirtyBoundaries = v.dirtyBoundaries[:0]
}

func (v *View) propagateDirtyBoundariesUp() {
	for _, bid := range v.dirtyBoundaries {
		if bid == 0 || int(bid) >= v.nodes.len() || !v.nodes.at(int(bid)).isAlive() {
			continue
		}
		if v.nodes.at(int(bid)).dirty&(nodeDirtyBuild|nodeDirtyLayout|nodeDirtySubtreeLayout) == 0 {
			continue
		}
		for p := v.nodes.at(int(bid)).parent; p != 0 && int(p) < v.nodes.len(); p = v.nodes.at(int(p)).parent {
			pn := v.nodes.at(int(p))
			if !pn.isAlive() || pn.dirty&nodeDirtySubtreeLayout != 0 {
				break
			}
			pn.dirty |= nodeDirtySubtreeLayout
		}
	}
}

func (v *View) nodeDepth(id NodeID) int {
	d := 0
	for p := v.nodes.at(int(id)).parent; p != 0 && int(p) < v.nodes.len(); p = v.nodes.at(int(p)).parent {
		d++
	}
	return d
}

func (v *View) pushAncestorLayoutScrollCtx(parent NodeID) bool {
	var accX, accY float32
	invalid := false
	for p := parent; p != 0 && int(p) < v.nodes.len(); p = v.nodes.at(int(p)).parent {
		pn := v.nodes.at(int(p))
		if !pn.isAlive() || v.isPortalNode(p) {
			return false
		}
		if pn.layoutFlags&layoutFlagScroll != 0 && pn.coldLayout != 0 && v.coldLayouts.at(int(pn.coldLayout)).scrollIdx != 0 {
			axes := v.coldScrolls[v.coldLayouts.at(int(pn.coldLayout)).scrollIdx].axes
			if axes == 0 {
				return false
			}
			sx, sy := v.nodeScrollOffset(p)
			cl := v.coldLayouts.at(int(pn.coldLayout))
			vpW, vpH := pn.rect[2], pn.rect[3]
			if axes&ScrollHorizontal != 0 && cl.memoFlags&memoForceW == 0 {
				k := pn.sizeKind(0)
				if k != SizeFixed && k != SizePercent && k != SizeFill {
					vpW = 0
				}
			}
			if axes&ScrollVertical != 0 && cl.memoFlags&memoForceH == 0 {
				k := pn.sizeKind(1)
				if k != SizeFixed && k != SizePercent && k != SizeFill {
					vpH = 0
				}
			}
			v.layoutScrollStack = append(v.layoutScrollStack, layoutScrollCtx{
				scrollNode: p,
				axes:       axes,
				sx:         sx,
				sy:         sy,
				vpW:        vpW,
				vpH:        vpH,
				relX:       accX,
				relY:       accY,
				invalid:    invalid,
			})
			return true
		}
		if v.nodeInvalidatesScrollWindow(pn) {
			invalid = true
		} else {
			accX += pn.rect[0]
			accY += pn.rect[1]
		}
	}
	return false
}

func (v *View) tryScopeLocalRelayout() bool {
	for _, scID := range v.rebuiltScopes {
		if int(scID) >= v.scopes.len() || !v.scopes.at(int(scID)).alive {
			return false
		}
		node := v.scopes.at(int(scID)).node
		if node == 0 || int(node) >= v.nodes.len() || !v.nodes.at(int(node)).isAlive() {
			return false
		}
		clIdx := v.nodes.at(int(node)).coldLayout
		if clIdx == 0 {
			return false
		}
		if v.coldLayouts.at(int(clIdx)).memoFlags&memoValid == 0 {
			return false
		}
	}
	for _, scID := range v.rebuiltScopes {
		node := v.scopes.at(int(scID)).node
		n := v.nodes.at(int(node))
		if n.dirty&(nodeDirtyBuild|nodeDirtyLayout|nodeDirtySubtreeLayout) == 0 {
			continue
		}
		cl := *v.coldLayouts.at(int(n.coldLayout))
		oldRect := n.rect
		pushed := v.pushAncestorLayoutScrollCtx(n.parent)
		v.layoutNodeAt(node, oldRect[0], oldRect[1], cl.memoAvailW, cl.memoAvailH, cl.memoFlags&memoForceW != 0, cl.memoFlags&memoForceH != 0, false, v.parentRTL(node))
		if pushed {
			v.layoutScrollStack = v.layoutScrollStack[:len(v.layoutScrollStack)-1]
		}
		n = v.nodes.at(int(node))
		newRect := n.rect
		n.rect[0] = oldRect[0]
		n.rect[1] = oldRect[1]
		if newRect[2] != oldRect[2] || newRect[3] != oldRect[3] {
			n.dirty |= nodeDirtyCommit
			if n.parent != 0 {
				v.markNodeDirty(n.parent, nodeDirtyLayout|nodeDirtyCommit)
			} else {
				v.markNodeDirty(node, nodeDirtyBuild|nodeDirtyLayout|nodeDirtyCommit)
			}
			return false
		}
	}
	for _, scID := range v.rebuiltScopes {
		node := v.scopes.at(int(scID)).node
		for p := v.nodes.at(int(node)).parent; p != 0 && int(p) < v.nodes.len(); p = v.nodes.at(int(p)).parent {
			pn := v.nodes.at(int(p))
			pn.dirty &^= nodeDirtySubtreeLayout
			if pn.isRelayoutBoundary() {
				break
			}
		}
	}
	return true
}

func (v *View) tryDirtyBoundariesRelayout() bool {
	nB := len(v.dirtyBoundaries)
	for i := 1; i < nB; i++ {
		cur := v.dirtyBoundaries[i]
		curD := v.nodeDepth(cur)
		j := i - 1
		for j >= 0 && v.nodeDepth(v.dirtyBoundaries[j]) > curD {
			v.dirtyBoundaries[j+1] = v.dirtyBoundaries[j]
			j--
		}
		v.dirtyBoundaries[j+1] = cur
	}
	for i := 0; i < nB; i++ {
		bid := v.dirtyBoundaries[i]
		if bid == 0 || int(bid) >= v.nodes.len() {
			continue
		}
		b := v.nodes.at(int(bid))
		b.dirty &^= nodeDirtyBoundary
		if !b.isAlive() || b.dirty&(nodeDirtyBuild|nodeDirtyLayout|nodeDirtySubtreeLayout) == 0 {
			continue
		}
		oldRect := b.rect
		pushed := v.pushAncestorLayoutScrollCtx(b.parent)
		if b.coldLayout == 0 {
			if b.sizeKind(0) == SizeFixed && b.sizeKind(1) == SizeFixed && b.flags&nodeFlagRelayoutBound == 0 &&
				(b.sizeVal[0] == 0 || b.rect[2] > 0) && (b.sizeVal[1] == 0 || b.rect[3] > 0) {
				v.layoutNodeAt(bid, oldRect[0], oldRect[1], oldRect[2], oldRect[3], true, true, false, v.parentRTL(bid))
			} else {
				if pushed {
					v.layoutScrollStack = v.layoutScrollStack[:len(v.layoutScrollStack)-1]
				}
				v.allocColdLayout(b)
				v.clearDirtyBoundaries()
				return false
			}
		} else {
			cl := *v.coldLayouts.at(int(b.coldLayout))
			if cl.memoFlags&memoValid == 0 {
				if pushed {
					v.layoutScrollStack = v.layoutScrollStack[:len(v.layoutScrollStack)-1]
				}
				v.clearDirtyBoundaries()
				return false
			}
			v.layoutNodeAt(bid, oldRect[0], oldRect[1], cl.memoAvailW, cl.memoAvailH, cl.memoFlags&memoForceW != 0, cl.memoFlags&memoForceH != 0, false, v.parentRTL(bid))
		}
		if pushed {
			v.layoutScrollStack = v.layoutScrollStack[:len(v.layoutScrollStack)-1]
		}
		b = v.nodes.at(int(bid))
		newRect := b.rect
		b.rect[0] = oldRect[0]
		b.rect[1] = oldRect[1]
		if newRect[2] != oldRect[2] || newRect[3] != oldRect[3] {
			// Boundary grew/shrank (e.g., manual RelayoutBoundary on Hug container): bubble once to root.
			v.markNodeDirty(bid, nodeDirtyLayout|nodeDirtyCommit)
			for p := b.parent; p != 0 && int(p) < v.nodes.len(); p = v.nodes.at(int(p)).parent {
				v.nodes.at(int(p)).dirty |= nodeDirtySubtreeLayout
			}
			v.clearDirtyBoundaries()
			return false
		}
	}
	v.dirtyBoundaries = v.dirtyBoundaries[:0]
	return true
}

func (v *View) storeMeasureCache(id NodeID, availW, availH, outW, outH, baseline float32, flags uint8) {
	n := v.nodes.at(int(id))
	if n.coldLayout == 0 && n.firstChild == 0 && n.kind != nodeScope {
		return
	}
	cl := v.allocColdLayout(n)
	v.storeMeasureCacheSlot(cl, availW, availH, outW, outH, baseline, flags)
}

func (v *View) storeMeasureCacheSlot(cl *coldLayout, availW, availH, outW, outH, baseline float32, flags uint8) {
	mc := v.allocColdMeasureCache(cl)
	if cl.cacheGen != v.layoutGen {
		cl.cacheGen = v.layoutGen
		mc.cacheLen = 0
		mc.cacheNext = 0
	}
	modeMask := flags & (memoForceW | memoForceH | memoRTL)
	for si := range int(mc.cacheLen) {
		sl := &mc.cache[si]
		if sl.availW == availW && sl.availH == availH && (sl.flags&(memoForceW|memoForceH|memoRTL)) == modeMask {
			*sl = measureCacheSlot{
				availW:   availW,
				availH:   availH,
				outW:     outW,
				outH:     outH,
				baseline: baseline,
				flags:    flags,
			}
			return
		}
	}
	var slot int
	if mc.cacheLen < uint8(len(mc.cache)) {
		slot = int(mc.cacheLen)
		mc.cacheLen++
	} else {
		slot = int(mc.cacheNext)
		mc.cacheNext = (mc.cacheNext + 1) % uint8(len(mc.cache))
	}
	mc.cache[slot] = measureCacheSlot{
		availW:   availW,
		availH:   availH,
		outW:     outW,
		outH:     outH,
		baseline: baseline,
		flags:    flags,
	}
}

func (v *View) setNodeRect(id NodeID, x, y, w, h float32) {
	v.setNodeRectLayout(id, x, y, w, h, true)
}

func (v *View) markLayoutCommitDirty(id NodeID) {
	n := v.nodes.at(int(id))
	n.dirty = (n.dirty | nodeDirtyCommit) &^ nodeDirtyStatePaint
	v.noteCommitDirty(id)
	for p := n.parent; p != 0 && int(p) < v.nodes.len(); p = v.nodes.at(int(p)).parent {
		pn := v.nodes.at(int(p))
		if !pn.isAlive() || pn.dirty&nodeDirtySubtreeCommit != 0 {
			break
		}
		pn.dirty |= nodeDirtySubtreeCommit
	}
}

func (v *View) setNodeRectLayout(id NodeID, x, y, w, h float32, markPosDirty bool) {
	n := v.nodes.at(int(id))
	r := [4]float32{x, y, w, h}
	if n.rect != r {
		posOnly := n.rect[2] == r[2] && n.rect[3] == r[3]
		n.rect = r
		if !posOnly || markPosDirty {
			v.markLayoutCommitDirty(id)
		}
	}
}
