package software

import (
	"math"

	"github.com/ekesti/etch/gfx/gpu"
	"github.com/ekesti/etch/gfx/scene"
)

func makeCustomRGBASampler(pix []byte, width, height, stride int, nearest bool) texSampler {
	return makeImageSampler(gpu.ImageEntry{
		Pix: pix, Width: width, Height: height, Stride: stride, Format: gpu.FormatRGBA8Premul,
	}, [4]float32{0, 0, 1, 1}, true, nearest)
}

func (r *Renderer) drawCustom(sc *scene.GPUScene, tgt *renderTarget, it scene.Item, xf scene.TransformGPU, flags scene.ItemFlags, paramID scene.ParamID, aux uint8, zB float32, res gpu.Resources, scale float32) {
	if res.Materials == nil {
		return
	}
	bits := math.Float32bits(it.Extra0)
	matID, bindID := uint16(bits&0xFFFF), uint16(bits>>16)
	if matID == 0 && aux != 0 {
		matID = uint16(aux)
	}
	if matID == 0 && paramID != 0 && flags&scene.FlagParamColor == 0 && int(paramID) >= len(sc.Params) {
		matID = uint16(paramID)
	}
	matEntry, ok := res.Materials.Get(matID)
	if matID == 0 || !ok || matEntry.Desc.SoftwareFrag == nil {
		return
	}
	mat := matEntry.Desc
	bounds := itemPixelBounds(it, xf, 0, scale, tgt.rect())
	if bounds.Empty() {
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
		if roiTgt := r.findROITarget(xf, it, 0); roiTgt != nil && roiTgt.width > 0 && roiTgt.height > 0 {
			s0 = makeCustomRGBASampler(roiTgt.buf, roiTgt.width, roiTgt.height, roiTgt.stride, nearest)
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
	invIW, invIH, invScale, ox := 1.0/iw, 1.0/ih, 1.0/scale, tgt.originX
	in := gpu.CustomFragInput{
		SizePx: [2]float32{iw * scale, ih * scale}, Color: it.Color0, U0: it.Param, U1: u1, U2: u2,
		SampleTex0: s0.sampleNormalized, SampleTex1: s1.sampleNormalized, SampleTex2: s2.sampleNormalized, SampleTex3: s3.sampleNormalized,
	}

	for py := bounds.Min.Y; py < bounds.Max.Y; py++ {
		row := tgt.rowAt(py)
		for px := bounds.Min.X; px < bounds.Max.X; px++ {
			lx, ly, clipCov, okU := evalPixelClipAndLocal(sc, tgt, xf, it.ClipIdx, zB, px, py, invScale, scale)
			if !okU || lx < it.Geom[0] || lx >= it.Geom[0]+iw || ly < it.Geom[1] || ly >= it.Geom[1]+ih {
				continue
			}
			in.LocalPx = [2]float32{(lx - it.Geom[0]) * scale, (ly - it.Geom[1]) * scale}
			in.UV = [2]float32{(lx - it.Geom[0]) * invIW, (ly - it.Geom[1]) * invIH}
			col := mat.SoftwareFrag(in)
			dst := row[(px-ox)*4:]
			sr, sg, sb, sa := clamp01(col[0]*clipCov), clamp01(col[1]*clipCov), clamp01(col[2]*clipCov), clamp01(col[3]*clipCov)
			switch mat.BlendMode {
			case gpu.MaterialBlendOpaque:
				blendLerpPremul(dst, clamp01(col[0]), clamp01(col[1]), clamp01(col[2]), clamp01(col[3]), clipCov)
			case gpu.MaterialBlendAdd:
				dst[0], dst[1], dst[2], dst[3] = toUint8(clamp01(float32(dst[0])*inv255+sr)), toUint8(clamp01(float32(dst[1])*inv255+sg)), toUint8(clamp01(float32(dst[2])*inv255+sb)), toUint8(clamp01(float32(dst[3])*inv255+sa))
			default:
				blendOverPremul(dst, sr, sg, sb, sa)
			}
			tgt.depth[tgt.depthIndex(px, py)] = zB
		}
	}
}
