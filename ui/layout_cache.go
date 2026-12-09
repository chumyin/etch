package ui

import (
	"math"

	"github.com/ekesti/etch/gfx/geom"
	"github.com/ekesti/etch/rt"
	"github.com/ekesti/etch/rt/motion"
)

func (v *View) layoutAll() {
	if v == nil || v.rootNode == 0 || int(v.rootNode) >= v.nodeLen() || !v.hdr(v.rootNode).isAlive() {
		return
	}
	var w, h float32 = 800, 600
	if v.surf != nil {
		vp := v.surf.DIPViewport()
		w, h = float32(vp.W), float32(vp.H)
	} else if v.lastResizeVP.W > 0 && v.lastResizeVP.H > 0 {
		w, h = float32(v.lastResizeVP.W), float32(v.lastResizeVP.H)
	}
	w, h = max(w, 1), max(h, 1)
	rootRTL := v.surf != nil && v.surf.Env().RightToLeft

	v.layoutGen++
	if v.layoutGen == 0 {
		v.layoutGen = 1
	}

	vpChanged := v.viewportResized || v.lastResizeVP.W != float64(w) || v.lastResizeVP.H != float64(h)
	ts := v.textScale()
	tsChanged := ts != v.lastTextScale

	for sid, sn := range v.scrolls {
		if sn != nil && sn.hasDeferred && v.nodeAlive(sid) {
			if _, sy := v.scrollOffsetForLayout(sid); math.Abs(float64(sy-sn.lastLayoutScrollY)) > float64(sn.lastOverscan*0.5) {
				v.markNodeDirty(sid, nodeDirtyLayout)
			}
		}
	}

	if !vpChanged && !tsChanged && v.hdr(v.rootNode).Dirty&nodeDirtyAnyLayout == 0 &&
		len(v.dirtyBoundaries) == 0 && len(v.rebuiltScopes) == 0 {
		v.finishLayoutPass(w, h)
		return
	}

	if !vpChanged && !tsChanged && !v.nonScopeLayoutDirty && v.hdr(v.rootNode).Dirty&(nodeDirtyBuild|nodeDirtyLayout) == 0 {
		if len(v.rebuiltScopes) > 0 && v.tryScopeLocalRelayout(w, h) &&
			(len(v.dirtyBoundaries) == 0 || (v.hdr(v.rootNode).Dirty&nodeDirtyAnyLayout == 0 && v.tryDirtyBoundariesRelayout(w, h))) {
			v.finishLayoutPass(w, h)
			return
		}
		if v.hdr(v.rootNode).Dirty&nodeDirtyAnyLayout == 0 && len(v.dirtyBoundaries) > 0 && v.tryDirtyBoundariesRelayout(w, h) {
			v.finishLayoutPass(w, h)
			return
		}
	}

	v.propagateDirtyBoundariesUp()
	v.clearDirtyBoundaries()
	if vpChanged {
		v.lastResizeVP = geom.RectF{W: float64(w), H: float64(h)}
		v.viewportResized = true
	}
	if tsChanged {
		v.lastTextScale = ts
		v.invalidateTextCaches()
	}

	v.clearDirtyCaches(v.rootNode)
	if v.layoutScratchHint > cap(v.layoutChildScratch) {
		v.layoutChildScratch = make([]layoutChildItem, 0, v.layoutScratchHint)
	}
	overscan := max(h, 512)
	v.deferClipActive = v.surf == nil || !v.surf.AccessibilityOn()
	v.deferWinTop = -overscan
	v.deferWinBot = h + overscan
	v.deferScrollNode = 0
	v.layoutNodeAt(v.rootNode, 0, 0, w, h, true, true, true, rootRTL)
	v.deferClipActive = false
	if len(v.anchors) > 0 {
		v.resolveAnchors(w, h)
	}
	v.walkAbsAndVisible(v.rootNode, 0, 0, 0, 0, 0, 0, w, h, w, h)
	v.applyStickyOffsets()
	v.refreshOnLayoutNodes()
	v.needsLayout.Store(false)
	v.nonScopeLayoutDirty = false
	v.rebuiltScopes = v.rebuiltScopes[:0]
}

func (v *View) finishLayoutPass(w, h float32) {
	if len(v.anchors) > 0 {
		v.resolveAnchors(w, h)
		for aid := range v.anchors {
			if aid != 0 && int(aid) < v.nodeLen() && v.hdr(aid).isAlive() {
				v.updateNodeSubtreeAbsAndVisible(aid, w, h)
			}
		}
	}
	v.applyStickyOffsets()
	v.refreshOnLayoutNodes()
	v.needsLayout.Store(false)
	v.nonScopeLayoutDirty = false
	v.rebuiltScopes = v.rebuiltScopes[:0]
}

func (v *View) clearDirtyCaches(id NodeID) {
	if id == 0 || int(id) >= v.nodeLen() || v.hdr(id).Dirty&nodeDirtyAnyLayout == 0 {
		return
	}
	v.cache(id).flags = 0
	v.hdr(id).Dirty |= nodeDirtyCacheCleared
	for ch := v.hdr(id).FirstChild; ch != 0; ch = v.hdr(ch).NextSibling {
		v.clearDirtyCaches(ch)
	}
}

func (v *View) invalidateTextCaches() {
	for i := 1; i < v.nodeLen(); i++ {
		if id := NodeID(i); v.hdr(id).TextIdx != 0 {
			v.textSlot(v.hdr(id).TextIdx).dirty = true
			v.markNodeDirty(id, nodeDirtyLayout)
		}
	}
}

func (v *View) clearDirtyBoundaries() {
	for _, bid := range v.dirtyBoundaries {
		if int(bid) < v.nodeLen() {
			v.hdr(bid).Dirty &^= nodeDirtyBoundary
		}
	}
	v.dirtyBoundaries = v.dirtyBoundaries[:0]
}

func (v *View) propagateDirtyBoundariesUp() {
	for _, bid := range v.dirtyBoundaries {
		if bid == 0 || int(bid) >= v.nodeLen() || !v.hdr(bid).isAlive() || v.hdr(bid).Dirty&nodeDirtyAnyLayout == 0 {
			continue
		}
		for p := v.hdr(bid).Parent; p != 0 && int(p) < v.nodeLen(); p = v.hdr(p).Parent {
			ph := v.hdr(p)
			if !ph.isAlive() || ph.Dirty&nodeDirtySubtreeLayout != 0 {
				break
			}
			ph.Dirty |= nodeDirtySubtreeLayout
		}
	}
}

func (v *View) nodeDepth(id NodeID) int {
	d := 0
	for p := v.hdr(id).Parent; p != 0 && int(p) < v.nodeLen(); p = v.hdr(p).Parent {
		d++
	}
	return d
}

func (v *View) sortNodesByDepth(ids []NodeID) {
	for i := 1; i < len(ids); i++ {
		cur, curD := ids[i], v.nodeDepth(ids[i])
		j := i - 1
		for j >= 0 && v.nodeDepth(ids[j]) > curD {
			ids[j+1] = ids[j]
			j--
		}
		ids[j+1] = cur
	}
}

func (v *View) computeDeferWindowForNode(id NodeID, vpH float32) (active bool, winTop, winBot float32, scrollNode NodeID) {
	if v == nil || (v.surf != nil && v.surf.AccessibilityOn()) {
		return false, 0, 0, 0
	}
	var chain [32]NodeID
	n := 0
	for cur := v.hdr(id).Parent; cur != 0 && int(cur) < v.nodeLen() && n < len(chain); cur = v.hdr(cur).Parent {
		chain[n] = cur
		n++
	}
	ov := max(vpH, 512)
	active, winTop, winBot, scrollNode = true, -ov, vpH+ov, 0
	for i := n - 1; i >= 0; i-- {
		anc := chain[i]
		hdr, box := v.hdr(anc), v.box(anc)
		if hdr.Flags&(nodeFlagPortal|nodeFlagFloat) != 0 || v.vis(anc).HasTransform {
			active = false
		}
		winTop -= box.Rect[1]
		winBot -= box.Rect[1]
		if v.sty(anc).HasScroll && box.Rect[3] > 0 {
			_, sy := v.scrollOffsetForLayout(anc)
			sov := max(box.Rect[3], 512)
			active, winTop, winBot, scrollNode = true, sy-sov, sy+box.Rect[3]+sov, anc
		}
	}
	rY := v.box(id).Rect[1]
	return active, winTop - rY, winBot - rY, scrollNode
}

func (v *View) relayoutLocalSubtree(bid NodeID, vpW, vpH float32, allowFixed bool) bool {
	oldRect := v.box(bid).Rect
	c, st := v.cache(bid), v.sty(bid)
	var availW, availH float32
	var fw, fh, rtl bool
	if c.flags&memoValid != 0 {
		availW, availH, fw, fh, rtl = c.availW, c.availH, c.flags&memoForceW != 0, c.flags&memoForceH != 0, c.flags&memoRTL != 0
		if !v.hdr(bid).isRelayoutBoundary() {
			if v.isTransparentEmptyScope(bid) && (oldRect[2] > 0 || oldRect[3] > 0) {
				return false
			}
			if fh && v.effectiveAxis(bid, 1).Kind == SizeAuto {
				fh = false
			}
			if fw && v.effectiveAxis(bid, 0).Kind == SizeAuto {
				fw = false
			}
		}
	} else if allowFixed && st.W.Kind == SizeFixed && st.H.Kind == SizeFixed && st.Aspect == 0 &&
		(st.W.Val == 0 || oldRect[2] > 0) && (st.H.Val == 0 || oldRect[3] > 0) {
		availW, availH, fw, fh, rtl = oldRect[2], oldRect[3], true, true, v.parentRTL(bid)
	} else {
		return false
	}
	v.clearDirtyCaches(bid)
	prevAct, prevTop, prevBot, prevSc := v.deferClipActive, v.deferWinTop, v.deferWinBot, v.deferScrollNode
	v.deferClipActive, v.deferWinTop, v.deferWinBot, v.deferScrollNode = v.computeDeferWindowForNode(bid, vpH)
	v.layoutNodeAt(bid, oldRect[0], oldRect[1], availW, availH, fw, fh, false, rtl)
	v.deferClipActive, v.deferWinTop, v.deferWinBot, v.deferScrollNode = prevAct, prevTop, prevBot, prevSc
	newRect := v.box(bid).Rect
	v.box(bid).Rect[0], v.box(bid).Rect[1] = oldRect[0], oldRect[1]
	if newRect[2] != oldRect[2] || newRect[3] != oldRect[3] {
		for p := v.hdr(bid).Parent; p != 0 && int(p) < v.nodeLen(); p = v.hdr(p).Parent {
			v.hdr(p).Dirty |= nodeDirtySubtreeLayout
		}
		return false
	}
	v.updateNodeSubtreeAbsAndVisible(bid, vpW, vpH)
	return true
}

func (v *View) clearCleanSubtreeLayoutUp(id NodeID) {
	for p := v.hdr(id).Parent; p != 0 && int(p) < v.nodeLen(); p = v.hdr(p).Parent {
		ph := v.hdr(p)
		if !ph.isAlive() || ph.Dirty&nodeDirtySubtreeLayout == 0 {
			break
		}
		dirtyChild := false
		for ch := ph.FirstChild; ch != 0; ch = v.hdr(ch).NextSibling {
			if v.hdr(ch).isAlive() && v.hdr(ch).Dirty&nodeDirtyAnyLayout != 0 {
				dirtyChild = true
				break
			}
		}
		if dirtyChild {
			break
		}
		ph.Dirty &^= nodeDirtySubtreeLayout
	}
}

func (v *View) tryScopeLocalRelayout(vpW, vpH float32) bool {
	var buf [16]NodeID
	nodes := buf[:0]
	for _, scID := range v.rebuiltScopes {
		if int(scID) >= len(v.scopes) || !v.scopes[scID].alive {
			return false
		}
		sid := v.scopes[scID].node
		if sid == 0 || sid == v.rootNode || !v.nodeAlive(sid) {
			return false
		}
		if v.hdr(sid).Dirty&nodeDirtyAnyLayout == 0 {
			continue
		}
		if v.cache(sid).flags&memoValid == 0 {
			return false
		}
		nodes = append(nodes, sid)
	}
	if len(nodes) == 0 {
		return true
	}
	v.sortNodesByDepth(nodes)
	for _, sid := range nodes {
		if v.hdr(sid).Dirty&nodeDirtyAnyLayout == 0 {
			continue
		}
		if !v.relayoutLocalSubtree(sid, vpW, vpH, false) {
			return false
		}
		v.clearCleanSubtreeLayoutUp(sid)
	}
	return true
}

func (v *View) tryDirtyBoundariesRelayout(vpW, vpH float32) bool {
	v.sortNodesByDepth(v.dirtyBoundaries)
	for _, bid := range v.dirtyBoundaries {
		if bid == 0 || int(bid) >= v.nodeLen() {
			continue
		}
		bh := v.hdr(bid)
		bh.Dirty &^= nodeDirtyBoundary
		if !bh.isAlive() || bh.Dirty&nodeDirtyAnyLayout == 0 {
			continue
		}
		if !v.relayoutLocalSubtree(bid, vpW, vpH, true) {
			v.clearDirtyBoundaries()
			return false
		}
	}
	v.dirtyBoundaries = v.dirtyBoundaries[:0]
	return true
}

func (v *View) storeMeasureCache(id NodeID, availW, availH, outW, outH, baseline float32, flags uint8) {
	*v.cache(id) = measureCacheSlot{availW: availW, availH: availH, outW: outW, outH: outH, baseline: baseline, flags: flags}
}

func (v *View) isEmptyLayoutSpacer(id NodeID) bool {
	hdr, st, vis := v.hdr(id), v.sty(id), v.vis(id)
	return (hdr.Kind == nodeBox || hdr.Kind == nodeSpacer) &&
		hdr.FirstChild == 0 &&
		hdr.Flags&(nodeFlagAnchor|nodeFlagViewport|nodeFlagAccess|nodeFlagPortal) == 0 &&
		hdr.HitFlags == 0 &&
		hdr.TextIdx == 0 &&
		hdr.ClipMode == ClipNone &&
		!st.HasScroll &&
		v.nodeInteractIf(id) == nil &&
		!vis.HasBg && !vis.HasBorder && !vis.HasShadow && !vis.HasBrush &&
		!vis.HasTransform && !vis.HasFLIP && !vis.HasOpacity && !vis.Isolate &&
		vis.Mask == MaskNone && vis.BlurRadius <= 0 && vis.BackdropBlur <= 0 &&
		!vis.HasColorFilter && !vis.HasExport &&
		v.draws[id] == nil && v.images[id] == nil && v.svgs[id] == nil
}

func (v *View) setNodeRectLayout(id NodeID, x, y, w, h float32, _ bool) {
	old := v.box(id).Rect
	if v.hasEmittedOnce && (old[2] != w || old[3] != h) && !v.isEmptyLayoutSpacer(id) {
		hdr, vis := v.hdr(id), v.vis(id)
		if old[2] == w && old[2] > 0 && old[3] > 0 && h > 0 &&
			!vis.HasBrush && !vis.HasShadow && !vis.HasTransform && !vis.HasFLIP &&
			vis.BlurRadius == 0 && vis.BackdropBlur == 0 && !vis.HasExport &&
			v.draws[id] == nil && v.images[id] == nil && v.svgs[id] == nil {
			var sx, sy float32
			for p := hdr.Parent; p != 0 && int(p) < v.nodeLen(); p = v.hdr(p).Parent {
				if v.sty(p).HasScroll {
					psx, psy := v.scrollOffsetForLayout(p)
					sx += psx
					sy += psy
				}
			}
			maxRad := max(max(vis.Radii[0], vis.Radii[1]), max(vis.Radii[2], vis.Radii[3]))
			var bw float32
			if vis.HasBorder {
				if b, ok := v.borders[id]; ok && b.active() {
					bw = max(b.Width, max(b.Sides[0], max(b.Sides[1], max(b.Sides[2], b.Sides[3]))))
				}
			}
			box := v.box(id)
			y0 := box.AbsY + min(old[3], h) - maxRad - bw - 2 - sy
			y1 := box.AbsY + max(old[3], h) + bw + 2 - sy
			v.recordEmitDamage(geom.RectF{X: float64(box.AbsX - bw - 2 - sx), Y: float64(y0), W: float64(w + 2*bw + 4), H: float64(y1 - y0)})
			v.propagateEmitDirtyUp(id)
			v.trackNodeEmitDirty(id, false)
		} else {
			if hdr.Flags&nodeFlagEmitted != 0 && old[2] > 0 && old[3] > 0 {
				v.recordNodeScreenDamage(id, old[2], old[3])
			}
			hdr.Dirty |= nodeDirtyEmitSelf
			v.propagateEmitDirtyUp(id)
			v.trackNodeEmitDirty(id, false)
		}
	}
	v.box(id).Rect = [4]float32{x, y, w, h}
}

func (v *View) configureScrollChannel(ch rt.ChannelID, maxOff, vp, snapInt float32, snapPts []float32, opts ScrollOpts) {
	if ch.Valid() {
		v.surf.ConfigureScroll(ch, motion.ScrollSpec{
			MinOffset: 0, MaxOffset: maxOff, ViewportSize: vp,
			Friction: opts.Friction, BounceStiffness: opts.BounceStiffness, BounceDamping: opts.BounceDamping,
			SnapInterval: snapInt, SnapPoints: snapPts,
		})
	}
}

func (v *View) syncScrollLayoutExtents(id NodeID, contentW, contentH, vpW, vpH float32) {
	sn := v.scrolls[id]
	if sn == nil {
		return
	}
	axes := sn.opts.Axes
	if axes == ScrollNone {
		axes = ScrollVertical
	}
	maxX, maxY := max(contentW-vpW, 0), max(contentH-vpH, 0)
	if sn.state != nil {
		st := sn.state
		st.mu.Lock()
		st.v, st.axes = v, axes
		st.max[0], st.max[1] = maxX, maxY
		st.contentW, st.contentH = contentW, contentH
		st.viewportW, st.viewportH = vpW, vpH
		st.mu.Unlock()
	}
	if v.surf != nil {
		if axes&ScrollHorizontal != 0 {
			v.configureScrollChannel(sn.chX, maxX, vpW, sn.opts.SnapIntervalX, sn.opts.SnapPointsX, sn.opts)
		}
		if axes&ScrollVertical != 0 {
			v.configureScrollChannel(sn.chY, maxY, vpH, sn.opts.SnapIntervalY, sn.opts.SnapPointsY, sn.opts)
		}
	}
}

func (v *View) scrollOffsetForLayout(id NodeID) (sx, sy float32) {
	sn := v.scrolls[id]
	if id == 0 || sn == nil {
		return 0, 0
	}
	if sn.state != nil {
		return sn.state.Offset()
	}
	if v.surf != nil && v.surf.ChannelBank() != nil && (sn.chX.Valid() || sn.chY.Valid()) {
		bank := v.surf.ChannelBank()
		if sn.chX.Valid() {
			sx, _ = bank.Value(sn.chX)
		}
		if sn.chY.Valid() {
			sy, _ = bank.Value(sn.chY)
		}
		return sx, sy
	}
	if sn.state != nil {
		sn.state.mu.Lock()
		sx, sy = sn.state.offset[0], sn.state.offset[1]
		sn.state.mu.Unlock()
	}
	return sx, sy
}

func (v *View) updateNodeSubtreeAbsAndVisible(id NodeID, vpW, vpH float32) {
	p := v.hdr(id).Parent
	if p == 0 {
		v.walkAbsAndVisible(id, 0, 0, 0, 0, 0, 0, vpW, vpH, vpW, vpH)
		return
	}
	var pAbsX, pAbsY, pWorldX, pWorldY float32
	clipX0, clipY0, clipX1, clipY1 := float32(0), float32(0), vpW, vpH
	var chainBuf [32]NodeID
	chain := chainBuf[:0]
	for cur := p; cur != 0 && int(cur) < v.nodeLen(); cur = v.hdr(cur).Parent {
		chain = append(chain, cur)
	}
	for i := len(chain) - 1; i >= 0; i-- {
		anc := chain[i]
		hdr, r := v.hdr(anc), v.box(anc).Rect
		if hdr.Flags&nodeFlagPortal != 0 {
			pAbsX, pAbsY = pWorldX+r[0], pWorldY+r[1]
			pWorldX, pWorldY = pAbsX, pAbsY
			clipX0, clipY0, clipX1, clipY1 = 0, 0, vpW, vpH
		} else {
			pAbsX, pAbsY = pAbsX+r[0], pAbsY+r[1]
			pWorldX, pWorldY = pWorldX+r[0], pWorldY+r[1]
		}
		if hdr.ClipMode != ClipNone || v.sty(anc).HasScroll {
			clipX0, clipY0 = max(clipX0, pWorldX), max(clipY0, pWorldY)
			clipX1, clipY1 = min(clipX1, pWorldX+r[2]), min(clipY1, pWorldY+r[3])
		}
		if v.sty(anc).HasScroll {
			sx, sy := v.scrollOffsetForLayout(anc)
			pWorldX, pWorldY = pWorldX-sx, pWorldY-sy
		}
	}
	v.walkAbsAndVisible(id, pAbsX, pAbsY, pWorldX, pWorldY, clipX0, clipY0, clipX1, clipY1, vpW, vpH)
}

func (v *View) walkAbsAndVisible(id NodeID, pAbsX, pAbsY, pWorldX, pWorldY, clipX0, clipY0, clipX1, clipY1, vpW, vpH float32) {
	if id == 0 || int(id) >= v.nodeLen() || !v.hdr(id).isAlive() {
		return
	}
	hdr, box := v.hdr(id), v.box(id)
	r := box.Rect
	if hdr.Flags&(nodeFlagCollapsed|nodeFlagDeferredLayout) != 0 {
		box.AbsX, box.AbsY, box.Visible = pAbsX+r[0], pAbsY+r[1], geom.RectF{}
		return
	}
	absX, absY, worldX, worldY := pAbsX+r[0], pAbsY+r[1], pWorldX+r[0], pWorldY+r[1]
	if hdr.Flags&nodeFlagPortal != 0 {
		absX, absY = worldX, worldY
		clipX0, clipY0, clipX1, clipY1 = 0, 0, vpW, vpH
	}
	if v.hasEmittedOnce && (box.AbsX != absX || box.AbsY != absY) && !v.isEmptyLayoutSpacer(id) {
		if hdr.Flags&nodeFlagEmitted != 0 && r[2] > 0 && r[3] > 0 {
			v.recordNodeScreenDamage(id, r[2], r[3])
		}
		hdr.Dirty |= nodeDirtyEmitSelf
		v.propagateEmitDirtyUp(id)
		v.trackNodeEmitDirty(id, hdr.Parent == 0)
	}
	box.AbsX, box.AbsY = absX, absY

	vx0, vy0 := max(worldX, clipX0), max(worldY, clipY0)
	vx1, vy1 := min(worldX+r[2], clipX1), min(worldY+r[3], clipY1)
	if vx1 <= vx0 || vy1 <= vy0 {
		box.Visible = geom.RectF{}
	} else {
		box.Visible = geom.RectF{X: float64(vx0 - worldX), Y: float64(vy0 - worldY), W: float64(vx1 - vx0), H: float64(vy1 - vy0)}
	}
	if hdr.FirstChild == 0 {
		return
	}
	if hdr.ClipMode != ClipNone || v.sty(id).HasScroll {
		clipX0, clipY0, clipX1, clipY1 = vx0, vy0, vx1, vy1
	}
	if v.sty(id).HasScroll {
		sx, sy := v.scrollOffsetForLayout(id)
		worldX, worldY = worldX-sx, worldY-sy
	}
	for ch := hdr.FirstChild; ch != 0; ch = v.hdr(ch).NextSibling {
		v.walkAbsAndVisible(ch, absX, absY, worldX, worldY, clipX0, clipY0, clipX1, clipY1, vpW, vpH)
	}
}

func (v *View) computeNodeVisibleRect(id NodeID) geom.RectF {
	if id == 0 || int(id) >= v.nodeLen() || !v.hdr(id).isAlive() {
		return geom.RectF{}
	}
	r := v.box(id).Rect
	visX0, visY0, visX1, visY1 := float32(0), float32(0), r[2], r[3]
	var accX, accY float32
	for cur := id; cur != 0 && int(cur) < v.nodeLen(); {
		cr := v.box(cur).Rect
		visX0, visX1, accX = visX0+cr[0], visX1+cr[0], accX+cr[0]
		visY0, visY1, accY = visY0+cr[1], visY1+cr[1], accY+cr[1]
		p := v.hdr(cur).Parent
		if v.hdr(cur).Flags&nodeFlagPortal != 0 {
			break
		}
		if p != 0 && int(p) < v.nodeLen() {
			if v.sty(p).HasScroll {
				sx, sy := v.scrollOffsetForLayout(p)
				visX0, visX1, accX = visX0-sx, visX1-sx, accX-sx
				visY0, visY1, accY = visY0-sy, visY1-sy, accY-sy
			}
			if v.hdr(p).ClipMode != ClipNone || v.sty(p).HasScroll {
				pr := v.box(p).Rect
				visX0, visY0, visX1, visY1 = max(visX0, 0), max(visY0, 0), min(visX1, pr[2]), min(visY1, pr[3])
			}
		}
		cur = p
	}
	vpW, vpH := float32(v.lastResizeVP.W), float32(v.lastResizeVP.H)
	if vpW <= 0 && v.surf != nil {
		vp := v.surf.DIPViewport()
		vpW, vpH = float32(vp.W), float32(vp.H)
	}
	if vpW > 0 {
		visX0, visX1 = max(visX0, 0), min(visX1, vpW)
	}
	if vpH > 0 {
		visY0, visY1 = max(visY0, 0), min(visY1, vpH)
	}
	if visX1 <= visX0 || visY1 <= visY0 {
		return geom.RectF{}
	}
	return geom.RectF{X: float64(visX0 - accX), Y: float64(visY0 - accY), W: float64(visX1 - visX0), H: float64(visY1 - visY0)}
}

func (v *View) realizeDeferredAncestors(id NodeID) {
	if v == nil || id == 0 || int(id) >= v.nodeLen() {
		return
	}
	var topDef NodeID
	for cur := id; cur != 0 && int(cur) < v.nodeLen(); cur = v.hdr(cur).Parent {
		if v.hdr(cur).Flags&nodeFlagDeferredLayout != 0 {
			topDef = cur
		}
	}
	if topDef == 0 {
		return
	}
	vpW, vpH := float32(800), float32(600)
	if v.surf != nil {
		vp := v.surf.DIPViewport()
		vpW, vpH = max(float32(vp.W), 1), max(float32(vp.H), 1)
	}
	prevAct, prevTop, prevBot, prevSc := v.deferClipActive, v.deferWinTop, v.deferWinBot, v.deferScrollNode
	v.deferClipActive = false
	r := v.box(topDef).Rect
	v.hdr(topDef).Flags &^= nodeFlagDeferredLayout
	v.hdr(topDef).Dirty |= nodeDirtyLayout
	v.layoutNodeAt(topDef, r[0], r[1], r[2], r[3], true, true, false, v.parentRTL(topDef))
	v.updateNodeSubtreeAbsAndVisible(topDef, vpW, vpH)
	v.deferClipActive, v.deferWinTop, v.deferWinBot, v.deferScrollNode = prevAct, prevTop, prevBot, prevSc
}
