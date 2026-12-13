package gpu

import (
	"fmt"
	"strings"
)

type shaderDialect struct {
	fnQual, v2, v3, v4         string
	clamp01Open, clamp01Close  string
	preamble, samplers         string
	clipSig, clipSetup         string
	clipLoopCond, clipXfGuard  string
	clipBufs                   [2]string // [clips, xforms]
	nv12Fn, i420Fn             string
	nv12Head, i420Head         string
	nv12Args, i420Args         string
	s0Expr, s1Expr, s2Expr     string
	wrapperHead, pfx, clipName string
	uvOutOfRange, clipCallTail string
	discardStmt, fragInit      string
	invokeStmt                 string
}

const sharedPortableMath = `struct _EtchTransform { {{V4}} H[3]; {{V4}} InvH[3]; uint isPersp; uint isAxisAligned; float invScaleMax; uint frontFacing; };
struct _EtchClipNode { {{V4}} rect; {{V4}} radii; int parentIdx; uint xfIdx; uint flags; uint pad0; };
struct EtchFrag { {{V2}} uv; {{V2}} local_px; {{V2}} size_px; {{V4}} color; {{V4}} u0; {{V4}} u1; {{V4}} u2; };
{{FN}}float _etch_sd_rounded_box({{V2}} p, {{V2}} b, {{V4}} r) {
    float rad = clamp((p.x >= 0.0) ? ((p.y < 0.0) ? r.y : r.z) : ((p.y < 0.0) ? r.x : r.w), 0.0, min(b.x, b.y));
    {{V2}} q = abs(p) - b + rad;
    return length(max(q, 0.0)) + min(max(q.x, q.y), 0.0) - rad;
}
{{FN}}float _etch_sd_rounded_box4_ext({{V2}} p, {{V2}} b, {{V4}} r, bool isSquircle, bool isBevel) {
    {{V2}} rx = (p.x >= 0.0) ? r.yz : r.xw;
    float rad = clamp((p.y >= 0.0) ? rx.y : rx.x, 0.0, min(b.x, b.y));
    {{V2}} q = abs(p) - b + rad;
    if (rad <= 0.001) return length(max(q, 0.0)) + min(max(q.x, q.y), 0.0);
    {{V2}} m = max(q, 0.0);
    if (isBevel) {
        if (q.x > 0.0 && q.y > 0.0) return (m.x + m.y - rad) * 0.70710678;
        return length(m) + min(max(q.x, q.y), 0.0) - rad;
    }
    if (isSquircle) {
        if (q.x > 0.0 && q.y > 0.0) {
            {{V2}} u = m / rad;
            {{V2}} u2 = u * u;
            float s = u2.x * u2.x + u2.y * u2.y;
            return ((s > 0.0) ? pow(s, 0.25) : 0.0) * rad + min(max(q.x, q.y), 0.0) - rad;
        }
        return length(m) + min(max(q.x, q.y), 0.0) - rad;
    }
    return length(m) + min(max(q.x, q.y), 0.0) - rad;
}
{{FN}}{{V2}} _etch_xform_inv(_EtchTransform xf, {{V2}} sp) {
    if (xf.isAxisAligned != 0u) return {{V2}}(xf.InvH[0].x * sp.x + xf.InvH[0].w, xf.InvH[1].y * sp.y + xf.InvH[1].w);
    float wx = xf.InvH[0].x * sp.x + xf.InvH[0].y * sp.y + xf.InvH[0].w;
    float wy = xf.InvH[1].x * sp.x + xf.InvH[1].y * sp.y + xf.InvH[1].w;
    float ww = xf.InvH[2].x * sp.x + xf.InvH[2].y * sp.y + xf.InvH[2].w;
    return (xf.isPersp != 0u) ? ({{V2}}(wx, wy) / max(ww, 1e-5)) : {{V2}}(wx, wy);
}
{{FN}}{{V3}} etch_yuv_to_rgb(float yVal, float cbVal, float crVal, int colorSpace, bool fullRange) {
    float y, cb, cr;
    if (fullRange) {
        y = yVal; cb = cbVal - 0.5; cr = crVal - 0.5;
    } else {
        y = {{C01O}}(yVal - 16.0 / 255.0) * (255.0 / 219.0){{C01C}};
        cb = (cbVal - 128.0 / 255.0) * (255.0 / 224.0);
        cr = (crVal - 128.0 / 255.0) * (255.0 / 224.0);
    }
    {{V3}} rgb;
    if (colorSpace == 1) {
        rgb = {{V3}}(y + 1.402 * cr, y - 0.34413629 * cb - 0.71413629 * cr, y + 1.772 * cb);
    } else if (colorSpace == 2) {
        rgb = {{V3}}(y + 1.4746 * cr, y - 0.16455313 * cb - 0.57135313 * cr, y + 1.8814 * cb);
    } else {
        rgb = {{V3}}(y + 1.5748 * cr, y - 0.18732427 * cb - 0.46812427 * cr, y + 1.8556 * cb);
    }
    return {{C01O}}rgb{{C01C}};
}
{{FN}}{{V3}} etch_yuv_to_rgb(float y, float u, float v, bool bt709, bool fullRange) { return etch_yuv_to_rgb(y, u, v, bt709 ? 0 : 1, fullRange); }
`

func (d *shaderDialect) renderHeader() string {
	r := strings.NewReplacer("{{FN}}", d.fnQual, "{{V2}}", d.v2, "{{V3}}", d.v3, "{{V4}}", d.v4, "{{C01O}}", d.clamp01Open, "{{C01C}}", d.clamp01Close)
	yuvSamplers := fmt.Sprintf(`%s%s %s(%s%s uv, int cs, bool fullRange) { %s c = %s.rg; return %s(etch_yuv_to_rgb(%s.r, c.x, c.y, cs, fullRange), 1.0); }
%s%s %s(%s%s uv, bool bt709, bool fullRange) { return %s(%suv, bt709 ? 0 : 1, fullRange); }
%s%s %s(%s%s uv, int cs, bool fullRange) { return %s(etch_yuv_to_rgb(%s.r, %s.r, %s.r, cs, fullRange), 1.0); }
%s%s %s(%s%s uv, bool bt709, bool fullRange) { return %s(%suv, bt709 ? 0 : 1, fullRange); }
`,
		d.fnQual, d.v4, d.nv12Fn, d.nv12Head, d.v2, d.v2, d.s1Expr, d.v4, d.s0Expr,
		d.fnQual, d.v4, d.nv12Fn, d.nv12Head, d.v2, d.nv12Fn, d.nv12Args,
		d.fnQual, d.v4, d.i420Fn, d.i420Head, d.v2, d.v4, d.s0Expr, d.s1Expr, d.s2Expr,
		d.fnQual, d.v4, d.i420Fn, d.i420Head, d.v2, d.i420Fn, d.i420Args)
	clipFn := fmt.Sprintf(`%sfloat _etch_eval_clip_chain(%s screenDIP, int clipIdx, float scale%s) {
%s    float cov = 1.0;
    for (int depth = 0, idx = clipIdx; depth < 16 && idx >= 0%s; depth++) {
        _EtchClipNode cn = %s[idx];
%s        _EtchTransform xf = %s[cn.xfIdx];
        %s lp = _etch_xform_inv(xf, screenDIP);
        float pxPerDIP = scale / max(xf.invScaleMax, 1e-4);
        %s hs = cn.rect.zw * 0.5, p = (lp - cn.rect.xy) - hs;
        float d = ((cn.flags & 3u) == 0u && (cn.flags & 4u) != 0u)
            ? _etch_sd_rounded_box(p, hs, %s(cn.radii.x, cn.radii.x, cn.radii.x, cn.radii.x))
            : _etch_sd_rounded_box4_ext(p, hs, cn.radii, (cn.flags & 1u) != 0u, (cn.flags & 2u) != 0u);
        cov *= %s0.5 - d * pxPerDIP%s;
        if (cov <= 0.001) return 0.0;
        idx = cn.parentIdx;
    }
    return cov;
}
`, d.fnQual, d.v2, d.clipSig, d.clipSetup, d.clipLoopCond, d.clipBufs[0], d.clipXfGuard, d.clipBufs[1], d.v2, d.v2, d.v4, d.clamp01Open, d.clamp01Close)
	return d.preamble + r.Replace(sharedPortableMath) + d.samplers + yuvSamplers + clipFn
}

func (d *shaderDialect) renderWrapper(entry string) string {
	p, lp, sp, pf, ci := d.pfx, d.pfx+"local_px", d.pfx+"size_px", d.pfx+"pflags", d.clipName
	return fmt.Sprintf(`
%s {
    %s r = %sradii_px;
    bool hasExt = (%s & 24u) != 0u;
    float cov = (r.x > 0.0 || r.y > 0.0 || r.z > 0.0 || r.w > 0.0 || hasExt)
        ? %s0.5 - (hasExt ? _etch_sd_rounded_box4_ext(%s - %s * 0.5, %s * 0.5, r, (%s & 8u) != 0u, (%s & 16u) != 0u) : _etch_sd_rounded_box(%s - %s * 0.5, %s * 0.5, r))%s
        : (%s ? 0.0 : 1.0);
    if (%s >= 0) cov *= _etch_eval_clip_chain(%sscreen_dip, %s, %sscale%s);
    if (cov <= 0.0) %s;
    %s
    %s
}
`, d.wrapperHead, d.v4, p, pf, d.clamp01Open, lp, sp, sp, pf, pf, lp, sp, sp, d.clamp01Close,
		d.uvOutOfRange, ci, p, ci, p, d.clipCallTail, d.discardStmt, d.fragInit, fmt.Sprintf(d.invokeStmt, entry))
}

var (
	mslDialect = shaderDialect{
		fnQual: "static inline ", v2: "float2", v3: "float3", v4: "float4", clamp01Open: "clamp(", clamp01Close: ", 0.0, 1.0)",
		preamble: "#include <metal_stdlib>\nusing namespace metal;\nstruct CustomOut { float4 position [[position]]; float2 uv, local_px, size_px, screen_dip; float4 color [[flat]], u0 [[flat]], u1 [[flat]], u2 [[flat]], radii_px [[flat]]; uint pflags [[flat]]; int clipIdx [[flat]]; float scale [[flat]]; };\n",
		clipSig:  ", const device _EtchClipNode* clips, const device _EtchTransform* xforms", clipBufs: [2]string{"clips", "xforms"},
		samplers: `static inline float4 _etch_msl_sample(texture2d<float> t0, texture2d<float> t1, texture2d<float> t2, texture2d<float> t3, sampler s, int idx, float2 uv) {
    if (idx == 0) return t0.sample(s, uv); if (idx == 1) return t1.sample(s, uv);
    if (idx == 2) return t2.sample(s, uv); if (idx == 3) return t3.sample(s, uv); return float4(0.0);
}
`,
		nv12Fn: "_etch_msl_nv12", nv12Head: "texture2d<float> t0, texture2d<float> t1, sampler s, ", nv12Args: "t0, t1, s, ",
		i420Fn: "_etch_msl_i420", i420Head: "texture2d<float> t0, texture2d<float> t1, texture2d<float> t2, sampler s, ", i420Args: "t0, t1, t2, s, ",
		s0Expr: "t0.sample(s, uv)", s1Expr: "t1.sample(s, uv)", s2Expr: "t2.sample(s, uv)",
		wrapperHead: "fragment float4 _etch_custom_fs(CustomOut in [[stage_in]], texture2d<float> tex0 [[texture(0)]], texture2d<float> tex1 [[texture(1)]], texture2d<float> tex2 [[texture(2)]], texture2d<float> tex3 [[texture(3)]], sampler sampLinear [[sampler(0)]], sampler sampNearest [[sampler(1)]], const device _EtchTransform* _xforms [[buffer(1)]], const device _EtchClipNode* _clips [[buffer(2)]])",
		pfx:         "in.", clipName: "in.clipIdx", uvOutOfRange: "(any(in.uv < 0.0) || any(in.uv >= 1.0))", clipCallTail: ", _clips, _xforms", discardStmt: "discard_fragment()",
		fragInit:   "EtchFrag frag{in.uv, in.local_px, in.size_px, in.color, in.u0, in.u1, in.u2};",
		invokeStmt: "return %s(frag, tex0, tex1, tex2, tex3, ((in.pflags & (1u << 14)) != 0u) ? sampNearest : sampLinear) * cov;",
	}
	glslDialect = shaderDialect{
		v2: "vec2", v3: "vec3", v4: "vec4", clamp01Open: "clamp(", clamp01Close: ", 0.0, 1.0)", preamble: "#version 460 core\n",
		clipSetup: "    int maxClips = _etch_clips.length(), maxXfs = _etch_xforms.length();\n", clipLoopCond: " && idx < maxClips", clipXfGuard: "        if (int(cn.xfIdx) >= maxXfs) break;\n",
		clipBufs: [2]string{"_etch_clips", "_etch_xforms"},
		samplers: `layout(std430, set = 0, binding = 2) readonly buffer _EtchXfBuf { _EtchTransform _etch_xforms[]; };
layout(std430, set = 0, binding = 3) readonly buffer _EtchClipBuf { _EtchClipNode _etch_clips[]; };
layout(location = 0) in vec2 v_uv; layout(location = 1) in vec2 v_local_px; layout(location = 2) flat in vec2 v_size_px;
layout(location = 3) flat in vec4 v_color; layout(location = 4) flat in vec4 v_u0; layout(location = 5) flat in vec4 v_u1;
layout(location = 6) flat in vec4 v_u2; layout(location = 7) flat in vec4 v_radii_px; layout(location = 8) flat in uint v_pflags;
layout(location = 9) flat in int v_clip_idx; layout(location = 10) in vec2 v_screen_dip; layout(location = 11) flat in float v_scale;
layout(set = 1, binding = 0) uniform texture2D u_tex[4]; layout(set = 1, binding = 1) uniform sampler u_sampLinear; layout(set = 1, binding = 2) uniform sampler u_sampNearest;
layout(location = 0) out vec4 o_color;
vec4 etch_sample(int idx, vec2 uv) {
    if (idx < 0 || idx > 3) return vec4(0.0);
    return ((v_pflags & (1u << 14)) != 0u) ? texture(sampler2D(u_tex[idx], u_sampNearest), uv) : texture(sampler2D(u_tex[idx], u_sampLinear), uv);
}
`,
		nv12Fn: "etch_sample_nv12", i420Fn: "etch_sample_i420",
		s0Expr: "etch_sample(0, uv)", s1Expr: "etch_sample(1, uv)", s2Expr: "etch_sample(2, uv)",
		wrapperHead: "void main()", pfx: "v_", clipName: "v_clip_idx",
		uvOutOfRange: "(any(lessThan(v_uv, vec2(0.0))) || any(greaterThanEqual(v_uv, vec2(1.0))))", discardStmt: "discard",
		fragInit:   "EtchFrag frag = EtchFrag(v_uv, v_local_px, v_size_px, v_color, v_u0, v_u1, v_u2);",
		invokeStmt: "o_color = %s(frag) * cov;",
	}
	hlslDialect = shaderDialect{
		v2: "float2", v3: "float3", v4: "float4", clamp01Open: "saturate(", clamp01Close: ")",
		preamble: `struct CustomOut {
    float4 position : SV_Position; float2 uv : TEXCOORD0; float2 local_px : TEXCOORD1; nointerpolation float2 size_px : TEXCOORD2;
    nointerpolation float4 color : COLOR0; nointerpolation float4 u0 : TEXCOORD3; nointerpolation float4 u1 : TEXCOORD4; nointerpolation float4 u2 : TEXCOORD5;
    nointerpolation float4 radii_px : TEXCOORD6; nointerpolation uint pflags : TEXCOORD7; float2 screen_dip : TEXCOORD8; nointerpolation int clipIdx : TEXCOORD9; nointerpolation float scale : TEXCOORD10;
};
cbuffer _EtchRootIdx : register(b1, space0) { uint4 _etch_idx[2]; };
`,
		clipSetup: "    [loop]\n",
		clipBufs:  [2]string{"_etch_clips", "_etch_xforms"},
		samplers: `StructuredBuffer<_EtchTransform> _etch_xforms : register(t2, space0);
StructuredBuffer<_EtchClipNode>  _etch_clips  : register(t3, space0);
Texture2D<float4> g_tex0 : register(t0, space1); Texture2D<float4> g_tex1 : register(t1, space1);
Texture2D<float4> g_tex2 : register(t2, space1); Texture2D<float4> g_tex3 : register(t3, space1);
SamplerState g_sampLinear : register(s0, space1); SamplerState g_sampNearest : register(s1, space1);
static bool _etch_nearest = false;
float  _etch_mod(float  x, float  y) { return x - y * floor(x / y); }
float2 _etch_mod(float2 x, float2 y) { return x - y * floor(x / y); }
float3 _etch_mod(float3 x, float3 y) { return x - y * floor(x / y); }
float4 _etch_mod(float4 x, float4 y) { return x - y * floor(x / y); }
float2 _etch_mod(float2 x, float  y) { return x - y * floor(x / y); }
float3 _etch_mod(float3 x, float  y) { return x - y * floor(x / y); }
float4 _etch_mod(float4 x, float  y) { return x - y * floor(x / y); }
float4 etch_sample(int idx, float2 uv) {
    if (idx == 0) return _etch_nearest ? g_tex0.SampleLevel(g_sampNearest, uv, 0.0) : g_tex0.SampleLevel(g_sampLinear, uv, 0.0);
    if (idx == 1) return _etch_nearest ? g_tex1.SampleLevel(g_sampNearest, uv, 0.0) : g_tex1.SampleLevel(g_sampLinear, uv, 0.0);
    if (idx == 2) return _etch_nearest ? g_tex2.SampleLevel(g_sampNearest, uv, 0.0) : g_tex2.SampleLevel(g_sampLinear, uv, 0.0);
    if (idx == 3) return _etch_nearest ? g_tex3.SampleLevel(g_sampNearest, uv, 0.0) : g_tex3.SampleLevel(g_sampLinear, uv, 0.0);
    return float4(0, 0, 0, 0);
}
`,
		nv12Fn: "etch_sample_nv12",
		i420Fn: "etch_sample_i420",
		s0Expr: "etch_sample(0, uv)", s1Expr: "etch_sample(1, uv)", s2Expr: "etch_sample(2, uv)",
		wrapperHead: "float4 _etch_custom_ps(CustomOut inp) : SV_Target", pfx: "inp.", clipName: "inp.clipIdx",
		uvOutOfRange: "(any(inp.uv < 0.0) || any(inp.uv >= 1.0))", discardStmt: "discard",
		fragInit:   "_etch_nearest = (inp.pflags & (1u << 14)) != 0u; EtchFrag frag; frag.uv = inp.uv; frag.local_px = inp.local_px; frag.size_px = inp.size_px; frag.color = inp.color; frag.u0 = inp.u0; frag.u1 = inp.u1; frag.u2 = inp.u2;",
		invokeStmt: "return %s(frag) * cov;",
	}

	portableMSLHeader  = mslDialect.renderHeader()
	portableGLSLHeader = glslDialect.renderHeader()
	portableHLSLHeader = hlslDialect.renderHeader()

	mslSampleRewriter = strings.NewReplacer("vec2", "float2", "vec3", "float3", "vec4", "float4", "etch_sample_nv12(", "_etch_msl_nv12(tex0, tex1, samp, ", "etch_sample_i420(", "_etch_msl_i420(tex0, tex1, tex2, samp, ", "etch_sample(", "_etch_msl_sample(tex0, tex1, tex2, tex3, samp, ")
)

func isShaderIdentChar(b byte) bool {
	return (b >= 'a' && b <= 'z') || (b >= 'A' && b <= 'Z') || (b >= '0' && b <= '9') || b == '_'
}

// rewritePortableToHLSL rewrites GLSL-like portable tokens (vec2..4, mix, fract, mod, inversesqrt)
// to HLSL SM 5.1 equivalents on strict identifier boundaries.
func rewritePortableToHLSL(src string) string {
	var b strings.Builder
	b.Grow(len(src) + 32)
	for i := 0; i < len(src); {
		if isShaderIdentChar(src[i]) && !(src[i] >= '0' && src[i] <= '9') {
			j := i + 1
			for j < len(src) && isShaderIdentChar(src[j]) {
				j++
			}
			tok := src[i:j]
			// Peek next non-space byte to detect function calls for mix/fract/mod/inversesqrt.
			k := j
			for k < len(src) && (src[k] == ' ' || src[k] == '\t') {
				k++
			}
			isCall := k < len(src) && src[k] == '('
			switch {
			case tok == "vec2":
				b.WriteString("float2")
			case tok == "vec3":
				b.WriteString("float3")
			case tok == "vec4":
				b.WriteString("float4")
			case isCall && tok == "mix":
				b.WriteString("lerp")
			case isCall && tok == "fract":
				b.WriteString("frac")
			case isCall && tok == "mod":
				b.WriteString("_etch_mod")
			case isCall && tok == "inversesqrt":
				b.WriteString("rsqrt")
			default:
				b.WriteString(tok)
			}
			i = j
			continue
		}
		b.WriteByte(src[i])
		i++
	}
	return b.String()
}

func resolveCustomEntry(entry string) string {
	if s := strings.TrimSpace(entry); s != "" {
		return s
	}
	return "etch_main"
}

// BuildPortableCustomMSL wraps a portable material body into a complete Metal 3.0 fragment translation unit.
func BuildPortableCustomMSL(desc MaterialDesc) string {
	entry, body := resolveCustomEntry(desc.EntryPoint), desc.MSLSource
	if body == "" {
		body = fmt.Sprintf("static inline float4 %s(EtchFrag frag, texture2d<float> tex0, texture2d<float> tex1, texture2d<float> tex2, texture2d<float> tex3, sampler samp) {\n(void)tex0; (void)tex1; (void)tex2; (void)tex3; (void)samp;\n%s\n}", entry, mslSampleRewriter.Replace(desc.PortableSource))
	}
	return portableMSLHeader + body + mslDialect.renderWrapper(entry)
}

// BuildPortableCustomGLSL wraps a portable material body into GLSL 460 suitable for glslc --target-env=vulkan1.3 --target-spv=spv1.6.
func BuildPortableCustomGLSL(desc MaterialDesc) string {
	entry := resolveCustomEntry(desc.EntryPoint)
	return portableGLSLHeader + fmt.Sprintf("vec4 %s(EtchFrag frag) {\n%s\n}", entry, desc.PortableSource) + glslDialect.renderWrapper(entry)
}

// BuildPortableCustomHLSL wraps a portable material body into HLSL SM 5.1 for D3D12.
func BuildPortableCustomHLSL(desc MaterialDesc) string {
	entry, body := resolveCustomEntry(desc.EntryPoint), desc.HLSLSource
	if body == "" {
		body = fmt.Sprintf("float4 %s(EtchFrag frag) {\n%s\n}", entry, rewritePortableToHLSL(desc.PortableSource))
	}
	return portableHLSLHeader + body + hlslDialect.renderWrapper(entry)
}
