// Package gpu defines public, lightweight GPU resource handles and descriptors
// for images, external textures, and custom shader materials.
package gpu

import (
	"fmt"

	"github.com/ekesti/etch/internal/gfx/gpubridge"
)

func init() {
	gpubridge.MakeImageHandle = func(id uint16, gen uint64) any { return ImageHandle{id: id, gen: gen} }
	gpubridge.ImageHandleParts = func(h any) (uint16, uint64) {
		v, _ := h.(ImageHandle)
		return v.id, v.gen
	}
	gpubridge.MakeTextureHandle = func(id uint16, gen uint32) any { return TextureHandle{id: id, gen: gen} }
	gpubridge.TextureHandleParts = func(h any) (uint16, uint32) {
		v, _ := h.(TextureHandle)
		return v.id, v.gen
	}
	gpubridge.MakeMaterialHandle = func(id uint16, gen uint32) any { return MaterialHandle{id: id, gen: gen} }
	gpubridge.MaterialHandleParts = func(h any) (uint16, uint32) {
		v, _ := h.(MaterialHandle)
		return v.id, v.gen
	}
}

// MaxCustomTextures is the maximum number of external textures bound to a single custom shader draw.
const MaxCustomTextures = 4

// BackendKind identifies a rendering backend implementation.
type BackendKind uint8

const (
	BackendSoftware BackendKind = iota
	BackendMetal
	BackendVulkan
	BackendD3D12
)

func (b BackendKind) String() string {
	switch b {
	case BackendSoftware:
		return "software"
	case BackendMetal:
		return "metal"
	case BackendVulkan:
		return "vulkan"
	case BackendD3D12:
		return "d3d12"
	default:
		return fmt.Sprintf("backend(%d)", b)
	}
}

// ImageHandle is a lightweight generational reference for a retained uploaded image.
type ImageHandle struct {
	id  uint16
	gen uint64
}

// Valid reports whether h references a non-zero image slot.
func (h ImageHandle) Valid() bool { return h.id != 0 }

// TextureHandle is a lightweight generational reference to a registered
// external GPU or cross-surface texture slot.
type TextureHandle struct {
	id  uint16
	gen uint32
}

// Valid reports whether h references a non-zero texture slot.
func (h TextureHandle) Valid() bool { return h.id != 0 }

// MaterialHandle is a lightweight generational reference to a registered
// custom shader material.
type MaterialHandle struct {
	id  uint16
	gen uint32
}

// Valid reports whether h references a non-zero material slot.
func (h MaterialHandle) Valid() bool { return h.id != 0 }

// MaterialBlendMode selects how a custom material's premultiplied RGBA output is composited.
type MaterialBlendMode uint8

const (
	// MaterialBlendPremul composites src + dst*(1 - src.a) (standard premultiplied alpha).
	MaterialBlendPremul MaterialBlendMode = iota
	// MaterialBlendOpaque writes src directly over dst without blending.
	MaterialBlendOpaque
	// MaterialBlendAdd adds src + dst (additive lighting/glow).
	MaterialBlendAdd
)

func (m MaterialBlendMode) String() string {
	switch m {
	case MaterialBlendPremul:
		return "premul"
	case MaterialBlendOpaque:
		return "opaque"
	case MaterialBlendAdd:
		return "add"
	default:
		return fmt.Sprintf("blend(%d)", m)
	}
}

// CustomFragInput carries per-pixel inputs passed to MaterialDesc.SoftwareFrag
// and mirrors the portable GPU shader ABI across Metal, Vulkan, and D3D12.
// Callers constructing CustomFragInput or MaterialDesc should use keyed struct
// literals so future additive fields remain backwards-compatible.
type CustomFragInput struct {
	UV         [2]float32                    // normalized [0,1] across primitive bounds
	LocalPx    [2]float32                    // pixel offset from primitive top-left
	SizePx     [2]float32                    // primitive size in physical pixels
	Color      [4]float32                    // premultiplied tint * layer opacity
	U0         [4]float32                    // inline uniform vec4
	U1         [4]float32                    // secondary uniform vec4
	U2         [4]float32                    // tertiary uniform vec4
	SampleTex0 func(u, v float32) [4]float32 // samples bound Tex0 in premultiplied linear-sRGB RGBA (or zero)
	SampleTex1 func(u, v float32) [4]float32 // samples bound Tex1 in premultiplied linear-sRGB RGBA (or zero)
	SampleTex2 func(u, v float32) [4]float32 // samples bound Tex2 in premultiplied linear-sRGB RGBA (or zero)
	SampleTex3 func(u, v float32) [4]float32 // samples bound Tex3 in premultiplied linear-sRGB RGBA (or zero)
}

// MaterialDesc defines a cross-backend custom shader material.
type MaterialDesc struct {
	Name            string
	EntryPoint      string // defaults to "etch_main"
	BlendMode       MaterialBlendMode
	ExpectsTextures int  // advisory count (0..4) for DevTools telemetry
	ReadsBackdrop   bool // samples the rendered backdrop as tex0

	// Portable fragment body compiled AOT into MSL 3, SPIR-V 1.6, and HLSL SM 6.6.
	PortableSource string

	// Metal (darwin): MSL source snippet or precompiled .metallib bytecode.
	MSLSource string
	MTLLib    []byte

	// Vulkan (linux/darwin): precompiled SPIR-V fragment shader bytecode.
	SPIRV []byte

	// D3D12 (windows): HLSL SM 5.1+ snippet (compiled to DXBC) or precompiled DXIL bytecode.
	HLSLSource string
	DXIL       []byte

	// Software: deterministic Go per-pixel reference implementation.
	SoftwareFrag func(in CustomFragInput) [4]float32

	// OnRelease is invoked strictly after in-flight GPU frames referencing this
	// generation have retired (or on Delete/Close).
	OnRelease func()
}

// TextureFormat identifies the pixel and plane organization of an external texture.
type TextureFormat uint8

const (
	TexFormatRGBA8Premul TextureFormat = iota
	TexFormatBGRA8Premul
	// TexFormatNV12 is bi-planar 4:2:0 YCbCr: plane 0 = Y (W x H, 1 byte/px),
	// plane 1 = interleaved CbCr ((W+1)/2 x (H+1)/2, 2 bytes/px).
	TexFormatNV12
	// TexFormatI420 is tri-planar 4:2:0 YCbCr: plane 0 = Y (W x H), plane 1 = Cb (U),
	// plane 2 = Cr (V); both chroma planes are (W+1)/2 x (H+1)/2 at 1 byte/px.
	TexFormatI420
)

// IsYCbCr reports whether f is a YCbCr format sampled through ColorSpace/Range.
func (f TextureFormat) IsYCbCr() bool { return f == TexFormatNV12 || f == TexFormatI420 }

// Planes returns the number of image planes of f (1 RGBA, 2 NV12, 3 I420).
func (f TextureFormat) Planes() int {
	switch f {
	case TexFormatNV12:
		return 2
	case TexFormatI420:
		return 3
	default:
		return 1
	}
}

func (f TextureFormat) String() string {
	switch f {
	case TexFormatRGBA8Premul:
		return "rgba8"
	case TexFormatBGRA8Premul:
		return "bgra8"
	case TexFormatNV12:
		return "nv12"
	case TexFormatI420:
		return "i420"
	default:
		return fmt.Sprintf("format(%d)", f)
	}
}

// YCbCrColorSpace selects the color matrix for planar/bi-planar YCbCr textures.
type YCbCrColorSpace uint8

const (
	YCbCrBT709 YCbCrColorSpace = iota
	YCbCrBT601
	YCbCrBT2020
)

func (c YCbCrColorSpace) String() string {
	switch c {
	case YCbCrBT709:
		return "bt709"
	case YCbCrBT601:
		return "bt601"
	case YCbCrBT2020:
		return "bt2020"
	default:
		return fmt.Sprintf("ycbcr(%d)", c)
	}
}

// YCbCrRange selects limited (video) or full-range sample scaling.
type YCbCrRange uint8

const (
	YCbCrRangeLimited YCbCrRange = iota
	YCbCrRangeFull
)

func (r YCbCrRange) String() string {
	switch r {
	case YCbCrRangeLimited:
		return "limited"
	case YCbCrRangeFull:
		return "full"
	default:
		return fmt.Sprintf("range(%d)", r)
	}
}

// ExternalHandleKind identifies the backing native/OS or CPU handle kind.
type ExternalHandleKind uint8

const (
	ExternalHandleNone ExternalHandleKind = iota
	ExternalHandleIOSurface
	ExternalHandleMTLTexture
	ExternalHandleDMABuf
	ExternalHandleVkImage
	ExternalHandleDXGIShared
	ExternalHandleSoftwareBuffer
)

func (k ExternalHandleKind) String() string {
	switch k {
	case ExternalHandleNone:
		return "none"
	case ExternalHandleIOSurface:
		return "iosurface"
	case ExternalHandleMTLTexture:
		return "mtl_texture"
	case ExternalHandleDMABuf:
		return "dma_buf"
	case ExternalHandleVkImage:
		return "vk_image"
	case ExternalHandleDXGIShared:
		return "dxgi_shared"
	case ExternalHandleSoftwareBuffer:
		return "software_buffer"
	default:
		return fmt.Sprintf("handle(%d)", k)
	}
}

// ExternalTextureDesc describes an externally produced or exported texture
// (native GPU handle, DMA-BUF/DXGI/IOSurface handle, or CPU buffer fallback).
type ExternalTextureDesc struct {
	Kind          ExternalHandleKind
	Width         int
	Height        int
	Format        TextureFormat
	ColorSpace  YCbCrColorSpace
	Range       YCbCrRange
	BackendHint BackendKind

	// Native GPU / OS handles (zero-copy interop).
	Handle      uintptr
	AuxHandle   uintptr
	FD          int32
	PlaneCount  int
	Strides     [4]uint32
	Offsets     [4]uint32
	DRMModifier uint64

	// Cross-queue / cross-device synchronization hints.
	KeyedMutexKey uint64
	HasKeyedMutex bool
	SyncFence     uintptr
	SyncValue     uint64

	// Software / CPU buffer fallback planes.
	CPUPixels       []byte
	CPUStride       int
	CPUChroma       []byte
	CPUChromaStride int
	CPUChromaV      []byte

	// OnRelease is invoked strictly after in-flight GPU frames referencing this
	// generation have retired (or on Delete/Close).
	OnRelease func()
}
