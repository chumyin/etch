//go:build windows

package d3d11

import (
	"fmt"
	"strings"
	"unsafe"

	"github.com/ekesti/etch/gfx/gpu"
)

type customPSKey struct {
	regID  uint64
	matID  uint16
	matGen uint32
}

const d3d11CustomPreamble = `
Texture2D tex0 : register(t5);
Texture2D tex1 : register(t15);
Texture2D tex2 : register(t16);
Texture2D tex3 : register(t17);
SamplerState sampLinear : register(s0);
SamplerState sampPoint : register(s1);
SamplerState samp : register(s2);

struct CustomOut {
    float4 position : SV_Position;
    float2 uv       : TEXCOORD0;
    float2 local_px : TEXCOORD1;
    nointerpolation float2 size_px  : TEXCOORD2;
    nointerpolation float4 color    : TEXCOORD3;
    nointerpolation float4 u0       : TEXCOORD4;
    nointerpolation float4 u1       : TEXCOORD5;
    nointerpolation float4 u2       : TEXCOORD6;
    nointerpolation float4 radii_px : TEXCOORD7;
    nointerpolation uint   pflags   : TEXCOORD8;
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

float _etch_sd_rounded_box(float2 p, float2 b, float4 r) {
    float rad = (p.x >= 0.0) ? ((p.y < 0.0) ? r.y : r.z) : ((p.y < 0.0) ? r.x : r.w);
    rad = clamp(rad, 0.0, min(b.x, b.y));
    float2 q = abs(p) - b + rad;
    return length(max(q, 0.0)) + min(max(q.x, q.y), 0.0) - rad;
}
`

func buildCustomHLSLSource(snippet, entry string) string {
	var b strings.Builder
	b.Grow(len(d3d11CustomPreamble) + len(snippet) + 900)
	b.WriteString(d3d11CustomPreamble)
	b.WriteByte('\n')
	b.WriteString(snippet)
	b.WriteString(fmt.Sprintf(`
float4 _etch_custom_ps(CustomOut input) : SV_Target0 {
    float4 r = input.radii_px;
    bool has_radii = r.x > 0.0 || r.y > 0.0 || r.z > 0.0 || r.w > 0.0;
    float cov = 1.0;
    if (has_radii) {
        float2 hs = input.size_px * 0.5;
        float d = _etch_sd_rounded_box(input.local_px - hs, hs, r);
        cov = clamp(0.5 - d, 0.0, 1.0);
    } else if (input.uv.x < 0.0 || input.uv.y < 0.0 || input.uv.x >= 1.0 || input.uv.y >= 1.0) {
        cov = 0.0;
    }
    if (cov <= 0.0) {
        discard;
    }
    EtchFrag frag;
    frag.uv = input.uv;
    frag.local_px = input.local_px;
    frag.size_px = input.size_px;
    frag.color = input.color;
    frag.u0 = input.u0;
    frag.u1 = input.u1;
    frag.u2 = input.u2;
    return %s(frag) * cov;
}
`, entry))
	return b.String()
}

func (d *Device) releaseCustomPSs() {
	if d == nil {
		return
	}
	d.customPSMu.Lock()
	for _, ps := range d.customPSs {
		comRelease(ps)
	}
	clear(d.customPSs)
	d.customPSMu.Unlock()
}

func (d *Device) customPixelShader(entry gpu.MaterialEntry) (ps, blend uintptr, err error) {
	if d == nil || d.closed.Load() || entry.ID == 0 {
		return 0, 0, fmt.Errorf("d3d11: customPixelShader called on invalid device/material")
	}
	switch entry.Desc.BlendMode {
	case gpu.MaterialBlendOpaque:
		blend = d.blendDisabled
	case gpu.MaterialBlendAdd:
		blend = d.blendAdd
	default:
		blend = d.blendPremul
	}

	key := customPSKey{regID: entry.RegistryID, matID: entry.ID, matGen: entry.Gen}
	d.customPSMu.Lock()
	defer d.customPSMu.Unlock()

	if d.customPSs == nil {
		d.customPSs = make(map[customPSKey]uintptr, 8)
	}
	if cached := d.customPSs[key]; cached != 0 {
		return cached, blend, nil
	}

	for k, old := range d.customPSs {
		if k.matID == entry.ID && k.matGen != entry.Gen {
			comRelease(old)
			delete(d.customPSs, k)
		}
	}

	var bc []byte
	if len(entry.Desc.DXBC) > 0 {
		bc = entry.Desc.DXBC
	} else if entry.Desc.HLSLSource != "" {
		ep := entry.Desc.EntryPoint
		if ep == "" {
			ep = "etch_main"
		}
		wrapped := buildCustomHLSLSource(entry.Desc.HLSLSource, ep)
		bc, err = d3dCompile(wrapped, "_etch_custom_ps", "ps_5_0")
		if err != nil {
			return 0, 0, err
		}
	} else {
		return 0, 0, nil
	}

	var outPS uintptr
	hr := comCall4(
		d.d3dDev,
		vtblID3D11DeviceCreatePixelShader,
		uintptr(unsafe.Pointer(&bc[0])),
		uintptr(len(bc)),
		0,
		uintptr(unsafe.Pointer(&outPS)),
	)
	if comFailed(hr) || outPS == 0 {
		return 0, 0, hresultErr("CreatePixelShader(custom:"+entry.Desc.Name+")", hr)
	}
	d.customPSs[key] = outPS
	return outPS, blend, nil
}
