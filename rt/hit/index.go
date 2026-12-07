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
	"github.com/ekesti/etch/sys/input"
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
	// FlagPreserveFocus prevents PointerDown from changing focus (neither clearing existing focus nor stealing focus onto a keyboard-focusable node).
	FlagPreserveFocus
	// FlagDropTarget marks a Region as a drag-and-drop target without making it draggable.
	FlagDropTarget
	// FlagScrollHandler marks a Region with explicit scroll/capture L2 JS/Go handlers (e.g. OnScroll).
	FlagScrollHandler
	// FlagDragWindow marks a frameless window drag background region (keeps region non-inert for PointerDown without PointerMove L2 wakeups).
	FlagDragWindow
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
	Cursor     input.Cursor
	Flags      NodeFlags
	ZOrder     int32
	Order      uint32
	HasHandler bool
	// CustomHit optionally refines hit testing in layer-local DIP coordinates
	// after world AABB, layer clip chain, and HitSlop-expanded bounds pass.
	CustomHit func(localX, localY float32) bool
}

// hitRegionCore holds all pointer-free value fields of a Region so the hot
// region slice has zero Go pointers (noscan) and never triggers GC scanning.
type hitRegionCore struct {
	NodeID      uint64
	Layer       scene.LayerID
	Look        binding.LookID
	ScopeID     uint32
	Owner       uint32
	ScrollX     motion.TrackID
	ScrollY     motion.TrackID
	Bounds      geom.RectF // layer-local DIPs
	HitSlop     [4]float32 // optional outward hit expansion [top, right, bottom, left] in local DIPs
	Radii       [4]float32 // optional corner radii [tl, tr, br, bl] in local DIPs
	Cursor      input.Cursor
	Flags       NodeFlags
	ZOrder      int32
	Order       uint32
	CustomHitID uint32 // 0 = nil; >= 1 = 1-based slot in Index.customHits
	HasHandler  bool
}

func coreFromRegion(r Region, customHitID uint32) hitRegionCore {
	return hitRegionCore{
		NodeID:      r.NodeID,
		Layer:       r.Layer,
		Look:        r.Look,
		ScopeID:     r.ScopeID,
		Owner:       r.Owner,
		ScrollX:     r.ScrollX,
		ScrollY:     r.ScrollY,
		Bounds:      r.Bounds,
		HitSlop:     r.HitSlop,
		Radii:       r.Radii,
		Cursor:      r.Cursor,
		Flags:       r.Flags,
		ZOrder:      r.ZOrder,
		Order:       r.Order,
		CustomHitID: customHitID,
		HasHandler:  r.HasHandler,
	}
}

func (x *Index) regionAt(i int) Region {
	c := x.regions[i]
	return Region{
		NodeID:     c.NodeID,
		Layer:      c.Layer,
		Look:       c.Look,
		ScopeID:    c.ScopeID,
		Owner:      c.Owner,
		ScrollX:    c.ScrollX,
		ScrollY:    c.ScrollY,
		Bounds:     c.Bounds,
		HitSlop:    c.HitSlop,
		Radii:      c.Radii,
		Cursor:     c.Cursor,
		Flags:      c.Flags,
		ZOrder:     c.ZOrder,
		Order:      c.Order,
		HasHandler: c.HasHandler,
		CustomHit:  x.getCustomHit(c.CustomHitID),
	}
}

// Index is a retained, zero-alloc hit-test spatial table built per surface.
type Index struct {
	regions            []hitRegionCore
	customHits         []func(localX, localY float32) bool
	freeCustomHits     []uint32
	prepared           []preparedRegion
	preparedLayerIdx   []uint16
	preparedLayers     []preparedLayer
	layerPts           []preparedLayerPoint
	layerRegionCounts  []uint32
	layerGridActive    []bool
	layerGrids         []hitLayerGrid
	nonGridIndices     []uint32
	mergeStreams       []hitIndexStream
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
	gridMetaValid      bool
	hasAnyGrid         bool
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
		regions:          make([]hitRegionCore, 0, 64),
		prepared:         make([]preparedRegion, 0, 64),
		preparedLayerIdx: make([]uint16, 0, 64),
		preparedLayers:   make([]preparedLayer, 0, 16),
		layerPts:         make([]preparedLayerPoint, 0, 16),
		nodeToIdx:        make(map[uint64]int, 64),
		regionsDirty:     true,
		dirty:            true,
	}
}

func (x *Index) allocCustomHit(fn func(localX, localY float32) bool) uint32 {
	if fn == nil {
		return 0
	}
	if n := len(x.freeCustomHits); n > 0 {
		id := x.freeCustomHits[n-1]
		x.freeCustomHits = x.freeCustomHits[:n-1]
		x.customHits[id-1] = fn
		return id
	}
	x.customHits = append(x.customHits, fn)
	return uint32(len(x.customHits))
}

func (x *Index) releaseCustomHit(id uint32) {
	if id == 0 || int(id) > len(x.customHits) {
		return
	}
	x.customHits[id-1] = nil
	x.freeCustomHits = append(x.freeCustomHits, id)
}

func (x *Index) getCustomHit(id uint32) func(localX, localY float32) bool {
	if id == 0 || int(id) > len(x.customHits) {
		return nil
	}
	return x.customHits[id-1]
}

// Reset clears all regions while retaining allocated slice/map capacity.
func (x *Index) Reset() {
	clear(x.regions)
	x.regions = x.regions[:0]
	clear(x.customHits)
	x.customHits = x.customHits[:0]
	x.freeCustomHits = x.freeCustomHits[:0]
	x.nonGridIndices = x.nonGridIndices[:0]
	if x.nodeToIdx != nil {
		clear(x.nodeToIdx)
	}
	x.dupNodeIDCount = 0
	x.singleLayer = 0
	x.isSingleLayer = false
	x.hasPrepared = false
	x.preparedHasPlan = false
	x.gridMetaValid = false
	x.hasAnyGrid = false
	x.needsSort = false
	x.needsOrderCheck = false
	x.indexDirty = false
	x.regionsDirty = true
	x.orderSeq = 0
	x.dirty = true
}

// Len returns the number of registered regions.
func (x *Index) Len() int { return len(x.regions) }

// AppendRegionBounds appends visible screen-space DIP bounds of registered
// hit regions (excluding FlagPassThrough) to dst using plan's resolved layer
// transforms when available.
func (x *Index) AppendRegionBounds(dst []geom.RectF, plan *scene.FramePlan) []geom.RectF {
	if x == nil || len(x.regions) == 0 {
		return dst
	}
	for i := range x.regions {
		r := &x.regions[i]
		if r.Flags&FlagPassThrough != 0 {
			continue
		}
		b := r.Bounds
		if b.W <= 0 || b.H <= 0 {
			continue
		}
		if plan != nil && int(r.Layer) < len(plan.Layers) {
			lg := &plan.Layers[r.Layer]
			if !lg.Visible() || lg.Opacity <= 0 {
				continue
			}
			if !lg.IsTransform3D() {
				b = scene.TransformRect(lg.Transform, b)
			}
			if !lg.HasClipChain() && lg.ClipTier() != scene.ClipNone && lg.ClipBounds[2] > 0 && lg.ClipBounds[3] > 0 {
				x0 := max(b.X, float64(lg.ClipBounds[0]))
				y0 := max(b.Y, float64(lg.ClipBounds[1]))
				x1 := min(b.X+b.W, float64(lg.ClipBounds[0])+float64(lg.ClipBounds[2]))
				y1 := min(b.Y+b.H, float64(lg.ClipBounds[1])+float64(lg.ClipBounds[3]))
				b = geom.RectF{X: x0, Y: y0, W: x1 - x0, H: y1 - y0}
			}
		}
		if b.W > 0 && b.H > 0 {
			dst = append(dst, b)
		}
	}
	return dst
}

// AppendLiveRegionBounds appends visible screen-space DIP bounds of registered
// hit regions (excluding FlagPassThrough) using sc's live post-flush layer
// transforms when available, avoiding 1-frame FramePlan scroll lag.
func (x *Index) AppendLiveRegionBounds(dst []geom.RectF, sc *scene.Scene) []geom.RectF {
	if x == nil || len(x.regions) == 0 {
		return dst
	}
	var plan *scene.FramePlan
	if sc != nil {
		plan = sc.LastPlan()
	}
	for i := range x.regions {
		r := &x.regions[i]
		if r.Flags&FlagPassThrough != 0 {
			continue
		}
		b := r.Bounds
		if b.W <= 0 || b.H <= 0 {
			continue
		}
		if sc != nil {
			tr, vis := sc.ResolveLayerTransform(r.Layer)
			if !vis {
				continue
			}
			b = scene.TransformRect(tr, b)
		}
		if plan != nil && int(r.Layer) < len(plan.Layers) {
			lg := &plan.Layers[r.Layer]
			if !lg.HasClipChain() && lg.ClipTier() != scene.ClipNone && lg.ClipBounds[2] > 0 && lg.ClipBounds[3] > 0 {
				x0 := max(b.X, float64(lg.ClipBounds[0]))
				y0 := max(b.Y, float64(lg.ClipBounds[1]))
				x1 := min(b.X+b.W, float64(lg.ClipBounds[0])+float64(lg.ClipBounds[2]))
				y1 := min(b.Y+b.H, float64(lg.ClipBounds[1])+float64(lg.ClipBounds[3]))
				b = geom.RectF{X: x0, Y: y0, W: x1 - x0, H: y1 - y0}
			}
		}
		if b.W > 0 && b.H > 0 {
			dst = append(dst, b)
		}
	}
	return dst
}

func (x *Index) swapRemoveAt(i int) {
	last := len(x.regions) - 1
	remID := x.regions[i].NodeID
	x.releaseCustomHit(x.regions[i].CustomHitID)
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
	x.regions[last] = hitRegionCore{}
	x.regions = x.regions[:last]
	x.gridMetaValid = false
	x.regionsDirty = true
	x.dirty = true
}

func (x *Index) compactWhere(drop func(r *hitRegionCore) bool) int {
	removed := 0
	dst := x.regions[:0]
	for i := range x.regions {
		if drop(&x.regions[i]) {
			x.releaseCustomHit(x.regions[i].CustomHitID)
			removed++
			continue
		}
		dst = append(dst, x.regions[i])
	}
	if removed > 0 {
		clear(x.regions[len(dst):])
		x.regions = dst
		x.indexDirty = true
		x.gridMetaValid = false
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
	return x.compactWhere(func(r *hitRegionCore) bool { return r.NodeID == nodeID }) > 0
}

// RemoveOwner deletes all regions matching owner in a single O(N) pass,
// preserving relative order of remaining regions with 0 allocations.
func (x *Index) RemoveOwner(owner uint32) int {
	if x == nil || owner == 0 {
		return 0
	}
	return x.compactWhere(func(r *hitRegionCore) bool { return r.Owner == owner })
}

// RemoveWhere deletes all regions where drop(nodeID) is true in a single O(N)
// compaction pass with zero heap allocations.
func (x *Index) RemoveWhere(drop func(nodeID uint64) bool) int {
	if x == nil || drop == nil || len(x.regions) == 0 {
		return 0
	}
	return x.compactWhere(func(r *hitRegionCore) bool { return drop(r.NodeID) })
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
	return x.compactWhere(func(r *hitRegionCore) bool { return r.Owner == owner && r.NodeID == nodeID }) > 0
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
	customID := x.allocCustomHit(r.CustomHit)
	x.regions = append(x.regions, coreFromRegion(r, customID))
	if !x.indexDirty && x.nodeToIdx != nil && r.NodeID != 0 {
		if _, exists := x.nodeToIdx[r.NodeID]; exists {
			x.dupNodeIDCount++
		} else {
			x.nodeToIdx[r.NodeID] = idx
		}
	}
	x.gridMetaValid = false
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
	return x.regionAt(i), true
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
	x.gridMetaValid = false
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
	if old.CustomHitID == 0 && r.CustomHit == nil && coreComparableEqual(old, &r) {
		return true
	}
	if r.Layer != old.Layer || r.ZOrder != old.ZOrder || r.Order != old.Order ||
		(r.Flags&FlagExplicitZ) != (old.Flags&FlagExplicitZ) {
		x.needsSort = true
	}
	customID := old.CustomHitID
	if r.CustomHit == nil {
		if customID != 0 {
			x.releaseCustomHit(customID)
			customID = 0
		}
	} else {
		if customID != 0 {
			x.customHits[customID-1] = r.CustomHit
		} else {
			customID = x.allocCustomHit(r.CustomHit)
		}
	}
	x.regions[i] = coreFromRegion(r, customID)
	x.gridMetaValid = false
	x.regionsDirty = true
	x.dirty = true
	return true
}

func coreComparableEqual(a *hitRegionCore, b *Region) bool {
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
	x.gridMetaValid = false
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

func coreSortKey(r *hitRegionCore, plan *scene.FramePlan) (k0, k1 int64, k2 uint32) {
	var rank int64
	if plan != nil && int(r.Layer) < len(plan.LayerPaintRank) {
		rank = int64(plan.LayerPaintRank[r.Layer])
	}
	if r.Flags&FlagExplicitZ != 0 {
		return int64(r.ZOrder), rank, r.Order
	}
	return rank, int64(r.ZOrder), r.Order
}

func compareCoreKey(a, b *hitRegionCore, plan *scene.FramePlan) int {
	a0, a1, a2 := coreSortKey(a, plan)
	b0, b1, b2 := coreSortKey(b, plan)
	if a0 != b0 {
		return cmp.Compare(a0, b0)
	}
	if a1 != b1 {
		return cmp.Compare(a1, b1)
	}
	return cmp.Compare(a2, b2)
}
