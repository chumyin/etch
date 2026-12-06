//go:build windows

package d3d11

import (
	"fmt"
	"image"
	"math"
	"sync/atomic"
	"unsafe"

	"github.com/ekesti/etch/gfx/gpu"
	"github.com/ekesti/etch/internal/os/driver"
)

const (
	blurPyramidLevels   = 3
	swapChainBufCount   = 2
	maxSwapChainLatency = 1
)

// Renderer executes compiled scene.FramePlan command streams on Windows via
// Direct3D 11, supporting DXGI 1.2/1.3 flip-sequential swap chains, optional
// DirectComposition presentation, D3D11.1+ ClearView/DiscardView/NO_OVERWRITE,
// DXGI 1.5 OfferResources1/ReclaimResources1, and headless RGBA8 readback.
type Renderer struct {
	dev *Device

	isOffscreen bool
	host        driver.RenderHost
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

	// Transient B5 Dual-Kawase backdrop blur & element blur mip pyramids.
	blurMips     [blurPyramidLevels]blurMip
	elemBlurMips [blurPyramidLevels]blurMip

	// Pooled transient PassGraph render targets & dst/sharp snapshot texture.
	passPool           []d3dPassRT
	passRTs            []*d3dPassRT
	customBackdropPool []*d3dPassRT
	exportRTs          map[uint16]*d3dPassRT
	passRefs           []int
	passDirtyScratch   [1]image.Rectangle
	dstSnapTex         uintptr
	dstSnapSRV         uintptr
	dstSnapW           int
	dstSnapH           int

	slabs     slabStore
	store     *textureStore
	atlasSync gpu.AtlasSync

	frameSeq  atomic.Uint64
	residency driver.ResidencyTier

	// Per-frame transient encoding state (heap-owned inside Renderer -> 0 allocs).
	dirtyScratch   [32]image.Rectangle
	dirtyRects     []image.Rectangle
	presentScratch [32]D3D11_RECT
	presentParams  DXGI_PRESENT_PARAMETERS
	fu             FrameUniforms
	bu             BlurUniforms
	cpu            CustomPassUniforms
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
	vsSRVs         [3]uintptr
	psSRVs         [5]uintptr
	curveSRVs      [4]uintptr
	customSRVs     [3]uintptr
	customNullSRVs [3]uintptr
	samplers       [2]uintptr
	mappedScratch  D3D11_MAPPED_SUBRESOURCE
	blurSrcBox     D3D11_BOX

	resizeErr        error
	minimized        bool
	fullDamage       bool
	frameEncoded     bool
	waitedFrame      bool
	fullFramesNeeded int
	firstSent        bool
	purgeableAmt     uint64
	overlay          *d3dOverlayState
}

var (
	_ gpu.Renderer                = (*Renderer)(nil)
	_ gpu.ReadbackRenderer        = (*Renderer)(nil)
	_ gpu.SessionResetter         = (*Renderer)(nil)
	_ gpu.OverlayRenderer         = (*Renderer)(nil)
	_ gpu.OffscreenTargetExporter = (*Renderer)(nil)
	_ gpu.ExportPassReader        = (*Renderer)(nil)
)

// NewRenderer creates a D3D11 Renderer bound to host's HWND, using
// DirectComposition with premultiplied alpha when host.Native().Composed is true
// or a flip-sequential HWND swap chain otherwise.
func NewRenderer(dev *Device, host driver.RenderHost) (*Renderer, error) {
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
		ExternalTexture:   true,
		ExternalYCbCr:     true,
		SubtreeExport:     true,
		CustomShaders:     true,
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

func (r *Renderer) releaseAttachments() {
	r.releaseTargetViews()
	r.releaseBlurPyramid()
	r.releaseElemBlurPyramid()
	r.releasePassPool()
	r.releaseExportRTs()
	r.releaseDstSnap()
	r.releaseStencil()
	_ = r.releaseReadbackBytes()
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
	r.releaseAttachments()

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
func (r *Renderer) SetResidency(tier driver.ResidencyTier) {
	if r == nil || r.dev == nil {
		return
	}
	r.dev.lockCtx()
	r.residency = tier
	if tier == driver.ResidencyActive {
		r.reclaimOfferedResourcesLocked()
		r.purgeableAmt = r.offeredAtlasBytes()
		r.dev.unlockCtx()
		return
	}
	var freed uint64
	if tier >= driver.ResidencyTier1A {
		freed += r.releaseBlurPyramidBytes()
		freed += r.releaseBlurSourceBytes()
		freed += r.releaseElemBlurPyramidBytes()
		freed += r.releaseDstSnapBytes()
		freed += r.releasePassPoolBytes()
	}
	if tier >= driver.ResidencyTier1B {
		freed += r.releaseStencilBytes()
	}
	switch tier {
	case driver.ResidencyTier1B:
		if r.store != nil {
			freed += r.store.releaseColdImages(r.frameSeq.Load(), 60)
		}
	case driver.ResidencyHidden:
		freed += r.releaseReadbackBytes()
		if r.store != nil {
			freed += r.store.releaseAllImages()
			r.store.offerPages(r.dev.dxgiDev4)
		}
		freed += r.slabs.trimBytes()
	case driver.ResidencyLowMemory:
		freed += r.releaseReadbackBytes()
		if r.store != nil {
			freed += r.store.releaseAllImages()
			freed += r.store.releaseAllPages()
		}
		freed += r.slabs.trimBytes()
		r.atlasSync.Reset()
	}
	r.purgeableAmt = freed + r.offeredAtlasBytes()
	r.dev.unlockCtx()

	if tier >= driver.ResidencyTier1B {
		r.dev.Trim()
	}
}

func (r *Renderer) offeredAtlasBytes() uint64 {
	if r.store == nil {
		return 0
	}
	return r.store.offeredBytes()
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
	r.releaseAttachments()

	r.slabs.destroy()
	if r.store != nil {
		r.store.destroy()
	}
	if r.overlay != nil {
		r.overlay.destroy()
		r.overlay = nil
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
