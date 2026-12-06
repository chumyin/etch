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

struct Transform3DGPU {
    vec4 m0;
    vec4 m1;
    vec4 m2;
    vec4 m3;
    vec4 inv_h0;
    vec4 inv_h1;
    vec4 inv_h2;
    vec4 meta;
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

struct CurveSegGPU {
    vec2 p0;
    vec2 p1;
    vec2 p2;
    vec2 pad;
};

struct CurveBandGPU {
    uint start;
    uint count;
};

struct CurveShapeGPU {
    vec4 bbox;
    uint h_band_start;
    uint v_band_start;
    uint seg_start;
    uint counts;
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
    float depth_order;
    float depth_step;
    uint  base_instance;
    uint  rev_end;
};

struct BlurUniforms {
    vec4  bounds_px;
    vec4  radii_px;
    vec4  tint;
    vec4  sharp_uv_xform;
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
    vec4  color_filter;
};

vec4 apply_color_filter(vec4 col, vec4 cf) {
    if (cf.w == 0.0 || col.a <= 1e-6) {
        return col;
    }
    vec3 rgb = col.rgb / col.a;
    float lum = dot(rgb, vec3(0.2126, 0.7152, 0.0722));
    rgb = clamp(rgb * cf.x + lum * cf.y + cf.z, 0.0, 1.0);
    return vec4(rgb * col.a, col.a);
}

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
const uint PRIM_FLAG_BEVEL          = 1u << 13;

const uint BORDER_SOLID             = 0u;
const uint BORDER_DASHED            = 1u;
const uint BORDER_DOTTED            = 2u;
const uint BORDER_DOUBLE            = 3u;

const uint LAYER_CLIP_TIER_MASK      = 0x7u;
const uint LAYER_FLAG_VISIBLE        = 1u << 3;
const uint LAYER_FLAG_SNAP_TEXT      = 1u << 4;
const uint LAYER_FLAG_HAS_CLIP_CHAIN = 1u << 5;
const uint LAYER_FLAG_TRANSFORM_3D   = 1u << 7;
const uint LAYER_FLAG_SQUIRCLE_CLIP  = 1u << 8;
const uint LAYER_FLAG_BACKFACE_CULL  = 1u << 9;
const uint LAYER_FLAG_BEVEL_CLIP     = 1u << 10;
const uint CLIP_NODE_NONE            = 0xFFFFu;
const uint CLIP_NODE_FLAG_SQUIRCLE   = 1u << 0;
const uint CLIP_NODE_FLAG_BEVEL      = 1u << 1;

const uint CORNERS_CIRCULAR          = 0u;
const uint CORNERS_SQUIRCLE          = 1u;
const uint CORNERS_BEVEL             = 2u;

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

float sd_bevel_box(vec2 p, vec2 b, vec4 r) {
    float rad = (p.x >= 0.0) ? ((p.y < 0.0) ? r.y : r.z) : ((p.y < 0.0) ? r.x : r.w);
    rad = clamp(rad, 0.0, min(b.x, b.y));
    vec2 a = abs(p) - b;
    if (rad <= 1e-4) {
        return length(max(a, 0.0)) + min(max(a.x, a.y), 0.0);
    }
    vec2 q = a + rad;
    if (a.x <= 0.0 && a.y <= 0.0 && q.x + q.y <= rad) {
        return max(max(a.x, a.y), (q.x + q.y - rad) * 0.70710678);
    }
    if (q.x <= 0.0 || q.y <= 0.0) {
        return length(max(a, 0.0));
    }
    float t = clamp((q.x - q.y + rad) / (2.0 * rad), 0.0, 1.0);
    return length(q - vec2(t * rad, (1.0 - t) * rad));
}

float sd_box(vec2 p, vec2 b, vec4 r, uint corner_style) {
    if (corner_style == CORNERS_CIRCULAR) {
        return sd_rounded_box(p, b, r);
    }
    if (corner_style == CORNERS_BEVEL) {
        return sd_bevel_box(p, b, r);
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

float sd_box_aa(vec2 p, vec2 half_size, vec4 radii, uint corner_style, float dist, vec2 dpdx, vec2 dpdy) {
    const float h = 0.0625;
    float ddx = (sd_box(p + dpdx * h, half_size, radii, corner_style) - dist) * 16.0;
    float ddy = (sd_box(p + dpdy * h, half_size, radii, corner_style) - dist) * 16.0;
    return max(length(vec2(ddx, ddy)), 1e-4);
}

#ifdef HAS_CLIP_BUF
layout(std430, set = 0, binding = 3) readonly buffer ClipBuf { ClipNodeGPU clips[]; };
layout(set = 2, binding = 0) uniform sampler2D u_clip_mask;

float eval_layer_clip(LayerGPU l, float scale, vec2 world_px, uint clip_count, uint has_clip_mask) {
    if ((has_clip_mask & 2u) != 0u) {
        return 1.0;
    }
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
                    float d = sd_box(local_px - center, half_size, radii, corner_style_from_clip_node(clip_node_flags(cn))) * aa_scale;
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
        float d = sd_box(world_px - center, half_size, radii, corner_style_from_layer(lflags));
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

float eval_progressive_weight(vec2 local_px, vec4 bounds_px, float dir_x, float dir_y, float start_frac) {
    if (bounds_px.z <= 0.0 || bounds_px.w <= 0.0) {
        return 1.0;
    }
    float dlen = length(vec2(dir_x, dir_y));
    if (dlen <= 1e-6) {
        return 1.0;
    }
    vec2 nd = vec2(dir_x, dir_y) / dlen;
    float span = abs(nd.x) + abs(nd.y);
    if (span <= 1e-6) {
        return 1.0;
    }
    vec2 u = (local_px - bounds_px.xy) / bounds_px.zw - 0.5;
    float p_norm = clamp(dot(u, nd) / span + 0.5, 0.0, 1.0);
    if (start_frac >= 1.0) {
        return (p_norm >= 1.0) ? 1.0 : 0.0;
    }
    if (start_frac <= 0.0) {
        return p_norm;
    }
    return clamp((p_norm - start_frac) / (1.0 - start_frac), 0.0, 1.0);
}

float eval_progressive_lod(float blur_px, float max_level) {
    if (blur_px <= 0.0 || max_level <= 0.0) {
        return 0.0;
    }
    float lod = 5.0;
    if (blur_px <= 2.0) {
        lod = blur_px * 0.5;
    } else if (blur_px <= 4.5) {
        lod = 1.0 + (blur_px - 2.0) / 2.5;
    } else if (blur_px <= 9.5) {
        lod = 2.0 + (blur_px - 4.5) / 5.0;
    } else if (blur_px <= 19.5) {
        lod = 3.0 + (blur_px - 9.5) / 10.0;
    } else if (blur_px <= 39.5) {
        lod = 4.0 + (blur_px - 19.5) / 20.0;
    }
    return clamp(lod, 0.0, max_level);
}

float eval_mask_cov(vec4 m, uint mode) {
    if (mode == 1u) {
        return m.a;
    }
    if (mode == 2u) {
        return clamp(0.2126 * m.r + 0.7152 * m.g + 0.0722 * m.b, 0.0, 1.0);
    }
    if (mode == 3u) {
        return 1.0 - m.a;
    }
    return 1.0;
}

vec3 blend_hard_light(vec3 cb, vec3 cs) {
    vec3 lo = 2.0 * cb * cs;
    vec3 hi = 1.0 - 2.0 * (1.0 - cb) * (1.0 - cs);
    return mix(hi, lo, lessThanEqual(cs, vec3(0.5)));
}

vec3 blend_color_dodge(vec3 cb, vec3 cs) {
    vec3 res;
    for (int i = 0; i < 3; i++) {
        if (cb[i] <= 0.0) {
            res[i] = 0.0;
        } else if (cs[i] >= 1.0) {
            res[i] = 1.0;
        } else {
            res[i] = min(1.0, cb[i] / (1.0 - cs[i]));
        }
    }
    return res;
}

vec3 blend_color_burn(vec3 cb, vec3 cs) {
    vec3 res;
    for (int i = 0; i < 3; i++) {
        if (cb[i] >= 1.0) {
            res[i] = 1.0;
        } else if (cs[i] <= 0.0) {
            res[i] = 0.0;
        } else {
            res[i] = 1.0 - min(1.0, (1.0 - cb[i]) / cs[i]);
        }
    }
    return res;
}

vec3 blend_soft_light(vec3 cb, vec3 cs) {
    vec3 d_lo = ((16.0 * cb - 12.0) * cb + 4.0) * cb;
    vec3 d_hi = sqrt(max(cb, vec3(0.0)));
    vec3 d = mix(d_hi, d_lo, lessThanEqual(cb, vec3(0.25)));
    vec3 lo = cb - (1.0 - 2.0 * cs) * cb * (1.0 - cb);
    vec3 hi = cb + (2.0 * cs - 1.0) * (d - cb);
    return mix(hi, lo, lessThanEqual(cs, vec3(0.5)));
}

float blend_lum(vec3 c) { return 0.3 * c.r + 0.59 * c.g + 0.11 * c.b; }
float blend_sat(vec3 c) { return max(c.r, max(c.g, c.b)) - min(c.r, min(c.g, c.b)); }

vec3 blend_clip_color(vec3 c) {
    float l = blend_lum(c);
    float n = min(c.r, min(c.g, c.b));
    float x = max(c.r, max(c.g, c.b));
    if (n < 0.0) {
        c = l + ((c - l) * l) / max(l - n, 1e-6);
    }
    if (x > 1.0) {
        c = l + ((c - l) * (1.0 - l)) / max(x - l, 1e-6);
    }
    return c;
}

vec3 blend_set_lum(vec3 c, float l) {
    return blend_clip_color(c + (l - blend_lum(c)));
}

vec3 blend_set_sat(vec3 c, float s) {
    float mn = min(c.r, min(c.g, c.b));
    float mx = max(c.r, max(c.g, c.b));
    if (mx <= mn) {
        return vec3(0.0);
    }
    return ((c - mn) * s) / (mx - mn);
}

vec4 eval_blend_mode(uint mode, vec4 s, vec4 d) {
    if (mode == 0u) {
        float inv_sa = 1.0 - s.a;
        return vec4(s.rgb + d.rgb * inv_sa, s.a + d.a * inv_sa);
    }
    if (mode == 16u || mode == 20u) {
        return min(vec4(1.0), s + d);
    }
    if (mode == 17u) {
        return s * d.a;
    }
    if (mode == 18u) {
        return d * s.a;
    }
    if (mode == 19u) {
        return s * (1.0 - d.a);
    }
    vec3 cs = (s.a > 1e-6) ? clamp(s.rgb / s.a, 0.0, 1.0) : vec3(0.0);
    vec3 cb = (d.a > 1e-6) ? clamp(d.rgb / d.a, 0.0, 1.0) : vec3(0.0);
    vec3 b = cs;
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
    else if (mode == 11u) { b = cb + cs - 2.0 * cb * cs; }
    else if (mode == 12u) { b = blend_set_lum(blend_set_sat(cs, blend_sat(cb)), blend_lum(cb)); }
    else if (mode == 13u) { b = blend_set_lum(blend_set_sat(cb, blend_sat(cs)), blend_lum(cb)); }
    else if (mode == 14u) { b = blend_set_lum(cs, blend_lum(cb)); }
    else if (mode == 15u) { b = blend_set_lum(cb, blend_lum(cs)); }
    float sada = s.a * d.a;
    vec3 rgb = (1.0 - s.a) * d.rgb + (1.0 - d.a) * s.rgb + sada * b;
    float a = clamp(s.a + d.a - sada, 0.0, 1.0);
    return vec4(clamp(rgb, vec3(0.0), vec3(a)), a);
}
