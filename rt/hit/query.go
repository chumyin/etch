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

func (x *Index) matchLocalPrepared(i int, p *preparedRegion, lx, ly float32) bool {
	c := &x.regions[i]
	if c.Radii != ([4]float32{}) {
		if !pointInRoundedRect(lx, ly, p.minX, p.minY, p.maxX-p.minX, p.maxY-p.minY, c.Radii) {
			return false
		}
	}
	if c.CustomHitID != 0 {
		if fn := x.getCustomHit(c.CustomHitID); fn != nil && !fn(lx, ly) {
			return false
		}
	}
	return true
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
	x.ensureGridMeta(layerCount)
	if x.hasAnyGrid {
		streams := x.gatherQueryStreams(layerCount)
		if len(streams) == 0 {
			return Region{}, false
		}
		if len(streams) == 1 && !streams[0].isNonGrid {
			items := streams[0].items
			lp := layerPts[streams[0].li]
			lx, ly := lp.lx, lp.ly
			for k := len(items) - 1; k >= 0; k-- {
				idx := int(items[k])
				p := &prepared[idx]
				if !(lx >= p.minX && lx < p.maxX && ly >= p.minY && ly < p.maxY) {
					continue
				}
				if x.matchLocalPrepared(idx, p, lx, ly) {
					x.mergeStreams = streams
					return x.regionAt(idx), true
				}
			}
			x.mergeStreams = streams
			return Region{}, false
		}
		layerIdx := x.preparedLayerIdx
		for len(streams) > 0 {
			var bestIdx uint32
			var stLayer int
			var stIsNonGrid bool
			streams, bestIdx, stLayer, stIsNonGrid = popTopStreamIndex(streams)
			var lp preparedLayerPoint
			if stIsNonGrid {
				lp = layerPts[clampedLayerIdx(layerIdx[bestIdx], layerCount)]
			} else {
				lp = layerPts[stLayer]
			}
			if !lp.ok {
				continue
			}
			idx := int(bestIdx)
			p := &prepared[idx]
			if !(lp.lx >= p.minX && lp.lx < p.maxX && lp.ly >= p.minY && lp.ly < p.maxY) {
				continue
			}
			if x.matchLocalPrepared(idx, p, lp.lx, lp.ly) {
				x.mergeStreams = streams
				return x.regionAt(idx), true
			}
		}
		x.mergeStreams = streams
		return Region{}, false
	}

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
			if x.matchLocalPrepared(i, p, lx, ly) {
				return x.regionAt(i), true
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
		if x.matchLocalPrepared(i, p, lx, ly) {
			return x.regionAt(i), true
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
	x.ensureGridMeta(layerCount)
	if x.hasAnyGrid {
		streams := x.gatherQueryStreams(layerCount)
		if len(streams) == 0 {
			return out
		}
		if len(streams) == 1 && !streams[0].isNonGrid {
			items := streams[0].items
			lp := layerPts[streams[0].li]
			lx, ly := lp.lx, lp.ly
			for k := len(items) - 1; k >= 0; k-- {
				idx := int(items[k])
				p := &prepared[idx]
				if !(lx >= p.minX && lx < p.maxX && ly >= p.minY && ly < p.maxY) {
					continue
				}
				if x.matchLocalPrepared(idx, p, lx, ly) {
					out = append(out, x.regionAt(idx))
					if stopAtOpaque && x.regions[idx].Flags&FlagOpaque != 0 {
						break
					}
				}
			}
			x.mergeStreams = streams
			return out
		}
		layerIdx := x.preparedLayerIdx
		for len(streams) > 0 {
			var bestIdx uint32
			var stLayer int
			var stIsNonGrid bool
			streams, bestIdx, stLayer, stIsNonGrid = popTopStreamIndex(streams)
			var lp preparedLayerPoint
			if stIsNonGrid {
				lp = layerPts[clampedLayerIdx(layerIdx[bestIdx], layerCount)]
			} else {
				lp = layerPts[stLayer]
			}
			if !lp.ok {
				continue
			}
			idx := int(bestIdx)
			p := &prepared[idx]
			if !(lp.lx >= p.minX && lp.lx < p.maxX && lp.ly >= p.minY && lp.ly < p.maxY) {
				continue
			}
			if x.matchLocalPrepared(idx, p, lp.lx, lp.ly) {
				out = append(out, x.regionAt(idx))
				if stopAtOpaque && x.regions[idx].Flags&FlagOpaque != 0 {
					break
				}
			}
		}
		x.mergeStreams = streams
		return out
	}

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
			if x.matchLocalPrepared(i, p, lx, ly) {
				out = append(out, x.regionAt(i))
				if stopAtOpaque && x.regions[i].Flags&FlagOpaque != 0 {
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
		if x.matchLocalPrepared(i, p, lx, ly) {
			out = append(out, x.regionAt(i))
			if stopAtOpaque && x.regions[i].Flags&FlagOpaque != 0 {
				break
			}
		}
	}
	return out
}
