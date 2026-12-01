package geom

// FrameUrgency tells a RenderHost whether to deliver the next SurfaceFrame
// immediately (zero-wait cold wake from idle) or aligned to display refresh.
type FrameUrgency uint8

const (
	// FramePaced aligns the next SurfaceFrame to the display's VSync / display
	// link cadence (used for frame #2+ of continuous motion).
	FramePaced FrameUrgency = iota
	// FrameImmediate delivers the next SurfaceFrame without waiting for VSync
	// (used for the first frame waking out of idle on input or state change).
	FrameImmediate
)

// ResidencyTier describes the host's current GPU/surface memory residency tier.
type ResidencyTier uint8

const (
	// ResidencyActive keeps full active swapchain and warm GPU scratch.
	ResidencyActive ResidencyTier = iota
	// ResidencyTier1A is short visible idle (~2–3s): drops transient/blur/staging
	// scratch and prefetched drawables while keeping warm atlases and slabs.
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

// HostCaps describes static and dynamic rendering capabilities of a RenderHost.
type HostCaps uint32

const (
	// CapDisplayLink reports native display-tick pacing (e.g. CADisplayLink).
	CapDisplayLink HostCaps = 1 << iota
	// CapRefreshWait reports off-main-thread refresh waiting (e.g. DwmFlush).
	CapRefreshWait
	// CapFrameRateControl reports variable display refresh requests (ProMotion).
	CapFrameRateControl
	// CapNativeDamage reports partial-damage software presentation (DamageHost).
	CapNativeDamage
	// CapWideGamut reports Display P3 / wide-gamut display capability.
	CapWideGamut
	// CapVibrancy reports native OS backdrop/vibrancy behind transparent frames.
	CapVibrancy
	// CapCompositorTree reports hybrid OS compositor layer promotion (CompositorHost).
	CapCompositorTree
	// CapEmbeddedViews reports native child view embedding (ViewSurface).
	CapEmbeddedViews
	// CapMetalLayer reports a dedicated CAMetalLayer host on macOS.
	CapMetalLayer
	// CapDirectComposition reports DirectComposition / no-redirection-bitmap presentation on Windows.
	CapDirectComposition
	// CapImmediateFrames reports RequestFrame triggers immediate paint without display link wait.
	CapImmediateFrames
)

// Has reports whether all bits in mask are set on c.
func (c HostCaps) Has(mask HostCaps) bool { return c&mask == mask }
