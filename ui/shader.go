package ui

import (
	"ekesti.dev/etch/gfx/geom"
	"ekesti.dev/etch/gfx/gpu"
	"ekesti.dev/etch/internal/rt"
	"ekesti.dev/etch/sys/input"
)

type ShaderOpts struct {
	Width, Height, Radius, BackdropBlur float32
	Radii                               [4]float32
	Tint                                Color
	Uniforms                            [3][4]float32
	UniformChannels                     [3][4]Channel
	Tex0, Tex1, Tex2, Tex3              gpu.TextureHandle
	FilterNearest                       bool
	Alt                                 string
}

func Shader(c *Ctx, shader gpu.ShaderSource, opts ...ShaderOpts) Node {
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
	if h.id != 0 && c != nil && c.v != nil && shader != nil && shader.Valid() {
		mat := c.v.resolveShaderSource(shader)
		if mat.Valid() {
			var resolved [12]rt.ChannelID
			for r := range 3 {
				for k := range 4 {
					ch := o.UniformChannels[r][k]
					if ch != (Channel{}) {
						if id, _, ok := c.v.resolveLiveChannel(ch, c); ok {
							resolved[r*4+k] = id
						}
					}
				}
			}
			h = h.Draw(func(cv *Canvas, rect geom.RectF) {
				cv.drawShaderResolved(rect, mat, o, resolved)
			})
		}
	}
	return h
}
