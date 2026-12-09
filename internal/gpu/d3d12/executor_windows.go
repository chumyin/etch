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
	waitFence(r.fence, slot.fenceVal)
	slot.fenceVal = 0
	seq := r.frameSeq.Add(1)
	res.Textures.AdvanceFrame()
	res.Materials.AdvanceFrame()

	var target *gpuTex
	if r.isOffscr {
		if r.offscreenTex.res == 0 {
			return stats, gpu.ErrFrameSkipped
		}
		target = &r.offscreenTex
	} else {
		if r.swapChain == 0 {
			return stats, gpu.ErrFrameSkipped
		}
		idx := int(com1(r.swapChain, slotSwapGetCurrentBackBufferIndex))
		if idx < 0 || idx >= swapBufferCount || r.swapBufs[idx].res == 0 {
			return stats, gpu.ErrFrameSkipped
		}
		target = &r.swapBufs[idx]
		r.seenGen[idx], r.seenSeq[idx] = r.swapGen, seq
	}

	tStart := time.Now()
	_ = com1(slot.alloc, slotAllocReset)
	if hr := com3(r.cl, slotCLReset, slot.alloc, 0); failed(hr) {
		return stats, hrErr("CommandList::Reset", hr)
	}
	r.hasPendingSubmit = true
	r.srvPool.resetDyn()
	slot.cbv.reset(r.dev.dev)
	slot.ensureAllStatic(r.dev.dev)
	r.store.beginFrame(r.cl, r.curSlot)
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
	if slot.texSlotMap.ptr != nil && len(r.texSlotClear) > 0 {
		sm := unsafe.Slice((*uint16)(slot.texSlotMap.ptr), 65536)
		for _, k := range r.texSlotClear {
			sm[k] = 0
		}
		r.texSlotClear = r.texSlotClear[:0]
	}
	clear(r.boundTexs[:])
	r.nextTexIdx, r.nextMetaIdx, r.backdropCount = 0, 8, 0
	r.hasCustomItems, r.mainPassOpen, r.scratchCleared = false, false, false
	r.lastCBV, r.lastSlotHeapBase = 0, uint32(r.curSlot*heapOffCountPerSlot)

	r.resolveSceneTextures(sc, res, seq, slot)
	r.uploadScenePools(sc, slot, seq, &stats)
	useCPU := plan.CullMode == scene.CullCPU || r.hasCustomItems
	nItems, nSpans, dirtyCount := uint32(len(sc.Items)), uint32(len(sc.Spans)), uint32(len(sc.DirtyRects))
	r.prepareSpansAndCull(sc, useCPU, slot, nItems, nSpans, vpW, vpH, &stats)
	r.flushBufferStaging(slot)
	slot.writeDescriptors(r.dev.dev, r.srvPool.cpuStart, r.srvPool.inc, r.curSlot)

	psos, err := r.dev.ensurePSOSet(r.pixelFmt)
	if err != nil {
		return stats, err
	}
	r.prepareAtlasBindings(slot, whiteTex, zeroTex)

	// Bind shader-visible descriptor heap once per command list.
	com3(r.cl, slotCLSetDescriptorHeaps, 1, uintptr(unsafe.Pointer(&r.srvPool.heap)))
	partialDirty := dirtyCount > 0 && r.BufferAge() > 0 && !r.needFullFrame && len(sc.LayerOps) == 0
	mainOpened := false

	for i := 0; i < len(plan.Passes); i++ {
		p := &plan.Passes[i]
		hasTgt := p.TargetIdx >= 0 && int(p.TargetIdx) < len(plan.Targets)
		switch p.Kind {
		case gpu.RDGPassScatterPatch, gpu.RDGPassGPUCull:
			if p.Kind == gpu.RDGPassScatterPatch || (!useCPU && nItems > 0) {
				r.encodeComputeCullOrPatch(slot, p.Kind == gpu.RDGPassScatterPatch, nItems, nSpans, dirtyCount, uint32(len(sc.Patches)), vpW, vpH, scale)
			}
		case gpu.RDGPassComputeROIBlur:
			r.ensureMainPass(target, &mainOpened, partialDirty, sc, psos.clear, vpW, vpH, &stats)
			r.closeMainPass()
			r.transitionTex(target, d3d12ResStateAllShaderRes, d3d12BarrierLayoutShaderResource, d3d12BarrierSyncComputeShading, d3d12BarrierAccessShaderRes)
			com2(r.cl, slotCLSetComputeRootSignature, r.dev.rootSig)
			com2(r.cl, slotCLSetPipelineState, r.dev.psoROIBlur)
			for ; i < len(plan.Passes) && plan.Passes[i].Kind == gpu.RDGPassComputeROIBlur; i++ {
				bp := &plan.Passes[i]
				if bp.TargetIdx >= 0 && int(bp.TargetIdx) < len(plan.Targets) && plan.Targets[bp.TargetIdx].Width > 0 && plan.Targets[bp.TargetIdx].Height > 0 {
					r.encodeROIBlur(target, slot, plan.Targets[bp.TargetIdx], bp, scale)
					stats.BlurPasses++
				}
			}
			i--
		case gpu.RDGPassExport:
			if hasTgt && plan.Targets[p.TargetIdx].ExportID != 0 && plan.Targets[p.TargetIdx].Width > 0 && plan.Targets[p.TargetIdx].Height > 0 {
				r.ensureMainPass(target, &mainOpened, partialDirty, sc, psos.clear, vpW, vpH, &stats)
				r.closeMainPass()
				r.encodeExportPass(target, p, plan.Targets[p.TargetIdx], slot, psos, &stats)
			}
		case gpu.RDGPassScratchGroup:
			r.encodeScratchGroupComposite(target, &mainOpened, p, sc, slot, psos, vpW, vpH, &stats)
		case gpu.RDGPassMainRender:
			if hasTgt {
				r.closeMainPass()
				i = r.renderScratchBatch(plan, i, sc, useCPU, slot, psos.unifiedNoDepth, vpW, vpH, scale, &stats, res)
				continue
			}
			r.ensureMainPass(target, &mainOpened, partialDirty, sc, psos.clear, vpW, vpH, &stats)
			uni := frameUniformsGPU{ItemCount: nItems, SpanCount: nSpans, VPW: vpW, VPH: vpH, Scale: scale, DirtyRectCount: dirtyCount, TargetW: vpW, TargetH: vpH, BackdropCount: r.backdropCount}
			r.encodeSpanRange(sc, useCPU, p, slot, psos.unified, psos.earlyZ, uni, &stats, res)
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
		if b.needDefault && b.res != 0 && b.stg != 0 && (b.pendingCopyLen > 0 || len(b.patchedIdxs) > 0) {
			r.transitionBuf(b, d3d12ResStateCopyDest)
			if b.pendingCopyLen > 0 {
				com6(r.cl, slotCLCopyBufferRegion, b.res, 0, b.stg, 0, uintptr(b.pendingCopyLen))
				b.pendingCopyLen = 0
			} else {
				stride := uintptr(b.stride)
				for _, idx := range b.patchedIdxs {
					off := uintptr(idx) * stride
					com6(r.cl, slotCLCopyBufferRegion, b.res, off, b.stg, off, stride)
				}
			}
			b.patchedIdxs = b.patchedIdxs[:0]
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
				DepthEndingAccess:      d3d12RenderPassEndingAccess{Type: d3d12RenderPassEndDiscard},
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
	r.beginRenderPass(target, ccPtr, true, true)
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

func (r *Renderer) clearDirtyRects(clearPSO uintptr, sc *scene.GPUScene, vpW, vpH float32, stats *gpu.FrameStats) {
	slot := &r.slots[r.curSlot]
	com2(r.cl, slotCLSetPipelineState, clearPSO)
	ux0, uy0, ux1, uy1 := r.width, r.height, 0, 0
	for _, dr := range sc.DirtyRects {
		x0 := max(int(math.Floor(dr.X*float64(r.scale))), 0)
		y0 := max(int(math.Floor(dr.Y*float64(r.scale))), 0)
		x1 := min(int(math.Ceil((dr.X+dr.W)*float64(r.scale))), r.width)
		y1 := min(int(math.Ceil((dr.Y+dr.H)*float64(r.scale))), r.height)
		if x1 <= x0 || y1 <= y0 {
			continue
		}
		ux0, uy0, ux1, uy1 = min(ux0, x0), min(uy0, y0), max(ux1, x1), max(uy1, y1)
		rc := d3d12Rect{Left: int32(x0), Top: int32(y0), Right: int32(x1), Bottom: int32(y1)}
		com3(r.cl, slotCLRSSetScissorRects, 1, uintptr(unsafe.Pointer(&rc)))
		cu := clearUniformsGPU{RectDIP: [4]float32{float32(dr.X), float32(dr.Y), float32(dr.W), float32(dr.H)}, Color: sc.ClearColor, VPW: vpW, VPH: vpH}
		va := slot.cbv.allocWrite(r.dev.dev, unsafe.Pointer(&cu), unsafe.Sizeof(cu))
		com3(r.cl, slotCLSetGraphicsRootCBV, 0, uintptr(va))
		com5(r.cl, slotCLDrawInstanced, 4, 1, 0, 0)
		stats.Draws++
	}
	if len(sc.DirtyRects) > 1 && ux1 > ux0 && uy1 > uy0 {
		rc := d3d12Rect{Left: int32(ux0), Top: int32(uy0), Right: int32(ux1), Bottom: int32(uy1)}
		com3(r.cl, slotCLRSSetScissorRects, 1, uintptr(unsafe.Pointer(&rc)))
	}
}

func (r *Renderer) renderScratchBatch(plan *gpu.RDGPlan, start int, sc *scene.GPUScene, useCPU bool, slot *frameSlot, uniPSO uintptr, vpW, vpH, scale float32, stats *gpu.FrameStats, res gpu.Resources) int {
	end, maxW, maxH := start, 2048, 1024
	for ; end < len(plan.Passes); end++ {
		p := &plan.Passes[end]
		if p.Kind != gpu.RDGPassMainRender || p.TargetIdx < 0 || int(p.TargetIdx) >= len(plan.Targets) {
			break
		}
		sr := plan.Targets[p.TargetIdx].TempSlotRect
		maxW, maxH = max(maxW, int(math.Ceil(sr.X+sr.W))), max(maxH, int(math.Ceil(sr.Y+sr.H)))
	}
	r.ensureTransientTex(&r.scratchTex, maxW, maxH, r.pixelFmt, d3d12ResFlagAllowRenderTarget)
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
			DstOffX: float32(sr.X) / scale, DstOffY: float32(sr.Y) / scale, BackdropCount: r.backdropCount,
		}
		r.encodeSpanRange(sc, useCPU, p, slot, uniPSO, 0, uni, stats, res)
	}
	r.endRenderPass()
	r.transitionTex(&r.scratchTex, d3d12ResStateAllShaderRes, d3d12BarrierLayoutShaderResource, d3d12BarrierSyncPixelShading, d3d12BarrierAccessShaderRes)
	return end - 1
}

func (r *Renderer) encodeScratchGroupComposite(target *gpuTex, mainOpened *bool, p *gpu.RDGPass, sc *scene.GPUScene, slot *frameSlot, psos *corePSOSet, vpW, vpH float32, stats *gpu.FrameStats) {
	alpha, cf, isMask := float32(1), [4]float32{}, false
	if p.LayerOpIdx >= 0 && int(p.LayerOpIdx) < len(sc.LayerOps) {
		op := sc.LayerOps[p.LayerOpIdx]
		alpha, cf, isMask = op.Opacity, op.ColorFilter, op.Kind == scene.LayerOpMaskBegin
	}
	if isMask || r.scratchTex.res == 0 {
		return
	}
	// Ensure main target is initialized, then close pass so we can copy tight ROI of dst into dstCopyTex.
	r.ensureMainPass(target, mainOpened, false, sc, psos.clear, vpW, vpH, stats)
	r.closeMainPass()

	roiW := max(int(math.Ceil(p.AtlasSlotRect.W)), 1)
	roiH := max(int(math.Ceil(p.AtlasSlotRect.H)), 1)
	r.ensureTransientTex(&r.dstCopyTex, max(roiW, 64), max(roiH, 64), r.pixelFmt, d3d12ResFlagNone)
	if r.dstCopyTex.res == 0 {
		return
	}
	srcX := max(int(math.Floor(p.CopyROI.X*float64(r.scale))), 0)
	srcY := max(int(math.Floor(p.CopyROI.Y*float64(r.scale))), 0)
	copyW := min(roiW, max(target.w-srcX, 1))
	copyH := min(roiH, max(target.h-srcY, 1))

	r.transitionTex(target, d3d12ResStateCopySource, d3d12BarrierLayoutCopySource, d3d12BarrierSyncCopy, d3d12BarrierAccessCopySource)
	r.transitionTex(&r.dstCopyTex, d3d12ResStateCopyDest, d3d12BarrierLayoutCopyDest, d3d12BarrierSyncCopy, d3d12BarrierAccessCopyDest)
	dstLoc := d3d12TextureCopyLocation{Resource: r.dstCopyTex.res, Type: 0}
	srcLoc := d3d12TextureCopyLocation{Resource: target.res, Type: 0}
	srcBox := d3d12Box{Left: uint32(srcX), Top: uint32(srcY), Front: 0, Right: uint32(srcX + copyW), Bottom: uint32(srcY + copyH), Back: 1}
	com7(r.cl, slotCLCopyTextureRegion, uintptr(unsafe.Pointer(&dstLoc)), 0, 0, 0, uintptr(unsafe.Pointer(&srcLoc)), uintptr(unsafe.Pointer(&srcBox)))
	r.transitionTex(&r.dstCopyTex, d3d12ResStateAllShaderRes, d3d12BarrierLayoutShaderResource, d3d12BarrierSyncPixelShading, d3d12BarrierAccessShaderRes)

	r.transitionTex(target, d3d12ResStateRenderTarget, d3d12BarrierLayoutRenderTarget, d3d12BarrierSyncRenderTarget, d3d12BarrierAccessRenderTarget)
	r.beginRenderPass(target, nil, true, false)
	r.mainPassOpen = true

	gop := groupOpUniformsGPU{
		Rect:        [4]float32{float32(p.CopyROI.X), float32(p.CopyROI.Y), float32(p.CopyROI.W), float32(p.CopyROI.H)},
		AtlasRect:   [4]float32{float32(p.AtlasSlotRect.X), float32(p.AtlasSlotRect.Y), float32(p.AtlasSlotRect.W), float32(p.AtlasSlotRect.H)},
		MaskRect:    [4]float32{float32(p.MaskSlotRect.X), float32(p.MaskSlotRect.Y), float32(p.MaskSlotRect.W), float32(p.MaskSlotRect.H)},
		ColorFilter: cf, VPW: vpW, VPH: vpH, Alpha: alpha,
		BlendMode: uint32(p.Blend), MaskMode: uint32(p.Mask),
		ScratchW: float32(r.scratchTex.w), ScratchH: float32(r.scratchTex.h), EffectPad: float32(p.EffectPad),
	}
	va := slot.cbv.allocWrite(r.dev.dev, unsafe.Pointer(&gop), unsafe.Sizeof(gop))
	com2(r.cl, slotCLSetPipelineState, psos.layerScratch)
	com3(r.cl, slotCLSetGraphicsRootCBV, 0, uintptr(va))
	idxVals := [8]uint32{0, r.lastSlotHeapBase, heapOffVisAllSRV, r.scratchTex.srvIdx, r.scratchTex.srvIdx, r.dstCopyTex.srvIdx}
	com5(r.cl, slotCLSetGraphicsRoot32BitConsts, 1, 8, uintptr(unsafe.Pointer(&idxVals[0])), 0)
	com5(r.cl, slotCLDrawInstanced, 4, 1, 0, 0)
	stats.Draws++
}

func (r *Renderer) encodeExportPass(target *gpuTex, p *gpu.RDGPass, td gpu.RDGTargetDesc, slot *frameSlot, psos *corePSOSet, stats *gpu.FrameStats) {
	w, h := int(td.Width), int(td.Height)
	ert := r.exportRTs[td.ExportID]
	if ert == nil || ert.tex.w != w || ert.tex.h != h || ert.tex.res == 0 {
		if ert != nil {
			if ert.tex.sharedHandle != 0 {
				procCloseHandle.Call(ert.tex.sharedHandle)
			}
			releaseCOM(ert.tex.res)
		}
		t := createTex2D(r.dev.dev, r.srvPool, r.rtvPool, dxgiFormatB8G8R8A8Unorm, w, h, d3d12ResFlagAllowRenderTarget, d3d12ResStateCommon, d3d12BarrierLayoutCommon, true, d3d12DefaultCompMap4)
		if t.res == 0 {
			return
		}
		ert = &exportRT{tex: t}
		r.exportRTs[td.ExportID] = ert
	}
	r.transitionTex(target, d3d12ResStateAllShaderRes, d3d12BarrierLayoutShaderResource, d3d12BarrierSyncPixelShading, d3d12BarrierAccessShaderRes)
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
	idxVals := [8]uint32{0, r.lastSlotHeapBase, heapOffVisAllSRV, target.srvIdx}
	com5(r.cl, slotCLSetGraphicsRoot32BitConsts, 1, 8, uintptr(unsafe.Pointer(&idxVals[0])), 0)
	com5(r.cl, slotCLDrawInstanced, 4, 1, 0, 0)
	stats.Draws++
	r.endRenderPass()
	r.transitionTex(&ert.tex, d3d12ResStateCommon, d3d12BarrierLayoutCommon, d3d12BarrierSyncAll, d3d12BarrierAccessCommon)
	ert.signalVal = r.fenceSeq.Add(1)
	if r.sharedFence != 0 {
		_ = com3(r.dev.queue, slotQueueSignal, r.sharedFence, uintptr(ert.signalVal))
	}
}

func (r *Renderer) encodeROIBlur(target *gpuTex, slot *frameSlot, td gpu.RDGTargetDesc, p *gpu.RDGPass, scale float32) {
	bt := r.blurTargets[p.TargetIdx]
	if bt == nil {
		bt = &gpuTex{}
		r.blurTargets[p.TargetIdx] = bt
	}
	radPx, ds := p.BlurRadius*scale, int32(1)
	for radPx > 4.5*float32(ds) && ds < 8 {
		ds *= 2
	}
	srcW, srcH := max(int32(td.Width), 1), max(int32(td.Height), 1)
	dstW, dstH := max((srcW+ds-1)/ds, 1), max((srcH+ds-1)/ds, 1)
	r.ensureTransientTex(bt, int(dstW), int(dstH), dxgiFormatR8G8B8A8Unorm, d3d12ResFlagAllowUnorderedAccess)
	if bt.res == 0 {
		return
	}
	r.transitionTex(bt, d3d12ResStateUnorderedAccess, d3d12BarrierLayoutUnorderedAccess, d3d12BarrierSyncComputeShading, d3d12BarrierAccessUnorderedAcc)
	bp := blurParamsGPU{
		ROIOriginPx: [2]int32{int32(math.Floor(p.CopyROI.X * float64(scale))), int32(math.Floor(p.CopyROI.Y * float64(scale)))},
		SrcSizePx:   [2]int32{srcW, srcH}, DstSizePx: [2]int32{dstW, dstH}, RadiusPx: radPx,
	}
	va := slot.cbv.allocWrite(r.dev.dev, unsafe.Pointer(&bp), unsafe.Sizeof(bp))
	com3(r.cl, slotCLSetComputeRootCBV, 0, uintptr(va))
	idxVals := [8]uint32{0, r.lastSlotHeapBase, heapOffVisAllSRV, target.srvIdx, bt.uavIdx}
	com5(r.cl, slotCLSetComputeRoot32BitConsts, 1, 8, uintptr(unsafe.Pointer(&idxVals[0])), 0)
	com4(r.cl, slotCLDispatch, uintptr((uint32(dstW)+15)/16), uintptr((uint32(dstH)+15)/16), 1)
	r.transitionTex(bt, d3d12ResStateAllShaderRes, d3d12BarrierLayoutShaderResource, d3d12BarrierSyncPixelShading, d3d12BarrierAccessShaderRes)

	if r.backdropCount < 7 && r.nextTexIdx < maxBoundTextures {
		r.backdropCount++
		idx := r.nextTexIdx
		r.nextTexIdx++
		r.boundTexs[idx] = bt.srvIdx
		r.texTableHost[16+idx] = bt.srvIdx
		if slot.texTable.ptr != nil {
			unsafe.Slice((*uint32)(slot.texTable.ptr), 64)[16+idx] = bt.srvIdx
		}
		r.texMetasHost[r.backdropCount] = texMetaGPU{TexIdx: uint32(idx), ROIRect: [4]float32{float32(p.CopyROI.X), float32(p.CopyROI.Y), float32(p.CopyROI.W), float32(p.CopyROI.H)}}
		if slot.texMetas.ptr != nil {
			copy(unsafe.Slice((*texMetaGPU)(slot.texMetas.ptr), 64), r.texMetasHost[:])
		}
	}
}

func (r *Renderer) encodeComputeCullOrPatch(slot *frameSlot, isPatch bool, nItems, nSpans, dirtyCount, nPatches uint32, vpW, vpH, scale float32) {
	nChunks := uint32(len(r.chunksHost))
	uni := frameUniformsGPU{ItemCount: nItems, SpanCount: nSpans, VPW: vpW, VPH: vpH, Scale: scale, DirtyRectCount: dirtyCount, PatchCount: nPatches, ChunkCount: nChunks}
	va := slot.cbv.allocWrite(r.dev.dev, unsafe.Pointer(&uni), unsafe.Sizeof(uni))
	com2(r.cl, slotCLSetComputeRootSignature, r.dev.rootSig)
	com3(r.cl, slotCLSetComputeRootCBV, 0, uintptr(va))
	idxVals := [8]uint32{0, r.lastSlotHeapBase, heapOffVisAllSRV}
	com5(r.cl, slotCLSetComputeRoot32BitConsts, 1, 8, uintptr(unsafe.Pointer(&idxVals[0])), 0)
	if isPatch {
		if tgX := (nPatches + 63) / 64; tgX > 0 {
			r.transitionBuf(&slot.items, d3d12ResStateUnorderedAccess)
			r.transitionBuf(&slot.bounds, d3d12ResStateUnorderedAccess)
			com2(r.cl, slotCLSetPipelineState, r.dev.psoScatter)
			com4(r.cl, slotCLDispatch, uintptr(tgX), 1, 1)
			r.transitionBuf(&slot.items, d3d12ResStateAllShaderRes)
			r.transitionBuf(&slot.bounds, d3d12ResStateAllShaderRes)
		}
		return
	}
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

func (r *Renderer) encodeSpanRange(sc *scene.GPUScene, useCPU bool, p *gpu.RDGPass, slot *frameSlot, uniPSO, ezPSO uintptr, uni frameUniformsGPU, stats *gpu.FrameStats, res gpu.Resources) {
	va := slot.cbv.allocWrite(r.dev.dev, unsafe.Pointer(&uni), unsafe.Sizeof(uni))
	com3(r.cl, slotCLSetGraphicsRootCBV, 0, uintptr(va))

	startSpan, endSpan := int(p.SpanStart), int(p.SpanStart+p.SpanCount)
	if endSpan == startSpan && len(sc.Spans) == 0 && len(sc.Items) > 0 {
		endSpan = 1
	}
	const cmdStride = unsafe.Sizeof(indirectCmdArgsGPU{})
	// Pass A: Early-Z opaque inset pass (reverse span order, ADR-007 0.25-step bias).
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

	// Pass B: UnifiedItem pass (forward span order) + interleaved CustomMaterials.
	com2(r.cl, slotCLSetPipelineState, uniPSO)
	idxVals := [8]uint32{0, r.lastSlotHeapBase, heapOffVisAllSRV}
	com5(r.cl, slotCLSetGraphicsRoot32BitConsts, 1, 8, uintptr(unsafe.Pointer(&idxVals[0])), 0)
	for s := startSpan; s < endSpan; s++ {
		var cnt, base uint32
		if useCPU {
			if s >= len(r.drawList.Spans) || r.drawList.Spans[s].DrawCount == 0 {
				continue
			}
			cnt, base = r.drawList.Spans[s].DrawCount, r.drawList.Spans[s].DrawStart
			com4(r.cl, slotCLSetGraphicsRoot32BitConst, 1, uintptr(base), 0)
			com5(r.cl, slotCLDrawInstanced, 4, uintptr(cnt), 0, 0)
		} else {
			argOff := uintptr(uint64(s*2) * uint64(cmdStride))
			com7(r.cl, slotCLExecuteIndirect, r.dev.cmdSig, 1, slot.indArgs.res, argOff, 0, 0)
		}
		stats.Draws++
		if useCPU && r.hasCustomItems && res.Materials != nil && r.drawCustomInSpan(sc, base, cnt, slot, ezPSO != 0, stats, res) {
			com2(r.cl, slotCLSetPipelineState, uniPSO)
			com5(r.cl, slotCLSetGraphicsRoot32BitConsts, 1, 8, uintptr(unsafe.Pointer(&idxVals[0])), 0)
		}
	}
}

func (r *Renderer) drawCustomInSpan(sc *scene.GPUScene, drawStart, drawCount uint32, slot *frameSlot, useDepth bool, stats *gpu.FrameStats, res gpu.Resources) bool {
	end := min(int(drawStart+drawCount), len(r.drawList.DrawIndices))
	zeroTex := r.store.ensureZeroTex()
	drew := false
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
		pso, err := r.dev.customPipeline(entry, r.pixelFmt, useDepth)
		if err != nil || pso == 0 {
			continue
		}
		drew = true
		com2(r.cl, slotCLSetPipelineState, pso)
		tblBase := r.srvPool.allocDyn(4)
		for t := range 4 {
			src := zeroTex.res
			pf := zeroTex.fmt
			if int(bindID) > 0 && int(bindID) < len(sc.CustomBindings) && res.Textures != nil && sc.CustomBindings[bindID].Tex[t] != 0 {
				if ext, ok := r.store.ensureExternal(res.Textures, sc.CustomBindings[bindID].Tex[t], r.frameSeq.Load()); ok && ext.tex.res != 0 {
					src, pf = ext.tex.res, ext.tex.fmt
				}
			}
			createTexSRV(r.dev.dev, src, pf, 0, d3d12DefaultCompMap4, r.srvPool.cpuAt(tblBase+uint32(t)))
		}
		com3(r.cl, slotCLSetGraphicsRootDescTable, 2, uintptr(r.srvPool.gpuAt(tblBase)))
		com4(r.cl, slotCLSetGraphicsRoot32BitConst, 1, uintptr(idx), 0)
		com5(r.cl, slotCLDrawInstanced, 4, 1, 0, 0)
		stats.CustomDraws++
	}
	return drew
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
		}
		var tex, texUV gpuTex
		var tf uint32
		if !isExt {
			tex = r.store.ensureImage(res.Images, pid, seq)
		} else if ext, ok := r.store.ensureExternal(res.Textures, pid, seq); ok {
			tex, texUV = ext.tex, ext.texUV
			if ext.fmt == gpu.TexFormatNV12 && texUV.res != 0 {
				tf = (1 << 2) | [3]uint32{0, 1 << 3, 1 << 4}[min(int(ext.cs), 2)] | uint32(bool2Int(ext.rng == gpu.YCbCrRangeFull))<<5
			}
		}
		if tex.res == 0 {
			continue
		}
		tIdx, mIdx, uvIdx := r.nextTexIdx, r.nextMetaIdx, uint32(0)
		r.nextTexIdx, r.nextMetaIdx, r.boundTexs[tIdx] = tIdx+1, mIdx+1, tex.srvIdx
		if texUV.res != 0 && r.nextTexIdx < maxBoundTextures {
			uvIdx, r.boundTexs[r.nextTexIdx] = uint32(r.nextTexIdx), texUV.srvIdx
			r.nextTexIdx++
		}
		r.texMetasHost[mIdx] = texMetaGPU{TexIdx: uint32(tIdx), UVTexIdx: uvIdx, Flags: tf}
		if packed := slotMap[pid]; packed == 0 {
			r.texSlotClear = append(r.texSlotClear, pid)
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
		r.texTableHost[i], r.texTableHost[8+i] = wIdx, zIdx
		if mt := r.store.atlasSRV(scene.AtlasMask, uint16(i)); mt != 0 {
			r.texTableHost[i] = mt
		} else if st := r.store.atlasSRV(scene.AtlasShape, uint16(i)); st != 0 {
			r.texTableHost[i] = st
		}
		if ct := r.store.atlasSRV(scene.AtlasColor, uint16(i)); ct != 0 {
			r.texTableHost[8+i] = ct
		}
	}
	for i := range r.boundTexs {
		r.texTableHost[16+i] = zIdx
		if r.boundTexs[i] != 0 {
			r.texTableHost[16+i] = r.boundTexs[i]
		}
	}
	if slot.texTable.ptr != nil {
		copy(unsafe.Slice((*uint32)(slot.texTable.ptr), 64), r.texTableHost[:])
	}
}

func (r *Renderer) uploadScenePools(sc *scene.GPUScene, slot *frameSlot, seq uint64, stats *gpu.FrameStats) {
	d := r.dev.dev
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

	var uploaded uint64
	if sameSnap {
		slot.items.patchedIdxs = slot.items.patchedIdxs[:0]
		slot.bounds.patchedIdxs = slot.bounds.patchedIdxs[:0]
		for k := range maxInFlight {
			if r.patchSeq[k] <= slot.uploadedFrameSeq {
				continue
			}
			uploaded += patchSlice(&slot.items, sc.Items, r.patchRing[k])
			uploaded += patchSlice(&slot.bounds, sc.Bounds, r.patchRing[k])
		}
		slot.uploadedFrameSeq = seq
	} else {
		uploaded += uploadSlice(d, &slot.items, 64, sc.Items) +
			uploadSlice(d, &slot.bounds, 32, sc.Bounds) +
			uploadSlice(d, &slot.glyphInsts, 8, sc.Glyphs) +
			uploadSlice(d, &slot.glyphMetrics, 32, sc.GlyphMetrics) +
			uploadSlice(d, &slot.curveShapes, 32, sc.CurveShapes) +
			uploadSlice(d, &slot.curveSegs, 32, sc.CurveSegs) +
			uploadSlice(d, &slot.curveBands, 8, sc.CurveBands) +
			uploadSlice(d, &slot.curveIndices, 4, sc.CurveIndices) +
			uploadSlice(d, &slot.brushes, 64, sc.Brushes) +
			uploadSlice(d, &slot.gradStops, 32, sc.GradStops)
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
	uploaded += uploadSlice(d, &slot.xforms, 112, sc.Transforms) +
		uploadSlice(d, &slot.clips, 48, sc.Clips) +
		uploadSlice(d, &slot.params, 32, sc.Params) +
		uploadSlice(d, &slot.patches, 96, sc.Patches) +
		uploadSlice(d, &slot.dirtyRects, 16, r.dirtyHost)
	stats.UploadedBytes += uploaded
}

func (r *Renderer) prepareSpansAndCull(sc *scene.GPUScene, useCPU bool, slot *frameSlot, nItems, nSpans uint32, vpW, vpH float32, stats *gpu.FrameStats) {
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
		r.cpuCull.Build(sc, sc.DirtyRects, geom.RectF{W: float64(vpW), H: float64(vpH)}, &r.drawList)
		uploadSlice(d, &slot.visAllIds, 4, r.drawList.DrawIndices)
		uploadSlice(d, &slot.visOpqIds, 4, r.drawList.OpaqueIndices)
		stats.Instances = uint32(len(r.drawList.DrawIndices))
		return
	}
	nChunks := max(uint32(len(r.chunksHost)), 1)
	indStride := uint32(unsafe.Sizeof(indirectCmdArgsGPU{}))
	indBytes := max(uint64(max(nSpans, 1))*2*uint64(indStride), 256)
	slot.cullCounts.ensure(d, uint64(nChunks)*8, 4)
	slot.cullOffsets.ensure(d, uint64(nChunks)*8, 4)
	slot.visAllIds.ensure(d, max(uint64(len(sc.Items)+len(sc.Glyphs))*4, 256), 4)
	slot.visOpqIds.ensure(d, max(uint64(nItems)*4, 256), 4)
	slot.indArgs.ensure(d, indBytes, indStride)
	stats.Instances = nItems
}

func (r *Renderer) ensureTransientTex(t *gpuTex, minW, minH int, pf, flags uint32) {
	if t.res != 0 && t.w >= minW && t.h >= minH && t.fmt == pf {
		return
	}
	releaseCOM(t.res)
	*t = createTex2D(r.dev.dev, r.srvPool, r.rtvPool, pf, minW, minH, flags, d3d12ResStateCommon, d3d12BarrierLayoutCommon, false, d3d12DefaultCompMap4)
}

func posOr(v, fb float32) float32 {
	if v > 0 {
		return v
	}
	return fb
}
