package software

import (
	"image"
	"math"

	"github.com/ekesti/etch/gfx/gpu"
	"github.com/ekesti/etch/gfx/scene"
)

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
	borderW = resolveBorderWidth(p.Extra[0], scale, p.Flags&scene.PrimFlagHairline != 0)
	if borderW <= 0 {
		borderW = 0
		border = gpu.ColorF{}
	}
	return fill, border, borderW
}

func (r *Renderer) drawRect(p *scene.Primitive, pl *preparedLayer, params []scene.ParamEntry, brushes []scene.BrushGPU, stops []scene.GradientStopGPU, scale float32) {
	isGradient := p.Flags&scene.PrimFlagGradient != 0
	isSquircle := p.Flags&scene.PrimFlagSquircle != 0
	isPerSide := p.Flags&scene.PrimFlagPerSideBorder != 0
	isBorderGrad := p.Flags&scene.PrimFlagBorderGradient != 0
	subStyle := scene.BorderSubStyle(p.AtlasKind)
	if !isGradient && !isSquircle && !isPerSide && !isBorderGrad && subStyle == scene.BorderSolid &&
		pl.axisAligned && pl.clipTier <= scene.ClipScissor && !pl.hasClipChain {
		r.drawRectAxisAligned(p, pl, params, scale)
		return
	}
	bounds := primitivePixelBounds(p, pl, scale, 1)
	if bounds.Empty() || bounds.Intersect(r.damageUnion).Empty() {
		return
	}

	var fill, border gpu.ColorF
	var brush, borderBrush scene.BrushGPU
	hasBrush := false
	hasBorderBrush := false

	var bt, br, bb, bl, borderW float32
	isHairline := p.Flags&scene.PrimFlagHairline != 0
	if isPerSide {
		bt = resolveBorderWidth(p.Extra[0], scale, isHairline)
		br = resolveBorderWidth(p.Extra[1], scale, isHairline)
		bb = resolveBorderWidth(p.Extra[2], scale, isHairline)
		bl = resolveBorderWidth(p.Extra[3], scale, isHairline)
	} else {
		borderW = resolveBorderWidth(p.Extra[0], scale, isHairline)
	}
	hasBorder := (isPerSide && (bt+br+bb+bl) > 0) || (!isPerSide && borderW > 0)
	if !hasBorder {
		border = gpu.ColorF{}
	} else if isBorderGrad {
		if int(p.ExtraParamID) > 0 && int(p.ExtraParamID) < len(brushes) {
			borderBrush = brushes[p.ExtraParamID]
			hasBorderBrush = true
		}
	} else {
		border = gpu.ResolveExtraColor(*p, params)
		if border[3] <= 0 {
			hasBorder = false
		}
	}
	if isGradient {
		if int(p.AuxID) < len(brushes) {
			brush = brushes[p.AuxID]
			hasBrush = true
		}
		if (!hasBrush || (brush.Flags&scene.BrushFlagMultiStop == 0 && brush.Color0[3] <= 0 && brush.Color1[3] <= 0)) && !hasBorder {
			return
		}
	} else {
		fill = gpu.ResolvePrimitiveColor(*p, params)
		if fill[3] <= 0 && !hasBorder {
			return
		}
	}

	hx := p.Bounds[2] * 0.5 * scale
	hy := p.Bounds[3] * 0.5 * scale
	cxLocal := p.Bounds[0]*scale + hx
	cyLocal := p.Bounds[1]*scale + hy
	radii := scaleArr4(p.UVOrRadii, scale)

	inHX := max(hx-(bl+br)*0.5, 0)
	inHY := max(hy-(bt+bb)*0.5, 0)
	inCX := cxLocal + (bl-br)*0.5
	inCY := cyLocal + (bt-bb)*0.5
	inRadii := [4]float32{
		max(radii[0]-min(bt, bl), 0),
		max(radii[1]-min(bt, br), 0),
		max(radii[2]-min(bb, br), 0),
		max(radii[3]-min(bb, bl), 0),
	}

	invScale := pl.invScale
	opacity := pl.layer.Opacity
	ox := r.target.originX
	is3D := pl.is3D
	for _, dr := range r.dirtyRects {
		area := bounds.Intersect(dr)
		if area.Empty() {
			continue
		}
		for py := area.Min.Y; py < area.Max.Y; py++ {
			fpy := float32(py) + 0.5
			row := r.target.rowAt(py)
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
				covOut := clamp01(0.5 - dist/aa)
				if covOut <= 0 {
					continue
				}

				if isGradient {
					if hasBrush {
						fill = evalBrushGradient(brush, stops, lx*invScale, ly*invScale)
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
				if hasBorder {
					if isBorderGrad {
						if hasBorderBrush {
							border = evalBrushGradient(borderBrush, stops, lx*invScale, ly*invScale)
							if border[3] > 0 {
								d := ignDither(px, py)
								border[0] = min(max(border[0]+d, 0), border[3])
								border[1] = min(max(border[1]+d, 0), border[3])
								border[2] = min(max(border[2]+d, 0), border[3])
							}
						} else {
							border = gpu.ColorF{}
						}
					}
					var covIn, wBorder, fillCov float32
					if isPerSide {
						if inHX > 0 && inHY > 0 {
							dIn, aaIn := pl.sdfBoxAA(lx, ly, fpx, fpy, inCX, inCY, inHX, inHY, inRadii, isSquircle)
							covIn = clamp01(0.5 - dIn/aaIn)
						}
						wBorder = max(covOut-covIn, 0)
						fillCov = covIn
					} else {
						if is3D {
							covIn = clamp01(0.5 - (dist+borderW)/aa)
						} else {
							covIn = clamp01(0.5 - (dist + borderW))
						}
						wBorder = max(covOut-covIn, 0)
						switch subStyle {
						case scene.BorderDouble:
							bw3 := borderW * (1.0 / 3.0)
							covOut1 := clamp01(0.5 - (dist+bw3)/aa)
							covIn2 := clamp01(0.5 - (dist+2.0*bw3)/aa)
							wBorder = max(covOut-covOut1, 0) + max(covIn2-covIn, 0)
							fillCov = clamp01(covOut - wBorder)
						case scene.BorderDashed, scene.BorderDotted:
							sArc := rectPerimeterArc(lx-cxLocal, ly-cyLocal, hx, hy)
							period := max(p.Extra[1]*scale, borderW*2.0)
							u := sArc + p.Extra[3]*scale
							cellC := (float32(math.Floor(float64(u/period))) + 0.5) * period
							dx := u - cellC
							if subStyle == scene.BorderDashed {
								dashW := period * 0.55
								if p.Extra[2] > 0 {
									dashW = min(p.Extra[2]*scale, period)
								}
								wBorder *= clamp01(0.5 - (abs32(dx)-dashW*0.5)/aa)
							} else {
								rDot := borderW * 0.5
								dy := dist + rDot
								dotCov := clamp01(0.5 - (float32(math.Hypot(float64(dx), float64(dy)))-rDot)/aa)
								wBorder = min(covOut, dotCov)
							}
							fillCov = clamp01(covOut - wBorder)
						default:
							fillCov = covIn
						}
					}
					sr = fill[0]*fillCov + border[0]*wBorder
					sg = fill[1]*fillCov + border[1]*wBorder
					sb = fill[2]*fillCov + border[2]*wBorder
					sa = fill[3]*fillCov + border[3]*wBorder
				} else {
					sr = fill[0] * covOut
					sg = fill[1] * covOut
					sb = fill[2] * covOut
					sa = fill[3] * covOut
				}
				blendOverPremul(row[(px-ox)*4:], sr*clipCov, sg*clipCov, sb*clipCov, sa*clipCov)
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
	ox := r.target.originX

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
			row := r.target.rowAt(py)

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
						dstSpan := row[(ix0-ox)*4 : (ix1-ox)*4]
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
				drawRectEdgesRange(row, ox, area.Min.X, area.Max.X, fpy, cxWorld, cyWorld, hx, hy, radii, fill, border, borderW, opacity)
			} else {
				if area.Min.X < innerX0 {
					drawRectEdgesRange(row, ox, area.Min.X, innerX0, fpy, cxWorld, cyWorld, hx, hy, radii, fill, border, borderW, opacity)
				}
				if innerX1 < area.Max.X {
					drawRectEdgesRange(row, ox, innerX1, area.Max.X, fpy, cxWorld, cyWorld, hx, hy, radii, fill, border, borderW, opacity)
				}
			}
		}
	}
}

func drawRectEdgesRange(
	row []byte,
	originX, xStart, xEnd int,
	fpy, cxWorld, cyWorld, hx, hy float32,
	radii [4]float32,
	fill, border gpu.ColorF,
	borderW, opacity float32,
) {
	hasBorder := borderW > 0
	dy := fpy - cyWorld
	absDy := abs32(dy)
	maxRad := min(hx, hy)
	var radL, radR float32
	if dy < 0 {
		radL = min(max(radii[0], 0), maxRad)
		radR = min(max(radii[1], 0), maxRad)
	} else {
		radL = min(max(radii[3], 0), maxRad)
		radR = min(max(radii[2], 0), maxRad)
	}
	fR := fill[0] * opacity
	fG := fill[1] * opacity
	fB := fill[2] * opacity
	fA := fill[3] * opacity
	opaqueFill := !hasBorder && fA >= 1
	uR, uG, uB := toUint8(fR), toUint8(fG), toUint8(fB)

	for px := xStart; px < xEnd; px++ {
		dx := float32(px) + 0.5 - cxWorld
		rad := radL
		if dx >= 0 {
			rad = radR
		}
		qx := abs32(dx) - hx + rad
		qy := absDy - hy + rad
		var dist float32
		if qx > 0 && qy > 0 {
			dist = float32(math.Sqrt(float64(qx*qx+qy*qy))) - rad
		} else {
			dist = max(qx, qy) - rad
		}
		if dist >= 0.5 {
			continue
		}
		dst := row[(px-originX)*4:]
		if !hasBorder {
			if dist <= -0.5 {
				if opaqueFill {
					_ = dst[3]
					dst[0] = uR
					dst[1] = uG
					dst[2] = uB
					dst[3] = 255
				} else {
					blendOverPremul(dst, fR, fG, fB, fA)
				}
				continue
			}
			covOut := 0.5 - dist
			blendOverPremul(dst, fR*covOut, fG*covOut, fB*covOut, fA*covOut)
			continue
		}
		covOut := min(0.5-dist, 1)
		covIn := clamp01(0.5 - (dist + borderW))
		wBorder := max(covOut-covIn, 0)
		sr := (fill[0]*covIn + border[0]*wBorder) * opacity
		sg := (fill[1]*covIn + border[1]*wBorder) * opacity
		sb := (fill[2]*covIn + border[2]*wBorder) * opacity
		sa := (fill[3]*covIn + border[3]*wBorder) * opacity
		blendOverPremul(dst, sr, sg, sb, sa)
	}
}
