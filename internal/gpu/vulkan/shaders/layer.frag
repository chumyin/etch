#version 460 core
#extension GL_EXT_samplerless_texture_functions : require

#include "layer_common.glsl"

layout(push_constant) uniform PC { GroupOpUniforms g; };

layout(set = 0, binding = 0) uniform texture2D u_srcTex;
layout(set = 0, binding = 1) uniform texture2D u_maskTex;
layout(set = 0, binding = 2) uniform texture2D u_dstTex;
layout(set = 0, binding = 3) uniform sampler u_sampLinear;

layout(location = 0) in vec2 v_atlasPx;
layout(location = 1) in vec2 v_maskPx;
layout(location = 2) in vec2 v_dstPx;
layout(location = 0) out vec4 o_color;

void main() {
    vec2 ssz = max(vec2(textureSize(u_srcTex, 0)), vec2(1.0));
    vec2 rectMin = (g.atlasRect.z > 0.0 && g.atlasRect.w > 0.0) ? g.atlasRect.xy : vec2(0.0);
    vec2 rectMax = (g.atlasRect.z > 0.0 && g.atlasRect.w > 0.0) ? (g.atlasRect.xy + g.atlasRect.zw) : ssz;
    vec2 mn = (rectMin + 0.5) / ssz;
    vec2 mx = max((rectMax - 0.5) / ssz, mn);
    vec4 grp = texture(sampler2D(u_srcTex, u_sampLinear), clamp(v_atlasPx / ssz, mn, mx));
    float mc = 1.0;
    if (g.maskMode != 0u) {
        vec2 msz = max(vec2(textureSize(u_maskTex, 0)), vec2(1.0));
        vec2 mMin = (g.maskRect.z > 0.0 && g.maskRect.w > 0.0) ? g.maskRect.xy : vec2(0.0);
        vec2 mMax = (g.maskRect.z > 0.0 && g.maskRect.w > 0.0) ? (g.maskRect.xy + g.maskRect.zw) : msz;
        vec2 mmn = (mMin + 0.5) / msz;
        vec2 mmx = max((mMax - 0.5) / msz, mmn);
        mc = eval_mask_cov(texture(sampler2D(u_maskTex, u_sampLinear), clamp(v_maskPx / msz, mmn, mmx)), g.maskMode);
    }
    vec4 src = apply_color_filter(grp * g.alpha * mc, g.colorFilter);
    if (g.blendMode == 0u) {
        o_color = src;
        return;
    }
    ivec2 dstSz = textureSize(u_dstTex, 0) - ivec2(1);
    ivec2 dp = clamp(ivec2(gl_FragCoord.xy) - ivec2(g.dstOffX, g.dstOffY), ivec2(0), dstSz);
    vec4 dst = texelFetch(u_dstTex, dp, 0);
    o_color = apply_blend_21(src, dst, g.blendMode);
}
