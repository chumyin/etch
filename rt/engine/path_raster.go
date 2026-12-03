package engine

import (
	"cmp"
	"math"
	"slices"
)

type polyPt struct{ x, y float32 }

type contourSpan struct {
	start  uint32
	count  uint32
	closed bool
}

type strokeSeg struct {
	ax, ay, bx, by, lenSq float32
	minX, maxX            float32
	minY, maxY            float32
}

type fillEdge struct {
	x0, y0, x1, y1 float32
	dir            int
}

type fillCross struct {
	x   float32
	dir int
}

func (c *PathCache) rasterize(cmds []PathCmd, isStroke bool, strokeWidth float32, rule FillRule, scale float32) (origin [2]float32, w, h int, pix []byte) {
	c.ptsScratch, c.contourScratch = flattenPathFlat(c.ptsScratch[:0], c.contourScratch[:0], cmds, scale)
	pts := c.ptsScratch
	contours := c.contourScratch
	if len(contours) == 0 || len(pts) == 0 {
		return origin, 0, 0, nil
	}
	minX, minY := float32(math.Inf(1)), float32(math.Inf(1))
	maxX, maxY := float32(math.Inf(-1)), float32(math.Inf(-1))
	for _, p := range pts {
		minX, minY = min(minX, p.x), min(minY, p.y)
		maxX, maxY = max(maxX, p.x), max(maxY, p.y)
	}
	if !isFinite32(minX) || !isFinite32(maxX) || !isFinite32(minY) || !isFinite32(maxY) {
		return origin, 0, 0, nil
	}
	padPx := float32(1)
	halfStroke := float32(0)
	if isStroke {
		halfStroke = max(strokeWidth*scale*0.5, 0.5)
		padPx += halfStroke + 1
	}
	ox := float32(math.Floor(float64(minX - padPx)))
	oy := float32(math.Floor(float64(minY - padPx)))
	w = clampRasterExtent(math.Ceil(float64(maxX+padPx))-float64(ox), 2048)
	h = clampRasterExtent(math.Ceil(float64(maxY+padPx))-float64(oy), 2048)
	need := w * h
	if cap(c.pixScratch) < need {
		pix = make([]byte, need)
		if need <= maxRetainedPixBytes {
			c.pixScratch = pix
		}
	} else {
		pix = c.pixScratch[:need]
		clear(pix)
	}

	origin = [2]float32{ox / scale, oy / scale}
	if isStroke {
		if !c.rasterizeStroke(pts, contours, ox, oy, w, h, halfStroke, pix) {
			return origin, w, h, nil
		}
		return origin, w, h, pix
	}
	if !c.rasterizeFill(pts, contours, ox, oy, w, h, rule, pix) {
		return origin, w, h, nil
	}
	return origin, w, h, pix
}

func appendStrokeSeg(segs []strokeSeg, ax, ay, bx, by, expand float32) []strokeSeg {
	dx, dy := bx-ax, by-ay
	return append(segs, strokeSeg{
		ax: ax, ay: ay, bx: bx, by: by, lenSq: dx*dx + dy*dy,
		minX: min(ax, bx) - expand, maxX: max(ax, bx) + expand,
		minY: min(ay, by) - expand, maxY: max(ay, by) + expand,
	})
}

func (c *PathCache) rasterizeStroke(pts []polyPt, contours []contourSpan, ox, oy float32, w, h int, halfStroke float32, pix []byte) bool {
	// Analytic capsule-distance coverage per pixel with segment AABB culling.
	maxDistSq := (halfStroke + 0.5) * (halfStroke + 0.5)
	expand := halfStroke + 0.5
	segs := c.segsScratch[:0]
	for _, ct := range contours {
		n := int(ct.count)
		if n < 2 {
			continue
		}
		cpts := pts[ct.start : ct.start+ct.count]
		for i := 0; i < n-1; i++ {
			segs = appendStrokeSeg(segs, cpts[i].x-ox, cpts[i].y-oy, cpts[i+1].x-ox, cpts[i+1].y-oy, expand)
		}
		if ct.closed {
			segs = appendStrokeSeg(segs, cpts[n-1].x-ox, cpts[n-1].y-oy, cpts[0].x-ox, cpts[0].y-oy, expand)
		}
	}
	c.segsScratch = segs
	if len(segs) == 0 {
		return false
	}
	for py := range h {
		cy := float32(py) + 0.5
		row := pix[py*w:]
		for px := range w {
			cx := float32(px) + 0.5
			minDistSq := maxDistSq + 1
			for i := range segs {
				s := &segs[i]
				if cy < s.minY || cy > s.maxY || cx < s.minX || cx > s.maxX {
					continue
				}
				var dSq float32
				if s.lenSq <= 1e-6 {
					dx, dy := cx-s.ax, cy-s.ay
					dSq = dx*dx + dy*dy
				} else {
					t := ((cx-s.ax)*(s.bx-s.ax) + (cy-s.ay)*(s.by-s.ay)) / s.lenSq
					if t < 0 {
						t = 0
					} else if t > 1 {
						t = 1
					}
					dx, dy := cx-(s.ax+t*(s.bx-s.ax)), cy-(s.ay+t*(s.by-s.ay))
					dSq = dx*dx + dy*dy
				}
				if dSq < minDistSq {
					minDistSq = dSq
				}
			}
			if minDistSq < maxDistSq {
				cov := halfStroke + 0.5 - float32(math.Sqrt(float64(minDistSq)))
				if cov > 0 {
					if cov > 1 {
						cov = 1
					}
					row[px] = uint8(cov*255 + 0.5)
				}
			}
		}
	}
	return true
}

func (c *PathCache) rasterizeFill(pts []polyPt, contours []contourSpan, ox, oy float32, w, h int, rule FillRule, pix []byte) bool {
	// Fill: 4x4 stratified supersampled scanline winding rasterizer.
	edges := c.edgesScratch[:0]
	for _, ct := range contours {
		n := int(ct.count)
		if n < 2 {
			continue
		}
		cpts := pts[ct.start : ct.start+ct.count]
		for i := range n {
			j := (i + 1) % n
			x0, y0 := cpts[i].x-ox, cpts[i].y-oy
			x1, y1 := cpts[j].x-ox, cpts[j].y-oy
			if y0 == y1 {
				continue
			}
			dir := 1
			if y0 > y1 {
				x0, y0, x1, y1 = x1, y1, x0, y0
				dir = -1
			}
			edges = append(edges, fillEdge{x0, y0, x1, y1, dir})
		}
	}
	c.edgesScratch = edges
	if len(edges) == 0 {
		return false
	}

	const subN = 4
	const invSub = 1.0 / float32(subN)
	var covRowBuf [2048]uint8
	xs := c.xsScratch[:0]
	for py := range h {
		covRow := covRowBuf[:w]
		clear(covRow)
		for sy := range subN {
			sampleY := float32(py) + (float32(sy)+0.5)*invSub
			xs = xs[:0]
			for i := range edges {
				e := &edges[i]
				if sampleY < e.y0 || sampleY >= e.y1 {
					continue
				}
				ix := e.x0 + (sampleY-e.y0)*(e.x1-e.x0)/(e.y1-e.y0)
				xs = append(xs, fillCross{ix, e.dir})
			}
			if len(xs) == 0 {
				continue
			}
			slices.SortFunc(xs, func(a, b fillCross) int { return cmp.Compare(a.x, b.x) })
			wn := 0
			ci := 0
			for px := range w {
				for sx := range subN {
					sampleX := float32(px) + (float32(sx)+0.5)*invSub
					for ci < len(xs) && xs[ci].x <= sampleX {
						wn += xs[ci].dir
						ci++
					}
					if rule == FillEvenOdd {
						if wn&1 != 0 {
							covRow[px]++
						}
					} else if wn != 0 {
						covRow[px]++
					}
				}
			}
		}
		row := pix[py*w:]
		for px := range w {
			if n := covRow[px]; n > 0 {
				row[px] = uint8((int(n)*255 + 8) / 16)
			}
		}
	}
	c.xsScratch = xs
	return true
}

func flattenPathFlat(pts []polyPt, spans []contourSpan, cmds []PathCmd, scale float32) ([]polyPt, []contourSpan) {
	pts = pts[:0]
	spans = spans[:0]
	var sx, sy, px, py float32
	curStart := 0
	hasCur := false
	flush := func(closed bool) {
		if hasCur && len(pts) > curStart {
			spans = append(spans, contourSpan{
				start:  uint32(curStart),
				count:  uint32(len(pts) - curStart),
				closed: closed,
			})
		}
		hasCur = false
		curStart = len(pts)
	}
	for _, c := range cmds {
		switch c.Op {
		case PathMove:
			flush(false)
			x, y := c.X0*scale, c.Y0*scale
			sx, sy, px, py = x, y, x, y
			curStart = len(pts)
			pts = append(pts, polyPt{x, y})
			hasCur = true
		case PathLine:
			if !hasCur {
				curStart = len(pts)
				pts = append(pts, polyPt{px, py})
				hasCur = true
			}
			x, y := c.X0*scale, c.Y0*scale
			if x != px || y != py {
				pts = append(pts, polyPt{x, y})
				px, py = x, y
			}
		case PathQuad:
			if !hasCur {
				curStart = len(pts)
				pts = append(pts, polyPt{px, py})
				hasCur = true
			}
			cx, cy := c.X0*scale, c.Y0*scale
			ex, ey := c.X1*scale, c.Y1*scale
			pts = flattenQuad(pts, px, py, cx, cy, ex, ey, 0)
			px, py = ex, ey
		case PathCubic:
			if !hasCur {
				curStart = len(pts)
				pts = append(pts, polyPt{px, py})
				hasCur = true
			}
			c1x, c1y := c.X0*scale, c.Y0*scale
			c2x, c2y := c.X1*scale, c.Y1*scale
			ex, ey := c.X2*scale, c.Y2*scale
			pts = flattenCubic(pts, px, py, c1x, c1y, c2x, c2y, ex, ey, 0)
			px, py = ex, ey
		case PathClose:
			if hasCur {
				flush(true)
				px, py = sx, sy
			}
		}
	}
	flush(false)
	return pts, spans
}

func flattenQuad(dst []polyPt, x0, y0, cx, cy, x1, y1 float32, depth int) []polyPt {
	// Distance of control point from chord midpoint bounds flatness cleanly.
	mx := 0.5 * (x0 + x1)
	my := 0.5 * (y0 + y1)
	dx, dy := cx-mx, cy-my
	if depth >= 8 || dx*dx+dy*dy <= 0.125 {
		return append(dst, polyPt{x1, y1})
	}
	q0x, q0y := 0.5*(x0+cx), 0.5*(y0+cy)
	q1x, q1y := 0.5*(cx+x1), 0.5*(cy+y1)
	rx, ry := 0.5*(q0x+q1x), 0.5*(q0y+q1y)
	dst = flattenQuad(dst, x0, y0, q0x, q0y, rx, ry, depth+1)
	return flattenQuad(dst, rx, ry, q1x, q1y, x1, y1, depth+1)
}

func flattenCubic(dst []polyPt, x0, y0, c1x, c1y, c2x, c2y, x1, y1 float32, depth int) []polyPt {
	d1x, d1y := c1x-(x0+(x1-x0)/3), c1y-(y0+(y1-y0)/3)
	d2x, d2y := c2x-(x0+2*(x1-x0)/3), c2y-(y0+2*(y1-y0)/3)
	if depth >= 8 || max(d1x*d1x+d1y*d1y, d2x*d2x+d2y*d2y) <= 0.125 {
		return append(dst, polyPt{x1, y1})
	}
	m01x, m01y := 0.5*(x0+c1x), 0.5*(y0+c1y)
	m12x, m12y := 0.5*(c1x+c2x), 0.5*(c1y+c2y)
	m23x, m23y := 0.5*(c2x+x1), 0.5*(c2y+y1)
	a1x, a1y := 0.5*(m01x+m12x), 0.5*(m01y+m12y)
	b2x, b2y := 0.5*(m12x+m23x), 0.5*(m12y+m23y)
	mx, my := 0.5*(a1x+b2x), 0.5*(a1y+b2y)
	dst = flattenCubic(dst, x0, y0, m01x, m01y, a1x, a1y, mx, my, depth+1)
	return flattenCubic(dst, mx, my, b2x, b2y, m23x, m23y, x1, y1, depth+1)
}

func clampRasterExtent(span float64, maxPx int) int {
	if !(span > 1) {
		return 1
	}
	if span >= float64(maxPx) {
		return maxPx
	}
	return int(span)
}

func isFinite32(v float32) bool {
	return !math.IsNaN(float64(v)) && !math.IsInf(float64(v), 0)
}
