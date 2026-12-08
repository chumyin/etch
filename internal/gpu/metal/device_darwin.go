//go:build darwin

package metal

import (
	"fmt"
	"runtime"
	"sync"
	"sync/atomic"
	"unsafe"
)

var (
	sharedMu     sync.Mutex
	sharedDevice *Device
	prewarmOnce  sync.Once
)

// Device owns the shared Metal GPU device, command queue, precompiled shader
// library, sampler states, depth-stencil states, and compiled PSO cache.
type Device struct {
	mtlDev  id
	queue   id
	library id
	libMode librarySourceMode

	samplerLinear    id
	samplerTrilinear id
	samplerNearest   id

	dssDisabled               id
	dssOpaqueWrite            id
	dssTranslucentTest        id

	funcMu    sync.Mutex
	funcs     map[string]id
	customPSOMu sync.Mutex
	customPSOs  map[customPSOKey]customPSOEntry

	hasUnifiedMemory         bool
	supportsFramebufferFetch bool
	closed                   bool
}

// PrewarmSharedDevice starts SharedDevice initialization asynchronously so
// Metal device creation and shader library loading overlap with AppKit boot.
func PrewarmSharedDevice() {
	prewarmOnce.Do(func() {
		go func() {
			_, _ = SharedDevice()
		}()
	})
}

// SharedDevice returns a process-wide shared Metal Device initialized once on
// demand. Callers should not call Close on the shared singleton unless tearing
// down the application.
func SharedDevice() (*Device, error) {
	sharedMu.Lock()
	defer sharedMu.Unlock()
	if sharedDevice != nil && !sharedDevice.closed {
		return sharedDevice, nil
	}
	dev, err := NewDevice()
	if err != nil {
		return nil, err
	}
	sharedDevice = dev
	return dev, nil
}

// MTLDevice returns the underlying id<MTLDevice> handle for zero-copy native interop.
func (d *Device) MTLDevice() uintptr {
	if d == nil {
		return 0
	}
	return uintptr(d.mtlDev)
}

// MTLCommandQueue returns the shared id<MTLCommandQueue> handle for native interop.
func (d *Device) MTLCommandQueue() uintptr {
	if d == nil {
		return 0
	}
	return uintptr(d.queue)
}

// NewDevice creates an isolated Metal Device, command queue, shader library,
// samplers, and stencil states.
func NewDevice() (*Device, error) {
	runtime.LockOSThread()
	pool := poolPush()
	defer func() {
		poolPop(pool)
		runtime.UnlockOSThread()
	}()

	mtlDev := id(fnMTLCreateSystemDefaultDevice())
	if mtlDev == 0 {
		return nil, fmt.Errorf("metal: MTLCreateSystemDefaultDevice returned nil")
	}

	queue := msg0(mtlDev, selNewCommandQueue)
	if queue == 0 {
		releaseObj(mtlDev)
		return nil, fmt.Errorf("metal: failed to create MTLCommandQueue")
	}

	lib, mode, err := loadShaderLibrary(mtlDev)
	if err != nil {
		releaseObj(queue)
		releaseObj(mtlDev)
		return nil, err
	}

	d := &Device{
		mtlDev:                   mtlDev,
		queue:                    queue,
		library:                  lib,
		libMode:                  mode,
		funcs:                    make(map[string]id, 24),
		customPSOs:               make(map[customPSOKey]customPSOEntry, 8),
		hasUnifiedMemory:         msg0(mtlDev, selHasUnifiedMemory)&0xff != 0,
		supportsFramebufferFetch: msg1(mtlDev, selSupportsFamily, uintptr(mtlGPUFamilyApple1))&0xff != 0,
	}

	d.samplerLinear = d.createSampler(mtlSamplerMinMagFilterLinear, mtlSamplerMipFilterNotMipmapped)
	d.samplerTrilinear = d.createSampler(mtlSamplerMinMagFilterLinear, mtlSamplerMipFilterLinear)
	d.samplerNearest = d.createSampler(mtlSamplerMinMagFilterNearest, mtlSamplerMipFilterNotMipmapped)
	d.dssDisabled = d.createDepthStencilState(false, false, mtlCompareFunctionAlways, false)
	d.dssOpaqueWrite = d.createDepthStencilState(false, false, mtlCompareFunctionLess, true)
	d.dssTranslucentTest = d.createDepthStencilState(false, false, mtlCompareFunctionLess, false)

	// Pipeline functions and PSOs are compiled lazily in Wave 2 Metal 3.0/3.2 executor.
	return d, nil
}

func (d *Device) funcByName(name string) (id, error) {
	if d == nil || d.closed {
		return 0, fmt.Errorf("metal: device closed")
	}
	d.funcMu.Lock()
	defer d.funcMu.Unlock()
	if fn := d.funcs[name]; fn != 0 {
		return fn, nil
	}
	if d.library == 0 {
		return 0, fmt.Errorf("metal: missing shader function %q (no library)", name)
	}
	runtime.LockOSThread()
	pool := poolPush()
	fn := msg1(d.library, selNewFunctionWithName, uintptr(nsString(name)))
	poolPop(pool)
	runtime.UnlockOSThread()
	if fn == 0 {
		return 0, fmt.Errorf("metal: missing shader function %q", name)
	}
	d.funcs[name] = fn
	return fn, nil
}


// Close releases all Metal objects held by Device.
func (d *Device) Close() {
	if d == nil || d.closed {
		return
	}
	runtime.LockOSThread()
	pool := poolPush()
	defer runtime.UnlockOSThread()
	defer poolPop(pool)

	d.closed = true
	for _, fn := range d.funcs {
		releaseObj(fn)
	}
	clear(d.funcs)
	d.funcMu.Unlock()

	releaseObj(d.dssDisabled)
	releaseObj(d.dssOpaqueWrite)
	releaseObj(d.dssTranslucentTest)
	releaseObj(d.samplerLinear)
	releaseObj(d.samplerTrilinear)
	releaseObj(d.samplerNearest)
	releaseObj(d.library)
	releaseObj(d.queue)
	releaseObj(d.mtlDev)
}
