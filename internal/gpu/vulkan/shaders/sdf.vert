#version 450
#include "common.glsl"

layout(std430, set = 0, binding = 0) readonly buffer PrimBuf  { PrimitiveGPU prims[]; };
layout(std430, set = 0, binding = 1) readonly buffer LayerBuf { LayerGPU layers[]; };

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

    float scale = u.scale;
    float expand_dip = 1.0 / scale;
    if (prim_kind(p) == PRIM_KIND_SHADOW && (prim_flags(p) & PRIM_FLAG_INSET_SHADOW) == 0u) {
        float blur_px = max(p.extra.x * scale, 0.0);
        float spread_px = p.extra.y * scale;
        float expand_px = 3.0 * blur_px + max(spread_px, 0.0) + 1.0;
        expand_dip = expand_px / scale;
    }

    float x0 = p.bounds.x - expand_dip;
    float y0 = p.bounds.y - expand_dip;
    float x1 = p.bounds.x + p.bounds.z + expand_dip;
    float y1 = p.bounds.y + p.bounds.w + expand_dip;

    vec2 c = vec2(float(vid & 1u), float((vid >> 1u) & 1u));
    float lx = mix(x0, x1, c.x);
    float ly = mix(y0, y1, c.y);

    vec2 world_dip = transform_pt(layer, lx, ly);
    vec2 world_px = world_dip * scale;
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
