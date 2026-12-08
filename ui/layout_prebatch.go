package ui

import (
	"math"
	"slices"
)

const (
	uiPreLayoutMinChildren = 12
	uiPreLayoutMaxDepth    = 12
	uiPreLayoutMaxCollect  = 512
)

func (v *View) canPreLayoutText() bool {
	return v != nil && v.liveTexts > 0 && v.rt != nil && v.rt.Text != nil && v.rt.Text.ConcurrentShaping()
}

func (v *View) preLayoutWrapOrColChildren(parent NodeID, childAvailW float32, rtl bool) {
	if !v.canPreLayoutText() {
		return
	}
	n := v.nodes.at(int(parent))
	hasScroll := n.coldLayout != 0 && v.coldLayouts.at(int(n.coldLayout)).scrollIdx != 0
	isRoot := parent == v.rootNode
	count := 0
	for ch := n.firstChild; ch != 0; ch = v.nodes.at(int(ch)).nextSibling {
		cn := v.nodes.at(int(ch))
		if !cn.isCollapsed() && !v.isEffectiveFloat(ch) && !v.isTransparentEmptyScope(ch) {
			count++
			if hasScroll || isRoot || count >= uiPreLayoutMinChildren {
				break
			}
		}
	}
	if count == 0 || (!hasScroll && !isRoot && count < uiPreLayoutMinChildren) {
		return
	}
	v.preLayoutScratch = slices.Grow(v.preLayoutScratch[:0], 128)
	var gap, estY float32
	trackY := false
	var scrollTop layoutScrollCtx
	if n.kind == nodeCol && len(v.layoutScrollStack) > 0 {
		scrollTop = v.layoutScrollStack[len(v.layoutScrollStack)-1]
		if !scrollTop.invalid && scrollTop.axes&ScrollVertical != 0 && scrollTop.vpH > 0 {
			trackY = true
			if n.coldLayout != 0 {
				gap = v.coldLayouts.at(int(n.coldLayout)).gap[1]
				estY = scrollTop.relY + v.coldLayouts.at(int(n.coldLayout)).pad.Top
			} else {
				estY = scrollTop.relY
			}
		}
	}
	inScrollCol := n.kind == nodeCol && len(v.layoutScrollStack) > 0 && !scrollTop.invalid && scrollTop.axes&ScrollVertical != 0 && scrollTop.vpH > 0
	const maxScrollHugCollect = 64
	for ch := n.firstChild; ch != 0; ch = v.nodes.at(int(ch)).nextSibling {
		cn := v.nodes.at(int(ch))
		if cn.isCollapsed() || v.isEffectiveFloat(ch) || v.isTransparentEmptyScope(ch) {
			continue
		}
		if trackY {
			if fixH, ok := v.fixedBoundaryHeight(ch); ok {
				off := estY > scrollTop.sy+scrollTop.vpH+scrollDeferOverscan || estY+fixH < scrollTop.sy-scrollDeferOverscan
				estY += fixH + gap
				if off {
					continue
				}
			} else {
				trackY = false
			}
		}
		if inScrollCol && !trackY && len(v.preLayoutScratch) >= maxScrollHugCollect {
			break
		}
		v.collectNodeTexts(ch, childAvailW, rtl, 0)
	}
	if len(v.preLayoutScratch) >= 16 {
		v.rt.Text.PreLayoutBatch(v.preLayoutScratch)
	}
	v.preLayoutScratch = v.preLayoutScratch[:0]
}

func (v *View) preLayoutGridItems(items []gridItemState, cols []gridTrackState, colGap float32, rtl bool) {
	if len(items) < uiPreLayoutMinChildren || !v.canPreLayoutText() {
		return
	}
	v.preLayoutScratch = v.preLayoutScratch[:0]
	for i := range items {
		it := items[i]
		var spanW float32
		for c := int(it.col); c < int(it.col+it.colSpan) && c < len(cols); c++ {
			if c > int(it.col) {
				spanW += colGap
			}
			spanW += cols[c].size
		}
		v.collectNodeTexts(it.id, spanW, rtl, 0)
	}
	if len(v.preLayoutScratch) >= 16 {
		v.rt.Text.PreLayoutBatch(v.preLayoutScratch)
	}
	v.preLayoutScratch = v.preLayoutScratch[:0]
}

func (v *View) collectNodeTexts(id NodeID, availW float32, parentRTL bool, depth int) {
	if depth > uiPreLayoutMaxDepth || len(v.preLayoutScratch) >= uiPreLayoutMaxCollect {
		return
	}
	n := v.nodes.at(int(id))
	if n.isCollapsed() || n.dirty&(nodeDirtyBuild|nodeDirtyLayout|nodeDirtySubtreeLayout) == 0 {
		return
	}
	if depth > 0 && n.coldLayout != 0 && v.coldLayouts.at(int(n.coldLayout)).scrollIdx != 0 {
		// Let nested scroll containers collect only their visible viewport slice.
		return
	}
	if depth > 0 && n.kind == nodeCol {
		// Large child columns run their own scroll-aware preLayoutWrapOrColChildren pass.
		subCnt := 0
		for ch := n.firstChild; ch != 0; ch = v.nodes.at(int(ch)).nextSibling {
			cn := v.nodes.at(int(ch))
			if !cn.isCollapsed() && !v.isEffectiveFloat(ch) && !v.isTransparentEmptyScope(ch) {
				subCnt++
				if subCnt >= uiPreLayoutMinChildren {
					return
				}
			}
		}
	}
	rtl := v.resolveRTL(id, parentRTL)
	var insets Edge
	if n.coldLayout != 0 || n.coldPaint != 0 {
		insets = v.nodeContentInsets(id, rtl)
	}
	maxW := float32(math.MaxFloat32)
	var minW float32
	if n.coldLayout != 0 && v.coldLayouts.at(int(n.coldLayout)).extraIdx != 0 {
		limitAvailW := max(availW, 0)
		minW, maxW, _, _, _ = v.sizeLimits(id, limitAvailW, math.MaxFloat32)
	}
	szW := v.effectiveAxis(id, 0)
	if n.kind == nodeText {
		if n.coldText == 0 {
			return
		}
		ct := v.coldTexts.at(int(n.coldText))
		noWrap := v.textStyleEntry(ct).opts.NoWrap
		var w float32
		if !noWrap {
			if availW < 0 && szW.Kind != SizeFixed {
				// Width depends on an unsolved flex/shrink/hug sibling; let real Layout measure once.
				return
			}
			textAvailW := max(availW, 0)
			if szW.Kind == SizeFixed || (szW.Kind == SizePercent && availW >= 0) {
				textAvailW = min(max(resolveAxis(szW, max(availW, 0), false), minW), maxW)
			} else if maxW < textAvailW {
				textAvailW = maxW
			}
			w = max(textAvailW-insets.Left-insets.Right, 0)
		}
		if ct.hasMeas && ct.lastMeasRTL == rtl &&
			(noWrap || ct.lastMeasAvailW == w || (ct.lastMeasAvailW > 0 && ct.lastMeasSingleLine && w >= ct.lastMeasW)) {
			return
		}
		if !ct.dirty && ct.block != nil && ct.block.HasContent() {
			if noWrap || ct.lastMaxW == w {
				return
			}
			if ct.lastMaxW > 0 && ct.block.DocLayout() == nil {
				if l := ct.block.Layout(); l != nil && len(l.Lines) <= 1 && w >= l.Width {
					return
				}
			}
		}
		p := v.textParamsForRTL(ct, w, rtl)
		if p.Text != "" {
			v.preLayoutScratch = append(v.preLayoutScratch, p)
		}
		return
	}

	innerW := float32(-1)
	switch szW.Kind {
	case SizeFixed:
		nodeW := min(max(resolveAxis(szW, 0, false), minW), maxW)
		innerW = max(nodeW-insets.Left-insets.Right, 0)
	case SizePercent:
		if availW >= 0 {
			nodeW := min(max(resolveAxis(szW, availW, false), minW), maxW)
			innerW = max(nodeW-insets.Left-insets.Right, 0)
		}
	default:
		if availW >= 0 {
			innerW = max(min(availW, maxW)-insets.Left-insets.Right, 0)
		}
	}
	if n.kind == nodeRow {
		v.collectRowChildTexts(n, innerW, rtl, depth)
		return
	}
	if n.kind == nodeGrid {
		v.collectGridChildTexts(n, innerW, rtl, depth)
		return
	}
	for ch := n.firstChild; ch != 0; ch = v.nodes.at(int(ch)).nextSibling {
		if v.isEffectiveFloat(ch) || v.isTransparentEmptyScope(ch) {
			continue
		}
		v.collectNodeTexts(ch, innerW, rtl, depth+1)
	}
}

func (v *View) collectRowChildTexts(n *hotNode, innerW float32, rtl bool, depth int) {
	if innerW <= 0 {
		for ch := n.firstChild; ch != 0; ch = v.nodes.at(int(ch)).nextSibling {
			cn := v.nodes.at(int(ch))
			if cn.isCollapsed() || v.isEffectiveFloat(ch) || v.isTransparentEmptyScope(ch) {
				continue
			}
			cw := innerW
			if v.effectiveAxis(ch, 0).Kind == SizeHug {
				cw = 0
			}
			v.collectNodeTexts(ch, cw, rtl, depth+1)
		}
		return
	}
	var fixedW, totalFlex float32
	flowCnt := 0
	hasHug := false
	hasShrink := false
	hasMaxClamp := false
	for ch := n.firstChild; ch != 0; ch = v.nodes.at(int(ch)).nextSibling {
		cn := v.nodes.at(int(ch))
		if cn.isCollapsed() || v.isEffectiveFloat(ch) || v.isTransparentEmptyScope(ch) {
			continue
		}
		flowCnt++
		var cMinW float32
		cMaxW := float32(math.MaxFloat32)
		if cn.coldLayout != 0 && v.coldLayouts.at(int(cn.coldLayout)).extraIdx != 0 {
			cMinW, cMaxW, _, _, _ = v.sizeLimits(ch, innerW, math.MaxFloat32)
		}
		shrinkW := v.effectiveShrinkWeight(ch, cn, true)
		if shrinkW > 0 {
			hasShrink = true
		}
		cSz := v.effectiveAxis(ch, 0)
		switch cSz.Kind {
		case SizeFill:
			totalFlex += cSz.Val
			fixedW += cMinW
			if cMaxW < float32(math.MaxFloat32)*0.5 {
				hasMaxClamp = true
			}
		case SizeFixed, SizePercent:
			fixedW += min(max(resolveAxis(cSz, innerW, false), cMinW), cMaxW)
		default:
			// Empty leaf nodes contribute 0 intrinsic width; populated Hug/Auto siblings make flex shares uncertain.
			if !(cn.firstChild == 0 && cn.coldLayout == 0 && cn.coldPaint == 0 && cn.layoutFlags == 0 &&
				cn.kind != nodeText && cn.kind != nodeScope) {
				hasHug = true
			}
		}
	}
	var rowGap float32
	if n.coldLayout != 0 {
		rowGap = v.coldLayouts.at(int(n.coldLayout)).gap[0]
	}
	totalGaps := float32(0)
	if flowCnt > 1 && rowGap > 0 {
		totalGaps = rowGap * float32(flowCnt-1)
	}
	remW := innerW - fixedW - totalGaps
	for ch := n.firstChild; ch != 0; ch = v.nodes.at(int(ch)).nextSibling {
		cn := v.nodes.at(int(ch))
		if cn.isCollapsed() || v.isEffectiveFloat(ch) || v.isTransparentEmptyScope(ch) {
			continue
		}
		var cMinW float32
		cMaxW := float32(math.MaxFloat32)
		if cn.coldLayout != 0 && v.coldLayouts.at(int(cn.coldLayout)).extraIdx != 0 {
			cMinW, cMaxW, _, _, _ = v.sizeLimits(ch, innerW, math.MaxFloat32)
		}
		cSz := v.effectiveAxis(ch, 0)
		var cw float32
		switch cSz.Kind {
		case SizeFill:
			if !hasHug && !hasMaxClamp && totalFlex > 0 && remW > 1e-4 {
				cw = min(max(cMinW+remW*(cSz.Val/totalFlex), cMinW), cMaxW)
			} else if !hasHug && remW >= 0 && remW <= 1e-4 && !hasShrink {
				cw = cMinW
			} else {
				cw = -1
			}
		case SizeFixed, SizePercent:
			fixed := min(max(resolveAxis(cSz, innerW, false), cMinW), cMaxW)
			if hasShrink && remW < -1e-4 {
				cw = -1
			} else {
				cw = fixed
			}
		case SizeHug:
			cw = 0
		default:
			cw = innerW
			if hasHug || (hasShrink && remW < -1e-4) {
				cw = -1
			}
		}
		v.collectNodeTexts(ch, cw, rtl, depth+1)
	}
}

func (v *View) collectGridChildTexts(n *hotNode, innerW float32, rtl bool, depth int) {
	var widths [16]float32
	ncols := 0
	if innerW > 0 && n.coldLayout != 0 {
		if gIdx := v.coldLayouts.at(int(n.coldLayout)).gridIdx; gIdx != 0 {
			cg := &v.coldGrids[gIdx]
			colTracks := v.gridTemplates(cg, false)
			if len(colTracks) > 0 && len(colTracks) <= len(widths) && cg.flow == GridFlowRow {
				var fixedSum, totalFr float32
				allPredictable := true
				for i := range colTracks {
					t := colTracks[i]
					switch t.Kind {
					case TrackKindFixed:
						w := max(t.Min, 0)
						widths[i] = w
						fixedSum += w
					case TrackKindFr:
						totalFr += max(t.Min, 0)
					default:
						allPredictable = false
					}
				}
				if allPredictable {
					ncols = len(colTracks)
					colGap := v.coldLayouts.at(int(n.coldLayout)).gap[0]
					totalGaps := float32(0)
					if ncols > 1 && colGap > 0 {
						totalGaps = colGap * float32(ncols-1)
					}
					rem := max(innerW-fixedSum-totalGaps, 0)
					for i := range colTracks {
						if colTracks[i].Kind == TrackKindFr {
							if totalFr > 0 {
								widths[i] = rem * (max(colTracks[i].Min, 0) / totalFr)
							} else {
								widths[i] = 0
							}
						}
					}
				}
			}
		}
	}
	col := 0
	uncertain := ncols == 0
	for ch := n.firstChild; ch != 0; ch = v.nodes.at(int(ch)).nextSibling {
		cn := v.nodes.at(int(ch))
		if cn.isCollapsed() || v.isEffectiveFloat(ch) || v.isTransparentEmptyScope(ch) {
			continue
		}
		cw := float32(-1)
		if !uncertain {
			if cn.coldLayout != 0 && v.coldLayouts.at(int(cn.coldLayout)).extraIdx != 0 {
				ex := v.coldLayoutExtras.at(int(v.coldLayouts.at(int(cn.coldLayout)).extraIdx))
				if ex.gridColStart > 0 || ex.gridRowStart > 0 || ex.gridColSpan > 1 || ex.gridRowSpan > 1 {
					uncertain = true
				}
			}
			if !uncertain {
				cw = widths[col]
				col++
				if col == ncols {
					col = 0
				}
			}
		}
		v.collectNodeTexts(ch, cw, rtl, depth+1)
	}
}
