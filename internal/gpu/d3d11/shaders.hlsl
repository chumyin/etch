// Exact host-mirrored GPU structures matching internal/scene (64 B / 64 B / 64 B / 64 B / 32 B).

struct PrimitiveGPU {
    uint4  header;       // x: kind(0..7) | atlas_kind(8..15) | flags(16..31)
                         // y: layer_id(0..15) | param_id(16..31)
                         // z: aux_id(0..15) | extra_param_id(16..31)
                         // w: inline_color
    float4 bounds;       // x, y, w, h in layer-local DIPs
    float4 uv_or_radii;  // corner radii [tl, tr, br, bl] OR atlas pixel rect (u, v, uw, vh)
    float4 extra;        // Rect: extra.x=borderWidth; Image: extra[0..3]=radii; Shadow: extra.x=blur, extra.y=spread; Blur: extra.x=radius
};

struct LayerGPU {
    float t0, t1, t2, t3, t4, t5;     // [a, b, c, d, tx, ty] in world DIPs
    float cb0, cb1, cb2, cb3;         // world clip rect (x, y, w, h)
    float cr0, cr1, cr2, cr3;         // corner radii in world DIPs
    float opacity;
    uint  flags_aux;                  // low 16 bits = flags (low 3 bits = ClipTier), high 16 bits = clip_aux
};

struct ClipNodeGPU {
    float  inv0, inv1, inv2, inv3, inv4, inv5; // world -> clip-local inverse affine matrix
    float4 bounds;                             // local clip rectangle x, y, w, h
    float4 radii;                              // local corner radii tl, tr, br, bl
    uint   parent_tier;                        // low 16 bits = parent_index, high 16 bits = tier
    uint   aux_pad;                            // low 16 bits = aux, high 16 bits = pad
};

struct BrushGPU {
    uint   kind;
    uint   flags;
    float2 p0;
    float2 p1;
    float4 color0;
    float4 color1;
    float2 stops;
};

struct GradientStopGPU {
    float4 color;
    float  offset;
    float3 pad;
};

struct ParamEntryGPU {
    float4 color;
    float4 scalars;
};

struct Transform3DGPU {
    float4 m0;
    float4 m1;
    float4 m2;
    float4 m3;
    float4 inv_h0;
    float4 inv_h1;
    float4 inv_h2;
    float4 meta;
};

struct CurveSegGPU {
    float2 p0;
    float2 p1;
    float2 p2;
    float2 pad;
};

struct CurveBandGPU {
    uint start;
    uint count;
};

struct CurveShapeGPU {
    float4 bbox;
    uint   h_band_start;
    uint   v_band_start;
    uint   seg_start;
    uint   counts;
};

cbuffer FrameCB : register(b0) {
    float viewport_w;
    float viewport_h;
    float scale;
    uint  param_count;
    uint  clip_count;
    uint  brush_count;
    uint  image_is_a8;
    uint  frame_flags;
    float pass_origin_x;
    float pass_origin_y;
    uint  stop_count;
    uint  xform3d_count;
};

cbuffer BlurCB : register(b1) {
    float4 blur_bounds_px;  // x, y, w, h in physical pixels
    float4 blur_radii_px;   // corner radii in physical pixels
    float4 blur_tint;       // premultiplied RGBA
    float  blur_texel_x;
    float  blur_texel_y;
    float  blur_radius_px;
    float  blur_opacity;
    uint   blur_has_tint;
    uint   blur_layer_id;
    float  blur_scale;
    uint   blur_clip_count;
    float  blur_aux0;
    float  blur_aux1;
    float  blur_aux2;
    uint   blur_flags;
    float4 blur_color_filter;
};

cbuffer CustomPassCB : register(b2) {
    float4 cp_rect_px;
    float4 cp_vp_px;
    float4 cp_radii_px;
    float4 cp_color;
    float4 cp_u0;
    float4 cp_u1;
    float4 cp_u2;
    float4 cp_uv_rect;
};

float4 apply_color_filter(float4 col, float4 cf) {
    if (cf.w == 0.0 || col.a <= 1e-6) {
        return col;
    }
    float3 rgb = col.rgb / col.a;
    float lum = dot(rgb, float3(0.2126, 0.7152, 0.0722));
    rgb = clamp(rgb * cf.x + lum * cf.y + cf.z, 0.0, 1.0);
    return float4(rgb * col.a, col.a);
}

StructuredBuffer<PrimitiveGPU>  prims   : register(t0);
StructuredBuffer<LayerGPU>      layers  : register(t1);
StructuredBuffer<ParamEntryGPU> params  : register(t2);
StructuredBuffer<ClipNodeGPU>   clips   : register(t3);
StructuredBuffer<BrushGPU>        brushes       : register(t4);
Texture2D                         tex0          : register(t5);
Texture2D                         tex_clip_mask : register(t6);
StructuredBuffer<GradientStopGPU> grad_stops    : register(t7);
StructuredBuffer<Transform3DGPU>  xforms3d      : register(t8);
Texture2D                         tex_dst_or_sharp : register(t9);
Texture2D                         tex_pass_mask    : register(t10);
StructuredBuffer<CurveShapeGPU>   curve_shapes  : register(t11);
StructuredBuffer<CurveSegGPU>     curve_segs    : register(t12);
StructuredBuffer<CurveBandGPU>    curve_bands   : register(t13);
StructuredBuffer<uint>            curve_indices : register(t14);
Texture2D                         tex_uv        : register(t15);
SamplerState                    samp0      : register(s0);
SamplerState                    samp_point : register(s1);

static const uint PRIM_KIND_RECT           = 0u;
static const uint PRIM_KIND_SHADOW         = 3u;
static const uint PRIM_KIND_DECORATION     = 6u;

static const uint DECO_DOTTED              = 1u;
static const uint DECO_DASHED              = 2u;
static const uint DECO_WAVY                = 3u;
static const uint DECO_DOUBLE              = 4u;

static const uint PRIM_FLAG_INLINE_COLOR   = 1u << 0;
static const uint PRIM_FLAG_SUBPIXEL       = 1u << 1;
static const uint PRIM_FLAG_COLORED        = 1u << 2;
static const uint PRIM_FLAG_SNAP_TEXT      = 1u << 3;
static const uint PRIM_FLAG_HAIRLINE       = 1u << 4;
static const uint PRIM_FLAG_GRADIENT       = 1u << 5;
static const uint PRIM_FLAG_NORMALIZED_UV  = 1u << 6;
static const uint PRIM_FLAG_FILTER_NEAREST = 1u << 7;
static const uint PRIM_FLAG_SQUIRCLE       = 1u << 8;
static const uint PRIM_FLAG_INSET_SHADOW   = 1u << 9;
static const uint PRIM_FLAG_PER_SIDE_BORDER = 1u << 10;
static const uint PRIM_FLAG_BORDER_GRADIENT = 1u << 11;
static const uint PRIM_FLAG_BEVEL          = 1u << 13;

static const uint BORDER_SOLID             = 0u;
static const uint BORDER_DASHED            = 1u;
static const uint BORDER_DOTTED            = 2u;
static const uint BORDER_DOUBLE            = 3u;

static const uint LAYER_CLIP_TIER_MASK     = 0x7u;
static const uint LAYER_FLAG_VISIBLE       = 1u << 3;
static const uint LAYER_FLAG_SNAP_TEXT     = 1u << 4;
static const uint LAYER_FLAG_HAS_CLIP_CHAIN = 1u << 5;
static const uint LAYER_FLAG_ISOLATE       = 1u << 6;
static const uint LAYER_FLAG_TRANSFORM_3D  = 1u << 7;
static const uint LAYER_FLAG_SQUIRCLE_CLIP = 1u << 8;
static const uint LAYER_FLAG_BACKFACE_CULL = 1u << 9;
static const uint LAYER_FLAG_BEVEL_CLIP    = 1u << 10;
static const uint CLIP_NODE_FLAG_SQUIRCLE  = 1u << 0;
static const uint CLIP_NODE_FLAG_BEVEL     = 1u << 1;

static const uint CORNERS_CIRCULAR         = 0u;
static const uint CORNERS_SQUIRCLE         = 1u;
static const uint CORNERS_BEVEL            = 2u;

uint corner_style_from_prim(uint pflags) {
    if ((pflags & PRIM_FLAG_BEVEL) != 0u) return CORNERS_BEVEL;
    if ((pflags & PRIM_FLAG_SQUIRCLE) != 0u) return CORNERS_SQUIRCLE;
    return CORNERS_CIRCULAR;
}

uint corner_style_from_layer(uint lflags) {
    if ((lflags & LAYER_FLAG_BEVEL_CLIP) != 0u) return CORNERS_BEVEL;
    if ((lflags & LAYER_FLAG_SQUIRCLE_CLIP) != 0u) return CORNERS_SQUIRCLE;
    return CORNERS_CIRCULAR;
}

uint corner_style_from_clip_node(uint cflags) {
    if ((cflags & CLIP_NODE_FLAG_BEVEL) != 0u) return CORNERS_BEVEL;
    if ((cflags & CLIP_NODE_FLAG_SQUIRCLE) != 0u) return CORNERS_SQUIRCLE;
    return CORNERS_CIRCULAR;
}

uint corner_style_from_blur(uint bflags) {
    if ((bflags & 8u) != 0u) return CORNERS_BEVEL;
    if ((bflags & 1u) != 0u) return CORNERS_SQUIRCLE;
    return CORNERS_CIRCULAR;
}

static const uint CLIP_NONE                = 0u;
static const uint CLIP_SCISSOR             = 1u;
static const uint CLIP_ROUNDED_SDF         = 2u;
static const uint CLIP_STENCIL             = 3u;
static const uint CLIP_A8_MASK             = 4u;

static const uint BRUSH_SOLID              = 0u;
static const uint BRUSH_LINEAR_GRADIENT    = 1u;
static const uint BRUSH_RADIAL_GRADIENT    = 2u;
static const uint BRUSH_CONIC_GRADIENT     = 3u;
static const uint BRUSH_STRIPES            = 4u;

static const uint BRUSH_SPREAD_MASK        = 0x3u;
static const uint BRUSH_SPREAD_REPEAT      = 1u;
static const uint BRUSH_SPREAD_REFLECT     = 2u;
static const uint BRUSH_FLAG_INTERP_OKLAB  = 1u << 2;
static const uint BRUSH_FLAG_INTERP_LINEAR = 1u << 3;
static const uint BRUSH_FLAG_MULTI_STOP    = 1u << 4;

static const uint BLEND_NORMAL       = 0u;
static const uint BLEND_MULTIPLY     = 1u;
static const uint BLEND_SCREEN       = 2u;
static const uint BLEND_OVERLAY      = 3u;
static const uint BLEND_DARKEN       = 4u;
static const uint BLEND_LIGHTEN      = 5u;
static const uint BLEND_COLOR_DODGE  = 6u;
static const uint BLEND_COLOR_BURN   = 7u;
static const uint BLEND_HARD_LIGHT   = 8u;
static const uint BLEND_SOFT_LIGHT   = 9u;
static const uint BLEND_DIFFERENCE   = 10u;
static const uint BLEND_EXCLUSION    = 11u;
static const uint BLEND_HUE          = 12u;
static const uint BLEND_SATURATION   = 13u;
static const uint BLEND_COLOR        = 14u;
static const uint BLEND_LUMINOSITY   = 15u;
static const uint BLEND_PLUS         = 16u;
static const uint BLEND_SRC_IN       = 17u;
static const uint BLEND_DST_IN       = 18u;
static const uint BLEND_SRC_OUT      = 19u;
static const uint BLEND_PLUS_LIGHTER = 20u;

static const uint MASK_NONE           = 0u;
static const uint MASK_ALPHA          = 1u;
static const uint MASK_LUMINANCE      = 2u;
static const uint MASK_INVERTED_ALPHA = 3u;

// 4-vertex triangle strip covering unit quad [0..3]: (0,0), (1,0), (0,1), (1,1).
static const float2 kQuadCorners[4] = {
    float2(0.0, 0.0),
    float2(1.0, 0.0),
    float2(0.0, 1.0),
    float2(1.0, 1.0)
};

// Oversized single triangle covering [-1, 1] NDC cleanly.
static const float2 kFullscreenPos[3] = {
    float2(-1.0, -1.0),
    float2( 3.0, -1.0),
    float2(-1.0,  3.0)
};

struct QuadOut {
    float4 position : SV_Position;
    float2 local_px : TEXCOORD0;
    float2 world_px : TEXCOORD1;
    float2 norm_uv  : TEXCOORD2;
    nointerpolation uint prim_id : TEXCOORD3;
};

struct FullscreenOut {
    float4 position : SV_Position;
    float2 uv       : TEXCOORD0;
};

struct PSOutSubpixel {
    float4 color : SV_Target0;
    float4 mask  : SV_Target1;
};

uint prim_kind(PrimitiveGPU p)           { return p.header.x & 0xFFu; }
uint prim_atlas_kind(PrimitiveGPU p)     { return (p.header.x >> 8u) & 0xFFu; }
uint prim_flags(PrimitiveGPU p)          { return (p.header.x >> 16u) & 0xFFFFu; }
uint prim_layer_id(PrimitiveGPU p)       { return p.header.y & 0xFFFFu; }
uint prim_param_id(PrimitiveGPU p)       { return (p.header.y >> 16u) & 0xFFFFu; }
uint prim_aux_id(PrimitiveGPU p)         { return p.header.z & 0xFFFFu; }
uint prim_extra_param_id(PrimitiveGPU p) { return (p.header.z >> 16u) & 0xFFFFu; }
uint prim_inline_color(PrimitiveGPU p)   { return p.header.w; }

uint layer_flags(LayerGPU l)             { return l.flags_aux & 0xFFFFu; }
uint layer_clip_aux(LayerGPU l)          { return (l.flags_aux >> 16u) & 0xFFFFu; }

uint clip_parent(ClipNodeGPU c)          { return c.parent_tier & 0xFFFFu; }
uint clip_tier(ClipNodeGPU c)            { return (c.parent_tier >> 16u) & 0xFFFFu; }
uint clip_flags(ClipNodeGPU c)           { return (c.aux_pad >> 16u) & 0xFFFFu; }

float2 transform_pt(LayerGPU layer, float x, float y) {
    return float2(
        layer.t0 * x + layer.t2 * y + layer.t4,
        layer.t1 * x + layer.t3 * y + layer.t5
    );
}

float4 unpack_rgba8(uint rgba) {
    return float4(
        float(rgba & 0xFFu),
        float((rgba >> 8u) & 0xFFu),
        float((rgba >> 16u) & 0xFFu),
        float((rgba >> 24u) & 0xFFu)
    ) * (1.0 / 255.0);
}

float4 resolve_color(PrimitiveGPU p) {
    if ((prim_flags(p) & PRIM_FLAG_INLINE_COLOR) != 0u) {
        return unpack_rgba8(prim_inline_color(p));
    }
    uint pid = prim_param_id(p);
    if (pid > 0u && pid < param_count) {
        return params[pid].color;
    }
    return float4(0.0, 0.0, 0.0, 0.0);
}

float4 resolve_extra_color(PrimitiveGPU p) {
    uint epid = prim_extra_param_id(p);
    if (epid > 0u && epid < param_count) {
        return params[epid].color;
    }
    return float4(0.0, 0.0, 0.0, 0.0);
}

float3 apply_ign_dither(float3 rgb, float alpha, float2 px_pos) {
    float n = frac(52.9829189 * frac(0.06711056 * px_pos.x + 0.00583715 * px_pos.y));
    float d = (n - 0.5) / 255.0;
    return clamp(rgb + d, 0.0, max(alpha, 0.0));
}

float srgb_to_linear_c(float c) {
    c = clamp(c, 0.0, 1.0);
    return (c <= 0.04045) ? (c * (1.0 / 12.92)) : pow((c + 0.055) * (1.0 / 1.055), 2.4);
}

float linear_to_srgb_c(float c) {
    c = clamp(c, 0.0, 1.0);
    return (c <= 0.0031308) ? (c * 12.92) : (1.055 * pow(c, 1.0 / 2.4) - 0.055);
}

float signed_cbrt(float x) {
    return (x == 0.0) ? 0.0 : (sign(x) * pow(abs(x), 1.0 / 3.0));
}

float3 linear_srgb_to_oklab(float3 c) {
    float l = 0.4122214708 * c.r + 0.5363325363 * c.g + 0.0514459929 * c.b;
    float m = 0.2119034982 * c.r + 0.6806995451 * c.g + 0.1073969566 * c.b;
    float s = 0.0883024619 * c.r + 0.2817188376 * c.g + 0.6299787005 * c.b;
    float l_ = signed_cbrt(l);
    float m_ = signed_cbrt(m);
    float s_ = signed_cbrt(s);
    return float3(
        0.2104542553 * l_ + 0.7936177850 * m_ - 0.0040720468 * s_,
        1.9779984951 * l_ - 2.4285922050 * m_ + 0.4505937099 * s_,
        0.0259040371 * l_ + 0.7827717662 * m_ - 0.8086757660 * s_
    );
}

float3 oklab_to_linear_srgb(float3 lab) {
    float l_ = lab.x + 0.3963377774 * lab.y + 0.2158037573 * lab.z;
    float m_ = lab.x - 0.1055613458 * lab.y - 0.0638541728 * lab.z;
    float s_ = lab.x - 0.0894841775 * lab.y - 1.2914855480 * lab.z;
    float l = l_ * l_ * l_;
    float m = m_ * m_ * m_;
    float s = s_ * s_ * s_;
    return float3(
        +4.0767416621 * l - 3.3077115913 * m + 0.2309699292 * s,
        -1.2684380046 * l + 2.6097574011 * m - 0.3413193965 * s,
        -0.0041960863 * l - 0.7034186147 * m + 1.7076147010 * s
    );
}

float4 mix_gradient_colors(float4 c0, float4 c1, float ratio, uint flags) {
    if ((flags & (BRUSH_FLAG_INTERP_OKLAB | BRUSH_FLAG_INTERP_LINEAR)) == 0u) {
        return lerp(c0, c1, ratio);
    }
    float a = lerp(c0.a, c1.a, ratio);
    if (a <= 1e-6) {
        return float4(0.0, 0.0, 0.0, 0.0);
    }
    float3 s0 = (c0.a > 1e-6) ? (c0.rgb / c0.a) : float3(0.0, 0.0, 0.0);
    float3 s1 = (c1.a > 1e-6) ? (c1.rgb / c1.a) : float3(0.0, 0.0, 0.0);
    if (c0.a <= 1e-6) {
        s0 = s1;
    } else if (c1.a <= 1e-6) {
        s1 = s0;
    }
    float t_col = clamp((ratio * c1.a) / a, 0.0, 1.0);
    float3 lin0 = float3(srgb_to_linear_c(s0.r), srgb_to_linear_c(s0.g), srgb_to_linear_c(s0.b));
    float3 lin1 = float3(srgb_to_linear_c(s1.r), srgb_to_linear_c(s1.g), srgb_to_linear_c(s1.b));
    float3 lin;
    if ((flags & BRUSH_FLAG_INTERP_OKLAB) != 0u) {
        float3 lab0 = linear_srgb_to_oklab(lin0);
        float3 lab1 = linear_srgb_to_oklab(lin1);
        lin = oklab_to_linear_srgb(lerp(lab0, lab1, t_col));
    } else {
        lin = lerp(lin0, lin1, t_col);
    }
    float3 srgb = float3(linear_to_srgb_c(lin.r), linear_to_srgb_c(lin.g), linear_to_srgb_c(lin.b));
    return float4(srgb * a, a);
}

float apply_spread(float u, uint flags) {
    uint sp = flags & BRUSH_SPREAD_MASK;
    if (sp == BRUSH_SPREAD_REPEAT) {
        return u - floor(u);
    }
    if (sp == BRUSH_SPREAD_REFLECT) {
        float m = u - 2.0 * floor(u * 0.5);
        return 1.0 - abs(m - 1.0);
    }
    return clamp(u, 0.0, 1.0);
}

float4 eval_brush(BrushGPU b, float2 local_dip) {
    float raw_t = 0.0;
    if (b.kind == BRUSH_LINEAR_GRADIENT || b.kind == BRUSH_STRIPES) {
        float2 dir = b.p1 - b.p0;
        float len_sq = max(dot(dir, dir), 1e-8);
        raw_t = dot(local_dip - b.p0, dir) / len_sq;
    } else if (b.kind == BRUSH_RADIAL_GRADIENT) {
        float dist = length(local_dip - b.p0);
        float span = b.p1.y - b.p1.x;
        if (abs(span) > 1e-6) {
            raw_t = (dist - b.p1.x) / span;
        } else {
            raw_t = (dist >= b.p1.y) ? 1.0 : 0.0;
        }
    } else if (b.kind == BRUSH_CONIC_GRADIENT) {
        float2 d = local_dip - b.p0;
        float a = (abs(d.x) >= 1e-6 || abs(d.y) >= 1e-6) ? atan2(d.y, d.x) : 0.0;
        a -= b.p1.x;
        static const float two_pi = 6.28318530718;
        a = a - two_pi * floor(a / two_pi);
        float sweep = (b.p1.y > 1e-6) ? b.p1.y : two_pi;
        raw_t = a / sweep;
    } else {
        return b.color0;
    }

    float s_norm = raw_t;
    if (b.kind != BRUSH_STRIPES) {
        float s0 = b.stops.x;
        float s1 = b.stops.y;
        if (s0 == 0.0 && s1 == 0.0) {
            s1 = 1.0;
        }
        float span = s1 - s0;
        s_norm = (abs(span) > 1e-6) ? ((raw_t - s0) / span) : ((raw_t >= s1) ? 1.0 : 0.0);
    }
    float t = apply_spread(s_norm, b.flags);

    if ((b.flags & BRUSH_FLAG_MULTI_STOP) != 0u) {
        uint off = (b.flags >> 8u) & 0xFFFFu;
        uint cnt = (b.flags >> 24u) & 0xFFu;
        if (cnt >= 2u && off + cnt <= stop_count) {
            if (t <= grad_stops[off].offset) {
                return grad_stops[off].color;
            }
            for (uint k = 1u; k < cnt; k++) {
                float cur_off = grad_stops[off + k].offset;
                if (t <= cur_off) {
                    float prev_off = grad_stops[off + k - 1u].offset;
                    float span = cur_off - prev_off;
                    float f = (span > 1e-6) ? clamp((t - prev_off) / span, 0.0, 1.0) : 1.0;
                    return mix_gradient_colors(grad_stops[off + k - 1u].color, grad_stops[off + k].color, f, b.flags);
                }
            }
            return grad_stops[off + cnt - 1u].color;
        }
    }

    if (b.kind == BRUSH_STRIPES) {
        float duty = b.stops.x;
        if (duty <= 0.0 || duty >= 1.0) {
            duty = 0.5;
        }
        return (t < duty) ? b.color0 : b.color1;
    }
    return mix_gradient_colors(b.color0, b.color1, t, b.flags);
}

float sd_rounded_box(float2 p, float2 b, float4 r) {
    float rad = (p.x >= 0.0) ? ((p.y < 0.0) ? r.y : r.z) : ((p.y < 0.0) ? r.x : r.w);
    rad = clamp(rad, 0.0, min(b.x, b.y));
    float2 q = abs(p) - b + rad;
    float2 qp = max(q, 0.0);
    float outside = (qp.x > 0.0 && qp.y > 0.0) ? length(qp) : (qp.x + qp.y);
    return outside + min(max(q.x, q.y), 0.0) - rad;
}

float sd_bevel_box(float2 p, float2 b, float4 r) {
    float rad = (p.x >= 0.0) ? ((p.y < 0.0) ? r.y : r.z) : ((p.y < 0.0) ? r.x : r.w);
    rad = clamp(rad, 0.0, min(b.x, b.y));
    float2 a = abs(p) - b;
    if (rad <= 1e-4) {
        return length(max(a, 0.0)) + min(max(a.x, a.y), 0.0);
    }
    float2 q = a + rad;
    if (a.x <= 0.0 && a.y <= 0.0 && q.x + q.y <= rad) {
        return max(max(a.x, a.y), (q.x + q.y - rad) * 0.70710678);
    }
    if (q.x <= 0.0 || q.y <= 0.0) {
        return length(max(a, 0.0));
    }
    float t = clamp((q.x - q.y + rad) / (2.0 * rad), 0.0, 1.0);
    return length(q - float2(t * rad, (1.0 - t) * rad));
}

float sd_box(float2 p, float2 b, float4 r, uint corner_style) {
    if (corner_style == CORNERS_CIRCULAR) {
        return sd_rounded_box(p, b, r);
    }
    if (corner_style == CORNERS_BEVEL) {
        return sd_bevel_box(p, b, r);
    }
    float rad = (p.x >= 0.0) ? ((p.y < 0.0) ? r.y : r.z) : ((p.y < 0.0) ? r.x : r.w);
    rad = clamp(rad, 0.0, min(b.x, b.y));
    float2 q = abs(p) - b + rad;
    if (q.x > 0.0 && q.y > 0.0) {
        if (rad <= 1e-4) {
            return length(q) - rad;
        }
        float2 u = q / rad;
        float2 u2 = u * u;
        float s4 = u2.x * u2.x + u2.y * u2.y;
        if (s4 <= 1e-12) {
            return -rad;
        }
        float g = max(pow(s4, -0.75) * sqrt(u2.x * u2.x * u2.x + u2.y * u2.y * u2.y), 1e-4);
        return ((pow(s4, 0.25) - 1.0) * rad) / g;
    }
    return max(q.x, q.y) - rad;
}

float sd_box_aa(float2 p, float2 half_size, float4 radii, uint corner_style, float dist, float2 dpdx, float2 dpdy) {
    static const float h = 0.0625;
    float ddx_v = (sd_box(p + dpdx * h, half_size, radii, corner_style) - dist) * 16.0;
    float ddy_v = (sd_box(p + dpdy * h, half_size, radii, corner_style) - dist) * 16.0;
    return max(length(float2(ddx_v, ddy_v)), 1e-4);
}

// Per-side rounded borders use CSS Backgrounds & Borders L3 elliptical inner corners
// with semi-axes max(R - bx, 0), max(R - by, 0) concentric with the outer corner.
float sd_per_side_inner_box(
    float2 p,
    float2 in_half,
    float2 outer_half,
    float4 outer_radii,
    float bt, float br, float bb, float bl,
    uint corner_style
) {
    float bx = (p.x >= 0.0) ? br : bl;
    float by = (p.y < 0.0) ? bt : bb;
    float outer_r = (p.x >= 0.0)
        ? ((p.y < 0.0) ? outer_radii.y : outer_radii.z)
        : ((p.y < 0.0) ? outer_radii.x : outer_radii.w);
    outer_r = clamp(outer_r, 0.0, min(outer_half.x, outer_half.y));
    float rx = min(max(outer_r - bx, 0.0), in_half.x);
    float ry = min(max(outer_r - by, 0.0), in_half.y);

    float2 e = abs(p) - in_half;
    if (rx <= 1e-4 || ry <= 1e-4) {
        return length(max(e, 0.0)) + min(max(e.x, e.y), 0.0);
    }
    float2 q = e + float2(rx, ry);
    if (corner_style == CORNERS_BEVEL) {
        if (e.x <= 0.0 && e.y <= 0.0 && (q.x * ry + q.y * rx) <= rx * ry) {
            return max(max(e.x, e.y), (q.x * ry + q.y * rx - rx * ry) / max(length(float2(ry, rx)), 1e-6));
        }
        if (q.x <= 0.0 || q.y <= 0.0) {
            return length(max(e, 0.0));
        }
        float t = clamp((q.x * rx - q.y * ry + ry * ry) / max(rx * rx + ry * ry, 1e-12), 0.0, 1.0);
        return length(q - float2(t * rx, (1.0 - t) * ry));
    }
    if (q.x > 0.0 && q.y > 0.0) {
        if (corner_style != CORNERS_SQUIRCLE) {
            if (abs(rx - ry) <= 1e-4) {
                return length(q) - rx;
            }
            float2 inv_r = 1.0 / float2(rx, ry);
            float2 u = q * inv_r;
            float k0 = length(u);
            if (k0 <= 1e-4) {
                return -min(rx, ry);
            }
            float k1 = length(u * inv_r);
            return k0 * (k0 - 1.0) / max(k1, 1e-12);
        }
        float2 inv_r = 1.0 / float2(rx, ry);
        float2 u = q * inv_r;
        float2 u2 = u * u;
        float s4 = u2.x * u2.x + u2.y * u2.y;
        if (s4 <= 1e-12) {
            return -min(rx, ry);
        }
        float q4 = sqrt(sqrt(s4));
        float g = max((q4 / s4) * length(u2 * u * inv_r), 1e-4);
        return (q4 - 1.0) / g;
    }
    return max(e.x, e.y);
}

float rect_perimeter_arc(float2 q, float hx, float hy) {
    if (abs(q.y) * hx >= abs(q.x) * hy) {
        return (q.y < 0.0) ? (q.x + hx) : (2.0 * hx + 2.0 * hy + (hx - q.x));
    }
    return (q.x >= 0.0) ? (2.0 * hx + (q.y + hy)) : (4.0 * hx + 2.0 * hy + (hy - q.y));
}

float eval_shadow_cov(float d, float blur_px) {
    if (blur_px <= 0.5) {
        return clamp(0.5 - d, 0.0, 1.0);
    }
    float sigma = blur_px * 0.5;
    float z = d / (sigma * 1.41421356);
    float az = abs(z);
    float t = 1.0 / (1.0 + 0.3275911 * az);
    float erfc_abs = t * (0.254829592 + t * (-0.284496736 + t * (1.421413741 + t * (-1.453152027 + t * 1.061405429)))) * exp(-z * z);
    return (z >= 0.0) ? (0.5 * erfc_abs) : (1.0 - 0.5 * erfc_abs);
}

float eval_layer_clip(LayerGPU layer, float s, float2 world_px) {
    float eff_s = (s > 0.0) ? s : 1.0;
    uint flags = layer_flags(layer);
    if ((flags & LAYER_FLAG_HAS_CLIP_CHAIN) != 0u) {
        float cov = 1.0;
        float2 world_dip = world_px / eff_s;
        uint idx = layer_clip_aux(layer);
        for (uint step = 0u; step < 8u && idx != 0xFFFFu && idx < clip_count; step++) {
            ClipNodeGPU node = clips[idx];
            uint ntier = clip_tier(node);
            if (ntier != CLIP_NONE) {
                float cw = node.bounds.z;
                float ch = node.bounds.w;
                if (cw <= 0.0 || ch <= 0.0) {
                    if (ntier == CLIP_A8_MASK && frame_flags == 0u) {
                        idx = clip_parent(node);
                        continue;
                    }
                    return 0.0;
                }
                float2 local_dip = float2(
                    node.inv0 * world_dip.x + node.inv2 * world_dip.y + node.inv4,
                    node.inv1 * world_dip.x + node.inv3 * world_dip.y + node.inv5
                );
                float2 local_px = local_dip * eff_s;
                float cx = node.bounds.x * eff_s;
                float cy = node.bounds.y * eff_s;
                float aa_scale = 1.0 / max(0.5 * (length(float2(node.inv0, node.inv1)) + length(float2(node.inv2, node.inv3))), 1e-6);
                if (ntier == CLIP_ROUNDED_SDF) {
                    float2 half_size = float2(cw * eff_s * 0.5, ch * eff_s * 0.5);
                    float2 center = float2(cx + half_size.x, cy + half_size.y);
                    float4 radii = node.radii * eff_s;
                    float d = sd_box(local_px - center, half_size, radii, corner_style_from_clip_node(clip_flags(node))) * aa_scale;
                    cov *= clamp(0.5 - d, 0.0, 1.0);
                } else if (ntier == CLIP_SCISSOR || ntier == CLIP_STENCIL) {
                    if (node.inv1 == 0.0 && node.inv2 == 0.0) {
                        if (local_px.x < cx || local_px.x > cx + cw * eff_s || local_px.y < cy || local_px.y > cy + ch * eff_s) {
                            return 0.0;
                        }
                    } else {
                        float2 half_size = float2(cw * eff_s * 0.5, ch * eff_s * 0.5);
                        float2 center = float2(cx + half_size.x, cy + half_size.y);
                        float d = sd_rounded_box(local_px - center, half_size, float4(0.0, 0.0, 0.0, 0.0)) * aa_scale;
                        cov *= clamp(0.5 - d, 0.0, 1.0);
                    }
                } else if (ntier == CLIP_A8_MASK) {
                    float2 half_size = float2(cw * eff_s * 0.5, ch * eff_s * 0.5);
                    float2 center = float2(cx + half_size.x, cy + half_size.y);
                    float d = sd_rounded_box(local_px - center, half_size, float4(0.0, 0.0, 0.0, 0.0)) * aa_scale;
                    float rect_cov = clamp(0.5 - d, 0.0, 1.0);
                    if (rect_cov <= 0.0) {
                        return 0.0;
                    }
                    float mask_cov = 1.0;
                    if (frame_flags != 0u) {
                        float2 muv = clamp((local_px - float2(cx, cy)) / float2(cw * eff_s, ch * eff_s), 0.0, 1.0);
                        mask_cov = tex_clip_mask.SampleLevel(samp0, muv, 0.0).r;
                    }
                    cov *= rect_cov * mask_cov;
                }
                if (cov <= 0.0) {
                    return 0.0;
                }
            }
            idx = clip_parent(node);
        }
        return cov;
    }

    uint tier = flags & LAYER_CLIP_TIER_MASK;
    if (tier == CLIP_NONE) {
        return 1.0;
    }
    float cx = layer.cb0 * eff_s;
    float cy = layer.cb1 * eff_s;
    float cw = layer.cb2 * eff_s;
    float ch = layer.cb3 * eff_s;
    if (cw <= 0.0 || ch <= 0.0) {
        if (tier == CLIP_A8_MASK && frame_flags == 0u) {
            return 1.0;
        }
        return 0.0;
    }
    if (tier == CLIP_A8_MASK) {
        float2 half_size = float2(cw * 0.5, ch * 0.5);
        float2 center = float2(cx + half_size.x, cy + half_size.y);
        float rect_cov = clamp(0.5 - sd_rounded_box(world_px - center, half_size, float4(0.0, 0.0, 0.0, 0.0)), 0.0, 1.0);
        if (rect_cov <= 0.0) {
            return 0.0;
        }
        if (frame_flags == 0u) {
            return rect_cov;
        }
        float2 muv = clamp((world_px - float2(cx, cy)) / float2(cw, ch), 0.0, 1.0);
        return rect_cov * tex_clip_mask.SampleLevel(samp0, muv, 0.0).r;
    }
    if (world_px.x < cx || world_px.x > cx + cw || world_px.y < cy || world_px.y > cy + ch) {
        return 0.0;
    }
    bool has_radii = layer.cr0 > 0.0 || layer.cr1 > 0.0 || layer.cr2 > 0.0 || layer.cr3 > 0.0;
    if (tier == CLIP_ROUNDED_SDF || (tier == CLIP_STENCIL && has_radii)) {
        float2 half_size = float2(cw * 0.5, ch * 0.5);
        float2 center = float2(cx + half_size.x, cy + half_size.y);
        float4 radii = float4(layer.cr0, layer.cr1, layer.cr2, layer.cr3) * eff_s;
        float d = sd_box(world_px - center, half_size, radii, corner_style_from_layer(flags));
        return clamp(0.5 - d, 0.0, 1.0);
    }
    return 1.0;
}

QuadOut emit_quad(uint vid, uint prim_idx, float expand_px) {
    PrimitiveGPU p = prims[prim_idx];
    LayerGPU layer = layers[prim_layer_id(p)];

    float s = (scale > 0.0) ? scale : 1.0;
    uint lflags = layer_flags(layer);
    if ((lflags & LAYER_FLAG_TRANSFORM_3D) != 0u && xform3d_count > 0u) {
        uint xidx = uint(layer.t0);
        if (xidx < xform3d_count) {
            Transform3DGPU xf = xforms3d[xidx];
            if ((lflags & LAYER_FLAG_BACKFACE_CULL) != 0u && xf.meta.x <= 0.0) {
                QuadOut culled;
                culled.position = float4(0.0, 0.0, -2.0, 1.0);
                culled.local_px = float2(0.0, 0.0);
                culled.world_px = float2(0.0, 0.0);
                culled.norm_uv = float2(-1.0, -1.0);
                culled.prim_id = prim_idx;
                return culled;
            }
            float expand_3d = max(expand_px, 2.0) / s;
            float x0 = p.bounds.x - expand_3d;
            float y0 = p.bounds.y - expand_3d;
            float x1 = p.bounds.x + p.bounds.z + expand_3d;
            float y1 = p.bounds.y + p.bounds.w + expand_3d;
            float2 c = kQuadCorners[vid & 3u];
            float lx = lerp(x0, x1, c.x);
            float ly = lerp(y0, y1, c.y);
            float4 clip_dip = xf.m0 * lx + xf.m1 * ly + xf.m3;
            float target_x_w = clip_dip.x * s - pass_origin_x * clip_dip.w;
            float target_y_w = clip_dip.y * s - pass_origin_y * clip_dip.w;
            float clip_x = (target_x_w / viewport_w) * 2.0 - clip_dip.w;
            float clip_y = clip_dip.w - (target_y_w / viewport_h) * 2.0;
            float clip_z = 0.5 * (clip_dip.w - 1e-3);
            QuadOut output3d;
            output3d.position = float4(clip_x, clip_y, clip_z, clip_dip.w);
            output3d.local_px = float2(lx * s, ly * s);
            output3d.world_px = float2(0.0, 0.0);
            output3d.norm_uv = float2(
                (lx - p.bounds.x) / max(p.bounds.z, 1e-6),
                (ly - p.bounds.y) / max(p.bounds.w, 1e-6)
            );
            output3d.prim_id = prim_idx;
            return output3d;
        }
    }

    float expand_dip = expand_px / s;

    float2 snap_delta_px = float2(0.0, 0.0);
    if ((prim_flags(p) & PRIM_FLAG_SNAP_TEXT) != 0u &&
        (layer_flags(layer) & LAYER_FLAG_SNAP_TEXT) != 0u &&
        layer.t1 == 0.0 && layer.t2 == 0.0 && layer.t0 >= 0.0 && layer.t3 >= 0.0) {
        float2 origin_px = transform_pt(layer, p.bounds.x, p.bounds.y) * s;
        snap_delta_px = round(origin_px) - origin_px;
    }

    float x0 = p.bounds.x - expand_dip;
    float y0 = p.bounds.y - expand_dip;
    float x1 = p.bounds.x + p.bounds.z + expand_dip;
    float y1 = p.bounds.y + p.bounds.w + expand_dip;

    float2 c = kQuadCorners[vid & 3u];
    float lx = lerp(x0, x1, c.x);
    float ly = lerp(y0, y1, c.y);

    float2 world_dip = transform_pt(layer, lx, ly);
    float2 world_px = world_dip * s + snap_delta_px;
    float2 target_px = world_px - float2(pass_origin_x, pass_origin_y);

    float ndc_x = (target_px.x / viewport_w) * 2.0 - 1.0;
    float ndc_y = 1.0 - (target_px.y / viewport_h) * 2.0;

    QuadOut output;
    output.position = float4(ndc_x, ndc_y, 0.0, 1.0);
    output.local_px = float2(lx * s, ly * s);
    output.world_px = world_px;
    output.norm_uv = float2(
        (lx - p.bounds.x) / max(p.bounds.z, 1e-6),
        (ly - p.bounds.y) / max(p.bounds.w, 1e-6)
    );
    output.prim_id = prim_idx;
    return output;
}

float shadow_expand_px(PrimitiveGPU p, float s) {
    float blur_px = max(p.extra.x * s, 0.0);
    float spread_px = p.extra.y * s;
    return 3.0 * blur_px + max(spread_px, 0.0) + 1.0;
}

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

QuadOut vs_quad(uint vid : SV_VertexID, uint prim_idx : PRIM_INDEX) {
    return emit_quad(vid, prim_idx, 1.0);
}

CustomOut vs_custom(uint vid : SV_VertexID, uint prim_idx : PRIM_INDEX) {
    PrimitiveGPU p = prims[prim_idx];
    LayerGPU layer = layers[prim_layer_id(p)];
    float s = (scale > 0.0) ? scale : 1.0;
    float4 radii_px = max(p.uv_or_radii * s, 0.0);
    bool has_radii = radii_px.x > 0.0 || radii_px.y > 0.0 || radii_px.z > 0.0 || radii_px.w > 0.0;
    bool is_3d = (layer_flags(layer) & LAYER_FLAG_TRANSFORM_3D) != 0u && xform3d_count > 0u;
    float expand_px = (has_radii || is_3d) ? 1.0 : 0.0;

    QuadOut q = emit_quad(vid, prim_idx, expand_px);
    CustomOut output;
    output.position = q.position;
    output.uv = q.norm_uv;
    output.size_px = p.bounds.zw * s;
    output.local_px = q.local_px - p.bounds.xy * s;
    output.color = unpack_rgba8(prim_inline_color(p)) * layer.opacity;
    output.u0 = p.extra;
    uint pid = prim_param_id(p);
    if (pid > 0u && pid < param_count) {
        output.u1 = params[pid].color;
        output.u2 = params[pid].scalars;
    } else {
        output.u1 = float4(0.0, 0.0, 0.0, 0.0);
        output.u2 = float4(0.0, 0.0, 0.0, 0.0);
    }
    output.radii_px = radii_px;
    output.pflags = prim_flags(p);
    return output;
}

CustomOut vs_custom_pass(uint vid : SV_VertexID) {
    float2 c = kQuadCorners[vid & 3u];
    float2 target_px = cp_rect_px.xy + c * cp_rect_px.zw;
    float2 vp = max(cp_vp_px.xy, float2(1.0, 1.0));
    float ndc_x = (target_px.x / vp.x) * 2.0 - 1.0;
    float ndc_y = 1.0 - (target_px.y / vp.y) * 2.0;

    CustomOut output;
    output.position = float4(ndc_x, ndc_y, 0.0, 1.0);
    output.uv = float2(
        lerp(cp_uv_rect.x, cp_uv_rect.z, c.x),
        lerp(cp_uv_rect.y, cp_uv_rect.w, c.y)
    );
    output.local_px = c * cp_rect_px.zw;
    output.size_px = cp_rect_px.zw;
    output.color = cp_color;
    output.u0 = cp_u0;
    output.u1 = cp_u1;
    output.u2 = cp_u2;
    output.radii_px = cp_radii_px;
    output.pflags = uint(cp_vp_px.z);
    return output;
}

QuadOut vs_sdf(uint vid : SV_VertexID, uint prim_idx : PRIM_INDEX) {
    PrimitiveGPU p = prims[prim_idx];
    float s = (scale > 0.0) ? scale : 1.0;
    float expand_px = (prim_kind(p) == PRIM_KIND_SHADOW && (prim_flags(p) & PRIM_FLAG_INSET_SHADOW) == 0u) ? shadow_expand_px(p, s) : 1.0;
    return emit_quad(vid, prim_idx, expand_px);
}

float eval_decoration_cov(float rx, float ry, float bw_px, float hy, uint pattern, float4 extra, float s) {
    float cap_x = max(-rx, rx - bw_px);
    float clip_box = max(cap_x, abs(ry) - hy);
    float thick = max(extra.x * s, 1.0);
    float r_half = thick * 0.5;
    float d;
    if (pattern == DECO_DOTTED) {
        float period = max(extra.y * s, thick * 2.0);
        float phase = extra.w * s;
        float u = rx + phase;
        float cx = (floor(u / period) + 0.5) * period;
        float dx = u - cx;
        d = max(length(float2(dx, ry)) - r_half, clip_box);
    } else if (pattern == DECO_DASHED) {
        float period = max(extra.y * s, thick * 3.0);
        float dash_w = (extra.z > 0.0) ? min(extra.z * s, period) : (period * 0.55);
        float phase = extra.w * s;
        float u = rx + phase;
        float cx = (floor(u / period) + 0.5) * period;
        float qx = abs(u - cx) - dash_w * 0.5;
        float qy = abs(ry) - r_half;
        float box_d = (qx > 0.0 && qy > 0.0) ? length(float2(qx, qy)) : max(qx, qy);
        d = max(box_d, clip_box);
    } else if (pattern == DECO_WAVY) {
        float period = max(extra.y * s, thick * 3.0);
        float amp = (extra.z > 0.0) ? (extra.z * s) : (thick * 0.9);
        amp = min(amp, max(hy - r_half, 0.0));
        float phase = extra.w * s;
        float k = 6.28318530718 / period;
        float theta = k * (rx + phase);
        float wy = amp * sin(theta);
        float dydx = amp * k * cos(theta);
        float d_wave = abs(ry - wy) * rsqrt(1.0 + dydx * dydx) - r_half;
        d = max(d_wave, clip_box);
    } else if (pattern == DECO_DOUBLE) {
        float half_sep = (extra.z > 0.0) ? (extra.z * s) : thick;
        half_sep = min(half_sep, max(hy - r_half, 0.0));
        d = max(abs(abs(ry) - half_sep) - r_half, clip_box);
    } else {
        d = max(cap_x, abs(ry) - r_half);
    }
    return clamp(0.5 - d, 0.0, 1.0);
}

float4 eval_sdf_rich(QuadOut input, bool is_shadow) {
    PrimitiveGPU p = prims[input.prim_id];
    LayerGPU layer = layers[prim_layer_id(p)];
    float s = (scale > 0.0) ? scale : 1.0;
    float2 wpx = input.position.xy + float2(pass_origin_x, pass_origin_y);
    bool is_3d = (layer_flags(layer) & LAYER_FLAG_TRANSFORM_3D) != 0u;

    uint pflags = prim_flags(p);
    uint corner_style = corner_style_from_prim(pflags);
    float spread_px = p.extra.y * s;
    float half_w = p.bounds.z * 0.5 * s;
    float half_h = p.bounds.w * 0.5 * s;
    float2 center = float2(p.bounds.x * s + half_w, p.bounds.y * s + half_h);
    float4 radii = p.uv_or_radii * s;
    float2 box_p = input.local_px - center;
    float d = sd_box(box_p, float2(half_w, half_h), radii, corner_style);
    float2 dpdx = ddx(input.local_px);
    float2 dpdy = ddy(input.local_px);
    float aa = is_3d ? sd_box_aa(box_p, float2(half_w, half_h), radii, corner_style, d, dpdx, dpdy) : 1.0;

    float clip_cov = eval_layer_clip(layer, s, wpx) * layer.opacity;
    if (clip_cov <= 0.0) {
        discard;
    }

    if (!is_shadow && prim_kind(p) == PRIM_KIND_DECORATION) {
        float hy = p.bounds.w * 0.5 * s;
        float cy = p.bounds.y * s + hy;
        float cov = eval_decoration_cov(input.local_px.x - p.bounds.x * s, input.local_px.y - cy, p.bounds.z * s, hy, prim_aux_id(p), p.extra, s);
        if (cov <= 0.0) {
            discard;
        }
        return resolve_color(p) * (cov * clip_cov);
    }

    if (is_shadow) {
        float blur_px = max(p.extra.x * s, 0.0);
        float cov;
        if ((pflags & PRIM_FLAG_INSET_SHADOW) != 0u) {
            float cov_out = clamp(0.5 - d / aa, 0.0, 1.0);
            if (cov_out <= 0.0) {
                discard;
            }
            float2 in_half = max(float2(half_w, half_h) - spread_px, 0.0);
            float4 in_radii = max(radii - spread_px, 0.0);
            float2 offset_px = float2(p.extra.z, p.extra.w) * s;
            float d_in = (in_half.x > 0.0 && in_half.y > 0.0)
                ? sd_box(input.local_px - (center + offset_px), in_half, in_radii, corner_style)
                : max(half_w, half_h);
            cov = cov_out * eval_shadow_cov(-d_in, blur_px);
        } else {
            float hx = max(half_w + spread_px, 0.0);
            float hy = max(half_h + spread_px, 0.0);
            float4 s_radii = max(radii + spread_px, 0.0);
            float d_sh = sd_box(input.local_px - center, float2(hx, hy), s_radii, corner_style);
            cov = eval_shadow_cov(d_sh, blur_px);
        }
        if (cov <= 0.0) {
            discard;
        }
        return resolve_color(p) * (cov * clip_cov);
    }

    float cov_out = clamp(0.5 - d / aa, 0.0, 1.0);
    if (cov_out <= 0.0) {
        discard;
    }

    float2 local_dip = input.local_px / s;
    bool is_gradient = (pflags & PRIM_FLAG_GRADIENT) != 0u;
    float4 fill;
    if (is_gradient) {
        uint bid = prim_aux_id(p);
        if (bid > 0u && bid < brush_count) {
            fill = eval_brush(brushes[bid], local_dip);
            fill.rgb = apply_ign_dither(fill.rgb, fill.a, wpx);
        } else {
            fill = resolve_color(p);
        }
    } else {
        fill = resolve_color(p);
    }

    bool is_per_side = (pflags & PRIM_FLAG_PER_SIDE_BORDER) != 0u;
    bool is_hairline = (pflags & PRIM_FLAG_HAIRLINE) != 0u;
    float bt = 0.0, br = 0.0, bb = 0.0, bl = 0.0, border_w = 0.0;
    if (is_per_side) {
        bt = max(p.extra.x * s, 0.0);
        br = max(p.extra.y * s, 0.0);
        bb = max(p.extra.z * s, 0.0);
        bl = max(p.extra.w * s, 0.0);
        if (is_hairline) {
            if (p.extra.x > 0.0 && bt < 1.0) bt = 1.0;
            if (p.extra.y > 0.0 && br < 1.0) br = 1.0;
            if (p.extra.z > 0.0 && bb < 1.0) bb = 1.0;
            if (p.extra.w > 0.0 && bl < 1.0) bl = 1.0;
        }
    } else {
        border_w = max(p.extra.x * s, 0.0);
        if (is_hairline && p.extra.x > 0.0 && border_w < 1.0) {
            border_w = 1.0;
        }
    }
    bool has_border = is_per_side ? ((bt + br + bb + bl) > 0.0) : (border_w > 0.0);

    float4 out_col;
    if (has_border) {
        float4 border;
        if ((pflags & PRIM_FLAG_BORDER_GRADIENT) != 0u && prim_extra_param_id(p) > 0u && prim_extra_param_id(p) < brush_count) {
            border = eval_brush(brushes[prim_extra_param_id(p)], local_dip);
            border.rgb = apply_ign_dither(border.rgb, border.a, wpx);
        } else {
            border = resolve_extra_color(p);
        }
        float cov_in = 0.0;
        float w_border = 0.0;
        float fill_cov = 0.0;
        if (is_per_side) {
            float2 in_half = max(float2(half_w - (bl + br) * 0.5, half_h - (bt + bb) * 0.5), 0.0);
            if (in_half.x > 0.0 && in_half.y > 0.0) {
                float2 in_center = center + float2((bl - br) * 0.5, (bt - bb) * 0.5);
                float d_in = sd_per_side_inner_box(input.local_px - in_center, in_half, float2(half_w, half_h), radii, bt, br, bb, bl, corner_style);
                cov_in = clamp(0.5 - d_in / aa, 0.0, 1.0);
            }
            w_border = max(cov_out - cov_in, 0.0);
            fill_cov = cov_in;
        } else {
            cov_in = clamp(0.5 - (d + border_w) / aa, 0.0, 1.0);
            w_border = max(cov_out - cov_in, 0.0);
            uint substyle = prim_atlas_kind(p);
            if (substyle == BORDER_DOUBLE) {
                float bw3 = border_w * (1.0 / 3.0);
                float cov_out1 = clamp(0.5 - (d + bw3) / aa, 0.0, 1.0);
                float cov_in2 = clamp(0.5 - (d + 2.0 * bw3) / aa, 0.0, 1.0);
                w_border = max(cov_out - cov_out1, 0.0) + max(cov_in2 - cov_in, 0.0);
                fill_cov = clamp(cov_out - w_border, 0.0, 1.0);
            } else if (substyle == BORDER_DASHED || substyle == BORDER_DOTTED) {
                float s_arc = rect_perimeter_arc(input.local_px - center, half_w, half_h);
                float period = max(p.extra.y * s, border_w * 2.0);
                float u_arc = s_arc + p.extra.w * s;
                float cell_c = (floor(u_arc / period) + 0.5) * period;
                float dx = u_arc - cell_c;
                if (substyle == BORDER_DASHED) {
                    float dash_w = (p.extra.z > 0.0) ? min(p.extra.z * s, period) : (period * 0.55);
                    w_border *= clamp(0.5 - (abs(dx) - dash_w * 0.5) / aa, 0.0, 1.0);
                } else {
                    float r_dot = border_w * 0.5;
                    float dy = d + r_dot;
                    float dot_cov = clamp(0.5 - (length(float2(dx, dy)) - r_dot) / aa, 0.0, 1.0);
                    w_border = min(cov_out, dot_cov);
                }
                fill_cov = clamp(cov_out - w_border, 0.0, 1.0);
            } else {
                fill_cov = cov_in;
            }
        }
        float4 b = border * w_border;
        float f_w = max(cov_out - b.a, 0.0);
        out_col = b + fill * f_w;
    } else {
        out_col = fill * cov_out;
    }
    return out_col * clip_cov;
}

float4 ps_sdf(QuadOut input) : SV_Target {
    PrimitiveGPU p = prims[input.prim_id];
    LayerGPU layer = layers[prim_layer_id(p)];
    float s = (scale > 0.0) ? scale : 1.0;
    float2 wpx = input.position.xy + float2(pass_origin_x, pass_origin_y);

    float clip_cov = eval_layer_clip(layer, s, wpx) * layer.opacity;
    if (clip_cov <= 0.0) {
        discard;
    }

    float hx = p.bounds.z * 0.5 * s;
    float hy = p.bounds.w * 0.5 * s;
    float2 center = float2(p.bounds.x * s + hx, p.bounds.y * s + hy);

    if (prim_kind(p) == PRIM_KIND_SHADOW) {
        float blur_px = max(p.extra.x * s, 0.0);
        float spread_px = p.extra.y * s;
        float2 half_size = max(float2(hx, hy) + spread_px, 0.0);
        float4 s_radii = max(p.uv_or_radii * s + spread_px, 0.0);
        float d_sh = sd_rounded_box(input.local_px - center, half_size, s_radii);
        float cov = eval_shadow_cov(d_sh, blur_px);
        if (cov <= 0.0) {
            discard;
        }
        return resolve_color(p) * (cov * clip_cov);
    }

    float4 radii = p.uv_or_radii * s;
    float d = sd_rounded_box(input.local_px - center, float2(hx, hy), radii);
    float cov_out = clamp(0.5 - d, 0.0, 1.0);
    if (cov_out <= 0.0) {
        discard;
    }

    float4 fill = resolve_color(p);
    float border_w = max(p.extra.x * s, 0.0);
    if ((prim_flags(p) & PRIM_FLAG_HAIRLINE) != 0u && p.extra.x > 0.0 && border_w < 1.0) {
        border_w = 1.0;
    }

    float4 out_col;
    if (border_w > 0.0) {
        float4 border = resolve_extra_color(p);
        float cov_in = clamp(0.5 - (d + border_w), 0.0, 1.0);
        float w_border = max(cov_out - cov_in, 0.0);
        float4 b = border * w_border;
        float f_w = max(cov_out - b.a, 0.0);
        out_col = b + fill * f_w;
    } else {
        out_col = fill * cov_out;
    }
    return out_col * clip_cov;
}

float4 ps_sdf_rich(QuadOut input) : SV_Target {
    return eval_sdf_rich(input, prim_kind(prims[input.prim_id]) == PRIM_KIND_SHADOW);
}

float2 clamp_atlas_uv(float4 uv_rect, float2 norm_uv, uint tex_w, uint tex_h) {
    float su = uv_rect.x + norm_uv.x * uv_rect.z;
    float sv = uv_rect.y + norm_uv.y * uv_rect.w;
    float min_u = uv_rect.x + 0.5;
    float max_u = uv_rect.x + max(uv_rect.z - 0.5, 0.5);
    float min_v = uv_rect.y + 0.5;
    float max_v = uv_rect.y + max(uv_rect.w - 0.5, 0.5);
    return float2(
        clamp(su, min_u, max_u) / max(float(tex_w), 1.0),
        clamp(sv, min_v, max_v) / max(float(tex_h), 1.0)
    );
}

float4 ps_glyph_mask(QuadOut input) : SV_Target {
    PrimitiveGPU p = prims[input.prim_id];
    LayerGPU layer = layers[prim_layer_id(p)];
    float s = (scale > 0.0) ? scale : 1.0;

    float2 wpx = input.position.xy + float2(pass_origin_x, pass_origin_y);
    float clip_cov = eval_layer_clip(layer, s, wpx) * layer.opacity;
    if (clip_cov <= 0.0) {
        discard;
    }
    if (input.norm_uv.x < 0.0 || input.norm_uv.x >= 1.0 || input.norm_uv.y < 0.0 || input.norm_uv.y >= 1.0) {
        discard;
    }
    uint tw = 0, th = 0;
    tex0.GetDimensions(tw, th);
    float2 uv = clamp_atlas_uv(p.uv_or_radii, input.norm_uv, tw, th);
    float cov = tex0.SampleLevel(samp0, uv, 0.0).r;
    if (cov <= 0.0) {
        discard;
    }
    float4 ink = resolve_color(p);
    return ink * (cov * clip_cov);
}

float sd_quad_bezier(float2 pos, float2 A, float2 B, float2 C) {
    float2 a = B - A;
    float2 b = (C - B) - a;
    float2 c = a * 2.0;
    float2 d = A - pos;
    float bb = dot(b, b);
    float2 e = C - A;
    float ee = dot(e, e);
    float coord2 = max(dot(A, A), dot(C, C));
    if (bb <= max(ee * 1e-6, coord2 * 1e-11) || bb < 1e-12) {
        float t = (ee > 1e-12) ? clamp(dot(pos - A, e) / ee, 0.0, 1.0) : 0.0;
        return length((A + e * t) - pos);
    }
    float kk = 1.0 / bb;
    float kx = kk * dot(a, b);
    float ky = kk * (2.0 * dot(a, a) + dot(d, b)) / 3.0;
    float kz = kk * dot(d, a);
    float res = 0.0;
    float p = ky - kx * kx;
    float p3 = p * p * p;
    float q = kx * (2.0 * kx * kx - 3.0 * ky) + kz;
    float h = q * q + 4.0 * p3;
    if (h >= 0.0) {
        h = sqrt(h);
        float2 x = (float2(h, -h) - q) * 0.5;
        float2 uv = float2(signed_cbrt(x.x), signed_cbrt(x.y));
        float t = clamp(uv.x + uv.y - kx, 0.0, 1.0);
        float2 dp = d + (c + b * t) * t;
        res = dot(dp, dp);
    } else {
        float z = sqrt(-p);
        float v = acos(clamp(q / (p * z * 2.0), -1.0, 1.0)) / 3.0;
        float m = cos(v);
        float n = sin(v) * 1.732050808;
        float3 t = clamp(float3(m + m, -n - m, n - m) * z - kx, 0.0, 1.0);
        float2 qx = d + (c + b * t.x) * t.x;
        float2 qy = d + (c + b * t.y) * t.y;
        res = min(dot(qx, qx), dot(qy, qy));
    }
    return sqrt(res);
}

bool solve_quad_roots(float y0, float y1, float y2, uint mask, out float t1, out float t2) {
    float disc2 = y1 * y1 - y0 * y2;
    if (mask == 3u && disc2 <= 0.0) {
        t1 = 0.0;
        t2 = 0.0;
        return false;
    }
    float a = y0 - 2.0 * y1 + y2;
    float b = y0 - y1;
    float c = y0;
    float disc = sqrt(max(disc2, 0.0));
    if (b >= 0.0) {
        float denom = b + disc;
        t1 = (denom > 1e-20) ? clamp(c / denom, 0.0, 1.0) : 0.0;
        t2 = (abs(a) > 1e-20) ? clamp(denom / a, 0.0, 1.0) : t1;
    } else {
        float denom = b - disc;
        t2 = (denom < -1e-20) ? clamp(c / denom, 0.0, 1.0) : 0.0;
        t1 = (abs(a) > 1e-20) ? clamp(denom / a, 0.0, 1.0) : t2;
    }
    return true;
}

float eval_curve_fill(float2 q, float px_per_unit, bool even_odd, CurveShapeGPU shape) {
    uint h_count = shape.counts & 0xffu;
    uint v_count = (shape.counts >> 8u) & 0xffu;
    float4 bbox = shape.bbox;

    float inv_px = 1.0 / px_per_unit;
    float w_h = 0.0;
    float min_dh = 1e6;
    if (h_count > 0u && q.y >= bbox.y - 1e-4 && q.y <= bbox.w + 1e-4) {
        float span_y = max(bbox.w - bbox.y, 1e-6);
        int hb = clamp(int(floor((q.y - bbox.y) / span_y * float(h_count))), 0, int(h_count) - 1);
        CurveBandGPU band = curve_bands[shape.h_band_start + uint(hb)];
        for (uint i = 0u; i < band.count; i++) {
            CurveSegGPU s = curve_segs[curve_indices[band.start + i]];
            float2 p0 = s.p0 - q;
            float2 p1 = s.p1 - q;
            float2 p2 = s.p2 - q;
            if (max(p0.x, max(p1.x, p2.x)) < -inv_px) {
                break;
            }
            uint code = ((p0.y > 0.0) ? 1u : 0u) | ((p1.y > 0.0) ? 2u : 0u) | ((p2.y > 0.0) ? 4u : 0u);
            uint mask = (0x2E74u >> (code * 2u)) & 3u;
            if (mask == 0u) {
                continue;
            }
            if (min(p0.x, min(p1.x, p2.x)) >= inv_px) {
                if (mask == 1u) {
                    w_h -= 1.0;
                } else if (mask == 2u) {
                    w_h += 1.0;
                }
                continue;
            }
            float t1 = 0.0, t2 = 0.0;
            if (!solve_quad_roots(p0.y, p1.y, p2.y, mask, t1, t2)) {
                continue;
            }
            if ((mask & 1u) != 0u) {
                float x1 = (p0.x - 2.0 * p1.x + p2.x) * t1 * t1 - 2.0 * (p0.x - p1.x) * t1 + p0.x;
                w_h -= clamp(0.5 + x1 * px_per_unit, 0.0, 1.0);
                min_dh = min(min_dh, abs(x1) * px_per_unit);
            }
            if ((mask & 2u) != 0u) {
                float x2 = (p0.x - 2.0 * p1.x + p2.x) * t2 * t2 - 2.0 * (p0.x - p1.x) * t2 + p0.x;
                w_h += clamp(0.5 + x2 * px_per_unit, 0.0, 1.0);
                min_dh = min(min_dh, abs(x2) * px_per_unit);
            }
        }
    }

    float w_v = 0.0;
    float min_dv = 1e6;
    if (v_count > 0u && q.x >= bbox.x - 1e-4 && q.x <= bbox.z + 1e-4) {
        float span_x = max(bbox.z - bbox.x, 1e-6);
        int vb = clamp(int(floor((q.x - bbox.x) / span_x * float(v_count))), 0, int(v_count) - 1);
        CurveBandGPU band = curve_bands[shape.v_band_start + uint(vb)];
        for (uint i = 0u; i < band.count; i++) {
            CurveSegGPU s = curve_segs[curve_indices[band.start + i]];
            float2 p0 = s.p0 - q;
            float2 p1 = s.p1 - q;
            float2 p2 = s.p2 - q;
            if (max(p0.y, max(p1.y, p2.y)) < -inv_px) {
                break;
            }
            uint code = ((p0.x > 0.0) ? 1u : 0u) | ((p1.x > 0.0) ? 2u : 0u) | ((p2.x > 0.0) ? 4u : 0u);
            uint mask = (0x2E74u >> (code * 2u)) & 3u;
            if (mask == 0u) {
                continue;
            }
            if (min(p0.y, min(p1.y, p2.y)) >= inv_px) {
                if (mask == 1u) {
                    w_v -= 1.0;
                } else if (mask == 2u) {
                    w_v += 1.0;
                }
                continue;
            }
            float t1 = 0.0, t2 = 0.0;
            if (!solve_quad_roots(p0.x, p1.x, p2.x, mask, t1, t2)) {
                continue;
            }
            if ((mask & 1u) != 0u) {
                float y1 = (p0.y - 2.0 * p1.y + p2.y) * t1 * t1 - 2.0 * (p0.y - p1.y) * t1 + p0.y;
                w_v -= clamp(0.5 + y1 * px_per_unit, 0.0, 1.0);
                min_dv = min(min_dv, abs(y1) * px_per_unit);
            }
            if ((mask & 2u) != 0u) {
                float y2 = (p0.y - 2.0 * p1.y + p2.y) * t2 * t2 - 2.0 * (p0.y - p1.y) * t2 + p0.y;
                w_v += clamp(0.5 + y2 * px_per_unit, 0.0, 1.0);
                min_dv = min(min_dv, abs(y2) * px_per_unit);
            }
        }
    }

    float cov_h, cov_v;
    if (even_odd) {
        cov_h = 1.0 - abs(fmod(abs(w_h), 2.0) - 1.0);
        cov_v = 1.0 - abs(fmod(abs(w_v), 2.0) - 1.0);
    } else {
        cov_h = clamp(abs(w_h), 0.0, 1.0);
        cov_v = clamp(abs(w_v), 0.0, 1.0);
    }
    float wh = clamp(1.0 - max(min_dh - 0.5, 0.0), 0.0, 1.0) + 1e-4;
    float wv = clamp(1.0 - max(min_dv - 0.5, 0.0), 0.0, 1.0) + 1e-4;
    return (cov_h * wh + cov_v * wv) / (wh + wv);
}

float4 ps_curve(QuadOut input) : SV_Target {
    PrimitiveGPU p = prims[input.prim_id];
    LayerGPU layer = layers[prim_layer_id(p)];
    float s_scale = (scale > 0.0) ? scale : 1.0;
    float2 wpx = input.position.xy + float2(pass_origin_x, pass_origin_y);
    float clip_cov = eval_layer_clip(layer, s_scale, wpx);
    if (clip_cov <= 0.0) {
        discard;
    }

    float2 local_dip = input.local_px / s_scale;
    float2 d = local_dip - p.extra.xy;
    float2 q = float2(
        p.uv_or_radii.x * d.x + p.uv_or_radii.z * d.y,
        p.uv_or_radii.y * d.x + p.uv_or_radii.w * d.y
    );
    float layer_scale = 0.5 * (
        length(float2(layer.t0, layer.t1)) +
        length(float2(layer.t2, layer.t3))
    );
    float px_per_unit = max(s_scale * max(layer_scale, 1e-4) * max(p.extra.w, 1e-4), 1e-4);

    CurveShapeGPU shape = curve_shapes[prim_aux_id(p)];
    float cov = 0.0;
    uint mode = prim_atlas_kind(p);
    if (mode == 2u) {
        float half_stroke = p.extra.z;
        float pad = half_stroke + 1.5 / px_per_unit;
        float4 bbox = shape.bbox;
        if (q.x < bbox.x - pad || q.x > bbox.z + pad || q.y < bbox.y - pad || q.y > bbox.w + pad) {
            discard;
        }
        uint h_count = shape.counts & 0xffu;
        float min_d = 1e9;
        if (h_count > 0u) {
            float span_y = max(bbox.w - bbox.y, 1e-6);
            int b0 = clamp(int(floor((q.y - pad - bbox.y) / span_y * float(h_count))), 0, int(h_count) - 1);
            int b1 = clamp(int(floor((q.y + pad - bbox.y) / span_y * float(h_count))), 0, int(h_count) - 1);
            for (int b = b0; b <= b1; b++) {
                CurveBandGPU band = curve_bands[shape.h_band_start + uint(b)];
                for (uint i = 0u; i < band.count; i++) {
                    CurveSegGPU cs = curve_segs[curve_indices[band.start + i]];
                    float max_x = max(cs.p0.x, max(cs.p1.x, cs.p2.x));
                    if (max_x < q.x - pad) {
                        break;
                    }
                    float min_x = min(cs.p0.x, min(cs.p1.x, cs.p2.x));
                    if (min_x > q.x + pad) {
                        continue;
                    }
                    min_d = min(min_d, sd_quad_bezier(q, cs.p0, cs.p1, cs.p2));
                }
            }
        }
        cov = clamp(0.5 - (min_d - half_stroke) * px_per_unit, 0.0, 1.0);
    } else {
        float pad = 1.0 / px_per_unit;
        float4 bbox = shape.bbox;
        if (q.x < bbox.x - pad || q.x > bbox.z + pad || q.y < bbox.y - pad || q.y > bbox.w + pad) {
            discard;
        }
        cov = eval_curve_fill(q, px_per_unit, mode == 1u, shape);
    }

    if (cov <= 0.0) {
        discard;
    }

    float4 col = resolve_color(p);
    if ((prim_flags(p) & PRIM_FLAG_GRADIENT) != 0u) {
        uint bid = prim_extra_param_id(p);
        if (bid > 0u && bid < brush_count) {
            col = eval_brush(brushes[bid], local_dip);
        }
    }
    return col * (layer.opacity * cov * clip_cov);
}

float4 ps_glyph_color(QuadOut input) : SV_Target {
    PrimitiveGPU p = prims[input.prim_id];
    LayerGPU layer = layers[prim_layer_id(p)];
    float s = (scale > 0.0) ? scale : 1.0;

    float2 wpx = input.position.xy + float2(pass_origin_x, pass_origin_y);
    float clip_cov = eval_layer_clip(layer, s, wpx) * layer.opacity;
    if (clip_cov <= 0.0) {
        discard;
    }
    if (input.norm_uv.x < 0.0 || input.norm_uv.x >= 1.0 || input.norm_uv.y < 0.0 || input.norm_uv.y >= 1.0) {
        discard;
    }
    uint tw = 0, th = 0;
    tex0.GetDimensions(tw, th);
    float2 uv = clamp_atlas_uv(p.uv_or_radii, input.norm_uv, tw, th);
    float4 c = tex0.SampleLevel(samp0, uv, 0.0);
    if (c.a <= 0.0) {
        discard;
    }
    if (prim_param_id(p) != 0u || (prim_flags(p) & PRIM_FLAG_INLINE_COLOR) != 0u) {
        float4 tint = resolve_color(p);
        c *= tint;
    }
    if (c.a <= 0.0) {
        discard;
    }
    return c * clip_cov;
}

PSOutSubpixel ps_glyph_subpixel(QuadOut input) {
    PrimitiveGPU p = prims[input.prim_id];
    LayerGPU layer = layers[prim_layer_id(p)];
    float s = (scale > 0.0) ? scale : 1.0;

    float2 wpx = input.position.xy + float2(pass_origin_x, pass_origin_y);
    float clip_cov = eval_layer_clip(layer, s, wpx) * layer.opacity;
    if (clip_cov <= 0.0) {
        discard;
    }
    if (input.norm_uv.x < 0.0 || input.norm_uv.x >= 1.0 || input.norm_uv.y < 0.0 || input.norm_uv.y >= 1.0) {
        discard;
    }
    uint tw = 0, th = 0;
    tex0.GetDimensions(tw, th);
    float2 uv = clamp_atlas_uv(p.uv_or_radii, input.norm_uv, tw, th);
    float3 m = tex0.SampleLevel(samp0, uv, 0.0).rgb;
    float ma = max(m.r, max(m.g, m.b));
    if (ma <= 0.0) {
        discard;
    }
    float4 ink = resolve_color(p);
    PSOutSubpixel output;
    output.color = float4(ink.rgb * m, ink.a * ma) * clip_cov;
    output.mask  = float4(ink.a * m, ink.a * ma) * clip_cov;
    return output;
}

float4 ps_image(QuadOut input) : SV_Target {
    PrimitiveGPU p = prims[input.prim_id];
    LayerGPU layer = layers[prim_layer_id(p)];
    float s = (scale > 0.0) ? scale : 1.0;
    bool is_3d = (layer_flags(layer) & LAYER_FLAG_TRANSFORM_3D) != 0u;

    float iw = p.bounds.z * s;
    float ih = p.bounds.w * s;
    float hx = iw * 0.5;
    float hy = ih * 0.5;
    float2 center = float2(p.bounds.x * s + hx, p.bounds.y * s + hy);
    float4 radii = max(p.extra * s, 0.0);
    float max_rad = max(max(radii.x, radii.y), max(radii.z, radii.w));
    bool has_radii = max_rad > 0.0;
    uint img_corner = corner_style_from_prim(prim_flags(p));
    float2 img_p = input.local_px - center;
    float img_d = has_radii ? sd_box(img_p, float2(hx, hy), radii, img_corner) : 0.0;
    float2 dpdx = ddx(input.local_px);
    float2 dpdy = ddy(input.local_px);
    float edge_aa = (is_3d && has_radii) ? sd_box_aa(img_p, float2(hx, hy), radii, img_corner, img_d, dpdx, dpdy) : 1.0;

    float2 wpx = input.position.xy + float2(pass_origin_x, pass_origin_y);
    float clip_cov = eval_layer_clip(layer, s, wpx) * layer.opacity;
    if (clip_cov <= 0.0) {
        discard;
    }

    float edge_cov = 1.0;
    if (has_radii) {
        edge_cov = clamp(0.5 - img_d / edge_aa, 0.0, 1.0);
    } else if (input.norm_uv.x < 0.0 || input.norm_uv.x >= 1.0 || input.norm_uv.y < 0.0 || input.norm_uv.y >= 1.0) {
        edge_cov = 0.0;
    }
    if (edge_cov <= 0.0) {
        discard;
    }

    uint tw_u = 0, th_u = 0;
    tex0.GetDimensions(tw_u, th_u);
    float tw = float(tw_u);
    float th = float(th_u);
    float4 uv_rect = p.uv_or_radii;
    if (uv_rect.z <= 0.0 || uv_rect.w <= 0.0) {
        uv_rect = float4(0.0, 0.0, tw, th);
    } else if ((prim_flags(p) & PRIM_FLAG_NORMALIZED_UV) != 0u ||
               (uv_rect.x >= 0.0 && uv_rect.y >= 0.0 &&
                uv_rect.x + uv_rect.z <= 1.0001 && uv_rect.y + uv_rect.w <= 1.0001 &&
                (tw > 1.0 || th > 1.0))) {
        uv_rect = float4(uv_rect.x * tw, uv_rect.y * th, uv_rect.z * tw, uv_rect.w * th);
    }
    float2 uv = clamp_atlas_uv(uv_rect, input.norm_uv, tw_u, th_u);
    float4 sample_col;
    if ((prim_flags(p) & PRIM_FLAG_FILTER_NEAREST) != 0u) {
        sample_col = tex0.SampleLevel(samp_point, uv, 0.0);
    } else {
        sample_col = tex0.SampleLevel(samp0, uv, 0.0);
    }
    if (image_is_a8 != 0u) {
        float a = sample_col.r;
        sample_col = float4(a, a, a, a);
    }

    float4 tint = float4(1.0, 1.0, 1.0, 1.0);
    if (prim_param_id(p) != 0u || (prim_flags(p) & PRIM_FLAG_INLINE_COLOR) != 0u) {
        tint = resolve_color(p);
    }
    return sample_col * tint * (edge_cov * clip_cov);
}

float4 ps_image_ycbcr(QuadOut input) : SV_Target {
    PrimitiveGPU p = prims[input.prim_id];
    LayerGPU layer = layers[prim_layer_id(p)];
    float s = (scale > 0.0) ? scale : 1.0;
    bool is_3d = (layer_flags(layer) & LAYER_FLAG_TRANSFORM_3D) != 0u;

    float iw = p.bounds.z * s;
    float ih = p.bounds.w * s;
    float hx = iw * 0.5;
    float hy = ih * 0.5;
    float2 center = float2(p.bounds.x * s + hx, p.bounds.y * s + hy);
    float4 radii = max(p.extra * s, 0.0);
    float max_rad = max(max(radii.x, radii.y), max(radii.z, radii.w));
    bool has_radii = max_rad > 0.0;
    uint img_corner = corner_style_from_prim(prim_flags(p));
    float2 img_p = input.local_px - center;
    float img_d = has_radii ? sd_box(img_p, float2(hx, hy), radii, img_corner) : 0.0;
    float2 dpdx = ddx(input.local_px);
    float2 dpdy = ddy(input.local_px);
    float edge_aa = (is_3d && has_radii) ? sd_box_aa(img_p, float2(hx, hy), radii, img_corner, img_d, dpdx, dpdy) : 1.0;

    float2 wpx = input.position.xy + float2(pass_origin_x, pass_origin_y);
    float clip_cov = eval_layer_clip(layer, s, wpx) * layer.opacity;
    if (clip_cov <= 0.0) {
        discard;
    }

    float edge_cov = 1.0;
    if (has_radii) {
        edge_cov = clamp(0.5 - img_d / edge_aa, 0.0, 1.0);
    } else if (input.norm_uv.x < 0.0 || input.norm_uv.x >= 1.0 || input.norm_uv.y < 0.0 || input.norm_uv.y >= 1.0) {
        edge_cov = 0.0;
    }
    if (edge_cov <= 0.0) {
        discard;
    }

    uint tw_u = 0, th_u = 0;
    tex0.GetDimensions(tw_u, th_u);
    uint uvw_u = 0, uvh_u = 0;
    tex_uv.GetDimensions(uvw_u, uvh_u);
    float tw = float(tw_u);
    float th = float(th_u);
    float4 uv_rect = p.uv_or_radii;
    if (uv_rect.z <= 0.0 || uv_rect.w <= 0.0) {
        uv_rect = float4(0.0, 0.0, tw, th);
    } else if ((prim_flags(p) & PRIM_FLAG_NORMALIZED_UV) != 0u ||
               (uv_rect.x >= 0.0 && uv_rect.y >= 0.0 &&
                uv_rect.x + uv_rect.z <= 1.0001 && uv_rect.y + uv_rect.w <= 1.0001 &&
                (tw > 1.0 || th > 1.0))) {
        uv_rect = float4(uv_rect.x * tw, uv_rect.y * th, uv_rect.z * tw, uv_rect.w * th);
    }
    float2 uvY = clamp_atlas_uv(uv_rect, input.norm_uv, tw_u, th_u);
    float2 uvScale = float2(float(uvw_u) / max(tw, 1.0), float(uvh_u) / max(th, 1.0));
    float2 uvUV = clamp_atlas_uv(uv_rect * float4(uvScale, uvScale), input.norm_uv, uvw_u, uvh_u);

    float y_val;
    float2 uv_samp;
    if ((prim_flags(p) & PRIM_FLAG_FILTER_NEAREST) != 0u) {
        y_val = tex0.SampleLevel(samp_point, uvY, 0.0).r;
        uv_samp = tex_uv.SampleLevel(samp_point, uvUV, 0.0).rg;
    } else {
        y_val = tex0.SampleLevel(samp0, uvY, 0.0).r;
        uv_samp = tex_uv.SampleLevel(samp0, uvUV, 0.0).rg;
    }

    uint cfg = image_is_a8;
    uint cs = cfg & 3u;
    bool full = (cfg & 4u) != 0u;
    float y, cb, cr;
    if (full) {
        y = y_val;
        cb = uv_samp.x - 0.5;
        cr = uv_samp.y - 0.5;
    } else {
        y = clamp((y_val - 16.0 / 255.0) * (255.0 / 219.0), 0.0, 1.0);
        cb = (uv_samp.x - 128.0 / 255.0) * (255.0 / 224.0);
        cr = (uv_samp.y - 128.0 / 255.0) * (255.0 / 224.0);
    }
    float r, g, b;
    if (cs == 1u) { // BT.601
        r = y + 1.402 * cr;
        g = y - 0.34413629 * cb - 0.71413629 * cr;
        b = y + 1.772 * cb;
    } else if (cs == 2u) { // BT.2020
        r = y + 1.4746 * cr;
        g = y - 0.16455313 * cb - 0.57135313 * cr;
        b = y + 1.8814 * cb;
    } else { // BT.709
        r = y + 1.5748 * cr;
        g = y - 0.18732427 * cb - 0.46812427 * cr;
        b = y + 1.8556 * cb;
    }
    float4 sample_col = float4(clamp(float3(r, g, b), 0.0, 1.0), 1.0);

    float4 tint = float4(1.0, 1.0, 1.0, 1.0);
    if (prim_param_id(p) != 0u || (prim_flags(p) & PRIM_FLAG_INLINE_COLOR) != 0u) {
        tint = resolve_color(p);
    }
    return sample_col * tint * (edge_cov * clip_cov);
}

float4 ps_clip_mask(QuadOut input) : SV_Target {
    PrimitiveGPU p = prims[input.prim_id];
    LayerGPU layer = layers[prim_layer_id(p)];
    float s = (scale > 0.0) ? scale : 1.0;

    float2 wpx = input.position.xy + float2(pass_origin_x, pass_origin_y);
    float clip_cov = eval_layer_clip(layer, s, wpx) * layer.opacity;
    if (clip_cov <= 0.0) {
        discard;
    }
    if (input.norm_uv.x < 0.0 || input.norm_uv.x >= 1.0 || input.norm_uv.y < 0.0 || input.norm_uv.y >= 1.0) {
        discard;
    }
    uint tw = 0, th = 0;
    tex0.GetDimensions(tw, th);
    float2 uv = clamp_atlas_uv(p.uv_or_radii, input.norm_uv, tw, th);
    float cov = tex0.SampleLevel(samp0, uv, 0.0).r;
    if (cov <= 0.0) {
        discard;
    }
    float4 ink = float4(1.0, 1.0, 1.0, 1.0);
    if (prim_param_id(p) != 0u || (prim_flags(p) & PRIM_FLAG_INLINE_COLOR) != 0u) {
        ink = resolve_color(p);
    }
    return ink * (cov * clip_cov);
}

float sd_quad_bezier(float2 pos, float2 A, float2 B, float2 C) {
    float2 a = B - A;
    float2 b = (C - B) - a;
    float2 c = a * 2.0;
    float2 d = A - pos;
    float bb = dot(b, b);
    float2 e = C - A;
    float ee = dot(e, e);
    float coord2 = max(dot(A, A), dot(C, C));
    if (bb <= max(ee * 1e-6, coord2 * 1e-11) || bb < 1e-12) {
        float t = (ee > 1e-12) ? clamp(dot(pos - A, e) / ee, 0.0, 1.0) : 0.0;
        return length((A + e * t) - pos);
    }
    float kk = 1.0 / bb;
    float kx = kk * dot(a, b);
    float ky = kk * (2.0 * dot(a, a) + dot(d, b)) / 3.0;
    float kz = kk * dot(d, a);
    float res = 0.0;
    float p = ky - kx * kx;
    float p3 = p * p * p;
    float q = kx * (2.0 * kx * kx - 3.0 * ky) + kz;
    float h = q * q + 4.0 * p3;
    if (h >= 0.0) {
        h = sqrt(h);
        float2 x = (float2(h, -h) - q) * 0.5;
        float2 uv = float2(signed_cbrt(x.x), signed_cbrt(x.y));
        float t = clamp(uv.x + uv.y - kx, 0.0, 1.0);
        float2 dp = d + (c + b * t) * t;
        res = dot(dp, dp);
    } else {
        float z = sqrt(-p);
        float v = acos(clamp(q / (p * z * 2.0), -1.0, 1.0)) / 3.0;
        float m = cos(v);
        float n = sin(v) * 1.732050808;
        float3 t = clamp(float3(m + m, -n - m, n - m) * z - kx, 0.0, 1.0);
        float2 qx = d + (c + b * t.x) * t.x;
        float2 qy = d + (c + b * t.y) * t.y;
        res = min(dot(qx, qx), dot(qy, qy));
    }
    return sqrt(res);
}

bool solve_quad_roots(float y0, float y1, float y2, uint mask, out float t1, out float t2) {
    float disc2 = y1 * y1 - y0 * y2;
    if (mask == 3u && disc2 <= 0.0) {
        t1 = 0.0;
        t2 = 0.0;
        return false;
    }
    float a = y0 - 2.0 * y1 + y2;
    float b = y0 - y1;
    float c = y0;
    float disc = sqrt(max(disc2, 0.0));
    if (b >= 0.0) {
        float denom = b + disc;
        t1 = (denom > 1e-20) ? clamp(c / denom, 0.0, 1.0) : 0.0;
        t2 = (abs(a) > 1e-20) ? clamp(denom / a, 0.0, 1.0) : t1;
    } else {
        float denom = b - disc;
        t2 = (denom < -1e-20) ? clamp(c / denom, 0.0, 1.0) : 0.0;
        t1 = (abs(a) > 1e-20) ? clamp(denom / a, 0.0, 1.0) : t2;
    }
    return true;
}

float eval_curve_fill(float2 q, float px_per_unit, bool even_odd, CurveShapeGPU shape) {
    uint h_count = shape.counts & 0xffu;
    uint v_count = (shape.counts >> 8u) & 0xffu;
    float4 bbox = shape.bbox;

    float inv_px = 1.0 / px_per_unit;
    float w_h = 0.0;
    float min_dh = 1e6;
    if (h_count > 0u && q.y >= bbox.y - 1e-4 && q.y <= bbox.w + 1e-4) {
        float span_y = max(bbox.w - bbox.y, 1e-6);
        int hb = clamp(int(floor((q.y - bbox.y) / span_y * float(h_count))), 0, int(h_count) - 1);
        CurveBandGPU band = curve_bands[shape.h_band_start + uint(hb)];
        for (uint i = 0u; i < band.count; i++) {
            CurveSegGPU s = curve_segs[curve_indices[band.start + i]];
            float2 p0 = s.p0 - q;
            float2 p1 = s.p1 - q;
            float2 p2 = s.p2 - q;
            if (max(p0.x, max(p1.x, p2.x)) < -inv_px) {
                break;
            }
            uint code = ((p0.y > 0.0) ? 1u : 0u) | ((p1.y > 0.0) ? 2u : 0u) | ((p2.y > 0.0) ? 4u : 0u);
            uint mask = (0x2E74u >> (code * 2u)) & 3u;
            if (mask == 0u) {
                continue;
            }
            if (min(p0.x, min(p1.x, p2.x)) >= inv_px) {
                if (mask == 1u) {
                    w_h -= 1.0;
                } else if (mask == 2u) {
                    w_h += 1.0;
                }
                continue;
            }
            float t1 = 0.0, t2 = 0.0;
            if (!solve_quad_roots(p0.y, p1.y, p2.y, mask, t1, t2)) {
                continue;
            }
            if ((mask & 1u) != 0u) {
                float x1 = (p0.x - 2.0 * p1.x + p2.x) * t1 * t1 - 2.0 * (p0.x - p1.x) * t1 + p0.x;
                w_h -= clamp(0.5 + x1 * px_per_unit, 0.0, 1.0);
                min_dh = min(min_dh, abs(x1) * px_per_unit);
            }
            if ((mask & 2u) != 0u) {
                float x2 = (p0.x - 2.0 * p1.x + p2.x) * t2 * t2 - 2.0 * (p0.x - p1.x) * t2 + p0.x;
                w_h += clamp(0.5 + x2 * px_per_unit, 0.0, 1.0);
                min_dh = min(min_dh, abs(x2) * px_per_unit);
            }
        }
    }

    float w_v = 0.0;
    float min_dv = 1e6;
    if (v_count > 0u && q.x >= bbox.x - 1e-4 && q.x <= bbox.z + 1e-4) {
        float span_x = max(bbox.z - bbox.x, 1e-6);
        int vb = clamp(int(floor((q.x - bbox.x) / span_x * float(v_count))), 0, int(v_count) - 1);
        CurveBandGPU band = curve_bands[shape.v_band_start + uint(vb)];
        for (uint i = 0u; i < band.count; i++) {
            CurveSegGPU s = curve_segs[curve_indices[band.start + i]];
            float2 p0 = s.p0 - q;
            float2 p1 = s.p1 - q;
            float2 p2 = s.p2 - q;
            if (max(p0.y, max(p1.y, p2.y)) < -inv_px) {
                break;
            }
            uint code = ((p0.x > 0.0) ? 1u : 0u) | ((p1.x > 0.0) ? 2u : 0u) | ((p2.x > 0.0) ? 4u : 0u);
            uint mask = (0x2E74u >> (code * 2u)) & 3u;
            if (mask == 0u) {
                continue;
            }
            if (min(p0.y, min(p1.y, p2.y)) >= inv_px) {
                if (mask == 1u) {
                    w_v -= 1.0;
                } else if (mask == 2u) {
                    w_v += 1.0;
                }
                continue;
            }
            float t1 = 0.0, t2 = 0.0;
            if (!solve_quad_roots(p0.x, p1.x, p2.x, mask, t1, t2)) {
                continue;
            }
            if ((mask & 1u) != 0u) {
                float y1 = (p0.y - 2.0 * p1.y + p2.y) * t1 * t1 - 2.0 * (p0.y - p1.y) * t1 + p0.y;
                w_v -= clamp(0.5 + y1 * px_per_unit, 0.0, 1.0);
                min_dv = min(min_dv, abs(y1) * px_per_unit);
            }
            if ((mask & 2u) != 0u) {
                float y2 = (p0.y - 2.0 * p1.y + p2.y) * t2 * t2 - 2.0 * (p0.y - p1.y) * t2 + p0.y;
                w_v += clamp(0.5 + y2 * px_per_unit, 0.0, 1.0);
                min_dv = min(min_dv, abs(y2) * px_per_unit);
            }
        }
    }

    float cov_h, cov_v;
    if (even_odd) {
        cov_h = 1.0 - abs(fmod(abs(w_h), 2.0) - 1.0);
        cov_v = 1.0 - abs(fmod(abs(w_v), 2.0) - 1.0);
    } else {
        cov_h = clamp(abs(w_h), 0.0, 1.0);
        cov_v = clamp(abs(w_v), 0.0, 1.0);
    }
    float wh = clamp(1.0 - max(min_dh - 0.5, 0.0), 0.0, 1.0) + 1e-4;
    float wv = clamp(1.0 - max(min_dv - 0.5, 0.0), 0.0, 1.0) + 1e-4;
    return (cov_h * wh + cov_v * wv) / (wh + wv);
}

float4 ps_curve(QuadOut input) : SV_Target {
    PrimitiveGPU p = prims[input.prim_id];
    LayerGPU layer = layers[prim_layer_id(p)];
    float s_scale = (scale > 0.0) ? scale : 1.0;
    float2 wpx = input.position.xy + float2(pass_origin_x, pass_origin_y);
    float clip_cov = eval_layer_clip(layer, s_scale, wpx);
    if (clip_cov <= 0.0) {
        discard;
    }

    float2 local_dip = input.local_px / s_scale;
    float2 d = local_dip - p.extra.xy;
    float2 q = float2(
        p.uv_or_radii.x * d.x + p.uv_or_radii.z * d.y,
        p.uv_or_radii.y * d.x + p.uv_or_radii.w * d.y
    );
    float layer_scale = 0.5 * (
        length(float2(layer.t0, layer.t1)) +
        length(float2(layer.t2, layer.t3))
    );
    float px_per_unit = max(s_scale * max(layer_scale, 1e-4) * max(p.extra.w, 1e-4), 1e-4);

    CurveShapeGPU shape = curve_shapes[prim_aux_id(p)];
    float cov = 0.0;
    uint mode = prim_atlas_kind(p);
    if (mode == 2u) {
        float half_stroke = p.extra.z;
        float pad = half_stroke + 1.5 / px_per_unit;
        float4 bbox = shape.bbox;
        if (q.x < bbox.x - pad || q.x > bbox.z + pad || q.y < bbox.y - pad || q.y > bbox.w + pad) {
            discard;
        }
        uint h_count = shape.counts & 0xffu;
        float min_d = 1e9;
        if (h_count > 0u) {
            float span_y = max(bbox.w - bbox.y, 1e-6);
            int b0 = clamp(int(floor((q.y - pad - bbox.y) / span_y * float(h_count))), 0, int(h_count) - 1);
            int b1 = clamp(int(floor((q.y + pad - bbox.y) / span_y * float(h_count))), 0, int(h_count) - 1);
            for (int b = b0; b <= b1; b++) {
                CurveBandGPU band = curve_bands[shape.h_band_start + uint(b)];
                for (uint i = 0u; i < band.count; i++) {
                    CurveSegGPU cs = curve_segs[curve_indices[band.start + i]];
                    float max_x = max(cs.p0.x, max(cs.p1.x, cs.p2.x));
                    if (max_x < q.x - pad) {
                        break;
                    }
                    float min_x = min(cs.p0.x, min(cs.p1.x, cs.p2.x));
                    if (min_x > q.x + pad) {
                        continue;
                    }
                    min_d = min(min_d, sd_quad_bezier(q, cs.p0, cs.p1, cs.p2));
                }
            }
        }
        cov = clamp(0.5 - (min_d - half_stroke) * px_per_unit, 0.0, 1.0);
    } else {
        float pad = 1.0 / px_per_unit;
        float4 bbox = shape.bbox;
        if (q.x < bbox.x - pad || q.x > bbox.z + pad || q.y < bbox.y - pad || q.y > bbox.w + pad) {
            discard;
        }
        cov = eval_curve_fill(q, px_per_unit, mode == 1u, shape);
    }

    if (cov <= 0.0) {
        discard;
    }

    float4 col = resolve_color(p);
    if ((prim_flags(p) & PRIM_FLAG_GRADIENT) != 0u) {
        uint bid = prim_extra_param_id(p);
        if (bid > 0u && bid < brush_count) {
            col = eval_brush(brushes[bid], local_dip);
        }
    }
    return col * (layer.opacity * cov * clip_cov);
}

FullscreenOut vs_fullscreen(uint vid : SV_VertexID) {
    float2 p = kFullscreenPos[vid % 3u];
    FullscreenOut output;
    output.position = float4(p, 0.0, 1.0);
    output.uv = float2((p.x + 1.0) * 0.5, 1.0 - (p.y + 1.0) * 0.5);
    return output;
}

// B5 Dual-Kawase downsample blur tap pattern with ROI UV clamping.
float4 ps_blur_downsample(FullscreenOut input) : SV_Target {
    float2 hp = float2(blur_texel_x, blur_texel_y);
    float2 uv_min = float2(0.0, 0.0);
    float2 uv_max = float2(1.0, 1.0);
    if (blur_bounds_px.z > 0.0 && blur_bounds_px.w > 0.0) {
        uv_min = blur_bounds_px.xy;
        uv_max = blur_bounds_px.zw;
    }
    float4 sum = tex0.SampleLevel(samp0, clamp(input.uv, uv_min, uv_max), 0.0) * 4.0;
    sum += tex0.SampleLevel(samp0, clamp(input.uv - hp, uv_min, uv_max), 0.0);
    sum += tex0.SampleLevel(samp0, clamp(input.uv + hp, uv_min, uv_max), 0.0);
    sum += tex0.SampleLevel(samp0, clamp(input.uv + float2(hp.x, -hp.y), uv_min, uv_max), 0.0);
    sum += tex0.SampleLevel(samp0, clamp(input.uv + float2(-hp.x, hp.y), uv_min, uv_max), 0.0);
    return sum * 0.125;
}

// B5 Dual-Kawase upsample tent filter with ROI UV clamping.
float4 ps_blur_upsample(FullscreenOut input) : SV_Target {
    float2 hp = float2(blur_texel_x, blur_texel_y);
    float2 uv_min = float2(0.0, 0.0);
    float2 uv_max = float2(1.0, 1.0);
    if (blur_bounds_px.z > 0.0 && blur_bounds_px.w > 0.0) {
        uv_min = blur_bounds_px.xy;
        uv_max = blur_bounds_px.zw;
    }
    float4 sum = float4(0.0, 0.0, 0.0, 0.0);
    sum += tex0.SampleLevel(samp0, clamp(input.uv + float2(-hp.x * 2.0, 0.0), uv_min, uv_max), 0.0);
    sum += tex0.SampleLevel(samp0, clamp(input.uv + float2(-hp.x, hp.y), uv_min, uv_max), 0.0) * 2.0;
    sum += tex0.SampleLevel(samp0, clamp(input.uv + float2(0.0, hp.y * 2.0), uv_min, uv_max), 0.0);
    sum += tex0.SampleLevel(samp0, clamp(input.uv + float2(hp.x, hp.y), uv_min, uv_max), 0.0) * 2.0;
    sum += tex0.SampleLevel(samp0, clamp(input.uv + float2(hp.x * 2.0, 0.0), uv_min, uv_max), 0.0);
    sum += tex0.SampleLevel(samp0, clamp(input.uv + float2(hp.x, -hp.y), uv_min, uv_max), 0.0) * 2.0;
    sum += tex0.SampleLevel(samp0, clamp(input.uv + float2(0.0, -hp.y * 2.0), uv_min, uv_max), 0.0);
    sum += tex0.SampleLevel(samp0, clamp(input.uv + float2(-hp.x, -hp.y), uv_min, uv_max), 0.0) * 2.0;
    return sum * (1.0 / 12.0);
}

float eval_progressive_weight(float2 local_px, float4 bounds_px, float dir_x, float dir_y, float start_frac) {
    if (bounds_px.z <= 0.0 || bounds_px.w <= 0.0) {
        return 1.0;
    }
    float dlen = length(float2(dir_x, dir_y));
    if (dlen <= 1e-6) {
        return 1.0;
    }
    float2 nd = float2(dir_x, dir_y) / dlen;
    float span = abs(nd.x) + abs(nd.y);
    if (span <= 1e-6) {
        return 1.0;
    }
    float2 u = (local_px - bounds_px.xy) / bounds_px.zw - 0.5;
    float p_norm = clamp(dot(u, nd) / span + 0.5, 0.0, 1.0);
    if (start_frac >= 1.0) {
        return (p_norm >= 1.0) ? 1.0 : 0.0;
    }
    if (start_frac <= 0.0) {
        return p_norm;
    }
    return saturate((p_norm - start_frac) / (1.0 - start_frac));
}

float eval_mask_cov(float4 m, uint mask_mode) {
    if (mask_mode == MASK_ALPHA) {
        return saturate(m.a);
    }
    if (mask_mode == MASK_LUMINANCE) {
        if (m.a <= 1e-6) {
            return 0.0;
        }
        float3 u = clamp(m.rgb / m.a, 0.0, 1.0);
        return saturate((0.2126 * u.r + 0.7152 * u.g + 0.0722 * u.b) * m.a);
    }
    if (mask_mode == MASK_INVERTED_ALPHA) {
        return saturate(1.0 - m.a);
    }
    return 1.0;
}

float lum_c(float3 c) {
    return 0.3 * c.r + 0.59 * c.g + 0.11 * c.b;
}

float3 clip_color(float3 c) {
    float l = lum_c(c);
    float mn = min(c.r, min(c.g, c.b));
    float mx = max(c.r, max(c.g, c.b));
    if (mn < 0.0 && l > mn) {
        c = l + ((c - l) * l) / max(l - mn, 1e-6);
    }
    if (mx > 1.0 && mx > l) {
        c = l + ((c - l) * (1.0 - l)) / max(mx - l, 1e-6);
    }
    return clamp(c, 0.0, 1.0);
}

float3 set_lum(float3 c, float l) {
    float d = l - lum_c(c);
    return clip_color(c + d);
}

float sat_c(float3 c) {
    return max(c.r, max(c.g, c.b)) - min(c.r, min(c.g, c.b));
}

float3 set_sat(float3 c, float s) {
    float mn = min(c.r, min(c.g, c.b));
    float mx = max(c.r, max(c.g, c.b));
    if (mx <= mn) {
        return float3(0.0, 0.0, 0.0);
    }
    return ((c - mn) * s) / (mx - mn);
}

float3 soft_light_c(float3 b, float3 s) {
    float3 d = (b <= 0.25)
        ? (((16.0 * b - 12.0) * b + 4.0) * b)
        : sqrt(max(b, 0.0));
    float3 lo = b - (1.0 - 2.0 * s) * b * (1.0 - b);
    float3 hi = b + (2.0 * s - 1.0) * (d - b);
    return lerp(lo, hi, step(0.5, s));
}

float4 eval_blend_mode(float4 src, float4 dst, uint mode) {
    float as = clamp(src.a, 0.0, 1.0);
    float ab = clamp(dst.a, 0.0, 1.0);
    if (mode == BLEND_PLUS || mode == BLEND_PLUS_LIGHTER) {
        return clamp(src + dst, 0.0, 1.0);
    }
    if (mode == BLEND_SRC_IN) {
        return clamp(src * ab, 0.0, 1.0);
    }
    if (mode == BLEND_DST_IN) {
        return clamp(dst * as, 0.0, 1.0);
    }
    if (mode == BLEND_SRC_OUT) {
        return clamp(src * (1.0 - ab), 0.0, 1.0);
    }
    float3 cb = (ab > 1e-6) ? clamp(dst.rgb / ab, 0.0, 1.0) : float3(0.0, 0.0, 0.0);
    float3 cs = (as > 1e-6) ? clamp(src.rgb / as, 0.0, 1.0) : float3(0.0, 0.0, 0.0);
    float3 b = cs;
    if (mode == BLEND_MULTIPLY) {
        b = cb * cs;
    } else if (mode == BLEND_SCREEN) {
        b = cb + cs - cb * cs;
    } else if (mode == BLEND_OVERLAY) {
        float3 lo = 2.0 * cb * cs;
        float3 hi = 1.0 - 2.0 * (1.0 - cb) * (1.0 - cs);
        b = lerp(lo, hi, step(0.5, cb));
    } else if (mode == BLEND_DARKEN) {
        b = min(cb, cs);
    } else if (mode == BLEND_LIGHTEN) {
        b = max(cb, cs);
    } else if (mode == BLEND_COLOR_DODGE) {
        float3 c_safe = min(cb / max(1.0 - cs, 1e-5), 1.0);
        b = (cb <= 0.0) ? float3(0.0, 0.0, 0.0) : ((cs >= 1.0) ? float3(1.0, 1.0, 1.0) : c_safe);
        if (cb.r <= 0.0) b.r = 0.0; else if (cs.r >= 1.0) b.r = 1.0; else b.r = c_safe.r;
        if (cb.g <= 0.0) b.g = 0.0; else if (cs.g >= 1.0) b.g = 1.0; else b.g = c_safe.g;
        if (cb.b <= 0.0) b.b = 0.0; else if (cs.b >= 1.0) b.b = 1.0; else b.b = c_safe.b;
    } else if (mode == BLEND_COLOR_BURN) {
        float3 c_safe = 1.0 - min((1.0 - cb) / max(cs, 1e-5), 1.0);
        if (cb.r >= 1.0) b.r = 1.0; else if (cs.r <= 0.0) b.r = 0.0; else b.r = c_safe.r;
        if (cb.g >= 1.0) b.g = 1.0; else if (cs.g <= 0.0) b.g = 0.0; else b.g = c_safe.g;
        if (cb.b >= 1.0) b.b = 1.0; else if (cs.b <= 0.0) b.b = 0.0; else b.b = c_safe.b;
    } else if (mode == BLEND_HARD_LIGHT) {
        float3 lo = 2.0 * cb * cs;
        float3 hi = 1.0 - 2.0 * (1.0 - cb) * (1.0 - cs);
        b = lerp(lo, hi, step(0.5, cs));
    } else if (mode == BLEND_SOFT_LIGHT) {
        b = soft_light_c(cb, cs);
    } else if (mode == BLEND_DIFFERENCE) {
        b = abs(cb - cs);
    } else if (mode == BLEND_EXCLUSION) {
        b = cb + cs - 2.0 * cb * cs;
    } else if (mode == BLEND_HUE) {
        b = set_lum(set_sat(cs, sat_c(cb)), lum_c(cb));
    } else if (mode == BLEND_SATURATION) {
        b = set_lum(set_sat(cb, sat_c(cs)), lum_c(cb));
    } else if (mode == BLEND_COLOR) {
        b = set_lum(cs, lum_c(cb));
    } else if (mode == BLEND_LUMINOSITY) {
        b = set_lum(cb, lum_c(cs));
    }
    float3 out_rgb = (1.0 - as) * dst.rgb + (1.0 - ab) * src.rgb + as * ab * b;
    float out_a = as + ab - as * ab;
    return clamp(float4(out_rgb, out_a), 0.0, 1.0);
}

PSOutSubpixel ps_backdrop_composite(FullscreenOut input) {
    float2 px = input.position.xy + float2(pass_origin_x, pass_origin_y);
    LayerGPU layer = layers[blur_layer_id];
    uint lflags = layer_flags(layer);
    bool is_3d = (lflags & LAYER_FLAG_TRANSFORM_3D) != 0u && xform3d_count > 0u;
    float2 local_px = px;
    bool ok_3d = true;
    float s = max(blur_scale, 1e-6);
    if (is_3d) {
        uint xidx = uint(layer.t0);
        if (xidx < xform3d_count) {
            Transform3DGPU xf = xforms3d[xidx];
            float2 wdip = px / s;
            float hx = xf.inv_h0.x * wdip.x + xf.inv_h0.y * wdip.y + xf.inv_h0.z;
            float hy = xf.inv_h1.x * wdip.x + xf.inv_h1.y * wdip.y + xf.inv_h1.z;
            float hw = xf.inv_h2.x * wdip.x + xf.inv_h2.y * wdip.y + xf.inv_h2.z;
            if (xf.meta.y == 0.0 || hw <= 1e-9 || ((lflags & LAYER_FLAG_BACKFACE_CULL) != 0u && xf.meta.x <= 0.0)) {
                ok_3d = false;
            } else {
                local_px = float2(hx / hw, hy / hw) * s;
            }
        } else {
            ok_3d = false;
        }
    } else {
        float det = layer.t0 * layer.t3 - layer.t1 * layer.t2;
        if (abs(det) > 1e-12) {
            float2 world_dip = px / s;
            float dx = world_dip.x - layer.t4;
            float dy = world_dip.y - layer.t5;
            float inv_det = 1.0 / det;
            local_px = float2(
                ( layer.t3 * dx - layer.t2 * dy) * inv_det,
                (-layer.t1 * dx + layer.t0 * dy) * inv_det
            ) * s;
        }
    }
    float2 half_size = blur_bounds_px.zw * 0.5;
    float2 center = blur_bounds_px.xy + half_size;
    uint blur_corner = corner_style_from_blur(blur_flags);
    float2 blur_p = local_px - center;
    float d_blur = sd_box(blur_p, half_size, blur_radii_px, blur_corner);
    float2 dpdx = ddx(local_px);
    float2 dpdy = ddy(local_px);
    float blur_aa = is_3d ? sd_box_aa(blur_p, half_size, blur_radii_px, blur_corner, d_blur, dpdx, dpdy) : 1.0;

    float clip_cov = eval_layer_clip(layer, blur_scale, px);
    if (!ok_3d || clip_cov <= 0.0) {
        discard;
    }
    float cov = clamp(0.5 - d_blur / blur_aa, 0.0, 1.0) * blur_opacity * clip_cov;
    if (cov <= 0.0) {
        discard;
    }
    float4 blurred;
    if ((blur_flags & 2u) != 0u) {
        blurred = tex0.SampleLevel(samp0, input.uv, 0.0);
        float w = eval_progressive_weight(local_px, blur_bounds_px, blur_aux0, blur_aux1, blur_aux2);
        float2 sharp_uv = input.position.xy * float2(blur_texel_x, blur_texel_y);
        float4 sharp = tex_dst_or_sharp.SampleLevel(samp0, sharp_uv, 0.0);
        blurred = lerp(sharp, blurred, w);
    } else if ((blur_flags & 16u) != 0u) {
        float2 sharp_uv = input.position.xy * float2(blur_texel_x, blur_texel_y);
        blurred = tex0.SampleLevel(samp0, sharp_uv, 0.0);
    } else {
        blurred = tex0.SampleLevel(samp0, input.uv, 0.0);
    }
    blurred = apply_color_filter(blurred, blur_color_filter);
    if (blur_has_tint != 0u && blur_tint.a > 0.0) {
        blurred = blur_tint + blurred * (1.0 - blur_tint.a);
    }
    float4 col = blurred;
    col.rgb = apply_ign_dither(col.rgb, col.a, px);
    PSOutSubpixel output;
    output.color = col * cov;
    output.mask  = float4(cov, cov, cov, cov);
    return output;
}

float4 eval_pass_src(float2 px) {
    float2 pass_uv = (px - blur_bounds_px.xy) / max(blur_bounds_px.zw, float2(1.0, 1.0));
    if (pass_uv.x < 0.0 || pass_uv.y < 0.0 || pass_uv.x > 1.0 || pass_uv.y > 1.0) {
        return float4(0.0, 0.0, 0.0, 0.0);
    }
    LayerGPU layer = layers[blur_layer_id];
    float clip_cov = eval_layer_clip(layer, blur_scale, px);
    if (clip_cov <= 0.0) {
        return float4(0.0, 0.0, 0.0, 0.0);
    }
    float mask_cov = 1.0;
    uint mask_mode = blur_flags & 0x3u;
    if (mask_mode != MASK_NONE) {
        float2 mask_uv = (px - blur_radii_px.xy) / max(blur_radii_px.zw, float2(1.0, 1.0));
        bool in_mask = mask_uv.x >= 0.0 && mask_uv.y >= 0.0 && mask_uv.x <= 1.0 && mask_uv.y <= 1.0;
        float4 ms = in_mask ? tex_pass_mask.SampleLevel(samp0, mask_uv, 0.0) : float4(0.0, 0.0, 0.0, 0.0);
        mask_cov = eval_mask_cov(ms, mask_mode);
        if (mask_cov <= 0.0) {
            return float4(0.0, 0.0, 0.0, 0.0);
        }
    }
    return apply_color_filter(tex0.SampleLevel(samp0, pass_uv, 0.0), blur_color_filter) * (blur_opacity * mask_cov * clip_cov);
}

float4 ps_pass_composite(FullscreenOut input) : SV_Target {
    float2 px = input.position.xy + float2(pass_origin_x, pass_origin_y);
    float4 src = eval_pass_src(px);
    if (src.a <= 0.0 && src.r <= 0.0 && src.g <= 0.0 && src.b <= 0.0) {
        discard;
    }
    return src;
}

float4 ps_pass_blend(FullscreenOut input) : SV_Target {
    float2 px = input.position.xy + float2(pass_origin_x, pass_origin_y);
    float4 src = eval_pass_src(px);
    float2 dst_uv = input.position.xy * float2(blur_texel_x, blur_texel_y);
    float4 dst = tex_dst_or_sharp.SampleLevel(samp0, dst_uv, 0.0);
    return eval_blend_mode(src, dst, blur_has_tint);
}

float4 ps_zero_clear(FullscreenOut input) : SV_Target {
    return float4(0.0, 0.0, 0.0, 0.0);
}

float4 ps_stencil_write(QuadOut input) : SV_Target {
    PrimitiveGPU p = prims[input.prim_id];
    LayerGPU layer = layers[prim_layer_id(p)];
    float s = (scale > 0.0) ? scale : 1.0;
    float2 wpx = input.position.xy + float2(pass_origin_x, pass_origin_y);
    if (eval_layer_clip(layer, s, wpx) <= 0.0) {
        discard;
    }
    return float4(0.0, 0.0, 0.0, 0.0);
}
