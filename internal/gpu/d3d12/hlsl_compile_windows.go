//go:build windows && (amd64 || arm64)

package d3d12

import (
	"fmt"
	"runtime"
	"unsafe"
)

const (
	d3dCompileEnableStrictness = 1 << 11
)

func cstrBytes(s string) []byte {
	b := make([]byte, len(s)+1)
	copy(b, s)
	return b
}

// compileHLSL compiles HLSL Shader Model 5.1 source to DXBC bytecode using the
// inbox Windows d3dcompiler_47.dll (D3DCompile) with zero external SDK DLLs.
func compileHLSL(src, entry, profile string) ([]byte, error) {
	if len(src) == 0 || procD3DCompile == nil || procD3DCompile.Find() != nil {
		return nil, fmt.Errorf("d3d12: d3dcompiler_47.dll D3DCompile unavailable or empty HLSL source")
	}
	srcBytes := []byte(src)
	srcName := cstrBytes("shaders.hlsl")
	entryBytes := cstrBytes(entry)
	profBytes := cstrBytes(profile)

	var codeBlob, errBlob uintptr
	hr, _, _ := procD3DCompile.Call(
		uintptr(unsafe.Pointer(&srcBytes[0])),
		uintptr(len(srcBytes)),
		uintptr(unsafe.Pointer(&srcName[0])),
		0,
		0,
		uintptr(unsafe.Pointer(&entryBytes[0])),
		uintptr(unsafe.Pointer(&profBytes[0])),
		d3dCompileEnableStrictness,
		0,
		uintptr(unsafe.Pointer(&codeBlob)),
		uintptr(unsafe.Pointer(&errBlob)),
	)
	runtime.KeepAlive(srcBytes)
	runtime.KeepAlive(srcName)
	runtime.KeepAlive(entryBytes)
	runtime.KeepAlive(profBytes)

	var errMsg string
	if errBlob != 0 {
		ptr := com1Ptr(errBlob, slotBlobGetPtr)
		sz := int(com1(errBlob, slotBlobGetSize))
		if ptr != nil && sz > 0 {
			errMsg = string(unsafe.Slice((*byte)(ptr), sz))
		}
		releaseCOM(errBlob)
	}
	if failed(hr) || codeBlob == 0 {
		if errMsg != "" {
			return nil, fmt.Errorf("d3d12: D3DCompile %s (%s) failed (%#08x): %s", entry, profile, uint32(hr), errMsg)
		}
		return nil, hrErr("D3DCompile("+entry+","+profile+")", hr)
	}
	defer releaseCOM(codeBlob)

	ptr := com1Ptr(codeBlob, slotBlobGetPtr)
	sz := int(com1(codeBlob, slotBlobGetSize))
	if ptr == nil || sz <= 0 {
		return nil, fmt.Errorf("d3d12: empty DXBC output for %s (%s)", entry, profile)
	}
	out := make([]byte, sz)
	copy(out, unsafe.Slice((*byte)(ptr), sz))
	return out, nil
}

func com1Ptr(obj uintptr, slot int) unsafe.Pointer {
	p := com1(obj, slot)
	return *(*unsafe.Pointer)(unsafe.Pointer(&p))
}
