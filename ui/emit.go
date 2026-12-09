package ui

import (
	"math"
	"slices"

	"github.com/ekesti/etch/gfx/atlas"
	"github.com/ekesti/etch/gfx/geom"
	"github.com/ekesti/etch/gfx/gpu"
	"github.com/ekesti/etch/gfx/scene"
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

func (v *View) paddedNodeScreenRect(id NodeID, w, h float32) geom.RectF {
	if id == 0 || w <= 0 || h <= 0 {
		return geom.RectF{}
	}
	box, vis := v.box(id), v.vis(id)
	x, y := float64(box.AbsX), float64(box.AbsY)
	if tr := v.transforms[id]; vis.HasTransform && tr != nil {
		if tr.hasMat4 || tr.hasRot || tr.hasScale || tr.chX.handle != 0 || tr.chY.handle != 0 || tr.chSX.handle != 0 || tr.chSY.handle != 0 || tr.chRot.handle != 0 {
			v.pendingFullDamage = true
		}
		x, y = x+float64(tr.tx), y+float64(tr.ty)
	}
	pad := math.Ceil(float64(max(vis.BlurRadius, vis.BackdropBlur) * 2))
	if vis.HasShadow {
		for _, sh := range v.shadows[id] {
			if sh.active() {
				pad = max(pad, math.Ceil(float64(max(sh.Spread, 0)+max(sh.Blur, 0)*2.5))+max(math.Abs(float64(sh.OffsetX)), math.Abs(float64(sh.OffsetY))))
			}
		}
	}
	return geom.RectF{X: x - pad, Y: y - pad, W: float64(w) + 2*pad, H: float64(h) + 2*pad}
}

func (v *View) recordNodeScreenDamage(id NodeID, w, h float32) {
	v.recordEmitDamage(v.paddedNodeScreenRect(id, w, h))
}

func (v *View) resolvedTextResources() gpu.Resources {
	var res gpu.Resources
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
	batch      *rt.CommitBatch
	snap       *rt.FrameSnapshot
	scale      float32
	accessOn   bool
	devOn      bool
	chromeMark rt.SegmentMark
	chromeIdx  int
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
	for _, scID := range v.dirtyLeafScopes {
		if int(scID) < len(v.scopes) {
			v.scopes[scID].inDirtyLeaf = false
		}
	}
	v.dirtyLeafScopes = v.dirtyLeafScopes[:0]
	for _, id := range v.dirtyDocNodes {
		if tx := v.nodeText(id); tx != nil {
			tx.inDirtyDoc = false
		}
	}
	v.dirtyDocNodes = v.dirtyDocNodes[:0]
	for _, id := range v.dirtyTextNodes {
		if tx := v.nodeText(id); tx != nil {
			tx.inDirtyText = false
		}
	}
	v.dirtyTextNodes = v.dirtyTextNodes[:0]
	v.deletedSegIDs = v.deletedSegIDs[:0]
	v.orderEmitDirty = false
	v.nonLeafEmitDirty = false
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
	devOn := v.dev != nil && v.dev.enabled
	fullDamage := !v.hasEmittedOnce || v.pendingFullDamage || vp != v.lastEmitVP || scale != v.lastEmitScale || clearCol != v.lastEmitClear || accessOn != v.lastEmitAccess

	// Fast Path A1: O(dirty) leaf scope deltas when tree structure/transforms/viewport didn't change.
	if !fullDamage && !v.orderEmitDirty && !v.nonLeafEmitDirty && len(v.deletedSegIDs) == 0 && !devOn && len(v.dirtyLeafScopes) > 0 && len(v.dirtyDocNodes) == 0 && len(v.dirtyTextNodes) == 0 {
		if v.tryEmitDirtyLeavesFast(w, h, scale, clearCol, opaque, accessOn) {
			return
		}
	}
	// Fast Path A1b: O(dirty) TextState leaf segments without enclosing Scope.
	if !fullDamage && !v.orderEmitDirty && !v.nonLeafEmitDirty && len(v.deletedSegIDs) == 0 && !devOn && len(v.dirtyTextNodes) > 0 && len(v.dirtyLeafScopes) == 0 && len(v.dirtyDocNodes) == 0 {
		if v.tryEmitDirtyTextLeavesFast(w, h, scale, clearCol, opaque, accessOn) {
			return
		}
	}
	// Fast Path A2: O(dirty) DocLayout 4-paragraph band deltas.
	if !fullDamage && !v.orderEmitDirty && !v.nonLeafEmitDirty && len(v.deletedSegIDs) == 0 && !devOn && len(v.dirtyDocNodes) > 0 && len(v.dirtyLeafScopes) == 0 && len(v.dirtyTextNodes) == 0 {
		if v.tryEmitDirtyDocBandsFast(w, h, scale, clearCol, opaque, accessOn) {
			return
		}
	}

	// Case B: Ordered walk reusing clean segments via OrderEntry and emitting only chrome/dirty segments.
	batch := v.surf.AcquireCommit()
	v.snapGen++
	batch.Gen = v.snapGen
	batch.LayoutWidth = w
	batch.LayoutHeight = h
	batch.Scale = scale
	batch.ClearColor = clearCol
	batch.Opaque = opaque
	batch.HasExplicitDamage = true
	batch.FullDamage = fullDamage
	batch.FullReplace = !v.hasEmittedOnce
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
	v.pendingEmitDamage = v.pendingEmitDamage[:0]
	v.pendingFullDamage = false

	v.enc.Begin(&v.encSnap, v.snapGen, w, h, scale, clearCol, opaque)
	v.svgItemSlots = v.svgItemSlots[:0]
	v.childScopeCounter = 0

	ws := emitWalkState{
		batch:      batch,
		snap:       &v.encSnap,
		scale:      scale,
		accessOn:   accessOn,
		devOn:      devOn,
		chromeMark: v.enc.MarkSegment(),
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

	batch.HasSharedXFs = true
	batch.Transforms = append(batch.Transforms, v.encSnap.Scene.Transforms...)
	batch.Clips = append(batch.Clips, v.encSnap.Scene.Clips...)
	if v.svgCurveTbl != nil && len(v.svgCurveTbl.Shapes()) > 1 {
		batch.HasCurveTable = true
		batch.CurveShapes = append(batch.CurveShapes, v.svgCurveTbl.Shapes()...)
		batch.CurveSegs = append(batch.CurveSegs, v.svgCurveTbl.Segs()...)
		batch.CurveBands = append(batch.CurveBands, v.svgCurveTbl.Bands()...)
		batch.CurveIndices = append(batch.CurveIndices, v.svgCurveTbl.Indices()...)
	}
	batch.Resources = v.resolvedTextResources()

	v.resetDirtyTrackingLists()
	v.hasEmittedOnce = true
	v.lastEmitVP = vp
	v.lastEmitScale = scale
	v.lastEmitClear = clearCol
	v.lastEmitAccess = accessOn
	v.surf.PublishCommit(batch)
}

func (v *View) tryEmitDirtyLeavesFast(w, h, scale float32, clearCol [4]float32, opaque, accessOn bool) bool {
	for _, scID := range v.dirtyLeafScopes {
		if scID == 0 || int(scID) >= len(v.scopes) {
			return false
		}
		ss := &v.scopes[scID]
		id := ss.node
		if !ss.alive || !ss.segValid || ss.segID == 0 || id == 0 || int(id) >= v.nodeLen() {
			return false
		}
		hdr := v.hdr(id)
		box, st, vis := v.box(id), v.sty(id), v.vis(id)
		if !hdr.isAlive() || hdr.Flags&(nodeFlagHidden|nodeFlagCollapsed|nodeFlagDeferredLayout|nodeFlagPortal|nodeFlagAnchor) != 0 || hdr.ZOrder != ss.segZ ||
			ss.segScale != scale || ss.segAccessOn != accessOn || ss.segDevOn ||
			box.AbsX != ss.segAbsX || box.AbsY != ss.segAbsY ||
			st.HasScroll || vis.HasTransform || vis.HasFLIP || vis.HasBg || vis.HasBorder || vis.HasShadow || vis.HasBrush || vis.HasOpacity || vis.Isolate || vis.Mask != MaskNone || vis.BlurRadius > 0 || vis.BackdropBlur > 0 || vis.HasColorFilter || vis.HasExport || hdr.ClipMode != ClipNone || v.nodeInteractIf(id) != nil || hdr.HitFlags != 0 {
			return false
		}
	}

	batch := v.surf.AcquireCommit()
	v.snapGen++
	batch.Gen = v.snapGen
	batch.LayoutWidth = w
	batch.LayoutHeight = h
	batch.Scale = scale
	batch.ClearColor = clearCol
	batch.Opaque = opaque
	batch.HasExplicitDamage = true
	batch.FullDamage = false
	batch.FullReplace = false
	batch.OrderChanged = false
	if len(v.pendingEmitDamage) > 0 {
		batch.DamageRects = append(batch.DamageRects, v.pendingEmitDamage...)
	}

	svgStartShapes := 0
	if v.svgCurveTbl != nil {
		svgStartShapes = len(v.svgCurveTbl.Shapes())
	}
	for _, scID := range v.dirtyLeafScopes {
		ss := &v.scopes[scID]
		id := ss.node
		box := v.box(id)
		v.enc.BeginStandaloneSegment(&v.encSnap, w, h, scale, ss.segXF, ss.segParentXF, ss.segClipIdx, ss.segHasParentClp, ss.segParentClip, ss.segAxisClip, ss.segAxisRect)
		ws := emitWalkState{
			batch:    batch,
			snap:     &v.encSnap,
			scale:    scale,
			accessOn: accessOn,
			devOn:    false,
		}
		v.childScopeCounter = 0
		mark := v.enc.MarkSegment()
		skipped := v.emitChildrenZ(id, &ws, ss.segZ, ss.segHasClip, ss.segClip)
		// If a rebuild introduced nested scopes or local layers/transforms/clips, fall back to ordered walk.
		if v.childScopeCounter != 0 || len(v.encSnap.Scene.Transforms) > int(mark.XFStart) || len(v.encSnap.Scene.Clips) > int(mark.ClipStart) || len(v.encSnap.Scene.LayerOps) > mark.LayerOpStart {
			v.surf.PublishCommit(nil)
			_ = skipped
			return false
		}
		nb, hasNB := rt.ComputeRangeScreenBounds(&v.encSnap.Scene, int(mark.ItemStart), mark.LayerOpStart)
		lb, hasLB := rt.ComputeRangeLocalBounds(&v.encSnap.Scene, int(mark.ItemStart))
		delta := batch.AcquireDelta(ss.segID)
		v.enc.FinishSegment(mark, ss.segID, box.AbsX, box.AbsY, false, delta)
		delta.Dynamic = true
		if ss.segXF != 0 {
			if ss.segHasLocalBnds {
				delta.LocalDamage = append(delta.LocalDamage, ss.segLocalBounds)
			}
			if hasLB {
				delta.LocalDamage = append(delta.LocalDamage, lb)
			}
		} else {
			if ss.segHasBounds {
				batch.DamageRects = append(batch.DamageRects, ss.segBounds)
			}
			if hasNB {
				batch.DamageRects = append(batch.DamageRects, nb)
			}
		}
		ss.segBounds, ss.segHasBounds = nb, hasNB
		ss.segLocalBounds, ss.segHasLocalBnds = lb, hasLB
		ss.segOriginX, ss.segOriginY = box.AbsX, box.AbsY
		ss.segAbsX, ss.segAbsY = box.AbsX, box.AbsY
		ss.segSkipped = skipped
		ss.segCanShift = delta.CanShift
		ss.segInsideClip = !ss.segAxisClip || !hasNB || rectContainsRect(ss.segClip, nb)
		v.clearSubtreeEmitDirty(id)
		v.clearEmitDirtyUp(id)
	}
	if v.svgCurveTbl != nil && len(v.svgCurveTbl.Shapes()) != svgStartShapes {
		batch.HasCurveTable = true
		batch.CurveShapes = append(batch.CurveShapes, v.svgCurveTbl.Shapes()...)
		batch.CurveSegs = append(batch.CurveSegs, v.svgCurveTbl.Segs()...)
		batch.CurveBands = append(batch.CurveBands, v.svgCurveTbl.Bands()...)
		batch.CurveIndices = append(batch.CurveIndices, v.svgCurveTbl.Indices()...)
	}
	batch.Resources = v.resolvedTextResources()
	v.pendingEmitDamage = v.pendingEmitDamage[:0]
	v.pendingFullDamage = false
	v.resetDirtyTrackingLists()
	v.surf.PublishCommit(batch)
	return true
}

func (v *View) isPureRetainedTextLeaf(id NodeID, st *LayoutStyle, vis *VisualFacet, hdr *NodeHeader, tx *textNodeState) bool {
	return tx != nil && tx.st != nil && tx.doc == nil && tx.src == nil && len(tx.spans) == 0 &&
		!st.HasScroll && !vis.HasTransform && !vis.HasFLIP && !vis.HasBg && !vis.HasBorder && !vis.HasShadow && !vis.HasBrush && !vis.HasOpacity && !vis.Isolate &&
		vis.Mask == MaskNone && vis.BlurRadius <= 0 && vis.BackdropBlur <= 0 && !vis.HasColorFilter && !vis.HasExport &&
		hdr.ClipMode == ClipNone && v.nodeInteractIf(id) == nil && hdr.HitFlags == 0 &&
		hdr.Flags&(nodeFlagPortal|nodeFlagAnchor|nodeFlagAccess) == 0 &&
		v.draws[id] == nil && v.images[id] == nil && v.svgs[id] == nil && hdr.FirstChild == 0
}

func (v *View) tryEmitDirtyTextLeavesFast(w, h, scale float32, clearCol [4]float32, opaque, accessOn bool) bool {
	for _, id := range v.dirtyTextNodes {
		if id == 0 || int(id) >= v.nodeLen() {
			return false
		}
		hdr, box, st, vis := v.hdr(id), v.box(id), v.sty(id), v.vis(id)
		tx := v.nodeText(id)
		if !hdr.isAlive() || hdr.Kind != nodeText || !v.isPureRetainedTextLeaf(id, st, vis, hdr, tx) ||
			hdr.Flags&(nodeFlagHidden|nodeFlagCollapsed|nodeFlagDeferredLayout) != 0 ||
			!tx.segValid || tx.segID == 0 || tx.segScale != scale || box.AbsX != tx.segOX || box.AbsY != tx.segOY {
			return false
		}
		col := vis.FgRGBA
		if !vis.HasFg {
			col = [4]float32{1, 1, 1, 1}
		}
		if col != tx.segCol {
			return false
		}
	}

	batch := v.surf.AcquireCommit()
	v.snapGen++
	batch.Gen = v.snapGen
	batch.LayoutWidth, batch.LayoutHeight, batch.Scale = w, h, scale
	batch.ClearColor, batch.Opaque = clearCol, opaque
	batch.HasExplicitDamage = true
	batch.FullDamage, batch.FullReplace, batch.OrderChanged = false, false, false
	if len(v.pendingEmitDamage) > 0 {
		batch.DamageRects = append(batch.DamageRects, v.pendingEmitDamage...)
	}

	for _, id := range v.dirtyTextNodes {
		box, vis := v.box(id), v.vis(id)
		tx := v.nodeText(id)
		col := vis.FgRGBA
		if !vis.HasFg {
			col = [4]float32{1, 1, 1, 1}
		}
		v.enc.BeginStandaloneSegment(&v.encSnap, w, h, scale, tx.segXFIdx, tx.segParentXF, tx.segClipIdx, tx.segHasParClp, tx.segParClip, tx.segAxisClip, tx.segAxisRect)
		mark := v.enc.MarkSegment()
		if tx.str != "" {
			if tx.layout == nil && v.textSys != nil {
				tx.layout = v.textSys.LayoutFrom(nil, text.Params{Text: tx.str, Style: tx.style, Width: box.Rect[2], Align: tx.opts.Align})
			}
			_ = v.emitShapedTextLayout(&v.encSnap, tx.layout, box.AbsX, box.AbsY, col, tx.segHasClip, tx.segClip)
		}
		nb, hasNB := rt.ComputeRangeLocalBounds(&v.encSnap.Scene, int(mark.ItemStart))
		delta := batch.AcquireDelta(tx.segID)
		v.enc.FinishSegment(mark, tx.segID, box.AbsX, box.AbsY, false, delta)
		delta.Dynamic = true
		if tx.segHasBnds {
			delta.LocalDamage = append(delta.LocalDamage, tx.segLocalBnds)
		}
		if hasNB {
			delta.LocalDamage = append(delta.LocalDamage, nb)
		}
		tx.segLocalBnds, tx.segHasBnds = nb, hasNB
		v.hdr(id).Dirty &^= nodeDirtySubtreeEmit | nodeDirtyEmitSelf
		v.clearEmitDirtyUp(id)
	}

	batch.Resources = v.resolvedTextResources()
	v.pendingEmitDamage = v.pendingEmitDamage[:0]
	v.pendingFullDamage = false
	v.resetDirtyTrackingLists()
	v.surf.PublishCommit(batch)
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

func (v *View) tryEmitDirtyDocBandsFast(w, h, scale float32, clearCol [4]float32, opaque, accessOn bool) bool {
	if len(v.dirtyDocNodes) != 1 {
		return false
	}
	id := v.dirtyDocNodes[0]
	if id == 0 || int(id) >= v.nodeLen() || !v.hdr(id).isAlive() {
		return false
	}
	tx := v.nodeText(id)
	if tx == nil || tx.doc == nil || len(tx.docBands) == 0 || v.textSys == nil || tx.docScale != scale {
		return false
	}
	box, vis := v.box(id), v.vis(id)
	col := vis.FgRGBA
	if !vis.HasFg {
		col = [4]float32{1, 1, 1, 1}
	}
	ox, oy := box.AbsX, box.AbsY
	if ox != tx.docOX || oy != tx.docOY || col != tx.docCol {
		return false
	}
	dl := tx.doc
	if tx.src != nil && tx.src.Version() != dl.Version() {
		dl.SyncSource()
		tx.srcVer = tx.src.Version()
	}
	totalP := dl.ParagraphCount()
	numBands := (totalP + docBandSize - 1) / docBandSize
	if numBands == 0 || numBands != len(tx.docBands) {
		return false
	}
	totalH := dl.TotalHeight()
	y0, y1 := float32(0), totalH
	if tx.docHasClip {
		y0 = max(float32(tx.docClip.Y)-oy-4, 0)
		y1 = min(float32(tx.docClip.Y+tx.docClip.H)-oy+4, totalH)
		if y1 <= y0 {
			return false
		}
	}
	dl.EnsureWindow(y0, y1)
	pFirst := dl.ParagraphAtY(y0)
	pLast := pFirst
	for pLast < totalP && dl.ParagraphY(pLast) <= y1 {
		pLast++
	}
	if pLast <= pFirst {
		return false
	}
	firstBand := pFirst / docBandSize
	lastBand := (pLast - 1) / docBandSize
	for b := firstBand; b <= lastBand; b++ {
		bc := &tx.docBands[b]
		pStart, pEnd := b*docBandSize, min((b+1)*docBandSize, totalP)
		if !bc.valid || bc.segID == 0 || bc.startPara != pStart || bc.endPara != pEnd {
			return false
		}
	}

	batch := v.surf.AcquireCommit()
	v.snapGen++
	batch.Gen = v.snapGen
	batch.LayoutWidth = w
	batch.LayoutHeight = h
	batch.Scale = scale
	batch.ClearColor = clearCol
	batch.Opaque = opaque
	batch.HasExplicitDamage = true
	batch.FullDamage = false
	batch.FullReplace = false
	batch.OrderChanged = false
	if len(v.pendingEmitDamage) > 0 {
		batch.DamageRects = append(batch.DamageRects, v.pendingEmitDamage...)
	}

	for b := firstBand; b <= lastBand; b++ {
		pStart, pEnd := b*docBandSize, min((b+1)*docBandSize, totalP)
		hash := docBandHash(dl, pStart, pEnd)
		bc := &tx.docBands[b]
		if hash == bc.bandHash {
			continue
		}
		v.enc.BeginStandaloneSegment(&v.encSnap, w, h, scale, tx.docXFIdx, tx.docParentXF, tx.docClipIdx, tx.docHasParClip, tx.docParClip, tx.docAxisClip, tx.docAxisRect)
		mark := v.enc.MarkSegment()
		v.encodeDocBandLocked(dl, pStart, pEnd, ox, oy, scale, col)
		nb, hasNB := rt.ComputeRangeLocalBounds(&v.encSnap.Scene, int(mark.ItemStart))
		delta := batch.AcquireDelta(bc.segID)
		v.enc.FinishSegment(mark, bc.segID, ox, oy, false, delta)
		delta.Dynamic = true
		delta.LocalDamage = appendDocParaLocalDamage(delta.LocalDamage, ox, oy, box.Rect[2], bc, dl, pStart, pEnd)
		if len(delta.LocalDamage) == 0 {
			if bc.localBounds.W > 0 {
				delta.LocalDamage = append(delta.LocalDamage, bc.localBounds)
			}
			if hasNB {
				delta.LocalDamage = append(delta.LocalDamage, nb)
			}
		}
		bc.bandHash = hash
		bc.localBounds = nb
		fillDocBandParaMeta(bc, dl, pStart, pEnd)
	}

	batch.Resources = v.resolvedTextResources()
	v.hdr(id).Dirty &^= nodeDirtySubtreeEmit | nodeDirtyEmitSelf
	v.clearEmitDirtyUp(id)
	v.pendingEmitDamage = v.pendingEmitDamage[:0]
	v.pendingFullDamage = false
	v.resetDirtyTrackingLists()
	v.surf.PublishCommit(batch)
	return true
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
	for ch := first; ch != 0; ch = v.hdr(ch).NextSibling {
		if v.hdr(ch).Flags&nodeFlagPortal == 0 && v.emitSubtreeZ(ch, ws, effZ, hasClip, clip) {
			childSkipped = true
		}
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
				ss.segHasBounds, ss.segValid = false, false
			}
		} else if hdr.isAlive() && hdr.Kind == nodeText && hdr.TextIdx != 0 {
			if tx := v.nodeText(id); tx != nil && tx.segValid {
				tx.segValid = false
			}
		}
		return false
	}
	if hdr.Flags&nodeFlagDeferredLayout != 0 {
		return true
	}
	effZ := max(hdr.ZOrder, minZ)
	box, st, vis := v.box(id), v.sty(id), v.vis(id)
	rect := geom.RectF{X: float64(box.AbsX), Y: float64(box.AbsY), W: float64(box.Rect[2]), H: float64(box.Rect[3])}

	// Leaf Scope segment optimization (only when outside parent LayerOp spans).
	if hdr.Kind == nodeScope && hdr.OwnedScope >= 2 && int(hdr.OwnedScope) < len(v.scopes) &&
		v.enc.CurrentSpan() == 0 && hdr.Flags&(nodeFlagPortal|nodeFlagAnchor) == 0 &&
		!st.HasScroll && !vis.HasTransform && !vis.HasFLIP && !vis.HasBg && !vis.HasBorder && !vis.HasShadow && !vis.HasBrush && !vis.HasOpacity && !vis.Isolate && vis.Mask == MaskNone && vis.BlurRadius <= 0 && vis.BackdropBlur <= 0 && !vis.HasColorFilter && !vis.HasExport && hdr.ClipMode == ClipNone && v.nodeInteractIf(id) == nil && hdr.HitFlags == 0 {
		v.childScopeCounter++
		ss := &v.scopes[hdr.OwnedScope]
		curXF, curClip := v.enc.CurrentTransform(), v.enc.CurrentClip()
		hasParentClip, parentClipNode := v.enc.CurrentClipSnap()
		axisClip, axisRect := v.enc.AxisClipSnap()
		curParentXF := ws.snap.Scene.Transforms[curXF]

		commonMatch := ss.segValid && ss.segID != 0 &&
			ss.segScale == ws.scale && ss.segZ == effZ &&
			ss.segAccessOn == ws.accessOn && ss.segDevOn == ws.devOn &&
			ss.segParentXF == curParentXF && ss.segHasParentClp == hasParentClip &&
			(!hasParentClip || ss.segParentClip == parentClipNode)

		dx, dy := box.AbsX-ss.segOriginX, box.AbsY-ss.segOriginY
		if commonMatch && dx == 0 && dy == 0 && (!hasClip || (ss.segHasClip && ss.segClip == clip) || !ss.segSkipped) {
			if ss.segAbsX != box.AbsX || ss.segAbsY != box.AbsY {
				if !ws.batch.FullDamage && ss.segHasBounds {
					ws.batch.DamageRects = append(ws.batch.DamageRects, ss.segBounds)
					nb := ss.segBounds
					nb.X += float64(box.AbsX - ss.segAbsX)
					nb.Y += float64(box.AbsY - ss.segAbsY)
					ws.batch.DamageRects = append(ws.batch.DamageRects, nb)
					ss.segBounds = nb
				}
				ss.segAbsX, ss.segAbsY = box.AbsX, box.AbsY
			}
			if hdr.Dirty&(nodeDirtySubtreeEmit|nodeDirtyEmitSelf) == 0 {
				v.flushChrome(ws, false)
				ws.batch.Order = append(ws.batch.Order, rt.OrderEntry{ID: ss.segID, BaseXF: curXF, BaseClip: curClip})
				ws.chromeMark = v.enc.MarkSegment()
				return ss.segSkipped
			}
		} else if hdr.Dirty&(nodeDirtySubtreeEmit|nodeDirtyEmitSelf) == 0 && commonMatch && !ws.accessOn && !ws.devOn && !ss.segSkipped && ss.segCanShift && pixelAlignedDelta(dx, ws.scale) && pixelAlignedDelta(dy, ws.scale) {
			shiftedOK := !hasClip || !ss.segHasBounds
			var shiftedBounds geom.RectF
			if ss.segHasBounds {
				shiftedBounds = ss.segBounds
				shiftedBounds.X += float64(box.AbsX - ss.segAbsX)
				shiftedBounds.Y += float64(box.AbsY - ss.segAbsY)
				if !shiftedOK {
					shiftedOK = (!hasParentClip || ss.segInsideClip) && rectContainsRect(clip, shiftedBounds)
				}
			}
			if shiftedOK {
				v.flushChrome(ws, false)
				if !ws.batch.FullDamage && ss.segHasBounds {
					ws.batch.DamageRects = append(ws.batch.DamageRects, ss.segBounds, shiftedBounds)
				}
				ss.segBounds = shiftedBounds
				ss.segAbsX, ss.segAbsY = box.AbsX, box.AbsY
				ws.batch.Order = append(ws.batch.Order, rt.OrderEntry{ID: ss.segID, DX: dx, DY: dy, BaseXF: curXF, BaseClip: curClip})
				ws.chromeMark = v.enc.MarkSegment()
				return false
			}
		}

		// Must encode this scope cleanly. Flush chrome before it, check whether it ends up being a true leaf.
		if ss.segXF == 0 && ss.segHasBounds && !ws.batch.FullDamage && (hdr.Dirty&(nodeDirtySubtreeEmit|nodeDirtyEmitSelf) != 0 || box.AbsX != ss.segAbsX || box.AbsY != ss.segAbsY) {
			ws.batch.DamageRects = append(ws.batch.DamageRects, ss.segBounds)
		}
		v.flushChrome(ws, false)
		startScopes, startOrder, svgStart, mark := v.childScopeCounter, len(ws.batch.Order), len(v.svgItemSlots), v.enc.MarkSegment()
		childSkipped := v.emitChildrenZ(id, ws, effZ, hasClip, clip)
		canRetainLeaf := v.childScopeCounter == startScopes && len(ws.batch.Order) == startOrder && v.enc.CurrentSpan() == 0 && len(v.svgItemSlots) == svgStart && len(ws.snap.Scene.LayerOps) == mark.LayerOpStart && len(ws.snap.Scene.Spans) == mark.SpanStart
		if canRetainLeaf {
			if ss.segID == 0 {
				ss.segID = v.allocSegID()
			}
			delta := ws.batch.AcquireDelta(ss.segID)
			v.enc.FinishSegment(mark, ss.segID, box.AbsX, box.AbsY, ws.devOn, delta)
			delta.Dynamic = true
			nb, hasNB := rt.ComputeRangeScreenBounds(&ws.snap.Scene, int(mark.ItemStart), mark.LayerOpStart)
			lb, hasLB := rt.ComputeRangeLocalBounds(&ws.snap.Scene, int(mark.ItemStart))
			if !ws.batch.FullDamage && (hdr.Dirty&(nodeDirtySubtreeEmit|nodeDirtyEmitSelf) != 0 || !ss.segHasBounds || box.AbsX != ss.segAbsX || box.AbsY != ss.segAbsY) {
				if curXF != 0 {
					if ss.segHasLocalBnds {
						delta.LocalDamage = append(delta.LocalDamage, ss.segLocalBounds)
					}
					if hasLB {
						delta.LocalDamage = append(delta.LocalDamage, lb)
					}
				} else if hasNB {
					ws.batch.DamageRects = append(ws.batch.DamageRects, nb)
				}
			}
			ss.segValid = true
			ss.segScale = ws.scale
			ss.segOriginX, ss.segOriginY = box.AbsX, box.AbsY
			ss.segAbsX, ss.segAbsY = box.AbsX, box.AbsY
			ss.segZ = effZ
			ss.segXF, ss.segClipIdx = curXF, curClip
			ss.segParentXF = curParentXF
			ss.segHasParentClp, ss.segParentClip = hasParentClip, parentClipNode
			ss.segHasClip, ss.segClip = hasClip, clip
			ss.segAxisClip, ss.segAxisRect = axisClip, axisRect
			ss.segSkipped = childSkipped
			ss.segAccessOn, ss.segDevOn = ws.accessOn, ws.devOn
			ss.segCanShift = delta.CanShift
			ss.segBounds, ss.segHasBounds = nb, hasNB
			ss.segLocalBounds, ss.segHasLocalBnds = lb, hasLB
			ss.segInsideClip = !axisClip || !hasNB || rectContainsRect(clip, nb)
			ws.batch.Order = append(ws.batch.Order, rt.OrderEntry{ID: ss.segID, BaseXF: curXF, BaseClip: curClip})
			ws.chromeMark = v.enc.MarkSegment()
		} else {
			if ss.segID != 0 {
				ws.batch.Deletes = append(ws.batch.Deletes, ss.segID)
				ss.segID = 0
			}
			ss.segValid, ss.segHasBounds = false, false
		}
		hdr.Flags |= nodeFlagEmitted
		hdr.Dirty &^= nodeDirtySubtreeEmit | nodeDirtyEmitSelf
		return childSkipped
	}
	if hdr.Kind == nodeText && v.enc.CurrentSpan() == 0 && !ws.accessOn && !ws.devOn {
		if tx := v.nodeText(id); v.isPureRetainedTextLeaf(id, st, vis, hdr, tx) {
			v.childScopeCounter++
			curXF, curClip := v.enc.CurrentTransform(), v.enc.CurrentClip()
			hasParClip, parClipNode := v.enc.CurrentClipSnap()
			axisClip, axisRect := v.enc.AxisClipSnap()
			curParentXF := ws.snap.Scene.Transforms[curXF]
			col := vis.FgRGBA
			if !vis.HasFg {
				col = [4]float32{1, 1, 1, 1}
			}
			clean := hdr.Dirty&(nodeDirtySubtreeEmit|nodeDirtyEmitSelf) == 0
			if tx.segValid && tx.segID != 0 && clean && tx.segScale == ws.scale && tx.segOX == box.AbsX && tx.segOY == box.AbsY &&
				tx.segCol == col && tx.segParentXF == curParentXF && tx.segHasParClp == hasParClip &&
				(!hasParClip || tx.segParClip == parClipNode) && (!hasClip || (tx.segHasClip && tx.segClip == clip)) {
				v.flushChrome(ws, false)
				ws.batch.Order = append(ws.batch.Order, rt.OrderEntry{ID: tx.segID, BaseXF: curXF, BaseClip: curClip})
				ws.chromeMark = v.enc.MarkSegment()
				hdr.Flags |= nodeFlagEmitted
				return false
			}
			v.flushChrome(ws, false)
			if tx.segID == 0 {
				tx.segID = v.allocSegID()
			}
			mark := v.enc.MarkSegment()
			if tx.str != "" {
				if tx.layout == nil && v.textSys != nil {
					tx.layout = v.textSys.LayoutFrom(nil, text.Params{Text: tx.str, Style: tx.style, Width: box.Rect[2], Align: tx.opts.Align})
				}
				_ = v.emitShapedTextLayout(ws.snap, tx.layout, box.AbsX, box.AbsY, col, hasClip, clip)
			}
			nb, hasNB := rt.ComputeRangeLocalBounds(&ws.snap.Scene, int(mark.ItemStart))
			delta := ws.batch.AcquireDelta(tx.segID)
			v.enc.FinishSegment(mark, tx.segID, box.AbsX, box.AbsY, ws.devOn, delta)
			delta.Dynamic = true
			if !ws.batch.FullDamage && (hdr.Dirty&(nodeDirtySubtreeEmit|nodeDirtyEmitSelf) != 0 || tx.segOX != box.AbsX || tx.segOY != box.AbsY) {
				if tx.segHasBnds {
					delta.LocalDamage = append(delta.LocalDamage, tx.segLocalBnds)
				}
				if hasNB {
					delta.LocalDamage = append(delta.LocalDamage, nb)
				}
			}
			tx.segXFIdx, tx.segParentXF = curXF, curParentXF
			tx.segClipIdx, tx.segHasParClp, tx.segParClip = curClip, hasParClip, parClipNode
			tx.segAxisClip, tx.segAxisRect = axisClip, axisRect
			tx.segHasClip, tx.segClip = hasClip, clip
			tx.segCol, tx.segScale, tx.segOX, tx.segOY = col, ws.scale, box.AbsX, box.AbsY
			tx.segLocalBnds, tx.segHasBnds, tx.segValid = nb, hasNB, true
			ws.batch.Order = append(ws.batch.Order, rt.OrderEntry{ID: tx.segID, BaseXF: curXF, BaseClip: curClip})
			ws.chromeMark = v.enc.MarkSegment()
			hdr.Flags |= nodeFlagEmitted
			hdr.Dirty &^= nodeDirtySubtreeEmit | nodeDirtyEmitSelf
			return false
		}
	}
	if hdr.Kind == nodeScope && hdr.OwnedScope >= 2 {
		v.childScopeCounter++
	}
	if !ws.batch.FullDamage && hdr.Dirty&nodeDirtyEmitSelf != 0 && hdr.Kind != nodeScope {
		skipDocBox := false
		if hdr.Kind == nodeText {
			if tx := v.nodeText(id); tx != nil && tx.doc != nil && len(tx.docBands) > 0 &&
				!vis.HasBg && !vis.HasBorder && !vis.HasShadow && !vis.HasBrush {
				skipDocBox = true
			}
		}
		if !skipDocBox {
			if dr := v.paddedNodeScreenRect(id, box.Rect[2], box.Rect[3]); dr.W > 0 && dr.H > 0 {
				ws.batch.DamageRects = append(ws.batch.DamageRects, dr)
			}
		}
	}
	hdr.Flags |= nodeFlagEmitted
	hdr.Dirty &^= nodeDirtySubtreeEmit | nodeDirtyEmitSelf

	// 1. Optional Transform (static 2D/3D, animated Float channels, or FLIP).
	pushedXF := false
	var xfIdx uint16
	tr := v.transforms[id]
	var opCh rt.ChannelID
	opVal, hasOpCh := float32(1), false
	if tr != nil && tr.chOpacity.handle != 0 {
		if ch, val, ok := v.resolveFloatChannel(tr.chOpacity, &v.ctx); ok {
			opCh, opVal, hasOpCh = ch, val, true
		}
	}
	hasXF := tr != nil && (tr.hasMat4 || tr.tx != 0 || tr.ty != 0 || tr.hasScale || tr.hasRot || tr.chX.handle != 0 || tr.chY.handle != 0 || tr.chSX.handle != 0 || tr.chSY.handle != 0 || tr.chRot.handle != 0)
	childHasClip, childClip := hasClip, clip
	if hasXF || vis.HasFLIP {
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
		if tr != nil && tr.hasMat4 {
			xfIdx = v.enc.PushTransformMat4(tr.mat4, false)
		} else {
			t2, baseT2 := scene.Transform2D{1, 0, 0, 1, 0, 0}, scene.Transform2D{1, 0, 0, 1, 0, 0}
			if tr != nil {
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
			}
			xfIdx = v.enc.PushTransform2D(t2, false)
			if tr != nil {
				v.bindTransformChannels(id, xfIdx, baseT2, box, rect, tr)
			}
			if vis.HasFLIP {
				v.enc.BindChannel(rt.ChannelBind{TargetKind: rt.TargetTransform2D, TargetSlot: uint32(xfIdx), BaseTransform: t2, FLIPKey: vis.FLIPKey, Bounds: rect})
			}
		}
	}

	// 2. Optional Layer Isolation / Blend / Mask / Effect / Backdrop / Export.
	if vis.BackdropBlur > 0 {
		v.enc.PushLayer(scene.LayerOp{Kind: scene.LayerOpBackdrop, BlurRadius: vis.BackdropBlur, EffectPad: uint16(math.Ceil(float64(vis.BackdropBlur * 2))), Bounds: rect})
		v.enc.PopLayer()
	}
	leafOp := hasOpCh && !vis.Isolate && hdr.FirstChild == 0 && !vis.HasBorder && !vis.HasShadow && !vis.HasBrush && hdr.Kind != nodeText && v.draws[id] == nil && v.images[id] == nil && v.svgs[id] == nil && vis.HasBg && vis.Mask == MaskNone && vis.BlurRadius <= 0 && !vis.HasColorFilter && !vis.HasExport
	pushedLayer := vis.Isolate || (!leafOp && ((vis.HasOpacity && vis.Opacity < 0.999) || hasOpCh)) || vis.Mask != MaskNone || vis.BlurRadius > 0 || vis.HasColorFilter || vis.HasExport
	if pushedLayer {
		kind := scene.LayerOpPush
		if vis.HasExport {
			kind = scene.LayerOpExport
		} else if vis.Mask != MaskNone {
			kind = scene.LayerOpMaskBegin
		}
		op := scene.LayerOp{
			Kind: kind, Blend: vis.Blend, Mask: vis.Mask, ExportOnly: vis.ExportOnly, ExportID: vis.ExportID,
			EffectPad: uint16(math.Ceil(float64(vis.BlurRadius * 2))), Opacity: vis.Opacity, BlurRadius: vis.BlurRadius, ColorFilter: vis.ColorFilter, Bounds: rect,
		}
		if !vis.HasOpacity {
			op.Opacity = 1
		}
		v.enc.PushLayer(op)
		if hasOpCh && !leafOp && kind != scene.LayerOpExport {
			if opIdx := v.enc.LastLayerOpIdx(); opIdx >= 0 {
				v.enc.BindChannel(rt.ChannelBind{TargetKind: rt.TargetLayerOpacity, Channel: opCh, TargetSlot: uint32(opIdx), Bounds: rect, NodeID: uint64(id)})
			}
		}
	}

	// 3. Node own outer chrome (outer drop shadows, Fill, Brush, Border, Hover).
	if vis.HasShadow {
		maxRad := max(max(vis.Radii[0], vis.Radii[1]), max(vis.Radii[2], vis.Radii[3]))
		for _, sh := range v.shadows[id] {
			if !sh.active() || sh.Inset {
				continue
			}
			pad := float32(math.Ceil(float64(max(sh.Spread, 0) + max(sh.Blur, 0)*2.5)))
			sx, sy := float32(rect.X)+sh.OffsetX, float32(rect.Y)+sh.OffsetY
			v.enc.EmitItem(scene.KindShadow, 0, 0, scene.PackXFFlags(v.enc.CurrentTransform(), 0),
				[4]float32{sx, sy, float32(rect.W), float32(rect.H)},
				sh.Color.Premul(), [4]float32{sh.Blur, sh.Spread, maxRad, 0}, 0,
				[4]float32{sx - pad, sy - pad, sx + float32(rect.W) + pad, sy + float32(rect.H) + pad},
				scene.BucketUnified)
		}
	}

	var borderW float32
	var borderCol [4]float32
	if vis.HasBorder {
		if b, ok := v.borders[id]; ok && b.active() {
			borderW = max(b.Width, max(b.Sides[0], max(b.Sides[1], max(b.Sides[2], b.Sides[3]))))
			borderCol = b.Color.Premul()
		}
	}

	var bgItem rt.ItemHandle
	if vis.HasBrush {
		if br, ok := v.brushes[id]; ok && br.Active() {
			bgItem = v.emitBrushRect(ws.snap, rect, vis.Radii, br)
		}
		if borderW > 0 && rect.W > 0 && rect.H > 0 {
			v.enc.FillRectBorder(rect, vis.Radii, [4]float32{}, borderW, borderCol, 0, scene.KindRect, scene.BucketUnified)
		}
	} else if (vis.HasBg || borderW > 0) && rect.W > 0 && rect.H > 0 {
		col := vis.BgRGBA
		if !vis.HasBg {
			col = [4]float32{}
		}
		initCol := col
		if leafOp {
			a := clamp01(opVal)
			initCol = [4]float32{col[0] * a, col[1] * a, col[2] * a, col[3] * a}
		}
		bgItem = v.enc.FillRectBorder(rect, vis.Radii, initCol, borderW, borderCol, 0, scene.KindRect, scene.BucketUnified)
		if bgItem.Gen != 0 {
			if ws.devOn {
				for uint32(len(ws.snap.DevItemToNode)) <= bgItem.Slot {
					ws.snap.DevItemToNode = append(ws.snap.DevItemToNode, 0)
				}
				ws.snap.DevItemToNode[bgItem.Slot] = uint64(id)
			}
			if leafOp {
				v.enc.BindChannel(rt.ChannelBind{TargetKind: rt.TargetParamColor, Channel: opCh, ItemSlot: bgItem.Slot, ToColor: col, Bounds: rect})
			} else if cb, ok := v.colorBinds[id]; ok && cb.bg.handle != 0 {
				if ch, fromC, toC, okCh := v.resolveColorChannel(cb.bg, &v.ctx); okCh {
					v.enc.BindChannel(rt.ChannelBind{TargetKind: rt.TargetParamColor, Channel: ch, ItemSlot: bgItem.Slot, FromColor: fromC, ToColor: toC, Bounds: rect})
				}
			}
		}
	}

	in := v.nodeInteractIf(id)
	if in != nil && in.hasHover && bgItem.Gen != 0 {
		hoverCol := vis.BgRGBA
		if in.hover.Style.mask&styleBg != 0 {
			hoverCol = in.hover.Style.bg.Premul()
		}
		v.enc.BindTransientHover(bgItem, uint64(id), hdr.Gen, 0, vis.BgRGBA, hoverCol, rect, float32(in.hover.Spring.Stiffness), float32(in.hover.Spring.Damping))
	}

	// 4. Optional Clip (explicit ClipMode or Scroll container viewport clip), inset shadows, Custom Draw, SVG/Image, Text.
	pushedClip := false
	if hdr.ClipMode != ClipNone || st.HasScroll {
		pushedClip = true
		var clipFlags uint32
		radii := vis.Radii
		if hdr.ClipMode == ClipRect || (hdr.ClipMode == ClipNone && st.HasScroll) {
			radii = [4]float32{}
		} else {
			if hdr.CornerStyle == CornerContinuous {
				clipFlags |= uint32(scene.ClipFlagSquircle)
			} else if hdr.CornerStyle == CornerBevel {
				clipFlags |= uint32(scene.ClipFlagBevel)
			}
			if radii[0] == radii[1] && radii[1] == radii[2] && radii[2] == radii[3] {
				clipFlags |= uint32(scene.ClipFlagUniform)
			}
		}
		v.enc.PushClipRect([4]float32{box.AbsX, box.AbsY, box.Rect[2], box.Rect[3]}, radii, clipFlags)
	}

	if vis.HasShadow {
		maxRad := max(max(vis.Radii[0], vis.Radii[1]), max(vis.Radii[2], vis.Radii[3]))
		for _, sh := range v.shadows[id] {
			if !sh.active() || !sh.Inset {
				continue
			}
			pad := float32(math.Ceil(float64(max(sh.Spread, 0) + max(sh.Blur, 0)*2.5)))
			sx, sy := float32(rect.X)+sh.OffsetX, float32(rect.Y)+sh.OffsetY
			v.enc.EmitItem(scene.KindShadow, 0, 0, scene.PackXFFlags(v.enc.CurrentTransform(), scene.FlagInsetShadow),
				[4]float32{sx, sy, float32(rect.W), float32(rect.H)},
				sh.Color.Premul(), [4]float32{sh.Blur, sh.Spread, maxRad, 0}, 0,
				[4]float32{sx - pad, sy - pad, sx + float32(rect.W) + pad, sy + float32(rect.H) + pad},
				scene.BucketUnified)
		}
	}

	if hdr.Kind == nodeText {
		if v.emitTextNode(id, ws, box, vis, childHasClip, childClip) {
			skipped = true
		}
	}
	if fn := v.draws[id]; fn != nil {
		fn(v.enc, rect)
	}
	if im := v.images[id]; im != nil {
		v.emitImageNode(id, rect, im)
	}
	if sv := v.svgs[id]; sv != nil {
		v.emitSVGNode(ws.snap, rect, sv)
	}

	// 5. Spatial Hit, Scroll, Anchor, Viewport & Lazy Accessibility.
	var scrollChX, scrollChY rt.ChannelID
	var scrollOX, scrollOY, scrollOverscan float32
	pushedScrollXF := false
	hitFlags := hit.NodeFlags(hdr.HitFlags)
	if in != nil && in.hasInput && in.input.OnScroll != nil {
		hitFlags |= hit.FlagScrollHandler
	}
	if st.HasScroll {
		if sn := v.scrolls[id]; sn != nil {
			scrollChX, scrollChY = ensureScrollChannels(v, id, sn)
			v.enc.AddScrollHit(uint64(id), hdr.Gen, rect, scrollChX, scrollChY, hitFlags, effZ, in != nil)
			if scrollChX.Valid() || scrollChY.Valid() {
				pushedScrollXF = true
				sxf := v.enc.PushTransform2D(scene.Transform2D{1, 0, 0, 1, 0, 0}, true)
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
					BaseTransform: scene.Transform2D{1, 0, 0, 1, 0, 0},
					AxisX:         axX,
					AxisY:         axY,
					Bounds:        rect,
				})
			}
			scrollOX, scrollOY = v.scrollOffsetForLayout(id)
			if !ws.batch.FullDamage && v.hasEmittedOnce && (scrollOX != sn.lastEmitScrollX || scrollOY != sn.lastEmitScrollY) {
				ws.batch.DamageRects = append(ws.batch.DamageRects, rect)
			}
			sn.lastEmitScrollX, sn.lastEmitScrollY = scrollOX, scrollOY
			if childHasClip && rect.W > 0 && rect.H > 0 {
				base := rectIntersectClip(childClip, rect)
				axes := sn.opts.Axes
				if axes == ScrollNone {
					axes = ScrollVertical
				}
				var ovX, ovY float64
				if axes&ScrollHorizontal != 0 {
					ovX = max(rect.W, 512)
				}
				if axes&ScrollVertical != 0 {
					ovY = max(rect.H, 512)
				}
				scrollOverscan = float32(max(ovX, ovY))
				childClip = geom.RectF{X: base.X + float64(scrollOX) - ovX, Y: base.Y + float64(scrollOY) - ovY, W: base.W + 2*ovX, H: base.H + 2*ovY}
			}
		}
	} else if hdr.ClipMode != ClipNone && childHasClip && rect.W > 0 && rect.H > 0 {
		childClip = rectIntersectClip(childClip, rect)
	}
	if !st.HasScroll && (hitFlags != 0 || in != nil) {
		hasHandler := in != nil && (in.hasInput || in.onClick != nil || in.onPointerDown != nil || in.onHover != nil || in.onKeyDown != nil || in.onFocus != nil || in.onBlur != nil || in.focusable)
		v.enc.AddHit(uint64(id), hdr.Gen, rect, hitFlags, effZ, hdr.Cursor, hasHandler)
	}

	if hdr.Flags&nodeFlagAnchor != 0 {
		v.enc.AddAnchor(uint64(id), rect, effZ, true)
	}
	if hdr.Flags&nodeFlagViewport != 0 {
		if vpNode := v.viewports[id]; vpNode != nil {
			v.enc.AddViewport(rt.ViewportWindow{ViewportID: vpNode.vpID, ScrollChannelX: scrollChX, ScrollChannelY: scrollChY, ViewportW: box.Rect[2], ViewportH: box.Rect[3], OverscanPx: vpNode.opts.Overscan, ContentW: box.ContentW, ContentH: vpNode.totalH})
		}
	}
	if ws.accessOn && hdr.Flags&nodeFlagAccess != 0 {
		if an, ok := v.buildAccessNode(id); ok {
			v.enc.AddAccessNode(an)
		}
	}

	// 6. Emit children (preserving ZOrder / negZ ordering cleanly).
	childSkipped := v.emitChildrenZ(id, ws, effZ, childHasClip, childClip)
	if st.HasScroll {
		if childSkipped && hdr.Flags&nodeFlagViewport == 0 && (scrollChX.Valid() || scrollChY.Valid()) && scrollOverscan > 0 {
			v.enc.AddViewport(rt.ViewportWindow{
				ViewportID: (1 << 63) | uint64(id), ScrollChannelX: scrollChX, ScrollChannelY: scrollChY,
				ViewportW: box.Rect[2], ViewportH: box.Rect[3], OverscanPx: scrollOverscan,
				OriginX: scrollOX, OriginY: scrollOY, ContentW: box.ContentW, ContentH: box.ContentH,
			})
		}
	} else if childSkipped {
		skipped = true
	}

	if pushedScrollXF {
		v.enc.PopTransform()
	}
	if pushedClip {
		v.enc.PopClip()
	}
	if pushedLayer {
		v.enc.PopLayer()
	}
	if pushedXF {
		v.enc.PopTransform()
	}
	return skipped
}

func (v *View) bindTransformChannels(id NodeID, xfIdx uint16, base scene.Transform2D, box *LayoutBox, rect geom.RectF, tr *transformNodeState) {
	chX, _, okX := v.resolveFloatChannel(tr.chX, &v.ctx)
	chY, _, okY := v.resolveFloatChannel(tr.chY, &v.ctx)
	scExpr := tr.chSX
	if scExpr.handle == 0 {
		scExpr = tr.chSY
	}
	chSc, _, okSc := v.resolveFloatChannel(scExpr, &v.ctx)
	chRot, _, okRot := v.resolveFloatChannel(tr.chRot, &v.ctx)
	if !okX && !okY && !okSc && !okRot {
		return
	}
	cb := rt.ChannelBind{
		TargetKind: rt.TargetTransform2D, Channel: chX, ChannelY: chY, ChannelScale: chSc, ChannelRot: chRot,
		TargetSlot: uint32(xfIdx), BaseTransform: base, AxisX: 1, AxisY: 1,
		HasScale: okSc || tr.hasScale, HasRot: okRot || tr.hasRot, HasOrigin: tr.hasOrigin,
		ScaleSpan: 1, SnapText: okSc, Bounds: rect, NodeID: uint64(id),
	}
	if tr.hasOrigin {
		cb.OriginX, cb.OriginY = box.AbsX+box.Rect[2]*tr.ox, box.AbsY+box.Rect[3]*tr.oy
	}
	v.enc.BindChannel(cb)
}

func (v *View) emitBrushRect(snap *rt.FrameSnapshot, rect geom.RectF, radii [4]float32, br Brush) rt.ItemHandle {
	stopStart := uint32(len(snap.Scene.GradStops))
	stopCount := uint32(br.StopCount())
	for i := range int(stopCount) {
		st := br.StopAt(i)
		snap.Scene.GradStops = append(snap.Scene.GradStops, scene.GradientStopGPU{Color: st.Color.Premul(), Offset: st.Offset})
	}
	var c0, c1 [4]float32
	var t0, t1 float32
	if stopCount > 0 {
		s0 := br.StopAt(0)
		c0, t0 = s0.Color.Premul(), s0.Offset
	}
	if stopCount > 1 {
		s1 := br.StopAt(int(stopCount - 1))
		c1, t1 = s1.Color.Premul(), s1.Offset
	}
	spreadAndInterp := uint32(br.Spread)
	var bKind scene.BrushKind = scene.BrushLinearGradient
	var fl scene.ItemFlags = scene.FlagRadii4Packed | scene.FlagGradMultiStop
	if br.Kind == BrushRadial {
		bKind = scene.BrushRadialGradient
		fl |= scene.FlagGradRadial
	} else if br.Kind == BrushConic {
		bKind = scene.BrushConicGradient
		fl |= scene.FlagGradConic
	}
	if br.Space == MixOklab {
		spreadAndInterp |= scene.BrushFlagInterpOKLab
		fl |= scene.FlagGradOklab
	} else {
		spreadAndInterp |= scene.BrushFlagInterpLinear
	}
	bIdx := uint32(len(snap.Scene.Brushes))
	snap.Scene.Brushes = append(snap.Scene.Brushes, scene.BrushGPU{
		Kind: bKind, Flags: scene.PackMultiStopBrushFlags(spreadAndInterp, uint16(stopStart), uint8(stopCount)),
		P0: br.P0, P1: br.P1, Color0: c0, Color1: c1, Stops: [2]float32{t0, t1},
	})
	return v.enc.EmitItem(scene.KindGradient, 0, uint8(bIdx&0xff), scene.PackXFFlags(v.enc.CurrentTransform(), fl),
		[4]float32{float32(rect.X), float32(rect.Y), float32(rect.W), float32(rect.H)},
		c0, radii, float32(bIdx), [4]float32{float32(rect.X), float32(rect.Y), float32(rect.X + rect.W), float32(rect.Y + rect.H)}, scene.BucketUnified)
}

func (v *View) emitTextNode(id NodeID, ws *emitWalkState, box *LayoutBox, vis *VisualFacet, hasClip bool, clip geom.RectF) bool {
	tx := v.nodeText(id)
	if tx == nil {
		return false
	}
	col := vis.FgRGBA
	if !vis.HasFg {
		col = [4]float32{1, 1, 1, 1}
	}
	if tx.src != nil && tx.doc == nil && v.textSys != nil && len(tx.spans) == 0 && tx.opts.MaxLines == 0 {
		v.ensureDocLayout(tx, box.Rect[2], v.effectiveDir(id) == DirRTL)
	}
	if tx.doc != nil {
		return v.emitDocTextLayout(ws, tx, tx.doc, box.AbsX, box.AbsY, box.Rect[2], col, hasClip, clip)
	}
	if tx.str == "" {
		return false
	}
	if tx.layout == nil && v.textSys != nil {
		tx.layout = v.textSys.LayoutFrom(nil, text.Params{Text: tx.str, Style: tx.style, Width: box.Rect[2], Align: tx.opts.Align})
	}
	return v.emitShapedTextLayout(ws.snap, tx.layout, box.AbsX, box.AbsY, col, hasClip, clip)
}

func textShadeForColor(col [4]float32) text.Shade {
	unpremul := max(col[3], 1e-3)
	return text.ShadeOf(
		uint8(min(max(col[0]/unpremul*255+0.5, 0), 255)),
		uint8(min(max(col[1]/unpremul*255+0.5, 0), 255)),
		uint8(min(max(col[2]/unpremul*255+0.5, 0), 255)),
	)
}

func (v *View) appendLineGlyphsLocked(buf []scene.GlyphPosInput, line *text.Line, ox, oy, lineBaseY, scale float32, shade text.Shade, lineSeq uint32) []scene.GlyphPosInput {
	for gi := range line.Glyphs {
		g := line.Glyphs[gi]
		if g.Object || g.Font == nil {
			continue
		}
		penX := (ox + g.X) * scale
		img := v.textSys.GlyphLocked(g.Font, g.ID, scale, penX, shade, false)
		if !img.OK || img.W == 0 || img.H == 0 {
			continue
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
			W: float32(img.W) / scale, H: float32(img.H) / scale,
			Page: uint32(img.Page), AtlasKind: uint32(ak),
		}
		mIdx := v.enc.ResolveGlyphMetric(metric)
		flags := uint16(scene.FlagSnapText)
		if img.Colored {
			flags |= uint16(scene.FlagColorEmoji)
		}
		penY := (oy + lineBaseY + line.GlyphY(g)) * scale
		localX := (float32(math.Floor(float64(penX)))+img.Left)/scale - ox
		localY := (float32(math.Floor(float64(penY+0.5)))+img.Top)/scale - oy
		buf = append(buf, scene.GlyphPosInput{X: localX, Y: localY, MetricIdx: mIdx, Flags: flags, LineIdx: lineSeq})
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

func (v *View) encodeDocBandLocked(dl *text.DocLayout, pStart, pEnd int, ox, oy, scale float32, col [4]float32) {
	shade := textShadeForColor(col)
	buf := v.glyphInputScratch[:0]
	var lineSeq uint32
	v.textSys.Lock()
	for p := pStart; p < pEnd; p++ {
		paraY := dl.ParagraphY(p)
		lines := dl.ParagraphLines(p)
		for li := range lines {
			buf = v.appendLineGlyphsLocked(buf, &lines[li], ox, oy, paraY, scale, shade, lineSeq)
			lineSeq++
		}
	}
	v.textSys.Unlock()
	v.glyphInputScratch = buf
	if len(buf) > 0 {
		v.enc.EmitGlyphRun(buf, ox, oy, col, 0, scene.BucketUnified)
	}
}

func (v *View) emitDocTextLayout(ws *emitWalkState, tx *textNodeState, dl *text.DocLayout, ox, oy, width float32, col [4]float32, hasClip bool, clip geom.RectF) (skipped bool) {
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

	totalP := dl.ParagraphCount()
	// Fallback to inline emit when inside a LayerOp span, Dev/Access active, or empty.
	if v.enc.CurrentSpan() != 0 || ws.accessOn || ws.devOn || totalP == 0 {
		shade := textShadeForColor(col)
		buf := v.glyphInputScratch[:0]
		var lineSeq uint32
		v.textSys.Lock()
		dl.ForEachVisibleLine(y0, y1, func(_ int, _ int, paraY float32, line *text.Line) bool {
			buf = v.appendLineGlyphsLocked(buf, line, ox, oy, paraY, scale, shade, lineSeq)
			lineSeq++
			return true
		})
		v.textSys.Unlock()
		v.glyphInputScratch = buf
		if len(buf) > 0 {
			v.enc.EmitGlyphRun(buf, ox, oy, col, 0, scene.BucketUnified)
		}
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

		curXF, curClip := v.enc.CurrentTransform(), v.enc.CurrentClip()
		hasParClip, parClipNode := v.enc.CurrentClipSnap()
		axisClip, axisRect := v.enc.AxisClipSnap()
		tx.docXFIdx = curXF
		tx.docParentXF = ws.snap.Scene.Transforms[curXF]
		tx.docClipIdx = curClip
		tx.docHasParClip, tx.docParClip = hasParClip, parClipNode
		tx.docHasClip, tx.docClip = hasClip, clip
		tx.docAxisClip, tx.docAxisRect = axisClip, axisRect
		tx.docCol, tx.docScale, tx.docOX, tx.docOY = col, scale, ox, oy

		v.flushChrome(ws, false)
		for b := firstBand; b <= lastBand; b++ {
			pStart, pEnd := b*docBandSize, min((b+1)*docBandSize, totalP)
			hash := docBandHash(dl, pStart, pEnd)
			bc := &tx.docBands[b]
			if bc.valid && bc.segID != 0 && bc.startPara == pStart && bc.endPara == pEnd &&
				bc.bandHash == hash && bc.ox == ox && bc.oy == oy && bc.scale == scale &&
				bc.col == col && bc.baseXF == curXF && bc.baseClip == curClip {
				ws.batch.Order = append(ws.batch.Order, rt.OrderEntry{ID: bc.segID, BaseXF: curXF, BaseClip: curClip})
				continue
			}
			if bc.segID == 0 {
				bc.segID = v.allocSegID()
			}
			mark := v.enc.MarkSegment()
			v.encodeDocBandLocked(dl, pStart, pEnd, ox, oy, scale, col)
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
			ws.batch.Order = append(ws.batch.Order, rt.OrderEntry{ID: bc.segID, BaseXF: curXF, BaseClip: curClip})
			bc.startPara, bc.endPara = pStart, pEnd
			bc.bandHash = hash
			bc.ox, bc.oy, bc.scale, bc.col = ox, oy, scale, col
			bc.baseXF, bc.baseClip = curXF, curClip
			bc.localBounds = nb
			fillDocBandParaMeta(bc, dl, pStart, pEnd)
			bc.valid = true
		}
		ws.chromeMark = v.enc.MarkSegment()
		return skipped
	}

	// Nil tx fallback.
	shade := textShadeForColor(col)
	buf := v.glyphInputScratch[:0]
	var lineSeq uint32
	v.textSys.Lock()
	dl.ForEachVisibleLine(y0, y1, func(_ int, _ int, paraY float32, line *text.Line) bool {
		buf = v.appendLineGlyphsLocked(buf, line, ox, oy, paraY, scale, shade, lineSeq)
		lineSeq++
		return true
	})
	v.textSys.Unlock()
	v.glyphInputScratch = buf
	if len(buf) > 0 {
		v.enc.EmitGlyphRun(buf, ox, oy, col, 0, scene.BucketUnified)
	}
	return skipped
}

func (v *View) emitShapedTextLayout(snap *rt.FrameSnapshot, layout *text.Layout, ox, oy float32, col [4]float32, hasClip bool, clip geom.RectF) (skipped bool) {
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
	scale, shade := max(snap.Scene.Scale, 1), textShadeForColor(col)
	buf := v.glyphInputScratch[:0]
	v.textSys.Lock()
	for li := l0; li < l1; li++ {
		buf = v.appendLineGlyphsLocked(buf, &layout.Lines[li], ox, oy, 0, scale, shade, uint32(li))
	}
	v.textSys.Unlock()
	v.glyphInputScratch = buf
	if len(buf) > 0 {
		v.enc.EmitGlyphRun(buf, ox, oy, col, 0, scene.BucketUnified)
	}
	return skipped
}
