package windows

import "github.com/ekesti/etch/gfx/gpu"

// WrapD3D11Texture builds an ExternalTextureDesc wrapping an ID3D11Texture2D*
// on Etch's shared ID3D11Device for zero-copy shader resource binding.
func WrapD3D11Texture(tex uintptr, width, height int, format gpu.TextureFormat) gpu.ExternalTextureDesc {
	return gpu.ExternalTextureDesc{
		Kind:          gpu.ExternalHandleD3D11Texture,
		Width:         width,
		Height:        height,
		Format:        format,
		Premultiplied: true,
		BackendHint:   gpu.BackendD3D11,
		Handle:        tex,
	}
}

// WrapDXGISharedHandle builds an ExternalTextureDesc wrapping a DXGI shared
// HANDLE or NT HANDLE for cross-adapter/cross-process zero-copy D3D11 import.
func WrapDXGISharedHandle(handle uintptr, width, height int, format gpu.TextureFormat, keyedMutex bool, mutexKey uint64) gpu.ExternalTextureDesc {
	return gpu.ExternalTextureDesc{
		Kind:          gpu.ExternalHandleDXGIShared,
		Width:         width,
		Height:        height,
		Format:        format,
		Premultiplied: true,
		BackendHint:   gpu.BackendD3D11,
		Handle:        handle,
		HasKeyedMutex: keyedMutex,
		KeyedMutexKey: mutexKey,
	}
}

// WrapDXGISharedNV12 builds an ExternalTextureDesc wrapping a shared NV12 DXGI
// HANDLE for hardware-decoded video YCbCr sampling in D3D11.
func WrapDXGISharedNV12(handle uintptr, width, height int, cs gpu.YCbCrColorSpace, rng gpu.YCbCrRange, keyedMutex bool, mutexKey uint64) gpu.ExternalTextureDesc {
	return gpu.ExternalTextureDesc{
		Kind:          gpu.ExternalHandleDXGIShared,
		Width:         width,
		Height:        height,
		Format:        gpu.TexFormatNV12,
		ColorSpace:    cs,
		Range:         rng,
		BackendHint:   gpu.BackendD3D11,
		Handle:        handle,
		HasKeyedMutex: keyedMutex,
		KeyedMutexKey: mutexKey,
	}
}
