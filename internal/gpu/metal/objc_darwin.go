//go:build darwin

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

	msgSendAddr uintptr

	fnMTLCreateSystemDefaultDevice func() uintptr
	fnDispatchDataCreate           func(buffer unsafe.Pointer, size uintptr, queue, destructor uintptr) uintptr
	fnDispatchRelease              func(obj uintptr)
	fnPthreadSetQoS                func(class uint32, relativePriority int32) int32
	poolPushAddr                   uintptr
	poolPopAddr                    uintptr

	fnMsgSendPtr func(obj, sel uintptr) unsafe.Pointer
)

// Metal enums & constants.
const (
	mtlPixelFormatR8Unorm     uint64 = 10
	mtlPixelFormatRGBA8Unorm  uint64 = 70
	mtlPixelFormatBGRA8Unorm  uint64 = 80
	mtlPixelFormatRGBA16Float        uint64 = 115
	mtlPixelFormatStencil8           uint64 = 253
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
type mtlOrigin struct {
	X, Y, Z uint64
}

type mtlSize struct {
	W, H, D uint64
}

type mtlRegion struct {
	Origin mtlOrigin
	Size   mtlSize
}

type mtlViewport struct {
	OriginX, OriginY, Width, Height, ZNear, ZFar float64
}

type mtlScissorRect struct {
	X, Y, Width, Height uint64
}

type cgSize struct {
	Width, Height float64
}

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

	selNewCommandQueue                     sel
	selHasUnifiedMemory                    sel
	selSupportsFamily                      sel
	selNewLibraryWithDataError             sel
	selNewLibraryWithSourceOptionsError    sel
	selNewFunctionWithName                 sel
	selNewFunctionWithNameConstantValues   sel
	selSetConstantValueTypeAtIndex         sel
	selNewRenderPipelineStateWithDescError    sel
	selNewComputePipelineStateWithFunctionErr sel
	selNewDepthStencilStateWithDesc        sel
	selNewSamplerStateWithDesc             sel
	selNewBufferWithLengthOptions          sel
	selNewTextureWithDescriptor            sel
	selContents                            sel
	selSetPurgeableState                   sel

	selTexture2DDescriptorWithPixelFormat sel
	selSetUsage                           sel
	selSetStorageMode                     sel
	selSetMipmapLevelCount                sel
	selSetSwizzle                         sel
	selNewTextureViewWithPixelFormat      sel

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
	selSetClearColor     sel
	selSetClearStencil   sel
	selSetClearDepth     sel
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
	selSetViewport                    sel
	selSetScissorRect                 sel
	selSetVertexBufferOffsetAtIndex    sel
	selSetVertexBuffersOffsetsWithRange sel
	selSetVertexBytesLengthAtIndex     sel
	selSetFragmentBufferOffsetAtIndex  sel
	selSetFragmentBuffersOffsetsWithRange sel
	selSetFragmentBytesLengthAtIndex   sel
	selSetFragmentTextureAtIndex       sel
	selSetFragmentTexturesWithRange    sel
	selSetFragmentSamplerStateAtIndex  sel
	selDrawPrimitivesVertexStartCount sel
	selDrawPrimitivesInstanced        sel
	selDrawPrimitivesIndirect         sel

	selSetComputePipelineState        sel
	selSetComputeBufferOffsetAtIndex  sel
	selSetComputeBytesLengthAtIndex   sel
	selDispatchThreadgroups           sel

	selReplaceRegionMipmapBytesBPR sel
	selGetBytesFromRegionMipmap    sel
	selCopyFromBufferToTexture     sel
	selCopyFromTextureToBuffer     sel
	selCopyFromTextureToTexture    sel

	// CAMetalLayer selectors
	selSetDevice                    sel
	selSetDrawableSize              sel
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

	purego.RegisterFunc(&fnMTLCreateSystemDefaultDevice, mustDlsym(libMetal, "MTLCreateSystemDefaultDevice"))
	purego.RegisterFunc(&fnDispatchDataCreate, mustDlsym(libSystem, "dispatch_data_create"))
	purego.RegisterFunc(&fnDispatchRelease, mustDlsym(libSystem, "dispatch_release"))
	if qosAddr, qerr := purego.Dlsym(libSystem, "pthread_set_qos_class_self_np"); qerr == nil && qosAddr != 0 {
		purego.RegisterFunc(&fnPthreadSetQoS, qosAddr)
	}
	poolPushAddr = mustDlsym(libObjc, "objc_autoreleasePoolPush")
	poolPopAddr = mustDlsym(libObjc, "objc_autoreleasePoolPop")
	purego.RegisterFunc(&fnMsgSendPtr, msgSendAddr)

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
	selNewTextureViewWithPixelFormat = objc.RegisterName("newTextureViewWithPixelFormat:textureType:levels:slices:")

	selSetVertexFunction = objc.RegisterName("setVertexFunction:")
	selSetFragmentFunction = objc.RegisterName("setFragmentFunction:")
	selSetStencilAttachmentPixelFormat = objc.RegisterName("setStencilAttachmentPixelFormat:")
	selSetDepthAttachmentPixelFormat   = objc.RegisterName("setDepthAttachmentPixelFormat:")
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
	selSetBackFaceStencil  = objc.RegisterName("setBackFaceStencil:")
	selSetDepthCompareFunction = objc.RegisterName("setDepthCompareFunction:")
	selSetDepthWriteEnabled    = objc.RegisterName("setDepthWriteEnabled:")

	selSetMinFilter = objc.RegisterName("setMinFilter:")
	selSetMagFilter = objc.RegisterName("setMagFilter:")
	selSetMipFilter = objc.RegisterName("setMipFilter:")
	selSetSAddressMode = objc.RegisterName("setSAddressMode:")
	selSetTAddressMode = objc.RegisterName("setTAddressMode:")

	selSetTexture = objc.RegisterName("setTexture:")
	selSetLoadAction = objc.RegisterName("setLoadAction:")
	selSetStoreAction = objc.RegisterName("setStoreAction:")
	selSetClearColor   = objc.RegisterName("setClearColor:")
	selSetClearStencil = objc.RegisterName("setClearStencil:")
	selSetClearDepth   = objc.RegisterName("setClearDepth:")
	selStencilAttachment = objc.RegisterName("stencilAttachment")
	selDepthAttachment   = objc.RegisterName("depthAttachment")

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
	selSetViewport = objc.RegisterName("setViewport:")
	selSetScissorRect = objc.RegisterName("setScissorRect:")
	selSetVertexBufferOffsetAtIndex = objc.RegisterName("setVertexBuffer:offset:atIndex:")
	selSetVertexBuffersOffsetsWithRange = objc.RegisterName("setVertexBuffers:offsets:withRange:")
	selSetVertexBytesLengthAtIndex = objc.RegisterName("setVertexBytes:length:atIndex:")
	selSetFragmentBufferOffsetAtIndex = objc.RegisterName("setFragmentBuffer:offset:atIndex:")
	selSetFragmentBuffersOffsetsWithRange = objc.RegisterName("setFragmentBuffers:offsets:withRange:")
	selSetFragmentBytesLengthAtIndex = objc.RegisterName("setFragmentBytes:length:atIndex:")
	selSetFragmentTextureAtIndex = objc.RegisterName("setFragmentTexture:atIndex:")
	selSetFragmentTexturesWithRange = objc.RegisterName("setFragmentTextures:withRange:")
	selSetFragmentSamplerStateAtIndex = objc.RegisterName("setFragmentSamplerState:atIndex:")
	selDrawPrimitivesVertexStartCount = objc.RegisterName("drawPrimitives:vertexStart:vertexCount:")
	selDrawPrimitivesInstanced = objc.RegisterName("drawPrimitives:vertexStart:vertexCount:instanceCount:baseInstance:")
	selDrawPrimitivesIndirect = objc.RegisterName("drawPrimitives:indirectBuffer:indirectBufferOffset:")

	selSetComputePipelineState = objc.RegisterName("setComputePipelineState:")
	selSetComputeBufferOffsetAtIndex = objc.RegisterName("setBuffer:offset:atIndex:")
	selSetComputeBytesLengthAtIndex = objc.RegisterName("setBytes:length:atIndex:")
	selDispatchThreadgroups = objc.RegisterName("dispatchThreadgroups:threadsPerThreadgroup:")

	selReplaceRegionMipmapBytesBPR = objc.RegisterName("replaceRegion:mipmapLevel:withBytes:bytesPerRow:")
	selGetBytesFromRegionMipmap = objc.RegisterName("getBytes:bytesPerRow:fromRegion:mipmapLevel:")
	selCopyFromBufferToTexture = objc.RegisterName("copyFromBuffer:sourceOffset:sourceBytesPerRow:sourceBytesPerImage:sourceSize:toTexture:destinationSlice:destinationLevel:destinationOrigin:")
	selCopyFromTextureToBuffer = objc.RegisterName("copyFromTexture:sourceSlice:sourceLevel:sourceOrigin:sourceSize:toBuffer:destinationOffset:destinationBytesPerRow:destinationBytesPerImage:")
	selCopyFromTextureToTexture = objc.RegisterName("copyFromTexture:sourceSlice:sourceLevel:sourceOrigin:sourceSize:toTexture:destinationSlice:destinationLevel:destinationOrigin:")

	selSetDevice = objc.RegisterName("setDevice:")
	selSetDrawableSize = objc.RegisterName("setDrawableSize:")
	selSetMaximumDrawableCount = objc.RegisterName("setMaximumDrawableCount:")
	selSetDisplaySyncEnabled = objc.RegisterName("setDisplaySyncEnabled:")
	selSetFramebufferOnly = objc.RegisterName("setFramebufferOnly:")
	selSetAllowsNextDrawableTimeout = objc.RegisterName("setAllowsNextDrawableTimeout:")
	selNextDrawable = objc.RegisterName("nextDrawable")
	selTexture = objc.RegisterName("texture")
}

func poolPush() uintptr {
	r, _, _ := purego.SyscallN(poolPushAddr)
	return r
}

func poolPop(pool uintptr) {
	purego.SyscallN(poolPopAddr, pool)
}

func msg0(obj id, s sel) id {
	r, _, _ := purego.SyscallN(msgSendAddr, uintptr(obj), uintptr(s))
	return id(r)
}

func msg1(obj id, s sel, a1 uintptr) id {
	r, _, _ := purego.SyscallN(msgSendAddr, uintptr(obj), uintptr(s), a1)
	return id(r)
}

func msg2(obj id, s sel, a1, a2 uintptr) id {
	r, _, _ := purego.SyscallN(msgSendAddr, uintptr(obj), uintptr(s), a1, a2)
	return id(r)
}

func msg3(obj id, s sel, a1, a2, a3 uintptr) id {
	r, _, _ := purego.SyscallN(msgSendAddr, uintptr(obj), uintptr(s), a1, a2, a3)
	return id(r)
}

func msg4(obj id, s sel, a1, a2, a3, a4 uintptr) id {
	r, _, _ := purego.SyscallN(msgSendAddr, uintptr(obj), uintptr(s), a1, a2, a3, a4)
	return id(r)
}

func msg5(obj id, s sel, a1, a2, a3, a4, a5 uintptr) id {
	r, _, _ := purego.SyscallN(msgSendAddr, uintptr(obj), uintptr(s), a1, a2, a3, a4, a5)
	return id(r)
}

func msgNewTextureView(tex id, pixelFmt, level, slice uint64) id {
	r, _, _ := purego.SyscallN(msgSendAddr,
		uintptr(tex),
		uintptr(selNewTextureViewWithPixelFormat),
		uintptr(pixelFmt),
		uintptr(mtlTextureType2D),
		uintptr(level), 1,
		uintptr(slice), 1,
	)
	return id(r)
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

func msgPtr0(obj id, s sel) unsafe.Pointer {
	return fnMsgSendPtr(uintptr(obj), uintptr(s))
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

// callScratch holds preallocated argument and geometry storage inside a
// Renderer / upload store so hot-path ObjC/Metal dispatch performs zero Go heap
// allocations even under purego.SyscallN's //go:uintptrescapes semantics.
type callScratch struct {
	args      [12]uintptr
	vbufs     [8]uintptr
	voffs     [8]uintptr
	fbufs     [8]uintptr
	foffs     [8]uintptr
	ftexs     [64]uintptr
	viewport  mtlViewport
	scissor   mtlScissorRect
	origin    mtlOrigin
	dstOrigin mtlOrigin
	size      mtlSize
	size2     mtlSize
	region    mtlRegion
}

func (c *callScratch) poolPush() uintptr {
	r, _, _ := purego.SyscallN(poolPushAddr)
	return r
}

func (c *callScratch) poolPop(pool uintptr) {
	c.args[0] = pool
	purego.SyscallN(poolPopAddr, c.args[:1]...)
}

func (c *callScratch) msg0(obj id, s sel) id {
	c.args[0] = uintptr(obj)
	c.args[1] = uintptr(s)
	r, _, _ := purego.SyscallN(msgSendAddr, c.args[:2]...)
	return id(r)
}

func (c *callScratch) msg1(obj id, s sel, a1 uintptr) id {
	c.args[0] = uintptr(obj)
	c.args[1] = uintptr(s)
	c.args[2] = a1
	r, _, _ := purego.SyscallN(msgSendAddr, c.args[:3]...)
	return id(r)
}

func (c *callScratch) msg2(obj id, s sel, a1, a2 uintptr) id {
	c.args[0] = uintptr(obj)
	c.args[1] = uintptr(s)
	c.args[2] = a1
	c.args[3] = a2
	r, _, _ := purego.SyscallN(msgSendAddr, c.args[:4]...)
	return id(r)
}

func (c *callScratch) msg3(obj id, s sel, a1, a2, a3 uintptr) id {
	c.args[0] = uintptr(obj)
	c.args[1] = uintptr(s)
	c.args[2] = a1
	c.args[3] = a2
	c.args[4] = a3
	r, _, _ := purego.SyscallN(msgSendAddr, c.args[:5]...)
	return id(r)
}

func (c *callScratch) msg5(obj id, s sel, a1, a2, a3, a4, a5 uintptr) id {
	c.args[0] = uintptr(obj)
	c.args[1] = uintptr(s)
	c.args[2] = a1
	c.args[3] = a2
	c.args[4] = a3
	c.args[5] = a4
	c.args[6] = a5
	r, _, _ := purego.SyscallN(msgSendAddr, c.args[:7]...)
	return id(r)
}

func (c *callScratch) setVertexBuffers(enc id, start, count uint64) {
	c.args[0] = uintptr(enc)
	c.args[1] = uintptr(selSetVertexBuffersOffsetsWithRange)
	c.args[2] = uintptr(unsafe.Pointer(&c.vbufs[0]))
	c.args[3] = uintptr(unsafe.Pointer(&c.voffs[0]))
	c.args[4] = uintptr(start)
	c.args[5] = uintptr(count)
	purego.SyscallN(msgSendAddr, c.args[:6]...)
}

func (c *callScratch) setFragmentBuffers(enc id, start, count uint64) {
	c.args[0] = uintptr(enc)
	c.args[1] = uintptr(selSetFragmentBuffersOffsetsWithRange)
	c.args[2] = uintptr(unsafe.Pointer(&c.fbufs[0]))
	c.args[3] = uintptr(unsafe.Pointer(&c.foffs[0]))
	c.args[4] = uintptr(start)
	c.args[5] = uintptr(count)
	purego.SyscallN(msgSendAddr, c.args[:6]...)
}

func (c *callScratch) setFragmentTextures(enc id, start, count uint64) {
	c.args[0] = uintptr(enc)
	c.args[1] = uintptr(selSetFragmentTexturesWithRange)
	c.args[2] = uintptr(unsafe.Pointer(&c.ftexs[0]))
	c.args[3] = uintptr(start)
	c.args[4] = uintptr(count)
	purego.SyscallN(msgSendAddr, c.args[:5]...)
}

func (c *callScratch) releaseObj(obj id) {
	if obj != 0 {
		c.msg0(obj, selRelease)
	}
}
