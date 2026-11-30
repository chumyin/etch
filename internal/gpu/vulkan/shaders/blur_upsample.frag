#version 450
#include "common.glsl"

layout(set = 0, binding = 0) uniform sampler2D tex0;

layout(push_constant) uniform PC {
    BlurUniforms bu;
};

layout(location = 0) in vec2 v_uv;
layout(location = 0) out vec4 o_color;

// B5 Dual-Kawase upsample tent filter.
void main() {
    vec2 hp = vec2(bu.texel_x, bu.texel_y);
    vec4 sum = vec4(0.0);
    sum += texture(tex0, v_uv + vec2(-hp.x * 2.0, 0.0));
    sum += texture(tex0, v_uv + vec2(-hp.x, hp.y)) * 2.0;
    sum += texture(tex0, v_uv + vec2(0.0, hp.y * 2.0));
    sum += texture(tex0, v_uv + vec2(hp.x, hp.y)) * 2.0;
    sum += texture(tex0, v_uv + vec2(hp.x * 2.0, 0.0));
    sum += texture(tex0, v_uv + vec2(hp.x, -hp.y)) * 2.0;
    sum += texture(tex0, v_uv + vec2(0.0, -hp.y * 2.0));
    sum += texture(tex0, v_uv + vec2(-hp.x, -hp.y)) * 2.0;
    o_color = sum * (1.0 / 12.0);
}
