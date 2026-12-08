//go:build !darwin

package metal

import (
	"errors"

	"github.com/ekesti/etch/internal/os/driver"
)

// ErrUnsupported is returned by the Metal backend on non-Darwin platforms.
var ErrUnsupported = errors.New("metal: backend requires darwin")

// Device is a placeholder Metal device type on non-Darwin targets.
type Device struct{}

// Renderer is a placeholder Metal renderer type on non-Darwin targets.
type Renderer struct{}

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
