#version 450
#define HAS_CLIP_BUF 1
#include "common.glsl"

layout(std430, set = 0, binding = 0) readonly buffer PrimBuf  { PrimitiveGPU prims[]; };
layout(std430, set = 0, binding = 1) readonly buffer LayerBuf { LayerGPU layers[]; };
layout(std430, set = 0, binding = 2) readonly buffer ParamBuf { ParamEntryGPU params[]; };

layout(constant_id = 1) const uint SPEC_HAS_CLIP = 1u;

layout(push_constant) uniform PC {
    FrameUniforms u;
};

layout(location = 0) in vec2 v_local_px;
layout(location = 1) in vec2 v_p_centered;
layout(location = 2) in vec2 v_norm_uv;
layout(location = 3) flat in uint v_prim_id;
layout(location = 4) flat in vec4 v_color;
layout(location = 5) flat in vec4 v_radii;
layout(location = 6) flat in vec4 v_half_extra;
layout(location = 7) flat in uint v_meta;

layout(location = 0) out vec4 o_color;

vec4 resolve_extra_color(PrimitiveGPU p) {
    uint eid = prim_extra_param_id(p);
    if (eid > 0u && eid < u.param_count) {
        return params[eid].color;
    }
    return vec4(0.0);
}

float sd_rounded_box_clamped(vec2 p, vec2 b, vec4 r) {
    float rad = (p.x >= 0.0) ? ((p.y < 0.0) ? r.y : r.z) : ((p.y < 0.0) ? r.x : r.w);
    vec2 q = abs(p) - b + rad;
    if (q.x > 0.0 && q.y > 0.0) {
        return length(q) - rad;
    }
    return max(q.x, q.y) - rad;
}

float eval_shadow_cov(float d, float blur_px, float inv_sigma_sqrt2) {
    if (blur_px <= 0.5) {
        return clamp(0.5 - d, 0.0, 1.0);
    }
    float z = d * inv_sigma_sqrt2;
    if (z <= -2.8) {
        return 1.0;
    }
    if (z >= 2.8) {
        return 0.0;
    }
    float az = abs(z);
    float t = 1.0 / (1.0 + 0.3275911 * az);
    float erfc_abs = t * (0.254829592 + t * (-0.284496736 + t * (1.421413741 + t * (-1.453152027 + t * 1.061405429)))) * exp(-z * z);
    return (z >= 0.0) ? (0.5 * erfc_abs) : (1.0 - 0.5 * erfc_abs);
}

void main() {
    float clip_cov = 1.0;
    if (SPEC_HAS_CLIP != 0u && (v_meta & 2u) != 0u) {
        LayerGPU layer = layers[v_meta >> 16u];
        vec2 frag_px = gl_FragCoord.xy + vec2(u.pass_origin_x, u.pass_origin_y);
        clip_cov = eval_layer_clip(layer, u.scale, frag_px, u.clip_count, u.flags);
        if (clip_cov <= 0.0) {
            discard;
        }
    }

    float dist = sd_rounded_box_clamped(v_p_centered, v_half_extra.xy, v_radii);
    if ((v_meta & 1u) != 0u) {
        float cov = eval_shadow_cov(dist, v_half_extra.z, v_half_extra.w);
        if (cov <= 0.0) {
            discard;
        }
        o_color = v_color * (cov * clip_cov);
        return;
    }

    float cov_out = clamp(0.5 - dist, 0.0, 1.0);
    if (cov_out <= 0.0) {
        discard;
    }

    if ((v_meta & 4u) != 0u) {
        PrimitiveGPU p = prims[v_prim_id];
        vec4 border = resolve_extra_color(p) * v_half_extra.w;
        float cov_in = clamp(0.5 - (dist + v_half_extra.z), 0.0, 1.0);
        float w_border = max(cov_out - cov_in, 0.0);
        vec4 b = border * w_border;
        float f_w = max(cov_out - b.a, 0.0);
        o_color = (b + v_color * f_w) * clip_cov;
    } else {
        o_color = v_color * (cov_out * clip_cov);
    }
}
