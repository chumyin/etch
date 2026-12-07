//go:build windows

package d3d11

import (
	"fmt"
	"math"
	"runtime"
	"sync"
	"sync/atomic"
	"unsafe"

	"github.com/ekesti/etch/gfx/gpu"
	"github.com/ekesti/etch/gfx/scene"
	"github.com/ekesti/etch/internal/gpu/d3d11/device"
)

var (
	sharedMu     sync.Mutex
	sharedDevice *Device
)

// Device owns the Direct3D 11 device, immediate context, optional D3D11.1 /
// DXGI 1.5 extensions, DXGI factory, shared DirectComposition device, compiled
// SM 5.0 shaders, and immutable pipeline state objects.
type Device struct {
	core         *device.Core
	d3dDev       uintptr
	d3dCtx       uintptr
	d3dCtx1      uintptr
	dxgiDev3     uintptr
	dxgiDev4     uintptr
	dxgiFactory2 uintptr
	dcompDev     uintptr
	software     bool

	hasMapNoOverwriteSRV bool
	hasClearView         bool
	unifiedMemory        bool

	ctxMu sync.Mutex

	vsQuad        uintptr
	vsSDF         uintptr
	vsFullscreen  uintptr
	vsCustom      uintptr
	vsCustomPass  uintptr
	primIdxLayout uintptr

	psSDF               uintptr
	psSDFRich           uintptr
	psGlyphMask         uintptr
	psGlyphColor        uintptr
	psGlyphSubpixel     uintptr
	psImage             uintptr
	psImageYCbCr        uintptr
	psClipMask          uintptr
	psCurve             uintptr
	psBlurDownsample    uintptr
	psBlurUpsample      uintptr
	psBackdropComposite uintptr
	psPassComposite     uintptr
	psPassBlend         uintptr
	psZeroClear         uintptr
	psStencilWrite      uintptr

	blendPremul       uintptr
	blendSubpixel     uintptr
	blendAdd          uintptr
	blendDisabled     uintptr
	blendNoColorWrite uintptr

	customPSMu sync.Mutex
	customPSs  map[customPSKey]uintptr

	dssDisabled     uintptr
	dssStencilWrite uintptr
	dssStencilTest  uintptr
	dssStencilClear uintptr

	rsScissor     uintptr
	samplerLinear uintptr
	samplerPoint  uintptr

	closed     atomic.Bool
	lost       atomic.Bool
	lostReason atomic.Uint32
}

// SharedDevice returns a process-wide shared D3D11 Device initialized once on
// demand. Callers should not call Close on the shared singleton unless tearing
// down the application.
func SharedDevice() (*Device, error) {
	sharedMu.Lock()
	defer sharedMu.Unlock()
	if sharedDevice != nil && !sharedDevice.closed.Load() && !sharedDevice.lost.Load() {
		return sharedDevice, nil
	}
	dev, err := NewDevice()
	if err != nil {
		return nil, err
	}
	sharedDevice = dev
	return dev, nil
}

// NewDevice creates a D3D11 Device requiring Feature Level 11_0, preferring
// the shared process-wide D3D11 Core when it meets Feature Level 11_0 and
// falling back to a dedicated Feature Level 11_0 device otherwise.
func NewDevice() (*Device, error) {
	var core *device.Core
	var d3dDev, d3dCtx uintptr
	var software bool
	var err error

	if shared, sErr := device.Shared(); sErr == nil && shared.FeatureLevel() >= 0xb000 {
		core = shared
		d3dDev = shared.D3DDev()
		d3dCtx = shared.D3DCtx()
		software = shared.Software()
	} else {
		if shared != nil {
			shared.Release()
		}
		d3dDev, d3dCtx, software, err = device.NewFeatureLevel11()
		if err != nil {
			return nil, err
		}
	}

	d := &Device{
		core:     core,
		d3dDev:   d3dDev,
		d3dCtx:   d3dCtx,
		software: software,
	}

	d.d3dCtx1 = comQueryInterface(d3dCtx, &IID_ID3D11DeviceContext1)

	var opts1 D3D11_FEATURE_DATA_D3D11_OPTIONS
	if hr := comCall3(d3dDev, vtblID3D11DeviceCheckFeatureSupport, d3d11FeatureD3D11Options, uintptr(unsafe.Pointer(&opts1)), unsafe.Sizeof(opts1)); !comFailed(hr) {
		d.hasMapNoOverwriteSRV = opts1.MapNoOverwriteOnDynamicBufferSRV != 0
		d.hasClearView = opts1.ClearView != 0
	}
	var opts2 D3D11_FEATURE_DATA_D3D11_OPTIONS2
	if hr := comCall3(d3dDev, vtblID3D11DeviceCheckFeatureSupport, d3d11FeatureD3D11Options2, uintptr(unsafe.Pointer(&opts2)), unsafe.Sizeof(opts2)); !comFailed(hr) {
		d.unifiedMemory = opts2.UnifiedMemoryArchitecture != 0
	}

	dxgiDev := comQueryInterface(d3dDev, &IID_IDXGIDevice)
	if dxgiDev == 0 {
		d.Close()
		return nil, fmt.Errorf("d3d11: ID3D11Device does not implement IDXGIDevice")
	}
	d.dxgiDev3 = comQueryInterface(d3dDev, &IID_IDXGIDevice3)
	d.dxgiDev4 = comQueryInterface(d3dDev, &IID_IDXGIDevice4)

	var adapter uintptr
	if hr := comCall1(dxgiDev, vtblIDXGIDeviceGetAdapter, uintptr(unsafe.Pointer(&adapter))); comFailed(hr) || adapter == 0 {
		comRelease(dxgiDev)
		d.Close()
		return nil, hresultErr("IDXGIDevice::GetAdapter", hr)
	}
	comRelease(dxgiDev)

	var factory2 uintptr
	hr := comCall2(adapter, vtblIDXGIObjectGetParent, uintptr(unsafe.Pointer(&IID_IDXGIFactory2)), uintptr(unsafe.Pointer(&factory2)))
	comRelease(adapter)
	if comFailed(hr) || factory2 == 0 {
		d.Close()
		return nil, hresultErr("IDXGIAdapter::GetParent(IDXGIFactory2)", hr)
	}
	d.dxgiFactory2 = factory2

	if err := d.compileShaders(); err != nil {
		d.Close()
		return nil, err
	}
	if err := d.createStates(); err != nil {
		d.Close()
		return nil, err
	}
	return d, nil
}

func (d *Device) lockCtx() {
	if d.core != nil {
		d.core.LockContext()
		return
	}
	d.ctxMu.Lock()
}

func (d *Device) unlockCtx() {
	if d.core != nil {
		d.core.UnlockContext()
		return
	}
	d.ctxMu.Unlock()
}

// IsLost reports whether the D3D11 device has observed device removal or reset.
func (d *Device) IsLost() bool {
	return d == nil || d.lost.Load() || (d.core != nil && d.core.IsLost())
}

// MarkLost queries ID3D11Device::GetDeviceRemovedReason, records device loss,
// and invalidates the shared singleton if d is the shared device.
func (d *Device) MarkLost() uintptr {
	if d == nil {
		return 0
	}
	var reason uintptr
	if d.core != nil {
		reason = d.core.MarkLost()
		if r := d.core.LostReason(); r != 0 {
			d.lostReason.Store(r)
		}
		d.lost.Store(true)
	} else {
		d.lockCtx()
		reason = d.markLostLocked()
		d.unlockCtx()
	}
	d.invalidateShared()
	return reason
}

func (d *Device) markLostLocked() uintptr {
	var reason uintptr
	if d.d3dDev != 0 && !d.closed.Load() {
		reason = comCall0(d.d3dDev, vtblID3D11DeviceGetDeviceRemovedReason)
		if comFailed(reason) {
			d.lostReason.Store(uint32(reason))
		}
	}
	if d.lostReason.Load() == 0 {
		d.lostReason.Store(dxgiErrorDeviceRemoved)
	}
	d.lost.Store(true)
	return reason
}

func (d *Device) lostError() error {
	reason := d.lostReason.Load()
	if reason == 0 && d.core != nil {
		reason = d.core.LostReason()
	}
	if reason == 0 {
		reason = dxgiErrorDeviceRemoved
	}
	return fmt.Errorf("%w (reason %#08x)", gpu.ErrDeviceLost, reason)
}

func (d *Device) invalidateShared() {
	sharedMu.Lock()
	if sharedDevice == d {
		sharedDevice = nil
	}
	sharedMu.Unlock()
}

// onDeviceLost invalidates the shared Device singleton and propagates device loss
// to d.core outside ctxMu so Core.MarkLost never deadlocks on ctxMu.
func (d *Device) onDeviceLost() {
	if d == nil {
		return
	}
	d.invalidateShared()
	if d.core != nil {
		d.core.MarkLost()
	}
}

func (d *Device) acquireDCompDevice() (uintptr, error) {
	if d.closed.Load() {
		return 0, fmt.Errorf("d3d11: device is closed")
	}
	if d.IsLost() {
		return 0, d.lostError()
	}
	if d.core != nil {
		return d.core.AcquireDComp()
	}
	d.lockCtx()
	defer d.unlockCtx()
	if d.closed.Load() {
		return 0, fmt.Errorf("d3d11: device is closed")
	}
	if d.lost.Load() {
		return 0, d.lostError()
	}
	if d.dcompDev == 0 {
		if err := procDCompositionCreateDevice.Find(); err != nil {
			return 0, fmt.Errorf("d3d11: dcomp.dll unavailable: %w", err)
		}
		dxgiDev := comQueryInterface(d.d3dDev, &IID_IDXGIDevice)
		if dxgiDev == 0 {
			return 0, fmt.Errorf("d3d11: IDXGIDevice query failed")
		}
		var dcompDev uintptr
		hr, _, _ := procDCompositionCreateDevice.Call(dxgiDev, uintptr(unsafe.Pointer(&IID_IDCompositionDevice)), uintptr(unsafe.Pointer(&dcompDev)))
		comRelease(dxgiDev)
		if comFailed(hr) || dcompDev == 0 {
			return 0, hresultErr("DCompositionCreateDevice", hr)
		}
		d.dcompDev = dcompDev
	}
	comAddRef(d.dcompDev)
	return d.dcompDev, nil
}

// Trim invokes IDXGIDevice3::Trim to release driver-internal temporary buffers.
func (d *Device) Trim() {
	if d == nil {
		return
	}
	d.lockCtx()
	defer d.unlockCtx()
	if d.closed.Load() || d.lost.Load() || d.dxgiDev3 == 0 {
		return
	}
	comCall0(d.dxgiDev3, vtblIDXGIDevice3Trim)
}

// Close releases all D3D11, DXGI, and DirectComposition COM interfaces held by Device.
func (d *Device) Close() {
	if d == nil {
		return
	}
	d.lockCtx()
	if d.closed.Load() {
		d.unlockCtx()
		return
	}
	d.closed.Store(true)

	for _, p := range []*uintptr{
		&d.vsQuad,
		&d.vsSDF,
		&d.vsFullscreen,
		&d.vsCustom,
		&d.vsCustomPass,
		&d.primIdxLayout,
		&d.psSDF,
		&d.psSDFRich,
		&d.psGlyphMask,
		&d.psGlyphColor,
		&d.psGlyphSubpixel,
		&d.psImage,
		&d.psImageYCbCr,
		&d.psClipMask,
		&d.psCurve,
		&d.psBlurDownsample,
		&d.psBlurUpsample,
		&d.psBackdropComposite,
		&d.psPassComposite,
		&d.psPassBlend,
		&d.psZeroClear,
		&d.psStencilWrite,
		&d.blendPremul,
		&d.blendSubpixel,
		&d.blendAdd,
		&d.blendDisabled,
		&d.blendNoColorWrite,
		&d.dssDisabled,
		&d.dssStencilWrite,
		&d.dssStencilTest,
		&d.dssStencilClear,
		&d.rsScissor,
		&d.samplerLinear,
		&d.samplerPoint,
		&d.dxgiFactory2,
		&d.dxgiDev4,
		&d.dxgiDev3,
		&d.d3dCtx1,
	} {
		comRelease(*p)
		*p = 0
	}
	d.releaseCustomPSs()
	core := d.core
	d.core = nil
	if core == nil {
		for _, p := range []*uintptr{&d.dcompDev, &d.d3dCtx, &d.d3dDev} {
			comRelease(*p)
			*p = 0
		}
		d.ctxMu.Unlock()
	} else {
		d.d3dCtx = 0
		d.d3dDev = 0
		core.UnlockContext()
		core.Release()
	}

	d.invalidateShared()
}

func (d *Device) compileShaders() error {
	vsSpecs := []struct {
		dst   *uintptr
		entry string
	}{
		{&d.vsQuad, "vs_quad"},
		{&d.vsSDF, "vs_sdf"},
		{&d.vsFullscreen, "vs_fullscreen"},
		{&d.vsCustom, "vs_custom"},
		{&d.vsCustomPass, "vs_custom_pass"},
	}
	for _, spec := range vsSpecs {
		bc, err := d3dCompile(shaderSource, spec.entry, "vs_5_0")
		if err != nil {
			return err
		}
		var shader uintptr
		hr := comCall4(
			d.d3dDev,
			vtblID3D11DeviceCreateVertexShader,
			uintptr(unsafe.Pointer(&bc[0])),
			uintptr(len(bc)),
			0,
			uintptr(unsafe.Pointer(&shader)),
		)
		if comFailed(hr) || shader == 0 {
			return hresultErr("CreateVertexShader("+spec.entry+")", hr)
		}
		*spec.dst = shader
		if spec.entry == "vs_quad" {
			semName := []byte("PRIM_INDEX\x00")
			elem := D3D11_INPUT_ELEMENT_DESC{
				SemanticName:         uintptr(unsafe.Pointer(&semName[0])),
				SemanticIndex:        0,
				Format:               dxgiFormatR32Uint,
				InputSlot:            0,
				AlignedByteOffset:    0,
				InputSlotClass:       d3d11InputPerInstanceData,
				InstanceDataStepRate: 1,
			}
			var layout uintptr
			lhr := comCall5(
				d.d3dDev,
				vtblID3D11DeviceCreateInputLayout,
				uintptr(unsafe.Pointer(&elem)),
				1,
				uintptr(unsafe.Pointer(&bc[0])),
				uintptr(len(bc)),
				uintptr(unsafe.Pointer(&layout)),
			)
			runtime.KeepAlive(semName)
			runtime.KeepAlive(bc)
			if comFailed(lhr) || layout == 0 {
				return hresultErr("CreateInputLayout(PRIM_INDEX)", lhr)
			}
			d.primIdxLayout = layout
		}
	}

	psSpecs := []struct {
		dst   *uintptr
		entry string
	}{
		{&d.psSDF, "ps_sdf"},
		{&d.psSDFRich, "ps_sdf_rich"},
		{&d.psGlyphMask, "ps_glyph_mask"},
		{&d.psGlyphColor, "ps_glyph_color"},
		{&d.psGlyphSubpixel, "ps_glyph_subpixel"},
		{&d.psImage, "ps_image"},
		{&d.psImageYCbCr, "ps_image_ycbcr"},
		{&d.psClipMask, "ps_clip_mask"},
		{&d.psCurve, "ps_curve"},
		{&d.psBlurDownsample, "ps_blur_downsample"},
		{&d.psBlurUpsample, "ps_blur_upsample"},
		{&d.psBackdropComposite, "ps_backdrop_composite"},
		{&d.psPassComposite, "ps_pass_composite"},
		{&d.psPassBlend, "ps_pass_blend"},
		{&d.psZeroClear, "ps_zero_clear"},
		{&d.psStencilWrite, "ps_stencil_write"},
	}
	for _, spec := range psSpecs {
		bc, err := d3dCompile(shaderSource, spec.entry, "ps_5_0")
		if err != nil {
			return err
		}
		var shader uintptr
		hr := comCall4(
			d.d3dDev,
			vtblID3D11DeviceCreatePixelShader,
			uintptr(unsafe.Pointer(&bc[0])),
			uintptr(len(bc)),
			0,
			uintptr(unsafe.Pointer(&shader)),
		)
		if comFailed(hr) || shader == 0 {
			return hresultErr("CreatePixelShader("+spec.entry+")", hr)
		}
		*spec.dst = shader
	}
	return nil
}

func (d *Device) createStates() error {
	var err error
	if d.blendPremul, err = d.createBlendState(true, false, d3d11ColorWriteEnableAll); err != nil {
		return err
	}
	if d.blendSubpixel, err = d.createBlendState(true, true, d3d11ColorWriteEnableAll); err != nil {
		return err
	}
	if d.blendAdd, err = d.createAddBlendState(); err != nil {
		return err
	}
	if d.blendDisabled, err = d.createBlendState(false, false, d3d11ColorWriteEnableAll); err != nil {
		return err
	}
	if d.blendNoColorWrite, err = d.createBlendState(false, false, 0); err != nil {
		return err
	}

	if d.dssDisabled, err = d.createDepthStencilState(false, 0xFF, d3d11StencilOpKeep, d3d11ComparisonAlways); err != nil {
		return err
	}
	if d.dssStencilWrite, err = d.createDepthStencilState(true, 0xFF, d3d11StencilOpReplace, d3d11ComparisonAlways); err != nil {
		return err
	}
	if d.dssStencilTest, err = d.createDepthStencilState(true, 0x00, d3d11StencilOpKeep, d3d11ComparisonEqual); err != nil {
		return err
	}
	if d.dssStencilClear, err = d.createDepthStencilState(true, 0xFF, d3d11StencilOpZero, d3d11ComparisonAlways); err != nil {
		return err
	}

	rsDesc := D3D11_RASTERIZER_DESC{
		FillMode:        d3d11FillSolid,
		CullMode:        d3d11CullNone,
		DepthClipEnable: 1,
		ScissorEnable:   1,
	}
	if hr := comCall2(d.d3dDev, vtblID3D11DeviceCreateRasterizerState, uintptr(unsafe.Pointer(&rsDesc)), uintptr(unsafe.Pointer(&d.rsScissor))); comFailed(hr) {
		return hresultErr("CreateRasterizerState", hr)
	}

	sampDesc := D3D11_SAMPLER_DESC{
		Filter:         d3d11FilterMinMagMipLinear,
		AddressU:       d3d11TextureAddressClamp,
		AddressV:       d3d11TextureAddressClamp,
		AddressW:       d3d11TextureAddressClamp,
		MaxAnisotropy:  1,
		ComparisonFunc: d3d11ComparisonNever,
		MinLOD:         0,
		MaxLOD:         math.MaxFloat32,
	}
	if hr := comCall2(d.d3dDev, vtblID3D11DeviceCreateSamplerState, uintptr(unsafe.Pointer(&sampDesc)), uintptr(unsafe.Pointer(&d.samplerLinear))); comFailed(hr) {
		return hresultErr("CreateSamplerState(Linear)", hr)
	}
	sampDesc.Filter = d3d11FilterMinMagMipPoint
	if hr := comCall2(d.d3dDev, vtblID3D11DeviceCreateSamplerState, uintptr(unsafe.Pointer(&sampDesc)), uintptr(unsafe.Pointer(&d.samplerPoint))); comFailed(hr) {
		return hresultErr("CreateSamplerState(Point)", hr)
	}
	return nil
}

func (d *Device) createBlendState(enable, dualSource bool, writeMask uint8) (uintptr, error) {
	defaultRT := D3D11_RENDER_TARGET_BLEND_DESC{
		SrcBlend:              d3d11BlendOne,
		DestBlend:             d3d11BlendZero,
		BlendOp:               d3d11BlendOpAdd,
		SrcBlendAlpha:         d3d11BlendOne,
		DestBlendAlpha:        d3d11BlendZero,
		BlendOpAlpha:          d3d11BlendOpAdd,
		RenderTargetWriteMask: d3d11ColorWriteEnableAll,
	}
	rt := defaultRT
	rt.RenderTargetWriteMask = writeMask
	if enable {
		rt.BlendEnable = 1
		if dualSource {
			rt.DestBlend = d3d11BlendInvSrc1Color
			rt.DestBlendAlpha = d3d11BlendInvSrc1Alpha
		} else {
			rt.DestBlend = d3d11BlendInvSrcAlpha
			rt.DestBlendAlpha = d3d11BlendInvSrcAlpha
		}
	}
	var desc D3D11_BLEND_DESC
	for i := range desc.RenderTarget {
		desc.RenderTarget[i] = defaultRT
	}
	desc.RenderTarget[0] = rt
	var out uintptr
	if hr := comCall2(d.d3dDev, vtblID3D11DeviceCreateBlendState, uintptr(unsafe.Pointer(&desc)), uintptr(unsafe.Pointer(&out))); comFailed(hr) {
		return 0, hresultErr("CreateBlendState", hr)
	}
	return out, nil
}

func (d *Device) createAddBlendState() (uintptr, error) {
	rt := D3D11_RENDER_TARGET_BLEND_DESC{
		BlendEnable:           1,
		SrcBlend:              d3d11BlendOne,
		DestBlend:             d3d11BlendOne,
		BlendOp:               d3d11BlendOpAdd,
		SrcBlendAlpha:         d3d11BlendOne,
		DestBlendAlpha:        d3d11BlendOne,
		BlendOpAlpha:          d3d11BlendOpAdd,
		RenderTargetWriteMask: d3d11ColorWriteEnableAll,
	}
	var desc D3D11_BLEND_DESC
	for i := range desc.RenderTarget {
		desc.RenderTarget[i] = rt
	}
	var out uintptr
	if hr := comCall2(d.d3dDev, vtblID3D11DeviceCreateBlendState, uintptr(unsafe.Pointer(&desc)), uintptr(unsafe.Pointer(&out))); comFailed(hr) {
		return 0, hresultErr("CreateBlendState(Add)", hr)
	}
	return out, nil
}

func (d *Device) createDepthStencilState(stencilEnable bool, writeMask uint8, stencilOp, stencilFunc uint32) (uintptr, error) {
	defaultOp := D3D11_DEPTH_STENCILOP_DESC{
		StencilFailOp:      d3d11StencilOpKeep,
		StencilDepthFailOp: d3d11StencilOpKeep,
		StencilPassOp:      d3d11StencilOpKeep,
		StencilFunc:        d3d11ComparisonAlways,
	}
	desc := D3D11_DEPTH_STENCIL_DESC{
		DepthEnable:      0,
		DepthFunc:        d3d11ComparisonAlways,
		StencilReadMask:  0xFF,
		StencilWriteMask: writeMask,
		FrontFace:        defaultOp,
		BackFace:         defaultOp,
	}
	if stencilEnable {
		desc.StencilEnable = 1
		op := defaultOp
		op.StencilPassOp = stencilOp
		op.StencilFunc = stencilFunc
		desc.FrontFace = op
		desc.BackFace = op
	}
	var out uintptr
	if hr := comCall2(d.d3dDev, vtblID3D11DeviceCreateDepthStencilState, uintptr(unsafe.Pointer(&desc)), uintptr(unsafe.Pointer(&out))); comFailed(hr) {
		return 0, hresultErr("CreateDepthStencilState", hr)
	}
	return out, nil
}

func (d *Device) shaderPairForClass(c scene.ShaderClass) (vs, ps, blend uintptr) {
	switch c {
	case scene.ShaderGlyphMask:
		return d.vsQuad, d.psGlyphMask, d.blendPremul
	case scene.ShaderGlyphColor:
		return d.vsQuad, d.psGlyphColor, d.blendPremul
	case scene.ShaderGlyphSubpixel:
		return d.vsQuad, d.psGlyphSubpixel, d.blendSubpixel
	case scene.ShaderImage:
		return d.vsQuad, d.psImage, d.blendPremul
	case scene.ShaderClipMask:
		return d.vsQuad, d.psClipMask, d.blendPremul
	case scene.ShaderSDF:
		return d.vsSDF, d.psSDF, d.blendPremul
	case scene.ShaderSDFRich:
		return d.vsSDF, d.psSDFRich, d.blendPremul
	case scene.ShaderCurve:
		return d.vsQuad, d.psCurve, d.blendPremul
	default:
		return d.vsSDF, d.psSDF, d.blendPremul
	}
}

// D3D11Device returns the underlying ID3D11Device COM pointer for native interop.
func (d *Device) D3D11Device() uintptr {
	if d == nil {
		return 0
	}
	return d.d3dDev
}

// D3D11Context returns the underlying ID3D11DeviceContext COM pointer for native interop.
func (d *Device) D3D11Context() uintptr {
	if d == nil {
		return 0
	}
	return d.d3dCtx
}

// LockContext acquires the immediate-context mutex for external D3D11 work.
func (d *Device) LockContext() {
	if d != nil {
		d.lockCtx()
	}
}

// UnlockContext releases the immediate-context mutex after external D3D11 work.
func (d *Device) UnlockContext() {
	if d != nil {
		d.unlockCtx()
	}
}
