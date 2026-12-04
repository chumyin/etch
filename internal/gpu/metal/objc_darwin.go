//go:build darwin

//go:generate c0

package metal

import (
	"fmt"
	"unsafe"

	"github.com/ebitengine/purego"
	"github.com/ebitengine/purego/objc"
)

type id = objc.ID
type sel = objc.SEL

var (
	libSystem uintptr
	libObjc   uintptr
	libMetal  uintptr
	libQuartz uintptr
	libFound  uintptr

	msgSendAddr                  uintptr
	symMTLCreateSystemDefaultDev uintptr
	symDispatchDataCreate        uintptr
	symDispatchRelease           uintptr
	symPthreadSetQoS             uintptr
	poolPushAddr                 uintptr
	poolPopAddr                  uintptr

	fnPthreadSetQoS func(class uint32, relativePriority int32) int32
)

//c0:c noreenter
var (
	//c0:fn symMTLCreateSystemDefaultDev
	fnMTLCreateSystemDefaultDevice func() uintptr
	//c0:fn symDispatchDataCreate
	fnDispatchDataCreate func(buffer unsafe.Pointer, size uintptr, queue, destructor uintptr) uintptr
	//c0:fn symDispatchRelease
	fnDispatchRelease func(obj uintptr)
	//c0:fn symPthreadSetQoS
	cPthreadSetQoS func(class uint32, relativePriority int32) int32
	//c0:fn poolPushAddr
	poolPush func() uintptr
	//c0:fn poolPopAddr
	poolPop func(pool uintptr)
)

//c0:objc msgSend=msgSendAddr noreenter
var (
	msg0    func(obj id, s sel) id
	msg1    func(obj id, s sel, a1 uintptr) id
	msg2    func(obj id, s sel, a1, a2 uintptr) id
	msg3    func(obj id, s sel, a1, a2, a3 uintptr) id
	msg4    func(obj id, s sel, a1, a2, a3, a4 uintptr) id
	msg5    func(obj id, s sel, a1, a2, a3, a4, a5 uintptr) id
	msgPtr0 func(obj id, s sel) unsafe.Pointer

	//c0:sel setDrawableSize:
	objcSetDrawableSize func(layer id, sz cgSize)
	//c0:sel setClearColor:
	objcSetClearColor func(att id, cc mtlClearColor)
	//c0:sel setClearDepth:
	objcSetClearDepth func(att id, d float64)
	//c0:sel setViewport:
	objcSetViewport func(enc id, vp mtlViewport)
	//c0:sel setScissorRect:
	objcSetScissorRect func(enc id, sc mtlScissorRect)
	//c0:sel dispatchThreadgroups:threadsPerThreadgroup:
	objcDispatchThreadgroups func(ce id, grid, tg mtlSize)
	//c0:sel replaceRegion:mipmapLevel:withBytes:bytesPerRow:
	texReplaceRegion func(tex id, reg mtlRegion, level uint64, bytes unsafe.Pointer, bpr uint64)
	//c0:sel getBytes:bytesPerRow:fromRegion:mipmapLevel:
	texGetBytes func(tex id, dst unsafe.Pointer, bpr uint64, reg mtlRegion, level uint64)
	//c0:sel copyFromBuffer:sourceOffset:sourceBytesPerRow:sourceBytesPerImage:sourceSize:toTexture:destinationSlice:destinationLevel:destinationOrigin:
	objcBlitCopyBufferToTexture func(blit, srcBuf id, srcOff, srcBPR, srcBPI uint64, sz mtlSize, dstTex id, dstSlice, dstLevel uint64, origin mtlOrigin)
	//c0:sel copyFromTexture:sourceSlice:sourceLevel:sourceOrigin:sourceSize:toBuffer:destinationOffset:destinationBytesPerRow:destinationBytesPerImage:
	blitCopyTextureToBuffer func(blit, srcTex id, srcSlice, srcLevel uint64, origin mtlOrigin, sz mtlSize, dstBuf id, dstOff, dstBPR, dstBPI uint64)
	//c0:sel copyFromTexture:sourceSlice:sourceLevel:sourceOrigin:sourceSize:toTexture:destinationSlice:destinationLevel:destinationOrigin:
	objcBlitCopyTextureToTexture func(blit, srcTex id, srcSlice, srcLevel uint64, srcOrigin mtlOrigin, sz mtlSize, dstTex id, dstSlice, dstLevel uint64, dstOrigin mtlOrigin)
	//c0:sel newTextureViewWithPixelFormat:textureType:levels:slices:
	objcNewTextureView func(tex id, pixelFmt, texType, level, levelCount, slice, sliceCount uint64) id
	//c0:sel setVertexBuffers:offsets:withRange:
	objcSetVertexBuffers func(enc id, bufs, offs *uintptr, start, count uint64)
	//c0:sel setFragmentBuffers:offsets:withRange:
	objcSetFragmentBuffers func(enc id, bufs, offs *uintptr, start, count uint64)
	//c0:sel setFragmentTextures:withRange:
	objcSetFragmentTextures func(enc id, texs *uintptr, start, count uint64)
)

// Metal enums & constants.
const (
	mtlPixelFormatR8Unorm              uint64 = 10
	mtlPixelFormatRGBA8Unorm           uint64 = 70
	mtlPixelFormatBGRA8Unorm           uint64 = 80
	mtlPixelFormatRGBA16Float          uint64 = 115
	mtlPixelFormatStencil8             uint64 = 253
	mtlPixelFormatDepth32FloatStencil8 uint64 = 260

	mtlDataTypeBool    uint64 = 53
	mtlGPUFamilyApple1 uint64 = 1001

	mtlStorageModeShared     uint64 = 0
	mtlStorageModePrivate    uint64 = 2
	mtlStorageModeMemoryless uint64 = 3

	mtlResourceCPUCacheModeWriteCombined uint64 = 1 << 0
	mtlResourceStorageModeShared         uint64 = mtlStorageModeShared << 4
	mtlResourceSharedWriteCombined       uint64 = mtlResourceStorageModeShared | mtlResourceCPUCacheModeWriteCombined

	mtlPurgeableStateKeepCurrent uint64 = 1
	mtlPurgeableStateNonVolatile uint64 = 2
	mtlPurgeableStateVolatile    uint64 = 3
	mtlPurgeableStateEmpty       uint64 = 4

	mtlTextureUsageShaderRead   uint64 = 1 << 0
	mtlTextureUsageRenderTarget uint64 = 1 << 2

	mtlLoadActionDontCare uint64 = 0
	mtlLoadActionLoad     uint64 = 1
	mtlLoadActionClear    uint64 = 2

	mtlStoreActionDontCare uint64 = 0
	mtlStoreActionStore    uint64 = 1

	mtlPrimitiveTypeTriangle      uint64 = 3
	mtlPrimitiveTypeTriangleStrip uint64 = 4

	mtlCompareFunctionLess   uint64 = 1
	mtlCompareFunctionEqual  uint64 = 2
	mtlCompareFunctionAlways uint64 = 7

	mtlStencilOperationKeep    uint64 = 0
	mtlStencilOperationReplace uint64 = 2

	mtlColorWriteMaskNone uint64 = 0
	mtlColorWriteMaskAll  uint64 = 0xf

	mtlBlendFactorOne                  uint64 = 1
	mtlBlendFactorOneMinusSourceAlpha  uint64 = 5
	mtlBlendFactorSource1Color         uint64 = 15
	mtlBlendFactorOneMinusSource1Color uint64 = 16
	mtlBlendFactorSource1Alpha         uint64 = 17
	mtlBlendFactorOneMinusSource1Alpha uint64 = 18
	mtlBlendOperationAdd               uint64 = 0

	mtlSamplerMinMagFilterNearest    uint64 = 0
	mtlSamplerMinMagFilterLinear     uint64 = 1
	mtlSamplerMipFilterNotMipmapped  uint64 = 0
	mtlSamplerMipFilterLinear        uint64 = 2
	mtlSamplerAddressModeClampToEdge uint64 = 0
	mtlTextureType2D                 uint64 = 2

	mtlTextureSwizzleZero  uint8  = 0
	mtlTextureSwizzleOne   uint8  = 1
	mtlTextureSwizzleRed   uint8  = 2
	mtlTextureSwizzleGreen uint8  = 3
	mtlTextureSwizzleBlue  uint8  = 4
	mtlTextureSwizzleAlpha uint8  = 5
	mtlTextureSwizzleRRRR  uint32 = uint32(mtlTextureSwizzleRed) |
		uint32(mtlTextureSwizzleRed)<<8 |
		uint32(mtlTextureSwizzleRed)<<16 |
		uint32(mtlTextureSwizzleRed)<<24
)

// Geometry structs matching C / Objective-C Metal ABI.
//
//c0:layout
type mtlOrigin struct {
	X, Y, Z uint64
}

//c0:layout
type mtlSize struct {
	W, H, D uint64
}

//c0:layout
type mtlRegion struct {
	Origin mtlOrigin
	Size   mtlSize
}

//c0:layout
type mtlViewport struct {
	OriginX, OriginY, Width, Height, ZNear, ZFar float64
}

//c0:layout
type mtlScissorRect struct {
	X, Y, Width, Height uint64
}

//c0:layout
type cgSize struct {
	Width, Height float64
}

//c0:layout
type mtlClearColor struct {
	R, G, B, A float64
}

var (
	clsNSString                    objc.Class
	clsMTLTextureDescriptor        objc.Class
	clsMTLRenderPipelineDescriptor objc.Class
	clsMTLRenderPassDescriptor     objc.Class
	clsMTLDepthStencilDescriptor   objc.Class
	clsMTLStencilDescriptor        objc.Class
	clsMTLSamplerDescriptor        objc.Class
	clsMTLFunctionConstantValues   objc.Class

	selAlloc                sel
	selInit                 sel
	selRelease              sel
	selRetain               sel
	selLocalizedDescription sel
	selUTF8String           sel
	selStringWithUTF8String sel

	selNewCommandQueue                        sel
	selHasUnifiedMemory                       sel
	selSupportsFamily                         sel
	selNewLibraryWithDataError                sel
	selNewLibraryWithSourceOptionsError       sel
	selNewFunctionWithName                    sel
	selNewFunctionWithNameConstantValues      sel
	selSetConstantValueTypeAtIndex            sel
	selNewRenderPipelineStateWithDescError    sel
	selNewComputePipelineStateWithFunctionErr sel
	selNewDepthStencilStateWithDesc           sel
	selNewSamplerStateWithDesc                sel
	selNewBufferWithLengthOptions             sel
	selNewTextureWithDescriptor               sel
	selContents                               sel
	selSetPurgeableState                      sel

	selTexture2DDescriptorWithPixelFormat sel
	selSetUsage                           sel
	selSetStorageMode                     sel
	selSetMipmapLevelCount                sel
	selSetSwizzle                         sel

	selSetVertexFunction               sel
	selSetFragmentFunction             sel
	selSetStencilAttachmentPixelFormat sel
	selSetDepthAttachmentPixelFormat   sel
	selColorAttachments                sel
	selObjectAtIndexedSubscript        sel
	selSetPixelFormat                  sel
	selSetBlendingEnabled              sel
	selSetRgbBlendOperation            sel
	selSetAlphaBlendOperation          sel
	selSetSourceRGBBlendFactor         sel
	selSetDestinationRGBBlendFactor    sel
	selSetSourceAlphaBlendFactor       sel
	selSetDestinationAlphaBlendFactor  sel
	selSetWriteMask                    sel

	selSetStencilCompareFunction    sel
	selSetStencilFailureOperation   sel
	selSetDepthFailureOperation     sel
	selSetDepthStencilPassOperation sel
	selSetReadMask                  sel
	selSetFrontFaceStencil          sel
	selSetBackFaceStencil           sel
	selSetDepthCompareFunction      sel
	selSetDepthWriteEnabled         sel

	selSetMinFilter    sel
	selSetMagFilter    sel
	selSetMipFilter    sel
	selSetSAddressMode sel
	selSetTAddressMode sel

	selSetTexture        sel
	selSetLoadAction     sel
	selSetStoreAction    sel
	selSetClearStencil   sel
	selStencilAttachment sel
	selDepthAttachment   sel

	selCommandBuffer                   sel
	selCommandBufferWithUnretainedRefs sel
	selBlitCommandEncoder              sel
	selComputeCommandEncoder           sel
	selRenderCommandEncoderWithDesc    sel
	selEndEncoding                     sel
	selPresentDrawable                 sel
	selCommit                          sel
	selWaitUntilCompleted              sel

	selSetRenderPipelineState         sel
	selSetDepthStencilState           sel
	selSetStencilReferenceValue       sel
	selSetVertexBufferOffsetAtIndex   sel
	selSetVertexBytesLengthAtIndex    sel
	selSetFragmentBufferOffsetAtIndex sel
	selSetFragmentBytesLengthAtIndex  sel
	selSetFragmentTextureAtIndex      sel
	selSetFragmentSamplerStateAtIndex sel
	selDrawPrimitivesVertexStartCount sel
	selDrawPrimitivesInstanced        sel
	selDrawPrimitivesIndirect         sel

	selSetComputePipelineState       sel
	selSetComputeBufferOffsetAtIndex sel
	selSetComputeBytesLengthAtIndex  sel

	// CAMetalLayer selectors
	selSetDevice                    sel
	selSetMaximumDrawableCount      sel
	selSetDisplaySyncEnabled        sel
	selSetFramebufferOnly           sel
	selSetAllowsNextDrawableTimeout sel
	selNextDrawable                 sel
	selTexture                      sel
)

func mustDlopen(path string) uintptr {
	h, err := purego.Dlopen(path, purego.RTLD_LAZY|purego.RTLD_GLOBAL)
	if err != nil || h == 0 {
		panic(fmt.Sprintf("metal: dlopen %q failed: %v", path, err))
	}
	return h
}

func mustDlsym(lib uintptr, sym string) uintptr {
	addr, err := purego.Dlsym(lib, sym)
	if err != nil || addr == 0 {
		panic(fmt.Sprintf("metal: dlsym %q failed: %v", sym, err))
	}
	return addr
}

func init() {
	libSystem = mustDlopen("/usr/lib/libSystem.B.dylib")
	libObjc = mustDlopen("/usr/lib/libobjc.A.dylib")
	libFound = mustDlopen("/System/Library/Frameworks/Foundation.framework/Foundation")
	libQuartz = mustDlopen("/System/Library/Frameworks/QuartzCore.framework/QuartzCore")
	libMetal = mustDlopen("/System/Library/Frameworks/Metal.framework/Metal")

	msgSendAddr = mustDlsym(libObjc, "objc_msgSend")
	symMTLCreateSystemDefaultDev = mustDlsym(libMetal, "MTLCreateSystemDefaultDevice")
	symDispatchDataCreate = mustDlsym(libSystem, "dispatch_data_create")
	symDispatchRelease = mustDlsym(libSystem, "dispatch_release")
	if qosAddr, qerr := purego.Dlsym(libSystem, "pthread_set_qos_class_self_np"); qerr == nil && qosAddr != 0 {
		symPthreadSetQoS = qosAddr
		fnPthreadSetQoS = func(class uint32, relativePriority int32) int32 {
			return cPthreadSetQoS(class, relativePriority)
		}
	}
	poolPushAddr = mustDlsym(libObjc, "objc_autoreleasePoolPush")
	poolPopAddr = mustDlsym(libObjc, "objc_autoreleasePoolPop")

	clsNSString = objc.GetClass("NSString")
	clsMTLTextureDescriptor = objc.GetClass("MTLTextureDescriptor")
	clsMTLRenderPipelineDescriptor = objc.GetClass("MTLRenderPipelineDescriptor")
	clsMTLRenderPassDescriptor = objc.GetClass("MTLRenderPassDescriptor")
	clsMTLDepthStencilDescriptor = objc.GetClass("MTLDepthStencilDescriptor")
	clsMTLStencilDescriptor = objc.GetClass("MTLStencilDescriptor")
	clsMTLSamplerDescriptor = objc.GetClass("MTLSamplerDescriptor")
	clsMTLFunctionConstantValues = objc.GetClass("MTLFunctionConstantValues")

	selAlloc = objc.RegisterName("alloc")
	selInit = objc.RegisterName("init")
	selRelease = objc.RegisterName("release")
	selRetain = objc.RegisterName("retain")
	selLocalizedDescription = objc.RegisterName("localizedDescription")
	selUTF8String = objc.RegisterName("UTF8String")
	selStringWithUTF8String = objc.RegisterName("stringWithUTF8String:")

	selNewCommandQueue = objc.RegisterName("newCommandQueue")
	selHasUnifiedMemory = objc.RegisterName("hasUnifiedMemory")
	selSupportsFamily = objc.RegisterName("supportsFamily:")
	selNewLibraryWithDataError = objc.RegisterName("newLibraryWithData:error:")
	selNewLibraryWithSourceOptionsError = objc.RegisterName("newLibraryWithSource:options:error:")
	selNewFunctionWithName = objc.RegisterName("newFunctionWithName:")
	selNewFunctionWithNameConstantValues = objc.RegisterName("newFunctionWithName:constantValues:error:")
	selSetConstantValueTypeAtIndex = objc.RegisterName("setConstantValue:type:atIndex:")
	selNewRenderPipelineStateWithDescError = objc.RegisterName("newRenderPipelineStateWithDescriptor:error:")
	selNewComputePipelineStateWithFunctionErr = objc.RegisterName("newComputePipelineStateWithFunction:error:")
	selNewDepthStencilStateWithDesc = objc.RegisterName("newDepthStencilStateWithDescriptor:")
	selNewSamplerStateWithDesc = objc.RegisterName("newSamplerStateWithDescriptor:")
	selNewBufferWithLengthOptions = objc.RegisterName("newBufferWithLength:options:")
	selNewTextureWithDescriptor = objc.RegisterName("newTextureWithDescriptor:")
	selContents = objc.RegisterName("contents")
	selSetPurgeableState = objc.RegisterName("setPurgeableState:")

	selTexture2DDescriptorWithPixelFormat = objc.RegisterName("texture2DDescriptorWithPixelFormat:width:height:mipmapped:")
	selSetUsage = objc.RegisterName("setUsage:")
	selSetStorageMode = objc.RegisterName("setStorageMode:")
	selSetMipmapLevelCount = objc.RegisterName("setMipmapLevelCount:")
	selSetSwizzle = objc.RegisterName("setSwizzle:")

	selSetVertexFunction = objc.RegisterName("setVertexFunction:")
	selSetFragmentFunction = objc.RegisterName("setFragmentFunction:")
	selSetStencilAttachmentPixelFormat = objc.RegisterName("setStencilAttachmentPixelFormat:")
	selSetDepthAttachmentPixelFormat = objc.RegisterName("setDepthAttachmentPixelFormat:")
	selColorAttachments = objc.RegisterName("colorAttachments")
	selObjectAtIndexedSubscript = objc.RegisterName("objectAtIndexedSubscript:")
	selSetPixelFormat = objc.RegisterName("setPixelFormat:")
	selSetBlendingEnabled = objc.RegisterName("setBlendingEnabled:")
	selSetRgbBlendOperation = objc.RegisterName("setRgbBlendOperation:")
	selSetAlphaBlendOperation = objc.RegisterName("setAlphaBlendOperation:")
	selSetSourceRGBBlendFactor = objc.RegisterName("setSourceRGBBlendFactor:")
	selSetDestinationRGBBlendFactor = objc.RegisterName("setDestinationRGBBlendFactor:")
	selSetSourceAlphaBlendFactor = objc.RegisterName("setSourceAlphaBlendFactor:")
	selSetDestinationAlphaBlendFactor = objc.RegisterName("setDestinationAlphaBlendFactor:")
	selSetWriteMask = objc.RegisterName("setWriteMask:")

	selSetStencilCompareFunction = objc.RegisterName("setStencilCompareFunction:")
	selSetStencilFailureOperation = objc.RegisterName("setStencilFailureOperation:")
	selSetDepthFailureOperation = objc.RegisterName("setDepthFailureOperation:")
	selSetDepthStencilPassOperation = objc.RegisterName("setDepthStencilPassOperation:")
	selSetReadMask = objc.RegisterName("setReadMask:")
	selSetFrontFaceStencil = objc.RegisterName("setFrontFaceStencil:")
	selSetBackFaceStencil = objc.RegisterName("setBackFaceStencil:")
	selSetDepthCompareFunction = objc.RegisterName("setDepthCompareFunction:")
	selSetDepthWriteEnabled = objc.RegisterName("setDepthWriteEnabled:")

	selSetMinFilter = objc.RegisterName("setMinFilter:")
	selSetMagFilter = objc.RegisterName("setMagFilter:")
	selSetMipFilter = objc.RegisterName("setMipFilter:")
	selSetSAddressMode = objc.RegisterName("setSAddressMode:")
	selSetTAddressMode = objc.RegisterName("setTAddressMode:")

	selSetTexture = objc.RegisterName("setTexture:")
	selSetLoadAction = objc.RegisterName("setLoadAction:")
	selSetStoreAction = objc.RegisterName("setStoreAction:")
	selSetClearStencil = objc.RegisterName("setClearStencil:")
	selStencilAttachment = objc.RegisterName("stencilAttachment")
	selDepthAttachment = objc.RegisterName("depthAttachment")

	selCommandBuffer = objc.RegisterName("commandBuffer")
	selCommandBufferWithUnretainedRefs = objc.RegisterName("commandBufferWithUnretainedReferences")
	selBlitCommandEncoder = objc.RegisterName("blitCommandEncoder")
	selComputeCommandEncoder = objc.RegisterName("computeCommandEncoder")
	selRenderCommandEncoderWithDesc = objc.RegisterName("renderCommandEncoderWithDescriptor:")
	selEndEncoding = objc.RegisterName("endEncoding")
	selPresentDrawable = objc.RegisterName("presentDrawable:")
	selCommit = objc.RegisterName("commit")
	selWaitUntilCompleted = objc.RegisterName("waitUntilCompleted")

	selSetRenderPipelineState = objc.RegisterName("setRenderPipelineState:")
	selSetDepthStencilState = objc.RegisterName("setDepthStencilState:")
	selSetStencilReferenceValue = objc.RegisterName("setStencilReferenceValue:")
	selSetVertexBufferOffsetAtIndex = objc.RegisterName("setVertexBuffer:offset:atIndex:")
	selSetVertexBytesLengthAtIndex = objc.RegisterName("setVertexBytes:length:atIndex:")
	selSetFragmentBufferOffsetAtIndex = objc.RegisterName("setFragmentBuffer:offset:atIndex:")
	selSetFragmentBytesLengthAtIndex = objc.RegisterName("setFragmentBytes:length:atIndex:")
	selSetFragmentTextureAtIndex = objc.RegisterName("setFragmentTexture:atIndex:")
	selSetFragmentSamplerStateAtIndex = objc.RegisterName("setFragmentSamplerState:atIndex:")
	selDrawPrimitivesVertexStartCount = objc.RegisterName("drawPrimitives:vertexStart:vertexCount:")
	selDrawPrimitivesInstanced = objc.RegisterName("drawPrimitives:vertexStart:vertexCount:instanceCount:baseInstance:")
	selDrawPrimitivesIndirect = objc.RegisterName("drawPrimitives:indirectBuffer:indirectBufferOffset:")

	selSetComputePipelineState = objc.RegisterName("setComputePipelineState:")
	selSetComputeBufferOffsetAtIndex = objc.RegisterName("setBuffer:offset:atIndex:")
	selSetComputeBytesLengthAtIndex = objc.RegisterName("setBytes:length:atIndex:")

	selSetDevice = objc.RegisterName("setDevice:")
	selSetMaximumDrawableCount = objc.RegisterName("setMaximumDrawableCount:")
	selSetDisplaySyncEnabled = objc.RegisterName("setDisplaySyncEnabled:")
	selSetFramebufferOnly = objc.RegisterName("setFramebufferOnly:")
	selSetAllowsNextDrawableTimeout = objc.RegisterName("setAllowsNextDrawableTimeout:")
	selNextDrawable = objc.RegisterName("nextDrawable")
	selTexture = objc.RegisterName("texture")
}

func msgNewTextureView(tex id, pixelFmt, level, slice uint64) id {
	return objcNewTextureView(tex, pixelFmt, mtlTextureType2D, level, 1, slice, 1)
}

func setLayerDrawableSize(layer id, w, h float64) {
	objcSetDrawableSize(layer, cgSize{Width: w, Height: h})
}

func releaseObj(obj id) {
	if obj != 0 {
		msg0(obj, selRelease)
	}
}

func nsString(s string) id {
	b := make([]byte, len(s)+1)
	copy(b, s)
	return msg1(id(clsNSString), selStringWithUTF8String, uintptr(unsafe.Pointer(&b[0])))
}

func nsErrorMessage(errObj id) string {
	if errObj == 0 {
		return ""
	}
	desc := msg0(errObj, selLocalizedDescription)
	if desc == 0 {
		return "unknown Metal error"
	}
	cstr := msgPtr0(desc, selUTF8String)
	if cstr == nil {
		return "unknown Metal error"
	}
	return goString(cstr)
}

func goString(cstr unsafe.Pointer) string {
	if cstr == nil {
		return ""
	}
	p := (*[1 << 20]byte)(cstr)
	n := 0
	for p[n] != 0 {
		n++
	}
	return string(p[:n])
}

// callScratch holds preallocated batch-binding arrays for Metal encoders.
type callScratch struct {
	vbufs [8]uintptr
	voffs [8]uintptr
	fbufs [8]uintptr
	foffs [8]uintptr
	ftexs [64]uintptr
}

func (*callScratch) poolPush() uintptr                         { return poolPush() }
func (*callScratch) poolPop(pool uintptr)                      { poolPop(pool) }
func (*callScratch) msg0(obj id, s sel) id                     { return msg0(obj, s) }
func (*callScratch) msg1(obj id, s sel, a1 uintptr) id         { return msg1(obj, s, a1) }
func (*callScratch) msg2(obj id, s sel, a1, a2 uintptr) id     { return msg2(obj, s, a1, a2) }
func (*callScratch) msg3(obj id, s sel, a1, a2, a3 uintptr) id { return msg3(obj, s, a1, a2, a3) }
func (*callScratch) msg5(obj id, s sel, a1, a2, a3, a4, a5 uintptr) id {
	return msg5(obj, s, a1, a2, a3, a4, a5)
}
func (*callScratch) setClearColor(att id, r, g, b, a float64) {
	objcSetClearColor(att, mtlClearColor{R: r, G: g, B: b, A: a})
}
func (*callScratch) setClearDepth(att id, d float64)      { objcSetClearDepth(att, d) }
func (*callScratch) setViewport(enc id, vp mtlViewport)   { objcSetViewport(enc, vp) }
func (*callScratch) setScissor(enc id, sc mtlScissorRect) { objcSetScissorRect(enc, sc) }
func (*callScratch) dispatchThreadgroups(ce id, grid, tg mtlSize) {
	objcDispatchThreadgroups(ce, grid, tg)
}
func (*callScratch) texReplaceRegion(tex id, reg mtlRegion, level uint64, bytes unsafe.Pointer, bpr uint64) {
	texReplaceRegion(tex, reg, level, bytes, bpr)
}
func (*callScratch) blitCopyBufferToTexture(blit, srcBuf id, srcOff, srcBPR, srcBPI uint64, sz mtlSize, dstTex id, dstSlice, dstLevel uint64, origin mtlOrigin) {
	objcBlitCopyBufferToTexture(blit, srcBuf, srcOff, srcBPR, srcBPI, sz, dstTex, dstSlice, dstLevel, origin)
}
func (*callScratch) blitCopyTextureToBuffer(blit, srcTex id, srcSlice, srcLevel uint64, origin mtlOrigin, sz mtlSize, dstBuf id, dstOff, dstBPR, dstBPI uint64) {
	blitCopyTextureToBuffer(blit, srcTex, srcSlice, srcLevel, origin, sz, dstBuf, dstOff, dstBPR, dstBPI)
}
func (*callScratch) blitCopyTextureToTexture(blit, srcTex id, srcOrigin mtlOrigin, sz mtlSize, dstTex id, dstOrigin mtlOrigin) {
	objcBlitCopyTextureToTexture(blit, srcTex, 0, 0, srcOrigin, sz, dstTex, 0, 0, dstOrigin)
}
func (c *callScratch) setVertexBuffers(enc id, start, count uint64) {
	objcSetVertexBuffers(enc, &c.vbufs[0], &c.voffs[0], start, count)
}
func (c *callScratch) setFragmentBuffers(enc id, start, count uint64) {
	objcSetFragmentBuffers(enc, &c.fbufs[0], &c.foffs[0], start, count)
}
func (c *callScratch) setFragmentTextures(enc id, start, count uint64) {
	objcSetFragmentTextures(enc, &c.ftexs[0], start, count)
}
func (*callScratch) releaseObj(obj id) { releaseObj(obj) }
