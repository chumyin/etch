#version 450
#define HAS_CLIP_BUF 1
#include "common.glsl"

layout(std430, set = 0, binding = 0) readonly buffer PrimBuf  { PrimitiveGPU prims[]; };
layout(std430, set = 0, binding = 1) readonly buffer LayerBuf { LayerGPU layers[]; };
layout(std430, set = 0, binding = 2) readonly buffer ParamBuf { ParamEntryGPU params[]; };
layout(std430, set = 0, binding = 4) readonly buffer BrushBuf { BrushGPU brushes[]; };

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

vec4 resolve_extra_color(PrimitiveGPU p) {
    uint eid = prim_extra_param_id(p);
    if (eid > 0u && eid < u.param_count) {
        return params[eid].color;
    }
    return vec4(0.0);
}

vec4 eval_brush(PrimitiveGPU p, vec2 local_dip) {
    uint bid = prim_aux_id(p);
    if (bid == 0u || bid >= u.brush_count) {
        return vec4(0.0);
    }
    BrushGPU br = brushes[bid];
    vec4 c0 = vec4(br.c0r, br.c0g, br.c0b, br.c0a);
    vec4 c1 = vec4(br.c1r, br.c1g, br.c1b, br.c1a);
    if (br.kind == 0u) {
        return c0;
    }
    float raw_t = 0.0;
    if (br.kind == 1u) {
        vec2 delta = br.p1 - br.p0;
        float len2 = dot(delta, delta);
        if (len2 > 1e-12) {
            raw_t = dot(local_dip - br.p0, delta) / len2;
        }
    } else if (br.kind == 2u) {
        float dist_r = length(local_dip - br.p0);
        float r0 = br.p1.x;
        float r1 = br.p1.y;
        float dr = r1 - r0;
        if (abs(dr) > 1e-6) {
            raw_t = (dist_r - r0) / dr;
        } else {
            raw_t = (dist_r >= r1) ? 1.0 : 0.0;
        }
    }
    float s0 = br.stops.x;
    float s1 = br.stops.y;
    if (s0 == 0.0 && s1 == 0.0) {
        s1 = 1.0;
    }
    float span = s1 - s0;
    float t = (abs(span) > 1e-6) ? clamp((raw_t - s0) / span, 0.0, 1.0) : ((raw_t >= s1) ? 1.0 : 0.0);
    return mix(c0, c1, t);
}

float eval_decoration_cov(float rx, float ry, float bw_px, float hy, uint pattern, vec4 extra, float scale) {
    float cap_x = max(-rx, rx - bw_px);
    float clip_box = max(cap_x, abs(ry) - hy);
    float thick = max(extra.x * scale, 1.0);
    float r_half = thick * 0.5;
    float d;
    if (pattern == DECO_DOTTED) {
        float period = max(extra.y * scale, thick * 2.0);
        float phase = extra.w * scale;
        float u = rx + phase;
        float cx = (floor(u / period) + 0.5) * period;
        float dx = u - cx;
        d = max(length(vec2(dx, ry)) - r_half, clip_box);
    } else if (pattern == DECO_DASHED) {
        float period = max(extra.y * scale, thick * 3.0);
        float dash_w = (extra.z > 0.0) ? min(extra.z * scale, period) : (period * 0.55);
        float phase = extra.w * scale;
        float u = rx + phase;
        float cx = (floor(u / period) + 0.5) * period;
        float qx = abs(u - cx) - dash_w * 0.5;
        float qy = abs(ry) - r_half;
        float box_d = (qx > 0.0 && qy > 0.0) ? length(vec2(qx, qy)) : max(qx, qy);
        d = max(box_d, clip_box);
    } else if (pattern == DECO_WAVY) {
        float period = max(extra.y * scale, thick * 3.0);
        float amp = (extra.z > 0.0) ? (extra.z * scale) : (thick * 0.9);
        amp = min(amp, max(hy - r_half, 0.0));
        float phase = extra.w * scale;
        float k = 6.28318530718 / period;
        float theta = k * (rx + phase);
        float wy = amp * sin(theta);
        float dydx = amp * k * cos(theta);
        float d_wave = abs(ry - wy) * inversesqrt(1.0 + dydx * dydx) - r_half;
        d = max(d_wave, clip_box);
    } else if (pattern == DECO_DOUBLE) {
        float half_sep = (extra.z > 0.0) ? (extra.z * scale) : thick;
        half_sep = min(half_sep, max(hy - r_half, 0.0));
        d = max(abs(abs(ry) - half_sep) - r_half, clip_box);
    } else {
        d = max(cap_x, abs(ry) - r_half);
    }
    return clamp(0.5 - d, 0.0, 1.0);
}

void main() {
    PrimitiveGPU p = prims[v_prim_id];
    LayerGPU layer = layers[prim_layer_id(p)];
    float scale = u.scale;

    float clip_cov = eval_layer_clip(layer, scale, v_world_px, u.clip_count, u.flags) * layer.opacity;
    if (clip_cov <= 0.0) {
        discard;
    }

    if (prim_kind(p) == PRIM_KIND_SHADOW) {
        float blur_px = max(p.extra.x * scale, 0.0);
        float spread_px = p.extra.y * scale;
        float hx = max(p.bounds.z * 0.5 * scale + spread_px, 0.0);
        float hy = max(p.bounds.w * 0.5 * scale + spread_px, 0.0);
        vec2 center = vec2(
            p.bounds.x * scale + p.bounds.z * 0.5 * scale,
            p.bounds.y * scale + p.bounds.w * 0.5 * scale
        );
        vec4 radii = max(p.uv_or_radii * scale + spread_px, 0.0);
        float d = sd_rounded_box(v_local_px - center, vec2(hx, hy), radii);

        float cov;
        if (blur_px <= 0.5) {
            cov = clamp(0.5 - d, 0.0, 1.0);
        } else {
            float sigma = blur_px * 0.5;
            float z = d / (sigma * 1.41421356);
            float az = abs(z);
            float t = 1.0 / (1.0 + 0.3275911 * az);
            float erfc_abs = t * (0.254829592 + t * (-0.284496736 + t * (1.421413741 + t * (-1.453152027 + t * 1.061405429)))) * exp(-z * z);
            cov = (z >= 0.0) ? (0.5 * erfc_abs) : (1.0 - 0.5 * erfc_abs);
        }
        if (cov <= 0.0) {
            discard;
        }
        vec4 col = resolve_color(p);
        o_color = col * (cov * clip_cov);
        return;
    }

    float hx = p.bounds.z * 0.5 * scale;
    float hy = p.bounds.w * 0.5 * scale;
    vec2 center = vec2(p.bounds.x * scale + hx, p.bounds.y * scale + hy);
    if (prim_kind(p) == PRIM_KIND_DECORATION) {
        float cov = eval_decoration_cov(v_local_px.x - p.bounds.x * scale, v_local_px.y - center.y, hx * 2.0, hy, prim_aux_id(p), p.extra, scale);
        if (cov <= 0.0) {
            discard;
        }
        o_color = resolve_color(p) * (cov * clip_cov);
        return;
    }
    vec4 radii = p.uv_or_radii * scale;

    float dist = sd_rounded_box(v_local_px - center, vec2(hx, hy), radii);
    float cov_out = clamp(0.5 - dist, 0.0, 1.0);
    if (cov_out <= 0.0) {
        discard;
    }

    bool is_grad = (prim_flags(p) & PRIM_FLAG_GRADIENT) != 0u;
    vec4 fill = is_grad ? eval_brush(p, v_local_px / scale) : resolve_color(p);
    float border_w = p.extra.x * scale;
    if ((prim_flags(p) & PRIM_FLAG_HAIRLINE) != 0u && p.extra.x > 0.0 && border_w < 1.0) {
        border_w = 1.0;
    }

    vec4 out_col;
    if (border_w > 0.0) {
        vec4 border = resolve_extra_color(p);
        float cov_in = clamp(0.5 - (dist + border_w), 0.0, 1.0);
        float w_border = max(cov_out - cov_in, 0.0);
        out_col = fill * cov_in + border * w_border;
    } else {
        out_col = fill * cov_out;
    }
    out_col *= clip_cov;
    if (is_grad) {
        out_col = apply_ign_dither(out_col, gl_FragCoord.xy);
    }
    o_color = out_col;
}
