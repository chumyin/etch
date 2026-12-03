package hit

import (
	"github.com/ekesti/etch/gfx/geom"
	"github.com/ekesti/etch/gfx/scene"
)

func pointInViewport(viewport geom.RectF, px, py float32) bool {
	if viewport.W > 0 && viewport.H > 0 {
		return float64(px) >= viewport.X && float64(py) >= viewport.Y &&
			float64(px) < viewport.X+viewport.W && float64(py) < viewport.Y+viewport.H
	}
	return true
}

func clampedLayerIdx(rawLayer uint16, layerCount int) int {
	lIdx := int(rawLayer)
	if lIdx >= layerCount {
		return layerCount
	}
	return lIdx
}

// WorldToLocal maps surface/window DIP coordinates (wx, wy) into nodeID's
// node-local DIP coordinates (0..w, 0..h) using the prepared layer transform.
func (x *Index) WorldToLocal(nodeID uint64, plan *scene.FramePlan, viewport geom.RectF, wx, wy float32) (lx, ly float32, ok bool) {
	if x == nil || nodeID == 0 || len(x.regions) == 0 {
		return 0, 0, false
	}
	x.ensurePrepared(plan, viewport)
	i, exists := x.findIndex(nodeID)
	if !exists {
		return 0, 0, false
	}
	r := &x.regions[i]
	layerCount := len(x.preparedLayers) - 1
	pl := &x.preparedLayers[clampedLayerIdx(uint16(r.Layer), layerCount)]
	lx, ly, ok = worldToLayerLocal(pl, plan, wx, wy)
	if !ok {
		return 0, 0, false
	}
	return lx - float32(r.Bounds.X), ly - float32(r.Bounds.Y), true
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
	if x == nil || len(x.regions) == 0 || px != px || py != py || !pointInViewport(viewport, px, py) {
		return Region{}, false
	}
	x.ensurePrepared(plan, viewport)
	x.prepareLayerPoints(plan, px, py)

	prepared := x.prepared
	layerCount := len(x.preparedLayers) - 1
	layerPts := x.layerPts
	if x.isSingleLayer {
		lp := layerPts[clampedLayerIdx(x.singleLayer, layerCount)]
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
		lp := &layerPts[clampedLayerIdx(layerIdx[i], layerCount)]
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
	if x == nil || len(x.regions) == 0 || px != px || py != py || !pointInViewport(viewport, px, py) {
		return out
	}
	x.ensurePrepared(plan, viewport)
	x.prepareLayerPoints(plan, px, py)

	prepared := x.prepared
	layerCount := len(x.preparedLayers) - 1
	layerPts := x.layerPts
	if x.isSingleLayer {
		lp := layerPts[clampedLayerIdx(x.singleLayer, layerCount)]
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
		lp := &layerPts[clampedLayerIdx(layerIdx[i], layerCount)]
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
