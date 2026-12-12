package ui

import (
	"github.com/ekesti/etch/gfx/geom"
	"github.com/ekesti/etch/gfx/gpu"
	"github.com/ekesti/etch/sys/input"
)

type ShaderOpts struct {
	Width, Height, Radius, BackdropBlur float32
	Radii                               [4]float32
	Tint                                Color
	U0, U1, U2                          [4]float32
	Tex0, Tex1, Tex2, Tex3              gpu.TextureHandle
	FilterNearest                       bool
	Alt                                 string
}

type LayerEffectOpts struct {
	Pad              float32
	Tint             Color
	U0, U1, U2       [4]float32
	Tex1, Tex2, Tex3 gpu.TextureHandle
	FilterNearest    bool
}

func Shader(c *Ctx, mat gpu.MaterialHandle, opts ...ShaderOpts) Handle {
	var o ShaderOpts
	if len(opts) > 0 {
		o = opts[0]
	}
	h := sizeBox(c, o.Width, o.Height)
	if o.Radius > 0 {
		h = h.Radius(o.Radius)
	} else if o.Radii != ([4]float32{}) {
		h = h.Corners(o.Radii[0], o.Radii[1], o.Radii[2], o.Radii[3])
	}
	if o.Alt != "" {
		h = h.Access(Access{Role: input.RoleImage, Label: o.Alt})
	}
	if h.id != 0 && c != nil && c.v != nil && mat.Valid() {
		h = h.Draw(func(cv *Canvas, rect geom.RectF) {
			cv.DrawShader(rect, mat, o)
		})
	}
	return h
}
