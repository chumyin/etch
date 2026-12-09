//go:build (linux || darwin) && !android && (amd64 || arm64)

package vulkan

import (
	"math"
	"time"
	"unsafe"

	"github.com/ekesti/etch/gfx/geom"
	"github.com/ekesti/etch/gfx/gpu"
	"github.com/ekesti/etch/gfx/scene"
)

func (r *Renderer) acquireRenderTarget(seq uint64) (*vkTex, error) {
	r.curAcquireSem, r.curWaitSem, r.curWaitVal = 0, 0, 0
	if r.isOffscreen {
		if r.offscreenTex.img == 0 {
			return nil, gpu.ErrFrameSkipped
		}
		return &r.offscreenTex, nil
	}
	r.swap.reclaimRetired(r.dev, r.completedTimeline(r.timelineSem), false)
	imgIdx, acqRes, ok := r.acquirer.take(r.swap.swapchain)
	acqSem := r.acqSems[r.nextAcqSem]
	if !ok {
		r.nextAcqSem = (r.nextAcqSem + 1) % len(r.acqSems)
		imgIdx, acqRes = r.acquirer.acquire(r.swap.swapchain, acqSem, ^uint64(0))
	} else {
		acqSem = r.acqSems[(r.nextAcqSem+len(r.acqSems)-1)%len(r.acqSems)]
	}
	if acqRes == vkSuccess || acqRes == vkSuboptimalKHR {
		r.curAcquireSem = acqSem
	}
	if acqRes == vkErrorOutOfDateKHR || acqRes == vkErrorSurfaceLostKHR {
		_ = r.rebuildSwapchain(uint32(r.width), uint32(r.height))
		return nil, gpu.ErrFrameSkipped
	}
	if acqRes < 0 || int(imgIdx) >= len(r.swap.images) {
		return nil, gpu.ErrFrameSkipped
	}
	r.curImgIdx, r.swap.lastFrames[imgIdx] = imgIdx, seq
	r.activeTex = &vkTex{img: r.swap.images[imgIdx], view: r.swap.views[imgIdx], w: r.width, h: r.height, fmt: r.colorFmt, layout: r.swap.layouts[imgIdx], unowned: true}
	return r.activeTex, nil
}

func (r *Renderer) Render(sc *scene.GPUScene, plan *gpu.RDGPlan, res gpu.Resources) (gpu.FrameStats, error) {
	var stats gpu.FrameStats
	if r == nil || r.dev == nil || r.dev.closed.Load() || r.dev.lost.Load() || sc == nil || plan == nil {
		return stats, nil
	}
	if r.activeSlot != nil {
		_ = r.Present()
	}
	slot := &r.slots[r.curSlot]
	if slot.submitVal > 0 {
		r.waitTimeline(r.timelineSem, slot.submitVal)
		slot.submitVal = 0
	}
	res.Textures.AdvanceFrame()
	res.Materials.AdvanceFrame()
	seq := r.frameSeq.Add(1)
	mainTex, err := r.acquireRenderTarget(seq)
	if err != nil {
		return stats, err
	}
	tStart := time.Now()
	slot.ensureAllStatic(r.dev)
	vkCall3NoPtr(r.dev.dp.resetCommandPool, r.dev.dev, uintptr(slot.cmdPool), 0)
	r.sc.cbi = vkCommandBufferBeginInfo{vkStructureTypeCommandBufferBeginInfo, 0, vkCommandBufferUsageOneTimeSubmitBit}
	if err := r.dev.vkErr("vkBeginCommandBuffer", vkCall2(r.dev.dp.beginCommandBuffer, slot.cmd, uintptr(unsafe.Pointer(&r.sc.cbi)))); err != nil {
		return stats, err
	}
	r.activeSlot, r.activeDS = slot, &r.dsSlots[r.curSlot]
	r.layerDSIdx, r.blurDSIdx, r.customDSIdx, r.texDSIdx, r.layerStackN, r.nextTexIdx, r.nextMetaIdx, r.backdropCount = 0, 0, 0, 0, 0, 0, 8, 0
	r.hasCustomItems, r.mainOpened, r.scratchCleared = false, false, false
	r.store.beginFrame(slot.cmd, r.curSlot)
	whiteTex, zeroTex := r.store.ensureFallbacks()
	if res.MaskAtlas != nil || res.ShapeAtlas != nil || res.ColorAtlas != nil {
		ss := r.atlasSync.Sync(res, r.store)
		stats.UploadedBytes, stats.StagedCopies = stats.UploadedBytes+ss.UploadedBytes, stats.StagedCopies+ss.PartialRects+ss.FullPages
	}
	r.store.sweepEvicted(res.Images, res.Textures)
	baseScale := max(r.scale, 1)
	scale, vpW, vpH := posOr(sc.Scale, baseScale), posOr(sc.LayoutWidth, float32(r.width)/baseScale), posOr(sc.LayoutHeight, float32(r.height)/baseScale)
	if slot.texSlotMap.ptr != nil && len(r.texSlotClear) > 0 {
		sm := unsafe.Slice((*uint16)(slot.texSlotMap.ptr), 65536)
		for _, k := range r.texSlotClear {
			sm[k] = 0
		}
		r.texSlotClear = r.texSlotClear[:0]
	}
	clear(r.boundTexs[:])
	r.resolveSceneTextures(sc, res, seq, slot)
	r.uploadScenePools(sc, slot, seq, &stats)
	useCPU := plan.CullMode == scene.CullCPU || r.hasCustomItems
	nItems, nSpans, dirtyCount := uint32(len(sc.Items)), uint32(len(sc.Spans)), uint32(len(sc.DirtyRects))
	r.prepareSpansAndCull(sc, useCPU, slot, nItems, nSpans, vpW, vpH, &stats)
	r.store.endUploads()
	if slot.stageOff > 0 {
		cmdMemBarrier2With(&r.sc.memBar, &r.sc.dep, r.dev, slot.cmd, vkPipelineStage2AllTransferBit, vkAccess2TransferWriteBit, vkPipelineStage2ComputeShaderBit|vkPipelineStage2VertexShaderBit|vkPipelineStage2FragmentShaderBit, vkAccess2ShaderStorageReadBit)
	}
	if slot.sceneDirty {
		r.updateSceneDescriptorSet(slot)
		slot.sceneDirty = false
	}
	psos, err := r.dev.ensurePSOSet(r.colorFmt)
	if err != nil {
		return stats, err
	}
	curTexDS := r.updateSceneTexDescriptorSet(whiteTex, zeroTex)
	clear(r.targetPerGroup[:])
	for i := range plan.Passes {
		if p := &plan.Passes[i]; p.Kind == gpu.RDGPassScratchGroup && p.UseScissoredPerGroup && p.TargetIdx >= 0 && int(p.TargetIdx) < len(r.targetPerGroup) {
			r.targetPerGroup[p.TargetIdx] = true
		}
	}
	partialDirty := dirtyCount > 0 && r.BufferAge() > 0 && !r.needFullFrame && len(sc.LayerOps) == 0
	baseU := frameUniformsGPU{ItemCount: nItems, SpanCount: nSpans, VPW: vpW, VPH: vpH, Scale: scale, DirtyRectCount: dirtyCount, TargetW: vpW, TargetH: vpH, ChunkCount: uint32(len(r.chunksHost))}
	for i := 0; i < len(plan.Passes); i++ {
		p := &plan.Passes[i]
		hasTgt := p.TargetIdx >= 0 && int(p.TargetIdx) < len(plan.Targets)
		switch p.Kind {
		case gpu.RDGPassScatterPatch:
			if nPat := uint32(len(sc.Patches)); nPat > 0 {
				u := baseU
				u.PatchCount = nPat
				r.dispatchCull(slot, curTexDS, r.dev.psoScatterPatch, (nPat+63)/64, u, vkPipelineStage2ComputeShaderBit|vkPipelineStage2VertexShaderBit|vkPipelineStage2FragmentShaderBit, vkAccess2ShaderStorageReadBit)
			}
		case gpu.RDGPassGPUCull:
			if !useCPU && nItems > 0 {
				gx := max(baseU.ChunkCount, 1)
				r.dispatchCull(slot, curTexDS, r.dev.psoCull, gx, baseU, vkPipelineStage2ComputeShaderBit, vkAccess2ShaderStorageReadBit)
				r.dispatchCull(slot, curTexDS, r.dev.psoCullSpans, 1, baseU, vkPipelineStage2ComputeShaderBit, vkAccess2ShaderStorageReadBit)
				r.dispatchCull(slot, curTexDS, r.dev.psoCullScatter, gx, baseU, vkPipelineStage2DrawIndirectBit|vkPipelineStage2VertexShaderBit, vkAccess2IndirectCommandReadBit|vkAccess2ShaderStorageReadBit)
			}
		case gpu.RDGPassComputeROIBlur:
			r.openMainTarget(mainTex, sc, partialDirty, &stats, true)
			r.transitionTex(mainTex, vkImageLayoutShaderReadOnlyOptimal, vkPipelineStage2ComputeShaderBit, vkAccess2ShaderSampledReadBit)
			for ; i < len(plan.Passes) && plan.Passes[i].Kind == gpu.RDGPassComputeROIBlur; i++ {
				if bp := &plan.Passes[i]; bp.TargetIdx >= 0 && int(bp.TargetIdx) < len(plan.Targets) && plan.Targets[bp.TargetIdx].Width > 0 && plan.Targets[bp.TargetIdx].Height > 0 {
					r.encodeROIBlur(mainTex, slot, plan.Targets[bp.TargetIdx], bp, scale)
					stats.BlurPasses++
				}
			}
			i--
			curTexDS = r.updateSceneTexDescriptorSet(whiteTex, zeroTex)
		case gpu.RDGPassExport:
			if hasTgt && plan.Targets[p.TargetIdx].ExportID != 0 && plan.Targets[p.TargetIdx].Width > 0 && plan.Targets[p.TargetIdx].Height > 0 {
				r.encodeExportPass(mainTex, p, plan.Targets[p.TargetIdx], sc, slot, psos, curTexDS, baseU, useCPU, partialDirty, &stats, res)
			}
		case gpu.RDGPassScratchGroup:
			r.encodeScratchGroupPop(mainTex, p, sc, plan, psos, scale, &stats)
		case gpu.RDGPassMainRender:
			if hasTgt {
				r.pushLayerTarget(p.TargetIdx, p.CopyROI)
				if r.targetPerGroup[p.TargetIdx] {
					td := plan.Targets[p.TargetIdx]
					if rt := r.ensureMapTex(r.perGroupRTs, p.TargetIdx, int(max(td.Width, 1)), int(max(td.Height, 1)), r.colorFmt, vkImageUsageColorAttachmentBit|vkImageUsageSampledBit|vkImageUsageTransferSrcBit|vkImageUsageTransferDstBit); rt.img != 0 {
						r.renderTargetPass(rt, sc, useCPU, p, slot, psos.unifiedNoDepth, curTexDS, baseU, float32(p.CopyROI.X), float32(p.CopyROI.Y), float32(rt.w)/scale, float32(rt.h)/scale, &stats, res)
					}
				} else {
					i = r.renderScratchBatch(plan, i, sc, useCPU, slot, psos, curTexDS, baseU, scale, &stats, res)
				}
				continue
			}
			r.openMainTarget(mainTex, sc, partialDirty, &stats, false)
			u := baseU
			u.BackdropCount = r.backdropCount
			r.encodeSpanRange(sc, useCPU, p, slot, psos.unified, psos.earlyZ, curTexDS, u, true, &stats, res)
			vkCall1(r.dev.dp.cmdEndRendering, slot.cmd)
		}
	}
	r.openMainTarget(mainTex, sc, partialDirty, &stats, true)
	if r.isOffscreen {
		r.transitionTex(mainTex, vkImageLayoutShaderReadOnlyOptimal, vkPipelineStage2FragmentShaderBit, vkAccess2ShaderSampledReadBit)
	} else {
		r.transitionTex(mainTex, vkImageLayoutPresentSrcKHR, vkPipelineStage2BottomOfPipeBit, vkAccess2None)
		r.swap.layouts[r.curImgIdx] = mainTex.layout
	}
	if err := r.dev.vkErr("vkEndCommandBuffer", vkCall1(r.dev.dp.endCommandBuffer, slot.cmd)); err != nil {
		return stats, err
	}
	r.offscreenRendered, r.needFullFrame = r.offscreenRendered || r.isOffscreen, false
	stats.EncodeNS = time.Since(tStart).Nanoseconds()
	r.lastCPUEncodeUS = float64(stats.EncodeNS) / 1000.0
	return stats, nil
}

func (r *Renderer) Present() error {
	if r == nil || r.activeSlot == nil {
		return nil
	}
	slot := r.activeSlot
	r.activeSlot, slot.submitVal = nil, r.timelineVal.Add(1)
	waitN, sigN := uint32(0), uint32(1)
	if r.curAcquireSem != 0 {
		r.waitSemInfos[waitN], waitN = vkSemaphoreSubmitInfo{vkStructureTypeSemaphoreSubmitInfo, 0, r.curAcquireSem, 0, vkPipelineStage2ColorAttOutputBit}, waitN+1
	}
	if r.curWaitSem != 0 && r.curWaitVal > 0 {
		r.waitSemInfos[waitN], waitN = vkSemaphoreSubmitInfo{vkStructureTypeSemaphoreSubmitInfo, 0, r.curWaitSem, r.curWaitVal, vkPipelineStage2FragmentShaderBit}, waitN+1
	}
	r.sigSemInfos[0] = vkSemaphoreSubmitInfo{vkStructureTypeSemaphoreSubmitInfo, 0, r.timelineSem, slot.submitVal, vkPipelineStage2AllCommandsBit}
	if !r.isOffscreen && int(r.curImgIdx) < len(r.swap.renderDoneSems) {
		r.sigSemInfos[sigN], sigN = vkSemaphoreSubmitInfo{vkStructureTypeSemaphoreSubmitInfo, 0, r.swap.renderDoneSems[r.curImgIdx], 0, vkPipelineStage2AllCommandsBit}, sigN+1
	}
	if r.exportDirty && r.exportSem != 0 {
		ev := r.exportVal.Load()
		r.sigSemInfos[sigN], sigN = vkSemaphoreSubmitInfo{vkStructureTypeSemaphoreSubmitInfo, 0, r.exportSem, ev, vkPipelineStage2AllCommandsBit}, sigN+1
		r.exportDirty = false
	}
	r.sc.cbInfo = vkCommandBufferSubmitInfo{vkStructureTypeCommandBufferSubmitInfo, 0, uint64(slot.cmd)}
	r.sc.sub = vkSubmitInfo2{vkStructureTypeSubmitInfo2, 0, u64(0, waitN), uint64(uintptr(unsafe.Pointer(&r.waitSemInfos[0]))), 1, uint64(uintptr(unsafe.Pointer(&r.sc.cbInfo))), uint64(sigN), uint64(uintptr(unsafe.Pointer(&r.sigSemInfos[0])))}
	r.dev.queueMu.Lock()
	res := vkCall4(r.dev.dp.queueSubmit2, r.dev.queue, 1, uintptr(unsafe.Pointer(&r.sc.sub)), 0)
	var presRes vkResult
	if res == vkSuccess && !r.isOffscreen && r.swap.swapchain != 0 {
		r.sc.pi = vkPresentInfoKHR{vkStructureTypePresentInfoKHR, 0, 1, uint64(uintptr(unsafe.Pointer(&r.swap.renderDoneSems[r.curImgIdx]))), 1, uint64(uintptr(unsafe.Pointer(&r.swap.swapchain))), uint64(uintptr(unsafe.Pointer(&r.curImgIdx)))}
		presRes = vkCall2(r.dev.dp.queuePresentKHR, r.dev.queue, uintptr(unsafe.Pointer(&r.sc.pi)))
	}
	r.dev.queueMu.Unlock()
	if presRes == vkErrorOutOfDateKHR || presRes == vkSuboptimalKHR {
		_ = r.rebuildSwapchain(uint32(r.width), uint32(r.height))
	} else if presRes < 0 {
		return r.dev.vkErr("vkQueuePresentKHR", presRes)
	}
	if res != vkSuccess {
		return r.dev.vkErr("vkQueueSubmit2", res)
	}
	r.curSlot = (r.curSlot + 1) % maxInFlight
	if !r.isOffscreen && r.swap.swapchain != 0 {
		nowNS := time.Now().UnixNano()
		if r.motionActive || (r.lastPresentNS != 0 && nowNS-r.lastPresentNS <= int64(250*time.Millisecond)) {
			acqSem := r.acqSems[r.nextAcqSem]
			r.nextAcqSem = (r.nextAcqSem + 1) % len(r.acqSems)
			r.acquirer.start(r.swap.swapchain, acqSem)
		}
		r.lastPresentNS = nowNS
	}
	if r.host != nil && !r.firstSent {
		r.firstSent = true
		r.host.FirstFrame()
	}
	return nil
}

var layoutSync = [8][2]vkFlags64{
	vkImageLayoutUndefined:              {vkPipelineStage2TopOfPipeBit, vkAccess2None},
	vkImageLayoutGeneral:                {vkPipelineStage2ComputeShaderBit, vkAccess2ShaderStorageWriteBit},
	vkImageLayoutColorAttachmentOptimal: {vkPipelineStage2ColorAttOutputBit, vkAccess2ColorAttachmentWriteBit},
	vkImageLayoutShaderReadOnlyOptimal:  {vkPipelineStage2FragmentShaderBit, vkAccess2ShaderSampledReadBit},
	vkImageLayoutTransferSrcOptimal:     {vkPipelineStage2AllTransferBit, vkAccess2TransferReadBit},
	vkImageLayoutTransferDstOptimal:     {vkPipelineStage2AllTransferBit, vkAccess2TransferWriteBit},
}

func (r *Renderer) transitionTex(t *vkTex, newLayout uint32, dstStage, dstAccess vkFlags64) {
	if t == nil || t.img == 0 || t.layout == newLayout {
		return
	}
	src := [2]vkFlags64{vkPipelineStage2BottomOfPipeBit, vkAccess2None}
	if int(t.layout) < len(layoutSync) && layoutSync[t.layout][0] != 0 {
		src = layoutSync[t.layout]
	}
	cmdImageBarrier2With(&r.sc.imgBar, &r.sc.dep, r.dev, r.activeSlot.cmd, t.img, vkImageAspectColorBit, t.layout, newLayout, src[0], src[1], dstStage, dstAccess)
	t.layout = newLayout
}

func (r *Renderer) copyTexRect(src, dst *vkTex, sx, sy, w, h int32) {
	r.transitionTex(src, vkImageLayoutTransferSrcOptimal, vkPipelineStage2AllTransferBit, vkAccess2TransferReadBit)
	r.transitionTex(dst, vkImageLayoutTransferDstOptimal, vkPipelineStage2AllTransferBit, vkAccess2TransferWriteBit)
	r.sc.ic = vkImageCopy{vkImageSubresourceLayers{vkImageAspectColorBit, 0, 0, 1}, vkOffset3D{sx, sy, 0}, vkImageSubresourceLayers{vkImageAspectColorBit, 0, 0, 1}, vkOffset3D{}, vkExtent3D{uint32(w), uint32(h), 1}}
	vkCall7(r.dev.dp.cmdCopyImage, r.activeSlot.cmd, uintptr(src.img), vkImageLayoutTransferSrcOptimal, uintptr(dst.img), vkImageLayoutTransferDstOptimal, 1, uintptr(unsafe.Pointer(&r.sc.ic)))
}

func (r *Renderer) setScissor(cmd vkCommandBuffer, x, y int32, w, h uint32) {
	r.sc.scRect = vkRect2D{vkOffset2D{x, y}, vkExtent2D{w, h}}
	vkCall4(r.dev.dp.cmdSetScissor, cmd, 0, 1, uintptr(unsafe.Pointer(&r.sc.scRect)))
}

func (r *Renderer) openDynamicRender(t, depth *vkTex, loadOp uint32, cc [4]float32, w, h int) {
	cmd := r.activeSlot.cmd
	r.transitionTex(t, vkImageLayoutColorAttachmentOptimal, vkPipelineStage2ColorAttOutputBit, vkAccess2ColorAttachmentReadBit|vkAccess2ColorAttachmentWriteBit)
	r.sc.cAtt = vkRenderingAttachmentInfo{vkStructureTypeRenderingAttachmentInfo, 0, t.view, vkImageLayoutColorAttachmentOptimal, 0, u64(0, loadOp), vkAttachmentStoreOpStore}
	*(*[4]float32)(unsafe.Add(unsafe.Pointer(&r.sc.cAtt), 52)) = cc
	r.sc.ri = vkRenderingInfo{SType: vkStructureTypeRenderingInfo, RenderArea: vkRect2D{Extent: vkExtent2D{uint32(w), uint32(h)}}, LayerCount: 1, ColorAttachmentCount: 1, PColorAttachments: &r.sc.cAtt}
	if depth != nil && depth.img != 0 {
		cmdImageBarrier2With(&r.sc.imgBar, &r.sc.dep, r.dev, cmd, depth.img, vkImageAspectDepthBit, depth.layout, vkImageLayoutDepthStencilAttachmentOptimal,
			vkPipelineStage2EarlyFragmentTestsBit|vkPipelineStage2LateFragmentTestsBit, vkAccess2DepthStencilAttWriteBit, vkPipelineStage2EarlyFragmentTestsBit|vkPipelineStage2LateFragmentTestsBit, vkAccess2DepthStencilAttReadBit|vkAccess2DepthStencilAttWriteBit)
		depth.layout = vkImageLayoutDepthStencilAttachmentOptimal
		r.sc.dAtt = vkRenderingAttachmentInfo{vkStructureTypeRenderingAttachmentInfo, 0, depth.view, vkImageLayoutDepthStencilAttachmentOptimal, 0, u64(0, vkAttachmentLoadOpClear), vkAttachmentStoreOpDontCare | (uint64(math.Float32bits(1)) << 32)}
		r.sc.ri.PDepthAttachment = &r.sc.dAtt
	}
	vkCall2(r.dev.dp.cmdBeginRendering, cmd, uintptr(unsafe.Pointer(&r.sc.ri)))
	r.sc.vp = vkViewport{Width: float32(w), Height: float32(h), MaxDepth: 1.0}
	vkCall4(r.dev.dp.cmdSetViewport, cmd, 0, 1, uintptr(unsafe.Pointer(&r.sc.vp)))
	r.setScissor(cmd, 0, 0, uint32(w), uint32(h))
}

func (r *Renderer) openMainTarget(mainTex *vkTex, sc *scene.GPUScene, partialDirty bool, stats *gpu.FrameStats, endImmediately bool) {
	if endImmediately && r.mainOpened {
		return
	}
	if r.depthTex.img == 0 || r.depthTex.w != r.width || r.depthTex.h != r.height {
		r.dev.destroyTexture(&r.depthTex)
		r.depthTex, _ = r.dev.createTexture2D(uint32(r.width), uint32(r.height), vkFormatD32Sfloat, vkImageUsageDepthStencilAttachmentBit, vkComponentMapping{})
	}
	loadOp, firstOpen := uint32(vkAttachmentLoadOpLoad), !r.mainOpened
	if r.mainOpened = true; firstOpen && !partialDirty {
		loadOp = vkAttachmentLoadOpClear
	}
	r.openDynamicRender(mainTex, &r.depthTex, loadOp, sc.ClearColor, r.width, r.height)
	if firstOpen && partialDirty {
		r.clearRects = r.clearRects[:0]
		for _, dr := range sc.DirtyRects {
			x0, y0 := max(int32(math.Floor(dr.X*float64(r.scale))), 0), max(int32(math.Floor(dr.Y*float64(r.scale))), 0)
			if x1, y1 := min(int32(math.Ceil((dr.X+dr.W)*float64(r.scale))), int32(r.width)), min(int32(math.Ceil((dr.Y+dr.H)*float64(r.scale))), int32(r.height)); x1 > x0 && y1 > y0 {
				r.clearRects = append(r.clearRects, vkClearRect{vkRect2D{vkOffset2D{x0, y0}, vkExtent2D{uint32(x1 - x0), uint32(y1 - y0)}}, 0, 1})
			}
		}
		if len(r.clearRects) > 0 {
			r.sc.clrAtt = vkClearAttachment{AspectMask: vkImageAspectColorBit}
			*(*[4]float32)(unsafe.Pointer(&r.sc.clrAtt.ClearValue[0])) = sc.ClearColor
			vkCall5(r.dev.dp.cmdClearAttachments, r.activeSlot.cmd, 1, uintptr(unsafe.Pointer(&r.sc.clrAtt)), uintptr(len(r.clearRects)), uintptr(unsafe.Pointer(&r.clearRects[0])))
			stats.Draws++
		}
	}
	if endImmediately {
		vkCall1(r.dev.dp.cmdEndRendering, r.activeSlot.cmd)
	}
}

func (r *Renderer) renderTargetPass(t *vkTex, sc *scene.GPUScene, useCPU bool, p *gpu.RDGPass, slot *frameSlot, pso vkPipeline, texDS vkDescriptorSet, u frameUniformsGPU, ox, oy, tw, th float32, stats *gpu.FrameStats, res gpu.Resources) {
	u.OriginX, u.OriginY, u.TargetW, u.TargetH, u.BackdropCount = ox, oy, tw, th, r.backdropCount
	r.openDynamicRender(t, nil, vkAttachmentLoadOpClear, [4]float32{}, t.w, t.h)
	r.encodeSpanRange(sc, useCPU, p, slot, pso, 0, texDS, u, false, stats, res)
	vkCall1(r.dev.dp.cmdEndRendering, slot.cmd)
}

func (r *Renderer) renderScratchBatch(plan *gpu.RDGPlan, start int, sc *scene.GPUScene, useCPU bool, slot *frameSlot, psos *corePSOs, texDS vkDescriptorSet, u frameUniformsGPU, scale float32, stats *gpu.FrameStats, res gpu.Resources) int {
	end, maxW, maxH := start, 64, 64
	for i, td := range plan.Targets {
		if (i >= len(r.targetPerGroup) || !r.targetPerGroup[i]) && td.ExportID == 0 && (td.TempSlotRect.W > 0 || td.TempSlotRect.H > 0) {
			sr := td.TempSlotRect
			maxW, maxH = max(maxW, int(math.Ceil(sr.X+sr.W))), max(maxH, int(math.Ceil(sr.Y+sr.H)))
		}
	}
	maxW, maxH = (maxW+63)&^63, (maxH+63)&^63
	for ; end < len(plan.Passes); end++ {
		if p := &plan.Passes[end]; p.Kind != gpu.RDGPassMainRender || p.TargetIdx < 0 || int(p.TargetIdx) >= len(plan.Targets) || r.targetPerGroup[p.TargetIdx] {
			break
		}
	}
	sTex := r.ensureTransientTex(&r.scratchTex, maxW, maxH, r.colorFmt, vkImageUsageColorAttachmentBit|vkImageUsageSampledBit|vkImageUsageTransferSrcBit|vkImageUsageTransferDstBit)
	loadOp := uint32(vkAttachmentLoadOpLoad)
	if !r.scratchCleared {
		loadOp, r.scratchCleared = vkAttachmentLoadOpClear, true
	}
	r.openDynamicRender(sTex, nil, loadOp, [4]float32{}, sTex.w, sTex.h)
	u.TargetW, u.TargetH, u.BackdropCount = float32(sTex.w)/scale, float32(sTex.h)/scale, r.backdropCount
	for idx := start; idx < end; idx++ {
		p, sr := &plan.Passes[idx], plan.Targets[plan.Passes[idx].TargetIdx].TempSlotRect
		if sr.W > 0 && sr.H > 0 {
			x0, y0 := max(int32(math.Floor(sr.X)), 0), max(int32(math.Floor(sr.Y)), 0)
			if x1, y1 := min(int32(math.Ceil(sr.X+sr.W)), int32(sTex.w)), min(int32(math.Ceil(sr.Y+sr.H)), int32(sTex.h)); x1 > x0 && y1 > y0 {
				r.setScissor(slot.cmd, x0, y0, uint32(x1-x0), uint32(y1-y0))
			}
		}
		u.OriginX, u.OriginY, u.DstOffX, u.DstOffY = float32(p.CopyROI.X), float32(p.CopyROI.Y), float32(sr.X)/scale, float32(sr.Y)/scale
		r.encodeSpanRange(sc, useCPU, p, slot, psos.unifiedNoDepth, 0, texDS, u, false, stats, res)
	}
	vkCall1(r.dev.dp.cmdEndRendering, slot.cmd)
	return end - 1
}

func (r *Renderer) pushLayerTarget(tgtIdx int32, roi geom.RectF) {
	if tgtIdx >= 0 && int(tgtIdx) < len(r.targetROI) {
		r.targetROI[tgtIdx] = roi
	}
	if (r.layerStackN == 0 || r.layerStack[r.layerStackN-1] != tgtIdx) && r.layerStackN < len(r.layerStack) {
		r.layerStack[r.layerStackN], r.layerStackN = tgtIdx, r.layerStackN+1
	}
}

func (r *Renderer) popLayerTarget(tgtIdx int32, mainTex *vkTex, plan *gpu.RDGPlan) (*vkTex, geom.RectF) {
	for i := r.layerStackN - 1; i >= 0; i-- {
		if r.layerStack[i] == tgtIdx {
			copy(r.layerStack[i:], r.layerStack[i+1:r.layerStackN])
			r.layerStackN--
			break
		}
	}
	if r.layerStackN > 0 {
		if pIdx := r.layerStack[r.layerStackN-1]; pIdx >= 0 && int(pIdx) < len(plan.Targets) {
			if rt := r.perGroupRTs[pIdx]; r.targetPerGroup[pIdx] && rt != nil && rt.img != 0 {
				return rt, r.targetROI[pIdx]
			}
			return &r.scratchTex, r.targetROI[pIdx]
		}
	}
	return mainTex, geom.RectF{}
}

func (r *Renderer) encodeScratchGroupPop(mainTex *vkTex, p *gpu.RDGPass, sc *scene.GPUScene, plan *gpu.RDGPlan, psos *corePSOs, scale float32, stats *gpu.FrameStats) {
	alpha, cf := float32(1), [4]float32{}
	if p.LayerOpIdx >= 0 && int(p.LayerOpIdx) < len(sc.LayerOps) {
		if op := sc.LayerOps[p.LayerOpIdx]; op.Kind == scene.LayerOpMaskBegin {
			return
		} else {
			alpha, cf = op.Opacity, op.ColorFilter
		}
	}
	dstTex, parentROI := r.popLayerTarget(p.TargetIdx, mainTex, plan)
	if dstTex == mainTex {
		r.openMainTarget(mainTex, sc, false, stats, true)
	}
	srcTex, atlasRect := &r.scratchTex, p.AtlasSlotRect
	if rt := r.perGroupRTs[p.TargetIdx]; p.UseScissoredPerGroup && p.TargetIdx >= 0 && rt != nil && rt.img != 0 {
		srcTex, atlasRect = rt, geom.RectF{W: float64(plan.Targets[p.TargetIdx].Width), H: float64(plan.Targets[p.TargetIdx].Height)}
	}
	if srcTex.img == 0 {
		return
	}
	r.transitionTex(srcTex, vkImageLayoutShaderReadOnlyOptimal, vkPipelineStage2FragmentShaderBit, vkAccess2ShaderSampledReadBit)
	maskTex, maskRect := srcTex, p.MaskSlotRect
	if mt := r.perGroupRTs[p.SecondaryTargetIdx]; p.Mask != scene.MaskNone && p.SecondaryTargetIdx >= 0 && r.targetPerGroup[p.SecondaryTargetIdx] && mt != nil && mt.img != 0 {
		maskTex, maskRect = mt, geom.RectF{W: float64(plan.Targets[p.SecondaryTargetIdx].Width), H: float64(plan.Targets[p.SecondaryTargetIdx].Height)}
		r.transitionTex(maskTex, vkImageLayoutShaderReadOnlyOptimal, vkPipelineStage2FragmentShaderBit, vkAccess2ShaderSampledReadBit)
	}
	dstOffPxX, dstOffPxY := p.CopyROI.X*float64(scale), p.CopyROI.Y*float64(scale)
	if r.layerStackN > 0 {
		dstOffPxX, dstOffPxY = (p.CopyROI.X-parentROI.X)*float64(scale), (p.CopyROI.Y-parentROI.Y)*float64(scale)
		if dstTex == &r.scratchTex {
			sr := plan.Targets[r.layerStack[r.layerStackN-1]].TempSlotRect
			dstOffPxX, dstOffPxY = dstOffPxX+sr.X, dstOffPxY+sr.Y
		}
	}
	roiPxW, roiPxH := max(int(math.Ceil(p.CopyROI.W*float64(scale))), 1), max(int(math.Ceil(p.CopyROI.H*float64(scale))), 1)
	ox, oy := max(int(math.Floor(dstOffPxX)), 0), max(int(math.Floor(dstOffPxY)), 0)
	cw, ch := min(roiPxW, dstTex.w-ox), min(roiPxH, dstTex.h-oy)
	if cw <= 0 || ch <= 0 {
		return
	}
	dstCopy, pso := &r.dstCopyTex, psos.layerNormal
	if p.Blend != scene.BlendNormal {
		pso = psos.layerBlend
		dstCopy = r.ensureTransientTex(&r.dstCopyTex, cw, ch, r.colorFmt, vkImageUsageTransferDstBit|vkImageUsageSampledBit)
		r.copyTexRect(dstTex, dstCopy, int32(ox), int32(oy), int32(cw), int32(ch))
		r.transitionTex(dstCopy, vkImageLayoutShaderReadOnlyOptimal, vkPipelineStage2FragmentShaderBit, vkAccess2ShaderSampledReadBit)
	} else if dstCopy.img == 0 {
		_, zt := r.store.ensureFallbacks()
		dstCopy = &zt
	}
	r.sc.sets[0] = allocDS(&r.layerDSIdx, r.activeDS.layerDS[:])
	r.writeImageBindings(r.sc.sets[0], 3, [4]vkImageView{srcTex.view, maskTex.view, dstCopy.view}, 0)
	r.openDynamicRender(dstTex, nil, vkAttachmentLoadOpLoad, [4]float32{}, dstTex.w, dstTex.h)
	r.setScissor(r.activeSlot.cmd, int32(ox), int32(oy), uint32(cw), uint32(ch))
	r.sc.gop = groupOpUniformsGPU{
		[4]float32{float32(dstOffPxX), float32(dstOffPxY), float32(roiPxW), float32(roiPxH)},
		[4]float32{float32(atlasRect.X), float32(atlasRect.Y), float32(atlasRect.W), float32(atlasRect.H)},
		[4]float32{float32(maskRect.X), float32(maskRect.Y), float32(maskRect.W), float32(maskRect.H)},
		cf, float32(dstTex.w), float32(dstTex.h), alpha, uint32(p.Blend), uint32(p.Mask), uint32(ox), uint32(oy), 0, 0, 0, float32(p.EffectPad), 0,
	}
	r.bindAndPush(r.activeSlot.cmd, vkPipelineBindPointGraphics, r.dev.plLayer, pso, 1, vkShaderStageVertexBit|vkShaderStageFragmentBit, unsafe.Pointer(&r.sc.gop), unsafe.Sizeof(r.sc.gop))
	vkCall5NoPtr(r.dev.dp.cmdDraw, r.activeSlot.cmd, 4, 1, 0, 0)
	vkCall1(r.dev.dp.cmdEndRendering, r.activeSlot.cmd)
	stats.Draws++
}

func (r *Renderer) encodeROIBlur(mainTex *vkTex, slot *frameSlot, td gpu.RDGTargetDesc, p *gpu.RDGPass, scale float32) {
	radPx, ds := p.BlurRadius*scale, int32(1)
	for radPx > 4.5*float32(ds) && ds < 8 {
		ds *= 2
	}
	srcW, srcH := max(int32(td.Width), 1), max(int32(td.Height), 1)
	dstW, dstH := max((srcW+ds-1)/ds, 1), max((srcH+ds-1)/ds, 1)
	bTex := r.ensureMapTex(r.blurTargets, p.TargetIdx, int(dstW), int(dstH), vkFormatR8G8B8A8Unorm, vkImageUsageSampledBit|vkImageUsageStorageBit)
	r.transitionTex(bTex, vkImageLayoutGeneral, vkPipelineStage2ComputeShaderBit, vkAccess2ShaderStorageWriteBit)
	r.sc.sets[0] = allocDS(&r.blurDSIdx, r.activeDS.blurDS[:])
	r.writeImageBindings(r.sc.sets[0], 2, [4]vkImageView{mainTex.view, bTex.view}, 1<<1)
	r.sc.bp = blurParamsGPU{[2]int32{int32(math.Floor(p.CopyROI.X * float64(scale))), int32(math.Floor(p.CopyROI.Y * float64(scale)))}, [2]int32{srcW, srcH}, [2]int32{dstW, dstH}, radPx, 0}
	r.bindAndPush(slot.cmd, vkPipelineBindPointCompute, r.dev.plBlur, r.dev.psoROIBlur, 1, vkShaderStageComputeBit, unsafe.Pointer(&r.sc.bp), unsafe.Sizeof(r.sc.bp))
	vkCall4(r.dev.dp.cmdDispatch, slot.cmd, uintptr((dstW+15)/16), uintptr((dstH+15)/16), 1)
	r.transitionTex(bTex, vkImageLayoutShaderReadOnlyOptimal, vkPipelineStage2FragmentShaderBit, vkAccess2ShaderSampledReadBit)
	if r.backdropCount < 7 && r.nextTexIdx < maxBoundTextures {
		r.backdropCount++
		idx := r.nextTexIdx
		r.nextTexIdx++
		r.boundTexs[idx] = bTex.view
		r.texMetasHost[r.backdropCount] = texMetaGPU{TexIdx: uint32(idx), ROIRect: [4]float32{float32(p.CopyROI.X), float32(p.CopyROI.Y), float32(p.CopyROI.W), float32(p.CopyROI.H)}}
		if slot.texMetas.ptr != nil {
			copy(unsafe.Slice((*texMetaGPU)(slot.texMetas.ptr), 64), r.texMetasHost[:])
		}
	}
}

func (r *Renderer) encodeExportPass(mainTex *vkTex, p *gpu.RDGPass, td gpu.RDGTargetDesc, sc *scene.GPUScene, slot *frameSlot, psos *corePSOs, texDS vkDescriptorSet, u frameUniformsGPU, useCPU, partialDirty bool, stats *gpu.FrameStats, res gpu.Resources) {
	if r.exportRTs[td.ExportID] == nil {
		r.exportRTs[td.ExportID] = &exportRT{}
	}
	w, h, ert := int(td.Width), int(td.Height), r.exportRTs[td.ExportID]
	if r.ensureTransientTex(&ert.tex, w, h, r.colorFmt, vkImageUsageColorAttachmentBit|vkImageUsageSampledBit|vkImageUsageTransferSrcBit|vkImageUsageTransferDstBit).img == 0 {
		return
	}
	ert.w, ert.h = w, h
	if exportOnly := p.LayerOpIdx >= 0 && int(p.LayerOpIdx) < len(sc.LayerOps) && sc.LayerOps[p.LayerOpIdx].ExportOnly; exportOnly && p.SpanCount > 0 {
		r.renderTargetPass(&ert.tex, sc, useCPU, p, slot, psos.unifiedNoDepth, texDS, u, float32(p.CopyROI.X), float32(p.CopyROI.Y), float32(w)/u.Scale, float32(h)/u.Scale, stats, res)
	} else {
		r.openMainTarget(mainTex, sc, partialDirty, stats, true)
		ox, oy := max(int32(math.Floor(p.CopyROI.X*float64(u.Scale))), 0), max(int32(math.Floor(p.CopyROI.Y*float64(u.Scale))), 0)
		if cw, ch := min(int32(w), int32(mainTex.w)-ox), min(int32(h), int32(mainTex.h)-oy); cw > 0 && ch > 0 {
			r.copyTexRect(mainTex, &ert.tex, ox, oy, cw, ch)
		}
	}
	r.transitionTex(&ert.tex, vkImageLayoutShaderReadOnlyOptimal, vkPipelineStage2FragmentShaderBit, vkAccess2ShaderSampledReadBit)
	ert.signalVal = r.exportVal.Add(1)
	r.exportDirty = true
}

func (r *Renderer) resolveSceneTextures(sc *scene.GPUScene, res gpu.Resources, seq uint64, slot *frameSlot) {
	if slot.texSlotMap.ptr == nil || (res.Images == nil && res.Textures == nil) {
		return
	}
	if sc.SnapGen != 0 && sc.SceneFlags&(scene.SceneFlagHasImages|scene.SceneFlagHasCustom) == 0 {
		return
	}
	slotMap := unsafe.Slice((*uint16)(slot.texSlotMap.ptr), 65536)
	pushTex := func(v vkImageView) uint32 {
		if v == 0 || r.nextTexIdx >= maxBoundTextures {
			return 0
		}
		idx := uint32(r.nextTexIdx)
		r.boundTexs[idx], r.nextTexIdx = v, r.nextTexIdx+1
		return idx
	}
	for i := range sc.Items {
		kind, pidRaw, _ := scene.UnpackItemKind(sc.Items[i].Kind)
		if kind == scene.KindCustom {
			r.hasCustomItems = true
			continue
		}
		_, flags := scene.UnpackXFFlags(sc.Items[i].XFFlags)
		pid, isExt := uint16(pidRaw), flags&scene.FlagExternalTex != 0
		if kind != scene.KindImage || pid == 0 || r.nextMetaIdx >= 64 || r.nextTexIdx >= maxBoundTextures || (!isExt && slotMap[pid]&0xFF != 0) || (isExt && slotMap[pid]>>8 != 0) {
			continue
		}
		var tex, texUV, texV vkTex
		var tf uint32
		if !isExt {
			tex = r.store.ensureImage(res.Images, pid, seq)
			tf = uint32(bool2Int(tex.fmt == vkFormatR8Unorm))
		} else if ext, ok := r.store.ensureExternal(res.Textures, pid, seq); ok {
			tex, texUV, texV = ext.tex, ext.texUV, ext.texV
			if ext.syncSem != 0 && ext.syncVal != 0 {
				r.curWaitSem, r.curWaitVal = ext.syncSem, ext.syncVal
			}
			if ext.fmt == gpu.TexFormatNV12 && texUV.view != 0 {
				tf = (1 << 2) | [3]uint32{0, 1 << 3, 1 << 4}[min(int(ext.cs), 2)] | uint32(bool2Int(ext.rng == gpu.YCbCrRangeFull))<<5 | uint32(bool2Int(texV.view != 0))<<6
			}
		}
		if tex.view == 0 {
			continue
		}
		mIdx := r.nextMetaIdx
		r.nextMetaIdx++
		r.texMetasHost[mIdx] = texMetaGPU{TexIdx: pushTex(tex.view), UVTexIdx: pushTex(texUV.view), Flags: tf, VTexIdx: pushTex(texV.view)}
		if slotMap[pid] == 0 {
			r.texSlotClear = append(r.texSlotClear, pid)
		}
		slotMap[pid] = [2]uint16{(slotMap[pid] & 0xFF00) | uint16(mIdx), (slotMap[pid] & 0x00FF) | (uint16(mIdx) << 8)}[bool2Int(isExt)]
	}
	if slot.texMetas.ptr != nil {
		copy(unsafe.Slice((*texMetaGPU)(slot.texMetas.ptr), 64), r.texMetasHost[:])
	}
}

func (r *Renderer) uploadScenePools(sc *scene.GPUScene, slot *frameSlot, seq uint64, stats *gpu.FrameStats) {
	r.dirtyHost = r.dirtyHost[:0]
	for _, dr := range sc.DirtyRects {
		r.dirtyHost = append(r.dirtyHost, [4]float32{float32(dr.X), float32(dr.Y), float32(dr.W), float32(dr.H)})
	}
	pr := r.patchRing[r.curSlot][:0]
	for i := range sc.Patches {
		pr = append(pr, sc.Patches[i].Slot)
	}
	r.patchRing[r.curSlot] = pr
	r.patchSeq[r.curSlot] = seq

	if sc.SnapGen != 0 && sc.SnapGen != r.lastSnapGen {
		r.lastSnapGen = sc.SnapGen
		r.snapEpoch++
	}
	curveCount := len(sc.CurveShapes) + len(sc.CurveSegs) + len(sc.CurveBands) + len(sc.CurveIndices)
	sameSnap := sc.SnapGen != 0 &&
		!slot.sceneDirty &&
		slot.uploadedEpoch == r.snapEpoch &&
		seq > slot.uploadedFrameSeq &&
		seq-slot.uploadedFrameSeq <= maxInFlight &&
		slot.uploadedItems == len(sc.Items) &&
		slot.uploadedBounds == len(sc.Bounds) &&
		slot.uploadedGlyphs == len(sc.Glyphs) &&
		slot.uploadedGMetrics == len(sc.GlyphMetrics) &&
		slot.uploadedCurves == curveCount &&
		slot.uploadedBrushes == len(sc.Brushes) &&
		slot.uploadedStops == len(sc.GradStops)

	d, cmd := r.dev, slot.cmd
	var uploaded uint64
	if sameSnap {
		for k := range maxInFlight {
			if r.patchSeq[k] <= slot.uploadedFrameSeq {
				continue
			}
			uploaded += patchHostSlice(d, cmd, slot, &slot.items, sc.Items, r.patchRing[k])
			uploaded += patchHostSlice(d, cmd, slot, &slot.bounds, sc.Bounds, r.patchRing[k])
		}
		slot.uploadedFrameSeq = seq
	} else {
		uploaded += uploadHostSlice(d, cmd, slot, &slot.items, sc.Items) + uploadHostSlice(d, cmd, slot, &slot.bounds, sc.Bounds) +
			uploadHostSlice(d, cmd, slot, &slot.glyphInsts, sc.Glyphs) + uploadHostSlice(d, cmd, slot, &slot.glyphMetrics, sc.GlyphMetrics) +
			uploadHostSlice(d, cmd, slot, &slot.curveShapes, sc.CurveShapes) + uploadHostSlice(d, cmd, slot, &slot.curveSegs, sc.CurveSegs) +
			uploadHostSlice(d, cmd, slot, &slot.curveBands, sc.CurveBands) + uploadHostSlice(d, cmd, slot, &slot.curveIndices, sc.CurveIndices) +
			uploadHostSlice(d, cmd, slot, &slot.brushes, sc.Brushes) + uploadHostSlice(d, cmd, slot, &slot.gradStops, sc.GradStops)
		if sc.SnapGen != 0 {
			slot.uploadedEpoch = r.snapEpoch
			slot.uploadedFrameSeq = seq
			slot.uploadedItems = len(sc.Items)
			slot.uploadedBounds = len(sc.Bounds)
			slot.uploadedGlyphs = len(sc.Glyphs)
			slot.uploadedGMetrics = len(sc.GlyphMetrics)
			slot.uploadedCurves = curveCount
			slot.uploadedBrushes = len(sc.Brushes)
			slot.uploadedStops = len(sc.GradStops)
		} else {
			slot.uploadedEpoch = 0
		}
	}
	uploaded += uploadHostSlice(d, cmd, slot, &slot.xforms, sc.Transforms) +
		uploadHostSlice(d, cmd, slot, &slot.clips, sc.Clips) +
		uploadHostSlice(d, cmd, slot, &slot.params, sc.Params) +
		uploadHostSlice(d, cmd, slot, &slot.patches, sc.Patches) +
		uploadHostSlice(d, cmd, slot, &slot.dirtyRects, r.dirtyHost)
	stats.UploadedBytes += uploaded
}

func (r *Renderer) prepareSpansAndCull(sc *scene.GPUScene, useCPU bool, slot *frameSlot, nItems, nSpans uint32, vpW, vpH float32, stats *gpu.FrameStats) {
	r.chunksHost, r.spansHost = r.chunksHost[:0], r.spansHost[:0]
	if nSpans == 0 && nItems > 0 {
		for f := uint32(0); f < nItems; f += 64 {
			r.chunksHost = append(r.chunksHost, spanChunkGPU{f, min(64, nItems-f), 0, 0})
		}
		r.spansHost = append(r.spansHost, spanDescGPU{0, nItems, 0, uint32(len(r.chunksHost))})
	} else {
		for i, sp := range sc.Spans {
			c0 := uint32(len(r.chunksHost))
			for off := uint32(0); off < sp.ItemCount; off += 64 {
				r.chunksHost = append(r.chunksHost, spanChunkGPU{sp.FirstItem + off, min(64, sp.ItemCount-off), uint32(i), 0})
			}
			r.spansHost = append(r.spansHost, spanDescGPU{sp.FirstItem, sp.ItemCount, c0, uint32(len(r.chunksHost)) - c0})
		}
	}
	d, cmd := r.dev, slot.cmd
	uploadHostSlice(d, cmd, slot, &slot.spans, r.spansHost)
	uploadHostSlice(d, cmd, slot, &slot.chunks, r.chunksHost)
	if useCPU {
		r.cpuCull.Build(sc, sc.DirtyRects, geom.RectF{W: float64(vpW), H: float64(vpH)}, &r.drawList)
		uploadHostSlice(d, cmd, slot, &slot.visAllIds, r.drawList.DrawIndices)
		uploadHostSlice(d, cmd, slot, &slot.visOpqIds, r.drawList.OpaqueIndices)
		stats.Instances = uint32(len(r.drawList.DrawIndices))
		return
	}
	nChunks := max(uint64(len(r.chunksHost)), 1)
	if slot.cullCounts.ensureDeviceLocal(d, nChunks*8, vkBufferUsageStorageBufferBit) || slot.cullOffsets.ensureDeviceLocal(d, nChunks*8, vkBufferUsageStorageBufferBit) ||
		slot.visAllIds.ensureDeviceLocal(d, max(uint64(len(sc.Items)+len(sc.Glyphs))*4, 64), vkBufferUsageStorageBufferBit) ||
		slot.visOpqIds.ensureDeviceLocal(d, max(uint64(nItems)*4, 64), vkBufferUsageStorageBufferBit) ||
		slot.indArgs.ensureDeviceLocal(d, max(uint64(max(nSpans, 1))*2*16, 64), vkBufferUsageStorageBufferBit|vkBufferUsageIndirectBufferBit) {
		slot.sceneDirty = true
	}
	stats.Instances = nItems
}

func (r *Renderer) bindAndPush(cmd vkCommandBuffer, bp uint32, pl vkPipelineLayout, pso vkPipeline, nSets, pcStages uint32, pc unsafe.Pointer, pcSize uintptr) {
	vkCall3NoPtr(r.dev.dp.cmdBindPipeline, cmd, uintptr(bp), uintptr(pso))
	vkCall8(r.dev.dp.cmdBindDescriptorSets, cmd, uintptr(bp), uintptr(pl), 0, uintptr(nSets), uintptr(unsafe.Pointer(&r.sc.sets[0])), 0, 0)
	vkCall6(r.dev.dp.cmdPushConstants, cmd, uintptr(pl), uintptr(pcStages), 0, pcSize, uintptr(pc))
}

func (r *Renderer) dispatchCull(slot *frameSlot, texDS vkDescriptorSet, pso vkPipeline, gx uint32, u frameUniformsGPU, dstStage, dstAcc vkFlags64) {
	r.sc.sets[0], r.sc.sets[1], r.sc.uni = slot.sceneDS, texDS, u
	r.bindAndPush(slot.cmd, vkPipelineBindPointCompute, r.dev.plScene, pso, 2, vkShaderStageVertexBit|vkShaderStageFragmentBit|vkShaderStageComputeBit, unsafe.Pointer(&r.sc.uni), unsafe.Sizeof(r.sc.uni))
	vkCall4(r.dev.dp.cmdDispatch, slot.cmd, uintptr(max(gx, 1)), 1, 1)
	cmdMemBarrier2With(&r.sc.memBar, &r.sc.dep, r.dev, slot.cmd, vkPipelineStage2ComputeShaderBit, vkAccess2ShaderStorageWriteBit, dstStage, dstAcc)
}

func (r *Renderer) encodeSpanRange(sc *scene.GPUScene, useCPU bool, p *gpu.RDGPass, slot *frameSlot, uniPSO, ezPSO vkPipeline, texDS vkDescriptorSet, uni frameUniformsGPU, useDepth bool, stats *gpu.FrameStats, res gpu.Resources) {
	bindMain := func(pso vkPipeline) {
		r.sc.sets[0], r.sc.sets[1], r.sc.uni = slot.sceneDS, texDS, uni
		r.bindAndPush(slot.cmd, vkPipelineBindPointGraphics, r.dev.plScene, pso, 2, vkShaderStageVertexBit|vkShaderStageFragmentBit|vkShaderStageComputeBit, unsafe.Pointer(&r.sc.uni), unsafe.Sizeof(r.sc.uni))
	}
	startSpan, endSpan := int(p.SpanStart), int(p.SpanStart+p.SpanCount)
	if endSpan == startSpan && len(sc.Spans) == 0 && len(sc.Items) > 0 {
		endSpan = 1
	}
	for pass := range 2 {
		isEZ := pass == 0
		if isEZ && (ezPSO == 0 || !useDepth) {
			continue
		}
		bound := !isEZ
		if !isEZ {
			bindMain(uniPSO)
		}
		for s := startSpan; s < endSpan; s++ {
			spIdx := s
			if isEZ {
				if spIdx = endSpan - 1 - (s - startSpan); spIdx < len(sc.Spans) && !sc.Spans[spIdx].DepthBiasPassA {
					continue
				}
			}
			cnt, base := uint32(0), uint32(0)
			if useCPU {
				if len(sc.Spans) == 0 {
					cnt = uint32(len(r.drawList.DrawIndices))
					if isEZ {
						cnt = uint32(len(r.drawList.OpaqueIndices))
					}
				} else if spIdx < len(r.drawList.Spans) {
					ds := r.drawList.Spans[spIdx]
					cnt, base = ds.DrawCount, ds.DrawStart
					if isEZ {
						cnt, base = ds.OpaqueCount, ds.OpaqueStart
					}
				}
				if cnt == 0 {
					continue
				}
			}
			if !bound {
				bindMain(ezPSO)
				bound = true
			}
			if useCPU {
				vkCall5NoPtr(r.dev.dp.cmdDraw, slot.cmd, 4, uintptr(cnt), 0, uintptr(base))
			} else {
				vkCall5NoPtr(r.dev.dp.cmdDrawIndirect, slot.cmd, uintptr(slot.indArgs.buf), uintptr(uint64(spIdx*2+bool2Int(isEZ))*16), 1, 16)
			}
			stats.Draws++
			if !isEZ && useCPU && r.hasCustomItems && res.Materials != nil && r.drawCustomInSpan(sc, base, cnt, slot, uni, useDepth, stats, res) {
				bindMain(uniPSO)
			}
		}
	}
}

func (r *Renderer) drawCustomInSpan(sc *scene.GPUScene, drawStart, drawCount uint32, slot *frameSlot, uni frameUniformsGPU, useDepth bool, stats *gpu.FrameStats, res gpu.Resources) bool {
	end, drew := min(int(drawStart+drawCount), len(r.drawList.DrawIndices)), false
	_, zeroTex := r.store.ensureFallbacks()
	seq := r.frameSeq.Load()
	for idx := int(drawStart); idx < end; idx++ {
		itemIdx := r.drawList.DrawIndices[idx] & 0xFFFFF
		if int(itemIdx) >= len(sc.Items) {
			continue
		}
		it := sc.Items[itemIdx]
		kind, pidRaw, aux := scene.UnpackItemKind(it.Kind)
		if kind != scene.KindCustom {
			continue
		}
		bits := math.Float32bits(it.Extra0)
		matID, bindID := uint16(bits&0xFFFF), uint16(bits>>16)
		if matID == 0 {
			if matID = uint16(aux); matID == 0 {
				matID = uint16(pidRaw)
			}
		}
		entry, ok := res.Materials.Get(matID)
		if matID == 0 || !ok {
			continue
		}
		pso, err := r.dev.customPipeline(entry, r.colorFmt, useDepth)
		if err != nil || pso == 0 {
			continue
		}
		var texViews [4]vkImageView
		for t := range 4 {
			texViews[t] = zeroTex.view
			if int(bindID) > 0 && int(bindID) < len(sc.CustomBindings) && res.Textures != nil && sc.CustomBindings[bindID].Tex[t] != 0 {
				if ext, ok := r.store.ensureExternal(res.Textures, sc.CustomBindings[bindID].Tex[t], seq); ok && ext.tex.view != 0 {
					texViews[t] = ext.tex.view
				}
			}
		}
		cds := allocDS(&r.customDSIdx, r.activeDS.customDS[:])
		r.writeImageBindings(cds, 4, texViews, 0)
		r.sc.sets[0], r.sc.sets[1], r.sc.uni = slot.sceneDS, cds, uni
		r.bindAndPush(slot.cmd, vkPipelineBindPointGraphics, r.dev.plCustom, pso, 2, vkShaderStageVertexBit|vkShaderStageFragmentBit|vkShaderStageComputeBit, unsafe.Pointer(&r.sc.uni), unsafe.Sizeof(r.sc.uni))
		vkCall5NoPtr(r.dev.dp.cmdDraw, slot.cmd, 4, 1, 0, uintptr(idx))
		stats.CustomDraws++
		drew = true
	}
	return drew
}

func (r *Renderer) ensureMapTex(m map[int32]*vkTex, id int32, minW, minH int, vkFmt, usage uint32) *vkTex {
	if m[id] == nil {
		m[id] = &vkTex{}
	}
	return r.ensureTransientTex(m[id], minW, minH, vkFmt, usage)
}

func (r *Renderer) ensureTransientTex(t *vkTex, minW, minH int, vkFmt, usage uint32) *vkTex {
	if t.img != 0 && t.w >= minW && t.h >= minH && t.fmt == vkFmt {
		return t
	}
	r.dev.destroyTexture(t)
	*t, _ = r.dev.createTexture2D(uint32(minW), uint32(minH), vkFmt, usage, vkComponentMapping{})
	return t
}

func (r *Renderer) updateSceneDescriptorSet(slot *frameSlot) {
	bufs := slot.allBufs()
	for i, b := range bufs {
		r.scBufInfos[i] = vkDescriptorBufferInfo{b.buf, 0, vkWholeSize}
		r.scWrites[i] = vkWriteDescriptorSet{vkStructureTypeWriteDescriptorSet, 0, slot.sceneDS, u64(uint32(i), 0), u64(1, vkDescriptorTypeStorageBuffer), 0, uint64(uintptr(unsafe.Pointer(&r.scBufInfos[i])))}
	}
	vkCall5(r.dev.dp.updateDescriptorSets, r.dev.dev, uintptr(len(bufs)), uintptr(unsafe.Pointer(&r.scWrites[0])), 0, 0)
}

func (r *Renderer) updateSceneTexDescriptorSet(whiteTex, zeroTex vkTex) vkDescriptorSet {
	ds := allocDS(&r.texDSIdx, r.activeDS.texDS[:])
	for i := range maxTrackedAtlasPages {
		v := zeroTex.view
		if i < 8 {
			v = whiteTex.view
			if r.store.atlasPages[scene.AtlasMask][i].view != 0 {
				v = r.store.atlasPages[scene.AtlasMask][i].view
			} else if r.store.atlasPages[scene.AtlasShape][i].view != 0 {
				v = r.store.atlasPages[scene.AtlasShape][i].view
			}
		} else if i < 16 {
			if r.store.atlasPages[scene.AtlasColor][i-8].view != 0 {
				v = r.store.atlasPages[scene.AtlasColor][i-8].view
			}
		} else if bv := r.boundTexs[i-16]; bv != 0 {
			v = bv
		}
		r.scImgInfos[i] = vkDescriptorImageInfo{ImageView: v, ImageLayout: vkImageLayoutShaderReadOnlyOptimal}
	}
	r.sc.wSet = vkWriteDescriptorSet{vkStructureTypeWriteDescriptorSet, 0, ds, 0, u64(64, vkDescriptorTypeSampledImage), uint64(uintptr(unsafe.Pointer(&r.scImgInfos[0])))}
	vkCall5(r.dev.dp.updateDescriptorSets, r.dev.dev, 1, uintptr(unsafe.Pointer(&r.sc.wSet)), 0, 0)
	return ds
}

func allocDS(idx *int, pool []vkDescriptorSet) vkDescriptorSet {
	ds := pool[min(*idx, len(pool)-1)]
	if *idx < len(pool) {
		*idx++
	}
	return ds
}

func (r *Renderer) writeImageBindings(ds vkDescriptorSet, n int, views [4]vkImageView, storageMask uint32) {
	for i := range n {
		layout, dtype := uint32(vkImageLayoutShaderReadOnlyOptimal), uint32(vkDescriptorTypeSampledImage)
		if storageMask&(1<<i) != 0 {
			layout, dtype = vkImageLayoutGeneral, vkDescriptorTypeStorageImage
		}
		r.scImgInfos[i] = vkDescriptorImageInfo{ImageView: views[i], ImageLayout: layout}
		r.scWrites[i] = vkWriteDescriptorSet{vkStructureTypeWriteDescriptorSet, 0, ds, u64(uint32(i), 0), u64(1, dtype), uint64(uintptr(unsafe.Pointer(&r.scImgInfos[i])))}
	}
	if storageMask == 0 && n == 4 {
		r.sc.wSet = vkWriteDescriptorSet{vkStructureTypeWriteDescriptorSet, 0, ds, 0, u64(4, vkDescriptorTypeSampledImage), uint64(uintptr(unsafe.Pointer(&r.scImgInfos[0])))}
		vkCall5(r.dev.dp.updateDescriptorSets, r.dev.dev, 1, uintptr(unsafe.Pointer(&r.sc.wSet)), 0, 0)
		return
	}
	vkCall5(r.dev.dp.updateDescriptorSets, r.dev.dev, uintptr(n), uintptr(unsafe.Pointer(&r.scWrites[0])), 0, 0)
}

func posOr(v, fb float32) float32 {
	if v > 0 {
		return v
	}
	return fb
}
func bool2Int(b bool) int {
	if b {
		return 1
	}
	return 0
}
