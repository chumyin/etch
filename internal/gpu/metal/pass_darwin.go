//go:build darwin

package metal

import (
	"fmt"
	"image"
	"math"
	"unsafe"

	"github.com/ekesti/etch/gfx/geom"
	"github.com/ekesti/etch/gfx/gpu"
	"github.com/ekesti/etch/gfx/scene"
)

type mtlPassRT struct {
	tex             id
	stencilTex      id
	depthStencilTex id
	mipViews        [gpu.MaxProgressiveLevels + 1]id
	mipLevels       int
	w, h            int
	inUse           bool
	volatile        bool
	lastUsedFrame   uint64
}

type mtlTargetInfo struct {
	tex          id
	stencilTex   id
	depthTex     id
	w, h         int
	origX        int
	origY        int
	passOrigFX   float32
	passOrigFY   float32
	useFloatOrig bool
	skipClip     bool
	needStencil  bool
	needDepth    bool
	depthStep    float32
	orders       []uint32
	batchBounds  []geom.RectF
	slabs        *umaSlabRing
}

func (r *Renderer) acquireExportRT(exportID uint16, w, h int, frame uint64) *mtlPassRT {
	if w < 1 {
		w = 1
	}
	if h < 1 {
		h = 1
	}
	if r.exportRTs == nil {
		r.exportRTs = make(map[uint16]*mtlPassRT, 4)
	}
	rt := r.exportRTs[exportID]
	if rt != nil && rt.tex != 0 && rt.w == w && rt.h == h {
		if rt.volatile {
			rt.volatile = false
			prev := msg1(rt.tex, selSetPurgeableState, uintptr(mtlPurgeableStateNonVolatile))
			if uint64(prev) == mtlPurgeableStateEmpty {
				r.destroyPassRTEntry(rt)
			}
		}
		if rt.tex != 0 {
			rt.lastUsedFrame = frame
			return rt
		}
	}
	if rt != nil {
		r.destroyPassRTEntry(rt)
	} else {
		rt = &mtlPassRT{}
		r.exportRTs[exportID] = rt
	}
	rt.tex = createPrivateTexture2D(
		r.dev.mtlDev,
		r.pixelFmt,
		w, h,
		mtlTextureUsageRenderTarget|mtlTextureUsageShaderRead,
	)
	rt.w = w
	rt.h = h
	rt.mipLevels = 1
	rt.inUse = true
	rt.lastUsedFrame = frame
	return rt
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
			prev := msg1(rt.tex, selSetPurgeableState, uintptr(mtlPurgeableStateNonVolatile))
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
		p := poolPush()
		desc := msg4(id(clsMTLTextureDescriptor), selTexture2DDescriptorWithPixelFormat,
			uintptr(r.pixelFmt), uintptr(w), uintptr(h), 0)
		msg1(desc, selSetStorageMode, uintptr(mtlStorageModePrivate))
		msg1(desc, selSetUsage, uintptr(mtlTextureUsageRenderTarget|mtlTextureUsageShaderRead))
		msg1(desc, selSetMipmapLevelCount, uintptr(mipLevels))
		tex = msg1(r.dev.mtlDev, selNewTextureWithDescriptor, uintptr(desc))
		for k := 0; k < mipLevels; k++ {
			mipViews[k] = msgNewTextureView(tex, r.pixelFmt, uint64(k), 0)
		}
		poolPop(p)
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

func (r *Renderer) ensurePassRTDepthStencil(idx int) id {
	rt := &r.passRTs[idx]
	if rt.depthStencilTex == 0 && rt.w > 0 && rt.h > 0 {
		rt.depthStencilTex = createMemorylessTexture2D(r.dev.mtlDev, mtlPixelFormatDepth32FloatStencil8, rt.w, rt.h)
	}
	return rt.depthStencilTex
}

func (r *Renderer) destroyPassRTEntry(rt *mtlPassRT) {
	for k := 0; k < rt.mipLevels && k < len(rt.mipViews); k++ {
		if rt.mipViews[k] != 0 {
			if r.blurColorTex == rt.mipViews[k] {
				if r.blurColorAtt != 0 {
					msg1(r.blurColorAtt, selSetTexture, 0)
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
				msg1(r.mainColorAtt, selSetTexture, 0)
			}
			r.mainColorTex = 0
		}
		if r.blurColorTex == rt.tex {
			if r.blurColorAtt != 0 {
				msg1(r.blurColorAtt, selSetTexture, 0)
			}
			r.blurColorTex = 0
		}
		releaseObj(rt.tex)
		rt.tex = 0
	}
	if rt.stencilTex != 0 {
		if r.mainStencilTex == rt.stencilTex {
			if r.mainStencilAtt != 0 {
				msg1(r.mainStencilAtt, selSetTexture, 0)
			}
			r.mainStencilTex = 0
		}
		releaseObj(rt.stencilTex)
		rt.stencilTex = 0
	}
	if rt.depthStencilTex != 0 {
		if r.mainDepthTex == rt.depthStencilTex {
			if r.mainDepthAtt != 0 {
				msg1(r.mainDepthAtt, selSetTexture, 0)
			}
			r.mainDepthTex = 0
		}
		if r.mainStencilTex == rt.depthStencilTex {
			if r.mainStencilAtt != 0 {
				msg1(r.mainStencilAtt, selSetTexture, 0)
			}
			r.mainStencilTex = 0
		}
		releaseObj(rt.depthStencilTex)
		rt.depthStencilTex = 0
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
	for idKey, rt := range r.exportRTs {
		if rt != nil {
			r.destroyPassRTEntry(rt)
		}
		delete(r.exportRTs, idKey)
	}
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
			msg1(rt.tex, selSetPurgeableState, uintptr(mtlPurgeableStateVolatile))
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

func (r *Renderer) encodePassOps(
	cmd, enc id,
	t mtlTargetInfo,
	st *metalBatchState,
	ops []scene.PassOp,
	plan *scene.FramePlan,
	res gpu.Resources,
	scale float32,
	frame uint64,
	stats *gpu.FrameStats,
) (id, error) {
	useEarlyZ := plan.Flags&scene.PlanHasOpaqueEarlyZ != 0
	for i := range ops {
		op := &ops[i]
		var err error
		if op.Kind == scene.OpDrawBatches {
			batches := plan.Batches[op.BatchStart : op.BatchStart+op.BatchCount]
			t.orders = nil
			t.batchBounds = nil
			if int(op.BatchStart+op.BatchCount) <= len(plan.BatchBounds) {
				t.batchBounds = plan.BatchBounds[op.BatchStart : op.BatchStart+op.BatchCount]
			}
			if useEarlyZ && op.EarlyZCount > 0 {
				batches = plan.EarlyZBatches[op.EarlyZStart : op.EarlyZStart+op.EarlyZCount]
				t.orders = plan.EarlyZOrders[op.EarlyZStart : op.EarlyZStart+op.EarlyZCount]
				t.batchBounds = nil
				if int(op.EarlyZStart+op.EarlyZCount) <= len(plan.EarlyZBatchBounds) {
					t.batchBounds = plan.EarlyZBatchBounds[op.EarlyZStart : op.EarlyZStart+op.EarlyZCount]
				}
			}
			enc, err = r.encodeBatches(cmd, enc, t, st, batches, plan, res, scale, frame, stats)
		} else {
			enc, err = r.encodeCompositePass(cmd, enc, t, st, op, plan, res, frame, stats)
		}
		if err != nil {
			return 0, err
		}
	}
	return enc, nil
}

func (r *Renderer) encodePassGraph(
	cmd id,
	rootTarget id,
	rootLoad uint64,
	rootNeedStencil, rootNeedDepth bool,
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
	if cap(r.passExportIDs) < numPasses {
		r.passExportIDs = make([]uint16, numPasses)
	} else {
		r.passExportIDs = r.passExportIDs[:numPasses]
	}
	for i := range r.passRTIdx {
		r.passRTIdx[i] = -1
		r.passExportIDs[i] = 0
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
			useDepth := rootNeedDepth && pn.EarlyZTotalPrims > 0
			var rootDepth, rootStencil id
			if useDepth {
				rootDepth = r.depthStencilTex
				if rootNeedStencil {
					rootStencil = r.depthStencilTex
				}
			} else if rootNeedStencil {
				rootStencil = r.stencilTex
			}
			enc := r.beginRenderPass(cmd, rootTarget, r.width, r.height, rootLoad, rootStencil, rootDepth)
			if enc == 0 {
				return fmt.Errorf("metal: failed to begin root render pass")
			}
			r.curEnc = enc
			t := mtlTargetInfo{
				tex:         rootTarget,
				stencilTex:  rootStencil,
				depthTex:    rootDepth,
				w:           r.width,
				h:           r.height,
				needStencil: rootNeedStencil,
				needDepth:   useDepth,
			}
			if useDepth {
				t.depthStep = 0.5 / float32(pn.EarlyZTotalPrims+2)
			}
			st := metalBatchState{encHasStencil: rootNeedStencil, encHasDepth: useDepth, boundDSS: r.dev.dssDisabled}
			if rootLoad == mtlLoadActionLoad {
				if err := r.clearDirtyRects(enc, r.width, r.height, &st); err != nil {
					return err
				}
			}
			var err error
			enc, err = r.encodePassOps(cmd, enc, t, &st, ops, plan, res, scale, frame, stats)
			if err != nil {
				return err
			}
			if enc != 0 {
				msg0(enc, selEndEncoding)
				r.curEnc = 0
			}
			continue
		}

		if pn.BoundsPx.Empty() {
			continue
		}
		pw, ph := pn.BoundsPx.Dx(), pn.BoundsPx.Dy()
		var rt *mtlPassRT
		var rtIdx int = -1
		if pn.Kind == scene.PassExport && pn.ExportID != 0 {
			r.passExportIDs[passIdx] = pn.ExportID
			rt = r.acquireExportRT(pn.ExportID, pw, ph, frame)
		} else {
			rtIdx = r.acquirePassRT(pw, ph, frame)
			r.passRTIdx[passIdx] = rtIdx
			rt = &r.passRTs[rtIdx]
		}

		needSt := passNeedsStencil(plan, ops)
		needPassDepth := plan.Flags&scene.PlanHasOpaqueEarlyZ != 0 && pn.EarlyZTotalPrims > 0
		var passDepth, passStencil id
		if rtIdx >= 0 {
			if needPassDepth {
				passDepth = r.ensurePassRTDepthStencil(rtIdx)
				if needSt {
					passStencil = passDepth
				}
			} else if needSt {
				passStencil = r.ensurePassRTStencil(rtIdx)
			}
		} else if needPassDepth {
			if rt.depthStencilTex == 0 && rt.w > 0 && rt.h > 0 {
				rt.depthStencilTex = createMemorylessTexture2D(r.dev.mtlDev, mtlPixelFormatDepth32FloatStencil8, rt.w, rt.h)
			}
			passDepth = rt.depthStencilTex
			if needSt {
				passStencil = passDepth
			}
		} else if needSt {
			if rt.stencilTex == 0 && rt.w > 0 && rt.h > 0 {
				rt.stencilTex = createMemorylessTexture2D(r.dev.mtlDev, mtlPixelFormatStencil8, rt.w, rt.h)
			}
			passStencil = rt.stencilTex
		}

		r.passDirtyBuf[0] = pn.BoundsPx
		r.dirtyRects = r.passDirtyBuf[:1]

		enc := r.beginRenderPass(cmd, rt.tex, pw, ph, mtlLoadActionClear, passStencil, passDepth)
		if enc == 0 {
			return fmt.Errorf("metal: failed to begin transient pass encoder")
		}
		r.curEnc = enc
		t := mtlTargetInfo{
			tex:         rt.tex,
			stencilTex:  passStencil,
			depthTex:    passDepth,
			w:           pw,
			h:           ph,
			origX:       pn.BoundsPx.Min.X,
			origY:       pn.BoundsPx.Min.Y,
			needStencil: needSt,
			needDepth:   needPassDepth,
		}
		if needPassDepth {
			t.depthStep = 0.5 / float32(pn.EarlyZTotalPrims+2)
		}
		st := metalBatchState{encHasStencil: needSt, encHasDepth: needPassDepth, boundDSS: r.dev.dssDisabled}

		var err error
		enc, err = r.encodePassOps(cmd, enc, t, &st, ops, plan, res, scale, frame, stats)
		if err != nil {
			return err
		}
		if enc != 0 {
			msg0(enc, selEndEncoding)
			r.curEnc = 0
		}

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
	enc id,
	t mtlTargetInfo,
	st *metalBatchState,
	op *scene.PassOp,
	res gpu.Resources,
	srcTex id,
	stats *gpu.FrameStats,
) (id, error) {
	if res.Materials == nil || op.EffectMaterial == 0 || srcTex == 0 {
		return enc, nil
	}
	matEntry, ok := res.Materials.Get(op.EffectMaterial)
	if !ok {
		return enc, nil
	}
	cpso, err := r.dev.customPassPipeline(matEntry, r.pixelFmt, st.encHasStencil, st.encHasDepth)
	if err != nil || cpso == 0 {
		return enc, err
	}
	targetRect := image.Rect(t.origX, t.origY, t.origX+t.w, t.origY+t.h)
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

	if (st.encHasStencil || st.encHasDepth) && st.boundDSS != r.dev.dssDisabled {
		msg1(enc, selSetDepthStencilState, uintptr(r.dev.dssDisabled))
		st.boundDSS = r.dev.dssDisabled
	}
	if cpso != st.boundPSO {
		msg1(enc, selSetRenderPipelineState, uintptr(cpso))
		st.boundPSO = cpso
	}

	rgba := op.EffectTint
	if rgba == 0 {
		rgba = scene.PackRGBA8(255, 255, 255, 255)
	}
	tint := gpu.UnpackRGBA8(rgba)
	tintColor := [4]float32{
		tint[0] * op.Opacity,
		tint[1] * op.Opacity,
		tint[2] * op.Opacity,
		tint[3] * op.Opacity,
	}
	var pflags uint32
	if op.EffectFilterNearest {
		pflags = uint32(scene.PrimFlagFilterNearest)
	}
	var cpu = customPassUniforms{
		rectPx: [4]float32{
			float32(op.BoundsPx.Min.X - t.origX),
			float32(op.BoundsPx.Min.Y - t.origY),
			float32(op.BoundsPx.Dx()),
			float32(op.BoundsPx.Dy()),
		},
		vpPx:  [4]float32{float32(t.w), float32(t.h), math.Float32frombits(pflags), 0},
		color: tintColor,
		u0:    op.EffectU0,
		u1:    op.EffectU1,
		u2:    op.EffectU2,
	}

	zero := r.store.ensureZeroTex()
	var tex1, tex2, tex3 = zero, zero, zero
	for k := range 3 {
		if op.EffectTex[k] != 0 {
			if ext, ok := r.store.extTexture(op.EffectTex[k]); ok && ext.tex != 0 {
				switch k {
				case 0:
					tex1 = ext.tex
				case 1:
					tex2 = ext.tex
				case 2:
					tex3 = ext.tex
				}
			}
		}
	}

	msg2(enc, selSetFragmentTextureAtIndex, uintptr(srcTex), 0)
	msg2(enc, selSetFragmentTextureAtIndex, uintptr(tex1), 2)
	msg2(enc, selSetFragmentTextureAtIndex, uintptr(tex2), 3)
	msg2(enc, selSetFragmentTextureAtIndex, uintptr(tex3), 4)
	msg2(enc, selSetFragmentSamplerStateAtIndex, uintptr(r.dev.samplerLinear), 0)
	msg2(enc, selSetFragmentSamplerStateAtIndex, uintptr(r.dev.samplerNearest), 1)
	msg3(enc, selSetVertexBytesLengthAtIndex, uintptr(unsafe.Pointer(&cpu)), unsafe.Sizeof(cpu), 0)

	st.buffersBound = false
	st.boundTex = srcTex
	st.boundTex2 = tex1
	st.boundClipTex = 0

	for _, dr := range r.dirtyRects {
		area := op.BoundsPx.Intersect(targetRect).Intersect(dr).Sub(image.Pt(t.origX, t.origY))
		if area.Empty() {
			continue
		}
		st.setScissorRect(enc, area)
		msg3(enc, selDrawPrimitivesVertexStartCount, uintptr(mtlPrimitiveTypeTriangleStrip), 0, 4)
		stats.Draws++
		stats.Instances++
		stats.CustomDraws++
	}
	return enc, nil
}

func (r *Renderer) encodeCompositePass(
	cmd, enc id,
	t mtlTargetInfo,
	st *metalBatchState,
	op *scene.PassOp,
	plan *scene.FramePlan,
	res gpu.Resources,
	frame uint64,
	stats *gpu.FrameStats,
) (id, error) {
	if op.BoundsPx.Empty() || int(op.PassIndex) >= len(r.passRTIdx) {
		return enc, nil
	}
	var srcTex id
	if expID := r.passExportIDs[op.PassIndex]; expID != 0 {
		if ert := r.exportRTs[expID]; ert != nil {
			srcTex = ert.tex
		}
	} else if srcIdx := r.passRTIdx[op.PassIndex]; srcIdx >= 0 {
		srcTex = r.passRTs[srcIdx].tex
	}
	if srcTex == 0 {
		return enc, nil
	}
	if op.EffectMaterial != 0 {
		return r.encodeCompositeCustomPass(enc, t, st, op, res, srcTex, stats)
	}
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
		if r.dev.supportsFramebufferFetch {
			psoKindUse = psoPassBlendFBFetch
		} else {
			psoKindUse = psoPassBlend
			if enc != 0 {
				msg0(enc, selEndEncoding)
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

			enc = r.beginRenderPass(cmd, t.tex, t.w, t.h, mtlLoadActionLoad, t.stencilTex, t.depthTex)
			if enc == 0 {
				return 0, fmt.Errorf("metal: failed to reopen pass encoder after blend snapshot")
			}
			r.curEnc = enc
			st.reset(st.encHasStencil, st.encHasDepth, r.dev.dssDisabled)
		}
	}

	pso, err := r.pipelineDepth(psoKindUse, st.encHasStencil, st.encHasDepth)
	if err != nil {
		return enc, err
	}
	if (st.encHasStencil || st.encHasDepth) && st.boundDSS != r.dev.dssDisabled {
		msg1(enc, selSetDepthStencilState, uintptr(r.dev.dssDisabled))
		st.boundDSS = r.dev.dssDisabled
	}
	if pso != st.boundPSO {
		msg1(enc, selSetRenderPipelineState, uintptr(pso))
		st.boundPSO = pso
	}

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
	msg2(enc, selSetFragmentTextureAtIndex, uintptr(srcTex), 0)
	msg2(enc, selSetFragmentTextureAtIndex, uintptr(maskTex), 1)
	if dstSnapTex != 0 {
		msg2(enc, selSetFragmentTextureAtIndex, uintptr(dstSnapTex), 2)
	}
	msg2(enc, selSetFragmentSamplerStateAtIndex, uintptr(r.dev.samplerLinear), 0)
	msg3(enc, selSetFragmentBytesLengthAtIndex, uintptr(unsafe.Pointer(&r.bu)), unsafe.Sizeof(r.bu), 0)
	// Fragment buffer(0) and textures(0)/(1) were clobbered by pass composite; force full re-bind for subsequent batches.
	st.buffersBound = false
	st.boundTex = 0
	st.boundClipTex = 0

	for _, dr := range r.dirtyRects {
		area := op.BoundsPx.Intersect(targetRect).Intersect(dr).Sub(image.Pt(t.origX, t.origY))
		if area.Empty() {
			continue
		}
		st.setScissorRect(enc, area)
		msg3(enc, selDrawPrimitivesVertexStartCount, uintptr(mtlPrimitiveTypeTriangle), 0, 3)
		stats.Draws++
		stats.Instances++
	}
	if dstSnapIdx >= 0 {
		r.passRTs[dstSnapIdx].inUse = false
	}
	return enc, nil
}
