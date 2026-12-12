package ui

import (
	"github.com/ekesti/etch/gfx/geom"
	"github.com/ekesti/etch/gfx/gpu"
	"github.com/ekesti/etch/gfx/scene"
	"github.com/ekesti/etch/internal/rt"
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
			enc := cv.enc
			if enc == nil || rect.W <= 0 || rect.H <= 0 {
				return
			}
			tint := [4]float32{1, 1, 1, 1}
			if o.Tint != (Color{}) {
				tint = o.Tint.Premul()
			}
			pid := enc.AllocParam(scene.ParamEntry{Color: o.U1, Scalars: o.U2})
			var bindID uint16
			if o.Tex0.ID != 0 || o.Tex1.ID != 0 || o.Tex2.ID != 0 || o.Tex3.ID != 0 || o.BackdropBlur > 0 {
				var cbFlags uint32
				if o.BackdropBlur > 0 {
					cbFlags |= scene.CustomBindBackdrop
				}
				bindID = enc.AllocCustomBinding(scene.CustomTexBinding{
					Tex:          [4]uint16{o.Tex0.ID, o.Tex1.ID, o.Tex2.ID, o.Tex3.ID},
					MatID:        mat.ID,
					BackdropBlur: o.BackdropBlur,
					Flags:        cbFlags,
				})
			}
			radii := o.Radii
			if o.Radius > 0 {
				radii = [4]float32{o.Radius, o.Radius, o.Radius, o.Radius}
			}
			extra0, flags := rt.PackRadii4(radii)
			if o.FilterNearest {
				flags |= scene.FlagFilterNearest
			}
			enc.EmitItem(scene.KindCustom, pid, 0, scene.PackXFFlags(enc.CurrentTransform(), flags),
				[4]float32{float32(rect.X), float32(rect.Y), float32(rect.W), float32(rect.H)}, tint, o.U0,
				extra0,
				[4]float32{float32(rect.X), float32(rect.Y), float32(rect.X + rect.W), float32(rect.Y + rect.H)},
				scene.PackCustomRef(mat.ID, bindID))
		})
	}
	return h
}
