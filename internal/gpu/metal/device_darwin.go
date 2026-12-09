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
	tbdrTier struct {
		ready                      bool
		earlyZ, unified, push, pop [5]id
	}
	corePSOs struct {
		earlyZ1, unified1, unifiedNoDepth, clear1, clearNoDepth, scratchPop, blitBGRA8, blitTileDepth, blitTileNoDepth id
		tiers                                                                                                          [3]tbdrTier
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
	if mtlDev, queue := id(fnMTLCreateSystemDefaultDevice()), id(0); mtlDev == 0 {
		return nil, fmt.Errorf("metal: failed to create MTLDevice/MTLCommandQueue")
	} else if queue = msg0(mtlDev, selNewCommandQueue); queue == 0 {
		releaseObj(mtlDev)
		return nil, fmt.Errorf("metal: failed to create MTLDevice/MTLCommandQueue")
	} else if lib, mode, err := loadShaderLibrary(mtlDev); err != nil {
		releaseObj(queue)
		releaseObj(mtlDev)
		return nil, err
	} else {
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
			return msg1(mtlDev, selNewSamplerStateWithDesc, uintptr(desc))
		}
		mkDSS := func(cmp uint64, w uintptr) id {
			desc := msg0(msg0(id(clsMTLDepthStencilDescriptor), selAlloc), selInit)
			defer releaseObj(desc)
			msg1(desc, selSetDepthCompareFunction, uintptr(cmp))
			msg1(desc, selSetDepthWriteEnabled, w)
			return msg1(mtlDev, selNewDepthStencilStateWithDesc, uintptr(desc))
		}
		d.samplerLinear, d.samplerNearest = mkSamp(mtlSamplerMinMagFilterLinear), mkSamp(mtlSamplerMinMagFilterNearest)
		d.dssDisabled, d.dssPassAWriteLess, d.dssPassBTestLE = mkDSS(mtlCompareFunctionAlways, 0), mkDSS(mtlCompareFunctionLess, 1), mkDSS(mtlCompareFunctionLess, 0)
		for i, name := range [5]string{"cs_scatter_patch", "cs_cull", "cs_cull_spans", "cs_cull_scatter", "cs_roi_blur_fused"} {
			fn, ferr := d.funcByName(name)
			var errObj id
			dst := [5]*id{&d.psoScatter, &d.psoCull, &d.psoCullSpans, &d.psoCullScatter, &d.psoROIBlur}[i]
			if ferr == nil {
				*dst = msg2(mtlDev, selNewComputePipelineStateWithFunctionErr, uintptr(fn), uintptr(unsafe.Pointer(&errObj)))
			}
			if ferr != nil || *dst == 0 {
				d.Close()
				return nil, fmt.Errorf("metal: compute PSO %q: %v %s", name, ferr, nsErrorMessage(errObj))
			}
		}
		return d, nil
	}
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
	for c, caArr := 0, msg0(desc, selColorAttachments); c < numAtts; c++ {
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
	if pso := msg2(d.mtlDev, selNewRenderPipelineStateWithDescError, uintptr(desc), uintptr(unsafe.Pointer(&errObj))); pso != 0 {
		return pso, nil
	}
	return 0, fmt.Errorf("metal: PSO (%s): %s", label, nsErrorMessage(errObj))
}
func (d *Device) namedPSO(vsName, fsName string, colorFmt uint64, numAtts, activeAtt int, blend, useDepth bool) (id, error) {
	vs, err := d.funcByName(vsName)
	if err == nil {
		var fs id
		if fs, err = d.funcByName(fsName); err == nil {
			return d.buildPSO(vs, fs, colorFmt, numAtts, activeAtt, blend, mtlBlendFactorOneMinusSourceAlpha, useDepth, vsName+"/"+fsName)
		}
	}
	return 0, err
}

var tbdrSpec = [3]struct {
	numAtts      int
	ezSfx, opSfx string
}{{2, "_tbdr2", "2"}, {3, "_tbdr3", "3"}, {5, "_tbdr", ""}}

func (d *Device) ensurePSOSet(colorFmt uint64, tbdrAtts int) (*corePSOs, error) {
	tier := [4]int{-1, 0, 1, 2}[min(tbdrAtts, 3)]
	d.psoMu.Lock()
	defer d.psoMu.Unlock()
	s := d.psoSets[colorFmt]
	if s == nil || (tier >= 0 && !s.tiers[tier].ready) {
		runtime.LockOSThread()
		pool := poolPush()
		defer func() { poolPop(pool); runtime.UnlockOSThread() }()
	}
	var err error
	if s == nil {
		s = &corePSOs{}
		for i, sp := range [9]struct {
			dst          *id
			vs, fs       string
			pf           uint64
			blend, depth bool
		}{
			{&s.earlyZ1, "vs_earlyz", "fs_earlyz", colorFmt, false, true}, {&s.unified1, "vs_unified", "fs_unified", colorFmt, true, true},
			{&s.unifiedNoDepth, "vs_unified", "fs_unified", colorFmt, true, false}, {&s.clear1, "vs_clear", "fs_clear", colorFmt, false, true},
			{&s.clearNoDepth, "vs_clear", "fs_clear", colorFmt, false, false}, {&s.blitBGRA8, "vs_layer_op", "fs_blit", mtlPixelFormatBGRA8Unorm, false, false},
			{&s.scratchPop, "vs_layer_op", "fs_layer_pop_scratch", colorFmt, false, true},
			{&s.blitTileDepth, "vs_layer_op", "fs_blit", colorFmt, true, true},
			{&s.blitTileNoDepth, "vs_layer_op", "fs_blit", colorFmt, true, false},
		} {
			if i == 6 && !d.supportsFramebufferFetch {
				continue
			}
			if *sp.dst, err = d.namedPSO(sp.vs, sp.fs, sp.pf, 1, 0, sp.blend, sp.depth); err != nil {
				releasePSOSet(s)
				return nil, err
			}
		}
		d.psoSets[colorFmt] = s
	}
	if tier >= 0 && !s.tiers[tier].ready {
		sp, tr := tbdrSpec[tier], &s.tiers[tier]
		for i := range sp.numAtts {
			for _, st := range [4]struct {
				dst    *id
				vs, fs string
				blend  bool
			}{{&tr.earlyZ[i], "vs_earlyz", "fs_earlyz" + sp.ezSfx, false}, {&tr.unified[i], "vs_unified", "fs_unified" + sp.ezSfx, true}, {&tr.push[i], "vs_layer_op", "fs_layer_push" + sp.opSfx, false}, {&tr.pop[i], "vs_layer_op", "fs_layer_pop" + sp.opSfx, false}} {
				if *st.dst, err = d.namedPSO(st.vs, st.fs, colorFmt, sp.numAtts, i, st.blend, true); err != nil {
					return nil, err
				}
			}
		}
		tr.ready = true
	}
	return s, nil
}
func releasePSOSet(s *corePSOs) {
	if s == nil {
		return
	}
	for _, p := range [9]id{s.earlyZ1, s.unified1, s.unifiedNoDepth, s.clear1, s.clearNoDepth, s.scratchPop, s.blitBGRA8, s.blitTileDepth, s.blitTileNoDepth} {
		releaseObj(p)
	}
	for t := range s.tiers {
		for i := range 5 {
			for _, p := range [4]id{s.tiers[t].earlyZ[i], s.tiers[t].unified[i], s.tiers[t].push[i], s.tiers[t].pop[i]} {
				releaseObj(p)
			}
		}
	}
}
func (d *Device) Close() {
	if d == nil || d.closed {
		return
	}
	d.closed = true
	d.customPSOMu.Lock()
	for _, e := range d.customPSOs {
		e.release()
	}
	clear(d.customPSOs)
	d.customPSOMu.Unlock()
	d.psoMu.Lock()
	for _, s := range d.psoSets {
		releasePSOSet(s)
	}
	clear(d.psoSets)
	d.psoMu.Unlock()
	for _, f := range d.funcs {
		releaseObj(f)
	}
	clear(d.funcs)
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
			old.release()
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
		if fn = msg1(lib, selNewFunctionWithName, uintptr(nsString("_etch_custom_fs"))); fn == 0 {
			fn = msg1(lib, selNewFunctionWithName, uintptr(nsString(ep)))
		}
	} else if entry.Desc.MSLSource != "" {
		src := entry.Desc.MSLSource
		if !strings.Contains(src, "_etch_custom_fs") {
			src = buildCustomMetalSource(src, ep)
		}
		if lib, err = compileLibraryFromSource(d.mtlDev, src); err != nil {
			return 0, err
		}
		fn = msg1(lib, selNewFunctionWithName, uintptr(nsString("_etch_custom_fs")))
	} else if entry.Desc.PortableSource != "" {
		if lib, err = compileLibraryFromSource(d.mtlDev, gpu.BuildPortableCustomMSL(entry.Desc)); err != nil {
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
func (e customPSOEntry) release() {
	releaseObj(e.pso)
	releaseObj(e.fn)
	releaseObj(e.lib)
}
