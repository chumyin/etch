//go:build (linux || darwin) && !android && (amd64 || arm64)

package vulkan

import (
	"image"
	"time"
	"unsafe"

	"github.com/ekesti/etch/gfx/gpu"
	"github.com/ekesti/etch/gfx/scene"
)

var (
	_ gpu.SessionResetter = (*Renderer)(nil)
	_ gpu.OverlayRenderer = (*Renderer)(nil)
)

type vkOverlayState struct {
	slabs     vkSlabRing
	store     *vkUploadStore
	atlasSync gpu.AtlasSync
}

func newVKOverlayState(d *Device) (*vkOverlayState, error) {
	slabs, err := newVKSlabRing(d)
	if err != nil {
		return nil, err
	}
	store, err := newVKUploadStore(d)
	if err != nil {
		slabs.destroy()
		return nil, err
	}
	return &vkOverlayState{
		slabs: slabs,
		store: store,
	}, nil
}

func (o *vkOverlayState) destroy() {
	if o == nil {
		return
	}
	o.slabs.destroy()
	if o.store != nil {
		o.store.destroy()
		o.store = nil
	}
}

// ResetSession discards session-scoped Vulkan caches (atlases, images, tile cache,
// indirect buffers, slab sync state, and swapchain frame age) while keeping the
// device, pipelines, and swapchain warm.
func (r *Renderer) ResetSession() {
	if r == nil || r.destroyed.Load() || r.dev == nil || r.dev.closed.Load() {
		return
	}
	r.waitAllInFlightFences()
	r.curCmd = 0
	r.hasAcquired = false
	r.tileCache.purge(r.dev, r.store)
	r.releaseBlurPyramid()
	r.releaseAllPassRTs()
	r.indirect.destroy(r.dev)
	r.atlasSync.Reset()
	if r.store != nil {
		r.store.resetSession()
	}
	r.mainSlabs.invalidateAll()
	r.slabs = &r.mainSlabs
	r.offscreenLastFrame = 0
	clear(r.wsi.lastFrames)
}

// RenderOverlay composites a host-owned secondary FramePlan and isolated
// Resources onto the active frame target between Render and Present without
// mutating the app's FramePlan or sharing its atlas/slab state.
func (r *Renderer) RenderOverlay(plan *scene.FramePlan, res gpu.Resources) (gpu.FrameStats, error) {
	start := time.Now()
	var stats gpu.FrameStats
	if r == nil || r.destroyed.Load() || r.dev == nil || r.dev.closed.Load() || r.dev.lost.Load() {
		return stats, gpu.ErrDeviceLost
	}
	if plan == nil || len(plan.Batches) == 0 || r.width <= 0 || r.height <= 0 {
		return stats, nil
	}

	if r.curCmd == 0 {
		if !r.isOffscreen || r.offscreenTex.img == 0 {
			return stats, gpu.ErrFrameSkipped
		}
		slotIdx := int(r.frameIdx % maxInFlight)
		if r.slotPending[slotIdx] {
			if waitRes := vkCall5(r.dev.dp.waitForFences, r.dev.dev, 1, uintptr(unsafe.Pointer(&r.inFlightFences[slotIdx])), uintptr(vkTrue), ^uintptr(0)); waitRes != vkSuccess {
				return stats, r.dev.vkErr("vkWaitForFences", waitRes)
			}
			r.slotPending[slotIdx] = false
			if r.store != nil {
				r.store.gcSlot(slotIdx)
			}
		}
		cmd := r.cmds[slotIdx]
		if res := vkCall3NoPtr(r.dev.dp.resetCommandPool, r.dev.dev, uintptr(r.cmdPools[slotIdx]), 0); res != vkSuccess {
			return stats, r.dev.vkErr("vkResetCommandPool", res)
		}
		r.cbBeginScratch = vkCommandBufferBeginInfo{
			SType: vkStructureTypeCommandBufferBeginInfo,
			Flags: vkCommandBufferUsageOneTimeSubmitBit,
		}
		if res := vkCall2(r.dev.dp.beginCommandBuffer, cmd, uintptr(unsafe.Pointer(&r.cbBeginScratch))); res != vkSuccess {
			return stats, r.dev.vkErr("vkBeginCommandBuffer", res)
		}
		r.curSlot = slotIdx
		r.curCmd = cmd
		r.curTargetImg = r.offscreenTex.img
		r.curTargetVW = r.offscreenTex.view
		r.curTargetDS = r.offscreenTex.descSet
		if r.offscreenTex.layout != vkImageLayoutColorAttachmentOptimal {
			oldLayout := r.offscreenTex.layout
			srcStage, srcAcc := vkTransitionSrcForLayout(oldLayout)
			cmdTransitionImage(r.dev, cmd, &r.barScratch, r.offscreenTex.img, vkImageAspectColorBit,
				oldLayout, vkImageLayoutColorAttachmentOptimal,
				srcAcc, vkAccessColorAttachmentReadBit|vkAccessColorAttachmentWriteBit,
				srcStage, vkPipelineStageColorAttachmentOutputBit)
			r.offscreenTex.layout = vkImageLayoutColorAttachmentOptimal
		}
		r.frameIdx++
	}

	scale := plan.Scale
	if scale <= 0 {
		scale = r.scale
	}
	if scale <= 0 {
		scale = 1
	}

	if r.overlay == nil {
		ov, err := newVKOverlayState(r.dev)
		if err != nil {
			return stats, err
		}
		r.overlay = ov
	}
	ov := r.overlay

	fullRect := image.Rect(0, 0, r.width, r.height)
	ovDirty := r.overlayDirtyScratch[:0]
	if plan.FullDamage || len(plan.DamageRects) == 0 {
		ovDirty = append(ovDirty, fullRect)
		stats.FullDamage = true
	} else {
		for _, dr := range plan.DamageRects {
			clamped := dr.Intersect(fullRect)
			if clamped.Empty() {
				continue
			}
			if clamped == fullRect || len(ovDirty) >= len(r.overlayDirtyScratch) {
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

	var ovUnion image.Rectangle
	for _, dr := range ovDirty {
		if ovUnion.Empty() {
			ovUnion = dr
		} else {
			ovUnion = ovUnion.Union(dr)
		}
	}

	frame := r.frameSeq.Add(1)
	slotIdx := r.curSlot
	cmd := r.curCmd

	ov.slabs.syncSlot(slotIdx, plan)
	ov.store.gcSlot(slotIdx)

	prevSlabs := r.slabs
	prevStore := r.store
	prevFU := r.fu
	prevDirty := r.dirtyRects

	r.slabs = &ov.slabs
	r.store = ov.store
	ov.store.beginUploads(cmd, slotIdx)
	ov.store.ensureWhiteTex()
	ov.atlasSync.Sync(res, ov.store)
	r.syncPlanImages(plan, res, frame)
	ov.store.endUploads()

	needStencil := plan.Flags&scene.PlanHasStencil != 0
	var stencilVW vkImageView
	var stencilImg vkImage
	if needStencil {
		r.ensureStencilAttachment()
		if r.stencilTex.img != 0 && r.stencilTex.layout != vkImageLayoutDepthStencilAttachmentOptimal {
			cmdTransitionImage(r.dev, cmd, &r.barScratch, r.stencilTex.img, stencilAspectMask(r.dev.stencilFmt),
				r.stencilTex.layout, vkImageLayoutDepthStencilAttachmentOptimal,
				0, vkAccessDepthStencilReadBit|vkAccessDepthStencilWriteBit,
				vkPipelineStageTopOfPipeBit, vkPipelineStageEarlyFragmentTestsBit)
			r.stencilTex.layout = vkImageLayoutDepthStencilAttachmentOptimal
		}
		stencilVW = r.stencilTex.view
		stencilImg = r.stencilTex.img
	}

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
	r.dirtyRects = ovDirty

	rootT := vkTargetInfo{
		img:            r.curTargetImg,
		vw:             r.curTargetVW,
		ds:             r.curTargetDS,
		stencilVW:      stencilVW,
		stencilImg:     stencilImg,
		w:              r.width,
		h:              r.height,
		canSample:      r.curTargetDS != 0,
		canTransferSrc: r.isOffscreen || r.wsi.canTransferSrc,
		needStencil:    stencilVW != 0,
		batchBounds:    plan.BatchBounds,
	}
	r.beginDynamicRenderingRect(cmd, r.curTargetVW, 0, stencilVW, r.width, r.height, ovUnion, vkAttachmentLoadOpLoad, vkAttachmentLoadOpClear)
	st := vkBatchState{}
	if stencilVW != 0 {
		st.stBase = stencilModeDisabled
	}
	err := r.encodeBatches(cmd, rootT, &st, plan.Batches, plan, res, scale, frame, ovUnion, &stats)
	vkCall1NoPtr(r.dev.dp.cmdEndRendering, cmd)

	stats.UploadedBytes = ov.store.uploadedBytes
	stats.StagedCopies = ov.store.stagedCopies

	r.slabs = prevSlabs
	r.store = prevStore
	r.fu = prevFU

	if err != nil {
		r.dirtyRects = prevDirty
		return stats, err
	}

	// Merge overlay dirty rects into prevDirty so Present incremental damage includes both layers.
	merged := r.dirtyScratch[:0]
	for _, dr := range prevDirty {
		if !dr.Empty() && len(merged) < len(r.dirtyScratch) {
			merged = append(merged, dr)
		}
	}
	for _, dr := range ovDirty {
		if len(merged) >= len(r.dirtyScratch) {
			merged = append(merged[:0], fullRect)
			break
		}
		merged = append(merged, dr)
	}
	r.dirtyRects = merged

	if r.isOffscreen {
		r.offscreenLastFrame = frame
	} else if r.hasAcquired && len(r.dirtyRects) > 0 {
		r.wsi.lastFrames[r.curImgIdx] = frame
	}
	stats.EncodeNS = time.Since(start).Nanoseconds()
	return stats, nil
}

func vkTransitionSrcForLayout(oldLayout uint32) (stage, access uint32) {
	switch oldLayout {
	case vkImageLayoutTransferSrcOptimal:
		return vkPipelineStageTransferBit, vkAccessTransferReadBit
	case vkImageLayoutColorAttachmentOptimal:
		return vkPipelineStageColorAttachmentOutputBit, vkAccessColorAttachmentWriteBit
	case vkImageLayoutPresentSrcKHR:
		return vkPipelineStageBottomOfPipeBit, 0
	case vkImageLayoutShaderReadOnlyOptimal:
		return vkPipelineStageFragmentShaderBit, vkAccessShaderReadBit
	default:
		return vkPipelineStageTopOfPipeBit, 0
	}
}
