// Package hit implements L1's retained, viewport-culled, transform- and
// clip-aware spatial HitIndex and pointer/focus Router state machine.
//
// Hover/press/focus look state transitions flow directly into binding.Table
// without waking L2 unless a hit node declares an explicit event handler.
package hit

import (
	"cmp"
	"math"
	"slices"

	"github.com/ekesti/etch/internal/binding"
	"github.com/ekesti/etch/internal/motion"
	"github.com/ekesti/etch/internal/platform"
	"github.com/ekesti/etch/internal/scene"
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
	Bounds     platform.RectF // layer-local DIPs
	HitSlop    [4]float32     // optional outward hit expansion [top, right, bottom, left] in local DIPs
	Radii      [4]float32     // optional corner radii [tl, tr, br, bl] in local DIPs
	Cursor     platform.Cursor
	Flags      NodeFlags
	ZOrder     int32
	Order      uint32
	HasHandler bool
	// CustomHit optionally refines hit testing in layer-local DIP coordinates
	// after world AABB, layer clip chain, and HitSlop-expanded bounds pass.
	CustomHit func(localX, localY float32) bool
}

type preparedRegion struct {
	minX, minY, maxX, maxY float32
	invXform               scene.Transform2D
	clipBounds             [4]float32
	clipRadii              [4]float32
	clipTier               scene.ClipTier
	clipAux                uint16
	hasClipChain           bool
	hasInv                 bool
	visible                bool
}

// Index is a retained, zero-alloc hit-test spatial table built per surface.
type Index struct {
	regions    []Region
	prepared   []preparedRegion
	preparedVP platform.RectF
	nodeToIdx  map[uint64]int
	needsSort  bool
	indexDirty bool
	orderSeq   uint32
	dirty      bool
}

// NewIndex constructs an empty reusable HitIndex.
func NewIndex() *Index {
	return &Index{
		regions:    make([]Region, 0, 64),
		prepared:   make([]preparedRegion, 0, 64),
		indexDirty: true,
		dirty:      true,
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
func (x *Index) UpdateBounds(nodeID uint64, bounds platform.RectF) bool {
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
	if r.Layer != old.Layer || r.ZOrder != old.ZOrder || r.Order != old.Order ||
		(r.Flags&FlagExplicitZ) != (old.Flags&FlagExplicitZ) {
		x.needsSort = true
	}
	x.regions[i] = r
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
func (x *Index) Prepare(plan *scene.FramePlan, viewport platform.RectF) {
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

	hasVP := viewport.W > 0 && viewport.H > 0
	vpMaxX := float32(viewport.X + viewport.W)
	vpMaxY := float32(viewport.Y + viewport.H)
	vpMinX := float32(viewport.X)
	vpMinY := float32(viewport.Y)

	for i := range n {
		r := &x.regions[i]
		p := &x.prepared[i]
		lx0, ly0, lw, lh, okBounds := expandedLocalBounds(r)
		if !okBounds {
			*p = preparedRegion{}
			continue
		}
		tr := scene.IdentityTransform()
		var clipBounds [4]float32
		var clipRadii [4]float32
		var clipTier scene.ClipTier
		var clipAux uint16
		hasClipChain := false
		visible := true

		if plan != nil && int(r.Layer) < len(plan.Layers) {
			lg := plan.Layers[r.Layer]
			if !lg.Visible() || lg.Opacity <= 0 {
				visible = false
			}
			tr = lg.Transform
			clipTier = lg.ClipTier()
			clipBounds = lg.ClipBounds
			clipRadii = lg.ClipRadii
			hasClipChain = lg.HasClipChain()
			clipAux = lg.ClipAux
		}
		if !visible {
			*p = preparedRegion{}
			continue
		}
		inv, ok := invertAffine(tr)
		if !ok {
			*p = preparedRegion{}
			continue
		}

		minX, minY, maxX, maxY := transformAABB(tr, lx0, ly0, lx0+lw, ly0+lh)
		if hasVP && (maxX <= vpMinX || minX >= vpMaxX || maxY <= vpMinY || minY >= vpMaxY) {
			*p = preparedRegion{}
			continue
		}
		*p = preparedRegion{
			minX:         minX,
			minY:         minY,
			maxX:         maxX,
			maxY:         maxY,
			invXform:     inv,
			clipBounds:   clipBounds,
			clipRadii:    clipRadii,
			clipTier:     clipTier,
			clipAux:      clipAux,
			hasClipChain: hasClipChain,
			hasInv:       true,
			visible:      true,
		}
	}
	x.preparedVP = viewport
	x.dirty = false
}

// HitTest returns the topmost visible, unclipped Region containing world (px, py)
// within viewport, running in zero allocations.
func (x *Index) HitTest(plan *scene.FramePlan, viewport platform.RectF, px, py float32) (Region, bool) {
	if x == nil || len(x.regions) == 0 {
		return Region{}, false
	}
	if x.dirty || x.preparedVP != viewport || len(x.prepared) != len(x.regions) {
		x.Prepare(plan, viewport)
	}
	if viewport.W > 0 && viewport.H > 0 {
		if float64(px) < viewport.X || float64(py) < viewport.Y ||
			float64(px) >= viewport.X+viewport.W || float64(py) >= viewport.Y+viewport.H {
			return Region{}, false
		}
	}

	for i := len(x.regions) - 1; i >= 0; i-- {
		p := &x.prepared[i]
		if !p.visible || !p.hasInv {
			continue
		}
		if px < p.minX || px >= p.maxX || py < p.minY || py >= p.maxY {
			continue
		}
		if !pointMatchesLayerClip(plan, p, px, py) {
			continue
		}
		r := &x.regions[i]
		if r.Flags&FlagPassThrough != 0 {
			continue
		}
		lx0, ly0, lw, lh, okBounds := expandedLocalBounds(r)
		if !okBounds {
			continue
		}
		lx, ly := applyAffine(p.invXform, px, py)
		if !pointInRoundedRect(lx, ly, lx0, ly0, lw, lh, r.Radii) {
			continue
		}
		if r.CustomHit != nil && !r.CustomHit(lx, ly) {
			continue
		}
		if regionIsInert(r) {
			continue
		}
		return *r, true
	}
	return Region{}, false
}

// HitTestAll appends all matching hit Regions from front to back into dst[:0],
// stopping after an FlagOpaque region.
func (x *Index) HitTestAll(dst []Region, plan *scene.FramePlan, viewport platform.RectF, px, py float32) []Region {
	out := dst[:0]
	if x == nil || len(x.regions) == 0 {
		return out
	}
	if x.dirty || x.preparedVP != viewport || len(x.prepared) != len(x.regions) {
		x.Prepare(plan, viewport)
	}
	if viewport.W > 0 && viewport.H > 0 {
		if float64(px) < viewport.X || float64(py) < viewport.Y ||
			float64(px) >= viewport.X+viewport.W || float64(py) >= viewport.Y+viewport.H {
			return out
		}
	}

	for i := len(x.regions) - 1; i >= 0; i-- {
		p := &x.prepared[i]
		if !p.visible || !p.hasInv {
			continue
		}
		if px < p.minX || px >= p.maxX || py < p.minY || py >= p.maxY {
			continue
		}
		if !pointMatchesLayerClip(plan, p, px, py) {
			continue
		}
		r := &x.regions[i]
		if r.Flags&FlagPassThrough != 0 {
			continue
		}
		lx0, ly0, lw, lh, okBounds := expandedLocalBounds(r)
		if !okBounds {
			continue
		}
		lx, ly := applyAffine(p.invXform, px, py)
		if !pointInRoundedRect(lx, ly, lx0, ly0, lw, lh, r.Radii) {
			continue
		}
		if r.CustomHit != nil && !r.CustomHit(lx, ly) {
			continue
		}
		if regionIsInert(r) {
			continue
		}
		out = append(out, *r)
		if r.Flags&FlagOpaque != 0 {
			break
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

func pointMatchesLayerClip(plan *scene.FramePlan, p *preparedRegion, px, py float32) bool {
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

func invertAffine(m scene.Transform2D) (scene.Transform2D, bool) {
	det := float64(m[0])*float64(m[3]) - float64(m[1])*float64(m[2])
	if math.Abs(det) < 1e-12 || math.IsNaN(det) || math.IsInf(det, 0) {
		return scene.Transform2D{}, false
	}
	invDet := 1.0 / det
	ia := float32(float64(m[3]) * invDet)
	ib := float32(-float64(m[1]) * invDet)
	ic := float32(-float64(m[2]) * invDet)
	id := float32(float64(m[0]) * invDet)
	tx := -(ia*m[4] + ic*m[5])
	ty := -(ib*m[4] + id*m[5])
	return scene.Transform2D{ia, ib, ic, id, tx, ty}, true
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
