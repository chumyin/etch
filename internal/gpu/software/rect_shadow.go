package software

import (
	"image"
	"math"

	"github.com/ekesti/etch/internal/gpu"
	"github.com/ekesti/etch/internal/scene"
)

// erfcLUT stores 0.5*erfc(z) sampled uniformly on [0, 4.0] for fast shadow evaluation.
var erfcLUT [513]float32

func init() {
	const step = 4.0 / 512.0
	for i := range erfcLUT {
		erfcLUT[i] = float32(0.5 * math.Erfc(float64(i)*step))
	}
}

func clampRadius(r, maxR float32) float32 {
	if r < 0 || maxR <= 0 {
		return 0
	}
	return min(r, maxR)
}

// clampedCornerBands clamps per-corner radii to min(hx, hy) and returns the
// maximum radius along each box edge (left, right, top, bottom).
func clampedCornerBands(hx, hy float32, radii [4]float32) (leftR, rightR, topR, botR float32) {
	maxR := min(hx, hy)
	rTL := clampRadius(radii[0], maxR)
	rTR := clampRadius(radii[1], maxR)
	rBR := clampRadius(radii[2], maxR)
	rBL := clampRadius(radii[3], maxR)
	return max(rTL, rBL), max(rTR, rBR), max(rTL, rTR), max(rBL, rBR)
}

func resolveRectColorsAndBorder(p *scene.Primitive, params []scene.ParamEntry, scale float32) (fill, border gpu.ColorF, borderW float32) {
	fill = gpu.ResolvePrimitiveColor(*p, params)
	border = gpu.ResolveExtraColor(*p, params)
	borderW = p.Extra[0] * scale
	if p.Flags&scene.PrimFlagHairline != 0 && p.Extra[0] > 0 && borderW < 1 {
		borderW = 1
	}
	if borderW <= 0 {
		borderW = 0
		border = gpu.ColorF{}
	}
	return fill, border, borderW
}

func evalBrushGradient(b scene.BrushGPU, lx, ly float32) gpu.ColorF {
	var t float32
	switch b.Kind {
	case scene.BrushLinearGradient:
		dx := b.P1[0] - b.P0[0]
		dy := b.P1[1] - b.P0[1]
		denom := max(dx*dx+dy*dy, float32(1e-6))
		t = ((lx-b.P0[0])*dx + (ly-b.P0[1])*dy) / denom
	case scene.BrushRadialGradient:
		dist := float32(math.Hypot(float64(lx-b.P0[0]), float64(ly-b.P0[1])))
		r0 := b.P1[0]
		r1 := max(b.P1[1], r0+float32(1e-5))
		t = (dist - r0) / (r1 - r0)
	default:
		return gpu.ColorF(b.Color0)
	}
	if b.Stops[1] > b.Stops[0] {
		t = (t - b.Stops[0]) / (b.Stops[1] - b.Stops[0])
	}
	t = clamp01(t)
	return gpu.ColorF{
		b.Color0[0] + (b.Color1[0]-b.Color0[0])*t,
		b.Color0[1] + (b.Color1[1]-b.Color0[1])*t,
		b.Color0[2] + (b.Color1[2]-b.Color0[2])*t,
		b.Color0[3] + (b.Color1[3]-b.Color0[3])*t,
	}
}

func (r *Renderer) drawRect(p *scene.Primitive, pl *preparedLayer, params []scene.ParamEntry, brushes []scene.BrushGPU, scale float32) {
	isGradient := p.Flags&scene.PrimFlagGradient != 0
	if !isGradient && pl.axisAligned && pl.clipTier <= scene.ClipScissor && !pl.hasClipChain {
		r.drawRectAxisAligned(p, pl, params, scale)
		return
	}
	bounds := primitivePixelBounds(p, pl, scale, 1)
	if bounds.Empty() || bounds.Intersect(r.damageUnion).Empty() {
		return
	}

	var fill gpu.ColorF
	var brush scene.BrushGPU
	hasBrush := false
	border := gpu.ResolveExtraColor(*p, params)
	borderW := p.Extra[0] * scale
	if p.Flags&scene.PrimFlagHairline != 0 && p.Extra[0] > 0 && borderW < 1 {
		borderW = 1
	}
	if borderW <= 0 {
		borderW = 0
		border = gpu.ColorF{}
	}
	if isGradient {
		if int(p.AuxID) < len(brushes) {
			brush = brushes[p.AuxID]
			hasBrush = true
		}
		if (!hasBrush || (brush.Color0[3] <= 0 && brush.Color1[3] <= 0)) && border[3] <= 0 {
			return
		}
	} else {
		fill = gpu.ResolvePrimitiveColor(*p, params)
		if fill[3] <= 0 && border[3] <= 0 {
			return
		}
	}

	hx := p.Bounds[2] * 0.5 * scale
	hy := p.Bounds[3] * 0.5 * scale
	cxLocal := p.Bounds[0]*scale + hx
	cyLocal := p.Bounds[1]*scale + hy
	radii := scaleArr4(p.UVOrRadii, scale)

	inv := pl.inv
	invScale := pl.invScale
	opacity := pl.layer.Opacity
	stride := r.width * 4
	for _, dr := range r.dirtyRects {
		area := bounds.Intersect(dr)
		if area.Empty() {
			continue
		}
		for py := area.Min.Y; py < area.Max.Y; py++ {
			fpy := float32(py) + 0.5
			rowOff := py * stride
			for px := area.Min.X; px < area.Max.X; px++ {
				fpx := float32(px) + 0.5
				clipCov := evalPreparedLayerClip(pl, px, py, fpx, fpy) * opacity
				if clipCov <= 0 {
					continue
				}
				lx, ly := transformPt(inv, fpx, fpy)
				dist := sdRoundedBox(lx-cxLocal, ly-cyLocal, hx, hy, radii)
				covOut := clamp01(0.5 - dist)
				if covOut <= 0 {
					continue
				}

				if isGradient {
					if hasBrush {
						fill = evalBrushGradient(brush, lx*invScale, ly*invScale)
						if fill[3] > 0 {
							d := ignDither(px, py)
							fill[0] = min(max(fill[0]+d, 0), fill[3])
							fill[1] = min(max(fill[1]+d, 0), fill[3])
							fill[2] = min(max(fill[2]+d, 0), fill[3])
						}
					} else {
						fill = gpu.ColorF{}
					}
				}

				var sr, sg, sb, sa float32
				if borderW > 0 {
					covIn := clamp01(0.5 - (dist + borderW))
					wBorder := max(covOut-covIn, 0)
					sr = fill[0]*covIn + border[0]*wBorder
					sg = fill[1]*covIn + border[1]*wBorder
					sb = fill[2]*covIn + border[2]*wBorder
					sa = fill[3]*covIn + border[3]*wBorder
				} else {
					sr = fill[0] * covOut
					sg = fill[1] * covOut
					sb = fill[2] * covOut
					sa = fill[3] * covOut
				}
				blendOverPremul(r.buf[rowOff+px*4:], sr*clipCov, sg*clipCov, sb*clipCov, sa*clipCov)
			}
		}
	}
}

func (r *Renderer) drawRectAxisAligned(p *scene.Primitive, pl *preparedLayer, params []scene.ParamEntry, scale float32) {
	if p.Bounds[2] <= 0 || p.Bounds[3] <= 0 {
		return
	}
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
	if bounds.Empty() || bounds.Intersect(r.damageUnion).Empty() {
		return
	}

	fill, border, borderW := resolveRectColorsAndBorder(p, params, scale)
	if fill[3] <= 0 && border[3] <= 0 {
		return
	}

	hx := p.Bounds[2] * 0.5 * scale
	hy := p.Bounds[3] * 0.5 * scale
	cxWorld := wx0 + hx
	cyWorld := wy0 + hy
	radii := scaleArr4(p.UVOrRadii, scale)
	leftR, rightR, topR, botR := clampedCornerBands(hx, hy, radii)

	opacity := pl.layer.Opacity
	hasFill := fill[3] > 0
	sr := fill[0] * opacity
	sg := fill[1] * opacity
	sb := fill[2] * opacity
	sa := fill[3] * opacity
	opaque := hasFill && sa >= 1
	uR, uG, uB := toUint8(sr), toUint8(sg), toUint8(sb)

	intY0 := int(math.Ceil(float64(wy0 + borderW)))
	intY1 := int(math.Floor(float64(wy1 - borderW)))
	stride := r.width * 4

	for _, dr := range r.dirtyRects {
		area := bounds.Intersect(dr)
		if area.Empty() {
			continue
		}
		spanClipMinY := max(area.Min.Y, intY0)
		spanClipMaxY := min(area.Max.Y, intY1)
		var firstRow []byte

		for py := area.Min.Y; py < area.Max.Y; py++ {
			fpy := float32(py) + 0.5
			rowOff := py * stride

			innerX0, innerX1 := area.Max.X, area.Min.X
			if py >= spanClipMinY && py < spanClipMaxY {
				var xMin, xMax float32
				if fpy >= wy0+topR && fpy <= wy1-botR {
					xMin, xMax = wx0+borderW, wx1-borderW
				} else {
					xMin, xMax = wx0+max(leftR, borderW), wx1-max(rightR, borderW)
				}
				ix0 := max(area.Min.X, int(math.Ceil(float64(xMin))))
				ix1 := min(area.Max.X, int(math.Floor(float64(xMax))))
				if ix0 < ix1 {
					innerX0, innerX1 = ix0, ix1
					if hasFill {
						dstSpan := r.buf[rowOff+ix0*4 : rowOff+ix1*4]
						if opaque {
							if len(firstRow) >= len(dstSpan) {
								copy(dstSpan, firstRow[:len(dstSpan)])
							} else {
								fillSpanOpaqueRGBA(dstSpan, uR, uG, uB)
								firstRow = dstSpan
							}
						} else {
							blendSpanPremulRGBA(dstSpan, sr, sg, sb, sa)
						}
					}
				}
			}

			// Exact analytical edges outside the pure-interior span.
			if innerX0 >= innerX1 {
				drawRectEdgesRange(r.buf[rowOff:], area.Min.X, area.Max.X, fpy, cxWorld, cyWorld, hx, hy, radii, fill, border, borderW, opacity)
			} else {
				if area.Min.X < innerX0 {
					drawRectEdgesRange(r.buf[rowOff:], area.Min.X, innerX0, fpy, cxWorld, cyWorld, hx, hy, radii, fill, border, borderW, opacity)
				}
				if innerX1 < area.Max.X {
					drawRectEdgesRange(r.buf[rowOff:], innerX1, area.Max.X, fpy, cxWorld, cyWorld, hx, hy, radii, fill, border, borderW, opacity)
				}
			}
		}
	}
}

func drawRectEdgesRange(
	row []byte,
	xStart, xEnd int,
	fpy, cxWorld, cyWorld, hx, hy float32,
	radii [4]float32,
	fill, border gpu.ColorF,
	borderW, opacity float32,
) {
	hasBorder := borderW > 0
	for px := xStart; px < xEnd; px++ {
		fpx := float32(px) + 0.5
		dist := sdRoundedBox(fpx-cxWorld, fpy-cyWorld, hx, hy, radii)
		covOut := clamp01(0.5 - dist)
		if covOut <= 0 {
			continue
		}
		if hasBorder {
			covIn := clamp01(0.5 - (dist + borderW))
			wBorder := max(covOut-covIn, 0)
			sr := (fill[0]*covIn + border[0]*wBorder) * opacity
			sg := (fill[1]*covIn + border[1]*wBorder) * opacity
			sb := (fill[2]*covIn + border[2]*wBorder) * opacity
			sa := (fill[3]*covIn + border[3]*wBorder) * opacity
			blendOverPremul(row[px*4:], sr, sg, sb, sa)
		} else {
			m := covOut * opacity
			blendOverPremul(row[px*4:], fill[0]*m, fill[1]*m, fill[2]*m, fill[3]*m)
		}
	}
}

func (r *Renderer) drawShadow(p *scene.Primitive, pl *preparedLayer, params []scene.ParamEntry, scale float32) {
	blurPx := max(p.Extra[0]*scale, 0)
	spreadPx := p.Extra[1] * scale
	expandPx := 3*blurPx + max(spreadPx, 0) + 1

	bounds := primitivePixelBounds(p, pl, scale, expandPx)
	if bounds.Empty() || bounds.Intersect(r.damageUnion).Empty() {
		return
	}

	col := gpu.ResolvePrimitiveColor(*p, params)
	if col[3] <= 0 {
		return
	}

	hx := max(p.Bounds[2]*0.5*scale+spreadPx, 0)
	hy := max(p.Bounds[3]*0.5*scale+spreadPx, 0)
	radii := [4]float32{
		max(p.UVOrRadii[0]*scale+spreadPx, 0),
		max(p.UVOrRadii[1]*scale+spreadPx, 0),
		max(p.UVOrRadii[2]*scale+spreadPx, 0),
		max(p.UVOrRadii[3]*scale+spreadPx, 0),
	}

	if pl.axisAligned && pl.clipTier <= scene.ClipScissor && !pl.hasClipChain && hx > 0 && hy > 0 {
		r.drawShadowAxisAligned(p, pl, col, blurPx, scale, bounds, hx, hy, radii)
		return
	}

	cxLocal := p.Bounds[0]*scale + p.Bounds[2]*0.5*scale
	cyLocal := p.Bounds[1]*scale + p.Bounds[3]*0.5*scale
	inv := pl.inv
	opacity := pl.layer.Opacity
	stride := r.width * 4

	for _, dr := range r.dirtyRects {
		area := bounds.Intersect(dr)
		if area.Empty() {
			continue
		}
		for py := area.Min.Y; py < area.Max.Y; py++ {
			fpy := float32(py) + 0.5
			rowOff := py * stride
			for px := area.Min.X; px < area.Max.X; px++ {
				fpx := float32(px) + 0.5
				clipCov := evalPreparedLayerClip(pl, px, py, fpx, fpy) * opacity
				if clipCov <= 0 {
					continue
				}
				lx, ly := transformPt(inv, fpx, fpy)
				d := sdRoundedBox(lx-cxLocal, ly-cyLocal, hx, hy, radii)
				cov := evalShadowCov(d, blurPx)
				if cov <= 0 {
					continue
				}
				m := cov * clipCov
				blendOverPremul(r.buf[rowOff+px*4:], col[0]*m, col[1]*m, col[2]*m, col[3]*m)
			}
		}
	}
}

func (r *Renderer) drawShadowAxisAligned(
	p *scene.Primitive,
	pl *preparedLayer,
	col gpu.ColorF,
	blurPx, scale float32,
	bounds image.Rectangle,
	hx, hy float32,
	radii [4]float32,
) {
	bounds = bounds.Intersect(pl.scissorRect)
	if bounds.Empty() {
		return
	}

	cxWorld := (p.Bounds[0] + p.Bounds[2]*0.5 + pl.layer.Transform[4]) * scale
	cyWorld := (p.Bounds[1] + p.Bounds[3]*0.5 + pl.layer.Transform[5]) * scale
	wx0, wx1 := cxWorld-hx, cxWorld+hx
	wy0, wy1 := cyWorld-hy, cyWorld+hy
	leftR, rightR, topR, botR := clampedCornerBands(hx, hy, radii)

	var solidMargin float32 = 0.5
	if blurPx > 0.5 {
		solidMargin = 4.0 * (blurPx * 0.5) * 1.41421356
	}

	opacity := pl.layer.Opacity
	stride := r.width * 4

	for _, dr := range r.dirtyRects {
		area := bounds.Intersect(dr)
		if area.Empty() {
			continue
		}

		// Middle Y band where distance is purely 1D horizontal (left/right) or solid interior.
		midBandY0 := max(area.Min.Y, int(math.Ceil(float64(wy0+max(topR, solidMargin)))))
		midBandY1 := min(area.Max.Y, int(math.Floor(float64(wy1-max(botR, solidMargin)))))
		hasMidBand := midBandY0 < midBandY1

		var leftEnd, solidX0, solidX1, rightStart int
		var leftCov, rightCov []float32
		if hasMidBand {
			splitX := min(max(int(math.Floor(float64(cxWorld-0.5)))+1, area.Min.X), area.Max.X)
			rawSolidX0 := int(math.Ceil(float64(wx0 + solidMargin)))
			rawSolidX1 := int(math.Floor(float64(wx1 - solidMargin)))
			if rawSolidX0 <= rawSolidX1 {
				solidX0 = min(max(rawSolidX0, area.Min.X), area.Max.X)
				solidX1 = min(max(rawSolidX1, solidX0), area.Max.X)
				leftEnd = solidX0
				rightStart = solidX1
			} else {
				solidX0, solidX1 = splitX, splitX
				leftEnd = splitX
				rightStart = splitX
			}
			leftW := leftEnd - area.Min.X
			rightW := area.Max.X - rightStart
			needCov := leftW + rightW
			if needCov > 0 {
				if cap(r.shadowCovScratch) < needCov {
					r.shadowCovScratch = make([]float32, needCov)
				} else {
					r.shadowCovScratch = r.shadowCovScratch[:needCov]
				}
				leftCov = r.shadowCovScratch[:leftW]
				rightCov = r.shadowCovScratch[leftW:needCov]
				for i := range leftW {
					fpx := float32(area.Min.X+i) + 0.5
					leftCov[i] = evalShadowCov(wx0-fpx, blurPx) * opacity
				}
				for i := range rightW {
					fpx := float32(rightStart+i) + 0.5
					rightCov[i] = evalShadowCov(fpx-wx1, blurPx) * opacity
				}
			}
		}

		for py := area.Min.Y; py < area.Max.Y; py++ {
			fpy := float32(py) + 0.5
			rowOff := py * stride

			if hasMidBand && py >= midBandY0 && py < midBandY1 {
				for i, m := range leftCov {
					if m > 0 {
						px := area.Min.X + i
						blendOverPremul(r.buf[rowOff+px*4:], col[0]*m, col[1]*m, col[2]*m, col[3]*m)
					}
				}
				if solidX0 < solidX1 {
					blendSpanPremulRGBA(r.buf[rowOff+solidX0*4:rowOff+solidX1*4], col[0]*opacity, col[1]*opacity, col[2]*opacity, col[3]*opacity)
				}
				for i, m := range rightCov {
					if m > 0 {
						px := rightStart + i
						blendOverPremul(r.buf[rowOff+px*4:], col[0]*m, col[1]*m, col[2]*m, col[3]*m)
					}
				}
				continue
			}

			// Top/bottom straight band + 2D corners.
			var dVert, xMin, xMax float32
			if fpy <= cyWorld {
				dVert = wy0 - fpy
				d := max(fpy-wy0, 0)
				xMin = wx0 + max(leftR, d)
				xMax = wx1 - max(rightR, d)
			} else {
				dVert = fpy - wy1
				d := max(wy1-fpy, 0)
				xMin = wx0 + max(leftR, d)
				xMax = wx1 - max(rightR, d)
			}

			ix0 := max(area.Min.X, int(math.Ceil(float64(xMin))))
			ix1 := min(area.Max.X, int(math.Floor(float64(xMax))))
			if ix0 < ix1 {
				cov := evalShadowCov(dVert, blurPx)
				if cov > 0 {
					m := cov * opacity
					blendSpanPremulRGBA(r.buf[rowOff+ix0*4:rowOff+ix1*4], col[0]*m, col[1]*m, col[2]*m, col[3]*m)
				}
				if area.Min.X < ix0 {
					drawShadowCornersRange(r.buf[rowOff:], area.Min.X, ix0, fpy, cxWorld, cyWorld, hx, hy, radii, blurPx, opacity, col)
				}
				if ix1 < area.Max.X {
					drawShadowCornersRange(r.buf[rowOff:], ix1, area.Max.X, fpy, cxWorld, cyWorld, hx, hy, radii, blurPx, opacity, col)
				}
			} else {
				drawShadowCornersRange(r.buf[rowOff:], area.Min.X, area.Max.X, fpy, cxWorld, cyWorld, hx, hy, radii, blurPx, opacity, col)
			}
		}
	}
}

func drawShadowCornersRange(
	row []byte,
	xStart, xEnd int,
	fpy, cxWorld, cyWorld, hx, hy float32,
	radii [4]float32,
	blurPx, opacity float32,
	col gpu.ColorF,
) {
	for px := xStart; px < xEnd; px++ {
		fpx := float32(px) + 0.5
		d := sdRoundedBox(fpx-cxWorld, fpy-cyWorld, hx, hy, radii)
		cov := evalShadowCov(d, blurPx)
		if cov <= 0 {
			continue
		}
		m := cov * opacity
		blendOverPremul(row[px*4:], col[0]*m, col[1]*m, col[2]*m, col[3]*m)
	}
}

func evalShadowCov(d, blurPx float32) float32 {
	if blurPx <= 0.5 {
		return clamp01(0.5 - d)
	}
	return shadowGaussianCov(d, blurPx)
}

// shadowGaussianCov evaluates 0.5*erfc(z) via linear interpolation of erfcLUT.
func shadowGaussianCov(distPx, blurPx float32) float32 {
	if blurPx <= 0 {
		return clamp01(0.5 - distPx)
	}
	sigma := blurPx * 0.5
	z := distPx / (sigma * 1.41421356)
	const scaleLUT = float32(512.0 / 4.0)
	if z >= 0 {
		if z >= 4.0 {
			return 0
		}
		pos := z * scaleLUT
		idx := int(pos)
		frac := pos - float32(idx)
		return erfcLUT[idx] + (erfcLUT[idx+1]-erfcLUT[idx])*frac
	}
	az := -z
	if az >= 4.0 {
		return 1
	}
	pos := az * scaleLUT
	idx := int(pos)
	frac := pos - float32(idx)
	return 1.0 - (erfcLUT[idx] + (erfcLUT[idx+1]-erfcLUT[idx])*frac)
}

func evalDecorationCov(rx, ry, bwPx, hy float32, pattern scene.DecorationPattern, extra [4]float32, scale float32) float32 {
	capX := max(-rx, rx-bwPx)
	clipBox := max(capX, float32(math.Abs(float64(ry)))-hy)
	thick := max(extra[0]*scale, 1.0)
	rHalf := thick * 0.5
	var d float32
	switch pattern {
	case scene.DecoDotted:
		period := max(extra[1]*scale, thick*2.0)
		phase := extra[3] * scale
		u := rx + phase
		cx := (float32(math.Floor(float64(u/period))) + 0.5) * period
		dx := u - cx
		d = max(float32(math.Hypot(float64(dx), float64(ry)))-rHalf, clipBox)
	case scene.DecoDashed:
		period := max(extra[1]*scale, thick*3.0)
		dashW := period * 0.55
		if extra[2] > 0 {
			dashW = min(extra[2]*scale, period)
		}
		phase := extra[3] * scale
		u := rx + phase
		cx := (float32(math.Floor(float64(u/period))) + 0.5) * period
		qx := float32(math.Abs(float64(u-cx))) - dashW*0.5
		qy := float32(math.Abs(float64(ry))) - rHalf
		var boxD float32
		if qx > 0 && qy > 0 {
			boxD = float32(math.Hypot(float64(qx), float64(qy)))
		} else {
			boxD = max(qx, qy)
		}
		d = max(boxD, clipBox)
	case scene.DecoWavy:
		period := max(extra[1]*scale, thick*3.0)
		amp := thick * 0.9
		if extra[2] > 0 {
			amp = extra[2] * scale
		}
		amp = min(amp, max(hy-rHalf, 0))
		phase := extra[3] * scale
		const twoPi = 6.28318530718
		k := twoPi / period
		theta := float64(k * (rx + phase))
		wy := amp * float32(math.Sin(theta))
		dydx := amp * k * float32(math.Cos(theta))
		dWave := float32(math.Abs(float64(ry-wy)))/float32(math.Sqrt(1.0+float64(dydx*dydx))) - rHalf
		d = max(dWave, clipBox)
	case scene.DecoDouble:
		halfSep := thick
		if extra[2] > 0 {
			halfSep = extra[2] * scale
		}
		halfSep = min(halfSep, max(hy-rHalf, 0))
		d = max(float32(math.Abs(math.Abs(float64(ry))-float64(halfSep)))-rHalf, clipBox)
	default:
		d = max(capX, float32(math.Abs(float64(ry)))-rHalf)
	}
	return clamp01(0.5 - d)
}

func (r *Renderer) drawDecoration(p *scene.Primitive, pl *preparedLayer, params []scene.ParamEntry, scale float32) {
	bounds := primitivePixelBounds(p, pl, scale, 1)
	if bounds.Empty() || bounds.Intersect(r.damageUnion).Empty() {
		return
	}
	col := gpu.ResolvePrimitiveColor(*p, params)
	if col[3] <= 0 && col[0] <= 0 && col[1] <= 0 && col[2] <= 0 {
		return
	}
	px0 := p.Bounds[0] * scale
	bwPx := p.Bounds[2] * scale
	hy := p.Bounds[3] * 0.5 * scale
	cy := p.Bounds[1]*scale + hy
	pattern := scene.DecorationPattern(p.AuxID)

	inv := pl.inv
	opacity := pl.layer.Opacity
	for _, dr := range r.dirtyRects {
		area := bounds.Intersect(dr)
		if area.Empty() {
			continue
		}
		for py := area.Min.Y; py < area.Max.Y; py++ {
			fpy := float32(py) + 0.5
			rowOff := py * r.width * 4
			for px := area.Min.X; px < area.Max.X; px++ {
				fpx := float32(px) + 0.5
				clipCov := evalPreparedLayerClip(pl, px, py, fpx, fpy) * opacity
				if clipCov <= 0 {
					continue
				}
				lx, ly := transformPt(inv, fpx, fpy)
				cov := evalDecorationCov(lx-px0, ly-cy, bwPx, hy, pattern, p.Extra, scale)
				if cov <= 0 {
					continue
				}
				m := cov * clipCov
				blendOverPremul(r.buf[rowOff+px*4:], col[0]*m, col[1]*m, col[2]*m, col[3]*m)
			}
		}
	}
}
