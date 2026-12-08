package software

import (
	"math"

	"github.com/ekesti/etch/gfx/scene"
)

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
	return float32(math.Pow(float64(x), 1.0/3.0))
}

func oklabToPremulSRGB(L, a, ob, alpha float32) [4]float32 {
	l_, m_, s_ := L+0.3963377774*a+0.2158037573*ob, L-0.1055613458*a-0.0638541728*ob, L-0.0894841775*a-1.2914855480*ob
	l, m, s := l_*l_*l_, m_*m_*m_, s_*s_*s_
	sr := linearToSRGB(clamp01(+4.0767416621*l - 3.3077115913*m + 0.2309699292*s))
	sg := linearToSRGB(clamp01(-1.2684380046*l + 2.6097574011*m - 0.3413193965*s))
	sb := linearToSRGB(clamp01(-0.0041960863*l - 0.7034186147*m + 1.7076147010*s))
	return [4]float32{sr * alpha, sg * alpha, sb * alpha, alpha}
}

func mixGradientColors(c0, c1 [4]float32, frac float32, oklab, linear bool) [4]float32 {
	if !oklab && !linear {
		return [4]float32{c0[0] + (c1[0]-c0[0])*frac, c0[1] + (c1[1]-c0[1])*frac, c0[2] + (c1[2]-c0[2])*frac, c0[3] + (c1[3]-c0[3])*frac}
	}
	a := c0[3] + (c1[3]-c0[3])*frac
	if a <= 1e-6 {
		return [4]float32{}
	}
	var r0, g0, b0, r1, g1, b1 float32
	if c0[3] > 1e-6 {
		inv := 1.0 / c0[3]
		r0, g0, b0 = c0[0]*inv, c0[1]*inv, c0[2]*inv
	}
	if c1[3] > 1e-6 {
		inv := 1.0 / c1[3]
		r1, g1, b1 = c1[0]*inv, c1[1]*inv, c1[2]*inv
	}
	if c0[3] <= 1e-6 {
		r0, g0, b0 = r1, g1, b1
	} else if c1[3] <= 1e-6 {
		r1, g1, b1 = r0, g0, b0
	}
	tCol := clamp01((frac * c1[3]) / a)
	lr0, lg0, lb0 := srgbToLinear(r0), srgbToLinear(g0), srgbToLinear(b0)
	lr1, lg1, lb1 := srgbToLinear(r1), srgbToLinear(g1), srgbToLinear(b1)
	if oklab {
		toLab := func(r, g, b float32) (float32, float32, float32) {
			l, m, s := signedCbrt(0.4122214708*r+0.5363325363*g+0.0514459929*b), signedCbrt(0.2119034982*r+0.6806995451*g+0.1073969566*b), signedCbrt(0.0883024619*r+0.2817188376*g+0.6299787005*b)
			return 0.2104542553*l + 0.7936177850*m - 0.0040720468*s, 1.9779984951*l - 2.4285922050*m + 0.4505937099*s, 0.0259040371*l + 0.7827717662*m - 0.8086757660*s
		}
		L0, a0, b0l := toLab(lr0, lg0, lb0)
		L1, a1, b1l := toLab(lr1, lg1, lb1)
		return oklabToPremulSRGB(L0+(L1-L0)*tCol, a0+(a1-a0)*tCol, b0l+(b1l-b0l)*tCol, a)
	}
	return [4]float32{linearToSRGB(lr0+(lr1-lr0)*tCol) * a, linearToSRGB(lg0+(lg1-lg0)*tCol) * a, linearToSRGB(lb0+(lb1-lb0)*tCol) * a, a}
}

func evalGradStops(t float32, stops []scene.GradientStopGPU, isOklab bool) [4]float32 {
	x, prev := clamp01(t), stops[0]
	c := prev.Color
	if x > prev.Offset && len(stops) > 1 {
		c = stops[len(stops)-1].Color
		for i := 1; i < len(stops); i++ {
			if cur := stops[i]; x <= cur.Offset {
				u := clamp01((x - prev.Offset) / max(cur.Offset-prev.Offset, 1e-5))
				c = [4]float32{prev.Color[0] + (cur.Color[0]-prev.Color[0])*u, prev.Color[1] + (cur.Color[1]-prev.Color[1])*u, prev.Color[2] + (cur.Color[2]-prev.Color[2])*u, prev.Color[3] + (cur.Color[3]-prev.Color[3])*u}
				break
			} else {
				prev = cur
			}
		}
	}
	if !isOklab {
		return c
	}
	return oklabToPremulSRGB(c[0], c[1], c[2], c[3])
}

func evalBrushGradient(b scene.BrushGPU, stops []scene.GradientStopGPU, lx, ly float32) [4]float32 {
	var rawT float32
	switch b.Kind {
	case scene.BrushLinearGradient, scene.BrushStripes:
		dx, dy := b.P1[0]-b.P0[0], b.P1[1]-b.P0[1]
		rawT = ((lx-b.P0[0])*dx + (ly-b.P0[1])*dy) / max(dx*dx+dy*dy, 1e-8)
	case scene.BrushRadialGradient:
		dist, r0, r1 := float32(math.Hypot(float64(lx-b.P0[0]), float64(ly-b.P0[1]))), b.P1[0], b.P1[1]
		if span := r1 - r0; abs32(span) > 1e-6 {
			rawT = (dist - r0) / span
		} else if dist >= r1 {
			rawT = 1
		}
	case scene.BrushConicGradient:
		dx, dy := lx-b.P0[0], ly-b.P0[1]
		a := math.Atan2(float64(dy), float64(dx)) - float64(b.P1[0])
		const twoPi = 2.0 * math.Pi
		a -= twoPi * math.Floor(a/twoPi)
		sweep := float64(b.P1[1])
		if sweep <= 1e-6 {
			sweep = twoPi
		}
		rawT = float32(a / sweep)
	default:
		return b.Color0
	}
	u := rawT
	if b.Kind != scene.BrushStripes {
		s0, s1 := b.Stops[0], b.Stops[1]
		if s0 == 0 && s1 == 0 {
			s1 = 1
		}
		if span := s1 - s0; abs32(span) > 1e-6 {
			u = (rawT - s0) / span
		} else if rawT >= s1 {
			u = 1
		} else {
			u = 0
		}
	}
	t := clamp01(u)
	switch b.Flags & scene.BrushFlagSpreadMask {
	case scene.BrushSpreadRepeat:
		t = u - float32(math.Floor(float64(u)))
	case scene.BrushSpreadReflect:
		t = 1.0 - abs32(u-2.0*float32(math.Floor(float64(u*0.5)))-1.0)
	}
	if b.Flags&scene.BrushFlagMultiStop != 0 {
		if off, cnt := int((b.Flags>>8)&0xFFFF), int((b.Flags>>24)&0xFF); cnt >= 1 && off >= 0 && off+cnt <= len(stops) {
			return evalGradStops(t, stops[off:off+cnt], b.Flags&scene.BrushFlagInterpOKLab != 0)
		}
	}
	if b.Kind == scene.BrushStripes {
		if duty := b.Stops[0]; (duty > 0 && duty < 1 && t < duty) || (duty <= 0 || duty >= 1) && t < 0.5 {
			return b.Color0
		}
		return b.Color1
	}
	return mixGradientColors(b.Color0, b.Color1, t, b.Flags&scene.BrushFlagInterpOKLab != 0, b.Flags&scene.BrushFlagInterpLinear != 0)
}

func (r *Renderer) drawGradient(sc *scene.GPUScene, tgt *renderTarget, it scene.Item, xf scene.TransformGPU, flags scene.ItemFlags, paramID scene.ParamID, zB, scale float32) {
	bounds := itemPixelBounds(it, xf, 1.5*xf.InvScaleMax, scale, tgt.rect())
	if bounds.Empty() {
		return
	}
	useBrush := flags&scene.FlagParamColor == 0 && paramID > 0 && int(paramID) < len(sc.Brushes)
	var brush scene.BrushGPU
	if useBrush {
		brush = sc.Brushes[paramID]
	}
	isOklab, isRadial, isConic := flags&scene.FlagGradOklab != 0, flags&scene.FlagGradRadial != 0, flags&scene.FlagGradConic != 0
	stopStart, stopCount := math.Float32bits(it.Color0[0]), math.Float32bits(it.Color0[1])
	hasInlineStops := flags&scene.FlagGradMultiStop != 0 && stopCount > 0 && uint64(stopStart)+uint64(stopCount) <= uint64(len(sc.GradStops))
	pxScale, invScale := scale/max(xf.InvScaleMax, 1e-4), 1.0/scale
	invW, invH, ox := 1.0/max(it.Geom[2], 1.0), 1.0/max(it.Geom[3], 1.0), tgt.originX

	for py := bounds.Min.Y; py < bounds.Max.Y; py++ {
		row := tgt.rowAt(py)
		for px := bounds.Min.X; px < bounds.Max.X; px++ {
			lx, ly, clipCov, ok := evalPixelClipAndLocal(sc, tgt, xf, it.ClipIdx, zB, px, py, invScale, scale)
			if !ok {
				continue
			}
			cov := clamp01(0.5-evalItemBoxSDF(it, flags, lx, ly)*pxScale) * clipCov
			if cov <= 0 {
				continue
			}
			var gc [4]float32
			if useBrush {
				gc = evalBrushGradient(brush, sc.GradStops, lx, ly)
			} else {
				rx, ry := (lx-it.Geom[0])*invW, (ly-it.Geom[1])*invH
				t := clamp01(rx*0.65 + ry*0.35)
				if isRadial {
					t = float32(math.Hypot(float64((rx-0.5)*2.0), float64((ry-0.5)*2.0)))
				} else if isConic {
					t = float32((math.Atan2(float64(ry-0.5), float64(rx-0.5)) + math.Pi) * (0.5 / math.Pi))
				}
				if hasInlineStops {
					gc = evalGradStops(t, sc.GradStops[stopStart:stopStart+stopCount], isOklab)
				} else {
					gc = mixGradientColors(it.Color0, it.Param, clamp01(t), isOklab, false)
				}
			}
			if sr, sg, sb, sa := gc[0]*cov, gc[1]*cov, gc[2]*cov, gc[3]*cov; sa > 0 || sr > 0 || sg > 0 || sb > 0 {
				blendOverPremul(row[(px-ox)*4:], sr, sg, sb, sa)
				tgt.depth[tgt.depthIndex(px, py)] = zB
			}
		}
	}
}
