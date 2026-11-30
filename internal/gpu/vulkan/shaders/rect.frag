#version 450
#include "common.glsl"

layout(std430, set = 0, binding = 0) readonly buffer PrimBuf  { PrimitiveGPU prims[]; };
layout(std430, set = 0, binding = 1) readonly buffer LayerBuf { LayerGPU layers[]; };
layout(std430, set = 0, binding = 2) readonly buffer ParamBuf { ParamEntryGPU params[]; };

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

vec4 resolve_extra_color(PrimitiveGPU p) {
    uint eid = prim_extra_param_id(p);
    if (eid > 0u && eid < u.param_count) {
        return params[eid].color;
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

    float hx = p.bounds.z * 0.5 * scale;
    float hy = p.bounds.w * 0.5 * scale;
    vec2 center = vec2(p.bounds.x * scale + hx, p.bounds.y * scale + hy);
    vec4 radii = p.uv_or_radii * scale;

    float dist = sd_rounded_box(v_local_px - center, vec2(hx, hy), radii);
    float cov_out = clamp(0.5 - dist, 0.0, 1.0);
    if (cov_out <= 0.0) {
        discard;
    }

    vec4 fill = resolve_color(p);
    float border_w = p.extra.x * scale;
    if ((prim_flags(p) & PRIM_FLAG_HAIRLINE) != 0u && p.extra.x > 0.0 && border_w < 1.0) {
        border_w = 1.0;
    }

    vec4 out_col;
    if (border_w > 0.0) {
        vec4 border = resolve_extra_color(p);
        float cov_in = clamp(0.5 - (dist + border_w), 0.0, 1.0);
        float w_border = max(cov_out - cov_in, 0.0);
        out_col = fill * cov_in + border * w_border;
    } else {
        out_col = fill * cov_out;
    }
    o_color = out_col * clip_cov;
}
