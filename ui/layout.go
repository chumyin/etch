package ui

import (
	"math"

	"github.com/ekesti/etch/gfx/text"
	"github.com/ekesti/etch/rt/engine"
)

func (v *View) layoutAll() {
	if v == nil || v.rootNode == 0 || !v.nodes[v.rootNode].isAlive() {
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
	v.layoutGen++
	if v.layoutGen == 0 {
		v.layoutGen = 1
	}

	root := &v.nodes[v.rootNode]
	rootRTL := v.surf != nil && v.surf.Env().RightToLeft
	sameViewport := v.lastLayoutW == w && v.lastLayoutH == h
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
		if int(bid) < len(v.nodes) {
			v.nodes[bid].dirty &^= nodeDirtyBoundary
		}
	}
	v.dirtyBoundaries = v.dirtyBoundaries[:0]
}

func (v *View) propagateDirtyBoundariesUp() {
	for _, bid := range v.dirtyBoundaries {
		if bid == 0 || int(bid) >= len(v.nodes) || !v.nodes[bid].isAlive() {
			continue
		}
		if v.nodes[bid].dirty&(nodeDirtyBuild|nodeDirtyLayout|nodeDirtySubtreeLayout) == 0 {
			continue
		}
		for p := v.nodes[bid].parent; p != 0 && int(p) < len(v.nodes); p = v.nodes[p].parent {
			pn := &v.nodes[p]
			if !pn.isAlive() || pn.dirty&nodeDirtySubtreeLayout != 0 {
				break
			}
			pn.dirty |= nodeDirtySubtreeLayout
		}
	}
}

func (v *View) nodeDepth(id NodeID) int {
	d := 0
	for p := v.nodes[id].parent; p != 0 && int(p) < len(v.nodes); p = v.nodes[p].parent {
		d++
	}
	return d
}

func (v *View) tryScopeLocalRelayout() bool {
	for _, scID := range v.rebuiltScopes {
		if int(scID) >= len(v.scopes) || !v.scopes[scID].alive {
			return false
		}
		node := v.scopes[scID].node
		if node == 0 || int(node) >= len(v.nodes) || !v.nodes[node].isAlive() {
			return false
		}
		clIdx := v.nodes[node].coldLayout
		if clIdx == 0 {
			return false
		}
		if v.coldLayouts[clIdx].memoFlags&memoValid == 0 {
			return false
		}
	}
	for _, scID := range v.rebuiltScopes {
		node := v.scopes[scID].node
		n := &v.nodes[node]
		if n.dirty&(nodeDirtyBuild|nodeDirtyLayout|nodeDirtySubtreeLayout) == 0 {
			continue
		}
		cl := v.coldLayouts[n.coldLayout]
		oldRect := n.rect
		v.layoutNodeAt(node, cl.memoX, cl.memoY, cl.memoAvailW, cl.memoAvailH, cl.memoFlags&memoForceW != 0, cl.memoFlags&memoForceH != 0, false, v.parentRTL(node))
		n = &v.nodes[node]
		newRect := n.rect
		n.rect[0] = oldRect[0]
		n.rect[1] = oldRect[1]
		if newRect[2] != oldRect[2] || newRect[3] != oldRect[3] {
			v.markNodeDirty(node, nodeDirtyBuild|nodeDirtyLayout|nodeDirtyCommit)
			return false
		}
	}
	for _, scID := range v.rebuiltScopes {
		node := v.scopes[scID].node
		for p := v.nodes[node].parent; p != 0 && int(p) < len(v.nodes); p = v.nodes[p].parent {
			pn := &v.nodes[p]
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
		if bid == 0 || int(bid) >= len(v.nodes) {
			continue
		}
		b := &v.nodes[bid]
		b.dirty &^= nodeDirtyBoundary
		if !b.isAlive() || b.dirty&(nodeDirtyBuild|nodeDirtyLayout|nodeDirtySubtreeLayout) == 0 {
			continue
		}
		oldRect := b.rect
		if b.coldLayout == 0 {
			if b.sizeKind(0) == SizeFixed && b.sizeKind(1) == SizeFixed && b.flags&nodeFlagRelayoutBound == 0 &&
				(b.sizeVal[0] == 0 || b.rect[2] > 0) && (b.sizeVal[1] == 0 || b.rect[3] > 0) {
				v.layoutNodeAt(bid, oldRect[0], oldRect[1], oldRect[2], oldRect[3], true, true, false, v.parentRTL(bid))
			} else {
				v.allocColdLayout(b)
				v.clearDirtyBoundaries()
				return false
			}
		} else {
			cl := v.coldLayouts[b.coldLayout]
			if cl.memoFlags&memoValid == 0 {
				v.clearDirtyBoundaries()
				return false
			}
			v.layoutNodeAt(bid, cl.memoX, cl.memoY, cl.memoAvailW, cl.memoAvailH, cl.memoFlags&memoForceW != 0, cl.memoFlags&memoForceH != 0, false, v.parentRTL(bid))
		}
		b = &v.nodes[bid]
		newRect := b.rect
		b.rect[0] = oldRect[0]
		b.rect[1] = oldRect[1]
		if newRect[2] != oldRect[2] || newRect[3] != oldRect[3] {
			// Boundary grew/shrank (e.g., manual RelayoutBoundary on Hug container): bubble once to root.
			v.markNodeDirty(bid, nodeDirtyLayout|nodeDirtyCommit)
			for p := b.parent; p != 0 && int(p) < len(v.nodes); p = v.nodes[p].parent {
				v.nodes[p].dirty |= nodeDirtySubtreeLayout
			}
			v.clearDirtyBoundaries()
			return false
		}
	}
	v.dirtyBoundaries = v.dirtyBoundaries[:0]
	return true
}

func (v *View) layoutNode(id NodeID, x, y, availW, availH float32, forceW, forceH bool) {
	v.layoutNodeAt(id, x, y, availW, availH, forceW, forceH, true, v.parentRTL(id))
}

func (v *View) resolveRTL(id NodeID, parentRTL bool) bool {
	switch v.nodes[id].dir() {
	case DirLTR:
		return false
	case DirRTL:
		return true
	default:
		return parentRTL
	}
}

func (v *View) parentRTL(id NodeID) bool {
	p := v.nodes[id].parent
	if p != 0 && int(p) < len(v.nodes) {
		return v.effectiveDir(p) == DirRTL
	}
	return v.surf != nil && v.surf.Env().RightToLeft
}

func (v *View) nodeContentInsets(id NodeID, rtl bool) Edge {
	n := &v.nodes[id]
	var e Edge
	if n.coldLayout != 0 {
		cl := &v.coldLayouts[n.coldLayout]
		e = cl.pad
		if cl.extraIdx != 0 && v.coldLayoutExtras[cl.extraIdx].flags&extraFlagLogicalPad != 0 && rtl {
			e.Left, e.Right = e.Right, e.Left
		}
	}
	if n.coldPaint != 0 {
		cp := &v.coldPaints[n.coldPaint]
		if cp.borderIdx != 0 {
			b := &v.coldBorders[cp.borderIdx].border
			if b.Sides != [4]float32{} {
				e.Top += max(b.Sides[0], 0)
				e.Right += max(b.Sides[1], 0)
				e.Bottom += max(b.Sides[2], 0)
				e.Left += max(b.Sides[3], 0)
			} else if b.Width > 0 {
				e.Top += b.Width
				e.Right += b.Width
				e.Bottom += b.Width
				e.Left += b.Width
			}
		}
	}
	return e
}

func (v *View) sizeLimits(id NodeID, availW, availH float32) (minW, maxW, minH, maxH, aspect float32) {
	maxW = math.MaxFloat32
	maxH = math.MaxFloat32
	n := &v.nodes[id]
	if n.coldLayout == 0 {
		return 0, maxW, 0, maxH, 0
	}
	exIdx := v.coldLayouts[n.coldLayout].extraIdx
	if exIdx == 0 {
		return 0, maxW, 0, maxH, 0
	}
	ex := &v.coldLayoutExtras[exIdx]
	switch ex.minW.Kind {
	case SizeFixed:
		minW = max(ex.minW.Val, 0)
	case SizePercent:
		minW = max(availW*ex.minW.Val, 0)
	}
	switch ex.minH.Kind {
	case SizeFixed:
		minH = max(ex.minH.Val, 0)
	case SizePercent:
		minH = max(availH*ex.minH.Val, 0)
	}
	switch ex.maxW.Kind {
	case SizeFixed:
		maxW = max(ex.maxW.Val, 0)
	case SizePercent:
		maxW = max(availW*ex.maxW.Val, 0)
	}
	switch ex.maxH.Kind {
	case SizeFixed:
		maxH = max(ex.maxH.Val, 0)
	case SizePercent:
		maxH = max(availH*ex.maxH.Val, 0)
	}
	if maxW < minW {
		maxW = minW
	}
	if maxH < minH {
		maxH = minH
	}
	return minW, maxW, minH, maxH, ex.aspect
}

func clampConstraintSize(w, h, minW, maxW, minH, maxH, aspect float32, wFixed, hFixed bool) (float32, float32) {
	if aspect > 0 {
		if wFixed && !hFixed {
			h = w / aspect
		} else if hFixed && !wFixed {
			w = h * aspect
		} else if !wFixed && !hFixed && h > 0 {
			w = h * aspect
		}
	}
	w = min(max(w, minW), maxW)
	h = min(max(h, minH), maxH)
	return w, h
}

func (v *View) layoutNodeAt(id NodeID, x, y, availW, availH float32, forceW, forceH, markPosDirty, parentRTL bool) {
	n := &v.nodes[id]

	if n.isCollapsed() {
		v.setNodeRectLayout(id, x, y, 0, 0, markPosDirty)
		v.nodes[id].dirty &^= nodeDirtyLayout | nodeDirtySubtreeLayout
		return
	}

	if n.firstChild == 0 && n.coldLayout == 0 && n.coldPaint == 0 && n.layoutFlags == 0 &&
		n.kind != nodeText && n.kind != nodeScope {
		var w, h float32
		if forceW {
			w = max(availW, 0)
		} else {
			w = resolveAxis(n.sizeAt(0), availW, false)
		}
		if forceH {
			h = max(availH, 0)
		} else {
			h = resolveAxis(n.sizeAt(1), availH, false)
		}
		v.setNodeRectLayout(id, x, y, w, h, markPosDirty)
		v.nodes[id].dirty &^= nodeDirtyLayout | nodeDirtySubtreeLayout
		return
	}

	rtl := v.resolveRTL(id, parentRTL)
	wasClean := n.dirty&(nodeDirtyBuild|nodeDirtyLayout|nodeDirtySubtreeLayout) == 0

	if n.coldLayout != 0 {
		cl := &v.coldLayouts[n.coldLayout]
		if n.flags&nodeFlagExplicitPos != 0 {
			x, y = cl.posX, cl.posY
		}
		if n.dirty&(nodeDirtyBuild|nodeDirtyLayout|nodeDirtySubtreeLayout) == 0 &&
			cl.memoFlags&memoValid != 0 &&
			cl.memoX == x && cl.memoY == y &&
			cl.memoAvailW == availW && cl.memoAvailH == availH &&
			(cl.memoFlags&memoForceW != 0) == forceW &&
			(cl.memoFlags&memoForceH != 0) == forceH &&
			(cl.memoFlags&memoRTL != 0) == rtl {
			v.setNodeRectLayout(id, x, y, n.rect[2], n.rect[3], markPosDirty)
			return
		}
	}

	var insets Edge
	if n.coldLayout != 0 || n.coldPaint != 0 {
		insets = v.nodeContentInsets(id, rtl)
	}
	var minW, minH, aspect float32
	maxW, maxH := float32(math.MaxFloat32), float32(math.MaxFloat32)
	if n.coldLayout != 0 {
		minW, maxW, minH, maxH, aspect = v.sizeLimits(id, availW, availH)
	}

	szW := n.sizeAt(0)
	szH := n.sizeAt(1)
	wFixed := forceW || szW.Kind == SizeFixed || szW.Kind == SizePercent || szW.Kind == SizeFill
	hFixed := forceH || szH.Kind == SizeFixed || szH.Kind == SizePercent || szH.Kind == SizeFill

	var w, h float32
	if forceW {
		w = max(availW, 0)
	} else {
		w = resolveAxis(szW, availW, false)
	}
	if forceH {
		h = max(availH, 0)
	} else {
		h = resolveAxis(szH, availH, false)
	}
	if wFixed {
		w = min(max(w, minW), maxW)
	}
	if hFixed {
		h = min(max(h, minH), maxH)
	}
	if aspect > 0 {
		if wFixed && !hFixed {
			h = min(max(w/aspect, minH), maxH)
			hFixed = true
		} else if hFixed && !wFixed {
			w = min(max(h*aspect, minW), maxW)
			wFixed = true
		}
	}

	var baseline float32
	hasFloat := false
	var scrollAxes ScrollAxes
	if n.layoutFlags&layoutFlagScroll != 0 && n.coldLayout != 0 && v.coldLayouts[n.coldLayout].scrollIdx != 0 {
		scrollAxes = v.coldScrolls[v.coldLayouts[n.coldLayout].scrollIdx].axes
	}
	scrollH := scrollAxes&ScrollHorizontal != 0
	scrollV := scrollAxes&ScrollVertical != 0
	const scrollUnbounded = float32(1e6)
	var contentW, contentH float32

	switch n.kind {
	case nodeText:
		textAvailW := max(availW, 0)
		if wFixed {
			textAvailW = w
		} else if maxW < textAvailW {
			textAvailW = maxW
		}
		innerTW := max(textAvailW-insets.Left-insets.Right, 0)
		mw, mh, tBase := v.measureTextNodeBase(id, innerTW, rtl)
		if !wFixed {
			w = mw + insets.Left + insets.Right
		}
		if !hFixed {
			h = mh + insets.Top + insets.Bottom
		}
		w, h = clampConstraintSize(w, h, minW, maxW, minH, maxH, aspect, wFixed, hFixed)
		contentW, contentH = w, h
		baseline = insets.Top + tBase
		v.setNodeRectLayout(id, x, y, w, h, markPosDirty)

	case nodeRow, nodeCol:
		horizontal := n.kind == nodeRow
		hugW := !wFixed
		hugH := !hFixed
		availInnerW := max(min(availW, maxW)-insets.Left-insets.Right, 0)
		availInnerH := max(min(availH, maxH)-insets.Top-insets.Bottom, 0)
		innerW := max(w-insets.Left-insets.Right, 0)
		innerH := max(h-insets.Top-insets.Bottom, 0)
		if hugW {
			innerW = availInnerW
		}
		if hugH {
			innerH = availInnerH
		}
		linInnerW, linInnerH := innerW, innerH
		if scrollH {
			linInnerW = scrollUnbounded
		}
		if scrollV {
			linInnerH = scrollUnbounded
		}
		var usedMain, maxCross, childBase float32
		usedMain, maxCross, childBase, hasFloat = v.layoutLinear(id, horizontal, rtl, insets, linInnerW, linInnerH, hugW || scrollH, hugH || scrollV)
		if horizontal {
			contentW = usedMain + insets.Left + insets.Right
			contentH = maxCross + insets.Top + insets.Bottom
		} else {
			contentW = maxCross + insets.Left + insets.Right
			contentH = usedMain + insets.Top + insets.Bottom
		}
		if hugW {
			w = contentW
		}
		if hugH {
			h = contentH
		}
		w, h = clampConstraintSize(w, h, minW, maxW, minH, maxH, aspect, wFixed, hFixed)
		baseline = childBase
		v.setNodeRectLayout(id, x, y, w, h, markPosDirty)

	case nodeWrap:
		hugW := !wFixed
		hugH := !hFixed
		availInnerW := max(min(availW, maxW)-insets.Left-insets.Right, 0)
		availInnerH := max(min(availH, maxH)-insets.Top-insets.Bottom, 0)
		innerW := max(w-insets.Left-insets.Right, 0)
		innerH := max(h-insets.Top-insets.Bottom, 0)
		if hugW {
			innerW = availInnerW
		}
		if hugH {
			innerH = availInnerH
		}
		wrapInnerW, wrapInnerH := innerW, innerH
		if scrollH {
			wrapInnerW = scrollUnbounded
		}
		if scrollV {
			wrapInnerH = scrollUnbounded
		}
		var usedW, usedH, childBase float32
		usedW, usedH, childBase, hasFloat = v.layoutWrap(id, rtl, insets, wrapInnerW, wrapInnerH, hugW || scrollH, hugH || scrollV)
		contentW = usedW + insets.Left + insets.Right
		contentH = usedH + insets.Top + insets.Bottom
		if hugW {
			w = contentW
		}
		if hugH {
			h = contentH
		}
		w, h = clampConstraintSize(w, h, minW, maxW, minH, maxH, aspect, wFixed, hFixed)
		baseline = childBase
		v.setNodeRectLayout(id, x, y, w, h, markPosDirty)

	case nodeGrid:
		hugW := !wFixed
		hugH := !hFixed
		availInnerW := max(min(availW, maxW)-insets.Left-insets.Right, 0)
		availInnerH := max(min(availH, maxH)-insets.Top-insets.Bottom, 0)
		innerW := max(w-insets.Left-insets.Right, 0)
		innerH := max(h-insets.Top-insets.Bottom, 0)
		if hugW {
			innerW = availInnerW
		}
		if hugH {
			innerH = availInnerH
		}
		gridInnerW, gridInnerH := innerW, innerH
		if scrollH {
			gridInnerW = scrollUnbounded
		}
		if scrollV {
			gridInnerH = scrollUnbounded
		}
		var usedW, usedH, childBase float32
		usedW, usedH, childBase, hasFloat = v.layoutGrid(id, rtl, insets, gridInnerW, gridInnerH, hugW || scrollH, hugH || scrollV)
		contentW = usedW + insets.Left + insets.Right
		contentH = usedH + insets.Top + insets.Bottom
		if hugW {
			w = contentW
		}
		if hugH {
			h = contentH
		}
		w, h = clampConstraintSize(w, h, minW, maxW, minH, maxH, aspect, wFixed, hFixed)
		baseline = childBase
		v.setNodeRectLayout(id, x, y, w, h, markPosDirty)

	default: // nodeBox, nodeZStack, nodeScope, nodeSpacer
		hugW := !wFixed
		hugH := !hFixed
		availInnerW := max(min(availW, maxW)-insets.Left-insets.Right, 0)
		availInnerH := max(min(availH, maxH)-insets.Top-insets.Bottom, 0)
		innerW := max(w-insets.Left-insets.Right, 0)
		innerH := max(h-insets.Top-insets.Bottom, 0)
		if hugW {
			innerW = availInnerW
		}
		if hugH {
			innerH = availInnerH
		}
		childInnerW, childInnerH := innerW, innerH
		if scrollH {
			childInnerW = scrollUnbounded
		}
		if scrollV {
			childInnerH = scrollUnbounded
		}
		if n.layoutFlags&layoutFlagCustom != 0 && n.coldLayout != 0 && v.coldLayouts[n.coldLayout].hookIdx != 0 {
			if custom := v.nodeHooks[v.coldLayouts[n.coldLayout].hookIdx].custom; custom != nil {
				var usedW, usedH, childBase float32
				usedW, usedH, childBase, hasFloat = v.layoutCustom(id, custom, rtl, insets, childInnerW, childInnerH, hugW || scrollH, hugH || scrollV, false)
				contentW = usedW + insets.Left + insets.Right
				contentH = usedH + insets.Top + insets.Bottom
				if hugW {
					w = contentW
				}
				if hugH {
					h = contentH
				}
				w, h = clampConstraintSize(w, h, minW, maxW, minH, maxH, aspect, wFixed, hFixed)
				baseline = childBase
				v.setNodeRectLayout(id, x, y, w, h, markPosDirty)
				break
			}
		}
		maxR, maxB := insets.Left, insets.Top
		isScope := n.kind == nodeScope
		alignBox := n.kind == nodeZStack || n.kind == nodeBox
		crossAl := n.crossAlign()
		mainAl := n.mainAlign()
		firstBase := float32(-1)
		scratchBase := len(v.layoutChildScratch)
		for ch := n.firstChild; ch != 0; ch = v.nodes[ch].nextSibling {
			cn := &v.nodes[ch]
			if cn.isCollapsed() {
				v.layoutNodeAt(ch, insets.Left, insets.Top, 0, 0, true, true, true, rtl)
				continue
			}
			if cn.isFloat() {
				hasFloat = true
				continue
			}
			effW := v.effectiveAxis(ch, 0)
			effH := v.effectiveAxis(ch, 1)
			cfw := (!scrollH && effW.Kind == SizeFill) || (isScope && forceW && (effW.Kind == SizeAuto || effW.Kind == SizeFill))
			cfh := (!scrollV && effH.Kind == SizeFill) || (isScope && forceH && (effH.Kind == SizeAuto || effH.Kind == SizeFill))
			markPos := !alignBox || cn.flags&nodeFlagExplicitPos != 0
			px, py := cn.rect[0], cn.rect[1]
			v.layoutNodeAt(ch, insets.Left, insets.Top, childInnerW, childInnerH, cfw, cfh, markPos, rtl)
			if alignBox && !markPos {
				v.layoutChildScratch = append(v.layoutChildScratch, layoutChildItem{id: ch, x: px, y: py})
			}
			cr := v.nodes[ch].rect
			if cr[0]+cr[2] > maxR {
				maxR = cr[0] + cr[2]
			}
			if cr[1]+cr[3] > maxB {
				maxB = cr[1] + cr[3]
			}
			if firstBase < 0 {
				if cb := v.nodeBaseline(ch); cb > 0 {
					firstBase = cr[1] + cb
				}
			}
		}
		contentW = maxR + insets.Right
		contentH = maxB + insets.Bottom
		if hugW {
			w = contentW
		}
		if hugH {
			h = contentH
		}
		w, h = clampConstraintSize(w, h, minW, maxW, minH, maxH, aspect, wFixed, hFixed)

		// Align non-float children within final inner bounds for Box/ZStack when Align/AlignSelf is set.
		finInnerW := max(w-insets.Left-insets.Right, 0)
		finInnerH := max(h-insets.Top-insets.Bottom, 0)
		if alignBox {
			boxItems := v.layoutChildScratch[scratchBase:]
			firstBase = -1
			for i := range boxItems {
				it := &boxItems[i]
				ch := it.id
				cn := &v.nodes[ch]
				axH := mainAl
				axV := crossAl
				if sa, ok := cn.alignSelf(); ok {
					axH = sa
					axV = sa
				}
				if rtl {
					switch axH {
					case AlignStart:
						axH = AlignEnd
					case AlignEnd:
						axH = AlignStart
					}
				}
				nx, ny := insets.Left, insets.Top
				if cw := cn.rect[2]; cw < finInnerW {
					switch axH {
					case AlignCenter:
						nx = insets.Left + (finInnerW-cw)*0.5
					case AlignEnd:
						nx = insets.Left + (finInnerW - cw)
					}
				}
				if chH := cn.rect[3]; chH < finInnerH {
					switch axV {
					case AlignCenter:
						ny = insets.Top + (finInnerH-chH)*0.5
					case AlignEnd:
						ny = insets.Top + (finInnerH - chH)
					}
				}
				cn.rect[0] = nx
				cn.rect[1] = ny
				if firstBase < 0 {
					if cb := v.nodeBaseline(ch); cb > 0 {
						firstBase = ny + cb
					}
				}
				if markPosDirty || nx != it.x || ny != it.y {
					v.markLayoutCommitDirty(ch)
				}
			}
			v.layoutChildScratch = v.layoutChildScratch[:scratchBase]
		}
		if firstBase >= 0 {
			baseline = firstBase
		}
		v.setNodeRectLayout(id, x, y, w, h, markPosDirty)
	}

	if hasFloat {
		v.layoutFloats(id, n.rect[2], n.rect[3], rtl)
	}
	if scrollAxes != 0 {
		v.syncScrollLayoutState(id, max(contentW, n.rect[2]), max(contentH, n.rect[3]), n.rect[2], n.rect[3])
	}

	n = &v.nodes[id]
	n.dirty &^= nodeDirtyLayout | nodeDirtySubtreeLayout
	needMemo := n.coldLayout != 0 || n.kind == nodeText || n.kind == nodeScope ||
		n.flags&nodeFlagRelayoutBound != 0 || baseline > 0 ||
		(wasClean && v.layoutGen > 1 && n.firstChild != 0)
	if needMemo {
		cl := v.allocColdLayout(n)
		mf := memoValid
		if forceW {
			mf |= memoForceW
		}
		if forceH {
			mf |= memoForceH
		}
		if rtl {
			mf |= memoRTL
		}
		cl.memoX = x
		cl.memoY = y
		cl.memoAvailW = availW
		cl.memoAvailH = availH
		cl.memoFlags = mf
		cl.baseline = baseline
		v.storeMeasureCacheSlot(cl, availW, availH, n.rect[2], n.rect[3], baseline, mf)
	}
}

func (v *View) nodeBaseline(id NodeID) float32 {
	n := &v.nodes[id]
	if n.coldLayout != 0 {
		if b := v.coldLayouts[n.coldLayout].baseline; b > 0 {
			return b
		}
	}
	return 0
}

func (v *View) effectiveAxis(id NodeID, axis int) Size {
	n := &v.nodes[id]
	sz := n.sizeAt(axis)
	if sz.Kind != SizeAuto || n.kind != nodeScope {
		return sz
	}
	return v.effectiveAxisSlow(id, axis)
}

func (v *View) effectiveAxisSlow(cur NodeID, axis int) Size {
	for cur != 0 {
		n := &v.nodes[cur]
		sz := n.sizeAt(axis)
		if sz.Kind != SizeAuto || n.kind != nodeScope || n.firstChild == 0 || v.nodes[n.firstChild].nextSibling != 0 {
			return sz
		}
		cur = n.firstChild
	}
	return Size{}
}

func (v *View) nodeShrinkWeight(id NodeID) float32 {
	n := &v.nodes[id]
	if s, ok := n.shrinkInline(); ok {
		return s
	}
	if n.coldLayout != 0 {
		if exIdx := v.coldLayouts[n.coldLayout].extraIdx; exIdx != 0 {
			ex := &v.coldLayoutExtras[exIdx]
			if ex.flags&extraFlagShrink != 0 {
				return ex.shrink
			}
		}
	}
	return 0
}

func (v *View) layoutLinear(parent NodeID, horizontal, rtl bool, insets Edge, innerW, innerH float32, hugW, hugH bool) (usedMain, maxCross, outBaseline float32, hasFloat bool) {
	n := &v.nodes[parent]
	var gap float32
	if n.coldLayout != 0 {
		if horizontal {
			gap = v.coldLayouts[n.coldLayout].gap[0]
		} else {
			gap = v.coldLayouts[n.coldLayout].gap[1]
		}
	}
	mainAl := n.mainAlign()
	crossAl := n.crossAlign()

	availMain, availCross := innerW, innerH
	hugMain := hugW
	hugCross := hugH
	if !horizontal {
		availMain, availCross = innerH, innerW
		hugMain, hugCross = hugH, hugW
	}

	if hugMain {
		return v.layoutLinearHugMain(parent, horizontal, rtl, insets, innerW, innerH, availMain, availCross, hugCross, gap, crossAl)
	}

	baseIdx := len(v.layoutChildScratch)

	var fixedSum, totalFlex float32
	hasShrink := false
	for ch := n.firstChild; ch != 0; ch = v.nodes[ch].nextSibling {
		cn := &v.nodes[ch]
		if cn.isCollapsed() {
			v.layoutNodeAt(ch, 0, 0, 0, 0, true, true, true, rtl)
			continue
		}
		if cn.isFloat() {
			hasFloat = true
			continue
		}
		mainAxis := v.effectiveAxis(ch, 0)
		crossAxis := v.effectiveAxis(ch, 1)
		if !horizontal {
			mainAxis, crossAxis = crossAxis, mainAxis
		}
		var cMinW, cMinH, cAspect float32
		cMaxW, cMaxH := float32(math.MaxFloat32), float32(math.MaxFloat32)
		var shrinkW float32
		if s, ok := cn.shrinkInline(); ok {
			shrinkW = s
		} else if cn.coldLayout != 0 {
			shrinkW = v.nodeShrinkWeight(ch)
		}
		if cn.coldLayout != 0 && v.coldLayouts[cn.coldLayout].extraIdx != 0 {
			cMinW, cMaxW, cMinH, cMaxH, cAspect = v.sizeLimits(ch, innerW, innerH)
		}
		mMin, mMax := cMinW, cMaxW
		cMin, cMax := cMinH, cMaxH
		if !horizontal {
			mMin, mMax = cMinH, cMaxH
			cMin, cMax = cMinW, cMaxW
		}

		it := layoutChildItem{
			id:       ch,
			mainMin:  mMin,
			mainMax:  mMax,
			crossMin: cMin,
			crossMax: cMax,
			shrinkW:  shrinkW,
		}

		if mainAxis.Kind == SizeFill {
			it.flexW = mainAxis.Val
			if it.shrinkW == 0 {
				it.shrinkW = mainAxis.Val
			}
			it.mainSize = mMin
			totalFlex += it.flexW
			fixedSum += it.mainSize
		} else if mainAxis.Kind == SizeFixed || mainAxis.Kind == SizePercent {
			sz := resolveAxis(mainAxis, availMain, false)
			it.mainSize = min(max(sz, mMin), mMax)
			fixedSum += it.mainSize
		} else {
			if cn.firstChild == 0 && cn.coldLayout == 0 && cn.coldPaint == 0 && cn.layoutFlags == 0 &&
				cn.kind != nodeText && cn.kind != nodeScope {
				it.mainSize = 0
			} else {
				mw, mh, _ := v.measureNode(ch, innerW, innerH, false, false, rtl)
				if horizontal {
					it.mainSize = min(max(mw, mMin), mMax)
				} else {
					it.mainSize = min(max(mh, mMin), mMax)
				}
				if cAspect > 0 && (crossAxis.Kind == SizeFixed || crossAxis.Kind == SizePercent) {
					cv := min(max(resolveAxis(crossAxis, availCross, false), cMin), cMax)
					if horizontal {
						it.mainSize = min(max(cv*cAspect, mMin), mMax)
					} else {
						it.mainSize = min(max(cv/cAspect, mMin), mMax)
					}
				}
			}
			fixedSum += it.mainSize
		}
		if it.shrinkW > 0 {
			hasShrink = true
		}
		v.layoutChildScratch = append(v.layoutChildScratch, it)
	}

	items := v.layoutChildScratch[baseIdx:]
	if len(items) == 0 {
		v.layoutChildScratch = v.layoutChildScratch[:baseIdx]
		return 0, 0, 0, hasFloat
	}

	totalGaps := float32(0)
	if len(items) > 1 && gap > 0 {
		totalGaps = gap * float32(len(items)-1)
	}

	// Freeze-and-redistribute flex loop for both surplus (Fill) and deficit (Shrink) clamping.
	rem := availMain - fixedSum - totalGaps
	if totalFlex > 0 && rem > 1e-4 {
		for iter := 0; iter < len(items); iter++ {
			flexSum := float32(0)
			for i := range items {
				if !items[i].frozen && items[i].flexW > 0 {
					flexSum += items[i].flexW
				}
			}
			if flexSum <= 0 || rem <= 1e-4 {
				break
			}
			clampedAny := false
			for i := range items {
				it := &items[i]
				if it.frozen || it.flexW <= 0 {
					continue
				}
				alloc := it.mainMin + rem*(it.flexW/flexSum)
				if alloc > it.mainMax {
					rem -= it.mainMax - it.mainMin
					it.mainSize = it.mainMax
					it.frozen = true
					clampedAny = true
				}
			}
			if !clampedAny {
				for i := range items {
					it := &items[i]
					if !it.frozen && it.flexW > 0 {
						it.mainSize = it.mainMin + rem*(it.flexW/flexSum)
					}
				}
				break
			}
		}
	} else if hasShrink && rem < -1e-4 {
		deficit := -rem
		for iter := 0; iter < len(items); iter++ {
			shrinkSum := float32(0)
			for i := range items {
				if !items[i].frozen && items[i].shrinkW > 0 && items[i].mainSize > items[i].mainMin {
					shrinkSum += items[i].shrinkW
				}
			}
			if shrinkSum <= 0 || deficit <= 1e-4 {
				break
			}
			clampedAny := false
			for i := range items {
				it := &items[i]
				if it.frozen || it.shrinkW <= 0 || it.mainSize <= it.mainMin {
					continue
				}
				cut := deficit * (it.shrinkW / shrinkSum)
				if it.mainSize-cut <= it.mainMin {
					deficit -= it.mainSize - it.mainMin
					it.mainSize = it.mainMin
					it.frozen = true
					clampedAny = true
				}
			}
			if !clampedAny {
				for i := range items {
					it := &items[i]
					if !it.frozen && it.shrinkW > 0 && it.mainSize > it.mainMin {
						it.mainSize -= deficit * (it.shrinkW / shrinkSum)
					}
				}
				break
			}
		}
	}

	// Place & lay out children along main axis, measuring cross & baseline.
	startMain := insets.Left
	startCross := insets.Top
	if !horizontal {
		startMain = insets.Top
		startCross = insets.Left
	}

	var maxAscentBase, maxDescentBase float32
	hasBaselineChild := false
	needPass3 := rtl || mainAl != AlignStart || (crossAl != AlignStart && crossAl != AlignStretch)

	pos := startMain
	for i := range items {
		it := &items[i]
		if i > 0 {
			pos += gap
		}
		cn := &v.nodes[it.id]
		ca := crossAl
		if sa, ok := cn.alignSelf(); ok {
			ca = sa
			if ca != AlignStart && ca != AlignStretch {
				needPass3 = true
			}
		}
		crossAxis := v.effectiveAxis(it.id, 1)
		if !horizontal {
			crossAxis = v.effectiveAxis(it.id, 0)
		}
		crossFill := crossAxis.Kind == SizeFill || (ca == AlignStretch && crossAxis.Kind == SizeAuto)

		prevRect := cn.rect
		if horizontal {
			v.layoutNodeAt(it.id, pos, startCross, it.mainSize, innerH, true, crossFill, !needPass3, rtl)
		} else {
			v.layoutNodeAt(it.id, startCross, pos, innerW, it.mainSize, crossFill, true, !needPass3, rtl)
		}

		cr := v.nodes[it.id].rect
		rawBase := v.nodeBaseline(it.id)
		if horizontal {
			it.mainSize = cr[2]
			it.crossSz = cr[3]
			it.baseline = rawBase
			if it.baseline <= 0 {
				it.baseline = cr[3]
			}
		} else {
			it.mainSize = cr[3]
			it.crossSz = cr[2]
			it.baseline = rawBase
		}
		if horizontal && ca == AlignBaseline {
			hasBaselineChild = true
			needPass3 = true
			if it.baseline > maxAscentBase {
				maxAscentBase = it.baseline
			}
			if remDesc := it.crossSz - it.baseline; remDesc > maxDescentBase {
				maxDescentBase = remDesc
			}
		} else if it.crossSz > maxCross {
			maxCross = it.crossSz
		}
		if i == 0 && !hasBaselineChild && rawBase > 0 {
			outBaseline = cr[1] + rawBase
		}

		it.x = prevRect[0]
		it.y = prevRect[1]
		it.frozen = prevRect[2] != cr[2] || prevRect[3] != cr[3]

		pos += it.mainSize
	}

	if hasBaselineChild {
		if totalBaseH := maxAscentBase + maxDescentBase; totalBaseH > maxCross {
			maxCross = totalBaseH
		}
		outBaseline = insets.Top + maxAscentBase
	}

	rawUsedMain := pos - startMain
	usedMain = rawUsedMain

	if !needPass3 {
		v.layoutChildScratch = v.layoutChildScratch[:baseIdx]
		return usedMain, maxCross, outBaseline, hasFloat
	}

	finalCrossAvail := availCross
	if hugCross {
		finalCrossAvail = maxCross
	}

	// Main-axis justification (Start/Center/End/SpaceBetween/Around/Evenly).
	extraMain := max(availMain-rawUsedMain, 0)
	var leadExtra, stepExtra float32
	switch mainAl {
	case AlignCenter:
		leadExtra = extraMain * 0.5
	case AlignEnd:
		leadExtra = extraMain
	case AlignSpaceBetween:
		if len(items) > 1 {
			stepExtra = extraMain / float32(len(items)-1)
		}
	case AlignSpaceAround:
		if len(items) > 0 {
			s := extraMain / float32(len(items))
			leadExtra = s * 0.5
			stepExtra = s
		}
	case AlignSpaceEvenly:
		if len(items) > 0 {
			s := extraMain / float32(len(items)+1)
			leadExtra = s
			stepExtra = s
		}
	}

	curMain := startMain + leadExtra
	finalMainExtent := availMain
	for i := range items {
		it := &items[i]
		if i > 0 {
			curMain += gap + stepExtra
		}
		cn := &v.nodes[it.id]
		ca := crossAl
		if sa, ok := cn.alignSelf(); ok {
			ca = sa
		}
		if rtl && !horizontal {
			switch ca {
			case AlignStart:
				ca = AlignEnd
			case AlignEnd:
				ca = AlignStart
			}
		}

		var crossOff float32
		if horizontal && ca == AlignBaseline {
			crossOff = maxAscentBase - it.baseline
		} else if it.crossSz < finalCrossAvail {
			switch ca {
			case AlignCenter:
				crossOff = (finalCrossAvail - it.crossSz) * 0.5
			case AlignEnd:
				crossOff = finalCrossAvail - it.crossSz
			}
		}

		px, py := curMain, startCross+crossOff
		if !horizontal {
			px, py = startCross+crossOff, curMain
		}
		if horizontal && rtl {
			px = insets.Left + (finalMainExtent - (curMain - insets.Left + it.mainSize))
		}
		cn.rect[0] = px
		cn.rect[1] = py
		if i == 0 && !hasBaselineChild {
			if b0 := v.nodeBaseline(it.id); b0 > 0 {
				outBaseline = py + b0
			}
		}
		if it.frozen || cn.rect[0] != it.x || cn.rect[1] != it.y {
			v.markLayoutCommitDirty(it.id)
		}
		curMain += it.mainSize
	}

	v.layoutChildScratch = v.layoutChildScratch[:baseIdx]
	return usedMain, maxCross, outBaseline, hasFloat
}

// layoutLinearHugMain lays out wrap-content linear containers in one direct pass
// without a speculative pre-measure walk (neither fill-grow nor shrink can fire when hugMain is true).
func (v *View) layoutLinearHugMain(parent NodeID, horizontal, rtl bool, insets Edge, innerW, innerH, availMain, availCross float32, hugCross bool, gap float32, crossAl Align) (usedMain, maxCross, outBaseline float32, hasFloat bool) {
	n := &v.nodes[parent]
	startMain := insets.Left
	startCross := insets.Top
	if !horizontal {
		startMain = insets.Top
		startCross = insets.Left
	}

	needFixup := rtl || (crossAl != AlignStart && crossAl != AlignStretch)
	baseIdx := len(v.layoutChildScratch)
	var maxAscentBase, maxDescentBase float32
	hasBaselineChild := false
	pos := startMain
	visCount := 0

	for ch := n.firstChild; ch != 0; ch = v.nodes[ch].nextSibling {
		cn := &v.nodes[ch]
		if cn.isCollapsed() {
			v.layoutNodeAt(ch, 0, 0, 0, 0, true, true, true, rtl)
			continue
		}
		if cn.isFloat() {
			hasFloat = true
			continue
		}
		if visCount > 0 {
			pos += gap
		}

		ca := crossAl
		if sa, ok := cn.alignSelf(); ok {
			ca = sa
			if !needFixup && ca != AlignStart && ca != AlignStretch {
				needFixup = true
				for prev := n.firstChild; prev != ch; prev = v.nodes[prev].nextSibling {
					pn := &v.nodes[prev]
					if pn.isCollapsed() || pn.isFloat() {
						continue
					}
					pr := pn.rect
					pMain, pCross := pr[2], pr[3]
					if !horizontal {
						pMain, pCross = pr[3], pr[2]
					}
					pb := v.nodeBaseline(prev)
					if horizontal && pb <= 0 {
						pb = pr[3]
					}
					v.layoutChildScratch = append(v.layoutChildScratch, layoutChildItem{
						id:       prev,
						mainSize: pMain,
						crossSz:  pCross,
						baseline: pb,
						x:        pr[0],
						y:        pr[1],
					})
				}
			}
		}

		mainAxis := v.effectiveAxis(ch, 0)
		crossAxis := v.effectiveAxis(ch, 1)
		if !horizontal {
			mainAxis, crossAxis = crossAxis, mainAxis
		}
		crossFill := crossAxis.Kind == SizeFill || (ca == AlignStretch && crossAxis.Kind == SizeAuto)

		var cMinW, cMinH, cAspect float32
		cMaxW, cMaxH := float32(math.MaxFloat32), float32(math.MaxFloat32)
		hasExtra := cn.coldLayout != 0 && v.coldLayouts[cn.coldLayout].extraIdx != 0
		if hasExtra {
			cMinW, cMaxW, cMinH, cMaxH, cAspect = v.sizeLimits(ch, innerW, innerH)
		}
		mMin, mMax := cMinW, cMaxW
		cMin, cMax := cMinH, cMaxH
		if !horizontal {
			mMin, mMax = cMinH, cMaxH
			cMin, cMax = cMinW, cMaxW
		}

		prevRect := cn.rect
		childX, childY := pos, startCross
		if !horizontal {
			childX, childY = startCross, pos
		}

		if mainAxis.Kind == SizeFixed || mainAxis.Kind == SizePercent {
			sz := resolveAxis(mainAxis, availMain, false)
			mainSz := min(max(sz, mMin), mMax)
			if horizontal {
				v.layoutNodeAt(ch, childX, childY, mainSz, innerH, true, crossFill, !needFixup, rtl)
			} else {
				v.layoutNodeAt(ch, childX, childY, innerW, mainSz, crossFill, true, !needFixup, rtl)
			}
		} else if mainAxis.Kind == SizeFill {
			if horizontal {
				v.layoutNodeAt(ch, childX, childY, mMin, innerH, true, crossFill, !needFixup, rtl)
			} else {
				v.layoutNodeAt(ch, childX, childY, innerW, mMin, crossFill, true, !needFixup, rtl)
			}
		} else if hasExtra {
			mw, mh, _ := v.measureNode(ch, innerW, innerH, false, false, rtl)
			var mainSz float32
			if horizontal {
				mainSz = min(max(mw, mMin), mMax)
			} else {
				mainSz = min(max(mh, mMin), mMax)
			}
			if cAspect > 0 && (crossAxis.Kind == SizeFixed || crossAxis.Kind == SizePercent) {
				cv := min(max(resolveAxis(crossAxis, availCross, false), cMin), cMax)
				if horizontal {
					mainSz = min(max(cv*cAspect, mMin), mMax)
				} else {
					mainSz = min(max(cv/cAspect, mMin), mMax)
				}
			}
			if horizontal {
				v.layoutNodeAt(ch, childX, childY, mainSz, innerH, true, crossFill, !needFixup, rtl)
			} else {
				v.layoutNodeAt(ch, childX, childY, innerW, mainSz, crossFill, true, !needFixup, rtl)
			}
		} else {
			if horizontal {
				v.layoutNodeAt(ch, childX, childY, innerW, innerH, false, crossFill, !needFixup, rtl)
			} else {
				v.layoutNodeAt(ch, childX, childY, innerW, innerH, crossFill, false, !needFixup, rtl)
			}
		}

		cr := v.nodes[ch].rect
		var cMain, cCross float32
		if horizontal {
			cMain, cCross = cr[2], cr[3]
		} else {
			cMain, cCross = cr[3], cr[2]
		}
		rawBase := v.nodeBaseline(ch)
		itemBase := rawBase
		if horizontal && itemBase <= 0 {
			itemBase = cr[3]
		}
		if horizontal && ca == AlignBaseline {
			hasBaselineChild = true
			if itemBase > maxAscentBase {
				maxAscentBase = itemBase
			}
			if remDesc := cCross - itemBase; remDesc > maxDescentBase {
				maxDescentBase = remDesc
			}
		} else if cCross > maxCross {
			maxCross = cCross
		}
		if visCount == 0 && !hasBaselineChild && rawBase > 0 {
			outBaseline = cr[1] + rawBase
		}
		if needFixup {
			v.layoutChildScratch = append(v.layoutChildScratch, layoutChildItem{
				id:       ch,
				mainSize: cMain,
				crossSz:  cCross,
				baseline: itemBase,
				x:        prevRect[0],
				y:        prevRect[1],
				frozen:   prevRect[2] != cr[2] || prevRect[3] != cr[3],
			})
		}

		pos += cMain
		visCount++
	}

	if visCount == 0 {
		v.layoutChildScratch = v.layoutChildScratch[:baseIdx]
		return 0, 0, 0, hasFloat
	}

	if hasBaselineChild {
		if totalBaseH := maxAscentBase + maxDescentBase; totalBaseH > maxCross {
			maxCross = totalBaseH
		}
		outBaseline = insets.Top + maxAscentBase
	}

	usedMain = pos - startMain
	if !needFixup {
		return usedMain, maxCross, outBaseline, hasFloat
	}

	items := v.layoutChildScratch[baseIdx:]
	finalCrossAvail := availCross
	if hugCross {
		finalCrossAvail = maxCross
	}
	curMain := startMain
	for i := range items {
		it := &items[i]
		if i > 0 {
			curMain += gap
		}
		cn := &v.nodes[it.id]
		ca := crossAl
		if sa, ok := cn.alignSelf(); ok {
			ca = sa
		}
		if rtl && !horizontal {
			switch ca {
			case AlignStart:
				ca = AlignEnd
			case AlignEnd:
				ca = AlignStart
			}
		}

		var crossOff float32
		if horizontal && ca == AlignBaseline {
			crossOff = maxAscentBase - it.baseline
		} else if it.crossSz < finalCrossAvail {
			switch ca {
			case AlignCenter:
				crossOff = (finalCrossAvail - it.crossSz) * 0.5
			case AlignEnd:
				crossOff = finalCrossAvail - it.crossSz
			}
		}

		px, py := curMain, startCross+crossOff
		if !horizontal {
			px, py = startCross+crossOff, curMain
		}
		if horizontal && rtl {
			px = insets.Left + (usedMain - (curMain - insets.Left + it.mainSize))
		}
		cn.rect[0] = px
		cn.rect[1] = py
		if i == 0 && !hasBaselineChild {
			if b0 := v.nodeBaseline(it.id); b0 > 0 {
				outBaseline = py + b0
			}
		}
		if it.frozen || cn.rect[0] != it.x || cn.rect[1] != it.y {
			v.markLayoutCommitDirty(it.id)
		}
		curMain += it.mainSize
	}

	v.layoutChildScratch = v.layoutChildScratch[:baseIdx]
	return usedMain, maxCross, outBaseline, hasFloat
}

func (v *View) layoutWrap(parent NodeID, rtl bool, insets Edge, innerW, innerH float32, hugW, hugH bool) (usedW, usedH, outBaseline float32, hasFloat bool) {
	n := &v.nodes[parent]
	var colGap, rowGap float32
	var alignContent Align
	if n.coldLayout != 0 {
		cl := &v.coldLayouts[n.coldLayout]
		colGap = cl.gap[0]
		rowGap = cl.gap[1]
		if cl.extraIdx != 0 {
			alignContent = v.coldLayoutExtras[cl.extraIdx].alignContent
		}
	}
	mainAl := n.mainAlign()
	crossAl := n.crossAlign()

	childBase := len(v.layoutChildScratch)
	lineBase := len(v.layoutLineScratch)

	for ch := n.firstChild; ch != 0; ch = v.nodes[ch].nextSibling {
		cn := &v.nodes[ch]
		if cn.isCollapsed() {
			v.layoutNodeAt(ch, 0, 0, 0, 0, true, true, true, rtl)
			continue
		}
		if cn.isFloat() {
			hasFloat = true
			continue
		}
		var cMinW, cMinH float32
		cMaxW, cMaxH := float32(math.MaxFloat32), float32(math.MaxFloat32)
		if cn.coldLayout != 0 {
			cMinW, cMaxW, cMinH, cMaxH, _ = v.sizeLimits(ch, innerW, innerH)
		}
		mw, mh, _ := v.measureNode(ch, innerW, innerH, false, false, rtl)
		mw = min(max(mw, cMinW), cMaxW)
		mh = min(max(mh, cMinH), cMaxH)
		v.layoutChildScratch = append(v.layoutChildScratch, layoutChildItem{
			id:       ch,
			mainSize: mw,
			crossSz:  mh,
		})
	}
	items := v.layoutChildScratch[childBase:]
	if len(items) == 0 {
		v.layoutChildScratch = v.layoutChildScratch[:childBase]
		v.layoutLineScratch = v.layoutLineScratch[:lineBase]
		return 0, 0, 0, hasFloat
	}

	// Break items into horizontal lines against innerW (unless hugW is unconstrained without limit).
	wrapLimit := innerW
	if hugW && v.nodes[parent].sizeKind(0) != SizePercent {
		if _, mW, _, _, _ := v.sizeLimits(parent, innerW+insets.Left+insets.Right, innerH+insets.Top+insets.Bottom); mW < math.MaxFloat32 {
			wrapLimit = max(mW-insets.Left-insets.Right, 0)
		}
	}

	lineStart := 0
	var lineW float32
	for i := range items {
		addW := items[i].mainSize
		if i > lineStart {
			addW += colGap
		}
		if i > lineStart && lineW+addW > wrapLimit+1e-4 {
			v.layoutLineScratch = append(v.layoutLineScratch, wrapLineItem{
				start:    lineStart,
				end:      i,
				mainUsed: lineW,
			})
			lineStart = i
			lineW = items[i].mainSize
		} else {
			lineW += addW
		}
	}
	v.layoutLineScratch = append(v.layoutLineScratch, wrapLineItem{
		start:    lineStart,
		end:      len(items),
		mainUsed: lineW,
	})
	lines := v.layoutLineScratch[lineBase:]

	// Measure and lay out every child, computing per-line cross height & baseline.
	var maxLineW, totalLinesH float32
	for li := range lines {
		ln := &lines[li]
		if ln.mainUsed > maxLineW {
			maxLineW = ln.mainUsed
		}
		var maxBase, maxDesc float32
		hasBase := false
		for i := ln.start; i < ln.end; i++ {
			it := &items[i]
			cn := &v.nodes[it.id]
			prevRect := cn.rect
			it.x, it.y = prevRect[0], prevRect[1]
			v.layoutNodeAt(it.id, 0, 0, it.mainSize, innerH, true, false, false, rtl)
			cr := v.nodes[it.id].rect
			it.mainSize = cr[2]
			it.crossSz = cr[3]
			it.baseline = v.nodeBaseline(it.id)
			if it.baseline <= 0 {
				it.baseline = cr[3]
			}
			it.frozen = prevRect[2] != cr[2] || prevRect[3] != cr[3]
			ca := crossAl
			if sa, ok := cn.alignSelf(); ok {
				ca = sa
			}
			if ca == AlignBaseline {
				hasBase = true
				if it.baseline > maxBase {
					maxBase = it.baseline
				}
				if d := it.crossSz - it.baseline; d > maxDesc {
					maxDesc = d
				}
			} else if it.crossSz > ln.crossSize {
				ln.crossSize = it.crossSz
			}
		}
		if hasBase {
			ln.maxBase = maxBase
			if th := maxBase + maxDesc; th > ln.crossSize {
				ln.crossSize = th
			}
		}
		if li > 0 {
			totalLinesH += rowGap
		}
		totalLinesH += ln.crossSize
	}

	usedW = maxLineW
	usedH = totalLinesH
	targetW := innerW
	if hugW {
		targetW = maxLineW
	}
	targetH := innerH
	if hugH {
		targetH = totalLinesH
	}

	// AlignContent distribution across wrapped lines.
	extraH := max(targetH-totalLinesH, 0)
	var lineLeadY, lineGapExtra float32
	switch alignContent {
	case AlignCenter:
		lineLeadY = extraH * 0.5
	case AlignEnd:
		lineLeadY = extraH
	case AlignSpaceBetween:
		if len(lines) > 1 {
			lineGapExtra = extraH / float32(len(lines)-1)
		}
	case AlignSpaceAround:
		if len(lines) > 0 {
			s := extraH / float32(len(lines))
			lineLeadY = s * 0.5
			lineGapExtra = s
		}
	case AlignSpaceEvenly:
		if len(lines) > 0 {
			s := extraH / float32(len(lines)+1)
			lineLeadY = s
			lineGapExtra = s
		}
	}

	curY := insets.Top + lineLeadY
	for li := range lines {
		ln := &lines[li]
		if li > 0 {
			curY += rowGap + lineGapExtra
		}
		extraW := max(targetW-ln.mainUsed, 0)
		var leadX, stepX float32
		cnt := ln.end - ln.start
		switch mainAl {
		case AlignCenter:
			leadX = extraW * 0.5
		case AlignEnd:
			leadX = extraW
		case AlignSpaceBetween:
			if cnt > 1 {
				stepX = extraW / float32(cnt-1)
			}
		case AlignSpaceAround:
			if cnt > 0 {
				s := extraW / float32(cnt)
				leadX = s * 0.5
				stepX = s
			}
		case AlignSpaceEvenly:
			if cnt > 0 {
				s := extraW / float32(cnt+1)
				leadX = s
				stepX = s
			}
		}

		curX := insets.Left + leadX
		for i := ln.start; i < ln.end; i++ {
			it := &items[i]
			if i > ln.start {
				curX += colGap + stepX
			}
			cn := &v.nodes[it.id]
			ca := crossAl
			if sa, ok := cn.alignSelf(); ok {
				ca = sa
			}
			var offY float32
			if ca == AlignBaseline && ln.maxBase > 0 {
				offY = ln.maxBase - it.baseline
			} else if it.crossSz < ln.crossSize {
				switch ca {
				case AlignCenter:
					offY = (ln.crossSize - it.crossSz) * 0.5
				case AlignEnd:
					offY = ln.crossSize - it.crossSz
				}
			}
			px := curX
			if rtl {
				px = insets.Left + (targetW - (curX - insets.Left + it.mainSize))
			}
			cn.rect[0] = px
			cn.rect[1] = curY + offY
			if it.frozen || cn.rect[0] != it.x || cn.rect[1] != it.y {
				v.markLayoutCommitDirty(it.id)
			}
			curX += it.mainSize
		}
		curY += ln.crossSize
	}

	if lines[0].maxBase > 0 {
		outBaseline = insets.Top + lines[0].maxBase
	} else {
		outBaseline = insets.Top + v.nodeBaseline(items[0].id)
	}
	v.layoutChildScratch = v.layoutChildScratch[:childBase]
	v.layoutLineScratch = v.layoutLineScratch[:lineBase]
	return usedW, usedH, outBaseline, hasFloat
}

// measureNode resolves intrinsic/constrained dimensions of id using the 4-slot LRU
// measure cache so nested containers stay O(N) instead of O(2^D).
func (v *View) measureNode(id NodeID, availW, availH float32, forceW, forceH, parentRTL bool) (w, h, baseline float32) {
	w, h, baseline, _, _ = v.measureNodeIndep(id, availW, availH, forceW, forceH, parentRTL)
	return w, h, baseline
}

func (v *View) measureNodeIndep(id NodeID, availW, availH float32, forceW, forceH, parentRTL bool) (w, h, baseline float32, indepW, indepH bool) {
	n := &v.nodes[id]
	if n.isCollapsed() {
		return 0, 0, 0, true, true
	}
	if n.firstChild == 0 && n.coldLayout == 0 && n.coldPaint == 0 && n.layoutFlags == 0 &&
		n.kind != nodeText && n.kind != nodeScope {
		szW := n.sizeAt(0)
		szH := n.sizeAt(1)
		if forceW {
			w = max(availW, 0)
		} else {
			w = resolveAxis(szW, availW, false)
		}
		if forceH {
			h = max(availH, 0)
		} else {
			h = resolveAxis(szH, availH, false)
		}
		indepW = !forceW && szW.Kind != SizePercent && szW.Kind != SizeFill
		indepH = !forceH && szH.Kind != SizePercent && szH.Kind != SizeFill
		return w, h, 0, indepW, indepH
	}
	rtl := v.resolveRTL(id, parentRTL)
	var cacheFlags uint8 = memoValid
	if forceW {
		cacheFlags |= memoForceW
	}
	if forceH {
		cacheFlags |= memoForceH
	}
	if rtl {
		cacheFlags |= memoRTL
	}
	if n.coldLayout != 0 {
		cl := &v.coldLayouts[n.coldLayout]
		if cl.cacheGen == v.layoutGen && cl.cacheLen > 0 {
			modeMask := cacheFlags & (memoForceW | memoForceH | memoRTL)
			for si := range int(cl.cacheLen) {
				sl := &cl.cache[si]
				if (sl.flags&(memoForceW|memoForceH|memoRTL)) != modeMask || sl.flags&memoValid == 0 {
					continue
				}
				wOK := sl.availW == availW || (!forceW && (sl.flags&memoIndepW != 0 || (sl.flags&memoFitW != 0 && availW >= sl.outW-1e-4 && availW <= sl.availW+1e-4)))
				if !wOK {
					continue
				}
				hOK := sl.availH == availH || (!forceH && sl.flags&memoIndepH != 0)
				if !hOK {
					continue
				}
				return sl.outW, sl.outH, sl.baseline, sl.flags&memoIndepW != 0, sl.flags&memoIndepH != 0
			}
		}
	}

	var insets Edge
	if n.coldLayout != 0 || n.coldPaint != 0 {
		insets = v.nodeContentInsets(id, rtl)
	}
	var minW, minH, aspect float32
	maxW, maxH := float32(math.MaxFloat32), float32(math.MaxFloat32)
	hasPctLimitW := false
	hasPctLimitH := false
	if n.coldLayout != 0 && v.coldLayouts[n.coldLayout].extraIdx != 0 {
		ex := &v.coldLayoutExtras[v.coldLayouts[n.coldLayout].extraIdx]
		hasPctLimitW = ex.minW.Kind == SizePercent || ex.maxW.Kind == SizePercent
		hasPctLimitH = ex.minH.Kind == SizePercent || ex.maxH.Kind == SizePercent
		minW, maxW, minH, maxH, aspect = v.sizeLimits(id, availW, availH)
	}
	szW := n.sizeAt(0)
	szH := n.sizeAt(1)
	indepW = !forceW && szW.Kind != SizePercent && szW.Kind != SizeFill && !hasPctLimitW
	indepH = !forceH && szH.Kind != SizePercent && szH.Kind != SizeFill && !hasPctLimitH
	fitW := false

	if n.kind == nodeText {
		wFixed := forceW || szW.Kind == SizeFixed || szW.Kind == SizePercent
		hFixed := forceH || szH.Kind == SizeFixed || szH.Kind == SizePercent
		textAvailW := max(availW, 0)
		if forceW {
			textAvailW = min(max(max(availW, 0), minW), maxW)
		} else if wFixed {
			textAvailW = min(max(resolveAxis(szW, availW, false), minW), maxW)
		} else if maxW < textAvailW {
			textAvailW = maxW
		}
		mw, mh, tBase := v.measureTextNodeBase(id, max(textAvailW-insets.Left-insets.Right, 0), rtl)
		w = mw + insets.Left + insets.Right
		h = mh + insets.Top + insets.Bottom
		if forceW {
			w = max(availW, 0)
		} else if wFixed {
			w = resolveAxis(szW, availW, false)
		}
		if forceH {
			h = max(availH, 0)
		} else if hFixed {
			h = resolveAxis(szH, availH, false)
		}
		w, h = clampConstraintSize(w, h, minW, maxW, minH, maxH, aspect, wFixed, hFixed)
		baseline = insets.Top + tBase

		noWrap := n.coldText != 0 && v.coldTexts[n.coldText].opts.NoWrap
		if !wFixed && !noWrap && aspect == 0 {
			if w < availW-0.5 && w < maxW-0.5 {
				fitW = true
			}
			indepW = false
			if !hFixed && !fitW {
				indepH = false
			}
		}
		if indepW {
			cacheFlags |= memoIndepW
		}
		if indepH {
			cacheFlags |= memoIndepH
		}
		if fitW {
			cacheFlags |= memoFitW
		}
		v.storeMeasureCache(id, availW, availH, w, h, baseline, cacheFlags)
		return w, h, baseline, indepW, indepH
	}

	wKnown := forceW || szW.Kind == SizeFixed || szW.Kind == SizePercent
	hKnown := forceH || szH.Kind == SizeFixed || szH.Kind == SizePercent
	w = -1
	h = -1
	if forceW {
		w = min(max(max(availW, 0), minW), maxW)
	} else if wKnown {
		w = min(max(resolveAxis(szW, availW, false), minW), maxW)
	}
	if forceH {
		h = min(max(max(availH, 0), minH), maxH)
	} else if hKnown {
		h = min(max(resolveAxis(szH, availH, false), minH), maxH)
	}
	if w >= 0 && h >= 0 {
		w, h = clampConstraintSize(w, h, minW, maxW, minH, maxH, aspect, true, true)
		if indepW {
			cacheFlags |= memoIndepW
		}
		if indepH {
			cacheFlags |= memoIndepH
		}
		v.storeMeasureCache(id, availW, availH, w, h, 0, cacheFlags)
		return w, h, 0, indepW, indepH
	}

	var gap [2]float32
	if n.coldLayout != 0 {
		gap = v.coldLayouts[n.coldLayout].gap
	}

	innerAvailW := max(min(availW, maxW)-insets.Left-insets.Right, 0)
	innerAvailH := max(min(availH, maxH)-insets.Top-insets.Bottom, 0)
	if w >= 0 {
		innerAvailW = max(w-insets.Left-insets.Right, 0)
	}
	if h >= 0 {
		innerAvailH = max(h-insets.Top-insets.Bottom, 0)
	}

	var cwSum, chSum, cwMax, chMax, firstBase float32
	firstBase = -1
	cnt := 0
	wFixedOwn := szW.Kind == SizeFixed && !forceW && !hasPctLimitW
	hFixedOwn := szH.Kind == SizeFixed && !forceH && !hasPctLimitH
	switch n.kind {
	case nodeWrap:
		var lineW, lineH, wrapMaxW, wrapTotH float32
		lineCnt := 0
		lineCount := 0
		allChildrenIndepW := true
		allChildrenIndepH := true
		for ch := n.firstChild; ch != 0; ch = v.nodes[ch].nextSibling {
			if v.nodes[ch].isCollapsed() || v.nodes[ch].isFloat() {
				continue
			}
			cw, chSz, cb, ciW, ciH := v.measureNodeIndep(ch, innerAvailW, innerAvailH, false, false, rtl)
			allChildrenIndepW = allChildrenIndepW && ciW
			allChildrenIndepH = allChildrenIndepH && ciH
			if firstBase < 0 && cb > 0 {
				firstBase = insets.Top + cb
			}
			addW := cw
			if lineCnt > 0 {
				addW += gap[0]
			}
			if lineCnt > 0 && lineW+addW > innerAvailW+1e-4 {
				if lineW > wrapMaxW {
					wrapMaxW = lineW
				}
				if wrapTotH > 0 {
					wrapTotH += gap[1]
				}
				wrapTotH += lineH
				lineW = cw
				lineH = chSz
				lineCnt = 1
				lineCount++
			} else {
				lineW += addW
				if chSz > lineH {
					lineH = chSz
				}
				lineCnt++
				if lineCount == 0 {
					lineCount = 1
				}
			}
		}
		if lineCnt > 0 {
			if lineW > wrapMaxW {
				wrapMaxW = lineW
			}
			if wrapTotH > 0 {
				wrapTotH += gap[1]
			}
			wrapTotH += lineH
		}
		if w < 0 {
			w = wrapMaxW + insets.Left + insets.Right
		}
		if h < 0 {
			h = wrapTotH + insets.Top + insets.Bottom
		}
		if !wFixedOwn {
			if lineCount <= 1 && allChildrenIndepW && wrapMaxW < innerAvailW-0.5 && w < maxW-0.5 {
				fitW = true
			}
			indepW = false
		}
		if !hFixedOwn {
			indepH = indepH && allChildrenIndepH && (lineCount <= 1 && allChildrenIndepW)
		}

	case nodeGrid:
		gw, gh, gb := v.measureGrid(id, rtl, insets, innerAvailW, innerAvailH, w < 0, h < 0)
		if w < 0 {
			w = gw + insets.Left + insets.Right
		}
		if h < 0 {
			h = gh + insets.Top + insets.Bottom
		}
		if gb > 0 {
			firstBase = gb
		}
		if !wFixedOwn {
			indepW = false
		}
		if !hFixedOwn {
			indepH = false
		}

	default:
		if n.layoutFlags&layoutFlagCustom != 0 && n.coldLayout != 0 && v.coldLayouts[n.coldLayout].hookIdx != 0 {
			if custom := v.nodeHooks[v.coldLayouts[n.coldLayout].hookIdx].custom; custom != nil {
				cw, ch, cb, _ := v.layoutCustom(id, custom, rtl, insets, innerAvailW, innerAvailH, w < 0, h < 0, true)
				if w < 0 {
					w = cw + insets.Left + insets.Right
				}
				if h < 0 {
					h = ch + insets.Top + insets.Bottom
				}
				if cb > 0 {
					firstBase = cb
				}
				if !wFixedOwn {
					indepW = false
				}
				if !hFixedOwn {
					indepH = false
				}
				break
			}
		}
		allChildrenIndepW := true
		allChildrenIndepH := true
		for ch := n.firstChild; ch != 0; ch = v.nodes[ch].nextSibling {
			if v.nodes[ch].isCollapsed() || v.nodes[ch].isFloat() {
				continue
			}
			cw, chSz, cb, ciW, ciH := v.measureNodeIndep(ch, innerAvailW, innerAvailH, false, false, rtl)
			allChildrenIndepW = allChildrenIndepW && ciW
			allChildrenIndepH = allChildrenIndepH && ciH
			if firstBase < 0 && cb > 0 {
				firstBase = insets.Top + cb
			}
			cwSum += cw
			chSum += chSz
			if cw > cwMax {
				cwMax = cw
			}
			if chSz > chMax {
				chMax = chSz
			}
			cnt++
		}
		if !wFixedOwn {
			indepW = indepW && allChildrenIndepW
			if aspect > 0 && !allChildrenIndepH {
				indepW = false
			}
		}
		if !hFixedOwn {
			indepH = indepH && allChildrenIndepH && allChildrenIndepW
		}
		switch n.kind {
		case nodeRow:
			if cnt > 1 && gap[0] > 0 {
				cwSum += gap[0] * float32(cnt-1)
			}
			if w < 0 {
				w = cwSum + insets.Left + insets.Right
			}
			if h < 0 {
				h = chMax + insets.Top + insets.Bottom
			}
		case nodeCol:
			if cnt > 1 && gap[1] > 0 {
				chSum += gap[1] * float32(cnt-1)
			}
			if w < 0 {
				w = cwMax + insets.Left + insets.Right
			}
			if h < 0 {
				h = chSum + insets.Top + insets.Bottom
			}
		default:
			if w < 0 {
				w = cwMax + insets.Left + insets.Right
			}
			if h < 0 {
				h = chMax + insets.Top + insets.Bottom
			}
		}
	}

	w, h = clampConstraintSize(w, h, minW, maxW, minH, maxH, aspect, wKnown, hKnown)
	if aspect > 0 {
		if wKnown && !hKnown {
			indepH = indepW
		} else if hKnown && !wKnown {
			indepW = indepH
		}
	}
	if firstBase > 0 {
		baseline = firstBase
	}
	if indepW {
		cacheFlags |= memoIndepW
	}
	if indepH {
		cacheFlags |= memoIndepH
	}
	if fitW {
		cacheFlags |= memoFitW
	}
	v.storeMeasureCache(id, availW, availH, w, h, baseline, cacheFlags)
	return w, h, baseline, indepW, indepH
}

func (v *View) storeMeasureCache(id NodeID, availW, availH, outW, outH, baseline float32, flags uint8) {
	n := &v.nodes[id]
	if n.coldLayout == 0 && n.firstChild == 0 && n.kind != nodeText && n.kind != nodeScope {
		return
	}
	cl := v.allocColdLayout(n)
	v.storeMeasureCacheSlot(cl, availW, availH, outW, outH, baseline, flags)
}

func (v *View) storeMeasureCacheSlot(cl *coldLayout, availW, availH, outW, outH, baseline float32, flags uint8) {
	if cl.cacheGen != v.layoutGen {
		cl.cacheGen = v.layoutGen
		cl.cacheLen = 0
		cl.cacheNext = 0
	}
	modeMask := flags & (memoForceW | memoForceH | memoRTL)
	for si := range int(cl.cacheLen) {
		sl := &cl.cache[si]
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
	if cl.cacheLen < uint8(len(cl.cache)) {
		slot = int(cl.cacheLen)
		cl.cacheLen++
	} else {
		slot = int(cl.cacheNext)
		cl.cacheNext = (cl.cacheNext + 1) & 3
	}
	cl.cache[slot] = measureCacheSlot{
		availW:   availW,
		availH:   availH,
		outW:     outW,
		outH:     outH,
		baseline: baseline,
		flags:    flags,
	}
}

func (v *View) intrinsicWidths(id NodeID, availH float32, parentRTL bool) (minW, maxW float32) {
	n := &v.nodes[id]
	if n.isCollapsed() {
		return 0, 0
	}
	rtl := v.resolveRTL(id, parentRTL)
	var insets Edge
	if n.coldLayout != 0 || n.coldPaint != 0 {
		insets = v.nodeContentInsets(id, rtl)
	}
	var cMinW float32
	cMaxW := float32(math.MaxFloat32)
	if n.coldLayout != 0 {
		cMinW, cMaxW, _, _, _ = v.sizeLimits(id, math.MaxFloat32, availH)
	}

	if n.kind == nodeText && n.coldText != 0 {
		ct := &v.coldTexts[n.coldText]
		if n.coldLayout != 0 && !ct.dirty && v.coldLayouts[n.coldLayout].intrGen == v.layoutGen && v.layoutGen != 0 {
			cl := &v.coldLayouts[n.coldLayout]
			return cl.intrMinW, cl.intrMaxW
		}
		if v.rt != nil && v.rt.Text != nil {
			p := v.textParamsForRTL(ct, 0, rtl)
			minTW, maxTW := v.rt.Text.IntrinsicWidths(p)
			minW = min(max(minTW+insets.Left+insets.Right, cMinW), cMaxW)
			maxW = min(max(maxTW+insets.Left+insets.Right, cMinW), cMaxW)
			if szW := n.sizeAt(0); szW.Kind == SizeFixed {
				fw := min(max(szW.Val, cMinW), cMaxW)
				minW, maxW = fw, fw
			}
			cl := v.allocColdLayout(n)
			cl.intrMinW, cl.intrMaxW, cl.intrGen = minW, maxW, v.layoutGen
			return minW, maxW
		}
	}

	mw, _, _ := v.measureNode(id, math.MaxFloat32, availH, false, false, parentRTL)
	return mw, mw
}

func (v *View) effectiveDir(id NodeID) Dir {
	for cur := id; cur != 0 && int(cur) < len(v.nodes); cur = v.nodes[cur].parent {
		if d := v.nodes[cur].dir(); d != DirAuto {
			return d
		}
	}
	if v.surf != nil && v.surf.Env().RightToLeft {
		return DirRTL
	}
	return DirLTR
}

func (v *View) textParamsFor(id NodeID, ct *coldText, maxW float32) text.Params {
	return v.textParamsForRTL(ct, maxW, v.effectiveDir(id) == DirRTL)
}

func (v *View) textParamsForRTL(ct *coldText, maxW float32, rtl bool) text.Params {
	return text.Params{
		Text:           ct.str,
		Style:          ct.style,
		Width:          maxW,
		MaxLines:       ct.opts.MaxLines,
		Ellipsis:       ct.opts.Ellipsis,
		TruncateMiddle: ct.opts.Truncate == TruncateMiddle,
		TruncateStart:  ct.opts.Truncate == TruncateStart,
		NoWrap:         ct.opts.NoWrap,
		NoBreakWords:   ct.opts.NoBreakWords,
		Align:          ct.opts.Align,
		Justify:        ct.opts.Justify,
		Balance:        ct.opts.Balance,
		Pretty:         ct.opts.Pretty,
		Indent:         ct.opts.Indent,
		RTL:            rtl,
		Spans:          ct.opts.Spans,
	}
}

func (v *View) measureTextNode(id NodeID, maxW float32) (w, h float32) {
	w, h, _ = v.measureTextNodeBase(id, maxW, v.effectiveDir(id) == DirRTL)
	return w, h
}

func (v *View) measureTextNodeBase(id NodeID, maxW float32, rtl bool) (w, h, baseline float32) {
	n := &v.nodes[id]
	if n.coldText == 0 {
		return 0, 0, 0
	}
	ct := &v.coldTexts[n.coldText]
	params := v.textParamsForRTL(ct, maxW, rtl)
	if ct.block == nil {
		if v.surf == nil {
			return 0, 0, 0
		}
		ct.block = engine.NewTextBlock(v.surf, engine.TextBlockSpec{
			Params:     params,
			InlineRGBA: ct.color.PackRGBA8(),
			JoinedRuns: true,
		})
		ct.lastMaxW = maxW
		ct.dirty = true
	} else {
		p := ct.block.Layout()
		if p == nil || ct.dirty || ct.lastMaxW != maxW || p.Params != params {
			ct.lastMaxW = maxW
			ct.block.SetParams(params)
		}
	}
	l := ct.block.Layout()
	if l == nil {
		return 0, 0, 0
	}
	if len(l.Lines) > 0 {
		baseline = l.Lines[0].Baseline
	}
	return l.Width, l.Height, baseline
}

func resolveAxis(sz Size, avail float32, forceFill bool) float32 {
	switch sz.Kind {
	case SizeFixed:
		return max(sz.Val, 0)
	case SizePercent:
		return max(avail*sz.Val, 0)
	case SizeFill:
		return max(avail, 0)
	case SizeHug, SizeAuto:
		if forceFill {
			return max(avail, 0)
		}
		return 0
	default:
		return 0
	}
}

func (v *View) setNodeRect(id NodeID, x, y, w, h float32) {
	v.setNodeRectLayout(id, x, y, w, h, true)
}

func (v *View) markLayoutCommitDirty(id NodeID) {
	n := &v.nodes[id]
	n.dirty |= nodeDirtyCommit
	for p := n.parent; p != 0 && int(p) < len(v.nodes); p = v.nodes[p].parent {
		pn := &v.nodes[p]
		if !pn.isAlive() || pn.dirty&nodeDirtySubtreeCommit != 0 {
			break
		}
		pn.dirty |= nodeDirtySubtreeCommit
	}
}

func (v *View) setNodeRectLayout(id NodeID, x, y, w, h float32, markPosDirty bool) {
	n := &v.nodes[id]
	r := [4]float32{x, y, w, h}
	if n.rect != r {
		posOnly := n.rect[2] == r[2] && n.rect[3] == r[3]
		n.rect = r
		if !posOnly || markPosDirty {
			v.markLayoutCommitDirty(id)
		}
	}
}
