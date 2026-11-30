//go:build windows

// Package device creates Direct3D 11 devices: the device of package d3d11's
// renderer, and that of the Windows backend, which shows the controls of
// windows with a material through DirectComposition without the renderer.
// It depends on nothing of Etch, so apps that draw no native UI link none
// of the renderer.
package device

import (
	"fmt"
	"sync"
	"sync/atomic"
	"syscall"
	"unsafe"
)

var (
	sysDirOnce sync.Once
	sysDirVal  string

	procD3D11CreateDevice        = syscall.NewLazyDLL(SystemDir() + `\d3d11.dll`).NewProc("D3D11CreateDevice")
	procDCompositionCreateDevice = syscall.NewLazyDLL(SystemDir() + `\dcomp.dll`).NewProc("DCompositionCreateDevice")

	coreIIDIDXGIDevice         = [16]byte{0xfa, 0x77, 0xec, 0x54, 0x77, 0x13, 0xe6, 0x44, 0x8c, 0x32, 0x88, 0xfd, 0x5f, 0x44, 0xc8, 0x4c}
	coreIIDIDCompositionDevice = [16]byte{0x3a, 0xa9, 0x7e, 0xc3, 0xaa, 0xe7, 0x0d, 0x45, 0xb1, 0x6f, 0x97, 0x46, 0xcb, 0x04, 0x07, 0xf3}

	sharedMu   sync.Mutex
	sharedCore *Core
)

const (
	vtblQueryInterface       = 0
	vtblAddRef               = 1
	vtblRelease              = 2
	vtblGetDeviceRemovedReas = 39 // ID3D11Device::GetDeviceRemovedReason
)

// SystemDir returns the system directory, which system DLLs load from,
// never from the application directory or the search path.
func SystemDir() string {
	sysDirOnce.Do(func() {
		var buf [260]uint16
		n, _, _ := syscall.NewLazyDLL("kernel32.dll").NewProc("GetSystemDirectoryW").Call(uintptr(unsafe.Pointer(&buf[0])), uintptr(len(buf)))
		if n == 0 || int(n) >= len(buf) {
			sysDirVal = `C:\Windows\System32`
			return
		}
		sysDirVal = syscall.UTF16ToString(buf[:n])
	})
	return sysDirVal
}

// Core owns a Direct3D 11 device, immediate context, context mutex, and lazy
// DirectComposition device shared between internal/windows composition surfaces
// and internal/gpu/d3d11 GPU rendering.
type Core struct {
	d3dDev       uintptr
	d3dCtx       uintptr
	dcompDev     uintptr
	featureLevel uint32
	software     bool

	ctxMu      sync.Mutex
	refs       atomic.Int32
	lost       atomic.Bool
	lostReason atomic.Uint32
}

// Shared returns a reference-counted process-wide D3D11 Core (trying Feature
// Levels 11_0, 10_1, 10_0 on hardware then WARP). Callers must invoke Release
// when finished.
func Shared() (*Core, error) {
	sharedMu.Lock()
	defer sharedMu.Unlock()
	if sharedCore != nil && !sharedCore.lost.Load() && sharedCore.refs.Load() > 0 {
		sharedCore.refs.Add(1)
		return sharedCore, nil
	}
	d3dDev, d3dCtx, fl, sw, err := createWithLevel(0, fl11And10, hardware, warp)
	if err != nil {
		return nil, err
	}
	c := &Core{
		d3dDev:       d3dDev,
		d3dCtx:       d3dCtx,
		featureLevel: fl,
		software:     sw,
	}
	c.refs.Store(1)
	sharedCore = c
	return c, nil
}

// DCompAvailable reports whether dcomp.dll and DCompositionCreateDevice exist.
func DCompAvailable() bool {
	return procDCompositionCreateDevice.Find() == nil
}

// D3DDev returns the underlying ID3D11Device pointer.
func (c *Core) D3DDev() uintptr { return c.d3dDev }

// D3DCtx returns the underlying immediate ID3D11DeviceContext pointer.
func (c *Core) D3DCtx() uintptr { return c.d3dCtx }

// FeatureLevel returns the negotiated Direct3D feature level (e.g. 0xb000).
func (c *Core) FeatureLevel() uint32 { return c.featureLevel }

// Software reports whether the device uses Windows WARP rasterization.
func (c *Core) Software() bool { return c.software }

// LockContext acquires exclusive access to the shared immediate device context.
func (c *Core) LockContext() { c.ctxMu.Lock() }

// UnlockContext releases exclusive access to the shared immediate device context.
func (c *Core) UnlockContext() { c.ctxMu.Unlock() }

// IsLost reports whether device removal or reset has been recorded on c.
func (c *Core) IsLost() bool {
	return c == nil || c.lost.Load()
}

// LostReason returns the last recorded DXGI/D3D11 device removed HRESULT.
func (c *Core) LostReason() uint32 {
	if c == nil {
		return 0
	}
	return c.lostReason.Load()
}

// MarkLost queries ID3D11Device::GetDeviceRemovedReason, marks c as lost, and
// invalidates the process-wide shared singleton.
func (c *Core) MarkLost() uintptr {
	if c == nil {
		return 0
	}
	c.ctxMu.Lock()
	var reason uintptr
	if c.d3dDev != 0 {
		reason = comCall(c.d3dDev, vtblGetDeviceRemovedReas)
		if int32(uint32(reason)) < 0 {
			c.lostReason.Store(uint32(reason))
		}
	}
	if c.lostReason.Load() == 0 {
		c.lostReason.Store(0x887A0005) // DXGI_ERROR_DEVICE_REMOVED
	}
	c.lost.Store(true)
	c.ctxMu.Unlock()

	sharedMu.Lock()
	if sharedCore == c {
		sharedCore = nil
	}
	sharedMu.Unlock()
	return reason
}

// AcquireDComp lazily creates and returns an AddRef'd IDCompositionDevice
// associated with c's DXGI device. Callers must Release the returned pointer.
func (c *Core) AcquireDComp() (uintptr, error) {
	if c == nil {
		return 0, fmt.Errorf("d3d11/device: Core is nil")
	}
	c.ctxMu.Lock()
	defer c.ctxMu.Unlock()
	if c.lost.Load() {
		return 0, fmt.Errorf("d3d11/device: device lost (%#08x)", c.lostReason.Load())
	}
	if c.d3dDev == 0 {
		return 0, fmt.Errorf("d3d11/device: Core is closed")
	}
	if c.dcompDev == 0 {
		if err := procDCompositionCreateDevice.Find(); err != nil {
			return 0, fmt.Errorf("d3d11/device: dcomp.dll unavailable: %w", err)
		}
		var dxgiDev uintptr
		hr := comCall(c.d3dDev, vtblQueryInterface, uintptr(unsafe.Pointer(&coreIIDIDXGIDevice[0])), uintptr(unsafe.Pointer(&dxgiDev)))
		if int32(uint32(hr)) < 0 || dxgiDev == 0 {
			return 0, fmt.Errorf("d3d11/device: QueryInterface(IDXGIDevice): %#08x", uint32(hr))
		}
		var dcompDev uintptr
		hr, _, _ = procDCompositionCreateDevice.Call(dxgiDev, uintptr(unsafe.Pointer(&coreIIDIDCompositionDevice[0])), uintptr(unsafe.Pointer(&dcompDev)))
		comCall(dxgiDev, vtblRelease)
		if int32(uint32(hr)) < 0 || dcompDev == 0 {
			return 0, fmt.Errorf("d3d11/device: DCompositionCreateDevice: %#08x", uint32(hr))
		}
		c.dcompDev = dcompDev
	}
	comCall(c.dcompDev, vtblAddRef)
	return c.dcompDev, nil
}

// Release drops one reference to c, releasing underlying COM objects when 0.
func (c *Core) Release() {
	if c == nil {
		return
	}
	if c.refs.Add(-1) != 0 {
		return
	}
	sharedMu.Lock()
	if sharedCore == c {
		sharedCore = nil
	}
	sharedMu.Unlock()

	c.ctxMu.Lock()
	for _, p := range []*uintptr{&c.dcompDev, &c.d3dCtx, &c.d3dDev} {
		if *p != 0 {
			comCall(*p, vtblRelease)
			*p = 0
		}
	}
	c.ctxMu.Unlock()
}

// New creates a Direct3D 11 device and its immediate context, on the GPU
// or, when there is none, with Windows' software rasterizer (WARP), which
// software reports. The caller releases the device and the context.
func New() (device, context uintptr, software bool, err error) {
	return create(0, fl11And10, hardware, warp)
}

// NewFeatureLevel11 creates a Direct3D 11 device and immediate context
// requiring Feature Level 11_0 (0xb000) for Shader Model 5.0 shaders, falling
// back from hardware to WARP if the GPU only supports Feature Level 10_x.
func NewFeatureLevel11() (device, context uintptr, software bool, err error) {
	return create(0, fl11Only, hardware, warp)
}

var (
	fl11And10 = []uint32{0xb000, 0xa100, 0xa000} // 11_0, 10_1, 10_0
	fl11Only  = []uint32{0xb000}                 // 11_0
)

// The drivers create tries, in order.
const hardware, warp = 1, 5

func comCall(obj uintptr, slot int, args ...uintptr) uintptr {
	vtbl := *(*uintptr)(*(*unsafe.Pointer)(unsafe.Pointer(&obj)))
	fn := *(*uintptr)(unsafe.Add(*(*unsafe.Pointer)(unsafe.Pointer(&vtbl)), slot*int(unsafe.Sizeof(uintptr(0)))))
	switch len(args) {
	case 0:
		r, _, _ := syscall.SyscallN(fn, obj)
		return r
	case 2:
		r, _, _ := syscall.SyscallN(fn, obj, args[0], args[1])
		return r
	default:
		all := append([]uintptr{obj}, args...)
		r, _, _ := syscall.SyscallN(fn, all...)
		return r
	}
}

func create(flags uintptr, levels []uint32, drivers ...uintptr) (device, context uintptr, software bool, err error) {
	device, context, _, software, err = createWithLevel(flags, levels, drivers...)
	return device, context, software, err
}

func createWithLevel(flags uintptr, levels []uint32, drivers ...uintptr) (device, context uintptr, level uint32, software bool, err error) {
	if err := procD3D11CreateDevice.Find(); err != nil {
		return 0, 0, 0, false, err
	}
	const bgraSupport = 0x20
	var hr uintptr
	for _, driver := range drivers {
		hr, _, _ = procD3D11CreateDevice.Call(0, driver, 0, bgraSupport|flags,
			uintptr(unsafe.Pointer(&levels[0])), uintptr(len(levels)), 7,
			uintptr(unsafe.Pointer(&device)), uintptr(unsafe.Pointer(&level)), uintptr(unsafe.Pointer(&context)))
		if int32(uint32(hr)) >= 0 {
			return device, context, level, driver == warp, nil
		}
	}
	return 0, 0, 0, false, fmt.Errorf("d3d11: cannot create a device: %#x", uint32(hr))
}
