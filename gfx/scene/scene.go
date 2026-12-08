package scene

import (
	"github.com/ekesti/etch/gfx/geom"
	"image"
)

type pendingRemoval struct {
	rect  geom.RectF
	layer LayerID
}

// Scene coordinates the retained LayerTable, ParamTable, primitive Slab, and
// multi-buffered DamageTracker, compiling them into a reused FramePlan with
// zero heap allocations in steady state.
type Scene struct {
	layers       *LayerTable
	params       *ParamTable
	brushes      *BrushTable
	curves       *CurveTable
	customBinds  *CustomBindingTable
	slab         *Slab
	damage       *DamageTracker
	appDamage    *DamageTracker
	overlayLayer LayerID

	prevLayers        []LayerGPU
	resolvedLayers    []LayerGPU
	layerUnsnappedWT  []Transform2D
	prevClips         []ClipNodeGPU
	clips             []ClipNodeGPU
	clipHead          []uint16
	layerClipNode     []ClipNodeGPU
	prevLayerClipNode []ClipNodeGPU
	layerHasClip      []bool
	prevLayerHasClip  []bool
	layerClipDirty    []bool
	layerInMotion     []bool
	layerDirty        []bool
	layerDirtySpans   []ParamRange
	layerZ            []int32
	prevLayerZ        []int32
	layerPaintRank    []uint16
	layerParent       []LayerID
	layerVisited      []uint8
	layerOrder        []LayerID
	layerChunks       []geom.RectF
	prevLayerChunks   []geom.RectF

	// Reusable scratch buffers for cycle-safe topological sort.
	topoPath    []LayerID
	topoIDs     []LayerID
	firstChild  []int32
	nextSibling []int32
	dfsStack    []LayerID

	blurRegions          []BlurRegion
	chunkOrder           []uint32
	layerGrids           []layerSpatialGrid
	layerVis             [][]uint32
	visListIdx           []int32
	visLayer             []LayerID
	visitStamp           []uint32
	visitEpoch           uint32
	pendingRemovals      []pendingRemoval
	batches              []DrawBatch
	batchBounds          []geom.RectF
	earlyZBatches        []DrawBatch
	earlyZBatchBounds    []geom.RectF
	earlyZOrders         []uint32
	earlyZOpaque         []DrawBatch
	earlyZOpaqueBounds   []geom.RectF
	earlyZOpaqueOrders   []uint32
	earlyZTrans          []DrawBatch
	earlyZTransBounds    []geom.RectF
	earlyZTransOrders    []uint32
	earlyZTotalPrims     uint32
	prevParamOpaque      []bool
	opaqueLayers         []bool
	hasOpaqueCandidates  bool
	hasOpaqueParamPrims  bool
	indirectGroups       []IndirectGroup
	primIndices          []uint32
	primDepths           []float32
	prevIndirectHash     uint64
	prevIndirectPrims    int
	indirectDirty        bool
	layerPrimCount       []uint32
	layerTileEligible    []bool
	layerLocalBounds     []geom.RectF
	layerContentEpoch    []uint32
	layerContentHash     []uint64
	prevContentHash      []uint64
	layerStableCount     []uint16
	tileCacheFrame       uint64
	layerTileChurn       []uint16
	layerTileLastMut     []uint64
	tileCachedGridVer    []uint64
	tileCachedGridValid  []bool
	tileCachedFullPrims  []uint32
	tileCachedFullBounds []geom.RectF
	tileCachedStructHash []uint64
	tileLayerEpochBump   []bool
	cachedLayers         []CachedLayer
	tileLayerSpanStart   []int32
	tileLayerSpanCount   []uint32
	tileLayerDisqual     []bool
	hasTileCandidates    bool
	tileCachePending     bool
	earlyZSkipReason     string
	tileCacheHits        uint32
	tileCacheMisses      uint32
	stopsEpoch           uint32
	compLayers           []CompositorLayer
	fullDamageBuf        [1]image.Rectangle
	damageOut            []image.Rectangle
	planFlags            PlanFlags
	clipTiers            [4]uint16
	plan                 FramePlan

	// Reusable scratch buffers for PassGraph compilation (touched only when passes are active).
	hasPasses           bool
	prevHasPasses       bool
	isMaskRoot          []bool
	inMaskSubtree       []LayerID
	layerRenderVisible  []bool
	layerNearestPass    []LayerID
	layerMaskTarget     []LayerID
	layerToPassIdx      []uint16
	layerPassMeta       []layerPassMeta
	prevLayerPassMeta   []layerPassMeta
	layerPassDirty      []bool
	layerCurPassBounds  []image.Rectangle
	prevLayerPassBounds []image.Rectangle
	passChildHead       []int32
	passChildTail       []int32
	passChildNext       []int32
	passVisitState      []uint8
	passVisitStack      []passVisitItem
	passChunkStart      []uint32
	passChunkCursor     []uint32
	passChunkCount      []uint32
	passChunks          []uint32
	passContentDirty    []bool
	passes              []PassNode
	passOps             []PassOp

	// Reusable scratch buffers for sparse 3D layer trees (allocated only when active).
	worldMat4        [][16]float32
	layerHas3DTree   []bool
	transforms3D     []Transform3DGPU
	prevTransforms3D []Transform3DGPU

	prevScale         float32
	prevViewport      image.Rectangle
	prevSlabGen       uint64
	prevLayerVer      uint64
	prevParamVer      uint64
	prevBrushVer      uint64
	prevCurveVer      uint64
	prevCustomBindVer uint64
	prevSlabVer       uint64
	suppressedLayers  []bool
	suppressedSeq     uint64
	prevSuppressedSeq uint64
	layersResolveSeq  uint64
	layerOrderSeq     uint64
	hasCompiled       bool
}

// NewScene creates a retained Scene using pinner for chunk atlas page retention.
func NewScene(pinner AtlasPinner) *Scene {
	return &Scene{
		layers:            NewLayerTable(),
		params:            NewParamTable(),
		brushes:           NewBrushTable(),
		curves:            NewCurveTable(),
		slab:              NewSlab(pinner),
		damage:            NewDamageTracker(),
		prevLayers:        make([]LayerGPU, 0, 16),
		resolvedLayers:    make([]LayerGPU, 0, 16),
		clipHead:          make([]uint16, 0, 16),
		layerClipNode:     make([]ClipNodeGPU, 0, 16),
		prevLayerClipNode: make([]ClipNodeGPU, 0, 16),
		layerHasClip:      make([]bool, 0, 16),
		prevLayerHasClip:  make([]bool, 0, 16),
		layerClipDirty:    make([]bool, 0, 16),
		layerInMotion:     make([]bool, 0, 16),
		layerDirty:        make([]bool, 0, 16),
		layerZ:            make([]int32, 0, 16),
		prevLayerZ:        make([]int32, 0, 16),
		layerPaintRank:    make([]uint16, 0, 16),
		layerParent:       make([]LayerID, 0, 16),
		layerVisited:      make([]uint8, 0, 16),
		layerOrder:        make([]LayerID, 0, 16),
		layerChunks:       make([]geom.RectF, 0, 16),
		prevLayerChunks:   make([]geom.RectF, 0, 16),
		topoPath:          make([]LayerID, 0, 16),
		topoIDs:           make([]LayerID, 0, 16),
		firstChild:        make([]int32, 0, 16),
		nextSibling:       make([]int32, 0, 16),
		dfsStack:          make([]LayerID, 0, 16),
		blurRegions:       make([]BlurRegion, 0, 8),
		chunkOrder:        make([]uint32, 0, 64),
		pendingRemovals:   make([]pendingRemoval, 0, 16),
		batches:           make([]DrawBatch, 0, 64),
		compLayers:        make([]CompositorLayer, 0, 8),
		damageOut:         make([]image.Rectangle, 0, maxDamageRects),
	}
}

// ResetSwapchainHistory invalidates prior frame damage history and marks the next
// compiled frame as FullDamage (e.g. after swapchain/surface recreation).
func (s *Scene) ResetSwapchainHistory() {
	s.damage.ResetHistory()
	s.damage.MarkFull()
	if s.appDamage != nil {
		s.appDamage.ResetHistory()
		s.appDamage.MarkFull()
	}
}

// SetOverlayLayer designates an optional non-app debug overlay layer whose chunk
// mutations contribute to GPU redraw damage without polluting LastAppDamageRects.
// Passing 0 disables overlay damage separation with zero steady-state overhead.
func (s *Scene) SetOverlayLayer(id LayerID) {
	if s == nil {
		return
	}
	if id == 0 {
		s.overlayLayer = 0
		return
	}
	if s.appDamage == nil {
		s.appDamage = NewDamageTracker()
		if !s.prevViewport.Empty() {
			s.appDamage.SetViewport(s.prevViewport)
			s.appDamage.CommitFrame()
		}
	}
	s.overlayLayer = id
}

// LastAppDamageRects appends the most recently compiled application damage rects
// (excluding any designated overlay layer) into dst[:0].
func (s *Scene) LastAppDamageRects(dst []image.Rectangle) ([]image.Rectangle, bool) {
	if s == nil {
		return dst[:0], false
	}
	if s.appDamage != nil {
		return s.appDamage.LastCommittedRects(dst)
	}
	return s.damage.LastCommittedRects(dst)
}

func (s *Scene) recordDamageRect(layer LayerID, r geom.RectF, scale float32) {
	s.damage.AddRect(r, scale)
	if s.appDamage != nil && (s.overlayLayer == 0 || layer != s.overlayLayer) {
		s.appDamage.AddRect(r, scale)
	}
}

func (s *Scene) recordDamagePixelRect(layer LayerID, r image.Rectangle) {
	s.damage.AddPixelRect(r)
	if s.appDamage != nil && (s.overlayLayer == 0 || layer != s.overlayLayer) {
		s.appDamage.AddPixelRect(r)
	}
}

// ResolveLayerTransform resolves the current world 2D affine transform and visibility
// of layer id directly from live LayerTable slots without heap allocations (up to depth 32).
func (s *Scene) ResolveLayerTransform(id LayerID) (Transform2D, bool) {
	if s == nil || s.layers == nil {
		return IdentityTransform(), false
	}
	slots := s.layers.slots
	has3D := s.layers.has3D
	n := len(slots)
	if int(id) >= n || !slots[id].alive {
		return IdentityTransform(), false
	}
	var stack [32]LayerID
	count := 0
	cur := id
	for steps := 0; steps < n; steps++ {
		if int(cur) >= n || !slots[cur].alive {
			return IdentityTransform(), false
		}
		desc := &slots[cur].desc
		is3D := int(cur) < len(has3D) && has3D[cur]
		if desc.Flags&LayerVisible == 0 || desc.Opacity <= 0 || is3D || (desc.Flags&LayerExplicitTransform != 0 && desc.Transform == (Transform2D{})) {
			return IdentityTransform(), false
		}
		if desc.Transform == (Transform2D{}) && desc.Flags&LayerExplicitTransform == 0 {
			// Identity implicit.
		}
		if count < len(stack) {
			stack[count] = cur
			count++
		}
		if cur == 0 || desc.Parent == cur {
			break
		}
		cur = desc.Parent
		if cur == 0 {
			if slots[0].alive {
				if slots[0].desc.Flags&LayerVisible == 0 || slots[0].desc.Opacity <= 0 {
					return IdentityTransform(), false
				}
				if count < len(stack) {
					stack[count] = 0
					count++
				}
			}
			break
		}
	}
	world := IdentityTransform()
	for i := count - 1; i >= 0; i-- {
		desc := &slots[stack[i]].desc
		tr := desc.Transform
		if tr == (Transform2D{}) && desc.Flags&LayerExplicitTransform == 0 {
			continue
		}
		world = MulTransform(world, tr)
	}
	return world, true
}

// Layers returns the Scene's retained LayerTable.
func (s *Scene) Layers() *LayerTable { return s.layers }

// Params returns the Scene's retained ParamTable.
func (s *Scene) Params() *ParamTable { return s.params }

// Brushes returns the Scene's retained BrushTable.
func (s *Scene) Brushes() *BrushTable { return s.brushes }

// Curves returns the Scene's retained CurveTable for GPU-native vector outlines.
func (s *Scene) Curves() *CurveTable { return s.curves }

// CustomBindings returns the lazily initialized CustomBindingTable for multi-texture custom draws.
func (s *Scene) CustomBindings() *CustomBindingTable {
	if s == nil {
		return nil
	}
	if s.customBinds == nil {
		s.customBinds = NewCustomBindingTable()
	}
	return s.customBinds
}

// Slab returns the Scene's retained primitive Slab.
func (s *Scene) Slab() *Slab { return s.slab }

// Damage returns the Scene's multi-frame DamageTracker.
func (s *Scene) Damage() *DamageTracker { return s.damage }

// AllocChunk allocates a retained primitive chunk in layer at zOrder.
func (s *Scene) AllocChunk(layer LayerID, zOrder int32, prims []Primitive) ChunkID {
	return s.slab.AllocChunk(layer, zOrder, prims)
}

// UpdateChunk replaces a chunk's primitives, overwriting in place when capacity permits.
func (s *Scene) UpdateChunk(id ChunkID, prims []Primitive) bool {
	return s.slab.UpdateChunk(id, prims)
}

// PatchPrimitive updates a single 64-byte primitive inside chunk id in place.
func (s *Scene) PatchPrimitive(id ChunkID, primIdx int, p Primitive) bool {
	return s.slab.PatchPrimitive(id, primIdx, p)
}

// FreeChunk releases chunk id and queues its previous world bounds for screen damage.
func (s *Scene) FreeChunk(id ChunkID) bool {
	var layer LayerID
	if sl := s.slab.slotFor(id); sl != nil {
		layer = sl.layer
	}
	prevBounds, hadPrev, ok := s.slab.FreeChunk(id)
	if ok && hadPrev {
		s.pendingRemovals = append(s.pendingRemovals, pendingRemoval{rect: prevBounds, layer: layer})
	}
	return ok
}

// SetChunkLayer reassigns a chunk's owning layer and z-order.
func (s *Scene) SetChunkLayer(id ChunkID, layer LayerID, zOrder int32) bool {
	return s.slab.SetChunkLayer(id, layer, zOrder)
}

// SetChunkAtlasRefs updates the retained atlas page pins held by chunk id.
func (s *Scene) SetChunkAtlasRefs(id ChunkID, refs []AtlasRef) bool {
	return s.slab.SetChunkAtlasRefs(id, refs)
}

// FreeLayerSubtree recursively frees root and all descendant layers along with
// every primitive chunk attached to those layers (queueing damage removals and
// unpinning their atlas page refs). Returns the count of freed layers.
func (s *Scene) FreeLayerSubtree(root LayerID) int {
	n := s.layers.Len()
	if root == 0 || int(root) >= n || !s.layers.slots[root].alive {
		return 0
	}
	inSubtree := make([]bool, n)
	inSubtree[root] = true
	for changed := true; changed; {
		changed = false
		for i := 1; i < n; i++ {
			if !s.layers.slots[i].alive || inSubtree[i] {
				continue
			}
			p := s.layers.slots[i].desc.Parent
			if int(p) < n && inSubtree[p] {
				inSubtree[i] = true
				changed = true
			}
		}
	}
	var chunkBuf []ChunkID
	freed := 0
	for i := 1; i < n; i++ {
		if !inSubtree[i] {
			continue
		}
		chunkBuf = s.slab.ChunksForLayer(LayerID(i), chunkBuf[:0])
		for _, cid := range chunkBuf {
			s.FreeChunk(cid)
		}
		if s.layers.Free(LayerID(i)) {
			freed++
		}
	}
	return freed
}
