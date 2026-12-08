package gpu

// ResidencyTier describes the host's current GPU/surface memory residency tier.
type ResidencyTier uint8

const (
	// ResidencyActive keeps full active swapchain and warm GPU scratch.
	ResidencyActive ResidencyTier = iota
	// ResidencyTier1A is short visible idle (~2–3s): drops transient/blur/staging
	// scratch and prefetched drawables while keeping warm atlases and GPU pools.
	ResidencyTier1A
	// ResidencyTier1B is deep visible idle / unfocused (~15–30s): marks cold
	// resources volatile and may release spare swapchain back-buffers.
	ResidencyTier1B
	// ResidencyHidden means the surface is hidden or occluded: stops display
	// link ticks and lets GPU resources become purgeable/reclaimable.
	ResidencyHidden
	// ResidencyLowMemory requests immediate aggressive trimming under OS memory pressure.
	ResidencyLowMemory
)
