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
	batch          *rt.CommitBatch
	snap           *rt.FrameSnapshot
	scale          float32
	accessOn       bool
	devOn          bool
	inExiting      bool
	chromeMark     rt.SegmentMark
	chromeIdx      int
	dynamicXFDepth int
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
		v.nodeInteractIf(id) == nil && hdr.HitFlags == 0
}

func (v *View) isPureRetainedLeafBase(id NodeID, st *LayoutStyle, vis *VisualFacet, hdr *NodeHeader) bool {
	return hdr.FirstChild == 0 &&
		!st.HasScroll && !vis.HasTransform && !vis.HasFLIP &&
		!vis.HasOpacity && !vis.Isolate && vis.Mask == MaskNone &&
		vis.BlurRadius <= 0 && vis.BackdropBlur <= 0 &&
		!vis.HasColorFilter && !vis.HasExport && hdr.ClipMode == ClipNone &&
		v.nodeInteractIf(id) == nil && hdr.HitFlags == 0 &&
		hdr.Flags&(nodeFlagPortal|nodeFlagAnchor|nodeFlagAccess) == 0 &&
		v.images[id] == nil && v.svgs[id] == nil
}

func (v *View) isPureRetainedTextLeaf(id NodeID, st *LayoutStyle, vis *VisualFacet, hdr *NodeHeader, tx *textNodeState) bool {
	return tx != nil && tx.st != nil && tx.doc == nil && tx.src == nil && len(tx.spans) == 0 &&
		!vis.HasBg && !vis.HasBorder && !vis.HasShadow && !vis.HasBrush &&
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

func (v *View) emitBoxShadows(id NodeID, vis *VisualFacet, rect geom.RectF, inset bool) {
	if !vis.HasShadow {
		return
	}
	maxRad := max(max(vis.Radii[0], vis.Radii[1]), max(vis.Radii[2], vis.Radii[3]))
	var fl scene.ItemFlags
	if inset {
		fl = scene.FlagInsetShadow
	}
	for _, sh := range v.shadows[id] {
		if !sh.active() || sh.Inset != inset {
			continue
		}
		pad := float32(math.Ceil(float64(max(sh.Spread, 0) + max(sh.Blur, 0)*2.5)))
		sx, sy := float32(rect.X)+sh.OffsetX, float32(rect.Y)+sh.OffsetY
		v.enc.EmitItem(scene.KindShadow, 0, 0, scene.PackXFFlags(v.enc.CurrentTransform(), fl),
			[4]float32{sx, sy, float32(rect.W), float32(rect.H)},
			sh.Color.Premul(), [4]float32{sh.Blur, sh.Spread, maxRad, 0}, 0,
			[4]float32{sx - pad, sy - pad, sx + float32(rect.W) + pad, sy + float32(rect.H) + pad},
			scene.BucketUnified)
	}
}

func (v *View) emitBoxSurface(id NodeID, snap *rt.FrameSnapshot, vis *VisualFacet, rect geom.RectF, leafOp bool, opVal float32, devOn bool) rt.ItemHandle {
	var borderW float32
	var borderCol [4]float32
	if vis.HasBorder {
		if b, ok := v.borders[id]; ok && b.active() {
			borderW = max(b.Width, max(b.Sides[0], max(b.Sides[1], max(b.Sides[2], b.Sides[3]))))
			borderCol = b.Color.Premul()
		}
	}
	if vis.HasBrush {
		var bgItem rt.ItemHandle
		if br, ok := v.brushes[id]; ok && br.Active() {
			bgItem = v.emitBrushRect(snap, rect, vis.Radii, br)
		}
		if borderW > 0 && rect.W > 0 && rect.H > 0 {
			v.enc.FillRectBorder(rect, vis.Radii, [4]float32{}, borderW, borderCol, 0, scene.KindRect, scene.BucketUnified)
		}
		return bgItem
	}
	if (vis.HasBg || borderW > 0) && rect.W > 0 && rect.H > 0 {
		col := vis.BgRGBA
		if !vis.HasBg {
			col = [4]float32{}
		}
		initCol := col
		if leafOp {
			a := clamp01(opVal)
			initCol = [4]float32{col[0] * a, col[1] * a, col[2] * a, col[3] * a}
		}
		bgItem := v.enc.FillRectBorder(rect, vis.Radii, initCol, borderW, borderCol, 0, scene.KindRect, scene.BucketUnified)
		if devOn && bgItem.Gen != 0 {
			v.tagDevItemNode(snap, bgItem.Slot, uint64(id))
		}
		return bgItem
	}
	return rt.ItemHandle{}
}

func (v *View) tagDevItemNode(snap *rt.FrameSnapshot, slot uint32, nodeID uint64) {
	for uint32(len(snap.DevItemToNode)) <= slot {
		snap.DevItemToNode = append(snap.DevItemToNode, 0)
	}
	snap.DevItemToNode[slot] = nodeID
}

func (v *View) emitDrawLeafSegment(id NodeID, batch *rt.CommitBatch, snap *rt.FrameSnapshot, box *LayoutBox, vis *VisualFacet, ds *drawNodeState, emitDamage, devOn, deferCache bool) (geom.RectF, bool) {
	mark := v.enc.MarkSegment()
	rect := geom.RectF{X: float64(box.AbsX), Y: float64(box.AbsY), W: float64(box.Rect[2]), H: float64(box.Rect[3])}
	v.emitBoxShadows(id, vis, rect, false)
	_ = v.emitBoxSurface(id, snap, vis, rect, false, 1, devOn)
	v.emitBoxShadows(id, vis, rect, true)
	if ds.fn != nil {
		ds.fn(v.prepareCanvas(snap), rect)
	}
	if ds.overFn != nil {
		ds.overFn(v.prepareCanvas(snap), rect)
	}
	nb, hasNB := rt.ComputeRangeLocalBounds(&snap.Scene, int(mark.ItemStart))
	delta := batch.AcquireDelta(ds.segID)
	v.enc.FinishSegment(mark, ds.segID, box.AbsX, box.AbsY, devOn, delta)
	delta.Dynamic = true
	if emitDamage {
		if ds.segHasBnds {
			delta.LocalDamage = append(delta.LocalDamage, ds.segLocalBnds)
		}
		if hasNB {
			delta.LocalDamage = append(delta.LocalDamage, nb)
		}
	}
	if !deferCache {
		ds.segAbsX, ds.segAbsY = box.AbsX, box.AbsY
		ds.segRect = box.Rect
		ds.segLocalBnds, ds.segHasBnds, ds.segValid = nb, hasNB, true
	}
	return nb, hasNB
}

func (v *View) captureSegEmitCtx(snap *rt.FrameSnapshot, scale float32, hasClip bool, clip geom.RectF, inDynamicXF bool) segEmitCtx {
	curXF, curClip := v.enc.CurrentTransform(), v.enc.CurrentClip()
	hasParClip, parClipNode := v.enc.CurrentClipSnap()
	axisClip, axisRect := v.enc.AxisClipSnap()
	return segEmitCtx{
		xfIdx:       curXF,
		clipIdx:     curClip,
		hasParClip:  hasParClip,
		axisClip:    axisClip,
		hasClip:     hasClip,
		inDynamicXF: inDynamicXF,
		scale:       scale,
		parentXF:    snap.Scene.Transforms[curXF],
		parClip:     parClipNode,
		axisRect:    axisRect,
		clip:        clip,
	}
}

func (v *View) beginStandaloneSegCtx(w, h, scale float32, sc *segEmitCtx) {
	v.enc.BeginStandaloneSegment(&v.encSnap, w, h, scale, sc.xfIdx, sc.parentXF, sc.clipIdx, sc.hasParClip, sc.parClip, sc.axisClip, sc.axisRect)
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
	fullDamage := !v.hasEmittedOnce || v.pendingFullDamage || vp != v.lastEmitVP || scale != v.lastEmitScale || clearCol != v.lastEmitClear || accessOn != v.lastEmitAccess

	if !fullDamage && !v.orderEmitDirty && !v.nonLeafEmitDirty && len(v.deletedSegIDs) == 0 && !devOn && len(v.dirtySegNodes) > 0 {
		if v.tryEmitDirtySegmentsFast(w, h, scale, clearCol, opaque, accessOn) {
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
	batch.TransformNodes = append(batch.TransformNodes, v.encSnap.TransformNodes...)
	batch.Clips = append(batch.Clips, v.encSnap.Scene.Clips...)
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

	v.resetDirtyTrackingLists()
	v.hasEmittedOnce = true
	v.lastEmitVP = vp
	v.lastEmitScale = scale
	v.lastEmitClear = clearCol
	v.lastEmitAccess = accessOn
	v.surf.PublishCommit(batch)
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
	if tx.segCtx.hasClip {
		y0 = max(float32(tx.segCtx.clip.Y)-tx.segOY-4, 0)
		y1 = min(float32(tx.segCtx.clip.Y+tx.segCtx.clip.H)-tx.segOY+4, totalH)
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
	for b := firstBand; b <= lastBand; b++ {
		bc := &tx.docBands[b]
		pStart, pEnd := b*docBandSize, min((b+1)*docBandSize, totalP)
		if !bc.valid || bc.segID == 0 || bc.startPara != pStart || bc.endPara != pEnd {
			return nil, 0, 0, 0, false
		}
	}
	return dl, totalP, firstBand, lastBand, true
}

func (v *View) tryEmitDirtySegmentsFast(w, h, scale float32, clearCol [4]float32, opaque, accessOn bool) bool {
	clipXFInvalid := func(sc *segEmitCtx) bool {
		return sc.hasParClip && sc.parClip.XFIdx != 0 && sc.parClip.XFIdx != uint32(sc.xfIdx)
	}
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
			if !ss.alive || !ss.segValid || ss.segID == 0 || hdr.ZOrder != ss.segZ ||
				ss.segCtx.scale != scale || ss.segAccessOn != accessOn || ss.segDevOn ||
				box.AbsX != ss.segAbsX || box.AbsY != ss.segAbsY ||
				clipXFInvalid(&ss.segCtx) ||
				hdr.Flags&(nodeFlagPortal|nodeFlagAnchor) != 0 || !v.nodeHasNoChrome(id, st, vis, hdr) {
				return false
			}
		case nodeText:
			tx := v.nodeText(id)
			if tx == nil || tx.segCtx.scale != scale || clipXFInvalid(&tx.segCtx) {
				return false
			}
			col := resolveFgRGBA(vis)
			if tx.doc != nil && len(tx.docBands) > 0 {
				if box.AbsX != tx.segOX || box.AbsY != tx.segOY || col != tx.segCol {
					return false
				}
				if _, _, _, _, ok := v.docVisibleBands(tx); !ok {
					return false
				}
			} else if accessOn || !v.isPureRetainedTextLeaf(id, st, vis, hdr, tx) ||
				!tx.segValid || tx.segID == 0 || box.AbsX != tx.segOX || box.AbsY != tx.segOY || col != tx.segCol {
				return false
			}
		case nodeBox:
			ds := v.draws[id]
			if accessOn || !v.isPureRetainedDrawLeaf(id, st, vis, hdr, ds) ||
				!ds.segValid || ds.segID == 0 || ds.segCtx.scale != scale || clipXFInvalid(&ds.segCtx) ||
				box.AbsX != ds.segAbsX || box.AbsY != ds.segAbsY || box.Rect != ds.segRect {
				return false
			}
		default:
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

	v.pendingSegUpdates = v.pendingSegUpdates[:0]
	for _, id := range v.dirtySegNodes {
		hdr, box, vis := v.hdr(id), v.box(id), v.vis(id)
		switch hdr.Kind {
		case nodeScope:
			ss := &v.scopes[hdr.OwnedScope]
			v.beginStandaloneSegCtx(w, h, scale, &ss.segCtx)
			var dynDepth int
			if ss.segCtx.inDynamicXF {
				dynDepth = 1
				v.enc.PushDynamicScope(true, false)
			}
			ws := emitWalkState{batch: batch, snap: &v.encSnap, scale: scale, accessOn: accessOn, dynamicXFDepth: dynDepth}
			v.childScopeCounter = 0
			mark := v.enc.MarkSegment()
			skipped := v.emitChildrenZ(id, &ws, ss.segZ, ss.segCtx.hasClip, ss.segCtx.clip)
			if v.childScopeCounter != 0 || len(v.encSnap.Scene.Transforms) > int(mark.XFStart) || len(v.encSnap.Scene.Clips) > int(mark.ClipStart) || len(v.encSnap.Scene.LayerOps) > mark.LayerOpStart {
				if ss.segCtx.inDynamicXF {
					v.enc.PopDynamicScope(true, false)
				}
				v.pendingSegUpdates = v.pendingSegUpdates[:0]
				v.surf.DiscardCommit(batch)
				return false
			}
			nb, hasNB := rt.ComputeRangeScreenBounds(&v.encSnap.Scene, int(mark.ItemStart), mark.LayerOpStart)
			lb, hasLB := rt.ComputeRangeLocalBounds(&v.encSnap.Scene, int(mark.ItemStart))
			delta := batch.AcquireDelta(ss.segID)
			v.enc.FinishSegment(mark, ss.segID, box.AbsX, box.AbsY, false, delta)
			delta.Dynamic = true
			if ss.segCtx.inDynamicXF {
				v.enc.PopDynamicScope(true, false)
			}
			if ss.segCtx.xfIdx != 0 {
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
			v.pendingSegUpdates = append(v.pendingSegUpdates, pendingSegUpdate{
				id: id, kind: nodeScope, scope: ss,
				nb: nb, hasNB: hasNB, lb: lb, hasLB: hasLB,
				absX: box.AbsX, absY: box.AbsY, skipped: skipped, canShift: delta.CanShift,
				insideClp: !ss.segCtx.axisClip || !hasNB || rectContainsRect(ss.segCtx.clip, nb),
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
					v.beginStandaloneSegCtx(w, h, scale, &tx.segCtx)
					if tx.segCtx.inDynamicXF {
						v.enc.PushDynamicScope(true, false)
					}
					mark := v.enc.MarkSegment()
					v.encodeDocBandLocked(dl, pStart, pEnd, tx.segOX, tx.segOY, scale, col)
					nb, hasNB := rt.ComputeRangeLocalBounds(&v.encSnap.Scene, int(mark.ItemStart))
					delta := batch.AcquireDelta(bc.segID)
					v.enc.FinishSegment(mark, bc.segID, tx.segOX, tx.segOY, false, delta)
					delta.Dynamic = true
					if tx.segCtx.inDynamicXF {
						v.enc.PopDynamicScope(true, false)
					}
					delta.LocalDamage = appendDocParaLocalDamage(delta.LocalDamage, tx.segOX, tx.segOY, box.Rect[2], bc, dl, pStart, pEnd)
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
				v.beginStandaloneSegCtx(w, h, scale, &tx.segCtx)
				if tx.segCtx.inDynamicXF {
					v.enc.PushDynamicScope(true, false)
				}
				mark := v.enc.MarkSegment()
				layout := tx.layout
				if tx.str != "" {
					if layout == nil && v.textSys != nil {
						layout = v.textSys.LayoutFrom(nil, text.Params{Text: tx.str, Style: tx.style, Width: box.Rect[2], Align: tx.opts.Align})
					}
					_ = v.emitShapedTextLayout(&v.encSnap, layout, box.AbsX, box.AbsY, col, tx.segCtx.hasClip, tx.segCtx.clip)
				}
				nb, hasNB := rt.ComputeRangeLocalBounds(&v.encSnap.Scene, int(mark.ItemStart))
				delta := batch.AcquireDelta(tx.segID)
				v.enc.FinishSegment(mark, tx.segID, box.AbsX, box.AbsY, false, delta)
				delta.Dynamic = true
				if tx.segCtx.inDynamicXF {
					v.enc.PopDynamicScope(true, false)
				}
				if tx.segHasBnds {
					delta.LocalDamage = append(delta.LocalDamage, tx.segLocalBnds)
				}
				if hasNB {
					delta.LocalDamage = append(delta.LocalDamage, nb)
				}
				v.pendingSegUpdates = append(v.pendingSegUpdates, pendingSegUpdate{
					id: id, kind: nodeText, text: tx, layout: layout, nb: nb, hasNB: hasNB, rect: box.Rect,
				})
			}

		case nodeBox:
			ds := v.draws[id]
			v.beginStandaloneSegCtx(w, h, scale, &ds.segCtx)
			if ds.segCtx.inDynamicXF {
				v.enc.PushDynamicScope(true, false)
			}
			nb, hasNB := v.emitDrawLeafSegment(id, batch, &v.encSnap, box, vis, ds, true, false, true)
			if ds.segCtx.inDynamicXF {
				v.enc.PopDynamicScope(true, false)
			}
			v.pendingSegUpdates = append(v.pendingSegUpdates, pendingSegUpdate{
				id: id, kind: nodeBox, draw: ds, nb: nb, hasNB: hasNB, absX: box.AbsX, absY: box.AbsY, rect: box.Rect,
			})
		}
	}

	for i := range v.pendingSegUpdates {
		u := &v.pendingSegUpdates[i]
		switch u.kind {
		case nodeScope:
			ss := u.scope
			ss.segBounds, ss.segHasBounds = u.nb, u.hasNB
			ss.segLocalBounds, ss.segHasLocalBnds = u.lb, u.hasLB
			ss.segOriginX, ss.segOriginY = u.absX, u.absY
			ss.segAbsX, ss.segAbsY = u.absX, u.absY
			ss.segSkipped = u.skipped
			ss.segCanShift = u.canShift
			ss.segInsideClip = u.insideClp
			v.clearSubtreeEmitDirty(u.id)
		case nodeText:
			if u.docBand != nil {
				u.docBand.bandHash = u.docHash
				u.docBand.localBounds = u.nb
				fillDocBandParaMeta(u.docBand, u.docDL, u.docPStart, u.docPEnd)
			} else if u.docDL == nil && u.text != nil {
				tx := u.text
				tx.layout = u.layout
				tx.segLocalBnds, tx.segHasBnds = u.nb, u.hasNB
				tx.segLayout, tx.segW = u.layout, u.rect[2]
			}
			v.hdr(u.id).Dirty &^= nodeDirtySubtreeEmit | nodeDirtyEmitSelf
		case nodeBox:
			ds := u.draw
			ds.segAbsX, ds.segAbsY = u.absX, u.absY
			ds.segRect = u.rect
			ds.segLocalBnds, ds.segHasBnds, ds.segValid = u.nb, u.hasNB, true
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
				ss.segHasBounds, ss.segValid = false, false
			}
		} else if hdr.isAlive() && hdr.Kind == nodeText && hdr.TextIdx != 0 {
			if tx := v.nodeText(id); tx != nil && tx.segValid {
				tx.segValid = false
			}
		} else if hdr.isAlive() && hdr.Kind == nodeBox {
			if ds := v.draws[id]; ds != nil && ds.segValid {
				ds.segValid = false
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
		scCtx := v.captureSegEmitCtx(ws.snap, ws.scale, hasClip, clip, ws.dynamicXFDepth > 0)

		commonMatch := ss.segValid && ss.segID != 0 &&
			ss.segCtx.scale == ws.scale && ss.segZ == effZ &&
			ss.segAccessOn == ws.accessOn && ss.segDevOn == ws.devOn &&
			ss.segCtx.inDynamicXF == scCtx.inDynamicXF &&
			ss.segCtx.parentXF == scCtx.parentXF && ss.segCtx.hasParClip == scCtx.hasParClip &&
			(!scCtx.hasParClip || ss.segCtx.parClip == scCtx.parClip)

		dx, dy := box.AbsX-ss.segOriginX, box.AbsY-ss.segOriginY
		if commonMatch && dx == 0 && dy == 0 && (!hasClip || (ss.segCtx.hasClip && ss.segCtx.clip == clip) || !ss.segSkipped) {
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
				ss.segCtx.xfIdx, ss.segCtx.clipIdx = scCtx.xfIdx, scCtx.clipIdx
				v.flushChrome(ws, false)
				ws.batch.Order = append(ws.batch.Order, rt.OrderEntry{ID: ss.segID, BaseXF: scCtx.xfIdx, BaseClip: scCtx.clipIdx})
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
					shiftedOK = (!scCtx.hasParClip || ss.segInsideClip) && rectContainsRect(clip, shiftedBounds)
				}
			}
			if shiftedOK {
				v.flushChrome(ws, false)
				if !ws.batch.FullDamage && ss.segHasBounds {
					ws.batch.DamageRects = append(ws.batch.DamageRects, ss.segBounds, shiftedBounds)
				}
				ss.segBounds = shiftedBounds
				ss.segAbsX, ss.segAbsY = box.AbsX, box.AbsY
				ss.segCtx.xfIdx, ss.segCtx.clipIdx = scCtx.xfIdx, scCtx.clipIdx
				ws.batch.Order = append(ws.batch.Order, rt.OrderEntry{ID: ss.segID, DX: dx, DY: dy, BaseXF: scCtx.xfIdx, BaseClip: scCtx.clipIdx})
				ws.chromeMark = v.enc.MarkSegment()
				return false
			}
		}

		// Must encode this scope cleanly. Flush chrome before it, check whether it ends up being a true leaf.
		if ss.segCtx.xfIdx == 0 && ss.segHasBounds && !ws.batch.FullDamage && (hdr.Dirty&(nodeDirtySubtreeEmit|nodeDirtyEmitSelf) != 0 || box.AbsX != ss.segAbsX || box.AbsY != ss.segAbsY) {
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
				if scCtx.xfIdx != 0 {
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
			ss.segCtx = scCtx
			ss.segValid = true
			ss.segOriginX, ss.segOriginY = box.AbsX, box.AbsY
			ss.segAbsX, ss.segAbsY = box.AbsX, box.AbsY
			ss.segZ = effZ
			ss.segSkipped = childSkipped
			ss.segAccessOn, ss.segDevOn = ws.accessOn, ws.devOn
			ss.segCanShift = delta.CanShift
			ss.segBounds, ss.segHasBounds = nb, hasNB
			ss.segLocalBounds, ss.segHasLocalBnds = lb, hasLB
			ss.segInsideClip = !scCtx.axisClip || !hasNB || rectContainsRect(clip, nb)
			ws.batch.Order = append(ws.batch.Order, rt.OrderEntry{ID: ss.segID, BaseXF: scCtx.xfIdx, BaseClip: scCtx.clipIdx})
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
	if hdr.Kind == nodeScope && hdr.OwnedScope >= 2 && int(hdr.OwnedScope) < len(v.scopes) {
		if ss := &v.scopes[hdr.OwnedScope]; ss.segValid || ss.segID != 0 {
			if ss.segID != 0 {
				ws.batch.Deletes = append(ws.batch.Deletes, ss.segID)
				ss.segID = 0
			}
			ss.segValid, ss.segHasBounds = false, false
		}
	}
	if !exiting && hdr.Kind == nodeText && hdr.SparseMask&sparseSticky == 0 && v.enc.CurrentSpan() == 0 && !ws.accessOn && !ws.devOn {
		if tx := v.nodeText(id); v.isPureRetainedTextLeaf(id, st, vis, hdr, tx) {
			v.childScopeCounter++
			scCtx := v.captureSegEmitCtx(ws.snap, ws.scale, hasClip, clip, ws.dynamicXFDepth > 0)
			col := resolveFgRGBA(vis)
			clean := hdr.Dirty&(nodeDirtySubtreeEmit|nodeDirtyEmitSelf) == 0 && tx.segLayout == tx.layout && tx.segW == box.Rect[2]
			if tx.segValid && tx.segID != 0 && clean && tx.segCtx.scale == ws.scale && tx.segOX == box.AbsX && tx.segOY == box.AbsY &&
				tx.segCol == col && tx.segCtx.parentXF == scCtx.parentXF && tx.segCtx.hasParClip == scCtx.hasParClip &&
				(!scCtx.hasParClip || tx.segCtx.parClip == scCtx.parClip) && (!hasClip || (tx.segCtx.hasClip && tx.segCtx.clip == clip)) {
				tx.segCtx.xfIdx, tx.segCtx.clipIdx = scCtx.xfIdx, scCtx.clipIdx
				v.flushChrome(ws, false)
				ws.batch.Order = append(ws.batch.Order, rt.OrderEntry{ID: tx.segID, BaseXF: scCtx.xfIdx, BaseClip: scCtx.clipIdx})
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
			if !ws.batch.FullDamage && (!clean || tx.segOX != box.AbsX || tx.segOY != box.AbsY) {
				if tx.segHasBnds {
					delta.LocalDamage = append(delta.LocalDamage, tx.segLocalBnds)
				}
				if hasNB {
					delta.LocalDamage = append(delta.LocalDamage, nb)
				}
			}
			tx.segCtx = scCtx
			tx.segCol, tx.segOX, tx.segOY = col, box.AbsX, box.AbsY
			tx.segLocalBnds, tx.segHasBnds, tx.segValid = nb, hasNB, true
			tx.segLayout, tx.segW = tx.layout, box.Rect[2]
			ws.batch.Order = append(ws.batch.Order, rt.OrderEntry{ID: tx.segID, BaseXF: scCtx.xfIdx, BaseClip: scCtx.clipIdx})
			ws.chromeMark = v.enc.MarkSegment()
			hdr.Flags |= nodeFlagEmitted
			hdr.Dirty &^= nodeDirtySubtreeEmit | nodeDirtyEmitSelf
			return false
		}
	}
	if hdr.Kind == nodeText {
		if tx := v.nodeText(id); tx != nil && tx.doc == nil && (tx.segValid || tx.segID != 0) {
			if tx.segID != 0 {
				ws.batch.Deletes = append(ws.batch.Deletes, tx.segID)
				tx.segID = 0
			}
			tx.segValid, tx.segHasBnds = false, false
		}
	}
	if !exiting && hdr.Kind == nodeBox && hdr.SparseMask&sparseSticky == 0 && v.enc.CurrentSpan() == 0 && !ws.accessOn && !ws.devOn {
		if ds := v.draws[id]; v.isPureRetainedDrawLeaf(id, st, vis, hdr, ds) {
			v.childScopeCounter++
			scCtx := v.captureSegEmitCtx(ws.snap, ws.scale, hasClip, clip, ws.dynamicXFDepth > 0)
			clean := hdr.Dirty&(nodeDirtySubtreeEmit|nodeDirtyEmitSelf) == 0 && ds.segRect == box.Rect
			if ds.segValid && ds.segID != 0 && clean && ds.segCtx.scale == ws.scale && ds.segAbsX == box.AbsX && ds.segAbsY == box.AbsY &&
				ds.segCtx.parentXF == scCtx.parentXF && ds.segCtx.hasParClip == scCtx.hasParClip &&
				(!scCtx.hasParClip || ds.segCtx.parClip == scCtx.parClip) && (!hasClip || (ds.segCtx.hasClip && ds.segCtx.clip == clip)) {
				ds.segCtx.xfIdx, ds.segCtx.clipIdx = scCtx.xfIdx, scCtx.clipIdx
				v.flushChrome(ws, false)
				ws.batch.Order = append(ws.batch.Order, rt.OrderEntry{ID: ds.segID, BaseXF: scCtx.xfIdx, BaseClip: scCtx.clipIdx})
				ws.chromeMark = v.enc.MarkSegment()
				hdr.Flags |= nodeFlagEmitted
				return false
			}
			v.flushChrome(ws, false)
			if ds.segID == 0 {
				ds.segID = v.allocSegID()
			}
			v.emitDrawLeafSegment(id, ws.batch, ws.snap, box, vis, ds, !ws.batch.FullDamage && (!clean || ds.segAbsX != box.AbsX || ds.segAbsY != box.AbsY), ws.devOn, false)
			ds.segCtx = scCtx
			ws.batch.Order = append(ws.batch.Order, rt.OrderEntry{ID: ds.segID, BaseXF: scCtx.xfIdx, BaseClip: scCtx.clipIdx})
			ws.chromeMark = v.enc.MarkSegment()
			hdr.Flags |= nodeFlagEmitted
			hdr.Dirty &^= nodeDirtySubtreeEmit | nodeDirtyEmitSelf
			return false
		}
	}
	if ds := v.draws[id]; ds != nil && (ds.segValid || ds.segID != 0) {
		if ds.segID != 0 {
			ws.batch.Deletes = append(ws.batch.Deletes, ds.segID)
			ds.segID = 0
		}
		ds.segValid, ds.segHasBnds = false, false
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
	pushedDynamicXF := false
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
		parXFIdx := v.enc.CurrentTransform()
		if tr != nil && tr.hasMat4 {
			xfIdx = v.enc.PushLocalTransformMat4(tr.mat4, false)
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
			xfIdx = v.enc.PushLocalTransform2D(t2, false)
			boundCh := false
			if tr != nil {
				boundCh = v.bindTransformChannels(id, xfIdx, parXFIdx, baseT2, box, rect, tr)
			}
			if vis.HasFLIP {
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
			} else if !boundCh && parXFIdx != 0 && ws.dynamicXFDepth > 0 {
				v.enc.BindChannel(rt.ChannelBind{TargetKind: rt.TargetTransform2D, TargetSlot: uint32(xfIdx), ParentXF: parXFIdx, BaseTransform: t2, Bounds: rect})
			}
			if boundCh || vis.HasFLIP {
				pushedDynamicXF = true
				ws.dynamicXFDepth++
				v.enc.PushDynamicScope(true, false)
			}
		}
	}

	// 2. Optional Layer Isolation / Blend / Mask / Effect / Backdrop / Export.
	backdropActive := vis.BackdropBlur > 0 && rect.W > 0 && rect.H > 0
	leafOp := hasOpCh && !vis.Isolate && hdr.FirstChild == 0 && !vis.HasBorder && !vis.HasShadow && !vis.HasBrush && hdr.Kind != nodeText && v.draws[id] == nil && v.images[id] == nil && v.svgs[id] == nil && vis.HasBg && vis.Mask == MaskNone && vis.BlurRadius <= 0 && !vis.HasColorFilter && !vis.HasExport && !backdropActive
	pushedLayer := vis.Isolate || (!leafOp && ((vis.HasOpacity && vis.Opacity < 0.999) || hasOpCh)) || vis.Mask != MaskNone || vis.BlurRadius > 0 || vis.HasColorFilter || vis.HasExport
	if backdropActive {
		backdropBounds := rect
		curXF := v.enc.CurrentTransform()
		if curXF != 0 && ws.snap != nil && int(curXF) < len(ws.snap.Scene.Transforms) {
			if pr, okP := scene.ProjectRectH(ws.snap.Scene.Transforms[curXF], rect); okP {
				backdropBounds = pr
			}
		}
		v.enc.PushLayer(scene.LayerOp{Kind: scene.LayerOpBackdrop, BlurRadius: vis.BackdropBlur, EffectPad: uint16(math.Ceil(float64(vis.BackdropBlur * 2))), Bounds: backdropBounds})
		if opIdx := v.enc.LastLayerOpIdx(); opIdx >= 0 && curXF != 0 {
			v.enc.AddLayerGeo(uint32(opIdx), curXF, rect)
		}
		if pushedLayer {
			v.enc.PopLayer()
		}
	}
	if pushedLayer {
		kind := scene.LayerOpPush
		if vis.HasExport {
			kind = scene.LayerOpExport
		} else if vis.Mask != MaskNone {
			kind = scene.LayerOpMaskBegin
		}
		layerBounds := rect
		curXF := v.enc.CurrentTransform()
		if curXF != 0 && ws.snap != nil && int(curXF) < len(ws.snap.Scene.Transforms) && rect.W > 0 && rect.H > 0 {
			if pr, okP := scene.ProjectRectH(ws.snap.Scene.Transforms[curXF], rect); okP {
				layerBounds = pr
			}
		}
		initOpacity := vis.Opacity
		if hasOpCh {
			initOpacity = clamp01(opVal)
		} else if !vis.HasOpacity {
			initOpacity = 1
		}
		op := scene.LayerOp{
			Kind: kind, Blend: vis.Blend, Mask: vis.Mask, ExportOnly: vis.ExportOnly, ExportID: vis.ExportID,
			EffectPad: uint16(math.Ceil(float64(vis.BlurRadius * 2))), Opacity: initOpacity, BlurRadius: vis.BlurRadius, ColorFilter: vis.ColorFilter, Bounds: layerBounds,
		}
		v.enc.PushLayer(op)
		if opIdx := v.enc.LastLayerOpIdx(); opIdx >= 0 {
			if curXF != 0 && rect.W > 0 && rect.H > 0 {
				v.enc.AddLayerGeo(uint32(opIdx), curXF, rect)
			}
			if hasOpCh && !leafOp && kind != scene.LayerOpExport {
				v.enc.BindChannel(rt.ChannelBind{TargetKind: rt.TargetLayerOpacity, Channel: opCh, TargetSlot: uint32(opIdx), Bounds: layerBounds, NodeID: uint64(id)})
			}
		}
	}
	if backdropActive {
		extra0, fl := rt.PackRadii4(vis.Radii)
		rx, ry, rw, rh := float32(rect.X), float32(rect.Y), float32(rect.W), float32(rect.H)
		v.enc.EmitItem(scene.KindBackdrop, 0, 0, scene.PackXFFlags(v.enc.CurrentTransform(), fl),
			[4]float32{rx, ry, rw, rh}, [4]float32{}, [4]float32{vis.BackdropBlur, 0, 0, 0}, extra0,
			[4]float32{rx, ry, rx + rw, ry + rh}, scene.BucketUnified)
		if !pushedLayer {
			v.enc.PopLayer()
		}
	}

	itemStartNode := len(ws.snap.Scene.Items)
	// 3. Node own outer chrome (outer drop shadows, Fill, Brush, Border, Hover).
	v.emitBoxShadows(id, vis, rect, false)
	bgItem := v.emitBoxSurface(id, ws.snap, vis, rect, leafOp, opVal, ws.devOn)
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

	in := v.nodeInteractIf(id)
	if !exiting && in != nil && in.hasHover {
		if bgItem.Gen == 0 && in.hover.Style.mask&styleBg != 0 && !vis.HasBrush && rect.W > 0 && rect.H > 0 {
			bgItem = v.enc.FillRectBorder(rect, vis.Radii, [4]float32{}, 0, [4]float32{}, 0, scene.KindRect, scene.BucketUnified)
			if ws.devOn && bgItem.Gen != 0 {
				v.tagDevItemNode(ws.snap, bgItem.Slot, uint64(id))
			}
		}
		if bgItem.Gen != 0 {
			hoverCol := vis.BgRGBA
			if in.hover.Style.mask&styleBg != 0 {
				hoverCol = in.hover.Style.bg.Premul()
			}
			hoverStiff := float32(in.hover.Spring.Stiffness)
			if in.hover.Spring.Instant {
				hoverStiff = 0
			}
			v.enc.BindTransientHover(bgItem, uint64(id), hdr.Gen, 0, vis.BgRGBA, hoverCol, rect, hoverStiff, float32(in.hover.Spring.Damping))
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

	v.emitBoxShadows(id, vis, rect, true)

	if hdr.Kind == nodeText {
		if v.emitTextNode(id, ws, box, vis, childHasClip, childClip) {
			skipped = true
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
		if hdr.Flags&nodeFlagViewport != 0 {
			childHasClip = false
		} else if childHasClip && rect.W > 0 && rect.H > 0 {
			base := rectIntersectClip(childClip, rect)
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
			childClip = geom.RectF{X: base.X + float64(scrollOX) - ovX, Y: base.Y + float64(scrollOY) - ovY, W: base.W + 2*ovX, H: base.H + 2*ovY}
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
	if pushedLayer {
		v.enc.PopLayer()
	}
	if pushedXF {
		if pushedDynamicXF {
			ws.dynamicXFDepth--
			v.enc.PopDynamicScope(true, false)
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

func (v *View) bindTransformChannels(id NodeID, xfIdx, parentXF uint16, base scene.Transform2D, box *LayoutBox, rect geom.RectF, tr *transformNodeState) bool {
	chX, _, okX := v.resolveFloatChannel(tr.chX, &v.ctx)
	chY, _, okY := v.resolveFloatChannel(tr.chY, &v.ctx)
	chSX, _, okSX := v.resolveFloatChannel(tr.chSX, &v.ctx)
	chSY, _, okSY := v.resolveFloatChannel(tr.chSY, &v.ctx)
	chRot, _, okRot := v.resolveFloatChannel(tr.chRot, &v.ctx)
	if !okX && !okY && !okSX && !okSY && !okRot {
		return false
	}
	cb := rt.ChannelBind{
		TargetKind: rt.TargetTransform2D, Channel: chX, ChannelY: chY, ChannelScale: chSX, ChannelScaleY: chSY, ChannelRot: chRot,
		TargetSlot: uint32(xfIdx), ParentXF: parentXF, BaseTransform: base, AxisX: 1, AxisY: 1,
		HasScale: okSX || okSY || tr.hasScale, HasRot: okRot || tr.hasRot, HasOrigin: tr.hasOrigin,
		ScaleSpan: 1, SnapText: okSX || okSY, Bounds: rect, NodeID: uint64(id),
	}
	if tr.hasOrigin {
		cb.OriginX, cb.OriginY = box.AbsX+box.Rect[2]*tr.ox, box.AbsY+box.Rect[3]*tr.oy
	}
	v.enc.BindChannel(cb)
	return true
}

func (v *View) emitBrushRect(snap *rt.FrameSnapshot, rect geom.RectF, radii [4]float32, br Brush) rt.ItemHandle {
	return v.emitBrushRectOpacity(snap, rect, radii, br, 1)
}

func (v *View) emitBrushRectOpacity(snap *rt.FrameSnapshot, rect geom.RectF, radii [4]float32, br Brush, op float32) rt.ItemHandle {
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
	fl |= scene.FlagGradMultiStop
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

func (v *View) appendGlyphLocked(buf []scene.GlyphPosInput, line *text.Line, g text.Glyph, ox, oy, lineBaseY, scale float32, shade text.Shade, lineSeq uint32) []scene.GlyphPosInput {
	penX := (ox + g.X) * scale
	img := v.textSys.GlyphLocked(g.Font, g.ID, scale, penX, shade, false)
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
	return append(buf, scene.GlyphPosInput{X: localX, Y: localY, MetricIdx: mIdx, Flags: flags, LineIdx: lineSeq})
}

func (v *View) appendLineGlyphsLocked(buf []scene.GlyphPosInput, line *text.Line, ox, oy, lineBaseY, scale float32, shade text.Shade, lineSeq uint32) []scene.GlyphPosInput {
	for gi := range line.Glyphs {
		g := line.Glyphs[gi]
		if g.Object || g.Font == nil {
			continue
		}
		buf = v.appendGlyphLocked(buf, line, g, ox, oy, lineBaseY, scale, shade, lineSeq)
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

		scCtx := v.captureSegEmitCtx(ws.snap, scale, hasClip, clip, ws.dynamicXFDepth > 0)
		tx.segCtx = scCtx
		tx.segCol, tx.segOX, tx.segOY = col, ox, oy

		v.flushChrome(ws, false)
		for b := firstBand; b <= lastBand; b++ {
			pStart, pEnd := b*docBandSize, min((b+1)*docBandSize, totalP)
			hash := docBandHash(dl, pStart, pEnd)
			bc := &tx.docBands[b]
			if bc.valid && bc.segID != 0 && bc.startPara == pStart && bc.endPara == pEnd &&
				bc.bandHash == hash && bc.ox == ox && bc.oy == oy && bc.scale == scale &&
				bc.col == col && bc.baseXF == scCtx.xfIdx && bc.baseClip == scCtx.clipIdx {
				ws.batch.Order = append(ws.batch.Order, rt.OrderEntry{ID: bc.segID, BaseXF: scCtx.xfIdx, BaseClip: scCtx.clipIdx})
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
			ws.batch.Order = append(ws.batch.Order, rt.OrderEntry{ID: bc.segID, BaseXF: scCtx.xfIdx, BaseClip: scCtx.clipIdx})
			bc.startPara, bc.endPara = pStart, pEnd
			bc.bandHash = hash
			bc.ox, bc.oy, bc.scale, bc.col = ox, oy, scale, col
			bc.baseXF, bc.baseClip = scCtx.xfIdx, scCtx.clipIdx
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
