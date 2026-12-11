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

func (r *Renderer) addWaitSem(sem vkSemaphore, val uint64) {
	if sem == 0 || val == 0 {
		return
	}
	for i := range r.waitSems {
		if r.waitSems[i].sem == sem {
			if val > r.waitSems[i].val {
				r.waitSems[i].val = val
			}
			return
		}
	}
	r.waitSems = append(r.waitSems, waitSemRec{sem: sem, val: val})
}

func (r *Renderer) acquireRenderTarget(seq uint64) (*vkTex, uint32, error) {
	r.curAcquireSem = 0
	r.waitSems = r.waitSems[:0]
	if r.isOffscreen {
		if r.offscreenTex.img == 0 {
			return nil, 0, gpu.ErrFrameSkipped
		}
		age := uint32(bool2Int(r.offscreenRendered && !r.needFullFrame))
		return &r.offscreenTex, age, nil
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
		return nil, 0, gpu.ErrFrameSkipped
	}
	if acqRes < 0 || int(imgIdx) >= len(r.swap.images) {
		return nil, 0, gpu.ErrFrameSkipped
	}
	prevSeq := r.swap.lastFrames[imgIdx]
	var age uint32
	if !r.needFullFrame && prevSeq > 0 && prevSeq <= seq && seq-prevSeq+1 <= 4 {
		age = uint32(seq-prevSeq) + 1
	}
	r.curImgIdx, r.swap.lastFrames[imgIdx] = imgIdx, seq
	r.activeTex = &vkTex{img: r.swap.images[imgIdx], view: r.swap.views[imgIdx], w: r.width, h: r.height, fmt: r.colorFmt, layout: r.swap.layouts[imgIdx], unowned: true}
	return r.activeTex, age, nil
}

func (r *Renderer) buildActiveDirty(sc *scene.GPUScene, bufAge uint32, vpW, vpH, scale float32) ([]geom.RectF, bool) {
	r.activeDirtyBuf = r.activeDirtyBuf[:0]
	r.dirtyPxRects = r.dirtyPxRects[:0]
	if bufAge == 0 || r.needFullFrame || len(sc.DirtyRects) == 0 {
		return nil, false
	}
	r.activeDirtyBuf = append(r.activeDirtyBuf[:0], sc.DirtyRects...)
	for i := range sc.LayerOps {
		op := sc.LayerOps[i]
		if op.Kind == scene.LayerOpExport && !op.ExportOnly {
			r.activeDirtyBuf = r.activeDirtyBuf[:0]
			return nil, false
		}
		pad := float64(op.EffectPad)
		if op.BlurRadius > 0 {
			pad = max(pad, math.Ceil(float64(op.BlurRadius)*3))
		}
		x0, y0 := max(op.Bounds.X-pad, 0), max(op.Bounds.Y-pad, 0)
		x1, y1 := min(op.Bounds.X+op.Bounds.W+pad, float64(vpW)), min(op.Bounds.Y+op.Bounds.H+pad, float64(vpH))
		if x1 <= x0 || y1 <= y0 {
			continue
		}
		b := geom.RectF{X: x0, Y: y0, W: x1 - x0, H: y1 - y0}
		for j := range r.activeDirtyBuf {
			dr := &r.activeDirtyBuf[j]
			if dr.X < b.X+b.W && dr.X+dr.W > b.X && dr.Y < b.Y+b.H && dr.Y+dr.H > b.Y {
				ux0, uy0 := min(dr.X, b.X), min(dr.Y, b.Y)
				ux1, uy1 := max(dr.X+dr.W, b.X+b.W), max(dr.Y+dr.H, b.Y+b.H)
				*dr = geom.RectF{X: ux0, Y: uy0, W: ux1 - ux0, H: uy1 - uy0}
			}
		}
	}
	for _, dr := range r.activeDirtyBuf {
		px0 := max(int32(math.Floor(dr.X*float64(scale))), 0)
		py0 := max(int32(math.Floor(dr.Y*float64(scale))), 0)
		px1 := min(int32(math.Ceil((dr.X+dr.W)*float64(scale))), int32(r.width))
		py1 := min(int32(math.Ceil((dr.Y+dr.H)*float64(scale))), int32(r.height))
		if px1 > px0 && py1 > py0 {
			r.dirtyPxRects = append(r.dirtyPxRects, vkRect2D{vkOffset2D{px0, py0}, vkExtent2D{uint32(px1 - px0), uint32(py1 - py0)}})
		}
	}
	// Iteratively merge any overlapping pixel rects so partial-dirty scissor passes never double-blend.
	for merged := true; merged; {
		merged = false
		for i := 0; i < len(r.dirtyPxRects); i++ {
			a := r.dirtyPxRects[i]
			ax0, ay0 := a.Offset.X, a.Offset.Y
			ax1, ay1 := ax0+int32(a.Extent.Width), ay0+int32(a.Extent.Height)
			for j := i + 1; j < len(r.dirtyPxRects); {
				b := r.dirtyPxRects[j]
				bx0, by0 := b.Offset.X, b.Offset.Y
				bx1, by1 := bx0+int32(b.Extent.Width), by0+int32(b.Extent.Height)
				if ax0 < bx1 && ax1 > bx0 && ay0 < by1 && ay1 > by0 {
					ax0, ay0 = min(ax0, bx0), min(ay0, by0)
					ax1, ay1 = max(ax1, bx1), max(ay1, by1)
					r.dirtyPxRects[i] = vkRect2D{vkOffset2D{ax0, ay0}, vkExtent2D{uint32(ax1 - ax0), uint32(ay1 - ay0)}}
					last := len(r.dirtyPxRects) - 1
					r.dirtyPxRects[j] = r.dirtyPxRects[last]
					r.dirtyPxRects = r.dirtyPxRects[:last]
					merged = true
				} else {
					j++
				}
			}
		}
	}
	invScale := 1.0 / float64(max(scale, 1))
	r.activeDirtyBuf = r.activeDirtyBuf[:0]
	var areaPx float64
	for _, dr := range r.dirtyPxRects {
		areaPx += float64(dr.Extent.Width) * float64(dr.Extent.Height)
		r.activeDirtyBuf = append(r.activeDirtyBuf, geom.RectF{
			X: float64(dr.Offset.X) * invScale,
			Y: float64(dr.Offset.Y) * invScale,
			W: float64(dr.Extent.Width) * invScale,
			H: float64(dr.Extent.Height) * invScale,
		})
	}
	if len(r.dirtyPxRects) == 0 || areaPx >= float64(r.width)*float64(r.height)*0.55 {
		r.activeDirtyBuf = r.activeDirtyBuf[:0]
		r.dirtyPxRects = r.dirtyPxRects[:0]
		return nil, false
	}
	return r.activeDirtyBuf, true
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
		if r.lastTexReg != nil {
			r.lastTexReg.CompleteFence(slot.submitVal)
		}
		slot.submitVal = 0
	}
	completedVal := r.completedTimeline(r.timelineSem)
	r.drainRetiredPSOs(completedVal, false)
	if res.Textures != nil {
		r.lastTexReg = res.Textures
		res.Textures.CompleteFence(completedVal)
	}
	res.Textures.AdvanceFrame()
	res.Materials.AdvanceFrame()
	seq := r.frameSeq.Add(1)
	mainTex, bufAge, err := r.acquireRenderTarget(seq)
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
	r.activeDS.layer.used, r.activeDS.tbdrLayer.used, r.activeDS.blur.used, r.activeDS.custom.used, r.activeDS.tex.used = 0, 0, 0, 0, 0
	r.nextTexIdx, r.nextMetaIdx, r.backdropCount = 0, 8, 0
	r.frameBlurIdx, r.framePerGroupIdx = 0, 0
	r.hasCustomItems, r.mainOpened, r.mainOpen, r.scratchCleared = false, false, false, false
	r.curTBDRTier, r.curTBDRNumAtts, r.curTBDRWriteSlot, r.curLayerDepth, r.tbdrNeedPrivate = -1, 1, 0, 0, false
	r.store.beginFrame(slot.cmd, r.curSlot, completedVal, r.timelineVal.Load()+1)
	whiteTex, zeroTex := r.store.ensureFallbacks()
	if res.MaskAtlas != nil || res.ShapeAtlas != nil || res.ColorAtlas != nil {
		ss := r.atlasSync.Sync(res, r.store)
		stats.UploadedBytes, stats.StagedCopies = stats.UploadedBytes+ss.UploadedBytes, stats.StagedCopies+ss.PartialRects+ss.FullPages
	}
	r.store.sweepEvicted(res.Images, res.Textures)
	baseScale := max(r.scale, 1)
	scale, vpW, vpH := posOr(sc.Scale, baseScale), posOr(sc.LayoutWidth, float32(r.width)/baseScale), posOr(sc.LayoutHeight, float32(r.height)/baseScale)
	if slot.texSlotMap.ptr != nil && len(slot.texSlotClear) > 0 {
		sm := unsafe.Slice((*uint16)(slot.texSlotMap.ptr), 65536)
		for _, k := range slot.texSlotClear {
			sm[k] = 0
		}
		slot.texSlotClear = slot.texSlotClear[:0]
	}
	clear(r.boundTexs[:])
	clear(r.texMetasHost[:])
	r.resolveSceneTextures(sc, res, seq, slot)
	activeDirty, partialDirty := r.buildActiveDirty(sc, bufAge, vpW, vpH, scale)
	r.uploadScenePools(sc, activeDirty, slot, seq, &stats)
	useCPU := plan.CullMode == scene.CullCPU || r.hasCustomItems
	nItems, nSpans, dirtyCount := uint32(len(sc.Items)), uint32(len(sc.Spans)), uint32(len(activeDirty))
	r.prepareSpansAndCull(sc, activeDirty, useCPU, slot, nItems, nSpans, vpW, vpH, &stats)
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
	nTargets := len(plan.Targets)
	if cap(r.targetPerGroup) < nTargets {
		r.targetPerGroup = make([]bool, nTargets)
		r.targetROI = make([]geom.RectF, nTargets)
		r.targetDst = make([]int32, nTargets)
		r.blurTargetSlot = make([]int32, nTargets)
		r.perGroupSlot = make([]int32, nTargets)
		r.targetSlots = make([]uint8, nTargets)
	} else {
		r.targetPerGroup = r.targetPerGroup[:nTargets]
		r.targetROI = r.targetROI[:nTargets]
		r.targetDst = r.targetDst[:nTargets]
		r.blurTargetSlot = r.blurTargetSlot[:nTargets]
		r.perGroupSlot = r.perGroupSlot[:nTargets]
		r.targetSlots = r.targetSlots[:nTargets]
	}
	clear(r.targetPerGroup)
	clear(r.targetROI)
	clear(r.targetSlots)
	for i := range r.targetDst {
		r.targetDst[i] = -1
		r.blurTargetSlot[i] = -1
		r.perGroupSlot[i] = -1
	}
	for i := range plan.Passes {
		p := &plan.Passes[i]
		if p.TargetIdx >= 0 && int(p.TargetIdx) < nTargets {
			if p.Kind == gpu.RDGPassScratchGroup && p.UseScissoredPerGroup {
				r.targetPerGroup[p.TargetIdx] = true
			}
			if p.Kind == gpu.RDGPassMainRender {
				r.targetROI[p.TargetIdx] = p.CopyROI
				r.targetDst[p.TargetIdx] = p.DstTargetIdx
			}
		}
	}
	if caps := r.Caps(); plan.Mode == gpu.RDGLowerTBDRMemoryless && len(sc.LayerOps) > 0 && caps.HasLazilyAllocated && caps.MaxMemorylessDepth > 0 {
		d, maxD := 0, 0
		for i := range plan.Passes {
			switch plan.Passes[i].Kind {
			case gpu.RDGPassLayerPush:
				d++
				maxD = max(maxD, d)
			case gpu.RDGPassLayerPop:
				if d > 0 {
					d--
				}
			case gpu.RDGPassComputeROIBlur, gpu.RDGPassExport, gpu.RDGPassScratchGroup:
				if d > 0 {
					r.tbdrNeedPrivate = true
				}
			case gpu.RDGPassMainRender:
				if tIdx := plan.Passes[i].TargetIdx; tIdx >= 0 && int(tIdx) < nTargets && !plan.Targets[tIdx].Memoryless && d > 0 {
					r.tbdrNeedPrivate = true
				}
				if r.hasCustomItems && d > 0 {
					r.tbdrNeedPrivate = true
				}
			}
		}
		if maxD > 0 && maxD <= min(int(caps.MaxMemorylessDepth), 4) {
			tier := [5]int{-1, 0, 1, 2, 2}[min(maxD, 4)]
			if _, err = r.dev.ensureTBDRTier(psos, r.colorFmt, tier); err != nil {
				return stats, err
			}
			if r.ensureTBDRTexs(tbdrTierSpec[tier].extraAtts, r.tbdrNeedPrivate) {
				r.curTBDRTier = tier
				r.curTBDRNumAtts = tbdrTierSpec[tier].numAtts
			}
		}
	}
	sceneFlags := uint32(0)
	if sc.SceneFlags&scene.SceneFlagHasAxisRectClips != 0 {
		sceneFlags = 1
	} else {
		for i := range sc.Clips {
			if sc.Clips[i].Flags&uint32(scene.ClipFlagAxisRect) != 0 {
				sceneFlags = 1
				break
			}
		}
	}
	baseU := frameUniformsGPU{ItemCount: nItems, SpanCount: nSpans, VPW: vpW, VPH: vpH, Scale: scale, DirtyRectCount: dirtyCount, TargetW: vpW, TargetH: vpH, ChunkCount: uint32(len(r.chunksHost)), SceneFlags: sceneFlags}
	for i := 0; i < len(plan.Passes); i++ {
		p := &plan.Passes[i]
		hasTgt := p.TargetIdx >= 0 && int(p.TargetIdx) < nTargets
		switch p.Kind {
		case gpu.RDGPassGPUCull:
			if !useCPU && nItems > 0 {
				gx := max(baseU.ChunkCount, 1)
				r.dispatchCull(slot, curTexDS, r.dev.psoCull, gx, baseU, vkPipelineStage2ComputeShaderBit, vkAccess2ShaderStorageReadBit)
				r.dispatchCull(slot, curTexDS, r.dev.psoCullSpans, 1, baseU, vkPipelineStage2ComputeShaderBit, vkAccess2ShaderStorageReadBit)
				r.dispatchCull(slot, curTexDS, r.dev.psoCullScatter, gx, baseU, vkPipelineStage2DrawIndirectBit|vkPipelineStage2VertexShaderBit, vkAccess2IndirectCommandReadBit|vkAccess2ShaderStorageReadBit)
			}
		case gpu.RDGPassComputeROIBlur:
			needMain := false
			for j := i; j < len(plan.Passes) && plan.Passes[j].Kind == gpu.RDGPassComputeROIBlur; j++ {
				sec := plan.Passes[j].SecondaryTargetIdx
				if sec < 0 || (int(sec) < nTargets && plan.Targets[sec].Memoryless) {
					needMain = true
					break
				}
			}
			if needMain {
				r.ensureMainTarget(mainTex, sc, partialDirty, &stats)
				r.closeMainTarget()
				r.transitionTex(mainTex, vkImageLayoutShaderReadOnlyOptimal, vkPipelineStage2ComputeShaderBit, vkAccess2ShaderSampledReadBit)
			} else {
				r.closeMainTarget()
			}
			for ; i < len(plan.Passes) && plan.Passes[i].Kind == gpu.RDGPassComputeROIBlur; i++ {
				if bp := &plan.Passes[i]; bp.TargetIdx >= 0 && int(bp.TargetIdx) < nTargets && plan.Targets[bp.TargetIdx].Width > 0 && plan.Targets[bp.TargetIdx].Height > 0 {
					r.encodeROIBlur(mainTex, sc, plan, slot, plan.Targets[bp.TargetIdx], bp, scale, seq)
					stats.BlurPasses++
				}
			}
			i--
			curTexDS = r.updateSceneTexDescriptorSet(whiteTex, zeroTex)
		case gpu.RDGPassExport:
			if hasTgt && plan.Targets[p.TargetIdx].ExportID != 0 && plan.Targets[p.TargetIdx].Width > 0 && plan.Targets[p.TargetIdx].Height > 0 {
				r.closeMainTarget()
				r.encodeExportPass(mainTex, p, plan.Targets[p.TargetIdx], sc, slot, psos, curTexDS, baseU, useCPU, partialDirty, &stats, res)
			}
		case gpu.RDGPassLayerPush, gpu.RDGPassLayerPop:
			r.encodeTBDRLayerOp(mainTex, p, sc, plan, psos, scale, partialDirty, &stats)
		case gpu.RDGPassScratchGroup:
			if r.curTBDRTier >= 0 && (p.DstTargetIdx < 0 || (int(p.DstTargetIdx) < nTargets && plan.Targets[p.DstTargetIdx].Memoryless)) {
				r.encodeTBDRScratchPop(mainTex, p, sc, plan, psos, scale, seq, partialDirty, &stats)
			} else {
				r.closeMainTarget()
				r.encodeScratchGroupPop(mainTex, p, sc, plan, psos, scale, seq, &stats)
			}
		case gpu.RDGPassMainRender:
			if hasTgt && !plan.Targets[p.TargetIdx].Memoryless {
				r.closeMainTarget()
				if r.targetPerGroup[p.TargetIdx] {
					td := plan.Targets[p.TargetIdx]
					if rt := r.allocPerGroupTex(p.TargetIdx, int(max(td.Width, 1)), int(max(td.Height, 1)), seq); rt != nil && rt.img != 0 {
						r.renderTargetPass(rt, sc, useCPU, p, slot, psos.unifiedNoDepth, curTexDS, baseU, float32(p.CopyROI.X), float32(p.CopyROI.Y), float32(rt.w)/scale, float32(rt.h)/scale, &stats, res)
					}
				} else {
					i = r.renderScratchBatch(plan, i, sc, useCPU, slot, psos, curTexDS, baseU, scale, &stats, res)
				}
				continue
			}
			r.ensureMainTarget(mainTex, sc, partialDirty, &stats)
			uniPSO, ezPSO, activeSlot := psos.unified, psos.earlyZ, 0
			if r.curTBDRTier >= 0 {
				if hasTgt {
					activeSlot = int(r.slotAt(p.TargetIdx, uint32(min(r.curLayerDepth, r.curTBDRNumAtts-1))))
				}
				t := &psos.tbdr[r.curTBDRTier]
				uniPSO, ezPSO = t.unified[activeSlot], t.earlyZ[activeSlot]
				r.setTBDRWriteSlot(slot.cmd, activeSlot)
			}
			u := baseU
			u.BackdropCount = r.backdropCount
			r.encodeSpanRange(mainTex, nil, mainTex, sc, useCPU, p, slot, uniPSO, ezPSO, curTexDS, u, true, partialDirty && activeSlot == 0, r.curTBDRNumAtts, activeSlot, &stats, res)
		}
	}
	if !r.mainOpened {
		r.ensureMainTarget(mainTex, sc, partialDirty, &stats)
	}
	r.closeMainTarget()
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
	r.waitSemInfos = r.waitSemInfos[:0]
	if r.curAcquireSem != 0 {
		r.waitSemInfos = append(r.waitSemInfos, vkSemaphoreSubmitInfo{vkStructureTypeSemaphoreSubmitInfo, 0, r.curAcquireSem, 0, vkPipelineStage2ColorAttOutputBit})
	}
	for _, ws := range r.waitSems {
		r.waitSemInfos = append(r.waitSemInfos, vkSemaphoreSubmitInfo{vkStructureTypeSemaphoreSubmitInfo, 0, ws.sem, ws.val, vkPipelineStage2FragmentShaderBit})
	}
	waitN, sigN := uint32(len(r.waitSemInfos)), uint32(1)
	var waitPtr uint64
	if waitN > 0 {
		waitPtr = uint64(uintptr(unsafe.Pointer(&r.waitSemInfos[0])))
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
	r.sc.sub = vkSubmitInfo2{vkStructureTypeSubmitInfo2, 0, u64(0, waitN), waitPtr, 1, uint64(uintptr(unsafe.Pointer(&r.sc.cbInfo))), uint64(sigN), uint64(uintptr(unsafe.Pointer(&r.sigSemInfos[0])))}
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
	if t.layout == vkImageLayoutRenderingLocalRead {
		src = [2]vkFlags64{vkPipelineStage2ColorAttOutputBit | vkPipelineStage2FragmentShaderBit, vkAccess2ColorAttachmentReadBit | vkAccess2ColorAttachmentWriteBit | vkAccess2InputAttachmentReadBit}
	} else if int(t.layout) < len(layoutSync) && layoutSync[t.layout][0] != 0 {
		src = layoutSync[t.layout]
	}
	cmdImageBarrier2With(&r.sc.imgBar, &r.sc.dep, r.dev, r.activeSlot.cmd, t.img, vkImageAspectColorBit, t.layout, newLayout, src[0], src[1], dstStage, dstAccess)
	t.layout = newLayout
}

func (r *Renderer) barrierTexLayout(t *vkTex, newLayout uint32, dstStage, dstAccess vkFlags64) {
	if t == nil || t.img == 0 {
		return
	}
	src := [2]vkFlags64{vkPipelineStage2BottomOfPipeBit, vkAccess2None}
	if t.layout == vkImageLayoutRenderingLocalRead {
		src = [2]vkFlags64{vkPipelineStage2ColorAttOutputBit | vkPipelineStage2FragmentShaderBit, vkAccess2ColorAttachmentReadBit | vkAccess2ColorAttachmentWriteBit | vkAccess2InputAttachmentReadBit}
	} else if int(t.layout) < len(layoutSync) && layoutSync[t.layout][0] != 0 {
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

func (r *Renderer) openDynamicRender(t, depth *vkTex, loadOp, depthLoadOp uint32, cc [4]float32, w, h int) {
	cmd := r.activeSlot.cmd
	r.transitionTex(t, vkImageLayoutColorAttachmentOptimal, vkPipelineStage2ColorAttOutputBit, vkAccess2ColorAttachmentReadBit|vkAccess2ColorAttachmentWriteBit)
	r.sc.cAtt = vkRenderingAttachmentInfo{vkStructureTypeRenderingAttachmentInfo, 0, t.view, vkImageLayoutColorAttachmentOptimal, 0, u64(0, loadOp), vkAttachmentStoreOpStore}
	*(*[4]float32)(unsafe.Add(unsafe.Pointer(&r.sc.cAtt), 52)) = cc
	r.sc.ri = vkRenderingInfo{SType: vkStructureTypeRenderingInfo, RenderArea: vkRect2D{Extent: vkExtent2D{uint32(w), uint32(h)}}, LayerCount: 1, ColorAttachmentCount: 1, PColorAttachments: &r.sc.cAtt}
	if depth != nil && depth.img != 0 {
		cmdImageBarrier2With(&r.sc.imgBar, &r.sc.dep, r.dev, cmd, depth.img, vkImageAspectDepthBit, depth.layout, vkImageLayoutDepthStencilAttachmentOptimal,
			vkPipelineStage2EarlyFragmentTestsBit|vkPipelineStage2LateFragmentTestsBit, vkAccess2DepthStencilAttWriteBit, vkPipelineStage2EarlyFragmentTestsBit|vkPipelineStage2LateFragmentTestsBit, vkAccess2DepthStencilAttReadBit|vkAccess2DepthStencilAttWriteBit)
		depth.layout = vkImageLayoutDepthStencilAttachmentOptimal
		r.sc.dAtt = vkRenderingAttachmentInfo{vkStructureTypeRenderingAttachmentInfo, 0, depth.view, vkImageLayoutDepthStencilAttachmentOptimal, 0, u64(0, depthLoadOp), vkAttachmentStoreOpStore | (uint64(math.Float32bits(1)) << 32)}
		r.sc.ri.PDepthAttachment = &r.sc.dAtt
	}
	vkCall2(r.dev.dp.cmdBeginRendering, cmd, uintptr(unsafe.Pointer(&r.sc.ri)))
	r.sc.vp = vkViewport{Width: float32(w), Height: float32(h), MaxDepth: 1.0}
	vkCall4(r.dev.dp.cmdSetViewport, cmd, 0, 1, uintptr(unsafe.Pointer(&r.sc.vp)))
	r.setScissor(cmd, 0, 0, uint32(w), uint32(h))
}

func (r *Renderer) ensureTBDRTexs(extraAtts int, needPrivate bool) bool {
	if extraAtts <= 0 || extraAtts > len(r.tbdrTex) {
		return false
	}
	usage := uint32(vkImageUsageColorAttachmentBit | vkImageUsageInputAttachmentBit | vkImageUsageTransientAttachmentBit)
	reqMem := uint32(vkMemoryPropertyDeviceLocalBit | vkMemoryPropertyLazilyAllocatedBit)
	if needPrivate {
		usage = vkImageUsageColorAttachmentBit | vkImageUsageInputAttachmentBit | vkImageUsageSampledBit
		reqMem = vkMemoryPropertyDeviceLocalBit
	}
	if r.tbdrPrivate != needPrivate {
		for i := range r.tbdrTex {
			r.retireTex(r.tbdrTex[i])
			r.tbdrTex[i] = vkTex{}
		}
		r.tbdrPrivate = needPrivate
	}
	for i := range extraAtts {
		t := &r.tbdrTex[i]
		if t.img != 0 && t.w == r.width && t.h == r.height && t.fmt == r.colorFmt {
			continue
		}
		r.retireTex(*t)
		var ok bool
		if *t, ok = r.dev.createTexture2DMem(uint32(r.width), uint32(r.height), r.colorFmt, usage, reqMem, 0, false); !ok {
			return false
		}
	}
	return true
}

func (r *Renderer) slotAt(idx int32, fb uint32) uint32 {
	if idx >= 0 && int(idx) < len(r.targetSlots) && r.targetSlots[idx] != 0 {
		return uint32(r.targetSlots[idx])
	}
	return fb
}

func (r *Renderer) setTBDRWriteSlot(cmd vkCommandBuffer, activeSlot int) {
	if r.curTBDRTier < 0 || r.curTBDRWriteSlot == activeSlot {
		return
	}
	for i := range r.curTBDRNumAtts {
		r.sc.attLocs[i] = vkAttachmentUnused
	}
	r.sc.attLocs[activeSlot] = 0
	r.sc.attLocInfo = vkRenderingAttachmentLocationInfo{SType: vkStructureTypeRenderingAttachmentLocationInfo, ColorAttachmentCount: uint32(r.curTBDRNumAtts), PColorAttachmentLocations: &r.sc.attLocs[0]}
	vkCall2(r.dev.dp.cmdSetRenderingAttachmentLocations, cmd, uintptr(unsafe.Pointer(&r.sc.attLocInfo)))
	r.curTBDRWriteSlot = activeSlot
}

func (r *Renderer) emitTBDRSelfBarrier(cmd vkCommandBuffer, srcStage, srcAccess, dstStage, dstAccess vkFlags64) {
	r.sc.memBar = vkMemoryBarrier2{vkStructureTypeMemoryBarrier2, 0, srcStage, srcAccess, dstStage, dstAccess}
	r.sc.dep = vkDependencyInfo{vkStructureTypeDependencyInfo, 0, u64(vkDependencyByRegionBit, 1), uint64(uintptr(unsafe.Pointer(&r.sc.memBar)))}
	vkCall2(r.dev.dp.cmdPipelineBarrier2, cmd, uintptr(unsafe.Pointer(&r.sc.dep)))
}

func (r *Renderer) closeMainTarget() {
	if r.mainOpen {
		vkCall1(r.dev.dp.cmdEndRendering, r.activeSlot.cmd)
		r.mainOpen = false
	}
}

func (r *Renderer) ensureMainTarget(mainTex *vkTex, sc *scene.GPUScene, partialDirty bool, stats *gpu.FrameStats) {
	if r.mainOpen {
		return
	}
	if r.depthTex.img == 0 || r.depthTex.w != r.width || r.depthTex.h != r.height {
		r.retireTex(r.depthTex)
		r.depthTex = vkTex{}
		r.depthTex, _ = r.dev.createTexture2D(uint32(r.width), uint32(r.height), vkFormatD32Sfloat, vkImageUsageDepthStencilAttachmentBit, vkComponentMapping{})
	}
	loadOp, depthLoadOp, firstOpen := uint32(vkAttachmentLoadOpLoad), uint32(vkAttachmentLoadOpLoad), !r.mainOpened
	if r.mainOpened = true; firstOpen {
		depthLoadOp = vkAttachmentLoadOpClear
		if !partialDirty {
			loadOp = vkAttachmentLoadOpClear
		}
	}
	if r.curTBDRTier < 0 {
		r.openDynamicRender(mainTex, &r.depthTex, loadOp, depthLoadOp, sc.ClearColor, r.width, r.height)
	} else {
		cmd := r.activeSlot.cmd
		localStage := vkFlags64(vkPipelineStage2ColorAttOutputBit | vkPipelineStage2FragmentShaderBit)
		localAcc := vkFlags64(vkAccess2ColorAttachmentReadBit | vkAccess2ColorAttachmentWriteBit | vkAccess2InputAttachmentReadBit)
		r.barrierTexLayout(mainTex, vkImageLayoutRenderingLocalRead, localStage, localAcc)
		r.sc.cAtts[0] = vkRenderingAttachmentInfo{vkStructureTypeRenderingAttachmentInfo, 0, mainTex.view, vkImageLayoutRenderingLocalRead, 0, u64(0, loadOp), vkAttachmentStoreOpStore}
		*(*[4]float32)(unsafe.Add(unsafe.Pointer(&r.sc.cAtts[0]), 52)) = sc.ClearColor
		memLoad, memStore := uint32(vkAttachmentLoadOpDontCare), uint32(vkAttachmentStoreOpDontCare)
		if r.tbdrNeedPrivate {
			memStore = vkAttachmentStoreOpStore
			if !firstOpen {
				memLoad = vkAttachmentLoadOpLoad
			}
		}
		for k := 1; k < r.curTBDRNumAtts; k++ {
			t := &r.tbdrTex[k-1]
			r.barrierTexLayout(t, vkImageLayoutRenderingLocalRead, localStage, localAcc)
			r.sc.cAtts[k] = vkRenderingAttachmentInfo{vkStructureTypeRenderingAttachmentInfo, 0, t.view, vkImageLayoutRenderingLocalRead, 0, u64(0, memLoad), uint64(memStore)}
		}
		cmdImageBarrier2With(&r.sc.imgBar, &r.sc.dep, r.dev, cmd, r.depthTex.img, vkImageAspectDepthBit, r.depthTex.layout, vkImageLayoutDepthStencilAttachmentOptimal,
			vkPipelineStage2EarlyFragmentTestsBit|vkPipelineStage2LateFragmentTestsBit, vkAccess2DepthStencilAttWriteBit, vkPipelineStage2EarlyFragmentTestsBit|vkPipelineStage2LateFragmentTestsBit, vkAccess2DepthStencilAttReadBit|vkAccess2DepthStencilAttWriteBit)
		r.depthTex.layout = vkImageLayoutDepthStencilAttachmentOptimal
		r.sc.dAtt = vkRenderingAttachmentInfo{vkStructureTypeRenderingAttachmentInfo, 0, r.depthTex.view, vkImageLayoutDepthStencilAttachmentOptimal, 0, u64(0, depthLoadOp), vkAttachmentStoreOpStore | (uint64(math.Float32bits(1)) << 32)}
		r.sc.ri = vkRenderingInfo{SType: vkStructureTypeRenderingInfo, RenderArea: vkRect2D{Extent: vkExtent2D{uint32(r.width), uint32(r.height)}}, LayerCount: 1, ColorAttachmentCount: uint32(r.curTBDRNumAtts), PColorAttachments: &r.sc.cAtts[0], PDepthAttachment: &r.sc.dAtt}
		vkCall2(r.dev.dp.cmdBeginRendering, cmd, uintptr(unsafe.Pointer(&r.sc.ri)))
		r.sc.vp = vkViewport{Width: float32(r.width), Height: float32(r.height), MaxDepth: 1.0}
		vkCall4(r.dev.dp.cmdSetViewport, cmd, 0, 1, uintptr(unsafe.Pointer(&r.sc.vp)))
		r.setScissor(cmd, 0, 0, uint32(r.width), uint32(r.height))
		r.curTBDRWriteSlot = -1
	}
	r.mainOpen = true
	if firstOpen && partialDirty && len(r.dirtyPxRects) > 0 {
		if r.curTBDRTier >= 0 {
			r.setTBDRWriteSlot(r.activeSlot.cmd, 0)
		}
		r.clearRects = r.clearRects[:0]
		for _, dr := range r.dirtyPxRects {
			r.clearRects = append(r.clearRects, vkClearRect{dr, 0, 1})
		}
		if len(r.clearRects) > 0 {
			r.sc.clrAtt = vkClearAttachment{AspectMask: vkImageAspectColorBit}
			*(*[4]float32)(unsafe.Pointer(&r.sc.clrAtt.ClearValue[0])) = sc.ClearColor
			vkCall5(r.dev.dp.cmdClearAttachments, r.activeSlot.cmd, 1, uintptr(unsafe.Pointer(&r.sc.clrAtt)), uintptr(len(r.clearRects)), uintptr(unsafe.Pointer(&r.clearRects[0])))
			stats.Draws++
		}
	}
}

func (r *Renderer) writeTBDRLayerDS(mainTex *vkTex, srcView, maskView vkImageView) (vkDescriptorSet, error) {
	ds, err := r.allocDSChunkEx(r.activeDS, &r.activeDS.tbdrLayer, r.dev.dslLayerTBDR, 16, 2, 0, 1, 5)
	if err != nil {
		return 0, err
	}
	for i := range 5 {
		v := mainTex.view
		if i > 0 && i < r.curTBDRNumAtts && r.tbdrTex[i-1].view != 0 {
			v = r.tbdrTex[i-1].view
		}
		r.scImgInfos[i] = vkDescriptorImageInfo{ImageView: v, ImageLayout: vkImageLayoutRenderingLocalRead}
		r.scWrites[i] = vkWriteDescriptorSet{vkStructureTypeWriteDescriptorSet, 0, ds, u64(uint32(i), 0), u64(1, vkDescriptorTypeInputAttachment), uint64(uintptr(unsafe.Pointer(&r.scImgInfos[i])))}
	}
	r.scImgInfos[5] = vkDescriptorImageInfo{ImageView: srcView, ImageLayout: vkImageLayoutShaderReadOnlyOptimal}
	r.scWrites[5] = vkWriteDescriptorSet{vkStructureTypeWriteDescriptorSet, 0, ds, u64(5, 0), u64(1, vkDescriptorTypeSampledImage), uint64(uintptr(unsafe.Pointer(&r.scImgInfos[5])))}
	r.scImgInfos[6] = vkDescriptorImageInfo{ImageView: maskView, ImageLayout: vkImageLayoutShaderReadOnlyOptimal}
	r.scWrites[6] = vkWriteDescriptorSet{vkStructureTypeWriteDescriptorSet, 0, ds, u64(6, 0), u64(1, vkDescriptorTypeSampledImage), uint64(uintptr(unsafe.Pointer(&r.scImgInfos[6])))}
	vkCall5(r.dev.dp.updateDescriptorSets, r.dev.dev, 7, uintptr(unsafe.Pointer(&r.scWrites[0])), 0, 0)
	return ds, nil
}

func (r *Renderer) encodeTBDRLayerOp(mainTex *vkTex, p *gpu.RDGPass, sc *scene.GPUScene, plan *gpu.RDGPlan, psos *corePSOs, scale float32, partialDirty bool, stats *gpu.FrameStats) {
	if r.curTBDRTier < 0 {
		return
	}
	alpha, cf, isMask := float32(1), [4]float32{}, false
	if p.LayerOpIdx >= 0 && int(p.LayerOpIdx) < len(sc.LayerOps) {
		op := sc.LayerOps[p.LayerOpIdx]
		alpha, cf, isMask = min(max(op.Opacity, 0), 1), op.ColorFilter, op.Kind == scene.LayerOpMaskBegin
	}
	cmd := r.activeSlot.cmd
	_, zt := r.store.ensureFallbacks()
	if p.Kind == gpu.RDGPassLayerPush {
		r.ensureMainTarget(mainTex, sc, partialDirty, stats)
		r.curLayerDepth++
		ds := min(r.curLayerDepth, r.curTBDRNumAtts-1)
		if p.TargetIdx >= 0 && int(p.TargetIdx) < len(r.targetSlots) {
			r.targetSlots[p.TargetIdx] = uint8(ds)
		}
		ox, oy := max(int(math.Floor(p.CopyROI.X*float64(scale))), 0), max(int(math.Floor(p.CopyROI.Y*float64(scale))), 0)
		cw := min(max(int(math.Ceil(p.CopyROI.W*float64(scale))), 1), mainTex.w-ox)
		ch := min(max(int(math.Ceil(p.CopyROI.H*float64(scale))), 1), mainTex.h-oy)
		if cw <= 0 || ch <= 0 {
			return
		}
		r.emitTBDRSelfBarrier(cmd, vkPipelineStage2FragmentShaderBit|vkPipelineStage2ColorAttOutputBit, vkAccess2InputAttachmentReadBit|vkAccess2ColorAttachmentWriteBit, vkPipelineStage2ColorAttOutputBit, vkAccess2ColorAttachmentReadBit|vkAccess2ColorAttachmentWriteBit)
		tbdrDS, err := r.writeTBDRLayerDS(mainTex, zt.view, zt.view)
		if err != nil {
			return
		}
		r.setTBDRWriteSlot(cmd, ds)
		r.setScissor(cmd, int32(ox), int32(oy), uint32(cw), uint32(ch))
		r.sc.sets[0] = tbdrDS
		r.sc.gop = groupOpUniformsGPU{Rect: [4]float32{float32(ox), float32(oy), float32(cw), float32(ch)}, VPW: float32(mainTex.w), VPH: float32(mainTex.h)}
		r.bindAndPush(cmd, vkPipelineBindPointGraphics, r.dev.plLayerTBDR, psos.tbdr[r.curTBDRTier].push[ds], 1, vkShaderStageVertexBit|vkShaderStageFragmentBit, unsafe.Pointer(&r.sc.gop), unsafe.Sizeof(r.sc.gop))
		vkCall5NoPtr(r.dev.dp.cmdDraw, cmd, 4, 1, 0, 0)
		r.setScissor(cmd, 0, 0, uint32(r.width), uint32(r.height))
		stats.Draws++
		return
	}
	if p.Kind == gpu.RDGPassLayerPop && r.curLayerDepth > 0 {
		r.curLayerDepth--
	}
	if isMask {
		return
	}
	r.ensureMainTarget(mainTex, sc, partialDirty, stats)
	ox, oy := max(int(math.Floor(p.CopyROI.X*float64(scale))), 0), max(int(math.Floor(p.CopyROI.Y*float64(scale))), 0)
	cw := min(max(int(math.Ceil(p.CopyROI.W*float64(scale))), 1), mainTex.w-ox)
	ch := min(max(int(math.Ceil(p.CopyROI.H*float64(scale))), 1), mainTex.h-oy)
	if cw <= 0 || ch <= 0 {
		return
	}
	dstSlot := uint32(0)
	if p.DstTargetIdx >= 0 && int(p.DstTargetIdx) < len(plan.Targets) && plan.Targets[p.DstTargetIdx].Memoryless {
		dstSlot = r.slotAt(p.DstTargetIdx, uint32(min(r.curLayerDepth, r.curTBDRNumAtts-1)))
	}
	srcSlot := r.slotAt(p.TargetIdx, uint32(min(r.curLayerDepth+1, r.curTBDRNumAtts-1)))
	var maskSlot uint32
	if p.Mask != scene.MaskNone {
		maskSlot = r.slotAt(p.SecondaryTargetIdx, 0)
	}
	r.emitTBDRSelfBarrier(cmd, vkPipelineStage2ColorAttOutputBit, vkAccess2ColorAttachmentWriteBit, vkPipelineStage2FragmentShaderBit|vkPipelineStage2ColorAttOutputBit, vkAccess2InputAttachmentReadBit|vkAccess2ColorAttachmentReadBit|vkAccess2ColorAttachmentWriteBit)
	tbdrDS, err := r.writeTBDRLayerDS(mainTex, zt.view, zt.view)
	if err != nil {
		return
	}
	r.setTBDRWriteSlot(cmd, int(dstSlot))
	r.setScissor(cmd, int32(ox), int32(oy), uint32(cw), uint32(ch))
	r.sc.sets[0] = tbdrDS
	r.sc.gop = groupOpUniformsGPU{
		Rect:        [4]float32{float32(ox), float32(oy), float32(cw), float32(ch)},
		ColorFilter: cf,
		VPW:         float32(mainTex.w), VPH: float32(mainTex.h), Alpha: alpha,
		BlendMode: uint32(p.Blend), MaskMode: uint32(p.Mask),
		DstOffX: dstSlot, DstOffY: srcSlot, PadU: maskSlot,
	}
	r.bindAndPush(cmd, vkPipelineBindPointGraphics, r.dev.plLayerTBDR, psos.tbdr[r.curTBDRTier].pop[dstSlot], 1, vkShaderStageVertexBit|vkShaderStageFragmentBit, unsafe.Pointer(&r.sc.gop), unsafe.Sizeof(r.sc.gop))
	vkCall5NoPtr(r.dev.dp.cmdDraw, cmd, 4, 1, 0, 0)
	r.setScissor(cmd, 0, 0, uint32(r.width), uint32(r.height))
	stats.Draws++
}

func (r *Renderer) encodeTBDRScratchPop(mainTex *vkTex, p *gpu.RDGPass, sc *scene.GPUScene, plan *gpu.RDGPlan, psos *corePSOs, scale float32, seq uint64, partialDirty bool, stats *gpu.FrameStats) {
	alpha, cf := float32(1), [4]float32{}
	if p.LayerOpIdx >= 0 && int(p.LayerOpIdx) < len(sc.LayerOps) {
		if op := sc.LayerOps[p.LayerOpIdx]; op.Kind == scene.LayerOpMaskBegin {
			return
		} else {
			alpha, cf = min(max(op.Opacity, 0), 1), op.ColorFilter
		}
	}
	var srcTex *vkTex
	atlasRect := p.AtlasSlotRect
	if bt := r.blurTexForTarget(p.TargetIdx, seq); bt != nil {
		vw, vh := bt.validW, bt.validH
		if vw <= 0 || vh <= 0 {
			vw, vh = bt.w, bt.h
		}
		srcTex, atlasRect = bt, geom.RectF{W: float64(vw), H: float64(vh)}
	} else if rt := r.perGroupTexForTarget(p.TargetIdx, seq); p.UseScissoredPerGroup && rt != nil {
		vw, vh := rt.validW, rt.validH
		if vw <= 0 || vh <= 0 {
			vw, vh = int(plan.Targets[p.TargetIdx].Width), int(plan.Targets[p.TargetIdx].Height)
		}
		srcTex, atlasRect = rt, geom.RectF{W: float64(vw), H: float64(vh)}
	} else {
		srcTex = &r.scratchTex
	}
	if srcTex == nil || srcTex.img == 0 {
		return
	}
	_, zt := r.store.ensureFallbacks()
	maskTex, maskRect := &zt, p.MaskSlotRect
	if p.Mask != scene.MaskNone && p.SecondaryTargetIdx >= 0 {
		if mt := r.perGroupTexForTarget(p.SecondaryTargetIdx, seq); int(p.SecondaryTargetIdx) < len(r.targetPerGroup) && r.targetPerGroup[p.SecondaryTargetIdx] && mt != nil {
			vw, vh := mt.validW, mt.validH
			if vw <= 0 || vh <= 0 {
				vw, vh = int(plan.Targets[p.SecondaryTargetIdx].Width), int(plan.Targets[p.SecondaryTargetIdx].Height)
			}
			maskTex, maskRect = mt, geom.RectF{W: float64(vw), H: float64(vh)}
		} else if r.scratchTex.img != 0 {
			maskTex = &r.scratchTex
		}
	}
	if srcTex.layout != vkImageLayoutShaderReadOnlyOptimal || (maskTex != &zt && maskTex.layout != vkImageLayoutShaderReadOnlyOptimal) {
		r.closeMainTarget()
		r.transitionTex(srcTex, vkImageLayoutShaderReadOnlyOptimal, vkPipelineStage2FragmentShaderBit, vkAccess2ShaderSampledReadBit)
		if maskTex != &zt {
			r.transitionTex(maskTex, vkImageLayoutShaderReadOnlyOptimal, vkPipelineStage2FragmentShaderBit, vkAccess2ShaderSampledReadBit)
		}
	}
	r.ensureMainTarget(mainTex, sc, partialDirty, stats)
	dstOffPxX, dstOffPxY := p.CopyROI.X*float64(scale), p.CopyROI.Y*float64(scale)
	roiPxW, roiPxH := max(int(math.Ceil(p.CopyROI.W*float64(scale))), 1), max(int(math.Ceil(p.CopyROI.H*float64(scale))), 1)
	ox, oy := max(int(math.Floor(dstOffPxX)), 0), max(int(math.Floor(dstOffPxY)), 0)
	cw, ch := min(roiPxW, mainTex.w-ox), min(roiPxH, mainTex.h-oy)
	if cw <= 0 || ch <= 0 {
		return
	}
	dstSlot := uint32(0)
	if p.DstTargetIdx >= 0 && int(p.DstTargetIdx) < len(plan.Targets) && plan.Targets[p.DstTargetIdx].Memoryless {
		dstSlot = r.slotAt(p.DstTargetIdx, uint32(min(r.curLayerDepth, r.curTBDRNumAtts-1)))
	}
	cmd := r.activeSlot.cmd
	r.emitTBDRSelfBarrier(cmd, vkPipelineStage2ColorAttOutputBit, vkAccess2ColorAttachmentWriteBit, vkPipelineStage2FragmentShaderBit|vkPipelineStage2ColorAttOutputBit, vkAccess2InputAttachmentReadBit|vkAccess2ColorAttachmentReadBit|vkAccess2ColorAttachmentWriteBit)
	tbdrDS, err := r.writeTBDRLayerDS(mainTex, srcTex.view, maskTex.view)
	if err != nil {
		return
	}
	r.setTBDRWriteSlot(cmd, int(dstSlot))
	r.setScissor(cmd, int32(ox), int32(oy), uint32(cw), uint32(ch))
	r.sc.sets[0] = tbdrDS
	r.sc.gop = groupOpUniformsGPU{
		[4]float32{float32(dstOffPxX), float32(dstOffPxY), float32(roiPxW), float32(roiPxH)},
		[4]float32{float32(atlasRect.X), float32(atlasRect.Y), float32(atlasRect.W), float32(atlasRect.H)},
		[4]float32{float32(maskRect.X), float32(maskRect.Y), float32(maskRect.W), float32(maskRect.H)},
		cf, float32(mainTex.w), float32(mainTex.h), alpha, uint32(p.Blend), uint32(p.Mask), dstSlot, 0, 1 << 8, 0, 0, float32(p.EffectPad), 0,
	}
	r.bindAndPush(cmd, vkPipelineBindPointGraphics, r.dev.plLayerTBDR, psos.tbdr[r.curTBDRTier].pop[dstSlot], 1, vkShaderStageVertexBit|vkShaderStageFragmentBit, unsafe.Pointer(&r.sc.gop), unsafe.Sizeof(r.sc.gop))
	vkCall5NoPtr(r.dev.dp.cmdDraw, cmd, 4, 1, 0, 0)
	r.setScissor(cmd, 0, 0, uint32(r.width), uint32(r.height))
	stats.Draws++
}

func (r *Renderer) renderTargetPass(t *vkTex, sc *scene.GPUScene, useCPU bool, p *gpu.RDGPass, slot *frameSlot, pso vkPipeline, texDS vkDescriptorSet, u frameUniformsGPU, ox, oy, tw, th float32, stats *gpu.FrameStats, res gpu.Resources) {
	u.OriginX, u.OriginY, u.TargetW, u.TargetH, u.BackdropCount = ox, oy, tw, th, r.backdropCount
	r.openDynamicRender(t, nil, vkAttachmentLoadOpClear, 0, [4]float32{}, t.w, t.h)
	r.encodeSpanRange(t, nil, nil, sc, useCPU, p, slot, pso, 0, texDS, u, false, false, 1, 0, stats, res)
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
		if p := &plan.Passes[end]; p.Kind != gpu.RDGPassMainRender || p.TargetIdx < 0 || int(p.TargetIdx) >= len(plan.Targets) || (int(p.TargetIdx) < len(r.targetPerGroup) && r.targetPerGroup[p.TargetIdx]) {
			break
		}
	}
	sTex, reallocated := r.ensureTransientTex(&r.scratchTex, maxW, maxH, r.colorFmt, vkImageUsageColorAttachmentBit|vkImageUsageSampledBit|vkImageUsageTransferSrcBit|vkImageUsageTransferDstBit)
	if reallocated {
		r.scratchCleared = false
	}
	loadOp := uint32(vkAttachmentLoadOpLoad)
	if !r.scratchCleared {
		loadOp, r.scratchCleared = vkAttachmentLoadOpClear, true
	}
	r.openDynamicRender(sTex, nil, loadOp, 0, [4]float32{}, sTex.w, sTex.h)
	u.TargetW, u.TargetH, u.BackdropCount = float32(sTex.w)/scale, float32(sTex.h)/scale, r.backdropCount
	for idx := start; idx < end; idx++ {
		p, sr := &plan.Passes[idx], plan.Targets[plan.Passes[idx].TargetIdx].TempSlotRect
		var sciss *vkRect2D
		if sr.W > 0 && sr.H > 0 {
			x0, y0 := max(int32(math.Floor(sr.X)), 0), max(int32(math.Floor(sr.Y)), 0)
			if x1, y1 := min(int32(math.Ceil(sr.X+sr.W)), int32(sTex.w)), min(int32(math.Ceil(sr.Y+sr.H)), int32(sTex.h)); x1 > x0 && y1 > y0 {
				srPx := vkRect2D{vkOffset2D{x0, y0}, vkExtent2D{uint32(x1 - x0), uint32(y1 - y0)}}
				sciss = &srPx
				r.setScissor(slot.cmd, x0, y0, uint32(x1-x0), uint32(y1-y0))
			}
		}
		u.OriginX, u.OriginY, u.DstOffX, u.DstOffY = float32(p.CopyROI.X), float32(p.CopyROI.Y), float32(sr.X)/scale, float32(sr.Y)/scale
		r.encodeSpanRange(sTex, sciss, nil, sc, useCPU, p, slot, psos.unifiedNoDepth, 0, texDS, u, false, false, 1, 0, stats, res)
	}
	vkCall1(r.dev.dp.cmdEndRendering, slot.cmd)
	return end - 1
}

func (r *Renderer) resolveTargetTex(tgtIdx int32, mainTex *vkTex, seq uint64) (*vkTex, geom.RectF) {
	if tgtIdx >= 0 && int(tgtIdx) < len(r.targetROI) {
		if int(tgtIdx) < len(r.targetPerGroup) && r.targetPerGroup[tgtIdx] {
			if rt := r.perGroupTexForTarget(tgtIdx, seq); rt != nil {
				return rt, r.targetROI[tgtIdx]
			}
		}
		if r.scratchTex.img != 0 {
			return &r.scratchTex, r.targetROI[tgtIdx]
		}
	}
	return mainTex, geom.RectF{}
}

func (r *Renderer) encodeScratchGroupPop(mainTex *vkTex, p *gpu.RDGPass, sc *scene.GPUScene, plan *gpu.RDGPlan, psos *corePSOs, scale float32, seq uint64, stats *gpu.FrameStats) {
	alpha, cf := float32(1), [4]float32{}
	if p.LayerOpIdx >= 0 && int(p.LayerOpIdx) < len(sc.LayerOps) {
		if op := sc.LayerOps[p.LayerOpIdx]; op.Kind == scene.LayerOpMaskBegin {
			return
		} else {
			alpha, cf = min(max(op.Opacity, 0), 1), op.ColorFilter
		}
	}
	dstTex, parentROI := r.resolveTargetTex(p.DstTargetIdx, mainTex, seq)
	if dstTex == mainTex {
		if !r.mainOpened {
			r.ensureMainTarget(mainTex, sc, false, stats)
		}
		r.closeMainTarget()
	}
	var srcTex *vkTex
	atlasRect := p.AtlasSlotRect
	if bt := r.blurTexForTarget(p.TargetIdx, seq); bt != nil {
		vw, vh := bt.validW, bt.validH
		if vw <= 0 || vh <= 0 {
			vw, vh = bt.w, bt.h
		}
		srcTex, atlasRect = bt, geom.RectF{W: float64(vw), H: float64(vh)}
	} else if rt := r.perGroupTexForTarget(p.TargetIdx, seq); p.UseScissoredPerGroup && rt != nil {
		vw, vh := rt.validW, rt.validH
		if vw <= 0 || vh <= 0 {
			vw, vh = int(plan.Targets[p.TargetIdx].Width), int(plan.Targets[p.TargetIdx].Height)
		}
		srcTex, atlasRect = rt, geom.RectF{W: float64(vw), H: float64(vh)}
	} else {
		srcTex = &r.scratchTex
	}
	if srcTex == nil || srcTex.img == 0 {
		return
	}
	r.transitionTex(srcTex, vkImageLayoutShaderReadOnlyOptimal, vkPipelineStage2FragmentShaderBit, vkAccess2ShaderSampledReadBit)
	_, zt := r.store.ensureFallbacks()
	maskTex, maskRect := &zt, p.MaskSlotRect
	if p.Mask != scene.MaskNone && p.SecondaryTargetIdx >= 0 {
		if mt := r.perGroupTexForTarget(p.SecondaryTargetIdx, seq); int(p.SecondaryTargetIdx) < len(r.targetPerGroup) && r.targetPerGroup[p.SecondaryTargetIdx] && mt != nil {
			vw, vh := mt.validW, mt.validH
			if vw <= 0 || vh <= 0 {
				vw, vh = int(plan.Targets[p.SecondaryTargetIdx].Width), int(plan.Targets[p.SecondaryTargetIdx].Height)
			}
			maskTex, maskRect = mt, geom.RectF{W: float64(vw), H: float64(vh)}
			r.transitionTex(maskTex, vkImageLayoutShaderReadOnlyOptimal, vkPipelineStage2FragmentShaderBit, vkAccess2ShaderSampledReadBit)
		} else if r.scratchTex.img != 0 {
			maskTex = &r.scratchTex
			r.transitionTex(maskTex, vkImageLayoutShaderReadOnlyOptimal, vkPipelineStage2FragmentShaderBit, vkAccess2ShaderSampledReadBit)
		}
	}
	dstOffPxX, dstOffPxY := p.CopyROI.X*float64(scale), p.CopyROI.Y*float64(scale)
	if dstTex != mainTex && p.DstTargetIdx >= 0 {
		dstOffPxX, dstOffPxY = (p.CopyROI.X-parentROI.X)*float64(scale), (p.CopyROI.Y-parentROI.Y)*float64(scale)
		if dstTex == &r.scratchTex && int(p.DstTargetIdx) < len(plan.Targets) {
			sr := plan.Targets[p.DstTargetIdx].TempSlotRect
			dstOffPxX, dstOffPxY = dstOffPxX+sr.X, dstOffPxY+sr.Y
		}
	}
	roiPxW, roiPxH := max(int(math.Ceil(p.CopyROI.W*float64(scale))), 1), max(int(math.Ceil(p.CopyROI.H*float64(scale))), 1)
	ox, oy := max(int(math.Floor(dstOffPxX)), 0), max(int(math.Floor(dstOffPxY)), 0)
	cw, ch := min(roiPxW, dstTex.w-ox), min(roiPxH, dstTex.h-oy)
	if cw <= 0 || ch <= 0 {
		return
	}
	dstCopy, pso := &zt, psos.layerNormal
	if p.Blend != scene.BlendNormal && (r.isOffscreen || dstTex != mainTex || r.swap.canTransferSrc) {
		pso = psos.layerBlend
		dstCopy, _ = r.ensureTransientTex(&r.dstCopyTex, cw, ch, r.colorFmt, vkImageUsageTransferDstBit|vkImageUsageSampledBit)
		r.copyTexRect(dstTex, dstCopy, int32(ox), int32(oy), int32(cw), int32(ch))
		r.transitionTex(dstCopy, vkImageLayoutShaderReadOnlyOptimal, vkPipelineStage2FragmentShaderBit, vkAccess2ShaderSampledReadBit)
	}
	layerDS, err := r.allocDSChunk(r.activeDS, &r.activeDS.layer, r.dev.dslLayer, 32, 3, 0, 1)
	if err != nil {
		return
	}
	r.sc.sets[0] = layerDS
	r.writeImageBindings(r.sc.sets[0], 3, [4]vkImageView{srcTex.view, maskTex.view, dstCopy.view}, 0)
	r.openDynamicRender(dstTex, nil, vkAttachmentLoadOpLoad, 0, [4]float32{}, dstTex.w, dstTex.h)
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

func (r *Renderer) dispatchBlurPass(srcTex, dstTex *vkTex, slot *frameSlot, ox, oy, srcW, srcH, dstW, dstH int32, radPx float32, roi, layerBounds geom.RectF, progDir [2]float32, progStart float32) {
	r.transitionTex(srcTex, vkImageLayoutShaderReadOnlyOptimal, vkPipelineStage2ComputeShaderBit, vkAccess2ShaderSampledReadBit)
	r.transitionTex(dstTex, vkImageLayoutGeneral, vkPipelineStage2ComputeShaderBit, vkAccess2ShaderStorageWriteBit)
	blurDS, err := r.allocDSChunk(r.activeDS, &r.activeDS.blur, r.dev.dslBlur, 16, 1, 1, 1)
	if err != nil {
		return
	}
	r.sc.sets[0] = blurDS
	r.writeImageBindings(r.sc.sets[0], 2, [4]vkImageView{srcTex.view, dstTex.view}, 1<<1)
	r.sc.bp = blurParamsGPU{
		ROIOriginPx:   [2]int32{ox, oy},
		SrcSizePx:     [2]int32{srcW, srcH},
		DstSizePx:     [2]int32{dstW, dstH},
		RadiusPx:      radPx,
		ProgStartFrac: progStart,
		CopyROI:       [4]float32{float32(roi.X), float32(roi.Y), float32(roi.W), float32(roi.H)},
		LayerBounds:   [4]float32{float32(layerBounds.X), float32(layerBounds.Y), float32(layerBounds.W), float32(layerBounds.H)},
		ProgDir:       progDir,
	}
	r.bindAndPush(slot.cmd, vkPipelineBindPointCompute, r.dev.plBlur, r.dev.psoROIBlur, 1, vkShaderStageComputeBit, unsafe.Pointer(&r.sc.bp), unsafe.Sizeof(r.sc.bp))
	vkCall4(r.dev.dp.cmdDispatch, slot.cmd, uintptr((dstW+15)/16), uintptr((dstH+15)/16), 1)
	r.transitionTex(dstTex, vkImageLayoutShaderReadOnlyOptimal, vkPipelineStage2FragmentShaderBit|vkPipelineStage2ComputeShaderBit, vkAccess2ShaderSampledReadBit)
}

func (r *Renderer) encodeROIBlur(mainTex *vkTex, sc *scene.GPUScene, plan *gpu.RDGPlan, slot *frameSlot, td gpu.RDGTargetDesc, p *gpu.RDGPass, scale float32, seq uint64) {
	roi := p.CopyROI
	if roi.W <= 0 || roi.H <= 0 {
		roi = td.TempSlotRect
	}
	layerBounds := p.LayerBounds
	if layerBounds.W <= 0 || layerBounds.H <= 0 {
		layerBounds = roi
	}
	srcTex := mainTex
	ox, oy := int32(math.Floor(roi.X*float64(scale))), int32(math.Floor(roi.Y*float64(scale)))
	srcW, srcH := max(int32(td.Width), 1), max(int32(td.Height), 1)
	isPopBlur := false
	if p.SecondaryTargetIdx >= 0 && int(p.SecondaryTargetIdx) < len(plan.Targets) {
		if plan.Targets[p.SecondaryTargetIdx].Memoryless {
			if sl := int(r.slotAt(p.SecondaryTargetIdx, 0)); sl > 0 && sl-1 < len(r.tbdrTex) && r.tbdrTex[sl-1].img != 0 {
				srcTex = &r.tbdrTex[sl-1]
			}
		} else if b2 := r.blurTexForTarget(p.SecondaryTargetIdx, seq); b2 != nil {
			srcTex, ox, oy = b2, 0, 0
			if b2.validW > 0 && b2.validH > 0 {
				srcW, srcH = int32(b2.validW), int32(b2.validH)
			}
		} else if pgt := r.perGroupTexForTarget(p.SecondaryTargetIdx, seq); pgt != nil {
			srcTex, ox, oy = pgt, 0, 0
		} else if r.scratchTex.img != 0 {
			sr := plan.Targets[p.SecondaryTargetIdx].TempSlotRect
			srcTex, ox, oy = &r.scratchTex, int32(math.Floor(sr.X)), int32(math.Floor(sr.Y))
		}
		if p.LayerOpIdx >= 0 && int(p.LayerOpIdx) < len(sc.LayerOps) && sc.LayerOps[p.LayerOpIdx].Kind != scene.LayerOpBackdrop {
			isPopBlur = true
		}
	}
	radPx, ds := p.BlurRadius*scale, int32(1)
	for radPx > 4.5*float32(ds) && ds < 8 {
		ds *= 2
	}
	tgtW, tgtH := max(int32(td.Width), 1), max(int32(td.Height), 1)
	dstW, dstH := max((tgtW+ds-1)/ds, 1), max((tgtH+ds-1)/ds, 1)
	bTex := r.allocBlurTex(p.TargetIdx, int(dstW), int(dstH), seq)
	if bTex == nil || bTex.img == 0 {
		return
	}
	r.dispatchBlurPass(srcTex, bTex, slot, ox, oy, srcW, srcH, dstW, dstH, radPx, roi, layerBounds, p.ProgDir, p.ProgStartFrac)
	// Multi-pass separable refinement when radius exceeds single 8x-downsampled 9-tap reach (36 px).
	for rem := radPx / float32(ds); rem > 4.5; {
		halfR := min(rem, 9.0) * 0.5
		rem -= 9.0
		pingTex, _ := r.ensureTransientTex(&r.blurPingTex, int(dstW), int(dstH), vkFormatR8G8B8A8Unorm, vkImageUsageSampledBit|vkImageUsageStorageBit)
		if pingTex == nil || pingTex.img == 0 {
			break
		}
		r.dispatchBlurPass(bTex, pingTex, slot, 0, 0, dstW, dstH, dstW, dstH, halfR, roi, layerBounds, p.ProgDir, p.ProgStartFrac)
		r.dispatchBlurPass(pingTex, bTex, slot, 0, 0, dstW, dstH, dstW, dstH, halfR, roi, layerBounds, p.ProgDir, p.ProgStartFrac)
	}
	if !isPopBlur && r.backdropCount < 7 && r.nextTexIdx < maxBoundTextures {
		r.backdropCount++
		idx := r.nextTexIdx
		r.nextTexIdx++
		r.boundTexs[idx] = bTex.view
		r.texMetasHost[r.backdropCount] = texMetaGPU{
			TexIdx:   uint32(idx),
			UVTexIdx: uint32(dstW),
			VTexIdx:  uint32(dstH),
			ROIRect:  [4]float32{float32(roi.X), float32(roi.Y), float32(roi.W), float32(roi.H)},
		}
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
	if r.ensureTransientTexVal(&ert.tex, w, h, r.colorFmt, vkImageUsageColorAttachmentBit|vkImageUsageSampledBit|vkImageUsageTransferSrcBit|vkImageUsageTransferDstBit) == 0 {
		return
	}
	ert.w, ert.h = w, h
	if exportOnly := p.LayerOpIdx >= 0 && int(p.LayerOpIdx) < len(sc.LayerOps) && sc.LayerOps[p.LayerOpIdx].ExportOnly; exportOnly && p.SpanCount > 0 {
		r.renderTargetPass(&ert.tex, sc, useCPU, p, slot, psos.unifiedNoDepth, texDS, u, float32(p.CopyROI.X), float32(p.CopyROI.Y), float32(w)/u.Scale, float32(h)/u.Scale, stats, res)
	} else if r.isOffscreen || r.swap.canTransferSrc {
		if !r.mainOpened {
			r.ensureMainTarget(mainTex, sc, partialDirty, stats)
		}
		r.closeMainTarget()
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
	retireVal := r.timelineVal.Load() + 1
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
			_, bindID := scene.ResolveCustomItem(sc, uint32(i))
			if int(bindID) > 0 && int(bindID) < len(sc.CustomBindings) && res.Textures != nil {
				for _, tid := range sc.CustomBindings[bindID].Tex {
					if tid != 0 {
						if ext, ok := r.store.ensureExternal(res.Textures, tid, seq); ok {
							r.addWaitSem(ext.syncSem, ext.syncVal)
							res.Textures.RetireOnFence(tid, retireVal)
						}
					}
				}
			}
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
			tf = uint32(bool2Int(tex.fmt == vkFormatR8Unorm)) << 1
		} else if ext, ok := r.store.ensureExternal(res.Textures, pid, seq); ok {
			tex, texUV, texV = ext.tex, ext.texUV, ext.texV
			r.addWaitSem(ext.syncSem, ext.syncVal)
			res.Textures.RetireOnFence(pid, retireVal)
			if ext.fmt == gpu.TexFormatI420 && texUV.view != 0 && texV.view != 0 {
				tf = (1 << 6) | [3]uint32{0, 1 << 3, 1 << 4}[min(int(ext.cs), 2)] | uint32(bool2Int(ext.rng == gpu.YCbCrRangeFull))<<5
			} else if ext.fmt == gpu.TexFormatNV12 && texUV.view != 0 {
				tf = (1 << 2) | [3]uint32{0, 1 << 3, 1 << 4}[min(int(ext.cs), 2)] | uint32(bool2Int(ext.rng == gpu.YCbCrRangeFull))<<5
			}
		}
		if tex.view == 0 {
			continue
		}
		mIdx := r.nextMetaIdx
		r.nextMetaIdx++
		r.texMetasHost[mIdx] = texMetaGPU{TexIdx: pushTex(tex.view), UVTexIdx: pushTex(texUV.view), Flags: tf, VTexIdx: pushTex(texV.view)}
		if slotMap[pid] == 0 {
			slot.texSlotClear = append(slot.texSlotClear, pid)
		}
		slotMap[pid] = [2]uint16{(slotMap[pid] & 0xFF00) | uint16(mIdx), (slotMap[pid] & 0x00FF) | (uint16(mIdx) << 8)}[bool2Int(isExt)]
	}
	if slot.texMetas.ptr != nil {
		copy(unsafe.Slice((*texMetaGPU)(slot.texMetas.ptr), 64), r.texMetasHost[:])
	}
}

func (r *Renderer) uploadScenePools(sc *scene.GPUScene, dirtyRects []geom.RectF, slot *frameSlot, seq uint64, stats *gpu.FrameStats) {
	r.dirtyHost = r.dirtyHost[:0]
	for _, dr := range dirtyRects {
		r.dirtyHost = append(r.dirtyHost, [4]float32{float32(dr.X), float32(dr.Y), float32(dr.W), float32(dr.H)})
	}
	pr := r.patchRing[r.curSlot][:0]
	for i := range sc.Patches {
		pr = append(pr, sc.Patches[i].Slot)
	}
	r.patchRing[r.curSlot] = pr
	r.patchSeq[r.curSlot] = seq
	r.dirtyItemRing[r.curSlot] = append(r.dirtyItemRing[r.curSlot][:0], sc.DirtyItemRanges...)
	r.dirtyGlyphRing[r.curSlot] = append(r.dirtyGlyphRing[r.curSlot][:0], sc.DirtyGlyphRanges...)
	r.slotStoreVer[r.curSlot] = sc.StoreVersion
	r.slotFullDirty[r.curSlot] = sc.FullPoolDirty

	if sc.SnapGen != 0 && sc.SnapGen != r.lastSnapGen {
		r.lastSnapGen = sc.SnapGen
		r.snapEpoch++
	}
	curveCount := len(sc.CurveShapes) + len(sc.CurveSegs) + len(sc.CurveBands) + len(sc.CurveIndices)
	sizesMatch := slot.items.capBytes >= uint64(len(sc.Items))*uint64(unsafe.Sizeof(scene.Item{})) &&
		slot.bounds.capBytes >= uint64(len(sc.Bounds))*uint64(unsafe.Sizeof(scene.CullBounds{})) &&
		slot.glyphInsts.capBytes >= uint64(len(sc.Glyphs))*uint64(unsafe.Sizeof(scene.GlyphInst{})) &&
		slot.uploadedGMetrics <= len(sc.GlyphMetrics) &&
		slot.uploadedCurves == curveCount &&
		(sc.CurveVersion == 0 || sc.CurveVersion == slot.uploadedCurveVer) &&
		(sc.MetricVersion == 0 || sc.MetricVersion == slot.uploadedMetricVer) &&
		(sc.BrushVersion == 0 || sc.BrushVersion == slot.uploadedBrushVer)
	needFullForVer := sc.FullPoolDirty
	if !needFullForVer {
		for k := range maxInFlight {
			if (r.slotStoreVer[k] > slot.uploadedStoreVer || r.patchSeq[k] > slot.uploadedFrameSeq) && r.slotFullDirty[k] {
				needFullForVer = true
				break
			}
		}
	}
	storeSynced := sc.StoreVersion != 0 &&
		!needFullForVer &&
		!slot.sceneDirty &&
		slot.uploadedStoreVer != 0 &&
		sc.StoreVersion >= slot.uploadedStoreVer &&
		sc.StoreVersion-slot.uploadedStoreVer <= maxInFlight &&
		seq > slot.uploadedFrameSeq &&
		seq-slot.uploadedFrameSeq <= maxInFlight &&
		sizesMatch
	sameSnap := !storeSynced &&
		sc.StoreVersion == 0 &&
		sc.SnapGen != 0 &&
		!slot.sceneDirty &&
		slot.uploadedEpoch == r.snapEpoch &&
		seq > slot.uploadedFrameSeq &&
		seq-slot.uploadedFrameSeq <= maxInFlight &&
		slot.uploadedItems == len(sc.Items) &&
		slot.uploadedBounds == len(sc.Bounds) &&
		slot.uploadedGlyphs == len(sc.Glyphs) &&
		sizesMatch &&
		slot.uploadedBrushes == len(sc.Brushes) &&
		slot.uploadedStops == len(sc.GradStops)

	d, cmd := r.dev, slot.cmd
	var uploaded uint64
	if storeSynced {
		for k := range maxInFlight {
			if r.slotStoreVer[k] > slot.uploadedStoreVer {
				uploaded += uploadHostSliceRanges(d, cmd, slot, &slot.items, sc.Items, r.dirtyItemRing[k])
				uploaded += uploadHostSliceRanges(d, cmd, slot, &slot.bounds, sc.Bounds, r.dirtyItemRing[k])
				uploaded += uploadHostSliceRanges(d, cmd, slot, &slot.glyphInsts, sc.Glyphs, r.dirtyGlyphRing[k])
			}
			if r.patchSeq[k] > slot.uploadedFrameSeq {
				uploaded += patchHostSlice(d, cmd, slot, &slot.items, sc.Items, r.patchRing[k])
				uploaded += patchHostSlice(d, cmd, slot, &slot.bounds, sc.Bounds, r.patchRing[k])
			}
		}
		if sc.StoreVersion > slot.uploadedStoreVer {
			if len(sc.Brushes) > 0 {
				uploaded += uploadHostSlice(d, cmd, slot, &slot.brushes, sc.Brushes)
			}
			if len(sc.GradStops) > 0 {
				uploaded += uploadHostSlice(d, cmd, slot, &slot.gradStops, sc.GradStops)
			}
		}
		if len(sc.GlyphMetrics) > slot.uploadedGMetrics {
			start := uint32(slot.uploadedGMetrics)
			cnt := uint32(len(sc.GlyphMetrics) - slot.uploadedGMetrics)
			uploaded += uploadHostSliceRanges(d, cmd, slot, &slot.glyphMetrics, sc.GlyphMetrics, []scene.PoolRange{{Start: start, Count: cnt}})
			slot.uploadedGMetrics = len(sc.GlyphMetrics)
		}
		slot.uploadedStoreVer = sc.StoreVersion
		slot.uploadedFrameSeq = seq
		slot.uploadedCurveVer = sc.CurveVersion
		slot.uploadedMetricVer = sc.MetricVersion
		slot.uploadedBrushVer = sc.BrushVersion
		slot.uploadedItems = len(sc.Items)
		slot.uploadedBounds = len(sc.Bounds)
		slot.uploadedGlyphs = len(sc.Glyphs)
		slot.uploadedBrushes = len(sc.Brushes)
		slot.uploadedStops = len(sc.GradStops)
	} else if sameSnap {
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
		if sc.SnapGen != 0 || sc.StoreVersion != 0 {
			slot.uploadedEpoch = r.snapEpoch
			slot.uploadedFrameSeq = seq
			slot.uploadedStoreVer = sc.StoreVersion
			slot.uploadedCurveVer = sc.CurveVersion
			slot.uploadedMetricVer = sc.MetricVersion
			slot.uploadedBrushVer = sc.BrushVersion
			slot.uploadedItems = len(sc.Items)
			slot.uploadedBounds = len(sc.Bounds)
			slot.uploadedGlyphs = len(sc.Glyphs)
			slot.uploadedGMetrics = len(sc.GlyphMetrics)
			slot.uploadedCurves = curveCount
			slot.uploadedBrushes = len(sc.Brushes)
			slot.uploadedStops = len(sc.GradStops)
		} else {
			slot.uploadedEpoch, slot.uploadedStoreVer, slot.uploadedCurveVer, slot.uploadedMetricVer, slot.uploadedBrushVer = 0, 0, 0, 0, 0
		}
	}
	// Transforms / Clips / Params: epoch dirty-range contract (gfx/scene/gpuscene.go).
	// PatchRec is never uploaded: patched Items/Bounds slots were copied above.
	r.poolSync.Record(sc)
	uploaded += uploadPool(r, d, cmd, slot, &slot.xforms, sc, gpu.PoolSyncTransforms, sc.Transforms) +
		uploadPool(r, d, cmd, slot, &slot.clips, sc, gpu.PoolSyncClips, sc.Clips) +
		uploadPool(r, d, cmd, slot, &slot.params, sc, gpu.PoolSyncParams, sc.Params)
	r.poolSync.Commit(&slot.pools, sc)
	uploaded += uploadHostSlice(d, cmd, slot, &slot.dirtyRects, r.dirtyHost)
	stats.UploadedBytes += uploaded
}

// uploadPool uploads one epoch-tracked pool into slot buffer b: only the union of
// the dirty ranges this slot missed, or the whole pool when PoolSync requires it.
func uploadPool[T any](r *Renderer, d *Device, cmd vkCommandBuffer, slot *frameSlot, b *vkBufferMem, sc *scene.GPUScene, k gpu.PoolSyncKind, s []T) uint64 {
	var z T
	bufReset := b.buf == 0 || b.capBytes < uint64(len(s))*uint64(unsafe.Sizeof(z))
	if full, rgs := r.poolSync.Plan(&slot.pools, sc, k, bufReset); !full {
		return uploadHostSliceRanges(d, cmd, slot, b, s, rgs)
	}
	return uploadHostSlice(d, cmd, slot, b, s)
}

func (r *Renderer) prepareSpansAndCull(sc *scene.GPUScene, dirtyRects []geom.RectF, useCPU bool, slot *frameSlot, nItems, nSpans uint32, vpW, vpH float32, stats *gpu.FrameStats) {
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
		r.cpuCull.Build(sc, dirtyRects, geom.RectF{W: float64(vpW), H: float64(vpH)}, &r.drawList)
		uploadHostSlice(d, cmd, slot, &slot.visAllIds, r.drawList.DrawIndices)
		uploadHostSlice(d, cmd, slot, &slot.visOpqIds, r.drawList.OpaqueIndices)
		stats.Instances = uint32(len(r.drawList.DrawIndices))
		return
	}
	nChunks := max(uint64(len(r.chunksHost)), 1)
	var spanSum uint64
	for i := range r.spansHost {
		spanSum += uint64(r.spansHost[i].ItemCount)
	}
	visAllCap := max(uint64(len(sc.Items)+len(sc.Glyphs)), spanSum+uint64(len(sc.Glyphs)))
	visOpqCap := max(uint64(nItems), spanSum)
	if slot.cullCounts.ensureDeviceLocal(d, nChunks*8, vkBufferUsageStorageBufferBit) || slot.cullOffsets.ensureDeviceLocal(d, nChunks*8, vkBufferUsageStorageBufferBit) ||
		slot.visAllIds.ensureDeviceLocal(d, max(visAllCap*4, 64), vkBufferUsageStorageBufferBit) ||
		slot.visOpqIds.ensureDeviceLocal(d, max(visOpqCap*4, 64), vkBufferUsageStorageBufferBit) ||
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

func (r *Renderer) encodeSpanRange(targetTex *vkTex, targetScissor *vkRect2D, mainTex *vkTex, sc *scene.GPUScene, useCPU bool, p *gpu.RDGPass, slot *frameSlot, uniPSO, ezPSO vkPipeline, texDS vkDescriptorSet, uni frameUniformsGPU, useDepth, partialDirty bool, numAtts, activeSlot int, stats *gpu.FrameStats, res gpu.Resources) {
	bindMain := func(pso vkPipeline) {
		r.sc.sets[0], r.sc.sets[1], r.sc.uni = slot.sceneDS, texDS, uni
		r.bindAndPush(slot.cmd, vkPipelineBindPointGraphics, r.dev.plScene, pso, 2, vkShaderStageVertexBit|vkShaderStageFragmentBit|vkShaderStageComputeBit, unsafe.Pointer(&r.sc.uni), unsafe.Sizeof(r.sc.uni))
	}
	startSpan, endSpan := int(p.SpanStart), int(p.SpanStart+p.SpanCount)
	if endSpan == startSpan && len(sc.Spans) == 0 && len(sc.Items) > 0 {
		endSpan = 1
	}
	drawOne := func(activeScissor *vkRect2D) {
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
				if isEZ || !useCPU || !r.hasCustomItems || res.Materials == nil {
					if useCPU {
						vkCall5NoPtr(r.dev.dp.cmdDraw, slot.cmd, 4, uintptr(cnt), 0, uintptr(base))
					} else {
						vkCall5NoPtr(r.dev.dp.cmdDrawIndirect, slot.cmd, uintptr(slot.indArgs.buf), uintptr(uint64(spIdx*2+bool2Int(isEZ))*16), 1, 16)
					}
					stats.Draws++
					continue
				}
				// Split Pass B around KindCustom items to preserve exact painter's Z-order.
				end := min(int(base+cnt), len(r.drawList.DrawIndices))
				batchStart := int(base)
				for idx := int(base); idx < end; idx++ {
					itemIdx := r.drawList.DrawIndices[idx] & 0xFFFFF
					if int(itemIdx) >= len(sc.Items) {
						continue
					}
					if kind, _, _ := scene.UnpackItemKind(sc.Items[itemIdx].Kind); kind != scene.KindCustom {
						continue
					}
					if idx > batchStart {
						vkCall5NoPtr(r.dev.dp.cmdDraw, slot.cmd, 4, uintptr(idx-batchStart), 0, uintptr(batchStart))
						stats.Draws++
					}
					r.drawCustomItem(targetTex, activeScissor, mainTex, sc, uint32(idx), itemIdx, slot, uni, useDepth, numAtts, activeSlot, stats, res)
					bindMain(uniPSO)
					batchStart = idx + 1
				}
				if end > batchStart {
					vkCall5NoPtr(r.dev.dp.cmdDraw, slot.cmd, 4, uintptr(end-batchStart), 0, uintptr(batchStart))
					stats.Draws++
				}
			}
		}
	}
	if partialDirty && useDepth && len(r.dirtyPxRects) > 0 {
		for i := range r.dirtyPxRects {
			dr := r.dirtyPxRects[i]
			r.setScissor(slot.cmd, dr.Offset.X, dr.Offset.Y, dr.Extent.Width, dr.Extent.Height)
			drawOne(&dr)
		}
		r.setScissor(slot.cmd, 0, 0, uint32(r.width), uint32(r.height))
		return
	}
	drawOne(targetScissor)
}

func (r *Renderer) findBackdropForItem(sc *scene.GPUScene, it scene.Item) vkImageView {
	if r.backdropCount == 0 {
		return 0
	}
	xfIdx, _ := scene.UnpackXFFlags(it.XFFlags)
	if int(xfIdx) < len(sc.Transforms) {
		if sr, ok := scene.ProjectRectH(sc.Transforms[xfIdx], geom.RectF{X: float64(it.Geom[0]), Y: float64(it.Geom[1]), W: float64(it.Geom[2]), H: float64(it.Geom[3])}); ok && sr.W > 0 && sr.H > 0 {
			for bi := int(min(r.backdropCount, 7)); bi >= 1; bi-- {
				rr := r.texMetasHost[bi].ROIRect
				if float64(rr[0]) < sr.X+sr.W && float64(rr[0]+rr[2]) > sr.X && float64(rr[1]) < sr.Y+sr.H && float64(rr[1]+rr[3]) > sr.Y {
					return r.boundTexs[r.texMetasHost[bi].TexIdx]
				}
			}
		}
	}
	return r.boundTexs[r.texMetasHost[min(r.backdropCount, 7)].TexIdx]
}

func (r *Renderer) captureCustomBackdrop(targetTex *vkTex, activeScissor *vkRect2D, mainTex *vkTex, sc *scene.GPUScene, it scene.Item, slot *frameSlot, uni frameUniformsGPU, useDepth bool, activeSlot int) vkImageView {
	if targetTex == nil || targetTex.img == 0 || (targetTex == mainTex && !r.isOffscreen && !r.swap.canTransferSrc) {
		return 0
	}
	scale := max(uni.Scale, 1)
	bx, by := 0, 0
	bw, bh := max(int(math.Ceil(float64(it.Geom[2]*scale))), 1), max(int(math.Ceil(float64(it.Geom[3]*scale))), 1)
	xfIdx, _ := scene.UnpackXFFlags(it.XFFlags)
	if int(xfIdx) < len(sc.Transforms) {
		if sr, ok := scene.ProjectRectH(sc.Transforms[xfIdx], geom.RectF{X: float64(it.Geom[0]), Y: float64(it.Geom[1]), W: float64(it.Geom[2]), H: float64(it.Geom[3])}); ok && sr.W > 0 && sr.H > 0 {
			bx = max(int(math.Floor((sr.X-float64(uni.OriginX))*float64(scale))), 0)
			by = max(int(math.Floor((sr.Y-float64(uni.OriginY))*float64(scale))), 0)
			bw = max(int(math.Ceil(sr.W*float64(scale))), 1)
			bh = max(int(math.Ceil(sr.H*float64(scale))), 1)
		}
	}
	cw, ch := min(bw, targetTex.w-bx), min(bh, targetTex.h-by)
	if cw <= 0 || ch <= 0 {
		return 0
	}
	if targetTex == mainTex && r.mainOpen {
		r.closeMainTarget()
	} else {
		vkCall1(r.dev.dp.cmdEndRendering, slot.cmd)
	}
	cbTex, _ := r.ensureTransientTex(&r.customBackTex, cw, ch, r.colorFmt, vkImageUsageTransferDstBit|vkImageUsageSampledBit)
	r.copyTexRect(targetTex, cbTex, int32(bx), int32(by), int32(cw), int32(ch))
	r.transitionTex(cbTex, vkImageLayoutShaderReadOnlyOptimal, vkPipelineStage2FragmentShaderBit, vkAccess2ShaderSampledReadBit)
	if targetTex == mainTex && r.curTBDRTier >= 0 {
		var dummy gpu.FrameStats
		r.ensureMainTarget(mainTex, sc, false, &dummy)
		r.setTBDRWriteSlot(slot.cmd, activeSlot)
	} else {
		var depthPtr *vkTex
		if useDepth && targetTex == mainTex && r.depthTex.img != 0 {
			depthPtr = &r.depthTex
		}
		r.openDynamicRender(targetTex, depthPtr, vkAttachmentLoadOpLoad, vkAttachmentLoadOpLoad, sc.ClearColor, targetTex.w, targetTex.h)
		if targetTex == mainTex {
			r.mainOpen = true
		}
	}
	if activeScissor != nil {
		r.setScissor(slot.cmd, activeScissor.Offset.X, activeScissor.Offset.Y, activeScissor.Extent.Width, activeScissor.Extent.Height)
	}
	return cbTex.view
}

func (r *Renderer) drawCustomItem(targetTex *vkTex, activeScissor *vkRect2D, mainTex *vkTex, sc *scene.GPUScene, drawListIdx, itemIdx uint32, slot *frameSlot, uni frameUniformsGPU, useDepth bool, numAtts, activeSlot int, stats *gpu.FrameStats, res gpu.Resources) {
	if int(itemIdx) >= len(sc.Items) {
		return
	}
	it := sc.Items[itemIdx]
	matID, bindID := scene.ResolveCustomItem(sc, itemIdx)
	entry, ok := res.Materials.Get(matID)
	if matID == 0 || !ok {
		return
	}
	pso, err := r.dev.customPipeline(entry, r.colorFmt, useDepth, numAtts, activeSlot, r.retirePipeline)
	if err != nil || pso == 0 {
		return
	}
	var cb scene.CustomTexBinding
	if int(bindID) > 0 && int(bindID) < len(sc.CustomBindings) {
		cb = sc.CustomBindings[bindID]
	}
	readsBackdrop := entry.Desc.ReadsBackdrop || cb.Flags&scene.CustomBindBackdrop != 0
	var backdropView vkImageView
	if readsBackdrop {
		if backdropView = r.findBackdropForItem(sc, it); backdropView == 0 {
			backdropView = r.captureCustomBackdrop(targetTex, activeScissor, mainTex, sc, it, slot, uni, useDepth, activeSlot)
		}
	}
	_, zeroTex := r.store.ensureFallbacks()
	seq := r.frameSeq.Load()
	var texViews [4]vkImageView
	for t := range 4 {
		texViews[t] = zeroTex.view
		if t == 0 && readsBackdrop && backdropView != 0 {
			texViews[0] = backdropView
		} else if cb.Tex[t] != 0 && res.Textures != nil {
			if ext, ok := r.store.ensureExternal(res.Textures, cb.Tex[t], seq); ok && ext.tex.view != 0 {
				texViews[t] = ext.tex.view
			}
		}
	}
	cds, err := r.allocDSChunk(r.activeDS, &r.activeDS.custom, r.dev.dslCustomTex, 16, 4, 0, 2)
	if err != nil {
		return
	}
	r.writeImageBindings(cds, 4, texViews, 0)
	r.sc.sets[0], r.sc.sets[1], r.sc.uni = slot.sceneDS, cds, uni
	r.bindAndPush(slot.cmd, vkPipelineBindPointGraphics, r.dev.plCustom, pso, 2, vkShaderStageVertexBit|vkShaderStageFragmentBit|vkShaderStageComputeBit, unsafe.Pointer(&r.sc.uni), unsafe.Sizeof(r.sc.uni))
	vkCall5NoPtr(r.dev.dp.cmdDraw, slot.cmd, 4, 1, 0, uintptr(drawListIdx))
	stats.CustomDraws++
}

func (r *Renderer) blurTexForTarget(tgtIdx int32, seq uint64) *vkTex {
	if tgtIdx < 0 || int(tgtIdx) >= len(r.blurTargetSlot) {
		return nil
	}
	slot := r.blurTargetSlot[tgtIdx]
	if slot < 0 || int(slot) >= len(r.blurPool) {
		return nil
	}
	bt := r.blurPool[slot]
	if bt == nil || bt.img == 0 || bt.frameSeq != seq {
		return nil
	}
	return bt
}

func (r *Renderer) perGroupTexForTarget(tgtIdx int32, seq uint64) *vkTex {
	if tgtIdx < 0 || int(tgtIdx) >= len(r.perGroupSlot) {
		return nil
	}
	slot := r.perGroupSlot[tgtIdx]
	if slot < 0 || int(slot) >= len(r.perGroupPool) {
		return nil
	}
	rt := r.perGroupPool[slot]
	if rt == nil || rt.img == 0 || rt.frameSeq != seq {
		return nil
	}
	return rt
}

func (r *Renderer) allocBlurTex(tgtIdx int32, minW, minH int, seq uint64) *vkTex {
	if tgtIdx < 0 || int(tgtIdx) >= len(r.blurTargetSlot) {
		return nil
	}
	slot := int(r.blurTargetSlot[tgtIdx])
	if slot < 0 {
		slot = r.frameBlurIdx
		r.frameBlurIdx++
		for len(r.blurPool) <= slot {
			r.blurPool = append(r.blurPool, &vkTex{})
		}
		r.blurTargetSlot[tgtIdx] = int32(slot)
	}
	bt, _ := r.ensureTransientTex(r.blurPool[slot], minW, minH, vkFormatR8G8B8A8Unorm, vkImageUsageSampledBit|vkImageUsageStorageBit)
	if bt != nil && bt.img != 0 {
		bt.validW, bt.validH, bt.frameSeq = minW, minH, seq
	}
	return bt
}

func (r *Renderer) allocPerGroupTex(tgtIdx int32, minW, minH int, seq uint64) *vkTex {
	if tgtIdx < 0 || int(tgtIdx) >= len(r.perGroupSlot) {
		return nil
	}
	slot := int(r.perGroupSlot[tgtIdx])
	if slot < 0 {
		slot = r.framePerGroupIdx
		r.framePerGroupIdx++
		for len(r.perGroupPool) <= slot {
			r.perGroupPool = append(r.perGroupPool, &vkTex{})
		}
		r.perGroupSlot[tgtIdx] = int32(slot)
	}
	rt, _ := r.ensureTransientTex(r.perGroupPool[slot], minW, minH, r.colorFmt, vkImageUsageColorAttachmentBit|vkImageUsageSampledBit|vkImageUsageTransferSrcBit|vkImageUsageTransferDstBit)
	if rt != nil && rt.img != 0 {
		rt.validW, rt.validH, rt.frameSeq = minW, minH, seq
	}
	return rt
}

func (r *Renderer) ensureTransientTex(t *vkTex, minW, minH int, vkFmt, usage uint32) (*vkTex, bool) {
	if t.img != 0 && t.w >= minW && t.h >= minH && t.fmt == vkFmt {
		return t, false
	}
	r.retireTex(*t)
	*t, _ = r.dev.createTexture2D(uint32(minW), uint32(minH), vkFmt, usage, vkComponentMapping{})
	return t, true
}

func (r *Renderer) ensureTransientTexVal(t *vkTex, minW, minH int, vkFmt, usage uint32) vkImage {
	res, _ := r.ensureTransientTex(t, minW, minH, vkFmt, usage)
	return res.img
}

func (r *Renderer) updateSceneDescriptorSet(slot *frameSlot) {
	bufs := slot.allBufs()
	for i, b := range bufs {
		r.scBufInfos[i] = vkDescriptorBufferInfo{b.buf, 0, vkWholeSize}
		r.scWrites[i] = vkWriteDescriptorSet{vkStructureTypeWriteDescriptorSet, 0, slot.sceneDS, u64(sceneBindings[i], 0), u64(1, vkDescriptorTypeStorageBuffer), 0, uint64(uintptr(unsafe.Pointer(&r.scBufInfos[i])))}
	}
	vkCall5(r.dev.dp.updateDescriptorSets, r.dev.dev, uintptr(len(bufs)), uintptr(unsafe.Pointer(&r.scWrites[0])), 0, 0)
}

func (r *Renderer) updateSceneTexDescriptorSet(whiteTex, zeroTex vkTex) vkDescriptorSet {
	ds, err := r.allocDSChunk(r.activeDS, &r.activeDS.tex, r.dev.dslSceneTex, 8, maxTexSlots, 0, 2)
	if err != nil {
		return 0
	}
	for i := range maxTexSlots {
		v := zeroTex.view
		if i < 8 {
			v = whiteTex.view
			if r.store.atlasPages[scene.AtlasMask][i].view != 0 {
				v = r.store.atlasPages[scene.AtlasMask][i].view
			}
		} else if i < 16 {
			if r.store.atlasPages[scene.AtlasColor][i-8].view != 0 {
				v = r.store.atlasPages[scene.AtlasColor][i-8].view
			}
		} else if i < 24 {
			v = whiteTex.view
			if r.store.atlasPages[scene.AtlasShape][i-16].view != 0 {
				v = r.store.atlasPages[scene.AtlasShape][i-16].view
			}
		} else if bv := r.boundTexs[i-24]; bv != 0 {
			v = bv
		}
		r.scImgInfos[i] = vkDescriptorImageInfo{ImageView: v, ImageLayout: vkImageLayoutShaderReadOnlyOptimal}
	}
	r.sc.wSet = vkWriteDescriptorSet{vkStructureTypeWriteDescriptorSet, 0, ds, 0, u64(maxTexSlots, vkDescriptorTypeSampledImage), uint64(uintptr(unsafe.Pointer(&r.scImgInfos[0])))}
	vkCall5(r.dev.dp.updateDescriptorSets, r.dev.dev, 1, uintptr(unsafe.Pointer(&r.sc.wSet)), 0, 0)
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
