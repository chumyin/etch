package ui

import (
	"github.com/ekesti/etch/gfx/text"
	"github.com/ekesti/etch/rt/engine"
)

// layoutAll runs L2.1's minimal geometry resolution across the arena so Box/Row/
// Col/ZStack/Spacer/Text nodes resolve deterministic DIP rectangles before commit.
// L2.2 will replace this pass with full constraint solving + 2-slot caches.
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
	if !v.fullLayoutNeeded && v.scopeLocalDirty && len(v.rebuiltScopes) > 0 &&
		v.lastLayoutW == w && v.lastLayoutH == h &&
		v.nodes[v.rootNode].dirty&(nodeDirtyBuild|nodeDirtyLayout) == 0 {
		if v.tryScopeLocalRelayout() {
			return
		}
		v.fullLayoutNeeded = true
	}
	v.lastLayoutW = w
	v.lastLayoutH = h
	v.layoutNodeAt(v.rootNode, 0, 0, w, h, true, true, true)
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
		cl := v.coldLayouts[clIdx]
		if cl.memoFlags&memoValid == 0 {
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
		v.layoutNodeAt(node, cl.memoX, cl.memoY, cl.memoAvailW, cl.memoAvailH, cl.memoFlags&memoForceW != 0, cl.memoFlags&memoForceH != 0, false)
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
			v.nodes[p].dirty &^= nodeDirtySubtreeLayout
		}
	}
	return true
}

func (v *View) layoutNode(id NodeID, x, y, availW, availH float32, forceW, forceH bool) {
	v.layoutNodeAt(id, x, y, availW, availH, forceW, forceH, true)
}

func (v *View) layoutNodeAt(id NodeID, x, y, availW, availH float32, forceW, forceH, markPosDirty bool) {
	n := &v.nodes[id]

	var pad Edge
	if n.coldLayout != 0 {
		cl := &v.coldLayouts[n.coldLayout]
		pad = cl.pad
		if n.flags&nodeFlagExplicitPos != 0 {
			x, y = cl.posX, cl.posY
		}
		if n.dirty&(nodeDirtyBuild|nodeDirtyLayout|nodeDirtySubtreeLayout) == 0 &&
			cl.memoFlags&memoValid != 0 &&
			cl.memoX == x && cl.memoY == y &&
			cl.memoAvailW == availW && cl.memoAvailH == availH &&
			(cl.memoFlags&memoForceW != 0) == forceW &&
			(cl.memoFlags&memoForceH != 0) == forceH {
			v.setNodeRectLayout(id, x, y, n.rect[2], n.rect[3], markPosDirty)
			return
		}
	}

	szW := n.sizeAt(0)
	szH := n.sizeAt(1)
	w := resolveAxis(szW, availW, forceW)
	h := resolveAxis(szH, availH, forceH)

	switch n.kind {
	case nodeText:
		maxW := availW
		if szW.Kind == SizeFixed || szW.Kind == SizePercent {
			maxW = w
		}
		mw, mh := v.measureTextNode(id, maxW)
		if szW.Kind == SizeAuto || szW.Kind == SizeHug {
			w = mw
		}
		if szH.Kind == SizeAuto || szH.Kind == SizeHug {
			h = mh
		}
		v.setNodeRectLayout(id, x, y, w, h, markPosDirty)

	case nodeRow, nodeCol:
		horizontal := n.kind == nodeRow
		hugW := (szW.Kind == SizeHug || szW.Kind == SizeAuto) && !forceW
		hugH := (szH.Kind == SizeHug || szH.Kind == SizeAuto) && !forceH
		innerW := max(w-pad.Left-pad.Right, 0)
		innerH := max(h-pad.Top-pad.Bottom, 0)
		if hugW {
			innerW = max(availW-pad.Left-pad.Right, 0)
		}
		if hugH {
			innerH = max(availH-pad.Top-pad.Bottom, 0)
		}
		usedMain, maxCross := v.layoutLinear(id, horizontal, pad, innerW, innerH)
		if hugW {
			if horizontal {
				w = usedMain + pad.Left + pad.Right
			} else {
				w = maxCross + pad.Left + pad.Right
			}
		}
		if hugH {
			if horizontal {
				h = maxCross + pad.Top + pad.Bottom
			} else {
				h = usedMain + pad.Top + pad.Bottom
			}
		}
		v.setNodeRectLayout(id, x, y, w, h, markPosDirty)

	default: // nodeBox, nodeZStack, nodeWrap, nodeGrid, nodeScope, nodeSpacer
		hugW := (szW.Kind == SizeHug || szW.Kind == SizeAuto) && !forceW
		hugH := (szH.Kind == SizeHug || szH.Kind == SizeAuto) && !forceH
		innerW := max(w-pad.Left-pad.Right, 0)
		innerH := max(h-pad.Top-pad.Bottom, 0)
		if hugW {
			innerW = max(availW-pad.Left-pad.Right, 0)
		}
		if hugH {
			innerH = max(availH-pad.Top-pad.Bottom, 0)
		}
		maxR, maxB := pad.Left, pad.Top
		isScope := n.kind == nodeScope
		for ch := n.firstChild; ch != 0; ch = v.nodes[ch].nextSibling {
			effW := v.effectiveAxis(ch, 0)
			effH := v.effectiveAxis(ch, 1)
			cfw := effW.Kind == SizeFill || (isScope && forceW && (effW.Kind == SizeAuto || effW.Kind == SizeFill))
			cfh := effH.Kind == SizeFill || (isScope && forceH && (effH.Kind == SizeAuto || effH.Kind == SizeFill))
			v.layoutNodeAt(ch, pad.Left, pad.Top, innerW, innerH, cfw, cfh, true)
			cr := v.nodes[ch].rect
			if cr[0]+cr[2] > maxR {
				maxR = cr[0] + cr[2]
			}
			if cr[1]+cr[3] > maxB {
				maxB = cr[1] + cr[3]
			}
		}
		if hugW {
			w = maxR + pad.Right
		}
		if hugH {
			h = maxB + pad.Bottom
		}
		v.setNodeRectLayout(id, x, y, w, h, markPosDirty)
	}

	n = &v.nodes[id]
	n.dirty &^= nodeDirtyLayout | nodeDirtySubtreeLayout
	if n.coldLayout != 0 || n.firstChild != 0 || n.kind == nodeText || n.kind == nodeScope {
		cl := v.allocColdLayout(n)
		mf := memoValid
		if forceW {
			mf |= memoForceW
		}
		if forceH {
			mf |= memoForceH
		}
		cl.memoX = x
		cl.memoY = y
		cl.memoAvailW = availW
		cl.memoAvailH = availH
		cl.memoFlags = mf
	}
}

func (v *View) effectiveAxis(id NodeID, axis int) Size {
	cur := id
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

func (v *View) layoutLinear(parent NodeID, horizontal bool, pad Edge, innerW, innerH float32) (usedMain, maxCross float32) {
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

	childCount := 0
	var fixedTotal, fillWeight float32
	for ch := n.firstChild; ch != 0; ch = v.nodes[ch].nextSibling {
		childCount++
		mainAxis := v.effectiveAxis(ch, 0)
		availM, availC := innerW, innerH
		if !horizontal {
			mainAxis = v.effectiveAxis(ch, 1)
			availM, availC = innerH, innerW
		}
		switch mainAxis.Kind {
		case SizeFill:
			fillWeight += mainAxis.Val
		case SizeFixed, SizePercent:
			fixedTotal += resolveAxis(mainAxis, availM, false)
		default:
			cw, chSz := v.measureIntrinsic(ch, availWFor(horizontal, availM, availC), availHFor(horizontal, availM, availC))
			if horizontal {
				fixedTotal += cw
			} else {
				fixedTotal += chSz
			}
		}
	}

	totalGaps := float32(0)
	if childCount > 1 && gap > 0 {
		totalGaps = gap * float32(childCount-1)
	}
	availMain := innerW
	availCross := innerH
	if !horizontal {
		availMain = innerH
		availCross = innerW
	}
	remMain := max(availMain-fixedTotal-totalGaps, 0)
	hasMainShiftAlign := mainAl == AlignCenter || mainAl == AlignEnd

	pos := pad.Left
	if !horizontal {
		pos = pad.Top
	}
	idx := 0
	for ch := n.firstChild; ch != 0; ch = v.nodes[ch].nextSibling {
		if idx > 0 {
			pos += gap
		}
		mainAxis := v.effectiveAxis(ch, 0)
		crossAxis := v.effectiveAxis(ch, 1)
		if !horizontal {
			mainAxis, crossAxis = crossAxis, mainAxis
		}

		cMain := float32(0)
		if mainAxis.Kind == SizeFill && fillWeight > 0 {
			cMain = remMain * (mainAxis.Val / fillWeight)
		} else if mainAxis.Kind == SizeFixed || mainAxis.Kind == SizePercent {
			cMain = resolveAxis(mainAxis, availMain, false)
		} else {
			cw, chSz := v.measureIntrinsic(ch, innerW, innerH)
			if horizontal {
				cMain = cw
			} else {
				cMain = chSz
			}
		}

		prevRect := v.nodes[ch].rect
		crossFill := crossAxis.Kind == SizeFill || (crossAl == AlignStretch && crossAxis.Kind == SizeAuto)
		if horizontal {
			v.layoutNodeAt(ch, pos, pad.Top, cMain, innerH, true, crossFill, false)
		} else {
			v.layoutNodeAt(ch, pad.Left, pos, innerW, cMain, crossFill, true, false)
		}

		cr := v.nodes[ch].rect
		crossUsed := cr[3]
		if !horizontal {
			crossUsed = cr[2]
		}
		if crossUsed < availCross && crossAl != AlignStart && crossAl != AlignStretch {
			offset := float32(0)
			switch crossAl {
			case AlignCenter:
				offset = (availCross - crossUsed) * 0.5
			case AlignEnd:
				offset = availCross - crossUsed
			}
			if horizontal {
				v.nodes[ch].rect[1] += offset
			} else {
				v.nodes[ch].rect[0] += offset
			}
		}
		if !hasMainShiftAlign && v.nodes[ch].rect != prevRect {
			v.markNodeDirty(ch, nodeDirtyCommit)
		}
		if crossUsed > maxCross {
			maxCross = crossUsed
		}
		pos += cMain
		idx++
	}
	if idx == 0 {
		return 0, 0
	}
	startOrigin := pad.Left
	if !horizontal {
		startOrigin = pad.Top
	}
	usedMain = pos - startOrigin
	if fillWeight == 0 && usedMain < availMain && hasMainShiftAlign {
		mainShift := availMain - usedMain
		if mainAl == AlignCenter {
			mainShift *= 0.5
		}
		axisIdx := 0
		if !horizontal {
			axisIdx = 1
		}
		for ch := n.firstChild; ch != 0; ch = v.nodes[ch].nextSibling {
			v.nodes[ch].rect[axisIdx] += mainShift
			v.markNodeDirty(ch, nodeDirtyCommit)
		}
	} else if hasMainShiftAlign {
		for ch := n.firstChild; ch != 0; ch = v.nodes[ch].nextSibling {
			v.markNodeDirty(ch, nodeDirtyCommit)
		}
	}
	return usedMain, maxCross
}

func availWFor(horizontal bool, m, c float32) float32 {
	if horizontal {
		return m
	}
	return c
}

func availHFor(horizontal bool, m, c float32) float32 {
	if horizontal {
		return c
	}
	return m
}

func (v *View) measureIntrinsic(id NodeID, availW, availH float32) (w, h float32) {
	n := &v.nodes[id]
	szW := n.sizeAt(0)
	szH := n.sizeAt(1)
	if n.kind == nodeText {
		textMaxW := availW
		hasW := false
		if szW.Kind == SizeFixed {
			textMaxW = szW.Val
			hasW = true
		} else if szW.Kind == SizePercent {
			textMaxW = availW * szW.Val
			hasW = true
		}
		mw, mh := v.measureTextNode(id, textMaxW)
		if hasW {
			mw = max(textMaxW, 0)
		}
		if szH.Kind == SizeFixed {
			mh = max(szH.Val, 0)
		} else if szH.Kind == SizePercent {
			mh = max(availH*szH.Val, 0)
		}
		return mw, mh
	}
	var pad Edge
	var gap [2]float32
	if n.coldLayout != 0 {
		cl := &v.coldLayouts[n.coldLayout]
		pad = cl.pad
		gap = cl.gap
	}
	w = -1
	h = -1
	if szW.Kind == SizeFixed {
		w = szW.Val
	} else if szW.Kind == SizePercent {
		w = availW * szW.Val
	}
	if szH.Kind == SizeFixed {
		h = szH.Val
	} else if szH.Kind == SizePercent {
		h = availH * szH.Val
	}
	if w >= 0 && h >= 0 {
		return w, h
	}
	innerAvailW := max(availW-pad.Left-pad.Right, 0)
	innerAvailH := max(availH-pad.Top-pad.Bottom, 0)
	if w >= 0 {
		innerAvailW = max(w-pad.Left-pad.Right, 0)
	}
	if h >= 0 {
		innerAvailH = max(h-pad.Top-pad.Bottom, 0)
	}

	var cwSum, chSum, cwMax, chMax float32
	cnt := 0
	for ch := n.firstChild; ch != 0; ch = v.nodes[ch].nextSibling {
		cw, chSz := v.measureIntrinsic(ch, innerAvailW, innerAvailH)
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
	switch n.kind {
	case nodeRow:
		if cnt > 1 && gap[0] > 0 {
			cwSum += gap[0] * float32(cnt-1)
		}
		if w < 0 {
			w = cwSum + pad.Left + pad.Right
		}
		if h < 0 {
			h = chMax + pad.Top + pad.Bottom
		}
	case nodeCol:
		if cnt > 1 && gap[1] > 0 {
			chSum += gap[1] * float32(cnt-1)
		}
		if w < 0 {
			w = cwMax + pad.Left + pad.Right
		}
		if h < 0 {
			h = chSum + pad.Top + pad.Bottom
		}
	default:
		if w < 0 {
			w = cwMax + pad.Left + pad.Right
		}
		if h < 0 {
			h = chMax + pad.Top + pad.Bottom
		}
	}
	return w, h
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
		RTL:            v.effectiveDir(id) == DirRTL,
		Spans:          ct.opts.Spans,
	}
}

func (v *View) measureTextNode(id NodeID, maxW float32) (w, h float32) {
	n := &v.nodes[id]
	if n.coldText == 0 {
		return 0, 0
	}
	ct := &v.coldTexts[n.coldText]
	params := v.textParamsFor(id, ct, maxW)
	if ct.block == nil {
		if v.surf == nil {
			return 0, 0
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
		return 0, 0
	}
	return l.Width, l.Height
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

func (v *View) setNodeRectLayout(id NodeID, x, y, w, h float32, markPosDirty bool) {
	n := &v.nodes[id]
	r := [4]float32{x, y, w, h}
	if n.rect != r {
		posOnly := n.rect[2] == r[2] && n.rect[3] == r[3]
		n.rect = r
		if !posOnly || markPosDirty {
			v.markNodeDirty(id, nodeDirtyCommit)
		}
	}
}
