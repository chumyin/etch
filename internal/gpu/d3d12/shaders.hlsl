// Etch 1.0 (Lavender) Unified HLSL SM 6.6 Shader — ABI matched to gfx/scene/abi.go.

static const uint KIND_RECT      = 0u;
static const uint KIND_GRADIENT  = 1u;
static const uint KIND_SHADOW    = 2u;
static const uint KIND_GLYPH     = 3u;
static const uint KIND_BEZIER    = 4u;
static const uint KIND_GLYPH_RUN = 5u;
static const uint KIND_CURVE     = 6u;
static const uint KIND_IMAGE     = 7u;
static const uint KIND_BACKDROP  = 9u;

static const uint FLAG_OPAQUE_RECT    = 1u << 0;
static const uint FLAG_PARAM_COLOR    = 1u << 1;
static const uint FLAG_COLOR_EMOJI    = 1u << 2;
static const uint FLAG_SQUIRCLE       = 1u << 3;
static const uint FLAG_BEVEL          = 1u << 4;
static const uint FLAG_RADII4_PACKED  = 1u << 5;
static const uint FLAG_INSET_SHADOW   = 1u << 6;
static const uint FLAG_BORDER_DASHED  = 1u << 7;
static const uint FLAG_GRAD_RADIAL    = 1u << 8;
static const uint FLAG_GRAD_CONIC     = 1u << 9;
static const uint FLAG_GRAD_OKLAB     = 1u << 10;
static const uint FLAG_GRAD_MULTISTOP = 1u << 11;
static const uint FLAG_CURVE_EVENODD  = 1u << 12;
static const uint FLAG_FILTER_NEAREST = 1u << 14;
static const uint FLAG_EXTERNAL_TEX   = 1u << 15;

static const uint CLIP_FLAG_SQUIRCLE  = 1u << 0;
static const uint CLIP_FLAG_BEVEL     = 1u << 1;
static const uint CLIP_FLAG_UNIFORM   = 1u << 2;
static const uint CLIP_FLAG_AXIS_RECT = 1u << 3;

static const uint PATCH_ITEM   = 1u << 0;
static const uint PATCH_BOUNDS = 1u << 1;
static const uint PATCH_CLEAR  = 1u << 2;

static const uint MASK_ALPHA          = 1u;
static const uint MASK_LUMINANCE      = 2u;
static const uint MASK_INVERTED_ALPHA = 3u;

static const uint TEX_FLAG_A8         = 1u << 1;
static const uint TEX_FLAG_NV12       = 1u << 2;
static const uint TEX_FLAG_BT601      = 1u << 3;
static const uint TEX_FLAG_BT2020     = 1u << 4;
static const uint TEX_FLAG_FULL_RANGE = 1u << 5;

static const float SLUG_EARLY_BREAK_PAD = 1.5;
static const float SLUG_BAND_BBOX_EPS   = 1e-3;
static const float PI_F                 = 3.14159265359;

static const uint HEAP_ITEMS         = 0u;
static const uint HEAP_BOUNDS        = 1u;
static const uint HEAP_XFORMS        = 2u;
static const uint HEAP_CLIPS         = 3u;
static const uint HEAP_PARAMS        = 4u;
static const uint HEAP_GLYPH_INSTS   = 5u;
static const uint HEAP_GLYPH_METRICS = 6u;
static const uint HEAP_CURVE_SHAPES  = 7u;
static const uint HEAP_CURVE_SEGS    = 8u;
static const uint HEAP_CURVE_BANDS   = 9u;
static const uint HEAP_CURVE_INDICES = 10u;
static const uint HEAP_BRUSHES       = 11u;
static const uint HEAP_GRAD_STOPS    = 12u;
static const uint HEAP_TEX_SLOT_MAP  = 13u;
static const uint HEAP_TEX_METAS     = 14u;
static const uint HEAP_TEX_TABLE     = 15u;
static const uint HEAP_VIS_ALL       = 16u;
static const uint HEAP_VIS_OPQ       = 17u;
static const uint HEAP_DIRTY_RECTS   = 18u;
static const uint HEAP_SPANS         = 19u;
static const uint HEAP_CHUNKS        = 20u;
static const uint HEAP_PATCHES       = 21u;
static const uint HEAP_CULL_COUNTS   = 22u;
static const uint HEAP_CULL_OFFSETS  = 23u;
static const uint HEAP_VIS_ALL_UAV   = 24u;
static const uint HEAP_VIS_OPQ_UAV   = 25u;
static const uint HEAP_IND_ARGS_UAV  = 26u;
static const uint HEAP_ITEMS_UAV     = 27u;
static const uint HEAP_BOUNDS_UAV    = 28u;

struct Item {
    float4 geom;
    float4 color0;
    float4 param;
    uint   kind;
    int    clipIdx;
    float  extra0;
    uint   xfFlags;
};

struct ParamEntry {
    float4 color;
    float4 scalars;
};

struct CullBounds {
    float lx0, ly0, lx1, ly1;
    uint  xfFlags, glyphCount, spanId, psoBucket;
};

struct TransformGPU {
    float4 H[3];
    float4 InvH[3];
    uint   isPersp, isAxisAligned;
    float  invScaleMax;
    uint   frontFacing;
};

struct ClipNode {
    float4 rect;
    float4 radii;
    int    parentIdx;
    uint   xfIdx, flags, pad0;
};

struct GlyphInst {
    uint dxyQ4;
    uint metFlags;
};

struct GlyphMetric {
    float u0, v0, du, dv, w, h;
    uint  page, atlasKind;
};

struct PatchRec {
    Item   item;
    float4 bounds;
    uint   slot, spanId, glyphCount, flags;
};

struct BrushGPU {
    uint   kind, flags;
    float2 p0, p1;
    float4 color0;
    float4 color1;
    float2 stops;
};

struct GradientStopGPU {
    float4 color;
    float  offset;
    float3 pad;
};

struct CurveSegGPU {
    float2 p0, p1, p2, pad;
};

struct CurveBandGPU {
    uint start, count;
};

struct CurveShapeGPU {
    float4 bbox;
    uint   hBandStart, vBandStart, segStart, counts;
};

struct SpanDescGPU {
    uint firstItem, itemCount, chunkStart, chunkCount;
};

struct SpanChunkGPU {
    uint firstItem, itemCount, spanIdx, pad;
};

struct IndirectCmdArgs {
    uint baseInstance;
    uint vertexCount;
    uint instanceCount;
    uint vertexStart;
    uint baseInstanceArg;
};

struct TexMeta {
    uint   texIdx, uvTexIdx, flags, pad;
    float4 roiRect;
};

struct FrameUniforms {
    uint  itemCount, spanCount;
    float vpW, vpH, scale;
    uint  dirtyRectCount, patchCount, chunkCount;
    float originX, originY, targetW, targetH, dstOffX, dstOffY;
    uint  backdropCount, pad1;
};

struct GroupOpUniforms {
    float4 rect, atlasRect, maskRect, colorFilter;
    float  vpW, vpH, alpha;
    uint   blendMode, maskMode, dstSlot, srcSlot, maskSlot;
    float  scratchW, scratchH, effectPad, pad0;
};

struct ClearUniforms {
    float4 rectDIP, color;
    float  vpW, vpH, pad0, pad1;
};

struct BlurParams {
    int2  roiOriginPx, srcSizePx, dstSizePx;
    float radiusPx;
    uint  pad0;
};

cbuffer RootCB : register(b0, space0) {
    float4 g_cb[8];
};

cbuffer RootIdx : register(b1, space0) {
    uint4 g_idx[2];
};

SamplerState kLinSampler  : register(s0, space0);
SamplerState kNearSampler : register(s1, space0);

FrameUniforms get_frame_uni() {
    FrameUniforms u;
    u.itemCount      = asuint(g_cb[0].x);
    u.spanCount      = asuint(g_cb[0].y);
    u.vpW            = g_cb[0].z;
    u.vpH            = g_cb[0].w;
    u.scale          = g_cb[1].x;
    u.dirtyRectCount = asuint(g_cb[1].y);
    u.patchCount     = asuint(g_cb[1].z);
    u.chunkCount     = asuint(g_cb[1].w);
    u.originX        = g_cb[2].x;
    u.originY        = g_cb[2].y;
    u.targetW        = g_cb[2].z;
    u.targetH        = g_cb[2].w;
    u.dstOffX        = g_cb[3].x;
    u.dstOffY        = g_cb[3].y;
    u.backdropCount  = asuint(g_cb[3].z);
    u.pad1           = asuint(g_cb[3].w);
    return u;
}

GroupOpUniforms get_group_uni() {
    GroupOpUniforms g;
    g.rect        = g_cb[0];
    g.atlasRect   = g_cb[1];
    g.maskRect    = g_cb[2];
    g.colorFilter = g_cb[3];
    g.vpW         = g_cb[4].x;
    g.vpH         = g_cb[4].y;
    g.alpha       = g_cb[4].z;
    g.blendMode   = asuint(g_cb[4].w);
    g.maskMode    = asuint(g_cb[5].x);
    g.dstSlot     = asuint(g_cb[5].y);
    g.srcSlot     = asuint(g_cb[5].z);
    g.maskSlot    = asuint(g_cb[5].w);
    g.scratchW    = g_cb[6].x;
    g.scratchH    = g_cb[6].y;
    g.effectPad   = g_cb[6].z;
    g.pad0        = g_cb[6].w;
    return g;
}

ClearUniforms get_clear_uni() {
    ClearUniforms c;
    c.rectDIP = g_cb[0];
    c.color   = g_cb[1];
    c.vpW     = g_cb[2].x;
    c.vpH     = g_cb[2].y;
    c.pad0    = g_cb[2].z;
    c.pad1    = g_cb[2].w;
    return c;
}

BlurParams get_blur_uni() {
    BlurParams bp;
    bp.roiOriginPx = asint(g_cb[0].xy);
    bp.srcSizePx   = asint(g_cb[0].zw);
    bp.dstSizePx   = asint(g_cb[1].xy);
    bp.radiusPx    = g_cb[1].z;
    bp.pad0        = asuint(g_cb[1].w);
    return bp;
}

float3 xform_fwd(TransformGPU xf, float2 p) {
    return float3(xf.H[0].x * p.x + xf.H[0].y * p.y + xf.H[0].w,
                  xf.H[1].x * p.x + xf.H[1].y * p.y + xf.H[1].w,
                  xf.H[2].x * p.x + xf.H[2].y * p.y + xf.H[2].w);
}

float2 xform_inv(TransformGPU xf, float2 sp) {
    if (xf.isAxisAligned != 0u) {
        return float2(xf.InvH[0].x * sp.x + xf.InvH[0].w, xf.InvH[1].y * sp.y + xf.InvH[1].w);
    }
    float wx = xf.InvH[0].x * sp.x + xf.InvH[0].y * sp.y + xf.InvH[0].w;
    float wy = xf.InvH[1].x * sp.x + xf.InvH[1].y * sp.y + xf.InvH[1].w;
    float ww = xf.InvH[2].x * sp.x + xf.InvH[2].y * sp.y + xf.InvH[2].w;
    return (xf.isPersp != 0u) ? (float2(wx, wy) / max(ww, 1e-5)) : float2(wx, wy);
}

float4 unpack_radii4(float extra0, uint flags) {
    if ((flags & FLAG_RADII4_PACKED) == 0u) {
        float r = max(extra0, 0.0);
        return float4(r, r, r, r);
    }
    uint rp = asuint(extra0);
    return float4(float(rp & 0xFFu), float((rp >> 8u) & 0xFFu), float((rp >> 16u) & 0xFFu), float((rp >> 24u) & 0xFFu));
}

float sd_rounded_box(float2 p, float2 b, float r) {
    float rr = min(max(r, 0.0), min(b.x, b.y));
    float2 q = abs(p) - b + rr;
    return length(max(q, 0.0)) + min(max(q.x, q.y), 0.0) - rr;
}

float sd_rounded_box4_ext(float2 p, float2 b, float4 r, bool isSquircle, bool isBevel) {
    float2 rx = (p.x > 0.0) ? r.yz : r.xw;
    float rad = clamp((p.y > 0.0) ? rx.y : rx.x, 0.0, min(b.x, b.y));
    float2 q = abs(p) - b + rad;
    if (rad <= 0.001) return length(max(q, 0.0)) + min(max(q.x, q.y), 0.0);
    float2 m = max(q, 0.0);
    if (isBevel) {
        if (q.x > 0.0 && q.y > 0.0) return (m.x + m.y - rad) * 0.70710678;
        return length(m) + min(max(q.x, q.y), 0.0) - rad;
    }
    if (isSquircle) {
        float2 u = m / rad;
        float u2x = u.x * u.x, u2y = u.y * u.y;
        float s = u2x * u2x + u2y * u2y;
        return ((s > 0.0) ? pow(s, 0.25) : 0.0) * rad + min(max(q.x, q.y), 0.0) - rad;
    }
    return length(m) + min(max(q.x, q.y), 0.0) - rad;
}

float eval_rect_sdf(float2 p, float2 hs, float extra0, uint flags) {
    if ((flags & (FLAG_RADII4_PACKED | FLAG_SQUIRCLE | FLAG_BEVEL)) == 0u) {
        if (extra0 <= 0.0) {
            float2 q = abs(p) - hs;
            return max(q.x, q.y);
        }
        return sd_rounded_box(p, hs, extra0);
    }
    return sd_rounded_box4_ext(p, hs, unpack_radii4(extra0, flags), (flags & FLAG_SQUIRCLE) != 0u, (flags & FLAG_BEVEL) != 0u);
}

float erf_approx(float x) {
    float s = sign(x);
    x = abs(x);
    float t = 1.0 / (1.0 + 0.3275911 * x);
    float y = 1.0 - (((((1.061405429 * t - 1.453152027) * t + 1.421413741) * t - 0.284496736) * t + 0.254829592) * t) * exp(-x * x);
    return s * y;
}

float eval_box_shadow(float2 px, float4 r, float blur, float spread, float rad, float pxPerDIP) {
    float2 b = r.zw * 0.5 + spread;
    float2 p = (px - r.xy) - r.zw * 0.5;
    float rr = clamp(rad + spread * 0.5, 0.0, min(b.x, b.y));
    float d = sd_rounded_box(p, b, rr);
    float blurPx = blur * pxPerDIP;
    if (blurPx <= 0.5) return saturate(0.5 - d * pxPerDIP);
    return 0.5 * (1.0 - erf_approx((d * pxPerDIP) / (blurPx * 0.70710678)));
}

float sd_quad_bezier(float2 pos, float2 A, float2 B, float2 C) {
    float2 a = B - A, b = A - 2.0 * B + C, c = a * 2.0, d = A - pos;
    float kk = 1.0 / max(dot(b, b), 1e-6);
    float kx = kk * dot(a, b), ky = kk * (2.0 * dot(a, a) + dot(d, b)) / 3.0, kz = kk * dot(d, a);
    float p = ky - kx * kx, q = kx * (2.0 * kx * kx - 3.0 * ky) + kz, h = q * q + 4.0 * p * p * p;
    float res;
    if (h >= 0.0) {
        h = sqrt(h);
        float2 x = (float2(h, -h) - q) * 0.5;
        float2 uv = sign(x) * pow(max(abs(x), 1e-12), 1.0 / 3.0);
        float t = saturate(uv.x + uv.y - kx);
        float2 v = d + (c + b * t) * t;
        res = dot(v, v);
    } else {
        float z = sqrt(-p), v = acos(clamp(q / (p * z * 2.0), -1.0, 1.0)) / 3.0;
        float m = cos(v), n = sin(v) * 1.732050808;
        float3 t = saturate(float3(m + m, -n - m, n - m) * z - kx);
        float2 d1 = d + (c + b * t.x) * t.x, d2 = d + (c + b * t.y) * t.y;
        res = min(dot(d1, d1), dot(d2, d2));
    }
    return sqrt(res);
}

bool solve_quad_roots(float y0, float y1, float y2, uint mask, out float t1, out float t2) {
    t1 = 0.0; t2 = 0.0;
    float disc2 = y1 * y1 - y0 * y2;
    if (mask == 3u && disc2 <= 0.0) return false;
    float a = y0 - 2.0 * y1 + y2, b = y0 - y1, c = y0, disc = sqrt(max(disc2, 0.0));
    if (b >= 0.0) {
        float denom = b + disc;
        t1 = (denom > 1e-20) ? saturate(c / denom) : 0.0;
        t2 = (abs(a) > 1e-20) ? saturate(denom / a) : t1;
    } else {
        float denom = b - disc;
        t2 = (denom < -1e-20) ? saturate(c / denom) : 0.0;
        t1 = (abs(a) > 1e-20) ? saturate(denom / a) : t2;
    }
    return true;
}

float eval_curve_fill_banded(float2 q, float px_per_unit, bool even_odd, CurveShapeGPU shape,
                             StructuredBuffer<CurveSegGPU> segs, StructuredBuffer<CurveBandGPU> bands,
                             StructuredBuffer<uint> indices) {
    uint h_count = shape.counts & 0xffu, v_count = (shape.counts >> 8u) & 0xffu;
    float4 bbox = shape.bbox;
    float eb = SLUG_EARLY_BREAK_PAD / max(px_per_unit, 1e-4);
    float w_h = 0.0, min_dh = 1e6, w_v = 0.0, min_dv = 1e6;

    if (h_count > 0u && q.y >= bbox.y - SLUG_BAND_BBOX_EPS && q.y <= bbox.w + SLUG_BAND_BBOX_EPS) {
        int hb = clamp(int(floor((q.y - bbox.y) / max(bbox.w - bbox.y, 1e-6) * float(h_count))), 0, int(h_count) - 1);
        CurveBandGPU band = bands[shape.hBandStart + uint(hb)];
        for (uint i = 0u; i < band.count; i++) {
            CurveSegGPU s = segs[indices[band.start + i]];
            float2 p0 = s.p0 - q, p1 = s.p1 - q, p2 = s.p2 - q;
            if (max(p0.x, max(p1.x, p2.x)) < -eb) break;
            uint code = ((p0.y > 0.0) ? 1u : 0u) | ((p1.y > 0.0) ? 2u : 0u) | ((p2.y > 0.0) ? 4u : 0u);
            uint mask = (0x2E74u >> (code * 2u)) & 3u;
            if (mask == 0u) continue;
            if (min(p0.x, min(p1.x, p2.x)) >= eb) {
                if (mask == 1u) w_h -= 1.0; else if (mask == 2u) w_h += 1.0;
                continue;
            }
            float t1, t2;
            if (!solve_quad_roots(p0.y, p1.y, p2.y, mask, t1, t2)) continue;
            if ((mask & 1u) != 0u) {
                float x1 = (p0.x - 2.0 * p1.x + p2.x) * t1 * t1 - 2.0 * (p0.x - p1.x) * t1 + p0.x;
                w_h -= saturate(0.5 + x1 * px_per_unit);
                min_dh = min(min_dh, abs(x1) * px_per_unit);
            }
            if ((mask & 2u) != 0u) {
                float x2 = (p0.x - 2.0 * p1.x + p2.x) * t2 * t2 - 2.0 * (p0.x - p1.x) * t2 + p0.x;
                w_h += saturate(0.5 + x2 * px_per_unit);
                min_dh = min(min_dh, abs(x2) * px_per_unit);
            }
        }
    }

    if (v_count > 0u && q.x >= bbox.x - SLUG_BAND_BBOX_EPS && q.x <= bbox.z + SLUG_BAND_BBOX_EPS) {
        int vb = clamp(int(floor((q.x - bbox.x) / max(bbox.z - bbox.x, 1e-6) * float(v_count))), 0, int(v_count) - 1);
        CurveBandGPU band = bands[shape.vBandStart + uint(vb)];
        for (uint i = 0u; i < band.count; i++) {
            CurveSegGPU s = segs[indices[band.start + i]];
            float2 p0 = s.p0 - q, p1 = s.p1 - q, p2 = s.p2 - q;
            if (max(p0.y, max(p1.y, p2.y)) < -eb) break;
            uint code = ((p0.x > 0.0) ? 1u : 0u) | ((p1.x > 0.0) ? 2u : 0u) | ((p2.x > 0.0) ? 4u : 0u);
            uint mask = (0x2E74u >> (code * 2u)) & 3u;
            if (mask == 0u) continue;
            if (min(p0.y, min(p1.y, p2.y)) >= eb) {
                if (mask == 1u) w_v -= 1.0; else if (mask == 2u) w_v += 1.0;
                continue;
            }
            float t1, t2;
            if (!solve_quad_roots(p0.x, p1.x, p2.x, mask, t1, t2)) continue;
            if ((mask & 1u) != 0u) {
                float y1 = (p0.y - 2.0 * p1.y + p2.y) * t1 * t1 - 2.0 * (p0.y - p1.y) * t1 + p0.y;
                w_v -= saturate(0.5 + y1 * px_per_unit);
                min_dv = min(min_dv, abs(y1) * px_per_unit);
            }
            if ((mask & 2u) != 0u) {
                float y2 = (p0.y - 2.0 * p1.y + p2.y) * t2 * t2 - 2.0 * (p0.y - p1.y) * t2 + p0.y;
                w_v += saturate(0.5 + y2 * px_per_unit);
                min_dv = min(min_dv, abs(y2) * px_per_unit);
            }
        }
    }

    float cov_h = even_odd ? (1.0 - abs(fmod(abs(w_h), 2.0) - 1.0)) : saturate(abs(w_h));
    float cov_v = even_odd ? (1.0 - abs(fmod(abs(w_v), 2.0) - 1.0)) : saturate(abs(w_v));
    float wh = saturate(1.0 - max(min_dh - 0.5, 0.0)) + 1e-4;
    float wv = saturate(1.0 - max(min_dv - 0.5, 0.0)) + 1e-4;
    return (cov_h * wh + cov_v * wv) / (wh + wv);
}

float eval_clip_chain(float2 screenDIP, int clipIdx, float scale,
                      StructuredBuffer<ClipNode> clips, StructuredBuffer<TransformGPU> xforms) {
    float cov = 1.0;
    int idx = clipIdx;
    for (int depth = 0; depth < 8 && idx >= 0; depth++) {
        ClipNode cn = clips[idx];
        TransformGPU xf = xforms[cn.xfIdx];
        float2 lp = xform_inv(xf, screenDIP);
        float pxPerDIP = scale / max(xf.invScaleMax, 1e-4);
        float2 hs = cn.rect.zw * 0.5, p = (lp - cn.rect.xy) - hs;
        float d = ((cn.flags & (CLIP_FLAG_SQUIRCLE | CLIP_FLAG_BEVEL)) == 0u && (cn.flags & CLIP_FLAG_UNIFORM) != 0u)
            ? sd_rounded_box(p, hs, cn.radii.x)
            : sd_rounded_box4_ext(p, hs, cn.radii, (cn.flags & CLIP_FLAG_SQUIRCLE) != 0u, (cn.flags & CLIP_FLAG_BEVEL) != 0u);
        cov *= saturate(0.5 - d * pxPerDIP);
        if (cov <= 0.001) return 0.0;
        idx = cn.parentIdx;
    }
    return cov;
}

float3 oklab_to_linear_srgb(float L, float a, float b) {
    float l_ = L + 0.3963377774 * a + 0.2158037573 * b;
    float m_ = L - 0.1055613458 * a - 0.0638541728 * b;
    float s_ = L - 0.0894841775 * a - 1.2914855480 * b;
    float l3 = l_ * l_ * l_, m3 = m_ * m_ * m_, s3 = s_ * s_ * s_;
    return saturate(float3(
        +4.0767416621 * l3 - 3.3077115913 * m3 + 0.2309699292 * s3,
        -1.2684380046 * l3 + 2.6097574011 * m3 - 0.3413193965 * s3,
        -0.0041960863 * l3 - 0.7034186147 * m3 + 1.7076147010 * s3));
}

float linear_to_srgb(float c) {
    c = saturate(c);
    return (c <= 0.0031308) ? (c * 12.92) : (1.055 * pow(c, 1.0 / 2.4) - 0.055);
}

float3 linear_to_srgb3(float3 c) {
    return float3(linear_to_srgb(c.x), linear_to_srgb(c.y), linear_to_srgb(c.z));
}

float4 sample_grad_stops(float t, uint stopStart, uint stopCount, bool isOklab,
                         StructuredBuffer<GradientStopGPU> stops) {
    float x = saturate(t);
    GradientStopGPU prev = stops[stopStart];
    float4 c = prev.color;
    if (x > prev.offset && stopCount > 1u) {
        c = stops[stopStart + stopCount - 1u].color;
        for (uint i = 1u; i < min(stopCount, 16u); i++) {
            GradientStopGPU cur = stops[stopStart + i];
            if (x <= cur.offset) {
                c = lerp(prev.color, cur.color, (x - prev.offset) / max(cur.offset - prev.offset, 1e-5));
                break;
            }
            prev = cur;
        }
    }
    if (!isOklab) return c;
    return float4(linear_to_srgb3(oklab_to_linear_srgb(c.x, c.y, c.z)) * c.w, c.w);
}

float4 eval_brush_gpu(BrushGPU b, float2 px, StructuredBuffer<GradientStopGPU> stops) {
    float rawT = 0.0;
    if (b.kind == 1u || b.kind == 4u) {
        float2 d = b.p1 - b.p0;
        rawT = dot(px - b.p0, d) / max(dot(d, d), 1e-8);
    } else if (b.kind == 2u) {
        float dist = length(px - b.p0), span = b.p1.y - b.p1.x;
        rawT = (abs(span) > 1e-6) ? ((dist - b.p1.x) / span) : ((dist >= b.p1.y) ? 1.0 : 0.0);
    } else if (b.kind == 3u) {
        float2 d = px - b.p0;
        float a = ((abs(d.x) >= 1e-6 || abs(d.y) >= 1e-6) ? atan2(d.y, d.x) : 0.0) - b.p1.x;
        float twoPi = 2.0 * PI_F;
        a = a - twoPi * floor(a / twoPi);
        rawT = a / ((b.p1.y <= 1e-6) ? twoPi : b.p1.y);
    } else {
        return b.color0;
    }
    float u = rawT;
    if (b.kind != 4u) {
        float s0 = b.stops.x, s1 = (b.stops.x == 0.0 && b.stops.y == 0.0) ? 1.0 : b.stops.y, sp = s1 - s0;
        u = (abs(sp) > 1e-6) ? ((rawT - s0) / sp) : ((rawT >= s1) ? 1.0 : 0.0);
    }
    uint sp = b.flags & 3u;
    float t = (sp == 1u) ? (u - floor(u)) : ((sp == 2u) ? (1.0 - abs(u - 2.0 * floor(u * 0.5) - 1.0)) : saturate(u));
    if ((b.flags & (1u << 4)) != 0u) {
        uint off = (b.flags >> 8u) & 0xFFFFu, cnt = (b.flags >> 24u) & 0xFFu;
        if (cnt > 0u) return sample_grad_stops(t, off, cnt, (b.flags & (1u << 2)) != 0u, stops);
    }
    if (b.kind == 4u) {
        float duty = (b.stops.x > 0.0 && b.stops.x < 1.0) ? b.stops.x : 0.5;
        return (t < duty) ? b.color0 : b.color1;
    }
    return lerp(b.color0, b.color1, t);
}

float4 sample_tex_item(TexMeta meta, float2 uv, bool nearest, StructuredBuffer<uint> texTable) {
    uint tSlot = texTable[16u + min(meta.texIdx, 47u)];
    Texture2D<float4> t0 = ResourceDescriptorHeap[NonUniformResourceIndex(tSlot)];
    if ((meta.flags & TEX_FLAG_NV12) == 0u) {
        float4 c = nearest ? t0.Sample(kNearSampler, uv) : t0.Sample(kLinSampler, uv);
        return ((meta.flags & TEX_FLAG_A8) != 0u) ? float4(c.r, c.r, c.r, c.r) : c;
    }
    uint uvSlot = texTable[16u + min(meta.uvTexIdx, 47u)];
    Texture2D<float4> tUV = ResourceDescriptorHeap[NonUniformResourceIndex(uvSlot)];
    float yVal = nearest ? t0.Sample(kNearSampler, uv).r : t0.Sample(kLinSampler, uv).r;
    float2 uvSamp = nearest ? tUV.Sample(kNearSampler, uv).rg : tUV.Sample(kLinSampler, uv).rg;
    float y, cb, cr;
    if ((meta.flags & TEX_FLAG_FULL_RANGE) != 0u) {
        y = yVal; cb = uvSamp.x - 0.5; cr = uvSamp.y - 0.5;
    } else {
        y = saturate((yVal - 16.0 / 255.0) * (255.0 / 219.0));
        cb = (uvSamp.x - 128.0 / 255.0) * (255.0 / 224.0);
        cr = (uvSamp.y - 128.0 / 255.0) * (255.0 / 224.0);
    }
    float3 rgb;
    if ((meta.flags & TEX_FLAG_BT601) != 0u) {
        rgb = float3(y + 1.402 * cr, y - 0.34413629 * cb - 0.71413629 * cr, y + 1.772 * cb);
    } else if ((meta.flags & TEX_FLAG_BT2020) != 0u) {
        rgb = float3(y + 1.4746 * cr, y - 0.16455313 * cb - 0.57135313 * cr, y + 1.8814 * cb);
    } else {
        rgb = float3(y + 1.5748 * cr, y - 0.18732427 * cb - 0.46812427 * cr, y + 1.8556 * cb);
    }
    return float4(saturate(rgb), 1.0);
}

// ---- Compute Kernels: ScatterPatch, Cull, ROI Blur ----

[numthreads(64, 1, 1)]
void cs_scatter_patch(uint3 tid : SV_DispatchThreadID) {
    FrameUniforms uni = get_frame_uni();
    if (tid.x >= uni.patchCount) return;
    uint hb = g_idx[0].y;
    StructuredBuffer<PatchRec> patches = ResourceDescriptorHeap[hb + HEAP_PATCHES];
    RWStructuredBuffer<Item> items = ResourceDescriptorHeap[hb + HEAP_ITEMS_UAV];
    RWStructuredBuffer<CullBounds> bounds = ResourceDescriptorHeap[hb + HEAP_BOUNDS_UAV];
    PatchRec p = patches[tid.x];
    if ((p.flags & PATCH_CLEAR) != 0u) {
        Item zi = (Item)0;
        zi.clipIdx = -1;
        items[p.slot] = zi;
        CullBounds zb = (CullBounds)0;
        bounds[p.slot] = zb;
        return;
    }
    if ((p.flags & PATCH_ITEM) != 0u) items[p.slot] = p.item;
    if ((p.flags & PATCH_BOUNDS) != 0u) {
        CullBounds cb;
        cb.lx0 = p.bounds.x; cb.ly0 = p.bounds.y; cb.lx1 = p.bounds.z; cb.ly1 = p.bounds.w;
        cb.xfFlags = p.item.xfFlags; cb.glyphCount = p.glyphCount; cb.spanId = p.spanId; cb.psoBucket = 0u;
        bounds[p.slot] = cb;
    }
}

bool cull_project_hit(CullBounds b, Item it, StructuredBuffer<TransformGPU> xforms,
                      StructuredBuffer<ClipNode> clips, StructuredBuffer<float4> dirtyRects, FrameUniforms uni) {
    if (b.lx1 <= b.lx0 || b.ly1 <= b.ly0) return false;
    TransformGPU xf = xforms[b.xfFlags & 0xFFFFu];
    if (xf.frontFacing == 0u) return false;
    float sx0, sy0, sx1, sy1;
    if (xf.isAxisAligned != 0u && xf.isPersp == 0u) {
        float px0 = xf.H[0].x * b.lx0 + xf.H[0].w, py0 = xf.H[1].y * b.ly0 + xf.H[1].w;
        float px1 = xf.H[0].x * b.lx1 + xf.H[0].w, py1 = xf.H[1].y * b.ly1 + xf.H[1].w;
        sx0 = min(px0, px1); sx1 = max(px0, px1);
        sy0 = min(py0, py1); sy1 = max(py0, py1);
        if (it.clipIdx >= 0 && (clips[it.clipIdx].flags & CLIP_FLAG_AXIS_RECT) != 0u) {
            float4 cr = clips[it.clipIdx].rect;
            sx0 = max(sx0, cr.x); sy0 = max(sy0, cr.y);
            sx1 = min(sx1, cr.x + cr.z); sy1 = min(sy1, cr.y + cr.w);
            if (sx1 <= sx0 || sy1 <= sy0) return false;
        }
    } else {
        float2 cs[4] = {float2(b.lx0, b.ly0), float2(b.lx1, b.ly0), float2(b.lx1, b.ly1), float2(b.lx0, b.ly1)};
        sx0 = 1e9; sy0 = 1e9; sx1 = -1e9; sy1 = -1e9;
        uint valid = 0u;
        for (uint k = 0u; k < 4u; k++) {
            float3 w = xform_fwd(xf, cs[k]);
            if (w.z >= 1e-3) valid++;
            float2 p = w.xy / max(w.z, 1e-3);
            sx0 = min(sx0, p.x); sy0 = min(sy0, p.y); sx1 = max(sx1, p.x); sy1 = max(sy1, p.y);
        }
        if (valid == 0u) return false;
    }
    if (sx1 <= 0.0 || sx0 >= uni.vpW || sy1 <= 0.0 || sy0 >= uni.vpH) return false;
    if (uni.dirtyRectCount == 0u) return true;
    for (uint d = 0u; d < uni.dirtyRectCount; d++) {
        float4 dr = dirtyRects[d];
        if (sx1 > dr.x && sx0 < dr.x + dr.z && sy1 > dr.y && sy0 < dr.y + dr.w) return true;
    }
    return false;
}

bool is_earlyz_opaque(Item it, uint xfFlags, StructuredBuffer<ClipNode> clips, StructuredBuffer<TransformGPU> xforms) {
    if ((it.kind & 0xFFu) != KIND_RECT || ((xfFlags >> 16u) & FLAG_OPAQUE_RECT) == 0u || it.param.x != 0.0) return false;
    if (it.clipIdx < 0) return true;
    TransformGPU xf = xforms[xfFlags & 0xFFFFu];
    return xf.isAxisAligned != 0u && xf.isPersp == 0u && (clips[it.clipIdx].flags & CLIP_FLAG_AXIS_RECT) != 0u;
}

groupshared uint gs_all[16];
groupshared uint gs_opq[16];

[numthreads(64, 1, 1)]
void cs_cull(uint3 tgid3 : SV_GroupID, uint3 lid3 : SV_GroupThreadID) {
    uint tgid = tgid3.x, lid = lid3.x;
    FrameUniforms uni = get_frame_uni();
    if (tgid >= uni.chunkCount) return;
    uint hb = g_idx[0].y;
    StructuredBuffer<CullBounds>   bounds     = ResourceDescriptorHeap[hb + HEAP_BOUNDS];
    StructuredBuffer<TransformGPU> xforms     = ResourceDescriptorHeap[hb + HEAP_XFORMS];
    StructuredBuffer<ClipNode>     clips      = ResourceDescriptorHeap[hb + HEAP_CLIPS];
    StructuredBuffer<float4>       dirtyRects = ResourceDescriptorHeap[hb + HEAP_DIRTY_RECTS];
    StructuredBuffer<Item>         items      = ResourceDescriptorHeap[hb + HEAP_ITEMS];
    StructuredBuffer<SpanChunkGPU> chunks     = ResourceDescriptorHeap[hb + HEAP_CHUNKS];
    RWStructuredBuffer<uint>       counts     = ResourceDescriptorHeap[hb + HEAP_CULL_COUNTS];

    SpanChunkGPU ck = chunks[tgid];
    uint gAll = 0u, gOpq = 0u;
    if (lid < ck.itemCount) {
        uint i = ck.firstItem + lid;
        CullBounds b = bounds[i];
        Item it = items[i];
        if (cull_project_hit(b, it, xforms, clips, dirtyRects, uni)) {
            gAll = max(b.glyphCount, 1u);
            if (is_earlyz_opaque(it, b.xfFlags, clips, xforms)) gOpq = 1u;
        }
    }
    uint sAll = WaveActiveSum(gAll), sOpq = WaveActiveSum(gOpq);
    uint laneCount = WaveGetLaneCount();
    uint waveIdx = lid / laneCount;
    if (WaveIsFirstLane()) {
        gs_all[waveIdx] = sAll;
        gs_opq[waveIdx] = sOpq;
    }
    GroupMemoryBarrierWithGroupSync();
    if (lid == 0u) {
        uint numWaves = (64u + laneCount - 1u) / laneCount;
        uint tAll = 0u, tOpq = 0u;
        for (uint w = 0u; w < numWaves; w++) {
            tAll += gs_all[w];
            tOpq += gs_opq[w];
        }
        counts[tgid * 2u] = tAll;
        counts[tgid * 2u + 1u] = tOpq;
    }
}

[numthreads(1, 1, 1)]
void cs_cull_spans(uint3 tid : SV_DispatchThreadID) {
    if (tid.x != 0u) return;
    FrameUniforms uni = get_frame_uni();
    uint hb = g_idx[0].y;
    StructuredBuffer<uint>            counts  = ResourceDescriptorHeap[hb + HEAP_CULL_COUNTS];
    RWStructuredBuffer<uint>          offsets = ResourceDescriptorHeap[hb + HEAP_CULL_OFFSETS];
    RWStructuredBuffer<IndirectCmdArgs> indArgs = ResourceDescriptorHeap[hb + HEAP_IND_ARGS_UAV];
    StructuredBuffer<SpanDescGPU>     spans   = ResourceDescriptorHeap[hb + HEAP_SPANS];

    uint sumAll = 0u, sumOpq = 0u;
    if (uni.spanCount == 0u) {
        for (uint c = 0u; c < uni.chunkCount; c++) {
            offsets[c * 2u] = sumAll; offsets[c * 2u + 1u] = sumOpq;
            sumAll += counts[c * 2u]; sumOpq += counts[c * 2u + 1u];
        }
        IndirectCmdArgs a0 = {0u, 4u, sumAll, 0u, 0u};
        IndirectCmdArgs a1 = {0u, 4u, sumOpq, 0u, 0u};
        indArgs[0] = a0; indArgs[1] = a1;
        return;
    }
    for (uint s = 0u; s < uni.spanCount; s++) {
        SpanDescGPU sp = spans[s];
        uint spAllStart = sumAll, spOpqStart = sumOpq;
        uint cEnd = min(sp.chunkStart + sp.chunkCount, uni.chunkCount);
        for (uint c = sp.chunkStart; c < cEnd; c++) {
            offsets[c * 2u] = sumAll; offsets[c * 2u + 1u] = sumOpq;
            sumAll += counts[c * 2u]; sumOpq += counts[c * 2u + 1u];
        }
        IndirectCmdArgs allCmd = {spAllStart, 4u, sumAll - spAllStart, 0u, 0u};
        IndirectCmdArgs opqCmd = {spOpqStart, 4u, sumOpq - spOpqStart, 0u, 0u};
        indArgs[s * 2u + 0u] = allCmd;
        indArgs[s * 2u + 1u] = opqCmd;
    }
}

[numthreads(64, 1, 1)]
void cs_cull_scatter(uint3 tgid3 : SV_GroupID, uint3 lid3 : SV_GroupThreadID) {
    uint tgid = tgid3.x, lid = lid3.x;
    FrameUniforms uni = get_frame_uni();
    if (tgid >= uni.chunkCount) return;
    uint hb = g_idx[0].y;
    StructuredBuffer<CullBounds>   bounds     = ResourceDescriptorHeap[hb + HEAP_BOUNDS];
    StructuredBuffer<TransformGPU> xforms     = ResourceDescriptorHeap[hb + HEAP_XFORMS];
    StructuredBuffer<ClipNode>     clips      = ResourceDescriptorHeap[hb + HEAP_CLIPS];
    StructuredBuffer<float4>       dirtyRects = ResourceDescriptorHeap[hb + HEAP_DIRTY_RECTS];
    StructuredBuffer<uint>         offsets    = ResourceDescriptorHeap[hb + HEAP_CULL_OFFSETS];
    RWStructuredBuffer<uint>       visAllIds  = ResourceDescriptorHeap[hb + HEAP_VIS_ALL_UAV];
    RWStructuredBuffer<uint>       visOpqIds  = ResourceDescriptorHeap[hb + HEAP_VIS_OPQ_UAV];
    StructuredBuffer<Item>         items      = ResourceDescriptorHeap[hb + HEAP_ITEMS];
    StructuredBuffer<SpanChunkGPU> chunks     = ResourceDescriptorHeap[hb + HEAP_CHUNKS];

    SpanChunkGPU ck = chunks[tgid];
    uint gAll = 0u, gOpq = 0u, idx = ck.firstItem + lid;
    if (lid < ck.itemCount) {
        CullBounds b = bounds[idx];
        Item it = items[idx];
        if (cull_project_hit(b, it, xforms, clips, dirtyRects, uni)) {
            gAll = max(b.glyphCount, 1u);
            if (is_earlyz_opaque(it, b.xfFlags, clips, xforms)) gOpq = 1u;
        }
    }
    uint pAll = WavePrefixSum(gAll), pOpq = WavePrefixSum(gOpq);
    uint sAll = WaveActiveSum(gAll), sOpq = WaveActiveSum(gOpq);
    uint laneCount = WaveGetLaneCount();
    uint waveIdx = lid / laneCount;
    if (WaveIsFirstLane()) {
        gs_all[waveIdx] = sAll;
        gs_opq[waveIdx] = sOpq;
    }
    GroupMemoryBarrierWithGroupSync();
    if (gAll > 0u) {
        uint wAll = offsets[tgid * 2u] + pAll;
        for (uint w = 0u; w < waveIdx; w++) wAll += gs_all[w];
        for (uint g = 0u; g < gAll; g++) visAllIds[wAll + g] = idx | (g << 20u);
    }
    if (gOpq > 0u) {
        uint wOpq = offsets[tgid * 2u + 1u] + pOpq;
        for (uint w = 0u; w < waveIdx; w++) wOpq += gs_opq[w];
        visOpqIds[wOpq] = idx;
    }
}

groupshared float4 gs_tile[24][24];
groupshared float4 gs_tileH[24][16];

[numthreads(16, 16, 1)]
void cs_roi_blur(uint3 gid3 : SV_DispatchThreadID, uint3 lid3 : SV_GroupThreadID, uint3 tgid3 : SV_GroupID) {
    uint2 gid = gid3.xy, lid = lid3.xy, tgid = tgid3.xy;
    BlurParams bp = get_blur_uni();
    Texture2D<float4> srcTex = ResourceDescriptorHeap[g_idx[0].w];
    RWTexture2D<float4> dstTex = ResourceDescriptorHeap[g_idx[1].x];

    static const int kApron = 4, kTile = 16, kShared = 24;
    float2 scaleXY = float2(bp.srcSizePx) / max(float2(bp.dstSizePx), float2(1.0, 1.0));
    float sigma = max(bp.radiusPx * 0.5 / max(scaleXY.x, 1.0), 0.5);
    float weights[9], wsum = 0.0;
    for (int k = -4; k <= 4; k++) {
        float w = exp(-0.5 * float(k * k) / max(sigma * sigma, 0.25));
        weights[k + 4] = w;
        wsum += w;
    }
    for (int k = 0; k < 9; k++) weights[k] /= wsum;

    uint sw, sh;
    srcTex.GetDimensions(sw, sh);
    float2 srcSz = max(float2(sw, sh), float2(1.0, 1.0));
    float2 minUV = (float2(bp.roiOriginPx) + 0.5) / srcSz;
    float2 maxUV = (float2(bp.roiOriginPx + bp.srcSizePx) - 0.5) / srcSz;
    int2 base = int2(tgid * uint(kTile)) - int2(kApron, kApron);
    uint flat = lid.y * uint(kTile) + lid.x;
    for (uint idx = flat; idx < uint(kShared * kShared); idx += uint(kTile * kTile)) {
        int sy = int(idx / uint(kShared)), sx = int(idx % uint(kShared));
        float2 uv = (float2(bp.roiOriginPx) + (float2(base + int2(sx, sy)) + 0.5) * scaleXY) / srcSz;
        gs_tile[sy][sx] = srcTex.SampleLevel(kLinSampler, clamp(uv, minUV, maxUV), 0.0);
    }
    GroupMemoryBarrierWithGroupSync();
    for (uint row = lid.y; row < uint(kShared); row += uint(kTile)) {
        float4 acc = float4(0.0, 0.0, 0.0, 0.0);
        int cx = int(lid.x) + kApron;
        for (int k = -4; k <= 4; k++) acc += gs_tile[row][cx + k] * weights[k + 4];
        gs_tileH[row][lid.x] = acc;
    }
    GroupMemoryBarrierWithGroupSync();
    if (int(gid.x) < bp.dstSizePx.x && int(gid.y) < bp.dstSizePx.y) {
        float4 acc = float4(0.0, 0.0, 0.0, 0.0);
        int cy = int(lid.y) + kApron;
        for (int k = -4; k <= 4; k++) acc += gs_tileH[cy + k][lid.x] * weights[k + 4];
        dstTex[gid] = acc;
    }
}

// ---- Vertex & Fragment Shaders: EarlyZ, Unified, Custom, Clear, Layer ----

struct VSOut {
    float4 pos   : SV_Position;
    nointerpolation uint rawId : TEXCOORD0;
};

struct OpaqueVSOut {
    float4 pos   : SV_Position;
    nointerpolation float4 color : COLOR0;
};

struct LayerVSOut {
    float4 pos     : SV_Position;
    float2 atlasPx : TEXCOORD0;
    float2 maskPx  : TEXCOORD1;
    float2 dstPx   : TEXCOORD2;
};

struct CustomOut {
    float4 position : SV_Position;
    float2 uv       : TEXCOORD0;
    float2 local_px : TEXCOORD1;
    nointerpolation float2 size_px  : TEXCOORD2;
    nointerpolation float4 color    : COLOR0;
    nointerpolation float4 u0       : TEXCOORD3;
    nointerpolation float4 u1       : TEXCOORD4;
    nointerpolation float4 u2       : TEXCOORD5;
    nointerpolation float4 radii_px : TEXCOORD6;
    nointerpolation uint   pflags   : TEXCOORD7;
};

float2 dip_to_ndc_xy(float2 homXY, float ww, FrameUniforms uni) {
    float2 tgt = homXY + (float2(uni.dstOffX, uni.dstOffY) - float2(uni.originX, uni.originY)) * ww;
    return float2((tgt.x / max(uni.targetW, 1.0)) * 2.0 - ww,
                  ww - (tgt.y / max(uni.targetH, 1.0)) * 2.0);
}

float4 item_bbox(Item it, uint subIdx, StructuredBuffer<GlyphInst> glyphInsts,
                 StructuredBuffer<GlyphMetric> glyphMetrics, StructuredBuffer<CurveShapeGPU> curveShapes, float padLocal) {
    uint kind = it.kind & 0xFFu;
    if (kind == KIND_GLYPH_RUN) {
        GlyphInst gi = glyphInsts[asuint(it.param.x) + subIdx];
        int dxQ4 = (int(gi.dxyQ4 << 16u)) >> 16;
        int dyQ4 = (int(gi.dxyQ4)) >> 16;
        uint metIdx = gi.metFlags & 0xFFFFu;
        GlyphMetric gm = glyphMetrics[metIdx];
        float sc = it.param.z > 0.0 ? it.param.z : 1.0;
        return float4(it.geom.x + float(dxQ4) * 0.0625 * sc - padLocal,
                      it.geom.y + float(dyQ4) * 0.0625 * sc - padLocal,
                      gm.w * sc + 2.0 * padLocal, gm.h * sc + 2.0 * padLocal);
    } else if (kind == KIND_SHADOW) {
        float pad = max(it.param.y, 0.0) + 3.0 * max(it.param.x, 0.5) + 2.0 + padLocal;
        return float4(it.geom.x - pad, it.geom.y - pad, it.geom.z + 2.0 * pad, it.geom.w + 2.0 * pad);
    } else if (kind == KIND_BEZIER) {
        float2 p0 = it.geom.xy, p1 = it.geom.zw, p2 = it.param.xy;
        float p = it.param.z + padLocal;
        float2 mn = min(p0, min(p1, p2)) - p, mx = max(p0, max(p1, p2)) + p;
        return float4(mn.x, mn.y, mx.x - mn.x, mx.y - mn.y);
    } else if (kind == KIND_CURVE) {
        CurveShapeGPU sh = curveShapes[asuint(it.param.x)];
        return float4(sh.bbox.x - padLocal, sh.bbox.y - padLocal,
                      (sh.bbox.z - sh.bbox.x) + 2.0 * padLocal, (sh.bbox.w - sh.bbox.y) + 2.0 * padLocal);
    }
    return float4(it.geom.x - padLocal, it.geom.y - padLocal, it.geom.z + 2.0 * padLocal, it.geom.w + 2.0 * padLocal);
}

OpaqueVSOut vs_earlyz(uint vid : SV_VertexID, uint iid : SV_InstanceID) {
    FrameUniforms uni = get_frame_uni();
    uint hb = g_idx[0].y;
    StructuredBuffer<Item>         items       = ResourceDescriptorHeap[hb + HEAP_ITEMS];
    StructuredBuffer<TransformGPU> xforms      = ResourceDescriptorHeap[hb + HEAP_XFORMS];
    StructuredBuffer<ClipNode>     clips       = ResourceDescriptorHeap[hb + HEAP_CLIPS];
    StructuredBuffer<uint>         drawIndices = ResourceDescriptorHeap[hb + g_idx[0].z];
    StructuredBuffer<ParamEntry>   params      = ResourceDescriptorHeap[hb + HEAP_PARAMS];

    uint itemIdx = drawIndices[g_idx[0].x + iid];
    Item it = items[itemIdx];
    TransformGPU xf = xforms[it.xfFlags & 0xFFFFu];
    uint flags = it.xfFlags >> 16u, paramID = (it.kind >> 8u) & 0xFFFFu;
    float4 r4 = unpack_radii4(it.extra0, flags);
    float inset = ceil(max(max(r4.x, r4.y), max(r4.z, r4.w))) + 1.5 * xf.invScaleMax / max(uni.scale, 1e-4);
    float4 bb = float4(it.geom.x + inset, it.geom.y + inset, max(0.0, it.geom.z - 2.0 * inset), max(0.0, it.geom.w - 2.0 * inset));
    OpaqueVSOut o;
    if (bb.z <= 0.0 || bb.w <= 0.0) {
        o.pos = float4(-2.0, -2.0, 1.0, 1.0);
        o.color = float4(0.0, 0.0, 0.0, 0.0);
        return o;
    }
    float2 c = float2(float(vid & 1u), float(vid >> 1u));
    float3 w;
    if (it.clipIdx >= 0 && xf.isAxisAligned != 0u && xf.isPersp == 0u && (clips[it.clipIdx].flags & CLIP_FLAG_AXIS_RECT) != 0u) {
        float3 p0 = xform_fwd(xf, bb.xy), p1 = xform_fwd(xf, bb.xy + bb.zw);
        float4 cr = clips[it.clipIdx].rect;
        float2 w0 = max(min(p0.xy, p1.xy), cr.xy), w1 = min(max(p0.xy, p1.xy), cr.xy + cr.zw);
        if (w1.x <= w0.x || w1.y <= w0.y) {
            o.pos = float4(-2.0, -2.0, 1.0, 1.0);
            o.color = float4(0.0, 0.0, 0.0, 0.0);
            return o;
        }
        w = float3(lerp(w0, w1, c), p0.z);
    } else {
        w = xform_fwd(xf, bb.xy + c * bb.zw);
    }
    // ADR-007: 0.25-step forward bias: z_A = 1 - (seq + 1.25) / (N + 2)
    float zA = (1.0 - (float(itemIdx) + 1.25) / float(uni.itemCount + 2u)) * w.z;
    float4 baseColF = ((flags & FLAG_PARAM_COLOR) != 0u && paramID != 0u) ? params[paramID].color : it.color0;
    o.pos = float4(dip_to_ndc_xy(w.xy, w.z, uni), zA, w.z);
    o.color = baseColF;
    return o;
}

float4 ps_earlyz(OpaqueVSOut inp) : SV_Target { return inp.color; }

VSOut vs_unified(uint vid : SV_VertexID, uint iid : SV_InstanceID) {
    FrameUniforms uni = get_frame_uni();
    uint hb = g_idx[0].y;
    StructuredBuffer<Item>          items        = ResourceDescriptorHeap[hb + HEAP_ITEMS];
    StructuredBuffer<TransformGPU>  xforms       = ResourceDescriptorHeap[hb + HEAP_XFORMS];
    StructuredBuffer<ClipNode>      clips        = ResourceDescriptorHeap[hb + HEAP_CLIPS];
    StructuredBuffer<GlyphInst>     glyphInsts   = ResourceDescriptorHeap[hb + HEAP_GLYPH_INSTS];
    StructuredBuffer<GlyphMetric>   glyphMetrics = ResourceDescriptorHeap[hb + HEAP_GLYPH_METRICS];
    StructuredBuffer<CurveShapeGPU> curveShapes  = ResourceDescriptorHeap[hb + HEAP_CURVE_SHAPES];
    StructuredBuffer<uint>          drawIndices  = ResourceDescriptorHeap[hb + g_idx[0].z];

    uint raw = drawIndices[g_idx[0].x + iid], itemIdx = raw & 0xFFFFFu;
    Item it = items[itemIdx];
    TransformGPU xf = xforms[it.xfFlags & 0xFFFFu];
    float4 bb = item_bbox(it, raw >> 20u, glyphInsts, glyphMetrics, curveShapes, 1.5 * xf.invScaleMax / max(uni.scale, 1e-4));
    float2 c = float2(float(vid & 1u), float(vid >> 1u));
    VSOut o;
    float3 w;
    if (it.clipIdx >= 0 && xf.isAxisAligned != 0u && xf.isPersp == 0u && (clips[it.clipIdx].flags & CLIP_FLAG_AXIS_RECT) != 0u) {
        float3 p0 = xform_fwd(xf, bb.xy), p1 = xform_fwd(xf, bb.xy + bb.zw);
        float4 cr = clips[it.clipIdx].rect;
        float2 w0 = max(min(p0.xy, p1.xy), cr.xy), w1 = min(max(p0.xy, p1.xy), cr.xy + cr.zw);
        if (w1.x <= w0.x || w1.y <= w0.y) {
            o.pos = float4(-2.0, -2.0, 1.0, 1.0);
            o.rawId = raw;
            return o;
        }
        w = float3(lerp(w0, w1, c), p0.z);
    } else {
        w = xform_fwd(xf, bb.xy + c * bb.zw);
    }
    float zB = (1.0 - (float(itemIdx) + 1.0) / float(uni.itemCount + 2u)) * w.z;
    o.pos = float4(dip_to_ndc_xy(w.xy, w.z, uni), zB, w.z);
    o.rawId = raw;
    return o;
}

float4 ps_unified(VSOut inp) : SV_Target {
    FrameUniforms uni = get_frame_uni();
    uint hb = g_idx[0].y;
    StructuredBuffer<Item>            items        = ResourceDescriptorHeap[hb + HEAP_ITEMS];
    StructuredBuffer<TransformGPU>    xforms       = ResourceDescriptorHeap[hb + HEAP_XFORMS];
    StructuredBuffer<ClipNode>        clips        = ResourceDescriptorHeap[hb + HEAP_CLIPS];
    StructuredBuffer<ParamEntry>      params       = ResourceDescriptorHeap[hb + HEAP_PARAMS];
    StructuredBuffer<GlyphInst>       glyphInsts   = ResourceDescriptorHeap[hb + HEAP_GLYPH_INSTS];
    StructuredBuffer<GlyphMetric>     glyphMetrics = ResourceDescriptorHeap[hb + HEAP_GLYPH_METRICS];
    StructuredBuffer<CurveShapeGPU>   curveShapes  = ResourceDescriptorHeap[hb + HEAP_CURVE_SHAPES];
    StructuredBuffer<CurveSegGPU>     curveSegs    = ResourceDescriptorHeap[hb + HEAP_CURVE_SEGS];
    StructuredBuffer<CurveBandGPU>    curveBands   = ResourceDescriptorHeap[hb + HEAP_CURVE_BANDS];
    StructuredBuffer<uint>            curveIndices = ResourceDescriptorHeap[hb + HEAP_CURVE_INDICES];
    StructuredBuffer<BrushGPU>        brushes      = ResourceDescriptorHeap[hb + HEAP_BRUSHES];
    StructuredBuffer<GradientStopGPU> gradStops    = ResourceDescriptorHeap[hb + HEAP_GRAD_STOPS];
    StructuredBuffer<uint>            texSlotMap   = ResourceDescriptorHeap[hb + HEAP_TEX_SLOT_MAP];
    StructuredBuffer<TexMeta>         texMetas     = ResourceDescriptorHeap[hb + HEAP_TEX_METAS];
    StructuredBuffer<uint>            texTable     = ResourceDescriptorHeap[hb + HEAP_TEX_TABLE];

    uint itemIdx = inp.rawId & 0xFFFFFu, subIdx = inp.rawId >> 20u;
    Item it = items[itemIdx];
    float2 screenDIP = (inp.pos.xy / max(uni.scale, 1e-4) - float2(uni.dstOffX, uni.dstOffY)) + float2(uni.originX, uni.originY);
    TransformGPU xf = xforms[it.xfFlags & 0xFFFFu];
    float clipCov = 1.0;
    if (it.clipIdx >= 0 && ((clips[it.clipIdx].flags & CLIP_FLAG_AXIS_RECT) == 0u || xf.isAxisAligned == 0u || xf.isPersp != 0u)) {
        clipCov = eval_clip_chain(screenDIP, it.clipIdx, uni.scale, clips, xforms);
        if (clipCov <= 0.001) return float4(0.0, 0.0, 0.0, 0.0);
    }
    float2 px = xform_inv(xf, screenDIP);
    float pxPerDIP = uni.scale / max(xf.invScaleMax, 1e-4);
    uint flags = it.xfFlags >> 16u, kind = it.kind & 0xFFu, paramID = (it.kind >> 8u) & 0xFFFFu;
    float4 baseColF = ((flags & FLAG_PARAM_COLOR) != 0u && paramID != 0u) ? params[paramID].color : it.color0;
    float4 col = float4(0.0, 0.0, 0.0, 0.0);

    if (kind == KIND_RECT) {
        float2 hs = it.geom.zw * 0.5, p = (px - it.geom.xy) - hs;
        float d = eval_rect_sdf(p, hs, it.extra0, flags);
        float outerCov = saturate(0.5 - d * pxPerDIP);
        if (it.param.x > 0.0) {
            float innerCov = saturate(0.5 - (d + it.param.x) * pxPerDIP);
            uint aux = (it.kind >> 24u) & 0xFFu;
            float ba = (aux != 0u) ? (float(aux) / 255.0) : ((baseColF.w > 0.0) ? baseColF.w : saturate(max(it.param.y, max(it.param.z, it.param.w))));
            float4 borderC = float4(it.param.yzw, ba);
            if ((flags & FLAG_BORDER_DASHED) != 0u) borderC *= step(0.0, sin((p.x + p.y) * 0.45));
            float4 borderOverBg = borderC + baseColF * (1.0 - borderC.a);
            col = lerp(borderOverBg, baseColF, innerCov) * outerCov;
        } else {
            col = baseColF * outerCov;
        }
    } else if (kind == KIND_GRADIENT) {
        float2 hs = it.geom.zw * 0.5, p = (px - it.geom.xy) - hs;
        float cov = saturate(0.5 - eval_rect_sdf(p, hs, it.extra0, flags) * pxPerDIP);
        float4 gcol;
        if (paramID != 0u && (flags & FLAG_PARAM_COLOR) == 0u) {
            gcol = eval_brush_gpu(brushes[paramID], px, gradStops);
        } else {
            float2 rel = (px - it.geom.xy) / max(it.geom.zw, float2(1.0, 1.0));
            float t = ((flags & FLAG_GRAD_RADIAL) != 0u) ? length((rel - 0.5) * 2.0)
                    : (((flags & FLAG_GRAD_CONIC) != 0u) ? (atan2(rel.y - 0.5, rel.x - 0.5) + PI_F) * (0.5 / PI_F)
                                                          : saturate(rel.x * 0.65 + rel.y * 0.35));
            uint stopStart = asuint(it.color0.x), stopCount = asuint(it.color0.y);
            gcol = ((flags & FLAG_GRAD_MULTISTOP) != 0u && stopCount > 0u)
                ? sample_grad_stops(t, stopStart, stopCount, (flags & FLAG_GRAD_OKLAB) != 0u, gradStops)
                : lerp(it.color0, it.param, saturate(t));
        }
        col = gcol * cov;
    } else if (kind == KIND_SHADOW) {
        float a = eval_box_shadow(px, it.geom, it.param.x, it.param.y, it.param.z, pxPerDIP);
        if ((flags & FLAG_INSET_SHADOW) != 0u) {
            float2 hs = it.geom.zw * 0.5;
            float d = sd_rounded_box((px - it.geom.xy) - hs, hs, it.param.z);
            col = baseColF * (1.0 - a) * saturate(0.5 - d * pxPerDIP);
        } else {
            col = baseColF * a;
        }
    } else if (kind == KIND_GLYPH || kind == KIND_GLYPH_RUN) {
        float2 gPos = it.geom.xy, gSize = it.geom.zw;
        float4 uvRect = it.param;
        uint page = uint(max(it.extra0, 0.0));
        bool isEmoji = (flags & FLAG_COLOR_EMOJI) != 0u;
        if (kind == KIND_GLYPH_RUN) {
            GlyphInst gi = glyphInsts[asuint(it.param.x) + subIdx];
            int dxQ4 = (int(gi.dxyQ4 << 16u)) >> 16;
            int dyQ4 = (int(gi.dxyQ4)) >> 16;
            uint metIdx = gi.metFlags & 0xFFFFu;
            uint giFlags = gi.metFlags >> 16u;
            GlyphMetric gm = glyphMetrics[metIdx];
            float sc = it.param.z > 0.0 ? it.param.z : 1.0;
            gPos = it.geom.xy + float2(float(dxQ4), float(dyQ4)) * 0.0625 * sc;
            gSize = float2(gm.w, gm.h) * sc;
            uvRect = float4(gm.u0, gm.v0, gm.du, gm.dv);
            page = gm.page;
            isEmoji = isEmoji || ((giFlags & FLAG_COLOR_EMOJI) != 0u) || (gm.atlasKind == 2u);
        }
        float2 rel = (px - gPos) / max(gSize, float2(1e-4, 1e-4));
        if (rel.x >= 0.0 && rel.x <= 1.0 && rel.y >= 0.0 && rel.y <= 1.0) {
            float2 uv = uvRect.xy + rel * uvRect.zw;
            uint pIdx = min(page, 7u);
            if (isEmoji) {
                uint cSlot = texTable[8u + pIdx];
                Texture2D<float4> cTex = ResourceDescriptorHeap[NonUniformResourceIndex(cSlot)];
                col = cTex.Sample(kLinSampler, uv) * baseColF.a;
            } else {
                uint mSlot = texTable[pIdx];
                Texture2D<float4> mTex = ResourceDescriptorHeap[NonUniformResourceIndex(mSlot)];
                float mv = max(mTex.Sample(kLinSampler, uv).r, 0.0);
                col = baseColF * ((mv > 0.0) ? pow(mv, 0.84) : 0.0);
            }
        }
    } else if (kind == KIND_IMAGE) {
        float2 hs = it.geom.zw * 0.5, p = (px - it.geom.xy) - hs;
        float cov = saturate(0.5 - eval_rect_sdf(p, hs, it.extra0, flags) * pxPerDIP);
        float2 uv = it.param.xy + saturate((px - it.geom.xy) / max(it.geom.zw, float2(1e-4, 1e-4))) * it.param.zw;
        uint word = texSlotMap[paramID >> 1u];
        uint packedSlot = ((paramID & 1u) != 0u) ? (word >> 16u) : (word & 0xFFFFu);
        uint slot = ((flags & FLAG_EXTERNAL_TEX) != 0u) ? (packedSlot >> 8u) : (packedSlot & 0xFFu);
        if (slot > 0u) col = sample_tex_item(texMetas[min(slot, 63u)], uv, (flags & FLAG_FILTER_NEAREST) != 0u, texTable) * baseColF * cov;
    } else if (kind == KIND_BACKDROP) {
        float2 hs = it.geom.zw * 0.5, p = (px - it.geom.xy) - hs;
        float cov = saturate(0.5 - eval_rect_sdf(p, hs, it.extra0, flags) * pxPerDIP);
        uint slot = (paramID > 0u && paramID < 8u) ? paramID : 0u;
        if (slot == 0u && uni.backdropCount > 0u) {
            float2 ctr = it.geom.xy + hs;
            for (uint bi = 1u; bi <= min(uni.backdropCount, 7u); bi++) {
                float4 r = texMetas[bi].roiRect;
                if (ctr.x >= r.x && ctr.x <= r.x + r.z && ctr.y >= r.y && ctr.y <= r.y + r.w) { slot = bi; break; }
            }
        }
        if (slot > 0u) {
            TexMeta tm = texMetas[slot];
            float2 buv = saturate((screenDIP - tm.roiRect.xy) / max(tm.roiRect.zw, float2(1e-4, 1e-4)));
            uint bSlot = texTable[16u + min(tm.texIdx, 47u)];
            Texture2D<float4> bTex = ResourceDescriptorHeap[NonUniformResourceIndex(bSlot)];
            float4 bg = bTex.Sample(kLinSampler, buv);
            col = (bg * (1.0 - baseColF.a) + baseColF) * cov;
        }
    } else if (kind == KIND_BEZIER) {
        float d = sd_quad_bezier(px, it.geom.xy, it.geom.zw, it.param.xy);
        col = baseColF * saturate(0.5 - (d - it.param.z) * pxPerDIP);
    } else if (kind == KIND_CURVE) {
        CurveShapeGPU sh = curveShapes[asuint(it.param.x)];
        col = baseColF * eval_curve_fill_banded(px, pxPerDIP, (flags & FLAG_CURVE_EVENODD) != 0u, sh, curveSegs, curveBands, curveIndices);
    }
    return col * clipCov;
}

// ---- 21 W3C BlendModes + ColorFilter + MaskLayer + LayerPush/Pop + Clear ----

float lum_f(float3 c) { return 0.3 * c.r + 0.59 * c.g + 0.11 * c.b; }
float sat_f(float3 c) { return max(c.r, max(c.g, c.b)) - min(c.r, min(c.g, c.b)); }

float3 clip_color_f(float3 c) {
    float l = lum_f(c), n = min(c.r, min(c.g, c.b)), x = max(c.r, max(c.g, c.b));
    if (n < 0.0) c = l + ((c - l) * l) / max(l - n, 1e-6);
    if (x > 1.0) c = l + ((c - l) * (1.0 - l)) / max(x - l, 1e-6);
    return c;
}
float3 set_lum_f(float3 c, float l) { return clip_color_f(c + (l - lum_f(c))); }
float3 set_sat_f(float3 c, float s) {
    float mn = min(c.r, min(c.g, c.b)), mx = max(c.r, max(c.g, c.b));
    return (mx > mn) ? (((c - mn) * s) / (mx - mn)) : float3(0.0, 0.0, 0.0);
}

float4 apply_blend_21(float4 src, float4 dst, uint mode) {
    if (mode == 0u)  return src + dst * (1.0 - src.a);
    if (mode == 16u || mode == 20u) return min(float4(1.0, 1.0, 1.0, 1.0), src + dst);
    if (mode == 17u) return src * dst.a;
    if (mode == 18u) return dst * src.a;
    if (mode == 19u) return src * (1.0 - dst.a);

    float sa = src.a, da = dst.a;
    float3 Cs = (sa > 1e-6) ? saturate(src.rgb / sa) : float3(0.0, 0.0, 0.0);
    float3 Cd = (da > 1e-6) ? saturate(dst.rgb / da) : float3(0.0, 0.0, 0.0);
    float3 B = Cs;
    switch (mode) {
        case 1u:  B = Cs * Cd; break;
        case 2u:  B = Cs + Cd - Cs * Cd; break;
        case 3u:  B = (Cd <= 0.5) ? (2.0 * Cs * Cd) : (1.0 - 2.0 * (1.0 - Cs) * (1.0 - Cd)); break;
        case 4u:  B = min(Cs, Cd); break;
        case 5u:  B = max(Cs, Cd); break;
        case 6u:  B = (Cd <= 1e-6) ? float3(0.0, 0.0, 0.0) : ((Cs >= 0.9999) ? float3(1.0, 1.0, 1.0) : min(1.0, Cd / max(1.0 - Cs, 1e-6))); break;
        case 7u:  B = (Cd >= 0.9999) ? float3(1.0, 1.0, 1.0) : ((Cs <= 1e-6) ? float3(0.0, 0.0, 0.0) : (1.0 - min(1.0, (1.0 - Cd) / max(Cs, 1e-6)))); break;
        case 8u:  B = (Cs <= 0.5) ? (2.0 * Cs * Cd) : (1.0 - 2.0 * (1.0 - Cs) * (1.0 - Cd)); break;
        case 9u: {
            float3 d = (Cd <= 0.25) ? (((16.0 * Cd - 12.0) * Cd + 4.0) * Cd) : sqrt(max(Cd, 0.0));
            B = (Cs <= 0.5) ? (Cd - (1.0 - 2.0 * Cs) * Cd * (1.0 - Cd)) : (Cd + (2.0 * Cs - 1.0) * (d - Cd));
            break;
        }
        case 10u: B = abs(Cd - Cs); break;
        case 11u: B = Cd + Cs - 2.0 * Cd * Cs; break;
        case 12u: B = set_lum_f(set_sat_f(Cs, sat_f(Cd)), lum_f(Cd)); break;
        case 13u: B = set_lum_f(set_sat_f(Cd, sat_f(Cs)), lum_f(Cd)); break;
        case 14u: B = set_lum_f(Cs, lum_f(Cd)); break;
        case 15u: B = set_lum_f(Cd, lum_f(Cs)); break;
        default: break;
    }
    float3 outRGB = (1.0 - da) * src.rgb + (1.0 - sa) * dst.rgb + sa * da * B;
    float outA = saturate(sa + da - sa * da);
    return float4(clamp(outRGB, 0.0, outA), outA);
}

float4 apply_color_filter(float4 c, float4 cf) {
    if (cf.w == 0.0 || c.a <= 1e-5) return c;
    float a = c.a;
    float3 rgb = c.rgb / a;
    float lum = dot(rgb, float3(0.2126, 0.7152, 0.0722));
    return float4(saturate(rgb * cf.x + lum * cf.y + cf.z) * a, a);
}

float eval_mask_cov(float4 m, uint maskMode) {
    if (maskMode == MASK_ALPHA)          return m.a;
    if (maskMode == MASK_LUMINANCE)      return saturate(dot(m.rgb, float3(0.2126, 0.7152, 0.0722)));
    if (maskMode == MASK_INVERTED_ALPHA) return 1.0 - m.a;
    return 1.0;
}

LayerVSOut vs_layer(uint vid : SV_VertexID) {
    GroupOpUniforms g = get_group_uni();
    float2 c = float2(float(vid & 1u), float(vid >> 1u));
    float2 px = g.rect.xy + c * g.rect.zw;
    float2 ndc = (px / max(float2(g.vpW, g.vpH), float2(1.0, 1.0))) * float2(2.0, -2.0) + float2(-1.0, 1.0);
    LayerVSOut o;
    o.pos = float4(ndc, 0.0, 1.0);
    o.atlasPx = g.atlasRect.xy + c * g.atlasRect.zw;
    o.maskPx  = g.maskRect.xy + c * g.maskRect.zw;
    o.dstPx   = c * g.atlasRect.zw;
    return o;
}

float4 ps_layer_scratch(LayerVSOut inp) : SV_Target {
    GroupOpUniforms g = get_group_uni();
    Texture2D<float4> srcTex     = ResourceDescriptorHeap[g_idx[0].w];
    Texture2D<float4> maskTex    = ResourceDescriptorHeap[g_idx[1].x];
    Texture2D<float4> dstCopyTex = ResourceDescriptorHeap[g_idx[1].y];

    uint sw, sh;
    srcTex.GetDimensions(sw, sh);
    int2 mx = int2(int(sw) - 1, int(sh) - 1);
    int2 p = clamp(int2(inp.atlasPx), int2(0, 0), mx);
    float4 grp = srcTex.Load(int3(p, 0));
    if (g.effectPad > 0.0 && g.maskMode == 0u) {
        int2 x0 = clamp(p - int2(2, 0), int2(0, 0), mx), x1 = clamp(p + int2(2, 0), int2(0, 0), mx);
        int2 y0 = clamp(p - int2(0, 2), int2(0, 0), mx), y1 = clamp(p + int2(0, 2), int2(0, 0), mx);
        grp = grp * 0.4 + (srcTex.Load(int3(x0, 0)) + srcTex.Load(int3(x1, 0)) + srcTex.Load(int3(y0, 0)) + srcTex.Load(int3(y1, 0))) * 0.15;
    }
    float mc = 1.0;
    if (g.maskMode != 0u) {
        uint mw, mh;
        maskTex.GetDimensions(mw, mh);
        int2 mp = clamp(int2(inp.maskPx), int2(0, 0), int2(int(mw) - 1, int(mh) - 1));
        mc = eval_mask_cov(maskTex.Load(int3(mp, 0)), g.maskMode);
    }
    uint dw, dh;
    dstCopyTex.GetDimensions(dw, dh);
    int2 dp = clamp(int2(inp.dstPx), int2(0, 0), int2(int(dw) - 1, int(dh) - 1));
    float4 dst = dstCopyTex.Load(int3(dp, 0));
    return apply_blend_21(apply_color_filter(grp * g.alpha * mc, g.colorFilter), dst, g.blendMode);
}

float4 ps_blit(LayerVSOut inp) : SV_Target {
    Texture2D<float4> srcTex = ResourceDescriptorHeap[g_idx[0].w];
    uint sw, sh;
    srcTex.GetDimensions(sw, sh);
    int2 ac = clamp(int2(inp.atlasPx), int2(0, 0), int2(int(sw) - 1, int(sh) - 1));
    return srcTex.Load(int3(ac, 0));
}

float4 vs_clear(uint vid : SV_VertexID) : SV_Position {
    ClearUniforms cu = get_clear_uni();
    float2 c = float2(float(vid & 1u), float(vid >> 1u));
    float2 px = cu.rectDIP.xy + c * cu.rectDIP.zw;
    return float4((px / max(float2(cu.vpW, cu.vpH), float2(1.0, 1.0))) * float2(2.0, -2.0) + float2(-1.0, 1.0), 1.0, 1.0);
}

float4 ps_clear() : SV_Target {
    return get_clear_uni().color;
}

CustomOut vs_custom(uint vid : SV_VertexID, uint iid : SV_InstanceID) {
    FrameUniforms uni = get_frame_uni();
    uint hb = g_idx[0].y;
    StructuredBuffer<Item>         items       = ResourceDescriptorHeap[hb + HEAP_ITEMS];
    StructuredBuffer<TransformGPU> xforms      = ResourceDescriptorHeap[hb + HEAP_XFORMS];
    StructuredBuffer<ParamEntry>   params      = ResourceDescriptorHeap[hb + HEAP_PARAMS];
    StructuredBuffer<uint>         drawIndices = ResourceDescriptorHeap[hb + g_idx[0].z];

    uint itemIdx = drawIndices[g_idx[0].x + iid] & 0xFFFFFu;
    Item it = items[itemIdx];
    TransformGPU xf = xforms[it.xfFlags & 0xFFFFu];
    uint flags = it.xfFlags >> 16u, paramID = (it.kind >> 8u) & 0xFFFFu;
    float pad = 1.5 * xf.invScaleMax / max(uni.scale, 1e-4);
    float4 bb = float4(it.geom.x - pad, it.geom.y - pad, it.geom.z + 2.0 * pad, it.geom.w + 2.0 * pad);
    float2 c = float2(float(vid & 1u), float(vid >> 1u)), localDIP = bb.xy + c * bb.zw;
    float3 w = xform_fwd(xf, localDIP);
    float zB = (1.0 - (float(itemIdx) + 1.0) / float(uni.itemCount + 2u)) * w.z;
    float2 localOffPx = (localDIP - it.geom.xy) * uni.scale, sizePx = max(it.geom.zw * uni.scale, float2(1e-4, 1e-4));
    ParamEntry pe = (paramID != 0u) ? params[paramID] : (ParamEntry)0;
    CustomOut o;
    o.position = float4(dip_to_ndc_xy(w.xy, w.z, uni), zB, w.z);
    o.uv = localOffPx / sizePx;
    o.local_px = localOffPx;
    o.size_px = sizePx;
    o.color = it.color0;
    o.u0 = it.param;
    o.u1 = pe.color;
    o.u2 = pe.scalars;
    o.radii_px = unpack_radii4(it.extra0, flags) * uni.scale;
    o.pflags = flags;
    return o;
}
