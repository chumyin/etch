// Common GPU data structures and SDF/clip/color helpers for Etch Vulkan shaders.
// Struct layouts match internal/scene (64 B PrimitiveGPU, 64 B LayerGPU, 32 B ParamEntryGPU,
// 64 B ClipNodeGPU, 64 B BrushGPU).


vec4 apply_color_filter(vec4 col, vec4 cf) {
    if (cf.w == 0.0 || col.a <= 1e-6) {
        return col;
    }
    vec3 rgb = col.rgb / col.a;
    float lum = dot(rgb, vec3(0.2126, 0.7152, 0.0722));
    rgb = clamp(rgb * cf.x + lum * cf.y + cf.z, 0.0, 1.0);
    return vec4(rgb * col.a, col.a);
}


vec4 unpack_rgba8(uint rgba) {
    return vec4(
        float(rgba & 0xFFu),
        float((rgba >> 8u) & 0xFFu),
        float((rgba >> 16u) & 0xFFu),
        float((rgba >> 24u) & 0xFFu)
    ) * (1.0 / 255.0);
}

vec4 apply_ign_dither(vec4 col, vec2 frag_xy) {
    float n = fract(52.9829189 * fract(0.06711056 * frag_xy.x + 0.00583715 * frag_xy.y));
    float d = (n - 0.5) / 255.0;
    col.rgb = clamp(col.rgb + d, vec3(0.0), vec3(max(col.a, 0.0)));
    return col;
}

float sd_rounded_box(vec2 p, vec2 b, vec4 r) {
    float rad = (p.x >= 0.0) ? ((p.y < 0.0) ? r.y : r.z) : ((p.y < 0.0) ? r.x : r.w);
    rad = clamp(rad, 0.0, min(b.x, b.y));
    vec2 q = abs(p) - b + rad;
    if (q.x > 0.0 && q.y > 0.0) {
        return length(q) - rad;
    }
    return max(q.x, q.y) - rad;
}

float sd_bevel_box(vec2 p, vec2 b, vec4 r) {
    float rad = (p.x >= 0.0) ? ((p.y < 0.0) ? r.y : r.z) : ((p.y < 0.0) ? r.x : r.w);
    rad = clamp(rad, 0.0, min(b.x, b.y));
    vec2 a = abs(p) - b;
    if (rad <= 1e-4) {
        return length(max(a, 0.0)) + min(max(a.x, a.y), 0.0);
    }
    vec2 q = a + rad;
    if (a.x <= 0.0 && a.y <= 0.0 && q.x + q.y <= rad) {
        return max(max(a.x, a.y), (q.x + q.y - rad) * 0.70710678);
    }
    if (q.x <= 0.0 || q.y <= 0.0) {
        return length(max(a, 0.0));
    }
    float t = clamp((q.x - q.y + rad) / (2.0 * rad), 0.0, 1.0);
    return length(q - vec2(t * rad, (1.0 - t) * rad));
}

float sd_box(vec2 p, vec2 b, vec4 r, uint corner_style) {
    if (corner_style == CORNERS_CIRCULAR) {
        return sd_rounded_box(p, b, r);
    }
    if (corner_style == CORNERS_BEVEL) {
        return sd_bevel_box(p, b, r);
    }
    float rad = (p.x >= 0.0) ? ((p.y < 0.0) ? r.y : r.z) : ((p.y < 0.0) ? r.x : r.w);
    rad = clamp(rad, 0.0, min(b.x, b.y));
    vec2 q = abs(p) - b + rad;
    if (q.x > 0.0 && q.y > 0.0) {
        if (rad <= 1e-4) {
            return length(q) - rad;
        }
        vec2 u = q / rad;
        vec2 u2 = u * u;
        float s4 = u2.x * u2.x + u2.y * u2.y;
        if (s4 <= 1e-12) {
            return -rad;
        }
        float g = max(pow(s4, -0.75) * sqrt(u2.x * u2.x * u2.x + u2.y * u2.y * u2.y), 1e-4);
        return ((pow(s4, 0.25) - 1.0) * rad) / g;
    }
    return max(q.x, q.y) - rad;
}

float sd_box_aa(vec2 p, vec2 half_size, vec4 radii, uint corner_style, float dist, vec2 dpdx, vec2 dpdy) {
    const float h = 0.0625;
    float ddx = (sd_box(p + dpdx * h, half_size, radii, corner_style) - dist) * 16.0;
    float ddy = (sd_box(p + dpdy * h, half_size, radii, corner_style) - dist) * 16.0;
    return max(length(vec2(ddx, ddy)), 1e-4);
}


vec2 clamp_atlas_uv(vec4 uv_rect, vec2 norm_uv, vec2 tex_sz) {
    vec2 suv = uv_rect.xy + norm_uv * uv_rect.zw;
    vec2 min_uv = uv_rect.xy + 0.5;
    vec2 max_uv = uv_rect.xy + max(uv_rect.zw - 0.5, vec2(0.5));
    return clamp(suv, min_uv, max_uv) / tex_sz;
}


float eval_mask_cov(vec4 m, uint mode) {
    if (mode == 1u) {
        return m.a;
    }
    if (mode == 2u) {
        return clamp(0.2126 * m.r + 0.7152 * m.g + 0.0722 * m.b, 0.0, 1.0);
    }
    if (mode == 3u) {
        return 1.0 - m.a;
    }
    return 1.0;
}

vec3 blend_hard_light(vec3 cb, vec3 cs) {
    vec3 lo = 2.0 * cb * cs;
    vec3 hi = 1.0 - 2.0 * (1.0 - cb) * (1.0 - cs);
    return mix(hi, lo, lessThanEqual(cs, vec3(0.5)));
}

vec3 blend_color_dodge(vec3 cb, vec3 cs) {
    vec3 res;
    for (int i = 0; i < 3; i++) {
        if (cb[i] <= 0.0) {
            res[i] = 0.0;
        } else if (cs[i] >= 1.0) {
            res[i] = 1.0;
        } else {
            res[i] = min(1.0, cb[i] / (1.0 - cs[i]));
        }
    }
    return res;
}

vec3 blend_color_burn(vec3 cb, vec3 cs) {
    vec3 res;
    for (int i = 0; i < 3; i++) {
        if (cb[i] >= 1.0) {
            res[i] = 1.0;
        } else if (cs[i] <= 0.0) {
            res[i] = 0.0;
        } else {
            res[i] = 1.0 - min(1.0, (1.0 - cb[i]) / cs[i]);
        }
    }
    return res;
}

vec3 blend_soft_light(vec3 cb, vec3 cs) {
    vec3 d_lo = ((16.0 * cb - 12.0) * cb + 4.0) * cb;
    vec3 d_hi = sqrt(max(cb, vec3(0.0)));
    vec3 d = mix(d_hi, d_lo, lessThanEqual(cb, vec3(0.25)));
    vec3 lo = cb - (1.0 - 2.0 * cs) * cb * (1.0 - cb);
    vec3 hi = cb + (2.0 * cs - 1.0) * (d - cb);
    return mix(hi, lo, lessThanEqual(cs, vec3(0.5)));
}

float blend_lum(vec3 c) { return 0.3 * c.r + 0.59 * c.g + 0.11 * c.b; }
float blend_sat(vec3 c) { return max(c.r, max(c.g, c.b)) - min(c.r, min(c.g, c.b)); }

vec3 blend_clip_color(vec3 c) {
    float l = blend_lum(c);
    float n = min(c.r, min(c.g, c.b));
    float x = max(c.r, max(c.g, c.b));
    if (n < 0.0) {
        c = l + ((c - l) * l) / max(l - n, 1e-6);
    }
    if (x > 1.0) {
        c = l + ((c - l) * (1.0 - l)) / max(x - l, 1e-6);
    }
    return c;
}

vec3 blend_set_lum(vec3 c, float l) {
    return blend_clip_color(c + (l - blend_lum(c)));
}

vec3 blend_set_sat(vec3 c, float s) {
    float mn = min(c.r, min(c.g, c.b));
    float mx = max(c.r, max(c.g, c.b));
    if (mx <= mn) {
        return vec3(0.0);
    }
    return ((c - mn) * s) / (mx - mn);
}

vec4 eval_blend_mode(uint mode, vec4 s, vec4 d) {
    if (mode == 0u) {
        float inv_sa = 1.0 - s.a;
        return vec4(s.rgb + d.rgb * inv_sa, s.a + d.a * inv_sa);
    }
    if (mode == 16u || mode == 20u) {
        return min(vec4(1.0), s + d);
    }
    if (mode == 17u) {
        return s * d.a;
    }
    if (mode == 18u) {
        return d * s.a;
    }
    if (mode == 19u) {
        return s * (1.0 - d.a);
    }
    vec3 cs = (s.a > 1e-6) ? clamp(s.rgb / s.a, 0.0, 1.0) : vec3(0.0);
    vec3 cb = (d.a > 1e-6) ? clamp(d.rgb / d.a, 0.0, 1.0) : vec3(0.0);
    vec3 b = cs;
    if (mode == 1u)       { b = cb * cs; }
    else if (mode == 2u)  { b = cb + cs - cb * cs; }
    else if (mode == 3u)  { b = blend_hard_light(cs, cb); }
    else if (mode == 4u)  { b = min(cb, cs); }
    else if (mode == 5u)  { b = max(cb, cs); }
    else if (mode == 6u)  { b = blend_color_dodge(cb, cs); }
    else if (mode == 7u)  { b = blend_color_burn(cb, cs); }
    else if (mode == 8u)  { b = blend_hard_light(cb, cs); }
    else if (mode == 9u)  { b = blend_soft_light(cb, cs); }
    else if (mode == 10u) { b = abs(cb - cs); }
    else if (mode == 11u) { b = cb + cs - 2.0 * cb * cs; }
    else if (mode == 12u) { b = blend_set_lum(blend_set_sat(cs, blend_sat(cb)), blend_lum(cb)); }
    else if (mode == 13u) { b = blend_set_lum(blend_set_sat(cb, blend_sat(cs)), blend_lum(cb)); }
    else if (mode == 14u) { b = blend_set_lum(cs, blend_lum(cb)); }
    else if (mode == 15u) { b = blend_set_lum(cb, blend_lum(cs)); }
    float sada = s.a * d.a;
    vec3 rgb = (1.0 - s.a) * d.rgb + (1.0 - d.a) * s.rgb + sada * b;
    float a = clamp(s.a + d.a - sada, 0.0, 1.0);
    return vec4(clamp(rgb, vec3(0.0), vec3(a)), a);
}
