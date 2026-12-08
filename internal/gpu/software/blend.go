package software

import (
	"encoding/binary"
	"image"
	"math"

	"github.com/ekesti/etch/gfx/atlas"
	"github.com/ekesti/etch/gfx/gpu"
	"github.com/ekesti/etch/gfx/scene"
	"github.com/ekesti/etch/internal/os/driver"
)

const inv255 = float32(1.0 / 255.0)


func fillSpanOpaqueRGBA(dst []byte, r, g, b uint8) {
	n := len(dst) / 4
	if n <= 0 {
		return
	}
	dst = dst[:n*4]
	px := uint32(r) | uint32(g)<<8 | uint32(b)<<16 | 0xFF000000
	px64 := uint64(px) | uint64(px)<<32

	if len(dst) <= 64 {
		off := 0
		for ; off+8 <= len(dst); off += 8 {
			binary.LittleEndian.PutUint64(dst[off:], px64)
		}
		if off < len(dst) {
			binary.LittleEndian.PutUint32(dst[off:], px)
		}
		return
	}

	_ = dst[31]
	binary.LittleEndian.PutUint64(dst[0:], px64)
	binary.LittleEndian.PutUint64(dst[8:], px64)
	binary.LittleEndian.PutUint64(dst[16:], px64)
	binary.LittleEndian.PutUint64(dst[24:], px64)
	filled := 32
	for filled < len(dst) {
		filled += copy(dst[filled:], dst[:filled])
	}
}

func blendSpanPremulRGBA(dst []byte, sr, sg, sb, sa float32) {
	if sa <= 0 && sr <= 0 && sg <= 0 && sb <= 0 {
		return
	}
	if sa >= 1 {
		fillSpanOpaqueRGBA(dst, toUint8(sr), toUint8(sg), toUint8(sb))
		return
	}
	blendSpanPremulRGBAFrom(dst, dst, sr, sg, sb, sa)
}

func blendSpanPremulRGBAFrom(dst, src []byte, sr, sg, sb, sa float32) {
	n := len(dst) / 4
	if n <= 0 {
		return
	}
	dst = dst[:n*4]
	src = src[:n*4]
	_ = dst[len(dst)-1]
	_ = src[len(src)-1]

	invAFix := uint32(clamp01(1.0-sa)*65536.0 + 0.5)
	srFix := uint32(clamp01(sr)*255.0*65536.0 + 32768.0)
	sgFix := uint32(clamp01(sg)*255.0*65536.0 + 32768.0)
	sbFix := uint32(clamp01(sb)*255.0*65536.0 + 32768.0)
	saFix := uint32(clamp01(sa)*255.0*65536.0 + 32768.0)

	for off := 0; off < len(dst); off += 4 {
		r := min((uint32(src[off+0])*invAFix+srFix)>>16, 255)
		g := min((uint32(src[off+1])*invAFix+sgFix)>>16, 255)
		b := min((uint32(src[off+2])*invAFix+sbFix)>>16, 255)
		a := min((uint32(src[off+3])*invAFix+saFix)>>16, 255)
		dst[off+0] = uint8(r)
		dst[off+1] = uint8(g)
		dst[off+2] = uint8(b)
		dst[off+3] = uint8(a)
	}
}

func blendOverPremul(dst []byte, sr, sg, sb, sa float32) {
	if sa <= 0 && sr <= 0 && sg <= 0 && sb <= 0 {
		return
	}
	if sa >= 1 {
		dst[0] = toUint8(sr)
		dst[1] = toUint8(sg)
		dst[2] = toUint8(sb)
		dst[3] = 255
		return
	}
	_ = dst[3]
	invAFix := uint32(clamp01(1.0-sa)*65536.0 + 0.5)
	srFix := uint32(clamp01(sr)*255.0*65536.0 + 32768.0)
	sgFix := uint32(clamp01(sg)*255.0*65536.0 + 32768.0)
	sbFix := uint32(clamp01(sb)*255.0*65536.0 + 32768.0)
	saFix := uint32(clamp01(sa)*255.0*65536.0 + 32768.0)

	r := min((uint32(dst[0])*invAFix+srFix)>>16, 255)
	g := min((uint32(dst[1])*invAFix+sgFix)>>16, 255)
	b := min((uint32(dst[2])*invAFix+sbFix)>>16, 255)
	a := min((uint32(dst[3])*invAFix+saFix)>>16, 255)
	dst[0] = uint8(r)
	dst[1] = uint8(g)
	dst[2] = uint8(b)
	dst[3] = uint8(a)
}


func transformPt(t [6]float32, x, y float32) (float32, float32) {
	return t[0]*x + t[2]*y + t[4], t[1]*x + t[3]*y + t[5]
}

func invertTransformPx(t [6]float32, scale float32) ([6]float32, bool) {
	a, b, c, d, tx, ty := t[0], t[1], t[2], t[3], t[4]*scale, t[5]*scale
	det := a*d - b*c
	if det == 0 {
		return [6]float32{}, false
	}
	invDet := 1.0 / det
	ia := d * invDet
	ib := -b * invDet
	ic := -c * invDet
	id := a * invDet
	itx := -(ia*tx + ic*ty)
	ity := -(ib*tx + id*ty)
	return [6]float32{ia, ib, ic, id, itx, ity}, true
}

func scaleArr4(v [4]float32, s float32) [4]float32 {
	return [4]float32{v[0] * s, v[1] * s, v[2] * s, v[3] * s}
}

func selectClampedCornerRadius(px, py, hx, hy float32, r [4]float32) float32 {
	var rad float32
	if px >= 0 {
		if py < 0 {
			rad = r[1] // top-right
		} else {
			rad = r[2] // bottom-right
		}
	} else {
		if py < 0 {
			rad = r[0] // top-left
		} else {
			rad = r[3] // bottom-left
		}
	}
	maxR := min(hx, hy)
	if rad > maxR {
		rad = maxR
	}
	if rad < 0 {
		rad = 0
	}
	return rad
}

func sdBevelBox(px, py, hx, hy float32, r [4]float32) float32 {
	rad := selectClampedCornerRadius(px, py, hx, hy, r)
	ax := abs32(px) - hx
	ay := abs32(py) - hy
	if rad <= 1e-4 {
		mx := max(ax, 0)
		my := max(ay, 0)
		return float32(math.Sqrt(float64(mx*mx+my*my))) + min(max(ax, ay), 0)
	}
	qx := ax + rad
	qy := ay + rad
	if ax <= 0 && ay <= 0 && qx+qy <= rad {
		const invSqrt2 = float32(0.70710678)
		return max(max(ax, ay), (qx+qy-rad)*invSqrt2)
	}
	if qx <= 0 || qy <= 0 {
		mx := max(ax, 0)
		my := max(ay, 0)
		return float32(math.Sqrt(float64(mx*mx+my*my)))
	}
	t := clamp01((qx - qy + rad) / (2.0 * rad))
	dx := qx - t*rad
	dy := qy - (1.0-t)*rad
	return float32(math.Sqrt(float64(dx*dx + dy*dy)))
}

func sdBox(px, py, hx, hy float32, r [4]float32, cs uint8) float32 {
	switch cs {
	case cornerCircular:
		return sdRoundedBox(px, py, hx, hy, r)
	case cornerBevel:
		return sdBevelBox(px, py, hx, hy, r)
	}
	rad := selectClampedCornerRadius(px, py, hx, hy, r)
	qx := abs32(px) - hx + rad
	qy := abs32(py) - hy + rad
	if qx > 0 && qy > 0 {
		if rad <= 1e-4 {
			return float32(math.Sqrt(float64(qx*qx+qy*qy))) - rad
		}
		ux := float64(qx / rad)
		uy := float64(qy / rad)
		u2x := ux * ux
		u2y := uy * uy
		s4 := u2x*u2x + u2y*u2y
		if s4 <= 1e-12 {
			return -rad
		}
		g := math.Pow(s4, -0.75) * math.Sqrt(u2x*u2x*u2x+u2y*u2y*u2y)
		if g < 1e-4 {
			g = 1e-4
		}
		return float32(((math.Pow(s4, 0.25) - 1.0) * float64(rad)) / g)
	}
	return max(qx, qy) - rad
}

func sdRoundedBox(px, py, hx, hy float32, r [4]float32) float32 {
	rad := selectClampedCornerRadius(px, py, hx, hy, r)
	qx := abs32(px) - hx + rad
	qy := abs32(py) - hy + rad
	if qx > 0 && qy > 0 {
		return float32(math.Sqrt(float64(qx*qx+qy*qy))) - rad
	}
	return max(qx, qy) - rad
}

// sdPerSideInnerBox evaluates the inner padding-edge SDF for a per-side rounded
// border using CSS elliptical inner corners (max(R-bx, 0), max(R-by, 0)).
func sdPerSideInnerBox(
	px, py, inHX, inHY, outerHX, outerHY float32,
	outerR [4]float32,
	bt, br, bb, bl float32,
	cs uint8,
) float32 {
	bx := bl
	if px >= 0 {
		bx = br
	}
	by := bb
	if py < 0 {
		by = bt
	}
	r := selectClampedCornerRadius(px, py, outerHX, outerHY, outerR)
	rx := min(max(r-bx, 0), inHX)
	ry := min(max(r-by, 0), inHY)

	ex := abs32(px) - inHX
	ey := abs32(py) - inHY
	if rx <= 1e-4 || ry <= 1e-4 {
		mx := max(ex, 0)
		my := max(ey, 0)
		return float32(math.Sqrt(float64(mx*mx+my*my))) + min(max(ex, ey), 0)
	}
	qx := ex + rx
	qy := ey + ry
	if cs == cornerBevel {
		rx64, ry64 := float64(rx), float64(ry)
		if ex <= 0 && ey <= 0 && (qx*ry+qy*rx) <= rx*ry {
			dDiag := float32((float64(qx)*ry64 + float64(qy)*rx64 - rx64*ry64) / math.Hypot(rx64, ry64))
			return max(max(ex, ey), dDiag)
		}
		if qx <= 0 || qy <= 0 {
			mx := max(ex, 0)
			my := max(ey, 0)
			return float32(math.Sqrt(float64(mx*mx + my*my)))
		}
		denom2 := rx64*rx64 + ry64*ry64
		t := clamp01(float32((float64(qx)*rx64 - float64(qy)*ry64 + ry64*ry64) / denom2))
		dx := qx - t*rx
		dy := qy - (1.0-t)*ry
		return float32(math.Sqrt(float64(dx*dx + dy*dy)))
	}
	if qx > 0 && qy > 0 {
		if cs != cornerSquircle {
			if abs32(rx-ry) <= 1e-4 {
				return float32(math.Sqrt(float64(qx*qx+qy*qy))) - rx
			}
			invRX := 1.0 / float64(rx)
			invRY := 1.0 / float64(ry)
			ux := float64(qx) * invRX
			uy := float64(qy) * invRY
			k0 := math.Sqrt(ux*ux + uy*uy)
			if k0 <= 1e-4 {
				return -min(rx, ry)
			}
			kx := ux * invRX
			ky := uy * invRY
			k1 := math.Sqrt(kx*kx + ky*ky)
			if k1 < 1e-12 {
				k1 = 1e-12
			}
			return float32(k0 * (k0 - 1.0) / k1)
		}
		invRX := 1.0 / float64(rx)
		invRY := 1.0 / float64(ry)
		ux := float64(qx) * invRX
		uy := float64(qy) * invRY
		u2x := ux * ux
		u2y := uy * uy
		s4 := u2x*u2x + u2y*u2y
		if s4 <= 1e-12 {
			return -min(rx, ry)
		}
		q4 := math.Sqrt(math.Sqrt(s4))
		gx := u2x * ux * invRX
		gy := u2y * uy * invRY
		g := (q4 / s4) * math.Sqrt(gx*gx+gy*gy)
		if g < 1e-4 {
			g = 1e-4
		}
		return float32((q4 - 1.0) / g)
	}
	return max(ex, ey)
}

func aaInteriorSpanX(area image.Rectangle, fpy, wx0, wx1, wy0, wy1, leftR, rightR, topR, botR, borderW float32) (int, int) {
	var xMin, xMax float32
	if fpy >= wy0+topR && fpy <= wy1-botR {
		xMin, xMax = wx0+borderW, wx1-borderW
	} else {
		xMin, xMax = wx0+max(leftR, borderW), wx1-max(rightR, borderW)
	}
	ix0 := max(area.Min.X, int(math.Ceil(float64(xMin))))
	ix1 := min(area.Max.X, int(math.Floor(float64(xMax))))
	return ix0, ix1
}

func fastFloor32(x float32) int {
	i := int(x)
	if x < float32(i) {
		i--
	}
	return i
}

func toUint8(v float32) uint8 {
	if v <= 0 {
		return 0
	}
	if v >= 1 {
		return 255
	}
	return uint8(v*255.0 + 0.5)
}

func clamp01(v float32) float32 {
	if v < 0 {
		return 0
	}
	if v > 1 {
		return 1
	}
	return v
}

func abs32(v float32) float32 {
	if v < 0 {
		return -v
	}
	return v
}

func fract32(v float32) float32 {
	return v - float32(math.Floor(float64(v)))
}

func ignDither(px, py int) float32 {
	n := fract32(52.9829189 * fract32(0.06711056*float32(px)+0.00583715*float32(py)))
	return (n - 0.5) / 255.0
}

func applyDitherPremulRGBA(r, g, b, a float32, px, py int) (float32, float32, float32) {
	d := ignDither(px, py)
	return min(max(r+d, 0), a), min(max(g+d, 0), a), min(max(b+d, 0), a)
}
