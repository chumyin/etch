package software

import (
	"image"
	"math"

	"github.com/ekesti/etch/gfx/scene"
)

func evalShadowGauss(dist, blur, pxScale float32) float32 {
	sigma := max(blur*0.5, 0.5/pxScale)
	return float32(0.5 * math.Erfc(float64(dist/(sigma*1.41421356237))))
}

func (r *Renderer) drawShadow(sc *scene.GPUScene, tgt *renderTarget, it scene.Item, xf scene.TransformGPU, flags scene.ItemFlags, paramID scene.ParamID, zB, scale float32) {
	col := resolveItemColor(it, flags, paramID, sc.Params)
	if col[3] <= 0 && col[0] <= 0 && col[1] <= 0 && col[2] <= 0 {
		return
	}
	isInset, blur, spread, rad := flags&scene.FlagInsetShadow != 0, max(it.Param[0], 0), it.Param[1], max(it.Param[2], 0)
	padLocal := 1.5 * xf.InvScaleMax
	if !isInset {
		padLocal = max(spread, 0) + 3.0*max(blur, 0.5) + 2.0*xf.InvScaleMax
	}
	bounds := itemPixelBounds(it, xf, padLocal, scale, tgt.rect())
	if bounds.Empty() {
		return
	}
	pxScale, invScale, ox := scale/max(xf.InvScaleMax, 1e-4), 1.0/scale, tgt.originX
	hsX, hsY := it.Geom[2]*0.5, it.Geom[3]*0.5
	cx, cy := it.Geom[0]+hsX, it.Geom[1]+hsY
	isSquircle, isBevel, hasR4 := flags&scene.FlagSquircle != 0, flags&scene.FlagBevel != 0, flags&scene.FlagRadii4Packed != 0

	bX, bY, rr := max(hsX+spread, 0), max(hsY+spread, 0), max(rad+spread*0.5, 0)
	if isInset {
		bX, bY, rr = max(hsX-spread, 0), max(hsY-spread, 0), max(rad-spread, 0)
	}
	sRadii := [4]float32{rr, rr, rr, rr}
	if hasR4 {
		r4 := unpackItemRadii4(it, flags)
		for i := range 4 {
			if isInset {
				sRadii[i] = max(r4[i]-spread, 0)
			} else {
				sRadii[i] = max(r4[i]+spread*0.5, 0)
			}
		}
	}

	r.forEachClippedRect(tgt, bounds, func(sub image.Rectangle) {
		for py := sub.Min.Y; py < sub.Max.Y; py++ {
			row := tgt.rowAt(py)
			for px := sub.Min.X; px < sub.Max.X; px++ {
				lx, ly, clipCov, ok := evalPixelClipAndLocal(sc, tgt, xf, it.ClipIdx, zB, px, py, invScale, scale)
				if !ok {
					continue
				}
				var cov float32
				if isInset {
					dBox := sdRoundedBoxUniform(lx-cx, ly-cy, hsX, hsY, rad)
					if hasR4 || isSquircle || isBevel {
						dBox = evalItemBoxSDF(it, flags, lx, ly)
					}
					covOut := clamp01(0.5 - dBox*pxScale)
					if covOut <= 0 {
						continue
					}
					dIn := max(hsX, hsY)
					if bX > 0 && bY > 0 {
						if hasR4 || isSquircle || isBevel {
							dIn = sdBoxExt(lx-cx, ly-cy, bX, bY, sRadii, isSquircle, isBevel)
						} else {
							dIn = sdRoundedBoxUniform(lx-cx, ly-cy, bX, bY, rr)
						}
					}
					cov = covOut * (1.0 - evalShadowGauss(dIn, blur, pxScale))
				} else if bX > 0 && bY > 0 {
					d := sdRoundedBoxUniform(lx-cx, ly-cy, bX, bY, rr)
					if hasR4 || isSquircle || isBevel {
						d = sdBoxExt(lx-cx, ly-cy, bX, bY, sRadii, isSquircle, isBevel)
					}
					cov = evalShadowGauss(d, blur, pxScale)
				}
				if m := cov * clipCov; m > 0 {
					blendOverPremul(row[(px-ox)*4:], col[0]*m, col[1]*m, col[2]*m, col[3]*m)
					tgt.depth[tgt.depthIndex(px, py)] = zB
				}
			}
		}
	})
}
