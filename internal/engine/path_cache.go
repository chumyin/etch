package engine

import (
	"cmp"
	"encoding/binary"
	"hash/fnv"
	"math"
	"slices"

	"github.com/ekesti/etch/internal/atlas"
	"github.com/ekesti/etch/internal/scene"
	"github.com/ekesti/etch/internal/text"
)

// PathOp identifies one geometric segment command inside a vector PathSpec.
type PathOp uint8

const (
	PathMove PathOp = iota
	PathLine
	PathQuad
	PathCubic
	PathClose
)

// FillRule controls interior classification for filled vector paths.
type FillRule uint8

const (
	FillEvenOdd FillRule = iota
	FillNonZero
)

// PathCmd represents one vector drawing step in logical DIP coordinates.
type PathCmd struct {
	Op         PathOp
	X0, Y0     float32
	X1, Y1     float32
	X2, Y2     float32
}

// PathBuilder constructs compact PathCmd slices without redundant boilerplate.
type PathBuilder struct {
	cmds []PathCmd
}

func (p *PathBuilder) Reset() { p.cmds = p.cmds[:0] }
func (p *PathBuilder) MoveTo(x, y float32) {
	p.cmds = append(p.cmds, PathCmd{Op: PathMove, X0: x, Y0: y})
}
func (p *PathBuilder) LineTo(x, y float32) {
	p.cmds = append(p.cmds, PathCmd{Op: PathLine, X0: x, Y0: y})
}
func (p *PathBuilder) QuadTo(cx, cy, x, y float32) {
	p.cmds = append(p.cmds, PathCmd{Op: PathQuad, X0: cx, Y0: cy, X1: x, Y1: y})
}
func (p *PathBuilder) CubicTo(c1x, c1y, c2x, c2y, x, y float32) {
	p.cmds = append(p.cmds, PathCmd{Op: PathCubic, X0: c1x, Y0: c1y, X1: c2x, Y1: c2y, X2: x, Y2: y})
}
func (p *PathBuilder) Close() {
	p.cmds = append(p.cmds, PathCmd{Op: PathClose})
}
func (p *PathBuilder) Commands() []PathCmd { return p.cmds }

// BakedPath holds a GPU-retained ShapeAtlas mask entry baked from a vector path.
type BakedPath struct {
	Key    uint64
	Img    text.GlyphImage
	Origin [2]float32 // top-left offset in DIPs relative to path space
	Width  float32    // logical DIP width
	Height float32    // logical DIP height
	Scale  float32
}

// Valid reports whether bp currently references an intact live ShapeAtlas generation.
func (bp *BakedPath) Valid(pool *text.AtlasPool) bool {
	if bp == nil || !bp.Img.OK || pool == nil || pool.Shape == nil {
		return false
	}
	page := pool.Shape.Page(atlas.PageID(bp.Img.Page))
	return page != nil && page.Generation() == bp.Img.Gen
}

// Primitive produces a retained AtlasShape GlyphPrimitive at offset (ox, oy) in layer.
func (bp *BakedPath) Primitive(layer scene.LayerID, ox, oy float32, colorParam scene.ParamID, inlineRGBA uint32) scene.Primitive {
	if !bp.Img.OK {
		return scene.Primitive{}
	}
	flags := scene.PrimitiveFlags(0)
	if colorParam == 0 {
		flags |= scene.PrimFlagInlineColor
	}
	pr := scene.GlyphPrimitive(
		layer,
		scene.AtlasShape,
		bp.Img.Page,
		ox+bp.Origin[0], oy+bp.Origin[1], bp.Width, bp.Height,
		float32(bp.Img.X), float32(bp.Img.Y), float32(bp.Img.W), float32(bp.Img.H),
		flags,
		colorParam,
	)
	pr.InlineColor = inlineRGBA
	return pr
}

// PathCache flattens, supersamples, and caches arbitrary vector fills and strokes
// into L0 AtlasShape so repeated frames execute with zero Bezier flattening and zero allocs.
type PathCache struct {
	rt      *Runtime
	entries map[uint64]*BakedPath
	// scratch edges / flattened polylines reused on bake misses
	flatScratch []polyContour
}

type polyPt struct{ x, y float32 }
type polyContour struct {
	pts    []polyPt
	closed bool
}

// NewPathCache creates a retained ShapeAtlas path cache backed by rt.
func NewPathCache(rt *Runtime) *PathCache {
	return &PathCache{
		rt:      rt,
		entries: make(map[uint64]*BakedPath, 32),
	}
}

// BakeFill flattens and caches a filled vector path at scale into AtlasShape.
func (c *PathCache) BakeFill(cmds []PathCmd, rule FillRule, scale float32) *BakedPath {
	return c.bake(cmds, false, 0, rule, scale)
}

// BakeStroke flattens and caches a stroked vector path with strokeWidth DIPs into AtlasShape.
func (c *PathCache) BakeStroke(cmds []PathCmd, strokeWidth, scale float32) *BakedPath {
	if !(strokeWidth > 0) || !isFinite32(strokeWidth) {
		strokeWidth = 1
	}
	return c.bake(cmds, true, strokeWidth, FillEvenOdd, scale)
}

// Clear discards c's Go-side BakedPath index (ShapeAtlas reclaims stale pages via residency).
func (c *PathCache) Clear() {
	if c != nil {
		clear(c.entries)
	}
}

// EmitFill ensures the path is resident and appends its retained AtlasShape primitive.
func (c *PathCache) EmitFill(dst []scene.Primitive, layer scene.LayerID, cmds []PathCmd, rule FillRule, scale, ox, oy float32, colorParam scene.ParamID, inlineRGBA uint32) []scene.Primitive {
	bp := c.BakeFill(cmds, rule, scale)
	if bp == nil || !bp.Img.OK {
		return dst
	}
	return append(dst, bp.Primitive(layer, ox, oy, colorParam, inlineRGBA))
}

// EmitStroke ensures the stroked path is resident and appends its retained AtlasShape primitive.
func (c *PathCache) EmitStroke(dst []scene.Primitive, layer scene.LayerID, cmds []PathCmd, strokeWidth, scale, ox, oy float32, colorParam scene.ParamID, inlineRGBA uint32) []scene.Primitive {
	bp := c.BakeStroke(cmds, strokeWidth, scale)
	if bp == nil || !bp.Img.OK {
		return dst
	}
	return append(dst, bp.Primitive(layer, ox, oy, colorParam, inlineRGBA))
}

func (c *PathCache) bake(cmds []PathCmd, isStroke bool, strokeWidth float32, rule FillRule, scale float32) *BakedPath {
	if c == nil || c.rt == nil || c.rt.Text == nil || len(cmds) == 0 {
		return nil
	}
	if !(scale > 0) || !isFinite32(scale) {
		scale = 1
	} else if scale > 8 {
		scale = 8
	}
	key := hashPath(cmds, isStroke, strokeWidth, rule, scale)
	if bp, ok := c.entries[key]; ok {
		if bp.Valid(c.rt.AtlasPool) {
			return bp
		}
		// Page reclaimed under memory pressure: keep same key and re-bake transparently.
	}

	var origin [2]float32
	var pixW, pixH int
	var drawnOK bool
	img := c.rt.Text.MaskRetained(key, func() (w, h int, pix []byte) {
		origin, w, h, pix = c.rasterize(cmds, isStroke, strokeWidth, rule, scale)
		pixW, pixH = w, h
		drawnOK = len(pix) > 0
		return w, h, pix
	})
	if !img.OK {
		return nil
	}
	if !drawnOK {
		// Rehydrated directly from Text.MaskRetained internal cache (common across callers).
		boundsOrigin, bw, bh := computePathBounds(cmds, isStroke, strokeWidth, scale)
		origin = boundsOrigin
		pixW, pixH = bw, bh
	}
	bp := &BakedPath{
		Key:    key,
		Img:    img,
		Origin: origin,
		Width:  float32(pixW) / scale,
		Height: float32(pixH) / scale,
		Scale:  scale,
	}
	if len(c.entries) >= 512 {
		clear(c.entries)
	}
	c.entries[key] = bp
	return bp
}

func hashPath(cmds []PathCmd, isStroke bool, strokeWidth float32, rule FillRule, scale float32) uint64 {
	h := fnv.New64a()
	var buf [32]byte
	// Namespace tag separating PathCache keys from caller arbitrary uint64 Mask keys.
	copy(buf[:4], "ETCH")
	if isStroke {
		buf[4] = 1
	}
	buf[5] = byte(rule)
	binary.LittleEndian.PutUint32(buf[6:10], math.Float32bits(strokeWidth))
	binary.LittleEndian.PutUint32(buf[10:14], math.Float32bits(scale))
	_, _ = h.Write(buf[:14])
	for _, cmd := range cmds {
		buf[0] = byte(cmd.Op)
		binary.LittleEndian.PutUint32(buf[1:5], math.Float32bits(cmd.X0))
		binary.LittleEndian.PutUint32(buf[5:9], math.Float32bits(cmd.Y0))
		binary.LittleEndian.PutUint32(buf[9:13], math.Float32bits(cmd.X1))
		binary.LittleEndian.PutUint32(buf[13:17], math.Float32bits(cmd.Y1))
		binary.LittleEndian.PutUint32(buf[17:21], math.Float32bits(cmd.X2))
		binary.LittleEndian.PutUint32(buf[21:25], math.Float32bits(cmd.Y2))
		_, _ = h.Write(buf[:25])
	}
	return h.Sum64() | (uint64(1) << 63)
}

func computePathBounds(cmds []PathCmd, isStroke bool, strokeWidth, scale float32) (origin [2]float32, w, h int) {
	contours := flattenPath(nil, cmds, scale)
	if len(contours) == 0 {
		return origin, 0, 0
	}
	minX, minY := float32(math.Inf(1)), float32(math.Inf(1))
	maxX, maxY := float32(math.Inf(-1)), float32(math.Inf(-1))
	for _, ct := range contours {
		for _, p := range ct.pts {
			minX, minY = min(minX, p.x), min(minY, p.y)
			maxX, maxY = max(maxX, p.x), max(maxY, p.y)
		}
	}
	if !isFinite32(minX) || !isFinite32(maxX) || !isFinite32(minY) || !isFinite32(maxY) {
		return origin, 0, 0
	}
	padPx := float32(1)
	if isStroke {
		padPx += max(strokeWidth*scale*0.5, 0.5) + 1
	}
	x0 := float32(math.Floor(float64(minX - padPx)))
	y0 := float32(math.Floor(float64(minY - padPx)))
	x1 := float32(math.Ceil(float64(maxX + padPx)))
	y1 := float32(math.Ceil(float64(maxY + padPx)))
	w = max(min(int(x1-x0), 2048), 1)
	h = max(min(int(y1-y0), 2048), 1)
	return [2]float32{x0 / scale, y0 / scale}, w, h
}

func (c *PathCache) rasterize(cmds []PathCmd, isStroke bool, strokeWidth float32, rule FillRule, scale float32) (origin [2]float32, w, h int, pix []byte) {
	c.flatScratch = flattenPath(c.flatScratch[:0], cmds, scale)
	contours := c.flatScratch
	if len(contours) == 0 {
		return origin, 0, 0, nil
	}
	minX, minY := float32(math.Inf(1)), float32(math.Inf(1))
	maxX, maxY := float32(math.Inf(-1)), float32(math.Inf(-1))
	for _, ct := range contours {
		for _, p := range ct.pts {
			minX, minY = min(minX, p.x), min(minY, p.y)
			maxX, maxY = max(maxX, p.x), max(maxY, p.y)
		}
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
	w = min(max(int(math.Ceil(float64(maxX+padPx))-float64(ox)), 1), 2048)
	h = min(max(int(math.Ceil(float64(maxY+padPx))-float64(oy)), 1), 2048)
	pix = make([]byte, w*h)

	if isStroke {
		// Analytic capsule-distance coverage per pixel along flattened segments.
		type seg struct{ ax, ay, bx, by, lenSq float32 }
		var segs []seg
		for _, ct := range contours {
			n := len(ct.pts)
			if n < 2 {
				continue
			}
			for i := 0; i < n-1; i++ {
				ax, ay := ct.pts[i].x-ox, ct.pts[i].y-oy
				bx, by := ct.pts[i+1].x-ox, ct.pts[i+1].y-oy
				dx, dy := bx-ax, by-ay
				segs = append(segs, seg{ax, ay, bx, by, dx*dx + dy*dy})
			}
			if ct.closed {
				ax, ay := ct.pts[n-1].x-ox, ct.pts[n-1].y-oy
				bx, by := ct.pts[0].x-ox, ct.pts[0].y-oy
				dx, dy := bx-ax, by-ay
				segs = append(segs, seg{ax, ay, bx, by, dx*dx + dy*dy})
			}
		}
		if len(segs) == 0 {
			return [2]float32{ox / scale, oy / scale}, w, h, nil
		}
		for py := range h {
			cy := float32(py) + 0.5
			row := pix[py*w:]
			for px := range w {
				cx := float32(px) + 0.5
				minDist := float32(math.MaxFloat32)
				for _, s := range segs {
					var d float32
					if s.lenSq <= 1e-6 {
						dx, dy := cx-s.ax, cy-s.ay
						d = float32(math.Hypot(float64(dx), float64(dy)))
					} else {
						t := ((cx-s.ax)*(s.bx-s.ax) + (cy-s.ay)*(s.by-s.ay)) / s.lenSq
						if t < 0 {
							t = 0
						} else if t > 1 {
							t = 1
						}
						dx, dy := cx-(s.ax+t*(s.bx-s.ax)), cy-(s.ay+t*(s.by-s.ay))
						d = float32(math.Hypot(float64(dx), float64(dy)))
					}
					if d < minDist {
						minDist = d
					}
				}
				cov := halfStroke + 0.5 - minDist
				if cov > 0 {
					if cov > 1 {
						cov = 1
					}
					row[px] = uint8(cov*255 + 0.5)
				}
			}
		}
		return [2]float32{ox / scale, oy / scale}, w, h, pix
	}

	// Fill: 4x4 stratified supersampled scanline winding rasterizer.
	type edge struct{ x0, y0, x1, y1 float32; dir int }
	type cross struct{ x float32; dir int }
	var edges []edge
	for _, ct := range contours {
		n := len(ct.pts)
		if n < 2 {
			continue
		}
		for i := range n {
			j := (i + 1) % n
			x0, y0 := ct.pts[i].x-ox, ct.pts[i].y-oy
			x1, y1 := ct.pts[j].x-ox, ct.pts[j].y-oy
			if y0 == y1 {
				continue
			}
			dir := 1
			if y0 > y1 {
				x0, y0, x1, y1 = x1, y1, x0, y0
				dir = -1
			}
			edges = append(edges, edge{x0, y0, x1, y1, dir})
		}
	}
	if len(edges) == 0 {
		return [2]float32{ox / scale, oy / scale}, w, h, nil
	}

	const subN = 4
	const invSub = 1.0 / float32(subN)
	var covRowBuf [2048]uint8
	var xs []cross
	for py := range h {
		covRow := covRowBuf[:w]
		clear(covRow)
		for sy := range subN {
			sampleY := float32(py) + (float32(sy)+0.5)*invSub
			xs = xs[:0]
			for _, e := range edges {
				if sampleY < e.y0 || sampleY >= e.y1 {
					continue
				}
				ix := e.x0 + (sampleY-e.y0)*(e.x1-e.x0)/(e.y1-e.y0)
				xs = append(xs, cross{ix, e.dir})
			}
			if len(xs) == 0 {
				continue
			}
			slices.SortFunc(xs, func(a, b cross) int { return cmp.Compare(a.x, b.x) })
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
	return [2]float32{ox / scale, oy / scale}, w, h, pix
}

func flattenPath(dst []polyContour, cmds []PathCmd, scale float32) []polyContour {
	out := dst[:0]
	var cur polyContour
	var sx, sy, px, py float32
	hasCur := false
	flush := func() {
		if hasCur && len(cur.pts) > 0 {
			out = append(out, cur)
			cur = polyContour{}
		}
		hasCur = false
	}
	for _, c := range cmds {
		switch c.Op {
		case PathMove:
			flush()
			x, y := c.X0*scale, c.Y0*scale
			sx, sy, px, py = x, y, x, y
			cur.pts = append(cur.pts, polyPt{x, y})
			hasCur = true
		case PathLine:
			if !hasCur {
				cur.pts = append(cur.pts, polyPt{px, py})
				hasCur = true
			}
			x, y := c.X0*scale, c.Y0*scale
			if x != px || y != py {
				cur.pts = append(cur.pts, polyPt{x, y})
				px, py = x, y
			}
		case PathQuad:
			if !hasCur {
				cur.pts = append(cur.pts, polyPt{px, py})
				hasCur = true
			}
			cx, cy := c.X0*scale, c.Y0*scale
			ex, ey := c.X1*scale, c.Y1*scale
			cur.pts = flattenQuad(cur.pts, px, py, cx, cy, ex, ey, 0)
			px, py = ex, ey
		case PathCubic:
			if !hasCur {
				cur.pts = append(cur.pts, polyPt{px, py})
				hasCur = true
			}
			c1x, c1y := c.X0*scale, c.Y0*scale
			c2x, c2y := c.X1*scale, c.Y1*scale
			ex, ey := c.X2*scale, c.Y2*scale
			cur.pts = flattenCubic(cur.pts, px, py, c1x, c1y, c2x, c2y, ex, ey, 0)
			px, py = ex, ey
		case PathClose:
			if hasCur {
				cur.closed = true
				flush()
				px, py = sx, sy
			}
		}
	}
	flush()
	return out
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

func isFinite32(v float32) bool {
	return !math.IsNaN(float64(v)) && !math.IsInf(float64(v), 0)
}
