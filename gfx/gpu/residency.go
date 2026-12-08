package gpu

import "github.com/ekesti/etch/internal/os/driver"

// ResidencyTier aliases driver.ResidencyTier so OS drivers never import gfx/gpu.
type ResidencyTier = driver.ResidencyTier

const (
	ResidencyActive    = driver.ResidencyActive
	ResidencyTier1A    = driver.ResidencyTier1A
	ResidencyTier1B    = driver.ResidencyTier1B
	ResidencyHidden    = driver.ResidencyHidden
	ResidencyLowMemory = driver.ResidencyLowMemory
)
