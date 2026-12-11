//go:build windows && (amd64 || arm64)

package d3d12

import (
	"fmt"
	"math"
	"syscall"
	"time"
	"unsafe"

	"github.com/ekesti/etch/gfx/geom"
	"github.com/ekesti/etch/gfx/gpu"
	"github.com/ekesti/etch/gfx/scene"
)

var (
	dcompInitOnce syncOnceProc
)

type syncOnceProc struct {
	done bool
	proc *syscall.LazyProc
}

func (r *Renderer) attachCompositionSwapChain(hwnd, sc1 uintptr) error {
	if !dcompInitOnce.done {
		dcompInitOnce.done = true
		k32 := syscall.NewLazyDLL("kernel32.dll")
		buf := make([]uint16, syscall.MAX_PATH)
		n, _, _ := k32.NewProc("GetSystemDirectoryW").Call(uintptr(unsafe.Pointer(&buf[0])), uintptr(len(buf)))
		sysDir := `C:\Windows\System32`
		if n > 0 && int(n) <= len(buf) {
			sysDir = syscall.UTF16ToString(buf[:n])
		}
		dcompInitOnce.proc = syscall.NewLazyDLL(sysDir + `\dcomp.dll`).NewProc("DCompositionCreateDevice2")
	}
	if dcompInitOnce.proc == nil || dcompInitOnce.proc.Find() != nil {
		return fmt.Errorf("d3d12: DCompositionCreateDevice2 unavailable")
	}
	iidDComp := parseGUID("c37ea93a-e7aa-450d-b16f-9746cb0407f3")
	if hr, _, _ := dcompInitOnce.proc.Call(0, uintptr(unsafe.Pointer(&iidDComp)), uintptr(unsafe.Pointer(&r.dcompDev))); failed(hr) || r.dcompDev == 0 {
		return hrErr("DCompositionCreateDevice2", hr)
	}
	if hr := com4(r.dcompDev, 6, hwnd, 1, uintptr(unsafe.Pointer(&r.dcompTgt))); failed(hr) {
		return hrErr("IDCompositionDevice::CreateTargetForHwnd", hr)
	}
	if hr := com2(r.dcompDev, 7, uintptr(unsafe.Pointer(&r.dcompVis))); failed(hr) {
		return hrErr("IDCompositionDevice::CreateVisual", hr)
	}
	if hr := com2(r.dcompVis, 15, sc1); failed(hr) {
		return hrErr("IDCompositionVisual::SetContent", hr)
	}
	if hr := com2(r.dcompTgt, 3, r.dcompVis); failed(hr) {
		return hrErr("IDCompositionTarget::SetRoot", hr)
	}
	if hr := com1(r.dcompDev, 3); failed(hr) {
		return hrErr("IDCompositionDevice::Commit", hr)
	}
	return nil
}

func (r *Renderer) addWaitFence(fence, val uint64) {
	if fence == 0 || val == 0 {
		return
	}
	fPtr := uintptr(fence)
	for i := range r.waitFences {
		if r.waitFences[i].fence == fPtr {
			if val > r.waitFences[i].val {
				r.waitFences[i].val = val
			}
			return
		}
	}
	r.waitFences = append(r.waitFences, waitFenceRec{fence: fPtr, val: val})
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
			r.dirtyPxRects = append(r.dirtyPxRects, d3d12Rect{Left: px0, Top: py0, Right: px1, Bottom: py1})
		}
	}
	// Iteratively merge any overlapping pixel rects so partial-dirty scissor passes never double-blend.
	for merged := true; merged; {
		merged = false
		for i := 0; i < len(r.dirtyPxRects); i++ {
			a := &r.dirtyPxRects[i]
			for j := i + 1; j < len(r.dirtyPxRects); {
				b := r.dirtyPxRects[j]
				if a.Left < b.Right && a.Right > b.Left && a.Top < b.Bottom && a.Bottom > b.Top {
					a.Left, a.Top = min(a.Left, b.Left), min(a.Top, b.Top)
					a.Right, a.Bottom = max(a.Right, b.Right), max(a.Bottom, b.Bottom)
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
	for _, rc := range r.dirtyPxRects {
		wPx, hPx := float64(rc.Right-rc.Left), float64(rc.Bottom-rc.Top)
		areaPx += wPx * hPx
		r.activeDirtyBuf = append(r.activeDirtyBuf, geom.RectF{
			X: float64(rc.Left) * invScale,
			Y: float64(rc.Top) * invScale,
			W: wPx * invScale,
			H: hPx * invScale,
		})
	}
	if len(r.dirtyPxRects) == 0 || areaPx >= float64(r.width)*float64(r.height)*0.55 {
		r.activeDirtyBuf = r.activeDirtyBuf[:0]
		r.dirtyPxRects = r.dirtyPxRects[:0]
		return nil, false
	}
	return r.activeDirtyBuf, true
}

func (r *Renderer) stageMainSRV(mainTex *gpuTex) *gpuTex {
	if r.isOffscr || mainTex.srvIdx != 0 {
		return mainTex
	}
	r.ensureTransientTex(&r.swapCopyTex, mainTex.w, mainTex.h, r.pixelFmt, d3d12ResFlagNone)
	if r.swapCopyTex.res == 0 {
		return mainTex
	}
	r.transitionTex(mainTex, d3d12ResStateCopySource, d3d12BarrierLayoutCopySource, d3d12BarrierSyncCopy, d3d12BarrierAccessCopySource)
	r.transitionTex(&r.swapCopyTex, d3d12ResStateCopyDest, d3d12BarrierLayoutCopyDest, d3d12BarrierSyncCopy, d3d12BarrierAccessCopyDest)
	dstLoc := d3d12TextureCopyLocation{Resource: r.swapCopyTex.res, Type: 0}
	srcLoc := d3d12TextureCopyLocation{Resource: mainTex.res, Type: 0}
	srcBox := d3d12Box{Right: uint32(mainTex.w), Bottom: uint32(mainTex.h), Back: 1}
	com7(r.cl, slotCLCopyTextureRegion, uintptr(unsafe.Pointer(&dstLoc)), 0, 0, 0, uintptr(unsafe.Pointer(&srcLoc)), uintptr(unsafe.Pointer(&srcBox)))
	return &r.swapCopyTex
}

// Render executes sc according to plan and res on D3D12 SM 6.6 with zero steady-state allocations.
func (r *Renderer) Render(sc *scene.GPUScene, plan *gpu.RDGPlan, res gpu.Resources) (gpu.FrameStats, error) {
	var stats gpu.FrameStats
	if r == nil || r.dev == nil || r.dev.IsLost() || sc == nil || plan == nil {
		if r != nil && r.dev != nil && r.dev.IsLost() {
			return stats, gpu.ErrDeviceLost
		}
		return stats, nil
	}

	slot := &r.slots[r.curSlot]
	if slot.fenceVal > 0 {
		waitFence(r.fence, slot.fenceVal)
		if r.lastTexReg != nil {
			r.lastTexReg.CompleteFence(slot.fenceVal)
		}
		slot.fenceVal = 0
	}
	completedVal := r.completedFenceVal()
	r.drainRetiredPSOs(completedVal, false)
	if res.Textures != nil {
		r.lastTexReg = res.Textures
		res.Textures.CompleteFence(completedVal)
	}
	seq := r.frameSeq.Add(1)
	res.Textures.AdvanceFrame()
	res.Materials.AdvanceFrame()

	var target *gpuTex
	var bufAge uint32
	if r.isOffscr {
		if r.offscreenTex.res == 0 {
			return stats, gpu.ErrFrameSkipped
		}
		target = &r.offscreenTex
		if r.offscreenRendered && !r.needFullFrame {
			bufAge = 1
		}
	} else {
		if r.swapChain == 0 {
			return stats, gpu.ErrFrameSkipped
		}
		idx := int(com1(r.swapChain, slotSwapGetCurrentBackBufferIndex))
		if idx < 0 || idx >= swapBufferCount || r.swapBufs[idx].res == 0 {
			return stats, gpu.ErrFrameSkipped
		}
		target = &r.swapBufs[idx]
		if !r.needFullFrame && r.seenGen[idx] == r.swapGen && r.seenSeq[idx] != 0 && r.seenSeq[idx] < seq {
			if age := uint32(seq - r.seenSeq[idx]); age <= maxTrackedSwapBufs {
				bufAge = age
			}
		}
		r.seenGen[idx], r.seenSeq[idx] = r.swapGen, seq
	}

	tStart := time.Now()
	_ = com1(slot.alloc, slotAllocReset)
	if hr := com3(r.cl, slotCLReset, slot.alloc, 0); failed(hr) {
		return stats, hrErr("CommandList::Reset", hr)
	}
	r.hasPendingSubmit = true
	r.waitFences = r.waitFences[:0]
	r.srvPool.resetDynSlot(r.curSlot)
	slot.cbv.reset(r.dev.dev)
	slot.ensureAllStatic(r.dev.dev)
	r.store.beginFrame(r.cl, r.curSlot, completedVal, r.fenceSeq.Load()+1)
	whiteTex, zeroTex := r.store.ensureWhiteTex(), r.store.ensureZeroTex()

	if res.MaskAtlas != nil || res.ShapeAtlas != nil || res.ColorAtlas != nil {
		ss := r.atlasSync.Sync(res, r.store)
		stats.UploadedBytes += ss.UploadedBytes
		stats.StagedCopies += ss.PartialRects + ss.FullPages
	}
	r.store.sweepEvicted(res.Images, res.Textures)

	baseScale := max(r.scale, 1)
	scale := posOr(sc.Scale, baseScale)
	vpW := posOr(sc.LayoutWidth, float32(r.width)/baseScale)
	vpH := posOr(sc.LayoutHeight, float32(r.height)/baseScale)
	if slot.texSlotMap.ptr != nil && len(slot.texSlotClear) > 0 {
		sm := unsafe.Slice((*uint16)(slot.texSlotMap.ptr), 65536)
		for _, k := range slot.texSlotClear {
			sm[k] = 0
		}
		slot.texSlotClear = slot.texSlotClear[:0]
	}
	clear(r.boundTexs[:])
	clear(r.texMetasHost[:])
	r.nextTexIdx, r.nextMetaIdx, r.backdropCount = 0, 8, 0
	r.frameBlurIdx, r.framePerGroupIdx = 0, 0
	r.hasCustomItems, r.mainPassOpen, r.scratchCleared = false, false, false
	r.lastCBV, r.lastSlotHeapBase = 0, uint32(r.curSlot*heapOffCountPerSlot)

	r.resolveSceneTextures(sc, res, seq, slot)
	activeDirty, partialDirty := r.buildActiveDirty(sc, bufAge, vpW, vpH, scale)
	r.uploadScenePools(sc, activeDirty, slot, seq, &stats)
	useCPU := plan.CullMode == scene.CullCPU || r.hasCustomItems
	nItems, nSpans, dirtyCount := uint32(len(sc.Items)), uint32(len(sc.Spans)), uint32(len(activeDirty))
	r.prepareSpansAndCull(sc, activeDirty, useCPU, slot, nItems, nSpans, vpW, vpH, &stats)
	r.flushBufferStaging(slot)
	slot.writeDescriptors(r.dev.dev, r.srvPool.cpuStart, r.srvPool.inc, r.curSlot)

	psos, err := r.dev.ensurePSOSet(r.pixelFmt)
	if err != nil {
		return stats, err
	}
	r.prepareAtlasBindings(slot, whiteTex, zeroTex)

	// Bind shader-visible descriptor heap once per command list.
	com3(r.cl, slotCLSetDescriptorHeaps, 1, uintptr(unsafe.Pointer(&r.srvPool.heap)))
	nTargets := len(plan.Targets)
	if cap(r.targetPerGroup) < nTargets {
		r.targetPerGroup = make([]bool, nTargets)
		r.targetROI = make([]geom.RectF, nTargets)
		r.targetDst = make([]int32, nTargets)
		r.blurTargetSlot = make([]int32, nTargets)
		r.perGroupSlot = make([]int32, nTargets)
	} else {
		r.targetPerGroup = r.targetPerGroup[:nTargets]
		r.targetROI = r.targetROI[:nTargets]
		r.targetDst = r.targetDst[:nTargets]
		r.blurTargetSlot = r.blurTargetSlot[:nTargets]
		r.perGroupSlot = r.perGroupSlot[:nTargets]
	}
	clear(r.targetPerGroup)
	clear(r.targetROI)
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
	mainOpened := false

	for i := 0; i < len(plan.Passes); i++ {
		p := &plan.Passes[i]
		hasTgt := p.TargetIdx >= 0 && int(p.TargetIdx) < nTargets
		switch p.Kind {
		case gpu.RDGPassGPUCull:
			if !useCPU && nItems > 0 {
				r.encodeComputeCull(slot, nItems, nSpans, dirtyCount, vpW, vpH, scale, sceneFlags)
			}
		case gpu.RDGPassComputeROIBlur:
			needMain := false
			for j := i; j < len(plan.Passes) && plan.Passes[j].Kind == gpu.RDGPassComputeROIBlur; j++ {
				if plan.Passes[j].SecondaryTargetIdx < 0 {
					needMain = true
					break
				}
			}
			var mainSRV *gpuTex
			if needMain {
				r.ensureMainPass(target, &mainOpened, partialDirty, sc, psos.clear, vpW, vpH, &stats)
				r.closeMainPass()
				mainSRV = r.stageMainSRV(target)
				r.transitionTex(mainSRV, d3d12ResStateAllShaderRes, d3d12BarrierLayoutShaderResource, d3d12BarrierSyncComputeShading, d3d12BarrierAccessShaderRes)
			} else {
				r.closeMainPass()
			}
			com2(r.cl, slotCLSetComputeRootSignature, r.dev.rootSig)
			com2(r.cl, slotCLSetPipelineState, r.dev.psoROIBlur)
			for ; i < len(plan.Passes) && plan.Passes[i].Kind == gpu.RDGPassComputeROIBlur; i++ {
				bp := &plan.Passes[i]
				if bp.TargetIdx >= 0 && int(bp.TargetIdx) < nTargets && plan.Targets[bp.TargetIdx].Width > 0 && plan.Targets[bp.TargetIdx].Height > 0 {
					r.encodeROIBlur(mainSRV, sc, plan, slot, plan.Targets[bp.TargetIdx], bp, scale, seq)
					stats.BlurPasses++
				}
			}
			i--
		case gpu.RDGPassExport:
			if hasTgt && plan.Targets[p.TargetIdx].ExportID != 0 && plan.Targets[p.TargetIdx].Width > 0 && plan.Targets[p.TargetIdx].Height > 0 {
				exportOnly := p.LayerOpIdx >= 0 && int(p.LayerOpIdx) < len(sc.LayerOps) && sc.LayerOps[p.LayerOpIdx].ExportOnly
				if !exportOnly {
					r.ensureMainPass(target, &mainOpened, partialDirty, sc, psos.clear, vpW, vpH, &stats)
				}
				r.closeMainPass()
				r.encodeExportPass(target, p, plan.Targets[p.TargetIdx], sc, slot, psos, useCPU, vpW, vpH, scale, &stats, res)
			}
		case gpu.RDGPassScratchGroup:
			r.encodeScratchGroupComposite(target, &mainOpened, partialDirty, p, sc, plan, slot, psos, vpW, vpH, scale, seq, &stats)
		case gpu.RDGPassMainRender:
			if hasTgt {
				r.closeMainPass()
				if r.targetPerGroup[p.TargetIdx] {
					td := plan.Targets[p.TargetIdx]
					rt := r.allocPerGroupTex(p.TargetIdx, int(max(td.Width, 1)), int(max(td.Height, 1)), seq)
					if rt != nil && rt.res != 0 {
						r.transitionTex(rt, d3d12ResStateRenderTarget, d3d12BarrierLayoutRenderTarget, d3d12BarrierSyncRenderTarget, d3d12BarrierAccessRenderTarget)
						var zc [4]float32
						r.beginRenderPass(rt, &zc, false, false)
						uni := frameUniformsGPU{
							ItemCount: nItems, SpanCount: nSpans, VPW: vpW, VPH: vpH, Scale: scale,
							OriginX: float32(p.CopyROI.X), OriginY: float32(p.CopyROI.Y),
							TargetW: float32(rt.w) / scale, TargetH: float32(rt.h) / scale,
							BackdropCount: r.backdropCount, SceneFlags: sceneFlags,
						}
						r.encodeSpanRange(rt, nil, sc, useCPU, p, slot, psos.unifiedNoDepth, 0, uni, false, &stats, res)
						r.endRenderPass()
						r.transitionTex(rt, d3d12ResStateAllShaderRes, d3d12BarrierLayoutShaderResource, d3d12BarrierSyncPixelShading, d3d12BarrierAccessShaderRes)
					}
				} else {
					i = r.renderScratchBatch(plan, i, sc, useCPU, slot, psos.unifiedNoDepth, vpW, vpH, scale, sceneFlags, &stats, res)
				}
				continue
			}
			r.ensureMainPass(target, &mainOpened, partialDirty, sc, psos.clear, vpW, vpH, &stats)
			uni := frameUniformsGPU{ItemCount: nItems, SpanCount: nSpans, VPW: vpW, VPH: vpH, Scale: scale, DirtyRectCount: dirtyCount, TargetW: vpW, TargetH: vpH, BackdropCount: r.backdropCount, SceneFlags: sceneFlags}
			r.encodeSpanRange(target, target, sc, useCPU, p, slot, psos.unified, psos.earlyZ, uni, partialDirty, &stats, res)
		}
	}
	if !mainOpened {
		r.ensureMainPass(target, &mainOpened, partialDirty, sc, psos.clear, vpW, vpH, &stats)
	}
	r.closeMainPass()
	if !r.isOffscr {
		r.transitionTex(target, d3d12ResStatePresent, d3d12BarrierLayoutPresent, d3d12BarrierSyncNone, d3d12BarrierAccessCommon)
	} else {
		r.transitionTex(target, d3d12ResStateCommon, d3d12BarrierLayoutCommon, d3d12BarrierSyncAll, d3d12BarrierAccessCommon)
	}
	r.offscreenRendered = r.offscreenRendered || r.isOffscr
	r.needFullFrame = false
	stats.EncodeNS = time.Since(tStart).Nanoseconds()
	r.lastCPUEncodeUS = float64(stats.EncodeNS) / 1000.0
	return stats, nil
}

func (r *Renderer) transitionTex(t *gpuTex, wantState, wantLayout, syncAfter, accessAfter uint32) {
	if t == nil || t.res == 0 {
		return
	}
	if r.dev.enhancedBarriers && r.cl7 != 0 {
		if t.curLayout == wantLayout {
			return
		}
		tb := d3d12TextureBarrier{
			SyncBefore:   d3d12BarrierSyncAll,
			SyncAfter:    syncAfter,
			AccessBefore: d3d12BarrierAccessCommon,
			AccessAfter:  accessAfter,
			LayoutBefore: t.curLayout,
			LayoutAfter:  wantLayout,
			Resource:     t.res,
			Subresources: d3d12BarrierSubresourceRange{IndexOrFirstMipLevel: 0xFFFFFFFF},
		}
		bg := d3d12BarrierGroup{Type: d3d12BarrierTypeTexture, NumBarriers: 1, Barriers: uintptr(unsafe.Pointer(&tb))}
		com3(r.cl7, slotCLBarrier, 1, uintptr(unsafe.Pointer(&bg)))
		t.curLayout, t.curState = wantLayout, wantState
		return
	}
	transitionLegacy(r.cl, t.res, &t.curState, wantState)
	t.curLayout = wantLayout
}

func (r *Renderer) transitionBuf(b *gpuBuf, wantState uint32) {
	if b == nil || b.res == 0 || b.curState == wantState {
		return
	}
	transitionLegacy(r.cl, b.res, &b.curState, wantState)
}

func (r *Renderer) flushBufferStaging(slot *frameSlot) {
	for _, b := range slot.allBufs() {
		if b.needDefault && b.res != 0 && b.stg != 0 && (b.pendingCopyLen > 0 || len(b.patchedIdxs) > 0 || len(b.pendingRanges) > 0) {
			r.transitionBuf(b, d3d12ResStateCopyDest)
			if b.pendingCopyLen > 0 {
				com6(r.cl, slotCLCopyBufferRegion, b.res, 0, b.stg, 0, uintptr(b.pendingCopyLen))
				b.pendingCopyLen = 0
			} else {
				stride := uintptr(b.stride)
				for _, rg := range b.pendingRanges {
					off := uintptr(rg.Start) * stride
					sz := uintptr(rg.Count) * stride
					com6(r.cl, slotCLCopyBufferRegion, b.res, off, b.stg, off, sz)
				}
				for _, idx := range b.patchedIdxs {
					off := uintptr(idx) * stride
					com6(r.cl, slotCLCopyBufferRegion, b.res, off, b.stg, off, stride)
				}
			}
			b.patchedIdxs = b.patchedIdxs[:0]
			b.pendingRanges = b.pendingRanges[:0]
			r.transitionBuf(b, d3d12ResStateAllShaderRes)
		}
	}
}

func (r *Renderer) beginRenderPass(rt *gpuTex, clearColor *[4]float32, useDepth, clearDepth bool) {
	rtvCPU := uint64(r.rtvPool.cpuAt(rt.rtvIdx))
	var dsvPtr uintptr
	if useDepth && r.depthDSV != 0 {
		dsvPtr = r.dsvPool.cpuAt(r.depthDSV)
	}
	if r.cl4 != 0 {
		rtBeg := d3d12RenderPassBeginningAccess{Type: d3d12RenderPassBegPreserve}
		if clearColor != nil {
			rtBeg.Type = d3d12RenderPassBegClear
			rtBeg.ClearValue = d3d12ClearValue{Format: rt.fmt, Color: *clearColor}
		}
		rtDesc := d3d12RenderPassRenderTargetDesc{
			CPUDesc:         rtvCPU,
			BeginningAccess: rtBeg,
			EndingAccess:    d3d12RenderPassEndingAccess{Type: d3d12RenderPassEndPreserve},
		}
		var dsDesc d3d12RenderPassDepthStencilDesc
		var dsArg uintptr
		if useDepth && dsvPtr != 0 {
			dsBeg := d3d12RenderPassBeginningAccess{Type: d3d12RenderPassBegPreserve}
			if clearDepth {
				dsBeg.Type = d3d12RenderPassBegClear
				dsBeg.ClearValue = d3d12ClearValue{Format: dxgiFormatD32Float, Color: [4]float32{1.0, 0, 0, 0}}
			}
			dsDesc = d3d12RenderPassDepthStencilDesc{
				CPUDesc:                uint64(dsvPtr),
				DepthBeginningAccess:   dsBeg,
				StencilBeginningAccess: d3d12RenderPassBeginningAccess{Type: d3d12RenderPassBegDiscard},
				DepthEndingAccess:      d3d12RenderPassEndingAccess{Type: d3d12RenderPassEndPreserve},
				StencilEndingAccess:    d3d12RenderPassEndingAccess{Type: d3d12RenderPassEndDiscard},
			}
			dsArg = uintptr(unsafe.Pointer(&dsDesc))
		}
		com5(r.cl4, slotCLBeginRenderPass, 1, uintptr(unsafe.Pointer(&rtDesc)), dsArg, 0)
	} else {
		com5(r.cl, slotCLOMSetRenderTargets, 1, uintptr(unsafe.Pointer(&rtvCPU)), 0, dsvPtr)
		if clearColor != nil {
			com5(r.cl, slotCLClearRenderTargetView, uintptr(rtvCPU), uintptr(unsafe.Pointer(&clearColor[0])), 0, 0)
		}
		if useDepth && clearDepth && dsvPtr != 0 {
			comClearDepthStencilView(r.cl, dsvPtr, 1, 1.0, 0, 0, 0)
		}
	}
	r.setViewportAndScissor(0, 0, rt.w, rt.h)
	com2(r.cl, slotCLIASetPrimitiveTopology, d3dPrimTopoTriangleStrip)
	com2(r.cl, slotCLSetGraphicsRootSignature, r.dev.rootSig)
}

func (r *Renderer) endRenderPass() {
	if r.cl4 != 0 {
		com1(r.cl4, slotCLEndRenderPass)
	}
}

func (r *Renderer) setViewportAndScissor(x, y, w, h int) {
	vp := d3d12Viewport{TopLeftX: float32(x), TopLeftY: float32(y), Width: float32(w), Height: float32(h), MaxD: 1.0}
	sc := d3d12Rect{Left: int32(x), Top: int32(y), Right: int32(x + w), Bottom: int32(y + h)}
	com3(r.cl, slotCLRSSetViewports, 1, uintptr(unsafe.Pointer(&vp)))
	com3(r.cl, slotCLRSSetScissorRects, 1, uintptr(unsafe.Pointer(&sc)))
}

func (r *Renderer) ensureMainPass(target *gpuTex, mainOpened *bool, partialDirty bool, sc *scene.GPUScene, clearPSO uintptr, vpW, vpH float32, stats *gpu.FrameStats) {
	if r.mainPassOpen {
		return
	}
	firstOpen := !*mainOpened
	*mainOpened = true
	r.mainPassOpen = true
	r.transitionTex(target, d3d12ResStateRenderTarget, d3d12BarrierLayoutRenderTarget, d3d12BarrierSyncRenderTarget, d3d12BarrierAccessRenderTarget)
	var ccPtr *[4]float32
	if firstOpen && !partialDirty {
		cc := sc.ClearColor
		ccPtr = &cc
	}
	r.beginRenderPass(target, ccPtr, true, firstOpen)
	if firstOpen && partialDirty && clearPSO != 0 {
		r.clearDirtyRects(clearPSO, sc, vpW, vpH, stats)
	}
}

func (r *Renderer) closeMainPass() {
	if !r.mainPassOpen {
		return
	}
	r.endRenderPass()
	r.mainPassOpen = false
}

func (r *Renderer) clearDirtyRects(clearPSO uintptr, sc *scene.GPUScene, _, _ float32, stats *gpu.FrameStats) {
	if len(r.dirtyPxRects) == 0 {
		return
	}
	slot := &r.slots[r.curSlot]
	com2(r.cl, slotCLSetPipelineState, clearPSO)
	fw, fh := float32(r.width), float32(r.height)
	for _, rc := range r.dirtyPxRects {
		if rc.Right <= rc.Left || rc.Bottom <= rc.Top {
			continue
		}
		com3(r.cl, slotCLRSSetScissorRects, 1, uintptr(unsafe.Pointer(&rc)))
		cu := clearUniformsGPU{
			RectDIP: [4]float32{float32(rc.Left), float32(rc.Top), float32(rc.Right - rc.Left), float32(rc.Bottom - rc.Top)},
			Color:   sc.ClearColor,
			VPW:     fw,
			VPH:     fh,
		}
		va := slot.cbv.allocWrite(r.dev.dev, unsafe.Pointer(&cu), unsafe.Sizeof(cu))
		com3(r.cl, slotCLSetGraphicsRootCBV, 0, uintptr(va))
		com5(r.cl, slotCLDrawInstanced, 4, 1, 0, 0)
		stats.Draws++
	}
	full := d3d12Rect{Right: int32(r.width), Bottom: int32(r.height)}
	com3(r.cl, slotCLRSSetScissorRects, 1, uintptr(unsafe.Pointer(&full)))
}

func (r *Renderer) renderScratchBatch(plan *gpu.RDGPlan, start int, sc *scene.GPUScene, useCPU bool, slot *frameSlot, uniPSO uintptr, vpW, vpH, scale float32, sceneFlags uint32, stats *gpu.FrameStats, res gpu.Resources) int {
	end, maxW, maxH := start, 64, 64
	for i, td := range plan.Targets {
		if (i >= len(r.targetPerGroup) || !r.targetPerGroup[i]) && td.ExportID == 0 && (td.TempSlotRect.W > 0 || td.TempSlotRect.H > 0) {
			sr := td.TempSlotRect
			maxW, maxH = max(maxW, int(math.Ceil(sr.X+sr.W))), max(maxH, int(math.Ceil(sr.Y+sr.H)))
		}
	}
	maxW, maxH = (maxW+63)&^63, (maxH+63)&^63
	for ; end < len(plan.Passes); end++ {
		p := &plan.Passes[end]
		if p.Kind != gpu.RDGPassMainRender || p.TargetIdx < 0 || int(p.TargetIdx) >= len(plan.Targets) || (int(p.TargetIdx) < len(r.targetPerGroup) && r.targetPerGroup[p.TargetIdx]) {
			break
		}
	}
	if r.ensureTransientTex(&r.scratchTex, maxW, maxH, r.pixelFmt, d3d12ResFlagAllowRenderTarget) {
		r.scratchCleared = false
	}
	if r.scratchTex.res == 0 {
		return end - 1
	}
	r.transitionTex(&r.scratchTex, d3d12ResStateRenderTarget, d3d12BarrierLayoutRenderTarget, d3d12BarrierSyncRenderTarget, d3d12BarrierAccessRenderTarget)
	var ccPtr *[4]float32
	if !r.scratchCleared {
		var zc [4]float32
		ccPtr = &zc
		r.scratchCleared = true
	}
	r.beginRenderPass(&r.scratchTex, ccPtr, false, false)
	for idx := start; idx < end; idx++ {
		p := &plan.Passes[idx]
		sr := plan.Targets[p.TargetIdx].TempSlotRect
		if sr.W > 0 && sr.H > 0 {
			rc := d3d12Rect{
				Left: max(int32(math.Floor(sr.X)), 0), Top: max(int32(math.Floor(sr.Y)), 0),
				Right: min(int32(math.Ceil(sr.X+sr.W)), int32(r.scratchTex.w)), Bottom: min(int32(math.Ceil(sr.Y+sr.H)), int32(r.scratchTex.h)),
			}
			com3(r.cl, slotCLRSSetScissorRects, 1, uintptr(unsafe.Pointer(&rc)))
		}
		uni := frameUniformsGPU{
			ItemCount: uint32(len(sc.Items)), SpanCount: uint32(len(sc.Spans)), VPW: vpW, VPH: vpH, Scale: scale,
			OriginX: float32(p.CopyROI.X), OriginY: float32(p.CopyROI.Y),
			TargetW: float32(r.scratchTex.w) / scale, TargetH: float32(r.scratchTex.h) / scale,
			DstOffX: float32(sr.X) / scale, DstOffY: float32(sr.Y) / scale,
			BackdropCount: r.backdropCount, SceneFlags: sceneFlags,
		}
		r.encodeSpanRange(&r.scratchTex, nil, sc, useCPU, p, slot, uniPSO, 0, uni, false, stats, res)
	}
	r.endRenderPass()
	r.transitionTex(&r.scratchTex, d3d12ResStateAllShaderRes, d3d12BarrierLayoutShaderResource, d3d12BarrierSyncPixelShading, d3d12BarrierAccessShaderRes)
	return end - 1
}

func (r *Renderer) resolveTargetTex(tgtIdx int32, mainTex *gpuTex, seq uint64) (*gpuTex, geom.RectF) {
	if tgtIdx >= 0 && int(tgtIdx) < len(r.targetROI) {
		if int(tgtIdx) < len(r.targetPerGroup) && r.targetPerGroup[tgtIdx] {
			if rt := r.perGroupTexForTarget(tgtIdx, seq); rt != nil {
				return rt, r.targetROI[tgtIdx]
			}
		}
		if r.scratchTex.res != 0 {
			return &r.scratchTex, r.targetROI[tgtIdx]
		}
	}
	return mainTex, geom.RectF{}
}

func (r *Renderer) encodeScratchGroupComposite(target *gpuTex, mainOpened *bool, partialDirty bool, p *gpu.RDGPass, sc *scene.GPUScene, plan *gpu.RDGPlan, slot *frameSlot, psos *corePSOSet, vpW, vpH, scale float32, seq uint64, stats *gpu.FrameStats) {
	alpha, cf, isMask := float32(1), [4]float32{}, false
	if p.LayerOpIdx >= 0 && int(p.LayerOpIdx) < len(sc.LayerOps) {
		op := sc.LayerOps[p.LayerOpIdx]
		alpha, cf, isMask = min(max(op.Opacity, 0), 1), op.ColorFilter, op.Kind == scene.LayerOpMaskBegin
	}
	if isMask {
		return
	}
	var srcTex *gpuTex
	atlasRect := p.AtlasSlotRect
	scratchW, scratchH := float32(r.scratchTex.w), float32(r.scratchTex.h)
	if bt := r.blurTexForTarget(p.TargetIdx, seq); bt != nil {
		srcTex = bt
		vw, vh := bt.validW, bt.validH
		if vw <= 0 || vh <= 0 {
			vw, vh = bt.w, bt.h
		}
		atlasRect = geom.RectF{W: float64(vw), H: float64(vh)}
		scratchW, scratchH = float32(bt.w), float32(bt.h)
	} else if pgt := r.perGroupTexForTarget(p.TargetIdx, seq); p.UseScissoredPerGroup && pgt != nil {
		srcTex = pgt
		vw, vh := pgt.validW, pgt.validH
		if vw <= 0 || vh <= 0 {
			vw, vh = int(plan.Targets[p.TargetIdx].Width), int(plan.Targets[p.TargetIdx].Height)
		}
		atlasRect = geom.RectF{W: float64(vw), H: float64(vh)}
		scratchW, scratchH = float32(pgt.w), float32(pgt.h)
	} else {
		srcTex = &r.scratchTex
	}
	if srcTex == nil || srcTex.res == 0 {
		return
	}
	r.transitionTex(srcTex, d3d12ResStateAllShaderRes, d3d12BarrierLayoutShaderResource, d3d12BarrierSyncPixelShading, d3d12BarrierAccessShaderRes)

	maskTex, maskRect := r.store.ensureZeroTex(), p.MaskSlotRect
	if p.Mask != scene.MaskNone && p.SecondaryTargetIdx >= 0 {
		if mt := r.perGroupTexForTarget(p.SecondaryTargetIdx, seq); int(p.SecondaryTargetIdx) < len(r.targetPerGroup) && r.targetPerGroup[p.SecondaryTargetIdx] && mt != nil {
			r.transitionTex(mt, d3d12ResStateAllShaderRes, d3d12BarrierLayoutShaderResource, d3d12BarrierSyncPixelShading, d3d12BarrierAccessShaderRes)
			maskTex = *mt
			vw, vh := mt.validW, mt.validH
			if vw <= 0 || vh <= 0 {
				vw, vh = int(plan.Targets[p.SecondaryTargetIdx].Width), int(plan.Targets[p.SecondaryTargetIdx].Height)
			}
			maskRect = geom.RectF{W: float64(vw), H: float64(vh)}
		} else if r.scratchTex.res != 0 {
			r.transitionTex(&r.scratchTex, d3d12ResStateAllShaderRes, d3d12BarrierLayoutShaderResource, d3d12BarrierSyncPixelShading, d3d12BarrierAccessShaderRes)
			maskTex = r.scratchTex
		}
	}

	dstTex, parentROI := r.resolveTargetTex(p.DstTargetIdx, target, seq)
	if dstTex == target {
		r.ensureMainPass(target, mainOpened, partialDirty, sc, psos.clear, vpW, vpH, stats)
	}
	r.closeMainPass()

	dstOffPxX, dstOffPxY := p.CopyROI.X*float64(scale), p.CopyROI.Y*float64(scale)
	dstVPW, dstVPH := vpW, vpH
	dstRectDIP := geom.RectF{X: p.CopyROI.X, Y: p.CopyROI.Y, W: p.CopyROI.W, H: p.CopyROI.H}
	if dstTex != target && p.DstTargetIdx >= 0 {
		dstVPW, dstVPH = float32(dstTex.w)/scale, float32(dstTex.h)/scale
		dstOffPxX, dstOffPxY = (p.CopyROI.X-parentROI.X)*float64(scale), (p.CopyROI.Y-parentROI.Y)*float64(scale)
		if dstTex == &r.scratchTex && int(p.DstTargetIdx) < len(plan.Targets) {
			sr := plan.Targets[p.DstTargetIdx].TempSlotRect
			dstOffPxX, dstOffPxY = dstOffPxX+sr.X, dstOffPxY+sr.Y
		}
		dstRectDIP = geom.RectF{X: dstOffPxX / float64(scale), Y: dstOffPxY / float64(scale), W: p.CopyROI.W, H: p.CopyROI.H}
	}
	roiW := max(int(math.Ceil(p.CopyROI.W*float64(scale))), 1)
	roiH := max(int(math.Ceil(p.CopyROI.H*float64(scale))), 1)
	srcX := max(int(math.Floor(dstOffPxX)), 0)
	srcY := max(int(math.Floor(dstOffPxY)), 0)
	copyW := min(roiW, dstTex.w-srcX)
	copyH := min(roiH, dstTex.h-srcY)
	if copyW <= 0 || copyH <= 0 {
		return
	}
	r.ensureTransientTex(&r.dstCopyTex, max(copyW, 64), max(copyH, 64), r.pixelFmt, d3d12ResFlagNone)
	if r.dstCopyTex.res == 0 {
		return
	}
	r.transitionTex(dstTex, d3d12ResStateCopySource, d3d12BarrierLayoutCopySource, d3d12BarrierSyncCopy, d3d12BarrierAccessCopySource)
	r.transitionTex(&r.dstCopyTex, d3d12ResStateCopyDest, d3d12BarrierLayoutCopyDest, d3d12BarrierSyncCopy, d3d12BarrierAccessCopyDest)
	dstLoc := d3d12TextureCopyLocation{Resource: r.dstCopyTex.res, Type: 0}
	srcLoc := d3d12TextureCopyLocation{Resource: dstTex.res, Type: 0}
	srcBox := d3d12Box{Left: uint32(srcX), Top: uint32(srcY), Front: 0, Right: uint32(srcX + copyW), Bottom: uint32(srcY + copyH), Back: 1}
	com7(r.cl, slotCLCopyTextureRegion, uintptr(unsafe.Pointer(&dstLoc)), 0, 0, 0, uintptr(unsafe.Pointer(&srcLoc)), uintptr(unsafe.Pointer(&srcBox)))
	r.transitionTex(&r.dstCopyTex, d3d12ResStateAllShaderRes, d3d12BarrierLayoutShaderResource, d3d12BarrierSyncPixelShading, d3d12BarrierAccessShaderRes)

	r.transitionTex(dstTex, d3d12ResStateRenderTarget, d3d12BarrierLayoutRenderTarget, d3d12BarrierSyncRenderTarget, d3d12BarrierAccessRenderTarget)
	r.beginRenderPass(dstTex, nil, dstTex == target, false)
	if dstTex == target {
		r.mainPassOpen = true
	}
	rc := d3d12Rect{Left: int32(srcX), Top: int32(srcY), Right: int32(srcX + copyW), Bottom: int32(srcY + copyH)}
	com3(r.cl, slotCLRSSetScissorRects, 1, uintptr(unsafe.Pointer(&rc)))

	gop := groupOpUniformsGPU{
		Rect:        [4]float32{float32(dstRectDIP.X), float32(dstRectDIP.Y), float32(dstRectDIP.W), float32(dstRectDIP.H)},
		AtlasRect:   [4]float32{float32(atlasRect.X), float32(atlasRect.Y), float32(atlasRect.W), float32(atlasRect.H)},
		MaskRect:    [4]float32{float32(maskRect.X), float32(maskRect.Y), float32(maskRect.W), float32(maskRect.H)},
		ColorFilter: cf, VPW: dstVPW, VPH: dstVPH, Alpha: alpha,
		BlendMode: uint32(p.Blend), MaskMode: uint32(p.Mask),
		ScratchW: scratchW, ScratchH: scratchH, EffectPad: float32(p.EffectPad),
	}
	va := slot.cbv.allocWrite(r.dev.dev, unsafe.Pointer(&gop), unsafe.Sizeof(gop))
	com2(r.cl, slotCLSetPipelineState, psos.layerScratch)
	com3(r.cl, slotCLSetGraphicsRootCBV, 0, uintptr(va))
	idxVals := [8]uint32{0, r.lastSlotHeapBase, heapOffVisAllSRV, srcTex.srvIdx, maskTex.srvIdx, r.dstCopyTex.srvIdx, uint32(srcX), uint32(srcY)}
	com5(r.cl, slotCLSetGraphicsRoot32BitConsts, 1, 8, uintptr(unsafe.Pointer(&idxVals[0])), 0)
	com5(r.cl, slotCLDrawInstanced, 4, 1, 0, 0)
	stats.Draws++
	if dstTex != target {
		r.endRenderPass()
		r.transitionTex(dstTex, d3d12ResStateAllShaderRes, d3d12BarrierLayoutShaderResource, d3d12BarrierSyncPixelShading, d3d12BarrierAccessShaderRes)
	} else {
		full := d3d12Rect{Right: int32(dstTex.w), Bottom: int32(dstTex.h)}
		com3(r.cl, slotCLRSSetScissorRects, 1, uintptr(unsafe.Pointer(&full)))
	}
}

func (r *Renderer) encodeExportPass(target *gpuTex, p *gpu.RDGPass, td gpu.RDGTargetDesc, sc *scene.GPUScene, slot *frameSlot, psos *corePSOSet, useCPU bool, vpW, vpH, scale float32, stats *gpu.FrameStats, res gpu.Resources) {
	w, h := int(td.Width), int(td.Height)
	ert := r.exportRTs[td.ExportID]
	if ert == nil || ert.tex.w != w || ert.tex.h != h || ert.tex.res == 0 {
		if ert != nil {
			r.retireTex(ert.tex)
		}
		t := createTex2D(r.dev.dev, r.srvPool, rtvPoolOrNil(r.rtvPool), dxgiFormatB8G8R8A8Unorm, w, h, d3d12ResFlagAllowRenderTarget, d3d12ResStateCommon, d3d12BarrierLayoutCommon, true, d3d12DefaultCompMap4)
		if t.res == 0 {
			return
		}
		ert = &exportRT{tex: t}
		r.exportRTs[td.ExportID] = ert
	}
	if exportOnly := p.LayerOpIdx >= 0 && int(p.LayerOpIdx) < len(sc.LayerOps) && sc.LayerOps[p.LayerOpIdx].ExportOnly; exportOnly && p.SpanCount > 0 {
		bgraPSOs := psos
		if r.pixelFmt != dxgiFormatB8G8R8A8Unorm {
			var err error
			if bgraPSOs, err = r.dev.ensurePSOSet(dxgiFormatB8G8R8A8Unorm); err != nil {
				return
			}
		}
		r.transitionTex(&ert.tex, d3d12ResStateRenderTarget, d3d12BarrierLayoutRenderTarget, d3d12BarrierSyncRenderTarget, d3d12BarrierAccessRenderTarget)
		var zero [4]float32
		r.beginRenderPass(&ert.tex, &zero, false, false)
		uni := frameUniformsGPU{
			ItemCount: uint32(len(sc.Items)), SpanCount: uint32(len(sc.Spans)), VPW: vpW, VPH: vpH, Scale: scale,
			OriginX: float32(p.CopyROI.X), OriginY: float32(p.CopyROI.Y),
			TargetW: float32(ert.tex.w) / scale, TargetH: float32(ert.tex.h) / scale, BackdropCount: r.backdropCount,
		}
		r.encodeSpanRange(&ert.tex, target, sc, useCPU, p, slot, bgraPSOs.unifiedNoDepth, 0, uni, false, stats, res)
		r.endRenderPass()
	} else {
		srcTex := r.stageMainSRV(target)
		r.transitionTex(srcTex, d3d12ResStateAllShaderRes, d3d12BarrierLayoutShaderResource, d3d12BarrierSyncPixelShading, d3d12BarrierAccessShaderRes)
		r.transitionTex(&ert.tex, d3d12ResStateRenderTarget, d3d12BarrierLayoutRenderTarget, d3d12BarrierSyncRenderTarget, d3d12BarrierAccessRenderTarget)
		var zero [4]float32
		r.beginRenderPass(&ert.tex, &zero, false, false)
		gop := groupOpUniformsGPU{
			Rect:      [4]float32{0, 0, float32(ert.tex.w), float32(ert.tex.h)},
			AtlasRect: [4]float32{float32(math.Floor(p.CopyROI.X * float64(r.scale))), float32(math.Floor(p.CopyROI.Y * float64(r.scale))), float32(ert.tex.w), float32(ert.tex.h)},
			VPW:       float32(ert.tex.w), VPH: float32(ert.tex.h), Alpha: 1,
		}
		va := slot.cbv.allocWrite(r.dev.dev, unsafe.Pointer(&gop), unsafe.Sizeof(gop))
		com2(r.cl, slotCLSetPipelineState, psos.blitBGRA8)
		com3(r.cl, slotCLSetGraphicsRootCBV, 0, uintptr(va))
		idxVals := [8]uint32{0, r.lastSlotHeapBase, heapOffVisAllSRV, srcTex.srvIdx}
		com5(r.cl, slotCLSetGraphicsRoot32BitConsts, 1, 8, uintptr(unsafe.Pointer(&idxVals[0])), 0)
		com5(r.cl, slotCLDrawInstanced, 4, 1, 0, 0)
		stats.Draws++
		r.endRenderPass()
	}
	r.transitionTex(&ert.tex, d3d12ResStateCommon, d3d12BarrierLayoutCommon, d3d12BarrierSyncAll, d3d12BarrierAccessCommon)
	ert.signalVal = r.fenceSeq.Add(1)
	r.pendingExportSigVal = ert.signalVal
}

func rtvPoolOrNil(p *descPool) *descPool { return p }

func (r *Renderer) dispatchBlurPass(srcTex, dstTex *gpuTex, slot *frameSlot, ox, oy, srcW, srcH, dstW, dstH int32, radPx float32, roi, layerBounds geom.RectF, progDir [2]float32, progStart float32) {
	r.transitionTex(srcTex, d3d12ResStateAllShaderRes, d3d12BarrierLayoutShaderResource, d3d12BarrierSyncComputeShading, d3d12BarrierAccessShaderRes)
	r.transitionTex(dstTex, d3d12ResStateUnorderedAccess, d3d12BarrierLayoutUnorderedAccess, d3d12BarrierSyncComputeShading, d3d12BarrierAccessUnorderedAcc)
	bp := blurParamsGPU{
		ROIOriginPx:   [2]int32{ox, oy},
		SrcSizePx:     [2]int32{srcW, srcH},
		DstSizePx:     [2]int32{dstW, dstH},
		RadiusPx:      radPx,
		ProgStartFrac: progStart,
		CopyROI:       [4]float32{float32(roi.X), float32(roi.Y), float32(roi.W), float32(roi.H)},
		LayerBounds:   [4]float32{float32(layerBounds.X), float32(layerBounds.Y), float32(layerBounds.W), float32(layerBounds.H)},
		ProgDir:       progDir,
	}
	va := slot.cbv.allocWrite(r.dev.dev, unsafe.Pointer(&bp), unsafe.Sizeof(bp))
	com3(r.cl, slotCLSetComputeRootCBV, 0, uintptr(va))
	idxVals := [8]uint32{0, r.lastSlotHeapBase, heapOffVisAllSRV, srcTex.srvIdx, dstTex.uavIdx}
	com5(r.cl, slotCLSetComputeRoot32BitConsts, 1, 8, uintptr(unsafe.Pointer(&idxVals[0])), 0)
	com4(r.cl, slotCLDispatch, uintptr((uint32(dstW)+15)/16), uintptr((uint32(dstH)+15)/16), 1)
	r.transitionTex(dstTex, d3d12ResStateAllShaderRes, d3d12BarrierLayoutShaderResource, d3d12BarrierSyncComputeShading|d3d12BarrierSyncPixelShading, d3d12BarrierAccessShaderRes)
}

func (r *Renderer) encodeROIBlur(mainSRV *gpuTex, sc *scene.GPUScene, plan *gpu.RDGPlan, slot *frameSlot, td gpu.RDGTargetDesc, p *gpu.RDGPass, scale float32, seq uint64) {
	roi := p.CopyROI
	if roi.W <= 0 || roi.H <= 0 {
		roi = td.TempSlotRect
	}
	layerBounds := p.LayerBounds
	if layerBounds.W <= 0 || layerBounds.H <= 0 {
		layerBounds = roi
	}
	srcTex := mainSRV
	ox, oy := int32(math.Floor(roi.X*float64(scale))), int32(math.Floor(roi.Y*float64(scale)))
	srcW, srcH := max(int32(td.Width), 1), max(int32(td.Height), 1)
	isPopBlur := false
	if p.SecondaryTargetIdx >= 0 && int(p.SecondaryTargetIdx) < len(plan.Targets) {
		if b2 := r.blurTexForTarget(p.SecondaryTargetIdx, seq); b2 != nil {
			srcTex, ox, oy = b2, 0, 0
			if b2.validW > 0 && b2.validH > 0 {
				srcW, srcH = int32(b2.validW), int32(b2.validH)
			}
		} else if pgt := r.perGroupTexForTarget(p.SecondaryTargetIdx, seq); pgt != nil {
			srcTex, ox, oy = pgt, 0, 0
		} else if r.scratchTex.res != 0 {
			sr := plan.Targets[p.SecondaryTargetIdx].TempSlotRect
			srcTex, ox, oy = &r.scratchTex, int32(math.Floor(sr.X)), int32(math.Floor(sr.Y))
		}
		if p.LayerOpIdx >= 0 && int(p.LayerOpIdx) < len(sc.LayerOps) && sc.LayerOps[p.LayerOpIdx].Kind != scene.LayerOpBackdrop {
			isPopBlur = true
		}
	}
	if srcTex == nil || srcTex.res == 0 {
		return
	}
	radPx, ds := p.BlurRadius*scale, int32(1)
	for radPx > 4.5*float32(ds) && ds < 8 {
		ds *= 2
	}
	tgtW, tgtH := max(int32(td.Width), 1), max(int32(td.Height), 1)
	dstW, dstH := max((tgtW+ds-1)/ds, 1), max((tgtH+ds-1)/ds, 1)
	bt := r.allocBlurTex(p.TargetIdx, int(dstW), int(dstH), seq)
	if bt == nil || bt.res == 0 {
		return
	}
	r.dispatchBlurPass(srcTex, bt, slot, ox, oy, srcW, srcH, dstW, dstH, radPx, roi, layerBounds, p.ProgDir, p.ProgStartFrac)
	for rem := radPx / float32(ds); rem > 4.5; {
		halfR := min(rem, 9.0) * 0.5
		rem -= 9.0
		r.ensureTransientTex(&r.blurPingTex, int(dstW), int(dstH), dxgiFormatR8G8B8A8Unorm, d3d12ResFlagAllowUnorderedAccess)
		if r.blurPingTex.res == 0 {
			break
		}
		r.dispatchBlurPass(bt, &r.blurPingTex, slot, 0, 0, dstW, dstH, dstW, dstH, halfR, roi, layerBounds, p.ProgDir, p.ProgStartFrac)
		r.dispatchBlurPass(&r.blurPingTex, bt, slot, 0, 0, dstW, dstH, dstW, dstH, halfR, roi, layerBounds, p.ProgDir, p.ProgStartFrac)
	}

	if !isPopBlur && r.backdropCount < 7 && r.nextTexIdx < maxBoundTextures {
		r.backdropCount++
		idx := r.nextTexIdx
		r.nextTexIdx++
		r.boundTexs[idx] = bt.srvIdx
		r.texTableHost[24+idx] = bt.srvIdx
		if slot.texTable.ptr != nil {
			unsafe.Slice((*uint32)(slot.texTable.ptr), maxTexTableSlots)[24+idx] = bt.srvIdx
		}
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

func (r *Renderer) encodeComputeCull(slot *frameSlot, nItems, nSpans, dirtyCount uint32, vpW, vpH, scale float32, sceneFlags uint32) {
	nChunks := uint32(len(r.chunksHost))
	uni := frameUniformsGPU{ItemCount: nItems, SpanCount: nSpans, VPW: vpW, VPH: vpH, Scale: scale, DirtyRectCount: dirtyCount, ChunkCount: nChunks, SceneFlags: sceneFlags}
	va := slot.cbv.allocWrite(r.dev.dev, unsafe.Pointer(&uni), unsafe.Sizeof(uni))
	com2(r.cl, slotCLSetComputeRootSignature, r.dev.rootSig)
	com3(r.cl, slotCLSetComputeRootCBV, 0, uintptr(va))
	idxVals := [8]uint32{0, r.lastSlotHeapBase, heapOffVisAllSRV}
	com5(r.cl, slotCLSetComputeRoot32BitConsts, 1, 8, uintptr(unsafe.Pointer(&idxVals[0])), 0)
	gx := uintptr(max(nChunks, 1))
	r.transitionBuf(&slot.cullCounts, d3d12ResStateUnorderedAccess)
	com2(r.cl, slotCLSetPipelineState, r.dev.psoCull)
	com4(r.cl, slotCLDispatch, gx, 1, 1)
	r.transitionBuf(&slot.cullCounts, d3d12ResStateAllShaderRes)

	r.transitionBuf(&slot.cullOffsets, d3d12ResStateUnorderedAccess)
	r.transitionBuf(&slot.indArgs, d3d12ResStateUnorderedAccess)
	com2(r.cl, slotCLSetPipelineState, r.dev.psoCullSpans)
	com4(r.cl, slotCLDispatch, 1, 1, 1)
	r.transitionBuf(&slot.cullOffsets, d3d12ResStateAllShaderRes)
	r.transitionBuf(&slot.indArgs, 0x200) // D3D12_RESOURCE_STATE_INDIRECT_ARGUMENT

	r.transitionBuf(&slot.visAllIds, d3d12ResStateUnorderedAccess)
	r.transitionBuf(&slot.visOpqIds, d3d12ResStateUnorderedAccess)
	com2(r.cl, slotCLSetPipelineState, r.dev.psoCullScatter)
	com4(r.cl, slotCLDispatch, gx, 1, 1)
	r.transitionBuf(&slot.visAllIds, d3d12ResStateAllShaderRes)
	r.transitionBuf(&slot.visOpqIds, d3d12ResStateAllShaderRes)
}

func (r *Renderer) encodeSpanRange(targetTex, mainTarget *gpuTex, sc *scene.GPUScene, useCPU bool, p *gpu.RDGPass, slot *frameSlot, uniPSO, ezPSO uintptr, uni frameUniformsGPU, partialDirty bool, stats *gpu.FrameStats, res gpu.Resources) {
	va := slot.cbv.allocWrite(r.dev.dev, unsafe.Pointer(&uni), unsafe.Sizeof(uni))
	com3(r.cl, slotCLSetGraphicsRootCBV, 0, uintptr(va))

	startSpan, endSpan := int(p.SpanStart), int(p.SpanStart+p.SpanCount)
	if endSpan == startSpan && len(sc.Spans) == 0 && len(sc.Items) > 0 {
		endSpan = 1
	}
	const cmdStride = unsafe.Sizeof(indirectCmdArgsGPU{})
	drawOne := func(activeScissor *d3d12Rect) {
		if ezPSO != 0 {
			com2(r.cl, slotCLSetPipelineState, ezPSO)
			idxVals := [8]uint32{0, r.lastSlotHeapBase, heapOffVisOpqSRV}
			com5(r.cl, slotCLSetGraphicsRoot32BitConsts, 1, 8, uintptr(unsafe.Pointer(&idxVals[0])), 0)
			for s := endSpan - 1; s >= startSpan; s-- {
				if s < len(sc.Spans) && !sc.Spans[s].DepthBiasPassA {
					continue
				}
				if useCPU {
					if s >= len(r.drawList.Spans) || r.drawList.Spans[s].OpaqueCount == 0 {
						continue
					}
					com4(r.cl, slotCLSetGraphicsRoot32BitConst, 1, uintptr(r.drawList.Spans[s].OpaqueStart), 0)
					com5(r.cl, slotCLDrawInstanced, 4, uintptr(r.drawList.Spans[s].OpaqueCount), 0, 0)
				} else {
					argOff := uintptr(uint64(s*2+1) * uint64(cmdStride))
					com7(r.cl, slotCLExecuteIndirect, r.dev.cmdSig, 1, slot.indArgs.res, argOff, 0, 0)
				}
				stats.Draws++
			}
		}

		com2(r.cl, slotCLSetPipelineState, uniPSO)
		idxVals := [8]uint32{0, r.lastSlotHeapBase, heapOffVisAllSRV}
		com5(r.cl, slotCLSetGraphicsRoot32BitConsts, 1, 8, uintptr(unsafe.Pointer(&idxVals[0])), 0)
		for s := startSpan; s < endSpan; s++ {
			var cnt, base uint32
			if useCPU {
				if len(sc.Spans) == 0 {
					cnt = uint32(len(r.drawList.DrawIndices))
				} else if s < len(r.drawList.Spans) {
					cnt, base = r.drawList.Spans[s].DrawCount, r.drawList.Spans[s].DrawStart
				}
				if cnt == 0 {
					continue
				}
			}
			if !useCPU || !r.hasCustomItems || res.Materials == nil {
				if useCPU {
					com4(r.cl, slotCLSetGraphicsRoot32BitConst, 1, uintptr(base), 0)
					com5(r.cl, slotCLDrawInstanced, 4, uintptr(cnt), 0, 0)
				} else {
					argOff := uintptr(uint64(s*2) * uint64(cmdStride))
					com7(r.cl, slotCLExecuteIndirect, r.dev.cmdSig, 1, slot.indArgs.res, argOff, 0, 0)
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
					com4(r.cl, slotCLSetGraphicsRoot32BitConst, 1, uintptr(batchStart), 0)
					com5(r.cl, slotCLDrawInstanced, 4, uintptr(idx-batchStart), 0, 0)
					stats.Draws++
				}
				r.drawCustomItem(targetTex, mainTarget, activeScissor, sc, uint32(idx), itemIdx, slot, ezPSO != 0, va, stats, res)
				com2(r.cl, slotCLSetPipelineState, uniPSO)
				com3(r.cl, slotCLSetGraphicsRootCBV, 0, uintptr(va))
				com5(r.cl, slotCLSetGraphicsRoot32BitConsts, 1, 8, uintptr(unsafe.Pointer(&idxVals[0])), 0)
				batchStart = idx + 1
			}
			if end > batchStart {
				com4(r.cl, slotCLSetGraphicsRoot32BitConst, 1, uintptr(batchStart), 0)
				com5(r.cl, slotCLDrawInstanced, 4, uintptr(end-batchStart), 0, 0)
				stats.Draws++
			}
		}
	}
	if partialDirty && mainTarget != nil && targetTex == mainTarget && len(r.dirtyPxRects) > 0 {
		for i := range r.dirtyPxRects {
			rc := r.dirtyPxRects[i]
			com3(r.cl, slotCLRSSetScissorRects, 1, uintptr(unsafe.Pointer(&rc)))
			drawOne(&rc)
		}
		full := d3d12Rect{Right: int32(r.width), Bottom: int32(r.height)}
		com3(r.cl, slotCLRSSetScissorRects, 1, uintptr(unsafe.Pointer(&full)))
		return
	}
	drawOne(nil)
}

func (r *Renderer) findBackdropForItem(sc *scene.GPUScene, it scene.Item) uint32 {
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

func (r *Renderer) captureCustomBackdrop(targetTex, mainTarget *gpuTex, activeScissor *d3d12Rect, sc *scene.GPUScene, it scene.Item, slot *frameSlot, useDepth bool, cbVA uint64) uint32 {
	if targetTex == nil || targetTex.res == 0 {
		return 0
	}
	scale := max(r.scale, 1)
	bx, by := 0, 0
	bw, bh := max(int(math.Ceil(float64(it.Geom[2]*scale))), 1), max(int(math.Ceil(float64(it.Geom[3]*scale))), 1)
	xfIdx, _ := scene.UnpackXFFlags(it.XFFlags)
	if int(xfIdx) < len(sc.Transforms) {
		if sr, ok := scene.ProjectRectH(sc.Transforms[xfIdx], geom.RectF{X: float64(it.Geom[0]), Y: float64(it.Geom[1]), W: float64(it.Geom[2]), H: float64(it.Geom[3])}); ok && sr.W > 0 && sr.H > 0 {
			bx = max(int(math.Floor(sr.X*float64(scale))), 0)
			by = max(int(math.Floor(sr.Y*float64(scale))), 0)
			bw = max(int(math.Ceil(sr.W*float64(scale))), 1)
			bh = max(int(math.Ceil(sr.H*float64(scale))), 1)
		}
	}
	cw, ch := min(bw, targetTex.w-bx), min(bh, targetTex.h-by)
	if cw <= 0 || ch <= 0 {
		return 0
	}
	r.endRenderPass()
	r.ensureTransientTex(&r.customBackTex, cw, ch, r.pixelFmt, d3d12ResFlagNone)
	if r.customBackTex.res == 0 {
		r.beginRenderPass(targetTex, nil, useDepth && targetTex == mainTarget, false)
		return 0
	}
	r.transitionTex(targetTex, d3d12ResStateCopySource, d3d12BarrierLayoutCopySource, d3d12BarrierSyncCopy, d3d12BarrierAccessCopySource)
	r.transitionTex(&r.customBackTex, d3d12ResStateCopyDest, d3d12BarrierLayoutCopyDest, d3d12BarrierSyncCopy, d3d12BarrierAccessCopyDest)
	dstLoc := d3d12TextureCopyLocation{Resource: r.customBackTex.res, Type: 0}
	srcLoc := d3d12TextureCopyLocation{Resource: targetTex.res, Type: 0}
	srcBox := d3d12Box{Left: uint32(bx), Top: uint32(by), Right: uint32(bx + cw), Bottom: uint32(by + ch), Back: 1}
	com7(r.cl, slotCLCopyTextureRegion, uintptr(unsafe.Pointer(&dstLoc)), 0, 0, 0, uintptr(unsafe.Pointer(&srcLoc)), uintptr(unsafe.Pointer(&srcBox)))
	r.transitionTex(&r.customBackTex, d3d12ResStateAllShaderRes, d3d12BarrierLayoutShaderResource, d3d12BarrierSyncPixelShading, d3d12BarrierAccessShaderRes)
	r.transitionTex(targetTex, d3d12ResStateRenderTarget, d3d12BarrierLayoutRenderTarget, d3d12BarrierSyncRenderTarget, d3d12BarrierAccessRenderTarget)
	r.beginRenderPass(targetTex, nil, useDepth && targetTex == mainTarget, false)
	com3(r.cl, slotCLSetGraphicsRootCBV, 0, uintptr(cbVA))
	if activeScissor != nil {
		com3(r.cl, slotCLRSSetScissorRects, 1, uintptr(unsafe.Pointer(activeScissor)))
	}
	return r.customBackTex.srvIdx
}

func (r *Renderer) drawCustomItem(targetTex, mainTarget *gpuTex, activeScissor *d3d12Rect, sc *scene.GPUScene, drawListIdx, itemIdx uint32, slot *frameSlot, useDepth bool, cbVA uint64, stats *gpu.FrameStats, res gpu.Resources) {
	if int(itemIdx) >= len(sc.Items) {
		return
	}
	it := sc.Items[itemIdx]
	matID, bindID := scene.ResolveCustomItem(sc, itemIdx)
	entry, ok := res.Materials.Get(matID)
	if matID == 0 || !ok {
		return
	}
	pso, err := r.dev.customPipeline(entry, r.pixelFmt, useDepth, r.retirePipeline)
	if err != nil || pso == 0 {
		return
	}
	var cb scene.CustomTexBinding
	if int(bindID) > 0 && int(bindID) < len(sc.CustomBindings) {
		cb = sc.CustomBindings[bindID]
	}
	readsBackdrop := entry.Desc.ReadsBackdrop || cb.Flags&scene.CustomBindBackdrop != 0
	var backSRV uint32
	if readsBackdrop {
		if backSRV = r.findBackdropForItem(sc, it); backSRV == 0 {
			backSRV = r.captureCustomBackdrop(targetTex, mainTarget, activeScissor, sc, it, slot, useDepth, cbVA)
		}
	}
	zeroTex := r.store.ensureZeroTex()
	com2(r.cl, slotCLSetPipelineState, pso)
	com3(r.cl, slotCLSetGraphicsRootCBV, 0, uintptr(cbVA))
	tblBase := r.srvPool.allocDyn(4)
	for t := range 4 {
		src, pf := zeroTex.res, zeroTex.fmt
		var explicitSRV uint32
		if t == 0 && readsBackdrop && backSRV != 0 {
			explicitSRV = backSRV
		} else if cb.Tex[t] != 0 && res.Textures != nil {
			if ext, ok := r.store.ensureExternal(res.Textures, cb.Tex[t], r.frameSeq.Load()); ok && ext.tex.res != 0 {
				src, pf = ext.tex.res, ext.tex.fmt
			}
		}
		if explicitSRV != 0 {
			com5(r.dev.dev, slotDevCopyDescriptorsSimple, 1, r.srvPool.cpuAt(tblBase+uint32(t)), r.srvPool.cpuAt(explicitSRV), d3d12DescHeapTypeCBVSRVUAV)
		} else {
			createTexSRV(r.dev.dev, src, pf, 0, d3d12DefaultCompMap4, r.srvPool.cpuAt(tblBase+uint32(t)))
		}
	}
	com3(r.cl, slotCLSetGraphicsRootDescTable, 2, uintptr(r.srvPool.gpuAt(tblBase)))
	idxVals := [8]uint32{drawListIdx, r.lastSlotHeapBase, heapOffVisAllSRV}
	com5(r.cl, slotCLSetGraphicsRoot32BitConsts, 1, 8, uintptr(unsafe.Pointer(&idxVals[0])), 0)
	com5(r.cl, slotCLDrawInstanced, 4, 1, 0, 0)
	stats.CustomDraws++
}

func (r *Renderer) resolveSceneTextures(sc *scene.GPUScene, res gpu.Resources, seq uint64, slot *frameSlot) {
	if slot.texSlotMap.ptr == nil || (res.Images == nil && res.Textures == nil) {
		return
	}
	if sc.SnapGen != 0 && sc.SceneFlags&(scene.SceneFlagHasImages|scene.SceneFlagHasCustom) == 0 {
		return
	}
	retireVal := r.fenceSeq.Load() + 1
	slotMap := unsafe.Slice((*uint16)(slot.texSlotMap.ptr), 65536)
	for i := range sc.Items {
		kind, pidRaw, _ := scene.UnpackItemKind(sc.Items[i].Kind)
		if kind == scene.KindCustom {
			r.hasCustomItems = true
			_, bindID := scene.ResolveCustomItem(sc, uint32(i))
			if int(bindID) > 0 && int(bindID) < len(sc.CustomBindings) && res.Textures != nil {
				for _, tid := range sc.CustomBindings[bindID].Tex {
					if tid != 0 {
						if ext, ok := r.store.ensureExternal(res.Textures, tid, seq); ok {
							r.addWaitFence(ext.syncFence, ext.syncVal)
							res.Textures.RetireOnFence(tid, retireVal)
						}
					}
				}
			}
			continue
		}
		_, flags := scene.UnpackXFFlags(sc.Items[i].XFFlags)
		pid, isExt := uint16(pidRaw), flags&scene.FlagExternalTex != 0
		if kind != scene.KindImage || pid == 0 || r.nextMetaIdx >= 64 || r.nextTexIdx >= maxBoundTextures {
			continue
		}
		if packed := slotMap[pid]; (!isExt && packed&0xFF != 0) || (isExt && packed>>8 != 0) {
			continue
		}
		var tex, texUV, texV gpuTex
		var tf uint32
		if !isExt {
			tex = r.store.ensureImage(res.Images, pid, seq)
			tf = uint32(bool2Int(tex.fmt == dxgiFormatR8Unorm)) << 1
		} else if ext, ok := r.store.ensureExternal(res.Textures, pid, seq); ok {
			tex, texUV, texV = ext.tex, ext.texUV, ext.texV
			r.addWaitFence(ext.syncFence, ext.syncVal)
			res.Textures.RetireOnFence(pid, retireVal)
			csFlags := [3]uint32{0, 1 << 3, 1 << 4}[min(int(ext.cs), 2)] | uint32(bool2Int(ext.rng == gpu.YCbCrRangeFull))<<5
			if ext.fmt == gpu.TexFormatI420 && texUV.res != 0 && texV.res != 0 {
				tf = (1 << 6) | csFlags
			} else if ext.fmt == gpu.TexFormatNV12 && texUV.res != 0 {
				tf = (1 << 2) | csFlags
			}
		}
		needSlots := 1 + bool2Int(texUV.res != 0) + bool2Int(texV.res != 0)
		if tex.res == 0 || r.nextTexIdx+needSlots > maxBoundTextures {
			continue
		}
		tIdx, mIdx, uvIdx, vIdx := r.nextTexIdx, r.nextMetaIdx, uint32(0), uint32(0)
		r.nextTexIdx, r.nextMetaIdx, r.boundTexs[tIdx] = tIdx+1, mIdx+1, tex.srvIdx
		if texUV.res != 0 {
			uvIdx, r.boundTexs[r.nextTexIdx] = uint32(r.nextTexIdx), texUV.srvIdx
			r.nextTexIdx++
		}
		if texV.res != 0 {
			vIdx, r.boundTexs[r.nextTexIdx] = uint32(r.nextTexIdx), texV.srvIdx
			r.nextTexIdx++
		}
		r.texMetasHost[mIdx] = texMetaGPU{TexIdx: uint32(tIdx), UVTexIdx: uvIdx, Flags: tf, VTexIdx: vIdx}
		if packed := slotMap[pid]; packed == 0 {
			slot.texSlotClear = append(slot.texSlotClear, pid)
			slotMap[pid] = [2]uint16{uint16(mIdx), uint16(mIdx) << 8}[bool2Int(isExt)]
		} else {
			slotMap[pid] = [2]uint16{(packed & 0xFF00) | uint16(mIdx), (packed & 0x00FF) | (uint16(mIdx) << 8)}[bool2Int(isExt)]
		}
	}
	if slot.texMetas.ptr != nil {
		copy(unsafe.Slice((*texMetaGPU)(slot.texMetas.ptr), 64), r.texMetasHost[:])
	}
}

func (r *Renderer) prepareAtlasBindings(slot *frameSlot, whiteTex, zeroTex gpuTex) {
	wIdx, zIdx := whiteTex.srvIdx, zeroTex.srvIdx
	for i := range maxTrackedAtlasPages {
		r.texTableHost[i], r.texTableHost[8+i], r.texTableHost[16+i] = wIdx, zIdx, wIdx
		if mt := r.store.atlasSRV(scene.AtlasMask, uint16(i)); mt != 0 {
			r.texTableHost[i] = mt
		}
		if ct := r.store.atlasSRV(scene.AtlasColor, uint16(i)); ct != 0 {
			r.texTableHost[8+i] = ct
		}
		if st := r.store.atlasSRV(scene.AtlasShape, uint16(i)); st != 0 {
			r.texTableHost[16+i] = st
		}
	}
	for i := range r.boundTexs {
		r.texTableHost[24+i] = zIdx
		if r.boundTexs[i] != 0 {
			r.texTableHost[24+i] = r.boundTexs[i]
		}
	}
	if slot.texTable.ptr != nil {
		copy(unsafe.Slice((*uint32)(slot.texTable.ptr), maxTexTableSlots), r.texTableHost[:])
	}
}

func (r *Renderer) uploadScenePools(sc *scene.GPUScene, dirtyRects []geom.RectF, slot *frameSlot, seq uint64, stats *gpu.FrameStats) {
	d := r.dev.dev
	r.dirtyHost = r.dirtyHost[:0]
	for _, dr := range dirtyRects {
		r.dirtyHost = append(r.dirtyHost, [4]float32{float32(dr.X), float32(dr.Y), float32(dr.W), float32(dr.H)})
	}
	pr := r.patchRing[r.curSlot][:0]
	for i := range sc.Patches {
		pr = append(pr, sc.Patches[i].Slot)
	}
	r.patchRing[r.curSlot], r.patchSeq[r.curSlot] = pr, seq
	r.dirtyItemRing[r.curSlot] = append(r.dirtyItemRing[r.curSlot][:0], sc.DirtyItemRanges...)
	r.dirtyGlyphRing[r.curSlot] = append(r.dirtyGlyphRing[r.curSlot][:0], sc.DirtyGlyphRanges...)
	r.slotStoreVer[r.curSlot] = sc.StoreVersion
	r.slotFullDirty[r.curSlot] = sc.FullPoolDirty
	if sc.SnapGen != 0 && sc.SnapGen != r.lastSnapGen {
		r.lastSnapGen = sc.SnapGen
		r.snapEpoch++
	}
	counts := [7]int{len(sc.Items), len(sc.Bounds), len(sc.Glyphs), len(sc.GlyphMetrics), len(sc.CurveShapes) + len(sc.CurveSegs) + len(sc.CurveBands) + len(sc.CurveIndices), len(sc.Brushes), len(sc.GradStops)}
	sizesMatch := slot.items.capBytes >= uint64(len(sc.Items))*64 &&
		slot.bounds.capBytes >= uint64(len(sc.Bounds))*32 &&
		slot.glyphInsts.capBytes >= uint64(len(sc.Glyphs))*8 &&
		slot.uploadedCounts[3] <= len(sc.GlyphMetrics) &&
		slot.uploadedCounts[4] == counts[4] &&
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
		slot.uploadedStoreVer != 0 &&
		sc.StoreVersion >= slot.uploadedStoreVer &&
		sc.StoreVersion-slot.uploadedStoreVer <= maxInFlight &&
		seq > slot.uploadedFrameSeq &&
		seq-slot.uploadedFrameSeq <= maxInFlight &&
		sizesMatch
	sameSnap := !storeSynced &&
		sc.StoreVersion == 0 &&
		sc.SnapGen != 0 &&
		slot.uploadedEpoch == r.snapEpoch &&
		seq > slot.uploadedFrameSeq &&
		seq-slot.uploadedFrameSeq <= maxInFlight &&
		slot.uploadedCounts == counts &&
		sizesMatch

	var uploaded uint64
	if storeSynced {
		slot.items.patchedIdxs, slot.bounds.patchedIdxs = slot.items.patchedIdxs[:0], slot.bounds.patchedIdxs[:0]
		for k := range maxInFlight {
			if r.slotStoreVer[k] > slot.uploadedStoreVer {
				uploaded += uploadSliceRanges(d, &slot.items, 64, sc.Items, r.dirtyItemRing[k])
				uploaded += uploadSliceRanges(d, &slot.bounds, 32, sc.Bounds, r.dirtyItemRing[k])
				uploaded += uploadSliceRanges(d, &slot.glyphInsts, 8, sc.Glyphs, r.dirtyGlyphRing[k])
			}
			if r.patchSeq[k] > slot.uploadedFrameSeq {
				uploaded += patchSlice(&slot.items, sc.Items, r.patchRing[k]) + patchSlice(&slot.bounds, sc.Bounds, r.patchRing[k])
			}
		}
		if sc.StoreVersion > slot.uploadedStoreVer {
			if len(sc.Brushes) > 0 {
				uploaded += uploadSlice(d, &slot.brushes, 64, sc.Brushes)
			}
			if len(sc.GradStops) > 0 {
				uploaded += uploadSlice(d, &slot.gradStops, 32, sc.GradStops)
			}
		}
		if len(sc.GlyphMetrics) > slot.uploadedCounts[3] {
			start := uint32(slot.uploadedCounts[3])
			cnt := uint32(len(sc.GlyphMetrics) - slot.uploadedCounts[3])
			uploaded += uploadSliceRanges(d, &slot.glyphMetrics, 32, sc.GlyphMetrics, []scene.PoolRange{{Start: start, Count: cnt}})
		}
		slot.uploadedStoreVer, slot.uploadedFrameSeq, slot.uploadedCounts = sc.StoreVersion, seq, counts
		slot.uploadedCurveVer, slot.uploadedMetricVer, slot.uploadedBrushVer = sc.CurveVersion, sc.MetricVersion, sc.BrushVersion
	} else if sameSnap {
		slot.items.patchedIdxs, slot.bounds.patchedIdxs = slot.items.patchedIdxs[:0], slot.bounds.patchedIdxs[:0]
		for k := range maxInFlight {
			if r.patchSeq[k] > slot.uploadedFrameSeq {
				uploaded += patchSlice(&slot.items, sc.Items, r.patchRing[k]) + patchSlice(&slot.bounds, sc.Bounds, r.patchRing[k])
			}
		}
		slot.uploadedFrameSeq = seq
	} else {
		uploaded += uploadSlice(d, &slot.items, 64, sc.Items) + uploadSlice(d, &slot.bounds, 32, sc.Bounds) +
			uploadSlice(d, &slot.glyphInsts, 8, sc.Glyphs) + uploadSlice(d, &slot.glyphMetrics, 32, sc.GlyphMetrics) +
			uploadSlice(d, &slot.curveShapes, 32, sc.CurveShapes) + uploadSlice(d, &slot.curveSegs, 32, sc.CurveSegs) +
			uploadSlice(d, &slot.curveBands, 8, sc.CurveBands) + uploadSlice(d, &slot.curveIndices, 4, sc.CurveIndices) +
			uploadSlice(d, &slot.brushes, 64, sc.Brushes) + uploadSlice(d, &slot.gradStops, 32, sc.GradStops)
		if sc.SnapGen != 0 || sc.StoreVersion != 0 {
			slot.uploadedEpoch, slot.uploadedFrameSeq, slot.uploadedCounts = r.snapEpoch, seq, counts
			slot.uploadedStoreVer, slot.uploadedCurveVer, slot.uploadedMetricVer, slot.uploadedBrushVer = sc.StoreVersion, sc.CurveVersion, sc.MetricVersion, sc.BrushVersion
		} else {
			slot.uploadedEpoch, slot.uploadedStoreVer, slot.uploadedCurveVer, slot.uploadedMetricVer, slot.uploadedBrushVer = 0, 0, 0, 0, 0
		}
	}
	// Transforms / Clips / Params: epoch dirty-range contract (gfx/scene/gpuscene.go).
	// PatchRec is never uploaded: patched Items/Bounds slots were copied above.
	r.poolSync.Record(sc)
	uploaded += uploadPool(r, d, slot, &slot.xforms, sc, gpu.PoolSyncTransforms, 112, sc.Transforms) +
		uploadPool(r, d, slot, &slot.clips, sc, gpu.PoolSyncClips, 48, sc.Clips) +
		uploadPool(r, d, slot, &slot.params, sc, gpu.PoolSyncParams, 32, sc.Params)
	r.poolSync.Commit(&slot.pools, sc)
	uploaded += uploadSlice(d, &slot.dirtyRects, 16, r.dirtyHost)
	stats.UploadedBytes += uploaded
}

// uploadPool uploads one epoch-tracked pool into slot buffer b: only the union of
// the dirty ranges this slot missed, or the whole pool when PoolSync requires it.
func uploadPool[T any](r *Renderer, d uintptr, slot *frameSlot, b *gpuBuf, sc *scene.GPUScene, k gpu.PoolSyncKind, stride uint32, s []T) uint64 {
	var z T
	bufReset := b.res == 0 || b.ptr == nil || b.capBytes < uint64(len(s))*uint64(unsafe.Sizeof(z))
	if full, rgs := r.poolSync.Plan(&slot.pools, sc, k, bufReset); !full {
		return uploadSliceRanges(d, b, stride, s, rgs)
	}
	return uploadSlice(d, b, stride, s)
}

func (r *Renderer) prepareSpansAndCull(sc *scene.GPUScene, dirtyRects []geom.RectF, useCPU bool, slot *frameSlot, nItems, nSpans uint32, vpW, vpH float32, stats *gpu.FrameStats) {
	r.chunksHost, r.spansHost = r.chunksHost[:0], r.spansHost[:0]
	if nSpans == 0 {
		for f := uint32(0); f < nItems; f += 64 {
			r.chunksHost = append(r.chunksHost, spanChunkGPU{FirstItem: f, ItemCount: min(64, nItems-f)})
		}
	} else {
		for i, sp := range sc.Spans {
			c0 := uint32(len(r.chunksHost))
			for off := uint32(0); off < sp.ItemCount; off += 64 {
				r.chunksHost = append(r.chunksHost, spanChunkGPU{FirstItem: sp.FirstItem + off, ItemCount: min(64, sp.ItemCount-off), SpanIdx: uint32(i)})
			}
			r.spansHost = append(r.spansHost, spanDescGPU{FirstItem: sp.FirstItem, ItemCount: sp.ItemCount, ChunkStart: c0, Count: uint32(len(r.chunksHost)) - c0})
		}
	}
	d := r.dev.dev
	uploadSlice(d, &slot.spans, 16, r.spansHost)
	uploadSlice(d, &slot.chunks, 16, r.chunksHost)
	if useCPU {
		r.cpuCull.Build(sc, dirtyRects, geom.RectF{W: float64(vpW), H: float64(vpH)}, &r.drawList)
		uploadSlice(d, &slot.visAllIds, 4, r.drawList.DrawIndices)
		uploadSlice(d, &slot.visOpqIds, 4, r.drawList.OpaqueIndices)
		stats.Instances = uint32(len(r.drawList.DrawIndices))
		return
	}
	nChunks := max(uint32(len(r.chunksHost)), 1)
	var spanSum uint64
	for i := range r.spansHost {
		spanSum += uint64(r.spansHost[i].ItemCount)
	}
	visAllCap := max(uint64(len(sc.Items)+len(sc.Glyphs)), spanSum+uint64(len(sc.Glyphs)))
	visOpqCap := max(uint64(nItems), spanSum)
	indStride := uint32(unsafe.Sizeof(indirectCmdArgsGPU{}))
	indBytes := max(uint64(max(nSpans, 1))*2*uint64(indStride), 256)
	slot.cullCounts.ensure(d, uint64(nChunks)*8, 4)
	slot.cullOffsets.ensure(d, uint64(nChunks)*8, 4)
	slot.visAllIds.ensure(d, max(visAllCap*4, 256), 4)
	slot.visOpqIds.ensure(d, max(visOpqCap*4, 256), 4)
	slot.indArgs.ensure(d, indBytes, indStride)
	stats.Instances = nItems
}

func (r *Renderer) blurTexForTarget(tgtIdx int32, seq uint64) *gpuTex {
	if tgtIdx < 0 || int(tgtIdx) >= len(r.blurTargetSlot) {
		return nil
	}
	slot := r.blurTargetSlot[tgtIdx]
	if slot < 0 || int(slot) >= len(r.blurPool) {
		return nil
	}
	bt := r.blurPool[slot]
	if bt == nil || bt.res == 0 || bt.frameSeq != seq {
		return nil
	}
	return bt
}

func (r *Renderer) perGroupTexForTarget(tgtIdx int32, seq uint64) *gpuTex {
	if tgtIdx < 0 || int(tgtIdx) >= len(r.perGroupSlot) {
		return nil
	}
	slot := r.perGroupSlot[tgtIdx]
	if slot < 0 || int(slot) >= len(r.perGroupPool) {
		return nil
	}
	rt := r.perGroupPool[slot]
	if rt == nil || rt.res == 0 || rt.frameSeq != seq {
		return nil
	}
	return rt
}

func (r *Renderer) allocBlurTex(tgtIdx int32, minW, minH int, seq uint64) *gpuTex {
	if tgtIdx < 0 || int(tgtIdx) >= len(r.blurTargetSlot) {
		return nil
	}
	slot := int(r.blurTargetSlot[tgtIdx])
	if slot < 0 {
		slot = r.frameBlurIdx
		r.frameBlurIdx++
		for len(r.blurPool) <= slot {
			r.blurPool = append(r.blurPool, &gpuTex{})
		}
		r.blurTargetSlot[tgtIdx] = int32(slot)
	}
	bt := r.blurPool[slot]
	r.ensureTransientTex(bt, minW, minH, dxgiFormatR8G8B8A8Unorm, d3d12ResFlagAllowUnorderedAccess)
	if bt.res != 0 {
		bt.validW, bt.validH, bt.frameSeq = minW, minH, seq
	}
	return bt
}

func (r *Renderer) allocPerGroupTex(tgtIdx int32, minW, minH int, seq uint64) *gpuTex {
	if tgtIdx < 0 || int(tgtIdx) >= len(r.perGroupSlot) {
		return nil
	}
	slot := int(r.perGroupSlot[tgtIdx])
	if slot < 0 {
		slot = r.framePerGroupIdx
		r.framePerGroupIdx++
		for len(r.perGroupPool) <= slot {
			r.perGroupPool = append(r.perGroupPool, &gpuTex{})
		}
		r.perGroupSlot[tgtIdx] = int32(slot)
	}
	rt := r.perGroupPool[slot]
	r.ensureTransientTex(rt, minW, minH, r.pixelFmt, d3d12ResFlagAllowRenderTarget)
	if rt.res != 0 {
		rt.validW, rt.validH, rt.frameSeq = minW, minH, seq
	}
	return rt
}

func (r *Renderer) ensureTransientTex(t *gpuTex, minW, minH int, pf, flags uint32) bool {
	if t.res != 0 && t.w >= minW && t.h >= minH && t.fmt == pf {
		return false
	}
	r.retireTex(*t)
	*t = createTex2D(r.dev.dev, r.srvPool, r.rtvPool, pf, minW, minH, flags, d3d12ResStateCommon, d3d12BarrierLayoutCommon, false, d3d12DefaultCompMap4)
	return true
}

func posOr(v, fb float32) float32 {
	if v > 0 {
		return v
	}
	return fb
}
