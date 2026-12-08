package ui

import (
	"fmt"
	"math"
)

func (v *View) layoutNode(id NodeID, x, y, availW, availH float32, forceW, forceH bool) {
	v.layoutNodeAt(id, x, y, availW, availH, forceW, forceH, true, v.parentRTL(id))
}

func (v *View) resolveRTL(id NodeID, parentRTL bool) bool {
	switch v.nodes.at(int(id)).dir() {
	case DirLTR:
		return false
	case DirRTL:
		return true
	default:
		return parentRTL
	}
}

func (v *View) parentRTL(id NodeID) bool {
	p := v.nodes.at(int(id)).parent
	if p != 0 && int(p) < v.nodes.len() {
		return v.effectiveDir(p) == DirRTL
	}
	return v.surf != nil && v.surf.Env().RightToLeft
}

func borderInwardFactor(pos BorderPosition) float32 {
	switch pos {
	case BorderCenter:
		return 0.5
	case BorderOutside:
		return 0
	default:
		return 1
	}
}

func (v *View) nodeContentInsets(id NodeID, rtl bool) Edge {
	n := v.nodes.at(int(id))
	var e Edge
	if n.coldLayout != 0 {
		cl := v.coldLayouts.at(int(n.coldLayout))
		e = cl.pad
		if cl.extraIdx != 0 && v.coldLayoutExtras.at(int(cl.extraIdx)).flags&extraFlagLogicalPad != 0 && rtl {
			e.Left, e.Right = e.Right, e.Left
		}
	}
	if n.coldPaint != 0 {
		cp := v.coldPaints.at(int(n.coldPaint))
		if cp.borderIdx != 0 {
			b := &v.coldBorders.at(int(cp.borderIdx)).border
			if inFactor := borderInwardFactor(b.Position); inFactor > 0 {
				if b.Sides != [4]float32{} {
					e.Top += max(b.Sides[0], 0) * inFactor
					e.Right += max(b.Sides[1], 0) * inFactor
					e.Bottom += max(b.Sides[2], 0) * inFactor
					e.Left += max(b.Sides[3], 0) * inFactor
				} else if b.Width > 0 {
					w := b.Width * inFactor
					e.Top += w
					e.Right += w
					e.Bottom += w
					e.Left += w
				}
			}
		}
	}
	return e
}

func (v *View) sizeLimits(id NodeID, availW, availH float32) (minW, maxW, minH, maxH, aspect float32) {
	maxW = math.MaxFloat32
	maxH = math.MaxFloat32
	n := v.nodes.at(int(id))
	if n.coldLayout == 0 {
		return 0, maxW, 0, maxH, 0
	}
	exIdx := v.coldLayouts.at(int(n.coldLayout)).extraIdx
	if exIdx == 0 {
		return 0, maxW, 0, maxH, 0
	}
	ex := v.coldLayoutExtras.at(int(exIdx))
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
	if v.dev != nil {
		badMinMax := (ex.maxW.Kind != SizeAuto && maxW < minW) || (ex.maxH.Kind != SizeAuto && maxH < minH)
		badFloat := math.IsNaN(float64(minW)) || math.IsNaN(float64(maxW)) || math.IsNaN(float64(minH)) || math.IsNaN(float64(maxH)) ||
			math.IsInf(float64(minW), 0) || math.IsInf(float64(minH), 0)
		if badMinMax || badFloat {
			v.emitDevWarning("constraint_conflict", "warning",
				fmt.Sprintf("lim=%d", id),
				fmt.Sprintf("conflicting or non-finite size limits on node #%d (min=%.1fx%.1f max=%.1fx%.1f)", id, minW, minH, maxW, maxH),
				"ensure MinW <= MaxW, MinH <= MaxH, and finite constraint values",
				id, 0, v.nodeCallsite(id))
		}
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

func flipRTLAlign(a Align, flip bool) Align {
	if flip {
		switch a {
		case AlignStart:
			return AlignEnd
		case AlignEnd:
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
			lead = s * 0.5
			step = s
		}
	case AlignSpaceEvenly:
		if count > 0 {
			s := extra / float32(count+1)
			lead = s
			step = s
		}
	}
	return lead, step
}

func crossAlignOffset(align Align, childSize, availSize float32) float32 {
	if childSize >= availSize {
		return 0
	}
	switch align {
	case AlignCenter:
		return (availSize - childSize) * 0.5
	case AlignEnd:
		return availSize - childSize
	default:
		return 0
	}
}

func (v *View) layoutNodeAt(id NodeID, x, y, availW, availH float32, forceW, forceH, markPosDirty, parentRTL bool) {
	v.subLayoutNodes++
	n := v.nodes.at(int(id))

	if n.isCollapsed() {
		v.setNodeRectLayout(id, x, y, 0, 0, markPosDirty)
		v.nodes.at(int(id)).dirty &^= nodeDirtyLayout | nodeDirtySubtreeLayout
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
		v.nodes.at(int(id)).dirty &^= nodeDirtyLayout | nodeDirtySubtreeLayout
		return
	}

	rtl := v.resolveRTL(id, parentRTL)
	wasClean := n.dirty&(nodeDirtyBuild|nodeDirtyLayout|nodeDirtySubtreeLayout) == 0

	if n.coldLayout != 0 {
		cl := v.coldLayouts.at(int(n.coldLayout))
		if n.flags&nodeFlagExplicitPos != 0 {
			x, y = cl.posX, cl.posY
		}
		if n.dirty&(nodeDirtyBuild|nodeDirtyLayout|nodeDirtySubtreeLayout) == 0 &&
			cl.memoFlags&memoValid != 0 &&
			cl.memoAvailW == availW && cl.memoAvailH == availH &&
			(cl.memoFlags&memoForceW != 0) == forceW &&
			(cl.memoFlags&memoForceH != 0) == forceH &&
			(cl.memoFlags&memoRTL != 0) == rtl {
			canHit := true
			if cl.layoutState&coldLayoutDeferred != 0 {
				if v.layoutDeferBypass || len(v.layoutScrollStack) == 0 {
					canHit = false
				} else {
					top := v.layoutScrollStack[len(v.layoutScrollStack)-1]
					if top.invalid || !v.isScrollRectOffscreenFrom(top, top.relX+x, top.relY+y, n.rect[2], n.rect[3]) {
						canHit = false
					}
				}
			}
			if canHit {
				v.setNodeRectLayout(id, x, y, n.rect[2], n.rect[3], markPosDirty)
				return
			}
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
	if n.layoutFlags&layoutFlagScroll != 0 && n.coldLayout != 0 && v.coldLayouts.at(int(n.coldLayout)).scrollIdx != 0 {
		scrollAxes = v.coldScrolls[v.coldLayouts.at(int(n.coldLayout)).scrollIdx].axes
	}
	scrollH := scrollAxes&ScrollHorizontal != 0
	scrollV := scrollAxes&ScrollVertical != 0
	const scrollUnbounded = float32(1e6)
	var contentW, contentH float32

	if n.kind == nodeText {
		textAvailW := max(availW, 0)
		if wFixed {
			textAvailW = w
		} else if maxW < textAvailW {
			textAvailW = maxW
		}
		innerTW := max(textAvailW-insets.Left-insets.Right, 0)
		wFixedOnly := wFixed && hFixed && (n.parent == 0 || v.nodes.at(int(n.parent)).crossAlign() != AlignBaseline)
		if !wFixedOnly {
			mw, mh, tBase := v.measureTextNodeBase(id, innerTW, rtl)
			if !wFixed {
				w = mw + insets.Left + insets.Right
			}
			if !hFixed {
				h = mh + insets.Top + insets.Bottom
			}
			w, h = clampConstraintSize(w, h, minW, maxW, minH, maxH, aspect, wFixed, hFixed)
			baseline = insets.Top + tBase
		} else {
			w, h = clampConstraintSize(w, h, minW, maxW, minH, maxH, aspect, wFixed, hFixed)
			innerTW = max(w-insets.Left-insets.Right, 0)
			if n.coldText != 0 {
				v.coldTexts.at(int(n.coldText)).lastMaxW = innerTW
			}
		}
		contentW, contentH = w, h
		v.setNodeRectLayout(id, x, y, w, h, markPosDirty)
	} else {
		if !v.layoutDeferBypass && len(v.layoutScrollStack) > 0 &&
			wFixed && hFixed && scrollAxes == 0 && n.firstChild != 0 &&
			!v.nodeNeedsLayer(id, n) && !v.isPortalNode(id) && n.layoutFlags&(layoutFlagOnLayout|layoutFlagCustom) == 0 &&
			(n.coldLayout == 0 || v.coldLayouts.at(int(n.coldLayout)).layoutState&coldLayoutMaterialized == 0) {
			top := v.layoutScrollStack[len(v.layoutScrollStack)-1]
			if !top.invalid && !v.subtreeHasDeferBlocker(id) &&
				v.isScrollRectOffscreenFrom(top, top.relX+x, top.relY+y, w, h) {
				v.setNodeRectLayout(id, x, y, w, h, markPosDirty)
				n = v.nodes.at(int(id))
				n.dirty &^= nodeDirtyLayout | nodeDirtySubtreeLayout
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
				cl.memoAvailW = availW
				cl.memoAvailH = availH
				cl.memoFlags = mf
				cl.baseline = 0
				cl.layoutState = (cl.layoutState &^ coldLayoutMaterialized) | coldLayoutDeferred
				if cl.measIdx != 0 {
					v.storeMeasureCacheSlot(cl, availW, availH, n.rect[2], n.rect[3], 0, mf)
				} else {
					cl.cacheGen = v.layoutGen
				}
				return
			}
		}

		pushedScroll := false
		if scrollAxes != 0 && n.coldLayout != 0 && v.coldLayouts.at(int(n.coldLayout)).scrollIdx != 0 {
			sx, sy := v.nodeScrollOffset(id)
			vpW, vpH := w, h
			if !wFixed && scrollH {
				vpW = 0
			}
			if !hFixed && scrollV {
				vpH = 0
			}
			v.layoutScrollStack = append(v.layoutScrollStack, layoutScrollCtx{
				scrollNode: id,
				axes:       scrollAxes,
				sx:         sx,
				sy:         sy,
				vpW:        vpW,
				vpH:        vpH,
			})
			pushedScroll = true
		} else if len(v.layoutScrollStack) > 0 && n.firstChild != 0 {
			top := v.layoutScrollStack[len(v.layoutScrollStack)-1]
			if !top.invalid {
				if v.isPortalNode(id) || v.nodeInvalidatesScrollWindow(n) {
					top.invalid = true
				} else {
					top.relX += x
					top.relY += y
				}
			}
			v.layoutScrollStack = append(v.layoutScrollStack, top)
			pushedScroll = true
		}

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

		switch n.kind {
		case nodeRow, nodeCol:
			horizontal := n.kind == nodeRow
			var usedMain, maxCross, childBase float32
			usedMain, maxCross, childBase, hasFloat = v.layoutLinear(id, horizontal, rtl, insets, childInnerW, childInnerH, hugW || scrollH, hugH || scrollV)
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
			v.updateNodeFlowIndex(id, horizontal, rtl, hasFloat)

		case nodeWrap:
			var usedW, usedH, childBase float32
			usedW, usedH, childBase, hasFloat = v.layoutWrap(id, rtl, insets, childInnerW, childInnerH, hugW || scrollH, hugH || scrollV)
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
			var usedW, usedH, childBase float32
			usedW, usedH, childBase, hasFloat = v.layoutGrid(id, rtl, insets, childInnerW, childInnerH, hugW || scrollH, hugH || scrollV)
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
			if n.layoutFlags&layoutFlagCustom != 0 && n.coldLayout != 0 && v.coldLayouts.at(int(n.coldLayout)).hookIdx != 0 {
				if custom := v.nodeHooks.at(int(v.coldLayouts.at(int(n.coldLayout)).hookIdx)).custom; custom != nil {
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
			for ch := n.firstChild; ch != 0; ch = v.nodes.at(int(ch)).nextSibling {
				cn := v.nodes.at(int(ch))
				if cn.isCollapsed() || v.isTransparentEmptyScope(ch) {
					v.layoutNodeAt(ch, insets.Left, insets.Top, 0, 0, true, true, true, rtl)
					continue
				}
				if v.isEffectiveFloat(ch) {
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
				cr := v.nodes.at(int(ch)).rect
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
					cn := v.nodes.at(int(ch))
					axH := mainAl
					axV := crossAl
					if sa, ok := cn.alignSelf(); ok {
						axH = sa
						axV = sa
					}
					axH = flipRTLAlign(axH, rtl)
					nx := insets.Left + crossAlignOffset(axH, cn.rect[2], finInnerW)
					ny := insets.Top + crossAlignOffset(axV, cn.rect[3], finInnerH)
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
		if pushedScroll {
			v.layoutScrollStack = v.layoutScrollStack[:len(v.layoutScrollStack)-1]
		}
	}

	if hasFloat {
		v.layoutFloats(id, n.rect[2], n.rect[3], rtl)
	}
	if scrollAxes != 0 {
		v.syncScrollLayoutState(id, max(contentW, n.rect[2]), max(contentH, n.rect[3]), n.rect[2], n.rect[3])
	}

	n = v.nodes.at(int(id))
	n.dirty &^= nodeDirtyLayout | nodeDirtySubtreeLayout
	needMemo := n.coldLayout != 0 || n.kind == nodeScope ||
		n.flags&nodeFlagRelayoutBound != 0 || (n.kind != nodeText && baseline > 0) ||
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
		cl.memoAvailW = availW
		cl.memoAvailH = availH
		cl.memoFlags = mf
		cl.baseline = baseline
		if wFixed && hFixed && scrollAxes == 0 && n.kind != nodeText && n.firstChild != 0 {
			cl.layoutState = (cl.layoutState &^ coldLayoutDeferred) | coldLayoutMaterialized
		}
		if cl.measIdx != 0 {
			v.storeMeasureCacheSlot(cl, availW, availH, n.rect[2], n.rect[3], baseline, mf)
		} else {
			cl.cacheGen = v.layoutGen
		}
	}
}

func (v *View) nodeBaseline(id NodeID) float32 {
	n := v.nodes.at(int(id))
	if n.kind == nodeText && n.coldText != 0 {
		b := v.coldTexts.at(int(n.coldText)).lastMeasBase
		if b > 0 {
			if n.coldLayout != 0 || n.coldPaint != 0 {
				b += v.nodeContentInsets(id, v.effectiveDir(id) == DirRTL).Top
			}
			return b
		}
		return 0
	}
	if n.coldLayout != 0 {
		if b := v.coldLayouts.at(int(n.coldLayout)).baseline; b > 0 {
			return b
		}
	}
	return 0
}

func (v *View) isEffectiveFloat(id NodeID) bool {
	if id == 0 || int(id) >= v.nodes.len() {
		return false
	}
	n := v.nodes.at(int(id))
	if n.isFloat() {
		return true
	}
	if n.kind != nodeScope || n.firstChild == 0 {
		return false
	}
	return v.isScopeAllFloat(id)
}

func (v *View) isScopeAllFloat(id NodeID) bool {
	hasFloatChild := false
	for ch := v.nodes.at(int(id)).firstChild; ch != 0; ch = v.nodes.at(int(ch)).nextSibling {
		if v.nodes.at(int(ch)).isCollapsed() {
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
	if id == 0 || int(id) >= v.nodes.len() {
		return false
	}
	n := v.nodes.at(int(id))
	if n.kind != nodeScope || n.isCollapsed() {
		return false
	}
	if n.sizeAt(0).Kind != SizeAuto || n.sizeAt(1).Kind != SizeAuto {
		return false
	}
	if n.coldPaint != 0 || n.layoutFlags != 0 {
		return false
	}
	if n.coldLayout != 0 {
		cl := v.coldLayouts.at(int(n.coldLayout))
		if cl.pad != (Edge{}) || cl.extraIdx != 0 || cl.scrollIdx != 0 || cl.gridIdx != 0 || cl.anchorIdx != 0 || cl.hookIdx != 0 {
			return false
		}
	}
	for ch := n.firstChild; ch != 0; ch = v.nodes.at(int(ch)).nextSibling {
		if !v.nodes.at(int(ch)).isCollapsed() && !v.isTransparentEmptyScope(ch) {
			return false
		}
	}
	return true
}

func (v *View) effectiveAxis(id NodeID, axis int) Size {
	n := v.nodes.at(int(id))
	sz := n.sizeAt(axis)
	if sz.Kind != SizeAuto || n.kind != nodeScope {
		return sz
	}
	return v.effectiveAxisSlow(id, axis)
}

func (v *View) effectiveAxisSlow(cur NodeID, axis int) Size {
	for cur != 0 {
		n := v.nodes.at(int(cur))
		sz := n.sizeAt(axis)
		if sz.Kind != SizeAuto || n.kind != nodeScope || n.firstChild == 0 || v.nodes.at(int(n.firstChild)).nextSibling != 0 {
			return sz
		}
		cur = n.firstChild
	}
	return Size{}
}

func (v *View) nodeShrinkWeight(id NodeID) float32 {
	n := v.nodes.at(int(id))
	if s, ok := n.shrinkInline(); ok {
		return s
	}
	if n.coldLayout != 0 {
		if exIdx := v.coldLayouts.at(int(n.coldLayout)).extraIdx; exIdx != 0 {
			ex := v.coldLayoutExtras.at(int(exIdx))
			if ex.flags&extraFlagShrink != 0 {
				return ex.shrink
			}
		}
	}
	return 0
}

// effectiveShrinkWeight returns the flex shrink weight of ch along the parent's main axis.
// Truncating text nodes default to shrink weight 1 in horizontal rows unless the caller
// explicitly set Shrink(0) (sizeFlagShrinkExplicit0) or another shrink weight.
func (v *View) effectiveShrinkWeight(id NodeID, cn *hotNode, horizontal bool) float32 {
	bits := cn.sizeKinds & sizeFlagShrinkExplicit0
	switch bits {
	case sizeFlagShrink1:
		return 1
	case sizeFlagShrinkExplicit0:
		return 0
	case sizeFlagHasExtraShrink:
		return v.nodeShrinkWeight(id)
	}
	if horizontal && cn.textTruncates() {
		return 1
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
		return 0
	default:
		return 0
	}
}
