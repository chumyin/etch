//go:build darwin

package metal

import (
	"math"
	"runtime"
	"sort"
	"time"
	"unsafe"

	"github.com/ekesti/etch/gfx/geom"
	"github.com/ekesti/etch/gfx/gpu"
	"github.com/ekesti/etch/gfx/scene"
)

// Render executes sc according to plan and res on Metal 3.0/3.2 with 0 steady-state allocs.
func (r *Renderer) Render(sc *scene.GPUScene, plan *gpu.RDGPlan, res gpu.Resources) (gpu.FrameStats, error) {
	var stats gpu.FrameStats
	if r == nil || r.dev == nil || r.dev.closed || sc == nil || plan == nil {
		return stats, nil
	}
	runtime.LockOSThread()
	pool := poolPush()
	defer func() { poolPop(pool); runtime.UnlockOSThread() }()
	r.finishCmd(r.slots[r.curSlot].cmd)
	r.slots[r.curSlot].cmd = 0
	slot, seq := &r.slots[r.curSlot], r.frameSeq.Add(1)
	r.fence, r.computeFence = slot.fence, slot.computeFence
	slot.ensureAllStatic(r.dev.mtlDev, r.resSet)
	res.Textures.AdvanceFrame()
	res.Materials.AdvanceFrame()
	var targetTex, drawable id
	if r.isOffscreen {
		if targetTex = r.offscreenTex; targetTex == 0 {
			return stats, gpu.ErrFrameSkipped
		}
	} else {
		wantSync := r.layerChanged || r.needFullFrame
		if r.metalLayer != 0 && r.txMode != wantSync {
			msg1(r.metalLayer, selSetPresentsWithTransaction, uintptr(bool2Int(wantSync)))
			r.txMode = wantSync
		}
		if drawable = r.fetcher.take(r.metalLayer); drawable == 0 {
			return stats, gpu.ErrFrameSkipped
		}
		targetTex = msg0(drawable, selTexture)
		if surfID := textureIOSurfaceID(targetTex); surfID != 0 {
			si := r.seenNext
			for i, id := range r.seenDrawableIDs {
				if id == surfID {
					si = i
					break
				}
			}
			if si == r.seenNext {
				r.seenNext = (r.seenNext + 1) % maxTrackedDrawables
			}
			r.seenDrawableIDs[si], r.seenDrawableSeq[si] = surfID, seq
		}
	}
	tStart := time.Now()
	cmd := msg0(r.dev.queue, selCommandBufferWithUnretainedRefs)
	if cmd == 0 {
		releaseObj(drawable)
		return stats, gpu.ErrDeviceLost
	}
	msg0(cmd, selRetain)
	r.store.beginFrame(cmd, r.curSlot)
	whiteTex, zeroTex := r.store.ensureWhiteTex(), r.store.ensureZeroTex()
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
	r.nextTexIdx, r.nextMetaIdx, r.backdropCount, r.curLayerDepth = 0, 8, 0, 0
	r.hasCustomItems, r.mainRE, r.mainOpened, r.waitCompute, r.waitRenderFence, r.scratchCleared, r.uniBound = false, 0, false, false, false, false, false
	r.resolveSceneTextures(sc, res, seq, slot)
	r.uploadScenePools(sc, slot, seq, &stats)
	r.store.endBlitIfOpen()
	r.resSet.commit()
	tbdrAtts, tbdrTier := 0, -1
	if plan.Mode == gpu.RDGLowerTBDRMemoryless && len(sc.LayerOps) > 0 {
		d, maxD := 0, 0
		for i := range plan.Passes {
			if plan.Passes[i].Kind == gpu.RDGPassLayerPush {
				d++
				maxD = max(maxD, d)
			} else if plan.Passes[i].Kind == gpu.RDGPassLayerPop && d > 0 {
				d--
			}
		}
		tbdrAtts, tbdrTier = [4]int{0, 1, 2, 4}[min(maxD, 3)], [4]int{-1, 0, 1, 2}[min(maxD, 3)]
	}
	psos, err := r.dev.ensurePSOSet(r.pixelFmt, tbdrAtts)
	if err != nil {
		msg0(cmd, selCommit)
		r.finishCmd(cmd)
		releaseObj(drawable)
		return stats, err
	}
	r.prepareAtlasBindings(slot, whiteTex, zeroTex)
	nItems, nSpans, dirtyCount := uint32(len(sc.Items)), uint32(len(sc.Spans)), uint32(len(sc.DirtyRects))
	if tbdrAtts == 0 {
		r.tiles.prepareAndRender(r, cmd, sc, slot, psos, vpW, vpH, scale, nItems, nSpans, &stats)
	} else {
		r.tiles.active = r.tiles.active[:0]
	}
	useCPU := plan.CullMode == scene.CullCPU || r.hasCustomItems || len(r.tiles.active) > 0
	r.prepareSpansAndCull(sc, useCPU, slot, nItems, nSpans, vpW, vpH, &stats)
	partialDirty := dirtyCount > 0 && r.BufferAge() > 0 && !r.needFullFrame && tbdrAtts == 0 && len(sc.LayerOps) == 0
	tinyNoDepth := partialDirty && useCPU && (len(r.drawList.OpaqueIndices) == 0 || len(r.drawList.DrawIndices) <= 64)
	clearPSO, dLoad := psos.clear1, uint64(mtlLoadActionClear)
	if tinyNoDepth {
		clearPSO, dLoad = psos.clearNoDepth, 0
	}
	blitPSO := psos.blitTileNoDepth
	if !tinyNoDepth && tbdrTier < 0 {
		blitPSO = psos.blitTileDepth
	}
	for i := 0; i < len(plan.Passes); i++ {
		p := &plan.Passes[i]
		hasTgt := p.TargetIdx >= 0 && int(p.TargetIdx) < len(plan.Targets)
		switch p.Kind {
		case gpu.RDGPassScatterPatch, gpu.RDGPassGPUCull:
			if p.Kind == gpu.RDGPassScatterPatch || (!useCPU && nItems > 0) {
				r.encodeComputeCullOrPatch(cmd, slot, p.Kind == gpu.RDGPassScatterPatch, nItems, nSpans, dirtyCount, uint32(len(sc.Patches)), vpW, vpH, scale)
				r.waitCompute = true
			}
		case gpu.RDGPassComputeROIBlur:
			r.ensureMainRE(cmd, targetTex, slot, tbdrAtts, clearPSO, dLoad, sc, vpW, vpH, partialDirty, &stats)
			r.closeMainRE(true)
			ce := msg0(cmd, selComputeCommandEncoder)
			if r.waitRenderFence {
				msg1(ce, selWaitForFence, uintptr(r.fence))
				r.waitRenderFence = false
			}
			msg1(ce, selSetComputePipelineState, uintptr(r.dev.psoROIBlur))
			for ; i < len(plan.Passes) && plan.Passes[i].Kind == gpu.RDGPassComputeROIBlur; i++ {
				if bp := &plan.Passes[i]; bp.TargetIdx >= 0 && int(bp.TargetIdx) < len(plan.Targets) && plan.Targets[bp.TargetIdx].Width > 0 && plan.Targets[bp.TargetIdx].Height > 0 {
					r.encodeROIBlur(ce, targetTex, slot, plan.Targets[bp.TargetIdx], bp, scale)
					stats.BlurPasses++
				}
			}
			i--
			msg1(ce, selUpdateFence, uintptr(r.computeFence))
			msg0(ce, selEndEncoding)
			r.waitCompute = true
		case gpu.RDGPassExport:
			if hasTgt && plan.Targets[p.TargetIdx].ExportID != 0 && plan.Targets[p.TargetIdx].Width > 0 && plan.Targets[p.TargetIdx].Height > 0 {
				r.encodeExportPass(cmd, targetTex, tbdrAtts, p, plan.Targets[p.TargetIdx], sc, slot, psos, useCPU, vpW, vpH, partialDirty, &stats, res)
			}
		case gpu.RDGPassLayerPush, gpu.RDGPassLayerPop, gpu.RDGPassScratchGroup:
			r.encodeLayerOp(cmd, targetTex, tbdrAtts, tbdrTier, p, sc, slot, psos, vpW, vpH, &stats)
		case gpu.RDGPassMainRender:
			if hasTgt && tbdrTier < 0 {
				r.closeMainRE(false)
				i = r.renderScratchBatch(cmd, plan, i, sc, useCPU, slot, psos.unifiedNoDepth, vpW, vpH, scale, &stats, res)
				continue
			}
			re := r.ensureMainRE(cmd, targetTex, slot, tbdrAtts, clearPSO, dLoad, sc, vpW, vpH, partialDirty, &stats)
			ezPSO, uniPSO := psos.earlyZ1, psos.unified1
			if tbdrTier >= 0 {
				ds := min(r.slotAt(p.TargetIdx, 0), 4)
				ezPSO, uniPSO = psos.tiers[tbdrTier].earlyZ[ds], psos.tiers[tbdrTier].unified[ds]
			} else if tinyNoDepth {
				ezPSO, uniPSO = 0, psos.unifiedNoDepth
			}
			r.binds.uni = frameUniformsGPU{ItemCount: nItems, SpanCount: nSpans, VPW: vpW, VPH: vpH, Scale: scale, DirtyRectCount: dirtyCount, TargetW: vpW, TargetH: vpH, BackdropCount: r.backdropCount}
			r.encodeSpanRange(re, sc, useCPU, p, slot, uniPSO, ezPSO, blitPSO, partialDirty && useCPU && len(sc.DirtyRects) > 1, &stats, res)
		}
	}
	if !r.mainOpened {
		r.ensureMainRE(cmd, targetTex, slot, tbdrAtts, clearPSO, dLoad, sc, vpW, vpH, partialDirty, &stats)
	}
	r.closeMainRE(false)
	r.curCmd, r.curDrawable, r.curSync = cmd, drawable, !r.isOffscreen && (r.layerChanged || r.needFullFrame)
	r.offscreenRendered, r.needFullFrame = r.offscreenRendered || r.isOffscreen, false
	stats.EncodeNS = time.Since(tStart).Nanoseconds()
	r.lastCPUEncodeUS = float64(stats.EncodeNS) / 1000.0
	return stats, nil
}
func (r *Renderer) closeMainRE(sig bool) {
	if r.mainRE == 0 {
		return
	}
	if sig {
		msg2(r.mainRE, selUpdateFenceAfterStages, uintptr(r.fence), uintptr(mtlRenderStageFragment))
		r.waitRenderFence = true
	}
	msg0(r.mainRE, selEndEncoding)
	r.mainRE = 0
}
func (r *Renderer) ensureMainRE(cmd, targetTex id, slot *frameSlot, tbdrAtts int, clearPSO id, dLoad uint64, sc *scene.GPUScene, vpW, vpH float32, partialDirty bool, stats *gpu.FrameStats) id {
	if r.mainRE != 0 {
		return r.mainRE
	}
	cLoad, firstOpen := uint64(mtlLoadActionLoad), !r.mainOpened
	if r.mainOpened = true; firstOpen && !partialDirty {
		cLoad = mtlLoadActionClear
	}
	r.mainRE = r.beginMainRenderPass(cmd, targetTex, r.width, r.height, cLoad, sc.ClearColor, dLoad, tbdrAtts)
	if r.waitCompute {
		msg2(r.mainRE, selWaitForFenceBeforeStages, uintptr(r.computeFence), uintptr(mtlRenderStageVertex|mtlRenderStageFragment))
		r.waitCompute = false
	}
	r.bindAllMainResources(r.mainRE, slot)
	r.uniBound = false
	if firstOpen && partialDirty {
		r.clearDirtyRects(r.mainRE, clearPSO, sc, vpW, vpH, stats)
	}
	return r.mainRE
}
func scissorPxBounds(dr geom.RectF, scale float32, maxW, maxH int) (x0, y0, x1, y1 int, ok bool) {
	x0, y0 = max(int(math.Floor(dr.X*float64(scale))), 0), max(int(math.Floor(dr.Y*float64(scale))), 0)
	x1, y1 = min(int(math.Ceil((dr.X+dr.W)*float64(scale))), maxW), min(int(math.Ceil((dr.Y+dr.H)*float64(scale))), maxH)
	return x0, y0, x1, y1, x1 > x0 && y1 > y0
}
func setScissorBounds(enc id, x0, y0, x1, y1 int) {
	if x1 > x0 && y1 > y0 {
		setScissor(enc, mtlScissorRect{uint64(x0), uint64(y0), uint64(x1 - x0), uint64(y1 - y0)})
	}
}
func (r *Renderer) clearDirtyRects(re, clearPSO id, sc *scene.GPUScene, vpW, vpH float32, stats *gpu.FrameStats) {
	if clearPSO == 0 || len(sc.DirtyRects) == 0 {
		return
	}
	bound := false
	for _, dr := range sc.DirtyRects {
		x0, y0, x1, y1, ok := scissorPxBounds(dr, r.scale, r.width, r.height)
		if !ok {
			continue
		}
		if !bound {
			msg1(re, selSetDepthStencilState, uintptr(r.dev.dssDisabled))
			msg1(re, selSetRenderPipelineState, uintptr(clearPSO))
			bound = true
		}
		setScissorBounds(re, x0, y0, x1, y1)
		r.binds.cu = clearUniformsGPU{[4]float32{float32(dr.X), float32(dr.Y), float32(dr.W), float32(dr.H)}, sc.ClearColor, vpW, vpH, 0, 0}
		msg3(re, selSetVertexBytesLengthAtIndex, uintptr(unsafe.Pointer(&r.binds.cu)), unsafe.Sizeof(r.binds.cu), 15)
		msg3(re, selSetFragmentBytesLengthAtIndex, uintptr(unsafe.Pointer(&r.binds.cu)), unsafe.Sizeof(r.binds.cu), 15)
		msg5(re, selDrawPrimitivesInstanced, uintptr(mtlPrimitiveTypeTriangleStrip), 0, 4, 1, 0)
		stats.Draws++
	}
}
func (r *Renderer) renderScratchBatch(cmd id, plan *gpu.RDGPlan, start int, sc *scene.GPUScene, useCPU bool, slot *frameSlot, uniPSO id, vpW, vpH, scale float32, stats *gpu.FrameStats, res gpu.Resources) int {
	end, maxW, maxH := start, 64, 64
	for _, td := range plan.Targets {
		if !td.Memoryless && td.ExportID == 0 && (td.TempSlotRect.W > 0 || td.TempSlotRect.H > 0) {
			sr := td.TempSlotRect
			maxW, maxH = max(maxW, int(math.Ceil(sr.X+sr.W))), max(maxH, int(math.Ceil(sr.Y+sr.H)))
		}
	}
	maxW, maxH = (maxW+63)&^63, (maxH+63)&^63
	for ; end < len(plan.Passes); end++ {
		if p := &plan.Passes[end]; p.Kind != gpu.RDGPassMainRender || p.TargetIdx < 0 || int(p.TargetIdx) >= len(plan.Targets) || plan.Targets[p.TargetIdx].Memoryless {
			break
		}
	}
	sTex, loadAct := r.ensureTransientTex(&r.scratchTex, maxW, maxH, r.pixelFmt, mtlTextureUsageRenderTarget|mtlTextureUsageShaderRead), uint64(mtlLoadActionLoad)
	if !r.scratchCleared {
		loadAct, r.scratchCleared = mtlLoadActionClear, true
	}
	sre := r.beginSimplePass(cmd, sTex, r.scratchTex.w, r.scratchTex.h, loadAct)
	if r.waitCompute {
		msg2(sre, selWaitForFenceBeforeStages, uintptr(r.computeFence), uintptr(mtlRenderStageVertex|mtlRenderStageFragment))
	}
	if r.waitRenderFence {
		msg2(sre, selWaitForFenceBeforeStages, uintptr(r.fence), uintptr(mtlRenderStageFragment))
		r.waitRenderFence = false
	}
	r.bindAllMainResources(sre, slot)
	r.uniBound = false
	for idx := start; idx < end; idx++ {
		p := &plan.Passes[idx]
		sr := plan.Targets[p.TargetIdx].TempSlotRect
		if sr.W > 0 && sr.H > 0 {
			setScissorBounds(sre, max(int(math.Floor(sr.X)), 0), max(int(math.Floor(sr.Y)), 0), min(int(math.Ceil(sr.X+sr.W)), r.scratchTex.w), min(int(math.Ceil(sr.Y+sr.H)), r.scratchTex.h))
		}
		r.binds.uni = frameUniformsGPU{ItemCount: uint32(len(sc.Items)), SpanCount: uint32(len(sc.Spans)), VPW: vpW, VPH: vpH, Scale: scale, OriginX: float32(p.CopyROI.X), OriginY: float32(p.CopyROI.Y), TargetW: float32(r.scratchTex.w) / scale, TargetH: float32(r.scratchTex.h) / scale, DstOffX: float32(sr.X) / scale, DstOffY: float32(sr.Y) / scale, BackdropCount: r.backdropCount}
		r.encodeSpanRange(sre, sc, useCPU, p, slot, uniPSO, 0, 0, false, stats, res)
	}
	msg2(sre, selUpdateFenceAfterStages, uintptr(r.fence), uintptr(mtlRenderStageFragment))
	r.waitRenderFence = true
	msg0(sre, selEndEncoding)
	return end - 1
}
func (r *Renderer) encodeExportPass(cmd, targetTex id, tbdrAtts int, p *gpu.RDGPass, td gpu.RDGTargetDesc, sc *scene.GPUScene, slot *frameSlot, psos *corePSOs, useCPU bool, vpW, vpH float32, partialDirty bool, stats *gpu.FrameStats, res gpu.Resources) {
	w, h := int(td.Width), int(td.Height)
	ert := r.exportRTs[td.ExportID]
	if ert == nil || ert.w != w || ert.h != h || ert.tex == 0 {
		if ert != nil {
			r.resSet.releaseTex(ert.tex)
			cfRelease(ert.iosurf)
		}
		surf := CreateBGRAIOSurface(w, h)
		tex := createIOSurfaceTexture2D(r.dev.mtlDev, mtlPixelFormatBGRA8Unorm, w, h, surf, 0)
		if tex == 0 {
			cfRelease(surf)
			surf, tex = 0, createTexture2DWithSwizzle(r.dev.mtlDev, mtlPixelFormatBGRA8Unorm, w, h, mtlStorageModePrivate, mtlTextureUsageRenderTarget|mtlTextureUsageShaderRead, 0)
		}
		r.resSet.add(tex)
		r.resSet.commit()
		ert = &exportRT{tex, surf, w, h, 0}
		r.exportRTs[td.ExportID] = ert
	}
	if ert.tex == 0 {
		return
	}
	if exportOnly := p.LayerOpIdx >= 0 && int(p.LayerOpIdx) < len(sc.LayerOps) && sc.LayerOps[p.LayerOpIdx].ExportOnly; exportOnly && p.SpanCount > 0 {
		r.closeMainRE(false)
		bgraPSOs := psos
		if r.pixelFmt != mtlPixelFormatBGRA8Unorm {
			var err error
			if bgraPSOs, err = r.dev.ensurePSOSet(mtlPixelFormatBGRA8Unorm, 0); err != nil {
				return
			}
		}
		sre := r.beginSimplePass(cmd, ert.tex, ert.w, ert.h, mtlLoadActionClear)
		if r.waitCompute {
			msg2(sre, selWaitForFenceBeforeStages, uintptr(r.computeFence), uintptr(mtlRenderStageVertex|mtlRenderStageFragment))
		}
		r.bindAllMainResources(sre, slot)
		r.binds.uni = frameUniformsGPU{ItemCount: uint32(len(sc.Items)), SpanCount: uint32(len(sc.Spans)), VPW: vpW, VPH: vpH, Scale: r.scale, OriginX: float32(p.CopyROI.X), OriginY: float32(p.CopyROI.Y), TargetW: float32(ert.w) / r.scale, TargetH: float32(ert.h) / r.scale, BackdropCount: r.backdropCount}
		r.uniBound = false
		r.encodeSpanRange(sre, sc, useCPU, p, slot, bgraPSOs.unifiedNoDepth, 0, 0, false, stats, res)
		msg0(sre, selEndEncoding)
		ert.signalVal = r.eventVal.Add(1)
		msg2(cmd, selEncodeSignalEventValue, uintptr(r.sharedEvent), uintptr(ert.signalVal))
		return
	}
	r.ensureMainRE(cmd, targetTex, slot, tbdrAtts, psos.clear1, mtlLoadActionClear, sc, vpW, vpH, partialDirty, stats)
	r.closeMainRE(true)
	sre := r.beginSimplePass(cmd, ert.tex, ert.w, ert.h, mtlLoadActionClear)
	if r.waitRenderFence {
		msg2(sre, selWaitForFenceBeforeStages, uintptr(r.fence), uintptr(mtlRenderStageFragment))
		r.waitRenderFence = false
	}
	if !r.dev.hasResidencySet {
		r.resSet.useRenderResource(sre, targetTex, mtlResourceUsageRead)
	}
	msg2(sre, selSetFragmentTextureAtIndex, uintptr(targetTex), 0)
	r.binds.gop = groupOpUniformsGPU{Rect: [4]float32{0, 0, float32(ert.w), float32(ert.h)}, AtlasRect: [4]float32{float32(math.Floor(p.CopyROI.X * float64(r.scale))), float32(math.Floor(p.CopyROI.Y * float64(r.scale))), float32(ert.w), float32(ert.h)}, VPW: float32(ert.w), VPH: float32(ert.h), Alpha: 1}
	r.drawLayerQuad(sre, psos.blitBGRA8, false, stats)
	msg0(sre, selEndEncoding)
	ert.signalVal = r.eventVal.Add(1)
	msg2(cmd, selEncodeSignalEventValue, uintptr(r.sharedEvent), uintptr(ert.signalVal))
}
func (r *Renderer) encodeLayerOp(cmd, targetTex id, tbdrAtts, tbdrTier int, p *gpu.RDGPass, sc *scene.GPUScene, slot *frameSlot, psos *corePSOs, vpW, vpH float32, stats *gpu.FrameStats) {
	alpha, cf, isMask := float32(1), [4]float32{}, false
	if p.LayerOpIdx >= 0 && int(p.LayerOpIdx) < len(sc.LayerOps) {
		op := sc.LayerOps[p.LayerOpIdx]
		alpha, cf, isMask = op.Opacity, op.ColorFilter, op.Kind == scene.LayerOpMaskBegin
	}
	if p.Kind == gpu.RDGPassLayerPush && tbdrTier >= 0 {
		re := r.ensureMainRE(cmd, targetTex, slot, tbdrAtts, psos.clear1, mtlLoadActionClear, sc, vpW, vpH, false, stats)
		r.curLayerDepth++
		ds := uint32(min(r.curLayerDepth, 4))
		if p.TargetIdx >= 0 && int(p.TargetIdx) < len(r.targetSlots) {
			r.targetSlots[p.TargetIdx] = uint8(ds)
		}
		r.binds.gop = groupOpUniformsGPU{Rect: [4]float32{float32(p.CopyROI.X), float32(p.CopyROI.Y), float32(p.CopyROI.W), float32(p.CopyROI.H)}, VPW: vpW, VPH: vpH, DstSlot: ds}
		r.drawLayerQuad(re, psos.tiers[tbdrTier].push[ds], false, stats)
		return
	}
	if p.Kind == gpu.RDGPassLayerPop && r.curLayerDepth > 0 {
		r.curLayerDepth--
	}
	if isMask || (p.Kind != gpu.RDGPassScratchGroup && tbdrTier < 0) {
		return
	}
	r.binds.gop = groupOpUniformsGPU{
		[4]float32{float32(p.CopyROI.X), float32(p.CopyROI.Y), float32(p.CopyROI.W), float32(p.CopyROI.H)},
		[4]float32{float32(p.AtlasSlotRect.X), float32(p.AtlasSlotRect.Y), float32(p.AtlasSlotRect.W), float32(p.AtlasSlotRect.H)},
		[4]float32{float32(p.MaskSlotRect.X), float32(p.MaskSlotRect.Y), float32(p.MaskSlotRect.W), float32(p.MaskSlotRect.H)},
		cf, vpW, vpH, alpha, uint32(p.Blend), uint32(p.Mask), 0, 0, 0, 0, 0, float32(p.EffectPad), 0,
	}
	if re := r.ensureMainRE(cmd, targetTex, slot, tbdrAtts, psos.clear1, mtlLoadActionClear, sc, vpW, vpH, false, stats); p.Kind == gpu.RDGPassScratchGroup {
		if r.waitRenderFence {
			msg2(re, selWaitForFenceBeforeStages, uintptr(r.fence), uintptr(mtlRenderStageFragment))
			r.waitRenderFence = false
		}
		if sTex := r.ensureTransientTex(&r.scratchTex, max(r.scratchTex.w, 64), max(r.scratchTex.h, 64), r.pixelFmt, mtlTextureUsageRenderTarget|mtlTextureUsageShaderRead); psos.scratchPop != 0 && sTex != 0 {
			msg2(re, selSetFragmentTextureAtIndex, uintptr(sTex), 0)
			msg2(re, selSetFragmentTextureAtIndex, uintptr(sTex), 1)
			r.binds.gop.ScratchW, r.binds.gop.ScratchH = float32(r.scratchTex.w), float32(r.scratchTex.h)
			r.drawLayerQuad(re, psos.scratchPop, true, stats)
		}
	} else {
		ds := uint32(min(r.curLayerDepth, 4))
		r.binds.gop.DstSlot, r.binds.gop.SrcSlot = ds, r.slotAt(p.TargetIdx, uint32(min(r.curLayerDepth+1, 4)))
		if p.Mask != scene.MaskNone {
			r.binds.gop.MaskSlot = r.slotAt(p.SecondaryTargetIdx, 0)
		}
		r.drawLayerQuad(re, psos.tiers[tbdrTier].pop[ds], true, stats)
	}
}
func posOr(v, fb float32) float32 {
	if v > 0 {
		return v
	}
	return fb
}
func (r *Renderer) slotAt(idx int32, fb uint32) uint32 {
	if idx >= 0 && int(idx) < len(r.targetSlots) && r.targetSlots[idx] != 0 {
		return uint32(r.targetSlots[idx])
	}
	return fb
}
func (r *Renderer) drawLayerQuad(re, pso id, fragBytes bool, stats *gpu.FrameStats) {
	msg1(re, selSetDepthStencilState, uintptr(r.dev.dssDisabled))
	msg1(re, selSetRenderPipelineState, uintptr(pso))
	msg3(re, selSetVertexBytesLengthAtIndex, uintptr(unsafe.Pointer(&r.binds.gop)), unsafe.Sizeof(r.binds.gop), 15)
	if fragBytes {
		msg3(re, selSetFragmentBytesLengthAtIndex, uintptr(unsafe.Pointer(&r.binds.gop)), unsafe.Sizeof(r.binds.gop), 15)
	}
	msg5(re, selDrawPrimitivesInstanced, uintptr(mtlPrimitiveTypeTriangleStrip), 0, 4, 1, 0)
	stats.Draws++
}
func (r *Renderer) uploadScenePools(sc *scene.GPUScene, slot *frameSlot, seq uint64, stats *gpu.FrameStats) {
	d, rs := r.dev.mtlDev, r.resSet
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
	r.dirtyItemRing[r.curSlot] = append(r.dirtyItemRing[r.curSlot][:0], sc.DirtyItemRanges...)
	r.dirtyGlyphRing[r.curSlot] = append(r.dirtyGlyphRing[r.curSlot][:0], sc.DirtyGlyphRanges...)
	r.slotStoreVer[r.curSlot] = sc.StoreVersion
	r.slotFullDirty[r.curSlot] = sc.FullPoolDirty

	if sc.SnapGen != 0 && sc.SnapGen != r.lastSnapGen {
		r.lastSnapGen = sc.SnapGen
		r.snapEpoch++
	}
	curveCount := len(sc.CurveShapes) + len(sc.CurveSegs) + len(sc.CurveBands) + len(sc.CurveIndices)
	sizesMatch := slot.uploadedItems == len(sc.Items) &&
		slot.uploadedBounds == len(sc.Bounds) &&
		slot.uploadedGlyphs == len(sc.Glyphs) &&
		slot.uploadedGMetrics == len(sc.GlyphMetrics) &&
		slot.uploadedCurves == curveCount &&
		slot.uploadedBrushes == len(sc.Brushes) &&
		slot.uploadedStops == len(sc.GradStops)
	needFullForVer := sc.FullPoolDirty && sc.StoreVersion != slot.uploadedStoreVersion
	if !needFullForVer {
		for k := range maxInFlight {
			if r.slotStoreVer[k] > slot.uploadedStoreVersion && r.slotFullDirty[k] {
				needFullForVer = true
				break
			}
		}
	}
	storeSynced := sc.StoreVersion != 0 &&
		!needFullForVer &&
		slot.uploadedStoreVersion != 0 &&
		sc.StoreVersion >= slot.uploadedStoreVersion &&
		sc.StoreVersion-slot.uploadedStoreVersion <= maxInFlight &&
		seq > slot.uploadedFrameSeq &&
		seq-slot.uploadedFrameSeq <= maxInFlight &&
		sizesMatch &&
		slot.items.buf != 0 && !slot.items.volatile
	sameSnap := !storeSynced &&
		sc.StoreVersion == 0 &&
		sc.SnapGen != 0 &&
		slot.uploadedEpoch == r.snapEpoch &&
		seq > slot.uploadedFrameSeq &&
		seq-slot.uploadedFrameSeq <= maxInFlight &&
		sizesMatch

	var uploaded uint64
	if storeSynced {
		for k := range maxInFlight {
			if r.slotStoreVer[k] > slot.uploadedStoreVersion {
				for _, rg := range r.dirtyItemRing[k] {
					uploaded += uploadRange(&slot.items, sc.Items, rg)
					uploaded += uploadRange(&slot.bounds, sc.Bounds, rg)
				}
				for _, rg := range r.dirtyGlyphRing[k] {
					uploaded += uploadRange(&slot.glyphInsts, sc.Glyphs, rg)
				}
			}
			if r.patchSeq[k] > slot.uploadedFrameSeq {
				for _, idx := range r.patchRing[k] {
					i := int(idx)
					if i < len(sc.Items) && slot.items.ptr != nil {
						unsafe.Slice((*scene.Item)(slot.items.ptr), len(sc.Items))[i] = sc.Items[i]
						uploaded += uint64(unsafe.Sizeof(scene.Item{}))
					}
					if i < len(sc.Bounds) && slot.bounds.ptr != nil {
						unsafe.Slice((*scene.CullBounds)(slot.bounds.ptr), len(sc.Bounds))[i] = sc.Bounds[i]
						uploaded += uint64(unsafe.Sizeof(scene.CullBounds{}))
					}
				}
			}
		}
		if sc.StoreVersion > slot.uploadedStoreVersion {
			if len(sc.Brushes) > 0 {
				uploaded += uploadSlice(d, rs, &slot.brushes, sc.Brushes)
			}
			if len(sc.GradStops) > 0 {
				uploaded += uploadSlice(d, rs, &slot.gradStops, sc.GradStops)
			}
		}
		slot.uploadedStoreVersion = sc.StoreVersion
		slot.uploadedFrameSeq = seq
	} else if sameSnap {
		// Catch this slot's shared Items and Bounds buffers up with any patches written since slot.uploadedFrameSeq.
		for k := range maxInFlight {
			if r.patchSeq[k] <= slot.uploadedFrameSeq {
				continue
			}
			for _, idx := range r.patchRing[k] {
				i := int(idx)
				if i < len(sc.Items) && slot.items.ptr != nil {
					unsafe.Slice((*scene.Item)(slot.items.ptr), len(sc.Items))[i] = sc.Items[i]
					uploaded += uint64(unsafe.Sizeof(scene.Item{}))
				}
				if i < len(sc.Bounds) && slot.bounds.ptr != nil {
					unsafe.Slice((*scene.CullBounds)(slot.bounds.ptr), len(sc.Bounds))[i] = sc.Bounds[i]
					uploaded += uint64(unsafe.Sizeof(scene.CullBounds{}))
				}
			}
		}
		slot.uploadedFrameSeq = seq
	} else {
		uploaded += uploadSlice(d, rs, &slot.items, sc.Items) +
			uploadSlice(d, rs, &slot.bounds, sc.Bounds) +
			uploadSlice(d, rs, &slot.glyphInsts, sc.Glyphs) +
			uploadSlice(d, rs, &slot.glyphMetrics, sc.GlyphMetrics) +
			uploadSlice(d, rs, &slot.curveShapes, sc.CurveShapes) +
			uploadSlice(d, rs, &slot.curveSegs, sc.CurveSegs) +
			uploadSlice(d, rs, &slot.curveBands, sc.CurveBands) +
			uploadSlice(d, rs, &slot.curveIndices, sc.CurveIndices) +
			uploadSlice(d, rs, &slot.brushes, sc.Brushes) +
			uploadSlice(d, rs, &slot.gradStops, sc.GradStops)
		if sc.SnapGen != 0 || sc.StoreVersion != 0 {
			slot.uploadedEpoch = r.snapEpoch
			slot.uploadedFrameSeq = seq
			slot.uploadedStoreVersion = sc.StoreVersion
			slot.uploadedItems = len(sc.Items)
			slot.uploadedBounds = len(sc.Bounds)
			slot.uploadedGlyphs = len(sc.Glyphs)
			slot.uploadedGMetrics = len(sc.GlyphMetrics)
			slot.uploadedCurves = curveCount
			slot.uploadedBrushes = len(sc.Brushes)
			slot.uploadedStops = len(sc.GradStops)
		} else {
			slot.uploadedEpoch = 0
			slot.uploadedStoreVersion = 0
		}
	}
	uploaded += uploadSlice(d, rs, &slot.xforms, sc.Transforms) +
		uploadSlice(d, rs, &slot.clips, sc.Clips) +
		uploadSlice(d, rs, &slot.params, sc.Params) +
		uploadSlice(d, rs, &slot.patches, sc.Patches) +
		uploadSlice(d, rs, &slot.dirtyRects, r.dirtyHost)
	stats.UploadedBytes += uploaded
}
func (r *Renderer) prepareSpansAndCull(sc *scene.GPUScene, useCPU bool, slot *frameSlot, nItems, nSpans uint32, vpW, vpH float32, stats *gpu.FrameStats) {
	d, rs := r.dev.mtlDev, r.resSet
	if useCPU {
		r.cpuCull.Build(sc, sc.DirtyRects, geom.RectF{W: float64(vpW), H: float64(vpH)}, &r.drawList)
		if len(r.tiles.active) > 0 {
			r.tiles.filterDrawList(&r.drawList)
		}
		uploadSlice(d, rs, &slot.visAllIds, r.drawList.DrawIndices)
		uploadSlice(d, rs, &slot.visOpqIds, r.drawList.OpaqueIndices)
		stats.Instances = uint32(len(r.drawList.DrawIndices))
		return
	}
	r.chunksHost, r.spansHost = r.chunksHost[:0], r.spansHost[:0]
	if nSpans == 0 {
		for f := uint32(0); f < nItems; f += 64 {
			r.chunksHost = append(r.chunksHost, spanChunkGPU{f, min(64, nItems-f), 0, 0})
		}
	} else {
		for i, sp := range sc.Spans {
			c0 := uint32(len(r.chunksHost))
			for off := uint32(0); off < sp.ItemCount; off += 64 {
				r.chunksHost = append(r.chunksHost, spanChunkGPU{sp.FirstItem + off, min(64, sp.ItemCount-off), uint32(i), 0})
			}
			r.spansHost = append(r.spansHost, spanDescGPU{sp.FirstItem, sp.ItemCount, c0, uint32(len(r.chunksHost)) - c0})
		}
	}
	uploadSlice(d, rs, &slot.spans, r.spansHost)
	uploadSlice(d, rs, &slot.chunks, r.chunksHost)
	nChunks, indBytes := max(uint32(len(r.chunksHost)), 1), max(uint64(max(nSpans, 1))*2*16, 64)
	slot.cullCounts.ensure(d, rs, uint64(nChunks)*8)
	slot.cullOffsets.ensure(d, rs, uint64(nChunks)*8)
	slot.visAllIds.ensure(d, rs, max(uint64(len(sc.Items)+len(sc.Glyphs))*4, 64))
	slot.visOpqIds.ensure(d, rs, max(uint64(nItems)*4, 64))
	slot.indArgs.ensure(d, rs, indBytes)
	if slot.indArgs.ptr != nil {
		clear(unsafe.Slice((*byte)(slot.indArgs.ptr), indBytes))
	}
	stats.Instances = nItems
}
func dispatchCompute(ce, pso id, gridX, tgX uint64, uni *frameUniformsGPU, uniIdx uintptr, bufs [8]id, nBuf int, extraBuf id, extraIdx uintptr) {
	msg1(ce, selSetComputePipelineState, uintptr(pso))
	for i := range nBuf {
		msg3(ce, selSetComputeBufferOffsetAtIndex, uintptr(bufs[i]), 0, uintptr(i))
	}
	if extraBuf != 0 {
		msg3(ce, selSetComputeBufferOffsetAtIndex, uintptr(extraBuf), 0, extraIdx)
	}
	msg3(ce, selSetComputeBytesLengthAtIndex, uintptr(unsafe.Pointer(uni)), unsafe.Sizeof(*uni), uniIdx)
	dispatchThreadgroups(ce, mtlSize{gridX, 1, 1}, mtlSize{tgX, 1, 1})
}
func (r *Renderer) encodeComputeCullOrPatch(cmd id, slot *frameSlot, isPatch bool, nItems, nSpans, dirtyCount, nPatches uint32, vpW, vpH, scale float32) {
	ce := msg0(cmd, selComputeCommandEncoder)
	if r.waitCompute {
		msg1(ce, selWaitForFence, uintptr(r.computeFence))
	}
	nChunks := uint32(len(r.chunksHost))
	r.binds.uni = frameUniformsGPU{ItemCount: nItems, SpanCount: nSpans, VPW: vpW, VPH: vpH, Scale: scale, DirtyRectCount: dirtyCount, PatchCount: nPatches, ChunkCount: nChunks}
	if !r.dev.hasResidencySet {
		for _, b := range slot.allBufs() {
			if b.buf != 0 {
				msg2(ce, selUseResourceUsage, uintptr(b.buf), uintptr(mtlResourceUsageReadWrite))
			}
		}
	}
	if isPatch {
		if tgX := uint64((nPatches + 63) / 64); tgX > 0 {
			dispatchCompute(ce, r.dev.psoScatter, tgX, 64, &r.binds.uni, 3, [8]id{slot.patches.buf, slot.items.buf, slot.bounds.buf}, 3, 0, 0)
		}
	} else {
		gx := uint64(max(nChunks, 1))
		dispatchCompute(ce, r.dev.psoCull, gx, 64, &r.binds.uni, 6, [8]id{slot.bounds.buf, slot.xforms.buf, slot.dirtyRects.buf, slot.cullCounts.buf, slot.items.buf, slot.chunks.buf}, 6, slot.clips.buf, 7)
		dispatchCompute(ce, r.dev.psoCullSpans, 1, 1, &r.binds.uni, 4, [8]id{slot.cullCounts.buf, slot.cullOffsets.buf, slot.indArgs.buf, slot.spans.buf}, 4, 0, 0)
		dispatchCompute(ce, r.dev.psoCullScatter, gx, 64, &r.binds.uni, 8, [8]id{slot.bounds.buf, slot.xforms.buf, slot.dirtyRects.buf, slot.cullOffsets.buf, slot.visAllIds.buf, slot.visOpqIds.buf, slot.items.buf, slot.chunks.buf}, 8, slot.clips.buf, 9)
	}
	msg1(ce, selUpdateFence, uintptr(r.computeFence))
	msg0(ce, selEndEncoding)
}
func (r *Renderer) encodeROIBlur(ce, targetTex id, slot *frameSlot, td gpu.RDGTargetDesc, p *gpu.RDGPass, scale float32) {
	bt := r.blurTargets[p.TargetIdx]
	if bt == nil {
		bt = &transientTex{}
		r.blurTargets[p.TargetIdx] = bt
	}
	radPx, ds := p.BlurRadius*scale, int32(1)
	for radPx > 4.5*float32(ds) && ds < 8 {
		ds *= 2
	}
	srcW, srcH := max(int32(td.Width), 1), max(int32(td.Height), 1)
	dstW, dstH := max((srcW+ds-1)/ds, 1), max((srcH+ds-1)/ds, 1)
	bTex := r.ensureTransientTex(bt, int(dstW), int(dstH), mtlPixelFormatRGBA8Unorm, mtlTextureUsageShaderRead|mtlTextureUsageShaderWrite)
	if !r.dev.hasResidencySet {
		msg2(ce, selUseResourceUsage, uintptr(targetTex), uintptr(mtlResourceUsageRead))
		msg2(ce, selUseResourceUsage, uintptr(bTex), uintptr(mtlResourceUsageReadWrite))
	}
	msg2(ce, selSetComputeTextureAtIndex, uintptr(targetTex), 0)
	msg2(ce, selSetComputeTextureAtIndex, uintptr(bTex), 1)
	r.binds.bp = blurParamsGPU{[2]int32{int32(math.Floor(p.CopyROI.X * float64(scale))), int32(math.Floor(p.CopyROI.Y * float64(scale)))}, [2]int32{srcW, srcH}, [2]int32{dstW, dstH}, radPx, 0}
	msg3(ce, selSetComputeBytesLengthAtIndex, uintptr(unsafe.Pointer(&r.binds.bp)), unsafe.Sizeof(r.binds.bp), 0)
	dispatchThreadgroups(ce, mtlSize{(uint64(dstW) + 15) / 16, (uint64(dstH) + 15) / 16, 1}, mtlSize{16, 16, 1})
	if r.backdropCount < 7 && r.nextTexIdx < maxBoundTextures {
		r.backdropCount++
		idx := r.nextTexIdx
		r.nextTexIdx++
		r.boundTexs[idx], r.binds.ftexs[16+idx] = bTex, uintptr(bTex)
		rid := uint64(msg0(bTex, selGpuResourceID))
		r.binds.texTable[16+idx] = rid
		if slot.texTable.ptr != nil {
			unsafe.Slice((*uint64)(slot.texTable.ptr), 64)[16+idx] = rid
		}
		r.resSet.commit()
		r.texMetasHost[r.backdropCount] = texMetaGPU{TexIdx: uint32(idx), ROIRect: [4]float32{float32(p.CopyROI.X), float32(p.CopyROI.Y), float32(p.CopyROI.W), float32(p.CopyROI.H)}}
		if slot.texMetas.ptr != nil {
			copy(unsafe.Slice((*texMetaGPU)(slot.texMetas.ptr), 64), r.texMetasHost[:])
		}
	}
}
func (r *Renderer) resolveSceneTextures(sc *scene.GPUScene, res gpu.Resources, seq uint64, slot *frameSlot) {
	if slot.texSlotMap.ptr == nil || (res.Images == nil && res.Textures == nil) {
		return
	}
	if sc.SnapGen != 0 && sc.SceneFlags&(scene.SceneFlagHasImages|scene.SceneFlagHasCustom) == 0 {
		return
	}
	slotMap := unsafe.Slice((*uint16)(slot.texSlotMap.ptr), 65536)
	for i := range sc.Items {
		kind, pidRaw, _ := scene.UnpackItemKind(sc.Items[i].Kind)
		if kind == scene.KindCustom {
			r.hasCustomItems = true
			continue
		}
		_, flags := scene.UnpackXFFlags(sc.Items[i].XFFlags)
		pid, isExt := uint16(pidRaw), flags&scene.FlagExternalTex != 0
		if kind != scene.KindImage || pid == 0 || r.nextMetaIdx >= 64 || r.nextTexIdx >= maxBoundTextures {
			continue
		}
		if packed := slotMap[pid]; (!isExt && packed&0xFF != 0) || (isExt && packed>>8 != 0) {
			continue
		} else {
			var tex, texUV id
			var tf uint32
			if !isExt {
				tex = r.store.ensureImage(res.Images, pid, seq)
			} else if ext, ok := r.store.ensureExternal(res.Textures, pid, seq); ok {
				if tex, texUV = ext.tex, ext.texUV; ext.fmt == gpu.TexFormatNV12 && texUV != 0 {
					tf = (1 << 2) | [3]uint32{0, 1 << 3, 1 << 4}[min(int(ext.cs), 2)] | uint32(bool2Int(ext.rng == gpu.YCbCrRangeFull))<<5
				}
			}
			if tex == 0 {
				continue
			}
			tIdx, mIdx, uvIdx := r.nextTexIdx, r.nextMetaIdx, uint32(0)
			r.nextTexIdx, r.nextMetaIdx, r.boundTexs[tIdx] = tIdx+1, mIdx+1, tex
			if texUV != 0 && r.nextTexIdx < maxBoundTextures {
				uvIdx, r.boundTexs[r.nextTexIdx] = uint32(r.nextTexIdx), texUV
				r.nextTexIdx++
			}
			r.texMetasHost[mIdx] = texMetaGPU{TexIdx: uint32(tIdx), UVTexIdx: uvIdx, Flags: tf}
			if packed == 0 {
				r.texSlotClear = append(r.texSlotClear, pid)
			}
			slotMap[pid] = [2]uint16{(packed & 0xFF00) | uint16(mIdx), (packed & 0x00FF) | (uint16(mIdx) << 8)}[bool2Int(isExt)]
		}
	}
	if slot.texMetas.ptr != nil {
		copy(unsafe.Slice((*texMetaGPU)(slot.texMetas.ptr), 64), r.texMetasHost[:])
	}
}
func (r *Renderer) prepareAtlasBindings(slot *frameSlot, whiteTex, zeroTex id) {
	wRID, zRID := uint64(msg0(whiteTex, selGpuResourceID)), uint64(msg0(zeroTex, selGpuResourceID))
	for i := range maxTrackedAtlasPages {
		r.binds.ftexs[i], r.binds.texTable[i] = uintptr(whiteTex), wRID
		r.binds.ftexs[8+i], r.binds.texTable[8+i] = uintptr(zeroTex), zRID
		if mt := r.store.atlasTexture(scene.AtlasMask, uint16(i)); mt != 0 {
			r.binds.ftexs[i], r.binds.texTable[i] = uintptr(mt), uint64(msg0(mt, selGpuResourceID))
		} else if st := r.store.atlasTexture(scene.AtlasShape, uint16(i)); st != 0 {
			r.binds.ftexs[i], r.binds.texTable[i] = uintptr(st), uint64(msg0(st, selGpuResourceID))
		}
		if ct := r.store.atlasTexture(scene.AtlasColor, uint16(i)); ct != 0 {
			r.binds.ftexs[8+i], r.binds.texTable[8+i] = uintptr(ct), uint64(msg0(ct, selGpuResourceID))
		}
	}
	for i := range r.boundTexs {
		t := r.boundTexs[i]
		r.binds.ftexs[16+i], r.binds.texTable[16+i] = uintptr(zeroTex), zRID
		if t != 0 {
			r.binds.ftexs[16+i], r.binds.texTable[16+i] = uintptr(t), uint64(msg0(t, selGpuResourceID))
		}
	}
	if slot.texTable.ptr != nil {
		copy(unsafe.Slice((*uint64)(slot.texTable.ptr), 64), r.binds.texTable[:])
	}
}
func (r *Renderer) bindAllMainResources(enc id, slot *frameSlot) {
	r.binds.vbufs = [8]uintptr{uintptr(slot.items.buf), uintptr(slot.xforms.buf), uintptr(slot.glyphInsts.buf), uintptr(slot.glyphMetrics.buf), uintptr(slot.curveShapes.buf), uintptr(slot.visAllIds.buf)}
	r.binds.voffs, r.binds.foffs = [8]uintptr{}, [8]uintptr{}
	r.binds.setVertexBuffers(enc, 0, 6)
	msg3(enc, selSetVertexBufferOffsetAtIndex, uintptr(slot.params.buf), 0, 7)
	msg3(enc, selSetVertexBufferOffsetAtIndex, uintptr(slot.clips.buf), 0, 8)
	r.binds.fbufs = [8]uintptr{uintptr(slot.items.buf), uintptr(slot.xforms.buf), uintptr(slot.clips.buf), uintptr(slot.params.buf), uintptr(slot.glyphInsts.buf), uintptr(slot.glyphMetrics.buf), uintptr(slot.curveShapes.buf), uintptr(slot.curveSegs.buf)}
	r.binds.setFragmentBuffers(enc, 0, 8)
	r.binds.fbufs = [8]uintptr{uintptr(slot.curveBands.buf), uintptr(slot.curveIndices.buf), uintptr(slot.brushes.buf), uintptr(slot.gradStops.buf), uintptr(slot.texSlotMap.buf), uintptr(slot.texMetas.buf)}
	r.binds.setFragmentBuffers(enc, 8, 6)
	msg3(enc, selSetFragmentBufferOffsetAtIndex, uintptr(slot.texTable.buf), 0, 16)
	if !r.dev.hasResidencySet {
		for _, b := range slot.allBufs() {
			r.resSet.useRenderResource(enc, b.buf, mtlResourceUsageRead)
		}
		for _, t := range r.binds.ftexs {
			r.resSet.useRenderResource(enc, id(t), mtlResourceUsageRead)
		}
	}
}
func (r *Renderer) bindSpanUniforms(enc id) {
	msg3(enc, selSetVertexBytesLengthAtIndex, uintptr(unsafe.Pointer(&r.binds.uni)), unsafe.Sizeof(r.binds.uni), 6)
	msg3(enc, selSetFragmentBytesLengthAtIndex, uintptr(unsafe.Pointer(&r.binds.uni)), unsafe.Sizeof(r.binds.uni), 14)
}
func setSpanState(enc, idxBuf, dss, pso id) {
	msg3(enc, selSetVertexBufferOffsetAtIndex, uintptr(idxBuf), 0, 5)
	msg1(enc, selSetDepthStencilState, uintptr(dss))
	msg1(enc, selSetRenderPipelineState, uintptr(pso))
}
func drawSpanPass(enc, indBuf id, useCPU bool, cnt, base uint32, indOff int, stats *gpu.FrameStats) {
	if useCPU {
		msg5(enc, selDrawPrimitivesInstanced, uintptr(mtlPrimitiveTypeTriangleStrip), 0, 4, uintptr(cnt), uintptr(base))
	} else {
		msg3(enc, selDrawPrimitivesIndirect, uintptr(mtlPrimitiveTypeTriangleStrip), uintptr(indBuf), uintptr(indOff))
	}
	stats.Draws++
}
func (r *Renderer) encodeSpanRange(enc id, sc *scene.GPUScene, useCPU bool, p *gpu.RDGPass, slot *frameSlot, uniPSO, ezPSO, blitPSO id, multiScissor bool, stats *gpu.FrameStats, res gpu.Resources) {
	if !r.uniBound || r.lastUni != r.binds.uni {
		r.bindSpanUniforms(enc)
		r.uniBound, r.lastUni = true, r.binds.uni
	}
	startSpan, endSpan := int(p.SpanStart), int(p.SpanStart+p.SpanCount)
	if endSpan == startSpan && len(sc.Spans) == 0 && len(sc.Items) > 0 {
		endSpan = 1
	}
	drawOne := func(curScissor [4]int) {
		dsPassB := r.dev.dssDisabled
		for s := endSpan - 1; ezPSO != 0 && s >= startSpan; s-- {
			var cnt, base uint32
			if s == endSpan-1 {
				dsPassB = r.dev.dssPassBTestLE
				setSpanState(enc, slot.visOpqIds.buf, r.dev.dssPassAWriteLess, ezPSO)
			}
			if (s < len(sc.Spans) && !sc.Spans[s].DepthBiasPassA) || (useCPU && (s >= len(r.drawList.Spans) || r.drawList.Spans[s].OpaqueCount == 0)) {
				continue
			} else if useCPU {
				cnt, base = r.drawList.Spans[s].OpaqueCount, r.drawList.Spans[s].OpaqueStart
			}
			drawSpanPass(enc, slot.indArgs.buf, useCPU, cnt, base, (s*2+1)*16, stats)
		}
		setSpanState(enc, slot.visAllIds.buf, dsPassB, uniPSO)
		for s := startSpan; s < endSpan; s++ {
			var cnt, base uint32
			if useCPU {
				if s >= len(r.drawList.Spans) || r.drawList.Spans[s].DrawCount == 0 {
					continue
				}
				cnt, base = r.drawList.Spans[s].DrawCount, r.drawList.Spans[s].DrawStart
			}
			if useCPU && blitPSO != 0 && len(r.tiles.active) > 0 {
				spanFirst, spanEnd := uint32(0), uint32(len(sc.Items))
				if s < len(sc.Spans) {
					spanFirst = sc.Spans[s].FirstItem
					spanEnd = spanFirst + sc.Spans[s].ItemCount
				}
				r.drawSpanWithTileCache(enc, sc, slot, uniPSO, dsPassB, blitPSO, base, cnt, spanFirst, spanEnd, curScissor, stats, res)
				continue
			}
			drawSpanPass(enc, slot.indArgs.buf, useCPU, cnt, base, (s*2)*16, stats)
			if useCPU && r.hasCustomItems && res.Materials != nil && r.drawCustomInSpan(enc, sc, base, cnt, slot, ezPSO != 0, stats, res) {
				r.bindAllMainResources(enc, slot)
				r.bindSpanUniforms(enc)
				setSpanState(enc, slot.visAllIds.buf, dsPassB, uniPSO)
			}
		}
	}
	fullScissor := [4]int{0, 0, r.width, r.height}
	if !multiScissor {
		drawOne(fullScissor)
		return
	}
	for _, dr := range sc.DirtyRects {
		if x0, y0, x1, y1, ok := scissorPxBounds(dr, r.scale, r.width, r.height); ok {
			setScissorBounds(enc, x0, y0, x1, y1)
			drawOne([4]int{x0, y0, x1, y1})
		}
	}
	setScissorBounds(enc, 0, 0, r.width, r.height)
}
func (r *Renderer) drawSpanWithTileCache(enc id, sc *scene.GPUScene, slot *frameSlot, uniPSO, dsPassB, blitPSO id, base, cnt, spanFirst, spanEnd uint32, curScissor [4]int, stats *gpu.FrameStats, res gpu.Resources) {
	indices := r.drawList.DrawIndices
	cursor, remEnd := int(base), min(int(base+cnt), len(indices))
	drawSub := func(s, e int) {
		if e <= s {
			return
		}
		drawSpanPass(enc, 0, true, uint32(e-s), uint32(s), 0, stats)
		if r.hasCustomItems && res.Materials != nil && r.drawCustomInSpan(enc, sc, uint32(s), uint32(e-s), slot, dsPassB != r.dev.dssDisabled, stats, res) {
			r.bindAllMainResources(enc, slot)
			r.bindSpanUniforms(enc)
			setSpanState(enc, slot.visAllIds.buf, dsPassB, uniPSO)
		}
	}
	for ai := range r.tiles.active {
		al := &r.tiles.active[ai]
		if al.desc.ItemStart < spanFirst || al.desc.ItemStart >= spanEnd {
			continue
		}
		endItem := al.desc.ItemStart + al.desc.ItemCount
		beforeEnd := cursor + sort.Search(remEnd-cursor, func(i int) bool {
			return (indices[cursor+i] & 0xFFFFF) >= al.desc.ItemStart
		})
		drawSub(cursor, beforeEnd)
		vx0, vy0, vx1, vy1, ok := scissorPxBounds(al.desc.ViewportRect, r.scale, r.width, r.height)
		if ok {
			sc := [4]int{max(vx0, curScissor[0]), max(vy0, curScissor[1]), min(vx1, curScissor[2]), min(vy1, curScissor[3])}
			if sc[2] > sc[0] && sc[3] > sc[1] {
				r.tiles.compositeLayer(r, enc, blitPSO, al, sc, stats)
				setScissorBounds(enc, curScissor[0], curScissor[1], curScissor[2], curScissor[3])
				r.bindAllMainResources(enc, slot)
				r.bindSpanUniforms(enc)
				setSpanState(enc, slot.visAllIds.buf, dsPassB, uniPSO)
			}
		}
		afterStart := beforeEnd + sort.Search(remEnd-beforeEnd, func(i int) bool {
			return (indices[beforeEnd+i] & 0xFFFFF) >= endItem
		})
		cursor = afterStart
	}
	drawSub(cursor, remEnd)
}
func (r *Renderer) drawCustomInSpan(enc id, sc *scene.GPUScene, drawStart, drawCount uint32, slot *frameSlot, useDepth bool, stats *gpu.FrameStats, res gpu.Resources) bool {
	end, zeroTex, drew := min(int(drawStart+drawCount), len(r.drawList.DrawIndices)), r.store.ensureZeroTex(), false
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
		if entry, ok := res.Materials.Get(matID); matID == 0 || !ok {
			continue
		} else if pso, err := r.dev.customPipeline(entry, r.pixelFmt, useDepth); err == nil && pso != 0 {
			if !drew {
				msg2(enc, selSetFragmentSamplerStateAtIndex, uintptr(r.dev.samplerLinear), 0)
				msg2(enc, selSetFragmentSamplerStateAtIndex, uintptr(r.dev.samplerNearest), 1)
				drew = true
			}
			msg1(enc, selSetRenderPipelineState, uintptr(pso))
			r.binds.vbufs = [8]uintptr{uintptr(slot.items.buf), uintptr(slot.xforms.buf), uintptr(slot.params.buf), uintptr(slot.visAllIds.buf)}
			r.binds.setVertexBuffers(enc, 0, 4)
			msg3(enc, selSetVertexBytesLengthAtIndex, uintptr(unsafe.Pointer(&r.binds.uni)), unsafe.Sizeof(r.binds.uni), 4)
			for t := range 4 {
				tex := zeroTex
				if int(bindID) > 0 && int(bindID) < len(sc.CustomBindings) && res.Textures != nil && sc.CustomBindings[bindID].Tex[t] != 0 {
					if ext, ok := r.store.ensureExternal(res.Textures, sc.CustomBindings[bindID].Tex[t], r.frameSeq.Load()); ok && ext.tex != 0 {
						tex = ext.tex
					}
				}
				msg2(enc, selSetFragmentTextureAtIndex, uintptr(tex), uintptr(t))
			}
			msg5(enc, selDrawPrimitivesInstanced, uintptr(mtlPrimitiveTypeTriangleStrip), 0, 4, 1, uintptr(idx))
			stats.CustomDraws++
		}
	}
	return drew
}
func (r *Renderer) ensureTransientTex(t *transientTex, minW, minH int, pf, usage uint64) id {
	if t.tex != 0 && t.w >= minW && t.h >= minH && t.fmt == pf {
		return t.tex
	}
	r.resSet.releaseTex(t.tex)
	tex := createTexture2DWithSwizzle(r.dev.mtlDev, pf, minW, minH, mtlStorageModePrivate, usage, 0)
	r.resSet.add(tex)
	r.resSet.commit()
	*t = transientTex{tex, minW, minH, pf}
	return tex
}
