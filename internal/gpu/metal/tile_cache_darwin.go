//go:build darwin

package metal

import (
	"fmt"
	"image"
	"math"
	"unsafe"

	"github.com/ekesti/etch/gfx/gpu"
	"github.com/ekesti/etch/gfx/scene"
)

const (
	tileCacheSize         = 512
	tileCacheMaxTiles     = 24
	tileCacheMaxPerLyr    = 16
	tileCacheMaxActiveLyr = 16
	tileCacheByteSize     = uint64(tileCacheSize * tileCacheSize * 4)
)

type tileKey struct {
	layerID     uint16
	tx          int32
	ty          int32
	scaleBits   uint32
	contentHash uint64
}

type mtlCachedTile struct {
	key      tileKey
	tex      id
	lastUsed uint64
	byteSize uint64
	volatile bool
}

type mtlActiveCachedLayer struct {
	batchStart uint32
	batchCount uint32
	layerClip  image.Rectangle
	oxPx       float32
	oyPx       float32
	tx0, ty0   int32
	tx1, ty1   int32
	tileStart  uint16
	tileCount  uint16
	active     bool
}

type metalTileCache struct {
	entriesBuf   [tileCacheMaxTiles]mtlCachedTile
	entries      []mtlCachedTile
	dirtyBuf     [1]image.Rectangle
	activeBuf    [tileCacheMaxActiveLyr]mtlActiveCachedLayer
	active       []mtlActiveCachedLayer
	activeTexBuf [tileCacheMaxTiles]id
	activeTexs   []id
	savedDirty   []image.Rectangle
	hits         uint64
	misses       uint64
}

func (tc *metalTileCache) purge() uint64 {
	var freed uint64
	for i := range tc.entries {
		if tc.entries[i].tex != 0 {
			releaseObj(tc.entries[i].tex)
			freed += tc.entries[i].byteSize
			tc.entries[i].tex = 0
		}
		tc.entries[i].volatile = false
	}
	tc.entries = tc.entries[:0]
	tc.active = tc.active[:0]
	tc.activeTexs = tc.activeTexs[:0]
	return freed
}

func (tc *metalTileCache) markVolatile() uint64 {
	var bytes uint64
	for i := range tc.entries {
		e := &tc.entries[i]
		if e.tex == 0 {
			continue
		}
		if !e.volatile {
			msg1(e.tex, selSetPurgeableState, uintptr(mtlPurgeableStateVolatile))
			e.volatile = true
		}
		bytes += e.byteSize
	}
	return bytes
}

func (tc *metalTileCache) ensureNonVolatile(e *mtlCachedTile) bool {
	if e.tex == 0 {
		return false
	}
	if !e.volatile {
		return true
	}
	e.volatile = false
	prev := msg1(e.tex, selSetPurgeableState, uintptr(mtlPurgeableStateNonVolatile))
	if uint64(prev) == mtlPurgeableStateEmpty {
		releaseObj(e.tex)
		e.tex = 0
		return false
	}
	return true
}

func (tc *metalTileCache) findTile(key tileKey, frame uint64) (id, bool) {
	for i := range tc.entries {
		if tc.entries[i].key == key && tc.entries[i].tex != 0 {
			if !tc.ensureNonVolatile(&tc.entries[i]) {
				return 0, false
			}
			tc.entries[i].lastUsed = frame
			tc.hits++
			return tc.entries[i].tex, true
		}
	}
	return 0, false
}

func (tc *metalTileCache) acquireTile(mtlDev id, pixelFmt uint64, key tileKey, frame uint64) (id, bool) {
	allocTex := func() id {
		return createPrivateTexture2D(
			mtlDev,
			pixelFmt,
			tileCacheSize, tileCacheSize,
			mtlTextureUsageRenderTarget|mtlTextureUsageShaderRead,
		)
	}

	// Priority 1: reuse an empty slot or stale-hash/stale-scale tile on the same layer.
	staleIdx := -1
	var staleFrame uint64 = ^uint64(0)
	for i := range tc.entries {
		e := &tc.entries[i]
		if e.tex == 0 {
			staleIdx = i
			break
		}
		if e.key.layerID == key.layerID &&
			(e.key.contentHash != key.contentHash || e.key.scaleBits != key.scaleBits) &&
			frame >= e.lastUsed && frame-e.lastUsed >= maxInFlight &&
			e.lastUsed < staleFrame {
			staleFrame = e.lastUsed
			staleIdx = i
		}
	}
	if staleIdx >= 0 {
		e := &tc.entries[staleIdx]
		if !tc.ensureNonVolatile(e) {
			tex := allocTex()
			if tex == 0 {
				return 0, false
			}
			e.tex = tex
			e.byteSize = tileCacheByteSize
			e.volatile = false
		}
		e.key = key
		e.lastUsed = frame
		tc.misses++
		return e.tex, true
	}

	// Priority 2: grow up to tileCacheMaxTiles.
	if len(tc.entries) < tileCacheMaxTiles {
		tex := allocTex()
		if tex == 0 {
			return 0, false
		}
		if tc.entries == nil {
			tc.entries = tc.entriesBuf[:0]
		}
		tc.entries = append(tc.entries, mtlCachedTile{
			key:      key,
			tex:      tex,
			lastUsed: frame,
			byteSize: tileCacheByteSize,
		})
		tc.misses++
		return tex, true
	}

	// Priority 3: LRU eviction across all tiles safe to reuse.
	oldestIdx := -1
	var oldestFrame uint64 = ^uint64(0)
	for i := range tc.entries {
		e := &tc.entries[i]
		if e.lastUsed < oldestFrame && frame >= e.lastUsed && frame-e.lastUsed >= maxInFlight {
			oldestFrame = e.lastUsed
			oldestIdx = i
		}
	}
	if oldestIdx < 0 {
		return 0, false
	}
	e := &tc.entries[oldestIdx]
	if !tc.ensureNonVolatile(e) {
		tex := allocTex()
		if tex == 0 {
			return 0, false
		}
		e.tex = tex
		e.byteSize = tileCacheByteSize
		e.volatile = false
	}
	e.key = key
	e.lastUsed = frame
	tc.misses++
	return e.tex, true
}

func (tc *metalTileCache) pruneStale(cached []scene.CachedLayer, scaleBits uint32, frame uint64) {
	if len(tc.entries) == 0 {
		return
	}
	dst := 0
	for i := range tc.entries {
		e := tc.entries[i]
		if e.tex == 0 {
			continue
		}
		drop := false
		matched := false
		for ci := range cached {
			cl := &cached[ci]
			if uint16(cl.LayerID) == e.key.layerID {
				matched = true
				if (e.key.contentHash != cl.ContentHash || e.key.scaleBits != scaleBits) &&
					frame >= e.lastUsed && frame-e.lastUsed >= maxInFlight+4 {
					drop = true
				}
				break
			}
		}
		if !matched && frame >= e.lastUsed && frame-e.lastUsed >= maxInFlight+8 {
			drop = true
		}
		if drop {
			releaseObj(e.tex)
			continue
		}
		tc.entries[dst] = e
		dst++
	}
	for i := dst; i < len(tc.entries); i++ {
		tc.entries[i] = mtlCachedTile{}
	}
	tc.entries = tc.entries[:dst]
}

func (r *Renderer) prepareTileCache(
	cmd id,
	plan *scene.FramePlan,
	res gpu.Resources,
	scale float32,
	frame uint64,
	stats *gpu.FrameStats,
) (bool, error) {
	tc := &r.tileCache
	tc.active = tc.activeBuf[:0]
	tc.activeTexs = tc.activeTexBuf[:0]
	scaleBits := math.Float32bits(scale)
	if plan.Flags&scene.PlanHasTileCache == 0 || len(plan.CachedLayers) == 0 {
		tc.pruneStale(nil, scaleBits, frame)
		return false, nil
	}

	fullRect := image.Rect(0, 0, r.width, r.height)
	anyActive := false

	for ci := range plan.CachedLayers {
		if len(tc.active) >= len(tc.activeBuf) {
			break
		}
		cl := plan.CachedLayers[ci]
		var al mtlActiveCachedLayer
		al.batchStart = cl.BatchStart
		al.batchCount = cl.BatchCount

		if int(cl.LayerID) >= len(plan.Layers) ||
			int(cl.BatchStart+cl.BatchCount) > len(plan.Batches) {
			tc.active = append(tc.active, al)
			continue
		}
		layer := plan.Layers[cl.LayerID]
		if !layer.Visible() || layer.Opacity <= 0 || layer.Transform[0] <= 0 {
			al.active = true
			tc.active = append(tc.active, al)
			anyActive = true
			continue
		}

		layerClip := fullRect
		if layer.ClipTier() == scene.ClipScissor {
			cb := layer.ClipBounds
			if cb[2] <= 0 || cb[3] <= 0 {
				al.active = true
				tc.active = append(tc.active, al)
				anyActive = true
				continue
			}
			layerClip = image.Rect(
				int(math.Floor(float64(cb[0]*scale))),
				int(math.Floor(float64(cb[1]*scale))),
				int(math.Ceil(float64((cb[0]+cb[2])*scale))),
				int(math.Ceil(float64((cb[1]+cb[3])*scale))),
			).Intersect(fullRect)
			if layerClip.Empty() {
				al.active = true
				tc.active = append(tc.active, al)
				anyActive = true
				continue
			}
		}

		sLayer := float64(layer.Transform[0])
		oxPx, oyPx := layer.OriginPx(scale)

		cMinX := cl.LocalBounds.X*sLayer*float64(scale) - 2
		cMinY := cl.LocalBounds.Y*sLayer*float64(scale) - 2
		cMaxX := (cl.LocalBounds.X+cl.LocalBounds.W)*sLayer*float64(scale) + 2
		cMaxY := (cl.LocalBounds.Y+cl.LocalBounds.H)*sLayer*float64(scale) + 2

		uMinX := math.Max(cMinX, float64(layerClip.Min.X)-float64(oxPx))
		uMinY := math.Max(cMinY, float64(layerClip.Min.Y)-float64(oyPx))
		uMaxX := math.Min(cMaxX, float64(layerClip.Max.X)-float64(oxPx))
		uMaxY := math.Min(cMaxY, float64(layerClip.Max.Y)-float64(oyPx))
		if uMaxX <= uMinX || uMaxY <= uMinY {
			al.active = true
			tc.active = append(tc.active, al)
			anyActive = true
			continue
		}

		tx0 := int32(math.Floor(uMinX / tileCacheSize))
		ty0 := int32(math.Floor(uMinY / tileCacheSize))
		tx1 := int32(math.Ceil(uMaxX/tileCacheSize)) - 1
		ty1 := int32(math.Ceil(uMaxY/tileCacheSize)) - 1
		nx := int(tx1 - tx0 + 1)
		ny := int(ty1 - ty0 + 1)
		if nx <= 0 || ny <= 0 || nx*ny > tileCacheMaxPerLyr {
			tc.active = append(tc.active, al)
			continue
		}

		al.layerClip = layerClip
		al.oxPx = oxPx
		al.oyPx = oyPx
		al.tx0, al.ty0, al.tx1, al.ty1 = tx0, ty0, tx1, ty1
		al.tileStart = uint16(len(tc.activeTexs))

		layerBatches := plan.Batches[cl.BatchStart : cl.BatchStart+cl.BatchCount]
		failed := false
		for ty := ty0; ty <= ty1 && !failed; ty++ {
			for tx := tx0; tx <= tx1; tx++ {
				if len(tc.activeTexs) >= len(tc.activeTexBuf) {
					failed = true
					break
				}
				k := tileKey{
					layerID:     uint16(cl.LayerID),
					tx:          tx,
					ty:          ty,
					scaleBits:   scaleBits,
					contentHash: cl.ContentHash,
				}
				tex, hit := tc.findTile(k, frame)
				if !hit {
					var ok bool
					tex, ok = tc.acquireTile(r.dev.mtlDev, r.pixelFmt, k, frame)
					if !ok {
						failed = true
						break
					}
					if err := r.populateTile(cmd, tex, oxPx+float32(tx*tileCacheSize), oyPx+float32(ty*tileCacheSize), layerBatches, plan, res, scale, frame, stats); err != nil {
						return false, err
					}
				}
				tc.activeTexs = append(tc.activeTexs, tex)
				al.tileCount++
			}
		}
		if failed {
			tc.activeTexs = tc.activeTexs[:al.tileStart]
			al.tileCount = 0
			al.active = false
		} else {
			al.active = true
			anyActive = true
		}
		tc.active = append(tc.active, al)
	}
	tc.pruneStale(plan.CachedLayers, scaleBits, frame)
	return anyActive, nil
}

func (r *Renderer) populateTile(
	cmd id,
	tileTex id,
	origFX, origFY float32,
	batches []scene.DrawBatch,
	plan *scene.FramePlan,
	res gpu.Resources,
	scale float32,
	frame uint64,
	stats *gpu.FrameStats,
) error {
	tc := &r.tileCache
	tc.savedDirty = r.dirtyRects
	tc.dirtyBuf[0] = image.Rect(0, 0, tileCacheSize, tileCacheSize)
	r.dirtyRects = tc.dirtyBuf[:1]
	defer func() { r.dirtyRects = tc.savedDirty }()

	enc := r.beginRenderPass(cmd, tileTex, tileCacheSize, tileCacheSize, mtlLoadActionClear, 0, 0)
	if enc == 0 {
		return fmt.Errorf("metal: failed to begin tile cache populate encoder")
	}
	r.curEnc = enc
	st := metalBatchState{boundDSS: r.dev.dssDisabled}
	t := mtlTargetInfo{
		tex:          tileTex,
		w:            tileCacheSize,
		h:            tileCacheSize,
		passOrigFX:   origFX,
		passOrigFY:   origFY,
		useFloatOrig: true,
		skipClip:     true,
	}
	var err error
	enc, err = r.encodeBatches(cmd, enc, t, &st, batches, plan, res, scale, frame, stats)
	if err != nil {
		return err
	}
	if enc != 0 {
		msg0(enc, selEndEncoding)
		r.curEnc = 0
	}
	return nil
}

func (r *Renderer) compositeActiveTileLayer(
	enc id,
	t mtlTargetInfo,
	st *metalBatchState,
	al *mtlActiveCachedLayer,
	stats *gpu.FrameStats,
) error {
	if al.tileCount == 0 {
		return nil
	}
	pso, err := r.pipelineDepth(psoPassComposite, st.encHasStencil, st.encHasDepth)
	if err != nil {
		return err
	}
	if (st.encHasStencil || st.encHasDepth) && st.boundDSS != r.dev.dssDisabled {
		msg1(enc, selSetDepthStencilState, uintptr(r.dev.dssDisabled))
		st.boundDSS = r.dev.dssDisabled
	}
	if pso != st.boundPSO {
		msg1(enc, selSetRenderPipelineState, uintptr(pso))
		st.boundPSO = pso
	}

	targetRect := image.Rect(t.origX, t.origY, t.origX+t.w, t.origY+t.h)
	origin := image.Pt(t.origX, t.origY)
	fullScissor := mtlScissorRect{X: 0, Y: 0, Width: uint64(t.w), Height: uint64(t.h)}
	if !st.hasScissor {
		st.lastScissor = fullScissor
		st.hasScissor = true
	}

	msg2(enc, selSetFragmentTextureAtIndex, uintptr(r.store.whiteTex), 1)
	msg2(enc, selSetFragmentSamplerStateAtIndex, uintptr(r.dev.samplerLinear), 0)
	st.buffersBound = false
	st.boundTex = 0
	st.boundClipTex = 0

	idx := int(al.tileStart)
	for ty := al.ty0; ty <= al.ty1; ty++ {
		tileScreenY := al.oyPx + float32(ty*tileCacheSize)
		y0 := int(math.Round(float64(tileScreenY)))
		if ty == al.ty0 {
			y0 = int(math.Floor(float64(tileScreenY)))
		}
		y1 := int(math.Round(float64(tileScreenY + tileCacheSize)))
		if ty == al.ty1 {
			y1 = int(math.Ceil(float64(tileScreenY + tileCacheSize)))
		}
		for tx := al.tx0; tx <= al.tx1; tx++ {
			tex := r.tileCache.activeTexs[idx]
			idx++

			tileScreenX := al.oxPx + float32(tx*tileCacheSize)
			x0 := int(math.Round(float64(tileScreenX)))
			if tx == al.tx0 {
				x0 = int(math.Floor(float64(tileScreenX)))
			}
			x1 := int(math.Round(float64(tileScreenX + tileCacheSize)))
			if tx == al.tx1 {
				x1 = int(math.Ceil(float64(tileScreenX + tileCacheSize)))
			}

			tileRect := image.Rect(x0, y0, x1, y1).Intersect(al.layerClip).Intersect(targetRect)
			if tileRect.Empty() {
				continue
			}
			drawn := false
			for _, dr := range r.dirtyRects {
				area := tileRect.Intersect(dr).Sub(origin)
				if area.Empty() {
					continue
				}
				if !drawn {
					r.bu = blurUniforms{
						boundsPx: [4]float32{
							tileScreenX - float32(t.origX),
							tileScreenY - float32(t.origY),
							tileCacheSize,
							tileCacheSize,
						},
						opacity: 1,
					}
					msg2(enc, selSetFragmentTextureAtIndex, uintptr(tex), 0)
					msg3(enc, selSetFragmentBytesLengthAtIndex, uintptr(unsafe.Pointer(&r.bu)), unsafe.Sizeof(r.bu), 0)
					drawn = true
				}
				st.setScissorRect(enc, area)
				msg3(enc, selDrawPrimitivesVertexStartCount, uintptr(mtlPrimitiveTypeTriangle), 0, 3)
				stats.Draws++
				stats.Instances++
			}
		}
	}
	return nil
}

func (r *Renderer) encodeMainWithTileCache(
	cmd, enc id,
	t mtlTargetInfo,
	st *metalBatchState,
	plan *scene.FramePlan,
	res gpu.Resources,
	scale float32,
	frame uint64,
	stats *gpu.FrameStats,
) (id, error) {
	batches := plan.Batches
	cur := 0
	for ai := range r.tileCache.active {
		al := &r.tileCache.active[ai]
		if !al.active {
			continue
		}
		if int(al.batchStart) > cur {
			subT := t
			if int(al.batchStart) <= len(t.batchBounds) {
				subT.batchBounds = t.batchBounds[cur:int(al.batchStart)]
			} else {
				subT.batchBounds = nil
			}
			var err error
			enc, err = r.encodeBatches(cmd, enc, subT, st, batches[cur:int(al.batchStart)], plan, res, scale, frame, stats)
			if err != nil {
				return 0, err
			}
		}
		if err := r.compositeActiveTileLayer(enc, t, st, al, stats); err != nil {
			return 0, err
		}
		cur = int(al.batchStart + al.batchCount)
	}
	if cur < len(batches) {
		subT := t
		if cur <= len(t.batchBounds) {
			subT.batchBounds = t.batchBounds[cur:]
		} else {
			subT.batchBounds = nil
		}
		var err error
		enc, err = r.encodeBatches(cmd, enc, subT, st, batches[cur:], plan, res, scale, frame, stats)
		if err != nil {
			return 0, err
		}
	}
	return enc, nil
}
