//go:build !darwin

package metal

import (
	"errors"

	"github.com/ekesti/etch/gfx/gpu"
	"github.com/ekesti/etch/gfx/scene"
	"github.com/ekesti/etch/internal/os/driver"
)

// ErrUnsupported is returned by the Metal backend on non-Darwin platforms.
var ErrUnsupported = errors.New("metal: backend requires darwin")

// Device is a placeholder Metal device type on non-Darwin targets.
type Device struct{}

// Renderer is a placeholder Metal renderer type on non-Darwin targets.
type Renderer struct{}

// PrewarmSharedDevice is a no-op on non-Darwin platforms.
func PrewarmSharedDevice() {}

// SharedDevice returns ErrUnsupported on non-Darwin platforms.
func SharedDevice() (*Device, error) { return nil, ErrUnsupported }

// NewDevice returns ErrUnsupported on non-Darwin platforms.
func NewDevice() (*Device, error) { return nil, ErrUnsupported }

// NewRenderer returns ErrUnsupported on non-Darwin platforms.
func NewRenderer(_ *Device, _ driver.RenderHost) (*Renderer, error) { return nil, ErrUnsupported }

// NewOffscreenRenderer returns ErrUnsupported on non-Darwin platforms.
func NewOffscreenRenderer(_ *Device, _, _ int, _ float32) (*Renderer, error) {
	return nil, ErrUnsupported
}

func (*Device) Close() {}

