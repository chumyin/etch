package engine

import (
	"cmp"
	"encoding/binary"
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
	if bp == nil || !bp.Img.OK || pool == nil {
		return false
	}
	return pool.MaskValid(atlas.PageID(bp.Img.Page), bp.Img.Gen)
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

const (
	defaultPathCacheCap  = 1024
	maxRetainedPixBytes  = 256 * 1024
)

type bakedSlot struct {
	baked BakedPath
	prev  int32 // -1 = none (MRU head)
	next  int32 // -1 = none (LRU tail)
	used  bool
}

// PathCache flattens, supersamples, and caches arbitrary vector fills and strokes
// into L0 AtlasShape using a pointer-free noscan slot table and intrusive O(1)
// LRU eviction so repeated frames execute with zero Bezier flattening and zero allocs.
type PathCache struct {
	rt         *Runtime
	byKey      map[uint64]int32
	slots      []bakedSlot
	freeList   []int32
	head       int32 // MRU (-1 if empty)
	tail       int32 // LRU (-1 if empty)
	maxEntries int
	// pointer-free scratch slices reused across bake misses
	ptsScratch     []polyPt
	contourScratch []contourSpan
	segsScratch    []strokeSeg
	edgesScratch   []fillEdge
	xsScratch      []fillCross
	pixScratch     []byte
}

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

// NewPathCache creates a retained ShapeAtlas path cache backed by rt with default capacity.
func NewPathCache(rt *Runtime) *PathCache {
	return NewPathCacheWithCap(rt, defaultPathCacheCap)
}

// NewPathCacheWithCap creates a retained ShapeAtlas path cache backed by rt
// bounded to maxEntries slots with O(1) LRU eviction.
func NewPathCacheWithCap(rt *Runtime, maxEntries int) *PathCache {
	if maxEntries < 1 {
		maxEntries = defaultPathCacheCap
	}
	initCap := min(maxEntries, 32)
	return &PathCache{
		rt:         rt,
		byKey:      make(map[uint64]int32, initCap),
		slots:      make([]bakedSlot, 0, initCap),
		freeList:   make([]int32, 0, initCap),
		head:       -1,
		tail:       -1,
		maxEntries: maxEntries,
	}
}

// Len returns the number of cached paths currently held in c.
func (c *PathCache) Len() int {
	if c == nil {
		return 0
	}
	return len(c.byKey)
}

// Cap returns the maximum slot capacity before LRU eviction triggers.
func (c *PathCache) Cap() int {
	if c == nil {
		return 0
	}
	return c.maxEntries
}

// BakeFill flattens and caches a filled vector path at scale into AtlasShape.
// The returned *BakedPath points into cache slot storage and is borrowed until
// the next mutating Bake/Trim/Clear call.
func (c *PathCache) BakeFill(cmds []PathCmd, rule FillRule, scale float32) *BakedPath {
	return c.bake(cmds, false, 0, rule, scale)
}

// BakeStroke flattens and caches a stroked vector path with strokeWidth DIPs into AtlasShape.
// The returned *BakedPath points into cache slot storage and is borrowed until
// the next mutating Bake/Trim/Clear call.
func (c *PathCache) BakeStroke(cmds []PathCmd, strokeWidth, scale float32) *BakedPath {
	if !(strokeWidth > 0) || !isFinite32(strokeWidth) {
		strokeWidth = 1
	}
	return c.bake(cmds, true, strokeWidth, FillEvenOdd, scale)
}

// Clear discards c's Go-side BakedPath slots and forgets their keys in AtlasPool.
func (c *PathCache) Clear() {
	if c == nil {
		return
	}
	if c.rt != nil && c.rt.AtlasPool != nil {
		for k := range c.byKey {
			c.rt.AtlasPool.ForgetMask(k)
		}
	}
	clear(c.byKey)
	c.slots = c.slots[:0]
	c.freeList = c.freeList[:0]
	c.head = -1
	c.tail = -1
}

// Trim evicts LRU entries until Len() <= maxEntries.
func (c *PathCache) Trim(maxEntries int) {
	if c == nil {
		return
	}
	if maxEntries <= 0 {
		c.Clear()
		return
	}
	for len(c.byKey) > maxEntries && c.tail >= 0 {
		idx := c.tail
		c.unlink(idx)
		key := c.slots[idx].baked.Key
		delete(c.byKey, key)
		if c.rt != nil && c.rt.AtlasPool != nil {
			c.rt.AtlasPool.ForgetMask(key)
		}
		c.slots[idx] = bakedSlot{prev: -1, next: -1}
		c.freeList = append(c.freeList, idx)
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
	if idx, ok := c.byKey[key]; ok && c.slots[idx].used {
		if c.slots[idx].baked.Valid(c.rt.AtlasPool) {
			c.moveToFront(idx)
			return &c.slots[idx].baked
		}
		// Page reclaimed under memory pressure: keep slot and re-bake transparently.
		bp, bakedOK := c.rasterizeToBaked(key, cmds, isStroke, strokeWidth, rule, scale)
		if !bakedOK {
			c.unlink(idx)
			delete(c.byKey, key)
			c.slots[idx] = bakedSlot{prev: -1, next: -1}
			c.freeList = append(c.freeList, idx)
			return nil
		}
		c.slots[idx].baked = bp
		c.moveToFront(idx)
		return &c.slots[idx].baked
	}

	bp, bakedOK := c.rasterizeToBaked(key, cmds, isStroke, strokeWidth, rule, scale)
	if !bakedOK {
		return nil
	}

	var idx int32
	if n := len(c.freeList); n > 0 {
		idx = c.freeList[n-1]
		c.freeList = c.freeList[:n-1]
	} else if len(c.slots) < c.maxEntries {
		idx = int32(len(c.slots))
		c.slots = append(c.slots, bakedSlot{prev: -1, next: -1})
	} else {
		idx = c.evictTail()
		if idx < 0 {
			return nil
		}
	}

	c.slots[idx] = bakedSlot{
		baked: bp,
		prev:  -1,
		next:  -1,
		used:  true,
	}
	c.byKey[key] = idx
	c.pushFront(idx)
	return &c.slots[idx].baked
}

func (c *PathCache) rasterizeToBaked(key uint64, cmds []PathCmd, isStroke bool, strokeWidth float32, rule FillRule, scale float32) (BakedPath, bool) {
	img := c.rt.Text.MaskRetainedOrigin(key, func() (origin [2]float32, w, h int, pix []byte) {
		return c.rasterize(cmds, isStroke, strokeWidth, rule, scale)
	})
	if !img.OK || img.W == 0 || img.H == 0 {
		return BakedPath{}, false
	}
	return BakedPath{
		Key:    key,
		Img:    img,
		Origin: [2]float32{img.Left, img.Top},
		Width:  float32(img.W) / scale,
		Height: float32(img.H) / scale,
		Scale:  scale,
	}, true
}

func (c *PathCache) moveToFront(idx int32) {
	if c.head == idx {
		return
	}
	c.unlink(idx)
	c.pushFront(idx)
}

func (c *PathCache) unlink(idx int32) {
	slot := &c.slots[idx]
	prev := slot.prev
	next := slot.next
	if prev >= 0 {
		c.slots[prev].next = next
	} else if c.head == idx {
		c.head = next
	}
	if next >= 0 {
		c.slots[next].prev = prev
	} else if c.tail == idx {
		c.tail = prev
	}
	slot.prev = -1
	slot.next = -1
}

func (c *PathCache) pushFront(idx int32) {
	slot := &c.slots[idx]
	slot.prev = -1
	slot.next = c.head
	if c.head >= 0 {
		c.slots[c.head].prev = idx
	} else {
		c.tail = idx
	}
	c.head = idx
}

func (c *PathCache) evictTail() int32 {
	idx := c.tail
	if idx < 0 {
		return -1
	}
	c.unlink(idx)
	key := c.slots[idx].baked.Key
	delete(c.byKey, key)
	if c.rt != nil && c.rt.AtlasPool != nil {
		c.rt.AtlasPool.ForgetMask(key)
	}
	c.slots[idx] = bakedSlot{prev: -1, next: -1}
	return idx
}

func hashPath(cmds []PathCmd, isStroke bool, strokeWidth float32, rule FillRule, scale float32) uint64 {
	const (
		offset64 uint64 = 14695981039346656037
		prime64  uint64 = 1099511628211
	)
	h := offset64
	var buf [25]byte
	// Namespace tag separating PathCache keys from caller arbitrary uint64 Mask keys.
	copy(buf[:4], "ETCH")
	if isStroke {
		buf[4] = 1
	}
	buf[5] = byte(rule)
	binary.LittleEndian.PutUint32(buf[6:10], math.Float32bits(strokeWidth))
	binary.LittleEndian.PutUint32(buf[10:14], math.Float32bits(scale))
	for _, b := range buf[:14] {
		h ^= uint64(b)
		h *= prime64
	}
	for _, cmd := range cmds {
		buf[0] = byte(cmd.Op)
		binary.LittleEndian.PutUint32(buf[1:5], math.Float32bits(cmd.X0))
		binary.LittleEndian.PutUint32(buf[5:9], math.Float32bits(cmd.Y0))
		binary.LittleEndian.PutUint32(buf[9:13], math.Float32bits(cmd.X1))
		binary.LittleEndian.PutUint32(buf[13:17], math.Float32bits(cmd.Y1))
		binary.LittleEndian.PutUint32(buf[17:21], math.Float32bits(cmd.X2))
		binary.LittleEndian.PutUint32(buf[21:25], math.Float32bits(cmd.Y2))
		for _, b := range buf[:25] {
			h ^= uint64(b)
			h *= prime64
		}
	}
	return h | (uint64(1) << 63)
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
	w = min(max(int(math.Ceil(float64(maxX+padPx))-float64(ox)), 1), 2048)
	h = min(max(int(math.Ceil(float64(maxY+padPx))-float64(oy)), 1), 2048)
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

	if isStroke {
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
				ax, ay := cpts[i].x-ox, cpts[i].y-oy
				bx, by := cpts[i+1].x-ox, cpts[i+1].y-oy
				dx, dy := bx-ax, by-ay
				segs = append(segs, strokeSeg{
					ax: ax, ay: ay, bx: bx, by: by, lenSq: dx*dx + dy*dy,
					minX: min(ax, bx) - expand, maxX: max(ax, bx) + expand,
					minY: min(ay, by) - expand, maxY: max(ay, by) + expand,
				})
			}
			if ct.closed {
				ax, ay := cpts[n-1].x-ox, cpts[n-1].y-oy
				bx, by := cpts[0].x-ox, cpts[0].y-oy
				dx, dy := bx-ax, by-ay
				segs = append(segs, strokeSeg{
					ax: ax, ay: ay, bx: bx, by: by, lenSq: dx*dx + dy*dy,
					minX: min(ax, bx) - expand, maxX: max(ax, bx) + expand,
					minY: min(ay, by) - expand, maxY: max(ay, by) + expand,
				})
			}
		}
		c.segsScratch = segs
		if len(segs) == 0 {
			return [2]float32{ox / scale, oy / scale}, w, h, nil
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
		return [2]float32{ox / scale, oy / scale}, w, h, pix
	}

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
		return [2]float32{ox / scale, oy / scale}, w, h, nil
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
	return [2]float32{ox / scale, oy / scale}, w, h, pix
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

func isFinite32(v float32) bool {
	return !math.IsNaN(float64(v)) && !math.IsInf(float64(v), 0)
}
