package scene

import (
	"github.com/ekesti/etch/gfx/geom"
	"image"
)

// Scene coordinates the retained LayerTable, ParamTable, primitive Slab, and
// multi-buffered DamageTracker, compiling them into a reused FramePlan with
// zero heap allocations in steady state.
type Scene struct {
	layers  *LayerTable
	params  *ParamTable
	brushes *BrushTable
	curves  *CurveTable
	slab    *Slab
	damage  *DamageTracker

	prevLayers        []LayerGPU
	resolvedLayers    []LayerGPU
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
	pendingRemovals      []geom.RectF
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

	prevScale        float32
	prevViewport     image.Rectangle
	prevSlabGen      uint64
	prevLayerVer     uint64
	prevParamVer     uint64
	prevBrushVer     uint64
	prevCurveVer     uint64
	prevSlabVer      uint64
	layersResolveSeq uint64
	layerOrderSeq    uint64
	hasCompiled      bool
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
		pendingRemovals:   make([]geom.RectF, 0, 16),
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
}

// Layers returns the Scene's retained LayerTable.
func (s *Scene) Layers() *LayerTable { return s.layers }

// Params returns the Scene's retained ParamTable.
func (s *Scene) Params() *ParamTable { return s.params }

// Brushes returns the Scene's retained BrushTable.
func (s *Scene) Brushes() *BrushTable { return s.brushes }

// Curves returns the Scene's retained CurveTable for GPU-native vector outlines.
func (s *Scene) Curves() *CurveTable { return s.curves }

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
	prevBounds, hadPrev, ok := s.slab.FreeChunk(id)
	if ok && hadPrev {
		s.pendingRemovals = append(s.pendingRemovals, prevBounds)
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
