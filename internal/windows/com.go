//go:build windows && (amd64 || arm64)

package windows

import (
	"fmt"
	"syscall"
	"unsafe"
)

// comCall calls method i of the COM interface obj. Pointers converted to
// uintptr in the call stay valid until it returns (go:uintptrescapes).
//
//go:uintptrescapes
func comCall(obj uintptr, i int, args ...uintptr) uintptr {
	vtbl := *(*uintptr)(native(obj))
	fn := *(*uintptr)(unsafe.Add(native(vtbl), i*int(unsafe.Sizeof(uintptr(0)))))
	var a [16]uintptr
	a[0] = obj
	n := copy(a[1:], args)
	r, _, _ := syscall.SyscallN(fn, a[:n+1]...)
	return r
}

func failed(hr uintptr) bool { return int32(uint32(hr)) < 0 }

func hresultError(what string, hr uintptr) error {
	return fmt.Errorf("etch: %s failed (HRESULT %#08x)", what, uint32(hr))
}

func addRef(obj uintptr) {
	if obj != 0 {
		comCall(obj, 1)
	}
}

func release(obj uintptr) {
	if obj != 0 {
		comCall(obj, 2)
	}
}

// queryInterface returns obj's implementation of iid, or 0.
func queryInterface(obj uintptr, iid *GUID) uintptr {
	if obj == 0 {
		return 0
	}
	var out uintptr
	if failed(comCall(obj, 0, uintptr(unsafe.Pointer(iid)), uintptr(unsafe.Pointer(&out)))) {
		return 0
	}
	return out
}

// memStream returns a new IStream holding a copy of data.
func memStream(data []byte) uintptr {
	var p *byte
	if len(data) > 0 {
		p = &data[0]
	}
	s, _, _ := procSHCreateMemStream.Call(uintptr(unsafe.Pointer(p)), uintptr(len(data)))
	return s
}
