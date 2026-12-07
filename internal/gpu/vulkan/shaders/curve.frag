#version 450
#define HAS_CLIP_BUF 1
#include "common.glsl"

layout(std430, set = 0, binding = 0) readonly buffer PrimBuf         { PrimitiveGPU prims[]; };
layout(std430, set = 0, binding = 1) readonly buffer LayerBuf        { LayerGPU layers[]; };
layout(std430, set = 0, binding = 2) readonly buffer ParamBuf        { ParamEntryGPU params[]; };
layout(std430, set = 0, binding = 4) readonly buffer BrushBuf        { BrushGPU brushes[]; };
layout(std430, set = 0, binding = 5) readonly buffer GradientStopBuf { GradientStopGPU grad_stops[]; };
layout(std430, set = 0, binding = 7) readonly buffer CurveShapeBuf   { CurveShapeGPU curve_shapes[]; };
layout(std430, set = 0, binding = 8) readonly buffer CurveSegBuf     { CurveSegGPU curve_segs[]; };
layout(std430, set = 0, binding = 9) readonly buffer CurveBandBuf    { CurveBandGPU curve_bands[]; };
layout(std430, set = 0, binding = 10) readonly buffer CurveIndexBuf  { uint curve_indices[]; };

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

float srgb_to_linear_c(float c) {
    c = clamp(c, 0.0, 1.0);
    return (c <= 0.04045) ? (c * (1.0 / 12.92)) : pow((c + 0.055) * (1.0 / 1.055), 2.4);
}

float linear_to_srgb_c(float c) {
    c = clamp(c, 0.0, 1.0);
    return (c <= 0.0031308) ? (c * 12.92) : (1.055 * pow(c, 1.0 / 2.4) - 0.055);
}

float signed_cbrt(float x) {
    return (abs(x) > 1e-20) ? (sign(x) * pow(abs(x), 1.0 / 3.0)) : 0.0;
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

float sd_quad_bezier(vec2 pos, vec2 A, vec2 B, vec2 C) {
    vec2 a = B - A;
    vec2 b = (C - B) - a;
    vec2 c = a * 2.0;
    vec2 d = A - pos;
    float bb = dot(b, b);
    vec2 e = C - A;
    float ee = dot(e, e);
    float coord2 = max(dot(A, A), dot(C, C));
    if (bb <= max(ee * 1e-6, coord2 * 1e-11) || bb < 1e-12) {
        float t = (ee > 1e-12) ? clamp(dot(pos - A, e) / ee, 0.0, 1.0) : 0.0;
        return length((A + e * t) - pos);
    }
    float kk = 1.0 / bb;
    float kx = kk * dot(a, b);
    float ky = kk * (2.0 * dot(a, a) + dot(d, b)) / 3.0;
    float kz = kk * dot(d, a);
    float res = 0.0;
    float p = ky - kx * kx;
    float p3 = p * p * p;
    float q = kx * (2.0 * kx * kx - 3.0 * ky) + kz;
    float h = q * q + 4.0 * p3;
    if (h >= 0.0) {
        h = sqrt(h);
        vec2 x = (vec2(h, -h) - q) * 0.5;
        vec2 uv = vec2(signed_cbrt(x.x), signed_cbrt(x.y));
        float t = clamp(uv.x + uv.y - kx, 0.0, 1.0);
        vec2 dp = d + (c + b * t) * t;
        res = dot(dp, dp);
    } else {
        float z = sqrt(-p);
        float v = acos(clamp(q / (p * z * 2.0), -1.0, 1.0)) / 3.0;
        float m = cos(v);
        float n = sin(v) * 1.732050808;
        vec3 t = clamp(vec3(m + m, -n - m, n - m) * z - kx, 0.0, 1.0);
        vec2 qx = d + (c + b * t.x) * t.x;
        vec2 qy = d + (c + b * t.y) * t.y;
        res = min(dot(qx, qx), dot(qy, qy));
    }
    return sqrt(res);
}

bool solve_quad_roots(float y0, float y1, float y2, uint mask, out float t1, out float t2) {
    float disc2 = y1 * y1 - y0 * y2;
    if (mask == 3u && disc2 <= 0.0) {
        t1 = 0.0;
        t2 = 0.0;
        return false;
    }
    float a = y0 - 2.0 * y1 + y2;
    float b = y0 - y1;
    float c = y0;
    float disc = sqrt(max(disc2, 0.0));
    if (b >= 0.0) {
        float denom = b + disc;
        t1 = (denom > 1e-20) ? clamp(c / denom, 0.0, 1.0) : 0.0;
        t2 = (abs(a) > 1e-20) ? clamp(denom / a, 0.0, 1.0) : t1;
    } else {
        float denom = b - disc;
        t2 = (denom < -1e-20) ? clamp(c / denom, 0.0, 1.0) : 0.0;
        t1 = (abs(a) > 1e-20) ? clamp(denom / a, 0.0, 1.0) : t2;
    }
    return true;
}

float eval_curve_fill(vec2 q, float px_per_unit, bool even_odd, CurveShapeGPU shape) {
    uint h_count = shape.counts & 0xffu;
    uint v_count = (shape.counts >> 8u) & 0xffu;
    vec4 bbox = shape.bbox;

    float inv_px = 1.0 / px_per_unit;
    float w_h = 0.0;
    float min_dh = 1e6;
    if (h_count > 0u && q.y >= bbox.y - 1e-4 && q.y <= bbox.w + 1e-4) {
        float span_y = max(bbox.w - bbox.y, 1e-6);
        int hb = clamp(int(floor((q.y - bbox.y) / span_y * float(h_count))), 0, int(h_count) - 1);
        CurveBandGPU band = curve_bands[shape.h_band_start + uint(hb)];
        for (uint i = 0u; i < band.count; i++) {
            CurveSegGPU s = curve_segs[curve_indices[band.start + i]];
            vec2 p0 = s.p0 - q;
            vec2 p1 = s.p1 - q;
            vec2 p2 = s.p2 - q;
            if (max(p0.x, max(p1.x, p2.x)) < -inv_px) {
                break;
            }
            uint code = ((p0.y > 0.0) ? 1u : 0u) | ((p1.y > 0.0) ? 2u : 0u) | ((p2.y > 0.0) ? 4u : 0u);
            uint mask = (0x2E74u >> (code * 2u)) & 3u;
            if (mask == 0u) {
                continue;
            }
            if (min(p0.x, min(p1.x, p2.x)) >= inv_px) {
                if (mask == 1u) {
                    w_h -= 1.0;
                } else if (mask == 2u) {
                    w_h += 1.0;
                }
                continue;
            }
            float t1 = 0.0, t2 = 0.0;
            if (!solve_quad_roots(p0.y, p1.y, p2.y, mask, t1, t2)) {
                continue;
            }
            if ((mask & 1u) != 0u) {
                float x1 = (p0.x - 2.0 * p1.x + p2.x) * t1 * t1 - 2.0 * (p0.x - p1.x) * t1 + p0.x;
                w_h -= clamp(0.5 + x1 * px_per_unit, 0.0, 1.0);
                min_dh = min(min_dh, abs(x1) * px_per_unit);
            }
            if ((mask & 2u) != 0u) {
                float x2 = (p0.x - 2.0 * p1.x + p2.x) * t2 * t2 - 2.0 * (p0.x - p1.x) * t2 + p0.x;
                w_h += clamp(0.5 + x2 * px_per_unit, 0.0, 1.0);
                min_dh = min(min_dh, abs(x2) * px_per_unit);
            }
        }
    }

    float w_v = 0.0;
    float min_dv = 1e6;
    if (v_count > 0u && q.x >= bbox.x - 1e-4 && q.x <= bbox.z + 1e-4) {
        float span_x = max(bbox.z - bbox.x, 1e-6);
        int vb = clamp(int(floor((q.x - bbox.x) / span_x * float(v_count))), 0, int(v_count) - 1);
        CurveBandGPU band = curve_bands[shape.v_band_start + uint(vb)];
        for (uint i = 0u; i < band.count; i++) {
            CurveSegGPU s = curve_segs[curve_indices[band.start + i]];
            vec2 p0 = s.p0 - q;
            vec2 p1 = s.p1 - q;
            vec2 p2 = s.p2 - q;
            if (max(p0.y, max(p1.y, p2.y)) < -inv_px) {
                break;
            }
            uint code = ((p0.x > 0.0) ? 1u : 0u) | ((p1.x > 0.0) ? 2u : 0u) | ((p2.x > 0.0) ? 4u : 0u);
            uint mask = (0x2E74u >> (code * 2u)) & 3u;
            if (mask == 0u) {
                continue;
            }
            if (min(p0.y, min(p1.y, p2.y)) >= inv_px) {
                if (mask == 1u) {
                    w_v -= 1.0;
                } else if (mask == 2u) {
                    w_v += 1.0;
                }
                continue;
            }
            float t1 = 0.0, t2 = 0.0;
            if (!solve_quad_roots(p0.x, p1.x, p2.x, mask, t1, t2)) {
                continue;
            }
            if ((mask & 1u) != 0u) {
                float y1 = (p0.y - 2.0 * p1.y + p2.y) * t1 * t1 - 2.0 * (p0.y - p1.y) * t1 + p0.y;
                w_v -= clamp(0.5 + y1 * px_per_unit, 0.0, 1.0);
                min_dv = min(min_dv, abs(y1) * px_per_unit);
            }
            if ((mask & 2u) != 0u) {
                float y2 = (p0.y - 2.0 * p1.y + p2.y) * t2 * t2 - 2.0 * (p0.y - p1.y) * t2 + p0.y;
                w_v += clamp(0.5 + y2 * px_per_unit, 0.0, 1.0);
                min_dv = min(min_dv, abs(y2) * px_per_unit);
            }
        }
    }

    float cov_h, cov_v;
    if (even_odd) {
        cov_h = 1.0 - abs(mod(abs(w_h), 2.0) - 1.0);
        cov_v = 1.0 - abs(mod(abs(w_v), 2.0) - 1.0);
    } else {
        cov_h = clamp(abs(w_h), 0.0, 1.0);
        cov_v = clamp(abs(w_v), 0.0, 1.0);
    }
    float wh = clamp(1.0 - max(min_dh - 0.5, 0.0), 0.0, 1.0) + 1e-4;
    float wv = clamp(1.0 - max(min_dv - 0.5, 0.0), 0.0, 1.0) + 1e-4;
    return (cov_h * wh + cov_v * wv) / (wh + wv);
}

void main() {
    PrimitiveGPU p = prims[v_prim_id];
    LayerGPU layer = layers[prim_layer_id(p)];
    vec2 frag_px = gl_FragCoord.xy + vec2(u.pass_origin_x, u.pass_origin_y);
    float clip_cov = eval_layer_clip(layer, u.scale, frag_px, u.clip_count, u.flags);
    if (clip_cov <= 0.0) {
        discard;
    }

    float scale = max(u.scale, 1e-6);
    vec2 local_dip = v_local_px / scale;
    vec2 d = local_dip - p.extra.xy;
    vec2 q = vec2(
        p.uv_or_radii.x * d.x + p.uv_or_radii.z * d.y,
        p.uv_or_radii.y * d.x + p.uv_or_radii.w * d.y
    );
    float layer_scale = 0.5 * (
        length(vec2(layer.t0, layer.t1)) +
        length(vec2(layer.t2, layer.t3))
    );
    float px_per_unit = max(scale * max(layer_scale, 1e-4) * max(p.extra.w, 1e-4), 1e-4);

    CurveShapeGPU shape = curve_shapes[prim_aux_id(p)];
    float cov = 0.0;
    uint mode = prim_atlas_kind(p);
    if (mode == 2u) {
        float half_stroke = p.extra.z;
        float pad = half_stroke + 1.5 / px_per_unit;
        vec4 bbox = shape.bbox;
        if (q.x < bbox.x - pad || q.x > bbox.z + pad || q.y < bbox.y - pad || q.y > bbox.w + pad) {
            discard;
        }
        uint h_count = shape.counts & 0xffu;
        float min_d = 1e9;
        if (h_count > 0u) {
            float span_y = max(bbox.w - bbox.y, 1e-6);
            int b0 = clamp(int(floor((q.y - pad - bbox.y) / span_y * float(h_count))), 0, int(h_count) - 1);
            int b1 = clamp(int(floor((q.y + pad - bbox.y) / span_y * float(h_count))), 0, int(h_count) - 1);
            for (int b = b0; b <= b1; b++) {
                CurveBandGPU band = curve_bands[shape.h_band_start + uint(b)];
                for (uint i = 0u; i < band.count; i++) {
                    CurveSegGPU s = curve_segs[curve_indices[band.start + i]];
                    float max_x = max(s.p0.x, max(s.p1.x, s.p2.x));
                    if (max_x < q.x - pad) {
                        break;
                    }
                    float min_x = min(s.p0.x, min(s.p1.x, s.p2.x));
                    if (min_x > q.x + pad) {
                        continue;
                    }
                    min_d = min(min_d, sd_quad_bezier(q, s.p0, s.p1, s.p2));
                }
            }
        }
        cov = clamp(0.5 - (min_d - half_stroke) * px_per_unit, 0.0, 1.0);
    } else {
        float pad = 1.0 / px_per_unit;
        vec4 bbox = shape.bbox;
        if (q.x < bbox.x - pad || q.x > bbox.z + pad || q.y < bbox.y - pad || q.y > bbox.w + pad) {
            discard;
        }
        cov = eval_curve_fill(q, px_per_unit, mode == 1u, shape);
    }

    if (cov <= 0.0) {
        discard;
    }

    vec4 col = resolve_color(p);
    if ((prim_flags(p) & PRIM_FLAG_GRADIENT) != 0u) {
        uint bid = prim_extra_param_id(p);
        if (bid > 0u && bid < u.brush_count) {
            col = eval_brush_id(bid, local_dip);
        }
    }
    o_color = col * (layer.opacity * cov * clip_cov);
}
