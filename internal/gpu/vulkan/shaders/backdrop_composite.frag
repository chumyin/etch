#version 450
#define HAS_CLIP_BUF 1
#include "common.glsl"

layout(std430, set = 0, binding = 1) readonly buffer LayerBuf { LayerGPU layers[]; };
layout(set = 1, binding = 0) uniform sampler2D tex0;

layout(push_constant) uniform PC {
    BlurUniforms bu;
};

layout(location = 0) in vec2 v_uv;
layout(location = 0) out vec4 o_color;

void main() {
    vec2 px = gl_FragCoord.xy;
    LayerGPU layer = layers[bu.layer_id];
    float clip_cov = eval_layer_clip(layer, bu.scale, px, bu.clip_count);
    if (clip_cov <= 0.0) {
        discard;
    }
    vec2 half_size = bu.bounds_px.zw * 0.5;
    vec2 center = bu.bounds_px.xy + half_size;
    float cov = clamp(0.5 - sd_rounded_box(px - center, half_size, bu.radii_px), 0.0, 1.0) * bu.opacity * clip_cov;
    if (cov <= 0.0) {
        discard;
    }
    vec4 blurred = texture(tex0, v_uv);
    if (bu.has_tint != 0u && bu.tint.a > 0.0) {
        blurred = bu.tint + blurred * (1.0 - bu.tint.a);
    }
    o_color = apply_ign_dither(blurred * cov, px);
}
