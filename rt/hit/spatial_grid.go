package hit

import "math"

const (
	hitGridMinRegions   = 128
	hitGridMaxCells     = 16384
	hitGridMaxSpanCells = 64
)

type gridEntry struct {
	idx, prev uint32
}
type hitXFGrid struct {
	minX, minY, maxX, maxY, invCellW, invCellH float64
	cols, rows                                 int
	built                                      bool
	heads                                      []uint32
	nodes                                      []gridEntry
}
type hitIndexStream struct {
	nodes   []gridEntry
	cur, xf uint32
}

func (g *hitXFGrid) buildForXF(prepared []preparedRegion, targetXF uint16) {
	g.nodes, g.cols, g.rows, g.minX, g.maxX, g.built = g.nodes[:0], 0, 0, 0, 0, true
	infP, infN := float32(math.Inf(1)), float32(math.Inf(-1))
	count, minX, minY, maxX, maxY := 0, infP, infP, infN, infN
	for i := range prepared {
		if p := &prepared[i]; !p.culled && p.xfIdx == targetXF {
			minX, minY, maxX, maxY, count = min(minX, p.minX), min(minY, p.minY), max(maxX, p.maxX), max(maxY, p.maxY), count+1
		}
	}
	if count == 0 {
		return
	}
	spanW, spanH := max(float64(maxX-minX), 1.0), max(float64(maxY-minY), 1.0)
	tc := min(max(count, 16), hitGridMaxCells)
	g.cols = min(max(int(math.Ceil(math.Sqrt(float64(tc)*(spanW/spanH)))), 1), tc)
	g.rows = min(max(tc/g.cols, 1), tc)
	g.minX, g.minY, g.maxX, g.maxY, g.invCellW, g.invCellH = float64(minX), float64(minY), float64(maxX), float64(maxY), float64(g.cols)/spanW, float64(g.rows)/spanH
	cells := g.cols * g.rows
	if cap(g.heads) < cells+1 {
		g.heads = make([]uint32, cells+1)
	}
	g.heads = g.heads[:cells+1]
	clear(g.heads)
	for i := range prepared {
		p := &prepared[i]
		if p.culled || p.xfIdx != targetXF {
			continue
		}
		cx0, cx1 := gridCell(p.minX, g.minX, g.invCellW, g.cols), gridCell(p.maxX, g.minX, g.invCellW, g.cols)
		cy0, cy1 := gridCell(p.minY, g.minY, g.invCellH, g.rows), gridCell(p.maxY, g.minY, g.invCellH, g.rows)
		if (cx1-cx0+1)*(cy1-cy0+1) > hitGridMaxSpanCells {
			cx0, cx1, cy0, cy1 = cells, cells, 0, 0
		}
		for cy := cy0; cy <= cy1; cy++ {
			for cx := cx0; cx <= cx1; cx++ {
				cell := cy*g.cols + cx
				g.nodes = append(g.nodes, gridEntry{uint32(i), g.heads[cell]})
				g.heads[cell] = uint32(len(g.nodes))
			}
		}
	}
}
func gridCell(v float32, minV, inv float64, n int) int {
	return min(max(int(math.Floor((float64(v)-minV)*inv)), 0), n-1)
}
func (x *Index) gatherQueryStreams() ([]hitIndexStream, bool) {
	if len(x.prepared) < hitGridMinRegions {
		return nil, false
	}
	if n := int(x.maxXFIdx) + 1; len(x.xfGrids) != n {
		if cap(x.xfGrids) < n {
			x.xfGrids = make([]hitXFGrid, n)
		}
		x.xfGrids = x.xfGrids[:n]
		for xi := range n {
			x.xfGrids[xi].built = false
		}
	}
	streams := x.mergeStreams[:0]
	for xi := range min(len(x.xfPts), len(x.xfGrids)) {
		if !x.xfPts[xi].ok {
			continue
		}
		g := &x.xfGrids[xi]
		if !g.built {
			g.buildForXF(x.prepared, uint16(xi))
		}
		if lx, ly := x.xfPts[xi].lx, x.xfPts[xi].ly; float64(lx) >= g.minX && float64(lx) < g.maxX && float64(ly) >= g.minY && float64(ly) < g.maxY {
			c := gridCell(ly, g.minY, g.invCellH, g.rows)*g.cols + gridCell(lx, g.minX, g.invCellW, g.cols)
			for _, h := range [2]uint32{g.heads[c], g.heads[g.cols*g.rows]} {
				if h != 0 {
					streams = append(streams, hitIndexStream{g.nodes, h, uint32(xi)})
				}
			}
		}
	}
	return streams, true
}
