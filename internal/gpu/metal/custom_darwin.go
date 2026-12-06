//go:build darwin

package metal

import (
	"fmt"
	"runtime"
	"strings"
	"unsafe"

	"github.com/ekesti/etch/gfx/gpu"
)

type customPSOKey struct {
	regID      uint64
	matID      uint16
	matGen     uint32
	colorFmt   uint64
	depthFmt   uint64
	stencilFmt uint64
	blendMode  gpu.MaterialBlendMode
	isPass     bool
}

type customPSOEntry struct {
	lib id
	fn  id
	pso id
}

const metalCustomPreamble = `#include <metal_stdlib>
using namespace metal;

struct CustomOut {
    float4 position [[position]];
    float2 uv;
    float2 local_px;
    float2 size_px;
    float4 color    [[flat]];
    float4 u0       [[flat]];
    float4 u1       [[flat]];
    float4 u2       [[flat]];
    float4 radii_px [[flat]];
    uint   pflags   [[flat]];
};

struct EtchFrag {
    float2 uv;
    float2 local_px;
    float2 size_px;
    float4 color;
    float4 u0;
    float4 u1;
    float4 u2;
};

static inline float _etch_sd_rounded_box(float2 p, float2 b, float4 r) {
    float rad = (p.x >= 0.0f) ? ((p.y < 0.0f) ? r.y : r.z) : ((p.y < 0.0f) ? r.x : r.w);
    rad = clamp(rad, 0.0f, min(b.x, b.y));
    float2 q = abs(p) - b + rad;
    return length(max(q, 0.0f)) + min(max(q.x, q.y), 0.0f) - rad;
}
`

func buildCustomMetalSource(snippet, entry string) string {
	var b strings.Builder
	b.Grow(len(metalCustomPreamble) + len(snippet) + 900)
	b.WriteString(metalCustomPreamble)
	b.WriteByte('\n')
	b.WriteString(snippet)
	b.WriteString(fmt.Sprintf(`
fragment float4 _etch_custom_fs(
    CustomOut in [[stage_in]],
    texture2d<float> tex0 [[texture(0)]],
    texture2d<float> tex1 [[texture(2)]],
    texture2d<float> tex2 [[texture(3)]],
    texture2d<float> tex3 [[texture(4)]],
    sampler sampLinear [[sampler(0)]],
    sampler sampNearest [[sampler(1)]]
) {
    float4 r = in.radii_px;
    bool has_radii = r.x > 0.0f || r.y > 0.0f || r.z > 0.0f || r.w > 0.0f;
    float cov = 1.0f;
    if (has_radii) {
        float2 hs = in.size_px * 0.5f;
        float d = _etch_sd_rounded_box(in.local_px - hs, hs, r);
        cov = clamp(0.5f - d, 0.0f, 1.0f);
    } else if (any(in.uv < 0.0f) || any(in.uv >= 1.0f)) {
        cov = 0.0f;
    }
    if (cov <= 0.0f) {
        discard_fragment();
    }
    EtchFrag frag;
    frag.uv = in.uv;
    frag.local_px = in.local_px;
    frag.size_px = in.size_px;
    frag.color = in.color;
    frag.u0 = in.u0;
    frag.u1 = in.u1;
    frag.u2 = in.u2;
    sampler samp = ((in.pflags & (1u << 7)) != 0u) ? sampNearest : sampLinear;
    return %s(frag, tex0, tex1, tex2, tex3, samp) * cov;
}
`, entry))
	return b.String()
}

func (d *Device) releaseCustomPSOs() {
	if d == nil {
		return
	}
	d.customPSOMu.Lock()
	for _, e := range d.customPSOs {
		releaseObj(e.pso)
		releaseObj(e.fn)
		releaseObj(e.lib)
	}
	clear(d.customPSOs)
	d.customPSOMu.Unlock()
}

func (d *Device) compileLibraryFromSource(src string) (id, error) {
	var errObj id
	lib := msg3(d.mtlDev, selNewLibraryWithSourceOptionsError, uintptr(nsString(src)), 0, uintptr(unsafe.Pointer(&errObj)))
	if lib == 0 {
		return 0, fmt.Errorf("metal: custom MSL compile failed: %s", nsErrorMessage(errObj))
	}
	return lib, nil
}

func (d *Device) compileLibraryFromData(blob []byte) (id, error) {
	if len(blob) == 0 {
		return 0, fmt.Errorf("metal: empty custom metallib blob")
	}
	dd := fnDispatchDataCreate(unsafe.Pointer(&blob[0]), uintptr(len(blob)), 0, 0)
	if dd == 0 {
		return 0, fmt.Errorf("metal: dispatch_data_create failed")
	}
	defer fnDispatchRelease(dd)
	var errObj id
	lib := msg2(d.mtlDev, selNewLibraryWithDataError, dd, uintptr(unsafe.Pointer(&errObj)))
	runtime.KeepAlive(blob)
	if lib == 0 {
		return 0, fmt.Errorf("metal: custom MTLLib load failed: %s", nsErrorMessage(errObj))
	}
	return lib, nil
}

func (d *Device) customPipeline(entry gpu.MaterialEntry, colorFmt uint64, hasStencil, hasDepth bool) (id, error) {
	return d.customPipelineMode(entry, colorFmt, hasStencil, hasDepth, false)
}

func (d *Device) customPassPipeline(entry gpu.MaterialEntry, colorFmt uint64, hasStencil, hasDepth bool) (id, error) {
	return d.customPipelineMode(entry, colorFmt, hasStencil, hasDepth, true)
}

func (d *Device) customPipelineMode(entry gpu.MaterialEntry, colorFmt uint64, hasStencil, hasDepth, isPass bool) (id, error) {
	if d == nil || d.closed || entry.ID == 0 {
		return 0, fmt.Errorf("metal: custom pipeline called on invalid device/material")
	}
	_, depthFmt, stencilFmt := dsFormats(hasStencil, hasDepth)
	key := customPSOKey{
		regID:      entry.RegistryID,
		matID:      entry.ID,
		matGen:     entry.Gen,
		colorFmt:   colorFmt,
		depthFmt:   depthFmt,
		stencilFmt: stencilFmt,
		blendMode:  entry.Desc.BlendMode,
		isPass:     isPass,
	}

	d.customPSOMu.Lock()
	defer d.customPSOMu.Unlock()

	if cached, ok := d.customPSOs[key]; ok && cached.pso != 0 {
		return cached.pso, nil
	}

	// Evict stale generations for the same material slot before compiling the new generation.
	for k, old := range d.customPSOs {
		if k.regID == entry.RegistryID && k.matID == entry.ID && k.matGen != entry.Gen {
			releaseObj(old.pso)
			releaseObj(old.fn)
			releaseObj(old.lib)
			delete(d.customPSOs, k)
		}
	}

	vsName := "vs_custom"
	if isPass {
		vsName = "vs_custom_pass"
	}
	vs := d.funcs[vsName]
	if vs == 0 {
		return 0, fmt.Errorf("metal: missing %s vertex function", vsName)
	}

	runtime.LockOSThread()
	pool := poolPush()
	defer runtime.UnlockOSThread()
	defer poolPop(pool)

	ep := entry.Desc.EntryPoint
	if ep == "" {
		ep = "etch_main"
	}

	var lib, fn id
	var err error
	if len(entry.Desc.MTLLib) > 0 {
		lib, err = d.compileLibraryFromData(entry.Desc.MTLLib)
		if err != nil {
			return 0, err
		}
		fn = msg1(lib, selNewFunctionWithName, uintptr(nsString(ep)))
		if fn == 0 {
			releaseObj(lib)
			return 0, fmt.Errorf("metal: custom MTLLib missing function %q", ep)
		}
	} else if entry.Desc.MSLSource != "" {
		wrapped := buildCustomMetalSource(entry.Desc.MSLSource, ep)
		lib, err = d.compileLibraryFromSource(wrapped)
		if err != nil {
			return 0, err
		}
		fn = msg1(lib, selNewFunctionWithName, uintptr(nsString("_etch_custom_fs")))
		if fn == 0 {
			releaseObj(lib)
			return 0, fmt.Errorf("metal: custom compiled library missing _etch_custom_fs")
		}
	} else {
		return 0, nil
	}

	desc := msg0(msg0(id(clsMTLRenderPipelineDescriptor), selAlloc), selInit)
	defer releaseObj(desc)
	msg1(desc, selSetVertexFunction, uintptr(vs))
	msg1(desc, selSetFragmentFunction, uintptr(fn))
	if depthFmt != 0 {
		msg1(desc, selSetDepthAttachmentPixelFormat, uintptr(depthFmt))
	}
	if stencilFmt != 0 {
		msg1(desc, selSetStencilAttachmentPixelFormat, uintptr(stencilFmt))
	}

	caArr := msg0(desc, selColorAttachments)
	ca0 := msg1(caArr, selObjectAtIndexedSubscript, 0)
	msg1(ca0, selSetPixelFormat, uintptr(colorFmt))
	msg1(ca0, selSetWriteMask, uintptr(mtlColorWriteMaskAll))

	switch entry.Desc.BlendMode {
	case gpu.MaterialBlendOpaque:
		msg1(ca0, selSetBlendingEnabled, 0)
	case gpu.MaterialBlendAdd:
		msg1(ca0, selSetBlendingEnabled, 1)
		msg1(ca0, selSetRgbBlendOperation, uintptr(mtlBlendOperationAdd))
		msg1(ca0, selSetAlphaBlendOperation, uintptr(mtlBlendOperationAdd))
		msg1(ca0, selSetSourceRGBBlendFactor, uintptr(mtlBlendFactorOne))
		msg1(ca0, selSetDestinationRGBBlendFactor, uintptr(mtlBlendFactorOne))
		msg1(ca0, selSetSourceAlphaBlendFactor, uintptr(mtlBlendFactorOne))
		msg1(ca0, selSetDestinationAlphaBlendFactor, uintptr(mtlBlendFactorOne))
	default:
		msg1(ca0, selSetBlendingEnabled, 1)
		msg1(ca0, selSetRgbBlendOperation, uintptr(mtlBlendOperationAdd))
		msg1(ca0, selSetAlphaBlendOperation, uintptr(mtlBlendOperationAdd))
		msg1(ca0, selSetSourceRGBBlendFactor, uintptr(mtlBlendFactorOne))
		msg1(ca0, selSetDestinationRGBBlendFactor, uintptr(mtlBlendFactorOneMinusSourceAlpha))
		msg1(ca0, selSetSourceAlphaBlendFactor, uintptr(mtlBlendFactorOne))
		msg1(ca0, selSetDestinationAlphaBlendFactor, uintptr(mtlBlendFactorOneMinusSourceAlpha))
	}

	var errObj id
	pso := msg2(d.mtlDev, selNewRenderPipelineStateWithDescError, uintptr(desc), uintptr(unsafe.Pointer(&errObj)))
	if pso == 0 {
		releaseObj(fn)
		releaseObj(lib)
		return 0, fmt.Errorf("metal: custom newRenderPipelineState (%s): %s", entry.Desc.Name, nsErrorMessage(errObj))
	}

	d.customPSOs[key] = customPSOEntry{lib: lib, fn: fn, pso: pso}
	return pso, nil
}
