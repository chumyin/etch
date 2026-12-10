#version 460 core
#extension GL_EXT_samplerless_texture_functions : require

struct GroupOpUniforms {
    vec4  rect, atlasRect, maskRect, colorFilter;
    float vpW, vpH, alpha;
    uint  blendMode, maskMode, dstOffX, dstOffY, padU;
    float scratchW, scratchH, effectPad, pad0;
};

layout(push_constant) uniform PC { GroupOpUniforms g; };

layout(set = 0, binding = 0) uniform texture2D u_srcTex;
layout(set = 0, binding = 1) uniform texture2D u_maskTex;
layout(set = 0, binding = 2) uniform texture2D u_dstTex;
layout(set = 0, binding = 3) uniform sampler u_sampLinear;

layout(location = 0) in vec2 v_atlasPx;
layout(location = 1) in vec2 v_maskPx;
layout(location = 2) in vec2 v_dstPx;
layout(location = 0) out vec4 o_color;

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

void main() {
    vec2 ssz = max(vec2(textureSize(u_srcTex, 0)), vec2(1.0));
    vec2 rectMin = (g.atlasRect.z > 0.0 && g.atlasRect.w > 0.0) ? g.atlasRect.xy : vec2(0.0);
    vec2 rectMax = (g.atlasRect.z > 0.0 && g.atlasRect.w > 0.0) ? (g.atlasRect.xy + g.atlasRect.zw) : ssz;
    vec2 mn = (rectMin + 0.5) / ssz;
    vec2 mx = max((rectMax - 0.5) / ssz, mn);
    vec4 grp = texture(sampler2D(u_srcTex, u_sampLinear), clamp(v_atlasPx / ssz, mn, mx));
    float mc = 1.0;
    if (g.maskMode != 0u) {
        vec2 msz = max(vec2(textureSize(u_maskTex, 0)), vec2(1.0));
        vec2 mMin = (g.maskRect.z > 0.0 && g.maskRect.w > 0.0) ? g.maskRect.xy : vec2(0.0);
        vec2 mMax = (g.maskRect.z > 0.0 && g.maskRect.w > 0.0) ? (g.maskRect.xy + g.maskRect.zw) : msz;
        vec2 mmn = (mMin + 0.5) / msz;
        vec2 mmx = max((mMax - 0.5) / msz, mmn);
        mc = eval_mask_cov(texture(sampler2D(u_maskTex, u_sampLinear), clamp(v_maskPx / msz, mmn, mmx)), g.maskMode);
    }
    vec4 src = apply_color_filter(grp * g.alpha * mc, g.colorFilter);
    if (g.blendMode == 0u) {
        o_color = src;
        return;
    }
    ivec2 dstSz = textureSize(u_dstTex, 0) - ivec2(1);
    ivec2 dp = clamp(ivec2(gl_FragCoord.xy) - ivec2(g.dstOffX, g.dstOffY), ivec2(0), dstSz);
    vec4 dst = texelFetch(u_dstTex, dp, 0);
    o_color = apply_blend_21(src, dst, g.blendMode);
}
