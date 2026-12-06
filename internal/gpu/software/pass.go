package software

import (
	"image"
	"math"

	"github.com/ekesti/etch/gfx/gpu"
	"github.com/ekesti/etch/gfx/scene"
)

func (r *Renderer) acquireExportRT(exportID uint16, bounds image.Rectangle) *transientRT {
	w, h := bounds.Dx(), bounds.Dy()
	need := w * h * 4
	if r.exportRTs == nil {
		r.exportRTs = make(map[uint16]*transientRT, 4)
	}
	rt := r.exportRTs[exportID]
	if rt == nil {
		rt = &transientRT{}
		r.exportRTs[exportID] = rt
	}
	if cap(rt.backing) < need {
		rt.backing = make([]byte, need)
	} else {
		rt.backing = rt.backing[:need]
		clear(rt.backing)
	}
	rt.inUse = true
	rt.target = renderTarget{
		buf:     rt.backing,
		width:   w,
		height:  h,
		stride:  w * 4,
		originX: bounds.Min.X,
		originY: bounds.Min.Y,
	}
	return rt
}

// ExportPassTexture returns a zero-copy ExternalTextureDesc backed by the
// persistent CPU pixel buffer of an exported PassExport target.
func (r *Renderer) ExportPassTexture(exportID uint16) (gpu.ExternalTextureDesc, bool) {
	if r == nil || exportID == 0 || r.exportRTs == nil {
		return gpu.ExternalTextureDesc{}, false
	}
	rt := r.exportRTs[exportID]
	if rt == nil || rt.target.width <= 0 || rt.target.height <= 0 || len(rt.target.buf) < rt.target.width*rt.target.height*4 {
		return gpu.ExternalTextureDesc{}, false
	}
	return gpu.ExternalTextureDesc{
		Kind:          gpu.ExternalHandleSoftwareBuffer,
		Width:         rt.target.width,
		Height:        rt.target.height,
		Format:        gpu.TexFormatRGBA8Premul,
		Premultiplied: true,
		BackendHint:   gpu.BackendSoftware,
		CPUPixels:     rt.target.buf,
		CPUStride:     rt.target.stride,
	}, true
}

// ReadbackExportPass copies the exported PassExport RGBA8 pixels into dst.
func (r *Renderer) ReadbackExportPass(exportID uint16, dst []byte) (stride, width, height int, ok bool) {
	if r == nil || exportID == 0 || r.exportRTs == nil {
		return 0, 0, 0, false
	}
	rt := r.exportRTs[exportID]
	if rt == nil || rt.target.width <= 0 || rt.target.height <= 0 {
		return 0, 0, 0, false
	}
	stride = rt.target.stride
	width = rt.target.width
	height = rt.target.height
	need := stride * height
	if len(dst) < need || len(rt.target.buf) < need {
		return stride, width, height, false
	}
	copy(dst[:need], rt.target.buf[:need])
	return stride, width, height, true
}

func (r *Renderer) acquireTransientRT(bounds image.Rectangle) int {
	w, h := bounds.Dx(), bounds.Dy()
	need := w * h * 4
	best := -1
	for i := range r.rtPool {
		if !r.rtPool[i].inUse {
			best = i
			if cap(r.rtPool[i].backing) >= need {
				break
			}
		}
	}
	if best == -1 {
		r.rtPool = append(r.rtPool, transientRT{})
		best = len(r.rtPool) - 1
	}
	rt := &r.rtPool[best]
	if cap(rt.backing) < need {
		rt.backing = make([]byte, need)
	} else {
		rt.backing = rt.backing[:need]
		clear(rt.backing)
	}
	rt.inUse = true
	rt.target = renderTarget{
		buf:     rt.backing,
		width:   w,
		height:  h,
		stride:  w * 4,
		originX: bounds.Min.X,
		originY: bounds.Min.Y,
	}
	return best
}

func (r *Renderer) releaseTransientRTs() {
	for i := range r.rtPool {
		r.rtPool[i].inUse = false
	}
}

func (r *Renderer) renderPassGraph(plan *scene.FramePlan, res gpu.Resources, scale float32, frame uint64, stats *gpu.FrameStats) {
	numPasses := len(plan.Passes)
	if cap(r.passRTIdx) < numPasses {
		r.passRTIdx = make([]int, numPasses)
	} else {
		r.passRTIdx = r.passRTIdx[:numPasses]
	}
	if cap(r.passExportIDs) < numPasses {
		r.passExportIDs = make([]uint16, numPasses)
	} else {
		r.passExportIDs = r.passExportIDs[:numPasses]
	}
	for i := range r.passRTIdx {
		r.passRTIdx[i] = -1
		r.passExportIDs[i] = 0
	}

	rootTarget := r.target
	rootDirty := r.dirtyRects
	rootUnion := r.damageUnion
	defer func() {
		r.target = rootTarget
		r.dirtyRects = rootDirty
		r.damageUnion = rootUnion
		r.releaseTransientRTs()
	}()

	for passIdx := range plan.Passes {
		pn := &plan.Passes[passIdx]
		ops := pn.Ops(plan)

		if pn.Kind == scene.PassRoot {
			r.target = rootTarget
			r.dirtyRects = rootDirty
			r.damageUnion = rootUnion

			var bgCover image.Rectangle
			if len(ops) > 0 && ops[0].Kind == scene.OpDrawBatches {
				firstBatches := plan.Batches[ops[0].BatchStart : ops[0].BatchStart+ops[0].BatchCount]
				bgCover = firstOpaqueBackgroundCover(firstBatches, plan, scale, r.width, r.height, res)
			}
			for _, dr := range r.dirtyRects {
				if !dr.In(bgCover) {
					clearTargetRectRGBA(&r.target, dr)
				}
			}

			for i := range ops {
				op := &ops[i]
				if op.Kind == scene.OpDrawBatches {
					batches := plan.Batches[op.BatchStart : op.BatchStart+op.BatchCount]
					r.renderBatchRange(batches, plan, res, scale, frame, stats)
				} else {
					r.compositePassOp(op, res, stats)
				}
			}
			continue
		}

		if pn.BoundsPx.Empty() {
			continue
		}
		var passRT *transientRT
		if pn.Kind == scene.PassExport && pn.ExportID != 0 {
			r.passExportIDs[passIdx] = pn.ExportID
			passRT = r.acquireExportRT(pn.ExportID, pn.BoundsPx)
		} else {
			rtIdx := r.acquireTransientRT(pn.BoundsPx)
			r.passRTIdx[passIdx] = rtIdx
			passRT = &r.rtPool[rtIdx]
		}
		r.target = passRT.target
		r.passDirtyScratch[0] = pn.BoundsPx
		r.dirtyRects = r.passDirtyScratch[:1]
		r.damageUnion = pn.BoundsPx

		for i := range ops {
			op := &ops[i]
			if op.Kind == scene.OpDrawBatches {
				batches := plan.Batches[op.BatchStart : op.BatchStart+op.BatchCount]
				r.renderBatchRange(batches, plan, res, scale, frame, stats)
			} else {
				r.compositePassOp(op, res, stats)
			}
		}

		if (pn.Kind == scene.PassBlur || pn.Kind == scene.PassExport) && pn.BlurRadius > 0 {
			stats.BlurPasses++
			r.blurRenderTargetKawase(&passRT.target, pn.BlurRadius)
		}
	}
}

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

func (r *Renderer) compositePassOp(op *scene.PassOp, res gpu.Resources, stats *gpu.FrameStats) {
	if op.BoundsPx.Empty() || int(op.PassIndex) >= len(r.passRTIdx) {
		return
	}
	var srcRT *renderTarget
	if expID := r.passExportIDs[op.PassIndex]; expID != 0 {
		if ert := r.exportRTs[expID]; ert != nil {
			srcRT = &ert.target
		}
	} else if srcIdx := r.passRTIdx[op.PassIndex]; srcIdx >= 0 {
		srcRT = &r.rtPool[srcIdx].target
	}
	if srcRT == nil {
		return
	}
	if op.EffectMaterial != 0 {
		r.compositeCustomPassOp(op, srcRT, res, stats)
		return
	}

	var cf [4]float32
	if op.HasColorFilter {
		cf = [4]float32{op.ColorFilter[0], op.ColorFilter[1], op.ColorFilter[2], 1}
	}

	var maskRT *renderTarget
	var maskRect image.Rectangle
	hasMask := op.MaskMode != scene.MaskNone
	if hasMask && op.MaskPass != scene.PassNone && int(op.MaskPass) < len(r.passRTIdx) {
		if mIdx := r.passRTIdx[op.MaskPass]; mIdx >= 0 {
			maskRT = &r.rtPool[mIdx].target
			maskRect = maskRT.rect()
		}
	}

	bounds := op.BoundsPx.Intersect(srcRT.rect()).Intersect(r.target.rect())
	if bounds.Empty() {
		return
	}

	opacity := clamp01(op.Opacity)
	oxDst := r.target.originX
	oxSrc := srcRT.originX
	blend := op.Blend
	// SrcIn, DstIn, SrcOut modify dst even where src alpha is 0!
	skipZeroSrc := blend != scene.BlendSrcIn && blend != scene.BlendDstIn && blend != scene.BlendSrcOut

	for _, dr := range r.dirtyRects {
		area := bounds.Intersect(dr)
		if area.Empty() {
			continue
		}
		for py := area.Min.Y; py < area.Max.Y; py++ {
			dstRow := r.target.rowAt(py)
			srcRow := srcRT.rowAt(py)
			var maskRow []byte
			maskRowValid := maskRT != nil && py >= maskRect.Min.Y && py < maskRect.Max.Y
			if maskRowValid {
				maskRow = maskRT.rowAt(py)
			}

			for px := area.Min.X; px < area.Max.X; px++ {
				sOff := (px - oxSrc) * 4
				sr0 := float32(srcRow[sOff+0]) * inv255
				sg0 := float32(srcRow[sOff+1]) * inv255
				sb0 := float32(srcRow[sOff+2]) * inv255
				sa0 := float32(srcRow[sOff+3]) * inv255
				if cf[3] != 0 {
					sr0, sg0, sb0 = applyColorFilterPremul(sr0, sg0, sb0, sa0, cf)
				}
				sa := sa0 * opacity
				sr := sr0 * opacity
				sg := sg0 * opacity
				sb := sb0 * opacity

				if hasMask {
					var mr, mg, mb, ma float32
					if maskRowValid && px >= maskRect.Min.X && px < maskRect.Max.X {
						mOff := (px - maskRT.originX) * 4
						mr = float32(maskRow[mOff+0]) * inv255
						mg = float32(maskRow[mOff+1]) * inv255
						mb = float32(maskRow[mOff+2]) * inv255
						ma = float32(maskRow[mOff+3]) * inv255
					}
					var maskCov float32
					switch op.MaskMode {
					case scene.MaskAlpha:
						maskCov = ma
					case scene.MaskLuminance:
						maskCov = clamp01(0.2126*mr + 0.7152*mg + 0.0722*mb)
					case scene.MaskInvertedAlpha:
						maskCov = 1.0 - ma
					}
					sr *= maskCov
					sg *= maskCov
					sb *= maskCov
					sa *= maskCov
				}

				if skipZeroSrc && sa <= 0 {
					continue
				}

				dstPx := dstRow[(px-oxDst)*4:]
				if blend == scene.BlendNormal {
					blendOverPremul(dstPx, sr, sg, sb, sa)
					continue
				}

				drVal := float32(dstPx[0]) * inv255
				dgVal := float32(dstPx[1]) * inv255
				dbVal := float32(dstPx[2]) * inv255
				daVal := float32(dstPx[3]) * inv255
				or, og, ob, oa := evalBlendMode(blend, sr, sg, sb, sa, drVal, dgVal, dbVal, daVal)
				oa = clamp01(oa)
				dstPx[0] = toUint8(min(max(or, 0), oa))
				dstPx[1] = toUint8(min(max(og, 0), oa))
				dstPx[2] = toUint8(min(max(ob, 0), oa))
				dstPx[3] = toUint8(oa)
			}
		}
	}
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
