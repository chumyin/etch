package ui

import "math"

type forBoxClearer interface {
	clearItem()
}

type forItemBox[T any] struct {
	item T
}

func (b *forItemBox[T]) clearItem() {
	var zero T
	b.item = zero
}

// ForVirtualizeMode controls when For defers offscreen item realization and layout.
type ForVirtualizeMode uint8

const (
	// ForVirtualizeAuto virtualizes when inside a scrollable main-axis container
	// and estimated content extent exceeds the viewport overscan window.
	ForVirtualizeAuto ForVirtualizeMode = iota
	// ForVirtualizeAlways forces virtualization whenever the container supports main-axis windowing.
	ForVirtualizeAlways
	// ForVirtualizeNever disables virtualization and builds all items eagerly.
	ForVirtualizeNever
)

// ForOpts configures optional extent estimation and virtualization behavior for ForWithOpts.
type ForOpts struct {
	// EstimatedExtent provides an initial main-axis extent estimate (in DIPs) for
	// never-measured items when UniformExtent is not known. Zero probes initial items.
	EstimatedExtent float32
	// UniformExtent, when > 0, specifies that every item has this fixed main-axis extent.
	UniformExtent float32
	// Virtualize overrides the automatic virtualization threshold heuristic.
	Virtualize ForVirtualizeMode
}

type forFenwickNode struct {
	sum    float64
	unmeas int32
}

type forList struct {
	parentNode    NodeID
	scrollNode    NodeID
	horizontal    bool
	active        bool
	inLayout      bool
	estCalibrated bool
	deferCross    Size
	estExtent     float32
	uniformExtent float32
	measuredSum   float64
	measuredCount int32
	lastGap       float32
	baseMain      float32
	startCross    float32
	availCross    float32
	maxCross      float32
	realizedLo    int32
	realizedHi    int32
	extraRealized []int32
	nodes         []NodeID
	extents       []float32
	measured      []bool
	bit           []forFenwickNode
}

func (fl *forList) reset() {
	fl.parentNode = 0
	fl.scrollNode = 0
	fl.active = false
	fl.inLayout = false
	fl.estCalibrated = false
	fl.maxCross = 0
	fl.realizedLo = 0
	fl.realizedHi = -1
	fl.extraRealized = fl.extraRealized[:0]
	fl.nodes = fl.nodes[:0]
	fl.extents = fl.extents[:0]
	fl.measured = fl.measured[:0]
	fl.bit = fl.bit[:0]
	fl.measuredSum = 0
	fl.measuredCount = 0
}

func (fl *forList) ensureLen(n int) {
	if cap(fl.nodes) < n {
		fl.nodes = make([]NodeID, n)
	} else {
		fl.nodes = fl.nodes[:n]
	}
	if cap(fl.extents) < n {
		fl.extents = make([]float32, n)
	} else {
		fl.extents = fl.extents[:n]
	}
	if cap(fl.measured) < n {
		fl.measured = make([]bool, n)
	} else {
		fl.measured = fl.measured[:n]
	}
}

func (fl *forList) rebuildTree() {
	n := len(fl.nodes)
	need := n + 1
	if cap(fl.bit) < need {
		fl.bit = make([]forFenwickNode, need)
	} else {
		fl.bit = fl.bit[:need]
	}
	fl.bit[0] = forFenwickNode{}
	var mSum float64
	var mCnt int32
	for i := range n {
		if fl.measured[i] {
			ext := float64(fl.extents[i])
			fl.bit[i+1] = forFenwickNode{sum: ext, unmeas: 0}
			mSum += ext
			mCnt++
		} else {
			fl.bit[i+1] = forFenwickNode{sum: 0, unmeas: 1}
		}
	}
	for i := 1; i <= n; i++ {
		if j := i + (i & -i); j <= n {
			fl.bit[j].sum += fl.bit[i].sum
			fl.bit[j].unmeas += fl.bit[i].unmeas
		}
	}
	fl.measuredSum = mSum
	fl.measuredCount = mCnt
}

func (fl *forList) setMeasured(idx int, ext float32) bool {
	if idx < 0 || idx >= len(fl.nodes) {
		return false
	}
	if ext < 0 {
		ext = 0
	}
	wasMeas := fl.measured[idx]
	oldExt := fl.extents[idx]
	if wasMeas && oldExt == ext {
		return false
	}
	var dSum float64
	var dUnmeas int32
	if wasMeas {
		dSum = float64(ext) - float64(oldExt)
	} else {
		dSum = float64(ext)
		dUnmeas = -1
		fl.measuredCount++
	}
	fl.measuredSum += dSum
	fl.extents[idx] = ext
	fl.measured[idx] = true
	n := len(fl.nodes)
	for i := idx + 1; i <= n; i += i & -i {
		fl.bit[i].sum += dSum
		fl.bit[i].unmeas += dUnmeas
	}
	return true
}

func (fl *forList) prefixRaw(count int) (sum float64, unmeas int32) {
	if count <= 0 {
		return 0, 0
	}
	if count > len(fl.nodes) {
		count = len(fl.nodes)
	}
	for i := count; i > 0; i -= i & -i {
		sum += fl.bit[i].sum
		unmeas += fl.bit[i].unmeas
	}
	return sum, unmeas
}

func (fl *forList) itemExtent(idx int) float32 {
	if idx < 0 || idx >= len(fl.nodes) {
		return 0
	}
	if fl.measured[idx] {
		return fl.extents[idx]
	}
	return fl.estExtent
}

func (fl *forList) prefixOffset(idx int, gap float32) float32 {
	if idx <= 0 {
		return 0
	}
	sum, unmeas := fl.prefixRaw(idx)
	off := sum + float64(unmeas)*float64(fl.estExtent)
	if gap > 0 {
		off += float64(idx) * float64(gap)
	}
	return float32(off)
}

func (fl *forList) totalExtent(gap float32) float32 {
	n := len(fl.nodes)
	if n == 0 {
		return 0
	}
	sum, unmeas := fl.prefixRaw(n)
	tot := sum + float64(unmeas)*float64(fl.estExtent)
	if gap > 0 && n > 1 {
		tot += float64(n-1) * float64(gap)
	}
	return float32(tot)
}

// windowRange binary-searches the Fenwick prefix tree in O(log N) for the inclusive
// range [first, last] of items intersecting [winStart, winEnd] in list-local coordinates.
func (fl *forList) windowRange(winStart, winEnd, gap float32) (first, last int) {
	n := len(fl.nodes)
	if n == 0 || winEnd < 0 {
		return 0, -1
	}
	est := float64(fl.estExtent)
	g := float64(max(gap, 0))
	maxPow := 1
	for (maxPow << 1) <= n {
		maxPow <<= 1
	}

	first = 0
	if winStart > 0 {
		pos := 0
		var accSum float64
		var accUnmeas int32
		target := float64(winStart)
		for bit := maxPow; bit > 0; bit >>= 1 {
			nxt := pos + bit
			if nxt <= n {
				candSum := accSum + fl.bit[nxt].sum
				candUnmeas := accUnmeas + fl.bit[nxt].unmeas
				candOff := candSum + float64(candUnmeas)*est + float64(nxt)*g
				if candOff <= target {
					pos = nxt
					accSum = candSum
					accUnmeas = candUnmeas
				}
			}
		}
		first = pos
		if first >= n {
			return n, n - 1
		}
	}

	pos := 0
	var accSum float64
	var accUnmeas int32
	target := float64(winEnd)
	for bit := maxPow; bit > 0; bit >>= 1 {
		nxt := pos + bit
		if nxt <= n {
			candSum := accSum + fl.bit[nxt].sum
			candUnmeas := accUnmeas + fl.bit[nxt].unmeas
			candOff := candSum + float64(candUnmeas)*est + float64(nxt)*g
			if candOff <= target {
				pos = nxt
				accSum = candSum
				accUnmeas = candUnmeas
			}
		}
	}
	last = min(pos, n-1)
	if last < first {
		return first, first - 1
	}
	return first, last
}

func (v *View) canLazyForParent(parentNode NodeID) (scrollNode NodeID, horizontal bool, ok bool) {
	if v == nil || parentNode == 0 || int(parentNode) >= v.nodeLen() {
		return 0, false, false
	}
	if v.dev != nil && v.dev.enabled.Load() {
		return 0, false, false
	}
	ph, pst := v.hdr(parentNode), v.sty(parentNode)
	if ph.Kind != nodeCol && ph.Kind != nodeRow {
		return 0, false, false
	}
	horizontal = ph.Kind == nodeRow
	if ph.Flags&(nodeFlagPortal|nodeFlagFloat) != 0 || v.vis(parentNode).HasTransform || pst.MainAlign != AlignStart {
		return 0, false, false
	}
	if horizontal && v.effectiveDir(parentNode) == DirRTL {
		return 0, false, false
	}
	crossSz := pst.W
	if horizontal {
		crossSz = pst.H
	}
	hugCross := crossSz.Kind == SizeAuto || crossSz.Kind == SizeHug
	switch pst.CrossAlign {
	case AlignStart:
	case AlignStretch, AlignCenter, AlignEnd:
		if hugCross {
			return 0, false, false
		}
	default:
		return 0, false, false
	}
	for p := parentNode; p != 0 && int(p) < v.nodeLen(); p = v.hdr(p).Parent {
		ah, ast := v.hdr(p), v.sty(p)
		if ah.Flags&(nodeFlagPortal|nodeFlagFloat) != 0 || v.vis(p).HasTransform {
			return 0, false, false
		}
		if ast.HasScroll {
			sn := v.scrolls[p]
			if sn == nil {
				return 0, false, false
			}
			axes := sn.opts.Axes
			if axes == ScrollNone {
				axes = ScrollVertical
			}
			if (horizontal && axes&ScrollHorizontal != 0) || (!horizontal && axes&ScrollVertical != 0) {
				return p, horizontal, true
			}
			return 0, false, false
		}
	}
	return 0, false, false
}

func axisSizeStyle(st *LayoutStyle, horizontal bool) Size {
	if horizontal {
		return st.W
	}
	return st.H
}

func (v *View) forScrollMetrics(parentNode, scrollNode NodeID, horizontal bool) (vpMain, crossAvail, gap float32) {
	if horizontal {
		gap = v.sty(parentNode).GapCol
	} else {
		gap = v.sty(parentNode).GapRow
	}
	mainIdx := 1
	crossIdx := 0
	if horizontal {
		mainIdx, crossIdx = 0, 1
	}
	var mainPad, crossPad float32
	if scrollNode != 0 {
		ins := v.nodeContentInsets(scrollNode, false)
		if horizontal {
			mainPad = ins.Left + ins.Right
			crossPad = ins.Top + ins.Bottom
		} else {
			mainPad = ins.Top + ins.Bottom
			crossPad = ins.Left + ins.Right
		}
		if r := v.box(scrollNode).Rect; r[2+mainIdx] > 0 {
			vpMain = max(r[2+mainIdx]-mainPad, 1)
		} else if stMain := axisSizeStyle(v.sty(scrollNode), horizontal); stMain.Kind == SizeFixed && stMain.Val > 0 {
			vpMain = max(stMain.Val-mainPad, 1)
		}
	}
	if vpMain <= 0 && v.surf != nil {
		vp := v.surf.DIPViewport()
		if horizontal {
			vpMain = max(float32(vp.W)-mainPad, 1)
		} else {
			vpMain = max(float32(vp.H)-mainPad, 1)
		}
	}
	if vpMain <= 0 {
		if horizontal {
			vpMain = 800
		} else {
			vpMain = 600
		}
	}

	if pr := v.box(parentNode).Rect; pr[2+crossIdx] > 0 {
		pins := v.nodeContentInsets(parentNode, false)
		if horizontal {
			crossAvail = max(pr[3]-pins.Top-pins.Bottom, 0)
		} else {
			crossAvail = max(pr[2]-pins.Left-pins.Right, 0)
		}
	} else if stCross := axisSizeStyle(v.sty(parentNode), !horizontal); stCross.Kind == SizeFixed && stCross.Val > 0 {
		crossAvail = stCross.Val
	} else if scrollNode != 0 {
		if sr := v.box(scrollNode).Rect; sr[2+crossIdx] > 0 {
			crossAvail = max(sr[2+crossIdx]-crossPad, 0)
		} else if scCross := axisSizeStyle(v.sty(scrollNode), !horizontal); scCross.Kind == SizeFixed && scCross.Val > 0 {
			crossAvail = max(scCross.Val-crossPad, 0)
		}
	}
	if crossAvail <= 0 && v.surf != nil {
		vp := v.surf.DIPViewport()
		if horizontal {
			crossAvail = max(float32(vp.H)-crossPad, 0)
		} else {
			crossAvail = max(float32(vp.W)-crossPad, 0)
		}
	}
	if crossAvail <= 0 {
		if horizontal {
			crossAvail = 600
		} else {
			crossAvail = 800
		}
	}
	return vpMain, crossAvail, gap
}

func (v *View) probeForItemExtent(scopeNode NodeID, horizontal bool, crossAvail float32, rtl bool) (ext float32, cross Size) {
	mainIdx, crossIdx := 1, 0
	if horizontal {
		mainIdx, crossIdx = 0, 1
	}
	mainAxis := v.effectiveAxis(scopeNode, mainIdx)
	crossAxis := v.effectiveAxis(scopeNode, crossIdx)
	if mainAxis.Kind == SizeFixed && mainAxis.Val > 0 {
		return mainAxis.Val, crossAxis
	}
	if crossAxis.Kind == SizeFixed && crossAxis.Val > 0 {
		crossAvail = crossAxis.Val
	}
	fillCross := crossAxis.Kind == SizeFill
	if horizontal {
		mw, _, _ := v.measureNode(scopeNode, 1e6, crossAvail, false, fillCross, rtl)
		return mw, crossAxis
	}
	_, mh, _ := v.measureNode(scopeNode, crossAvail, 1e6, fillCross, false, rtl)
	return mh, crossAxis
}

func (v *View) activeForListAt(parentNode, ch NodeID) *forList {
	chHdr := v.hdr(ch)
	if chHdr.Kind != nodeScope || chHdr.OwnedScope == 0 || int(chHdr.OwnedScope) >= len(v.scopes) {
		return nil
	}
	ss := &v.scopes[chHdr.OwnedScope]
	if ss.forList == nil || !ss.forList.active || ss.forList.parentNode != parentNode || ss.forIdx != 0 {
		return nil
	}
	return ss.forList
}

func (v *View) realizeDeferredForScope(scID ScopeID) {
	if v == nil || scID == 0 || int(scID) >= len(v.scopes) {
		return
	}
	ss := &v.scopes[scID]
	if !ss.alive || !ss.forDeferred || !ss.hasBuilder() || ss.node == 0 {
		return
	}
	fl := ss.forList
	idx := int(ss.forIdx)
	ss.forDeferred = false
	id := ss.node
	hasCtx := len(ss.inheritedCtx) > 0
	baseDepth := len(v.ctx.ctxStack)
	if hasCtx {
		v.ctx.ctxStack = append(v.ctx.ctxStack, ss.inheritedCtx...)
		v.ctx.syncEnvCache()
	}
	v.runScopeBuild(&v.ctx, scID, false)
	if hasCtx {
		clear(v.ctx.ctxStack[baseDepth:])
		v.ctx.ctxStack = v.ctx.ctxStack[:baseDepth]
		v.ctx.syncEnvCache()
	}
	hdr := v.hdr(id)
	hdr.Flags &^= nodeFlagDeferredLayout
	hdr.Dirty |= nodeDirtyLayout | nodeDirtySubtreeLayout | nodeDirtyEmitSelf | nodeDirtySubtreeEmit
	v.propagateEmitDirtyUp(id)
	v.orderEmitDirty = true

	if fl != nil && fl.active && !fl.inLayout && idx >= 0 && idx < len(fl.nodes) && fl.nodes[idx] == id {
		ext := fl.extents[idx]
		if !fl.measured[idx] {
			rtl := v.parentRTL(id)
			pe, _ := v.probeForItemExtent(id, fl.horizontal, fl.availCross, rtl)
			if pe > 0 {
				ext = pe
				fl.setMeasured(idx, ext)
				ss = &v.scopes[scID]
				ss.forExt = ext
				ss.forMeasured = true
			} else {
				ext = fl.estExtent
			}
		}
		crossSz := fl.availCross
		if crossSz <= 0 && fl.parentNode != 0 && int(fl.parentNode) < v.nodeLen() {
			if fl.horizontal {
				crossSz = v.box(fl.parentNode).Rect[3]
			} else {
				crossSz = v.box(fl.parentNode).Rect[2]
			}
		}
		itemPos := fl.baseMain + fl.prefixOffset(idx, fl.lastGap)
		if fl.horizontal {
			v.setNodeRectLayout(id, itemPos, fl.startCross, ext, crossSz)
		} else {
			v.setNodeRectLayout(id, fl.startCross, itemPos, crossSz, ext)
		}
		fl.extraRealized = append(fl.extraRealized, int32(idx))
	}
}

func (v *View) deferCrossExtent(ch NodeID, availCross float32, hugCross bool, deferCross Size) float32 {
	if !hugCross && availCross > 0 {
		return availCross
	}
	if deferCross.Kind == SizeFixed && deferCross.Val > 0 {
		return deferCross.Val
	}
	if r := v.box(ch).Rect; r[2] > 0 || r[3] > 0 {
		return max(r[2], r[3])
	}
	return availCross
}

func (v *View) layoutForListLinear(
	fl *forList, parent NodeID, horizontal, rtl bool,
	pos, startCross, availMain, availCross float32,
	hugCross bool, gap float32, crossAl Align,
	visCount int, maxCross, outBaseline float32,
) (nextPos, outMaxCross, outBase float32, lastChild NodeID) {
	n := len(fl.nodes)
	fl.inLayout = true
	fl.baseMain = pos
	fl.startCross = startCross
	fl.availCross = availCross
	fl.lastGap = gap

	winStart, winEnd := float32(-1e9), float32(1e9)
	if v.deferClipActive {
		if horizontal {
			winStart, winEnd = v.deferWinLeft, v.deferWinRight
		} else {
			winStart, winEnd = v.deferWinTop, v.deferWinBot
		}
	}
	first, last := fl.windowRange(winStart-pos, winEnd-pos, gap)
	curPos := pos + fl.prefixOffset(first, gap)
	actualLast := first - 1

	for i := first; i < n; i++ {
		if i > last && curPos > winEnd {
			break
		}
		if i > first && curPos > winEnd {
			break
		}
		ch := fl.nodes[i]
		chHdr := v.hdr(ch)
		if chHdr.Flags&nodeFlagCollapsed != 0 || v.isTransparentEmptyScope(ch) {
			v.layoutNodeAt(ch, 0, 0, 0, 0, true, true, true, rtl)
			fl.setMeasured(i, 0)
			if scID := chHdr.OwnedScope; scID != 0 && int(scID) < len(v.scopes) {
				v.scopes[scID].forExt = 0
				v.scopes[scID].forMeasured = true
			}
			actualLast = i
			continue
		}
		if chHdr.Kind == nodeScope && chHdr.OwnedScope != 0 && int(chHdr.OwnedScope) < len(v.scopes) {
			if v.scopes[chHdr.OwnedScope].forDeferred {
				v.realizeDeferredForScope(chHdr.OwnedScope)
				chHdr = v.hdr(ch)
			}
		}
		if chHdr.Flags&nodeFlagDeferredLayout != 0 {
			chHdr.Flags &^= nodeFlagDeferredLayout
			chHdr.Dirty |= nodeDirtyLayout | nodeDirtyEmitSelf
			v.propagateEmitDirtyUp(ch)
			v.orderEmitDirty = true
		}

		chSt := v.sty(ch)
		ca := crossAl
		if chSt.HasAlignSelf {
			ca = chSt.AlignSelf
		}
		mainAxis, crossAxis := v.linearChildAxes(ch, horizontal)

		hasExtra := hasSizeLimits(chSt)
		var cMinW, cMinH, cAspect float32
		cMaxW, cMaxH := float32(math.MaxFloat32), float32(math.MaxFloat32)
		if hasExtra {
			limW, limH := availCross, availMain
			if horizontal {
				limW, limH = availMain, availCross
			}
			cMinW, cMaxW, cMinH, cMaxH, cAspect = v.sizeLimits(ch, limW, limH)
		}
		mMin, mMax, cMin, cMax := cMinH, cMaxH, cMinW, cMaxW
		if horizontal {
			mMin, mMax, cMin, cMax = cMinW, cMaxW, cMinH, cMaxH
		}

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
		wantCrossStretch := crossAxis.Kind == SizeFill || (ca == AlignStretch && crossAxis.Kind == SizeAuto)
		crossFill := !hugCross && wantCrossStretch
		pass1CrossAvail := availCross
		if hugCross && crossAxis.Kind == SizeFill {
			pass1CrossAvail = 0
		}

		v.layoutAxisChild(ch, horizontal, curPos, startCross, mainSz, pass1CrossAvail, fillMain, crossFill, true, rtl)

		cr := v.box(ch).Rect
		cMain, cCross := cr[3], cr[2]
		if horizontal {
			cMain, cCross = cr[2], cr[3]
		}
		if !hugCross && ca != AlignStart && ca != AlignStretch {
			crossOff := crossAlignOffset(ca, cCross, availCross)
			if horizontal {
				v.box(ch).Rect[1] = startCross + crossOff
			} else {
				v.box(ch).Rect[0] = startCross + crossOff
			}
		}
		fl.setMeasured(i, cMain)
		if scID := chHdr.OwnedScope; scID != 0 && int(scID) < len(v.scopes) {
			v.scopes[scID].forExt = cMain
			v.scopes[scID].forMeasured = true
		}
		fl.maxCross = max(fl.maxCross, cCross)
		maxCross = max(maxCross, cCross)
		if i == 0 && visCount == 0 {
			if rawBase := v.nodeBaseline(ch); rawBase > 0 {
				outBaseline = cr[1] + rawBase
			}
		}
		actualLast = i
		curPos += cMain + gap
	}

	if !fl.estCalibrated && fl.uniformExtent <= 0 && first == 0 && fl.measuredCount > 0 {
		if avg := float32(fl.measuredSum / float64(fl.measuredCount)); avg > 0 {
			fl.estExtent = avg
			fl.estCalibrated = true
		}
	}

	deferRange := func(lo, hi int) {
		if lo > hi {
			return
		}
		kPos := pos + fl.prefixOffset(lo, gap)
		for k := lo; k <= hi; k++ {
			kExt := fl.itemExtent(k)
			kCross := v.deferCrossExtent(fl.nodes[k], availCross, hugCross, fl.deferCross)
			v.deferLinearItem(fl.nodes[k], horizontal, kPos, startCross, kExt, kCross)
			kPos += kExt + gap
		}
	}
	if fl.realizedLo <= fl.realizedHi {
		deferRange(int(fl.realizedLo), min(int(fl.realizedHi), first-1))
		deferRange(max(int(fl.realizedLo), actualLast+1), int(fl.realizedHi))
	}
	for _, ek := range fl.extraRealized {
		k := int(ek)
		if k < 0 || k >= n || (k >= first && k <= actualLast) {
			continue
		}
		if fl.realizedLo <= fl.realizedHi && k >= int(fl.realizedLo) && k <= int(fl.realizedHi) {
			continue
		}
		kPos := pos + fl.prefixOffset(k, gap)
		kExt := fl.itemExtent(k)
		kCross := v.deferCrossExtent(fl.nodes[k], availCross, hugCross, fl.deferCross)
		v.deferLinearItem(fl.nodes[k], horizontal, kPos, startCross, kExt, kCross)
	}
	fl.extraRealized = fl.extraRealized[:0]

	if actualLast >= first {
		fl.realizedLo, fl.realizedHi = int32(first), int32(actualLast)
	} else {
		fl.realizedLo, fl.realizedHi = 0, -1
	}

	if first > 0 || actualLast < n-1 {
		v.markSubtreeDeferredUp(fl.nodes[0])
		if v.deferScrollNode != 0 {
			if sn := v.scrolls[v.deferScrollNode]; sn != nil {
				sn.hasDeferred = true
				v.hasDeferredScroll.Store(true)
			}
		}
	}

	fl.inLayout = false
	maxCross = max(maxCross, fl.maxCross)
	return pos + fl.totalExtent(gap), maxCross, outBaseline, fl.nodes[n-1]
}

// For renders each item in items inside its own keyed retained Scope, preserving
// clean item subtrees across reorders, insertions, and filtering without re-executing
// render. Per-item reactive updates should flow through State[T] or Context[T].
func For[T any, K comparable](c *Ctx, items []T, keyFn func(T) K, render func(*Ctx, T)) {
	forImpl(c, items, ForOpts{}, keyFn, render)
}

// ForUniform renders each item with explicit uniform fixed main-axis extent itemHeight,
// allowing offscreen layout deferral without probing item extents heuristically.
func ForUniform[T any, K comparable](c *Ctx, items []T, itemHeight float32, keyFn func(T) K, render func(*Ctx, T)) {
	forImpl(c, items, ForOpts{UniformExtent: itemHeight}, keyFn, render)
}

// ForWithOpts renders each item in items with explicit virtualization and extent-estimation options.
func ForWithOpts[T any, K comparable](c *Ctx, items []T, opts ForOpts, keyFn func(T) K, render func(*Ctx, T)) {
	forImpl(c, items, opts, keyFn, render)
}

func forImpl[T any, K comparable](c *Ctx, items []T, opts ForOpts, keyFn func(T) K, render func(*Ctx, T)) {
	if c == nil || c.v == nil || keyFn == nil || render == nil {
		return
	}
	v := c.v
	parentNode := c.curParent
	parentScope := c.curScope
	ctxStack := c.ctxStack
	force := c.forceRebuild
	var forRun func(*Ctx, any)
	getForRun := func() func(*Ctx, any) {
		if forRun == nil {
			forRun = func(c *Ctx, box any) {
				render(c, box.(*forItemBox[T]).item)
			}
		}
		return forRun
	}
	var boxSlab []forItemBox[T]
	allocBox := func(rem int, item T) *forItemBox[T] {
		if parentScope != 0 && int(parentScope) < len(v.scopes) {
			if pFree := v.scopes[parentScope].forBoxFree; len(pFree) > 0 {
				last := len(pFree) - 1
				raw := pFree[last]
				pFree[last] = nil
				v.scopes[parentScope].forBoxFree = pFree[:last]
				if b, ok := raw.(*forItemBox[T]); ok {
					b.item = item
					return b
				}
			}
		}
		if len(boxSlab) == 0 {
			n := min(rem, 256)
			if n < 1 {
				n = 1
			}
			boxSlab = make([]forItemBox[T], n)
		}
		b := &boxSlab[0]
		boxSlab = boxSlab[1:]
		b.item = item
		return b
	}

	var fl *forList
	if parentScope != 0 && int(parentScope) < len(v.scopes) {
		pSS, nk, u, existing, ok := acquireTypedUseSlot[*forList](c, "For")
		if ok && existing != nil {
			fl = existing
		} else {
			fl = &forList{realizedLo: 0, realizedHi: -1}
			if u != nil {
				u.val, u.dispose = fl, fl.reset
			} else {
				appendUseSlot(pSS, nk, fl, fl.reset)
			}
		}
	} else {
		fl = &forList{realizedLo: 0, realizedHi: -1}
	}

	n := len(items)
	if n == 0 {
		fl.reset()
		return
	}

	scrollNode, horizontal, canVirt := v.canLazyForParent(parentNode)
	if opts.Virtualize == ForVirtualizeNever {
		canVirt = false
	}

	var vpMain, crossAvail, gap, ov, winStart, winEnd float32
	if canVirt {
		vpMain, crossAvail, gap = v.forScrollMetrics(parentNode, scrollNode, horizontal)
		ov = max(vpMain*2, 1024)
		sx, sy := v.scrollOffsetForLayout(scrollNode)
		scrollMain := sy
		if horizontal {
			scrollMain = sx
		}
		winStart = scrollMain - ov
		winEnd = scrollMain + vpMain + ov
	}

	if opts.UniformExtent > 0 {
		fl.uniformExtent = opts.UniformExtent
		fl.estExtent = opts.UniformExtent
		fl.deferCross = Fill
	} else {
		fl.uniformExtent = 0
		if opts.EstimatedExtent > 0 && fl.estExtent <= 0 {
			fl.estExtent = opts.EstimatedExtent
			fl.deferCross = Fill
		}
	}

	shouldVirtKnown := false
	shouldVirt := false
	probeNeed := 0
	if canVirt && n > 1 {
		if fl.estExtent > 0 {
			shouldVirtKnown = true
			estTotal := float32(n)*fl.estExtent + float32(max(n-1, 0))*gap
			shouldVirt = opts.Virtualize == ForVirtualizeAlways || estTotal > (vpMain+ov)*1.5
		} else {
			probeNeed = min(n, 4)
		}
	}

	if shouldVirtKnown {
		estPerItem := 4
		if shouldVirt {
			estPerItem = 1
		}
		if shouldVirt || n >= 32 {
			v.reserveNodesAndScopes(n, estPerItem)
		}
	}

	fl.ensureLen(n)
	fl.maxCross = 0
	fl.extraRealized = fl.extraRealized[:0]
	var probeSum float32
	var probeCount int
	var probeCross Size
	parentRTL := v.parentRTL(parentNode)

	for i := range items {
		item := items[i]
		nk := derivePathComparableKey(fnvOffset64, keyFn(item))
		id, _ := v.reconcileChild(parentNode, nk, nodeScope)
		hdr := v.hdr(id)
		resolvedKey := hdr.Key

		scID := hdr.OwnedScope
		var ss *scopeSlot
		isNew := scID == 0 || int(scID) >= len(v.scopes) || !v.scopes[scID].alive
		if !isNew {
			ss = &v.scopes[scID]
			ss.key = resolvedKey
			box, ok := ss.forBox.(*forItemBox[T])
			if !ok {
				box = allocBox(n-i, item)
				ss.forBox = box
			} else {
				box.item = item
			}
			ss.forRun = getForRun()
			ss.fn = nil
			ss.forList = fl
			ss.forIdx = int32(i)
			fl.nodes[i] = id

			if ss.forDeferred {
				ss.inheritedCtx = append(ss.inheritedCtx[:0], ctxStack...)
				if !shouldVirtKnown && i < probeNeed {
					ss.forDeferred = false
					ss.dirty = true
					hdr.Flags &^= nodeFlagDeferredLayout
					v.runScopeBuild(c, scID, false)
					pe, pc := v.probeForItemExtent(id, horizontal, crossAvail, parentRTL)
					if pe > 0 {
						probeSum += pe
						probeCount++
						probeCross = pc
					}
					fl.extents[i] = pe
					fl.measured[i] = pe > 0
					ss.forExt = pe
					ss.forMeasured = pe > 0
					fl.extraRealized = append(fl.extraRealized, int32(i))
				} else if canVirt && (!shouldVirtKnown || shouldVirt) {
					ss.dirty = true
					hdr.Flags |= nodeFlagDeferredLayout
					fl.extents[i] = 0
					fl.measured[i] = false
					ss.forExt = 0
					ss.forMeasured = false
				} else {
					ss.forDeferred = false
					ss.dirty = true
					hdr.Flags &^= nodeFlagDeferredLayout
					v.runScopeBuild(c, scID, false)
					fl.extents[i] = 0
					fl.measured[i] = false
					ss.forExt = 0
					ss.forMeasured = false
				}
			} else {
				if !ss.dirty && !force && !contextsChangedForScope(ss, ctxStack) {
					if len(ss.ctxReads) > 0 || len(ss.ctxSubtreeReads) > 0 {
						for _, kid := range ss.ctxReads {
							c.recordContextRead(kid)
						}
						for _, kid := range ss.ctxSubtreeReads {
							propagateContextSubtreeRead(v, c.curScope, kid)
						}
					}
					if len(ss.inheritedCtx) > 0 || len(ctxStack) > 0 {
						ss.inheritedCtx = append(ss.inheritedCtx[:0], ctxStack...)
					}
					fl.extents[i] = ss.forExt
					fl.measured[i] = ss.forMeasured
					if !shouldVirtKnown && i < probeNeed {
						pe := ss.forExt
						var pc Size
						if !ss.forMeasured || pe <= 0 {
							pe, pc = v.probeForItemExtent(id, horizontal, crossAvail, parentRTL)
						}
						if pe > 0 {
							probeSum += pe
							probeCount++
							probeCross = pc
						}
					}
					if v.hdr(id).Flags&nodeFlagDeferredLayout == 0 {
						fl.extraRealized = append(fl.extraRealized, int32(i))
					}
				} else {
					if contextsChangedForScope(ss, ctxStack) {
						ss.dirty = true
					}
					ss.inheritedCtx = append(ss.inheritedCtx[:0], ctxStack...)
					v.runScopeBuild(c, scID, false)
					ss.forExt = 0
					ss.forMeasured = false
					fl.extents[i] = 0
					fl.measured[i] = false
					if !shouldVirtKnown && i < probeNeed {
						pe, pc := v.probeForItemExtent(id, horizontal, crossAvail, parentRTL)
						if pe > 0 {
							probeSum += pe
							probeCount++
							probeCross = pc
							fl.extents[i] = pe
							fl.measured[i] = true
							ss.forExt = pe
							ss.forMeasured = true
						}
					}
					if v.hdr(id).Flags&nodeFlagDeferredLayout == 0 {
						fl.extraRealized = append(fl.extraRealized, int32(i))
					}
				}
			}
		} else {
			scID = v.allocScope()
			v.hdr(id).OwnedScope = scID
			ss = &v.scopes[scID]
			ss.alive = true
			ss.dirty = true
			ss.node = id
			ss.parent = parentScope
			if int(parentScope) < len(v.scopes) {
				ss.depth = v.scopes[parentScope].depth + 1
			}
			ss.key = resolvedKey
			if len(ctxStack) > 0 {
				ss.inheritedCtx = append(ss.inheritedCtx[:0], ctxStack...)
			}
			ss.forBox = allocBox(n-i, item)
			ss.forRun = getForRun()
			ss.fn = nil
			ss.forList = fl
			ss.forIdx = int32(i)
			fl.nodes[i] = id

			if shouldVirtKnown && shouldVirt {
				ss.forDeferred = true
				v.hdr(id).Flags |= nodeFlagDeferredLayout
				fl.extents[i] = 0
				fl.measured[i] = false
			} else {
				v.runScopeBuild(c, scID, false)
				fl.extents[i] = 0
				fl.measured[i] = false
				if !shouldVirtKnown && i < probeNeed {
					pe, pc := v.probeForItemExtent(id, horizontal, crossAvail, parentRTL)
					if pe > 0 {
						probeSum += pe
						probeCount++
						probeCross = pc
						fl.extents[i] = pe
						fl.measured[i] = true
						ss.forExt = pe
						ss.forMeasured = true
					}
				}
				if v.hdr(id).Flags&nodeFlagDeferredLayout == 0 {
					fl.extraRealized = append(fl.extraRealized, int32(i))
				}
			}
		}

		if !shouldVirtKnown && i == probeNeed-1 {
			if probeCount > 0 {
				fl.estExtent = probeSum / float32(probeCount)
				fl.deferCross = probeCross
			} else {
				fl.estExtent = 32
				fl.deferCross = Fill
			}
			estTotal := float32(n)*fl.estExtent + float32(max(n-1, 0))*gap
			shouldVirt = canVirt && n > 1 && (opts.Virtualize == ForVirtualizeAlways || estTotal > (vpMain+ov)*1.5)
			shouldVirtKnown = true
			if rem := n - 1 - i; rem > 0 {
				estPerItem := 4
				if shouldVirt {
					estPerItem = 1
				}
				if shouldVirt || n >= 32 {
					v.reserveNodesAndScopes(rem, estPerItem)
				}
			}
		}
	}

	if !shouldVirt {
		fl.active = false
		fl.realizedLo = 0
		fl.realizedHi = -1
		fl.extraRealized = fl.extraRealized[:0]
		// Ensure any items deferred when a list previously exceeded threshold are realized now.
		for i := range fl.nodes {
			id := fl.nodes[i]
			if scID := v.hdr(id).OwnedScope; scID != 0 && int(scID) < len(v.scopes) && v.scopes[scID].forDeferred {
				v.scopes[scID].forDeferred = false
				v.hdr(id).Flags &^= nodeFlagDeferredLayout
				v.runScopeBuild(c, scID, false)
			}
		}
		return
	}

	fl.active = true
	fl.parentNode = parentNode
	fl.scrollNode = scrollNode
	fl.horizontal = horizontal
	fl.lastGap = gap
	fl.rebuildTree()

	winFirst, winLast := fl.windowRange(winStart-fl.baseMain, winEnd-fl.baseMain, gap)
	for i := winFirst; i <= winLast; i++ {
		id := fl.nodes[i]
		scID := v.hdr(id).OwnedScope
		if scID == 0 || int(scID) >= len(v.scopes) {
			continue
		}
		ss := &v.scopes[scID]
		if ss.forDeferred {
			ss.forDeferred = false
			v.hdr(id).Flags &^= nodeFlagDeferredLayout
			v.runScopeBuild(c, scID, false)
			fl.extraRealized = append(fl.extraRealized, int32(i))
		}
	}
	fl.realizedLo = 0
	fl.realizedHi = -1
}
