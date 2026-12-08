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
	dssStencilWrite           id
	dssStencilTest            id
	dssOpaqueWrite            id
	dssTranslucentTest        id
	dssTranslucentStencilTest id

	cpsCullCount   id
	cpsCullScan    id
	cpsCullScatter id

	funcs     map[string]id
	funcsClip [2]map[string]id

	// Lock-free fast-path PSO lookup indexed by [colorFmtSlot][dsIdx][hasClip][psoKind].
	psoFast [3][4][2][psoKindCount]atomic.Uintptr

	psoMu       sync.RWMutex
	psos        map[psoKey]id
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
		funcsClip:                [2]map[string]id{make(map[string]id, 8), make(map[string]id, 8)},
		psos:                     make(map[psoKey]id, 32),
		customPSOs:               make(map[customPSOKey]customPSOEntry, 8),
		hasUnifiedMemory:         msg0(mtlDev, selHasUnifiedMemory)&0xff != 0,
		supportsFramebufferFetch: msg1(mtlDev, selSupportsFamily, uintptr(mtlGPUFamilyApple1))&0xff != 0,
	}

	funcNames := []string{
		"vs_quad", "vs_quad_indexed", "vs_custom", "vs_custom_pass", "vs_sdf", "vs_sdf_indexed", "vs_sdf_fast", "vs_sdf_fast_indexed", "vs_ui_batch", "vs_ui_batch_indexed",
		"vs_solid_opaque", "vs_solid_opaque_indexed", "vs_curve", "vs_curve_indexed", "vs_fullscreen",
		"fs_sdf", "fs_sdf_rich", "fs_ui_batch", "fs_ui_batch_bindless", "fs_solid_opaque", "fs_glyph_mask", "fs_glyph_mask_bindless",
		"fs_glyph_color", "fs_glyph_color_bindless",
		"fs_glyph_subpixel", "fs_image", "fs_image_ycbcr", "fs_image_bindless", "fs_clip_mask", "fs_curve",
		"fs_clear", "fs_blur_downsample", "fs_blur_upsample", "fs_copy_roi",
		"fs_backdrop_composite", "fs_pass_composite", "fs_pass_blend", "fs_pass_blend_fbfetch", "fs_stencil_write",
		"cs_cull_count", "cs_cull_scan", "cs_cull_scatter",
	}
	for _, name := range funcNames {
		fn := msg1(lib, selNewFunctionWithName, uintptr(nsString(name)))
		if fn == 0 {
			d.Close()
			return nil, fmt.Errorf("metal: missing shader function %q", name)
		}
		d.funcs[name] = fn
	}

	clipFuncs := []string{
		"fs_sdf", "fs_sdf_rich", "fs_ui_batch", "fs_ui_batch_bindless", "fs_glyph_mask", "fs_glyph_mask_bindless",
		"fs_glyph_color", "fs_glyph_color_bindless",
		"fs_glyph_subpixel", "fs_image", "fs_image_ycbcr", "fs_image_bindless", "fs_clip_mask", "fs_curve",
	}
	for ci := range 2 {
		cv := msg0(msg0(id(clsMTLFunctionConstantValues), selAlloc), selInit)
		val := uint8(ci)
		msg3(cv, selSetConstantValueTypeAtIndex, uintptr(unsafe.Pointer(&val)), uintptr(mtlDataTypeBool), 0)
		for _, name := range clipFuncs {
			var fnErr id
			fn := msg3(lib, selNewFunctionWithNameConstantValues, uintptr(nsString(name)), uintptr(cv), uintptr(unsafe.Pointer(&fnErr)))
			if fn == 0 {
				releaseObj(cv)
				d.Close()
				return nil, fmt.Errorf("metal: missing specialized function %q (clip=%d): %s", name, ci, nsErrorMessage(fnErr))
			}
			d.funcsClip[ci][name] = fn
		}
		releaseObj(cv)
	}

	d.samplerLinear = d.createSampler(mtlSamplerMinMagFilterLinear, mtlSamplerMipFilterNotMipmapped)
	d.samplerTrilinear = d.createSampler(mtlSamplerMinMagFilterLinear, mtlSamplerMipFilterLinear)
	d.samplerNearest = d.createSampler(mtlSamplerMinMagFilterNearest, mtlSamplerMipFilterNotMipmapped)
	d.dssDisabled = d.createDepthStencilState(false, false, mtlCompareFunctionAlways, false)
	d.dssStencilWrite = d.createDepthStencilState(true, true, mtlCompareFunctionAlways, false)
	d.dssStencilTest = d.createDepthStencilState(true, false, mtlCompareFunctionAlways, false)
	d.dssOpaqueWrite = d.createDepthStencilState(false, false, mtlCompareFunctionLess, true)
	d.dssTranslucentTest = d.createDepthStencilState(false, false, mtlCompareFunctionLess, false)
	d.dssTranslucentStencilTest = d.createDepthStencilState(true, false, mtlCompareFunctionLess, false)

	// All PSOs compile lazily on first draw in pipeline(...) and cache atomically in
	// psoFast/psos, avoiding unused RGBA8Unorm and specialized Metal shader heaps at launch.
	return d, nil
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
	d.psoMu.Lock()
	for _, pso := range d.psos {
		releaseObj(pso)
	}
	clear(d.psos)
	for f := range d.psoFast {
		for s := range d.psoFast[f] {
			for c := range d.psoFast[f][s] {
				for k := range d.psoFast[f][s][c] {
					d.psoFast[f][s][c][k].Store(0)
				}
			}
		}
	}
	d.psoMu.Unlock()
	d.releaseCustomPSOs()

	for ci := range d.funcsClip {
		for _, fn := range d.funcsClip[ci] {
			releaseObj(fn)
		}
		clear(d.funcsClip[ci])
	}
	for _, fn := range d.funcs {
		releaseObj(fn)
	}
	clear(d.funcs)

	releaseObj(d.dssDisabled)
	releaseObj(d.dssStencilWrite)
	releaseObj(d.dssStencilTest)
	releaseObj(d.dssOpaqueWrite)
	releaseObj(d.dssTranslucentTest)
	releaseObj(d.dssTranslucentStencilTest)
	releaseObj(d.cpsCullCount)
	releaseObj(d.cpsCullScan)
	releaseObj(d.cpsCullScatter)
	releaseObj(d.samplerLinear)
	releaseObj(d.samplerTrilinear)
	releaseObj(d.samplerNearest)
	releaseObj(d.library)
	releaseObj(d.queue)
	releaseObj(d.mtlDev)
}
