package software

import (
	"math"

	"github.com/ekesti/etch/gfx/geom"
	"github.com/ekesti/etch/gfx/gpu"
	"github.com/ekesti/etch/gfx/scene"
)

func (r *Renderer) gaussianBlurRGBA8(buf []byte, w, h, stride int, blurPx float32) {
	sigma := blurPx * 0.5
	if w <= 0 || h <= 0 || sigma < 0.25 {
		return
	}
	rad := max(int(math.Ceil(float64(3.0*sigma))), 1)
	kLen := rad*2 + 1
	if cap(r.blurKernel) < kLen {
		r.blurKernel = make([]float32, kLen)
	} else {
		r.blurKernel = r.blurKernel[:kLen]
	}
	var sum float32
	invTwoSig2 := 1.0 / (2.0 * sigma * sigma)
	for k := -rad; k <= rad; k++ {
		wgt := float32(math.Exp(-float64(float32(k*k) * invTwoSig2)))
		r.blurKernel[k+rad] = wgt
		sum += wgt
	}
	for i := range r.blurKernel {
		r.blurKernel[i] /= sum
	}
	tmpLen := w * h * 4
	if cap(r.blurTmp) < tmpLen {
		r.blurTmp = make([]float32, tmpLen)
	} else {
		r.blurTmp = r.blurTmp[:tmpLen]
	}
	tmp := r.blurTmp
	for y := range h {
		sRow, tRow := buf[y*stride:y*stride+w*4], tmp[y*w*4:(y+1)*w*4]
		for x := range w {
			var ar, ag, ab, aa float32
			for k := -rad; k <= rad; k++ {
				sx, wk := min(max(x+k, 0), w-1)*4, r.blurKernel[k+rad]
				ar += float32(sRow[sx+0]) * inv255 * wk
				ag += float32(sRow[sx+1]) * inv255 * wk
				ab += float32(sRow[sx+2]) * inv255 * wk
				aa += float32(sRow[sx+3]) * inv255 * wk
			}
			tRow[x*4+0], tRow[x*4+1], tRow[x*4+2], tRow[x*4+3] = ar, ag, ab, aa
		}
	}
	for y := range h {
		dRow := buf[y*stride : y*stride+w*4]
		for x := range w {
			var ar, ag, ab, aa float32
			for k := -rad; k <= rad; k++ {
				to, wk := (min(max(y+k, 0), h-1)*w+x)*4, r.blurKernel[k+rad]
				ar += tmp[to+0] * wk
				ag += tmp[to+1] * wk
				ab += tmp[to+2] * wk
				aa += tmp[to+3] * wk
			}
			dRow[x*4+0], dRow[x*4+1], dRow[x*4+2], dRow[x*4+3] = toUint8(ar), toUint8(ag), toUint8(ab), toUint8(aa)
		}
	}
}

func (r *Renderer) execComputeROIBlur(sc *scene.GPUScene, plan *gpu.RDGPlan, pass gpu.RDGPass, scale float32) {
	if pass.TargetIdx < 0 || int(pass.TargetIdx) >= len(r.targets) || int(pass.TargetIdx) >= len(plan.Targets) {
		return
	}
	desc, roi := plan.Targets[pass.TargetIdx], pass.CopyROI
	if roi.W <= 0 || roi.H <= 0 {
		roi = desc.TempSlotRect
	}
	w, h := int(desc.Width), int(desc.Height)
	if w <= 0 || h <= 0 {
		return
	}
	ox, oy := resolveROIPixelOrigin(roi, scale)
	tgt := &r.targets[pass.TargetIdx]
	tgt.ensure(w, h, ox, oy, roi, false)
	srcTgt := r.activeTarget()
	isPopBlur := false
	if pass.SecondaryTargetIdx >= 0 && int(pass.SecondaryTargetIdx) < len(r.targets) && r.targets[pass.SecondaryTargetIdx].active {
		srcTgt = &r.targets[pass.SecondaryTargetIdx]
		if pass.LayerOpIdx >= 0 && int(pass.LayerOpIdx) < len(sc.LayerOps) && sc.LayerOps[pass.LayerOpIdx].Kind != scene.LayerOpBackdrop {
			isPopBlur = true
		}
	}
	copyTargetRectClampedRGBA(tgt.buf, tgt.stride, srcTgt, ox, oy, w, h)
	r.gaussianBlurRGBA8(tgt.buf, w, h, tgt.stride, max(pass.BlurRadius*scale, 0))
	if !isPopBlur {
		r.roiTargets = append(r.roiTargets, pass.TargetIdx)
	}
}

func (r *Renderer) findROITarget(xf scene.TransformGPU, it scene.Item, aux uint8) *renderTarget {
	if aux > 0 && int(aux)-1 < len(r.targets) && r.targets[int(aux)-1].active {
		return &r.targets[int(aux)-1]
	}
	if len(r.roiTargets) == 0 {
		return nil
	}
	if sr, ok := scene.ProjectRectH(xf, geom.RectF{X: float64(it.Geom[0]), Y: float64(it.Geom[1]), W: float64(it.Geom[2]), H: float64(it.Geom[3])}); ok {
		for i := len(r.roiTargets) - 1; i >= 0; i-- {
			t := &r.targets[r.roiTargets[i]]
			if t.active && sr.W > 0 && sr.H > 0 && t.roi.W > 0 && t.roi.H > 0 &&
				t.roi.X < sr.X+sr.W && t.roi.X+t.roi.W > sr.X && t.roi.Y < sr.Y+sr.H && t.roi.Y+t.roi.H > sr.Y {
				return t
			}
		}
	}
	if last := r.roiTargets[len(r.roiTargets)-1]; int(last) < len(r.targets) && r.targets[last].active {
		return &r.targets[last]
	}
	return nil
}

func (r *Renderer) drawBackdrop(sc *scene.GPUScene, tgt *renderTarget, it scene.Item, xf scene.TransformGPU, flags scene.ItemFlags, paramID scene.ParamID, aux uint8, zB, scale float32) {
	bounds := itemPixelBounds(it, xf, 1.5*xf.InvScaleMax, scale, tgt.rect())
	if bounds.Empty() {
		return
	}
	roiTgt := r.findROITarget(xf, it, aux)
	var srcBuf []byte
	var srcW, srcH, srcStride int
	var roi geom.RectF
	if roiTgt != nil && roiTgt.width > 0 && roiTgt.height > 0 {
		srcBuf, srcW, srcH, srcStride, roi = roiTgt.buf, roiTgt.width, roiTgt.height, roiTgt.stride, roiTgt.roi
	} else {
		srcW, srcH = bounds.Dx(), bounds.Dy()
		srcStride = srcW * 4
		if need := srcStride * srcH; cap(r.customBack) < need {
			r.customBack = make([]byte, need)
		} else {
			r.customBack = r.customBack[:need]
		}
		copyTargetRectClampedRGBA(r.customBack, srcStride, tgt, bounds.Min.X, bounds.Min.Y, srcW, srcH)
		if blurPx := max(it.Param[0]*scale, 0); blurPx > 0 {
			r.gaussianBlurRGBA8(r.customBack, srcW, srcH, srcStride, blurPx)
		}
		srcBuf = r.customBack
		roi = geom.RectF{X: float64(bounds.Min.X) / float64(scale), Y: float64(bounds.Min.Y) / float64(scale), W: float64(srcW) / float64(scale), H: float64(srcH) / float64(scale)}
	}
	sb := sampleBox{minX: 0, minY: 0, maxX: srcW - 1, maxY: srcH - 1}
	tint := resolveItemColor(it, flags, paramID, sc.Params)
	hasTint, nearest := tint[3] > 0 || tint[0] > 0 || tint[1] > 0 || tint[2] > 0, flags&scene.FlagFilterNearest != 0
	pxScale, invScale, ox := scale/max(xf.InvScaleMax, 1e-4), 1.0/scale, tgt.originX
	roiX, roiY, invROIW, invROIH := float32(roi.X), float32(roi.Y), 1.0/max(float32(roi.W), 1e-6), 1.0/max(float32(roi.H), 1e-6)

	for py := bounds.Min.Y; py < bounds.Max.Y; py++ {
		row := tgt.rowAt(py)
		sv := clamp01(((float32(py)+0.5)*invScale-roiY)*invROIH) * float32(srcH)
		for px := bounds.Min.X; px < bounds.Max.X; px++ {
			lx, ly, clipCov, okU := evalPixelClipAndLocal(sc, tgt, xf, it.ClipIdx, zB, px, py, invScale, scale)
			if !okU {
				continue
			}
			cov := clamp01(0.5-evalItemBoxSDF(it, flags, lx, ly)*pxScale) * clipCov
			if cov <= 0 {
				continue
			}
			su := clamp01(((float32(px)+0.5)*invScale-roiX)*invROIW) * float32(srcW)
			var br, bg, bb, ba float32
			if nearest {
				br, bg, bb, ba = sampleRGBA8Nearest(srcBuf, srcStride, sb, su, sv)
			} else {
				br, bg, bb, ba = sampleRGBA8Box(srcBuf, srcStride, sb, su, sv)
			}
			if hasTint {
				invTA := 1.0 - tint[3]
				br, bg, bb, ba = tint[0]+br*invTA, tint[1]+bg*invTA, tint[2]+bb*invTA, tint[3]+ba*invTA
			}
			blendLerpPremul(row[(px-ox)*4:], br, bg, bb, ba, cov)
			tgt.depth[tgt.depthIndex(px, py)] = zB
		}
	}
}
