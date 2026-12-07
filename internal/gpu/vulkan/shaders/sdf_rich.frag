#version 450
#define HAS_CLIP_BUF 1
#include "common.glsl"

layout(std430, set = 0, binding = 0) readonly buffer PrimBuf  { PrimitiveGPU prims[]; };
layout(std430, set = 0, binding = 1) readonly buffer LayerBuf { LayerGPU layers[]; };
layout(std430, set = 0, binding = 2) readonly buffer ParamBuf { ParamEntryGPU params[]; };
layout(std430, set = 0, binding = 4) readonly buffer BrushBuf        { BrushGPU brushes[]; };
layout(std430, set = 0, binding = 5) readonly buffer GradientStopBuf { GradientStopGPU grad_stops[]; };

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

vec4 resolve_extra_color(PrimitiveGPU p) {
    uint eid = prim_extra_param_id(p);
    if (eid > 0u && eid < u.param_count) {
        return params[eid].color;
    }
    return vec4(0.0);
}

float srgb_to_linear_c(float c) {
    c = clamp(c, 0.0, 1.0);
    return (c <= 0.04045) ? (c * (1.0 / 12.92)) : pow((c + 0.055) * (1.0 / 1.055), 2.4);
}

float linear_to_srgb_c(float c) {
    c = clamp(c, 0.0, 1.0);
    return (c <= 0.0031308) ? (c * 12.92) : (1.055 * pow(c, 1.0 / 2.4) - 0.055);
}

float signed_cbrt(float x) {
    return (x == 0.0) ? 0.0 : (sign(x) * pow(abs(x), 1.0 / 3.0));
}

vec3 linear_srgb_to_oklab(vec3 c) {
    float l = 0.4122214708 * c.r + 0.5363325363 * c.g + 0.0514459929 * c.b;
    float m = 0.2119034982 * c.r + 0.6806995451 * c.g + 0.1073969566 * c.b;
    float s = 0.0883024619 * c.r + 0.2817188376 * c.g + 0.6299787005 * c.b;
    float l_ = signed_cbrt(l);
    float m_ = signed_cbrt(m);
    float s_ = signed_cbrt(s);
    return vec3(
        0.2104542553 * l_ + 0.7936177850 * m_ - 0.0040720468 * s_,
        1.9779984951 * l_ - 2.4285922050 * m_ + 0.4505937099 * s_,
        0.0259040371 * l_ + 0.7827717662 * m_ - 0.8086757660 * s_
    );
}

vec3 oklab_to_linear_srgb(vec3 lab) {
    float l_ = lab.x + 0.3963377774 * lab.y + 0.2158037573 * lab.z;
    float m_ = lab.x - 0.1055613458 * lab.y - 0.0638541728 * lab.z;
    float s_ = lab.x - 0.0894841775 * lab.y - 1.2914855480 * lab.z;
    float l = l_ * l_ * l_;
    float m = m_ * m_ * m_;
    float s = s_ * s_ * s_;
    return vec3(
        +4.0767416621 * l - 3.3077115913 * m + 0.2309699292 * s,
        -1.2684380046 * l + 2.6097574011 * m - 0.3413193965 * s,
        -0.0041960863 * l - 0.7034186147 * m + 1.7076147010 * s
    );
}

vec4 mix_gradient_colors(vec4 c0, vec4 c1, float frac, uint flags) {
    if ((flags & (BRUSH_FLAG_INTERP_OKLAB | BRUSH_FLAG_INTERP_LINEAR)) == 0u) {
        return mix(c0, c1, frac);
    }
    float a = mix(c0.a, c1.a, frac);
    if (a <= 1e-6) {
        return vec4(0.0);
    }
    vec3 s0 = (c0.a > 1e-6) ? (c0.rgb / c0.a) : vec3(0.0);
    vec3 s1 = (c1.a > 1e-6) ? (c1.rgb / c1.a) : vec3(0.0);
    if (c0.a <= 1e-6) {
        s0 = s1;
    } else if (c1.a <= 1e-6) {
        s1 = s0;
    }
    float t_col = clamp((frac * c1.a) / a, 0.0, 1.0);
    vec3 lin0 = vec3(srgb_to_linear_c(s0.r), srgb_to_linear_c(s0.g), srgb_to_linear_c(s0.b));
    vec3 lin1 = vec3(srgb_to_linear_c(s1.r), srgb_to_linear_c(s1.g), srgb_to_linear_c(s1.b));
    vec3 lin;
    if ((flags & BRUSH_FLAG_INTERP_OKLAB) != 0u) {
        vec3 lab0 = linear_srgb_to_oklab(lin0);
        vec3 lab1 = linear_srgb_to_oklab(lin1);
        lin = oklab_to_linear_srgb(mix(lab0, lab1, t_col));
    } else {
        lin = mix(lin0, lin1, t_col);
    }
    vec3 srgb = vec3(linear_to_srgb_c(lin.r), linear_to_srgb_c(lin.g), linear_to_srgb_c(lin.b));
    return vec4(srgb * a, a);
}

float apply_spread(float u, uint flags) {
    uint sp = flags & BRUSH_SPREAD_MASK;
    if (sp == BRUSH_SPREAD_REPEAT) {
        return u - floor(u);
    }
    if (sp == BRUSH_SPREAD_REFLECT) {
        float m = u - 2.0 * floor(u * 0.5);
        return 1.0 - abs(m - 1.0);
    }
    return clamp(u, 0.0, 1.0);
}

vec4 eval_brush_id(uint bid, vec2 local_dip) {
    if (bid == 0u || bid >= u.brush_count) {
        return vec4(0.0);
    }
    BrushGPU br = brushes[bid];
    vec4 c0 = vec4(br.c0r, br.c0g, br.c0b, br.c0a);
    float raw_t = 0.0;
    if (br.kind == BRUSH_LINEAR_GRADIENT || br.kind == BRUSH_STRIPES) {
        vec2 delta = br.p1 - br.p0;
        float len2 = max(dot(delta, delta), 1e-8);
        raw_t = dot(local_dip - br.p0, delta) / len2;
    } else if (br.kind == BRUSH_RADIAL_GRADIENT) {
        float dist_r = length(local_dip - br.p0);
        float r0 = br.p1.x;
        float r1 = br.p1.y;
        float dr = r1 - r0;
        if (abs(dr) > 1e-6) {
            raw_t = (dist_r - r0) / dr;
        } else {
            raw_t = (dist_r >= r1) ? 1.0 : 0.0;
        }
    } else if (br.kind == BRUSH_CONIC_GRADIENT) {
        vec2 d = local_dip - br.p0;
        float a = (abs(d.x) >= 1e-6 || abs(d.y) >= 1e-6) ? atan(d.y, d.x) : 0.0;
        a -= br.p1.x;
        const float two_pi = 6.28318530718;
        a = a - two_pi * floor(a / two_pi);
        float sweep = (br.p1.y > 1e-6) ? br.p1.y : two_pi;
        raw_t = a / sweep;
    } else {
        return c0;
    }

    float s = raw_t;
    if (br.kind != BRUSH_STRIPES) {
        float s0 = br.stops.x;
        float s1 = br.stops.y;
        if (s0 == 0.0 && s1 == 0.0) {
            s1 = 1.0;
        }
        float span = s1 - s0;
        s = (abs(span) > 1e-6) ? ((raw_t - s0) / span) : ((raw_t >= s1) ? 1.0 : 0.0);
    }
    float t = apply_spread(s, br.flags);

    if ((br.flags & BRUSH_FLAG_MULTI_STOP) != 0u) {
        uint off = (br.flags >> 8u) & 0xFFFFu;
        uint cnt = (br.flags >> 24u) & 0xFFu;
        if (cnt >= 2u && off + cnt <= u.stop_count) {
            if (t <= grad_stops[off].offset) {
                return grad_stops[off].color;
            }
            for (uint k = 1u; k < cnt; k++) {
                float cur_off = grad_stops[off + k].offset;
                if (t <= cur_off) {
                    float prev_off = grad_stops[off + k - 1u].offset;
                    float span = cur_off - prev_off;
                    float f = (span > 1e-6) ? clamp((t - prev_off) / span, 0.0, 1.0) : 1.0;
                    return mix_gradient_colors(grad_stops[off + k - 1u].color, grad_stops[off + k].color, f, br.flags);
                }
            }
            return grad_stops[off + cnt - 1u].color;
        }
    }

    vec4 c1 = vec4(br.c1r, br.c1g, br.c1b, br.c1a);
    if (br.kind == BRUSH_STRIPES) {
        float duty = br.stops.x;
        if (duty <= 0.0 || duty >= 1.0) {
            duty = 0.5;
        }
        return (t < duty) ? c0 : c1;
    }
    return mix_gradient_colors(c0, c1, t, br.flags);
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

float rect_perimeter_arc(vec2 q, float hx, float hy) {
    if (abs(q.y) * hx >= abs(q.x) * hy) {
        return (q.y < 0.0) ? (q.x + hx) : (2.0 * hx + 2.0 * hy + (hx - q.x));
    }
    return (q.x >= 0.0) ? (2.0 * hx + (q.y + hy)) : (4.0 * hx + 2.0 * hy + (hy - q.y));
}

float eval_shadow_cov(float d, float blur_px) {
    if (blur_px <= 0.5) {
        return clamp(0.5 - d, 0.0, 1.0);
    }
    float sigma = blur_px * 0.5;
    float z = d / (sigma * 1.41421356);
    float az = abs(z);
    float t = 1.0 / (1.0 + 0.3275911 * az);
    float erfc_abs = t * (0.254829592 + t * (-0.284496736 + t * (1.421413741 + t * (-1.453152027 + t * 1.061405429)))) * exp(-z * z);
    return (z >= 0.0) ? (0.5 * erfc_abs) : (1.0 - 0.5 * erfc_abs);
}

// Per-side rounded borders use CSS Backgrounds & Borders L3 elliptical inner corners
// with semi-axes max(R - bx, 0), max(R - by, 0) concentric with the outer corner.
float sd_per_side_inner_box(
    vec2 p,
    vec2 in_half,
    vec2 outer_half,
    vec4 outer_radii,
    float bt, float br, float bb, float bl,
    uint corner_style
) {
    float bx = (p.x >= 0.0) ? br : bl;
    float by = (p.y < 0.0) ? bt : bb;
    float outer_r = (p.x >= 0.0)
        ? ((p.y < 0.0) ? outer_radii.y : outer_radii.z)
        : ((p.y < 0.0) ? outer_radii.x : outer_radii.w);
    outer_r = clamp(outer_r, 0.0, min(outer_half.x, outer_half.y));
    float rx = min(max(outer_r - bx, 0.0), in_half.x);
    float ry = min(max(outer_r - by, 0.0), in_half.y);

    vec2 e = abs(p) - in_half;
    if (rx <= 1e-4 || ry <= 1e-4) {
        return length(max(e, 0.0)) + min(max(e.x, e.y), 0.0);
    }
    vec2 q = e + vec2(rx, ry);
    if (corner_style == CORNERS_BEVEL) {
        if (e.x <= 0.0 && e.y <= 0.0 && (q.x * ry + q.y * rx) <= rx * ry) {
            return max(max(e.x, e.y), (q.x * ry + q.y * rx - rx * ry) / max(length(vec2(ry, rx)), 1e-6));
        }
        if (q.x <= 0.0 || q.y <= 0.0) {
            return length(max(e, 0.0));
        }
        float t = clamp((q.x * rx - q.y * ry + ry * ry) / max(rx * rx + ry * ry, 1e-12), 0.0, 1.0);
        return length(q - vec2(t * rx, (1.0 - t) * ry));
    }
    if (q.x > 0.0 && q.y > 0.0) {
        if (corner_style != CORNERS_SQUIRCLE) {
            if (abs(rx - ry) <= 1e-4) {
                return length(q) - rx;
            }
            vec2 inv_r = 1.0 / vec2(rx, ry);
            vec2 u = q * inv_r;
            float k0 = length(u);
            if (k0 <= 1e-4) {
                return -min(rx, ry);
            }
            float k1 = length(u * inv_r);
            return k0 * (k0 - 1.0) / max(k1, 1e-12);
        }
        vec2 inv_r = 1.0 / vec2(rx, ry);
        vec2 u = q * inv_r;
        vec2 u2 = u * u;
        float s4 = u2.x * u2.x + u2.y * u2.y;
        if (s4 <= 1e-12) {
            return -min(rx, ry);
        }
        float q4 = sqrt(sqrt(s4));
        float g = max((q4 / s4) * length(u2 * u * inv_r), 1e-4);
        return (q4 - 1.0) / g;
    }
    return max(e.x, e.y);
}

void main() {
    PrimitiveGPU p = prims[v_prim_id];
    LayerGPU layer = layers[prim_layer_id(p)];
    float scale = u.scale;
    bool is_3d = (layer_flags(layer) & LAYER_FLAG_TRANSFORM_3D) != 0u;
    vec2 frag_px = gl_FragCoord.xy + vec2(u.pass_origin_x, u.pass_origin_y);

    uint pflags = prim_flags(p);
    uint corner_style = corner_style_from_prim(pflags);
    float box_hx = p.bounds.z * 0.5 * scale;
    float box_hy = p.bounds.w * 0.5 * scale;
    vec2 center = vec2(p.bounds.x * scale + box_hx, p.bounds.y * scale + box_hy);
    vec4 radii = p.uv_or_radii * scale;
    vec2 box_p = v_local_px - center;
    float dist = sd_box(box_p, vec2(box_hx, box_hy), radii, corner_style);
    vec2 dpdx = dFdx(v_local_px);
    vec2 dpdy = dFdy(v_local_px);
    float aa = is_3d ? sd_box_aa(box_p, vec2(box_hx, box_hy), radii, corner_style, dist, dpdx, dpdy) : 1.0;

    float clip_cov = layer.opacity;
    if (SPEC_HAS_CLIP != 0u) {
        clip_cov *= eval_layer_clip(layer, scale, frag_px, u.clip_count, u.flags);
    }
    if (clip_cov <= 0.0) {
        discard;
    }

    if (prim_kind(p) == PRIM_KIND_SHADOW) {
        float blur_px = max(p.extra.x * scale, 0.0);
        float spread_px = p.extra.y * scale;
        float cov;
        if ((pflags & PRIM_FLAG_INSET_SHADOW) != 0u) {
            float cov_out = clamp(0.5 - dist / aa, 0.0, 1.0);
            if (cov_out <= 0.0) {
                discard;
            }
            vec2 in_half = max(vec2(box_hx, box_hy) - spread_px, 0.0);
            vec4 in_radii = max(radii - spread_px, 0.0);
            vec2 offset_px = vec2(p.extra.z, p.extra.w) * scale;
            float d_in = (in_half.x > 0.0 && in_half.y > 0.0)
                ? sd_box(v_local_px - (center + offset_px), in_half, in_radii, corner_style)
                : max(box_hx, box_hy);
            cov = cov_out * eval_shadow_cov(-d_in, blur_px);
        } else {
            float hx = max(box_hx + spread_px, 0.0);
            float hy = max(box_hy + spread_px, 0.0);
            vec4 s_radii = max(radii + spread_px, 0.0);
            float d = sd_box(v_local_px - center, vec2(hx, hy), s_radii, corner_style);
            cov = eval_shadow_cov(d, blur_px);
        }
        if (cov <= 0.0) {
            discard;
        }
        vec4 col = resolve_color(p);
        o_color = col * (cov * clip_cov);
        return;
    }

    if (prim_kind(p) == PRIM_KIND_DECORATION) {
        float cov = eval_decoration_cov(v_local_px.x - p.bounds.x * scale, v_local_px.y - center.y, box_hx * 2.0, box_hy, prim_aux_id(p), p.extra, scale);
        if (cov <= 0.0) {
            discard;
        }
        o_color = resolve_color(p) * (cov * clip_cov);
        return;
    }

    float cov_out = clamp(0.5 - dist / aa, 0.0, 1.0);
    if (cov_out <= 0.0) {
        discard;
    }

    vec2 local_dip = v_local_px / max(scale, 1e-6);
    bool is_grad = (pflags & PRIM_FLAG_GRADIENT) != 0u;
    vec4 fill = is_grad ? apply_ign_dither(eval_brush_id(prim_aux_id(p), local_dip), frag_px) : resolve_color(p);

    bool is_per_side = (pflags & PRIM_FLAG_PER_SIDE_BORDER) != 0u;
    bool is_hairline = (pflags & PRIM_FLAG_HAIRLINE) != 0u;
    float bt = 0.0, br = 0.0, bb = 0.0, bl = 0.0, border_w = 0.0;
    if (is_per_side) {
        bt = max(p.extra.x * scale, 0.0);
        br = max(p.extra.y * scale, 0.0);
        bb = max(p.extra.z * scale, 0.0);
        bl = max(p.extra.w * scale, 0.0);
        if (is_hairline) {
            if (p.extra.x > 0.0 && bt < 1.0) bt = 1.0;
            if (p.extra.y > 0.0 && br < 1.0) br = 1.0;
            if (p.extra.z > 0.0 && bb < 1.0) bb = 1.0;
            if (p.extra.w > 0.0 && bl < 1.0) bl = 1.0;
        }
    } else {
        border_w = max(p.extra.x * scale, 0.0);
        if (is_hairline && p.extra.x > 0.0 && border_w < 1.0) {
            border_w = 1.0;
        }
    }
    bool has_border = is_per_side ? ((bt + br + bb + bl) > 0.0) : (border_w > 0.0);

    vec4 out_col;
    if (has_border) {
        vec4 border = ((pflags & PRIM_FLAG_BORDER_GRADIENT) != 0u)
            ? apply_ign_dither(eval_brush_id(prim_extra_param_id(p), local_dip), frag_px)
            : resolve_extra_color(p);
        float cov_in = 0.0;
        float w_border = 0.0;
        float fill_cov = 0.0;
        if (is_per_side) {
            vec2 in_half = max(vec2(box_hx - (bl + br) * 0.5, box_hy - (bt + bb) * 0.5), 0.0);
            if (in_half.x > 0.0 && in_half.y > 0.0) {
                vec2 in_center = center + vec2((bl - br) * 0.5, (bt - bb) * 0.5);
                float d_in = sd_per_side_inner_box(v_local_px - in_center, in_half, vec2(box_hx, box_hy), radii, bt, br, bb, bl, corner_style);
                cov_in = clamp(0.5 - d_in / aa, 0.0, 1.0);
            }
            w_border = max(cov_out - cov_in, 0.0);
            fill_cov = cov_in;
        } else {
            cov_in = clamp(0.5 - (dist + border_w) / aa, 0.0, 1.0);
            w_border = max(cov_out - cov_in, 0.0);
            uint substyle = prim_atlas_kind(p);
            if (substyle == BORDER_DOUBLE) {
                float bw3 = border_w * (1.0 / 3.0);
                float cov_out1 = clamp(0.5 - (dist + bw3) / aa, 0.0, 1.0);
                float cov_in2 = clamp(0.5 - (dist + 2.0 * bw3) / aa, 0.0, 1.0);
                w_border = max(cov_out - cov_out1, 0.0) + max(cov_in2 - cov_in, 0.0);
                fill_cov = clamp(cov_out - w_border, 0.0, 1.0);
            } else if (substyle == BORDER_DASHED || substyle == BORDER_DOTTED) {
                float s_arc = rect_perimeter_arc(v_local_px - center, box_hx, box_hy);
                float period = max(p.extra.y * scale, border_w * 2.0);
                float u_arc = s_arc + p.extra.w * scale;
                float cell_c = (floor(u_arc / period) + 0.5) * period;
                float dx = u_arc - cell_c;
                if (substyle == BORDER_DASHED) {
                    float dash_w = (p.extra.z > 0.0) ? min(p.extra.z * scale, period) : (period * 0.55);
                    w_border *= clamp(0.5 - (abs(dx) - dash_w * 0.5) / aa, 0.0, 1.0);
                } else {
                    float r_dot = border_w * 0.5;
                    float dy = dist + r_dot;
                    float dot_cov = clamp(0.5 - (length(vec2(dx, dy)) - r_dot) / aa, 0.0, 1.0);
                    w_border = min(cov_out, dot_cov);
                }
                fill_cov = clamp(cov_out - w_border, 0.0, 1.0);
            } else {
                fill_cov = cov_in;
            }
        }
        vec4 b = border * w_border;
        float f_w = max(cov_out - b.a, 0.0);
        out_col = b + fill * f_w;
    } else {
        out_col = fill * cov_out;
    }
    o_color = out_col * clip_cov;
}
