#version 450
#define HAS_CLIP_BUF 1
#include "common.glsl"

layout(std430, set = 0, binding = 1) readonly buffer LayerBuf { LayerGPU layers[]; };
layout(set = 1, binding = 0) uniform sampler2D tex0;
layout(set = 3, binding = 0) uniform sampler2D sharpTex;

layout(push_constant) uniform PC {
    BlurUniforms bu;
};

layout(location = 0) in vec2 v_uv;
layout(location = 0, index = 0) out vec4 outColor;
layout(location = 0, index = 1) out vec4 outMask;

void main() {
    vec2 px = gl_FragCoord.xy + vec2(bu.texel_x, bu.texel_y);
    LayerGPU layer = layers[bu.layer_id];
    uint has_clip_mask = (bu.flags >> 2u) & 1u;
    float clip_cov = eval_layer_clip(layer, bu.scale, px, bu.clip_count, has_clip_mask);
    if (clip_cov <= 0.0) {
        discard;
    }
    vec2 local_px = px;
    float det = layer.t0 * layer.t3 - layer.t1 * layer.t2;
    if (abs(det) > 1e-12) {
        float s = max(bu.scale, 1e-6);
        vec2 world_dip = px / s;
        float dx = world_dip.x - layer.t4;
        float dy = world_dip.y - layer.t5;
        float inv_det = 1.0 / det;
        local_px = vec2(
            ( layer.t3 * dx - layer.t2 * dy) * inv_det,
            (-layer.t1 * dx + layer.t0 * dy) * inv_det
        ) * s;
    }
    vec2 half_size = bu.bounds_px.zw * 0.5;
    vec2 center = bu.bounds_px.xy + half_size;
    float cov = clamp(0.5 - sd_box(local_px - center, half_size, bu.radii_px, (bu.flags & 1u) != 0u), 0.0, 1.0) * bu.opacity * clip_cov;
    if (cov <= 0.0) {
        discard;
    }
    vec4 blurred = texture(tex0, v_uv);
    if ((bu.flags & 2u) != 0u) {
        float pw = eval_progressive_weight(local_px, bu.bounds_px, bu.aux0, bu.aux1, bu.aux2);
        if (pw < 1.0) {
            vec4 sharp = texture(sharpTex, v_uv);
            blurred = mix(sharp, blurred, pw);
        }
    }
    if (bu.has_tint != 0u && bu.tint.a > 0.0) {
        blurred = bu.tint + blurred * (1.0 - bu.tint.a);
    }
    vec4 col = apply_ign_dither(blurred, px);
    outColor = col * cov;
    outMask = vec4(cov);
}
