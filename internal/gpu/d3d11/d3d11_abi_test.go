package d3d11

import (
	"encoding/binary"
	"errors"
	"runtime"
	"strings"
	"testing"
	"unsafe"

	"github.com/ekesti/etch/internal/gpu"
	"github.com/ekesti/etch/internal/platform"
	"github.com/ekesti/etch/internal/scene"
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
		{"FrameUniforms", unsafe.Sizeof(FrameUniforms{}), 16},
		{"BlurUniforms", unsafe.Sizeof(BlurUniforms{}), 80},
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
		{"scene.ParamEntry", unsafe.Sizeof(scene.ParamEntry{}), 32},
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
		{"BlurUniforms.TexelX", unsafe.Offsetof(BlurUniforms{}.TexelX), 48},
		{"BlurUniforms.HasTint", unsafe.Offsetof(BlurUniforms{}.HasTint), 64},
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
		{"DXGI_ERROR_DEVICE_REMOVED", dxgiErrorDeviceRemoved, 0x887A0005},
		{"DXGI_ERROR_DEVICE_HUNG", dxgiErrorDeviceHung, 0x887A0006},
		{"DXGI_ERROR_DEVICE_RESET", dxgiErrorDeviceReset, 0x887A0007},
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
		"ps_sdf",
		"ps_glyph_mask",
		"ps_glyph_color",
		"ps_glyph_subpixel",
		"ps_image",
		"ps_clip_mask",
		"ps_blur_downsample",
		"ps_blur_upsample",
		"ps_backdrop_composite",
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
}

func TestNonWindowsStubBehavior(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("stub behavior only applies on non-Windows targets")
	}
	if _, err := SharedDevice(); !errors.Is(err, platform.ErrUnsupported) {
		t.Errorf("SharedDevice() err = %v, want ErrUnsupported", err)
	}
	if _, err := NewDevice(); !errors.Is(err, platform.ErrUnsupported) {
		t.Errorf("NewDevice() err = %v, want ErrUnsupported", err)
	}
	if _, err := NewRenderer(nil, nil); !errors.Is(err, platform.ErrUnsupported) {
		t.Errorf("NewRenderer() err = %v, want ErrUnsupported", err)
	}
	if _, err := NewOffscreenRenderer(nil, 64, 64, 1); !errors.Is(err, platform.ErrUnsupported) {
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
	if _, err := r.Render(nil, gpu.Resources{}); !errors.Is(err, platform.ErrUnsupported) {
		t.Errorf("Render() err = %v, want ErrUnsupported", err)
	}
	if err := r.Present(); !errors.Is(err, platform.ErrUnsupported) {
		t.Errorf("Present() err = %v, want ErrUnsupported", err)
	}
	if _, _, _, ok := r.Readback(nil); ok {
		t.Error("Readback() ok = true, want false")
	}
}
