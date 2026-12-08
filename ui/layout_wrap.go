package ui

import "math"

func (v *View) layoutWrap(parent NodeID, rtl bool, insets Edge, innerW, innerH float32, hugW, hugH bool) (usedW, usedH, outBaseline float32, hasFloat bool) {
	n := v.nodes.at(int(parent))
	var colGap, rowGap float32
	var alignContent Align
	if n.coldLayout != 0 {
		cl := v.coldLayouts.at(int(n.coldLayout))
		colGap = cl.gap[0]
		rowGap = cl.gap[1]
		if cl.extraIdx != 0 {
			alignContent = v.coldLayoutExtras.at(int(cl.extraIdx)).alignContent
		}
	}
	mainAl := n.mainAlign()
	crossAl := n.crossAlign()

	childBase := len(v.layoutChildScratch)
	lineBase := len(v.layoutLineScratch)

	v.preLayoutWrapOrColChildren(parent, innerW, rtl)

	for ch := n.firstChild; ch != 0; ch = v.nodes.at(int(ch)).nextSibling {
		cn := v.nodes.at(int(ch))
		if cn.isCollapsed() || v.isTransparentEmptyScope(ch) {
			v.layoutNodeAt(ch, 0, 0, 0, 0, true, true, true, rtl)
			continue
		}
		if v.isEffectiveFloat(ch) {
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
	if hugW && v.nodes.at(int(parent)).sizeKind(0) != SizePercent {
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
			cn := v.nodes.at(int(it.id))
			prevRect := cn.rect
			it.x, it.y = prevRect[0], prevRect[1]
			v.layoutNodeAt(it.id, 0, 0, it.mainSize, innerH, true, false, false, rtl)
			cr := v.nodes.at(int(it.id)).rect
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
			cn := v.nodes.at(int(it.id))
			ca := crossAl
			if sa, ok := cn.alignSelf(); ok {
				ca = sa
			}
			var offY float32
			if ca == AlignBaseline && ln.maxBase > 0 {
				offY = ln.maxBase - it.baseline
			} else {
				offY = crossAlignOffset(ca, it.crossSz, ln.crossSize)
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
