#version 450
#include "common.glsl"

layout(std430, set = 0, binding = 0) readonly buffer PrimBuf  { PrimitiveGPU prims[]; };
layout(std430, set = 0, binding = 1) readonly buffer LayerBuf { LayerGPU layers[]; };
layout(std430, set = 0, binding = 2) readonly buffer ParamBuf { ParamEntryGPU params[]; };
layout(set = 1, binding = 0) uniform sampler2D tex0;

layout(push_constant) uniform PC {
    FrameUniforms u;
};

layout(location = 0) in vec2 v_local_px;
layout(location = 1) in vec2 v_world_px;
layout(location = 2) in vec2 v_norm_uv;
layout(location = 3) flat in uint v_prim_id;

layout(location = 0) out vec4 o_color;

vec4 resolve_color(PrimitiveGPU p) {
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
    PrimitiveGPU p = prims[v_prim_id];
    LayerGPU layer = layers[prim_layer_id(p)];
    float scale = (u.scale > 0.0) ? u.scale : 1.0;

    float clip_cov = eval_layer_clip(layer, scale, v_world_px) * layer.opacity;
    if (clip_cov <= 0.0) {
        discard;
    }

    float iw = p.bounds.z * scale;
    float ih = p.bounds.w * scale;
    float hx = iw * 0.5;
    float hy = ih * 0.5;
    vec2 center = vec2(p.bounds.x * scale + hx, p.bounds.y * scale + hy);
    float rad = max(p.extra.x * scale, 0.0);

    float edge_cov = 1.0;
    if (rad > 0.0) {
        edge_cov = clamp(0.5 - sd_rounded_box(v_local_px - center, vec2(hx, hy), vec4(rad)), 0.0, 1.0);
    } else if (v_norm_uv.x < 0.0 || v_norm_uv.x >= 1.0 || v_norm_uv.y < 0.0 || v_norm_uv.y >= 1.0) {
        edge_cov = 0.0;
    }
    if (edge_cov <= 0.0) {
        discard;
    }

    ivec2 sz = textureSize(tex0, 0);
    float tw = float(sz.x);
    float th = float(sz.y);
    vec4 uv_rect = p.uv_or_radii;
    if (uv_rect.z <= 0.0 || uv_rect.w <= 0.0) {
        uv_rect = vec4(0.0, 0.0, tw, th);
    } else if (uv_rect.x >= 0.0 && uv_rect.y >= 0.0 &&
               uv_rect.x + uv_rect.z <= 1.0001 && uv_rect.y + uv_rect.w <= 1.0001 &&
               (tw > 1.0 || th > 1.0)) {
        uv_rect = vec4(uv_rect.x * tw, uv_rect.y * th, uv_rect.z * tw, uv_rect.w * th);
    }
    vec2 uv = clamp_atlas_uv(uv_rect, v_norm_uv, uint(sz.x), uint(sz.y));
    vec4 sample_col = texture(tex0, uv);

    vec4 tint = vec4(1.0);
    if (prim_param_id(p) != 0u || (prim_flags(p) & PRIM_FLAG_INLINE_COLOR) != 0u) {
        tint = resolve_color(p);
    }
    o_color = sample_col * tint * (edge_cov * clip_cov);
}
