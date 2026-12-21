package windows

import "ekesti.dev/etch/gfx/gpu"

// D3D12Context holds Etch's shared Direct3D 12 and DXGI handles for native
// Windows GPU and zero-copy DXGI shared-handle interop.
type D3D12Context struct {
	Device       uintptr // ID3D12Device*
	CommandQueue uintptr // ID3D12CommandQueue*
	Adapter      uintptr // IDXGIAdapter1*
	Factory      uintptr // IDXGIFactory4*
}

// SharedTexture holds a shared Direct3D 12 Texture2D resource and its NT DXGI
// shared handle suitable for zero-copy gpu.ExternalHandleDXGIShared exchange.
// Release it via ReleaseSharedTexture after any GPU frames referencing it have retired.
type SharedTexture struct {
	Resource     uintptr           // ID3D12Resource*
	SharedHandle uintptr           // NT HANDLE from ID3D12Device::CreateSharedHandle
	AuxHandle    uintptr           // stable non-zero UID for zero-churn SRV reuse
	Width        int               // width in pixels
	Height       int               // height in pixels
	Format       gpu.TextureFormat // gpu.TexFormatBGRA8Premul or gpu.TexFormatRGBA8Premul
}

// Valid reports whether t references a live shared D3D12 texture and NT handle.
func (t SharedTexture) Valid() bool {
	return t.Resource != 0 && t.SharedHandle != 0 && t.Width > 0 && t.Height > 0
}

// ExternalTextureDesc builds a gpu.ExternalTextureDesc for zero-copy registration
// with ui.Resources.RegisterTexture or ui.Resources.UpdateTexture.
func (t SharedTexture) ExternalTextureDesc() gpu.ExternalTextureDesc {
	if !t.Valid() {
		return gpu.ExternalTextureDesc{}
	}
	return gpu.ExternalTextureDesc{
		Kind:        gpu.ExternalHandleDXGIShared,
		Width:       t.Width,
		Height:      t.Height,
		Format:      t.Format,
		BackendHint: gpu.BackendD3D12,
		Handle:      t.SharedHandle,
		AuxHandle:   t.AuxHandle,
	}
}
