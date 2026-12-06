#version 450
#extension GL_EXT_nonuniform_qualifier : require
#define HAS_CLIP_BUF 1
#include "common.glsl"

layout(std430, set = 0, binding = 0) readonly buffer PrimBuf  { PrimitiveGPU prims[]; };
layout(std430, set = 0, binding = 1) readonly buffer LayerBuf { LayerGPU layers[]; };
layout(std430, set = 0, binding = 2) readonly buffer ParamBuf { ParamEntryGPU params[]; };
layout(set = 1, binding = 0) uniform sampler2D bindlessTex[64];

layout(constant_id = 1) const uint SPEC_HAS_CLIP = 1u;

layout(push_constant) uniform PC {
    FrameUniforms u;
};

layout(location = 0) in vec2 v_local_px;
layout(location = 1) in vec2 v_world_px;
layout(location = 2) in vec2 v_norm_uv;
layout(location = 3) flat in uint v_prim_id;

layout(location = 0) out vec4 o_color;

vec4 resolve_color(PrimitiveGPU p) {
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
    PrimitiveGPU p = prims[v_prim_id];
    LayerGPU layer = layers[prim_layer_id(p)];
    float scale = u.scale;
    bool is_3d = (layer_flags(layer) & LAYER_FLAG_TRANSFORM_3D) != 0u;

    float iw = p.bounds.z * scale;
    float ih = p.bounds.w * scale;
    float hx = iw * 0.5;
    float hy = ih * 0.5;
    vec2 center = vec2(p.bounds.x * scale + hx, p.bounds.y * scale + hy);
    vec4 radii = max(p.extra * scale, vec4(0.0));
    bool has_radii = radii.x > 0.0 || radii.y > 0.0 || radii.z > 0.0 || radii.w > 0.0;
    bool img_squircle = (prim_flags(p) & PRIM_FLAG_SQUIRCLE) != 0u;
    vec2 img_p = v_local_px - center;
    float img_d = has_radii ? sd_box(img_p, vec2(hx, hy), radii, img_squircle) : 0.0;
    vec2 dpdx = dFdx(v_local_px);
    vec2 dpdy = dFdy(v_local_px);
    float edge_aa = (is_3d && has_radii) ? sd_box_aa(img_p, vec2(hx, hy), radii, img_squircle, img_d, dpdx, dpdy) : 1.0;

    float clip_cov = layer.opacity;
    if (SPEC_HAS_CLIP != 0u) {
        vec2 frag_px = gl_FragCoord.xy + vec2(u.pass_origin_x, u.pass_origin_y);
        clip_cov *= eval_layer_clip(layer, scale, frag_px, u.clip_count, u.flags);
    }
    if (clip_cov <= 0.0) {
        discard;
    }

    float edge_cov = 1.0;
    if (has_radii) {
        edge_cov = clamp(0.5 - img_d / edge_aa, 0.0, 1.0);
    } else if (v_norm_uv.x < 0.0 || v_norm_uv.x >= 1.0 || v_norm_uv.y < 0.0 || v_norm_uv.y >= 1.0) {
        edge_cov = 0.0;
    }
    if (edge_cov <= 0.0) {
        discard;
    }

    uint slot = min(prim_aux_id(p), 63u);
    vec2 sz = vec2(textureSize(bindlessTex[nonuniformEXT(slot)], 0));
    float tw = sz.x;
    float th = sz.y;
    vec4 uv_rect = p.uv_or_radii;
    if (uv_rect.z <= 0.0 || uv_rect.w <= 0.0) {
        uv_rect = vec4(0.0, 0.0, tw, th);
    } else if ((prim_flags(p) & PRIM_FLAG_NORMALIZED_UV) != 0u ||
               (uv_rect.x >= 0.0 && uv_rect.y >= 0.0 &&
                uv_rect.x + uv_rect.z <= 1.0001 && uv_rect.y + uv_rect.w <= 1.0001 &&
                (tw > 1.0 || th > 1.0))) {
        uv_rect = vec4(uv_rect.x * tw, uv_rect.y * th, uv_rect.z * tw, uv_rect.w * th);
    }
    vec2 uv = clamp_atlas_uv(uv_rect, v_norm_uv, sz);
    vec4 sample_col = texture(bindlessTex[nonuniformEXT(slot)], uv);

    vec4 tint = vec4(1.0);
    if (prim_param_id(p) != 0u || (prim_flags(p) & PRIM_FLAG_INLINE_COLOR) != 0u) {
        tint = resolve_color(p);
    }
    o_color = sample_col * tint * (edge_cov * clip_cov);
}
