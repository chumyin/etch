package software

import (
	"math"

	"github.com/ekesti/etch/gfx/gpu"
	"github.com/ekesti/etch/gfx/scene"
)

func sdQuadBezierSoft(qx, qy, ax, ay, bx, by, cx, cy float32) float32 {
	aX := bx - ax
	aY := by - ay
	bX := (cx - bx) - aX
	bY := (cy - by) - aY
	cX := aX * 2
	cY := aY * 2
	dX := ax - qx
	dY := ay - qy
	bb := bX*bX + bY*bY
	ex := cx - ax
	ey := cy - ay
	ee := ex*ex + ey*ey
	coord2 := max(ax*ax+ay*ay, cx*cx+cy*cy)
	if bb <= max(ee*1e-6, coord2*1e-11) || bb < 1e-12 {
		t := float32(0)
		if ee > 1e-12 {
			t = clamp01(((qx-ax)*ex + (qy-ay)*ey) / ee)
		}
		dpX := (ax + ex*t) - qx
		dpY := (ay + ey*t) - qy
		return float32(math.Sqrt(float64(dpX*dpX + dpY*dpY)))
	}
	kk := float64(1.0 / bb)
	kx := kk * float64(aX*bX+aY*bY)
	ky := kk * float64(2*(aX*aX+aY*aY)+(dX*bX+dY*bY)) / 3.0
	kz := kk * float64(dX*aX+dY*aY)
	p := ky - kx*kx
	p3 := p * p * p
	q := kx*(2*kx*kx-3*ky) + kz
	h := q*q + 4*p3
	var res float64
	if h >= 0 {
		h = math.Sqrt(h)
		x0 := (h - q) * 0.5
		x1 := (-h - q) * 0.5
		var u, v float64
		if x0 != 0 {
			u = math.Cbrt(x0)
		}
		if x1 != 0 {
			v = math.Cbrt(x1)
		}
		t := u + v - kx
		if t < 0 {
			t = 0
		} else if t > 1 {
			t = 1
		}
		dpX := float64(dX) + (float64(cX)+float64(bX)*t)*t
		dpY := float64(dY) + (float64(cY)+float64(bY)*t)*t
		res = dpX*dpX + dpY*dpY
	} else {
		z := math.Sqrt(-p)
		acosArg := q / (p * z * 2.0)
		if acosArg < -1 {
			acosArg = -1
		} else if acosArg > 1 {
			acosArg = 1
		}
		v := math.Acos(acosArg) / 3.0
		m := math.Cos(v)
		n := math.Sin(v) * 1.732050808
		t0 := clamp64((m+m)*z-kx, 0, 1)
		t1 := clamp64((-n-m)*z-kx, 0, 1)
		dx0 := float64(dX) + (float64(cX)+float64(bX)*t0)*t0
		dy0 := float64(dY) + (float64(cY)+float64(bY)*t0)*t0
		dx1 := float64(dX) + (float64(cX)+float64(bX)*t1)*t1
		dy1 := float64(dY) + (float64(cY)+float64(bY)*t1)*t1
		d0 := dx0*dx0 + dy0*dy0
		d1 := dx1*dx1 + dy1*dy1
		if d0 < d1 {
			res = d0
		} else {
			res = d1
		}
	}
	return float32(math.Sqrt(res))
}

func clamp64(v, lo, hi float64) float64 {
	if v < lo {
		return lo
	}
	if v > hi {
		return hi
	}
	return v
}

func solveQuadRootsSoft(y0, y1, y2 float32, mask uint32) (t1, t2 float32, ok bool) {
	disc2 := y1*y1 - y0*y2
	if mask == 3 && disc2 <= 0 {
		return 0, 0, false
	}
	a := y0 - 2*y1 + y2
	b := y0 - y1
	c := y0
	if disc2 < 0 {
		disc2 = 0
	}
	disc := float32(math.Sqrt(float64(disc2)))
	if b >= 0 {
		denom := b + disc
		if denom > 1e-20 {
			t1 = clamp01(c / denom)
		}
		if abs32(a) > 1e-20 {
			t2 = clamp01(denom / a)
		} else {
			t2 = t1
		}
	} else {
		denom := b - disc
		if denom < -1e-20 {
			t2 = clamp01(c / denom)
		}
		if abs32(a) > 1e-20 {
			t1 = clamp01(denom / a)
		} else {
			t1 = t2
		}
	}
	return t1, t2, true
}

func evalCurveFillSoft(
	qx, qy, pxPerUnit float32,
	evenOdd bool,
	shape scene.CurveShapeGPU,
	segs []scene.CurveSegGPU,
	bands []scene.CurveBandGPU,
	indices []uint32,
) float32 {
	hCount := shape.HBandCount()
	vCount := shape.VBandCount()
	bbox := shape.BBox

	invPx := 1.0 / pxPerUnit
	var wH float32
	minDH := float32(1e6)
	if hCount > 0 && qy >= bbox[1]-1e-4 && qy <= bbox[3]+1e-4 {
		spanY := max(bbox[3]-bbox[1], float32(1e-6))
		hb := int(math.Floor(float64((qy - bbox[1]) / spanY * float32(hCount))))
		if hb < 0 {
			hb = 0
		} else if hb >= int(hCount) {
			hb = int(hCount) - 1
		}
		band := bands[shape.HBandStart+uint32(hb)]
		for i := uint32(0); i < band.Count; i++ {
			s := segs[indices[band.Start+i]]
			p0x, p0y := s.P0[0]-qx, s.P0[1]-qy
			p1x, p1y := s.P1[0]-qx, s.P1[1]-qy
			p2x, p2y := s.P2[0]-qx, s.P2[1]-qy
			if max(p0x, max(p1x, p2x)) < -invPx {
				break
			}
			var code uint32
			if p0y > 0 {
				code |= 1
			}
			if p1y > 0 {
				code |= 2
			}
			if p2y > 0 {
				code |= 4
			}
			mask := (uint32(0x2E74) >> (code * 2)) & 3
			if mask == 0 {
				continue
			}
			if min(p0x, min(p1x, p2x)) >= invPx {
				if mask == 1 {
					wH -= 1.0
				} else if mask == 2 {
					wH += 1.0
				}
				continue
			}
			t1, t2, ok := solveQuadRootsSoft(p0y, p1y, p2y, mask)
			if !ok {
				continue
			}
			if mask&1 != 0 {
				x1 := (p0x-2*p1x+p2x)*t1*t1 - 2*(p0x-p1x)*t1 + p0x
				wH -= clamp01(0.5 + x1*pxPerUnit)
				if d := abs32(x1) * pxPerUnit; d < minDH {
					minDH = d
				}
			}
			if mask&2 != 0 {
				x2 := (p0x-2*p1x+p2x)*t2*t2 - 2*(p0x-p1x)*t2 + p0x
				wH += clamp01(0.5 + x2*pxPerUnit)
				if d := abs32(x2) * pxPerUnit; d < minDH {
					minDH = d
				}
			}
		}
	}

	var wV float32
	minDV := float32(1e6)
	if vCount > 0 && qx >= bbox[0]-1e-4 && qx <= bbox[2]+1e-4 {
		spanX := max(bbox[2]-bbox[0], float32(1e-6))
		vb := int(math.Floor(float64((qx - bbox[0]) / spanX * float32(vCount))))
		if vb < 0 {
			vb = 0
		} else if vb >= int(vCount) {
			vb = int(vCount) - 1
		}
		band := bands[shape.VBandStart+uint32(vb)]
		for i := uint32(0); i < band.Count; i++ {
			s := segs[indices[band.Start+i]]
			p0x, p0y := s.P0[0]-qx, s.P0[1]-qy
			p1x, p1y := s.P1[0]-qx, s.P1[1]-qy
			p2x, p2y := s.P2[0]-qx, s.P2[1]-qy
			if max(p0y, max(p1y, p2y)) < -invPx {
				break
			}
			var code uint32
			if p0x > 0 {
				code |= 1
			}
			if p1x > 0 {
				code |= 2
			}
			if p2x > 0 {
				code |= 4
			}
			mask := (uint32(0x2E74) >> (code * 2)) & 3
			if mask == 0 {
				continue
			}
			if min(p0y, min(p1y, p2y)) >= invPx {
				if mask == 1 {
					wV -= 1.0
				} else if mask == 2 {
					wV += 1.0
				}
				continue
			}
			t1, t2, ok := solveQuadRootsSoft(p0x, p1x, p2x, mask)
			if !ok {
				continue
			}
			if mask&1 != 0 {
				y1 := (p0y-2*p1y+p2y)*t1*t1 - 2*(p0y-p1y)*t1 + p0y
				wV -= clamp01(0.5 + y1*pxPerUnit)
				if d := abs32(y1) * pxPerUnit; d < minDV {
					minDV = d
				}
			}
			if mask&2 != 0 {
				y2 := (p0y-2*p1y+p2y)*t2*t2 - 2*(p0y-p1y)*t2 + p0y
				wV += clamp01(0.5 + y2*pxPerUnit)
				if d := abs32(y2) * pxPerUnit; d < minDV {
					minDV = d
				}
			}
		}
	}

	var covH, covV float32
	if evenOdd {
		covH = 1 - abs32(float32(math.Mod(float64(abs32(wH)), 2.0))-1)
		covV = 1 - abs32(float32(math.Mod(float64(abs32(wV)), 2.0))-1)
	} else {
		covH = clamp01(abs32(wH))
		covV = clamp01(abs32(wV))
	}
	wh := clamp01(1-max(minDH-0.5, 0)) + 1e-4
	wv := clamp01(1-max(minDV-0.5, 0)) + 1e-4
	return (covH*wh + covV*wv) / (wh + wv)
}

func (r *Renderer) drawCurve(
	p *scene.Primitive,
	pl *preparedLayer,
	params []scene.ParamEntry,
	brushes []scene.BrushGPU,
	stops []scene.GradientStopGPU,
	shapes []scene.CurveShapeGPU,
	segs []scene.CurveSegGPU,
	bands []scene.CurveBandGPU,
	indices []uint32,
	scale float32,
) {
	if int(p.AuxID) >= len(shapes) {
		return
	}
	shape := shapes[p.AuxID]
	if shape.HBandCount() == 0 && shape.VBandCount() == 0 {
		return
	}
	bounds := primitivePixelBounds(p, pl, scale, 1)
	if bounds.Empty() || bounds.Intersect(r.damageUnion).Empty() {
		return
	}

	isGrad := p.Flags&scene.PrimFlagGradient != 0
	var fill gpu.ColorF
	var brush scene.BrushGPU
	hasBrush := false
	if isGrad {
		if int(p.ExtraParamID) > 0 && int(p.ExtraParamID) < len(brushes) {
			brush = brushes[p.ExtraParamID]
			hasBrush = true
		} else {
			isGrad = false
		}
	}
	if !isGrad {
		fill = gpu.ResolvePrimitiveColor(*p, params)
		if fill[3] <= 0 {
			return
		}
	}

	col0Len := float32(math.Hypot(float64(pl.layer.Transform[0]), float64(pl.layer.Transform[1])))
	col1Len := float32(math.Hypot(float64(pl.layer.Transform[2]), float64(pl.layer.Transform[3])))
	layerScale := max(0.5*(col0Len+col1Len), float32(1e-4))
	curveScale := max(p.Extra[3], float32(1e-4))
	pxPerUnit := max(scale*layerScale*curveScale, float32(1e-4))

	mode := uint8(p.AtlasKind)
	halfStroke := p.Extra[2]
	var pad float32
	if mode == scene.CurveStroke {
		pad = halfStroke + 1.5/pxPerUnit
	} else {
		pad = 1.0 / pxPerUnit
	}

	bbox := shape.BBox
	hCount := shape.HBandCount()
	spanY := max(bbox[3]-bbox[1], float32(1e-6))
	invMat := p.UVOrRadii
	origX, origY := p.Extra[0], p.Extra[1]
	invScale := pl.invScale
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
				localDipX := lx * invScale
				localDipY := ly * invScale
				dx := localDipX - origX
				dy := localDipY - origY
				qx := invMat[0]*dx + invMat[2]*dy
				qy := invMat[1]*dx + invMat[3]*dy

				if qx < bbox[0]-pad || qx > bbox[2]+pad || qy < bbox[1]-pad || qy > bbox[3]+pad {
					continue
				}

				var cov float32
				if mode == scene.CurveStroke {
					minD := float32(1e9)
					if hCount > 0 {
						b0 := int(math.Floor(float64((qy - pad - bbox[1]) / spanY * float32(hCount))))
						b1 := int(math.Floor(float64((qy + pad - bbox[1]) / spanY * float32(hCount))))
						if b0 < 0 {
							b0 = 0
						} else if b0 >= int(hCount) {
							b0 = int(hCount) - 1
						}
						if b1 < 0 {
							b1 = 0
						} else if b1 >= int(hCount) {
							b1 = int(hCount) - 1
						}
						for b := b0; b <= b1; b++ {
							band := bands[shape.HBandStart+uint32(b)]
							for i := uint32(0); i < band.Count; i++ {
								s := segs[indices[band.Start+i]]
								maxX := max(s.P0[0], max(s.P1[0], s.P2[0]))
								if maxX < qx-pad {
									break
								}
								minX := min(s.P0[0], min(s.P1[0], s.P2[0]))
								if minX > qx+pad {
									continue
								}
								d := sdQuadBezierSoft(qx, qy, s.P0[0], s.P0[1], s.P1[0], s.P1[1], s.P2[0], s.P2[1])
								if d < minD {
									minD = d
								}
							}
						}
					}
					cov = clamp01(0.5 - (minD-halfStroke)*pxPerUnit)
				} else {
					cov = evalCurveFillSoft(qx, qy, pxPerUnit, mode == scene.CurveFillEvenOdd, shape, segs, bands, indices)
				}
				if cov <= 0 {
					continue
				}

				col := fill
				if isGrad && hasBrush {
					col = evalBrushGradient(brush, stops, localDipX, localDipY)
				}
				w := cov * clipCov
				blendOverPremul(row[(px-ox)*4:], col[0]*w, col[1]*w, col[2]*w, col[3]*w)
			}
		}
	}
}
