package scene

import (
	"cmp"
	"image"
	"math"
	"slices"

	"github.com/ekesti/etch/gfx/atlas"
	"github.com/ekesti/etch/gfx/geom"
)

// DrawBatch flags packed in DrawBatch.Flags.
const (
	BatchFlag3D uint8 = 1 << 0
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
)

// CompileStats summarizes scene complexity, batching, and incremental churn
// observed during FramePlan compilation.
type CompileStats struct {
	LiveChunks      int
	LivePrimitives  int
	VisibleChunks   int
	BatchCount      int
	PromotedLayers  int
	DirtyPrimitives int
	DirtyParams     int
	DamageRectCount int
	ClipTiers       [4]uint16 // [Scissor, RoundedSDF, Stencil, A8Mask]
}

// FramePlan holds the compiled per-frame draw plan, GPU upload ranges,
// promoted OS compositor layers, and buffer-age damage rects. Slices alias
// Scene-owned scratch storage until the next Compile call.
type FramePlan struct {
	Viewport          image.Rectangle
	Scale             float32
	BufferAge         int
	LayersVersion     uint64
	LayersResolveSeq  uint64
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
	SlabDirty         []SlabRange
	ParamDirty        []ParamRange
	BrushDirty        []ParamRange
	LayerDirty        []ParamRange
	LayersDirty       bool
	ClipsDirty        bool
	StopsDirty        bool
	SlabReallocated   bool
	Batches           []DrawBatch
	Transforms3D      []Transform3DGPU
	Transforms3DDirty bool
	Passes            []PassNode
	PassOps           []PassOp
	CompositorLayers  []geom.CompositorLayer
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
	slabVer := s.slab.Stats().Version
	if s.hasCompiled &&
		viewport == s.prevViewport &&
		scale == s.prevScale &&
		layerVer == s.prevLayerVer &&
		paramVer == s.prevParamVer &&
		brushVer == s.prevBrushVer &&
		slabVer == s.prevSlabVer &&
		len(s.pendingRemovals) == 0 &&
		!s.damage.HasPending() {
		s.damage.CommitFrame()
		rawRects, rawFull := s.damage.DamageForBufferAge(bufferAge)
		damageRects, damageUnion, fullDamage := s.finalizeDamage(viewport, rawRects, rawFull)
		s.plan.BufferAge = bufferAge
		s.plan.LayersVersion = layerVer
		s.plan.LayersResolveSeq = s.layersResolveSeq
		s.plan.LayerOrderSeq = s.layerOrderSeq
		s.plan.Flags = s.planFlags
		s.plan.SlabDirty = nil
		s.plan.ParamDirty = nil
		s.plan.BrushDirty = nil
		s.plan.LayerDirty = nil
		s.plan.LayersDirty = false
		s.plan.ClipsDirty = false
		s.plan.StopsDirty = false
		s.plan.Transforms3DDirty = false
		s.plan.SlabReallocated = false
		s.plan.DamageRects = damageRects
		s.plan.DamageUnion = damageUnion
		s.plan.FullDamage = fullDamage
		s.plan.Stats.DirtyPrimitives = 0
		s.plan.Stats.DirtyParams = 0
		s.plan.Stats.DamageRectCount = len(damageRects)
		return &s.plan
	}

	vpOrScaleChanged := viewport != s.prevViewport || scale != s.prevScale
	s.damage.SetViewport(viewport)
	if vpOrScaleChanged {
		if scale != s.prevScale {
			s.damage.ResetHistory()
		}
		s.damage.MarkFull()
		s.prevViewport = viewport
		s.prevScale = scale
	}

	structDirty := s.layers.StructureDirty()
	if !s.hasCompiled || structDirty {
		s.rebuildLayerOrder()
	}

	nLayers := s.layers.Len()
	dirtyParamMask := s.params.DirtyMask()
	hasAnyDirtyParam := (dirtyParamMask[0] | dirtyParamMask[1]) != 0
	needResolveLayers := !s.hasCompiled || structDirty || layerVer != s.prevLayerVer ||
		len(s.prevLayers) != nLayers ||
		(s.layers.HasLayerParams() && hasAnyDirtyParam) ||
		s.prevHasPasses || s.hasPasses || vpOrScaleChanged

	layersDirty := false
	var clipTiersChanged, promotedDirty, passGraphDirty bool
	var clipTiers [4]uint16
	if needResolveLayers {
		s.ensureLayerScratch(nLayers)
		layersDirty = len(s.prevLayers) != nLayers || structDirty
		clipTiersChanged, promotedDirty, passGraphDirty, clipTiers = s.resolveLayers(scale, dirtyParamMask, &layersDirty)
	}

	// Drain chunk removals before scanning live chunks and blur expansion.
	hadRemovals := len(s.pendingRemovals) > 0
	for _, rem := range s.pendingRemovals {
		s.damage.AddRect(rem, scale)
	}
	s.pendingRemovals = s.pendingRemovals[:0]

	needRebuildOrder := !s.hasCompiled || structDirty || s.slab.orderDirty
	visibilityChanged := s.gatherChunkDamageAndOrder(scale, dirtyParamMask, needRebuildOrder, needResolveLayers)
	if !promotedDirty && s.layers.HasPromoted() && needResolveLayers {
		for _, id := range s.layerOrder {
			if s.layers.slots[id].desc.Flags&LayerPromoted != 0 && s.layerChunks[id] != s.prevLayerChunks[id] {
				promotedDirty = true
				break
			}
		}
	}
	needSort := needRebuildOrder || visibilityChanged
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
	} else {
		if s.prevHasPasses {
			s.clearPrevPassesAndDamage()
			s.passes = s.passes[:0]
			s.passOps = s.passOps[:0]
		}
		if needSort || s.slab.batchMetaDirty || clipTiersChanged || s.prevHasPasses || passGraphDirty {
			s.emitBatches()
		}
	}
	if len(s.transforms3D) > 0 {
		s.planFlags |= PlanHasTransform3D
	} else {
		s.planFlags &^= PlanHasTransform3D
	}

	s.damage.ExpandForBlur(s.blurRegions)
	s.damage.CommitFrame()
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
	stopsDirty := !s.hasCompiled || s.brushes.DrainStopsDirty()
	s.slab.ClearDirty()
	s.layers.ClearDirty()

	prims := s.slab.Primitives()
	if needResolveLayers {
		if cap(s.prevLayers) < nLayers {
			s.prevLayers = make([]LayerGPU, nLayers)
		} else {
			s.prevLayers = s.prevLayers[:nLayers]
		}
		copy(s.prevLayers, s.resolvedLayers[:nLayers])

		if cap(s.prevLayerZ) < nLayers {
			s.prevLayerZ = make([]int32, nLayers)
		} else {
			s.prevLayerZ = s.prevLayerZ[:nLayers]
		}
		copy(s.prevLayerZ, s.layerZ[:nLayers])

		if cap(s.prevLayerClipNode) < nLayers {
			s.prevLayerClipNode = make([]ClipNodeGPU, nLayers)
		} else {
			s.prevLayerClipNode = s.prevLayerClipNode[:nLayers]
		}
		copy(s.prevLayerClipNode, s.layerClipNode[:nLayers])

		if cap(s.prevLayerHasClip) < nLayers {
			s.prevLayerHasClip = make([]bool, nLayers)
		} else {
			s.prevLayerHasClip = s.prevLayerHasClip[:nLayers]
		}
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
		SlabDirty:         slabDirty,
		ParamDirty:        paramDirty,
		BrushDirty:        brushDirty,
		LayerDirty:        layerDirtySpans,
		LayersDirty:       layersDirty,
		ClipsDirty:        clipsDirty,
		StopsDirty:        stopsDirty,
		SlabReallocated:   slabReallocated,
		Batches:           s.batches,
		Transforms3D:      transforms3DOut,
		Transforms3DDirty: transforms3DDirty,
		Passes:            passesOut,
		PassOps:           passOpsOut,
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
			DamageRectCount: len(damageRects),
			ClipTiers:       clipTiers,
		},
	}
	s.prevHasPasses = s.hasPasses
	s.prevLayerVer = s.layers.Version()
	s.prevParamVer = s.params.Version()
	s.prevBrushVer = s.brushes.Version()
	s.prevSlabVer = slabStats.Version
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

func (s *Scene) ensureLayerScratch(n int) {
	if cap(s.resolvedLayers) < n {
		s.resolvedLayers = make([]LayerGPU, n)
	} else {
		s.resolvedLayers = s.resolvedLayers[:n]
	}
	clear(s.resolvedLayers)

	if cap(s.layerInMotion) < n {
		s.layerInMotion = make([]bool, n)
	} else {
		s.layerInMotion = s.layerInMotion[:n]
	}
	clear(s.layerInMotion)

	if cap(s.layerDirty) < n {
		s.layerDirty = make([]bool, n)
	} else {
		s.layerDirty = s.layerDirty[:n]
	}
	clear(s.layerDirty)

	if cap(s.prevLayerChunks) < n {
		s.prevLayerChunks = make([]geom.RectF, n)
	} else {
		s.prevLayerChunks = s.prevLayerChunks[:n]
	}
	clear(s.prevLayerChunks)
	copy(s.prevLayerChunks, s.layerChunks)

	if cap(s.layerChunks) < n {
		s.layerChunks = make([]geom.RectF, n)
	} else {
		s.layerChunks = s.layerChunks[:n]
	}
	clear(s.layerChunks)

	if cap(s.clipHead) < n {
		s.clipHead = make([]uint16, n)
	} else {
		s.clipHead = s.clipHead[:n]
	}
	for i := range s.clipHead {
		s.clipHead[i] = ClipNodeNone
	}

	if cap(s.layerClipNode) < n {
		s.layerClipNode = make([]ClipNodeGPU, n)
	} else {
		s.layerClipNode = s.layerClipNode[:n]
	}
	clear(s.layerClipNode)

	if cap(s.layerHasClip) < n {
		s.layerHasClip = make([]bool, n)
	} else {
		s.layerHasClip = s.layerHasClip[:n]
	}
	clear(s.layerHasClip)

	if cap(s.layerClipDirty) < n {
		s.layerClipDirty = make([]bool, n)
	} else {
		s.layerClipDirty = s.layerClipDirty[:n]
	}
	clear(s.layerClipDirty)
}

func (s *Scene) rebuildLayerOrder() {
	s.layerOrderSeq++
	n := s.layers.Len()
	if cap(s.layerVisited) < n {
		s.layerVisited = make([]uint8, n)
	} else {
		s.layerVisited = s.layerVisited[:n]
	}
	clear(s.layerVisited)

	if cap(s.layerParent) < n {
		s.layerParent = make([]LayerID, n)
	} else {
		s.layerParent = s.layerParent[:n]
	}
	clear(s.layerParent)

	if cap(s.layerZ) < n {
		s.layerZ = make([]int32, n)
	} else {
		s.layerZ = s.layerZ[:n]
	}
	clear(s.layerZ)

	if cap(s.layerPaintRank) < n {
		s.layerPaintRank = make([]uint16, n)
	} else {
		s.layerPaintRank = s.layerPaintRank[:n]
	}
	clear(s.layerPaintRank)

	if cap(s.firstChild) < n {
		s.firstChild = make([]int32, n)
	} else {
		s.firstChild = s.firstChild[:n]
	}
	for i := range s.firstChild {
		s.firstChild[i] = -1
	}

	if cap(s.nextSibling) < n {
		s.nextSibling = make([]int32, n)
	} else {
		s.nextSibling = s.nextSibling[:n]
	}
	for i := range s.nextSibling {
		s.nextSibling[i] = -1
	}

	// Validate parent chains and break any cycles safely onto root 0.
	slots := s.layers.slots
	s.layerVisited[0] = 2
	s.layerParent[0] = 0
	s.topoIDs = s.topoIDs[:0]

	for i := 1; i < n; i++ {
		if !slots[i].alive {
			continue
		}
		id := LayerID(i)
		s.topoIDs = append(s.topoIDs, id)
		if s.layerVisited[id] == 2 {
			continue
		}
		s.topoPath = s.topoPath[:0]
		cur := id
		var cycleNode LayerID
		hasCycle := false
		for cur != 0 && int(cur) < n && slots[cur].alive {
			state := s.layerVisited[cur]
			if state == 2 {
				break
			}
			if state == 1 {
				cycleNode = cur
				hasCycle = true
				break
			}
			s.layerVisited[cur] = 1
			s.topoPath = append(s.topoPath, cur)
			p := slots[cur].desc.Parent
			if int(p) >= n || !slots[p].alive || p == cur {
				p = 0
			}
			s.layerParent[cur] = p
			cur = p
		}
		if hasCycle {
			s.layerParent[cycleNode] = 0
		}
		for _, node := range s.topoPath {
			s.layerVisited[node] = 2
		}
	}

	// Sort non-root alive IDs by (ZOrder, LayerID) ascending, then prepend in
	// forward order so firstChild lists are descending and DFS pops ascending.
	slices.SortFunc(s.topoIDs, func(a, b LayerID) int {
		za := slots[a].desc.ZOrder
		zb := slots[b].desc.ZOrder
		if za != zb {
			return cmp.Compare(za, zb)
		}
		return cmp.Compare(a, b)
	})
	for _, id := range s.topoIDs {
		p := s.layerParent[id]
		s.nextSibling[id] = s.firstChild[p]
		s.firstChild[p] = int32(id)
	}

	s.layerOrder = s.layerOrder[:0]
	s.dfsStack = append(s.dfsStack[:0], 0)
	for len(s.dfsStack) > 0 {
		top := len(s.dfsStack) - 1
		u := s.dfsStack[top]
		s.dfsStack = s.dfsStack[:top]

		rank := len(s.layerOrder)
		s.layerZ[u] = int32(rank)
		s.layerPaintRank[u] = uint16(min(rank, math.MaxUint16))
		s.layerOrder = append(s.layerOrder, u)

		for c := s.firstChild[u]; c != -1; c = s.nextSibling[c] {
			s.dfsStack = append(s.dfsStack, LayerID(c))
		}
	}
}

func (s *Scene) ensure3DScratch(n int) {
	if cap(s.worldMat4) < n {
		s.worldMat4 = make([][16]float32, n)
	} else {
		s.worldMat4 = s.worldMat4[:n]
	}
	clear(s.worldMat4)
	if cap(s.layerHas3DTree) < n {
		s.layerHas3DTree = make([]bool, n)
	} else {
		s.layerHas3DTree = s.layerHas3DTree[:n]
	}
	clear(s.layerHas3DTree)
}

func (s *Scene) resolveLayers(scale float32, dirtyParamMask [2]uint64, layersDirty *bool) (clipTiersChanged, promotedDirty, passGraphDirty bool, clipTiers [4]uint16) {
	slots := s.layers.slots
	hasPromotedNow := len(s.compLayers) > 0
	s.clips = s.clips[:0]
	s.transforms3D = s.transforms3D[:0]

	has3DCandidate := s.layers.active3DCount > 0
	if has3DCandidate {
		s.ensure3DScratch(len(slots))
	}

	hasPassCandidate := s.prevHasPasses
	if !hasPassCandidate {
		for _, id := range s.layerOrder {
			if id == 0 {
				continue
			}
			desc := slots[id].desc
			if desc.Flags&LayerIsolate != 0 || desc.Blend != BlendNormal || desc.MaskMode != MaskNone || desc.BlurRadius > 0 || desc.BlurParam != 0 {
				hasPassCandidate = true
				break
			}
		}
	}
	s.hasPasses = false
	if hasPassCandidate {
		s.ensurePassScratch(len(slots))
		s.resolveMaskRoots()
	}

	for _, id := range s.layerOrder {
		slot := &slots[id]
		desc := slot.desc
		parentID := s.layerParent[id]
		var pGPU LayerGPU
		if id != 0 {
			pGPU = s.resolvedLayers[parentID]
		}

		visible := desc.Flags&LayerVisible != 0
		if hasPassCandidate {
			if id != 0 {
				visible = visible && s.layerRenderVisible[parentID]
				if s.isMaskRoot[id] {
					s.inMaskSubtree[id] = id
				} else {
					s.inMaskSubtree[id] = s.inMaskSubtree[parentID]
				}
			}
		} else if id != 0 {
			visible = visible && pGPU.Visible()
		}

		wt := desc.Transform
		if id != 0 {
			wt = MulTransform(pGPU.Transform, desc.Transform)
		}

		inMotion := desc.Flags&LayerInMotion != 0
		if id != 0 && s.layerInMotion[parentID] {
			inMotion = true
		}
		s.layerInMotion[id] = inMotion

		var flags uint16
		if visible {
			flags |= LayerGPUFlagVisible
		}
		if desc.Flags&LayerIsolate != 0 {
			flags |= LayerGPUFlagIsolate
		}

		is3D := false
		var worldM [16]float32
		if has3DCandidate {
			own3D := int(id) < len(s.layers.has3D) && s.layers.has3D[id]
			parent3D := id != 0 && s.layerHas3DTree[parentID]
			is3D = own3D || parent3D
			s.layerHas3DTree[id] = is3D
			if is3D {
				parentM := IdentityMat4()
				if id != 0 {
					if parent3D {
						parentM = s.worldMat4[parentID]
					} else {
						parentM = FromTransform2D(pGPU.Transform)
					}
				}
				localM := FromTransform2D(desc.Transform)
				if own3D {
					localM = MulMat4(localM, s.layers.transforms3D[id])
				}
				worldM = MulMat4(parentM, localM)
				s.worldMat4[id] = worldM
				flags |= LayerGPUFlagTransform3D
				if desc.Flags&LayerBackfaceCull != 0 {
					flags |= LayerGPUFlagBackfaceCull
				}
			}
		}

		if !is3D && !inMotion && desc.Flags&LayerSnapOnSettle != 0 && IsAxisAligned(wt) {
			if scale > 0 {
				inv := float64(scale)
				wt[4] = float32(math.Round(float64(wt[4])*inv) / inv)
				wt[5] = float32(math.Round(float64(wt[5])*inv) / inv)
			}
			flags |= LayerGPUFlagSnapText
		}

		op := desc.Opacity
		if id != 0 && (!hasPassCandidate || !s.isMaskRoot[id]) {
			op *= pGPU.Opacity
		}
		opacityParamDirty := false
		if desc.OpacityParam != 0 {
			if e, ok := s.params.Get(desc.OpacityParam); ok {
				op *= e.Scalars[0]
			}
			opacityParamDirty = s.params.IsDirty(desc.OpacityParam)
		}
		if op < 0 {
			op = 0
		} else if op > 1 {
			op = 1
		}
		if hasPassCandidate {
			if !visible || op <= 0 {
				visible = false
				op = 0
				flags &^= LayerGPUFlagVisible
			}
			s.layerRenderVisible[id] = visible

			blurR, blurParamDirty := s.resolveLayerBlur(desc)
			m := desc.MaskLayer
			hasValidMask := id != 0 && visible && desc.MaskMode != MaskNone &&
				m != 0 && m != id && int(m) < len(slots) && slots[m].alive &&
				s.inMaskSubtree[id] != m

			var pMeta layerPassMeta
			if id != 0 && s.isMaskRoot[id] {
				pMeta = layerPassMeta{
					kind:       PassMask,
					ownsPass:   true,
					opacity:    1.0,
					blurRadius: blurR,
				}
				if hasValidMask {
					s.layerMaskTarget[id] = m
					pMeta.maskLayer = m
					pMeta.maskMode = desc.MaskMode
				}
				s.hasPasses = true
				if !visible {
					pMeta.opacity = 0
				}
			} else if id != 0 && visible && (desc.Flags&LayerIsolate != 0 || desc.Blend != BlendNormal || hasValidMask || blurR > 0) {
				kind := PassIsolate
				if blurR > 0 {
					kind = PassBlur
				}
				pMeta = layerPassMeta{
					kind:       kind,
					ownsPass:   true,
					blend:      desc.Blend,
					opacity:    op,
					blurRadius: blurR,
				}
				if hasValidMask {
					s.layerMaskTarget[id] = m
					pMeta.maskLayer = m
					pMeta.maskMode = desc.MaskMode
				}
				s.hasPasses = true
				op = 1.0
				flags |= LayerGPUFlagIsolate
			}
			if id != 0 {
				s.layerPassMeta[id] = pMeta
				if int(id) >= len(s.prevLayerPassMeta) || s.prevLayerPassMeta[id] != pMeta || blurParamDirty {
					s.layerPassDirty[id] = true
					passGraphDirty = true
				}
			}
		}

		var tier ClipTier
		var clipBounds, clipRadii [4]float32
		var clipAux, clipHead uint16
		var hasChain, hasClipNode bool
		var clipNode ClipNodeGPU
		if is3D {
			xformIdx := len(s.transforms3D)
			s.transforms3D = append(s.transforms3D, BuildTransform3DGPU(worldM))
			wt = Transform2D{float32(xformIdx), 0, 0, 1, 0, 0}
			tier, clipBounds, clipRadii, clipAux, hasChain, clipHead = s.resolveLayerClip3D(id, desc, worldM, pGPU)
		} else {
			tier, clipBounds, clipRadii, clipAux, hasChain, clipHead, hasClipNode, clipNode = s.resolveLayerClip(id, desc, wt, pGPU)
		}
		s.clipHead[id] = clipHead
		s.layerHasClip[id] = hasClipNode
		s.layerClipNode[id] = clipNode
		flags |= uint16(tier) & LayerGPUClipTierMask
		if hasChain {
			flags |= LayerGPUFlagHasClipChain
		}
		if clipNode.Flags&ClipNodeFlagSquircle != 0 ||
			(!hasClipNode && id != 0 && pGPU.Flags&LayerGPUFlagSquircleClip != 0) ||
			(desc.Flags&LayerClipSquircle != 0 && desc.Flags&(LayerClipRect|LayerClipRounded|LayerClipA8Mask) == 0) {
			flags |= LayerGPUFlagSquircleClip
		}
		if visible && op > 0 && tier >= ClipScissor && tier <= ClipA8Mask &&
			(hasChain || (clipBounds[2] > 0 && clipBounds[3] > 0)) {
			clipTiers[tier-ClipScissor]++
		}

		gpu := LayerGPU{
			Transform:  wt,
			ClipBounds: clipBounds,
			ClipRadii:  clipRadii,
			Opacity:    op,
			Flags:      flags,
			ClipAux:    clipAux,
		}
		s.resolvedLayers[id] = gpu

		changed := int(id) >= len(s.prevLayers) || gpu != s.prevLayers[id]
		rankChanged := s.hasCompiled && (int(id) >= len(s.prevLayerZ) || s.layerZ[id] != s.prevLayerZ[id])
		ownClipChanged := !s.hasCompiled || int(id) >= len(s.prevLayerHasClip) ||
			hasClipNode != s.prevLayerHasClip[id] ||
			(hasClipNode && clipNode != s.prevLayerClipNode[id])
		clipChainChanged := ownClipChanged || (id != 0 && s.layerClipDirty[parentID])
		s.layerClipDirty[id] = clipChainChanged
		if int(id) >= len(s.prevLayers) || gpu.ClipTier() != s.prevLayers[id].ClipTier() || gpu.IsTransform3D() != s.prevLayers[id].IsTransform3D() {
			clipTiersChanged = true
		}
		tree3DDirty := is3D && (slot.dirty || (id != 0 && s.layerHas3DTree[parentID] && s.layerDirty[parentID]))
		if changed || slot.dirty || tree3DDirty || opacityParamDirty || rankChanged || (s.hasCompiled && clipChainChanged) {
			s.layerDirty[id] = true
			if desc.Flags&LayerPromoted != 0 || hasPromotedNow {
				promotedDirty = true
			}
			if changed || opacityParamDirty || rankChanged || (s.hasCompiled && clipChainChanged) {
				*layersDirty = true
			}
		}
	}
	if hasPassCandidate {
		rootMeta := layerPassMeta{
			kind:     PassRoot,
			ownsPass: s.hasPasses,
			opacity:  1.0,
		}
		s.layerPassMeta[0] = rootMeta
		if len(s.prevLayerPassMeta) == 0 || s.prevLayerPassMeta[0] != rootMeta {
			s.layerPassDirty[0] = true
			passGraphDirty = true
		}
	}
	return clipTiersChanged, promotedDirty, passGraphDirty, clipTiers
}

func (s *Scene) resolveLayerClip3D(id LayerID, desc LayerDesc, worldM [16]float32, pGPU LayerGPU) (tier ClipTier, bounds, radii [4]float32, aux uint16, hasChain bool, head uint16) {
	parentHead := ClipNodeNone
	var pTier ClipTier
	var pRect geom.RectF
	if id != 0 {
		parentHead = s.clipHead[s.layerParent[id]]
		pTier = pGPU.ClipTier()
		pRect = arrToRect(pGPU.ClipBounds)
		if pTier != ClipNone && (pRect.W <= 0 || pRect.H <= 0) {
			return ClipScissor, [4]float32{}, [4]float32{}, 0, pGPU.HasClipChain(), parentHead
		}
	}
	hasA8 := desc.Flags&LayerClipA8Mask != 0
	hasRounded := desc.Flags&(LayerClipRounded|LayerClipSquircle) != 0
	hasRect := desc.Flags&LayerClipRect != 0
	if !hasA8 && !hasRounded && !hasRect {
		if id == 0 {
			return ClipNone, [4]float32{}, [4]float32{}, 0, false, ClipNodeNone
		}
		return pTier, pGPU.ClipBounds, pGPU.ClipRadii, pGPU.ClipAux, pGPU.HasClipChain(), parentHead
	}
	wc, ok := ProjectRect(worldM, desc.ClipBounds)
	if !ok {
		return ClipScissor, [4]float32{}, [4]float32{}, 0, id != 0 && pGPU.HasClipChain(), parentHead
	}
	if pTier != ClipNone && pRect.W > 0 && pRect.H > 0 {
		wc = intersectRectF(wc, pRect)
	}
	if hasA8 {
		return ClipA8Mask, rectToArr(wc), [4]float32{}, desc.ClipMaskSlot, id != 0 && pGPU.HasClipChain(), parentHead
	}
	return ClipScissor, rectToArr(wc), [4]float32{}, pGPU.ClipAux, id != 0 && pGPU.HasClipChain(), parentHead
}

func (s *Scene) resolveLayerClip(id LayerID, desc LayerDesc, wt Transform2D, pGPU LayerGPU) (tier ClipTier, bounds, radii [4]float32, aux uint16, hasChain bool, head uint16, hasNode bool, node ClipNodeGPU) {
	tier, bounds, radii, aux = classifyLayerClip(id, desc, wt, pGPU)
	hasA8 := desc.Flags&LayerClipA8Mask != 0
	hasRounded := desc.Flags&(LayerClipRounded|LayerClipSquircle) != 0
	hasRect := desc.Flags&LayerClipRect != 0
	var nodeFlags uint16
	if desc.Flags&LayerClipSquircle != 0 {
		nodeFlags |= ClipNodeFlagSquircle
	}
	parentHead := ClipNodeNone
	if id != 0 {
		parentHead = s.clipHead[s.layerParent[id]]
	}
	if !hasA8 && !hasRounded && !hasRect {
		if id != 0 && pGPU.HasClipChain() {
			return tier, bounds, radii, parentHead, true, parentHead, false, ClipNodeGPU{}
		}
		return tier, bounds, radii, aux, false, parentHead, false, ClipNodeGPU{}
	}
	nodeTier := ClipScissor
	switch {
	case hasA8:
		nodeTier = ClipA8Mask
	case hasRounded:
		nodeTier = ClipRoundedSDF
	}
	if nodeTier == ClipScissor && IsAxisAligned(wt) &&
		(parentHead == ClipNodeNone || (!pGPU.HasClipChain() && pGPU.ClipTier() == ClipScissor)) {
		node = ClipNodeGPU{
			InvXform:    IdentityTransform(),
			Bounds:      bounds,
			ParentIndex: ClipNodeNone,
			Tier:        uint16(ClipScissor),
		}
		idx := uint16(len(s.clips))
		s.clips = append(s.clips, node)
		return tier, bounds, radii, aux, false, idx, true, node
	}
	inv, okInv := InvertTransform(wt)
	node = ClipNodeGPU{
		InvXform:    inv,
		Bounds:      rectToArr(desc.ClipBounds),
		Radii:       desc.ClipRadii,
		ParentIndex: parentHead,
		Tier:        uint16(nodeTier),
		Aux:         desc.ClipMaskSlot,
		Flags:       nodeFlags,
	}
	idx := uint16(len(s.clips))
	s.clips = append(s.clips, node)
	head = idx
	if okInv && (parentHead != ClipNodeNone || !IsAxisAligned(wt)) {
		return tier, bounds, radii, head, true, head, true, node
	}
	return tier, bounds, radii, aux, false, head, true, node
}

func classifyLayerClip(id LayerID, desc LayerDesc, wt Transform2D, pGPU LayerGPU) (ClipTier, [4]float32, [4]float32, uint16) {
	hasA8 := desc.Flags&LayerClipA8Mask != 0
	hasRounded := desc.Flags&(LayerClipRounded|LayerClipSquircle) != 0
	hasRect := desc.Flags&LayerClipRect != 0

	var pTier ClipTier
	var pRect geom.RectF
	if id != 0 {
		pTier = pGPU.ClipTier()
		pRect = arrToRect(pGPU.ClipBounds)
		if pTier != ClipNone && (pRect.W <= 0 || pRect.H <= 0) {
			return ClipScissor, [4]float32{}, [4]float32{}, 0
		}
	}

	if !hasA8 && !hasRounded && !hasRect {
		if id == 0 {
			return ClipNone, [4]float32{}, [4]float32{}, 0
		}
		return pTier, pGPU.ClipBounds, pGPU.ClipRadii, pGPU.ClipAux
	}

	if hasA8 {
		var bounds [4]float32
		if desc.ClipBounds.W > 0 && desc.ClipBounds.H > 0 {
			wc := TransformRect(wt, desc.ClipBounds)
			if pTier != ClipNone && pRect.W > 0 && pRect.H > 0 {
				wc = intersectRectF(wc, pRect)
			}
			bounds = rectToArr(wc)
		} else if id != 0 {
			bounds = pGPU.ClipBounds
		}
		return ClipA8Mask, bounds, scaleRadii(desc.ClipRadii, wt), desc.ClipMaskSlot
	}

	axisAligned := IsAxisAligned(wt)
	wc := TransformRect(wt, desc.ClipBounds)

	if hasRounded {
		radii := scaleRadii(desc.ClipRadii, wt)
		if !axisAligned || (id != 0 && (pTier == ClipRoundedSDF || pTier == ClipStencil || pTier == ClipA8Mask)) {
			if pTier != ClipNone && pRect.W > 0 && pRect.H > 0 {
				wc = intersectRectF(wc, pRect)
			}
			return ClipStencil, rectToArr(wc), radii, 0
		}
		if pTier == ClipScissor && pRect.W > 0 && pRect.H > 0 && !rectContains(pRect, wc) {
			wc = intersectRectF(wc, pRect)
			return ClipStencil, rectToArr(wc), radii, 0
		}
		return ClipRoundedSDF, rectToArr(wc), radii, 0
	}

	// LayerClipRect only.
	if !axisAligned {
		if pTier != ClipNone && pRect.W > 0 && pRect.H > 0 {
			wc = intersectRectF(wc, pRect)
		}
		return ClipStencil, rectToArr(wc), [4]float32{}, 0
	}
	if pTier == ClipNone || pTier == ClipScissor {
		if pTier == ClipScissor && pRect.W > 0 && pRect.H > 0 {
			wc = intersectRectF(wc, pRect)
		}
		return ClipScissor, rectToArr(wc), [4]float32{}, 0
	}
	if pRect.W > 0 && pRect.H > 0 && rectContains(wc, pRect) {
		return pTier, pGPU.ClipBounds, pGPU.ClipRadii, pGPU.ClipAux
	}
	if pRect.W > 0 && pRect.H > 0 {
		wc = intersectRectF(wc, pRect)
	}
	if pTier == ClipA8Mask {
		return ClipA8Mask, rectToArr(wc), [4]float32{}, pGPU.ClipAux
	}
	return ClipStencil, rectToArr(wc), [4]float32{}, 0
}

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
		return sh, 0, atlas.PageID(p.AuxID)
	default:
		// ShaderSDF and ShaderBackdropBlur sample no external texture/atlas page.
		return sh, 0, 0
	}
}

func (s *Scene) appendBatch(layer LayerID, clip ClipTier, flags uint8, start, count uint32, sh ShaderClass, ak AtlasKind, ap atlas.PageID) {
	s.appendBatchBounded(0, layer, clip, flags, start, count, sh, ak, ap)
}

func (s *Scene) appendBatchBounded(minBatchIdx int, layer LayerID, clip ClipTier, flags uint8, start, count uint32, sh ShaderClass, ak AtlasKind, ap atlas.PageID) {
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
	}

	if n := len(s.batches); n > minBatchIdx && sh != ShaderBackdropBlur {
		prev := &s.batches[n-1]
		if prev.Range.Start+prev.Range.Count == start &&
			prev.Shader == sh &&
			prev.Clip == clip &&
			prev.AtlasKind == ak &&
			prev.AtlasPage == ap &&
			prev.Flags == flags &&
			((clip == ClipNone && flags == 0) || prev.LayerID == layer) {
			prev.Range.Count += count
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
}

func (s *Scene) emitBatches() {
	s.batches = s.batches[:0]
	s.planFlags = 0
	prims := s.slab.prims
	slots := s.slab.slots
	for _, idx := range s.chunkOrder {
		sl := &slots[idx]
		if sl.count == 0 {
			continue
		}
		layer := s.resolvedLayers[sl.layer]
		clip := layer.ClipTier()
		if clip != ClipNone && (layer.ClipBounds[2] <= 0 || layer.ClipBounds[3] <= 0) {
			continue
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
		is3D := bflags&BatchFlag3D != 0
		runStart := sl.start
		runShader, runKind, runPage := normalizeBatchKey(prims[runStart], is3D)
		end := sl.start + sl.count
		for i := runStart + 1; i < end; i++ {
			sh, ak, ap := normalizeBatchKey(prims[i], is3D)
			if sh == ShaderBackdropBlur || runShader == ShaderBackdropBlur || sh != runShader || ak != runKind || ap != runPage {
				s.appendBatch(sl.layer, clip, bflags, runStart, i-runStart, runShader, runKind, runPage)
				runStart = i
				runShader = sh
				runKind = ak
				runPage = ap
			}
		}
		s.appendBatch(sl.layer, clip, bflags, runStart, end-runStart, runShader, runKind, runPage)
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
			flags |= geom.CompositorFlagClipped
			clipRect = arrToRect(gpu.ClipBounds)
		}
		clipRadius := max(gpu.ClipRadii[0], gpu.ClipRadii[1], gpu.ClipRadii[2], gpu.ClipRadii[3])
		if clipRadius > 0 {
			flags |= geom.CompositorFlagRounded
		}
		s.compLayers = append(s.compLayers, geom.CompositorLayer{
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

func scaleRadii(r [4]float32, wt Transform2D) [4]float32 {
	if !IsAxisAligned(wt) {
		return r
	}
	s := min(wt[0], wt[3])
	if s == 1 {
		return r
	}
	return [4]float32{r[0] * s, r[1] * s, r[2] * s, r[3] * s}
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
