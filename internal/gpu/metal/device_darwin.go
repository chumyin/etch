//go:build darwin

package metal

import (
	"fmt"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"unsafe"

	"github.com/ekesti/etch/internal/gfx/gpu"
)

var (
	sharedMu     sync.Mutex
	sharedDevice *Device
	prewarmOnce  sync.Once
)

type (
	tbdrPSOKind uint8
	tbdrTier    struct {
		pso [5][5]atomic.Uintptr
	}
	corePSOs struct {
		colorFmt                                                                                                                          uint64
		earlyZ1, unified1, unifiedNoDepth, clear1, clearNoDepth, scratchPop, scratchPopNoDepth, scratchPopNoFBF, scratchPopNoFBFNoDepth, blitBGRA8, blitFmt id
		tiers                                                                                                                             [3]tbdrTier
	}
	customPSOKey struct {
		regID              uint64
		matID              uint16
		matGen             uint32
		colorFmt           uint64
		blendMode          gpu.MaterialBlendMode
		numAtts, activeAtt int
		useDepth           bool
	}
	customPSOEntry struct{ lib, fn, pso id }
	// Device owns the shared Metal 3.0/3.2 GPU device, queue, shader library, samplers, and PSOs.
	Device struct {
		mtlDev, queue, library, samplerLinear, samplerNearest               id
		dssDisabled, dssPassAWriteLess, dssPassBTestLE                      id
		psoCull, psoCullSpans, psoCullScatter, psoROIBlur, fnCustomVS       id
		libMode                                                             librarySourceMode
		psoMu, customPSOMu                                                  sync.Mutex
		psoSets                                                             map[uint64]*corePSOs
		funcs                                                               map[string]id
		customPSOs                                                          map[customPSOKey]customPSOEntry
		psoRetirer                                                          gpu.PSORetirer[customPSOEntry]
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
		for i, name := range [4]string{"cs_cull", "cs_cull_spans", "cs_cull_scatter", "cs_roi_blur_fused"} {
			fn, ferr := d.funcByName(name)
			var errObj id
			dst := [4]*id{&d.psoCull, &d.psoCullSpans, &d.psoCullScatter, &d.psoROIBlur}[i]
			if ferr == nil {
				*dst = msg2(mtlDev, selNewComputePipelineStateWithFunctionErr, uintptr(fn), uintptr(unsafe.Pointer(&errObj)))
			}
			if ferr != nil || *dst == 0 {
				d.Close()
				return nil, fmt.Errorf("metal: compute PSO %q: %v %s", name, ferr, nsErrorMessage(errObj))
			}
		}
		if fn, ferr := d.funcByName("vs_custom"); ferr == nil {
			d.fnCustomVS = fn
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

const (
	tbdrPSOEarlyZ tbdrPSOKind = iota
	tbdrPSOUnified
	tbdrPSOPush
	tbdrPSOPop
	tbdrPSOScratchPop
)

var tbdrSpec = [3]struct {
	numAtts      int
	ezSfx, opSfx string
}{{2, "_tbdr2", "2"}, {3, "_tbdr3", "3"}, {5, "_tbdr", ""}}

func (d *Device) ensurePSOSet(colorFmt uint64, _ int) (*corePSOs, error) {
	d.psoMu.Lock()
	defer d.psoMu.Unlock()
	if s := d.psoSets[colorFmt]; s != nil {
		return s, nil
	}
	runtime.LockOSThread()
	pool := poolPush()
	defer func() { poolPop(pool); runtime.UnlockOSThread() }()
	s := &corePSOs{colorFmt: colorFmt}
	var err error
	for _, sp := range [11]struct {
		dst          *id
		vs, fs       string
		pf           uint64
		blend, depth bool
		skip         bool
	}{
		{&s.earlyZ1, "vs_earlyz", "fs_earlyz", colorFmt, false, true, false},
		{&s.unified1, "vs_unified", "fs_unified", colorFmt, true, true, false},
		{&s.unifiedNoDepth, "vs_unified", "fs_unified", colorFmt, true, false, false},
		{&s.clear1, "vs_clear", "fs_clear", colorFmt, false, true, false},
		{&s.clearNoDepth, "vs_clear", "fs_clear", colorFmt, false, false, false},
		{&s.blitBGRA8, "vs_layer_op", "fs_blit", mtlPixelFormatBGRA8Unorm, false, false, false},
		{&s.blitFmt, "vs_layer_op", "fs_blit", colorFmt, false, false, colorFmt == mtlPixelFormatBGRA8Unorm},
		{&s.scratchPopNoFBF, "vs_layer_op", "fs_layer_pop_scratch_nofbf", colorFmt, false, true, d.supportsFramebufferFetch},
		{&s.scratchPopNoFBFNoDepth, "vs_layer_op", "fs_layer_pop_scratch_nofbf", colorFmt, false, false, d.supportsFramebufferFetch},
		{&s.scratchPop, "vs_layer_op", "fs_layer_pop_scratch", colorFmt, false, true, !d.supportsFramebufferFetch},
		{&s.scratchPopNoDepth, "vs_layer_op", "fs_layer_pop_scratch", colorFmt, false, false, !d.supportsFramebufferFetch},
	} {
		if sp.skip {
			continue
		}
		if *sp.dst, err = d.namedPSO(sp.vs, sp.fs, sp.pf, 1, 0, sp.blend, sp.depth); err != nil {
			releasePSOSet(s)
			return nil, err
		}
	}
	if colorFmt == mtlPixelFormatBGRA8Unorm {
		s.blitFmt = s.blitBGRA8
	}
	d.psoSets[colorFmt] = s
	return s, nil
}
func (d *Device) tbdrPSO(s *corePSOs, tier int, kind tbdrPSOKind, activeAtt int) id {
	if s == nil || tier < 0 || tier >= len(s.tiers) || activeAtt < 0 || activeAtt >= tbdrSpec[tier].numAtts {
		return 0
	}
	slot := &s.tiers[tier].pso[kind][activeAtt]
	if p := id(slot.Load()); p != 0 {
		return p
	}
	d.psoMu.Lock()
	defer d.psoMu.Unlock()
	if p := id(slot.Load()); p != 0 {
		return p
	}
	runtime.LockOSThread()
	pool := poolPush()
	defer func() { poolPop(pool); runtime.UnlockOSThread() }()
	sp := tbdrSpec[tier]
	var vs, fs string
	var blend bool
	switch kind {
	case tbdrPSOEarlyZ:
		vs, fs = "vs_earlyz", "fs_earlyz"+sp.ezSfx
	case tbdrPSOUnified:
		vs, fs, blend = "vs_unified", "fs_unified"+sp.ezSfx, true
	case tbdrPSOPush:
		vs, fs = "vs_layer_op", "fs_layer_push"+sp.opSfx
	case tbdrPSOPop:
		vs, fs = "vs_layer_op", "fs_layer_pop"+sp.opSfx
	case tbdrPSOScratchPop:
		vs, fs = "vs_layer_op", "fs_layer_pop_scratch"+sp.ezSfx
	}
	p, err := d.namedPSO(vs, fs, s.colorFmt, sp.numAtts, activeAtt, blend, true)
	if err != nil {
		return 0
	}
	slot.Store(uintptr(p))
	return p
}
func releasePSOSet(s *corePSOs) {
	if s == nil {
		return
	}
	for _, p := range [10]id{s.earlyZ1, s.unified1, s.unifiedNoDepth, s.clear1, s.clearNoDepth, s.scratchPop, s.scratchPopNoDepth, s.scratchPopNoFBF, s.scratchPopNoFBFNoDepth, s.blitBGRA8} {
		releaseObj(p)
	}
	if s.blitFmt != 0 && s.blitFmt != s.blitBGRA8 {
		releaseObj(s.blitFmt)
	}
	for t := range s.tiers {
		for k := range 5 {
			for i := range 5 {
				if p := id(s.tiers[t].pso[k][i].Swap(0)); p != 0 {
					releaseObj(p)
				}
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
	d.psoRetirer.Drain(true, releaseCustomPSO)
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
	d.fnCustomVS = 0
	for _, p := range [12]*id{&d.psoCull, &d.psoCullSpans, &d.psoCullScatter, &d.psoROIBlur, &d.dssDisabled, &d.dssPassAWriteLess, &d.dssPassBTestLE, &d.samplerLinear, &d.samplerNearest, &d.library, &d.queue, &d.mtlDev} {
		releaseObj(*p)
		*p = 0
	}
}

var customPSOReleases atomic.Uint64

func releaseCustomPSO(e customPSOEntry) {
	if e.pso != 0 || e.fn != 0 || e.lib != 0 {
		e.release()
		customPSOReleases.Add(1)
	}
}
func (d *Device) customPipeline(entry gpu.MaterialEntry, colorFmt uint64, numAtts, activeAtt int, useDepth bool) (id, error) {
	if d == nil || d.closed || entry.ID == 0 {
		return 0, fmt.Errorf("metal: invalid custom pipeline device/material")
	}
	if numAtts <= 0 {
		numAtts = 1
	}
	key := customPSOKey{entry.RegistryID, entry.ID, entry.Gen, colorFmt, entry.Desc.BlendMode, numAtts, activeAtt, useDepth}
	d.customPSOMu.Lock()
	defer d.customPSOMu.Unlock()
	d.psoRetirer.Drain(false, releaseCustomPSO)
	if cached, ok := d.customPSOs[key]; ok && cached.pso != 0 {
		return cached.pso, nil
	}
	for k, old := range d.customPSOs {
		if k.regID == entry.RegistryID && k.matID == entry.ID && k.matGen != entry.Gen {
			d.psoRetirer.Retire(old, releaseCustomPSO)
			delete(d.customPSOs, k)
		}
	}
	vs := d.fnCustomVS
	var err error
	if vs == 0 {
		d.psoMu.Lock()
		vs, err = d.funcByName("vs_custom")
		d.psoMu.Unlock()
		if err != nil {
			return 0, err
		}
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
	} else if entry.Desc.MSLSource != "" || entry.Desc.PortableSource != "" {
		src := entry.Desc.MSLSource
		if src == "" || !strings.Contains(src, "_etch_custom_fs") {
			src = gpu.BuildPortableCustomMSL(entry.Desc)
		}
		if lib, err = compileLibraryFromSource(d.mtlDev, src); err != nil {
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
	pso, err := d.buildPSO(vs, fn, colorFmt, numAtts, activeAtt, entry.Desc.BlendMode != gpu.MaterialBlendOpaque, dstF, useDepth, entry.Desc.Name)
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
