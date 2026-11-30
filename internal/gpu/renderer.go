package gpu

import (
	"github.com/ekesti/etch/internal/atlas"
	"github.com/ekesti/etch/internal/platform"
	"github.com/ekesti/etch/internal/scene"
)

// Resources bundles the GPU-consumed external texture/atlas backing sources for
// a compiled scene.FramePlan.
type Resources struct {
	MaskAtlas  *atlas.PagedAtlas
	ShapeAtlas *atlas.PagedAtlas
	ColorAtlas *atlas.PagedAtlas
	A8Masks    *atlas.PagedAtlas // falls back to ShapeAtlas when nil
	Images     *ImageCache
}

// AtlasFor returns the PagedAtlas backing kind, falling back to ShapeAtlas for
// ClipA8Mask slots when A8Masks is unset.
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

// ClipMaskAtlas returns the atlas storing complex A8 clip masks.
func (r Resources) ClipMaskAtlas() *atlas.PagedAtlas {
	if r.A8Masks != nil {
		return r.A8Masks
	}
	return r.ShapeAtlas
}

// Presenter presents a finished rendered frame onto a platform.RenderHost.
type Presenter interface {
	Present(host platform.RenderHost) error
}

// ReadbackRenderer is an optional interface for backends supporting CPU pixel
// readback (primarily software reference rendering and headless GPU parity tests).
// Pixels are returned in premultiplied RGBA8 order when possible; ReadbackBGRA
// reports premultiplied BGRA8 when preferred.
type ReadbackRenderer interface {
	Readback(dst []byte) (stride, width, height int, ok bool)
}

// Renderer executes compiled scene.FramePlan command streams on CPU or GPU.
type Renderer interface {
	Presenter
	Caps() Caps
	BeginFrame(plan *scene.FramePlan, res Resources) error
	Render(plan *scene.FramePlan, res Resources) (FrameStats, error)
	Resize(width, height int, scale float32)
	SetResidency(tier platform.ResidencyTier)
	Destroy()
}
