#version 450
#include "common.glsl"

layout(set = 0, binding = 0) uniform sampler2D tex0;

layout(push_constant) uniform PC {
    BlurUniforms bu;
};

layout(location = 0) in vec2 v_uv;
layout(location = 0) out vec4 o_color;

// B5 Dual-Kawase downsample blur tap pattern.
void main() {
    vec2 hp = vec2(bu.texel_x, bu.texel_y);
    vec4 sum = texture(tex0, v_uv) * 4.0;
    sum += texture(tex0, v_uv - hp);
    sum += texture(tex0, v_uv + hp);
    sum += texture(tex0, v_uv + vec2(hp.x, -hp.y));
    sum += texture(tex0, v_uv + vec2(-hp.x, hp.y));
    o_color = sum * 0.125;
}
