#version 460 core
#include "common.glsl"

layout(push_constant) uniform PC { FrameUniforms u; };

layout(std430, set = 0, binding = 0)  readonly buffer ItemsBuf  { Item items[]; };
layout(std430, set = 0, binding = 2)  readonly buffer XfBuf     { TransformGPU xforms[]; };
layout(std430, set = 0, binding = 3)  readonly buffer ClipBuf   { ClipNode clips[]; };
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
layout(location = 9) flat out int v_clip_idx;
layout(location = 10) out vec2 v_screen_dip;
layout(location = 11) flat out float v_scale;

void main() {
    uint itemIdx = visAllIds[gl_InstanceIndex] & 0xFFFFFu;
    Item it = items[itemIdx];
    TransformGPU xf = xforms[it.xfFlags & 0xFFFFu];
    uint flags = it.xfFlags >> 16u, paramID = (it.kind >> 8u) & 0xFFFFu;
    float pad = 1.5 * xf.invScaleMax / max(u.scale, 1e-4);
    vec4 bb = vec4(it.geom.x - pad, it.geom.y - pad, it.geom.z + 2.0 * pad, it.geom.w + 2.0 * pad);
    vec2 c = vec2(float(gl_VertexIndex & 1u), float(gl_VertexIndex >> 1u));
    vec3 w;
    bool axisClipped = false;
    if ((u.sceneFlags & SCENE_FLAG_HAS_AXIS_CLIP) != 0u && it.clipIdx >= 0 && xf.isAxisAligned != 0u && xf.isPersp == 0u &&
        clips[it.clipIdx].parentIdx < 0 && (clips[it.clipIdx].flags & CLIP_FLAG_AXIS_RECT) != 0u) {
        axisClipped = true;
        vec3 p0 = xform_fwd(xf, bb.xy), p1 = xform_fwd(xf, bb.xy + bb.zw);
        vec4 cr = clips[it.clipIdx].rect;
        vec2 w0 = max(min(p0.xy, p1.xy), cr.xy), w1 = min(max(p0.xy, p1.xy), cr.xy + cr.zw);
        if (w1.x <= w0.x || w1.y <= w0.y) {
            v_uv = vec2(0.0); v_local_px = vec2(0.0); v_size_px = vec2(1.0);
            v_color = vec4(0.0); v_u0 = vec4(0.0); v_u1 = vec4(0.0); v_u2 = vec4(0.0); v_radii_px = vec4(0.0);
            v_pflags = 0u; v_clip_idx = -1; v_screen_dip = vec2(0.0); v_scale = u.scale;
            gl_Position = vec4(-2.0, -2.0, 1.0, 1.0);
            return;
        }
        w = vec3(mix(w0, w1, c), p0.z);
    } else {
        w = xform_fwd(xf, bb.xy + c * bb.zw);
    }
    vec2 screenDIP = w.xy / max(w.z, 1e-4);
    vec2 localDIP = xform_inv(xf, screenDIP);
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
    v_clip_idx = axisClipped ? -1 : it.clipIdx;
    v_screen_dip = screenDIP;
    v_scale = u.scale;
    gl_Position = vec4(dip_to_ndc_xy(w.xy, w.z, u), zB, w.z);
}
