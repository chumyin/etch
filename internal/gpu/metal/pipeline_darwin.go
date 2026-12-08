//go:build darwin

package metal

import (
	"fmt"
	"runtime"
	"unsafe"

	"github.com/ekesti/etch/gfx/scene"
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
}
