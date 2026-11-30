//go:build windows

package d3d11

import (
	"fmt"
	"image"
	"math"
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
// DirectComposition presentation, and headless offscreen RGBA8 readback.
type Renderer struct {
	dev *Device

	isOffscreen bool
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
	fu             FrameUniforms
	bu             BlurUniforms
	du             drawUniforms
	lastBaseInst   uint32
	hasLastBase    bool

	fullDamage      bool
	frameEncoded    bool
	waitedFrame     bool
	needFullPresent bool
	firstSent       bool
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

	slabs, err := newSlabStore(dev.d3dDev)
	if err != nil {
		return nil, err
	}

	r := &Renderer{
		dev:             dev,
		isOffscreen:     false,
		composed:        nat.Composed,
		hwnd:            nat.HWND,
		pixelFmt:        dxgiFormatB8G8R8A8Unorm,
		width:           physW,
		height:          physH,
		scale:           float32(scale),
		slabs:           slabs,
		store:           newTextureStore(dev.d3dDev, dev.d3dCtx),
		needFullPresent: true,
	}
	r.dirtyRects = r.dirtyScratch[:0]

	if err := r.initSwapChain(); err != nil {
		r.Destroy()
		return nil, err
	}
	if err := r.createTargetViews(); err != nil {
		r.Destroy()
		return nil, err
	}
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

	slabs, err := newSlabStore(dev.d3dDev)
	if err != nil {
		return nil, err
	}

	r := &Renderer{
		dev:         dev,
		isOffscreen: true,
		pixelFmt:    dxgiFormatR8G8R8A8Unorm,
		width:       width,
		height:      height,
		scale:       scale,
		slabs:       slabs,
		store:       newTextureStore(dev.d3dDev, dev.d3dCtx),
	}
	r.dirtyRects = r.dirtyScratch[:0]

	if err := r.createTargetViews(); err != nil {
		r.Destroy()
		return nil, err
	}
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
		if err := procDCompositionCreateDevice.Find(); err != nil {
			return fmt.Errorf("d3d11: dcomp.dll unavailable: %w", err)
		}
		hr := comCall(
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

		dxgiDev := comQueryInterface(r.dev.d3dDev, &IID_IDXGIDevice)
		if dxgiDev == 0 {
			return fmt.Errorf("d3d11: IDXGIDevice query failed")
		}
		var dcompDev uintptr
		hr, _, _ = procDCompositionCreateDevice.Call(dxgiDev, uintptr(unsafe.Pointer(&IID_IDCompositionDevice)), uintptr(unsafe.Pointer(&dcompDev)))
		comRelease(dxgiDev)
		if comFailed(hr) || dcompDev == 0 {
			return hresultErr("DCompositionCreateDevice", hr)
		}
		r.dcompDev = dcompDev

		if hr := comCall(r.dcompDev, vtblIDCompositionDeviceCreateTargetForHwnd, r.hwnd, 1, uintptr(unsafe.Pointer(&r.dcompTarget))); comFailed(hr) {
			return hresultErr("IDCompositionDevice::CreateTargetForHwnd", hr)
		}
		if hr := comCall(r.dcompDev, vtblIDCompositionDeviceCreateVisual, uintptr(unsafe.Pointer(&r.dcompVisual))); comFailed(hr) {
			return hresultErr("IDCompositionDevice::CreateVisual", hr)
		}
		if hr := comCall(r.dcompVisual, vtblIDCompositionVisualSetContent, r.swapChain1); comFailed(hr) {
			return hresultErr("IDCompositionVisual::SetContent", hr)
		}
		if hr := comCall(r.dcompTarget, vtblIDCompositionTargetSetRoot, r.dcompVisual); comFailed(hr) {
			return hresultErr("IDCompositionTarget::SetRoot", hr)
		}
		if hr := comCall(r.dcompDev, vtblIDCompositionDeviceCommit); comFailed(hr) {
			return hresultErr("IDCompositionDevice::Commit", hr)
		}
	} else {
		hr := comCall(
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
		comCall(r.dev.dxgiFactory2, vtblIDXGIFactoryMakeWindowAssociation, r.hwnd, dxgiMWANoAltEnter)
	}

	r.swapChain2 = comQueryInterface(r.swapChain1, &IID_IDXGISwapChain2)
	if r.swapChain2 != 0 {
		comCall(r.swapChain2, vtblIDXGISwapChain2SetMaximumFrameLatency, maxSwapChainLatency)
		r.waitableObj = comCall(r.swapChain2, vtblIDXGISwapChain2GetFrameLatencyWaitableObject)
	}
	return nil
}

// Caps reports capabilities of the Direct3D 11 backend.
func (r *Renderer) Caps() gpu.Caps {
	return gpu.Caps{
		Backend:           gpu.BackendD3D11,
		UnifiedMemory:     false,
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

// Resize updates render target dimensions and recreates size-dependent attachments.
func (r *Renderer) Resize(width, height int, scale float32) {
	if width <= 0 {
		width = 1
	}
	if height <= 0 {
		height = 1
	}
	if scale > 0 {
		r.scale = scale
	}
	if width == r.width && height == r.height && r.targetRTV != 0 {
		return
	}

	r.dev.ctxMu.Lock()
	defer r.dev.ctxMu.Unlock()

	r.width = width
	r.height = height
	r.releaseTargetViews()
	r.releaseBlurPyramid()
	r.releaseStencil()
	comRelease(r.readbackTex)
	r.readbackTex = 0

	if !r.isOffscreen && r.swapChain1 != 0 {
		// Unbind views before ResizeBuffers as required by DXGI.
		comCall(r.dev.d3dCtx, vtblID3D11DeviceContextOMSetRenderTargets, 0, 0, 0)
		comCall(r.dev.d3dCtx, vtblID3D11DeviceContextFlush)
		hr := comCall(
			r.swapChain1,
			vtblIDXGISwapChainResizeBuffers,
			0,
			uintptr(width),
			uintptr(height),
			dxgiFormatUnknown,
			dxgiSwapChainFlagFrameLatencyWaitableObject,
		)
		if !comFailed(hr) {
			r.needFullPresent = true
		}
	}
	_ = r.createTargetViews()
}

// SetResidency trims transient GPU resources according to tier and invokes
// IDXGIDevice3::Trim under background/memory pressure.
func (r *Renderer) SetResidency(tier platform.ResidencyTier) {
	r.dev.ctxMu.Lock()
	r.residency = tier
	switch tier {
	case platform.ResidencyTier1A:
		r.releaseBlurPyramid()
	case platform.ResidencyTier1B:
		r.releaseBlurPyramid()
		if r.store != nil {
			r.store.releaseColdImages(r.frameSeq.Load(), 60)
		}
	case platform.ResidencyHidden:
		r.releaseBlurPyramid()
		r.releaseStencil()
		comRelease(r.readbackTex)
		r.readbackTex = 0
		if r.store != nil {
			r.store.releaseAllImages()
		}
	case platform.ResidencyLowMemory:
		r.releaseBlurPyramid()
		r.releaseStencil()
		comRelease(r.readbackTex)
		r.readbackTex = 0
		if r.store != nil {
			r.store.releaseAllImages()
			r.store.releaseAllPages()
		}
		r.atlasSync.Reset()
	}
	r.dev.ctxMu.Unlock()

	if tier == platform.ResidencyTier1B || tier == platform.ResidencyHidden || tier == platform.ResidencyLowMemory {
		r.dev.Trim()
	}
}

// Destroy releases all Renderer-owned D3D11, DXGI, and DirectComposition objects.
func (r *Renderer) Destroy() {
	if r.dev != nil {
		r.dev.ctxMu.Lock()
	}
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
		r.dev.ctxMu.Unlock()
	}
}

// BeginFrame ensures render target dimensions match plan.Viewport before Render.
func (r *Renderer) BeginFrame(plan *scene.FramePlan, _ gpu.Resources) error {
	if plan == nil {
		return nil
	}
	if !plan.Viewport.Empty() && (plan.Viewport.Dx() != r.width || plan.Viewport.Dy() != r.height) {
		r.Resize(plan.Viewport.Dx(), plan.Viewport.Dy(), plan.Scale)
	} else if plan.Scale > 0 {
		r.scale = plan.Scale
	}
	return nil
}

// Render encodes atlas sync, structured buffer uploads, B5 backdrop blur,
// partial-damage scissor clear/draw, and stencil-clipped batches.
func (r *Renderer) Render(plan *scene.FramePlan, res gpu.Resources) (gpu.FrameStats, error) {
	start := time.Now()
	var stats gpu.FrameStats
	if plan == nil {
		return stats, nil
	}

	if !plan.Viewport.Empty() && (plan.Viewport.Dx() != r.width || plan.Viewport.Dy() != r.height) {
		r.Resize(plan.Viewport.Dx(), plan.Viewport.Dy(), plan.Scale)
	}
	scale := plan.Scale
	if scale <= 0 {
		scale = r.scale
	}
	if scale <= 0 {
		scale = 1
	}

	r.dev.ctxMu.Lock()
	defer r.dev.ctxMu.Unlock()

	if r.residency != platform.ResidencyActive {
		r.residency = platform.ResidencyActive
	}
	if r.targetRTV == 0 {
		if err := r.createTargetViews(); err != nil {
			return stats, err
		}
	}

	frame := r.frameSeq.Add(1)
	r.frameEncoded = false

	// Determine clamped damage rects (B3).
	fullRect := image.Rect(0, 0, r.width, r.height)
	r.dirtyRects = r.dirtyScratch[:0]
	fullDamage := plan.FullDamage || plan.BufferAge == 0
	if fullDamage {
		r.dirtyRects = append(r.dirtyRects, fullRect)
		stats.FullDamage = true
	} else {
		for _, dr := range plan.DamageRects {
			clamped := dr.Intersect(fullRect)
			if !clamped.Empty() {
				r.dirtyRects = append(r.dirtyRects, clamped)
			}
		}
		if len(r.dirtyRects) == 0 {
			stats.EncodeNS = time.Since(start).Nanoseconds()
			return stats, nil
		}
	}
	r.fullDamage = fullDamage
	stats.DamageRects = uint32(len(r.dirtyRects))

	// Wait on swap chain frame-latency object before touching backbuffer.
	if !r.isOffscreen && r.waitableObj != 0 && !r.waitedFrame {
		procWaitForSingleObjectEx.Call(r.waitableObj, 1000, 1)
		r.waitedFrame = true
	}

	// Sync dynamic structured buffers and GPU textures.
	if err := r.slabs.sync(r.dev.d3dCtx, plan); err != nil {
		return stats, err
	}
	r.store.beginFrame()
	r.atlasSync.Sync(res, r.store)
	for i := range plan.Batches {
		if plan.Batches[i].Shader == scene.ShaderImage {
			r.store.ensureImage(res.Images, uint16(plan.Batches[i].AtlasPage), frame)
		}
	}

	needStencil := false
	for i := range plan.Batches {
		if plan.Batches[i].Clip == scene.ClipStencil {
			needStencil = true
			break
		}
	}
	if needStencil {
		r.ensureStencil()
	}

	ctx := r.dev.d3dCtx
	r.fu = FrameUniforms{
		ViewportW:  float32(r.width),
		ViewportH:  float32(r.height),
		Scale:      scale,
		ParamCount: uint32(len(plan.Params)),
	}
	if err := r.slabs.frameCB.update(ctx, unsafe.Pointer(&r.fu), uint32(unsafe.Sizeof(r.fu))); err != nil {
		return stats, err
	}

	r.bindMainRenderTarget()
	if r.stencilDSV != 0 && needStencil {
		comCall(ctx, vtblID3D11DeviceContextClearDepthStencilView, r.stencilDSV, d3d11ClearStencil, 0, 0)
	}
	if fullDamage {
		var zero [4]float32
		comCall(ctx, vtblID3D11DeviceContextClearRenderTargetView, r.targetRTV, uintptr(unsafe.Pointer(&zero[0])))
	} else {
		r.clearDirtyRects()
	}

	r.bindFrameState()

	var boundVS, boundPS, boundBlend, boundDSS, boundSRV uintptr
	var hasScissor bool
	var lastScissor D3D11_RECT
	var stencilRef uint8

	for i := range plan.Batches {
		batch := plan.Batches[i]
		if batch.Range.Count == 0 || int(batch.LayerID) >= len(plan.Layers) {
			continue
		}
		layer := plan.Layers[batch.LayerID]
		if !layer.Visible() || layer.Opacity <= 0 {
			continue
		}

		batchClip := fullRect
		if batch.Clip != scene.ClipNone {
			cb := layer.ClipBounds
			if cb[2] <= 0 || cb[3] <= 0 {
				continue
			}
			batchClip = image.Rect(
				int(math.Floor(float64(cb[0]*scale))),
				int(math.Floor(float64(cb[1]*scale))),
				int(math.Ceil(float64((cb[0]+cb[2])*scale))),
				int(math.Ceil(float64((cb[1]+cb[3])*scale))),
			).Intersect(fullRect)
			if batchClip.Empty() {
				continue
			}
		}

		if batch.Shader == scene.ShaderBackdropBlur {
			startIdx := int(batch.Range.Start)
			endIdx := startIdx + int(batch.Range.Count)
			for pIdx := startIdx; pIdx < endIdx && pIdx < len(plan.Primitives); pIdx++ {
				p := plan.Primitives[pIdx]
				if err := r.encodeBackdropBlur(p, layer, plan.Params, scale, batchClip); err != nil {
					return stats, err
				}
				stats.BlurPasses++
				stats.Draws++
				stats.Instances++
				r.bindMainRenderTarget()
				r.bindFrameState()
				boundVS, boundPS, boundBlend, boundDSS, boundSRV = 0, 0, 0, 0, 0
				hasScissor = false
			}
			continue
		}

		var srv uintptr
		switch batch.Shader {
		case scene.ShaderGlyphMask, scene.ShaderGlyphColor, scene.ShaderGlyphSubpixel:
			srv = r.store.atlasSRV(batch.AtlasKind, uint16(batch.AtlasPage))
		case scene.ShaderClipMask:
			srv = r.store.atlasSRV(scene.AtlasShape, uint16(batch.AtlasPage))
		case scene.ShaderImage:
			srv = r.store.ensureImage(res.Images, uint16(batch.AtlasPage), frame)
		}
		if (batch.Shader == scene.ShaderGlyphMask || batch.Shader == scene.ShaderGlyphColor ||
			batch.Shader == scene.ShaderGlyphSubpixel || batch.Shader == scene.ShaderImage ||
			batch.Shader == scene.ShaderClipMask) && srv == 0 {
			continue
		}

		if err := r.setBaseInstance(batch.Range.Start); err != nil {
			return stats, err
		}

		if batch.Clip == scene.ClipStencil && r.stencilDSV != 0 {
			if stencilRef == 255 {
				comCall(ctx, vtblID3D11DeviceContextClearDepthStencilView, r.stencilDSV, d3d11ClearStencil, 0, 0)
				stencilRef = 0
			}
			stencilRef++

			vsQuad := r.dev.vs["vs_quad"]
			psStencil := r.dev.ps["ps_stencil_write"]
			if vsQuad != boundVS {
				comCall(ctx, vtblID3D11DeviceContextVSSetShader, vsQuad, 0, 0)
				boundVS = vsQuad
			}
			if psStencil != boundPS {
				comCall(ctx, vtblID3D11DeviceContextPSSetShader, psStencil, 0, 0)
				boundPS = psStencil
			}
			if r.dev.blendNoColorWrite != boundBlend {
				comCall(ctx, vtblID3D11DeviceContextOMSetBlendState, r.dev.blendNoColorWrite, 0, 0xFFFFFFFF)
				boundBlend = r.dev.blendNoColorWrite
			}
			comCall(ctx, vtblID3D11DeviceContextOMSetDepthStencilState, r.dev.dssStencilWrite, uintptr(stencilRef))
			boundDSS = r.dev.dssStencilWrite

			for _, dr := range r.dirtyRects {
				area := batchClip.Intersect(dr)
				if area.Empty() {
					continue
				}
				sc := rectToD3D11(area)
				if !hasScissor || sc != lastScissor {
					comCall(ctx, vtblID3D11DeviceContextRSSetScissorRects, 1, uintptr(unsafe.Pointer(&sc)))
					lastScissor = sc
					hasScissor = true
				}
				comCall(ctx, vtblID3D11DeviceContextDrawInstanced, 6, uintptr(batch.Range.Count), 0, 0)
			}

			comCall(ctx, vtblID3D11DeviceContextOMSetDepthStencilState, r.dev.dssStencilTest, uintptr(stencilRef))
			boundDSS = r.dev.dssStencilTest
		} else if boundDSS != r.dev.dssDisabled {
			comCall(ctx, vtblID3D11DeviceContextOMSetDepthStencilState, r.dev.dssDisabled, 0)
			boundDSS = r.dev.dssDisabled
		}

		vs, ps, blend := r.dev.shaderPairForClass(batch.Shader)
		if vs != boundVS {
			comCall(ctx, vtblID3D11DeviceContextVSSetShader, vs, 0, 0)
			boundVS = vs
		}
		if ps != boundPS {
			comCall(ctx, vtblID3D11DeviceContextPSSetShader, ps, 0, 0)
			boundPS = ps
		}
		if blend != boundBlend {
			comCall(ctx, vtblID3D11DeviceContextOMSetBlendState, blend, 0, 0xFFFFFFFF)
			boundBlend = blend
		}
		if srv != 0 && srv != boundSRV {
			comCall(ctx, vtblID3D11DeviceContextPSSetShaderResources, 3, 1, uintptr(unsafe.Pointer(&srv)))
			boundSRV = srv
		}

		for _, dr := range r.dirtyRects {
			area := batchClip.Intersect(dr)
			if area.Empty() {
				continue
			}
			sc := rectToD3D11(area)
			if !hasScissor || sc != lastScissor {
				comCall(ctx, vtblID3D11DeviceContextRSSetScissorRects, 1, uintptr(unsafe.Pointer(&sc)))
				lastScissor = sc
				hasScissor = true
			}
			comCall(ctx, vtblID3D11DeviceContextDrawInstanced, 6, uintptr(batch.Range.Count), 0, 0)
			stats.Draws++
			stats.Instances += batch.Range.Count
		}
	}

	r.frameEncoded = true
	stats.UploadedBytes = r.store.frameUploaded
	stats.StagedCopies = r.store.frameCopies
	stats.EncodeNS = time.Since(start).Nanoseconds()
	return stats, nil
}

// Present submits the rendered frame via DXGI Present1 (with dirty rects when
// partial damage applies) or flushes the offscreen context.
func (r *Renderer) Present(host platform.RenderHost) error {
	if !r.frameEncoded {
		return nil
	}
	r.dev.ctxMu.Lock()
	defer r.dev.ctxMu.Unlock()

	r.frameEncoded = false
	if r.isOffscreen {
		comCall(r.dev.d3dCtx, vtblID3D11DeviceContextFlush)
		return nil
	}
	if r.swapChain1 == 0 {
		return nil
	}

	var params DXGI_PRESENT_PARAMETERS
	if !r.needFullPresent && !r.fullDamage && len(r.dirtyRects) > 0 && len(r.dirtyRects) <= len(r.presentScratch) {
		for i, dr := range r.dirtyRects {
			r.presentScratch[i] = rectToD3D11(dr)
		}
		params.DirtyRectsCount = uint32(len(r.dirtyRects))
		params.PDirtyRects = uintptr(unsafe.Pointer(&r.presentScratch[0]))
	}
	hr := comCall(r.swapChain1, vtblIDXGISwapChain1Present1, 1, 0, uintptr(unsafe.Pointer(&params)))
	r.waitedFrame = false
	if comFailed(hr) {
		return hresultErr("IDXGISwapChain1::Present1", hr)
	}
	r.needFullPresent = false

	if host != nil && !r.firstSent {
		r.firstSent = true
		host.FirstFrame()
	}
	return nil
}

// Readback copies the offscreen RGBA8_UNORM render target into dst via a
// D3D11_USAGE_STAGING texture.
func (r *Renderer) Readback(dst []byte) (stride, width, height int, ok bool) {
	if !r.isOffscreen || r.targetTex == 0 || r.width <= 0 || r.height <= 0 {
		return 0, 0, 0, false
	}
	stride = r.width * 4
	need := stride * r.height
	if len(dst) < need {
		return stride, r.width, r.height, false
	}

	r.dev.ctxMu.Lock()
	defer r.dev.ctxMu.Unlock()

	if err := r.ensureReadbackTexture(); err != nil {
		return stride, r.width, r.height, false
	}

	ctx := r.dev.d3dCtx
	comCall(ctx, vtblID3D11DeviceContextCopyResource, r.readbackTex, r.targetTex)

	var mapped D3D11_MAPPED_SUBRESOURCE
	if hr := comCall(ctx, vtblID3D11DeviceContextMap, r.readbackTex, 0, d3d11MapRead, 0, uintptr(unsafe.Pointer(&mapped))); comFailed(hr) {
		return stride, r.width, r.height, false
	}
	srcPitch := int(mapped.RowPitch)
	if srcPitch >= stride {
		src := unsafe.Slice((*byte)(nativePtr(mapped.PData)), srcPitch*r.height)
		for y := 0; y < r.height; y++ {
			copy(dst[y*stride:(y+1)*stride], src[y*srcPitch:y*srcPitch+stride])
		}
	}
	comCall(ctx, vtblID3D11DeviceContextUnmap, r.readbackTex, 0)
	r.frameEncoded = false
	return stride, r.width, r.height, true
}

func (r *Renderer) bindMainRenderTarget() {
	ctx := r.dev.d3dCtx
	var nullSRV uintptr
	comCall(ctx, vtblID3D11DeviceContextPSSetShaderResources, 3, 1, uintptr(unsafe.Pointer(&nullSRV)))
	comCall(ctx, vtblID3D11DeviceContextOMSetRenderTargets, 1, uintptr(unsafe.Pointer(&r.targetRTV)), r.stencilDSV)
	vp := D3D11_VIEWPORT{
		Width:    float32(r.width),
		Height:   float32(r.height),
		MaxDepth: 1,
	}
	comCall(ctx, vtblID3D11DeviceContextRSSetViewports, 1, uintptr(unsafe.Pointer(&vp)))
	comCall(ctx, vtblID3D11DeviceContextRSSetState, r.dev.rsScissor)
}

func (r *Renderer) bindFrameState() {
	ctx := r.dev.d3dCtx
	comCall(ctx, vtblID3D11DeviceContextIASetInputLayout, 0)
	comCall(ctx, vtblID3D11DeviceContextIASetPrimitiveTopology, d3d11PrimitiveTopologyTriangleList)

	vsCBs := [3]uintptr{r.slabs.frameCB.buf, 0, r.slabs.drawCB.buf}
	comCall(ctx, vtblID3D11DeviceContextVSSetConstantBuffers, 0, 3, uintptr(unsafe.Pointer(&vsCBs[0])))

	psCBs := [2]uintptr{r.slabs.frameCB.buf, r.slabs.blurCB.buf}
	comCall(ctx, vtblID3D11DeviceContextPSSetConstantBuffers, 0, 2, uintptr(unsafe.Pointer(&psCBs[0])))

	vsSRVs := [2]uintptr{r.slabs.prims.srv, r.slabs.layers.srv}
	comCall(ctx, vtblID3D11DeviceContextVSSetShaderResources, 0, 2, uintptr(unsafe.Pointer(&vsSRVs[0])))

	psSRVs := [3]uintptr{r.slabs.prims.srv, r.slabs.layers.srv, r.slabs.params.srv}
	comCall(ctx, vtblID3D11DeviceContextPSSetShaderResources, 0, 3, uintptr(unsafe.Pointer(&psSRVs[0])))

	comCall(ctx, vtblID3D11DeviceContextPSSetSamplers, 0, 1, uintptr(unsafe.Pointer(&r.dev.samplerLinear)))
	r.hasLastBase = false
}

func (r *Renderer) setBaseInstance(base uint32) error {
	if r.hasLastBase && r.lastBaseInst == base {
		return nil
	}
	r.du = drawUniforms{BaseInstance: base}
	if err := r.slabs.drawCB.update(r.dev.d3dCtx, unsafe.Pointer(&r.du), uint32(unsafe.Sizeof(r.du))); err != nil {
		return err
	}
	r.lastBaseInst = base
	r.hasLastBase = true
	return nil
}

func (r *Renderer) clearDirtyRects() {
	ctx := r.dev.d3dCtx
	comCall(ctx, vtblID3D11DeviceContextIASetInputLayout, 0)
	comCall(ctx, vtblID3D11DeviceContextIASetPrimitiveTopology, d3d11PrimitiveTopologyTriangleList)
	comCall(ctx, vtblID3D11DeviceContextVSSetShader, r.dev.vs["vs_fullscreen"], 0, 0)
	comCall(ctx, vtblID3D11DeviceContextPSSetShader, r.dev.ps["ps_clear"], 0, 0)
	comCall(ctx, vtblID3D11DeviceContextOMSetBlendState, r.dev.blendDisabled, 0, 0xFFFFFFFF)
	comCall(ctx, vtblID3D11DeviceContextOMSetDepthStencilState, r.dev.dssDisabled, 0)
	for _, dr := range r.dirtyRects {
		sc := rectToD3D11(dr)
		comCall(ctx, vtblID3D11DeviceContextRSSetScissorRects, 1, uintptr(unsafe.Pointer(&sc)))
		comCall(ctx, vtblID3D11DeviceContextDraw, 3, 0)
	}
}

func (r *Renderer) encodeBackdropBlur(
	p scene.Primitive,
	layer scene.LayerGPU,
	params []scene.ParamEntry,
	scale float32,
	batchClip image.Rectangle,
) error {
	if err := r.ensureBlurPyramid(); err != nil {
		return err
	}
	srcSRV := r.targetSRV
	if srcSRV == 0 {
		if err := r.ensureBlurSourceCopy(); err != nil {
			return err
		}
		comCall(r.dev.d3dCtx, vtblID3D11DeviceContextOMSetRenderTargets, 0, 0, 0)
		comCall(r.dev.d3dCtx, vtblID3D11DeviceContextCopyResource, r.blurSrcTex, r.targetTex)
		srcSRV = r.blurSrcSRV
	}

	radiusPx := max(p.Extra[0]*scale, 0)
	levels := 1
	if radiusPx > 3 {
		levels = 2
	}
	if radiusPx > 10 {
		levels = 3
	}

	ctx := r.dev.d3dCtx
	vsFS := r.dev.vs["vs_fullscreen"]
	psDown := r.dev.ps["ps_blur_downsample"]
	psUp := r.dev.ps["ps_blur_upsample"]
	psComp := r.dev.ps["ps_backdrop_composite"]

	srcW, srcH := r.width, r.height
	for lvl := 0; lvl < levels; lvl++ {
		mip := r.blurMips[lvl]
		r.bu = BlurUniforms{
			TexelX: 0.5 / float32(srcW),
			TexelY: 0.5 / float32(srcH),
		}
		if err := r.runFullscreenFilter(mip.rtv, mip.w, mip.h, vsFS, psDown, srcSRV); err != nil {
			return err
		}
		srcSRV = mip.srv
		srcW, srcH = mip.w, mip.h
	}

	for lvl := levels - 1; lvl > 0; lvl-- {
		srcMip := r.blurMips[lvl]
		dstMip := r.blurMips[lvl-1]
		r.bu = BlurUniforms{
			TexelX: 0.5 / float32(srcMip.w),
			TexelY: 0.5 / float32(srcMip.h),
		}
		if err := r.runFullscreenFilter(dstMip.rtv, dstMip.w, dstMip.h, vsFS, psUp, srcMip.srv); err != nil {
			return err
		}
	}

	tint := gpu.ResolvePrimitiveColor(p, params)
	hasTint := uint32(0)
	if p.ParamID != 0 || p.Flags&scene.PrimFlagInlineColor != 0 {
		hasTint = 1
	}
	wx := layer.Transform[0]*p.Bounds[0] + layer.Transform[2]*p.Bounds[1] + layer.Transform[4]
	wy := layer.Transform[1]*p.Bounds[0] + layer.Transform[3]*p.Bounds[1] + layer.Transform[5]
	r.bu = BlurUniforms{
		BoundsPx: [4]float32{wx * scale, wy * scale, p.Bounds[2] * scale, p.Bounds[3] * scale},
		RadiiPx:  [4]float32{p.UVOrRadii[0] * scale, p.UVOrRadii[1] * scale, p.UVOrRadii[2] * scale, p.UVOrRadii[3] * scale},
		Tint:     tint,
		Opacity:  layer.Opacity,
		HasTint:  hasTint,
	}
	if err := r.slabs.blurCB.update(ctx, unsafe.Pointer(&r.bu), uint32(unsafe.Sizeof(r.bu))); err != nil {
		return err
	}

	r.bindMainRenderTarget()
	comCall(ctx, vtblID3D11DeviceContextIASetInputLayout, 0)
	comCall(ctx, vtblID3D11DeviceContextIASetPrimitiveTopology, d3d11PrimitiveTopologyTriangleList)
	comCall(ctx, vtblID3D11DeviceContextVSSetShader, vsFS, 0, 0)
	comCall(ctx, vtblID3D11DeviceContextPSSetShader, psComp, 0, 0)
	comCall(ctx, vtblID3D11DeviceContextPSSetConstantBuffers, 1, 1, uintptr(unsafe.Pointer(&r.slabs.blurCB.buf)))
	comCall(ctx, vtblID3D11DeviceContextPSSetShaderResources, 3, 1, uintptr(unsafe.Pointer(&r.blurMips[0].srv)))
	comCall(ctx, vtblID3D11DeviceContextPSSetSamplers, 0, 1, uintptr(unsafe.Pointer(&r.dev.samplerLinear)))
	comCall(ctx, vtblID3D11DeviceContextOMSetBlendState, r.dev.blendPremul, 0, 0xFFFFFFFF)
	comCall(ctx, vtblID3D11DeviceContextOMSetDepthStencilState, r.dev.dssDisabled, 0)

	for _, dr := range r.dirtyRects {
		area := batchClip.Intersect(dr)
		if area.Empty() {
			continue
		}
		sc := rectToD3D11(area)
		comCall(ctx, vtblID3D11DeviceContextRSSetScissorRects, 1, uintptr(unsafe.Pointer(&sc)))
		comCall(ctx, vtblID3D11DeviceContextDraw, 3, 0)
	}
	return nil
}

func (r *Renderer) runFullscreenFilter(dstRTV uintptr, dstW, dstH int, vs, ps, srcSRV uintptr) error {
	ctx := r.dev.d3dCtx
	if err := r.slabs.blurCB.update(ctx, unsafe.Pointer(&r.bu), uint32(unsafe.Sizeof(r.bu))); err != nil {
		return err
	}
	var nullSRV uintptr
	comCall(ctx, vtblID3D11DeviceContextPSSetShaderResources, 3, 1, uintptr(unsafe.Pointer(&nullSRV)))
	comCall(ctx, vtblID3D11DeviceContextOMSetRenderTargets, 1, uintptr(unsafe.Pointer(&dstRTV)), 0)

	vp := D3D11_VIEWPORT{Width: float32(dstW), Height: float32(dstH), MaxDepth: 1}
	sc := D3D11_RECT{Right: int32(dstW), Bottom: int32(dstH)}
	comCall(ctx, vtblID3D11DeviceContextRSSetViewports, 1, uintptr(unsafe.Pointer(&vp)))
	comCall(ctx, vtblID3D11DeviceContextRSSetScissorRects, 1, uintptr(unsafe.Pointer(&sc)))
	comCall(ctx, vtblID3D11DeviceContextRSSetState, r.dev.rsScissor)

	comCall(ctx, vtblID3D11DeviceContextIASetInputLayout, 0)
	comCall(ctx, vtblID3D11DeviceContextIASetPrimitiveTopology, d3d11PrimitiveTopologyTriangleList)
	comCall(ctx, vtblID3D11DeviceContextVSSetShader, vs, 0, 0)
	comCall(ctx, vtblID3D11DeviceContextPSSetShader, ps, 0, 0)
	comCall(ctx, vtblID3D11DeviceContextPSSetConstantBuffers, 1, 1, uintptr(unsafe.Pointer(&r.slabs.blurCB.buf)))
	comCall(ctx, vtblID3D11DeviceContextPSSetShaderResources, 3, 1, uintptr(unsafe.Pointer(&srcSRV)))
	comCall(ctx, vtblID3D11DeviceContextPSSetSamplers, 0, 1, uintptr(unsafe.Pointer(&r.dev.samplerLinear)))
	comCall(ctx, vtblID3D11DeviceContextOMSetBlendState, r.dev.blendDisabled, 0, 0xFFFFFFFF)
	comCall(ctx, vtblID3D11DeviceContextOMSetDepthStencilState, r.dev.dssDisabled, 0)
	comCall(ctx, vtblID3D11DeviceContextDraw, 3, 0)
	return nil
}

func (r *Renderer) createTargetViews() error {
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
		if hr := comCall(r.dev.d3dDev, vtblID3D11DeviceCreateTexture2D, uintptr(unsafe.Pointer(&desc)), 0, uintptr(unsafe.Pointer(&r.targetTex))); comFailed(hr) || r.targetTex == 0 {
			return hresultErr("CreateTexture2D(Offscreen)", hr)
		}
	} else {
		if hr := comCall(r.swapChain1, vtblIDXGISwapChainGetBuffer, 0, uintptr(unsafe.Pointer(&IID_ID3D11Texture2D)), uintptr(unsafe.Pointer(&r.targetTex))); comFailed(hr) || r.targetTex == 0 {
			return hresultErr("IDXGISwapChain::GetBuffer", hr)
		}
	}

	rtvDesc := D3D11_RENDER_TARGET_VIEW_DESC{
		Format:        r.pixelFmt,
		ViewDimension: d3d11RTVDimensionTexture2D,
	}
	if hr := comCall(r.dev.d3dDev, vtblID3D11DeviceCreateRenderTargetView, r.targetTex, uintptr(unsafe.Pointer(&rtvDesc)), uintptr(unsafe.Pointer(&r.targetRTV))); comFailed(hr) || r.targetRTV == 0 {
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
	if hr := comCall(r.dev.d3dDev, vtblID3D11DeviceCreateShaderResourceView, r.targetTex, uintptr(unsafe.Pointer(&srvDesc)), uintptr(unsafe.Pointer(&srv))); !comFailed(hr) {
		r.targetSRV = srv
	}
	return nil
}

func (r *Renderer) releaseTargetViews() {
	comRelease(r.targetSRV)
	comRelease(r.targetRTV)
	comRelease(r.targetTex)
	comRelease(r.blurSrcSRV)
	comRelease(r.blurSrcTex)
	r.targetSRV = 0
	r.targetRTV = 0
	r.targetTex = 0
	r.blurSrcSRV = 0
	r.blurSrcTex = 0
}

func (r *Renderer) ensureBlurSourceCopy() error {
	if r.blurSrcTex != 0 && r.blurSrcSRV != 0 {
		return nil
	}
	tex, srv, err := createShaderTexture2D(r.dev.d3dDev, r.pixelFmt, r.width, r.height)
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
	if hr := comCall(r.dev.d3dDev, vtblID3D11DeviceCreateTexture2D, uintptr(unsafe.Pointer(&desc)), 0, uintptr(unsafe.Pointer(&tex))); comFailed(hr) || tex == 0 {
		return
	}
	dsvDesc := D3D11_DEPTH_STENCIL_VIEW_DESC{
		Format:        dxgiFormatD24UnormS8Uint,
		ViewDimension: d3d11DSVDimensionTexture2D,
	}
	var dsv uintptr
	if hr := comCall(r.dev.d3dDev, vtblID3D11DeviceCreateDepthStencilView, tex, uintptr(unsafe.Pointer(&dsvDesc)), uintptr(unsafe.Pointer(&dsv))); comFailed(hr) || dsv == 0 {
		comRelease(tex)
		return
	}
	r.stencilTex = tex
	r.stencilDSV = dsv
}

func (r *Renderer) releaseStencil() {
	comRelease(r.stencilDSV)
	comRelease(r.stencilTex)
	r.stencilDSV = 0
	r.stencilTex = 0
}

func (r *Renderer) ensureBlurPyramid() error {
	for i := range blurPyramidLevels {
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
		if hr := comCall(r.dev.d3dDev, vtblID3D11DeviceCreateTexture2D, uintptr(unsafe.Pointer(&desc)), 0, uintptr(unsafe.Pointer(&tex))); comFailed(hr) || tex == 0 {
			return hresultErr("CreateTexture2D(BlurMip)", hr)
		}
		rtvDesc := D3D11_RENDER_TARGET_VIEW_DESC{Format: r.pixelFmt, ViewDimension: d3d11RTVDimensionTexture2D}
		if hr := comCall(r.dev.d3dDev, vtblID3D11DeviceCreateRenderTargetView, tex, uintptr(unsafe.Pointer(&rtvDesc)), uintptr(unsafe.Pointer(&rtv))); comFailed(hr) || rtv == 0 {
			comRelease(tex)
			return hresultErr("CreateRenderTargetView(BlurMip)", hr)
		}
		srvDesc := D3D11_SHADER_RESOURCE_VIEW_DESC{Format: r.pixelFmt, ViewDimension: d3d11SRVDimensionTexture2D, Params: [4]uint32{0, 1, 0, 0}}
		if hr := comCall(r.dev.d3dDev, vtblID3D11DeviceCreateShaderResourceView, tex, uintptr(unsafe.Pointer(&srvDesc)), uintptr(unsafe.Pointer(&srv))); comFailed(hr) || srv == 0 {
			comRelease(rtv)
			comRelease(tex)
			return hresultErr("CreateShaderResourceView(BlurMip)", hr)
		}
		r.blurMips[i] = blurMip{tex: tex, rtv: rtv, srv: srv, w: mw, h: mh}
	}
	return nil
}

func (r *Renderer) releaseBlurPyramid() {
	for i := range blurPyramidLevels {
		comRelease(r.blurMips[i].srv)
		comRelease(r.blurMips[i].rtv)
		comRelease(r.blurMips[i].tex)
		r.blurMips[i] = blurMip{}
	}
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
	if hr := comCall(r.dev.d3dDev, vtblID3D11DeviceCreateTexture2D, uintptr(unsafe.Pointer(&desc)), 0, uintptr(unsafe.Pointer(&tex))); comFailed(hr) || tex == 0 {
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
