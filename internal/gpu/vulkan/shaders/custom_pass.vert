#version 450

layout(push_constant) uniform PC {
    vec4 rect_px;
    vec4 vp_px;
    vec4 radii_px;
    vec4 color;
    vec4 u0;
    vec4 u1;
    vec4 u2;
    vec4 uv_rect;
};

layout(location = 0) out vec2 v_uv;
layout(location = 1) out vec2 v_local_px;
layout(location = 2) flat out vec2 v_size_px;
layout(location = 3) flat out vec4 v_color;
layout(location = 4) flat out vec4 v_u0;
layout(location = 5) flat out vec4 v_u1;
layout(location = 6) flat out vec4 v_u2;

void main() {
    uint vid = uint(gl_VertexIndex);
    vec2 c = vec2(float(vid & 1u), float((vid >> 1u) & 1u));
    vec2 target_px = rect_px.xy + c * rect_px.zw;
    float ndc_x = (target_px.x / max(vp_px.x, 1.0)) * 2.0 - 1.0;
    float ndc_y = (target_px.y / max(vp_px.y, 1.0)) * 2.0 - 1.0;

    gl_Position = vec4(ndc_x, ndc_y, 0.0, 1.0);
    v_uv = c;
    v_local_px = c * rect_px.zw;
    v_size_px = rect_px.zw;
    v_color = color;
    v_u0 = u0;
    v_u1 = u1;
    v_u2 = u2;
}
