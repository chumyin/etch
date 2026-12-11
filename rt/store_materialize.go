package rt

import (
	"math"

	"github.com/ekesti/etch/gfx/geom"
	"github.com/ekesti/etch/gfx/scene"
	"github.com/ekesti/etch/rt/hit"
)

func remapBaseXF(xf, baseXF, globalBaseXF uint16) uint16 {
	if xf == baseXF {
		return globalBaseXF
	}
	return xf
}

func remapBaseClip(clip, baseClip, globalBaseClip int32) int32 {
	if clip == scene.ClipNone {
		return scene.ClipNone
	}
	if clip == baseClip {
		return globalBaseClip
	}
	return clip
}

func rebaseSegBind(cb *ChannelBind, seg *storeSeg) {
	// Domain 1: ItemSlot for any item-targeting bind.
	switch cb.TargetKind {
	case TargetParamColor, TargetBorderColor, TargetRectSize:
		if len(seg.Items) > 0 && cb.ItemSlot >= seg.ItemStart {
			cb.ItemSlot = seg.itemStart + (cb.ItemSlot - seg.ItemStart)
		}
	}
	// Domain 2: TargetSlot & companion pool slots by target domain.
	switch cb.TargetKind {
	case TargetParamColor:
		if cb.TargetSlot != 0 && len(seg.Params) > 0 && cb.TargetSlot >= seg.ParamStart {
			cb.TargetSlot = seg.paramStartPool + (cb.TargetSlot - seg.ParamStart)
		}
	case TargetTransform2D, TargetTransform3D:
		cb.TargetSlot = uint32(remapBaseXF(uint16(cb.TargetSlot), seg.BaseXF, seg.globalBaseXF))
	case TargetLayerOpacity:
		if len(seg.LayerOps) > 0 && int32(cb.TargetSlot) >= seg.LayerOpStart {
			cb.TargetSlot = uint32(int32(seg.layerOpOff) + (int32(cb.TargetSlot) - seg.LayerOpStart))
		}
	}
	// Domain 3: Optional ParentXF transform reference on any bind.
	if cb.ParentXF != 0 {
		cb.ParentXF = remapBaseXF(cb.ParentXF, seg.BaseXF, seg.globalBaseXF)
	}
}

func (st *SceneStore) rebaseItemsRange(items []scene.Item, bounds []scene.CullBounds, seg *storeSeg, effBaseXF uint16, globalBaseClip int32, curSpan, spanOff uint32, hasMultiSpan bool) {
	for i := range items {
		it, bd := &items[i], &bounds[i]
		origSpan := bd.SpanID
		oldXF, fl := scene.UnpackXFFlags(it.XFFlags)
		newXF := remapBaseXF(oldXF, seg.BaseXF, effBaseXF)
		newXFFlags := scene.PackXFFlags(newXF, fl)
		it.XFFlags = newXFFlags
		it.ClipIdx = remapBaseClip(it.ClipIdx, seg.BaseClip, globalBaseClip)
		bd.XFFlags = newXFFlags
		if !hasMultiSpan || int32(origSpan) < seg.SpanStart {
			bd.SpanID = curSpan
		} else {
			bd.SpanID = spanOff + (origSpan - uint32(seg.SpanStart))
		}

		kind, pid, aux := scene.UnpackItemKind(it.Kind)
		if kind == scene.KindGlyphRun {
			oldG := math.Float32bits(it.Param[0])
			newG := seg.glyphStartPool + (oldG - seg.GlyphStart)
			it.Param[0] = math.Float32frombits(newG)
			it.Geom[2] = float32(newG)
		} else if kind == scene.KindGradient {
			if pid != 0 && fl&scene.FlagParamColor == 0 && len(seg.Brushes) > 0 && uint32(pid) >= seg.BrushStart {
				pid = scene.ParamID(seg.brushStartPool + (uint32(pid) - seg.BrushStart))
			}
		} else if kind == scene.KindCustom && len(seg.CustomBindings) > 0 {
			matID, bindID := scene.UnpackCustomRef(bd.PSOBucket)
			if bindID != 0 && bindID >= seg.CustomBindStart {
				bindID = seg.customBindOff + (bindID - seg.CustomBindStart)
				bd.PSOBucket = scene.PackCustomRef(matID, bindID)
			}
		}
		if kind != scene.KindImage && (kind != scene.KindGradient || fl&scene.FlagParamColor != 0) && pid != 0 && len(seg.Params) > 0 && uint32(pid) >= seg.ParamStart {
			pid = scene.ParamID(seg.paramStartPool + (uint32(pid) - seg.ParamStart))
		}
		it.Kind = scene.PackItemKind(kind, pid, aux)
	}
}

func (st *SceneStore) materializeFrom(prefixLen int, gen uint64, work *scene.GPUScene, meta *SceneMeta, hitIdx *hit.Index, access *AccessSync, explicitLocalDmg, hasAccessFocus, accumulate bool) (bindsChanged, hitsChanged, dropsChanged, accessChanged bool) {
	var prev *storeSeg
	if prefixLen > 0 && prefixLen <= len(st.order) {
		cand := st.byID[st.order[prefixLen-1]]
		if cand == nil || !cand.inOrder || !cand.endCursorsValid {
			prefixLen = 0
		} else {
			prev = cand
		}
	} else {
		prefixLen = 0
	}

	prevItemLen, prevGlyphLen, prevParamLen, prevCustomBindLen := len(work.Items), len(work.Glyphs), len(work.Params), len(work.CustomBindings)
	if len(st.oldOrderScratch) > prefixLen {
		for _, id := range st.oldOrderScratch[prefixLen:] {
			if seg := st.byID[id]; seg != nil {
				seg.wasInOrderBefore = true
				if explicitLocalDmg && (!seg.inNewOrder || seg.tailMoved) {
					st.recordWorkRangeDamage(work, seg.itemStart, seg.itemEnd)
				}
			}
		}
	}
	curSpan := uint32(0)
	if prefixLen == 0 {
		work.Reset()
		clear(st.metricMap)
		work.SnapGen = gen
		work.LayoutWidth = st.layoutW
		work.LayoutHeight = st.layoutH
		work.Scale = max(st.scale, 1)
		work.ClearColor = st.clearColor
		work.FullPoolDirty = true

		// Reserved sentinel entries at slot 0, plus shared parent transforms/clips when provided.
		work.Params = append(work.Params, scene.ParamEntry{})
		meta.TransformNodes = meta.TransformNodes[:0]
		if len(st.sharedXFs) > 0 {
			work.Transforms = append(work.Transforms, st.sharedXFs...)
			if len(st.sharedXFNodes) == len(st.sharedXFs) {
				meta.TransformNodes = append(meta.TransformNodes, st.sharedXFNodes...)
			} else {
				for _, xf := range st.sharedXFs {
					meta.TransformNodes = append(meta.TransformNodes, TransformNodeFromGPU(xf, false))
				}
			}
		} else {
			work.Transforms = append(work.Transforms, scene.TransformGPUFrom2D(scene.Transform2D{1, 0, 0, 1, 0, 0}, work.Scale, false))
			meta.TransformNodes = append(meta.TransformNodes, TransformNode{Local2D: scene.IdentityTransform()})
		}
		if len(st.sharedClips) > 0 {
			work.Clips = append(work.Clips, st.sharedClips...)
		}
		for i := range work.Clips {
			if work.Clips[i].Flags&uint32(scene.ClipFlagAxisRect) != 0 {
				work.SceneFlags |= scene.SceneFlagHasAxisRectClips
				break
			}
		}
		work.Spans = append(work.Spans, scene.SpanDesc{LayerOpIdx: -1, DepthBiasPassA: true, Bounds: geom.RectF{W: float64(st.layoutW), H: float64(st.layoutH)}})
		st.curveVersion++
		st.metricVersion++
		st.brushVersion++

		if st.hasCurveTable && len(st.curveShapes) > 1 {
			work.CurveShapes = append(work.CurveShapes, st.curveShapes...)
			work.CurveSegs = append(work.CurveSegs, st.curveSegs...)
			work.CurveBands = append(work.CurveBands, st.curveBands...)
			work.CurveIndices = append(work.CurveIndices, st.curveIndices...)
		}
		work.CompositorLayers = append(work.CompositorLayers[:0], st.compositorLayers...)
		work.OverlayLayers = append(work.OverlayLayers[:0], st.overlayLayers...)

		meta.SnapGen = gen
		meta.Opaque = st.opaque
		meta.Hits = meta.Hits[:0]
		meta.DropTargets = meta.DropTargets[:0]
		meta.ChannelBinds = meta.ChannelBinds[:0]
		meta.AccessNodes = meta.AccessNodes[:0]
		meta.AccessGeos = meta.AccessGeos[:0]
		meta.LayerGeos = meta.LayerGeos[:0]
		meta.AccessFocus = st.accessFocus
		meta.DriverOverlays = append(meta.DriverOverlays[:0], st.driverOverlays...)
		meta.Viewports = meta.Viewports[:0]
		meta.DevItemToNode = meta.DevItemToNode[:0]

		for _, seg := range st.byID {
			if seg != nil {
				seg.inOrder = false
				seg.endCursorsValid = false
			}
		}
	} else {
		if !accumulate {
			work.DirtyItemRanges = work.DirtyItemRanges[:0]
			work.DirtyGlyphRanges = work.DirtyGlyphRanges[:0]
			work.FullPoolDirty = false
			work.Patches = work.Patches[:0]
		}
		work.SnapGen = gen
		meta.SnapGen = gen
		work.LayoutWidth = st.layoutW
		work.LayoutHeight = st.layoutH
		work.Scale = max(st.scale, 1)
		meta.Opaque = st.opaque
		if hasAccessFocus && meta.AccessFocus != st.accessFocus {
			meta.AccessFocus = st.accessFocus
			accessChanged = true
		}
		for _, id := range st.order[:prefixLen] {
			if seg := st.byID[id]; seg != nil && seg.touchedInBatch {
				bDiff, hDiff, dDiff, aDiff := st.patchSegmentInPlace(seg, work, meta)
				bindsChanged = bindsChanged || bDiff
				hitsChanged = hitsChanged || hDiff
				dropsChanged = dropsChanged || dDiff
				accessChanged = accessChanged || aDiff
			}
		}
		if len(st.oldOrderScratch) > prefixLen {
			for _, id := range st.oldOrderScratch[prefixLen:] {
				if seg := st.byID[id]; seg != nil {
					seg.inOrder = false
					seg.endCursorsValid = false
				}
			}
			hitsChanged = hitsChanged || len(meta.Hits) != int(prev.hitEnd)
			dropsChanged = dropsChanged || len(meta.DropTargets) != int(prev.dropEnd)
			accessChanged = accessChanged || len(meta.AccessNodes) != int(prev.accessEnd)
			bindsChanged = bindsChanged || len(meta.ChannelBinds) != int(prev.bindEnd)
		}
		if len(work.Items) > int(prev.itemEnd) {
			clear(work.Items[prev.itemEnd:])
			clear(work.Bounds[prev.itemEnd:])
		}
		work.Params = work.Params[:prev.paramEnd]
		work.Glyphs = work.Glyphs[:prev.glyphEnd]
		work.Brushes = work.Brushes[:prev.brushEnd]
		work.GradStops = work.GradStops[:prev.stopEnd]
		work.CustomBindings = work.CustomBindings[:prev.customBindEnd]
		work.Items = work.Items[:prev.itemEnd]
		work.Bounds = work.Bounds[:prev.itemEnd]
		work.Spans = work.Spans[:prev.spanEnd]
		work.LayerOps = work.LayerOps[:prev.layerOpEnd]
		work.Anchors = work.Anchors[:prev.anchorEnd]
		work.CompositorLayers = append(work.CompositorLayers[:0], st.compositorLayers...)
		work.OverlayLayers = append(work.OverlayLayers[:0], st.overlayLayers...)
		work.SceneFlags = prev.endSceneFlags
		curSpan = prev.endCurSpan
		if int(curSpan) < len(work.Spans) {
			work.Spans[curSpan].ItemCount = uint32(len(work.Items)) - work.Spans[curSpan].FirstItem
		}
		meta.Hits = meta.Hits[:prev.hitEnd]
		meta.DropTargets = meta.DropTargets[:prev.dropEnd]
		meta.ChannelBinds = meta.ChannelBinds[:prev.bindEnd]
		meta.AccessNodes = meta.AccessNodes[:prev.accessEnd]
		if int(prev.accessEnd) <= len(meta.AccessGeos) {
			meta.AccessGeos = meta.AccessGeos[:prev.accessEnd]
		}
		if int(prev.layerGeoEnd) <= len(meta.LayerGeos) {
			meta.LayerGeos = meta.LayerGeos[:prev.layerGeoEnd]
		}
		meta.Viewports = meta.Viewports[:prev.vpEnd]
		meta.DriverOverlays = append(meta.DriverOverlays[:0], st.driverOverlays...)
		meta.DevItemToNode = meta.DevItemToNode[:prev.devNodeEnd]
	}

	for _, id := range st.order[prefixLen:] {
		seg := st.byID[id]
		if seg == nil {
			continue
		}
		seg.inOrder = true
		seg.paramStartPool = uint32(len(work.Params))
		seg.glyphStartPool = uint32(len(work.Glyphs))
		seg.stopStartPool = uint32(len(work.GradStops))
		seg.itemStart = uint32(len(work.Items))
		seg.layerOpOff = uint32(len(work.LayerOps))
		seg.hitStart = uint32(len(meta.Hits))
		seg.dropStart = uint32(len(meta.DropTargets))
		seg.bindStart = uint32(len(meta.ChannelBinds))

		if seg.globalBaseXF >= uint16(len(work.Transforms)) {
			seg.globalBaseXF = 0
		}
		if seg.globalBaseClip >= int32(len(work.Clips)) {
			seg.globalBaseClip = scene.ClipNone
		}
		effBaseXF := seg.globalBaseXF

		pSlack := segPoolSlack(len(seg.Params), seg.needsHeadroom, 2)
		seg.paramCap = uint32(pSlack)
		work.Params = appendZeroPad(append(work.Params, seg.Params...), pSlack-len(seg.Params))

		sSlack := segPoolSlack(len(seg.GradStops), seg.needsHeadroom, 4)
		seg.stopCap = uint32(sSlack)
		work.GradStops = appendZeroPad(append(work.GradStops, seg.GradStops...), sSlack-len(seg.GradStops))

		seg.customBindOff = 0
		if len(seg.CustomBindings) > 0 {
			if len(work.CustomBindings) == 0 {
				work.CustomBindings = append(work.CustomBindings, scene.CustomTexBinding{})
			}
			seg.customBindOff = uint16(len(work.CustomBindings))
			work.CustomBindings = append(work.CustomBindings, seg.CustomBindings...)
		}

		bSlack := segPoolSlack(len(seg.Brushes), seg.needsHeadroom, 2)
		seg.brushCap = uint32(bSlack)
		if len(seg.Brushes) > 0 && len(work.Brushes) == 0 {
			work.Brushes = append(work.Brushes, scene.BrushGPU{})
		}
		seg.brushStartPool = uint32(len(work.Brushes))
		if len(seg.Brushes) > 0 {
			bBase := len(work.Brushes)
			work.Brushes = append(work.Brushes, seg.Brushes...)
			rebaseSegBrushes(work.Brushes[bBase:], seg)
		}
		work.Brushes = appendZeroPad(work.Brushes, bSlack-len(seg.Brushes))

		gSlack := segPoolSlack(len(seg.Glyphs), seg.needsHeadroom, 32)
		seg.glyphCap = uint32(gSlack)
		if len(seg.Glyphs) > 0 {
			gBase := len(work.Glyphs)
			work.Glyphs = append(work.Glyphs, seg.Glyphs...)
			st.remapSegGlyphs(work.Glyphs[gBase:], seg, work)
		}
		work.Glyphs = appendZeroPad(work.Glyphs, gSlack-len(seg.Glyphs))

		iSlack := segPoolSlack(len(seg.Items), seg.needsHeadroom, 2)
		seg.activeSpan = curSpan

		hasMultiSpan := len(seg.Spans) > 0 || len(seg.LayerOps) > 0
		spanOff := uint32(len(work.Spans))
		seg.itemCap = uint32(iSlack)
		if len(seg.Items) > 0 {
			iBase := len(work.Items)
			work.Items = append(work.Items, seg.Items...)
			work.Bounds = append(work.Bounds, seg.Bounds...)
			st.rebaseItemsRange(work.Items[iBase:iBase+len(seg.Items)], work.Bounds[iBase:iBase+len(seg.Items)], seg, effBaseXF, seg.globalBaseClip, curSpan, spanOff, hasMultiSpan)
		}
		work.Items = appendZeroPad(work.Items, iSlack-len(seg.Items))
		work.Bounds = appendZeroPad(work.Bounds, iSlack-len(seg.Items))
		if seg.HasImages {
			work.SceneFlags |= scene.SceneFlagHasImages
		}
		if seg.HasCustom {
			work.SceneFlags |= scene.SceneFlagHasCustom
		}

		if hasMultiSpan {
			opOff := int32(len(work.LayerOps))
			work.Spans = append(work.Spans, seg.Spans...)
			for i := int(spanOff); i < len(work.Spans); i++ {
				sp := &work.Spans[i]
				sp.FirstItem = seg.itemStart + (sp.FirstItem - seg.ItemStart)
				if sp.LayerOpIdx >= 0 {
					sp.LayerOpIdx = opOff + (sp.LayerOpIdx - seg.LayerOpStart)
				}
			}
			if int(spanOff) < len(work.Spans) && int(curSpan) < int(spanOff) && work.Spans[spanOff].FirstItem >= work.Spans[curSpan].FirstItem {
				work.Spans[curSpan].ItemCount = work.Spans[spanOff].FirstItem - work.Spans[curSpan].FirstItem
			}
			work.LayerOps = append(work.LayerOps, seg.LayerOps...)
			for i := int(opOff); i < len(work.LayerOps); i++ {
				op := &work.LayerOps[i]
				op.SpanIdx = spanOff + (op.SpanIdx - uint32(seg.SpanStart))
			}
			if len(work.Spans) > 0 {
				curSpan = uint32(len(work.Spans) - 1)
				if uint32(len(work.Items)) >= work.Spans[curSpan].FirstItem {
					work.Spans[curSpan].ItemCount = uint32(len(work.Items)) - work.Spans[curSpan].FirstItem
				}
			}
		} else if int(curSpan) < len(work.Spans) {
			work.Spans[curSpan].ItemCount = uint32(len(work.Items)) - work.Spans[curSpan].FirstItem
		}

		if seg.DevOn && len(seg.DevItemToNode) == len(seg.Items) {
			for len(meta.DevItemToNode) < int(seg.itemStart) {
				meta.DevItemToNode = append(meta.DevItemToNode, 0)
			}
			meta.DevItemToNode = append(meta.DevItemToNode, seg.DevItemToNode...)
			for i := len(seg.Items); i < iSlack; i++ {
				meta.DevItemToNode = append(meta.DevItemToNode, 0)
			}
		}

		if len(seg.Anchors) > 0 {
			aBase := len(work.Anchors)
			work.Anchors = append(work.Anchors, seg.Anchors...)
			for i := aBase; i < len(work.Anchors); i++ {
				work.Anchors[i].XFIdx = remapBaseXF(work.Anchors[i].XFIdx, seg.BaseXF, effBaseXF)
				work.Anchors[i].ClipIdx = remapBaseClip(work.Anchors[i].ClipIdx, seg.BaseClip, seg.globalBaseClip)
			}
		}

		seg.hitCount = uint32(len(seg.Hits))
		if len(seg.Hits) > 0 {
			hBase := len(meta.Hits)
			meta.Hits = append(meta.Hits, seg.Hits...)
			for i := hBase; i < len(meta.Hits); i++ {
				rebaseSegHit(&meta.Hits[i], seg, effBaseXF)
			}
		}

		seg.dropCount = uint32(len(seg.DropTargets))
		if len(seg.DropTargets) > 0 {
			meta.DropTargets = append(meta.DropTargets, seg.DropTargets...)
		}

		seg.bindCount = uint32(len(seg.ChannelBinds))
		if len(seg.ChannelBinds) > 0 {
			bBase := len(meta.ChannelBinds)
			meta.ChannelBinds = append(meta.ChannelBinds, seg.ChannelBinds...)
			for i := bBase; i < len(meta.ChannelBinds); i++ {
				rebaseSegBind(&meta.ChannelBinds[i], seg)
			}
		}

		seg.accessStart = uint32(len(meta.AccessNodes))
		seg.accessCount = uint32(len(seg.AccessNodes))
		meta.AccessNodes = append(meta.AccessNodes, seg.AccessNodes...)
		if len(seg.AccessGeos) == len(seg.AccessNodes) && len(seg.AccessNodes) > 0 {
			gBase := len(meta.AccessGeos)
			meta.AccessGeos = append(meta.AccessGeos, seg.AccessGeos...)
			for i := gBase; i < len(meta.AccessGeos); i++ {
				meta.AccessGeos[i].XFIdx = remapBaseXF(meta.AccessGeos[i].XFIdx, seg.BaseXF, effBaseXF)
			}
		} else if len(seg.AccessNodes) > 0 {
			for _, an := range seg.AccessNodes {
				meta.AccessGeos = append(meta.AccessGeos, AccessGeo{NodeID: an.ID, XFIdx: effBaseXF, Local: an.Bounds})
			}
		}
		if len(seg.LayerGeos) > 0 {
			lgBase := len(meta.LayerGeos)
			meta.LayerGeos = append(meta.LayerGeos, seg.LayerGeos...)
			for i := lgBase; i < len(meta.LayerGeos); i++ {
				meta.LayerGeos[i].OpIdx = seg.layerOpOff + uint32(int32(meta.LayerGeos[i].OpIdx)-seg.LayerOpStart)
				meta.LayerGeos[i].XFIdx = remapBaseXF(meta.LayerGeos[i].XFIdx, seg.BaseXF, effBaseXF)
			}
		}
		seg.vpStart = uint32(len(meta.Viewports))
		seg.vpCount = uint32(len(seg.Viewports))
		meta.Viewports = append(meta.Viewports, seg.Viewports...)

		seg.endSceneFlags = work.SceneFlags
		seg.endCurSpan = curSpan
		seg.paramEnd = uint32(len(work.Params))
		seg.glyphEnd = uint32(len(work.Glyphs))
		seg.brushEnd = uint32(len(work.Brushes))
		seg.stopEnd = uint32(len(work.GradStops))
		seg.customBindEnd = uint32(len(work.CustomBindings))
		seg.itemEnd = uint32(len(work.Items))
		seg.spanEnd = uint32(len(work.Spans))
		seg.layerOpEnd = uint32(len(work.LayerOps))
		seg.anchorEnd = uint32(len(work.Anchors))
		seg.hitEnd = uint32(len(meta.Hits))
		seg.dropEnd = uint32(len(meta.DropTargets))
		seg.bindEnd = uint32(len(meta.ChannelBinds))
		seg.accessEnd = uint32(len(meta.AccessNodes))
		seg.layerGeoEnd = uint32(len(meta.LayerGeos))
		seg.vpEnd = uint32(len(meta.Viewports))
		seg.devNodeEnd = uint32(len(meta.DevItemToNode))
		seg.endCursorsValid = true
		if explicitLocalDmg && (!seg.wasInOrderBefore || seg.tailMoved || seg.sharedMoved) {
			st.recordLocalRangeDamage(work, seg.itemStart, seg.itemEnd)
		}
	}

	if len(work.Spans) > 0 && len(work.LayerOps) == 0 {
		work.Spans[0].ItemCount = uint32(len(work.Items))
	}
	if prefixLen > 0 && prev != nil {
		if len(work.Items) < prevItemLen || len(work.Glyphs) < prevGlyphLen || len(work.Params) < prevParamLen || len(work.CustomBindings) < prevCustomBindLen {
			work.FullPoolDirty = true
		}
		if n := len(work.Items) - int(prev.itemEnd); n > 0 {
			work.DirtyItemRanges = append(work.DirtyItemRanges, scene.PoolRange{Start: prev.itemEnd, Count: uint32(n)})
		}
		if n := len(work.Glyphs) - int(prev.glyphEnd); n > 0 {
			work.DirtyGlyphRanges = append(work.DirtyGlyphRanges, scene.PoolRange{Start: prev.glyphEnd, Count: uint32(n)})
		}
		if len(meta.Hits) > int(prev.hitEnd) {
			hitsChanged = true
		}
		if len(meta.DropTargets) > int(prev.dropEnd) {
			dropsChanged = true
		}
		if len(meta.AccessNodes) > int(prev.accessEnd) {
			accessChanged = true
		}
		if len(meta.ChannelBinds) > int(prev.bindEnd) {
			bindsChanged = true
		}
	} else {
		hitsChanged = len(meta.Hits) > 0
		dropsChanged = len(meta.DropTargets) > 0
		accessChanged = len(meta.AccessNodes) > 0
		bindsChanged = len(meta.ChannelBinds) > 0
	}

	st.version++
	work.StoreVersion = st.version
	work.CurveVersion = st.curveVersion
	work.MetricVersion = st.metricVersion
	work.BrushVersion = st.brushVersion

	if hitIdx != nil && (prefixLen == 0 || hitsChanged) {
		hitIdx.Load(meta.Hits)
	}
	if access != nil && (prefixLen == 0 || accessChanged) {
		st.rebuildAccess(meta, access)
	}
	return bindsChanged, hitsChanged, dropsChanged, accessChanged
}

// CommitFromSnapshot populates a FullReplace CommitBatch from a complete FrameSnapshot.
func CommitFromSnapshot(b *CommitBatch, snap *FrameSnapshot, segID SegmentID) {
	if b == nil || snap == nil {
		return
	}
	sc := &snap.Scene
	b.Reset()
	b.Gen, b.Opaque, b.Resources = snap.SnapGen, snap.Opaque, snap.Resources
	b.LayoutWidth, b.LayoutHeight, b.Scale, b.ClearColor = sc.LayoutWidth, sc.LayoutHeight, sc.Scale, sc.ClearColor
	b.HasExplicitDamage, b.FullDamage, b.FullReplace = snap.HasExplicitDamage, snap.FullDamage || !snap.HasExplicitDamage, true
	b.HasAccessFocus, b.AccessFocus = snap.AccessFocus != 0 || len(snap.AccessNodes) > 0, snap.AccessFocus
	b.DamageRects = append(b.DamageRects, snap.DamageRects...)
	if len(sc.Transforms) > 0 || len(sc.Clips) > 0 {
		b.HasSharedXFs = true
		b.Transforms = append(b.Transforms, sc.Transforms...)
		b.TransformNodes = append(b.TransformNodes, snap.TransformNodes...)
		b.Clips = append(b.Clips, sc.Clips...)
	}
	if len(sc.CurveShapes) > 1 {
		b.HasCurveTable = true
		b.CurveShapes = append(b.CurveShapes, sc.CurveShapes...)
		b.CurveBands = append(b.CurveBands, sc.CurveBands...)
		b.CurveIndices = append(b.CurveIndices, sc.CurveIndices...)
		b.CurveSegs = append(b.CurveSegs, sc.CurveSegs...)
	}
	if len(sc.CompositorLayers) > 0 || len(sc.OverlayLayers) > 0 || len(snap.DriverOverlays) > 0 {
		b.HasOSLayers = true
		b.CompositorLayers = append(b.CompositorLayers, sc.CompositorLayers...)
		b.OverlayLayers = append(b.OverlayLayers, sc.OverlayLayers...)
		b.DriverOverlays = append(b.DriverOverlays, snap.DriverOverlays...)
	}
	d := b.AcquireDelta(segID)
	d.BaseClip = scene.ClipNone
	d.Items = append(d.Items, sc.Items...)
	d.Bounds = append(d.Bounds, sc.Bounds...)
	if len(sc.Params) > 1 {
		d.ParamStart, d.Params = 1, append(d.Params, sc.Params[1:]...)
	}
	d.Glyphs = append(d.Glyphs, sc.Glyphs...)
	d.GlyphMetrics = append(d.GlyphMetrics, sc.GlyphMetrics...)
	d.Brushes = append(d.Brushes, sc.Brushes...)
	d.GradStops = append(d.GradStops, sc.GradStops...)
	if len(sc.CustomBindings) > 1 {
		d.CustomBindStart, d.CustomBindings = 1, append(d.CustomBindings, sc.CustomBindings[1:]...)
	}
	if len(sc.Spans) > 1 {
		d.SpanStart, d.Spans = 1, append(d.Spans, sc.Spans[1:]...)
	}
	d.LayerOps = append(d.LayerOps, sc.LayerOps...)
	d.HasLayerOp = len(d.LayerOps) > 0 || len(d.Spans) > 0
	d.Hits = append(d.Hits, snap.Hits...)
	d.DropTargets = append(d.DropTargets, snap.DropTargets...)
	d.ChannelBinds = append(d.ChannelBinds, snap.ChannelBinds...)
	d.AccessNodes = append(d.AccessNodes, snap.AccessNodes...)
	d.AccessGeos = append(d.AccessGeos, snap.AccessGeos...)
	d.LayerGeos = append(d.LayerGeos, snap.LayerGeos...)
	d.Anchors = append(d.Anchors, sc.Anchors...)
	d.Viewports = append(d.Viewports, snap.Viewports...)
	if len(snap.DevItemToNode) > 0 {
		d.DevOn, d.DevItemToNode = true, append(d.DevItemToNode, snap.DevItemToNode...)
	}
	for i := range d.Items {
		if k, _, _ := scene.UnpackItemKind(d.Items[i].Kind); k == scene.KindImage {
			d.HasImages = true
		} else if k == scene.KindCustom {
			d.HasCustom = true
		}
	}
}
