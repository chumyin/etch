package scene

import (
	"math"

	"github.com/ekesti/etch/gfx/geom"
)

func isPixelAligned(v float32) bool {
	return math.Abs(float64(v)-math.Round(float64(v))) <= 1e-4
}

func primScreenRect(p Primitive, layer LayerGPU, effScale float32) geom.RectF {
	sx := layer.Transform[0] * effScale
	sy := layer.Transform[3] * effScale
	tx := layer.Transform[4] * effScale
	ty := layer.Transform[5] * effScale
	x0 := p.Bounds[0]*sx + tx
	y0 := p.Bounds[1]*sy + ty
	x1 := (p.Bounds[0]+p.Bounds[2])*sx + tx
	y1 := (p.Bounds[1]+p.Bounds[3])*sy + ty
	if layer.ClipTier() == ClipScissor {
		cb := layer.ClipBounds
		cx0 := cb[0] * effScale
		cy0 := cb[1] * effScale
		cx1 := (cb[0] + cb[2]) * effScale
		cy1 := (cb[1] + cb[3]) * effScale
		if cx0 > x0 {
			x0 = cx0
		}
		if cy0 > y0 {
			y0 = cy0
		}
		if cx1 < x1 {
			x1 = cx1
		}
		if cy1 < y1 {
			y1 = cy1
		}
	}
	if x1 <= x0 || y1 <= y0 {
		return geom.RectF{}
	}
	return geom.RectF{X: float64(x0), Y: float64(y0), W: float64(x1 - x0), H: float64(y1 - y0)}
}

func rectsOverlap(a, b geom.RectF) bool {
	return a.W > 0 && a.H > 0 && b.W > 0 && b.H > 0 &&
		a.X < b.X+b.W && a.X+a.W > b.X &&
		a.Y < b.Y+b.H && a.Y+a.H > b.Y
}

func isLayerOpaqueEligible(layer LayerGPU, scale float32) bool {
	if !layer.Visible() || layer.Opacity < 1.0-1e-4 {
		return false
	}
	if layer.IsTransform3D() || layer.HasClipChain() {
		return false
	}
	clip := layer.ClipTier()
	if clip != ClipNone && clip != ClipScissor {
		return false
	}
	t := layer.Transform
	if t[1] != 0 || t[2] != 0 || t[0] <= 0 || t[3] <= 0 {
		return false
	}
	if clip == ClipScissor {
		cb := layer.ClipBounds
		if cb[2] <= 0 || cb[3] <= 0 {
			return false
		}
		if !isPixelAligned(cb[0]*scale) || !isPixelAligned(cb[1]*scale) ||
			!isPixelAligned((cb[0]+cb[2])*scale) || !isPixelAligned((cb[1]+cb[3])*scale) {
			return false
		}
	}
	return true
}

func isPrimOpaqueEligible(p Primitive, layer LayerGPU, scale float32, params *ParamTable) bool {
	if p.Kind != PrimRect || p.Flags&^PrimFlagInlineColor != 0 || p.ExtraParamID != 0 {
		return false
	}
	if p.UVOrRadii != ([4]float32{}) || p.Extra != ([4]float32{}) {
		return false
	}
	if p.Bounds[2] <= 0 || p.Bounds[3] <= 0 {
		return false
	}
	if p.Flags&PrimFlagInlineColor != 0 {
		if p.InlineColor>>24 != 0xff {
			return false
		}
	} else {
		pe, ok := params.Get(p.ParamID)
		if !ok || pe.Color[3] < 1.0-1e-4 {
			return false
		}
	}
	sx := layer.Transform[0] * scale
	sy := layer.Transform[3] * scale
	tx := layer.Transform[4] * scale
	ty := layer.Transform[5] * scale
	x0 := p.Bounds[0]*sx + tx
	y0 := p.Bounds[1]*sy + ty
	x1 := (p.Bounds[0]+p.Bounds[2])*sx + tx
	y1 := (p.Bounds[1]+p.Bounds[3])*sy + ty
	return x1-x0 >= 1 && y1-y0 >= 1 &&
		isPixelAligned(x0) && isPixelAligned(y0) && isPixelAligned(x1) && isPixelAligned(y1)
}

func isPrimStaticOpaqueCandidate(p Primitive) bool {
	if p.Kind != PrimRect || p.Flags&^PrimFlagInlineColor != 0 || p.ExtraParamID != 0 {
		return false
	}
	if p.UVOrRadii != ([4]float32{}) || p.Extra != ([4]float32{}) {
		return false
	}
	if p.Bounds[2] <= 0 || p.Bounds[3] <= 0 {
		return false
	}
	if p.Flags&PrimFlagInlineColor != 0 && p.InlineColor>>24 != 0xff {
		return false
	}
	return true
}

func (s *Scene) scanOpaqueCandidates(nLayers int) {
	s.opaqueLayers = growClearSlice(s.opaqueLayers, nLayers)
	s.hasOpaqueCandidates = false
	s.hasOpaqueParamPrims = false
	prims := s.slab.prims
	candCount := 0
	for bi := range s.batches {
		b := s.batches[bi]
		if b.Shader != ShaderSDF || b.Flags&BatchFlag3D != 0 || (b.Clip != ClipNone && b.Clip != ClipScissor) {
			continue
		}
		start := int(b.Range.Start)
		end := min(start+int(b.Range.Count), len(prims))
		for pi := start; pi < end; pi++ {
			p := prims[pi]
			if !isPrimStaticOpaqueCandidate(p) {
				continue
			}
			candCount++
			if int(p.LayerID) < len(s.opaqueLayers) {
				s.opaqueLayers[p.LayerID] = true
			}
			if p.Flags&PrimFlagInlineColor == 0 {
				s.hasOpaqueParamPrims = true
			}
		}
	}
	s.hasOpaqueCandidates = candCount >= 2
}

func (s *Scene) paramOpacityChanged() bool {
	entries := s.params.Entries()
	n := len(entries)
	changed := len(s.prevParamOpaque) != n
	if cap(s.prevParamOpaque) < n {
		next := make([]bool, n)
		copy(next, s.prevParamOpaque)
		s.prevParamOpaque = next
	} else {
		s.prevParamOpaque = s.prevParamOpaque[:n]
	}
	for i := 1; i < n; i++ {
		op := s.params.alive[i] && entries[i].Color[3] >= 1.0-1e-4
		if s.prevParamOpaque[i] != op {
			s.prevParamOpaque[i] = op
			changed = true
		}
	}
	return changed
}

func (s *Scene) layerOpaqueDirty(nLayers int) bool {
	if len(s.prevLayers) != nLayers {
		return true
	}
	for i := range nLayers {
		cur := s.resolvedLayers[i]
		prev := s.prevLayers[i]
		if cur == prev {
			continue
		}
		hasOpaque := i < len(s.opaqueLayers) && s.opaqueLayers[i]
		if (hasOpaque && (cur.Opacity >= 1.0-1e-4) != (prev.Opacity >= 1.0-1e-4)) ||
			cur.Flags != prev.Flags ||
			cur.Transform != prev.Transform ||
			cur.ClipBounds != prev.ClipBounds {
			return true
		}
	}
	return false
}

func (s *Scene) earlyZOutBatches() []DrawBatch {
	if s.planFlags&PlanHasOpaqueEarlyZ != 0 {
		return s.earlyZBatches
	}
	return nil
}

func (s *Scene) earlyZOutBounds() []geom.RectF {
	if s.planFlags&PlanHasOpaqueEarlyZ != 0 {
		return s.earlyZBatchBounds
	}
	return nil
}

func (s *Scene) earlyZOutOrders() []uint32 {
	if s.planFlags&PlanHasOpaqueEarlyZ != 0 {
		return s.earlyZOrders
	}
	return nil
}

func appendEarlyZOpaqueMerged(dst []DrawBatch, dstBounds []geom.RectF, dstOrd []uint32, b DrawBatch, bBounds geom.RectF, ord uint32) ([]DrawBatch, []geom.RectF, []uint32) {
	if n := len(dst); n > 0 {
		prev := &dst[n-1]
		// In front-to-back reverse order, earlier-in-painter batch must immediately precede prev
		// in both primitive slab order and Early-Z paint order so linear depth stays exact.
		if b.Range.Start+b.Range.Count == prev.Range.Start &&
			ord+b.Range.Count == dstOrd[n-1] &&
			(prev.Flags&^BatchFlagUnbounded) == (b.Flags&^BatchFlagUnbounded) &&
			prev.Clip == ClipNone && b.Clip == ClipNone {
			prev.Range.Start = b.Range.Start
			prev.Range.Count += b.Range.Count
			if prev.LayerID == b.LayerID && prev.Flags&BatchFlagUnbounded == 0 && b.Flags&BatchFlagUnbounded == 0 {
				dstBounds[n-1] = unionRectF(dstBounds[n-1], bBounds)
			} else {
				prev.Flags |= BatchFlagUnbounded
				dstBounds[n-1] = geom.RectF{}
			}
			dstOrd[n-1] = ord
			return dst, dstBounds, dstOrd
		}
	}
	return append(dst, b), append(dstBounds, bBounds), append(dstOrd, ord)
}

func appendEarlyZTransMerged(dst []DrawBatch, dstBounds []geom.RectF, dstOrd []uint32, b DrawBatch, bBounds geom.RectF, ord uint32) ([]DrawBatch, []geom.RectF, []uint32) {
	bBase := b.Flags &^ BatchFlagUnbounded
	if n := len(dst); n > 0 && b.Shader != ShaderBackdropBlur && b.Shader != ShaderCustom {
		prev := &dst[n-1]
		if prev.Range.Start+prev.Range.Count == b.Range.Start &&
			dstOrd[n-1]+prev.Range.Count == ord &&
			prev.Shader == b.Shader &&
			prev.Clip == b.Clip &&
			prev.AtlasKind == b.AtlasKind &&
			prev.AtlasPage == b.AtlasPage &&
			(prev.Flags&^BatchFlagUnbounded) == bBase &&
			((b.Clip == ClipNone && bBase == 0) || prev.LayerID == b.LayerID) {
			prev.Range.Count += b.Range.Count
			if prev.LayerID == b.LayerID && prev.Flags&BatchFlagUnbounded == 0 && b.Flags&BatchFlagUnbounded == 0 {
				dstBounds[n-1] = unionRectF(dstBounds[n-1], bBounds)
			} else {
				prev.Flags |= BatchFlagUnbounded
				dstBounds[n-1] = geom.RectF{}
			}
			return dst, dstBounds, dstOrd
		}
	}
	return append(dst, b), append(dstBounds, bBounds), append(dstOrd, ord)
}

func (s *Scene) partitionEarlyZSegment(srcBatches []DrawBatch, srcBounds []geom.RectF, effScale float32, viewportArea float64, paintCursor *uint32, alwaysEmit bool) (count uint32, hasOpaque bool) {
	s.earlyZOpaque = s.earlyZOpaque[:0]
	s.earlyZOpaqueBounds = s.earlyZOpaqueBounds[:0]
	s.earlyZOpaqueOrders = s.earlyZOpaqueOrders[:0]
	s.earlyZTrans = s.earlyZTrans[:0]
	s.earlyZTransBounds = s.earlyZTransBounds[:0]
	s.earlyZTransOrders = s.earlyZTransOrders[:0]
	prims := s.slab.prims
	layers := s.resolvedLayers
	var opaquePrimCount uint32
	var occludingOpaqueAreaPx float64
	var opaqueOverlapsEarlier bool
	var prevUnion geom.RectF
	var prevRects [32]geom.RectF
	prevCount := 0
	exceededExact := false

	recordEarlierRect := func(r geom.RectF) {
		if r.W <= 0 || r.H <= 0 {
			return
		}
		if prevCount < len(prevRects) && !exceededExact {
			prevRects[prevCount] = r
			prevCount++
		} else {
			exceededExact = true
		}
		prevUnion = unionRectF(prevUnion, r)
	}
	overlapsEarlier := func(r geom.RectF) bool {
		if r.W <= 0 || r.H <= 0 || prevUnion.W <= 0 || prevUnion.H <= 0 {
			return false
		}
		if !exceededExact {
			for i := 0; i < prevCount; i++ {
				if rectsOverlap(r, prevRects[i]) {
					return true
				}
			}
			return false
		}
		return rectsOverlap(r, prevUnion)
	}
	resetSubSegTrackers := func() {
		prevUnion = geom.RectF{}
		prevCount = 0
		exceededExact = false
	}

	outStart := len(s.earlyZBatches)
	segStartCursor := *paintCursor
	var cachedLayerID LayerID
	var cachedLayerOK, hasCachedLayer bool
	flushSubSegment := func() {
		if len(s.earlyZOpaque) > 0 {
			for i := len(s.earlyZOpaque) - 1; i >= 0; i-- {
				s.earlyZBatches, s.earlyZBatchBounds, s.earlyZOrders = appendEarlyZOpaqueMerged(
					s.earlyZBatches, s.earlyZBatchBounds, s.earlyZOrders,
					s.earlyZOpaque[i], s.earlyZOpaqueBounds[i], s.earlyZOpaqueOrders[i])
			}
			s.earlyZOpaque = s.earlyZOpaque[:0]
			s.earlyZOpaqueBounds = s.earlyZOpaqueBounds[:0]
			s.earlyZOpaqueOrders = s.earlyZOpaqueOrders[:0]
		}
		if len(s.earlyZTrans) > 0 {
			s.earlyZBatches = append(s.earlyZBatches, s.earlyZTrans...)
			s.earlyZBatchBounds = append(s.earlyZBatchBounds, s.earlyZTransBounds...)
			s.earlyZOrders = append(s.earlyZOrders, s.earlyZTransOrders...)
			s.earlyZTrans = s.earlyZTrans[:0]
			s.earlyZTransBounds = s.earlyZTransBounds[:0]
			s.earlyZTransOrders = s.earlyZTransOrders[:0]
		}
		resetSubSegTrackers()
	}

	for bi := range srcBatches {
		b := srcBatches[bi]
		var bBounds geom.RectF
		if bi < len(srcBounds) {
			bBounds = srcBounds[bi]
		} else {
			b.Flags |= BatchFlagUnbounded
		}
		if b.Range.Count == 0 || int(b.LayerID) >= len(layers) {
			continue
		}
		order := *paintCursor
		*paintCursor += b.Range.Count

		if b.Shader == ShaderBackdropBlur || b.Shader == ShaderCustom {
			flushSubSegment()
			b.Flags &^= BatchFlagOpaque
			s.earlyZBatches = append(s.earlyZBatches, b)
			s.earlyZBatchBounds = append(s.earlyZBatchBounds, bBounds)
			s.earlyZOrders = append(s.earlyZOrders, order)
			continue
		}
		if b.Shader != ShaderSDF || b.Flags&BatchFlag3D != 0 || (b.Clip != ClipNone && b.Clip != ClipScissor) {
			b.Flags &^= BatchFlagOpaque
			s.earlyZTrans, s.earlyZTransBounds, s.earlyZTransOrders = appendEarlyZTransMerged(
				s.earlyZTrans, s.earlyZTransBounds, s.earlyZTransOrders, b, bBounds, order)
			end := min(int(b.Range.Start+b.Range.Count), len(prims))
			for pi := int(b.Range.Start); pi < end; pi++ {
				p := prims[pi]
				if int(p.LayerID) < len(layers) {
					recordEarlierRect(primScreenRect(p, layers[p.LayerID], effScale))
				}
			}
			continue
		}

		// ClipNone coalesced batches can contain primitives from multiple layers, so inspect p.LayerID per prim.
		start := int(b.Range.Start)
		end := min(start+int(b.Range.Count), len(prims))
		primOpaque := func(pi int) bool {
			p := prims[pi]
			if int(p.LayerID) >= len(layers) {
				return false
			}
			if !hasCachedLayer || p.LayerID != cachedLayerID {
				cachedLayerID = p.LayerID
				cachedLayerOK = isLayerOpaqueEligible(layers[p.LayerID], effScale)
				hasCachedLayer = true
			}
			op := cachedLayerOK && isPrimOpaqueEligible(p, layers[p.LayerID], effScale, s.params)
			r := primScreenRect(p, layers[p.LayerID], effScale)
			if op && overlapsEarlier(r) {
				opaqueOverlapsEarlier = true
				occludingOpaqueAreaPx += r.W * r.H
			}
			recordEarlierRect(r)
			return op
		}

		runStart := start
		runOpaque := primOpaque(start)
		for pi := start + 1; pi < end; pi++ {
			op := primOpaque(pi)
			if op != runOpaque {
				sub := b
				sub.Range = SlabRange{Start: uint32(runStart), Count: uint32(pi - runStart)}
				subOrd := order + uint32(runStart-start)
				if runOpaque {
					sub.Flags |= BatchFlagOpaque
					s.earlyZOpaque = append(s.earlyZOpaque, sub)
					s.earlyZOpaqueBounds = append(s.earlyZOpaqueBounds, bBounds)
					s.earlyZOpaqueOrders = append(s.earlyZOpaqueOrders, subOrd)
					opaquePrimCount += sub.Range.Count
					hasOpaque = true
				} else {
					sub.Flags &^= BatchFlagOpaque
					s.earlyZTrans, s.earlyZTransBounds, s.earlyZTransOrders = appendEarlyZTransMerged(
						s.earlyZTrans, s.earlyZTransBounds, s.earlyZTransOrders, sub, bBounds, subOrd)
				}
				runStart = pi
				runOpaque = op
			}
		}
		sub := b
		sub.Range = SlabRange{Start: uint32(runStart), Count: uint32(end - runStart)}
		subOrd := order + uint32(runStart-start)
		if runOpaque {
			sub.Flags |= BatchFlagOpaque
			s.earlyZOpaque = append(s.earlyZOpaque, sub)
			s.earlyZOpaqueBounds = append(s.earlyZOpaqueBounds, bBounds)
			s.earlyZOpaqueOrders = append(s.earlyZOpaqueOrders, subOrd)
			opaquePrimCount += sub.Range.Count
			hasOpaque = true
		} else {
			sub.Flags &^= BatchFlagOpaque
			s.earlyZTrans, s.earlyZTransBounds, s.earlyZTransOrders = appendEarlyZTransMerged(
				s.earlyZTrans, s.earlyZTransBounds, s.earlyZTransOrders, sub, bBounds, subOrd)
		}
	}

	usefulOpaque := hasOpaque && opaquePrimCount >= 2 && opaqueOverlapsEarlier &&
		(viewportArea <= 0 || occludingOpaqueAreaPx >= 0.04*viewportArea)
	if !usefulOpaque {
		switch {
		case !hasOpaque || opaquePrimCount == 0:
			s.earlyZSkipReason = "no-opaque-candidates"
		case opaquePrimCount < 2:
			s.earlyZSkipReason = "too-few-opaque"
		case !opaqueOverlapsEarlier:
			s.earlyZSkipReason = "no-overlap"
		default:
			s.earlyZSkipReason = "below-coverage-threshold"
		}
		s.earlyZBatches = s.earlyZBatches[:outStart]
		s.earlyZBatchBounds = s.earlyZBatchBounds[:outStart]
		s.earlyZOrders = s.earlyZOrders[:outStart]
		s.earlyZOpaque = s.earlyZOpaque[:0]
		s.earlyZOpaqueBounds = s.earlyZOpaqueBounds[:0]
		s.earlyZOpaqueOrders = s.earlyZOpaqueOrders[:0]
		s.earlyZTrans = s.earlyZTrans[:0]
		s.earlyZTransBounds = s.earlyZTransBounds[:0]
		s.earlyZTransOrders = s.earlyZTransOrders[:0]
		if !alwaysEmit {
			return 0, false
		}
		cur := segStartCursor
		for bi := range srcBatches {
			b := srcBatches[bi]
			var bBounds geom.RectF
			if bi < len(srcBounds) {
				bBounds = srcBounds[bi]
			} else {
				b.Flags |= BatchFlagUnbounded
			}
			if b.Range.Count == 0 || int(b.LayerID) >= len(layers) {
				continue
			}
			b.Flags &^= BatchFlagOpaque
			s.earlyZBatches = append(s.earlyZBatches, b)
			s.earlyZBatchBounds = append(s.earlyZBatchBounds, bBounds)
			s.earlyZOrders = append(s.earlyZOrders, cur)
			cur += b.Range.Count
		}
		return uint32(len(s.earlyZBatches) - outStart), false
	}

	flushSubSegment()
	return uint32(len(s.earlyZBatches) - outStart), hasOpaque
}

func (s *Scene) rebuildEarlyZRoot(scale float32) {
	s.earlyZBatches = s.earlyZBatches[:0]
	s.earlyZBatchBounds = s.earlyZBatchBounds[:0]
	s.earlyZOrders = s.earlyZOrders[:0]
	s.earlyZTotalPrims = 0
	s.planFlags &^= PlanHasOpaqueEarlyZ

	if len(s.batches) == 0 {
		s.earlyZSkipReason = "empty"
		return
	}
	effScale := scale
	if effScale <= 0 {
		effScale = 1
	}
	vpArea := float64(max(s.prevViewport.Dx(), 0)) * float64(max(s.prevViewport.Dy(), 0))
	var cursor uint32
	s.earlyZSkipReason = ""
	cnt, hasOpq := s.partitionEarlyZSegment(s.batches, s.batchBounds, effScale, vpArea, &cursor, false)
	if !hasOpq || cursor < 2 || cnt == 0 {
		if s.earlyZSkipReason == "" {
			if !hasOpq {
				s.earlyZSkipReason = "no-opaque-candidates"
			} else {
				s.earlyZSkipReason = "too-few-prims"
			}
		}
		s.earlyZBatches = s.earlyZBatches[:0]
		s.earlyZBatchBounds = s.earlyZBatchBounds[:0]
		s.earlyZOrders = s.earlyZOrders[:0]
		return
	}
	s.earlyZSkipReason = ""
	s.earlyZTotalPrims = cursor
	s.planFlags |= PlanHasOpaqueEarlyZ
}

func (s *Scene) rebuildEarlyZPassGraph(scale float32) {
	s.earlyZBatches = s.earlyZBatches[:0]
	s.earlyZBatchBounds = s.earlyZBatchBounds[:0]
	s.earlyZOrders = s.earlyZOrders[:0]
	s.earlyZTotalPrims = 0
	s.planFlags &^= PlanHasOpaqueEarlyZ

	if len(s.passes) == 0 || len(s.batches) == 0 {
		s.earlyZSkipReason = "empty"
		return
	}
	effScale := scale
	if effScale <= 0 {
		effScale = 1
	}
	anyPass := false
	for p := range s.passes {
		pn := &s.passes[p]
		pn.EarlyZTotalPrims = 0
		if pn.OpCount == 0 {
			continue
		}
		passStartBatch := len(s.earlyZBatches)
		vpArea := float64(max(pn.BoundsPx.Dx(), 0)) * float64(max(pn.BoundsPx.Dy(), 0))
		var cursor uint32
		passHasOpaque := false
		ops := s.passOps[pn.OpStart : pn.OpStart+pn.OpCount]
		for oi := range ops {
			op := &ops[oi]
			op.EarlyZStart = 0
			op.EarlyZCount = 0
			if op.Kind != OpDrawBatches || op.BatchCount == 0 {
				continue
			}
			src := s.batches[op.BatchStart : op.BatchStart+op.BatchCount]
			srcBounds := s.batchBounds[op.BatchStart : op.BatchStart+op.BatchCount]
			ezStart := uint32(len(s.earlyZBatches))
			cnt, hasOpq := s.partitionEarlyZSegment(src, srcBounds, effScale, vpArea, &cursor, true)
			op.EarlyZStart = ezStart
			op.EarlyZCount = cnt
			if hasOpq {
				passHasOpaque = true
			}
		}
		if !passHasOpaque || cursor < 2 {
			for oi := range ops {
				ops[oi].EarlyZStart = 0
				ops[oi].EarlyZCount = 0
			}
			s.earlyZBatches = s.earlyZBatches[:passStartBatch]
			s.earlyZBatchBounds = s.earlyZBatchBounds[:passStartBatch]
			s.earlyZOrders = s.earlyZOrders[:passStartBatch]
		} else {
			pn.EarlyZTotalPrims = cursor
			anyPass = true
		}
	}
	if anyPass {
		s.earlyZSkipReason = ""
		s.planFlags |= PlanHasOpaqueEarlyZ
	} else {
		if s.earlyZSkipReason == "" {
			s.earlyZSkipReason = "no-opaque-candidates"
		}
		s.earlyZBatches = s.earlyZBatches[:0]
		s.earlyZBatchBounds = s.earlyZBatchBounds[:0]
		s.earlyZOrders = s.earlyZOrders[:0]
	}
}
