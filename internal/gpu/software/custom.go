package software

import (
	"image"

	"github.com/ekesti/etch/gfx/gpu"
	"github.com/ekesti/etch/gfx/scene"
)

func makeCustomRGBASampler(pix []byte, width, height, stride int, nearest bool) texSampler {
	return makeImageSampler(gpu.ImageEntry{
		Pix: pix, Width: width, Height: height, Stride: stride, Format: gpu.FormatRGBA8Premul,
	}, [4]float32{0, 0, 1, 1}, true, nearest)
}

func (r *Renderer) drawCustom(sc *scene.GPUScene, tgt *renderTarget, seq uint32, it scene.Item, xf scene.TransformGPU, flags scene.ItemFlags, paramID scene.ParamID, aux uint8, zB float32, res gpu.Resources, scale float32) {
	if res.Materials == nil {
		return
	}
	matID, bindID := scene.ResolveCustomItem(sc, seq)
	matEntry, ok := res.Materials.Get(matID)
	if matID == 0 || !ok || matEntry.Desc.SoftwareFrag == nil {
		return
	}
	mat := matEntry.Desc
	hasRadii := it.Extra0 != 0 || flags&(scene.FlagRadii4Packed|scene.FlagSquircle|scene.FlagBevel) != 0
	padLocal := float32(0)
	if hasRadii {
		padLocal = 1.5 * xf.InvScaleMax
	}
	bounds := itemPixelBounds(it, xf, padLocal, scale, tgt.rect())
	if !r.intersectsDirty(tgt, bounds) {
		return
	}

	var texIDs [gpu.MaxCustomTextures]uint16
	var backdropBlur float32
	readsBackdrop := mat.ReadsBackdrop
	if bindID > 0 && int(bindID) < len(sc.CustomBindings) {
		cb := sc.CustomBindings[bindID]
		texIDs, backdropBlur = cb.Tex, cb.BackdropBlur
		if cb.Flags&scene.CustomBindBackdrop != 0 {
			readsBackdrop = true
		}
	}
	nearest := flags&scene.FlagFilterNearest != 0
	var s0, s1, s2, s3 texSampler
	if readsBackdrop {
		iw, ih := it.Geom[2], it.Geom[3]
		if roiTgt := r.findROITarget(xf, it, 0); roiTgt != nil && roiTgt.width > 0 && roiTgt.height > 0 && roiTgt.roi.W > 0 && roiTgt.roi.H > 0 {
			u0 := (it.Geom[0] - float32(roiTgt.roi.X)) / float32(roiTgt.roi.W)
			v0 := (it.Geom[1] - float32(roiTgt.roi.Y)) / float32(roiTgt.roi.H)
			du := iw / float32(roiTgt.roi.W)
			dv := ih / float32(roiTgt.roi.H)
			s0 = makeImageSampler(gpu.ImageEntry{
				Pix: roiTgt.buf, Width: roiTgt.width, Height: roiTgt.height, Stride: roiTgt.stride, Format: gpu.FormatRGBA8Premul,
			}, [4]float32{u0, v0, du, dv}, true, nearest)
		} else {
			bw, bh := bounds.Dx(), bounds.Dy()
			bStride := bw * 4
			if need := bStride * bh; cap(r.customBack) < need {
				r.customBack = make([]byte, need)
			} else {
				r.customBack = r.customBack[:need]
			}
			copyTargetRectClampedRGBA(r.customBack, bStride, tgt, bounds.Min.X, bounds.Min.Y, bw, bh)
			if backdropBlur > 0 {
				r.gaussianBlurRGBA8(r.customBack, bw, bh, bStride, backdropBlur*scale)
			}
			s0 = makeCustomRGBASampler(r.customBack, bw, bh, bStride, nearest)
		}
	} else {
		s0 = makeExternalTexSampler(res.Textures, texIDs[0], [4]float32{0, 0, 1, 1}, nearest)
	}
	s1 = makeExternalTexSampler(res.Textures, texIDs[1], [4]float32{0, 0, 1, 1}, nearest)
	s2 = makeExternalTexSampler(res.Textures, texIDs[2], [4]float32{0, 0, 1, 1}, nearest)
	s3 = makeExternalTexSampler(res.Textures, texIDs[3], [4]float32{0, 0, 1, 1}, nearest)

	var u1, u2 [4]float32
	if int(paramID) > 0 && int(paramID) < len(sc.Params) {
		u1, u2 = sc.Params[paramID].Color, sc.Params[paramID].Scalars
	}
	iw, ih := it.Geom[2], it.Geom[3]
	if iw <= 0 || ih <= 0 {
		return
	}
	pxScale, invIW, invIH, invScale, ox := scale/max(xf.InvScaleMax, 1e-4), 1.0/iw, 1.0/ih, 1.0/scale, tgt.originX
	in := gpu.CustomFragInput{
		SizePx: [2]float32{iw * scale, ih * scale}, Color: it.Color0, U0: it.Param, U1: u1, U2: u2,
		SampleTex0: s0.sampleNormalized, SampleTex1: s1.sampleNormalized, SampleTex2: s2.sampleNormalized, SampleTex3: s3.sampleNormalized,
	}

	r.forEachClippedRect(tgt, bounds, func(sub image.Rectangle) {
		for py := sub.Min.Y; py < sub.Max.Y; py++ {
			row := tgt.rowAt(py)
			for px := sub.Min.X; px < sub.Max.X; px++ {
				lx, ly, clipCov, okU := evalPixelClipAndLocal(sc, tgt, xf, it.ClipIdx, zB, px, py, invScale, scale)
				if !okU {
					continue
				}
				cov := float32(1)
				if hasRadii {
					cov = clamp01(0.5 - evalItemBoxSDF(it, flags, lx, ly)*pxScale)
				} else if lx < it.Geom[0] || lx >= it.Geom[0]+iw || ly < it.Geom[1] || ly >= it.Geom[1]+ih {
					cov = 0
				}
				cov *= clipCov
				if cov <= 0 {
					continue
				}
				in.LocalPx = [2]float32{(lx - it.Geom[0]) * scale, (ly - it.Geom[1]) * scale}
				in.UV = [2]float32{(lx - it.Geom[0]) * invIW, (ly - it.Geom[1]) * invIH}
				col := mat.SoftwareFrag(in)
				dst := row[(px-ox)*4:]
				sr, sg, sb, sa := clamp01(col[0]*cov), clamp01(col[1]*cov), clamp01(col[2]*cov), clamp01(col[3]*cov)
				switch mat.BlendMode {
				case gpu.MaterialBlendOpaque:
					blendLerpPremul(dst, clamp01(col[0]), clamp01(col[1]), clamp01(col[2]), clamp01(col[3]), cov)
				case gpu.MaterialBlendAdd:
					dst[0], dst[1], dst[2], dst[3] = toUint8(clamp01(float32(dst[0])*inv255+sr)), toUint8(clamp01(float32(dst[1])*inv255+sg)), toUint8(clamp01(float32(dst[2])*inv255+sb)), toUint8(clamp01(float32(dst[3])*inv255+sa))
				default:
					blendOverPremul(dst, sr, sg, sb, sa)
				}
				tgt.depth[tgt.depthIndex(px, py)] = zB
			}
		}
	})
}
