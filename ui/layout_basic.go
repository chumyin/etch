package ui

import (
	"github.com/ekesti/etch/gfx/text"
	"github.com/ekesti/etch/rt/engine"
)

// layoutAll runs L2.1's minimal geometry resolution across the arena so Box/Row/
// Col/ZStack/Spacer/Text nodes resolve deterministic DIP rectangles before commit.
// L2.2 will replace this pass with full constraint solving + 2-slot caches.
func (v *View) layoutAll() {
	if v == nil || v.rootNode == 0 || !v.nodes[v.rootNode].alive {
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
	v.layoutNode(v.rootNode, 0, 0, w, h, true, true)
}

func (v *View) layoutNode(id NodeID, x, y, availW, availH float32, forceW, forceH bool) {
	n := &v.nodes[id]
	w := resolveAxis(n.size[0], availW, forceW)
	h := resolveAxis(n.size[1], availH, forceH)

	var pad Edge
	if n.coldLayout != 0 {
		cl := v.coldLayouts[n.coldLayout]
		pad = cl.pad
		if n.flags&nodeFlagExplicitPos != 0 {
			x, y = cl.posX, cl.posY
		}
	}

	switch n.kind {
	case nodeText:
		maxW := availW
		if n.size[0].Kind == SizeFixed || n.size[0].Kind == SizePercent {
			maxW = w
		}
		mw, mh := v.measureTextNode(id, maxW)
		if n.size[0].Kind == SizeAuto || n.size[0].Kind == SizeHug {
			w = mw
		}
		if n.size[1].Kind == SizeAuto || n.size[1].Kind == SizeHug {
			h = mh
		}
		v.setNodeRect(id, x, y, w, h)
		return

	case nodeRow, nodeCol:
		horizontal := n.kind == nodeRow
		hugW := (n.size[0].Kind == SizeHug || n.size[0].Kind == SizeAuto) && !forceW
		hugH := (n.size[1].Kind == SizeHug || n.size[1].Kind == SizeAuto) && !forceH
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
		v.setNodeRect(id, x, y, w, h)
		return

	default: // nodeBox, nodeZStack, nodeWrap, nodeGrid, nodeScope, nodeSpacer
		hugW := (n.size[0].Kind == SizeHug || n.size[0].Kind == SizeAuto) && !forceW
		hugH := (n.size[1].Kind == SizeHug || n.size[1].Kind == SizeAuto) && !forceH
		innerW := max(w-pad.Left-pad.Right, 0)
		innerH := max(h-pad.Top-pad.Bottom, 0)
		if hugW {
			innerW = max(availW-pad.Left-pad.Right, 0)
		}
		if hugH {
			innerH = max(availH-pad.Top-pad.Bottom, 0)
		}
		maxR, maxB := pad.Left, pad.Top
		for ch := n.firstChild; ch != 0; ch = v.nodes[ch].nextSibling {
			effW := v.effectiveAxis(ch, 0)
			effH := v.effectiveAxis(ch, 1)
			cfw := effW.Kind == SizeFill || (n.kind == nodeScope && forceW && (effW.Kind == SizeAuto || effW.Kind == SizeFill))
			cfh := effH.Kind == SizeFill || (n.kind == nodeScope && forceH && (effH.Kind == SizeAuto || effH.Kind == SizeFill))
			v.layoutNode(ch, pad.Left, pad.Top, innerW, innerH, cfw, cfh)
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
		v.setNodeRect(id, x, y, w, h)
	}
}

func (v *View) effectiveAxis(id NodeID, axis int) Size {
	cur := id
	for cur != 0 {
		n := &v.nodes[cur]
		if n.size[axis].Kind != SizeAuto || n.kind != nodeScope || n.firstChild == 0 || v.nodes[n.firstChild].nextSibling != 0 {
			return n.size[axis]
		}
		cur = n.firstChild
	}
	return Size{}
}

func (v *View) layoutLinear(parent NodeID, horizontal bool, pad Edge, innerW, innerH float32) (usedMain, maxCross float32) {
	n := &v.nodes[parent]
	gap := n.gap[0]
	if !horizontal {
		gap = n.gap[1]
	}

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

		crossFill := crossAxis.Kind == SizeFill || (n.align[1] == AlignStretch && crossAxis.Kind == SizeAuto)
		if horizontal {
			v.layoutNode(ch, pos, pad.Top, cMain, innerH, true, crossFill)
		} else {
			v.layoutNode(ch, pad.Left, pos, innerW, cMain, crossFill, true)
		}

		cr := v.nodes[ch].rect
		crossUsed := cr[3]
		if !horizontal {
			crossUsed = cr[2]
		}
		if crossUsed < availCross && n.align[1] != AlignStart && n.align[1] != AlignStretch {
			offset := float32(0)
			switch n.align[1] {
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
	if fillWeight == 0 && usedMain < availMain && (n.align[0] == AlignCenter || n.align[0] == AlignEnd) {
		mainShift := availMain - usedMain
		if n.align[0] == AlignCenter {
			mainShift *= 0.5
		}
		axisIdx := 0
		if !horizontal {
			axisIdx = 1
		}
		for ch := n.firstChild; ch != 0; ch = v.nodes[ch].nextSibling {
			v.nodes[ch].rect[axisIdx] += mainShift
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
	if n.kind == nodeText {
		textMaxW := availW
		hasW := false
		if n.size[0].Kind == SizeFixed {
			textMaxW = n.size[0].Val
			hasW = true
		} else if n.size[0].Kind == SizePercent {
			textMaxW = availW * n.size[0].Val
			hasW = true
		}
		mw, mh := v.measureTextNode(id, textMaxW)
		if hasW {
			mw = max(textMaxW, 0)
		}
		if n.size[1].Kind == SizeFixed {
			mh = max(n.size[1].Val, 0)
		} else if n.size[1].Kind == SizePercent {
			mh = max(availH*n.size[1].Val, 0)
		}
		return mw, mh
	}
	var pad Edge
	if n.coldLayout != 0 {
		pad = v.coldLayouts[n.coldLayout].pad
	}
	w = -1
	h = -1
	if n.size[0].Kind == SizeFixed {
		w = n.size[0].Val
	} else if n.size[0].Kind == SizePercent {
		w = availW * n.size[0].Val
	}
	if n.size[1].Kind == SizeFixed {
		h = n.size[1].Val
	} else if n.size[1].Kind == SizePercent {
		h = availH * n.size[1].Val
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
		if cnt > 1 && n.gap[0] > 0 {
			cwSum += n.gap[0] * float32(cnt-1)
		}
		if w < 0 {
			w = cwSum + pad.Left + pad.Right
		}
		if h < 0 {
			h = chMax + pad.Top + pad.Bottom
		}
	case nodeCol:
		if cnt > 1 && n.gap[1] > 0 {
			chSum += n.gap[1] * float32(cnt-1)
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

func (v *View) measureTextNode(id NodeID, maxW float32) (w, h float32) {
	n := &v.nodes[id]
	if n.coldText == 0 {
		return 0, 0
	}
	ct := &v.coldTexts[n.coldText]
	if ct.block == nil {
		if v.surf == nil {
			return 0, 0
		}
		ct.block = engine.NewTextBlock(v.surf, engine.TextBlockSpec{
			Params: text.Params{
				Text:  ct.str,
				Style: ct.style,
				Width: maxW,
			},
			InlineRGBA: ct.color.PackRGBA8(),
			JoinedRuns: true,
		})
		ct.lastMaxW = maxW
		ct.dirty = true
	} else {
		p := ct.block.Layout()
		if p == nil || ct.dirty || ct.lastMaxW != maxW {
			ct.lastMaxW = maxW
			ct.block.SetParams(text.Params{
				Text:  ct.str,
				Style: ct.style,
				Width: maxW,
			})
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
	n := &v.nodes[id]
	r := [4]float32{x, y, w, h}
	if n.rect != r {
		n.rect = r
		n.dirty |= nodeDirtyCommit
	}
}
