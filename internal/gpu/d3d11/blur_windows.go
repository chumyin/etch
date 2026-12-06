//go:build windows

package d3d11

import (
	"image"
	"math"
	"unsafe"

	"github.com/ekesti/etch/gfx/gpu"
	"github.com/ekesti/etch/gfx/scene"
	"github.com/ekesti/etch/internal/os/driver"
)

type blurMip struct {
	tex uintptr
	rtv uintptr
	srv uintptr
	w   int
	h   int
}

func blurLevelsForRadius(radiusPx float32) int {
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

func (r *Renderer) copySubresourceRect(dstTex, srcTex uintptr, srcRect image.Rectangle, dstX, dstY int) {
	r.blurSrcBox = D3D11_BOX{
		Left:   uint32(srcRect.Min.X),
		Top:    uint32(srcRect.Min.Y),
		Front:  0,
		Right:  uint32(srcRect.Max.X),
		Bottom: uint32(srcRect.Max.Y),
		Back:   1,
	}
	comCall8(
		r.dev.d3dCtx,
		vtblID3D11DeviceContextCopySubresourceRegion,
		dstTex, 0, uintptr(dstX), uintptr(dstY), 0,
		srcTex, 0, uintptr(unsafe.Pointer(&r.blurSrcBox)),
	)
}

func (r *Renderer) ensureBlurPyramid(levels int) error {
	limit := min(max(levels, 1), blurPyramidLevels)
	for i := 0; i < limit; i++ {
		if r.blurMips[i].tex != 0 {
			continue
		}
		mw := max(r.width>>(i+1), 1)
		mh := max(r.height>>(i+1), 1)
		tex, rtv, srv, err := createRTTexture2D(r.dev, r.pixelFmt, mw, mh)
		if err != nil {
			return err
		}
		r.blurMips[i] = blurMip{tex: tex, rtv: rtv, srv: srv, w: mw, h: mh}
	}
	return nil
}

func (r *Renderer) releaseBlurPyramid() {
	_ = r.releaseBlurPyramidBytes()
}

func releaseBlurMips(mips *[blurPyramidLevels]blurMip) uint64 {
	var freed uint64
	for i := range blurPyramidLevels {
		if mips[i].tex != 0 {
			freed += uint64(mips[i].w) * uint64(mips[i].h) * 4
		}
		comRelease(mips[i].srv)
		comRelease(mips[i].rtv)
		comRelease(mips[i].tex)
		mips[i] = blurMip{}
	}
	return freed
}

func (r *Renderer) releaseBlurPyramidBytes() uint64 {
	return releaseBlurMips(&r.blurMips)
}

func (r *Renderer) releaseElemBlurPyramid() {
	_ = r.releaseElemBlurPyramidBytes()
}

func (r *Renderer) releaseElemBlurPyramidBytes() uint64 {
	return releaseBlurMips(&r.elemBlurMips)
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

func (r *Renderer) releaseBlurSource() {
	_ = r.releaseBlurSourceBytes()
}

func (r *Renderer) releaseBlurSourceBytes() uint64 {
	var freed uint64
	if r.blurSrcTex != 0 {
		freed = uint64(max(r.width, 0)) * uint64(max(r.height, 0)) * 4
	}
	comRelease(r.blurSrcSRV)
	comRelease(r.blurSrcTex)
	r.blurSrcSRV = 0
	r.blurSrcTex = 0
	return freed
}

func (r *Renderer) ensureBlurSourceCopy() error {
	if r.blurSrcTex != 0 && r.blurSrcSRV != 0 {
		return nil
	}
	tex, srv, err := createShaderTexture2D(r.dev, r.pixelFmt, r.width, r.height)
	if err != nil {
		return err
	}
	r.blurSrcTex = tex
	r.blurSrcSRV = srv
	return nil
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

func (r *Renderer) encodeBlurDownUp(
	slabs *slabStore,
	mips *[blurPyramidLevels]blurMip,
	levels int,
	blurROI image.Rectangle,
	srcValid image.Rectangle,
	srcSRV uintptr,
	srcW, srcH int,
	stats *gpu.FrameStats,
) error {
	ctx := r.dev.d3dCtx
	comCall1(ctx, vtblID3D11DeviceContextIASetInputLayout, 0)
	comCall3(ctx, vtblID3D11DeviceContextVSSetShader, r.dev.vsFullscreen, 0, 0)
	comCall3(ctx, vtblID3D11DeviceContextOMSetBlendState, r.dev.blendDisabled, 0, 0xFFFFFFFF)
	comCall2(ctx, vtblID3D11DeviceContextOMSetDepthStencilState, r.dev.dssDisabled, 0)
	comCall3(ctx, vtblID3D11DeviceContextPSSetShader, r.dev.psBlurDownsample, 0, 0)

	var validRects [blurPyramidLevels]image.Rectangle
	curValid := srcValid
	for lvl := 0; lvl < levels; lvl++ {
		mip := mips[lvl]
		r.bu = BlurUniforms{
			BoundsPx: clampedUVRect(curValid, srcW, srcH),
			TexelX:   0.5 / float32(srcW),
			TexelY:   0.5 / float32(srcH),
		}
		mipRect := scaleBlurROI(blurROI, lvl+1, mip.w, mip.h, 4*(levels-lvl)+4)
		validRects[lvl] = mipRect
		if err := r.runFullscreenFilterPass(slabs, mip.rtv, mip.w, mip.h, rectToD3D11(mipRect), srcSRV); err != nil {
			return err
		}
		if stats != nil {
			stats.BlurPasses++
		}
		srcSRV = mip.srv
		srcW, srcH = mip.w, mip.h
		curValid = mipRect
	}

	if levels > 1 {
		comCall3(ctx, vtblID3D11DeviceContextPSSetShader, r.dev.psBlurUpsample, 0, 0)
		for lvl := levels - 1; lvl > 0; lvl-- {
			srcMip := mips[lvl]
			dstMip := mips[lvl-1]
			r.bu = BlurUniforms{
				BoundsPx: clampedUVRect(validRects[lvl], srcMip.w, srcMip.h),
				TexelX:   0.5 / float32(srcMip.w),
				TexelY:   0.5 / float32(srcMip.h),
			}
			dstRect := validRects[lvl-1]
			if err := r.runFullscreenFilterPass(slabs, dstMip.rtv, dstMip.w, dstMip.h, rectToD3D11(dstRect), srcMip.srv); err != nil {
				return err
			}
			if stats != nil {
				stats.BlurPasses++
			}
		}
	}
	return nil
}

func (r *Renderer) encodeElementBlur(
	rt *d3dPassRT,
	radiusPx float32,
	pw, ph int,
	st *renderStateCache,
	stats *gpu.FrameStats,
) error {
	levels := blurLevelsForRadius(radiusPx)
	if err := r.ensureElemBlurPyramid(levels, rt.w, rt.h); err != nil {
		return err
	}

	ctx := r.dev.d3dCtx
	r.nullSRV = 0
	comCall3(ctx, vtblID3D11DeviceContextOMSetRenderTargets, 0, 0, 0)

	slabs := r.activeSlabs(st)
	blurROI := image.Rect(0, 0, pw, ph)
	if err := r.encodeBlurDownUp(slabs, &r.elemBlurMips, levels, blurROI, blurROI, rt.srv, rt.w, rt.h, stats); err != nil {
		return err
	}
	if levels == 1 {
		comCall3(ctx, vtblID3D11DeviceContextPSSetShader, r.dev.psBlurUpsample, 0, 0)
	}

	m0 := r.elemBlurMips[0]
	m0Valid := scaleBlurROI(blurROI, 1, m0.w, m0.h, 4*levels+4)
	r.bu = BlurUniforms{
		BoundsPx: clampedUVRect(m0Valid, m0.w, m0.h),
		TexelX:   0.5 / float32(m0.w),
		TexelY:   0.5 / float32(m0.h),
	}
	if err := r.runFullscreenFilterPass(slabs, rt.rtv, rt.w, rt.h, rectToD3D11(blurROI), m0.srv); err != nil {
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
	return nil
}

func (r *Renderer) encodeBackdropBlurOn(
	p scene.Primitive,
	layer scene.LayerGPU,
	params []scene.ParamEntry,
	xforms3D []scene.Transform3DGPU,
	scale float32,
	batchClip image.Rectangle,
	tv *d3dTargetView,
	clipSRV uintptr,
	hasClipMask uint32,
	st *renderStateCache,
) (bool, error) {
	tvFull := image.Rect(0, 0, tv.w, tv.h)
	var compROI image.Rectangle
	for _, dr := range tv.dirtyRects {
		area := batchClip.Intersect(dr)
		if !area.Empty() {
			compROI = compROI.Union(area)
		}
	}
	if compROI.Empty() {
		return false, nil
	}

	var blurBox image.Rectangle
	rScale := float32(1)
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
		blurBox = image.Rect(
			int(math.Floor(wb.X*float64(scale))),
			int(math.Floor(wb.Y*float64(scale))),
			int(math.Ceil((wb.X+wb.W)*float64(scale))),
			int(math.Ceil((wb.Y+wb.H)*float64(scale))),
		)
	} else {
		t := layer.Transform
		_, _, rScale = gpu.TransformScale(t)
		if scene.IsAxisAligned(t) {
			wx0 := (t[0]*p.Bounds[0] + t[4]) * scale
			wy0 := (t[3]*p.Bounds[1] + t[5]) * scale
			wx1 := (t[0]*(p.Bounds[0]+p.Bounds[2]) + t[4]) * scale
			wy1 := (t[3]*(p.Bounds[1]+p.Bounds[3]) + t[5]) * scale
			if wx1 < wx0 {
				wx0, wx1 = wx1, wx0
			}
			if wy1 < wy0 {
				wy0, wy1 = wy1, wy0
			}
			blurBox = image.Rect(
				int(math.Floor(float64(wx0))),
				int(math.Floor(float64(wy0))),
				int(math.Ceil(float64(wx1))),
				int(math.Ceil(float64(wy1))),
			)
		} else {
			lx0, ly0 := p.Bounds[0], p.Bounds[1]
			lx1, ly1 := p.Bounds[0]+p.Bounds[2], p.Bounds[1]+p.Bounds[3]
			x0 := t[0]*lx0 + t[2]*ly0 + t[4]
			y0 := t[1]*lx0 + t[3]*ly0 + t[5]
			x1 := t[0]*lx1 + t[2]*ly0 + t[4]
			y1 := t[1]*lx1 + t[3]*ly0 + t[5]
			x2 := t[0]*lx1 + t[2]*ly1 + t[4]
			y2 := t[1]*lx1 + t[3]*ly1 + t[5]
			x3 := t[0]*lx0 + t[2]*ly1 + t[4]
			y3 := t[1]*lx0 + t[3]*ly1 + t[5]
			minX := min(min(x0, x1), min(x2, x3)) * scale
			minY := min(min(y0, y1), min(y2, y3)) * scale
			maxX := max(max(x0, x1), max(x2, x3)) * scale
			maxY := max(max(y0, y1), max(y2, y3)) * scale
			blurBox = image.Rect(
				int(math.Floor(float64(minX))),
				int(math.Floor(float64(minY))),
				int(math.Ceil(float64(maxX))),
				int(math.Ceil(float64(maxY))),
			)
		}
	}
	blurBoxLocal := blurBox.Sub(image.Pt(tv.originX, tv.originY))
	compROI = compROI.Intersect(blurBoxLocal)
	if compROI.Empty() {
		return false, nil
	}

	radiusPx := max(p.Extra[0]*rScale*scale, 0)
	levels := blurLevelsForRadius(radiusPx)

	var mips *[blurPyramidLevels]blurMip
	if levels > 0 {
		useRootMips := tv.w == r.width && tv.h == r.height
		if useRootMips {
			if err := r.ensureBlurPyramid(levels); err != nil {
				return false, err
			}
			mips = &r.blurMips
		} else {
			if err := r.ensureElemBlurPyramid(levels, tv.w, tv.h); err != nil {
				return false, err
			}
			mips = &r.elemBlurMips
		}
	}

	halo := max(int(math.Ceil(float64(radiusPx)))*2, 4<<uint(levels)) + 4
	blurROI := image.Rect(compROI.Min.X-halo, compROI.Min.Y-halo, compROI.Max.X+halo, compROI.Max.Y+halo).Intersect(tvFull)
	if blurROI.Empty() {
		return false, nil
	}

	ctx := r.dev.d3dCtx
	srcSRV := tv.srv
	srcValid := tvFull
	if levels > 0 && srcSRV == 0 {
		if err := r.ensureBlurSourceCopy(); err != nil {
			return false, err
		}
		comCall3(ctx, vtblID3D11DeviceContextOMSetRenderTargets, 0, 0, 0)
		snapPad := max(halo, (4*levels+4)*2+8)
		copyROI := blurROI.Inset(-snapPad).Intersect(tvFull)
		if copyROI == tvFull {
			comCall2(ctx, vtblID3D11DeviceContextCopyResource, r.blurSrcTex, tv.tex)
		} else {
			r.copySubresourceRect(r.blurSrcTex, tv.tex, copyROI, copyROI.Min.X, copyROI.Min.Y)
		}
		srcSRV = r.blurSrcSRV
		srcValid = copyROI
	}

	isProgressive := p.Flags&scene.PrimFlagProgressiveBlur != 0
	var sharpInvW, sharpInvH float32
	if isProgressive || levels == 0 {
		if err := r.ensureDstSnap(tv.w, tv.h); err != nil {
			return false, err
		}
		comCall3(ctx, vtblID3D11DeviceContextOMSetRenderTargets, 0, 0, 0)
		r.copySubresourceRect(r.dstSnapTex, tv.tex, compROI, compROI.Min.X, compROI.Min.Y)
		sharpInvW = 1.0 / float32(r.dstSnapW)
		sharpInvH = 1.0 / float32(r.dstSnapH)
	}

	if levels > 0 {
		if err := r.encodeBlurDownUp(r.activeSlabs(st), mips, levels, blurROI, srcValid, srcSRV, tv.w, tv.h, nil); err != nil {
			return false, err
		}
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
		blurFlags |= 2
	} else if levels == 0 {
		blurFlags |= 16
	}
	var cf [4]float32
	if p.ExtraParamID != 0 && int(p.ExtraParamID) < len(params) {
		cf = params[p.ExtraParamID].Scalars
	}
	r.bu = BlurUniforms{
		BoundsPx:    [4]float32{p.Bounds[0] * scale, p.Bounds[1] * scale, p.Bounds[2] * scale, p.Bounds[3] * scale},
		RadiiPx:     [4]float32{p.UVOrRadii[0] * scale, p.UVOrRadii[1] * scale, p.UVOrRadii[2] * scale, p.UVOrRadii[3] * scale},
		Tint:        tint,
		TexelX:      sharpInvW,
		TexelY:      sharpInvH,
		Opacity:     layer.Opacity,
		HasTint:     hasTint,
		LayerID:     uint32(p.LayerID),
		Scale:       scale,
		Aux0:        p.Extra[1],
		Aux1:        p.Extra[2],
		Aux2:        p.Extra[3],
		Flags:       blurFlags,
		ColorFilter: cf,
	}
	if err := r.activeSlabs(st).blurCB.update(r.dev, unsafe.Pointer(&r.bu), uint32(unsafe.Sizeof(r.bu))); err != nil {
		return false, err
	}

	if err := r.bindTargetView(tv, st.needStencil && tv.dsv != 0, st); err != nil {
		return false, err
	}
	if err := r.updateFrameCBIfNeeded(st, float32(tv.w), float32(tv.h), float32(tv.originX), float32(tv.originY), st.boundImageIsA8, hasClipMask); err != nil {
		return false, err
	}

	comCall3(ctx, vtblID3D11DeviceContextPSSetShader, r.dev.psBackdropComposite, 0, 0)
	if levels > 0 {
		r.srvScratch = mips[0].srv
	} else {
		r.srvScratch = r.dstSnapSRV
	}
	comCall3(ctx, vtblID3D11DeviceContextPSSetShaderResources, 5, 1, uintptr(unsafe.Pointer(&r.srvScratch)))
	if clipSRV != 0 {
		r.srvScratch = clipSRV
		comCall3(ctx, vtblID3D11DeviceContextPSSetShaderResources, 6, 1, uintptr(unsafe.Pointer(&r.srvScratch)))
		st.boundClipSRV = clipSRV
	}
	if isProgressive {
		r.srvScratch = r.dstSnapSRV
		comCall3(ctx, vtblID3D11DeviceContextPSSetShaderResources, 9, 1, uintptr(unsafe.Pointer(&r.srvScratch)))
	}
	comCall3(ctx, vtblID3D11DeviceContextOMSetBlendState, r.dev.blendSubpixel, 0, 0xFFFFFFFF)

	for _, dr := range tv.dirtyRects {
		area := batchClip.Intersect(dr)
		if area.Empty() {
			continue
		}
		r.scissorScratch = rectToD3D11(area)
		comCall2(ctx, vtblID3D11DeviceContextRSSetScissorRects, 1, uintptr(unsafe.Pointer(&r.scissorScratch)))
		comCall2(ctx, vtblID3D11DeviceContextDraw, 3, 0)
	}

	r.nullSRV = 0
	comCall3(ctx, vtblID3D11DeviceContextPSSetShaderResources, 5, 1, uintptr(unsafe.Pointer(&r.nullSRV)))
	comCall3(ctx, vtblID3D11DeviceContextPSSetShaderResources, 6, 1, uintptr(unsafe.Pointer(&r.nullSRV)))
	if isProgressive {
		comCall3(ctx, vtblID3D11DeviceContextPSSetShaderResources, 9, 1, uintptr(unsafe.Pointer(&r.nullSRV)))
	}
	if r.dev.d3dCtx1 != 0 {
		for lvl := 0; lvl < levels; lvl++ {
			if mips[lvl].rtv != 0 {
				comCall1(r.dev.d3dCtx1, vtblID3D11DeviceContext1DiscardView, mips[lvl].rtv)
			}
		}
	}
	st.boundInputLayout = 0
	st.boundVS = r.dev.vsFullscreen
	st.boundPS = r.dev.psBackdropComposite
	st.boundBlend = r.dev.blendSubpixel
	st.boundDSS = r.dev.dssDisabled
	st.boundSRV = 0
	st.boundClipSRV = 0
	st.hasScissor = false
	return true, nil
}

func (r *Renderer) acquireBackdropPoolRT(reqW, reqH int, exact bool) (*d3dPassRT, error) {
	reqW = max(reqW, 1)
	reqH = max(reqH, 1)
	for _, rt := range r.customBackdropPool {
		sizeOK := (!exact && rt.w >= reqW && rt.h >= reqH) || (exact && rt.w == reqW && rt.h == reqH)
		if !rt.inUse && rt.tex != 0 && sizeOK {
			rt.inUse = true
			rt.usedW = reqW
			rt.usedH = reqH
			return rt, nil
		}
	}
	tex, rtv, srv, err := createRTTexture2D(r.dev, r.pixelFmt, reqW, reqH)
	if err != nil {
		return nil, err
	}
	for _, rt := range r.customBackdropPool {
		if !rt.inUse {
			rt.release()
			*rt = d3dPassRT{
				tex:   tex,
				rtv:   rtv,
				srv:   srv,
				w:     reqW,
				h:     reqH,
				usedW: reqW,
				usedH: reqH,
				inUse: true,
			}
			return rt, nil
		}
	}
	rt := &d3dPassRT{
		tex:   tex,
		rtv:   rtv,
		srv:   srv,
		w:     reqW,
		h:     reqH,
		usedW: reqW,
		usedH: reqH,
		inUse: true,
	}
	r.customBackdropPool = append(r.customBackdropPool, rt)
	return rt, nil
}

func (r *Renderer) releaseCustomBackdropPoolMarks() {
	for _, rt := range r.customBackdropPool {
		if rt != nil {
			rt.inUse = false
		}
	}
}

// captureBackdropCustomOn snapshots (and optionally blurs) the destination
// region beneath a custom-material primitive into a pooled transient RT.
func (r *Renderer) captureBackdropCustomOn(
	p scene.Primitive,
	layer scene.LayerGPU,
	xforms3D []scene.Transform3DGPU,
	scale, blurRadiusDIP float32,
	tv *d3dTargetView,
	st *renderStateCache,
	stats *gpu.FrameStats,
) (*d3dPassRT, error) {
	boxPx, rScale, ok := gpu.CustomBackdropBoxPx(p, layer, xforms3D, scale)
	if !ok {
		return nil, nil
	}
	tvFull := image.Rect(0, 0, tv.w, tv.h)
	rawBoxPx := boxPx.Sub(image.Pt(tv.originX, tv.originY))
	if rawBoxPx.Empty() {
		return nil, nil
	}
	captureRT, err := r.acquireBackdropPoolRT(rawBoxPx.Dx(), rawBoxPx.Dy(), true)
	if err != nil {
		return nil, err
	}

	ctx := r.dev.d3dCtx
	srcValid := rawBoxPx.Intersect(tvFull)
	radiusPx := max(blurRadiusDIP*rScale*scale, 0)
	levels := blurLevelsForRadius(radiusPx)

	if levels <= 0 {
		comCall3(ctx, vtblID3D11DeviceContextOMSetRenderTargets, 0, 0, 0)
		if !srcValid.Eq(rawBoxPx) {
			comCall2(ctx, vtblID3D11DeviceContextClearRenderTargetView, captureRT.rtv, uintptr(unsafe.Pointer(&r.clearZero[0])))
		}
		if !srcValid.Empty() {
			r.copySubresourceRect(captureRT.tex, tv.tex, srcValid, srcValid.Min.X-rawBoxPx.Min.X, srcValid.Min.Y-rawBoxPx.Min.Y)
		}
		st.boundSRV = 0
		if err := r.bindTargetView(tv, st.needStencil && tv.dsv != 0, st); err != nil {
			return nil, err
		}
		return captureRT, nil
	}

	halo := max(int(math.Ceil(float64(radiusPx)))*2, 4<<uint(levels)) + 4
	blurROI := image.Rect(rawBoxPx.Min.X-halo, rawBoxPx.Min.Y-halo, rawBoxPx.Max.X+halo, rawBoxPx.Max.Y+halo).Intersect(tvFull)
	if blurROI.Empty() || srcValid.Empty() {
		comCall2(ctx, vtblID3D11DeviceContextClearRenderTargetView, captureRT.rtv, uintptr(unsafe.Pointer(&r.clearZero[0])))
		if err := r.bindTargetView(tv, st.needStencil && tv.dsv != 0, st); err != nil {
			return nil, err
		}
		return captureRT, nil
	}

	var mips *[blurPyramidLevels]blurMip
	if tv.w == r.width && tv.h == r.height {
		if err := r.ensureBlurPyramid(levels); err != nil {
			return nil, err
		}
		mips = &r.blurMips
	} else {
		if err := r.ensureElemBlurPyramid(levels, tv.w, tv.h); err != nil {
			return nil, err
		}
		mips = &r.elemBlurMips
	}

	srcSRV := tv.srv
	blurSrcValid := tvFull
	comCall3(ctx, vtblID3D11DeviceContextOMSetRenderTargets, 0, 0, 0)
	if srcSRV == 0 {
		if err := r.ensureBlurSourceCopy(); err != nil {
			return nil, err
		}
		snapPad := max(halo, (4*levels+4)*2+8)
		copyROI := blurROI.Inset(-snapPad).Intersect(tvFull)
		if copyROI == tvFull {
			comCall2(ctx, vtblID3D11DeviceContextCopyResource, r.blurSrcTex, tv.tex)
		} else {
			r.copySubresourceRect(r.blurSrcTex, tv.tex, copyROI, copyROI.Min.X, copyROI.Min.Y)
		}
		srcSRV = r.blurSrcSRV
		blurSrcValid = copyROI
	}

	slabs := r.activeSlabs(st)
	if err := r.encodeBlurDownUp(slabs, mips, levels, blurROI, blurSrcValid, srcSRV, tv.w, tv.h, stats); err != nil {
		return nil, err
	}
	tmpRT, err := r.acquireBackdropPoolRT(tv.w, tv.h, false)
	if err != nil {
		return nil, err
	}
	if levels == 1 {
		comCall3(ctx, vtblID3D11DeviceContextPSSetShader, r.dev.psBlurUpsample, 0, 0)
	}
	m0 := mips[0]
	m0Valid := scaleBlurROI(blurROI, 1, m0.w, m0.h, 4*levels+4)
	r.bu = BlurUniforms{
		BoundsPx: clampedUVRect(m0Valid, m0.w, m0.h),
		TexelX:   0.5 / float32(m0.w),
		TexelY:   0.5 / float32(m0.h),
	}
	if err := r.runFullscreenFilterPass(slabs, tmpRT.rtv, tv.w, tv.h, rectToD3D11(srcValid), m0.srv); err != nil {
		tmpRT.inUse = false
		return nil, err
	}
	stats.BlurPasses++

	comCall3(ctx, vtblID3D11DeviceContextOMSetRenderTargets, 0, 0, 0)
	r.nullSRV = 0
	comCall3(ctx, vtblID3D11DeviceContextPSSetShaderResources, 5, 1, uintptr(unsafe.Pointer(&r.nullSRV)))
	if !srcValid.Eq(rawBoxPx) {
		comCall2(ctx, vtblID3D11DeviceContextClearRenderTargetView, captureRT.rtv, uintptr(unsafe.Pointer(&r.clearZero[0])))
	}
	r.copySubresourceRect(captureRT.tex, tmpRT.tex, srcValid, srcValid.Min.X-rawBoxPx.Min.X, srcValid.Min.Y-rawBoxPx.Min.Y)
	tmpRT.inUse = false

	if r.dev.d3dCtx1 != 0 {
		for lvl := 0; lvl < levels; lvl++ {
			if mips[lvl].rtv != 0 {
				comCall1(r.dev.d3dCtx1, vtblID3D11DeviceContext1DiscardView, mips[lvl].rtv)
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
	if err := r.bindTargetView(tv, st.needStencil && tv.dsv != 0, st); err != nil {
		return nil, err
	}
	return captureRT, nil
}

func scaleBlurROI(roi image.Rectangle, shift, mipW, mipH, padMip int) image.Rectangle {
	roundMask := (1 << uint(shift)) - 1
	l := max((roi.Min.X>>uint(shift))-padMip, 0)
	t := max((roi.Min.Y>>uint(shift))-padMip, 0)
	r := min(((roi.Max.X+roundMask)>>uint(shift))+padMip, mipW)
	b := min(((roi.Max.Y+roundMask)>>uint(shift))+padMip, mipH)
	if r <= l {
		r = min(l+1, mipW)
	}
	if b <= t {
		b = min(t+1, mipH)
	}
	return image.Rect(l, t, r, b)
}

func (r *Renderer) runFullscreenFilterPass(slabs *slabStore, dstRTV uintptr, dstW, dstH int, sc D3D11_RECT, srcSRV uintptr) error {
	ctx := r.dev.d3dCtx
	if err := slabs.blurCB.update(r.dev, unsafe.Pointer(&r.bu), uint32(unsafe.Sizeof(r.bu))); err != nil {
		return err
	}
	r.nullSRV = 0
	comCall3(ctx, vtblID3D11DeviceContextPSSetShaderResources, 5, 1, uintptr(unsafe.Pointer(&r.nullSRV)))
	r.rtvScratch = dstRTV
	comCall3(ctx, vtblID3D11DeviceContextOMSetRenderTargets, 1, uintptr(unsafe.Pointer(&r.rtvScratch)), 0)

	r.vpScratch = D3D11_VIEWPORT{Width: float32(dstW), Height: float32(dstH), MaxDepth: 1}
	r.scissorScratch = sc
	comCall2(ctx, vtblID3D11DeviceContextRSSetViewports, 1, uintptr(unsafe.Pointer(&r.vpScratch)))
	comCall2(ctx, vtblID3D11DeviceContextRSSetScissorRects, 1, uintptr(unsafe.Pointer(&r.scissorScratch)))

	r.srvScratch = srcSRV
	comCall3(ctx, vtblID3D11DeviceContextPSSetShaderResources, 5, 1, uintptr(unsafe.Pointer(&r.srvScratch)))
	comCall2(ctx, vtblID3D11DeviceContextDraw, 3, 0)
	return nil
}
