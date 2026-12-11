package ui

import "math"

func (v *View) layoutAxisChild(ch NodeID, horizontal bool, mainPos, crossPos, mainAvail, crossAvail float32, fillMain, fillCross, markPos, rtl bool) {
	if v.deferClipActive {
		prevL, prevR, prevT, prevB := v.deferWinLeft, v.deferWinRight, v.deferWinTop, v.deferWinBot
		if horizontal {
			v.deferWinLeft, v.deferWinRight = prevL-mainPos, prevR-mainPos
			v.deferWinTop, v.deferWinBot = prevT-crossPos, prevB-crossPos
			v.layoutNodeAt(ch, mainPos, crossPos, mainAvail, crossAvail, fillMain, fillCross, markPos, rtl)
		} else {
			v.deferWinTop, v.deferWinBot = prevT-mainPos, prevB-mainPos
			v.deferWinLeft, v.deferWinRight = prevL-crossPos, prevR-crossPos
			v.layoutNodeAt(ch, crossPos, mainPos, crossAvail, mainAvail, fillCross, fillMain, markPos, rtl)
		}
		v.deferWinLeft, v.deferWinRight, v.deferWinTop, v.deferWinBot = prevL, prevR, prevT, prevB
		return
	}
	if horizontal {
		v.layoutNodeAt(ch, mainPos, crossPos, mainAvail, crossAvail, fillMain, fillCross, markPos, rtl)
		return
	}
	v.layoutNodeAt(ch, crossPos, mainPos, crossAvail, mainAvail, fillCross, fillMain, markPos, rtl)
}

func (v *View) unwrapDeferTarget(ch NodeID) bool {
	cur := ch
	for {
		hdr, st := v.hdr(cur), v.sty(cur)
		if hdr.Flags&(nodeFlagAnchor|nodeFlagPortal|nodeFlagFloat|nodeFlagCollapsed) != 0 || hasSizeLimits(st) || st.HasOnLayout || v.vis(cur).HasTransform {
			return false
		}
		if hdr.Kind != nodeScope {
			return true
		}
		if hdr.OwnedScope != 0 && int(hdr.OwnedScope) < len(v.scopes) && v.scopes[hdr.OwnedScope].forDeferred {
			return true
		}
		if hdr.FirstChild == 0 || v.hdr(hdr.FirstChild).NextSibling != 0 {
			return false
		}
		cur = hdr.FirstChild
	}
}

func (v *View) markSubtreeDeferredUp(ch NodeID) {
	for p := v.hdr(ch).Parent; p != 0 && int(p) < v.nodeLen(); p = v.hdr(p).Parent {
		ph := v.hdr(p)
		if ph.Flags&nodeFlagSubtreeDeferred != 0 {
			break
		}
		ph.Flags |= nodeFlagSubtreeDeferred
		if p == v.deferScrollNode {
			break
		}
	}
}

func (v *View) deferLinearItem(ch NodeID, horizontal bool, mainPos, crossPos, cMain, cCross float32) {
	chHdr := v.hdr(ch)
	wasDeferred := chHdr.Flags&nodeFlagDeferredLayout != 0
	if horizontal {
		v.setNodeRectLayout(ch, mainPos, crossPos, cMain, cCross)
		box := v.box(ch)
		box.ContentW, box.ContentH, box.Baseline = cMain, cCross, 0
	} else {
		v.setNodeRectLayout(ch, crossPos, mainPos, cCross, cMain)
		box := v.box(ch)
		box.ContentW, box.ContentH, box.Baseline = cCross, cMain, 0
	}
	chHdr.Flags |= nodeFlagDeferredLayout
	chHdr.Dirty &^= nodeDirtyLayout | nodeDirtySubtreeLayout | nodeDirtyCacheCleared
	v.markSubtreeDeferredUp(ch)
	if !wasDeferred && chHdr.Flags&nodeFlagEmitted != 0 {
		v.propagateEmitDirtyUp(ch)
		v.orderEmitDirty = true
	}
	if v.deferScrollNode != 0 {
		if sn := v.scrolls[v.deferScrollNode]; sn != nil {
			sn.hasDeferred = true
			v.hasDeferredScroll.Store(true)
		}
	}
}

func (v *View) tryDeferLinearChild(ch NodeID, horizontal, hugCross, crossFill bool, mainAxis, crossAxis Size, pos, startCross, availCross, cMain, cMin, cMax float32, markPos bool) (bool, float32) {
	if !v.deferClipActive || hugCross || (mainAxis.Kind != SizeFixed && mainAxis.Kind != SizePercent) {
		return false, 0
	}
	var cCross float32
	if crossAxis.Kind == SizeFixed || crossAxis.Kind == SizePercent {
		cCross = resolveAxis(crossAxis, availCross, false)
	} else if crossFill {
		cCross = availCross
	} else {
		return false, 0
	}
	if cCross = min(max(cCross, cMin), cMax); !v.unwrapDeferTarget(ch) {
		return false, 0
	}
	winStart, winEnd := v.deferWinTop, v.deferWinBot
	if horizontal {
		winStart, winEnd = v.deferWinLeft, v.deferWinRight
	}
	chHdr := v.hdr(ch)
	if pos+cMain < winStart || pos > winEnd {
		v.deferLinearItem(ch, horizontal, pos, startCross, cMain, cCross)
		return true, cCross
	}
	if chHdr.Flags&nodeFlagDeferredLayout != 0 {
		chHdr.Flags &^= nodeFlagDeferredLayout
		chHdr.Dirty |= nodeDirtyLayout | nodeDirtyEmitSelf
		v.propagateEmitDirtyUp(ch)
		v.orderEmitDirty = true
	}
	return false, 0
}

func (v *View) linearChildAxes(ch NodeID, horizontal bool) (mainAxis, crossAxis Size) {
	if horizontal {
		return v.effectiveAxis(ch, 0), v.effectiveAxis(ch, 1)
	}
	return v.effectiveAxis(ch, 1), v.effectiveAxis(ch, 0)
}

func (v *View) layoutLinear(parent NodeID, horizontal, rtl bool, insets Edge, innerW, innerH float32, hugW, hugH bool) (usedMain, maxCross, outBaseline float32, hasFloat bool) {
	hdr, st := v.hdr(parent), v.sty(parent)
	gap := st.GapRow
	availMain, availCross := innerH, innerW
	hugMain, hugCross := hugH, hugW
	startMain, startCross := insets.Top, insets.Left
	if horizontal {
		gap = st.GapCol
		availMain, availCross = innerW, innerH
		hugMain, hugCross = hugW, hugH
		startMain, startCross = insets.Left, insets.Top
	}
	mainAl, crossAl := st.MainAlign, st.CrossAlign

	if hugMain {
		return v.layoutLinearHugMain(parent, horizontal, rtl, insets, innerW, innerH, availMain, availCross, hugCross, gap, crossAl)
	}

	startCh := hdr.FirstChild
	var prefixVis int
	prefixPos := startMain
	tailStartMain, tailAvailMain := startMain, availMain

	// Single-pass fast path: LTR, AlignStart main, AlignStart (or fixed-cross AlignStretch), no flex/limits/shrink/non-leaf-hug.
	if !rtl && mainAl == AlignStart && (crossAl == AlignStart || (!hugCross && crossAl == AlignStretch)) {
		for ch := hdr.FirstChild; ch != 0; ch = v.hdr(ch).NextSibling {
			chHdr, chSt := v.hdr(ch), v.sty(ch)
			if chHdr.Flags&nodeFlagCollapsed != 0 || v.isTransparentEmptyScope(ch) {
				v.layoutNodeAt(ch, 0, 0, 0, 0, true, true, true, false)
				continue
			}
			if v.isEffectiveFloat(ch) {
				hasFloat = true
				continue
			}
			if fl := v.activeForListAt(parent, ch); fl != nil && fl.horizontal == horizontal && !hugCross {
				if prefixVis > 0 {
					prefixPos += gap
				}
				var lastCh NodeID
				prefixPos, maxCross, outBaseline, lastCh = v.layoutForListLinear(fl, parent, horizontal, rtl, prefixPos, startCross, availMain, availCross, hugCross, gap, crossAl, prefixVis, maxCross, outBaseline)
				prefixVis += len(fl.nodes)
				startCh = v.hdr(lastCh).NextSibling
				ch = lastCh
				continue
			}
			ca := crossAl
			if chSt.HasAlignSelf {
				if chSt.AlignSelf != AlignStart && (hugCross || chSt.AlignSelf != AlignStretch) {
					break
				}
				ca = chSt.AlignSelf
			}
			if hasSizeLimits(chSt) || v.effectiveShrinkWeight(ch, horizontal) > 0 {
				break
			}
			mainAxis, crossAxis := v.linearChildAxes(ch, horizontal)
			if mainAxis.Kind == SizeFill {
				break
			}
			fixedMain := mainAxis.Kind == SizeFixed || mainAxis.Kind == SizePercent
			if !fixedMain && (chHdr.FirstChild != 0 || chHdr.Kind == nodeScope) {
				break
			}
			if prefixVis > 0 {
				prefixPos += gap
			}
			crossFill := crossAxis.Kind == SizeFill || (ca == AlignStretch && crossAxis.Kind == SizeAuto)
			mainArg := availMain
			if fixedMain {
				mainArg = resolveAxis(mainAxis, availMain, false)
			}
			cMain, cCross := mainArg, float32(0)
			if deferred, dc := v.tryDeferLinearChild(ch, horizontal, hugCross, crossFill, mainAxis, crossAxis, prefixPos, startCross, availCross, mainArg, 0, math.MaxFloat32, true); deferred {
				cCross = dc
			} else {
				v.layoutAxisChild(ch, horizontal, prefixPos, startCross, mainArg, availCross, fixedMain, crossFill, true, false)
				cr := v.box(ch).Rect
				cMain, cCross = cr[3], cr[2]
				if horizontal {
					cMain, cCross = cr[2], cr[3]
				}
				if prefixVis == 0 {
					if rawBase := v.nodeBaseline(ch); rawBase > 0 {
						outBaseline = cr[1] + rawBase
					}
				}
			}
			maxCross = max(maxCross, cCross)
			prefixPos += cMain
			prefixVis++
			startCh = v.hdr(ch).NextSibling
		}
		if startCh == 0 {
			return prefixPos - startMain, maxCross, outBaseline, hasFloat
		}
		startCh = hdr.FirstChild
		prefixVis = 0
		tailStartMain = startMain
		tailAvailMain = availMain
		maxCross = 0
		outBaseline = 0
		hasFloat = false
	} else if !rtl && hdr.FirstChild == 0 {
		return 0, 0, 0, false
	}

	baseIdx := len(v.layoutChildScratch)
	var fixedSum, totalFlex float32
	hasShrink := false

	for ch := startCh; ch != 0; ch = v.hdr(ch).NextSibling {
		chHdr, chSt := v.hdr(ch), v.sty(ch)
		if chHdr.Flags&nodeFlagCollapsed != 0 || v.isTransparentEmptyScope(ch) {
			v.layoutNodeAt(ch, 0, 0, 0, 0, true, true, true, rtl)
			continue
		}
		if v.isEffectiveFloat(ch) {
			hasFloat = true
			continue
		}
		mainAxis, crossAxis := v.linearChildAxes(ch, horizontal)
		var cMinW, cMinH, cAspect float32
		cMaxW, cMaxH := float32(math.MaxFloat32), float32(math.MaxFloat32)
		if hasSizeLimits(chSt) {
			cMinW, cMaxW, cMinH, cMaxH, cAspect = v.sizeLimits(ch, innerW, innerH)
		}
		mMin, mMax, cMin, cMax := cMinH, cMaxH, cMinW, cMaxW
		if horizontal {
			mMin, mMax, cMin, cMax = cMinW, cMaxW, cMinH, cMaxH
		}

		it := layoutChildItem{
			id: ch, mainMin: mMin, mainMax: mMax, crossMin: cMin, crossMax: cMax,
			shrinkW: v.effectiveShrinkWeight(ch, horizontal),
		}
		switch mainAxis.Kind {
		case SizeFill:
			it.flexW = mainAxis.Val
			if it.shrinkW == 0 {
				it.shrinkW = mainAxis.Val
			}
			it.mainSize = mMin
			totalFlex += it.flexW
		case SizeFixed, SizePercent:
			it.mainSize = min(max(resolveAxis(mainAxis, availMain, false), mMin), mMax)
		default:
			if chHdr.FirstChild == 0 && !chSt.HasCustom && chHdr.Kind != nodeText && chHdr.Kind != nodeScope {
				it.mainSize = mMin
			} else {
				mw, mh, _ := v.measureNode(ch, innerW, innerH, false, false, rtl)
				ms := mh
				if horizontal {
					ms = mw
				}
				it.mainSize = min(max(ms, mMin), mMax)
			}
			if cAspect > 0 && (crossAxis.Kind == SizeFixed || crossAxis.Kind == SizePercent) {
				cv := min(max(resolveAxis(crossAxis, availCross, false), cMin), cMax)
				if !horizontal {
					it.mainSize = min(max(cv/cAspect, mMin), mMax)
				} else {
					it.mainSize = min(max(cv*cAspect, mMin), mMax)
				}
			}
		}
		fixedSum += it.mainSize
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

	// Freeze-and-redistribute flex loop for surplus (Fill) and deficit (Shrink) clamping.
	rem := tailAvailMain - fixedSum - totalGaps
	if totalFlex > 0 && rem > 1e-4 {
		distributeFlexClamp(items, rem, true)
	} else if hasShrink && rem < -1e-4 {
		distributeFlexClamp(items, -rem, false)
	}

	var maxAscentBase, maxDescentBase float32
	hasBaselineChild := false
	needPass3 := rtl || mainAl != AlignStart || (crossAl != AlignStart && (hugCross || crossAl != AlignStretch))
	pos := tailStartMain
	for i := range items {
		it := &items[i]
		if i > 0 {
			pos += gap
		}
		chSt := v.sty(it.id)
		ca := crossAl
		if chSt.HasAlignSelf {
			ca = chSt.AlignSelf
			if ca != AlignStart && (hugCross || ca != AlignStretch) {
				needPass3 = true
			}
		}
		_, crossAxis := v.linearChildAxes(it.id, horizontal)
		wantCrossStretch := crossAxis.Kind == SizeFill || (ca == AlignStretch && crossAxis.Kind == SizeAuto)
		if hugCross && wantCrossStretch {
			needPass3 = true
		}
		prevRect := v.box(it.id).Rect
		pass1CrossAvail := availCross
		if hugCross && crossAxis.Kind == SizeFill {
			pass1CrossAvail = 0
		}
		mainAxis, crossAxis := v.linearChildAxes(it.id, horizontal)
		deferred := false
		if chSt.Aspect == 0 {
			deferred, _ = v.tryDeferLinearChild(it.id, horizontal, hugCross, !hugCross && wantCrossStretch, mainAxis, crossAxis, pos, startCross, availCross, it.mainSize, it.crossMin, it.crossMax, !needPass3)
		}
		if !deferred {
			v.layoutAxisChild(it.id, horizontal, pos, startCross, it.mainSize, pass1CrossAvail, true, !hugCross && wantCrossStretch, !needPass3, rtl)
		}

		cr := v.box(it.id).Rect
		var rawBase float32
		if (horizontal && ca == AlignBaseline) || (prefixVis == 0 && i == 0) {
			rawBase = v.nodeBaseline(it.id)
		}
		if horizontal {
			it.mainSize, it.crossSz, it.baseline = cr[2], cr[3], rawBase
			if it.baseline <= 0 {
				it.baseline = cr[3]
			}
		} else {
			it.mainSize, it.crossSz, it.baseline = cr[3], cr[2], rawBase
		}
		if horizontal && ca == AlignBaseline {
			hasBaselineChild, needPass3 = true, true
			maxAscentBase = max(maxAscentBase, it.baseline)
			maxDescentBase = max(maxDescentBase, it.crossSz-it.baseline)
		} else {
			maxCross = max(maxCross, it.crossSz)
		}
		if prefixVis == 0 && i == 0 && !hasBaselineChild && rawBase > 0 {
			outBaseline = cr[1] + rawBase
		}
		it.x, it.y = prevRect[0], prevRect[1]
		it.frozen = prevRect[2] != cr[2] || prevRect[3] != cr[3]
		pos += it.mainSize
	}

	if hasBaselineChild {
		maxCross = max(maxCross, maxAscentBase+maxDescentBase)
		outBaseline = insets.Top + maxAscentBase
	}
	usedMain = pos - startMain
	if !needPass3 {
		v.layoutChildScratch = v.layoutChildScratch[:baseIdx]
		return usedMain, maxCross, outBaseline, hasFloat
	}
	leadExtra, stepExtra := justifyDistribution(mainAl, max(availMain-usedMain, 0), prefixVis+len(items))
	outBaseline = v.finalizeLinearFixup(items, insets, horizontal, rtl, hugCross, availCross, maxCross, gap, tailStartMain, leadExtra, stepExtra, availMain, startCross, crossAl, maxAscentBase, hasBaselineChild, prefixVis == 0, outBaseline)
	v.layoutChildScratch = v.layoutChildScratch[:baseIdx]
	return usedMain, maxCross, outBaseline, hasFloat
}

func (v *View) finalizeLinearFixup(
	items []layoutChildItem, insets Edge, horizontal, rtl, hugCross bool,
	availCross, maxCross, gap, startMain, leadExtra, stepExtra, rtlExtent, startCross float32,
	crossAl Align, maxAscentBase float32, hasBaselineChild, checkFirstBaseline bool, outBaseline float32,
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
		ca := crossAl
		if v.sty(it.id).HasAlignSelf {
			ca = v.sty(it.id).AlignSelf
		}
		ca = flipRTLAlign(ca, rtl && !horizontal)

		_, crossAxis := v.linearChildAxes(it.id, horizontal)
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
			v.layoutAxisChild(it.id, horizontal, curMain, startCross+crossOff, it.mainSize, finalCrossAvail, true, true, true, rtl)
		}
		v.box(it.id).Rect[0], v.box(it.id).Rect[1] = px, py
		if checkFirstBaseline && i == 0 && !hasBaselineChild {
			if b0 := v.nodeBaseline(it.id); b0 > 0 {
				outBaseline = py + b0
			}
		}
		curMain += it.mainSize
	}
	return outBaseline
}

func (v *View) layoutLinearHugMain(parent NodeID, horizontal, rtl bool, insets Edge, innerW, innerH, availMain, availCross float32, hugCross bool, gap float32, crossAl Align) (usedMain, maxCross, outBaseline float32, hasFloat bool) {
	hdr := v.hdr(parent)
	startMain, startCross := insets.Top, insets.Left
	if horizontal {
		startMain, startCross = insets.Left, insets.Top
	}
	needFixup := rtl || (crossAl != AlignStart && (hugCross || crossAl != AlignStretch))
	baseIdx := len(v.layoutChildScratch)
	var maxAscentBase, maxDescentBase float32
	hasBaselineChild := false
	pos := startMain
	visCount := 0

	for ch := hdr.FirstChild; ch != 0; ch = v.hdr(ch).NextSibling {
		chHdr, chSt := v.hdr(ch), v.sty(ch)
		if chHdr.Flags&nodeFlagCollapsed != 0 || v.isTransparentEmptyScope(ch) {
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
		if fl := v.activeForListAt(parent, ch); fl != nil && fl.horizontal == horizontal && !rtl && (!hugCross || crossAl == AlignStart) && !needFixup {
			var lastCh NodeID
			pos, maxCross, outBaseline, lastCh = v.layoutForListLinear(fl, parent, horizontal, rtl, pos, startCross, availMain, availCross, hugCross, gap, crossAl, visCount, maxCross, outBaseline)
			visCount += len(fl.nodes)
			ch = lastCh
			continue
		}

		mainAxis, crossAxis := v.linearChildAxes(ch, horizontal)
		ca := crossAl
		if chSt.HasAlignSelf {
			ca = chSt.AlignSelf
		}
		wantCrossStretch := crossAxis.Kind == SizeFill || (ca == AlignStretch && crossAxis.Kind == SizeAuto)
		if !needFixup && ((ca != AlignStart && (hugCross || ca != AlignStretch)) || (hugCross && wantCrossStretch)) {
			needFixup = true
			for prev := v.hdr(parent).FirstChild; prev != ch; prev = v.hdr(prev).NextSibling {
				if v.hdr(prev).Flags&nodeFlagCollapsed != 0 || v.isTransparentEmptyScope(prev) || v.isEffectiveFloat(prev) {
					continue
				}
				pr := v.box(prev).Rect
				pMain, pCross := pr[3], pr[2]
				if horizontal {
					pMain, pCross = pr[2], pr[3]
				}
				pb := v.nodeBaseline(prev)
				if horizontal && pb <= 0 {
					pb = pr[3]
				}
				v.layoutChildScratch = append(v.layoutChildScratch, layoutChildItem{
					id: prev, mainSize: pMain, crossSz: pCross, baseline: pb, x: pr[0], y: pr[1],
				})
			}
		}
		crossFill := !hugCross && wantCrossStretch

		hasExtra := hasSizeLimits(chSt)
		var cMinW, cMinH, cAspect float32
		cMaxW, cMaxH := float32(math.MaxFloat32), float32(math.MaxFloat32)
		if hasExtra {
			cMinW, cMaxW, cMinH, cMaxH, cAspect = v.sizeLimits(ch, innerW, innerH)
		}
		mMin, mMax, cMin, cMax := cMinH, cMaxH, cMinW, cMaxW
		if horizontal {
			mMin, mMax, cMin, cMax = cMinW, cMaxW, cMinH, cMaxH
		}

		prevRect := v.box(ch).Rect
		mainSz := availMain
		fillMain := false
		if mainAxis.Kind == SizeFixed || mainAxis.Kind == SizePercent {
			mainSz, fillMain = min(max(resolveAxis(mainAxis, availMain, false), mMin), mMax), true
		} else if mainAxis.Kind == SizeFill {
			mainSz, fillMain = mMin, true
		} else if hasExtra && cAspect > 0 && (crossAxis.Kind == SizeFixed || crossAxis.Kind == SizePercent) {
			cv := min(max(resolveAxis(crossAxis, availCross, false), cMin), cMax)
			if horizontal {
				mainSz = min(max(cv*cAspect, mMin), mMax)
			} else {
				mainSz = min(max(cv/cAspect, mMin), mMax)
			}
			fillMain = true
		}
		pass1CrossAvail := availCross
		if hugCross && crossAxis.Kind == SizeFill {
			pass1CrossAvail = 0
		}
		deferred := false
		if !hasExtra || cAspect == 0 {
			deferred, _ = v.tryDeferLinearChild(ch, horizontal, hugCross, crossFill, mainAxis, crossAxis, pos, startCross, availCross, mainSz, cMin, cMax, !needFixup)
		}
		if !deferred {
			v.layoutAxisChild(ch, horizontal, pos, startCross, mainSz, pass1CrossAvail, fillMain, crossFill, !needFixup, rtl)
		}

		cr := v.box(ch).Rect
		cMain, cCross := cr[3], cr[2]
		if horizontal {
			cMain, cCross = cr[2], cr[3]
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
			maxAscentBase = max(maxAscentBase, itemBase)
			maxDescentBase = max(maxDescentBase, cCross-itemBase)
		} else {
			maxCross = max(maxCross, cCross)
		}
		if visCount == 0 && !hasBaselineChild && rawBase > 0 {
			outBaseline = cr[1] + rawBase
		}
		if needFixup {
			v.layoutChildScratch = append(v.layoutChildScratch, layoutChildItem{
				id: ch, mainSize: cMain, crossSz: cCross, baseline: itemBase,
				x: prevRect[0], y: prevRect[1], frozen: prevRect[2] != cr[2] || prevRect[3] != cr[3],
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
		maxCross = max(maxCross, maxAscentBase+maxDescentBase)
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

func distributeFlexClamp(items []layoutChildItem, amount float32, surplus bool) {
	for iter := 0; iter < len(items); iter++ {
		var wSum float32
		for i := range items {
			it := &items[i]
			if !it.frozen && ((surplus && it.flexW > 0) || (!surplus && it.shrinkW > 0 && it.mainSize > it.mainMin)) {
				if surplus {
					wSum += it.flexW
				} else {
					wSum += it.shrinkW
				}
			}
		}
		if wSum <= 0 || amount <= 1e-4 {
			return
		}
		clamped := false
		for i := range items {
			it := &items[i]
			if it.frozen {
				continue
			}
			if surplus && it.flexW > 0 && it.mainMin+amount*(it.flexW/wSum) > it.mainMax {
				amount -= it.mainMax - it.mainMin
				it.mainSize, it.frozen, clamped = it.mainMax, true, true
			} else if !surplus && it.shrinkW > 0 && it.mainSize > it.mainMin && it.mainSize-amount*(it.shrinkW/wSum) <= it.mainMin {
				amount -= it.mainSize - it.mainMin
				it.mainSize, it.frozen, clamped = it.mainMin, true, true
			}
		}
		if !clamped {
			for i := range items {
				it := &items[i]
				if it.frozen {
					continue
				}
				if surplus && it.flexW > 0 {
					it.mainSize = it.mainMin + amount*(it.flexW/wSum)
				} else if !surplus && it.shrinkW > 0 && it.mainSize > it.mainMin {
					it.mainSize -= amount * (it.shrinkW / wSum)
				}
			}
			return
		}
	}
}
