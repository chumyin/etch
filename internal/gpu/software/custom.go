package software

import (
	"github.com/ekesti/etch/gfx/gpu"
	"github.com/ekesti/etch/gfx/scene"
)

type customTexSampler struct {
	ready    bool
	desc     gpu.ExternalTextureDesc
	img      gpu.ImageEntry
	sb       sampleBox
	uvSB     sampleBox
	yStride  int
	uvStride int
	uvScaleX float32
	uvScaleY float32
	isNV12   bool
	nearest  bool
}

func makeCustomTexSampler(reg *gpu.TextureRegistry, texID uint16, nearest bool) customTexSampler {
	if reg == nil || texID == 0 {
		return customTexSampler{}
	}
	entry, ok := reg.Get(texID)
	desc := entry.Desc
	if !ok || !entry.HasCur || desc.Width <= 0 || desc.Height <= 0 || len(desc.CPUPixels) == 0 {
		return customTexSampler{}
	}
	sb, sbOK := makeSampleBox(desc.Width, desc.Height, 0, 0, float32(desc.Width), float32(desc.Height))
	if !sbOK {
		return customTexSampler{}
	}
	s := customTexSampler{
		ready:   true,
		desc:    desc,
		sb:      sb,
		nearest: nearest,
	}
	if desc.Format == gpu.TexFormatNV12 {
		yStride := desc.CPUStride
		if yStride <= 0 {
			yStride = desc.Width
		}
		if len(desc.CPUPixels) < (desc.Height-1)*yStride+desc.Width || len(desc.CPUChroma) == 0 {
			return customTexSampler{}
		}
		uvW := (desc.Width + 1) / 2
		uvH := (desc.Height + 1) / 2
		uvStride := desc.CPUChromaStride
		if uvStride <= 0 {
			uvStride = uvW * 2
		}
		if len(desc.CPUChroma) < (uvH-1)*uvStride+uvW*2 {
			return customTexSampler{}
		}
		s.isNV12 = true
		s.yStride = yStride
		s.uvStride = uvStride
		s.uvSB = sampleBox{minX: 0, minY: 0, maxX: uvW - 1, maxY: uvH - 1}
		s.uvScaleX = float32(uvW) / float32(desc.Width)
		s.uvScaleY = float32(uvH) / float32(desc.Height)
		return s
	}

	yStride := desc.CPUStride
	if yStride <= 0 {
		yStride = desc.Width * 4
	}
	if len(desc.CPUPixels) < (desc.Height-1)*yStride+desc.Width*4 {
		return customTexSampler{}
	}
	fmt := gpu.FormatRGBA8Premul
	if desc.Format == gpu.TexFormatBGRA8Premul {
		fmt = gpu.FormatBGRA8Premul
	}
	s.img = gpu.ImageEntry{
		Pix:    desc.CPUPixels,
		Width:  desc.Width,
		Height: desc.Height,
		Stride: yStride,
		Format: fmt,
	}
	return s
}

func (s *customTexSampler) sample(u, v float32) [4]float32 {
	if !s.ready {
		return [4]float32{}
	}
	su := clamp01(u) * float32(s.desc.Width)
	sv := clamp01(v) * float32(s.desc.Height)
	var r, g, b, a float32
	if s.isNV12 {
		r, g, b, a = sampleNV12(
			s.desc.CPUPixels, s.yStride,
			s.desc.CPUChroma, s.uvStride,
			s.sb, s.uvSB, su, sv, s.uvScaleX, s.uvScaleY,
			s.nearest, s.desc.ColorSpace, s.desc.Range,
		)
	} else if s.nearest {
		r, g, b, a = sampleImageNearest(s.img, s.sb, su, sv)
	} else {
		r, g, b, a = sampleImageBox(s.img, s.sb, su, sv)
	}
	return [4]float32{r, g, b, a}
}

func (r *Renderer) drawCustom(
	p *scene.Primitive,
	pl *preparedLayer,
	plan *scene.FramePlan,
	res gpu.Resources,
	scale float32,
) {
	if res.Materials == nil || p.AuxID == 0 {
		return
	}
	matEntry, ok := res.Materials.Get(p.AuxID)
	if !ok || matEntry.Desc.SoftwareFrag == nil {
		return
	}
	mat := matEntry.Desc

	ix := p.Bounds[0] * scale
	iy := p.Bounds[1] * scale
	iw := p.Bounds[2] * scale
	ih := p.Bounds[3] * scale
	if iw <= 0 || ih <= 0 {
		return
	}

	bounds := primitivePixelBounds(p, pl, scale, 0)
	if bounds.Empty() || bounds.Intersect(r.damageUnion).Empty() {
		return
	}

	var tex0ID, tex1ID uint16
	if p.Flags&scene.PrimFlagCustomBinding != 0 {
		bid := int(p.ExtraParamID)
		if bid > 0 && bid < len(plan.CustomBindings) {
			cb := plan.CustomBindings[bid]
			tex0ID = cb.Tex0
			tex1ID = cb.Tex1
		}
	} else {
		tex0ID = uint16(p.ExtraParamID)
	}
	nearest := p.Flags&scene.PrimFlagFilterNearest != 0
	s0 := makeCustomTexSampler(res.Textures, tex0ID, nearest)
	s1 := makeCustomTexSampler(res.Textures, tex1ID, nearest)

	tint := gpu.UnpackRGBA8(p.InlineColor)
	opacity := pl.layer.Opacity
	tintColor := [4]float32{tint[0] * opacity, tint[1] * opacity, tint[2] * opacity, tint[3] * opacity}

	var u1, u2 [4]float32
	if pid := int(p.ParamID); pid > 0 && pid < len(plan.Params) {
		pe := plan.Params[pid]
		u1 = pe.Color
		u2 = pe.Scalars
	}

	radii := scaleArr4(p.UVOrRadii, scale)
	hasRadius := radii[0] > 0 || radii[1] > 0 || radii[2] > 0 || radii[3] > 0
	hx := iw * 0.5
	hy := ih * 0.5
	cxLocal := ix + hx
	cyLocal := iy + hy
	inv := pl.inv
	invIW := 1.0 / iw
	invIH := 1.0 / ih
	ox := r.target.originX
	cornerStyle := cornerStyleFromPrimFlags(p.Flags)

	in := gpu.CustomFragInput{
		SizePx:     [2]float32{iw, ih},
		Color:      tintColor,
		U0:         p.Extra,
		U1:         u1,
		U2:         u2,
		SampleTex0: s0.sample,
		SampleTex1: s1.sample,
	}

	for _, dr := range r.dirtyRects {
		area := bounds.Intersect(dr).Intersect(pl.scissorRect)
		if area.Empty() {
			continue
		}
		for py := area.Min.Y; py < area.Max.Y; py++ {
			fpy := float32(py) + 0.5
			row := r.target.rowAt(py)
			lxBase := inv[2]*fpy + inv[4]
			lyBase := inv[3]*fpy + inv[5]
			for px := area.Min.X; px < area.Max.X; px++ {
				fpx := float32(px) + 0.5
				clipCov := evalPreparedLayerClip(pl, px, py, fpx, fpy)
				if clipCov <= 0 {
					continue
				}
				lx, ly, okU := pl.localPxFromRow(fpx, fpy, lxBase, lyBase)
				if !okU {
					continue
				}
				var edgeCov float32 = 1
				if hasRadius {
					dist, aa := pl.sdfBoxAA(lx, ly, fpx, fpy, cxLocal, cyLocal, hx, hy, radii, cornerStyle)
					edgeCov = clamp01(0.5 - dist/aa)
				} else if lx < ix || lx >= ix+iw || ly < iy || ly >= iy+ih {
					edgeCov = 0
				}
				if edgeCov <= 0 {
					continue
				}

				in.LocalPx = [2]float32{lx - ix, ly - iy}
				in.UV = [2]float32{in.LocalPx[0] * invIW, in.LocalPx[1] * invIH}
				col := mat.SoftwareFrag(in)

				m := edgeCov * clipCov
				sr := clamp01(col[0] * m)
				sg := clamp01(col[1] * m)
				sb := clamp01(col[2] * m)
				sa := clamp01(col[3] * m)

				dst := row[(px-ox)*4:]
				switch mat.BlendMode {
				case gpu.MaterialBlendOpaque:
					if m >= 1-1e-4 && clipCov >= 1-1e-4 {
						dst[0] = toUint8(sr)
						dst[1] = toUint8(sg)
						dst[2] = toUint8(sb)
						dst[3] = toUint8(sa)
					} else {
						invM := 1 - m
						dst[0] = toUint8(clamp01(float32(dst[0])*inv255*invM + sr))
						dst[1] = toUint8(clamp01(float32(dst[1])*inv255*invM + sg))
						dst[2] = toUint8(clamp01(float32(dst[2])*inv255*invM + sb))
						dst[3] = toUint8(clamp01(float32(dst[3])*inv255*invM + sa))
					}
				case gpu.MaterialBlendAdd:
					dst[0] = toUint8(clamp01(float32(dst[0])*inv255 + sr))
					dst[1] = toUint8(clamp01(float32(dst[1])*inv255 + sg))
					dst[2] = toUint8(clamp01(float32(dst[2])*inv255 + sb))
					dst[3] = toUint8(clamp01(float32(dst[3])*inv255 + sa))
				default:
					blendOverPremul(dst, sr, sg, sb, sa)
				}
			}
		}
	}
}
