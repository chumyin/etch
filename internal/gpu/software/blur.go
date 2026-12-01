package software

import (
	"image"
	"math"

	"github.com/ekesti/etch/internal/gpu"
	"github.com/ekesti/etch/internal/scene"
)

func (r *Renderer) drawBackdropBlur(p *scene.Primitive, pl *preparedLayer, params []scene.ParamEntry, scale float32) {
	bounds := primitivePixelBounds(p, pl, scale, 1)
	if bounds.Empty() || bounds.Intersect(r.damageUnion).Empty() {
		return
	}

	fullRect := image.Rect(0, 0, r.width, r.height)
	var activeArea image.Rectangle
	for _, dr := range r.dirtyRects {
		inter := bounds.Intersect(dr).Intersect(fullRect)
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

	radiusPx := max(p.Extra[0]*scale, 0)
	kRadius := min(int(math.Round(float64(radiusPx*0.5))), 24)
	halo := 2 * kRadius
	blurRegion := activeArea.Inset(-halo).Intersect(fullRect)
	if blurRegion.Empty() {
		return
	}

	localStride := blurRegion.Dx() * 4
	need := localStride * blurRegion.Dy()
	if cap(r.blurSrc) < need {
		r.blurSrc = make([]byte, need)
	} else {
		r.blurSrc = r.blurSrc[:need]
	}
	if kRadius >= 1 {
		if cap(r.blurTmp) < need {
			r.blurTmp = make([]byte, need)
		} else {
			r.blurTmp = r.blurTmp[:need]
		}
	}

	copyRectPackedRGBA(r.blurSrc, r.buf, localStride, r.width*4, blurRegion)

	if kRadius >= 1 {
		pass1Area := activeArea.Inset(-kRadius).Intersect(blurRegion)
		localFull := image.Rect(0, 0, blurRegion.Dx(), blurRegion.Dy())
		localPass1 := pass1Area.Sub(blurRegion.Min)
		localActive := activeArea.Sub(blurRegion.Min)

		h1Target := image.Rect(localPass1.Min.X, 0, localPass1.Max.X, localFull.Max.Y)
		h2Target := image.Rect(localActive.Min.X, localPass1.Min.Y, localActive.Max.X, localPass1.Max.Y)

		boxBlurH(r.blurTmp, r.blurSrc, localStride, h1Target, localFull, kRadius)
		boxBlurV(r.blurSrc, r.blurTmp, localStride, localPass1, localFull, kRadius, &r.blurColSums)
		boxBlurH(r.blurTmp, r.blurSrc, localStride, h2Target, localPass1, kRadius)
		boxBlurV(r.blurSrc, r.blurTmp, localStride, localActive, localPass1, kRadius, &r.blurColSums)
	}

	tint := gpu.ResolvePrimitiveColor(*p, params)
	hasTint := (p.ParamID != 0 || p.Flags&scene.PrimFlagInlineColor != 0) && tint[3] > 0

	isSquircle := p.Flags&scene.PrimFlagSquircle != 0
	if !isSquircle && pl.axisAligned && pl.clipTier <= scene.ClipScissor && !pl.hasClipChain && pl.layer.Opacity >= 1 {
		r.drawBackdropBlurAxisAligned(p, pl, blurRegion, localStride, tint, hasTint, scale)
		return
	}

	hx := p.Bounds[2] * 0.5 * scale
	hy := p.Bounds[3] * 0.5 * scale
	cxLocal := p.Bounds[0]*scale + hx
	cyLocal := p.Bounds[1]*scale + hy
	radii := scaleArr4(p.UVOrRadii, scale)
	inv := pl.inv
	opacity := pl.layer.Opacity
	stride := r.width * 4

	for _, dr := range r.dirtyRects {
		area := bounds.Intersect(dr).Intersect(fullRect)
		if area.Empty() {
			continue
		}
		for py := area.Min.Y; py < area.Max.Y; py++ {
			fpy := float32(py) + 0.5
			rowOff := py * stride
			blurRowOff := (py - blurRegion.Min.Y) * localStride
			for px := area.Min.X; px < area.Max.X; px++ {
				fpx := float32(px) + 0.5
				clipCov := evalPreparedLayerClip(pl, px, py, fpx, fpy) * opacity
				if clipCov <= 0 {
					continue
				}
				lx, ly := transformPt(inv, fpx, fpy)
				cov := clamp01(0.5 - sdBox(lx-cxLocal, ly-cyLocal, hx, hy, radii, isSquircle))
				if cov <= 0 {
					continue
				}
				m := cov * clipCov
				off := rowOff + px*4
				bOff := blurRowOff + (px-blurRegion.Min.X)*4
				compositeBlurPixel(r.buf[off:], r.blurSrc[bOff:], tint, hasTint, m, px, py)
			}
		}
	}
}

func (r *Renderer) drawBackdropBlurAxisAligned(
	p *scene.Primitive,
	pl *preparedLayer,
	blurRegion image.Rectangle,
	localStride int,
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
	).Intersect(pl.scissorRect)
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
	stride := r.width * 4

	for _, dr := range r.dirtyRects {
		area := bounds.Intersect(dr)
		if area.Empty() {
			continue
		}
		spanMinY := max(area.Min.Y, intY0)
		spanMaxY := min(area.Max.Y, intY1)
		for py := area.Min.Y; py < area.Max.Y; py++ {
			fpy := float32(py) + 0.5
			rowOff := py * stride
			blurRowOff := (py - blurRegion.Min.Y) * localStride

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
					dstSpan := r.buf[rowOff+ix0*4 : rowOff+ix1*4]
					srcSpan := r.blurSrc[blurRowOff+(ix0-blurRegion.Min.X)*4 : blurRowOff+(ix1-blurRegion.Min.X)*4]
					if hasTint {
						invTA := 1.0 - tint[3]
						for px := ix0; px < ix1; px++ {
							sOff := (px - ix0) * 4
							br := tint[0] + float32(srcSpan[sOff+0])*inv255*invTA
							bg := tint[1] + float32(srcSpan[sOff+1])*inv255*invTA
							bb := tint[2] + float32(srcSpan[sOff+2])*inv255*invTA
							ba := tint[3] + float32(srcSpan[sOff+3])*inv255*invTA
							d := ignDither(px, py)
							br = min(max(br+d, 0), ba)
							bg = min(max(bg+d, 0), ba)
							bb = min(max(bb+d, 0), ba)
							dstSpan[sOff+0] = toUint8(br)
							dstSpan[sOff+1] = toUint8(bg)
							dstSpan[sOff+2] = toUint8(bb)
							dstSpan[sOff+3] = toUint8(ba)
						}
					} else {
						copy(dstSpan, srcSpan)
					}
				}
			}

			if innerX0 >= innerX1 {
				drawBackdropBlurEdgesRange(r.buf[rowOff:], r.blurSrc[blurRowOff:], blurRegion.Min.X, area.Min.X, area.Max.X, py, fpy, cxWorld, cyWorld, hx, hy, radii, tint, hasTint)
			} else {
				if area.Min.X < innerX0 {
					drawBackdropBlurEdgesRange(r.buf[rowOff:], r.blurSrc[blurRowOff:], blurRegion.Min.X, area.Min.X, innerX0, py, fpy, cxWorld, cyWorld, hx, hy, radii, tint, hasTint)
				}
				if innerX1 < area.Max.X {
					drawBackdropBlurEdgesRange(r.buf[rowOff:], r.blurSrc[blurRowOff:], blurRegion.Min.X, innerX1, area.Max.X, py, fpy, cxWorld, cyWorld, hx, hy, radii, tint, hasTint)
				}
			}
		}
	}
}

func drawBackdropBlurEdgesRange(
	dstRow, blurRow []byte,
	blurMinX, xStart, xEnd, py int,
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
		compositeBlurPixel(dstRow[px*4:], blurRow[(px-blurMinX)*4:], tint, hasTint, cov, px, py)
	}
}

func compositeBlurPixel(dst, blur []byte, tint gpu.ColorF, hasTint bool, m float32, px, py int) {
	br := float32(blur[0]) * inv255
	bg := float32(blur[1]) * inv255
	bb := float32(blur[2]) * inv255
	ba := float32(blur[3]) * inv255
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

func copyRectPackedRGBA(dstPacked, srcFull []byte, dstStride, srcStride int, r image.Rectangle) {
	rowBytes := r.Dx() * 4
	if rowBytes <= 0 || r.Dy() <= 0 {
		return
	}
	srcXOff := r.Min.X * 4
	for y := r.Min.Y; y < r.Max.Y; y++ {
		dstOff := (y - r.Min.Y) * dstStride
		srcOff := y*srcStride + srcXOff
		copy(dstPacked[dstOff:dstOff+rowBytes], srcFull[srcOff:srcOff+rowBytes])
	}
}

func boxBlurH(dst, src []byte, stride int, target, clampRect image.Rectangle, radius int) {
	minX, maxX := clampRect.Min.X, clampRect.Max.X-1
	if target.Empty() || minX > maxX {
		return
	}
	span := uint32(radius*2 + 1)
	half := uint32(radius)
	recip := uint32((1<<20 + span - 1) / span)

	xStart, xEnd := target.Min.X, target.Max.X
	midStart := max(xStart, minX+radius)
	midEnd := min(xEnd-1, maxX-radius)

	for y := target.Min.Y; y < target.Max.Y; y++ {
		row := y * stride
		var sr, sg, sb, sa uint32
		for k := -radius; k <= radius; k++ {
			sx := min(max(xStart+k, minX), maxX)
			off := row + sx*4
			sr += uint32(src[off+0])
			sg += uint32(src[off+1])
			sb += uint32(src[off+2])
			sa += uint32(src[off+3])
		}

		if midStart >= midEnd {
			for x := xStart; x < xEnd; x++ {
				out := row + x*4
				dst[out+0] = uint8(((sr + half) * recip) >> 20)
				dst[out+1] = uint8(((sg + half) * recip) >> 20)
				dst[out+2] = uint8(((sb + half) * recip) >> 20)
				dst[out+3] = uint8(((sa + half) * recip) >> 20)
				if x+1 < xEnd {
					lo := row + min(max(x-radius, minX), maxX)*4
					eo := row + min(max(x+1+radius, minX), maxX)*4
					sr += uint32(src[eo+0]) - uint32(src[lo+0])
					sg += uint32(src[eo+1]) - uint32(src[lo+1])
					sb += uint32(src[eo+2]) - uint32(src[lo+2])
					sa += uint32(src[eo+3]) - uint32(src[lo+3])
				}
			}
			continue
		}

		// Left clamped edge: [xStart, midStart).
		for x := xStart; x < midStart; x++ {
			out := row + x*4
			dst[out+0] = uint8(((sr + half) * recip) >> 20)
			dst[out+1] = uint8(((sg + half) * recip) >> 20)
			dst[out+2] = uint8(((sb + half) * recip) >> 20)
			dst[out+3] = uint8(((sa + half) * recip) >> 20)
			lo := row + min(max(x-radius, minX), maxX)*4
			eo := row + min(max(x+1+radius, minX), maxX)*4
			sr += uint32(src[eo+0]) - uint32(src[lo+0])
			sg += uint32(src[eo+1]) - uint32(src[lo+1])
			sb += uint32(src[eo+2]) - uint32(src[lo+2])
			sa += uint32(src[eo+3]) - uint32(src[lo+3])
		}

		// Branchless interior: [midStart, midEnd).
		for x := midStart; x < midEnd; x++ {
			out := row + x*4
			dst[out+0] = uint8(((sr + half) * recip) >> 20)
			dst[out+1] = uint8(((sg + half) * recip) >> 20)
			dst[out+2] = uint8(((sb + half) * recip) >> 20)
			dst[out+3] = uint8(((sa + half) * recip) >> 20)
			lo := row + (x-radius)*4
			eo := row + (x+1+radius)*4
			sr += uint32(src[eo+0]) - uint32(src[lo+0])
			sg += uint32(src[eo+1]) - uint32(src[lo+1])
			sb += uint32(src[eo+2]) - uint32(src[lo+2])
			sa += uint32(src[eo+3]) - uint32(src[lo+3])
		}

		// Right clamped edge: [midEnd, xEnd).
		for x := midEnd; x < xEnd; x++ {
			out := row + x*4
			dst[out+0] = uint8(((sr + half) * recip) >> 20)
			dst[out+1] = uint8(((sg + half) * recip) >> 20)
			dst[out+2] = uint8(((sb + half) * recip) >> 20)
			dst[out+3] = uint8(((sa + half) * recip) >> 20)
			if x+1 < xEnd {
				lo := row + min(max(x-radius, minX), maxX)*4
				eo := row + min(max(x+1+radius, minX), maxX)*4
				sr += uint32(src[eo+0]) - uint32(src[lo+0])
				sg += uint32(src[eo+1]) - uint32(src[lo+1])
				sb += uint32(src[eo+2]) - uint32(src[lo+2])
				sa += uint32(src[eo+3]) - uint32(src[lo+3])
			}
		}
	}
}

func boxBlurV(dst, src []byte, stride int, target, clampRect image.Rectangle, radius int, colSums *[]uint32) {
	w := target.Dx()
	minY, maxY := clampRect.Min.Y, clampRect.Max.Y-1
	if w <= 0 || target.Dy() <= 0 || minY > maxY {
		return
	}
	span := uint32(radius*2 + 1)
	half := uint32(radius)
	recip := uint32((1<<20 + span - 1) / span)

	needSums := w * 4
	if cap(*colSums) < needSums {
		*colSums = make([]uint32, needSums)
	} else {
		*colSums = (*colSums)[:needSums]
	}
	sums := *colSums
	clear(sums)
	_ = sums[needSums-1]

	xOff := target.Min.X * 4
	yStart := target.Min.Y
	for k := -radius; k <= radius; k++ {
		sy := min(max(yStart+k, minY), maxY)
		srcOff := sy*stride + xOff
		srcRow := src[srcOff : srcOff+needSums]
		_ = srcRow[needSums-1]
		for i := 0; i < needSums; i += 4 {
			sums[i+0] += uint32(srcRow[i+0])
			sums[i+1] += uint32(srcRow[i+1])
			sums[i+2] += uint32(srcRow[i+2])
			sums[i+3] += uint32(srcRow[i+3])
		}
	}

	for y := yStart; y < target.Max.Y; y++ {
		dstOff := y*stride + xOff
		dstRow := dst[dstOff : dstOff+needSums]
		_ = dstRow[needSums-1]
		for i := 0; i < needSums; i += 4 {
			dstRow[i+0] = uint8(((sums[i+0] + half) * recip) >> 20)
			dstRow[i+1] = uint8(((sums[i+1] + half) * recip) >> 20)
			dstRow[i+2] = uint8(((sums[i+2] + half) * recip) >> 20)
			dstRow[i+3] = uint8(((sums[i+3] + half) * recip) >> 20)
		}
		if y+1 < target.Max.Y {
			leaveY := min(max(y-radius, minY), maxY)
			enterY := min(max(y+1+radius, minY), maxY)
			if leaveY != enterY {
				lo := leaveY*stride + xOff
				eo := enterY*stride + xOff
				leaveRow := src[lo : lo+needSums]
				enterRow := src[eo : eo+needSums]
				_ = leaveRow[needSums-1]
				_ = enterRow[needSums-1]
				for i := 0; i < needSums; i += 4 {
					sums[i+0] += uint32(enterRow[i+0]) - uint32(leaveRow[i+0])
					sums[i+1] += uint32(enterRow[i+1]) - uint32(leaveRow[i+1])
					sums[i+2] += uint32(enterRow[i+2]) - uint32(leaveRow[i+2])
					sums[i+3] += uint32(enterRow[i+3]) - uint32(leaveRow[i+3])
				}
			}
		}
	}
}
