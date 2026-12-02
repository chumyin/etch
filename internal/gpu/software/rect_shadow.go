package software

import (
	"image"
	"math"

	"github.com/ekesti/etch/gfx/gpu"
	"github.com/ekesti/etch/gfx/scene"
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

func srgbToLinear(c float32) float32 {
	c = clamp01(c)
	if c <= 0.04045 {
		return c * (1.0 / 12.92)
	}
	return float32(math.Pow(float64((c+0.055)*(1.0/1.055)), 2.4))
}

func linearToSRGB(c float32) float32 {
	c = clamp01(c)
	if c <= 0.0031308 {
		return c * 12.92
	}
	return 1.055*float32(math.Pow(float64(c), 1.0/2.4)) - 0.055
}

func signedCbrt(x float32) float32 {
	if x < 0 {
		return -float32(math.Pow(float64(-x), 1.0/3.0))
	}
	if x > 0 {
		return float32(math.Pow(float64(x), 1.0/3.0))
	}
	return 0
}

func linearSRGBToOKLab(r, g, b float32) (L, a, ob float32) {
	l := 0.4122214708*r + 0.5363325363*g + 0.0514459929*b
	m := 0.2119034982*r + 0.6806995451*g + 0.1073969566*b
	s := 0.0883024619*r + 0.2817188376*g + 0.6299787005*b
	l_ := signedCbrt(l)
	m_ := signedCbrt(m)
	s_ := signedCbrt(s)
	return 0.2104542553*l_ + 0.7936177850*m_ - 0.0040720468*s_,
		1.9779984951*l_ - 2.4285922050*m_ + 0.4505937099*s_,
		0.0259040371*l_ + 0.7827717662*m_ - 0.8086757660*s_
}

func oklabToLinearSRGB(L, a, ob float32) (r, g, b float32) {
	l_ := L + 0.3963377774*a + 0.2158037573*ob
	m_ := L - 0.1055613458*a - 0.0638541728*ob
	s_ := L - 0.0894841775*a - 1.2914855480*ob
	l := l_ * l_ * l_
	m := m_ * m_ * m_
	s := s_ * s_ * s_
	return +4.0767416621*l - 3.3077115913*m + 0.2309699292*s,
		-1.2684380046*l + 2.6097574011*m - 0.3413193965*s,
		-0.0041960863*l - 0.7034186147*m + 1.7076147010*s
}

func mixGradientColors(c0, c1 gpu.ColorF, frac float32, flags uint32) gpu.ColorF {
	if flags&(scene.BrushFlagInterpOKLab|scene.BrushFlagInterpLinear) == 0 {
		return gpu.ColorF{
			c0[0] + (c1[0]-c0[0])*frac,
			c0[1] + (c1[1]-c0[1])*frac,
			c0[2] + (c1[2]-c0[2])*frac,
			c0[3] + (c1[3]-c0[3])*frac,
		}
	}
	var r0, g0, b0, r1, g1, b1 float32
	if c0[3] > 1e-6 {
		invA0 := 1.0 / c0[3]
		r0, g0, b0 = c0[0]*invA0, c0[1]*invA0, c0[2]*invA0
	}
	if c1[3] > 1e-6 {
		invA1 := 1.0 / c1[3]
		r1, g1, b1 = c1[0]*invA1, c1[1]*invA1, c1[2]*invA1
	}
	lr0, lg0, lb0 := srgbToLinear(r0), srgbToLinear(g0), srgbToLinear(b0)
	lr1, lg1, lb1 := srgbToLinear(r1), srgbToLinear(g1), srgbToLinear(b1)
	var lr, lg, lb float32
	if flags&scene.BrushFlagInterpOKLab != 0 {
		L0, a0, ob0 := linearSRGBToOKLab(lr0, lg0, lb0)
		L1, a1, ob1 := linearSRGBToOKLab(lr1, lg1, lb1)
		lr, lg, lb = oklabToLinearSRGB(L0+(L1-L0)*frac, a0+(a1-a0)*frac, ob0+(ob1-ob0)*frac)
	} else {
		lr = lr0 + (lr1-lr0)*frac
		lg = lg0 + (lg1-lg0)*frac
		lb = lb0 + (lb1-lb0)*frac
	}
	sr, sg, sb := linearToSRGB(lr), linearToSRGB(lg), linearToSRGB(lb)
	a := c0[3] + (c1[3]-c0[3])*frac
	return gpu.ColorF{sr * a, sg * a, sb * a, a}
}

func applySpread(u float32, flags uint32) float32 {
	switch flags & scene.BrushFlagSpreadMask {
	case scene.BrushSpreadRepeat:
		return u - float32(math.Floor(float64(u)))
	case scene.BrushSpreadReflect:
		m := u - 2.0*float32(math.Floor(float64(u*0.5)))
		return 1.0 - float32(math.Abs(float64(m-1.0)))
	default:
		return clamp01(u)
	}
}

func evalBrushGradient(b scene.BrushGPU, stops []scene.GradientStopGPU, lx, ly float32) gpu.ColorF {
	var rawT float32
	switch b.Kind {
	case scene.BrushLinearGradient, scene.BrushStripes:
		dx := b.P1[0] - b.P0[0]
		dy := b.P1[1] - b.P0[1]
		denom := max(dx*dx+dy*dy, float32(1e-8))
		rawT = ((lx-b.P0[0])*dx + (ly-b.P0[1])*dy) / denom
	case scene.BrushRadialGradient:
		dist := float32(math.Hypot(float64(lx-b.P0[0]), float64(ly-b.P0[1])))
		r0, r1 := b.P1[0], b.P1[1]
		span := r1 - r0
		if math.Abs(float64(span)) > 1e-6 {
			rawT = (dist - r0) / span
		} else if dist >= r1 {
			rawT = 1
		}
	case scene.BrushConicGradient:
		dx, dy := lx-b.P0[0], ly-b.P0[1]
		var a float64
		if math.Abs(float64(dx)) >= 1e-6 || math.Abs(float64(dy)) >= 1e-6 {
			a = math.Atan2(float64(dy), float64(dx))
		}
		a -= float64(b.P1[0])
		const twoPi = 2.0 * math.Pi
		a = a - twoPi*math.Floor(a/twoPi)
		sweep := float64(b.P1[1])
		if sweep <= 1e-6 {
			sweep = twoPi
		}
		rawT = float32(a / sweep)
	default:
		return gpu.ColorF(b.Color0)
	}

	u := rawT
	if b.Kind != scene.BrushStripes {
		s0, s1 := b.Stops[0], b.Stops[1]
		if s0 == 0 && s1 == 0 {
			s1 = 1
		}
		span := s1 - s0
		if math.Abs(float64(span)) > 1e-6 {
			u = (rawT - s0) / span
		} else if rawT >= s1 {
			u = 1
		} else {
			u = 0
		}
	}
	t := applySpread(u, b.Flags)

	if b.Flags&scene.BrushFlagMultiStop != 0 {
		off := int((b.Flags >> 8) & 0xFFFF)
		cnt := int((b.Flags >> 24) & 0xFF)
		if cnt >= 2 && off >= 0 && off+cnt <= len(stops) {
			ramp := stops[off : off+cnt]
			if t <= ramp[0].Offset {
				return gpu.ColorF(ramp[0].Color)
			}
			for k := 1; k < len(ramp); k++ {
				if t <= ramp[k].Offset {
					span := ramp[k].Offset - ramp[k-1].Offset
					f := float32(1)
					if span > 1e-6 {
						f = clamp01((t - ramp[k-1].Offset) / span)
					}
					return mixGradientColors(gpu.ColorF(ramp[k-1].Color), gpu.ColorF(ramp[k].Color), f, b.Flags)
				}
			}
			return gpu.ColorF(ramp[len(ramp)-1].Color)
		}
	}

	if b.Kind == scene.BrushStripes {
		duty := b.Stops[0]
		if duty <= 0 || duty >= 1 {
			duty = 0.5
		}
		if t < duty {
			return gpu.ColorF(b.Color0)
		}
		return gpu.ColorF(b.Color1)
	}
	return mixGradientColors(gpu.ColorF(b.Color0), gpu.ColorF(b.Color1), t, b.Flags)
}

func rectPerimeterArc(dx, dy, hx, hy float32) float32 {
	if abs32(dy)*hx >= abs32(dx)*hy {
		if dy < 0 {
			return dx + hx
		}
		return 2*hx + 2*hy + (hx - dx)
	}
	if dx >= 0 {
		return 2*hx + (dy + hy)
	}
	return 4*hx + 2*hy + (hy - dy)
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
		bt = max(p.Extra[0]*scale, 0)
		br = max(p.Extra[1]*scale, 0)
		bb = max(p.Extra[2]*scale, 0)
		bl = max(p.Extra[3]*scale, 0)
		if isHairline {
			if p.Extra[0] > 0 && bt < 1 {
				bt = 1
			}
			if p.Extra[1] > 0 && br < 1 {
				br = 1
			}
			if p.Extra[2] > 0 && bb < 1 {
				bb = 1
			}
			if p.Extra[3] > 0 && bl < 1 {
				bl = 1
			}
		}
	} else {
		borderW = p.Extra[0] * scale
		if isHairline && p.Extra[0] > 0 && borderW < 1 {
			borderW = 1
		}
		if borderW < 0 {
			borderW = 0
		}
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

func (r *Renderer) drawShadow(p *scene.Primitive, pl *preparedLayer, params []scene.ParamEntry, scale float32) {
	isInset := p.Flags&scene.PrimFlagInsetShadow != 0
	isSquircle := p.Flags&scene.PrimFlagSquircle != 0
	blurPx := max(p.Extra[0]*scale, 0)
	spreadPx := p.Extra[1] * scale
	var expandPx float32 = 1
	if !isInset {
		expandPx = 3*blurPx + max(spreadPx, 0) + 1
	}

	bounds := primitivePixelBounds(p, pl, scale, expandPx)
	if bounds.Empty() || bounds.Intersect(r.damageUnion).Empty() {
		return
	}

	col := gpu.ResolvePrimitiveColor(*p, params)
	if col[3] <= 0 {
		return
	}

	boxHX := p.Bounds[2] * 0.5 * scale
	boxHY := p.Bounds[3] * 0.5 * scale
	boxRadii := scaleArr4(p.UVOrRadii, scale)

	if !isInset && !isSquircle && pl.axisAligned && pl.clipTier <= scene.ClipScissor && !pl.hasClipChain {
		hx := max(boxHX+spreadPx, 0)
		hy := max(boxHY+spreadPx, 0)
		if hx > 0 && hy > 0 {
			radii := [4]float32{
				max(boxRadii[0]+spreadPx, 0),
				max(boxRadii[1]+spreadPx, 0),
				max(boxRadii[2]+spreadPx, 0),
				max(boxRadii[3]+spreadPx, 0),
			}
			r.drawShadowAxisAligned(p, pl, col, blurPx, scale, bounds, hx, hy, radii)
			return
		}
	}

	cxLocal := p.Bounds[0]*scale + boxHX
	cyLocal := p.Bounds[1]*scale + boxHY
	opacity := pl.layer.Opacity
	ox := r.target.originX

	var inHX, inHY, offX, offY float32
	var sRadii [4]float32
	if isInset {
		inHX = max(boxHX-spreadPx, 0)
		inHY = max(boxHY-spreadPx, 0)
		offX = p.Extra[2] * scale
		offY = p.Extra[3] * scale
		sRadii = [4]float32{
			max(boxRadii[0]-spreadPx, 0),
			max(boxRadii[1]-spreadPx, 0),
			max(boxRadii[2]-spreadPx, 0),
			max(boxRadii[3]-spreadPx, 0),
		}
	} else {
		inHX = max(boxHX+spreadPx, 0)
		inHY = max(boxHY+spreadPx, 0)
		sRadii = [4]float32{
			max(boxRadii[0]+spreadPx, 0),
			max(boxRadii[1]+spreadPx, 0),
			max(boxRadii[2]+spreadPx, 0),
			max(boxRadii[3]+spreadPx, 0),
		}
	}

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
				var cov float32
				if isInset {
					dOut, aaOut := pl.sdfBoxAA(lx, ly, fpx, fpy, cxLocal, cyLocal, boxHX, boxHY, boxRadii, isSquircle)
					covOut := clamp01(0.5 - dOut/aaOut)
					if covOut <= 0 {
						continue
					}
					dIn := max(boxHX, boxHY)
					if inHX > 0 && inHY > 0 {
						dIn = sdBox(lx-(cxLocal+offX), ly-(cyLocal+offY), inHX, inHY, sRadii, isSquircle)
					}
					cov = covOut * evalShadowCov(-dIn, blurPx)
				} else {
					d := sdBox(lx-cxLocal, ly-cyLocal, inHX, inHY, sRadii, isSquircle)
					cov = evalShadowCov(d, blurPx)
				}
				if cov <= 0 {
					continue
				}
				m := cov * clipCov
				blendOverPremul(row[(px-ox)*4:], col[0]*m, col[1]*m, col[2]*m, col[3]*m)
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
	ox := r.target.originX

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
			row := r.target.rowAt(py)

			if hasMidBand && py >= midBandY0 && py < midBandY1 {
				for i, m := range leftCov {
					if m > 0 {
						px := area.Min.X + i
						blendOverPremul(row[(px-ox)*4:], col[0]*m, col[1]*m, col[2]*m, col[3]*m)
					}
				}
				if solidX0 < solidX1 {
					blendSpanPremulRGBA(row[(solidX0-ox)*4:(solidX1-ox)*4], col[0]*opacity, col[1]*opacity, col[2]*opacity, col[3]*opacity)
				}
				for i, m := range rightCov {
					if m > 0 {
						px := rightStart + i
						blendOverPremul(row[(px-ox)*4:], col[0]*m, col[1]*m, col[2]*m, col[3]*m)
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
					blendSpanPremulRGBA(row[(ix0-ox)*4:(ix1-ox)*4], col[0]*m, col[1]*m, col[2]*m, col[3]*m)
				}
				if area.Min.X < ix0 {
					drawShadowCornersRange(row, ox, area.Min.X, ix0, fpy, cxWorld, cyWorld, hx, hy, radii, blurPx, opacity, col)
				}
				if ix1 < area.Max.X {
					drawShadowCornersRange(row, ox, ix1, area.Max.X, fpy, cxWorld, cyWorld, hx, hy, radii, blurPx, opacity, col)
				}
			} else {
				drawShadowCornersRange(row, ox, area.Min.X, area.Max.X, fpy, cxWorld, cyWorld, hx, hy, radii, blurPx, opacity, col)
			}
		}
	}
}

func drawShadowCornersRange(
	row []byte,
	originX, xStart, xEnd int,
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
		blendOverPremul(row[(px-originX)*4:], col[0]*m, col[1]*m, col[2]*m, col[3]*m)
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

	opacity := pl.layer.Opacity
	ox := r.target.originX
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
				cov := evalDecorationCov(lx-px0, ly-cy, bwPx, hy, pattern, p.Extra, scale)
				if cov <= 0 {
					continue
				}
				m := cov * clipCov
				blendOverPremul(row[(px-ox)*4:], col[0]*m, col[1]*m, col[2]*m, col[3]*m)
			}
		}
	}
}
