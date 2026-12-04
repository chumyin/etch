package canvas

import (
	"math"
	"math/bits"

	"github.com/ekesti/etch/gfx/atlas"
	"github.com/ekesti/etch/gfx/gpu"
	"github.com/ekesti/etch/gfx/paint"
	"github.com/ekesti/etch/gfx/scene"
	"github.com/ekesti/etch/gfx/text"
	"github.com/ekesti/etch/rt/engine"
)

// PathOp identifies one geometric segment command inside a vector PathSpec.
type PathOp = paint.PathOp

const (
	PathMove  = paint.PathMove
	PathLine  = paint.PathLine
	PathQuad  = paint.PathQuad
	PathCubic = paint.PathCubic
	PathClose = paint.PathClose
)

// FillRule controls interior classification for filled vector paths.
type FillRule = paint.FillRule

const (
	FillEvenOdd = paint.FillEvenOdd
	FillNonZero = paint.FillNonZero
)

// PathCmd represents one vector drawing step in logical DIP coordinates.
type PathCmd = paint.PathCmd

// PathBuilder constructs compact PathCmd slices without redundant boilerplate.
type PathBuilder = paint.PathBuilder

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
	if bp == nil || !bp.Img.OK {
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
	defaultPathCacheCap = 1024
	maxRetainedPixBytes = 256 * 1024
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
	rt         *engine.Runtime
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

// PathsFor returns the shared retained PathCache attached to rt, lazily
// initializing it and registering residency and close hooks on first use.
func PathsFor(rt *engine.Runtime) *PathCache {
	if rt == nil {
		return nil
	}
	if pc, ok := rt.PathCache().(*PathCache); ok && pc != nil {
		return pc
	}
	v := rt.EnsurePathCache(func() (any, func(gpu.ResidencyTier), func()) {
		pc := NewPathCache(rt)
		onRes := func(tier gpu.ResidencyTier) {
			switch tier {
			case gpu.ResidencyLowMemory:
				pc.Clear()
			case gpu.ResidencyHidden:
				pc.Trim(pc.Cap() / 4)
			}
		}
		onClose := func() {
			pc.Clear()
		}
		return pc, onRes, onClose
	})
	pc, _ := v.(*PathCache)
	return pc
}

// NewPathCache creates a retained ShapeAtlas path cache backed by rt with default capacity.
func NewPathCache(rt *engine.Runtime) *PathCache {
	return NewPathCacheWithCap(rt, defaultPathCacheCap)
}

// NewPathCacheWithCap creates a retained ShapeAtlas path cache backed by rt
// bounded to maxEntries slots with O(1) LRU eviction.
func NewPathCacheWithCap(rt *engine.Runtime, maxEntries int) *PathCache {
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
		c.releaseSlot(c.tail, true, true)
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
			c.releaseSlot(idx, false, true)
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

func (c *PathCache) releaseSlot(idx int32, forgetMask, pushFree bool) {
	c.unlink(idx)
	key := c.slots[idx].baked.Key
	delete(c.byKey, key)
	if forgetMask && c.rt != nil && c.rt.AtlasPool != nil {
		c.rt.AtlasPool.ForgetMask(key)
	}
	c.slots[idx] = bakedSlot{prev: -1, next: -1}
	if pushFree {
		c.freeList = append(c.freeList, idx)
	}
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
	c.releaseSlot(idx, true, false)
	return idx
}

func mixWord64(h, x uint64) uint64 {
	const (
		k1 uint64 = 0xa0761d6478bd642f
		k2 uint64 = 0xe7037ed1a0b428db
	)
	hi, lo := bits.Mul64(h^x^k1, k2)
	return hi ^ lo
}

func hashPath(cmds []PathCmd, isStroke bool, strokeWidth float32, rule FillRule, scale float32) uint64 {
	// Namespace tag ("ETCH") separates PathCache keys from caller arbitrary uint64 Mask keys.
	h := uint64(0x45544348) | (uint64(rule) << 32) | (uint64(len(cmds)) << 48)
	if isStroke {
		h |= 1 << 40
	}
	h = mixWord64(h, uint64(math.Float32bits(strokeWidth+0))|(uint64(math.Float32bits(scale+0))<<32))
	for _, cmd := range cmds {
		switch cmd.Op {
		case PathClose:
			h = mixWord64(h, uint64(cmd.Op))
		case PathMove, PathLine:
			h = mixWord64(h, uint64(cmd.Op)|(uint64(math.Float32bits(cmd.X0+0))<<32))
			h = mixWord64(h, uint64(math.Float32bits(cmd.Y0+0)))
		case PathQuad:
			h = mixWord64(h, uint64(cmd.Op)|(uint64(math.Float32bits(cmd.X0+0))<<32))
			h = mixWord64(h, uint64(math.Float32bits(cmd.Y0+0))|(uint64(math.Float32bits(cmd.X1+0))<<32))
			h = mixWord64(h, uint64(math.Float32bits(cmd.Y1+0)))
		default:
			h = mixWord64(h, uint64(cmd.Op)|(uint64(math.Float32bits(cmd.X0+0))<<32))
			h = mixWord64(h, uint64(math.Float32bits(cmd.Y0+0))|(uint64(math.Float32bits(cmd.X1+0))<<32))
			h = mixWord64(h, uint64(math.Float32bits(cmd.Y1+0))|(uint64(math.Float32bits(cmd.X2+0))<<32))
			h = mixWord64(h, uint64(math.Float32bits(cmd.Y2+0)))
		}
	}
	h ^= h >> 33
	h *= 0xff51afd7ed558ccd
	h ^= h >> 33
	return h | (uint64(1) << 63)
}
