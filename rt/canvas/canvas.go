package canvas

import (
	"github.com/ekesti/etch/gfx/geom"
	"github.com/ekesti/etch/gfx/gpu"
	"github.com/ekesti/etch/gfx/scene"
	"github.com/ekesti/etch/internal/os/content"
	"github.com/ekesti/etch/rt/engine"
	"github.com/ekesti/etch/rt/hit"
)

type subChunkEntry struct {
	id     scene.ChunkID
	zOrder int32
}

// Canvas is a low-overhead retained custom-canvas escape hatch (.Draw / DrawOver)
// exposing direct access to retained ChunkIDs, LayerIDs, TextBlocks, PathCache,
// pinned GPU ImageHandles, and spatial hit Regions without widget-tree overhead.
type Canvas struct {
	surf                *engine.Surface
	layer               scene.LayerID
	zOrder              int32
	chunk               scene.ChunkID
	prims               []scene.Primitive
	pinned              []gpu.ImageHandle
	hitOwner            uint32
	persistHitOwner     uint32
	hasTransientHits    bool
	hasPersistHits      bool
	drawFn              func(c *Canvas)
	overFn              func(c *Canvas)
	overLayer           scene.LayerID
	overZ               int32
	overID              scene.ChunkID
	overBuf             []scene.Primitive
	subChunks           []subChunkEntry
	paths               *PathCache
	baseBrushes         []scene.BrushID
	overBrushes         []scene.BrushID
	stageBrushes        []scene.BrushID
	reuseBrushes        []scene.BrushID
	reuseCursor         int
	baseParams          []scene.ParamID
	overParams          []scene.ParamID
	stageParams         []scene.ParamID
	reuseParams         []scene.ParamID
	reuseParamCursor    int
	baseCustomBinds     []uint16
	overCustomBinds     []uint16
	stageCustomBinds    []uint16
	reuseCustomBinds    []uint16
	reuseCustomCursor   int
	baseClipLayers      []scene.LayerID
	overClipLayers      []scene.LayerID
	stageClipLayers     []scene.LayerID
	reuseClipLayers     []scene.LayerID
	reuseClipCursor     int
	baseBrushPassActive bool
	overBrushPassActive bool
}

// NewCanvas allocates a retained Canvas on s mapped to layer.
func NewCanvas(s *engine.Surface, layer scene.LayerID, zOrder int32) *Canvas {
	var paths *PathCache
	var hitOwner, persistHitOwner uint32
	if s != nil {
		hitOwner = s.AllocHitOwner()
		persistHitOwner = s.AllocHitOwner()
		paths = PathsFor(s.Runtime())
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
func (c *Canvas) Surface() *engine.Surface {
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
	return c.surf.Scene()
}

// Layer returns the owning scene.LayerID.
func (c *Canvas) Layer() scene.LayerID { return c.layer }

func (c *Canvas) effectiveOverLayer() scene.LayerID {
	if c.overLayer != 0 {
		return c.overLayer
	}
	return c.layer
}

// SetOverLayer assigns a dedicated scene layer for CommitOver / SetDrawOver
// primitives so container overlays paint after layered children. Passing 0
// falls back to the base Canvas layer.
func (c *Canvas) SetOverLayer(layer scene.LayerID) {
	if c == nil || c.overLayer == layer {
		return
	}
	c.overLayer = layer
	sc := c.Scene()
	if sc == nil {
		return
	}
	effOver := c.effectiveOverLayer()
	c.reparentClipLayers(c.overClipLayers, effOver)
	if c.overID == 0 {
		return
	}
	sc.SetChunkLayer(c.overID, effOver, c.overZ)
	c.surf.MarkDirty(content.DirtyPaint)
}

// SetLayer updates the owning layer and z-orders for base, overlay, and sub-chunks.
func (c *Canvas) SetLayer(layer scene.LayerID, zOrder, overZ int32) {
	if c == nil {
		return
	}
	layerChanged := c.layer != layer
	changed := layerChanged || c.zOrder != zOrder || c.overZ != overZ
	c.layer = layer
	c.zOrder = zOrder
	c.overZ = overZ
	sc := c.Scene()
	if !changed || sc == nil {
		return
	}
	if layerChanged {
		c.reparentClipLayers(c.baseClipLayers, layer)
		if c.overLayer == 0 {
			c.reparentClipLayers(c.overClipLayers, layer)
		}
	}
	if c.chunk != 0 {
		sc.SetChunkLayer(c.chunk, layer, zOrder)
	}
	if c.overID != 0 {
		sc.SetChunkLayer(c.overID, c.effectiveOverLayer(), overZ)
	}
	if layerChanged {
		for i := range c.subChunks {
			entry := c.subChunks[i]
			if entry.id != 0 {
				sc.SetChunkLayer(entry.id, layer, entry.zOrder)
			}
		}
	}
	c.surf.MarkDirty(content.DirtyPaint)
}

// SyncBasePaintOrder visits the canvas's base chunk and retained sub-chunks in
// tree paint order.
func (c *Canvas) SyncBasePaintOrder(sync *scene.ChunkOrderSync) {
	if c == nil || sync == nil {
		return
	}
	sc := c.Scene()
	if sc == nil {
		return
	}
	if c.chunk.Valid() {
		sync.Visit(sc, c.chunk)
	}
	for i := range c.subChunks {
		if c.subChunks[i].id.Valid() {
			sync.Visit(sc, c.subChunks[i].id)
		}
	}
}

// SyncOverPaintOrder visits the canvas's overlay chunk in tree paint order.
func (c *Canvas) SyncOverPaintOrder(sync *scene.ChunkOrderSync) {
	if c == nil || sync == nil {
		return
	}
	sc := c.Scene()
	if sc == nil {
		return
	}
	if c.overID.Valid() {
		sync.Visit(sc, c.overID)
	}
}

// ResetPrimitives clears the staging primitive slice for immediate sink recording.
func (c *Canvas) ResetPrimitives() {
	if c == nil {
		return
	}
	c.prims = c.prims[:0]
}

// BeginBrushPass prepares per-pass GPU brush reuse so steady-state vector redraws
// update existing BrushTable slots in place with zero allocations or table growth.
func (c *Canvas) BeginBrushPass(overlay bool) {
	if c == nil {
		return
	}
	if overlay {
		c.reuseBrushes, c.overBrushes = c.overBrushes, c.reuseBrushes[:0]
		c.reuseParams, c.overParams = c.overParams, c.reuseParams[:0]
		c.reuseCustomBinds, c.overCustomBinds = c.overCustomBinds, c.reuseCustomBinds[:0]
		c.reuseClipLayers, c.overClipLayers = c.overClipLayers, c.reuseClipLayers[:0]
		c.overBrushPassActive = true
	} else {
		c.reuseBrushes, c.baseBrushes = c.baseBrushes, c.reuseBrushes[:0]
		c.reuseParams, c.baseParams = c.baseParams, c.reuseParams[:0]
		c.reuseCustomBinds, c.baseCustomBinds = c.baseCustomBinds, c.reuseCustomBinds[:0]
		c.reuseClipLayers, c.baseClipLayers = c.baseClipLayers, c.reuseClipLayers[:0]
		c.baseBrushPassActive = true
	}
	c.reuseCursor = 0
	c.stageBrushes = c.stageBrushes[:0]
	c.reuseParamCursor = 0
	c.stageParams = c.stageParams[:0]
	c.reuseCustomCursor = 0
	c.stageCustomBinds = c.stageCustomBinds[:0]
	c.reuseClipCursor = 0
	c.stageClipLayers = c.stageClipLayers[:0]
}

// AllocOrReuseBrush acquires a BrushTable ID for the current Sink pass, reusing
// an existing slot from the previous commit of the same stream when available.
func (c *Canvas) AllocOrReuseBrush(b scene.BrushGPU, stops []scene.GradientStopGPU) (scene.BrushID, bool) {
	sc := c.Scene()
	if sc == nil {
		return 0, false
	}
	bt := sc.Brushes()
	if bt == nil {
		return 0, false
	}
	multi := len(stops) > 0
	for c.reuseCursor < len(c.reuseBrushes) {
		id := c.reuseBrushes[c.reuseCursor]
		c.reuseCursor++
		if id == 0 {
			continue
		}
		var ok bool
		if multi {
			ok = bt.SetMultiStop(id, b, stops)
		} else {
			ok = bt.Set(id, b)
		}
		if ok {
			c.stageBrushes = append(c.stageBrushes, id)
			return id, true
		}
	}
	var id scene.BrushID
	var ok bool
	if multi {
		id, ok = bt.AllocMultiStop(b, stops)
	} else {
		id, ok = bt.Alloc(b)
	}
	if !ok {
		return 0, false
	}
	c.stageBrushes = append(c.stageBrushes, id)
	return id, true
}

func (c *Canvas) finishBrushPass(overlay bool) {
	if c == nil {
		return
	}
	var active bool
	if overlay {
		active = c.overBrushPassActive
		c.overBrushPassActive = false
	} else {
		active = c.baseBrushPassActive
		c.baseBrushPassActive = false
	}
	if !active {
		if overlay {
			c.freeBrushes(&c.overBrushes)
			c.freeParams(&c.overParams)
			c.freeCustomBinds(&c.overCustomBinds)
			c.freeClipLayers(&c.overClipLayers)
		} else {
			c.freeBrushes(&c.baseBrushes)
			c.freeParams(&c.baseParams)
			c.freeCustomBinds(&c.baseCustomBinds)
			c.freeClipLayers(&c.baseClipLayers)
		}
		return
	}
	if sc := c.Scene(); sc != nil {
		if bt := sc.Brushes(); bt != nil {
			for _, id := range c.reuseBrushes[c.reuseCursor:] {
				if id != 0 {
					bt.Free(id)
				}
			}
		}
		if pt := sc.Params(); pt != nil {
			for _, id := range c.reuseParams[c.reuseParamCursor:] {
				if id != 0 {
					pt.Free(id)
				}
			}
		}
		if len(c.reuseCustomBinds[c.reuseCustomCursor:]) > 0 {
			cb := sc.CustomBindings()
			for _, id := range c.reuseCustomBinds[c.reuseCustomCursor:] {
				if id != 0 {
					cb.Free(id)
				}
			}
		}
		if len(c.reuseClipLayers[c.reuseClipCursor:]) > 0 {
			if lt := sc.Layers(); lt != nil {
				for _, id := range c.reuseClipLayers[c.reuseClipCursor:] {
					if id != 0 {
						lt.Free(id)
					}
				}
			}
		}
	}
	c.reuseBrushes = c.reuseBrushes[:0]
	c.reuseCursor = 0
	c.reuseParams = c.reuseParams[:0]
	c.reuseParamCursor = 0
	c.reuseCustomBinds = c.reuseCustomBinds[:0]
	c.reuseCustomCursor = 0
	c.reuseClipLayers = c.reuseClipLayers[:0]
	c.reuseClipCursor = 0
	if overlay {
		c.overBrushes, c.stageBrushes = c.stageBrushes, c.overBrushes[:0]
		c.overParams, c.stageParams = c.stageParams, c.overParams[:0]
		c.overCustomBinds, c.stageCustomBinds = c.stageCustomBinds, c.overCustomBinds[:0]
		c.overClipLayers, c.stageClipLayers = c.stageClipLayers, c.overClipLayers[:0]
	} else {
		c.baseBrushes, c.stageBrushes = c.stageBrushes, c.baseBrushes[:0]
		c.baseParams, c.stageParams = c.stageParams, c.baseParams[:0]
		c.baseCustomBinds, c.stageCustomBinds = c.stageCustomBinds, c.baseCustomBinds[:0]
		c.baseClipLayers, c.stageClipLayers = c.stageClipLayers, c.baseClipLayers[:0]
	}
}

// AllocOrReuseParam acquires a ParamTable ID for the current Sink pass, reusing
// an existing slot from the prior commit of the same stream when available.
func (c *Canvas) AllocOrReuseParam(e scene.ParamEntry) (scene.ParamID, bool) {
	sc := c.Scene()
	if sc == nil {
		return 0, false
	}
	pt := sc.Params()
	if pt == nil {
		return 0, false
	}
	for c.reuseParamCursor < len(c.reuseParams) {
		id := c.reuseParams[c.reuseParamCursor]
		c.reuseParamCursor++
		if id != 0 && pt.Set(id, e) {
			c.stageParams = append(c.stageParams, id)
			return id, true
		}
	}
	id, ok := pt.Alloc(e)
	if !ok {
		return 0, false
	}
	c.stageParams = append(c.stageParams, id)
	return id, true
}

// AllocOrReuseCustomBinding acquires a CustomBindingTable ID for multi-texture
// or backdrop custom shader draws, reusing a previous slot when available.
func (c *Canvas) AllocOrReuseCustomBinding(bind scene.CustomTexBinding) (uint16, bool) {
	sc := c.Scene()
	if sc == nil {
		return 0, false
	}
	cb := sc.CustomBindings()
	for c.reuseCustomCursor < len(c.reuseCustomBinds) {
		id := c.reuseCustomBinds[c.reuseCustomCursor]
		c.reuseCustomCursor++
		if id != 0 && cb.Set(id, bind) {
			c.stageCustomBinds = append(c.stageCustomBinds, id)
			return id, true
		}
	}
	id, ok := cb.Alloc(bind)
	if !ok {
		return 0, false
	}
	c.stageCustomBinds = append(c.stageCustomBinds, id)
	return id, true
}

func (c *Canvas) freeParams(ids *[]scene.ParamID) {
	if len(*ids) == 0 {
		return
	}
	if sc := c.Scene(); sc != nil {
		if pt := sc.Params(); pt != nil {
			for _, id := range *ids {
				if id != 0 {
					pt.Free(id)
				}
			}
		}
	}
	*ids = (*ids)[:0]
}

func (c *Canvas) freeCustomBinds(ids *[]uint16) {
	if len(*ids) == 0 {
		return
	}
	if sc := c.Scene(); sc != nil {
		cb := sc.CustomBindings()
		for _, id := range *ids {
			if id != 0 {
				cb.Free(id)
			}
		}
	}
	*ids = (*ids)[:0]
}

// AllocOrReuseClipLayer acquires a child scene.LayerID under parent carrying
// rect/radii clip bounds for the current Sink pass, reusing a prior clip slot
// in place when available.
func (c *Canvas) AllocOrReuseClipLayer(parent scene.LayerID, rect geom.RectF, radii [4]float32) (scene.LayerID, bool) {
	sc := c.Scene()
	if sc == nil {
		return 0, false
	}
	lt := sc.Layers()
	if lt == nil {
		return 0, false
	}
	flags := scene.LayerVisible
	if pDesc, ok := lt.Get(parent); ok && pDesc.Flags&scene.LayerSnapOnSettle != 0 {
		flags |= scene.LayerSnapOnSettle
	}
	if radii != ([4]float32{}) {
		flags |= scene.LayerClipRounded
	} else {
		flags |= scene.LayerClipRect
	}
	desc := scene.LayerDesc{
		Parent:     parent,
		Flags:      flags,
		Opacity:    1,
		Transform:  scene.IdentityTransform(),
		ClipBounds: rect,
		ClipRadii:  radii,
	}
	for c.reuseClipCursor < len(c.reuseClipLayers) {
		id := c.reuseClipLayers[c.reuseClipCursor]
		c.reuseClipCursor++
		if id != 0 && lt.Set(id, desc) {
			c.stageClipLayers = append(c.stageClipLayers, id)
			return id, true
		}
	}
	id, ok := lt.Alloc(desc)
	if !ok {
		return 0, false
	}
	c.stageClipLayers = append(c.stageClipLayers, id)
	return id, true
}

func (c *Canvas) reparentClipLayers(ids []scene.LayerID, parent scene.LayerID) {
	if len(ids) == 0 {
		return
	}
	sc := c.Scene()
	if sc == nil {
		return
	}
	lt := sc.Layers()
	if lt == nil {
		return
	}
	var snapFlag scene.LayerFlags
	if pDesc, ok := lt.Get(parent); ok && pDesc.Flags&scene.LayerSnapOnSettle != 0 {
		snapFlag = scene.LayerSnapOnSettle
	}
	for _, id := range ids {
		if id == 0 {
			continue
		}
		if desc, ok := lt.Get(id); ok {
			desc.Parent = parent
			desc.Flags = (desc.Flags &^ scene.LayerSnapOnSettle) | snapFlag
			lt.Set(id, desc)
		}
	}
}

func (c *Canvas) freeClipLayers(ids *[]scene.LayerID) {
	if len(*ids) == 0 {
		return
	}
	if sc := c.Scene(); sc != nil {
		if lt := sc.Layers(); lt != nil {
			for _, id := range *ids {
				if id != 0 {
					lt.Free(id)
				}
			}
		}
	}
	*ids = (*ids)[:0]
}

func (c *Canvas) freeBrushes(ids *[]scene.BrushID) {
	if len(*ids) == 0 {
		return
	}
	if sc := c.Scene(); sc != nil {
		if bt := sc.Brushes(); bt != nil {
			for _, id := range *ids {
				if id != 0 {
					bt.Free(id)
				}
			}
		}
	}
	*ids = (*ids)[:0]
}

// Clear frees base and overlay immediate chunks, brushes, and transient hit regions
// while keeping the Canvas reusable (preserving retained sub-chunks and pinned images).
func (c *Canvas) Clear() {
	if c == nil {
		return
	}
	c.clearTransientHitRegions()
	c.prims = c.prims[:0]
	c.freeBrushes(&c.baseBrushes)
	c.freeBrushes(&c.overBrushes)
	c.freeBrushes(&c.stageBrushes)
	c.freeBrushes(&c.reuseBrushes)
	c.freeParams(&c.baseParams)
	c.freeParams(&c.overParams)
	c.freeParams(&c.stageParams)
	c.freeParams(&c.reuseParams)
	c.freeCustomBinds(&c.baseCustomBinds)
	c.freeCustomBinds(&c.overCustomBinds)
	c.freeCustomBinds(&c.stageCustomBinds)
	c.freeCustomBinds(&c.reuseCustomBinds)
	c.freeClipLayers(&c.baseClipLayers)
	c.freeClipLayers(&c.overClipLayers)
	c.freeClipLayers(&c.stageClipLayers)
	c.freeClipLayers(&c.reuseClipLayers)
	c.baseBrushPassActive = false
	c.overBrushPassActive = false
	c.reuseCursor = 0
	c.reuseParamCursor = 0
	c.reuseCustomCursor = 0
	c.reuseClipCursor = 0
	if sc := c.Scene(); sc != nil {
		freed := false
		if c.chunk != 0 {
			sc.FreeChunk(c.chunk)
			c.chunk = 0
			freed = true
		}
		if c.overID != 0 {
			sc.FreeChunk(c.overID)
			c.overID = 0
			freed = true
		}
		if freed {
			c.surf.MarkDirty(content.DirtyPaint)
		}
	}
}

// CommitBase commits staged primitives into c's base chunk (or frees the base chunk if empty).
func (c *Canvas) CommitBase() {
	c.finishBrushPass(false)
	sc := c.Scene()
	if sc == nil {
		return
	}
	if len(c.prims) == 0 {
		if c.chunk != 0 {
			sc.FreeChunk(c.chunk)
			c.chunk = 0
			c.surf.MarkDirty(content.DirtyPaint)
		}
		return
	}
	c.commitChunkOnLayer(&c.chunk, c.layer, c.zOrder, c.prims, len(c.baseClipLayers) > 0)
	c.prims = c.prims[:0]
	c.surf.MarkDirty(content.DirtyPaint)
}

// CommitOver commits staged primitives into c's overlay chunk (or frees it if empty).
func (c *Canvas) CommitOver() {
	c.finishBrushPass(true)
	sc := c.Scene()
	if sc == nil {
		return
	}
	if len(c.prims) == 0 {
		if c.overID != 0 {
			sc.FreeChunk(c.overID)
			c.overID = 0
			c.surf.MarkDirty(content.DirtyPaint)
		}
		return
	}
	c.commitChunkOnLayer(&c.overID, c.effectiveOverLayer(), c.overZ, c.prims, len(c.overClipLayers) > 0)
	c.prims = c.prims[:0]
	c.surf.MarkDirty(content.DirtyPaint)
}

// Paths returns this canvas's retained AtlasShape PathCache.
func (c *Canvas) Paths() *PathCache { return c.paths }

// SetDraw registers the retained base canvas callback (e.g. page / PDF content).
// Passing nil clears and frees the base canvas chunk.
func (c *Canvas) SetDraw(fn func(c *Canvas)) {
	if c == nil {
		return
	}
	c.drawFn = fn
	if fn == nil && c.chunk != 0 {
		if sc := c.Scene(); sc != nil {
			sc.FreeChunk(c.chunk)
			c.chunk = 0
		}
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
	if fn == nil && c.overID != 0 {
		if sc := c.Scene(); sc != nil {
			sc.FreeChunk(c.overID)
			c.overID = 0
		}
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
	if c.surf != nil && c.surf.Scale() > 0 {
		scale = c.surf.Scale()
	}
	c.prims = c.paths.EmitFill(c.prims, c.layer, cmds, rule, scale, ox, oy, colorParam, inlineRGBA)
}

// AddPathStroke rasterizes and appends a retained AtlasShape stroked vector path.
func (c *Canvas) AddPathStroke(cmds []PathCmd, strokeWidth, ox, oy float32, colorParam scene.ParamID, inlineRGBA uint32) {
	if c == nil || c.paths == nil {
		return
	}
	scale := float32(1)
	if c.surf != nil && c.surf.Scale() > 0 {
		scale = c.surf.Scale()
	}
	c.prims = c.paths.EmitStroke(c.prims, c.layer, cmds, strokeWidth, scale, ox, oy, colorParam, inlineRGBA)
}

// PinImage atomically allocates and pins a texture/PDF tile in Runtime.Images until UnpinAll/Free.
func (c *Canvas) PinImage(w, h, stride int, format gpu.ImageFormat, pix []byte) (gpu.ImageHandle, bool) {
	if c == nil || c.surf == nil {
		return gpu.ImageHandle{}, false
	}
	rt := c.surf.Runtime()
	if rt == nil || rt.Images == nil {
		return gpu.ImageHandle{}, false
	}
	handle, ok := rt.Images.AllocPinned(w, h, stride, format, pix)
	if !ok {
		return gpu.ImageHandle{}, false
	}
	c.pinned = append(c.pinned, handle)
	return handle, true
}

// UnpinImage atomically unpins and removes a single pinned ImageHandle from c in O(1) swap-remove.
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
	if c.surf != nil {
		if rt := c.surf.Runtime(); rt != nil && rt.Images != nil {
			rt.Images.UnpinAndRemove(h)
		}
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

// UnpinAll atomically unpins and removes all ImageHandles pinned through c.
func (c *Canvas) UnpinAll() {
	if c == nil {
		return
	}
	if c.surf != nil {
		if rt := c.surf.Runtime(); rt != nil && rt.Images != nil {
			for _, h := range c.pinned {
				rt.Images.UnpinAndRemove(h)
			}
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
	if c == nil || c.surf == nil {
		return
	}
	hitIdx := c.surf.Hit()
	if hitIdx == nil {
		return
	}
	if r.Layer == 0 && c.layer != 0 {
		r.Layer = c.layer
	}
	r.Owner = c.hitOwner
	c.hasTransientHits = true
	hitIdx.Add(r)
}

// AddPersistentHitRegion registers a retained hit region owned by c that
// survives Flush() calls until explicitly removed or Canvas.Free().
func (c *Canvas) AddPersistentHitRegion(r hit.Region) {
	if c == nil || c.surf == nil {
		return
	}
	hitIdx := c.surf.Hit()
	if hitIdx == nil {
		return
	}
	if r.Layer == 0 && c.layer != 0 {
		r.Layer = c.layer
	}
	r.Owner = c.persistHitOwner
	c.hasPersistHits = true
	hitIdx.Add(r)
}

// RemovePersistentHitRegion removes a persistent hit region belonging to c by nodeID.
func (c *Canvas) RemovePersistentHitRegion(nodeID uint64) bool {
	if c == nil || c.surf == nil || !c.hasPersistHits {
		return false
	}
	hitIdx := c.surf.Hit()
	if hitIdx == nil {
		return false
	}
	return hitIdx.RemoveOwnedNode(c.persistHitOwner, nodeID)
}

func (c *Canvas) clearTransientHitRegions() {
	if c.hasTransientHits && c.surf != nil {
		if hitIdx := c.surf.Hit(); hitIdx != nil {
			hitIdx.RemoveOwner(c.hitOwner)
		}
	}
	c.hasTransientHits = false
}

// Flush runs SetDraw and SetDrawOver hooks (or commits direct AddPrimitive draws)
// and patches the Canvas's retained chunks cleanly.
func (c *Canvas) Flush() {
	if c.Scene() == nil {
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
		c.commitChunkOnLayer(&c.overID, c.effectiveOverLayer(), c.overZ, c.overBuf, len(c.overClipLayers) > 0)
	}
}

func (c *Canvas) commitChunk(id *scene.ChunkID, zOrder int32, prims []scene.Primitive) {
	c.commitChunkOnLayer(id, c.layer, zOrder, prims, len(c.baseClipLayers) > 0)
}

func (c *Canvas) commitChunkOnLayer(id *scene.ChunkID, layer scene.LayerID, zOrder int32, prims []scene.Primitive, preserveSubLayers bool) {
	if preserveSubLayers {
		for i := range prims {
			if prims[i].LayerID == 0 {
				prims[i].LayerID = layer
			}
		}
	} else {
		for i := range prims {
			prims[i].LayerID = layer
		}
	}
	sc := c.surf.Scene()
	if *id == 0 {
		*id = sc.AllocChunk(layer, zOrder, prims)
		return
	}
	if !sc.UpdateChunk(*id, prims) {
		*id = sc.AllocChunk(layer, zOrder, prims)
	}
}

// Free releases the Canvas's chunks, sub-chunks, hit regions, and pinned ImageHandles.
func (c *Canvas) Free() {
	if c == nil {
		return
	}
	c.clearTransientHitRegions()
	c.freeBrushes(&c.baseBrushes)
	c.freeBrushes(&c.overBrushes)
	c.freeBrushes(&c.stageBrushes)
	c.freeBrushes(&c.reuseBrushes)
	c.freeParams(&c.baseParams)
	c.freeParams(&c.overParams)
	c.freeParams(&c.stageParams)
	c.freeParams(&c.reuseParams)
	c.freeCustomBinds(&c.baseCustomBinds)
	c.freeCustomBinds(&c.overCustomBinds)
	c.freeCustomBinds(&c.stageCustomBinds)
	c.freeCustomBinds(&c.reuseCustomBinds)
	c.freeClipLayers(&c.baseClipLayers)
	c.freeClipLayers(&c.overClipLayers)
	c.freeClipLayers(&c.stageClipLayers)
	c.freeClipLayers(&c.reuseClipLayers)
	c.baseBrushPassActive = false
	c.overBrushPassActive = false
	c.reuseCursor = 0
	c.reuseParamCursor = 0
	c.reuseCustomCursor = 0
	c.reuseClipCursor = 0
	if c.hasPersistHits && c.surf != nil {
		if hitIdx := c.surf.Hit(); hitIdx != nil {
			hitIdx.RemoveOwner(c.persistHitOwner)
		}
	}
	c.hasPersistHits = false
	if sc := c.Scene(); sc != nil {
		if c.chunk != 0 {
			sc.FreeChunk(c.chunk)
			c.chunk = 0
		}
		if c.overID != 0 {
			sc.FreeChunk(c.overID)
			c.overID = 0
		}
		for _, entry := range c.subChunks {
			if entry.id != 0 {
				sc.FreeChunk(entry.id)
			}
		}
	}
	c.subChunks = c.subChunks[:0]
	c.UnpinAll()
}

// AllocSubChunk allocates an independent retained primitive chunk owned by c
// that survives Canvas.Flush() and is automatically freed on Canvas.Free().
func (c *Canvas) AllocSubChunk(zOrder int32, prims []scene.Primitive) scene.ChunkID {
	sc := c.Scene()
	if sc == nil {
		return 0
	}
	id := sc.AllocChunk(c.layer, zOrder, prims)
	if id != 0 {
		c.subChunks = append(c.subChunks, subChunkEntry{id: id, zOrder: zOrder})
		c.surf.MarkDirty(content.DirtyPaint)
	}
	return id
}

// UpdateSubChunk replaces primitives in an owned sub-chunk (in place when capacity permits).
func (c *Canvas) UpdateSubChunk(id scene.ChunkID, prims []scene.Primitive) bool {
	sc := c.Scene()
	if sc == nil || c.ownsSubChunk(id) < 0 {
		return false
	}
	if !sc.UpdateChunk(id, prims) {
		return false
	}
	c.surf.MarkDirty(content.DirtyPaint)
	return true
}

// PatchSubChunk updates a single 64-byte primitive inside an owned sub-chunk in place
// with zero heap allocations.
func (c *Canvas) PatchSubChunk(id scene.ChunkID, primIdx int, p scene.Primitive) bool {
	sc := c.Scene()
	if sc == nil || c.ownsSubChunk(id) < 0 {
		return false
	}
	if p.LayerID == 0 && c.layer != 0 {
		p.LayerID = c.layer
	}
	if !sc.PatchPrimitive(id, primIdx, p) {
		return false
	}
	c.surf.MarkDirty(content.DirtyPaint)
	return true
}

// FreeSubChunk frees an owned sub-chunk and removes it from c.
func (c *Canvas) FreeSubChunk(id scene.ChunkID) bool {
	sc := c.Scene()
	if sc == nil {
		return false
	}
	idx := c.ownsSubChunk(id)
	if idx < 0 {
		return false
	}
	last := len(c.subChunks) - 1
	c.subChunks[idx] = c.subChunks[last]
	c.subChunks = c.subChunks[:last]
	ok := sc.FreeChunk(id)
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
	for i, sc := range c.subChunks {
		if sc.id == id {
			return i
		}
	}
	return -1
}
