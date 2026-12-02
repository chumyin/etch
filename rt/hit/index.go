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

// culledAABB has inverted bounds so `px < p.minX || px >= p.maxX` always rejects in one check.
var culledAABB = preparedRegion{minX: 1, minY: 1, maxX: -1, maxY: -1}

// Index is a retained, zero-alloc hit-test spatial table built per surface.
type Index struct {
	regions            []Region
	prepared           []preparedRegion
	preparedLayers     []preparedLayer
	preparedVP         geom.RectF
	preparedLayerVer   uint64
	preparedResolveSeq uint64
	nodeToIdx          map[uint64]int
	needsSort          bool
	indexDirty         bool
	orderSeq           uint32
	dirty              bool
}

// NewIndex constructs an empty reusable HitIndex.
func NewIndex() *Index {
	return &Index{
		regions:        make([]Region, 0, 64),
		prepared:       make([]preparedRegion, 0, 64),
		preparedLayers: make([]preparedLayer, 0, 16),
		indexDirty:     true,
		dirty:          true,
	}
}

// Reset clears all regions while retaining allocated slice capacity.
func (x *Index) Reset() {
	x.regions = x.regions[:0]
	x.needsSort = false
	x.indexDirty = true
	x.orderSeq = 0
	x.dirty = true
}

// Remove deletes the region matching nodeID (if any), preserving relative order.
func (x *Index) Remove(nodeID uint64) bool {
	if x == nil || nodeID == 0 {
		return false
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
	x.regions = dst
	if removed {
		x.indexDirty = true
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
	x.regions = dst
	if removed > 0 {
		x.indexDirty = true
		x.dirty = true
	}
	return removed
}

// RemoveOwnedNode deletes regions matching both owner and nodeID in one O(N) pass,
// preserving relative order of remaining regions with 0 allocations.
func (x *Index) RemoveOwnedNode(owner uint32, nodeID uint64) bool {
	if x == nil || owner == 0 || nodeID == 0 {
		return false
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
	x.regions = dst
	if removed {
		x.indexDirty = true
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
		if r.ZOrder < prev.ZOrder || (r.ZOrder == prev.ZOrder && r.Order < prev.Order) {
			x.needsSort = true
		}
	}
	x.regions = append(x.regions, r)
	x.indexDirty = true
	x.dirty = true
}

// Len returns the number of registered regions.
func (x *Index) Len() int { return len(x.regions) }

func (x *Index) ensureNodeIndex() {
	if !x.indexDirty && x.nodeToIdx != nil {
		return
	}
	if x.nodeToIdx == nil {
		initCap := max(len(x.regions), 16)
		x.nodeToIdx = make(map[uint64]int, initCap)
	} else {
		clear(x.nodeToIdx)
	}
	for i := range x.regions {
		if id := x.regions[i].NodeID; id != 0 {
			if _, exists := x.nodeToIdx[id]; !exists {
				x.nodeToIdx[id] = i
			}
		}
	}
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
	x.regions[i].Bounds = bounds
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

// Prepare caches world AABBs, inverse transforms, and viewport visibility for plan.
// Calling Prepare before HitTest sweeps makes hit testing strictly zero-alloc.
func (x *Index) Prepare(plan *scene.FramePlan, viewport geom.RectF) {
	if x == nil {
		return
	}
	needSort := x.needsSort
	if !needSort && len(x.regions) > 1 {
		for i := 1; i < len(x.regions); i++ {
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
	n := len(x.regions)
	if cap(x.prepared) < n {
		x.prepared = make([]preparedRegion, n)
	} else {
		x.prepared = x.prepared[:n]
	}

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
	for li := range layerCount {
		lg := &plan.Layers[li]
		if !lg.Visible() || lg.Opacity <= 0 {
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
				clipTier:     lg.ClipTier(),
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
			clipTier:     lg.ClipTier(),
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
	}

	hasVP := viewport.W > 0 && viewport.H > 0
	vpMaxX := float32(viewport.X + viewport.W)
	vpMaxY := float32(viewport.Y + viewport.H)
	vpMinX := float32(viewport.X)
	vpMinY := float32(viewport.Y)

	for i := range n {
		r := &x.regions[i]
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
		lIdx := layerCount
		if int(r.Layer) < layerCount {
			lIdx = int(r.Layer)
		}
		pl := &x.preparedLayers[lIdx]
		if !pl.visible {
			*p = culledAABB
			continue
		}

		var minX, minY, maxX, maxY float32
		if pl.is3D {
			wb, okProj := scene.ProjectRect(plan.Transforms3D[pl.xform3DIdx].M, geom.RectF{
				X: float64(lx0),
				Y: float64(ly0),
				W: float64(lw),
				H: float64(lh),
			})
			if !okProj {
				*p = culledAABB
				continue
			}
			minX, minY = float32(wb.X), float32(wb.Y)
			maxX, maxY = float32(wb.X+wb.W), float32(wb.Y+wb.H)
		} else if pl.identity {
			minX, minY, maxX, maxY = lx0, ly0, lx0+lw, ly0+lh
		} else if pl.axisAligned {
			minX = pl.tr[0]*lx0 + pl.tr[4]
			minY = pl.tr[3]*ly0 + pl.tr[5]
			maxX = pl.tr[0]*(lx0+lw) + pl.tr[4]
			maxY = pl.tr[3]*(ly0+lh) + pl.tr[5]
		} else {
			minX, minY, maxX, maxY = transformAABB(pl.tr, lx0, ly0, lx0+lw, ly0+lh)
		}
		if pl.clipTier != scene.ClipNone {
			cb := pl.clipBounds
			if cb[2] > 0 && cb[3] > 0 {
				minX = max(minX, cb[0])
				minY = max(minY, cb[1])
				maxX = min(maxX, cb[0]+cb[2])
				maxY = min(maxY, cb[1]+cb[3])
				if minX >= maxX || minY >= maxY {
					*p = culledAABB
					continue
				}
			} else if !pl.hasClipChain && (pl.clipTier == scene.ClipScissor || pl.clipTier == scene.ClipRoundedSDF) {
				*p = culledAABB
				continue
			}
		}
		if hasVP && (maxX <= vpMinX || minX >= vpMaxX || maxY <= vpMinY || minY >= vpMaxY) {
			*p = culledAABB
			continue
		}
		*p = preparedRegion{
			minX: minX,
			minY: minY,
			maxX: maxX,
			maxY: maxY,
		}
	}
	x.preparedVP = viewport
	if plan != nil {
		x.preparedLayerVer = plan.LayersVersion
		x.preparedResolveSeq = plan.LayersResolveSeq
	} else {
		x.preparedLayerVer = 0
		x.preparedResolveSeq = 0
	}
	x.dirty = false
}

func (x *Index) ensurePrepared(plan *scene.FramePlan, viewport geom.RectF) {
	if x.dirty || x.preparedVP != viewport || len(x.prepared) != len(x.regions) ||
		len(x.preparedLayers) == 0 ||
		(plan != nil && (x.preparedLayerVer != plan.LayersVersion || x.preparedResolveSeq != plan.LayersResolveSeq)) {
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

func (x *Index) matchPrepared(i int, plan *scene.FramePlan, px, py float32) (*Region, bool) {
	r := &x.regions[i]
	layerCount := len(x.preparedLayers) - 1
	lIdx := layerCount
	if int(r.Layer) < layerCount {
		lIdx = int(r.Layer)
	}
	pl := &x.preparedLayers[lIdx]
	if !pl.visible {
		return nil, false
	}
	if (pl.hasClipChain || pl.clipTier != scene.ClipNone) && !pointMatchesLayerClip(plan, pl, px, py) {
		return nil, false
	}
	lx, ly, okU := worldToLayerLocal(pl, plan, px, py)
	if !okU {
		return nil, false
	}
	if r.Radii != ([4]float32{}) || !pl.identity || pl.is3D {
		lx0, ly0, lw, lh, okBounds := expandedLocalBounds(r)
		if !okBounds || !pointInRoundedRect(lx, ly, lx0, ly0, lw, lh, r.Radii) {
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
	if x == nil || len(x.regions) == 0 {
		return Region{}, false
	}
	x.ensurePrepared(plan, viewport)
	if viewport.W > 0 && viewport.H > 0 {
		if float64(px) < viewport.X || float64(py) < viewport.Y ||
			float64(px) >= viewport.X+viewport.W || float64(py) >= viewport.Y+viewport.H {
			return Region{}, false
		}
	}

	prepared := x.prepared
	for i := len(prepared) - 1; i >= 0; i-- {
		p := &prepared[i]
		if px < p.minX || px >= p.maxX || py < p.minY || py >= p.maxY {
			continue
		}
		if r, ok := x.matchPrepared(i, plan, px, py); ok {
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
	if x == nil || len(x.regions) == 0 {
		return out
	}
	x.ensurePrepared(plan, viewport)
	if viewport.W > 0 && viewport.H > 0 {
		if float64(px) < viewport.X || float64(py) < viewport.Y ||
			float64(px) >= viewport.X+viewport.W || float64(py) >= viewport.Y+viewport.H {
			return out
		}
	}

	prepared := x.prepared
	for i := len(prepared) - 1; i >= 0; i-- {
		p := &prepared[i]
		if px < p.minX || px >= p.maxX || py < p.minY || py >= p.maxY {
			continue
		}
		if r, ok := x.matchPrepared(i, plan, px, py); ok {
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
