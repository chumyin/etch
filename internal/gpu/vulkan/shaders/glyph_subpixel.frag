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
    if (v_norm_uv.x < 0.0 || v_norm_uv.x >= 1.0 || v_norm_uv.y < 0.0 || v_norm_uv.y >= 1.0) {
        discard;
    }
    ivec2 sz = textureSize(tex0, 0);
    vec2 uv = clamp_atlas_uv(p.uv_or_radii, v_norm_uv, uint(sz.x), uint(sz.y));
    vec3 m = texture(tex0, uv).rgb;
    float ma = max(m.r, max(m.g, m.b));
    if (ma <= 0.0) {
        discard;
    }
    vec4 ink = resolve_color(p);
    o_color = vec4(ink.rgb * m, ink.a * ma) * clip_cov;
}
