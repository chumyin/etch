package macos

import "github.com/ekesti/etch/gfx/gpu"

// WrapIOSurface builds an ExternalTextureDesc wrapping an existing IOSurfaceRef
// for single-plane RGBA8 or BGRA8 zero-copy GPU sampling.
func WrapIOSurface(ioSurface uintptr, width, height int, format gpu.TextureFormat) gpu.ExternalTextureDesc {
	return gpu.ExternalTextureDesc{
		Kind:          gpu.ExternalHandleIOSurface,
		Width:         width,
		Height:        height,
		Format:        format,
		Premultiplied: true,
		BackendHint:   gpu.BackendMetal,
		Handle:        ioSurface,
	}
}

// WrapIOSurfaceNV12 builds an ExternalTextureDesc wrapping a bi-planar 420v/420f
// NV12 IOSurfaceRef for zero-copy Metal YCbCr shader sampling.
func WrapIOSurfaceNV12(ioSurface uintptr, width, height int, cs gpu.YCbCrColorSpace, rng gpu.YCbCrRange) gpu.ExternalTextureDesc {
	return gpu.ExternalTextureDesc{
		Kind:        gpu.ExternalHandleIOSurface,
		Width:       width,
		Height:      height,
		Format:      gpu.TexFormatNV12,
		ColorSpace:  cs,
		Range:       rng,
		BackendHint: gpu.BackendMetal,
		Handle:      ioSurface,
	}
}

// WrapMTLTexture builds an ExternalTextureDesc wrapping an unowned id<MTLTexture>.
func WrapMTLTexture(mtlTex uintptr, width, height int, format gpu.TextureFormat) gpu.ExternalTextureDesc {
	return gpu.ExternalTextureDesc{
		Kind:          gpu.ExternalHandleMTLTexture,
		Width:         width,
		Height:        height,
		Format:        format,
		Premultiplied: true,
		BackendHint:   gpu.BackendMetal,
		Handle:        mtlTex,
	}
}
