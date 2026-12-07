package gpu

import (
	"fmt"

	"github.com/ekesti/etch/gfx/scene"
)

// BackendKind identifies an L0.4 rendering backend implementation.
type BackendKind uint8

const (
	BackendSoftware BackendKind = iota
	BackendMetal
	BackendD3D11
	BackendVulkan
)

func (b BackendKind) String() string {
	switch b {
	case BackendSoftware:
		return "software"
	case BackendMetal:
		return "metal"
	case BackendD3D11:
		return "d3d11"
	case BackendVulkan:
		return "vulkan"
	default:
		return fmt.Sprintf("backend(%d)", b)
	}
}

// Caps describes the static and dynamic GPU capabilities exposed by a Renderer.
type Caps struct {
	Backend           BackendKind
	UnifiedMemory     bool
	PartialDamage     bool
	SubpixelText      bool
	MemorylessStencil bool
	BackdropBlur      bool
	NativeCompositor  bool
	WideGamut         bool
	ExternalTexture   bool
	ExternalYCbCr     bool
	SubtreeExport     bool
	CustomShaders     bool
	MaxTextureSize    int
	MaxInFlight       int
	HardwareMSAA      int
}

// FrameStats records compact, allocation-free per-frame telemetry from Render.
type FrameStats struct {
	Draws          uint32
	Instances      uint32
	UploadedBytes  uint64
	DamageRects    uint32
	BlurPasses     uint32
	CustomDraws    uint32
	StagedCopies   uint32
	PurgeableBytes uint64
	CompileNS      int64
	EncodeNS       int64
	PresentNS      int64
	HostWaitNS     int64 // out-of-process display host IPC/ACK wait excluded from app frame budget
	FullDamage     bool
}

// ColorF represents premultiplied floating-point RGBA channels.
type ColorF [4]float32

// UnpackRGBA8 unpacks a scene.PackRGBA8 premultiplied uint32 into [0, 1] floats.
func UnpackRGBA8(rgba uint32) ColorF {
	const inv255 = float32(1.0 / 255.0)
	return ColorF{
		float32(rgba&0xFF) * inv255,
		float32((rgba>>8)&0xFF) * inv255,
		float32((rgba>>16)&0xFF) * inv255,
		float32((rgba>>24)&0xFF) * inv255,
	}
}

// ResolvePrimitiveColor resolves the primary premultiplied RGBA color of p from
// either InlineColor or params[ParamID].
func ResolvePrimitiveColor(p scene.Primitive, params []scene.ParamEntry) ColorF {
	if p.Flags&scene.PrimFlagInlineColor != 0 {
		return UnpackRGBA8(p.InlineColor)
	}
	idx := int(p.ParamID)
	if idx > 0 && idx < len(params) {
		return ColorF(params[idx].Color)
	}
	return ColorF{}
}

// ResolveExtraColor resolves the secondary color (e.g. rectangle border color)
// stored at params[ExtraParamID].
func ResolveExtraColor(p scene.Primitive, params []scene.ParamEntry) ColorF {
	idx := int(p.ExtraParamID)
	if idx > 0 && idx < len(params) {
		return ColorF(params[idx].Color)
	}
	return ColorF{}
}
