package ui

import "math"

func (v *View) layoutLinear(parent NodeID, horizontal, rtl bool, insets Edge, innerW, innerH float32, hugW, hugH bool) (usedMain, maxCross, outBaseline float32, hasFloat bool) {
	n := v.nodes.at(int(parent))
	var gap float32
	if n.coldLayout != 0 {
		if horizontal {
			gap = v.coldLayouts.at(int(n.coldLayout)).gap[0]
		} else {
			gap = v.coldLayouts.at(int(n.coldLayout)).gap[1]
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

	if !horizontal {
		v.preLayoutWrapOrColChildren(parent, innerW, rtl)
	}

	startMain := insets.Left
	startCross := insets.Top
	if !horizontal {
		startMain = insets.Top
		startCross = insets.Left
	}

	var startCh NodeID = n.firstChild
	var prefixVis int
	prefixPos := startMain
	tailStartMain := startMain
	tailAvailMain := availMain

	// Single-pass fast path: LTR, AlignStart main, AlignStart (or fixed-cross AlignStretch), no flex/extra/shrink/non-leaf-hug.
	if !rtl && mainAl == AlignStart && (crossAl == AlignStart || (!hugCross && crossAl == AlignStretch)) {
		for ch := n.firstChild; ch != 0; ch = v.nodes.at(int(ch)).nextSibling {
			cn := v.nodes.at(int(ch))
			if cn.isCollapsed() || v.isTransparentEmptyScope(ch) {
				v.layoutNodeAt(ch, 0, 0, 0, 0, true, true, true, false)
				continue
			}
			if v.isEffectiveFloat(ch) {
				hasFloat = true
				continue
			}
			ca := crossAl
			if sa, ok := cn.alignSelf(); ok {
				if sa != AlignStart && (hugCross || sa != AlignStretch) {
					break
				}
				ca = sa
			}
			if cn.coldLayout != 0 && v.coldLayouts.at(int(cn.coldLayout)).extraIdx != 0 {
				break
			}
			if v.effectiveShrinkWeight(ch, cn, horizontal) > 0 {
				break
			}
			var szW, szH Size
			if cn.kind == nodeScope {
				szW = v.effectiveAxis(ch, 0)
				szH = v.effectiveAxis(ch, 1)
			} else {
				szW = cn.sizeAt(0)
				szH = cn.sizeAt(1)
			}
			mainAxis, crossAxis := szW, szH
			if !horizontal {
				mainAxis, crossAxis = szH, szW
			}
			if mainAxis.Kind == SizeFill {
				break
			}
			fixedMain := mainAxis.Kind == SizeFixed || mainAxis.Kind == SizePercent
			if !fixedMain && (cn.firstChild != 0 || cn.kind == nodeScope) {
				break
			}
			if prefixVis > 0 {
				prefixPos += gap
			}
			crossFill := crossAxis.Kind == SizeFill || (ca == AlignStretch && crossAxis.Kind == SizeAuto)
			if fixedMain {
				mainSz := resolveAxis(mainAxis, availMain, false)
				if horizontal {
					v.layoutNodeAt(ch, prefixPos, startCross, mainSz, innerH, true, crossFill, true, false)
				} else {
					v.layoutNodeAt(ch, startCross, prefixPos, innerW, mainSz, crossFill, true, true, false)
				}
			} else {
				if horizontal {
					v.layoutNodeAt(ch, prefixPos, startCross, innerW, innerH, false, crossFill, true, false)
				} else {
					v.layoutNodeAt(ch, startCross, prefixPos, innerW, innerH, crossFill, false, true, false)
				}
			}
			if cn := v.nodes.at(int(ch)); cn.kind == nodeText && cn.coldText != 0 && (horizontal || crossFill) {
				var cInsets Edge
				if cn.coldLayout != 0 || cn.coldPaint != 0 {
					cInsets = v.nodeContentInsets(ch, v.resolveRTL(ch, false))
				}
				v.coldTexts.at(int(cn.coldText)).lastMaxW = max(cn.rect[2]-cInsets.Left-cInsets.Right, 0)
			}
			cr := v.nodes.at(int(ch)).rect
			var cMain, cCross float32
			if horizontal {
				cMain, cCross = cr[2], cr[3]
			} else {
				cMain, cCross = cr[3], cr[2]
			}
			if cCross > maxCross {
				maxCross = cCross
			}
			if prefixVis == 0 {
				if rawBase := v.nodeBaseline(ch); rawBase > 0 {
					outBaseline = cr[1] + rawBase
				}
			}
			prefixPos += cMain
			prefixVis++
			startCh = v.nodes.at(int(ch)).nextSibling
			continue
		}
		if startCh == 0 {
			return prefixPos - startMain, maxCross, outBaseline, hasFloat
		}
		// Bailed at a complex child: hand off remaining siblings to the general solver.
		if prefixVis > 0 {
			tailStartMain = prefixPos + gap
			tailAvailMain = availMain - (prefixPos - startMain) - gap
		}
	} else if !rtl && !hugMain && n.firstChild == 0 {
		return 0, 0, 0, false
	}

	baseIdx := len(v.layoutChildScratch)

	var fixedSum, totalFlex float32
	hasShrink := false
	for ch := startCh; ch != 0; ch = v.nodes.at(int(ch)).nextSibling {
		cn := v.nodes.at(int(ch))
		if cn.isCollapsed() || v.isTransparentEmptyScope(ch) {
			v.layoutNodeAt(ch, 0, 0, 0, 0, true, true, true, rtl)
			continue
		}
		if v.isEffectiveFloat(ch) {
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
		shrinkW := v.effectiveShrinkWeight(ch, cn, horizontal)
		if cn.coldLayout != 0 && v.coldLayouts.at(int(cn.coldLayout)).extraIdx != 0 {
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
	rem := tailAvailMain - fixedSum - totalGaps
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
	var maxAscentBase, maxDescentBase float32
	hasBaselineChild := false
	needPass3 := rtl || mainAl != AlignStart || (crossAl != AlignStart && (hugCross || crossAl != AlignStretch))

	pos := tailStartMain
	for i := range items {
		it := &items[i]
		if i > 0 {
			pos += gap
		}
		cn := v.nodes.at(int(it.id))
		ca := crossAl
		if sa, ok := cn.alignSelf(); ok {
			ca = sa
			if ca != AlignStart && (hugCross || ca != AlignStretch) {
				needPass3 = true
			}
		}
		crossAxis := v.effectiveAxis(it.id, 1)
		if !horizontal {
			crossAxis = v.effectiveAxis(it.id, 0)
		}
		wantCrossStretch := crossAxis.Kind == SizeFill || (ca == AlignStretch && crossAxis.Kind == SizeAuto)
		if hugCross && wantCrossStretch {
			needPass3 = true
		}
		crossFill := !hugCross && wantCrossStretch

		prevRect := cn.rect
		if horizontal {
			v.layoutNodeAt(it.id, pos, startCross, it.mainSize, innerH, true, crossFill, !needPass3, rtl)
		} else {
			v.layoutNodeAt(it.id, startCross, pos, innerW, it.mainSize, crossFill, true, !needPass3, rtl)
		}
		if cn := v.nodes.at(int(it.id)); cn.kind == nodeText && cn.coldText != 0 && (horizontal || crossFill) {
			var cInsets Edge
			if cn.coldLayout != 0 || cn.coldPaint != 0 {
				cInsets = v.nodeContentInsets(it.id, v.resolveRTL(it.id, rtl))
			}
			v.coldTexts.at(int(cn.coldText)).lastMaxW = max(cn.rect[2]-cInsets.Left-cInsets.Right, 0)
		}

		cr := v.nodes.at(int(it.id)).rect
		var rawBase float32
		if (horizontal && ca == AlignBaseline) || (prefixVis == 0 && i == 0) {
			rawBase = v.nodeBaseline(it.id)
		}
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
		if prefixVis == 0 && i == 0 && !hasBaselineChild && rawBase > 0 {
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

	leadExtra, stepExtra := justifyDistribution(mainAl, max(availMain-rawUsedMain, 0), prefixVis+len(items))
	outBaseline = v.finalizeLinearFixup(items, insets, horizontal, rtl, hugCross, availCross, maxCross, gap, tailStartMain, leadExtra, stepExtra, availMain, startCross, crossAl, maxAscentBase, hasBaselineChild, prefixVis == 0, outBaseline)

	v.layoutChildScratch = v.layoutChildScratch[:baseIdx]
	return usedMain, maxCross, outBaseline, hasFloat
}

func (v *View) finalizeLinearFixup(
	items []layoutChildItem,
	insets Edge,
	horizontal, rtl, hugCross bool,
	availCross, maxCross, gap, startMain, leadExtra, stepExtra, rtlExtent, startCross float32,
	crossAl Align,
	maxAscentBase float32,
	hasBaselineChild, checkFirstBaseline bool,
	outBaseline float32,
) float32 {
	finalCrossAvail := availCross
	if hugCross {
		finalCrossAvail = maxCross
	}
	curMain := startMain + leadExtra
	for i := range items {
		it := &items[i]
		if i > 0 {
			curMain += gap + stepExtra
		}
		cn := v.nodes.at(int(it.id))
		ca := crossAl
		if sa, ok := cn.alignSelf(); ok {
			ca = sa
		}
		ca = flipRTLAlign(ca, rtl && !horizontal)

		crossAxis := v.effectiveAxis(it.id, 1)
		if !horizontal {
			crossAxis = v.effectiveAxis(it.id, 0)
		}
		wantCrossStretch := hugCross && finalCrossAvail > 0 &&
			(crossAxis.Kind == SizeFill || (ca == AlignStretch && crossAxis.Kind == SizeAuto)) &&
			it.crossSz != finalCrossAvail

		effCross := it.crossSz
		if wantCrossStretch {
			effCross = finalCrossAvail
		}
		var crossOff float32
		if horizontal && ca == AlignBaseline {
			crossOff = maxAscentBase - it.baseline
		} else {
			crossOff = crossAlignOffset(ca, effCross, finalCrossAvail)
		}

		px, py := curMain, startCross+crossOff
		if !horizontal {
			px, py = startCross+crossOff, curMain
		}
		if horizontal && rtl {
			px = insets.Left + (rtlExtent - (curMain - insets.Left + it.mainSize))
		}
		if wantCrossStretch {
			if horizontal {
				v.layoutNodeAt(it.id, px, py, it.mainSize, finalCrossAvail, true, true, true, rtl)
			} else {
				v.layoutNodeAt(it.id, px, py, finalCrossAvail, it.mainSize, true, true, true, rtl)
			}
			it.frozen = true
			cn = v.nodes.at(int(it.id))
		}
		cn.rect[0] = px
		cn.rect[1] = py
		if checkFirstBaseline && i == 0 && !hasBaselineChild {
			if b0 := v.nodeBaseline(it.id); b0 > 0 {
				outBaseline = py + b0
			}
		}
		if it.frozen || cn.rect[0] != it.x || cn.rect[1] != it.y {
			v.markLayoutCommitDirty(it.id)
		}
		curMain += it.mainSize
	}
	return outBaseline
}

// layoutLinearHugMain lays out wrap-content linear containers in one direct pass
// without a speculative pre-measure walk (neither fill-grow nor shrink can fire when hugMain is true).
func (v *View) layoutLinearHugMain(parent NodeID, horizontal, rtl bool, insets Edge, innerW, innerH, availMain, availCross float32, hugCross bool, gap float32, crossAl Align) (usedMain, maxCross, outBaseline float32, hasFloat bool) {
	n := v.nodes.at(int(parent))
	startMain := insets.Left
	startCross := insets.Top
	if !horizontal {
		startMain = insets.Top
		startCross = insets.Left
	}

	needFixup := rtl || (crossAl != AlignStart && (hugCross || crossAl != AlignStretch))
	baseIdx := len(v.layoutChildScratch)
	var maxAscentBase, maxDescentBase float32
	hasBaselineChild := false
	pos := startMain
	visCount := 0

	if !horizontal {
		v.preLayoutWrapOrColChildren(parent, innerW, rtl)
	}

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
		if visCount > 0 {
			pos += gap
		}

		mainAxis := v.effectiveAxis(ch, 0)
		crossAxis := v.effectiveAxis(ch, 1)
		if !horizontal {
			mainAxis, crossAxis = crossAxis, mainAxis
		}
		ca := crossAl
		if sa, ok := cn.alignSelf(); ok {
			ca = sa
		}
		wantCrossStretch := crossAxis.Kind == SizeFill || (ca == AlignStretch && crossAxis.Kind == SizeAuto)
		if !needFixup && ((ca != AlignStart && (hugCross || ca != AlignStretch)) || (hugCross && wantCrossStretch)) {
			needFixup = true
			for prev := n.firstChild; prev != ch; prev = v.nodes.at(int(prev)).nextSibling {
				pn := v.nodes.at(int(prev))
				if pn.isCollapsed() || v.isTransparentEmptyScope(prev) || v.isEffectiveFloat(prev) {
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
		crossFill := !hugCross && wantCrossStretch

		var cMinW, cMinH, cAspect float32
		cMaxW, cMaxH := float32(math.MaxFloat32), float32(math.MaxFloat32)
		hasExtra := cn.coldLayout != 0 && v.coldLayouts.at(int(cn.coldLayout)).extraIdx != 0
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
		if cn := v.nodes.at(int(ch)); cn.kind == nodeText && cn.coldText != 0 && ((horizontal && (mainAxis.Kind != SizeAuto || hasExtra)) || (!horizontal && crossFill)) {
			var cInsets Edge
			if cn.coldLayout != 0 || cn.coldPaint != 0 {
				cInsets = v.nodeContentInsets(ch, v.resolveRTL(ch, rtl))
			}
			v.coldTexts.at(int(cn.coldText)).lastMaxW = max(cn.rect[2]-cInsets.Left-cInsets.Right, 0)
		}

		cr := v.nodes.at(int(ch)).rect
		var cMain, cCross float32
		if horizontal {
			cMain, cCross = cr[2], cr[3]
		} else {
			cMain, cCross = cr[3], cr[2]
		}
		var rawBase float32
		if (horizontal && ca == AlignBaseline) || visCount == 0 {
			rawBase = v.nodeBaseline(ch)
		}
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
	outBaseline = v.finalizeLinearFixup(items, insets, horizontal, rtl, hugCross, availCross, maxCross, gap, startMain, 0, 0, usedMain, startCross, crossAl, maxAscentBase, hasBaselineChild, true, outBaseline)

	v.layoutChildScratch = v.layoutChildScratch[:baseIdx]
	return usedMain, maxCross, outBaseline, hasFloat
}
