//go:build windows

package d3d11

import (
	"image"
	"unsafe"

	"github.com/ekesti/etch/gfx/gpu"
	"github.com/ekesti/etch/gfx/scene"
)

type renderStateCache struct {
	boundInputLayout uintptr
	boundVS          uintptr
	boundPS          uintptr
	boundBlend       uintptr
	boundDSS         uintptr
	boundSRV         uintptr
	boundUVSRV       uintptr
	boundClipSRV     uintptr
	hasScissor       bool
	lastScissor      D3D11_RECT

	boundImageIsA8   uint32
	boundHasClipMask uint32
	boundViewportW   float32
	boundViewportH   float32
	boundPassOriginX float32
	boundPassOriginY float32

	whiteSRV    uintptr
	hasA8Clips  bool
	needStencil bool
	slabs       *slabStore
}

func (r *Renderer) activeSlabs(st *renderStateCache) *slabStore {
	if st != nil && st.slabs != nil {
		return st.slabs
	}
	return &r.slabs
}

func (st *renderStateCache) setInputLayout(ctx, il uintptr) {
	if il != st.boundInputLayout {
		comCall1(ctx, vtblID3D11DeviceContextIASetInputLayout, il)
		st.boundInputLayout = il
	}
}

func (st *renderStateCache) setVS(ctx, vs uintptr) {
	if vs != st.boundVS {
		comCall3(ctx, vtblID3D11DeviceContextVSSetShader, vs, 0, 0)
		st.boundVS = vs
	}
}

func (st *renderStateCache) setPS(ctx, ps uintptr) {
	if ps != st.boundPS {
		comCall3(ctx, vtblID3D11DeviceContextPSSetShader, ps, 0, 0)
		st.boundPS = ps
	}
}

func (st *renderStateCache) setBlend(ctx, blend uintptr) {
	if blend != st.boundBlend {
		comCall3(ctx, vtblID3D11DeviceContextOMSetBlendState, blend, 0, 0xFFFFFFFF)
		st.boundBlend = blend
	}
}

func (st *renderStateCache) setDSSIfChanged(ctx, dss uintptr) {
	if dss != st.boundDSS {
		comCall2(ctx, vtblID3D11DeviceContextOMSetDepthStencilState, dss, 0)
		st.boundDSS = dss
	}
}

func (st *renderStateCache) setScissor(r *Renderer, area image.Rectangle) {
	sc := rectToD3D11(area)
	if !st.hasScissor || st.lastScissor != sc {
		r.scissorScratch = sc
		comCall2(r.dev.d3dCtx, vtblID3D11DeviceContextRSSetScissorRects, 1, uintptr(unsafe.Pointer(&r.scissorScratch)))
		st.lastScissor = sc
		st.hasScissor = true
	}
}

func (r *Renderer) unbindPassSRVs(st *renderStateCache) {
	ctx := r.dev.d3dCtx
	r.nullSRV = 0
	comCall3(ctx, vtblID3D11DeviceContextPSSetShaderResources, 5, 1, uintptr(unsafe.Pointer(&r.nullSRV)))
	comCall3(ctx, vtblID3D11DeviceContextPSSetShaderResources, 9, 1, uintptr(unsafe.Pointer(&r.nullSRV)))
	comCall3(ctx, vtblID3D11DeviceContextPSSetShaderResources, 10, 1, uintptr(unsafe.Pointer(&r.nullSRV)))
	comCall3(ctx, vtblID3D11DeviceContextPSSetShaderResources, 15, 3, uintptr(unsafe.Pointer(&r.customNullSRVs[0])))
	st.boundSRV = 0
	st.boundUVSRV = 0
}

func (r *Renderer) updateFrameCBIfNeeded(st *renderStateCache, vpW, vpH, orgX, orgY float32, imgA8, hasClipMask uint32) error {
	if st.boundViewportW == vpW &&
		st.boundViewportH == vpH &&
		st.boundPassOriginX == orgX &&
		st.boundPassOriginY == orgY &&
		st.boundImageIsA8 == imgA8 &&
		st.boundHasClipMask == hasClipMask {
		return nil
	}
	r.fu.ViewportW = vpW
	r.fu.ViewportH = vpH
	r.fu.PassOriginX = orgX
	r.fu.PassOriginY = orgY
	r.fu.ImageIsA8 = imgA8
	r.fu.Flags = hasClipMask
	if err := r.activeSlabs(st).frameCB.update(r.dev, unsafe.Pointer(&r.fu), uint32(unsafe.Sizeof(r.fu))); err != nil {
		return err
	}
	st.boundViewportW = vpW
	st.boundViewportH = vpH
	st.boundPassOriginX = orgX
	st.boundPassOriginY = orgY
	st.boundImageIsA8 = imgA8
	st.boundHasClipMask = hasClipMask
	return nil
}

func (r *Renderer) bindTargetView(tv *d3dTargetView, useStencil bool, st *renderStateCache) error {
	ctx := r.dev.d3dCtx
	r.unbindPassSRVs(st)

	dsv := uintptr(0)
	if useStencil {
		dsv = tv.dsv
	}
	r.rtvScratch = tv.rtv
	comCall3(ctx, vtblID3D11DeviceContextOMSetRenderTargets, 1, uintptr(unsafe.Pointer(&r.rtvScratch)), dsv)
	r.vpScratch = D3D11_VIEWPORT{
		Width:    float32(tv.w),
		Height:   float32(tv.h),
		MaxDepth: 1,
	}
	comCall2(ctx, vtblID3D11DeviceContextRSSetViewports, 1, uintptr(unsafe.Pointer(&r.vpScratch)))
	comCall1(ctx, vtblID3D11DeviceContextRSSetState, r.dev.rsScissor)
	st.hasScissor = false
	return r.updateFrameCBIfNeeded(st, float32(tv.w), float32(tv.h), float32(tv.originX), float32(tv.originY), st.boundImageIsA8, st.boundHasClipMask)
}

func (r *Renderer) renderFrameScene(
	plan *scene.FramePlan,
	res gpu.Resources,
	scale float32,
	fullRect image.Rectangle,
	frame uint64,
	stats *gpu.FrameStats,
) error {
	needStencil := plan.Flags&scene.PlanHasStencil != 0
	if needStencil && (len(plan.Passes) == 0 || plan.Passes[len(plan.Passes)-1].Kind == scene.PassRoot) {
		r.ensureStencil()
	}

	r.fu = FrameUniforms{
		ViewportW:    float32(r.width),
		ViewportH:    float32(r.height),
		Scale:        scale,
		ParamCount:   uint32(len(plan.Params)),
		ClipCount:    uint32(len(plan.Clips)),
		BrushCount:   uint32(len(plan.Brushes)),
		StopCount:    uint32(len(plan.GradientStops)),
		Xform3DCount: uint32(len(plan.Transforms3D)),
	}
	if err := r.slabs.frameCB.update(r.dev, unsafe.Pointer(&r.fu), uint32(unsafe.Sizeof(r.fu))); err != nil {
		return err
	}

	r.bindFrameState(&r.slabs)

	ctx := r.dev.d3dCtx
	var st renderStateCache
	st.boundInputLayout = r.dev.primIdxLayout
	st.boundViewportW = float32(r.width)
	st.boundViewportH = float32(r.height)
	st.hasA8Clips = res.ShapeAtlas != nil && plan.Flags&scene.PlanHasClipMask != 0
	st.needStencil = needStencil
	if wsrv := r.store.ensureWhiteSRV(); wsrv != 0 {
		r.srvScratch = wsrv
		comCall3(ctx, vtblID3D11DeviceContextPSSetShaderResources, 6, 1, uintptr(unsafe.Pointer(&r.srvScratch)))
		st.boundClipSRV = wsrv
		st.whiteSRV = wsrv
	}

	if len(plan.Passes) == 0 || plan.Flags&scene.PlanHasPasses == 0 {
		rootTV := r.rootTargetView()
		if err := r.bindTargetView(&rootTV, needStencil && rootTV.dsv != 0, &st); err != nil {
			return err
		}
		if r.fullDamage {
			comCall2(ctx, vtblID3D11DeviceContextClearRenderTargetView, r.targetRTV, uintptr(unsafe.Pointer(&r.clearZero[0])))
		} else {
			r.clearDirtyRects(&st)
		}
		if err := r.encodeBatches(plan, res, scale, fullRect, &rootTV, plan.Batches, &st, stats); err != nil {
			return err
		}
		if rootTV.stencilCleared && rootTV.dsv != 0 && r.dev.d3dCtx1 != 0 {
			comCall1(r.dev.d3dCtx1, vtblID3D11DeviceContext1DiscardView, rootTV.dsv)
		}
		return nil
	}

	return r.renderPassGraph(plan, res, scale, fullRect, frame, &st, stats)
}

func (r *Renderer) renderPassGraph(
	plan *scene.FramePlan,
	res gpu.Resources,
	scale float32,
	fullRect image.Rectangle,
	frame uint64,
	st *renderStateCache,
	stats *gpu.FrameStats,
) error {
	ctx := r.dev.d3dCtx
	nPasses := len(plan.Passes)
	if cap(r.passRTs) < nPasses {
		r.passRTs = make([]*d3dPassRT, nPasses)
	} else {
		r.passRTs = r.passRTs[:nPasses]
		clear(r.passRTs)
	}
	if cap(r.passRefs) < nPasses {
		r.passRefs = make([]int, nPasses)
	} else {
		r.passRefs = r.passRefs[:nPasses]
		clear(r.passRefs)
	}
	for i := range plan.Passes {
		for _, op := range plan.Passes[i].Ops(plan) {
			if op.Kind == scene.OpCompositePass {
				if int(op.PassIndex) < nPasses {
					r.passRefs[op.PassIndex]++
				}
				if op.MaskPass != scene.PassNone && int(op.MaskPass) < nPasses {
					r.passRefs[op.MaskPass]++
				}
			}
		}
	}
	defer func() {
		for i := range r.passRTs {
			if r.passRTs[i] != nil {
				r.passRTs[i].inUse = false
				r.passRTs[i] = nil
			}
		}
		r.releaseCustomBackdropPoolMarks()
	}()

	for pi := 0; pi < nPasses; pi++ {
		pnode := &plan.Passes[pi]
		if pnode.Kind == scene.PassRoot {
			rootTV := r.rootTargetView()
			if err := r.bindTargetView(&rootTV, st.needStencil && rootTV.dsv != 0, st); err != nil {
				return err
			}
			if r.fullDamage {
				comCall2(ctx, vtblID3D11DeviceContextClearRenderTargetView, r.targetRTV, uintptr(unsafe.Pointer(&r.clearZero[0])))
			} else {
				r.clearDirtyRects(st)
			}
			if err := r.executePassOps(plan, res, pnode, scale, fullRect, &rootTV, st, stats); err != nil {
				return err
			}
			if rootTV.stencilCleared && rootTV.dsv != 0 && r.dev.d3dCtx1 != 0 {
				comCall1(r.dev.d3dCtx1, vtblID3D11DeviceContext1DiscardView, rootTV.dsv)
			}
			continue
		}

		bounds := pnode.BoundsPx
		isExport := pnode.Kind == scene.PassExport
		if bounds.Empty() || (!isExport && r.passRefs[pi] == 0) {
			continue
		}
		pw := bounds.Dx()
		ph := bounds.Dy()
		var rt *d3dPassRT
		var err error
		if isExport {
			rt, err = r.acquireExportPassRT(pnode.ExportID, pw, ph, frame)
		} else {
			rt, err = r.acquirePassRT(pw, ph, frame)
		}
		if err != nil {
			return err
		}
		rt.usedW = pw
		rt.usedH = ph
		rt.originX = bounds.Min.X
		rt.originY = bounds.Min.Y

		passHasStencil := false
		for _, op := range pnode.Ops(plan) {
			if op.Kind == scene.OpDrawBatches {
				end := min(int(op.BatchStart)+int(op.BatchCount), len(plan.Batches))
				for bi := int(op.BatchStart); bi < end; bi++ {
					if plan.Batches[bi].Clip == scene.ClipStencil {
						passHasStencil = true
						break
					}
				}
			}
			if passHasStencil {
				break
			}
		}
		if passHasStencil {
			if err := r.ensurePassRTStencil(rt); err != nil {
				rt.inUse = false
				return err
			}
		}

		comCall2(ctx, vtblID3D11DeviceContextClearRenderTargetView, rt.rtv, uintptr(unsafe.Pointer(&r.clearZero[0])))

		r.passDirtyScratch[0] = image.Rect(0, 0, pw, ph)
		tv := d3dTargetView{
			tex:        rt.tex,
			rtv:        rt.rtv,
			srv:        rt.srv,
			dsv:        rt.dsv,
			w:          rt.w,
			h:          rt.h,
			originX:    bounds.Min.X,
			originY:    bounds.Min.Y,
			dirtyRects: r.passDirtyScratch[:1],
		}
		if err := r.bindTargetView(&tv, passHasStencil && tv.dsv != 0, st); err != nil {
			rt.inUse = false
			return err
		}
		if err := r.executePassOps(plan, res, pnode, scale, fullRect, &tv, st, stats); err != nil {
			rt.inUse = false
			return err
		}
		if tv.stencilCleared && tv.dsv != 0 && r.dev.d3dCtx1 != 0 {
			comCall1(r.dev.d3dCtx1, vtblID3D11DeviceContext1DiscardView, tv.dsv)
		}
		if pnode.Kind == scene.PassBlur && pnode.BlurRadius > 0 {
			if err := r.encodeElementBlur(rt, pnode.BlurRadius, pw, ph, st, stats); err != nil {
				rt.inUse = false
				return err
			}
		}
		if !isExport {
			r.passRTs[pi] = rt
		}
	}
	return nil
}

func (r *Renderer) passRTForNode(passIdx int, plan *scene.FramePlan) *d3dPassRT {
	if passIdx < 0 || passIdx >= len(plan.Passes) {
		return nil
	}
	if plan.Passes[passIdx].Kind == scene.PassExport {
		return r.exportRTs[plan.Passes[passIdx].ExportID]
	}
	if passIdx < len(r.passRTs) {
		return r.passRTs[passIdx]
	}
	return nil
}

func (r *Renderer) executePassOps(
	plan *scene.FramePlan,
	res gpu.Resources,
	pnode *scene.PassNode,
	scale float32,
	fullRect image.Rectangle,
	tv *d3dTargetView,
	st *renderStateCache,
	stats *gpu.FrameStats,
) error {
	for _, op := range pnode.Ops(plan) {
		switch op.Kind {
		case scene.OpDrawBatches:
			start := int(op.BatchStart)
			end := min(start+int(op.BatchCount), len(plan.Batches))
			if start < end {
				if err := r.encodeBatches(plan, res, scale, fullRect, tv, plan.Batches[start:end], st, stats); err != nil {
					return err
				}
			}
		case scene.OpCompositePass:
			if err := r.encodeCompositePass(plan, res, &op, tv, scale, st, stats); err != nil {
				return err
			}
		}
	}
	return nil
}

func (r *Renderer) encodeCompositeCustomPass(
	res gpu.Resources,
	op *scene.PassOp,
	srcRT *d3dPassRT,
	dstTV *d3dTargetView,
	dstLocalAvail image.Rectangle,
	st *renderStateCache,
	stats *gpu.FrameStats,
) error {
	if op.BoundsPx.Empty() || res.Materials == nil {
		return nil
	}
	matEntry, ok := res.Materials.Get(op.EffectMaterial)
	if !ok {
		return nil
	}
	customPS, customBlend, err := r.dev.customPixelShader(matEntry)
	if err != nil {
		return err
	}
	if customPS == 0 {
		return nil
	}
	if err := r.bindTargetView(dstTV, false, st); err != nil {
		return err
	}
	slabs := r.activeSlabs(st)
	if slabs.customPassCB.buf == 0 {
		return nil
	}

	rgba := op.EffectTint
	if rgba == 0 {
		rgba = scene.PackRGBA8(255, 255, 255, 255)
	}
	tint := gpu.UnpackRGBA8(rgba)
	srcW := float32(max(srcRT.w, 1))
	srcH := float32(max(srcRT.h, 1))
	r.cpu = CustomPassUniforms{
		RectPx: [4]float32{
			float32(op.BoundsPx.Min.X - dstTV.originX),
			float32(op.BoundsPx.Min.Y - dstTV.originY),
			float32(op.BoundsPx.Dx()),
			float32(op.BoundsPx.Dy()),
		},
		VpPx: [4]float32{float32(dstTV.w), float32(dstTV.h), 0, 0},
		Color: [4]float32{
			tint[0] * op.Opacity,
			tint[1] * op.Opacity,
			tint[2] * op.Opacity,
			tint[3] * op.Opacity,
		},
		U0: op.EffectU0,
		U1: op.EffectU1,
		U2: op.EffectU2,
		UVRect: [4]float32{
			float32(op.BoundsPx.Min.X-srcRT.originX) / srcW,
			float32(op.BoundsPx.Min.Y-srcRT.originY) / srcH,
			float32(op.BoundsPx.Max.X-srcRT.originX) / srcW,
			float32(op.BoundsPx.Max.Y-srcRT.originY) / srcH,
		},
	}
	if err := slabs.customPassCB.update(r.dev, unsafe.Pointer(&r.cpu), uint32(unsafe.Sizeof(r.cpu))); err != nil {
		return err
	}

	ctx := r.dev.d3dCtx
	st.setInputLayout(ctx, 0)
	st.setVS(ctx, r.dev.vsCustomPass)
	st.setPS(ctx, customPS)
	st.setBlend(ctx, customBlend)
	st.setDSSIfChanged(ctx, r.dev.dssDisabled)

	r.vsCBScratch = slabs.customPassCB.buf
	comCall3(ctx, vtblID3D11DeviceContextVSSetConstantBuffers, 2, 1, uintptr(unsafe.Pointer(&r.vsCBScratch)))

	wantSamp := r.dev.samplerLinear
	if op.EffectFilterNearest {
		wantSamp = r.dev.samplerPoint
	}
	r.srvScratch = wantSamp
	comCall3(ctx, vtblID3D11DeviceContextPSSetSamplers, 2, 1, uintptr(unsafe.Pointer(&r.srvScratch)))

	zeroSRV := r.store.ensureZeroSRV()
	r.srvScratch = srcRT.srv
	comCall3(ctx, vtblID3D11DeviceContextPSSetShaderResources, 5, 1, uintptr(unsafe.Pointer(&r.srvScratch)))
	for slot := 0; slot < 3; slot++ {
		s := zeroSRV
		if tid := op.EffectTex[slot]; tid != 0 && res.Textures != nil {
			if ext := r.store.extTexture(tid); ext != nil && ext.srv != 0 {
				s = ext.srv
			}
		}
		r.customSRVs[slot] = s
	}
	comCall3(ctx, vtblID3D11DeviceContextPSSetShaderResources, 15, 3, uintptr(unsafe.Pointer(&r.customSRVs[0])))
	st.boundSRV = srcRT.srv
	st.boundUVSRV = r.customSRVs[0]

	for _, dr := range dstTV.dirtyRects {
		area := dstLocalAvail.Intersect(dr)
		if area.Empty() {
			continue
		}
		st.setScissor(r, area)
		comCall2(ctx, vtblID3D11DeviceContextDraw, 4, 0)
		stats.Draws++
		stats.Instances++
		stats.CustomDraws++
	}

	r.unbindPassSRVs(st)
	return nil
}

func (r *Renderer) encodeCompositePass(
	plan *scene.FramePlan,
	res gpu.Resources,
	op *scene.PassOp,
	dstTV *d3dTargetView,
	scale float32,
	st *renderStateCache,
	stats *gpu.FrameStats,
) error {
	srcIdx := int(op.PassIndex)
	srcRT := r.passRTForNode(srcIdx, plan)
	var maskRT *d3dPassRT
	maskIdx := -1
	if op.MaskPass != scene.PassNone {
		maskIdx = int(op.MaskPass)
		maskRT = r.passRTForNode(maskIdx, plan)
	}
	defer func() {
		if srcIdx >= 0 && srcIdx < len(r.passRefs) && srcRT != nil && plan.Passes[srcIdx].Kind != scene.PassExport {
			r.passRefs[srcIdx]--
			if r.passRefs[srcIdx] <= 0 {
				srcRT.inUse = false
				r.passRTs[srcIdx] = nil
			}
		}
		if maskIdx >= 0 && maskIdx < len(r.passRefs) && maskRT != nil && plan.Passes[maskIdx].Kind != scene.PassExport {
			r.passRefs[maskIdx]--
			if r.passRefs[maskIdx] <= 0 {
				maskRT.inUse = false
				r.passRTs[maskIdx] = nil
			}
		}
	}()

	if srcRT == nil || op.Opacity <= 0 || srcIdx < 0 || srcIdx >= len(plan.Passes) {
		return nil
	}
	layerID := plan.Passes[srcIdx].LayerID
	if int(layerID) >= len(plan.Layers) {
		return nil
	}
	layer := plan.Layers[layerID]
	if !layer.Visible() {
		return nil
	}

	srcWorld := image.Rect(srcRT.originX, srcRT.originY, srcRT.originX+srcRT.usedW, srcRT.originY+srcRT.usedH)
	dstLocalAvail := srcWorld.Sub(image.Pt(dstTV.originX, dstTV.originY)).Intersect(image.Rect(0, 0, dstTV.w, dstTV.h))
	if dstLocalAvail.Empty() {
		return nil
	}
	if op.EffectMaterial != 0 {
		return r.encodeCompositeCustomPass(res, op, srcRT, dstTV, dstLocalAvail, st, stats)
	}

	clipSRV, hasClipMask := st.whiteSRV, uint32(0)
	if st.hasA8Clips {
		clipSRV, hasClipMask = r.resolveClipMaskSRV(true, layer, plan.Clips)
	}
	if err := r.updateFrameCBIfNeeded(st, float32(dstTV.w), float32(dstTV.h), float32(dstTV.originX), float32(dstTV.originY), st.boundImageIsA8, hasClipMask); err != nil {
		return err
	}

	maskMode := uint32(0)
	var maskOriginX, maskOriginY, maskTexW, maskTexH float32
	if maskRT != nil && op.MaskMode != scene.MaskNone {
		maskMode = uint32(op.MaskMode)
		maskOriginX = float32(maskRT.originX)
		maskOriginY = float32(maskRT.originY)
		maskTexW = float32(maskRT.w)
		maskTexH = float32(maskRT.h)
	}

	useBlendPS := op.Blend != scene.BlendNormal
	var snapInvW, snapInvH float32
	var roiDst image.Rectangle
	for _, dr := range dstTV.dirtyRects {
		area := dstLocalAvail.Intersect(dr)
		if !area.Empty() {
			roiDst = roiDst.Union(area)
		}
	}
	if roiDst.Empty() {
		return nil
	}

	ctx := r.dev.d3dCtx
	if useBlendPS {
		if err := r.ensureDstSnap(dstTV.w, dstTV.h); err != nil {
			return err
		}
		comCall3(ctx, vtblID3D11DeviceContextOMSetRenderTargets, 0, 0, 0)
		r.copySubresourceRect(r.dstSnapTex, dstTV.tex, roiDst, roiDst.Min.X, roiDst.Min.Y)
		snapInvW = 1.0 / float32(r.dstSnapW)
		snapInvH = 1.0 / float32(r.dstSnapH)
	}
	if err := r.bindTargetView(dstTV, false, st); err != nil {
		return err
	}

	var cf [4]float32
	if op.HasColorFilter {
		cf = [4]float32{op.ColorFilter[0], op.ColorFilter[1], op.ColorFilter[2], 1}
	}
	r.bu = BlurUniforms{
		BoundsPx:    [4]float32{float32(srcRT.originX), float32(srcRT.originY), float32(srcRT.w), float32(srcRT.h)},
		RadiiPx:     [4]float32{maskOriginX, maskOriginY, maskTexW, maskTexH},
		TexelX:      snapInvW,
		TexelY:      snapInvH,
		Opacity:     op.Opacity,
		HasTint:     uint32(op.Blend),
		LayerID:     uint32(layerID),
		Scale:       scale,
		Flags:       maskMode,
		ColorFilter: cf,
	}
	if err := r.slabs.blurCB.update(r.dev, unsafe.Pointer(&r.bu), uint32(unsafe.Sizeof(r.bu))); err != nil {
		return err
	}

	comCall1(ctx, vtblID3D11DeviceContextIASetInputLayout, 0)
	comCall3(ctx, vtblID3D11DeviceContextVSSetShader, r.dev.vsFullscreen, 0, 0)
	st.boundInputLayout = 0
	st.boundVS = r.dev.vsFullscreen

	ps := r.dev.psPassComposite
	blend := r.dev.blendPremul
	if useBlendPS {
		ps = r.dev.psPassBlend
		blend = r.dev.blendDisabled
	}
	comCall3(ctx, vtblID3D11DeviceContextPSSetShader, ps, 0, 0)
	comCall3(ctx, vtblID3D11DeviceContextOMSetBlendState, blend, 0, 0xFFFFFFFF)
	comCall2(ctx, vtblID3D11DeviceContextOMSetDepthStencilState, r.dev.dssDisabled, 0)
	st.boundPS = ps
	st.boundBlend = blend
	st.boundDSS = r.dev.dssDisabled

	r.srvScratch = srcRT.srv
	comCall3(ctx, vtblID3D11DeviceContextPSSetShaderResources, 5, 1, uintptr(unsafe.Pointer(&r.srvScratch)))
	if clipSRV != 0 && clipSRV != st.boundClipSRV {
		r.srvScratch = clipSRV
		comCall3(ctx, vtblID3D11DeviceContextPSSetShaderResources, 6, 1, uintptr(unsafe.Pointer(&r.srvScratch)))
		st.boundClipSRV = clipSRV
	}
	if useBlendPS {
		r.srvScratch = r.dstSnapSRV
		comCall3(ctx, vtblID3D11DeviceContextPSSetShaderResources, 9, 1, uintptr(unsafe.Pointer(&r.srvScratch)))
	}
	if maskRT != nil && maskMode != 0 {
		r.srvScratch = maskRT.srv
		comCall3(ctx, vtblID3D11DeviceContextPSSetShaderResources, 10, 1, uintptr(unsafe.Pointer(&r.srvScratch)))
	}

	for _, dr := range dstTV.dirtyRects {
		area := dstLocalAvail.Intersect(dr)
		if area.Empty() {
			continue
		}
		sc := rectToD3D11(area)
		r.scissorScratch = sc
		comCall2(ctx, vtblID3D11DeviceContextRSSetScissorRects, 1, uintptr(unsafe.Pointer(&r.scissorScratch)))
		st.lastScissor = sc
		st.hasScissor = true
		comCall2(ctx, vtblID3D11DeviceContextDraw, 3, 0)
		stats.Draws++
		stats.Instances++
	}

	r.unbindPassSRVs(st)
	return nil
}
