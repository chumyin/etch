package gpu

import (
	"image"
	"math"

	"github.com/ekesti/etch/gfx/geom"
	"github.com/ekesti/etch/internal/gfx/scene"
)

// ResolveActiveDirtyRects expands sc.DirtyRects against sc.LayerOps (returning
// ok=false when a non-ExportOnly LayerOpExport forces a full-frame render),
// quantizes them into clamped physical pixel rectangles in [0, width) x [0, height),
// iteratively merges any overlapping pixel rectangles so partial-dirty passes never
// double-blend, and populates dipOut with the corresponding logical-space rectangles.
//
// If no non-empty pixel rectangles remain or their merged area is >= 55% of the
// framebuffer area, both slices are reset to length 0 and ok is false.
// Both dipBuf and pxBuf are reused in place for zero steady-state allocations.
func ResolveActiveDirtyRects(
	sc *scene.GPUScene,
	vpW, vpH, scale float32,
	width, height int,
	dipBuf []geom.RectF,
	pxBuf []image.Rectangle,
) (dipOut []geom.RectF, pxOut []image.Rectangle, ok bool) {
	dipBuf = dipBuf[:0]
	pxBuf = pxBuf[:0]
	if sc == nil || len(sc.DirtyRects) == 0 || width <= 0 || height <= 0 {
		return dipBuf, pxBuf, false
	}
	if scale <= 0 {
		scale = 1
	}
	dipBuf = append(dipBuf, sc.DirtyRects...)
	for i := range sc.LayerOps {
		if sc.LayerOps[i].Kind == scene.LayerOpExport && !sc.LayerOps[i].ExportOnly {
			return dipBuf[:0], pxBuf, false
		}
	}
	for pass := 0; pass < len(sc.LayerOps); pass++ {
		changed := false
		for _, op := range sc.LayerOps {
			pad := float64(op.EffectPad)
			if op.BlurRadius > 0 {
				pad = max(pad, math.Ceil(float64(op.BlurRadius)*3))
			}
			x0, y0 := max(op.Bounds.X-pad, 0), max(op.Bounds.Y-pad, 0)
			x1, y1 := min(op.Bounds.X+op.Bounds.W+pad, float64(vpW)), min(op.Bounds.Y+op.Bounds.H+pad, float64(vpH))
			if x1 <= x0 || y1 <= y0 {
				continue
			}
			for j := range dipBuf {
				dr := &dipBuf[j]
				if dr.X < x1 && dr.X+dr.W > x0 && dr.Y < y1 && dr.Y+dr.H > y0 && (x0 < dr.X || y0 < dr.Y || x1 > dr.X+dr.W || y1 > dr.Y+dr.H) {
					ux0, uy0, ux1, uy1 := min(dr.X, x0), min(dr.Y, y0), max(dr.X+dr.W, x1), max(dr.Y+dr.H, y1)
					*dr = geom.RectF{X: ux0, Y: uy0, W: ux1 - ux0, H: uy1 - uy0}
					changed = true
				}
			}
		}
		if !changed {
			break
		}
	}
	for _, dr := range dipBuf {
		px0 := max(int(math.Floor(dr.X*float64(scale))), 0)
		py0 := max(int(math.Floor(dr.Y*float64(scale))), 0)
		px1 := min(int(math.Ceil((dr.X+dr.W)*float64(scale))), width)
		py1 := min(int(math.Ceil((dr.Y+dr.H)*float64(scale))), height)
		if px1 > px0 && py1 > py0 {
			pxBuf = append(pxBuf, image.Rect(px0, py0, px1, py1))
		}
	}
	// Iteratively merge any overlapping pixel rects so partial-dirty scissor passes never double-blend.
	for merged := true; merged; {
		merged = false
		for i := 0; i < len(pxBuf); i++ {
			for j := i + 1; j < len(pxBuf); {
				if pxBuf[i].Overlaps(pxBuf[j]) {
					last := len(pxBuf) - 1
					pxBuf[i], pxBuf[j], pxBuf, merged = pxBuf[i].Union(pxBuf[j]), pxBuf[last], pxBuf[:last], true
				} else {
					j++
				}
			}
		}
	}
	invScale := 1.0 / float64(scale)
	dipBuf = dipBuf[:0]
	var areaPx int64
	for _, rc := range pxBuf {
		wPx, hPx := rc.Dx(), rc.Dy()
		areaPx += int64(wPx) * int64(hPx)
		dipBuf = append(dipBuf, geom.RectF{X: float64(rc.Min.X) * invScale, Y: float64(rc.Min.Y) * invScale, W: float64(wPx) * invScale, H: float64(hPx) * invScale})
	}
	if len(pxBuf) == 0 || float64(areaPx) >= float64(width)*float64(height)*0.55 {
		return dipBuf[:0], pxBuf[:0], false
	}
	return dipBuf, pxBuf, true
}

// PackDirtyRectsF32 packs logical dirty rectangles into float32 [x, y, w, h] tuples for GPU upload.
func PackDirtyRectsF32(dst [][4]float32, rects []geom.RectF) [][4]float32 {
	dst = dst[:0]
	for _, dr := range rects {
		dst = append(dst, [4]float32{float32(dr.X), float32(dr.Y), float32(dr.W), float32(dr.H)})
	}
	return dst
}
