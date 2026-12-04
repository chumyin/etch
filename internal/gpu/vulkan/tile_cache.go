//go:build (linux || darwin) && !android && (amd64 || arm64)

package vulkan

import (
	"image"
	"math"
	"unsafe"

	"github.com/ekesti/etch/gfx/gpu"
	"github.com/ekesti/etch/gfx/scene"
)

const (
	tileCacheSize         = 512
	tileCacheMaxTiles     = 64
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

type vkCachedTile struct {
	key      tileKey
	tex      vkTex
	lastUsed uint64
}

type vkActiveCachedLayer struct {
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

type vkTileCache struct {
	entriesBuf   [tileCacheMaxTiles]vkCachedTile
	entries      []vkCachedTile
	dirtyBuf     [1]image.Rectangle
	activeBuf    [tileCacheMaxActiveLyr]vkActiveCachedLayer
	active       []vkActiveCachedLayer
	activeIdxBuf [tileCacheMaxTiles]int
	activeIdx    []int
	savedDirty   []image.Rectangle
	hits         uint64
	misses       uint64
}

func (tc *vkTileCache) purge(cs *callScratch, d *Device, store *vkUploadStore) uint64 {
	var freed uint64
	for i := range tc.entries {
		t := &tc.entries[i].tex
		if t.img != 0 {
			freed += t.byteSize
		}
		if store != nil && t.descSet != 0 {
			store.freeTexDescriptor(t.descSet)
			t.descSet = 0
		}
		if d != nil {
			d.destroyTexture(cs, t)
		}
	}
	tc.entries = tc.entries[:0]
	tc.active = tc.active[:0]
	tc.activeIdx = tc.activeIdx[:0]
	return freed
}

func (tc *vkTileCache) findTile(key tileKey, frame uint64) (int, bool) {
	for i := range tc.entries {
		if tc.entries[i].key == key && tc.entries[i].tex.img != 0 {
			tc.entries[i].lastUsed = frame
			tc.hits++
			return i, true
		}
	}
	return -1, false
}

func (tc *vkTileCache) acquireTile(cs *callScratch, d *Device, store *vkUploadStore, colorFmt uint32, key tileKey, frame uint64) (int, bool) {
	if len(tc.entries) < tileCacheMaxTiles {
		nt, ok := d.createTexture2D(
			cs,
			tileCacheSize, tileCacheSize, colorFmt,
			vkImageUsageColorAttachmentBit|vkImageUsageSampledBit,
		)
		if !ok {
			return -1, false
		}
		nt.descSet = store.allocTexDescriptor(nt.view)
		if nt.descSet == 0 {
			d.destroyTexture(cs, &nt)
			return -1, false
		}
		if tc.entries == nil {
			tc.entries = tc.entriesBuf[:0]
		}
		tc.entries = append(tc.entries, vkCachedTile{
			key:      key,
			tex:      nt,
			lastUsed: frame,
		})
		tc.misses++
		return len(tc.entries) - 1, true
	}

	oldestIdx := -1
	var oldestFrame uint64 = ^uint64(0)
	for i := range tc.entries {
		e := &tc.entries[i]
		if e.lastUsed < oldestFrame && frame-e.lastUsed >= maxInFlight {
			oldestFrame = e.lastUsed
			oldestIdx = i
		}
	}
	if oldestIdx < 0 {
		return -1, false
	}
	e := &tc.entries[oldestIdx]
	e.key = key
	e.lastUsed = frame
	tc.misses++
	return oldestIdx, true
}

func (r *Renderer) prepareTileCache(
	cmd vkCommandBuffer,
	plan *scene.FramePlan,
	res gpu.Resources,
	scale float32,
	frame uint64,
	stats *gpu.FrameStats,
) (bool, error) {
	tc := &r.tileCache
	tc.active = tc.activeBuf[:0]
	tc.activeIdx = tc.activeIdxBuf[:0]
	if plan.Flags&scene.PlanHasTileCache == 0 || len(plan.CachedLayers) == 0 {
		return false, nil
	}

	fullRect := image.Rect(0, 0, r.width, r.height)
	scaleBits := math.Float32bits(scale)
	anyActive := false

	for ci := range plan.CachedLayers {
		if len(tc.active) >= len(tc.activeBuf) {
			break
		}
		cl := plan.CachedLayers[ci]
		var al vkActiveCachedLayer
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
		oxPx := layer.Transform[4] * scale
		oyPx := layer.Transform[5] * scale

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
		al.tileStart = uint16(len(tc.activeIdx))

		layerBatches := plan.Batches[cl.BatchStart : cl.BatchStart+cl.BatchCount]
		failed := false
		for ty := ty0; ty <= ty1 && !failed; ty++ {
			for tx := tx0; tx <= tx1; tx++ {
				if len(tc.activeIdx) >= len(tc.activeIdxBuf) {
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
				eIdx, hit := tc.findTile(k, frame)
				if !hit {
					var ok bool
					eIdx, ok = tc.acquireTile(&r.cs, r.dev, r.store, r.colorFmt, k, frame)
					if !ok {
						failed = true
						break
					}
					if err := r.populateTile(cmd, &tc.entries[eIdx], oxPx+float32(tx*tileCacheSize), oyPx+float32(ty*tileCacheSize), layerBatches, plan, res, scale, frame, stats); err != nil {
						return false, err
					}
				}
				tc.activeIdx = append(tc.activeIdx, eIdx)
				al.tileCount++
			}
		}
		if failed {
			tc.activeIdx = tc.activeIdx[:al.tileStart]
			al.tileCount = 0
			al.active = false
		} else {
			al.active = true
			anyActive = true
		}
		tc.active = append(tc.active, al)
	}
	return anyActive, nil
}

func (r *Renderer) populateTile(
	cmd vkCommandBuffer,
	entry *vkCachedTile,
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

	oldStage := vkFlags(vkPipelineStageTopOfPipeBit)
	oldAcc := vkFlags(0)
	if entry.tex.layout == vkImageLayoutShaderReadOnlyOptimal {
		oldStage = vkPipelineStageFragmentShaderBit
		oldAcc = vkAccessShaderReadBit
	}
	cmdTransitionImage(&r.cs, r.dev, cmd, &r.barScratch, entry.tex.img, vkImageAspectColorBit,
		vkImageLayoutUndefined, vkImageLayoutColorAttachmentOptimal,
		oldAcc, vkAccessColorAttachmentReadBit|vkAccessColorAttachmentWriteBit,
		oldStage, vkPipelineStageColorAttachmentOutputBit)
	entry.tex.layout = vkImageLayoutColorAttachmentOptimal

	r.beginDynamicRenderingArea(cmd, entry.tex.view, 0, 0, tileCacheSize, tileCacheSize, vkAttachmentLoadOpClear, vkAttachmentLoadOpClear)
	st := vkBatchState{}
	t := vkTargetInfo{
		img:          entry.tex.img,
		vw:           entry.tex.view,
		ds:           entry.tex.descSet,
		w:            tileCacheSize,
		h:            tileCacheSize,
		passOrigFX:   origFX,
		passOrigFY:   origFY,
		useFloatOrig: true,
		skipClip:     true,
		canSample:    true,
	}
	if err := r.encodeBatches(cmd, t, &st, batches, plan, res, scale, frame, tc.dirtyBuf[0], stats); err != nil {
		r.cs.call1NoPtr(r.dev.dp.cmdEndRendering, cmd)
		return err
	}
	r.cs.call1NoPtr(r.dev.dp.cmdEndRendering, cmd)

	cmdTransitionImage(&r.cs, r.dev, cmd, &r.barScratch, entry.tex.img, vkImageAspectColorBit,
		vkImageLayoutColorAttachmentOptimal, vkImageLayoutShaderReadOnlyOptimal,
		vkAccessColorAttachmentWriteBit, vkAccessShaderReadBit,
		vkPipelineStageColorAttachmentOutputBit, vkPipelineStageFragmentShaderBit)
	entry.tex.layout = vkImageLayoutShaderReadOnlyOptimal
	return nil
}

func (r *Renderer) compositeActiveTileLayer(
	cmd vkCommandBuffer,
	t vkTargetInfo,
	st *vkBatchState,
	al *vkActiveCachedLayer,
	stats *gpu.FrameStats,
) error {
	if al.tileCount == 0 {
		return nil
	}
	pso, err := r.pipelineDepth(psoPassComposite, st.stBase, depthModeNone)
	if err != nil {
		return err
	}
	pl := r.dev.pipelineLayoutForKind(psoPassComposite)
	r.bindPipelineIfChanged(cmd, st, pso)

	r.curTexDS = r.store.whiteTex.descSet
	r.cs.call8(r.dev.dp.cmdBindDescriptorSets, cmd, vkPipelineBindPointGraphics,
		uintptr(pl), 1, 1, uintptr(unsafe.Pointer(&r.curTexDS)), 0, 0)
	st.slabsBound = false
	st.boundPL = 0
	st.boundTexDS = 0
	st.boundClipDS = 0

	targetRect := image.Rect(t.origX, t.origY, t.origX+t.w, t.origY+t.h)
	origin := image.Pt(t.origX, t.origY)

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
			eIdx := r.tileCache.activeIdx[idx]
			idx++
			tileDS := r.tileCache.entries[eIdx].tex.descSet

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

			hasOverlap := false
			for _, dr := range r.dirtyRects {
				if !tileRect.Intersect(dr).Empty() {
					hasOverlap = true
					break
				}
			}
			if !hasOverlap {
				continue
			}

			r.bu = blurUniforms{
				boundsPx: [4]float32{
					tileScreenX - float32(t.origX),
					tileScreenY - float32(t.origY),
					tileCacheSize,
					tileCacheSize,
				},
				opacity: 1,
			}
			r.curTexDS = tileDS
			r.cs.call8(r.dev.dp.cmdBindDescriptorSets, cmd, vkPipelineBindPointGraphics,
				uintptr(pl), 0, 1, uintptr(unsafe.Pointer(&r.curTexDS)), 0, 0)
			r.cs.call6(r.dev.dp.cmdPushConstants, cmd, uintptr(pl),
				vkShaderStageFragmentBit, 0, unsafe.Sizeof(r.bu), uintptr(unsafe.Pointer(&r.bu)))

			draws := r.drawClippedDirtyRects(cmd, st, origin, tileRect, 3, 1, 0)
			stats.Draws += draws
			stats.Instances += draws
		}
	}
	return nil
}

func (r *Renderer) encodeMainWithTileCache(
	cmd vkCommandBuffer,
	t vkTargetInfo,
	st *vkBatchState,
	plan *scene.FramePlan,
	res gpu.Resources,
	scale float32,
	frame uint64,
	damageUnion image.Rectangle,
	stats *gpu.FrameStats,
) error {
	batches := plan.Batches
	cur := 0
	for ai := range r.tileCache.active {
		al := &r.tileCache.active[ai]
		if !al.active {
			continue
		}
		if int(al.batchStart) > cur {
			tSub := t
			if int(al.batchStart) <= len(t.batchBounds) {
				tSub.batchBounds = t.batchBounds[cur:int(al.batchStart)]
			} else {
				tSub.batchBounds = nil
			}
			if err := r.encodeBatches(cmd, tSub, st, batches[cur:int(al.batchStart)], plan, res, scale, frame, damageUnion, stats); err != nil {
				return err
			}
		}
		if err := r.compositeActiveTileLayer(cmd, t, st, al, stats); err != nil {
			return err
		}
		cur = int(al.batchStart + al.batchCount)
	}
	if cur < len(batches) {
		tSub := t
		if cur <= len(t.batchBounds) {
			tSub.batchBounds = t.batchBounds[cur:]
		} else {
			tSub.batchBounds = nil
		}
		if err := r.encodeBatches(cmd, tSub, st, batches[cur:], plan, res, scale, frame, damageUnion, stats); err != nil {
			return err
		}
	}
	return nil
}
