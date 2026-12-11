package gpu

import (
	"fmt"
	"strings"
)

const portableMSLHeader = `#include <metal_stdlib>
using namespace metal;
struct _EtchTransform { float4 H[3], InvH[3]; uint isPersp, isAxisAligned; float invScaleMax; uint frontFacing; };
struct _EtchClipNode { float4 rect, radii; int parentIdx; uint xfIdx, flags, pad0; };
struct CustomOut { float4 position [[position]]; float2 uv, local_px, size_px, screen_dip; float4 color [[flat]], u0 [[flat]], u1 [[flat]], u2 [[flat]], radii_px [[flat]]; uint pflags [[flat]]; int clipIdx [[flat]]; float scale [[flat]]; };
struct EtchFrag { float2 uv, local_px, size_px; float4 color, u0, u1, u2; };
static inline float _etch_sd_rounded_box(float2 p, float2 b, float4 r) { float rad = clamp((p.x >= 0.0f) ? ((p.y < 0.0f) ? r.y : r.z) : ((p.y < 0.0f) ? r.x : r.w), 0.0f, min(b.x, b.y)); float2 q = abs(p) - b + rad; return length(max(q, 0.0f)) + min(max(q.x, q.y), 0.0f) - rad; }
static inline float _etch_sd_rounded_box4_ext(float2 p, float2 b, float4 r, bool isSquircle, bool isBevel) {
    float2 rx = (p.x >= 0.0f) ? r.yz : r.xw;
    float rad = clamp((p.y >= 0.0f) ? rx.y : rx.x, 0.0f, min(b.x, b.y));
    float2 q = abs(p) - b + rad;
    if (rad <= 0.001f) return length(max(q, 0.0f)) + min(max(q.x, q.y), 0.0f);
    float2 m = max(q, 0.0f);
    if (isBevel) {
        if (q.x > 0.0f && q.y > 0.0f) return (m.x + m.y - rad) * 0.70710678f;
        return length(m) + min(max(q.x, q.y), 0.0f) - rad;
    }
    if (isSquircle) {
        if (q.x > 0.0f && q.y > 0.0f) {
            float2 u = m / rad;
            float u2x = u.x * u.x, u2y = u.y * u.y;
            return pow(u2x * u2x + u2y * u2y, 0.25f) * rad + min(max(q.x, q.y), 0.0f) - rad;
        }
        return length(m) + min(max(q.x, q.y), 0.0f) - rad;
    }
    return length(m) + min(max(q.x, q.y), 0.0f) - rad;
}
static inline float2 _etch_xform_inv(_EtchTransform xf, float2 sp) {
    if (xf.isAxisAligned != 0u) return float2(xf.InvH[0].x * sp.x + xf.InvH[0].w, xf.InvH[1].y * sp.y + xf.InvH[1].w);
    float wx = xf.InvH[0].x * sp.x + xf.InvH[0].y * sp.y + xf.InvH[0].w;
    float wy = xf.InvH[1].x * sp.x + xf.InvH[1].y * sp.y + xf.InvH[1].w;
    float ww = xf.InvH[2].x * sp.x + xf.InvH[2].y * sp.y + xf.InvH[2].w;
    return (xf.isPersp != 0u) ? (float2(wx, wy) / max(ww, 1e-5f)) : float2(wx, wy);
}
static inline float _etch_eval_clip_chain(float2 screenDIP, int clipIdx, float scale, const device _EtchClipNode* clips, const device _EtchTransform* xforms) {
    float cov = 1.0f;
    for (int depth = 0, idx = clipIdx; depth < 16 && idx >= 0; depth++) {
        _EtchClipNode cn = clips[idx];
        _EtchTransform xf = xforms[cn.xfIdx];
        float2 lp = _etch_xform_inv(xf, screenDIP);
        float pxPerDIP = scale / max(xf.invScaleMax, 1e-4f);
        float2 hs = cn.rect.zw * 0.5f, p = (lp - cn.rect.xy) - hs;
        float d = ((cn.flags & 3u) == 0u && (cn.flags & 4u) != 0u)
            ? _etch_sd_rounded_box(p, hs, float4(cn.radii.x))
            : _etch_sd_rounded_box4_ext(p, hs, cn.radii, (cn.flags & 1u) != 0u, (cn.flags & 2u) != 0u);
        cov *= clamp(0.5f - d * pxPerDIP, 0.0f, 1.0f);
        if (cov <= 0.001f) return 0.0f;
        idx = cn.parentIdx;
    }
    return cov;
}
static inline float3 etch_yuv_to_rgb(float y, float u, float v, bool bt709, bool fullRange) {
    float cy = fullRange ? y : (y - 16.0f/255.0f) * (255.0f/219.0f);
    float cu = u - 0.5f, cv = v - 0.5f;
    float s = fullRange ? 1.0f : (255.0f/224.0f);
    cu *= s; cv *= s;
    float kr = bt709 ? 0.2126f : 0.299f, kb = bt709 ? 0.0722f : 0.114f, kg = 1.0f - kr - kb;
    return clamp(float3(cy + 2.0f*(1.0f-kr)*cv, cy - 2.0f*(kb*(1.0f-kb)/kg)*cu - 2.0f*(kr*(1.0f-kr)/kg)*cv, cy + 2.0f*(1.0f-kb)*cu), 0.0f, 1.0f);
}
static inline float4 _etch_msl_sample(texture2d<float> t0, texture2d<float> t1, texture2d<float> t2, texture2d<float> t3, sampler s, int idx, float2 uv) {
    if (idx == 0) return t0.sample(s, uv);
    if (idx == 1) return t1.sample(s, uv);
    if (idx == 2) return t2.sample(s, uv);
    if (idx == 3) return t3.sample(s, uv);
    return float4(0.0f);
}
static inline float4 _etch_msl_nv12(texture2d<float> t0, texture2d<float> t1, sampler s, float2 uv, bool bt709, bool fullRange) {
    float y = t0.sample(s, uv).r;
    float2 c = t1.sample(s, uv).rg;
    return float4(etch_yuv_to_rgb(y, c.x, c.y, bt709, fullRange), 1.0f);
}
static inline float4 _etch_msl_i420(texture2d<float> t0, texture2d<float> t1, texture2d<float> t2, sampler s, float2 uv, bool bt709, bool fullRange) {
    return float4(etch_yuv_to_rgb(t0.sample(s, uv).r, t1.sample(s, uv).r, t2.sample(s, uv).r, bt709, fullRange), 1.0f);
}
`

const portableGLSLHeader = `#version 460 core
struct _EtchTransform { vec4 H[3]; vec4 InvH[3]; uint isPersp; uint isAxisAligned; float invScaleMax; uint frontFacing; };
struct _EtchClipNode { vec4 rect; vec4 radii; int parentIdx; uint xfIdx; uint flags; uint pad0; };
layout(std430, set = 0, binding = 2) readonly buffer _EtchXfBuf   { _EtchTransform _etch_xforms[]; };
layout(std430, set = 0, binding = 3) readonly buffer _EtchClipBuf { _EtchClipNode _etch_clips[]; };
layout(location = 0) in vec2 v_uv;
layout(location = 1) in vec2 v_local_px;
layout(location = 2) flat in vec2 v_size_px;
layout(location = 3) flat in vec4 v_color;
layout(location = 4) flat in vec4 v_u0;
layout(location = 5) flat in vec4 v_u1;
layout(location = 6) flat in vec4 v_u2;
layout(location = 7) flat in vec4 v_radii_px;
layout(location = 8) flat in uint v_pflags;
layout(location = 9) flat in int v_clip_idx;
layout(location = 10) in vec2 v_screen_dip;
layout(location = 11) flat in float v_scale;
layout(set = 1, binding = 0) uniform texture2D u_tex[4];
layout(set = 1, binding = 1) uniform sampler u_sampLinear;
layout(set = 1, binding = 2) uniform sampler u_sampNearest;
layout(location = 0) out vec4 o_color;
struct EtchFrag { vec2 uv; vec2 local_px; vec2 size_px; vec4 color; vec4 u0; vec4 u1; vec4 u2; };
vec4 etch_sample(int idx, vec2 uv) {
    if (idx < 0 || idx > 3) return vec4(0.0);
    bool nearest = (v_pflags & (1u << 14)) != 0u;
    return nearest ? texture(sampler2D(u_tex[idx], u_sampNearest), uv) : texture(sampler2D(u_tex[idx], u_sampLinear), uv);
}
vec3 etch_yuv_to_rgb(float y, float u, float v, bool bt709, bool fullRange) {
    float cy = fullRange ? y : (y - 16.0/255.0) * (255.0/219.0);
    float cu = u - 0.5, cv = v - 0.5;
    float s = fullRange ? 1.0 : (255.0/224.0);
    cu *= s; cv *= s;
    float kr = bt709 ? 0.2126 : 0.299, kb = bt709 ? 0.0722 : 0.114, kg = 1.0 - kr - kb;
    return clamp(vec3(cy + 2.0*(1.0-kr)*cv, cy - 2.0*(kb*(1.0-kb)/kg)*cu - 2.0*(kr*(1.0-kr)/kg)*cv, cy + 2.0*(1.0-kb)*cu), 0.0, 1.0);
}
vec4 etch_sample_nv12(vec2 uv, bool bt709, bool fullRange) {
    float y = etch_sample(0, uv).r;
    vec2 c = etch_sample(1, uv).rg;
    return vec4(etch_yuv_to_rgb(y, c.x, c.y, bt709, fullRange), 1.0);
}
vec4 etch_sample_i420(vec2 uv, bool bt709, bool fullRange) {
    return vec4(etch_yuv_to_rgb(etch_sample(0, uv).r, etch_sample(1, uv).r, etch_sample(2, uv).r, bt709, fullRange), 1.0);
}
float _etch_sd_rounded_box(vec2 p, vec2 b, vec4 r) {
    float rad = clamp((p.x >= 0.0) ? ((p.y < 0.0) ? r.y : r.z) : ((p.y < 0.0) ? r.x : r.w), 0.0, min(b.x, b.y));
    vec2 q = abs(p) - b + rad;
    return length(max(q, 0.0)) + min(max(q.x, q.y), 0.0) - rad;
}
float _etch_sd_rounded_box4_ext(vec2 p, vec2 b, vec4 r, bool isSquircle, bool isBevel) {
    vec2 rx = (p.x >= 0.0) ? r.yz : r.xw;
    float rad = clamp((p.y >= 0.0) ? rx.y : rx.x, 0.0, min(b.x, b.y));
    vec2 q = abs(p) - b + rad;
    if (rad <= 0.001) return length(max(q, 0.0)) + min(max(q.x, q.y), 0.0);
    vec2 m = max(q, 0.0);
    if (isBevel) {
        if (q.x > 0.0 && q.y > 0.0) return (m.x + m.y - rad) * 0.70710678;
        return length(m) + min(max(q.x, q.y), 0.0) - rad;
    }
    if (isSquircle) {
        if (q.x > 0.0 && q.y > 0.0) {
            vec2 u = m / rad;
            vec2 u2 = u * u;
            return pow(u2.x * u2.x + u2.y * u2.y, 0.25) * rad + min(max(q.x, q.y), 0.0) - rad;
        }
        return length(m) + min(max(q.x, q.y), 0.0) - rad;
    }
    return length(m) + min(max(q.x, q.y), 0.0) - rad;
}
vec2 _etch_xform_inv(_EtchTransform xf, vec2 sp) {
    if (xf.isAxisAligned != 0u) return vec2(xf.InvH[0].x * sp.x + xf.InvH[0].w, xf.InvH[1].y * sp.y + xf.InvH[1].w);
    float wx = xf.InvH[0].x * sp.x + xf.InvH[0].y * sp.y + xf.InvH[0].w;
    float wy = xf.InvH[1].x * sp.x + xf.InvH[1].y * sp.y + xf.InvH[1].w;
    float ww = xf.InvH[2].x * sp.x + xf.InvH[2].y * sp.y + xf.InvH[2].w;
    return (xf.isPersp != 0u) ? (vec2(wx, wy) / max(ww, 1e-5)) : vec2(wx, wy);
}
float _etch_eval_clip_chain(vec2 screenDIP, int clipIdx, float scale) {
    float cov = 1.0;
    int maxClips = _etch_clips.length();
    int maxXfs = _etch_xforms.length();
    for (int depth = 0, idx = clipIdx; depth < 16 && idx >= 0 && idx < maxClips; depth++) {
        _EtchClipNode cn = _etch_clips[idx];
        if (int(cn.xfIdx) >= maxXfs) break;
        _EtchTransform xf = _etch_xforms[cn.xfIdx];
        vec2 lp = _etch_xform_inv(xf, screenDIP);
        float pxPerDIP = scale / max(xf.invScaleMax, 1e-4);
        vec2 hs = cn.rect.zw * 0.5, p = (lp - cn.rect.xy) - hs;
        float d = ((cn.flags & 3u) == 0u && (cn.flags & 4u) != 0u)
            ? _etch_sd_rounded_box(p, hs, vec4(cn.radii.x))
            : _etch_sd_rounded_box4_ext(p, hs, cn.radii, (cn.flags & 1u) != 0u, (cn.flags & 2u) != 0u);
        cov *= clamp(0.5 - d * pxPerDIP, 0.0, 1.0);
        if (cov <= 0.001) return 0.0;
        idx = cn.parentIdx;
    }
    return cov;
}
`

const portableHLSLHeader = `struct _EtchTransform { float4 H[3]; float4 InvH[3]; uint isPersp; uint isAxisAligned; float invScaleMax; uint frontFacing; };
struct _EtchClipNode { float4 rect; float4 radii; int parentIdx; uint xfIdx; uint flags; uint pad0; };
struct CustomOut {
    float4 position : SV_Position;
    float2 uv : TEXCOORD0;
    float2 local_px : TEXCOORD1;
    nointerpolation float2 size_px : TEXCOORD2;
    nointerpolation float4 color : COLOR0;
    nointerpolation float4 u0 : TEXCOORD3;
    nointerpolation float4 u1 : TEXCOORD4;
    nointerpolation float4 u2 : TEXCOORD5;
    nointerpolation float4 radii_px : TEXCOORD6;
    nointerpolation uint pflags : TEXCOORD7;
    float2 screen_dip : TEXCOORD8;
    nointerpolation int clipIdx : TEXCOORD9;
    nointerpolation float scale : TEXCOORD10;
};
struct EtchFrag { float2 uv; float2 local_px; float2 size_px; float4 color; float4 u0; float4 u1; float4 u2; };
cbuffer _EtchRootIdx : register(b1, space0) { uint4 _etch_idx[2]; };
Texture2D<float4> g_tex0 : register(t0, space1);
Texture2D<float4> g_tex1 : register(t1, space1);
Texture2D<float4> g_tex2 : register(t2, space1);
Texture2D<float4> g_tex3 : register(t3, space1);
SamplerState g_sampLinear : register(s0, space1);
SamplerState g_sampNearest : register(s1, space1);
float3 etch_yuv_to_rgb(float y, float u, float v, bool bt709, bool fullRange) {
    float cy = fullRange ? y : (y - 16.0/255.0) * (255.0/219.0);
    float cu = u - 0.5, cv = v - 0.5;
    float s = fullRange ? 1.0 : (255.0/224.0);
    cu *= s; cv *= s;
    float kr = bt709 ? 0.2126 : 0.299, kb = bt709 ? 0.0722 : 0.114, kg = 1.0 - kr - kb;
    return saturate(float3(cy + 2.0*(1.0-kr)*cv, cy - 2.0*(kb*(1.0-kb)/kg)*cu - 2.0*(kr*(1.0-kr)/kg)*cv, cy + 2.0*(1.0-kb)*cu));
}
float _etch_sd_rounded_box(float2 p, float2 b, float4 r) {
    float rad = clamp((p.x >= 0.0) ? ((p.y < 0.0) ? r.y : r.z) : ((p.y < 0.0) ? r.x : r.w), 0.0, min(b.x, b.y));
    float2 q = abs(p) - b + rad;
    return length(max(q, 0.0)) + min(max(q.x, q.y), 0.0) - rad;
}
float _etch_sd_rounded_box4_ext(float2 p, float2 b, float4 r, bool isSquircle, bool isBevel) {
    float2 rx = (p.x >= 0.0) ? r.yz : r.xw;
    float rad = clamp((p.y >= 0.0) ? rx.y : rx.x, 0.0, min(b.x, b.y));
    float2 q = abs(p) - b + rad;
    if (rad <= 0.001) return length(max(q, 0.0)) + min(max(q.x, q.y), 0.0);
    float2 m = max(q, 0.0);
    if (isBevel) {
        if (q.x > 0.0 && q.y > 0.0) return (m.x + m.y - rad) * 0.70710678;
        return length(m) + min(max(q.x, q.y), 0.0) - rad;
    }
    if (isSquircle) {
        if (q.x > 0.0 && q.y > 0.0) {
            float2 u = m / rad;
            float u2x = u.x * u.x, u2y = u.y * u.y;
            float s = u2x * u2x + u2y * u2y;
            return ((s > 0.0) ? pow(s, 0.25) : 0.0) * rad + min(max(q.x, q.y), 0.0) - rad;
        }
        return length(m) + min(max(q.x, q.y), 0.0) - rad;
    }
    return length(m) + min(max(q.x, q.y), 0.0) - rad;
}
float2 _etch_xform_inv(_EtchTransform xf, float2 sp) {
    if (xf.isAxisAligned != 0u) return float2(xf.InvH[0].x * sp.x + xf.InvH[0].w, xf.InvH[1].y * sp.y + xf.InvH[1].w);
    float wx = xf.InvH[0].x * sp.x + xf.InvH[0].y * sp.y + xf.InvH[0].w;
    float wy = xf.InvH[1].x * sp.x + xf.InvH[1].y * sp.y + xf.InvH[1].w;
    float ww = xf.InvH[2].x * sp.x + xf.InvH[2].y * sp.y + xf.InvH[2].w;
    return (xf.isPersp != 0u) ? (float2(wx, wy) / max(ww, 1e-5)) : float2(wx, wy);
}
float _etch_eval_clip_chain(float2 screenDIP, int clipIdx, float scale) {
    uint hb = _etch_idx[0].y;
    StructuredBuffer<_EtchTransform> xforms = ResourceDescriptorHeap[hb + 2u];
    StructuredBuffer<_EtchClipNode>  clips  = ResourceDescriptorHeap[hb + 3u];
    float cov = 1.0;
    [loop]
    for (int depth = 0, idx = clipIdx; depth < 16 && idx >= 0; depth++) {
        _EtchClipNode cn = clips[idx];
        _EtchTransform xf = xforms[cn.xfIdx];
        float2 lp = _etch_xform_inv(xf, screenDIP);
        float pxPerDIP = scale / max(xf.invScaleMax, 1e-4);
        float2 hs = cn.rect.zw * 0.5, p = (lp - cn.rect.xy) - hs;
        float d = ((cn.flags & 3u) == 0u && (cn.flags & 4u) != 0u)
            ? _etch_sd_rounded_box(p, hs, float4(cn.radii.x, cn.radii.x, cn.radii.x, cn.radii.x))
            : _etch_sd_rounded_box4_ext(p, hs, cn.radii, (cn.flags & 1u) != 0u, (cn.flags & 2u) != 0u);
        cov *= saturate(0.5 - d * pxPerDIP);
        if (cov <= 0.001) return 0.0;
        idx = cn.parentIdx;
    }
    return cov;
}
float4 _etch_hlsl_sample(bool nearest, int idx, float2 uv) {
    if (idx == 0) return nearest ? g_tex0.Sample(g_sampNearest, uv) : g_tex0.Sample(g_sampLinear, uv);
    if (idx == 1) return nearest ? g_tex1.Sample(g_sampNearest, uv) : g_tex1.Sample(g_sampLinear, uv);
    if (idx == 2) return nearest ? g_tex2.Sample(g_sampNearest, uv) : g_tex2.Sample(g_sampLinear, uv);
    if (idx == 3) return nearest ? g_tex3.Sample(g_sampNearest, uv) : g_tex3.Sample(g_sampLinear, uv);
    return float4(0, 0, 0, 0);
}
float4 _etch_hlsl_nv12(bool nearest, float2 uv, bool bt709, bool fullRange) {
    float y = _etch_hlsl_sample(nearest, 0, uv).r;
    float2 c = _etch_hlsl_sample(nearest, 1, uv).rg;
    return float4(etch_yuv_to_rgb(y, c.x, c.y, bt709, fullRange), 1.0);
}
float4 _etch_hlsl_i420(bool nearest, float2 uv, bool bt709, bool fullRange) {
    return float4(etch_yuv_to_rgb(_etch_hlsl_sample(nearest, 0, uv).r, _etch_hlsl_sample(nearest, 1, uv).r, _etch_hlsl_sample(nearest, 2, uv).r, bt709, fullRange), 1.0);
}
`

func resolveCustomEntry(entry string) string {
	if strings.TrimSpace(entry) == "" {
		return "etch_main"
	}
	return strings.TrimSpace(entry)
}

// BuildPortableCustomMSL wraps a portable material body into a complete Metal 3.0 fragment translation unit.
func BuildPortableCustomMSL(desc MaterialDesc) string {
	entry := resolveCustomEntry(desc.EntryPoint)
	body := desc.MSLSource
	if body == "" {
		body = fmt.Sprintf(`static inline float4 %s(EtchFrag frag, texture2d<float> tex0, texture2d<float> tex1, texture2d<float> tex2, texture2d<float> tex3, sampler samp) {
(void)tex0; (void)tex1; (void)tex2; (void)tex3; (void)samp;
%s
}`, entry, rewritePortableMSLSamples(desc.PortableSource))
	}
	return portableMSLHeader + body + fmt.Sprintf(`
fragment float4 _etch_custom_fs(CustomOut in [[stage_in]], texture2d<float> tex0 [[texture(0)]], texture2d<float> tex1 [[texture(1)]], texture2d<float> tex2 [[texture(2)]], texture2d<float> tex3 [[texture(3)]], sampler sampLinear [[sampler(0)]], sampler sampNearest [[sampler(1)]], const device _EtchTransform* _xforms [[buffer(1)]], const device _EtchClipNode* _clips [[buffer(2)]]) {
    float4 r = in.radii_px;
    bool hasExt = (in.pflags & 24u) != 0u;
    float cov = (r.x > 0.0f || r.y > 0.0f || r.z > 0.0f || r.w > 0.0f || hasExt)
        ? clamp(0.5f - (hasExt ? _etch_sd_rounded_box4_ext(in.local_px - in.size_px * 0.5f, in.size_px * 0.5f, r, (in.pflags & 8u) != 0u, (in.pflags & 16u) != 0u) : _etch_sd_rounded_box(in.local_px - in.size_px * 0.5f, in.size_px * 0.5f, r)), 0.0f, 1.0f)
        : ((any(in.uv < 0.0f) || any(in.uv >= 1.0f)) ? 0.0f : 1.0f);
    if (in.clipIdx >= 0) cov *= _etch_eval_clip_chain(in.screen_dip, in.clipIdx, in.scale, _clips, _xforms);
    if (cov <= 0.0f) discard_fragment();
    EtchFrag frag{in.uv, in.local_px, in.size_px, in.color, in.u0, in.u1, in.u2};
    return %s(frag, tex0, tex1, tex2, tex3, ((in.pflags & (1u << 14)) != 0u) ? sampNearest : sampLinear) * cov;
}
`, entry)
}

func rewritePortableMSLSamples(src string) string {
	return strings.NewReplacer(
		"vec2", "float2",
		"vec3", "float3",
		"vec4", "float4",
		"etch_sample_nv12(", "_etch_msl_nv12(tex0, tex1, samp, ",
		"etch_sample_i420(", "_etch_msl_i420(tex0, tex1, tex2, samp, ",
		"etch_sample(", "_etch_msl_sample(tex0, tex1, tex2, tex3, samp, ",
	).Replace(src)
}

// BuildPortableCustomGLSL wraps a portable material body into GLSL 460 suitable for glslc --target-env=vulkan1.3 --target-spv=spv1.6.
func BuildPortableCustomGLSL(desc MaterialDesc) string {
	entry := resolveCustomEntry(desc.EntryPoint)
	return portableGLSLHeader + fmt.Sprintf(`vec4 %s(EtchFrag frag) {
%s
}
void main() {
    vec4 r = v_radii_px;
    bool hasExt = (v_pflags & 24u) != 0u;
    float cov = (r.x > 0.0 || r.y > 0.0 || r.z > 0.0 || r.w > 0.0 || hasExt)
        ? clamp(0.5 - (hasExt ? _etch_sd_rounded_box4_ext(v_local_px - v_size_px * 0.5, v_size_px * 0.5, r, (v_pflags & 8u) != 0u, (v_pflags & 16u) != 0u) : _etch_sd_rounded_box(v_local_px - v_size_px * 0.5, v_size_px * 0.5, r)), 0.0, 1.0)
        : ((any(lessThan(v_uv, vec2(0.0))) || any(greaterThanEqual(v_uv, vec2(1.0)))) ? 0.0 : 1.0);
    if (v_clip_idx >= 0) cov *= _etch_eval_clip_chain(v_screen_dip, v_clip_idx, v_scale);
    if (cov <= 0.0) discard;
    EtchFrag frag = EtchFrag(v_uv, v_local_px, v_size_px, v_color, v_u0, v_u1, v_u2);
    o_color = %s(frag) * cov;
}
`, entry, desc.PortableSource, entry)
}

// BuildPortableCustomHLSL wraps a portable material body into HLSL SM 6.6 for D3D12.
func BuildPortableCustomHLSL(desc MaterialDesc) string {
	entry := resolveCustomEntry(desc.EntryPoint)
	body := desc.HLSLSource
	if body == "" {
		body = fmt.Sprintf(`float4 %s(EtchFrag frag, uint pflags) {
    bool nearest = (pflags & (1u << 14)) != 0u;
    (void)nearest;
    %s
}
`, entry, rewritePortableHLSLSamples(desc.PortableSource))
	}
	return portableHLSLHeader + body + fmt.Sprintf(`
float4 _etch_custom_ps(CustomOut inp) : SV_Target {
    float4 r = inp.radii_px;
    bool hasExt = (inp.pflags & 24u) != 0u;
    float cov = (r.x > 0.0 || r.y > 0.0 || r.z > 0.0 || r.w > 0.0 || hasExt)
        ? saturate(0.5 - (hasExt ? _etch_sd_rounded_box4_ext(inp.local_px - inp.size_px * 0.5, inp.size_px * 0.5, r, (inp.pflags & 8u) != 0u, (inp.pflags & 16u) != 0u) : _etch_sd_rounded_box(inp.local_px - inp.size_px * 0.5, inp.size_px * 0.5, r)))
        : ((any(inp.uv < 0.0) || any(inp.uv >= 1.0)) ? 0.0 : 1.0);
    if (inp.clipIdx >= 0) cov *= _etch_eval_clip_chain(inp.screen_dip, inp.clipIdx, inp.scale);
    if (cov <= 0.0) discard;
    EtchFrag frag;
    frag.uv = inp.uv; frag.local_px = inp.local_px; frag.size_px = inp.size_px;
    frag.color = inp.color; frag.u0 = inp.u0; frag.u1 = inp.u1; frag.u2 = inp.u2;
    return %s(frag, inp.pflags) * cov;
}
`, entry)
}

func rewritePortableHLSLSamples(src string) string {
	return strings.NewReplacer(
		"vec2", "float2",
		"vec3", "float3",
		"vec4", "float4",
		"etch_sample_nv12(", "_etch_hlsl_nv12(nearest, ",
		"etch_sample_i420(", "_etch_hlsl_i420(nearest, ",
		"etch_sample(", "_etch_hlsl_sample(nearest, ",
	).Replace(src)
}
