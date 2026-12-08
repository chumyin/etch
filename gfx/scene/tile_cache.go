package scene

import (
	"math"

	"github.com/ekesti/etch/gfx/geom"
)

const (
	tileCacheMinPrims = 48
	tileCacheSizePx   = 512.0
)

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

// layerCullClipRect snaps a tile-cached ClipScissor layer's clip bounds outward
// to 512px tile boundaries so every chunk intersecting any visible tile is kept
// emitted cleanly across scroll boundaries while screen damage stays exact.
func (s *Scene) layerCullClipRect(lid LayerID, layer LayerGPU, scale float32, clipRect geom.RectF) geom.RectF {
	if !s.isLayerTileEligible(lid) || layer.ClipTier() != ClipScissor ||
		layer.HasClipChain() || layer.IsTransform3D() ||
		!IsAxisAligned(layer.Transform) || layer.Transform[0] <= 0 ||
		math.Abs(float64(layer.Transform[0]-layer.Transform[3])) >= 1e-6 ||
		clipRect.W <= 0 || clipRect.H <= 0 {
		return clipRect
	}
	effScale := float64(scale)
	if effScale <= 0 {
		effScale = 1
	}
	oxPx, oyPx := layer.OriginPx(scale)
	tx, ty := float64(oxPx), float64(oyPx)
	cb0Px := clipRect.X * effScale
	cb1Px := clipRect.Y * effScale
	cb2Px := clipRect.W * effScale
	cb3Px := clipRect.H * effScale

	tileX0 := math.Floor((cb0Px-tx-2.0)/tileCacheSizePx) * tileCacheSizePx
	tileY0 := math.Floor((cb1Px-ty-2.0)/tileCacheSizePx) * tileCacheSizePx
	tileX1 := math.Ceil((cb0Px+cb2Px-tx+2.0)/tileCacheSizePx) * tileCacheSizePx
	tileY1 := math.Ceil((cb1Px+cb3Px-ty+2.0)/tileCacheSizePx) * tileCacheSizePx

	invScale := 1.0 / effScale
	return geom.RectF{
		X: (tx + tileX0) * invScale,
		Y: (ty + tileY0) * invScale,
		W: (tileX1 - tileX0) * invScale,
		H: (tileY1 - tileY0) * invScale,
	}
}

func (s *Scene) tileCacheOutLayers() []CachedLayer {
	if s.planFlags&PlanHasTileCache != 0 {
		return s.cachedLayers
	}
	return nil
}

func (s *Scene) clearTileCache(nLayers int) {
	s.planFlags &^= PlanHasTileCache
	s.tileCachePending = false
	s.cachedLayers = s.cachedLayers[:0]
	s.hasTileCandidates = false
	s.tileCachePending = false
	s.tileCacheHits = 0
	s.tileCacheMisses = 0
	s.tileCacheFrame = 0
	if nLayers > 0 {
		s.layerTileEligible = growClearSlice(s.layerTileEligible, nLayers)
		s.layerStableCount = growClearSlice(s.layerStableCount, nLayers)
		s.prevContentHash = growClearSlice(s.prevContentHash, nLayers)
		s.tileCachedGridValid = growClearSlice(s.tileCachedGridValid, nLayers)
		s.layerTileChurn = growClearSlice(s.layerTileChurn, nLayers)
		s.layerTileLastMut = growClearSlice(s.layerTileLastMut, nLayers)
	}
}

func (s *Scene) prepareTileCacheLayers(nLayers int, dirtyParamMask [2]uint64, stopsDirty bool) {
	s.planFlags &^= PlanHasTileCache
	s.tileCachePending = false
	s.cachedLayers = s.cachedLayers[:0]
	s.hasTileCandidates = false
	s.tileCachePending = false

	if nLayers <= 0 {
		return
	}
	s.tileCacheFrame++
	s.layerPrimCount = growClearSlice(s.layerPrimCount, nLayers)
	s.layerTileEligible = growClearSlice(s.layerTileEligible, nLayers)
	s.layerLocalBounds = growClearSlice(s.layerLocalBounds, nLayers)
	s.layerContentEpoch = growCopySlice(s.layerContentEpoch, nLayers)
	s.layerContentHash = growCopySlice(s.layerContentHash, nLayers)
	s.prevContentHash = growCopySlice(s.prevContentHash, nLayers)
	s.layerStableCount = growCopySlice(s.layerStableCount, nLayers)
	s.layerTileChurn = growCopySlice(s.layerTileChurn, nLayers)
	s.layerTileLastMut = growCopySlice(s.layerTileLastMut, nLayers)
	s.tileCachedGridVer = growCopySlice(s.tileCachedGridVer, nLayers)
	s.tileCachedGridValid = growCopySlice(s.tileCachedGridValid, nLayers)
	s.tileCachedFullPrims = growCopySlice(s.tileCachedFullPrims, nLayers)
	s.tileCachedFullBounds = growCopySlice(s.tileCachedFullBounds, nLayers)
	s.tileCachedStructHash = growCopySlice(s.tileCachedStructHash, nLayers)
	s.tileLayerEpochBump = growClearSlice(s.tileLayerEpochBump, nLayers)

	if s.hasPasses || len(s.transforms3D) > 0 || s.slab.LiveChunks() == 0 {
		clear(s.layerStableCount[:nLayers])
		clear(s.prevContentHash[:nLayers])
		return
	}

	const (
		fnvOffset = uint64(14695981039346656037)
		fnvPrime  = uint64(1099511628211)
	)

	slots := s.slab.slots
	hasAnyDirtyParam := (dirtyParamMask[0] | dirtyParamMask[1]) != 0
	hasAnyDirtyBrush := s.brushes.HasDirty()

	if s.slab.dirtyAll {
		for i := range nLayers {
			s.tileLayerEpochBump[i] = true
		}
	} else {
		for _, idx := range s.slab.dirtyInline[:s.slab.dirtyCount] {
			if int(idx) < len(slots) {
				sl := &slots[idx]
				if sl.isAlive() && int(sl.layer) < nLayers {
					s.tileLayerEpochBump[sl.layer] = true
				}
			}
		}
		if hasAnyDirtyParam {
			for _, idx := range s.slab.paramChunks {
				if int(idx) < len(slots) {
					sl := &slots[idx]
					if sl.isAlive() && int(sl.layer) < nLayers && !s.tileLayerEpochBump[sl.layer] &&
						s.chunkHasDirtyParamOrBrush(sl, dirtyParamMask, true, false) {
						s.tileLayerEpochBump[sl.layer] = true
					}
				}
			}
		}
		if hasAnyDirtyBrush {
			for _, idx := range s.slab.brushChunks {
				if int(idx) < len(slots) {
					sl := &slots[idx]
					if sl.isAlive() && int(sl.layer) < nLayers && !s.tileLayerEpochBump[sl.layer] &&
						s.chunkHasDirtyParamOrBrush(sl, dirtyParamMask, false, true) {
						s.tileLayerEpochBump[sl.layer] = true
					}
				}
			}
		}
	}
	if stopsDirty {
		s.stopsEpoch++
		for _, idx := range s.slab.brushChunks {
			if int(idx) < len(slots) {
				sl := &slots[idx]
				if sl.isAlive() && sl.hasGradient() && int(sl.layer) < nLayers {
					s.tileLayerEpochBump[sl.layer] = true
				}
			}
		}
	}

	layerChunks := s.slab.layerChunks
	layerGridVer := s.slab.layerGridVer
	for i := range nLayers {
		if s.tileLayerEpochBump[i] {
			s.layerContentEpoch[i]++
		}
		if i >= len(layerChunks) || len(layerChunks[i]) == 0 {
			s.tileCachedGridValid[i] = true
			if i < len(layerGridVer) {
				s.tileCachedGridVer[i] = layerGridVer[i]
			}
			s.tileCachedFullPrims[i] = 0
			s.tileCachedFullBounds[i] = geom.RectF{}
			s.tileCachedStructHash[i] = 0
			s.layerStableCount[i] = 0
			s.prevContentHash[i] = 0
			continue
		}

		curGridVer := uint64(0)
		if i < len(layerGridVer) {
			curGridVer = layerGridVer[i]
		}
		if !s.tileCachedGridValid[i] || s.tileCachedGridVer[i] != curGridVer {
			var fullPrims uint32
			var fullBounds geom.RectF
			h := fnvOffset
			for _, idx := range layerChunks[i] {
				if int(idx) >= len(slots) {
					continue
				}
				sl := &slots[idx]
				if !sl.isAlive() || sl.count == 0 {
					continue
				}
				fullPrims += sl.count
				fullBounds = unionRectF(fullBounds, sl.localBounds)
				h ^= uint64(idx) | (uint64(sl.gen) << 32)
				h *= fnvPrime
				h ^= sl.allocSeq
				h *= fnvPrime
				h ^= uint64(sl.start) | (uint64(sl.count) << 32)
				h *= fnvPrime
			}
			s.tileCachedFullPrims[i] = fullPrims
			s.tileCachedFullBounds[i] = fullBounds
			s.tileCachedStructHash[i] = h
			s.tileCachedGridVer[i] = curGridVer
			s.tileCachedGridValid[i] = true
		}

		pc := s.tileCachedFullPrims[i]
		lb := s.tileCachedFullBounds[i]
		s.layerPrimCount[i] = pc
		s.layerLocalBounds[i] = lb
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

		h := s.tileCachedStructHash[i]
		h ^= uint64(s.layerContentEpoch[i]) | (uint64(l.Flags) << 32)
		h *= fnvPrime
		h ^= uint64(pc) | (uint64(math.Float32bits(l.Opacity)) << 32)
		h *= fnvPrime
		h ^= uint64(math.Float32bits(sx))
		h *= fnvPrime
		s.layerContentHash[i] = h

		s.layerTileEligible[i] = true
		s.hasTileCandidates = true
		if h == s.prevContentHash[i] && s.layerStableCount[i] > 0 {
			if s.layerStableCount[i] < 1000 {
				s.layerStableCount[i]++
			}
		} else {
			if s.prevContentHash[i] != 0 {
				if s.tileCacheFrame-s.layerTileLastMut[i] <= 16 {
					if s.layerTileChurn[i] < 16 {
						s.layerTileChurn[i]++
					}
				} else {
					s.layerTileChurn[i] = 1
				}
				s.layerTileLastMut[i] = s.tileCacheFrame
			}
			s.layerStableCount[i] = 1
		}
		s.prevContentHash[i] = h
	}
}

func (s *Scene) finalizeTileCache(nLayers int) {
	s.planFlags &^= PlanHasTileCache
	s.tileCachePending = false
	s.cachedLayers = s.cachedLayers[:0]
	s.tileCacheHits = 0
	s.tileCacheMisses = 0
	if nLayers <= 0 || !s.hasTileCandidates || s.hasPasses || len(s.transforms3D) > 0 {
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
		if !s.layerTileEligible[lid] {
			continue
		}
		cnt := s.tileLayerSpanCount[lid]
		if cnt == 0 {
			continue
		}
		start := s.tileLayerSpanStart[lid]
		if s.tileLayerDisqual[lid] || start < 0 || (s.planFlags&PlanHasIndirect != 0 && cnt > 256) {
			s.tileCacheMisses++
			continue
		}
		minStable := uint16(2)
		if int(lid) < len(s.layerTileChurn) && s.layerTileChurn[lid] >= 3 {
			minStable = 16
		}
		if s.layerStableCount[lid] < minStable {
			s.tileCacheMisses++
			s.tileCachePending = true
			continue
		}
		if int(lid) < len(s.layerTileChurn) && s.layerTileChurn[lid] >= 3 {
			s.layerTileChurn[lid] = 0
		}
		s.tileCacheHits++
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

func (s *Scene) advanceTileCacheFastPath() {
	nLayers := len(s.resolvedLayers)
	if nLayers <= 0 || !s.tileCachePending || !s.hasTileCandidates || s.hasPasses || len(s.transforms3D) > 0 {
		return
	}
	s.tileCacheFrame++
	for i := range nLayers {
		if s.layerTileEligible[i] && s.layerStableCount[i] > 0 && s.layerStableCount[i] < 1000 {
			s.layerStableCount[i]++
		}
	}
	s.finalizeTileCache(nLayers)
}
