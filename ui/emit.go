package ui

import (
	"math"
	"slices"
	"unicode/utf8"

	"github.com/ekesti/etch/gfx/atlas"
	"github.com/ekesti/etch/gfx/geom"
	"github.com/ekesti/etch/gfx/gpu"
	"github.com/ekesti/etch/gfx/scene"
	"github.com/ekesti/etch/gfx/svg"
	"github.com/ekesti/etch/gfx/text"
	"github.com/ekesti/etch/rt"
	"github.com/ekesti/etch/rt/hit"
)

func (v *View) allocSegID() rt.SegmentID {
	v.nextSegID++
	if v.nextSegID == 0 {
		v.nextSegID = 1
	}
	return v.nextSegID
}

func (v *View) recordEmitDamage(r geom.RectF) {
	if v != nil && v.hasEmittedOnce && r.W > 0 && r.H > 0 {
		v.pendingEmitDamage = append(v.pendingEmitDamage, r)
	}
}

func (v *View) propagateEmitDirtyUp(id NodeID) {
	for p := v.hdr(id).Parent; p != 0 && int(p) < v.nodeLen(); p = v.hdr(p).Parent {
		if pn := v.hdr(p); !pn.isAlive() || pn.Dirty&nodeDirtySubtreeEmit != 0 {
			break
		} else {
			pn.Dirty |= nodeDirtySubtreeEmit
		}
	}
}

func (v *View) clearEmitDirtyUp(id NodeID) {
	for p := v.hdr(id).Parent; p != 0 && int(p) < v.nodeLen(); p = v.hdr(p).Parent {
		pn := v.hdr(p)
		if pn.Dirty&(nodeDirtySubtreeEmit|nodeDirtyEmitSelf) == 0 {
			break
		}
		pn.Dirty &^= nodeDirtySubtreeEmit | nodeDirtyEmitSelf
	}
}

func (v *View) clearEmitDirtyUpIfClean(id NodeID) {
	for p := v.hdr(id).Parent; p != 0 && int(p) < v.nodeLen(); p = v.hdr(p).Parent {
		pn := v.hdr(p)
		if pn.Dirty&nodeDirtySubtreeEmit == 0 {
			break
		}
		if pn.Dirty&nodeDirtyEmitSelf != 0 {
			break
		}
		anyDirty := false
		for ch := pn.FirstChild; ch != 0; ch = v.hdr(ch).NextSibling {
			if v.hdr(ch).Dirty&(nodeDirtySubtreeEmit|nodeDirtyEmitSelf) != 0 {
				anyDirty = true
				break
			}
		}
		if anyDirty {
			break
		}
		pn.Dirty &^= nodeDirtySubtreeEmit
	}
}

func (v *View) clearSubtreeEmitDirty(id NodeID) {
	if id == 0 || int(id) >= v.nodeLen() {
		return
	}
	h := v.hdr(id)
	h.Flags |= nodeFlagEmitted
	h.Dirty &^= nodeDirtySubtreeEmit | nodeDirtyEmitSelf
	for ch := h.FirstChild; ch != 0; ch = v.hdr(ch).NextSibling {
		v.clearSubtreeEmitDirty(ch)
	}
}

type pendingSegUpdate struct {
	id        NodeID
	kind      nodeKind
	scope     *scopeSlot
	nb        geom.RectF
	hasNB     bool
	lb        geom.RectF
	hasLB     bool
	absX      float32
	absY      float32
	rect      [4]float32
	skipped   bool
	canShift  bool
	insideClp bool
	text      *textNodeState
	layout    *text.Layout
	draw      *drawNodeState
	docBand   *docBandCache
	docHash   uint64
	docPStart int
	docPEnd   int
	docDL     *text.DocLayout
}

func (v *View) flipParentAndRelRect(id NodeID, rect geom.RectF) (uint64, geom.RectF) {
	p := v.hdr(id).Parent
	for p != 0 && int(p) < v.nodeLen() {
		ph := v.hdr(p)
		if !ph.isAlive() {
			break
		}
		if v.vis(p).HasFLIP || v.sty(p).HasScroll || ph.Flags&nodeFlagPortal != 0 || ph.Kind == nodeScope || p == v.rootNode {
			pb := v.box(p)
			return uint64(p), geom.RectF{
				X: rect.X - float64(pb.AbsX),
				Y: rect.Y - float64(pb.AbsY),
				W: rect.W,
				H: rect.H,
			}
		}
		p = ph.Parent
	}
	return 0, rect
}

func (v *View) resolvedTextResources() gpu.Resources {
	var res gpu.Resources
	if v.surf != nil {
		res = v.surf.ResourcesIfInit()
	}
	if v.textSys != nil {
		res.MaskAtlas = v.textSys.MaskAtlas
		res.ShapeAtlas = v.textSys.ShapeAtlas
		res.ColorAtlas = v.textSys.ColorAtlas
		if p := v.textSys.Pool(); p != nil {
			res.AtlasLocker = p.RLocker()
		}
	}
	return res
}

type emitWalkState struct {
	batch             *rt.CommitBatch
	snap              *rt.FrameSnapshot
	scale             float32
	repackEpoch       uint64
	accessOn          bool
	devOn             bool
	inExiting         bool
	chromeMark        rt.SegmentMark
	chromeIdx         int
	dynamicXFDepth    int
	dynamicScaleDepth int
	curScrollID       NodeID
	curScrollBaseClip geom.RectF
}

func (v *View) invalidateRetainedSegmentsForAtlasRepack() {
	for i := 2; i < len(v.scopes); i++ {
		if v.scopes[i].alive {
			v.scopes[i].seg.valid = false
		}
	}
	for i := 1; i < v.textPool.n; i++ {
		tx := v.textSlot(uint32(i))
		tx.seg.valid = false
		for j := range tx.docBands {
			tx.docBands[j].valid = false
		}
	}
	for _, ds := range v.draws {
		if ds != nil {
			ds.seg.valid = false
		}
	}
	clear(v.glyphPathCache)
}

func (v *View) reuseRetainedSeg(rs *retainedSeg, ws *emitWalkState, sc *segEmitCtx, hdr *NodeHeader) {
	rs.ctx.xfIdx, rs.ctx.clipIdx = sc.xfIdx, sc.clipIdx
	v.flushChrome(ws, false)
	rs.orderIdx = uint32(len(ws.batch.Order))
	ws.batch.Order = append(ws.batch.Order, rt.OrderEntry{ID: rs.segID, BaseXF: sc.xfIdx, BaseClip: sc.clipIdx})
	ws.chromeMark = v.enc.MarkSegment()
	hdr.Flags |= nodeFlagEmitted
}

func (v *View) ensureCurveTable() *scene.CurveTable {
	if v.svgCurveTbl == nil {
		v.svgCurveTbl = scene.NewCurveTable()
	}
	return v.svgCurveTbl
}

func (v *View) ensureChromeSegID(idx int) rt.SegmentID {
	for len(v.chromeSegIDs) <= idx {
		v.chromeSegIDs = append(v.chromeSegIDs, v.allocSegID())
	}
	return v.chromeSegIDs[idx]
}

func (v *View) markHasSegmentContent(m rt.SegmentMark) bool {
	sc, snap := &v.encSnap.Scene, &v.encSnap
	return len(sc.Items) > int(m.ItemStart) ||
		len(sc.LayerOps) > m.LayerOpStart ||
		len(sc.Spans) > m.SpanStart ||
		len(sc.Anchors) > m.AnchorStart ||
		len(snap.Hits) > m.HitStart ||
		len(snap.ChannelBinds) > m.BindStart ||
		len(snap.AccessNodes) > m.AccessStart ||
		len(snap.Viewports) > m.VPStart ||
		len(sc.CompositorLayers) > m.CompStart ||
		len(sc.OverlayLayers) > m.OvStart ||
		len(snap.DriverOverlays) > m.DrvStart
}

func (v *View) flushChrome(w *emitWalkState, force bool) {
	if !force && !v.markHasSegmentContent(w.chromeMark) {
		return
	}
	segID := v.ensureChromeSegID(w.chromeIdx)
	w.chromeIdx++
	delta := w.batch.AcquireDelta(segID)
	v.enc.FinishSegment(w.chromeMark, segID, 0, 0, w.devOn, delta)
	delta.Transforms = delta.Transforms[:0]
	delta.XFStart = 0xFFFF
	delta.Clips = delta.Clips[:0]
	delta.ClipStart = math.MaxInt32
	w.batch.Order = append(w.batch.Order, rt.OrderEntry{
		ID:       segID,
		BaseXF:   w.chromeMark.BaseXF,
		BaseClip: w.chromeMark.BaseClip,
	})
	w.chromeMark = v.enc.MarkSegment()
}

func (v *View) resetDirtyTrackingLists() {
	for _, id := range v.dirtySegNodes {
		if id != 0 && int(id) < v.nodeLen() {
			v.hdr(id).Flags &^= nodeFlagDirtySeg
		}
	}
	v.dirtySegNodes = v.dirtySegNodes[:0]
	v.deletedSegIDs = v.deletedSegIDs[:0]
	v.orderEmitDirty = false
	v.nonLeafEmitDirty = false
}

func (v *View) nodeHasNoChrome(id NodeID, st *LayoutStyle, vis *VisualFacet, hdr *NodeHeader) bool {
	return !st.HasScroll && !vis.HasTransform && !vis.HasFLIP && !vis.HasBg && !vis.HasBorder &&
		!vis.HasShadow && !vis.HasBrush && !vis.HasOpacity && !vis.Isolate &&
		vis.Mask == MaskNone && vis.BlurRadius <= 0 && vis.BackdropBlur <= 0 &&
		!vis.HasColorFilter && !vis.HasExport && hdr.ClipMode == ClipNone &&
		hdr.SparseMask&sparseFilter == 0 &&
		v.nodeInteractIf(id) == nil && hdr.HitFlags == 0
}

func (v *View) isPureRetainedLeafBase(id NodeID, st *LayoutStyle, vis *VisualFacet, hdr *NodeHeader) bool {
	return hdr.FirstChild == 0 &&
		!st.HasScroll && !vis.HasTransform && !vis.HasFLIP &&
		!vis.HasOpacity && !vis.Isolate && vis.Mask == MaskNone &&
		vis.BlurRadius <= 0 && vis.BackdropBlur <= 0 &&
		!vis.HasColorFilter && !vis.HasExport && hdr.ClipMode == ClipNone &&
		hdr.SparseMask&(sparseFilter|sparseSticky) == 0 &&
		v.nodeInteractIf(id) == nil && hdr.HitFlags == 0 &&
		hdr.Flags&(nodeFlagPortal|nodeFlagAnchor|nodeFlagAccess) == 0 &&
		v.images[id] == nil && v.svgs[id] == nil
}

func (v *View) isPureRetainedTextLeaf(id NodeID, st *LayoutStyle, vis *VisualFacet, hdr *NodeHeader, tx *textNodeState) bool {
	return tx != nil && tx.st != nil && tx.doc == nil && tx.src == nil && len(tx.spans) == 0 &&
		!tx.selectable && !tx.hasSel &&
		!vis.HasBg && !vis.HasBorder && !vis.HasShadow && !vis.HasBrush &&
		hdr.SparseMask&sparseColorBind == 0 &&
		v.draws[id] == nil && v.isPureRetainedLeafBase(id, st, vis, hdr)
}

func (v *View) isPureRetainedDrawLeaf(id NodeID, st *LayoutStyle, vis *VisualFacet, hdr *NodeHeader, ds *drawNodeState) bool {
	if ds == nil || (ds.fn == nil && ds.overFn == nil) || hdr.Kind != nodeBox {
		return false
	}
	if _, hasCB := v.colorBinds[id]; hasCB {
		return false
	}
	return v.isPureRetainedLeafBase(id, st, vis, hdr)
}

func cornerStyleFlags(cs CornerStyle) scene.ItemFlags {
	switch cs {
	case CornerContinuous:
		return scene.FlagSquircle
	case CornerBevel:
		return scene.FlagBevel
	default:
		return 0
	}
}

func resolveFilterChain(filters []Filter) (blurR float32, cf [4]float32, hasCF bool) {
	a, b, g := float32(1), float32(0), float32(0)
	for _, f := range filters {
		switch f.Kind {
		case FilterKindBlur:
			if f.Value > 0 {
				blurR = float32(math.Hypot(float64(blurR), float64(f.Value)))
			}
		case FilterKindSaturate:
			k := max(f.Value, 0)
			a, b = a*k, a*(1-k)+b
			hasCF = true
		case FilterKindGrayscale:
			k := 1 - clamp01(f.Value)
			a, b = a*k, a*(1-k)+b
			hasCF = true
		case FilterKindBrightness:
			k := max(f.Value, 0)
			a, b, g = a*k, b*k, g*k
			hasCF = true
		case FilterKindContrast:
			k := max(f.Value, 0)
			a, b, g = a*k, b*k, g*k+0.5*(1-k)
			hasCF = true
		}
	}
	if hasCF {
		cf = [4]float32{a, b, g, 1}
	}
	return blurR, cf, hasCF
}

func composeColorFilters(first, second [4]float32, hasFirst, hasSecond bool) ([4]float32, bool) {
	if !hasFirst && !hasSecond {
		return [4]float32{}, false
	}
	if !hasFirst {
		return second, true
	}
	if !hasSecond {
		return first, true
	}
	// second(first(rgb)): first = (a1, b1, g1), second = (a2, b2, g2)
	a := first[0] * second[0]
	b := first[1]*second[0] + (first[0]+first[1])*second[1]
	g := first[2]*(second[0]+second[1]) + second[2]
	return [4]float32{a, b, g, 1}, true
}

func borderMaxWidth(b borderSpec) float32 {
	return max(b.Width, max(b.Sides[0], max(b.Sides[1], max(b.Sides[2], b.Sides[3]))))
}

func borderSidesOrUniform(b Border) [4]float32 {
	if b.Sides != ([4]float32{}) {
		return [4]float32{max(b.Sides[0], 0), max(b.Sides[1], 0), max(b.Sides[2], 0), max(b.Sides[3], 0)}
	}
	w := max(b.Width, 0)
	return [4]float32{w, w, w, w}
}

func borderExpandedRectAndRadii(rect geom.RectF, radii [4]float32, w float32, pos BorderPosition) (geom.RectF, [4]float32) {
	if w <= 0 || pos == BorderInside {
		return rect, radii
	}
	expand := w
	if pos == BorderCenter {
		expand = w * 0.5
	}
	sr := geom.RectF{X: rect.X - float64(expand), Y: rect.Y - float64(expand), W: rect.W + float64(expand*2), H: rect.H + float64(expand*2)}
	var r [4]float32
	for i := range 4 {
		if radii[i] > 0 {
			r[i] = radii[i] + expand
		}
	}
	return sr, r
}

func (v *View) emitBoxShadows(id NodeID, hdr *NodeHeader, vis *VisualFacet, rect geom.RectF, inset bool) {
	if !vis.HasShadow {
		return
	}
	extra0, rFl := rt.PackRadii4(vis.Radii)
	flBase := rFl | cornerStyleFlags(hdr.CornerStyle)
	if inset {
		flBase |= scene.FlagInsetShadow
	}
	for _, sh := range v.shadows[id] {
		if !sh.active() || sh.Inset != inset {
			continue
		}
		pad := float32(math.Ceil(float64(max(sh.Spread, 0) + max(sh.Blur, 0)*2.5)))
		sx, sy := float32(rect.X)+sh.OffsetX, float32(rect.Y)+sh.OffsetY
		v.enc.EmitItem(scene.KindShadow, 0, 0, scene.PackXFFlags(v.enc.CurrentTransform(), flBase),
			[4]float32{sx, sy, float32(rect.W), float32(rect.H)},
			sh.Color.Premul(), [4]float32{sh.Blur, sh.Spread, extra0, 0}, extra0,
			[4]float32{sx - pad, sy - pad, sx + float32(rect.W) + pad, sy + float32(rect.H) + pad},
			scene.BucketUnified)
	}
}

func (v *View) emitBoxSurface(id NodeID, hdr *NodeHeader, snap *rt.FrameSnapshot, vis *VisualFacet, rect geom.RectF, leafOp bool, opVal float32, hoverBorder *borderSpec, devOn bool) (bgItem, borderItem rt.ItemHandle) {
	cornerFlags := cornerStyleFlags(hdr.CornerStyle)
	var border Border
	hasBaseBorder := false
	if vis.HasBorder {
		if b, ok := v.borders[id]; ok && b.active() {
			border = b
			hasBaseBorder = true
		}
	}
	needHoverBorder := hoverBorder != nil && borderMaxWidth(*hoverBorder) > 0
	if !hasBaseBorder && needHoverBorder {
		hs := *hoverBorder
		border = hs.toBorder()
		border.Color = Color{}
	}
	hasBorder := hasBaseBorder || needHoverBorder

	var sides [4]float32
	uniformW := float32(0)
	uniform := true
	var borderFlags scene.ItemFlags
	if hasBorder {
		sides = borderSidesOrUniform(border)
		uniformW = sides[0]
		uniform = sides[0] == sides[1] && sides[1] == sides[2] && sides[2] == sides[3]
		if !uniform {
			uniformW = max(sides[0], max(sides[1], max(sides[2], sides[3])))
		}
		if border.Style == BorderDashed || border.Style == BorderDotted {
			borderFlags |= scene.FlagBorderDashed
		}
	}
	borderCol := border.Color.Premul()

	// Fast path: solid/empty bg with optional uniform BorderInside solid stroke and no hover border override needing separate item.
	canFuseBorder := !vis.HasBrush && (!hasBorder || (uniform && !border.Brush.Active() && border.Position == BorderInside))
	if canFuseBorder {
		if (vis.HasBg || hasBorder) && rect.W > 0 && rect.H > 0 {
			col := vis.BgRGBA
			if !vis.HasBg {
				col = [4]float32{}
			}
			initCol := col
			if leafOp {
				a := clamp01(opVal)
				initCol = [4]float32{col[0] * a, col[1] * a, col[2] * a, col[3] * a}
			}
			var bw float32
			if hasBorder {
				bw = uniformW
			}
			bgItem = v.enc.FillRectBorderFlags(rect, vis.Radii, initCol, bw, borderCol, 0, scene.KindRect, cornerFlags|borderFlags, scene.BucketUnified)
			if devOn && bgItem.Gen != 0 {
				v.tagDevItemNode(snap, bgItem.Slot, uint64(id))
			}
			if hasBorder {
				borderItem = bgItem
			}
		}
		return bgItem, borderItem
	}

	// Non-fused path: emit fill first, then positioned / per-side / brush border.
	if vis.HasBrush {
		if br, ok := v.brushes[id]; ok && br.Active() && rect.W > 0 && rect.H > 0 {
			bgItem = v.emitBrushRectOpacity(snap, rect, vis.Radii, br, 1, cornerFlags)
		}
	} else if vis.HasBg && rect.W > 0 && rect.H > 0 {
		initCol := vis.BgRGBA
		if leafOp {
			a := clamp01(opVal)
			initCol = [4]float32{initCol[0] * a, initCol[1] * a, initCol[2] * a, initCol[3] * a}
		}
		bgItem = v.enc.FillRectBorderFlags(rect, vis.Radii, initCol, 0, [4]float32{}, 0, scene.KindRect, cornerFlags, scene.BucketUnified)
		if devOn && bgItem.Gen != 0 {
			v.tagDevItemNode(snap, bgItem.Slot, uint64(id))
		}
	}

	if hasBorder && rect.W > 0 && rect.H > 0 {
		emitStrokeShape := func(sr geom.RectF, sRad [4]float32, w float32) rt.ItemHandle {
			if w <= 0 {
				return rt.ItemHandle{}
			}
			if border.Brush.Active() {
				v.enc.PushLayer(scene.LayerOp{Kind: scene.LayerOpPush, Opacity: 1, Bounds: sr})
				v.enc.PushLayer(scene.LayerOp{Kind: scene.LayerOpMaskBegin, Mask: scene.MaskAlpha, Opacity: 1, Bounds: sr})
				mItem := v.enc.FillRectBorderFlags(sr, sRad, [4]float32{}, w, [4]float32{1, 1, 1, 1}, 0, scene.KindRect, cornerFlags|borderFlags, scene.BucketUnified)
				v.enc.PopLayer()
				v.emitBrushRectOpacity(snap, sr, sRad, border.Brush, 1, cornerFlags)
				v.enc.PopLayer()
				return mItem
			}
			it := v.enc.FillRectBorderFlags(sr, sRad, [4]float32{}, w, borderCol, 0, scene.KindRect, cornerFlags|borderFlags, scene.BucketUnified)
			if devOn && it.Gen != 0 {
				v.tagDevItemNode(snap, it.Slot, uint64(id))
			}
			return it
		}

		if uniform {
			sr, sRad := borderExpandedRectAndRadii(rect, vis.Radii, uniformW, border.Position)
			borderItem = emitStrokeShape(sr, sRad, uniformW)
		} else {
			// Per-side widths [Top, Right, Bottom, Left].
			for sideIdx, w := range sides {
				if w <= 0 {
					continue
				}
				sr, sRad := borderExpandedRectAndRadii(rect, vis.Radii, w, border.Position)
				if !border.Brush.Active() && vis.Radii == ([4]float32{}) && cornerFlags == 0 && borderFlags == 0 && !needHoverBorder {
					var strip geom.RectF
					switch sideIdx {
					case 0: // Top
						strip = geom.RectF{X: sr.X, Y: sr.Y, W: sr.W, H: min(float64(w), sr.H)}
					case 1: // Right
						strip = geom.RectF{X: sr.X + sr.W - min(float64(w), sr.W), Y: sr.Y, W: min(float64(w), sr.W), H: sr.H}
					case 2: // Bottom
						strip = geom.RectF{X: sr.X, Y: sr.Y + sr.H - min(float64(w), sr.H), W: sr.W, H: min(float64(w), sr.H)}
					case 3: // Left
						strip = geom.RectF{X: sr.X, Y: sr.Y, W: min(float64(w), sr.W), H: sr.H}
					}
					it := v.enc.FillRectBorderFlags(strip, [4]float32{}, borderCol, 0, [4]float32{}, 0, scene.KindRect, 0, scene.BucketUnified)
					if borderItem.Gen == 0 {
						borderItem = it
					}
				} else {
					var clipR geom.RectF
					switch sideIdx {
					case 0:
						clipR = geom.RectF{X: sr.X, Y: sr.Y, W: sr.W, H: float64(w)}
					case 1:
						clipR = geom.RectF{X: sr.X + sr.W - float64(w), Y: sr.Y, W: float64(w), H: sr.H}
					case 2:
						clipR = geom.RectF{X: sr.X, Y: sr.Y + sr.H - float64(w), W: sr.W, H: float64(w)}
					case 3:
						clipR = geom.RectF{X: sr.X, Y: sr.Y, W: float64(w), H: sr.H}
					}
					v.enc.PushClipRect([4]float32{float32(clipR.X), float32(clipR.Y), float32(clipR.W), float32(clipR.H)}, [4]float32{}, 0)
					it := emitStrokeShape(sr, sRad, w)
					v.enc.PopClip()
					if borderItem.Gen == 0 {
						borderItem = it
					}
				}
			}
		}
	}
	return bgItem, borderItem
}

func (v *View) tagDevItemNode(snap *rt.FrameSnapshot, slot uint32, nodeID uint64) {
	for uint32(len(snap.DevItemToNode)) <= slot {
		snap.DevItemToNode = append(snap.DevItemToNode, 0)
	}
	snap.DevItemToNode[slot] = nodeID
}

func (v *View) emitDrawLeafSegment(id NodeID, hdr *NodeHeader, batch *rt.CommitBatch, snap *rt.FrameSnapshot, box *LayoutBox, vis *VisualFacet, ds *drawNodeState, emitDamage, devOn, deferCache bool) (geom.RectF, bool) {
	mark := v.enc.MarkSegment()
	rect := geom.RectF{X: float64(box.AbsX), Y: float64(box.AbsY), W: float64(box.Rect[2]), H: float64(box.Rect[3])}
	v.emitBoxShadows(id, hdr, vis, rect, false)
	_, _ = v.emitBoxSurface(id, hdr, snap, vis, rect, false, 1, nil, devOn)
	v.emitBoxShadows(id, hdr, vis, rect, true)
	if ds.fn != nil {
		ds.fn(v.prepareCanvas(snap), rect)
	}
	if ds.overFn != nil {
		ds.overFn(v.prepareCanvas(snap), rect)
	}
	if devOn {
		itemStart := int(mark.ItemStart)
		for idx := itemStart; idx < len(snap.Scene.Items); idx++ {
			v.tagDevItemNode(snap, uint32(idx), uint64(id))
		}
	}
	nb, hasNB := rt.ComputeRangeLocalBounds(&snap.Scene, int(mark.ItemStart))
	delta := batch.AcquireDelta(ds.seg.segID)
	v.enc.FinishSegment(mark, ds.seg.segID, box.AbsX, box.AbsY, devOn, delta)
	delta.Dynamic = true
	if emitDamage {
		ds.seg.queueLocalDamage(delta, nb, hasNB)
	}
	if !deferCache {
		ds.seg.absX, ds.seg.absY = box.AbsX, box.AbsY
		ds.segRect = box.Rect
		ds.seg.localBnds, ds.seg.hasLocal, ds.seg.valid, ds.seg.devOn = nb, hasNB, true, devOn
	}
	return nb, hasNB
}

func (v *View) captureSegEmitCtx(snap *rt.FrameSnapshot, scale float32, hasClip bool, clip geom.RectF, inDynamicXF, inDynamicScale bool) segEmitCtx {
	curXF, curClip := v.enc.CurrentTransform(), v.enc.CurrentClip()
	hasParClip, parClipNode := v.enc.CurrentClipSnap()
	axisClip, axisRect := v.enc.AxisClipSnap()
	return segEmitCtx{
		xfIdx:          curXF,
		clipIdx:        curClip,
		hasParClip:     hasParClip,
		axisClip:       axisClip,
		hasClip:        hasClip,
		inDynamicXF:    inDynamicXF,
		inDynamicScale: inDynamicScale,
		scale:          scale,
		parentXF:       snap.Scene.Transforms[curXF],
		parClip:        parClipNode,
		axisRect:       axisRect,
		clip:           clip,
	}
}

func (v *View) beginStandaloneSegCtx(w, h, scale float32, sc *segEmitCtx) {
	v.enc.BeginStandaloneSegment(&v.encSnap, w, h, scale, sc.xfIdx, sc.parentXF, sc.clipIdx, sc.hasParClip, sc.parClip, sc.axisClip, sc.axisRect)
	v.enc.SetCurveTable(v.ensureCurveTable())
}

func resolveFgRGBA(vis *VisualFacet) [4]float32 {
	if vis.HasFg {
		return vis.FgRGBA
	}
	return [4]float32{1, 1, 1, 1}
}

// emitSnapshot serializes View's retained UI tree deltas into an L1 CommitBatch via rt.Encoder.
func (v *View) emitSnapshot() {
	if v == nil || v.surf == nil || v.rootNode == 0 || int(v.rootNode) >= v.nodeLen() {
		return
	}
	vp := v.surf.DIPViewport()
	w, h, scale := float32(vp.W), float32(vp.H), v.surf.Scale()
	if scale <= 0 {
		scale = 1
	}
	var clearCol [4]float32
	opaque := false
	if v.vis(v.rootNode).HasBg {
		clearCol = v.vis(v.rootNode).BgRGBA
		opaque = clearCol[3] >= 0.999
	}
	accessOn := v.surf.AccessibilityOn()
	devOn := v.devEmitItemNodesActive()
	if v.dev != nil && v.dev.hasOverrides.Load() {
		v.applyDevOverridesBeforeLayout()
	}

	var repackEpoch uint64
	atlasRepacked := false
	if v.textSys != nil {
		v.textSys.BeginFrame()
		repackEpoch = v.textSys.RepackEpoch()
		if v.hasEmittedOnce && repackEpoch != v.lastAtlasRepackEpoch {
			v.invalidateRetainedSegmentsForAtlasRepack()
			v.lastAtlasRepackEpoch = repackEpoch
			v.nonLeafEmitDirty = true
			atlasRepacked = true
		}
	}

	fullDamage := !v.hasEmittedOnce || v.pendingFullDamage || atlasRepacked || vp != v.lastEmitVP || scale != v.lastEmitScale || clearCol != v.lastEmitClear || accessOn != v.lastEmitAccess

	if !fullDamage && !v.orderEmitDirty && !v.nonLeafEmitDirty && len(v.deletedSegIDs) == 0 && len(v.dirtySegNodes) > 0 {
		if v.tryEmitDirtySegmentsFast(w, h, scale, clearCol, opaque, accessOn, devOn, repackEpoch) {
			return
		}
	}

	// Case B: Ordered walk reusing clean segments via OrderEntry and emitting only chrome/dirty segments.
	// Bounded retry loop handles mid-frame glyph/shape atlas exhaustion via MakeRoom + repack invalidation.
	for attempt := 0; attempt < 3; attempt++ {
		batch := v.surf.BeginCommit()
		v.snapGen++
		batch.Gen = v.snapGen
		batch.LayoutWidth = w
		batch.LayoutHeight = h
		batch.Scale = scale
		batch.ClearColor = clearCol
		batch.Opaque = opaque
		batch.HasExplicitDamage = true
		batch.FullDamage = fullDamage
		batch.FullReplace = !v.hasEmittedOnce || atlasRepacked
		batch.OrderChanged = true
		batch.HasAccessFocus = accessOn
		if accessOn {
			batch.AccessFocus = uint64(v.focusedNode)
		}
		if len(v.deletedSegIDs) > 0 {
			batch.Deletes = append(batch.Deletes, v.deletedSegIDs...)
		}
		if !fullDamage && len(v.pendingEmitDamage) > 0 {
			batch.DamageRects = append(batch.DamageRects, v.pendingEmitDamage...)
		}

		v.enc.Begin(&v.encSnap, v.snapGen, w, h, scale, clearCol, opaque)
		v.enc.SetCurveTable(v.ensureCurveTable())
		v.svgEmitCount = 0
		v.childScopeCounter = 0

		ws := emitWalkState{
			batch:       batch,
			snap:        &v.encSnap,
			scale:       scale,
			repackEpoch: repackEpoch,
			accessOn:    accessOn,
			devOn:       devOn,
			chromeMark:  v.enc.MarkSegment(),
		}

		vpRect := geom.RectF{W: float64(w), H: float64(h)}
		v.emitSubtreeZ(v.rootNode, &ws, 0, true, vpRect)

		// Emit floating portal nodes after normal content flow.
		v.syncPortalStack()
		for _, pe := range v.portalStack {
			if pe.node != 0 && int(pe.node) < v.nodeLen() && v.hdr(pe.node).isAlive() {
				v.emitSubtreeZ(pe.node, &ws, pe.zOrder, true, vpRect)
			}
		}

		v.flushChrome(&ws, len(batch.Order) == 0 && len(batch.Deltas) == 0)
		if ws.chromeIdx < len(v.chromeSegIDs) {
			for _, id := range v.chromeSegIDs[ws.chromeIdx:] {
				batch.Deletes = append(batch.Deletes, id)
			}
			v.chromeSegIDs = v.chromeSegIDs[:ws.chromeIdx]
		}

		if v.textSys != nil && v.textSys.Full() && attempt < 2 {
			v.surf.AbortCommit(batch)
			v.textSys.MakeRoom()
			v.invalidateRetainedSegmentsForAtlasRepack()
			repackEpoch = v.textSys.RepackEpoch()
			v.lastAtlasRepackEpoch = repackEpoch
			fullDamage = true
			atlasRepacked = true
			v.nonLeafEmitDirty = true
			continue
		}

		batch.HasSharedXFs = true
		batch.Transforms, v.encSnap.Scene.Transforms = v.encSnap.Scene.Transforms, batch.Transforms[:0]
		batch.TransformNodes, v.encSnap.TransformNodes = v.encSnap.TransformNodes, batch.TransformNodes[:0]
		batch.Clips, v.encSnap.Scene.Clips = v.encSnap.Scene.Clips, batch.Clips[:0]
		if v.svgCurveTbl != nil && len(v.svgCurveTbl.Shapes()) > 1 {
			curveVer := v.svgCurveTbl.Version()
			batch.CurveTableEpoch = curveVer
			if batch.FullReplace || curveVer != v.lastSentCurveVer {
				batch.HasCurveTable = true
				batch.CurveShapes = append(batch.CurveShapes, v.svgCurveTbl.Shapes()...)
				batch.CurveSegs = append(batch.CurveSegs, v.svgCurveTbl.Segs()...)
				batch.CurveBands = append(batch.CurveBands, v.svgCurveTbl.Bands()...)
				batch.CurveIndices = append(batch.CurveIndices, v.svgCurveTbl.Indices()...)
				v.lastSentCurveVer = curveVer
			}
		}
		batch.Resources = v.resolvedTextResources()

		v.pendingEmitDamage = v.pendingEmitDamage[:0]
		v.pendingFullDamage = false
		v.resetDirtyTrackingLists()
		v.hasEmittedOnce = true
		v.lastEmitVP = vp
		v.lastEmitScale = scale
		v.lastEmitClear = clearCol
		v.lastEmitAccess = accessOn
		v.surf.Commit(batch)
		if v.textSys != nil {
			v.textSys.EndFrame()
			v.lastAtlasRepackEpoch = v.textSys.RepackEpoch()
		}
		return
	}
}

func (v *View) docVisibleBands(tx *textNodeState) (dl *text.DocLayout, totalP, firstBand, lastBand int, ok bool) {
	if tx == nil || tx.doc == nil || len(tx.docBands) == 0 || v.textSys == nil {
		return nil, 0, 0, 0, false
	}
	dl = tx.doc
	if tx.src != nil && tx.src.Version() != dl.Version() {
		dl.SyncSource()
		tx.srcVer = tx.src.Version()
	}
	totalP = dl.ParagraphCount()
	numBands := (totalP + docBandSize - 1) / docBandSize
	if numBands == 0 || numBands != len(tx.docBands) {
		return nil, 0, 0, 0, false
	}
	totalH := dl.TotalHeight()
	y0, y1 := float32(0), totalH
	if tx.docScrollID != 0 && tx.docBaseClip.H > 0 {
		_, sy := v.scrollOffsetForLayout(tx.docScrollID)
		y0 = max(float32(tx.docBaseClip.Y)+sy-tx.seg.absY-4, 0)
		y1 = min(float32(tx.docBaseClip.Y+tx.docBaseClip.H)+sy-tx.seg.absY+4, totalH)
		if y1 <= y0 {
			return nil, 0, 0, 0, false
		}
	} else if tx.seg.ctx.hasClip {
		y0 = max(float32(tx.seg.ctx.clip.Y)-tx.seg.absY-4, 0)
		y1 = min(float32(tx.seg.ctx.clip.Y+tx.seg.ctx.clip.H)-tx.seg.absY+4, totalH)
		if y1 <= y0 {
			return nil, 0, 0, 0, false
		}
	}
	dl.EnsureWindow(y0, y1)
	pFirst := dl.ParagraphAtY(y0)
	pLast := pFirst
	for pLast < totalP && dl.ParagraphY(pLast) <= y1 {
		pLast++
	}
	if pLast <= pFirst {
		return nil, 0, 0, 0, false
	}
	firstBand = pFirst / docBandSize
	lastBand = (pLast - 1) / docBandSize
	if firstBand < tx.docActiveFirst || lastBand > tx.docActiveLast {
		return nil, 0, 0, 0, false
	}
	for b := firstBand; b <= lastBand; b++ {
		bc := &tx.docBands[b]
		pStart, pEnd := b*docBandSize, min((b+1)*docBandSize, totalP)
		if !bc.valid || bc.segID == 0 || bc.startPara != pStart || bc.endPara != pEnd {
			return nil, 0, 0, 0, false
		}
	}
	return dl, totalP, firstBand, lastBand, true
}

func (v *View) dirtySegOrder(id NodeID) uint32 {
	if id == 0 || int(id) >= v.nodeLen() {
		return math.MaxUint32
	}
	hdr := v.hdr(id)
	switch hdr.Kind {
	case nodeScope:
		if hdr.OwnedScope >= 2 && int(hdr.OwnedScope) < len(v.scopes) {
			return v.scopes[hdr.OwnedScope].seg.orderIdx
		}
	case nodeText:
		if tx := v.nodeText(id); tx != nil {
			return tx.seg.orderIdx
		}
	case nodeBox:
		if ds := v.draws[id]; ds != nil {
			return ds.seg.orderIdx
		}
	}
	return math.MaxUint32
}

func (v *View) tryEmitDirtySegmentsFast(w, h, scale float32, clearCol [4]float32, opaque, accessOn, devOn bool, repackEpoch uint64) bool {
	for _, id := range v.dirtySegNodes {
		if id == 0 || int(id) >= v.nodeLen() {
			return false
		}
		hdr, box, st, vis := v.hdr(id), v.box(id), v.sty(id), v.vis(id)
		if !hdr.isAlive() || hdr.Flags&(nodeFlagHidden|nodeFlagCollapsed|nodeFlagDeferredLayout) != 0 {
			return false
		}
		switch hdr.Kind {
		case nodeScope:
			if hdr.OwnedScope < 2 || int(hdr.OwnedScope) >= len(v.scopes) {
				return false
			}
			ss := &v.scopes[hdr.OwnedScope]
			if !ss.alive || !ss.seg.active() || hdr.ZOrder != ss.segZ ||
				ss.seg.ctx.scale != scale || ss.segAccessOn != accessOn || ss.seg.devOn != devOn ||
				box.AbsX != ss.seg.absX || box.AbsY != ss.seg.absY ||
				ss.seg.ctx.clipXFInvalid() ||
				hdr.Flags&(nodeFlagPortal|nodeFlagAnchor) != 0 || !v.nodeHasNoChrome(id, st, vis, hdr) {
				return false
			}
		case nodeText:
			tx := v.nodeText(id)
			if tx == nil || tx.seg.ctx.scale != scale || tx.seg.devOn != devOn || tx.seg.ctx.clipXFInvalid() {
				return false
			}
			col := resolveFgRGBA(vis)
			if tx.doc != nil && len(tx.docBands) > 0 {
				if box.AbsX != tx.seg.absX || box.AbsY != tx.seg.absY || col != tx.segCol {
					return false
				}
				_, _, firstBand, lastBand, ok := v.docVisibleBands(tx)
				if !ok {
					return false
				}
				for b := firstBand; b <= lastBand; b++ {
					if tx.docBands[b].devOn != devOn {
						return false
					}
				}
			} else if accessOn || !v.isPureRetainedTextLeaf(id, st, vis, hdr, tx) ||
				!tx.seg.active() || box.AbsX != tx.seg.absX || box.AbsY != tx.seg.absY || col != tx.segCol {
				return false
			}
		case nodeBox:
			ds := v.draws[id]
			if !v.isPureRetainedDrawLeaf(id, st, vis, hdr, ds) ||
				!ds.seg.active() || ds.seg.devOn != devOn || ds.seg.ctx.scale != scale || ds.seg.ctx.clipXFInvalid() ||
				box.AbsX != ds.seg.absX || box.AbsY != ds.seg.absY || box.Rect != ds.segRect {
				return false
			}
		default:
			return false
		}
	}
	if len(v.dirtySegNodes) > 1 {
		for i := 1; i < len(v.dirtySegNodes); i++ {
			id := v.dirtySegNodes[i]
			ord := v.dirtySegOrder(id)
			j := i - 1
			for j >= 0 && v.dirtySegOrder(v.dirtySegNodes[j]) > ord {
				v.dirtySegNodes[j+1] = v.dirtySegNodes[j]
				j--
			}
			v.dirtySegNodes[j+1] = id
		}
	}

	batch := v.surf.BeginCommit()
	v.snapGen++
	batch.Gen = v.snapGen
	batch.LayoutWidth, batch.LayoutHeight, batch.Scale = w, h, scale
	batch.ClearColor, batch.Opaque = clearCol, opaque
	batch.HasExplicitDamage = true
	batch.FullDamage, batch.FullReplace, batch.OrderChanged = false, false, false
	if len(v.pendingEmitDamage) > 0 {
		batch.DamageRects = append(batch.DamageRects, v.pendingEmitDamage...)
	}

	v.pendingSegUpdates = v.pendingSegUpdates[:0]
	for _, id := range v.dirtySegNodes {
		hdr, box, st, vis := v.hdr(id), v.box(id), v.sty(id), v.vis(id)
		switch hdr.Kind {
		case nodeScope:
			ss := &v.scopes[hdr.OwnedScope]
			v.beginStandaloneSegCtx(w, h, scale, &ss.seg.ctx)
			var dynDepth, dynScaleDepth int
			if ss.seg.ctx.inDynamicXF {
				dynDepth = 1
				v.enc.PushDynamicScope(true, false)
			}
			if ss.seg.ctx.inDynamicScale {
				dynScaleDepth = 1
			}
			ws := emitWalkState{batch: batch, snap: &v.encSnap, scale: scale, repackEpoch: repackEpoch, accessOn: accessOn, devOn: devOn, dynamicXFDepth: dynDepth, dynamicScaleDepth: dynScaleDepth}
			v.childScopeCounter = 0
			mark := v.enc.MarkSegment()
			skipped := v.emitChildrenZ(id, &ws, ss.segZ, ss.seg.ctx.hasClip, ss.seg.ctx.clip)
			if v.childScopeCounter != 0 || len(v.encSnap.Scene.Transforms) > int(mark.XFStart) || len(v.encSnap.Scene.Clips) > int(mark.ClipStart) || len(v.encSnap.Scene.LayerOps) > mark.LayerOpStart {
				if ss.seg.ctx.inDynamicXF {
					v.enc.PopDynamicScope(true, false)
				}
				v.pendingSegUpdates = v.pendingSegUpdates[:0]
				v.surf.AbortCommit(batch)
				return false
			}
			nb, hasNB := rt.ComputeRangeScreenBounds(&v.encSnap.Scene, int(mark.ItemStart), mark.LayerOpStart)
			lb, hasLB := rt.ComputeRangeLocalBounds(&v.encSnap.Scene, int(mark.ItemStart))
			delta := batch.AcquireDelta(ss.seg.segID)
			v.enc.FinishSegment(mark, ss.seg.segID, box.AbsX, box.AbsY, devOn, delta)
			delta.Dynamic = true
			if ss.seg.ctx.inDynamicXF {
				v.enc.PopDynamicScope(true, false)
			}
			if ss.seg.ctx.xfIdx != 0 {
				ss.seg.queueLocalDamage(delta, lb, hasLB)
			} else {
				if ss.segHasBounds {
					batch.DamageRects = append(batch.DamageRects, ss.segBounds)
				}
				if hasNB {
					batch.DamageRects = append(batch.DamageRects, nb)
				}
			}
			v.pendingSegUpdates = append(v.pendingSegUpdates, pendingSegUpdate{
				id: id, kind: nodeScope, scope: ss,
				nb: nb, hasNB: hasNB, lb: lb, hasLB: hasLB,
				absX: box.AbsX, absY: box.AbsY, skipped: skipped, canShift: delta.CanShift,
				insideClp: !ss.seg.ctx.axisClip || !hasNB || rectContainsRect(ss.seg.ctx.clip, nb),
			})

		case nodeText:
			tx := v.nodeText(id)
			col := resolveFgRGBA(vis)
			if tx.doc != nil && len(tx.docBands) > 0 {
				dl, totalP, firstBand, lastBand, _ := v.docVisibleBands(tx)
				anyBand := false
				for b := firstBand; b <= lastBand; b++ {
					pStart, pEnd := b*docBandSize, min((b+1)*docBandSize, totalP)
					hash := docBandHash(dl, pStart, pEnd)
					bc := &tx.docBands[b]
					if hash == bc.bandHash {
						continue
					}
					v.beginStandaloneSegCtx(w, h, scale, &tx.seg.ctx)
					if tx.seg.ctx.inDynamicXF {
						v.enc.PushDynamicScope(true, false)
					}
					mark := v.enc.MarkSegment()
					v.encodeDocBandLocked(&v.encSnap, dl, pStart, pEnd, tx.seg.absX, tx.seg.absY, scale, col, tx.seg.ctx.inDynamicScale)
					if devOn {
						for idx := int(mark.ItemStart); idx < len(v.encSnap.Scene.Items); idx++ {
							v.tagDevItemNode(&v.encSnap, uint32(idx), uint64(id))
						}
					}
					nb, hasNB := rt.ComputeRangeLocalBounds(&v.encSnap.Scene, int(mark.ItemStart))
					delta := batch.AcquireDelta(bc.segID)
					v.enc.FinishSegment(mark, bc.segID, tx.seg.absX, tx.seg.absY, devOn, delta)
					delta.Dynamic = true
					if tx.seg.ctx.inDynamicXF {
						v.enc.PopDynamicScope(true, false)
					}
					delta.LocalDamage = appendDocParaLocalDamage(delta.LocalDamage, tx.seg.absX, tx.seg.absY, box.Rect[2], bc, dl, pStart, pEnd)
					if len(delta.LocalDamage) == 0 {
						if bc.localBounds.W > 0 {
							delta.LocalDamage = append(delta.LocalDamage, bc.localBounds)
						}
						if hasNB {
							delta.LocalDamage = append(delta.LocalDamage, nb)
						}
					}
					anyBand = true
					v.pendingSegUpdates = append(v.pendingSegUpdates, pendingSegUpdate{
						id: id, kind: nodeText, text: tx, docBand: bc, nb: nb, hasNB: hasNB,
						docHash: hash, docPStart: pStart, docPEnd: pEnd, docDL: dl,
					})
				}
				if !anyBand {
					v.pendingSegUpdates = append(v.pendingSegUpdates, pendingSegUpdate{id: id, kind: nodeText, text: tx})
				}
			} else {
				v.beginStandaloneSegCtx(w, h, scale, &tx.seg.ctx)
				if tx.seg.ctx.inDynamicXF {
					v.enc.PushDynamicScope(true, false)
				}
				var insets Edge
				if st.Pad != (Edge{}) || vis.HasBorder {
					insets = v.nodeContentInsets(id, v.effectiveDir(id) == DirRTL)
				}
				ox, oy := box.AbsX+insets.Left, box.AbsY+insets.Top
				contentW := max(box.Rect[2]-insets.Left-insets.Right, 0)
				mark := v.enc.MarkSegment()
				layout := tx.layout
				if tx.str != "" {
					if layout == nil && v.textSys != nil {
						layout = v.textSys.LayoutFrom(nil, v.textParamsForRTL(tx, contentW, v.effectiveDir(id) == DirRTL))
					}
					_ = v.emitShapedTextLayout(&v.encSnap, layout, ox, oy, col, tx.seg.ctx.hasClip, tx.seg.ctx.clip, tx.seg.ctx.inDynamicScale)
				}
				if devOn {
					for idx := int(mark.ItemStart); idx < len(v.encSnap.Scene.Items); idx++ {
						v.tagDevItemNode(&v.encSnap, uint32(idx), uint64(id))
					}
				}
				nb, hasNB := rt.ComputeRangeLocalBounds(&v.encSnap.Scene, int(mark.ItemStart))
				delta := batch.AcquireDelta(tx.seg.segID)
				v.enc.FinishSegment(mark, tx.seg.segID, box.AbsX, box.AbsY, devOn, delta)
				delta.Dynamic = true
				if tx.seg.ctx.inDynamicXF {
					v.enc.PopDynamicScope(true, false)
				}
				tx.seg.queueLocalDamage(delta, nb, hasNB)
				v.pendingSegUpdates = append(v.pendingSegUpdates, pendingSegUpdate{
					id: id, kind: nodeText, text: tx, layout: layout, nb: nb, hasNB: hasNB, rect: box.Rect,
				})
			}

		case nodeBox:
			ds := v.draws[id]
			v.beginStandaloneSegCtx(w, h, scale, &ds.seg.ctx)
			if ds.seg.ctx.inDynamicXF {
				v.enc.PushDynamicScope(true, false)
			}
			nb, hasNB := v.emitDrawLeafSegment(id, hdr, batch, &v.encSnap, box, vis, ds, true, devOn, true)
			if ds.seg.ctx.inDynamicXF {
				v.enc.PopDynamicScope(true, false)
			}
			v.pendingSegUpdates = append(v.pendingSegUpdates, pendingSegUpdate{
				id: id, kind: nodeBox, draw: ds, nb: nb, hasNB: hasNB, absX: box.AbsX, absY: box.AbsY, rect: box.Rect,
			})
		}
	}

	if v.textSys != nil && v.textSys.Full() {
		v.pendingSegUpdates = v.pendingSegUpdates[:0]
		v.surf.AbortCommit(batch)
		return false
	}

	for i := range v.pendingSegUpdates {
		u := &v.pendingSegUpdates[i]
		switch u.kind {
		case nodeScope:
			ss := u.scope
			ss.segBounds, ss.segHasBounds = u.nb, u.hasNB
			ss.seg.localBnds, ss.seg.hasLocal = u.lb, u.hasLB
			ss.segOriginX, ss.segOriginY = u.absX, u.absY
			ss.seg.absX, ss.seg.absY = u.absX, u.absY
			ss.segSkipped = u.skipped
			ss.segCanShift = u.canShift
			ss.segInsideClip = u.insideClp
			v.clearSubtreeEmitDirty(u.id)
		case nodeText:
			if u.docBand != nil {
				u.docBand.bandHash = u.docHash
				u.docBand.repackEpoch = repackEpoch
				u.docBand.localBounds = u.nb
				fillDocBandParaMeta(u.docBand, u.docDL, u.docPStart, u.docPEnd)
			} else if u.docDL == nil && u.text != nil {
				tx := u.text
				tx.layout = u.layout
				tx.seg.localBnds, tx.seg.hasLocal = u.nb, u.hasNB
				tx.segLayout, tx.segW = u.layout, u.rect[2]
			}
			v.hdr(u.id).Dirty &^= nodeDirtySubtreeEmit | nodeDirtyEmitSelf
		case nodeBox:
			ds := u.draw
			ds.seg.absX, ds.seg.absY = u.absX, u.absY
			ds.segRect = u.rect
			ds.seg.localBnds, ds.seg.hasLocal, ds.seg.valid = u.nb, u.hasNB, true
			v.hdr(u.id).Dirty &^= nodeDirtySubtreeEmit | nodeDirtyEmitSelf
		}
	}
	for i := range v.pendingSegUpdates {
		v.clearEmitDirtyUpIfClean(v.pendingSegUpdates[i].id)
	}
	v.pendingSegUpdates = v.pendingSegUpdates[:0]

	if v.svgCurveTbl != nil && len(v.svgCurveTbl.Shapes()) > 1 {
		curveVer := v.svgCurveTbl.Version()
		if curveVer != v.lastSentCurveVer {
			batch.HasCurveTable = true
			batch.CurveTableEpoch = curveVer
			batch.CurveShapes = append(batch.CurveShapes, v.svgCurveTbl.Shapes()...)
			batch.CurveSegs = append(batch.CurveSegs, v.svgCurveTbl.Segs()...)
			batch.CurveBands = append(batch.CurveBands, v.svgCurveTbl.Bands()...)
			batch.CurveIndices = append(batch.CurveIndices, v.svgCurveTbl.Indices()...)
			v.lastSentCurveVer = curveVer
		}
	}
	batch.Resources = v.resolvedTextResources()
	v.pendingEmitDamage = v.pendingEmitDamage[:0]
	v.pendingFullDamage = false
	v.resetDirtyTrackingLists()
	v.surf.Commit(batch)
	if v.textSys != nil {
		v.textSys.EndFrame()
		v.lastAtlasRepackEpoch = v.textSys.RepackEpoch()
	}
	return true
}

func fillDocBandParaMeta(bc *docBandCache, dl *text.DocLayout, pStart, pEnd int) {
	for p := pStart; p < pEnd && p-pStart < docBandSize; p++ {
		k := p - pStart
		bc.paraGens[k] = dl.ParagraphGen(p)
		bc.paraY[k] = dl.ParagraphY(p)
		bc.paraH[k] = dl.ParagraphHeight(p)
	}
}

func appendDocParaLocalDamage(dst []geom.RectF, ox, oy, width float32, bc *docBandCache, dl *text.DocLayout, pStart, pEnd int) []geom.RectF {
	w := float64(max(width, 1)) + 4
	x := float64(ox) - 2
	for p := pStart; p < pEnd && p-pStart < docBandSize; p++ {
		k := p - pStart
		gen := dl.ParagraphGen(p)
		py := dl.ParagraphY(p)
		ph := dl.ParagraphHeight(p)
		if gen != bc.paraGens[k] || py != bc.paraY[k] || ph != bc.paraH[k] {
			if bc.paraH[k] > 0 {
				dst = append(dst, geom.RectF{X: x, Y: float64(oy+bc.paraY[k]) - 4, W: w, H: float64(max(bc.paraH[k], 16)) + 8})
			}
			if ph > 0 {
				dst = append(dst, geom.RectF{X: x, Y: float64(oy+py) - 4, W: w, H: float64(max(ph, 16)) + 8})
			}
		}
	}
	return dst
}

func rectIntersectClip(a, b geom.RectF) geom.RectF {
	x0, y0 := max(a.X, b.X), max(a.Y, b.Y)
	x1, y1 := min(a.X+a.W, b.X+b.W), min(a.Y+a.H, b.Y+b.H)
	if x1 <= x0 || y1 <= y0 {
		return geom.RectF{X: x0, Y: y0}
	}
	return geom.RectF{X: x0, Y: y0, W: x1 - x0, H: y1 - y0}
}

func rectContainsRect(outer, inner geom.RectF) bool {
	if outer.W <= 0 || outer.H <= 0 || inner.W <= 0 || inner.H <= 0 {
		return false
	}
	return inner.X >= outer.X && inner.Y >= outer.Y && inner.X+inner.W <= outer.X+outer.W && inner.Y+inner.H <= outer.Y+outer.H
}

func pixelAlignedDelta(d float32, scale float32) bool {
	if d == 0 {
		return true
	}
	ps := float64(d) * float64(max(scale, 1))
	return math.Abs(ps-math.Round(ps)) < 1e-3
}

func (v *View) emitChildrenZ(id NodeID, ws *emitWalkState, effZ int32, hasClip bool, clip geom.RectF) bool {
	first := v.hdr(id).FirstChild
	if first == 0 {
		return false
	}
	childSkipped := false
	if _, hasNegZ := v.negZParents[id]; hasNegZ {
		var kids []NodeID
		for ch := first; ch != 0; ch = v.hdr(ch).NextSibling {
			if v.hdr(ch).Flags&nodeFlagPortal == 0 {
				kids = append(kids, ch)
			}
		}
		slices.SortStableFunc(kids, func(a, b NodeID) int { return int(v.hdr(a).ZOrder - v.hdr(b).ZOrder) })
		for _, ch := range kids {
			if v.emitSubtreeZ(ch, ws, effZ, hasClip, clip) {
				childSkipped = true
			}
		}
		return childSkipped
	}
	for ch := first; ch != 0; {
		hdr := v.hdr(ch)
		nxt := hdr.NextSibling
		if hdr.Flags&nodeFlagPortal == 0 {
			if hdr.Flags&nodeFlagDeferredLayout != 0 {
				childSkipped = true
			} else if v.emitSubtreeZ(ch, ws, effZ, hasClip, clip) {
				childSkipped = true
			}
		}
		ch = nxt
	}
	return childSkipped
}

func (v *View) emitSubtreeZ(id NodeID, ws *emitWalkState, minZ int32, hasClip bool, clip geom.RectF) (skipped bool) {
	if id == 0 || int(id) >= v.nodeLen() {
		return false
	}
	hdr := v.hdr(id)
	if !hdr.isAlive() || hdr.Flags&(nodeFlagHidden|nodeFlagCollapsed) != 0 {
		if hdr.isAlive() && hdr.Kind == nodeScope && hdr.OwnedScope >= 2 && int(hdr.OwnedScope) < len(v.scopes) {
			if ss := &v.scopes[hdr.OwnedScope]; ss.segHasBounds {
				if !ws.batch.FullDamage {
					ws.batch.DamageRects = append(ws.batch.DamageRects, ss.segBounds)
				}
				ss.segHasBounds, ss.seg.valid = false, false
			}
		} else if hdr.isAlive() && hdr.Kind == nodeText && hdr.TextIdx != 0 {
			if tx := v.nodeText(id); tx != nil && tx.seg.valid {
				tx.seg.valid = false
			}
		} else if hdr.isAlive() && hdr.Kind == nodeBox {
			if ds := v.draws[id]; ds != nil && ds.seg.valid {
				ds.seg.valid = false
			}
		}
		return false
	}
	if hdr.Flags&nodeFlagDeferredLayout != 0 {
		return true
	}
	effZ := max(hdr.ZOrder, minZ)
	prevExiting := ws.inExiting
	exiting := prevExiting || hdr.Flags&nodeFlagExiting != 0
	box, st, vis := v.box(id), v.sty(id), v.vis(id)
	rect := geom.RectF{X: float64(box.AbsX), Y: float64(box.AbsY), W: float64(box.Rect[2]), H: float64(box.Rect[3])}

	// Leaf Scope segment optimization (only when outside parent LayerOp spans).
	if !exiting && hdr.Kind == nodeScope && hdr.OwnedScope >= 2 && int(hdr.OwnedScope) < len(v.scopes) &&
		v.enc.CurrentSpan() == 0 && hdr.Flags&(nodeFlagPortal|nodeFlagAnchor) == 0 && v.nodeHasNoChrome(id, st, vis, hdr) {
		v.childScopeCounter++
		ss := &v.scopes[hdr.OwnedScope]
		scCtx := v.captureSegEmitCtx(ws.snap, ws.scale, hasClip, clip, ws.dynamicXFDepth > 0, ws.dynamicScaleDepth > 0)

		commonMatch := ss.seg.ctxMatches(&scCtx, ws.devOn, false, geom.RectF{}) &&
			ss.segZ == effZ && ss.segAccessOn == ws.accessOn && ss.seg.ctx.inDynamicXF == scCtx.inDynamicXF

		dx, dy := box.AbsX-ss.segOriginX, box.AbsY-ss.segOriginY
		if commonMatch && dx == 0 && dy == 0 && (!hasClip || (ss.seg.ctx.hasClip && ss.seg.ctx.clip == clip) || !ss.segSkipped) {
			if ss.seg.absX != box.AbsX || ss.seg.absY != box.AbsY {
				if !ws.batch.FullDamage && ss.segHasBounds {
					ws.batch.DamageRects = append(ws.batch.DamageRects, ss.segBounds)
					nb := ss.segBounds
					nb.X += float64(box.AbsX - ss.seg.absX)
					nb.Y += float64(box.AbsY - ss.seg.absY)
					ws.batch.DamageRects = append(ws.batch.DamageRects, nb)
					ss.segBounds = nb
				}
				ss.seg.absX, ss.seg.absY = box.AbsX, box.AbsY
			}
			if hdr.Dirty&(nodeDirtySubtreeEmit|nodeDirtyEmitSelf) == 0 {
				v.reuseRetainedSeg(&ss.seg, ws, &scCtx, hdr)
				return ss.segSkipped
			}
		} else if hdr.Dirty&(nodeDirtySubtreeEmit|nodeDirtyEmitSelf) == 0 && commonMatch && !ws.accessOn && !ws.devOn && !ss.segSkipped && ss.segCanShift && pixelAlignedDelta(dx, ws.scale) && pixelAlignedDelta(dy, ws.scale) {
			shiftedOK := !hasClip || !ss.segHasBounds
			var shiftedBounds geom.RectF
			if ss.segHasBounds {
				shiftedBounds = ss.segBounds
				shiftedBounds.X += float64(box.AbsX - ss.seg.absX)
				shiftedBounds.Y += float64(box.AbsY - ss.seg.absY)
				if !shiftedOK {
					shiftedOK = (!scCtx.hasParClip || ss.segInsideClip) && rectContainsRect(clip, shiftedBounds)
				}
			}
			if shiftedOK {
				v.flushChrome(ws, false)
				if !ws.batch.FullDamage && ss.segHasBounds {
					ws.batch.DamageRects = append(ws.batch.DamageRects, ss.segBounds, shiftedBounds)
				}
				ss.segBounds = shiftedBounds
				ss.seg.absX, ss.seg.absY = box.AbsX, box.AbsY
				ss.seg.ctx.xfIdx, ss.seg.ctx.clipIdx = scCtx.xfIdx, scCtx.clipIdx
				ss.seg.orderIdx = uint32(len(ws.batch.Order))
				ws.batch.Order = append(ws.batch.Order, rt.OrderEntry{ID: ss.seg.segID, DX: dx, DY: dy, BaseXF: scCtx.xfIdx, BaseClip: scCtx.clipIdx})
				ws.chromeMark = v.enc.MarkSegment()
				hdr.Flags |= nodeFlagEmitted
				return false
			}
		}

		// Must encode this scope cleanly. Flush chrome before it, check whether it ends up being a true leaf.
		if ss.seg.ctx.xfIdx == 0 && ss.segHasBounds && !ws.batch.FullDamage && (hdr.Dirty&(nodeDirtySubtreeEmit|nodeDirtyEmitSelf) != 0 || box.AbsX != ss.seg.absX || box.AbsY != ss.seg.absY) {
			ws.batch.DamageRects = append(ws.batch.DamageRects, ss.segBounds)
		}
		v.flushChrome(ws, false)
		startScopes, startOrder, svgStart, mark := v.childScopeCounter, len(ws.batch.Order), v.svgEmitCount, v.enc.MarkSegment()
		childSkipped := v.emitChildrenZ(id, ws, effZ, hasClip, clip)
		canRetainLeaf := v.childScopeCounter == startScopes && len(ws.batch.Order) == startOrder && v.enc.CurrentSpan() == 0 && v.svgEmitCount == svgStart && len(ws.snap.Scene.LayerOps) == mark.LayerOpStart && len(ws.snap.Scene.Spans) == mark.SpanStart
		if canRetainLeaf {
			if ss.seg.segID == 0 {
				ss.seg.segID = v.allocSegID()
			}
			nb, hasNB := rt.ComputeRangeScreenBounds(&ws.snap.Scene, int(mark.ItemStart), mark.LayerOpStart)
			lb, hasLB := rt.ComputeRangeLocalBounds(&ws.snap.Scene, int(mark.ItemStart))
			delta := ws.batch.AcquireDelta(ss.seg.segID)
			v.enc.FinishSegment(mark, ss.seg.segID, box.AbsX, box.AbsY, ws.devOn, delta)
			delta.Dynamic = true
			if !ws.batch.FullDamage && (hdr.Dirty&(nodeDirtySubtreeEmit|nodeDirtyEmitSelf) != 0 || !ss.segHasBounds || box.AbsX != ss.seg.absX || box.AbsY != ss.seg.absY) {
				if scCtx.xfIdx != 0 {
					ss.seg.queueLocalDamage(delta, lb, hasLB)
				} else if hasNB {
					ws.batch.DamageRects = append(ws.batch.DamageRects, nb)
				}
			}
			ss.seg.ctx = scCtx
			ss.seg.valid = true
			ss.segOriginX, ss.segOriginY = box.AbsX, box.AbsY
			ss.seg.absX, ss.seg.absY = box.AbsX, box.AbsY
			ss.segZ = effZ
			ss.segSkipped = childSkipped
			ss.segAccessOn, ss.seg.devOn = ws.accessOn, ws.devOn
			ss.segCanShift = delta.CanShift
			ss.segBounds, ss.segHasBounds = nb, hasNB
			ss.seg.localBnds, ss.seg.hasLocal = lb, hasLB
			ss.segInsideClip = !scCtx.axisClip || !hasNB || rectContainsRect(clip, nb)
			ss.seg.orderIdx = uint32(len(ws.batch.Order))
			ws.batch.Order = append(ws.batch.Order, rt.OrderEntry{ID: ss.seg.segID, BaseXF: scCtx.xfIdx, BaseClip: scCtx.clipIdx})
			ws.chromeMark = v.enc.MarkSegment()
		} else {
			ss.seg.retire(&ws.batch.Deletes)
			ss.segHasBounds = false
		}
		hdr.Flags |= nodeFlagEmitted
		hdr.Dirty &^= nodeDirtySubtreeEmit | nodeDirtyEmitSelf
		return childSkipped
	}
	if hdr.Kind == nodeScope && hdr.OwnedScope >= 2 && int(hdr.OwnedScope) < len(v.scopes) {
		if ss := &v.scopes[hdr.OwnedScope]; ss.seg.valid || ss.seg.segID != 0 {
			ss.seg.retire(&ws.batch.Deletes)
			ss.segHasBounds = false
		}
	}
	if !exiting && hdr.Kind == nodeText && hdr.SparseMask&sparseSticky == 0 && v.enc.CurrentSpan() == 0 && !ws.accessOn {
		if tx := v.nodeText(id); v.isPureRetainedTextLeaf(id, st, vis, hdr, tx) {
			v.childScopeCounter++
			scCtx := v.captureSegEmitCtx(ws.snap, ws.scale, hasClip, clip, ws.dynamicXFDepth > 0, ws.dynamicScaleDepth > 0)
			col := resolveFgRGBA(vis)
			var insets Edge
			if st.Pad != (Edge{}) || vis.HasBorder {
				insets = v.nodeContentInsets(id, v.effectiveDir(id) == DirRTL)
			}
			ox, oy := box.AbsX+insets.Left, box.AbsY+insets.Top
			contentW := max(box.Rect[2]-insets.Left-insets.Right, 0)
			clean := hdr.Dirty&(nodeDirtySubtreeEmit|nodeDirtyEmitSelf) == 0 && tx.segLayout == tx.layout && tx.segW == box.Rect[2]
			if clean && tx.seg.ctxMatches(&scCtx, ws.devOn, hasClip, clip) && tx.seg.absX == box.AbsX && tx.seg.absY == box.AbsY && tx.segCol == col {
				v.reuseRetainedSeg(&tx.seg, ws, &scCtx, hdr)
				return false
			}
			v.flushChrome(ws, false)
			if tx.seg.segID == 0 {
				tx.seg.segID = v.allocSegID()
			}
			mark := v.enc.MarkSegment()
			if tx.str != "" {
				if tx.layout == nil && v.textSys != nil {
					tx.layout = v.textSys.LayoutFrom(nil, v.textParamsForRTL(tx, contentW, v.effectiveDir(id) == DirRTL))
				}
				_ = v.emitShapedTextLayout(ws.snap, tx.layout, ox, oy, col, hasClip, clip, ws.dynamicScaleDepth > 0)
			}
			if ws.devOn {
				for idx := int(mark.ItemStart); idx < len(ws.snap.Scene.Items); idx++ {
					v.tagDevItemNode(ws.snap, uint32(idx), uint64(id))
				}
			}
			nb, hasNB := rt.ComputeRangeLocalBounds(&ws.snap.Scene, int(mark.ItemStart))
			delta := ws.batch.AcquireDelta(tx.seg.segID)
			v.enc.FinishSegment(mark, tx.seg.segID, box.AbsX, box.AbsY, ws.devOn, delta)
			delta.Dynamic = true
			if !ws.batch.FullDamage && (!clean || tx.seg.absX != box.AbsX || tx.seg.absY != box.AbsY) {
				tx.seg.queueLocalDamage(delta, nb, hasNB)
			}
			tx.seg.ctx = scCtx
			tx.segCol, tx.seg.absX, tx.seg.absY = col, box.AbsX, box.AbsY
			tx.seg.localBnds, tx.seg.hasLocal, tx.seg.valid, tx.seg.devOn = nb, hasNB, true, ws.devOn
			tx.segLayout, tx.segW = tx.layout, box.Rect[2]
			tx.seg.orderIdx = uint32(len(ws.batch.Order))
			ws.batch.Order = append(ws.batch.Order, rt.OrderEntry{ID: tx.seg.segID, BaseXF: scCtx.xfIdx, BaseClip: scCtx.clipIdx})
			ws.chromeMark = v.enc.MarkSegment()
			hdr.Flags |= nodeFlagEmitted
			hdr.Dirty &^= nodeDirtySubtreeEmit | nodeDirtyEmitSelf
			return false
		}
	}
	if hdr.Kind == nodeText {
		if tx := v.nodeText(id); tx != nil && tx.doc == nil && (tx.seg.valid || tx.seg.segID != 0) {
			tx.seg.retire(&ws.batch.Deletes)
		}
	}
	if !exiting && hdr.Kind == nodeBox && hdr.SparseMask&sparseSticky == 0 && v.enc.CurrentSpan() == 0 {
		if ds := v.draws[id]; v.isPureRetainedDrawLeaf(id, st, vis, hdr, ds) {
			v.childScopeCounter++
			scCtx := v.captureSegEmitCtx(ws.snap, ws.scale, hasClip, clip, ws.dynamicXFDepth > 0, ws.dynamicScaleDepth > 0)
			clean := hdr.Dirty&(nodeDirtySubtreeEmit|nodeDirtyEmitSelf) == 0 && ds.segRect == box.Rect
			if clean && ds.seg.ctxMatches(&scCtx, ws.devOn, hasClip, clip) && ds.seg.absX == box.AbsX && ds.seg.absY == box.AbsY {
				v.reuseRetainedSeg(&ds.seg, ws, &scCtx, hdr)
				return false
			}
			v.flushChrome(ws, false)
			if ds.seg.segID == 0 {
				ds.seg.segID = v.allocSegID()
			}
			v.emitDrawLeafSegment(id, hdr, ws.batch, ws.snap, box, vis, ds, !ws.batch.FullDamage && (!clean || ds.seg.absX != box.AbsX || ds.seg.absY != box.AbsY), ws.devOn, false)
			ds.seg.ctx = scCtx
			ds.seg.orderIdx = uint32(len(ws.batch.Order))
			ws.batch.Order = append(ws.batch.Order, rt.OrderEntry{ID: ds.seg.segID, BaseXF: scCtx.xfIdx, BaseClip: scCtx.clipIdx})
			ws.chromeMark = v.enc.MarkSegment()
			hdr.Flags |= nodeFlagEmitted
			hdr.Dirty &^= nodeDirtySubtreeEmit | nodeDirtyEmitSelf
			return false
		}
	}
	if ds := v.draws[id]; ds != nil && (ds.seg.valid || ds.seg.segID != 0) {
		ds.seg.retire(&ws.batch.Deletes)
	}
	if hdr.Kind == nodeScope && hdr.OwnedScope >= 2 {
		v.childScopeCounter++
	}
	hdr.Flags |= nodeFlagEmitted
	hdr.Dirty &^= nodeDirtySubtreeEmit | nodeDirtyEmitSelf

	// 1. Optional Sticky L1 Transform Clamp + Transform (static 2D/3D, animated Float channels, or FLIP).
	pushedStickyXF := false
	if hdr.SparseMask&sparseSticky != 0 {
		if stickyOpts, okSticky := v.stickies[id]; okSticky {
			scrollID, hasX, offX, minDX, maxDX, hasY, offY, minDY, maxDY := v.resolveStickyClamp(id, stickyOpts)
			if scrollID != 0 && (hasX || hasY) {
				if sNode := v.scrolls[scrollID]; sNode != nil {
					sChX, sChY := ensureScrollChannels(v, scrollID, sNode)
					if (hasX && sChX.Valid()) || (hasY && sChY.Valid()) {
						pushedStickyXF = true
						parXFIdx := v.enc.CurrentTransform()
						sOX, sOY := v.scrollOffsetForLayout(scrollID)
						var initDX, initDY, fX, fY float32
						if hasX {
							initDX = min(max(sOX+offX, minDX), maxDX)
							fX = 1
						}
						if hasY {
							initDY = min(max(sOY+offY, minDY), maxDY)
							fY = 1
						}
						stickyT2 := scene.Transform2D{1, 0, 0, 1, initDX, initDY}
						sxfIdx := v.enc.PushLocalTransform2D(stickyT2, false)
						v.enc.PushDynamicScope(true, false)
						ws.dynamicXFDepth++
						v.enc.BindChannel(rt.ChannelBind{
							TargetKind:    rt.TargetTransform2D,
							HasSticky:     true,
							Channel:       sChX,
							ChannelY:      sChY,
							TargetSlot:    uint32(sxfIdx),
							ParentXF:      parXFIdx,
							BaseTransform: scene.Transform2D{1, 0, 0, 1, 0, 0},
							FromScalar:    [4]float32{offX, minDX, maxDX, fX},
							ToScalar:      [4]float32{offY, minDY, maxDY, fY},
							Bounds:        rect,
							NodeID:        uint64(id),
						})
					}
				}
			}
		}
	}
	pushedXF := false
	pushedXF2 := false
	pushedDynamicXF := false
	pushedDynamicScale := false
	var xfIdx uint16
	var tr *transformNodeState
	if vis.HasTransform {
		tr = v.transforms[id]
	}
	var opCh rt.ChannelID
	opVal, hasOpCh := float32(1), false
	if tr != nil && tr.chOpacity.handle != 0 {
		if ch, val, ok := v.resolveFloatChannel(tr.chOpacity, &v.ctx); ok {
			opCh, opVal, hasOpCh = ch, val, true
		}
	}
	hasXF := tr != nil && (tr.hasMat4 || tr.tx != 0 || tr.ty != 0 || tr.hasScale || tr.hasRot || tr.chX.handle != 0 || tr.chY.handle != 0 || tr.chSX.handle != 0 || tr.chSY.handle != 0 || tr.chRot.handle != 0)
	childHasClip, childClip := hasClip, clip
	if hasXF || vis.HasFLIP || pushedStickyXF {
		childHasClip = false
	} else if hasClip && !vis.HasExport && !st.HasScroll && hdr.Flags&(nodeFlagFloat|nodeFlagPortal|nodeFlagAnchor|nodeFlagViewport) == 0 && (!ws.accessOn || hdr.Flags&nodeFlagAccess == 0) && box.Rect[2] > 0 && box.Rect[3] > 0 {
		pw, ph := float64(max(box.Rect[2], box.ContentW)), float64(max(box.Rect[3], box.ContentH))
		pad := 8.0
		if vis.HasShadow {
			pad = 64.0
		}
		if rect.X+pw+pad <= clip.X || rect.X-pad >= clip.X+clip.W || rect.Y+ph+pad <= clip.Y || rect.Y-pad >= clip.Y+clip.H {
			return true
		}
	}
	if hasXF || vis.HasFLIP {
		pushedXF = true
		dmgRect := v.expandVisualDamageBounds(id, vis, rect)
		parXFIdx := v.enc.CurrentTransform()
		if tr != nil && tr.hasMat4 {
			m4 := tr.mat4
			if tr.hasOrigin {
				ox, oy := box.AbsX+box.Rect[2]*tr.ox, box.AbsY+box.Rect[3]*tr.oy
				m4 = conjugateMat4Origin(m4, ox, oy)
			}
			xfIdx = v.enc.PushLocalTransformMat4(m4, false)
			ws.dynamicScaleDepth++
			pushedDynamicScale = true
			has2DOps := vis.HasFLIP || tr.tx != 0 || tr.ty != 0 || tr.hasScale || tr.hasRot ||
				tr.chX.handle != 0 || tr.chY.handle != 0 || tr.chSX.handle != 0 || tr.chSY.handle != 0 || tr.chRot.handle != 0
			if has2DOps {
				if ws.dynamicXFDepth > 0 && parXFIdx != 0 {
					v.enc.BindChannel(rt.ChannelBind{TargetKind: rt.TargetTransform3D, TargetSlot: uint32(xfIdx), ParentXF: parXFIdx, Bounds: dmgRect, NodeID: uint64(id)})
				}
				parXFIdx = xfIdx
				pushedXF2 = true
				t2, baseT2 := buildLocalTransform2D(tr, box)
				xf2 := v.enc.PushLocalTransform2D(t2, false)
				boundCh, boundScaleRot := v.bindTransformChannels(id, xf2, parXFIdx, baseT2, box, dmgRect, tr)
				_ = boundScaleRot
				if vis.HasFLIP {
					v.bindFLIPChannel(id, xf2, parXFIdx, t2, vis, dmgRect)
				} else if !boundCh && parXFIdx != 0 && ws.dynamicXFDepth > 0 {
					v.enc.BindChannel(rt.ChannelBind{TargetKind: rt.TargetTransform2D, TargetSlot: uint32(xf2), ParentXF: parXFIdx, BaseTransform: t2, Bounds: dmgRect})
				}
				if boundCh || vis.HasFLIP {
					pushedDynamicXF = true
					ws.dynamicXFDepth++
					v.enc.PushDynamicScope(true, false)
				}
			} else if ws.dynamicXFDepth > 0 && parXFIdx != 0 {
				v.enc.BindChannel(rt.ChannelBind{TargetKind: rt.TargetTransform3D, TargetSlot: uint32(xfIdx), ParentXF: parXFIdx, Bounds: dmgRect, NodeID: uint64(id)})
			}
		} else {
			t2, baseT2 := buildLocalTransform2D(tr, box)
			xfIdx = v.enc.PushLocalTransform2D(t2, false)
			boundCh, boundScaleRot := false, false
			if tr != nil {
				boundCh, boundScaleRot = v.bindTransformChannels(id, xfIdx, parXFIdx, baseT2, box, dmgRect, tr)
			}
			if boundScaleRot {
				pushedDynamicScale = true
				ws.dynamicScaleDepth++
			}
			if vis.HasFLIP {
				v.bindFLIPChannel(id, xfIdx, parXFIdx, t2, vis, dmgRect)
			} else if !boundCh && parXFIdx != 0 && ws.dynamicXFDepth > 0 {
				v.enc.BindChannel(rt.ChannelBind{TargetKind: rt.TargetTransform2D, TargetSlot: uint32(xfIdx), ParentXF: parXFIdx, BaseTransform: t2, Bounds: dmgRect})
			}
			if boundCh || vis.HasFLIP {
				pushedDynamicXF = true
				ws.dynamicXFDepth++
				v.enc.PushDynamicScope(true, false)
			}
		}
	}

	// 2. Optional Layer Isolation / Blend / Mask / Effect / Filters / Backdrop / Export.
	in := v.nodeInteractIf(id)
	var fBlur, bdExtraBlur float32
	var fCF, bdCF [4]float32
	var fHasCF, bdHasCF bool
	if hdr.SparseMask&sparseFilter != 0 {
		if flt, ok := v.filters[id]; ok {
			if len(flt.filters) > 0 {
				fBlur, fCF, fHasCF = resolveFilterChain(flt.filters)
			}
			if len(flt.backdrop) > 0 {
				bdExtraBlur, bdCF, bdHasCF = resolveFilterChain(flt.backdrop)
			}
		}
	}
	effBlur := vis.BlurRadius
	if fBlur > 0 {
		if effBlur > 0 {
			effBlur = float32(math.Hypot(float64(effBlur), float64(fBlur)))
		} else {
			effBlur = fBlur
		}
	}
	effCF, hasEffCF := composeColorFilters(vis.ColorFilter, fCF, vis.HasColorFilter, fHasCF)
	effBackdropBlur := vis.BackdropBlur
	if bdExtraBlur > 0 {
		if effBackdropBlur > 0 {
			effBackdropBlur = float32(math.Hypot(float64(effBackdropBlur), float64(bdExtraBlur)))
		} else {
			effBackdropBlur = bdExtraBlur
		}
	}
	backdropActive := (effBackdropBlur > 0 || bdHasCF) && rect.W > 0 && rect.H > 0
	hoverOpacity := !exiting && in != nil && in.hasHover && in.hover.Style.mask&styleOpacity != 0
	leafOp := hasOpCh && !vis.Isolate && hdr.FirstChild == 0 && !vis.HasBorder && !vis.HasShadow && !vis.HasBrush &&
		hdr.Kind != nodeText && v.draws[id] == nil && v.images[id] == nil && v.svgs[id] == nil &&
		vis.HasBg && vis.Mask == MaskNone && effBlur <= 0 && !hasEffCF && !vis.HasExport && !backdropActive && !hoverOpacity
	pushedExport := vis.HasExport
	pushedEffectLayer := vis.Isolate || (!leafOp && ((vis.HasOpacity && vis.Opacity < 0.999) || hasOpCh || hoverOpacity)) || effBlur > 0 || hasEffCF || vis.Mask != MaskNone
	pushedMaskLayer := vis.Mask != MaskNone
	anyOuterLayer := pushedExport || pushedEffectLayer || pushedMaskLayer

	if backdropActive {
		backdropBounds := rect
		curXF := v.enc.CurrentTransform()
		if curXF != 0 && ws.snap != nil && int(curXF) < len(ws.snap.Scene.Transforms) {
			if pr, okP := scene.ProjectRectH(ws.snap.Scene.Transforms[curXF], rect); okP {
				backdropBounds = pr
			}
		}
		v.enc.PushLayer(scene.LayerOp{
			Kind:          scene.LayerOpBackdrop,
			BlurRadius:    effBackdropBlur,
			EffectPad:     uint16(math.Ceil(float64(effBackdropBlur * 2))),
			ProgDir:       vis.BackdropProgDir,
			ProgStartFrac: vis.BackdropProgStart,
			Bounds:        backdropBounds,
		})
		if opIdx := v.enc.LastLayerOpIdx(); opIdx >= 0 && curXF != 0 {
			v.enc.AddLayerGeo(uint32(opIdx), curXF, rect)
		}
		if anyOuterLayer {
			v.enc.PopLayer()
		}
	}
	projectLayerBounds := func() (geom.RectF, uint16) {
		lb := rect
		curXF := v.enc.CurrentTransform()
		if curXF != 0 && ws.snap != nil && int(curXF) < len(ws.snap.Scene.Transforms) && rect.W > 0 && rect.H > 0 {
			if pr, okP := scene.ProjectRectH(ws.snap.Scene.Transforms[curXF], rect); okP {
				lb = pr
			}
		}
		return lb, curXF
	}
	if pushedExport {
		layerBounds, _ := projectLayerBounds()
		v.enc.PushLayer(scene.LayerOp{
			Kind: scene.LayerOpExport, ExportOnly: vis.ExportOnly, ExportID: vis.ExportID, Opacity: 1, Bounds: layerBounds,
		})
	}
	if pushedEffectLayer {
		layerBounds, curXF := projectLayerBounds()
		initOpacity := vis.Opacity
		if hasOpCh {
			initOpacity = clamp01(opVal)
		} else if !vis.HasOpacity {
			initOpacity = 1
		}
		op := scene.LayerOp{
			Kind: scene.LayerOpPush, Blend: vis.Blend,
			EffectPad: uint16(math.Ceil(float64(effBlur * 2))), Opacity: initOpacity, BlurRadius: effBlur, ColorFilter: effCF, Bounds: layerBounds,
		}
		v.enc.PushLayer(op)
		if opIdx := v.enc.LastLayerOpIdx(); opIdx >= 0 {
			if curXF != 0 && rect.W > 0 && rect.H > 0 {
				v.enc.AddLayerGeo(uint32(opIdx), curXF, rect)
			}
			if hasOpCh && !leafOp {
				v.enc.BindChannel(rt.ChannelBind{TargetKind: rt.TargetLayerOpacity, Channel: opCh, TargetSlot: uint32(opIdx), Bounds: layerBounds, NodeID: uint64(id)})
			} else if hoverOpacity {
				hoverStiff := float32(in.hover.Spring.Stiffness)
				if in.hover.Spring.Instant {
					hoverStiff = 0
				}
				v.enc.BindChannel(rt.ChannelBind{
					TargetKind: rt.TargetLayerOpacity, EventMask: rt.EventHover,
					TargetSlot: uint32(opIdx), NodeID: uint64(id), NodeGen: hdr.Gen,
					FromScalar: [4]float32{initOpacity}, ToScalar: [4]float32{clamp01(in.hover.Style.opacity)},
					SpringStiffness: hoverStiff, SpringDamping: float32(in.hover.Spring.Damping), SpringMass: 1, Bounds: layerBounds,
				})
			}
		}
	}
	if pushedMaskLayer {
		layerBounds, curXF := projectLayerBounds()
		v.enc.PushLayer(scene.LayerOp{Kind: scene.LayerOpMaskBegin, Mask: vis.Mask, Opacity: 1, Bounds: layerBounds})
		if opIdx := v.enc.LastLayerOpIdx(); opIdx >= 0 && curXF != 0 && rect.W > 0 && rect.H > 0 {
			v.enc.AddLayerGeo(uint32(opIdx), curXF, rect)
		}
	}
	if backdropActive {
		extra0, rFl := rt.PackRadii4(vis.Radii)
		fl := rFl | cornerStyleFlags(hdr.CornerStyle)
		rx, ry, rw, rh := float32(rect.X), float32(rect.Y), float32(rect.W), float32(rect.H)
		if bdHasCF {
			bdBounds, curXF := projectLayerBounds()
			v.enc.PushLayer(scene.LayerOp{Kind: scene.LayerOpPush, Opacity: 1, ColorFilter: bdCF, Bounds: bdBounds})
			if opIdx := v.enc.LastLayerOpIdx(); opIdx >= 0 && curXF != 0 {
				v.enc.AddLayerGeo(uint32(opIdx), curXF, rect)
			}
		}
		v.enc.EmitItem(scene.KindBackdrop, 0, 0, scene.PackXFFlags(v.enc.CurrentTransform(), fl),
			[4]float32{rx, ry, rw, rh}, [4]float32{}, [4]float32{effBackdropBlur, vis.BackdropProgDir[0], vis.BackdropProgDir[1], vis.BackdropProgStart}, extra0,
			[4]float32{rx, ry, rx + rw, ry + rh}, scene.BucketUnified)
		if bdHasCF {
			v.enc.PopLayer()
		}
		if !anyOuterLayer {
			v.enc.PopLayer()
		}
	}

	itemStartNode := len(ws.snap.Scene.Items)
	// 3. Node own outer chrome (outer drop shadows, Fill, Brush, Border, Hover).
	v.emitBoxShadows(id, hdr, vis, rect, false)
	var hoverBorder *borderSpec
	if !exiting && in != nil && in.hasHover && in.hover.Style.mask&styleBorder != 0 {
		hoverBorder = &in.hover.Style.border
	}
	bgItem, borderItem := v.emitBoxSurface(id, hdr, ws.snap, vis, rect, leafOp, opVal, hoverBorder, ws.devOn)
	if bgItem.Gen != 0 && !vis.HasBrush && (vis.HasBg || vis.HasBorder) {
		col := vis.BgRGBA
		if !vis.HasBg {
			col = [4]float32{}
		}
		if leafOp {
			v.enc.BindChannel(rt.ChannelBind{TargetKind: rt.TargetParamColor, Channel: opCh, ItemSlot: bgItem.Slot, ToColor: col, Bounds: rect})
		} else if cb, ok := v.colorBinds[id]; ok && cb.bg.handle != 0 {
			if ch, fromC, toC, okCh := v.resolveColorChannel(cb.bg, &v.ctx); okCh {
				v.enc.BindChannel(rt.ChannelBind{TargetKind: rt.TargetParamColor, Channel: ch, ItemSlot: bgItem.Slot, FromColor: fromC, ToColor: toC, Bounds: rect})
			}
		}
	}

	if !exiting && in != nil && in.hasHover {
		hoverStiff := float32(in.hover.Spring.Stiffness)
		if in.hover.Spring.Instant {
			hoverStiff = 0
		}
		hoverDamp := float32(in.hover.Spring.Damping)
		if in.hover.Style.mask&styleBg != 0 && !vis.HasBrush && rect.W > 0 && rect.H > 0 {
			if bgItem.Gen == 0 {
				bgItem = v.enc.FillRectBorderFlags(rect, vis.Radii, [4]float32{}, 0, [4]float32{}, 0, scene.KindRect, cornerStyleFlags(hdr.CornerStyle), scene.BucketUnified)
				if ws.devOn && bgItem.Gen != 0 {
					v.tagDevItemNode(ws.snap, bgItem.Slot, uint64(id))
				}
			}
			if bgItem.Gen != 0 {
				baseBg := [4]float32{}
				if vis.HasBg {
					baseBg = vis.BgRGBA
				}
				v.enc.BindTransientHover(bgItem, uint64(id), hdr.Gen, 0, baseBg, in.hover.Style.bg.Premul(), rect, hoverStiff, hoverDamp)
			}
		}
		if hoverBorder != nil && borderItem.Gen != 0 {
			baseBorderCol := [4]float32{}
			if vis.HasBorder {
				if b, ok := v.borders[id]; ok && b.active() {
					baseBorderCol = b.Color.Premul()
				}
			}
			d := hoverDamp
			if hoverStiff > 0 && d <= 0 {
				d = 34
			}
			v.enc.BindChannel(rt.ChannelBind{
				TargetKind: rt.TargetBorderColor, EventMask: rt.EventHover, ItemSlot: borderItem.Slot,
				NodeID: uint64(id), NodeGen: hdr.Gen,
				FromColor: baseBorderCol, ToColor: hoverBorder.Color.Premul(),
				SpringStiffness: hoverStiff, SpringDamping: d, SpringMass: 1, Bounds: rect,
			})
		}
	}
	if !exiting && tr != nil && (tr.chW.handle != 0 || tr.chH.handle != 0) && (bgItem.Gen != 0 || borderItem.Gen != 0) {
		chW, _, okW := v.resolveFloatChannel(tr.chW, &v.ctx)
		chH, _, okH := v.resolveFloatChannel(tr.chH, &v.ctx)
		if okW || okH {
			bindSizeFor := func(it rt.ItemHandle) {
				if it.Gen == 0 || int(it.Slot) >= len(ws.snap.Scene.Items) {
					return
				}
				si := &ws.snap.Scene.Items[it.Slot]
				v.enc.BindChannel(rt.ChannelBind{
					TargetKind: rt.TargetRectSize,
					NodeID:     uint64(id),
					NodeGen:    hdr.Gen,
					Channel:    chW,
					ChannelY:   chH,
					ItemSlot:   it.Slot,
					FromScalar: [4]float32{si.Geom[2] - float32(rect.W), si.Geom[3] - float32(rect.H)},
					Bounds:     v.expandVisualDamageBounds(id, vis, rect),
				})
			}
			bindSizeFor(bgItem)
			if borderItem.Gen != 0 && borderItem.Slot != bgItem.Slot {
				bindSizeFor(borderItem)
			}
		}
	}

	// Register spatial Hit / Scroll regions BEFORE pushing this node's own border-inset
	// clip or scroll content transform so border pixels and HitSlop work cleanly.
	hitFlags := hit.NodeFlags(hdr.HitFlags)
	if hdr.ZOrder != 0 || minZ != 0 {
		hitFlags |= hit.FlagExplicitZ
	}
	if in != nil && in.hasInput && in.input.OnScroll != nil {
		hitFlags |= hit.FlagScrollHandler
	}
	var scrollChX, scrollChY rt.ChannelID
	var scrollNode *scrollNodeState
	if st.HasScroll {
		if scrollNode = v.scrolls[id]; scrollNode != nil {
			scrollChX, scrollChY = ensureScrollChannels(v, id, scrollNode)
			if !exiting {
				v.enc.AddHit(hit.Region{
					NodeID:     uint64(id),
					Gen:        hdr.Gen,
					Bounds:     rect,
					Radii:      vis.Radii,
					HitSlop:    box.HitSlop,
					Cursor:     hdr.Cursor,
					Flags:      hitFlags | hit.FlagScrollable,
					ZOrder:     effZ,
					ScrollChX:  uint32(scrollChX),
					ScrollChY:  uint32(scrollChY),
					HasHandler: in != nil,
				})
			}
		}
	} else if !exiting && (hitFlags != 0 || in != nil) {
		hasHandler := in != nil && (in.hasInput || in.onClick != nil || in.onPointerDown != nil || in.onHover != nil || in.onKeyDown != nil || in.onFocus != nil || in.onBlur != nil || in.focusable)
		v.enc.AddHit(hit.Region{
			NodeID:     uint64(id),
			Gen:        hdr.Gen,
			Bounds:     rect,
			Radii:      vis.Radii,
			HitSlop:    box.HitSlop,
			Cursor:     hdr.Cursor,
			Flags:      hitFlags,
			ZOrder:     effZ,
			HasHandler: hasHandler,
		})
	}

	// 4. Optional Clip (explicit ClipMode or Scroll container viewport clip), inset shadows, Custom Draw, SVG/Image, Text.
	pushedClip := false
	if hdr.ClipMode != ClipNone || st.HasScroll {
		pushedClip = true
		var clipFlags uint32
		radii := vis.Radii
		cx, cy, cw, ch := box.AbsX, box.AbsY, box.Rect[2], box.Rect[3]
		var bt, br, bb, bl float32
		if vis.HasBorder {
			if b, ok := v.borders[id]; ok && b.active() {
				if b.Sides != ([4]float32{}) {
					bt, br, bb, bl = max(b.Sides[0], 0), max(b.Sides[1], 0), max(b.Sides[2], 0), max(b.Sides[3], 0)
				} else if b.Width > 0 {
					bt, br, bb, bl = b.Width, b.Width, b.Width, b.Width
				}
				cx += bl
				cy += bt
				cw = max(cw-bl-br, 0)
				ch = max(ch-bt-bb, 0)
			}
		}
		if hdr.ClipMode == ClipRect || (hdr.ClipMode == ClipNone && st.HasScroll) {
			radii = [4]float32{}
		} else {
			if bl > 0 || bt > 0 || br > 0 || bb > 0 {
				radii = [4]float32{
					max(radii[0]-max(bl, bt), 0),
					max(radii[1]-max(br, bt), 0),
					max(radii[2]-max(br, bb), 0),
					max(radii[3]-max(bl, bb), 0),
				}
			}
			if hdr.CornerStyle == CornerContinuous {
				clipFlags |= uint32(scene.ClipFlagSquircle)
			} else if hdr.CornerStyle == CornerBevel {
				clipFlags |= uint32(scene.ClipFlagBevel)
			}
			if radii[0] == radii[1] && radii[1] == radii[2] && radii[2] == radii[3] {
				clipFlags |= uint32(scene.ClipFlagUniform)
			}
		}
		v.enc.PushClipRect([4]float32{cx, cy, cw, ch}, radii, clipFlags)
	}

	v.emitBoxShadows(id, hdr, vis, rect, true)

	textItemStart, textItemEnd := uint32(0), uint32(0)
	if hdr.Kind == nodeText {
		if ws.devOn {
			itemEndPre := len(ws.snap.Scene.Items)
			for uint32(len(ws.snap.DevItemToNode)) < uint32(itemEndPre) {
				ws.snap.DevItemToNode = append(ws.snap.DevItemToNode, 0)
			}
			for idx := itemStartNode; idx < itemEndPre; idx++ {
				ws.snap.DevItemToNode[idx] = uint64(id)
			}
			itemStartNode = itemEndPre
		}
		var txtSkipped bool
		textItemStart, textItemEnd, txtSkipped = v.emitTextNode(id, ws, box, st, vis, childHasClip, childClip)
		if ws.devOn && len(ws.snap.Scene.Items) < itemStartNode {
			itemStartNode = 0
		}
		if txtSkipped {
			skipped = true
		}
		if textItemEnd > textItemStart {
			if cb, ok := v.colorBinds[id]; ok && cb.fg.handle != 0 {
				if ch, fromC, toC, okCh := v.resolveColorChannel(cb.fg, &v.ctx); okCh {
					for slot := textItemStart; slot < textItemEnd; slot++ {
						v.enc.BindChannel(rt.ChannelBind{TargetKind: rt.TargetParamColor, Channel: ch, ItemSlot: slot, FromColor: fromC, ToColor: toC, Bounds: rect})
					}
				}
			}
			if !exiting && in != nil && in.hasHover && in.hover.Style.mask&styleFg != 0 {
				hoverStiff := float32(in.hover.Spring.Stiffness)
				if in.hover.Spring.Instant {
					hoverStiff = 0
				}
				hoverDamp := float32(in.hover.Spring.Damping)
				baseFg := resolveFgRGBA(vis)
				hoverFg := in.hover.Style.fg.Premul()
				for slot := textItemStart; slot < textItemEnd; slot++ {
					v.enc.BindTransientHover(rt.ItemHandle{Slot: slot, Gen: uint32(v.snapGen)}, uint64(id), hdr.Gen, 0, baseFg, hoverFg, rect, hoverStiff, hoverDamp)
				}
			}
		}
	}
	ds := v.draws[id]
	if ds != nil && ds.fn != nil {
		ds.fn(v.prepareCanvas(ws.snap), rect)
	}
	if im := v.images[id]; im != nil {
		v.emitImageNode(id, rect, im)
	}
	if sv := v.svgs[id]; sv != nil {
		v.emitSVGNode(ws.snap, rect, sv)
	}
	if ws.devOn {
		itemEndNode := len(ws.snap.Scene.Items)
		for uint32(len(ws.snap.DevItemToNode)) < uint32(itemEndNode) {
			ws.snap.DevItemToNode = append(ws.snap.DevItemToNode, 0)
		}
		for idx := itemStartNode; idx < itemEndNode; idx++ {
			ws.snap.DevItemToNode[idx] = uint64(id)
		}
	}

	// 5. Scroll content transform, DropTarget, HoverChannel, Anchor, Viewport & Lazy Accessibility.
	if ws.devOn {
		v.devRecordNodeWorldBounds(id, v.enc.CurrentTransform(), ws.snap.Scene.Transforms, rect)
	}
	prevScrollID, prevScrollBaseClip := ws.curScrollID, ws.curScrollBaseClip
	var scrollOX, scrollOY, scrollOverscan float32
	pushedScrollXF := false
	if st.HasScroll && scrollNode != nil {
		sn := scrollNode
		if scrollChX.Valid() || scrollChY.Valid() {
			pushedScrollXF = true
			parXFIdx := v.enc.CurrentTransform()
			baseScroll := scene.Transform2D{1, 0, 0, 1, 0, 0}
			sxf := v.enc.PushLocalTransform2D(baseScroll, true)
			v.enc.PushDynamicScope(true, false)
			var axX, axY float32
			if scrollChX.Valid() {
				axX = -1
			}
			if scrollChY.Valid() {
				axY = -1
			}
			v.enc.BindChannel(rt.ChannelBind{
				TargetKind:    rt.TargetTransform2D,
				Channel:       scrollChX,
				ChannelY:      scrollChY,
				TargetSlot:    uint32(sxf),
				ParentXF:      parXFIdx,
				BaseTransform: baseScroll,
				AxisX:         axX,
				AxisY:         axY,
				Bounds:        rect,
			})
			ws.dynamicXFDepth++
		}
		scrollOX, scrollOY = v.scrollOffsetForLayout(id)
		if !ws.batch.FullDamage && v.hasEmittedOnce && (scrollOX != sn.lastEmitScrollX || scrollOY != sn.lastEmitScrollY) {
			ws.batch.DamageRects = append(ws.batch.DamageRects, rect)
		}
		sn.lastEmitScrollX, sn.lastEmitScrollY = scrollOX, scrollOY
		scrollBase := rect
		if childHasClip && rect.W > 0 && rect.H > 0 {
			scrollBase = rectIntersectClip(childClip, rect)
		}
		ws.curScrollID = id
		ws.curScrollBaseClip = scrollBase
		if hdr.Flags&nodeFlagViewport != 0 {
			childHasClip = false
		} else if childHasClip && rect.W > 0 && rect.H > 0 {
			axes := sn.opts.Axes
			if axes == ScrollNone {
				axes = ScrollVertical
			}
			var ovX, ovY float64
			if axes&ScrollHorizontal != 0 {
				ovX = max(rect.W*2, 1024)
			}
			if axes&ScrollVertical != 0 {
				ovY = max(rect.H*2, 1024)
			}
			scrollOverscan = float32(max(ovX, ovY))
			childClip = geom.RectF{X: scrollBase.X + float64(scrollOX) - ovX, Y: scrollBase.Y + float64(scrollOY) - ovY, W: scrollBase.W + 2*ovX, H: scrollBase.H + 2*ovY}
		}
	} else if hdr.ClipMode != ClipNone && childHasClip && rect.W > 0 && rect.H > 0 {
		childClip = rectIntersectClip(childClip, rect)
	}
	if !exiting && hdr.SparseMask&sparseDropTarget != 0 {
		if dt, ok := v.dropTargets[id]; ok {
			v.enc.AddDropTarget(uint64(id), hdr.Gen, dt.AcceptFormats)
		}
	}
	if !exiting && hdr.SparseMask&sparseHoverChannel != 0 {
		if hc, ok := v.hoverChannels[id]; ok && hc.ch.Valid() {
			var stiff, damp, mass float32
			if !hc.spec.Instant {
				stiff = float32(hc.spec.Stiffness)
				damp = float32(hc.spec.Damping)
				mass = float32(hc.spec.Mass)
				if stiff <= 0 {
					stiff, damp, mass = 380, 32, 1
				}
			}
			v.enc.BindChannel(rt.ChannelBind{
				TargetKind:      rt.TargetHoverChannel,
				NodeID:          uint64(id),
				NodeGen:         hdr.Gen,
				Channel:         hc.ch,
				SpringStiffness: stiff,
				SpringDamping:   damp,
				SpringMass:      mass,
				Bounds:          rect,
			})
		}
	}

	if hdr.Flags&nodeFlagAnchor != 0 {
		v.enc.AddAnchor(uint64(id), rect, effZ, true)
	}
	if hdr.Flags&nodeFlagViewport != 0 {
		if vpNode := v.viewports[id]; vpNode != nil {
			ov, trig := vpNode.effOverscan, vpNode.triggerPx
			if ov <= 0 {
				ov, trig, _ = viewportPrefetchPolicy(vpNode.opts.Overscan, box.Rect[3])
			}
			v.enc.AddViewport(rt.ViewportWindow{
				ViewportID: vpNode.vpID, ScrollChannelX: scrollChX, ScrollChannelY: scrollChY,
				OriginX: scrollOX, OriginY: vpNode.scrollY, ViewportW: box.Rect[2], ViewportH: box.Rect[3],
				OverscanPx: ov, TriggerThresholdPx: trig, ContentW: box.ContentW, ContentH: vpNode.totalH,
			})
		}
	}
	if ws.accessOn && hdr.Flags&nodeFlagAccess != 0 {
		bounds := rect
		if curXF := v.enc.CurrentTransform(); curXF != 0 && ws.snap != nil && int(curXF) < len(ws.snap.Scene.Transforms) {
			if pr, okP := scene.ProjectRectH(ws.snap.Scene.Transforms[curXF], rect); okP {
				bounds = pr
			}
		}
		if an, ok := v.buildAccessNode(id, rect, bounds, true); ok {
			v.enc.AddAccessNodeAt(an, rect)
		}
	}

	// 6. Emit children (preserving ZOrder / negZ ordering cleanly).
	ws.inExiting = exiting
	childSkipped := v.emitChildrenZ(id, ws, effZ, childHasClip, childClip)
	ws.inExiting = prevExiting
	ws.curScrollID, ws.curScrollBaseClip = prevScrollID, prevScrollBaseClip
	if st.HasScroll {
		if childSkipped && hdr.Flags&nodeFlagViewport == 0 && (scrollChX.Valid() || scrollChY.Valid()) && scrollOverscan > 0 {
			v.enc.AddViewport(rt.ViewportWindow{
				ViewportID: scrollViewportID(id), ScrollChannelX: scrollChX, ScrollChannelY: scrollChY,
				ViewportW: box.Rect[2], ViewportH: box.Rect[3], OverscanPx: scrollOverscan,
				TriggerThresholdPx: scrollPrefetchTrigger(scrollOverscan),
				OriginX: scrollOX, OriginY: scrollOY, ContentW: box.ContentW, ContentH: box.ContentH,
			})
		}
	} else if childSkipped {
		skipped = true
	}

	if pushedScrollXF {
		ws.dynamicXFDepth--
		v.enc.PopDynamicScope(true, false)
		v.enc.PopTransform()
	}
	if ds != nil && ds.overFn != nil {
		overStart := len(ws.snap.Scene.Items)
		ds.overFn(v.prepareCanvas(ws.snap), rect)
		if ws.devOn {
			for idx := overStart; idx < len(ws.snap.Scene.Items); idx++ {
				v.tagDevItemNode(ws.snap, uint32(idx), uint64(id))
			}
		}
	}
	if pushedClip {
		v.enc.PopClip()
	}
	if pushedMaskLayer {
		v.enc.PopLayer()
	}
	if pushedEffectLayer {
		v.enc.PopLayer()
	}
	if pushedExport {
		v.enc.PopLayer()
	}
	if pushedXF {
		if pushedDynamicXF {
			ws.dynamicXFDepth--
			v.enc.PopDynamicScope(true, false)
		}
		if pushedDynamicScale && ws.dynamicScaleDepth > 0 {
			ws.dynamicScaleDepth--
		}
		if pushedXF2 {
			v.enc.PopTransform()
		}
		v.enc.PopTransform()
	}
	if pushedStickyXF {
		ws.dynamicXFDepth--
		v.enc.PopDynamicScope(true, false)
		v.enc.PopTransform()
	}
	return skipped
}

func mulMat4(a, b [16]float32) [16]float32 {
	var out [16]float32
	for col := range 4 {
		for row := range 4 {
			out[col*4+row] = a[0*4+row]*b[col*4+0] +
				a[1*4+row]*b[col*4+1] +
				a[2*4+row]*b[col*4+2] +
				a[3*4+row]*b[col*4+3]
		}
	}
	return out
}

func conjugateMat4Origin(m [16]float32, ox, oy float32) [16]float32 {
	tPos := [16]float32{1, 0, 0, 0, 0, 1, 0, 0, 0, 0, 1, 0, ox, oy, 0, 1}
	tNeg := [16]float32{1, 0, 0, 0, 0, 1, 0, 0, 0, 0, 1, 0, -ox, -oy, 0, 1}
	return mulMat4(tPos, mulMat4(m, tNeg))
}

func buildLocalTransform2D(tr *transformNodeState, box *LayoutBox) (t2, baseT2 scene.Transform2D) {
	t2, baseT2 = scene.Transform2D{1, 0, 0, 1, 0, 0}, scene.Transform2D{1, 0, 0, 1, 0, 0}
	if tr == nil {
		return t2, baseT2
	}
	sx, sy := tr.sx, tr.sy
	if sx == 0 && !tr.hasScale {
		sx = 1
	}
	if sy == 0 && !tr.hasScale {
		sy = 1
	}
	c, s := float32(1), float32(0)
	if tr.hasRot && tr.rot != 0 {
		c, s = float32(math.Cos(float64(tr.rot))), float32(math.Sin(float64(tr.rot)))
	}
	t2 = scene.Transform2D{c * sx, s * sx, -s * sy, c * sy, tr.tx, tr.ty}
	baseT2 = t2
	if tr.chX.handle != 0 {
		baseT2[4] = 0
	}
	if tr.chY.handle != 0 {
		baseT2[5] = 0
	}
	if tr.hasOrigin && (tr.hasScale || tr.hasRot) {
		ox, oy := box.AbsX+box.Rect[2]*tr.ox, box.AbsY+box.Rect[3]*tr.oy
		t2[4] += ox - (t2[0]*ox + t2[2]*oy)
		t2[5] += oy - (t2[1]*ox + t2[3]*oy)
	}
	return t2, baseT2
}

func (v *View) bindFLIPChannel(id NodeID, xfIdx, parXFIdx uint16, t2 scene.Transform2D, vis *VisualFacet, rect geom.RectF) {
	flipParentKey, flipRelRect := v.flipParentAndRelRect(id, rect)
	cb := rt.ChannelBind{
		TargetKind:    rt.TargetTransform2D,
		TargetSlot:    uint32(xfIdx),
		ParentXF:      parXFIdx,
		BaseTransform: t2,
		FLIPKey:       vis.FLIPKey,
		FLIPParentKey: flipParentKey,
		FLIPRelRect:   flipRelRect,
		HasFLIPSpec:   vis.HasFLIPSpec,
		Bounds:        rect,
	}
	if vis.HasFLIPSpec {
		sp := v.flipSpecs[id]
		cb.SpringStiffness = float32(sp.Stiffness)
		cb.SpringDamping = float32(sp.Damping)
		cb.SpringMass = float32(sp.Mass)
		cb.FLIPInstant = sp.Instant
	}
	v.enc.BindChannel(cb)
}

func (v *View) expandVisualDamageBounds(id NodeID, vis *VisualFacet, rect geom.RectF) geom.RectF {
	out := rect
	if vis == nil || rect.W <= 0 || rect.H <= 0 {
		return out
	}
	if vis.HasBorder {
		if b, ok := v.borders[id]; ok && b.active() && b.Position != BorderInside {
			bw := max(b.Width, max(b.Sides[0], max(b.Sides[1], max(b.Sides[2], b.Sides[3]))))
			if bw > 0 {
				exp := float64(bw)
				if b.Position == BorderCenter {
					exp *= 0.5
				}
				out.X -= exp
				out.Y -= exp
				out.W += exp * 2
				out.H += exp * 2
			}
		}
	}
	if vis.HasShadow {
		for _, sh := range v.shadows[id] {
			if !sh.active() || sh.Inset {
				continue
			}
			pad := float64(math.Ceil(float64(max(sh.Spread, 0) + max(sh.Blur, 0)*2.5)))
			sx0 := rect.X + float64(sh.OffsetX) - pad
			sy0 := rect.Y + float64(sh.OffsetY) - pad
			sx1 := sx0 + rect.W + pad*2
			sy1 := sy0 + rect.H + pad*2
			ox1 := max(out.X+out.W, sx1)
			oy1 := max(out.Y+out.H, sy1)
			out.X = min(out.X, sx0)
			out.Y = min(out.Y, sy0)
			out.W = ox1 - out.X
			out.H = oy1 - out.Y
		}
	}
	return out
}

func (v *View) bindTransformChannels(id NodeID, xfIdx, parentXF uint16, base scene.Transform2D, box *LayoutBox, rect geom.RectF, tr *transformNodeState) (bound, boundScaleOrRot bool) {
	chX, _, okX := v.resolveFloatChannel(tr.chX, &v.ctx)
	chY, _, okY := v.resolveFloatChannel(tr.chY, &v.ctx)
	chSX, _, okSX := v.resolveFloatChannel(tr.chSX, &v.ctx)
	chSY, _, okSY := v.resolveFloatChannel(tr.chSY, &v.ctx)
	chRot, _, okRot := v.resolveFloatChannel(tr.chRot, &v.ctx)
	if !okX && !okY && !okSX && !okSY && !okRot {
		return false, false
	}
	var axX, axY float32
	if okX {
		axX = 1
	}
	if okY {
		axY = 1
	}
	cb := rt.ChannelBind{
		TargetKind: rt.TargetTransform2D, Channel: chX, ChannelY: chY, ChannelScale: chSX, ChannelScaleY: chSY, ChannelRot: chRot,
		TargetSlot: uint32(xfIdx), ParentXF: parentXF, BaseTransform: base, AxisX: axX, AxisY: axY,
		HasScale: okSX || okSY || tr.hasScale, IndependentScale: okSX != okSY || tr.chSX != tr.chSY,
		HasRot: okRot || tr.hasRot, HasOrigin: tr.hasOrigin,
		ScaleSpan: 1, Bounds: rect, NodeID: uint64(id),
	}
	if tr.hasOrigin {
		cb.OriginX, cb.OriginY = box.AbsX+box.Rect[2]*tr.ox, box.AbsY+box.Rect[3]*tr.oy
	}
	v.enc.BindChannel(cb)
	return true, okSX || okSY || okRot
}

func (v *View) emitBrushRect(snap *rt.FrameSnapshot, rect geom.RectF, radii [4]float32, br Brush) rt.ItemHandle {
	return v.emitBrushRectOpacity(snap, rect, radii, br, 1, 0)
}

func (v *View) emitBrushRectOpacity(snap *rt.FrameSnapshot, rect geom.RectF, radii [4]float32, br Brush, op float32, cornerFlags scene.ItemFlags) rt.ItemHandle {
	stopStart := uint32(len(snap.Scene.GradStops))
	stopCount := uint32(br.StopCount())
	isOklab := br.Space == MixOklab
	var c0, c1 [4]float32
	var t0, t1 float32
	for i := range int(stopCount) {
		st := br.StopAt(i)
		var enc [4]float32
		if isOklab {
			ref := st.Color
			if ref.A <= 1e-6 {
				bestDist := math.MaxFloat64
				for j := range int(stopCount) {
					cand := br.StopAt(j)
					if cand.Color.A <= 1e-6 {
						continue
					}
					d := math.Abs(float64(cand.Offset - st.Offset))
					if d < bestDist {
						bestDist = d
						ref = cand.Color
					}
				}
			}
			if ref.A > 1e-6 {
				inv := 1.0 / ref.A
				enc = scene.SRGBToOklabPremul(ref.R*inv, ref.G*inv, ref.B*inv, st.Color.A*op)
			}
		} else {
			enc = st.Color.Premul()
			if op < 1 {
				enc[0] *= op
				enc[1] *= op
				enc[2] *= op
				enc[3] *= op
			}
		}
		if i == 0 {
			c0, t0 = enc, st.Offset
		}
		if i == int(stopCount-1) {
			c1, t1 = enc, st.Offset
		}
		snap.Scene.GradStops = append(snap.Scene.GradStops, scene.GradientStopGPU{Color: enc, Offset: st.Offset})
	}
	spreadAndInterp := uint32(br.Spread)
	var bKind scene.BrushKind = scene.BrushLinearGradient
	extra0, fl := rt.PackRadii4(radii)
	fl |= cornerFlags | scene.FlagGradMultiStop
	if br.Kind == BrushRadial {
		bKind = scene.BrushRadialGradient
		fl |= scene.FlagGradRadial
	} else if br.Kind == BrushConic {
		bKind = scene.BrushConicGradient
		fl |= scene.FlagGradConic
	}
	if isOklab {
		spreadAndInterp |= scene.BrushFlagInterpOKLab
		fl |= scene.FlagGradOklab
	}
	rx, ry, rw, rh := float32(rect.X), float32(rect.Y), float32(rect.W), float32(rect.H)
	p0 := [2]float32{rx + br.P0[0]*rw, ry + br.P0[1]*rh}
	p1 := br.P1
	switch br.Kind {
	case BrushLinear:
		p1 = [2]float32{rx + br.P1[0]*rw, ry + br.P1[1]*rh}
	case BrushRadial:
		dim := max(rw, rh)
		p1 = [2]float32{br.P1[0] * dim, br.P1[1] * dim}
	}
	if len(snap.Scene.Brushes) == 0 {
		snap.Scene.Brushes = append(snap.Scene.Brushes, scene.BrushGPU{})
	}
	bIdx := uint32(len(snap.Scene.Brushes))
	snap.Scene.Brushes = append(snap.Scene.Brushes, scene.BrushGPU{
		Kind: bKind, Flags: scene.PackMultiStopBrushFlags(spreadAndInterp, uint16(stopStart), uint8(stopCount)),
		P0: p0, P1: p1, Color0: c0, Color1: c1, Stops: [2]float32{t0, t1},
	})
	return v.enc.EmitItem(scene.KindGradient, scene.ParamID(bIdx), 0, scene.PackXFFlags(v.enc.CurrentTransform(), fl),
		[4]float32{rx, ry, rw, rh},
		c0, [4]float32{}, extra0, [4]float32{rx, ry, rx + rw, ry + rh}, scene.BucketUnified)
}

func (v *View) emitTextNode(id NodeID, ws *emitWalkState, box *LayoutBox, st *LayoutStyle, vis *VisualFacet, hasClip bool, clip geom.RectF) (firstItem, endItem uint32, skipped bool) {
	tx := v.nodeText(id)
	if tx == nil {
		return 0, 0, false
	}
	col := resolveFgRGBA(vis)
	var insets Edge
	if st.Pad != (Edge{}) || vis.HasBorder {
		insets = v.nodeContentInsets(id, v.effectiveDir(id) == DirRTL)
	}
	ox, oy := box.AbsX+insets.Left, box.AbsY+insets.Top
	contentW := max(box.Rect[2]-insets.Left-insets.Right, 0)
	if tx.src != nil && tx.doc == nil && v.textSys != nil && len(tx.spans) == 0 && tx.opts.MaxLines == 0 {
		v.ensureDocLayout(tx, contentW, v.effectiveDir(id) == DirRTL)
	}
	if tx.doc != nil {
		itemStart := uint32(len(ws.snap.Scene.Items))
		sk := v.emitDocTextLayout(id, ws, tx, tx.doc, ox, oy, contentW, col, hasClip, clip)
		return itemStart, uint32(len(ws.snap.Scene.Items)), sk
	}
	if tx.str == "" {
		return 0, 0, false
	}
	if tx.layout == nil && v.textSys != nil {
		tx.layout = v.textSys.LayoutFrom(nil, v.textParamsForRTL(tx, contentW, v.effectiveDir(id) == DirRTL))
	}
	if tx.layout == nil {
		return 0, 0, false
	}
	if tx.hasSel && tx.selEnd > tx.selStart {
		sc := tx.selColor
		if sc == (Color{}) {
			sc = defaultSelectionColor
		}
		selCol := sc.Premul()
		rects := tx.layout.AppendSelection(v.selRectScratch[:0], tx.selStart, tx.selEnd, false)
		v.selRectScratch = rects
		for _, sr := range rects {
			v.enc.FillRect(geom.RectF{X: float64(ox + sr.X), Y: float64(oy + sr.Y), W: float64(sr.W), H: float64(sr.H)}, [4]float32{}, selCol, 0, scene.KindRect, scene.BucketUnified)
		}
	}
	if len(tx.spans) > 0 {
		return v.emitRichTextLayout(ws.snap, tx, ox, oy, col, hasClip, clip, ws.dynamicScaleDepth > 0)
	}
	itemStart := uint32(len(ws.snap.Scene.Items))
	sk := v.emitShapedTextLayout(ws.snap, tx.layout, ox, oy, col, hasClip, clip, ws.dynamicScaleDepth > 0)
	return itemStart, uint32(len(ws.snap.Scene.Items)), sk
}

func (v *View) resolveGlyphRenderMode(snap *rt.FrameSnapshot, fontSize float32, inDynScale bool) (surfScale, rasterScale float32, snapGlyphs, vectorMode bool) {
	surfScale = float32(1)
	xfScale := float32(1)
	var curXF scene.TransformGPU
	hasXF := false
	if snap != nil {
		if snap.Scene.Scale > 0 {
			surfScale = snap.Scene.Scale
		}
		if cur := int(v.enc.CurrentTransform()); cur < len(snap.Scene.Transforms) {
			curXF = snap.Scene.Transforms[cur]
			hasXF = true
			if curXF.InvScaleMax > 1e-4 {
				xfScale = 1.0 / curXF.InvScaleMax
			}
		}
	}
	rasterScale = surfScale
	// Keep atlas rasterScale fixed at surfScale during downscale/near-unit transitions
	// (e.g. 0.85..1.0 card/desk motion) to prevent mid-animation bitmap-swap jitter.
	if xfScale > 1.05 {
		rasterScale = min(max(float32(math.Round(float64(surfScale*xfScale)*4))/4, 0.5), 8.0)
	}
	if fontSize <= 0 {
		fontSize = 14
	}
	effDIPSize := fontSize * xfScale
	vectorMode = inDynScale || (hasXF && (curXF.IsAxisAligned == 0 || curXF.IsPersp != 0)) || effDIPSize >= 64
	snapGlyphs = false
	return surfScale, rasterScale, snapGlyphs, vectorMode
}

func (v *View) cachedGlyphPath(f *text.Font, gid uint32) []text.PathSeg {
	if f == nil {
		return nil
	}
	if v.glyphPathCache == nil {
		v.glyphPathCache = make(map[glyphPathKey][]text.PathSeg, 128)
	}
	k := glyphPathKey{font: f, id: gid}
	if segs, ok := v.glyphPathCache[k]; ok {
		return segs
	}
	if len(v.glyphPathCache) >= 4096 {
		clear(v.glyphPathCache)
	}
	segs := text.GlyphPath(f, gid)
	v.glyphPathCache[k] = segs
	return segs
}

func (v *View) appendGlyphOutlineCmds(segs []text.PathSeg, gx, gy float32) {
	for _, s := range segs {
		switch s.Op {
		case text.PathMove:
			v.glyphCurveCmds = append(v.glyphCurveCmds, svg.PathCmd{Op: svg.PathMove, X0: gx + s.Pts[0][0], Y0: gy - s.Pts[0][1]})
		case text.PathLine:
			v.glyphCurveCmds = append(v.glyphCurveCmds, svg.PathCmd{Op: svg.PathLine, X0: gx + s.Pts[0][0], Y0: gy - s.Pts[0][1]})
		case text.PathQuad:
			v.glyphCurveCmds = append(v.glyphCurveCmds, svg.PathCmd{Op: svg.PathQuad, X0: gx + s.Pts[0][0], Y0: gy - s.Pts[0][1], X1: gx + s.Pts[1][0], Y1: gy - s.Pts[1][1]})
		case text.PathCubic:
			v.glyphCurveCmds = append(v.glyphCurveCmds, svg.PathCmd{Op: svg.PathCubic, X0: gx + s.Pts[0][0], Y0: gy - s.Pts[0][1], X1: gx + s.Pts[1][0], Y1: gy - s.Pts[1][1], X2: gx + s.Pts[2][0], Y2: gy - s.Pts[2][1]})
		case text.PathClose:
			v.glyphCurveCmds = append(v.glyphCurveCmds, svg.PathCmd{Op: svg.PathClose})
		}
	}
}

func (v *View) flushGlyphCurveCmds(col [4]float32) {
	if len(v.glyphCurveCmds) == 0 {
		return
	}
	p := svg.WrapPath(v.glyphCurveCmds)
	v.glyphCurveCmds = v.glyphCurveCmds[:0]
	if p.Empty() {
		return
	}
	shapeID, bbox, ok := v.ensureCurveTable().Intern(p.Hash, true, p.BuildCurve)
	if !ok || shapeID == 0 {
		return
	}
	xfFl := scene.PackXFFlags(v.enc.CurrentTransform(), 0)
	g4 := [4]float32{bbox[0], bbox[1], bbox[2] - bbox[0], bbox[3] - bbox[1]}
	v.enc.EmitItem(scene.KindCurve, 0, 1, xfFl, g4, col, [4]float32{math.Float32frombits(uint32(shapeID))}, 0, bbox, scene.BucketUnified)
}

func textShadeForColor(col [4]float32) text.Shade {
	unpremul := max(col[3], 1e-3)
	return text.ShadeOf(
		uint8(min(max(col[0]/unpremul*255+0.5, 0), 255)),
		uint8(min(max(col[1]/unpremul*255+0.5, 0), 255)),
		uint8(min(max(col[2]/unpremul*255+0.5, 0), 255)),
	)
}

func (v *View) appendGlyphLocked(buf []scene.GlyphPosInput, line *text.Line, g text.Glyph, lineBaseY, rasterScale float32, shade text.Shade, snapGlyphs bool, lineSeq uint32) []scene.GlyphPosInput {
	img := v.textSys.GlyphRetainedLocked(g.Font, g.ID, rasterScale, shade, false)
	if !img.OK || img.W == 0 || img.H == 0 {
		return buf
	}
	ak := img.AtlasKind()
	pa := v.textSys.MaskAtlas
	if ak == scene.AtlasColor {
		pa = v.textSys.ColorAtlas
	} else if ak == scene.AtlasShape {
		pa = v.textSys.ShapeAtlas
	}
	pw, ph := float32(1), float32(1)
	if pa != nil {
		if pg := pa.Page(atlas.PageID(img.Page)); pg != nil && pg.W > 0 && pg.H > 0 {
			pw, ph = float32(pg.W), float32(pg.H)
		}
	}
	metric := scene.GlyphMetric{
		U0: float32(img.X) / pw, V0: float32(img.Y) / ph,
		DU: float32(img.W) / pw, DV: float32(img.H) / ph,
		W: float32(img.W) / rasterScale, H: float32(img.H) / rasterScale,
		Page: uint32(img.Page), AtlasKind: uint32(ak),
	}
	mIdx := v.enc.ResolveGlyphMetric(metric)
	var flags uint16
	if snapGlyphs {
		flags |= uint16(scene.FlagSnapText)
	}
	if img.Colored {
		flags |= uint16(scene.FlagColorEmoji)
	}
	localX := g.X + img.Left/rasterScale
	localY := lineBaseY + line.GlyphY(g) + img.Top/rasterScale
	return append(buf, scene.GlyphPosInput{X: localX, Y: localY, MetricIdx: mIdx, Flags: flags, LineIdx: lineSeq})
}

func (v *View) appendLineGlyphsLocked(buf []scene.GlyphPosInput, line *text.Line, ox, oy, lineBaseY, rasterScale float32, shade text.Shade, snapGlyphs, vectorMode bool, lineSeq uint32) []scene.GlyphPosInput {
	for gi := range line.Glyphs {
		g := line.Glyphs[gi]
		if g.Object || g.Font == nil {
			continue
		}
		if vectorMode {
			if segs := v.cachedGlyphPath(g.Font, g.ID); len(segs) > 0 {
				v.appendGlyphOutlineCmds(segs, ox+g.X, oy+lineBaseY+line.GlyphY(g))
				continue
			}
		}
		buf = v.appendGlyphLocked(buf, line, g, lineBaseY, rasterScale, shade, snapGlyphs, lineSeq)
	}
	return buf
}

func docBandHash(dl *text.DocLayout, pStart, pEnd int) uint64 {
	h := uint64(14695981039346656037)
	for p := pStart; p < pEnd; p++ {
		h = (h ^ dl.ParagraphGen(p)) * 1099511628211
		h = (h ^ uint64(math.Float32bits(dl.ParagraphY(p)))) * 1099511628211
		h = (h ^ uint64(math.Float32bits(dl.ParagraphHeight(p)))) * 1099511628211
	}
	return h
}

func (v *View) encodeDocBandLocked(snap *rt.FrameSnapshot, dl *text.DocLayout, pStart, pEnd int, ox, oy, scale float32, col [4]float32, inDynScale bool) {
	_, rasterScale, snapGlyphs, vectorMode := v.resolveGlyphRenderMode(snap, dl.Params().Style.Size, inDynScale)
	shade := textShadeForColor(col)
	buf := v.glyphInputScratch[:0]
	v.glyphCurveCmds = v.glyphCurveCmds[:0]
	var lineSeq uint32
	v.textSys.Lock()
	for p := pStart; p < pEnd; p++ {
		paraY := dl.ParagraphY(p)
		lines := dl.ParagraphLines(p)
		for li := range lines {
			buf = v.appendLineGlyphsLocked(buf, &lines[li], ox, oy, paraY, rasterScale, shade, snapGlyphs, vectorMode, lineSeq)
			lineSeq++
		}
	}
	v.textSys.Unlock()
	v.glyphInputScratch = buf
	if len(buf) > 0 {
		v.enc.EmitGlyphRun(buf, ox, oy, col, 0, scene.BucketUnified)
	}
	v.flushGlyphCurveCmds(col)
}

func (v *View) emitRichTextLayout(snap *rt.FrameSnapshot, tx *textNodeState, ox, oy float32, defaultCol [4]float32, hasClip bool, clip geom.RectF, inDynScale bool) (firstItem, endItem uint32, skipped bool) {
	layout := tx.layout
	if layout == nil || v.textSys == nil || len(layout.Lines) == 0 {
		return 0, 0, false
	}
	// Pass 1: emit span backgrounds before glyphs/highlights so foreground color binds only affect glyphs/decorations.
	spanRanges := make([][2]int, len(tx.spans))
	off := 0
	for i := range tx.spans {
		nR := utf8.RuneCountInString(tx.spans[i].Text)
		spanRanges[i] = [2]int{off, off + nR}
		off += nR
		if tx.spans[i].Bg.A > 0 && nR > 0 {
			bgCol := tx.spans[i].Bg.Premul()
			rects := layout.AppendSelection(v.selRectScratch[:0], spanRanges[i][0], spanRanges[i][1], false)
			v.selRectScratch = rects
			for _, sr := range rects {
				v.enc.FillRect(geom.RectF{X: float64(ox + sr.X), Y: float64(oy + sr.Y), W: float64(sr.W), H: float64(sr.H)}, [4]float32{}, bgCol, 0, scene.KindRect, scene.BucketUnified)
			}
		}
	}

	firstItem = uint32(len(snap.Scene.Items))
	surfScale, rasterScale, snapGlyphs, vectorMode := v.resolveGlyphRenderMode(snap, layout.Params.Style.Size, inDynScale)

	spanForCluster := func(cl int) int {
		for i, r := range spanRanges {
			if cl >= r[0] && cl < r[1] {
				return i
			}
		}
		return -1
	}
	spanColor := func(si int) [4]float32 {
		if si >= 0 && tx.spans[si].Color != (Color{}) {
			return tx.spans[si].Color.Premul()
		}
		return defaultCol
	}

	l0, l1 := 0, len(layout.Lines)
	if hasClip {
		topCut, botCut := float32(clip.Y)-oy, float32(clip.Y+clip.H)-oy
		for l0 < l1 && layout.Lines[l0].Y+layout.Lines[l0].Height+4 < topCut {
			l0++
		}
		for l1 > l0 && layout.Lines[l1-1].Y-4 > botCut {
			l1--
		}
		if l0 > 0 || l1 < len(layout.Lines) {
			skipped = true
		}
	}

	if l0 < l1 {
		buf := v.glyphInputScratch[:0]
		v.glyphCurveCmds = v.glyphCurveCmds[:0]
		hasRun := false
		var runCol [4]float32
		var runShade text.Shade
		v.textSys.Lock()
		for li := l0; li < l1; li++ {
			line := &layout.Lines[li]
			for gi := range line.Glyphs {
				g := line.Glyphs[gi]
				if g.Object || g.Font == nil {
					continue
				}
				sc := spanColor(spanForCluster(line.GlyphCluster(g)))
				if !hasRun {
					runCol, runShade, hasRun = sc, textShadeForColor(sc), true
				} else if sc != runCol {
					if len(buf) > 0 {
						v.enc.EmitGlyphRun(buf, ox, oy, runCol, 0, scene.BucketUnified)
						buf = buf[:0]
					}
					v.flushGlyphCurveCmds(runCol)
					runCol, runShade = sc, textShadeForColor(sc)
				}
				if vectorMode {
					if segs := v.cachedGlyphPath(g.Font, g.ID); len(segs) > 0 {
						v.appendGlyphOutlineCmds(segs, ox+g.X, oy+line.GlyphY(g))
						continue
					}
				}
				buf = v.appendGlyphLocked(buf, line, g, 0, rasterScale, runShade, snapGlyphs, uint32(li))
			}
		}
		v.textSys.Unlock()
		v.glyphInputScratch = buf
		if len(buf) > 0 {
			v.enc.EmitGlyphRun(buf, ox, oy, runCol, 0, scene.BucketUnified)
		}
		v.flushGlyphCurveCmds(runCol)

		// Pass 3: emit underline / strikethrough strokes per span per line.
		for si, sp := range tx.spans {
			if (!sp.Underline && !sp.Strikethrough) || spanRanges[si][1] <= spanRanges[si][0] {
				continue
			}
			sc := spanColor(si)
			sStart, sEnd := spanRanges[si][0], spanRanges[si][1]
			for li := l0; li < l1; li++ {
				line := &layout.Lines[li]
				gFirst, gLast := -1, -1
				for gi := range line.Glyphs {
					cl := line.GlyphCluster(line.Glyphs[gi])
					if cl >= sStart && cl < sEnd {
						if gFirst < 0 {
							gFirst = gi
						}
						gLast = gi + 1
					}
				}
				if gFirst < 0 {
					continue
				}
				if sp.Underline {
					for _, st := range v.textSys.Decorate(layout, li, gFirst, gLast, ox, oy, surfScale, text.Underline, text.LineStyle{}) {
						v.enc.FillRect(geom.RectF{X: float64(st.X0 / surfScale), Y: float64(st.Top / surfScale), W: float64((st.X1 - st.X0) / surfScale), H: float64(max(st.Bottom-st.Top, 1) / surfScale)}, [4]float32{}, sc, 0, scene.KindRect, scene.BucketUnified)
					}
				}
				if sp.Strikethrough {
					for _, st := range v.textSys.Decorate(layout, li, gFirst, gLast, ox, oy, surfScale, text.Strikethrough, text.LineStyle{}) {
						v.enc.FillRect(geom.RectF{X: float64(st.X0 / surfScale), Y: float64(st.Top / surfScale), W: float64((st.X1 - st.X0) / surfScale), H: float64(max(st.Bottom-st.Top, 1) / surfScale)}, [4]float32{}, sc, 0, scene.KindRect, scene.BucketUnified)
					}
				}
			}
		}
	}
	return firstItem, uint32(len(snap.Scene.Items)), skipped
}

func (v *View) emitDocTextLayout(id NodeID, ws *emitWalkState, tx *textNodeState, dl *text.DocLayout, ox, oy, width float32, col [4]float32, hasClip bool, clip geom.RectF) (skipped bool) {
	if dl == nil || v.textSys == nil {
		return false
	}
	totalH := dl.TotalHeight()
	y0, y1 := float32(0), totalH
	if hasClip {
		y0 = max(float32(clip.Y)-oy-4, 0)
		y1 = min(float32(clip.Y+clip.H)-oy+4, totalH)
		if y0 > 0 || y1 < totalH {
			skipped = true
		}
		if y1 <= y0 {
			return skipped
		}
	}
	dl.EnsureWindow(y0, y1)
	scale := max(ws.scale, 1)
	inDynScale := ws.dynamicScaleDepth > 0

	totalP := dl.ParagraphCount()
	// Fallback to inline emit when inside a LayerOp span, Accessibility active, or empty.
	if v.enc.CurrentSpan() != 0 || ws.accessOn || totalP == 0 {
		_, rasterScale, snapGlyphs, vectorMode := v.resolveGlyphRenderMode(ws.snap, dl.Params().Style.Size, inDynScale)
		shade := textShadeForColor(col)
		buf := v.glyphInputScratch[:0]
		v.glyphCurveCmds = v.glyphCurveCmds[:0]
		var lineSeq uint32
		v.textSys.Lock()
		dl.ForEachVisibleLine(y0, y1, func(_ int, _ int, paraY float32, line *text.Line) bool {
			buf = v.appendLineGlyphsLocked(buf, line, ox, oy, paraY, rasterScale, shade, snapGlyphs, vectorMode, lineSeq)
			lineSeq++
			return true
		})
		v.textSys.Unlock()
		v.glyphInputScratch = buf
		if len(buf) > 0 {
			v.enc.EmitGlyphRun(buf, ox, oy, col, 0, scene.BucketUnified)
		}
		v.flushGlyphCurveCmds(col)
		return skipped
	}

	pFirst := dl.ParagraphAtY(y0)
	pLast := pFirst
	for pLast < totalP && dl.ParagraphY(pLast) <= y1 {
		pLast++
	}
	if pLast <= pFirst {
		return skipped
	}
	firstBand := pFirst / docBandSize
	lastBand := (pLast - 1) / docBandSize
	numBands := (totalP + docBandSize - 1) / docBandSize

	if tx != nil {
		v.childScopeCounter++
		if len(tx.docBands) > numBands {
			for i := numBands; i < len(tx.docBands); i++ {
				if sid := tx.docBands[i].segID; sid != 0 {
					ws.batch.Deletes = append(ws.batch.Deletes, sid)
				}
			}
			tx.docBands = tx.docBands[:numBands]
			ws.batch.FullDamage = true
		} else if len(tx.docBands) < numBands {
			for len(tx.docBands) < numBands {
				tx.docBands = append(tx.docBands, docBandCache{})
			}
		}

		// Evict cached segments outside bounded overscan window so SceneStore.byID stays O(viewport).
		keepFirst := max(0, firstBand-2)
		keepLast := min(numBands-1, lastBand+2)
		for b := 0; b < len(tx.docBands); b++ {
			if b >= keepFirst && b <= keepLast {
				continue
			}
			if bc := &tx.docBands[b]; bc.segID != 0 {
				ws.batch.Deletes = append(ws.batch.Deletes, bc.segID)
				bc.segID = 0
				bc.valid = false
				bc.bandHash = 0
			}
		}

		scCtx := v.captureSegEmitCtx(ws.snap, scale, hasClip, clip, ws.dynamicXFDepth > 0, inDynScale)
		ctxSame := tx.seg.ctx.scale == scCtx.scale &&
			tx.seg.ctx.parentXF == scCtx.parentXF &&
			tx.seg.ctx.hasParClip == scCtx.hasParClip &&
			(!scCtx.hasParClip || tx.seg.ctx.parClip == scCtx.parClip) &&
			tx.seg.ctx.inDynamicXF == scCtx.inDynamicXF &&
			tx.seg.ctx.inDynamicScale == scCtx.inDynamicScale
		tx.seg.ctx = scCtx
		tx.segCol, tx.seg.absX, tx.seg.absY, tx.seg.devOn = col, ox, oy, ws.devOn
		tx.docScrollID = ws.curScrollID
		tx.docBaseClip = ws.curScrollBaseClip
		tx.docActiveFirst = firstBand
		tx.docActiveLast = lastBand

		v.flushChrome(ws, false)
		tx.seg.orderIdx = uint32(len(ws.batch.Order))
		for b := firstBand; b <= lastBand; b++ {
			pStart, pEnd := b*docBandSize, min((b+1)*docBandSize, totalP)
			hash := docBandHash(dl, pStart, pEnd)
			bc := &tx.docBands[b]
			if bc.valid && bc.segID != 0 && bc.startPara == pStart && bc.endPara == pEnd &&
				bc.bandHash == hash && bc.ox == ox && bc.oy == oy && bc.scale == scale &&
				bc.col == col && bc.repackEpoch == ws.repackEpoch && bc.devOn == ws.devOn && ctxSame {
				bc.baseXF, bc.baseClip = scCtx.xfIdx, scCtx.clipIdx
				ws.batch.Order = append(ws.batch.Order, rt.OrderEntry{ID: bc.segID, BaseXF: scCtx.xfIdx, BaseClip: scCtx.clipIdx})
				continue
			}
			if bc.segID == 0 {
				bc.segID = v.allocSegID()
			}
			mark := v.enc.MarkSegment()
			v.encodeDocBandLocked(ws.snap, dl, pStart, pEnd, ox, oy, scale, col, inDynScale)
			if ws.devOn {
				for idx := int(mark.ItemStart); idx < len(ws.snap.Scene.Items); idx++ {
					v.tagDevItemNode(ws.snap, uint32(idx), uint64(id))
				}
			}
			nb, hasNB := rt.ComputeRangeLocalBounds(&ws.snap.Scene, int(mark.ItemStart))
			delta := ws.batch.AcquireDelta(bc.segID)
			v.enc.FinishSegment(mark, bc.segID, ox, oy, ws.devOn, delta)
			delta.Dynamic = true
			if !ws.batch.FullDamage {
				if bc.valid && bc.startPara == pStart && bc.endPara == pEnd {
					delta.LocalDamage = appendDocParaLocalDamage(delta.LocalDamage, ox, oy, width, bc, dl, pStart, pEnd)
					if len(delta.LocalDamage) == 0 {
						if bc.localBounds.W > 0 {
							delta.LocalDamage = append(delta.LocalDamage, bc.localBounds)
						}
						if hasNB {
							delta.LocalDamage = append(delta.LocalDamage, nb)
						}
					}
				} else {
					if bc.valid && bc.localBounds.W > 0 {
						delta.LocalDamage = append(delta.LocalDamage, bc.localBounds)
					}
					if hasNB && v.hasEmittedOnce {
						delta.LocalDamage = append(delta.LocalDamage, nb)
					}
				}
			}
			ws.batch.Order = append(ws.batch.Order, rt.OrderEntry{ID: bc.segID, BaseXF: scCtx.xfIdx, BaseClip: scCtx.clipIdx})
			bc.startPara, bc.endPara = pStart, pEnd
			bc.bandHash = hash
			bc.repackEpoch = ws.repackEpoch
			bc.ox, bc.oy, bc.scale, bc.col = ox, oy, scale, col
			bc.baseXF, bc.baseClip = scCtx.xfIdx, scCtx.clipIdx
			bc.localBounds = nb
			fillDocBandParaMeta(bc, dl, pStart, pEnd)
			bc.valid, bc.devOn = true, ws.devOn
		}
		ws.chromeMark = v.enc.MarkSegment()
		return skipped
	}

	// Nil tx fallback.
	_, rasterScale, snapGlyphs, vectorMode := v.resolveGlyphRenderMode(ws.snap, dl.Params().Style.Size, inDynScale)
	shade := textShadeForColor(col)
	buf := v.glyphInputScratch[:0]
	v.glyphCurveCmds = v.glyphCurveCmds[:0]
	var lineSeq uint32
	v.textSys.Lock()
	dl.ForEachVisibleLine(y0, y1, func(_ int, _ int, paraY float32, line *text.Line) bool {
		buf = v.appendLineGlyphsLocked(buf, line, ox, oy, paraY, rasterScale, shade, snapGlyphs, vectorMode, lineSeq)
		lineSeq++
		return true
	})
	v.textSys.Unlock()
	v.glyphInputScratch = buf
	if len(buf) > 0 {
		v.enc.EmitGlyphRun(buf, ox, oy, col, 0, scene.BucketUnified)
	}
	v.flushGlyphCurveCmds(col)
	return skipped
}

func (v *View) emitShapedTextLayout(snap *rt.FrameSnapshot, layout *text.Layout, ox, oy float32, col [4]float32, hasClip bool, clip geom.RectF, inDynScale bool) (skipped bool) {
	if layout == nil || v.textSys == nil || len(layout.Lines) == 0 {
		return false
	}
	l0, l1 := 0, len(layout.Lines)
	if hasClip {
		topCut, botCut := float32(clip.Y)-oy, float32(clip.Y+clip.H)-oy
		for l0 < l1 && layout.Lines[l0].Y+layout.Lines[l0].Height+4 < topCut {
			l0++
		}
		for l1 > l0 && layout.Lines[l1-1].Y-4 > botCut {
			l1--
		}
		if l0 > 0 || l1 < len(layout.Lines) {
			skipped = true
		}
		if l0 >= l1 {
			return skipped
		}
	}
	_, rasterScale, snapGlyphs, vectorMode := v.resolveGlyphRenderMode(snap, layout.Params.Style.Size, inDynScale)
	shade := textShadeForColor(col)
	buf := v.glyphInputScratch[:0]
	v.glyphCurveCmds = v.glyphCurveCmds[:0]
	v.textSys.Lock()
	for li := l0; li < l1; li++ {
		buf = v.appendLineGlyphsLocked(buf, &layout.Lines[li], ox, oy, 0, rasterScale, shade, snapGlyphs, vectorMode, uint32(li))
	}
	v.textSys.Unlock()
	v.glyphInputScratch = buf
	if len(buf) > 0 {
		v.enc.EmitGlyphRun(buf, ox, oy, col, 0, scene.BucketUnified)
	}
	v.flushGlyphCurveCmds(col)
	return skipped
}
