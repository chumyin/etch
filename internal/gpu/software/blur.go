package software

import (
	"image"
	"math"

	"github.com/ekesti/etch/gfx/gpu"
	"github.com/ekesti/etch/gfx/scene"
)

func kawaseLevels(radiusPx float32) int {
	if radiusPx <= 0 {
		return 0
	}
	levels := 1
	if radiusPx > 3 {
		levels = 2
	}
	if radiusPx > 10 {
		levels = 3
	}
	return levels
}

func (r *Renderer) drawBackdropBlur(p *scene.Primitive, pl *preparedLayer, params []scene.ParamEntry, scale float32) {
	bounds := primitivePixelBounds(p, pl, scale, 1)
	if bounds.Empty() || bounds.Intersect(r.damageUnion).Empty() {
		return
	}

	targetRect := r.target.rect()
	var activeArea image.Rectangle
	for _, dr := range r.dirtyRects {
		inter := bounds.Intersect(dr).Intersect(targetRect)
		if !inter.Empty() {
			if activeArea.Empty() {
				activeArea = inter
			} else {
				activeArea = activeArea.Union(inter)
			}
		}
	}
	if activeArea.Empty() {
		return
	}

	rScale := float32(1)
	if !pl.is3D {
		_, _, rScale = gpu.TransformScale(pl.layer.Transform)
	}
	isSquircle := p.Flags&scene.PrimFlagSquircle != 0
	isProgressive := p.Flags&scene.PrimFlagProgressiveBlur != 0

	radiusPx := max(p.Extra[0]*rScale*scale, 0)
	levels := kawaseLevels(radiusPx)
	if isProgressive {
		levels = gpu.ProgressiveLevels(radiusPx, targetRect.Dx(), targetRect.Dy())
	}
	pad := int(math.Ceil(float64(radiusPx*2))) + 8
	blurRegion := activeArea.Inset(-pad).Intersect(targetRect)
	if blurRegion.Empty() {
		return
	}
	if align := 1 << max(levels, 1); align > 1 {
		blurRegion.Min.X = floorAlign(blurRegion.Min.X, align)
		blurRegion.Min.Y = floorAlign(blurRegion.Min.Y, align)
		blurRegion.Max.X = ceilAlign(blurRegion.Max.X, align)
		blurRegion.Max.Y = ceilAlign(blurRegion.Max.Y, align)
	}
	if isProgressive {
		levels = gpu.ProgressiveLevels(radiusPx, blurRegion.Dx(), blurRegion.Dy())
	}

	bw, bh := blurRegion.Dx(), blurRegion.Dy()
	localStride := bw * 4
	need := localStride * bh
	if cap(r.blurSrc) < need {
		r.blurSrc = make([]byte, need)
	} else {
		r.blurSrc = r.blurSrc[:need]
	}
	copyTargetRectClampedRGBA(r.blurSrc, &r.target, localStride, blurRegion)

	blurBuf := r.blurSrc
	blurW, blurH, blurStride := bw, bh, localStride
	var progW, progH, progS [gpu.MaxProgressiveLevels]int
	if isProgressive {
		if levels > 0 {
			progW, progH, progS = r.buildProgressiveMips(r.blurSrc, bw, bh, localStride, levels)
		}
	} else if levels > 0 {
		mip0, m0w, m0h, m0s := r.runDualKawaseDownUp(r.blurSrc, bw, bh, localStride, levels, false)
		blurBuf, blurW, blurH, blurStride = mip0, m0w, m0h, m0s
	}

	tint := gpu.ResolvePrimitiveColor(*p, params)
	hasTint := (p.ParamID != 0 || p.Flags&scene.PrimFlagInlineColor != 0) && tint[3] > 0

	if !isSquircle && !isProgressive && pl.axisAligned && pl.clipTier <= scene.ClipScissor && !pl.hasClipChain && pl.layer.Opacity >= 1 {
		r.drawBackdropBlurAxisAligned(p, pl, blurRegion, blurBuf, blurW, blurH, blurStride, tint, hasTint, scale)
		return
	}

	bxPx := p.Bounds[0] * scale
	byPx := p.Bounds[1] * scale
	bwPx := p.Bounds[2] * scale
	bhPx := p.Bounds[3] * scale
	hx := bwPx * 0.5
	hy := bhPx * 0.5
	cxLocal := bxPx + hx
	cyLocal := byPx + hy
	radii := scaleArr4(p.UVOrRadii, scale)
	opacity := pl.layer.Opacity
	ox := r.target.originX
	invBW := 1.0 / float32(bw)
	invBH := 1.0 / float32(bh)

	for _, dr := range r.dirtyRects {
		area := bounds.Intersect(dr).Intersect(targetRect)
		if area.Empty() {
			continue
		}
		for py := area.Min.Y; py < area.Max.Y; py++ {
			fpy := float32(py) + 0.5
			row := r.target.rowAt(py)
			v := (float32(py-blurRegion.Min.Y) + 0.5) * invBH
			for px := area.Min.X; px < area.Max.X; px++ {
				fpx := float32(px) + 0.5
				clipCov := evalPreparedLayerClip(pl, px, py, fpx, fpy) * opacity
				if clipCov <= 0 {
					continue
				}
				lx, ly, okU := pl.unprojectPx(fpx, fpy)
				if !okU {
					continue
				}
				dist, aa := pl.sdfBoxAA(lx, ly, fpx, fpy, cxLocal, cyLocal, hx, hy, radii, isSquircle)
				cov := clamp01(0.5 - dist/aa)
				if cov <= 0 {
					continue
				}
				u := (float32(px-blurRegion.Min.X) + 0.5) * invBW
				var br, bg, bb, ba float32
				if isProgressive {
					if levels > 0 {
						t := evalProgressiveWeight(lx, ly, bxPx, byPx, bwPx, bhPx, p.Extra[1], p.Extra[2], p.Extra[3])
						lod := gpu.EvalProgressiveLOD(radiusPx*t, levels)
						lo := int(lod)
						hi := min(lo+1, levels)
						frac := lod - float32(lo)
						br, bg, bb, ba = sampleProgressiveMip(r.blurSrc, bw, bh, localStride, &r.blurMips, &progW, &progH, &progS, lo, u, v)
						if frac > 0 && hi != lo {
							r2, g2, b2, a2 := sampleProgressiveMip(r.blurSrc, bw, bh, localStride, &r.blurMips, &progW, &progH, &progS, hi, u, v)
							br += (r2 - br) * frac
							bg += (g2 - bg) * frac
							bb += (b2 - bb) * frac
							ba += (a2 - ba) * frac
						}
					} else {
						br, bg, bb, ba = sampleBilinearClamp(r.blurSrc, bw, bh, localStride, u, v)
					}
				} else {
					br, bg, bb, ba = sampleBilinearClamp(blurBuf, blurW, blurH, blurStride, u, v)
				}
				compositeBlurSample(row[(px-ox)*4:], br, bg, bb, ba, tint, hasTint, cov*clipCov, px, py)
			}
		}
	}
}

func sampleProgressiveMip(
	mip0 []byte, w0, h0, s0 int,
	mips *[gpu.MaxProgressiveLevels][]byte,
	mw, mh, ms *[gpu.MaxProgressiveLevels]int,
	lvl int,
	u, v float32,
) (r, g, b, a float32) {
	if lvl <= 0 {
		return sampleBilinearClamp(mip0, w0, h0, s0, u, v)
	}
	idx := min(lvl-1, gpu.MaxProgressiveLevels-1)
	return sampleBilinearClamp(mips[idx], mw[idx], mh[idx], ms[idx], u, v)
}

func (r *Renderer) drawBackdropBlurAxisAligned(
	p *scene.Primitive,
	pl *preparedLayer,
	blurRegion image.Rectangle,
	blurBuf []byte,
	blurW, blurH, blurStride int,
	tint gpu.ColorF,
	hasTint bool,
	scale float32,
) {
	wx0 := (p.Bounds[0] + pl.layer.Transform[4]) * scale
	wy0 := (p.Bounds[1] + pl.layer.Transform[5]) * scale
	wx1 := wx0 + p.Bounds[2]*scale
	wy1 := wy0 + p.Bounds[3]*scale
	bounds := image.Rect(
		int(math.Floor(float64(wx0))),
		int(math.Floor(float64(wy0))),
		int(math.Ceil(float64(wx1))),
		int(math.Ceil(float64(wy1))),
	).Intersect(pl.scissorRect).Intersect(r.target.rect())
	if bounds.Empty() {
		return
	}

	hx := p.Bounds[2] * 0.5 * scale
	hy := p.Bounds[3] * 0.5 * scale
	cxWorld := wx0 + hx
	cyWorld := wy0 + hy
	radii := scaleArr4(p.UVOrRadii, scale)
	leftR, rightR, topR, botR := clampedCornerBands(hx, hy, radii)

	intY0 := int(math.Ceil(float64(wy0)))
	intY1 := int(math.Floor(float64(wy1)))
	ox := r.target.originX
	invBW := 1.0 / float32(blurRegion.Dx())
	invBH := 1.0 / float32(blurRegion.Dy())

	for _, dr := range r.dirtyRects {
		area := bounds.Intersect(dr)
		if area.Empty() {
			continue
		}
		spanMinY := max(area.Min.Y, intY0)
		spanMaxY := min(area.Max.Y, intY1)
		for py := area.Min.Y; py < area.Max.Y; py++ {
			fpy := float32(py) + 0.5
			row := r.target.rowAt(py)
			v := (float32(py-blurRegion.Min.Y) + 0.5) * invBH

			innerX0, innerX1 := area.Max.X, area.Min.X
			if py >= spanMinY && py < spanMaxY {
				var xMin, xMax float32
				if fpy >= wy0+topR && fpy <= wy1-botR {
					xMin, xMax = wx0, wx1
				} else {
					xMin, xMax = wx0+leftR, wx1-rightR
				}
				ix0 := max(area.Min.X, int(math.Ceil(float64(xMin))))
				ix1 := min(area.Max.X, int(math.Floor(float64(xMax))))
				if ix0 < ix1 {
					innerX0, innerX1 = ix0, ix1
					fy := v*float32(blurH) - 0.5
					y0 := fastFloor32(fy)
					ty := fy - float32(y0)
					y0c := min(max(y0, 0), blurH-1)
					y1c := min(max(y0+1, 0), blurH-1)
					bRow0 := blurBuf[y0c*blurStride : y0c*blurStride+blurW*4]
					bRow1 := blurBuf[y1c*blurStride : y1c*blurStride+blurW*4]
					oneMinusTy := (1 - ty) * inv255
					tyInv255 := ty * inv255
					uScale := invBW * float32(blurW)
					uBase := (float32(ix0-blurRegion.Min.X)+0.5)*uScale - 0.5
					invTA := 1.0 - tint[3]
					for px := ix0; px < ix1; px++ {
						fx := uBase + float32(px-ix0)*uScale
						x0 := fastFloor32(fx)
						tx := fx - float32(x0)
						x0c := min(max(x0, 0), blurW-1) * 4
						x1c := min(max(x0+1, 0), blurW-1) * 4
						w00 := (1 - tx) * oneMinusTy
						w10 := tx * oneMinusTy
						w01 := (1 - tx) * tyInv255
						w11 := tx * tyInv255
						br := float32(bRow0[x0c+0])*w00 + float32(bRow0[x1c+0])*w10 + float32(bRow1[x0c+0])*w01 + float32(bRow1[x1c+0])*w11
						bg := float32(bRow0[x0c+1])*w00 + float32(bRow0[x1c+1])*w10 + float32(bRow1[x0c+1])*w01 + float32(bRow1[x1c+1])*w11
						bb := float32(bRow0[x0c+2])*w00 + float32(bRow0[x1c+2])*w10 + float32(bRow1[x0c+2])*w01 + float32(bRow1[x1c+2])*w11
						ba := float32(bRow0[x0c+3])*w00 + float32(bRow0[x1c+3])*w10 + float32(bRow1[x0c+3])*w01 + float32(bRow1[x1c+3])*w11
						if hasTint {
							br = tint[0] + br*invTA
							bg = tint[1] + bg*invTA
							bb = tint[2] + bb*invTA
							ba = tint[3] + ba*invTA
						}
						d := ignDither(px, py)
						br = min(max(br+d, 0), ba)
						bg = min(max(bg+d, 0), ba)
						bb = min(max(bb+d, 0), ba)
						dst := row[(px-ox)*4:]
						dst[0] = toUint8(br)
						dst[1] = toUint8(bg)
						dst[2] = toUint8(bb)
						dst[3] = toUint8(ba)
					}
				}
			}

			if innerX0 >= innerX1 {
				drawBackdropBlurEdgesRange(row, ox, blurBuf, blurW, blurH, blurStride, blurRegion.Min.X, invBW, v, area.Min.X, area.Max.X, py, fpy, cxWorld, cyWorld, hx, hy, radii, tint, hasTint)
			} else {
				if area.Min.X < innerX0 {
					drawBackdropBlurEdgesRange(row, ox, blurBuf, blurW, blurH, blurStride, blurRegion.Min.X, invBW, v, area.Min.X, innerX0, py, fpy, cxWorld, cyWorld, hx, hy, radii, tint, hasTint)
				}
				if innerX1 < area.Max.X {
					drawBackdropBlurEdgesRange(row, ox, blurBuf, blurW, blurH, blurStride, blurRegion.Min.X, invBW, v, innerX1, area.Max.X, py, fpy, cxWorld, cyWorld, hx, hy, radii, tint, hasTint)
				}
			}
		}
	}
}

func (r *Renderer) blurRenderTargetKawase(rt *renderTarget, radiusPx float32) {
	levels := kawaseLevels(radiusPx)
	if levels == 0 || rt.width <= 0 || rt.height <= 0 {
		return
	}
	r.runDualKawaseDownUp(rt.buf, rt.width, rt.height, rt.stride, levels, true)
}

func (r *Renderer) buildProgressiveMips(src []byte, w, h, stride, levels int) (mipW, mipH, mipS [gpu.MaxProgressiveLevels]int) {
	curSrc := src
	curW, curH, curS := w, h, stride
	for lvl := 0; lvl < levels && lvl < gpu.MaxProgressiveLevels; lvl++ {
		shift := uint(lvl + 1)
		dw := max(w>>shift, 1)
		dh := max(h>>shift, 1)
		ds := dw * 4
		need := ds * dh
		if cap(r.blurProgTmp) < need {
			r.blurProgTmp = make([]byte, need)
		} else {
			r.blurProgTmp = r.blurProgTmp[:need]
		}
		if cap(r.blurMips[lvl]) < need {
			r.blurMips[lvl] = make([]byte, need)
		} else {
			r.blurMips[lvl] = r.blurMips[lvl][:need]
		}
		kawaseDownsample(r.blurProgTmp, curSrc, dw, dh, ds, curW, curH, curS)
		dst := r.blurMips[lvl]
		kawaseUpsampleScaled(dst, r.blurProgTmp, dw, dh, ds, dw, dh, ds, 0.9)
		mipW[lvl], mipH[lvl], mipS[lvl] = dw, dh, ds
		curSrc, curW, curH, curS = dst, dw, dh, ds
	}
	return mipW, mipH, mipS
}

func (r *Renderer) buildKawaseDownMips(src []byte, w, h, stride, levels int) (mipW, mipH, mipS [gpu.MaxProgressiveLevels]int) {
	curSrc := src
	curW, curH, curS := w, h, stride
	for lvl := 0; lvl < levels && lvl < gpu.MaxProgressiveLevels; lvl++ {
		shift := uint(lvl + 1)
		dw := max(w>>shift, 1)
		dh := max(h>>shift, 1)
		ds := dw * 4
		need := ds * dh
		if cap(r.blurMips[lvl]) < need {
			r.blurMips[lvl] = make([]byte, need)
		} else {
			r.blurMips[lvl] = r.blurMips[lvl][:need]
		}
		dst := r.blurMips[lvl]
		kawaseDownsample(dst, curSrc, dw, dh, ds, curW, curH, curS)
		mipW[lvl], mipH[lvl], mipS[lvl] = dw, dh, ds
		curSrc, curW, curH, curS = dst, dw, dh, ds
	}
	return mipW, mipH, mipS
}

func (r *Renderer) runDualKawaseDownUp(src []byte, w, h, stride, levels int, upsampleToSrc bool) (out []byte, outW, outH, outStride int) {
	mipW, mipH, mipS := r.buildKawaseDownMips(src, w, h, stride, levels)
	for lvl := levels - 1; lvl > 0; lvl-- {
		sBuf := r.blurMips[lvl]
		sw, sh, ss := mipW[lvl], mipH[lvl], mipS[lvl]
		dBuf := r.blurMips[lvl-1]
		dw, dh, ds := mipW[lvl-1], mipH[lvl-1], mipS[lvl-1]
		kawaseUpsample(dBuf, sBuf, dw, dh, ds, sw, sh, ss)
	}
	if upsampleToSrc {
		needFull := stride * h
		if cap(r.blurFullTmp) < needFull {
			r.blurFullTmp = make([]byte, needFull)
		} else {
			r.blurFullTmp = r.blurFullTmp[:needFull]
		}
		kawaseUpsample(r.blurFullTmp, r.blurMips[0], w, h, stride, mipW[0], mipH[0], mipS[0])
		copy(src[:needFull], r.blurFullTmp)
		return src, w, h, stride
	}
	return r.blurMips[0], mipW[0], mipH[0], mipS[0]
}

func fastFloor32(x float32) int {
	i := int(x)
	if x < float32(i) {
		i--
	}
	return i
}

type bilinearRow struct {
	r0, r1 []byte
	wy0    uint32 // 0..256
	wy1    uint32 // 0..256
}

func makeBilinearRow(src []byte, srcW, srcH, srcStride int, fy float32) bilinearRow {
	y0 := fastFloor32(fy)
	ty := uint32((fy-float32(y0))*256.0 + 0.5)
	if ty > 256 {
		ty = 256
	}
	y0c := min(max(y0, 0), srcH-1)
	y1c := min(max(y0+1, 0), srcH-1)
	rowBytes := srcW * 4
	return bilinearRow{
		r0:  src[y0c*srcStride : y0c*srcStride+rowBytes],
		r1:  src[y1c*srcStride : y1c*srcStride+rowBytes],
		wy0: 256 - ty,
		wy1: ty,
	}
}

// sampleFixed returns RGBA in 0..(255<<16) fixed-point scale.
func (br bilinearRow) sampleFixed(srcW int, fx float32) (r, g, b, a uint32) {
	x0 := fastFloor32(fx)
	tx := uint32((fx-float32(x0))*256.0 + 0.5)
	if tx > 256 {
		tx = 256
	}
	x0c := min(max(x0, 0), srcW-1) * 4
	x1c := min(max(x0+1, 0), srcW-1) * 4
	wx0 := 256 - tx
	w00 := wx0 * br.wy0
	w10 := tx * br.wy0
	w01 := wx0 * br.wy1
	w11 := tx * br.wy1
	p00 := br.r0[x0c : x0c+4 : x0c+4]
	p10 := br.r0[x1c : x1c+4 : x1c+4]
	p01 := br.r1[x0c : x0c+4 : x0c+4]
	p11 := br.r1[x1c : x1c+4 : x1c+4]
	r = uint32(p00[0])*w00 + uint32(p10[0])*w10 + uint32(p01[0])*w01 + uint32(p11[0])*w11
	g = uint32(p00[1])*w00 + uint32(p10[1])*w10 + uint32(p01[1])*w01 + uint32(p11[1])*w11
	b = uint32(p00[2])*w00 + uint32(p10[2])*w10 + uint32(p01[2])*w01 + uint32(p11[2])*w11
	a = uint32(p00[3])*w00 + uint32(p10[3])*w10 + uint32(p01[3])*w01 + uint32(p11[3])*w11
	return r, g, b, a
}

func kawaseDownsample(dst, src []byte, dstW, dstH, dstStride, srcW, srcH, srcStride int) {
	// Exact 2x downsample fast path: all 5 Dual-Kawase taps collapse algebraically
	// to the exact 2x2 box average of the 4 source texels.
	if srcW == dstW*2 && srcH == dstH*2 {
		srcRowBytes := srcW * 4
		for dy := 0; dy < dstH; dy++ {
			s0 := src[(dy*2)*srcStride : (dy*2)*srcStride+srcRowBytes]
			s1 := src[(dy*2+1)*srcStride : (dy*2+1)*srcStride+srcRowBytes]
			dRow := dst[dy*dstStride : dy*dstStride+dstW*4]
			for dx := 0; dx < dstW; dx++ {
				so := dx * 8
				do := dx * 4
				p0 := s0[so : so+8 : so+8]
				p1 := s1[so : so+8 : so+8]
				d := dRow[do : do+4 : do+4]
				d[0] = uint8((uint32(p0[0]) + uint32(p0[4]) + uint32(p1[0]) + uint32(p1[4]) + 2) >> 2)
				d[1] = uint8((uint32(p0[1]) + uint32(p0[5]) + uint32(p1[1]) + uint32(p1[5]) + 2) >> 2)
				d[2] = uint8((uint32(p0[2]) + uint32(p0[6]) + uint32(p1[2]) + uint32(p1[6]) + 2) >> 2)
				d[3] = uint8((uint32(p0[3]) + uint32(p0[7]) + uint32(p1[3]) + uint32(p1[7]) + 2) >> 2)
			}
		}
		return
	}

	uScale := float32(srcW) / float32(dstW)
	vScale := float32(srcH) / float32(dstH)
	for dy := 0; dy < dstH; dy++ {
		fy := (float32(dy)+0.5)*vScale - 0.5
		rowC := makeBilinearRow(src, srcW, srcH, srcStride, fy)
		rowM := makeBilinearRow(src, srcW, srcH, srcStride, fy-0.5)
		rowP := makeBilinearRow(src, srcW, srcH, srcStride, fy+0.5)
		dRow := dst[dy*dstStride : dy*dstStride+dstW*4]
		for dx := 0; dx < dstW; dx++ {
			fx := (float32(dx)+0.5)*uScale - 0.5
			r0, g0, b0, a0 := rowC.sampleFixed(srcW, fx)
			r1, g1, b1, a1 := rowM.sampleFixed(srcW, fx-0.5)
			r2, g2, b2, a2 := rowP.sampleFixed(srcW, fx+0.5)
			r3, g3, b3, a3 := rowM.sampleFixed(srcW, fx+0.5)
			r4, g4, b4, a4 := rowP.sampleFixed(srcW, fx-0.5)
			off := dx * 4
			dRow[off+0] = uint8((r0*4 + r1 + r2 + r3 + r4 + (1 << 18)) >> 19)
			dRow[off+1] = uint8((g0*4 + g1 + g2 + g3 + g4 + (1 << 18)) >> 19)
			dRow[off+2] = uint8((b0*4 + b1 + b2 + b3 + b4 + (1 << 18)) >> 19)
			dRow[off+3] = uint8((a0*4 + a1 + a2 + a3 + a4 + (1 << 18)) >> 19)
		}
	}
}

func kawaseUpsample(dst, src []byte, dstW, dstH, dstStride, srcW, srcH, srcStride int) {
	kawaseUpsampleScaled(dst, src, dstW, dstH, dstStride, srcW, srcH, srcStride, 0.5)
}

func kawaseUpsampleScaled(dst, src []byte, dstW, dstH, dstStride, srcW, srcH, srcStride int, step float32) {
	uScale := float32(srcW) / float32(dstW)
	vScale := float32(srcH) / float32(dstH)
	step2 := step * 2.0
	const denom = 12 << 16
	const half = denom >> 1
	for dy := 0; dy < dstH; dy++ {
		fy := (float32(dy)+0.5)*vScale - 0.5
		rowC := makeBilinearRow(src, srcW, srcH, srcStride, fy)
		rowP1 := makeBilinearRow(src, srcW, srcH, srcStride, fy+step)
		rowP2 := makeBilinearRow(src, srcW, srcH, srcStride, fy+step2)
		rowM1 := makeBilinearRow(src, srcW, srcH, srcStride, fy-step)
		rowM2 := makeBilinearRow(src, srcW, srcH, srcStride, fy-step2)
		dRow := dst[dy*dstStride : dy*dstStride+dstW*4]
		for dx := 0; dx < dstW; dx++ {
			fx := (float32(dx)+0.5)*uScale - 0.5
			r0, g0, b0, a0 := rowC.sampleFixed(srcW, fx-step2)
			r1, g1, b1, a1 := rowP1.sampleFixed(srcW, fx-step)
			r2, g2, b2, a2 := rowP2.sampleFixed(srcW, fx)
			r3, g3, b3, a3 := rowP1.sampleFixed(srcW, fx+step)
			r4, g4, b4, a4 := rowC.sampleFixed(srcW, fx+step2)
			r5, g5, b5, a5 := rowM1.sampleFixed(srcW, fx+step)
			r6, g6, b6, a6 := rowM2.sampleFixed(srcW, fx)
			r7, g7, b7, a7 := rowM1.sampleFixed(srcW, fx-step)
			off := dx * 4
			dRow[off+0] = uint8((r0 + r1*2 + r2 + r3*2 + r4 + r5*2 + r6 + r7*2 + half) / denom)
			dRow[off+1] = uint8((g0 + g1*2 + g2 + g3*2 + g4 + g5*2 + g6 + g7*2 + half) / denom)
			dRow[off+2] = uint8((b0 + b1*2 + b2 + b3*2 + b4 + b5*2 + b6 + b7*2 + half) / denom)
			dRow[off+3] = uint8((a0 + a1*2 + a2 + a3*2 + a4 + a5*2 + a6 + a7*2 + half) / denom)
		}
	}
}

func sampleBilinearClamp(buf []byte, w, h, stride int, u, v float32) (r, g, b, a float32) {
	fx := u*float32(w) - 0.5
	fy := v*float32(h) - 0.5
	x0 := fastFloor32(fx)
	y0 := fastFloor32(fy)
	tx := fx - float32(x0)
	ty := fy - float32(y0)
	x0c := min(max(x0, 0), w-1)
	x1c := min(max(x0+1, 0), w-1)
	y0c := min(max(y0, 0), h-1)
	y1c := min(max(y0+1, 0), h-1)

	row0 := y0c * stride
	row1 := y1c * stride
	o00 := row0 + x0c*4
	o10 := row0 + x1c*4
	o01 := row1 + x0c*4
	o11 := row1 + x1c*4

	w00 := (1 - tx) * (1 - ty) * inv255
	w10 := tx * (1 - ty) * inv255
	w01 := (1 - tx) * ty * inv255
	w11 := tx * ty * inv255

	r = float32(buf[o00+0])*w00 + float32(buf[o10+0])*w10 + float32(buf[o01+0])*w01 + float32(buf[o11+0])*w11
	g = float32(buf[o00+1])*w00 + float32(buf[o10+1])*w10 + float32(buf[o01+1])*w01 + float32(buf[o11+1])*w11
	b = float32(buf[o00+2])*w00 + float32(buf[o10+2])*w10 + float32(buf[o01+2])*w01 + float32(buf[o11+2])*w11
	a = float32(buf[o00+3])*w00 + float32(buf[o10+3])*w10 + float32(buf[o01+3])*w01 + float32(buf[o11+3])*w11
	return r, g, b, a
}

func evalProgressiveWeight(lx, ly, bx, by, bw, bh, dirX, dirY, startFrac float32) float32 {
	if bw <= 0 || bh <= 0 {
		return 1
	}
	dLen := float32(math.Hypot(float64(dirX), float64(dirY)))
	if dLen <= 1e-6 {
		return 1
	}
	nx := dirX / dLen
	ny := dirY / dLen
	span := abs32(nx) + abs32(ny)
	if span <= 1e-6 {
		return 1
	}
	ux := (lx-bx)/bw - 0.5
	uy := (ly-by)/bh - 0.5
	pNorm := clamp01((ux*nx+uy*ny)/span + 0.5)
	if startFrac >= 1 {
		if pNorm >= 1 {
			return 1
		}
		return 0
	}
	if startFrac <= 0 {
		return pNorm
	}
	return clamp01((pNorm - startFrac) / (1.0 - startFrac))
}

func drawBackdropBlurEdgesRange(
	dstRow []byte,
	originX int,
	blurBuf []byte,
	blurW, blurH, blurStride, blurMinX int,
	invBW, v float32,
	xStart, xEnd, py int,
	fpy, cxWorld, cyWorld, hx, hy float32,
	radii [4]float32,
	tint gpu.ColorF,
	hasTint bool,
) {
	for px := xStart; px < xEnd; px++ {
		fpx := float32(px) + 0.5
		cov := clamp01(0.5 - sdRoundedBox(fpx-cxWorld, fpy-cyWorld, hx, hy, radii))
		if cov <= 0 {
			continue
		}
		u := (float32(px-blurMinX) + 0.5) * invBW
		br, bg, bb, ba := sampleBilinearClamp(blurBuf, blurW, blurH, blurStride, u, v)
		compositeBlurSample(dstRow[(px-originX)*4:], br, bg, bb, ba, tint, hasTint, cov, px, py)
	}
}

func compositeBlurSample(dst []byte, br, bg, bb, ba float32, tint gpu.ColorF, hasTint bool, m float32, px, py int) {
	if hasTint {
		invTA := 1.0 - tint[3]
		br = tint[0] + br*invTA
		bg = tint[1] + bg*invTA
		bb = tint[2] + bb*invTA
		ba = tint[3] + ba*invTA
	}
	d := ignDither(px, py)
	br = min(max(br+d, 0), ba)
	bg = min(max(bg+d, 0), ba)
	bb = min(max(bb+d, 0), ba)
	drOld := float32(dst[0]) * inv255
	dgOld := float32(dst[1]) * inv255
	dbOld := float32(dst[2]) * inv255
	daOld := float32(dst[3]) * inv255
	dst[0] = toUint8((br-drOld)*m + drOld)
	dst[1] = toUint8((bg-dgOld)*m + dgOld)
	dst[2] = toUint8((bb-dbOld)*m + dbOld)
	dst[3] = toUint8((ba-daOld)*m + daOld)
}

func floorAlign(v, align int) int {
	if v >= 0 {
		return (v / align) * align
	}
	return -(((-v + align - 1) / align) * align)
}

func ceilAlign(v, align int) int {
	return floorAlign(v+align-1, align)
}

func copyTargetRectClampedRGBA(dstPacked []byte, src *renderTarget, dstStride int, r image.Rectangle) {
	tr := src.rect()
	rowBytes := r.Dx() * 4
	if rowBytes <= 0 || r.Dy() <= 0 || tr.Empty() {
		return
	}
	inX0 := max(r.Min.X, tr.Min.X)
	inX1 := min(r.Max.X, tr.Max.X)
	for y := r.Min.Y; y < r.Max.Y; y++ {
		sy := min(max(y, tr.Min.Y), tr.Max.Y-1)
		srcRow := src.rowAt(sy)
		dstRow := dstPacked[(y-r.Min.Y)*dstStride : (y-r.Min.Y)*dstStride+rowBytes]
		if inX0 < inX1 {
			copy(dstRow[(inX0-r.Min.X)*4:(inX1-r.Min.X)*4], srcRow[(inX0-tr.Min.X)*4:(inX1-tr.Min.X)*4])
		}
		if r.Min.X < inX0 {
			edge := srcRow[0:4]
			for x := r.Min.X; x < inX0; x++ {
				copy(dstRow[(x-r.Min.X)*4:(x-r.Min.X)*4+4], edge)
			}
		}
		if inX1 < r.Max.X {
			edge := srcRow[(tr.Dx()-1)*4 : tr.Dx()*4]
			for x := inX1; x < r.Max.X; x++ {
				copy(dstRow[(x-r.Min.X)*4:(x-r.Min.X)*4+4], edge)
			}
		}
	}
}
