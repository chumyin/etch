package software

import (
	"image"
	"math"

	"github.com/ekesti/etch/gfx/gpu"
	"github.com/ekesti/etch/gfx/scene"
)


func applyColorFilterPremul(r, g, b, a float32, cf [4]float32) (float32, float32, float32) {
	if cf[3] == 0 || a <= 1e-6 {
		return r, g, b
	}
	invA := 1.0 / a
	rr := r * invA
	gg := g * invA
	bb := b * invA
	lum := 0.2126*rr + 0.7152*gg + 0.0722*bb
	aF, beta, gamma := cf[0], cf[1], cf[2]
	outR := clamp01(rr*aF+lum*beta+gamma) * a
	outG := clamp01(gg*aF+lum*beta+gamma) * a
	outB := clamp01(bb*aF+lum*beta+gamma) * a
	return outR, outG, outB
}


func evalBlendMode(mode scene.BlendMode, sr, sg, sb, sa, dr, dg, db, da float32) (or, og, ob, oa float32) {
	switch mode {
	case scene.BlendNormal:
		invSA := 1.0 - sa
		return sr + dr*invSA, sg + dg*invSA, sb + db*invSA, sa + da*invSA
	case scene.BlendPlus, scene.BlendPlusLighter:
		return min(1, sr+dr), min(1, sg+dg), min(1, sb+db), min(1, sa+da)
	case scene.BlendSrcIn:
		return sr * da, sg * da, sb * da, sa * da
	case scene.BlendDstIn:
		return dr * sa, dg * sa, db * sa, da * sa
	case scene.BlendSrcOut:
		invDA := 1.0 - da
		return sr * invDA, sg * invDA, sb * invDA, sa * invDA
	}

	var csr, csg, csb float32
	if sa > 1e-6 {
		invS := 1.0 / sa
		csr = clamp01(sr * invS)
		csg = clamp01(sg * invS)
		csb = clamp01(sb * invS)
	}
	var cbr, cbg, cbb float32
	if da > 1e-6 {
		invD := 1.0 / da
		cbr = clamp01(dr * invD)
		cbg = clamp01(dg * invD)
		cbb = clamp01(db * invD)
	}

	var br, bg, bb float32
	switch mode {
	case scene.BlendMultiply:
		br, bg, bb = cbr*csr, cbg*csg, cbb*csb
	case scene.BlendScreen:
		br = cbr + csr - cbr*csr
		bg = cbg + csg - cbg*csg
		bb = cbb + csb - cbb*csb
	case scene.BlendOverlay:
		br = blendHardLightCh(csr, cbr)
		bg = blendHardLightCh(csg, cbg)
		bb = blendHardLightCh(csb, cbb)
	case scene.BlendDarken:
		br, bg, bb = min(cbr, csr), min(cbg, csg), min(cbb, csb)
	case scene.BlendLighten:
		br, bg, bb = max(cbr, csr), max(cbg, csg), max(cbb, csb)
	case scene.BlendColorDodge:
		br = blendColorDodgeCh(cbr, csr)
		bg = blendColorDodgeCh(cbg, csg)
		bb = blendColorDodgeCh(cbb, csb)
	case scene.BlendColorBurn:
		br = blendColorBurnCh(cbr, csr)
		bg = blendColorBurnCh(cbg, csg)
		bb = blendColorBurnCh(cbb, csb)
	case scene.BlendHardLight:
		br = blendHardLightCh(cbr, csr)
		bg = blendHardLightCh(cbg, csg)
		bb = blendHardLightCh(cbb, csb)
	case scene.BlendSoftLight:
		br = blendSoftLightCh(cbr, csr)
		bg = blendSoftLightCh(cbg, csg)
		bb = blendSoftLightCh(cbb, csb)
	case scene.BlendDifference:
		br = abs32(cbr - csr)
		bg = abs32(cbg - csg)
		bb = abs32(cbb - csb)
	case scene.BlendExclusion:
		br = cbr + csr - 2*cbr*csr
		bg = cbg + csg - 2*cbg*csg
		bb = cbb + csb - 2*cbb*csb
	case scene.BlendHue:
		sr0, sg0, sb0 := setSat(csr, csg, csb, sat(cbr, cbg, cbb))
		br, bg, bb = setLum(sr0, sg0, sb0, lum(cbr, cbg, cbb))
	case scene.BlendSaturation:
		sr0, sg0, sb0 := setSat(cbr, cbg, cbb, sat(csr, csg, csb))
		br, bg, bb = setLum(sr0, sg0, sb0, lum(cbr, cbg, cbb))
	case scene.BlendColor:
		br, bg, bb = setLum(csr, csg, csb, lum(cbr, cbg, cbb))
	case scene.BlendLuminosity:
		br, bg, bb = setLum(cbr, cbg, cbb, lum(csr, csg, csb))
	default:
		br, bg, bb = csr, csg, csb
	}

	sada := sa * da
	invSA := 1.0 - sa
	invDA := 1.0 - da
	or = invSA*dr + invDA*sr + sada*br
	og = invSA*dg + invDA*sg + sada*bg
	ob = invSA*db + invDA*sb + sada*bb
	oa = sa + da - sada
	return or, og, ob, oa
}

func blendHardLightCh(cb, cs float32) float32 {
	if cs <= 0.5 {
		return 2 * cb * cs
	}
	return 1 - 2*(1-cb)*(1-cs)
}

func blendColorDodgeCh(cb, cs float32) float32 {
	if cb <= 0 {
		return 0
	}
	if cs >= 1 {
		return 1
	}
	return min(1, cb/(1-cs))
}

func blendColorBurnCh(cb, cs float32) float32 {
	if cb >= 1 {
		return 1
	}
	if cs <= 0 {
		return 0
	}
	return 1 - min(1, (1-cb)/cs)
}

func blendSoftLightCh(cb, cs float32) float32 {
	if cs <= 0.5 {
		return cb - (1-2*cs)*cb*(1-cb)
	}
	var d float32
	if cb <= 0.25 {
		d = ((16*cb-12)*cb + 4) * cb
	} else {
		d = float32(math.Sqrt(float64(cb)))
	}
	return cb + (2*cs-1)*(d-cb)
}

func lum(r, g, b float32) float32 {
	return 0.3*r + 0.59*g + 0.11*b
}

func sat(r, g, b float32) float32 {
	return max(r, max(g, b)) - min(r, min(g, b))
}

func setLum(r, g, b, l float32) (float32, float32, float32) {
	d := l - lum(r, g, b)
	return clipColor(r+d, g+d, b+d)
}

func clipColor(r, g, b float32) (float32, float32, float32) {
	l := lum(r, g, b)
	n := min(r, min(g, b))
	x := max(r, max(g, b))
	if n < 0 {
		inv := 1.0 / max(l-n, 1e-6)
		r = l + ((r-l)*l)*inv
		g = l + ((g-l)*l)*inv
		b = l + ((b-l)*l)*inv
	}
	if x > 1 {
		inv := 1.0 / max(x-l, 1e-6)
		r = l + ((r-l)*(1-l))*inv
		g = l + ((g-l)*(1-l))*inv
		b = l + ((b-l)*(1-l))*inv
	}
	return r, g, b
}

func setSat(r, g, b, s float32) (float32, float32, float32) {
	// Identify min, mid, max channels matching W3C SetSat verbatim.
	c := [3]float32{r, g, b}
	iMin, iMid, iMax := 0, 1, 2
	if c[iMin] > c[iMid] {
		iMin, iMid = iMid, iMin
	}
	if c[iMid] > c[iMax] {
		iMid, iMax = iMax, iMid
	}
	if c[iMin] > c[iMid] {
		iMin, iMid = iMid, iMin
	}
	if c[iMax] > c[iMin] {
		c[iMid] = ((c[iMid] - c[iMin]) * s) / (c[iMax] - c[iMin])
		c[iMax] = s
	} else {
		c[iMid] = 0
		c[iMax] = 0
	}
	c[iMin] = 0
	return c[0], c[1], c[2]
}
