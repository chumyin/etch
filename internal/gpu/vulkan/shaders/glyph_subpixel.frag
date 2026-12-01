#version 450
#define HAS_CLIP_BUF 1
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

layout(location = 0, index = 0) out vec4 outColor;
layout(location = 0, index = 1) out vec4 outMask;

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
    float scale = u.scale;

    vec2 frag_px = gl_FragCoord.xy + vec2(u.pass_origin_x, u.pass_origin_y);
    float clip_cov = eval_layer_clip(layer, scale, frag_px, u.clip_count, u.flags) * layer.opacity;
    if (clip_cov <= 0.0) {
        discard;
    }
    if (v_norm_uv.x < 0.0 || v_norm_uv.x >= 1.0 || v_norm_uv.y < 0.0 || v_norm_uv.y >= 1.0) {
        discard;
    }
    vec2 sz = vec2(textureSize(tex0, 0));
    vec2 uv = clamp_atlas_uv(p.uv_or_radii, v_norm_uv, sz);
    vec3 mask = texture(tex0, uv).rgb;
    float maxMask = max(mask.r, max(mask.g, mask.b));
    if (maxMask <= 0.0) {
        discard;
    }
    vec4 ink = resolve_color(p);
    outColor = vec4(ink.rgb * mask.rgb, ink.a * maxMask) * clip_cov;
    outMask  = vec4(ink.a * mask.rgb, ink.a * maxMask) * clip_cov;
}
