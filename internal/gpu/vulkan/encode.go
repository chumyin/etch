//go:build (linux || darwin) && !android && (amd64 || arm64)

package vulkan

import (
	"image"
	"runtime"
	"time"
	"unsafe"

	"github.com/ekesti/etch/gfx/atlas"
	"github.com/ekesti/etch/gfx/gpu"
	"github.com/ekesti/etch/gfx/scene"
	"github.com/ekesti/etch/internal/os/driver"
)

func (r *Renderer) pipeline(kind psoKind, stencilMode uint8) (vkPipeline, error) {
	return r.pipelineSpec(kind, clipSpecActive, stencilMode, depthModeNone)
}

func (r *Renderer) pipelineDepth(kind psoKind, stencilMode, depthMode uint8) (vkPipeline, error) {
	return r.pipelineSpec(kind, clipSpecActive, stencilMode, depthMode)
}

func (r *Renderer) pipelineSpec(kind psoKind, clipSpec, stencilMode, depthMode uint8) (vkPipeline, error) {
	if !psoHasClipSpec(kind) {
		clipSpec = clipSpecNone
	}
	if r.psoLocalFmt != r.colorFmt {
		r.psoLocal = [2][3][4][psoKindCount]vkPipeline{}
		r.psoLocalFmt = r.colorFmt
	}
	if int(clipSpec) < 2 && int(stencilMode) < 3 && int(depthMode) < 4 && int(kind) < psoKindCount {
		if p := r.psoLocal[clipSpec][stencilMode][depthMode][kind]; p != 0 {
			return p, nil
		}
	}
	p, err := r.dev.pipelineSpec(kind, r.colorFmt, clipSpec, stencilMode, depthMode)
	if err == nil && int(clipSpec) < 2 && int(stencilMode) < 3 && int(depthMode) < 4 && int(kind) < psoKindCount {
		r.psoLocal[clipSpec][stencilMode][depthMode][kind] = p
	}
	return p, err
}

func (r *Renderer) bindSlabs(cmd vkCommandBuffer, slotIdx int, layout vkPipelineLayout, slabs *vkSlabRing) {
	vkCall8(r.dev.dp.cmdBindDescriptorSets, cmd, vkPipelineBindPointGraphics,
		uintptr(layout), 0, 1, uintptr(unsafe.Pointer(&slabs.descSets[slotIdx])), 0, 0)
	vkCall6(r.dev.dp.cmdPushConstants, cmd, uintptr(layout),
		vkShaderStageVertexBit|vkShaderStageFragmentBit, 0, unsafe.Sizeof(r.fu), uintptr(unsafe.Pointer(&r.fu)))
}

func (r *Renderer) ensureUploadCmd() vkCommandBuffer {
	if r.curCmd != 0 {
		return r.curCmd
	}
	slotIdx := r.uploadSlot
	cmd := r.cmds[slotIdx]
	if res := vkCall3NoPtr(r.dev.dp.resetCommandPool, r.dev.dev, uintptr(r.cmdPools[slotIdx]), 0); res != vkSuccess {
		r.uploadErr = r.dev.vkErr("vkResetCommandPool", res)
		return 0
	}
	r.cbBeginScratch = vkCommandBufferBeginInfo{
		SType: vkStructureTypeCommandBufferBeginInfo,
		Flags: vkCommandBufferUsageOneTimeSubmitBit,
	}
	if res := vkCall2(r.dev.dp.beginCommandBuffer, cmd, uintptr(unsafe.Pointer(&r.cbBeginScratch))); res != vkSuccess {
		r.uploadErr = r.dev.vkErr("vkBeginCommandBuffer", res)
		return 0
	}
	r.curCmd = cmd
	return cmd
}

func (r *Renderer) syncPlanImages(plan *scene.FramePlan, res gpu.Resources, frame uint64) {
	r.store.sweepEvictedImages(res.Images)
	r.store.sweepEvictedExtTextures(res.Textures)
	if plan.Flags&scene.PlanHasImages != 0 {
		var prevCacheID, prevExtID uint16
		for i := range plan.Batches {
			b := plan.Batches[i]
			if b.Shader != scene.ShaderImage {
				continue
			}
			imgID := uint16(b.AtlasPage)
			if b.AtlasKind == scene.ImageSourceExternal {
				if res.Textures != nil && imgID != prevExtID {
					r.store.prepareExternalTexture(imgID, res.Textures, frame)
					prevExtID = imgID
				}
			} else if res.Images != nil && imgID != prevCacheID {
				r.store.prepareImage(imgID, res.Images, frame)
				prevCacheID = imgID
			}
		}
	}
	if plan.Flags&scene.PlanHasCustom != 0 && res.Textures != nil {
		for i := range plan.Batches {
			b := plan.Batches[i]
			if b.Shader != scene.ShaderCustom {
				continue
			}
			end := min(int(b.Range.Start+b.Range.Count), len(plan.Primitives))
			for idx := int(b.Range.Start); idx < end; idx++ {
				pr := plan.Primitives[idx]
				if pr.Flags&scene.PrimFlagCustomBinding != 0 {
					bid := int(pr.ExtraParamID)
					if bid > 0 && bid < len(plan.CustomBindings) {
						cb := plan.CustomBindings[bid]
						for _, tid := range cb.Tex {
							if tid != 0 {
								r.store.prepareExternalTexture(tid, res.Textures, frame)
							}
						}
					}
				} else if pr.ExtraParamID != 0 {
					r.store.prepareExternalTexture(uint16(pr.ExtraParamID), res.Textures, frame)
				}
			}
		}
		for i := range plan.Passes {
			pn := &plan.Passes[i]
			if pn.EffectMaterial == 0 {
				continue
			}
			for _, tid := range pn.EffectTex {
				if tid != 0 {
					r.store.prepareExternalTexture(tid, res.Textures, frame)
				}
			}
		}
	}
}

func (r *Renderer) submitUploadOnly(slotIdx int) error {
	cmd := r.curCmd
	r.curCmd = 0
	if cmd == 0 {
		return nil
	}
	if res := vkCall1NoPtr(r.dev.dp.endCommandBuffer, cmd); res != vkSuccess {
		return r.dev.vkErr("vkEndCommandBuffer(upload)", res)
	}
	fence := r.inFlightFences[slotIdx]
	if res := vkCall3(r.dev.dp.resetFences, r.dev.dev, 1, uintptr(unsafe.Pointer(&r.inFlightFences[slotIdx]))); res != vkSuccess {
		return r.dev.vkErr("vkResetFences(upload)", res)
	}
	r.siScratch = vkSubmitInfo{
		SType:              vkStructureTypeSubmitInfo,
		CommandBufferCount: 1,
		PCommandBuffers:    &r.cmds[slotIdx],
	}
	r.dev.queueMu.Lock()
	subRes := vkCall4(r.dev.dp.queueSubmit, r.dev.queue, 1, uintptr(unsafe.Pointer(&r.siScratch)), uintptr(fence))
	if subRes == vkSuccess {
		r.slotPending[slotIdx] = true
	}
	r.dev.queueMu.Unlock()
	if subRes != vkSuccess {
		return r.dev.vkErr("vkQueueSubmit(upload)", subRes)
	}
	r.frameIdx++
	if r.isOffscreen {
		if res := vkCall5(r.dev.dp.waitForFences, r.dev.dev, 1, uintptr(unsafe.Pointer(&r.inFlightFences[slotIdx])), uintptr(vkTrue), ^uintptr(0)); res != vkSuccess {
			return r.dev.vkErr("vkWaitForFences(upload)", res)
		}
		r.slotPending[slotIdx] = false
		r.store.gcSlot(slotIdx)
	}
	return nil
}

func stencilAspectMask(fmt uint32) vkFlags {
	if fmt == vkFormatD24UnormS8Uint || fmt == vkFormatD32SfloatS8Uint {
		return vkImageAspectDepthBit | vkImageAspectStencilBit
	}
	return vkImageAspectStencilBit
}

// Render records atlas uploads (B1), UMA slab sync, B5 blur passes, B3 partial
// damage, and instanced draw calls onto the triple-buffered command buffer.
func (r *Renderer) Render(plan *scene.FramePlan, res gpu.Resources) (gpu.FrameStats, error) {
	start := time.Now()
	var stats gpu.FrameStats
	if r == nil || r.destroyed.Load() || r.dev == nil || r.dev.closed.Load() || r.dev.lost.Load() {
		return stats, gpu.ErrDeviceLost
	}
	if plan == nil {
		return stats, nil
	}

	if !plan.Viewport.Empty() && (plan.Viewport.Dx() != r.width || plan.Viewport.Dy() != r.height) {
		if err := r.Resize(plan.Viewport.Dx(), plan.Viewport.Dy(), plan.Scale); err != nil {
			return stats, err
		}
	}
	scale := plan.Scale
	if scale <= 0 {
		scale = r.scale
	}
	if scale <= 0 {
		scale = 1
	}

	if r.residency != driver.ResidencyActive {
		r.purgedBytes = applyResidency(r.dev, driver.ResidencyActive, r.frameSeq.Load(), r.store, &r.atlasSync, nil)
		r.residency = driver.ResidencyActive
	}

	if !r.isOffscreen && (r.wsi.swapchain == 0 || r.wsiDirty) {
		if err := r.rebuildSwapchain(uint32(r.width), uint32(r.height)); err != nil {
			return stats, err
		}
	}

	needStencil := plan.Flags&scene.PlanHasStencil != 0
	needRootDepth := plan.Flags&scene.PlanHasOpaqueEarlyZ != 0 && r.dev.depthStencilFmt != 0 &&
		((plan.Flags&scene.PlanHasPasses == 0 && len(plan.EarlyZBatches) > 0 && plan.EarlyZTotalPrims > 0) ||
			(plan.Flags&scene.PlanHasPasses != 0 && len(plan.Passes) > 0 && plan.Passes[len(plan.Passes)-1].EarlyZTotalPrims > 0))

	slotIdx := int(r.frameIdx % maxInFlight)
	if r.slotPending[slotIdx] {
		if waitRes := vkCall5(r.dev.dp.waitForFences, r.dev.dev, 1, uintptr(unsafe.Pointer(&r.inFlightFences[slotIdx])), uintptr(vkTrue), ^uintptr(0)); waitRes != vkSuccess {
			return stats, r.dev.vkErr("vkWaitForFences", waitRes)
		}
		r.slotPending[slotIdx] = false
		r.store.gcSlot(slotIdx)
	} else if !r.anySlotPending() {
		r.store.gcSlot(slotIdx)
	}

	fullRect := image.Rect(0, 0, r.width, r.height)
	r.dirtyRects = r.dirtyScratch[:0]
	fullDamage := plan.FullDamage || plan.BufferAge == 0
	if !fullDamage {
		for _, dr := range plan.DamageRects {
			clamped := dr.Intersect(fullRect)
			if !clamped.Empty() {
				r.dirtyRects = append(r.dirtyRects, clamped)
			}
		}
	}

	// Always sync dirty slabs/layers/clips/params/brushes and flush pending atlas/image uploads,
	// even when len(DamageRects) == 0 && !FullDamage, so incremental updates are never dropped.
	r.slabs.syncSlot(slotIdx, plan)
	if plan.IndirectDirty {
		// Advance active index-buffer epochs even on partial-damage frames that skip indirect culling/drawing
		// so subsequent full-damage frames with IndirectDirty=false never reuse stale index buffers.
		if r.indirect.epoch > 0 {
			r.indirect.epoch++
		}
		if r.indirect.directEpoch > 0 {
			r.indirect.directEpoch++
		}
	}

	canSkipRender := !fullDamage && len(r.dirtyRects) == 0 &&
		((r.isOffscreen && r.offscreenTex.layout != vkImageLayoutUndefined && r.offscreenLastFrame != 0) ||
			(!r.isOffscreen && r.wsi.swapchain != 0 && !r.wsi.hasUndefinedLayout() && !r.wsi.hasUnrenderedImage()))
	if canSkipRender {
		r.uploadSlot = slotIdx
		r.uploadErr = nil
		r.curCmd = 0
		r.hasAcquired = false
		r.store.beginUploads(0, slotIdx)
		r.atlasSync.Sync(res, r.store)
		r.syncPlanImages(plan, res, r.frameSeq.Load())
		r.store.endUploads()
		if r.uploadErr != nil {
			r.curCmd = 0
			return stats, r.uploadErr
		}
		if r.curCmd != 0 {
			if err := r.submitUploadOnly(slotIdx); err != nil {
				return stats, err
			}
		}
		stats.UploadedBytes = r.store.uploadedBytes
		stats.StagedCopies = r.store.stagedCopies
		stats.PurgeableBytes = r.purgedBytes
		stats.EncodeNS = time.Since(start).Nanoseconds()
		return stats, nil
	}

	r.hasAcquired = false
	r.suboptimal = false
	var targetImg vkImage
	var targetVW vkImageView
	var targetDS vkDescriptorSet
	var oldTargetLayout uint32
	if r.isOffscreen {
		targetImg = r.offscreenTex.img
		targetVW = r.offscreenTex.view
		targetDS = r.offscreenTex.descSet
		oldTargetLayout = r.offscreenTex.layout
		if r.offscreenLastFrame == 0 {
			fullDamage = true
		}
	} else {
		imgIdx, acqRes, fromPrefetch := r.acquirer.take(r.wsi.swapchain)
		if !fromPrefetch {
			imgIdx, acqRes = r.acquirer.acquire(r.wsi.swapchain, r.imgAvailSems[slotIdx], ^uint64(0))
		}
		if acqRes == vkErrorOutOfDateKHR {
			if err := r.rebuildSwapchain(uint32(r.width), uint32(r.height)); err != nil {
				return stats, err
			}
			fromPrefetch = false
			imgIdx, acqRes = r.acquirer.acquire(r.wsi.swapchain, r.imgAvailSems[slotIdx], ^uint64(0))
			if acqRes == vkErrorOutOfDateKHR {
				r.wsiDirty = true
				return stats, gpu.ErrFrameSkipped
			}
			fullRect = image.Rect(0, 0, r.width, r.height)
		}
		if acqRes != vkSuccess && acqRes != vkSuboptimalKHR {
			return stats, r.dev.vkErr("vkAcquireNextImageKHR", acqRes)
		}
		if fromPrefetch {
			r.imgAvailSems[slotIdx], r.acquireSem = r.acquireSem, r.imgAvailSems[slotIdx]
		}
		r.curImgIdx = imgIdx
		r.suboptimal = acqRes == vkSuboptimalKHR
		r.hasAcquired = true
		targetImg = r.wsi.images[imgIdx]
		targetVW = r.wsi.views[imgIdx]
		targetDS = r.wsi.descSets[imgIdx]
		oldTargetLayout = r.wsi.layouts[imgIdx]
		prevSeq := r.wsi.lastFrames[imgIdx]
		nextFrame := r.frameSeq.Load() + 1
		if prevSeq == 0 || plan.BufferAge <= 0 || nextFrame <= prevSeq || nextFrame-prevSeq > uint64(plan.BufferAge) {
			fullDamage = true
		}
	}

	if needRootDepth {
		r.ensureDepthStencilAttachment()
	}
	if needStencil && !needRootDepth {
		r.ensureStencilAttachment()
	}

	// Never LOAD an UNDEFINED target image: force fullDamage on first touch.
	if oldTargetLayout == vkImageLayoutUndefined {
		fullDamage = true
	}
	if fullDamage {
		r.dirtyRects = append(r.dirtyScratch[:0], fullRect)
		stats.FullDamage = true
	}
	r.curFullDamage = fullDamage
	stats.DamageRects = uint32(len(r.dirtyRects))
	fullArea := r.width * r.height
	dirtyArea := fullArea
	if !fullDamage {
		dirtyArea = 0
		for _, dr := range r.dirtyRects {
			dirtyArea += dr.Dx() * dr.Dy()
		}
	}

	var damageUnion image.Rectangle
	if fullDamage {
		damageUnion = fullRect
	} else if !plan.DamageUnion.Empty() {
		damageUnion = plan.DamageUnion.Intersect(fullRect)
	} else {
		for _, dr := range r.dirtyRects {
			damageUnion = damageUnion.Union(dr)
		}
	}

	r.uploadSlot = slotIdx
	r.uploadErr = nil
	r.curCmd = 0
	cmd := r.ensureUploadCmd()
	if cmd == 0 {
		r.hasAcquired = false
		return stats, r.uploadErr
	}

	r.frameIdx++
	frame := r.frameSeq.Add(1)
	r.curSlot = slotIdx
	r.curCmd = cmd
	r.curTargetImg = targetImg
	r.curTargetVW = targetVW
	r.curTargetDS = targetDS

	// Run B1 staged atlas/image uploads.
	r.store.beginUploads(cmd, slotIdx)
	r.store.ensureWhiteTex()
	r.store.ensureZeroTex()
	r.atlasSync.Sync(res, r.store)
	r.syncPlanImages(plan, res, frame)
	r.store.endUploads()

	// Transition render target -> COLOR_ATTACHMENT_OPTIMAL.
	srcStage := uint32(vkPipelineStageTopOfPipeBit)
	srcAcc := uint32(0)
	if oldTargetLayout == vkImageLayoutTransferSrcOptimal {
		srcStage = vkPipelineStageTransferBit
		srcAcc = vkAccessTransferReadBit
	} else if oldTargetLayout == vkImageLayoutColorAttachmentOptimal {
		srcStage = vkPipelineStageColorAttachmentOutputBit
		srcAcc = vkAccessColorAttachmentWriteBit
	} else if oldTargetLayout == vkImageLayoutPresentSrcKHR {
		srcStage = vkPipelineStageBottomOfPipeBit
		srcAcc = 0
	} else if oldTargetLayout == vkImageLayoutShaderReadOnlyOptimal {
		srcStage = vkPipelineStageFragmentShaderBit
		srcAcc = vkAccessShaderReadBit
	}
	if oldTargetLayout != vkImageLayoutColorAttachmentOptimal {
		cmdTransitionImage(r.dev, cmd, &r.barScratch, targetImg, vkImageAspectColorBit,
			oldTargetLayout, vkImageLayoutColorAttachmentOptimal,
			srcAcc, vkAccessColorAttachmentReadBit|vkAccessColorAttachmentWriteBit,
			srcStage, vkPipelineStageColorAttachmentOutputBit)
	}
	if needStencil && !needRootDepth && r.stencilTex.img != 0 && r.stencilTex.layout != vkImageLayoutDepthStencilAttachmentOptimal {
		cmdTransitionImage(r.dev, cmd, &r.barScratch, r.stencilTex.img, stencilAspectMask(r.dev.stencilFmt),
			r.stencilTex.layout, vkImageLayoutDepthStencilAttachmentOptimal,
			0, vkAccessDepthStencilReadBit|vkAccessDepthStencilWriteBit,
			vkPipelineStageTopOfPipeBit, vkPipelineStageEarlyFragmentTestsBit)
		r.stencilTex.layout = vkImageLayoutDepthStencilAttachmentOptimal
	}
	if needRootDepth && r.depthStencilTex.img != 0 && r.depthStencilTex.layout != vkImageLayoutDepthStencilAttachmentOptimal {
		cmdTransitionImage(r.dev, cmd, &r.barScratch, r.depthStencilTex.img, stencilAspectMask(r.dev.depthStencilFmt),
			r.depthStencilTex.layout, vkImageLayoutDepthStencilAttachmentOptimal,
			0, vkAccessDepthStencilReadBit|vkAccessDepthStencilWriteBit,
			vkPipelineStageTopOfPipeBit, vkPipelineStageEarlyFragmentTestsBit)
		r.depthStencilTex.layout = vkImageLayoutDepthStencilAttachmentOptimal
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

	var stencilVW, depthVW vkImageView
	var stencilImg, depthImg vkImage
	if needRootDepth && r.depthStencilTex.view != 0 {
		depthVW = r.depthStencilTex.view
		depthImg = r.depthStencilTex.img
		stencilVW = depthVW
		stencilImg = depthImg
	} else if needStencil && r.stencilTex.view != 0 {
		stencilVW = r.stencilTex.view
		stencilImg = r.stencilTex.img
	}

	if len(r.dirtyRects) > 0 {
		clearFull := fullDamage || (len(r.dirtyRects) == 1 && r.dirtyRects[0] == fullRect)
		renderArea := fullRect
		colorLoad := uint32(vkAttachmentLoadOpLoad)
		if clearFull {
			colorLoad = vkAttachmentLoadOpClear
		} else if len(r.dirtyRects) == 1 {
			renderArea = r.dirtyRects[0]
			colorLoad = vkAttachmentLoadOpClear
		} else if !damageUnion.Empty() {
			renderArea = damageUnion
		}
		abortRender := func(err error) (gpu.FrameStats, error) {
			_ = vkCall1NoPtr(r.dev.dp.endCommandBuffer, cmd)
			r.curCmd = 0
			r.hasAcquired = false
			return stats, err
		}

		rootT := vkTargetInfo{
			img:            targetImg,
			vw:             targetVW,
			ds:             targetDS,
			stencilVW:      stencilVW,
			stencilImg:     stencilImg,
			depthVW:        depthVW,
			depthImg:       depthImg,
			w:              r.width,
			h:              r.height,
			canSample:      targetDS != 0,
			canTransferSrc: r.isOffscreen || r.wsi.canTransferSrc,
			needStencil:    stencilVW != 0,
			needDepth:      depthVW != 0,
		}

		defer func() {
			if len(r.passRTs) > 0 {
				r.releaseFramePassRTs(frame)
			}
		}()

		if plan.Flags&scene.PlanHasPasses != 0 && len(plan.Passes) > 0 {
			if err := r.renderPassGraph(cmd, rootT, renderArea, colorLoad, plan, res, scale, frame, damageUnion, &stats); err != nil {
				return abortRender(err)
			}
		} else {
			useTileCache := false
			if plan.Flags&scene.PlanHasTileCache != 0 && len(plan.CachedLayers) > 0 {
				var err error
				useTileCache, err = r.prepareTileCache(cmd, plan, res, scale, frame, &stats)
				if err != nil {
					return abortRender(err)
				}
				if useTileCache {
					rootT.depthVW = 0
					rootT.depthImg = 0
					rootT.needDepth = false
					rootT.orders = nil
					rootT.depthStep = 0
					depthVW = 0
					if !needStencil {
						stencilVW = 0
						rootT.stencilVW = 0
						rootT.stencilImg = 0
						rootT.needStencil = false
					} else {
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
						rootT.stencilVW = stencilVW
						rootT.stencilImg = stencilImg
						rootT.needStencil = stencilVW != 0
					}
				}
			}
			if !fullDamage && !needStencil && rootT.needDepth && fullArea > 0 && dirtyArea*4 < fullArea {
				depthVW = 0
				stencilVW = 0
				rootT.depthVW = 0
				rootT.depthImg = 0
				rootT.needDepth = false
				rootT.stencilVW = 0
				rootT.stencilImg = 0
				rootT.needStencil = false
			}
			useIndirect := !useTileCache && plan.Flags&scene.PlanHasIndirect != 0 &&
				len(plan.IndirectGroups) > 0 && len(plan.PrimIndices) >= 2048 &&
				(fullDamage || fullArea == 0 || dirtyArea*3 >= fullArea) &&
				r.canUseIndirectGroups(plan)
			if useIndirect {
				if err := r.encodeComputeCull(cmd, slotIdx, plan, scale); err != nil {
					return abortRender(err)
				}
			}
			batches := plan.Batches
			rootT.batchBounds = plan.BatchBounds
			if rootT.needDepth && len(plan.EarlyZBatches) > 0 && plan.EarlyZTotalPrims > 0 {
				batches = plan.EarlyZBatches
				rootT.batchBounds = plan.EarlyZBatchBounds
				rootT.orders = plan.EarlyZOrders
				rootT.depthStep = 0.5 / float32(plan.EarlyZTotalPrims+2)
			}
			useDirectIndexed := !useTileCache && !useIndirect && plan.Flags&scene.PlanHasIndirect != 0 &&
				len(plan.IndirectGroups) > 0 && len(plan.PrimIndices) >= 64 &&
				len(plan.IndirectGroups) < len(batches) &&
				(fullDamage || fullArea == 0 || dirtyArea*3 >= fullArea) &&
				(plan.Flags&scene.PlanHasOpaqueEarlyZ == 0 || rootT.needDepth) &&
				r.canUseIndirectGroups(plan)
			if useDirectIndexed {
				if err := r.uploadDirectIndexed(slotIdx, plan); err != nil {
					return abortRender(err)
				}
			}
			r.beginDynamicRenderingRect(cmd, targetVW, depthVW, stencilVW, r.width, r.height, renderArea, colorLoad, vkAttachmentLoadOpClear)
			if colorLoad == vkAttachmentLoadOpLoad {
				r.clearDirtyColorRects(cmd)
			}
			st := vkBatchState{}
			if stencilVW != 0 {
				st.stBase = stencilModeDisabled
			}
			var encErr error
			if useTileCache {
				encErr = r.encodeMainWithTileCache(cmd, rootT, &st, plan, res, scale, frame, damageUnion, &stats)
			} else if useIndirect {
				encErr = r.encodeIndirectGroups(cmd, rootT, &st, plan, res, scale, &stats, false)
			} else if useDirectIndexed {
				encErr = r.encodeIndirectGroups(cmd, rootT, &st, plan, res, scale, &stats, true)
			} else {
				encErr = r.encodeBatches(cmd, rootT, &st, batches, plan, res, scale, frame, damageUnion, &stats)
			}
			if encErr != nil {
				vkCall1NoPtr(r.dev.dp.cmdEndRendering, cmd)
				return abortRender(encErr)
			}
			vkCall1NoPtr(r.dev.dp.cmdEndRendering, cmd)
		}
	}
	if r.isOffscreen {
		r.offscreenTex.layout = vkImageLayoutColorAttachmentOptimal
		if len(r.dirtyRects) > 0 {
			r.offscreenLastFrame = frame
		}
	} else {
		r.wsi.layouts[r.curImgIdx] = vkImageLayoutColorAttachmentOptimal
		if len(r.dirtyRects) > 0 {
			r.wsi.lastFrames[r.curImgIdx] = frame
		}
	}

	stats.UploadedBytes = r.store.uploadedBytes
	stats.StagedCopies = r.store.stagedCopies
	stats.PurgeableBytes = r.purgedBytes
	stats.EncodeNS = time.Since(start).Nanoseconds()
	return stats, nil
}

func (r *Renderer) canUseIndirectGroups(plan *scene.FramePlan) bool {
	if !r.dev.hasBindless || r.store.bindlessPool == 0 {
		for gi := range plan.IndirectGroups {
			if plan.IndirectGroups[gi].Bindless {
				return false
			}
		}
	}
	if r.store == nil {
		return true
	}
	// Fallback if any indirect ShaderImage group contains an A8 image
	// (needs psoImageA8 specialization) or conflicting bindless samplers
	// on the same image ID.
	var seenImgSamp [64]uint8
	for gi := range plan.IndirectGroups {
		g := plan.IndirectGroups[gi]
		if g.UIBatch {
			return false
		}
		if g.Shader == scene.ShaderCustom {
			return false
		}
		if g.Shader == scene.ShaderImage {
			if g.AtlasKind != scene.ImageSourceCache {
				return false
			}
			if r.store.imageIsA8(uint16(g.AtlasPage)) {
				return false
			}
			if g.Bindless {
				end := min(int(g.Start+g.Count), len(plan.PrimIndices))
				for k := int(g.Start); k < end; k++ {
					pid := plan.PrimIndices[k]
					if int(pid) >= len(plan.Primitives) {
						continue
					}
					p := plan.Primitives[pid]
					if r.store.imageIsA8(p.AuxID) {
						return false
					}
					if p.AuxID < 64 {
						want := uint8(1)
						if p.Flags&scene.PrimFlagFilterNearest != 0 {
							want = 2
						}
						if prev := seenImgSamp[p.AuxID]; prev != 0 && prev != want {
							return false
						}
						seenImgSamp[p.AuxID] = want
					}
				}
			}
		}
	}
	return true
}

// graphics queue, and presents the swapchain image (when WSI-backed) or waits
// cleanly on the offscreen fence when headless.
func (r *Renderer) Present() error {
	if r == nil || r.destroyed.Load() || r.dev == nil || r.dev.closed.Load() || r.dev.lost.Load() {
		return gpu.ErrDeviceLost
	}
	if r.curCmd == 0 {
		return nil
	}
	cmd := r.curCmd
	r.curCmd = 0
	slot := r.curSlot

	if !r.isOffscreen && r.hasAcquired {
		cmdTransitionImage(r.dev, cmd, &r.barScratch, r.curTargetImg, vkImageAspectColorBit,
			vkImageLayoutColorAttachmentOptimal, vkImageLayoutPresentSrcKHR,
			vkAccessColorAttachmentWriteBit, 0,
			vkPipelineStageColorAttachmentOutputBit, vkPipelineStageBottomOfPipeBit)
		r.wsi.layouts[r.curImgIdx] = vkImageLayoutPresentSrcKHR
	}

	if res := vkCall1NoPtr(r.dev.dp.endCommandBuffer, cmd); res != vkSuccess {
		return r.dev.vkErr("vkEndCommandBuffer", res)
	}

	r.waitStageScratch = vkPipelineStageColorAttachmentOutputBit
	r.siScratch = vkSubmitInfo{
		SType:              vkStructureTypeSubmitInfo,
		CommandBufferCount: 1,
		PCommandBuffers:    &r.cmds[slot],
	}
	if r.hasAcquired {
		r.siScratch.WaitSemaphoreCount = 1
		r.siScratch.PWaitSemaphores = &r.imgAvailSems[slot]
		r.siScratch.PWaitDstStageMask = &r.waitStageScratch
		r.siScratch.SignalSemaphoreCount = 1
		r.siScratch.PSignalSemaphores = &r.wsi.renderDoneSems[r.curImgIdx]
	}

	fence := r.inFlightFences[slot]
	if res := vkCall3(r.dev.dp.resetFences, r.dev.dev, 1, uintptr(unsafe.Pointer(&r.inFlightFences[slot]))); res != vkSuccess {
		return r.dev.vkErr("vkResetFences", res)
	}
	var notifier driver.PresentNotifier
	if !r.isOffscreen && r.hasAcquired {
		if pn, ok := r.host.(driver.PresentNotifier); ok {
			notifier = pn
			notifier.WillPresent()
		}
	}
	r.dev.queueMu.Lock()
	subRes := vkCall4(r.dev.dp.queueSubmit, r.dev.queue, 1, uintptr(unsafe.Pointer(&r.siScratch)), uintptr(fence))
	if subRes == vkSuccess {
		r.slotPending[slot] = true
	}
	var presRes vkResult
	if subRes == vkSuccess && !r.isOffscreen && r.hasAcquired {
		r.piScratch = vkPresentInfoKHR{
			SType:              vkStructureTypePresentInfoKHR,
			WaitSemaphoreCount: 1,
			PWaitSemaphores:    &r.wsi.renderDoneSems[r.curImgIdx],
			SwapchainCount:     1,
			PSwapchains:        &r.wsi.swapchain,
			PImageIndices:      &r.curImgIdx,
		}
		if r.dev.hasIncrementalPresent && !r.curFullDamage && len(r.dirtyRects) > 0 && len(r.dirtyRects) <= len(r.presentRectsScratch) {
			n := len(r.dirtyRects)
			for i := 0; i < n; i++ {
				dr := r.dirtyRects[i]
				r.presentRectsScratch[i] = vkRectLayerKHR{
					Offset: vkOffset2D{X: int32(dr.Min.X), Y: int32(dr.Min.Y)},
					Extent: vkExtent2D{Width: uint32(dr.Dx()), Height: uint32(dr.Dy())},
					Layer:  0,
				}
			}
			r.presentRegionScratch = vkPresentRegionKHR{
				RectangleCount: uint32(n),
				PRectangles:    &r.presentRectsScratch[0],
			}
			r.presentRegionsScratch = vkPresentRegionsKHR{
				SType:          vkStructureTypePresentRegionsKHR,
				SwapchainCount: 1,
				PRegions:       &r.presentRegionScratch,
			}
			r.piScratch.PNext = uintptr(unsafe.Pointer(&r.presentRegionsScratch))
		}
		presRes = vkCall2(r.dev.dp.queuePresentKHR, r.dev.queue, uintptr(unsafe.Pointer(&r.piScratch)))
		runtime.KeepAlive(r)
	}
	r.dev.queueMu.Unlock()
	if notifier != nil {
		notifier.DidPresent(subRes == vkSuccess && presRes >= 0)
	}
	if subRes != vkSuccess {
		return r.dev.vkErr("vkQueueSubmit", subRes)
	}
	if presRes == vkErrorOutOfDateKHR || presRes == vkSuboptimalKHR || r.suboptimal {
		// Defer swapchain rebuild to the start of the next Render so we do not
		// stall waiting for the frame just submitted and can coalesce with Resize.
		r.wsiDirty = true
		if presRes == vkErrorOutOfDateKHR {
			r.wsi.resetSems = true
			return gpu.ErrFrameSkipped
		}
	} else if presRes < 0 {
		r.wsiDirty = true
		r.wsi.resetSems = true
		return r.dev.vkErr("vkQueuePresentKHR", presRes)
	} else if !r.isOffscreen && r.hasAcquired && r.wsi.swapchain != 0 && r.acquireSem != 0 {
		r.acquirer.start(r.wsi.swapchain, r.acquireSem)
	}

	if r.isOffscreen {
		if res := vkCall5(r.dev.dp.waitForFences, r.dev.dev, 1, uintptr(unsafe.Pointer(&r.inFlightFences[slot])), uintptr(vkTrue), ^uintptr(0)); res != vkSuccess {
			return r.dev.vkErr("vkWaitForFences(offscreen)", res)
		}
		r.slotPending[slot] = false
		r.store.gcSlot(slot)
	}
	if r.host != nil && !r.firstSent {
		r.firstSent = true
		r.host.FirstFrame()
	}
	return nil
}

// Readback copies the offscreen RGBA8_UNORM color attachment into dst.
func (r *Renderer) Readback(dst []byte) (stride, width, height int, ok bool) {
	if r == nil || r.destroyed.Load() || r.dev == nil || r.dev.closed.Load() || r.dev.lost.Load() {
		return 0, 0, 0, false
	}
	if !r.isOffscreen || r.offscreenTex.img == 0 || r.width <= 0 || r.height <= 0 {
		return 0, 0, 0, false
	}
	return r.readbackTex(&r.offscreenTex, r.width, r.height, r.colorFmt == vkFormatB8G8R8A8Unorm, false, dst)
}

var (
	_ gpu.OffscreenTargetExporter = (*Renderer)(nil)
	_ gpu.ExportPassReader        = (*Renderer)(nil)
)

func vkTexExportFormat(vkFmt uint32) gpu.TextureFormat {
	if vkFmt == vkFormatB8G8R8A8Unorm {
		return gpu.TexFormatBGRA8Premul
	}
	return gpu.TexFormatRGBA8Premul
}

func (r *Renderer) transitionTexForRead(tex *vkTex) bool {
	if tex == nil || tex.img == 0 {
		return false
	}
	if r.curCmd != 0 {
		if err := r.Present(); err != nil {
			return false
		}
	}
	r.waitAllInFlightFences()
	if tex.layout == vkImageLayoutShaderReadOnlyOptimal {
		return true
	}
	slot := r.curSlot
	fence := r.inFlightFences[slot]
	cmd := r.cmds[slot]
	_ = vkCall3NoPtr(r.dev.dp.resetCommandPool, r.dev.dev, uintptr(r.cmdPools[slot]), 0)
	r.cbBeginScratch = vkCommandBufferBeginInfo{
		SType: vkStructureTypeCommandBufferBeginInfo,
		Flags: vkCommandBufferUsageOneTimeSubmitBit,
	}
	if res := vkCall2(r.dev.dp.beginCommandBuffer, cmd, uintptr(unsafe.Pointer(&r.cbBeginScratch))); res != vkSuccess {
		return false
	}
	var srcStage, srcAcc uint32
	switch tex.layout {
	case vkImageLayoutUndefined:
		srcStage = vkPipelineStageTopOfPipeBit
	case vkImageLayoutColorAttachmentOptimal:
		srcStage = vkPipelineStageColorAttachmentOutputBit
		srcAcc = vkAccessColorAttachmentWriteBit
	case vkImageLayoutTransferSrcOptimal:
		srcStage = vkPipelineStageTransferBit
		srcAcc = vkAccessTransferReadBit
	default:
		srcStage = vkPipelineStageAllCommandsBit
		srcAcc = vkAccessColorAttachmentWriteBit
	}
	cmdTransitionImage(r.dev, cmd, &r.barScratch, tex.img, vkImageAspectColorBit,
		tex.layout, vkImageLayoutShaderReadOnlyOptimal,
		srcAcc, vkAccessShaderReadBit,
		srcStage, vkPipelineStageFragmentShaderBit)
	tex.layout = vkImageLayoutShaderReadOnlyOptimal
	if res := vkCall1NoPtr(r.dev.dp.endCommandBuffer, cmd); res != vkSuccess {
		return false
	}
	if res := vkCall3(r.dev.dp.resetFences, r.dev.dev, 1, uintptr(unsafe.Pointer(&r.inFlightFences[slot]))); res != vkSuccess {
		return false
	}
	r.siScratch = vkSubmitInfo{
		SType:              vkStructureTypeSubmitInfo,
		CommandBufferCount: 1,
		PCommandBuffers:    &r.cmds[slot],
	}
	r.dev.queueMu.Lock()
	subRes := vkCall4(r.dev.dp.queueSubmit, r.dev.queue, 1, uintptr(unsafe.Pointer(&r.siScratch)), uintptr(fence))
	if subRes == vkSuccess {
		r.slotPending[slot] = true
	}
	r.dev.queueMu.Unlock()
	if subRes != vkSuccess {
		return false
	}
	if waitRes := vkCall5(r.dev.dp.waitForFences, r.dev.dev, 1, uintptr(unsafe.Pointer(&r.inFlightFences[slot])), uintptr(vkTrue), ^uintptr(0)); waitRes != vkSuccess {
		return false
	}
	r.slotPending[slot] = false
	return true
}

// ExportOffscreenTexture exports the headless offscreen target VkImage handle.
func (r *Renderer) ExportOffscreenTexture() (gpu.ExternalTextureDesc, bool) {
	if r == nil || r.destroyed.Load() || r.dev == nil || r.dev.closed.Load() || r.dev.lost.Load() {
		return gpu.ExternalTextureDesc{}, false
	}
	if !r.isOffscreen || r.offscreenTex.img == 0 || r.width <= 0 || r.height <= 0 {
		return gpu.ExternalTextureDesc{}, false
	}
	if !r.transitionTexForRead(&r.offscreenTex) {
		return gpu.ExternalTextureDesc{}, false
	}
	return gpu.ExternalTextureDesc{
		Kind:          gpu.ExternalHandleVkImage,
		Width:         r.width,
		Height:        r.height,
		Format:        vkTexExportFormat(r.colorFmt),
		Premultiplied: true,
		BackendHint:   gpu.BackendVulkan,
		Handle:        uintptr(r.offscreenTex.img),
	}, true
}

// ExportPassTexture returns a zero-copy VkImage descriptor for a PassExport target.
func (r *Renderer) ExportPassTexture(exportID uint16) (gpu.ExternalTextureDesc, bool) {
	if r == nil || r.destroyed.Load() || r.dev == nil || r.dev.closed.Load() || r.dev.lost.Load() || exportID == 0 {
		return gpu.ExternalTextureDesc{}, false
	}
	rt := r.exportRTs[exportID]
	if rt == nil || rt.tex.img == 0 || rt.w <= 0 || rt.h <= 0 {
		return gpu.ExternalTextureDesc{}, false
	}
	if !r.transitionTexForRead(&rt.tex) {
		return gpu.ExternalTextureDesc{}, false
	}
	return gpu.ExternalTextureDesc{
		Kind:          gpu.ExternalHandleVkImage,
		Width:         rt.w,
		Height:        rt.h,
		Format:        vkTexExportFormat(r.colorFmt),
		Premultiplied: true,
		BackendHint:   gpu.BackendVulkan,
		Handle:        uintptr(rt.tex.img),
	}, true
}

// ReadbackExportPass reads back a PassExport target as tightly-packed RGBA8 pixels.
func (r *Renderer) ReadbackExportPass(exportID uint16, dst []byte) (stride, width, height int, ok bool) {
	if r == nil || r.destroyed.Load() || r.dev == nil || r.dev.closed.Load() || r.dev.lost.Load() || exportID == 0 {
		return 0, 0, 0, false
	}
	rt := r.exportRTs[exportID]
	if rt == nil || rt.tex.img == 0 || rt.w <= 0 || rt.h <= 0 {
		return 0, 0, 0, false
	}
	return r.readbackTex(&rt.tex, rt.w, rt.h, r.colorFmt == vkFormatB8G8R8A8Unorm, true, dst)
}

func (r *Renderer) readbackTex(tex *vkTex, w, h int, swapRB, restoreShaderReadOnly bool, dst []byte) (stride, width, height int, ok bool) {
	if tex == nil || tex.img == 0 || w <= 0 || h <= 0 {
		return 0, 0, 0, false
	}
	stride = w * 4
	need := stride * h
	if len(dst) < need {
		return stride, w, h, false
	}

	if r.curCmd != 0 {
		if err := r.Present(); err != nil {
			return 0, 0, 0, false
		}
	}

	r.readbackBuf.ensure(r.dev, uint64(need), vkBufferUsageTransferDstBit, vkMemoryPropertyHostCachedBit)
	if r.readbackBuf.buf == 0 || r.readbackBuf.ptr == nil {
		return 0, 0, 0, false
	}

	slot := r.curSlot
	fence := r.inFlightFences[slot]
	if r.slotPending[slot] {
		if vkCall5(r.dev.dp.waitForFences, r.dev.dev, 1, uintptr(unsafe.Pointer(&r.inFlightFences[slot])), uintptr(vkTrue), ^uintptr(0)) != vkSuccess {
			return 0, 0, 0, false
		}
		r.slotPending[slot] = false
		r.store.gcSlot(slot)
	}

	cmd := r.cmds[slot]
	_ = vkCall3NoPtr(r.dev.dp.resetCommandPool, r.dev.dev, uintptr(r.cmdPools[slot]), 0)
	r.cbBeginScratch = vkCommandBufferBeginInfo{
		SType: vkStructureTypeCommandBufferBeginInfo,
		Flags: vkCommandBufferUsageOneTimeSubmitBit,
	}
	vkCall2(r.dev.dp.beginCommandBuffer, cmd, uintptr(unsafe.Pointer(&r.cbBeginScratch)))

	oldLayout := tex.layout
	if oldLayout != vkImageLayoutTransferSrcOptimal {
		var srcStage, srcAcc uint32
		switch oldLayout {
		case vkImageLayoutUndefined:
			srcStage = vkPipelineStageTopOfPipeBit
		case vkImageLayoutColorAttachmentOptimal:
			srcStage = vkPipelineStageColorAttachmentOutputBit
			srcAcc = vkAccessColorAttachmentWriteBit
		case vkImageLayoutShaderReadOnlyOptimal:
			srcStage = vkPipelineStageFragmentShaderBit
			srcAcc = vkAccessShaderReadBit
		default:
			srcStage = vkPipelineStageAllCommandsBit
			srcAcc = vkAccessColorAttachmentWriteBit
		}
		cmdTransitionImage(r.dev, cmd, &r.barScratch, tex.img, vkImageAspectColorBit,
			oldLayout, vkImageLayoutTransferSrcOptimal,
			srcAcc, vkAccessTransferReadBit,
			srcStage, vkPipelineStageTransferBit)
		tex.layout = vkImageLayoutTransferSrcOptimal
	}

	r.regScratch = vkBufferImageCopy{
		BufferRowLength:   uint32(w),
		BufferImageHeight: uint32(h),
		ImageSubresource: vkImageSubresourceLayers{
			AspectMask: vkImageAspectColorBit,
			LayerCount: 1,
		},
		ImageExtent: vkExtent3D{Width: uint32(w), Height: uint32(h), Depth: 1},
	}
	vkCall6(r.dev.dp.cmdCopyImageToBuffer, cmd,
		uintptr(tex.img), uintptr(vkImageLayoutTransferSrcOptimal),
		uintptr(r.readbackBuf.buf), 1, uintptr(unsafe.Pointer(&r.regScratch)))

	if restoreShaderReadOnly {
		cmdTransitionImage(r.dev, cmd, &r.barScratch, tex.img, vkImageAspectColorBit,
			vkImageLayoutTransferSrcOptimal, vkImageLayoutShaderReadOnlyOptimal,
			vkAccessTransferReadBit, vkAccessShaderReadBit,
			vkPipelineStageTransferBit, vkPipelineStageFragmentShaderBit)
		tex.layout = vkImageLayoutShaderReadOnlyOptimal
	}

	vkCall1NoPtr(r.dev.dp.endCommandBuffer, cmd)

	if vkCall3(r.dev.dp.resetFences, r.dev.dev, 1, uintptr(unsafe.Pointer(&r.inFlightFences[slot]))) != vkSuccess {
		return 0, 0, 0, false
	}
	r.siScratch = vkSubmitInfo{
		SType:              vkStructureTypeSubmitInfo,
		CommandBufferCount: 1,
		PCommandBuffers:    &r.cmds[slot],
	}
	r.dev.queueMu.Lock()
	subRes := vkCall4(r.dev.dp.queueSubmit, r.dev.queue, 1, uintptr(unsafe.Pointer(&r.siScratch)), uintptr(fence))
	if subRes == vkSuccess {
		r.slotPending[slot] = true
	}
	r.dev.queueMu.Unlock()
	if subRes != vkSuccess {
		_ = r.dev.vkErr("vkQueueSubmit(readback)", subRes)
		return 0, 0, 0, false
	}
	if waitRes := vkCall5(r.dev.dp.waitForFences, r.dev.dev, 1, uintptr(unsafe.Pointer(&r.inFlightFences[slot])), uintptr(vkTrue), ^uintptr(0)); waitRes != vkSuccess {
		_ = r.dev.vkErr("vkWaitForFences(readback)", waitRes)
		return 0, 0, 0, false
	}
	r.slotPending[slot] = false
	r.store.gcSlot(slot)

	src := unsafe.Slice((*byte)(r.readbackBuf.ptr), need)
	copy(dst[:need], src)
	if swapRB {
		for off := 0; off+3 < need; off += 4 {
			dst[off], dst[off+2] = dst[off+2], dst[off]
		}
	}
	return stride, w, h, true
}

func (r *Renderer) clearDirtyColorRects(cmd vkCommandBuffer) {
	r.clearAttScratch = vkClearAttachment{
		AspectMask:      vkImageAspectColorBit,
		ColorAttachment: 0,
	}
	for off := 0; off < len(r.dirtyRects); off += len(r.clearRectsScratch) {
		n := min(len(r.dirtyRects)-off, len(r.clearRectsScratch))
		for i := 0; i < n; i++ {
			dr := r.dirtyRects[off+i]
			r.clearRectsScratch[i] = vkClearRect{
				Rect: vkRect2D{
					Offset: vkOffset2D{X: int32(dr.Min.X), Y: int32(dr.Min.Y)},
					Extent: vkExtent2D{Width: uint32(dr.Dx()), Height: uint32(dr.Dy())},
				},
				LayerCount: 1,
			}
		}
		vkCall5(r.dev.dp.cmdClearAttachments, cmd,
			1, uintptr(unsafe.Pointer(&r.clearAttScratch)),
			uintptr(n), uintptr(unsafe.Pointer(&r.clearRectsScratch[0])))
	}
}

func (r *Renderer) clearStencilAttachment(cmd vkCommandBuffer, area image.Rectangle) {
	if area.Empty() {
		return
	}
	r.clearAttScratch = vkClearAttachment{
		AspectMask: vkImageAspectStencilBit,
	}
	r.clearRectsScratch[0] = vkClearRect{
		Rect: vkRect2D{
			Offset: vkOffset2D{X: int32(area.Min.X), Y: int32(area.Min.Y)},
			Extent: vkExtent2D{Width: uint32(area.Dx()), Height: uint32(area.Dy())},
		},
		LayerCount: 1,
	}
	vkCall5(r.dev.dp.cmdClearAttachments, cmd,
		1, uintptr(unsafe.Pointer(&r.clearAttScratch)),
		1, uintptr(unsafe.Pointer(&r.clearRectsScratch[0])))
}

func (r *Renderer) beginDynamicRenderingArea(cmd vkCommandBuffer, colorVW, depthVW, stencilVW vkImageView, w, h int, colorLoad, stencilLoad uint32) {
	r.beginDynamicRenderingRect(cmd, colorVW, depthVW, stencilVW, w, h, image.Rect(0, 0, w, h), colorLoad, stencilLoad)
}

func (r *Renderer) beginDynamicRenderingRect(cmd vkCommandBuffer, colorVW, depthVW, stencilVW vkImageView, w, h int, renderArea image.Rectangle, colorLoad, stencilLoad uint32) {
	r.curRenderArea = renderArea
	r.colorAttScratch = vkRenderingAttachmentInfo{
		SType:       vkStructureTypeRenderingAttachmentInfo,
		ImageView:   colorVW,
		ImageLayout: vkImageLayoutColorAttachmentOptimal,
		LoadOp:      colorLoad,
		StoreOp:     vkAttachmentStoreOpStore,
	}
	var pDepth *vkRenderingAttachmentInfo
	if depthVW != 0 {
		r.depthAttScratch = vkRenderingAttachmentInfo{
			SType:       vkStructureTypeRenderingAttachmentInfo,
			ImageView:   depthVW,
			ImageLayout: vkImageLayoutDepthStencilAttachmentOptimal,
			LoadOp:      vkAttachmentLoadOpClear,
			StoreOp:     vkAttachmentStoreOpDontCare,
		}
		*(*vkClearDepthStencilValue)(unsafe.Pointer(&r.depthAttScratch.ClearValue[0])) = vkClearDepthStencilValue{Depth: 1.0}
		pDepth = &r.depthAttScratch
	}
	var pStencil *vkRenderingAttachmentInfo
	if stencilVW != 0 {
		r.stencilAttScratch = vkRenderingAttachmentInfo{
			SType:       vkStructureTypeRenderingAttachmentInfo,
			ImageView:   stencilVW,
			ImageLayout: vkImageLayoutDepthStencilAttachmentOptimal,
			LoadOp:      stencilLoad,
			StoreOp:     vkAttachmentStoreOpDontCare,
		}
		pStencil = &r.stencilAttScratch
	}
	r.riScratch = vkRenderingInfo{
		SType: vkStructureTypeRenderingInfo,
		RenderArea: vkRect2D{
			Offset: vkOffset2D{X: int32(renderArea.Min.X), Y: int32(renderArea.Min.Y)},
			Extent: vkExtent2D{Width: uint32(renderArea.Dx()), Height: uint32(renderArea.Dy())},
		},
		LayerCount:           1,
		ColorAttachmentCount: 1,
		PColorAttachments:    &r.colorAttScratch,
		PDepthAttachment:     pDepth,
		PStencilAttachment:   pStencil,
	}
	vkCall2(r.dev.dp.cmdBeginRendering, cmd, uintptr(unsafe.Pointer(&r.riScratch)))
	r.vpScratch = vkViewport{
		X:        0,
		Y:        0,
		Width:    float32(w),
		Height:   float32(h),
		MinDepth: 0,
		MaxDepth: 1,
	}
	vkCall4(r.dev.dp.cmdSetViewport, cmd, 0, 1, uintptr(unsafe.Pointer(&r.vpScratch)))
}

func (r *Renderer) resolveClipMaskDS(hasShapeAtlas bool, layer *scene.LayerGPU, clips []scene.ClipNodeGPU) (vkDescriptorSet, uint32) {
	if hasShapeAtlas {
		if page, ok := gpu.ResolveClipMaskPage(*layer, clips); ok {
			if ds := r.store.atlasDescriptor(scene.AtlasShape, atlas.PageID(page)); ds != 0 {
				return ds, 1
			}
		}
	}
	return r.store.whiteTex.descSet, 0
}
