#include <metal_stdlib>
using namespace metal;

// Exact host-mirrored GPU structures matching internal/scene (64 B / 64 B / 64 B / 64 B / 32 B).
struct PrimitiveGPU {
    uint8_t  kind;
    uint8_t  atlas_kind;
    uint16_t flags;
    uint16_t layer_id;
    uint16_t param_id;
    uint16_t aux_id;
    uint16_t extra_param_id;
    uint32_t inline_color;
    float4   bounds;       // x, y, w, h in layer-local DIPs
    float4   uv_or_radii;  // corner radii [tl, tr, br, bl] OR atlas pixel rect (u, v, uw, vh)
    float4   extra;        // Rect: extra[0]=borderWidth; Image: extra[0..3]=cornerRadii; Shadow: extra[0]=blur, extra[1]=spread; Blur: extra[0]=radius
};

struct LayerGPU {
    float    transform[6];    // [a, b, c, d, tx, ty] in world DIPs
    float    clip_bounds[4];  // world clip rect (x, y, w, h)
    float    clip_radii[4];   // corner radii in world DIPs
    float    opacity;
    uint16_t flags;           // low 3 bits = ClipTier | flags
    uint16_t clip_aux;
};

struct ClipNodeGPU {
    float    inv_xform[6];    // world -> clip-local inverse affine matrix
    float    bounds[4];       // local clip rectangle (x, y, w, h)
    float    radii[4];        // local corner radii (tl, tr, br, bl)
    uint16_t parent_index;    // parent ClipNodeGPU index, or CLIP_NODE_NONE
    uint16_t tier;            // ClipTier for this node
    uint16_t aux;             // A8 mask slot when tier == CLIP_A8_MASK
    uint16_t flags;
};

struct BrushGPU {
    uint32_t kind;            // 0=solid, 1=linear, 2=radial, 3=conic, 4=stripes
    uint32_t flags;
    float2   p0;              // start point (linear/stripes) or center (radial/conic) in layer DIPs
    float2   p1;              // end point (linear/stripes), (innerR,outerR) radial, or (startRad,sweepRad) conic
    float    color0[4];       // premultiplied start RGBA (4-byte aligned to match Go HostLayout)
    float    color1[4];       // premultiplied end RGBA (4-byte aligned to match Go HostLayout)
    float2   stops;           // normalized stop offsets [t0, t1], defaulting [0, 1]
};

struct GradientStopGPU {
    float4   color;
    float    offset;
    float    pad[3];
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
    uint32_t start;
    uint32_t count;
};

struct CurveShapeGPU {
    float4   bbox;
    uint32_t h_band_start;
    uint32_t v_band_start;
    uint32_t seg_start;
    uint32_t counts;
};

struct FrameUniforms {
    float    viewport_w;
    float    viewport_h;
    float    scale;
    uint32_t param_count;
    uint32_t clip_count;
    uint32_t brush_count;
    uint32_t image_is_a8;
    uint32_t flags;
    float    pass_origin_x;
    float    pass_origin_y;
    uint32_t stop_count;
    uint32_t xform3d_count;
    float    depth_order;
    float    depth_step;
    uint32_t base_instance;
    uint32_t rev_end;
};

struct BlurUniforms {
    float4   bounds_px;      // x, y, w, h in physical pixels
    float4   radii_px;       // corner radii in physical pixels
    float4   tint;           // premultiplied RGBA
    float4   sharp_uv_xform; // sharp_uv = in.position.xy * zw + xy
    float    texel_x;
    float    texel_y;
    float    radius_px;
    float    opacity;
    uint32_t has_tint;
    uint32_t layer_id;
    float    scale;
    uint32_t clip_count;
    float    aux0;
    float    aux1;
    float    aux2;
    uint32_t flags;
    float4   color_filter;
};

struct CustomPassUniforms {
    float4 rect_px;
    float4 vp_px;
    float4 radii_px;
    float4 color;
    float4 u0;
    float4 u1;
    float4 u2;
    float4 uv_rect;
};

static_assert(sizeof(FrameUniforms) == 64, "FrameUniforms must be 64 bytes");
static_assert(sizeof(BlurUniforms) == 128, "BlurUniforms must be 128 bytes");
static_assert(sizeof(CustomPassUniforms) == 128, "CustomPassUniforms must be 128 bytes");

static_assert(sizeof(PrimitiveGPU) == 64, "PrimitiveGPU must be 64 bytes");
static_assert(sizeof(LayerGPU) == 64, "LayerGPU must be 64 bytes");
static_assert(sizeof(ClipNodeGPU) == 64, "ClipNodeGPU must be 64 bytes");
static_assert(sizeof(BrushGPU) == 64, "BrushGPU must be 64 bytes");
static_assert(sizeof(GradientStopGPU) == 32, "GradientStopGPU must be 32 bytes");
static_assert(sizeof(ParamEntryGPU) == 32, "ParamEntryGPU must be 32 bytes");
static_assert(sizeof(Transform3DGPU) == 128, "Transform3DGPU must be 128 bytes");
static_assert(sizeof(CurveSegGPU) == 32, "CurveSegGPU must be 32 bytes");
static_assert(sizeof(CurveBandGPU) == 8, "CurveBandGPU must be 8 bytes");
static_assert(sizeof(CurveShapeGPU) == 32, "CurveShapeGPU must be 32 bytes");
static_assert(__builtin_offsetof(ClipNodeGPU, bounds) == 24, "ClipNodeGPU.bounds offset must match Go");
static_assert(__builtin_offsetof(ClipNodeGPU, parent_index) == 56, "ClipNodeGPU.parent_index offset must match Go");
static_assert(__builtin_offsetof(BrushGPU, color0) == 24, "BrushGPU.color0 offset must match Go");
static_assert(__builtin_offsetof(BrushGPU, color1) == 40, "BrushGPU.color1 offset must match Go");
static_assert(__builtin_offsetof(BrushGPU, stops) == 56, "BrushGPU.stops offset must match Go");

constant uint8_t  PRIM_KIND_GLYPH           = 1u;
constant uint8_t  PRIM_KIND_SHADOW          = 3u;
constant uint8_t  PRIM_KIND_DECORATION      = 6u;

constant uint16_t DECO_DOTTED               = 1u;
constant uint16_t DECO_DASHED               = 2u;
constant uint16_t DECO_WAVY                 = 3u;
constant uint16_t DECO_DOUBLE               = 4u;

constant uint16_t PRIM_FLAG_INLINE_COLOR    = 1u << 0;
constant uint16_t PRIM_FLAG_SNAP_TEXT       = 1u << 3;
constant uint16_t PRIM_FLAG_HAIRLINE        = 1u << 4;
constant uint16_t PRIM_FLAG_GRADIENT        = 1u << 5;
constant uint16_t PRIM_FLAG_NORMALIZED_UV   = 1u << 6;
constant uint16_t PRIM_FLAG_FILTER_NEAREST  = 1u << 7;
constant uint16_t PRIM_FLAG_SQUIRCLE        = 1u << 8;
constant uint16_t PRIM_FLAG_INSET_SHADOW    = 1u << 9;
constant uint16_t PRIM_FLAG_PER_SIDE_BORDER = 1u << 10;
constant uint16_t PRIM_FLAG_BORDER_GRADIENT = 1u << 11;
constant uint16_t PRIM_FLAG_BEVEL           = 1u << 13;

constant uint8_t  BORDER_DASHED             = 1u;
constant uint8_t  BORDER_DOTTED             = 2u;
constant uint8_t  BORDER_DOUBLE             = 3u;

constant uint16_t LAYER_CLIP_TIER_MASK      = 0x7u;
constant uint16_t LAYER_FLAG_VISIBLE        = 1u << 3;
constant uint16_t LAYER_FLAG_SNAP_TEXT      = 1u << 4;
constant uint16_t LAYER_FLAG_HAS_CLIP_CHAIN = 1u << 5;
constant uint16_t LAYER_FLAG_TRANSFORM_3D   = 1u << 7;
constant uint16_t LAYER_FLAG_SQUIRCLE_CLIP  = 1u << 8;
constant uint16_t LAYER_FLAG_BACKFACE_CULL  = 1u << 9;
constant uint16_t LAYER_FLAG_BEVEL_CLIP     = 1u << 10;
constant uint16_t CLIP_NODE_FLAG_SQUIRCLE   = 1u << 0;
constant uint16_t CLIP_NODE_FLAG_BEVEL      = 1u << 1;

constant uint CORNERS_CIRCULAR              = 0u;
constant uint CORNERS_SQUIRCLE              = 1u;
constant uint CORNERS_BEVEL                 = 2u;

inline uint corner_style_from_prim(uint16_t pflags) {
    if ((pflags & PRIM_FLAG_BEVEL) != 0u) return CORNERS_BEVEL;
    if ((pflags & PRIM_FLAG_SQUIRCLE) != 0u) return CORNERS_SQUIRCLE;
    return CORNERS_CIRCULAR;
}

inline uint corner_style_from_layer(uint16_t lflags) {
    if ((lflags & LAYER_FLAG_BEVEL_CLIP) != 0u) return CORNERS_BEVEL;
    if ((lflags & LAYER_FLAG_SQUIRCLE_CLIP) != 0u) return CORNERS_SQUIRCLE;
    return CORNERS_CIRCULAR;
}

inline uint corner_style_from_clip_node(uint16_t cflags) {
    if ((cflags & CLIP_NODE_FLAG_BEVEL) != 0u) return CORNERS_BEVEL;
    if ((cflags & CLIP_NODE_FLAG_SQUIRCLE) != 0u) return CORNERS_SQUIRCLE;
    return CORNERS_CIRCULAR;
}

inline uint corner_style_from_blur(uint bflags) {
    if ((bflags & 8u) != 0u) return CORNERS_BEVEL;
    if ((bflags & 1u) != 0u) return CORNERS_SQUIRCLE;
    return CORNERS_CIRCULAR;
}

constant uint16_t CLIP_NONE                 = 0u;
constant uint16_t CLIP_SCISSOR              = 1u;
constant uint16_t CLIP_ROUNDED_SDF          = 2u;
constant uint16_t CLIP_STENCIL              = 3u;
constant uint16_t CLIP_A8_MASK              = 4u;
constant uint16_t CLIP_NODE_NONE            = 0xFFFFu;

constant uint32_t BRUSH_LINEAR_GRADIENT     = 1u;
constant uint32_t BRUSH_RADIAL_GRADIENT     = 2u;
constant uint32_t BRUSH_CONIC_GRADIENT      = 3u;
constant uint32_t BRUSH_STRIPES             = 4u;

constant uint32_t BRUSH_SPREAD_MASK         = 0x3u;
constant uint32_t BRUSH_SPREAD_REPEAT       = 1u;
constant uint32_t BRUSH_SPREAD_REFLECT      = 2u;
constant uint32_t BRUSH_FLAG_INTERP_OKLAB   = 1u << 2;
constant uint32_t BRUSH_FLAG_INTERP_LINEAR  = 1u << 3;
constant uint32_t BRUSH_FLAG_MULTI_STOP     = 1u << 4;

constant bool kHasClip [[function_constant(0)]];

struct QuadOut {
    float4 position [[position]];
    float2 local_px;
    float2 norm_uv;
    half4  color0  [[flat]];
    float4 uv_rect [[flat]];
    uint   prim_id [[flat]];
};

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

struct SDFOut {
    float4   position    [[position]];
    float2   local_px;
    half4    color0      [[flat]];
    half4    color1      [[flat]];
    float4   center_half [[flat]];
    float4   radii       [[flat]];
    float2   extra_px    [[flat]];
    uint     prim_id     [[flat]];
    uint8_t  kind        [[flat]];
};

struct UIBatchOut {
    float4   position    [[position]];
    float2   local_px;
    float2   norm_uv;
    half4    color0      [[flat]];
    half4    color1      [[flat]];
    float4   uv_rect     [[flat]];
    float4   center_half [[flat]];
    float4   radii       [[flat]];
    float2   extra_px    [[flat]];
    uint     prim_id     [[flat]];
    uint16_t aux_id      [[flat]];
    uint8_t  kind        [[flat]];
};

struct FullscreenOut {
    float4 position [[position]];
    float2 uv;
};

struct SubpixelOut {
    float4 color [[color(0), index(0)]];
    float4 mask  [[color(0), index(1)]];
};

struct CurveOut {
    float4   position    [[position]];
    float2   q;
    float2   local_dip;
    half4    color0      [[flat]];
    float    px_per_unit [[flat]];
    float    half_stroke [[flat]];
    uint32_t prim_id     [[flat]];
    uint32_t shape_meta  [[flat]];
};

inline float2 transform_pt(device const LayerGPU &layer, float x, float y) {
    return float2(
        layer.transform[0] * x + layer.transform[2] * y + layer.transform[4],
        layer.transform[1] * x + layer.transform[3] * y + layer.transform[5]
    );
}

inline half4 unpack_rgba8(uint32_t rgba) {
    return half4(
        half(rgba & 0xFFu),
        half((rgba >> 8u) & 0xFFu),
        half((rgba >> 16u) & 0xFFu),
        half((rgba >> 24u) & 0xFFu)
    ) * (1.0h / 255.0h);
}

inline half4 resolve_color(device const PrimitiveGPU &p, device const ParamEntryGPU *params, uint32_t param_count) {
    if ((p.flags & PRIM_FLAG_INLINE_COLOR) != 0u) {
        return unpack_rgba8(p.inline_color);
    }
    if (p.param_id > 0u && uint(p.param_id) < param_count) {
        return half4(params[p.param_id].color);
    }
    return half4(0.0h);
}

inline half4 resolve_extra_color(device const PrimitiveGPU &p, device const ParamEntryGPU *params, uint32_t param_count) {
    if (p.extra_param_id > 0u && uint(p.extra_param_id) < param_count) {
        return half4(params[p.extra_param_id].color);
    }
    return half4(0.0h);
}

inline float sd_rounded_box(float2 p, float2 b, float4 r) {
    float rad = (p.x >= 0.0f) ? ((p.y < 0.0f) ? r.y : r.z) : ((p.y < 0.0f) ? r.x : r.w);
    rad = clamp(rad, 0.0f, min(b.x, b.y));
    float2 q = abs(p) - b + rad;
    return ((q.x > 0.0f && q.y > 0.0f) ? length(q) : max(q.x, q.y)) - rad;
}

inline float sd_bevel_box(float2 p, float2 b, float4 r) {
    float rad = (p.x >= 0.0f) ? ((p.y < 0.0f) ? r.y : r.z) : ((p.y < 0.0f) ? r.x : r.w);
    rad = clamp(rad, 0.0f, min(b.x, b.y));
    float2 a = abs(p) - b;
    if (rad <= 1e-4f) {
        return length(max(a, 0.0f)) + min(max(a.x, a.y), 0.0f);
    }
    float2 q = a + rad;
    if (a.x <= 0.0f && a.y <= 0.0f && q.x + q.y <= rad) {
        return max(max(a.x, a.y), (q.x + q.y - rad) * 0.70710678f);
    }
    if (q.x <= 0.0f || q.y <= 0.0f) {
        return length(max(a, 0.0f));
    }
    float t = clamp((q.x - q.y + rad) / (2.0f * rad), 0.0f, 1.0f);
    return length(q - float2(t * rad, (1.0f - t) * rad));
}

inline float sd_box(float2 p, float2 b, float4 r, uint corner_style) {
    if (corner_style == CORNERS_CIRCULAR) {
        return sd_rounded_box(p, b, r);
    }
    if (corner_style == CORNERS_BEVEL) {
        return sd_bevel_box(p, b, r);
    }
    float rad = (p.x >= 0.0f) ? ((p.y < 0.0f) ? r.y : r.z) : ((p.y < 0.0f) ? r.x : r.w);
    rad = clamp(rad, 0.0f, min(b.x, b.y));
    float2 q = abs(p) - b + rad;
    if (q.x > 0.0f && q.y > 0.0f) {
        if (rad <= 1e-4f) {
            return length(q) - rad;
        }
        float2 u = q / rad;
        float2 u2 = u * u;
        float s4 = u2.x * u2.x + u2.y * u2.y;
        if (s4 <= 1e-12f) {
            return -rad;
        }
        float g = max(pow(s4, -0.75f) * sqrt(u2.x * u2.x * u2.x + u2.y * u2.y * u2.y), 1e-4f);
        return ((pow(s4, 0.25f) - 1.0f) * rad) / g;
    }
    return max(q.x, q.y) - rad;
}

inline float sd_box_aa(float2 p, float2 half_size, float4 radii, uint corner_style, float dist, float2 dpdx, float2 dpdy) {
    const float h = 0.0625f;
    float ddx = (sd_box(p + dpdx * h, half_size, radii, corner_style) - dist) * 16.0f;
    float ddy = (sd_box(p + dpdy * h, half_size, radii, corner_style) - dist) * 16.0f;
    return max(length(float2(ddx, ddy)), 1e-4f);
}

// Per-side rounded borders use CSS Backgrounds & Borders L3 elliptical inner corners
// with semi-axes max(R - bx, 0), max(R - by, 0) concentric with the outer corner.
inline float sd_per_side_inner_box(
    float2 p,
    float2 in_half,
    float2 outer_half,
    float4 outer_radii,
    float bt, float br, float bb, float bl,
    uint corner_style
) {
    float bx = (p.x >= 0.0f) ? br : bl;
    float by = (p.y < 0.0f) ? bt : bb;
    float outer_r = (p.x >= 0.0f)
        ? ((p.y < 0.0f) ? outer_radii.y : outer_radii.z)
        : ((p.y < 0.0f) ? outer_radii.x : outer_radii.w);
    outer_r = clamp(outer_r, 0.0f, min(outer_half.x, outer_half.y));
    float rx = min(max(outer_r - bx, 0.0f), in_half.x);
    float ry = min(max(outer_r - by, 0.0f), in_half.y);

    float2 e = abs(p) - in_half;
    if (rx <= 1e-4f || ry <= 1e-4f) {
        return length(max(e, 0.0f)) + min(max(e.x, e.y), 0.0f);
    }
    float2 q = e + float2(rx, ry);
    if (corner_style == CORNERS_BEVEL) {
        if (e.x <= 0.0f && e.y <= 0.0f && (q.x * ry + q.y * rx) <= rx * ry) {
            return max(max(e.x, e.y), (q.x * ry + q.y * rx - rx * ry) / max(length(float2(ry, rx)), 1e-6f));
        }
        if (q.x <= 0.0f || q.y <= 0.0f) {
            return length(max(e, 0.0f));
        }
        float t = clamp((q.x * rx - q.y * ry + ry * ry) / max(rx * rx + ry * ry, 1e-12f), 0.0f, 1.0f);
        return length(q - float2(t * rx, (1.0f - t) * ry));
    }
    if (q.x > 0.0f && q.y > 0.0f) {
        if (corner_style != CORNERS_SQUIRCLE) {
            if (fabs(rx - ry) <= 1e-4f) {
                return length(q) - rx;
            }
            float2 inv_r = 1.0f / float2(rx, ry);
            float2 u = q * inv_r;
            float k0 = length(u);
            if (k0 <= 1e-4f) {
                return -min(rx, ry);
            }
            float k1 = length(u * inv_r);
            return k0 * (k0 - 1.0f) / max(k1, 1e-12f);
        }
        float2 inv_r = 1.0f / float2(rx, ry);
        float2 u = q * inv_r;
        float2 u2 = u * u;
        float s4 = u2.x * u2.x + u2.y * u2.y;
        if (s4 <= 1e-12f) {
            return -min(rx, ry);
        }
        float q4 = sqrt(sqrt(s4));
        float g = max((q4 / s4) * length(u2 * u * inv_r), 1e-4f);
        return (q4 - 1.0f) / g;
    }
    return max(e.x, e.y);
}

inline float rect_perimeter_arc(float2 q, float hx, float hy) {
    if (fabs(q.y) * hx >= fabs(q.x) * hy) {
        return (q.y < 0.0f) ? (q.x + hx) : (2.0f * hx + 2.0f * hy + (hx - q.x));
    }
    return (q.x >= 0.0f) ? (2.0f * hx + (q.y + hy)) : (4.0f * hx + 2.0f * hy + (hy - q.y));
}

inline float eval_shadow_cov(float d, float blur_px) {
    if (blur_px <= 0.5f) {
        return clamp(0.5f - d, 0.0f, 1.0f);
    }
    float sigma = blur_px * 0.5f;
    float z = d / (sigma * 1.41421356f);
    float az = fabs(z);
    float t = 1.0f / (1.0f + 0.3275911f * az);
    float erfc_abs = t * (0.254829592f + t * (-0.284496736f + t * (1.421413741f + t * (-1.453152027f + t * 1.061405429f)))) * exp(-z * z);
    return (z >= 0.0f) ? (0.5f * erfc_abs) : (1.0f - 0.5f * erfc_abs);
}

inline float eval_decoration_cov(float rx, float ry, float bw_px, float hy, uint16_t pattern, float4 extra, float scale) {
    float cap_x = max(-rx, rx - bw_px);
    float clip_box = max(cap_x, fabs(ry) - hy);
    float thick = max(extra.x * scale, 1.0f);
    float r_half = thick * 0.5f;
    float d;
    if (pattern == DECO_DOTTED) {
        float period = max(extra.y * scale, thick * 2.0f);
        float phase = extra.w * scale;
        float u = rx + phase;
        float cx = (floor(u / period) + 0.5f) * period;
        float dx = u - cx;
        d = max(length(float2(dx, ry)) - r_half, clip_box);
    } else if (pattern == DECO_DASHED) {
        float period = max(extra.y * scale, thick * 3.0f);
        float dash_w = (extra.z > 0.0f) ? min(extra.z * scale, period) : (period * 0.55f);
        float phase = extra.w * scale;
        float u = rx + phase;
        float cx = (floor(u / period) + 0.5f) * period;
        float qx = fabs(u - cx) - dash_w * 0.5f;
        float qy = fabs(ry) - r_half;
        float box_d = (qx > 0.0f && qy > 0.0f) ? length(float2(qx, qy)) : max(qx, qy);
        d = max(box_d, clip_box);
    } else if (pattern == DECO_WAVY) {
        float period = max(extra.y * scale, thick * 3.0f);
        float amp = (extra.z > 0.0f) ? (extra.z * scale) : (thick * 0.9f);
        amp = min(amp, max(hy - r_half, 0.0f));
        float phase = extra.w * scale;
        float k = 6.28318530718f / period;
        float theta = k * (rx + phase);
        float wy = amp * sin(theta);
        float dydx = amp * k * cos(theta);
        float d_wave = fabs(ry - wy) * rsqrt(1.0f + dydx * dydx) - r_half;
        d = max(d_wave, clip_box);
    } else if (pattern == DECO_DOUBLE) {
        float half_sep = (extra.z > 0.0f) ? (extra.z * scale) : thick;
        half_sep = min(half_sep, max(hy - r_half, 0.0f));
        d = max(fabs(fabs(ry) - half_sep) - r_half, clip_box);
    } else {
        d = max(cap_x, fabs(ry) - r_half);
    }
    return clamp(0.5f - d, 0.0f, 1.0f);
}

inline float ign_dither(float2 px) {
    float n = fract(52.9829189f * fract(0.06711056f * px.x + 0.00583715f * px.y));
    return (n - 0.5f) / 255.0f;
}

inline float eval_layer_clip(
    device const LayerGPU &layer,
    device const ClipNodeGPU *clips,
    uint32_t clip_count,
    float scale,
    float2 world_px,
    texture2d<half> clipMaskTex,
    sampler samp,
    uint has_clip_mask
) {
    if ((layer.flags & LAYER_FLAG_HAS_CLIP_CHAIN) != 0u) {
        float cov = 1.0f;
        uint16_t idx = layer.clip_aux;
        float inv_scale = 1.0f / max(scale, 1e-6f);
        float2 world_dip = world_px * inv_scale;
        for (int step = 0; step < 8 && idx != CLIP_NODE_NONE && uint(idx) < clip_count; step++) {
            device const ClipNodeGPU &node = clips[idx];
            float cw = node.bounds[2] * scale;
            float ch = node.bounds[3] * scale;
            if (cw <= 0.0f || ch <= 0.0f) {
                if (node.tier == CLIP_A8_MASK && has_clip_mask == 0u) {
                    idx = node.parent_index;
                    continue;
                }
                return 0.0f;
            }
            float2 local_px = float2(
                node.inv_xform[0] * world_dip.x + node.inv_xform[2] * world_dip.y + node.inv_xform[4],
                node.inv_xform[1] * world_dip.x + node.inv_xform[3] * world_dip.y + node.inv_xform[5]
            ) * scale;
            float cx = node.bounds[0] * scale;
            float cy = node.bounds[1] * scale;
            float aa_scale = 1.0f / max(0.5f * (length(float2(node.inv_xform[0], node.inv_xform[1])) +
                                                 length(float2(node.inv_xform[2], node.inv_xform[3]))), 1e-6f);
            bool has_radii = node.radii[0] > 0.0f || node.radii[1] > 0.0f ||
                             node.radii[2] > 0.0f || node.radii[3] > 0.0f;
            if (node.tier == CLIP_A8_MASK) {
                float2 half_size = float2(cw * 0.5f, ch * 0.5f);
                float2 center = float2(cx + half_size.x, cy + half_size.y);
                float d = sd_rounded_box(local_px - center, half_size, float4(0.0f)) * aa_scale;
                float rect_cov = clamp(0.5f - d, 0.0f, 1.0f);
                if (rect_cov <= 0.0f) {
                    return 0.0f;
                }
                float mask_cov = 1.0f;
                if (has_clip_mask != 0u) {
                    float2 muv = clamp((local_px - float2(cx, cy)) / float2(cw, ch), 0.0f, 1.0f);
                    mask_cov = float(clipMaskTex.sample(samp, muv).r);
                }
                cov *= rect_cov * mask_cov;
            } else if (node.tier == CLIP_ROUNDED_SDF || has_radii) {
                float2 half_size = float2(cw * 0.5f, ch * 0.5f);
                float2 center = float2(cx + half_size.x, cy + half_size.y);
                float4 radii = float4(node.radii[0], node.radii[1], node.radii[2], node.radii[3]) * scale;
                float d = sd_box(local_px - center, half_size, radii, corner_style_from_clip_node(node.flags)) * aa_scale;
                cov *= clamp(0.5f - d, 0.0f, 1.0f);
            } else if (node.tier == CLIP_SCISSOR || node.tier == CLIP_STENCIL) {
                if (node.inv_xform[1] == 0.0f && node.inv_xform[2] == 0.0f) {
                    if (local_px.x < cx || local_px.x > cx + cw || local_px.y < cy || local_px.y > cy + ch) {
                        return 0.0f;
                    }
                } else {
                    float2 half_size = float2(cw * 0.5f, ch * 0.5f);
                    float2 center = float2(cx + half_size.x, cy + half_size.y);
                    float d = sd_rounded_box(local_px - center, half_size, float4(0.0f)) * aa_scale;
                    cov *= clamp(0.5f - d, 0.0f, 1.0f);
                }
            }
            if (cov <= 0.0f) {
                return 0.0f;
            }
            idx = node.parent_index;
        }
        return cov;
    }

    uint16_t tier = layer.flags & LAYER_CLIP_TIER_MASK;
    if (tier == CLIP_NONE) {
        return 1.0f;
    }
    float cx = layer.clip_bounds[0] * scale;
    float cy = layer.clip_bounds[1] * scale;
    float cw = layer.clip_bounds[2] * scale;
    float ch = layer.clip_bounds[3] * scale;
    if (cw <= 0.0f || ch <= 0.0f) {
        if (tier == CLIP_A8_MASK && has_clip_mask == 0u) {
            return 1.0f;
        }
        return 0.0f;
    }
    if (tier == CLIP_A8_MASK) {
        float2 half_size = float2(cw * 0.5f, ch * 0.5f);
        float2 center = float2(cx + half_size.x, cy + half_size.y);
        float rect_cov = clamp(0.5f - sd_rounded_box(world_px - center, half_size, float4(0.0f)), 0.0f, 1.0f);
        if (rect_cov <= 0.0f) {
            return 0.0f;
        }
        if (has_clip_mask == 0u) {
            return rect_cov;
        }
        float2 muv = clamp((world_px - float2(cx, cy)) / float2(cw, ch), 0.0f, 1.0f);
        return rect_cov * float(clipMaskTex.sample(samp, muv).r);
    }
    if (world_px.x < cx || world_px.x > cx + cw || world_px.y < cy || world_px.y > cy + ch) {
        return 0.0f;
    }
    bool has_radii = layer.clip_radii[0] > 0.0f || layer.clip_radii[1] > 0.0f ||
                     layer.clip_radii[2] > 0.0f || layer.clip_radii[3] > 0.0f;
    if (tier == CLIP_ROUNDED_SDF || (tier == CLIP_STENCIL && has_radii)) {
        float2 half_size = float2(cw * 0.5f, ch * 0.5f);
        float2 center = float2(cx + half_size.x, cy + half_size.y);
        float4 radii = float4(layer.clip_radii[0], layer.clip_radii[1], layer.clip_radii[2], layer.clip_radii[3]) * scale;
        float d = sd_box(world_px - center, half_size, radii, corner_style_from_layer(layer.flags));
        return clamp(0.5f - d, 0.0f, 1.0f);
    }
    return 1.0f;
}

inline QuadOut emit_quad_ex(
    uint vid,
    uint iid,
    float z_override,
    bool use_z_override,
    device const PrimitiveGPU *prims,
    device const LayerGPU *layers,
    device const ParamEntryGPU *params,
    device const Transform3DGPU *xforms3d,
    constant FrameUniforms &u,
    float expand_px
) {
    device const PrimitiveGPU &p = prims[iid];
    device const LayerGPU &layer = layers[p.layer_id];
    bool has_col = (p.param_id != 0u || (p.flags & PRIM_FLAG_INLINE_COLOR) != 0u);
    half4 hoisted_col = (has_col ? resolve_color(p, params, u.param_count) : half4(1.0h)) * half(layer.opacity);

    float scale = max(u.scale, 1e-6f);
    QuadOut out;

    if ((layer.flags & LAYER_FLAG_TRANSFORM_3D) != 0u && u.xform3d_count > 0u) {
        uint xidx = uint(layer.transform[0]);
        if (xidx < u.xform3d_count) {
            device const Transform3DGPU &xf = xforms3d[xidx];
            if ((layer.flags & LAYER_FLAG_BACKFACE_CULL) != 0u && xf.meta.x <= 0.0f) {
                out.position = float4(0.0f, 0.0f, -2.0f, 1.0f);
                out.local_px = float2(0.0f);
                out.norm_uv = float2(-1.0f);
                out.color0 = hoisted_col;
                out.uv_rect = p.uv_or_radii;
                out.prim_id = iid;
                return out;
            }
            float expand_3d = max(expand_px, 2.0f) / scale;
            float x0 = p.bounds.x - expand_3d;
            float y0 = p.bounds.y - expand_3d;
            float x1 = p.bounds.x + p.bounds.z + expand_3d;
            float y1 = p.bounds.y + p.bounds.w + expand_3d;
            float2 c = float2(float(vid & 1u), float((vid >> 1u) & 1u));
            float lx = mix(x0, x1, c.x);
            float ly = mix(y0, y1, c.y);

            float4 clip_dip = xf.m0 * lx + xf.m1 * ly + xf.m3;
            float target_x_w = clip_dip.x * scale - u.pass_origin_x * clip_dip.w;
            float target_y_w = clip_dip.y * scale - u.pass_origin_y * clip_dip.w;
            float clip_x = (target_x_w / u.viewport_w) * 2.0f - clip_dip.w;
            float clip_y = clip_dip.w - (target_y_w / u.viewport_h) * 2.0f;
            float clip_z;
            if (use_z_override) {
                clip_z = (z_override > 0.0f) ? (z_override * clip_dip.w) : (0.5f * (clip_dip.w - 1e-3f));
            } else {
                clip_z = (u.depth_step > 0.0f)
                    ? ((1.0f - (u.depth_order + float(iid - u.base_instance) + 1.0f) * u.depth_step) * clip_dip.w)
                    : (0.5f * (clip_dip.w - 1e-3f));
            }

            out.position = float4(clip_x, clip_y, clip_z, clip_dip.w);
            out.local_px = float2(lx * scale, ly * scale);
            out.norm_uv = float2(
                (lx - p.bounds.x) / max(p.bounds.z, 1e-6f),
                (ly - p.bounds.y) / max(p.bounds.w, 1e-6f)
            );
            out.color0 = hoisted_col;
            out.uv_rect = p.uv_or_radii;
            out.prim_id = iid;
            return out;
        }
    }

    float expand_dip = expand_px / scale;
    float x0 = p.bounds.x - expand_dip;
    float y0 = p.bounds.y - expand_dip;
    float x1 = p.bounds.x + p.bounds.z + expand_dip;
    float y1 = p.bounds.y + p.bounds.w + expand_dip;

    // 4-vertex triangle strip covering quad [0..3]: (0,0), (1,0), (0,1), (1,1).
    float2 c = float2(float(vid & 1u), float((vid >> 1u) & 1u));
    float lx = mix(x0, x1, c.x);
    float ly = mix(y0, y1, c.y);

    float2 world_dip = transform_pt(layer, lx, ly);
    float2 world_px = world_dip * scale;
    if ((p.flags & PRIM_FLAG_SNAP_TEXT) != 0u &&
        (layer.flags & LAYER_FLAG_SNAP_TEXT) != 0u &&
        fabs(layer.transform[0] - 1.0f) <= 1e-4f &&
        fabs(layer.transform[1]) <= 1e-4f &&
        fabs(layer.transform[2]) <= 1e-4f &&
        fabs(layer.transform[3] - 1.0f) <= 1e-4f) {
        float2 origin_px = transform_pt(layer, p.bounds.x, p.bounds.y) * scale;
        world_px += round(origin_px) - origin_px;
    }

    float2 target_px = world_px - float2(u.pass_origin_x, u.pass_origin_y);
    float ndc_x = (target_px.x / u.viewport_w) * 2.0f - 1.0f;
    float ndc_y = 1.0f - (target_px.y / u.viewport_h) * 2.0f;

    float out_z = use_z_override
        ? z_override
        : ((u.depth_step > 0.0f) ? (1.0f - (u.depth_order + float(iid - u.base_instance) + 1.0f) * u.depth_step) : 0.0f);
    out.position = float4(ndc_x, ndc_y, out_z, 1.0f);
    out.local_px = float2(lx * scale, ly * scale);
    out.norm_uv = float2(
        (lx - p.bounds.x) / max(p.bounds.z, 1e-6f),
        (ly - p.bounds.y) / max(p.bounds.w, 1e-6f)
    );
    out.color0 = hoisted_col;
    out.uv_rect = p.uv_or_radii;
    out.prim_id = iid;
    return out;
}

inline SDFOut emit_sdf_fast_ex(
    uint vid,
    uint iid,
    float z_override,
    bool use_z_override,
    device const PrimitiveGPU *prims,
    device const LayerGPU *layers,
    device const ParamEntryGPU *params,
    device const Transform3DGPU *xforms3d,
    constant FrameUniforms &u
) {
    device const PrimitiveGPU &p = prims[iid];
    device const LayerGPU &layer = layers[p.layer_id];
    float scale = max(u.scale, 1e-6f);

    float hx = p.bounds.z * 0.5f * scale;
    float hy = p.bounds.w * 0.5f * scale;
    float2 center = p.bounds.xy * scale + float2(hx, hy);

    float expand_px = 1.0f;
    float2 extra_px = float2(0.0f);
    if (p.kind == PRIM_KIND_SHADOW) {
        float blur_px = max(p.extra.x * scale, 0.0f);
        float spread_px = p.extra.y * scale;
        expand_px = 3.0f * blur_px + max(spread_px, 0.0f) + 1.0f;
        extra_px = float2(blur_px, spread_px);
    } else {
        float border_w = max(p.extra.x * scale, 0.0f);
        if ((p.flags & PRIM_FLAG_HAIRLINE) != 0u && p.extra.x > 0.0f && border_w < 1.0f) {
            border_w = 1.0f;
        }
        extra_px = float2(border_w, 0.0f);
    }

    half op = half(layer.opacity);
    half4 col0 = resolve_color(p, params, u.param_count) * op;
    half4 col1 = (p.kind != PRIM_KIND_SHADOW && extra_px.x > 0.0f)
        ? (resolve_extra_color(p, params, u.param_count) * op)
        : half4(0.0h);

    QuadOut q = emit_quad_ex(vid, iid, z_override, use_z_override, prims, layers, params, xforms3d, u, expand_px);
    SDFOut out;
    out.position = q.position;
    out.local_px = q.local_px;
    out.color0 = col0;
    out.color1 = col1;
    out.center_half = float4(center, hx, hy);
    out.radii = p.uv_or_radii * scale;
    out.extra_px = extra_px;
    out.prim_id = iid;
    out.kind = p.kind;
    return out;
}

vertex QuadOut vs_quad(
    uint vid [[vertex_id]],
    uint iid [[instance_id]],
    device const PrimitiveGPU *prims [[buffer(0)]],
    device const LayerGPU *layers [[buffer(1)]],
    device const ParamEntryGPU *params [[buffer(2)]],
    device const Transform3DGPU *xforms3d [[buffer(3)]],
    constant FrameUniforms &u [[buffer(4)]]
) {
    return emit_quad_ex(vid, iid, 0.0f, false, prims, layers, params, xforms3d, u, 1.0f);
}

vertex QuadOut vs_quad_indexed(
    uint vid [[vertex_id]],
    uint iid [[instance_id]],
    device const PrimitiveGPU *prims [[buffer(0)]],
    device const LayerGPU *layers [[buffer(1)]],
    device const ParamEntryGPU *params [[buffer(2)]],
    device const Transform3DGPU *xforms3d [[buffer(3)]],
    constant FrameUniforms &u [[buffer(4)]],
    device const uint32_t *visIndices [[buffer(5)]],
    device const float *visDepths [[buffer(6)]]
) {
    return emit_quad_ex(vid, visIndices[iid], visDepths[iid], true, prims, layers, params, xforms3d, u, 1.0f);
}

vertex CustomOut vs_custom(
    uint vid [[vertex_id]],
    uint iid [[instance_id]],
    device const PrimitiveGPU *prims [[buffer(0)]],
    device const LayerGPU *layers [[buffer(1)]],
    device const ParamEntryGPU *params [[buffer(2)]],
    device const Transform3DGPU *xforms3d [[buffer(3)]],
    constant FrameUniforms &u [[buffer(4)]]
) {
    device const PrimitiveGPU &p = prims[iid];
    device const LayerGPU &layer = layers[p.layer_id];
    float scale = max(u.scale, 1e-6f);
    float4 radii_px = max(p.uv_or_radii * scale, 0.0f);
    bool has_radii = radii_px.x > 0.0f || radii_px.y > 0.0f || radii_px.z > 0.0f || radii_px.w > 0.0f;
    bool is_3d = (layer.flags & LAYER_FLAG_TRANSFORM_3D) != 0u && u.xform3d_count > 0u;
    float expand_px = (has_radii || is_3d) ? 1.0f : 0.0f;

    QuadOut q = emit_quad_ex(vid, iid, 0.0f, false, prims, layers, params, xforms3d, u, expand_px);
    CustomOut out;
    out.position = q.position;
    out.uv = q.norm_uv;
    out.size_px = p.bounds.zw * scale;
    out.local_px = q.local_px - p.bounds.xy * scale;
    out.color = float4(q.color0);
    out.u0 = p.extra;
    if (p.param_id > 0u && p.param_id < u.param_count) {
        out.u1 = params[p.param_id].color;
        out.u2 = params[p.param_id].scalars;
    } else {
        out.u1 = float4(0.0f);
        out.u2 = float4(0.0f);
    }
    out.radii_px = radii_px;
    out.pflags = uint(p.flags);
    return out;
}

vertex CustomOut vs_custom_pass(
    uint vid [[vertex_id]],
    constant CustomPassUniforms &u [[buffer(0)]]
) {
    float2 c = float2(float(vid & 1u), float((vid >> 1u) & 1u));
    float2 target_px = u.rect_px.xy + c * u.rect_px.zw;
    float ndc_x = (target_px.x / max(u.vp_px.x, 1.0f)) * 2.0f - 1.0f;
    float ndc_y = 1.0f - (target_px.y / max(u.vp_px.y, 1.0f)) * 2.0f;

    CustomOut out;
    out.position = float4(ndc_x, ndc_y, 0.0f, 1.0f);
    out.uv = c;
    out.local_px = c * u.rect_px.zw;
    out.size_px = u.rect_px.zw;
    out.color = u.color;
    out.u0 = u.u0;
    out.u1 = u.u1;
    out.u2 = u.u2;
    out.radii_px = u.radii_px;
    out.pflags = as_type<uint>(u.vp_px.z);
    return out;
}

vertex QuadOut vs_sdf(
    uint vid [[vertex_id]],
    uint iid [[instance_id]],
    device const PrimitiveGPU *prims [[buffer(0)]],
    device const LayerGPU *layers [[buffer(1)]],
    device const ParamEntryGPU *params [[buffer(2)]],
    device const Transform3DGPU *xforms3d [[buffer(3)]],
    constant FrameUniforms &u [[buffer(4)]]
) {
    device const PrimitiveGPU &p = prims[iid];
    float expand_px = 1.0f;
    if (p.kind == PRIM_KIND_SHADOW && (p.flags & PRIM_FLAG_INSET_SHADOW) == 0u) {
        float scale = u.scale;
        float blur_px = max(p.extra.x * scale, 0.0f);
        float spread_px = p.extra.y * scale;
        expand_px = 3.0f * blur_px + max(spread_px, 0.0f) + 1.0f;
    }
    return emit_quad_ex(vid, iid, 0.0f, false, prims, layers, params, xforms3d, u, expand_px);
}

vertex QuadOut vs_sdf_indexed(
    uint vid [[vertex_id]],
    uint iid [[instance_id]],
    device const PrimitiveGPU *prims [[buffer(0)]],
    device const LayerGPU *layers [[buffer(1)]],
    device const ParamEntryGPU *params [[buffer(2)]],
    device const Transform3DGPU *xforms3d [[buffer(3)]],
    constant FrameUniforms &u [[buffer(4)]],
    device const uint32_t *visIndices [[buffer(5)]],
    device const float *visDepths [[buffer(6)]]
) {
    uint32_t pid = visIndices[iid];
    device const PrimitiveGPU &p = prims[pid];
    float expand_px = 1.0f;
    if (p.kind == PRIM_KIND_SHADOW && (p.flags & PRIM_FLAG_INSET_SHADOW) == 0u) {
        float scale = u.scale;
        float blur_px = max(p.extra.x * scale, 0.0f);
        float spread_px = p.extra.y * scale;
        expand_px = 3.0f * blur_px + max(spread_px, 0.0f) + 1.0f;
    }
    return emit_quad_ex(vid, pid, visDepths[iid], true, prims, layers, params, xforms3d, u, expand_px);
}

vertex SDFOut vs_sdf_fast(
    uint vid [[vertex_id]],
    uint iid [[instance_id]],
    device const PrimitiveGPU *prims [[buffer(0)]],
    device const LayerGPU *layers [[buffer(1)]],
    device const ParamEntryGPU *params [[buffer(2)]],
    device const Transform3DGPU *xforms3d [[buffer(3)]],
    constant FrameUniforms &u [[buffer(4)]]
) {
    return emit_sdf_fast_ex(vid, iid, 0.0f, false, prims, layers, params, xforms3d, u);
}

vertex SDFOut vs_sdf_fast_indexed(
    uint vid [[vertex_id]],
    uint iid [[instance_id]],
    device const PrimitiveGPU *prims [[buffer(0)]],
    device const LayerGPU *layers [[buffer(1)]],
    device const ParamEntryGPU *params [[buffer(2)]],
    device const Transform3DGPU *xforms3d [[buffer(3)]],
    constant FrameUniforms &u [[buffer(4)]],
    device const uint32_t *visIndices [[buffer(5)]],
    device const float *visDepths [[buffer(6)]]
) {
    return emit_sdf_fast_ex(vid, visIndices[iid], visDepths[iid], true, prims, layers, params, xforms3d, u);
}

inline UIBatchOut emit_ui_batch_ex(
    uint vid,
    uint iid,
    float z_override,
    bool use_z_override,
    device const PrimitiveGPU *prims,
    device const LayerGPU *layers,
    device const ParamEntryGPU *params,
    device const Transform3DGPU *xforms3d,
    constant FrameUniforms &u
) {
    device const PrimitiveGPU &p = prims[iid];
    UIBatchOut out;
    if (p.kind == PRIM_KIND_GLYPH) {
        QuadOut q = emit_quad_ex(vid, iid, z_override, use_z_override, prims, layers, params, xforms3d, u, 1.0f);
        out.position = q.position;
        out.local_px = q.local_px;
        out.norm_uv = q.norm_uv;
        out.color0 = q.color0;
        out.color1 = half4(0.0h);
        out.uv_rect = q.uv_rect;
        out.center_half = float4(0.0f);
        out.radii = float4(0.0f);
        out.extra_px = float2(0.0f);
        out.prim_id = q.prim_id;
        out.aux_id = p.aux_id;
        out.kind = PRIM_KIND_GLYPH;
        return out;
    }
    SDFOut s = emit_sdf_fast_ex(vid, iid, z_override, use_z_override, prims, layers, params, xforms3d, u);
    out.position = s.position;
    out.local_px = s.local_px;
    out.norm_uv = float2(0.0f);
    out.color0 = s.color0;
    out.color1 = s.color1;
    out.uv_rect = float4(0.0f);
    out.center_half = s.center_half;
    out.radii = s.radii;
    out.extra_px = s.extra_px;
    out.prim_id = s.prim_id;
    out.aux_id = p.aux_id;
    out.kind = s.kind;
    return out;
}

vertex UIBatchOut vs_ui_batch(
    uint vid [[vertex_id]],
    uint iid [[instance_id]],
    device const PrimitiveGPU *prims [[buffer(0)]],
    device const LayerGPU *layers [[buffer(1)]],
    device const ParamEntryGPU *params [[buffer(2)]],
    device const Transform3DGPU *xforms3d [[buffer(3)]],
    constant FrameUniforms &u [[buffer(4)]]
) {
    return emit_ui_batch_ex(vid, iid, 0.0f, false, prims, layers, params, xforms3d, u);
}

vertex UIBatchOut vs_ui_batch_indexed(
    uint vid [[vertex_id]],
    uint iid [[instance_id]],
    device const PrimitiveGPU *prims [[buffer(0)]],
    device const LayerGPU *layers [[buffer(1)]],
    device const ParamEntryGPU *params [[buffer(2)]],
    device const Transform3DGPU *xforms3d [[buffer(3)]],
    constant FrameUniforms &u [[buffer(4)]],
    device const uint32_t *visIndices [[buffer(5)]],
    device const float *visDepths [[buffer(6)]]
) {
    return emit_ui_batch_ex(vid, visIndices[iid], visDepths[iid], true, prims, layers, params, xforms3d, u);
}

inline float srgb_to_linear_c(float c) {
    c = clamp(c, 0.0f, 1.0f);
    return (c <= 0.04045f) ? (c * (1.0f / 12.92f)) : pow((c + 0.055f) * (1.0f / 1.055f), 2.4f);
}

inline float linear_to_srgb_c(float c) {
    c = clamp(c, 0.0f, 1.0f);
    return (c <= 0.0031308f) ? (c * 12.92f) : (1.055f * pow(c, 1.0f / 2.4f) - 0.055f);
}

inline float signed_cbrt(float x) {
    return (x == 0.0f) ? 0.0f : (sign(x) * pow(fabs(x), 1.0f / 3.0f));
}

inline float3 linear_srgb_to_oklab(float3 c) {
    float l = 0.4122214708f * c.r + 0.5363325363f * c.g + 0.0514459929f * c.b;
    float m = 0.2119034982f * c.r + 0.6806995451f * c.g + 0.1073969566f * c.b;
    float s = 0.0883024619f * c.r + 0.2817188376f * c.g + 0.6299787005f * c.b;
    float l_ = signed_cbrt(l);
    float m_ = signed_cbrt(m);
    float s_ = signed_cbrt(s);
    return float3(
        0.2104542553f * l_ + 0.7936177850f * m_ - 0.0040720468f * s_,
        1.9779984951f * l_ - 2.4285922050f * m_ + 0.4505937099f * s_,
        0.0259040371f * l_ + 0.7827717662f * m_ - 0.8086757660f * s_
    );
}

inline float3 oklab_to_linear_srgb(float3 lab) {
    float l_ = lab.x + 0.3963377774f * lab.y + 0.2158037573f * lab.z;
    float m_ = lab.x - 0.1055613458f * lab.y - 0.0638541728f * lab.z;
    float s_ = lab.x - 0.0894841775f * lab.y - 1.2914855480f * lab.z;
    float l = l_ * l_ * l_;
    float m = m_ * m_ * m_;
    float s = s_ * s_ * s_;
    return float3(
        +4.0767416621f * l - 3.3077115913f * m + 0.2309699292f * s,
        -1.2684380046f * l + 2.6097574011f * m - 0.3413193965f * s,
        -0.0041960863f * l - 0.7034186147f * m + 1.7076147010f * s
    );
}

inline float4 mix_gradient_colors(float4 c0, float4 c1, float frac, uint32_t flags) {
    if ((flags & (BRUSH_FLAG_INTERP_OKLAB | BRUSH_FLAG_INTERP_LINEAR)) == 0u) {
        return mix(c0, c1, frac);
    }
    float a = mix(c0.a, c1.a, frac);
    if (a <= 1e-6f) {
        return float4(0.0f);
    }
    float3 s0 = (c0.a > 1e-6f) ? (c0.rgb / c0.a) : float3(0.0f);
    float3 s1 = (c1.a > 1e-6f) ? (c1.rgb / c1.a) : float3(0.0f);
    if (c0.a <= 1e-6f) {
        s0 = s1;
    } else if (c1.a <= 1e-6f) {
        s1 = s0;
    }
    float t_col = clamp((frac * c1.a) / a, 0.0f, 1.0f);
    float3 lin0 = float3(srgb_to_linear_c(s0.r), srgb_to_linear_c(s0.g), srgb_to_linear_c(s0.b));
    float3 lin1 = float3(srgb_to_linear_c(s1.r), srgb_to_linear_c(s1.g), srgb_to_linear_c(s1.b));
    float3 lin;
    if ((flags & BRUSH_FLAG_INTERP_OKLAB) != 0u) {
        float3 lab0 = linear_srgb_to_oklab(lin0);
        float3 lab1 = linear_srgb_to_oklab(lin1);
        lin = oklab_to_linear_srgb(mix(lab0, lab1, t_col));
    } else {
        lin = mix(lin0, lin1, t_col);
    }
    float3 srgb = float3(linear_to_srgb_c(lin.r), linear_to_srgb_c(lin.g), linear_to_srgb_c(lin.b));
    return float4(srgb * a, a);
}

inline float apply_spread(float u, uint32_t flags) {
    uint32_t sp = flags & BRUSH_SPREAD_MASK;
    if (sp == BRUSH_SPREAD_REPEAT) {
        return u - floor(u);
    }
    if (sp == BRUSH_SPREAD_REFLECT) {
        float m = u - 2.0f * floor(u * 0.5f);
        return 1.0f - fabs(m - 1.0f);
    }
    return clamp(u, 0.0f, 1.0f);
}

inline float4 eval_brush(
    device const BrushGPU &b,
    device const GradientStopGPU *grad_stops,
    uint32_t stop_count,
    float2 local_dip
) {
    float4 c0 = float4(b.color0[0], b.color0[1], b.color0[2], b.color0[3]);
    float raw_t = 0.0f;
    if (b.kind == BRUSH_LINEAR_GRADIENT || b.kind == BRUSH_STRIPES) {
        float2 dir = b.p1 - b.p0;
        float len_sq = max(dot(dir, dir), 1e-8f);
        raw_t = dot(local_dip - b.p0, dir) / len_sq;
    } else if (b.kind == BRUSH_RADIAL_GRADIENT) {
        float dist_dip = length(local_dip - b.p0);
        float inner_r = b.p1.x;
        float outer_r = b.p1.y;
        float span_r = outer_r - inner_r;
        raw_t = (abs(span_r) > 1e-6f)
            ? ((dist_dip - inner_r) / span_r)
            : ((dist_dip >= outer_r) ? 1.0f : 0.0f);
    } else if (b.kind == BRUSH_CONIC_GRADIENT) {
        float2 d = local_dip - b.p0;
        float a = (fabs(d.x) >= 1e-6f || fabs(d.y) >= 1e-6f) ? atan2(d.y, d.x) : 0.0f;
        a -= b.p1.x;
        const float two_pi = 6.28318530718f;
        a = a - two_pi * floor(a / two_pi);
        float sweep = (b.p1.y > 1e-6f) ? b.p1.y : two_pi;
        raw_t = a / sweep;
    } else {
        return c0;
    }

    float u = raw_t;
    if (b.kind != BRUSH_STRIPES) {
        float t0 = b.stops.x;
        float t1 = b.stops.y;
        if (t0 == 0.0f && t1 == 0.0f) {
            t1 = 1.0f;
        }
        u = (abs(t1 - t0) > 1e-6f)
            ? ((raw_t - t0) / (t1 - t0))
            : ((raw_t >= t1) ? 1.0f : 0.0f);
    }
    float t = apply_spread(u, b.flags);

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
                    float f = (span > 1e-6f) ? clamp((t - prev_off) / span, 0.0f, 1.0f) : 1.0f;
                    return mix_gradient_colors(grad_stops[off + k - 1u].color, grad_stops[off + k].color, f, b.flags);
                }
            }
            return grad_stops[off + cnt - 1u].color;
        }
    }

    float4 c1 = float4(b.color1[0], b.color1[1], b.color1[2], b.color1[3]);
    if (b.kind == BRUSH_STRIPES) {
        float duty = b.stops.x;
        if (duty <= 0.0f || duty >= 1.0f) {
            duty = 0.5f;
        }
        return (t < duty) ? c0 : c1;
    }
    return mix_gradient_colors(c0, c1, t, b.flags);
}

inline float4 resolve_brush_or_color(
    device const PrimitiveGPU &p,
    device const ParamEntryGPU *params,
    uint32_t param_count,
    device const BrushGPU *brushes,
    uint32_t brush_count,
    device const GradientStopGPU *grad_stops,
    uint32_t stop_count,
    float2 local_dip,
    float2 frag_px
) {
    if ((p.flags & PRIM_FLAG_GRADIENT) != 0u && p.aux_id > 0u && uint(p.aux_id) < brush_count) {
        float4 col = eval_brush(brushes[p.aux_id], grad_stops, stop_count, local_dip);
        float d = ign_dither(frag_px);
        col.rgb = clamp(col.rgb + d, 0.0f, col.a);
        return col;
    }
    return float4(resolve_color(p, params, param_count));
}

fragment half4 fs_sdf(
    SDFOut in [[stage_in]],
    device const PrimitiveGPU *prims [[buffer(0)]],
    device const LayerGPU *layers [[buffer(1)]],
    device const ParamEntryGPU *params [[buffer(2)]],
    constant FrameUniforms &u [[buffer(3)]],
    device const ClipNodeGPU *clips [[buffer(4)]],
    device const BrushGPU *brushes [[buffer(5)]],
    device const GradientStopGPU *grad_stops [[buffer(6)]],
    texture2d<half> clipMaskTex [[texture(1)]],
    sampler samp [[sampler(0)]]
) {
    (void)params;
    (void)brushes;
    (void)grad_stops;

    float clip_cov = 1.0f;
    if (kHasClip) {
        device const PrimitiveGPU &p = prims[in.prim_id];
        device const LayerGPU &layer = layers[p.layer_id];
        float2 px = in.position.xy + float2(u.pass_origin_x, u.pass_origin_y);
        clip_cov = eval_layer_clip(layer, clips, u.clip_count, u.scale, px, clipMaskTex, samp, u.flags);
        if (clip_cov <= 0.0f) {
            discard_fragment();
        }
    }

    if (in.kind == PRIM_KIND_SHADOW) {
        float2 half_size = max(in.center_half.zw + in.extra_px.y, 0.0f);
        float4 s_radii = max(in.radii + in.extra_px.y, 0.0f);
        float d = sd_rounded_box(in.local_px - in.center_half.xy, half_size, s_radii);
        float cov = eval_shadow_cov(d, in.extra_px.x);
        if (cov <= 0.0f) {
            discard_fragment();
        }
        return in.color0 * half(kHasClip ? (cov * clip_cov) : cov);
    }

    float dist = sd_rounded_box(in.local_px - in.center_half.xy, in.center_half.zw, in.radii);
    float cov_out = clamp(0.5f - dist, 0.0f, 1.0f);
    if (cov_out <= 0.0f) {
        discard_fragment();
    }

    half4 out_col;
    if (in.extra_px.x > 0.0f) {
        float cov_in = clamp(0.5f - (dist + in.extra_px.x), 0.0f, 1.0f);
        float w_border = max(cov_out - cov_in, 0.0f);
        half4 b = in.color1 * half(w_border);
        half f_w = max(half(cov_out) - b.a, half(0.0h));
        out_col = b + in.color0 * f_w;
    } else {
        out_col = in.color0 * half(cov_out);
    }
    return kHasClip ? (out_col * half(clip_cov)) : out_col;
}

fragment float4 fs_sdf_rich(
    QuadOut in [[stage_in]],
    device const PrimitiveGPU *prims [[buffer(0)]],
    device const LayerGPU *layers [[buffer(1)]],
    device const ParamEntryGPU *params [[buffer(2)]],
    constant FrameUniforms &u [[buffer(3)]],
    device const ClipNodeGPU *clips [[buffer(4)]],
    device const BrushGPU *brushes [[buffer(5)]],
    device const GradientStopGPU *grad_stops [[buffer(6)]],
    texture2d<half> clipMaskTex [[texture(1)]],
    sampler samp [[sampler(0)]]
) {
    device const PrimitiveGPU &p = prims[in.prim_id];
    device const LayerGPU &layer = layers[p.layer_id];
    float scale = u.scale;
    float2 px = in.position.xy + float2(u.pass_origin_x, u.pass_origin_y);
    bool is_3d = (layer.flags & LAYER_FLAG_TRANSFORM_3D) != 0u;

    float hx = p.bounds.z * 0.5f * scale;
    float hy = p.bounds.w * 0.5f * scale;
    float2 center = p.bounds.xy * scale + float2(hx, hy);
    uint corner_style = corner_style_from_prim(p.flags);
    float4 radii = p.uv_or_radii * scale;
    float2 box_p = in.local_px - center;
    float dist = sd_box(box_p, float2(hx, hy), radii, corner_style);
    float2 dpdx = dfdx(in.local_px);
    float2 dpdy = dfdy(in.local_px);
    float aa = is_3d ? sd_box_aa(box_p, float2(hx, hy), radii, corner_style, dist, dpdx, dpdy) : 1.0f;

    float clip_cov = layer.opacity;
    if (kHasClip) {
        clip_cov *= eval_layer_clip(layer, clips, u.clip_count, scale, px, clipMaskTex, samp, u.flags);
        if (clip_cov <= 0.0f) {
            discard_fragment();
        }
    }

    if (p.kind == PRIM_KIND_SHADOW) {
        float blur_px = max(p.extra.x * scale, 0.0f);
        float spread_px = p.extra.y * scale;
        float cov;
        if ((p.flags & PRIM_FLAG_INSET_SHADOW) != 0u) {
            float cov_out = clamp(0.5f - dist / aa, 0.0f, 1.0f);
            if (cov_out <= 0.0f) {
                discard_fragment();
            }
            float2 in_half = max(float2(hx, hy) - spread_px, 0.0f);
            float4 in_radii = max(radii - spread_px, 0.0f);
            float2 offset_px = float2(p.extra.z, p.extra.w) * scale;
            float d_in = (in_half.x > 0.0f && in_half.y > 0.0f)
                ? sd_box(in.local_px - (center + offset_px), in_half, in_radii, corner_style)
                : max(hx, hy);
            cov = cov_out * eval_shadow_cov(-d_in, blur_px);
        } else {
            float2 half_size = max(float2(hx, hy) + spread_px, 0.0f);
            float4 s_radii = max(radii + spread_px, 0.0f);
            float d = sd_box(in.local_px - center, half_size, s_radii, corner_style);
            cov = eval_shadow_cov(d, blur_px);
        }
        if (cov <= 0.0f) {
            discard_fragment();
        }
        float4 col = float4(resolve_color(p, params, u.param_count));
        return col * (cov * clip_cov);
    }

    if (p.kind == PRIM_KIND_DECORATION) {
        float cov = eval_decoration_cov(in.local_px.x - p.bounds.x * scale, in.local_px.y - center.y, hx * 2.0f, hy, p.aux_id, p.extra, scale);
        if (cov <= 0.0f) {
            discard_fragment();
        }
        float4 col = float4(resolve_color(p, params, u.param_count));
        return col * (cov * clip_cov);
    }

    float cov_out = clamp(0.5f - dist / aa, 0.0f, 1.0f);
    if (cov_out <= 0.0f) {
        discard_fragment();
    }

    float2 local_dip = in.local_px / max(scale, 1e-6f);
    float4 fill = resolve_brush_or_color(p, params, u.param_count, brushes, u.brush_count, grad_stops, u.stop_count, local_dip, px);

    bool is_per_side = (p.flags & PRIM_FLAG_PER_SIDE_BORDER) != 0u;
    bool is_hairline = (p.flags & PRIM_FLAG_HAIRLINE) != 0u;
    float bt = 0.0f, br = 0.0f, bb = 0.0f, bl = 0.0f, border_w = 0.0f;
    if (is_per_side) {
        bt = max(p.extra.x * scale, 0.0f);
        br = max(p.extra.y * scale, 0.0f);
        bb = max(p.extra.z * scale, 0.0f);
        bl = max(p.extra.w * scale, 0.0f);
        if (is_hairline) {
            if (p.extra.x > 0.0f && bt < 1.0f) bt = 1.0f;
            if (p.extra.y > 0.0f && br < 1.0f) br = 1.0f;
            if (p.extra.z > 0.0f && bb < 1.0f) bb = 1.0f;
            if (p.extra.w > 0.0f && bl < 1.0f) bl = 1.0f;
        }
    } else {
        border_w = max(p.extra.x * scale, 0.0f);
        if (is_hairline && p.extra.x > 0.0f && border_w < 1.0f) {
            border_w = 1.0f;
        }
    }
    bool has_border = is_per_side ? ((bt + br + bb + bl) > 0.0f) : (border_w > 0.0f);

    float4 out_col;
    if (has_border) {
        float4 border;
        if ((p.flags & PRIM_FLAG_BORDER_GRADIENT) != 0u && p.extra_param_id > 0u && uint(p.extra_param_id) < u.brush_count) {
            border = eval_brush(brushes[p.extra_param_id], grad_stops, u.stop_count, local_dip);
            float d = ign_dither(px);
            border.rgb = clamp(border.rgb + d, 0.0f, border.a);
        } else {
            border = float4(resolve_extra_color(p, params, u.param_count));
        }
        float cov_in = 0.0f;
        float w_border = 0.0f;
        float fill_cov = 0.0f;
        if (is_per_side) {
            float2 in_half = max(float2(hx - (bl + br) * 0.5f, hy - (bt + bb) * 0.5f), 0.0f);
            if (in_half.x > 0.0f && in_half.y > 0.0f) {
                float2 in_center = center + float2((bl - br) * 0.5f, (bt - bb) * 0.5f);
                float d_in = sd_per_side_inner_box(in.local_px - in_center, in_half, float2(hx, hy), radii, bt, br, bb, bl, corner_style);
                cov_in = clamp(0.5f - d_in / aa, 0.0f, 1.0f);
            }
            w_border = max(cov_out - cov_in, 0.0f);
            fill_cov = cov_in;
        } else {
            cov_in = clamp(0.5f - (dist + border_w) / aa, 0.0f, 1.0f);
            w_border = max(cov_out - cov_in, 0.0f);
            uint8_t substyle = p.atlas_kind;
            if (substyle == BORDER_DOUBLE) {
                float bw3 = border_w * (1.0f / 3.0f);
                float cov_out1 = clamp(0.5f - (dist + bw3) / aa, 0.0f, 1.0f);
                float cov_in2 = clamp(0.5f - (dist + 2.0f * bw3) / aa, 0.0f, 1.0f);
                w_border = max(cov_out - cov_out1, 0.0f) + max(cov_in2 - cov_in, 0.0f);
                fill_cov = clamp(cov_out - w_border, 0.0f, 1.0f);
            } else if (substyle == BORDER_DASHED || substyle == BORDER_DOTTED) {
                float s_arc = rect_perimeter_arc(in.local_px - center, hx, hy);
                float period = max(p.extra.y * scale, border_w * 2.0f);
                float u_arc = s_arc + p.extra.w * scale;
                float cell_c = (floor(u_arc / period) + 0.5f) * period;
                float dx = u_arc - cell_c;
                if (substyle == BORDER_DASHED) {
                    float dash_w = (p.extra.z > 0.0f) ? min(p.extra.z * scale, period) : (period * 0.55f);
                    w_border *= clamp(0.5f - (fabs(dx) - dash_w * 0.5f) / aa, 0.0f, 1.0f);
                } else {
                    float r_dot = border_w * 0.5f;
                    float dy = dist + r_dot;
                    float dot_cov = clamp(0.5f - (length(float2(dx, dy)) - r_dot) / aa, 0.0f, 1.0f);
                    w_border = min(cov_out, dot_cov);
                }
                fill_cov = clamp(cov_out - w_border, 0.0f, 1.0f);
            } else {
                fill_cov = cov_in;
            }
        }
        float4 b = border * w_border;
        float f_w = max(cov_out - b.a, 0.0f);
        out_col = b + fill * f_w;
    } else {
        out_col = fill * cov_out;
    }
    return out_col * clip_cov;
}

inline float2 clamp_atlas_uv(float4 uv_rect, float2 norm_uv, float2 tex_size) {
    float2 s = uv_rect.xy + norm_uv * uv_rect.zw;
    float2 min_uv = uv_rect.xy + 0.5f;
    float2 max_uv = uv_rect.xy + max(uv_rect.zw - 0.5f, 0.5f);
    return clamp(s, min_uv, max_uv) / tex_size;
}

inline half sample_glyph_mask(
    texture2d<half> tex,
    sampler samp,
    float4 uv_rect,
    float2 norm_uv,
    float2 foot
) {
    float2 tex_size = float2(tex.get_width(), tex.get_height());
    float2 inv_size = 1.0f / tex_size;
    float2 s = uv_rect.xy + norm_uv * uv_rect.zw;
    float2 min_uv = uv_rect.xy + 0.5f;
    float2 max_uv = uv_rect.xy + max(uv_rect.zw - 0.5f, 0.5f);
    if (max(foot.x, foot.y) <= 1.5f) {
        return tex.sample(samp, clamp(s, min_uv, max_uv) * inv_size).r;
    }
    float2 half_off = min(foot * 0.25f, uv_rect.zw * 0.5f);
    half c0 = tex.sample(samp, clamp(s + float2(-half_off.x, -half_off.y), min_uv, max_uv) * inv_size).r;
    half c1 = tex.sample(samp, clamp(s + float2( half_off.x, -half_off.y), min_uv, max_uv) * inv_size).r;
    half c2 = tex.sample(samp, clamp(s + float2(-half_off.x,  half_off.y), min_uv, max_uv) * inv_size).r;
    half c3 = tex.sample(samp, clamp(s + float2( half_off.x,  half_off.y), min_uv, max_uv) * inv_size).r;
    return (c0 + c1 + c2 + c3) * 0.25h;
}

inline half4 sample_glyph_color(
    texture2d<half> tex,
    sampler samp,
    float4 uv_rect,
    float2 norm_uv,
    float2 foot
) {
    float2 tex_size = float2(tex.get_width(), tex.get_height());
    float2 inv_size = 1.0f / tex_size;
    float2 s = uv_rect.xy + norm_uv * uv_rect.zw;
    float2 min_uv = uv_rect.xy + 0.5f;
    float2 max_uv = uv_rect.xy + max(uv_rect.zw - 0.5f, 0.5f);
    if (max(foot.x, foot.y) <= 1.5f) {
        return tex.sample(samp, clamp(s, min_uv, max_uv) * inv_size);
    }
    float2 half_off = min(foot * 0.25f, uv_rect.zw * 0.5f);
    half4 c0 = tex.sample(samp, clamp(s + float2(-half_off.x, -half_off.y), min_uv, max_uv) * inv_size);
    half4 c1 = tex.sample(samp, clamp(s + float2( half_off.x, -half_off.y), min_uv, max_uv) * inv_size);
    half4 c2 = tex.sample(samp, clamp(s + float2(-half_off.x,  half_off.y), min_uv, max_uv) * inv_size);
    half4 c3 = tex.sample(samp, clamp(s + float2( half_off.x,  half_off.y), min_uv, max_uv) * inv_size);
    return (c0 + c1 + c2 + c3) * 0.25h;
}

fragment half4 fs_glyph_mask(
    QuadOut in [[stage_in]],
    device const PrimitiveGPU *prims [[buffer(0)]],
    device const LayerGPU *layers [[buffer(1)]],
    device const ParamEntryGPU *params [[buffer(2)]],
    constant FrameUniforms &u [[buffer(3)]],
    device const ClipNodeGPU *clips [[buffer(4)]],
    texture2d<half> atlasTex [[texture(0)]],
    texture2d<half> clipMaskTex [[texture(1)]],
    sampler samp [[sampler(0)]]
) {
    (void)params;
    float2 foot = fwidth(in.uv_rect.xy + in.norm_uv * in.uv_rect.zw);
    if (any(in.norm_uv < 0.0f) || any(in.norm_uv >= 1.0f)) {
        discard_fragment();
    }
    float clip_cov = 1.0f;
    if (kHasClip) {
        device const PrimitiveGPU &p = prims[in.prim_id];
        device const LayerGPU &layer = layers[p.layer_id];
        float2 px = in.position.xy + float2(u.pass_origin_x, u.pass_origin_y);
        clip_cov = eval_layer_clip(layer, clips, u.clip_count, u.scale, px, clipMaskTex, samp, u.flags);
        if (clip_cov <= 0.0f) {
            discard_fragment();
        }
    }
    half cov = sample_glyph_mask(atlasTex, samp, in.uv_rect, in.norm_uv, foot);
    if (cov <= 0.0h) {
        discard_fragment();
    }
    return in.color0 * (kHasClip ? (cov * half(clip_cov)) : cov);
}

fragment half4 fs_glyph_mask_bindless(
    QuadOut in [[stage_in]],
    device const PrimitiveGPU *prims [[buffer(0)]],
    device const LayerGPU *layers [[buffer(1)]],
    device const ParamEntryGPU *params [[buffer(2)]],
    constant FrameUniforms &u [[buffer(3)]],
    device const ClipNodeGPU *clips [[buffer(4)]],
    texture2d<half> clipMaskTex [[texture(1)]],
    array<texture2d<half>, 64> bindlessTex [[texture(2)]],
    sampler samp [[sampler(0)]]
) {
    (void)params;
    float2 foot = fwidth(in.uv_rect.xy + in.norm_uv * in.uv_rect.zw);
    if (any(in.norm_uv < 0.0f) || any(in.norm_uv >= 1.0f)) {
        discard_fragment();
    }
    device const PrimitiveGPU &p = prims[in.prim_id];
    float clip_cov = 1.0f;
    if (kHasClip) {
        device const LayerGPU &layer = layers[p.layer_id];
        float2 px = in.position.xy + float2(u.pass_origin_x, u.pass_origin_y);
        clip_cov = eval_layer_clip(layer, clips, u.clip_count, u.scale, px, clipMaskTex, samp, u.flags);
        if (clip_cov <= 0.0f) {
            discard_fragment();
        }
    }
    texture2d<half> atlasTex = bindlessTex[min(uint(p.aux_id), 63u)];
    half cov = sample_glyph_mask(atlasTex, samp, in.uv_rect, in.norm_uv, foot);
    if (cov <= 0.0h) {
        discard_fragment();
    }
    return in.color0 * (kHasClip ? (cov * half(clip_cov)) : cov);
}

inline half4 eval_ui_batch_sdf(UIBatchOut in, float clip_cov) {
    if (in.kind == PRIM_KIND_SHADOW) {
        float2 half_size = max(in.center_half.zw + in.extra_px.y, 0.0f);
        float4 s_radii = max(in.radii + in.extra_px.y, 0.0f);
        float d = sd_rounded_box(in.local_px - in.center_half.xy, half_size, s_radii);
        float cov = eval_shadow_cov(d, in.extra_px.x);
        if (cov <= 0.0f) {
            discard_fragment();
        }
        return in.color0 * half(kHasClip ? (cov * clip_cov) : cov);
    }

    float dist = sd_rounded_box(in.local_px - in.center_half.xy, in.center_half.zw, in.radii);
    float cov_out = clamp(0.5f - dist, 0.0f, 1.0f);
    if (cov_out <= 0.0f) {
        discard_fragment();
    }

    half4 out_col;
    if (in.extra_px.x > 0.0f) {
        float cov_in = clamp(0.5f - (dist + in.extra_px.x), 0.0f, 1.0f);
        float w_border = max(cov_out - cov_in, 0.0f);
        half4 b = in.color1 * half(w_border);
        half f_w = max(half(cov_out) - b.a, half(0.0h));
        out_col = b + in.color0 * f_w;
    } else {
        out_col = in.color0 * half(cov_out);
    }
    return kHasClip ? (out_col * half(clip_cov)) : out_col;
}

fragment half4 fs_ui_batch(
    UIBatchOut in [[stage_in]],
    device const PrimitiveGPU *prims [[buffer(0)]],
    device const LayerGPU *layers [[buffer(1)]],
    device const ParamEntryGPU *params [[buffer(2)]],
    constant FrameUniforms &u [[buffer(3)]],
    device const ClipNodeGPU *clips [[buffer(4)]],
    texture2d<half> atlasTex [[texture(0)]],
    texture2d<half> clipMaskTex [[texture(1)]],
    sampler samp [[sampler(0)]]
) {
    (void)params;
    if (in.kind == PRIM_KIND_GLYPH && (any(in.norm_uv < 0.0f) || any(in.norm_uv >= 1.0f))) {
        discard_fragment();
    }
    float clip_cov = 1.0f;
    if (kHasClip) {
        device const PrimitiveGPU &p = prims[in.prim_id];
        device const LayerGPU &layer = layers[p.layer_id];
        float2 px = in.position.xy + float2(u.pass_origin_x, u.pass_origin_y);
        clip_cov = eval_layer_clip(layer, clips, u.clip_count, u.scale, px, clipMaskTex, samp, u.flags);
        if (clip_cov <= 0.0f) {
            discard_fragment();
        }
    }
    if (in.kind == PRIM_KIND_GLYPH) {
        float2 foot = fwidth(in.uv_rect.xy + in.norm_uv * in.uv_rect.zw);
        half cov = sample_glyph_mask(atlasTex, samp, in.uv_rect, in.norm_uv, foot);
        if (cov <= 0.0h) {
            discard_fragment();
        }
        return in.color0 * (kHasClip ? (cov * half(clip_cov)) : cov);
    }
    return eval_ui_batch_sdf(in, clip_cov);
}

fragment half4 fs_ui_batch_bindless(
    UIBatchOut in [[stage_in]],
    device const PrimitiveGPU *prims [[buffer(0)]],
    device const LayerGPU *layers [[buffer(1)]],
    device const ParamEntryGPU *params [[buffer(2)]],
    constant FrameUniforms &u [[buffer(3)]],
    device const ClipNodeGPU *clips [[buffer(4)]],
    texture2d<half> clipMaskTex [[texture(1)]],
    array<texture2d<half>, 64> bindlessTex [[texture(2)]],
    sampler samp [[sampler(0)]]
) {
    (void)params;
    if (in.kind == PRIM_KIND_GLYPH && (any(in.norm_uv < 0.0f) || any(in.norm_uv >= 1.0f))) {
        discard_fragment();
    }
    float clip_cov = 1.0f;
    if (kHasClip) {
        device const PrimitiveGPU &p = prims[in.prim_id];
        device const LayerGPU &layer = layers[p.layer_id];
        float2 px = in.position.xy + float2(u.pass_origin_x, u.pass_origin_y);
        clip_cov = eval_layer_clip(layer, clips, u.clip_count, u.scale, px, clipMaskTex, samp, u.flags);
        if (clip_cov <= 0.0f) {
            discard_fragment();
        }
    }
    if (in.kind == PRIM_KIND_GLYPH) {
        texture2d<half> atlasTex = bindlessTex[min(uint(in.aux_id), 63u)];
        float2 foot = fwidth(in.uv_rect.xy + in.norm_uv * in.uv_rect.zw);
        half cov = sample_glyph_mask(atlasTex, samp, in.uv_rect, in.norm_uv, foot);
        if (cov <= 0.0h) {
            discard_fragment();
        }
        return in.color0 * (kHasClip ? (cov * half(clip_cov)) : cov);
    }
    return eval_ui_batch_sdf(in, clip_cov);
}

fragment half4 fs_glyph_color(
    QuadOut in [[stage_in]],
    device const PrimitiveGPU *prims [[buffer(0)]],
    device const LayerGPU *layers [[buffer(1)]],
    device const ParamEntryGPU *params [[buffer(2)]],
    constant FrameUniforms &u [[buffer(3)]],
    device const ClipNodeGPU *clips [[buffer(4)]],
    texture2d<half> atlasTex [[texture(0)]],
    texture2d<half> clipMaskTex [[texture(1)]],
    sampler samp [[sampler(0)]]
) {
    (void)params;
    float2 foot = fwidth(in.uv_rect.xy + in.norm_uv * in.uv_rect.zw);
    if (any(in.norm_uv < 0.0f) || any(in.norm_uv >= 1.0f)) {
        discard_fragment();
    }
    float clip_cov = 1.0f;
    if (kHasClip) {
        device const PrimitiveGPU &p = prims[in.prim_id];
        device const LayerGPU &layer = layers[p.layer_id];
        float2 px = in.position.xy + float2(u.pass_origin_x, u.pass_origin_y);
        clip_cov = eval_layer_clip(layer, clips, u.clip_count, u.scale, px, clipMaskTex, samp, u.flags);
        if (clip_cov <= 0.0f) {
            discard_fragment();
        }
    }
    half4 c = sample_glyph_color(atlasTex, samp, in.uv_rect, in.norm_uv, foot);
    if (c.a <= 0.0h) {
        discard_fragment();
    }
    return c * in.color0 * (kHasClip ? half(clip_cov) : 1.0h);
}

fragment half4 fs_glyph_color_bindless(
    QuadOut in [[stage_in]],
    device const PrimitiveGPU *prims [[buffer(0)]],
    device const LayerGPU *layers [[buffer(1)]],
    device const ParamEntryGPU *params [[buffer(2)]],
    constant FrameUniforms &u [[buffer(3)]],
    device const ClipNodeGPU *clips [[buffer(4)]],
    texture2d<half> clipMaskTex [[texture(1)]],
    array<texture2d<half>, 64> bindlessTex [[texture(2)]],
    sampler samp [[sampler(0)]]
) {
    (void)params;
    float2 foot = fwidth(in.uv_rect.xy + in.norm_uv * in.uv_rect.zw);
    if (any(in.norm_uv < 0.0f) || any(in.norm_uv >= 1.0f)) {
        discard_fragment();
    }
    device const PrimitiveGPU &p = prims[in.prim_id];
    float clip_cov = 1.0f;
    if (kHasClip) {
        device const LayerGPU &layer = layers[p.layer_id];
        float2 px = in.position.xy + float2(u.pass_origin_x, u.pass_origin_y);
        clip_cov = eval_layer_clip(layer, clips, u.clip_count, u.scale, px, clipMaskTex, samp, u.flags);
        if (clip_cov <= 0.0f) {
            discard_fragment();
        }
    }
    texture2d<half> atlasTex = bindlessTex[min(uint(p.aux_id), 63u)];
    half4 c = sample_glyph_color(atlasTex, samp, in.uv_rect, in.norm_uv, foot);
    if (c.a <= 0.0h) {
        discard_fragment();
    }
    return c * in.color0 * (kHasClip ? half(clip_cov) : 1.0h);
}

fragment SubpixelOut fs_glyph_subpixel(
    QuadOut in [[stage_in]],
    device const PrimitiveGPU *prims [[buffer(0)]],
    device const LayerGPU *layers [[buffer(1)]],
    device const ParamEntryGPU *params [[buffer(2)]],
    constant FrameUniforms &u [[buffer(3)]],
    device const ClipNodeGPU *clips [[buffer(4)]],
    texture2d<half> atlasTex [[texture(0)]],
    texture2d<half> clipMaskTex [[texture(1)]],
    sampler samp [[sampler(0)]]
) {
    if (any(in.norm_uv < 0.0f) || any(in.norm_uv >= 1.0f)) {
        discard_fragment();
    }
    device const PrimitiveGPU &p = prims[in.prim_id];
    device const LayerGPU &layer = layers[p.layer_id];

    float clip_cov = layer.opacity;
    if (kHasClip) {
        float2 px = in.position.xy + float2(u.pass_origin_x, u.pass_origin_y);
        clip_cov *= eval_layer_clip(layer, clips, u.clip_count, u.scale, px, clipMaskTex, samp, u.flags);
        if (clip_cov <= 0.0f) {
            discard_fragment();
        }
    }
    float2 uv = clamp_atlas_uv(in.uv_rect, in.norm_uv, float2(atlasTex.get_width(), atlasTex.get_height()));
    float3 m = float3(atlasTex.sample(samp, uv).rgb);
    float ma = max(m.r, max(m.g, m.b));
    if (ma <= 0.0f) {
        discard_fragment();
    }
    float4 ink = float4(resolve_color(p, params, u.param_count));
    SubpixelOut out;
    out.color = float4(ink.rgb * m, ink.a * ma) * clip_cov;
    out.mask  = float4(ink.a * m, ink.a * ma) * clip_cov;
    return out;
}

inline float sd_quad_bezier(float2 pos, float2 A, float2 B, float2 C) {
    float2 a = B - A;
    float2 b = (C - B) - a;
    float2 c = a * 2.0f;
    float2 d = A - pos;
    float bb = dot(b, b);
    float2 e = C - A;
    float ee = dot(e, e);
    float coord2 = max(dot(A, A), dot(C, C));
    if (bb <= max(ee * 1e-6f, coord2 * 1e-11f) || bb < 1e-12f) {
        float t = (ee > 1e-12f) ? clamp(dot(pos - A, e) / ee, 0.0f, 1.0f) : 0.0f;
        return length((A + e * t) - pos);
    }
    float kk = 1.0f / bb;
    float kx = kk * dot(a, b);
    float ky = kk * (2.0f * dot(a, a) + dot(d, b)) / 3.0f;
    float kz = kk * dot(d, a);
    float res = 0.0f;
    float p = ky - kx * kx;
    float p3 = p * p * p;
    float q = kx * (2.0f * kx * kx - 3.0f * ky) + kz;
    float h = q * q + 4.0f * p3;
    if (h >= 0.0f) {
        h = sqrt(h);
        float2 x = (float2(h, -h) - q) * 0.5f;
        float2 uv = float2(
            (fabs(x.x) > 1e-20f) ? (sign(x.x) * pow(fabs(x.x), 1.0f / 3.0f)) : 0.0f,
            (fabs(x.y) > 1e-20f) ? (sign(x.y) * pow(fabs(x.y), 1.0f / 3.0f)) : 0.0f
        );
        float t = clamp(uv.x + uv.y - kx, 0.0f, 1.0f);
        float2 dp = d + (c + b * t) * t;
        res = dot(dp, dp);
    } else {
        float z = sqrt(-p);
        float v = acos(clamp(q / (p * z * 2.0f), -1.0f, 1.0f)) / 3.0f;
        float m = cos(v);
        float n = sin(v) * 1.732050808f;
        float3 t = clamp(float3(m + m, -n - m, n - m) * z - kx, 0.0f, 1.0f);
        float2 qx = d + (c + b * t.x) * t.x;
        float2 qy = d + (c + b * t.y) * t.y;
        res = min(dot(qx, qx), dot(qy, qy));
    }
    return sqrt(res);
}

inline bool solve_quad_roots(float y0, float y1, float y2, uint32_t mask, thread float &t1, thread float &t2) {
    float disc2 = y1 * y1 - y0 * y2;
    if (mask == 3u && disc2 <= 0.0f) {
        return false;
    }
    float a = y0 - 2.0f * y1 + y2;
    float b = y0 - y1;
    float c = y0;
    float disc = sqrt(max(disc2, 0.0f));
    if (b >= 0.0f) {
        float denom = b + disc;
        t1 = (denom > 1e-20f) ? clamp(c / denom, 0.0f, 1.0f) : 0.0f;
        t2 = (fabs(a) > 1e-20f) ? clamp(denom / a, 0.0f, 1.0f) : t1;
    } else {
        float denom = b - disc;
        t2 = (denom < -1e-20f) ? clamp(c / denom, 0.0f, 1.0f) : 0.0f;
        t1 = (fabs(a) > 1e-20f) ? clamp(denom / a, 0.0f, 1.0f) : t2;
    }
    return true;
}

inline float eval_curve_fill(
    float2 q,
    float px_per_unit,
    bool even_odd,
    CurveShapeGPU shape,
    device const CurveSegGPU *segs,
    device const CurveBandGPU *bands,
    device const uint32_t *indices
) {
    uint32_t h_count = shape.counts & 0xffu;
    uint32_t v_count = (shape.counts >> 8u) & 0xffu;
    float4 bbox = shape.bbox;

    float inv_px = 1.0f / px_per_unit;
    float w_h = 0.0f;
    float min_dh = 1e6f;
    if (h_count > 0u && q.y >= bbox.y - 1e-4f && q.y <= bbox.w + 1e-4f) {
        float span_y = max(bbox.w - bbox.y, 1e-6f);
        int hb = clamp(int(floor((q.y - bbox.y) / span_y * float(h_count))), 0, int(h_count) - 1);
        CurveBandGPU band = bands[shape.h_band_start + uint32_t(hb)];
        for (uint32_t i = 0u; i < band.count; i++) {
            CurveSegGPU s = segs[indices[band.start + i]];
            float2 p0 = s.p0 - q;
            float2 p1 = s.p1 - q;
            float2 p2 = s.p2 - q;
            if (max(p0.x, max(p1.x, p2.x)) < -inv_px) {
                break;
            }
            uint32_t code = ((p0.y > 0.0f) ? 1u : 0u) | ((p1.y > 0.0f) ? 2u : 0u) | ((p2.y > 0.0f) ? 4u : 0u);
            uint32_t mask = (0x2E74u >> (code * 2u)) & 3u;
            if (mask == 0u) {
                continue;
            }
            if (min(p0.x, min(p1.x, p2.x)) >= inv_px) {
                if (mask == 1u) {
                    w_h -= 1.0f;
                } else if (mask == 2u) {
                    w_h += 1.0f;
                }
                continue;
            }
            float t1 = 0.0f, t2 = 0.0f;
            if (!solve_quad_roots(p0.y, p1.y, p2.y, mask, t1, t2)) {
                continue;
            }
            if ((mask & 1u) != 0u) {
                float x1 = (p0.x - 2.0f * p1.x + p2.x) * t1 * t1 - 2.0f * (p0.x - p1.x) * t1 + p0.x;
                w_h -= clamp(0.5f + x1 * px_per_unit, 0.0f, 1.0f);
                min_dh = min(min_dh, fabs(x1) * px_per_unit);
            }
            if ((mask & 2u) != 0u) {
                float x2 = (p0.x - 2.0f * p1.x + p2.x) * t2 * t2 - 2.0f * (p0.x - p1.x) * t2 + p0.x;
                w_h += clamp(0.5f + x2 * px_per_unit, 0.0f, 1.0f);
                min_dh = min(min_dh, fabs(x2) * px_per_unit);
            }
        }
    }

    float w_v = 0.0f;
    float min_dv = 1e6f;
    if (v_count > 0u && q.x >= bbox.x - 1e-4f && q.x <= bbox.z + 1e-4f) {
        float span_x = max(bbox.z - bbox.x, 1e-6f);
        int vb = clamp(int(floor((q.x - bbox.x) / span_x * float(v_count))), 0, int(v_count) - 1);
        CurveBandGPU band = bands[shape.v_band_start + uint32_t(vb)];
        for (uint32_t i = 0u; i < band.count; i++) {
            CurveSegGPU s = segs[indices[band.start + i]];
            float2 p0 = s.p0 - q;
            float2 p1 = s.p1 - q;
            float2 p2 = s.p2 - q;
            if (max(p0.y, max(p1.y, p2.y)) < -inv_px) {
                break;
            }
            uint32_t code = ((p0.x > 0.0f) ? 1u : 0u) | ((p1.x > 0.0f) ? 2u : 0u) | ((p2.x > 0.0f) ? 4u : 0u);
            uint32_t mask = (0x2E74u >> (code * 2u)) & 3u;
            if (mask == 0u) {
                continue;
            }
            if (min(p0.y, min(p1.y, p2.y)) >= inv_px) {
                if (mask == 1u) {
                    w_v -= 1.0f;
                } else if (mask == 2u) {
                    w_v += 1.0f;
                }
                continue;
            }
            float t1 = 0.0f, t2 = 0.0f;
            if (!solve_quad_roots(p0.x, p1.x, p2.x, mask, t1, t2)) {
                continue;
            }
            if ((mask & 1u) != 0u) {
                float y1 = (p0.y - 2.0f * p1.y + p2.y) * t1 * t1 - 2.0f * (p0.y - p1.y) * t1 + p0.y;
                w_v -= clamp(0.5f + y1 * px_per_unit, 0.0f, 1.0f);
                min_dv = min(min_dv, fabs(y1) * px_per_unit);
            }
            if ((mask & 2u) != 0u) {
                float y2 = (p0.y - 2.0f * p1.y + p2.y) * t2 * t2 - 2.0f * (p0.y - p1.y) * t2 + p0.y;
                w_v += clamp(0.5f + y2 * px_per_unit, 0.0f, 1.0f);
                min_dv = min(min_dv, fabs(y2) * px_per_unit);
            }
        }
    }

    float cov_h, cov_v;
    if (even_odd) {
        cov_h = 1.0f - fabs(fmod(fabs(w_h), 2.0f) - 1.0f);
        cov_v = 1.0f - fabs(fmod(fabs(w_v), 2.0f) - 1.0f);
    } else {
        cov_h = clamp(fabs(w_h), 0.0f, 1.0f);
        cov_v = clamp(fabs(w_v), 0.0f, 1.0f);
    }
    float wh = clamp(1.0f - max(min_dh - 0.5f, 0.0f), 0.0f, 1.0f) + 1e-4f;
    float wv = clamp(1.0f - max(min_dv - 0.5f, 0.0f), 0.0f, 1.0f) + 1e-4f;
    return (cov_h * wh + cov_v * wv) / (wh + wv);
}

inline CurveOut emit_curve_ex(
    uint vid,
    uint pid,
    float z_override,
    bool use_z_override,
    device const PrimitiveGPU *prims,
    device const LayerGPU *layers,
    device const ParamEntryGPU *params,
    device const Transform3DGPU *xforms3d,
    constant FrameUniforms &u
) {
    QuadOut qo = emit_quad_ex(vid, pid, z_override, use_z_override, prims, layers, params, xforms3d, u, 1.0f);
    device const PrimitiveGPU &p = prims[pid];
    device const LayerGPU &layer = layers[p.layer_id];
    float scale = max(u.scale, 1e-6f);
    float2 local_dip = qo.local_px / scale;
    float2 d = local_dip - p.extra.xy;
    float layer_scale = 0.5f * (
        length(float2(layer.transform[0], layer.transform[1])) +
        length(float2(layer.transform[2], layer.transform[3]))
    );

    CurveOut out;
    out.position = qo.position;
    out.q = float2(
        p.uv_or_radii.x * d.x + p.uv_or_radii.z * d.y,
        p.uv_or_radii.y * d.x + p.uv_or_radii.w * d.y
    );
    out.local_dip = local_dip;
    out.color0 = qo.color0;
    out.px_per_unit = max(scale * max(layer_scale, 1e-4f) * max(p.extra.w, 1e-4f), 1e-4f);
    out.half_stroke = p.extra.z;
    out.prim_id = pid;
    out.shape_meta = uint32_t(p.aux_id) | (uint32_t(p.atlas_kind) << 16u) | (((p.flags & PRIM_FLAG_GRADIENT) != 0u) ? (1u << 24u) : 0u);
    return out;
}

vertex CurveOut vs_curve(
    uint vid [[vertex_id]],
    uint iid [[instance_id]],
    device const PrimitiveGPU *prims [[buffer(0)]],
    device const LayerGPU *layers [[buffer(1)]],
    device const ParamEntryGPU *params [[buffer(2)]],
    device const Transform3DGPU *xforms3d [[buffer(3)]],
    constant FrameUniforms &u [[buffer(4)]]
) {
    return emit_curve_ex(vid, iid, 0.0f, false, prims, layers, params, xforms3d, u);
}

vertex CurveOut vs_curve_indexed(
    uint vid [[vertex_id]],
    uint iid [[instance_id]],
    device const PrimitiveGPU *prims [[buffer(0)]],
    device const LayerGPU *layers [[buffer(1)]],
    device const ParamEntryGPU *params [[buffer(2)]],
    device const Transform3DGPU *xforms3d [[buffer(3)]],
    constant FrameUniforms &u [[buffer(4)]],
    device const uint32_t *visIndices [[buffer(5)]],
    device const float *visDepths [[buffer(6)]]
) {
    return emit_curve_ex(vid, visIndices[iid], visDepths[iid], true, prims, layers, params, xforms3d, u);
}

fragment half4 fs_curve(
    CurveOut in [[stage_in]],
    device const PrimitiveGPU *prims [[buffer(0)]],
    device const LayerGPU *layers [[buffer(1)]],
    device const ParamEntryGPU *params [[buffer(2)]],
    constant FrameUniforms &u [[buffer(3)]],
    device const ClipNodeGPU *clips [[buffer(4)]],
    device const BrushGPU *brushes [[buffer(5)]],
    device const GradientStopGPU *grad_stops [[buffer(6)]],
    device const CurveShapeGPU *curve_shapes [[buffer(7)]],
    device const CurveSegGPU *curve_segs [[buffer(8)]],
    device const CurveBandGPU *curve_bands [[buffer(9)]],
    device const uint32_t *curve_indices [[buffer(10)]],
    texture2d<half> clipMaskTex [[texture(1)]],
    sampler samp [[sampler(0)]]
) {
    (void)params;
    float clip_cov = 1.0f;
    if (kHasClip) {
        device const PrimitiveGPU &p = prims[in.prim_id];
        device const LayerGPU &layer = layers[p.layer_id];
        float2 px = in.position.xy + float2(u.pass_origin_x, u.pass_origin_y);
        clip_cov = eval_layer_clip(layer, clips, u.clip_count, u.scale, px, clipMaskTex, samp, u.flags);
        if (clip_cov <= 0.0f) {
            discard_fragment();
        }
    }

    float2 q = in.q;
    float px_per_unit = in.px_per_unit;
    uint32_t shape_id = in.shape_meta & 0xffffu;
    uint32_t mode = (in.shape_meta >> 16u) & 0xffu;
    bool has_gradient = (in.shape_meta & (1u << 24u)) != 0u;

    CurveShapeGPU shape = curve_shapes[shape_id];
    float cov = 0.0f;
    if (mode == 2u) {
        float half_stroke = in.half_stroke;
        float pad = half_stroke + 1.5f / px_per_unit;
        float4 bbox = shape.bbox;
        if (q.x < bbox.x - pad || q.x > bbox.z + pad || q.y < bbox.y - pad || q.y > bbox.w + pad) {
            discard_fragment();
        }
        uint32_t h_count = shape.counts & 0xffu;
        float min_d = 1e9f;
        if (h_count > 0u) {
            float span_y = max(bbox.w - bbox.y, 1e-6f);
            int b0 = clamp(int(floor((q.y - pad - bbox.y) / span_y * float(h_count))), 0, int(h_count) - 1);
            int b1 = clamp(int(floor((q.y + pad - bbox.y) / span_y * float(h_count))), 0, int(h_count) - 1);
            for (int b = b0; b <= b1; b++) {
                CurveBandGPU band = curve_bands[shape.h_band_start + uint32_t(b)];
                for (uint32_t i = 0u; i < band.count; i++) {
                    CurveSegGPU s = curve_segs[curve_indices[band.start + i]];
                    float max_x = max(s.p0.x, max(s.p1.x, s.p2.x));
                    if (max_x < q.x - pad) {
                        break;
                    }
                    float min_x = min(s.p0.x, min(s.p1.x, s.p2.x));
                    if (min_x > q.x + pad) {
                        continue;
                    }
                    min_d = min(min_d, sd_quad_bezier(q, s.p0, s.p1, s.p2));
                }
            }
        }
        cov = clamp(0.5f - (min_d - half_stroke) * px_per_unit, 0.0f, 1.0f);
    } else {
        float pad = 1.0f / px_per_unit;
        float4 bbox = shape.bbox;
        if (q.x < bbox.x - pad || q.x > bbox.z + pad || q.y < bbox.y - pad || q.y > bbox.w + pad) {
            discard_fragment();
        }
        cov = eval_curve_fill(q, px_per_unit, mode == 1u, shape, curve_segs, curve_bands, curve_indices);
    }

    if (cov <= 0.0f) {
        discard_fragment();
    }
    half4 col = in.color0;
    if (has_gradient) {
        device const PrimitiveGPU &p = prims[in.prim_id];
        if (p.extra_param_id > 0u && uint(p.extra_param_id) < u.brush_count) {
            device const LayerGPU &layer = layers[p.layer_id];
            col = half4(eval_brush(brushes[p.extra_param_id], grad_stops, u.stop_count, in.local_dip) * layer.opacity);
        }
    }
    return col * half(cov * clip_cov);
}

fragment half4 fs_image(
    QuadOut in [[stage_in]],
    device const PrimitiveGPU *prims [[buffer(0)]],
    device const LayerGPU *layers [[buffer(1)]],
    device const ParamEntryGPU *params [[buffer(2)]],
    constant FrameUniforms &u [[buffer(3)]],
    device const ClipNodeGPU *clips [[buffer(4)]],
    texture2d<half> imgTex [[texture(0)]],
    texture2d<half> clipMaskTex [[texture(1)]],
    sampler sampLinear [[sampler(0)]],
    sampler sampNearest [[sampler(1)]]
) {
    (void)params;
    device const PrimitiveGPU &p = prims[in.prim_id];
    device const LayerGPU &layer = layers[p.layer_id];
    float scale = u.scale;
    bool is_3d = (layer.flags & LAYER_FLAG_TRANSFORM_3D) != 0u;

    float hx = p.bounds.z * 0.5f * scale;
    float hy = p.bounds.w * 0.5f * scale;
    float2 center = p.bounds.xy * scale + float2(hx, hy);
    float4 radii = max(p.extra * scale, 0.0f);
    bool has_radii = radii.x > 0.0f || radii.y > 0.0f || radii.z > 0.0f || radii.w > 0.0f;
    uint img_corner = corner_style_from_prim(p.flags);
    float2 img_p = in.local_px - center;
    float img_d = has_radii ? sd_box(img_p, float2(hx, hy), radii, img_corner) : 0.0f;
    float2 dpdx = dfdx(in.local_px);
    float2 dpdy = dfdy(in.local_px);
    float edge_aa = (is_3d && has_radii) ? sd_box_aa(img_p, float2(hx, hy), radii, img_corner, img_d, dpdx, dpdy) : 1.0f;

    float clip_cov = 1.0f;
    if (kHasClip) {
        float2 px = in.position.xy + float2(u.pass_origin_x, u.pass_origin_y);
        clip_cov = eval_layer_clip(layer, clips, u.clip_count, scale, px, clipMaskTex, sampLinear, u.flags);
        if (clip_cov <= 0.0f) {
            discard_fragment();
        }
    }

    float edge_cov = 1.0f;
    if (has_radii) {
        edge_cov = clamp(0.5f - img_d / edge_aa, 0.0f, 1.0f);
    } else if (any(in.norm_uv < 0.0f) || any(in.norm_uv >= 1.0f)) {
        edge_cov = 0.0f;
    }
    if (edge_cov <= 0.0f) {
        discard_fragment();
    }

    float tw = float(imgTex.get_width());
    float th = float(imgTex.get_height());
    float4 uv_rect = in.uv_rect;
    if (uv_rect.z <= 0.0f || uv_rect.w <= 0.0f) {
        uv_rect = float4(0.0f, 0.0f, tw, th);
    } else if ((p.flags & PRIM_FLAG_NORMALIZED_UV) != 0u ||
               (uv_rect.x >= 0.0f && uv_rect.y >= 0.0f &&
                uv_rect.x + uv_rect.z <= 1.0001f && uv_rect.y + uv_rect.w <= 1.0001f &&
                (tw > 1.0f || th > 1.0f))) {
        uv_rect = float4(uv_rect.x * tw, uv_rect.y * th, uv_rect.z * tw, uv_rect.w * th);
    }
    float2 uv = clamp_atlas_uv(uv_rect, in.norm_uv, float2(tw, th));
    half4 sample_col = ((p.flags & PRIM_FLAG_FILTER_NEAREST) != 0u)
        ? imgTex.sample(sampNearest, uv)
        : imgTex.sample(sampLinear, uv);

    return sample_col * in.color0 * half(kHasClip ? (edge_cov * clip_cov) : edge_cov);
}

fragment half4 fs_image_ycbcr(
    QuadOut in [[stage_in]],
    device const PrimitiveGPU *prims [[buffer(0)]],
    device const LayerGPU *layers [[buffer(1)]],
    device const ParamEntryGPU *params [[buffer(2)]],
    constant FrameUniforms &u [[buffer(3)]],
    device const ClipNodeGPU *clips [[buffer(4)]],
    texture2d<half> texY [[texture(0)]],
    texture2d<half> clipMaskTex [[texture(1)]],
    texture2d<half> texUV [[texture(2)]],
    sampler sampLinear [[sampler(0)]],
    sampler sampNearest [[sampler(1)]]
) {
    (void)params;
    device const PrimitiveGPU &p = prims[in.prim_id];
    device const LayerGPU &layer = layers[p.layer_id];
    float scale = u.scale;
    bool is_3d = (layer.flags & LAYER_FLAG_TRANSFORM_3D) != 0u;

    float hx = p.bounds.z * 0.5f * scale;
    float hy = p.bounds.w * 0.5f * scale;
    float2 center = p.bounds.xy * scale + float2(hx, hy);
    float4 radii = max(p.extra * scale, 0.0f);
    bool has_radii = radii.x > 0.0f || radii.y > 0.0f || radii.z > 0.0f || radii.w > 0.0f;
    uint img_corner = corner_style_from_prim(p.flags);
    float2 img_p = in.local_px - center;
    float img_d = has_radii ? sd_box(img_p, float2(hx, hy), radii, img_corner) : 0.0f;
    float2 dpdx = dfdx(in.local_px);
    float2 dpdy = dfdy(in.local_px);
    float edge_aa = (is_3d && has_radii) ? sd_box_aa(img_p, float2(hx, hy), radii, img_corner, img_d, dpdx, dpdy) : 1.0f;

    float clip_cov = 1.0f;
    if (kHasClip) {
        float2 px = in.position.xy + float2(u.pass_origin_x, u.pass_origin_y);
        clip_cov = eval_layer_clip(layer, clips, u.clip_count, scale, px, clipMaskTex, sampLinear, u.flags);
        if (clip_cov <= 0.0f) {
            discard_fragment();
        }
    }

    float edge_cov = 1.0f;
    if (has_radii) {
        edge_cov = clamp(0.5f - img_d / edge_aa, 0.0f, 1.0f);
    } else if (any(in.norm_uv < 0.0f) || any(in.norm_uv >= 1.0f)) {
        edge_cov = 0.0f;
    }
    if (edge_cov <= 0.0f) {
        discard_fragment();
    }

    float tw = float(texY.get_width());
    float th = float(texY.get_height());
    float4 uv_rect = in.uv_rect;
    if (uv_rect.z <= 0.0f || uv_rect.w <= 0.0f) {
        uv_rect = float4(0.0f, 0.0f, tw, th);
    } else if ((p.flags & PRIM_FLAG_NORMALIZED_UV) != 0u ||
               (uv_rect.x >= 0.0f && uv_rect.y >= 0.0f &&
                uv_rect.x + uv_rect.z <= 1.0001f && uv_rect.y + uv_rect.w <= 1.0001f &&
                (tw > 1.0f || th > 1.0f))) {
        uv_rect = float4(uv_rect.x * tw, uv_rect.y * th, uv_rect.z * tw, uv_rect.w * th);
    }
    float2 uv = clamp_atlas_uv(uv_rect, in.norm_uv, float2(tw, th));
    bool nearest = (p.flags & PRIM_FLAG_FILTER_NEAREST) != 0u;
    float y_val = float(nearest ? texY.sample(sampNearest, uv).r : texY.sample(sampLinear, uv).r);
    float2 uv_samp = float2(nearest ? texUV.sample(sampNearest, uv).rg : texUV.sample(sampLinear, uv).rg);

    uint ycbcr_cfg = u.image_is_a8;
    uint cs = ycbcr_cfg & 3u;
    bool full_range = (ycbcr_cfg & 4u) != 0u;
    float y, cb, cr;
    if (full_range) {
        y = y_val;
        cb = uv_samp.x - 0.5f;
        cr = uv_samp.y - 0.5f;
    } else {
        y = clamp((y_val - 16.0f / 255.0f) * (255.0f / 219.0f), 0.0f, 1.0f);
        cb = (uv_samp.x - 128.0f / 255.0f) * (255.0f / 224.0f);
        cr = (uv_samp.y - 128.0f / 255.0f) * (255.0f / 224.0f);
    }
    float3 rgb;
    if (cs == 1u) { // BT.601
        rgb = float3(
            y + 1.402f * cr,
            y - 0.34413629f * cb - 0.71413629f * cr,
            y + 1.772f * cb
        );
    } else if (cs == 2u) { // BT.2020
        rgb = float3(
            y + 1.4746f * cr,
            y - 0.16455313f * cb - 0.57135313f * cr,
            y + 1.8814f * cb
        );
    } else { // BT.709
        rgb = float3(
            y + 1.5748f * cr,
            y - 0.18732427f * cb - 0.46812427f * cr,
            y + 1.8556f * cb
        );
    }
    rgb = clamp(rgb, 0.0f, 1.0f);
    half4 sample_col = half4(half3(rgb), half(1.0f));
    return sample_col * in.color0 * half(kHasClip ? (edge_cov * clip_cov) : edge_cov);
}

fragment half4 fs_image_bindless(
    QuadOut in [[stage_in]],
    device const PrimitiveGPU *prims [[buffer(0)]],
    device const LayerGPU *layers [[buffer(1)]],
    device const ParamEntryGPU *params [[buffer(2)]],
    constant FrameUniforms &u [[buffer(3)]],
    device const ClipNodeGPU *clips [[buffer(4)]],
    texture2d<half> clipMaskTex [[texture(1)]],
    array<texture2d<half>, 64> bindlessTex [[texture(2)]],
    sampler sampLinear [[sampler(0)]],
    sampler sampNearest [[sampler(1)]]
) {
    (void)params;
    device const PrimitiveGPU &p = prims[in.prim_id];
    device const LayerGPU &layer = layers[p.layer_id];
    float scale = u.scale;
    bool is_3d = (layer.flags & LAYER_FLAG_TRANSFORM_3D) != 0u;

    float hx = p.bounds.z * 0.5f * scale;
    float hy = p.bounds.w * 0.5f * scale;
    float2 center = p.bounds.xy * scale + float2(hx, hy);
    float4 radii = max(p.extra * scale, 0.0f);
    bool has_radii = radii.x > 0.0f || radii.y > 0.0f || radii.z > 0.0f || radii.w > 0.0f;
    uint img_corner = corner_style_from_prim(p.flags);
    float2 img_p = in.local_px - center;
    float img_d = has_radii ? sd_box(img_p, float2(hx, hy), radii, img_corner) : 0.0f;
    float2 dpdx = dfdx(in.local_px);
    float2 dpdy = dfdy(in.local_px);
    float edge_aa = (is_3d && has_radii) ? sd_box_aa(img_p, float2(hx, hy), radii, img_corner, img_d, dpdx, dpdy) : 1.0f;

    float clip_cov = 1.0f;
    if (kHasClip) {
        float2 px = in.position.xy + float2(u.pass_origin_x, u.pass_origin_y);
        clip_cov = eval_layer_clip(layer, clips, u.clip_count, scale, px, clipMaskTex, sampLinear, u.flags);
        if (clip_cov <= 0.0f) {
            discard_fragment();
        }
    }

    float edge_cov = 1.0f;
    if (has_radii) {
        edge_cov = clamp(0.5f - img_d / edge_aa, 0.0f, 1.0f);
    } else if (any(in.norm_uv < 0.0f) || any(in.norm_uv >= 1.0f)) {
        edge_cov = 0.0f;
    }
    if (edge_cov <= 0.0f) {
        discard_fragment();
    }

    texture2d<half> imgTex = bindlessTex[min(uint(p.aux_id), 63u)];
    float tw = float(imgTex.get_width());
    float th = float(imgTex.get_height());
    float4 uv_rect = in.uv_rect;
    if (uv_rect.z <= 0.0f || uv_rect.w <= 0.0f) {
        uv_rect = float4(0.0f, 0.0f, tw, th);
    } else if ((p.flags & PRIM_FLAG_NORMALIZED_UV) != 0u ||
               (uv_rect.x >= 0.0f && uv_rect.y >= 0.0f &&
                uv_rect.x + uv_rect.z <= 1.0001f && uv_rect.y + uv_rect.w <= 1.0001f &&
                (tw > 1.0f || th > 1.0f))) {
        uv_rect = float4(uv_rect.x * tw, uv_rect.y * th, uv_rect.z * tw, uv_rect.w * th);
    }
    float2 uv = clamp_atlas_uv(uv_rect, in.norm_uv, float2(tw, th));
    half4 sample_col = ((p.flags & PRIM_FLAG_FILTER_NEAREST) != 0u)
        ? imgTex.sample(sampNearest, uv)
        : imgTex.sample(sampLinear, uv);

    return sample_col * in.color0 * half(kHasClip ? (edge_cov * clip_cov) : edge_cov);
}

fragment half4 fs_clip_mask(
    QuadOut in [[stage_in]],
    device const PrimitiveGPU *prims [[buffer(0)]],
    device const LayerGPU *layers [[buffer(1)]],
    device const ParamEntryGPU *params [[buffer(2)]],
    constant FrameUniforms &u [[buffer(3)]],
    device const ClipNodeGPU *clips [[buffer(4)]],
    texture2d<half> maskTex [[texture(0)]],
    texture2d<half> clipMaskTex [[texture(1)]],
    sampler samp [[sampler(0)]]
) {
    (void)params;
    if (any(in.norm_uv < 0.0f) || any(in.norm_uv >= 1.0f)) {
        discard_fragment();
    }
    float clip_cov = 1.0f;
    if (kHasClip) {
        device const PrimitiveGPU &p = prims[in.prim_id];
        device const LayerGPU &layer = layers[p.layer_id];
        float2 px = in.position.xy + float2(u.pass_origin_x, u.pass_origin_y);
        clip_cov = eval_layer_clip(layer, clips, u.clip_count, u.scale, px, clipMaskTex, samp, u.flags);
        if (clip_cov <= 0.0f) {
            discard_fragment();
        }
    }
    float2 uv = clamp_atlas_uv(in.uv_rect, in.norm_uv, float2(maskTex.get_width(), maskTex.get_height()));
    half cov = maskTex.sample(samp, uv).r;
    if (cov <= 0.0h) {
        discard_fragment();
    }
    return in.color0 * (kHasClip ? (cov * half(clip_cov)) : cov);
}

vertex FullscreenOut vs_fullscreen(uint vid [[vertex_id]]) {
    // Oversized single triangle covering [-1, 1] NDC cleanly.
    constexpr float2 pos[3] = {
        float2(-1.0f, -1.0f),
        float2( 3.0f, -1.0f),
        float2(-1.0f,  3.0f)
    };
    float2 p = pos[vid % 3u];
    FullscreenOut out;
    out.position = float4(p, 0.0f, 1.0f);
    out.uv = float2((p.x + 1.0f) * 0.5f, 1.0f - (p.y + 1.0f) * 0.5f);
    return out;
}

fragment half4 fs_clear(FullscreenOut in [[stage_in]]) {
    return half4(0.0h);
}

// B5 Dual-Kawase downsample blur tap pattern with ROI UV clamping.
fragment half4 fs_blur_downsample(
    FullscreenOut in [[stage_in]],
    constant BlurUniforms &bu [[buffer(0)]],
    texture2d<half> srcTex [[texture(0)]],
    sampler samp [[sampler(0)]]
) {
    float2 hp = float2(bu.texel_x, bu.texel_y);
    float2 uv_min = float2(0.0f);
    float2 uv_max = float2(1.0f);
    if (bu.bounds_px.z > 0.0f && bu.bounds_px.w > 0.0f) {
        uv_min = bu.bounds_px.xy;
        uv_max = bu.bounds_px.zw;
    }
    half4 sum = srcTex.sample(samp, clamp(in.uv, uv_min, uv_max)) * 4.0h;
    sum += srcTex.sample(samp, clamp(in.uv - hp, uv_min, uv_max));
    sum += srcTex.sample(samp, clamp(in.uv + hp, uv_min, uv_max));
    sum += srcTex.sample(samp, clamp(in.uv + float2(hp.x, -hp.y), uv_min, uv_max));
    sum += srcTex.sample(samp, clamp(in.uv + float2(-hp.x, hp.y), uv_min, uv_max));
    return sum * 0.125h;
}

// B5 Dual-Kawase upsample tent filter with ROI UV clamping.
fragment half4 fs_blur_upsample(
    FullscreenOut in [[stage_in]],
    constant BlurUniforms &bu [[buffer(0)]],
    texture2d<half> srcTex [[texture(0)]],
    sampler samp [[sampler(0)]]
) {
    float2 hp = float2(bu.texel_x, bu.texel_y);
    float2 uv_min = float2(0.0f);
    float2 uv_max = float2(1.0f);
    if (bu.bounds_px.z > 0.0f && bu.bounds_px.w > 0.0f) {
        uv_min = bu.bounds_px.xy;
        uv_max = bu.bounds_px.zw;
    }
    half4 sum = half4(0.0h);
    sum += srcTex.sample(samp, clamp(in.uv + float2(-hp.x * 2.0f, 0.0f), uv_min, uv_max));
    sum += srcTex.sample(samp, clamp(in.uv + float2(-hp.x, hp.y), uv_min, uv_max)) * 2.0h;
    sum += srcTex.sample(samp, clamp(in.uv + float2(0.0f, hp.y * 2.0f), uv_min, uv_max));
    sum += srcTex.sample(samp, clamp(in.uv + float2(hp.x, hp.y), uv_min, uv_max)) * 2.0h;
    sum += srcTex.sample(samp, clamp(in.uv + float2(hp.x * 2.0f, 0.0f), uv_min, uv_max));
    sum += srcTex.sample(samp, clamp(in.uv + float2(hp.x, -hp.y), uv_min, uv_max)) * 2.0h;
    sum += srcTex.sample(samp, clamp(in.uv + float2(0.0f, -hp.y * 2.0f), uv_min, uv_max));
    sum += srcTex.sample(samp, clamp(in.uv + float2(-hp.x, -hp.y), uv_min, uv_max)) * 2.0h;
    return sum * (1.0h / 12.0h);
}

fragment half4 fs_copy_roi(
    FullscreenOut in [[stage_in]],
    constant BlurUniforms &bu [[buffer(0)]],
    texture2d<half> srcTex [[texture(0)]],
    sampler samp [[sampler(0)]]
) {
    int2 sz = int2(srcTex.get_width(), srcTex.get_height());
    int2 coord = clamp(int2(in.position.xy) + int2(int(bu.texel_x), int(bu.texel_y)), int2(0), max(sz - 1, int2(0)));
    return srcTex.read(uint2(coord));
}

inline float eval_progressive_weight(float2 local_px, float4 bounds_px, float dir_x, float dir_y, float start_frac) {
    if (bounds_px.z <= 0.0f || bounds_px.w <= 0.0f) {
        return 1.0f;
    }
    float dlen = length(float2(dir_x, dir_y));
    if (dlen <= 1e-6f) {
        return 1.0f;
    }
    float2 nd = float2(dir_x, dir_y) / dlen;
    float span = fabs(nd.x) + fabs(nd.y);
    if (span <= 1e-6f) {
        return 1.0f;
    }
    float2 u = (local_px - bounds_px.xy) / bounds_px.zw - 0.5f;
    float p_norm = clamp(dot(u, nd) / span + 0.5f, 0.0f, 1.0f);
    if (start_frac >= 1.0f) {
        return (p_norm >= 1.0f) ? 1.0f : 0.0f;
    }
    if (start_frac <= 0.0f) {
        return p_norm;
    }
    return clamp((p_norm - start_frac) / (1.0f - start_frac), 0.0f, 1.0f);
}

inline float eval_progressive_lod(float blur_px, float max_level) {
    if (blur_px <= 0.0f || max_level <= 0.0f) {
        return 0.0f;
    }
    float lod = 5.0f;
    if (blur_px <= 2.0f) {
        lod = blur_px * 0.5f;
    } else if (blur_px <= 4.5f) {
        lod = 1.0f + (blur_px - 2.0f) / 2.5f;
    } else if (blur_px <= 9.5f) {
        lod = 2.0f + (blur_px - 4.5f) / 5.0f;
    } else if (blur_px <= 19.5f) {
        lod = 3.0f + (blur_px - 9.5f) / 10.0f;
    } else if (blur_px <= 39.5f) {
        lod = 4.0f + (blur_px - 19.5f) / 20.0f;
    }
    return clamp(lod, 0.0f, max_level);
}

inline float4 apply_color_filter(float4 col, float4 cf) {
    if (cf.w == 0.0f || col.a <= 1e-6f) {
        return col;
    }
    float3 rgb = col.rgb / col.a;
    float lum = dot(rgb, float3(0.2126f, 0.7152f, 0.0722f));
    rgb = clamp(rgb * cf.x + lum * cf.y + cf.z, 0.0f, 1.0f);
    return float4(rgb * col.a, col.a);
}

fragment SubpixelOut fs_backdrop_composite(
    FullscreenOut in [[stage_in]],
    constant BlurUniforms &bu [[buffer(0)]],
    device const LayerGPU *layers [[buffer(1)]],
    device const ClipNodeGPU *clips [[buffer(2)]],
    device const Transform3DGPU *xforms3d [[buffer(3)]],
    texture2d<half> blurTex [[texture(0)]],
    texture2d<half> clipMaskTex [[texture(1)]],
    sampler samp [[sampler(0)]]
) {
    float2 px = in.position.xy + float2(bu.texel_x, bu.texel_y);
    device const LayerGPU &layer = layers[bu.layer_id];
    bool is_3d = (layer.flags & LAYER_FLAG_TRANSFORM_3D) != 0u;
    float2 local_px = px;
    bool ok_3d = true;
    float s = max(bu.scale, 1e-6f);
    if (is_3d) {
        uint xidx = uint(layer.transform[0]);
        device const Transform3DGPU &xf = xforms3d[xidx];
        float2 wdip = px / s;
        float hx = xf.inv_h0.x * wdip.x + xf.inv_h0.y * wdip.y + xf.inv_h0.z;
        float hy = xf.inv_h1.x * wdip.x + xf.inv_h1.y * wdip.y + xf.inv_h1.z;
        float hw = xf.inv_h2.x * wdip.x + xf.inv_h2.y * wdip.y + xf.inv_h2.z;
        if (xf.meta.y == 0.0f || hw <= 1e-9f || ((layer.flags & LAYER_FLAG_BACKFACE_CULL) != 0u && xf.meta.x <= 0.0f)) {
            ok_3d = false;
        } else {
            local_px = float2(hx / hw, hy / hw) * s;
        }
    } else {
        float det = layer.transform[0] * layer.transform[3] - layer.transform[1] * layer.transform[2];
        if (fabs(det) > 1e-12f) {
            float2 world_dip = px / s;
            float dx = world_dip.x - layer.transform[4];
            float dy = world_dip.y - layer.transform[5];
            float inv_det = 1.0f / det;
            local_px = float2(
                ( layer.transform[3] * dx - layer.transform[2] * dy) * inv_det,
                (-layer.transform[1] * dx + layer.transform[0] * dy) * inv_det
            ) * s;
        }
    }
    float2 half_size = bu.bounds_px.zw * 0.5f;
    float2 center = bu.bounds_px.xy + half_size;
    uint blur_corner = corner_style_from_blur(bu.flags);
    float2 blur_p = local_px - center;
    float d_blur = sd_box(blur_p, half_size, bu.radii_px, blur_corner);
    float2 dpdx = dfdx(local_px);
    float2 dpdy = dfdy(local_px);
    float blur_aa = is_3d ? sd_box_aa(blur_p, half_size, bu.radii_px, blur_corner, d_blur, dpdx, dpdy) : 1.0f;

    uint has_clip_mask = (bu.flags >> 2u) & 1u;
    float clip_cov = eval_layer_clip(layer, clips, bu.clip_count, bu.scale, px, clipMaskTex, samp, has_clip_mask);
    if (!ok_3d || clip_cov <= 0.0f) {
        discard_fragment();
    }
    float cov = clamp(0.5f - d_blur / blur_aa, 0.0f, 1.0f) * bu.opacity * clip_cov;
    if (cov <= 0.0f) {
        discard_fragment();
    }
    half4 blurred;
    if ((bu.flags & 2u) != 0u) {
        float pw = eval_progressive_weight(local_px, bu.bounds_px, bu.aux0, bu.aux1, bu.aux2);
        float max_level = float((bu.flags >> 8u) & 0xFu);
        float lod = eval_progressive_lod(bu.radius_px * pw, max_level);
        float2 pyr_uv = in.position.xy * bu.sharp_uv_xform.zw + bu.sharp_uv_xform.xy;
        blurred = blurTex.sample(samp, pyr_uv, level(lod));
    } else if ((bu.flags & 16u) != 0u) {
        float2 sharp_uv = in.position.xy * bu.sharp_uv_xform.zw + bu.sharp_uv_xform.xy;
        blurred = blurTex.sample(samp, sharp_uv);
    } else {
        blurred = blurTex.sample(samp, in.uv);
    }
    blurred = half4(apply_color_filter(float4(blurred), bu.color_filter));
    if (bu.has_tint != 0u && bu.tint.a > 0.0f) {
        half4 tint = half4(bu.tint);
        blurred = tint + blurred * (1.0h - tint.a);
    }
    float4 col = float4(blurred);
    float d = ign_dither(px);
    col.rgb = clamp(col.rgb + d, 0.0f, col.a);
    SubpixelOut out;
    out.color = col * cov;
    out.mask  = float4(cov);
    return out;
}

inline float eval_mask_cov(half4 m, uint mode) {
    if (mode == 1u) {
        return float(m.a);
    }
    if (mode == 2u) {
        return clamp(0.2126f * float(m.r) + 0.7152f * float(m.g) + 0.0722f * float(m.b), 0.0f, 1.0f);
    }
    if (mode == 3u) {
        return 1.0f - float(m.a);
    }
    return 1.0f;
}

inline float3 blend_hard_light(float3 cb, float3 cs) {
    return select(1.0f - 2.0f * (1.0f - cb) * (1.0f - cs), 2.0f * cb * cs, cs <= 0.5f);
}

inline float3 blend_color_dodge(float3 cb, float3 cs) {
    float3 res;
    for (int i = 0; i < 3; i++) {
        if (cb[i] <= 0.0f) {
            res[i] = 0.0f;
        } else if (cs[i] >= 1.0f) {
            res[i] = 1.0f;
        } else {
            res[i] = min(1.0f, cb[i] / (1.0f - cs[i]));
        }
    }
    return res;
}

inline float3 blend_color_burn(float3 cb, float3 cs) {
    float3 res;
    for (int i = 0; i < 3; i++) {
        if (cb[i] >= 1.0f) {
            res[i] = 1.0f;
        } else if (cs[i] <= 0.0f) {
            res[i] = 0.0f;
        } else {
            res[i] = 1.0f - min(1.0f, (1.0f - cb[i]) / cs[i]);
        }
    }
    return res;
}

inline float3 blend_soft_light(float3 cb, float3 cs) {
    float3 d = select(sqrt(max(cb, 0.0f)), ((16.0f * cb - 12.0f) * cb + 4.0f) * cb, cb <= 0.25f);
    return select(cb + (2.0f * cs - 1.0f) * (d - cb), cb - (1.0f - 2.0f * cs) * cb * (1.0f - cb), cs <= 0.5f);
}

inline float blend_lum(float3 c) { return 0.3f * c.r + 0.59f * c.g + 0.11f * c.b; }
inline float blend_sat(float3 c) { return max(c.r, max(c.g, c.b)) - min(c.r, min(c.g, c.b)); }

inline float3 blend_clip_color(float3 c) {
    float l = blend_lum(c);
    float n = min(c.r, min(c.g, c.b));
    float x = max(c.r, max(c.g, c.b));
    if (n < 0.0f) {
        c = l + ((c - l) * l) / max(l - n, 1e-6f);
    }
    if (x > 1.0f) {
        c = l + ((c - l) * (1.0f - l)) / max(x - l, 1e-6f);
    }
    return c;
}

inline float3 blend_set_lum(float3 c, float l) {
    return blend_clip_color(c + (l - blend_lum(c)));
}

inline float3 blend_set_sat(float3 c, float s) {
    float mn = min(c.r, min(c.g, c.b));
    float mx = max(c.r, max(c.g, c.b));
    if (mx <= mn) {
        return float3(0.0f);
    }
    float3 out = ((c - mn) * s) / (mx - mn);
    return out;
}

inline float4 eval_blend_mode(uint mode, float4 s, float4 d) {
    if (mode == 0u) {
        float inv_sa = 1.0f - s.a;
        return float4(s.rgb + d.rgb * inv_sa, s.a + d.a * inv_sa);
    }
    if (mode == 16u || mode == 20u) { // Plus, PlusLighter
        return min(float4(1.0f), s + d);
    }
    if (mode == 17u) { // SrcIn
        return s * d.a;
    }
    if (mode == 18u) { // DstIn
        return d * s.a;
    }
    if (mode == 19u) { // SrcOut
        return s * (1.0f - d.a);
    }
    float3 cs = (s.a > 1e-6f) ? clamp(s.rgb / s.a, 0.0f, 1.0f) : float3(0.0f);
    float3 cb = (d.a > 1e-6f) ? clamp(d.rgb / d.a, 0.0f, 1.0f) : float3(0.0f);
    float3 b = cs;
    if (mode == 1u)       { b = cb * cs; }
    else if (mode == 2u)  { b = cb + cs - cb * cs; }
    else if (mode == 3u)  { b = blend_hard_light(cs, cb); }
    else if (mode == 4u)  { b = min(cb, cs); }
    else if (mode == 5u)  { b = max(cb, cs); }
    else if (mode == 6u)  { b = blend_color_dodge(cb, cs); }
    else if (mode == 7u)  { b = blend_color_burn(cb, cs); }
    else if (mode == 8u)  { b = blend_hard_light(cb, cs); }
    else if (mode == 9u)  { b = blend_soft_light(cb, cs); }
    else if (mode == 10u) { b = abs(cb - cs); }
    else if (mode == 11u) { b = cb + cs - 2.0f * cb * cs; }
    else if (mode == 12u) { b = blend_set_lum(blend_set_sat(cs, blend_sat(cb)), blend_lum(cb)); }
    else if (mode == 13u) { b = blend_set_lum(blend_set_sat(cb, blend_sat(cs)), blend_lum(cb)); }
    else if (mode == 14u) { b = blend_set_lum(cs, blend_lum(cb)); }
    else if (mode == 15u) { b = blend_set_lum(cb, blend_lum(cs)); }
    float sada = s.a * d.a;
    float3 rgb = (1.0f - s.a) * d.rgb + (1.0f - d.a) * s.rgb + sada * b;
    float a = clamp(s.a + d.a - sada, 0.0f, 1.0f);
    return float4(clamp(rgb, 0.0f, a), a);
}

inline float4 sample_pass_src_masked(
    float2 frag_px,
    constant BlurUniforms &bu,
    texture2d<half> srcTex,
    texture2d<half> maskTex,
    sampler samp
) {
    float2 src_uv = clamp((frag_px - bu.bounds_px.xy) / max(bu.bounds_px.zw, 1.0f), 0.0f, 1.0f);
    float4 src = apply_color_filter(float4(srcTex.sample(samp, src_uv)), bu.color_filter) * bu.opacity;
    if (bu.layer_id != 0u) {
        half4 ms = half4(0.0h);
        if ((bu.flags & 1u) != 0u && bu.radii_px.z > 0.0f && bu.radii_px.w > 0.0f) {
            float2 muv = (frag_px - bu.radii_px.xy) / bu.radii_px.zw;
            if (muv.x >= 0.0f && muv.x <= 1.0f && muv.y >= 0.0f && muv.y <= 1.0f) {
                ms = maskTex.sample(samp, muv);
            }
        }
        src *= eval_mask_cov(ms, bu.layer_id);
    }
    return src;
}

fragment half4 fs_pass_composite(
    FullscreenOut in [[stage_in]],
    constant BlurUniforms &bu [[buffer(0)]],
    texture2d<half> srcTex [[texture(0)]],
    texture2d<half> maskTex [[texture(1)]],
    sampler samp [[sampler(0)]]
) {
    float4 src = sample_pass_src_masked(in.position.xy, bu, srcTex, maskTex, samp);
    if (src.a <= 0.0f) {
        discard_fragment();
    }
    return half4(src);
}

fragment half4 fs_pass_blend(
    FullscreenOut in [[stage_in]],
    constant BlurUniforms &bu [[buffer(0)]],
    texture2d<half> srcTex [[texture(0)]],
    texture2d<half> maskTex [[texture(1)]],
    texture2d<half> dstTex [[texture(2)]],
    sampler samp [[sampler(0)]]
) {
    float2 frag_px = in.position.xy;
    float4 src = sample_pass_src_masked(frag_px, bu, srcTex, maskTex, samp);
    float2 src_uv = clamp((frag_px - bu.bounds_px.xy) / max(bu.bounds_px.zw, 1.0f), 0.0f, 1.0f);
    float4 dst = float4(dstTex.sample(samp, src_uv));
    return half4(eval_blend_mode(bu.has_tint, src, dst));
}

fragment half4 fs_pass_blend_fbfetch(
    FullscreenOut in [[stage_in]],
    constant BlurUniforms &bu [[buffer(0)]],
    texture2d<half> srcTex [[texture(0)]],
    texture2d<half> maskTex [[texture(1)]],
    sampler samp [[sampler(0)]],
    half4 dst [[color(0)]]
) {
    float4 src = sample_pass_src_masked(in.position.xy, bu, srcTex, maskTex, samp);
    return half4(eval_blend_mode(bu.has_tint, src, float4(dst)));
}

struct SolidOut {
    float4 position [[position]];
    half4  color0 [[flat]];
};

vertex SolidOut vs_solid_opaque(
    uint vid [[vertex_id]],
    uint iid [[instance_id]],
    device const PrimitiveGPU *prims [[buffer(0)]],
    device const LayerGPU *layers [[buffer(1)]],
    device const ParamEntryGPU *params [[buffer(2)]],
    constant FrameUniforms &u [[buffer(4)]]
) {
    uint32_t pid = (u.base_instance + u.rev_end) - iid;
    device const PrimitiveGPU &p = prims[pid];
    device const LayerGPU &layer = layers[p.layer_id];
    float scale = max(u.scale, 1e-6f);
    float2 c = float2(float(vid & 1u), float((vid >> 1u) & 1u));
    float lx = mix(p.bounds.x, p.bounds.x + p.bounds.z, c.x);
    float ly = mix(p.bounds.y, p.bounds.y + p.bounds.w, c.y);
    float2 world_px = transform_pt(layer, lx, ly) * scale;
    float2 target_px = world_px - float2(u.pass_origin_x, u.pass_origin_y);
    float ndc_x = (target_px.x / u.viewport_w) * 2.0f - 1.0f;
    float ndc_y = 1.0f - (target_px.y / u.viewport_h) * 2.0f;
    float order = u.depth_order + float(pid - u.base_instance);
    float z = (u.depth_step > 0.0f) ? (1.0f - (order + 1.0f) * u.depth_step) : 0.0f;

    SolidOut out;
    out.position = float4(ndc_x, ndc_y, z, 1.0f);
    out.color0 = resolve_color(p, params, u.param_count);
    return out;
}

vertex SolidOut vs_solid_opaque_indexed(
    uint vid [[vertex_id]],
    uint iid [[instance_id]],
    device const PrimitiveGPU *prims [[buffer(0)]],
    device const LayerGPU *layers [[buffer(1)]],
    device const ParamEntryGPU *params [[buffer(2)]],
    constant FrameUniforms &u [[buffer(4)]],
    device const uint32_t *visIndices [[buffer(5)]],
    device const float *visDepths [[buffer(6)]]
) {
    uint32_t pid = visIndices[iid];
    device const PrimitiveGPU &p = prims[pid];
    device const LayerGPU &layer = layers[p.layer_id];
    float scale = max(u.scale, 1e-6f);
    float2 c = float2(float(vid & 1u), float((vid >> 1u) & 1u));
    float lx = mix(p.bounds.x, p.bounds.x + p.bounds.z, c.x);
    float ly = mix(p.bounds.y, p.bounds.y + p.bounds.w, c.y);
    float2 world_px = transform_pt(layer, lx, ly) * scale;
    float2 target_px = world_px - float2(u.pass_origin_x, u.pass_origin_y);
    float ndc_x = (target_px.x / u.viewport_w) * 2.0f - 1.0f;
    float ndc_y = 1.0f - (target_px.y / u.viewport_h) * 2.0f;

    SolidOut out;
    out.position = float4(ndc_x, ndc_y, visDepths[iid], 1.0f);
    out.color0 = resolve_color(p, params, u.param_count);
    return out;
}

fragment half4 fs_solid_opaque(SolidOut in [[stage_in]]) {
    return in.color0;
}

struct CullGroupGPU {
    uint32_t start;
    uint32_t count;
    uint32_t block_start;
    uint32_t block_count;
    uint32_t out_base;
    uint32_t pad0;
    uint32_t pad1;
    uint32_t pad2;
};

struct CullBlockMeta {
    uint32_t group_idx;
    uint32_t local_block_idx;
};

struct CullUniforms {
    float    scale;
    float    cull_min_x;
    float    cull_min_y;
    float    cull_max_x;
    float    cull_max_y;
    uint32_t group_count;
    uint32_t total_blocks;
    uint32_t pad0;
};

struct DrawIndirectArgs {
    uint32_t vertex_count;
    uint32_t instance_count;
    uint32_t vertex_start;
    uint32_t base_instance;
};

static_assert(sizeof(CullGroupGPU) == 32, "CullGroupGPU must be 32 bytes");
static_assert(sizeof(CullBlockMeta) == 8, "CullBlockMeta must be 8 bytes");
static_assert(sizeof(CullUniforms) == 32, "CullUniforms must be 32 bytes");
static_assert(sizeof(DrawIndirectArgs) == 16, "DrawIndirectArgs must be 16 bytes");

inline uint32_t eval_prim_visible(device const PrimitiveGPU &p, device const LayerGPU *layers, constant CullUniforms &cu) {
    device const LayerGPU &layer = layers[p.layer_id];
    if ((layer.flags & LAYER_FLAG_VISIBLE) == 0u || layer.opacity <= 0.0f) {
        return 0u;
    }
    float scale = max(cu.scale, 1e-6f);
    float expand_px = 1.0f;
    if (p.kind == PRIM_KIND_SHADOW && (p.flags & PRIM_FLAG_INSET_SHADOW) == 0u) {
        float blur_px = max(p.extra.x * scale, 0.0f);
        float spread_px = p.extra.y * scale;
        expand_px = 3.0f * blur_px + max(spread_px, 0.0f) + 1.0f;
    }
    float expand_dip = expand_px / scale;
    float x0 = p.bounds.x - expand_dip;
    float y0 = p.bounds.y - expand_dip;
    float x1 = p.bounds.x + p.bounds.z + expand_dip;
    float y1 = p.bounds.y + p.bounds.w + expand_dip;

    float2 c0 = transform_pt(layer, x0, y0) * scale;
    float2 c1 = transform_pt(layer, x1, y0) * scale;
    float2 c2 = transform_pt(layer, x0, y1) * scale;
    float2 c3 = transform_pt(layer, x1, y1) * scale;
    float min_x = min(min(c0.x, c1.x), min(c2.x, c3.x));
    float min_y = min(min(c0.y, c1.y), min(c2.y, c3.y));
    float max_x = max(max(c0.x, c1.x), max(c2.x, c3.x));
    float max_y = max(max(c0.y, c1.y), max(c2.y, c3.y));

    uint16_t tier = layer.flags & LAYER_CLIP_TIER_MASK;
    if (tier != CLIP_NONE && (layer.flags & LAYER_FLAG_HAS_CLIP_CHAIN) == 0u) {
        if (tier == CLIP_A8_MASK && (layer.clip_bounds[2] <= 0.0f || layer.clip_bounds[3] <= 0.0f)) {
            // Empty clip_bounds on CLIP_A8_MASK acts as unclipped (matches eval_layer_clip).
        } else {
            if (layer.clip_bounds[2] <= 0.0f || layer.clip_bounds[3] <= 0.0f) {
                return 0u;
            }
            float cx0 = layer.clip_bounds[0] * scale;
            float cy0 = layer.clip_bounds[1] * scale;
            float cx1 = (layer.clip_bounds[0] + layer.clip_bounds[2]) * scale;
            float cy1 = (layer.clip_bounds[1] + layer.clip_bounds[3]) * scale;
            min_x = max(min_x, cx0);
            min_y = max(min_y, cy0);
            max_x = min(max_x, cx1);
            max_y = min(max_y, cy1);
        }
    }
    if (max_x < cu.cull_min_x || min_x > cu.cull_max_x || max_y < cu.cull_min_y || min_y > cu.cull_max_y || min_x > max_x || min_y > max_y) {
        return 0u;
    }
    return 1u;
}

kernel void cs_cull_count(
    uint block_idx [[threadgroup_position_in_grid]],
    uint tid [[thread_index_in_threadgroup]],
    device const PrimitiveGPU *prims [[buffer(0)]],
    device const LayerGPU *layers [[buffer(1)]],
    device const CullGroupGPU *groups [[buffer(2)]],
    device const CullBlockMeta *blockMeta [[buffer(3)]],
    device const uint32_t *inIndices [[buffer(4)]],
    device uint32_t *visFlags [[buffer(6)]],
    device uint32_t *blockCounts [[buffer(7)]],
    constant CullUniforms &cu [[buffer(12)]]
) {
    threadgroup uint32_t s_sum[256];
    uint32_t vis = 0u;
    if (block_idx < cu.total_blocks) {
        CullBlockMeta bm = blockMeta[block_idx];
        CullGroupGPU grp = groups[bm.group_idx];
        uint32_t local_idx = bm.local_block_idx * 256u + tid;
        if (local_idx < grp.count) {
            uint32_t elem_idx = grp.start + local_idx;
            uint32_t pid = inIndices[elem_idx];
            vis = eval_prim_visible(prims[pid], layers, cu);
            visFlags[elem_idx] = vis;
        }
    }
    s_sum[tid] = vis;
    threadgroup_barrier(mem_flags::mem_threadgroup);
    for (uint s = 128u; s > 0u; s >>= 1u) {
        if (tid < s) {
            s_sum[tid] += s_sum[tid + s];
        }
        threadgroup_barrier(mem_flags::mem_threadgroup);
    }
    if (tid == 0u && block_idx < cu.total_blocks) {
        blockCounts[block_idx] = s_sum[0];
    }
}

kernel void cs_cull_scan(
    uint gidx [[threadgroup_position_in_grid]],
    uint tid [[thread_index_in_threadgroup]],
    device const CullGroupGPU *groups [[buffer(2)]],
    device const uint32_t *blockCounts [[buffer(7)]],
    device uint32_t *blockOffsets [[buffer(8)]],
    device DrawIndirectArgs *drawArgs [[buffer(11)]],
    constant CullUniforms &cu [[buffer(12)]]
) {
    threadgroup uint32_t s_scan[256];
    if (gidx >= cu.group_count) {
        return;
    }
    CullGroupGPU grp = groups[gidx];
    uint32_t carry = 0u;
    for (uint32_t b0 = 0u; b0 < grp.block_count; b0 += 256u) {
        uint32_t b = b0 + tid;
        uint32_t cnt = (b < grp.block_count) ? blockCounts[grp.block_start + b] : 0u;
        s_scan[tid] = cnt;
        threadgroup_barrier(mem_flags::mem_threadgroup);
        for (uint off = 1u; off < 256u; off <<= 1u) {
            uint32_t v = (tid >= off) ? s_scan[tid - off] : 0u;
            threadgroup_barrier(mem_flags::mem_threadgroup);
            s_scan[tid] += v;
            threadgroup_barrier(mem_flags::mem_threadgroup);
        }
        uint32_t inclusive = s_scan[tid];
        if (b < grp.block_count) {
            blockOffsets[grp.block_start + b] = carry + (inclusive - cnt);
        }
        uint32_t chunk_total = s_scan[255];
        threadgroup_barrier(mem_flags::mem_threadgroup);
        carry += chunk_total;
    }
    if (tid == 0u) {
        drawArgs[gidx].vertex_count = 4u;
        drawArgs[gidx].instance_count = carry;
        drawArgs[gidx].vertex_start = 0u;
        drawArgs[gidx].base_instance = grp.out_base;
    }
}

kernel void cs_cull_scatter(
    uint block_idx [[threadgroup_position_in_grid]],
    uint tid [[thread_index_in_threadgroup]],
    device const CullGroupGPU *groups [[buffer(2)]],
    device const CullBlockMeta *blockMeta [[buffer(3)]],
    device const uint32_t *inIndices [[buffer(4)]],
    device const float *inDepths [[buffer(5)]],
    device const uint32_t *visFlags [[buffer(6)]],
    device const uint32_t *blockOffsets [[buffer(8)]],
    device uint32_t *outIndices [[buffer(9)]],
    device float *outDepths [[buffer(10)]],
    constant CullUniforms &cu [[buffer(12)]]
) {
    threadgroup uint32_t s_scan[256];
    uint32_t vis = 0u;
    uint32_t elem_idx = 0u;
    uint32_t dst_base = 0u;
    if (block_idx < cu.total_blocks) {
        CullBlockMeta bm = blockMeta[block_idx];
        CullGroupGPU grp = groups[bm.group_idx];
        uint32_t local_idx = bm.local_block_idx * 256u + tid;
        if (local_idx < grp.count) {
            elem_idx = grp.start + local_idx;
            vis = visFlags[elem_idx];
            dst_base = grp.out_base + blockOffsets[block_idx];
        }
    }
    s_scan[tid] = vis;
    threadgroup_barrier(mem_flags::mem_threadgroup);
    for (uint off = 1u; off < 256u; off <<= 1u) {
        uint32_t v = (tid >= off) ? s_scan[tid - off] : 0u;
        threadgroup_barrier(mem_flags::mem_threadgroup);
        s_scan[tid] += v;
        threadgroup_barrier(mem_flags::mem_threadgroup);
    }
    if (vis != 0u) {
        uint32_t dst = dst_base + (s_scan[tid] - vis);
        outIndices[dst] = inIndices[elem_idx];
        outDepths[dst] = inDepths[elem_idx];
    }
}

fragment void fs_stencil_write(
    QuadOut in [[stage_in]],
    device const PrimitiveGPU *prims [[buffer(0)]],
    device const LayerGPU *layers [[buffer(1)]],
    constant FrameUniforms &u [[buffer(3)]],
    device const ClipNodeGPU *clips [[buffer(4)]],
    texture2d<half> clipMaskTex [[texture(1)]],
    sampler samp [[sampler(0)]]
) {
    device const PrimitiveGPU &p = prims[in.prim_id];
    device const LayerGPU &layer = layers[p.layer_id];
    float2 px = in.position.xy + float2(u.pass_origin_x, u.pass_origin_y);
    if (eval_layer_clip(layer, clips, u.clip_count, u.scale, px, clipMaskTex, samp, u.flags) <= 0.0f) {
        discard_fragment();
    }
}
