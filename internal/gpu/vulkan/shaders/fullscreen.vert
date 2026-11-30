#version 450

layout(location = 0) out vec2 v_uv;

void main() {
    const vec2 pos[3] = vec2[3](
        vec2(-1.0, -1.0),
        vec2( 3.0, -1.0),
        vec2(-1.0,  3.0)
    );
    vec2 p = pos[uint(gl_VertexIndex) % 3u];
    gl_Position = vec4(p, 0.0, 1.0);
    v_uv = (p + 1.0) * 0.5;
}
