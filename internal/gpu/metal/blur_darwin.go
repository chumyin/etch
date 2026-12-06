//go:build darwin

package metal

import (
	"fmt"
	"image"
	"math"
	"unsafe"

	"github.com/ekesti/etch/gfx/gpu"
	"github.com/ekesti/etch/gfx/scene"
)

type blurUniforms struct {
	boundsPx     [4]float32
	radiiPx      [4]float32
	tint         [4]float32
	sharpUVXform [4]float32
	texelX       float32
	texelY       float32
	radiusPx     float32
	opacity      float32
	hasTint      uint32
	layerID      uint32
	scale        float32
	clipCount    uint32
	aux0         float32
	aux1         float32
	aux2         float32
	flags        uint32
	colorFilter  [4]float32
}

const blurPyramidLevels = 3

func kawaseLevels(radiusPx float32) int {
	if radiusPx <= 0 {
		return 0
	}
	levels := 1
	if radiusPx > 3 {
		levels = 2
	}
	if radiusPx > 10 {
		levels = 3
	}
	return levels
}

func (r *Renderer) blurDamageBounds(p scene.Primitive, layer scene.LayerGPU, xforms3D []scene.Transform3DGPU, scale float32, batchClip image.Rectangle) (blurClip, compositeROI image.Rectangle) {
	blurBoundsPx, _, ok := gpu.CustomBackdropBoxPx(p, layer, xforms3D, scale)
	if !ok {
		return image.Rectangle{}, image.Rectangle{}
	}
	blurClip = blurBoundsPx.Intersect(batchClip)
	if blurClip.Empty() {
		return blurClip, image.Rectangle{}
	}
	for _, dr := range r.dirtyRects {
		area := blurClip.Intersect(dr)
		if !area.Empty() {
			compositeROI = compositeROI.Union(area)
		}
	}
	return blurClip, compositeROI
}

func (r *Renderer) captureBackdropCustom(
	cmd id,
	t mtlTargetInfo,
	p scene.Primitive,
	layer scene.LayerGPU,
	xforms3D []scene.Transform3DGPU,
	scale, blurRadiusDIP float32,
	frame uint64,
) (tex id, ok bool, err error) {
	rawBoxPx, rScale, boxOK := gpu.CustomBackdropBoxPx(p, layer, xforms3D, scale)
	targetRect := image.Rect(t.origX, t.origY, t.origX+t.w, t.origY+t.h)
	if !boxOK || rawBoxPx.Intersect(targetRect).Empty() {
		return 0, false, nil
	}
	bw, bh := rawBoxPx.Dx(), rawBoxPx.Dy()
	if bw <= 0 || bh <= 0 {
		return 0, false, nil
	}

	copyPSO, err := r.pipeline(psoCopyROI, false)
	if err != nil {
		return 0, false, err
	}

	blurPx := max(blurRadiusDIP*rScale*scale, 0)
	levels := kawaseLevels(blurPx)
	if levels <= 0 {
		boxIdx := r.acquirePassRT(bw, bh, frame)
		boxTex := r.passRTs[boxIdx].tex
		r.bu = blurUniforms{
			texelX: float32(rawBoxPx.Min.X - t.origX),
			texelY: float32(rawBoxPx.Min.Y - t.origY),
		}
		r.runFullscreenFilter(cmd, boxTex, bw, bh, image.Rect(0, 0, bw, bh), copyPSO, t.tex)
		return boxTex, true, nil
	}

	pad := int(math.Ceil(float64(blurPx*2))) + 8
	paddedROI := rawBoxPx.Inset(-pad).Intersect(targetRect)
	if paddedROI.Empty() {
		paddedROI = targetRect
	}
	pw, ph := paddedROI.Dx(), paddedROI.Dy()
	padIdx := r.acquirePassRT(pw, ph, frame)
	r.bu = blurUniforms{
		texelX: float32(paddedROI.Min.X - t.origX),
		texelY: float32(paddedROI.Min.Y - t.origY),
	}
	r.runFullscreenFilter(cmd, r.passRTs[padIdx].tex, pw, ph, image.Rect(0, 0, pw, ph), copyPSO, t.tex)

	blurredIdx, err := r.encodeElementBlur(cmd, padIdx, blurPx, frame)
	if err != nil {
		r.passRTs[padIdx].inUse = false
		return 0, false, err
	}
	boxIdx := r.acquirePassRT(bw, bh, frame)
	boxTex := r.passRTs[boxIdx].tex
	r.bu = blurUniforms{
		texelX: float32(rawBoxPx.Min.X - paddedROI.Min.X),
		texelY: float32(rawBoxPx.Min.Y - paddedROI.Min.Y),
	}
	r.runFullscreenFilter(cmd, boxTex, bw, bh, image.Rect(0, 0, bw, bh), copyPSO, r.passRTs[blurredIdx].tex)
	r.passRTs[blurredIdx].inUse = false
	return boxTex, true, nil
}

func clampedUVRect(valid image.Rectangle, texW, texH int) [4]float32 {
	if texW <= 0 || texH <= 0 || valid.Empty() {
		return [4]float32{}
	}
	invW := 1.0 / float32(texW)
	invH := 1.0 / float32(texH)
	u0 := (float32(valid.Min.X) + 0.5) * invW
	v0 := (float32(valid.Min.Y) + 0.5) * invH
	u1 := (float32(valid.Max.X) - 0.5) * invW
	v1 := (float32(valid.Max.Y) - 0.5) * invH
	if u1 < u0 {
		u0 = (float32(valid.Min.X) + float32(valid.Max.X)) * 0.5 * invW
		u1 = u0
	}
	if v1 < v0 {
		v0 = (float32(valid.Min.Y) + float32(valid.Max.Y)) * 0.5 * invH
		v1 = v0
	}
	return [4]float32{u0, v0, u1, v1}
}

func mipScissorRect(fullROI image.Rectangle, shift uint, dstW, dstH, padMip int) image.Rectangle {
	mipRect := image.Rect(0, 0, dstW, dstH)
	sc := image.Rect(
		(fullROI.Min.X>>shift)-padMip,
		(fullROI.Min.Y>>shift)-padMip,
		((fullROI.Max.X+(1<<shift)-1)>>shift)+padMip,
		((fullROI.Max.Y+(1<<shift)-1)>>shift)+padMip,
	).Intersect(mipRect)
	if sc.Empty() {
		return mipRect
	}
	return sc
}

func (r *Renderer) encodeBackdropBlur(
	cmd id,
	t mtlTargetInfo,
	p scene.Primitive,
	layerID scene.LayerID,
	layer scene.LayerGPU,
	params []scene.ParamEntry,
	clipCount uint32,
	scale float32,
	blurClip, compositeROI image.Rectangle,
	clipTex id,
	hasClipMask uint32,
	frame uint64,
) (id, error) {
	rScale := float32(1)
	if !layer.IsTransform3D() {
		_, _, rScale = gpu.TransformScale(layer.Transform)
	}
	radiusPx := p.Extra[0] * rScale * scale
	if radiusPx < 0 {
		radiusPx = 0
	}

	downPSO, err := r.pipeline(psoBlurDown, false)
	if err != nil {
		return 0, err
	}
	compPSO, err := r.pipelineDepth(psoBackdropComposite, t.needStencil, t.needDepth)
	if err != nil {
		return 0, err
	}

	targetRect := image.Rect(t.origX, t.origY, t.origX+t.w, t.origY+t.h)
	pad := int(math.Ceil(float64(radiusPx*2))) + 8
	fullROI := image.Rect(
		compositeROI.Min.X-pad,
		compositeROI.Min.Y-pad,
		compositeROI.Max.X+pad,
		compositeROI.Max.Y+pad,
	).Intersect(targetRect)
	localROI := fullROI.Sub(image.Pt(t.origX, t.origY))
	if localROI.Empty() {
		localROI = image.Rect(0, 0, t.w, t.h)
	}

	if r.transientSharpIdx >= 0 && r.transientSharpIdx < len(r.passRTs) {
		r.passRTs[r.transientSharpIdx].inUse = false
	}
	r.transientSharpIdx = -1

	isProgressive := p.Flags&scene.PrimFlagProgressiveBlur != 0
	var compositeTex id
	var compositeSampler = r.dev.samplerLinear
	var sharpXform [4]float32
	var maxProgLevel uint32
	var transientMipIdxs [blurPyramidLevels]int
	var transientMipCount int
	var useSharpUV bool

	levels := kawaseLevels(radiusPx)
	if isProgressive {
		copyPSO, err := r.pipeline(psoCopyROI, false)
		if err != nil {
			return 0, err
		}
		roiW := max(localROI.Dx(), 1)
		roiH := max(localROI.Dy(), 1)
		progLevels := gpu.ProgressiveLevels(radiusPx, roiW, roiH)
		mipCount := progLevels + 1
		pyrIdx := r.acquireMipPassRT(roiW, roiH, mipCount, frame)
		tmpIdx := -1
		var upPSO id
		if progLevels > 0 {
			upPSO, err = r.pipeline(psoBlurUp, false)
			if err != nil {
				return 0, err
			}
			tmpIdx = r.acquirePoolPassRTWithMips(&r.progTmpRTs, max(roiW>>1, 1), max(roiH>>1, 1), progLevels, frame)
		}
		pyrRT := &r.passRTs[pyrIdx]
		r.transientSharpIdx = pyrIdx
		compositeTex = pyrRT.tex
		compositeSampler = r.dev.samplerTrilinear
		maxProgLevel = uint32(progLevels)

		invW := 1.0 / float32(roiW)
		invH := 1.0 / float32(roiH)
		sharpXform = [4]float32{
			-float32(localROI.Min.X) * invW,
			-float32(localROI.Min.Y) * invH,
			invW,
			invH,
		}

		mip0Tex := pyrRT.mipViews[0]
		if mip0Tex == 0 {
			mip0Tex = pyrRT.tex
		}
		r.bu = blurUniforms{
			texelX: float32(localROI.Min.X),
			texelY: float32(localROI.Min.Y),
		}
		r.runFullscreenFilter(cmd, mip0Tex, roiW, roiH, image.Rect(0, 0, roiW, roiH), copyPSO, t.tex)

		if progLevels > 0 {
			tmpRT := &r.progTmpRTs[tmpIdx]
			srcTex := mip0Tex
			srcW, srcH := roiW, roiH
			for lvl := 1; lvl <= progLevels; lvl++ {
				dstW := max(roiW>>uint(lvl), 1)
				dstH := max(roiH>>uint(lvl), 1)
				tmpTex := tmpRT.mipViews[lvl-1]
				if tmpTex == 0 {
					tmpTex = tmpRT.tex
				}
				dstTex := pyrRT.mipViews[lvl]
				sc := image.Rect(0, 0, dstW, dstH)
				r.bu = blurUniforms{
					boundsPx: clampedUVRect(image.Rect(0, 0, srcW, srcH), srcW, srcH),
					texelX:   0.5 / float32(srcW),
					texelY:   0.5 / float32(srcH),
				}
				r.runFullscreenFilter(cmd, tmpTex, dstW, dstH, sc, downPSO, srcTex)
				r.bu = blurUniforms{
					boundsPx: clampedUVRect(sc, dstW, dstH),
					texelX:   0.9 / float32(dstW),
					texelY:   0.9 / float32(dstH),
				}
				r.runFullscreenFilter(cmd, dstTex, dstW, dstH, sc, upPSO, tmpTex)
				srcTex = dstTex
				srcW, srcH = dstW, dstH
			}
			tmpRT.inUse = false
		}
	} else if levels == 0 {
		copyPSO, err := r.pipeline(psoCopyROI, false)
		if err != nil {
			return 0, err
		}
		roiW := max(localROI.Dx(), 1)
		roiH := max(localROI.Dy(), 1)
		copyIdx := r.acquirePassRT(roiW, roiH, frame)
		r.transientSharpIdx = copyIdx
		compositeTex = r.passRTs[copyIdx].tex
		useSharpUV = true

		invW := 1.0 / float32(roiW)
		invH := 1.0 / float32(roiH)
		sharpXform = [4]float32{
			-float32(localROI.Min.X) * invW,
			-float32(localROI.Min.Y) * invH,
			invW,
			invH,
		}
		r.bu = blurUniforms{
			texelX: float32(localROI.Min.X),
			texelY: float32(localROI.Min.Y),
		}
		r.runFullscreenFilter(cmd, compositeTex, roiW, roiH, image.Rect(0, 0, roiW, roiH), copyPSO, t.tex)
	} else {
		upPSO, err := r.pipeline(psoBlurUp, false)
		if err != nil {
			return 0, err
		}

		useRootMips := t.w == r.width && t.h == r.height
		var mips [blurPyramidLevels]id
		if useRootMips {
			r.ensureBlurPyramid(levels)
			mips = r.blurMips
		} else {
			transientMipCount = levels
			for lvl := 0; lvl < levels; lvl++ {
				mw := max(t.w>>uint(lvl+1), 1)
				mh := max(t.h>>uint(lvl+1), 1)
				mIdx := r.acquirePassRT(mw, mh, frame)
				transientMipIdxs[lvl] = mIdx
				mips[lvl] = r.passRTs[mIdx].tex
			}
		}

		// Downsample pyramid: targetTex -> mips[0] -> ...
		var validRects [blurPyramidLevels]image.Rectangle
		srcValid := image.Rect(0, 0, t.w, t.h)
		srcTex := t.tex
		srcW, srcH := t.w, t.h
		for lvl := 0; lvl < levels; lvl++ {
			shift := uint(lvl + 1)
			dstW := max(t.w>>shift, 1)
			dstH := max(t.h>>shift, 1)
			dstTex := mips[lvl]
			scRect := mipScissorRect(localROI, shift, dstW, dstH, 4*(levels-lvl)+4)
			validRects[lvl] = scRect
			r.bu = blurUniforms{
				boundsPx: clampedUVRect(srcValid, srcW, srcH),
				texelX:   0.5 / float32(srcW),
				texelY:   0.5 / float32(srcH),
			}
			r.runFullscreenFilter(cmd, dstTex, dstW, dstH, scRect, downPSO, srcTex)
			srcTex = dstTex
			srcW, srcH = dstW, dstH
			srcValid = scRect
		}

		// Upsample tent filters back to mips[0].
		for lvl := levels - 1; lvl > 0; lvl-- {
			srcTex = mips[lvl]
			srcW = max(t.w>>(lvl+1), 1)
			srcH = max(t.h>>(lvl+1), 1)
			dstTex := mips[lvl-1]
			dstW := max(t.w>>uint(lvl), 1)
			dstH := max(t.h>>uint(lvl), 1)
			scRect := validRects[lvl-1]
			r.bu = blurUniforms{
				boundsPx: clampedUVRect(validRects[lvl], srcW, srcH),
				texelX:   0.5 / float32(srcW),
				texelY:   0.5 / float32(srcH),
			}
			r.runFullscreenFilter(cmd, dstTex, dstW, dstH, scRect, upPSO, srcTex)
		}
		compositeTex = mips[0]
	}

	tint := gpu.ResolvePrimitiveColor(p, params)
	hasTint := uint32(0)
	if p.ParamID != 0 || p.Flags&scene.PrimFlagInlineColor != 0 {
		hasTint = 1
	}
	blurFlags := uint32(0)
	if p.Flags&scene.PrimFlagSquircle != 0 {
		blurFlags |= 1
	}
	if p.Flags&scene.PrimFlagBevel != 0 {
		blurFlags |= 8
	}
	if isProgressive {
		blurFlags |= 2 | (maxProgLevel << 8)
	}
	if hasClipMask != 0 {
		blurFlags |= 4
	}
	if useSharpUV {
		blurFlags |= 16
	}
	var cf [4]float32
	if p.ExtraParamID != 0 && int(p.ExtraParamID) < len(params) {
		cf = params[p.ExtraParamID].Scalars
	}
	r.bu = blurUniforms{
		boundsPx:     [4]float32{p.Bounds[0] * scale, p.Bounds[1] * scale, p.Bounds[2] * scale, p.Bounds[3] * scale},
		radiiPx:      [4]float32{p.UVOrRadii[0] * scale, p.UVOrRadii[1] * scale, p.UVOrRadii[2] * scale, p.UVOrRadii[3] * scale},
		tint:         tint,
		sharpUVXform: sharpXform,
		texelX:       float32(t.origX),
		texelY:       float32(t.origY),
		radiusPx:     radiusPx,
		opacity:      layer.Opacity,
		hasTint:      hasTint,
		layerID:      uint32(layerID),
		scale:        scale,
		clipCount:    clipCount,
		aux0:         p.Extra[1],
		aux1:         p.Extra[2],
		aux2:         p.Extra[3],
		flags:        blurFlags,
		colorFilter:  cf,
	}

	enc := r.beginRenderPass(cmd, t.tex, t.w, t.h, mtlLoadActionLoad, t.stencilTex, t.depthTex)
	if enc == 0 {
		return 0, fmt.Errorf("metal: failed to begin backdrop composite encoder")
	}
	msg1(enc, selSetRenderPipelineState, uintptr(compPSO))
	if t.needStencil || t.needDepth {
		msg1(enc, selSetDepthStencilState, uintptr(r.dev.dssDisabled))
	}
	slabs := t.slabs
	if slabs == nil {
		slabs = &r.slabs
	}
	msg3(enc, selSetFragmentBufferOffsetAtIndex, uintptr(slabs.layers[r.curSlot].buf), 0, 1)
	msg3(enc, selSetFragmentBufferOffsetAtIndex, uintptr(slabs.clips[r.curSlot].buf), 0, 2)
	if xBuf := slabs.xforms3D[r.curSlot].buf; xBuf != 0 {
		msg3(enc, selSetFragmentBufferOffsetAtIndex, uintptr(xBuf), 0, 3)
	}
	msg2(enc, selSetFragmentTextureAtIndex, uintptr(compositeTex), 0)
	if clipTex != 0 {
		msg2(enc, selSetFragmentTextureAtIndex, uintptr(clipTex), 1)
	}
	msg2(enc, selSetFragmentSamplerStateAtIndex, uintptr(compositeSampler), 0)
	msg3(enc, selSetFragmentBytesLengthAtIndex, uintptr(unsafe.Pointer(&r.bu)), unsafe.Sizeof(r.bu), 0)

	lastScissor := mtlScissorRect{X: 0, Y: 0, Width: uint64(t.w), Height: uint64(t.h)}
	for _, dr := range r.dirtyRects {
		area := blurClip.Intersect(dr).Sub(image.Pt(t.origX, t.origY))
		if area.Empty() {
			continue
		}
		scRect := rectToScissor(area)
		if scRect != lastScissor {
			setScissor(enc, scRect)
			lastScissor = scRect
		}
		msg3(enc, selDrawPrimitivesVertexStartCount, uintptr(mtlPrimitiveTypeTriangle), 0, 3)
	}
	for lvl := 0; lvl < transientMipCount; lvl++ {
		r.passRTs[transientMipIdxs[lvl]].inUse = false
	}
	return enc, nil
}

func (r *Renderer) encodeElementBlur(cmd id, srcRTIdx int, radiusPx float32, frame uint64) (int, error) {
	levels := kawaseLevels(radiusPx)
	if levels == 0 {
		return srcRTIdx, nil
	}
	srcRT := r.passRTs[srcRTIdx]
	w, h := srcRT.w, srcRT.h
	downPSO, err := r.pipeline(psoBlurDown, false)
	if err != nil {
		return srcRTIdx, err
	}
	upPSO, err := r.pipeline(psoBlurUp, false)
	if err != nil {
		return srcRTIdx, err
	}

	var mipIdxs [blurPyramidLevels]int
	curTex := srcRT.tex
	curW, curH := w, h
	for lvl := 0; lvl < levels; lvl++ {
		shift := uint(lvl + 1)
		mw := max(w>>shift, 1)
		mh := max(h>>shift, 1)
		mIdx := r.acquirePassRT(mw, mh, frame)
		mipIdxs[lvl] = mIdx
		mipTex := r.passRTs[mIdx].tex
		r.bu = blurUniforms{
			boundsPx: clampedUVRect(image.Rect(0, 0, curW, curH), curW, curH),
			texelX:   0.5 / float32(curW),
			texelY:   0.5 / float32(curH),
		}
		r.runFullscreenFilter(cmd, mipTex, mw, mh, image.Rect(0, 0, mw, mh), downPSO, curTex)
		curTex = mipTex
		curW, curH = mw, mh
	}
	for lvl := levels - 1; lvl > 0; lvl-- {
		sIdx := mipIdxs[lvl]
		dIdx := mipIdxs[lvl-1]
		sRT := r.passRTs[sIdx]
		dRT := r.passRTs[dIdx]
		r.bu = blurUniforms{
			boundsPx: clampedUVRect(image.Rect(0, 0, sRT.w, sRT.h), sRT.w, sRT.h),
			texelX:   0.5 / float32(sRT.w),
			texelY:   0.5 / float32(sRT.h),
		}
		r.runFullscreenFilter(cmd, dRT.tex, dRT.w, dRT.h, image.Rect(0, 0, dRT.w, dRT.h), upPSO, sRT.tex)
	}
	dstIdx := r.acquirePassRT(w, h, frame)
	dstTex := r.passRTs[dstIdx].tex
	mip0 := r.passRTs[mipIdxs[0]]
	r.bu = blurUniforms{
		boundsPx: clampedUVRect(image.Rect(0, 0, mip0.w, mip0.h), mip0.w, mip0.h),
		texelX:   0.5 / float32(mip0.w),
		texelY:   0.5 / float32(mip0.h),
	}
	r.runFullscreenFilter(cmd, dstTex, w, h, image.Rect(0, 0, w, h), upPSO, mip0.tex)

	for lvl := 0; lvl < levels; lvl++ {
		r.passRTs[mipIdxs[lvl]].inUse = false
	}
	r.passRTs[srcRTIdx].inUse = false
	return dstIdx, nil
}

func (r *Renderer) runFullscreenFilter(cmd, dstTex id, dstW, dstH int, scRect image.Rectangle, pso, srcTex id) {
	r.ensureBlurRPD()
	if dstTex != r.blurColorTex {
		msg1(r.blurColorAtt, selSetTexture, uintptr(dstTex))
		r.blurColorTex = dstTex
	}

	enc := msg1(cmd, selRenderCommandEncoderWithDesc, uintptr(r.blurRPD))
	if enc == 0 {
		return
	}
	if scRect.Min.X != 0 || scRect.Min.Y != 0 || scRect.Dx() != dstW || scRect.Dy() != dstH {
		setScissor(enc, rectToScissor(scRect))
	}
	msg1(enc, selSetRenderPipelineState, uintptr(pso))
	msg2(enc, selSetFragmentTextureAtIndex, uintptr(srcTex), 0)
	msg2(enc, selSetFragmentSamplerStateAtIndex, uintptr(r.dev.samplerLinear), 0)
	msg3(enc, selSetFragmentBytesLengthAtIndex, uintptr(unsafe.Pointer(&r.bu)), unsafe.Sizeof(r.bu), 0)
	msg3(enc, selDrawPrimitivesVertexStartCount, uintptr(mtlPrimitiveTypeTriangle), 0, 3)
	msg0(enc, selEndEncoding)
}

func (r *Renderer) markBlurMipsVolatile() uint64 {
	var total uint64
	bpp := r.pixelFormatBPP()
	for i := range blurPyramidLevels {
		if r.blurMips[i] == 0 {
			continue
		}
		if !r.blurMipsVolatile[i] {
			msg1(r.blurMips[i], selSetPurgeableState, uintptr(mtlPurgeableStateVolatile))
			r.blurMipsVolatile[i] = true
		}
		mw := max(r.width>>(i+1), 1)
		mh := max(r.height>>(i+1), 1)
		total += uint64(mw*mh) * bpp
	}
	return total
}

func (r *Renderer) ensureBlurPyramid(levels int) {
	if levels > blurPyramidLevels {
		levels = blurPyramidLevels
	}
	for i := 0; i < levels; i++ {
		if r.blurMips[i] != 0 {
			if r.blurMipsVolatile[i] {
				r.blurMipsVolatile[i] = false
				prev := msg1(r.blurMips[i], selSetPurgeableState, uintptr(mtlPurgeableStateNonVolatile))
				if uint64(prev) == mtlPurgeableStateEmpty {
					if r.blurColorTex == r.blurMips[i] {
						if r.blurColorAtt != 0 {
							msg1(r.blurColorAtt, selSetTexture, 0)
						}
						r.blurColorTex = 0
					}
					releaseObj(r.blurMips[i])
					r.blurMips[i] = 0
				}
			}
			if r.blurMips[i] != 0 {
				continue
			}
		}
		mw := max(r.width>>(i+1), 1)
		mh := max(r.height>>(i+1), 1)
		r.blurMips[i] = createPrivateTexture2D(
			r.dev.mtlDev,
			r.pixelFmt,
			mw, mh,
			mtlTextureUsageRenderTarget|mtlTextureUsageShaderRead,
		)
		r.blurMipsVolatile[i] = false
	}
}

func (r *Renderer) releaseBlurPyramid() {
	for i := range blurPyramidLevels {
		r.blurMipsVolatile[i] = false
		if r.blurMips[i] != 0 {
			if r.blurColorTex == r.blurMips[i] {
				if r.blurColorAtt != 0 {
					msg1(r.blurColorAtt, selSetTexture, 0)
				}
				r.blurColorTex = 0
			}
			releaseObj(r.blurMips[i])
			r.blurMips[i] = 0
		}
	}
}
