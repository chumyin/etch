#version 450
#include "common.glsl"

layout(std430, set = 0, binding = 0) readonly buffer PrimBuf    { PrimitiveGPU prims[]; };
layout(std430, set = 0, binding = 1) readonly buffer LayerBuf   { LayerGPU layers[]; };
layout(std430, set = 0, binding = 2) readonly buffer ParamBuf   { ParamEntryGPU params[]; };
layout(std430, set = 0, binding = 6) readonly buffer Xform3DBuf { Transform3DGPU xforms3d[]; };

layout(std430, set = 3, binding = 0) readonly buffer VisIndicesBuf { uint visIndices[]; };
layout(std430, set = 3, binding = 1) readonly buffer VisDepthsBuf  { float visDepths[]; };

layout(push_constant) uniform PC {
    FrameUniforms u;
};

layout(location = 0) out vec2 v_local_px;
layout(location = 1) out vec2 v_world_px;
layout(location = 2) out vec2 v_norm_uv;
layout(location = 3) flat out uint v_prim_id;
layout(location = 4) flat out vec4 v_color;
layout(location = 5) flat out vec4 v_uv_rect;
layout(location = 6) flat out uint v_meta;
layout(location = 7) flat out vec4 v_tint;

vec4 resolve_quad_color(PrimitiveGPU p) {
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
    uint iid = visIndices[gidx];
    uint vid = uint(gl_VertexIndex);
    PrimitiveGPU p = prims[iid];
    uint layer_id = prim_layer_id(p);
    LayerGPU layer = layers[layer_id];

    float scale = max(u.scale, 1e-6);
    uint lflags = layer_flags(layer);
    bool has_clip = ((lflags & LAYER_FLAG_HAS_CLIP_CHAIN) != 0u) || ((lflags & LAYER_CLIP_TIER_MASK) != CLIP_NONE);
    vec4 raw_col = resolve_quad_color(p);
    v_color = raw_col * layer.opacity;
    bool has_explicit_col = (prim_param_id(p) != 0u) || ((prim_flags(p) & PRIM_FLAG_INLINE_COLOR) != 0u);
    v_tint = (has_explicit_col && raw_col.a > 0.0) ? v_color : vec4(layer.opacity);
    v_uv_rect = p.uv_or_radii;
    uint slot = min(prim_aux_id(p), 63u);
    v_meta = (layer_id << 16u) | (slot << 8u) | (has_clip ? 2u : 0u);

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
        abs(layer.t1) <= 1e-4 && abs(layer.t2) <= 1e-4 &&
        abs(layer.t0 - 1.0) <= 1e-4 && abs(layer.t3 - 1.0) <= 1e-4) {
        vec2 origin_px = transform_pt(layer, p.bounds.x, p.bounds.y) * scale;
        vec2 snapped_px = floor(origin_px + 0.5);
        world_px += snapped_px - origin_px;
    }

    vec2 target_px = world_px - vec2(u.pass_origin_x, u.pass_origin_y);
    float ndc_x = (target_px.x / u.viewport_w) * 2.0 - 1.0;
    float ndc_y = (target_px.y / u.viewport_h) * 2.0 - 1.0;

    gl_Position = vec4(ndc_x, ndc_y, visDepths[gidx], 1.0);
    v_local_px = vec2(lx * scale, ly * scale);
    v_world_px = world_px;
    v_norm_uv = vec2(
        (lx - p.bounds.x) / max(p.bounds.z, 1e-6),
        (ly - p.bounds.y) / max(p.bounds.w, 1e-6)
    );
    v_prim_id = iid;
}
