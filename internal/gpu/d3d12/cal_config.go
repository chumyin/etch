package d3d12

import (
	"os"

	"github.com/ekesti/etch/internal/gfx/gpu"
	"github.com/ekesti/etch/internal/gfx/scene"
)

// CalConfig holds Windows D3D12 SM 6.6 IMR/TBDR calibration parameters (ADR-005, ADR-006, ADR-007).
// ROV (Rasterizer Ordered Views) remains disabled by default pending Windows DX-1..DX-7 calibration.
type CalConfig struct {
	UseROV                bool
	IMRScratchBudgetBytes uint32
	UseScissoredPerGroup  bool
	PSOBuckets            uint32
	MaxGlyphsPerRun       uint32
	PassADepthBiasStep    float32
	CullThresholds        scene.CullThresholds
}

// DefaultCalConfig returns the locked default Windows D3D12 calibration configuration.
func DefaultCalConfig() CalConfig {
	cfg := CalConfig{
		UseROV:                false,
		IMRScratchBudgetBytes: gpu.DefaultIMRScratchBudgetBytes,
		UseScissoredPerGroup:  false,
		PSOBuckets:            1,
		MaxGlyphsPerRun:       scene.MaxGlyphsPerRun,
		PassADepthBiasStep:    0.25,
		CullThresholds:        scene.DefaultIMRThresholds(),
	}
	if os.Getenv("ETCH_D3D12_ROV") == "1" {
		cfg.UseROV = true
	}
	if os.Getenv("ETCH_D3D12_SCISSORED_PER_GROUP") == "1" {
		cfg.UseScissoredPerGroup = true
	}
	return cfg
}
