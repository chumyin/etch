package gpu

import (
	"errors"
	"sync"

	"github.com/ekesti/etch/gfx/atlas"
	"github.com/ekesti/etch/gfx/geom"
	"github.com/ekesti/etch/gfx/scene"
)

var (
	// ErrDeviceLost indicates the underlying GPU device or surface context was
	// reset and must be recreated before rendering further frames.
	ErrDeviceLost = errors.New("gpu: device lost")
	// ErrFrameSkipped indicates a transient swapchain condition (zero-sized
	// viewport, minimized drawable, or timeout) where no frame was presented.
	ErrFrameSkipped = errors.New("gpu: frame skipped")
)

// Resources bundles the GPU-consumed external texture/atlas backing sources for
// a compiled scene.FramePlan.
type Resources struct {
	MaskAtlas   *atlas.PagedAtlas
	ShapeAtlas  *atlas.PagedAtlas
	ColorAtlas  *atlas.PagedAtlas
	Images      *ImageCache
	AtlasLocker sync.Locker
}

// AtlasFor returns the PagedAtlas backing kind.
func (r Resources) AtlasFor(kind scene.AtlasKind) *atlas.PagedAtlas {
	switch kind {
	case scene.AtlasMask:
		return r.MaskAtlas
	case scene.AtlasShape:
		return r.ShapeAtlas
	case scene.AtlasColor:
		return r.ColorAtlas
	default:
		return nil
	}
}

// ReadbackRenderer is an optional interface for backends supporting CPU pixel
// readback (primarily software reference rendering and headless GPU parity tests).
// Pixels are returned in premultiplied RGBA8 order when possible; ReadbackBGRA
// reports premultiplied BGRA8 when preferred.
type ReadbackRenderer interface {
	Readback(dst []byte) (stride, width, height int, ok bool)
}

// FrameWaiter is an optional interface implemented by GPU renderers whose
// swapchain acquire can report readiness without blocking the main thread.
type FrameWaiter interface {
	Ready(wake func()) bool
}

// Renderer executes compiled scene.FramePlan command streams on CPU or GPU.
type Renderer interface {
	Caps() Caps
	BufferAge() int
	Render(plan *scene.FramePlan, res Resources) (FrameStats, error)
	Present() error
	Resize(width, height int, scale float32) error
	SetResidency(tier geom.ResidencyTier)
	Destroy()
}
