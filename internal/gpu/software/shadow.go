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
