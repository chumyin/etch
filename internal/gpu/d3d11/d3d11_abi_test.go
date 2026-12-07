package d3d11

import (
	"encoding/binary"
	"errors"
	"regexp"
	"runtime"
	"strconv"
	"strings"
	"testing"
	"unsafe"

	"github.com/ekesti/etch/gfx/gpu"
	"github.com/ekesti/etch/gfx/scene"
	"github.com/ekesti/etch/internal/os/driver"
)

func TestD3D11StructSizesAndOffsets(t *testing.T) {
	ptrSize := unsafe.Sizeof(uintptr(0))
	if ptrSize != 8 {
		t.Skipf("64-bit Windows ABI layout test requires 64-bit pointers (got %d)", ptrSize)
	}

	sizeTests := []struct {
		name string
		got  uintptr
		want uintptr
	}{
		{"GUID", unsafe.Sizeof(GUID{}), 16},
		{"FrameUniforms", unsafe.Sizeof(FrameUniforms{}), 48},
		{"BlurUniforms", unsafe.Sizeof(BlurUniforms{}), 112},
		{"DXGI_RATIONAL", unsafe.Sizeof(DXGI_RATIONAL{}), 8},
		{"DXGI_SAMPLE_DESC", unsafe.Sizeof(DXGI_SAMPLE_DESC{}), 8},
		{"DXGI_RGBA", unsafe.Sizeof(DXGI_RGBA{}), 16},
		{"DXGI_SWAP_CHAIN_DESC1", unsafe.Sizeof(DXGI_SWAP_CHAIN_DESC1{}), 48},
		{"DXGI_PRESENT_PARAMETERS", unsafe.Sizeof(DXGI_PRESENT_PARAMETERS{}), 32},
		{"D3D11_BUFFER_DESC", unsafe.Sizeof(D3D11_BUFFER_DESC{}), 24},
		{"D3D11_SUBRESOURCE_DATA", unsafe.Sizeof(D3D11_SUBRESOURCE_DATA{}), 16},
		{"D3D11_TEXTURE2D_DESC", unsafe.Sizeof(D3D11_TEXTURE2D_DESC{}), 44},
		{"D3D11_SHADER_RESOURCE_VIEW_DESC", unsafe.Sizeof(D3D11_SHADER_RESOURCE_VIEW_DESC{}), 24},
		{"D3D11_RENDER_TARGET_VIEW_DESC", unsafe.Sizeof(D3D11_RENDER_TARGET_VIEW_DESC{}), 20},
		{"D3D11_DEPTH_STENCIL_VIEW_DESC", unsafe.Sizeof(D3D11_DEPTH_STENCIL_VIEW_DESC{}), 24},
		{"D3D11_VIEWPORT", unsafe.Sizeof(D3D11_VIEWPORT{}), 24},
		{"D3D11_RECT", unsafe.Sizeof(D3D11_RECT{}), 16},
		{"D3D11_BOX", unsafe.Sizeof(D3D11_BOX{}), 24},
		{"D3D11_RENDER_TARGET_BLEND_DESC", unsafe.Sizeof(D3D11_RENDER_TARGET_BLEND_DESC{}), 32},
		{"D3D11_BLEND_DESC", unsafe.Sizeof(D3D11_BLEND_DESC{}), 264},
		{"D3D11_DEPTH_STENCILOP_DESC", unsafe.Sizeof(D3D11_DEPTH_STENCILOP_DESC{}), 16},
		{"D3D11_DEPTH_STENCIL_DESC", unsafe.Sizeof(D3D11_DEPTH_STENCIL_DESC{}), 52},
		{"D3D11_RASTERIZER_DESC", unsafe.Sizeof(D3D11_RASTERIZER_DESC{}), 40},
		{"D3D11_SAMPLER_DESC", unsafe.Sizeof(D3D11_SAMPLER_DESC{}), 52},
		{"D3D11_MAPPED_SUBRESOURCE", unsafe.Sizeof(D3D11_MAPPED_SUBRESOURCE{}), 16},
		{"D3D11_INPUT_ELEMENT_DESC", unsafe.Sizeof(D3D11_INPUT_ELEMENT_DESC{}), 32},
		{"D3D11_FEATURE_DATA_D3D11_OPTIONS", unsafe.Sizeof(D3D11_FEATURE_DATA_D3D11_OPTIONS{}), 56},
		{"D3D11_FEATURE_DATA_D3D11_OPTIONS2", unsafe.Sizeof(D3D11_FEATURE_DATA_D3D11_OPTIONS2{}), 32},
		{"scene.Primitive", unsafe.Sizeof(scene.Primitive{}), 64},
		{"scene.LayerGPU", unsafe.Sizeof(scene.LayerGPU{}), 64},
		{"scene.ClipNodeGPU", unsafe.Sizeof(scene.ClipNodeGPU{}), 64},
		{"scene.BrushGPU", unsafe.Sizeof(scene.BrushGPU{}), 64},
		{"scene.GradientStopGPU", unsafe.Sizeof(scene.GradientStopGPU{}), 32},
		{"scene.ParamEntry", unsafe.Sizeof(scene.ParamEntry{}), 32},
		{"scene.Transform3DGPU", unsafe.Sizeof(scene.Transform3DGPU{}), 128},
		{"scene.CurveSegGPU", unsafe.Sizeof(scene.CurveSegGPU{}), 32},
		{"scene.CurveBandGPU", unsafe.Sizeof(scene.CurveBandGPU{}), 8},
		{"scene.CurveShapeGPU", unsafe.Sizeof(scene.CurveShapeGPU{}), 32},
	}
	for _, tc := range sizeTests {
		if tc.got != tc.want {
			t.Errorf("sizeof(%s) = %d, want %d", tc.name, tc.got, tc.want)
		}
	}

	offsetTests := []struct {
		name string
		got  uintptr
		want uintptr
	}{
		{"DXGI_SWAP_CHAIN_DESC1.SampleDesc", unsafe.Offsetof(DXGI_SWAP_CHAIN_DESC1{}.SampleDesc), 16},
		{"DXGI_SWAP_CHAIN_DESC1.BufferUsage", unsafe.Offsetof(DXGI_SWAP_CHAIN_DESC1{}.BufferUsage), 24},
		{"DXGI_SWAP_CHAIN_DESC1.SwapEffect", unsafe.Offsetof(DXGI_SWAP_CHAIN_DESC1{}.SwapEffect), 36},
		{"DXGI_SWAP_CHAIN_DESC1.AlphaMode", unsafe.Offsetof(DXGI_SWAP_CHAIN_DESC1{}.AlphaMode), 40},
		{"DXGI_SWAP_CHAIN_DESC1.Flags", unsafe.Offsetof(DXGI_SWAP_CHAIN_DESC1{}.Flags), 44},
		{"DXGI_PRESENT_PARAMETERS.PDirtyRects", unsafe.Offsetof(DXGI_PRESENT_PARAMETERS{}.PDirtyRects), 8},
		{"DXGI_PRESENT_PARAMETERS.PScrollRect", unsafe.Offsetof(DXGI_PRESENT_PARAMETERS{}.PScrollRect), 16},
		{"DXGI_PRESENT_PARAMETERS.PScrollOffset", unsafe.Offsetof(DXGI_PRESENT_PARAMETERS{}.PScrollOffset), 24},
		{"D3D11_BUFFER_DESC.StructureByteStride", unsafe.Offsetof(D3D11_BUFFER_DESC{}.StructureByteStride), 20},
		{"D3D11_SUBRESOURCE_DATA.SysMemPitch", unsafe.Offsetof(D3D11_SUBRESOURCE_DATA{}.SysMemPitch), 8},
		{"D3D11_SUBRESOURCE_DATA.SysMemSlicePitch", unsafe.Offsetof(D3D11_SUBRESOURCE_DATA{}.SysMemSlicePitch), 12},
		{"D3D11_TEXTURE2D_DESC.Format", unsafe.Offsetof(D3D11_TEXTURE2D_DESC{}.Format), 16},
		{"D3D11_TEXTURE2D_DESC.SampleDesc", unsafe.Offsetof(D3D11_TEXTURE2D_DESC{}.SampleDesc), 20},
		{"D3D11_TEXTURE2D_DESC.Usage", unsafe.Offsetof(D3D11_TEXTURE2D_DESC{}.Usage), 28},
		{"D3D11_TEXTURE2D_DESC.BindFlags", unsafe.Offsetof(D3D11_TEXTURE2D_DESC{}.BindFlags), 32},
		{"D3D11_SHADER_RESOURCE_VIEW_DESC.Params", unsafe.Offsetof(D3D11_SHADER_RESOURCE_VIEW_DESC{}.Params), 8},
		{"D3D11_RENDER_TARGET_VIEW_DESC.Params", unsafe.Offsetof(D3D11_RENDER_TARGET_VIEW_DESC{}.Params), 8},
		{"D3D11_DEPTH_STENCIL_VIEW_DESC.Params", unsafe.Offsetof(D3D11_DEPTH_STENCIL_VIEW_DESC{}.Params), 12},
		{"D3D11_BLEND_DESC.RenderTarget", unsafe.Offsetof(D3D11_BLEND_DESC{}.RenderTarget), 8},
		{"D3D11_RENDER_TARGET_BLEND_DESC.RenderTargetWriteMask", unsafe.Offsetof(D3D11_RENDER_TARGET_BLEND_DESC{}.RenderTargetWriteMask), 28},
		{"D3D11_DEPTH_STENCIL_DESC.StencilEnable", unsafe.Offsetof(D3D11_DEPTH_STENCIL_DESC{}.StencilEnable), 12},
		{"D3D11_DEPTH_STENCIL_DESC.StencilReadMask", unsafe.Offsetof(D3D11_DEPTH_STENCIL_DESC{}.StencilReadMask), 16},
		{"D3D11_DEPTH_STENCIL_DESC.StencilWriteMask", unsafe.Offsetof(D3D11_DEPTH_STENCIL_DESC{}.StencilWriteMask), 17},
		{"D3D11_DEPTH_STENCIL_DESC.FrontFace", unsafe.Offsetof(D3D11_DEPTH_STENCIL_DESC{}.FrontFace), 20},
		{"D3D11_DEPTH_STENCIL_DESC.BackFace", unsafe.Offsetof(D3D11_DEPTH_STENCIL_DESC{}.BackFace), 36},
		{"D3D11_RASTERIZER_DESC.ScissorEnable", unsafe.Offsetof(D3D11_RASTERIZER_DESC{}.ScissorEnable), 28},
		{"D3D11_SAMPLER_DESC.BorderColor", unsafe.Offsetof(D3D11_SAMPLER_DESC{}.BorderColor), 28},
		{"D3D11_SAMPLER_DESC.MaxLOD", unsafe.Offsetof(D3D11_SAMPLER_DESC{}.MaxLOD), 48},
		{"D3D11_MAPPED_SUBRESOURCE.RowPitch", unsafe.Offsetof(D3D11_MAPPED_SUBRESOURCE{}.RowPitch), 8},
		{"D3D11_MAPPED_SUBRESOURCE.DepthPitch", unsafe.Offsetof(D3D11_MAPPED_SUBRESOURCE{}.DepthPitch), 12},
		{"D3D11_INPUT_ELEMENT_DESC.SemanticIndex", unsafe.Offsetof(D3D11_INPUT_ELEMENT_DESC{}.SemanticIndex), 8},
		{"D3D11_INPUT_ELEMENT_DESC.Format", unsafe.Offsetof(D3D11_INPUT_ELEMENT_DESC{}.Format), 12},
		{"D3D11_INPUT_ELEMENT_DESC.InputSlot", unsafe.Offsetof(D3D11_INPUT_ELEMENT_DESC{}.InputSlot), 16},
		{"D3D11_INPUT_ELEMENT_DESC.AlignedByteOffset", unsafe.Offsetof(D3D11_INPUT_ELEMENT_DESC{}.AlignedByteOffset), 20},
		{"D3D11_INPUT_ELEMENT_DESC.InputSlotClass", unsafe.Offsetof(D3D11_INPUT_ELEMENT_DESC{}.InputSlotClass), 24},
		{"D3D11_INPUT_ELEMENT_DESC.InstanceDataStepRate", unsafe.Offsetof(D3D11_INPUT_ELEMENT_DESC{}.InstanceDataStepRate), 28},
		{"D3D11_FEATURE_DATA_D3D11_OPTIONS.ClearView", unsafe.Offsetof(D3D11_FEATURE_DATA_D3D11_OPTIONS{}.ClearView), 16},
		{"D3D11_FEATURE_DATA_D3D11_OPTIONS.MapNoOverwriteOnDynamicBufferSRV", unsafe.Offsetof(D3D11_FEATURE_DATA_D3D11_OPTIONS{}.MapNoOverwriteOnDynamicBufferSRV), 36},
		{"D3D11_FEATURE_DATA_D3D11_OPTIONS2.UnifiedMemoryArchitecture", unsafe.Offsetof(D3D11_FEATURE_DATA_D3D11_OPTIONS2{}.UnifiedMemoryArchitecture), 28},
		{"FrameUniforms.ParamCount", unsafe.Offsetof(FrameUniforms{}.ParamCount), 12},
		{"FrameUniforms.ClipCount", unsafe.Offsetof(FrameUniforms{}.ClipCount), 16},
		{"FrameUniforms.BrushCount", unsafe.Offsetof(FrameUniforms{}.BrushCount), 20},
		{"FrameUniforms.ImageIsA8", unsafe.Offsetof(FrameUniforms{}.ImageIsA8), 24},
		{"FrameUniforms.Flags", unsafe.Offsetof(FrameUniforms{}.Flags), 28},
		{"FrameUniforms.PassOriginX", unsafe.Offsetof(FrameUniforms{}.PassOriginX), 32},
		{"FrameUniforms.PassOriginY", unsafe.Offsetof(FrameUniforms{}.PassOriginY), 36},
		{"FrameUniforms.StopCount", unsafe.Offsetof(FrameUniforms{}.StopCount), 40},
		{"FrameUniforms.Xform3DCount", unsafe.Offsetof(FrameUniforms{}.Xform3DCount), 44},
		{"BlurUniforms.TexelX", unsafe.Offsetof(BlurUniforms{}.TexelX), 48},
		{"BlurUniforms.HasTint", unsafe.Offsetof(BlurUniforms{}.HasTint), 64},
		{"BlurUniforms.LayerID", unsafe.Offsetof(BlurUniforms{}.LayerID), 68},
		{"BlurUniforms.Scale", unsafe.Offsetof(BlurUniforms{}.Scale), 72},
		{"BlurUniforms.ClipCount", unsafe.Offsetof(BlurUniforms{}.ClipCount), 76},
		{"BlurUniforms.Aux0", unsafe.Offsetof(BlurUniforms{}.Aux0), 80},
		{"BlurUniforms.Aux1", unsafe.Offsetof(BlurUniforms{}.Aux1), 84},
		{"BlurUniforms.Aux2", unsafe.Offsetof(BlurUniforms{}.Aux2), 88},
		{"BlurUniforms.Flags", unsafe.Offsetof(BlurUniforms{}.Flags), 92},
		{"BlurUniforms.ColorFilter", unsafe.Offsetof(BlurUniforms{}.ColorFilter), 96},
		{"scene.Primitive.Flags", unsafe.Offsetof(scene.Primitive{}.Flags), 2},
		{"scene.Primitive.LayerID", unsafe.Offsetof(scene.Primitive{}.LayerID), 4},
		{"scene.Primitive.ParamID", unsafe.Offsetof(scene.Primitive{}.ParamID), 6},
		{"scene.Primitive.AuxID", unsafe.Offsetof(scene.Primitive{}.AuxID), 8},
		{"scene.Primitive.ExtraParamID", unsafe.Offsetof(scene.Primitive{}.ExtraParamID), 10},
		{"scene.Primitive.InlineColor", unsafe.Offsetof(scene.Primitive{}.InlineColor), 12},
		{"scene.Primitive.Bounds", unsafe.Offsetof(scene.Primitive{}.Bounds), 16},
		{"scene.Primitive.UVOrRadii", unsafe.Offsetof(scene.Primitive{}.UVOrRadii), 32},
		{"scene.Primitive.Extra", unsafe.Offsetof(scene.Primitive{}.Extra), 48},
		{"scene.LayerGPU.ClipBounds", unsafe.Offsetof(scene.LayerGPU{}.ClipBounds), 24},
		{"scene.LayerGPU.ClipRadii", unsafe.Offsetof(scene.LayerGPU{}.ClipRadii), 40},
		{"scene.LayerGPU.Opacity", unsafe.Offsetof(scene.LayerGPU{}.Opacity), 56},
		{"scene.LayerGPU.Flags", unsafe.Offsetof(scene.LayerGPU{}.Flags), 60},
		{"scene.LayerGPU.ClipAux", unsafe.Offsetof(scene.LayerGPU{}.ClipAux), 62},
		{"scene.ClipNodeGPU.InvXform", unsafe.Offsetof(scene.ClipNodeGPU{}.InvXform), 0},
		{"scene.ClipNodeGPU.Bounds", unsafe.Offsetof(scene.ClipNodeGPU{}.Bounds), 24},
		{"scene.ClipNodeGPU.Radii", unsafe.Offsetof(scene.ClipNodeGPU{}.Radii), 40},
		{"scene.ClipNodeGPU.ParentIndex", unsafe.Offsetof(scene.ClipNodeGPU{}.ParentIndex), 56},
		{"scene.ClipNodeGPU.Tier", unsafe.Offsetof(scene.ClipNodeGPU{}.Tier), 58},
		{"scene.ClipNodeGPU.Aux", unsafe.Offsetof(scene.ClipNodeGPU{}.Aux), 60},
		{"scene.ClipNodeGPU.Flags", unsafe.Offsetof(scene.ClipNodeGPU{}.Flags), 62},
		{"scene.BrushGPU.Kind", unsafe.Offsetof(scene.BrushGPU{}.Kind), 0},
		{"scene.BrushGPU.Flags", unsafe.Offsetof(scene.BrushGPU{}.Flags), 4},
		{"scene.BrushGPU.P0", unsafe.Offsetof(scene.BrushGPU{}.P0), 8},
		{"scene.BrushGPU.P1", unsafe.Offsetof(scene.BrushGPU{}.P1), 16},
		{"scene.BrushGPU.Color0", unsafe.Offsetof(scene.BrushGPU{}.Color0), 24},
		{"scene.BrushGPU.Color1", unsafe.Offsetof(scene.BrushGPU{}.Color1), 40},
		{"scene.BrushGPU.Stops", unsafe.Offsetof(scene.BrushGPU{}.Stops), 56},
		{"scene.ParamEntry.Scalars", unsafe.Offsetof(scene.ParamEntry{}.Scalars), 16},
	}
	for _, tc := range offsetTests {
		if tc.got != tc.want {
			t.Errorf("offsetof(%s) = %d, want %d", tc.name, tc.got, tc.want)
		}
	}
}

func TestGUIDByteOrder(t *testing.T) {
	guids := []struct {
		name string
		g    GUID
		want [16]byte
	}{
		{
			"IID_IDXGIResource",
			IID_IDXGIResource,
			[16]byte{0xb4, 0x3a, 0x5f, 0x03, 0x2e, 0x48, 0x50, 0x4e, 0xb4, 0x1f, 0x8a, 0x7f, 0x8b, 0xd8, 0x96, 0x0b},
		},
		{
			"IID_IDXGIDevice",
			IID_IDXGIDevice,
			[16]byte{0xfa, 0x77, 0xec, 0x54, 0x77, 0x13, 0xe6, 0x44, 0x8c, 0x32, 0x88, 0xfd, 0x5f, 0x44, 0xc8, 0x4c},
		},
		{
			"IID_IDXGIDevice3",
			IID_IDXGIDevice3,
			[16]byte{0x6c, 0x89, 0x07, 0x60, 0x44, 0x32, 0xfd, 0x4a, 0xbf, 0x18, 0xa6, 0xd3, 0xbe, 0xda, 0x50, 0x23},
		},
		{
			"IID_IDXGIDevice4",
			IID_IDXGIDevice4,
			[16]byte{0x5f, 0xf9, 0xb4, 0x95, 0xda, 0xd8, 0xa4, 0x4c, 0x9e, 0xe6, 0x3b, 0x76, 0xd5, 0x96, 0x8a, 0x10},
		},
		{
			"IID_IDXGIAdapter",
			IID_IDXGIAdapter,
			[16]byte{0xe1, 0xe7, 0x11, 0x24, 0xac, 0x12, 0xcf, 0x4c, 0xbd, 0x14, 0x97, 0x98, 0xe8, 0x53, 0x4d, 0xc0},
		},
		{
			"IID_IDXGIFactory2",
			IID_IDXGIFactory2,
			[16]byte{0x1c, 0x3a, 0xc8, 0x50, 0x72, 0xe0, 0x48, 0x4c, 0x87, 0xb0, 0x36, 0x30, 0xfa, 0x36, 0xa6, 0xd0},
		},
		{
			"IID_IDXGISwapChain1",
			IID_IDXGISwapChain1,
			[16]byte{0xf7, 0x45, 0x0a, 0x79, 0x42, 0x0d, 0x76, 0x48, 0x98, 0x3a, 0x0a, 0x55, 0xcf, 0xe6, 0xf4, 0xaa},
		},
		{
			"IID_IDXGISwapChain2",
			IID_IDXGISwapChain2,
			[16]byte{0xc4, 0x2a, 0xbe, 0xa8, 0x9f, 0x19, 0x46, 0x49, 0xb3, 0x31, 0x79, 0x59, 0x9f, 0xb9, 0x8d, 0xe7},
		},
		{
			"IID_ID3D11Texture2D",
			IID_ID3D11Texture2D,
			[16]byte{0xf2, 0xaa, 0x15, 0x6f, 0x08, 0xd2, 0x89, 0x4e, 0x9a, 0xb4, 0x48, 0x95, 0x35, 0xd3, 0x4f, 0x9c},
		},
		{
			"IID_ID3D11DeviceContext1",
			IID_ID3D11DeviceContext1,
			[16]byte{0xaa, 0x6f, 0x2c, 0xbb, 0xfb, 0xb5, 0x82, 0x40, 0x8e, 0x6b, 0x38, 0x8b, 0x8c, 0xfa, 0x90, 0xe1},
		},
		{
			"IID_IDCompositionDevice",
			IID_IDCompositionDevice,
			[16]byte{0x3a, 0xa9, 0x7e, 0xc3, 0xaa, 0xe7, 0x0d, 0x45, 0xb1, 0x6f, 0x97, 0x46, 0xcb, 0x04, 0x07, 0xf3},
		},
		{
			"IID_IDCompositionVisual",
			IID_IDCompositionVisual,
			[16]byte{0x9d, 0x05, 0x93, 0x4d, 0x7b, 0x09, 0x51, 0x46, 0x9a, 0x60, 0xf0, 0xf2, 0x51, 0x16, 0xe2, 0xf3},
		},
		{
			"IID_IDCompositionTarget",
			IID_IDCompositionTarget,
			[16]byte{0x4c, 0xd0, 0xcd, 0xea, 0x7e, 0x11, 0x17, 0x4e, 0x88, 0xf4, 0xd1, 0xb1, 0x2b, 0x0e, 0x3d, 0x89},
		},
	}

	for _, tc := range guids {
		var raw [16]byte
		binary.LittleEndian.PutUint32(raw[0:4], tc.g.Data1)
		binary.LittleEndian.PutUint16(raw[4:6], tc.g.Data2)
		binary.LittleEndian.PutUint16(raw[6:8], tc.g.Data3)
		copy(raw[8:16], tc.g.Data4[:])
		if raw != tc.want {
			t.Errorf("%s bytes = %x, want %x", tc.name, raw, tc.want)
		}
		mem := *(*[16]byte)(unsafe.Pointer(&tc.g))
		if mem != tc.want {
			t.Errorf("%s in-memory layout = %x, want %x", tc.name, mem, tc.want)
		}
	}
}

func TestVtableSlots(t *testing.T) {
	slots := []struct {
		name string
		got  int
		want int
	}{
		{"IUnknown::QueryInterface", vtblIUnknownQueryInterface, 0},
		{"IUnknown::AddRef", vtblIUnknownAddRef, 1},
		{"IUnknown::Release", vtblIUnknownRelease, 2},
		{"IDXGIObject::GetParent", vtblIDXGIObjectGetParent, 6},
		{"IDXGIDevice::GetAdapter", vtblIDXGIDeviceGetAdapter, 7},
		{"IDXGIDevice3::Trim", vtblIDXGIDevice3Trim, 17},
		{"IDXGIDevice4::OfferResources1", vtblIDXGIDevice4OfferResources1, 18},
		{"IDXGIDevice4::ReclaimResources1", vtblIDXGIDevice4ReclaimResources1, 19},
		{"IDXGIFactory2::CreateSwapChainForHwnd", vtblIDXGIFactory2CreateSwapChainForHwnd, 15},
		{"IDXGIFactory2::CreateSwapChainForComposition", vtblIDXGIFactory2CreateSwapChainForComposition, 24},
		{"IDXGISwapChain::GetBuffer", vtblIDXGISwapChainGetBuffer, 9},
		{"IDXGISwapChain::ResizeBuffers", vtblIDXGISwapChainResizeBuffers, 13},
		{"IDXGISwapChain1::Present1", vtblIDXGISwapChain1Present1, 22},
		{"IDXGISwapChain2::SetMaximumFrameLatency", vtblIDXGISwapChain2SetMaximumFrameLatency, 31},
		{"IDXGISwapChain2::GetFrameLatencyWaitableObject", vtblIDXGISwapChain2GetFrameLatencyWaitableObject, 33},
		{"ID3D11Device::CreateBuffer", vtblID3D11DeviceCreateBuffer, 3},
		{"ID3D11Device::CreateTexture2D", vtblID3D11DeviceCreateTexture2D, 5},
		{"ID3D11Device::CreateShaderResourceView", vtblID3D11DeviceCreateShaderResourceView, 7},
		{"ID3D11Device::CreateRenderTargetView", vtblID3D11DeviceCreateRenderTargetView, 9},
		{"ID3D11Device::CreateDepthStencilView", vtblID3D11DeviceCreateDepthStencilView, 10},
		{"ID3D11Device::CreateInputLayout", vtblID3D11DeviceCreateInputLayout, 11},
		{"ID3D11Device::CreateVertexShader", vtblID3D11DeviceCreateVertexShader, 12},
		{"ID3D11Device::CreatePixelShader", vtblID3D11DeviceCreatePixelShader, 15},
		{"ID3D11Device::CreateBlendState", vtblID3D11DeviceCreateBlendState, 20},
		{"ID3D11Device::CreateDepthStencilState", vtblID3D11DeviceCreateDepthStencilState, 21},
		{"ID3D11Device::CreateRasterizerState", vtblID3D11DeviceCreateRasterizerState, 22},
		{"ID3D11Device::CreateSamplerState", vtblID3D11DeviceCreateSamplerState, 23},
		{"ID3D11Device::CheckFeatureSupport", vtblID3D11DeviceCheckFeatureSupport, 33},
		{"ID3D11Device::GetDeviceRemovedReason", vtblID3D11DeviceGetDeviceRemovedReason, 39},
		{"ID3D11DeviceContext::VSSetConstantBuffers", vtblID3D11DeviceContextVSSetConstantBuffers, 7},
		{"ID3D11DeviceContext::PSSetShaderResources", vtblID3D11DeviceContextPSSetShaderResources, 8},
		{"ID3D11DeviceContext::PSSetShader", vtblID3D11DeviceContextPSSetShader, 9},
		{"ID3D11DeviceContext::PSSetSamplers", vtblID3D11DeviceContextPSSetSamplers, 10},
		{"ID3D11DeviceContext::VSSetShader", vtblID3D11DeviceContextVSSetShader, 11},
		{"ID3D11DeviceContext::Draw", vtblID3D11DeviceContextDraw, 13},
		{"ID3D11DeviceContext::Map", vtblID3D11DeviceContextMap, 14},
		{"ID3D11DeviceContext::Unmap", vtblID3D11DeviceContextUnmap, 15},
		{"ID3D11DeviceContext::PSSetConstantBuffers", vtblID3D11DeviceContextPSSetConstantBuffers, 16},
		{"ID3D11DeviceContext::IASetInputLayout", vtblID3D11DeviceContextIASetInputLayout, 17},
		{"ID3D11DeviceContext::IASetVertexBuffers", vtblID3D11DeviceContextIASetVertexBuffers, 18},
		{"ID3D11DeviceContext::DrawInstanced", vtblID3D11DeviceContextDrawInstanced, 21},
		{"ID3D11DeviceContext::IASetPrimitiveTopology", vtblID3D11DeviceContextIASetPrimitiveTopology, 24},
		{"ID3D11DeviceContext::OMSetRenderTargets", vtblID3D11DeviceContextOMSetRenderTargets, 33},
		{"ID3D11DeviceContext::OMSetBlendState", vtblID3D11DeviceContextOMSetBlendState, 35},
		{"ID3D11DeviceContext::OMSetDepthStencilState", vtblID3D11DeviceContextOMSetDepthStencilState, 36},
		{"ID3D11DeviceContext::RSSetState", vtblID3D11DeviceContextRSSetState, 43},
		{"ID3D11DeviceContext::RSSetViewports", vtblID3D11DeviceContextRSSetViewports, 44},
		{"ID3D11DeviceContext::RSSetScissorRects", vtblID3D11DeviceContextRSSetScissorRects, 45},
		{"ID3D11DeviceContext::CopySubresourceRegion", vtblID3D11DeviceContextCopySubresourceRegion, 46},
		{"ID3D11DeviceContext::CopyResource", vtblID3D11DeviceContextCopyResource, 47},
		{"ID3D11DeviceContext::UpdateSubresource", vtblID3D11DeviceContextUpdateSubresource, 48},
		{"ID3D11DeviceContext::ClearRenderTargetView", vtblID3D11DeviceContextClearRenderTargetView, 50},
		{"ID3D11DeviceContext::ClearState", vtblID3D11DeviceContextClearState, 110},
		{"ID3D11DeviceContext::Flush", vtblID3D11DeviceContextFlush, 111},
		{"ID3D11DeviceContext1::DiscardView", vtblID3D11DeviceContext1DiscardView, 118},
		{"ID3D11DeviceContext1::ClearView", vtblID3D11DeviceContext1ClearView, 132},
		{"IDCompositionDevice::Commit", vtblIDCompositionDeviceCommit, 3},
		{"IDCompositionDevice::CreateTargetForHwnd", vtblIDCompositionDeviceCreateTargetForHwnd, 6},
		{"IDCompositionDevice::CreateVisual", vtblIDCompositionDeviceCreateVisual, 7},
		{"IDCompositionTarget::SetRoot", vtblIDCompositionTargetSetRoot, 3},
		{"IDCompositionVisual::SetContent", vtblIDCompositionVisualSetContent, 15},
	}
	for _, tc := range slots {
		if tc.got != tc.want {
			t.Errorf("vtable slot %s = %d, want %d", tc.name, tc.got, tc.want)
		}
	}
}

func TestD3D11ConstantsAndDeviceRemoved(t *testing.T) {
	consts := []struct {
		name string
		got  uint32
		want uint32
	}{
		{"D3D11_RESOURCE_MISC_BUFFER_STRUCTURED", d3d11ResourceMiscBufferStructured, 0x40},
		{"DXGI_FORMAT_R32_UINT", dxgiFormatR32Uint, 42},
		{"D3D11_USAGE_IMMUTABLE", d3d11UsageImmutable, 1},
		{"D3D11_MAP_WRITE_NO_OVERWRITE", d3d11MapWriteNoOverwrite, 5},
		{"D3D11_INPUT_PER_INSTANCE_DATA", d3d11InputPerInstanceData, 1},
		{"D3D11_FEATURE_D3D11_OPTIONS", d3d11FeatureD3D11Options, 5},
		{"D3D11_FEATURE_D3D11_OPTIONS2", d3d11FeatureD3D11Options2, 14},
		{"DXGI_OFFER_RESOURCE_PRIORITY_NORMAL", dxgiOfferResourcePriorityNormal, 2},
		{"DXGI_OFFER_RESOURCE_FLAG_ALLOW_DECOMMIT", dxgiOfferResourceFlagAllowDecommit, 1},
		{"DXGI_RECLAIM_RESOURCE_RESULT_DISCARDED", dxgiReclaimResourceResultDiscarded, 1},
		{"DXGI_RECLAIM_RESOURCE_RESULT_NOT_COMMITTED", dxgiReclaimResourceResultNotCommitted, 2},
		{"D3D11_PRIMITIVE_TOPOLOGY_TRIANGLELIST", d3d11PrimitiveTopologyTriangleList, 4},
		{"D3D11_PRIMITIVE_TOPOLOGY_TRIANGLESTRIP", d3d11PrimitiveTopologyTriangleStrip, 5},
		{"D3D11_BLEND_ZERO", d3d11BlendZero, 1},
		{"D3D11_BLEND_ONE", d3d11BlendOne, 2},
		{"D3D11_BLEND_OP_ADD", d3d11BlendOpAdd, 1},
		{"D3D11_COMPARISON_NEVER", d3d11ComparisonNever, 1},
		{"D3D11_COMPARISON_EQUAL", d3d11ComparisonEqual, 3},
		{"D3D11_COMPARISON_ALWAYS", d3d11ComparisonAlways, 8},
		{"D3D11_STENCIL_OP_KEEP", d3d11StencilOpKeep, 1},
		{"D3D11_STENCIL_OP_ZERO", d3d11StencilOpZero, 2},
		{"D3D11_STENCIL_OP_REPLACE", d3d11StencilOpReplace, 3},
		{"D3D11_FILTER_MIN_MAG_MIP_POINT", d3d11FilterMinMagMipPoint, 0},
		{"D3D11_FILTER_MIN_MAG_MIP_LINEAR", d3d11FilterMinMagMipLinear, 0x15},
		{"DXGI_STATUS_OCCLUDED", dxgiStatusOccluded, 0x087A0001},
		{"DXGI_ERROR_DEVICE_REMOVED", dxgiErrorDeviceRemoved, 0x887A0005},
		{"DXGI_ERROR_DEVICE_HUNG", dxgiErrorDeviceHung, 0x887A0006},
		{"DXGI_ERROR_DEVICE_RESET", dxgiErrorDeviceReset, 0x887A0007},
		{"DXGI_ERROR_WAS_STILL_DRAWING", dxgiErrorWasStillDrawing, 0x887A000A},
		{"DXGI_ERROR_DRIVER_INTERNAL_ERROR", dxgiErrorDriverInternalError, 0x887A0020},
	}
	for _, tc := range consts {
		if tc.got != tc.want {
			t.Errorf("%s = %#x, want %#x", tc.name, tc.got, tc.want)
		}
	}

	for _, hr := range []uintptr{
		dxgiErrorDeviceRemoved,
		dxgiErrorDeviceHung,
		dxgiErrorDeviceReset,
		dxgiErrorDriverInternalError,
	} {
		if !IsDeviceRemoved(hr) {
			t.Errorf("IsDeviceRemoved(%#x) = false, want true", uint32(hr))
		}
	}
	for _, hr := range []uintptr{0, 1, 0x80070057} {
		if IsDeviceRemoved(hr) {
			t.Errorf("IsDeviceRemoved(%#x) = true, want false", uint32(hr))
		}
	}
}

func TestEmbeddedHLSLShaderEntryPoints(t *testing.T) {
	if len(shaderSource) == 0 {
		t.Fatal("embedded shaders.hlsl is empty")
	}
	entries := []string{
		"vs_quad",
		"vs_sdf",
		"vs_fullscreen",
		"vs_custom",
		"vs_custom_pass",
		"ps_sdf",
		"ps_sdf_rich",
		"ps_glyph_mask",
		"ps_glyph_color",
		"ps_glyph_subpixel",
		"ps_image",
		"ps_image_ycbcr",
		"ps_clip_mask",
		"ps_blur_downsample",
		"ps_blur_upsample",
		"ps_backdrop_composite",
		"ps_pass_composite",
		"ps_pass_blend",
		"ps_stencil_write",
	}
	for _, entry := range entries {
		if !strings.Contains(shaderSource, entry+"(") {
			t.Errorf("shaders.hlsl missing entry point %q", entry)
		}
	}
	for _, dead := range []string{"vs_shadow", "ps_rect", "ps_shadow", "ps_clear", "DrawCB"} {
		if strings.Contains(shaderSource, dead) {
			t.Errorf("shaders.hlsl still contains removed symbol %q", dead)
		}
	}
	if !strings.Contains(shaderSource, "PRIM_INDEX") {
		t.Error("shaders.hlsl missing PRIM_INDEX vertex input semantic")
	}
	if strings.Contains(shaderSource, "tex0.Sample(") {
		t.Error("shaders.hlsl still calls tex0.Sample(...) instead of tex0.SampleLevel(..., 0.0)")
	}
	if !strings.Contains(shaderSource, "float4 ps_stencil_write(QuadOut input) : SV_Target") {
		t.Error("shaders.hlsl ps_stencil_write must return float4 : SV_Target")
	}
	if !strings.Contains(shaderSource, "static const float2 kQuadCorners[4]") {
		t.Error("shaders.hlsl missing file-scope kQuadCorners[4]")
	}
	if !strings.Contains(shaderSource, "static const float2 kFullscreenPos[3]") {
		t.Error("shaders.hlsl missing file-scope kFullscreenPos[3]")
	}
	if !strings.Contains(shaderSource, "qp.x > 0.0 && qp.y > 0.0") {
		t.Error("shaders.hlsl sd_rounded_box missing sqrt-free interior/edge branch")
	}

	requiredFeatures := []string{
		"StructuredBuffer<ClipNodeGPU>   clips   : register(t3)",
		"StructuredBuffer<BrushGPU>        brushes       : register(t4)",
		"Texture2D                         tex0          : register(t5)",
		"Texture2D                         tex_uv        : register(t15)",
		"SamplerState                    samp_point : register(s1)",
		"PRIM_FLAG_SNAP_TEXT",
		"PRIM_FLAG_GRADIENT",
		"PRIM_FLAG_NORMALIZED_UV",
		"PRIM_FLAG_FILTER_NEAREST",
		"LAYER_FLAG_SNAP_TEXT",
		"LAYER_FLAG_HAS_CLIP_CHAIN",
		"52.9829189",
		"0.06711056",
		"0.00583715",
		"apply_ign_dither",
		"eval_brush",
		"eval_layer_clip(layer, blur_scale, px)",
		"image_is_a8",
	}
	for _, feat := range requiredFeatures {
		if !strings.Contains(shaderSource, feat) {
			t.Errorf("shaders.hlsl missing required L0.4 hardening feature %q", feat)
		}
	}

	// Guard against duplicate top-level HLSL function definitions (caught by D3DCompile on Windows).
	funcDefRe := regexp.MustCompile(`^(?:static\s+)?(?:inline\s+)?[A-Za-z0-9_]+\s+([A-Za-z0-9_]+)\s*\(`)
	seenFuncs := make(map[string]int)
	for i, line := range strings.Split(shaderSource, "\n") {
		if m := funcDefRe.FindStringSubmatch(line); len(m) == 2 {
			name := m[1]
			if prev, dup := seenFuncs[name]; dup {
				t.Errorf("shaders.hlsl duplicate function %q at line %d (previously line %d)", name, i+1, prev)
			} else {
				seenFuncs[name] = i + 1
			}
		}
	}
}

type hlslField struct {
	name   string
	offset uintptr
	size   uintptr
}

type hlslLayout struct {
	fields map[string]hlslField
	size   uintptr
}

func hlslTypeSize(typ string) (uintptr, bool) {
	switch typ {
	case "float", "uint", "int":
		return 4, true
	case "float2", "uint2", "int2":
		return 8, true
	case "float3", "uint3", "int3":
		return 12, true
	case "float4", "uint4", "int4":
		return 16, true
	default:
		return 0, false
	}
}

func parseHLSLBlockLayout(t *testing.T, src, headerPattern string, isCBuffer bool) hlslLayout {
	t.Helper()
	re := regexp.MustCompile(headerPattern + `\s*\{([^}]*)\}\s*;`)
	m := re.FindStringSubmatch(src)
	if len(m) < 2 {
		t.Fatalf("failed to locate HLSL block matching %q", headerPattern)
	}
	body := m[1]
	layout := hlslLayout{fields: make(map[string]hlslField)}
	var off uintptr
	for _, rawLine := range strings.Split(body, "\n") {
		if idx := strings.Index(rawLine, "//"); idx >= 0 {
			rawLine = rawLine[:idx]
		}
		line := strings.TrimSpace(rawLine)
		if line == "" {
			continue
		}
		for _, stmt := range strings.Split(line, ";") {
			stmt = strings.TrimSpace(stmt)
			if stmt == "" {
				continue
			}
			fields := strings.Fields(stmt)
			if len(fields) < 2 {
				continue
			}
			elemSize, ok := hlslTypeSize(fields[0])
			if !ok {
				t.Fatalf("unsupported HLSL field type %q in %q", fields[0], stmt)
			}
			namesPart := strings.Join(fields[1:], " ")
			for _, rawName := range strings.Split(namesPart, ",") {
				name := strings.TrimSpace(rawName)
				count := uintptr(1)
				if lb := strings.IndexByte(name, '['); lb >= 0 {
					rb := strings.IndexByte(name, ']')
					if rb <= lb {
						t.Fatalf("invalid array declaration %q", name)
					}
					n, err := strconv.Atoi(strings.TrimSpace(name[lb+1 : rb]))
					if err != nil {
						t.Fatalf("invalid array length in %q: %v", name, err)
					}
					count = uintptr(n)
					name = strings.TrimSpace(name[:lb])
				}
				for i := uintptr(0); i < count; i++ {
					fieldName := name
					if count > 1 {
						fieldName = name + "[" + strconv.Itoa(int(i)) + "]"
					}
					if isCBuffer && (off/16) != ((off+elemSize-1)/16) {
						off = (off + 15) &^ 15
					}
					layout.fields[fieldName] = hlslField{name: fieldName, offset: off, size: elemSize}
					off += elemSize
				}
			}
		}
	}
	if isCBuffer {
		off = (off + 15) &^ 15
	}
	layout.size = off
	return layout
}

func TestHLSLStructABIParity(t *testing.T) {
	primHLSL := parseHLSLBlockLayout(t, shaderSource, `struct\s+PrimitiveGPU`, false)
	if primHLSL.size != unsafe.Sizeof(scene.Primitive{}) {
		t.Fatalf("HLSL PrimitiveGPU size = %d, Go scene.Primitive = %d", primHLSL.size, unsafe.Sizeof(scene.Primitive{}))
	}
	for _, tc := range []struct {
		hlslField string
		goOffset  uintptr
	}{
		{"header", unsafe.Offsetof(scene.Primitive{}.Kind)},
		{"bounds", unsafe.Offsetof(scene.Primitive{}.Bounds)},
		{"uv_or_radii", unsafe.Offsetof(scene.Primitive{}.UVOrRadii)},
		{"extra", unsafe.Offsetof(scene.Primitive{}.Extra)},
	} {
		f, ok := primHLSL.fields[tc.hlslField]
		if !ok || f.offset != tc.goOffset {
			t.Errorf("PrimitiveGPU.%s offset = (%v, %d), want %d", tc.hlslField, ok, f.offset, tc.goOffset)
		}
	}

	layerHLSL := parseHLSLBlockLayout(t, shaderSource, `struct\s+LayerGPU`, false)
	if layerHLSL.size != unsafe.Sizeof(scene.LayerGPU{}) {
		t.Fatalf("HLSL LayerGPU size = %d, Go scene.LayerGPU = %d", layerHLSL.size, unsafe.Sizeof(scene.LayerGPU{}))
	}
	for _, tc := range []struct {
		hlslField string
		goOffset  uintptr
	}{
		{"t0", unsafe.Offsetof(scene.LayerGPU{}.Transform)},
		{"cb0", unsafe.Offsetof(scene.LayerGPU{}.ClipBounds)},
		{"cr0", unsafe.Offsetof(scene.LayerGPU{}.ClipRadii)},
		{"opacity", unsafe.Offsetof(scene.LayerGPU{}.Opacity)},
		{"flags_aux", unsafe.Offsetof(scene.LayerGPU{}.Flags)},
	} {
		f, ok := layerHLSL.fields[tc.hlslField]
		if !ok || f.offset != tc.goOffset {
			t.Errorf("LayerGPU.%s offset = (%v, %d), want %d", tc.hlslField, ok, f.offset, tc.goOffset)
		}
	}

	clipHLSL := parseHLSLBlockLayout(t, shaderSource, `struct\s+ClipNodeGPU`, false)
	if clipHLSL.size != unsafe.Sizeof(scene.ClipNodeGPU{}) {
		t.Fatalf("HLSL ClipNodeGPU size = %d, Go scene.ClipNodeGPU = %d", clipHLSL.size, unsafe.Sizeof(scene.ClipNodeGPU{}))
	}
	for _, tc := range []struct {
		hlslField string
		goOffset  uintptr
	}{
		{"inv0", unsafe.Offsetof(scene.ClipNodeGPU{}.InvXform)},
		{"bounds", unsafe.Offsetof(scene.ClipNodeGPU{}.Bounds)},
		{"radii", unsafe.Offsetof(scene.ClipNodeGPU{}.Radii)},
		{"parent_tier", unsafe.Offsetof(scene.ClipNodeGPU{}.ParentIndex)},
		{"aux_pad", unsafe.Offsetof(scene.ClipNodeGPU{}.Aux)},
	} {
		f, ok := clipHLSL.fields[tc.hlslField]
		if !ok || f.offset != tc.goOffset {
			t.Errorf("ClipNodeGPU.%s offset = (%v, %d), want %d", tc.hlslField, ok, f.offset, tc.goOffset)
		}
	}

	brushHLSL := parseHLSLBlockLayout(t, shaderSource, `struct\s+BrushGPU`, false)
	if brushHLSL.size != unsafe.Sizeof(scene.BrushGPU{}) {
		t.Fatalf("HLSL BrushGPU size = %d, Go scene.BrushGPU = %d", brushHLSL.size, unsafe.Sizeof(scene.BrushGPU{}))
	}
	for _, tc := range []struct {
		hlslField string
		goOffset  uintptr
	}{
		{"kind", unsafe.Offsetof(scene.BrushGPU{}.Kind)},
		{"flags", unsafe.Offsetof(scene.BrushGPU{}.Flags)},
		{"p0", unsafe.Offsetof(scene.BrushGPU{}.P0)},
		{"p1", unsafe.Offsetof(scene.BrushGPU{}.P1)},
		{"color0", unsafe.Offsetof(scene.BrushGPU{}.Color0)},
		{"color1", unsafe.Offsetof(scene.BrushGPU{}.Color1)},
		{"stops", unsafe.Offsetof(scene.BrushGPU{}.Stops)},
	} {
		f, ok := brushHLSL.fields[tc.hlslField]
		if !ok || f.offset != tc.goOffset {
			t.Errorf("BrushGPU.%s offset = (%v, %d), want %d", tc.hlslField, ok, f.offset, tc.goOffset)
		}
	}

	stopHLSL := parseHLSLBlockLayout(t, shaderSource, `struct\s+GradientStopGPU`, false)
	if stopHLSL.size != unsafe.Sizeof(scene.GradientStopGPU{}) {
		t.Fatalf("HLSL GradientStopGPU size = %d, Go scene.GradientStopGPU = %d", stopHLSL.size, unsafe.Sizeof(scene.GradientStopGPU{}))
	}
	for _, tc := range []struct {
		hlslField string
		goOffset  uintptr
	}{
		{"color", unsafe.Offsetof(scene.GradientStopGPU{}.Color)},
		{"offset", unsafe.Offsetof(scene.GradientStopGPU{}.Offset)},
		{"pad", unsafe.Offsetof(scene.GradientStopGPU{}.Pad)},
	} {
		f, ok := stopHLSL.fields[tc.hlslField]
		if !ok || f.offset != tc.goOffset {
			t.Errorf("GradientStopGPU.%s offset = (%v, %d), want %d", tc.hlslField, ok, f.offset, tc.goOffset)
		}
	}

	paramHLSL := parseHLSLBlockLayout(t, shaderSource, `struct\s+ParamEntryGPU`, false)
	if paramHLSL.size != unsafe.Sizeof(scene.ParamEntry{}) {
		t.Fatalf("HLSL ParamEntryGPU size = %d, Go scene.ParamEntry = %d", paramHLSL.size, unsafe.Sizeof(scene.ParamEntry{}))
	}
	for _, tc := range []struct {
		hlslField string
		goOffset  uintptr
	}{
		{"color", unsafe.Offsetof(scene.ParamEntry{}.Color)},
		{"scalars", unsafe.Offsetof(scene.ParamEntry{}.Scalars)},
	} {
		f, ok := paramHLSL.fields[tc.hlslField]
		if !ok || f.offset != tc.goOffset {
			t.Errorf("ParamEntryGPU.%s offset = (%v, %d), want %d", tc.hlslField, ok, f.offset, tc.goOffset)
		}
	}

	xform3DHLSL := parseHLSLBlockLayout(t, shaderSource, `struct\s+Transform3DGPU`, false)
	if xform3DHLSL.size != unsafe.Sizeof(scene.Transform3DGPU{}) {
		t.Fatalf("HLSL Transform3DGPU size = %d, Go scene.Transform3DGPU = %d", xform3DHLSL.size, unsafe.Sizeof(scene.Transform3DGPU{}))
	}
	for _, tc := range []struct {
		hlslField string
		goOffset  uintptr
	}{
		{"m0", unsafe.Offsetof(scene.Transform3DGPU{}.M)},
		{"inv_h0", unsafe.Offsetof(scene.Transform3DGPU{}.InvH)},
		{"meta", unsafe.Offsetof(scene.Transform3DGPU{}.Meta)},
	} {
		f, ok := xform3DHLSL.fields[tc.hlslField]
		if !ok || f.offset != tc.goOffset {
			t.Errorf("Transform3DGPU.%s offset = (%v, %d), want %d", tc.hlslField, ok, f.offset, tc.goOffset)
		}
	}

	curveSegHLSL := parseHLSLBlockLayout(t, shaderSource, `struct\s+CurveSegGPU`, false)
	if curveSegHLSL.size != unsafe.Sizeof(scene.CurveSegGPU{}) {
		t.Fatalf("HLSL CurveSegGPU size = %d, Go scene.CurveSegGPU = %d", curveSegHLSL.size, unsafe.Sizeof(scene.CurveSegGPU{}))
	}
	for _, tc := range []struct {
		hlslField string
		goOffset  uintptr
	}{
		{"p0", unsafe.Offsetof(scene.CurveSegGPU{}.P0)},
		{"p1", unsafe.Offsetof(scene.CurveSegGPU{}.P1)},
		{"p2", unsafe.Offsetof(scene.CurveSegGPU{}.P2)},
		{"pad", unsafe.Offsetof(scene.CurveSegGPU{}.Pad)},
	} {
		f, ok := curveSegHLSL.fields[tc.hlslField]
		if !ok || f.offset != tc.goOffset {
			t.Errorf("CurveSegGPU.%s offset = (%v, %d), want %d", tc.hlslField, ok, f.offset, tc.goOffset)
		}
	}

	curveBandHLSL := parseHLSLBlockLayout(t, shaderSource, `struct\s+CurveBandGPU`, false)
	if curveBandHLSL.size != unsafe.Sizeof(scene.CurveBandGPU{}) {
		t.Fatalf("HLSL CurveBandGPU size = %d, Go scene.CurveBandGPU = %d", curveBandHLSL.size, unsafe.Sizeof(scene.CurveBandGPU{}))
	}
	for _, tc := range []struct {
		hlslField string
		goOffset  uintptr
	}{
		{"start", unsafe.Offsetof(scene.CurveBandGPU{}.Start)},
		{"count", unsafe.Offsetof(scene.CurveBandGPU{}.Count)},
	} {
		f, ok := curveBandHLSL.fields[tc.hlslField]
		if !ok || f.offset != tc.goOffset {
			t.Errorf("CurveBandGPU.%s offset = (%v, %d), want %d", tc.hlslField, ok, f.offset, tc.goOffset)
		}
	}

	curveShapeHLSL := parseHLSLBlockLayout(t, shaderSource, `struct\s+CurveShapeGPU`, false)
	if curveShapeHLSL.size != unsafe.Sizeof(scene.CurveShapeGPU{}) {
		t.Fatalf("HLSL CurveShapeGPU size = %d, Go scene.CurveShapeGPU = %d", curveShapeHLSL.size, unsafe.Sizeof(scene.CurveShapeGPU{}))
	}
	for _, tc := range []struct {
		hlslField string
		goOffset  uintptr
	}{
		{"bbox", unsafe.Offsetof(scene.CurveShapeGPU{}.BBox)},
		{"h_band_start", unsafe.Offsetof(scene.CurveShapeGPU{}.HBandStart)},
		{"v_band_start", unsafe.Offsetof(scene.CurveShapeGPU{}.VBandStart)},
		{"seg_start", unsafe.Offsetof(scene.CurveShapeGPU{}.SegStart)},
		{"counts", unsafe.Offsetof(scene.CurveShapeGPU{}.Counts)},
	} {
		f, ok := curveShapeHLSL.fields[tc.hlslField]
		if !ok || f.offset != tc.goOffset {
			t.Errorf("CurveShapeGPU.%s offset = (%v, %d), want %d", tc.hlslField, ok, f.offset, tc.goOffset)
		}
	}
	if !strings.Contains(shaderSource, "float4 ps_curve(") {
		t.Errorf("shaders.hlsl missing ps_curve entry point")
	}

	frameCB := parseHLSLBlockLayout(t, shaderSource, `cbuffer\s+FrameCB\s*:\s*register\(b0\)`, true)
	if frameCB.size != unsafe.Sizeof(FrameUniforms{}) {
		t.Fatalf("HLSL FrameCB size = %d, Go FrameUniforms = %d", frameCB.size, unsafe.Sizeof(FrameUniforms{}))
	}
	for _, tc := range []struct {
		hlslField string
		goOffset  uintptr
	}{
		{"viewport_w", unsafe.Offsetof(FrameUniforms{}.ViewportW)},
		{"viewport_h", unsafe.Offsetof(FrameUniforms{}.ViewportH)},
		{"scale", unsafe.Offsetof(FrameUniforms{}.Scale)},
		{"param_count", unsafe.Offsetof(FrameUniforms{}.ParamCount)},
		{"clip_count", unsafe.Offsetof(FrameUniforms{}.ClipCount)},
		{"brush_count", unsafe.Offsetof(FrameUniforms{}.BrushCount)},
		{"image_is_a8", unsafe.Offsetof(FrameUniforms{}.ImageIsA8)},
		{"frame_flags", unsafe.Offsetof(FrameUniforms{}.Flags)},
		{"pass_origin_x", unsafe.Offsetof(FrameUniforms{}.PassOriginX)},
		{"pass_origin_y", unsafe.Offsetof(FrameUniforms{}.PassOriginY)},
		{"stop_count", unsafe.Offsetof(FrameUniforms{}.StopCount)},
		{"xform3d_count", unsafe.Offsetof(FrameUniforms{}.Xform3DCount)},
	} {
		f, ok := frameCB.fields[tc.hlslField]
		if !ok || f.offset != tc.goOffset {
			t.Errorf("FrameCB.%s offset = (%v, %d), want %d", tc.hlslField, ok, f.offset, tc.goOffset)
		}
	}

	blurCB := parseHLSLBlockLayout(t, shaderSource, `cbuffer\s+BlurCB\s*:\s*register\(b1\)`, true)
	if blurCB.size != unsafe.Sizeof(BlurUniforms{}) {
		t.Fatalf("HLSL BlurCB size = %d, Go BlurUniforms = %d", blurCB.size, unsafe.Sizeof(BlurUniforms{}))
	}
	for _, tc := range []struct {
		hlslField string
		goOffset  uintptr
	}{
		{"blur_bounds_px", unsafe.Offsetof(BlurUniforms{}.BoundsPx)},
		{"blur_radii_px", unsafe.Offsetof(BlurUniforms{}.RadiiPx)},
		{"blur_tint", unsafe.Offsetof(BlurUniforms{}.Tint)},
		{"blur_texel_x", unsafe.Offsetof(BlurUniforms{}.TexelX)},
		{"blur_texel_y", unsafe.Offsetof(BlurUniforms{}.TexelY)},
		{"blur_radius_px", unsafe.Offsetof(BlurUniforms{}.RadiusPx)},
		{"blur_opacity", unsafe.Offsetof(BlurUniforms{}.Opacity)},
		{"blur_has_tint", unsafe.Offsetof(BlurUniforms{}.HasTint)},
		{"blur_layer_id", unsafe.Offsetof(BlurUniforms{}.LayerID)},
		{"blur_scale", unsafe.Offsetof(BlurUniforms{}.Scale)},
		{"blur_clip_count", unsafe.Offsetof(BlurUniforms{}.ClipCount)},
		{"blur_aux0", unsafe.Offsetof(BlurUniforms{}.Aux0)},
		{"blur_aux1", unsafe.Offsetof(BlurUniforms{}.Aux1)},
		{"blur_aux2", unsafe.Offsetof(BlurUniforms{}.Aux2)},
		{"blur_flags", unsafe.Offsetof(BlurUniforms{}.Flags)},
		{"blur_color_filter", unsafe.Offsetof(BlurUniforms{}.ColorFilter)},
	} {
		f, ok := blurCB.fields[tc.hlslField]
		if !ok || f.offset != tc.goOffset {
			t.Errorf("BlurCB.%s offset = (%v, %d), want %d", tc.hlslField, ok, f.offset, tc.goOffset)
		}
	}

	cpCB := parseHLSLBlockLayout(t, shaderSource, `cbuffer\s+CustomPassCB\s*:\s*register\(b2\)`, true)
	if cpCB.size != unsafe.Sizeof(CustomPassUniforms{}) {
		t.Fatalf("HLSL CustomPassCB size = %d, Go CustomPassUniforms = %d", cpCB.size, unsafe.Sizeof(CustomPassUniforms{}))
	}
}

func TestNonWindowsStubBehavior(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("stub behavior only applies on non-Windows targets")
	}
	if _, err := SharedDevice(); !errors.Is(err, driver.ErrUnsupported) {
		t.Errorf("SharedDevice() err = %v, want ErrUnsupported", err)
	}
	if _, err := NewDevice(); !errors.Is(err, driver.ErrUnsupported) {
		t.Errorf("NewDevice() err = %v, want ErrUnsupported", err)
	}
	if _, err := NewRenderer(nil, nil); !errors.Is(err, driver.ErrUnsupported) {
		t.Errorf("NewRenderer() err = %v, want ErrUnsupported", err)
	}
	if _, err := NewOffscreenRenderer(nil, 64, 64, 1); !errors.Is(err, driver.ErrUnsupported) {
		t.Errorf("NewOffscreenRenderer() err = %v, want ErrUnsupported", err)
	}
	var dev Device
	if dev.IsLost() || dev.MarkLost() != 0 {
		t.Error("stub Device.IsLost/MarkLost unexpected non-zero")
	}
	var r Renderer
	if got := r.Caps(); got.Backend != gpu.BackendD3D11 {
		t.Errorf("Caps().Backend = %v, want BackendD3D11", got.Backend)
	}
	if got := r.BufferAge(); got != 0 {
		t.Errorf("BufferAge() = %d, want 0", got)
	}
	if err := r.Resize(10, 10, 1); !errors.Is(err, driver.ErrUnsupported) {
		t.Errorf("Resize() err = %v, want ErrUnsupported", err)
	}
	if _, err := r.Render(nil, gpu.Resources{}); !errors.Is(err, driver.ErrUnsupported) {
		t.Errorf("Render() err = %v, want ErrUnsupported", err)
	}
	if err := r.Present(); !errors.Is(err, driver.ErrUnsupported) {
		t.Errorf("Present() err = %v, want ErrUnsupported", err)
	}
	if _, _, _, ok := r.Readback(nil); ok {
		t.Error("Readback() ok = true, want false")
	}
}
