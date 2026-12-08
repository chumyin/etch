package hit

import (
	"slices"

	"github.com/ekesti/etch/gfx/geom"
)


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

