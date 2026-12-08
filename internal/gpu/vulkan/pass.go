//go:build (linux || darwin) && !android && (amd64 || arm64)

package vulkan

import (
	"image"
	"math"
	"unsafe"

	"github.com/ekesti/etch/gfx/atlas"
	"github.com/ekesti/etch/gfx/geom"
	"github.com/ekesti/etch/gfx/gpu"
	"github.com/ekesti/etch/gfx/scene"
)

func rectUnionF(a, b geom.RectF) geom.RectF {
	if a.W <= 0 || a.H <= 0 {
		return b
	}
	if b.W <= 0 || b.H <= 0 {
		return a
	}
	minX := min(a.X, b.X)
	minY := min(a.Y, b.Y)
	maxX := max(a.X+a.W, b.X+b.W)
	maxY := max(a.Y+a.H, b.Y+b.H)
	return geom.RectF{X: minX, Y: minY, W: maxX - minX, H: maxY - minY}
}

func batchScreenRect(batchBounds geom.RectF, unbounded bool, layer *scene.LayerGPU, scale float32, batchClip image.Rectangle) (image.Rectangle, bool) {
	if unbounded || batchBounds.W <= 0 || batchBounds.H <= 0 || layer.IsTransform3D() {
		return batchClip, true
	}
	if scale <= 0 {
		scale = 1
	}
	wb := scene.TransformRect(layer.Transform, batchBounds)
	if wb.W <= 0 || wb.H <= 0 {
		return image.Rectangle{}, false
	}
	r := image.Rect(
		int(math.Floor(wb.X*float64(scale)))-1,
		int(math.Floor(wb.Y*float64(scale)))-1,
		int(math.Ceil((wb.X+wb.W)*float64(scale)))+1,
		int(math.Ceil((wb.Y+wb.H)*float64(scale)))+1,
	).Intersect(batchClip)
	return r, !r.Empty()
}

type vkBatchState struct {
	slabsBound         bool
	boundPL            vkPipelineLayout
	boundPSO           vkPipeline
	boundTexDS         vkDescriptorSet
	boundUVDS          vkDescriptorSet
	boundClipDS        vkDescriptorSet
	boundHasClipMask   uint32
	hasBoundImageCfg   bool
	boundImageCfg      uint32
	hasScissor         bool
	lastScissor        vkRect2D
	curStencilRef      uint32
	hasActiveStencil   bool
	activeStencilLayer scene.LayerID
	stencilRefSet      bool
	stBase             uint8
}

func (st *vkBatchState) resetAfterReopen() {
	st.slabsBound = false
	st.boundPL = 0
	st.boundPSO = 0
	st.boundTexDS = 0
	st.boundUVDS = 0
	st.boundClipDS = 0
	st.boundHasClipMask = 0
	st.hasBoundImageCfg = false
	st.boundImageCfg = 0
	st.hasScissor = false
	st.curStencilRef = 0
	st.hasActiveStencil = false
	st.stencilRefSet = false
}

func (r *Renderer) bindPipelineIfChanged(cmd vkCommandBuffer, st *vkBatchState, pso vkPipeline) {
	if pso != st.boundPSO {
		vkCall3NoPtr(r.dev.dp.cmdBindPipeline, cmd, vkPipelineBindPointGraphics, uintptr(pso))
		st.boundPSO = pso
	}
}

func (r *Renderer) setScissorIfChanged(cmd vkCommandBuffer, st *vkBatchState, area image.Rectangle) {
	r.scRectScratch = vkRect2D{
		Offset: vkOffset2D{X: int32(area.Min.X), Y: int32(area.Min.Y)},
		Extent: vkExtent2D{Width: uint32(area.Dx()), Height: uint32(area.Dy())},
	}
	if !st.hasScissor || r.scRectScratch != st.lastScissor {
		vkCall4(r.dev.dp.cmdSetScissor, cmd, 0, 1, uintptr(unsafe.Pointer(&r.scRectScratch)))
		st.lastScissor = r.scRectScratch
		st.hasScissor = true
	}
}

func (r *Renderer) drawClippedDirtyRects(
	cmd vkCommandBuffer,
	st *vkBatchState,
	origin image.Point,
	clip image.Rectangle,
	vertCount, instCount, firstInst uint32,
) uint32 {
	return r.drawClippedDirtyRectsCulled(cmd, st, origin, clip, clip, vertCount, instCount, firstInst)
}

func (r *Renderer) drawClippedDirtyRectsCulled(
	cmd vkCommandBuffer,
	st *vkBatchState,
	origin image.Point,
	clip image.Rectangle,
	cullClip image.Rectangle,
	vertCount, instCount, firstInst uint32,
) uint32 {
	var draws uint32
	for _, dr := range r.dirtyRects {
		if cullClip.Intersect(dr).Empty() {
			continue
		}
		area := clip.Intersect(dr).Sub(origin)
		if area.Empty() {
			continue
		}
		r.setScissorIfChanged(cmd, st, area)
		vkCall5NoPtr(r.dev.dp.cmdDraw, cmd, uintptr(vertCount), uintptr(instCount), 0, uintptr(firstInst))
		draws++
	}
	return draws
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
			rtInfo := rootTarget
			if rtInfo.needDepth && pn.EarlyZTotalPrims > 0 {
				rtInfo.depthStep = 0.5 / float32(pn.EarlyZTotalPrims+2)
			} else {
				rtInfo.needDepth = false
				rtInfo.depthVW = 0
			}
			r.beginDynamicRenderingRect(cmd, rtInfo.vw, rtInfo.depthVW, rtInfo.stencilVW, rtInfo.w, rtInfo.h, rootRenderArea, rootLoad, vkAttachmentLoadOpClear)
			st := vkBatchState{}
			if rtInfo.stencilVW != 0 {
				st.stBase = stencilModeDisabled
			}
			if rootLoad == vkAttachmentLoadOpLoad {
				r.clearDirtyColorRects(cmd)
			}
			useEarlyZ := plan.Flags&scene.PlanHasOpaqueEarlyZ != 0 && rtInfo.needDepth
			for i := range ops {
				op := &ops[i]
				if op.Kind == scene.OpDrawBatches {
					batches := plan.Batches[op.BatchStart : op.BatchStart+op.BatchCount]
					rtInfo.orders = nil
					rtInfo.batchBounds = nil
					if int(op.BatchStart+op.BatchCount) <= len(plan.BatchBounds) {
						rtInfo.batchBounds = plan.BatchBounds[op.BatchStart : op.BatchStart+op.BatchCount]
					}
					if useEarlyZ && op.EarlyZCount > 0 {
						batches = plan.EarlyZBatches[op.EarlyZStart : op.EarlyZStart+op.EarlyZCount]
						rtInfo.orders = plan.EarlyZOrders[op.EarlyZStart : op.EarlyZStart+op.EarlyZCount]
						rtInfo.batchBounds = nil
						if int(op.EarlyZStart+op.EarlyZCount) <= len(plan.EarlyZBatchBounds) {
							rtInfo.batchBounds = plan.EarlyZBatchBounds[op.EarlyZStart : op.EarlyZStart+op.EarlyZCount]
						}
					}
					if err := r.encodeBatches(cmd, rtInfo, &st, batches, plan, res, scale, frame, damageUnion, stats); err != nil {
						return err
					}
				} else {
					if err := r.encodeCompositePass(cmd, rtInfo, &st, op, plan, res, frame, damageUnion, stats); err != nil {
						return err
					}
				}
			}
			vkCall1NoPtr(r.dev.dp.cmdEndRendering, cmd)
			continue
		}

		if pn.BoundsPx.Empty() {
			continue
		}
		pw, ph := pn.BoundsPx.Dx(), pn.BoundsPx.Dy()
		var rt *vkPassRT
		rtIdx := -1
		if pn.Kind == scene.PassExport {
			rt = r.acquireExportPassRT(pn.ExportID, pw, ph, frame)
			if rt == nil {
				continue
			}
		} else {
			var ok bool
			rtIdx, ok = r.acquirePassRT(pw, ph, frame)
			if !ok {
				continue
			}
			r.passRTIdx[passIdx] = rtIdx
			rt = &r.passRTs[rtIdx]
		}

		// Transition pass RT -> COLOR_ATTACHMENT_OPTIMAL (UNDEFINED discards old contents).
		oldStage := vkFlags(vkPipelineStageTopOfPipeBit)
		if rt.tex.layout == vkImageLayoutShaderReadOnlyOptimal {
			oldStage = vkPipelineStageFragmentShaderBit
		}
		cmdTransitionImage(r.dev, cmd, &r.barScratch, rt.tex.img, vkImageAspectColorBit,
			vkImageLayoutUndefined, vkImageLayoutColorAttachmentOptimal,
			0, vkAccessColorAttachmentReadBit|vkAccessColorAttachmentWriteBit,
			oldStage, vkPipelineStageColorAttachmentOutputBit)
		rt.tex.layout = vkImageLayoutColorAttachmentOptimal

		needSt := passNeedsStencil(plan, ops)
		needPassDepth := plan.Flags&scene.PlanHasOpaqueEarlyZ != 0 && r.dev.depthStencilFmt != 0 && pn.EarlyZTotalPrims > 0
		var stTex, dsTex vkTex
		if needPassDepth {
			dsTex = r.ensurePassRTDepthStencilPtr(rt)
			if dsTex.img != 0 && dsTex.layout != vkImageLayoutDepthStencilAttachmentOptimal {
				cmdTransitionImage(r.dev, cmd, &r.barScratch, dsTex.img, stencilAspectMask(r.dev.depthStencilFmt),
					dsTex.layout, vkImageLayoutDepthStencilAttachmentOptimal,
					0, vkAccessDepthStencilReadBit|vkAccessDepthStencilWriteBit,
					vkPipelineStageTopOfPipeBit, vkPipelineStageEarlyFragmentTestsBit)
				rt.depthStencil.layout = vkImageLayoutDepthStencilAttachmentOptimal
			}
			if needSt {
				stTex = dsTex
			}
		} else if needSt {
			stTex = r.ensurePassRTStencilPtr(rt)
			if stTex.img != 0 && stTex.layout != vkImageLayoutDepthStencilAttachmentOptimal {
				cmdTransitionImage(r.dev, cmd, &r.barScratch, stTex.img, stencilAspectMask(r.dev.stencilFmt),
					stTex.layout, vkImageLayoutDepthStencilAttachmentOptimal,
					0, vkAccessDepthStencilReadBit|vkAccessDepthStencilWriteBit,
					vkPipelineStageTopOfPipeBit, vkPipelineStageEarlyFragmentTestsBit)
				rt.stencil.layout = vkImageLayoutDepthStencilAttachmentOptimal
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
			depthVW:        dsTex.view,
			depthImg:       dsTex.img,
			w:              pw,
			h:              ph,
			origX:          pn.BoundsPx.Min.X,
			origY:          pn.BoundsPx.Min.Y,
			canSample:      true,
			canTransferSrc: true,
			needStencil:    stTex.view != 0,
			needDepth:      dsTex.view != 0,
		}
		if t.needDepth {
			t.depthStep = 0.5 / float32(pn.EarlyZTotalPrims+2)
		}
		r.beginDynamicRenderingArea(cmd, t.vw, t.depthVW, t.stencilVW, pw, ph, vkAttachmentLoadOpClear, vkAttachmentLoadOpClear)
		st := vkBatchState{}
		if t.stencilVW != 0 {
			st.stBase = stencilModeDisabled
		}
		for i := range ops {
			op := &ops[i]
			if op.Kind == scene.OpDrawBatches {
				batches := plan.Batches[op.BatchStart : op.BatchStart+op.BatchCount]
				t.orders = nil
				t.batchBounds = nil
				if int(op.BatchStart+op.BatchCount) <= len(plan.BatchBounds) {
					t.batchBounds = plan.BatchBounds[op.BatchStart : op.BatchStart+op.BatchCount]
				}
				if t.needDepth && op.EarlyZCount > 0 {
					batches = plan.EarlyZBatches[op.EarlyZStart : op.EarlyZStart+op.EarlyZCount]
					t.orders = plan.EarlyZOrders[op.EarlyZStart : op.EarlyZStart+op.EarlyZCount]
					t.batchBounds = nil
					if int(op.EarlyZStart+op.EarlyZCount) <= len(plan.EarlyZBatchBounds) {
						t.batchBounds = plan.EarlyZBatchBounds[op.EarlyZStart : op.EarlyZStart+op.EarlyZCount]
					}
				}
				if err := r.encodeBatches(cmd, t, &st, batches, plan, res, scale, frame, pn.BoundsPx, stats); err != nil {
					return err
				}
			} else {
				if err := r.encodeCompositePass(cmd, t, &st, op, plan, res, frame, pn.BoundsPx, stats); err != nil {
					return err
				}
			}
		}
		vkCall1NoPtr(r.dev.dp.cmdEndRendering, cmd)

		// Transition pass target -> SHADER_READ_ONLY_OPTIMAL for sampling (or blur downsample / export).
		cmdTransitionImage(r.dev, cmd, &r.barScratch, rt.tex.img, vkImageAspectColorBit,
			vkImageLayoutColorAttachmentOptimal, vkImageLayoutShaderReadOnlyOptimal,
			vkAccessColorAttachmentWriteBit, vkAccessShaderReadBit,
			vkPipelineStageColorAttachmentOutputBit, vkPipelineStageFragmentShaderBit)
		rt.tex.layout = vkImageLayoutShaderReadOnlyOptimal

		if pn.Kind == scene.PassBlur && pn.BlurRadius > 0 && rtIdx >= 0 {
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

func (r *Renderer) passRTForNode(passIdx int, plan *scene.FramePlan) *vkPassRT {
	if passIdx < 0 || passIdx >= len(plan.Passes) {
		return nil
	}
	if plan.Passes[passIdx].Kind == scene.PassExport {
		return r.exportRTs[plan.Passes[passIdx].ExportID]
	}
	if passIdx < len(r.passRTIdx) && r.passRTIdx[passIdx] >= 0 {
		return &r.passRTs[r.passRTIdx[passIdx]]
	}
	return nil
}

type customPassUniforms struct {
	rectPx  [4]float32
	vpPx    [4]float32
	radiiPx [4]float32
	color   [4]float32
	u0      [4]float32
	u1      [4]float32
	u2      [4]float32
	uvRect  [4]float32
}

func (r *Renderer) encodeCompositeCustomPass(
	cmd vkCommandBuffer,
	t vkTargetInfo,
	st *vkBatchState,
	op *scene.PassOp,
	res gpu.Resources,
	srcRT *vkPassRT,
	compositeClip image.Rectangle,
	stats *gpu.FrameStats,
) error {
	if res.Materials == nil || op.EffectMaterial == 0 || srcRT == nil {
		return nil
	}
	matEntry, ok := res.Materials.Get(op.EffectMaterial)
	if !ok || len(matEntry.Desc.SPIRV) == 0 {
		return nil
	}
	cpso, err := r.dev.customPassPipeline(matEntry, r.colorFmt, st.stBase, depthModeNone)
	if err != nil || cpso == 0 {
		return err
	}

	samp := r.dev.samplerLinear
	if op.EffectFilterNearest {
		samp = r.dev.samplerNearest
	}
	var views [gpu.MaxCustomTextures]vkImageView
	var samps [gpu.MaxCustomTextures]vkSampler
	views[0] = srcRT.tex.view
	samps[0] = samp
	for k := range 3 {
		samps[k+1] = samp
		if op.EffectTex[k] != 0 {
			if ext := r.store.extTexture(op.EffectTex[k]); ext != nil && ext.tex.view != 0 {
				views[k+1] = ext.tex.view
			}
		}
	}
	customDS := r.store.allocCustomTexSet(r.curSlot, views, samps)
	if customDS == 0 {
		return nil
	}

	rgba := op.EffectTint
	if rgba == 0 {
		rgba = scene.PackRGBA8(255, 255, 255, 255)
	}
	tint := gpu.UnpackRGBA8(rgba)
	cpu := customPassUniforms{
		rectPx: [4]float32{
			float32(op.BoundsPx.Min.X - t.origX),
			float32(op.BoundsPx.Min.Y - t.origY),
			float32(op.BoundsPx.Dx()),
			float32(op.BoundsPx.Dy()),
		},
		vpPx: [4]float32{float32(t.w), float32(t.h), 0, 0},
		color: [4]float32{
			tint[0] * op.Opacity,
			tint[1] * op.Opacity,
			tint[2] * op.Opacity,
			tint[3] * op.Opacity,
		},
		u0: op.EffectU0,
		u1: op.EffectU1,
		u2: op.EffectU2,
	}

	r.bindPipelineIfChanged(cmd, st, cpso)
	r.curTexDS = customDS
	vkCall8(r.dev.dp.cmdBindDescriptorSets, cmd, vkPipelineBindPointGraphics,
		uintptr(r.dev.plCustomPass), 1, 1, uintptr(unsafe.Pointer(&r.curTexDS)), 0, 0)
	vkCall6(r.dev.dp.cmdPushConstants, cmd, uintptr(r.dev.plCustomPass),
		vkShaderStageVertexBit|vkShaderStageFragmentBit, 0, unsafe.Sizeof(cpu), uintptr(unsafe.Pointer(&cpu)))

	st.slabsBound = false
	st.boundPL = 0
	st.boundTexDS = 0
	st.boundClipDS = 0

	draws := r.drawClippedDirtyRects(cmd, st, image.Pt(t.origX, t.origY), compositeClip, 4, 1, 0)
	stats.Draws += draws
	stats.Instances += draws
	stats.CustomDraws += draws
	return nil
}

func (r *Renderer) encodeCompositePass(
	cmd vkCommandBuffer,
	t vkTargetInfo,
	st *vkBatchState,
	op *scene.PassOp,
	plan *scene.FramePlan,
	res gpu.Resources,
	frame uint64,
	damageUnion image.Rectangle,
	stats *gpu.FrameStats,
) error {
	if op.BoundsPx.Empty() || int(op.PassIndex) >= len(plan.Passes) {
		return nil
	}
	srcRT := r.passRTForNode(int(op.PassIndex), plan)
	if srcRT == nil {
		return nil
	}
	srcDS := srcRT.tex.descSet

	targetRect := image.Rect(t.origX, t.origY, t.origX+t.w, t.origY+t.h)
	localOp := op.BoundsPx.Sub(image.Pt(t.origX, t.origY)).Intersect(image.Rect(0, 0, t.w, t.h))
	if localOp.Empty() {
		return nil
	}
	compositeClip := op.BoundsPx.Intersect(targetRect)
	hasOverlap := false
	for _, dr := range r.dirtyRects {
		if !compositeClip.Intersect(dr).Empty() {
			hasOverlap = true
			break
		}
	}
	if !hasOverlap {
		return nil
	}
	if op.EffectMaterial != 0 {
		return r.encodeCompositeCustomPass(cmd, t, st, op, res, srcRT, compositeClip, stats)
	}

	var maskDS vkDescriptorSet
	var maskFlags uint32
	var maskRectPx [4]float32
	if op.MaskMode != scene.MaskNone && op.MaskPass != scene.PassNone && int(op.MaskPass) < len(plan.Passes) {
		if mRT := r.passRTForNode(int(op.MaskPass), plan); mRT != nil {
			mNode := &plan.Passes[op.MaskPass]
			if !mNode.BoundsPx.Empty() {
				maskDS = mRT.tex.descSet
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

			vkCall1NoPtr(r.dev.dp.cmdEndRendering, cmd)
			r.cmdCopyImageRegion(cmd,
				t.img, vkImageLayoutColorAttachmentOptimal,
				snapTex.img, vkImageLayoutUndefined, vkImageLayoutShaderReadOnlyOptimal,
				vkOffset3D{X: int32(localOp.Min.X), Y: int32(localOp.Min.Y), Z: 0},
				vkOffset3D{}, uint32(localOp.Dx()), uint32(localOp.Dy()),
			)
			snapTex.layout = vkImageLayoutShaderReadOnlyOptimal
			r.beginDynamicRenderingRect(cmd, t.vw, t.depthVW, t.stencilVW, t.w, t.h, r.curRenderArea, vkAttachmentLoadOpLoad, vkAttachmentLoadOpClear)
			st.resetAfterReopen()
		}
	}

	dm := uint8(depthModeNone)
	if t.needDepth {
		dm = depthModeAttDisabled
	}
	pso, err := r.pipelineSpec(kind, clipSpecNone, st.stBase, dm)
	if err != nil {
		return err
	}
	pl := r.dev.pipelineLayoutForKind(kind)
	r.bindPipelineIfChanged(cmd, st, pso)

	var cf [4]float32
	if op.HasColorFilter {
		cf = [4]float32{op.ColorFilter[0], op.ColorFilter[1], op.ColorFilter[2], 1}
	}
	r.bu = blurUniforms{
		boundsPx: [4]float32{
			float32(op.BoundsPx.Min.X - t.origX),
			float32(op.BoundsPx.Min.Y - t.origY),
			float32(op.BoundsPx.Dx()),
			float32(op.BoundsPx.Dy()),
		},
		radiiPx:     maskRectPx,
		opacity:     op.Opacity,
		hasTint:     uint32(op.Blend),
		layerID:     uint32(op.MaskMode),
		flags:       maskFlags,
		colorFilter: cf,
	}

	r.curTexDS = srcDS
	vkCall8(r.dev.dp.cmdBindDescriptorSets, cmd, vkPipelineBindPointGraphics,
		uintptr(pl), 0, 1, uintptr(unsafe.Pointer(&r.curTexDS)), 0, 0)
	r.curTexDS = maskDS
	vkCall8(r.dev.dp.cmdBindDescriptorSets, cmd, vkPipelineBindPointGraphics,
		uintptr(pl), 1, 1, uintptr(unsafe.Pointer(&r.curTexDS)), 0, 0)
	if dstSnapDS != 0 && kind == psoPassBlend {
		r.curTexDS = dstSnapDS
		vkCall8(r.dev.dp.cmdBindDescriptorSets, cmd, vkPipelineBindPointGraphics,
			uintptr(pl), 2, 1, uintptr(unsafe.Pointer(&r.curTexDS)), 0, 0)
	}
	vkCall6(r.dev.dp.cmdPushConstants, cmd, uintptr(pl),
		vkShaderStageFragmentBit, 0, unsafe.Sizeof(r.bu), uintptr(unsafe.Pointer(&r.bu)))
	st.slabsBound = false
	st.boundTexDS = 0
	st.boundClipDS = 0

	draws := r.drawClippedDirtyRects(cmd, st, image.Pt(t.origX, t.origY), compositeClip, 3, 1, 0)
	stats.Draws += draws
	stats.Instances += draws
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
	origin := image.Pt(t.origX, t.origY)
	hasA8Clips := res.ShapeAtlas != nil && plan.Flags&scene.PlanHasClipMask != 0
	hasAnyClipChains := plan.Flags&scene.PlanHasClipChains != 0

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
		if batch.Clip != scene.ClipNone && !t.skipClip {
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
				st.resetAfterReopen()
			}
			continue
		}

		firstIdx := i
		start := batch.Range.Start
		count := batch.Range.Count
		shader := batch.Shader
		isOpaque := t.needDepth && batch.Flags&scene.BatchFlagOpaque != 0
		var runBounds geom.RectF
		runUnbounded := batch.Flags&scene.BatchFlagUnbounded != 0 || i >= len(t.batchBounds)
		if !runUnbounded {
			runBounds = t.batchBounds[i]
		}

		var texDS, texUVDS vkDescriptorSet
		var texDSNearest, texUVDSNearest vkDescriptorSet
		hasMixedImageSampler := false
		useBindless := false
		isExtImage := false
		isExtNV12 := false
		var isCustom bool
		var customMat gpu.MaterialEntry
		var customViews [gpu.MaxCustomTextures]vkImageView
		var customSamps [gpu.MaxCustomTextures]vkSampler
		var customBackdropBlur float32
		var extCfg uint32
		var bindlessKind psoKind
		if !isOpaque {
			switch shader {
			case scene.ShaderCustom:
				if res.Materials == nil {
					continue
				}
				matEntry, ok := res.Materials.Get(uint16(batch.AtlasPage))
				if !ok || len(matEntry.Desc.SPIRV) == 0 {
					continue
				}
				isCustom = true
				customMat = matEntry
				var texIDs [gpu.MaxCustomTextures]uint16
				wantNearest := false
				if int(start) < len(plan.Primitives) {
					pr := plan.Primitives[start]
					wantNearest = pr.Flags&scene.PrimFlagFilterNearest != 0
					if pr.Flags&scene.PrimFlagCustomBinding != 0 {
						bid := int(pr.ExtraParamID)
						if bid > 0 && bid < len(plan.CustomBindings) {
							cb := plan.CustomBindings[bid]
							texIDs = cb.Tex
							customBackdropBlur = cb.BackdropBlur
						}
					} else {
						texIDs[0] = uint16(pr.ExtraParamID)
					}
				}
				samp := r.dev.samplerLinear
				if wantNearest {
					samp = r.dev.samplerNearest
				}
				zeroView := r.store.zeroTex.view
				for k := range gpu.MaxCustomTextures {
					customSamps[k] = samp
					if texIDs[k] != 0 {
						if ext := r.store.extTexture(texIDs[k]); ext != nil && ext.tex.view != 0 {
							customViews[k] = ext.tex.view
							continue
						}
					}
					customViews[k] = zeroView
				}
			case scene.ShaderGlyphMask, scene.ShaderGlyphColor, scene.ShaderGlyphSubpixel:
				texDS = r.store.atlasDescriptor(batch.AtlasKind, atlas.PageID(batch.AtlasPage))
			case scene.ShaderClipMask:
				texDS = r.store.atlasDescriptor(scene.AtlasShape, atlas.PageID(batch.AtlasPage))
			case scene.ShaderImage:
				imgID := uint16(batch.AtlasPage)
				isExtImage = batch.AtlasKind == scene.ImageSourceExternal
				var baseDS, baseUVDS vkDescriptorSet
				if isExtImage {
					if ext := r.store.extTexture(imgID); ext != nil {
						baseDS = ext.tex.descSet
						isExtNV12 = ext.isNV12
						if isExtNV12 {
							baseUVDS = ext.texUV.descSet
							extCfg = uint32(ext.cs&3) | (uint32(ext.rng&1) << 2)
						}
					}
				} else {
					baseDS = r.store.imageDescriptor(imgID)
				}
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
						if isExtImage {
							texDSNearest = r.store.extDescriptorNearest(imgID)
							if isExtNV12 {
								texUVDS = baseUVDS
								texUVDSNearest = r.store.extUVDescriptor(imgID, true)
							}
						} else {
							texDSNearest = r.store.imageDescriptorNearest(imgID)
						}
					} else if firstNearest {
						if isExtImage {
							texDS = r.store.extDescriptorNearest(imgID)
							if isExtNV12 {
								texUVDS = r.store.extUVDescriptor(imgID, true)
							}
						} else {
							texDS = r.store.imageDescriptorNearest(imgID)
						}
					} else {
						texDS = baseDS
						texUVDS = baseUVDS
					}
				}
			}
			if (shader == scene.ShaderGlyphMask || shader == scene.ShaderGlyphColor ||
				shader == scene.ShaderGlyphSubpixel || shader == scene.ShaderImage ||
				shader == scene.ShaderClipMask) && texDS == 0 {
				continue
			}

			// P2.1: Coalesce contiguous multi-page glyph / multi-image runs (< 64) via bindless descriptor array.
			if r.dev.hasBindless && r.store.bindlessPool != 0 &&
				((shader == scene.ShaderGlyphMask && batch.AtlasKind == scene.AtlasMask) ||
					(shader == scene.ShaderGlyphColor && batch.AtlasKind == scene.AtlasColor) ||
					(shader == scene.ShaderImage && !isExtImage && batch.AtlasKind == scene.ImageSourceCache && !hasMixedImageSampler && !r.store.imageIsA8(uint16(batch.AtlasPage)))) &&
				batch.AtlasPage < 64 && hasClipMask == 0 && batch.Clip != scene.ClipA8Mask &&
				(batch.Clip == scene.ClipNone || layer.ClipTier() == batch.Clip) {
				endIdx := i
				multiPage := false
				prevPage := batch.AtlasPage
				prevEnd := start + count
				for j := i + 1; j < len(batches); j++ {
					nb := batches[j]
					if nb.Range.Count == 0 || int(nb.LayerID) >= len(plan.Layers) {
						break
					}
					if nb.Range.Start != prevEnd ||
						nb.Shader != shader ||
						nb.AtlasKind != batch.AtlasKind ||
						nb.Clip != batch.Clip ||
						nb.AtlasPage >= 64 ||
						(t.needDepth && nb.Flags&scene.BatchFlagOpaque != 0) {
						break
					}
					nl := plan.Layers[nb.LayerID]
					if !nl.Visible() || nl.Opacity <= 0 {
						break
					}
					if nb.Clip != scene.ClipNone {
						if nb.LayerID != batch.LayerID {
							break
						}
					} else if nl.HasClipChain() || nl.ClipTier() != scene.ClipNone {
						break
					}
					if t.needDepth && j < len(t.orders) && t.orders[j] != t.orders[j-1]+batches[j-1].Range.Count {
						break
					}
					if shader == scene.ShaderImage {
						if r.store.imageIsA8(uint16(nb.AtlasPage)) || r.store.imageView(uint16(nb.AtlasPage)) == 0 {
							break
						}
						nEnd := min(int(nb.Range.Start+nb.Range.Count), len(plan.Primitives))
						if int(nb.Range.Start) < nEnd {
							nFirst := plan.Primitives[nb.Range.Start].Flags&scene.PrimFlagFilterNearest != 0
							mixed := false
							for pIdx := int(nb.Range.Start) + 1; pIdx < nEnd; pIdx++ {
								if (plan.Primitives[pIdx].Flags&scene.PrimFlagFilterNearest != 0) != nFirst {
									mixed = true
									break
								}
							}
							if mixed {
								break
							}
						}
					} else if r.store.atlasView(nb.AtlasKind, atlas.PageID(nb.AtlasPage)) == 0 {
						break
					}
					if nb.AtlasPage != prevPage {
						multiPage = true
					}
					prevEnd += nb.Range.Count
					endIdx = j
				}
				if multiPage {
					var ds vkDescriptorSet
					switch shader {
					case scene.ShaderGlyphMask:
						bindlessKind = psoGlyphMaskBindless
						ds = r.store.syncBindlessAtlas(r.curSlot, batch.AtlasKind)
					case scene.ShaderGlyphColor:
						bindlessKind = psoGlyphColorBindless
						ds = r.store.syncBindlessAtlas(r.curSlot, batch.AtlasKind)
					case scene.ShaderImage:
						bindlessKind = psoImageBindless
						clear(r.store.bindlessImgScratch[:])
						conflict := false
						for k := i; k <= endIdx; k++ {
							kb := batches[k]
							sp := r.dev.samplerLinear
							if int(kb.Range.Start) < len(plan.Primitives) && plan.Primitives[kb.Range.Start].Flags&scene.PrimFlagFilterNearest != 0 {
								sp = r.dev.samplerNearest
							}
							if prev := r.store.bindlessImgScratch[kb.AtlasPage]; prev != 0 && prev != sp {
								conflict = true
								break
							}
							r.store.bindlessImgScratch[kb.AtlasPage] = sp
						}
						if !conflict {
							ds = r.store.syncBindlessImages(r.curSlot)
						}
					}
					if ds != 0 {
						useBindless = true
						count = prevEnd - start
						texDS = ds
						for k := firstIdx; k <= endIdx; k++ {
							kb := batches[k]
							if !runUnbounded {
								if k < len(t.batchBounds) && kb.LayerID == batch.LayerID && kb.Flags&scene.BatchFlagUnbounded == 0 && t.batchBounds[k].W > 0 && t.batchBounds[k].H > 0 {
									runBounds = rectUnionF(runBounds, t.batchBounds[k])
								} else {
									runUnbounded = true
								}
							}
						}
						i = endIdx
					}
				}
			}
		}

		cullClip, ok := batchScreenRect(runBounds, runUnbounded, layer, scale, batchClip)
		if !ok {
			continue
		}
		hasBatchArea := false
		for _, dr := range r.dirtyRects {
			if !cullClip.Intersect(dr).Empty() {
				hasBatchArea = true
				break
			}
		}
		if !hasBatchArea {
			continue
		}

		var kind psoKind
		if isOpaque {
			kind = psoSolidOpaque
		} else if useBindless {
			kind = bindlessKind
		} else {
			kind = psoKindForClass(shader)
			if shader == scene.ShaderImage {
				if isExtNV12 {
					kind = psoImageYCbCr
				} else if !isExtImage && r.store.imageIsA8(uint16(batch.AtlasPage)) {
					kind = psoImageA8
				}
			}
		}

		if t.needDepth && firstIdx < len(t.orders) {
			r.fu.depthOrder = float32(t.orders[firstIdx])
			r.fu.depthStep = t.depthStep
			r.fu.baseInstance = start
			r.fu.revEnd = start + count - 1
		} else {
			r.fu.depthStep = 0
		}

		flags := hasClipMask
		if t.skipClip {
			flags |= 2
		}
		if isCustom && customMat.Desc.ReadsBackdrop && int(start) < len(plan.Primitives) {
			rtIdx, reopened, err := r.captureBackdropCustom(cmd, t, &plan.Primitives[start], layer, plan.Transforms3D, scale, customBackdropBlur, damageUnion, frame)
			if reopened {
				st.resetAfterReopen()
			}
			if err != nil {
				return err
			}
			if rtIdx < 0 {
				continue
			}
			customViews[0] = r.passRTs[rtIdx].tex.view
		}
		if isCustom {
			texDS = r.store.allocCustomTexSet(r.curSlot, customViews, customSamps)
			if texDS == 0 {
				continue
			}
		}

		pl := r.dev.pipelineLayoutForKind(kind)
		if isCustom {
			pl = r.dev.plCustom
		}
		if !st.slabsBound || st.boundPL != pl {
			r.fu.viewportW = float32(t.w)
			r.fu.viewportH = float32(t.h)
			if t.useFloatOrig {
				r.fu.passOriginX = t.passOrigFX
				r.fu.passOriginY = t.passOrigFY
			} else {
				r.fu.passOriginX = float32(t.origX)
				r.fu.passOriginY = float32(t.origY)
			}
			r.fu.imageIsA8 = extCfg
			r.fu.flags = flags
			slabs := t.slabs
			if slabs == nil {
				slabs = &r.slabs
			}
			r.bindSlabs(cmd, r.curSlot, pl, slabs)
			st.slabsBound = true
			st.boundPL = pl
			st.boundHasClipMask = flags
			st.hasBoundImageCfg = true
			st.boundImageCfg = extCfg
			st.boundClipDS = 0
			st.boundTexDS = 0
			st.boundUVDS = 0
		} else if flags != st.boundHasClipMask || !st.hasBoundImageCfg || extCfg != st.boundImageCfg || (t.needDepth && firstIdx < len(t.orders)) {
			r.fu.imageIsA8 = extCfg
			r.fu.flags = flags
			vkCall6(r.dev.dp.cmdPushConstants, cmd, uintptr(pl),
				vkShaderStageVertexBit|vkShaderStageFragmentBit, 0, unsafe.Sizeof(r.fu), uintptr(unsafe.Pointer(&r.fu)))
			st.boundHasClipMask = flags
			st.hasBoundImageCfg = true
			st.boundImageCfg = extCfg
		}
		if clipDS != 0 && clipDS != st.boundClipDS {
			r.curTexDS = clipDS
			vkCall8(r.dev.dp.cmdBindDescriptorSets, cmd, vkPipelineBindPointGraphics,
				uintptr(pl), 2, 1, uintptr(unsafe.Pointer(&r.curTexDS)), 0, 0)
			st.boundClipDS = clipDS
		}

		drawStMode := st.stBase
		drawDepthMode := uint8(depthModeNone)
		if t.needDepth {
			if isOpaque {
				drawDepthMode = depthModeOpaqueWrite
			} else {
				drawDepthMode = depthModeTranslucentTest
			}
		}
		// Built-in shaders already evaluate the full ClipNodeGPU chain with AA in
		// eval_layer_clip (SPEC_HAS_CLIP=1), so only custom shaders require the
		// hardware stencil write + test pre-pass.
		if !isOpaque && isCustom && batch.Clip == scene.ClipStencil && t.stencilVW != 0 {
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
			stDepthMode := uint8(depthModeNone)
			if t.needDepth {
				stDepthMode = depthModeAttDisabled
			}
			stPSO, err := r.pipelineSpec(stKind, clipSpecNone, stencilModeDisabled, stDepthMode)
			if err != nil {
				return err
			}
			r.bindPipelineIfChanged(cmd, st, stPSO)
			vkCall3NoPtr(r.dev.dp.cmdSetStencilReference, cmd, vkStencilFaceFrontAndBack, uintptr(st.curStencilRef))
			st.stencilRefSet = true
			r.drawClippedDirtyRectsCulled(cmd, st, origin, batchClip, cullClip, 4, count, start)
			drawStMode = stencilModeTestEqual
		}

		var pso vkPipeline
		var err error
		if isCustom {
			pso, err = r.dev.customPipeline(customMat, r.colorFmt, drawStMode, drawDepthMode)
		} else {
			clipSpec := clipSpecNone
			if !t.skipClip && (batch.Clip != scene.ClipNone || (hasAnyClipChains && (layer.HasClipChain() || batch.Flags&scene.BatchFlagUnbounded != 0))) {
				clipSpec = clipSpecActive
			}
			pso, err = r.pipelineSpec(kind, clipSpec, drawStMode, drawDepthMode)
		}
		if err != nil {
			return err
		}
		r.bindPipelineIfChanged(cmd, st, pso)
		if drawStMode == stencilModeTestEqual && !st.stencilRefSet {
			vkCall3NoPtr(r.dev.dp.cmdSetStencilReference, cmd, vkStencilFaceFrontAndBack, uintptr(st.curStencilRef))
			st.stencilRefSet = true
		}
		if texDS != 0 && !hasMixedImageSampler && (isCustom || texDS != st.boundTexDS) {
			r.curTexDS = texDS
			vkCall8(r.dev.dp.cmdBindDescriptorSets, cmd, vkPipelineBindPointGraphics,
				uintptr(pl), 1, 1, uintptr(unsafe.Pointer(&r.curTexDS)), 0, 0)
			if isCustom {
				st.boundTexDS = 0
			} else {
				st.boundTexDS = texDS
			}
		}
		if isExtNV12 && texUVDS != 0 && !hasMixedImageSampler && texUVDS != st.boundUVDS {
			r.curTexDS = texUVDS
			vkCall8(r.dev.dp.cmdBindDescriptorSets, cmd, vkPipelineBindPointGraphics,
				uintptr(pl), 3, 1, uintptr(unsafe.Pointer(&r.curTexDS)), 0, 0)
			st.boundUVDS = texUVDS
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
					vkCall8(r.dev.dp.cmdBindDescriptorSets, cmd, vkPipelineBindPointGraphics,
						uintptr(pl), 1, 1, uintptr(unsafe.Pointer(&r.curTexDS)), 0, 0)
					st.boundTexDS = subDS
				}
				if isExtNV12 {
					subUVDS := texUVDS
					if wantNearest && texUVDSNearest != 0 {
						subUVDS = texUVDSNearest
					}
					if subUVDS != 0 && subUVDS != st.boundUVDS {
						r.curTexDS = subUVDS
						vkCall8(r.dev.dp.cmdBindDescriptorSets, cmd, vkPipelineBindPointGraphics,
							uintptr(pl), 3, 1, uintptr(unsafe.Pointer(&r.curTexDS)), 0, 0)
						st.boundUVDS = subUVDS
					}
				}
				subCount := uint32(subEnd - subStart)
				draws := r.drawClippedDirtyRectsCulled(cmd, st, origin, batchClip, cullClip, 4, subCount, uint32(subStart))
				stats.Draws += draws
				stats.Instances += draws * subCount
				subStart = subEnd
			}
		} else {
			draws := r.drawClippedDirtyRectsCulled(cmd, st, origin, batchClip, cullClip, 4, count, start)
			stats.Draws += draws
			stats.Instances += draws * count
			if isCustom {
				stats.CustomDraws += draws * count
			}
		}
	}
	return nil
}
