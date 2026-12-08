package gpu

import "fmt"

// BackendKind identifies an L0.4 rendering backend implementation.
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

const (
	// DefaultMaxMemorylessDepth is the TBDR Tile-SRAM nesting budget (ADR-001/Exp D).
	DefaultMaxMemorylessDepth    uint8  = 4
	DefaultIMRScratchBudgetBytes uint32 = 2 << 20 // 2 MiB L2 ScratchRT cap (ADR-006/VK-3A)
)

// Caps describes the static and dynamic GPU capabilities exposed by a Renderer.
type Caps struct {
	Backend                                            BackendKind
	UnifiedMemory, PartialDamage, MemorylessStencil    bool
	BackdropBlur, NativeCompositor, WideGamut          bool
	ExternalTexture, ExternalYCbCr, SubtreeExport      bool
	CustomShaders, HasLazilyAllocated, HasResidencySet bool
	SupportsComputeROIBlur                             bool
	MaxMemorylessDepth                                 uint8
	IMRScratchBudgetBytes                              uint32
	MaxTextureSize, MaxInFlight, HardwareMSAA          int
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
