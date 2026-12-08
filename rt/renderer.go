package rt

import (
	"fmt"

	"github.com/ekesti/etch/gfx/gpu"
	"github.com/ekesti/etch/internal/gpu/metal"
	"github.com/ekesti/etch/internal/gpu/software"
)

// NewOffscreenRenderer constructs an offscreen Lavender gpu.Renderer for tests
// and ui/offscreen without exposing internal/gpu/* types across tier boundaries.
func NewOffscreenRenderer(backend string, w, h int, scale float32) (gpu.Renderer, error) {
	switch backend {
	case "", "software", "sw":
		return software.NewRenderer(w, h, scale), nil
	case "metal", "gpu", "auto":
		r, err := metal.NewOffscreenRenderer(w, h, scale)
		if err == nil {
			return r, nil
		}
		if backend == "auto" {
			return software.NewRenderer(w, h, scale), nil
		}
		return nil, err
	default:
		return nil, fmt.Errorf("rt: unsupported offscreen backend %q", backend)
	}
}
