#include <metal_stdlib>
using namespace metal;

// Exact host-mirrored GPU structures matching internal/scene (64 B / 64 B / 32 B).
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
    float4   extra;        // Rect: extra[0]=borderWidth; Image: extra[0]=cornerRadius; Shadow: extra[0]=blur, extra[1]=spread; Blur: extra[0]=radius
};

struct LayerGPU {
    float    transform[6];    // [a, b, c, d, tx, ty] in world DIPs
    float    clip_bounds[4];  // world clip rect (x, y, w, h)
    float    clip_radii[4];   // corner radii in world DIPs
    float    opacity;
    uint16_t flags;           // low 3 bits = ClipTier | flags
    uint16_t clip_aux;
};

struct ParamEntryGPU {
    float4 color;
    float4 scalars;
};

struct FrameUniforms {
    float    viewport_w;
    float    viewport_h;
    float    scale;
    uint32_t param_count;
};

struct BlurUniforms {
    float4 bounds_px;  // x, y, w, h in physical pixels
    float4 radii_px;   // corner radii in physical pixels
    float4 tint;       // premultiplied RGBA
    float  texel_x;
    float  texel_y;
    float  radius_px;
    float  opacity;
    uint32_t has_tint;
    uint32_t pad0;
    uint32_t pad1;
    uint32_t pad2;
};

static_assert(sizeof(PrimitiveGPU) == 64, "PrimitiveGPU must be 64 bytes");
static_assert(sizeof(LayerGPU) == 64, "LayerGPU must be 64 bytes");
static_assert(sizeof(ParamEntryGPU) == 32, "ParamEntryGPU must be 32 bytes");

constant uint16_t PRIM_FLAG_INLINE_COLOR  = 1u << 0;
constant uint16_t PRIM_FLAG_HAIRLINE      = 1u << 4;

constant uint16_t LAYER_CLIP_TIER_MASK    = 0x7u;
constant uint16_t CLIP_NONE               = 0u;
constant uint16_t CLIP_ROUNDED_SDF        = 2u;
constant uint16_t CLIP_STENCIL            = 3u;

struct QuadOut {
    float4 position [[position]];
    float2 local_px;
    float2 world_px;
    float2 norm_uv;
    uint   prim_id [[flat]];
};

struct FullscreenOut {
    float4 position [[position]];
    float2 uv;
};

inline float2 transform_pt(constant LayerGPU &layer, float x, float y) {
    return float2(
        layer.transform[0] * x + layer.transform[2] * y + layer.transform[4],
        layer.transform[1] * x + layer.transform[3] * y + layer.transform[5]
    );
}

inline float4 unpack_rgba8(uint32_t rgba) {
    return float4(
        float(rgba & 0xFFu),
        float((rgba >> 8u) & 0xFFu),
        float((rgba >> 16u) & 0xFFu),
        float((rgba >> 24u) & 0xFFu)
    ) * (1.0f / 255.0f);
}

inline float4 resolve_color(constant PrimitiveGPU &p, device const ParamEntryGPU *params, uint32_t param_count) {
    if ((p.flags & PRIM_FLAG_INLINE_COLOR) != 0u) {
        return unpack_rgba8(p.inline_color);
    }
    if (p.param_id > 0u && uint(p.param_id) < param_count) {
        return params[p.param_id].color;
    }
    return float4(0.0f);
}

inline float4 resolve_extra_color(constant PrimitiveGPU &p, device const ParamEntryGPU *params, uint32_t param_count) {
    if (p.extra_param_id > 0u && uint(p.extra_param_id) < param_count) {
        return params[p.extra_param_id].color;
    }
    return float4(0.0f);
}

inline float sd_rounded_box(float2 p, float2 b, float4 r) {
    float rad = (p.x >= 0.0f) ? ((p.y < 0.0f) ? r.y : r.z) : ((p.y < 0.0f) ? r.x : r.w);
    rad = clamp(rad, 0.0f, min(b.x, b.y));
    float2 q = abs(p) - b + rad;
    return length(max(q, 0.0f)) + min(max(q.x, q.y), 0.0f) - rad;
}

inline float eval_layer_clip(constant LayerGPU &layer, float scale, float2 world_px) {
    uint16_t tier = layer.flags & LAYER_CLIP_TIER_MASK;
    if (tier == CLIP_NONE) {
        return 1.0f;
    }
    float cx = layer.clip_bounds[0] * scale;
    float cy = layer.clip_bounds[1] * scale;
    float cw = layer.clip_bounds[2] * scale;
    float ch = layer.clip_bounds[3] * scale;
    if (cw <= 0.0f || ch <= 0.0f) {
        return 0.0f;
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
        float d = sd_rounded_box(world_px - center, half_size, radii);
        return clamp(0.5f - d, 0.0f, 1.0f);
    }
    return 1.0f;
}

inline QuadOut emit_quad(
    uint vid,
    uint iid,
    constant PrimitiveGPU *prims,
    constant LayerGPU *layers,
    constant FrameUniforms &u,
    float expand_px
) {
    constant PrimitiveGPU &p = prims[iid];
    constant LayerGPU &layer = layers[p.layer_id];

    float scale = (u.scale > 0.0f) ? u.scale : 1.0f;
    float expand_dip = expand_px / scale;

    float x0 = p.bounds.x - expand_dip;
    float y0 = p.bounds.y - expand_dip;
    float x1 = p.bounds.x + p.bounds.z + expand_dip;
    float y1 = p.bounds.y + p.bounds.w + expand_dip;

    // 2 triangles covering quad [0..5]: (0,0), (1,0), (0,1), (1,0), (1,1), (0,1)
    constexpr float2 corners[6] = {
        float2(0.0f, 0.0f), float2(1.0f, 0.0f), float2(0.0f, 1.0f),
        float2(1.0f, 0.0f), float2(1.0f, 1.0f), float2(0.0f, 1.0f)
    };
    float2 c = corners[vid % 6u];
    float lx = mix(x0, x1, c.x);
    float ly = mix(y0, y1, c.y);

    float2 world_dip = transform_pt(layer, lx, ly);
    float2 world_px = world_dip * scale;

    float ndc_x = (world_px.x / u.viewport_w) * 2.0f - 1.0f;
    float ndc_y = 1.0f - (world_px.y / u.viewport_h) * 2.0f;

    QuadOut out;
    out.position = float4(ndc_x, ndc_y, 0.0f, 1.0f);
    out.local_px = float2(lx * scale, ly * scale);
    out.world_px = world_px;
    out.norm_uv = float2(
        (lx - p.bounds.x) / max(p.bounds.z, 1e-6f),
        (ly - p.bounds.y) / max(p.bounds.w, 1e-6f)
    );
    out.prim_id = iid;
    return out;
}

vertex QuadOut vs_quad(
    uint vid [[vertex_id]],
    uint iid [[instance_id]],
    constant PrimitiveGPU *prims [[buffer(0)]],
    constant LayerGPU *layers [[buffer(1)]],
    constant FrameUniforms &u [[buffer(2)]]
) {
    return emit_quad(vid, iid, prims, layers, u, 1.0f);
}

vertex QuadOut vs_shadow(
    uint vid [[vertex_id]],
    uint iid [[instance_id]],
    constant PrimitiveGPU *prims [[buffer(0)]],
    constant LayerGPU *layers [[buffer(1)]],
    constant FrameUniforms &u [[buffer(2)]]
) {
    constant PrimitiveGPU &p = prims[iid];
    float scale = (u.scale > 0.0f) ? u.scale : 1.0f;
    float blur_px = max(p.extra.x * scale, 0.0f);
    float spread_px = p.extra.y * scale;
    float expand_px = 3.0f * blur_px + max(spread_px, 0.0f) + 1.0f;
    return emit_quad(vid, iid, prims, layers, u, expand_px);
}

fragment float4 fs_rect(
    QuadOut in [[stage_in]],
    constant PrimitiveGPU *prims [[buffer(0)]],
    constant LayerGPU *layers [[buffer(1)]],
    device const ParamEntryGPU *params [[buffer(2)]],
    constant FrameUniforms &u [[buffer(3)]]
) {
    constant PrimitiveGPU &p = prims[in.prim_id];
    constant LayerGPU &layer = layers[p.layer_id];
    float scale = (u.scale > 0.0f) ? u.scale : 1.0f;

    float clip_cov = eval_layer_clip(layer, scale, in.world_px) * layer.opacity;
    if (clip_cov <= 0.0f) {
        discard_fragment();
    }

    float hx = p.bounds.z * 0.5f * scale;
    float hy = p.bounds.w * 0.5f * scale;
    float2 center = float2(p.bounds.x * scale + hx, p.bounds.y * scale + hy);
    float4 radii = p.uv_or_radii * scale;

    float dist = sd_rounded_box(in.local_px - center, float2(hx, hy), radii);
    float cov_out = clamp(0.5f - dist, 0.0f, 1.0f);
    if (cov_out <= 0.0f) {
        discard_fragment();
    }

    float4 fill = resolve_color(p, params, u.param_count);
    float border_w = p.extra.x * scale;
    if ((p.flags & PRIM_FLAG_HAIRLINE) != 0u && p.extra.x > 0.0f && border_w < 1.0f) {
        border_w = 1.0f;
    }

    float4 out_col;
    if (border_w > 0.0f) {
        float4 border = resolve_extra_color(p, params, u.param_count);
        float cov_in = clamp(0.5f - (dist + border_w), 0.0f, 1.0f);
        float w_border = max(cov_out - cov_in, 0.0f);
        out_col = fill * cov_in + border * w_border;
    } else {
        out_col = fill * cov_out;
    }
    return out_col * clip_cov;
}

fragment float4 fs_shadow(
    QuadOut in [[stage_in]],
    constant PrimitiveGPU *prims [[buffer(0)]],
    constant LayerGPU *layers [[buffer(1)]],
    device const ParamEntryGPU *params [[buffer(2)]],
    constant FrameUniforms &u [[buffer(3)]]
) {
    constant PrimitiveGPU &p = prims[in.prim_id];
    constant LayerGPU &layer = layers[p.layer_id];
    float scale = (u.scale > 0.0f) ? u.scale : 1.0f;

    float clip_cov = eval_layer_clip(layer, scale, in.world_px) * layer.opacity;
    if (clip_cov <= 0.0f) {
        discard_fragment();
    }

    float blur_px = max(p.extra.x * scale, 0.0f);
    float spread_px = p.extra.y * scale;
    float hx = max(p.bounds.z * 0.5f * scale + spread_px, 0.0f);
    float hy = max(p.bounds.w * 0.5f * scale + spread_px, 0.0f);
    float2 center = float2(
        p.bounds.x * scale + p.bounds.z * 0.5f * scale,
        p.bounds.y * scale + p.bounds.w * 0.5f * scale
    );
    float4 radii = max(p.uv_or_radii * scale + spread_px, 0.0f);
    float d = sd_rounded_box(in.local_px - center, float2(hx, hy), radii);

    float cov;
    if (blur_px <= 0.5f) {
        cov = clamp(0.5f - d, 0.0f, 1.0f);
    } else {
        float sigma = blur_px * 0.5f;
        float z = d / (sigma * 1.41421356f);
        float az = fabs(z);
        float t = 1.0f / (1.0f + 0.3275911f * az);
        float erfc_abs = t * (0.254829592f + t * (-0.284496736f + t * (1.421413741f + t * (-1.453152027f + t * 1.061405429f)))) * exp(-z * z);
        cov = (z >= 0.0f) ? (0.5f * erfc_abs) : (1.0f - 0.5f * erfc_abs);
    }
    if (cov <= 0.0f) {
        discard_fragment();
    }
    float4 col = resolve_color(p, params, u.param_count);
    return col * (cov * clip_cov);
}

inline float2 clamp_atlas_uv(float4 uv_rect, float2 norm_uv, uint tex_w, uint tex_h) {
    float su = uv_rect.x + norm_uv.x * uv_rect.z;
    float sv = uv_rect.y + norm_uv.y * uv_rect.w;
    float min_u = uv_rect.x + 0.5f;
    float max_u = uv_rect.x + max(uv_rect.z - 0.5f, 0.5f);
    float min_v = uv_rect.y + 0.5f;
    float max_v = uv_rect.y + max(uv_rect.w - 0.5f, 0.5f);
    return float2(
        clamp(su, min_u, max_u) / float(tex_w),
        clamp(sv, min_v, max_v) / float(tex_h)
    );
}

fragment float4 fs_glyph_mask(
    QuadOut in [[stage_in]],
    constant PrimitiveGPU *prims [[buffer(0)]],
    constant LayerGPU *layers [[buffer(1)]],
    device const ParamEntryGPU *params [[buffer(2)]],
    constant FrameUniforms &u [[buffer(3)]],
    texture2d<float> atlasTex [[texture(0)]],
    sampler samp [[sampler(0)]]
) {
    constant PrimitiveGPU &p = prims[in.prim_id];
    constant LayerGPU &layer = layers[p.layer_id];
    float scale = (u.scale > 0.0f) ? u.scale : 1.0f;

    float clip_cov = eval_layer_clip(layer, scale, in.world_px) * layer.opacity;
    if (clip_cov <= 0.0f) {
        discard_fragment();
    }
    if (in.norm_uv.x < 0.0f || in.norm_uv.x >= 1.0f || in.norm_uv.y < 0.0f || in.norm_uv.y >= 1.0f) {
        discard_fragment();
    }
    float2 uv = clamp_atlas_uv(p.uv_or_radii, in.norm_uv, atlasTex.get_width(), atlasTex.get_height());
    float cov = atlasTex.sample(samp, uv).r;
    if (cov <= 0.0f) {
        discard_fragment();
    }
    float4 ink = resolve_color(p, params, u.param_count);
    return ink * (cov * clip_cov);
}

fragment float4 fs_glyph_color(
    QuadOut in [[stage_in]],
    constant PrimitiveGPU *prims [[buffer(0)]],
    constant LayerGPU *layers [[buffer(1)]],
    device const ParamEntryGPU *params [[buffer(2)]],
    constant FrameUniforms &u [[buffer(3)]],
    texture2d<float> atlasTex [[texture(0)]],
    sampler samp [[sampler(0)]]
) {
    constant PrimitiveGPU &p = prims[in.prim_id];
    constant LayerGPU &layer = layers[p.layer_id];
    float scale = (u.scale > 0.0f) ? u.scale : 1.0f;

    float clip_cov = eval_layer_clip(layer, scale, in.world_px) * layer.opacity;
    if (clip_cov <= 0.0f) {
        discard_fragment();
    }
    if (in.norm_uv.x < 0.0f || in.norm_uv.x >= 1.0f || in.norm_uv.y < 0.0f || in.norm_uv.y >= 1.0f) {
        discard_fragment();
    }
    float2 uv = clamp_atlas_uv(p.uv_or_radii, in.norm_uv, atlasTex.get_width(), atlasTex.get_height());
    float4 c = atlasTex.sample(samp, uv);
    if (c.a <= 0.0f) {
        discard_fragment();
    }
    if (p.param_id != 0u) {
        float4 tint = resolve_color(p, params, u.param_count);
        c *= tint;
    }
    return c * clip_cov;
}

fragment float4 fs_glyph_subpixel(
    QuadOut in [[stage_in]],
    constant PrimitiveGPU *prims [[buffer(0)]],
    constant LayerGPU *layers [[buffer(1)]],
    device const ParamEntryGPU *params [[buffer(2)]],
    constant FrameUniforms &u [[buffer(3)]],
    texture2d<float> atlasTex [[texture(0)]],
    sampler samp [[sampler(0)]]
) {
    constant PrimitiveGPU &p = prims[in.prim_id];
    constant LayerGPU &layer = layers[p.layer_id];
    float scale = (u.scale > 0.0f) ? u.scale : 1.0f;

    float clip_cov = eval_layer_clip(layer, scale, in.world_px) * layer.opacity;
    if (clip_cov <= 0.0f) {
        discard_fragment();
    }
    if (in.norm_uv.x < 0.0f || in.norm_uv.x >= 1.0f || in.norm_uv.y < 0.0f || in.norm_uv.y >= 1.0f) {
        discard_fragment();
    }
    float2 uv = clamp_atlas_uv(p.uv_or_radii, in.norm_uv, atlasTex.get_width(), atlasTex.get_height());
    float3 m = atlasTex.sample(samp, uv).rgb;
    float ma = max(m.r, max(m.g, m.b));
    if (ma <= 0.0f) {
        discard_fragment();
    }
    float4 ink = resolve_color(p, params, u.param_count);
    return float4(ink.rgb * m, ink.a * ma) * clip_cov;
}

fragment float4 fs_image(
    QuadOut in [[stage_in]],
    constant PrimitiveGPU *prims [[buffer(0)]],
    constant LayerGPU *layers [[buffer(1)]],
    device const ParamEntryGPU *params [[buffer(2)]],
    constant FrameUniforms &u [[buffer(3)]],
    texture2d<float> imgTex [[texture(0)]],
    sampler samp [[sampler(0)]]
) {
    constant PrimitiveGPU &p = prims[in.prim_id];
    constant LayerGPU &layer = layers[p.layer_id];
    float scale = (u.scale > 0.0f) ? u.scale : 1.0f;

    float clip_cov = eval_layer_clip(layer, scale, in.world_px) * layer.opacity;
    if (clip_cov <= 0.0f) {
        discard_fragment();
    }

    float iw = p.bounds.z * scale;
    float ih = p.bounds.w * scale;
    float hx = iw * 0.5f;
    float hy = ih * 0.5f;
    float2 center = float2(p.bounds.x * scale + hx, p.bounds.y * scale + hy);
    float rad = max(p.extra.x * scale, 0.0f);

    float edge_cov = 1.0f;
    if (rad > 0.0f) {
        edge_cov = clamp(0.5f - sd_rounded_box(in.local_px - center, float2(hx, hy), float4(rad)), 0.0f, 1.0f);
    } else if (in.norm_uv.x < 0.0f || in.norm_uv.x >= 1.0f || in.norm_uv.y < 0.0f || in.norm_uv.y >= 1.0f) {
        edge_cov = 0.0f;
    }
    if (edge_cov <= 0.0f) {
        discard_fragment();
    }

    float tw = float(imgTex.get_width());
    float th = float(imgTex.get_height());
    float4 uv_rect = p.uv_or_radii;
    if (uv_rect.z <= 0.0f || uv_rect.w <= 0.0f) {
        uv_rect = float4(0.0f, 0.0f, tw, th);
    } else if (uv_rect.x >= 0.0f && uv_rect.y >= 0.0f &&
               uv_rect.x + uv_rect.z <= 1.0001f && uv_rect.y + uv_rect.w <= 1.0001f &&
               (tw > 1.0f || th > 1.0f)) {
        uv_rect = float4(uv_rect.x * tw, uv_rect.y * th, uv_rect.z * tw, uv_rect.w * th);
    }
    float2 uv = clamp_atlas_uv(uv_rect, in.norm_uv, imgTex.get_width(), imgTex.get_height());
    float4 sample_col = imgTex.sample(samp, uv);

    float4 tint = float4(1.0f);
    if (p.param_id != 0u || (p.flags & PRIM_FLAG_INLINE_COLOR) != 0u) {
        tint = resolve_color(p, params, u.param_count);
    }
    return sample_col * tint * (edge_cov * clip_cov);
}

fragment float4 fs_clip_mask(
    QuadOut in [[stage_in]],
    constant PrimitiveGPU *prims [[buffer(0)]],
    constant LayerGPU *layers [[buffer(1)]],
    device const ParamEntryGPU *params [[buffer(2)]],
    constant FrameUniforms &u [[buffer(3)]],
    texture2d<float> maskTex [[texture(0)]],
    sampler samp [[sampler(0)]]
) {
    constant PrimitiveGPU &p = prims[in.prim_id];
    constant LayerGPU &layer = layers[p.layer_id];
    float scale = (u.scale > 0.0f) ? u.scale : 1.0f;

    float clip_cov = eval_layer_clip(layer, scale, in.world_px) * layer.opacity;
    if (clip_cov <= 0.0f) {
        discard_fragment();
    }
    if (in.norm_uv.x < 0.0f || in.norm_uv.x >= 1.0f || in.norm_uv.y < 0.0f || in.norm_uv.y >= 1.0f) {
        discard_fragment();
    }
    float2 uv = clamp_atlas_uv(p.uv_or_radii, in.norm_uv, maskTex.get_width(), maskTex.get_height());
    float cov = maskTex.sample(samp, uv).r;
    if (cov <= 0.0f) {
        discard_fragment();
    }
    float4 ink = float4(1.0f);
    if (p.param_id != 0u || (p.flags & PRIM_FLAG_INLINE_COLOR) != 0u) {
        ink = resolve_color(p, params, u.param_count);
    }
    return ink * (cov * clip_cov);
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

fragment float4 fs_clear(FullscreenOut in [[stage_in]]) {
    return float4(0.0f, 0.0f, 0.0f, 0.0f);
}

// B5 Dual-Kawase downsample blur tap pattern.
fragment float4 fs_blur_downsample(
    FullscreenOut in [[stage_in]],
    constant BlurUniforms &bu [[buffer(0)]],
    texture2d<float> srcTex [[texture(0)]],
    sampler samp [[sampler(0)]]
) {
    float2 hp = float2(bu.texel_x, bu.texel_y);
    float4 sum = srcTex.sample(samp, in.uv) * 4.0f;
    sum += srcTex.sample(samp, in.uv - hp);
    sum += srcTex.sample(samp, in.uv + hp);
    sum += srcTex.sample(samp, in.uv + float2(hp.x, -hp.y));
    sum += srcTex.sample(samp, in.uv + float2(-hp.x, hp.y));
    return sum * 0.125f;
}

// B5 Dual-Kawase upsample tent filter.
fragment float4 fs_blur_upsample(
    FullscreenOut in [[stage_in]],
    constant BlurUniforms &bu [[buffer(0)]],
    texture2d<float> srcTex [[texture(0)]],
    sampler samp [[sampler(0)]]
) {
    float2 hp = float2(bu.texel_x, bu.texel_y);
    float4 sum = float4(0.0f);
    sum += srcTex.sample(samp, in.uv + float2(-hp.x * 2.0f, 0.0f));
    sum += srcTex.sample(samp, in.uv + float2(-hp.x, hp.y)) * 2.0f;
    sum += srcTex.sample(samp, in.uv + float2(0.0f, hp.y * 2.0f));
    sum += srcTex.sample(samp, in.uv + float2(hp.x, hp.y)) * 2.0f;
    sum += srcTex.sample(samp, in.uv + float2(hp.x * 2.0f, 0.0f));
    sum += srcTex.sample(samp, in.uv + float2(hp.x, -hp.y)) * 2.0f;
    sum += srcTex.sample(samp, in.uv + float2(0.0f, -hp.y * 2.0f));
    sum += srcTex.sample(samp, in.uv + float2(-hp.x, -hp.y)) * 2.0f;
    return sum * (1.0f / 12.0f);
}

fragment float4 fs_backdrop_composite(
    FullscreenOut in [[stage_in]],
    constant BlurUniforms &bu [[buffer(0)]],
    texture2d<float> blurTex [[texture(0)]],
    sampler samp [[sampler(0)]]
) {
    float2 px = in.position.xy;
    float2 half_size = bu.bounds_px.zw * 0.5f;
    float2 center = bu.bounds_px.xy + half_size;
    float cov = clamp(0.5f - sd_rounded_box(px - center, half_size, bu.radii_px), 0.0f, 1.0f) * bu.opacity;
    if (cov <= 0.0f) {
        discard_fragment();
    }
    float4 blurred = blurTex.sample(samp, in.uv);
    if (bu.has_tint != 0u && bu.tint.a > 0.0f) {
        blurred = bu.tint + blurred * (1.0f - bu.tint.a);
    }
    return blurred * cov;
}

fragment void fs_stencil_write(
    QuadOut in [[stage_in]],
    constant PrimitiveGPU *prims [[buffer(0)]],
    constant LayerGPU *layers [[buffer(1)]],
    constant FrameUniforms &u [[buffer(3)]]
) {
    constant PrimitiveGPU &p = prims[in.prim_id];
    constant LayerGPU &layer = layers[p.layer_id];
    float scale = (u.scale > 0.0f) ? u.scale : 1.0f;
    if (eval_layer_clip(layer, scale, in.world_px) <= 0.0f) {
        discard_fragment();
    }
}
