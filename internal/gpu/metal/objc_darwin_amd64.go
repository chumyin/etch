//go:build darwin && amd64

package metal

import (
	"unsafe"

	"github.com/ebitengine/purego"
)

var (
	fnSetDrawableSize          func(obj, sel uintptr, sz cgSize)
	fnSetViewport              func(obj, sel uintptr, vp mtlViewport)
	fnSetScissorRect           func(obj, sel uintptr, sc mtlScissorRect)
	fnTexReplaceRegion         func(tex, sel uintptr, reg mtlRegion, level uint64, bytes unsafe.Pointer, bpr uint64)
	fnTexGetBytes              func(tex, sel uintptr, dst unsafe.Pointer, bpr uint64, reg mtlRegion, level uint64)
	fnBlitCopyBufferToTexture  func(blit, sel, srcBuf uintptr, srcOff, srcBPR, srcBPI uint64, sz mtlSize, dstTex uintptr, dstSlice, dstLevel uint64, origin mtlOrigin)
	fnBlitCopyTextureToBuffer  func(blit, sel, srcTex uintptr, srcSlice, srcLevel uint64, origin mtlOrigin, sz mtlSize, dstBuf uintptr, dstOff, dstBPR, dstBPI uint64)
)

func init() {
	purego.RegisterFunc(&fnSetDrawableSize, msgSendAddr)
	purego.RegisterFunc(&fnSetViewport, msgSendAddr)
	purego.RegisterFunc(&fnSetScissorRect, msgSendAddr)
	purego.RegisterFunc(&fnTexReplaceRegion, msgSendAddr)
	purego.RegisterFunc(&fnTexGetBytes, msgSendAddr)
	purego.RegisterFunc(&fnBlitCopyBufferToTexture, msgSendAddr)
	purego.RegisterFunc(&fnBlitCopyTextureToBuffer, msgSendAddr)
}

func setLayerDrawableSize(layer id, w, h float64) {
	fnSetDrawableSize(uintptr(layer), uintptr(selSetDrawableSize), cgSize{Width: w, Height: h})
}

func (c *callScratch) setViewport(enc id, vp mtlViewport) {
	fnSetViewport(uintptr(enc), uintptr(selSetViewport), vp)
}

func (c *callScratch) setScissor(enc id, sc mtlScissorRect) {
	fnSetScissorRect(uintptr(enc), uintptr(selSetScissorRect), sc)
}

func (c *callScratch) blitCopyBufferToTexture(blit, srcBuf id, srcOff, srcBPR, srcBPI uint64, sz mtlSize, dstTex id, dstSlice, dstLevel uint64, origin mtlOrigin) {
	fnBlitCopyBufferToTexture(uintptr(blit), uintptr(selCopyFromBufferToTexture), uintptr(srcBuf), srcOff, srcBPR, srcBPI, sz, uintptr(dstTex), dstSlice, dstLevel, origin)
}

func (c *callScratch) blitCopyTextureToBuffer(blit, srcTex id, srcSlice, srcLevel uint64, origin mtlOrigin, sz mtlSize, dstBuf id, dstOff, dstBPR, dstBPI uint64) {
	fnBlitCopyTextureToBuffer(uintptr(blit), uintptr(selCopyFromTextureToBuffer), uintptr(srcTex), srcSlice, srcLevel, origin, sz, uintptr(dstBuf), dstOff, dstBPR, dstBPI)
}

func setRenderViewport(enc id, vp mtlViewport) {
	fnSetViewport(uintptr(enc), uintptr(selSetViewport), vp)
}

func setRenderScissor(enc id, sc mtlScissorRect) {
	fnSetScissorRect(uintptr(enc), uintptr(selSetScissorRect), sc)
}

func texReplaceRegion(tex id, reg mtlRegion, level uint64, bytes unsafe.Pointer, bpr uint64) {
	fnTexReplaceRegion(uintptr(tex), uintptr(selReplaceRegionMipmapBytesBPR), reg, level, bytes, bpr)
}

func texGetBytes(tex id, dst unsafe.Pointer, bpr uint64, reg mtlRegion, level uint64) {
	fnTexGetBytes(uintptr(tex), uintptr(selGetBytesFromRegionMipmap), dst, bpr, reg, level)
}

func blitCopyBufferToTexture(blit, srcBuf id, srcOff, srcBPR, srcBPI uint64, sz mtlSize, dstTex id, dstSlice, dstLevel uint64, origin mtlOrigin) {
	fnBlitCopyBufferToTexture(uintptr(blit), uintptr(selCopyFromBufferToTexture), uintptr(srcBuf), srcOff, srcBPR, srcBPI, sz, uintptr(dstTex), dstSlice, dstLevel, origin)
}

func blitCopyTextureToBuffer(blit, srcTex id, srcSlice, srcLevel uint64, origin mtlOrigin, sz mtlSize, dstBuf id, dstOff, dstBPR, dstBPI uint64) {
	fnBlitCopyTextureToBuffer(uintptr(blit), uintptr(selCopyFromTextureToBuffer), uintptr(srcTex), srcSlice, srcLevel, origin, sz, uintptr(dstBuf), dstOff, dstBPR, dstBPI)
}
