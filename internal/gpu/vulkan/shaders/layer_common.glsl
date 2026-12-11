// Shared layer/group blend, color-filter, and mask helpers for layer.frag & layer_tbdr.frag.

struct GroupOpUniforms {
    vec4  rect, atlasRect, maskRect, colorFilter;
    float vpW, vpH, alpha;
    uint  blendMode, maskMode, dstOffX, dstOffY, padU;
    float scratchW, scratchH, effectPad, pad0;
};

const uint MASK_ALPHA          = 1u;
const uint MASK_LUMINANCE      = 2u;
const uint MASK_INVERTED_ALPHA = 3u;

float lum_f(vec3 c) { return 0.3 * c.r + 0.59 * c.g + 0.11 * c.b; }
float sat_f(vec3 c) { return max(c.r, max(c.g, c.b)) - min(c.r, min(c.g, c.b)); }

vec3 clip_color_f(vec3 c) {
    float l = lum_f(c), n = min(c.r, min(c.g, c.b)), x = max(c.r, max(c.g, c.b));
    if (n < 0.0) c = l + ((c - l) * l) / max(l - n, 1e-6);
    if (x > 1.0) c = l + ((c - l) * (1.0 - l)) / max(x - l, 1e-6);
    return c;
}
vec3 set_lum_f(vec3 c, float l) { return clip_color_f(c + (l - lum_f(c))); }
vec3 set_sat_f(vec3 c, float s) {
    float mn = min(c.r, min(c.g, c.b)), mx = max(c.r, max(c.g, c.b));
    return (mx > mn) ? (((c - mn) * s) / (mx - mn)) : vec3(0.0);
}

vec4 apply_blend_21(vec4 src, vec4 dst, uint mode) {
    if (mode == 0u) return src + dst * (1.0 - src.a);
    if (mode == 16u || mode == 20u) return min(vec4(1.0), src + dst);
    if (mode == 17u) return src * dst.a;
    if (mode == 18u) return dst * src.a;
    if (mode == 19u) return src * (1.0 - dst.a);

    float sa = src.a, da = dst.a;
    vec3 Cs = (sa > 1e-6) ? clamp(src.rgb / sa, 0.0, 1.0) : vec3(0.0);
    vec3 Cd = (da > 1e-6) ? clamp(dst.rgb / da, 0.0, 1.0) : vec3(0.0);
    vec3 B = Cs;
    switch (mode) {
        case 1u:  B = Cs * Cd; break;
        case 2u:  B = Cs + Cd - Cs * Cd; break;
        case 3u:  B = mix(1.0 - 2.0 * (1.0 - Cs) * (1.0 - Cd), 2.0 * Cs * Cd, lessThanEqual(Cd, vec3(0.5))); break;
        case 4u:  B = min(Cs, Cd); break;
        case 5u:  B = max(Cs, Cd); break;
        case 6u:  B = mix(mix(min(vec3(1.0), Cd / max(1.0 - Cs, vec3(1e-6))), vec3(1.0), greaterThanEqual(Cs, vec3(0.9999))), vec3(0.0), lessThanEqual(Cd, vec3(1e-6))); break;
        case 7u:  B = mix(mix(1.0 - min(vec3(1.0), (1.0 - Cd) / max(Cs, vec3(1e-6))), vec3(0.0), lessThanEqual(Cs, vec3(1e-6))), vec3(1.0), greaterThanEqual(Cd, vec3(0.9999))); break;
        case 8u:  B = mix(1.0 - 2.0 * (1.0 - Cs) * (1.0 - Cd), 2.0 * Cs * Cd, lessThanEqual(Cs, vec3(0.5))); break;
        case 9u: {
            vec3 d = mix(sqrt(max(Cd, vec3(0.0))), ((16.0 * Cd - 12.0) * Cd + 4.0) * Cd, lessThanEqual(Cd, vec3(0.25)));
            B = mix(Cd + (2.0 * Cs - 1.0) * (d - Cd), Cd - (1.0 - 2.0 * Cs) * Cd * (1.0 - Cd), lessThanEqual(Cs, vec3(0.5)));
            break;
        }
        case 10u: B = abs(Cd - Cs); break;
        case 11u: B = Cd + Cs - 2.0 * Cd * Cs; break;
        case 12u: B = set_lum_f(set_sat_f(Cs, sat_f(Cd)), lum_f(Cd)); break;
        case 13u: B = set_lum_f(set_sat_f(Cd, sat_f(Cs)), lum_f(Cd)); break;
        case 14u: B = set_lum_f(Cs, lum_f(Cd)); break;
        case 15u: B = set_lum_f(Cd, lum_f(Cs)); break;
        default: break;
    }
    vec3 outRGB = (1.0 - da) * src.rgb + (1.0 - sa) * dst.rgb + sa * da * B;
    float outA = clamp(sa + da - sa * da, 0.0, 1.0);
    return vec4(clamp(outRGB, vec3(0.0), vec3(outA)), outA);
}

vec4 apply_color_filter(vec4 c, vec4 cf) {
    if (cf.w == 0.0 || c.a <= 1e-5) return c;
    float a = c.a;
    vec3 rgb = c.rgb / a;
    float lum = dot(rgb, vec3(0.2126, 0.7152, 0.0722));
    return vec4(clamp(rgb * cf.x + lum * cf.y + cf.z, 0.0, 1.0) * a, a);
}

float eval_mask_cov(vec4 m, uint maskMode) {
    if (maskMode == MASK_ALPHA)          return m.a;
    if (maskMode == MASK_LUMINANCE)      return clamp(dot(m.rgb, vec3(0.2126, 0.7152, 0.0722)), 0.0, 1.0);
    if (maskMode == MASK_INVERTED_ALPHA) return 1.0 - m.a;
    return 1.0;
}

vec4 sample_rect_clamped(texture2D tex, sampler samp, vec4 rect, vec2 px) {
    vec2 sz = max(vec2(textureSize(tex, 0)), vec2(1.0));
    vec2 rMin = (rect.z > 0.0 && rect.w > 0.0) ? rect.xy : vec2(0.0);
    vec2 rMax = (rect.z > 0.0 && rect.w > 0.0) ? (rect.xy + rect.zw) : sz;
    vec2 mn = (rMin + 0.5) / sz;
    vec2 mx = max((rMax - 0.5) / sz, mn);
    return texture(sampler2D(tex, samp), clamp(px / sz, mn, mx));
}
