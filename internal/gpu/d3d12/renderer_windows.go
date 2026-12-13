//go:build windows && (amd64 || arm64)

package d3d12

import (
	"fmt"
	"image"
	"math"
	"os"
	"runtime"
	"sync"
	"sync/atomic"
	"time"
	"unsafe"

	"github.com/ekesti/etch/gfx/geom"
	"github.com/ekesti/etch/internal/gfx/gpu"
	"github.com/ekesti/etch/internal/gfx/scene"
	"github.com/ekesti/etch/internal/os/driver"
)

const swapBufferCount = 3

type (
	waitFenceRec struct {
		fence uintptr
		val   uint64
	}
)

// Renderer executes GPUScene + RDGPlan on Direct3D 12 SM 5.1 using c0rt COM calls.
type Renderer struct {
	dev      *Device
	host     driver.RenderHost
	cal      CalConfig
	isOffscr bool
	composed bool
	wideGam  bool

	swapChain     uintptr
	waitableObj   uintptr
	waitStopEv    uintptr
	waitMu        sync.Mutex
	waitClosed    bool
	waitTokenHeld bool
	waitPending   bool
	waitWG        sync.WaitGroup
	dcompDev    uintptr
	dcompTgt    uintptr
	dcompVis    uintptr
	swapFlags   uint32
	swapBufs    [swapBufferCount]gpuTex
	seenGen     [swapBufferCount]uint64
	seenSeq     [swapBufferCount]uint64
	swapGen     uint64

	offscreenTex     gpuTex
	depthTex         gpuTex
	depthDSV         uint32
	scratchTex       gpuTex
	dstCopyTex       gpuTex
	swapCopyTex      gpuTex
	blurPingTex      gpuTex
	customBackTex    gpuTex
	readbackBuf      gpuBuf
	perGroupPool     []*gpuTex
	blurPool         []*gpuTex
	perGroupSlot     []int32
	blurTargetSlot   []int32
	framePerGroupIdx int
	frameBlurIdx     int
	exportRTs        map[uint16]*exportRT

	srvPool, cpuSRVPool, rtvPool, dsvPool *descPool
	store                                 *stagedUploadStore
	lastTexReg                *gpu.TextureRegistry
	atlasSync                 gpu.AtlasSync
	sceneUpload               gpu.SceneUploadTracker
	cpuCull                   scene.CPUDrawListBuilder
	drawList                  scene.CPUDrawList

	cl, cl4, cl7                                            uintptr
	fence, sharedFence                                      uintptr
	sharedFenceHandle                                       uintptr
	fenceSeq, frameSeq, lastSubmittedFence, renderGen       atomic.Uint64
	destroyed                                               atomic.Bool
	pendingExportSigVal uint64
	slots               [maxInFlight]frameSlot
	curSlot             int
	pixelFmt            uint32
	width, height       int
	scale               float32
	needFullFrame       bool
	offscreenRendered   bool
	firstSent           bool
	motionActive        bool
	hasPendingSubmit    bool
	hasCustomItems      bool
	scratchCleared      bool
	mainPassOpen        bool
	lastCBV             uint64
	lastSlotHeapBase    uint32
	backdropCount       uint32
	backdropTexs        [8]*gpuTex
	nextTexIdx          int
	nextMetaIdx         int
	boundTexs           [maxBoundTextures]uint32
	texMetasHost        [64]texMetaGPU
	texTableHost        [maxTexTableSlots]uint32
	targetPerGroup      []bool
	targetROI           []geom.RectF
	targetDst           []int32
	activeDirtyBuf      []geom.RectF
	dirtyPxRects        []image.Rectangle
	waitFences          []waitFenceRec
	spansHost           []spanDescGPU
	chunksHost          []spanChunkGPU
	dirtyHost           [][4]float32
	lastCPUEncodeUS     float64
	lastGPUDurationUS   float64
	residency           gpu.ResidencyTier
}

func NewHostRenderer(host driver.RenderHost) (*Renderer, error) { return NewRenderer(nil, host) }

func NewOffscreenRenderer(w, h int, scale float32) (*Renderer, error) {
	dev, err := SharedDevice()
	if err != nil {
		return nil, err
	}
	if scale <= 0 {
		scale = 1
	}
	r, err := newRendererBase(dev, true, false, dxgiFormatR8G8B8A8Unorm, max(w, 1), max(h, 1), scale)
	if err != nil {
		return nil, err
	}
	if err := r.Resize(max(w, 1), max(h, 1), scale); err != nil {
		r.Destroy()
		return nil, err
	}
	return r, nil
}

func NewRenderer(dev *Device, host driver.RenderHost) (*Renderer, error) {
	var err error
	if dev == nil {
		if dev, err = SharedDevice(); err != nil {
			return nil, err
		}
	}
	if host == nil || host.Native().HWND == 0 {
		return nil, fmt.Errorf("d3d12: RenderHost or HWND is nil")
	}
	w, h, scale := host.Size()
	scale = max(scale, 1)
	physW, physH := max(int(math.Round(w*scale)), 1), max(int(math.Round(h*scale)), 1)
	composed := host.Native().Composed
	r, err := newRendererBase(dev, false, composed, dxgiFormatB8G8R8A8Unorm, physW, physH, float32(scale))
	if err != nil {
		return nil, err
	}
	r.host = host
	if err := r.ensureDepthBuffer(physW, physH); err != nil {
		r.Destroy()
		return nil, err
	}
	if err := r.initSwapChain(host.Native().HWND, physW, physH, composed); err != nil {
		r.Destroy()
		return nil, err
	}
	return r, nil
}

func newRendererBase(dev *Device, offscreen, composed bool, pf uint32, w, h int, scale float32) (*Renderer, error) {
	// Shader-visible CBV_SRV_UAV heap:
	//   [0..383]    : 3 frame slots (3 * 123 = 369 descriptors: 22 SRVs + 5 UAVs + 96 TexTable SRVs each)
	//   [384..4095] : per-slot dynamic pass-local SRV/UAV tables
	const slotStaticEnd = 384
	srvPool, err := newDescPool(dev.dev, d3d12DescHeapTypeCBVSRVUAV, 4096, true, 0, slotStaticEnd, maxInFlight)
	if err != nil {
		return nil, err
	}
	// Non-shader-visible CBV_SRV_UAV staging heap holding persistent texture SRVs/UAVs
	// copied into the shader-visible heap via CopyDescriptorsSimple.
	cpuSRVPool, err := newDescPool(dev.dev, d3d12DescHeapTypeCBVSRVUAV, 1024, false, 1, 1024, 0)
	if err != nil {
		srvPool.destroy()
		return nil, err
	}
	rtvPool, err := newDescPool(dev.dev, d3d12DescHeapTypeRTV, 64, false, 1, 64, 0)
	if err != nil {
		cpuSRVPool.destroy()
		srvPool.destroy()
		return nil, err
	}
	dsvPool, err := newDescPool(dev.dev, d3d12DescHeapTypeDSV, 16, false, 1, 16, 0)
	if err != nil {
		rtvPool.destroy()
		cpuSRVPool.destroy()
		srvPool.destroy()
		return nil, err
	}
	r := &Renderer{
		dev: dev, cal: dev.cal, isOffscr: offscreen, composed: composed,
		pixelFmt: pf, width: w, height: h, scale: scale, needFullFrame: true,
		srvPool: srvPool, cpuSRVPool: cpuSRVPool, rtvPool: rtvPool, dsvPool: dsvPool,
		store:     newStagedUploadStore(dev.dev, cpuSRVPool, rtvPool),
		exportRTs: make(map[uint16]*exportRT, 4),
		residency: gpu.ResidencyActive,
	}
	dev.psoRetirer.Register(r)
	for i := range r.slots {
		if err := r.slots[i].init(dev.dev, dev.isUMA); err != nil {
			r.Destroy()
			return nil, err
		}
		r.slots[i].ensureAllStatic(dev.dev)
		r.slots[i].writeDescriptors(dev.dev, srvPool.cpuStart, srvPool.inc, i)
	}
	if hr := com7(dev.dev, slotDevCreateCommandList, 0, d3d12CmdListTypeDirect, r.slots[0].alloc, 0, uintptr(unsafe.Pointer(&iidID3D12GraphicsCommandList)), uintptr(unsafe.Pointer(&r.cl))); failed(hr) || r.cl == 0 {
		r.Destroy()
		return nil, hrErr("CreateCommandList", hr)
	}
	_ = com1(r.cl, slotCLClose)
	r.cl4 = queryCOM(r.cl, &iidID3D12GraphicsCommandList4)
	r.cl7 = queryCOM(r.cl, &iidID3D12GraphicsCommandList7)
	if hr := com5(dev.dev, slotDevCreateFence, 0, d3d12FenceFlagNone, uintptr(unsafe.Pointer(&iidID3D12Fence)), uintptr(unsafe.Pointer(&r.fence))); failed(hr) {
		r.Destroy()
		return nil, hrErr("CreateFence", hr)
	}
	if hr := com5(dev.dev, slotDevCreateFence, 0, d3d12FenceFlagShared, uintptr(unsafe.Pointer(&iidID3D12Fence)), uintptr(unsafe.Pointer(&r.sharedFence))); !failed(hr) && r.sharedFence != 0 {
		const genericAll = 0x10000000
		_ = com6(dev.dev, slotDevCreateSharedHandle, r.sharedFence, 0, genericAll, 0, uintptr(unsafe.Pointer(&r.sharedFenceHandle)))
	}
	return r, nil
}

func (r *Renderer) initSwapChain(hwnd uintptr, w, h int, composed bool) error {
	flags := uint32(dxgiSwapChainFlagWaitableObj)
	if r.dev.allowTearing && !composed {
		flags |= dxgiSwapChainFlagAllowTearing
	}
	r.swapFlags = flags
	desc := dxgiSwapChainDesc1{
		Width: uint32(w), Height: uint32(h), Format: r.pixelFmt,
		SampleCount: 1, BufferUsage: dxgiUsageRenderTargetOutput,
		BufferCount: swapBufferCount, Scaling: dxgiScalingStretch,
		SwapEffect: dxgiSwapEffectFlipDiscard, AlphaMode: dxgiAlphaModeIgnore,
		Flags: flags,
	}
	var sc1 uintptr
	if composed {
		desc.AlphaMode = dxgiAlphaModePremultiplied
		if hr := com5(r.dev.factory, slotFactoryCreateSwapChainForComp, r.dev.queue, uintptr(unsafe.Pointer(&desc)), 0, uintptr(unsafe.Pointer(&sc1))); failed(hr) || sc1 == 0 {
			return hrErr("CreateSwapChainForComposition", hr)
		}
		if err := r.attachCompositionSwapChain(hwnd, sc1); err != nil {
			releaseCOM(sc1)
			return err
		}
	} else {
		if hr := com7(r.dev.factory, slotFactoryCreateSwapChainForHwnd, r.dev.queue, hwnd, uintptr(unsafe.Pointer(&desc)), 0, 0, uintptr(unsafe.Pointer(&sc1))); failed(hr) || sc1 == 0 {
			return hrErr("CreateSwapChainForHwnd", hr)
		}
	}
	sc3 := queryCOM(sc1, &iidIDXGISwapChain3)
	releaseCOM(sc1)
	if sc3 == 0 {
		return fmt.Errorf("d3d12: IDXGISwapChain3 unavailable")
	}
	r.swapChain = sc3
	_ = com2(r.swapChain, slotSwapSetMaxFrameLatency, 2)
	r.waitableObj = com1(r.swapChain, slotSwapGetFrameLatencyWaitableObj)
	if r.waitableObj != 0 && procCreateEventW != nil {
		r.waitStopEv, _, _ = procCreateEventW.Call(0, 1, 0, 0)
	}
	r.swapGen++
	r.acquireSwapBuffers(w, h)
	return r.ensureDepthBuffer(w, h)
}

func (r *Renderer) completedFenceVal() uint64 {
	if r == nil || r.fence == 0 {
		return 0
	}
	return uint64(com1(r.fence, slotFenceGetCompletedValue))
}

func (r *Renderer) retireTex(ts ...gpuTex) {
	if r != nil && r.store != nil {
		fv := r.fenceSeq.Load()
		if r.hasPendingSubmit {
			fv++
		}
		r.store.retireTexAt(fv, ts...)
	}
}

func (r *Renderer) retireTexPool(pool *[]*gpuTex) {
	for _, t := range *pool {
		if t != nil && t.res != 0 {
			r.retireTex(*t)
		}
	}
	*pool = (*pool)[:0]
}

func (r *Renderer) releaseTexPool(pool *[]*gpuTex) {
	for _, t := range *pool {
		if t != nil {
			releaseCOM(t.res)
		}
	}
	*pool = nil
}

func (r *Renderer) FrameFenceState() (uint64, uint64, uint64, bool) {
	return r.renderGen.Load(), r.lastSubmittedFence.Load(), r.completedFenceVal(), !r.destroyed.Load()
}
func (r *Renderer) setRenderBusy(busy bool) {
	if r != nil && (r.renderGen.Load()&1 == 1) != busy {
		r.renderGen.Add(1)
	}
}
func (r *Renderer) completeLastTexReg() {
	if r.lastTexReg != nil {
		if f := r.lastSubmittedFence.Load(); f > 0 {
			r.lastTexReg.CompleteFence(f)
		}
	}
}

func (r *Renderer) acquireSwapBuffers(w, h int) {
	for i := range swapBufferCount {
		releaseCOM(r.swapBufs[i].res)
		var buf uintptr
		if !failed(com4(r.swapChain, slotSwapGetBuffer, uintptr(i), uintptr(unsafe.Pointer(&iidID3D12Resource)), uintptr(unsafe.Pointer(&buf)))) && buf != 0 {
			rtv := r.swapBufs[i].rtvIdx
			if rtv == 0 {
				rtv = r.rtvPool.allocStatic()
				if rtv == invalidDescIdx {
					releaseCOM(buf)
					continue
				}
			}
			createTexRTV(r.dev.dev, buf, r.pixelFmt, r.rtvPool.cpuAt(rtv))
			r.swapBufs[i] = gpuTex{res: buf, rtvIdx: rtv, w: w, h: h, fmt: r.pixelFmt, curState: d3d12ResStatePresent, curLayout: d3d12BarrierLayoutPresent}
		}
	}
}

func (r *Renderer) ensureDepthBuffer(w, h int) error {
	if r.depthTex.res != 0 && r.depthTex.w == w && r.depthTex.h == h {
		return nil
	}
	r.retireTex(r.depthTex)
	r.depthTex = gpuTex{}
	t := createTex2D(r.dev.dev, nil, nil, dxgiFormatD32Float, w, h, d3d12ResFlagAllowDepthStencil|d3d12ResFlagDenyShaderResource, d3d12ResStateDepthWrite, d3d12BarrierLayoutDepthWrite, false, 0)
	if t.res == 0 {
		return fmt.Errorf("d3d12: failed to create %dx%d depth buffer", w, h)
	}
	if r.depthDSV == 0 {
		dsv := r.dsvPool.allocStatic()
		if dsv == invalidDescIdx {
			releaseCOM(t.res)
			return fmt.Errorf("d3d12: DSV descriptor pool exhausted")
		}
		r.depthDSV = dsv
	}
	dsvDesc := d3d12DSVDesc{Format: dxgiFormatD32Float, ViewDimension: d3d12DSVDimTexture2D}
	com4(r.dev.dev, slotDevCreateDepthStencilView, t.res, uintptr(unsafe.Pointer(&dsvDesc)), r.dsvPool.cpuAt(r.depthDSV))
	r.depthTex = t
	return nil
}

func (r *Renderer) Caps() gpu.Caps {
	return gpu.Caps{
		Backend: gpu.BackendD3D12, UnifiedMemory: r.dev != nil && r.dev.isUMA, PartialDamage: true,
		BackdropBlur: true, NativeCompositor: true, WideGamut: r.wideGam, ExternalTexture: true, ExternalYCbCr: true,
		SubtreeExport: true, CustomShaders: true, SupportsComputeROIBlur: true,
		IMRScratchBudgetBytes: r.cal.IMRScratchBudgetBytes, MaxTextureSize: 16384, MaxInFlight: maxInFlight, HardwareMSAA: 1,
	}
}

func (r *Renderer) LastGPUDurationUS() float64 { return r.lastGPUDurationUS }
func (r *Renderer) LastCPUEncodeUS() float64   { return r.lastCPUEncodeUS }
func (r *Renderer) SetMotionActive(a bool) {
	if r != nil {
		r.motionActive = a
	}
}

func (r *Renderer) Ready(wake func()) bool {
	if r == nil || r.isOffscr || r.residency != gpu.ResidencyActive {
		return true
	}
	r.waitMu.Lock()
	if r.waitClosed || r.waitableObj == 0 || r.waitTokenHeld {
		r.waitMu.Unlock()
		return true
	}
	obj, stopEv := r.waitableObj, r.waitStopEv
	res, _, _ := procWaitForSingleObject.Call(obj, 0)
	if res == 0 {
		r.waitTokenHeld = true
		r.waitMu.Unlock()
		return true
	}
	if wake != nil && !r.waitPending {
		r.waitPending = true
		r.waitWG.Add(1)
		go func() {
			defer r.waitWG.Done()
			gotToken := false
			if stopEv != 0 && procWaitForMultipleObjects != nil {
				handles := [2]uintptr{stopEv, obj}
				wres, _, _ := procWaitForMultipleObjects.Call(2, uintptr(unsafe.Pointer(&handles[0])), 0, 16)
				runtime.KeepAlive(handles)
				if wres == 0 {
					r.waitMu.Lock()
					r.waitPending = false
					r.waitMu.Unlock()
					return
				}
				gotToken = wres == 1
			} else {
				wres, _, _ := procWaitForSingleObject.Call(obj, 16)
				gotToken = wres == 0
			}
			r.waitMu.Lock()
			r.waitPending = false
			if gotToken {
				r.waitTokenHeld = true
			}
			closed := r.waitClosed
			r.waitMu.Unlock()
			if !closed {
				wake()
			}
		}()
	}
	r.waitMu.Unlock()
	return false
}

func (r *Renderer) BufferAge() uint32 {
	if r.needFullFrame {
		return 0
	}
	if r.isOffscr {
		if r.offscreenRendered && r.offscreenTex.res != 0 {
			return 1
		}
		return 0
	}
	if r.swapChain == 0 {
		return 0
	}
	idx := uint32(com1(r.swapChain, slotSwapGetCurrentBackBufferIndex))
	if int(idx) >= len(r.seenSeq) {
		return 0
	}
	curSeq := r.frameSeq.Load()
	if r.seenGen[idx] == r.swapGen && r.seenSeq[idx] != 0 && r.seenSeq[idx] <= curSeq {
		age := uint32(curSeq-r.seenSeq[idx]) + 1
		if age <= maxTrackedSwapBufs {
			return age
		}
	}
	return 0
}

func (r *Renderer) Resize(width, height int, scale float32) error {
	width, height = max(width, 1), max(height, 1)
	scaleChanged := scale > 0 && scale != r.scale
	if scale > 0 {
		r.scale = scale
	}
	sameSize := width == r.width && height == r.height && (!r.isOffscr || r.offscreenTex.res != 0)
	if sameSize && !scaleChanged {
		return nil
	}
	r.abortFrame()
	r.waitAllInFlight()
	r.completeLastTexReg()
	r.store.drainRetired(0, true)
	r.dev.psoRetirer.Drain(false, releaseCOM)
	r.width, r.height, r.needFullFrame, r.offscreenRendered = width, height, true, false
	r.seenGen, r.seenSeq = [swapBufferCount]uint64{}, [swapBufferCount]uint64{}
	if err := r.ensureDepthBuffer(width, height); err != nil {
		return err
	}
	r.retireTex(r.dstCopyTex, r.swapCopyTex, r.blurPingTex, r.customBackTex)
	r.dstCopyTex, r.swapCopyTex, r.blurPingTex, r.customBackTex = gpuTex{}, gpuTex{}, gpuTex{}, gpuTex{}
	r.retireTexPool(&r.blurPool)
	r.retireTexPool(&r.perGroupPool)
	r.store.drainRetired(0, true)
	if r.isOffscr {
		r.retireTex(r.offscreenTex)
		r.offscreenTex = gpuTex{}
		r.store.drainRetired(0, true)
		r.offscreenTex = createTex2D(r.dev.dev, r.cpuSRVPool, r.rtvPool, r.pixelFmt, width, height, d3d12ResFlagAllowRenderTarget, d3d12ResStateCommon, d3d12BarrierLayoutCommon, true, d3d12DefaultCompMap4)
		if r.offscreenTex.res == 0 {
			return fmt.Errorf("d3d12: offscreen target %dx%d creation failed", width, height)
		}
		return nil
	}
	if r.swapChain != 0 {
		r.waitMu.Lock()
		r.waitTokenHeld = false
		r.waitMu.Unlock()
		for i := range swapBufferCount {
			releaseCOM(r.swapBufs[i].res)
			r.swapBufs[i].res = 0
		}
		if hr := com6(r.swapChain, slotSwapResizeBuffers, swapBufferCount, uintptr(width), uintptr(height), uintptr(r.pixelFmt), uintptr(r.swapFlags)); failed(hr) {
			if uint32(hr) == dxgiErrDeviceRemoved || uint32(hr) == dxgiErrDeviceReset {
				r.dev.MarkLost()
				return gpu.ErrDeviceLost
			}
			return hrErr("IDXGISwapChain::ResizeBuffers", hr)
		}
		r.swapGen++
		r.acquireSwapBuffers(width, height)
	}
	return nil
}

func (r *Renderer) SetResidency(tier gpu.ResidencyTier) {
	r.residency = tier
	if tier != gpu.ResidencyActive {
		r.waitAllInFlight()
		r.store.drainRetired(0, true)
		r.dev.psoRetirer.Drain(false, releaseCOM)
		if tier >= gpu.ResidencyTier1B {
			r.store.retireTex(r.scratchTex, r.dstCopyTex, r.swapCopyTex, r.blurPingTex, r.customBackTex)
			r.scratchTex, r.dstCopyTex, r.swapCopyTex, r.blurPingTex, r.customBackTex = gpuTex{}, gpuTex{}, gpuTex{}, gpuTex{}, gpuTex{}
			r.retireTexPool(&r.blurPool)
			r.retireTexPool(&r.perGroupPool)
			r.store.drainRetired(0, true)
		}
	}
}

func (r *Renderer) waitAllInFlight() {
	for i := range maxInFlight {
		waitFence(r.fence, r.slots[i].fenceVal)
		r.slots[i].fenceVal = 0
	}
}

// ResetSession implements gpu.SessionResetter for Process B reload transitions.
func (r *Renderer) ResetSession() {
	if r == nil {
		return
	}
	r.abortFrame()
	r.waitAllInFlight()
	r.completeLastTexReg()
	r.needFullFrame, r.firstSent, r.offscreenRendered, r.lastTexReg = true, false, false, nil
	r.seenGen, r.seenSeq = [swapBufferCount]uint64{}, [swapBufferCount]uint64{}
	r.sceneUpload.Reset()
	for i := range r.slots {
		r.slots[i].upload.Invalidate()
		if r.slots[i].texSlotMap.ptr != nil && len(r.slots[i].texSlotClear) > 0 {
			sm := unsafe.Slice((*uint16)(r.slots[i].texSlotMap.ptr), 65536)
			for _, k := range r.slots[i].texSlotClear {
				sm[k] = 0
			}
			r.slots[i].texSlotClear = r.slots[i].texSlotClear[:0]
		}
	}
	r.atlasSync.Reset()
	if r.store != nil {
		r.store.retireTex(r.scratchTex, r.dstCopyTex, r.swapCopyTex, r.blurPingTex, r.customBackTex)
		r.scratchTex, r.dstCopyTex, r.swapCopyTex, r.blurPingTex, r.customBackTex = gpuTex{}, gpuTex{}, gpuTex{}, gpuTex{}, gpuTex{}
		r.retireTexPool(&r.blurPool)
		r.retireTexPool(&r.perGroupPool)
		for k := range r.store.atlasPages {
			for p := range r.store.atlasPages[k] {
				r.store.retireTex(r.store.atlasPages[k][p].tex)
				r.store.atlasPages[k][p] = gpuAtlasPage{}
			}
		}
		for _, img := range r.store.images {
			r.store.retireTex(img.tex)
		}
		for _, ext := range r.store.extImages {
			r.store.retireExtTex(ext)
		}
		clear(r.store.images)
		clear(r.store.extImages)
		r.store.drainRetired(0, true)
		r.store.lastEvictEpoch, r.store.lastExtEvictEpoch = 0, 0
	}
}

func (r *Renderer) Present() error {
	if !r.hasPendingSubmit {
		return nil
	}
	r.hasPendingSubmit = false
	slot := &r.slots[r.curSlot]
	if hr := com1(r.cl, slotCLClose); failed(hr) {
		r.setRenderBusy(false)
		return hrErr("CommandList::Close", hr)
	}
	for _, wf := range r.waitFences {
		if wf.fence != 0 && wf.val != 0 {
			_ = com3(r.dev.queue, slotQueueWait, wf.fence, uintptr(wf.val))
		}
	}
	r.waitFences = r.waitFences[:0]
	com3(r.dev.queue, slotQueueExecuteCommandLists, 1, uintptr(unsafe.Pointer(&r.cl)))
	slot.fenceVal = r.fenceSeq.Add(1)
	_ = com3(r.dev.queue, slotQueueSignal, r.fence, uintptr(slot.fenceVal))
	r.lastSubmittedFence.Store(slot.fenceVal)
	r.setRenderBusy(false)
	if r.pendingExportSigVal != 0 && r.sharedFence != 0 {
		_ = com3(r.dev.queue, slotQueueSignal, r.sharedFence, uintptr(r.pendingExportSigVal))
		r.pendingExportSigVal = 0
	}

	var presentErr error
	if r.isOffscr {
		waitFence(r.fence, slot.fenceVal)
	} else if r.swapChain != 0 {
		r.waitMu.Lock()
		r.waitTokenHeld = false
		r.waitMu.Unlock()
		t0 := time.Now()
		uncapped := os.Getenv("ETCH_UNCAPPED") == "1"
		if uncapped && (r.swapFlags&dxgiSwapChainFlagAllowTearing) != 0 {
			hr := com3(r.swapChain, slotSwapPresent, 0, dxgiPresentAllowTearing)
			if failed(hr) {
				presentErr = r.mapPresentErr(hr)
			}
		} else {
			var hr uintptr
			for retry := 0; retry < 16; retry++ {
				hr = com3(r.swapChain, slotSwapPresent, 0, dxgiPresentDoNotWait)
				if uint32(hr) != dxgiErrWasStillDrawing {
					break
				}
				time.Sleep(time.Millisecond)
			}
			if uint32(hr) == dxgiErrWasStillDrawing {
				hr = com3(r.swapChain, slotSwapPresent, 1, 0)
			}
			if failed(hr) {
				presentErr = r.mapPresentErr(hr)
			}
		}
		_ = t0
	}
	r.curSlot = (r.curSlot + 1) % maxInFlight
	if r.host != nil && !r.firstSent {
		r.firstSent = true
		r.host.FirstFrame()
	}
	return presentErr
}

func (r *Renderer) mapPresentErr(hr uintptr) error {
	code := uint32(hr)
	if code == dxgiErrDeviceRemoved || code == dxgiErrDeviceReset {
		r.dev.MarkLost()
		return gpu.ErrDeviceLost
	}
	if code == dxgiErrWasStillDrawing {
		return gpu.ErrFrameSkipped
	}
	return hrErr("IDXGISwapChain::Present", hr)
}

func (r *Renderer) ExportOffscreenTexture() (gpu.ExternalTextureDesc, bool) {
	if r == nil || !r.isOffscr || r.offscreenTex.sharedHandle == 0 {
		return gpu.ExternalTextureDesc{}, false
	}
	f := gpu.TexFormatRGBA8Premul
	if r.pixelFmt == dxgiFormatB8G8R8A8Unorm {
		f = gpu.TexFormatBGRA8Premul
	}
	return gpu.ExternalTextureDesc{
		Kind: gpu.ExternalHandleDXGIShared, Width: r.width, Height: r.height,
		Format: f, Premultiplied: true, BackendHint: gpu.BackendD3D12,
		Handle: r.offscreenTex.sharedHandle,
	}, true
}

func (r *Renderer) ExportPassTexture(exportID uint16) (gpu.ExternalTextureDesc, bool) {
	if r == nil || exportID == 0 || r.exportRTs[exportID] == nil {
		return gpu.ExternalTextureDesc{}, false
	}
	ert := r.exportRTs[exportID]
	if ert.tex.sharedHandle == 0 {
		return gpu.ExternalTextureDesc{}, false
	}
	return gpu.ExternalTextureDesc{
		Kind: gpu.ExternalHandleDXGIShared, Width: ert.tex.w, Height: ert.tex.h,
		Format: gpu.TexFormatBGRA8Premul, Premultiplied: true, BackendHint: gpu.BackendD3D12,
		Handle: ert.tex.sharedHandle, SyncFence: r.sharedFenceHandle, SyncValue: ert.signalVal,
	}, true
}

func (r *Renderer) ReadbackExportPass(exportID uint16, dst []byte) (int, int, int, bool) {
	if r == nil || exportID == 0 || r.exportRTs[exportID] == nil {
		return 0, 0, 0, false
	}
	ert := r.exportRTs[exportID]
	return r.readbackTex(&ert.tex, true, dst)
}

func (r *Renderer) Readback(dst []byte) (int, int, int, bool) {
	if r == nil || !r.isOffscr {
		return 0, 0, 0, false
	}
	return r.readbackTex(&r.offscreenTex, r.pixelFmt == dxgiFormatB8G8R8A8Unorm, dst)
}

func (r *Renderer) readbackTex(t *gpuTex, swapRB bool, dst []byte) (int, int, int, bool) {
	if t == nil || t.res == 0 || t.w <= 0 || t.h <= 0 {
		return 0, 0, 0, false
	}
	stride, need := t.w*4, t.w*4*t.h
	if len(dst) < need {
		return stride, t.w, t.h, false
	}
	if r.hasPendingSubmit {
		_ = r.Present()
	}
	r.waitAllInFlight()
	rowPitch := (stride + 255) &^ 255
	totBytes := uint64(rowPitch * t.h)
	if r.readbackBuf.res == 0 || r.readbackBuf.capBytes < totBytes {
		r.readbackBuf.destroy()
		res, ptr, err := createBufferResource(r.dev.dev, d3d12HeapTypeReadback, d3d12ResFlagNone, d3d12ResStateCopyDest, totBytes)
		if err != nil {
			return stride, t.w, t.h, false
		}
		r.readbackBuf = gpuBuf{res: res, ptr: ptr, capBytes: totBytes}
	}
	slot := &r.slots[r.curSlot]
	_ = com1(slot.alloc, slotAllocReset)
	_ = com3(r.cl, slotCLReset, slot.alloc, 0)
	prevState, prevLayout := t.curState, t.curLayout
	r.transitionTex(t, d3d12ResStateCopySource, d3d12BarrierLayoutCopySource, d3d12BarrierSyncCopy, d3d12BarrierAccessCopySource)
	srcLoc := d3d12TextureCopyLocation{Resource: t.res, Type: 0}
	dstLoc := d3d12TextureCopyLocation{
		Resource: r.readbackBuf.res, Type: 1,
		Placed: d3d12PlacedSubresourceFootprint{Format: t.fmt, Width: uint32(t.w), Height: uint32(t.h), Depth: 1, RowPitch: uint32(rowPitch)},
	}
	com7(r.cl, slotCLCopyTextureRegion, uintptr(unsafe.Pointer(&dstLoc)), 0, 0, 0, uintptr(unsafe.Pointer(&srcLoc)), 0)
	r.transitionTex(t, prevState, prevLayout, d3d12BarrierSyncAll, d3d12BarrierAccessCommon)
	_ = com1(r.cl, slotCLClose)
	com3(r.dev.queue, slotQueueExecuteCommandLists, 1, uintptr(unsafe.Pointer(&r.cl)))
	fv := r.fenceSeq.Add(1)
	_ = com3(r.dev.queue, slotQueueSignal, r.fence, uintptr(fv))
	waitFence(r.fence, fv)
	src := unsafe.Slice((*byte)(r.readbackBuf.ptr), totBytes)
	for y := range t.h {
		copy(dst[y*stride:(y+1)*stride], src[y*rowPitch:y*rowPitch+stride])
	}
	if swapRB {
		for i := 0; i+3 < need; i += 4 {
			dst[i], dst[i+2] = dst[i+2], dst[i]
		}
	}
	return stride, t.w, t.h, true
}

func (r *Renderer) Destroy() {
	if r == nil {
		return
	}
	r.waitMu.Lock()
	r.waitClosed = true
	stopEv := r.waitStopEv
	r.waitMu.Unlock()
	if stopEv != 0 && procSetEvent != nil {
		procSetEvent.Call(stopEv)
	}
	r.waitWG.Wait()
	if stopEv != 0 {
		procCloseHandle.Call(stopEv)
		r.waitStopEv = 0
	}
	r.abortFrame()
	r.waitAllInFlight()
	r.completeLastTexReg()
	r.lastTexReg = nil
	r.destroyed.Store(true)
	if r.dev != nil {
		r.dev.psoRetirer.Unregister(r, releaseCOM)
	}
	for i := range swapBufferCount {
		releaseCOM(r.swapBufs[i].res)
		r.swapBufs[i] = gpuTex{}
	}
	for _, tp := range [7]*gpuTex{&r.offscreenTex, &r.depthTex, &r.scratchTex, &r.dstCopyTex, &r.swapCopyTex, &r.blurPingTex, &r.customBackTex} {
		if tp.sharedHandle != 0 {
			procCloseHandle.Call(tp.sharedHandle)
		}
		releaseCOM(tp.res)
		*tp = gpuTex{}
	}
	r.releaseTexPool(&r.blurPool)
	r.releaseTexPool(&r.perGroupPool)
	for _, ert := range r.exportRTs {
		if ert.tex.sharedHandle != 0 {
			procCloseHandle.Call(ert.tex.sharedHandle)
		}
		releaseCOM(ert.tex.res)
	}
	clear(r.exportRTs)
	r.readbackBuf.destroy()
	if r.store != nil {
		r.store.destroy()
	}
	for i := range r.slots {
		r.slots[i].destroy()
	}
	if r.sharedFenceHandle != 0 {
		procCloseHandle.Call(r.sharedFenceHandle)
		r.sharedFenceHandle = 0
	}
	for _, p := range [10]*uintptr{&r.sharedFence, &r.fence, &r.cl7, &r.cl4, &r.cl, &r.waitableObj, &r.swapChain, &r.dcompVis, &r.dcompTgt, &r.dcompDev} {
		if *p == r.waitableObj && *p != 0 {
			procCloseHandle.Call(*p)
		} else {
			releaseCOM(*p)
		}
		*p = 0
	}
	if r.srvPool != nil {
		r.srvPool.destroy()
	}
	if r.cpuSRVPool != nil {
		r.cpuSRVPool.destroy()
	}
	if r.rtvPool != nil {
		r.rtvPool.destroy()
	}
	if r.dsvPool != nil {
		r.dsvPool.destroy()
	}
}
