package scene

import (
	"math"

	"github.com/ekesti/etch/gfx/geom"
)

const tileCacheMinPrims = 48

// CachedLayer identifies a retained root-pass layer whose stable content can be
// backed by automatic 512x512 GPU picture tiles.
type CachedLayer struct {
	LayerID     LayerID
	ContentHash uint64
	LocalBounds geom.RectF
	BatchStart  uint32
	BatchCount  uint32
}

func (s *Scene) isLayerTileEligible(id LayerID) bool {
	return int(id) < len(s.layerTileEligible) && s.layerTileEligible[id]
}

func (s *Scene) tileCacheOutLayers() []CachedLayer {
	if s.planFlags&PlanHasTileCache != 0 {
		return s.cachedLayers
	}
	return nil
}

func (s *Scene) clearTileCache(nLayers int) {
	s.planFlags &^= PlanHasTileCache
	s.cachedLayers = s.cachedLayers[:0]
	s.hasTileCandidates = false
	if nLayers > 0 {
		s.layerTileEligible = growClearSlice(s.layerTileEligible, nLayers)
		s.layerStableCount = growClearSlice(s.layerStableCount, nLayers)
		s.prevContentHash = growClearSlice(s.prevContentHash, nLayers)
	}
}

func (s *Scene) prepareTileCacheLayers(nLayers int, dirtyParamMask [2]uint64, stopsDirty bool) {
	s.planFlags &^= PlanHasTileCache
	s.cachedLayers = s.cachedLayers[:0]
	s.hasTileCandidates = false

	if nLayers <= 0 {
		return
	}
	s.layerPrimCount = growClearSlice(s.layerPrimCount, nLayers)
	s.layerTileEligible = growClearSlice(s.layerTileEligible, nLayers)
	s.layerLocalBounds = growClearSlice(s.layerLocalBounds, nLayers)
	s.layerContentEpoch = growSlice(s.layerContentEpoch, nLayers)
	s.layerContentHash = growSlice(s.layerContentHash, nLayers)
	s.prevContentHash = growSlice(s.prevContentHash, nLayers)
	s.layerStableCount = growSlice(s.layerStableCount, nLayers)

	if s.hasPasses || s.planFlags&(PlanHasBlur|PlanHasTransform3D) != 0 || len(s.chunkOrder) == 0 {
		clear(s.layerStableCount[:nLayers])
		clear(s.prevContentHash[:nLayers])
		return
	}

	const (
		fnvOffset = uint64(14695981039346656037)
		fnvPrime  = uint64(1099511628211)
	)
	for i := range nLayers {
		s.layerContentHash[i] = fnvOffset
	}

	hasAnyDirtyParam := (dirtyParamMask[0] | dirtyParamMask[1]) != 0
	hasAnyDirtyBrush := s.brushes.HasDirty()
	slots := s.slab.slots

	for _, chunkIdx := range s.chunkOrder {
		if int(chunkIdx) >= len(slots) {
			continue
		}
		sl := &slots[chunkIdx]
		lid := sl.layer
		if !sl.isAlive() || int(lid) >= nLayers || sl.count == 0 {
			continue
		}
		s.layerPrimCount[lid] += sl.count
		s.layerLocalBounds[lid] = unionRectF(s.layerLocalBounds[lid], sl.localBounds)
		if sl.isDirty() ||
			((hasAnyDirtyParam || hasAnyDirtyBrush) && s.chunkHasDirtyParamOrBrush(sl, dirtyParamMask, hasAnyDirtyParam, hasAnyDirtyBrush)) ||
			(stopsDirty && sl.hasGradient()) {
			s.layerContentEpoch[lid]++
		}
		h := s.layerContentHash[lid]
		h ^= uint64(chunkIdx) | (uint64(sl.gen) << 32)
		h *= fnvPrime
		h ^= sl.allocSeq
		h *= fnvPrime
		h ^= uint64(sl.start) | (uint64(sl.count) << 32)
		h *= fnvPrime
		s.layerContentHash[lid] = h
	}

	for i := range nLayers {
		pc := s.layerPrimCount[i]
		lb := s.layerLocalBounds[i]
		if pc < tileCacheMinPrims || lb.W <= 0 || lb.H <= 0 {
			s.layerStableCount[i] = 0
			s.prevContentHash[i] = 0
			continue
		}
		l := s.resolvedLayers[i]
		if !l.Visible() || l.Opacity <= 0 || l.IsTransform3D() || l.HasClipChain() {
			s.layerStableCount[i] = 0
			s.prevContentHash[i] = 0
			continue
		}
		tier := l.ClipTier()
		if tier != ClipNone && tier != ClipScissor {
			s.layerStableCount[i] = 0
			s.prevContentHash[i] = 0
			continue
		}
		sx, sy := l.Transform[0], l.Transform[3]
		if l.Transform[1] != 0 || l.Transform[2] != 0 || sx <= 0 || math.Abs(float64(sx-sy)) >= 1e-6 {
			s.layerStableCount[i] = 0
			s.prevContentHash[i] = 0
			continue
		}

		h := s.layerContentHash[i]
		h ^= uint64(s.layerContentEpoch[i]) | (uint64(tier) << 32) | (uint64(pc) << 40)
		h *= fnvPrime
		h ^= uint64(math.Float32bits(l.Opacity)) | (uint64(math.Float32bits(sx)) << 32)
		h *= fnvPrime
		s.layerContentHash[i] = h

		s.layerTileEligible[i] = true
		s.hasTileCandidates = true
		if h == s.prevContentHash[i] && s.layerStableCount[i] > 0 {
			if s.layerStableCount[i] < 1000 {
				s.layerStableCount[i]++
			}
		} else {
			s.layerStableCount[i] = 1
		}
		s.prevContentHash[i] = h
	}
}

func (s *Scene) finalizeTileCache(nLayers int) {
	s.planFlags &^= PlanHasTileCache
	s.cachedLayers = s.cachedLayers[:0]
	if nLayers <= 0 || !s.hasTileCandidates || s.hasPasses || s.planFlags&(PlanHasBlur|PlanHasTransform3D) != 0 {
		return
	}

	s.tileLayerSpanStart = growFillSlice(s.tileLayerSpanStart, nLayers, -1)
	s.tileLayerSpanCount = growClearSlice(s.tileLayerSpanCount, nLayers)
	s.tileLayerDisqual = growClearSlice(s.tileLayerDisqual, nLayers)

	var prevLayer LayerID
	hasPrev := false
	for i := range s.batches {
		b := s.batches[i]
		lid := b.LayerID
		if int(lid) >= nLayers {
			continue
		}
		if b.Shader == ShaderBackdropBlur || b.Shader == ShaderClipMask ||
			b.Shader == ShaderGlyphSubpixel || b.Flags&BatchFlag3D != 0 {
			s.tileLayerDisqual[lid] = true
		}
		if hasPrev && lid != prevLayer && s.tileLayerSpanStart[lid] >= 0 {
			s.tileLayerDisqual[lid] = true
		}
		if s.tileLayerSpanStart[lid] < 0 {
			s.tileLayerSpanStart[lid] = int32(i)
		}
		s.tileLayerSpanCount[lid]++
		prevLayer = lid
		hasPrev = true
	}

	for _, lid := range s.layerOrder {
		if int(lid) >= nLayers {
			continue
		}
		if !s.layerTileEligible[lid] || s.tileLayerDisqual[lid] || s.layerStableCount[lid] < 2 {
			continue
		}
		start := s.tileLayerSpanStart[lid]
		cnt := s.tileLayerSpanCount[lid]
		if start < 0 || cnt == 0 {
			continue
		}
		if s.planFlags&PlanHasIndirect != 0 && cnt > 256 {
			continue
		}
		s.cachedLayers = append(s.cachedLayers, CachedLayer{
			LayerID:     lid,
			ContentHash: s.layerContentHash[lid],
			LocalBounds: s.layerLocalBounds[lid],
			BatchStart:  uint32(start),
			BatchCount:  cnt,
		})
	}
	if len(s.cachedLayers) > 0 {
		s.planFlags |= PlanHasTileCache
	}
}

func (s *Scene) updateTileCacheNoRebatch(nLayers int, dirtyParamMask [2]uint64, stopsDirty, layersResolved bool) {
	hasDirtySlab := s.slab.Stats().Version != s.prevSlabVer
	hasDirtyParam := (dirtyParamMask[0] | dirtyParamMask[1]) != 0
	hasDirtyBrush := s.brushes.HasDirty()
	if !hasDirtySlab && !hasDirtyParam && !hasDirtyBrush && !stopsDirty && !layersResolved && !s.hasTileCandidates {
		return
	}
	s.prepareTileCacheLayers(nLayers, dirtyParamMask, stopsDirty)
	s.finalizeTileCache(nLayers)
}

func (s *Scene) advanceTileCacheFastPath() {
	nLayers := len(s.resolvedLayers)
	if nLayers <= 0 || !s.hasTileCandidates || s.hasPasses || s.planFlags&(PlanHasBlur|PlanHasTransform3D) != 0 {
		return
	}
	for i := range nLayers {
		if s.layerTileEligible[i] && s.layerStableCount[i] > 0 && s.layerStableCount[i] < 1000 {
			s.layerStableCount[i]++
		}
	}
	s.finalizeTileCache(nLayers)
}
