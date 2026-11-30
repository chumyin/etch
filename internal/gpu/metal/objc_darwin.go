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
	poolPushAddr                   uintptr
	poolPopAddr                    uintptr

	fnSetClearColor func(obj, sel uintptr, r, g, b, a float64)
	fnMsgSendPtr    func(obj, sel uintptr) unsafe.Pointer
)

// Metal enums & constants.
const (
	mtlPixelFormatA8Unorm     uint64 = 1
	mtlPixelFormatR8Unorm     uint64 = 10
	mtlPixelFormatRGBA8Unorm  uint64 = 70
	mtlPixelFormatBGRA8Unorm  uint64 = 80
	mtlPixelFormatRGBA16Float uint64 = 115
	mtlPixelFormatStencil8    uint64 = 253

	mtlStorageModeShared     uint64 = 0
	mtlStorageModePrivate    uint64 = 2
	mtlStorageModeMemoryless uint64 = 3

	mtlResourceStorageModeShared  uint64 = mtlStorageModeShared << 4
	mtlResourceStorageModePrivate uint64 = mtlStorageModePrivate << 4

	mtlPurgeableStateKeepCurrent uint64 = 1
	mtlPurgeableStateNonVolatile uint64 = 2
	mtlPurgeableStateVolatile    uint64 = 3
	mtlPurgeableStateEmpty       uint64 = 4

	mtlTextureType2D            uint64 = 2
	mtlTextureUsageShaderRead   uint64 = 1 << 0
	mtlTextureUsageShaderWrite  uint64 = 1 << 1
	mtlTextureUsageRenderTarget uint64 = 1 << 2

	mtlLoadActionDontCare uint64 = 0
	mtlLoadActionLoad     uint64 = 1
	mtlLoadActionClear    uint64 = 2

	mtlStoreActionDontCare uint64 = 0
	mtlStoreActionStore    uint64 = 1

	mtlPrimitiveTypeTriangle uint64 = 3
	mtlCullModeNone          uint64 = 0

	mtlCompareFunctionAlways uint64 = 7
	mtlCompareFunctionEqual  uint64 = 2

	mtlStencilOperationKeep    uint64 = 0
	mtlStencilOperationReplace uint64 = 2

	mtlColorWriteMaskNone uint64 = 0
	mtlColorWriteMaskAll  uint64 = 0xf

	mtlBlendFactorZero                 uint64 = 0
	mtlBlendFactorOne                  uint64 = 1
	mtlBlendFactorOneMinusSourceAlpha  uint64 = 5
	mtlBlendOperationAdd               uint64 = 0

	mtlSamplerMinMagFilterNearest    uint64 = 0
	mtlSamplerMinMagFilterLinear     uint64 = 1
	mtlSamplerAddressModeClampToEdge uint64 = 0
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

var (
	clsNSString                       objc.Class
	clsMTLTextureDescriptor           objc.Class
	clsMTLRenderPipelineDescriptor    objc.Class
	clsMTLRenderPassDescriptor        objc.Class
	clsMTLDepthStencilDescriptor      objc.Class
	clsMTLStencilDescriptor           objc.Class
	clsMTLSamplerDescriptor           objc.Class
	clsMTLCompileOptions              objc.Class

	selAlloc                            sel
	selInit                             sel
	selRelease                          sel
	selRetain                           sel
	selName                             sel
	selLocalizedDescription             sel
	selUTF8String                       sel
	selStringWithUTF8String             sel

	selNewCommandQueue                  sel
	selNewLibraryWithDataError          sel
	selNewLibraryWithSourceOptionsError sel
	selNewFunctionWithName              sel
	selNewRenderPipelineStateWithDescError sel
	selNewDepthStencilStateWithDesc     sel
	selNewSamplerStateWithDesc          sel
	selNewBufferWithLengthOptions       sel
	selNewTextureWithDescriptor         sel
	selContents                         sel
	selLength                           sel
	selDidModifyRange                   sel
	selSetPurgeableState                sel

	selTexture2DDescriptorWithPixelFormat sel
	selSetUsage                         sel
	selSetStorageMode                   sel

	selRenderPassDescriptor             sel
	selSetVertexFunction                sel
	selSetFragmentFunction              sel
	selSetStencilAttachmentPixelFormat  sel
	selColorAttachments                 sel
	selObjectAtIndexedSubscript         sel
	selSetPixelFormat                   sel
	selSetBlendingEnabled               sel
	selSetRgbBlendOperation             sel
	selSetAlphaBlendOperation           sel
	selSetSourceRGBBlendFactor          sel
	selSetDestinationRGBBlendFactor     sel
	selSetSourceAlphaBlendFactor        sel
	selSetDestinationAlphaBlendFactor   sel
	selSetWriteMask                     sel

	selSetStencilCompareFunction        sel
	selSetStencilFailureOperation       sel
	selSetDepthFailureOperation         sel
	selSetDepthStencilPassOperation     sel
	selSetReadMask                      sel
	selSetFrontFaceStencil              sel
	selSetBackFaceStencil               sel

	selSetMinFilter                     sel
	selSetMagFilter                     sel
	selSetSAddressMode                  sel
	selSetTAddressMode                  sel

	selSetTexture                       sel
	selSetLoadAction                    sel
	selSetStoreAction                   sel
	selSetClearColor                    sel
	selSetClearStencil                  sel
	selStencilAttachment                sel

	selCommandBuffer                    sel
	selCommandBufferWithUnretainedRefs  sel
	selBlitCommandEncoder               sel
	selRenderCommandEncoderWithDesc     sel
	selEndEncoding                      sel
	selPresentDrawable                  sel
	selCommit                           sel
	selWaitUntilCompleted               sel
	selWaitUntilScheduled               sel

	selSetRenderPipelineState           sel
	selSetDepthStencilState             sel
	selSetStencilReferenceValue         sel
	selSetCullMode                      sel
	selSetViewport                      sel
	selSetScissorRect                   sel
	selSetVertexBufferOffsetAtIndex     sel
	selSetVertexBytesLengthAtIndex      sel
	selSetFragmentBufferOffsetAtIndex   sel
	selSetFragmentBytesLengthAtIndex    sel
	selSetFragmentTextureAtIndex        sel
	selSetFragmentSamplerStateAtIndex   sel
	selDrawPrimitivesVertexStartCount   sel
	selDrawPrimitivesInstanced          sel

	selReplaceRegionMipmapBytesBPR      sel
	selGetBytesFromRegionMipmap         sel
	selCopyFromBufferToTexture          sel
	selCopyFromTextureToBuffer          sel

	// CAMetalLayer selectors
	selSetDevice                        sel
	selPixelFormat                      sel
	selSetDrawableSize                  sel
	selSetMaximumDrawableCount          sel
	selSetDisplaySyncEnabled            sel
	selSetFramebufferOnly               sel
	selSetPresentsWithTransaction       sel
	selNextDrawable                     sel
	selTexture                          sel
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
	poolPushAddr = mustDlsym(libObjc, "objc_autoreleasePoolPush")
	poolPopAddr = mustDlsym(libObjc, "objc_autoreleasePoolPop")
	purego.RegisterFunc(&fnSetClearColor, msgSendAddr)
	purego.RegisterFunc(&fnMsgSendPtr, msgSendAddr)

	clsNSString = objc.GetClass("NSString")
	clsMTLTextureDescriptor = objc.GetClass("MTLTextureDescriptor")
	clsMTLRenderPipelineDescriptor = objc.GetClass("MTLRenderPipelineDescriptor")
	clsMTLRenderPassDescriptor = objc.GetClass("MTLRenderPassDescriptor")
	clsMTLDepthStencilDescriptor = objc.GetClass("MTLDepthStencilDescriptor")
	clsMTLStencilDescriptor = objc.GetClass("MTLStencilDescriptor")
	clsMTLSamplerDescriptor = objc.GetClass("MTLSamplerDescriptor")
	clsMTLCompileOptions = objc.GetClass("MTLCompileOptions")

	selAlloc = objc.RegisterName("alloc")
	selInit = objc.RegisterName("init")
	selRelease = objc.RegisterName("release")
	selRetain = objc.RegisterName("retain")
	selName = objc.RegisterName("name")
	selLocalizedDescription = objc.RegisterName("localizedDescription")
	selUTF8String = objc.RegisterName("UTF8String")
	selStringWithUTF8String = objc.RegisterName("stringWithUTF8String:")

	selNewCommandQueue = objc.RegisterName("newCommandQueue")
	selNewLibraryWithDataError = objc.RegisterName("newLibraryWithData:error:")
	selNewLibraryWithSourceOptionsError = objc.RegisterName("newLibraryWithSource:options:error:")
	selNewFunctionWithName = objc.RegisterName("newFunctionWithName:")
	selNewRenderPipelineStateWithDescError = objc.RegisterName("newRenderPipelineStateWithDescriptor:error:")
	selNewDepthStencilStateWithDesc = objc.RegisterName("newDepthStencilStateWithDescriptor:")
	selNewSamplerStateWithDesc = objc.RegisterName("newSamplerStateWithDescriptor:")
	selNewBufferWithLengthOptions = objc.RegisterName("newBufferWithLength:options:")
	selNewTextureWithDescriptor = objc.RegisterName("newTextureWithDescriptor:")
	selContents = objc.RegisterName("contents")
	selLength = objc.RegisterName("length")
	selDidModifyRange = objc.RegisterName("didModifyRange:")
	selSetPurgeableState = objc.RegisterName("setPurgeableState:")

	selTexture2DDescriptorWithPixelFormat = objc.RegisterName("texture2DDescriptorWithPixelFormat:width:height:mipmapped:")
	selSetUsage = objc.RegisterName("setUsage:")
	selSetStorageMode = objc.RegisterName("setStorageMode:")

	selRenderPassDescriptor = objc.RegisterName("renderPassDescriptor")
	selSetVertexFunction = objc.RegisterName("setVertexFunction:")
	selSetFragmentFunction = objc.RegisterName("setFragmentFunction:")
	selSetStencilAttachmentPixelFormat = objc.RegisterName("setStencilAttachmentPixelFormat:")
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

	selSetMinFilter = objc.RegisterName("setMinFilter:")
	selSetMagFilter = objc.RegisterName("setMagFilter:")
	selSetSAddressMode = objc.RegisterName("setSAddressMode:")
	selSetTAddressMode = objc.RegisterName("setTAddressMode:")

	selSetTexture = objc.RegisterName("setTexture:")
	selSetLoadAction = objc.RegisterName("setLoadAction:")
	selSetStoreAction = objc.RegisterName("setStoreAction:")
	selSetClearColor = objc.RegisterName("setClearColor:")
	selSetClearStencil = objc.RegisterName("setClearStencil:")
	selStencilAttachment = objc.RegisterName("stencilAttachment")

	selCommandBuffer = objc.RegisterName("commandBuffer")
	selCommandBufferWithUnretainedRefs = objc.RegisterName("commandBufferWithUnretainedReferences")
	selBlitCommandEncoder = objc.RegisterName("blitCommandEncoder")
	selRenderCommandEncoderWithDesc = objc.RegisterName("renderCommandEncoderWithDescriptor:")
	selEndEncoding = objc.RegisterName("endEncoding")
	selPresentDrawable = objc.RegisterName("presentDrawable:")
	selCommit = objc.RegisterName("commit")
	selWaitUntilCompleted = objc.RegisterName("waitUntilCompleted")
	selWaitUntilScheduled = objc.RegisterName("waitUntilScheduled")

	selSetRenderPipelineState = objc.RegisterName("setRenderPipelineState:")
	selSetDepthStencilState = objc.RegisterName("setDepthStencilState:")
	selSetStencilReferenceValue = objc.RegisterName("setStencilReferenceValue:")
	selSetCullMode = objc.RegisterName("setCullMode:")
	selSetViewport = objc.RegisterName("setViewport:")
	selSetScissorRect = objc.RegisterName("setScissorRect:")
	selSetVertexBufferOffsetAtIndex = objc.RegisterName("setVertexBuffer:offset:atIndex:")
	selSetVertexBytesLengthAtIndex = objc.RegisterName("setVertexBytes:length:atIndex:")
	selSetFragmentBufferOffsetAtIndex = objc.RegisterName("setFragmentBuffer:offset:atIndex:")
	selSetFragmentBytesLengthAtIndex = objc.RegisterName("setFragmentBytes:length:atIndex:")
	selSetFragmentTextureAtIndex = objc.RegisterName("setFragmentTexture:atIndex:")
	selSetFragmentSamplerStateAtIndex = objc.RegisterName("setFragmentSamplerState:atIndex:")
	selDrawPrimitivesVertexStartCount = objc.RegisterName("drawPrimitives:vertexStart:vertexCount:")
	selDrawPrimitivesInstanced = objc.RegisterName("drawPrimitives:vertexStart:vertexCount:instanceCount:baseInstance:")

	selReplaceRegionMipmapBytesBPR = objc.RegisterName("replaceRegion:mipmapLevel:withBytes:bytesPerRow:")
	selGetBytesFromRegionMipmap = objc.RegisterName("getBytes:bytesPerRow:fromRegion:mipmapLevel:")
	selCopyFromBufferToTexture = objc.RegisterName("copyFromBuffer:sourceOffset:sourceBytesPerRow:sourceBytesPerImage:sourceSize:toTexture:destinationSlice:destinationLevel:destinationOrigin:")
	selCopyFromTextureToBuffer = objc.RegisterName("copyFromTexture:sourceSlice:sourceLevel:sourceOrigin:sourceSize:toBuffer:destinationOffset:destinationBytesPerRow:destinationBytesPerImage:")

	selSetDevice = objc.RegisterName("setDevice:")
	selPixelFormat = objc.RegisterName("pixelFormat")
	selSetDrawableSize = objc.RegisterName("setDrawableSize:")
	selSetMaximumDrawableCount = objc.RegisterName("setMaximumDrawableCount:")
	selSetDisplaySyncEnabled = objc.RegisterName("setDisplaySyncEnabled:")
	selSetFramebufferOnly = objc.RegisterName("setFramebufferOnly:")
	selSetPresentsWithTransaction = objc.RegisterName("setPresentsWithTransaction:")
	selNextDrawable = objc.RegisterName("nextDrawable")
	selTexture = objc.RegisterName("texture")
}

func msg(obj id, s sel, args ...uintptr) id {
	r, _, _ := purego.SyscallN(msgSendAddr, append([]uintptr{uintptr(obj), uintptr(s)}, args...)...)
	return id(r)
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

func setClearColor(att id, r, g, b, a float64) {
	fnSetClearColor(uintptr(att), uintptr(selSetClearColor), r, g, b, a)
}

// callScratch holds preallocated argument and geometry storage inside a
// Renderer / upload store so hot-path ObjC/Metal dispatch performs zero Go heap
// allocations even under purego.SyscallN's //go:uintptrescapes semantics.
type callScratch struct {
	args     [12]uintptr
	viewport mtlViewport
	scissor  mtlScissorRect
	origin   mtlOrigin
	size     mtlSize
	region   mtlRegion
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

func (c *callScratch) releaseObj(obj id) {
	if obj != 0 {
		c.msg0(obj, selRelease)
	}
}

func (c *callScratch) clearZero(att id) {
	// MTLClearColor(0,0,0,0) has zero bits in both float and integer registers.
	c.args[0] = uintptr(att)
	c.args[1] = uintptr(selSetClearColor)
	c.args[2] = 0
	c.args[3] = 0
	c.args[4] = 0
	c.args[5] = 0
	purego.SyscallN(msgSendAddr, c.args[:6]...)
}
