#version 460 core

struct GroupOpUniforms {
    vec4  rect, atlasRect, maskRect, colorFilter;
    float vpW, vpH, alpha;
    uint  blendMode, maskMode, dstOffX, dstOffY, padU;
    float scratchW, scratchH, effectPad, pad0;
};

layout(push_constant) uniform PC { GroupOpUniforms g; };

layout(location = 0) out vec2 v_atlasPx;
layout(location = 1) out vec2 v_maskPx;
layout(location = 2) out vec2 v_dstPx;

void main() {
    vec2 c = vec2(float(gl_VertexIndex & 1u), float(gl_VertexIndex >> 1u));
    vec2 px = g.rect.xy + c * g.rect.zw;
    vec2 ndc = (px / max(vec2(g.vpW, g.vpH), vec2(1.0))) * 2.0 - 1.0;
    v_atlasPx = g.atlasRect.xy + c * g.atlasRect.zw;
    v_maskPx  = g.maskRect.xy + c * g.maskRect.zw;
    v_dstPx   = c * g.atlasRect.zw;
    gl_Position = vec4(ndc, 0.0, 1.0);
}
