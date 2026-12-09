//go:build windows && (amd64 || arm64)

package d3d12

import (
	"fmt"
	"runtime"
	"syscall"
	"unsafe"
)

type dxcCompiler struct {
	utils    uintptr
	compiler uintptr
}

func newDXCCompiler() (*dxcCompiler, error) {
	if procDxcCreateInstance == nil || procDxcCreateInstance.Find() != nil {
		return nil, fmt.Errorf("d3d12: dxcompiler.dll (SM 6.6 DXIL compiler) not found")
	}
	var utils, comp uintptr
	hr, _, _ := procDxcCreateInstance.Call(
		uintptr(unsafe.Pointer(&clsidDxcUtils)),
		uintptr(unsafe.Pointer(&iidIDxcUtils)),
		uintptr(unsafe.Pointer(&utils)),
	)
	if failed(hr) || utils == 0 {
		return nil, hrErr("DxcCreateInstance(IDxcUtils)", hr)
	}
	hr, _, _ = procDxcCreateInstance.Call(
		uintptr(unsafe.Pointer(&clsidDxcCompiler)),
		uintptr(unsafe.Pointer(&iidIDxcCompiler3)),
		uintptr(unsafe.Pointer(&comp)),
	)
	if failed(hr) || comp == 0 {
		releaseCOM(utils)
		return nil, hrErr("DxcCreateInstance(IDxcCompiler3)", hr)
	}
	return &dxcCompiler{utils: utils, compiler: comp}, nil
}

func (c *dxcCompiler) close() {
	if c == nil {
		return
	}
	releaseCOM(c.compiler)
	releaseCOM(c.utils)
	c.compiler, c.utils = 0, 0
}

func utf16Ptr(s string) (*uint16, []uint16) {
	u, _ := syscall.UTF16FromString(s)
	return &u[0], u
}

func (c *dxcCompiler) compile(src, entry, profile string) ([]byte, error) {
	if c == nil || c.compiler == 0 || len(src) == 0 {
		return nil, fmt.Errorf("d3d12: invalid DXC compiler or empty HLSL source")
	}
	srcBytes := []byte(src)
	buf := dxcBuffer{
		Ptr:      uintptr(unsafe.Pointer(&srcBytes[0])),
		Size:     uintptr(len(srcBytes)),
		Encoding: dxcCPUTF8,
	}
	pFile, keepFile := utf16Ptr("shaders.hlsl")
	pE, keepE := utf16Ptr("-E")
	pEntry, keepEntry := utf16Ptr(entry)
	pT, keepT := utf16Ptr("-T")
	pProf, keepProf := utf16Ptr(profile)
	pOpt, keepOpt := utf16Ptr("-O3")
	pHV, keepHV := utf16Ptr("-HV")
	p2021, keep2021 := utf16Ptr("2021")

	args := [8]*uint16{pFile, pE, pEntry, pT, pProf, pOpt, pHV, p2021}
	var resObj uintptr
	hr := com7(c.compiler, slotDxcCompiler3Compile,
		uintptr(unsafe.Pointer(&buf)),
		uintptr(unsafe.Pointer(&args[0])),
		uintptr(len(args)),
		0,
		uintptr(unsafe.Pointer(&iidIDxcResult)),
		uintptr(unsafe.Pointer(&resObj)),
	)
	runtime.KeepAlive(srcBytes)
	runtime.KeepAlive(keepFile)
	runtime.KeepAlive(keepE)
	runtime.KeepAlive(keepEntry)
	runtime.KeepAlive(keepT)
	runtime.KeepAlive(keepProf)
	runtime.KeepAlive(keepOpt)
	runtime.KeepAlive(keepHV)
	runtime.KeepAlive(keep2021)
	if failed(hr) || resObj == 0 {
		return nil, hrErr("IDxcCompiler3::Compile("+entry+")", hr)
	}
	defer releaseCOM(resObj)

	var status uint32
	_ = com2(resObj, slotDxcResultGetStatus, uintptr(unsafe.Pointer(&status)))
	if int32(status) < 0 {
		errMsg := dxcResultErrors(resObj)
		return nil, fmt.Errorf("d3d12: DXC compile %s (%s) failed (%#08x): %s", entry, profile, status, errMsg)
	}
	var blob uintptr
	hr = com5(resObj, slotDxcResultGetOutput, dxcOutObject, uintptr(unsafe.Pointer(&iidID3DBlob)), uintptr(unsafe.Pointer(&blob)), 0)
	if failed(hr) || blob == 0 {
		return nil, hrErr("IDxcResult::GetOutput(DXC_OUT_OBJECT)", hr)
	}
	defer releaseCOM(blob)
	ptr := com1Ptr(blob, slotBlobGetPtr)
	sz := int(com1(blob, slotBlobGetSize))
	if ptr == nil || sz <= 0 {
		return nil, fmt.Errorf("d3d12: empty DXIL output for %s", entry)
	}
	out := make([]byte, sz)
	copy(out, unsafe.Slice((*byte)(ptr), sz))
	return out, nil
}

func com1Ptr(obj uintptr, slot int) unsafe.Pointer {
	p := com1(obj, slot)
	return *(*unsafe.Pointer)(unsafe.Pointer(&p))
}

func dxcResultErrors(resObj uintptr) string {
	var errBlob uintptr
	hr := com5(resObj, slotDxcResultGetOutput, dxcOutErrors, uintptr(unsafe.Pointer(&iidIDxcBlobUtf8)), uintptr(unsafe.Pointer(&errBlob)), 0)
	if failed(hr) || errBlob == 0 {
		return ""
	}
	defer releaseCOM(errBlob)
	ptr := com1Ptr(errBlob, slotBlobGetPtr)
	sz := int(com1(errBlob, slotBlobGetSize))
	if ptr == nil || sz <= 0 {
		return ""
	}
	return string(unsafe.Slice((*byte)(ptr), sz))
}
