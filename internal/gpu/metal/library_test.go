//go:build darwin

package metal

import (
	"testing"
	"unsafe"
)

func TestMetalDeviceAndShaderLibraries(t *testing.T) {
	mtlDev := id(fnMTLCreateSystemDefaultDevice())
	if mtlDev == 0 {
		t.Fatal("MTLCreateSystemDefaultDevice returned 0")
	}
	defer releaseObj(mtlDev)

	// 1. Precompiled embedded .metallib path.
	libPre, mode, err := loadShaderLibrary(mtlDev)
	if err != nil || libPre == 0 {
		t.Fatalf("loadShaderLibrary (precompiled) failed: err=%v lib=%v", err, libPre)
	}
	if mode != libraryPrecompiled {
		t.Fatalf("expected libraryPrecompiled mode when digest matches, got %v", mode)
	}
	defer releaseObj(libPre)

	// 2. ETCH_SHADER_SOURCE=1 source compile fallback.
	t.Setenv("ETCH_SHADER_SOURCE", "1")
	libSrc, modeSrc, err := loadShaderLibrary(mtlDev)
	if err != nil || libSrc == 0 {
		t.Fatalf("loadShaderLibrary (source fallback) failed: err=%v lib=%v", err, libSrc)
	}
	if modeSrc != libraryCompiledFromSource {
		t.Fatalf("expected libraryCompiledFromSource with ETCH_SHADER_SOURCE=1, got %v", modeSrc)
	}
	releaseObj(libSrc)

	// 3. Complete MSL 3.0 custom fragment shader matching Naga [[user(loc0..11)]] ABI.
	const aotSrc = `#include <metal_stdlib>
using namespace metal;
struct CustomIn {
    float2 uv [[user(loc0)]];
    float2 local_px [[user(loc1)]];
    float2 size_px [[user(loc2), flat]];
    float4 color [[user(loc3), flat]];
    float4 u0 [[user(loc4), flat]];
    float4 u1 [[user(loc5), flat]];
    float4 u2 [[user(loc6), flat]];
    float4 radii_px [[user(loc7), flat]];
    uint pflags [[user(loc8), flat]];
    int clip_idx [[user(loc9), flat]];
    float2 screen_dip [[user(loc10)]];
    float scale [[user(loc11), flat]];
};
fragment float4 _etch_custom_fs(CustomIn in [[stage_in]],
    texture2d<float> t0 [[texture(0)]], sampler s0 [[sampler(0)]]) {
    return t0.sample(s0, in.uv) * in.color;
}`
	aotLib, err := compileLibraryFromSource(mtlDev, aotSrc)
	if err != nil || aotLib == 0 {
		t.Fatalf("compileLibraryFromSource(AOT MSL custom ABI) failed: err=%v", err)
	}
	if fn := msg1(aotLib, selNewFunctionWithName, uintptr(nsString("_etch_custom_fs"))); fn == 0 {
		releaseObj(aotLib)
		t.Fatal("compiled custom MSL library missing _etch_custom_fs")
	} else {
		releaseObj(fn)
	}
	releaseObj(aotLib)
}

func TestPuregoStructABIAroundTextureAndBlit(t *testing.T) {
	mtlDev := id(fnMTLCreateSystemDefaultDevice())
	if mtlDev == 0 {
		t.Fatal("MTLCreateSystemDefaultDevice returned 0")
	}
	defer releaseObj(mtlDev)

	queue := msg0(mtlDev, selNewCommandQueue)
	if queue == 0 {
		t.Fatal("newCommandQueue returned 0")
	}
	defer releaseObj(queue)

	// Create 4x4 Shared RGBA8 texture and write via replaceRegion, then copy to staging buffer & read back.
	desc := msg4(id(clsMTLTextureDescriptor), selTexture2DDescriptorWithPixelFormat,
		uintptr(mtlPixelFormatRGBA8Unorm), 4, 4, 0)
	msg1(desc, selSetStorageMode, uintptr(mtlStorageModeShared))
	msg1(desc, selSetUsage, uintptr(mtlTextureUsageShaderRead))

	tex := msg1(mtlDev, selNewTextureWithDescriptor, uintptr(desc))
	if tex == 0 {
		t.Fatal("newTextureWithDescriptor failed")
	}
	defer releaseObj(tex)

	srcPix := make([]byte, 4*4*4)
	for i := 0; i < len(srcPix); i += 4 {
		srcPix[i+0] = 0x11
		srcPix[i+1] = 0x22
		srcPix[i+2] = 0x33
		srcPix[i+3] = 0x44
	}
	reg := mtlRegion{Origin: mtlOrigin{0, 0, 0}, Size: mtlSize{4, 4, 1}}
	texReplaceRegion(tex, reg, 0, unsafe.Pointer(&srcPix[0]), 16)

	// Copy texture -> staging Shared buffer via blitCopyTextureToBuffer to verify multi-arg + 24B struct ABI.
	buf := msg2(mtlDev, selNewBufferWithLengthOptions, 64, uintptr(mtlResourceStorageModeShared))
	if buf == 0 {
		t.Fatal("newBufferWithLength failed")
	}
	defer releaseObj(buf)

	cmd := msg0(queue, selCommandBuffer)
	blit := msg0(cmd, selBlitCommandEncoder)
	blitCopyTextureToBuffer(blit, tex, 0, 0, mtlOrigin{0, 0, 0}, mtlSize{4, 4, 1}, buf, 0, 16, 64)
	msg0(blit, selEndEncoding)
	msg0(cmd, selCommit)
	msg0(cmd, selWaitUntilCompleted)

	// Verify readback both via texGetBytes AND via blit buffer contents.
	outPix := make([]byte, 64)
	texGetBytes(tex, unsafe.Pointer(&outPix[0]), 16, reg, 0)
	bufPtr := (*[64]byte)(msgPtr0(buf, selContents))
	for i := range srcPix {
		if outPix[i] != srcPix[i] {
			t.Fatalf("texGetBytes mismatch at %d: got %02x want %02x", i, outPix[i], srcPix[i])
		}
		if bufPtr[i] != srcPix[i] {
			t.Fatalf("blitCopyTextureToBuffer mismatch at %d: got %02x want %02x", i, bufPtr[i], srcPix[i])
		}
	}
}
