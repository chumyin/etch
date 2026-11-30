//go:build windows

package d3d11

import (
	"fmt"
	"strings"
	"syscall"
	"unsafe"

	"github.com/ekesti/etch/internal/gpu/d3d11/device"
)

var (
	sysDir = device.SystemDir()

	dllD3DCompiler = syscall.NewLazyDLL(sysDir + `\d3dcompiler_47.dll`)
	dllDComp       = syscall.NewLazyDLL(sysDir + `\dcomp.dll`)
	dllKernel32    = syscall.NewLazyDLL(sysDir + `\kernel32.dll`)

	procD3DCompile               = dllD3DCompiler.NewProc("D3DCompile")
	procDCompositionCreateDevice = dllDComp.NewProc("DCompositionCreateDevice")
	procWaitForSingleObjectEx    = dllKernel32.NewProc("WaitForSingleObjectEx")
	procCloseHandle              = dllKernel32.NewProc("CloseHandle")
)

func nativePtr(addr uintptr) unsafe.Pointer {
	return *(*unsafe.Pointer)(unsafe.Pointer(&addr))
}

func comVtblFn(obj uintptr, slot int) uintptr {
	vtbl := *(*uintptr)(nativePtr(obj))
	return *(*uintptr)(unsafe.Add(nativePtr(vtbl), slot*int(unsafe.Sizeof(uintptr(0)))))
}

func comCall0(obj uintptr, slot int) uintptr {
	r, _, _ := syscall.SyscallN(comVtblFn(obj, slot), obj)
	return r
}

//go:uintptrescapes
func comCall1(obj uintptr, slot int, a0 uintptr) uintptr {
	r, _, _ := syscall.SyscallN(comVtblFn(obj, slot), obj, a0)
	return r
}

//go:uintptrescapes
func comCall2(obj uintptr, slot int, a0, a1 uintptr) uintptr {
	r, _, _ := syscall.SyscallN(comVtblFn(obj, slot), obj, a0, a1)
	return r
}

//go:uintptrescapes
func comCall3(obj uintptr, slot int, a0, a1, a2 uintptr) uintptr {
	r, _, _ := syscall.SyscallN(comVtblFn(obj, slot), obj, a0, a1, a2)
	return r
}

//go:uintptrescapes
func comCall4(obj uintptr, slot int, a0, a1, a2, a3 uintptr) uintptr {
	r, _, _ := syscall.SyscallN(comVtblFn(obj, slot), obj, a0, a1, a2, a3)
	return r
}

//go:uintptrescapes
func comCall5(obj uintptr, slot int, a0, a1, a2, a3, a4 uintptr) uintptr {
	r, _, _ := syscall.SyscallN(comVtblFn(obj, slot), obj, a0, a1, a2, a3, a4)
	return r
}

//go:uintptrescapes
func comCall6(obj uintptr, slot int, a0, a1, a2, a3, a4, a5 uintptr) uintptr {
	r, _, _ := syscall.SyscallN(comVtblFn(obj, slot), obj, a0, a1, a2, a3, a4, a5)
	return r
}

//go:uintptrescapes
func comCall8(obj uintptr, slot int, a0, a1, a2, a3, a4, a5, a6, a7 uintptr) uintptr {
	r, _, _ := syscall.SyscallN(comVtblFn(obj, slot), obj, a0, a1, a2, a3, a4, a5, a6, a7)
	return r
}

func comFailed(hr uintptr) bool {
	return int32(uint32(hr)) < 0
}

func hresultErr(what string, hr uintptr) error {
	return fmt.Errorf("d3d11: %s failed (HRESULT %#08x)", what, uint32(hr))
}

func comAddRef(obj uintptr) {
	if obj != 0 {
		comCall0(obj, vtblIUnknownAddRef)
	}
}

func comRelease(obj uintptr) {
	if obj != 0 {
		comCall0(obj, vtblIUnknownRelease)
	}
}

func comQueryInterface(obj uintptr, iid *GUID) uintptr {
	if obj == 0 {
		return 0
	}
	var out uintptr
	if comFailed(comCall2(obj, vtblIUnknownQueryInterface, uintptr(unsafe.Pointer(iid)), uintptr(unsafe.Pointer(&out)))) {
		return 0
	}
	return out
}

func d3dCompile(src, entry, target string) ([]byte, error) {
	if err := procD3DCompile.Find(); err != nil {
		return nil, fmt.Errorf("d3d11: d3dcompiler_47.dll D3DCompile unavailable: %w", err)
	}
	srcBytes := []byte(src)
	if len(srcBytes) == 0 {
		return nil, fmt.Errorf("d3d11: empty HLSL source for %s", entry)
	}
	srcName := []byte("shaders.hlsl\x00")
	entryZ := append([]byte(entry), 0)
	targetZ := append([]byte(target), 0)

	var codeBlob, errBlob uintptr
	flags1 := uintptr(d3dCompileEnableStrictness | d3dCompileOptimizationLevel3)
	hr, _, _ := procD3DCompile.Call(
		uintptr(unsafe.Pointer(&srcBytes[0])),
		uintptr(len(srcBytes)),
		uintptr(unsafe.Pointer(&srcName[0])),
		0,
		0,
		uintptr(unsafe.Pointer(&entryZ[0])),
		uintptr(unsafe.Pointer(&targetZ[0])),
		flags1,
		0,
		uintptr(unsafe.Pointer(&codeBlob)),
		uintptr(unsafe.Pointer(&errBlob)),
	)
	if errBlob != 0 {
		defer comRelease(errBlob)
	}
	if comFailed(hr) {
		msg := ""
		if errBlob != 0 {
			ptr := comCall0(errBlob, vtblID3DBlobGetBufferPointer)
			sz := comCall0(errBlob, vtblID3DBlobGetBufferSize)
			if ptr != 0 && sz > 0 {
				msg = strings.TrimRight(string(unsafe.Slice((*byte)(nativePtr(ptr)), int(sz))), "\x00")
			}
		}
		if codeBlob != 0 {
			comRelease(codeBlob)
		}
		if msg != "" {
			return nil, fmt.Errorf("d3d11: D3DCompile(%s, %s) failed (%#08x): %s", entry, target, uint32(hr), msg)
		}
		return nil, hresultErr(fmt.Sprintf("D3DCompile(%s, %s)", entry, target), hr)
	}
	if codeBlob == 0 {
		return nil, fmt.Errorf("d3d11: D3DCompile(%s, %s) returned null blob", entry, target)
	}
	defer comRelease(codeBlob)

	ptr := comCall0(codeBlob, vtblID3DBlobGetBufferPointer)
	sz := comCall0(codeBlob, vtblID3DBlobGetBufferSize)
	if ptr == 0 || sz == 0 {
		return nil, fmt.Errorf("d3d11: D3DCompile(%s, %s) returned empty bytecode", entry, target)
	}
	out := make([]byte, int(sz))
	copy(out, unsafe.Slice((*byte)(nativePtr(ptr)), int(sz)))
	return out, nil
}
