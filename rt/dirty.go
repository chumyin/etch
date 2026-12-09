package rt

import (
	"math"

	"github.com/ekesti/etch/gfx/geom"
	"github.com/ekesti/etch/gfx/gpu"
	"github.com/ekesti/etch/gfx/scene"
)

const (
	dirtyCols    = 16
	dirtyRows    = 10
	dirtyWords   = 3 // 16*10 = 160 bits fits in [3]uint64
	dirtyRingLen = 4
	maxDirtyRect = 8
)

// DirtyGrid tracks exact small-damage rects plus coarse 16x10 fallback tiles
// across physical swapchain BufferAge. Zero heap allocations per frame.
type DirtyGrid struct {
	ring          [dirtyRingLen][dirtyWords]uint64
	fullFrame     [dirtyRingLen]bool
	exactRects    [dirtyRingLen][maxDirtyRect]geom.RectF
	exactCount    [dirtyRingLen]uint8
	ringCursor    int
	pending       [dirtyWords]uint64
	pendingExact  [maxDirtyRect]geom.RectF
	pendingExactN uint8
	pendingAll    bool
	vpW, vpH      float32
}

// MarkFull marks the entire viewport dirty for the current frame.
func (g *DirtyGrid) MarkFull() { g.pendingAll = true }

// Resize invalidates prior damage history when viewport dimensions change.
func (g *DirtyGrid) Resize(w, h float32) {
	if w != g.vpW || h != g.vpH {
		g.vpW, g.vpH = w, h
		g.pendingAll = true
		g.pendingExactN = maxDirtyRect + 1
		for i := range g.fullFrame {
			g.fullFrame[i] = true
			g.exactCount[i] = maxDirtyRect + 1
		}
	}
}

func appendMergedRect(dst []geom.RectF, r geom.RectF, limit int) ([]geom.RectF, bool) {
	for i := range dst {
		a := &dst[i]
		if a.X <= r.X+r.W && a.X+a.W >= r.X && a.Y <= r.Y+r.H && a.Y+a.H >= r.Y {
			x0, y0 := min(a.X, r.X), min(a.Y, r.Y)
			x1, y1 := max(a.X+a.W, r.X+r.W), max(a.Y+a.H, r.Y+r.H)
			*a = geom.RectF{X: x0, Y: y0, W: x1 - x0, H: y1 - y0}
			return dst, true
		}
	}
	if len(dst) >= limit {
		return dst, false
	}
	return append(dst, r), true
}

// MarkRect marks exact damage (up to 8 disjoint rects) and coarse 16x10 tiles intersecting r.
func (g *DirtyGrid) MarkRect(r geom.RectF) {
	if g.pendingAll || r.W <= 0 || r.H <= 0 || g.vpW <= 0 || g.vpH <= 0 {
		return
	}
	rx0, ry0 := max(r.X-1, 0), max(r.Y-1, 0)
	rx1, ry1 := min(r.X+r.W+1, float64(g.vpW)), min(r.Y+r.H+1, float64(g.vpH))
	if rx1 > rx0 && ry1 > ry0 && g.pendingExactN <= maxDirtyRect {
		cr := geom.RectF{X: rx0, Y: ry0, W: rx1 - rx0, H: ry1 - ry0}
		s, ok := appendMergedRect(g.pendingExact[:g.pendingExactN], cr, maxDirtyRect)
		if ok {
			g.pendingExactN = uint8(len(s))
		} else {
			g.pendingExactN = maxDirtyRect + 1
		}
	}
	cw, ch := float64(g.vpW)/dirtyCols, float64(g.vpH)/dirtyRows
	x0 := max(int(math.Floor(r.X/cw)), 0)
	y0 := max(int(math.Floor(r.Y/ch)), 0)
	x1 := min(int(math.Ceil((r.X+r.W)/cw)), dirtyCols)
	y1 := min(int(math.Ceil((r.Y+r.H)/ch)), dirtyRows)
	for ty := y0; ty < y1; ty++ {
		for tx := x0; tx < x1; tx++ {
			idx := ty*dirtyCols + tx
			g.pending[idx>>6] |= uint64(1) << (uint(idx) & 63)
		}
	}
}

// CommitAndResolve commits current-frame damage into the history ring and resolves
// the union of missing rects required for a physical surface of bufferAge.
// Returns (rects, areaFrac, fullRedraw) with zero allocations.
func (g *DirtyGrid) CommitAndResolve(bufferAge uint32, dst []geom.RectF) (rects []geom.RectF, areaFrac float32, full bool) {
	dst = dst[:0]
	if g.vpW <= 0 || g.vpH <= 0 {
		g.pushPending()
		return dst, 1.0, true
	}

	g.pushPending()
	if bufferAge == 0 || bufferAge > dirtyRingLen {
		return dst, 1.0, true
	}

	var union [dirtyWords]uint64
	useExact := true
	for age := uint32(0); age < bufferAge; age++ {
		slot := (g.ringCursor - int(age) + dirtyRingLen*2) % dirtyRingLen
		if g.fullFrame[slot] {
			return dst, 1.0, true
		}
		if useExact {
			cnt := int(g.exactCount[slot])
			if cnt > maxDirtyRect {
				useExact = false
			} else {
				for j := range cnt {
					var ok bool
					if dst, ok = appendMergedRect(dst, g.exactRects[slot][j], maxDirtyRect); !ok {
						useExact = false
						dst = dst[:0]
						break
					}
				}
			}
		}
		for w := range dirtyWords {
			union[w] |= g.ring[slot][w]
		}
	}

	if useExact {
		if len(dst) == 0 {
			return dst[:0], 0, false
		}
		var area float64
		for i := range dst {
			area += dst[i].W * dst[i].H
		}
		areaFrac = float32(area / (float64(g.vpW) * float64(g.vpH)))
		if areaFrac >= 0.85 {
			return dst[:0], 1.0, true
		}
		return dst, areaFrac, false
	}
	dst = dst[:0]

	cw, ch := float64(g.vpW)/dirtyCols, float64(g.vpH)/dirtyRows
	totalCells := 0

	// Coalesce horizontal runs into row rects, merging vertically adjacent identical spans.
	for ty := range dirtyRows {
		tx := 0
		for tx < dirtyCols {
			idx := ty*dirtyCols + tx
			if (union[idx>>6] & (uint64(1) << (uint(idx) & 63))) == 0 {
				tx++
				continue
			}
			runStart := tx
			for tx < dirtyCols {
				id2 := ty*dirtyCols + tx
				if (union[id2>>6] & (uint64(1) << (uint(id2) & 63))) == 0 {
					break
				}
				totalCells++
				tx++
			}
			rx, ry, rw, rh := float64(runStart)*cw, float64(ty)*ch, float64(tx-runStart)*cw, ch
			if n := len(dst); n > 0 && dst[n-1].X == rx && dst[n-1].W == rw && math.Abs((dst[n-1].Y+dst[n-1].H)-ry) < 1e-3 {
				dst[n-1].H += rh
			} else {
				dst = append(dst, geom.RectF{X: rx, Y: ry, W: rw, H: rh})
			}
		}
	}

	if totalCells == 0 {
		return dst[:0], 0, false
	}
	if totalCells >= dirtyCols*dirtyRows {
		return dst[:0], 1.0, true
	}
	areaFrac = float32(totalCells) / float32(dirtyCols*dirtyRows)
	if len(dst) > maxDirtyRect {
		// Merge into a single tight bounding rect when fragmented across >8 tiles.
		bx0, by0, bx1, by1 := dst[0].X, dst[0].Y, dst[0].X+dst[0].W, dst[0].Y+dst[0].H
		for i := 1; i < len(dst); i++ {
			bx0, by0 = min(bx0, dst[i].X), min(by0, dst[i].Y)
			bx1, by1 = max(bx1, dst[i].X+dst[i].W), max(by1, dst[i].Y+dst[i].H)
		}
		dst = append(dst[:0], geom.RectF{X: bx0, Y: by0, W: bx1 - bx0, H: by1 - by0})
	}
	return dst, areaFrac, false
}

func (g *DirtyGrid) pushPending() {
	g.ringCursor = (g.ringCursor + 1) % dirtyRingLen
	g.ring[g.ringCursor] = g.pending
	g.fullFrame[g.ringCursor] = g.pendingAll
	cnt := min(int(g.pendingExactN), maxDirtyRect)
	for i := range cnt {
		g.exactRects[g.ringCursor][i] = g.pendingExact[i]
	}
	g.exactCount[g.ringCursor] = g.pendingExactN
	g.pending = [dirtyWords]uint64{}
	g.pendingExactN = 0
	g.pendingAll = false
}

// SelectSceneCullMode selects CPU_DrawList vs GPU_Cull based on hardware Caps and dirty area.
func SelectSceneCullMode(caps gpu.Caps, sc *scene.GPUScene, areaFrac float32, hasActivePan bool) scene.CullMode {
	if sc == nil {
		return scene.CullCPU
	}
	cfg := scene.DefaultIMRThresholds()
	if caps.MemorylessStencil {
		cfg = scene.DefaultTBDRThresholds()
	}
	n := len(sc.Items)
	estVisible := int(float32(n) * max(areaFrac, 0.01))
	return scene.SelectCullMode(n, estVisible, areaFrac, hasActivePan, cfg)
}
