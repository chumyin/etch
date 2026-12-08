package scene

import "github.com/ekesti/etch/gfx/atlas"

// IndirectGroup represents a coalesced logical draw group whose primitive IDs
// are stored in FramePlan.PrimIndices[Start : Start+Count] (and depths in
// FramePlan.PrimDepths[Start : Start+Count]).
type IndirectGroup struct {
	LayerID        LayerID
	AtlasPage      atlas.PageID
	AtlasKind      AtlasKind
	Shader         ShaderClass
	Clip           ClipTier
	Flags          uint8
	Bindless       bool
	UIBatch        bool
	CrossLayerClip bool
	Start          uint32
	Count          uint32
}

// LayerClipSupportsInlineEval reports whether l's clip (and up to 8 chain
// ancestors) can be evaluated inline in fragment shaders via eval_layer_clip
// without stencil or A8 clip-mask attachments.
func LayerClipSupportsInlineEval(l LayerGPU, clips []ClipNodeGPU) bool {
	tier := l.ClipTier()
	if tier == ClipStencil || tier == ClipA8Mask {
		return false
	}
	if !l.HasClipChain() {
		return true
	}
	idx := l.ClipAux
	for step := 0; step < 8 && idx != ClipNodeNone && int(idx) < len(clips); step++ {
		cn := clips[idx]
		ct := ClipTier(cn.Tier)
		if ct == ClipStencil || ct == ClipA8Mask {
			return false
		}
		idx = cn.ParentIndex
	}
	return idx == ClipNodeNone
}

const maxIndirectGroups = 128

func (s *Scene) clearIndirect() {
	wasActive := s.planFlags&PlanHasIndirect != 0
	s.planFlags &^= PlanHasIndirect
	s.indirectGroups = s.indirectGroups[:0]
	s.primIndices = s.primIndices[:0]
	s.primDepths = s.primDepths[:0]
	if wasActive {
		s.prevIndirectHash = 0
		s.prevIndirectPrims = 0
		s.indirectDirty = true
	}
}

func (s *Scene) indirectOutGroups() []IndirectGroup {
	if s.planFlags&PlanHasIndirect != 0 {
		return s.indirectGroups
	}
	return nil
}

func (s *Scene) indirectOutIndices() []uint32 {
	if s.planFlags&PlanHasIndirect != 0 {
		return s.primIndices
	}
	return nil
}

func (s *Scene) indirectOutDepths() []float32 {
	if s.planFlags&PlanHasIndirect != 0 {
		return s.primDepths
	}
	return nil
}

func (s *Scene) rebuildIndirectRoot() {
	s.indirectGroups = s.indirectGroups[:0]
	s.primIndices = s.primIndices[:0]
	s.primDepths = s.primDepths[:0]
	s.planFlags &^= PlanHasIndirect

	useEarlyZ := s.planFlags&PlanHasOpaqueEarlyZ != 0 && len(s.earlyZBatches) > 0 && s.earlyZTotalPrims > 0
	src := s.batches
	bBounds := s.batchBounds
	var orders []uint32
	var depthStep float32
	if useEarlyZ {
		src = s.earlyZBatches
		bBounds = s.earlyZBatchBounds
		orders = s.earlyZOrders
		depthStep = 0.5 / float32(s.earlyZTotalPrims+2)
	}
	if len(src) < 16 {
		return
	}

	layers := s.resolvedLayers
	clips := s.clips
	prims := s.slab.prims
	totalPrims := 0
	for i := range src {
		b := src[i]
		if b.Range.Count == 0 {
			continue
		}
		// Require homogeneous rasterizer/blend/clip states without encoder barriers.
		if b.Shader == ShaderBackdropBlur || b.Shader == ShaderClipMask ||
			b.Shader == ShaderGlyphSubpixel || b.Shader == ShaderCustom ||
			b.Clip == ClipStencil || b.Flags&BatchFlag3D != 0 {
			return
		}
		// Keep ImageFilterNearest/A8/External simple: only allow uniform cached non-A8/image bindless on glyphs,
		// and fallback images cleanly if ShaderImage needs per-batch sampler/A8/external specialization.
		if b.Shader == ShaderImage && (b.AtlasPage >= 64 || b.AtlasKind != ImageSourceCache) {
			return
		}
		if (b.Shader == ShaderGlyphMask || b.Shader == ShaderGlyphColor) && b.AtlasPage >= 64 {
			return
		}
		totalPrims += int(b.Range.Count)
	}
	if totalPrims == 0 {
		return
	}

	canInlineLayer := func(layerID LayerID) bool {
		if int(layerID) >= len(layers) {
			return false
		}
		l := layers[layerID]
		return l.Visible() && l.Opacity > 0 && LayerClipSupportsInlineEval(l, clips)
	}
	layerNeedsInlineClip := func(b DrawBatch, l LayerGPU) bool {
		return b.Clip != ClipNone || l.ClipTier() != ClipNone || l.HasClipChain()
	}
	isLargeSDFBatch := func(i int, b DrawBatch) bool {
		if b.Shader != ShaderSDF || i >= len(bBounds) {
			return false
		}
		bb := bBounds[i]
		return bb.W > 0 && bb.H > 0 && bb.W*bb.H >= 256*256
	}

	appendBatchIndices := func(b DrawBatch, order uint32, opaque bool) {
		start := b.Range.Start
		cnt := b.Range.Count
		if opaque {
			// Emit opaque primitives front-to-back so indirect draws keep Early-Z order even after culling.
			for k := int(cnt) - 1; k >= 0; k-- {
				pid := start + uint32(k)
				s.primIndices = append(s.primIndices, pid)
				if depthStep > 0 {
					ord := float32(order + uint32(k))
					s.primDepths = append(s.primDepths, 1.0-(ord+1.0)*depthStep)
				} else {
					s.primDepths = append(s.primDepths, 0)
				}
			}
			return
		}
		for k := uint32(0); k < cnt; k++ {
			pid := start + k
			s.primIndices = append(s.primIndices, pid)
			if depthStep > 0 {
				ord := float32(order + k)
				s.primDepths = append(s.primDepths, 1.0-(ord+1.0)*depthStep)
			} else {
				s.primDepths = append(s.primDepths, 0)
			}
		}
	}

	build := func(mergeUIBatch bool) bool {
		s.indirectGroups = s.indirectGroups[:0]
		s.primIndices = s.primIndices[:0]
		s.primDepths = s.primDepths[:0]
		prevLargeSDF := false
		for i := 0; i < len(src); i++ {
			b := src[i]
			if b.Range.Count == 0 || int(b.LayerID) >= len(layers) {
				continue
			}
			l := layers[b.LayerID]
			if !l.Visible() || l.Opacity <= 0 {
				continue
			}
			if b.Clip != ClipNone && (l.ClipBounds[2] <= 0 || l.ClipBounds[3] <= 0) {
				if !l.HasClipChain() && l.ClipTier() != ClipA8Mask {
					continue
				}
			}
			_ = prims

			isOpq := useEarlyZ && b.Flags&BatchFlagOpaque != 0
			largeSDF := !isOpq && isLargeSDFBatch(i, b)
			var bOrd uint32
			if useEarlyZ && i < len(orders) {
				bOrd = orders[i]
			}
			if len(s.indirectGroups) > 0 {
				prev := &s.indirectGroups[len(s.indirectGroups)-1]
				prevOpq := prev.Flags&BatchFlagOpaque != 0
				curInlineClip := layerNeedsInlineClip(b, l)
				prevInlineClip := prev.CrossLayerClip || prev.Clip != ClipNone ||
					(int(prev.LayerID) < len(layers) && (layers[prev.LayerID].ClipTier() != ClipNone || layers[prev.LayerID].HasClipChain()))
				sameClipOwner := false
				becomesCrossClip := false
				if isOpq || prevOpq {
					sameClipOwner = (b.Clip == ClipNone && prev.Clip == ClipNone && !l.HasClipChain() && l.ClipTier() == ClipNone && !prev.HasClipOwnerMismatch(layers)) ||
						(b.Clip == prev.Clip && b.LayerID == prev.LayerID)
				} else if curInlineClip == prevInlineClip && canInlineLayer(prev.LayerID) && canInlineLayer(b.LayerID) {
					sameClipOwner = true
					if curInlineClip && prev.LayerID != b.LayerID {
						becomesCrossClip = true
					}
				}
				compatiblePage := b.AtlasPage == prev.AtlasPage ||
					((b.Shader == ShaderGlyphMask || b.Shader == ShaderGlyphColor || b.Shader == ShaderImage) &&
						b.AtlasPage < 64 && prev.AtlasPage < 64)

				if b.Shader == prev.Shader &&
					isOpq == prevOpq &&
					b.AtlasKind == prev.AtlasKind &&
					sameClipOwner &&
					compatiblePage &&
					largeSDF == prevLargeSDF {
					if becomesCrossClip {
						prev.CrossLayerClip = true
						if prev.Clip == ClipNone {
							prev.Clip = ClipScissor
						}
					}
					if b.AtlasPage != prev.AtlasPage {
						prev.Bindless = true
					}
					oldLen := uint32(len(s.primIndices))
					appendBatchIndices(b, bOrd, isOpq)
					prev.Count += uint32(len(s.primIndices)) - oldLen
					continue
				}

				if mergeUIBatch && !isOpq && !prevOpq && !largeSDF && !prevLargeSDF && sameClipOwner &&
					(b.Shader == ShaderSDF || (b.Shader == ShaderGlyphMask && b.AtlasKind == AtlasMask && b.AtlasPage < 64)) &&
					(prev.Shader == ShaderSDF || (prev.Shader == ShaderGlyphMask && prev.AtlasKind == AtlasMask && prev.AtlasPage < 64)) {
					if becomesCrossClip {
						prev.CrossLayerClip = true
						if prev.Clip == ClipNone {
							prev.Clip = ClipScissor
						}
					}
					if prev.Shader == ShaderSDF && b.Shader == ShaderGlyphMask {
						prev.UIBatch = true
						prev.Shader = ShaderGlyphMask
						prev.AtlasKind = AtlasMask
						prev.AtlasPage = b.AtlasPage
					} else if prev.Shader == ShaderGlyphMask && b.Shader == ShaderSDF {
						prev.UIBatch = true
					} else if prev.Shader == ShaderGlyphMask && b.Shader == ShaderGlyphMask && b.AtlasPage != prev.AtlasPage {
						prev.Bindless = true
					}
					oldLen := uint32(len(s.primIndices))
					appendBatchIndices(b, bOrd, false)
					prev.Count += uint32(len(s.primIndices)) - oldLen
					continue
				}
			}

			if len(s.indirectGroups) >= maxIndirectGroups {
				return false
			}
			gStart := uint32(len(s.primIndices))
			appendBatchIndices(b, bOrd, isOpq)
			gFlags := b.Flags & BatchFlagOpaque
			prevLargeSDF = largeSDF
			s.indirectGroups = append(s.indirectGroups, IndirectGroup{
				LayerID:   b.LayerID,
				AtlasPage: b.AtlasPage,
				AtlasKind: b.AtlasKind,
				Shader:    b.Shader,
				Clip:      b.Clip,
				Flags:     gFlags,
				Bindless:  false,
				Start:     gStart,
				Count:     uint32(len(s.primIndices)) - gStart,
			})
		}
		return len(s.indirectGroups) > 0 && len(s.indirectGroups) < len(src)/2
	}

	if !build(false) && !build(true) {
		s.indirectGroups = s.indirectGroups[:0]
		s.primIndices = s.primIndices[:0]
		s.primDepths = s.primDepths[:0]
		s.prevIndirectHash = 0
		s.prevIndirectPrims = 0
		return
	}

	// Skip re-uploading indirect index/depth buffers when scroll/reorder left the layout identical.
	h := uint64(14695981039346656037)
	const fnvPrime = 1099511628211
	h ^= uint64(s.earlyZTotalPrims)
	h *= fnvPrime
	for _, g := range s.indirectGroups {
		var flagsBit uint64
		if g.UIBatch {
			flagsBit |= 1 << 15
		}
		if g.Bindless {
			flagsBit |= 1 << 14
		}
		if g.CrossLayerClip {
			flagsBit |= 1 << 13
		}
		h ^= uint64(g.Shader) | (uint64(g.Flags) << 8) | flagsBit | (uint64(g.LayerID) << 16) | (uint64(g.Start) << 32)
		h *= fnvPrime
		h ^= uint64(g.Count)
		h *= fnvPrime
	}
	for _, pid := range s.primIndices {
		h ^= uint64(pid)
		h *= fnvPrime
	}
	s.planFlags |= PlanHasIndirect
	if h != s.prevIndirectHash || len(s.primIndices) != s.prevIndirectPrims {
		s.prevIndirectHash = h
		s.prevIndirectPrims = len(s.primIndices)
		s.indirectDirty = true
	}
}

func (g IndirectGroup) HasClipOwnerMismatch(layers []LayerGPU) bool {
	if g.Clip != ClipNone || int(g.LayerID) >= len(layers) {
		return true
	}
	l := layers[g.LayerID]
	return !l.Visible() || l.Opacity <= 0 || l.HasClipChain() || l.ClipTier() != ClipNone
}
