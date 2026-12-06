package scene

import (
	"github.com/ekesti/etch/gfx/atlas"
	"github.com/ekesti/etch/gfx/geom"
)

func normalizeBatchKey(p Primitive, is3D bool) (sh ShaderClass, ak AtlasKind, ap atlas.PageID) {
	sh = p.ShaderClass()
	if sh == ShaderSDF && is3D {
		sh = ShaderSDFRich
	}
	switch sh {
	case ShaderGlyphMask, ShaderGlyphColor, ShaderGlyphSubpixel:
		return sh, p.AtlasKind, atlas.PageID(p.AuxID)
	case ShaderClipMask:
		return sh, AtlasShape, atlas.PageID(p.AuxID)
	case ShaderImage:
		return sh, p.AtlasKind, atlas.PageID(p.AuxID)
	case ShaderCustom:
		return sh, p.AtlasKind, atlas.PageID(p.AuxID)
	default:
		// ShaderSDF and ShaderBackdropBlur sample no external texture/atlas page.
		return sh, 0, 0
	}
}

func (s *Scene) appendBatchBounded(minBatchIdx int, layer LayerID, clip ClipTier, flags uint8, bounds geom.RectF, start, count uint32, sh ShaderClass, ak AtlasKind, ap atlas.PageID) {
	switch clip {
	case ClipStencil:
		s.planFlags |= PlanHasStencil
	case ClipA8Mask:
		s.planFlags |= PlanHasClipMask
	}
	switch sh {
	case ShaderBackdropBlur:
		s.planFlags |= PlanHasBlur
	case ShaderImage:
		s.planFlags |= PlanHasImages
	case ShaderClipMask:
		s.planFlags |= PlanHasClipMask
	case ShaderGlyphSubpixel:
		s.planFlags |= PlanHasSubpixel
	case ShaderCurve:
		s.planFlags |= PlanHasCurves
	case ShaderCustom:
		s.planFlags |= PlanHasCustom
	}

	baseFlags := flags &^ BatchFlagUnbounded
	if n := len(s.batches); n > minBatchIdx && sh != ShaderBackdropBlur && sh != ShaderCustom {
		prev := &s.batches[n-1]
		canMergeLayers := prev.LayerID == layer ||
			(clip == ClipNone && baseFlags == 0 && !s.isLayerTileEligible(prev.LayerID) && !s.isLayerTileEligible(layer))
		if prev.Range.Start+prev.Range.Count == start &&
			prev.Shader == sh &&
			prev.Clip == clip &&
			prev.AtlasKind == ak &&
			prev.AtlasPage == ap &&
			(prev.Flags&^BatchFlagUnbounded) == baseFlags &&
			canMergeLayers {
			prev.Range.Count += count
			if prev.LayerID == layer && prev.Flags&BatchFlagUnbounded == 0 && flags&BatchFlagUnbounded == 0 {
				s.batchBounds[n-1] = unionRectF(s.batchBounds[n-1], bounds)
			} else {
				prev.Flags |= BatchFlagUnbounded
				s.batchBounds[n-1] = geom.RectF{}
			}
			return
		}
	}
	s.batches = append(s.batches, DrawBatch{
		Range:     SlabRange{Start: start, Count: count},
		LayerID:   layer,
		AtlasPage: ap,
		Shader:    sh,
		Clip:      clip,
		AtlasKind: ak,
		Flags:     flags,
	})
	s.batchBounds = append(s.batchBounds, bounds)
}

func (s *Scene) emitChunkBatches(sl *chunkSlot, minBatchIdx int) {
	if sl.count == 0 {
		return
	}
	layer := s.resolvedLayers[sl.layer]
	clip := layer.ClipTier()
	if clip != ClipNone && (layer.ClipBounds[2] <= 0 || layer.ClipBounds[3] <= 0) {
		return
	}
	var bflags uint8
	if layer.IsTransform3D() {
		bflags |= BatchFlag3D
	}
	if sl.hasGradient() {
		s.planFlags |= PlanHasGradients
	}
	if layer.HasClipChain() {
		s.planFlags |= PlanHasClipChains
		if s.planFlags&PlanHasClipMask == 0 {
			idx := layer.ClipAux
			for step := 0; step < 8 && idx != ClipNodeNone && int(idx) < len(s.clips); step++ {
				cn := s.clips[idx]
				if ClipTier(cn.Tier) == ClipA8Mask {
					s.planFlags |= PlanHasClipMask
					break
				}
				idx = cn.ParentIndex
			}
		}
	}
	prims := s.slab.prims
	is3D := bflags&BatchFlag3D != 0
	runStart := sl.start
	runShader, runKind, runPage := normalizeBatchKey(prims[runStart], is3D)
	end := sl.start + sl.count
	for i := runStart + 1; i < end; i++ {
		sh, ak, ap := normalizeBatchKey(prims[i], is3D)
		if sh == ShaderBackdropBlur || runShader == ShaderBackdropBlur ||
			sh == ShaderCustom || runShader == ShaderCustom ||
			sh != runShader || ak != runKind || ap != runPage {
			s.appendBatchBounded(minBatchIdx, sl.layer, clip, bflags, sl.localBounds, runStart, i-runStart, runShader, runKind, runPage)
			runStart = i
			runShader = sh
			runKind = ak
			runPage = ap
		}
	}
	s.appendBatchBounded(minBatchIdx, sl.layer, clip, bflags, sl.localBounds, runStart, end-runStart, runShader, runKind, runPage)
}

func (s *Scene) emitBatches() {
	s.batches = s.batches[:0]
	s.batchBounds = s.batchBounds[:0]
	s.planFlags = 0
	slots := s.slab.slots
	for _, idx := range s.chunkOrder {
		s.emitChunkBatches(&slots[idx], 0)
	}
}

func (s *Scene) emitCompositorLayers() {
	s.compLayers = s.compLayers[:0]
	slots := s.layers.slots
	for _, id := range s.layerOrder {
		gpu := s.resolvedLayers[id]
		if !gpu.Visible() || gpu.Opacity <= 0 {
			continue
		}
		desc := slots[id].desc
		if desc.Flags&LayerPromoted == 0 {
			continue
		}
		var rect geom.RectF
		switch {
		case desc.CompositorBounds.W > 0 && desc.CompositorBounds.H > 0:
			rect = TransformRect(gpu.Transform, desc.CompositorBounds)
		case desc.ClipBounds.W > 0 && desc.ClipBounds.H > 0:
			rect = TransformRect(gpu.Transform, desc.ClipBounds)
		default:
			rect = s.layerChunks[id]
		}
		flags := desc.CompositorFlags
		var clipRect geom.RectF
		if gpu.ClipTier() != ClipNone && gpu.ClipBounds[2] > 0 && gpu.ClipBounds[3] > 0 {
			flags |= CompositorFlagClipped
			clipRect = arrToRect(gpu.ClipBounds)
		}
		clipRadius := max(gpu.ClipRadii[0], gpu.ClipRadii[1], gpu.ClipRadii[2], gpu.ClipRadii[3])
		if clipRadius > 0 {
			flags |= CompositorFlagRounded
		}
		s.compLayers = append(s.compLayers, CompositorLayer{
			ID:         uint32(id),
			Kind:       desc.CompositorKind,
			Flags:      flags,
			ZOrder:     s.layerZ[id],
			Opacity:    gpu.Opacity,
			ClipRadius: clipRadius,
			Material:   desc.CompositorMaterial,
			Handle:     desc.CompositorHandle,
			Rect:       rect,
			Clip:       clipRect,
		})
	}
}
