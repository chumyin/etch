//go:build windows

package d3d11

import (
	"image"
	"math"
	"unsafe"

	"github.com/ekesti/etch/internal/gpu"
	"github.com/ekesti/etch/internal/scene"
)

type d3dPassRT struct {
	tex        uintptr
	rtv        uintptr
	srv        uintptr
	stencilTex uintptr
	dsv        uintptr
	w          int
	h          int
	usedW      int
	usedH      int
	originX    int
	originY    int
	inUse      bool
	lastFrame  uint64
}

type d3dTargetView struct {
	tex            uintptr
	rtv            uintptr
	srv            uintptr
	dsv            uintptr
	w              int
	h              int
	originX        int
	originY        int
	dirtyRects     []image.Rectangle
	stencilCleared bool
	stencilRef     uint8
}

type renderStateCache struct {
	boundInputLayout uintptr
	boundVS          uintptr
	boundPS          uintptr
	boundBlend       uintptr
	boundDSS         uintptr
	boundSRV         uintptr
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
}

func createRTTexture2D(dev *Device, fmtDXGI uint32, w, h int) (tex, rtv, srv uintptr, err error) {
	desc := D3D11_TEXTURE2D_DESC{
		Width:      uint32(max(w, 1)),
		Height:     uint32(max(h, 1)),
		MipLevels:  1,
		ArraySize:  1,
		Format:     fmtDXGI,
		SampleDesc: DXGI_SAMPLE_DESC{Count: 1, Quality: 0},
		Usage:      d3d11UsageDefault,
		BindFlags:  d3d11BindRenderTarget | d3d11BindShaderResource,
	}
	if hr := comCall3(dev.d3dDev, vtblID3D11DeviceCreateTexture2D, uintptr(unsafe.Pointer(&desc)), 0, uintptr(unsafe.Pointer(&tex))); comFailed(hr) || tex == 0 {
		if IsDeviceRemoved(hr) {
			dev.markLostLocked()
		}
		return 0, 0, 0, hresultErr("CreateTexture2D(RT)", hr)
	}
	rtvDesc := D3D11_RENDER_TARGET_VIEW_DESC{
		Format:        fmtDXGI,
		ViewDimension: d3d11RTVDimensionTexture2D,
	}
	if hr := comCall3(dev.d3dDev, vtblID3D11DeviceCreateRenderTargetView, tex, uintptr(unsafe.Pointer(&rtvDesc)), uintptr(unsafe.Pointer(&rtv))); comFailed(hr) || rtv == 0 {
		comRelease(tex)
		if IsDeviceRemoved(hr) {
			dev.markLostLocked()
		}
		return 0, 0, 0, hresultErr("CreateRenderTargetView(RT)", hr)
	}
	srvDesc := D3D11_SHADER_RESOURCE_VIEW_DESC{
		Format:        fmtDXGI,
		ViewDimension: d3d11SRVDimensionTexture2D,
		Params:        [4]uint32{0, 1, 0, 0},
	}
	if hr := comCall3(dev.d3dDev, vtblID3D11DeviceCreateShaderResourceView, tex, uintptr(unsafe.Pointer(&srvDesc)), uintptr(unsafe.Pointer(&srv))); comFailed(hr) || srv == 0 {
		comRelease(rtv)
		comRelease(tex)
		if IsDeviceRemoved(hr) {
			dev.markLostLocked()
		}
		return 0, 0, 0, hresultErr("CreateShaderResourceView(RT)", hr)
	}
	return tex, rtv, srv, nil
}

func createStencilTexture2D(dev *Device, w, h int) (tex, dsv uintptr, err error) {
	desc := D3D11_TEXTURE2D_DESC{
		Width:      uint32(max(w, 1)),
		Height:     uint32(max(h, 1)),
		MipLevels:  1,
		ArraySize:  1,
		Format:     dxgiFormatD24UnormS8Uint,
		SampleDesc: DXGI_SAMPLE_DESC{Count: 1, Quality: 0},
		Usage:      d3d11UsageDefault,
		BindFlags:  d3d11BindDepthStencil,
	}
	if hr := comCall3(dev.d3dDev, vtblID3D11DeviceCreateTexture2D, uintptr(unsafe.Pointer(&desc)), 0, uintptr(unsafe.Pointer(&tex))); comFailed(hr) || tex == 0 {
		if IsDeviceRemoved(hr) {
			dev.markLostLocked()
		}
		return 0, 0, hresultErr("CreateTexture2D(Stencil)", hr)
	}
	dsvDesc := D3D11_DEPTH_STENCIL_VIEW_DESC{
		Format:        dxgiFormatD24UnormS8Uint,
		ViewDimension: d3d11DSVDimensionTexture2D,
	}
	if hr := comCall3(dev.d3dDev, vtblID3D11DeviceCreateDepthStencilView, tex, uintptr(unsafe.Pointer(&dsvDesc)), uintptr(unsafe.Pointer(&dsv))); comFailed(hr) || dsv == 0 {
		comRelease(tex)
		if IsDeviceRemoved(hr) {
			dev.markLostLocked()
		}
		return 0, 0, hresultErr("CreateDepthStencilView", hr)
	}
	return tex, dsv, nil
}

func (r *Renderer) acquirePassRT(w, h int, frame uint64) (*d3dPassRT, error) {
	pw := max(w, 1)
	ph := max(h, 1)
	bestIdx := -1
	bestArea := int(1<<30 - 1)
	for i := range r.passPool {
		rt := &r.passPool[i]
		if rt.inUse || rt.tex == 0 {
			continue
		}
		if rt.w >= pw && rt.h >= ph && rt.w <= pw*2 && rt.h <= ph*2 {
			area := rt.w * rt.h
			if area < bestArea {
				bestArea = area
				bestIdx = i
			}
		}
	}
	if bestIdx >= 0 {
		rt := &r.passPool[bestIdx]
		rt.inUse = true
		rt.lastFrame = frame
		return rt, nil
	}

	// Reuse any free slot by reallocating its backing texture if oversized/undersized.
	allocIdx := -1
	for i := range r.passPool {
		if !r.passPool[i].inUse {
			allocIdx = i
			break
		}
	}
	if allocIdx < 0 {
		r.passPool = append(r.passPool, d3dPassRT{})
		allocIdx = len(r.passPool) - 1
	}
	rt := &r.passPool[allocIdx]
	rt.release()

	tex, rtv, srv, err := createRTTexture2D(r.dev, r.pixelFmt, pw, ph)
	if err != nil {
		return nil, err
	}
	rt.tex = tex
	rt.rtv = rtv
	rt.srv = srv
	rt.w = pw
	rt.h = ph
	rt.inUse = true
	rt.lastFrame = frame
	return rt, nil
}

func (rt *d3dPassRT) release() uint64 {
	var freed uint64
	if rt.tex != 0 {
		freed += uint64(rt.w) * uint64(rt.h) * 4
	}
	if rt.stencilTex != 0 {
		freed += uint64(rt.w) * uint64(rt.h) * 4
	}
	comRelease(rt.srv)
	comRelease(rt.rtv)
	comRelease(rt.tex)
	comRelease(rt.dsv)
	comRelease(rt.stencilTex)
	*rt = d3dPassRT{}
	return freed
}

func (r *Renderer) ensurePassRTStencil(rt *d3dPassRT) error {
	if rt.dsv != 0 {
		return nil
	}
	tex, dsv, err := createStencilTexture2D(r.dev, rt.w, rt.h)
	if err != nil {
		return err
	}
	rt.stencilTex = tex
	rt.dsv = dsv
	return nil
}

func (r *Renderer) releasePassPool() {
	_ = r.releasePassPoolBytes()
}

func (r *Renderer) releasePassPoolBytes() uint64 {
	var freed uint64
	for i := range r.passPool {
		freed += r.passPool[i].release()
	}
	r.passPool = r.passPool[:0]
	for i := range r.passRTs {
		r.passRTs[i] = nil
	}
	return freed
}

func (r *Renderer) releaseDstSnap() {
	_ = r.releaseDstSnapBytes()
}

func (r *Renderer) releaseDstSnapBytes() uint64 {
	var freed uint64
	if r.dstSnapTex != 0 {
		freed = uint64(r.dstSnapW) * uint64(r.dstSnapH) * 4
	}
	comRelease(r.dstSnapSRV)
	comRelease(r.dstSnapTex)
	r.dstSnapSRV = 0
	r.dstSnapTex = 0
	r.dstSnapW = 0
	r.dstSnapH = 0
	return freed
}

func (r *Renderer) releaseElemBlurPyramid() {
	_ = r.releaseElemBlurPyramidBytes()
}

func (r *Renderer) releaseElemBlurPyramidBytes() uint64 {
	var freed uint64
	for i := range blurPyramidLevels {
		if r.elemBlurMips[i].tex != 0 {
			freed += uint64(r.elemBlurMips[i].w) * uint64(r.elemBlurMips[i].h) * 4
		}
		comRelease(r.elemBlurMips[i].srv)
		comRelease(r.elemBlurMips[i].rtv)
		comRelease(r.elemBlurMips[i].tex)
		r.elemBlurMips[i] = blurMip{}
	}
	return freed
}

func (r *Renderer) ensureElemBlurPyramid(levels, baseW, baseH int) error {
	limit := min(max(levels, 1), blurPyramidLevels)
	for i := 0; i < limit; i++ {
		mw := max(baseW>>(i+1), 1)
		mh := max(baseH>>(i+1), 1)
		m := &r.elemBlurMips[i]
		if m.tex != 0 && m.w == mw && m.h == mh {
			continue
		}
		comRelease(m.srv)
		comRelease(m.rtv)
		comRelease(m.tex)
		*m = blurMip{}
		tex, rtv, srv, err := createRTTexture2D(r.dev, r.pixelFmt, mw, mh)
		if err != nil {
			return err
		}
		*m = blurMip{tex: tex, rtv: rtv, srv: srv, w: mw, h: mh}
	}
	return nil
}

func (r *Renderer) ensureDstSnap(w, h int) error {
	needW := max(w, r.width, 1)
	needH := max(h, r.height, 1)
	if r.dstSnapTex != 0 && r.dstSnapW >= needW && r.dstSnapH >= needH {
		return nil
	}
	comRelease(r.dstSnapSRV)
	comRelease(r.dstSnapTex)
	r.dstSnapSRV = 0
	r.dstSnapTex = 0
	tex, srv, err := createShaderTexture2D(r.dev, r.pixelFmt, needW, needH)
	if err != nil {
		r.dstSnapW = 0
		r.dstSnapH = 0
		return err
	}
	r.dstSnapTex = tex
	r.dstSnapSRV = srv
	r.dstSnapW = needW
	r.dstSnapH = needH
	return nil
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
	if err := r.slabs.frameCB.update(r.dev, unsafe.Pointer(&r.fu), uint32(unsafe.Sizeof(r.fu))); err != nil {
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
	r.nullSRV = 0
	comCall3(ctx, vtblID3D11DeviceContextPSSetShaderResources, 5, 1, uintptr(unsafe.Pointer(&r.nullSRV)))
	comCall3(ctx, vtblID3D11DeviceContextPSSetShaderResources, 9, 1, uintptr(unsafe.Pointer(&r.nullSRV)))
	comCall3(ctx, vtblID3D11DeviceContextPSSetShaderResources, 10, 1, uintptr(unsafe.Pointer(&r.nullSRV)))
	st.boundSRV = 0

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

	r.bindFrameState()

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
		rootTV := d3dTargetView{
			tex:        r.targetTex,
			rtv:        r.targetRTV,
			srv:        r.targetSRV,
			dsv:        r.stencilDSV,
			w:          r.width,
			h:          r.height,
			dirtyRects: r.dirtyRects,
		}
		if err := r.bindTargetView(&rootTV, needStencil && rootTV.dsv != 0, &st); err != nil {
			return err
		}
		if r.fullDamage {
			comCall2(ctx, vtblID3D11DeviceContextClearRenderTargetView, r.targetRTV, uintptr(unsafe.Pointer(&r.clearZero[0])))
		} else {
			r.clearDirtyRects(&st.boundInputLayout, &st.boundVS, &st.boundPS, &st.boundBlend, &st.boundDSS, &st.hasScissor, &st.lastScissor)
		}
		if err := r.encodeBatches(plan, scale, fullRect, &rootTV, plan.Batches, &st, stats); err != nil {
			return err
		}
		if rootTV.stencilCleared && rootTV.dsv != 0 && r.dev.d3dCtx1 != 0 {
			comCall1(r.dev.d3dCtx1, vtblID3D11DeviceContext1DiscardView, rootTV.dsv)
		}
		return nil
	}

	return r.renderPassGraph(plan, scale, fullRect, frame, &st, stats)
}

func (r *Renderer) renderPassGraph(
	plan *scene.FramePlan,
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
		for i := range r.passRTs {
			r.passRTs[i] = nil
		}
	}
	if cap(r.passRefs) < nPasses {
		r.passRefs = make([]int, nPasses)
	} else {
		r.passRefs = r.passRefs[:nPasses]
		for i := range r.passRefs {
			r.passRefs[i] = 0
		}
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
	}()

	for pi := 0; pi < nPasses; pi++ {
		pnode := &plan.Passes[pi]
		if pnode.Kind == scene.PassRoot {
			rootTV := d3dTargetView{
				tex:        r.targetTex,
				rtv:        r.targetRTV,
				srv:        r.targetSRV,
				dsv:        r.stencilDSV,
				w:          r.width,
				h:          r.height,
				dirtyRects: r.dirtyRects,
			}
			if err := r.bindTargetView(&rootTV, st.needStencil && rootTV.dsv != 0, st); err != nil {
				return err
			}
			if r.fullDamage {
				comCall2(ctx, vtblID3D11DeviceContextClearRenderTargetView, r.targetRTV, uintptr(unsafe.Pointer(&r.clearZero[0])))
			} else {
				r.clearDirtyRects(&st.boundInputLayout, &st.boundVS, &st.boundPS, &st.boundBlend, &st.boundDSS, &st.hasScissor, &st.lastScissor)
			}
			if err := r.executePassOps(plan, pnode, scale, fullRect, &rootTV, st, stats); err != nil {
				return err
			}
			if rootTV.stencilCleared && rootTV.dsv != 0 && r.dev.d3dCtx1 != 0 {
				comCall1(r.dev.d3dCtx1, vtblID3D11DeviceContext1DiscardView, rootTV.dsv)
			}
			continue
		}

		bounds := pnode.BoundsPx
		if bounds.Empty() || r.passRefs[pi] == 0 {
			continue
		}
		pw := bounds.Dx()
		ph := bounds.Dy()
		rt, err := r.acquirePassRT(pw, ph, frame)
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
		if err := r.executePassOps(plan, pnode, scale, fullRect, &tv, st, stats); err != nil {
			rt.inUse = false
			return err
		}
		if tv.stencilCleared && tv.dsv != 0 && r.dev.d3dCtx1 != 0 {
			comCall1(r.dev.d3dCtx1, vtblID3D11DeviceContext1DiscardView, tv.dsv)
		}
		if pnode.Kind == scene.PassBlur && pnode.BlurRadius > 0 {
			if err := r.encodeElementBlur(rt, pnode.BlurRadius*scale, pw, ph, &tv, st, stats); err != nil {
				rt.inUse = false
				return err
			}
		}
		r.passRTs[pi] = rt
	}
	return nil
}

func (r *Renderer) executePassOps(
	plan *scene.FramePlan,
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
				if err := r.encodeBatches(plan, scale, fullRect, tv, plan.Batches[start:end], st, stats); err != nil {
					return err
				}
			}
		case scene.OpCompositePass:
			if err := r.encodeCompositePass(plan, &op, tv, scale, fullRect, st, stats); err != nil {
				return err
			}
		}
	}
	return nil
}

func (r *Renderer) encodeCompositePass(
	plan *scene.FramePlan,
	op *scene.PassOp,
	dstTV *d3dTargetView,
	scale float32,
	fullRect image.Rectangle,
	st *renderStateCache,
	stats *gpu.FrameStats,
) error {
	srcIdx := int(op.PassIndex)
	var srcRT *d3dPassRT
	if srcIdx >= 0 && srcIdx < len(r.passRTs) {
		srcRT = r.passRTs[srcIdx]
	}
	var maskRT *d3dPassRT
	maskIdx := -1
	if op.MaskPass != scene.PassNone {
		maskIdx = int(op.MaskPass)
		if maskIdx < len(r.passRTs) {
			maskRT = r.passRTs[maskIdx]
		}
	}
	defer func() {
		if srcIdx >= 0 && srcIdx < len(r.passRefs) && srcRT != nil {
			r.passRefs[srcIdx]--
			if r.passRefs[srcIdx] <= 0 {
				srcRT.inUse = false
				r.passRTs[srcIdx] = nil
			}
		}
		if maskIdx >= 0 && maskIdx < len(r.passRefs) && maskRT != nil {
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
		r.blurSrcBox = D3D11_BOX{
			Left:   uint32(roiDst.Min.X),
			Top:    uint32(roiDst.Min.Y),
			Front:  0,
			Right:  uint32(roiDst.Max.X),
			Bottom: uint32(roiDst.Max.Y),
			Back:   1,
		}
		comCall8(ctx, vtblID3D11DeviceContextCopySubresourceRegion,
			r.dstSnapTex, 0, uintptr(roiDst.Min.X), uintptr(roiDst.Min.Y), 0,
			dstTV.tex, 0, uintptr(unsafe.Pointer(&r.blurSrcBox)),
		)
		snapInvW = 1.0 / float32(r.dstSnapW)
		snapInvH = 1.0 / float32(r.dstSnapH)
		if err := r.bindTargetView(dstTV, false, st); err != nil {
			return err
		}
	} else {
		if err := r.bindTargetView(dstTV, false, st); err != nil {
			return err
		}
	}

	r.bu = BlurUniforms{
		BoundsPx: [4]float32{float32(srcRT.originX), float32(srcRT.originY), float32(srcRT.w), float32(srcRT.h)},
		RadiiPx:  [4]float32{maskOriginX, maskOriginY, maskTexW, maskTexH},
		TexelX:   snapInvW,
		TexelY:   snapInvH,
		Opacity:  op.Opacity,
		HasTint:  uint32(op.Blend),
		LayerID:  uint32(layerID),
		Scale:    scale,
		Flags:    maskMode,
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

	r.nullSRV = 0
	comCall3(ctx, vtblID3D11DeviceContextPSSetShaderResources, 5, 1, uintptr(unsafe.Pointer(&r.nullSRV)))
	comCall3(ctx, vtblID3D11DeviceContextPSSetShaderResources, 9, 1, uintptr(unsafe.Pointer(&r.nullSRV)))
	comCall3(ctx, vtblID3D11DeviceContextPSSetShaderResources, 10, 1, uintptr(unsafe.Pointer(&r.nullSRV)))
	st.boundSRV = 0
	return nil
}

func (r *Renderer) encodeElementBlur(
	rt *d3dPassRT,
	radiusPx float32,
	pw, ph int,
	tv *d3dTargetView,
	st *renderStateCache,
	stats *gpu.FrameStats,
) error {
	levels := 1
	if radiusPx > 3 {
		levels = 2
	}
	if radiusPx > 10 {
		levels = 3
	}
	if err := r.ensureElemBlurPyramid(levels, rt.w, rt.h); err != nil {
		return err
	}

	ctx := r.dev.d3dCtx
	r.nullSRV = 0
	comCall3(ctx, vtblID3D11DeviceContextOMSetRenderTargets, 0, 0, 0)
	comCall1(ctx, vtblID3D11DeviceContextIASetInputLayout, 0)
	comCall3(ctx, vtblID3D11DeviceContextVSSetShader, r.dev.vsFullscreen, 0, 0)
	comCall3(ctx, vtblID3D11DeviceContextOMSetBlendState, r.dev.blendDisabled, 0, 0xFFFFFFFF)
	comCall2(ctx, vtblID3D11DeviceContextOMSetDepthStencilState, r.dev.dssDisabled, 0)
	comCall3(ctx, vtblID3D11DeviceContextPSSetShader, r.dev.psBlurDownsample, 0, 0)

	blurROI := image.Rect(0, 0, pw, ph)
	srcSRV := rt.srv
	srcW, srcH := rt.w, rt.h
	for lvl := 0; lvl < levels; lvl++ {
		mip := r.elemBlurMips[lvl]
		r.bu = BlurUniforms{
			TexelX: 0.5 / float32(srcW),
			TexelY: 0.5 / float32(srcH),
		}
		mipROI := scaleBlurROI(blurROI, lvl+1, mip.w, mip.h)
		if err := r.runFullscreenFilterPass(mip.rtv, mip.w, mip.h, mipROI, srcSRV); err != nil {
			return err
		}
		stats.BlurPasses++
		srcSRV = mip.srv
		srcW, srcH = mip.w, mip.h
	}

	comCall3(ctx, vtblID3D11DeviceContextPSSetShader, r.dev.psBlurUpsample, 0, 0)
	for lvl := levels - 1; lvl > 0; lvl-- {
		srcMip := r.elemBlurMips[lvl]
		dstMip := r.elemBlurMips[lvl-1]
		r.bu = BlurUniforms{
			TexelX: 0.5 / float32(srcMip.w),
			TexelY: 0.5 / float32(srcMip.h),
		}
		dstROI := scaleBlurROI(blurROI, lvl, dstMip.w, dstMip.h)
		if err := r.runFullscreenFilterPass(dstMip.rtv, dstMip.w, dstMip.h, dstROI, srcMip.srv); err != nil {
			return err
		}
		stats.BlurPasses++
	}

	m0 := r.elemBlurMips[0]
	r.bu = BlurUniforms{
		TexelX: 0.5 / float32(m0.w),
		TexelY: 0.5 / float32(m0.h),
	}
	if err := r.runFullscreenFilterPass(rt.rtv, rt.w, rt.h, rectToD3D11(blurROI), m0.srv); err != nil {
		return err
	}
	stats.BlurPasses++

	comCall3(ctx, vtblID3D11DeviceContextPSSetShaderResources, 5, 1, uintptr(unsafe.Pointer(&r.nullSRV)))
	if r.dev.d3dCtx1 != 0 {
		for lvl := 0; lvl < levels; lvl++ {
			if r.elemBlurMips[lvl].rtv != 0 {
				comCall1(r.dev.d3dCtx1, vtblID3D11DeviceContext1DiscardView, r.elemBlurMips[lvl].rtv)
			}
		}
	}

	st.boundInputLayout = 0
	st.boundVS = r.dev.vsFullscreen
	st.boundPS = r.dev.psBlurUpsample
	st.boundBlend = r.dev.blendDisabled
	st.boundDSS = r.dev.dssDisabled
	st.boundSRV = 0
	st.hasScissor = false
	_ = tv
	return nil
}

func (r *Renderer) encodeBatches(
	plan *scene.FramePlan,
	scale float32,
	fullRect image.Rectangle,
	tv *d3dTargetView,
	batches []scene.DrawBatch,
	st *renderStateCache,
	stats *gpu.FrameStats,
) error {
	ctx := r.dev.d3dCtx
	tvFull := image.Rect(0, 0, tv.w, tv.h)
	for i := 0; i < len(batches); {
		batch := batches[i]
		if batch.Range.Count == 0 || int(batch.LayerID) >= len(plan.Layers) {
			i++
			continue
		}
		layer := plan.Layers[batch.LayerID]
		if !layer.Visible() || layer.Opacity <= 0 {
			i++
			continue
		}

		clipSRV, hasClipMask := st.whiteSRV, uint32(0)
		if st.hasA8Clips {
			clipSRV, hasClipMask = r.resolveClipMaskSRV(true, layer, plan.Clips)
		}

		batchClipWorld := fullRect
		if batch.Clip != scene.ClipNone {
			cb := layer.ClipBounds
			if cb[2] <= 0 || cb[3] <= 0 {
				if !layer.HasClipChain() && layer.ClipTier() == scene.ClipA8Mask && hasClipMask == 0 {
					batchClipWorld = fullRect
				} else {
					i++
					continue
				}
			} else {
				batchClipWorld = image.Rect(
					int(math.Floor(float64(cb[0]*scale))),
					int(math.Floor(float64(cb[1]*scale))),
					int(math.Ceil(float64((cb[0]+cb[2])*scale))),
					int(math.Ceil(float64((cb[1]+cb[3])*scale))),
				)
			}
		}
		batchClip := batchClipWorld.Sub(image.Pt(tv.originX, tv.originY)).Intersect(tvFull)
		if batchClip.Empty() {
			i++
			continue
		}

		if batch.Shader == scene.ShaderBackdropBlur {
			startIdx := int(batch.Range.Start)
			endIdx := startIdx + int(batch.Range.Count)
			for pIdx := startIdx; pIdx < endIdx && pIdx < len(plan.Primitives); pIdx++ {
				p := plan.Primitives[pIdx]
				rendered, err := r.encodeBackdropBlurOn(p, layer, plan.Params, plan.Transforms3D, scale, batchClip, tv, clipSRV, hasClipMask, st)
				if err != nil {
					return err
				}
				if rendered {
					stats.BlurPasses++
					stats.Draws++
					stats.Instances++
				}
			}
			i++
			continue
		}

		srv := r.batchSRV(batch)
		if batchRequiresSRV(batch.Shader) && srv == 0 {
			i++
			continue
		}

		imgA8 := uint32(0)
		if batch.Shader == scene.ShaderImage && r.store.imageIsA8(uint16(batch.AtlasPage)) {
			imgA8 = 1
		}
		if err := r.updateFrameCBIfNeeded(st, float32(tv.w), float32(tv.h), float32(tv.originX), float32(tv.originY), imgA8, hasClipMask); err != nil {
			return err
		}
		if clipSRV != 0 && clipSRV != st.boundClipSRV {
			r.srvScratch = clipSRV
			comCall3(ctx, vtblID3D11DeviceContextPSSetShaderResources, 6, 1, uintptr(unsafe.Pointer(&r.srvScratch)))
			st.boundClipSRV = clipSRV
		}

		rangeStart := batch.Range.Start
		rangeCount := batch.Range.Count
		i++

		if batch.Clip == scene.ClipStencil && tv.dsv != 0 {
			if !tv.stencilCleared || tv.stencilRef == 255 {
				if !tv.stencilCleared && r.dev.d3dCtx1 != 0 {
					comCall1(r.dev.d3dCtx1, vtblID3D11DeviceContext1DiscardView, tv.dsv)
				}
				r.clearStencilZeroOn(tv, st)
				tv.stencilCleared = true
				tv.stencilRef = 0
			}
			tv.stencilRef++

			if st.boundInputLayout != r.dev.primIdxLayout {
				comCall1(ctx, vtblID3D11DeviceContextIASetInputLayout, r.dev.primIdxLayout)
				st.boundInputLayout = r.dev.primIdxLayout
			}
			vsStencil := r.dev.vsQuad
			if batch.Shader == scene.ShaderSDF || batch.Shader == scene.ShaderSDFRich {
				vsStencil = r.dev.vsSDF
			}
			psStencil := r.dev.psStencilWrite
			if vsStencil != st.boundVS {
				comCall3(ctx, vtblID3D11DeviceContextVSSetShader, vsStencil, 0, 0)
				st.boundVS = vsStencil
			}
			if psStencil != st.boundPS {
				comCall3(ctx, vtblID3D11DeviceContextPSSetShader, psStencil, 0, 0)
				st.boundPS = psStencil
			}
			if r.dev.blendNoColorWrite != st.boundBlend {
				comCall3(ctx, vtblID3D11DeviceContextOMSetBlendState, r.dev.blendNoColorWrite, 0, 0xFFFFFFFF)
				st.boundBlend = r.dev.blendNoColorWrite
			}
			comCall2(ctx, vtblID3D11DeviceContextOMSetDepthStencilState, r.dev.dssStencilWrite, uintptr(tv.stencilRef))
			st.boundDSS = r.dev.dssStencilWrite

			for _, dr := range tv.dirtyRects {
				area := batchClip.Intersect(dr)
				if area.Empty() {
					continue
				}
				sc := rectToD3D11(area)
				if !st.hasScissor || sc != st.lastScissor {
					r.scissorScratch = sc
					comCall2(ctx, vtblID3D11DeviceContextRSSetScissorRects, 1, uintptr(unsafe.Pointer(&r.scissorScratch)))
					st.lastScissor = sc
					st.hasScissor = true
				}
				comCall4(ctx, vtblID3D11DeviceContextDrawInstanced, 4, uintptr(rangeCount), 0, uintptr(rangeStart))
			}

			comCall2(ctx, vtblID3D11DeviceContextOMSetDepthStencilState, r.dev.dssStencilTest, uintptr(tv.stencilRef))
			st.boundDSS = r.dev.dssStencilTest
		} else if st.boundDSS != r.dev.dssDisabled {
			comCall2(ctx, vtblID3D11DeviceContextOMSetDepthStencilState, r.dev.dssDisabled, 0)
			st.boundDSS = r.dev.dssDisabled
		}

		if st.boundInputLayout != r.dev.primIdxLayout {
			comCall1(ctx, vtblID3D11DeviceContextIASetInputLayout, r.dev.primIdxLayout)
			st.boundInputLayout = r.dev.primIdxLayout
		}
		vs, ps, blend := r.dev.shaderPairForClass(batch.Shader)
		if vs != st.boundVS {
			comCall3(ctx, vtblID3D11DeviceContextVSSetShader, vs, 0, 0)
			st.boundVS = vs
		}
		if ps != st.boundPS {
			comCall3(ctx, vtblID3D11DeviceContextPSSetShader, ps, 0, 0)
			st.boundPS = ps
		}
		if blend != st.boundBlend {
			comCall3(ctx, vtblID3D11DeviceContextOMSetBlendState, blend, 0, 0xFFFFFFFF)
			st.boundBlend = blend
		}
		if srv != 0 && srv != st.boundSRV {
			r.srvScratch = srv
			comCall3(ctx, vtblID3D11DeviceContextPSSetShaderResources, 5, 1, uintptr(unsafe.Pointer(&r.srvScratch)))
			st.boundSRV = srv
		}

		for _, dr := range tv.dirtyRects {
			area := batchClip.Intersect(dr)
			if area.Empty() {
				continue
			}
			sc := rectToD3D11(area)
			if !st.hasScissor || sc != st.lastScissor {
				r.scissorScratch = sc
				comCall2(ctx, vtblID3D11DeviceContextRSSetScissorRects, 1, uintptr(unsafe.Pointer(&r.scissorScratch)))
				st.lastScissor = sc
				st.hasScissor = true
			}
			comCall4(ctx, vtblID3D11DeviceContextDrawInstanced, 4, uintptr(rangeCount), 0, uintptr(rangeStart))
			stats.Draws++
			stats.Instances += rangeCount
		}
	}
	return nil
}

func (r *Renderer) clearStencilZeroOn(tv *d3dTargetView, st *renderStateCache) {
	ctx := r.dev.d3dCtx
	if st.boundInputLayout != 0 {
		comCall1(ctx, vtblID3D11DeviceContextIASetInputLayout, 0)
		st.boundInputLayout = 0
	}
	if st.boundVS != r.dev.vsFullscreen {
		comCall3(ctx, vtblID3D11DeviceContextVSSetShader, r.dev.vsFullscreen, 0, 0)
		st.boundVS = r.dev.vsFullscreen
	}
	if st.boundPS != 0 {
		comCall3(ctx, vtblID3D11DeviceContextPSSetShader, 0, 0, 0)
		st.boundPS = 0
	}
	if st.boundBlend != r.dev.blendNoColorWrite {
		comCall3(ctx, vtblID3D11DeviceContextOMSetBlendState, r.dev.blendNoColorWrite, 0, 0xFFFFFFFF)
		st.boundBlend = r.dev.blendNoColorWrite
	}
	if st.boundDSS != r.dev.dssStencilClear {
		comCall2(ctx, vtblID3D11DeviceContextOMSetDepthStencilState, r.dev.dssStencilClear, 0)
		st.boundDSS = r.dev.dssStencilClear
	}
	fullScissor := D3D11_RECT{Left: 0, Top: 0, Right: int32(tv.w), Bottom: int32(tv.h)}
	if !st.hasScissor || st.lastScissor != fullScissor {
		r.scissorScratch = fullScissor
		comCall2(ctx, vtblID3D11DeviceContextRSSetScissorRects, 1, uintptr(unsafe.Pointer(&r.scissorScratch)))
		st.lastScissor = fullScissor
		st.hasScissor = true
	}
	comCall2(ctx, vtblID3D11DeviceContextDraw, 3, 0)
}
