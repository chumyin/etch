package software

import (
	"math"

	"github.com/ekesti/etch/gfx/gpu"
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
	a := c0[3] + (c1[3]-c0[3])*frac
	if a <= 1e-6 {
		return gpu.ColorF{}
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
	if c0[3] <= 1e-6 {
		r0, g0, b0 = r1, g1, b1
	} else if c1[3] <= 1e-6 {
		r1, g1, b1 = r0, g0, b0
	}
	tCol := clamp01((frac * c1[3]) / a)
	lr0, lg0, lb0 := srgbToLinear(r0), srgbToLinear(g0), srgbToLinear(b0)
	lr1, lg1, lb1 := srgbToLinear(r1), srgbToLinear(g1), srgbToLinear(b1)
	var lr, lg, lb float32
	if flags&scene.BrushFlagInterpOKLab != 0 {
		L0, a0, ob0 := linearSRGBToOKLab(lr0, lg0, lb0)
		L1, a1, ob1 := linearSRGBToOKLab(lr1, lg1, lb1)
		lr, lg, lb = oklabToLinearSRGB(L0+(L1-L0)*tCol, a0+(a1-a0)*tCol, ob0+(ob1-ob0)*tCol)
	} else {
		lr = lr0 + (lr1-lr0)*tCol
		lg = lg0 + (lg1-lg0)*tCol
		lb = lb0 + (lb1-lb0)*tCol
	}
	sr, sg, sb := linearToSRGB(lr), linearToSRGB(lg), linearToSRGB(lb)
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
