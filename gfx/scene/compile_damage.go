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

func (s *Scene) processChunkSlot(idx uint32, sl *chunkSlot, scale float32, dirtyParamMask [2]uint64, hasAnyDirtyParam, hasAnyDirtyBrush, rebuildOrder, layersResolved, hasPromoted bool) (visibilityChanged bool) {
	if !sl.isAlive() {
		return false
	}
	layerSlots := s.layers.slots
	nLayers := len(s.resolvedLayers)
	if int(sl.layer) >= nLayers || !layerSlots[sl.layer].alive {
		if sl.hasPrevBounds() {
			s.damage.AddRect(sl.prevWorldBounds, scale)
			sl.flags &^= chunkFlagHasPrevBounds
			sl.prevWorldBounds = geom.RectF{}
		}
		if sl.wasVisible() {
			sl.flags &^= chunkFlagWasVisible
			visibilityChanged = true
		}
		return visibilityChanged
	}

	layer := s.resolvedLayers[sl.layer]
	var worldBounds geom.RectF
	var hasBounds bool
	var chunkVisible bool

	if !rebuildOrder && !sl.isDirty() && (!layersResolved || !s.layerDirty[sl.layer]) {
		// Fast path: reuse cached worldBounds & visibility when neither chunk nor layer changed.
		worldBounds = sl.prevWorldBounds
		hasBounds = sl.hasPrevBounds()
		chunkVisible = sl.wasVisible()
		if hasBounds && s.chunkHasDirtyParamOrBrush(sl, dirtyParamMask, hasAnyDirtyParam, hasAnyDirtyBrush) {
			s.damage.AddRect(worldBounds, scale)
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
		if hasBounds {
			if is3D {
				worldBounds, hasBounds = ProjectRect(t3d.M, sl.localBounds)
			} else {
				worldBounds = TransformRect(layer.Transform, sl.localBounds)
			}
			if hasBounds && layer.ClipTier() != ClipNone {
				clipRect := arrToRect(layer.ClipBounds)
				worldBounds = intersectRectF(worldBounds, clipRect)
				hasBounds = worldBounds.W > 0 && worldBounds.H > 0
			}
		}
		chunkVisible = visible && clipOK && sl.count > 0 && (hasBounds || sl.localBounds.W <= 0 || sl.localBounds.H <= 0)

		paramHit := s.chunkHasDirtyParamOrBrush(sl, dirtyParamMask, hasAnyDirtyParam, hasAnyDirtyBrush)
		if sl.isDirty() || (layersResolved && s.layerDirty[sl.layer]) || paramHit {
			if sl.hasPrevBounds() {
				s.damage.AddRect(sl.prevWorldBounds, scale)
			}
			if hasBounds {
				s.damage.AddRect(worldBounds, scale)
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

	if chunkVisible {
		if rebuildOrder {
			s.chunkOrder = append(s.chunkOrder, idx)
		}
		if hasPromoted && hasBounds && layerSlots[sl.layer].desc.Flags&LayerPromoted != 0 {
			s.layerChunks[sl.layer] = unionRectF(s.layerChunks[sl.layer], worldBounds)
		}
	}
	return visibilityChanged
}

func (s *Scene) gatherChunkDamageAndOrder(scale float32, dirtyParamMask [2]uint64, rebuildOrder, layersResolved bool) (visibilityChanged bool) {
	if rebuildOrder {
		s.chunkOrder = s.chunkOrder[:0]
	}
	slots := s.slab.slots
	hasAnyDirtyParam := (dirtyParamMask[0] | dirtyParamMask[1]) != 0
	hasAnyDirtyBrush := s.brushes.HasDirty()
	hasPromoted := s.layers.HasPromoted()

	if !rebuildOrder && !layersResolved && !s.slab.dirtyAll && !hasPromoted && !s.prevHasPasses && !s.hasPasses {
		for _, idx := range s.slab.dirtyInline[:s.slab.dirtyCount] {
			if int(idx) < len(slots) {
				if s.processChunkSlot(idx, &slots[idx], scale, dirtyParamMask, hasAnyDirtyParam, hasAnyDirtyBrush, false, false, false) {
					visibilityChanged = true
				}
			}
		}
		if hasAnyDirtyParam {
			for _, idx := range s.slab.paramChunks {
				sl := &slots[idx]
				if !sl.isAlive() || sl.isDirty() {
					continue
				}
				if sl.hasPrevBounds() && s.chunkHasDirtyParamOrBrush(sl, dirtyParamMask, true, false) {
					s.damage.AddRect(sl.prevWorldBounds, scale)
				}
			}
		}
		if hasAnyDirtyBrush {
			for _, idx := range s.slab.brushChunks {
				sl := &slots[idx]
				if !sl.isAlive() || sl.isDirty() {
					continue
				}
				if sl.hasPrevBounds() &&
					(!hasAnyDirtyParam || !s.chunkHasDirtyParamOrBrush(sl, dirtyParamMask, true, false)) &&
					s.chunkHasDirtyParamOrBrush(sl, [2]uint64{}, false, true) {
					s.damage.AddRect(sl.prevWorldBounds, scale)
				}
			}
		}
	} else {
		for idx := range slots {
			if s.processChunkSlot(uint32(idx), &slots[idx], scale, dirtyParamMask, hasAnyDirtyParam, hasAnyDirtyBrush, rebuildOrder, layersResolved, hasPromoted) {
				visibilityChanged = true
			}
		}
	}

	if !rebuildOrder && visibilityChanged {
		s.chunkOrder = s.chunkOrder[:0]
		for idx := range slots {
			sl := &slots[idx]
			if sl.isAlive() && sl.wasVisible() {
				s.chunkOrder = append(s.chunkOrder, uint32(idx))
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
