package ui

import (
	"github.com/ekesti/etch/gfx/geom"
	"github.com/ekesti/etch/gfx/gpu"
	"github.com/ekesti/etch/gfx/scene"
	"github.com/ekesti/etch/rt"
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
		len(snap.Viewports) > m.VPStart
}

func (v *View) flushChrome(w *emitWalkState, force bool) {
	if !force && !v.markHasSegmentContent(w.chromeMark) {
		return
	}
	segID := v.ensureChromeSegID(w.chromeIdx)
	w.chromeIdx++
	delta := w.batch.AcquireDelta(segID)
	v.enc.FinishSegment(w.chromeMark, segID, 0, 0, w.devOn, delta)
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

func (v *View) tagDevItemNode(snap *rt.FrameSnapshot, slot uint32, nodeID uint64) {
	for uint32(len(snap.DevItemToNode)) <= slot {
		snap.DevItemToNode = append(snap.DevItemToNode, 0)
	}
	snap.DevItemToNode[slot] = nodeID
}

func (v *View) tagDevItemRange(snap *rt.FrameSnapshot, start int, nodeID NodeID) {
	end := len(snap.Scene.Items)
	if start >= end {
		return
	}
	for len(snap.DevItemToNode) < end {
		snap.DevItemToNode = append(snap.DevItemToNode, 0)
	}
	for idx := start; idx < end; idx++ {
		snap.DevItemToNode[idx] = uint64(nodeID)
	}
}

func (v *View) syncCurveTableToBatch(batch *rt.CommitBatch) {
	if v.svgCurveTbl == nil || len(v.svgCurveTbl.Shapes()) <= 1 {
		return
	}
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
		if len(v.encSnap.Scene.CompositorLayers) > 0 || len(v.encSnap.Scene.OverlayLayers) > 0 || len(v.encSnap.DriverOverlays) > 0 {
			batch.HasOSLayers = true
			batch.CompositorLayers, v.encSnap.Scene.CompositorLayers = v.encSnap.Scene.CompositorLayers, batch.CompositorLayers[:0]
			batch.OverlayLayers, v.encSnap.Scene.OverlayLayers = v.encSnap.Scene.OverlayLayers, batch.OverlayLayers[:0]
			batch.DriverOverlays, v.encSnap.DriverOverlays = v.encSnap.DriverOverlays, batch.DriverOverlays[:0]
		}
		v.syncCurveTableToBatch(batch)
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
