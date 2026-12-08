//go:build darwin

package metal

import (
	"math"
	"runtime"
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
	r.waitSlot(r.curSlot)
	slot, seq := &r.slots[r.curSlot], r.frameSeq.Add(1)
	slot.ensureAllStatic(r.dev.mtlDev, r.resSet)
	if res.Textures != nil {
		res.Textures.AdvanceFrame()
	}
	if res.Materials != nil {
		res.Materials.AdvanceFrame()
	}
	var targetTex, drawable id
	if r.isOffscreen {
		if targetTex = r.offscreenTex; targetTex == 0 {
			return stats, gpu.ErrFrameSkipped
		}
	} else {
		if drawable = r.fetcher.take(r.metalLayer); drawable == 0 {
			return stats, gpu.ErrFrameSkipped
		}
		targetTex = msg0(drawable, selTexture)
		r.recordDrawableSurface(r.drawableSurfaceID(targetTex), seq)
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
		for sm, kIdx := unsafe.Slice((*uint16)(slot.texSlotMap.ptr), 65536), 0; kIdx < len(r.texSlotClear); kIdx++ {
			sm[r.texSlotClear[kIdx]] = 0
		}
		r.texSlotClear = r.texSlotClear[:0]
	}
	clear(r.boundTexs[:])
	r.nextTexIdx, r.nextMetaIdx, r.backdropCount, r.curLayerDepth = 0, 8, 0, 0
	r.hasCustomItems, r.mainRE, r.mainOpened, r.waitCompute, r.waitRenderFence, r.scratchCleared = false, 0, false, false, false, false
	r.resolveSceneTextures(sc, res, seq, slot)
	r.uploadScenePools(sc, slot, &stats)
	useCPU := plan.CullMode == scene.CullCPU || r.hasCustomItems
	nItems, nSpans := uint32(len(sc.Items)), uint32(len(sc.Spans))
	nChunks := (nItems + 63) / 64
	r.prepareSpansAndCull(sc, useCPU, slot, nItems, nSpans, nChunks, vpW, vpH, &stats)
	r.store.endBlitIfOpen()
	r.resSet.commit()
	needTBDR := plan.Mode == gpu.RDGLowerTBDRMemoryless && len(sc.LayerOps) > 0
	psos, err := r.dev.ensurePSOSet(r.pixelFmt, needTBDR)
	if err != nil {
		msg0(cmd, selCommit)
		msg0(cmd, selWaitUntilCompleted)
		releaseObj(cmd)
		releaseObj(drawable)
		return stats, err
	}
	r.prepareAtlasBindings(whiteTex, zeroTex)
	for i := range plan.Passes {
		p := &plan.Passes[i]
		hasTgt := p.TargetIdx >= 0 && int(p.TargetIdx) < len(plan.Targets)
		switch p.Kind {
		case gpu.RDGPassScatterPatch, gpu.RDGPassGPUCull:
			if p.Kind == gpu.RDGPassScatterPatch || (!useCPU && nItems > 0) {
				r.encodeComputeCullOrPatch(cmd, slot, p.Kind == gpu.RDGPassScatterPatch, nItems, nSpans, nChunks, uint32(len(sc.Patches)), vpW, vpH, scale)
				r.waitCompute = true
			}
		case gpu.RDGPassComputeROIBlur:
			if hasTgt && plan.Targets[p.TargetIdx].Width > 0 && plan.Targets[p.TargetIdx].Height > 0 {
				r.ensureMainRE(cmd, targetTex, slot, needTBDR, sc.ClearColor)
				r.closeMainRE(true)
				r.encodeROIBlur(cmd, targetTex, slot, plan.Targets[p.TargetIdx], p, scale)
				r.waitCompute = true
				stats.BlurPasses++
			}
		case gpu.RDGPassExport:
			if hasTgt && plan.Targets[p.TargetIdx].Width > 0 && plan.Targets[p.TargetIdx].Height > 0 && plan.Targets[p.TargetIdx].ExportID != 0 {
				r.encodeExportPass(cmd, targetTex, needTBDR, p, plan.Targets[p.TargetIdx], sc.ClearColor, slot, psos.blitBGRA8, scale, &stats)
			}
		case gpu.RDGPassLayerPush, gpu.RDGPassLayerPop, gpu.RDGPassScratchGroup:
			r.encodeLayerOp(cmd, targetTex, needTBDR, p, sc, slot, psos, vpW, vpH, &stats)
		case gpu.RDGPassMainRender:
			if hasTgt && !needTBDR {
				r.closeMainRE(false)
				td, loadAct := plan.Targets[p.TargetIdx], uint64(mtlLoadActionLoad)
				sTex := r.ensureTransientTex(&r.scratchTex, max(int(math.Ceil(td.TempSlotRect.X+td.TempSlotRect.W)), 2048), max(int(math.Ceil(td.TempSlotRect.Y+td.TempSlotRect.H)), 1024), r.pixelFmt, mtlTextureUsageRenderTarget|mtlTextureUsageShaderRead)
				if !r.scratchCleared {
					loadAct, r.scratchCleared = mtlLoadActionClear, true
				}
				r.renderScratchTarget(cmd, sTex, r.scratchTex.w, r.scratchTex.h, loadAct, td.TempSlotRect, sc, useCPU, p, slot, psos.unifiedNoDepth, vpW, vpH, scale, &stats, res)
				continue
			}
			re := r.ensureMainRE(cmd, targetTex, slot, needTBDR, sc.ClearColor)
			ezPSO, uniPSO := psos.earlyZ1, psos.unified1
			if needTBDR {
				ezPSO, uniPSO = psos.earlyZ5, psos.unified5[min(r.slotAt(p.TargetIdx, 0), 4)]
			}
			r.binds.uni = frameUniformsGPU{ItemCount: nItems, SpanCount: nSpans, VPW: vpW, VPH: vpH, Scale: scale, TargetW: vpW, TargetH: vpH, BackdropCount: r.backdropCount}
			r.encodeSpanRange(re, sc, useCPU, p, slot, uniPSO, ezPSO, &stats, res)
		}
	}
	if !r.mainOpened {
		r.ensureMainRE(cmd, targetTex, slot, needTBDR, sc.ClearColor)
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
func (r *Renderer) ensureMainRE(cmd, targetTex id, slot *frameSlot, needTBDR bool, cc [4]float32) id {
	if r.mainRE != 0 {
		return r.mainRE
	}
	cLoad := uint64(mtlLoadActionLoad)
	if !r.mainOpened {
		cLoad, r.mainOpened = mtlLoadActionClear, true
	}
	r.mainRE = r.beginMainRenderPass(cmd, targetTex, r.width, r.height, cLoad, cc, mtlLoadActionClear, needTBDR)
	if r.waitCompute || r.waitRenderFence {
		msg2(r.mainRE, selWaitForFenceBeforeStages, uintptr(r.fence), uintptr(mtlRenderStageVertex|mtlRenderStageFragment))
		r.waitCompute, r.waitRenderFence = false, false
	}
	r.bindAllMainResources(r.mainRE, slot)
	return r.mainRE
}
func (r *Renderer) renderScratchTarget(cmd, tex id, w, h int, loadAct uint64, scissorRect geom.RectF, sc *scene.GPUScene, useCPU bool, p *gpu.RDGPass, slot *frameSlot, uniPSO id, vpW, vpH, scale float32, stats *gpu.FrameStats, res gpu.Resources) {
	sre := r.beginSimplePass(cmd, tex, w, h, loadAct)
	if r.waitCompute {
		msg2(sre, selWaitForFenceBeforeStages, uintptr(r.fence), uintptr(mtlRenderStageVertex|mtlRenderStageFragment))
		r.waitCompute = false
	}
	if scissorRect.W > 0 && scissorRect.H > 0 {
		x0, y0 := max(int(math.Floor(scissorRect.X)), 0), max(int(math.Floor(scissorRect.Y)), 0)
		x1, y1 := min(int(math.Ceil(scissorRect.X+scissorRect.W)), w), min(int(math.Ceil(scissorRect.Y+scissorRect.H)), h)
		if x1 > x0 && y1 > y0 {
			setScissor(sre, mtlScissorRect{uint64(x0), uint64(y0), uint64(x1 - x0), uint64(y1 - y0)})
		}
	}
	r.bindAllMainResources(sre, slot)
	r.binds.uni = frameUniformsGPU{ItemCount: uint32(len(sc.Items)), SpanCount: uint32(len(sc.Spans)), VPW: vpW, VPH: vpH, Scale: scale, OriginX: float32(p.CopyROI.X), OriginY: float32(p.CopyROI.Y), TargetW: float32(w) / scale, TargetH: float32(h) / scale, DstOffX: float32(scissorRect.X) / scale, DstOffY: float32(scissorRect.Y) / scale, BackdropCount: r.backdropCount}
	r.encodeSpanRange(sre, sc, useCPU, p, slot, uniPSO, 0, stats, res)
	msg2(sre, selUpdateFenceAfterStages, uintptr(r.fence), uintptr(mtlRenderStageFragment))
	r.waitRenderFence = true
	msg0(sre, selEndEncoding)
}
func (r *Renderer) encodeExportPass(cmd, targetTex id, needTBDR bool, p *gpu.RDGPass, td gpu.RDGTargetDesc, cc [4]float32, slot *frameSlot, blitPSO id, scale float32, stats *gpu.FrameStats) {
	r.ensureMainRE(cmd, targetTex, slot, needTBDR, cc)
	r.closeMainRE(true)
	ert := r.ensureExportRT(td.ExportID, int(td.Width), int(td.Height))
	if ert == nil || ert.tex == 0 {
		return
	}
	sre := r.beginSimplePass(cmd, ert.tex, ert.w, ert.h, mtlLoadActionClear)
	if r.waitRenderFence {
		msg2(sre, selWaitForFenceBeforeStages, uintptr(r.fence), uintptr(mtlRenderStageFragment))
		r.waitRenderFence = false
	}
	if !r.dev.hasResidencySet {
		r.resSet.useRenderResource(sre, targetTex, mtlResourceUsageRead)
	}
	msg2(sre, selSetFragmentTextureAtIndex, uintptr(targetTex), 0)
	r.binds.gop = groupOpUniformsGPU{Rect: [4]float32{0, 0, float32(ert.w), float32(ert.h)}, AtlasRect: [4]float32{float32(math.Floor(p.CopyROI.X * float64(scale))), float32(math.Floor(p.CopyROI.Y * float64(scale))), float32(ert.w), float32(ert.h)}, VPW: float32(ert.w), VPH: float32(ert.h), Alpha: 1}
	r.drawLayerQuad(sre, blitPSO, false, stats)
	msg0(sre, selEndEncoding)
	ert.signalVal = r.eventVal.Add(1)
	msg2(cmd, selEncodeSignalEventValue, uintptr(r.sharedEvent), uintptr(ert.signalVal))
}
func (r *Renderer) encodeLayerOp(cmd, targetTex id, needTBDR bool, p *gpu.RDGPass, sc *scene.GPUScene, slot *frameSlot, psos *corePSOs, vpW, vpH float32, stats *gpu.FrameStats) {
	isMask := p.LayerOpIdx >= 0 && int(p.LayerOpIdx) < len(sc.LayerOps) && sc.LayerOps[p.LayerOpIdx].Kind == scene.LayerOpMaskBegin
	if p.Kind == gpu.RDGPassLayerPush {
		re := r.ensureMainRE(cmd, targetTex, slot, needTBDR, sc.ClearColor)
		r.curLayerDepth++
		ds := uint32(min(r.curLayerDepth, 4))
		if p.TargetIdx >= 0 && int(p.TargetIdx) < len(r.targetSlots) {
			r.targetSlots[p.TargetIdx] = uint8(ds)
		}
		r.binds.gop = groupOpUniformsGPU{Rect: [4]float32{float32(p.CopyROI.X), float32(p.CopyROI.Y), float32(p.CopyROI.W), float32(p.CopyROI.H)}, VPW: vpW, VPH: vpH, DstSlot: ds}
		r.drawLayerQuad(re, psos.layerPush5[ds], false, stats)
		return
	}
	if p.Kind == gpu.RDGPassLayerPop && r.curLayerDepth > 0 {
		r.curLayerDepth--
	}
	if isMask {
		return
	}
	alpha, cf := float32(1), [4]float32{}
	if p.LayerOpIdx >= 0 && int(p.LayerOpIdx) < len(sc.LayerOps) {
		alpha, cf = sc.LayerOps[p.LayerOpIdx].Opacity, sc.LayerOps[p.LayerOpIdx].ColorFilter
	}
	if p.Kind == gpu.RDGPassScratchGroup {
		r.closeMainRE(true)
		sTex := r.ensureTransientTex(&r.scratchTex, 2048, 1024, r.pixelFmt, mtlTextureUsageRenderTarget|mtlTextureUsageShaderRead)
		re := r.ensureMainRE(cmd, targetTex, slot, needTBDR, sc.ClearColor)
		if psos.scratchPop != 0 && sTex != 0 {
			msg2(re, selSetFragmentTextureAtIndex, uintptr(sTex), 0)
			msg2(re, selSetFragmentTextureAtIndex, uintptr(sTex), 1)
			r.setGroupOp(p, cf, vpW, vpH, alpha, 0, 0, 0, float32(r.scratchTex.w), float32(r.scratchTex.h))
			r.drawLayerQuad(re, psos.scratchPop, true, stats)
		}
		return
	}
	re := r.ensureMainRE(cmd, targetTex, slot, needTBDR, sc.ClearColor)
	ds := uint32(min(r.curLayerDepth, 4))
	ss, ms := r.slotAt(p.TargetIdx, uint32(min(r.curLayerDepth+1, 4))), uint32(0)
	if p.Mask != scene.MaskNone {
		ms = r.slotAt(p.SecondaryTargetIdx, 0)
	}
	r.setGroupOp(p, cf, vpW, vpH, alpha, ds, ss, ms, 0, 0)
	r.drawLayerQuad(re, psos.layerPop5[ds], true, stats)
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
func (r *Renderer) setGroupOp(p *gpu.RDGPass, cf [4]float32, vpW, vpH, alpha float32, ds, ss, ms uint32, sw, sh float32) {
	r.binds.gop = groupOpUniformsGPU{
		[4]float32{float32(p.CopyROI.X), float32(p.CopyROI.Y), float32(p.CopyROI.W), float32(p.CopyROI.H)},
		[4]float32{float32(p.AtlasSlotRect.X), float32(p.AtlasSlotRect.Y), float32(p.AtlasSlotRect.W), float32(p.AtlasSlotRect.H)},
		[4]float32{float32(p.MaskSlotRect.X), float32(p.MaskSlotRect.Y), float32(p.MaskSlotRect.W), float32(p.MaskSlotRect.H)},
		cf, vpW, vpH, alpha, uint32(p.Blend), uint32(p.Mask), ds, ss, ms, sw, sh, 0, 0,
	}
}
func (r *Renderer) uploadScenePools(sc *scene.GPUScene, slot *frameSlot, stats *gpu.FrameStats) {
	d, rs := r.dev.mtlDev, r.resSet
	stats.UploadedBytes += uploadSlice(d, rs, &slot.items, sc.Items) + uploadSlice(d, rs, &slot.bounds, sc.Bounds) +
		uploadSlice(d, rs, &slot.xforms, sc.Transforms) + uploadSlice(d, rs, &slot.clips, sc.Clips) +
		uploadSlice(d, rs, &slot.params, sc.Params) + uploadSlice(d, rs, &slot.glyphInsts, sc.Glyphs) +
		uploadSlice(d, rs, &slot.glyphMetrics, sc.GlyphMetrics) + uploadSlice(d, rs, &slot.curveShapes, sc.CurveShapes) +
		uploadSlice(d, rs, &slot.curveSegs, sc.CurveSegs) + uploadSlice(d, rs, &slot.curveBands, sc.CurveBands) +
		uploadSlice(d, rs, &slot.curveIndices, sc.CurveIndices) + uploadSlice(d, rs, &slot.brushes, sc.Brushes) +
		uploadSlice(d, rs, &slot.gradStops, sc.GradStops) + uploadSlice(d, rs, &slot.patches, sc.Patches)
}
func (r *Renderer) prepareSpansAndCull(sc *scene.GPUScene, useCPU bool, slot *frameSlot, nItems, nSpans, nChunks uint32, vpW, vpH float32, stats *gpu.FrameStats) {
	if cap(r.spansHost) < int(nSpans) {
		r.spansHost = make([]spanDescGPU, nSpans)
	}
	r.spansHost = r.spansHost[:nSpans]
	for i, sp := range sc.Spans {
		c0, c1 := sp.FirstItem/64, (sp.FirstItem+sp.ItemCount+63)/64
		r.spansHost[i] = spanDescGPU{sp.FirstItem, sp.ItemCount, c0, max(c1-c0, 1)}
	}
	uploadSlice(r.dev.mtlDev, r.resSet, &slot.spans, r.spansHost)
	if useCPU {
		r.cpuCull.Build(sc, nil, geom.RectF{W: float64(vpW), H: float64(vpH)}, &r.drawList)
		uploadSlice(r.dev.mtlDev, r.resSet, &slot.visAllIds, r.drawList.DrawIndices)
		uploadSlice(r.dev.mtlDev, r.resSet, &slot.visOpqIds, r.drawList.OpaqueIndices)
		stats.Instances = uint32(len(r.drawList.DrawIndices))
		return
	}
	for _, b := range [2]*umaBuffer{&slot.cullCounts, &slot.cullOffsets} {
		b.ensure(r.dev.mtlDev, r.resSet, max(uint64(nChunks)*8, 64))
	}
	slot.visAllIds.ensure(r.dev.mtlDev, r.resSet, max(uint64(nItems)*scene.MaxGlyphsPerRun*4, 64))
	slot.visOpqIds.ensure(r.dev.mtlDev, r.resSet, max(uint64(nItems)*4, 64))
	indBytes := max(uint64(max(nSpans, 1))*2*16, 64)
	slot.indArgs.ensure(r.dev.mtlDev, r.resSet, indBytes)
	if slot.indArgs.ptr != nil {
		clear(unsafe.Slice((*byte)(slot.indArgs.ptr), indBytes)) // Zero IndirectArgs[slot] before compute cull
	}
	stats.Instances = nItems
}
func dispatchCompute(ce, pso id, gridX, tgX uint64, uni *frameUniformsGPU, uniIdx uintptr, bufs [7]id, nBuf int) {
	msg1(ce, selSetComputePipelineState, uintptr(pso))
	for i := range nBuf {
		msg3(ce, selSetComputeBufferOffsetAtIndex, uintptr(bufs[i]), 0, uintptr(i))
	}
	msg3(ce, selSetComputeBytesLengthAtIndex, uintptr(unsafe.Pointer(uni)), unsafe.Sizeof(*uni), uniIdx)
	dispatchThreadgroups(ce, mtlSize{gridX, 1, 1}, mtlSize{tgX, 1, 1})
}
func (r *Renderer) encodeComputeCullOrPatch(cmd id, slot *frameSlot, isPatch bool, nItems, nSpans, nChunks, nPatches uint32, vpW, vpH, scale float32) {
	ce := msg0(cmd, selComputeCommandEncoder)
	if r.waitCompute {
		msg1(ce, selWaitForFence, uintptr(r.fence))
	}
	r.binds.uni = frameUniformsGPU{ItemCount: nItems, SpanCount: nSpans, VPW: vpW, VPH: vpH, Scale: scale, PatchCount: nPatches, ChunkCount: nChunks}
	if !r.dev.hasResidencySet {
		for _, b := range slot.allBufs() {
			if b.buf != 0 {
				msg2(ce, selUseResourceUsage, uintptr(b.buf), uintptr(mtlResourceUsageReadWrite))
			}
		}
	}
	if isPatch {
		if tgX := uint64((nPatches + 63) / 64); tgX > 0 {
			dispatchCompute(ce, r.dev.psoScatter, tgX, 64, &r.binds.uni, 3, [7]id{slot.patches.buf, slot.items.buf, slot.bounds.buf}, 3)
		}
	} else {
		dispatchCompute(ce, r.dev.psoCull, uint64(max(nChunks, 1)), 64, &r.binds.uni, 5, [7]id{slot.bounds.buf, slot.xforms.buf, slot.dirtyRects.buf, slot.cullCounts.buf, slot.items.buf}, 5)
		dispatchCompute(ce, r.dev.psoCullSpans, 1, 1, &r.binds.uni, 4, [7]id{slot.cullCounts.buf, slot.cullOffsets.buf, slot.indArgs.buf, slot.spans.buf}, 4)
		dispatchCompute(ce, r.dev.psoCullScatter, uint64(max(nChunks, 1)), 64, &r.binds.uni, 7, [7]id{slot.bounds.buf, slot.xforms.buf, slot.dirtyRects.buf, slot.cullOffsets.buf, slot.visAllIds.buf, slot.visOpqIds.buf, slot.items.buf}, 7)
	}
	msg1(ce, selUpdateFence, uintptr(r.fence))
	msg0(ce, selEndEncoding)
}
func (r *Renderer) encodeROIBlur(cmd, targetTex id, slot *frameSlot, td gpu.RDGTargetDesc, p *gpu.RDGPass, scale float32) {
	bt := r.blurTargets[p.TargetIdx]
	if bt == nil {
		bt = &transientTex{}
		r.blurTargets[p.TargetIdx] = bt
	}
	bTex := r.ensureTransientTex(bt, int(td.Width), int(td.Height), mtlPixelFormatRGBA8Unorm, mtlTextureUsageShaderRead|mtlTextureUsageShaderWrite)
	ce := msg0(cmd, selComputeCommandEncoder)
	if r.waitRenderFence {
		msg1(ce, selWaitForFence, uintptr(r.fence))
		r.waitRenderFence = false
	}
	if !r.dev.hasResidencySet {
		msg2(ce, selUseResourceUsage, uintptr(targetTex), uintptr(mtlResourceUsageRead))
		msg2(ce, selUseResourceUsage, uintptr(bTex), uintptr(mtlResourceUsageReadWrite))
	}
	msg1(ce, selSetComputePipelineState, uintptr(r.dev.psoROIBlur))
	msg2(ce, selSetComputeTextureAtIndex, uintptr(targetTex), 0)
	msg2(ce, selSetComputeTextureAtIndex, uintptr(bTex), 1)
	r.binds.bp = blurParamsGPU{ROIOriginPx: [2]int32{int32(math.Floor(p.CopyROI.X * float64(scale))), int32(math.Floor(p.CopyROI.Y * float64(scale)))}, ROISizePx: [2]int32{int32(td.Width), int32(td.Height)}, RadiusPx: p.BlurRadius * scale}
	msg3(ce, selSetComputeBytesLengthAtIndex, uintptr(unsafe.Pointer(&r.binds.bp)), unsafe.Sizeof(r.binds.bp), 0)
	dispatchThreadgroups(ce, mtlSize{(uint64(td.Width) + 15) / 16, (uint64(td.Height) + 15) / 16, 1}, mtlSize{16, 16, 1})
	msg1(ce, selUpdateFence, uintptr(r.fence))
	msg0(ce, selEndEncoding)
	if r.backdropCount < 7 && r.nextTexIdx < maxBoundTextures {
		r.backdropCount++
		idx := r.nextTexIdx
		r.nextTexIdx++
		r.boundTexs[idx], r.binds.ftexs[16+idx] = bTex, uintptr(bTex)
		r.texMetasHost[r.backdropCount] = texMetaGPU{TexIdx: uint32(idx), ROIRect: [4]float32{float32(p.CopyROI.X), float32(p.CopyROI.Y), float32(p.CopyROI.W), float32(p.CopyROI.H)}}
		if slot.texMetas.ptr != nil {
			copy(unsafe.Slice((*texMetaGPU)(slot.texMetas.ptr), 64), r.texMetasHost[:])
		}
	}
}
func (r *Renderer) resolveSceneTextures(sc *scene.GPUScene, res gpu.Resources, seq uint64, slot *frameSlot) {
	if slot.texSlotMap.ptr == nil {
		return
	}
	slotMap := unsafe.Slice((*uint16)(slot.texSlotMap.ptr), 65536)
	for i := range sc.Items {
		kind, pidRaw, _ := scene.UnpackItemKind(sc.Items[i].Kind)
		if kind == scene.KindCustom {
			r.hasCustomItems = true
			continue
		}
		pid := uint16(pidRaw)
		if kind != scene.KindImage || pid == 0 || (res.Images == nil && res.Textures == nil) {
			continue
		}
		_, flags := scene.UnpackXFFlags(sc.Items[i].XFFlags)
		isExt, packed := flags&scene.FlagExternalTex != 0, slotMap[pid]
		if (!isExt && packed&0xFF != 0) || (isExt && packed>>8 != 0) || r.nextMetaIdx >= 64 || r.nextTexIdx >= maxBoundTextures {
			continue
		}
		var tex, texUV id
		var tf uint32
		if !isExt {
			tex = r.store.ensureImage(res.Images, pid, seq)
		} else if ext, ok := r.store.ensureExternal(res.Textures, pid, seq); ok {
			tex, texUV = ext.tex, ext.texUV
			if ext.fmt == gpu.TexFormatNV12 && texUV != 0 {
				tf = (1 << 2) | [3]uint32{0, 1 << 3, 1 << 4}[min(int(ext.cs), 2)]
				if ext.rng == gpu.YCbCrRangeFull {
					tf |= 1 << 5
				}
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
		if isExt {
			slotMap[pid] = (packed & 0x00FF) | (uint16(mIdx) << 8)
		} else {
			slotMap[pid] = (packed & 0xFF00) | uint16(mIdx)
		}
	}
	if slot.texMetas.ptr != nil {
		copy(unsafe.Slice((*texMetaGPU)(slot.texMetas.ptr), 64), r.texMetasHost[:])
	}
}
func nonZero(a, b id) id {
	if a != 0 {
		return a
	}
	return b
}
func (r *Renderer) prepareAtlasBindings(whiteTex, zeroTex id) {
	for i := range maxTrackedAtlasPages {
		r.binds.ftexs[i] = uintptr(nonZero(r.store.atlasTexture(scene.AtlasMask, uint16(i)), nonZero(r.store.atlasTexture(scene.AtlasShape, uint16(i)), whiteTex)))
		r.binds.ftexs[8+i] = uintptr(nonZero(r.store.atlasTexture(scene.AtlasColor, uint16(i)), zeroTex))
	}
	for i, t := range r.boundTexs {
		r.binds.ftexs[16+i] = uintptr(nonZero(t, zeroTex))
	}
}
func (r *Renderer) bindAllMainResources(enc id, slot *frameSlot) {
	r.binds.vbufs = [8]uintptr{uintptr(slot.items.buf), uintptr(slot.xforms.buf), uintptr(slot.glyphInsts.buf), uintptr(slot.glyphMetrics.buf), uintptr(slot.curveShapes.buf), uintptr(slot.visAllIds.buf)}
	r.binds.voffs, r.binds.foffs = [8]uintptr{}, [8]uintptr{}
	r.binds.setVertexBuffers(enc, 0, 6)
	r.binds.fbufs = [8]uintptr{uintptr(slot.items.buf), uintptr(slot.xforms.buf), uintptr(slot.clips.buf), uintptr(slot.params.buf), uintptr(slot.glyphInsts.buf), uintptr(slot.glyphMetrics.buf), uintptr(slot.curveShapes.buf), uintptr(slot.curveSegs.buf)}
	r.binds.setFragmentBuffers(enc, 0, 8)
	r.binds.fbufs = [8]uintptr{uintptr(slot.curveBands.buf), uintptr(slot.curveIndices.buf), uintptr(slot.brushes.buf), uintptr(slot.gradStops.buf), uintptr(slot.texSlotMap.buf), uintptr(slot.texMetas.buf)}
	r.binds.setFragmentBuffers(enc, 8, 6)
	r.binds.setFragmentTextures(enc, 0, 64)
	if !r.dev.hasResidencySet {
		for _, b := range slot.allBufs() {
			r.resSet.useRenderResource(enc, b.buf, mtlResourceUsageRead)
		}
		for _, t := range r.binds.ftexs {
			r.resSet.useRenderResource(enc, id(t), mtlResourceUsageRead)
		}
	}
}
func bindFrameUniforms(enc id, uni *frameUniformsGPU) {
	msg3(enc, selSetVertexBytesLengthAtIndex, uintptr(unsafe.Pointer(uni)), unsafe.Sizeof(*uni), 6)
	msg3(enc, selSetFragmentBytesLengthAtIndex, uintptr(unsafe.Pointer(uni)), unsafe.Sizeof(*uni), 14)
}
func drawSpanPass(enc, indBuf, idxBuf, dss, pso id, useCPU bool, cnt, base uint32, indOff int, stats *gpu.FrameStats) {
	msg3(enc, selSetVertexBufferOffsetAtIndex, uintptr(idxBuf), 0, 5)
	msg1(enc, selSetDepthStencilState, uintptr(dss))
	msg1(enc, selSetRenderPipelineState, uintptr(pso))
	if useCPU {
		msg5(enc, selDrawPrimitivesInstanced, uintptr(mtlPrimitiveTypeTriangleStrip), 0, 4, uintptr(cnt), uintptr(base))
	} else {
		msg3(enc, selDrawPrimitivesIndirect, uintptr(mtlPrimitiveTypeTriangleStrip), uintptr(indBuf), uintptr(indOff))
	}
	stats.Draws++
}
func (r *Renderer) encodeSpanRange(enc id, sc *scene.GPUScene, useCPU bool, p *gpu.RDGPass, slot *frameSlot, uniPSO, ezPSO id, stats *gpu.FrameStats, res gpu.Resources) {
	bindFrameUniforms(enc, &r.binds.uni)
	startSpan, endSpan := int(p.SpanStart), int(p.SpanStart+p.SpanCount)
	if endSpan == startSpan && len(sc.Spans) == 0 && len(sc.Items) > 0 {
		endSpan = 1
	}
	dsPassB := r.dev.dssDisabled
	if ezPSO != 0 {
		dsPassB = r.dev.dssPassBTestLE
	}
	for s := startSpan; s < endSpan; s++ {
		wantPassA := ezPSO != 0 && (s >= len(sc.Spans) || sc.Spans[s].DepthBiasPassA)
		var opqCnt, opqBase, allCnt, allBase uint32
		if useCPU {
			if s >= len(r.drawList.Spans) {
				continue
			}
			sr := r.drawList.Spans[s]
			opqCnt, opqBase, allCnt, allBase = sr.OpaqueCount, sr.OpaqueStart, sr.DrawCount, sr.DrawStart
		}
		if wantPassA && (!useCPU || opqCnt > 0) {
			drawSpanPass(enc, slot.indArgs.buf, slot.visOpqIds.buf, r.dev.dssPassAWriteLess, ezPSO, useCPU, opqCnt, opqBase, (s*2+1)*16, stats)
		}
		if !useCPU || allCnt > 0 {
			drawSpanPass(enc, slot.indArgs.buf, slot.visAllIds.buf, dsPassB, uniPSO, useCPU, allCnt, allBase, (s*2)*16, stats)
			if useCPU && r.hasCustomItems && res.Materials != nil {
				r.drawCustomInSpan(enc, sc, allBase, allCnt, slot, ezPSO != 0, stats, res)
				r.bindAllMainResources(enc, slot)
				bindFrameUniforms(enc, &r.binds.uni)
			}
		}
	}
}
func (r *Renderer) drawCustomInSpan(enc id, sc *scene.GPUScene, drawStart, drawCount uint32, slot *frameSlot, useDepth bool, stats *gpu.FrameStats, res gpu.Resources) {
	end, zeroTex := min(int(drawStart+drawCount), len(r.drawList.DrawIndices)), r.store.ensureZeroTex()
	msg2(enc, selSetFragmentSamplerStateAtIndex, uintptr(r.dev.samplerLinear), 0)
	msg2(enc, selSetFragmentSamplerStateAtIndex, uintptr(r.dev.samplerNearest), 1)
	for idx := int(drawStart); idx < end; idx++ {
		itemIdx := r.drawList.DrawIndices[idx] & 0xFFFFF
		if int(itemIdx) >= len(sc.Items) {
			continue
		}
		if kind, matID, _ := scene.UnpackItemKind(sc.Items[itemIdx].Kind); kind == scene.KindCustom && matID != 0 {
			if entry, ok := res.Materials.Get(uint16(matID)); ok {
				if pso, err := r.dev.customPipeline(entry, r.pixelFmt, useDepth); err == nil && pso != 0 {
					msg1(enc, selSetRenderPipelineState, uintptr(pso))
					r.binds.vbufs = [8]uintptr{uintptr(slot.items.buf), uintptr(slot.xforms.buf), uintptr(slot.params.buf), uintptr(slot.visAllIds.buf)}
					r.binds.setVertexBuffers(enc, 0, 4)
					msg3(enc, selSetVertexBytesLengthAtIndex, uintptr(unsafe.Pointer(&r.binds.uni)), unsafe.Sizeof(r.binds.uni), 4)
					for t := range 4 {
						tex := zeroTex
						if bid := int(sc.Items[itemIdx].Extra0); bid > 0 && bid < len(sc.CustomBindings) && res.Textures != nil && sc.CustomBindings[bid].Tex[t] != 0 {
							if ext, ok := r.store.ensureExternal(res.Textures, sc.CustomBindings[bid].Tex[t], r.frameSeq.Load()); ok && ext.tex != 0 {
								tex = ext.tex
							}
						}
						msg2(enc, selSetFragmentTextureAtIndex, uintptr(tex), uintptr(t))
					}
					msg5(enc, selDrawPrimitivesInstanced, uintptr(mtlPrimitiveTypeTriangleStrip), 0, 4, 1, uintptr(idx))
					stats.CustomDraws++
				}
			}
		}
	}
}
func (r *Renderer) ensureTransientTex(t *transientTex, minW, minH int, pf, usage uint64) id {
	if t.tex != 0 && t.w >= minW && t.h >= minH && t.fmt == pf {
		return t.tex
	}
	r.resSet.releaseTex(t.tex)
	tex := createPrivateTexture2D(r.dev.mtlDev, pf, minW, minH, usage)
	r.resSet.add(tex)
	r.resSet.commit()
	*t = transientTex{tex, minW, minH, pf}
	return tex
}
func (r *Renderer) ensureExportRT(exportID uint16, w, h int) *exportRT {
	if ert := r.exportRTs[exportID]; ert != nil && ert.w == w && ert.h == h && ert.tex != 0 {
		return ert
	} else if ert != nil {
		r.resSet.releaseTex(ert.tex)
		cfRelease(ert.iosurf)
	}
	surf := CreateBGRAIOSurface(w, h)
	tex := createIOSurfaceTexture2D(r.dev.mtlDev, mtlPixelFormatBGRA8Unorm, w, h, surf, 0)
	if tex == 0 {
		cfRelease(surf)
		surf, tex = 0, createPrivateTexture2D(r.dev.mtlDev, mtlPixelFormatBGRA8Unorm, w, h, mtlTextureUsageRenderTarget|mtlTextureUsageShaderRead)
	}
	r.resSet.add(tex)
	r.resSet.commit()
	ert := &exportRT{tex, surf, w, h, 0}
	r.exportRTs[exportID] = ert
	return ert
}
