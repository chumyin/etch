// Common GPU data structures and SDF/clip/color helpers for Etch Vulkan shaders.
// Struct layouts match internal/scene (64 B PrimitiveGPU, 64 B LayerGPU, 32 B ParamEntryGPU).

struct PrimitiveGPU {
    uvec4 header;      // [0]: kind|atlas<<8|flags<<16, [1]: layer_id|param_id<<16, [2]: aux_id|extra_param_id<<16, [3]: inline_color
    vec4  bounds;      // x, y, w, h in layer-local DIPs
    vec4  uv_or_radii; // corner radii [tl, tr, br, bl] OR atlas pixel rect (u, v, uw, vh)
    vec4  extra;       // Rect: extra.x=borderWidth; Image: extra.x=cornerRadius; Shadow: x=blur, y=spread; Blur: x=radius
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

struct FrameUniforms {
    float viewport_w;
    float viewport_h;
    float scale;
    uint  param_count;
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
    uint  pad0;
    uint  pad1;
    uint  pad2;
};

const uint PRIM_FLAG_INLINE_COLOR = 1u << 0;
const uint PRIM_FLAG_HAIRLINE     = 1u << 4;

const uint LAYER_CLIP_TIER_MASK   = 0x7u;
const uint CLIP_NONE              = 0u;
const uint CLIP_ROUNDED_SDF       = 2u;
const uint CLIP_STENCIL           = 3u;

uint prim_flags(PrimitiveGPU p)          { return (p.header.x >> 16u) & 0xFFFFu; }
uint prim_layer_id(PrimitiveGPU p)       { return p.header.y & 0xFFFFu; }
uint prim_param_id(PrimitiveGPU p)       { return (p.header.y >> 16u) & 0xFFFFu; }
uint prim_extra_param_id(PrimitiveGPU p) { return (p.header.z >> 16u) & 0xFFFFu; }
uint prim_inline_color(PrimitiveGPU p)   { return p.header.w; }
uint layer_flags(LayerGPU l)             { return l.flags_aux & 0xFFFFu; }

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

float sd_rounded_box(vec2 p, vec2 b, vec4 r) {
    float rad = (p.x >= 0.0) ? ((p.y < 0.0) ? r.y : r.z) : ((p.y < 0.0) ? r.x : r.w);
    rad = clamp(rad, 0.0, min(b.x, b.y));
    vec2 q = abs(p) - b + rad;
    return length(max(q, 0.0)) + min(max(q.x, q.y), 0.0) - rad;
}

float eval_layer_clip(LayerGPU l, float scale, vec2 world_px) {
    uint tier = layer_flags(l) & LAYER_CLIP_TIER_MASK;
    if (tier == CLIP_NONE) {
        return 1.0;
    }
    float cx = l.cb0 * scale;
    float cy = l.cb1 * scale;
    float cw = l.cb2 * scale;
    float ch = l.cb3 * scale;
    if (cw <= 0.0 || ch <= 0.0) {
        return 0.0;
    }
    if (world_px.x < cx || world_px.x > cx + cw || world_px.y < cy || world_px.y > cy + ch) {
        return 0.0;
    }
    bool has_radii = l.cr0 > 0.0 || l.cr1 > 0.0 || l.cr2 > 0.0 || l.cr3 > 0.0;
    if (tier == CLIP_ROUNDED_SDF || (tier == CLIP_STENCIL && has_radii)) {
        vec2 half_size = vec2(cw * 0.5, ch * 0.5);
        vec2 center = vec2(cx + half_size.x, cy + half_size.y);
        vec4 radii = vec4(l.cr0, l.cr1, l.cr2, l.cr3) * scale;
        float d = sd_rounded_box(world_px - center, half_size, radii);
        return clamp(0.5 - d, 0.0, 1.0);
    }
    return 1.0;
}

vec2 clamp_atlas_uv(vec4 uv_rect, vec2 norm_uv, uint tex_w, uint tex_h) {
    float su = uv_rect.x + norm_uv.x * uv_rect.z;
    float sv = uv_rect.y + norm_uv.y * uv_rect.w;
    float min_u = uv_rect.x + 0.5;
    float max_u = uv_rect.x + max(uv_rect.z - 0.5, 0.5);
    float min_v = uv_rect.y + 0.5;
    float max_v = uv_rect.y + max(uv_rect.w - 0.5, 0.5);
    return vec2(
        clamp(su, min_u, max_u) / float(tex_w),
        clamp(sv, min_v, max_v) / float(tex_h)
    );
}
