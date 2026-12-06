#version 450
#define HAS_CLIP_BUF 1
#include "common.glsl"

layout(std430, set = 0, binding = 1) readonly buffer LayerBuf   { LayerGPU layers[]; };
layout(std430, set = 0, binding = 6) readonly buffer Xform3DBuf { Transform3DGPU xforms3d[]; };
layout(set = 1, binding = 0) uniform sampler2D tex0;

layout(constant_id = 1) const uint SPEC_HAS_CLIP = 1u;

layout(push_constant) uniform PC {
    BlurUniforms bu;
};

layout(location = 0) in vec2 v_uv;
layout(location = 0, index = 0) out vec4 outColor;
layout(location = 0, index = 1) out vec4 outMask;

void main() {
    vec2 px = gl_FragCoord.xy + vec2(bu.texel_x, bu.texel_y);
    LayerGPU layer = layers[bu.layer_id];
    uint lflags = layer_flags(layer);
    bool is_3d = (lflags & LAYER_FLAG_TRANSFORM_3D) != 0u;
    vec2 local_px = px;
    bool ok_3d = true;
    float s = max(bu.scale, 1e-6);
    if (is_3d) {
        uint xidx = uint(layer.t0);
        Transform3DGPU xf = xforms3d[xidx];
        vec2 wdip = px / s;
        float hx = xf.inv_h0.x * wdip.x + xf.inv_h0.y * wdip.y + xf.inv_h0.z;
        float hy = xf.inv_h1.x * wdip.x + xf.inv_h1.y * wdip.y + xf.inv_h1.z;
        float hw = xf.inv_h2.x * wdip.x + xf.inv_h2.y * wdip.y + xf.inv_h2.z;
        if (xf.meta.y == 0.0 || hw <= 1e-9 || ((lflags & LAYER_FLAG_BACKFACE_CULL) != 0u && xf.meta.x <= 0.0)) {
            ok_3d = false;
        } else {
            local_px = vec2(hx / hw, hy / hw) * s;
        }
    } else if (layer.t1 != 0.0 || layer.t2 != 0.0 || layer.t0 != 1.0 || layer.t3 != 1.0 || layer.t4 != 0.0 || layer.t5 != 0.0) {
        float det = layer.t0 * layer.t3 - layer.t1 * layer.t2;
        if (abs(det) > 1e-12) {
            vec2 world_dip = px / s;
            float dx = world_dip.x - layer.t4;
            float dy = world_dip.y - layer.t5;
            float inv_det = 1.0 / det;
            local_px = vec2(
                ( layer.t3 * dx - layer.t2 * dy) * inv_det,
                (-layer.t1 * dx + layer.t0 * dy) * inv_det
            ) * s;
        }
    }
    vec2 half_size = bu.bounds_px.zw * 0.5;
    vec2 center = bu.bounds_px.xy + half_size;
    uint blur_corner = corner_style_from_blur(bu.flags);
    vec2 blur_p = local_px - center;
    float d_blur = sd_box(blur_p, half_size, bu.radii_px, blur_corner);
    float blur_aa = 1.0;
    if (is_3d) {
        vec2 dpdx = dFdx(local_px);
        vec2 dpdy = dFdy(local_px);
        blur_aa = sd_box_aa(blur_p, half_size, bu.radii_px, blur_corner, d_blur, dpdx, dpdy);
    }

    float clip_cov = 1.0;
    if (SPEC_HAS_CLIP != 0u) {
        uint has_clip_mask = (bu.flags >> 2u) & 1u;
        clip_cov = eval_layer_clip(layer, bu.scale, px, bu.clip_count, has_clip_mask);
    }
    if (!ok_3d || clip_cov <= 0.0) {
        discard;
    }
    float cov = clamp(0.5 - d_blur / blur_aa, 0.0, 1.0) * bu.opacity * clip_cov;
    if (cov <= 0.0) {
        discard;
    }
    vec4 blurred;
    if ((bu.flags & 2u) != 0u) {
        float pw = eval_progressive_weight(local_px, bu.bounds_px, bu.aux0, bu.aux1, bu.aux2);
        float max_level = float((bu.flags >> 8u) & 0xFu);
        float lod = eval_progressive_lod(bu.radius_px * pw, max_level);
        vec2 pyr_uv = gl_FragCoord.xy * bu.sharp_uv_xform.zw + bu.sharp_uv_xform.xy;
        blurred = textureLod(tex0, pyr_uv, lod);
    } else if ((bu.flags & 16u) != 0u) {
        vec2 sharp_uv = gl_FragCoord.xy * bu.sharp_uv_xform.zw + bu.sharp_uv_xform.xy;
        blurred = texture(tex0, sharp_uv);
    } else {
        blurred = texture(tex0, v_uv);
    }
    blurred = apply_color_filter(blurred, bu.color_filter);
    if (bu.has_tint != 0u && bu.tint.a > 0.0) {
        blurred = bu.tint + blurred * (1.0 - bu.tint.a);
    }
    vec4 col = apply_ign_dither(blurred, px);
    outColor = col * cov;
    outMask = vec4(cov);
}
