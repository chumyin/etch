// Exact host-mirrored GPU structures matching internal/scene (64 B / 64 B / 32 B).

struct PrimitiveGPU {
    uint4  header;       // x: kind(0..7) | atlas_kind(8..15) | flags(16..31)
                         // y: layer_id(0..15) | param_id(16..31)
                         // z: aux_id(0..15) | extra_param_id(16..31)
                         // w: inline_color
    float4 bounds;       // x, y, w, h in layer-local DIPs
    float4 uv_or_radii;  // corner radii [tl, tr, br, bl] OR atlas pixel rect (u, v, uw, vh)
    float4 extra;        // Rect: extra.x=borderWidth; Image: extra.x=cornerRadius; Shadow: extra.x=blur, extra.y=spread; Blur: extra.x=radius
};

struct LayerGPU {
    float t0, t1, t2, t3, t4, t5;     // [a, b, c, d, tx, ty] in world DIPs
    float cb0, cb1, cb2, cb3;         // world clip rect (x, y, w, h)
    float cr0, cr1, cr2, cr3;         // corner radii in world DIPs
    float opacity;
    uint  flags_aux;                  // low 16 bits = flags (low 3 bits = ClipTier), high 16 bits = clip_aux
};

struct ParamEntryGPU {
    float4 color;
    float4 scalars;
};

cbuffer FrameCB : register(b0) {
    float viewport_w;
    float viewport_h;
    float scale;
    uint  param_count;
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
    uint   blur_pad0;
    uint   blur_pad1;
    uint   blur_pad2;
};

cbuffer DrawCB : register(b2) {
    uint  base_instance;
    uint3 draw_pad;
};

StructuredBuffer<PrimitiveGPU>  prims  : register(t0);
StructuredBuffer<LayerGPU>      layers : register(t1);
StructuredBuffer<ParamEntryGPU> params : register(t2);
Texture2D                       tex0   : register(t3);
SamplerState                    samp0  : register(s0);

static const uint PRIM_KIND_RECT         = 0u;
static const uint PRIM_KIND_SHADOW       = 3u;

static const uint PRIM_FLAG_INLINE_COLOR = 1u << 0;
static const uint PRIM_FLAG_HAIRLINE     = 1u << 4;

static const uint LAYER_CLIP_TIER_MASK   = 0x7u;
static const uint CLIP_NONE              = 0u;
static const uint CLIP_ROUNDED_SDF       = 2u;
static const uint CLIP_STENCIL           = 3u;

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
uint prim_flags(PrimitiveGPU p)          { return (p.header.x >> 16u) & 0xFFFFu; }
uint prim_layer_id(PrimitiveGPU p)       { return p.header.y & 0xFFFFu; }
uint prim_param_id(PrimitiveGPU p)       { return (p.header.y >> 16u) & 0xFFFFu; }
uint prim_extra_param_id(PrimitiveGPU p) { return (p.header.z >> 16u) & 0xFFFFu; }
uint prim_inline_color(PrimitiveGPU p)   { return p.header.w; }
uint layer_flags(LayerGPU l)             { return l.flags_aux & 0xFFFFu; }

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

float sd_rounded_box(float2 p, float2 b, float4 r) {
    float rad = (p.x >= 0.0) ? ((p.y < 0.0) ? r.y : r.z) : ((p.y < 0.0) ? r.x : r.w);
    rad = clamp(rad, 0.0, min(b.x, b.y));
    float2 q = abs(p) - b + rad;
    float2 qp = max(q, 0.0);
    float outside = (qp.x > 0.0 && qp.y > 0.0) ? length(qp) : (qp.x + qp.y);
    return outside + min(max(q.x, q.y), 0.0) - rad;
}

float eval_layer_clip(LayerGPU layer, float s, float2 world_px) {
    uint tier = layer_flags(layer) & LAYER_CLIP_TIER_MASK;
    if (tier == CLIP_NONE) {
        return 1.0;
    }
    float cx = layer.cb0 * s;
    float cy = layer.cb1 * s;
    float cw = layer.cb2 * s;
    float ch = layer.cb3 * s;
    if (cw <= 0.0 || ch <= 0.0) {
        return 0.0;
    }
    if (world_px.x < cx || world_px.x > cx + cw || world_px.y < cy || world_px.y > cy + ch) {
        return 0.0;
    }
    bool has_radii = layer.cr0 > 0.0 || layer.cr1 > 0.0 || layer.cr2 > 0.0 || layer.cr3 > 0.0;
    if (tier == CLIP_ROUNDED_SDF || (tier == CLIP_STENCIL && has_radii)) {
        float2 half_size = float2(cw * 0.5, ch * 0.5);
        float2 center = float2(cx + half_size.x, cy + half_size.y);
        float4 radii = float4(layer.cr0, layer.cr1, layer.cr2, layer.cr3) * s;
        float d = sd_rounded_box(world_px - center, half_size, radii);
        return clamp(0.5 - d, 0.0, 1.0);
    }
    return 1.0;
}

QuadOut emit_quad(uint vid, uint iid, float expand_px) {
    uint prim_idx = base_instance + iid;
    PrimitiveGPU p = prims[prim_idx];
    LayerGPU layer = layers[prim_layer_id(p)];

    float s = (scale > 0.0) ? scale : 1.0;
    float expand_dip = expand_px / s;

    float x0 = p.bounds.x - expand_dip;
    float y0 = p.bounds.y - expand_dip;
    float x1 = p.bounds.x + p.bounds.z + expand_dip;
    float y1 = p.bounds.y + p.bounds.w + expand_dip;

    float2 c = kQuadCorners[vid & 3u];
    float lx = lerp(x0, x1, c.x);
    float ly = lerp(y0, y1, c.y);

    float2 world_dip = transform_pt(layer, lx, ly);
    float2 world_px = world_dip * s;

    float ndc_x = (world_px.x / viewport_w) * 2.0 - 1.0;
    float ndc_y = 1.0 - (world_px.y / viewport_h) * 2.0;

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

QuadOut vs_quad(uint vid : SV_VertexID, uint iid : SV_InstanceID) {
    return emit_quad(vid, iid, 1.0);
}

QuadOut vs_shadow(uint vid : SV_VertexID, uint iid : SV_InstanceID) {
    PrimitiveGPU p = prims[base_instance + iid];
    float s = (scale > 0.0) ? scale : 1.0;
    return emit_quad(vid, iid, shadow_expand_px(p, s));
}

QuadOut vs_sdf(uint vid : SV_VertexID, uint iid : SV_InstanceID) {
    PrimitiveGPU p = prims[base_instance + iid];
    float s = (scale > 0.0) ? scale : 1.0;
    float expand_px = (prim_kind(p) == PRIM_KIND_SHADOW) ? shadow_expand_px(p, s) : 1.0;
    return emit_quad(vid, iid, expand_px);
}

float4 eval_sdf(QuadOut input, bool is_shadow) {
    PrimitiveGPU p = prims[input.prim_id];
    LayerGPU layer = layers[prim_layer_id(p)];
    float s = (scale > 0.0) ? scale : 1.0;

    float clip_cov = eval_layer_clip(layer, s, input.world_px) * layer.opacity;
    if (clip_cov <= 0.0) {
        discard;
    }

    float spread_px = is_shadow ? (p.extra.y * s) : 0.0;
    float half_w = p.bounds.z * 0.5 * s;
    float half_h = p.bounds.w * 0.5 * s;
    float hx = max(half_w + spread_px, 0.0);
    float hy = max(half_h + spread_px, 0.0);
    float2 center = float2(p.bounds.x * s + half_w, p.bounds.y * s + half_h);
    float4 radii = max(p.uv_or_radii * s + spread_px, 0.0);

    float d = sd_rounded_box(input.local_px - center, float2(hx, hy), radii);

    float4 fill = resolve_color(p);
    float4 out_col;
    if (is_shadow) {
        float blur_px = max(p.extra.x * s, 0.0);
        float cov;
        if (blur_px <= 0.5) {
            cov = clamp(0.5 - d, 0.0, 1.0);
        } else {
            float sigma = blur_px * 0.5;
            float z = d / (sigma * 1.41421356);
            float az = abs(z);
            float t = 1.0 / (1.0 + 0.3275911 * az);
            float erfc_abs = t * (0.254829592 + t * (-0.284496736 + t * (1.421413741 + t * (-1.453152027 + t * 1.061405429)))) * exp(-z * z);
            cov = (z >= 0.0) ? (0.5 * erfc_abs) : (1.0 - 0.5 * erfc_abs);
        }
        if (cov <= 0.0) {
            discard;
        }
        out_col = fill * cov;
    } else {
        float cov_out = clamp(0.5 - d, 0.0, 1.0);
        if (cov_out <= 0.0) {
            discard;
        }
        float border_w = p.extra.x * s;
        if ((prim_flags(p) & PRIM_FLAG_HAIRLINE) != 0u && p.extra.x > 0.0 && border_w < 1.0) {
            border_w = 1.0;
        }
        if (border_w > 0.0) {
            float4 border = resolve_extra_color(p);
            float cov_in = clamp(0.5 - (d + border_w), 0.0, 1.0);
            float w_border = max(cov_out - cov_in, 0.0);
            out_col = fill * cov_in + border * w_border;
        } else {
            out_col = fill * cov_out;
        }
    }
    return out_col * clip_cov;
}

float4 ps_sdf(QuadOut input) : SV_Target {
    return eval_sdf(input, prim_kind(prims[input.prim_id]) == PRIM_KIND_SHADOW);
}

float4 ps_rect(QuadOut input) : SV_Target {
    return eval_sdf(input, false);
}

float4 ps_shadow(QuadOut input) : SV_Target {
    return eval_sdf(input, true);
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

    float clip_cov = eval_layer_clip(layer, s, input.world_px) * layer.opacity;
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

float4 ps_glyph_color(QuadOut input) : SV_Target {
    PrimitiveGPU p = prims[input.prim_id];
    LayerGPU layer = layers[prim_layer_id(p)];
    float s = (scale > 0.0) ? scale : 1.0;

    float clip_cov = eval_layer_clip(layer, s, input.world_px) * layer.opacity;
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
    if (prim_param_id(p) != 0u) {
        float4 tint = resolve_color(p);
        c *= tint;
    }
    return c * clip_cov;
}

PSOutSubpixel ps_glyph_subpixel(QuadOut input) {
    PrimitiveGPU p = prims[input.prim_id];
    LayerGPU layer = layers[prim_layer_id(p)];
    float s = (scale > 0.0) ? scale : 1.0;

    float clip_cov = eval_layer_clip(layer, s, input.world_px) * layer.opacity;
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

    float clip_cov = eval_layer_clip(layer, s, input.world_px) * layer.opacity;
    if (clip_cov <= 0.0) {
        discard;
    }

    float iw = p.bounds.z * s;
    float ih = p.bounds.w * s;
    float hx = iw * 0.5;
    float hy = ih * 0.5;
    float2 center = float2(p.bounds.x * s + hx, p.bounds.y * s + hy);
    float rad = max(p.extra.x * s, 0.0);

    float edge_cov = 1.0;
    if (rad > 0.0) {
        edge_cov = clamp(0.5 - sd_rounded_box(input.local_px - center, float2(hx, hy), float4(rad, rad, rad, rad)), 0.0, 1.0);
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
    } else if (uv_rect.x >= 0.0 && uv_rect.y >= 0.0 &&
               uv_rect.x + uv_rect.z <= 1.0001 && uv_rect.y + uv_rect.w <= 1.0001 &&
               (tw > 1.0 || th > 1.0)) {
        uv_rect = float4(uv_rect.x * tw, uv_rect.y * th, uv_rect.z * tw, uv_rect.w * th);
    }
    float2 uv = clamp_atlas_uv(uv_rect, input.norm_uv, tw_u, th_u);
    float4 sample_col = tex0.SampleLevel(samp0, uv, 0.0);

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

    float clip_cov = eval_layer_clip(layer, s, input.world_px) * layer.opacity;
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

FullscreenOut vs_fullscreen(uint vid : SV_VertexID) {
    float2 p = kFullscreenPos[vid % 3u];
    FullscreenOut output;
    output.position = float4(p, 0.0, 1.0);
    output.uv = float2((p.x + 1.0) * 0.5, 1.0 - (p.y + 1.0) * 0.5);
    return output;
}

float4 ps_clear(FullscreenOut input) : SV_Target {
    return float4(0.0, 0.0, 0.0, 0.0);
}

// B5 Dual-Kawase downsample blur tap pattern.
float4 ps_blur_downsample(FullscreenOut input) : SV_Target {
    float2 hp = float2(blur_texel_x, blur_texel_y);
    float4 sum = tex0.SampleLevel(samp0, input.uv, 0.0) * 4.0;
    sum += tex0.SampleLevel(samp0, input.uv - hp, 0.0);
    sum += tex0.SampleLevel(samp0, input.uv + hp, 0.0);
    sum += tex0.SampleLevel(samp0, input.uv + float2(hp.x, -hp.y), 0.0);
    sum += tex0.SampleLevel(samp0, input.uv + float2(-hp.x, hp.y), 0.0);
    return sum * 0.125;
}

// B5 Dual-Kawase upsample tent filter.
float4 ps_blur_upsample(FullscreenOut input) : SV_Target {
    float2 hp = float2(blur_texel_x, blur_texel_y);
    float4 sum = float4(0.0, 0.0, 0.0, 0.0);
    sum += tex0.SampleLevel(samp0, input.uv + float2(-hp.x * 2.0, 0.0), 0.0);
    sum += tex0.SampleLevel(samp0, input.uv + float2(-hp.x, hp.y), 0.0) * 2.0;
    sum += tex0.SampleLevel(samp0, input.uv + float2(0.0, hp.y * 2.0), 0.0);
    sum += tex0.SampleLevel(samp0, input.uv + float2(hp.x, hp.y), 0.0) * 2.0;
    sum += tex0.SampleLevel(samp0, input.uv + float2(hp.x * 2.0, 0.0), 0.0);
    sum += tex0.SampleLevel(samp0, input.uv + float2(hp.x, -hp.y), 0.0) * 2.0;
    sum += tex0.SampleLevel(samp0, input.uv + float2(0.0, -hp.y * 2.0), 0.0);
    sum += tex0.SampleLevel(samp0, input.uv + float2(-hp.x, -hp.y), 0.0) * 2.0;
    return sum * (1.0 / 12.0);
}

float4 ps_backdrop_composite(FullscreenOut input) : SV_Target {
    float2 px = input.position.xy;
    float2 half_size = blur_bounds_px.zw * 0.5;
    float2 center = blur_bounds_px.xy + half_size;
    float cov = clamp(0.5 - sd_rounded_box(px - center, half_size, blur_radii_px), 0.0, 1.0) * blur_opacity;
    if (cov <= 0.0) {
        discard;
    }
    float4 blurred = tex0.SampleLevel(samp0, input.uv, 0.0);
    if (blur_has_tint != 0u && blur_tint.a > 0.0) {
        blurred = blur_tint + blurred * (1.0 - blur_tint.a);
    }
    return blurred * cov;
}

float4 ps_stencil_write(QuadOut input) : SV_Target {
    PrimitiveGPU p = prims[input.prim_id];
    LayerGPU layer = layers[prim_layer_id(p)];
    float s = (scale > 0.0) ? scale : 1.0;
    if (eval_layer_clip(layer, s, input.world_px) <= 0.0) {
        discard;
    }
    return float4(0.0, 0.0, 0.0, 0.0);
}
