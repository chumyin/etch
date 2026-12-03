package software

import (
	"math"

	"github.com/ekesti/etch/gfx/gpu"
	"github.com/ekesti/etch/gfx/scene"
)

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

func resolveBorderWidth(raw, scale float32, isHairline bool) float32 {
	w := max(raw*scale, 0)
	if isHairline && raw > 0 && w < 1 {
		w = 1
	}
	return w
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
