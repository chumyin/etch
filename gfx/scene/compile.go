package scene

import (
	"image"
	"slices"

	"github.com/ekesti/etch/gfx/atlas"
	"github.com/ekesti/etch/gfx/geom"
)

// DrawBatch flags packed in DrawBatch.Flags.
const (
	BatchFlag3D        uint8 = 1 << 0
	BatchFlagOpaque    uint8 = 1 << 1
	BatchFlagUnbounded uint8 = 1 << 2
)

// DrawBatch represents one contiguous GPU draw span emitted from visible
// retained primitives with uniform pipeline state and texture binding.
type DrawBatch struct {
	Range     SlabRange
	LayerID   LayerID
	AtlasPage atlas.PageID
	Shader    ShaderClass
	Clip      ClipTier
	AtlasKind AtlasKind
	Flags     uint8
}

// PlanFlags summarizes frame-level pipeline requirements detected during Compile.
type PlanFlags uint16

const (
	PlanHasBlur PlanFlags = 1 << iota
	PlanHasStencil
	PlanHasImages
	PlanHasClipMask
	PlanHasSubpixel
	PlanHasGradients
	PlanHasClipChains
	PlanHasPasses
	PlanHasTransform3D
	PlanHasOpaqueEarlyZ
	PlanHasIndirect
	PlanHasTileCache
	PlanHasCurves
	PlanHasCustom
)

// CompileStats summarizes scene complexity, batching, and incremental churn
// observed during FramePlan compilation.
type CompileStats struct {
	LiveChunks       int
	LivePrimitives   int
	VisibleChunks    int
	BatchCount       int
	PromotedLayers   int
	DirtyPrimitives  int
	DirtyParams      int
	DamageRectCount  int
	ClipTiers        [4]uint16 // [Scissor, RoundedSDF, Stencil, A8Mask]
	EarlyZSkipReason string
	TileCacheHits    uint32
	TileCacheMisses  uint32
}

// FramePlan holds the compiled per-frame draw plan, GPU upload ranges,
// promoted OS compositor layers, and buffer-age damage rects. Slices alias
// Scene-owned scratch storage until the next Compile call.
type FramePlan struct {
	Viewport         image.Rectangle
	Scale            float32
	BufferAge        int
	LayersVersion    uint64
	LayersResolveSeq uint64
	// LayerOrderSeq advances only when layer hierarchy or paint order (LayerPaintRank)
	// changes — not on pure transform, opacity, clip, or parameter updates.
	LayerOrderSeq     uint64
	Flags             PlanFlags
	Primitives        []Primitive
	Layers            []LayerGPU
	LayerPaintRank    []uint16
	Clips             []ClipNodeGPU
	Params            []ParamEntry
	Brushes           []BrushGPU
	GradientStops     []GradientStopGPU
	CurveShapes       []CurveShapeGPU
	CurveSegs         []CurveSegGPU
	CurveBands        []CurveBandGPU
	CurveIndices      []uint32
	CurvesDirty       bool
	SlabDirty         []SlabRange
	ParamDirty        []ParamRange
	BrushDirty        []ParamRange
	LayerDirty        []ParamRange
	LayersDirty       bool
	ClipsDirty        bool
	StopsDirty        bool
	SlabReallocated   bool
	Batches           []DrawBatch
	BatchBounds       []geom.RectF
	EarlyZBatches     []DrawBatch
	EarlyZBatchBounds []geom.RectF
	EarlyZOrders      []uint32
	EarlyZTotalPrims  uint32
	IndirectGroups    []IndirectGroup
	PrimIndices       []uint32
	PrimDepths        []float32
	IndirectDirty     bool
	Transforms3D      []Transform3DGPU
	Transforms3DDirty bool
	CustomBindings    []CustomTexBinding
	Passes            []PassNode
	PassOps           []PassOp
	CachedLayers      []CachedLayer
	CompositorLayers  []CompositorLayer
	DamageRects       []image.Rectangle
	DamageUnion       image.Rectangle
	FullDamage        bool
	Stats             CompileStats
}

// Compile resolves the layer hierarchy, gathers incremental damage, sorts
// visible chunks into paint order, partitions draw batches, emits OS
// compositor candidates, and returns the Scene's reused FramePlan.
func (s *Scene) Compile(viewport image.Rectangle, scale float32, bufferAge int) *FramePlan {
	layerVer := s.layers.Version()
	paramVer := s.params.Version()
	brushVer := s.brushes.Version()
	curveVer := s.curves.Version()
	customBindVer := s.customBinds.Version()
	slabVer := s.slab.Stats().Version
	if s.hasCompiled &&
		viewport == s.prevViewport &&
		scale == s.prevScale &&
		layerVer == s.prevLayerVer &&
		paramVer == s.prevParamVer &&
		brushVer == s.prevBrushVer &&
		curveVer == s.prevCurveVer &&
		customBindVer == s.prevCustomBindVer &&
		slabVer == s.prevSlabVer &&
		s.suppressedSeq == s.prevSuppressedSeq &&
		len(s.pendingRemovals) == 0 &&
		!s.damage.HasPending() {
		s.damage.CommitFrame()
		if s.appDamage != nil {
			s.appDamage.CommitFrame()
		}
		rawRects, rawFull := s.damage.DamageForBufferAge(bufferAge)
		damageRects, damageUnion, fullDamage := s.finalizeDamage(viewport, rawRects, rawFull)
		if s.tileCachePending {
			s.advanceTileCacheFastPath()
		}
		s.plan.BufferAge = bufferAge
		s.plan.LayersVersion = layerVer
		s.plan.LayersResolveSeq = s.layersResolveSeq
		s.plan.LayerOrderSeq = s.layerOrderSeq
		s.plan.Flags = s.planFlags
		s.plan.CachedLayers = s.tileCacheOutLayers()
		s.plan.SlabDirty = nil
		s.plan.ParamDirty = nil
		s.plan.BrushDirty = nil
		s.plan.LayerDirty = nil
		s.plan.LayersDirty = false
		s.plan.ClipsDirty = false
		s.plan.StopsDirty = false
		s.plan.CurvesDirty = false
		s.plan.Transforms3DDirty = false
		s.plan.SlabReallocated = false
		s.plan.IndirectDirty = false
		s.plan.DamageRects = damageRects
		s.plan.DamageUnion = damageUnion
		s.plan.FullDamage = fullDamage
		s.plan.Stats.DirtyPrimitives = 0
		s.plan.Stats.DirtyParams = 0
		s.plan.Stats.DamageRectCount = len(damageRects)
		s.plan.Stats.EarlyZSkipReason = s.earlyZSkipReason
		s.plan.Stats.TileCacheHits = s.tileCacheHits
		s.plan.Stats.TileCacheMisses = s.tileCacheMisses
		return &s.plan
	}

	scaleChanged := scale != s.prevScale
	vpOrScaleChanged := viewport != s.prevViewport || scaleChanged
	s.damage.SetViewport(viewport)
	if s.appDamage != nil {
		s.appDamage.SetViewport(viewport)
	}
	if vpOrScaleChanged {
		if scaleChanged {
			s.damage.ResetHistory()
			if s.appDamage != nil {
				s.appDamage.ResetHistory()
			}
		}
		s.damage.MarkFull()
		if s.appDamage != nil {
			s.appDamage.MarkFull()
		}
		s.prevViewport = viewport
		s.prevScale = scale
	}

	structDirty := s.layers.StructureDirty()
	if !s.hasCompiled || structDirty {
		s.rebuildLayerOrder()
	}

	if s.curves.NeedsCompactCheck() {
		if remap, compacted := s.curves.CompactMarked(s.slab.MarkLiveCurves); compacted {
			s.slab.RemapCurves(remap)
		}
	}

	nLayers := s.layers.Len()
	dirtyParamMask := s.params.DirtyMask()
	hasAnyDirtyParam := (dirtyParamMask[0] | dirtyParamMask[1]) != 0
	needResolveLayers := !s.hasCompiled || structDirty || layerVer != s.prevLayerVer ||
		s.suppressedSeq != s.prevSuppressedSeq ||
		len(s.prevLayers) != nLayers ||
		(s.layers.HasLayerParams() && hasAnyDirtyParam) ||
		s.prevHasPasses || s.hasPasses || vpOrScaleChanged

	layersDirty := false
	var clipTiersChanged, promotedDirty, passGraphDirty bool
	if needResolveLayers {
		s.ensureLayerScratch(nLayers)
		layersDirty = len(s.prevLayers) != nLayers || structDirty
		clipTiersChanged, promotedDirty, passGraphDirty, s.clipTiers = s.resolveLayers(scale, dirtyParamMask, &layersDirty)
	} else {
		clear(s.layerDirty)
		if s.layers.HasPromoted() {
			s.prevLayerChunks = growClearSlice(s.prevLayerChunks, nLayers)
			copy(s.prevLayerChunks, s.layerChunks)
			s.layerChunks = growClearSlice(s.layerChunks, nLayers)
		}
	}

	// Drain chunk removals before scanning live chunks and blur expansion.
	hadRemovals := len(s.pendingRemovals) > 0
	for _, rem := range s.pendingRemovals {
		s.recordDamageRect(rem.layer, rem.rect, scale)
	}
	s.pendingRemovals = s.pendingRemovals[:0]

	stopsDirty := !s.hasCompiled || s.brushes.DrainStopsDirty()
	if !s.hasPasses {
		s.prepareTileCacheLayers(nLayers, dirtyParamMask, stopsDirty)
	} else {
		s.clearTileCache(nLayers)
	}

	fullVisRebuild := !s.hasCompiled || structDirty || vpOrScaleChanged
	orderDirty := s.slab.orderDirty
	visibilityChanged := s.gatherChunkDamageAndOrder(scale, dirtyParamMask, fullVisRebuild, orderDirty, needResolveLayers)
	if !promotedDirty && s.layers.HasPromoted() {
		for _, id := range s.layerOrder {
			if s.layers.slots[id].desc.Flags&LayerPromoted != 0 && s.layerChunks[id] != s.prevLayerChunks[id] {
				promotedDirty = true
				break
			}
		}
	}
	needSort := fullVisRebuild || orderDirty || visibilityChanged
	if needSort {
		s.sortChunkOrder()
	}
	s.collectBlurRegions(scale)

	if s.hasPasses {
		s.emitPassGraph(viewport, scale, dirtyParamMask, hadRemovals)
		for i := range s.passes {
			pn := &s.passes[i]
			if pn.Kind == PassBlur && pn.BlurRadius > 0 && !pn.BoundsPx.Empty() {
				s.blurRegions = append(s.blurRegions, BlurRegion{
					Bounds: pn.BoundsPx,
					Radius: pn.BlurRadius,
				})
			}
		}
		s.rebuildEarlyZPassGraph(scale)
		s.clearIndirect()
		s.clearTileCache(nLayers)
	} else {
		if s.prevHasPasses {
			s.clearPrevPassesAndDamage()
			s.passes = s.passes[:0]
			s.passOps = s.passOps[:0]
		}
		earlyZDirty := false
		if needSort || s.slab.batchMetaDirty || s.slab.boundsDirty || clipTiersChanged || s.prevHasPasses || passGraphDirty {
			s.emitBatches()
			s.scanOpaqueCandidates(nLayers)
			s.rebuildEarlyZRoot(scale)
			s.rebuildIndirectRoot()
			s.finalizeTileCache(nLayers)
		} else {
			if s.hasOpaqueCandidates || s.planFlags&PlanHasOpaqueEarlyZ != 0 {
				paramOpDirty := s.hasOpaqueParamPrims && s.paramOpacityChanged()
				earlyZDirty = scaleChanged || paramOpDirty || s.layerOpaqueDirty(nLayers)
			}
			if earlyZDirty {
				s.rebuildEarlyZRoot(scale)
				s.rebuildIndirectRoot()
			}
			if s.hasTileCandidates {
				s.finalizeTileCache(nLayers)
			}
		}
	}
	if len(s.transforms3D) > 0 {
		s.planFlags |= PlanHasTransform3D
	} else {
		s.planFlags &^= PlanHasTransform3D
	}

	s.damage.ExpandForBlur(s.blurRegions)
	s.damage.CommitFrame()
	if s.appDamage != nil {
		s.appDamage.ExpandForBlur(s.blurRegions)
		s.appDamage.CommitFrame()
	}
	rawRects, rawFull := s.damage.DamageForBufferAge(bufferAge)
	damageRects, damageUnion, fullDamage := s.finalizeDamage(viewport, rawRects, rawFull)

	if !s.hasCompiled || structDirty || promotedDirty {
		s.emitCompositorLayers()
	}

	var layerDirtySpans []ParamRange
	var clipsDirty, transforms3DDirty bool
	if needResolveLayers {
		layerDirtySpans = s.collectLayerDirtySpans(nLayers)
		clipsDirty = !s.hasCompiled || !slices.Equal(s.clips, s.prevClips)
		if clipsDirty {
			s.prevClips = append(s.prevClips[:0], s.clips...)
		}
		transforms3DDirty = !s.hasCompiled || !slices.Equal(s.transforms3D, s.prevTransforms3D)
		if transforms3DDirty {
			s.prevTransforms3D = append(s.prevTransforms3D[:0], s.transforms3D...)
		}
	}

	slabDirty := s.slab.DrainDirtyRanges()
	paramDirty := s.params.DrainDirtyRanges()
	brushDirty := s.brushes.DrainDirtyRanges()
	curvesDirty := !s.hasCompiled || s.curves.DrainDirty()
	s.slab.ClearDirty()
	s.layers.ClearDirty()

	prims := s.slab.Primitives()
	if needResolveLayers {
		s.prevLayers = growSlice(s.prevLayers, nLayers)
		copy(s.prevLayers, s.resolvedLayers[:nLayers])

		s.prevLayerZ = growSlice(s.prevLayerZ, nLayers)
		copy(s.prevLayerZ, s.layerZ[:nLayers])

		s.prevLayerClipNode = growSlice(s.prevLayerClipNode, nLayers)
		copy(s.prevLayerClipNode, s.layerClipNode[:nLayers])

		s.prevLayerHasClip = growSlice(s.prevLayerHasClip, nLayers)
		copy(s.prevLayerHasClip, s.layerHasClip[:nLayers])

		if layersDirty || !s.hasCompiled {
			s.layersResolveSeq++
		}
	}

	slabStats := s.slab.Stats()
	slabReallocated := slabStats.Generation != s.prevSlabGen
	s.prevSlabGen = slabStats.Generation

	var passesOut []PassNode
	var passOpsOut []PassOp
	if s.hasPasses {
		passesOut = s.passes
		passOpsOut = s.passOps
	}

	var transforms3DOut []Transform3DGPU
	if len(s.transforms3D) > 0 {
		transforms3DOut = s.transforms3D
	}

	indirectDirty := s.indirectDirty
	s.indirectDirty = false

	s.plan = FramePlan{
		Viewport:          viewport,
		Scale:             scale,
		BufferAge:         bufferAge,
		LayersVersion:     s.layers.Version(),
		LayersResolveSeq:  s.layersResolveSeq,
		LayerOrderSeq:     s.layerOrderSeq,
		Flags:             s.planFlags,
		Primitives:        prims,
		Layers:            s.resolvedLayers[:nLayers],
		LayerPaintRank:    s.layerPaintRank[:nLayers],
		Clips:             s.clips,
		Params:            s.params.Entries(),
		Brushes:           s.brushes.Entries(),
		GradientStops:     s.brushes.Stops(),
		CurveShapes:       s.curves.Shapes(),
		CurveSegs:         s.curves.Segs(),
		CurveBands:        s.curves.Bands(),
		CurveIndices:      s.curves.Indices(),
		CurvesDirty:       curvesDirty,
		SlabDirty:         slabDirty,
		ParamDirty:        paramDirty,
		BrushDirty:        brushDirty,
		LayerDirty:        layerDirtySpans,
		LayersDirty:       layersDirty,
		ClipsDirty:        clipsDirty,
		StopsDirty:        stopsDirty,
		SlabReallocated:   slabReallocated,
		Batches:           s.batches,
		BatchBounds:       s.batchBounds,
		EarlyZBatches:     s.earlyZOutBatches(),
		EarlyZBatchBounds: s.earlyZOutBounds(),
		EarlyZOrders:      s.earlyZOutOrders(),
		EarlyZTotalPrims:  s.earlyZTotalPrims,
		IndirectGroups:    s.indirectOutGroups(),
		PrimIndices:       s.indirectOutIndices(),
		PrimDepths:        s.indirectOutDepths(),
		IndirectDirty:     indirectDirty,
		Transforms3D:      transforms3DOut,
		Transforms3DDirty: transforms3DDirty,
		CustomBindings:    s.customBinds.Entries(),
		Passes:            passesOut,
		PassOps:           passOpsOut,
		CachedLayers:      s.tileCacheOutLayers(),
		CompositorLayers:  s.compLayers,
		DamageRects:       damageRects,
		DamageUnion:       damageUnion,
		FullDamage:        fullDamage,
		Stats: CompileStats{
			LiveChunks:      slabStats.LiveChunks,
			LivePrimitives:  slabStats.LivePrimitives,
			VisibleChunks:   len(s.chunkOrder),
			BatchCount:      len(s.batches),
			PromotedLayers:  len(s.compLayers),
			DirtyPrimitives: sumSlabDirty(slabDirty),
			DirtyParams:     sumParamDirty(paramDirty),
			DamageRectCount:  len(damageRects),
			ClipTiers:        s.clipTiers,
			EarlyZSkipReason: s.earlyZSkipReason,
			TileCacheHits:    s.tileCacheHits,
			TileCacheMisses:  s.tileCacheMisses,
		},
	}
	s.prevHasPasses = s.hasPasses
	s.prevLayerVer = s.layers.Version()
	s.prevParamVer = s.params.Version()
	s.prevBrushVer = s.brushes.Version()
	s.prevCurveVer = s.curves.Version()
	s.prevCustomBindVer = s.customBinds.Version()
	s.prevSlabVer = slabStats.Version
	s.prevSuppressedSeq = s.suppressedSeq
	s.hasCompiled = true
	return &s.plan
}

// LastPlan returns the Scene's latest compiled FramePlan without copying
// slices or draining dirty spans, or nil before the first Compile call.
func (s *Scene) LastPlan() *FramePlan {
	if s == nil || !s.hasCompiled {
		return nil
	}
	return &s.plan
}

// SnapshotPlan returns a read-only full-frame FramePlan shallow copy of the most
// recently compiled scene without draining dirty spans or advancing DamageTracker.
func (s *Scene) SnapshotPlan(viewport image.Rectangle, scale float32) (FramePlan, bool) {
	if s == nil || !s.hasCompiled {
		return FramePlan{}, false
	}
	plan := s.plan
	if !viewport.Empty() {
		plan.Viewport = viewport
	}
	if scale > 0 {
		plan.Scale = scale
	}
	plan.BufferAge = 0
	plan.FullDamage = true
	plan.DamageUnion = plan.Viewport
	s.fullDamageBuf[0] = plan.Viewport
	plan.DamageRects = s.fullDamageBuf[:1]
	return plan, true
}

func (s *Scene) collectLayerDirtySpans(n int) []ParamRange {
	out := s.layerDirtySpans[:0]
	var cur ParamRange
	hasCur := false
	for i := range n {
		dirty := !s.hasCompiled || i >= len(s.prevLayers) || s.resolvedLayers[i] != s.prevLayers[i]
		if dirty {
			if !hasCur {
				cur = ParamRange{Start: uint32(i), Count: 1}
				hasCur = true
			} else {
				cur.Count++
			}
		} else if hasCur {
			out = append(out, cur)
			hasCur = false
		}
	}
	if hasCur {
		out = append(out, cur)
	}
	s.layerDirtySpans = out
	return out
}

func growSlice[T any](s []T, n int) []T {
	if cap(s) < n {
		return make([]T, n)
	}
	return s[:n]
}

func growCopySlice[T any](s []T, n int) []T {
	oldLen := len(s)
	if cap(s) < n {
		grown := make([]T, n)
		copy(grown, s)
		return grown
	}
	s = s[:n]
	if n > oldLen {
		clear(s[oldLen:n])
	}
	return s
}

func growClearSlice[T any](s []T, n int) []T {
	s = growSlice(s, n)
	clear(s)
	return s
}

func growFillSlice[T any](s []T, n int, v T) []T {
	s = growSlice(s, n)
	for i := range s {
		s[i] = v
	}
	return s
}

func sumSlabDirty(ranges []SlabRange) int {
	total := 0
	for _, r := range ranges {
		total += int(r.Count)
	}
	return total
}

func sumParamDirty(ranges []ParamRange) int {
	total := 0
	for _, r := range ranges {
		total += int(r.Count)
	}
	return total
}
