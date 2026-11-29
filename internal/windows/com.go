//go:build windows && (amd64 || arm64)

package windows

import (
	"fmt"
	"sync"
	"syscall"
	"unsafe"

	"github.com/ebitengine/purego"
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

var floatMethods sync.Map // method entry → func(uintptr, float64) uintptr

// comCallFloat calls method i of obj, which takes a double. syscall does
// not pass floating point arguments on ARM64, purego does, as for
// DirectWrite in internal/text.
func comCallFloat(obj uintptr, i int, f float64) uintptr {
	fn := *(*uintptr)(unsafe.Add(native(*(*uintptr)(native(obj))), i*int(unsafe.Sizeof(uintptr(0)))))
	m, ok := floatMethods.Load(fn)
	if !ok {
		var call func(uintptr, float64) uintptr
		purego.RegisterFunc(&call, fn)
		m, _ = floatMethods.LoadOrStore(fn, call)
	}
	return m.(func(uintptr, float64) uintptr)(obj, f)
}

var float32Methods sync.Map // method entry → func(uintptr, float32) uintptr

// comCallFloat32 calls method i of obj, which takes a float, as
// comCallFloat does.
func comCallFloat32(obj uintptr, i int, f float32) uintptr {
	fn := *(*uintptr)(unsafe.Add(native(*(*uintptr)(native(obj))), i*int(unsafe.Sizeof(uintptr(0)))))
	m, ok := float32Methods.Load(fn)
	if !ok {
		var call func(uintptr, float32) uintptr
		purego.RegisterFunc(&call, fn)
		m, _ = float32Methods.LoadOrStore(fn, call)
	}
	return m.(func(uintptr, float32) uintptr)(obj, f)
}

var animSegMethods sync.Map

func comCallAnimSeg(obj uintptr, i int, a float64, b, c, d, e float32) uintptr {
	fn := *(*uintptr)(unsafe.Add(native(*(*uintptr)(native(obj))), i*int(unsafe.Sizeof(uintptr(0)))))
	m, ok := animSegMethods.Load(fn)
	if !ok {
		var call func(uintptr, float64, float32, float32, float32, float32) uintptr
		purego.RegisterFunc(&call, fn)
		m, _ = animSegMethods.LoadOrStore(fn, call)
	}
	return m.(func(uintptr, float64, float32, float32, float32, float32) uintptr)(obj, a, b, c, d, e)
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
