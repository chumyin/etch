//go:build darwin

package metal

import (
	"fmt"
	"image"
	"unsafe"

	"github.com/ekesti/etch/gfx/gpu"
	"github.com/ekesti/etch/gfx/scene"
)

type mtlPassRT struct {
	tex           id
	stencilTex    id
	mipViews      [gpu.MaxProgressiveLevels + 1]id
	mipLevels     int
	w, h          int
	inUse         bool
	volatile      bool
	lastUsedFrame uint64
}

type mtlTargetInfo struct {
	tex         id
	stencilTex  id
	w, h        int
	origX       int
	origY       int
	needStencil bool
}

type metalBatchState struct {
	buffersBound     bool
	boundPSO         id
	boundTex         id
	boundClipTex     id
	boundHasClipMask uint32
	boundDSS         id
	stencilRef       uint8
	lastStencilLayer scene.LayerID
	hasStencilLayer  bool
	lastScissor      mtlScissorRect
	hasScissor       bool
	encHasStencil    bool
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

func (r *Renderer) acquirePassRT(w, h int, frame uint64) int {
	return r.acquirePoolPassRTWithMips(&r.passRTs, w, h, 1, frame)
}

func (r *Renderer) acquireMipPassRT(w, h, mipLevels int, frame uint64) int {
	return r.acquirePoolPassRTWithMips(&r.passRTs, w, h, mipLevels, frame)
}

func (r *Renderer) acquirePoolPassRTWithMips(pool *[]mtlPassRT, w, h, mipLevels int, frame uint64) int {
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
		if rt.inUse || rt.tex == 0 || rt.w != w || rt.h != h || rt.mipLevels != mipLevels {
			continue
		}
		if rt.volatile {
			rt.volatile = false
			prev := r.cs.msg1(rt.tex, selSetPurgeableState, uintptr(mtlPurgeableStateNonVolatile))
			if uint64(prev) == mtlPurgeableStateEmpty {
				r.destroyPassRTEntry(&rts[i])
				continue
			}
		}
		rt.inUse = true
		rt.lastUsedFrame = frame
		return i
	}
	var tex id
	var mipViews [gpu.MaxProgressiveLevels + 1]id
	if mipLevels <= 1 {
		tex = createPrivateTexture2D(
			r.dev.mtlDev,
			r.pixelFmt,
			w, h,
			mtlTextureUsageRenderTarget|mtlTextureUsageShaderRead,
		)
	} else {
		p := r.cs.poolPush()
		desc := msg4(id(clsMTLTextureDescriptor), selTexture2DDescriptorWithPixelFormat,
			uintptr(r.pixelFmt), uintptr(w), uintptr(h), 0)
		msg1(desc, selSetStorageMode, uintptr(mtlStorageModePrivate))
		msg1(desc, selSetUsage, uintptr(mtlTextureUsageRenderTarget|mtlTextureUsageShaderRead))
		msg1(desc, selSetMipmapLevelCount, uintptr(mipLevels))
		tex = msg1(r.dev.mtlDev, selNewTextureWithDescriptor, uintptr(desc))
		for k := 0; k < mipLevels; k++ {
			mipViews[k] = msgNewTextureView(tex, r.pixelFmt, uint64(k), 0)
		}
		r.cs.poolPop(p)
	}
	rt := mtlPassRT{
		tex:           tex,
		mipViews:      mipViews,
		mipLevels:     mipLevels,
		w:             w,
		h:             h,
		inUse:         true,
		lastUsedFrame: frame,
	}
	*pool = append(*pool, rt)
	return len(*pool) - 1
}

func (r *Renderer) ensurePassRTStencil(idx int) id {
	rt := &r.passRTs[idx]
	if rt.stencilTex == 0 && rt.w > 0 && rt.h > 0 {
		rt.stencilTex = createMemorylessTexture2D(r.dev.mtlDev, mtlPixelFormatStencil8, rt.w, rt.h)
	}
	return rt.stencilTex
}

func (r *Renderer) destroyPassRTAt(i int) {
	r.destroyPassRTEntry(&r.passRTs[i])
}

func (r *Renderer) destroyPassRTEntry(rt *mtlPassRT) {
	for k := 0; k < rt.mipLevels && k < len(rt.mipViews); k++ {
		if rt.mipViews[k] != 0 {
			if r.blurColorTex == rt.mipViews[k] {
				if r.blurColorAtt != 0 {
					r.cs.msg1(r.blurColorAtt, selSetTexture, 0)
				}
				r.blurColorTex = 0
			}
			releaseObj(rt.mipViews[k])
			rt.mipViews[k] = 0
		}
	}
	rt.mipLevels = 0
	if rt.tex != 0 {
		if r.mainColorTex == rt.tex {
			if r.mainColorAtt != 0 {
				r.cs.msg1(r.mainColorAtt, selSetTexture, 0)
			}
			r.mainColorTex = 0
		}
		if r.blurColorTex == rt.tex {
			if r.blurColorAtt != 0 {
				r.cs.msg1(r.blurColorAtt, selSetTexture, 0)
			}
			r.blurColorTex = 0
		}
		releaseObj(rt.tex)
		rt.tex = 0
	}
	if rt.stencilTex != 0 {
		if r.mainStencilTex == rt.stencilTex {
			if r.mainStencilAtt != 0 {
				r.cs.msg1(r.mainStencilAtt, selSetTexture, 0)
			}
			r.mainStencilTex = 0
		}
		releaseObj(rt.stencilTex)
		rt.stencilTex = 0
	}
	rt.w = 0
	rt.h = 0
	rt.inUse = false
	rt.volatile = false
}

func (r *Renderer) releaseFramePassRTs(frame uint64) {
	r.transientSharpIdx = -1
	r.releasePoolFramePassRTs(&r.passRTs, frame)
	r.releasePoolFramePassRTs(&r.progTmpRTs, frame)
}

func (r *Renderer) releasePoolFramePassRTs(pool *[]mtlPassRT, frame uint64) {
	rts := *pool
	n := len(rts)
	for i := 0; i < n; i++ {
		rt := &rts[i]
		rt.inUse = false
		if rt.tex != 0 && frame > rt.lastUsedFrame && frame-rt.lastUsedFrame > 30 {
			r.destroyPassRTEntry(rt)
		}
	}
	for n > 0 && rts[n-1].tex == 0 {
		n--
	}
	*pool = rts[:n]
}

func (r *Renderer) releaseAllPassRTs() {
	r.releaseAllPoolPassRTs(&r.passRTs)
	r.releaseAllPoolPassRTs(&r.progTmpRTs)
}

func (r *Renderer) releaseAllPoolPassRTs(pool *[]mtlPassRT) {
	rts := *pool
	for i := range rts {
		r.destroyPassRTEntry(&rts[i])
	}
	*pool = rts[:0]
}

func (r *Renderer) markPassRTsVolatile() uint64 {
	bpp := r.pixelFormatBPP()
	return r.markPoolVolatile(r.passRTs, bpp) + r.markPoolVolatile(r.progTmpRTs, bpp)
}

func (r *Renderer) markPoolVolatile(rts []mtlPassRT, bpp uint64) uint64 {
	var total uint64
	for i := range rts {
		rt := &rts[i]
		if rt.tex == 0 {
			continue
		}
		if !rt.volatile {
			r.cs.msg1(rt.tex, selSetPurgeableState, uintptr(mtlPurgeableStateVolatile))
			rt.volatile = true
		}
		for k := 0; k < max(rt.mipLevels, 1); k++ {
			mw := max(rt.w>>uint(k), 1)
			mh := max(rt.h>>uint(k), 1)
			total += uint64(mw*mh) * bpp
		}
	}
	return total
}

func planNeedsPassDstCopy(plan *scene.FramePlan) bool {
	if plan == nil || plan.Flags&scene.PlanHasPasses == 0 {
		return false
	}
	for i := range plan.Passes {
		if plan.Passes[i].NeedsDstCopy {
			return true
		}
	}
	return false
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

func (r *Renderer) encodePassGraph(
	cmd id,
	rootTarget id,
	rootLoad uint64,
	rootNeedStencil bool,
	plan *scene.FramePlan,
	res gpu.Resources,
	scale float32,
	frame uint64,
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
			var rootStencil id
			if rootNeedStencil {
				rootStencil = r.stencilTex
			}
			enc := r.beginRenderPass(cmd, rootTarget, r.width, r.height, rootLoad, rootStencil)
			if enc == 0 {
				return fmt.Errorf("metal: failed to begin root render pass")
			}
			r.curEnc = enc
			t := mtlTargetInfo{
				tex:         rootTarget,
				stencilTex:  rootStencil,
				w:           r.width,
				h:           r.height,
				needStencil: rootNeedStencil,
			}
			st := metalBatchState{encHasStencil: rootNeedStencil, boundDSS: r.dev.dssDisabled}
			if rootLoad == mtlLoadActionLoad {
				if err := r.clearDirtyRects(enc, r.width, r.height, &st); err != nil {
					return err
				}
			}
			for i := range ops {
				op := &ops[i]
				if op.Kind == scene.OpDrawBatches {
					batches := plan.Batches[op.BatchStart : op.BatchStart+op.BatchCount]
					var err error
					enc, err = r.encodeBatches(cmd, enc, t, &st, batches, plan, res, scale, frame, stats)
					if err != nil {
						return err
					}
				} else {
					var err error
					enc, err = r.encodeCompositePass(cmd, enc, t, &st, op, plan, frame, stats)
					if err != nil {
						return err
					}
				}
			}
			if enc != 0 {
				r.cs.msg0(enc, selEndEncoding)
				r.curEnc = 0
			}
			continue
		}

		if pn.BoundsPx.Empty() {
			continue
		}
		pw, ph := pn.BoundsPx.Dx(), pn.BoundsPx.Dy()
		rtIdx := r.acquirePassRT(pw, ph, frame)
		r.passRTIdx[passIdx] = rtIdx
		rt := &r.passRTs[rtIdx]

		needSt := passNeedsStencil(plan, ops)
		var passStencil id
		if needSt {
			passStencil = r.ensurePassRTStencil(rtIdx)
		}

		r.passDirtyBuf[0] = pn.BoundsPx
		r.dirtyRects = r.passDirtyBuf[:1]

		enc := r.beginRenderPass(cmd, rt.tex, pw, ph, mtlLoadActionClear, passStencil)
		if enc == 0 {
			return fmt.Errorf("metal: failed to begin transient pass encoder")
		}
		r.curEnc = enc
		t := mtlTargetInfo{
			tex:         rt.tex,
			stencilTex:  passStencil,
			w:           pw,
			h:           ph,
			origX:       pn.BoundsPx.Min.X,
			origY:       pn.BoundsPx.Min.Y,
			needStencil: needSt,
		}
		st := metalBatchState{encHasStencil: needSt, boundDSS: r.dev.dssDisabled}

		for i := range ops {
			op := &ops[i]
			if op.Kind == scene.OpDrawBatches {
				batches := plan.Batches[op.BatchStart : op.BatchStart+op.BatchCount]
				var err error
				enc, err = r.encodeBatches(cmd, enc, t, &st, batches, plan, res, scale, frame, stats)
				if err != nil {
					return err
				}
			} else {
				var err error
				enc, err = r.encodeCompositePass(cmd, enc, t, &st, op, plan, frame, stats)
				if err != nil {
					return err
				}
			}
		}
		if enc != 0 {
			r.cs.msg0(enc, selEndEncoding)
			r.curEnc = 0
		}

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
			texelX: 0.5 / float32(curW),
			texelY: 0.5 / float32(curH),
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
			texelX: 0.5 / float32(sRT.w),
			texelY: 0.5 / float32(sRT.h),
		}
		r.runFullscreenFilter(cmd, dRT.tex, dRT.w, dRT.h, image.Rect(0, 0, dRT.w, dRT.h), upPSO, sRT.tex)
	}
	dstIdx := r.acquirePassRT(w, h, frame)
	dstTex := r.passRTs[dstIdx].tex
	mip0 := r.passRTs[mipIdxs[0]]
	r.bu = blurUniforms{
		texelX: 0.5 / float32(mip0.w),
		texelY: 0.5 / float32(mip0.h),
	}
	r.runFullscreenFilter(cmd, dstTex, w, h, image.Rect(0, 0, w, h), upPSO, mip0.tex)

	for lvl := 0; lvl < levels; lvl++ {
		r.passRTs[mipIdxs[lvl]].inUse = false
	}
	r.passRTs[srcRTIdx].inUse = false
	return dstIdx, nil
}

func (r *Renderer) encodeCompositePass(
	cmd, enc id,
	t mtlTargetInfo,
	st *metalBatchState,
	op *scene.PassOp,
	plan *scene.FramePlan,
	frame uint64,
	stats *gpu.FrameStats,
) (id, error) {
	if op.BoundsPx.Empty() || int(op.PassIndex) >= len(r.passRTIdx) {
		return enc, nil
	}
	srcIdx := r.passRTIdx[op.PassIndex]
	if srcIdx < 0 {
		return enc, nil
	}
	srcTex := r.passRTs[srcIdx].tex
	targetRect := image.Rect(t.origX, t.origY, t.origX+t.w, t.origY+t.h)
	localOp := op.BoundsPx.Sub(image.Pt(t.origX, t.origY)).Intersect(image.Rect(0, 0, t.w, t.h))
	if localOp.Empty() {
		return enc, nil
	}

	var hasAnyOverlap bool
	for _, dr := range r.dirtyRects {
		if !op.BoundsPx.Intersect(targetRect).Intersect(dr).Empty() {
			hasAnyOverlap = true
			break
		}
	}
	if !hasAnyOverlap {
		return enc, nil
	}

	var maskTex id
	var maskFlags uint32
	var maskRectPx [4]float32
	if op.MaskMode != scene.MaskNone && op.MaskPass != scene.PassNone && int(op.MaskPass) < len(r.passRTIdx) {
		if mIdx := r.passRTIdx[op.MaskPass]; mIdx >= 0 {
			mNode := &plan.Passes[op.MaskPass]
			if !mNode.BoundsPx.Empty() {
				maskTex = r.passRTs[mIdx].tex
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
	if maskTex == 0 {
		maskTex = r.store.whiteTex
	}

	var dstSnapIdx = -1
	var dstSnapTex id
	psoKindUse := psoPassComposite
	if op.Blend != scene.BlendNormal {
		psoKindUse = psoPassBlend
		if enc != 0 {
			r.cs.msg0(enc, selEndEncoding)
			enc = 0
			r.curEnc = 0
		}
		copyPSO, err := r.pipeline(psoCopyROI, false)
		if err != nil {
			return 0, err
		}
		dstSnapIdx = r.acquirePassRT(localOp.Dx(), localOp.Dy(), frame)
		dstSnapTex = r.passRTs[dstSnapIdx].tex
		r.bu = blurUniforms{
			texelX: float32(localOp.Min.X),
			texelY: float32(localOp.Min.Y),
		}
		r.runFullscreenFilter(cmd, dstSnapTex, localOp.Dx(), localOp.Dy(), image.Rect(0, 0, localOp.Dx(), localOp.Dy()), copyPSO, t.tex)

		enc = r.beginRenderPass(cmd, t.tex, t.w, t.h, mtlLoadActionLoad, t.stencilTex)
		if enc == 0 {
			return 0, fmt.Errorf("metal: failed to reopen pass encoder after blend snapshot")
		}
		r.curEnc = enc
		st.buffersBound = false
		st.boundPSO = 0
		st.boundTex = 0
		st.boundClipTex = 0
		st.boundHasClipMask = 0
		st.boundDSS = r.dev.dssDisabled
		st.stencilRef = 0
		st.hasStencilLayer = false
		st.hasScissor = false
	}

	pso, err := r.pipeline(psoKindUse, st.encHasStencil)
	if err != nil {
		return enc, err
	}
	if st.encHasStencil && st.boundDSS != r.dev.dssDisabled {
		r.cs.msg1(enc, selSetDepthStencilState, uintptr(r.dev.dssDisabled))
		st.boundDSS = r.dev.dssDisabled
	}
	if pso != st.boundPSO {
		r.cs.msg1(enc, selSetRenderPipelineState, uintptr(pso))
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
	r.cs.msg2(enc, selSetFragmentTextureAtIndex, uintptr(srcTex), 0)
	r.cs.msg2(enc, selSetFragmentTextureAtIndex, uintptr(maskTex), 1)
	if dstSnapTex != 0 {
		r.cs.msg2(enc, selSetFragmentTextureAtIndex, uintptr(dstSnapTex), 2)
	}
	r.cs.msg2(enc, selSetFragmentSamplerStateAtIndex, uintptr(r.dev.samplerLinear), 0)
	r.cs.msg3(enc, selSetFragmentBytesLengthAtIndex, uintptr(unsafe.Pointer(&r.bu)), unsafe.Sizeof(r.bu), 0)
	// Fragment buffer(0) and textures(0)/(1) were clobbered by pass composite; force full re-bind for subsequent batches.
	st.buffersBound = false
	st.boundTex = 0
	st.boundClipTex = 0

	for _, dr := range r.dirtyRects {
		area := op.BoundsPx.Intersect(targetRect).Intersect(dr).Sub(image.Pt(t.origX, t.origY))
		if area.Empty() {
			continue
		}
		scRect := mtlScissorRect{
			X:      uint64(area.Min.X),
			Y:      uint64(area.Min.Y),
			Width:  uint64(area.Dx()),
			Height: uint64(area.Dy()),
		}
		if !st.hasScissor || scRect != st.lastScissor {
			r.cs.setScissor(enc, scRect)
			st.lastScissor = scRect
			st.hasScissor = true
		}
		r.cs.msg3(enc, selDrawPrimitivesVertexStartCount, uintptr(mtlPrimitiveTypeTriangle), 0, 3)
		stats.Draws++
		stats.Instances++
	}
	return enc, nil
}
