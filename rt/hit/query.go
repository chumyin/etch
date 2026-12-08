package hit

import (
	"github.com/ekesti/etch/gfx/geom"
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
