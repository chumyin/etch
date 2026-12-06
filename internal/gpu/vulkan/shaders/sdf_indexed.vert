#version 450
#include "common.glsl"

layout(std430, set = 0, binding = 0) readonly buffer PrimBuf    { PrimitiveGPU prims[]; };
layout(std430, set = 0, binding = 1) readonly buffer LayerBuf   { LayerGPU layers[]; };
layout(std430, set = 0, binding = 2) readonly buffer ParamBuf   { ParamEntryGPU params[]; };
layout(std430, set = 0, binding = 6) readonly buffer Xform3DBuf { Transform3DGPU xforms3d[]; };

layout(std430, set = 3, binding = 0) readonly buffer VisIndicesBuf { uint visIndices[]; };
layout(std430, set = 3, binding = 1) readonly buffer VisDepthsBuf  { float visDepths[]; };

layout(push_constant) uniform PC {
    FrameUniforms u;
};

layout(location = 0) out vec2 v_local_px;
layout(location = 1) out vec2 v_p_centered;
layout(location = 2) out vec2 v_norm_uv;
layout(location = 3) flat out uint v_prim_id;
layout(location = 4) flat out vec4 v_color;
layout(location = 5) flat out vec4 v_radii;
layout(location = 6) flat out vec4 v_half_extra;
layout(location = 7) flat out uint v_meta;

vec4 resolve_vert_color(PrimitiveGPU p) {
    if ((prim_flags(p) & PRIM_FLAG_INLINE_COLOR) != 0u) {
        return unpack_rgba8(prim_inline_color(p));
    }
    uint pid = prim_param_id(p);
    if (pid > 0u && pid < u.param_count) {
        return params[pid].color;
    }
    return vec4(0.0);
}

void main() {
    uint gidx = uint(gl_InstanceIndex);
    uint iid = visIndices[gidx];
    uint vid = uint(gl_VertexIndex);
    PrimitiveGPU p = prims[iid];
    uint layer_id = prim_layer_id(p);
    LayerGPU layer = layers[layer_id];

    float scale = max(u.scale, 1e-6);
    uint pkind = prim_kind(p);
    uint pflags = prim_flags(p);
    bool is_shadow = (pkind == PRIM_KIND_SHADOW);
    float expand_px = 1.0;
    if (is_shadow && (pflags & PRIM_FLAG_INSET_SHADOW) == 0u) {
        float blur_px = max(p.extra.x * scale, 0.0);
        float spread_px = p.extra.y * scale;
        expand_px = 3.0 * blur_px + max(spread_px, 0.0) + 1.0;
    }

    float hx = p.bounds.z * 0.5 * scale;
    float hy = p.bounds.w * 0.5 * scale;
    vec2 center = vec2(p.bounds.x * scale + hx, p.bounds.y * scale + hy);

    uint lflags = layer_flags(layer);
    bool has_clip = ((lflags & LAYER_FLAG_HAS_CLIP_CHAIN) != 0u) || ((lflags & LAYER_CLIP_TIER_MASK) != CLIP_NONE);

    v_color = resolve_vert_color(p) * layer.opacity;
    uint meta = (layer_id << 16u) | (has_clip ? 2u : 0u);
    if (is_shadow) {
        float blur_px = max(p.extra.x * scale, 0.0);
        float spread_px = p.extra.y * scale;
        vec2 half_size = max(vec2(hx, hy) + spread_px, 0.0);
        v_radii = clamp(p.uv_or_radii * scale + spread_px, vec4(0.0), vec4(min(half_size.x, half_size.y)));
        float inv_s = (blur_px > 0.5) ? (1.0 / (blur_px * 0.5 * 1.41421356)) : 0.0;
        v_half_extra = vec4(half_size, blur_px, inv_s);
        meta |= 1u;
    } else {
        float border_w = max(p.extra.x * scale, 0.0);
        if ((pflags & PRIM_FLAG_HAIRLINE) != 0u && p.extra.x > 0.0 && border_w < 1.0) {
            border_w = 1.0;
        }
        v_radii = clamp(p.uv_or_radii * scale, vec4(0.0), vec4(min(hx, hy)));
        v_half_extra = vec4(hx, hy, border_w, layer.opacity);
        if (border_w > 0.0) {
            meta |= 4u;
        }
    }
    v_meta = meta;

    float expand_dip = expand_px / scale;
    float x0 = p.bounds.x - expand_dip;
    float y0 = p.bounds.y - expand_dip;
    float x1 = p.bounds.x + p.bounds.z + expand_dip;
    float y1 = p.bounds.y + p.bounds.w + expand_dip;

    vec2 c = vec2(float(vid & 1u), float((vid >> 1u) & 1u));
    float lx = mix(x0, x1, c.x);
    float ly = mix(y0, y1, c.y);

    vec2 world_dip = transform_pt(layer, lx, ly);
    vec2 world_px = world_dip * scale;
    vec2 target_px = world_px - vec2(u.pass_origin_x, u.pass_origin_y);

    float ndc_x = (target_px.x / u.viewport_w) * 2.0 - 1.0;
    float ndc_y = (target_px.y / u.viewport_h) * 2.0 - 1.0;

    gl_Position = vec4(ndc_x, ndc_y, visDepths[gidx], 1.0);
    vec2 lpx = vec2(lx * scale, ly * scale);
    v_local_px = lpx;
    v_p_centered = lpx - center;
    v_norm_uv = vec2(
        (lx - p.bounds.x) / max(p.bounds.z, 1e-6),
        (ly - p.bounds.y) / max(p.bounds.w, 1e-6)
    );
    v_prim_id = iid;
}
