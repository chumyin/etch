//go:build (linux || darwin) && !android && (amd64 || arm64)

package vulkan

import (
	"unsafe"

	"github.com/ekesti/etch/gfx/geom"
	"github.com/ekesti/etch/gfx/gpu"
	"github.com/ekesti/etch/gfx/scene"
)

type vkPassRT struct {
	tex           vkTex
	stencil       vkTex
	depthStencil  vkTex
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
	depthVW        vkImageView
	depthImg       vkImage
	w, h           int
	origX, origY   int
	passOrigFX     float32
	passOrigFY     float32
	useFloatOrig   bool
	skipClip       bool
	canSample      bool
	canTransferSrc bool
	needStencil    bool
	needDepth      bool
	depthStep      float32
	orders         []uint32
	batchBounds    []geom.RectF
	slabs          *vkSlabRing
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
		r.dev.destroyTexture(&tex)
		return -1, false
	}
	var mipViews [gpu.MaxProgressiveLevels + 1]vkImageView
	var mipDS [gpu.MaxProgressiveLevels + 1]vkDescriptorSet
	if mipLevels > 1 {
		for k := 0; k < mipLevels; k++ {
			vw := r.dev.createTexture2DViewLevel(tex.img, r.colorFmt, uint32(k))
			ds := r.store.allocTexDescriptorWithSampler(vw, r.dev.samplerLinear)
			if vw == 0 || ds == 0 {
				if ds != 0 {
					r.store.freeTexDescriptor(ds)
				}
				if vw != 0 {
					vkCall3NoPtr(r.dev.dp.destroyImageView, r.dev.dev, uintptr(vw), 0)
				}
				for j := 0; j < k; j++ {
					r.store.freeTexDescriptor(mipDS[j])
					vkCall3NoPtr(r.dev.dp.destroyImageView, r.dev.dev, uintptr(mipViews[j]), 0)
				}
				r.store.freeTexDescriptor(tex.descSet)
				r.dev.destroyTexture(&tex)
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
	return r.ensurePassRTStencilPtr(&r.passRTs[idx])
}

func (r *Renderer) ensurePassRTStencilPtr(rt *vkPassRT) vkTex {
	if rt.stencil.img == 0 && rt.w > 0 && rt.h > 0 && r.dev.stencilFmt != 0 {
		if st, ok := r.dev.createTexture2D(
			uint32(rt.w), uint32(rt.h), r.dev.stencilFmt,
			vkImageUsageDepthStencilAttachmentBit|vkImageUsageTransientAttachmentBit,
		); ok {
			rt.stencil = st
		}
	}
	return rt.stencil
}

func (r *Renderer) ensurePassRTDepthStencil(idx int) vkTex {
	return r.ensurePassRTDepthStencilPtr(&r.passRTs[idx])
}

func (r *Renderer) ensurePassRTDepthStencilPtr(rt *vkPassRT) vkTex {
	if rt.depthStencil.img == 0 && rt.w > 0 && rt.h > 0 && r.dev.depthStencilFmt != 0 {
		if ds, ok := r.dev.createTexture2D(
			uint32(rt.w), uint32(rt.h), r.dev.depthStencilFmt,
			vkImageUsageDepthStencilAttachmentBit|vkImageUsageTransientAttachmentBit,
		); ok {
			rt.depthStencil = ds
		}
	}
	return rt.depthStencil
}

func (r *Renderer) acquireExportPassRT(exportID uint16, w, h int, frame uint64) *vkPassRT {
	if w < 1 {
		w = 1
	}
	if h < 1 {
		h = 1
	}
	if r.exportRTs == nil {
		r.exportRTs = make(map[uint16]*vkPassRT, 4)
	}
	rt := r.exportRTs[exportID]
	if rt != nil && rt.tex.img != 0 && rt.w == w && rt.h == h {
		rt.inUse = true
		rt.lastUsedFrame = frame
		return rt
	}
	if rt != nil {
		r.destroyPassRTEntry(rt)
	}
	tex, ok := r.dev.createTexture2D(
		uint32(w), uint32(h), r.colorFmt,
		vkImageUsageColorAttachmentBit|vkImageUsageSampledBit|vkImageUsageTransferSrcBit|vkImageUsageTransferDstBit,
	)
	if !ok {
		return nil
	}
	tex.descSet = r.store.allocTexDescriptorWithSampler(tex.view, r.dev.samplerLinear)
	if tex.descSet == 0 {
		r.dev.destroyTexture(&tex)
		return nil
	}
	if rt == nil {
		rt = new(vkPassRT)
		r.exportRTs[exportID] = rt
	}
	*rt = vkPassRT{
		tex:           tex,
		w:             w,
		h:             h,
		inUse:         true,
		lastUsedFrame: frame,
	}
	return rt
}

func (r *Renderer) releaseExportPassRTs() uint64 {
	var freed uint64
	for id, rt := range r.exportRTs {
		freed += r.destroyPassRTEntry(rt)
		delete(r.exportRTs, id)
	}
	return freed
}

func (r *Renderer) destroyPassRTEntry(rt *vkPassRT) uint64 {
	var freed uint64
	for k := uint32(0); k < rt.mipLevels && int(k) < len(rt.mipViews); k++ {
		if rt.mipDS[k] != 0 && r.store != nil {
			r.store.freeTexDescriptor(rt.mipDS[k])
			rt.mipDS[k] = 0
		}
		if rt.mipViews[k] != 0 {
			vkCall3NoPtr(r.dev.dp.destroyImageView, r.dev.dev, uintptr(rt.mipViews[k]), 0)
			rt.mipViews[k] = 0
		}
	}
	rt.mipLevels = 0
	if rt.tex.descSet != 0 && r.store != nil {
		r.store.freeTexDescriptor(rt.tex.descSet)
		rt.tex.descSet = 0
	}
	freed += rt.tex.byteSize + rt.stencil.byteSize + rt.depthStencil.byteSize
	r.dev.destroyTexture(&rt.tex)
	r.dev.destroyTexture(&rt.stencil)
	r.dev.destroyTexture(&rt.depthStencil)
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
			b := plan.Batches[bi]
			if b.Shader == scene.ShaderCustom && b.Clip == scene.ClipStencil {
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
	vkCall10(r.dev.dp.cmdPipelineBarrier, cmd,
		uintptr(srcStage|dstStage), uintptr(vkPipelineStageTransferBit),
		0, 0, 0, 0, 0, 2, uintptr(unsafe.Pointer(&r.blurBars[0])))

	r.imgCopyScratch = vkImageCopy{
		SrcSubresource: vkImageSubresourceLayers{AspectMask: vkImageAspectColorBit, LayerCount: 1},
		SrcOffset:      srcOff,
		DstSubresource: vkImageSubresourceLayers{AspectMask: vkImageAspectColorBit, LayerCount: 1},
		DstOffset:      dstOff,
		Extent:         vkExtent3D{Width: w, Height: h, Depth: 1},
	}
	vkCall7(r.dev.dp.cmdCopyImage, cmd,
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
	vkCall10(r.dev.dp.cmdPipelineBarrier, cmd,
		uintptr(vkPipelineStageTransferBit), uintptr(endSrcStage|endDstStage),
		0, 0, 0, 0, 0, 2, uintptr(unsafe.Pointer(&r.blurBars[0])))
}
