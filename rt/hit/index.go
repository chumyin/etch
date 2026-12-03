// Package hit implements L1's retained, viewport-culled, transform- and
// clip-aware spatial HitIndex and pointer/focus Router state machine.
//
// Hover/press/focus look state transitions flow directly into binding.Table
// without waking L2 unless a hit node declares an explicit event handler.
package hit

import (
	"cmp"
	"slices"

	"github.com/ekesti/etch/gfx/geom"
	"github.com/ekesti/etch/gfx/scene"
	"github.com/ekesti/etch/rt/binding"
	"github.com/ekesti/etch/rt/motion"
)

// NodeFlags configures interactive capabilities of a retained hit Region.
type NodeFlags uint16

const (
	FlagHoverable NodeFlags = 1 << iota
	FlagPressable
	FlagFocusable
	FlagCapturable
	FlagDraggable
	// FlagOpaque stops hit testing from falling through to regions underneath.
	FlagOpaque
	// FlagExplicitZ sorts by Region.ZOrder ahead of LayerPaintRank (for portals/debug).
	FlagExplicitZ
	// FlagPassThrough skips a Region during hit testing even if visible/opaque.
	FlagPassThrough
	// FlagScrollable marks a Region as a PointerScroll target/container.
	FlagScrollable
	// FlagPreserveFocus prevents PointerDown on a non-focusable Region from auto-clearing Focus.
	FlagPreserveFocus
)

// Region describes one retained interactive hit region bound to a scene LayerID.
type Region struct {
	NodeID     uint64
	Layer      scene.LayerID
	Look       binding.LookID
	ScopeID    uint32
	Owner      uint32
	ScrollX    motion.TrackID
	ScrollY    motion.TrackID
	Bounds     geom.RectF // layer-local DIPs
	HitSlop    [4]float32 // optional outward hit expansion [top, right, bottom, left] in local DIPs
	Radii      [4]float32 // optional corner radii [tl, tr, br, bl] in local DIPs
	Cursor     geom.Cursor
	Flags      NodeFlags
	ZOrder     int32
	Order      uint32
	HasHandler bool
	// CustomHit optionally refines hit testing in layer-local DIP coordinates
	// after world AABB, layer clip chain, and HitSlop-expanded bounds pass.
	CustomHit func(localX, localY float32) bool
}

type preparedLayer struct {
	tr           scene.Transform2D
	invXform     scene.Transform2D
	clipBounds   [4]float32
	clipRadii    [4]float32
	clipTier     scene.ClipTier
	clipAux      uint16
	hasClipChain bool
	axisAligned  bool
	identity     bool
	visible      bool
	is3D         bool
	xform3DIdx   int32
}

type preparedRegion struct {
	minX, minY, maxX, maxY float32
}

type preparedLayerPoint struct {
	lx, ly float32
	ok     bool
}

// culledAABB has inverted bounds so `!(px >= p.minX && px < p.maxX ...)` always rejects in one check.
var culledAABB = preparedRegion{minX: 1, minY: 1, maxX: -1, maxY: -1}

// Index is a retained, zero-alloc hit-test spatial table built per surface.
type Index struct {
	regions            []Region
	prepared           []preparedRegion
	preparedLayerIdx   []uint16
	preparedLayers     []preparedLayer
	layerPts           []preparedLayerPoint
	preparedVP         geom.RectF
	preparedLayerVer   uint64
	preparedResolveSeq uint64
	preparedOrderSeq   uint64
	nodeToIdx          map[uint64]int
	dupNodeIDCount     int
	singleLayer        uint16
	isSingleLayer      bool
	hasPrepared        bool
	preparedHasPlan    bool
	needsSort          bool
	needsOrderCheck    bool
	regionsDirty       bool
	indexDirty         bool
	orderSeq           uint32
	dirty              bool
}

// NewIndex constructs an empty reusable HitIndex.
func NewIndex() *Index {
	return &Index{
		regions:          make([]Region, 0, 64),
		prepared:         make([]preparedRegion, 0, 64),
		preparedLayerIdx: make([]uint16, 0, 64),
		preparedLayers:   make([]preparedLayer, 0, 16),
		layerPts:         make([]preparedLayerPoint, 0, 16),
		nodeToIdx:        make(map[uint64]int, 64),
		regionsDirty:     true,
		dirty:            true,
	}
}

// Reset clears all regions while retaining allocated slice/map capacity.
func (x *Index) Reset() {
	clear(x.regions)
	x.regions = x.regions[:0]
	if x.nodeToIdx != nil {
		clear(x.nodeToIdx)
	}
	x.dupNodeIDCount = 0
	x.singleLayer = 0
	x.isSingleLayer = false
	x.hasPrepared = false
	x.preparedHasPlan = false
	x.needsSort = false
	x.needsOrderCheck = false
	x.indexDirty = false
	x.regionsDirty = true
	x.orderSeq = 0
	x.dirty = true
}

func (x *Index) swapRemoveAt(i int) {
	last := len(x.regions) - 1
	remID := x.regions[i].NodeID
	if !x.indexDirty && x.nodeToIdx != nil && remID != 0 {
		delete(x.nodeToIdx, remID)
	}
	if i != last {
		moved := x.regions[last]
		x.regions[i] = moved
		if !x.indexDirty && x.nodeToIdx != nil && moved.NodeID != 0 {
			x.nodeToIdx[moved.NodeID] = i
		}
		x.needsSort = true
	}
	x.regions[last] = Region{}
	x.regions = x.regions[:last]
	x.regionsDirty = true
	x.dirty = true
}

// Remove deletes the region(s) matching nodeID in O(1) when NodeIDs are unique.
func (x *Index) Remove(nodeID uint64) bool {
	if x == nil || nodeID == 0 || len(x.regions) == 0 {
		return false
	}
	if x.indexDirty {
		x.ensureNodeIndex()
	}
	if x.dupNodeIDCount == 0 {
		i, ok := x.nodeToIdx[nodeID]
		if !ok || i < 0 || i >= len(x.regions) || x.regions[i].NodeID != nodeID {
			return false
		}
		x.swapRemoveAt(i)
		return true
	}
	removed := false
	dst := x.regions[:0]
	for i := range x.regions {
		if x.regions[i].NodeID == nodeID {
			removed = true
			continue
		}
		dst = append(dst, x.regions[i])
	}
	if removed {
		clear(x.regions[len(dst):])
		x.regions = dst
		x.indexDirty = true
		x.regionsDirty = true
		x.dirty = true
	}
	return removed
}

// RemoveOwner deletes all regions matching owner in a single O(N) pass,
// preserving relative order of remaining regions with 0 allocations.
func (x *Index) RemoveOwner(owner uint32) int {
	if x == nil || owner == 0 {
		return 0
	}
	removed := 0
	dst := x.regions[:0]
	for i := range x.regions {
		if x.regions[i].Owner == owner {
			removed++
			continue
		}
		dst = append(dst, x.regions[i])
	}
	if removed > 0 {
		clear(x.regions[len(dst):])
		x.regions = dst
		x.indexDirty = true
		x.regionsDirty = true
		x.dirty = true
	}
	return removed
}

// RemoveOwnedNode deletes regions matching both owner and nodeID in O(1) when
// NodeIDs are unique, with 0 allocations.
func (x *Index) RemoveOwnedNode(owner uint32, nodeID uint64) bool {
	if x == nil || owner == 0 || nodeID == 0 || len(x.regions) == 0 {
		return false
	}
	if x.indexDirty {
		x.ensureNodeIndex()
	}
	if x.dupNodeIDCount == 0 {
		i, ok := x.nodeToIdx[nodeID]
		if !ok || i < 0 || i >= len(x.regions) || x.regions[i].NodeID != nodeID || x.regions[i].Owner != owner {
			return false
		}
		x.swapRemoveAt(i)
		return true
	}
	removed := false
	dst := x.regions[:0]
	for i := range x.regions {
		if x.regions[i].Owner == owner && x.regions[i].NodeID == nodeID {
			removed = true
			continue
		}
		dst = append(dst, x.regions[i])
	}
	if removed {
		clear(x.regions[len(dst):])
		x.regions = dst
		x.indexDirty = true
		x.regionsDirty = true
		x.dirty = true
	}
	return removed
}

// Add registers r in tree/paint order with zero allocations once capacity warms up.
func (x *Index) Add(r Region) {
	if r.Order == 0 {
		x.orderSeq++
		r.Order = x.orderSeq
	}
	if n := len(x.regions); n > 0 {
		prev := &x.regions[n-1]
		if r.Flags&FlagExplicitZ != 0 || prev.Flags&FlagExplicitZ != 0 {
			if r.ZOrder < prev.ZOrder || (r.ZOrder == prev.ZOrder && r.Order < prev.Order) || (r.Flags&FlagExplicitZ) != (prev.Flags&FlagExplicitZ) {
				x.needsSort = true
			}
			x.needsOrderCheck = true
		} else if r.Layer != prev.Layer {
			x.needsOrderCheck = true
		} else if r.ZOrder < prev.ZOrder || (r.ZOrder == prev.ZOrder && r.Order < prev.Order) {
			x.needsSort = true
		}
	}
	idx := len(x.regions)
	x.regions = append(x.regions, r)
	if !x.indexDirty && x.nodeToIdx != nil && r.NodeID != 0 {
		if _, exists := x.nodeToIdx[r.NodeID]; exists {
			x.dupNodeIDCount++
		} else {
			x.nodeToIdx[r.NodeID] = idx
		}
	}
	x.regionsDirty = true
	x.dirty = true
}

// Len returns the number of registered regions.
func (x *Index) Len() int { return len(x.regions) }

func (x *Index) ensureNodeIndex() {
	if !x.indexDirty && x.nodeToIdx != nil {
		return
	}
	if x.nodeToIdx == nil {
		initCap := max(len(x.regions), 64)
		x.nodeToIdx = make(map[uint64]int, initCap)
	} else {
		clear(x.nodeToIdx)
	}
	dups := 0
	for i := range x.regions {
		if id := x.regions[i].NodeID; id != 0 {
			if _, exists := x.nodeToIdx[id]; exists {
				dups++
			} else {
				x.nodeToIdx[id] = i
			}
		}
	}
	x.dupNodeIDCount = dups
	x.indexDirty = false
}

// Find looks up the first alive Region matching nodeID in O(1) once the lazy index is built.
func (x *Index) Find(nodeID uint64) (Region, bool) {
	if x == nil || nodeID == 0 || len(x.regions) == 0 {
		return Region{}, false
	}
	x.ensureNodeIndex()
	i, ok := x.nodeToIdx[nodeID]
	if !ok || i < 0 || i >= len(x.regions) || x.regions[i].NodeID != nodeID {
		return Region{}, false
	}
	return x.regions[i], true
}

// UpdateBounds updates the bounds of nodeID in place in O(1) with zero heap allocations.
func (x *Index) UpdateBounds(nodeID uint64, bounds geom.RectF) bool {
	if x == nil || nodeID == 0 || len(x.regions) == 0 {
		return false
	}
	x.ensureNodeIndex()
	i, ok := x.nodeToIdx[nodeID]
	if !ok || i < 0 || i >= len(x.regions) || x.regions[i].NodeID != nodeID {
		return false
	}
	if x.regions[i].Bounds == bounds {
		return true
	}
	x.regions[i].Bounds = bounds
	x.regionsDirty = true
	x.dirty = true
	return true
}

// UpdateRegion replaces the matching Region (by r.NodeID) in O(1) with zero heap allocations.
func (x *Index) UpdateRegion(r Region) bool {
	if x == nil || r.NodeID == 0 || len(x.regions) == 0 {
		return false
	}
	x.ensureNodeIndex()
	i, ok := x.nodeToIdx[r.NodeID]
	if !ok || i < 0 || i >= len(x.regions) || x.regions[i].NodeID != r.NodeID {
		return false
	}
	old := &x.regions[i]
	if r.Order == 0 {
		r.Order = old.Order
	}
	if old.CustomHit == nil && r.CustomHit == nil && regionsComparableEqual(old, &r) {
		return true
	}
	if r.Layer != old.Layer || r.ZOrder != old.ZOrder || r.Order != old.Order ||
		(r.Flags&FlagExplicitZ) != (old.Flags&FlagExplicitZ) {
		x.needsSort = true
	}
	x.regions[i] = r
	x.regionsDirty = true
	x.dirty = true
	return true
}

func regionsComparableEqual(a, b *Region) bool {
	return a.NodeID == b.NodeID &&
		a.Layer == b.Layer &&
		a.Look == b.Look &&
		a.ScopeID == b.ScopeID &&
		a.Owner == b.Owner &&
		a.ScrollX == b.ScrollX &&
		a.ScrollY == b.ScrollY &&
		a.Bounds == b.Bounds &&
		a.HitSlop == b.HitSlop &&
		a.Radii == b.Radii &&
		a.Cursor == b.Cursor &&
		a.Flags == b.Flags &&
		a.ZOrder == b.ZOrder &&
		a.Order == b.Order &&
		a.HasHandler == b.HasHandler
}

// SetOrder updates the relative order key of nodeID in O(1) with zero allocations.
func (x *Index) SetOrder(nodeID uint64, order uint32) bool {
	if x == nil || nodeID == 0 || len(x.regions) == 0 {
		return false
	}
	x.ensureNodeIndex()
	i, ok := x.nodeToIdx[nodeID]
	if !ok || i < 0 || i >= len(x.regions) || x.regions[i].NodeID != nodeID {
		return false
	}
	if x.regions[i].Order == order {
		return true
	}
	x.regions[i].Order = order
	x.needsSort = true
	x.dirty = true
	return true
}

func regionSortKey(r *Region, plan *scene.FramePlan) (k0, k1 int64, k2 uint32) {
	var rank int64
	if plan != nil && int(r.Layer) < len(plan.LayerPaintRank) {
		rank = int64(plan.LayerPaintRank[r.Layer])
	}
	if r.Flags&FlagExplicitZ != 0 {
		return int64(r.ZOrder), rank, r.Order
	}
	return rank, int64(r.ZOrder), r.Order
}

func compareRegionKey(a, b *Region, plan *scene.FramePlan) int {
	a0, a1, a2 := regionSortKey(a, plan)
	b0, b1, b2 := regionSortKey(b, plan)
	if a0 != b0 {
		return cmp.Compare(a0, b0)
	}
	if a1 != b1 {
		return cmp.Compare(a1, b1)
	}
	return cmp.Compare(a2, b2)
}

// Prepare caches layer transforms and layer-local hit AABBs for plan.
// Transform/scroll updates only rebuild the small O(L) layer table when LayerOrderSeq
// and regions are unchanged, making hit preparation and sweeps strictly zero-alloc.
func (x *Index) Prepare(plan *scene.FramePlan, viewport geom.RectF) {
	if x == nil {
		return
	}

	// Stage 1: O(L) layer table.
	layerCount := 0
	if plan != nil {
		layerCount = len(plan.Layers)
	}
	needLayers := layerCount + 1
	if cap(x.preparedLayers) < needLayers {
		x.preparedLayers = make([]preparedLayer, needLayers)
	} else {
		x.preparedLayers = x.preparedLayers[:needLayers]
	}
	if cap(x.layerPts) < needLayers {
		x.layerPts = make([]preparedLayerPoint, needLayers)
	} else {
		x.layerPts = x.layerPts[:needLayers]
	}
	for li := range layerCount {
		lg := &plan.Layers[li]
		if !lg.Visible() || lg.Opacity <= 0 {
			x.preparedLayers[li] = preparedLayer{}
			continue
		}
		clipTier := lg.ClipTier()
		if !lg.HasClipChain() && (clipTier == scene.ClipScissor || clipTier == scene.ClipRoundedSDF) &&
			(lg.ClipBounds[2] <= 0 || lg.ClipBounds[3] <= 0) {
			x.preparedLayers[li] = preparedLayer{}
			continue
		}
		if lg.IsTransform3D() {
			idx3d := int(lg.Transform[0])
			if idx3d < 0 || idx3d >= len(plan.Transforms3D) {
				x.preparedLayers[li] = preparedLayer{}
				continue
			}
			t3d := plan.Transforms3D[idx3d]
			if (lg.BackfaceCull() && t3d.Meta[0] <= 0) || t3d.Meta[1] == 0 {
				x.preparedLayers[li] = preparedLayer{}
				continue
			}
			x.preparedLayers[li] = preparedLayer{
				clipBounds:   lg.ClipBounds,
				clipRadii:    lg.ClipRadii,
				clipTier:     clipTier,
				clipAux:      lg.ClipAux,
				hasClipChain: lg.HasClipChain(),
				visible:      true,
				is3D:         true,
				xform3DIdx:   int32(idx3d),
			}
			continue
		}
		inv, ok := scene.InvertTransform(lg.Transform)
		if !ok {
			x.preparedLayers[li] = preparedLayer{}
			continue
		}
		tr := lg.Transform
		x.preparedLayers[li] = preparedLayer{
			tr:           tr,
			invXform:     inv,
			clipBounds:   lg.ClipBounds,
			clipRadii:    lg.ClipRadii,
			clipTier:     clipTier,
			clipAux:      lg.ClipAux,
			hasClipChain: lg.HasClipChain(),
			axisAligned:  tr[1] == 0 && tr[2] == 0 && tr[0] >= 0 && tr[3] >= 0,
			identity:     tr == scene.IdentityTransform(),
			visible:      true,
			xform3DIdx:   -1,
		}
	}
	// Fallback identity layer for regions without a backing Scene LayerGPU entry.
	x.preparedLayers[layerCount] = preparedLayer{
		tr:          scene.IdentityTransform(),
		invXform:    scene.IdentityTransform(),
		axisAligned: true,
		identity:    true,
		visible:     true,
		xform3DIdx:  -1,
	}

	// Stage 2: Region sorting and layer-local AABB cache (skipped on pure transform/scroll frames).
	orderSeqChanged := !x.hasPrepared
	if plan != nil {
		if plan.LayerOrderSeq != 0 {
			if plan.LayerOrderSeq != x.preparedOrderSeq {
				orderSeqChanged = true
			}
		} else if plan.LayersVersion != x.preparedLayerVer || plan.LayersResolveSeq != x.preparedResolveSeq {
			orderSeqChanged = true
		}
	}

	n := len(x.regions)
	needSort := x.needsSort
	if !needSort && n > 1 && (orderSeqChanged || x.needsOrderCheck) {
		for i := 1; i < n; i++ {
			if compareRegionKey(&x.regions[i-1], &x.regions[i], plan) > 0 {
				needSort = true
				break
			}
		}
	}
	if needSort {
		slices.SortStableFunc(x.regions, func(a, b Region) int {
			return compareRegionKey(&a, &b, plan)
		})
		x.needsSort = false
		x.indexDirty = true
	}
	x.needsOrderCheck = false

	if needSort || x.regionsDirty || !x.hasPrepared || len(x.prepared) != n || len(x.preparedLayerIdx) != n {
		if cap(x.prepared) < n {
			x.prepared = make([]preparedRegion, n)
		} else {
			x.prepared = x.prepared[:n]
		}
		if cap(x.preparedLayerIdx) < n {
			x.preparedLayerIdx = make([]uint16, n)
		} else {
			x.preparedLayerIdx = x.preparedLayerIdx[:n]
		}
		singleLayer := uint16(0)
		isSingleLayer := n > 0
		if isSingleLayer {
			singleLayer = uint16(x.regions[0].Layer)
		}
		for i := range n {
			r := &x.regions[i]
			lRaw := uint16(r.Layer)
			x.preparedLayerIdx[i] = lRaw
			if lRaw != singleLayer {
				isSingleLayer = false
			}
			p := &x.prepared[i]
			if r.Flags&FlagPassThrough != 0 || regionIsInert(r) {
				*p = culledAABB
				continue
			}
			lx0, ly0, lw, lh, okBounds := expandedLocalBounds(r)
			if !okBounds {
				*p = culledAABB
				continue
			}
			*p = preparedRegion{
				minX: lx0,
				minY: ly0,
				maxX: lx0 + lw,
				maxY: ly0 + lh,
			}
		}
		x.singleLayer = singleLayer
		x.isSingleLayer = isSingleLayer
		x.regionsDirty = false
	}

	x.preparedVP = viewport
	if plan != nil {
		x.preparedHasPlan = true
		x.preparedLayerVer = plan.LayersVersion
		x.preparedResolveSeq = plan.LayersResolveSeq
		x.preparedOrderSeq = plan.LayerOrderSeq
	} else {
		x.preparedHasPlan = false
		x.preparedLayerVer = 0
		x.preparedResolveSeq = 0
		x.preparedOrderSeq = 0
	}
	x.hasPrepared = true
	x.dirty = false
}

func (x *Index) ensurePrepared(plan *scene.FramePlan, viewport geom.RectF) {
	layerChanged := x.preparedHasPlan
	if plan != nil {
		layerChanged = !x.preparedHasPlan ||
			x.preparedLayerVer != plan.LayersVersion ||
			x.preparedResolveSeq != plan.LayersResolveSeq ||
			(plan.LayerOrderSeq != 0 && x.preparedOrderSeq != plan.LayerOrderSeq) ||
			len(x.preparedLayers) != len(plan.Layers)+1
	}
	if x.dirty || !x.hasPrepared || x.preparedVP != viewport || len(x.prepared) != len(x.regions) ||
		len(x.preparedLayers) == 0 || layerChanged {
		x.Prepare(plan, viewport)
	}
}

func worldToLayerLocal(pl *preparedLayer, plan *scene.FramePlan, px, py float32) (lx, ly float32, ok bool) {
	lx, ly = px, py
	if pl.is3D {
		if plan == nil || pl.xform3DIdx < 0 || int(pl.xform3DIdx) >= len(plan.Transforms3D) {
			return 0, 0, false
		}
		return scene.UnprojectPoint(plan.Transforms3D[pl.xform3DIdx], px, py)
	}
	if !pl.identity {
		lx, ly = applyAffine(pl.invXform, px, py)
	}
	return lx, ly, true
}

// WorldToLocal maps surface/window DIP coordinates (wx, wy) into nodeID's
// node-local DIP coordinates (0..w, 0..h) using the prepared layer transform.
func (x *Index) WorldToLocal(nodeID uint64, plan *scene.FramePlan, viewport geom.RectF, wx, wy float32) (lx, ly float32, ok bool) {
	if x == nil || nodeID == 0 || len(x.regions) == 0 {
		return 0, 0, false
	}
	x.ensurePrepared(plan, viewport)
	x.ensureNodeIndex()
	i, exists := x.nodeToIdx[nodeID]
	if !exists || i < 0 || i >= len(x.regions) || x.regions[i].NodeID != nodeID {
		return 0, 0, false
	}
	r := &x.regions[i]
	layerCount := len(x.preparedLayers) - 1
	lIdx := layerCount
	if int(r.Layer) < layerCount {
		lIdx = int(r.Layer)
	}
	pl := &x.preparedLayers[lIdx]
	lx, ly, ok = worldToLayerLocal(pl, plan, wx, wy)
	if !ok {
		return 0, 0, false
	}
	return lx - float32(r.Bounds.X), ly - float32(r.Bounds.Y), true
}

func (x *Index) prepareLayerPoints(plan *scene.FramePlan, px, py float32) {
	layers := x.preparedLayers
	pts := x.layerPts
	for li := range layers {
		pl := &layers[li]
		if !pl.visible {
			pts[li] = preparedLayerPoint{ok: false}
			continue
		}
		if (pl.hasClipChain || pl.clipTier != scene.ClipNone) && !pointMatchesLayerClip(plan, pl, px, py) {
			pts[li] = preparedLayerPoint{ok: false}
			continue
		}
		lx, ly, okU := worldToLayerLocal(pl, plan, px, py)
		if !okU || lx != lx || ly != ly {
			pts[li] = preparedLayerPoint{ok: false}
			continue
		}
		pts[li] = preparedLayerPoint{lx: lx, ly: ly, ok: true}
	}
}

func (x *Index) matchLocalPrepared(i int, p *preparedRegion, lx, ly float32) (*Region, bool) {
	r := &x.regions[i]
	if r.Radii != ([4]float32{}) {
		if !pointInRoundedRect(lx, ly, p.minX, p.minY, p.maxX-p.minX, p.maxY-p.minY, r.Radii) {
			return nil, false
		}
	}
	if r.CustomHit != nil && !r.CustomHit(lx, ly) {
		return nil, false
	}
	return r, true
}

// HitTest returns the topmost visible, unclipped Region containing world (px, py)
// within viewport, running in zero allocations.
func (x *Index) HitTest(plan *scene.FramePlan, viewport geom.RectF, px, py float32) (Region, bool) {
	if x == nil || len(x.regions) == 0 || px != px || py != py {
		return Region{}, false
	}
	if viewport.W > 0 && viewport.H > 0 {
		if float64(px) < viewport.X || float64(py) < viewport.Y ||
			float64(px) >= viewport.X+viewport.W || float64(py) >= viewport.Y+viewport.H {
			return Region{}, false
		}
	}
	x.ensurePrepared(plan, viewport)
	x.prepareLayerPoints(plan, px, py)

	prepared := x.prepared
	layerCount := len(x.preparedLayers) - 1
	layerPts := x.layerPts
	if x.isSingleLayer {
		lIdx := int(x.singleLayer)
		if lIdx >= layerCount {
			lIdx = layerCount
		}
		lp := layerPts[lIdx]
		if !lp.ok {
			return Region{}, false
		}
		lx, ly := lp.lx, lp.ly
		for i := len(prepared) - 1; i >= 0; i-- {
			p := &prepared[i]
			if !(lx >= p.minX && lx < p.maxX && ly >= p.minY && ly < p.maxY) {
				continue
			}
			if r, ok := x.matchLocalPrepared(i, p, lx, ly); ok {
				return *r, true
			}
		}
		return Region{}, false
	}

	layerIdx := x.preparedLayerIdx
	for i := len(prepared) - 1; i >= 0; i-- {
		lIdx := int(layerIdx[i])
		if lIdx >= layerCount {
			lIdx = layerCount
		}
		lp := &layerPts[lIdx]
		if !lp.ok {
			continue
		}
		p := &prepared[i]
		lx, ly := lp.lx, lp.ly
		if !(lx >= p.minX && lx < p.maxX && ly >= p.minY && ly < p.maxY) {
			continue
		}
		if r, ok := x.matchLocalPrepared(i, p, lx, ly); ok {
			return *r, true
		}
	}
	return Region{}, false
}

// HitTestAll appends all matching hit Regions from front to back into dst[:0],
// stopping after an FlagOpaque region.
func (x *Index) HitTestAll(dst []Region, plan *scene.FramePlan, viewport geom.RectF, px, py float32) []Region {
	return x.hitTestAll(dst, plan, viewport, px, py, true)
}

// HitTestScroll appends all matching hit Regions from front to back into dst[:0]
// without stopping on FlagOpaque descendants so wheel/trackpad scrolling reaches
// enclosing FlagScrollable containers.
func (x *Index) HitTestScroll(dst []Region, plan *scene.FramePlan, viewport geom.RectF, px, py float32) []Region {
	return x.hitTestAll(dst, plan, viewport, px, py, false)
}

func (x *Index) hitTestAll(dst []Region, plan *scene.FramePlan, viewport geom.RectF, px, py float32, stopAtOpaque bool) []Region {
	out := dst[:0]
	if x == nil || len(x.regions) == 0 || px != px || py != py {
		return out
	}
	if viewport.W > 0 && viewport.H > 0 {
		if float64(px) < viewport.X || float64(py) < viewport.Y ||
			float64(px) >= viewport.X+viewport.W || float64(py) >= viewport.Y+viewport.H {
			return out
		}
	}
	x.ensurePrepared(plan, viewport)
	x.prepareLayerPoints(plan, px, py)

	prepared := x.prepared
	layerCount := len(x.preparedLayers) - 1
	layerPts := x.layerPts
	if x.isSingleLayer {
		lIdx := int(x.singleLayer)
		if lIdx >= layerCount {
			lIdx = layerCount
		}
		lp := layerPts[lIdx]
		if !lp.ok {
			return out
		}
		lx, ly := lp.lx, lp.ly
		for i := len(prepared) - 1; i >= 0; i-- {
			p := &prepared[i]
			if !(lx >= p.minX && lx < p.maxX && ly >= p.minY && ly < p.maxY) {
				continue
			}
			if r, ok := x.matchLocalPrepared(i, p, lx, ly); ok {
				out = append(out, *r)
				if stopAtOpaque && r.Flags&FlagOpaque != 0 {
					break
				}
			}
		}
		return out
	}

	layerIdx := x.preparedLayerIdx
	for i := len(prepared) - 1; i >= 0; i-- {
		lIdx := int(layerIdx[i])
		if lIdx >= layerCount {
			lIdx = layerCount
		}
		lp := &layerPts[lIdx]
		if !lp.ok {
			continue
		}
		p := &prepared[i]
		lx, ly := lp.lx, lp.ly
		if !(lx >= p.minX && lx < p.maxX && ly >= p.minY && ly < p.maxY) {
			continue
		}
		if r, ok := x.matchLocalPrepared(i, p, lx, ly); ok {
			out = append(out, *r)
			if stopAtOpaque && r.Flags&FlagOpaque != 0 {
				break
			}
		}
	}
	return out
}

func expandedLocalBounds(r *Region) (x, y, w, h float32, ok bool) {
	lx0 := float32(r.Bounds.X) - r.HitSlop[3]
	ly0 := float32(r.Bounds.Y) - r.HitSlop[0]
	lx1 := float32(r.Bounds.X+r.Bounds.W) + r.HitSlop[1]
	ly1 := float32(r.Bounds.Y+r.Bounds.H) + r.HitSlop[2]
	w, h = lx1-lx0, ly1-ly0
	return lx0, ly0, w, h, w > 0 && h > 0
}

func regionIsInert(r *Region) bool {
	return r.Flags == 0 && !r.HasHandler && r.Look == 0 && r.Cursor == 0 && !r.ScrollX.IsValid() && !r.ScrollY.IsValid() && r.CustomHit == nil
}

func pointMatchesLayerClip(plan *scene.FramePlan, p *preparedLayer, px, py float32) bool {
	if p.hasClipChain {
		return pointInClipChain(plan, p.clipAux, px, py)
	}
	switch p.clipTier {
	case scene.ClipScissor:
		return pointInRoundedRect(px, py, p.clipBounds[0], p.clipBounds[1], p.clipBounds[2], p.clipBounds[3], [4]float32{})
	case scene.ClipRoundedSDF:
		return pointInRoundedRect(px, py, p.clipBounds[0], p.clipBounds[1], p.clipBounds[2], p.clipBounds[3], p.clipRadii)
	case scene.ClipA8Mask, scene.ClipStencil:
		if p.clipBounds[2] > 0 && p.clipBounds[3] > 0 {
			return pointInRoundedRect(px, py, p.clipBounds[0], p.clipBounds[1], p.clipBounds[2], p.clipBounds[3], [4]float32{})
		}
	}
	return true
}

func pointInClipChain(plan *scene.FramePlan, head uint16, px, py float32) bool {
	if plan == nil {
		return true
	}
	idx := head
	for steps := 0; idx != scene.ClipNodeNone && int(idx) < len(plan.Clips) && steps < 64; steps++ {
		c := &plan.Clips[idx]
		cx, cy := applyAffine(c.InvXform, px, py)
		tier := scene.ClipTier(c.Tier)
		switch tier {
		case scene.ClipRoundedSDF:
			if !pointInRoundedRect(cx, cy, c.Bounds[0], c.Bounds[1], c.Bounds[2], c.Bounds[3], c.Radii) {
				return false
			}
		case scene.ClipA8Mask:
			if c.Bounds[2] > 0 && c.Bounds[3] > 0 &&
				!pointInRoundedRect(cx, cy, c.Bounds[0], c.Bounds[1], c.Bounds[2], c.Bounds[3], [4]float32{}) {
				return false
			}
		default:
			if !pointInRoundedRect(cx, cy, c.Bounds[0], c.Bounds[1], c.Bounds[2], c.Bounds[3], [4]float32{}) {
				return false
			}
		}
		idx = c.ParentIndex
	}
	return true
}

func pointInRoundedRect(px, py, x, y, w, h float32, radii [4]float32) bool {
	if !(w > 0 && h > 0 && px >= x && py >= y && px < x+w && py < y+h) {
		return false
	}
	if radii == ([4]float32{}) {
		return true
	}
	maxR := min(w, h) * 0.5
	tl := min(max(radii[0], 0), maxR)
	tr := min(max(radii[1], 0), maxR)
	br := min(max(radii[2], 0), maxR)
	bl := min(max(radii[3], 0), maxR)

	if px < x+tl && py < y+tl {
		dx, dy := (x+tl)-px, (y+tl)-py
		return dx*dx+dy*dy <= tl*tl
	}
	if px > x+w-tr && py < y+tr {
		dx, dy := px-(x+w-tr), (y+tr)-py
		return dx*dx+dy*dy <= tr*tr
	}
	if px > x+w-br && py > y+h-br {
		dx, dy := px-(x+w-br), py-(y+h-br)
		return dx*dx+dy*dy <= br*br
	}
	if px < x+bl && py > y+h-bl {
		dx, dy := (x+bl)-px, py-(y+h-bl)
		return dx*dx+dy*dy <= bl*bl
	}
	return true
}

func applyAffine(m scene.Transform2D, x, y float32) (float32, float32) {
	return m[0]*x + m[2]*y + m[4], m[1]*x + m[3]*y + m[5]
}

func transformAABB(m scene.Transform2D, x0, y0, x1, y1 float32) (minX, minY, maxX, maxY float32) {
	ax, ay := applyAffine(m, x0, y0)
	bx, by := applyAffine(m, x1, y0)
	cx, cy := applyAffine(m, x1, y1)
	dx, dy := applyAffine(m, x0, y1)
	minX = min(min(ax, bx), min(cx, dx))
	minY = min(min(ay, by), min(cy, dy))
	maxX = max(max(ax, bx), max(cx, dx))
	maxY = max(max(ay, by), max(cy, dy))
	return minX, minY, maxX, maxY
}
