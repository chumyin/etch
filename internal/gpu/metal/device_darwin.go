//go:build darwin

package metal

import (
	"fmt"
	"runtime"
	"sync"
	"sync/atomic"
	"unsafe"

	"github.com/ekesti/etch/gfx/scene"
)

var (
	sharedMu     sync.Mutex
	sharedDevice *Device
)

type psoKind uint8

const (
	psoRectShadow psoKind = iota
	psoSDFRich
	psoGlyphMask
	psoGlyphColor
	psoGlyphSubpixel
	psoImage
	psoClipMask
	psoClear
	psoBlurDown
	psoBlurUp
	psoCopyROI
	psoBackdropComposite
	psoPassComposite
	psoPassBlend
	psoStencilWrite
	psoKindSentinel
)

const psoKindCount = int(psoKindSentinel)

type psoKey struct {
	kind       psoKind
	colorFmt   uint64
	stencilFmt uint64
}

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

	dssDisabled     id
	dssStencilWrite id
	dssStencilTest  id

	funcs map[string]id

	// Lock-free fast-path PSO lookup indexed by [colorFmtSlot][hasStencil][psoKind].
	psoFast [3][2][psoKindCount]atomic.Uintptr

	psoMu sync.RWMutex
	psos  map[psoKey]id

	hasUnifiedMemory bool
	closed           bool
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
		mtlDev:           mtlDev,
		queue:            queue,
		library:          lib,
		libMode:          mode,
		funcs:            make(map[string]id, 16),
		psos:             make(map[psoKey]id, 24),
		hasUnifiedMemory: msg0(mtlDev, selHasUnifiedMemory)&0xff != 0,
	}

	funcNames := []string{
		"vs_quad", "vs_sdf", "vs_fullscreen",
		"fs_sdf", "fs_sdf_rich", "fs_glyph_mask", "fs_glyph_color",
		"fs_glyph_subpixel", "fs_image", "fs_clip_mask",
		"fs_clear", "fs_blur_downsample", "fs_blur_upsample", "fs_copy_roi",
		"fs_backdrop_composite", "fs_pass_composite", "fs_pass_blend", "fs_stencil_write",
	}
	for _, name := range funcNames {
		fn := msg1(lib, selNewFunctionWithName, uintptr(nsString(name)))
		if fn == 0 {
			d.Close()
			return nil, fmt.Errorf("metal: missing shader function %q", name)
		}
		d.funcs[name] = fn
	}

	d.samplerLinear = d.createSampler(mtlSamplerMinMagFilterLinear, mtlSamplerMipFilterNotMipmapped)
	d.samplerTrilinear = d.createSampler(mtlSamplerMinMagFilterLinear, mtlSamplerMipFilterLinear)
	d.samplerNearest = d.createSampler(mtlSamplerMinMagFilterNearest, mtlSamplerMipFilterNotMipmapped)
	d.dssDisabled = d.createDepthStencilState(false, false)
	d.dssStencilWrite = d.createDepthStencilState(true, true)
	d.dssStencilTest = d.createDepthStencilState(true, false)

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
			for k := range d.psoFast[f][s] {
				d.psoFast[f][s][k].Store(0)
			}
		}
	}
	d.psoMu.Unlock()

	for _, fn := range d.funcs {
		releaseObj(fn)
	}
	clear(d.funcs)

	releaseObj(d.dssDisabled)
	releaseObj(d.dssStencilWrite)
	releaseObj(d.dssStencilTest)
	releaseObj(d.samplerLinear)
	releaseObj(d.samplerTrilinear)
	releaseObj(d.samplerNearest)
	releaseObj(d.library)
	releaseObj(d.queue)
	releaseObj(d.mtlDev)
}

func (d *Device) createSampler(filter, mipFilter uint64) id {
	desc := msg0(msg0(id(clsMTLSamplerDescriptor), selAlloc), selInit)
	defer releaseObj(desc)
	msg1(desc, selSetMinFilter, uintptr(filter))
	msg1(desc, selSetMagFilter, uintptr(filter))
	if mipFilter != 0 {
		msg1(desc, selSetMipFilter, uintptr(mipFilter))
	}
	msg1(desc, selSetSAddressMode, uintptr(mtlSamplerAddressModeClampToEdge))
	msg1(desc, selSetTAddressMode, uintptr(mtlSamplerAddressModeClampToEdge))
	return msg1(d.mtlDev, selNewSamplerStateWithDesc, uintptr(desc))
}

func (d *Device) createDepthStencilState(enabled, writePass bool) id {
	desc := msg0(msg0(id(clsMTLDepthStencilDescriptor), selAlloc), selInit)
	defer releaseObj(desc)
	if enabled {
		st := msg0(msg0(id(clsMTLStencilDescriptor), selAlloc), selInit)
		defer releaseObj(st)
		if writePass {
			msg1(st, selSetStencilCompareFunction, uintptr(mtlCompareFunctionAlways))
			msg1(st, selSetStencilFailureOperation, uintptr(mtlStencilOperationKeep))
			msg1(st, selSetDepthFailureOperation, uintptr(mtlStencilOperationKeep))
			msg1(st, selSetDepthStencilPassOperation, uintptr(mtlStencilOperationReplace))
		} else {
			msg1(st, selSetStencilCompareFunction, uintptr(mtlCompareFunctionEqual))
			msg1(st, selSetStencilFailureOperation, uintptr(mtlStencilOperationKeep))
			msg1(st, selSetDepthFailureOperation, uintptr(mtlStencilOperationKeep))
			msg1(st, selSetDepthStencilPassOperation, uintptr(mtlStencilOperationKeep))
		}
		msg1(st, selSetReadMask, 0xFF)
		msg1(st, selSetWriteMask, 0xFF)
		msg1(desc, selSetFrontFaceStencil, uintptr(st))
		msg1(desc, selSetBackFaceStencil, uintptr(st))
	}
	return msg1(d.mtlDev, selNewDepthStencilStateWithDesc, uintptr(desc))
}

func psoKindForClass(c scene.ShaderClass) psoKind {
	switch c {
	case scene.ShaderSDFRich:
		return psoSDFRich
	case scene.ShaderGlyphMask:
		return psoGlyphMask
	case scene.ShaderGlyphColor:
		return psoGlyphColor
	case scene.ShaderGlyphSubpixel:
		return psoGlyphSubpixel
	case scene.ShaderImage:
		return psoImage
	case scene.ShaderBackdropBlur:
		return psoBackdropComposite
	case scene.ShaderClipMask:
		return psoClipMask
	default:
		return psoRectShadow
	}
}

func (d *Device) pipelineForClass(c scene.ShaderClass, colorFmt, stencilFmt uint64) (id, error) {
	return d.pipeline(psoKindForClass(c), colorFmt, stencilFmt)
}

func fastPSOIndices(kind psoKind, colorFmt, stencilFmt uint64) (cfIdx, stIdx, kIdx int, ok bool) {
	if int(kind) >= psoKindCount {
		return 0, 0, 0, false
	}
	switch colorFmt {
	case mtlPixelFormatBGRA8Unorm:
		cfIdx = 0
	case mtlPixelFormatRGBA8Unorm:
		cfIdx = 1
	case mtlPixelFormatRGBA16Float:
		cfIdx = 2
	default:
		return 0, 0, 0, false
	}
	switch stencilFmt {
	case 0:
		stIdx = 0
	case mtlPixelFormatStencil8:
		stIdx = 1
	default:
		return 0, 0, 0, false
	}
	return cfIdx, stIdx, int(kind), true
}

func (d *Device) pipeline(kind psoKind, colorFmt, stencilFmt uint64) (id, error) {
	cfIdx, stIdx, kIdx, fastOK := fastPSOIndices(kind, colorFmt, stencilFmt)
	if fastOK {
		if pso := id(d.psoFast[cfIdx][stIdx][kIdx].Load()); pso != 0 {
			return pso, nil
		}
	}

	key := psoKey{kind: kind, colorFmt: colorFmt, stencilFmt: stencilFmt}
	d.psoMu.RLock()
	pso, ok := d.psos[key]
	d.psoMu.RUnlock()
	if ok {
		if fastOK {
			d.psoFast[cfIdx][stIdx][kIdx].Store(uintptr(pso))
		}
		return pso, nil
	}

	d.psoMu.Lock()
	defer d.psoMu.Unlock()
	if pso, ok = d.psos[key]; ok {
		if fastOK {
			d.psoFast[cfIdx][stIdx][kIdx].Store(uintptr(pso))
		}
		return pso, nil
	}

	runtime.LockOSThread()
	pool := poolPush()
	defer runtime.UnlockOSThread()
	defer poolPop(pool)

	vsName, fsName, blendMode, colorMask := psoShaderSpec(kind)
	vs := d.funcs[vsName]
	fs := d.funcs[fsName]
	if vs == 0 || fs == 0 {
		return 0, fmt.Errorf("metal: missing shader pair (%s, %s)", vsName, fsName)
	}

	desc := msg0(msg0(id(clsMTLRenderPipelineDescriptor), selAlloc), selInit)
	defer releaseObj(desc)

	msg1(desc, selSetVertexFunction, uintptr(vs))
	msg1(desc, selSetFragmentFunction, uintptr(fs))
	if stencilFmt != 0 {
		msg1(desc, selSetStencilAttachmentPixelFormat, uintptr(stencilFmt))
	}

	caArr := msg0(desc, selColorAttachments)
	ca0 := msg1(caArr, selObjectAtIndexedSubscript, 0)
	msg1(ca0, selSetPixelFormat, uintptr(colorFmt))
	msg1(ca0, selSetWriteMask, uintptr(colorMask))

	if blendMode != blendNone {
		dstRGB := mtlBlendFactorOneMinusSourceAlpha
		dstA := mtlBlendFactorOneMinusSourceAlpha
		switch blendMode {
		case blendDualSourceColor:
			dstRGB = mtlBlendFactorOneMinusSource1Color
			dstA = mtlBlendFactorOneMinusSource1Alpha
		case blendDualSourceAlpha:
			dstRGB = mtlBlendFactorOneMinusSource1Alpha
			dstA = mtlBlendFactorOneMinusSource1Alpha
		}
		msg1(ca0, selSetBlendingEnabled, 1)
		msg1(ca0, selSetRgbBlendOperation, uintptr(mtlBlendOperationAdd))
		msg1(ca0, selSetAlphaBlendOperation, uintptr(mtlBlendOperationAdd))
		msg1(ca0, selSetSourceRGBBlendFactor, uintptr(mtlBlendFactorOne))
		msg1(ca0, selSetDestinationRGBBlendFactor, uintptr(dstRGB))
		msg1(ca0, selSetSourceAlphaBlendFactor, uintptr(mtlBlendFactorOne))
		msg1(ca0, selSetDestinationAlphaBlendFactor, uintptr(dstA))
	} else {
		msg1(ca0, selSetBlendingEnabled, 0)
	}

	var errObj id
	pso = msg2(d.mtlDev, selNewRenderPipelineStateWithDescError, uintptr(desc), uintptr(unsafe.Pointer(&errObj)))
	if pso == 0 {
		return 0, fmt.Errorf("metal: newRenderPipelineState (%s/%s fmt=%d): %s", vsName, fsName, colorFmt, nsErrorMessage(errObj))
	}
	d.psos[key] = pso
	if fastOK {
		d.psoFast[cfIdx][stIdx][kIdx].Store(uintptr(pso))
	}
	return pso, nil
}

type psoBlendMode uint8

const (
	blendNone psoBlendMode = iota
	blendPremul
	blendDualSourceColor
	blendDualSourceAlpha
)

func psoShaderSpec(kind psoKind) (vs, fs string, blend psoBlendMode, colorMask uint64) {
	switch kind {
	case psoRectShadow:
		return "vs_sdf", "fs_sdf", blendPremul, mtlColorWriteMaskAll
	case psoSDFRich:
		return "vs_sdf", "fs_sdf_rich", blendPremul, mtlColorWriteMaskAll
	case psoGlyphMask:
		return "vs_quad", "fs_glyph_mask", blendPremul, mtlColorWriteMaskAll
	case psoGlyphColor:
		return "vs_quad", "fs_glyph_color", blendPremul, mtlColorWriteMaskAll
	case psoGlyphSubpixel:
		return "vs_quad", "fs_glyph_subpixel", blendDualSourceColor, mtlColorWriteMaskAll
	case psoImage:
		return "vs_quad", "fs_image", blendPremul, mtlColorWriteMaskAll
	case psoClipMask:
		return "vs_quad", "fs_clip_mask", blendPremul, mtlColorWriteMaskAll
	case psoClear:
		return "vs_fullscreen", "fs_clear", blendNone, mtlColorWriteMaskAll
	case psoBlurDown:
		return "vs_fullscreen", "fs_blur_downsample", blendNone, mtlColorWriteMaskAll
	case psoBlurUp:
		return "vs_fullscreen", "fs_blur_upsample", blendNone, mtlColorWriteMaskAll
	case psoCopyROI:
		return "vs_fullscreen", "fs_copy_roi", blendNone, mtlColorWriteMaskAll
	case psoBackdropComposite:
		return "vs_fullscreen", "fs_backdrop_composite", blendDualSourceAlpha, mtlColorWriteMaskAll
	case psoPassComposite:
		return "vs_fullscreen", "fs_pass_composite", blendPremul, mtlColorWriteMaskAll
	case psoPassBlend:
		return "vs_fullscreen", "fs_pass_blend", blendNone, mtlColorWriteMaskAll
	case psoStencilWrite:
		return "vs_sdf", "fs_stencil_write", blendNone, mtlColorWriteMaskNone
	default:
		return "vs_sdf", "fs_sdf", blendPremul, mtlColorWriteMaskAll
	}
}
