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
	// Guard repeated Render() calls without an intervening Present() so in-flight cmd/drawable never leak.
	if r.curCmd != 0 {
		msg0(r.curCmd, selCommit)
		if r.isOffscreen {
			r.finishSlot(r.curSlot, r.curCmd)
		} else {
			r.slots[r.curSlot].cmd, r.curSlot = r.curCmd, (r.curSlot+1)%maxInFlight
		}
		releaseObj(r.curDrawable)
		r.curCmd, r.curDrawable, r.curSync = 0, 0, false
	}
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
	}
	r.finishSlot(r.curSlot, r.slots[r.curSlot].cmd)
	r.slots[r.curSlot].cmd = 0
	slot, seq := &r.slots[r.curSlot], r.frameSeq.Add(1)
	r.curFrameSeq = seq
	r.fence, r.computeFence = slot.fence, slot.computeFence
	slot.ensureAllStatic(r.dev.mtlDev, r.resSet)
	if res.Textures != nil {
		r.lastTexReg = res.Textures
	}
	res.Textures.AdvanceFrame()
	res.Materials.AdvanceFrame()
	var canPartial bool
	if r.isOffscreen {
		canPartial = !r.needFullFrame && r.offscreenRendered && r.offscreenTex != 0
	} else {
		canPartial = r.resolveLiveDrawablePartial(textureIOSurfaceID(targetTex), seq)
	}
	r.lastQueriedSurfID, r.lastQueriedAge = 0, 0
	tStart := time.Now()
	cmd := msg0(r.dev.queue, selCommandBufferWithUnretainedRefs)
	if cmd == 0 {
		releaseObj(drawable)
		return stats, gpu.ErrDeviceLost
	}
	msg0(cmd, selRetain)
	r.store.beginFrame(cmd, r.curSlot)
	whiteTex, zeroTex := r.store.ensureWhiteTex(), r.store.ensureZeroTex()
	if r.store.hasVolatileAtlas && reclaimVolatileAtlases(r.store, &r.atlasSync) {
		r.needFullFrame = true
		canPartial = false
	}
	if res.MaskAtlas != nil || res.ShapeAtlas != nil || res.ColorAtlas != nil {
		ss := r.atlasSync.Sync(res, r.store)
		stats.UploadedBytes, stats.StagedCopies = stats.UploadedBytes+ss.UploadedBytes, stats.StagedCopies+ss.PartialRects+ss.FullPages
	}
	r.store.sweepEvicted(res.Images, res.Textures)
	r.trimIdleTransients(seq)
	baseScale := max(r.scale, 1)
	scale, vpW, vpH := posOr(sc.Scale, baseScale), posOr(sc.LayoutWidth, float32(r.width)/baseScale), posOr(sc.LayoutHeight, float32(r.height)/baseScale)
	if slot.texSlotMap.buf != 0 && !slot.texSlotMap.volatile && slot.texSlotMap.ptr != nil && len(slot.texSlotClear) > 0 {
		sm := unsafe.Slice((*uint16)(slot.texSlotMap.ptr), 65536)
		for _, k := range slot.texSlotClear {
			sm[k] = 0
		}
		slot.texSlotClear = slot.texSlotClear[:0]
	}
	clear(r.boundTexs[:])
	clear(r.texMetasHost[:8])
	if cap(r.targetSlots) < len(plan.Targets) {
		r.targetSlots = make([]uint8, len(plan.Targets))
	} else {
		r.targetSlots = r.targetSlots[:len(plan.Targets)]
		clear(r.targetSlots)
	}
	if cap(r.blurTargetSlot) < len(plan.Targets) {
		r.blurTargetSlot = make([]int32, len(plan.Targets))
	} else {
		r.blurTargetSlot = r.blurTargetSlot[:len(plan.Targets)]
		clear(r.blurTargetSlot)
	}
	r.frameBlurIdx = 0
	r.waitEvents = r.waitEvents[:0]
	r.nextTexIdx, r.nextMetaIdx, r.backdropCount, r.curLayerDepth = 0, 8, 0, 0
	r.hasCustomItems, r.mainRE, r.mainOpened, r.waitCompute, r.waitRenderFence, r.scratchCleared, r.uniBound = false, 0, false, false, false, false, false
	tbdrAtts, tbdrTier := 0, -1
	tbdrNeedPrivate, mainNeedStore := false, false
	if plan.Mode == gpu.RDGLowerTBDRMemoryless && len(sc.LayerOps) > 0 {
		d, maxD := 0, 0
		for i := range plan.Passes {
			pk := plan.Passes[i].Kind
			switch pk {
			case gpu.RDGPassLayerPush:
				d++
				maxD = max(maxD, d)
			case gpu.RDGPassLayerPop:
				if d > 0 {
					d--
				}
			case gpu.RDGPassComputeROIBlur, gpu.RDGPassExport, gpu.RDGPassScratchGroup:
				mainNeedStore = true
				if d > 0 {
					tbdrNeedPrivate = true
				}
			case gpu.RDGPassMainRender:
				if tIdx := plan.Passes[i].TargetIdx; tIdx >= 0 && int(tIdx) < len(plan.Targets) && !plan.Targets[tIdx].Memoryless {
					mainNeedStore = true
					if d > 0 {
						tbdrNeedPrivate = true
					}
				}
			}
		}
		tbdrAtts, tbdrTier = [4]int{0, 1, 2, 4}[min(maxD, 3)], [4]int{-1, 0, 1, 2}[min(maxD, 3)]
	} else {
		for i := range plan.Passes {
			pk := plan.Passes[i].Kind
			if pk == gpu.RDGPassComputeROIBlur || pk == gpu.RDGPassExport || (pk == gpu.RDGPassScratchGroup && !r.dev.supportsFramebufferFetch) {
				mainNeedStore = true
				break
			}
		}
	}
	if !r.dev.supportsFramebufferFetch && len(sc.LayerOps) > 0 {
		mainNeedStore = true
	}
	r.resolveSceneTextures(sc, res, seq, slot, &mainNeedStore)
	r.tbdrForcePrivate, r.mainPassStore = tbdrNeedPrivate, mainNeedStore || tbdrNeedPrivate

	var activeDirty []geom.RectF
	partialDirty := false
	if canPartial && len(sc.DirtyRects) > 0 && !r.needFullFrame && tbdrAtts == 0 {
		r.activeDirtyBuf = append(r.activeDirtyBuf[:0], sc.DirtyRects...)
		partialOK := true
		for i := range sc.LayerOps {
			op := sc.LayerOps[i]
			if op.Kind == scene.LayerOpExport && !op.ExportOnly {
				partialOK = false
				break
			}
			pad := float64(op.EffectPad)
			if op.BlurRadius > 0 {
				pad = max(pad, math.Ceil(float64(op.BlurRadius)*3))
			}
			b := geom.RectF{X: max(op.Bounds.X-pad, 0), Y: max(op.Bounds.Y-pad, 0), W: min(op.Bounds.X+op.Bounds.W+pad, float64(vpW)) - max(op.Bounds.X-pad, 0), H: min(op.Bounds.Y+op.Bounds.H+pad, float64(vpH)) - max(op.Bounds.Y-pad, 0)}
			if b.W <= 0 || b.H <= 0 {
				continue
			}
			for j := range r.activeDirtyBuf {
				dr := &r.activeDirtyBuf[j]
				if dr.X < b.X+b.W && dr.X+dr.W > b.X && dr.Y < b.Y+b.H && dr.Y+dr.H > b.Y {
					x0, y0 := min(dr.X, b.X), min(dr.Y, b.Y)
					x1, y1 := max(dr.X+dr.W, b.X+b.W), max(dr.Y+dr.H, b.Y+b.H)
					*dr = geom.RectF{X: x0, Y: y0, W: x1 - x0, H: y1 - y0}
				}
			}
		}
		if partialOK {
			r.activeDirtyBuf = mergeDirtyRects(r.activeDirtyBuf, scale, r.width, r.height)
			if len(r.activeDirtyBuf) > 0 {
				var areaSum float64
				for _, dr := range r.activeDirtyBuf {
					areaSum += dr.W * dr.H
				}
				if areaSum < float64(vpW)*float64(vpH)*0.55 {
					partialDirty = true
					activeDirty = r.activeDirtyBuf
				}
			}
		}
	}
	r.uploadScenePools(sc, activeDirty, slot, seq, &stats)
	useCPU, nItems, nSpans, dirtyCount := plan.CullMode == scene.CullCPU || r.hasCustomItems, uint32(len(sc.Items)), uint32(len(sc.Spans)), uint32(len(activeDirty))
	r.prepareSpansAndCull(sc, activeDirty, useCPU, slot, nItems, nSpans, vpW, vpH, &stats)
	r.store.endBlitIfOpen()
	r.resSet.commit()
	for _, we := range r.waitEvents {
		msg2(cmd, selEncodeWaitForEventValue, uintptr(we.evt), uintptr(we.val))
	}
	psos, err := r.dev.ensurePSOSet(r.pixelFmt, tbdrAtts)
	if err != nil {
		msg0(cmd, selCommit)
		r.finishCmd(cmd)
		releaseObj(drawable)
		return stats, err
	}
	r.prepareAtlasBindings(slot, whiteTex, zeroTex)
	tinyNoDepth := partialDirty && useCPU && (len(r.drawList.OpaqueIndices) == 0 || len(r.drawList.DrawIndices) <= 64)
	sceneFlags := uint32(0)
	if sc.SceneFlags&scene.SceneFlagHasAxisRectClips != 0 {
		sceneFlags = 1
	} else if len(sc.Clips) > 0 {
		for i := range sc.Clips {
			if sc.Clips[i].Flags&uint32(scene.ClipFlagAxisRect) != 0 {
				sceneFlags = 1
				break
			}
		}
	}
	clearPSO, dLoad := psos.clear1, uint64(mtlLoadActionClear)
	if tinyNoDepth {
		clearPSO, dLoad = psos.clearNoDepth, 0
	}
	for i := 0; i < len(plan.Passes); i++ {
		p := &plan.Passes[i]
		hasTgt := p.TargetIdx >= 0 && int(p.TargetIdx) < len(plan.Targets)
		switch p.Kind {
		case gpu.RDGPassGPUCull:
			if !useCPU && nItems > 0 {
				r.encodeComputeCull(cmd, slot, nItems, nSpans, dirtyCount, vpW, vpH, scale, sceneFlags)
				r.waitCompute = true
			}
		case gpu.RDGPassComputeROIBlur:
			if hasTgt && (p.SecondaryTargetIdx < 0 || (int(p.SecondaryTargetIdx) < len(plan.Targets) && plan.Targets[p.SecondaryTargetIdx].Memoryless)) {
				r.ensureMainRE(cmd, targetTex, slot, tbdrAtts, clearPSO, dLoad, sc, activeDirty, vpW, vpH, partialDirty, &stats)
			}
			r.closeMainRE(true)
			ce := msg0(cmd, selComputeCommandEncoder)
			if r.waitRenderFence {
				msg1(ce, selWaitForFence, uintptr(r.fence))
				r.waitRenderFence = false
			}
			if r.waitCompute {
				msg1(ce, selWaitForFence, uintptr(r.computeFence))
				r.waitCompute = false
			}
			msg1(ce, selSetComputePipelineState, uintptr(r.dev.psoROIBlur))
			for ; i < len(plan.Passes) && plan.Passes[i].Kind == gpu.RDGPassComputeROIBlur; i++ {
				if bp := &plan.Passes[i]; bp.TargetIdx >= 0 && int(bp.TargetIdx) < len(plan.Targets) && plan.Targets[bp.TargetIdx].Width > 0 && plan.Targets[bp.TargetIdx].Height > 0 {
					r.encodeROIBlur(ce, targetTex, sc, plan, slot, plan.Targets[bp.TargetIdx], bp, scale)
					stats.BlurPasses++
				}
			}
			i--
			msg1(ce, selUpdateFence, uintptr(r.computeFence))
			msg0(ce, selEndEncoding)
			r.waitCompute = true
		case gpu.RDGPassExport:
			if hasTgt && plan.Targets[p.TargetIdx].ExportID != 0 && plan.Targets[p.TargetIdx].Width > 0 && plan.Targets[p.TargetIdx].Height > 0 {
				r.encodeExportPass(cmd, targetTex, tbdrAtts, p, plan.Targets[p.TargetIdx], sc, slot, psos, useCPU, vpW, vpH, false, &stats, res)
			}
		case gpu.RDGPassLayerPush, gpu.RDGPassLayerPop, gpu.RDGPassScratchGroup:
			r.encodeLayerOp(cmd, targetTex, tbdrAtts, tbdrTier, dLoad, clearPSO, p, sc, plan, slot, psos, vpW, vpH, &stats)
		case gpu.RDGPassMainRender:
			if hasTgt && !plan.Targets[p.TargetIdx].Memoryless {
				r.closeMainRE(false)
				i = r.renderScratchBatch(cmd, plan, i, sc, useCPU, slot, psos.unifiedNoDepth, vpW, vpH, scale, &stats, res)
				continue
			}
			re := r.ensureMainRE(cmd, targetTex, slot, tbdrAtts, clearPSO, dLoad, sc, activeDirty, vpW, vpH, partialDirty, &stats)
			ezPSO, uniPSO := psos.earlyZ1, psos.unified1
			attIdx := 0
			if tbdrTier >= 0 {
				ds := 0
				if hasTgt {
					ds = min(int(r.slotAt(p.TargetIdx, 0)), 4)
				}
				attIdx = ds
				ezPSO, uniPSO = r.dev.tbdrPSO(psos, tbdrTier, tbdrPSOEarlyZ, ds), r.dev.tbdrPSO(psos, tbdrTier, tbdrPSOUnified, ds)
			} else if tinyNoDepth {
				ezPSO, uniPSO = 0, psos.unifiedNoDepth
			}
			numAtts := 1
			if tbdrTier >= 0 {
				numAtts = tbdrSpec[tbdrTier].numAtts
			}
			r.binds.uni = frameUniformsGPU{ItemCount: nItems, SpanCount: nSpans, VPW: vpW, VPH: vpH, Scale: scale, DirtyRectCount: dirtyCount, TargetW: vpW, TargetH: vpH, BackdropCount: r.backdropCount, SceneFlags: sceneFlags}
			r.encodeSpanRange(cmd, targetTex, tbdrAtts, dLoad, clearPSO, re, sc, useCPU, p, slot, psos, uniPSO, ezPSO, numAtts, attIdx, activeDirty, &stats, res)
		}
	}
	if !r.mainOpened {
		r.ensureMainRE(cmd, targetTex, slot, tbdrAtts, clearPSO, dLoad, sc, activeDirty, vpW, vpH, partialDirty, &stats)
	}
	r.closeMainRE(false)
	if res.Textures != nil {
		rv := r.eventVal.Add(1)
		r.slotRetireVals[r.curSlot] = rv
		msg2(cmd, selEncodeSignalEventValue, uintptr(r.sharedEvent), uintptr(rv))
	}
	r.curCmd, r.curDrawable, r.curSync = cmd, drawable, !r.isOffscreen && (r.layerChanged || r.needFullFrame)
	r.offscreenRendered, r.needFullFrame = r.offscreenRendered || r.isOffscreen, false
	stats.EncodeNS = time.Since(tStart).Nanoseconds()
	r.lastCPUEncodeUS = float64(stats.EncodeNS) / 1000.0
	return stats, nil
}
func (r *Renderer) resolveLiveDrawablePartial(surfID uint32, seq uint64) bool {
	if surfID == 0 {
		return false
	}
	si, prevSeq := r.seenNext, uint64(0)
	for i, id := range r.seenDrawableIDs {
		if id == surfID {
			si, prevSeq = i, r.seenDrawableSeq[i]
			break
		}
	}
	if si == r.seenNext && r.seenDrawableIDs[si] != surfID {
		r.seenNext = (r.seenNext + 1) % maxTrackedDrawables
	}
	r.seenDrawableIDs[si], r.seenDrawableSeq[si] = surfID, seq
	if r.needFullFrame || prevSeq == 0 || prevSeq >= seq || seq-prevSeq > maxTrackedBufferAge {
		return false
	}
	drawableAge := uint32(seq - prevSeq)
	return surfID == r.lastQueriedSurfID && drawableAge <= r.lastQueriedAge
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
func (r *Renderer) ensureMainRE(cmd, targetTex id, slot *frameSlot, tbdrAtts int, clearPSO id, dLoad uint64, sc *scene.GPUScene, dirtyRects []geom.RectF, vpW, vpH float32, partialDirty bool, stats *gpu.FrameStats) id {
	if r.mainRE != 0 {
		return r.mainRE
	}
	cLoad, firstOpen := uint64(mtlLoadActionLoad), !r.mainOpened
	if r.mainOpened = true; firstOpen && !partialDirty {
		cLoad = mtlLoadActionClear
	}
	passDLoad := dLoad
	if !firstOpen && dLoad != 0 && r.mainPassStore {
		passDLoad = mtlLoadActionLoad
	}
	r.mainRE = r.beginMainRenderPass(cmd, targetTex, r.width, r.height, cLoad, sc.ClearColor, passDLoad, tbdrAtts)
	if r.waitCompute {
		msg2(r.mainRE, selWaitForFenceBeforeStages, uintptr(r.computeFence), uintptr(mtlRenderStageVertex|mtlRenderStageFragment))
		r.waitCompute = false
	}
	if r.waitRenderFence {
		msg2(r.mainRE, selWaitForFenceBeforeStages, uintptr(r.fence), uintptr(mtlRenderStageFragment))
		r.waitRenderFence = false
	}
	r.bindAllMainResources(r.mainRE, slot)
	r.uniBound = false
	if firstOpen && partialDirty {
		r.clearDirtyRects(r.mainRE, clearPSO, sc, dirtyRects, vpW, vpH, stats)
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
func mergeDirtyRects(rects []geom.RectF, scale float32, maxW, maxH int) []geom.RectF {
	if scale <= 0 {
		scale = 1
	}
	n := 0
	for _, dr := range rects {
		if _, _, _, _, ok := scissorPxBounds(dr, scale, maxW, maxH); ok {
			rects[n] = dr
			n++
		}
	}
	rects = rects[:n]
	merged := true
	for merged {
		merged = false
		for i := 0; i < len(rects); i++ {
			ax0, ay0, ax1, ay1, _ := scissorPxBounds(rects[i], scale, maxW, maxH)
			for j := i + 1; j < len(rects); j++ {
				bx0, by0, bx1, by1, _ := scissorPxBounds(rects[j], scale, maxW, maxH)
				if ax0 < bx1 && ax1 > bx0 && ay0 < by1 && ay1 > by0 {
					a, b := rects[i], rects[j]
					ux0, uy0 := min(a.X, b.X), min(a.Y, b.Y)
					ux1, uy1 := max(a.X+a.W, b.X+b.W), max(a.Y+a.H, b.Y+b.H)
					rects[i] = geom.RectF{X: ux0, Y: uy0, W: ux1 - ux0, H: uy1 - uy0}
					rects[j] = rects[len(rects)-1]
					rects = rects[:len(rects)-1]
					ax0, ay0, ax1, ay1, _ = scissorPxBounds(rects[i], scale, maxW, maxH)
					merged = true
					j--
				}
			}
		}
	}
	return rects
}
func (r *Renderer) clearDirtyRects(re, clearPSO id, sc *scene.GPUScene, dirtyRects []geom.RectF, vpW, vpH float32, stats *gpu.FrameStats) {
	if clearPSO == 0 || len(dirtyRects) == 0 {
		return
	}
	scale := posOr(sc.Scale, max(r.scale, 1))
	clearVPW, clearVPH := float32(r.width)/scale, float32(r.height)/scale
	bound := false
	for _, dr := range dirtyRects {
		x0, y0, x1, y1, ok := scissorPxBounds(dr, scale, r.width, r.height)
		if !ok {
			continue
		}
		if !bound {
			msg1(re, selSetDepthStencilState, uintptr(r.dev.dssDisabled))
			msg1(re, selSetRenderPipelineState, uintptr(clearPSO))
			bound = true
		}
		setScissorBounds(re, x0, y0, x1, y1)
		r.binds.cu = clearUniformsGPU{[4]float32{float32(x0) / scale, float32(y0) / scale, float32(x1-x0) / scale, float32(y1-y0) / scale}, sc.ClearColor, clearVPW, clearVPH, 0, 0}
		msg3(re, selSetVertexBytesLengthAtIndex, uintptr(unsafe.Pointer(&r.binds.cu)), unsafe.Sizeof(r.binds.cu), 15)
		msg3(re, selSetFragmentBytesLengthAtIndex, uintptr(unsafe.Pointer(&r.binds.cu)), unsafe.Sizeof(r.binds.cu), 15)
		msg5(re, selDrawPrimitivesInstanced, uintptr(mtlPrimitiveTypeTriangleStrip), 0, 4, 1, 0)
		stats.Draws++
	}
	if bound {
		setScissorBounds(re, 0, 0, r.width, r.height)
	}
}
func (r *Renderer) renderScratchBatch(cmd id, plan *gpu.RDGPlan, start int, sc *scene.GPUScene, useCPU bool, slot *frameSlot, uniPSO id, vpW, vpH, scale float32, stats *gpu.FrameStats, res gpu.Resources) int {
	ps := &plan.Passes[start]
	if ps.UseScissoredPerGroup {
		td := plan.Targets[ps.TargetIdx]
		pw, ph := max(int(td.Width), 1), max(int(td.Height), 1)
		pt := r.perGroupRTs[ps.TargetIdx]
		if pt == nil {
			pt = &transientTex{}
			r.perGroupRTs[ps.TargetIdx] = pt
		}
		pTex, _ := r.ensureTransientTex(pt, pw, ph, r.pixelFmt, mtlTextureUsageRenderTarget|mtlTextureUsageShaderRead)
		pt.validW, pt.validH, pt.frameSeq = pw, ph, r.curFrameSeq
		sre := r.beginSimplePass(cmd, pTex, pt.w, pt.h, mtlLoadActionClear)
		if r.waitCompute {
			msg2(sre, selWaitForFenceBeforeStages, uintptr(r.computeFence), uintptr(mtlRenderStageVertex|mtlRenderStageFragment))
			r.waitCompute = false
		}
		if r.waitRenderFence {
			msg2(sre, selWaitForFenceBeforeStages, uintptr(r.fence), uintptr(mtlRenderStageFragment))
			r.waitRenderFence = false
		}
		r.bindAllMainResources(sre, slot)
		r.uniBound = false
		r.binds.uni = frameUniformsGPU{ItemCount: uint32(len(sc.Items)), SpanCount: uint32(len(sc.Spans)), VPW: vpW, VPH: vpH, Scale: scale, OriginX: float32(ps.CopyROI.X), OriginY: float32(ps.CopyROI.Y), TargetW: float32(pt.w) / scale, TargetH: float32(pt.h) / scale, BackdropCount: r.backdropCount}
		r.encodeSpanRange(cmd, pTex, 0, 0, 0, sre, sc, useCPU, ps, slot, nil, uniPSO, 0, 1, 0, nil, stats, res)
		msg2(sre, selUpdateFenceAfterStages, uintptr(r.fence), uintptr(mtlRenderStageFragment))
		r.waitRenderFence = true
		msg0(sre, selEndEncoding)
		return start
	}
	end, maxW, maxH := start, 64, 64
	for _, td := range plan.Targets {
		if !td.Memoryless && td.ExportID == 0 && (td.TempSlotRect.W > 0 || td.TempSlotRect.H > 0) {
			sr := td.TempSlotRect
			maxW, maxH = max(maxW, int(math.Ceil(sr.X+sr.W))), max(maxH, int(math.Ceil(sr.Y+sr.H)))
		}
	}
	maxW, maxH = (maxW+63)&^63, (maxH+63)&^63
	for ; end < len(plan.Passes); end++ {
		if p := &plan.Passes[end]; p.Kind != gpu.RDGPassMainRender || p.TargetIdx < 0 || int(p.TargetIdx) >= len(plan.Targets) || plan.Targets[p.TargetIdx].Memoryless || p.UseScissoredPerGroup {
			break
		}
	}
	sTex, reallocated := r.ensureTransientTex(&r.scratchTex, maxW, maxH, r.pixelFmt, mtlTextureUsageRenderTarget|mtlTextureUsageShaderRead)
	if reallocated {
		r.scratchCleared = false
	}
	loadAct := uint64(mtlLoadActionLoad)
	if !r.scratchCleared {
		loadAct, r.scratchCleared = mtlLoadActionClear, true
	}
	sre := r.beginSimplePass(cmd, sTex, r.scratchTex.w, r.scratchTex.h, loadAct)
	if r.waitCompute {
		msg2(sre, selWaitForFenceBeforeStages, uintptr(r.computeFence), uintptr(mtlRenderStageVertex|mtlRenderStageFragment))
		r.waitCompute = false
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
		r.encodeSpanRange(cmd, sTex, 0, 0, 0, sre, sc, useCPU, p, slot, nil, uniPSO, 0, 1, 0, nil, stats, res)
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
			r.store.retireObj(ert.tex)
			r.store.retireIOSurface(ert.iosurf)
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
		r.encodeSpanRange(cmd, ert.tex, 0, 0, 0, sre, sc, useCPU, p, slot, bgraPSOs, bgraPSOs.unifiedNoDepth, 0, 1, 0, nil, stats, res)
		msg0(sre, selEndEncoding)
		ert.signalVal = r.eventVal.Add(1)
		msg2(cmd, selEncodeSignalEventValue, uintptr(r.sharedEvent), uintptr(ert.signalVal))
		return
	}
	r.ensureMainRE(cmd, targetTex, slot, tbdrAtts, psos.clear1, mtlLoadActionClear, sc, nil, vpW, vpH, partialDirty, stats)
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
func (r *Renderer) encodeLayerOp(cmd, targetTex id, tbdrAtts, tbdrTier int, dLoad uint64, clearPSO id, p *gpu.RDGPass, sc *scene.GPUScene, plan *gpu.RDGPlan, slot *frameSlot, psos *corePSOs, vpW, vpH float32, stats *gpu.FrameStats) {
	alpha, cf, isMask := float32(1), [4]float32{}, false
	if p.LayerOpIdx >= 0 && int(p.LayerOpIdx) < len(sc.LayerOps) {
		op := sc.LayerOps[p.LayerOpIdx]
		alpha, cf, isMask = op.Opacity, op.ColorFilter, op.Kind == scene.LayerOpMaskBegin
		if !(alpha >= 0) {
			alpha = 0
		} else if alpha > 1 {
			alpha = 1
		}
	}
	if p.Kind == gpu.RDGPassLayerPush && tbdrTier >= 0 {
		re := r.ensureMainRE(cmd, targetTex, slot, tbdrAtts, clearPSO, dLoad, sc, nil, vpW, vpH, false, stats)
		r.curLayerDepth++
		ds := uint32(min(r.curLayerDepth, 4))
		if p.TargetIdx >= 0 && int(p.TargetIdx) < len(r.targetSlots) {
			r.targetSlots[p.TargetIdx] = uint8(ds)
		}
		r.binds.gop = groupOpUniformsGPU{Rect: [4]float32{float32(p.CopyROI.X), float32(p.CopyROI.Y), float32(p.CopyROI.W), float32(p.CopyROI.H)}, VPW: vpW, VPH: vpH, DstSlot: ds}
		r.drawLayerQuad(re, r.dev.tbdrPSO(psos, tbdrTier, tbdrPSOPush, int(ds)), false, stats)
		return
	}
	if p.Kind == gpu.RDGPassLayerPop && r.curLayerDepth > 0 {
		r.curLayerDepth--
	}
	if isMask || (p.Kind != gpu.RDGPassScratchGroup && tbdrTier < 0) {
		return
	}
	ds := uint32(0)
	dstVpW, dstVpH := vpW, vpH
	dstTargetTex := targetTex
	if p.DstTargetIdx >= 0 && int(p.DstTargetIdx) < len(plan.Targets) {
		dt := plan.Targets[p.DstTargetIdx]
		if dt.Memoryless {
			ds = r.slotAt(p.DstTargetIdx, uint32(min(r.curLayerDepth, 4)))
		} else if pgt := r.perGroupRTs[p.DstTargetIdx]; pgt != nil && pgt.tex != 0 && pgt.frameSeq == r.curFrameSeq {
			dstTargetTex = pgt.tex
			dstVpW, dstVpH = float32(pgt.w)/r.scale, float32(pgt.h)/r.scale
		}
	}
	r.binds.gop = groupOpUniformsGPU{
		[4]float32{float32(p.CopyROI.X), float32(p.CopyROI.Y), float32(p.CopyROI.W), float32(p.CopyROI.H)},
		[4]float32{float32(p.AtlasSlotRect.X), float32(p.AtlasSlotRect.Y), float32(p.AtlasSlotRect.W), float32(p.AtlasSlotRect.H)},
		[4]float32{float32(p.MaskSlotRect.X), float32(p.MaskSlotRect.Y), float32(p.MaskSlotRect.W), float32(p.MaskSlotRect.H)},
		cf, dstVpW, dstVpH, alpha, uint32(p.Blend), uint32(p.Mask), ds, 0, 0, 0, 0, 0, 0,
	}
	if p.Kind == gpu.RDGPassScratchGroup {
		var srcTex id
		if bt := r.blurTargetAt(p.TargetIdx, r.curFrameSeq); bt != nil {
			srcTex = bt.tex
			r.binds.gop.AtlasRect = [4]float32{0, 0, float32(bt.validW), float32(bt.validH)}
			r.binds.gop.ScratchW, r.binds.gop.ScratchH = float32(bt.w), float32(bt.h)
		} else if pgt := r.perGroupRTs[p.TargetIdx]; pgt != nil && pgt.tex != 0 && pgt.frameSeq == r.curFrameSeq && p.UseScissoredPerGroup {
			srcTex = pgt.tex
			r.binds.gop.AtlasRect = [4]float32{0, 0, float32(pgt.validW), float32(pgt.validH)}
			r.binds.gop.ScratchW, r.binds.gop.ScratchH = float32(pgt.w), float32(pgt.h)
		} else {
			srcTex, _ = r.ensureTransientTex(&r.scratchTex, max(r.scratchTex.w, 64), max(r.scratchTex.h, 64), r.pixelFmt, mtlTextureUsageRenderTarget|mtlTextureUsageShaderRead)
			r.binds.gop.ScratchW, r.binds.gop.ScratchH = float32(r.scratchTex.w), float32(r.scratchTex.h)
		}
		maskTex := r.store.ensureZeroTex()
		if p.Mask != scene.MaskNone && p.SecondaryTargetIdx >= 0 {
			if mgt := r.perGroupRTs[p.SecondaryTargetIdx]; mgt != nil && mgt.tex != 0 && mgt.frameSeq == r.curFrameSeq {
				maskTex = mgt.tex
				r.binds.gop.MaskRect = [4]float32{0, 0, float32(mgt.validW), float32(mgt.validH)}
			} else if r.scratchTex.tex != 0 {
				maskTex = r.scratchTex.tex
			}
		}
		// Composite into non-memoryless offscreen parent target (UseScissoredPerGroup) or mainFB/TBDR target.
		if p.DstTargetIdx >= 0 && int(p.DstTargetIdx) < len(plan.Targets) && !plan.Targets[p.DstTargetIdx].Memoryless {
			r.closeMainRE(true)
			if dstPgt := r.perGroupRTs[p.DstTargetIdx]; r.dev.supportsFramebufferFetch && dstPgt != nil && dstPgt.tex != 0 && dstPgt.frameSeq == r.curFrameSeq {
				sre := r.beginSimplePass(cmd, dstTargetTex, dstPgt.w, dstPgt.h, mtlLoadActionLoad)
				if r.waitRenderFence {
					msg2(sre, selWaitForFenceBeforeStages, uintptr(r.fence), uintptr(mtlRenderStageFragment))
					r.waitRenderFence = false
				}
				if r.waitCompute {
					msg2(sre, selWaitForFenceBeforeStages, uintptr(r.computeFence), uintptr(mtlRenderStageFragment))
					r.waitCompute = false
				}
				if !r.dev.hasResidencySet {
					r.resSet.useRenderResource(sre, srcTex, mtlResourceUsageRead)
					r.resSet.useRenderResource(sre, maskTex, mtlResourceUsageRead)
				}
				msg2(sre, selSetFragmentTextureAtIndex, uintptr(srcTex), 0)
				msg2(sre, selSetFragmentTextureAtIndex, uintptr(maskTex), 1)
				dt := plan.Targets[p.DstTargetIdx]
				r.binds.gop.Rect = [4]float32{float32(p.CopyROI.X - dt.TempSlotRect.X/float64(r.scale)), float32(p.CopyROI.Y - dt.TempSlotRect.Y/float64(r.scale)), float32(p.CopyROI.W), float32(p.CopyROI.H)}
				r.drawLayerQuad(sre, psos.scratchPop, true, stats)
				msg2(sre, selUpdateFenceAfterStages, uintptr(r.fence), uintptr(mtlRenderStageFragment))
				r.waitRenderFence = true
				msg0(sre, selEndEncoding)
			}
			return
		}
		var dstCopy id
		if !r.dev.supportsFramebufferFetch && tbdrTier < 0 {
			r.ensureMainRE(cmd, targetTex, slot, tbdrAtts, clearPSO, dLoad, sc, nil, vpW, vpH, false, stats)
			r.closeMainRE(true)
			dstCopy, _ = r.ensureTransientTex(&r.dstCopyTex, r.width, r.height, r.pixelFmt, mtlTextureUsageRenderTarget|mtlTextureUsageShaderRead)
			bpe := r.beginSimplePass(cmd, dstCopy, r.width, r.height, mtlLoadActionDontCare)
			if r.waitRenderFence {
				msg2(bpe, selWaitForFenceBeforeStages, uintptr(r.fence), uintptr(mtlRenderStageFragment))
				r.waitRenderFence = false
			}
			msg2(bpe, selSetFragmentTextureAtIndex, uintptr(targetTex), 0)
			r.binds.gop.AtlasRect = [4]float32{0, 0, float32(r.width), float32(r.height)}
			oldRect := r.binds.gop.Rect
			r.binds.gop.Rect = [4]float32{0, 0, vpW, vpH}
			r.drawLayerQuad(bpe, psos.blitFmt, false, stats)
			r.binds.gop.Rect = oldRect
			r.binds.gop.AtlasRect = [4]float32{float32(p.AtlasSlotRect.X), float32(p.AtlasSlotRect.Y), float32(p.AtlasSlotRect.W), float32(p.AtlasSlotRect.H)}
			if bt := r.blurTargetAt(p.TargetIdx, r.curFrameSeq); bt != nil {
				r.binds.gop.AtlasRect = [4]float32{0, 0, float32(bt.validW), float32(bt.validH)}
			} else if pgt := r.perGroupRTs[p.TargetIdx]; pgt != nil && pgt.tex != 0 && pgt.frameSeq == r.curFrameSeq && p.UseScissoredPerGroup {
				r.binds.gop.AtlasRect = [4]float32{0, 0, float32(pgt.validW), float32(pgt.validH)}
			}
			msg0(bpe, selEndEncoding)
		}
		re := r.ensureMainRE(cmd, targetTex, slot, tbdrAtts, clearPSO, dLoad, sc, nil, vpW, vpH, false, stats)
		if r.waitCompute {
			msg2(re, selWaitForFenceBeforeStages, uintptr(r.computeFence), uintptr(mtlRenderStageFragment))
			r.waitCompute = false
		}
		if srcTex != 0 {
			if !r.dev.hasResidencySet {
				r.resSet.useRenderResource(re, srcTex, mtlResourceUsageRead)
				r.resSet.useRenderResource(re, maskTex, mtlResourceUsageRead)
				if dstCopy != 0 {
					r.resSet.useRenderResource(re, dstCopy, mtlResourceUsageRead)
				}
			}
			msg2(re, selSetFragmentTextureAtIndex, uintptr(srcTex), 0)
			msg2(re, selSetFragmentTextureAtIndex, uintptr(maskTex), 1)
			popPSO := psos.scratchPop
			if tbdrTier >= 0 {
				popPSO = r.dev.tbdrPSO(psos, tbdrTier, tbdrPSOScratchPop, int(ds))
			} else if !r.dev.supportsFramebufferFetch && dstCopy != 0 {
				msg2(re, selSetFragmentTextureAtIndex, uintptr(dstCopy), 2)
				popPSO = psos.scratchPopNoFBF
			}
			if popPSO != 0 {
				r.drawLayerQuad(re, popPSO, true, stats)
			}
		}
	} else {
		re := r.ensureMainRE(cmd, targetTex, slot, tbdrAtts, clearPSO, dLoad, sc, nil, vpW, vpH, false, stats)
		r.binds.gop.DstSlot, r.binds.gop.SrcSlot = ds, r.slotAt(p.TargetIdx, uint32(min(r.curLayerDepth+1, 4)))
		if p.Mask != scene.MaskNone {
			r.binds.gop.MaskSlot = r.slotAt(p.SecondaryTargetIdx, 0)
		}
		r.drawLayerQuad(re, r.dev.tbdrPSO(psos, tbdrTier, tbdrPSOPop, int(ds)), true, stats)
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
func uploadTrackedPool[T any](d id, rs *residencySet, ps *gpu.PoolSync, st *gpu.PoolSlotState, sc *scene.GPUScene, k gpu.PoolSyncKind, b *umaBuffer, s []T) uint64 {
	var z T
	needBytes := uint64(len(s)) * uint64(unsafe.Sizeof(z))
	bufReset := len(s) > 0 && (b.buf == 0 || b.volatile || b.ptr == nil || b.capBytes < needBytes)
	full, rgs := ps.Plan(st, sc, k, bufReset)
	if full {
		return uploadSlice(d, rs, b, s)
	}
	var bytes uint64
	for _, rg := range rgs {
		bytes += uploadRange(b, s, rg)
	}
	return bytes
}
func (r *Renderer) uploadScenePools(sc *scene.GPUScene, dirtyRects []geom.RectF, slot *frameSlot, seq uint64, stats *gpu.FrameStats) {
	d, rs := r.dev.mtlDev, r.resSet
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
	r.poolSync.Record(sc)

	if sc.SnapGen != 0 && sc.SnapGen != r.lastSnapGen {
		r.lastSnapGen = sc.SnapGen
		r.snapEpoch++
	}
	curveCount := len(sc.CurveShapes) + len(sc.CurveSegs) + len(sc.CurveBands) + len(sc.CurveIndices)
	bufFits := func(b *umaBuffer, n int, elemBytes uint64) bool {
		if n == 0 {
			return true
		}
		return b.buf != 0 && !b.volatile && b.ptr != nil && uint64(n)*elemBytes <= b.capBytes
	}
	baseFits := bufFits(&slot.items, len(sc.Items), uint64(unsafe.Sizeof(scene.Item{}))) &&
		bufFits(&slot.bounds, len(sc.Bounds), uint64(unsafe.Sizeof(scene.CullBounds{}))) &&
		bufFits(&slot.glyphInsts, len(sc.Glyphs), uint64(unsafe.Sizeof(scene.GlyphInst{})))
	needFullForVer := sc.FullPoolDirty
	if !needFullForVer {
		for k := range maxInFlight {
			if r.slotFullDirty[k] && (r.slotStoreVer[k] > slot.uploadedStoreVersion || r.patchSeq[k] > slot.uploadedFrameSeq) {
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
		baseFits &&
		len(sc.Items) >= slot.uploadedItems &&
		len(sc.Bounds) >= slot.uploadedBounds &&
		len(sc.Glyphs) >= slot.uploadedGlyphs &&
		(len(sc.Items) == 0 || (slot.items.buf != 0 && !slot.items.volatile))
	sameSnap := !storeSynced &&
		sc.StoreVersion == 0 &&
		sc.SnapGen != 0 &&
		!needFullForVer &&
		slot.uploadedEpoch == r.snapEpoch &&
		seq > slot.uploadedFrameSeq &&
		seq-slot.uploadedFrameSeq <= maxInFlight &&
		baseFits &&
		len(sc.Items) == slot.uploadedItems &&
		len(sc.Bounds) == slot.uploadedBounds &&
		len(sc.Glyphs) == slot.uploadedGlyphs &&
		len(sc.GlyphMetrics) == slot.uploadedGMetrics &&
		len(sc.Brushes) == slot.uploadedBrushes &&
		len(sc.GradStops) == slot.uploadedStops &&
		curveCount == slot.uploadedCurves &&
		bufFits(&slot.glyphMetrics, len(sc.GlyphMetrics), uint64(unsafe.Sizeof(scene.GlyphMetric{}))) &&
		bufFits(&slot.brushes, len(sc.Brushes), uint64(unsafe.Sizeof(scene.BrushGPU{}))) &&
		bufFits(&slot.gradStops, len(sc.GradStops), uint64(unsafe.Sizeof(scene.GradientStopGPU{}))) &&
		bufFits(&slot.curveShapes, len(sc.CurveShapes), uint64(unsafe.Sizeof(scene.CurveShapeGPU{}))) &&
		bufFits(&slot.curveSegs, len(sc.CurveSegs), uint64(unsafe.Sizeof(scene.CurveSegGPU{}))) &&
		bufFits(&slot.curveBands, len(sc.CurveBands), uint64(unsafe.Sizeof(scene.CurveBandGPU{}))) &&
		bufFits(&slot.curveIndices, len(sc.CurveIndices), 4) &&
		(sc.CurveVersion == 0 || sc.CurveVersion == slot.uploadedCurveVer) &&
		(sc.MetricVersion == 0 || sc.MetricVersion == slot.uploadedMetricVer) &&
		(sc.BrushVersion == 0 || sc.BrushVersion == slot.uploadedBrushVer)

	var uploaded uint64
	if storeSynced {
		maxItemEnd, maxGlyphEnd := slot.uploadedItems, slot.uploadedGlyphs
		for k := range maxInFlight {
			if r.slotStoreVer[k] > slot.uploadedStoreVersion || (r.patchSeq[k] > slot.uploadedFrameSeq && (len(r.dirtyItemRing[k]) > 0 || len(r.dirtyGlyphRing[k]) > 0)) {
				for _, rg := range r.dirtyItemRing[k] {
					uploaded += uploadRange(&slot.items, sc.Items, rg)
					uploaded += uploadRange(&slot.bounds, sc.Bounds, rg)
					if end := int(rg.Start + rg.Count); end > maxItemEnd {
						maxItemEnd = end
					}
				}
				for _, rg := range r.dirtyGlyphRing[k] {
					uploaded += uploadRange(&slot.glyphInsts, sc.Glyphs, rg)
					if end := int(rg.Start + rg.Count); end > maxGlyphEnd {
						maxGlyphEnd = end
					}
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
		if len(sc.Items) > maxItemEnd {
			tail := scene.PoolRange{Start: uint32(maxItemEnd), Count: uint32(len(sc.Items) - maxItemEnd)}
			uploaded += uploadRange(&slot.items, sc.Items, tail)
		}
		if len(sc.Bounds) > max(slot.uploadedBounds, maxItemEnd) {
			st := max(slot.uploadedBounds, maxItemEnd)
			uploaded += uploadRange(&slot.bounds, sc.Bounds, scene.PoolRange{Start: uint32(st), Count: uint32(len(sc.Bounds) - st)})
		}
		if len(sc.Glyphs) > maxGlyphEnd {
			uploaded += uploadRange(&slot.glyphInsts, sc.Glyphs, scene.PoolRange{Start: uint32(maxGlyphEnd), Count: uint32(len(sc.Glyphs) - maxGlyphEnd)})
		}
		brushesDirty := (sc.BrushVersion != 0 && sc.BrushVersion != slot.uploadedBrushVer) ||
			len(sc.Brushes) != slot.uploadedBrushes ||
			len(sc.GradStops) != slot.uploadedStops ||
			!bufFits(&slot.brushes, len(sc.Brushes), uint64(unsafe.Sizeof(scene.BrushGPU{}))) ||
			!bufFits(&slot.gradStops, len(sc.GradStops), uint64(unsafe.Sizeof(scene.GradientStopGPU{})))
		if brushesDirty {
			uploaded += uploadSlice(d, rs, &slot.brushes, sc.Brushes) +
				uploadSlice(d, rs, &slot.gradStops, sc.GradStops)
		}
		curvesDirty := (sc.CurveVersion != 0 && sc.CurveVersion != slot.uploadedCurveVer) ||
			curveCount != slot.uploadedCurves ||
			!bufFits(&slot.curveShapes, len(sc.CurveShapes), uint64(unsafe.Sizeof(scene.CurveShapeGPU{}))) ||
			!bufFits(&slot.curveSegs, len(sc.CurveSegs), uint64(unsafe.Sizeof(scene.CurveSegGPU{}))) ||
			!bufFits(&slot.curveBands, len(sc.CurveBands), uint64(unsafe.Sizeof(scene.CurveBandGPU{}))) ||
			!bufFits(&slot.curveIndices, len(sc.CurveIndices), 4)
		if curvesDirty {
			uploaded += uploadSlice(d, rs, &slot.curveShapes, sc.CurveShapes) +
				uploadSlice(d, rs, &slot.curveSegs, sc.CurveSegs) +
				uploadSlice(d, rs, &slot.curveBands, sc.CurveBands) +
				uploadSlice(d, rs, &slot.curveIndices, sc.CurveIndices)
		}
		metricsFull := (sc.MetricVersion != 0 && sc.MetricVersion != slot.uploadedMetricVer) ||
			len(sc.GlyphMetrics) < slot.uploadedGMetrics ||
			!bufFits(&slot.glyphMetrics, slot.uploadedGMetrics, uint64(unsafe.Sizeof(scene.GlyphMetric{})))
		if metricsFull {
			uploaded += uploadSlice(d, rs, &slot.glyphMetrics, sc.GlyphMetrics)
		} else if len(sc.GlyphMetrics) > slot.uploadedGMetrics {
			start := uint32(slot.uploadedGMetrics)
			cnt := uint32(len(sc.GlyphMetrics) - slot.uploadedGMetrics)
			if bufFits(&slot.glyphMetrics, len(sc.GlyphMetrics), uint64(unsafe.Sizeof(scene.GlyphMetric{}))) {
				uploaded += uploadRange(&slot.glyphMetrics, sc.GlyphMetrics, scene.PoolRange{Start: start, Count: cnt})
			} else {
				uploaded += uploadSlice(d, rs, &slot.glyphMetrics, sc.GlyphMetrics)
			}
		}
		slot.uploadedStoreVersion = sc.StoreVersion
		slot.uploadedFrameSeq = seq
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
			slot.uploadedEpoch = 0
			slot.uploadedStoreVersion = 0
			slot.uploadedCurveVer = 0
			slot.uploadedMetricVer = 0
			slot.uploadedBrushVer = 0
		}
	}
	uploaded += uploadTrackedPool(d, rs, &r.poolSync, &slot.poolState, sc, gpu.PoolSyncTransforms, &slot.xforms, sc.Transforms) +
		uploadTrackedPool(d, rs, &r.poolSync, &slot.poolState, sc, gpu.PoolSyncClips, &slot.clips, sc.Clips) +
		uploadTrackedPool(d, rs, &r.poolSync, &slot.poolState, sc, gpu.PoolSyncParams, &slot.params, sc.Params) +
		uploadSlice(d, rs, &slot.dirtyRects, r.dirtyHost)
	r.poolSync.Commit(&slot.poolState, sc)
	stats.UploadedBytes += uploaded
}
func (r *Renderer) prepareSpansAndCull(sc *scene.GPUScene, dirtyRects []geom.RectF, useCPU bool, slot *frameSlot, nItems, nSpans uint32, vpW, vpH float32, stats *gpu.FrameStats) {
	d, rs := r.dev.mtlDev, r.resSet
	if useCPU {
		r.cpuCull.Build(sc, dirtyRects, geom.RectF{W: float64(vpW), H: float64(vpH)}, &r.drawList)
		uploadSlice(d, rs, &slot.visAllIds, r.drawList.DrawIndices)
		uploadSlice(d, rs, &slot.visOpqIds, r.drawList.OpaqueIndices)
		stats.Instances = uint32(len(r.drawList.DrawIndices))
		return
	}
	r.chunksHost, r.spansHost = r.chunksHost[:0], r.spansHost[:0]
	var spanItemSum uint64
	if nSpans == 0 {
		spanItemSum = uint64(nItems)
		for f := uint32(0); f < nItems; f += 64 {
			r.chunksHost = append(r.chunksHost, spanChunkGPU{f, min(64, nItems-f), 0, 0})
		}
	} else {
		for i, sp := range sc.Spans {
			spanItemSum += uint64(sp.ItemCount)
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
	maxVisAll := max(uint64(len(sc.Items)), spanItemSum) + uint64(len(sc.Glyphs))
	maxVisOpq := max(uint64(nItems), spanItemSum)
	slot.visAllIds.ensure(d, rs, max(maxVisAll*4, 64))
	slot.visOpqIds.ensure(d, rs, max(maxVisOpq*4, 64))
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
func (r *Renderer) encodeComputeCull(cmd id, slot *frameSlot, nItems, nSpans, dirtyCount uint32, vpW, vpH, scale float32, sceneFlags uint32) {
	ce := msg0(cmd, selComputeCommandEncoder)
	if r.waitCompute {
		msg1(ce, selWaitForFence, uintptr(r.computeFence))
	}
	zb := r.zeroBuf.buf
	nChunks := uint32(len(r.chunksHost))
	r.binds.uni = frameUniformsGPU{ItemCount: nItems, SpanCount: nSpans, VPW: vpW, VPH: vpH, Scale: scale, DirtyRectCount: dirtyCount, ChunkCount: nChunks, SceneFlags: sceneFlags}
	if !r.dev.hasResidencySet {
		if zb != 0 {
			msg2(ce, selUseResourceUsage, uintptr(zb), uintptr(mtlResourceUsageRead))
		}
		for _, b := range slot.allBufs() {
			if b.buf != 0 {
				msg2(ce, selUseResourceUsage, uintptr(b.buf), uintptr(mtlResourceUsageReadWrite))
			}
		}
	}
	gx := uint64(max(nChunks, 1))
	msg3(ce, selSetComputeBufferOffsetAtIndex, uintptr(bufOr(slot.params.buf, zb)), 0, 8)
	dispatchCompute(ce, r.dev.psoCull, gx, 64, &r.binds.uni, 6, [8]id{bufOr(slot.bounds.buf, zb), bufOr(slot.xforms.buf, zb), bufOr(slot.dirtyRects.buf, zb), slot.cullCounts.buf, bufOr(slot.items.buf, zb), bufOr(slot.chunks.buf, zb)}, 6, bufOr(slot.clips.buf, zb), 7)
	dispatchCompute(ce, r.dev.psoCullSpans, 1, 1, &r.binds.uni, 4, [8]id{slot.cullCounts.buf, slot.cullOffsets.buf, slot.indArgs.buf, bufOr(slot.spans.buf, zb)}, 4, 0, 0)
	msg3(ce, selSetComputeBufferOffsetAtIndex, uintptr(bufOr(slot.params.buf, zb)), 0, 10)
	dispatchCompute(ce, r.dev.psoCullScatter, gx, 64, &r.binds.uni, 8, [8]id{bufOr(slot.bounds.buf, zb), bufOr(slot.xforms.buf, zb), bufOr(slot.dirtyRects.buf, zb), slot.cullOffsets.buf, slot.visAllIds.buf, slot.visOpqIds.buf, bufOr(slot.items.buf, zb), bufOr(slot.chunks.buf, zb)}, 8, bufOr(slot.clips.buf, zb), 9)
	msg1(ce, selUpdateFence, uintptr(r.computeFence))
	msg0(ce, selEndEncoding)
}
func (r *Renderer) blurTargetAt(idx int32, seq uint64) *transientTex {
	if idx < 0 || int(idx) >= len(r.blurTargetSlot) {
		return nil
	}
	s := r.blurTargetSlot[idx]
	if s <= 0 || int(s-1) >= len(r.blurPool) {
		return nil
	}
	bt := &r.blurPool[s-1]
	if bt.tex == 0 || bt.frameSeq != seq {
		return nil
	}
	return bt
}
func (r *Renderer) dispatchBlur(ce, srcTex, dstTex id, ox, oy, srcW, srcH, dstW, dstH int32, radPx, sigmaScale float32, copyROI, layerBounds [4]float32, progDir [2]float32, progStartFrac float32) {
	if !r.dev.hasResidencySet {
		msg2(ce, selUseResourceUsage, uintptr(srcTex), uintptr(mtlResourceUsageRead))
		msg2(ce, selUseResourceUsage, uintptr(dstTex), uintptr(mtlResourceUsageReadWrite))
	}
	msg2(ce, selSetComputeTextureAtIndex, uintptr(srcTex), 0)
	msg2(ce, selSetComputeTextureAtIndex, uintptr(dstTex), 1)
	r.binds.bp = blurParamsGPU{
		ROIOriginPx:   [2]int32{ox, oy},
		SrcSizePx:     [2]int32{srcW, srcH},
		DstSizePx:     [2]int32{dstW, dstH},
		RadiusPx:      radPx,
		ProgStartFrac: progStartFrac,
		CopyROI:       copyROI,
		LayerBounds:   layerBounds,
		ProgDir:       progDir,
		SigmaScale:    sigmaScale,
	}
	msg3(ce, selSetComputeBytesLengthAtIndex, uintptr(unsafe.Pointer(&r.binds.bp)), unsafe.Sizeof(r.binds.bp), 0)
	dispatchThreadgroups(ce, mtlSize{(uint64(dstW) + 15) / 16, (uint64(dstH) + 15) / 16, 1}, mtlSize{16, 16, 1})
}
func (r *Renderer) encodeROIBlur(ce, targetTex id, sc *scene.GPUScene, plan *gpu.RDGPlan, slot *frameSlot, td gpu.RDGTargetDesc, p *gpu.RDGPass, scale float32) {
	blurSlot := r.frameBlurIdx
	r.frameBlurIdx++
	if blurSlot >= len(r.blurPool) {
		r.blurPool = append(r.blurPool, transientTex{})
	}
	bt := &r.blurPool[blurSlot]
	roi := p.CopyROI
	if roi.W <= 0 || roi.H <= 0 {
		roi = td.TempSlotRect
	}
	lb := p.LayerBounds
	if lb.W <= 0 || lb.H <= 0 {
		lb = roi
	}
	srcTex := targetTex
	ox, oy := int32(math.Floor(roi.X*float64(scale))), int32(math.Floor(roi.Y*float64(scale)))
	srcW, srcH := max(int32(td.Width), 1), max(int32(td.Height), 1)
	isPopBlur := false
	if p.SecondaryTargetIdx >= 0 && int(p.SecondaryTargetIdx) < len(plan.Targets) {
		secDesc := plan.Targets[p.SecondaryTargetIdx]
		if b2 := r.blurTargetAt(p.SecondaryTargetIdx, r.curFrameSeq); b2 != nil {
			srcTex, ox, oy = b2.tex, 0, 0
			srcW, srcH = max(int32(b2.validW), 1), max(int32(b2.validH), 1)
		} else if secDesc.Memoryless {
			if memSlot := r.slotAt(p.SecondaryTargetIdx, 0); memSlot > 0 && int(memSlot-1) < len(r.memColorTex) && r.memColorTex[memSlot-1] != 0 {
				srcTex = r.memColorTex[memSlot-1]
			}
		} else if pgt := r.perGroupRTs[p.SecondaryTargetIdx]; pgt != nil && pgt.tex != 0 && pgt.frameSeq == r.curFrameSeq {
			srcTex, ox, oy = pgt.tex, 0, 0
		} else if r.scratchTex.tex != 0 {
			sr := secDesc.TempSlotRect
			srcTex, ox, oy = r.scratchTex.tex, int32(math.Floor(sr.X)), int32(math.Floor(sr.Y))
		}
		if p.LayerOpIdx >= 0 && int(p.LayerOpIdx) < len(sc.LayerOps) && sc.LayerOps[p.LayerOpIdx].Kind != scene.LayerOpBackdrop {
			isPopBlur = true
		}
	}
	isProg := p.ProgDir[0] != 0 || p.ProgDir[1] != 0
	radPx, ds := max(p.BlurRadius*scale, 0), int32(1)
	maxDS := int32(8)
	if isProg {
		if radPx <= 24 {
			maxDS = 2
		} else if radPx <= 48 {
			maxDS = 4
		}
	}
	for radPx > 4.5*float32(ds) && ds < maxDS {
		ds *= 2
	}
	dstW, dstH := max((srcW+ds-1)/ds, 1), max((srcH+ds-1)/ds, 1)
	bTex, _ := r.ensureTransientTex(bt, int(dstW), int(dstH), mtlPixelFormatRGBA8Unorm, mtlTextureUsageShaderRead|mtlTextureUsageShaderWrite)
	bt.validW, bt.validH, bt.frameSeq = int(dstW), int(dstH), r.curFrameSeq
	if p.TargetIdx >= 0 && int(p.TargetIdx) < len(r.blurTargetSlot) {
		r.blurTargetSlot[p.TargetIdx] = int32(blurSlot + 1)
	}
	copyROI4 := [4]float32{float32(roi.X), float32(roi.Y), float32(roi.W), float32(roi.H)}
	layerBounds4 := [4]float32{float32(lb.X), float32(lb.Y), float32(lb.W), float32(lb.H)}
	actualDS := max(float64(srcW)/float64(dstW), 1.0)
	numPasses := 1
	for (float64(radPx)*0.5/actualDS)/math.Sqrt(float64(numPasses)) > 2.25 && numPasses < 7 {
		numPasses += 2
	}
	sigmaScale := float32(1.0 / (actualDS * math.Sqrt(float64(numPasses))))
	r.dispatchBlur(ce, srcTex, bTex, ox, oy, srcW, srcH, dstW, dstH, radPx, sigmaScale, copyROI4, layerBounds4, p.ProgDir, p.ProgStartFrac)
	// Multi-pass variance-additive separable refinement when radius exceeds single 9-tap reach.
	for pass := 1; pass < numPasses; pass += 2 {
		pingTex, _ := r.ensureTransientTex(&r.blurPingTex, int(dstW), int(dstH), mtlPixelFormatRGBA8Unorm, mtlTextureUsageShaderRead|mtlTextureUsageShaderWrite)
		r.blurPingTex.frameSeq = r.curFrameSeq
		r.dispatchBlur(ce, bTex, pingTex, 0, 0, dstW, dstH, dstW, dstH, radPx, sigmaScale, copyROI4, layerBounds4, p.ProgDir, p.ProgStartFrac)
		r.dispatchBlur(ce, pingTex, bTex, 0, 0, dstW, dstH, dstW, dstH, radPx, sigmaScale, copyROI4, layerBounds4, p.ProgDir, p.ProgStartFrac)
	}
	if !isPopBlur && r.backdropCount < 7 && r.nextTexIdx < maxBoundTextures {
		r.backdropCount++
		idx := r.nextTexIdx
		r.nextTexIdx++
		r.boundTexs[idx], r.binds.ftexs[24+idx] = bTex, uintptr(bTex)
		rid := uint64(msg0(bTex, selGpuResourceID))
		r.binds.texTable[24+idx] = rid
		if slot.texTable.ptr != nil {
			unsafe.Slice((*uint64)(slot.texTable.ptr), 72)[24+idx] = rid
		}
		r.resSet.commit()
		r.texMetasHost[r.backdropCount] = texMetaGPU{TexIdx: uint32(idx), UVTexIdx: uint32(dstW), Pad: uint32(dstH), ROIRect: copyROI4}
		if slot.texMetas.ptr != nil {
			copy(unsafe.Slice((*texMetaGPU)(slot.texMetas.ptr), 64), r.texMetasHost[:])
		}
	}
}
func (r *Renderer) addWaitEvent(evt id, val uint64) {
	if evt == 0 || val == 0 {
		return
	}
	for i := range r.waitEvents {
		if r.waitEvents[i].evt == evt {
			if val > r.waitEvents[i].val {
				r.waitEvents[i].val = val
			}
			return
		}
	}
	r.waitEvents = append(r.waitEvents, waitEventRec{evt, val})
}
func (r *Renderer) resolveSceneTextures(sc *scene.GPUScene, res gpu.Resources, seq uint64, slot *frameSlot, mainNeedStore *bool) {
	if sc.SnapGen != 0 && sc.SceneFlags&(scene.SceneFlagHasImages|scene.SceneFlagHasCustom) == 0 {
		return
	}
	retireVal := uint64(0)
	if res.Textures != nil {
		retireVal = r.eventVal.Load() + 1
	}
	var slotMap []uint16
	ensureSlotMap := func() []uint16 {
		if slotMap == nil {
			slot.ensureTexSlotMap(r.dev.mtlDev, r.resSet)
			if slot.texSlotMap.ptr != nil {
				slotMap = unsafe.Slice((*uint16)(slot.texSlotMap.ptr), 65536)
			}
		}
		return slotMap
	}
	for i := range sc.Items {
		kind, pidRaw, _ := scene.UnpackItemKind(sc.Items[i].Kind)
		if kind == scene.KindCustom {
			r.hasCustomItems = true
			matID, bindID := scene.ResolveCustomItem(sc, uint32(i))
			if res.Materials != nil {
				if me, ok := res.Materials.Get(matID); ok && me.Desc.ReadsBackdrop {
					*mainNeedStore = true
				}
			}
			if int(bindID) > 0 && int(bindID) < len(sc.CustomBindings) {
				cb := sc.CustomBindings[bindID]
				if cb.Flags&scene.CustomBindBackdrop != 0 {
					*mainNeedStore = true
				}
				if res.Textures != nil {
					for _, tid := range cb.Tex {
						if tid != 0 {
							if ext, ok := r.store.ensureExternal(res.Textures, tid, seq); ok {
								r.addWaitEvent(ext.syncEvent, ext.syncValue)
								res.Textures.RetireOnFence(tid, retireVal)
							}
						}
					}
				}
			}
			continue
		}
		if kind != scene.KindImage {
			continue
		}
		sm := ensureSlotMap()
		if sm == nil || (res.Images == nil && res.Textures == nil) {
			continue
		}
		_, flags := scene.UnpackXFFlags(sc.Items[i].XFFlags)
		pid, isExt := uint16(pidRaw), flags&scene.FlagExternalTex != 0
		if pid == 0 || r.nextMetaIdx >= 64 || r.nextTexIdx >= maxBoundTextures {
			continue
		}
		if packed := sm[pid]; (!isExt && packed&0xFF != 0) || (isExt && packed>>8 != 0) {
			continue
		} else {
			var tex, texUV, texV id
			var tf uint32
			if !isExt {
				tex = r.store.ensureImage(res.Images, pid, seq)
			} else if ext, ok := r.store.ensureExternal(res.Textures, pid, seq); ok {
				r.addWaitEvent(ext.syncEvent, ext.syncValue)
				res.Textures.RetireOnFence(pid, retireVal)
				tex, texUV, texV = ext.tex, ext.texUV, ext.texV
				csRange := [3]uint32{0, 1 << 3, 1 << 4}[min(int(ext.cs), 2)] | uint32(bool2Int(ext.rng == gpu.YCbCrRangeFull))<<5
				if ext.fmt == gpu.TexFormatNV12 && texUV != 0 {
					tf = (1 << 2) | csRange
				} else if ext.fmt == gpu.TexFormatI420 && texUV != 0 && texV != 0 {
					tf = (1 << 6) | csRange
				}
			}
			needSlots := 1 + bool2Int(texUV != 0) + bool2Int(texV != 0)
			if tex == 0 || r.nextTexIdx+needSlots > maxBoundTextures {
				continue
			}
			tIdx, mIdx, uvIdx, vIdx := r.nextTexIdx, r.nextMetaIdx, uint32(0), uint32(0)
			r.nextTexIdx, r.nextMetaIdx, r.boundTexs[tIdx] = tIdx+1, mIdx+1, tex
			if texUV != 0 {
				uvIdx, r.boundTexs[r.nextTexIdx] = uint32(r.nextTexIdx), texUV
				r.nextTexIdx++
			}
			if texV != 0 {
				vIdx, r.boundTexs[r.nextTexIdx] = uint32(r.nextTexIdx), texV
				r.nextTexIdx++
			}
			r.texMetasHost[mIdx] = texMetaGPU{TexIdx: uint32(tIdx), UVTexIdx: uvIdx, Flags: tf, Pad: vIdx}
			if packed == 0 {
				slot.texSlotClear = append(slot.texSlotClear, pid)
			}
			sm[pid] = [2]uint16{(packed & 0xFF00) | uint16(mIdx), (packed & 0x00FF) | (uint16(mIdx) << 8)}[bool2Int(isExt)]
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
		r.binds.ftexs[8+i], r.binds.texTable[8+i] = uintptr(whiteTex), wRID
		r.binds.ftexs[16+i], r.binds.texTable[16+i] = uintptr(zeroTex), zRID
		if mt := r.store.atlasTexture(scene.AtlasMask, uint16(i)); mt != 0 {
			r.binds.ftexs[i], r.binds.texTable[i] = uintptr(mt), uint64(msg0(mt, selGpuResourceID))
		}
		if st := r.store.atlasTexture(scene.AtlasShape, uint16(i)); st != 0 {
			r.binds.ftexs[8+i], r.binds.texTable[8+i] = uintptr(st), uint64(msg0(st, selGpuResourceID))
		}
		if ct := r.store.atlasTexture(scene.AtlasColor, uint16(i)); ct != 0 {
			r.binds.ftexs[16+i], r.binds.texTable[16+i] = uintptr(ct), uint64(msg0(ct, selGpuResourceID))
		}
	}
	for i := range r.boundTexs {
		t := r.boundTexs[i]
		r.binds.ftexs[24+i], r.binds.texTable[24+i] = uintptr(zeroTex), zRID
		if t != 0 {
			r.binds.ftexs[24+i], r.binds.texTable[24+i] = uintptr(t), uint64(msg0(t, selGpuResourceID))
		}
	}
	if slot.texTable.ptr != nil {
		copy(unsafe.Slice((*uint64)(slot.texTable.ptr), 72), r.binds.texTable[:])
	}
}
func (r *Renderer) bindAllMainResources(enc id, slot *frameSlot) {
	zb := r.zeroBuf.buf
	r.binds.vbufs = [8]uintptr{uintptr(bufOr(slot.items.buf, zb)), uintptr(bufOr(slot.xforms.buf, zb)), uintptr(bufOr(slot.glyphInsts.buf, zb)), uintptr(bufOr(slot.glyphMetrics.buf, zb)), uintptr(bufOr(slot.curveShapes.buf, zb)), uintptr(bufOr(slot.visAllIds.buf, zb))}
	r.binds.voffs, r.binds.foffs = [8]uintptr{}, [8]uintptr{}
	r.binds.setVertexBuffers(enc, 0, 6)
	msg3(enc, selSetVertexBufferOffsetAtIndex, uintptr(bufOr(slot.params.buf, zb)), 0, 7)
	msg3(enc, selSetVertexBufferOffsetAtIndex, uintptr(bufOr(slot.clips.buf, zb)), 0, 8)
	r.binds.fbufs = [8]uintptr{uintptr(bufOr(slot.items.buf, zb)), uintptr(bufOr(slot.xforms.buf, zb)), uintptr(bufOr(slot.clips.buf, zb)), uintptr(bufOr(slot.params.buf, zb)), uintptr(bufOr(slot.glyphInsts.buf, zb)), uintptr(bufOr(slot.glyphMetrics.buf, zb)), uintptr(bufOr(slot.curveShapes.buf, zb)), uintptr(bufOr(slot.curveSegs.buf, zb))}
	r.binds.setFragmentBuffers(enc, 0, 8)
	r.binds.fbufs = [8]uintptr{uintptr(bufOr(slot.curveBands.buf, zb)), uintptr(bufOr(slot.curveIndices.buf, zb)), uintptr(bufOr(slot.brushes.buf, zb)), uintptr(bufOr(slot.gradStops.buf, zb)), uintptr(bufOr(slot.texSlotMap.buf, zb)), uintptr(bufOr(slot.texMetas.buf, zb))}
	r.binds.setFragmentBuffers(enc, 8, 6)
	msg3(enc, selSetFragmentBufferOffsetAtIndex, uintptr(bufOr(slot.texTable.buf, zb)), 0, 16)
	if !r.dev.hasResidencySet {
		r.resSet.useRenderResource(enc, zb, mtlResourceUsageRead)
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
func (r *Renderer) encodeSpanRange(cmd, targetTex id, tbdrAtts int, dLoad uint64, clearPSO id, enc id, sc *scene.GPUScene, useCPU bool, p *gpu.RDGPass, slot *frameSlot, psos *corePSOs, uniPSO, ezPSO id, numAtts, activeAtt int, scissorRects []geom.RectF, stats *gpu.FrameStats, res gpu.Resources) {
	if !r.uniBound || r.lastUni != r.binds.uni {
		r.bindSpanUniforms(enc)
		r.uniBound, r.lastUni = true, r.binds.uni
	}
	startSpan, endSpan := int(p.SpanStart), int(p.SpanStart+p.SpanCount)
	if endSpan == startSpan && len(sc.Spans) == 0 && len(sc.Items) > 0 {
		endSpan = 1
	}
	curEnc := enc
	drawOne := func(activeDr *geom.RectF) {
		dsPassB := r.dev.dssDisabled
		for s := endSpan - 1; ezPSO != 0 && s >= startSpan; s-- {
			var cnt, base uint32
			if s == endSpan-1 {
				dsPassB = r.dev.dssPassBTestLE
				setSpanState(curEnc, bufOr(slot.visOpqIds.buf, r.zeroBuf.buf), r.dev.dssPassAWriteLess, ezPSO)
			}
			if (s < len(sc.Spans) && !sc.Spans[s].DepthBiasPassA) || (useCPU && (s >= len(r.drawList.Spans) || r.drawList.Spans[s].OpaqueCount == 0)) {
				continue
			} else if useCPU {
				cnt, base = r.drawList.Spans[s].OpaqueCount, r.drawList.Spans[s].OpaqueStart
			}
			drawSpanPass(curEnc, slot.indArgs.buf, useCPU, cnt, base, (s*2+1)*16, stats)
		}
		setSpanState(curEnc, bufOr(slot.visAllIds.buf, r.zeroBuf.buf), dsPassB, uniPSO)
		for s := startSpan; s < endSpan; s++ {
			var cnt, base uint32
			if useCPU {
				if s >= len(r.drawList.Spans) || r.drawList.Spans[s].DrawCount == 0 {
					continue
				}
				cnt, base = r.drawList.Spans[s].DrawCount, r.drawList.Spans[s].DrawStart
			}
			if !useCPU || !r.hasCustomItems || res.Materials == nil {
				drawSpanPass(curEnc, slot.indArgs.buf, useCPU, cnt, base, (s*2)*16, stats)
				continue
			}
			// Split Pass B around KindCustom draws to preserve exact painter's Z-order.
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
					drawSpanPass(curEnc, slot.indArgs.buf, true, uint32(idx-batchStart), uint32(batchStart), 0, stats)
				}
				curEnc = r.drawCustomItem(cmd, targetTex, tbdrAtts, dLoad, clearPSO, curEnc, sc, uint32(idx), itemIdx, slot, psos, numAtts, activeAtt, ezPSO != 0, activeDr, stats, res)
				r.bindAllMainResources(curEnc, slot)
				r.bindSpanUniforms(curEnc)
				setSpanState(curEnc, bufOr(slot.visAllIds.buf, r.zeroBuf.buf), dsPassB, uniPSO)
				batchStart = idx + 1
			}
			if end > batchStart {
				drawSpanPass(curEnc, slot.indArgs.buf, true, uint32(end-batchStart), uint32(batchStart), 0, stats)
			}
		}
	}
	if len(scissorRects) == 0 {
		drawOne(nil)
		return
	}
	scissorScale := posOr(sc.Scale, max(r.scale, 1))
	for i := range scissorRects {
		dr := scissorRects[i]
		if x0, y0, x1, y1, ok := scissorPxBounds(dr, scissorScale, r.width, r.height); ok {
			setScissorBounds(curEnc, x0, y0, x1, y1)
			drawOne(&dr)
		}
	}
	setScissorBounds(curEnc, 0, 0, r.width, r.height)
}
func (r *Renderer) findBackdropForItem(sc *scene.GPUScene, it scene.Item) id {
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
func (r *Renderer) captureCustomBackdrop(cmd, targetTex, enc id, tbdrAtts int, dLoad uint64, clearPSO id, sc *scene.GPUScene, it scene.Item, blurDIP float32, slot *frameSlot, psos *corePSOs, activeDr *geom.RectF, stats *gpu.FrameStats) (newEnc, backTex id) {
	if psos == nil && targetTex == r.offscreenTex && r.dev != nil {
		psos, _ = r.dev.ensurePSOSet(r.pixelFmt, tbdrAtts)
	}
	scale := max(r.binds.uni.Scale, 1)
	if enc == r.mainRE {
		r.closeMainRE(false)
	} else if enc != 0 {
		msg0(enc, selEndEncoding)
	}
	bx, by, bw, bh := 0, 0, max(int(math.Ceil(float64(it.Geom[2]*scale))), 1), max(int(math.Ceil(float64(it.Geom[3]*scale))), 1)
	xfIdx, _ := scene.UnpackXFFlags(it.XFFlags)
	if int(xfIdx) < len(sc.Transforms) {
		if sr, ok := scene.ProjectRectH(sc.Transforms[xfIdx], geom.RectF{X: float64(it.Geom[0]), Y: float64(it.Geom[1]), W: float64(it.Geom[2]), H: float64(it.Geom[3])}); ok && sr.W > 0 && sr.H > 0 {
			bx = max(int(math.Floor((sr.X-float64(r.binds.uni.OriginX))*float64(scale))), 0)
			by = max(int(math.Floor((sr.Y-float64(r.binds.uni.OriginY))*float64(scale))), 0)
			bw = max(int(math.Ceil(sr.W*float64(scale))), 1)
			bh = max(int(math.Ceil(sr.H*float64(scale))), 1)
		}
	}
	backTex, _ = r.ensureTransientTex(&r.customBackTex, bw, bh, r.pixelFmt, mtlTextureUsageRenderTarget|mtlTextureUsageShaderRead|mtlTextureUsageShaderWrite)
	if blurDIP > 0 {
		ce := msg0(cmd, selComputeCommandEncoder)
		msg1(ce, selSetComputePipelineState, uintptr(r.dev.psoROIBlur))
		r.dispatchBlur(ce, targetTex, backTex, int32(bx), int32(by), int32(bw), int32(bh), int32(bw), int32(bh), blurDIP*scale, 1.0, [4]float32{}, [4]float32{}, [2]float32{}, 0)
		msg0(ce, selEndEncoding)
	} else if psos != nil && psos.blitFmt != 0 {
		bpe := r.beginSimplePass(cmd, backTex, bw, bh, mtlLoadActionDontCare)
		if !r.dev.hasResidencySet {
			r.resSet.useRenderResource(bpe, targetTex, mtlResourceUsageRead)
		}
		msg2(bpe, selSetFragmentTextureAtIndex, uintptr(targetTex), 0)
		oldGop := r.binds.gop
		r.binds.gop = groupOpUniformsGPU{
			Rect:      [4]float32{0, 0, float32(bw), float32(bh)},
			AtlasRect: [4]float32{float32(bx), float32(by), float32(bw), float32(bh)},
			VPW:       float32(bw), VPH: float32(bh), Alpha: 1,
		}
		r.drawLayerQuad(bpe, psos.blitFmt, false, stats)
		r.binds.gop = oldGop
		msg0(bpe, selEndEncoding)
	}
	if enc == r.mainRE || r.mainOpened {
		newEnc = r.beginMainRenderPass(cmd, targetTex, r.width, r.height, mtlLoadActionLoad, sc.ClearColor, func() uint64 {
			if dLoad != 0 && r.mainPassStore {
				return mtlLoadActionLoad
			}
			return dLoad
		}(), tbdrAtts)
		r.mainRE = newEnc
	} else {
		newEnc = r.beginSimplePass(cmd, targetTex, max(int(math.Ceil(float64(r.binds.uni.TargetW*scale))), 1), max(int(math.Ceil(float64(r.binds.uni.TargetH*scale))), 1), mtlLoadActionLoad)
	}
	if activeDr != nil {
		if x0, y0, x1, y1, ok := scissorPxBounds(*activeDr, scale, r.width, r.height); ok {
			setScissorBounds(newEnc, x0, y0, x1, y1)
		}
	}
	return newEnc, backTex
}
func (r *Renderer) drawCustomItem(cmd, targetTex id, tbdrAtts int, dLoad uint64, clearPSO id, enc id, sc *scene.GPUScene, drawListIdx, itemIdx uint32, slot *frameSlot, psos *corePSOs, numAtts, activeAtt int, useDepth bool, activeDr *geom.RectF, stats *gpu.FrameStats, res gpu.Resources) id {
	if int(itemIdx) >= len(sc.Items) {
		return enc
	}
	it := sc.Items[itemIdx]
	matID, bindID := scene.ResolveCustomItem(sc, itemIdx)
	entry, ok := res.Materials.Get(matID)
	if matID == 0 || !ok {
		return enc
	}
	pso, err := r.dev.customPipeline(entry, r.pixelFmt, numAtts, activeAtt, useDepth, r.store.retireCustomPSO)
	if err != nil || pso == 0 {
		return enc
	}
	var cb scene.CustomTexBinding
	if int(bindID) > 0 && int(bindID) < len(sc.CustomBindings) {
		cb = sc.CustomBindings[bindID]
	}
	readsBackdrop := entry.Desc.ReadsBackdrop || cb.Flags&scene.CustomBindBackdrop != 0
	var backdropTex id
	if readsBackdrop {
		if backdropTex = r.findBackdropForItem(sc, it); backdropTex == 0 {
			enc, backdropTex = r.captureCustomBackdrop(cmd, targetTex, enc, tbdrAtts, dLoad, clearPSO, sc, it, cb.BackdropBlur, slot, psos, activeDr, stats)
		}
	}
	zeroTex := r.store.ensureZeroTex()
	msg2(enc, selSetFragmentSamplerStateAtIndex, uintptr(r.dev.samplerLinear), 0)
	msg2(enc, selSetFragmentSamplerStateAtIndex, uintptr(r.dev.samplerNearest), 1)
	msg1(enc, selSetRenderPipelineState, uintptr(pso))
	msg1(enc, selSetDepthStencilState, uintptr([2]id{r.dev.dssDisabled, r.dev.dssPassBTestLE}[bool2Int(useDepth)]))
	zb := r.zeroBuf.buf
	r.binds.vbufs = [8]uintptr{uintptr(bufOr(slot.items.buf, zb)), uintptr(bufOr(slot.xforms.buf, zb)), uintptr(bufOr(slot.params.buf, zb)), uintptr(bufOr(slot.visAllIds.buf, zb))}
	r.binds.setVertexBuffers(enc, 0, 4)
	msg3(enc, selSetVertexBytesLengthAtIndex, uintptr(unsafe.Pointer(&r.binds.uni)), unsafe.Sizeof(r.binds.uni), 4)
	msg3(enc, selSetVertexBufferOffsetAtIndex, uintptr(bufOr(slot.clips.buf, zb)), 0, 5)
	msg3(enc, selSetFragmentBufferOffsetAtIndex, uintptr(bufOr(slot.xforms.buf, zb)), 0, 1)
	msg3(enc, selSetFragmentBufferOffsetAtIndex, uintptr(bufOr(slot.clips.buf, zb)), 0, 2)
	for t := range 4 {
		tex := zeroTex
		if t == 0 && readsBackdrop && backdropTex != 0 {
			tex = backdropTex
		} else if cb.Tex[t] != 0 && res.Textures != nil {
			if ext, ok := r.store.ensureExternal(res.Textures, cb.Tex[t], r.frameSeq.Load()); ok && ext.tex != 0 {
				tex = ext.tex
			}
		}
		if !r.dev.hasResidencySet && tex != 0 {
			r.resSet.useRenderResource(enc, tex, mtlResourceUsageRead)
		}
		msg2(enc, selSetFragmentTextureAtIndex, uintptr(tex), uintptr(t))
	}
	msg5(enc, selDrawPrimitivesInstanced, uintptr(mtlPrimitiveTypeTriangleStrip), 0, 4, 1, uintptr(drawListIdx))
	stats.CustomDraws++
	return enc
}
func (r *Renderer) ensureTransientTex(t *transientTex, minW, minH int, pf, usage uint64) (id, bool) {
	if t.tex != 0 && t.w >= minW && t.h >= minH && t.fmt == pf {
		t.validW, t.validH = minW, minH
		return t.tex, false
	}
	r.store.retireObj(t.tex)
	tex := createTexture2DWithSwizzle(r.dev.mtlDev, pf, minW, minH, mtlStorageModePrivate, usage, 0)
	r.resSet.add(tex)
	r.resSet.commit()
	*t = transientTex{tex: tex, w: minW, h: minH, validW: minW, validH: minH, fmt: pf}
	return tex, true
}
