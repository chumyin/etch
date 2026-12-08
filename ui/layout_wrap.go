package ui

import "math"

type wrapLineItem struct {
	start     int
	end       int
	mainUsed  float32
	crossSize float32
	maxBase   float32
}

func (v *View) layoutWrap(parent NodeID, rtl bool, insets Edge, innerW, innerH float32, hugW, hugH bool) (usedW, usedH, outBaseline float32, hasFloat bool) {
	hdr, st := &v.headers[parent], &v.styles[parent]
	colGap, rowGap := st.GapCol, st.GapRow
	alignContent, mainAl, crossAl := st.AlignContent, st.MainAlign, st.CrossAlign

	childBase := len(v.layoutChildScratch)
	lineBase := len(v.layoutLineScratch)

	for ch := hdr.FirstChild; ch != 0; ch = v.headers[ch].NextSibling {
		if v.headers[ch].Flags&nodeFlagCollapsed != 0 || v.isTransparentEmptyScope(ch) {
			v.layoutNodeAt(ch, 0, 0, 0, 0, true, true, true, rtl)
			continue
		}
		if v.isEffectiveFloat(ch) {
			hasFloat = true
			continue
		}
		var cMinW, cMinH float32
		cMaxW, cMaxH := float32(math.MaxFloat32), float32(math.MaxFloat32)
		if hasSizeLimits(&v.styles[ch]) {
			cMinW, cMaxW, cMinH, cMaxH, _ = v.sizeLimits(ch, innerW, innerH)
		}
		mw, mh, _ := v.measureNode(ch, innerW, innerH, false, false, rtl)
		v.layoutChildScratch = append(v.layoutChildScratch, layoutChildItem{
			id: ch, mainSize: min(max(mw, cMinW), cMaxW), crossSz: min(max(mh, cMinH), cMaxH),
		})
	}
	items := v.layoutChildScratch[childBase:]
	if len(items) == 0 {
		v.layoutChildScratch, v.layoutLineScratch = v.layoutChildScratch[:childBase], v.layoutLineScratch[:lineBase]
		return 0, 0, 0, hasFloat
	}

	wrapLimit := innerW
	if hugW && st.W.Kind != SizePercent {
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
			v.layoutLineScratch = append(v.layoutLineScratch, wrapLineItem{start: lineStart, end: i, mainUsed: lineW})
			lineStart, lineW = i, items[i].mainSize
		} else {
			lineW += addW
		}
	}
	v.layoutLineScratch = append(v.layoutLineScratch, wrapLineItem{start: lineStart, end: len(items), mainUsed: lineW})
	lines := v.layoutLineScratch[lineBase:]

	var maxLineW, totalLinesH float32
	for li := range lines {
		ln := &lines[li]
		maxLineW = max(maxLineW, ln.mainUsed)
		var maxBase, maxDesc float32
		hasBase := false
		for i := ln.start; i < ln.end; i++ {
			it := &items[i]
			prevRect := v.boxes[it.id].Rect
			it.x, it.y = prevRect[0], prevRect[1]
			v.layoutNodeAt(it.id, 0, 0, it.mainSize, innerH, true, false, false, rtl)
			cr := v.boxes[it.id].Rect
			it.mainSize, it.crossSz = cr[2], cr[3]
			it.baseline = v.nodeBaseline(it.id)
			if it.baseline <= 0 {
				it.baseline = cr[3]
			}
			it.frozen = prevRect[2] != cr[2] || prevRect[3] != cr[3]
			ca := crossAl
			if v.styles[it.id].HasAlignSelf {
				ca = v.styles[it.id].AlignSelf
			}
			if ca == AlignBaseline {
				hasBase = true
				maxBase = max(maxBase, it.baseline)
				maxDesc = max(maxDesc, it.crossSz-it.baseline)
			} else {
				ln.crossSize = max(ln.crossSize, it.crossSz)
			}
		}
		if hasBase {
			ln.maxBase = maxBase
			ln.crossSize = max(ln.crossSize, maxBase+maxDesc)
		}
		if li > 0 {
			totalLinesH += rowGap
		}
		totalLinesH += ln.crossSize
	}

	usedW, usedH = maxLineW, totalLinesH
	targetW, targetH := innerW, innerH
	if hugW {
		targetW = maxLineW
	}
	if hugH {
		targetH = totalLinesH
	}

	lineLeadY, lineGapExtra := justifyDistribution(alignContent, max(targetH-totalLinesH, 0), len(lines))
	curY := insets.Top + lineLeadY
	for li := range lines {
		ln := &lines[li]
		if li > 0 {
			curY += rowGap + lineGapExtra
		}
		leadX, stepX := justifyDistribution(mainAl, max(targetW-ln.mainUsed, 0), ln.end-ln.start)
		curX := insets.Left + leadX
		for i := ln.start; i < ln.end; i++ {
			it := &items[i]
			if i > ln.start {
				curX += colGap + stepX
			}
			ca := crossAl
			if v.styles[it.id].HasAlignSelf {
				ca = v.styles[it.id].AlignSelf
			}
			offY := crossAlignOffset(ca, it.crossSz, ln.crossSize)
			if ca == AlignBaseline && ln.maxBase > 0 {
				offY = ln.maxBase - it.baseline
			}
			px := curX
			if rtl {
				px = insets.Left + (targetW - (curX - insets.Left + it.mainSize))
			}
			v.boxes[it.id].Rect[0], v.boxes[it.id].Rect[1] = px, curY+offY
			curX += it.mainSize
		}
		curY += ln.crossSize
	}

	if lines[0].maxBase > 0 {
		outBaseline = insets.Top + lines[0].maxBase
	} else if base0 := v.nodeBaseline(items[0].id); base0 > 0 {
		outBaseline = insets.Top + base0
	}
	v.layoutChildScratch, v.layoutLineScratch = v.layoutChildScratch[:childBase], v.layoutLineScratch[:lineBase]
	return usedW, usedH, outBaseline, hasFloat
}
