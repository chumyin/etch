#version 450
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

    vec2 sz = vec2(textureSize(texY, 0));
    vec2 uvSz = vec2(textureSize(texUV, 0));
    float tw = sz.x;
    float th = sz.y;
    vec2 uvY = clamp_atlas_uv(uv_rect, v_norm_uv, sz);
    vec2 scaleUV = uvSz / max(sz, vec2(1.0));
    vec2 uvUV = clamp_atlas_uv(uv_rect * vec4(scaleUV, scaleUV), v_norm_uv, uvSz);

    float y_val = texture(texY, uvY).r;
    vec2 uv_samp = texture(texUV, uvUV).rg;

    uint cfg = u.image_is_a8;
    uint cs = cfg & 3u;
    bool full = (cfg & 4u) != 0u;
    float y, cb, cr;
    if (full) {
        y = y_val;
        cb = uv_samp.x - 0.5;
        cr = uv_samp.y - 0.5;
    } else {
        y = clamp((y_val - 16.0 / 255.0) * (255.0 / 219.0), 0.0, 1.0);
        cb = (uv_samp.x - 128.0 / 255.0) * (255.0 / 224.0);
        cr = (uv_samp.y - 128.0 / 255.0) * (255.0 / 224.0);
    }
    float r, g, b;
    if (cs == 1u) { // BT.601
        r = y + 1.402 * cr;
        g = y - 0.34413629 * cb - 0.71413629 * cr;
        b = y + 1.772 * cb;
    } else if (cs == 2u) { // BT.2020
        r = y + 1.4746 * cr;
        g = y - 0.16455313 * cb - 0.57135313 * cr;
        b = y + 1.8814 * cb;
    } else { // BT.709
        r = y + 1.5748 * cr;
        g = y - 0.18732427 * cb - 0.46812427 * cr;
        b = y + 1.8556 * cb;
    }
    vec4 sample_col = vec4(clamp(vec3(r, g, b), 0.0, 1.0), 1.0);

}
