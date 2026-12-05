//go:build darwin

package metal

import (
	"fmt"
	"image"
	"runtime"
	"time"

	"github.com/ekesti/etch/gfx/gpu"
	"github.com/ekesti/etch/gfx/scene"
)

var (
	_ gpu.SessionResetter = (*Renderer)(nil)
	_ gpu.OverlayRenderer = (*Renderer)(nil)
)

type metalOverlayState struct {
	slabs        umaSlabRing
	store        *stagedUploadStore
	atlasSync    gpu.AtlasSync
	dirtyScratch [32]image.Rectangle
}

func newMetalOverlayState(dev *Device, beforeOverwrite func()) *metalOverlayState {
	st := &metalOverlayState{
		slabs: newUMASlabRing(dev.mtlDev),
		store: newRendererUploadStore(dev),
	}
	st.store.queue = dev.queue
	st.store.beforeSharedOverwrite = beforeOverwrite
	return st
}

func (o *metalOverlayState) destroy() {
	if o == nil {
		return
	}
	o.slabs.destroy()
	if o.store != nil {
		o.store.destroy()
	}
}

// ResetSession discards session-scoped GPU caches (atlases, cached images,
// tile cache, indirect cull state, slab sync flags, and drawable age history)
// while keeping the Metal device, PSOs, and host surface warm.
func (r *Renderer) ResetSession() {
	if r == nil || r.dev == nil {
		return
	}
	runtime.LockOSThread()
	pool := poolPush()
	defer r.endPool(pool)

	r.abortFrame()
	if !r.isOffscreen {
		r.fetcher.drain()
	}
	r.waitAllInFlight()

	r.tileCache.purge()
	r.releaseBlurPyramid()
	r.releaseAllPassRTs()
	r.clearPassDescriptorTextures()
	r.indirect.destroy()
	r.atlasSync.Reset()
	if r.store != nil {
		r.store.resetSession()
	}
	r.slabs.invalidateAll()

	r.seenDrawables = [maxInFlight]id{}
	r.seenDrawableSeq = [maxInFlight]uint64{}
	r.seenNext = 0
	r.needFullFrame = true
	r.offscreenRendered = false
}

// RenderOverlay composites a host-owned secondary FramePlan and isolated
// Resources onto the current frame target between Render and Present without
// mutating the app's FramePlan or sharing its atlas/slab state.
func (r *Renderer) RenderOverlay(plan *scene.FramePlan, res gpu.Resources) (gpu.FrameStats, error) {
	start := time.Now()
	var stats gpu.FrameStats
	if r == nil || r.dev == nil || plan == nil || len(plan.Batches) == 0 || r.width <= 0 || r.height <= 0 {
		return stats, nil
	}

	if r.curCmd == 0 || r.curTarget == 0 {
		if !r.isOffscreen || r.offscreenTex == 0 {
			return stats, gpu.ErrFrameSkipped
		}
		if err := r.Resize(r.width, r.height, r.scale); err != nil {
			return stats, err
		}
		cmd := msg0(r.dev.queue, selCommandBufferWithUnretainedRefs)
		if cmd == 0 {
			return stats, fmt.Errorf("metal: failed to allocate overlay command buffer")
		}
		msg0(cmd, selRetain)
		r.curCmd = cmd
		r.curTarget = r.offscreenTex
		r.curSlot = int(r.frameIdx % maxInFlight)
		r.frameIdx++
	}

	scale := plan.Scale
	if scale <= 0 {
		scale = r.scale
	}
	if scale <= 0 {
		scale = 1
	}

	ov := r.overlay
	if ov == nil {
		ov = newMetalOverlayState(r.dev, r.waitAllInFlight)
		r.overlay = ov
	}

	fullRect := image.Rect(0, 0, r.width, r.height)
	ovDirty := ov.dirtyScratch[:0]
	if plan.FullDamage || len(plan.DamageRects) == 0 {
		ovDirty = append(ovDirty, fullRect)
		stats.FullDamage = true
	} else {
		for _, dr := range plan.DamageRects {
			clamped := dr.Intersect(fullRect)
			if clamped.Empty() {
				continue
			}
			if clamped == fullRect || len(ovDirty) >= len(ov.dirtyScratch) {
				ovDirty = append(ovDirty[:0], fullRect)
				stats.FullDamage = true
				break
			}
			ovDirty = append(ovDirty, clamped)
		}
	}
	if len(ovDirty) == 0 {
		return stats, nil
	}
	stats.DamageRects = uint32(len(ovDirty))

	runtime.LockOSThread()
	pool := poolPush()
	defer r.endPool(pool)

	frame := r.frameSeq.Add(1)
	slotIdx := r.curSlot
	cmd := r.curCmd

	ov.slabs.syncSlot(slotIdx, plan)
	r.syncTexturesWith(cmd, plan, res, frame, ov.store, &ov.atlasSync)
	ov.store.endBlitIfOpen()

	needStencil := plan.Flags&scene.PlanHasStencil != 0
	var stencilTex id
	if needStencil {
		r.ensureStencilAttachment()
		stencilTex = r.stencilTex
	}

	enc := r.beginRenderPass(cmd, r.curTarget, r.width, r.height, mtlLoadActionLoad, stencilTex, 0)
	if enc == 0 {
		return stats, fmt.Errorf("metal: failed to begin overlay render encoder")
	}

	// Swap active store/uniform/dirty pointers onto Renderer so encodeBatches
	// reads isolated overlay textures/uniforms with zero changes to the hot path;
	// slabs are passed directly via t.slabs without touching r.slabs.
	prevStore := r.store
	prevFU := r.fu
	prevDirty := r.dirtyRects
	r.store = ov.store
	r.dirtyRects = ovDirty
	r.fu = frameUniforms{
		viewportW:    float32(r.width),
		viewportH:    float32(r.height),
		scale:        scale,
		paramCount:   uint32(len(plan.Params)),
		clipCount:    uint32(len(plan.Clips)),
		brushCount:   uint32(len(plan.Brushes)),
		stopCount:    uint32(len(plan.GradientStops)),
		xform3DCount: uint32(len(plan.Transforms3D)),
	}
	r.curEnc = enc

	st := metalBatchState{encHasStencil: needStencil, boundDSS: r.dev.dssDisabled}
	t := mtlTargetInfo{
		tex:         r.curTarget,
		stencilTex:  stencilTex,
		w:           r.width,
		h:           r.height,
		needStencil: needStencil,
		batchBounds: plan.BatchBounds,
		slabs:       &ov.slabs,
	}
	enc, err := r.encodeBatches(cmd, enc, t, &st, plan.Batches, plan, res, scale, frame, &stats)
	if enc != 0 {
		msg0(enc, selEndEncoding)
		r.curEnc = 0
	}

	stats.UploadedBytes = ov.store.frameUploaded
	stats.StagedCopies = ov.store.frameCopies

	// Restore main renderer state cleanly even if encodeBatches errored.
	r.store = prevStore
	r.fu = prevFU
	r.dirtyRects = prevDirty

	if err != nil {
		return stats, err
	}
	if r.isOffscreen {
		r.offscreenRendered = true
	}
	encodeNS := time.Since(start).Nanoseconds()
	if encodeNS < 0 {
		encodeNS = 0
	}
	stats.EncodeNS = encodeNS
	return stats, nil
}
