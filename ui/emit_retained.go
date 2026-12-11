// Isolated O(dirty) retained-segment fast-path boundary for View snapshot emission.
//
// Why this exists:
//   - SingleCellText_3000: updates a single dirty cell in a 3,000-row tree in O(dirty) without
//     walking unaffected siblings or rebuilding OrderEntry tables.
//   - DocLayout band edits: re-encodes only modified paragraph bands within the visible viewport
//     with per-paragraph local damage instead of invalidating the whole document.
//   - BenchmarkRetainedDrawLeafRequestDraw: achieves 0-alloc partial redraws for retained custom-draw
//     leaves via BeginStandaloneSegment and pooled CommitBatch deltas.
//
// Invariants:
//   - delta.Standalone = true on standalone fast-path re-emits so rt.SceneStore accepts remapped
//     local BaseXF (parent xfIdx != 0 -> 1) and BaseClip (clipIdx >= 0 -> 0) from
//     BeginStandaloneSegment without rejecting the in-place patch.
//   - Atlas repack invalidation: invalidateRetainedSegmentsForAtlasRepack marks every retained
//     scope, text leaf, doc band, and draw leaf invalid (and clears glyphPathCache) whenever
//     textSys.RepackEpoch advances, forcing Case B re-emission.
//   - Case B fallback: any structural/order/viewport/scale/clip/transform/chrome change, non-retained
//     child emission, or mid-frame textSys.Full() aborts the fast-path batch (abortFast), invalidates
//     processed segments (setting pendingFullDamage if any were processed), and falls back to the
//     Case B full walk in emitSnapshot.
package ui

import (
	"math"

	"github.com/ekesti/etch/gfx/geom"
	"github.com/ekesti/etch/gfx/text"
	"github.com/ekesti/etch/rt"
)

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

func (v *View) prepareRetainedSegEmit(rs *retainedSeg, ws *emitWalkState) {
	v.flushChrome(ws, false)
	if rs.segID == 0 {
		rs.segID = v.allocSegID()
	}
}

func (v *View) commitRetainedSeg(rs *retainedSeg, ws *emitWalkState, sc *segEmitCtx, hdr *NodeHeader) {
	rs.ctx = *sc
	rs.orderIdx = uint32(len(ws.batch.Order))
	ws.batch.Order = append(ws.batch.Order, rt.OrderEntry{ID: rs.segID, BaseXF: sc.xfIdx, BaseClip: sc.clipIdx})
	ws.chromeMark = v.enc.MarkSegment()
	hdr.Flags |= nodeFlagEmitted
	hdr.Dirty &^= nodeDirtySubtreeEmit | nodeDirtyEmitSelf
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

func (v *View) emitDrawLeafSegment(id NodeID, hdr *NodeHeader, batch *rt.CommitBatch, snap *rt.FrameSnapshot, box *LayoutBox, vis *VisualFacet, ds *drawNodeState, emitDamage, devOn, standalone bool) bool {
	startXFs, startClips := len(snap.Scene.Transforms), len(snap.Scene.Clips)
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
		v.tagDevItemRange(snap, int(mark.ItemStart), id)
	}
	if len(snap.Scene.Transforms) > startXFs || len(snap.Scene.Clips) > startClips ||
		len(snap.Scene.LayerOps) > mark.LayerOpStart || len(snap.Scene.Spans) > mark.SpanStart {
		return false
	}
	nb, hasNB := rt.ComputeRangeLocalBounds(&snap.Scene, int(mark.ItemStart))
	delta := batch.AcquireDelta(ds.seg.segID)
	v.enc.FinishSegment(mark, ds.seg.segID, box.AbsX, box.AbsY, devOn, delta)
	delta.Dynamic = true
	delta.Standalone = standalone
	if emitDamage {
		ds.seg.queueLocalDamage(delta, nb, hasNB)
	}
	ds.seg.absX, ds.seg.absY = box.AbsX, box.AbsY
	ds.segRect = box.Rect
	ds.seg.localBnds, ds.seg.hasLocal, ds.seg.valid, ds.seg.devOn = nb, hasNB, true, devOn
	return true
}

func (v *View) emitTextLeafSegment(id NodeID, batch *rt.CommitBatch, snap *rt.FrameSnapshot, box *LayoutBox, st *LayoutStyle, vis *VisualFacet, tx *textNodeState, col [4]float32, hasClip bool, clip geom.RectF, inDynScale, emitDamage, devOn, standalone bool) {
	var insets Edge
	if st.Pad != (Edge{}) || vis.HasBorder {
		insets = v.nodeContentInsets(id, v.effectiveDir(id) == DirRTL)
	}
	ox, oy := box.AbsX+insets.Left, box.AbsY+insets.Top
	contentW := max(box.Rect[2]-insets.Left-insets.Right, 0)
	mark := v.enc.MarkSegment()
	if tx.str != "" {
		if tx.layout == nil && v.textSys != nil {
			tx.layout = v.textSys.LayoutFrom(nil, v.textParamsForRTL(tx, contentW, v.effectiveDir(id) == DirRTL))
		}
		_ = v.emitShapedTextLayout(snap, tx.layout, ox, oy, col, hasClip, clip, inDynScale)
	}
	if devOn {
		v.tagDevItemRange(snap, int(mark.ItemStart), id)
	}
	nb, hasNB := rt.ComputeRangeLocalBounds(&snap.Scene, int(mark.ItemStart))
	delta := batch.AcquireDelta(tx.seg.segID)
	v.enc.FinishSegment(mark, tx.seg.segID, box.AbsX, box.AbsY, devOn, delta)
	delta.Dynamic = true
	delta.Standalone = standalone
	if emitDamage {
		tx.seg.queueLocalDamage(delta, nb, hasNB)
	}
	tx.segCol, tx.seg.absX, tx.seg.absY = col, box.AbsX, box.AbsY
	tx.seg.localBnds, tx.seg.hasLocal, tx.seg.valid, tx.seg.devOn = nb, hasNB, true, devOn
	tx.segLayout, tx.segW = tx.layout, box.Rect[2]
}

func (v *View) emitDocBandSegment(id NodeID, batch *rt.CommitBatch, snap *rt.FrameSnapshot, dl *text.DocLayout, bc *docBandCache, pStart, pEnd int, hash uint64, ox, oy, width, scale float32, col [4]float32, repackEpoch uint64, inDynScale, emitDamage, devOn, standalone bool) {
	mark := v.enc.MarkSegment()
	v.encodeDocBandLocked(snap, dl, pStart, pEnd, ox, oy, col, inDynScale)
	if devOn {
		v.tagDevItemRange(snap, int(mark.ItemStart), id)
	}
	nb, hasNB := rt.ComputeRangeLocalBounds(&snap.Scene, int(mark.ItemStart))
	delta := batch.AcquireDelta(bc.segID)
	v.enc.FinishSegment(mark, bc.segID, ox, oy, devOn, delta)
	delta.Dynamic = true
	delta.Standalone = standalone
	if emitDamage {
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
	bc.startPara, bc.endPara = pStart, pEnd
	bc.bandHash = hash
	bc.repackEpoch = repackEpoch
	bc.ox, bc.oy, bc.scale, bc.col = ox, oy, scale, col
	bc.localBounds = nb
	fillDocBandParaMeta(bc, dl, pStart, pEnd)
	bc.valid, bc.devOn = true, devOn
}

func (v *View) emitScopeLeafSegment(id NodeID, ws *emitWalkState, box *LayoutBox, ss *scopeSlot, scCtx *segEmitCtx, effZ int32, emitDamage, standalone bool) (skipped, retained bool) {
	startScopes, startOrder, svgStart := v.childScopeCounter, len(ws.batch.Order), v.svgEmitCount
	startXFs, startClips := len(ws.snap.Scene.Transforms), len(ws.snap.Scene.Clips)
	mark := v.enc.MarkSegment()
	skipped = v.emitChildrenZ(id, ws, effZ, scCtx.hasClip, scCtx.clip)
	canRetainLeaf := v.childScopeCounter == startScopes && len(ws.batch.Order) == startOrder &&
		v.enc.CurrentSpan() == 0 && v.svgEmitCount == svgStart &&
		len(ws.snap.Scene.LayerOps) == mark.LayerOpStart && len(ws.snap.Scene.Spans) == mark.SpanStart &&
		len(ws.snap.Scene.Transforms) == startXFs && len(ws.snap.Scene.Clips) == startClips
	if !canRetainLeaf {
		return skipped, false
	}
	if ss.seg.segID == 0 {
		ss.seg.segID = v.allocSegID()
	}
	nb, hasNB := rt.ComputeRangeScreenBounds(&ws.snap.Scene, int(mark.ItemStart), mark.LayerOpStart)
	lb, hasLB := rt.ComputeRangeLocalBounds(&ws.snap.Scene, int(mark.ItemStart))
	delta := ws.batch.AcquireDelta(ss.seg.segID)
	v.enc.FinishSegment(mark, ss.seg.segID, box.AbsX, box.AbsY, ws.devOn, delta)
	delta.Dynamic = true
	delta.Standalone = standalone
	if emitDamage {
		if scCtx.xfIdx != 0 {
			ss.seg.queueLocalDamage(delta, lb, hasLB)
		} else {
			if ss.segHasBounds {
				ws.batch.DamageRects = append(ws.batch.DamageRects, ss.segBounds)
			}
			if hasNB {
				ws.batch.DamageRects = append(ws.batch.DamageRects, nb)
			}
		}
	}
	ss.segBounds, ss.segHasBounds = nb, hasNB
	ss.seg.localBnds, ss.seg.hasLocal = lb, hasLB
	ss.seg.absX, ss.seg.absY = box.AbsX, box.AbsY
	ss.segSkipped = skipped
	if !standalone {
		ss.seg.valid = true
		ss.segZ = effZ
		ss.segAccessOn, ss.seg.devOn = ws.accessOn, ws.devOn
	}
	return skipped, true
}

func (v *View) beginStandaloneSeg(w, h, scale float32, sc *segEmitCtx) bool {
	v.enc.BeginStandaloneSegment(&v.encSnap, w, h, scale, sc.xfIdx, sc.parentXF, sc.clipIdx, sc.hasParClip, sc.parClip, sc.axisClip, sc.axisRect)
	v.enc.SetCurveTable(v.ensureCurveTable())
	if sc.inDynamicXF {
		v.enc.PushDynamicScope(true, false)
		return true
	}
	return false
}

func (v *View) endStandaloneSeg(pushedDyn bool) {
	if pushedDyn {
		v.enc.PopDynamicScope(true, false)
	}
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
	batch.FullDamage, batch.FullReplace = false, false
	if len(v.pendingEmitDamage) > 0 {
		batch.DamageRects = append(batch.DamageRects, v.pendingEmitDamage...)
	}

	abortFast := func(processed int) bool {
		if processed > 0 {
			v.pendingFullDamage = true
		}
		for k := 0; k < processed && k < len(v.dirtySegNodes); k++ {
			id := v.dirtySegNodes[k]
			hdr := v.hdr(id)
			switch hdr.Kind {
			case nodeScope:
				v.scopes[hdr.OwnedScope].seg.valid = false
			case nodeText:
				if tx := v.nodeText(id); tx != nil {
					tx.seg.valid = false
					for j := range tx.docBands {
						tx.docBands[j].valid = false
					}
				}
			case nodeBox:
				if ds := v.draws[id]; ds != nil {
					ds.seg.valid = false
				}
			}
		}
		v.surf.AbortCommit(batch)
		return false
	}

	for idx, id := range v.dirtySegNodes {
		hdr, box, st, vis := v.hdr(id), v.box(id), v.sty(id), v.vis(id)
		switch hdr.Kind {
		case nodeScope:
			ss := &v.scopes[hdr.OwnedScope]
			pushedDyn := v.beginStandaloneSeg(w, h, scale, &ss.seg.ctx)
			var dynDepth, dynScaleDepth int
			if pushedDyn {
				dynDepth = 1
			}
			if ss.seg.ctx.inDynamicScale {
				dynScaleDepth = 1
			}
			ws := emitWalkState{batch: batch, snap: &v.encSnap, scale: scale, repackEpoch: repackEpoch, accessOn: accessOn, devOn: devOn, dynamicXFDepth: dynDepth, dynamicScaleDepth: dynScaleDepth}
			v.childScopeCounter = 0
			_, retained := v.emitScopeLeafSegment(id, &ws, box, ss, &ss.seg.ctx, ss.segZ, true, true)
			v.endStandaloneSeg(pushedDyn)
			if !retained {
				return abortFast(idx)
			}

		case nodeText:
			tx := v.nodeText(id)
			col := resolveFgRGBA(vis)
			if tx.doc != nil && len(tx.docBands) > 0 {
				dl, totalP, firstBand, lastBand, _ := v.docVisibleBands(tx)
				for b := firstBand; b <= lastBand; b++ {
					pStart, pEnd := b*docBandSize, min((b+1)*docBandSize, totalP)
					hash := docBandHash(dl, pStart, pEnd)
					bc := &tx.docBands[b]
					if hash == bc.bandHash {
						continue
					}
					pushedDyn := v.beginStandaloneSeg(w, h, scale, &tx.seg.ctx)
					v.emitDocBandSegment(id, batch, &v.encSnap, dl, bc, pStart, pEnd, hash, tx.seg.absX, tx.seg.absY, box.Rect[2], scale, col, repackEpoch, tx.seg.ctx.inDynamicScale, true, devOn, true)
					v.endStandaloneSeg(pushedDyn)
				}
			} else {
				pushedDyn := v.beginStandaloneSeg(w, h, scale, &tx.seg.ctx)
				v.emitTextLeafSegment(id, batch, &v.encSnap, box, st, vis, tx, col, tx.seg.ctx.hasClip, tx.seg.ctx.clip, tx.seg.ctx.inDynamicScale, true, devOn, true)
				v.endStandaloneSeg(pushedDyn)
			}

		case nodeBox:
			ds := v.draws[id]
			pushedDyn := v.beginStandaloneSeg(w, h, scale, &ds.seg.ctx)
			retained := v.emitDrawLeafSegment(id, hdr, batch, &v.encSnap, box, vis, ds, true, devOn, true)
			v.endStandaloneSeg(pushedDyn)
			if !retained {
				return abortFast(idx)
			}
		}
	}

	if v.textSys != nil && v.textSys.Full() {
		return abortFast(len(v.dirtySegNodes))
	}

	for _, id := range v.dirtySegNodes {
		if v.hdr(id).Kind == nodeScope {
			v.clearSubtreeEmitDirty(id)
		} else {
			v.hdr(id).Dirty &^= nodeDirtySubtreeEmit | nodeDirtyEmitSelf
		}
	}
	for _, id := range v.dirtySegNodes {
		v.clearEmitDirtyUpIfClean(id)
	}

	v.syncCurveTableToBatch(batch)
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

func (v *View) tryEmitRetainedLeaf(id NodeID, ws *emitWalkState, hdr *NodeHeader, box *LayoutBox, st *LayoutStyle, vis *VisualFacet, effZ int32, exiting, hasClip bool, clip geom.RectF) (handled, skipped bool) {
	switch hdr.Kind {
	case nodeScope:
		if hdr.OwnedScope < 2 || int(hdr.OwnedScope) >= len(v.scopes) {
			break
		}
		ss := &v.scopes[hdr.OwnedScope]
		if !exiting && v.enc.CurrentSpan() == 0 && hdr.Flags&(nodeFlagPortal|nodeFlagAnchor) == 0 && v.nodeHasNoChrome(id, st, vis, hdr) {
			v.childScopeCounter++
			scCtx := v.captureSegEmitCtx(ws.snap, ws.scale, hasClip, clip, ws.dynamicXFDepth > 0, ws.dynamicScaleDepth > 0)
			clean := hdr.Dirty&(nodeDirtySubtreeEmit|nodeDirtyEmitSelf) == 0 &&
				ss.seg.ctxMatches(&scCtx, ws.devOn, false, geom.RectF{}) &&
				ss.segZ == effZ && ss.segAccessOn == ws.accessOn && ss.seg.ctx.inDynamicXF == scCtx.inDynamicXF &&
				ss.seg.absX == box.AbsX && ss.seg.absY == box.AbsY &&
				(!hasClip || (ss.seg.ctx.hasClip && ss.seg.ctx.clip == clip) || !ss.segSkipped)
			if clean {
				v.reuseRetainedSeg(&ss.seg, ws, &scCtx, hdr)
				return true, ss.segSkipped
			}
			v.flushChrome(ws, false)
			scopeDirty := hdr.Dirty&(nodeDirtySubtreeEmit|nodeDirtyEmitSelf) != 0 || !ss.segHasBounds || box.AbsX != ss.seg.absX || box.AbsY != ss.seg.absY
			emitDmg := !ws.batch.FullDamage && scopeDirty
			childSkipped, retained := v.emitScopeLeafSegment(id, ws, box, ss, &scCtx, effZ, emitDmg, false)
			if retained {
				v.commitRetainedSeg(&ss.seg, ws, &scCtx, hdr)
			} else {
				if ss.seg.ctx.xfIdx == 0 && ss.segHasBounds && emitDmg {
					ws.batch.DamageRects = append(ws.batch.DamageRects, ss.segBounds)
				}
				ss.seg.retire(&ws.batch.Deletes)
				ss.segHasBounds = false
				hdr.Flags |= nodeFlagEmitted
				hdr.Dirty &^= nodeDirtySubtreeEmit | nodeDirtyEmitSelf
			}
			return true, childSkipped
		}
		if ss.seg.valid || ss.seg.segID != 0 {
			ss.seg.retire(&ws.batch.Deletes)
			ss.segHasBounds = false
		}
		v.childScopeCounter++

	case nodeText:
		tx := v.nodeText(id)
		if !exiting && hdr.SparseMask&sparseSticky == 0 && v.enc.CurrentSpan() == 0 && !ws.accessOn && v.isPureRetainedTextLeaf(id, st, vis, hdr, tx) {
			v.childScopeCounter++
			scCtx := v.captureSegEmitCtx(ws.snap, ws.scale, hasClip, clip, ws.dynamicXFDepth > 0, ws.dynamicScaleDepth > 0)
			col := resolveFgRGBA(vis)
			clean := hdr.Dirty&(nodeDirtySubtreeEmit|nodeDirtyEmitSelf) == 0 && tx.segLayout == tx.layout && tx.segW == box.Rect[2]
			if clean && tx.seg.ctxMatches(&scCtx, ws.devOn, hasClip, clip) && tx.seg.absX == box.AbsX && tx.seg.absY == box.AbsY && tx.segCol == col {
				v.reuseRetainedSeg(&tx.seg, ws, &scCtx, hdr)
				return true, false
			}
			v.prepareRetainedSegEmit(&tx.seg, ws)
			emitDmg := !ws.batch.FullDamage && (!clean || tx.seg.absX != box.AbsX || tx.seg.absY != box.AbsY)
			v.emitTextLeafSegment(id, ws.batch, ws.snap, box, st, vis, tx, col, hasClip, clip, ws.dynamicScaleDepth > 0, emitDmg, ws.devOn, false)
			v.commitRetainedSeg(&tx.seg, ws, &scCtx, hdr)
			return true, false
		}
		if tx != nil && tx.doc == nil && (tx.seg.valid || tx.seg.segID != 0) {
			tx.seg.retire(&ws.batch.Deletes)
		}

	case nodeBox:
		ds := v.draws[id]
		if !exiting && hdr.SparseMask&sparseSticky == 0 && v.enc.CurrentSpan() == 0 && v.isPureRetainedDrawLeaf(id, st, vis, hdr, ds) {
			v.childScopeCounter++
			scCtx := v.captureSegEmitCtx(ws.snap, ws.scale, hasClip, clip, ws.dynamicXFDepth > 0, ws.dynamicScaleDepth > 0)
			clean := hdr.Dirty&(nodeDirtySubtreeEmit|nodeDirtyEmitSelf) == 0 && ds.segRect == box.Rect
			if clean && ds.seg.ctxMatches(&scCtx, ws.devOn, hasClip, clip) && ds.seg.absX == box.AbsX && ds.seg.absY == box.AbsY {
				v.reuseRetainedSeg(&ds.seg, ws, &scCtx, hdr)
				return true, false
			}
			v.prepareRetainedSegEmit(&ds.seg, ws)
			emitDmg := !ws.batch.FullDamage && (!clean || ds.seg.absX != box.AbsX || ds.seg.absY != box.AbsY)
			if v.emitDrawLeafSegment(id, hdr, ws.batch, ws.snap, box, vis, ds, emitDmg, ws.devOn, false) {
				v.commitRetainedSeg(&ds.seg, ws, &scCtx, hdr)
			} else {
				ds.seg.retire(&ws.batch.Deletes)
				hdr.Flags |= nodeFlagEmitted
				hdr.Dirty &^= nodeDirtySubtreeEmit | nodeDirtyEmitSelf
			}
			return true, false
		}
		if ds != nil && (ds.seg.valid || ds.seg.segID != 0) {
			ds.seg.retire(&ws.batch.Deletes)
		}
	}
	if hdr.Kind != nodeBox {
		if ds := v.draws[id]; ds != nil && (ds.seg.valid || ds.seg.segID != 0) {
			ds.seg.retire(&ws.batch.Deletes)
		}
	}
	return false, false
}
