//go:build darwin

package metal

import (
	"fmt"
	"runtime"
	"unsafe"

	"github.com/ekesti/etch/gfx/scene"
)

type psoKind uint8

const (
	psoRectShadow psoKind = iota
	psoRectShadowIndexed
	psoSDFRich
	psoSDFRichIndexed
	psoSolidOpaque
	psoSolidOpaqueIndexed
	psoGlyphMask
	psoGlyphMaskIndexed
	psoGlyphMaskBindless
	psoGlyphMaskBindlessIndexed
	psoUIBatch
	psoUIBatchIndexed
	psoUIBatchBindless
	psoUIBatchBindlessIndexed
	psoGlyphColor
	psoGlyphColorIndexed
	psoGlyphColorBindless
	psoGlyphColorBindlessIndexed
	psoGlyphSubpixel
	psoImage
	psoImageIndexed
	psoImageYCbCr
	psoImageBindless
	psoImageBindlessIndexed
	psoClipMask
	psoCurve
	psoCurveIndexed
	psoClear
	psoBlurDown
	psoBlurUp
	psoCopyROI
	psoBackdropComposite
	psoPassComposite
	psoPassBlend
	psoPassBlendFBFetch
	psoStencilWrite
	psoKindSentinel
)

const psoKindCount = int(psoKindSentinel)

type psoKey struct {
	kind       psoKind
	colorFmt   uint64
	depthFmt   uint64
	stencilFmt uint64
	hasClip    bool
}

type psoBlendMode uint8

const (
	blendNone psoBlendMode = iota
	blendPremul
	blendDualSourceColor
	blendDualSourceAlpha
)

func (d *Device) createSampler(filter, mipFilter uint64) id {
	desc := msg0(msg0(id(clsMTLSamplerDescriptor), selAlloc), selInit)
	defer releaseObj(desc)
	msg1(desc, selSetMinFilter, uintptr(filter))
	msg1(desc, selSetMagFilter, uintptr(filter))
	if mipFilter != 0 {
		msg1(desc, selSetMipFilter, uintptr(mipFilter))
	}
	msg1(desc, selSetSAddressMode, uintptr(mtlSamplerAddressModeClampToEdge))
	msg1(desc, selSetTAddressMode, uintptr(mtlSamplerAddressModeClampToEdge))
	return msg1(d.mtlDev, selNewSamplerStateWithDesc, uintptr(desc))
}

func (d *Device) createDepthStencilState(stencilEnabled, writePass bool, depthCompare uint64, depthWrite bool) id {
	desc := msg0(msg0(id(clsMTLDepthStencilDescriptor), selAlloc), selInit)
	defer releaseObj(desc)
	msg1(desc, selSetDepthCompareFunction, uintptr(depthCompare))
	var dw uintptr
	if depthWrite {
		dw = 1
	}
	msg1(desc, selSetDepthWriteEnabled, dw)
	if stencilEnabled {
		st := msg0(msg0(id(clsMTLStencilDescriptor), selAlloc), selInit)
		defer releaseObj(st)
		if writePass {
			msg1(st, selSetStencilCompareFunction, uintptr(mtlCompareFunctionAlways))
			msg1(st, selSetStencilFailureOperation, uintptr(mtlStencilOperationKeep))
			msg1(st, selSetDepthFailureOperation, uintptr(mtlStencilOperationKeep))
			msg1(st, selSetDepthStencilPassOperation, uintptr(mtlStencilOperationReplace))
		} else {
			msg1(st, selSetStencilCompareFunction, uintptr(mtlCompareFunctionEqual))
			msg1(st, selSetStencilFailureOperation, uintptr(mtlStencilOperationKeep))
			msg1(st, selSetDepthFailureOperation, uintptr(mtlStencilOperationKeep))
			msg1(st, selSetDepthStencilPassOperation, uintptr(mtlStencilOperationKeep))
		}
		msg1(st, selSetReadMask, 0xFF)
		msg1(st, selSetWriteMask, 0xFF)
		msg1(desc, selSetFrontFaceStencil, uintptr(st))
		msg1(desc, selSetBackFaceStencil, uintptr(st))
	}
	return msg1(d.mtlDev, selNewDepthStencilStateWithDesc, uintptr(desc))
}

func psoKindForClass(c scene.ShaderClass) psoKind {
	switch c {
	case scene.ShaderSDFRich:
		return psoSDFRich
	case scene.ShaderGlyphMask:
		return psoGlyphMask
	case scene.ShaderGlyphColor:
		return psoGlyphColor
	case scene.ShaderGlyphSubpixel:
		return psoGlyphSubpixel
	case scene.ShaderImage:
		return psoImage
	case scene.ShaderBackdropBlur:
		return psoBackdropComposite
	case scene.ShaderClipMask:
		return psoClipMask
	case scene.ShaderCurve:
		return psoCurve
	default:
		return psoRectShadow
	}
}

func (d *Device) pipelineForClass(c scene.ShaderClass, colorFmt, stencilFmt uint64) (id, error) {
	return d.pipeline(psoKindForClass(c), colorFmt, stencilFmt)
}

func fastPSOIndices(kind psoKind, colorFmt, depthFmt, stencilFmt uint64) (cfIdx, dsIdx, kIdx int, ok bool) {
	if int(kind) >= psoKindCount {
		return 0, 0, 0, false
	}
	switch colorFmt {
	case mtlPixelFormatBGRA8Unorm:
		cfIdx = 0
	case mtlPixelFormatRGBA8Unorm:
		cfIdx = 1
	case mtlPixelFormatRGBA16Float:
		cfIdx = 2
	default:
		return 0, 0, 0, false
	}
	switch {
	case depthFmt == 0 && stencilFmt == 0:
		dsIdx = 0
	case depthFmt == 0 && stencilFmt == mtlPixelFormatStencil8:
		dsIdx = 1
	case depthFmt == mtlPixelFormatDepth32FloatStencil8 && stencilFmt == 0:
		dsIdx = 2
	case depthFmt == mtlPixelFormatDepth32FloatStencil8 && stencilFmt == mtlPixelFormatDepth32FloatStencil8:
		dsIdx = 3
	default:
		return 0, 0, 0, false
	}
	return cfIdx, dsIdx, int(kind), true
}

func dsFormats(hasStencil, hasDepth bool) (dsIdx int, depthFmt, stencilFmt uint64) {
	if hasDepth {
		if hasStencil {
			return 3, mtlPixelFormatDepth32FloatStencil8, mtlPixelFormatDepth32FloatStencil8
		}
		return 2, mtlPixelFormatDepth32FloatStencil8, 0
	}
	if hasStencil {
		return 1, 0, mtlPixelFormatStencil8
	}
	return 0, 0, 0
}

func usesClipSpecialization(kind psoKind) bool {
	switch kind {
	case psoRectShadow, psoRectShadowIndexed,
		psoSDFRich, psoSDFRichIndexed,
		psoGlyphMask, psoGlyphMaskIndexed, psoGlyphMaskBindless, psoGlyphMaskBindlessIndexed,
		psoUIBatch, psoUIBatchIndexed, psoUIBatchBindless, psoUIBatchBindlessIndexed,
		psoGlyphColor, psoGlyphColorIndexed, psoGlyphColorBindless, psoGlyphColorBindlessIndexed,
		psoGlyphSubpixel,
		psoImage, psoImageIndexed, psoImageYCbCr, psoImageBindless, psoImageBindlessIndexed,
		psoClipMask, psoCurve, psoCurveIndexed:
		return true
	default:
		return false
	}
}

func (d *Device) pipeline(kind psoKind, colorFmt, stencilFmt uint64) (id, error) {
	return d.pipelineDepthClip(kind, colorFmt, 0, stencilFmt, true)
}

func (d *Device) pipelineDepthClip(kind psoKind, colorFmt, depthFmt, stencilFmt uint64, hasClip bool) (id, error) {
	if !usesClipSpecialization(kind) {
		hasClip = false
	}
	clipIdx := 0
	if hasClip {
		clipIdx = 1
	}
	cfIdx, dsIdx, kIdx, fastOK := fastPSOIndices(kind, colorFmt, depthFmt, stencilFmt)
	if fastOK {
		if pso := id(d.psoFast[cfIdx][dsIdx][clipIdx][kIdx].Load()); pso != 0 {
			return pso, nil
		}
	}

	key := psoKey{kind: kind, colorFmt: colorFmt, depthFmt: depthFmt, stencilFmt: stencilFmt, hasClip: hasClip}
	d.psoMu.RLock()
	pso, ok := d.psos[key]
	d.psoMu.RUnlock()
	if ok {
		if fastOK {
			d.psoFast[cfIdx][dsIdx][clipIdx][kIdx].Store(uintptr(pso))
		}
		return pso, nil
	}

	d.psoMu.Lock()
	defer d.psoMu.Unlock()
	if pso, ok = d.psos[key]; ok {
		if fastOK {
			d.psoFast[cfIdx][dsIdx][clipIdx][kIdx].Store(uintptr(pso))
		}
		return pso, nil
	}

	runtime.LockOSThread()
	pool := poolPush()
	defer runtime.UnlockOSThread()
	defer poolPop(pool)

	vsName, fsName, blendMode, colorMask := psoShaderSpec(kind)
	vs := d.funcs[vsName]
	var fs id
	if usesClipSpecialization(kind) {
		fs = d.funcsClip[clipIdx][fsName]
	} else {
		fs = d.funcs[fsName]
	}
	if vs == 0 || fs == 0 {
		return 0, fmt.Errorf("metal: missing shader pair (%s, %s clip=%v)", vsName, fsName, hasClip)
	}

	desc := msg0(msg0(id(clsMTLRenderPipelineDescriptor), selAlloc), selInit)
	defer releaseObj(desc)

	msg1(desc, selSetVertexFunction, uintptr(vs))
	msg1(desc, selSetFragmentFunction, uintptr(fs))
	if depthFmt != 0 {
		msg1(desc, selSetDepthAttachmentPixelFormat, uintptr(depthFmt))
	}
	if stencilFmt != 0 {
		msg1(desc, selSetStencilAttachmentPixelFormat, uintptr(stencilFmt))
	}

	caArr := msg0(desc, selColorAttachments)
	ca0 := msg1(caArr, selObjectAtIndexedSubscript, 0)
	msg1(ca0, selSetPixelFormat, uintptr(colorFmt))
	msg1(ca0, selSetWriteMask, uintptr(colorMask))

	if blendMode != blendNone {
		dstRGB := mtlBlendFactorOneMinusSourceAlpha
		dstA := mtlBlendFactorOneMinusSourceAlpha
		switch blendMode {
		case blendDualSourceColor:
			dstRGB = mtlBlendFactorOneMinusSource1Color
			dstA = mtlBlendFactorOneMinusSource1Alpha
		case blendDualSourceAlpha:
			dstRGB = mtlBlendFactorOneMinusSource1Alpha
			dstA = mtlBlendFactorOneMinusSource1Alpha
		}
		msg1(ca0, selSetBlendingEnabled, 1)
		msg1(ca0, selSetRgbBlendOperation, uintptr(mtlBlendOperationAdd))
		msg1(ca0, selSetAlphaBlendOperation, uintptr(mtlBlendOperationAdd))
		msg1(ca0, selSetSourceRGBBlendFactor, uintptr(mtlBlendFactorOne))
		msg1(ca0, selSetDestinationRGBBlendFactor, uintptr(dstRGB))
		msg1(ca0, selSetSourceAlphaBlendFactor, uintptr(mtlBlendFactorOne))
		msg1(ca0, selSetDestinationAlphaBlendFactor, uintptr(dstA))
	} else {
		msg1(ca0, selSetBlendingEnabled, 0)
	}

	var errObj id
	pso = msg2(d.mtlDev, selNewRenderPipelineStateWithDescError, uintptr(desc), uintptr(unsafe.Pointer(&errObj)))
	if pso == 0 {
		return 0, fmt.Errorf("metal: newRenderPipelineState (%s/%s fmt=%d): %s", vsName, fsName, colorFmt, nsErrorMessage(errObj))
	}
	d.psos[key] = pso
	if fastOK {
		d.psoFast[cfIdx][dsIdx][clipIdx][kIdx].Store(uintptr(pso))
	}
	return pso, nil
}

func psoShaderSpec(kind psoKind) (vs, fs string, blend psoBlendMode, colorMask uint64) {
	switch kind {
	case psoRectShadow:
		return "vs_sdf_fast", "fs_sdf", blendPremul, mtlColorWriteMaskAll
	case psoRectShadowIndexed:
		return "vs_sdf_fast_indexed", "fs_sdf", blendPremul, mtlColorWriteMaskAll
	case psoSDFRich:
		return "vs_sdf", "fs_sdf_rich", blendPremul, mtlColorWriteMaskAll
	case psoSDFRichIndexed:
		return "vs_sdf_indexed", "fs_sdf_rich", blendPremul, mtlColorWriteMaskAll
	case psoSolidOpaque:
		return "vs_solid_opaque", "fs_solid_opaque", blendNone, mtlColorWriteMaskAll
	case psoSolidOpaqueIndexed:
		return "vs_solid_opaque_indexed", "fs_solid_opaque", blendNone, mtlColorWriteMaskAll
	case psoGlyphMask:
		return "vs_quad", "fs_glyph_mask", blendPremul, mtlColorWriteMaskAll
	case psoGlyphMaskIndexed:
		return "vs_quad_indexed", "fs_glyph_mask", blendPremul, mtlColorWriteMaskAll
	case psoGlyphMaskBindless:
		return "vs_quad", "fs_glyph_mask_bindless", blendPremul, mtlColorWriteMaskAll
	case psoGlyphMaskBindlessIndexed:
		return "vs_quad_indexed", "fs_glyph_mask_bindless", blendPremul, mtlColorWriteMaskAll
	case psoUIBatch:
		return "vs_ui_batch", "fs_ui_batch", blendPremul, mtlColorWriteMaskAll
	case psoUIBatchIndexed:
		return "vs_ui_batch_indexed", "fs_ui_batch", blendPremul, mtlColorWriteMaskAll
	case psoUIBatchBindless:
		return "vs_ui_batch", "fs_ui_batch_bindless", blendPremul, mtlColorWriteMaskAll
	case psoUIBatchBindlessIndexed:
		return "vs_ui_batch_indexed", "fs_ui_batch_bindless", blendPremul, mtlColorWriteMaskAll
	case psoGlyphColor:
		return "vs_quad", "fs_glyph_color", blendPremul, mtlColorWriteMaskAll
	case psoGlyphColorIndexed:
		return "vs_quad_indexed", "fs_glyph_color", blendPremul, mtlColorWriteMaskAll
	case psoGlyphColorBindless:
		return "vs_quad", "fs_glyph_color_bindless", blendPremul, mtlColorWriteMaskAll
	case psoGlyphColorBindlessIndexed:
		return "vs_quad_indexed", "fs_glyph_color_bindless", blendPremul, mtlColorWriteMaskAll
	case psoGlyphSubpixel:
		return "vs_quad", "fs_glyph_subpixel", blendDualSourceColor, mtlColorWriteMaskAll
	case psoImage:
		return "vs_quad", "fs_image", blendPremul, mtlColorWriteMaskAll
	case psoImageIndexed:
		return "vs_quad_indexed", "fs_image", blendPremul, mtlColorWriteMaskAll
	case psoImageYCbCr:
		return "vs_quad", "fs_image_ycbcr", blendPremul, mtlColorWriteMaskAll
	case psoImageBindless:
		return "vs_quad", "fs_image_bindless", blendPremul, mtlColorWriteMaskAll
	case psoImageBindlessIndexed:
		return "vs_quad_indexed", "fs_image_bindless", blendPremul, mtlColorWriteMaskAll
	case psoClipMask:
		return "vs_quad", "fs_clip_mask", blendPremul, mtlColorWriteMaskAll
	case psoCurve:
		return "vs_curve", "fs_curve", blendPremul, mtlColorWriteMaskAll
	case psoCurveIndexed:
		return "vs_curve_indexed", "fs_curve", blendPremul, mtlColorWriteMaskAll
	case psoClear:
		return "vs_fullscreen", "fs_clear", blendNone, mtlColorWriteMaskAll
	case psoBlurDown:
		return "vs_fullscreen", "fs_blur_downsample", blendNone, mtlColorWriteMaskAll
	case psoBlurUp:
		return "vs_fullscreen", "fs_blur_upsample", blendNone, mtlColorWriteMaskAll
	case psoCopyROI:
		return "vs_fullscreen", "fs_copy_roi", blendNone, mtlColorWriteMaskAll
	case psoBackdropComposite:
		return "vs_fullscreen", "fs_backdrop_composite", blendDualSourceAlpha, mtlColorWriteMaskAll
	case psoPassComposite:
		return "vs_fullscreen", "fs_pass_composite", blendPremul, mtlColorWriteMaskAll
	case psoPassBlend:
		return "vs_fullscreen", "fs_pass_blend", blendNone, mtlColorWriteMaskAll
	case psoPassBlendFBFetch:
		return "vs_fullscreen", "fs_pass_blend_fbfetch", blendNone, mtlColorWriteMaskAll
	case psoStencilWrite:
		return "vs_sdf", "fs_stencil_write", blendNone, mtlColorWriteMaskNone
	default:
		return "vs_sdf_fast", "fs_sdf", blendPremul, mtlColorWriteMaskAll
	}
}

func (r *Renderer) pipeline(kind psoKind, hasStencil bool) (id, error) {
	return r.pipelineDepthClip(kind, hasStencil, false, true)
}

func (r *Renderer) pipelineDepth(kind psoKind, hasStencil, hasDepth bool) (id, error) {
	return r.pipelineDepthClip(kind, hasStencil, hasDepth, true)
}

func (r *Renderer) pipelineDepthClip(kind psoKind, hasStencil, hasDepth, hasClip bool) (id, error) {
	if !usesClipSpecialization(kind) {
		hasClip = false
	}
	clipIdx := 0
	if hasClip {
		clipIdx = 1
	}
	dsIdx, depthFmt, stencilFmt := dsFormats(hasStencil, hasDepth)
	if int(kind) < psoKindCount {
		if pso := r.localPSOs[dsIdx][clipIdx][kind]; pso != 0 {
			return pso, nil
		}
	}
	pso, err := r.dev.pipelineDepthClip(kind, r.pixelFmt, depthFmt, stencilFmt, hasClip)
	if err == nil && int(kind) < psoKindCount {
		r.localPSOs[dsIdx][clipIdx][kind] = pso
	}
	return pso, err
}

func (r *Renderer) ensureMainRPD() {
	if r.mainRPD != 0 {
		return
	}
	rpd := msg0(msg0(id(clsMTLRenderPassDescriptor), selAlloc), selInit)
	ca := msg1(msg0(rpd, selColorAttachments), selObjectAtIndexedSubscript, 0)
	msg1(ca, selSetStoreAction, uintptr(mtlStoreActionStore))
	setClearColor(ca, 0, 0, 0, 0)

	da := msg0(rpd, selDepthAttachment)
	msg1(da, selSetLoadAction, uintptr(mtlLoadActionClear))
	msg1(da, selSetStoreAction, uintptr(mtlStoreActionDontCare))
	setClearDepth(da, 1.0)

	sa := msg0(rpd, selStencilAttachment)
	msg1(sa, selSetLoadAction, uintptr(mtlLoadActionClear))
	msg1(sa, selSetStoreAction, uintptr(mtlStoreActionDontCare))
	msg1(sa, selSetClearStencil, 0)

	r.mainRPD = rpd
	r.mainColorAtt = ca
	r.mainDepthAtt = da
	r.mainStencilAtt = sa
	r.mainColorLoad = ^uint64(0)
}

func (r *Renderer) ensureBlurRPD() {
	if r.blurRPD != 0 {
		return
	}
	rpd := msg0(msg0(id(clsMTLRenderPassDescriptor), selAlloc), selInit)
	ca := msg1(msg0(rpd, selColorAttachments), selObjectAtIndexedSubscript, 0)
	msg1(ca, selSetLoadAction, uintptr(mtlLoadActionDontCare))
	msg1(ca, selSetStoreAction, uintptr(mtlStoreActionStore))

	r.blurRPD = rpd
	r.blurColorAtt = ca
}

func (r *Renderer) beginRenderPass(cmd, colorTex id, w, h int, colorLoad uint64, stencilTex, depthTex id) id {
	r.ensureMainRPD()
	if colorTex != r.mainColorTex {
		msg1(r.mainColorAtt, selSetTexture, uintptr(colorTex))
		r.mainColorTex = colorTex
	}
	if colorLoad != r.mainColorLoad {
		msg1(r.mainColorAtt, selSetLoadAction, uintptr(colorLoad))
		r.mainColorLoad = colorLoad
	}
	if depthTex != r.mainDepthTex {
		msg1(r.mainDepthAtt, selSetTexture, uintptr(depthTex))
		r.mainDepthTex = depthTex
	}
	if stencilTex != r.mainStencilTex {
		msg1(r.mainStencilAtt, selSetTexture, uintptr(stencilTex))
		r.mainStencilTex = stencilTex
	}

	enc := msg1(cmd, selRenderCommandEncoderWithDesc, uintptr(r.mainRPD))
	if enc != 0 {
		setViewport(enc, mtlViewport{
			OriginX: 0, OriginY: 0,
			Width: float64(w), Height: float64(h),
			ZNear: 0, ZFar: 1,
		})
	}
	return enc
}

func (r *Renderer) ensureStencilAttachment() {
	if r.stencilTex == 0 && r.width > 0 && r.height > 0 {
		r.stencilTex = createMemorylessTexture2D(r.dev.mtlDev, mtlPixelFormatStencil8, r.width, r.height)
	}
}

func (r *Renderer) ensureDepthStencilAttachment() {
	if r.depthStencilTex == 0 && r.width > 0 && r.height > 0 {
		r.depthStencilTex = createMemorylessTexture2D(r.dev.mtlDev, mtlPixelFormatDepth32FloatStencil8, r.width, r.height)
	}
}

func (r *Renderer) clearPassDescriptorTextures() {
	if r.mainColorAtt != 0 && r.mainColorTex != 0 {
		msg1(r.mainColorAtt, selSetTexture, 0)
		r.mainColorTex = 0
	}
	if r.mainDepthAtt != 0 && r.mainDepthTex != 0 {
		msg1(r.mainDepthAtt, selSetTexture, 0)
		r.mainDepthTex = 0
	}
	if r.mainStencilAtt != 0 && r.mainStencilTex != 0 {
		msg1(r.mainStencilAtt, selSetTexture, 0)
		r.mainStencilTex = 0
	}
	if r.blurColorAtt != 0 && r.blurColorTex != 0 {
		msg1(r.blurColorAtt, selSetTexture, 0)
		r.blurColorTex = 0
	}
}
