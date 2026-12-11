package software

import (
	"image"
	"math"

	"github.com/ekesti/etch/gfx/geom"
	"github.com/ekesti/etch/gfx/scene"
)

func unpackItemRadii4(it scene.Item, flags scene.ItemFlags) [4]float32 {
	if flags&scene.FlagRadii4Packed != 0 {
		rp := math.Float32bits(it.Extra0)
		return [4]float32{float32(rp & 0xFF), float32((rp >> 8) & 0xFF), float32((rp >> 16) & 0xFF), float32((rp >> 24) & 0xFF)}
	}
	r := max(it.Extra0, 0)
	return [4]float32{r, r, r, r}
}

func itemMaxRadius(it scene.Item, flags scene.ItemFlags) float32 {
	if flags&scene.FlagRadii4Packed != 0 {
		r4 := unpackItemRadii4(it, flags)
		return max(max(r4[0], r4[1]), max(r4[2], r4[3]))
	}
	return max(it.Extra0, 0)
}

func sdRoundedBoxUniform(px, py, hx, hy, r float32) float32 {
	rr := min(max(r, 0), min(hx, hy))
	qx, qy := abs32(px)-hx+rr, abs32(py)-hy+rr
	if qx > 0 && qy > 0 {
		return float32(math.Sqrt(float64(qx*qx+qy*qy))) - rr
	}
	return max(qx, qy) - rr
}

func sdBoxExt(px, py, hx, hy float32, r [4]float32, isSquircle, isBevel bool) float32 {
	rad := r[0]
	if px >= 0 {
		rad = r[2]
		if py < 0 {
			rad = r[1]
		}
	} else if py >= 0 {
		rad = r[3]
	}
	rad = min(max(rad, 0), min(hx, hy))
	qx, qy := abs32(px)-hx+rad, abs32(py)-hy+rad
	mx, my := max(qx, 0), max(qy, 0)
	if rad <= 1e-3 {
		return float32(math.Sqrt(float64(mx*mx+my*my))) + min(max(qx, qy), 0)
	}
	boxD := min(max(qx, qy), 0)
	if isBevel && qx > 0 && qy > 0 {
		return (mx + my - rad) * 0.70710678
	}
	if isSquircle && qx > 0 && qy > 0 {
		ux, uy := float64(mx/rad), float64(my/rad)
		return float32(math.Pow(ux*ux*ux*ux+uy*uy*uy*uy, 0.25))*rad + boxD - rad
	}
	return float32(math.Sqrt(float64(mx*mx+my*my))) + boxD - rad
}

func evalItemBoxSDF(it scene.Item, flags scene.ItemFlags, lx, ly float32) float32 {
	hsX, hsY := it.Geom[2]*0.5, it.Geom[3]*0.5
	px, py := (lx-it.Geom[0])-hsX, (ly-it.Geom[1])-hsY
	if flags&(scene.FlagRadii4Packed|scene.FlagSquircle|scene.FlagBevel) == 0 {
		return sdRoundedBoxUniform(px, py, hsX, hsY, it.Extra0)
	}
	return sdBoxExt(px, py, hsX, hsY, unpackItemRadii4(it, flags), flags&scene.FlagSquircle != 0, flags&scene.FlagBevel != 0)
}

func evalPixelClipAndLocal(sc *scene.GPUScene, tgt *renderTarget, xf scene.TransformGPU, clipIdx int32, zB float32, px, py int, invScale, scale float32) (lx, ly, clipCov float32, ok bool) {
	if zB >= tgt.depth[tgt.depthIndex(px, py)] {
		return 0, 0, 0, false
	}
	wx, wy := (float32(px)+0.5)*invScale, (float32(py)+0.5)*invScale
	clipCov = 1.0
	if clipIdx >= 0 {
		clipCov = evalClipChain(wx, wy, clipIdx, sc.Clips, sc.Transforms, scale)
		if clipCov <= 0 {
			return 0, 0, 0, false
		}
	}
	lx, ly, okU := unprojectDIP(xf, wx, wy)
	return lx, ly, clipCov, okU
}

func itemPixelBounds(it scene.Item, xf scene.TransformGPU, padLocal, scale float32, tRect image.Rectangle) image.Rectangle {
	if it.Geom[2] <= 0 || it.Geom[3] <= 0 {
		return image.Rectangle{}
	}
	return projectLocalToPixelRect(xf, geom.RectF{
		X: float64(it.Geom[0] - padLocal), Y: float64(it.Geom[1] - padLocal),
		W: float64(it.Geom[2] + 2*padLocal), H: float64(it.Geom[3] + 2*padLocal),
	}, scale, tRect)
}

func (r *Renderer) drawRect(sc *scene.GPUScene, tgt *renderTarget, it scene.Item, xf scene.TransformGPU, flags scene.ItemFlags, paramID scene.ParamID, zB, scale float32) {
	bounds := itemPixelBounds(it, xf, 1.5*xf.InvScaleMax, scale, tgt.rect())
	fill, bw := resolveItemColor(it, flags, paramID, sc.Params), max(it.Param[0], 0)
	if bounds.Empty() || (fill[3] <= 0 && bw <= 0) {
		return
	}
	var border [4]float32
	if bw > 0 {
		_, _, aux := scene.UnpackItemKind(it.Kind)
		ba := scene.UnpackBorderAlpha(aux, fill[3], max(it.Param[1], max(it.Param[2], it.Param[3])))
		border = [4]float32{it.Param[1], it.Param[2], it.Param[3], ba}
	}
	dashed, pxScale, invScale, ox := flags&scene.FlagBorderDashed != 0, scale/max(xf.InvScaleMax, 1e-4), 1.0/scale, tgt.originX
	cx, cy := it.Geom[0]+it.Geom[2]*0.5, it.Geom[1]+it.Geom[3]*0.5
	r.forEachClippedRect(tgt, bounds, func(sub image.Rectangle) {
		for py := sub.Min.Y; py < sub.Max.Y; py++ {
			row := tgt.rowAt(py)
			for px := sub.Min.X; px < sub.Max.X; px++ {
				lx, ly, clipCov, ok := evalPixelClipAndLocal(sc, tgt, xf, it.ClipIdx, zB, px, py, invScale, scale)
				if !ok {
					continue
				}
				d := evalItemBoxSDF(it, flags, lx, ly)
				outerCov := clamp01(0.5 - d*pxScale)
				if outerCov <= 0 {
					continue
				}
				sr, sg, sb, sa := fill[0]*outerCov, fill[1]*outerCov, fill[2]*outerCov, fill[3]*outerCov
				if bw > 0 {
					innerCov := clamp01(0.5 - (d+bw)*pxScale)
					bc := border
					if dashed && math.Sin(float64(((lx-cx)+(ly-cy))*0.45)) < 0 {
						bc = [4]float32{}
					}
					invB := 1.0 - bc[3]
					bOverBg0 := bc[0] + fill[0]*invB
					bOverBg1 := bc[1] + fill[1]*invB
					bOverBg2 := bc[2] + fill[2]*invB
					bOverBg3 := bc[3] + fill[3]*invB
					invIn := 1.0 - innerCov
					sr, sg, sb, sa = (bOverBg0*invIn+fill[0]*innerCov)*outerCov, (bOverBg1*invIn+fill[1]*innerCov)*outerCov, (bOverBg2*invIn+fill[2]*innerCov)*outerCov, (bOverBg3*invIn+fill[3]*innerCov)*outerCov
				}
				if sr, sg, sb, sa = sr*clipCov, sg*clipCov, sb*clipCov, sa*clipCov; sa > 0 || sr > 0 || sg > 0 || sb > 0 {
					blendOverPremul(row[(px-ox)*4:], sr, sg, sb, sa)
					tgt.depth[tgt.depthIndex(px, py)] = zB
				}
			}
		}
	})
}
