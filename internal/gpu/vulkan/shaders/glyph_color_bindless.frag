#version 450
#extension GL_EXT_nonuniform_qualifier : require
#define HAS_CLIP_BUF 1
#include "common.glsl"

layout(std430, set = 0, binding = 0) readonly buffer PrimBuf  { PrimitiveGPU prims[]; };
layout(std430, set = 0, binding = 1) readonly buffer LayerBuf { LayerGPU layers[]; };
layout(std430, set = 0, binding = 2) readonly buffer ParamBuf { ParamEntryGPU params[]; };
layout(set = 1, binding = 0) uniform sampler2D bindlessTex[64];

layout(constant_id = 1) const uint SPEC_HAS_CLIP = 1u;

layout(push_constant) uniform PC {
    FrameUniforms u;
};

layout(location = 0) in vec2 v_local_px;
layout(location = 1) in vec2 v_world_px;
layout(location = 2) in vec2 v_norm_uv;
layout(location = 3) flat in uint v_prim_id;
layout(location = 4) flat in vec4 v_color;
layout(location = 5) flat in vec4 v_uv_rect;
layout(location = 6) flat in uint v_meta;
layout(location = 7) flat in vec4 v_tint;

layout(location = 0) out vec4 o_color;

void main() {
    vec2 atlas_s = v_uv_rect.xy + v_norm_uv * v_uv_rect.zw;
    vec2 foot = fwidth(atlas_s);
    if (v_norm_uv.x < 0.0 || v_norm_uv.x >= 1.0 || v_norm_uv.y < 0.0 || v_norm_uv.y >= 1.0) {
        discard;
    }
    float clip_cov = 1.0;
    if (SPEC_HAS_CLIP != 0u && (v_meta & 2u) != 0u) {
        LayerGPU layer = layers[v_meta >> 16u];
        vec2 frag_px = gl_FragCoord.xy + vec2(u.pass_origin_x, u.pass_origin_y);
        clip_cov = eval_layer_clip(layer, u.scale, frag_px, u.clip_count, u.flags);
        if (clip_cov <= 0.0) {
            discard;
        }
    }
    uint slot = (v_meta >> 8u) & 63u;
    vec2 inv_sz = 1.0 / vec2(textureSize(bindlessTex[nonuniformEXT(slot)], 0));
    vec2 min_uv = v_uv_rect.xy + 0.5;
    vec2 max_uv = v_uv_rect.xy + max(v_uv_rect.zw - 0.5, vec2(0.5));
    vec4 c;
    if (max(foot.x, foot.y) <= 1.5) {
        c = texture(bindlessTex[nonuniformEXT(slot)], clamp(atlas_s, min_uv, max_uv) * inv_sz);
    } else {
        vec2 half_off = min(foot * 0.25, v_uv_rect.zw * 0.5);
        vec4 c0 = texture(bindlessTex[nonuniformEXT(slot)], clamp(atlas_s + vec2(-half_off.x, -half_off.y), min_uv, max_uv) * inv_sz);
        vec4 c1 = texture(bindlessTex[nonuniformEXT(slot)], clamp(atlas_s + vec2( half_off.x, -half_off.y), min_uv, max_uv) * inv_sz);
        vec4 c2 = texture(bindlessTex[nonuniformEXT(slot)], clamp(atlas_s + vec2(-half_off.x,  half_off.y), min_uv, max_uv) * inv_sz);
        vec4 c3 = texture(bindlessTex[nonuniformEXT(slot)], clamp(atlas_s + vec2( half_off.x,  half_off.y), min_uv, max_uv) * inv_sz);
        c = (c0 + c1 + c2 + c3) * 0.25;
    }
    if (c.a <= 0.0) {
        discard;
    }
    o_color = c * v_tint * clip_cov;
}
