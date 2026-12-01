// Common GPU data structures and SDF/clip/color helpers for Etch Vulkan shaders.
// Struct layouts match internal/scene (64 B PrimitiveGPU, 64 B LayerGPU, 32 B ParamEntryGPU,
// 64 B ClipNodeGPU, 64 B BrushGPU).

struct PrimitiveGPU {
    uvec4 header;      // [0]: kind|atlas<<8|flags<<16, [1]: layer_id|param_id<<16, [2]: aux_id|extra_param_id<<16, [3]: inline_color
    vec4  bounds;      // x, y, w, h in layer-local DIPs
    vec4  uv_or_radii; // corner radii [tl, tr, br, bl] OR atlas pixel rect (u, v, uw, vh)
    vec4  extra;       // Rect: extra.x=borderWidth; Image: extra[0..3]=cornerRadii; Shadow: x=blur, y=spread; Blur: x=radius
};

struct LayerGPU {
    float t0, t1, t2, t3, t4, t5;     // affine [a, b, c, d, tx, ty]
    float cb0, cb1, cb2, cb3;         // clip bounds (x, y, w, h)
    float cr0, cr1, cr2, cr3;         // clip radii
    float opacity;
    uint  flags_aux;                  // low 16 bits = flags, high 16 bits = clip_aux
};

struct ParamEntryGPU {
    vec4 color;
    vec4 scalars;
};

struct ClipNodeGPU {
    float inv0, inv1, inv2, inv3, inv4, inv5; // world -> clip-local inverse affine (24 B)
    float b0, b1, b2, b3;                     // local clip rect x, y, w, h (16 B)
    float r0, r1, r2, r3;                     // local corner radii tl, tr, br, bl (16 B)
    uint  parent_tier;                        // low 16 = ParentIndex, high 16 = Tier (4 B)
    uint  aux_pad;                            // low 16 = Aux, high 16 = Pad (4 B)
};

struct BrushGPU {
    uint  kind;
    uint  flags;
    vec2  p0;
    vec2  p1;
    float c0r, c0g, c0b, c0a;
    float c1r, c1g, c1b, c1a;
    vec2  stops;
};

struct GradientStopGPU {
    vec4  color;
    float offset;
    float pad0, pad1, pad2;
};

struct FrameUniforms {
    float viewport_w;
    float viewport_h;
    float scale;
    uint  param_count;
    uint  clip_count;
    uint  brush_count;
    uint  image_is_a8;
    uint  flags;
    float pass_origin_x;
    float pass_origin_y;
    uint  stop_count;
    uint  xform3d_count;
};

struct BlurUniforms {
    vec4  bounds_px;
    vec4  radii_px;
    vec4  tint;
    float texel_x;
    float texel_y;
    float radius_px;
    float opacity;
    uint  has_tint;
    uint  layer_id;
    float scale;
    uint  clip_count;
    float aux0;
    float aux1;
    float aux2;
    uint  flags;
};

const uint PRIM_KIND_GLYPH         = 1u;
const uint PRIM_KIND_SHADOW        = 3u;
const uint PRIM_KIND_DECORATION    = 6u;

const uint DECO_DOTTED             = 1u;
const uint DECO_DASHED             = 2u;
const uint DECO_WAVY               = 3u;
const uint DECO_DOUBLE             = 4u;

const uint PRIM_FLAG_INLINE_COLOR  = 1u << 0;
const uint PRIM_FLAG_SNAP_TEXT     = 1u << 3;
const uint PRIM_FLAG_HAIRLINE      = 1u << 4;
const uint PRIM_FLAG_GRADIENT      = 1u << 5;
const uint PRIM_FLAG_NORMALIZED_UV  = 1u << 6;
const uint PRIM_FLAG_FILTER_NEAREST = 1u << 7;
const uint PRIM_FLAG_SQUIRCLE       = 1u << 8;
const uint PRIM_FLAG_INSET_SHADOW   = 1u << 9;
const uint PRIM_FLAG_PER_SIDE_BORDER = 1u << 10;
const uint PRIM_FLAG_BORDER_GRADIENT = 1u << 11;

const uint BORDER_SOLID             = 0u;
const uint BORDER_DASHED            = 1u;
const uint BORDER_DOTTED            = 2u;
const uint BORDER_DOUBLE            = 3u;

const uint LAYER_CLIP_TIER_MASK      = 0x7u;
const uint LAYER_FLAG_SNAP_TEXT      = 1u << 4;
const uint LAYER_FLAG_HAS_CLIP_CHAIN = 1u << 5;
const uint LAYER_FLAG_SQUIRCLE_CLIP  = 1u << 8;
const uint CLIP_NODE_NONE            = 0xFFFFu;
const uint CLIP_NODE_FLAG_SQUIRCLE   = 1u << 0;

const uint CLIP_NONE        = 0u;
const uint CLIP_SCISSOR     = 1u;
const uint CLIP_ROUNDED_SDF = 2u;
const uint CLIP_STENCIL     = 3u;
const uint CLIP_A8_MASK     = 4u;

const uint BRUSH_SOLID              = 0u;
const uint BRUSH_LINEAR_GRADIENT    = 1u;
const uint BRUSH_RADIAL_GRADIENT    = 2u;
const uint BRUSH_CONIC_GRADIENT     = 3u;
const uint BRUSH_STRIPES            = 4u;

const uint BRUSH_SPREAD_MASK        = 0x3u;
const uint BRUSH_SPREAD_REPEAT      = 1u;
const uint BRUSH_SPREAD_REFLECT     = 2u;
const uint BRUSH_FLAG_INTERP_OKLAB  = 1u << 2;
const uint BRUSH_FLAG_INTERP_LINEAR = 1u << 3;
const uint BRUSH_FLAG_MULTI_STOP    = 1u << 4;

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
uint clip_node_parent(ClipNodeGPU cn)    { return cn.parent_tier & 0xFFFFu; }
uint clip_node_tier(ClipNodeGPU cn)      { return (cn.parent_tier >> 16u) & 0xFFFFu; }
uint clip_node_flags(ClipNodeGPU cn)     { return (cn.aux_pad >> 16u) & 0xFFFFu; }

vec2 transform_pt(LayerGPU l, float x, float y) {
    return vec2(l.t0 * x + l.t2 * y + l.t4, l.t1 * x + l.t3 * y + l.t5);
}

vec4 unpack_rgba8(uint rgba) {
    return vec4(
        float(rgba & 0xFFu),
        float((rgba >> 8u) & 0xFFu),
        float((rgba >> 16u) & 0xFFu),
        float((rgba >> 24u) & 0xFFu)
    ) * (1.0 / 255.0);
}

vec4 apply_ign_dither(vec4 col, vec2 frag_xy) {
    float n = fract(52.9829189 * fract(0.06711056 * frag_xy.x + 0.00583715 * frag_xy.y));
    float d = (n - 0.5) / 255.0;
    col.rgb = clamp(col.rgb + d, vec3(0.0), vec3(max(col.a, 0.0)));
    return col;
}

float sd_rounded_box(vec2 p, vec2 b, vec4 r) {
    float rad = (p.x >= 0.0) ? ((p.y < 0.0) ? r.y : r.z) : ((p.y < 0.0) ? r.x : r.w);
    rad = clamp(rad, 0.0, min(b.x, b.y));
    vec2 q = abs(p) - b + rad;
    if (q.x > 0.0 && q.y > 0.0) {
        return length(q) - rad;
    }
    return max(q.x, q.y) - rad;
}

float sd_box(vec2 p, vec2 b, vec4 r, bool squircle) {
    if (!squircle) {
        return sd_rounded_box(p, b, r);
    }
    float rad = (p.x >= 0.0) ? ((p.y < 0.0) ? r.y : r.z) : ((p.y < 0.0) ? r.x : r.w);
    rad = clamp(rad, 0.0, min(b.x, b.y));
    vec2 q = abs(p) - b + rad;
    if (q.x > 0.0 && q.y > 0.0) {
        if (rad <= 1e-4) {
            return length(q) - rad;
        }
        vec2 u = q / rad;
        vec2 u2 = u * u;
        float s4 = u2.x * u2.x + u2.y * u2.y;
        if (s4 <= 1e-12) {
            return -rad;
        }
        float g = max(pow(s4, -0.75) * sqrt(u2.x * u2.x * u2.x + u2.y * u2.y * u2.y), 1e-4);
        return ((pow(s4, 0.25) - 1.0) * rad) / g;
    }
    return max(q.x, q.y) - rad;
}

#ifdef HAS_CLIP_BUF
layout(std430, set = 0, binding = 3) readonly buffer ClipBuf { ClipNodeGPU clips[]; };
layout(set = 2, binding = 0) uniform sampler2D u_clip_mask;

float eval_layer_clip(LayerGPU l, float scale, vec2 world_px, uint clip_count, uint has_clip_mask) {
    uint lflags = layer_flags(l);
    if ((lflags & LAYER_FLAG_HAS_CLIP_CHAIN) != 0u) {
        uint idx = layer_clip_aux(l);
        float cov = 1.0;
        vec2 world_dip = world_px / scale;
        for (int step = 0; step < 8 && idx != CLIP_NODE_NONE && idx < clip_count; step++) {
            ClipNodeGPU cn = clips[idx];
            uint c_tier = clip_node_tier(cn);
            if (c_tier != CLIP_NONE) {
                float cw = cn.b2 * scale;
                float ch = cn.b3 * scale;
                if (cw <= 0.0 || ch <= 0.0) {
                    if (c_tier == CLIP_A8_MASK && has_clip_mask == 0u) {
                        idx = clip_node_parent(cn);
                        continue;
                    }
                    return 0.0;
                }
                vec2 local_dip = vec2(
                    cn.inv0 * world_dip.x + cn.inv2 * world_dip.y + cn.inv4,
                    cn.inv1 * world_dip.x + cn.inv3 * world_dip.y + cn.inv5
                );
                vec2 local_px = local_dip * scale;
                float cx = cn.b0 * scale;
                float cy = cn.b1 * scale;
                float aa_scale = 1.0 / max(0.5 * (length(vec2(cn.inv0, cn.inv1)) + length(vec2(cn.inv2, cn.inv3))), 1e-6);
                if (c_tier == CLIP_ROUNDED_SDF) {
                    vec2 half_size = vec2(cw * 0.5, ch * 0.5);
                    vec2 center = vec2(cx + half_size.x, cy + half_size.y);
                    vec4 radii = vec4(cn.r0, cn.r1, cn.r2, cn.r3) * scale;
                    float d = sd_box(local_px - center, half_size, radii, (clip_node_flags(cn) & CLIP_NODE_FLAG_SQUIRCLE) != 0u) * aa_scale;
                    cov *= clamp(0.5 - d, 0.0, 1.0);
                } else if (c_tier == CLIP_SCISSOR || c_tier == CLIP_STENCIL) {
                    if (cn.inv1 == 0.0 && cn.inv2 == 0.0) {
                        if (local_px.x < cx || local_px.x > cx + cw || local_px.y < cy || local_px.y > cy + ch) {
                            return 0.0;
                        }
                    } else {
                        vec2 half_size = vec2(cw * 0.5, ch * 0.5);
                        vec2 center = vec2(cx + half_size.x, cy + half_size.y);
                        float d = sd_rounded_box(local_px - center, half_size, vec4(0.0)) * aa_scale;
                        cov *= clamp(0.5 - d, 0.0, 1.0);
                    }
                } else if (c_tier == CLIP_A8_MASK) {
                    vec2 half_size = vec2(cw * 0.5, ch * 0.5);
                    vec2 center = vec2(cx + half_size.x, cy + half_size.y);
                    float d = sd_rounded_box(local_px - center, half_size, vec4(0.0)) * aa_scale;
                    float rect_cov = clamp(0.5 - d, 0.0, 1.0);
                    if (rect_cov <= 0.0) {
                        return 0.0;
                    }
                    float mask_cov = 1.0;
                    if (has_clip_mask != 0u) {
                        vec2 muv = clamp((local_px - vec2(cx, cy)) / vec2(cw, ch), 0.0, 1.0);
                        mask_cov = texture(u_clip_mask, muv).r;
                    }
                    cov *= rect_cov * mask_cov;
                }
                if (cov <= 0.0) {
                    return 0.0;
                }
            }
            idx = clip_node_parent(cn);
        }
        return cov;
    }

    uint tier = lflags & LAYER_CLIP_TIER_MASK;
    if (tier == CLIP_NONE) {
        return 1.0;
    }
    float cx = l.cb0 * scale;
    float cy = l.cb1 * scale;
    float cw = l.cb2 * scale;
    float ch = l.cb3 * scale;
    if (cw <= 0.0 || ch <= 0.0) {
        if (tier == CLIP_A8_MASK && has_clip_mask == 0u) {
            return 1.0;
        }
        return 0.0;
    }
    if (tier == CLIP_A8_MASK) {
        vec2 half_size = vec2(cw * 0.5, ch * 0.5);
        vec2 center = vec2(cx + half_size.x, cy + half_size.y);
        float rect_cov = clamp(0.5 - sd_rounded_box(world_px - center, half_size, vec4(0.0)), 0.0, 1.0);
        if (rect_cov <= 0.0) {
            return 0.0;
        }
        if (has_clip_mask == 0u) {
            return rect_cov;
        }
        vec2 muv = clamp((world_px - vec2(cx, cy)) / vec2(cw, ch), 0.0, 1.0);
        return rect_cov * texture(u_clip_mask, muv).r;
    }
    if (world_px.x < cx || world_px.x > cx + cw || world_px.y < cy || world_px.y > cy + ch) {
        return 0.0;
    }
    bool has_radii = l.cr0 > 0.0 || l.cr1 > 0.0 || l.cr2 > 0.0 || l.cr3 > 0.0;
    if (tier == CLIP_ROUNDED_SDF || (tier == CLIP_STENCIL && has_radii)) {
        vec2 half_size = vec2(cw * 0.5, ch * 0.5);
        vec2 center = vec2(cx + half_size.x, cy + half_size.y);
        vec4 radii = vec4(l.cr0, l.cr1, l.cr2, l.cr3) * scale;
        float d = sd_box(world_px - center, half_size, radii, (lflags & LAYER_FLAG_SQUIRCLE_CLIP) != 0u);
        return clamp(0.5 - d, 0.0, 1.0);
    }
    return 1.0;
}
#endif

vec2 clamp_atlas_uv(vec4 uv_rect, vec2 norm_uv, vec2 tex_sz) {
    vec2 suv = uv_rect.xy + norm_uv * uv_rect.zw;
    vec2 min_uv = uv_rect.xy + 0.5;
    vec2 max_uv = uv_rect.xy + max(uv_rect.zw - 0.5, vec2(0.5));
    return clamp(suv, min_uv, max_uv) / tex_sz;
}
