//go:build darwin && arm64

package metal

import (
	"runtime"
	"unsafe"

	"github.com/ebitengine/purego"
)

var (
	fnSetDrawableSize func(obj, sel uintptr, w, h float64)
	fnSetClearColor   func(obj, sel uintptr, r, g, b, a float64)
	fnSetClearDepth   func(obj, sel uintptr, d float64)
)

func init() {
	// CGSize (2x float64) and MTLClearColor (4x float64) are HFAs on arm64 (d0..d3).
	purego.RegisterFunc(&fnSetDrawableSize, msgSendAddr)
	purego.RegisterFunc(&fnSetClearColor, msgSendAddr)
	purego.RegisterFunc(&fnSetClearDepth, msgSendAddr)
}

func setLayerDrawableSize(layer id, w, h float64) {
	fnSetDrawableSize(uintptr(layer), uintptr(selSetDrawableSize), w, h)
}

func (c *callScratch) setClearColor(att id, r, g, b, a float64) {
	fnSetClearColor(uintptr(att), uintptr(selSetClearColor), r, g, b, a)
}

func (c *callScratch) setClearDepth(att id, d float64) {
	fnSetClearDepth(uintptr(att), uintptr(selSetClearDepth), d)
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

func (c *callScratch) dispatchThreadgroups(ce id, grid, tg mtlSize) {
	c.size = grid
	c.size2 = tg
	c.args[0] = uintptr(ce)
	c.args[1] = uintptr(selDispatchThreadgroups)
	c.args[2] = uintptr(unsafe.Pointer(&c.size))
	c.args[3] = uintptr(unsafe.Pointer(&c.size2))
	purego.SyscallN(msgSendAddr, c.args[:4]...)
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

func (c *callScratch) blitCopyTextureToTexture(blit, srcTex id, srcOrigin mtlOrigin, sz mtlSize, dstTex id, dstOrigin mtlOrigin) {
	c.origin = srcOrigin
	c.size = sz
	c.dstOrigin = dstOrigin
	c.args[0] = uintptr(blit)
	c.args[1] = uintptr(selCopyFromTextureToTexture)
	c.args[2] = uintptr(srcTex)
	c.args[3] = 0
	c.args[4] = 0
	c.args[5] = uintptr(unsafe.Pointer(&c.origin))
	c.args[6] = uintptr(unsafe.Pointer(&c.size))
	c.args[7] = uintptr(dstTex)
	c.args[8] = 0
	c.args[9] = 0
	c.args[10] = uintptr(unsafe.Pointer(&c.dstOrigin))
	purego.SyscallN(msgSendAddr, c.args[:11]...)
}

func (c *callScratch) texReplaceRegion(tex id, reg mtlRegion, level uint64, bytes unsafe.Pointer, bpr uint64) {
	c.region = reg
	c.args[0] = uintptr(tex)
	c.args[1] = uintptr(selReplaceRegionMipmapBytesBPR)
	c.args[2] = uintptr(unsafe.Pointer(&c.region))
	c.args[3] = uintptr(level)
	c.args[4] = uintptr(bytes)
	c.args[5] = uintptr(bpr)
	purego.SyscallN(msgSendAddr, c.args[:6]...)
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
