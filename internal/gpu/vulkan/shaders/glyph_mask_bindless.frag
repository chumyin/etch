#version 450
#extension GL_EXT_nonuniform_qualifier : require
#include "common.glsl"


layout(location = 0) in vec2 v_local_px;
layout(location = 1) in vec2 v_world_px;
layout(location = 2) in vec2 v_norm_uv;
layout(location = 3) flat in uint v_prim_id;
layout(location = 4) flat in vec4 v_color;
layout(location = 5) flat in vec4 v_uv_rect;
layout(location = 6) flat in uint v_meta;

layout(location = 0) out vec4 o_color;

void main() {
    vec2 atlas_s = v_uv_rect.xy + v_norm_uv * v_uv_rect.zw;
    vec2 foot = fwidth(atlas_s);
    if (v_norm_uv.x < 0.0 || v_norm_uv.x >= 1.0 || v_norm_uv.y < 0.0 || v_norm_uv.y >= 1.0) {
        discard;
    }
    uint slot = (v_meta >> 8u) & 63u;
    vec2 inv_sz = 1.0 / vec2(textureSize(bindlessTex[nonuniformEXT(slot)], 0));
    vec2 min_uv = v_uv_rect.xy + 0.5;
    vec2 max_uv = v_uv_rect.xy + max(v_uv_rect.zw - 0.5, vec2(0.5));
    float cov;
    if (max(foot.x, foot.y) <= 1.5) {
        cov = texture(bindlessTex[nonuniformEXT(slot)], clamp(atlas_s, min_uv, max_uv) * inv_sz).r;
    } else {
        vec2 half_off = min(foot * 0.25, v_uv_rect.zw * 0.5);
        float c0 = texture(bindlessTex[nonuniformEXT(slot)], clamp(atlas_s + vec2(-half_off.x, -half_off.y), min_uv, max_uv) * inv_sz).r;
        float c1 = texture(bindlessTex[nonuniformEXT(slot)], clamp(atlas_s + vec2( half_off.x, -half_off.y), min_uv, max_uv) * inv_sz).r;
        float c2 = texture(bindlessTex[nonuniformEXT(slot)], clamp(atlas_s + vec2(-half_off.x,  half_off.y), min_uv, max_uv) * inv_sz).r;
        float c3 = texture(bindlessTex[nonuniformEXT(slot)], clamp(atlas_s + vec2( half_off.x,  half_off.y), min_uv, max_uv) * inv_sz).r;
        cov = (c0 + c1 + c2 + c3) * 0.25;
    }
    if (cov <= 0.0) {
        discard;
    }
    o_color = v_color * (cov * clip_cov);
}
