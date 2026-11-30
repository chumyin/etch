package platform

import (
	"image"

	"github.com/ekesti/etch/transfer"
)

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

// RenderHost is the consolidated presentation, pacing, and residency half of a
// platform.Surface. L0.3/L0.4 scene and GPU backends depend only on RenderHost
// without coupling to input, IME, accessibility, or drag-and-drop.
// Its methods run on the main thread unless documented otherwise.
type RenderHost interface {
	// Caps returns the host's capability bitmask.
	Caps() HostCaps
	// Native returns the native handles a GPU backend renders into.
	Native() SurfaceNative
	// Size returns the surface size in DIPs and backing scale factor.
	Size() (width, height, scale float64)
	// RefreshRate returns the display's maximum refresh rate in Hz, or 0 if unknown.
	RefreshRate() float64
	// Occluded reports whether nothing of the surface is currently visible on screen.
	Occluded() bool
	// WideGamut reports whether the display showing the surface supports wide gamut (e.g. P3).
	WideGamut() bool
	// ShowsMaterial reports whether a native vibrancy/material shows behind transparent pixels.
	ShowsMaterial() bool
	// RequestFrame schedules a SurfaceFrame event with the requested urgency.
	// Pending requests coalesce cleanly.
	RequestFrame(urgency FrameUrgency)
	// FrameNow dispatches a SurfaceFrame immediately for a deferred paced frame.
	FrameNow()
	// SetFrameRate hints the desired frame rate for variable-refresh displays (0 = display max).
	SetFrameRate(fps float64)
	// SetResidency informs the host of the current idle/visibility/memory residency tier.
	SetResidency(tier ResidencyTier)
	// SetBackground sets the opaque fallback fill color shown during live resize before a frame commits.
	SetBackground(c Color)
	// SetOpaque hints whether the presented frame fills the surface opaquely (enables OS compositor fast paths).
	SetOpaque(opaque bool)
	// FirstFrame marks that the content presented its initial frame (ready to reveal/uncloak).
	FirstFrame()
	// PresentPixels presents premultiplied BGRA software pixels (stride bytes/row, width×height device pixels).
	PresentPixels(pix []byte, stride, width, height int)
}

// DamageHost is an optional RenderHost extension supporting partial-damage
// software presentation (e.g. GTK/Cairo and headless fake surfaces).
type DamageHost interface {
	PresentDamage(pix []byte, stride, width, height int, damage []image.Rectangle)
}

// RefreshHost is an optional RenderHost extension whose software presentation
// synchronizes to display refresh off the main thread (e.g. Windows DwmFlush).
type RefreshHost interface {
	// AwaitRefresh blocks off the main thread until the next display refresh.
	AwaitRefresh()
}

// SurfaceInput is the user-input, IME, accessibility, and drag-and-drop half of
// a platform.Surface. Its methods run on the main thread.
type SurfaceInput interface {
	// SetCursor sets the pointer's shape over the surface.
	SetCursor(c Cursor)
	// SetTextInput turns text input (IME composition) on for an editable
	// element, telling input methods where its caret is and the text
	// around it, or off.
	SetTextInput(t TextInputState)
	// UpdateAccessibility gives assistive technology the content's
	// elements. The content calls it after every frame once the surface
	// sent AccessibilityOn.
	UpdateAccessibility(tree *AccessTree)
	// StartDataDrag starts a native transfer; CancelDataDrag cancels the
	// source owned by this surface. Both run on the main thread.
	StartDataDrag(DragRequest)
	CancelDataDrag()
	// SetDropFormats registers the formats the content can receive.
	SetDropFormats([]transfer.Format)
}
