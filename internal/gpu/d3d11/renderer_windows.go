//go:build windows

package d3d11

import (
	"fmt"
	"image"
	"math"
	"os"
	"sync/atomic"
	"time"
	"unsafe"

	"github.com/ekesti/etch/internal/gpu"
	"github.com/ekesti/etch/internal/platform"
	"github.com/ekesti/etch/internal/scene"
)

const (
	blurPyramidLevels   = 3
	swapChainBufCount   = 2
	maxSwapChainLatency = 1
)

type blurMip struct {
	tex uintptr
	rtv uintptr
	srv uintptr
	w   int
	h   int
}

// Renderer executes compiled scene.FramePlan command streams on Windows via
// Direct3D 11, supporting DXGI 1.2/1.3 flip-sequential swap chains, optional
// DirectComposition presentation, D3D11.1+ ClearView/DiscardView/NO_OVERWRITE,
// DXGI 1.5 OfferResources1/ReclaimResources1, and headless RGBA8 readback.
type Renderer struct {
	dev *Device

	isOffscreen bool
	host        platform.RenderHost
	composed    bool
	hwnd        uintptr
	pixelFmt    uint32

	width  int
	height int
	scale  float32

	// DXGI / DirectComposition live presentation objects.
	swapChain1  uintptr
	swapChain2  uintptr
	waitableObj uintptr
	dcompDev    uintptr
	dcompTarget uintptr
	dcompVisual uintptr

	// Active color target (swap chain backbuffer or offscreen texture).
	targetTex uintptr
	targetRTV uintptr
	targetSRV uintptr

	// Fallback blur source texture when swap chain backbuffer forbids SRV creation.
	blurSrcTex uintptr
	blurSrcSRV uintptr

	// Offscreen CPU-readable staging texture for Readback.
	readbackTex uintptr

	// Depth-stencil texture & view for ClipStencil passes.
	stencilTex uintptr
	stencilDSV uintptr

	// Transient B5 Dual-Kawase backdrop blur mip pyramid.
	blurMips [blurPyramidLevels]blurMip

	slabs     slabStore
	store     *textureStore
	atlasSync gpu.AtlasSync

	frameSeq  atomic.Uint64
	residency platform.ResidencyTier

	// Per-frame transient encoding state (heap-owned inside Renderer -> 0 allocs).
	dirtyScratch   [32]image.Rectangle
	dirtyRects     []image.Rectangle
	presentScratch [32]D3D11_RECT
	presentParams  DXGI_PRESENT_PARAMETERS
	fu             FrameUniforms
	bu             BlurUniforms
	clearZero      [4]float32
	vpScratch      D3D11_VIEWPORT
	scissorScratch D3D11_RECT
	srvScratch     uintptr
	nullSRV        uintptr
	rtvScratch     uintptr
	vbScratch      uintptr
	vbStride       uint32
	vbOffset       uint32
	vsCBScratch    uintptr
	psCBs          [2]uintptr
	vsSRVs        [2]uintptr
	psSRVs        [5]uintptr
	samplers      [2]uintptr
	mappedScratch D3D11_MAPPED_SUBRESOURCE
	blurSrcBox    D3D11_BOX

	resizeErr        error
	minimized        bool
	fullDamage       bool
	frameEncoded     bool
	waitedFrame      bool
	fullFramesNeeded int
	firstSent        bool
	purgeableAmt     uint64
}

var (
	_ gpu.Renderer         = (*Renderer)(nil)
	_ gpu.ReadbackRenderer = (*Renderer)(nil)
)

// NewRenderer creates a D3D11 Renderer bound to host's HWND, using
// DirectComposition with premultiplied alpha when host.Native().Composed is true
// or a flip-sequential HWND swap chain otherwise.
func NewRenderer(dev *Device, host platform.RenderHost) (*Renderer, error) {
	if dev == nil {
		var err error
		dev, err = SharedDevice()
		if err != nil {
			return nil, err
		}
	}
	if host == nil {
		return nil, fmt.Errorf("d3d11: RenderHost is nil")
	}
	nat := host.Native()
	if nat.HWND == 0 {
		return nil, fmt.Errorf("d3d11: RenderHost does not expose an HWND")
	}

	w, h, scale := host.Size()
	if scale <= 0 {
		scale = 1
	}
	physW := max(int(math.Round(w*scale)), 1)
	physH := max(int(math.Round(h*scale)), 1)

	var dcompDev uintptr
	if nat.Composed {
		var err error
		dcompDev, err = dev.acquireDCompDevice()
		if err != nil {
			return nil, err
		}
	}

	dev.lockCtx()
	wasLost := dev.lost.Load()
	if dev.closed.Load() || dev.IsLost() {
		err := dev.lostError()
		dev.unlockCtx()
		comRelease(dcompDev)
		return nil, err
	}
	slabs, err := newSlabStore(dev)
	if err != nil {
		newlyLost := !wasLost && dev.lost.Load()
		if newlyLost || dev.IsLost() {
			err = dev.lostError()
		}
		dev.unlockCtx()
		comRelease(dcompDev)
		if newlyLost {
			dev.onDeviceLost()
		}
		return nil, err
	}

	r := &Renderer{
		dev:              dev,
		isOffscreen:      false,
		host:             host,
		composed:         nat.Composed,
		hwnd:             nat.HWND,
		dcompDev:         dcompDev,
		pixelFmt:         dxgiFormatB8G8R8A8Unorm,
		width:            physW,
		height:           physH,
		scale:            float32(scale),
		minimized:        w <= 0 || h <= 0,
		slabs:            slabs,
		store:            newTextureStore(dev),
		fullFramesNeeded: swapChainBufCount,
	}
	r.dirtyRects = r.dirtyScratch[:0]

	if err := r.initSwapChain(); err != nil {
		newlyLost := !wasLost && dev.lost.Load()
		dev.unlockCtx()
		if newlyLost {
			dev.onDeviceLost()
		}
		r.Destroy()
		return nil, err
	}
	if err := r.createTargetViews(); err != nil {
		newlyLost := !wasLost && dev.lost.Load()
		if newlyLost || dev.IsLost() {
			err = dev.lostError()
		}
		dev.unlockCtx()
		if newlyLost {
			dev.onDeviceLost()
		}
		r.Destroy()
		return nil, err
	}
	dev.unlockCtx()
	return r, nil
}

// NewOffscreenRenderer creates a headless D3D11 Renderer backed by a persistent
// RGBA8_UNORM texture with staging Readback support.
func NewOffscreenRenderer(dev *Device, width, height int, scale float32) (*Renderer, error) {
	if dev == nil {
		var err error
		dev, err = SharedDevice()
		if err != nil {
			return nil, err
		}
	}
	if width <= 0 {
		width = 1
	}
	if height <= 0 {
		height = 1
	}
	if scale <= 0 {
		scale = 1
	}

	dev.lockCtx()
	wasLost := dev.lost.Load()
	if dev.closed.Load() || dev.IsLost() {
		err := dev.lostError()
		dev.unlockCtx()
		return nil, err
	}
	slabs, err := newSlabStore(dev)
	if err != nil {
		newlyLost := !wasLost && dev.lost.Load()
		if newlyLost || dev.IsLost() {
			err = dev.lostError()
		}
		dev.unlockCtx()
		if newlyLost {
			dev.onDeviceLost()
		}
		return nil, err
	}

	r := &Renderer{
		dev:              dev,
		isOffscreen:      true,
		pixelFmt:         dxgiFormatR8G8R8A8Unorm,
		width:            width,
		height:           height,
		scale:            scale,
		slabs:            slabs,
		store:            newTextureStore(dev),
		fullFramesNeeded: 1,
	}
	r.dirtyRects = r.dirtyScratch[:0]

	if err := r.createTargetViews(); err != nil {
		newlyLost := !wasLost && dev.lost.Load()
		if newlyLost || dev.IsLost() {
			err = dev.lostError()
		}
		dev.unlockCtx()
		if newlyLost {
			dev.onDeviceLost()
		}
		r.Destroy()
		return nil, err
	}
	dev.unlockCtx()
	return r, nil
}

func (r *Renderer) initSwapChain() error {
	alphaMode := uint32(dxgiAlphaModeIgnore)
	if r.composed {
		alphaMode = dxgiAlphaModePremultiplied
	}
	desc := DXGI_SWAP_CHAIN_DESC1{
		Width:       uint32(r.width),
		Height:      uint32(r.height),
		Format:      r.pixelFmt,
		SampleDesc:  DXGI_SAMPLE_DESC{Count: 1, Quality: 0},
		BufferUsage: dxgiUsageRenderTargetOutput | dxgiUsageShaderInput,
		BufferCount: swapChainBufCount,
		Scaling:     dxgiScalingStretch,
		SwapEffect:  dxgiSwapEffectFlipSequential,
		AlphaMode:   alphaMode,
		Flags:       dxgiSwapChainFlagFrameLatencyWaitableObject,
	}

	var sc1 uintptr
	if r.composed {
		if r.dcompDev == 0 {
			return fmt.Errorf("d3d11: DirectComposition device unavailable")
		}

		hr := comCall4(
			r.dev.dxgiFactory2,
			vtblIDXGIFactory2CreateSwapChainForComposition,
			r.dev.d3dDev,
			uintptr(unsafe.Pointer(&desc)),
			0,
			uintptr(unsafe.Pointer(&sc1)),
		)
		if comFailed(hr) || sc1 == 0 {
			return hresultErr("CreateSwapChainForComposition", hr)
		}
		r.swapChain1 = sc1

		if hr := comCall3(r.dcompDev, vtblIDCompositionDeviceCreateTargetForHwnd, r.hwnd, 1, uintptr(unsafe.Pointer(&r.dcompTarget))); comFailed(hr) {
			return hresultErr("IDCompositionDevice::CreateTargetForHwnd", hr)
		}
		if hr := comCall1(r.dcompDev, vtblIDCompositionDeviceCreateVisual, uintptr(unsafe.Pointer(&r.dcompVisual))); comFailed(hr) {
			return hresultErr("IDCompositionDevice::CreateVisual", hr)
		}
		if hr := comCall1(r.dcompVisual, vtblIDCompositionVisualSetContent, r.swapChain1); comFailed(hr) {
			return hresultErr("IDCompositionVisual::SetContent", hr)
		}
		if hr := comCall1(r.dcompTarget, vtblIDCompositionTargetSetRoot, r.dcompVisual); comFailed(hr) {
			return hresultErr("IDCompositionTarget::SetRoot", hr)
		}
		if hr := comCall0(r.dcompDev, vtblIDCompositionDeviceCommit); comFailed(hr) {
			return hresultErr("IDCompositionDevice::Commit", hr)
		}
	} else {
		hr := comCall6(
			r.dev.dxgiFactory2,
			vtblIDXGIFactory2CreateSwapChainForHwnd,
			r.dev.d3dDev,
			r.hwnd,
			uintptr(unsafe.Pointer(&desc)),
			0,
			0,
			uintptr(unsafe.Pointer(&sc1)),
		)
		if comFailed(hr) || sc1 == 0 {
			return hresultErr("CreateSwapChainForHwnd", hr)
		}
		r.swapChain1 = sc1
		comCall2(r.dev.dxgiFactory2, vtblIDXGIFactoryMakeWindowAssociation, r.hwnd, dxgiMWANoAltEnter)
	}

	r.swapChain2 = comQueryInterface(r.swapChain1, &IID_IDXGISwapChain2)
	if r.swapChain2 != 0 {
		comCall1(r.swapChain2, vtblIDXGISwapChain2SetMaximumFrameLatency, maxSwapChainLatency)
		r.waitableObj = comCall0(r.swapChain2, vtblIDXGISwapChain2GetFrameLatencyWaitableObject)
	}
	return nil
}

// Caps reports capabilities of the Direct3D 11 backend.
func (r *Renderer) Caps() gpu.Caps {
	return gpu.Caps{
		Backend:           gpu.BackendD3D11,
		UnifiedMemory:     r.dev != nil && r.dev.unifiedMemory,
		PartialDamage:     true,
		SubpixelText:      true,
		MemorylessStencil: false,
		BackdropBlur:      true,
		NativeCompositor:  r.composed,
		WideGamut:         false,
		MaxTextureSize:    16384,
		MaxInFlight:       swapChainBufCount,
		HardwareMSAA:      1,
	}
}

// BufferAge reports the age of the current swapchain or offscreen target.
func (r *Renderer) BufferAge() int {
	if r == nil || r.dev == nil {
		return 0
	}
	r.dev.lockCtx()
	defer r.dev.unlockCtx()
	if r.dev.closed.Load() || r.dev.IsLost() || r.resizeErr != nil || r.minimized || r.targetRTV == 0 {
		return 0
	}
	if r.fullFramesNeeded > 0 {
		return 0
	}
	if r.isOffscreen {
		return 1
	}
	return swapChainBufCount
}

// Resize updates render target dimensions and recreates size-dependent attachments.
func (r *Renderer) Resize(width, height int, scale float32) error {
	if r == nil || r.dev == nil {
		return gpu.ErrDeviceLost
	}
	r.dev.lockCtx()
	err, newlyLost := r.resizeLocked(width, height, scale)
	r.dev.unlockCtx()
	if newlyLost {
		r.dev.onDeviceLost()
	}
	return err
}

func (r *Renderer) resizeLocked(width, height int, scale float32) (err error, newlyLost bool) {
	if r.dev.closed.Load() {
		return fmt.Errorf("%w: device is closed", gpu.ErrDeviceLost), false
	}
	if r.dev.IsLost() {
		return r.dev.lostError(), false
	}
	if scale > 0 {
		r.scale = scale
	}
	if width <= 0 || height <= 0 {
		r.minimized = true
		r.frameEncoded = false
		return nil, false
	}
	r.minimized = false
	if width == r.width && height == r.height && r.targetRTV != 0 && r.resizeErr == nil {
		return nil, false
	}

	r.frameEncoded = false
	r.resetFullFramesNeeded()
	r.width = width
	r.height = height
	r.resizeErr = nil
	r.releaseTargetViews()
	r.releaseBlurPyramid()
	r.releaseStencil()
	comRelease(r.readbackTex)
	r.readbackTex = 0

	wasLost := r.dev.lost.Load()
	if !r.isOffscreen && r.swapChain1 != 0 {
		// Unbind all views and flush before ResizeBuffers as required by DXGI.
		if r.dev.d3dCtx != 0 && !r.dev.closed.Load() {
			comCall0(r.dev.d3dCtx, vtblID3D11DeviceContextClearState)
			comCall0(r.dev.d3dCtx, vtblID3D11DeviceContextFlush)
		}
		hr := comCall5(
			r.swapChain1,
			vtblIDXGISwapChainResizeBuffers,
			0,
			uintptr(width),
			uintptr(height),
			dxgiFormatUnknown,
			dxgiSwapChainFlagFrameLatencyWaitableObject,
		)
		if comFailed(hr) {
			if IsDeviceRemoved(hr) {
				r.dev.markLostLocked()
			}
			r.resizeErr = hresultErr("IDXGISwapChain::ResizeBuffers", hr)
			newlyLost = !wasLost && r.dev.lost.Load()
			err = r.resizeErr
			if newlyLost || r.dev.lost.Load() {
				err = r.dev.lostError()
			}
			return err, newlyLost
		}
	}
	if err := r.createTargetViews(); err != nil {
		r.resizeErr = err
	}
	newlyLost = !wasLost && r.dev.lost.Load()
	err = r.resizeErr
	if newlyLost || (err != nil && r.dev.lost.Load()) {
		err = r.dev.lostError()
	}
	return err, newlyLost
}

// SetResidency trims transient GPU resources according to tier, offers/reclaims
// DXGI 1.5 atlas surfaces on Hidden<->Active transitions, and invokes
// IDXGIDevice3::Trim under background/memory pressure.
func (r *Renderer) SetResidency(tier platform.ResidencyTier) {
	if r == nil || r.dev == nil {
		return
	}
	r.dev.lockCtx()
	r.residency = tier
	if tier == platform.ResidencyActive {
		r.reclaimOfferedResourcesLocked()
		r.purgeableAmt = r.store.offeredBytes()
		r.dev.unlockCtx()
		return
	}
	var freed uint64
	if tier >= platform.ResidencyTier1A {
		freed += r.releaseBlurPyramidBytes()
		freed += r.releaseBlurSourceBytes()
	}
	if tier >= platform.ResidencyTier1B {
		freed += r.releaseStencilBytes()
	}
	switch tier {
	case platform.ResidencyTier1B:
		if r.store != nil {
			freed += r.store.releaseColdImages(r.frameSeq.Load(), 60)
		}
	case platform.ResidencyHidden:
		freed += r.releaseReadbackBytes()
		if r.store != nil {
			freed += r.store.releaseAllImages()
			r.store.offerPages(r.dev.dxgiDev4)
		}
		freed += r.slabs.trimBytes()
	case platform.ResidencyLowMemory:
		freed += r.releaseReadbackBytes()
		if r.store != nil {
			freed += r.store.releaseAllImages()
			freed += r.store.releaseAllPages()
		}
		freed += r.slabs.trimBytes()
		r.atlasSync.Reset()
	}
	if r.store != nil {
		r.purgeableAmt = freed + r.store.offeredBytes()
	} else {
		r.purgeableAmt = freed
	}
	r.dev.unlockCtx()

	if tier >= platform.ResidencyTier1B {
		r.dev.Trim()
	}
}

func (r *Renderer) reclaimOfferedResourcesLocked() {
	if r.store == nil || r.dev == nil {
		return
	}
	if r.store.reclaimPages(r.dev.dxgiDev4) {
		r.atlasSync.Reset()
	}
}

func (r *Renderer) resetFullFramesNeeded() {
	if r.isOffscreen {
		r.fullFramesNeeded = 1
	} else {
		r.fullFramesNeeded = swapChainBufCount
	}
}

// Destroy releases all Renderer-owned D3D11, DXGI, and DirectComposition objects.
func (r *Renderer) Destroy() {
	if r == nil {
		return
	}
	if r.dev != nil {
		r.dev.lockCtx()
		if r.dev.d3dCtx != 0 && !r.dev.closed.Load() {
			comCall0(r.dev.d3dCtx, vtblID3D11DeviceContextClearState)
			comCall0(r.dev.d3dCtx, vtblID3D11DeviceContextFlush)
		}
	}
	r.frameEncoded = false
	r.waitedFrame = false
	r.purgeableAmt = 0
	r.releaseTargetViews()
	r.releaseBlurPyramid()
	r.releaseStencil()
	comRelease(r.readbackTex)
	r.readbackTex = 0

	r.slabs.destroy()
	if r.store != nil {
		r.store.destroy()
	}

	if r.waitableObj != 0 {
		procCloseHandle.Call(r.waitableObj)
		r.waitableObj = 0
	}
	if r.dcompDev != 0 {
		if r.dcompVisual != 0 {
			comCall1(r.dcompVisual, vtblIDCompositionVisualSetContent, 0)
		}
		if r.dcompTarget != 0 {
			comCall1(r.dcompTarget, vtblIDCompositionTargetSetRoot, 0)
		}
		comCall0(r.dcompDev, vtblIDCompositionDeviceCommit)
	}
	comRelease(r.dcompVisual)
	r.dcompVisual = 0
	comRelease(r.dcompTarget)
	r.dcompTarget = 0
	comRelease(r.dcompDev)
	r.dcompDev = 0
	comRelease(r.swapChain2)
	r.swapChain2 = 0
	comRelease(r.swapChain1)
	r.swapChain1 = 0

	if r.dev != nil {
		r.dev.unlockCtx()
	}
}

// Render encodes atlas sync, structured buffer uploads, B5 backdrop blur,
// partial-damage ClearView/scissor draw, and stencil-clipped batches.
func (r *Renderer) Render(plan *scene.FramePlan, res gpu.Resources) (gpu.FrameStats, error) {
	start := time.Now()
	var stats gpu.FrameStats
	if r == nil || r.dev == nil {
		return stats, gpu.ErrDeviceLost
	}
	if plan == nil {
		return stats, nil
	}

	// Validate device/viewport state and read wait handle safely under lock, then wait outside ctxMu.
	r.dev.lockCtx()
	if r.dev.closed.Load() {
		r.dev.unlockCtx()
		return stats, fmt.Errorf("%w: device is closed", gpu.ErrDeviceLost)
	}
	if r.dev.IsLost() {
		err := r.dev.lostError()
		r.dev.unlockCtx()
		return stats, err
	}
	if !plan.Viewport.Empty() && (plan.Viewport.Dx() != r.width || plan.Viewport.Dy() != r.height || r.minimized) {
		rerr, newlyLost := r.resizeLocked(plan.Viewport.Dx(), plan.Viewport.Dy(), plan.Scale)
		if newlyLost {
			r.dev.unlockCtx()
			r.dev.onDeviceLost()
			return stats, rerr
		}
		if rerr != nil {
			r.dev.unlockCtx()
			return stats, rerr
		}
	}
	if !r.isOffscreen && r.host != nil {
		if hw, hh, _ := r.host.Size(); hw <= 0 || hh <= 0 {
			r.minimized = true
			r.frameEncoded = false
			r.dev.unlockCtx()
			return stats, gpu.ErrFrameSkipped
		}
	}
	if r.minimized || r.width <= 0 || r.height <= 0 {
		r.frameEncoded = false
		r.dev.unlockCtx()
		return stats, gpu.ErrFrameSkipped
	}
	if r.resizeErr != nil {
		err := r.resizeErr
		r.dev.unlockCtx()
		return stats, err
	}
	scale := plan.Scale
	if scale <= 0 {
		scale = r.scale
	}
	if scale <= 0 {
		scale = 1
	}
	var waitObj uintptr
	if !r.isOffscreen && r.waitableObj != 0 && !r.waitedFrame {
		waitObj = r.waitableObj
	}
	r.dev.unlockCtx()

	waited := false
	if waitObj != 0 {
		r1, _, _ := procWaitForSingleObjectEx.Call(waitObj, 1000, 0)
		if r1 == waitTimeout {
			return stats, gpu.ErrFrameSkipped
		}
		waited = (r1 == waitObject0)
	}

	r.dev.lockCtx()
	wasLost := r.dev.lost.Load()
	defer func() {
		newlyLost := !wasLost && r.dev.lost.Load()
		r.dev.unlockCtx()
		if newlyLost {
			r.dev.onDeviceLost()
		}
	}()

	if r.dev.closed.Load() {
		return stats, fmt.Errorf("%w: device is closed", gpu.ErrDeviceLost)
	}
	if r.dev.IsLost() {
		return stats, r.dev.lostError()
	}
	if r.minimized || r.width <= 0 || r.height <= 0 {
		r.frameEncoded = false
		return stats, gpu.ErrFrameSkipped
	}
	if r.resizeErr != nil {
		return stats, r.resizeErr
	}
	if waited && r.waitableObj == waitObj {
		r.waitedFrame = true
	}

	if r.residency != platform.ResidencyActive {
		r.reclaimOfferedResourcesLocked()
		r.residency = platform.ResidencyActive
		if r.store != nil {
			r.purgeableAmt = r.store.offeredBytes()
		} else {
			r.purgeableAmt = 0
		}
	}
	if r.targetRTV == 0 {
		if err := r.createTargetViews(); err != nil {
			if r.dev.IsLost() {
				return stats, r.dev.lostError()
			}
			return stats, err
		}
	}

	frame := r.frameSeq.Add(1)
	r.frameEncoded = false

	// Determine clamped damage rects (B3), promoting full damage before clear/draw
	// so Render and Present1 always agree. Under FLIP_SEQUENTIAL with BufferCount=2,
	// each back buffer starts blank and lags by 2 frames, so partial damage requires
	// both buffers to be primed (fullFramesNeeded == 0) and BufferAge >= swapChainBufCount.
	fullRect := image.Rect(0, 0, r.width, r.height)
	r.dirtyRects = r.dirtyScratch[:0]
	fullDamage := plan.FullDamage || plan.BufferAge == 0 || r.fullFramesNeeded > 0 ||
		(!r.isOffscreen && plan.BufferAge < swapChainBufCount)
	if !fullDamage {
		for _, dr := range plan.DamageRects {
			clamped := dr.Intersect(fullRect)
			if clamped.Empty() {
				continue
			}
			if clamped == fullRect || len(r.dirtyRects) >= len(r.presentScratch) {
				fullDamage = true
				break
			}
			r.dirtyRects = append(r.dirtyRects, clamped)
		}
	}
	if fullDamage {
		r.dirtyRects = append(r.dirtyRects[:0], fullRect)
		stats.FullDamage = true
	}
	r.fullDamage = fullDamage
	stats.DamageRects = uint32(len(r.dirtyRects))

	// Always flush pending dirty structured buffers, atlas sync, and image uploads
	// even on 0-damage frames so ring slots and textures never lose drained dirty spans.
	if err := r.slabs.sync(plan, frame); err != nil {
		if r.dev.IsLost() {
			return stats, r.dev.lostError()
		}
		return stats, err
	}
	r.store.beginFrame()
	r.store.sweepEvictedImages(res.Images)
	r.atlasSync.Sync(res, r.store)
	if res.Images != nil && plan.Flags&scene.PlanHasImages != 0 {
		var prevImgID uint16
		for i := range plan.Batches {
			if plan.Batches[i].Shader == scene.ShaderImage {
				imgID := uint16(plan.Batches[i].AtlasPage)
				if imgID != prevImgID {
					r.store.ensureImage(res.Images, imgID, frame)
					prevImgID = imgID
				}
			}
		}
	}

	if !fullDamage && len(r.dirtyRects) == 0 {
		stats.UploadedBytes = r.store.frameUploaded
		stats.StagedCopies = r.store.frameCopies
		stats.PurgeableBytes = r.purgeableAmt
		stats.EncodeNS = time.Since(start).Nanoseconds()
		return stats, nil
	}

	needStencil := plan.Flags&scene.PlanHasStencil != 0
	if needStencil {
		r.ensureStencil()
	}

	ctx := r.dev.d3dCtx
	r.fu = FrameUniforms{
		ViewportW:  float32(r.width),
		ViewportH:  float32(r.height),
		Scale:      scale,
		ParamCount: uint32(len(plan.Params)),
		ClipCount:  uint32(len(plan.Clips)),
		BrushCount: uint32(len(plan.Brushes)),
	}
	if err := r.slabs.frameCB.update(r.dev, unsafe.Pointer(&r.fu), uint32(unsafe.Sizeof(r.fu))); err != nil {
		if r.dev.IsLost() {
			return stats, r.dev.lostError()
		}
		return stats, err
	}
	boundImageIsA8 := uint32(0)
	boundHasClipMask := uint32(0)

	r.bindMainRenderTarget(needStencil)
	r.bindFrameState()

	boundInputLayout := r.dev.primIdxLayout
	var boundVS, boundPS, boundBlend, boundDSS, boundSRV, boundClipSRV uintptr
	if wsrv := r.store.ensureWhiteSRV(); wsrv != 0 {
		r.srvScratch = wsrv
		comCall3(ctx, vtblID3D11DeviceContextPSSetShaderResources, 6, 1, uintptr(unsafe.Pointer(&r.srvScratch)))
		boundClipSRV = wsrv
	}
	whiteSRV := boundClipSRV
	var hasScissor bool
	var lastScissor D3D11_RECT
	var stencilRef uint8
	stencilCleared := false

	if fullDamage {
		comCall2(ctx, vtblID3D11DeviceContextClearRenderTargetView, r.targetRTV, uintptr(unsafe.Pointer(&r.clearZero[0])))
	} else {
		r.clearDirtyRects(&boundInputLayout, &boundVS, &boundPS, &boundBlend, &boundDSS, &hasScissor, &lastScissor)
	}

	hasA8Clips := res.ShapeAtlas != nil && plan.Flags&scene.PlanHasClipMask != 0
	for i := 0; i < len(plan.Batches); {
		batch := plan.Batches[i]
		if batch.Range.Count == 0 || int(batch.LayerID) >= len(plan.Layers) {
			i++
			continue
		}
		layer := plan.Layers[batch.LayerID]
		if !layer.Visible() || layer.Opacity <= 0 {
			i++
			continue
		}

		clipSRV, hasClipMask := whiteSRV, uint32(0)
		if hasA8Clips {
			clipSRV, hasClipMask = r.resolveClipMaskSRV(true, layer, plan.Clips)
		}

		batchClip := fullRect
		if batch.Clip != scene.ClipNone {
			cb := layer.ClipBounds
			if cb[2] <= 0 || cb[3] <= 0 {
				if !layer.HasClipChain() && layer.ClipTier() == scene.ClipA8Mask && hasClipMask == 0 {
					batchClip = fullRect
				} else {
					i++
					continue
				}
			} else {
				batchClip = image.Rect(
					int(math.Floor(float64(cb[0]*scale))),
					int(math.Floor(float64(cb[1]*scale))),
					int(math.Ceil(float64((cb[0]+cb[2])*scale))),
					int(math.Ceil(float64((cb[1]+cb[3])*scale))),
				).Intersect(fullRect)
			}
			if batchClip.Empty() {
				i++
				continue
			}
		}

		if batch.Shader == scene.ShaderBackdropBlur {
			startIdx := int(batch.Range.Start)
			endIdx := startIdx + int(batch.Range.Count)
			for pIdx := startIdx; pIdx < endIdx && pIdx < len(plan.Primitives); pIdx++ {
				p := plan.Primitives[pIdx]
				rendered, err := r.encodeBackdropBlur(p, layer, plan.Params, scale, batchClip, fullRect, needStencil, clipSRV, hasClipMask, &boundHasClipMask)
				if err != nil {
					if r.dev.IsLost() {
						return stats, r.dev.lostError()
					}
					return stats, err
				}
				if rendered {
					stats.BlurPasses++
					stats.Draws++
					stats.Instances++
					boundInputLayout = 0
					boundVS = r.dev.vsFullscreen
					boundPS = r.dev.psBackdropComposite
					boundBlend = r.dev.blendSubpixel
					boundDSS = r.dev.dssDisabled
					boundSRV = 0
					boundClipSRV = 0
					hasScissor = false
				}
			}
			i++
			continue
		}

		srv := r.batchSRV(batch)
		if batchRequiresSRV(batch.Shader) && srv == 0 {
			i++
			continue
		}

		imgA8 := uint32(0)
		if batch.Shader == scene.ShaderImage && r.store.imageIsA8(uint16(batch.AtlasPage)) {
			imgA8 = 1
		}
		if imgA8 != boundImageIsA8 || hasClipMask != boundHasClipMask {
			r.fu.ImageIsA8 = imgA8
			r.fu.Pad0 = hasClipMask
			if err := r.slabs.frameCB.update(r.dev, unsafe.Pointer(&r.fu), uint32(unsafe.Sizeof(r.fu))); err != nil {
				if r.dev.IsLost() {
					return stats, r.dev.lostError()
				}
				return stats, err
			}
			boundImageIsA8 = imgA8
			boundHasClipMask = hasClipMask
		}
		if clipSRV != 0 && clipSRV != boundClipSRV {
			r.srvScratch = clipSRV
			comCall3(ctx, vtblID3D11DeviceContextPSSetShaderResources, 6, 1, uintptr(unsafe.Pointer(&r.srvScratch)))
			boundClipSRV = clipSRV
		}

		rangeStart := batch.Range.Start
		rangeCount := batch.Range.Count
		i++

		if batch.Clip == scene.ClipStencil && r.stencilDSV != 0 {
			if !stencilCleared || stencilRef == 255 {
				if !stencilCleared && r.dev.d3dCtx1 != 0 {
					comCall1(r.dev.d3dCtx1, vtblID3D11DeviceContext1DiscardView, r.stencilDSV)
				}
				r.clearStencilZero(&boundInputLayout, &boundVS, &boundPS, &boundBlend, &boundDSS, &hasScissor, &lastScissor)
				stencilCleared = true
				stencilRef = 0
			}
			stencilRef++

			if boundInputLayout != r.dev.primIdxLayout {
				comCall1(ctx, vtblID3D11DeviceContextIASetInputLayout, r.dev.primIdxLayout)
				boundInputLayout = r.dev.primIdxLayout
			}
			vsStencil := r.dev.vsQuad
			if batch.Shader == scene.ShaderSDF {
				vsStencil = r.dev.vsSDF
			}
			psStencil := r.dev.psStencilWrite
			if vsStencil != boundVS {
				comCall3(ctx, vtblID3D11DeviceContextVSSetShader, vsStencil, 0, 0)
				boundVS = vsStencil
			}
			if psStencil != boundPS {
				comCall3(ctx, vtblID3D11DeviceContextPSSetShader, psStencil, 0, 0)
				boundPS = psStencil
			}
			if r.dev.blendNoColorWrite != boundBlend {
				comCall3(ctx, vtblID3D11DeviceContextOMSetBlendState, r.dev.blendNoColorWrite, 0, 0xFFFFFFFF)
				boundBlend = r.dev.blendNoColorWrite
			}
			comCall2(ctx, vtblID3D11DeviceContextOMSetDepthStencilState, r.dev.dssStencilWrite, uintptr(stencilRef))
			boundDSS = r.dev.dssStencilWrite

			for _, dr := range r.dirtyRects {
				area := batchClip.Intersect(dr)
				if area.Empty() {
					continue
				}
				sc := rectToD3D11(area)
				if !hasScissor || sc != lastScissor {
					r.scissorScratch = sc
					comCall2(ctx, vtblID3D11DeviceContextRSSetScissorRects, 1, uintptr(unsafe.Pointer(&r.scissorScratch)))
					lastScissor = sc
					hasScissor = true
				}
				comCall4(ctx, vtblID3D11DeviceContextDrawInstanced, 4, uintptr(rangeCount), 0, uintptr(rangeStart))
			}

			comCall2(ctx, vtblID3D11DeviceContextOMSetDepthStencilState, r.dev.dssStencilTest, uintptr(stencilRef))
			boundDSS = r.dev.dssStencilTest
		} else if boundDSS != r.dev.dssDisabled {
			comCall2(ctx, vtblID3D11DeviceContextOMSetDepthStencilState, r.dev.dssDisabled, 0)
			boundDSS = r.dev.dssDisabled
		}

		if boundInputLayout != r.dev.primIdxLayout {
			comCall1(ctx, vtblID3D11DeviceContextIASetInputLayout, r.dev.primIdxLayout)
			boundInputLayout = r.dev.primIdxLayout
		}
		vs, ps, blend := r.dev.shaderPairForClass(batch.Shader)
		if vs != boundVS {
			comCall3(ctx, vtblID3D11DeviceContextVSSetShader, vs, 0, 0)
			boundVS = vs
		}
		if ps != boundPS {
			comCall3(ctx, vtblID3D11DeviceContextPSSetShader, ps, 0, 0)
			boundPS = ps
		}
		if blend != boundBlend {
			comCall3(ctx, vtblID3D11DeviceContextOMSetBlendState, blend, 0, 0xFFFFFFFF)
			boundBlend = blend
		}
		if srv != 0 && srv != boundSRV {
			r.srvScratch = srv
			comCall3(ctx, vtblID3D11DeviceContextPSSetShaderResources, 5, 1, uintptr(unsafe.Pointer(&r.srvScratch)))
			boundSRV = srv
		}

		for _, dr := range r.dirtyRects {
			area := batchClip.Intersect(dr)
			if area.Empty() {
				continue
			}
			sc := rectToD3D11(area)
			if !hasScissor || sc != lastScissor {
				r.scissorScratch = sc
				comCall2(ctx, vtblID3D11DeviceContextRSSetScissorRects, 1, uintptr(unsafe.Pointer(&r.scissorScratch)))
				lastScissor = sc
				hasScissor = true
			}
			comCall4(ctx, vtblID3D11DeviceContextDrawInstanced, 4, uintptr(rangeCount), 0, uintptr(rangeStart))
			stats.Draws++
			stats.Instances += rangeCount
		}
	}

	if stencilCleared && r.stencilDSV != 0 && r.dev.d3dCtx1 != 0 {
		comCall1(r.dev.d3dCtx1, vtblID3D11DeviceContext1DiscardView, r.stencilDSV)
	}

	r.frameEncoded = true
	stats.UploadedBytes = r.store.frameUploaded
	stats.StagedCopies = r.store.frameCopies
	stats.PurgeableBytes = r.purgeableAmt
	stats.EncodeNS = time.Since(start).Nanoseconds()
	return stats, nil
}

func (r *Renderer) batchSRV(batch scene.DrawBatch) uintptr {
	switch batch.Shader {
	case scene.ShaderGlyphMask, scene.ShaderGlyphColor, scene.ShaderGlyphSubpixel:
		return r.store.atlasSRV(batch.AtlasKind, uint16(batch.AtlasPage))
	case scene.ShaderClipMask:
		return r.store.atlasSRV(scene.AtlasShape, uint16(batch.AtlasPage))
	case scene.ShaderImage:
		return r.store.imageSRV(uint16(batch.AtlasPage))
	default:
		return 0
	}
}

func batchRequiresSRV(s scene.ShaderClass) bool {
	return s == scene.ShaderGlyphMask || s == scene.ShaderGlyphColor ||
		s == scene.ShaderGlyphSubpixel || s == scene.ShaderImage ||
		s == scene.ShaderClipMask
}

// Present submits the rendered frame via DXGI Present1 (with dirty rects when
// partial damage applies) or flushes the offscreen context.
func (r *Renderer) Present() error {
	if r == nil || r.dev == nil {
		return gpu.ErrDeviceLost
	}
	r.dev.lockCtx()
	if r.dev.closed.Load() {
		r.frameEncoded = false
		r.dev.unlockCtx()
		return fmt.Errorf("%w: device is closed", gpu.ErrDeviceLost)
	}
	if r.dev.IsLost() {
		r.frameEncoded = false
		err := r.dev.lostError()
		r.dev.unlockCtx()
		return err
	}
	if r.minimized || r.width <= 0 || r.height <= 0 {
		r.frameEncoded = false
		r.dev.unlockCtx()
		return gpu.ErrFrameSkipped
	}
	if !r.isOffscreen && r.host != nil {
		if hw, hh, _ := r.host.Size(); hw <= 0 || hh <= 0 {
			r.minimized = true
			r.frameEncoded = false
			r.dev.unlockCtx()
			return gpu.ErrFrameSkipped
		}
	}
	if !r.frameEncoded {
		r.dev.unlockCtx()
		return nil
	}

	r.frameEncoded = false
	if r.isOffscreen {
		comCall0(r.dev.d3dCtx, vtblID3D11DeviceContextFlush)
		if r.fullFramesNeeded > 0 && r.fullDamage {
			r.fullFramesNeeded--
		}
		r.dev.unlockCtx()
		return nil
	}
	if r.swapChain1 == 0 {
		r.dev.unlockCtx()
		return nil
	}

	r.presentParams = DXGI_PRESENT_PARAMETERS{}
	if r.fullFramesNeeded == 0 && !r.fullDamage && len(r.dirtyRects) > 0 && len(r.dirtyRects) <= len(r.presentScratch) {
		for i, dr := range r.dirtyRects {
			r.presentScratch[i] = rectToD3D11(dr)
		}
		r.presentParams.DirtyRectsCount = uint32(len(r.dirtyRects))
		r.presentParams.PDirtyRects = uintptr(unsafe.Pointer(&r.presentScratch[0]))
	}
	wasLost := r.dev.lost.Load()
	syncInterval := uintptr(1)
	if os.Getenv("ETCH_UNCAPPED") == "1" {
		syncInterval = 0
	}
	hr := comCall3(r.swapChain1, vtblIDXGISwapChain1Present1, syncInterval, 0, uintptr(unsafe.Pointer(&r.presentParams)))
	r.waitedFrame = false
	if comFailed(hr) {
		if uint32(hr) == dxgiErrorWasStillDrawing {
			r.dev.unlockCtx()
			return gpu.ErrFrameSkipped
		}
		if IsDeviceRemoved(hr) {
			r.dev.markLostLocked()
		}
		newlyLost := !wasLost && r.dev.lost.Load()
		var err error
		if newlyLost || r.dev.IsLost() {
			err = r.dev.lostError()
		} else {
			err = hresultErr("IDXGISwapChain1::Present1", hr)
		}
		r.dev.unlockCtx()
		if newlyLost {
			r.dev.onDeviceLost()
		}
		return err
	}
	if uint32(hr) == dxgiStatusOccluded {
		r.dev.unlockCtx()
		return gpu.ErrFrameSkipped
	}
	if r.fullFramesNeeded > 0 && r.fullDamage {
		r.fullFramesNeeded--
	}
	sendFirst := r.host != nil && !r.firstSent
	if sendFirst {
		r.firstSent = true
	}
	r.dev.unlockCtx()

	if sendFirst {
		r.host.FirstFrame()
	}
	return nil
}

// Readback copies the offscreen RGBA8_UNORM render target into dst via a
// D3D11_USAGE_STAGING texture.
func (r *Renderer) Readback(dst []byte) (stride, width, height int, ok bool) {
	if r == nil || r.dev == nil || !r.isOffscreen {
		return 0, 0, 0, false
	}

	r.dev.lockCtx()
	wasLost := r.dev.lost.Load()
	defer func() {
		newlyLost := !wasLost && r.dev.lost.Load()
		r.dev.unlockCtx()
		if newlyLost {
			r.dev.onDeviceLost()
		}
	}()
	if r.targetTex == 0 || r.width <= 0 || r.height <= 0 || r.dev.closed.Load() || r.dev.IsLost() {
		return 0, 0, 0, false
	}
	stride = r.width * 4
	need := stride * r.height
	if len(dst) < need {
		return stride, r.width, r.height, false
	}

	if err := r.ensureReadbackTexture(); err != nil {
		return stride, r.width, r.height, false
	}

	ctx := r.dev.d3dCtx
	comCall2(ctx, vtblID3D11DeviceContextCopyResource, r.readbackTex, r.targetTex)

	r.mappedScratch = D3D11_MAPPED_SUBRESOURCE{}
	if hr := comCall5(ctx, vtblID3D11DeviceContextMap, r.readbackTex, 0, d3d11MapRead, 0, uintptr(unsafe.Pointer(&r.mappedScratch))); comFailed(hr) {
		if IsDeviceRemoved(hr) {
			r.dev.markLostLocked()
		}
		return stride, r.width, r.height, false
	}
	srcPitch := int(r.mappedScratch.RowPitch)
	if r.mappedScratch.PData == 0 || srcPitch < stride {
		comCall2(ctx, vtblID3D11DeviceContextUnmap, r.readbackTex, 0)
		return stride, r.width, r.height, false
	}
	src := unsafe.Slice((*byte)(nativePtr(r.mappedScratch.PData)), (r.height-1)*srcPitch+stride)
	for y := 0; y < r.height; y++ {
		copy(dst[y*stride:(y+1)*stride], src[y*srcPitch:y*srcPitch+stride])
	}
	comCall2(ctx, vtblID3D11DeviceContextUnmap, r.readbackTex, 0)
	if r.frameEncoded && r.fullFramesNeeded > 0 && r.fullDamage {
		r.fullFramesNeeded--
	}
	r.frameEncoded = false
	return stride, r.width, r.height, true
}

func (r *Renderer) bindMainRenderTarget(useStencil bool) {
	ctx := r.dev.d3dCtx
	r.nullSRV = 0
	comCall3(ctx, vtblID3D11DeviceContextPSSetShaderResources, 5, 1, uintptr(unsafe.Pointer(&r.nullSRV)))
	dsv := uintptr(0)
	if useStencil {
		dsv = r.stencilDSV
	}
	r.rtvScratch = r.targetRTV
	comCall3(ctx, vtblID3D11DeviceContextOMSetRenderTargets, 1, uintptr(unsafe.Pointer(&r.rtvScratch)), dsv)
	r.vpScratch = D3D11_VIEWPORT{
		Width:    float32(r.width),
		Height:   float32(r.height),
		MaxDepth: 1,
	}
	comCall2(ctx, vtblID3D11DeviceContextRSSetViewports, 1, uintptr(unsafe.Pointer(&r.vpScratch)))
	comCall1(ctx, vtblID3D11DeviceContextRSSetState, r.dev.rsScissor)
}

func (r *Renderer) bindFrameState() {
	ctx := r.dev.d3dCtx
	comCall1(ctx, vtblID3D11DeviceContextIASetInputLayout, r.dev.primIdxLayout)
	r.vbScratch = r.slabs.primIdxBuf()
	r.vbStride = 4
	r.vbOffset = 0
	comCall5(
		ctx,
		vtblID3D11DeviceContextIASetVertexBuffers,
		0,
		1,
		uintptr(unsafe.Pointer(&r.vbScratch)),
		uintptr(unsafe.Pointer(&r.vbStride)),
		uintptr(unsafe.Pointer(&r.vbOffset)),
	)
	comCall1(ctx, vtblID3D11DeviceContextIASetPrimitiveTopology, d3d11PrimitiveTopologyTriangleStrip)

	r.vsCBScratch = r.slabs.frameCB.buf
	comCall3(ctx, vtblID3D11DeviceContextVSSetConstantBuffers, 0, 1, uintptr(unsafe.Pointer(&r.vsCBScratch)))

	r.psCBs = [2]uintptr{r.slabs.frameCB.buf, r.slabs.blurCB.buf}
	comCall3(ctx, vtblID3D11DeviceContextPSSetConstantBuffers, 0, 2, uintptr(unsafe.Pointer(&r.psCBs[0])))

	r.vsSRVs = [2]uintptr{r.slabs.activePrimsSRV(), r.slabs.activeLayersSRV()}
	comCall3(ctx, vtblID3D11DeviceContextVSSetShaderResources, 0, 2, uintptr(unsafe.Pointer(&r.vsSRVs[0])))

	r.psSRVs = [5]uintptr{
		r.slabs.activePrimsSRV(),
		r.slabs.activeLayersSRV(),
		r.slabs.activeParamsSRV(),
		r.slabs.activeClipsSRV(),
		r.slabs.activeBrushesSRV(),
	}
	comCall3(ctx, vtblID3D11DeviceContextPSSetShaderResources, 0, 5, uintptr(unsafe.Pointer(&r.psSRVs[0])))

	r.samplers = [2]uintptr{r.dev.samplerLinear, r.dev.samplerPoint}
	comCall3(ctx, vtblID3D11DeviceContextPSSetSamplers, 0, 2, uintptr(unsafe.Pointer(&r.samplers[0])))
}

func (r *Renderer) clearDirtyRects(
	boundInputLayout, boundVS, boundPS, boundBlend, boundDSS *uintptr,
	hasScissor *bool,
	lastScissor *D3D11_RECT,
) {
	if len(r.dirtyRects) == 0 {
		return
	}
	if r.dev.d3dCtx1 != 0 && r.dev.hasClearView {
		for i, dr := range r.dirtyRects {
			r.presentScratch[i] = rectToD3D11(dr)
		}
		comCall4(
			r.dev.d3dCtx1,
			vtblID3D11DeviceContext1ClearView,
			r.targetRTV,
			uintptr(unsafe.Pointer(&r.clearZero[0])),
			uintptr(unsafe.Pointer(&r.presentScratch[0])),
			uintptr(len(r.dirtyRects)),
		)
		return
	}
	ctx := r.dev.d3dCtx
	if *boundInputLayout != 0 {
		comCall1(ctx, vtblID3D11DeviceContextIASetInputLayout, 0)
		*boundInputLayout = 0
	}
	if *boundVS != r.dev.vsFullscreen {
		comCall3(ctx, vtblID3D11DeviceContextVSSetShader, r.dev.vsFullscreen, 0, 0)
		*boundVS = r.dev.vsFullscreen
	}
	if *boundPS != r.dev.psZeroClear {
		comCall3(ctx, vtblID3D11DeviceContextPSSetShader, r.dev.psZeroClear, 0, 0)
		*boundPS = r.dev.psZeroClear
	}
	if *boundBlend != r.dev.blendDisabled {
		comCall3(ctx, vtblID3D11DeviceContextOMSetBlendState, r.dev.blendDisabled, 0, 0xFFFFFFFF)
		*boundBlend = r.dev.blendDisabled
	}
	if *boundDSS != r.dev.dssDisabled {
		comCall2(ctx, vtblID3D11DeviceContextOMSetDepthStencilState, r.dev.dssDisabled, 0)
		*boundDSS = r.dev.dssDisabled
	}
	for _, dr := range r.dirtyRects {
		sc := rectToD3D11(dr)
		if !*hasScissor || *lastScissor != sc {
			r.scissorScratch = sc
			comCall2(ctx, vtblID3D11DeviceContextRSSetScissorRects, 1, uintptr(unsafe.Pointer(&r.scissorScratch)))
			*lastScissor = sc
			*hasScissor = true
		}
		comCall2(ctx, vtblID3D11DeviceContextDraw, 3, 0)
	}
}

// clearStencilZero resets all stencil bits to 0 using a GP-register-safe
// fullscreen triangle pass with null PS, avoiding ClearDepthStencilView's
// float Depth ABI register mismatch across x64/arm64.
func (r *Renderer) clearStencilZero(
	boundInputLayout, boundVS, boundPS, boundBlend, boundDSS *uintptr,
	hasScissor *bool,
	lastScissor *D3D11_RECT,
) {
	ctx := r.dev.d3dCtx
	if *boundInputLayout != 0 {
		comCall1(ctx, vtblID3D11DeviceContextIASetInputLayout, 0)
		*boundInputLayout = 0
	}
	if *boundVS != r.dev.vsFullscreen {
		comCall3(ctx, vtblID3D11DeviceContextVSSetShader, r.dev.vsFullscreen, 0, 0)
		*boundVS = r.dev.vsFullscreen
	}
	if *boundPS != 0 {
		comCall3(ctx, vtblID3D11DeviceContextPSSetShader, 0, 0, 0)
		*boundPS = 0
	}
	if *boundBlend != r.dev.blendNoColorWrite {
		comCall3(ctx, vtblID3D11DeviceContextOMSetBlendState, r.dev.blendNoColorWrite, 0, 0xFFFFFFFF)
		*boundBlend = r.dev.blendNoColorWrite
	}
	if *boundDSS != r.dev.dssStencilClear {
		comCall2(ctx, vtblID3D11DeviceContextOMSetDepthStencilState, r.dev.dssStencilClear, 0)
		*boundDSS = r.dev.dssStencilClear
	}
	fullScissor := D3D11_RECT{Left: 0, Top: 0, Right: int32(r.width), Bottom: int32(r.height)}
	if !*hasScissor || *lastScissor != fullScissor {
		r.scissorScratch = fullScissor
		comCall2(ctx, vtblID3D11DeviceContextRSSetScissorRects, 1, uintptr(unsafe.Pointer(&r.scissorScratch)))
		*lastScissor = fullScissor
		*hasScissor = true
	}
	comCall2(ctx, vtblID3D11DeviceContextDraw, 3, 0)
}

func resolveClipMaskPage(layer scene.LayerGPU, clips []scene.ClipNodeGPU) (page uint16, hasMask bool) {
	if layer.HasClipChain() {
		idx := layer.ClipAux
		for step := 0; step < 8 && idx != scene.ClipNodeNone && int(idx) < len(clips); step++ {
			n := clips[idx]
			if scene.ClipTier(n.Tier) == scene.ClipA8Mask {
				return n.Aux, true
			}
			idx = n.ParentIndex
		}
		return 0, false
	}
	if layer.ClipTier() == scene.ClipA8Mask {
		return layer.ClipAux, true
	}
	return 0, false
}

func (r *Renderer) resolveClipMaskSRV(hasShapeAtlas bool, layer scene.LayerGPU, clips []scene.ClipNodeGPU) (srv uintptr, hasMask uint32) {
	if hasShapeAtlas {
		if page, ok := resolveClipMaskPage(layer, clips); ok {
			if s := r.store.atlasSRV(scene.AtlasShape, page); s != 0 {
				return s, 1
			}
		}
	}
	return r.store.ensureWhiteSRV(), 0
}

func transformScale(t scene.Transform2D) (sx, sy, rScale float32) {
	sx = float32(math.Hypot(float64(t[0]), float64(t[1])))
	sy = float32(math.Hypot(float64(t[2]), float64(t[3])))
	return sx, sy, min(sx, sy)
}

func (r *Renderer) encodeBackdropBlur(
	p scene.Primitive,
	layer scene.LayerGPU,
	params []scene.ParamEntry,
	scale float32,
	batchClip image.Rectangle,
	fullRect image.Rectangle,
	useStencil bool,
	clipSRV uintptr,
	hasClipMask uint32,
	boundHasClipMask *uint32,
) (bool, error) {
	var compROI image.Rectangle
	for _, dr := range r.dirtyRects {
		area := batchClip.Intersect(dr)
		if !area.Empty() {
			compROI = compROI.Union(area)
		}
	}
	if compROI.Empty() {
		return false, nil
	}

	t := layer.Transform
	var blurBox image.Rectangle
	if scene.IsAxisAligned(t) {
		wx0 := (t[0]*p.Bounds[0] + t[4]) * scale
		wy0 := (t[3]*p.Bounds[1] + t[5]) * scale
		wx1 := (t[0]*(p.Bounds[0]+p.Bounds[2]) + t[4]) * scale
		wy1 := (t[3]*(p.Bounds[1]+p.Bounds[3]) + t[5]) * scale
		if wx1 < wx0 {
			wx0, wx1 = wx1, wx0
		}
		if wy1 < wy0 {
			wy0, wy1 = wy1, wy0
		}
		blurBox = image.Rect(
			int(math.Floor(float64(wx0))),
			int(math.Floor(float64(wy0))),
			int(math.Ceil(float64(wx1))),
			int(math.Ceil(float64(wy1))),
		)
	} else {
		lx0, ly0 := p.Bounds[0], p.Bounds[1]
		lx1, ly1 := p.Bounds[0]+p.Bounds[2], p.Bounds[1]+p.Bounds[3]
		x0 := t[0]*lx0 + t[2]*ly0 + t[4]
		y0 := t[1]*lx0 + t[3]*ly0 + t[5]
		x1 := t[0]*lx1 + t[2]*ly0 + t[4]
		y1 := t[1]*lx1 + t[3]*ly0 + t[5]
		x2 := t[0]*lx1 + t[2]*ly1 + t[4]
		y2 := t[1]*lx1 + t[3]*ly1 + t[5]
		x3 := t[0]*lx0 + t[2]*ly1 + t[4]
		y3 := t[1]*lx0 + t[3]*ly1 + t[5]
		minX := min(min(x0, x1), min(x2, x3)) * scale
		minY := min(min(y0, y1), min(y2, y3)) * scale
		maxX := max(max(x0, x1), max(x2, x3)) * scale
		maxY := max(max(y0, y1), max(y2, y3)) * scale
		blurBox = image.Rect(
			int(math.Floor(float64(minX))),
			int(math.Floor(float64(minY))),
			int(math.Ceil(float64(maxX))),
			int(math.Ceil(float64(maxY))),
		)
	}
	compROI = compROI.Intersect(blurBox)
	if compROI.Empty() {
		return false, nil
	}

	_, _, rScale := transformScale(t)
	radiusPx := max(p.Extra[0]*rScale*scale, 0)
	levels := 1
	if radiusPx > 3 {
		levels = 2
	}
	if radiusPx > 10 {
		levels = 3
	}

	if err := r.ensureBlurPyramid(levels); err != nil {
		return false, err
	}

	halo := max(int(math.Ceil(float64(radiusPx)))*2, 4<<uint(levels)) + 4
	blurROI := image.Rect(compROI.Min.X-halo, compROI.Min.Y-halo, compROI.Max.X+halo, compROI.Max.Y+halo).Intersect(fullRect)
	if blurROI.Empty() {
		return false, nil
	}

	ctx := r.dev.d3dCtx
	srcSRV := r.targetSRV
	if srcSRV == 0 {
		if err := r.ensureBlurSourceCopy(); err != nil {
			return false, err
		}
		comCall3(ctx, vtblID3D11DeviceContextOMSetRenderTargets, 0, 0, 0)
		copyROI := blurROI.Inset(-2).Intersect(fullRect)
		if copyROI == fullRect {
			comCall2(ctx, vtblID3D11DeviceContextCopyResource, r.blurSrcTex, r.targetTex)
		} else {
			r.blurSrcBox = D3D11_BOX{
				Left:   uint32(copyROI.Min.X),
				Top:    uint32(copyROI.Min.Y),
				Front:  0,
				Right:  uint32(copyROI.Max.X),
				Bottom: uint32(copyROI.Max.Y),
				Back:   1,
			}
			comCall8(ctx, vtblID3D11DeviceContextCopySubresourceRegion,
				r.blurSrcTex, 0, uintptr(copyROI.Min.X), uintptr(copyROI.Min.Y), 0,
				r.targetTex, 0, uintptr(unsafe.Pointer(&r.blurSrcBox)),
			)
		}
		srcSRV = r.blurSrcSRV
	}

	// Bind shared fullscreen blur pipeline state once for all pyramid passes.
	comCall1(ctx, vtblID3D11DeviceContextIASetInputLayout, 0)
	comCall3(ctx, vtblID3D11DeviceContextVSSetShader, r.dev.vsFullscreen, 0, 0)
	comCall3(ctx, vtblID3D11DeviceContextOMSetBlendState, r.dev.blendDisabled, 0, 0xFFFFFFFF)
	comCall2(ctx, vtblID3D11DeviceContextOMSetDepthStencilState, r.dev.dssDisabled, 0)
	comCall3(ctx, vtblID3D11DeviceContextPSSetShader, r.dev.psBlurDownsample, 0, 0)

	srcW, srcH := r.width, r.height
	for lvl := 0; lvl < levels; lvl++ {
		mip := r.blurMips[lvl]
		r.bu = BlurUniforms{
			TexelX: 0.5 / float32(srcW),
			TexelY: 0.5 / float32(srcH),
		}
		mipROI := scaleBlurROI(blurROI, lvl+1, mip.w, mip.h)
		if err := r.runFullscreenFilterPass(mip.rtv, mip.w, mip.h, mipROI, srcSRV); err != nil {
			return false, err
		}
		srcSRV = mip.srv
		srcW, srcH = mip.w, mip.h
	}

	if levels > 1 {
		comCall3(ctx, vtblID3D11DeviceContextPSSetShader, r.dev.psBlurUpsample, 0, 0)
		for lvl := levels - 1; lvl > 0; lvl-- {
			srcMip := r.blurMips[lvl]
			dstMip := r.blurMips[lvl-1]
			r.bu = BlurUniforms{
				TexelX: 0.5 / float32(srcMip.w),
				TexelY: 0.5 / float32(srcMip.h),
			}
			dstROI := scaleBlurROI(blurROI, lvl, dstMip.w, dstMip.h)
			if err := r.runFullscreenFilterPass(dstMip.rtv, dstMip.w, dstMip.h, dstROI, srcMip.srv); err != nil {
				return false, err
			}
		}
	}

	tint := gpu.ResolvePrimitiveColor(p, params)
	hasTint := uint32(0)
	if p.ParamID != 0 || p.Flags&scene.PrimFlagInlineColor != 0 {
		hasTint = 1
	}
	r.bu = BlurUniforms{
		BoundsPx: [4]float32{p.Bounds[0] * scale, p.Bounds[1] * scale, p.Bounds[2] * scale, p.Bounds[3] * scale},
		RadiiPx:  [4]float32{p.UVOrRadii[0] * scale, p.UVOrRadii[1] * scale, p.UVOrRadii[2] * scale, p.UVOrRadii[3] * scale},
		Tint:     tint,
		Opacity:  layer.Opacity,
		HasTint:  hasTint,
		LayerID:  uint32(p.LayerID),
		Scale:    scale,
	}
	if err := r.slabs.blurCB.update(r.dev, unsafe.Pointer(&r.bu), uint32(unsafe.Sizeof(r.bu))); err != nil {
		return false, err
	}

	if hasClipMask != *boundHasClipMask {
		r.fu.Pad0 = hasClipMask
		if err := r.slabs.frameCB.update(r.dev, unsafe.Pointer(&r.fu), uint32(unsafe.Sizeof(r.fu))); err != nil {
			return false, err
		}
		*boundHasClipMask = hasClipMask
	}

	r.bindMainRenderTarget(useStencil)
	comCall3(ctx, vtblID3D11DeviceContextPSSetShader, r.dev.psBackdropComposite, 0, 0)
	r.srvScratch = r.blurMips[0].srv
	comCall3(ctx, vtblID3D11DeviceContextPSSetShaderResources, 5, 1, uintptr(unsafe.Pointer(&r.srvScratch)))
	if clipSRV != 0 {
		r.srvScratch = clipSRV
		comCall3(ctx, vtblID3D11DeviceContextPSSetShaderResources, 6, 1, uintptr(unsafe.Pointer(&r.srvScratch)))
	}
	comCall3(ctx, vtblID3D11DeviceContextOMSetBlendState, r.dev.blendSubpixel, 0, 0xFFFFFFFF)

	for _, dr := range r.dirtyRects {
		area := batchClip.Intersect(dr)
		if area.Empty() {
			continue
		}
		r.scissorScratch = rectToD3D11(area)
		comCall2(ctx, vtblID3D11DeviceContextRSSetScissorRects, 1, uintptr(unsafe.Pointer(&r.scissorScratch)))
		comCall2(ctx, vtblID3D11DeviceContextDraw, 3, 0)
	}

	r.nullSRV = 0
	comCall3(ctx, vtblID3D11DeviceContextPSSetShaderResources, 5, 1, uintptr(unsafe.Pointer(&r.nullSRV)))
	comCall3(ctx, vtblID3D11DeviceContextPSSetShaderResources, 6, 1, uintptr(unsafe.Pointer(&r.nullSRV)))
	if r.dev.d3dCtx1 != 0 {
		for lvl := 0; lvl < levels; lvl++ {
			if r.blurMips[lvl].rtv != 0 {
				comCall1(r.dev.d3dCtx1, vtblID3D11DeviceContext1DiscardView, r.blurMips[lvl].rtv)
			}
		}
	}
	return true, nil
}

func scaleBlurROI(roi image.Rectangle, shift, mipW, mipH int) D3D11_RECT {
	const mipPad = 2
	roundMask := (1 << uint(shift)) - 1
	l := max((roi.Min.X>>uint(shift))-mipPad, 0)
	t := max((roi.Min.Y>>uint(shift))-mipPad, 0)
	r := min(((roi.Max.X+roundMask)>>uint(shift))+mipPad, mipW)
	b := min(((roi.Max.Y+roundMask)>>uint(shift))+mipPad, mipH)
	if r <= l {
		r = min(l+1, mipW)
	}
	if b <= t {
		b = min(t+1, mipH)
	}
	return D3D11_RECT{Left: int32(l), Top: int32(t), Right: int32(r), Bottom: int32(b)}
}

func (r *Renderer) runFullscreenFilterPass(dstRTV uintptr, dstW, dstH int, sc D3D11_RECT, srcSRV uintptr) error {
	ctx := r.dev.d3dCtx
	if err := r.slabs.blurCB.update(r.dev, unsafe.Pointer(&r.bu), uint32(unsafe.Sizeof(r.bu))); err != nil {
		return err
	}
	r.nullSRV = 0
	comCall3(ctx, vtblID3D11DeviceContextPSSetShaderResources, 5, 1, uintptr(unsafe.Pointer(&r.nullSRV)))
	r.rtvScratch = dstRTV
	comCall3(ctx, vtblID3D11DeviceContextOMSetRenderTargets, 1, uintptr(unsafe.Pointer(&r.rtvScratch)), 0)

	r.vpScratch = D3D11_VIEWPORT{Width: float32(dstW), Height: float32(dstH), MaxDepth: 1}
	r.scissorScratch = sc
	comCall2(ctx, vtblID3D11DeviceContextRSSetViewports, 1, uintptr(unsafe.Pointer(&r.vpScratch)))
	comCall2(ctx, vtblID3D11DeviceContextRSSetScissorRects, 1, uintptr(unsafe.Pointer(&r.scissorScratch)))

	r.srvScratch = srcSRV
	comCall3(ctx, vtblID3D11DeviceContextPSSetShaderResources, 5, 1, uintptr(unsafe.Pointer(&r.srvScratch)))
	comCall2(ctx, vtblID3D11DeviceContextDraw, 3, 0)
	return nil
}

func (r *Renderer) createTargetViews() error {
	r.resetFullFramesNeeded()
	if r.isOffscreen {
		desc := D3D11_TEXTURE2D_DESC{
			Width:      uint32(r.width),
			Height:     uint32(r.height),
			MipLevels:  1,
			ArraySize:  1,
			Format:     r.pixelFmt,
			SampleDesc: DXGI_SAMPLE_DESC{Count: 1, Quality: 0},
			Usage:      d3d11UsageDefault,
			BindFlags:  d3d11BindRenderTarget | d3d11BindShaderResource,
		}
		if hr := comCall3(r.dev.d3dDev, vtblID3D11DeviceCreateTexture2D, uintptr(unsafe.Pointer(&desc)), 0, uintptr(unsafe.Pointer(&r.targetTex))); comFailed(hr) || r.targetTex == 0 {
			if IsDeviceRemoved(hr) {
				r.dev.markLostLocked()
			}
			return hresultErr("CreateTexture2D(Offscreen)", hr)
		}
	} else {
		if hr := comCall3(r.swapChain1, vtblIDXGISwapChainGetBuffer, 0, uintptr(unsafe.Pointer(&IID_ID3D11Texture2D)), uintptr(unsafe.Pointer(&r.targetTex))); comFailed(hr) || r.targetTex == 0 {
			if IsDeviceRemoved(hr) {
				r.dev.markLostLocked()
			}
			return hresultErr("IDXGISwapChain::GetBuffer", hr)
		}
	}

	rtvDesc := D3D11_RENDER_TARGET_VIEW_DESC{
		Format:        r.pixelFmt,
		ViewDimension: d3d11RTVDimensionTexture2D,
	}
	if hr := comCall3(r.dev.d3dDev, vtblID3D11DeviceCreateRenderTargetView, r.targetTex, uintptr(unsafe.Pointer(&rtvDesc)), uintptr(unsafe.Pointer(&r.targetRTV))); comFailed(hr) || r.targetRTV == 0 {
		if IsDeviceRemoved(hr) {
			r.dev.markLostLocked()
		}
		r.releaseTargetViews()
		return hresultErr("CreateRenderTargetView", hr)
	}

	srvDesc := D3D11_SHADER_RESOURCE_VIEW_DESC{
		Format:        r.pixelFmt,
		ViewDimension: d3d11SRVDimensionTexture2D,
		Params:        [4]uint32{0, 1, 0, 0},
	}
	// Swap chain backbuffers on some drivers may disallow SRV creation; blur falls back to blurSrcTex.
	var srv uintptr
	if hr := comCall3(r.dev.d3dDev, vtblID3D11DeviceCreateShaderResourceView, r.targetTex, uintptr(unsafe.Pointer(&srvDesc)), uintptr(unsafe.Pointer(&srv))); !comFailed(hr) {
		r.targetSRV = srv
	}
	return nil
}

func (r *Renderer) releaseTargetViews() {
	comRelease(r.targetSRV)
	comRelease(r.targetRTV)
	comRelease(r.targetTex)
	r.targetSRV = 0
	r.targetRTV = 0
	r.targetTex = 0
	r.releaseBlurSource()
}

func (r *Renderer) releaseBlurSource() {
	_ = r.releaseBlurSourceBytes()
}

func (r *Renderer) releaseBlurSourceBytes() uint64 {
	var freed uint64
	if r.blurSrcTex != 0 {
		freed = uint64(max(r.width, 0)) * uint64(max(r.height, 0)) * 4
	}
	comRelease(r.blurSrcSRV)
	comRelease(r.blurSrcTex)
	r.blurSrcSRV = 0
	r.blurSrcTex = 0
	return freed
}

func (r *Renderer) releaseReadbackBytes() uint64 {
	var freed uint64
	if r.readbackTex != 0 {
		freed = uint64(max(r.width, 0)) * uint64(max(r.height, 0)) * 4
	}
	comRelease(r.readbackTex)
	r.readbackTex = 0
	return freed
}

func (r *Renderer) ensureBlurSourceCopy() error {
	if r.blurSrcTex != 0 && r.blurSrcSRV != 0 {
		return nil
	}
	tex, srv, err := createShaderTexture2D(r.dev, r.pixelFmt, r.width, r.height)
	if err != nil {
		return err
	}
	r.blurSrcTex = tex
	r.blurSrcSRV = srv
	return nil
}

func (r *Renderer) ensureStencil() {
	if r.stencilDSV != 0 || r.width <= 0 || r.height <= 0 {
		return
	}
	desc := D3D11_TEXTURE2D_DESC{
		Width:      uint32(r.width),
		Height:     uint32(r.height),
		MipLevels:  1,
		ArraySize:  1,
		Format:     dxgiFormatD24UnormS8Uint,
		SampleDesc: DXGI_SAMPLE_DESC{Count: 1, Quality: 0},
		Usage:      d3d11UsageDefault,
		BindFlags:  d3d11BindDepthStencil,
	}
	var tex uintptr
	if hr := comCall3(r.dev.d3dDev, vtblID3D11DeviceCreateTexture2D, uintptr(unsafe.Pointer(&desc)), 0, uintptr(unsafe.Pointer(&tex))); comFailed(hr) || tex == 0 {
		if IsDeviceRemoved(hr) {
			r.dev.markLostLocked()
		}
		return
	}
	dsvDesc := D3D11_DEPTH_STENCIL_VIEW_DESC{
		Format:        dxgiFormatD24UnormS8Uint,
		ViewDimension: d3d11DSVDimensionTexture2D,
	}
	var dsv uintptr
	if hr := comCall3(r.dev.d3dDev, vtblID3D11DeviceCreateDepthStencilView, tex, uintptr(unsafe.Pointer(&dsvDesc)), uintptr(unsafe.Pointer(&dsv))); comFailed(hr) || dsv == 0 {
		comRelease(tex)
		if IsDeviceRemoved(hr) {
			r.dev.markLostLocked()
		}
		return
	}
	r.stencilTex = tex
	r.stencilDSV = dsv
}

func (r *Renderer) releaseStencil() {
	_ = r.releaseStencilBytes()
}

func (r *Renderer) releaseStencilBytes() uint64 {
	var freed uint64
	if r.stencilTex != 0 {
		freed = uint64(max(r.width, 0)) * uint64(max(r.height, 0)) * 4
	}
	comRelease(r.stencilDSV)
	comRelease(r.stencilTex)
	r.stencilDSV = 0
	r.stencilTex = 0
	return freed
}

func (r *Renderer) ensureBlurPyramid(levels int) error {
	limit := min(max(levels, 1), blurPyramidLevels)
	for i := 0; i < limit; i++ {
		if r.blurMips[i].tex != 0 {
			continue
		}
		mw := max(r.width>>(i+1), 1)
		mh := max(r.height>>(i+1), 1)
		desc := D3D11_TEXTURE2D_DESC{
			Width:      uint32(mw),
			Height:     uint32(mh),
			MipLevels:  1,
			ArraySize:  1,
			Format:     r.pixelFmt,
			SampleDesc: DXGI_SAMPLE_DESC{Count: 1, Quality: 0},
			Usage:      d3d11UsageDefault,
			BindFlags:  d3d11BindRenderTarget | d3d11BindShaderResource,
		}
		var tex, rtv, srv uintptr
		if hr := comCall3(r.dev.d3dDev, vtblID3D11DeviceCreateTexture2D, uintptr(unsafe.Pointer(&desc)), 0, uintptr(unsafe.Pointer(&tex))); comFailed(hr) || tex == 0 {
			if IsDeviceRemoved(hr) {
				r.dev.markLostLocked()
			}
			return hresultErr("CreateTexture2D(BlurMip)", hr)
		}
		rtvDesc := D3D11_RENDER_TARGET_VIEW_DESC{Format: r.pixelFmt, ViewDimension: d3d11RTVDimensionTexture2D}
		if hr := comCall3(r.dev.d3dDev, vtblID3D11DeviceCreateRenderTargetView, tex, uintptr(unsafe.Pointer(&rtvDesc)), uintptr(unsafe.Pointer(&rtv))); comFailed(hr) || rtv == 0 {
			comRelease(tex)
			if IsDeviceRemoved(hr) {
				r.dev.markLostLocked()
			}
			return hresultErr("CreateRenderTargetView(BlurMip)", hr)
		}
		srvDesc := D3D11_SHADER_RESOURCE_VIEW_DESC{Format: r.pixelFmt, ViewDimension: d3d11SRVDimensionTexture2D, Params: [4]uint32{0, 1, 0, 0}}
		if hr := comCall3(r.dev.d3dDev, vtblID3D11DeviceCreateShaderResourceView, tex, uintptr(unsafe.Pointer(&srvDesc)), uintptr(unsafe.Pointer(&srv))); comFailed(hr) || srv == 0 {
			comRelease(rtv)
			comRelease(tex)
			if IsDeviceRemoved(hr) {
				r.dev.markLostLocked()
			}
			return hresultErr("CreateShaderResourceView(BlurMip)", hr)
		}
		r.blurMips[i] = blurMip{tex: tex, rtv: rtv, srv: srv, w: mw, h: mh}
	}
	return nil
}

func (r *Renderer) releaseBlurPyramid() {
	_ = r.releaseBlurPyramidBytes()
}

func (r *Renderer) releaseBlurPyramidBytes() uint64 {
	var freed uint64
	for i := range blurPyramidLevels {
		if r.blurMips[i].tex != 0 {
			freed += uint64(r.blurMips[i].w) * uint64(r.blurMips[i].h) * 4
		}
		comRelease(r.blurMips[i].srv)
		comRelease(r.blurMips[i].rtv)
		comRelease(r.blurMips[i].tex)
		r.blurMips[i] = blurMip{}
	}
	return freed
}

func (r *Renderer) ensureReadbackTexture() error {
	if r.readbackTex != 0 {
		return nil
	}
	desc := D3D11_TEXTURE2D_DESC{
		Width:          uint32(r.width),
		Height:         uint32(r.height),
		MipLevels:      1,
		ArraySize:      1,
		Format:         r.pixelFmt,
		SampleDesc:     DXGI_SAMPLE_DESC{Count: 1, Quality: 0},
		Usage:          d3d11UsageStaging,
		CPUAccessFlags: d3d11CPUAccessRead,
	}
	var tex uintptr
	if hr := comCall3(r.dev.d3dDev, vtblID3D11DeviceCreateTexture2D, uintptr(unsafe.Pointer(&desc)), 0, uintptr(unsafe.Pointer(&tex))); comFailed(hr) || tex == 0 {
		if IsDeviceRemoved(hr) {
			r.dev.markLostLocked()
		}
		return hresultErr("CreateTexture2D(Staging)", hr)
	}
	r.readbackTex = tex
	return nil
}

func rectToD3D11(r image.Rectangle) D3D11_RECT {
	return D3D11_RECT{
		Left:   int32(r.Min.X),
		Top:    int32(r.Min.Y),
		Right:  int32(r.Max.X),
		Bottom: int32(r.Max.Y),
	}
}
