package software

import (
	"image"
	"math"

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

func makeCustomRGBASampler(pix []byte, width, height, stride int, nearest bool) customTexSampler {
	if width <= 0 || height <= 0 || stride < width*4 || len(pix) < (height-1)*stride+width*4 {
		return customTexSampler{}
	}
	sb, ok := makeSampleBox(width, height, 0, 0, float32(width), float32(height))
	if !ok {
		return customTexSampler{}
	}
	return customTexSampler{
		ready:   true,
		desc:    gpu.ExternalTextureDesc{Width: width, Height: height, Format: gpu.TexFormatRGBA8Premul},
		sb:      sb,
		nearest: nearest,
		img: gpu.ImageEntry{
			Pix:    pix,
			Width:  width,
			Height: height,
			Stride: stride,
			Format: gpu.FormatRGBA8Premul,
		},
	}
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

func blendCustomPixel(dst []byte, col [4]float32, m float32, blendMode gpu.MaterialBlendMode, opaqueEdge bool) {
	sr := clamp01(col[0] * m)
	sg := clamp01(col[1] * m)
	sb := clamp01(col[2] * m)
	sa := clamp01(col[3] * m)

	switch blendMode {
	case gpu.MaterialBlendOpaque:
		if opaqueEdge && m >= 1-1e-4 {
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

func (r *Renderer) captureBackdropCustom(
	rawBoxPx image.Rectangle,
	pl *preparedLayer,
	scale, blurRadiusDIP float32,
	nearest bool,
) customTexSampler {
	targetRect := r.target.rect()
	if rawBoxPx.Empty() || rawBoxPx.Intersect(targetRect).Empty() {
		return customTexSampler{}
	}
	bw, bh := rawBoxPx.Dx(), rawBoxPx.Dy()
	if bw <= 0 || bh <= 0 {
		return customTexSampler{}
	}
	bStride := bw * 4
	bNeed := bStride * bh
	if cap(r.customBackdropBuf) < bNeed {
		r.customBackdropBuf = make([]byte, bNeed)
	} else {
		r.customBackdropBuf = r.customBackdropBuf[:bNeed]
	}

	rScale := float32(1)
	if !pl.is3D {
		_, _, rScale = gpu.TransformScale(pl.layer.Transform)
	}
	blurPx := max(blurRadiusDIP*rScale*scale, 0)
	levels := kawaseLevels(blurPx)
	if levels <= 0 {
		copyTargetRectClampedRGBA(r.customBackdropBuf, &r.target, bStride, rawBoxPx)
		return makeCustomRGBASampler(r.customBackdropBuf, bw, bh, bStride, nearest)
	}

	pad := int(math.Ceil(float64(blurPx*2))) + 8
	paddedROI := rawBoxPx.Inset(-pad).Intersect(targetRect)
	if paddedROI.Empty() {
		copyTargetRectClampedRGBA(r.customBackdropBuf, &r.target, bStride, rawBoxPx)
		return makeCustomRGBASampler(r.customBackdropBuf, bw, bh, bStride, nearest)
	}
	pw, ph := paddedROI.Dx(), paddedROI.Dy()
	pStride := pw * 4
	pNeed := pStride * ph
	if cap(r.blurSrc) < pNeed {
		r.blurSrc = make([]byte, pNeed)
	} else {
		r.blurSrc = r.blurSrc[:pNeed]
	}
	copyTargetRectClampedRGBA(r.blurSrc, &r.target, pStride, paddedROI)
	r.runDualKawaseDownUp(r.blurSrc, pw, ph, pStride, levels, true)

	padRT := renderTarget{
		buf:     r.blurSrc,
		width:   pw,
		height:  ph,
		stride:  pStride,
		originX: paddedROI.Min.X,
		originY: paddedROI.Min.Y,
	}
	copyTargetRectClampedRGBA(r.customBackdropBuf, &padRT, bStride, rawBoxPx)
	return makeCustomRGBASampler(r.customBackdropBuf, bw, bh, bStride, nearest)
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

	var texIDs [gpu.MaxCustomTextures]uint16
	var backdropBlur float32
	if p.Flags&scene.PrimFlagCustomBinding != 0 {
		bid := int(p.ExtraParamID)
		if bid > 0 && bid < len(plan.CustomBindings) {
			cb := plan.CustomBindings[bid]
			texIDs = cb.Tex
			backdropBlur = cb.BackdropBlur
		}
	} else {
		texIDs[0] = uint16(p.ExtraParamID)
	}
	nearest := p.Flags&scene.PrimFlagFilterNearest != 0
	var s0, s1, s2, s3 customTexSampler
	if mat.ReadsBackdrop {
		s0 = r.captureBackdropCustom(bounds, pl, scale, backdropBlur, nearest)
	} else {
		s0 = makeCustomTexSampler(res.Textures, texIDs[0], nearest)
	}
	s1 = makeCustomTexSampler(res.Textures, texIDs[1], nearest)
	s2 = makeCustomTexSampler(res.Textures, texIDs[2], nearest)
	s3 = makeCustomTexSampler(res.Textures, texIDs[3], nearest)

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
		SampleTex2: s2.sample,
		SampleTex3: s3.sample,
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

				blendCustomPixel(row[(px-ox)*4:], col, edgeCov*clipCov, mat.BlendMode, clipCov >= 1-1e-4)
			}
		}
	}
}

func (r *Renderer) compositeCustomPassOp(
	op *scene.PassOp,
	srcRT *renderTarget,
	res gpu.Resources,
	stats *gpu.FrameStats,
) {
	if res.Materials == nil || op.EffectMaterial == 0 || srcRT == nil {
		return
	}
	matEntry, ok := res.Materials.Get(op.EffectMaterial)
	if !ok || matEntry.Desc.SoftwareFrag == nil {
		return
	}
	mat := matEntry.Desc

	bounds := op.BoundsPx.Intersect(srcRT.rect()).Intersect(r.target.rect())
	if bounds.Empty() {
		return
	}
	pw := op.BoundsPx.Dx()
	ph := op.BoundsPx.Dy()
	if pw <= 0 || ph <= 0 {
		return
	}

	nearest := op.EffectFilterNearest
	s0 := makeCustomRGBASampler(srcRT.buf, srcRT.width, srcRT.height, srcRT.stride, nearest)
	s1 := makeCustomTexSampler(res.Textures, op.EffectTex[0], nearest)
	s2 := makeCustomTexSampler(res.Textures, op.EffectTex[1], nearest)
	s3 := makeCustomTexSampler(res.Textures, op.EffectTex[2], nearest)

	rgba := op.EffectTint
	if rgba == 0 {
		rgba = scene.PackRGBA8(255, 255, 255, 255)
	}
	tint := gpu.UnpackRGBA8(rgba)
	opacity := clamp01(op.Opacity)
	tintColor := [4]float32{tint[0] * opacity, tint[1] * opacity, tint[2] * opacity, tint[3] * opacity}

	in := gpu.CustomFragInput{
		SizePx:     [2]float32{float32(pw), float32(ph)},
		Color:      tintColor,
		U0:         op.EffectU0,
		U1:         op.EffectU1,
		U2:         op.EffectU2,
		SampleTex0: s0.sample,
		SampleTex1: s1.sample,
		SampleTex2: s2.sample,
		SampleTex3: s3.sample,
	}

	invW := 1.0 / float32(pw)
	invH := 1.0 / float32(ph)
	oxDst := r.target.originX
	bx0 := float32(op.BoundsPx.Min.X)
	by0 := float32(op.BoundsPx.Min.Y)

	for _, dr := range r.dirtyRects {
		area := bounds.Intersect(dr)
		if area.Empty() {
			continue
		}
		for py := area.Min.Y; py < area.Max.Y; py++ {
			dstRow := r.target.rowAt(py)
			ly := float32(py) + 0.5 - by0
			v := ly * invH
			for px := area.Min.X; px < area.Max.X; px++ {
				lx := float32(px) + 0.5 - bx0
				in.LocalPx = [2]float32{lx, ly}
				in.UV = [2]float32{lx * invW, v}
				col := mat.SoftwareFrag(in)
				blendCustomPixel(dstRow[(px-oxDst)*4:], col, 1, mat.BlendMode, true)
			}
		}
		stats.CustomDraws++
	}
}
