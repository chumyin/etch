//go:build !windows

package d3d11

import (
	"github.com/ekesti/etch/internal/gpu"
	"github.com/ekesti/etch/internal/platform"
	"github.com/ekesti/etch/internal/scene"
)

// Device is a placeholder Direct3D 11 device type on non-Windows targets.
type Device struct{}

// Renderer is a placeholder Direct3D 11 renderer type on non-Windows targets.
type Renderer struct{}

var (
	_ gpu.Renderer         = (*Renderer)(nil)
	_ gpu.ReadbackRenderer = (*Renderer)(nil)
)

// SharedDevice returns platform.ErrUnsupported on non-Windows platforms.
func SharedDevice() (*Device, error) { return nil, platform.ErrUnsupported }

// NewDevice returns platform.ErrUnsupported on non-Windows platforms.
func NewDevice() (*Device, error) { return nil, platform.ErrUnsupported }

// NewRenderer returns platform.ErrUnsupported on non-Windows platforms.
func NewRenderer(_ *Device, _ platform.RenderHost) (*Renderer, error) {
	return nil, platform.ErrUnsupported
}

// NewOffscreenRenderer returns platform.ErrUnsupported on non-Windows platforms.
func NewOffscreenRenderer(_ *Device, _, _ int, _ float32) (*Renderer, error) {
	return nil, platform.ErrUnsupported
}

// Close releases any resources held by Device (no-op on non-Windows platforms).
func (*Device) Close() {}

// Trim trims driver-allocated GPU memory (no-op on non-Windows platforms).
func (*Device) Trim() {}

// IsLost reports whether the device has been lost (always false on non-Windows platforms).
func (*Device) IsLost() bool { return false }

// MarkLost records device loss and returns 0 on non-Windows platforms.
func (*Device) MarkLost() uintptr { return 0 }

// Caps returns the Direct3D 11 backend identifier on non-Windows platforms.
func (*Renderer) Caps() gpu.Caps { return gpu.Caps{Backend: gpu.BackendD3D11} }

// BeginFrame returns platform.ErrUnsupported on non-Windows platforms.
func (*Renderer) BeginFrame(_ *scene.FramePlan, _ gpu.Resources) error {
	return platform.ErrUnsupported
}

// Render returns platform.ErrUnsupported on non-Windows platforms.
func (*Renderer) Render(_ *scene.FramePlan, _ gpu.Resources) (gpu.FrameStats, error) {
	return gpu.FrameStats{}, platform.ErrUnsupported
}

// Present returns platform.ErrUnsupported on non-Windows platforms.
func (*Renderer) Present(_ platform.RenderHost) error { return platform.ErrUnsupported }

// Resize updates render target dimensions (no-op on non-Windows platforms).
func (*Renderer) Resize(_, _ int, _ float32) {}

// SetResidency updates GPU memory residency tier (no-op on non-Windows platforms).
func (*Renderer) SetResidency(_ platform.ResidencyTier) {}

// Readback returns false on non-Windows platforms.
func (*Renderer) Readback(_ []byte) (stride, width, height int, ok bool) { return 0, 0, 0, false }

// Destroy releases renderer resources (no-op on non-Windows platforms).
func (*Renderer) Destroy() {}
