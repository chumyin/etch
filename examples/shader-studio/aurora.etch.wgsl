// etch:shader name=aurora blend=premul textures=0 backdrop=false

struct Params {
    time: f32,
    speed: f32,
    hue: f32,
    intensity: f32,
    pointer: vec2f,
    aspect: f32,
    mode: f32,
}

fn palette_color(t: f32) -> vec3<f32> {
    let phase = vec3<f32>(0.0, 0.33, 0.67);
    return vec3<f32>(0.5) + vec3<f32>(0.5) * cos(6.28318 * (vec3<f32>(t) + phase));
}

fn etch_main(frag: EtchFrag, p: Params) -> vec4<f32> {
    let uv = frag.uv;
    let t = p.time * p.speed;
    let aspect = max(p.aspect, 0.1);
    let dp = vec2<f32>((uv.x - p.pointer.x) * aspect, uv.y - p.pointer.y);
    let dist = length(dp);

    var rgb = vec3<f32>(0.03, 0.05, 0.11);

    if (p.mode < 0.5) {
        // Mode 0: Aurora waves sweeping around pointer.
        let wave1 = sin(uv.x * 6.5 + t * 1.4 + sin(uv.y * 4.0 - t * 0.8));
        let wave2 = cos(uv.y * 5.0 - t * 1.1 + uv.x * 3.0);
        let band = 0.5 + 0.5 * sin((uv.y + wave1 * 0.14 + wave2 * 0.08) * 10.0 - t);
        let glow = exp(-dist * 2.4) * 0.85;
        let col = palette_color(p.hue + uv.x * 0.28 + band * 0.22 + t * 0.06);
        rgb = rgb + col * (0.35 + 0.65 * band + glow) * p.intensity * 0.62;
    } else if (p.mode < 1.5) {
        // Mode 1: Concentric ripple interference field.
        let r1 = sin(dist * 28.0 - t * 4.2);
        let r2 = sin(length(vec2<f32>((uv.x - 0.5) * aspect, uv.y - 0.5)) * 20.0 + t * 2.6);
        let ring = 0.5 + 0.25 * (r1 + r2);
        let env = exp(-dist * 1.35);
        let col = palette_color(p.hue + dist * 0.6 - t * 0.08);
        rgb = rgb + col * ring * (0.45 + 0.85 * env) * p.intensity * 0.72;
    } else {
        // Mode 2: Chromatic neon grid with pointer lens pulse.
        let g = abs(fract(vec2<f32>(uv.x * 12.0 * aspect, uv.y * 12.0) + vec2<f32>(t * 0.18, -t * 0.12)) - vec2<f32>(0.5));
        let line = smoothstep(0.08, 0.015, min(g.x, g.y));
        let lens = exp(-dist * 3.2);
        let col = palette_color(p.hue + uv.x * 0.35 + uv.y * 0.2 + t * 0.05);
        rgb = rgb + col * (0.28 * line + 0.85 * lens + 0.12 * (1.0 - uv.y)) * p.intensity;
    }

    rgb = clamp(rgb, vec3<f32>(0.0), vec3<f32>(1.0));
    let a = frag.color.a;
    return vec4<f32>(rgb * a, a);
}
