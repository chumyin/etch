package engine

import (
	"github.com/ekesti/etch/internal/content"
	"github.com/ekesti/etch/internal/gpu"
	"github.com/ekesti/etch/internal/hit"
	"github.com/ekesti/etch/internal/scene"
)

// Canvas is a low-overhead retained custom-canvas escape hatch (.Draw / DrawOver)
// exposing direct access to retained ChunkIDs, LayerIDs, TextBlocks, PathCache,
// pinned GPU ImageHandles, and spatial hit Regions without widget-tree overhead.
type Canvas struct {
	surf             *Surface
	layer            scene.LayerID
	zOrder           int32
	chunk            scene.ChunkID
	prims            []scene.Primitive
	pinned           []gpu.ImageHandle
	hitOwner         uint32
	persistHitOwner  uint32
	hasTransientHits bool
	hasPersistHits   bool
	drawFn           func(c *Canvas)
	overFn           func(c *Canvas)
	overZ            int32
	overID           scene.ChunkID
	overBuf          []scene.Primitive
	subChunks        []scene.ChunkID
	subBuf           []scene.Primitive
	paths            *PathCache
}

// NewCanvas allocates a retained Canvas on s mapped to layer.
func NewCanvas(s *Surface, layer scene.LayerID, zOrder int32) *Canvas {
	var paths *PathCache
	var hitOwner, persistHitOwner uint32
	if s != nil {
		hitOwner = s.allocHitOwner()
		persistHitOwner = s.allocHitOwner()
		if s.rt != nil {
			if s.rt.Paths == nil {
				s.rt.Paths = NewPathCache(s.rt)
			}
			paths = s.rt.Paths
		}
	}
	return &Canvas{
		surf:            s,
		layer:           layer,
		zOrder:          zOrder,
		overZ:           zOrder + 1024,
		prims:           make([]scene.Primitive, 0, 32),
		hitOwner:        hitOwner,
		persistHitOwner: persistHitOwner,
		paths:           paths,
	}
}

// Surface returns the parent engine.Surface.
func (c *Canvas) Surface() *Surface {
	if c == nil {
		return nil
	}
	return c.surf
}

// Scene returns the retained scene.Scene.
func (c *Canvas) Scene() *scene.Scene {
	if c == nil || c.surf == nil {
		return nil
	}
	return c.surf.sc
}

// Layer returns the owning scene.LayerID.
func (c *Canvas) Layer() scene.LayerID { return c.layer }

// Paths returns this canvas's retained AtlasShape PathCache.
func (c *Canvas) Paths() *PathCache { return c.paths }

// SetDraw registers the retained base canvas callback (e.g. page / PDF content).
// Passing nil clears and frees the base canvas chunk.
func (c *Canvas) SetDraw(fn func(c *Canvas)) {
	if c == nil {
		return
	}
	c.drawFn = fn
	if fn == nil && c.surf != nil && c.surf.sc != nil && c.chunk != 0 {
		c.surf.sc.FreeChunk(c.chunk)
		c.chunk = 0
	}
	if c.surf != nil {
		c.surf.MarkDirty(content.DirtyPaint)
	}
}

// SetDrawOver registers a post-content overlay draw callback on the canvas layer.
// Passing nil clears and frees the overlay chunk.
func (c *Canvas) SetDrawOver(fn func(c *Canvas)) {
	if c == nil {
		return
	}
	c.overFn = fn
	if fn == nil && c.surf != nil && c.surf.sc != nil && c.overID != 0 {
		c.surf.sc.FreeChunk(c.overID)
		c.overID = 0
	}
	if c.surf != nil {
		c.surf.MarkDirty(content.DirtyPaint)
	}
}

// AddPrimitive appends p into the active pass chunk buffer.
func (c *Canvas) AddPrimitive(p scene.Primitive) {
	if p.LayerID == 0 && c.layer != 0 {
		p.LayerID = c.layer
	}
	c.prims = append(c.prims, p)
}

// AddPathFill rasterizes and appends a retained AtlasShape filled vector path.
func (c *Canvas) AddPathFill(cmds []PathCmd, rule FillRule, ox, oy float32, colorParam scene.ParamID, inlineRGBA uint32) {
	if c == nil || c.paths == nil {
		return
	}
	scale := float32(1)
	if c.surf != nil && c.surf.scale > 0 {
		scale = c.surf.scale
	}
	c.prims = c.paths.EmitFill(c.prims, c.layer, cmds, rule, scale, ox, oy, colorParam, inlineRGBA)
}

// AddPathStroke rasterizes and appends a retained AtlasShape stroked vector path.
func (c *Canvas) AddPathStroke(cmds []PathCmd, strokeWidth, ox, oy float32, colorParam scene.ParamID, inlineRGBA uint32) {
	if c == nil || c.paths == nil {
		return
	}
	scale := float32(1)
	if c.surf != nil && c.surf.scale > 0 {
		scale = c.surf.scale
	}
	c.prims = c.paths.EmitStroke(c.prims, c.layer, cmds, strokeWidth, scale, ox, oy, colorParam, inlineRGBA)
}

// PinImage allocates and pins a texture/PDF tile in Runtime.Images until UnpinAll/Free.
func (c *Canvas) PinImage(w, h, stride int, format gpu.ImageFormat, pix []byte) (gpu.ImageHandle, bool) {
	if c == nil || c.surf == nil || c.surf.rt == nil || c.surf.rt.Images == nil {
		return gpu.ImageHandle{}, false
	}
	imgCache := c.surf.rt.Images
	handle, ok := imgCache.AllocHandle(w, h, stride, format, pix)
	if !ok {
		return gpu.ImageHandle{}, false
	}
	imgCache.Pin(handle.ID)
	c.pinned = append(c.pinned, handle)
	return handle, true
}

// UnpinImage unpins and removes a single pinned ImageHandle from c in O(1) swap-remove.
func (c *Canvas) UnpinImage(handle gpu.ImageHandle) bool {
	if c == nil || handle.ID == 0 {
		return false
	}
	idx := -1
	for i, h := range c.pinned {
		if h.ID == handle.ID && (handle.Generation == 0 || h.Generation == handle.Generation) {
			idx = i
			break
		}
	}
	if idx < 0 {
		return false
	}
	h := c.pinned[idx]
	last := len(c.pinned) - 1
	c.pinned[idx] = c.pinned[last]
	c.pinned = c.pinned[:last]
	if c.surf != nil && c.surf.rt != nil && c.surf.rt.Images != nil {
		c.surf.rt.Images.Unpin(h.ID)
		c.surf.rt.Images.RemoveHandle(h)
	}
	return true
}

// PinnedCount returns the number of ImageHandles currently pinned by c.
func (c *Canvas) PinnedCount() int {
	if c == nil {
		return 0
	}
	return len(c.pinned)
}

// UnpinAll unpins and removes all ImageHandles pinned through c.
func (c *Canvas) UnpinAll() {
	if c == nil {
		return
	}
	if c.surf != nil && c.surf.rt != nil && c.surf.rt.Images != nil {
		for _, h := range c.pinned {
			c.surf.rt.Images.Unpin(h.ID)
			c.surf.rt.Images.RemoveHandle(h)
		}
	}
	c.pinned = c.pinned[:0]
}

// AddImage emits a retained textured quad for a pinned ImageHandle.
func (c *Canvas) AddImage(handle gpu.ImageHandle, x, y, w, h, radius float32, tintParam scene.ParamID) {
	if handle.ID == 0 {
		return
	}
	c.prims = append(c.prims, scene.ImagePrimitive(c.layer, handle.ID, x, y, w, h, 0, 0, 1, 1, radius, tintParam))
}

// AddHitRegion registers a transient retained hit region owned by c on the
// Surface's HitIndex; transient regions are cleared in O(N) on Flush and Free.
func (c *Canvas) AddHitRegion(r hit.Region) {
	if c == nil || c.surf == nil || c.surf.hitIndex == nil {
		return
	}
	if r.Layer == 0 && c.layer != 0 {
		r.Layer = c.layer
	}
	r.Owner = c.hitOwner
	c.hasTransientHits = true
	c.surf.hitIndex.Add(r)
}

// AddPersistentHitRegion registers a retained hit region owned by c that
// survives Flush() calls until explicitly removed or Canvas.Free().
func (c *Canvas) AddPersistentHitRegion(r hit.Region) {
	if c == nil || c.surf == nil || c.surf.hitIndex == nil {
		return
	}
	if r.Layer == 0 && c.layer != 0 {
		r.Layer = c.layer
	}
	r.Owner = c.persistHitOwner
	c.hasPersistHits = true
	c.surf.hitIndex.Add(r)
}

// RemovePersistentHitRegion removes a persistent hit region belonging to c by nodeID.
func (c *Canvas) RemovePersistentHitRegion(nodeID uint64) bool {
	if c == nil || c.surf == nil || c.surf.hitIndex == nil || !c.hasPersistHits {
		return false
	}
	return c.surf.hitIndex.RemoveOwnedNode(c.persistHitOwner, nodeID)
}

func (c *Canvas) clearTransientHitRegions() {
	if c.hasTransientHits && c.surf != nil && c.surf.hitIndex != nil {
		c.surf.hitIndex.RemoveOwner(c.hitOwner)
	}
	c.hasTransientHits = false
}

// Flush runs SetDraw and SetDrawOver hooks (or commits direct AddPrimitive draws)
// and patches the Canvas's retained chunks cleanly.
func (c *Canvas) Flush() {
	if c == nil || c.surf == nil || c.surf.sc == nil {
		return
	}
	c.clearTransientHitRegions()
	if c.drawFn != nil {
		c.prims = c.prims[:0]
		c.drawFn(c)
		c.commitChunk(&c.chunk, c.zOrder, c.prims)
		c.prims = c.prims[:0]
	} else if len(c.prims) > 0 {
		c.commitChunk(&c.chunk, c.zOrder, c.prims)
		c.prims = c.prims[:0]
	}
	if c.overFn != nil {
		saved := c.prims
		c.overBuf = c.overBuf[:0]
		c.prims = c.overBuf
		c.overFn(c)
		c.overBuf = c.prims
		c.prims = saved
		c.commitChunk(&c.overID, c.overZ, c.overBuf)
	}
}

func (c *Canvas) commitChunk(id *scene.ChunkID, zOrder int32, prims []scene.Primitive) {
	if *id == 0 {
		*id = c.surf.sc.AllocChunk(c.layer, zOrder, prims)
		return
	}
	if !c.surf.sc.UpdateChunk(*id, prims) {
		*id = c.surf.sc.AllocChunk(c.layer, zOrder, prims)
	}
}

// Free releases the Canvas's chunks, sub-chunks, hit regions, and pinned ImageHandles.
func (c *Canvas) Free() {
	if c == nil {
		return
	}
	c.clearTransientHitRegions()
	if c.hasPersistHits && c.surf != nil && c.surf.hitIndex != nil {
		c.surf.hitIndex.RemoveOwner(c.persistHitOwner)
	}
	c.hasPersistHits = false
	if c.surf != nil && c.surf.sc != nil {
		if c.chunk != 0 {
			c.surf.sc.FreeChunk(c.chunk)
			c.chunk = 0
		}
		if c.overID != 0 {
			c.surf.sc.FreeChunk(c.overID)
			c.overID = 0
		}
		for _, id := range c.subChunks {
			if id != 0 {
				c.surf.sc.FreeChunk(id)
			}
		}
	}
	c.subChunks = c.subChunks[:0]
	c.UnpinAll()
}

// AllocSubChunk allocates an independent retained primitive chunk owned by c
// that survives Canvas.Flush() and is automatically freed on Canvas.Free().
func (c *Canvas) AllocSubChunk(zOrder int32, prims []scene.Primitive) scene.ChunkID {
	if c == nil || c.surf == nil || c.surf.sc == nil {
		return 0
	}
	p := c.prepareSubPrims(prims)
	id := c.surf.sc.AllocChunk(c.layer, zOrder, p)
	if id != 0 {
		c.subChunks = append(c.subChunks, id)
		c.surf.MarkDirty(content.DirtyPaint)
	}
	return id
}

// UpdateSubChunk replaces primitives in an owned sub-chunk (in place when capacity permits).
func (c *Canvas) UpdateSubChunk(id scene.ChunkID, prims []scene.Primitive) bool {
	if c == nil || c.surf == nil || c.surf.sc == nil || c.ownsSubChunk(id) < 0 {
		return false
	}
	p := c.prepareSubPrims(prims)
	if !c.surf.sc.UpdateChunk(id, p) {
		return false
	}
	c.surf.MarkDirty(content.DirtyPaint)
	return true
}

// PatchSubChunk updates a single 64-byte primitive inside an owned sub-chunk in place
// with zero heap allocations.
func (c *Canvas) PatchSubChunk(id scene.ChunkID, primIdx int, p scene.Primitive) bool {
	if c == nil || c.surf == nil || c.surf.sc == nil || c.ownsSubChunk(id) < 0 {
		return false
	}
	if p.LayerID == 0 && c.layer != 0 {
		p.LayerID = c.layer
	}
	if !c.surf.sc.PatchPrimitive(id, primIdx, p) {
		return false
	}
	c.surf.MarkDirty(content.DirtyPaint)
	return true
}

// FreeSubChunk frees an owned sub-chunk and removes it from c.
func (c *Canvas) FreeSubChunk(id scene.ChunkID) bool {
	if c == nil || c.surf == nil || c.surf.sc == nil {
		return false
	}
	idx := c.ownsSubChunk(id)
	if idx < 0 {
		return false
	}
	last := len(c.subChunks) - 1
	c.subChunks[idx] = c.subChunks[last]
	c.subChunks = c.subChunks[:last]
	ok := c.surf.sc.FreeChunk(id)
	c.surf.MarkDirty(content.DirtyPaint)
	return ok
}

// SubChunkCount returns the number of active retained sub-chunks owned by c.
func (c *Canvas) SubChunkCount() int {
	if c == nil {
		return 0
	}
	return len(c.subChunks)
}

func (c *Canvas) ownsSubChunk(id scene.ChunkID) int {
	if id == 0 {
		return -1
	}
	for i, sid := range c.subChunks {
		if sid == id {
			return i
		}
	}
	return -1
}

func (c *Canvas) prepareSubPrims(prims []scene.Primitive) []scene.Primitive {
	if c.layer == 0 || len(prims) == 0 {
		return prims
	}
	needsStamp := false
	for i := range prims {
		if prims[i].LayerID == 0 {
			needsStamp = true
			break
		}
	}
	if !needsStamp {
		return prims
	}
	if cap(c.subBuf) < len(prims) {
		c.subBuf = make([]scene.Primitive, len(prims))
	} else {
		c.subBuf = c.subBuf[:len(prims)]
	}
	copy(c.subBuf, prims)
	for i := range c.subBuf {
		if c.subBuf[i].LayerID == 0 {
			c.subBuf[i].LayerID = c.layer
		}
	}
	return c.subBuf
}
