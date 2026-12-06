package paint

import (
	"github.com/ekesti/etch/gfx/geom"
	"github.com/ekesti/etch/gfx/gpu"
)

// Drawable renders arbitrary vector, text, gradient, image, external texture,
// or custom material commands onto a Painter within bounds.
type Drawable interface {
	Draw(p *Painter, bounds geom.RectF)
}

// DrawableFunc adapts an ordinary function into a Drawable.
type DrawableFunc func(p *Painter, bounds geom.RectF)

// Draw invokes fn(p, bounds) when fn is non-nil.
func (fn DrawableFunc) Draw(p *Painter, bounds geom.RectF) {
	if fn != nil {
		fn(p, bounds)
	}
}

// CustomMaterialParams configures one portable custom shader draw call.
type CustomMaterialParams struct {
	Material      gpu.MaterialHandle
	Radii         [4]float32
	Tint          Color // zero value defaults to White
	U0            [4]float32
	U1            [4]float32
	U2            [4]float32
	Tex0          gpu.TextureHandle
	Tex1          gpu.TextureHandle
	Tex2          gpu.TextureHandle
	Tex3          gpu.TextureHandle
	BackdropBlur  float32
	FilterNearest bool
}

// CustomMaterialSink is an optional Sink extension implemented by sinks that
// support portable MaterialHandle custom shader passes (PrimCustom / ShaderCustom).
type CustomMaterialSink interface {
	CustomMaterial(st *DrawState, r geom.RectF, params CustomMaterialParams)
}

// DrawDrawable safely invokes d.Draw(p, bounds) guarded by Save/Restore so
// unbalanced transforms, clips, or opacity pushes inside d cannot leak out.
func (p *Painter) DrawDrawable(d Drawable, bounds geom.RectF) {
	if !p.canEmit() || d == nil {
		return
	}
	mark := p.Save()
	d.Draw(p, bounds)
	p.Restore(mark)
}

// CustomMaterial emits a custom shader quad covering r with optional rounded
// corners, up to 3 vec4 uniforms (U0, U1, U2), up to 4 textures (Tex0..Tex3),
// and optional backdrop blur radius when the material sets ReadsBackdrop.
func (p *Painter) CustomMaterial(r geom.RectF, params CustomMaterialParams) {
	if !p.canEmit() || r.W <= 0 || r.H <= 0 || !params.Material.Valid() {
		return
	}
	if params.Tint == (Color{}) {
		params.Tint = White
	}
	if params.Tint.A <= 0 {
		return
	}
	if ms, ok := p.sink.(CustomMaterialSink); ok {
		ms.CustomMaterial(&p.cur, r, params)
	}
}
