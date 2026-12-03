package hit

import (
	"slices"

	"github.com/ekesti/etch/gfx/geom"
	"github.com/ekesti/etch/gfx/scene"
)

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
			if compareCoreKey(&x.regions[i-1], &x.regions[i], plan) > 0 {
				needSort = true
				break
			}
		}
	}
	if needSort {
		slices.SortStableFunc(x.regions, func(a, b hitRegionCore) int {
			return compareCoreKey(&a, &b, plan)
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
		x.gridMetaValid = false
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

func expandedLocalBounds(r *hitRegionCore) (x, y, w, h float32, ok bool) {
	lx0 := float32(r.Bounds.X) - r.HitSlop[3]
	ly0 := float32(r.Bounds.Y) - r.HitSlop[0]
	lx1 := float32(r.Bounds.X+r.Bounds.W) + r.HitSlop[1]
	ly1 := float32(r.Bounds.Y+r.Bounds.H) + r.HitSlop[2]
	w, h = lx1-lx0, ly1-ly0
	return lx0, ly0, w, h, w > 0 && h > 0
}

func regionIsInert(r *hitRegionCore) bool {
	return r.Flags == 0 && !r.HasHandler && r.Look == 0 && r.Cursor == 0 && !r.ScrollX.IsValid() && !r.ScrollY.IsValid() && r.CustomHitID == 0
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
