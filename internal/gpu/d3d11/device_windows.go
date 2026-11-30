//go:build windows

package d3d11

import (
	"fmt"
	"math"
	"sync"
	"unsafe"

	"github.com/ekesti/etch/internal/gpu/d3d11/device"
	"github.com/ekesti/etch/internal/scene"
)

var (
	sharedMu     sync.Mutex
	sharedDevice *Device
)

// Device owns the Direct3D 11 device, immediate context, DXGI factory,
// compiled SM 5.0 shaders, and immutable pipeline state objects.
type Device struct {
	d3dDev       uintptr
	d3dCtx       uintptr
	dxgiDev3     uintptr
	dxgiFactory2 uintptr
	software     bool

	ctxMu sync.Mutex

	vs map[string]uintptr
	ps map[string]uintptr

	blendPremul       uintptr
	blendSubpixel     uintptr
	blendDisabled     uintptr
	blendNoColorWrite uintptr

	dssDisabled     uintptr
	dssStencilWrite uintptr
	dssStencilTest  uintptr

	rsScissor     uintptr
	samplerLinear uintptr

	closed bool
}

// SharedDevice returns a process-wide shared D3D11 Device initialized once on
// demand. Callers should not call Close on the shared singleton unless tearing
// down the application.
func SharedDevice() (*Device, error) {
	sharedMu.Lock()
	defer sharedMu.Unlock()
	if sharedDevice != nil && !sharedDevice.closed {
		return sharedDevice, nil
	}
	dev, err := NewDevice()
	if err != nil {
		return nil, err
	}
	sharedDevice = dev
	return dev, nil
}

// NewDevice creates an isolated D3D11 Device, immediate context, DXGI 1.2+
// factory, SM 5.0 vertex/pixel shaders, blend/depth-stencil/rasterizer states,
// and linear sampler state.
func NewDevice() (*Device, error) {
	d3dDev, d3dCtx, software, err := device.New()
	if err != nil {
		return nil, err
	}

	d := &Device{
		d3dDev:   d3dDev,
		d3dCtx:   d3dCtx,
		software: software,
		vs:       make(map[string]uintptr, 4),
		ps:       make(map[string]uintptr, 12),
	}

	dxgiDev := comQueryInterface(d3dDev, &IID_IDXGIDevice)
	if dxgiDev == 0 {
		d.Close()
		return nil, fmt.Errorf("d3d11: ID3D11Device does not implement IDXGIDevice")
	}
	d.dxgiDev3 = comQueryInterface(d3dDev, &IID_IDXGIDevice3)

	var adapter uintptr
	if hr := comCall(dxgiDev, vtblIDXGIDeviceGetAdapter, uintptr(unsafe.Pointer(&adapter))); comFailed(hr) || adapter == 0 {
		comRelease(dxgiDev)
		d.Close()
		return nil, hresultErr("IDXGIDevice::GetAdapter", hr)
	}
	comRelease(dxgiDev)

	var factory2 uintptr
	hr := comCall(adapter, vtblIDXGIObjectGetParent, uintptr(unsafe.Pointer(&IID_IDXGIFactory2)), uintptr(unsafe.Pointer(&factory2)))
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

// Trim invokes IDXGIDevice3::Trim to release driver-internal temporary buffers.
func (d *Device) Trim() {
	if d == nil || d.closed || d.dxgiDev3 == 0 {
		return
	}
	d.ctxMu.Lock()
	comCall(d.dxgiDev3, vtblIDXGIDevice3Trim)
	d.ctxMu.Unlock()
}

// Close releases all D3D11 and DXGI COM interfaces held by Device.
func (d *Device) Close() {
	if d == nil || d.closed {
		return
	}
	d.closed = true

	for _, s := range d.vs {
		comRelease(s)
	}
	clear(d.vs)
	for _, s := range d.ps {
		comRelease(s)
	}
	clear(d.ps)

	for _, p := range []*uintptr{
		&d.blendPremul,
		&d.blendSubpixel,
		&d.blendDisabled,
		&d.blendNoColorWrite,
		&d.dssDisabled,
		&d.dssStencilWrite,
		&d.dssStencilTest,
		&d.rsScissor,
		&d.samplerLinear,
		&d.dxgiFactory2,
		&d.dxgiDev3,
		&d.d3dCtx,
		&d.d3dDev,
	} {
		comRelease(*p)
		*p = 0
	}
}

func (d *Device) compileShaders() error {
	vsEntries := []string{"vs_quad", "vs_shadow", "vs_fullscreen"}
	for _, entry := range vsEntries {
		bc, err := d3dCompile(shaderSource, entry, "vs_5_0")
		if err != nil {
			return err
		}
		var shader uintptr
		hr := comCall(
			d.d3dDev,
			vtblID3D11DeviceCreateVertexShader,
			uintptr(unsafe.Pointer(&bc[0])),
			uintptr(len(bc)),
			0,
			uintptr(unsafe.Pointer(&shader)),
		)
		if comFailed(hr) || shader == 0 {
			return hresultErr("CreateVertexShader("+entry+")", hr)
		}
		d.vs[entry] = shader
	}

	psEntries := []string{
		"ps_rect", "ps_shadow", "ps_glyph_mask", "ps_glyph_color",
		"ps_glyph_subpixel", "ps_image", "ps_clip_mask",
		"ps_clear", "ps_blur_downsample", "ps_blur_upsample",
		"ps_backdrop_composite", "ps_stencil_write",
	}
	for _, entry := range psEntries {
		bc, err := d3dCompile(shaderSource, entry, "ps_5_0")
		if err != nil {
			return err
		}
		var shader uintptr
		hr := comCall(
			d.d3dDev,
			vtblID3D11DeviceCreatePixelShader,
			uintptr(unsafe.Pointer(&bc[0])),
			uintptr(len(bc)),
			0,
			uintptr(unsafe.Pointer(&shader)),
		)
		if comFailed(hr) || shader == 0 {
			return hresultErr("CreatePixelShader("+entry+")", hr)
		}
		d.ps[entry] = shader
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
	if d.blendDisabled, err = d.createBlendState(false, false, d3d11ColorWriteEnableAll); err != nil {
		return err
	}
	if d.blendNoColorWrite, err = d.createBlendState(false, false, 0); err != nil {
		return err
	}

	if d.dssDisabled, err = d.createDepthStencilState(false, false); err != nil {
		return err
	}
	if d.dssStencilWrite, err = d.createDepthStencilState(true, true); err != nil {
		return err
	}
	if d.dssStencilTest, err = d.createDepthStencilState(true, false); err != nil {
		return err
	}

	rsDesc := D3D11_RASTERIZER_DESC{
		FillMode:        d3d11FillSolid,
		CullMode:        d3d11CullNone,
		DepthClipEnable: 1,
		ScissorEnable:   1,
	}
	if hr := comCall(d.d3dDev, vtblID3D11DeviceCreateRasterizerState, uintptr(unsafe.Pointer(&rsDesc)), uintptr(unsafe.Pointer(&d.rsScissor))); comFailed(hr) {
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
	if hr := comCall(d.d3dDev, vtblID3D11DeviceCreateSamplerState, uintptr(unsafe.Pointer(&sampDesc)), uintptr(unsafe.Pointer(&d.samplerLinear))); comFailed(hr) {
		return hresultErr("CreateSamplerState", hr)
	}
	return nil
}

func (d *Device) createBlendState(enable, dualSource bool, writeMask uint8) (uintptr, error) {
	var rt D3D11_RENDER_TARGET_BLEND_DESC
	rt.RenderTargetWriteMask = writeMask
	if enable {
		rt.BlendEnable = 1
		rt.SrcBlend = d3d11BlendOne
		rt.BlendOp = d3d11BlendOpAdd
		rt.SrcBlendAlpha = d3d11BlendOne
		rt.BlendOpAlpha = d3d11BlendOpAdd
		if dualSource {
			rt.DestBlend = d3d11BlendInvSrc1Color
			rt.DestBlendAlpha = d3d11BlendInvSrc1Alpha
		} else {
			rt.DestBlend = d3d11BlendInvSrcAlpha
			rt.DestBlendAlpha = d3d11BlendInvSrcAlpha
		}
	}
	desc := D3D11_BLEND_DESC{}
	desc.RenderTarget[0] = rt
	var out uintptr
	if hr := comCall(d.d3dDev, vtblID3D11DeviceCreateBlendState, uintptr(unsafe.Pointer(&desc)), uintptr(unsafe.Pointer(&out))); comFailed(hr) {
		return 0, hresultErr("CreateBlendState", hr)
	}
	return out, nil
}

func (d *Device) createDepthStencilState(stencilEnable, writePass bool) (uintptr, error) {
	desc := D3D11_DEPTH_STENCIL_DESC{
		DepthEnable: 0,
	}
	if stencilEnable {
		desc.StencilEnable = 1
		desc.StencilReadMask = 0xFF
		op := D3D11_DEPTH_STENCILOP_DESC{
			StencilFailOp:      d3d11StencilOpKeep,
			StencilDepthFailOp: d3d11StencilOpKeep,
		}
		if writePass {
			desc.StencilWriteMask = 0xFF
			op.StencilPassOp = d3d11StencilOpReplace
			op.StencilFunc = d3d11ComparisonAlways
		} else {
			desc.StencilWriteMask = 0x00
			op.StencilPassOp = d3d11StencilOpKeep
			op.StencilFunc = d3d11ComparisonEqual
		}
		desc.FrontFace = op
		desc.BackFace = op
	}
	var out uintptr
	if hr := comCall(d.d3dDev, vtblID3D11DeviceCreateDepthStencilState, uintptr(unsafe.Pointer(&desc)), uintptr(unsafe.Pointer(&out))); comFailed(hr) {
		return 0, hresultErr("CreateDepthStencilState", hr)
	}
	return out, nil
}

func (d *Device) shaderPairForClass(c scene.ShaderClass) (vs, ps, blend uintptr) {
	switch c {
	case scene.ShaderGlyphMask:
		return d.vs["vs_quad"], d.ps["ps_glyph_mask"], d.blendPremul
	case scene.ShaderGlyphColor:
		return d.vs["vs_quad"], d.ps["ps_glyph_color"], d.blendPremul
	case scene.ShaderGlyphSubpixel:
		return d.vs["vs_quad"], d.ps["ps_glyph_subpixel"], d.blendSubpixel
	case scene.ShaderImage:
		return d.vs["vs_quad"], d.ps["ps_image"], d.blendPremul
	case scene.ShaderShadow:
		return d.vs["vs_shadow"], d.ps["ps_shadow"], d.blendPremul
	case scene.ShaderClipMask:
		return d.vs["vs_quad"], d.ps["ps_clip_mask"], d.blendPremul
	default:
		return d.vs["vs_quad"], d.ps["ps_rect"], d.blendPremul
	}
}
