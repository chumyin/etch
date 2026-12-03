package scene

import "math"

const (
	spatialGridMinChunks    = 256
	spatialGridMaxCells     = 16384
	spatialGridMaxSpanCells = 64
)

// layerSpatialGrid is a lazy, layer-local 2D uniform spatial grid backed by
// flat, pointer-free (noscan) uint32 CSR slices. It indexes chunk localBounds
// so pure layer translations/scrolls/fades never invalidate or rebuild it.
type layerSpatialGrid struct {
	builtVer uint64
	minX     float64
	minY     float64
	maxX     float64
	maxY     float64
	invCellW float64
	invCellH float64
	cols     int
	rows     int
	valid    bool

	cellOffsets []uint32
	cellCursors []uint32
	entries     []uint32
	unbounded   []uint32
}

func (g *layerSpatialGrid) ensureBuilt(slab *Slab, lid LayerID) {
	ver := slab.layerGridVer[lid]
	if g.valid && g.builtVer == ver {
		return
	}
	g.build(slab.slots, slab.layerChunks[lid], ver)
}

func (g *layerSpatialGrid) build(slots []chunkSlot, chunks []uint32, ver uint64) {
	g.unbounded = g.unbounded[:0]
	g.cols = 0
	g.rows = 0
	g.builtVer = ver
	g.valid = true

	validCount := 0
	var minX, minY, maxX, maxY float64
	var sumW, sumH float64
	for _, idx := range chunks {
		sl := &slots[idx]
		if sl.count == 0 {
			continue
		}
		lb := sl.localBounds
		if lb.W <= 0 || lb.H <= 0 || math.IsNaN(lb.X) || math.IsNaN(lb.Y) || math.IsNaN(lb.W) || math.IsNaN(lb.H) {
			g.unbounded = append(g.unbounded, idx)
			continue
		}
		x0, y0 := lb.X, lb.Y
		x1, y1 := lb.X+lb.W, lb.Y+lb.H
		if validCount == 0 {
			minX, minY, maxX, maxY = x0, y0, x1, y1
		} else {
			minX = min(minX, x0)
			minY = min(minY, y0)
			maxX = max(maxX, x1)
			maxY = max(maxY, y1)
		}
		sumW += lb.W
		sumH += lb.H
		validCount++
	}
	if validCount == 0 {
		return
	}

	spanW := maxX - minX
	spanH := maxY - minY
	if spanW <= 0 {
		spanW = 1
	}
	if spanH <= 0 {
		spanH = 1
	}

	meanW := max(sumW/float64(validCount), 1.0)
	meanH := max(sumH/float64(validCount), 1.0)
	targetCells := min(max(validCount, 256), spatialGridMaxCells)

	nx := max(spanW/(meanW*2.0), 1.0)
	ny := max(spanH/(meanH*2.0), 1.0)
	if nx*ny > float64(targetCells) {
		scale := math.Sqrt(float64(targetCells) / (nx * ny))
		nx *= scale
		ny *= scale
	}
	cols := clampInt(int(math.Ceil(nx)), 1, targetCells)
	rows := clampInt(int(math.Ceil(ny)), 1, targetCells)
	if cols*rows > targetCells {
		rows = max(targetCells/cols, 1)
	}

	cellW := spanW / float64(cols)
	cellH := spanH / float64(rows)
	if cellW <= 0 {
		cellW = 1
	}
	if cellH <= 0 {
		cellH = 1
	}

	g.minX = minX
	g.minY = minY
	g.maxX = maxX
	g.maxY = maxY
	g.invCellW = 1.0 / cellW
	g.invCellH = 1.0 / cellH
	g.cols = cols
	g.rows = rows

	totalCells := cols * rows
	g.cellOffsets = growClearSlice(g.cellOffsets, totalCells+1)
	g.cellCursors = growClearSlice(g.cellCursors, totalCells)

	// Pass 1: count entries per cell in cellCursors.
	for _, idx := range chunks {
		sl := &slots[idx]
		if sl.count == 0 {
			continue
		}
		lb := sl.localBounds
		if lb.W <= 0 || lb.H <= 0 || math.IsNaN(lb.X) || math.IsNaN(lb.Y) || math.IsNaN(lb.W) || math.IsNaN(lb.H) {
			continue
		}
		cx0, cx1, cy0, cy1 := g.cellSpan(lb.X, lb.Y, lb.X+lb.W, lb.Y+lb.H)
		if (cx1-cx0+1)*(cy1-cy0+1) > spatialGridMaxSpanCells {
			g.unbounded = append(g.unbounded, idx)
			continue
		}
		for cy := cy0; cy <= cy1; cy++ {
			rowOff := cy * cols
			for cx := cx0; cx <= cx1; cx++ {
				g.cellCursors[rowOff+cx]++
			}
		}
	}

	// Prefix sum into cellOffsets, and reset cellCursors to start offsets.
	var totalEntries uint32
	for c := range totalCells {
		g.cellOffsets[c] = totalEntries
		cnt := g.cellCursors[c]
		g.cellCursors[c] = totalEntries
		totalEntries += cnt
	}
	g.cellOffsets[totalCells] = totalEntries
	g.entries = growSlice(g.entries, int(totalEntries))

	// Pass 2: scatter chunk indices into flat CSR entries.
	for _, idx := range chunks {
		sl := &slots[idx]
		if sl.count == 0 {
			continue
		}
		lb := sl.localBounds
		if lb.W <= 0 || lb.H <= 0 || math.IsNaN(lb.X) || math.IsNaN(lb.Y) || math.IsNaN(lb.W) || math.IsNaN(lb.H) {
			continue
		}
		cx0, cx1, cy0, cy1 := g.cellSpan(lb.X, lb.Y, lb.X+lb.W, lb.Y+lb.H)
		if (cx1-cx0+1)*(cy1-cy0+1) > spatialGridMaxSpanCells {
			continue
		}
		for cy := cy0; cy <= cy1; cy++ {
			rowOff := cy * cols
			for cx := cx0; cx <= cx1; cx++ {
				cell := rowOff + cx
				pos := g.cellCursors[cell]
				g.entries[pos] = idx
				g.cellCursors[cell] = pos + 1
			}
		}
	}
}

func (g *layerSpatialGrid) cellSpan(minX, minY, maxX, maxY float64) (cx0, cx1, cy0, cy1 int) {
	cx0 = clampInt(int(math.Floor((minX-g.minX)*g.invCellW)), 0, g.cols-1)
	cx1 = clampInt(int(math.Floor((maxX-g.minX)*g.invCellW)), 0, g.cols-1)
	cy0 = clampInt(int(math.Floor((minY-g.minY)*g.invCellH)), 0, g.rows-1)
	cy1 = clampInt(int(math.Floor((maxY-g.minY)*g.invCellH)), 0, g.rows-1)
	return cx0, cx1, cy0, cy1
}

func clampInt(v, lo, hi int) int {
	if v < lo {
		return lo
	}
	if v > hi {
		return hi
	}
	return v
}
