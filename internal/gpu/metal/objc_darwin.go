//go:build darwin

//go:generate c0

package metal

import (
	"fmt"
	"runtime"
	"unsafe"

	"github.com/ebitengine/purego"
	"github.com/ebitengine/purego/objc"
	c0rt "github.com/ekesti/c0/rt"
)

type id = objc.ID
type sel = objc.SEL

var (
	libSystem    uintptr
	libObjc      uintptr
	libMetal     uintptr
	libQuartz    uintptr
	libFound     uintptr
	libCF        uintptr
	libIOSurface uintptr

	msgSendAddr                  uintptr
	symMTLCreateSystemDefaultDev uintptr
	symDispatchDataCreate        uintptr
	symDispatchRelease           uintptr
	symPthreadSetQoS             uintptr
	poolPushAddr                 uintptr
	poolPopAddr                  uintptr

	symCFRetain                  uintptr
	symCFRelease                 uintptr
	symCFNumberCreate            uintptr
	symCFDictionaryCreate        uintptr
	symCFStringCreateWithCString uintptr

	symIOSurfaceCreate                  uintptr
	symIOSurfaceGetID                   uintptr
	symIOSurfaceGetWidth                uintptr
	symIOSurfaceGetHeight               uintptr
	symIOSurfaceGetPixelFormat          uintptr
	symIOSurfaceGetPlaneCount           uintptr
	symIOSurfaceIncrementUseCount       uintptr
	symIOSurfaceDecrementUseCount       uintptr
	symIOSurfaceIsInUse                 uintptr
	symIOSurfaceLock                    uintptr
	symIOSurfaceUnlock                  uintptr
	symIOSurfaceGetBaseAddress          uintptr
	symIOSurfaceGetBytesPerRow          uintptr
	symIOSurfaceGetBaseAddressOfPlane   uintptr
	symIOSurfaceGetBytesPerRowOfPlane   uintptr
	symIOSurfaceGetWidthOfPlane         uintptr
	symIOSurfaceGetHeightOfPlane        uintptr
)

func cfRetain(ref uintptr) uintptr {
	if ref != 0 && symCFRetain != 0 {
		return c0rt.GP1(symCFRetain, ref)
	}
	return ref
}

func cfRelease(ref uintptr) {
	if ref != 0 && symCFRelease != 0 {
		c0rt.GP1(symCFRelease, ref)
	}
}

func ioSurfaceRetainUse(surf uintptr) {
	if surf == 0 {
		return
	}
	cfRetain(surf)
	if symIOSurfaceIncrementUseCount != 0 {
		c0rt.GP1(symIOSurfaceIncrementUseCount, surf)
	}
}

func ioSurfaceReleaseUse(surf uintptr) {
	if surf == 0 {
		return
	}
	if symIOSurfaceDecrementUseCount != 0 {
		c0rt.GP1(symIOSurfaceDecrementUseCount, surf)
	}
	cfRelease(surf)
}

func textureIOSurfaceID(tex id) uint32 {
	if tex == 0 || selIOSurface == 0 || symIOSurfaceGetID == 0 {
		return 0
	}
	surf := msg0(tex, selIOSurface)
	if surf == 0 {
		return 0
	}
	return uint32(c0rt.GP1(symIOSurfaceGetID, uintptr(surf)))
}

func ioSurfaceDims(surf uintptr) (w, h int, pixelFmt uint32, planes int) {
	if surf == 0 || symIOSurfaceGetWidth == 0 {
		return 0, 0, 0, 0
	}
	w = int(c0rt.GP1(symIOSurfaceGetWidth, surf))
	h = int(c0rt.GP1(symIOSurfaceGetHeight, surf))
	pixelFmt = uint32(c0rt.GP1(symIOSurfaceGetPixelFormat, surf))
	if symIOSurfaceGetPlaneCount != 0 {
		planes = int(c0rt.GP1(symIOSurfaceGetPlaneCount, surf))
	}
	return w, h, pixelFmt, planes
}

func ioSurfacePlaneDims(surf uintptr, plane int) (w, h int) {
	if surf == 0 || symIOSurfaceGetWidthOfPlane == 0 {
		return 0, 0
	}
	return int(c0rt.GP2(symIOSurfaceGetWidthOfPlane, surf, uintptr(plane))),
		int(c0rt.GP2(symIOSurfaceGetHeightOfPlane, surf, uintptr(plane)))
}

// CreateBGRAIOSurface allocates a new OS-shareable 32-bit BGRA IOSurface backed
// directly by unified/GPU memory (caller owns a CF reference).
func CreateBGRAIOSurface(width, height int) uintptr {
	return createIOSurface(width, height, 0x42475241) // 'BGRA'
}

// CreateRGBAIOSurface allocates a new OS-shareable 32-bit RGBA IOSurface (caller owns a CF reference).
func CreateRGBAIOSurface(width, height int) uintptr {
	return createIOSurface(width, height, 0x52474241) // 'RGBA'
}

func createIOSurface(width, height int, pixelFmt uint32) uintptr {
	if width <= 0 || height <= 0 || symIOSurfaceCreate == 0 || symCFDictionaryCreate == 0 {
		return 0
	}
	bpe := int32(4)
	bpr := int32(width * 4)
	w32 := int32(width)
	h32 := int32(height)
	pf32 := int32(pixelFmt)

	keys := [5]uintptr{
		cfStringASCII("IOSurfaceWidth"),
		cfStringASCII("IOSurfaceHeight"),
		cfStringASCII("IOSurfaceBytesPerElement"),
		cfStringASCII("IOSurfaceBytesPerRow"),
		cfStringASCII("IOSurfacePixelFormat"),
	}
	vals := [5]uintptr{
		cfNumberI32(w32),
		cfNumberI32(h32),
		cfNumberI32(bpe),
		cfNumberI32(bpr),
		cfNumberI32(pf32),
	}
	defer func() {
		for i := range keys {
			cfRelease(keys[i])
			cfRelease(vals[i])
		}
	}()
	// kCFTypeDictionaryKeyCallBacks=0? No, use CFType callbacks from CoreFoundation if needed, or nil for raw retain?Wait: standard CFDictionaryCreate accepts pointer to kCFTypeDictionaryKeyCallBacks/ValueCallBacks! Let's look them up via dlsym!
	dict := c0rt.GP6(symCFDictionaryCreate, 0, uintptr(unsafe.Pointer(&keys[0])), uintptr(unsafe.Pointer(&vals[0])), 5, symCFTypeDictKeyCB, symCFTypeDictValCB)
	runtime.KeepAlive(&keys)
	runtime.KeepAlive(&vals)
	if dict == 0 {
		return 0
	}
	defer cfRelease(dict)
	return c0rt.GP1(symIOSurfaceCreate, dict)
}

var (
	symCFTypeDictKeyCB uintptr
	symCFTypeDictValCB uintptr
)

func cfStringASCII(s string) uintptr {
	if symCFStringCreateWithCString == 0 {
		return 0
	}
	buf := make([]byte, len(s)+1)
	copy(buf, s)
	const kCFStringEncodingASCII = 0x0600
	r := c0rt.GP3(symCFStringCreateWithCString, 0, uintptr(unsafe.Pointer(&buf[0])), kCFStringEncodingASCII)
	runtime.KeepAlive(buf)
	return r
}

func cfNumberI32(v int32) uintptr {
	if symCFNumberCreate == 0 {
		return 0
	}
	const kCFNumberSInt32Type = 3
	x := v
	r := c0rt.GP3(symCFNumberCreate, 0, kCFNumberSInt32Type, uintptr(unsafe.Pointer(&x)))
	runtime.KeepAlive(&x)
	return r
}

// ReleaseIOSurface releases a caller-owned IOSurfaceRef.
func ReleaseIOSurface(surf uintptr) { cfRelease(surf) }

// IOSurfaceInUse reports whether CoreAnimation/Metal still holds an active use count on surf.
func IOSurfaceInUse(surf uintptr) bool {
	if surf == 0 || symIOSurfaceIsInUse == 0 {
		return false
	}
	return c0rt.GP1(symIOSurfaceIsInUse, surf)&0xFF != 0
}

func fnMTLCreateSystemDefaultDevice() uintptr { return c0rt.GP0(symMTLCreateSystemDefaultDev) }

func fnDispatchDataCreate(buffer unsafe.Pointer, size uintptr, queue, destructor uintptr) uintptr {
	r := c0rt.GP4(symDispatchDataCreate, uintptr(buffer), size, queue, destructor)
	runtime.KeepAlive(buffer)
	return r
}

func fnDispatchRelease(obj uintptr) { c0rt.GP1(symDispatchRelease, obj) }

func pthreadSetQoS(class uint32, relativePriority int32) {
	if symPthreadSetQoS != 0 {
		c0rt.GP2(symPthreadSetQoS, uintptr(class), uintptr(relativePriority))
	}
}

func poolPush() uintptr    { return c0rt.GP0(poolPushAddr) }
func poolPop(pool uintptr) { c0rt.GP1(poolPopAddr, pool) }

func msg0(obj id, s sel) id { return id(c0rt.GP2(msgSendAddr, uintptr(obj), uintptr(s))) }

//go:uintptrescapes
func msg1(obj id, s sel, a1 uintptr) id {
	return id(c0rt.GP3(msgSendAddr, uintptr(obj), uintptr(s), a1))
}

//go:uintptrescapes
func msg2(obj id, s sel, a1, a2 uintptr) id {
	return id(c0rt.GP4(msgSendAddr, uintptr(obj), uintptr(s), a1, a2))
}

//go:uintptrescapes
func msg3(obj id, s sel, a1, a2, a3 uintptr) id {
	return id(c0rt.GP5(msgSendAddr, uintptr(obj), uintptr(s), a1, a2, a3))
}

//go:uintptrescapes
func msg4(obj id, s sel, a1, a2, a3, a4 uintptr) id {
	return id(c0rt.GP6(msgSendAddr, uintptr(obj), uintptr(s), a1, a2, a3, a4))
}

//go:uintptrescapes
func msg5(obj id, s sel, a1, a2, a3, a4, a5 uintptr) id {
	return id(c0rt.GP7(msgSendAddr, uintptr(obj), uintptr(s), a1, a2, a3, a4, a5))
}

func msgPtr0(obj id, s sel) unsafe.Pointer {
	r := c0rt.GP2(msgSendAddr, uintptr(obj), uintptr(s))
	return *(*unsafe.Pointer)(unsafe.Pointer(&r))
}

//c0:objc msgSend=msgSendAddr noreenter
var (
	//c0:sel setDrawableSize:
	objcSetDrawableSize func(layer id, sz cgSize)
	//c0:sel setClearColor:
	objcSetClearColor func(att id, cc mtlClearColor)
	//c0:sel setClearDepth:
	setClearDepth func(att id, d float64)
	//c0:sel setViewport:
	setViewport func(enc id, vp mtlViewport)
	//c0:sel setScissorRect:
	setScissor func(enc id, sc mtlScissorRect)
	//c0:sel dispatchThreadgroups:threadsPerThreadgroup:
	dispatchThreadgroups func(ce id, grid, tg mtlSize)
	//c0:sel replaceRegion:mipmapLevel:withBytes:bytesPerRow:
	texReplaceRegion func(tex id, reg mtlRegion, level uint64, bytes unsafe.Pointer, bpr uint64)
	//c0:sel getBytes:bytesPerRow:fromRegion:mipmapLevel:
	texGetBytes func(tex id, dst unsafe.Pointer, bpr uint64, reg mtlRegion, level uint64)
	//c0:sel copyFromBuffer:sourceOffset:sourceBytesPerRow:sourceBytesPerImage:sourceSize:toTexture:destinationSlice:destinationLevel:destinationOrigin:
	blitCopyBufferToTexture func(blit, srcBuf id, srcOff, srcBPR, srcBPI uint64, sz mtlSize, dstTex id, dstSlice, dstLevel uint64, origin mtlOrigin)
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
	mtlPixelFormatRG8Unorm             uint64 = 30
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
	clsCATransaction               objc.Class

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
	selNewTextureWithDescIOSurfacePlane       sel
	selIOSurface                              sel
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
	selWaitUntilScheduled              sel
	selPresent                         sel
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

	// CAMetalLayer and CATransaction selectors
	selSetDevice                    sel
	selSetMaximumDrawableCount      sel
	selSetDisplaySyncEnabled        sel
	selSetFramebufferOnly           sel
	selSetAllowsNextDrawableTimeout sel
	selSetPresentsWithTransaction   sel
	selNextDrawable                 sel
	selTexture                      sel
	selWidth                        sel
	selHeight                       sel
	selBegin                        sel
	selSetDisableActions            sel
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
	libCF = mustDlopen("/System/Library/Frameworks/CoreFoundation.framework/CoreFoundation")
	libIOSurface = mustDlopen("/System/Library/Frameworks/IOSurface.framework/IOSurface")
	libQuartz = mustDlopen("/System/Library/Frameworks/QuartzCore.framework/QuartzCore")
	libMetal = mustDlopen("/System/Library/Frameworks/Metal.framework/Metal")

	symCFRetain = mustDlsym(libCF, "CFRetain")
	symCFRelease = mustDlsym(libCF, "CFRelease")
	symCFNumberCreate = mustDlsym(libCF, "CFNumberCreate")
	symCFDictionaryCreate = mustDlsym(libCF, "CFDictionaryCreate")
	symCFStringCreateWithCString = mustDlsym(libCF, "CFStringCreateWithCString")
	symCFTypeDictKeyCB = mustDlsym(libCF, "kCFTypeDictionaryKeyCallBacks")
	symCFTypeDictValCB = mustDlsym(libCF, "kCFTypeDictionaryValueCallBacks")

	symIOSurfaceCreate = mustDlsym(libIOSurface, "IOSurfaceCreate")
	symIOSurfaceGetID = mustDlsym(libIOSurface, "IOSurfaceGetID")
	symIOSurfaceGetWidth = mustDlsym(libIOSurface, "IOSurfaceGetWidth")
	symIOSurfaceGetHeight = mustDlsym(libIOSurface, "IOSurfaceGetHeight")
	symIOSurfaceGetPixelFormat = mustDlsym(libIOSurface, "IOSurfaceGetPixelFormat")
	symIOSurfaceGetPlaneCount = mustDlsym(libIOSurface, "IOSurfaceGetPlaneCount")
	symIOSurfaceIncrementUseCount = mustDlsym(libIOSurface, "IOSurfaceIncrementUseCount")
	symIOSurfaceDecrementUseCount = mustDlsym(libIOSurface, "IOSurfaceDecrementUseCount")
	symIOSurfaceIsInUse = mustDlsym(libIOSurface, "IOSurfaceIsInUse")
	symIOSurfaceLock = mustDlsym(libIOSurface, "IOSurfaceLock")
	symIOSurfaceUnlock = mustDlsym(libIOSurface, "IOSurfaceUnlock")
	symIOSurfaceGetBaseAddress = mustDlsym(libIOSurface, "IOSurfaceGetBaseAddress")
	symIOSurfaceGetBytesPerRow = mustDlsym(libIOSurface, "IOSurfaceGetBytesPerRow")
	symIOSurfaceGetBaseAddressOfPlane = mustDlsym(libIOSurface, "IOSurfaceGetBaseAddressOfPlane")
	symIOSurfaceGetBytesPerRowOfPlane = mustDlsym(libIOSurface, "IOSurfaceGetBytesPerRowOfPlane")
	symIOSurfaceGetWidthOfPlane = mustDlsym(libIOSurface, "IOSurfaceGetWidthOfPlane")
	symIOSurfaceGetHeightOfPlane = mustDlsym(libIOSurface, "IOSurfaceGetHeightOfPlane")

	msgSendAddr = mustDlsym(libObjc, "objc_msgSend")
	symMTLCreateSystemDefaultDev = mustDlsym(libMetal, "MTLCreateSystemDefaultDevice")
	symDispatchDataCreate = mustDlsym(libSystem, "dispatch_data_create")
	symDispatchRelease = mustDlsym(libSystem, "dispatch_release")
	if qosAddr, qerr := purego.Dlsym(libSystem, "pthread_set_qos_class_self_np"); qerr == nil && qosAddr != 0 {
		symPthreadSetQoS = qosAddr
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
	clsCATransaction = objc.GetClass("CATransaction")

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
	selNewTextureWithDescIOSurfacePlane = objc.RegisterName("newTextureWithDescriptor:iosurface:plane:")
	selIOSurface = objc.RegisterName("iosurface")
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
	selWaitUntilScheduled = objc.RegisterName("waitUntilScheduled")
	selPresent = objc.RegisterName("present")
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
	selSetPresentsWithTransaction = objc.RegisterName("setPresentsWithTransaction:")
	selNextDrawable = objc.RegisterName("nextDrawable")
	selTexture = objc.RegisterName("texture")
	selWidth = objc.RegisterName("width")
	selHeight = objc.RegisterName("height")
	selBegin = objc.RegisterName("begin")
	selSetDisableActions = objc.RegisterName("setDisableActions:")
}

func setLayerDrawableSizeAtomic(layer id, w, h float64) {
	if clsCATransaction != 0 {
		msg0(id(clsCATransaction), selBegin)
		msg1(id(clsCATransaction), selSetDisableActions, 1)
		setLayerDrawableSize(layer, w, h)
		msg0(id(clsCATransaction), selCommit)
		return
	}
	setLayerDrawableSize(layer, w, h)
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

func setClearColor(att id, r, g, b, a float64) {
	objcSetClearColor(att, mtlClearColor{R: r, G: g, B: b, A: a})
}

func blitCopyTextureToTexture(blit, srcTex id, srcOrigin mtlOrigin, sz mtlSize, dstTex id, dstOrigin mtlOrigin) {
	objcBlitCopyTextureToTexture(blit, srcTex, 0, 0, srcOrigin, sz, dstTex, 0, 0, dstOrigin)
}

// bindScratch holds preallocated batch-binding arrays for Metal encoders.
type bindScratch struct {
	vbufs [8]uintptr
	voffs [8]uintptr
	fbufs [8]uintptr
	foffs [8]uintptr
	ftexs [64]uintptr
}

func (c *bindScratch) setVertexBuffers(enc id, start, count uint64) {
	objcSetVertexBuffers(enc, &c.vbufs[0], &c.voffs[0], start, count)
}
func (c *bindScratch) setFragmentBuffers(enc id, start, count uint64) {
	objcSetFragmentBuffers(enc, &c.fbufs[0], &c.foffs[0], start, count)
}
func (c *bindScratch) setFragmentTextures(enc id, start, count uint64) {
	objcSetFragmentTextures(enc, &c.ftexs[0], start, count)
}
