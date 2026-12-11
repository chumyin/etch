package ui

import (
	"fmt"
	"math"

	"github.com/ekesti/etch/gfx/text"
)

type layoutChildItem struct {
	id       NodeID
	mainSize float32
	crossSz  float32
	mainMin  float32
	mainMax  float32
	crossMin float32
	crossMax float32
	flexW    float32
	shrinkW  float32
	baseline float32
	x, y     float32
	frozen   bool
}

const (
	// nodeDirtyCacheCleared marks dirty nodes whose stale measureCacheSlot was
	// cleared in the current layoutAll pass so repeated measures stay O(N).
	nodeDirtyCacheCleared uint8 = 1 << 7
	nodeDirtyAnyLayout    uint8 = nodeDirtyBuild | nodeDirtyLayout | nodeDirtySubtreeLayout
)

func (v *View) layoutNode(id NodeID, x, y, availW, availH float32, forceW, forceH bool) {
	v.layoutNodeAt(id, x, y, availW, availH, forceW, forceH, true, v.parentRTL(id))
}

func (v *View) resolveRTL(id NodeID, parentRTL bool) bool {
	if d := v.hdr(id).Dir; d == DirLTR {
		return false
	} else if d == DirRTL {
		return true
	}
	return parentRTL
}

func (v *View) parentRTL(id NodeID) bool {
	if p := v.hdr(id).Parent; p != 0 && int(p) < v.nodeLen() {
		return v.effectiveDir(p) == DirRTL
	}
	return v.surf != nil && v.surf.Env().RightToLeft
}

func (v *View) effectiveDir(id NodeID) Dir {
	for cur := id; cur != 0 && int(cur) < v.nodeLen(); cur = v.hdr(cur).Parent {
		if d := v.hdr(cur).Dir; d != DirAuto {
			return d
		}
	}
	if v.surf != nil && v.surf.Env().RightToLeft {
		return DirRTL
	}
	return DirLTR
}

func borderInwardFactor(pos BorderPosition) float32 {
	if pos == BorderCenter {
		return 0.5
	}
	if pos == BorderOutside {
		return 0
	}
	return 1
}

func (v *View) nodeContentInsets(id NodeID, _ bool) Edge {
	e := v.sty(id).Pad
	if v.vis(id).HasBorder {
		if b, ok := v.borders[id]; ok && b.active() {
			if f := borderInwardFactor(b.Position); f > 0 {
				if b.Sides != [4]float32{} {
					e.Top, e.Right, e.Bottom, e.Left = e.Top+max(b.Sides[0], 0)*f, e.Right+max(b.Sides[1], 0)*f, e.Bottom+max(b.Sides[2], 0)*f, e.Left+max(b.Sides[3], 0)*f
				} else if b.Width > 0 {
					w := b.Width * f
					e.Top, e.Right, e.Bottom, e.Left = e.Top+w, e.Right+w, e.Bottom+w, e.Left+w
				}
			}
		}
	}
	return e
}

func hasSizeLimits(st *LayoutStyle) bool {
	return st.MinW.Kind != SizeAuto || st.MaxW.Kind != SizeAuto ||
		st.MinH.Kind != SizeAuto || st.MaxH.Kind != SizeAuto || st.Aspect > 0
}

func resolveLimitBound(sz Size, avail, defVal float32) float32 {
	if sz.Kind == SizeFixed {
		return max(sz.Val, 0)
	}
	if sz.Kind == SizePercent {
		return max(avail*sz.Val, 0)
	}
	return defVal
}

func (v *View) sizeLimits(id NodeID, availW, availH float32) (minW, maxW, minH, maxH, aspect float32) {
	st := v.sty(id)
	minW = resolveLimitBound(st.MinW, availW, 0)
	minH = resolveLimitBound(st.MinH, availH, 0)
	maxW = resolveLimitBound(st.MaxW, availW, math.MaxFloat32)
	maxH = resolveLimitBound(st.MaxH, availH, math.MaxFloat32)
	if v.dev != nil {
		badMinMax := (st.MaxW.Kind != SizeAuto && maxW < minW) || (st.MaxH.Kind != SizeAuto && maxH < minH)
		badFloat := math.IsNaN(float64(minW)) || math.IsNaN(float64(maxW)) ||
			math.IsNaN(float64(minH)) || math.IsNaN(float64(maxH)) ||
			math.IsInf(float64(minW), 0) || math.IsInf(float64(minH), 0)
		if badMinMax || badFloat {
			v.emitDevWarning("constraint_conflict", "warning",
				fmt.Sprintf("lim=%d", id),
				fmt.Sprintf("conflicting or non-finite size limits on node #%d (min=%.1fx%.1f max=%.1fx%.1f)", id, minW, minH, maxW, maxH),
				"ensure MinW <= MaxW, MinH <= MaxH, and finite constraint values",
				id, 0, "")
		}
	}
	return minW, max(maxW, minW), minH, max(maxH, minH), st.Aspect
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
	return min(max(w, minW), maxW), min(max(h, minH), maxH)
}

func flipRTLAlign(a Align, flip bool) Align {
	if flip {
		if a == AlignStart {
			return AlignEnd
		}
		if a == AlignEnd {
			return AlignStart
		}
	}
	return a
}

func justifyDistribution(align Align, extra float32, count int) (lead, step float32) {
	switch align {
	case AlignCenter:
		lead = extra * 0.5
	case AlignEnd:
		lead = extra
	case AlignSpaceBetween:
		if count > 1 {
			step = extra / float32(count-1)
		}
	case AlignSpaceAround:
		if count > 0 {
			s := extra / float32(count)
			lead, step = s*0.5, s
		}
	case AlignSpaceEvenly:
		if count > 0 {
			s := extra / float32(count+1)
			lead, step = s, s
		}
	}
	return lead, step
}

func crossAlignOffset(align Align, childSize, availSize float32) float32 {
	if childSize >= availSize {
		return 0
	}
	if align == AlignCenter {
		return (availSize - childSize) * 0.5
	}
	if align == AlignEnd {
		return availSize - childSize
	}
	return 0
}

func resolveFixedSize(sz Size, avail float32, force bool) float32 {
	if force {
		return max(avail, 0)
	}
	return resolveAxis(sz, avail, false)
}

func (v *View) layoutNodeAt(id NodeID, x, y, availW, availH float32, forceW, forceH, markPosDirty, parentRTL bool) {
	hdr := v.hdr(id)
	st := v.sty(id)

	if hdr.Flags&nodeFlagCollapsed != 0 {
		hdr.Flags &^= nodeFlagDeferredLayout
		v.setNodeRectLayout(id, x, y, 0, 0)
		v.box(id).ContentW, v.box(id).ContentH, v.box(id).Baseline = 0, 0, 0
		hdr.Dirty &^= nodeDirtyLayout | nodeDirtySubtreeLayout | nodeDirtyCacheCleared
		return
	}
	if hdr.Kind == nodeScope && hdr.OwnedScope != 0 && int(hdr.OwnedScope) < len(v.scopes) && v.scopes[hdr.OwnedScope].forDeferred {
		v.realizeDeferredForScope(hdr.OwnedScope)
		hdr, st = v.hdr(id), v.sty(id)
	}
	hdr.Flags &^= nodeFlagDeferredLayout
	if hdr.Flags&nodeFlagExplicitPos != 0 {
		x, y = st.PosX, st.PosY
	}

	rtl := v.resolveRTL(id, parentRTL)
	hasInsets := st.Pad != (Edge{}) || v.vis(id).HasBorder
	hasLimits := hasSizeLimits(st)

	if hdr.Kind != nodeText && hdr.Kind != nodeScope && hdr.FirstChild == 0 &&
		!hasInsets && !hasLimits && !st.HasScroll && !st.HasCustom {
		w := resolveFixedSize(st.W, availW, forceW)
		h := resolveFixedSize(st.H, availH, forceH)
		v.setNodeRectLayout(id, x, y, w, h)
		v.box(id).ContentW, v.box(id).ContentH, v.box(id).Baseline = w, h, 0
		hdr.Dirty &^= nodeDirtyLayout | nodeDirtySubtreeLayout | nodeDirtyCacheCleared
		return
	}

	if hdr.Dirty&nodeDirtyAnyLayout == 0 && hdr.Flags&nodeFlagSubtreeDeferred == 0 {
		c := v.cache(id)
		if c.arrFlags&memoValid != 0 && c.arrAvailW == availW && c.arrAvailH == availH &&
			(c.arrFlags&memoForceW != 0) == forceW && (c.arrFlags&memoForceH != 0) == forceH &&
			(c.arrFlags&memoRTL != 0) == rtl {
			textSynced := true
			if hdr.Kind == nodeText {
				if tx := v.nodeText(id); tx != nil && tx.layout != nil {
					var ins Edge
					if hasInsets {
						ins = v.nodeContentInsets(id, rtl)
					}
					wantW := max(v.box(id).Rect[2]-ins.Left-ins.Right, 0)
					if tx.opts.NoWrap && tx.opts.Truncate == TruncateNone &&
						((!rtl && tx.opts.Align == text.Start) || tx.opts.Align == text.Left) {
						wantW = 0
					}
					if math.Abs(float64(tx.layout.Params.Width-wantW)) > 1e-3 {
						textSynced = false
					}
				}
			}
			if textSynced {
				v.setNodeRectLayout(id, x, y, v.box(id).Rect[2], v.box(id).Rect[3])
				return
			}
		}
	}
	hdr.Flags &^= nodeFlagSubtreeDeferred

	prevDefAct, prevDefLeft, prevDefTop, prevDefRight, prevDefBot, prevDefSc := v.deferClipActive, v.deferWinLeft, v.deferWinTop, v.deferWinRight, v.deferWinBot, v.deferScrollNode
	if hdr.Flags&(nodeFlagPortal|nodeFlagFloat) != 0 || v.vis(id).HasTransform {
		v.deferClipActive = false
	}
	var insets Edge
	if hasInsets {
		insets = v.nodeContentInsets(id, rtl)
	}
	var minW, minH, aspect float32
	maxW, maxH := float32(math.MaxFloat32), float32(math.MaxFloat32)
	if hasLimits {
		minW, maxW, minH, maxH, aspect = v.sizeLimits(id, availW, availH)
	}

	szW, szH := st.W, st.H
	wFixed := forceW || szW.Kind == SizeFixed || szW.Kind == SizePercent || szW.Kind == SizeFill
	hFixed := forceH || szH.Kind == SizeFixed || szH.Kind == SizePercent || szH.Kind == SizeFill
	w, h := resolveFixedSize(szW, availW, forceW), resolveFixedSize(szH, availH, forceH)
	if wFixed {
		w = min(max(w, minW), maxW)
	}
	if hFixed {
		h = min(max(h, minH), maxH)
	}
	if aspect > 0 {
		if wFixed && !hFixed {
			h, hFixed = min(max(w/aspect, minH), maxH), true
		} else if hFixed && !wFixed {
			w, wFixed = min(max(h*aspect, minW), maxW), true
		}
	}

	var baseline, contentW, contentH float32
	var hasFloat bool
	var scrollAxes ScrollAxes
	if st.HasScroll {
		if sn := v.scrolls[id]; sn != nil {
			scrollAxes = sn.opts.Axes
			if scrollAxes == ScrollNone {
				scrollAxes = ScrollVertical
			}
		}
	}
	scrollH, scrollV := scrollAxes&ScrollHorizontal != 0, scrollAxes&ScrollVertical != 0
	const scrollUnbounded = float32(1e6)

	if hdr.Kind == nodeText {
		textAvailW := max(availW, 0)
		if wFixed {
			textAvailW = w
		} else {
			textAvailW = min(textAvailW, maxW)
		}
		mw, mh, tBase := v.measureTextNodeBase(id, max(textAvailW-insets.Left-insets.Right, 0), rtl)
		if !wFixed {
			w = mw + insets.Left + insets.Right
		}
		if !hFixed {
			h = mh + insets.Top + insets.Bottom
		}
		w, h = clampConstraintSize(w, h, minW, maxW, minH, maxH, aspect, wFixed, hFixed)
		if tBase > 0 {
			baseline = insets.Top + tBase
		}
		contentW, contentH = w, h
		v.setNodeRectLayout(id, x, y, w, h)
	} else {
		hugW, hugH := !wFixed, !hFixed
		innerW, innerH := max(w-insets.Left-insets.Right, 0), max(h-insets.Top-insets.Bottom, 0)
		if hugW {
			innerW = max(min(availW, maxW)-insets.Left-insets.Right, 0)
		}
		if hugH {
			innerH = max(min(availH, maxH)-insets.Top-insets.Bottom, 0)
		}
		childInnerW, childInnerH := innerW, innerH
		if scrollH {
			childInnerW = scrollUnbounded
		}
		if scrollV {
			childInnerH = scrollUnbounded
		}
		if hdr.Flags&nodeFlagViewport == 0 && ((!hugW && scrollH && innerW > 0) || (!hugH && scrollV && innerH > 0)) {
			sx, sy := v.scrollOffsetForLayout(id)
			if !prevDefAct {
				v.deferWinLeft, v.deferWinRight = -1e6, 1e6
				v.deferWinTop, v.deferWinBot = -1e6, 1e6
			}
			sn := v.scrolls[id]
			if sn != nil {
				sn.hasDeferred = false
			}
			if scrollH && !hugW && innerW > 0 {
				ovX := max(innerW*2, 1024)
				v.deferClipActive = true
				v.deferWinLeft = sx - ovX
				v.deferWinRight = sx + innerW + ovX
				v.deferScrollNode = id
				if sn != nil {
					sn.lastLayoutScrollX = sx
					sn.lastOverscanX = ovX
				}
			}
			if scrollV && !hugH && innerH > 0 {
				ovY := max(innerH*2, 1024)
				v.deferClipActive = true
				v.deferWinTop = sy - ovY
				v.deferWinBot = sy + innerH + ovY
				v.deferScrollNode = id
				if sn != nil {
					sn.lastLayoutScrollY = sy
					sn.lastOverscan = ovY
				}
			}
		}

		var usedW, usedH, childBase float32
		solved := true
		switch hdr.Kind {
		case nodeRow, nodeCol:
			horizontal := hdr.Kind == nodeRow
			usedMain, maxCross, cb, hf := v.layoutLinear(id, horizontal, rtl, insets, childInnerW, childInnerH, hugW || scrollH, hugH || scrollV)
			hasFloat, childBase = hf, cb
			if horizontal {
				usedW, usedH = usedMain, maxCross
			} else {
				usedW, usedH = maxCross, usedMain
			}
		case nodeWrap:
			usedW, usedH, childBase, hasFloat = v.layoutWrap(id, rtl, insets, childInnerW, childInnerH, hugW || scrollH, hugH || scrollV)
		case nodeGrid:
			usedW, usedH, childBase, hasFloat = v.layoutGrid(id, rtl, insets, childInnerW, childInnerH, hugW || scrollH, hugH || scrollV)
		default:
			if custom := v.customs[id]; st.HasCustom && custom != nil {
				usedW, usedH, childBase, hasFloat = v.layoutCustom(id, custom, rtl, insets, childInnerW, childInnerH, hugW || scrollH, hugH || scrollV, false)
			} else {
				solved = false
				contentW, contentH, baseline, hasFloat = v.layoutBoxOrStack(id, x, y, &w, &h, minW, maxW, minH, maxH, aspect, wFixed, hFixed, forceW, forceH, scrollH, scrollV, rtl, insets, childInnerW, childInnerH, markPosDirty)
			}
		}
		if solved {
			contentW, contentH = usedW+insets.Left+insets.Right, usedH+insets.Top+insets.Bottom
			if hugW {
				w = contentW
			}
			if hugH {
				h = contentH
			}
			w, h = clampConstraintSize(w, h, minW, maxW, minH, maxH, aspect, wFixed, hFixed)
			baseline = childBase
			v.setNodeRectLayout(id, x, y, w, h)
		}
	}
	v.deferClipActive, v.deferWinLeft, v.deferWinTop, v.deferWinRight, v.deferWinBot, v.deferScrollNode = prevDefAct, prevDefLeft, prevDefTop, prevDefRight, prevDefBot, prevDefSc

	if hasFloat {
		v.layoutFloats(id, v.box(id).Rect[2], v.box(id).Rect[3], rtl)
	}
	box := v.box(id)
	box.ContentW, box.ContentH, box.Baseline = max(contentW, box.Rect[2]), max(contentH, box.Rect[3]), baseline
	if scrollAxes != 0 {
		v.syncScrollLayoutExtents(id, box.ContentW, box.ContentH, box.Rect[2], box.Rect[3])
		if sn := v.scrolls[id]; sn != nil && sn.hasDeferred {
			nsx, nsy := v.scrollOffsetForLayout(id)
			if (sn.lastOverscanX > 0 && math.Abs(float64(nsx-sn.lastLayoutScrollX)) > float64(sn.lastOverscanX*0.25)) ||
				(sn.lastOverscan > 0 && math.Abs(float64(nsy-sn.lastLayoutScrollY)) > float64(sn.lastOverscan*0.25)) {
				v.markNodeDirty(id, nodeDirtyLayout)
				v.markLayoutDirty()
			}
		}
	}

	v.hdr(id).Dirty &^= nodeDirtyLayout | nodeDirtySubtreeLayout | nodeDirtyCacheCleared
	var mf uint8 = memoValid
	if forceW {
		mf |= memoForceW
	}
	if forceH {
		mf |= memoForceH
	}
	if rtl {
		mf |= memoRTL
	}
	c := v.cache(id)
	c.arrAvailW, c.arrAvailH, c.arrFlags = availW, availH, mf
}

func (v *View) layoutBoxOrStack(
	id NodeID, x, y float32, w, h *float32,
	minW, maxW, minH, maxH, aspect float32,
	wFixed, hFixed, forceW, forceH, scrollH, scrollV, rtl bool,
	insets Edge, childInnerW, childInnerH float32, markPosDirty bool,
) (contentW, contentH, baseline float32, hasFloat bool) {
	hdr := v.hdr(id)
	st := v.sty(id)
	maxR, maxB := insets.Left, insets.Top
	isScope := hdr.Kind == nodeScope
	alignBox := hdr.Kind == nodeZStack || hdr.Kind == nodeBox
	crossAl, mainAl := st.CrossAlign, st.MainAlign
	firstBase := float32(-1)
	scratchBase := len(v.layoutChildScratch)

	for ch := hdr.FirstChild; ch != 0; ch = v.hdr(ch).NextSibling {
		chHdr := v.hdr(ch)
		if chHdr.Flags&nodeFlagCollapsed != 0 || v.isTransparentEmptyScope(ch) {
			v.layoutNodeAt(ch, insets.Left, insets.Top, 0, 0, true, true, true, rtl)
			continue
		}
		if v.isEffectiveFloat(ch) {
			hasFloat = true
			continue
		}
		effW, effH := v.effectiveAxis(ch, 0), v.effectiveAxis(ch, 1)
		cfw := (!scrollH && effW.Kind == SizeFill) || (isScope && forceW && (effW.Kind == SizeAuto || effW.Kind == SizeFill))
		cfh := (!scrollV && effH.Kind == SizeFill) || (isScope && forceH && (effH.Kind == SizeAuto || effH.Kind == SizeFill))
		markPos := !alignBox || chHdr.Flags&nodeFlagExplicitPos != 0
		if v.deferClipActive && (insets.Top != 0 || insets.Left != 0) {
			prevL, prevT, prevR, prevB := v.deferWinLeft, v.deferWinTop, v.deferWinRight, v.deferWinBot
			v.deferWinLeft, v.deferWinRight = prevL-insets.Left, prevR-insets.Left
			v.deferWinTop, v.deferWinBot = prevT-insets.Top, prevB-insets.Top
			v.layoutNodeAt(ch, insets.Left, insets.Top, childInnerW, childInnerH, cfw, cfh, markPos, rtl)
			v.deferWinLeft, v.deferWinTop, v.deferWinRight, v.deferWinBot = prevL, prevT, prevR, prevB
		} else {
			v.layoutNodeAt(ch, insets.Left, insets.Top, childInnerW, childInnerH, cfw, cfh, markPos, rtl)
		}
		cr := v.box(ch).Rect
		if alignBox && !markPos {
			v.layoutChildScratch = append(v.layoutChildScratch, layoutChildItem{id: ch, x: cr[0], y: cr[1]})
		}
		maxR, maxB = max(maxR, cr[0]+cr[2]), max(maxB, cr[1]+cr[3])
		if firstBase < 0 {
			if cb := v.nodeBaseline(ch); cb > 0 {
				firstBase = cr[1] + cb
			}
		}
	}

	contentW, contentH = maxR+insets.Right, maxB+insets.Bottom
	if !wFixed {
		*w = contentW
	}
	if !hFixed {
		*h = contentH
	}
	*w, *h = clampConstraintSize(*w, *h, minW, maxW, minH, maxH, aspect, wFixed, hFixed)

	if alignBox {
		finInnerW := max(*w-insets.Left-insets.Right, 0)
		finInnerH := max(*h-insets.Top-insets.Bottom, 0)
		boxItems := v.layoutChildScratch[scratchBase:]
		firstBase = -1
		for i := range boxItems {
			ch := boxItems[i].id
			cst := v.sty(ch)
			axH, axV := mainAl, crossAl
			if cst.HasAlignSelf {
				axH, axV = cst.AlignSelf, cst.AlignSelf
			}
			axH = flipRTLAlign(axH, rtl)
			cr := &v.box(ch).Rect
			cr[0] = insets.Left + crossAlignOffset(axH, cr[2], finInnerW)
			cr[1] = insets.Top + crossAlignOffset(axV, cr[3], finInnerH)
			if firstBase < 0 {
				if cb := v.nodeBaseline(ch); cb > 0 {
					firstBase = cr[1] + cb
				}
			}
		}
		v.layoutChildScratch = v.layoutChildScratch[:scratchBase]
	}
	if firstBase >= 0 {
		baseline = firstBase
	}
	v.setNodeRectLayout(id, x, y, *w, *h)
	return contentW, contentH, baseline, hasFloat
}

func (v *View) nodeBaseline(id NodeID) float32 {
	if id == 0 || int(id) >= v.nodeLen() {
		return 0
	}
	return v.box(id).Baseline
}

func (v *View) isEffectiveFloat(id NodeID) bool {
	if id == 0 || int(id) >= v.nodeLen() {
		return false
	}
	hdr := v.hdr(id)
	if hdr.Flags&nodeFlagFloat != 0 {
		return true
	}
	return hdr.Kind == nodeScope && hdr.FirstChild != 0 && v.isScopeAllFloat(id)
}

func (v *View) isScopeAllFloat(id NodeID) bool {
	hasFloatChild := false
	for ch := v.hdr(id).FirstChild; ch != 0; ch = v.hdr(ch).NextSibling {
		if v.hdr(ch).Flags&nodeFlagCollapsed != 0 || v.isTransparentEmptyScope(ch) {
			continue
		}
		if !v.isEffectiveFloat(ch) {
			return false
		}
		hasFloatChild = true
	}
	return hasFloatChild
}

func (v *View) isTransparentEmptyScope(id NodeID) bool {
	if id == 0 || int(id) >= v.nodeLen() {
		return false
	}
	hdr, st := v.hdr(id), v.sty(id)
	if hdr.Kind != nodeScope || hdr.Flags&nodeFlagCollapsed != 0 ||
		(hdr.OwnedScope != 0 && int(hdr.OwnedScope) < len(v.scopes) && v.scopes[hdr.OwnedScope].forDeferred) ||
		st.W.Kind != SizeAuto || st.H.Kind != SizeAuto ||
		st.Pad != (Edge{}) || v.vis(id).HasBorder || hasSizeLimits(st) ||
		st.HasScroll || st.HasCustom || st.HasOnLayout ||
		hdr.Flags&(nodeFlagPortal|nodeFlagAnchor|nodeFlagFloat) != 0 {
		return false
	}
	for ch := hdr.FirstChild; ch != 0; ch = v.hdr(ch).NextSibling {
		if v.hdr(ch).Flags&nodeFlagCollapsed == 0 && !v.isTransparentEmptyScope(ch) {
			return false
		}
	}
	return true
}

func (v *View) effectiveAxis(id NodeID, axis int) Size {
	st := v.sty(id)
	sz := st.W
	if axis == 1 {
		sz = st.H
	}
	if sz.Kind != SizeAuto || v.hdr(id).Kind != nodeScope {
		return sz
	}
	return v.effectiveAxisSlow(id, axis)
}

func (v *View) effectiveAxisSlow(cur NodeID, axis int) Size {
	for cur != 0 {
		st, hdr := v.sty(cur), v.hdr(cur)
		if hdr.Kind == nodeScope && hdr.OwnedScope != 0 && int(hdr.OwnedScope) < len(v.scopes) {
			if ss := &v.scopes[hdr.OwnedScope]; ss.forDeferred && ss.forList != nil {
				mainAxis := 1
				if ss.forList.horizontal {
					mainAxis = 0
				}
				if axis == mainAxis {
					return Size{Kind: SizeFixed, Val: ss.forList.itemExtent(int(ss.forIdx))}
				}
				return ss.forList.deferCross
			}
		}
		sz := st.W
		if axis == 1 {
			sz = st.H
		}
		if sz.Kind != SizeAuto || hdr.Kind != nodeScope || hdr.FirstChild == 0 {
			return sz
		}
		var sole NodeID
		for ch := hdr.FirstChild; ch != 0; ch = v.hdr(ch).NextSibling {
			if v.hdr(ch).Flags&nodeFlagCollapsed != 0 || v.isTransparentEmptyScope(ch) {
				continue
			}
			if sole != 0 {
				return sz
			}
			sole = ch
		}
		if sole == 0 {
			return sz
		}
		cur = sole
	}
	return Size{}
}

func (v *View) effectiveShrinkWeight(id NodeID, horizontal bool) float32 {
	st := v.sty(id)
	if st.HasShrink {
		return max(st.Shrink, 0)
	}
	if horizontal && v.hdr(id).Kind == nodeText {
		if tx := v.nodeText(id); tx != nil && (tx.opts.Truncate != TruncateNone || (tx.opts.MaxLines > 0 && tx.opts.Ellipsis != "")) {
			return 1
		}
	}
	return 0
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
	}
	return 0
}
