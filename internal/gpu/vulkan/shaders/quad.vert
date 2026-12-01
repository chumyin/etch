#version 450
#include "common.glsl"

layout(std430, set = 0, binding = 0) readonly buffer PrimBuf    { PrimitiveGPU prims[]; };
layout(std430, set = 0, binding = 1) readonly buffer LayerBuf   { LayerGPU layers[]; };
layout(std430, set = 0, binding = 6) readonly buffer Xform3DBuf { Transform3DGPU xforms3d[]; };

layout(push_constant) uniform PC {
    FrameUniforms u;
};

layout(location = 0) out vec2 v_local_px;
layout(location = 1) out vec2 v_world_px;
layout(location = 2) out vec2 v_norm_uv;
layout(location = 3) flat out uint v_prim_id;

void main() {
    uint iid = uint(gl_InstanceIndex);
    uint vid = uint(gl_VertexIndex);
    PrimitiveGPU p = prims[iid];
    LayerGPU layer = layers[prim_layer_id(p)];

    float scale = max(u.scale, 1e-6);
    uint lflags = layer_flags(layer);
    if ((lflags & LAYER_FLAG_TRANSFORM_3D) != 0u && u.xform3d_count > 0u) {
        uint xidx = uint(layer.t0);
        if (xidx < u.xform3d_count) {
            Transform3DGPU xf = xforms3d[xidx];
            if ((lflags & LAYER_FLAG_BACKFACE_CULL) != 0u && xf.meta.x <= 0.0) {
                gl_Position = vec4(0.0, 0.0, -2.0, 1.0);
                v_local_px = vec2(0.0);
                v_world_px = vec2(0.0);
                v_norm_uv = vec2(-1.0);
                v_prim_id = iid;
                return;
            }
            float expand_3d = 2.0 / scale;
            float x0 = p.bounds.x - expand_3d;
            float y0 = p.bounds.y - expand_3d;
            float x1 = p.bounds.x + p.bounds.z + expand_3d;
            float y1 = p.bounds.y + p.bounds.w + expand_3d;
            vec2 c = vec2(float(vid & 1u), float((vid >> 1u) & 1u));
            float lx = mix(x0, x1, c.x);
            float ly = mix(y0, y1, c.y);

            vec4 clip_dip = xf.m0 * lx + xf.m1 * ly + xf.m3;
            float target_x_w = clip_dip.x * scale - u.pass_origin_x * clip_dip.w;
            float target_y_w = clip_dip.y * scale - u.pass_origin_y * clip_dip.w;
            float clip_x = (target_x_w / u.viewport_w) * 2.0 - clip_dip.w;
            float clip_y = (target_y_w / u.viewport_h) * 2.0 - clip_dip.w;
            float clip_z = 0.5 * (clip_dip.w - 1e-3);

            gl_Position = vec4(clip_x, clip_y, clip_z, clip_dip.w);
            v_local_px = vec2(lx * scale, ly * scale);
            v_world_px = vec2(0.0);
            v_norm_uv = vec2(
                (lx - p.bounds.x) / max(p.bounds.z, 1e-6),
                (ly - p.bounds.y) / max(p.bounds.w, 1e-6)
            );
            v_prim_id = iid;
            return;
        }
    }

    float expand_dip = 1.0 / scale;

    float x0 = p.bounds.x - expand_dip;
    float y0 = p.bounds.y - expand_dip;
    float x1 = p.bounds.x + p.bounds.z + expand_dip;
    float y1 = p.bounds.y + p.bounds.w + expand_dip;

    vec2 c = vec2(float(vid & 1u), float((vid >> 1u) & 1u));
    float lx = mix(x0, x1, c.x);
    float ly = mix(y0, y1, c.y);

    vec2 world_dip = transform_pt(layer, lx, ly);
    vec2 world_px = world_dip * scale;
    if (prim_kind(p) == PRIM_KIND_GLYPH &&
        (prim_flags(p) & PRIM_FLAG_SNAP_TEXT) != 0u &&
        (layer_flags(layer) & LAYER_FLAG_SNAP_TEXT) != 0u &&
        abs(layer.t1) < 1e-6 && abs(layer.t2) < 1e-6 &&
        layer.t0 >= 0.0 && layer.t3 >= 0.0) {
        vec2 origin_px = transform_pt(layer, p.bounds.x, p.bounds.y) * scale;
        vec2 snapped_px = floor(origin_px + 0.5);
        world_px += snapped_px - origin_px;
    }

    vec2 target_px = world_px - vec2(u.pass_origin_x, u.pass_origin_y);
    float ndc_x = (target_px.x / u.viewport_w) * 2.0 - 1.0;
    float ndc_y = (target_px.y / u.viewport_h) * 2.0 - 1.0;

    gl_Position = vec4(ndc_x, ndc_y, 0.0, 1.0);
    v_local_px = vec2(lx * scale, ly * scale);
    v_world_px = world_px;
    v_norm_uv = vec2(
        (lx - p.bounds.x) / max(p.bounds.z, 1e-6),
        (ly - p.bounds.y) / max(p.bounds.w, 1e-6)
    );
    v_prim_id = iid;
}
