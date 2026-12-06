#version 450
#include "common.glsl"

layout(set = 0, binding = 0) uniform sampler2D srcTex;
layout(set = 1, binding = 0) uniform sampler2D maskTex;
layout(set = 2, binding = 0) uniform sampler2D dstTex;

layout(push_constant) uniform PC {
    BlurUniforms bu;
};

layout(location = 0) in vec2 v_uv;
layout(location = 0) out vec4 o_color;

void main() {
    vec2 frag_px = gl_FragCoord.xy;
    vec2 src_uv = clamp((frag_px - bu.bounds_px.xy) / max(bu.bounds_px.zw, vec2(1.0)), 0.0, 1.0);
    vec4 src = apply_color_filter(texture(srcTex, src_uv), bu.color_filter) * bu.opacity;
    if (bu.layer_id != 0u) {
        vec4 ms = vec4(0.0);
        if ((bu.flags & 1u) != 0u && bu.radii_px.z > 0.0 && bu.radii_px.w > 0.0) {
            vec2 muv = (frag_px - bu.radii_px.xy) / bu.radii_px.zw;
            if (muv.x >= 0.0 && muv.x <= 1.0 && muv.y >= 0.0 && muv.y <= 1.0) {
                ms = texture(maskTex, muv);
            }
        }
        src *= eval_mask_cov(ms, bu.layer_id);
    }
    vec4 dst = texture(dstTex, src_uv);
    o_color = eval_blend_mode(bu.has_tint, src, dst);
}
