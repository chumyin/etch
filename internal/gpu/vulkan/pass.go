//go:build (linux || darwin) && !android && (amd64 || arm64)

package vulkan

import (
	"image"
	"math"
	"unsafe"

	"github.com/ekesti/etch/gfx/atlas"
	"github.com/ekesti/etch/gfx/gpu"
	"github.com/ekesti/etch/gfx/scene"
)

type vkPassRT struct {
	tex           vkTex
	stencil       vkTex
	mipViews      [gpu.MaxProgressiveLevels + 1]vkImageView
	mipDS         [gpu.MaxProgressiveLevels + 1]vkDescriptorSet
	mipLevels     uint32
	w, h          int
	inUse         bool
	lastUsedFrame uint64
}

type vkTargetInfo struct {
	img            vkImage
	vw             vkImageView
	ds             vkDescriptorSet
	stencilVW      vkImageView
	stencilImg     vkImage
	w, h           int
	origX, origY   int
	canSample      bool
	canTransferSrc bool
	needStencil    bool
}

type vkBatchState struct {
	slabsBound         bool
	boundPSO           vkPipeline
	boundTexDS         vkDescriptorSet
	boundClipDS        vkDescriptorSet
	boundHasClipMask   uint32
	hasScissor         bool
	lastScissor        vkRect2D
	curStencilRef      uint32
	hasActiveStencil   bool
	activeStencilLayer scene.LayerID
	stencilRefSet      bool
	stBase             uint8
}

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

func (r *Renderer) acquirePassRT(w, h int, frame uint64) (int, bool) {
	return r.acquirePoolPassRTWithMips(&r.passRTs, w, h, 1, frame)
}

func (r *Renderer) acquireMipPassRT(w, h, mipLevels int, frame uint64) (int, bool) {
	return r.acquirePoolPassRTWithMips(&r.passRTs, w, h, mipLevels, frame)
}

func (r *Renderer) acquirePoolPassRTWithMips(pool *[]vkPassRT, w, h, mipLevels int, frame uint64) (int, bool) {
	if w < 1 {
		w = 1
	}
	if h < 1 {
		h = 1
	}
	if mipLevels < 1 {
		mipLevels = 1
	}
	if mipLevels > gpu.MaxProgressiveLevels+1 {
		mipLevels = gpu.MaxProgressiveLevels + 1
	}
	rts := *pool
	for i := range rts {
		rt := &rts[i]
		if !rt.inUse && rt.tex.img != 0 && rt.w == w && rt.h == h && int(max(rt.mipLevels, 1)) == mipLevels {
			rt.inUse = true
			rt.lastUsedFrame = frame
			return i, true
		}
	}
	tex, ok := r.dev.createTexture2DMipsSwizzled(
		&r.cs,
		uint32(w), uint32(h), uint32(mipLevels),
		r.colorFmt,
		vkImageUsageColorAttachmentBit|vkImageUsageSampledBit|vkImageUsageTransferSrcBit|vkImageUsageTransferDstBit,
		vkComponentMapping{},
	)
	if !ok {
		return -1, false
	}
	samp := r.dev.samplerLinear
	if mipLevels > 1 {
		samp = r.dev.samplerTrilinear
	}
	tex.descSet = r.store.allocTexDescriptorWithSampler(tex.view, samp)
	if tex.descSet == 0 {
		r.dev.destroyTexture(&r.cs, &tex)
		return -1, false
	}
	var mipViews [gpu.MaxProgressiveLevels + 1]vkImageView
	var mipDS [gpu.MaxProgressiveLevels + 1]vkDescriptorSet
	if mipLevels > 1 {
		for k := 0; k < mipLevels; k++ {
			vw := r.dev.createTexture2DViewLevel(&r.cs, tex.img, r.colorFmt, uint32(k))
			ds := r.store.allocTexDescriptorWithSampler(vw, r.dev.samplerLinear)
			if vw == 0 || ds == 0 {
				if ds != 0 {
					r.store.freeTexDescriptor(ds)
				}
				if vw != 0 {
					r.cs.call3NoPtr(r.dev.dp.destroyImageView, r.dev.dev, uintptr(vw), 0)
				}
				for j := 0; j < k; j++ {
					r.store.freeTexDescriptor(mipDS[j])
					r.cs.call3NoPtr(r.dev.dp.destroyImageView, r.dev.dev, uintptr(mipViews[j]), 0)
				}
				r.store.freeTexDescriptor(tex.descSet)
				r.dev.destroyTexture(&r.cs, &tex)
				return -1, false
			}
			mipViews[k] = vw
			mipDS[k] = ds
		}
	}
	*pool = append(*pool, vkPassRT{
		tex:           tex,
		mipViews:      mipViews,
		mipDS:         mipDS,
		mipLevels:     uint32(mipLevels),
		w:             w,
		h:             h,
		inUse:         true,
		lastUsedFrame: frame,
	})
	return len(*pool) - 1, true
}

func (r *Renderer) ensurePassRTStencil(idx int) vkTex {
	rt := &r.passRTs[idx]
	if rt.stencil.img == 0 && rt.w > 0 && rt.h > 0 && r.dev.stencilFmt != 0 {
		if st, ok := r.dev.createTexture2D(
			&r.cs, uint32(rt.w), uint32(rt.h), r.dev.stencilFmt,
			vkImageUsageDepthStencilAttachmentBit|vkImageUsageTransientAttachmentBit,
		); ok {
			rt.stencil = st
		}
	}
	return rt.stencil
}

func (r *Renderer) destroyPassRTAt(i int) uint64 {
	return r.destroyPassRTEntry(&r.passRTs[i])
}

func (r *Renderer) destroyPassRTEntry(rt *vkPassRT) uint64 {
	var freed uint64
	for k := uint32(0); k < rt.mipLevels && int(k) < len(rt.mipViews); k++ {
		if rt.mipDS[k] != 0 && r.store != nil {
			r.store.freeTexDescriptor(rt.mipDS[k])
			rt.mipDS[k] = 0
		}
		if rt.mipViews[k] != 0 {
			r.cs.call3NoPtr(r.dev.dp.destroyImageView, r.dev.dev, uintptr(rt.mipViews[k]), 0)
			rt.mipViews[k] = 0
		}
	}
	rt.mipLevels = 0
	if rt.tex.descSet != 0 && r.store != nil {
		r.store.freeTexDescriptor(rt.tex.descSet)
		rt.tex.descSet = 0
	}
	freed += rt.tex.byteSize + rt.stencil.byteSize
	r.dev.destroyTexture(&r.cs, &rt.tex)
	r.dev.destroyTexture(&r.cs, &rt.stencil)
	rt.w = 0
	rt.h = 0
	rt.inUse = false
	return freed
}

func (r *Renderer) releaseFramePassRTs(frame uint64) {
	r.transientSnapIdx = -1
	r.releasePoolFramePassRTs(&r.passRTs, frame)
	r.releasePoolFramePassRTs(&r.progTmpRTs, frame)
}

func (r *Renderer) releasePoolFramePassRTs(pool *[]vkPassRT, frame uint64) {
	rts := *pool
	n := len(rts)
	for i := 0; i < n; i++ {
		rt := &rts[i]
		rt.inUse = false
		if rt.tex.img != 0 && frame > rt.lastUsedFrame && frame-rt.lastUsedFrame > 30 {
			r.destroyPassRTEntry(rt)
		}
	}
	for n > 0 && rts[n-1].tex.img == 0 {
		n--
	}
	*pool = rts[:n]
}

func (r *Renderer) releaseAllPassRTs() uint64 {
	return r.releaseAllPoolPassRTs(&r.passRTs) + r.releaseAllPoolPassRTs(&r.progTmpRTs)
}

func (r *Renderer) releaseAllPoolPassRTs(pool *[]vkPassRT) uint64 {
	var freed uint64
	rts := *pool
	for i := range rts {
		freed += r.destroyPassRTEntry(&rts[i])
	}
	*pool = rts[:0]
	return freed
}

func passNeedsStencil(plan *scene.FramePlan, ops []scene.PassOp) bool {
	if plan.Flags&scene.PlanHasStencil == 0 {
		return false
	}
	for i := range ops {
		op := &ops[i]
		if op.Kind != scene.OpDrawBatches {
			continue
		}
		for bi := op.BatchStart; bi < op.BatchStart+op.BatchCount; bi++ {
			if plan.Batches[bi].Clip == scene.ClipStencil {
				return true
			}
		}
	}
	return false
}

func (r *Renderer) cmdCopyImageRegion(
	cmd vkCommandBuffer,
	srcImg vkImage, srcOldLayout uint32,
	dstImg vkImage, dstOldLayout, dstNewLayout uint32,
	srcOff, dstOff vkOffset3D, w, h uint32,
) {
	if w == 0 || h == 0 {
		return
	}
	srcStage := vkFlags(vkPipelineStageTopOfPipeBit)
	srcAcc := vkFlags(0)
	switch srcOldLayout {
	case vkImageLayoutColorAttachmentOptimal:
		srcStage = vkPipelineStageColorAttachmentOutputBit
		srcAcc = vkAccessColorAttachmentWriteBit
	case vkImageLayoutShaderReadOnlyOptimal:
		srcStage = vkPipelineStageFragmentShaderBit
		srcAcc = vkAccessShaderReadBit
	}
	dstStage := vkFlags(vkPipelineStageTopOfPipeBit)
	dstAcc := vkFlags(0)
	if dstOldLayout == vkImageLayoutShaderReadOnlyOptimal {
		dstStage = vkPipelineStageFragmentShaderBit
		dstAcc = vkAccessShaderReadBit
	} else if dstOldLayout == vkImageLayoutColorAttachmentOptimal {
		dstStage = vkPipelineStageColorAttachmentOutputBit
		dstAcc = vkAccessColorAttachmentWriteBit
	}

	r.blurBars[0] = vkImageMemoryBarrier{
		SType:               vkStructureTypeImageMemoryBarrier,
		SrcAccessMask:       srcAcc,
		DstAccessMask:       vkAccessTransferReadBit,
		OldLayout:           srcOldLayout,
		NewLayout:           vkImageLayoutTransferSrcOptimal,
		SrcQueueFamilyIndex: vkQueueFamilyIgnored,
		DstQueueFamilyIndex: vkQueueFamilyIgnored,
		Image:               srcImg,
		SubresourceRange:    vkImageSubresourceRange{AspectMask: vkImageAspectColorBit, LevelCount: 1, LayerCount: 1},
	}
	r.blurBars[1] = vkImageMemoryBarrier{
		SType:               vkStructureTypeImageMemoryBarrier,
		SrcAccessMask:       dstAcc,
		DstAccessMask:       vkAccessTransferWriteBit,
		OldLayout:           dstOldLayout,
		NewLayout:           vkImageLayoutTransferDstOptimal,
		SrcQueueFamilyIndex: vkQueueFamilyIgnored,
		DstQueueFamilyIndex: vkQueueFamilyIgnored,
		Image:               dstImg,
		SubresourceRange:    vkImageSubresourceRange{AspectMask: vkImageAspectColorBit, LevelCount: 1, LayerCount: 1},
	}
	r.cs.call10(r.dev.dp.cmdPipelineBarrier, cmd,
		uintptr(srcStage|dstStage), uintptr(vkPipelineStageTransferBit),
		0, 0, 0, 0, 0, 2, uintptr(unsafe.Pointer(&r.blurBars[0])))

	r.imgCopyScratch = vkImageCopy{
		SrcSubresource: vkImageSubresourceLayers{AspectMask: vkImageAspectColorBit, LayerCount: 1},
		SrcOffset:      srcOff,
		DstSubresource: vkImageSubresourceLayers{AspectMask: vkImageAspectColorBit, LayerCount: 1},
		DstOffset:      dstOff,
		Extent:         vkExtent3D{Width: w, Height: h, Depth: 1},
	}
	r.cs.call7(r.dev.dp.cmdCopyImage, cmd,
		uintptr(srcImg), vkImageLayoutTransferSrcOptimal,
		uintptr(dstImg), vkImageLayoutTransferDstOptimal,
		1, uintptr(unsafe.Pointer(&r.imgCopyScratch)))

	endSrcAcc := vkFlags(vkAccessColorAttachmentReadBit | vkAccessColorAttachmentWriteBit)
	endSrcStage := vkFlags(vkPipelineStageColorAttachmentOutputBit)
	if srcOldLayout == vkImageLayoutShaderReadOnlyOptimal {
		endSrcAcc = vkAccessShaderReadBit
		endSrcStage = vkPipelineStageFragmentShaderBit
	}
	endDstAcc := vkFlags(vkAccessShaderReadBit)
	endDstStage := vkFlags(vkPipelineStageFragmentShaderBit)
	if dstNewLayout == vkImageLayoutColorAttachmentOptimal {
		endDstAcc = vkAccessColorAttachmentReadBit | vkAccessColorAttachmentWriteBit
		endDstStage = vkPipelineStageColorAttachmentOutputBit
	}
	r.blurBars[0] = vkImageMemoryBarrier{
		SType:               vkStructureTypeImageMemoryBarrier,
		SrcAccessMask:       vkAccessTransferReadBit,
		DstAccessMask:       endSrcAcc,
		OldLayout:           vkImageLayoutTransferSrcOptimal,
		NewLayout:           srcOldLayout,
		SrcQueueFamilyIndex: vkQueueFamilyIgnored,
		DstQueueFamilyIndex: vkQueueFamilyIgnored,
		Image:               srcImg,
		SubresourceRange:    vkImageSubresourceRange{AspectMask: vkImageAspectColorBit, LevelCount: 1, LayerCount: 1},
	}
	r.blurBars[1] = vkImageMemoryBarrier{
		SType:               vkStructureTypeImageMemoryBarrier,
		SrcAccessMask:       vkAccessTransferWriteBit,
		DstAccessMask:       endDstAcc,
		OldLayout:           vkImageLayoutTransferDstOptimal,
		NewLayout:           dstNewLayout,
		SrcQueueFamilyIndex: vkQueueFamilyIgnored,
		DstQueueFamilyIndex: vkQueueFamilyIgnored,
		Image:               dstImg,
		SubresourceRange:    vkImageSubresourceRange{AspectMask: vkImageAspectColorBit, LevelCount: 1, LayerCount: 1},
	}
	r.cs.call10(r.dev.dp.cmdPipelineBarrier, cmd,
		uintptr(vkPipelineStageTransferBit), uintptr(endSrcStage|endDstStage),
		0, 0, 0, 0, 0, 2, uintptr(unsafe.Pointer(&r.blurBars[0])))
}

func (r *Renderer) renderPassGraph(
	cmd vkCommandBuffer,
	rootTarget vkTargetInfo,
	rootRenderArea image.Rectangle,
	rootLoad uint32,
	plan *scene.FramePlan,
	res gpu.Resources,
	scale float32,
	frame uint64,
	damageUnion image.Rectangle,
	stats *gpu.FrameStats,
) error {
	numPasses := len(plan.Passes)
	if cap(r.passRTIdx) < numPasses {
		r.passRTIdx = make([]int, numPasses)
	} else {
		r.passRTIdx = r.passRTIdx[:numPasses]
	}
	for i := range r.passRTIdx {
		r.passRTIdx[i] = -1
	}

	rootDirty := r.dirtyRects
	defer func() {
		r.dirtyRects = rootDirty
		r.releaseFramePassRTs(frame)
	}()

	for passIdx := range plan.Passes {
		pn := &plan.Passes[passIdx]
		ops := pn.Ops(plan)

		if pn.Kind == scene.PassRoot {
			r.dirtyRects = rootDirty
			r.beginDynamicRenderingRect(cmd, rootTarget.vw, rootTarget.stencilVW, rootTarget.w, rootTarget.h, rootRenderArea, rootLoad, vkAttachmentLoadOpClear)
			st := vkBatchState{}
			if rootTarget.stencilVW != 0 {
				st.stBase = stencilModeDisabled
			}
			if rootLoad == vkAttachmentLoadOpLoad {
				r.clearDirtyColorRects(cmd)
			}
			for i := range ops {
				op := &ops[i]
				if op.Kind == scene.OpDrawBatches {
					batches := plan.Batches[op.BatchStart : op.BatchStart+op.BatchCount]
					if err := r.encodeBatches(cmd, rootTarget, &st, batches, plan, res, scale, frame, damageUnion, stats); err != nil {
						return err
					}
				} else {
					if err := r.encodeCompositePass(cmd, rootTarget, &st, op, plan, frame, stats); err != nil {
						return err
					}
				}
			}
			r.cs.call1NoPtr(r.dev.dp.cmdEndRendering, cmd)
			continue
		}

		if pn.BoundsPx.Empty() {
			continue
		}
		pw, ph := pn.BoundsPx.Dx(), pn.BoundsPx.Dy()
		rtIdx, ok := r.acquirePassRT(pw, ph, frame)
		if !ok {
			continue
		}
		r.passRTIdx[passIdx] = rtIdx
		rt := &r.passRTs[rtIdx]

		// Transition pass RT -> COLOR_ATTACHMENT_OPTIMAL (UNDEFINED discards old contents).
		oldStage := vkFlags(vkPipelineStageTopOfPipeBit)
		if rt.tex.layout == vkImageLayoutShaderReadOnlyOptimal {
			oldStage = vkPipelineStageFragmentShaderBit
		}
		cmdTransitionImage(&r.cs, r.dev, cmd, &r.barScratch, rt.tex.img, vkImageAspectColorBit,
			vkImageLayoutUndefined, vkImageLayoutColorAttachmentOptimal,
			0, vkAccessColorAttachmentReadBit|vkAccessColorAttachmentWriteBit,
			oldStage, vkPipelineStageColorAttachmentOutputBit)
		rt.tex.layout = vkImageLayoutColorAttachmentOptimal

		needSt := passNeedsStencil(plan, ops)
		var stTex vkTex
		if needSt {
			stTex = r.ensurePassRTStencil(rtIdx)
			if stTex.img != 0 && stTex.layout != vkImageLayoutDepthStencilAttachmentOptimal {
				cmdTransitionImage(&r.cs, r.dev, cmd, &r.barScratch, stTex.img, stencilAspectMask(r.dev.stencilFmt),
					stTex.layout, vkImageLayoutDepthStencilAttachmentOptimal,
					0, vkAccessDepthStencilReadBit|vkAccessDepthStencilWriteBit,
					vkPipelineStageTopOfPipeBit, vkPipelineStageEarlyFragmentTestsBit)
				r.passRTs[rtIdx].stencil.layout = vkImageLayoutDepthStencilAttachmentOptimal
			}
		}

		r.passDirtyBuf[0] = pn.BoundsPx
		r.dirtyRects = r.passDirtyBuf[:1]

		t := vkTargetInfo{
			img:            rt.tex.img,
			vw:             rt.tex.view,
			ds:             rt.tex.descSet,
			stencilVW:      stTex.view,
			stencilImg:     stTex.img,
			w:              pw,
			h:              ph,
			origX:          pn.BoundsPx.Min.X,
			origY:          pn.BoundsPx.Min.Y,
			canSample:      true,
			canTransferSrc: true,
			needStencil:    stTex.view != 0,
		}
		r.beginDynamicRenderingArea(cmd, t.vw, t.stencilVW, pw, ph, vkAttachmentLoadOpClear, vkAttachmentLoadOpClear)
		st := vkBatchState{}
		if t.stencilVW != 0 {
			st.stBase = stencilModeDisabled
		}
		for i := range ops {
			op := &ops[i]
			if op.Kind == scene.OpDrawBatches {
				batches := plan.Batches[op.BatchStart : op.BatchStart+op.BatchCount]
				if err := r.encodeBatches(cmd, t, &st, batches, plan, res, scale, frame, pn.BoundsPx, stats); err != nil {
					return err
				}
			} else {
				if err := r.encodeCompositePass(cmd, t, &st, op, plan, frame, stats); err != nil {
					return err
				}
			}
		}
		r.cs.call1NoPtr(r.dev.dp.cmdEndRendering, cmd)

		// Transition pass target -> SHADER_READ_ONLY_OPTIMAL for sampling (or blur downsample).
		cmdTransitionImage(&r.cs, r.dev, cmd, &r.barScratch, rt.tex.img, vkImageAspectColorBit,
			vkImageLayoutColorAttachmentOptimal, vkImageLayoutShaderReadOnlyOptimal,
			vkAccessColorAttachmentWriteBit, vkAccessShaderReadBit,
			vkPipelineStageColorAttachmentOutputBit, vkPipelineStageFragmentShaderBit)
		r.passRTs[rtIdx].tex.layout = vkImageLayoutShaderReadOnlyOptimal

		if pn.Kind == scene.PassBlur && pn.BlurRadius > 0 {
			blurredIdx, err := r.encodeElementBlur(cmd, rtIdx, pn.BlurRadius, frame)
			if err != nil {
				return err
			}
			r.passRTIdx[passIdx] = blurredIdx
			stats.BlurPasses++
		}
	}
	return nil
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
	curDS := srcRT.tex.descSet
	curW, curH := w, h
	for lvl := 0; lvl < levels; lvl++ {
		shift := uint(lvl + 1)
		mw := max(w>>shift, 1)
		mh := max(h>>shift, 1)
		mIdx, ok := r.acquirePassRT(mw, mh, frame)
		if !ok {
			return srcRTIdx, nil
		}
		mipIdxs[lvl] = mIdx
		r.bu = blurUniforms{
			texelX: 0.5 / float32(curW),
			texelY: 0.5 / float32(curH),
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
			texelX: 0.5 / float32(sRT.w),
			texelY: 0.5 / float32(sRT.h),
		}
		r.runFullscreenFilter(cmd, &dRT.tex, dRT.w, dRT.h,
			vkRect2D{Extent: vkExtent2D{Width: uint32(dRT.w), Height: uint32(dRT.h)}}, upPSO, sRT.tex.descSet, true)
	}
	dstIdx, ok := r.acquirePassRT(w, h, frame)
	if !ok {
		return srcRTIdx, nil
	}
	mip0 := &r.passRTs[mipIdxs[0]]
	r.bu = blurUniforms{
		texelX: 0.5 / float32(mip0.w),
		texelY: 0.5 / float32(mip0.h),
	}
	r.runFullscreenFilter(cmd, &r.passRTs[dstIdx].tex, w, h,
		vkRect2D{Extent: vkExtent2D{Width: uint32(w), Height: uint32(h)}}, upPSO, mip0.tex.descSet, true)

	for lvl := 0; lvl < levels; lvl++ {
		r.passRTs[mipIdxs[lvl]].inUse = false
	}
	r.passRTs[srcRTIdx].inUse = false
	return dstIdx, nil
}

func (r *Renderer) encodeCompositePass(
	cmd vkCommandBuffer,
	t vkTargetInfo,
	st *vkBatchState,
	op *scene.PassOp,
	plan *scene.FramePlan,
	frame uint64,
	stats *gpu.FrameStats,
) error {
	if op.BoundsPx.Empty() || int(op.PassIndex) >= len(r.passRTIdx) {
		return nil
	}
	srcIdx := r.passRTIdx[op.PassIndex]
	if srcIdx < 0 {
		return nil
	}
	srcDS := r.passRTs[srcIdx].tex.descSet

	targetRect := image.Rect(t.origX, t.origY, t.origX+t.w, t.origY+t.h)
	localOp := op.BoundsPx.Sub(image.Pt(t.origX, t.origY)).Intersect(image.Rect(0, 0, t.w, t.h))
	if localOp.Empty() {
		return nil
	}
	hasOverlap := false
	for _, dr := range r.dirtyRects {
		if !op.BoundsPx.Intersect(targetRect).Intersect(dr).Empty() {
			hasOverlap = true
			break
		}
	}
	if !hasOverlap {
		return nil
	}

	var maskDS vkDescriptorSet
	var maskFlags uint32
	var maskRectPx [4]float32
	if op.MaskMode != scene.MaskNone && op.MaskPass != scene.PassNone && int(op.MaskPass) < len(r.passRTIdx) {
		if mIdx := r.passRTIdx[op.MaskPass]; mIdx >= 0 {
			mNode := &plan.Passes[op.MaskPass]
			if !mNode.BoundsPx.Empty() {
				maskDS = r.passRTs[mIdx].tex.descSet
				maskFlags = 1
				maskRectPx = [4]float32{
					float32(mNode.BoundsPx.Min.X - t.origX),
					float32(mNode.BoundsPx.Min.Y - t.origY),
					float32(mNode.BoundsPx.Dx()),
					float32(mNode.BoundsPx.Dy()),
				}
			}
		}
	}
	if maskDS == 0 {
		maskDS = r.store.whiteTex.descSet
	}

	kind := psoPassComposite
	var dstSnapDS vkDescriptorSet
	if op.Blend != scene.BlendNormal {
		if !t.canTransferSrc {
			// Exotic swapchains lacking TRANSFER_SRC cannot snapshot dst; fall back to normal compositing.
			kind = psoPassComposite
		} else {
			kind = psoPassBlend
			snapIdx, ok := r.acquirePassRT(localOp.Dx(), localOp.Dy(), frame)
			if !ok {
				return nil
			}
			snapTex := &r.passRTs[snapIdx].tex
			dstSnapDS = snapTex.descSet

			r.cs.call1NoPtr(r.dev.dp.cmdEndRendering, cmd)
			r.cmdCopyImageRegion(cmd,
				t.img, vkImageLayoutColorAttachmentOptimal,
				snapTex.img, vkImageLayoutUndefined, vkImageLayoutShaderReadOnlyOptimal,
				vkOffset3D{X: int32(localOp.Min.X), Y: int32(localOp.Min.Y), Z: 0},
				vkOffset3D{}, uint32(localOp.Dx()), uint32(localOp.Dy()),
			)
			snapTex.layout = vkImageLayoutShaderReadOnlyOptimal
			r.beginDynamicRenderingRect(cmd, t.vw, t.stencilVW, t.w, t.h, r.curRenderArea, vkAttachmentLoadOpLoad, vkAttachmentLoadOpClear)
			st.slabsBound = false
			st.boundPSO = 0
			st.boundTexDS = 0
			st.boundClipDS = 0
			st.boundHasClipMask = 0
			st.hasScissor = false
			st.curStencilRef = 0
			st.hasActiveStencil = false
			st.stencilRefSet = false
		}
	}

	pso, err := r.pipeline(kind, st.stBase)
	if err != nil {
		return err
	}
	pl := r.dev.pipelineLayoutForKind(kind)
	if pso != st.boundPSO {
		r.cs.call3NoPtr(r.dev.dp.cmdBindPipeline, cmd, vkPipelineBindPointGraphics, uintptr(pso))
		st.boundPSO = pso
	}

	r.bu = blurUniforms{
		boundsPx: [4]float32{
			float32(op.BoundsPx.Min.X - t.origX),
			float32(op.BoundsPx.Min.Y - t.origY),
			float32(op.BoundsPx.Dx()),
			float32(op.BoundsPx.Dy()),
		},
		radiiPx: maskRectPx,
		opacity: op.Opacity,
		hasTint: uint32(op.Blend),
		layerID: uint32(op.MaskMode),
		flags:   maskFlags,
	}

	r.curTexDS = srcDS
	r.cs.call8(r.dev.dp.cmdBindDescriptorSets, cmd, vkPipelineBindPointGraphics,
		uintptr(pl), 0, 1, uintptr(unsafe.Pointer(&r.curTexDS)), 0, 0)
	r.curTexDS = maskDS
	r.cs.call8(r.dev.dp.cmdBindDescriptorSets, cmd, vkPipelineBindPointGraphics,
		uintptr(pl), 1, 1, uintptr(unsafe.Pointer(&r.curTexDS)), 0, 0)
	if dstSnapDS != 0 && kind == psoPassBlend {
		r.curTexDS = dstSnapDS
		r.cs.call8(r.dev.dp.cmdBindDescriptorSets, cmd, vkPipelineBindPointGraphics,
			uintptr(pl), 2, 1, uintptr(unsafe.Pointer(&r.curTexDS)), 0, 0)
	}
	r.cs.call6(r.dev.dp.cmdPushConstants, cmd, uintptr(pl),
		vkShaderStageFragmentBit, 0, unsafe.Sizeof(r.bu), uintptr(unsafe.Pointer(&r.bu)))
	st.slabsBound = false
	st.boundTexDS = 0
	st.boundClipDS = 0

	for _, dr := range r.dirtyRects {
		area := op.BoundsPx.Intersect(targetRect).Intersect(dr).Sub(image.Pt(t.origX, t.origY))
		if area.Empty() {
			continue
		}
		r.scRectScratch = vkRect2D{
			Offset: vkOffset2D{X: int32(area.Min.X), Y: int32(area.Min.Y)},
			Extent: vkExtent2D{Width: uint32(area.Dx()), Height: uint32(area.Dy())},
		}
		if !st.hasScissor || r.scRectScratch != st.lastScissor {
			r.cs.call4(r.dev.dp.cmdSetScissor, cmd, 0, 1, uintptr(unsafe.Pointer(&r.scRectScratch)))
			st.lastScissor = r.scRectScratch
			st.hasScissor = true
		}
		r.cs.call5NoPtr(r.dev.dp.cmdDraw, cmd, 3, 1, 0, 0)
		stats.Draws++
		stats.Instances++
	}
	return nil
}

func (r *Renderer) encodeBatches(
	cmd vkCommandBuffer,
	t vkTargetInfo,
	st *vkBatchState,
	batches []scene.DrawBatch,
	plan *scene.FramePlan,
	res gpu.Resources,
	scale float32,
	frame uint64,
	damageUnion image.Rectangle,
	stats *gpu.FrameStats,
) error {
	targetRect := image.Rect(t.origX, t.origY, t.origX+t.w, t.origY+t.h)
	hasA8Clips := res.ShapeAtlas != nil && plan.Flags&scene.PlanHasClipMask != 0

	for i := 0; i < len(batches); i++ {
		batch := &batches[i]
		if batch.Range.Count == 0 || int(batch.LayerID) >= len(plan.Layers) {
			continue
		}
		layer := &plan.Layers[batch.LayerID]
		if !layer.Visible() || layer.Opacity <= 0 {
			continue
		}

		clipDS, hasClipMask := r.store.whiteTex.descSet, uint32(0)
		if hasA8Clips {
			clipDS, hasClipMask = r.resolveClipMaskDS(true, layer, plan.Clips)
		}

		batchClip := targetRect
		if batch.Clip != scene.ClipNone {
			cb := layer.ClipBounds
			if cb[2] <= 0 || cb[3] <= 0 {
				if !layer.HasClipChain() && layer.ClipTier() == scene.ClipA8Mask && hasClipMask == 0 {
					batchClip = targetRect
				} else {
					continue
				}
			} else {
				batchClip = image.Rect(
					int(math.Floor(float64(cb[0]*scale))),
					int(math.Floor(float64(cb[1]*scale))),
					int(math.Ceil(float64((cb[0]+cb[2])*scale))),
					int(math.Ceil(float64((cb[1]+cb[3])*scale))),
				).Intersect(targetRect)
			}
			if batchClip.Empty() {
				continue
			}
		}

		if batch.Shader == scene.ShaderBackdropBlur {
			if !t.canSample && !t.canTransferSrc {
				continue
			}
			hasOverlap := false
			for _, dr := range r.dirtyRects {
				if !batchClip.Intersect(dr).Empty() {
					hasOverlap = true
					break
				}
			}
			if !hasOverlap {
				continue
			}
			startIdx := int(batch.Range.Start)
			endIdx := startIdx + int(batch.Range.Count)
			for pIdx := startIdx; pIdx < endIdx && pIdx < len(plan.Primitives); pIdx++ {
				reopened, err := r.encodeBackdropBlur(cmd, t, &plan.Primitives[pIdx], layer, plan.Params, plan.Transforms3D, scale, uint32(len(plan.Clips)), batchClip, damageUnion, clipDS, hasClipMask, frame)
				if err != nil {
					return err
				}
				if !reopened {
					continue
				}
				stats.BlurPasses++
				stats.Draws++
				stats.Instances++
				st.slabsBound = false
				st.boundPSO = 0
				st.boundTexDS = 0
				st.boundClipDS = 0
				st.boundHasClipMask = 0
				st.hasScissor = false
				st.curStencilRef = 0
				st.hasActiveStencil = false
				st.stencilRefSet = false
			}
			continue
		}

		start := batch.Range.Start
		count := batch.Range.Count
		shader := batch.Shader

		var texDS vkDescriptorSet
		var texDSNearest vkDescriptorSet
		hasMixedImageSampler := false
		switch shader {
		case scene.ShaderGlyphMask, scene.ShaderGlyphColor, scene.ShaderGlyphSubpixel:
			texDS = r.store.atlasDescriptor(batch.AtlasKind, atlas.PageID(batch.AtlasPage))
		case scene.ShaderClipMask:
			texDS = r.store.atlasDescriptor(scene.AtlasShape, atlas.PageID(batch.AtlasPage))
		case scene.ShaderImage:
			imgID := uint16(batch.AtlasPage)
			baseDS := r.store.imageDescriptor(imgID)
			if baseDS != 0 {
				endPrim := min(int(start+count), len(plan.Primitives))
				firstNearest := false
				if int(start) < endPrim {
					firstNearest = plan.Primitives[start].Flags&scene.PrimFlagFilterNearest != 0
					for pIdx := int(start) + 1; pIdx < endPrim; pIdx++ {
						if (plan.Primitives[pIdx].Flags&scene.PrimFlagFilterNearest != 0) != firstNearest {
							hasMixedImageSampler = true
							break
						}
					}
				}
				if hasMixedImageSampler {
					texDS = baseDS
					texDSNearest = r.store.imageDescriptorNearest(imgID)
				} else if firstNearest {
					texDS = r.store.imageDescriptorNearest(imgID)
				} else {
					texDS = baseDS
				}
			}
		}
		if (shader == scene.ShaderGlyphMask || shader == scene.ShaderGlyphColor ||
			shader == scene.ShaderGlyphSubpixel || shader == scene.ShaderImage ||
			shader == scene.ShaderClipMask) && texDS == 0 {
			continue
		}

		hasBatchArea := false
		for _, dr := range r.dirtyRects {
			if !batchClip.Intersect(dr).Empty() {
				hasBatchArea = true
				break
			}
		}
		if !hasBatchArea {
			continue
		}

		kind := psoKindForClass(shader)
		if shader == scene.ShaderImage && r.store.imageIsA8(uint16(batch.AtlasPage)) {
			kind = psoImageA8
		}

		pl := r.dev.pipelineLayoutForKind(kind)
		if !st.slabsBound {
			r.fu.viewportW = float32(t.w)
			r.fu.viewportH = float32(t.h)
			r.fu.passOriginX = float32(t.origX)
			r.fu.passOriginY = float32(t.origY)
			r.fu.flags = hasClipMask
			r.bindSlabs(cmd, r.curSlot, pl)
			st.slabsBound = true
			st.boundHasClipMask = hasClipMask
		} else if hasClipMask != st.boundHasClipMask {
			r.fu.flags = hasClipMask
			r.cs.call6(r.dev.dp.cmdPushConstants, cmd, uintptr(pl),
				vkShaderStageVertexBit|vkShaderStageFragmentBit, 0, unsafe.Sizeof(r.fu), uintptr(unsafe.Pointer(&r.fu)))
			st.boundHasClipMask = hasClipMask
		}
		if clipDS != 0 && clipDS != st.boundClipDS {
			r.curTexDS = clipDS
			r.cs.call8(r.dev.dp.cmdBindDescriptorSets, cmd, vkPipelineBindPointGraphics,
				uintptr(pl), 2, 1, uintptr(unsafe.Pointer(&r.curTexDS)), 0, 0)
			st.boundClipDS = clipDS
		}

		drawStMode := st.stBase
		if batch.Clip == scene.ClipStencil && t.stencilVW != 0 {
			if !st.hasActiveStencil || batch.LayerID != st.activeStencilLayer {
				st.curStencilRef++
				if st.curStencilRef > 255 {
					r.clearStencilAttachment(cmd, r.curRenderArea)
					st.curStencilRef = 1
				}
				st.activeStencilLayer = batch.LayerID
				st.hasActiveStencil = true
			}
			stKind := psoStencilWrite
			if kind == psoSDF || kind == psoSDFRich {
				stKind = psoStencilWriteSDF
			}
			stPSO, err := r.pipeline(stKind, stencilModeDisabled)
			if err != nil {
				return err
			}
			if stPSO != st.boundPSO {
				r.cs.call3NoPtr(r.dev.dp.cmdBindPipeline, cmd, vkPipelineBindPointGraphics, uintptr(stPSO))
				st.boundPSO = stPSO
			}
			r.cs.call3NoPtr(r.dev.dp.cmdSetStencilReference, cmd, vkStencilFaceFrontAndBack, uintptr(st.curStencilRef))
			st.stencilRefSet = true
			for _, dr := range r.dirtyRects {
				area := batchClip.Intersect(dr).Sub(image.Pt(t.origX, t.origY))
				if area.Empty() {
					continue
				}
				r.scRectScratch = vkRect2D{
					Offset: vkOffset2D{X: int32(area.Min.X), Y: int32(area.Min.Y)},
					Extent: vkExtent2D{Width: uint32(area.Dx()), Height: uint32(area.Dy())},
				}
				if !st.hasScissor || r.scRectScratch != st.lastScissor {
					r.cs.call4(r.dev.dp.cmdSetScissor, cmd, 0, 1, uintptr(unsafe.Pointer(&r.scRectScratch)))
					st.lastScissor = r.scRectScratch
					st.hasScissor = true
				}
				r.cs.call5NoPtr(r.dev.dp.cmdDraw, cmd, 4, uintptr(count), 0, uintptr(start))
			}
			drawStMode = stencilModeTestEqual
		}

		pso, err := r.pipeline(kind, drawStMode)
		if err != nil {
			return err
		}
		if pso != st.boundPSO {
			r.cs.call3NoPtr(r.dev.dp.cmdBindPipeline, cmd, vkPipelineBindPointGraphics, uintptr(pso))
			st.boundPSO = pso
		}
		if drawStMode == stencilModeTestEqual && !st.stencilRefSet {
			r.cs.call3NoPtr(r.dev.dp.cmdSetStencilReference, cmd, vkStencilFaceFrontAndBack, uintptr(st.curStencilRef))
			st.stencilRefSet = true
		}
		if texDS != 0 && !hasMixedImageSampler && texDS != st.boundTexDS {
			r.curTexDS = texDS
			r.cs.call8(r.dev.dp.cmdBindDescriptorSets, cmd, vkPipelineBindPointGraphics,
				uintptr(pl), 1, 1, uintptr(unsafe.Pointer(&r.curTexDS)), 0, 0)
			st.boundTexDS = texDS
		}

		if hasMixedImageSampler {
			endPrim := min(int(start+count), len(plan.Primitives))
			for subStart := int(start); subStart < endPrim; {
				wantNearest := plan.Primitives[subStart].Flags&scene.PrimFlagFilterNearest != 0
				subEnd := subStart + 1
				for subEnd < endPrim && (plan.Primitives[subEnd].Flags&scene.PrimFlagFilterNearest != 0) == wantNearest {
					subEnd++
				}
				subDS := texDS
				if wantNearest && texDSNearest != 0 {
					subDS = texDSNearest
				}
				if subDS != 0 && subDS != st.boundTexDS {
					r.curTexDS = subDS
					r.cs.call8(r.dev.dp.cmdBindDescriptorSets, cmd, vkPipelineBindPointGraphics,
						uintptr(pl), 1, 1, uintptr(unsafe.Pointer(&r.curTexDS)), 0, 0)
					st.boundTexDS = subDS
				}
				subCount := uint32(subEnd - subStart)
				for _, dr := range r.dirtyRects {
					area := batchClip.Intersect(dr).Sub(image.Pt(t.origX, t.origY))
					if area.Empty() {
						continue
					}
					r.scRectScratch = vkRect2D{
						Offset: vkOffset2D{X: int32(area.Min.X), Y: int32(area.Min.Y)},
						Extent: vkExtent2D{Width: uint32(area.Dx()), Height: uint32(area.Dy())},
					}
					if !st.hasScissor || r.scRectScratch != st.lastScissor {
						r.cs.call4(r.dev.dp.cmdSetScissor, cmd, 0, 1, uintptr(unsafe.Pointer(&r.scRectScratch)))
						st.lastScissor = r.scRectScratch
						st.hasScissor = true
					}
					r.cs.call5NoPtr(r.dev.dp.cmdDraw, cmd, 4, uintptr(subCount), 0, uintptr(subStart))
					stats.Draws++
					stats.Instances += subCount
				}
				subStart = subEnd
			}
		} else {
			for _, dr := range r.dirtyRects {
				area := batchClip.Intersect(dr).Sub(image.Pt(t.origX, t.origY))
				if area.Empty() {
					continue
				}
				r.scRectScratch = vkRect2D{
					Offset: vkOffset2D{X: int32(area.Min.X), Y: int32(area.Min.Y)},
					Extent: vkExtent2D{Width: uint32(area.Dx()), Height: uint32(area.Dy())},
				}
				if !st.hasScissor || r.scRectScratch != st.lastScissor {
					r.cs.call4(r.dev.dp.cmdSetScissor, cmd, 0, 1, uintptr(unsafe.Pointer(&r.scRectScratch)))
					st.lastScissor = r.scRectScratch
					st.hasScissor = true
				}
				r.cs.call5NoPtr(r.dev.dp.cmdDraw, cmd, 4, uintptr(count), 0, uintptr(start))
				stats.Draws++
				stats.Instances += count
			}
		}
	}
	return nil
}
