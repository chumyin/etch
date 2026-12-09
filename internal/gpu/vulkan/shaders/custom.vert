#version 460 core
#include "common.glsl"

layout(push_constant) uniform PC { FrameUniforms u; };

layout(std430, set = 0, binding = 0)  readonly buffer ItemsBuf  { Item items[]; };
layout(std430, set = 0, binding = 2)  readonly buffer XfBuf     { TransformGPU xforms[]; };
layout(std430, set = 0, binding = 4)  readonly buffer ParamBuf  { ParamEntry params[]; };
layout(std430, set = 0, binding = 21) readonly buffer VisAllBuf { uint visAllIds[]; };

layout(location = 0) out vec2 v_uv;
layout(location = 1) out vec2 v_local_px;
layout(location = 2) flat out vec2 v_size_px;
layout(location = 3) flat out vec4 v_color;
layout(location = 4) flat out vec4 v_u0;
layout(location = 5) flat out vec4 v_u1;
layout(location = 6) flat out vec4 v_u2;
layout(location = 7) flat out vec4 v_radii_px;
layout(location = 8) flat out uint v_pflags;

void main() {
    uint itemIdx = visAllIds[gl_InstanceIndex] & 0xFFFFFu;
    Item it = items[itemIdx];
    TransformGPU xf = xforms[it.xfFlags & 0xFFFFu];
    uint flags = it.xfFlags >> 16u, paramID = (it.kind >> 8u) & 0xFFFFu;
    float pad = 1.5 * xf.invScaleMax / max(u.scale, 1e-4);
    vec4 bb = vec4(it.geom.x - pad, it.geom.y - pad, it.geom.z + 2.0 * pad, it.geom.w + 2.0 * pad);
    vec2 c = vec2(float(gl_VertexIndex & 1u), float(gl_VertexIndex >> 1u)), localDIP = bb.xy + c * bb.zw;
    vec3 w = xform_fwd(xf, localDIP);
    float zB = (1.0 - (float(itemIdx) + 1.0) / float(u.itemCount + 2u)) * w.z;
    vec2 localOffPx = (localDIP - it.geom.xy) * u.scale, sizePx = max(it.geom.zw * u.scale, vec2(1e-4));
    ParamEntry pe = (paramID != 0u) ? params[paramID] : ParamEntry(vec4(0.0), vec4(0.0));
    v_uv = localOffPx / sizePx;
    v_local_px = localOffPx;
    v_size_px = sizePx;
    v_color = it.color0;
    v_u0 = it.param;
    v_u1 = pe.color;
    v_u2 = pe.scalars;
    v_radii_px = unpack_radii4(it.extra0, flags) * u.scale;
    v_pflags = flags;
    gl_Position = vec4(dip_to_ndc_xy(w.xy, w.z, u), zB, w.z);
}
