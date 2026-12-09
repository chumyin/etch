#version 460 core
#include "common.glsl"

layout(push_constant) uniform PC { FrameUniforms u; };

layout(std430, set = 0, binding = 0)  readonly buffer ItemsBuf  { Item items[]; };
layout(std430, set = 0, binding = 2)  readonly buffer XfBuf     { TransformGPU xforms[]; };
layout(std430, set = 0, binding = 4)  readonly buffer ParamBuf  { ParamEntry params[]; };
layout(std430, set = 0, binding = 22) readonly buffer VisOpqBuf { uint visOpqIds[]; };

layout(location = 0) flat out vec4 v_color;

void main() {
    uint itemIdx = visOpqIds[gl_InstanceIndex];
    Item it = items[itemIdx];
    TransformGPU xf = xforms[it.xfFlags & 0xFFFFu];
    uint flags = it.xfFlags >> 16u, paramID = (it.kind >> 8u) & 0xFFFFu;
    vec4 r4 = unpack_radii4(it.extra0, flags);
    float inset = ceil(max(max(r4.x, r4.y), max(r4.z, r4.w))) + 1.5 * xf.invScaleMax / max(u.scale, 1e-4);
    vec4 bb = vec4(it.geom.x + inset, it.geom.y + inset, max(0.0, it.geom.z - 2.0 * inset), max(0.0, it.geom.w - 2.0 * inset));
    if (bb.z <= 0.0 || bb.w <= 0.0) {
        gl_Position = vec4(-2.0, -2.0, 1.0, 1.0);
        v_color = vec4(0.0);
        return;
    }
    vec2 c = vec2(float(gl_VertexIndex & 1u), float(gl_VertexIndex >> 1u));
    vec3 w = xform_fwd(xf, bb.xy + c * bb.zw);
    float zA = (1.0 - (float(itemIdx) + 1.25) / float(u.itemCount + 2u)) * w.z;
    v_color = ((flags & FLAG_PARAM_COLOR) != 0u && paramID != 0u) ? params[paramID].color : it.color0;
    gl_Position = vec4(dip_to_ndc_xy(w.xy, w.z, u), zA, w.z);
}
