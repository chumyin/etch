// Package hit implements L1's retained, viewport-culled, transform- and
// clip-aware spatial HitIndex and pointer/focus Router state machine.
//
// Hover/press/focus look state transitions flow directly into binding.Table
// without waking L2 unless a hit node declares an explicit event handler.
package hit

import (
	"cmp"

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

// Len returns the number of registered regions.
func (x *Index) Len() int { return len(x.regions) }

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

func (x *Index) compactWhere(drop func(r *Region) bool) int {
	removed := 0
	dst := x.regions[:0]
	for i := range x.regions {
		if drop(&x.regions[i]) {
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
	return x.compactWhere(func(r *Region) bool { return r.NodeID == nodeID }) > 0
}

// RemoveOwner deletes all regions matching owner in a single O(N) pass,
// preserving relative order of remaining regions with 0 allocations.
func (x *Index) RemoveOwner(owner uint32) int {
	if x == nil || owner == 0 {
		return 0
	}
	return x.compactWhere(func(r *Region) bool { return r.Owner == owner })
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
	return x.compactWhere(func(r *Region) bool { return r.Owner == owner && r.NodeID == nodeID }) > 0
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

func (x *Index) findIndex(nodeID uint64) (int, bool) {
	if x == nil || nodeID == 0 || len(x.regions) == 0 {
		return 0, false
	}
	x.ensureNodeIndex()
	i, ok := x.nodeToIdx[nodeID]
	if !ok || i < 0 || i >= len(x.regions) || x.regions[i].NodeID != nodeID {
		return 0, false
	}
	return i, true
}

// Find looks up the first alive Region matching nodeID in O(1) once the lazy index is built.
func (x *Index) Find(nodeID uint64) (Region, bool) {
	i, ok := x.findIndex(nodeID)
	if !ok {
		return Region{}, false
	}
	return x.regions[i], true
}

// UpdateBounds updates the bounds of nodeID in place in O(1) with zero heap allocations.
func (x *Index) UpdateBounds(nodeID uint64, bounds geom.RectF) bool {
	i, ok := x.findIndex(nodeID)
	if !ok {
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
	i, ok := x.findIndex(r.NodeID)
	if !ok {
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
	i, ok := x.findIndex(nodeID)
	if !ok {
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
