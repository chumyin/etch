//go:build !darwin

package metal

import (
	"errors"

	"github.com/ekesti/etch/internal/gfx/gpu"
	"github.com/ekesti/etch/internal/gfx/scene"
	"github.com/ekesti/etch/internal/os/driver"
)

// ErrUnsupported is returned by the Metal backend on non-Darwin platforms.
var ErrUnsupported = errors.New("metal: backend requires darwin")

// Device is a placeholder Metal device type on non-Darwin targets.
type Device struct{}

// Renderer is a placeholder Metal renderer type on non-Darwin targets.
type Renderer struct{}

var _ gpu.Renderer = (*Renderer)(nil)

func (*Renderer) Caps() gpu.Caps                   { return gpu.Caps{} }
func (*Renderer) Resize(_, _ int, _ float32) error { return ErrUnsupported }
func (*Renderer) BufferAge() uint32                { return 0 }
func (*Renderer) Present() error                   { return ErrUnsupported }
func (*Renderer) SetResidency(_ gpu.ResidencyTier) {}
func (*Renderer) Destroy()                         {}
func (*Renderer) Render(_ *scene.GPUScene, _ *gpu.RDGPlan, _ gpu.Resources) (gpu.FrameStats, error) {
	return gpu.FrameStats{}, ErrUnsupported
}

func PrewarmSharedDevice()                                          {}
func SharedDevice() (*Device, error)                                { return nil, ErrUnsupported }
func NewDevice() (*Device, error)                                   { return nil, ErrUnsupported }
func NewHostRenderer(_ driver.RenderHost) (*Renderer, error)        { return nil, ErrUnsupported }
func NewRenderer(_ *Device, _ driver.RenderHost) (*Renderer, error) { return nil, ErrUnsupported }
func NewOffscreenRenderer(_, _ int, _ float32) (*Renderer, error)   { return nil, ErrUnsupported }
func NewIOSurfaceOffscreenRenderer(_ *Device, _, _ int, _ float32) (*Renderer, error) {
	return nil, ErrUnsupported
}
func (*Device) Close()                     {}
func (*Device) MTLDevice() uintptr         { return 0 }
func (*Device) MTLCommandQueue() uintptr   { return 0 }
func CreateBGRAIOSurface(_, _ int) uintptr { return 0 }
func CreateRGBAIOSurface(_, _ int) uintptr { return 0 }
func ReleaseIOSurface(_ uintptr)           {}
func IOSurfaceInUse(_ uintptr) bool        { return false }
