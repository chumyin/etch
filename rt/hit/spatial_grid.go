package hit

import "math"

const (
	hitGridMinRegions   = 128
	hitGridMaxCells     = 16384
	hitGridMaxSpanCells = 64
)

// hitLayerGrid is a lazy, layer-local 2D uniform spatial grid backed by flat,
// pointer-free (noscan) uint32 CSR slices in layer-local DIPs. Pure layer
// translations/scrolls never invalidate or rebuild it.
type hitLayerGrid struct {
	minX     float32
	minY     float32
	maxX     float32
	maxY     float32
	invCellW float64
	invCellH float64
	cols     int
	rows     int
	built    bool

	cellOffsets []uint32
	cellCursors []uint32
	entries     []uint32
	unbounded   []uint32
}

type hitIndexStream struct {
	items     []uint32
	pos       int
	li        int
	isNonGrid bool
}

func (g *hitLayerGrid) buildForLayer(prepared []preparedRegion, preparedLayerIdx []uint16, layerCount, targetLayer int) {
	g.unbounded = g.unbounded[:0]
	g.cols = 0
	g.rows = 0
	g.built = true

	validCount := 0
	var minX, minY, maxX, maxY float32
	var sumW, sumH float64
	for i := range prepared {
		if clampedLayerIdx(preparedLayerIdx[i], layerCount) != targetLayer {
			continue
		}
		p := prepared[i]
		if p == culledAABB {
			continue
		}
		w := float64(p.maxX) - float64(p.minX)
		h := float64(p.maxY) - float64(p.minY)
		if !(w > 0 && h > 0) || math.IsInf(w, 0) || math.IsInf(h, 0) {
			g.unbounded = append(g.unbounded, uint32(i))
			continue
		}
		if validCount == 0 {
			minX, minY, maxX, maxY = p.minX, p.minY, p.maxX, p.maxY
		} else {
			if p.minX < minX {
				minX = p.minX
			}
			if p.minY < minY {
				minY = p.minY
			}
			if p.maxX > maxX {
				maxX = p.maxX
			}
			if p.maxY > maxY {
				maxY = p.maxY
			}
		}
		sumW += w
		sumH += h
		validCount++
	}
	if validCount == 0 {
		return
	}

	spanW := float64(maxX) - float64(minX)
	spanH := float64(maxY) - float64(minY)
	if spanW <= 0 {
		spanW = 1
	}
	if spanH <= 0 {
		spanH = 1
	}

	meanW := max(sumW/float64(validCount), 1.0)
	meanH := max(sumH/float64(validCount), 1.0)
	targetCells := min(max(validCount, 128), hitGridMaxCells)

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
	g.cellOffsets = growClearUint32(g.cellOffsets, totalCells+1)
	g.cellCursors = growClearUint32(g.cellCursors, totalCells)

	// Pass 1: count cell entries in cellCursors (iterating ascending index order).
	for i := range prepared {
		if clampedLayerIdx(preparedLayerIdx[i], layerCount) != targetLayer {
			continue
		}
		p := prepared[i]
		if p == culledAABB {
			continue
		}
		w := float64(p.maxX) - float64(p.minX)
		h := float64(p.maxY) - float64(p.minY)
		if !(w > 0 && h > 0) || math.IsInf(w, 0) || math.IsInf(h, 0) {
			continue
		}
		cx0, cx1, cy0, cy1 := g.cellSpan(p.minX, p.minY, p.maxX, p.maxY)
		if (cx1-cx0+1)*(cy1-cy0+1) > hitGridMaxSpanCells {
			g.unbounded = append(g.unbounded, uint32(i))
			continue
		}
		for cy := cy0; cy <= cy1; cy++ {
			rowOff := cy * cols
			for cx := cx0; cx <= cx1; cx++ {
				g.cellCursors[rowOff+cx]++
			}
		}
	}

	var totalEntries uint32
	for c := range totalCells {
		g.cellOffsets[c] = totalEntries
		cnt := g.cellCursors[c]
		g.cellCursors[c] = totalEntries
		totalEntries += cnt
	}
	g.cellOffsets[totalCells] = totalEntries
	if cap(g.entries) < int(totalEntries) {
		g.entries = make([]uint32, totalEntries)
	} else {
		g.entries = g.entries[:totalEntries]
	}

	// Pass 2: scatter ascending region indices into flat CSR entries.
	for i := range prepared {
		if clampedLayerIdx(preparedLayerIdx[i], layerCount) != targetLayer {
			continue
		}
		p := prepared[i]
		if p == culledAABB {
			continue
		}
		w := float64(p.maxX) - float64(p.minX)
		h := float64(p.maxY) - float64(p.minY)
		if !(w > 0 && h > 0) || math.IsInf(w, 0) || math.IsInf(h, 0) {
			continue
		}
		cx0, cx1, cy0, cy1 := g.cellSpan(p.minX, p.minY, p.maxX, p.maxY)
		if (cx1-cx0+1)*(cy1-cy0+1) > hitGridMaxSpanCells {
			continue
		}
		for cy := cy0; cy <= cy1; cy++ {
			rowOff := cy * cols
			for cx := cx0; cx <= cx1; cx++ {
				cell := rowOff + cx
				pos := g.cellCursors[cell]
				g.entries[pos] = uint32(i)
				g.cellCursors[cell] = pos + 1
			}
		}
	}
}

func (g *hitLayerGrid) cellSpan(minX, minY, maxX, maxY float32) (cx0, cx1, cy0, cy1 int) {
	cx0 = clampInt(int(math.Floor((float64(minX)-float64(g.minX))*g.invCellW)), 0, g.cols-1)
	cx1 = clampInt(int(math.Floor((float64(maxX)-float64(g.minX))*g.invCellW)), 0, g.cols-1)
	cy0 = clampInt(int(math.Floor((float64(minY)-float64(g.minY))*g.invCellH)), 0, g.rows-1)
	cy1 = clampInt(int(math.Floor((float64(maxY)-float64(g.minY))*g.invCellH)), 0, g.rows-1)
	return cx0, cx1, cy0, cy1
}

func (g *hitLayerGrid) query(lx, ly float32) (cellEntries, unbounded []uint32) {
	if g.cols == 0 || g.rows == 0 {
		return nil, g.unbounded
	}
	if lx < g.minX || lx >= g.maxX || ly < g.minY || ly >= g.maxY {
		return nil, nil
	}
	cx := clampInt(int(math.Floor((float64(lx)-float64(g.minX))*g.invCellW)), 0, g.cols-1)
	cy := clampInt(int(math.Floor((float64(ly)-float64(g.minY))*g.invCellH)), 0, g.rows-1)
	cell := cy*g.cols + cx
	return g.entries[g.cellOffsets[cell]:g.cellOffsets[cell+1]], g.unbounded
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

func growClearUint32(s []uint32, n int) []uint32 {
	if cap(s) < n {
		return make([]uint32, n)
	}
	s = s[:n]
	clear(s)
	return s
}

func (x *Index) ensureGridMeta(layerCount int) {
	numBuckets := layerCount + 1
	if x.gridMetaValid && len(x.layerGrids) == numBuckets {
		return
	}
	x.layerRegionCounts = growClearUint32(x.layerRegionCounts, numBuckets)
	if cap(x.layerGridActive) < numBuckets {
		x.layerGridActive = make([]bool, numBuckets)
	} else {
		x.layerGridActive = x.layerGridActive[:numBuckets]
		clear(x.layerGridActive)
	}
	if cap(x.layerGrids) < numBuckets {
		grown := make([]hitLayerGrid, numBuckets)
		copy(grown, x.layerGrids)
		x.layerGrids = grown
	} else {
		oldLen := len(x.layerGrids)
		x.layerGrids = x.layerGrids[:numBuckets]
		if oldLen < numBuckets {
			clear(x.layerGrids[oldLen:])
		}
	}
	for li := range numBuckets {
		x.layerGrids[li].built = false
	}

	layerIdx := x.preparedLayerIdx
	for i := range x.prepared {
		li := clampedLayerIdx(layerIdx[i], layerCount)
		x.layerRegionCounts[li]++
	}

	x.hasAnyGrid = false
	for li := range numBuckets {
		if x.layerRegionCounts[li] >= hitGridMinRegions {
			x.layerGridActive[li] = true
			x.hasAnyGrid = true
		}
	}

	x.nonGridIndices = x.nonGridIndices[:0]
	if x.hasAnyGrid {
		for i := range x.prepared {
			if x.prepared[i] == culledAABB {
				continue
			}
			li := clampedLayerIdx(layerIdx[i], layerCount)
			if !x.layerGridActive[li] {
				x.nonGridIndices = append(x.nonGridIndices, uint32(i))
			}
		}
	}
	x.gridMetaValid = true
}

func (x *Index) gatherQueryStreams(layerCount int) []hitIndexStream {
	streams := x.mergeStreams[:0]
	if len(x.nonGridIndices) > 0 {
		streams = append(streams, hitIndexStream{
			items:     x.nonGridIndices,
			pos:       len(x.nonGridIndices) - 1,
			isNonGrid: true,
		})
	}
	numBuckets := layerCount + 1
	layerPts := x.layerPts
	for li := range numBuckets {
		if !x.layerGridActive[li] || !layerPts[li].ok {
			continue
		}
		g := &x.layerGrids[li]
		if !g.built {
			g.buildForLayer(x.prepared, x.preparedLayerIdx, layerCount, li)
		}
		lp := layerPts[li]
		cellSlice, unbSlice := g.query(lp.lx, lp.ly)
		if len(cellSlice) > 0 {
			streams = append(streams, hitIndexStream{
				items: cellSlice,
				pos:   len(cellSlice) - 1,
				li:    li,
			})
		}
		if len(unbSlice) > 0 {
			streams = append(streams, hitIndexStream{
				items: unbSlice,
				pos:   len(unbSlice) - 1,
				li:    li,
			})
		}
	}
	return streams
}

func popTopStreamIndex(streams []hitIndexStream) ([]hitIndexStream, uint32, int, bool) {
	best := 0
	bestIdx := streams[0].items[streams[0].pos]
	for s := 1; s < len(streams); s++ {
		if v := streams[s].items[streams[s].pos]; v > bestIdx {
			bestIdx = v
			best = s
		}
	}
	st := &streams[best]
	st.pos--
	stLayer := st.li
	stIsNonGrid := st.isNonGrid
	if st.pos < 0 {
		last := len(streams) - 1
		streams[best] = streams[last]
		streams = streams[:last]
	}
	return streams, bestIdx, stLayer, stIsNonGrid
}
