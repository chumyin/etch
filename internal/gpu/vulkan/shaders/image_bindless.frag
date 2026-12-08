#version 450
#extension GL_EXT_nonuniform_qualifier : require
#include "common.glsl"


layout(location = 0) in vec2 v_local_px;
layout(location = 1) in vec2 v_world_px;
layout(location = 2) in vec2 v_norm_uv;
layout(location = 3) flat in uint v_prim_id;

layout(location = 0) out vec4 o_color;


    float edge_cov = 1.0;
    if (has_radii) {
        edge_cov = clamp(0.5 - img_d / edge_aa, 0.0, 1.0);
    } else if (v_norm_uv.x < 0.0 || v_norm_uv.x >= 1.0 || v_norm_uv.y < 0.0 || v_norm_uv.y >= 1.0) {
        edge_cov = 0.0;
    }
    if (edge_cov <= 0.0) {
        discard;
    }

    uint slot = min(prim_aux_id(p), 63u);
    vec2 sz = vec2(textureSize(bindlessTex[nonuniformEXT(slot)], 0));
    float tw = sz.x;
    float th = sz.y;
    vec2 uv = clamp_atlas_uv(uv_rect, v_norm_uv, sz);
    vec4 sample_col = texture(bindlessTex[nonuniformEXT(slot)], uv);

}
