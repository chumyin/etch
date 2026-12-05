package ui

import (
	"math"
	"slices"
)

const (
	uiPreLayoutMinChildren = 12
	uiPreLayoutMaxDepth    = 12
	uiPreLayoutMaxCollect  = 256
)

func (v *View) canPreLayoutText() bool {
	return v != nil && v.rt != nil && v.rt.Text != nil && v.rt.Text.ConcurrentShaping()
}

func (v *View) preLayoutWrapOrColChildren(parent NodeID, childAvailW float32, rtl bool) {
	if !v.canPreLayoutText() {
		return
	}
	n := &v.nodes[parent]
	hasScroll := n.coldLayout != 0 && v.coldLayouts[n.coldLayout].scrollIdx != 0
	isRoot := parent == v.rootNode
	count := 0
	for ch := n.firstChild; ch != 0; ch = v.nodes[ch].nextSibling {
		cn := &v.nodes[ch]
		if !cn.isCollapsed() && !cn.isFloat() {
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
				gap = v.coldLayouts[n.coldLayout].gap[1]
				estY = scrollTop.relY + v.coldLayouts[n.coldLayout].pad.Top
			} else {
				estY = scrollTop.relY
			}
		}
	}
	for ch := n.firstChild; ch != 0; ch = v.nodes[ch].nextSibling {
		cn := &v.nodes[ch]
		if cn.isCollapsed() || cn.isFloat() {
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
	n := &v.nodes[id]
	if n.isCollapsed() || n.dirty&(nodeDirtyBuild|nodeDirtyLayout|nodeDirtySubtreeLayout) == 0 {
		return
	}
	if depth > 0 && n.coldLayout != 0 && v.coldLayouts[n.coldLayout].scrollIdx != 0 {
		// Let nested scroll containers collect only their visible viewport slice.
		return
	}
	if depth > 0 && n.kind == nodeCol {
		// Large child columns run their own scroll-aware preLayoutWrapOrColChildren pass.
		subCnt := 0
		for ch := n.firstChild; ch != 0; ch = v.nodes[ch].nextSibling {
			cn := &v.nodes[ch]
			if !cn.isCollapsed() && !cn.isFloat() {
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
	if n.coldLayout != 0 && v.coldLayouts[n.coldLayout].extraIdx != 0 {
		minW, maxW, _, _, _ = v.sizeLimits(id, availW, math.MaxFloat32)
	}
	szW := n.sizeAt(0)
	if n.kind == nodeText {
		if n.coldText == 0 {
			return
		}
		ct := &v.coldTexts[n.coldText]
		if ct.src != nil && ct.src.Source != nil {
			return
		}
		noWrap := v.textStyleEntry(ct).opts.NoWrap
		var w float32
		if !noWrap {
			textAvailW := max(availW, 0)
			if szW.Kind == SizeFixed || szW.Kind == SizePercent {
				textAvailW = min(max(resolveAxis(szW, availW, false), minW), maxW)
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

	innerW := max(min(availW, maxW)-insets.Left-insets.Right, 0)
	if szW.Kind == SizeFixed || szW.Kind == SizePercent {
		nodeW := min(max(resolveAxis(szW, availW, false), minW), maxW)
		innerW = max(nodeW-insets.Left-insets.Right, 0)
	}
	for ch := n.firstChild; ch != 0; ch = v.nodes[ch].nextSibling {
		cn := &v.nodes[ch]
		if cn.isFloat() {
			continue
		}
		cw := innerW
		if n.kind == nodeRow && cn.sizeAt(0).Kind == SizeHug {
			cw = 0
		}
		v.collectNodeTexts(ch, cw, rtl, depth+1)
	}
}
