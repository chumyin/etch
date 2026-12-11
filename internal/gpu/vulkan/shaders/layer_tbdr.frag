#version 460 core
#extension GL_EXT_samplerless_texture_functions : require

#include "layer_common.glsl"

layout(push_constant) uniform PC { GroupOpUniforms g; };

layout(input_attachment_index = 0, set = 0, binding = 0) uniform subpassInput u_in0;
layout(input_attachment_index = 1, set = 0, binding = 1) uniform subpassInput u_in1;
#if TBDR_ATTS >= 3
layout(input_attachment_index = 2, set = 0, binding = 2) uniform subpassInput u_in2;
#endif
#if TBDR_ATTS >= 5
layout(input_attachment_index = 3, set = 0, binding = 3) uniform subpassInput u_in3;
layout(input_attachment_index = 4, set = 0, binding = 4) uniform subpassInput u_in4;
#endif

layout(set = 0, binding = 5) uniform texture2D u_srcTex;
layout(set = 0, binding = 6) uniform texture2D u_maskTex;
layout(set = 0, binding = 7) uniform sampler   u_sampLinear;

layout(location = 0) in vec2 v_atlasPx;
layout(location = 1) in vec2 v_maskPx;
layout(location = 2) in vec2 v_dstPx;
layout(location = 0) out vec4 o_color;

vec4 read_tbdr_slot(uint idx) {
    if (idx == 0u) return subpassLoad(u_in0);
    if (idx == 1u) return subpassLoad(u_in1);
#if TBDR_ATTS >= 3
    if (idx == 2u) return subpassLoad(u_in2);
#endif
#if TBDR_ATTS >= 5
    if (idx == 3u) return subpassLoad(u_in3);
    if (idx == 4u) return subpassLoad(u_in4);
#endif
    return vec4(0.0);
}

void main() {
    uint dstSlot  = g.dstOffX;
    uint srcSlot  = g.dstOffY;
    uint maskSlot = g.padU & 0xFFu;
    bool isScratch = (g.padU >> 8u) != 0u;

    vec4 dst = read_tbdr_slot(dstSlot);
    vec4 grp;
    float mc = 1.0;
    if (isScratch) {
        grp = sample_rect_clamped(u_srcTex, u_sampLinear, g.atlasRect, v_atlasPx);
        if (g.maskMode != 0u) {
            mc = eval_mask_cov(sample_rect_clamped(u_maskTex, u_sampLinear, g.maskRect, v_maskPx), g.maskMode);
        }
    } else {
        grp = read_tbdr_slot(srcSlot);
        if (g.maskMode != 0u) {
            mc = eval_mask_cov(read_tbdr_slot(maskSlot), g.maskMode);
        }
    }
    vec4 src = apply_color_filter(grp * g.alpha * mc, g.colorFilter);
    o_color = apply_blend_21(src, dst, g.blendMode);
}
