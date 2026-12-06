//go:build (linux || darwin) && !android && (amd64 || arm64)

package vulkan

import (
	"image"
	"math"
	"unsafe"

	"github.com/ekesti/etch/gfx/gpu"
	"github.com/ekesti/etch/gfx/scene"
	"github.com/ekesti/etch/internal/os/driver"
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

func blurMipROI(bx0, by0, bx1, by1 float32, fullW, fullH, dstW, dstH, padMip int) vkRect2D {
	if fullW <= 0 || fullH <= 0 || dstW <= 0 || dstH <= 0 {
		return vkRect2D{}
	}
	sx := float64(dstW) / float64(fullW)
	sy := float64(dstH) / float64(fullH)
	x0 := max(int(math.Floor(float64(bx0)*sx))-padMip, 0)
	y0 := max(int(math.Floor(float64(by0)*sy))-padMip, 0)
	x1 := min(int(math.Ceil(float64(bx1)*sx))+padMip, dstW)
	y1 := min(int(math.Ceil(float64(by1)*sy))+padMip, dstH)
	if x1 <= x0 || y1 <= y0 {
		return vkRect2D{}
	}
	return vkRect2D{
		Offset: vkOffset2D{X: int32(x0), Y: int32(y0)},
		Extent: vkExtent2D{Width: uint32(x1 - x0), Height: uint32(y1 - y0)},
	}
}

func (r *Renderer) encodeElementBlur(cmd vkCommandBuffer, srcRTIdx int, radiusPx float32, frame uint64) (int, error) {
	levels := kawaseLevels(radiusPx)
	if levels == 0 {
		return srcRTIdx, nil
	}
	downPSO, err := r.pipeline(psoBlurDown, stencilModeNone)
	if err != nil {
		return srcRTIdx, err
	}
	upPSO, err := r.pipeline(psoBlurUp, stencilModeNone)
	if err != nil {
		return srcRTIdx, err
	}
	srcRT := &r.passRTs[srcRTIdx]
	w, h := srcRT.w, srcRT.h

	var mipIdxs [blurPyramidLevels]int
	acquiredMips := 0
	releaseAcquiredMips := func() {
		for i := 0; i < acquiredMips; i++ {
			r.passRTs[mipIdxs[i]].inUse = false
		}
	}
	curDS := srcRT.tex.descSet
	curW, curH := w, h
	for lvl := 0; lvl < levels; lvl++ {
		shift := uint(lvl + 1)
		mw := max(w>>shift, 1)
		mh := max(h>>shift, 1)
		mIdx, ok := r.acquirePassRT(mw, mh, frame)
		if !ok {
			releaseAcquiredMips()
			return srcRTIdx, nil
		}
		mipIdxs[lvl] = mIdx
		acquiredMips++
		r.bu = blurUniforms{
			boundsPx: clampedUVRect(image.Rect(0, 0, curW, curH), curW, curH),
			texelX:   0.5 / float32(curW),
			texelY:   0.5 / float32(curH),
		}
		r.runFullscreenFilter(cmd, &r.passRTs[mIdx].tex, mw, mh,
			vkRect2D{Extent: vkExtent2D{Width: uint32(mw), Height: uint32(mh)}}, downPSO, curDS, true)
		curDS = r.passRTs[mIdx].tex.descSet
		curW, curH = mw, mh
	}
	for lvl := levels - 1; lvl > 0; lvl-- {
		sIdx := mipIdxs[lvl]
		dIdx := mipIdxs[lvl-1]
		sRT := &r.passRTs[sIdx]
		dRT := &r.passRTs[dIdx]
		r.bu = blurUniforms{
			boundsPx: clampedUVRect(image.Rect(0, 0, sRT.w, sRT.h), sRT.w, sRT.h),
			texelX:   0.5 / float32(sRT.w),
			texelY:   0.5 / float32(sRT.h),
		}
		r.runFullscreenFilter(cmd, &dRT.tex, dRT.w, dRT.h,
			vkRect2D{Extent: vkExtent2D{Width: uint32(dRT.w), Height: uint32(dRT.h)}}, upPSO, sRT.tex.descSet, true)
	}
	dstIdx, ok := r.acquirePassRT(w, h, frame)
	if !ok {
		releaseAcquiredMips()
		return srcRTIdx, nil
	}
	mip0 := &r.passRTs[mipIdxs[0]]
	r.bu = blurUniforms{
		boundsPx: clampedUVRect(image.Rect(0, 0, mip0.w, mip0.h), mip0.w, mip0.h),
		texelX:   0.5 / float32(mip0.w),
		texelY:   0.5 / float32(mip0.h),
	}
	r.runFullscreenFilter(cmd, &r.passRTs[dstIdx].tex, w, h,
		vkRect2D{Extent: vkExtent2D{Width: uint32(w), Height: uint32(h)}}, upPSO, mip0.tex.descSet, true)

	for lvl := 0; lvl < levels; lvl++ {
		r.passRTs[mipIdxs[lvl]].inUse = false
	}
	r.passRTs[srcRTIdx].inUse = false
	return dstIdx, nil
}

func (r *Renderer) encodeBackdropBlur(
	cmd vkCommandBuffer,
	t vkTargetInfo,
	p *scene.Primitive,
	layer *scene.LayerGPU,
	params []scene.ParamEntry,
	xforms3D []scene.Transform3DGPU,
	scale float32,
	clipCount uint32,
	batchClip image.Rectangle,
	damageUnion image.Rectangle,
	clipDS vkDescriptorSet,
	hasClipMask uint32,
	frame uint64,
) (reopened bool, err error) {
	rScale := float32(1)
	if !layer.IsTransform3D() {
		_, _, rScale = gpu.TransformScale(layer.Transform)
	}
	radiusPx := p.Extra[0] * rScale * scale
	if radiusPx < 0 {
		radiusPx = 0
	}
	var bx0, by0, bx1, by1 float32
	if layer.IsTransform3D() {
		idx := int(layer.Transform[0])
		if idx < 0 || idx >= len(xforms3D) {
			return false, nil
		}
		wb, ok := scene.ProjectRect(xforms3D[idx].M, driver.RectF{
			X: float64(p.Bounds[0]),
			Y: float64(p.Bounds[1]),
			W: float64(p.Bounds[2]),
			H: float64(p.Bounds[3]),
		})
		if !ok {
			return false, nil
		}
		bx0 = float32(wb.X) * scale
		by0 = float32(wb.Y) * scale
		bx1 = float32(wb.X+wb.W) * scale
		by1 = float32(wb.Y+wb.H) * scale
	} else {
		x0, y0 := p.Bounds[0], p.Bounds[1]
		x1, y1 := x0+p.Bounds[2], y0+p.Bounds[3]
		tx0 := layer.Transform[0]*x0 + layer.Transform[2]*y0 + layer.Transform[4]
		ty0 := layer.Transform[1]*x0 + layer.Transform[3]*y0 + layer.Transform[5]
		tx1 := layer.Transform[0]*x1 + layer.Transform[2]*y0 + layer.Transform[4]
		ty1 := layer.Transform[1]*x1 + layer.Transform[3]*y0 + layer.Transform[5]
		tx2 := layer.Transform[0]*x0 + layer.Transform[2]*y1 + layer.Transform[4]
		ty2 := layer.Transform[1]*x0 + layer.Transform[3]*y1 + layer.Transform[5]
		tx3 := layer.Transform[0]*x1 + layer.Transform[2]*y1 + layer.Transform[4]
		ty3 := layer.Transform[1]*x1 + layer.Transform[3]*y1 + layer.Transform[5]
		bx0 = min(tx0, min(tx1, min(tx2, tx3))) * scale
		by0 = min(ty0, min(ty1, min(ty2, ty3))) * scale
		bx1 = max(tx0, max(tx1, max(tx2, tx3))) * scale
		by1 = max(ty0, max(ty1, max(ty2, ty3))) * scale
	}

	padPx := max(int(math.Ceil(float64(radiusPx*2))), 8)
	damagedROI := damageUnion.Inset(-padPx).Intersect(batchClip)
	targetRect := image.Rect(t.origX, t.origY, t.origX+t.w, t.origY+t.h)
	blurRect := image.Rect(
		int(math.Floor(float64(bx0))),
		int(math.Floor(float64(by0))),
		int(math.Ceil(float64(bx1))),
		int(math.Ceil(float64(by1))),
	).Intersect(damagedROI).Intersect(targetRect)
	if blurRect.Empty() {
		return false, nil
	}

	downPSO, err := r.pipeline(psoBlurDown, stencilModeNone)
	if err != nil {
		return false, err
	}
	stComp := uint8(stencilModeNone)
	if t.stencilVW != 0 {
		stComp = stencilModeDisabled
	}
	dm := uint8(depthModeNone)
	if t.needDepth {
		dm = depthModeAttDisabled
	}
	clipSpec := clipSpecNone
	if layer.HasClipChain() || layer.ClipTier() != scene.ClipNone {
		clipSpec = clipSpecActive
	}
	compPSO, err := r.pipelineSpec(psoBackdropComposite, clipSpec, stComp, dm)
	if err != nil {
		return false, err
	}

	localBlur := blurRect.Sub(image.Pt(t.origX, t.origY))
	rx0 := float32(localBlur.Min.X)
	ry0 := float32(localBlur.Min.Y)
	rx1 := float32(localBlur.Max.X)
	ry1 := float32(localBlur.Max.Y)

	isProgressive := p.Flags&scene.PrimFlagProgressiveBlur != 0

	// Acquire all needed pipelines and render targets BEFORE ending dynamic
	// rendering so any early exit leaves the active render pass intact.
	var (
		upPSO       vkPipeline
		copyPSO     vkPipeline
		localROI    image.Rectangle
		roiW, roiH  int
		progLevels  int
		pyrIdx      = -1
		tmpIdx      = -1
		kawLevels   int
		useRootMips bool
		mipPassIdxs [blurPyramidLevels]int
		snapIdx     = -1
		copyIdx     = -1
		useSharpUV  bool
		copyROI     image.Rectangle
	)

	if isProgressive {
		if !t.canTransferSrc && !t.canSample {
			return false, nil
		}
		localROI = localBlur.Inset(-padPx).Intersect(image.Rect(0, 0, t.w, t.h))
		if localROI.Empty() {
			localROI = image.Rect(0, 0, t.w, t.h)
		}
		roiW = max(localROI.Dx(), 1)
		roiH = max(localROI.Dy(), 1)
		progLevels = gpu.ProgressiveLevels(radiusPx, roiW, roiH)
		if progLevels > 0 {
			upPSO, err = r.pipeline(psoBlurUp, stencilModeNone)
			if err != nil {
				return false, err
			}
		}
		if !t.canTransferSrc {
			copyPSO, err = r.pipeline(psoPassComposite, stencilModeNone)
			if err != nil {
				return false, err
			}
		}
		var ok bool
		pyrIdx, ok = r.acquireMipPassRT(roiW, roiH, progLevels+1, frame)
		if !ok {
			return false, nil
		}
		if progLevels > 0 {
			tmpIdx, ok = r.acquirePoolPassRTWithMips(&r.progTmpRTs, max(roiW>>1, 1), max(roiH>>1, 1), progLevels, frame)
			if !ok {
				r.passRTs[pyrIdx].inUse = false
				return false, nil
			}
		}
	} else {
		if !t.canSample && !t.canTransferSrc {
			return false, nil
		}
		kawLevels = kawaseLevels(radiusPx)
		if kawLevels == 0 {
			localROI = localBlur.Intersect(image.Rect(0, 0, t.w, t.h))
			if localROI.Empty() {
				localROI = image.Rect(0, 0, t.w, t.h)
			}
			roiW = max(localROI.Dx(), 1)
			roiH = max(localROI.Dy(), 1)
			if !t.canTransferSrc {
				copyPSO, err = r.pipeline(psoPassComposite, stencilModeNone)
				if err != nil {
					return false, err
				}
			}
			var ok bool
			copyIdx, ok = r.acquirePassRT(roiW, roiH, frame)
			if !ok {
				return false, nil
			}
			useSharpUV = true
		} else {
			upPSO, err = r.pipeline(psoBlurUp, stencilModeNone)
			if err != nil {
				return false, err
			}
			useRootMips = t.w == r.width && t.h == r.height
			if useRootMips {
				kawLevels = r.ensureBlurPyramid(kawLevels)
				if kawLevels <= 0 {
					return false, nil
				}
			} else {
				for lvl := 0; lvl < kawLevels; lvl++ {
					mw := max(t.w>>uint(lvl+1), 1)
					mh := max(t.h>>uint(lvl+1), 1)
					mIdx, ok := r.acquirePassRT(mw, mh, frame)
					if !ok {
						for j := 0; j < lvl; j++ {
							r.passRTs[mipPassIdxs[j]].inUse = false
						}
						return false, nil
					}
					mipPassIdxs[lvl] = mIdx
				}
			}
			if !t.canSample {
				snapPad := max(padPx, (4*kawLevels+4)*2+8)
				copyROI = localBlur.Inset(-snapPad).Intersect(image.Rect(0, 0, t.w, t.h))
				var ok bool
				if !copyROI.Empty() {
					snapIdx, ok = r.acquirePassRT(t.w, t.h, frame)
				}
				if !ok || copyROI.Empty() {
					if !useRootMips {
						for lvl := 0; lvl < kawLevels; lvl++ {
							r.passRTs[mipPassIdxs[lvl]].inUse = false
						}
					}
					return false, nil
				}
			}
		}
	}

	vkCall1NoPtr(r.dev.dp.cmdEndRendering, cmd)
	if r.transientSnapIdx >= 0 && r.transientSnapIdx < len(r.passRTs) {
		r.passRTs[r.transientSnapIdx].inUse = false
	}
	r.transientSnapIdx = -1

	var compositeDS vkDescriptorSet
	var sharpXform [4]float32
	var maxProgLevel uint32

	if isProgressive {
		pyr := &r.passRTs[pyrIdx]
		r.transientSnapIdx = pyrIdx
		compositeDS = pyr.tex.descSet
		maxProgLevel = uint32(progLevels)
		invW := 1.0 / float32(roiW)
		invH := 1.0 / float32(roiH)
		sharpXform = [4]float32{
			-float32(localROI.Min.X) * invW,
			-float32(localROI.Min.Y) * invH,
			invW,
			invH,
		}

		prevLayout := pyr.tex.layout
		if t.canTransferSrc {
			r.cmdCopyImageRegion(cmd,
				t.img, vkImageLayoutColorAttachmentOptimal,
				pyr.tex.img, prevLayout, vkImageLayoutShaderReadOnlyOptimal,
				vkOffset3D{X: int32(localROI.Min.X), Y: int32(localROI.Min.Y)},
				vkOffset3D{},
				uint32(roiW), uint32(roiH),
			)
		} else {
			cmdTransitionImage(r.dev, cmd, &r.barScratch, t.img, vkImageAspectColorBit,
				vkImageLayoutColorAttachmentOptimal, vkImageLayoutShaderReadOnlyOptimal,
				vkAccessColorAttachmentWriteBit, vkAccessShaderReadBit,
				vkPipelineStageColorAttachmentOutputBit, vkPipelineStageFragmentShaderBit)
			mip0VW := pyr.mipViews[0]
			if mip0VW == 0 {
				mip0VW = pyr.tex.view
			}
			r.bu = blurUniforms{
				boundsPx: [4]float32{-float32(localROI.Min.X), -float32(localROI.Min.Y), float32(t.w), float32(t.h)},
				opacity:  1,
			}
			r.runFullscreenFilterView(cmd, pyr.tex.img, mip0VW, 0, roiW, roiH,
				vkRect2D{Extent: vkExtent2D{Width: uint32(roiW), Height: uint32(roiH)}},
				copyPSO, r.dev.plPassComposite, t.ds, r.store.whiteTex.descSet, prevLayout, true)
			cmdTransitionImage(r.dev, cmd, &r.barScratch, t.img, vkImageAspectColorBit,
				vkImageLayoutShaderReadOnlyOptimal, vkImageLayoutColorAttachmentOptimal,
				vkAccessShaderReadBit, vkAccessColorAttachmentReadBit|vkAccessColorAttachmentWriteBit,
				vkPipelineStageFragmentShaderBit, vkPipelineStageColorAttachmentOutputBit)
		}
		pyr.tex.layout = vkImageLayoutShaderReadOnlyOptimal

		if progLevels > 0 {
			tmp := &r.progTmpRTs[tmpIdx]
			tmpPrevLayout := tmp.tex.layout
			srcDS := pyr.mipDS[0]
			if srcDS == 0 {
				srcDS = pyr.tex.descSet
			}
			srcW, srcH := roiW, roiH
			for lvl := 1; lvl <= progLevels; lvl++ {
				dstW := max(roiW>>uint(lvl), 1)
				dstH := max(roiH>>uint(lvl), 1)
				tmpVW := tmp.mipViews[lvl-1]
				tmpDS := tmp.mipDS[lvl-1]
				if tmpVW == 0 {
					tmpVW = tmp.tex.view
					tmpDS = tmp.tex.descSet
				}
				roi := vkRect2D{Extent: vkExtent2D{Width: uint32(dstW), Height: uint32(dstH)}}
				r.bu = blurUniforms{
					boundsPx: clampedUVRect(image.Rect(0, 0, srcW, srcH), srcW, srcH),
					texelX:   0.5 / float32(srcW),
					texelY:   0.5 / float32(srcH),
				}
				r.runFullscreenFilterView(cmd, tmp.tex.img, tmpVW, uint32(lvl-1), dstW, dstH,
					roi, downPSO, r.dev.plBlur, srcDS, 0, tmpPrevLayout, true)
				r.bu = blurUniforms{
					boundsPx: clampedUVRect(image.Rect(0, 0, dstW, dstH), dstW, dstH),
					texelX:   0.9 / float32(dstW),
					texelY:   0.9 / float32(dstH),
				}
				r.runFullscreenFilterView(cmd, pyr.tex.img, pyr.mipViews[lvl], uint32(lvl), dstW, dstH,
					roi, upPSO, r.dev.plBlur, tmpDS, 0, prevLayout, true)
				srcDS = pyr.mipDS[lvl]
				srcW, srcH = dstW, dstH
			}
			tmp.tex.layout = vkImageLayoutShaderReadOnlyOptimal
			tmp.inUse = false
		}
	} else if kawLevels == 0 {
		dstRT := &r.passRTs[copyIdx]
		r.transientSnapIdx = copyIdx
		compositeDS = dstRT.tex.descSet
		invW := 1.0 / float32(roiW)
		invH := 1.0 / float32(roiH)
		sharpXform = [4]float32{
			-float32(localROI.Min.X) * invW,
			-float32(localROI.Min.Y) * invH,
			invW,
			invH,
		}
		prevLayout := dstRT.tex.layout
		if t.canTransferSrc {
			r.cmdCopyImageRegion(cmd,
				t.img, vkImageLayoutColorAttachmentOptimal,
				dstRT.tex.img, prevLayout, vkImageLayoutShaderReadOnlyOptimal,
				vkOffset3D{X: int32(localROI.Min.X), Y: int32(localROI.Min.Y)},
				vkOffset3D{},
				uint32(roiW), uint32(roiH),
			)
		} else {
			cmdTransitionImage(r.dev, cmd, &r.barScratch, t.img, vkImageAspectColorBit,
				vkImageLayoutColorAttachmentOptimal, vkImageLayoutShaderReadOnlyOptimal,
				vkAccessColorAttachmentWriteBit, vkAccessShaderReadBit,
				vkPipelineStageColorAttachmentOutputBit, vkPipelineStageFragmentShaderBit)
			r.bu = blurUniforms{
				boundsPx: [4]float32{-float32(localROI.Min.X), -float32(localROI.Min.Y), float32(t.w), float32(t.h)},
				opacity:  1,
			}
			r.runFullscreenFilterView(cmd, dstRT.tex.img, dstRT.tex.view, 0, roiW, roiH,
				vkRect2D{Extent: vkExtent2D{Width: uint32(roiW), Height: uint32(roiH)}},
				copyPSO, r.dev.plPassComposite, t.ds, r.store.whiteTex.descSet, prevLayout, true)
			cmdTransitionImage(r.dev, cmd, &r.barScratch, t.img, vkImageAspectColorBit,
				vkImageLayoutShaderReadOnlyOptimal, vkImageLayoutColorAttachmentOptimal,
				vkAccessShaderReadBit, vkAccessColorAttachmentReadBit|vkAccessColorAttachmentWriteBit,
				vkPipelineStageFragmentShaderBit, vkPipelineStageColorAttachmentOutputBit)
		}
		dstRT.tex.layout = vkImageLayoutShaderReadOnlyOptimal
	} else {
		levels := kawLevels
		var mips [blurPyramidLevels]*vkTex
		if useRootMips {
			for lvl := 0; lvl < levels; lvl++ {
				mips[lvl] = &r.blurMips[lvl]
			}
		} else {
			for lvl := 0; lvl < levels; lvl++ {
				mips[lvl] = &r.passRTs[mipPassIdxs[lvl]].tex
			}
		}

		var snapDS vkDescriptorSet
		if !t.canSample {
			r.cmdCopyImageRegion(cmd,
				t.img, vkImageLayoutColorAttachmentOptimal,
				r.passRTs[snapIdx].tex.img, r.passRTs[snapIdx].tex.layout, vkImageLayoutShaderReadOnlyOptimal,
				vkOffset3D{X: int32(copyROI.Min.X), Y: int32(copyROI.Min.Y)},
				vkOffset3D{X: int32(copyROI.Min.X), Y: int32(copyROI.Min.Y)},
				uint32(copyROI.Dx()), uint32(copyROI.Dy()),
			)
			r.passRTs[snapIdx].tex.layout = vkImageLayoutShaderReadOnlyOptimal
			r.transientSnapIdx = snapIdx
			snapDS = r.passRTs[snapIdx].tex.descSet
		}

		srcDS := t.ds
		if !t.canSample {
			srcDS = snapDS
		} else {
			r.blurBars[0] = vkImageMemoryBarrier{
				SType:               vkStructureTypeImageMemoryBarrier,
				SrcAccessMask:       vkAccessColorAttachmentWriteBit,
				DstAccessMask:       vkAccessShaderReadBit,
				OldLayout:           vkImageLayoutColorAttachmentOptimal,
				NewLayout:           vkImageLayoutShaderReadOnlyOptimal,
				SrcQueueFamilyIndex: vkQueueFamilyIgnored,
				DstQueueFamilyIndex: vkQueueFamilyIgnored,
				Image:               t.img,
				SubresourceRange: vkImageSubresourceRange{
					AspectMask: vkImageAspectColorBit,
					LevelCount: 1,
					LayerCount: 1,
				},
			}
			srcStage := vkFlags(vkPipelineStageColorAttachmentOutputBit)
			barCount := 1
			for lvl := 0; lvl < levels; lvl++ {
				m := mips[lvl]
				if m.img == 0 {
					continue
				}
				if m.layout == vkImageLayoutShaderReadOnlyOptimal {
					srcStage |= vkPipelineStageFragmentShaderBit
				}
				r.blurBars[barCount] = vkImageMemoryBarrier{
					SType:               vkStructureTypeImageMemoryBarrier,
					SrcAccessMask:       0,
					DstAccessMask:       vkAccessColorAttachmentWriteBit,
					OldLayout:           vkImageLayoutUndefined,
					NewLayout:           vkImageLayoutColorAttachmentOptimal,
					SrcQueueFamilyIndex: vkQueueFamilyIgnored,
					DstQueueFamilyIndex: vkQueueFamilyIgnored,
					Image:               m.img,
					SubresourceRange: vkImageSubresourceRange{
						AspectMask: vkImageAspectColorBit,
						LevelCount: 1,
						LayerCount: 1,
					},
				}
				m.layout = vkImageLayoutColorAttachmentOptimal
				barCount++
			}
			vkCall10(r.dev.dp.cmdPipelineBarrier, cmd,
				uintptr(srcStage),
				uintptr(vkPipelineStageFragmentShaderBit|vkPipelineStageColorAttachmentOutputBit),
				0, 0, 0, 0, 0,
				uintptr(barCount), uintptr(unsafe.Pointer(&r.blurBars[0])))
		}

		var validRects [blurPyramidLevels]image.Rectangle
		srcValid := image.Rect(0, 0, t.w, t.h)
		if !t.canSample {
			srcValid = copyROI
		}
		srcW, srcH := t.w, t.h
		for lvl := 0; lvl < levels; lvl++ {
			dstW := max(t.w>>uint(lvl+1), 1)
			dstH := max(t.h>>uint(lvl+1), 1)
			dstTex := mips[lvl]
			roi := blurMipROI(rx0, ry0, rx1, ry1, t.w, t.h, dstW, dstH, 4*(levels-lvl)+4)
			roiRect := image.Rect(int(roi.Offset.X), int(roi.Offset.Y), int(roi.Offset.X)+int(roi.Extent.Width), int(roi.Offset.Y)+int(roi.Extent.Height))
			validRects[lvl] = roiRect
			r.bu = blurUniforms{
				boundsPx: clampedUVRect(srcValid, srcW, srcH),
				texelX:   0.5 / float32(srcW),
				texelY:   0.5 / float32(srcH),
			}
			r.runFullscreenFilter(cmd, dstTex, dstW, dstH, roi, downPSO, srcDS, !t.canSample)
			srcDS = dstTex.descSet
			srcW, srcH = dstW, dstH
			srcValid = roiRect
		}

		for lvl := levels - 1; lvl > 0; lvl-- {
			srcDS = mips[lvl].descSet
			srcW = max(t.w>>(lvl+1), 1)
			srcH = max(t.h>>(lvl+1), 1)
			dstTex := mips[lvl-1]
			dstW := max(t.w>>lvl, 1)
			dstH := max(t.h>>lvl, 1)
			roi := blurMipROI(rx0, ry0, rx1, ry1, t.w, t.h, dstW, dstH, 4*(levels-(lvl-1))+4)
			r.bu = blurUniforms{
				boundsPx: clampedUVRect(validRects[lvl], srcW, srcH),
				texelX:   0.5 / float32(srcW),
				texelY:   0.5 / float32(srcH),
			}
			r.runFullscreenFilter(cmd, dstTex, dstW, dstH, roi, upPSO, srcDS, true)
		}

		if t.canSample {
			cmdTransitionImage(r.dev, cmd, &r.barScratch, t.img, vkImageAspectColorBit,
				vkImageLayoutShaderReadOnlyOptimal, vkImageLayoutColorAttachmentOptimal,
				vkAccessShaderReadBit, vkAccessColorAttachmentReadBit|vkAccessColorAttachmentWriteBit,
				vkPipelineStageFragmentShaderBit, vkPipelineStageColorAttachmentOutputBit)
		}
		compositeDS = mips[0].descSet
	}

	tint := gpu.ResolvePrimitiveColor(*p, params)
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
		layerID:      uint32(p.LayerID),
		scale:        scale,
		clipCount:    clipCount,
		aux0:         p.Extra[1],
		aux1:         p.Extra[2],
		aux2:         p.Extra[3],
		flags:        blurFlags,
		colorFilter:  cf,
	}

	reopenArea := image.Rect(0, 0, t.w, t.h)
	if !damageUnion.Empty() {
		if clamped := damageUnion.Sub(image.Pt(t.origX, t.origY)).Intersect(reopenArea); !clamped.Empty() {
			reopenArea = clamped
		}
	}
	r.beginDynamicRenderingRect(cmd, t.vw, t.depthVW, t.stencilVW, t.w, t.h, reopenArea, vkAttachmentLoadOpLoad, vkAttachmentLoadOpClear)
	vkCall3NoPtr(r.dev.dp.cmdBindPipeline, cmd, vkPipelineBindPointGraphics, uintptr(compPSO))
	effClipDS := clipDS
	if effClipDS == 0 {
		effClipDS = r.store.whiteTex.descSet
	}
	slabs := t.slabs
	if slabs == nil {
		slabs = &r.slabs
	}
	r.backdropDSScratch = [3]vkDescriptorSet{
		slabs.descSets[r.curSlot],
		compositeDS,
		effClipDS,
	}
	vkCall8(r.dev.dp.cmdBindDescriptorSets, cmd, vkPipelineBindPointGraphics,
		uintptr(r.dev.plBackdrop), 0, 3, uintptr(unsafe.Pointer(&r.backdropDSScratch[0])), 0, 0)
	vkCall6(r.dev.dp.cmdPushConstants, cmd, uintptr(r.dev.plBackdrop),
		vkShaderStageFragmentBit, 0, unsafe.Sizeof(r.bu), uintptr(unsafe.Pointer(&r.bu)))

	blurScissor := image.Rect(
		int(math.Floor(float64(bx0)))-2,
		int(math.Floor(float64(by0)))-2,
		int(math.Ceil(float64(bx1)))+2,
		int(math.Ceil(float64(by1)))+2,
	).Intersect(batchClip).Intersect(targetRect)

	for _, dr := range r.dirtyRects {
		area := blurScissor.Intersect(dr).Sub(image.Pt(t.origX, t.origY))
		if area.Empty() {
			continue
		}
		r.scRectScratch = vkRect2D{
			Offset: vkOffset2D{X: int32(area.Min.X), Y: int32(area.Min.Y)},
			Extent: vkExtent2D{Width: uint32(area.Dx()), Height: uint32(area.Dy())},
		}
		vkCall4(r.dev.dp.cmdSetScissor, cmd, 0, 1, uintptr(unsafe.Pointer(&r.scRectScratch)))
		vkCall5NoPtr(r.dev.dp.cmdDraw, cmd, 3, 1, 0, 0)
	}
	return true, nil
}

func (r *Renderer) runFullscreenFilter(cmd vkCommandBuffer, dstTex *vkTex, dstW, dstH int, roi vkRect2D, pso vkPipeline, srcDS vkDescriptorSet, needsPreBarrier bool) {
	r.runFullscreenFilterViewEx(cmd, dstTex.img, dstTex.view, 0, dstW, dstH, roi, pso, r.dev.plBlur, srcDS, 0, dstTex.layout, needsPreBarrier, false)
	dstTex.layout = vkImageLayoutShaderReadOnlyOptimal
}

func (r *Renderer) runFullscreenFilterView(
	cmd vkCommandBuffer,
	img vkImage,
	view vkImageView,
	baseLevel uint32,
	dstW, dstH int,
	roi vkRect2D,
	pso vkPipeline,
	layout vkPipelineLayout,
	srcDS, auxDS vkDescriptorSet,
	preLayout uint32,
	needsPreBarrier bool,
) {
	r.runFullscreenFilterViewEx(cmd, img, view, baseLevel, dstW, dstH, roi, pso, layout, srcDS, auxDS, preLayout, needsPreBarrier, false)
}

func (r *Renderer) runFullscreenFilterViewEx(
	cmd vkCommandBuffer,
	img vkImage,
	view vkImageView,
	baseLevel uint32,
	dstW, dstH int,
	roi vkRect2D,
	pso vkPipeline,
	layout vkPipelineLayout,
	srcDS, auxDS vkDescriptorSet,
	preLayout uint32,
	needsPreBarrier bool,
	clearFirst bool,
) {
	if needsPreBarrier {
		srcStage := uint32(vkPipelineStageTopOfPipeBit)
		if preLayout == vkImageLayoutShaderReadOnlyOptimal {
			srcStage = vkPipelineStageFragmentShaderBit
		}
		cmdTransitionImageLevels(r.dev, cmd, &r.barScratch, img, vkImageAspectColorBit, baseLevel, 1,
			vkImageLayoutUndefined, vkImageLayoutColorAttachmentOptimal,
			0, vkAccessColorAttachmentWriteBit,
			srcStage, vkPipelineStageColorAttachmentOutputBit)
	}

	loadOp := uint32(vkAttachmentLoadOpDontCare)
	if clearFirst {
		loadOp = vkAttachmentLoadOpClear
	}
	r.colorAttScratch = vkRenderingAttachmentInfo{
		SType:       vkStructureTypeRenderingAttachmentInfo,
		ImageView:   view,
		ImageLayout: vkImageLayoutColorAttachmentOptimal,
		LoadOp:      loadOp,
		StoreOp:     vkAttachmentStoreOpStore,
	}
	r.riScratch = vkRenderingInfo{
		SType:                vkStructureTypeRenderingInfo,
		RenderArea:           roi,
		LayerCount:           1,
		ColorAttachmentCount: 1,
		PColorAttachments:    &r.colorAttScratch,
	}
	vkCall2(r.dev.dp.cmdBeginRendering, cmd, uintptr(unsafe.Pointer(&r.riScratch)))
	if roi.Extent.Width > 0 && roi.Extent.Height > 0 {
		r.vpScratch = vkViewport{Width: float32(dstW), Height: float32(dstH), MinDepth: 0, MaxDepth: 1}
		r.scRectScratch = roi
		vkCall4(r.dev.dp.cmdSetViewport, cmd, 0, 1, uintptr(unsafe.Pointer(&r.vpScratch)))
		vkCall4(r.dev.dp.cmdSetScissor, cmd, 0, 1, uintptr(unsafe.Pointer(&r.scRectScratch)))
		vkCall3NoPtr(r.dev.dp.cmdBindPipeline, cmd, vkPipelineBindPointGraphics, uintptr(pso))
		r.curTexDS = srcDS
		vkCall8(r.dev.dp.cmdBindDescriptorSets, cmd, vkPipelineBindPointGraphics,
			uintptr(layout), 0, 1, uintptr(unsafe.Pointer(&r.curTexDS)), 0, 0)
		if auxDS != 0 {
			r.curTexDS = auxDS
			vkCall8(r.dev.dp.cmdBindDescriptorSets, cmd, vkPipelineBindPointGraphics,
				uintptr(layout), 1, 1, uintptr(unsafe.Pointer(&r.curTexDS)), 0, 0)
		}
		vkCall6(r.dev.dp.cmdPushConstants, cmd, uintptr(layout),
			vkShaderStageFragmentBit, 0, unsafe.Sizeof(r.bu), uintptr(unsafe.Pointer(&r.bu)))
		vkCall5NoPtr(r.dev.dp.cmdDraw, cmd, 3, 1, 0, 0)
	}
	vkCall1NoPtr(r.dev.dp.cmdEndRendering, cmd)

	cmdTransitionImageLevels(r.dev, cmd, &r.barScratch, img, vkImageAspectColorBit, baseLevel, 1,
		vkImageLayoutColorAttachmentOptimal, vkImageLayoutShaderReadOnlyOptimal,
		vkAccessColorAttachmentWriteBit, vkAccessShaderReadBit,
		vkPipelineStageColorAttachmentOutputBit, vkPipelineStageFragmentShaderBit)
}

func (r *Renderer) ensureBlurPyramid(levels int) int {
	if levels > blurPyramidLevels {
		levels = blurPyramidLevels
	}
	ready := 0
	for i := range levels {
		if r.blurMips[i].img != 0 && r.blurMips[i].view != 0 && r.blurMips[i].descSet != 0 {
			ready++
			continue
		}
		oldDS := r.blurMips[i].descSet
		mw := max(r.width>>(i+1), 1)
		mh := max(r.height>>(i+1), 1)
		if t, ok := r.dev.createTexture2D(
			uint32(mw), uint32(mh), r.colorFmt,
			vkImageUsageColorAttachmentBit|vkImageUsageSampledBit,
		); ok {
			t.descSet = r.store.reuseTexDescriptor(oldDS, t.view)
			if t.descSet == 0 {
				r.dev.destroyTexture(&t)
				return ready
			}
			r.blurMips[i] = t
			ready++
		} else {
			r.store.freeTexDescriptor(oldDS)
			r.blurMips[i].descSet = 0
			return ready
		}
	}
	return ready
}

func (r *Renderer) hasBlurMips() bool {
	for i := range blurPyramidLevels {
		if r.blurMips[i].img != 0 || r.blurMips[i].view != 0 || r.blurMips[i].mem != 0 {
			return true
		}
	}
	return false
}

func (r *Renderer) releaseBlurPyramid() uint64 {
	var freed uint64
	for i := range blurPyramidLevels {
		ds := r.blurMips[i].descSet
		freed += r.blurMips[i].byteSize
		r.dev.destroyTexture(&r.blurMips[i])
		r.blurMips[i] = vkTex{descSet: ds}
	}
	return freed
}

func (r *Renderer) captureBackdropCustom(
	cmd vkCommandBuffer,
	t vkTargetInfo,
	p *scene.Primitive,
	layer *scene.LayerGPU,
	xforms3D []scene.Transform3DGPU,
	scale, blurRadiusDIP float32,
	damageUnion image.Rectangle,
	frame uint64,
) (rtIdx int, reopened bool, err error) {
	rawBoxPx, rScale, boxOK := gpu.CustomBackdropBoxPx(*p, *layer, xforms3D, scale)
	targetRect := image.Rect(t.origX, t.origY, t.origX+t.w, t.origY+t.h)
	if !boxOK || rawBoxPx.Intersect(targetRect).Empty() || (!t.canSample && !t.canTransferSrc) {
		return -1, false, nil
	}
	bw, bh := rawBoxPx.Dx(), rawBoxPx.Dy()
	if bw <= 0 || bh <= 0 {
		return -1, false, nil
	}

	blurPx := max(blurRadiusDIP*rScale*scale, 0)
	levels := kawaseLevels(blurPx)
	inTarget := rawBoxPx.In(targetRect)

	var copyPSO vkPipeline
	var padIdx = -1
	var paddedROI image.Rectangle
	if levels > 0 {
		if _, err = r.pipeline(psoBlurDown, stencilModeNone); err != nil {
			return -1, false, err
		}
		if _, err = r.pipeline(psoBlurUp, stencilModeNone); err != nil {
			return -1, false, err
		}
		pad := int(math.Ceil(float64(blurPx*2))) + 8
		paddedROI = rawBoxPx.Inset(-pad).Intersect(targetRect)
		if paddedROI.Empty() {
			paddedROI = targetRect
		}
		if !t.canTransferSrc || !rawBoxPx.In(paddedROI) {
			copyPSO, err = r.pipeline(psoPassComposite, stencilModeNone)
			if err != nil {
				return -1, false, err
			}
		}
		var ok bool
		padIdx, ok = r.acquirePassRT(paddedROI.Dx(), paddedROI.Dy(), frame)
		if !ok {
			return -1, false, nil
		}
	} else if (!inTarget || !t.canTransferSrc) && t.canSample {
		copyPSO, err = r.pipeline(psoPassComposite, stencilModeNone)
		if err != nil {
			return -1, false, err
		}
	}

	boxIdx, ok := r.acquirePassRT(bw, bh, frame)
	if !ok {
		if padIdx >= 0 {
			r.passRTs[padIdx].inUse = false
		}
		return -1, false, nil
	}

	vkCall1NoPtr(r.dev.dp.cmdEndRendering, cmd)

	copyTargetROI := func(dstIdx int, roi image.Rectangle) {
		dstRT := &r.passRTs[dstIdx]
		dw, dh := roi.Dx(), roi.Dy()
		if t.canTransferSrc && roi.In(targetRect) {
			r.cmdCopyImageRegion(cmd,
				t.img, vkImageLayoutColorAttachmentOptimal,
				dstRT.tex.img, dstRT.tex.layout, vkImageLayoutShaderReadOnlyOptimal,
				vkOffset3D{X: int32(roi.Min.X - t.origX), Y: int32(roi.Min.Y - t.origY)},
				vkOffset3D{},
				uint32(dw), uint32(dh),
			)
			dstRT.tex.layout = vkImageLayoutShaderReadOnlyOptimal
			return
		}
		if t.canSample {
			cmdTransitionImage(r.dev, cmd, &r.barScratch, t.img, vkImageAspectColorBit,
				vkImageLayoutColorAttachmentOptimal, vkImageLayoutShaderReadOnlyOptimal,
				vkAccessColorAttachmentWriteBit, vkAccessShaderReadBit,
				vkPipelineStageColorAttachmentOutputBit, vkPipelineStageFragmentShaderBit)
			r.bu = blurUniforms{
				boundsPx: [4]float32{float32(t.origX - roi.Min.X), float32(t.origY - roi.Min.Y), float32(t.w), float32(t.h)},
				opacity:  1,
			}
			r.runFullscreenFilterViewEx(cmd, dstRT.tex.img, dstRT.tex.view, 0, dw, dh,
				vkRect2D{Extent: vkExtent2D{Width: uint32(dw), Height: uint32(dh)}},
				copyPSO, r.dev.plPassComposite, t.ds, r.store.whiteTex.descSet, dstRT.tex.layout, true, true)
			dstRT.tex.layout = vkImageLayoutShaderReadOnlyOptimal
			cmdTransitionImage(r.dev, cmd, &r.barScratch, t.img, vkImageAspectColorBit,
				vkImageLayoutShaderReadOnlyOptimal, vkImageLayoutColorAttachmentOptimal,
				vkAccessShaderReadBit, vkAccessColorAttachmentReadBit|vkAccessColorAttachmentWriteBit,
				vkPipelineStageFragmentShaderBit, vkPipelineStageColorAttachmentOutputBit)
			return
		}
		cmdTransitionImage(r.dev, cmd, &r.barScratch, dstRT.tex.img, vkImageAspectColorBit,
			dstRT.tex.layout, vkImageLayoutColorAttachmentOptimal,
			0, vkAccessColorAttachmentWriteBit,
			vkPipelineStageTopOfPipeBit, vkPipelineStageColorAttachmentOutputBit)
		r.colorAttScratch = vkRenderingAttachmentInfo{
			SType:       vkStructureTypeRenderingAttachmentInfo,
			ImageView:   dstRT.tex.view,
			ImageLayout: vkImageLayoutColorAttachmentOptimal,
			LoadOp:      vkAttachmentLoadOpClear,
			StoreOp:     vkAttachmentStoreOpStore,
		}
		r.riScratch = vkRenderingInfo{
			SType:                vkStructureTypeRenderingInfo,
			RenderArea:           vkRect2D{Extent: vkExtent2D{Width: uint32(dw), Height: uint32(dh)}},
			LayerCount:           1,
			ColorAttachmentCount: 1,
			PColorAttachments:    &r.colorAttScratch,
		}
		vkCall2(r.dev.dp.cmdBeginRendering, cmd, uintptr(unsafe.Pointer(&r.riScratch)))
		vkCall1NoPtr(r.dev.dp.cmdEndRendering, cmd)
		dstRT.tex.layout = vkImageLayoutColorAttachmentOptimal

		inter := roi.Intersect(targetRect)
		r.cmdCopyImageRegion(cmd,
			t.img, vkImageLayoutColorAttachmentOptimal,
			dstRT.tex.img, vkImageLayoutColorAttachmentOptimal, vkImageLayoutShaderReadOnlyOptimal,
			vkOffset3D{X: int32(inter.Min.X - t.origX), Y: int32(inter.Min.Y - t.origY)},
			vkOffset3D{X: int32(inter.Min.X - roi.Min.X), Y: int32(inter.Min.Y - roi.Min.Y)},
			uint32(inter.Dx()), uint32(inter.Dy()),
		)
		dstRT.tex.layout = vkImageLayoutShaderReadOnlyOptimal
	}

	if levels <= 0 {
		copyTargetROI(boxIdx, rawBoxPx)
	} else {
		copyTargetROI(padIdx, paddedROI)
		blurredIdx, berr := r.encodeElementBlur(cmd, padIdx, blurPx, frame)
		if berr != nil {
			r.passRTs[padIdx].inUse = false
			r.passRTs[boxIdx].inUse = false
			reopenArea := image.Rect(0, 0, t.w, t.h)
			if !damageUnion.Empty() {
				if clamped := damageUnion.Sub(image.Pt(t.origX, t.origY)).Intersect(reopenArea); !clamped.Empty() {
					reopenArea = clamped
				}
			}
			r.beginDynamicRenderingRect(cmd, t.vw, t.depthVW, t.stencilVW, t.w, t.h, reopenArea, vkAttachmentLoadOpLoad, vkAttachmentLoadOpClear)
			return -1, true, berr
		}
		blurredRT := &r.passRTs[blurredIdx]
		boxRT := &r.passRTs[boxIdx]
		if rawBoxPx.In(paddedROI) {
			r.cmdCopyImageRegion(cmd,
				blurredRT.tex.img, vkImageLayoutShaderReadOnlyOptimal,
				boxRT.tex.img, boxRT.tex.layout, vkImageLayoutShaderReadOnlyOptimal,
				vkOffset3D{X: int32(rawBoxPx.Min.X - paddedROI.Min.X), Y: int32(rawBoxPx.Min.Y - paddedROI.Min.Y)},
				vkOffset3D{},
				uint32(bw), uint32(bh),
			)
		} else {
			r.bu = blurUniforms{
				boundsPx: [4]float32{
					float32(paddedROI.Min.X - rawBoxPx.Min.X),
					float32(paddedROI.Min.Y - rawBoxPx.Min.Y),
					float32(paddedROI.Dx()),
					float32(paddedROI.Dy()),
				},
				opacity: 1,
			}
			r.runFullscreenFilterViewEx(cmd, boxRT.tex.img, boxRT.tex.view, 0, bw, bh,
				vkRect2D{Extent: vkExtent2D{Width: uint32(bw), Height: uint32(bh)}},
				copyPSO, r.dev.plPassComposite, blurredRT.tex.descSet, r.store.whiteTex.descSet, boxRT.tex.layout, true, true)
		}
		boxRT.tex.layout = vkImageLayoutShaderReadOnlyOptimal
		blurredRT.inUse = false
	}

	reopenArea := image.Rect(0, 0, t.w, t.h)
	if !damageUnion.Empty() {
		if clamped := damageUnion.Sub(image.Pt(t.origX, t.origY)).Intersect(reopenArea); !clamped.Empty() {
			reopenArea = clamped
		}
	}
	r.beginDynamicRenderingRect(cmd, t.vw, t.depthVW, t.stencilVW, t.w, t.h, reopenArea, vkAttachmentLoadOpLoad, vkAttachmentLoadOpClear)
	return boxIdx, true, nil
}
