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
    vec2 sz = vec2(textureSize(bindlessTex[nonuniformEXT(slot)], 0));
    vec2 uv = clamp_atlas_uv(v_uv_rect, v_norm_uv, sz);
    vec4 c = texture(bindlessTex[nonuniformEXT(slot)], uv);
    if (c.a <= 0.0) {
        discard;
    }
    o_color = c * v_tint * clip_cov;
}
