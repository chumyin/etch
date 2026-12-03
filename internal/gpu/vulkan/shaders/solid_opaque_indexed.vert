#version 450
#include "common.glsl"

layout(std430, set = 0, binding = 0) readonly buffer PrimBuf  { PrimitiveGPU prims[]; };
layout(std430, set = 0, binding = 1) readonly buffer LayerBuf { LayerGPU layers[]; };
layout(std430, set = 0, binding = 2) readonly buffer ParamBuf { ParamEntryGPU params[]; };

layout(std430, set = 3, binding = 0) readonly buffer VisIndicesBuf { uint visIndices[]; };
layout(std430, set = 3, binding = 1) readonly buffer VisDepthsBuf  { float visDepths[]; };

layout(push_constant) uniform PC {
    FrameUniforms u;
};

layout(location = 0) flat out vec4 v_color;

vec4 resolve_solid_color(PrimitiveGPU p) {
    if ((prim_flags(p) & PRIM_FLAG_INLINE_COLOR) != 0u) {
        return unpack_rgba8(prim_inline_color(p));
    }
    uint pid = prim_param_id(p);
    if (pid > 0u && pid < u.param_count) {
        return params[pid].color;
    }
    return vec4(0.0);
}

void main() {
    uint gidx = uint(gl_InstanceIndex);
    uint pid = visIndices[gidx];
    uint vid = uint(gl_VertexIndex);
    PrimitiveGPU p = prims[pid];
    uint layer_id = prim_layer_id(p);
    LayerGPU layer = layers[layer_id];

    float scale = max(u.scale, 1e-6);
    vec2 c = vec2(float(vid & 1u), float((vid >> 1u) & 1u));
    float lx = mix(p.bounds.x, p.bounds.x + p.bounds.z, c.x);
    float ly = mix(p.bounds.y, p.bounds.y + p.bounds.w, c.y);

    vec2 world_px = transform_pt(layer, lx, ly) * scale;
    vec2 target_px = world_px - vec2(u.pass_origin_x, u.pass_origin_y);
    float ndc_x = (target_px.x / u.viewport_w) * 2.0 - 1.0;
    float ndc_y = (target_px.y / u.viewport_h) * 2.0 - 1.0;

    gl_Position = vec4(ndc_x, ndc_y, visDepths[gidx], 1.0);
    v_color = resolve_solid_color(p);
}
