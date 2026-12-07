// Package binding implements L1's zero-allocation GPU binding tables, Oklab
// color mixing, theme palettes, declarative interaction Looks, Tier-2 range-mapped
// links, and flat ScopeID dirty bitsets without closure signal graphs.
package binding

import "math"

// MixSpace selects the perceptual or linear space used to blend colors.
type MixSpace uint8

const (
	// MixOklab interpolates un-premultiplied colors in Oklab for uniform lightness
	// and hue preservation, avoiding muddy dark midpoints.
	MixOklab MixSpace = iota
	// MixLinear interpolates in linearized sRGB.
	MixLinear
	// MixSRGB interpolates premultiplied sRGB channels directly.
	MixSRGB
)

// PremulRGBA returns a premultiplied RGBA [4]float32 from straight [0..1] RGBA.
func PremulRGBA(r, g, b, a float32) [4]float32 {
	a = clamp01f(a)
	return [4]float32{clamp01f(r) * a, clamp01f(g) * a, clamp01f(b) * a, a}
}

// MixPremul blends two premultiplied sRGB colors c0 -> c1 at t in [0, 1].
func MixPremul(space MixSpace, c0, c1 [4]float32, t float32) [4]float32 {
	if !(t > 0) {
		return c0
	}
	if t >= 1 {
		return c1
	}
	if c0 == c1 {
		return c0
	}
	switch space {
	case MixSRGB:
		return [4]float32{
			clamp01f(c0[0] + (c1[0]-c0[0])*t),
			clamp01f(c0[1] + (c1[1]-c0[1])*t),
			clamp01f(c0[2] + (c1[2]-c0[2])*t),
			clamp01f(c0[3] + (c1[3]-c0[3])*t),
		}
	case MixLinear:
		return mixLinear(c0, c1, t)
	default:
		return mixOklab(c0, c1, t)
	}
}

func mixLinear(c0, c1 [4]float32, t float32) [4]float32 {
	a0, a1 := clamp01f(c0[3]), clamp01f(c1[3])
	a := a0 + (a1-a0)*t
	if a <= 1e-5 {
		return [4]float32{}
	}
	var lr0, lg0, lb0, lr1, lg1, lb1 float32
	if a0 > 1e-5 {
		inv := 1 / a0
		lr0 = srgbToLinear(c0[0] * inv)
		lg0 = srgbToLinear(c0[1] * inv)
		lb0 = srgbToLinear(c0[2] * inv)
	}
	if a1 > 1e-5 {
		inv := 1 / a1
		lr1 = srgbToLinear(c1[0] * inv)
		lg1 = srgbToLinear(c1[1] * inv)
		lb1 = srgbToLinear(c1[2] * inv)
	}
	if a0 <= 1e-5 {
		lr0, lg0, lb0 = lr1, lg1, lb1
	} else if a1 <= 1e-5 {
		lr1, lg1, lb1 = lr0, lg0, lb0
	}
	tCol := clamp01f((t * a1) / a)
	r := linearToSRGB(lr0 + (lr1-lr0)*tCol)
	g := linearToSRGB(lg0 + (lg1-lg0)*tCol)
	b := linearToSRGB(lb0 + (lb1-lb0)*tCol)
	return [4]float32{clamp01f(r) * a, clamp01f(g) * a, clamp01f(b) * a, a}
}

func mixOklab(c0, c1 [4]float32, t float32) [4]float32 {
	a0, a1 := clamp01f(c0[3]), clamp01f(c1[3])
	a := a0 + (a1-a0)*t
	if a <= 1e-5 {
		return [4]float32{}
	}
	var l0, oa0, ob0, l1, oa1, ob1 float32
	if a0 > 1e-5 {
		inv := 1 / a0
		l0, oa0, ob0 = linearToOklab(srgbToLinear(c0[0]*inv), srgbToLinear(c0[1]*inv), srgbToLinear(c0[2]*inv))
	}
	if a1 > 1e-5 {
		inv := 1 / a1
		l1, oa1, ob1 = linearToOklab(srgbToLinear(c1[0]*inv), srgbToLinear(c1[1]*inv), srgbToLinear(c1[2]*inv))
	}
	if a0 <= 1e-5 {
		l0, oa0, ob0 = l1, oa1, ob1
	} else if a1 <= 1e-5 {
		l1, oa1, ob1 = l0, oa0, ob0
	}
	tCol := clamp01f((t * a1) / a)
	L := l0 + (l1-l0)*tCol
	oa := oa0 + (oa1-oa0)*tCol
	ob := ob0 + (ob1-ob0)*tCol
	lr, lg, lb := oklabToLinear(L, oa, ob)
	r := clamp01f(linearToSRGB(lr))
	g := clamp01f(linearToSRGB(lg))
	b := clamp01f(linearToSRGB(lb))
	return [4]float32{r * a, g * a, b * a, a}
}

func clamp01f(v float32) float32 {
	if !(v >= 0) {
		return 0
	}
	if v > 1 {
		return 1
	}
	return v
}

func srgbToLinear(c float32) float32 {
	c = clamp01f(c)
	if c <= 0.04045 {
		return c / 12.92
	}
	return float32(math.Pow(float64(c+0.055)/1.055, 2.4))
}

func linearToSRGB(c float32) float32 {
	c = clamp01f(c)
	if c <= 0.0031308 {
		return c * 12.92
	}
	return 1.055*float32(math.Pow(float64(c), 1.0/2.4)) - 0.055
}

func linearToOklab(r, g, b float32) (L, a, ob float32) {
	l := float32(math.Cbrt(float64(0.4122214708*r + 0.5363325363*g + 0.0514459929*b)))
	m := float32(math.Cbrt(float64(0.2119034982*r + 0.6806995451*g + 0.1073969566*b)))
	s := float32(math.Cbrt(float64(0.0883024619*r + 0.2817188376*g + 0.6299787005*b)))

	L = 0.2104542553*l + 0.7936177850*m - 0.0040720468*s
	a = 1.9779984951*l - 2.4285922050*m + 0.4505937099*s
	ob = 0.0259040371*l + 0.7827717662*m - 0.8086757660*s
	return L, a, ob
}

func oklabToLinear(L, a, ob float32) (r, g, b float32) {
	l := L + 0.3963377774*a + 0.2158037573*ob
	m := L - 0.1055613458*a - 0.0638541728*ob
	s := L - 0.0894841775*a - 1.2914855480*ob

	l3 := l * l * l
	m3 := m * m * m
	s3 := s * s * s

	r = +4.0767416621*l3 - 3.3077115913*m3 + 0.2309699292*s3
	g = -1.2684380046*l3 + 2.6097574011*m3 - 0.3413193965*s3
	b = -0.0041960863*l3 - 0.7034186147*m3 + 1.7076147010*s3
	return r, g, b
}
