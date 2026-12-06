#version 450
#include "common.glsl"

layout(std430, set = 0, binding = 0) readonly buffer PrimBuf    { PrimitiveGPU prims[]; };
layout(std430, set = 0, binding = 1) readonly buffer LayerBuf   { LayerGPU layers[]; };
layout(std430, set = 0, binding = 2) readonly buffer ParamBuf   { ParamEntryGPU params[]; };
layout(std430, set = 0, binding = 6) readonly buffer Xform3DBuf { Transform3DGPU xforms3d[]; };

layout(push_constant) uniform PC {
    FrameUniforms u;
};

layout(location = 0) out vec2 v_uv;
layout(location = 1) out vec2 v_local_px;
layout(location = 2) flat out vec2 v_size_px;
layout(location = 3) flat out vec4 v_color;
layout(location = 4) flat out vec4 v_u0;
layout(location = 5) flat out vec4 v_u1;
layout(location = 6) flat out vec4 v_u2;

vec4 resolve_custom_color(PrimitiveGPU p) {
    if ((prim_flags(p) & PRIM_FLAG_INLINE_COLOR) != 0u) {
        return unpack_rgba8(prim_inline_color(p));
    }
    uint pid = prim_param_id(p);
    if (pid > 0u && pid < u.param_count) {
        return params[pid].color;
    }
    return vec4(1.0);
}

void main() {
    uint iid = uint(gl_InstanceIndex);
    uint vid = uint(gl_VertexIndex);
    PrimitiveGPU p = prims[iid];
    uint layer_id = prim_layer_id(p);
    LayerGPU layer = layers[layer_id];

    float scale = max(u.scale, 1e-6);
    uint lflags = layer_flags(layer);
    vec4 raw_col = resolve_custom_color(p);
    v_color = raw_col * layer.opacity;
    v_size_px = p.bounds.zw * scale;
    v_u0 = p.extra;
    uint pid = prim_param_id(p);
    if (pid > 0u && pid < u.param_count) {
        v_u1 = params[pid].color;
        v_u2 = params[pid].scalars;
    } else {
        v_u1 = vec4(0.0);
        v_u2 = vec4(0.0);
    }

    if ((lflags & LAYER_FLAG_TRANSFORM_3D) != 0u && u.xform3d_count > 0u) {
        uint xidx = uint(layer.t0);
        if (xidx < u.xform3d_count) {
            Transform3DGPU xf = xforms3d[xidx];
            if ((lflags & LAYER_FLAG_BACKFACE_CULL) != 0u && xf.meta.x <= 0.0) {
                gl_Position = vec4(0.0, 0.0, -2.0, 1.0);
                v_uv = vec2(-1.0);
                v_local_px = vec2(0.0);
                return;
            }
            float x0 = p.bounds.x;
            float y0 = p.bounds.y;
            float x1 = p.bounds.x + p.bounds.z;
            float y1 = p.bounds.y + p.bounds.w;
            vec2 c = vec2(float(vid & 1u), float((vid >> 1u) & 1u));
            float lx = mix(x0, x1, c.x);
            float ly = mix(y0, y1, c.y);

            vec4 clip_dip = xf.m0 * lx + xf.m1 * ly + xf.m3;
            float target_x_w = clip_dip.x * scale - u.pass_origin_x * clip_dip.w;
            float target_y_w = clip_dip.y * scale - u.pass_origin_y * clip_dip.w;
            float clip_x = (target_x_w / u.viewport_w) * 2.0 - clip_dip.w;
            float clip_y = (target_y_w / u.viewport_h) * 2.0 - clip_dip.w;
            float clip_z = (u.depth_step > 0.0)
                ? ((1.0 - (u.depth_order + float(iid - u.base_instance) + 1.0) * u.depth_step) * clip_dip.w)
                : (0.5 * (clip_dip.w - 1e-3));

            gl_Position = vec4(clip_x, clip_y, clip_z, clip_dip.w);
            v_uv = c;
            v_local_px = c * v_size_px;
            return;
        }
    }

    float x0 = p.bounds.x;
    float y0 = p.bounds.y;
    float x1 = p.bounds.x + p.bounds.z;
    float y1 = p.bounds.y + p.bounds.w;

    vec2 c = vec2(float(vid & 1u), float((vid >> 1u) & 1u));
    float lx = mix(x0, x1, c.x);
    float ly = mix(y0, y1, c.y);

    vec2 world_dip = transform_pt(layer, lx, ly);
    vec2 world_px = world_dip * scale;
    vec2 target_px = world_px - vec2(u.pass_origin_x, u.pass_origin_y);
    float ndc_x = (target_px.x / u.viewport_w) * 2.0 - 1.0;
    float ndc_y = (target_px.y / u.viewport_h) * 2.0 - 1.0;

    float out_z = (u.depth_step > 0.0) ? (1.0 - (u.depth_order + float(iid - u.base_instance) + 1.0) * u.depth_step) : 0.0;
    gl_Position = vec4(ndc_x, ndc_y, out_z, 1.0);
    v_uv = c;
    v_local_px = c * v_size_px;
}
