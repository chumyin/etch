//go:build darwin

package metal

import (
	"fmt"
	"runtime"
	"strings"
	"sync"
	"unsafe"

	"github.com/ekesti/etch/gfx/gpu"
)

var (
	sharedMu     sync.Mutex
	sharedDevice *Device
	prewarmOnce  sync.Once
)

type (
	corePSOs struct {
		earlyZ1, unified1, unifiedNoDepth, scratchPop, blitBGRA8, earlyZ5 id
		tbdrReady                                                         bool
		unified5, layerPush5, layerPop5                                   [5]id
	}
	customPSOKey struct {
		regID     uint64
		matID     uint16
		matGen    uint32
		colorFmt  uint64
		blendMode gpu.MaterialBlendMode
		useDepth  bool
	}
	customPSOEntry struct{ lib, fn, pso id }
	// Device owns the shared Metal 3.0/3.2 GPU device, queue, shader library, samplers, and PSOs.
	Device struct {
		mtlDev, queue, library, samplerLinear, samplerNearest               id
		dssDisabled, dssPassAWriteLess, dssPassBTestLE                      id
		psoScatter, psoCull, psoCullSpans, psoCullScatter, psoROIBlur       id
		libMode                                                             librarySourceMode
		psoMu, customPSOMu                                                  sync.Mutex
		psoSets                                                             map[uint64]*corePSOs
		funcs                                                               map[string]id
		customPSOs                                                          map[customPSOKey]customPSOEntry
		hasUnifiedMemory, supportsFramebufferFetch, hasResidencySet, closed bool
	}
)

func PrewarmSharedDevice() { prewarmOnce.Do(func() { go func() { _, _ = SharedDevice() }() }) }
func SharedDevice() (*Device, error) {
	sharedMu.Lock()
	defer sharedMu.Unlock()
	if sharedDevice != nil && !sharedDevice.closed {
		return sharedDevice, nil
	}
	dev, err := NewDevice()
	if err == nil {
		sharedDevice = dev
	}
	return dev, err
}
func (d *Device) MTLDevice() uintptr {
	if d == nil {
		return 0
	}
	return uintptr(d.mtlDev)
}
func (d *Device) MTLCommandQueue() uintptr {
	if d == nil {
		return 0
	}
	return uintptr(d.queue)
}
func NewDevice() (*Device, error) {
	runtime.LockOSThread()
	pool := poolPush()
	defer func() { poolPop(pool); runtime.UnlockOSThread() }()
	mtlDev := id(fnMTLCreateSystemDefaultDevice())
	var queue id
	if mtlDev != 0 {
		queue = msg0(mtlDev, selNewCommandQueue)
	}
	if mtlDev == 0 || queue == 0 {
		releaseObj(mtlDev)
		return nil, fmt.Errorf("metal: failed to create MTLDevice/MTLCommandQueue")
	}
	lib, mode, err := loadShaderLibrary(mtlDev)
	if err != nil {
		releaseObj(queue)
		releaseObj(mtlDev)
		return nil, err
	}
	d := &Device{
		mtlDev: mtlDev, queue: queue, library: lib, libMode: mode,
		psoSets: make(map[uint64]*corePSOs, 2), funcs: make(map[string]id, 24), customPSOs: make(map[customPSOKey]customPSOEntry, 8),
		hasUnifiedMemory:         msg0(mtlDev, selHasUnifiedMemory)&0xff != 0,
		supportsFramebufferFetch: msg1(mtlDev, selSupportsFamily, uintptr(mtlGPUFamilyApple1))&0xff != 0,
		hasResidencySet:          clsMTLResidencySetDescriptor != 0 && msg1(mtlDev, selRespondsToSelector, uintptr(selNewResidencySetWithDescError))&0xff != 0,
	}
	mkSamp := func(f uint64) id {
		desc := msg0(msg0(id(clsMTLSamplerDescriptor), selAlloc), selInit)
		defer releaseObj(desc)
		for _, kv := range [4][2]uintptr{{uintptr(selSetMinFilter), uintptr(f)}, {uintptr(selSetMagFilter), uintptr(f)}, {uintptr(selSetSAddressMode), uintptr(mtlSamplerAddressModeClampToEdge)}, {uintptr(selSetTAddressMode), uintptr(mtlSamplerAddressModeClampToEdge)}} {
			msg1(desc, sel(kv[0]), kv[1])
		}
		return msg1(d.mtlDev, selNewSamplerStateWithDesc, uintptr(desc))
	}
	mkDSS := func(cmp uint64, w uintptr) id {
		desc := msg0(msg0(id(clsMTLDepthStencilDescriptor), selAlloc), selInit)
		defer releaseObj(desc)
		msg1(desc, selSetDepthCompareFunction, uintptr(cmp))
		msg1(desc, selSetDepthWriteEnabled, w)
		return msg1(d.mtlDev, selNewDepthStencilStateWithDesc, uintptr(desc))
	}
	d.samplerLinear, d.samplerNearest = mkSamp(mtlSamplerMinMagFilterLinear), mkSamp(mtlSamplerMinMagFilterNearest)
	d.dssDisabled, d.dssPassAWriteLess, d.dssPassBTestLE = mkDSS(mtlCompareFunctionAlways, 0), mkDSS(mtlCompareFunctionLess, 1), mkDSS(mtlCompareFunctionLessEqual, 0)
	compDsts := [5]*id{&d.psoScatter, &d.psoCull, &d.psoCullSpans, &d.psoCullScatter, &d.psoROIBlur}
	for i, name := range [5]string{"cs_scatter_patch", "cs_cull", "cs_cull_spans", "cs_cull_scatter", "cs_roi_blur_fused"} {
		fn, ferr := d.funcByName(name)
		var errObj id
		if ferr == nil {
			*compDsts[i] = msg2(d.mtlDev, selNewComputePipelineStateWithFunctionErr, uintptr(fn), uintptr(unsafe.Pointer(&errObj)))
		}
		if ferr != nil || *compDsts[i] == 0 {
			d.Close()
			return nil, fmt.Errorf("metal: compute PSO %q: %v %s", name, ferr, nsErrorMessage(errObj))
		}
	}
	return d, nil
}
func (d *Device) funcByName(name string) (id, error) {
	if d == nil || d.closed {
		return 0, fmt.Errorf("metal: device closed")
	}
	if fn := d.funcs[name]; fn != 0 {
		return fn, nil
	}
	fn := msg1(d.library, selNewFunctionWithName, uintptr(nsString(name)))
	if fn == 0 {
		return 0, fmt.Errorf("metal: missing shader function %q", name)
	}
	d.funcs[name] = fn
	return fn, nil
}
func (d *Device) buildPSO(vs, fs id, colorFmt uint64, numAtts, activeAtt int, blend bool, dstFactor uint64, useDepth bool, label string) (id, error) {
	desc := msg0(msg0(id(clsMTLRenderPipelineDescriptor), selAlloc), selInit)
	defer releaseObj(desc)
	msg1(desc, selSetVertexFunction, uintptr(vs))
	msg1(desc, selSetFragmentFunction, uintptr(fs))
	if useDepth {
		msg1(desc, selSetDepthAttachmentPixelFormat, uintptr(mtlPixelFormatDepth32Float))
	}
	caArr := msg0(desc, selColorAttachments)
	for c := range numAtts {
		ca := msg1(caArr, selObjectAtIndexedSubscript, uintptr(c))
		msg1(ca, selSetPixelFormat, uintptr(colorFmt))
		if c != activeAtt {
			msg1(ca, selSetWriteMask, uintptr(mtlColorWriteMaskNone))
			continue
		}
		msg1(ca, selSetWriteMask, uintptr(mtlColorWriteMaskAll))
		if !blend {
			msg1(ca, selSetBlendingEnabled, 0)
			continue
		}
		for _, kv := range [7][2]uintptr{{uintptr(selSetBlendingEnabled), 1}, {uintptr(selSetRgbBlendOperation), uintptr(mtlBlendOperationAdd)}, {uintptr(selSetAlphaBlendOperation), uintptr(mtlBlendOperationAdd)}, {uintptr(selSetSourceRGBBlendFactor), uintptr(mtlBlendFactorOne)}, {uintptr(selSetDestinationRGBBlendFactor), uintptr(dstFactor)}, {uintptr(selSetSourceAlphaBlendFactor), uintptr(mtlBlendFactorOne)}, {uintptr(selSetDestinationAlphaBlendFactor), uintptr(dstFactor)}} {
			msg1(ca, sel(kv[0]), kv[1])
		}
	}
	var errObj id
	pso := msg2(d.mtlDev, selNewRenderPipelineStateWithDescError, uintptr(desc), uintptr(unsafe.Pointer(&errObj)))
	if pso == 0 {
		return 0, fmt.Errorf("metal: PSO (%s): %s", label, nsErrorMessage(errObj))
	}
	return pso, nil
}
func (d *Device) namedPSO(vsName, fsName string, colorFmt uint64, numAtts, activeAtt int, blend, useDepth bool) (id, error) {
	vs, err := d.funcByName(vsName)
	if err != nil {
		return 0, err
	}
	fs, err := d.funcByName(fsName)
	if err != nil {
		return 0, err
	}
	return d.buildPSO(vs, fs, colorFmt, numAtts, activeAtt, blend, mtlBlendFactorOneMinusSourceAlpha, useDepth, vsName+"/"+fsName)
}
func (d *Device) ensurePSOSet(colorFmt uint64, needTBDR bool) (*corePSOs, error) {
	d.psoMu.Lock()
	defer d.psoMu.Unlock()
	s := d.psoSets[colorFmt]
	if s == nil || (needTBDR && !s.tbdrReady) {
		runtime.LockOSThread()
		pool := poolPush()
		defer func() { poolPop(pool); runtime.UnlockOSThread() }()
	}
	var err error
	if s == nil {
		s = &corePSOs{}
		if s.earlyZ1, err = d.namedPSO("vs_earlyz", "fs_earlyz", colorFmt, 1, -1, false, true); err == nil {
			if s.unified1, err = d.namedPSO("vs_unified", "fs_unified", colorFmt, 1, 0, true, true); err == nil {
				if s.unifiedNoDepth, err = d.namedPSO("vs_unified", "fs_unified", colorFmt, 1, 0, true, false); err == nil {
					if s.blitBGRA8, err = d.namedPSO("vs_layer_op", "fs_blit", mtlPixelFormatBGRA8Unorm, 1, 0, false, false); err == nil && d.supportsFramebufferFetch {
						s.scratchPop, err = d.namedPSO("vs_layer_op", "fs_layer_pop_scratch", colorFmt, 1, 0, false, true)
					}
				}
			}
		}
		if err != nil {
			releasePSOSet(s)
			return nil, err
		}
		d.psoSets[colorFmt] = s
	}
	if needTBDR && !s.tbdrReady {
		if s.earlyZ5, err = d.namedPSO("vs_earlyz", "fs_earlyz", colorFmt, 5, -1, false, true); err != nil {
			return nil, err
		}
		for i := range 5 {
			if s.unified5[i], err = d.namedPSO("vs_unified", "fs_unified_tbdr", colorFmt, 5, i, true, true); err == nil {
				if s.layerPush5[i], err = d.namedPSO("vs_layer_op", "fs_layer_push", colorFmt, 5, i, false, true); err == nil {
					s.layerPop5[i], err = d.namedPSO("vs_layer_op", "fs_layer_pop", colorFmt, 5, i, false, true)
				}
			}
			if err != nil {
				return nil, err
			}
		}
		s.tbdrReady = true
	}
	return s, nil
}
func releasePSOSet(s *corePSOs) {
	if s == nil {
		return
	}
	for _, p := range [6]id{s.earlyZ1, s.unified1, s.unifiedNoDepth, s.scratchPop, s.blitBGRA8, s.earlyZ5} {
		releaseObj(p)
	}
	for i := range 5 {
		releaseObj(s.unified5[i])
		releaseObj(s.layerPush5[i])
		releaseObj(s.layerPop5[i])
	}
}
func (d *Device) Close() {
	if d == nil || d.closed {
		return
	}
	d.closed = true
	d.customPSOMu.Lock()
	for _, e := range d.customPSOs {
		releaseCustomPSO(e)
	}
	clear(d.customPSOs)
	d.customPSOMu.Unlock()
	d.psoMu.Lock()
	for k, s := range d.psoSets {
		releasePSOSet(s)
		delete(d.psoSets, k)
	}
	d.psoMu.Unlock()
	for k, f := range d.funcs {
		releaseObj(f)
		delete(d.funcs, k)
	}
	for _, p := range [13]*id{&d.psoScatter, &d.psoCull, &d.psoCullSpans, &d.psoCullScatter, &d.psoROIBlur, &d.dssDisabled, &d.dssPassAWriteLess, &d.dssPassBTestLE, &d.samplerLinear, &d.samplerNearest, &d.library, &d.queue, &d.mtlDev} {
		releaseObj(*p)
		*p = 0
	}
}

const metalCustomPreamble = "#include <metal_stdlib>\nusing namespace metal;\nstruct CustomOut { float4 position [[position]]; float2 uv, local_px, size_px; float4 color [[flat]], u0 [[flat]], u1 [[flat]], u2 [[flat]], radii_px [[flat]]; uint pflags [[flat]]; };\nstruct EtchFrag { float2 uv, local_px, size_px; float4 color, u0, u1, u2; };\nstatic inline float _etch_sd_rounded_box(float2 p, float2 b, float4 r) { float rad = clamp((p.x >= 0.0f) ? ((p.y < 0.0f) ? r.y : r.z) : ((p.y < 0.0f) ? r.x : r.w), 0.0f, min(b.x, b.y)); float2 q = abs(p) - b + rad; return length(max(q, 0.0f)) + min(max(q.x, q.y), 0.0f) - rad; }\n"

func buildCustomMetalSource(snippet, entry string) string {
	var b strings.Builder
	b.Grow(len(metalCustomPreamble) + len(snippet) + 512)
	b.WriteString(metalCustomPreamble)
	b.WriteString(snippet)
	fmt.Fprintf(&b, "\nfragment float4 _etch_custom_fs(CustomOut in [[stage_in]], texture2d<float> tex0 [[texture(0)]], texture2d<float> tex1 [[texture(1)]], texture2d<float> tex2 [[texture(2)]], texture2d<float> tex3 [[texture(3)]], sampler sampLinear [[sampler(0)]], sampler sampNearest [[sampler(1)]]) {\nfloat4 r = in.radii_px; float cov = (r.x > 0.0f || r.y > 0.0f || r.z > 0.0f || r.w > 0.0f) ? clamp(0.5f - _etch_sd_rounded_box(in.local_px - in.size_px * 0.5f, in.size_px * 0.5f, r), 0.0f, 1.0f) : ((any(in.uv < 0.0f) || any(in.uv >= 1.0f)) ? 0.0f : 1.0f);\nif (cov <= 0.0f) discard_fragment();\nEtchFrag frag{in.uv, in.local_px, in.size_px, in.color, in.u0, in.u1, in.u2};\nreturn %s(frag, tex0, tex1, tex2, tex3, ((in.pflags & (1u << 14)) != 0u) ? sampNearest : sampLinear) * cov;\n}\n", entry)
	return b.String()
}
func (d *Device) customPipeline(entry gpu.MaterialEntry, colorFmt uint64, useDepth bool) (id, error) {
	if d == nil || d.closed || entry.ID == 0 {
		return 0, fmt.Errorf("metal: invalid custom pipeline device/material")
	}
	key := customPSOKey{entry.RegistryID, entry.ID, entry.Gen, colorFmt, entry.Desc.BlendMode, useDepth}
	d.customPSOMu.Lock()
	defer d.customPSOMu.Unlock()
	if cached, ok := d.customPSOs[key]; ok && cached.pso != 0 {
		return cached.pso, nil
	}
	for k, old := range d.customPSOs {
		if k.regID == entry.RegistryID && k.matID == entry.ID && k.matGen != entry.Gen {
			releaseCustomPSO(old)
			delete(d.customPSOs, k)
		}
	}
	vs, err := d.funcByName("vs_custom")
	if err != nil {
		return 0, err
	}
	runtime.LockOSThread()
	pool := poolPush()
	defer func() { poolPop(pool); runtime.UnlockOSThread() }()
	ep := entry.Desc.EntryPoint
	if ep == "" {
		ep = "etch_main"
	}
	var lib, fn id
	if len(entry.Desc.MTLLib) > 0 {
		if lib, err = compileLibraryFromData(d.mtlDev, entry.Desc.MTLLib); err != nil {
			return 0, err
		}
		fn = msg1(lib, selNewFunctionWithName, uintptr(nsString(ep)))
	} else if entry.Desc.MSLSource != "" {
		if lib, err = compileLibraryFromSource(d.mtlDev, buildCustomMetalSource(entry.Desc.MSLSource, ep)); err != nil {
			return 0, err
		}
		fn = msg1(lib, selNewFunctionWithName, uintptr(nsString("_etch_custom_fs")))
	} else {
		return 0, nil
	}
	if fn == 0 {
		releaseObj(lib)
		return 0, fmt.Errorf("metal: custom library missing entry %q", ep)
	}
	dstF := mtlBlendFactorOneMinusSourceAlpha
	if entry.Desc.BlendMode == gpu.MaterialBlendAdd {
		dstF = mtlBlendFactorOne
	}
	pso, err := d.buildPSO(vs, fn, colorFmt, 1, 0, entry.Desc.BlendMode != gpu.MaterialBlendOpaque, dstF, useDepth, entry.Desc.Name)
	if err != nil {
		releaseObj(fn)
		releaseObj(lib)
		return 0, err
	}
	d.customPSOs[key] = customPSOEntry{lib, fn, pso}
	return pso, nil
}
func releaseCustomPSO(e customPSOEntry) {
	releaseObj(e.pso)
	releaseObj(e.fn)
	releaseObj(e.lib)
}
