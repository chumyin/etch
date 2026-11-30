//go:build darwin && arm64

package metal

import (
	"runtime"
	"unsafe"

	"github.com/ebitengine/purego"
)

var (
	fnSetDrawableSize func(obj, sel uintptr, w, h float64)
)

func init() {
	// CGSize is a 2x float64 HFA on arm64 (d0, d1).
	purego.RegisterFunc(&fnSetDrawableSize, msgSendAddr)
}

func setLayerDrawableSize(layer id, w, h float64) {
	fnSetDrawableSize(uintptr(layer), uintptr(selSetDrawableSize), w, h)
}

func (c *callScratch) setViewport(enc id, vp mtlViewport) {
	c.viewport = vp
	c.args[0] = uintptr(enc)
	c.args[1] = uintptr(selSetViewport)
	c.args[2] = uintptr(unsafe.Pointer(&c.viewport))
	purego.SyscallN(msgSendAddr, c.args[:3]...)
}

func (c *callScratch) setScissor(enc id, sc mtlScissorRect) {
	c.scissor = sc
	c.args[0] = uintptr(enc)
	c.args[1] = uintptr(selSetScissorRect)
	c.args[2] = uintptr(unsafe.Pointer(&c.scissor))
	purego.SyscallN(msgSendAddr, c.args[:3]...)
}

func (c *callScratch) blitCopyBufferToTexture(blit, srcBuf id, srcOff, srcBPR, srcBPI uint64, sz mtlSize, dstTex id, dstSlice, dstLevel uint64, origin mtlOrigin) {
	c.size = sz
	c.origin = origin
	c.args[0] = uintptr(blit)
	c.args[1] = uintptr(selCopyFromBufferToTexture)
	c.args[2] = uintptr(srcBuf)
	c.args[3] = uintptr(srcOff)
	c.args[4] = uintptr(srcBPR)
	c.args[5] = uintptr(srcBPI)
	c.args[6] = uintptr(unsafe.Pointer(&c.size))
	c.args[7] = uintptr(dstTex)
	c.args[8] = uintptr(dstSlice)
	c.args[9] = uintptr(dstLevel)
	c.args[10] = uintptr(unsafe.Pointer(&c.origin))
	purego.SyscallN(msgSendAddr, c.args[:11]...)
}

func (c *callScratch) blitCopyTextureToBuffer(blit, srcTex id, srcSlice, srcLevel uint64, origin mtlOrigin, sz mtlSize, dstBuf id, dstOff, dstBPR, dstBPI uint64) {
	c.origin = origin
	c.size = sz
	c.args[0] = uintptr(blit)
	c.args[1] = uintptr(selCopyFromTextureToBuffer)
	c.args[2] = uintptr(srcTex)
	c.args[3] = uintptr(srcSlice)
	c.args[4] = uintptr(srcLevel)
	c.args[5] = uintptr(unsafe.Pointer(&c.origin))
	c.args[6] = uintptr(unsafe.Pointer(&c.size))
	c.args[7] = uintptr(dstBuf)
	c.args[8] = uintptr(dstOff)
	c.args[9] = uintptr(dstBPR)
	c.args[10] = uintptr(dstBPI)
	purego.SyscallN(msgSendAddr, c.args[:11]...)
}

func setRenderViewport(enc id, vp mtlViewport) {
	// MTLViewport is 48B (> 16B, 6 doubles > 4 HFA limit): passed by pointer on AAPCS64.
	purego.SyscallN(msgSendAddr, uintptr(enc), uintptr(selSetViewport), uintptr(unsafe.Pointer(&vp)))
	runtime.KeepAlive(vp)
}

func setRenderScissor(enc id, sc mtlScissorRect) {
	// MTLScissorRect is 32B (> 16B non-HFA): passed by pointer on AAPCS64.
	purego.SyscallN(msgSendAddr, uintptr(enc), uintptr(selSetScissorRect), uintptr(unsafe.Pointer(&sc)))
	runtime.KeepAlive(sc)
}

func texReplaceRegion(tex id, reg mtlRegion, level uint64, bytes unsafe.Pointer, bpr uint64) {
	// MTLRegion is 48B (> 16B non-HFA): passed by pointer in x2.
	purego.SyscallN(
		msgSendAddr,
		uintptr(tex),
		uintptr(selReplaceRegionMipmapBytesBPR),
		uintptr(unsafe.Pointer(&reg)),
		uintptr(level),
		uintptr(bytes),
		uintptr(bpr),
	)
	runtime.KeepAlive(reg)
}

func texGetBytes(tex id, dst unsafe.Pointer, bpr uint64, reg mtlRegion, level uint64) {
	purego.SyscallN(
		msgSendAddr,
		uintptr(tex),
		uintptr(selGetBytesFromRegionMipmap),
		uintptr(dst),
		uintptr(bpr),
		uintptr(unsafe.Pointer(&reg)),
		uintptr(level),
	)
	runtime.KeepAlive(reg)
}

func blitCopyBufferToTexture(blit, srcBuf id, srcOff, srcBPR, srcBPI uint64, sz mtlSize, dstTex id, dstSlice, dstLevel uint64, origin mtlOrigin) {
	purego.SyscallN(
		msgSendAddr,
		uintptr(blit),
		uintptr(selCopyFromBufferToTexture),
		uintptr(srcBuf),
		uintptr(srcOff),
		uintptr(srcBPR),
		uintptr(srcBPI),
		uintptr(unsafe.Pointer(&sz)),
		uintptr(dstTex),
		uintptr(dstSlice),
		uintptr(dstLevel),
		uintptr(unsafe.Pointer(&origin)),
	)
	runtime.KeepAlive(sz)
	runtime.KeepAlive(origin)
}

func blitCopyTextureToBuffer(blit, srcTex id, srcSlice, srcLevel uint64, origin mtlOrigin, sz mtlSize, dstBuf id, dstOff, dstBPR, dstBPI uint64) {
	purego.SyscallN(
		msgSendAddr,
		uintptr(blit),
		uintptr(selCopyFromTextureToBuffer),
		uintptr(srcTex),
		uintptr(srcSlice),
		uintptr(srcLevel),
		uintptr(unsafe.Pointer(&origin)),
		uintptr(unsafe.Pointer(&sz)),
		uintptr(dstBuf),
		uintptr(dstOff),
		uintptr(dstBPR),
		uintptr(dstBPI),
	)
	runtime.KeepAlive(origin)
	runtime.KeepAlive(sz)
}
