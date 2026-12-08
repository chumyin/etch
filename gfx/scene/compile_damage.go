package scene

import (
	"cmp"
	"image"
	"math"
	"slices"

	"github.com/ekesti/etch/gfx/geom"
)

func (s *Scene) chunkHasDirtyParamOrBrush(sl *chunkSlot, dirtyParamMask [2]uint64, hasAnyDirtyParam, hasAnyDirtyBrush bool) bool {
	paramCandidate := hasAnyDirtyParam && (sl.paramMask[0]&dirtyParamMask[0]|sl.paramMask[1]&dirtyParamMask[1]) != 0
	brushCandidate := hasAnyDirtyBrush && sl.hasGradient()
	if !paramCandidate && !brushCandidate {
		return false
	}
	end := sl.start + sl.count
	for i := sl.start; i < end; i++ {
		p := &s.slab.prims[i]
		if paramCandidate {
			if p.ParamID != 0 && p.Flags&PrimFlagInlineColor == 0 && s.params.IsDirty(p.ParamID) {
				return true
			}
			if p.ExtraParamID != 0 && p.Flags&PrimFlagBorderGradient == 0 && s.params.IsDirty(p.ExtraParamID) {
				return true
			}
		}
		if brushCandidate &&
			((p.Flags&PrimFlagGradient != 0 && s.brushes.IsDirty(BrushID(p.AuxID))) ||
				(p.Flags&PrimFlagBorderGradient != 0 && s.brushes.IsDirty(BrushID(p.ExtraParamID)))) {
			return true
		}
	}
	return false
}

func (s *Scene) beginChunkVisit(nSlots int) {
	if cap(s.visitStamp) < nSlots {
		s.visitStamp = make([]uint32, nSlots)
		s.visitEpoch = 0
	} else if len(s.visitStamp) < nSlots {
		clear(s.visitStamp[len(s.visitStamp):nSlots])
		s.visitStamp = s.visitStamp[:nSlots]
	}
	s.visitEpoch++
	if s.visitEpoch == 0 {
		clear(s.visitStamp)
		s.visitEpoch = 1
	}
}

func (s *Scene) isChunkVisited(idx uint32) bool {
	return int(idx) < len(s.visitStamp) && s.visitStamp[idx] == s.visitEpoch
}

func (s *Scene) markChunkVisited(idx uint32) bool {
	if s.visitStamp[idx] == s.visitEpoch {
		return false
	}
	s.visitStamp[idx] = s.visitEpoch
	return true
}

func (s *Scene) ensureLayerVis(nLayers int) {
	if len(s.layerVis) >= nLayers {
		return
	}
	if cap(s.layerVis) >= nLayers {
		oldLen := len(s.layerVis)
		s.layerVis = s.layerVis[:nLayers]
		clear(s.layerVis[oldLen:])
	} else {
		grown := make([][]uint32, nLayers)
		copy(grown, s.layerVis)
		s.layerVis = grown
	}
}

func (s *Scene) ensureLayerGrids(nLayers int) {
	if len(s.layerGrids) >= nLayers {
		return
	}
	if cap(s.layerGrids) >= nLayers {
		oldLen := len(s.layerGrids)
		s.layerGrids = s.layerGrids[:nLayers]
		clear(s.layerGrids[oldLen:])
	} else {
		grown := make([]layerSpatialGrid, nLayers)
		copy(grown, s.layerGrids)
		s.layerGrids = grown
	}
}

func (s *Scene) ensureVisArrays(n int) {
	if len(s.visListIdx) < n {
		oldLen := len(s.visListIdx)
		if cap(s.visListIdx) >= n {
			s.visListIdx = s.visListIdx[:n]
			clear(s.visListIdx[oldLen:n])
		} else {
			grown := make([]int32, n, max(cap(s.visListIdx)*2, n))
			copy(grown, s.visListIdx)
			s.visListIdx = grown
		}
	}
	if len(s.visLayer) < n {
		oldLen := len(s.visLayer)
		if cap(s.visLayer) >= n {
			s.visLayer = s.visLayer[:n]
			clear(s.visLayer[oldLen:n])
		} else {
			grown := make([]LayerID, n, max(cap(s.visLayer)*2, n))
			copy(grown, s.visLayer)
			s.visLayer = grown
		}
	}
}

func (s *Scene) addVisChunk(idx uint32, layer LayerID) {
	if s.visListIdx[idx] != 0 {
		if s.visLayer[idx] == layer {
			return
		}
		s.removeVisChunk(idx)
	}
	s.layerVis[layer] = append(s.layerVis[layer], idx)
	s.visListIdx[idx] = int32(len(s.layerVis[layer]))
	s.visLayer[idx] = layer
}

func (s *Scene) removeVisChunk(idx uint32) {
	if int(idx) >= len(s.visListIdx) {
		return
	}
	pos := int(s.visListIdx[idx]) - 1
	if pos < 0 {
		return
	}
	layer := s.visLayer[idx]
	list := s.layerVis[layer]
	last := len(list) - 1
	if pos != last {
		moved := list[last]
		list[pos] = moved
		s.visListIdx[moved] = int32(pos + 1)
	}
	s.layerVis[layer] = list[:last]
	s.visListIdx[idx] = 0
	s.visLayer[idx] = 0
}

func (s *Scene) setChunkVisible(idx uint32, layer LayerID, visible bool) {
	if visible {
		s.addVisChunk(idx, layer)
	} else {
		s.removeVisChunk(idx)
	}
}

func (s *Scene) viewportCullRect(scale float32) (geom.RectF, bool) {
	if s.hasPasses || s.layers.HasPromoted() || s.prevViewport.Dx() <= 0 || s.prevViewport.Dy() <= 0 {
		return geom.RectF{}, false
	}
	effScale := float64(scale)
	if effScale <= 0 {
		effScale = 1
	}
	inv := 1.0 / effScale
	pad := 64.0
	if s.slab.blurChunkCount > 0 {
		pad = 128.0
	}
	return geom.RectF{
		X: float64(s.prevViewport.Min.X)*inv - pad,
		Y: float64(s.prevViewport.Min.Y)*inv - pad,
		W: float64(s.prevViewport.Dx())*inv + 2*pad,
		H: float64(s.prevViewport.Dy())*inv + 2*pad,
	}, true
}

func (s *Scene) processChunkSlot(idx uint32, sl *chunkSlot, scale float32, dirtyParamMask [2]uint64, hasAnyDirtyParam, hasAnyDirtyBrush, fullVisRebuild, appendOrder, layersResolved, hasPromoted, fullScan bool) (visibilityChanged bool) {
	if !sl.isAlive() {
		if !fullScan && int(idx) < len(s.visListIdx) && s.visListIdx[idx] != 0 {
			s.removeVisChunk(idx)
			return true
		}
		return false
	}
	layerSlots := s.layers.slots
	nLayers := len(s.resolvedLayers)
	if int(sl.layer) >= nLayers || !layerSlots[sl.layer].alive {
		if sl.hasPrevBounds() {
			s.recordDamageRect(sl.layer, sl.prevWorldBounds, scale)
			sl.flags &^= chunkFlagHasPrevBounds
			sl.prevWorldBounds = geom.RectF{}
		}
		if sl.wasVisible() {
			sl.flags &^= chunkFlagWasVisible
			visibilityChanged = true
		}
		if !fullScan && int(idx) < len(s.visListIdx) && s.visListIdx[idx] != 0 {
			s.removeVisChunk(idx)
			visibilityChanged = true
		}
		return visibilityChanged
	}

	layer := s.resolvedLayers[sl.layer]
	var worldBounds geom.RectF
	var hasBounds bool
	var chunkVisible bool

	if !fullVisRebuild && !sl.isDirty() && (!layersResolved || !s.layerDirty[sl.layer]) {
		// Fast path: reuse cached worldBounds & visibility when neither chunk nor layer changed.
		worldBounds = sl.prevWorldBounds
		hasBounds = sl.hasPrevBounds()
		chunkVisible = sl.wasVisible()
		if hasBounds && s.chunkHasDirtyParamOrBrush(sl, dirtyParamMask, hasAnyDirtyParam, hasAnyDirtyBrush) {
			s.recordDamageRect(sl.layer, worldBounds, scale)
		}
	} else {
		visible := layer.Visible() && layer.Opacity > 0
		is3D := layer.IsTransform3D()
		var t3d Transform3DGPU
		if is3D {
			idx3d := int(layer.Transform[0])
			if idx3d >= 0 && idx3d < len(s.transforms3D) {
				t3d = s.transforms3D[idx3d]
				if layer.BackfaceCull() && t3d.Meta[0] <= 0 {
					visible = false
				}
			} else {
				visible = false
			}
		}
		clipOK := layer.ClipTier() == ClipNone || (layer.ClipBounds[2] > 0 && layer.ClipBounds[3] > 0)
		hasBounds = visible && clipOK && sl.localBounds.W > 0 && sl.localBounds.H > 0
		chunkInView := false
		if hasBounds {
			var rawWorld geom.RectF
			if is3D {
				rawWorld, hasBounds = ProjectRect(t3d.M, sl.localBounds)
			} else {
				rawWorld = TransformRect(layer.Transform, sl.localBounds)
			}
			worldBounds = rawWorld
			chunkInView = hasBounds
			var vpRect geom.RectF
			var hasVP bool
			if int(sl.layer) < len(s.slab.layerChunks) && len(s.slab.layerChunks[sl.layer]) >= spatialGridMinChunks {
				vpRect, hasVP = s.viewportCullRect(scale)
			}
			if hasBounds && layer.ClipTier() != ClipNone {
				clipRect := arrToRect(layer.ClipBounds)
				worldBounds = intersectRectF(rawWorld, clipRect)
				if hasVP {
					worldBounds = intersectRectF(worldBounds, vpRect)
				}
				hasBounds = worldBounds.W > 0 && worldBounds.H > 0
				if !hasBounds {
					cullBase := clipRect
					if hasVP {
						cullBase = intersectRectF(clipRect, vpRect)
					}
					cullRect := s.layerCullClipRect(sl.layer, layer, scale, cullBase)
					if cullRect != cullBase {
						cullWorld := intersectRectF(rawWorld, cullRect)
						chunkInView = cullWorld.W > 0 && cullWorld.H > 0
					} else {
						chunkInView = false
					}
				}
			} else if hasBounds && hasVP {
				worldBounds = intersectRectF(rawWorld, vpRect)
				hasBounds = worldBounds.W > 0 && worldBounds.H > 0
				chunkInView = hasBounds
			}
		}
		chunkVisible = visible && clipOK && sl.count > 0 && (chunkInView || sl.localBounds.W <= 0 || sl.localBounds.H <= 0)

		paramHit := s.chunkHasDirtyParamOrBrush(sl, dirtyParamMask, hasAnyDirtyParam, hasAnyDirtyBrush)
		if sl.isDirty() || (layersResolved && s.layerDirty[sl.layer]) || paramHit {
			if sl.hasPrevBounds() {
				s.recordDamageRect(sl.layer, sl.prevWorldBounds, scale)
			}
			if hasBounds {
				s.recordDamageRect(sl.layer, worldBounds, scale)
			}
		}

		sl.prevWorldBounds = worldBounds
		if hasBounds {
			sl.flags |= chunkFlagHasPrevBounds
		} else {
			sl.flags &^= chunkFlagHasPrevBounds
		}
		if chunkVisible != sl.wasVisible() {
			if chunkVisible {
				sl.flags |= chunkFlagWasVisible
			} else {
				sl.flags &^= chunkFlagWasVisible
			}
			visibilityChanged = true
		}
	}

	if fullScan {
		if chunkVisible {
			s.addVisChunk(idx, sl.layer)
		}
	} else {
		if chunkVisible {
			if s.visListIdx[idx] == 0 || s.visLayer[idx] != sl.layer {
				s.addVisChunk(idx, sl.layer)
				visibilityChanged = true
			}
		} else if s.visListIdx[idx] != 0 {
			s.removeVisChunk(idx)
			visibilityChanged = true
		}
	}

	if chunkVisible {
		if appendOrder {
			s.chunkOrder = append(s.chunkOrder, idx)
		}
		if hasPromoted && hasBounds && layerSlots[sl.layer].desc.Flags&LayerPromoted != 0 {
			s.layerChunks[sl.layer] = unionRectF(s.layerChunks[sl.layer], worldBounds)
		}
	}
	return visibilityChanged
}

func (s *Scene) visitLayerPrevVisible(lid LayerID, scale float32, dirtyParamMask [2]uint64, hasAnyDirtyParam, hasAnyDirtyBrush bool) (visibilityChanged bool) {
	if int(lid) >= len(s.layerVis) {
		return false
	}
	slots := s.slab.slots
	vis := s.layerVis[lid]
	// Iterate backwards so swap-remove from layerVis during processChunkSlot never skips unprocessed elements.
	for i := len(vis) - 1; i >= 0; i-- {
		idx := vis[i]
		if s.markChunkVisited(idx) {
			if s.processChunkSlot(idx, &slots[idx], scale, dirtyParamMask, hasAnyDirtyParam, hasAnyDirtyBrush, false, false, true, false, false) {
				visibilityChanged = true
			}
		}
	}
	return visibilityChanged
}

func (s *Scene) processDirtyLayerChunks(lid LayerID, scale float32, dirtyParamMask [2]uint64, hasAnyDirtyParam, hasAnyDirtyBrush bool) (visibilityChanged bool) {
	if int(lid) >= len(s.slab.layerChunks) {
		return false
	}
	chunks := s.slab.layerChunks[lid]
	if len(chunks) == 0 {
		return false
	}
	slots := s.slab.slots
	if len(chunks) < spatialGridMinChunks {
		for _, idx := range chunks {
			if s.markChunkVisited(idx) {
				if s.processChunkSlot(idx, &slots[idx], scale, dirtyParamMask, hasAnyDirtyParam, hasAnyDirtyBrush, false, false, true, false, false) {
					visibilityChanged = true
				}
			}
		}
		return visibilityChanged
	}

	layer := s.resolvedLayers[lid]
	clipOK := layer.ClipTier() == ClipNone || (layer.ClipBounds[2] > 0 && layer.ClipBounds[3] > 0)
	if !layer.Visible() || layer.Opacity <= 0 || !clipOK {
		return s.visitLayerPrevVisible(lid, scale, dirtyParamMask, hasAnyDirtyParam, hasAnyDirtyBrush)
	}

	vpRect, hasVP := s.viewportCullRect(scale)
	t := layer.Transform
	if (layer.ClipTier() != ClipNone || hasVP) && !layer.IsTransform3D() && IsAxisAligned(t) && t[0] > 1e-6 && t[3] > 1e-6 {
		s.ensureLayerGrids(len(s.resolvedLayers))
		grid := &s.layerGrids[lid]
		grid.ensureBuilt(s.slab, lid)

		if s.visitLayerPrevVisible(lid, scale, dirtyParamMask, hasAnyDirtyParam, hasAnyDirtyBrush) {
			visibilityChanged = true
		}
		for _, idx := range grid.unbounded {
			if s.markChunkVisited(idx) {
				if s.processChunkSlot(idx, &slots[idx], scale, dirtyParamMask, hasAnyDirtyParam, hasAnyDirtyBrush, false, false, true, false, false) {
					visibilityChanged = true
				}
			}
		}
		if grid.cols == 0 || grid.rows == 0 {
			return visibilityChanged
		}

		queryRect := vpRect
		if layer.ClipTier() != ClipNone {
			queryRect = arrToRect(layer.ClipBounds)
			if hasVP {
				queryRect = intersectRectF(queryRect, vpRect)
			}
			queryRect = s.layerCullClipRect(lid, layer, scale, queryRect)
		}
		if queryRect.W <= 0 || queryRect.H <= 0 {
			return visibilityChanged
		}
		invSx := 1.0 / float64(t[0])
		invSy := 1.0 / float64(t[3])
		localMinX := (queryRect.X - float64(t[4])) * invSx
		localMinY := (queryRect.Y - float64(t[5])) * invSy
		localMaxX := (queryRect.X + queryRect.W - float64(t[4])) * invSx
		localMaxY := (queryRect.Y + queryRect.H - float64(t[5])) * invSy
		epsX := 1e-4 * max(1.0, max(math.Abs(localMinX), math.Abs(localMaxX)))
		epsY := 1e-4 * max(1.0, max(math.Abs(localMinY), math.Abs(localMaxY)))
		localMinX -= epsX
		localMinY -= epsY
		localMaxX += epsX
		localMaxY += epsY

		if localMaxX >= grid.minX && localMinX <= grid.maxX && localMaxY >= grid.minY && localMinY <= grid.maxY {
			cx0, cx1, cy0, cy1 := grid.cellSpan(localMinX, localMinY, localMaxX, localMaxY)
			for cy := cy0; cy <= cy1; cy++ {
				rowOff := cy * grid.cols
				for cx := cx0; cx <= cx1; cx++ {
					cell := rowOff + cx
					start := grid.cellOffsets[cell]
					end := grid.cellOffsets[cell+1]
					for _, idx := range grid.entries[start:end] {
						if s.markChunkVisited(idx) {
							if s.processChunkSlot(idx, &slots[idx], scale, dirtyParamMask, hasAnyDirtyParam, hasAnyDirtyBrush, false, false, true, false, false) {
								visibilityChanged = true
							}
						}
					}
				}
			}
		}
		return visibilityChanged
	}

	for _, idx := range chunks {
		if s.markChunkVisited(idx) {
			if s.processChunkSlot(idx, &slots[idx], scale, dirtyParamMask, hasAnyDirtyParam, hasAnyDirtyBrush, false, false, true, false, false) {
				visibilityChanged = true
			}
		}
	}
	return visibilityChanged
}

func (s *Scene) gatherChunkDamageAndOrder(scale float32, dirtyParamMask [2]uint64, fullVisRebuild, orderDirty, layersResolved bool) (visibilityChanged bool) {
	slots := s.slab.slots
	hasAnyDirtyParam := (dirtyParamMask[0] | dirtyParamMask[1]) != 0
	hasAnyDirtyBrush := s.brushes.HasDirty()
	hasPromoted := s.layers.HasPromoted()
	fullScan := fullVisRebuild || s.slab.dirtyAll || hasPromoted || len(slots) < len(s.visListIdx)
	rebuildOrder := fullVisRebuild || orderDirty

	if !fullScan {
		nLayers := len(s.resolvedLayers)
		s.ensureLayerVis(nLayers)
		s.ensureVisArrays(len(slots))
		s.beginChunkVisit(len(slots))
		for _, idx := range s.slab.dirtyInline[:s.slab.dirtyCount] {
			if int(idx) < len(slots) && s.markChunkVisited(idx) {
				if s.processChunkSlot(idx, &slots[idx], scale, dirtyParamMask, hasAnyDirtyParam, hasAnyDirtyBrush, false, false, layersResolved, false, false) {
					visibilityChanged = true
				}
			}
		}
		if layersResolved {
			for _, lid := range s.layerOrder {
				if !s.layerDirty[lid] {
					continue
				}
				if s.processDirtyLayerChunks(lid, scale, dirtyParamMask, hasAnyDirtyParam, hasAnyDirtyBrush) {
					visibilityChanged = true
				}
			}
		}
		if hasAnyDirtyParam {
			for _, idx := range s.slab.paramChunks {
				if s.isChunkVisited(idx) {
					continue
				}
				sl := &slots[idx]
				if !sl.isAlive() {
					continue
				}
				if sl.hasPrevBounds() && s.chunkHasDirtyParamOrBrush(sl, dirtyParamMask, true, false) {
					s.recordDamageRect(sl.layer, sl.prevWorldBounds, scale)
					s.markChunkVisited(idx)
				}
			}
		}
		if hasAnyDirtyBrush {
			for _, idx := range s.slab.brushChunks {
				if s.isChunkVisited(idx) {
					continue
				}
				sl := &slots[idx]
				if !sl.isAlive() {
					continue
				}
				if sl.hasPrevBounds() && s.chunkHasDirtyParamOrBrush(sl, [2]uint64{}, false, true) {
					s.recordDamageRect(sl.layer, sl.prevWorldBounds, scale)
					s.markChunkVisited(idx)
				}
			}
		}
	} else {
		if rebuildOrder {
			s.chunkOrder = s.chunkOrder[:0]
		}
		nLayers := len(s.resolvedLayers)
		s.ensureLayerVis(nLayers)
		for i := range nLayers {
			s.layerVis[i] = s.layerVis[i][:0]
		}
		s.visListIdx = growClearSlice(s.visListIdx, len(slots))
		s.visLayer = growClearSlice(s.visLayer, len(slots))
		for idx := range slots {
			if s.processChunkSlot(uint32(idx), &slots[idx], scale, dirtyParamMask, hasAnyDirtyParam, hasAnyDirtyBrush, fullVisRebuild, rebuildOrder, layersResolved, hasPromoted, true) {
				visibilityChanged = true
			}
		}
	}

	if !(fullScan && rebuildOrder) && (orderDirty || visibilityChanged) {
		s.chunkOrder = s.chunkOrder[:0]
		for _, lid := range s.layerOrder {
			if int(lid) < len(s.layerVis) {
				s.chunkOrder = append(s.chunkOrder, s.layerVis[lid]...)
			}
		}
	}
	return visibilityChanged
}

func (s *Scene) sortChunkOrder() {
	if len(s.chunkOrder) <= 1 {
		return
	}
	slots := s.slab.slots
	layerZ := s.layerZ
	slices.SortFunc(s.chunkOrder, func(a, b uint32) int {
		sa := &slots[a]
		sb := &slots[b]
		if za, zb := layerZ[sa.layer], layerZ[sb.layer]; za != zb {
			return cmp.Compare(za, zb)
		}
		if sa.zOrder != sb.zOrder {
			return cmp.Compare(sa.zOrder, sb.zOrder)
		}
		if sa.allocSeq != sb.allocSeq {
			return cmp.Compare(sa.allocSeq, sb.allocSeq)
		}
		return cmp.Compare(a, b)
	})
}

func (s *Scene) collectBlurRegions(scale float32) {
	s.blurRegions = s.blurRegions[:0]
	if s.slab.blurChunkCount == 0 {
		return
	}
	effScale := scale
	if effScale <= 0 {
		effScale = 1
	}
	slots := s.slab.slots
	prims := s.slab.prims
	for _, idx := range s.chunkOrder {
		sl := &slots[idx]
		if !sl.hasBlur() {
			continue
		}
		layer := s.resolvedLayers[sl.layer]
		if !layer.Visible() || layer.Opacity <= 0 {
			continue
		}
		clipTier := layer.ClipTier()
		clipRect := arrToRect(layer.ClipBounds)
		end := sl.start + sl.count
		for i := sl.start; i < end; i++ {
			p := prims[i]
			if p.Kind != PrimBackdropBlur || !(p.Extra[0] > 0) {
				continue
			}
			lb := p.LocalBounds()
			if lb.W <= 0 || lb.H <= 0 {
				continue
			}
			var r geom.RectF
			if layer.IsTransform3D() {
				idx3d := int(layer.Transform[0])
				if idx3d < 0 || idx3d >= len(s.transforms3D) {
					continue
				}
				var ok bool
				r, ok = ProjectRect(s.transforms3D[idx3d].M, lb)
				if !ok {
					continue
				}
			} else {
				r = TransformRect(layer.Transform, lb)
			}
			if clipTier != ClipNone {
				r = intersectRectF(r, clipRect)
			}
			if r.W <= 0 || r.H <= 0 {
				continue
			}
			s.blurRegions = append(s.blurRegions, BlurRegion{
				Bounds: rectFToPixelRect(r, effScale),
				Radius: p.Extra[0] * effScale,
			})
		}
	}
}

func (s *Scene) finalizeDamage(viewport image.Rectangle, rawRects []image.Rectangle, rawFull bool) ([]image.Rectangle, image.Rectangle, bool) {
	if viewport.Empty() {
		return nil, image.Rectangle{}, rawFull
	}
	if rawFull {
		s.fullDamageBuf[0] = viewport
		return s.fullDamageBuf[:1], viewport, true
	}
	out := s.damageOut[:0]
	for _, dr := range rawRects {
		clamped := dr.Intersect(viewport)
		if clamped.Empty() {
			continue
		}
		if clamped == viewport {
			s.damageOut = out[:0]
			s.fullDamageBuf[0] = viewport
			return s.fullDamageBuf[:1], viewport, true
		}
		out = append(out, clamped)
	}
	// Guarantee DamageRects are pairwise disjoint so per-batch backend scissor loops
	// never composite translucent or anti-aliased pixels twice in overlap zones.
	for merged := true; merged && len(out) > 1; {
		merged = false
		for i := 0; i < len(out); i++ {
			for j := i + 1; j < len(out); j++ {
				if out[i].Overlaps(out[j]) {
					out[i] = out[i].Union(out[j])
					last := len(out) - 1
					if j != last {
						out[j] = out[last]
					}
					out = out[:last]
					merged = true
					break
				}
			}
			if merged {
				break
			}
		}
	}
	var union image.Rectangle
	areaSum := 0
	for _, r := range out {
		areaSum += rectArea(r)
		if union.Empty() {
			union = r
		} else {
			union = union.Union(r)
		}
	}
	vpArea := rectArea(viewport)
	if (len(out) == 1 && out[0] == viewport) || (vpArea > 0 && areaSum*4 >= vpArea*3) {
		s.damageOut = out[:0]
		s.fullDamageBuf[0] = viewport
		return s.fullDamageBuf[:1], viewport, true
	}
	s.damageOut = out
	return out, union, false
}

func rectToArr(r geom.RectF) [4]float32 {
	if r.W <= 0 || r.H <= 0 {
		return [4]float32{}
	}
	return [4]float32{float32(r.X), float32(r.Y), float32(r.W), float32(r.H)}
}

func arrToRect(a [4]float32) geom.RectF {
	return geom.RectF{X: float64(a[0]), Y: float64(a[1]), W: float64(a[2]), H: float64(a[3])}
}

func intersectRectF(a, b geom.RectF) geom.RectF {
	if a.W <= 0 || a.H <= 0 || b.W <= 0 || b.H <= 0 {
		return geom.RectF{}
	}
	x0 := max(a.X, b.X)
	y0 := max(a.Y, b.Y)
	x1 := min(a.X+a.W, b.X+b.W)
	y1 := min(a.Y+a.H, b.Y+b.H)
	if x1 <= x0 || y1 <= y0 {
		return geom.RectF{}
	}
	return geom.RectF{X: x0, Y: y0, W: x1 - x0, H: y1 - y0}
}

func rectContains(outer, inner geom.RectF) bool {
	if inner.W <= 0 || inner.H <= 0 {
		return true
	}
	if outer.W <= 0 || outer.H <= 0 {
		return false
	}
	return outer.X <= inner.X && outer.Y <= inner.Y &&
		outer.X+outer.W >= inner.X+inner.W && outer.Y+outer.H >= inner.Y+inner.H
}

func rectFToPixelRect(r geom.RectF, scale float32) image.Rectangle {
	if r.W <= 0 || r.H <= 0 {
		return image.Rectangle{}
	}
	s := float64(scale)
	if s <= 0 {
		s = 1
	}
	return image.Rect(
		int(math.Floor(r.X*s)),
		int(math.Floor(r.Y*s)),
		int(math.Ceil((r.X+r.W)*s)),
		int(math.Ceil((r.Y+r.H)*s)),
	)
}
