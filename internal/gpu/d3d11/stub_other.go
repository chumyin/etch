//go:build !windows

package d3d11

import (
	"github.com/ekesti/etch/gfx/gpu"
	"github.com/ekesti/etch/gfx/scene"
	"github.com/ekesti/etch/internal/os/driver"
)

// Device is a placeholder Direct3D 11 device type on non-Windows targets.
type Device struct{}

// Renderer is a placeholder Direct3D 11 renderer type on non-Windows targets.
type Renderer struct{}

var (
	_ gpu.Renderer                = (*Renderer)(nil)
	_ gpu.ReadbackRenderer        = (*Renderer)(nil)
	_ gpu.SessionResetter         = (*Renderer)(nil)
	_ gpu.OverlayRenderer         = (*Renderer)(nil)
	_ gpu.OffscreenTargetExporter = (*Renderer)(nil)
	_ gpu.ExportPassReader        = (*Renderer)(nil)
)

// SharedDevice returns platform.ErrUnsupported on non-Windows platforms.
func SharedDevice() (*Device, error) { return nil, driver.ErrUnsupported }

// NewDevice returns platform.ErrUnsupported on non-Windows platforms.
func NewDevice() (*Device, error) { return nil, driver.ErrUnsupported }

// NewRenderer returns platform.ErrUnsupported on non-Windows platforms.
func NewRenderer(_ *Device, _ driver.RenderHost) (*Renderer, error) {
	return nil, driver.ErrUnsupported
}

// NewOffscreenRenderer returns platform.ErrUnsupported on non-Windows platforms.
func NewOffscreenRenderer(_ *Device, _, _ int, _ float32) (*Renderer, error) {
	return nil, driver.ErrUnsupported
}

// Close releases any resources held by Device (no-op on non-Windows platforms).
func (*Device) Close() {}

// Trim trims driver-allocated GPU memory (no-op on non-Windows platforms).
func (*Device) Trim() {}

// IsLost reports whether the device has been lost (always false on non-Windows platforms).
func (*Device) IsLost() bool { return false }

// MarkLost records device loss and returns 0 on non-Windows platforms.
func (*Device) MarkLost() uintptr { return 0 }

// D3D11Device returns 0 on non-Windows platforms.
func (*Device) D3D11Device() uintptr { return 0 }

// D3D11Context returns 0 on non-Windows platforms.
func (*Device) D3D11Context() uintptr { return 0 }

// LockContext is a no-op on non-Windows platforms.
func (*Device) LockContext() {}

// UnlockContext is a no-op on non-Windows platforms.
func (*Device) UnlockContext() {}

// Caps returns the Direct3D 11 backend identifier on non-Windows platforms.
func (*Renderer) Caps() gpu.Caps { return gpu.Caps{Backend: gpu.BackendD3D11} }

// BufferAge returns 0 on non-Windows platforms.
func (*Renderer) BufferAge() int { return 0 }

// Render returns platform.ErrUnsupported on non-Windows platforms.
func (*Renderer) Render(_ *scene.FramePlan, _ gpu.Resources) (gpu.FrameStats, error) {
	return gpu.FrameStats{}, driver.ErrUnsupported
}

// Present returns platform.ErrUnsupported on non-Windows platforms.
func (*Renderer) Present() error { return driver.ErrUnsupported }

// Resize updates render target dimensions (no-op on non-Windows platforms).
func (*Renderer) Resize(_, _ int, _ float32) error { return driver.ErrUnsupported }

// SetResidency updates GPU memory residency tier (no-op on non-Windows platforms).
func (*Renderer) SetResidency(_ driver.ResidencyTier) {}

// Readback returns false on non-Windows platforms.
func (*Renderer) Readback(_ []byte) (stride, width, height int, ok bool) { return 0, 0, 0, false }

// Destroy releases renderer resources (no-op on non-Windows platforms).
func (*Renderer) Destroy() {}

// ResetSession resets session-scoped caches (no-op on non-Windows platforms).
func (*Renderer) ResetSession() {}

// RenderOverlay composites an overlay FramePlan (unsupported on non-Windows platforms).
func (*Renderer) RenderOverlay(_ *scene.FramePlan, _ gpu.Resources) (gpu.FrameStats, error) {
	return gpu.FrameStats{}, driver.ErrUnsupported
}

// ExportOffscreenTexture returns false on non-Windows platforms.
func (*Renderer) ExportOffscreenTexture() (gpu.ExternalTextureDesc, bool) {
	return gpu.ExternalTextureDesc{}, false
}

// ExportPassTexture returns false on non-Windows platforms.
func (*Renderer) ExportPassTexture(_ uint16) (gpu.ExternalTextureDesc, bool) {
	return gpu.ExternalTextureDesc{}, false
}

// ReadbackExportPass returns false on non-Windows platforms.
func (*Renderer) ReadbackExportPass(_ uint16, _ []byte) (stride, width, height int, ok bool) {
	return 0, 0, 0, false
}
