//go:build !((linux || darwin) && !android && (amd64 || arm64))

package vulkan

import (
	"errors"

	"github.com/ekesti/etch/gfx/gpu"
	"github.com/ekesti/etch/gfx/scene"
	"github.com/ekesti/etch/internal/os/driver"
)

// ErrUnsupported is returned by the Vulkan backend on unsupported platforms.
var ErrUnsupported = errors.New("vulkan: backend requires linux or darwin (amd64/arm64)")

// DeviceOptions configures optional Vulkan instance/device behavior.
type DeviceOptions struct {
	Validation bool
}

// Device is a placeholder Vulkan device type on unsupported platforms.
type Device struct{}

// Renderer is a placeholder Vulkan renderer type on unsupported platforms.
type Renderer struct{}

var (
	_ gpu.Renderer         = (*Renderer)(nil)
	_ gpu.ReadbackRenderer = (*Renderer)(nil)
	_ gpu.SessionResetter  = (*Renderer)(nil)
	_ gpu.OverlayRenderer  = (*Renderer)(nil)
	_ gpu.FrameWaiter      = (*Renderer)(nil)
)

// SharedDevice returns ErrUnsupported on unsupported platforms.
func SharedDevice() (*Device, error) { return nil, ErrUnsupported }

// NewDevice returns ErrUnsupported on unsupported platforms.
func NewDevice() (*Device, error) { return nil, ErrUnsupported }

// NewDeviceWithOptions returns ErrUnsupported on unsupported platforms.
func NewDeviceWithOptions(_ DeviceOptions) (*Device, error) { return nil, ErrUnsupported }

// NewRenderer returns ErrUnsupported on unsupported platforms.
func NewRenderer(_ *Device, _ driver.RenderHost) (*Renderer, error) { return nil, ErrUnsupported }

// NewOffscreenRenderer returns ErrUnsupported on unsupported platforms.
func NewOffscreenRenderer(_ *Device, _, _ int, _ float32) (*Renderer, error) {
	return nil, ErrUnsupported
}

func (*Device) Close()                   {}
func (*Device) ValidationErrors() uint64 { return 0 }

func (*Renderer) Caps() gpu.Caps                         { return gpu.Caps{Backend: gpu.BackendVulkan} }
func (*Renderer) Ready(func()) bool                       { return true }
func (*Renderer) BufferAge() int                          { return 0 }
func (*Renderer) Render(_ *scene.FramePlan, _ gpu.Resources) (gpu.FrameStats, error) {
	return gpu.FrameStats{}, ErrUnsupported
}
func (*Renderer) Present() error                          { return ErrUnsupported }
func (*Renderer) Resize(_ int, _ int, _ float32) error    { return ErrUnsupported }
func (*Renderer) SetResidency(_ driver.ResidencyTier)     {}
func (*Renderer) Destroy()                                {}
func (*Renderer) ResetSession()                           {}
func (*Renderer) RenderOverlay(_ *scene.FramePlan, _ gpu.Resources) (gpu.FrameStats, error) {
	return gpu.FrameStats{}, ErrUnsupported
}
func (*Renderer) Readback(_ []byte) (int, int, int, bool) { return 0, 0, 0, false }
