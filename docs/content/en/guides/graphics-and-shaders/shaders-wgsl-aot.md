+++
title = "Custom Shaders & AOT WGSL"
description = "Etch's pure-Go gogpu/naga AOT WGSL shader pipeline: *.etch.wgsl authoring, directives, EtchFrag prelude, typed struct Params reflection, OS-build-tagged codegen, WithSoftware, and gpu.MaterialDesc."
badge = "WGSL"
+++

# Custom Shaders & AOT WGSL

Etch 1.0 ships a **pure-Go, zero-CGO Ahead-of-Time (AOT) WGSL shader pipeline** :badge[CGO_ENABLED=0]{variant="accent"} :badge[W3C WGSL]{variant="info"} :badge[SPIR-V 1.6 · MSL 3.0 / MTLLib · HLSL SM 5.1]{variant="tip"}. You author custom fragment shaders once in standard W3C WGSL (`*.etch.wgsl`), and the `etch` CLI compiles them at build time via pure-Go `gogpu/naga` into OS-build-tagged Go files containing native **SPIR-V 1.6** (Vulkan/Linux), **MSL 3.0 / `MTLLib`** (Metal/macOS), and **HLSL SM 5.1** (Direct3D 12/Windows).

Application Go code never sees backend shader formats, never bundles a shader compiler at runtime, and never writes manual GPU registration/teardown boilerplate. You pass an opaque `gpu.ShaderAsset` straight into `ui.Shader`, `ui.MaterialShader`, or `Canvas.DrawShader`, and Etch handles lazy registration, caching, and cleanup automatically.

```go [imports.go]
import (
	"myapp/fx" // package containing your *.etch.wgsl and generated shaders*_gen.go

	"github.com/ekesti/etch/gfx/geom"
	"github.com/ekesti/etch/gfx/gpu"
	"github.com/ekesti/etch/ui"
)
```

```mermaid
flowchart LR
    WGSL["glow_card.etch.wgsl<br/>(Standard W3C WGSL +<br/>// etch:shader directive)"]
    CLI["go tool etch shaders / build / dev<br/>(Pure-Go gogpu/naga AOT)"]
    CACHE[".etch/cache/shaders/<br/>Content-Addressed Cache"]

    subgraph Generated["Generated Per-Package Go Files"]
        COMMON["shaders_gen.go<br/>var GlowCard gpu.ShaderAsset<br/>type GlowCardParams struct"]
        DARWIN["shaders_darwin_gen.go<br/>//go:build darwin<br/>MTLLib or MSL 3.0"]
        LINUX["shaders_linux_gen.go<br/>//go:build linux<br/>SPIR-V 1.6"]
        WIN["shaders_windows_gen.go<br/>//go:build windows<br/>HLSL SM 5.1"]
        OTHER["shaders_other_gen.go<br/>//go:build !darwin && !linux && !windows"]
    end

    APP["Your Go App Binary<br/>(Zero naga bloat;<br/>only target OS payload linked)"]

    WGSL --> CLI
    CACHE <--> CLI
    CLI --> COMMON
    CLI --> DARWIN
    CLI --> LINUX
    CLI --> WIN
    CLI --> OTHER
    COMMON --> APP
    DARWIN -.->|"darwin build"| APP
    LINUX -.->|"linux build"| APP
    WIN -.->|"windows build"| APP
    OTHER -.->|"other build"| APP
```

---

## Quick Start: End-to-End Example

::::steps
:::step{title="Author a *.etch.wgsl file"}
Place a `.etch.wgsl` file inside any Go package in your project — for example `fx/brand_glow.etch.wgsl`:

```wgsl [fx/brand_glow.etch.wgsl]
// etch:shader name=brand_glow blend=premul textures=0 backdrop=false

struct Params {
    time: f32,
    intensity: f32,
    accent: vec4f,
}

fn etch_main(frag: EtchFrag, p: Params) -> vec4<f32> {
    let centered = frag.uv - vec2<f32>(0.5, 0.5);
    let dist = length(centered);
    let pulse = 0.5 + 0.5 * sin(p.time * 3.0 - dist * 8.0);
    let glow = smoothstep(0.65, 0.0, dist) * mix(0.65, 1.0, pulse) * p.intensity;

    // Etch shaders return premultiplied RGBA.
    let alpha = clamp(glow * p.accent.a, 0.0, 1.0) * frag.color.a;
    let rgb = p.accent.rgb * alpha;
    return vec4<f32>(rgb, alpha);
}
```
:::
:::step{title="Compile shaders with go tool etch shaders"}
```sh [terminal]
go tool etch shaders
```

Etch discovers `fx/brand_glow.etch.wgsl`, validates it against W3C WGSL, reflects `struct Params`, and writes five Go files into `fx/`:

::file-tree
+++
title = "fx/"
highlight = ["fx/shaders_gen.go"]
entries = [
  { name = "brand_glow.etch.wgsl", comment = "WGSL source authored by you" },
  { name = "shaders_gen.go", comment = "exports fx.BrandGlow (gpu.ShaderAsset) and fx.BrandGlowParams" },
  { name = "shaders_darwin_gen.go", comment = "//go:build darwin — MTLLib (if Xcode metal tools exist) or MSL 3.0" },
  { name = "shaders_linux_gen.go", comment = "//go:build linux — Vulkan SPIR-V 1.6 bytecode" },
  { name = "shaders_windows_gen.go", comment = "//go:build windows — D3D12 HLSL SM 5.1 source" },
  { name = "shaders_other_gen.go", comment = "//go:build !darwin && !linux && !windows — empty fallback payload" },
]
+++
::
:::
:::step{title="Use the compiled gpu.ShaderAsset in Go"}
```go [main.go]
package main

import (
	"myapp/fx"
	"github.com/ekesti/etch/ui"
)

func HeroBadge(c *ui.Ctx, elapsedSec float32) ui.Handle {
	params := fx.BrandGlowParams{
		Time:      elapsedSec,
		Intensity: 1.0,
		Accent:    [4]float32{0.35, 0.55, 1.0, 0.9},
	}

	// Option A: Standalone shader widget
	return ui.Shader(c, fx.BrandGlow, ui.ShaderOpts{
		Width:    240,
		Height:   96,
		Radius:   16,
		Uniforms: params.Uniforms(),
		Alt:      "Animated brand glow",
	})
}
```

Notice what you **didn't** have to write:
- No `RegisterMaterial` / `DeleteMaterial` lifecycle management.
- No `#ifdef` or per-OS shader branches.
- No manual rounded-corner SDF or parent-clip math in WGSL.
:::
::::

::callout
+++
type = "tip"
title = "Automatic in go tool etch build and go tool etch dev"
+++
You do not have to run [`go tool etch shaders`](../tooling-and-testing/cli-reference.md#etch-shaders) manually during normal development. `go tool etch build` compiles shaders automatically before `go build` (disable with `--no-shaders`), and [`go tool etch dev`](../tooling-and-testing/live-mode-and-devtools.md) watches `*.etch.wgsl` files and triggers hot-swap recompilation automatically on save.
::

::callout
+++
type = "warning"
title = "Raw go build and go test do NOT compile *.etch.wgsl files"
+++
Whenever you add or edit a `.etch.wgsl` shader and run `go build`, `go run`, or `go test` directly (including in CI), run `go tool etch shaders` (or `go generate ./...` if you wire a `//go:generate` directive) first so `shaders*_gen.go` stays in sync with your WGSL source.
::

---

## Authoring `*.etch.wgsl` Files

### File Discovery & Package Assignment

`go tool etch shaders` recursively walks the target directory (default: current working directory) for files ending in `.etch.wgsl`, automatically skipping hidden directories (`.git`, `.etch`, etc.) and `vendor`, `node_modules`, `dist`, `tmp`, `references`, and `testdata`.

Generated `shaders*_gen.go` files inherit the Go package name of the directory containing the `.etch.wgsl` file (derived from existing non-test `.go` files in that directory, or the sanitized directory name if none exist yet). If all `.etch.wgsl` files in a directory are deleted, the next `go tool etch shaders` run automatically cleans up stale generated files.

### Header Directives (`// etch:shader`)

Configure shader metadata with one or more `// etch:shader ...` comment lines at the top of the file. Directive lines are replaced with `//` during compilation so WGSL parse error line numbers match your source file 1:1.

::code-group
```wgsl [key=value directive]
// etch:shader name=brand_stamp blend=add textures=2 backdrop=true entry=custom_entry
```

```wgsl [JSON directive]
// etch:shader {"name":"brand_stamp","blend":"add","textures":2,"backdrop":true,"entry":"custom_entry"}
```
::

| Key | JSON Alias | Default | Allowed Values | Purpose |
| :--- | :--- | :--- | :--- | :--- |
| `name` | `name` | Filename stem (without `.etch.wgsl`) | Non-empty string | Logical shader name; converted to exported CamelCase Go identifier (`brand_stamp` → `BrandStamp`). Must be unique per package. |
| `blend` | `blend_mode` | `premul` | `premul`, `opaque`, `add` | Compositing mode: `MaterialBlendPremul` (`src + dst*(1 - src.a)`), `MaterialBlendOpaque` (`src`), or `MaterialBlendAdd` (`src + dst`). |
| `textures` | `expects_textures` | `0` | `0`..`4` | Advisory count of bound external textures (`Tex0..Tex3`) reported to DevTools telemetry. |
| `backdrop` | `reads_backdrop` | `false` | `true`, `false` | Declares that the shader samples the rendered backdrop via `etch_sample(0, uv)` (`tex0`). |
| `entry` | `entry_point` | `etch_main` | Valid WGSL identifier | User fragment function name called by Etch's generated wrapper. Cannot be `_etch_custom_fs` (reserved). |

### Editor / LSP Integration (`wgsl-analyzer`)

Because `.etch.wgsl` files use standard W3C WGSL syntax and standard `//` comments for directives, `wgsl-analyzer` and WGSL editor extensions can parse and highlight them directly. The only Etch-injected symbols are the prelude types/helpers (`EtchFrag`, `etch_sample`, `etch_sample_nv12`, `etch_sample_i420`, `etch_yuv_to_rgb`) documented below.

---

## Built-In Etch WGSL Prelude & Automatic Wrapping

Before invoking `gogpu/naga`, Etch prepends its built-in prelude and appends an `@fragment fn _etch_custom_fs(...)` wrapper around your entry function.

### `EtchFrag` Struct

Every shader entry function receives `frag: EtchFrag` as its first parameter:

```wgsl [prelude.wgsl]
struct EtchFrag {
    uv: vec2<f32>,       // Normalized [0, 1] coordinates across primitive bounds
    local_px: vec2<f32>, // Physical pixel offset from primitive top-left
    size_px: vec2<f32>,  // Primitive size in physical pixels
    color: vec4<f32>,    // Premultiplied Tint * layer opacity
    u0: vec4<f32>,       // Raw inline uniform vec4 #0
    u1: vec4<f32>,       // Raw inline uniform vec4 #1
    u2: vec4<f32>,       // Raw inline uniform vec4 #2
}
```

::callout
+++
type = "important"
title = "Premultiplied RGBA Output"
+++
Your entry function must return `vec4<f32>` in **premultiplied linear-sRGB RGBA** (i.e. `rgb` already multiplied by `a`).
::

### Built-In Sampling & YCbCr Helpers

| WGSL Helper Signature | Description |
| :--- | :--- |
| `etch_sample(idx: i32, uv: vec2<f32>) -> vec4<f32>` | Samples bound texture slot `idx` (`0`..`3`) at `uv` using `textureSampleLevel(..., 0.0)`. Automatically honors `ShaderOpts.FilterNearest` (nearest vs. linear sampler). Returns `vec4(0.0)` for out-of-range indices. |
| `etch_yuv_to_rgb(yVal: f32, cbVal: f32, crVal: f32, colorSpace: i32, fullRange: bool) -> vec3<f32>` | Converts planar YCbCr to clamped RGB. `colorSpace`: `0` = BT.709, `1` = BT.601, `2` = BT.2020. `fullRange`: `false` = limited/video range (`16..235` / `16..240`), `true` = full `0..255`. |
| `etch_sample_nv12(uv: vec2<f32>, colorSpace: i32, fullRange: bool) -> vec4<f32>` | Samples luma from slot `0` (`.r`) and interleaved CbCr from slot `1` (`.rg`), returning `vec4(rgb, 1.0)`. |
| `etch_sample_i420(uv: vec2<f32>, colorSpace: i32, fullRange: bool) -> vec4<f32>` | Samples Y from slot `0` (`.r`), U from slot `1` (`.r`), and V from slot `2` (`.r`), returning `vec4(rgb, 1.0)`. |

### What the Automatic Wrapper Handles for You

When Etch wraps your entry function into `@fragment fn _etch_custom_fs`, it automatically evaluates:

1. **Sampler filtering mode:** Sets nearest vs. linear sampling from `ShaderOpts.FilterNearest`.
2. **Analytic corner SDF coverage:** Evaluates per-corner rounded rectangles (`Radius` / `Radii`), G2 continuous squircles (`CornerContinuous`), and G0 chamfered bevels (`CornerBevel`) with 1-pixel anti-aliasing.
3. **Full ancestor clip chain:** Evaluates up to **16 nested ancestor clips** (including transformed, perspective, rounded, squircle, and bevel clips) in DIP/physical pixel space.
4. **Early discard & premultiplied coverage masking:** Calls `discard` if total coverage `cov <= 0.0`; otherwise multiplies your returned premultiplied `vec4<f32>` by `cov`.

You never need to re-implement rounded corners, squircle math, or ancestor scroll clipping inside custom shaders.

---

## Typed `struct Params` Reflection

You may declare your entry function with either **1 parameter** (reading `frag.u0..u2` manually) or **2 parameters** where the second parameter is a named WGSL struct (conventionally `Params`):

```wgsl [signatures.wgsl]
fn etch_main(frag: EtchFrag) -> vec4<f32>                 // Untyped: read frag.u0, frag.u1, frag.u2 directly
fn etch_main(frag: EtchFrag, p: Params) -> vec4<f32>      // Typed: Etch reflects Params into Go!
```

### Supported Types & Sequential Packing

Etch packs fields **sequentially without WGSL std140 padding** into the **12-float (48-byte)** uniform bank (`[3][4]float32` = `u0.xyzw`, `u1.xyzw`, `u2.xyzw`).

| WGSL Field Type | Go Field Type | Float Slots | Bytes | Transport Encoding |
| :--- | :--- | :---: | :---: | :--- |
| `f32` | `float32` | 1 | 4 | Direct float32 slot |
| `vec2f` / `vec2<f32>` | `[2]float32` | 2 | 8 | 2 consecutive float32 slots (may span `u0`→`u1`) |
| `vec3f` / `vec3<f32>` | `[3]float32` | 3 | 12 | 3 consecutive float32 slots |
| `vec4f` / `vec4<f32>` | `[4]float32` | 4 | 16 | 4 consecutive float32 slots |
| `u32` | `uint32` | 1 | 4 | `math.Float32frombits(v)` in Go → `bitcast<u32>(slot)` in WGSL |
| `i32` | `int32` | 1 | 4 | `math.Float32frombits(uint32(v))` in Go → `bitcast<i32>(slot)` in WGSL |

**Packing limits & validation rules:**
- Total slots across all fields must be **≤ 12 floats (48 bytes)**. Exceeding 48 bytes produces a clear compile-time error showing the exact byte count.
- Field names are converted from `snake_case` to exported Go `CamelCase` (e.g., `uv_offset` → `UvOffset`, `rgb_bias` → `RgbBias`). Colliding Go names fail at compile time.
- Arrays, matrices, nested structs, `bool`, `f16`, and integer vector types (`vec2u`, `vec4i`) are rejected in `Params` (pack flags into a `u32` bitmask instead).

### Example: Full 48-Byte `Params` Reflection

::code-group
```wgsl [fx/video_fx.etch.wgsl]
// etch:shader name=video_fx blend=premul textures=3
struct Params {
    tint: vec4f,         // slots 0..3  (u0.xyzw)
    uv_offset: vec2f,    // slots 4..5  (u1.xy)
    gain: f32,           // slot  6     (u1.z)
    seed: u32,           // slot  7     (u1.w, bitcast<u32>)
    mode: i32,           // slot  8     (u2.x, bitcast<i32>)
    rgb_bias: vec3<f32>, // slots 9..11 (u2.yzw)
}
// Total: 4 + 2 + 1 + 1 + 1 + 3 = 12 slots = 48 bytes
```

```go [fx/shaders_gen.go]
type VideoFxParams struct {
	Tint     [4]float32
	UvOffset [2]float32
	Gain     float32
	Seed     uint32
	Mode     int32
	RgbBias  [3]float32
}

func (p VideoFxParams) Uniforms() [3][4]float32 { /* ... */ }
```
::

---

## Pure-Go AOT Compilation, Build Tags & Caching

Etch's shader compiler (`cmd/etch/internal/buildcmd/shaders.go`) embeds pure-Go `gogpu/naga`. It requires **zero CGO** and **zero external shader-compiler SDK installations** on macOS, Linux, or Windows.

### Backend Targets & Resource Binding ABI

| Target OS | Build-Tagged File | Compiled Format | Resource Bindings Generated by `go tool etch shaders` |
| :--- | :--- | :--- | :--- |
| **Linux** (`linux`) | `shaders_linux_gen.go` | **SPIR-V 1.6** binary (`[]byte`) | `@group(0) @binding(2..3)` transforms/clips; `@group(1) @binding(0..3)` textures; `@group(1) @binding(4..5)` linear/nearest samplers |
| **macOS** (`darwin`) | `shaders_darwin_gen.go` | **Precompiled `MTLLib`** (`MTLB` bytecode) when `xcrun -sdk macosx metal/metallib` is available, else **MSL 3.0** source | `buffer(1..2)` transforms/clips; `texture(0..3)`; `sampler(0..1)`; `BoundsCheckUnchecked` with zero extra sizes buffer |
| **Windows** (`windows`) | `shaders_windows_gen.go` | **HLSL SM 5.1** source (compiled via inbox `d3dcompiler_47.dll` at pipeline creation) | `t22..t23, space0` raw `ByteAddressBuffer` SRVs; `t0..t3, space1` `Texture2D`; static samplers lowered to `s0..s1, space1` |
| **Other** | `shaders_other_gen.go` | Empty `CompiledPayload{}` | Allows cross-compiling packages cleanly on non-GPU targets |

Because each OS payload sits in its own `//go:build <os>` file:
- **Zero `naga` bloat in app binaries:** `gogpu/naga` is only linked into the `etch` CLI tool, never into your application.
- **Zero cross-OS payload bloat:** A macOS binary never embeds SPIR-V or HLSL; a Linux binary never embeds MSL/MTLLib or HLSL; a Windows binary never embeds SPIR-V or MSL/MTLLib.

### Incremental Caching & CLI Flags

Compiled outputs are cached per shader under `.etch/cache/shaders/<sha256>.json`, keyed by compiler version (`etch-wgsl-aot-v1-naga-*`), `MTLLib` mode, shader metadata + WGSL body hash, and Etch prelude hash. Unchanged shaders hit cache in sub-millisecond time, and generated Go files are only rewritten if their formatted bytes actually change (keeping Go's own build cache hot).

```sh [shader_cli.sh]
# Compile all *.etch.wgsl files in the workspace
go tool etch shaders

# Compile a specific subdirectory
go tool etch shaders ./internal/fx

# Bypass .etch/cache/shaders
go tool etch shaders --no-cache

# macOS CI: fail if Xcode Metal toolchain (xcrun metal/metallib) is unavailable
go tool etch shaders --force-metallib

# macOS: embed MSL 3.0 source instead of precompiling .metallib
go tool etch shaders --no-metallib

# Build app without re-running automatic shader compilation
go tool etch build --no-shaders
```

### `go:generate` Integration

With `tool github.com/ekesti/etch/cmd/etch` added to your `go.mod` (`go get -tool github.com/ekesti/etch/cmd/etch`), you can wire shader compilation directly into standard `go generate ./...`:

```go [fx/doc.go]
//go:generate go tool etch shaders .
package fx
```

This keeps `go generate ./...` reproducible across every developer machine and CI runner with no global `etch` installation required.

---

## Using `gpu.ShaderAsset` in Go

Generated shader variables have type `gpu.ShaderAsset`, which is immutable, opaque, and implements the sealed `gpu.ShaderSource` interface (alongside `gpu.MaterialHandle`).

:::tabs{group="shader-usage" label="Ways to render a ShaderAsset"}
::tab{label="ui.Shader Widget" value="widget" badge="Standalone"}
```go [shader_widget.go]
ui.Shader(c, fx.BrandGlow, ui.ShaderOpts{
	Width:         240,
	Height:        96,
	Radius:        16,                      // uniform corner radius (or use Radii: [4]float32{...})
	Tint:          ui.RGBA(1, 1, 1, 0.95),  // passed as frag.color (premultiplied)
	Uniforms:      params.Uniforms(),
	Tex0:          videoTex,                // optional external textures Tex0..Tex3
	BackdropBlur:  0,                       // > 0 blurs rendered backdrop and binds it as Tex0
	FilterNearest: false,                   // true uses nearest-neighbor sampling in etch_sample
	Alt:           "Brand glow effect",
})
```
::
::tab{label="ui.MaterialShader" value="material" badge="Container Surface"}
Attach a shader as the background surface of any container (`ui.Box`, `ui.Row`, `ui.Col`, etc.) — complete with child layout, borders, shadows, and `CornerStyle` (`CornerContinuous` squircles / `CornerBevel` chamfers):

```go [material_shader.go]
ui.Box(c).
	Size(ui.Px(280), ui.Px(140)).
	Radius(20).
	CornerStyle(ui.CornerContinuous).
	Material(ui.MaterialShader(fx.BrandGlow, params.Uniforms())).
	Body(func() {
		ui.Text(c, "Rendered cleanly over the custom shader")
	})
```
::
::tab{label="Canvas.DrawShader" value="canvas" badge="Custom 2D"}
Inside [`Handle.Draw`](./canvas-images-and-svg.md) or `Handle.DrawOver`, render a shader into any arbitrary `geom.RectF`:

```go [canvas_shader.go]
ui.Draw(c, func(cv *ui.Canvas, rect geom.RectF) {
	cv.DrawShader(rect, fx.BrandGlow, ui.ShaderOpts{
		Radius:   12,
		Uniforms: params.Uniforms(),
	})
})
```
::
::tab{label="c.UseShader" value="handle" badge="Explicit Handle"}
If you want the underlying `gpu.MaterialHandle` directly (for example to share or inspect it):

```go [use_shader.go]
matHandle := c.UseShader(fx.BrandGlow)
```
::
:::

### How Lazy Auto-Registration & Teardown Work

Every `ui.View` maintains an internal thread-safe cache (`shaderAssets`) keyed by `(asset.Hash(), softwareFallbackIdentity, name, blend, expectsTextures, readsBackdrop)`:

1. The first time a `gpu.ShaderAsset` is passed to `ui.Shader`, `ui.MaterialShader`, `cv.DrawShader`, or `c.UseShader`, the view lazily registers it with the surface's `MaterialRegistry` and caches the `gpu.MaterialHandle`.
2. Subsequent frames hit the cache in O(1) with zero duplicate GPU pipeline allocations.
3. When the view detaches (`View.Detach()`), Etch automatically deletes all auto-registered material handles and frees GPU pipelines cleanly.

### Backdrop-Reading Shaders (`backdrop=true`)

To build custom refraction, frosted glass, chromatic dispersion, or color-graded overlays that sample pixels behind your widget:

1. Declare `backdrop=true` in your `.etch.wgsl` directive and sample the backdrop from slot `0` (`etch_sample(0, frag.uv)`).
2. Pass a positive `BackdropBlur` on `ui.ShaderOpts` (or set `BlurRadius` on [`ui.Material`](../core/styling-and-chrome.md) returned by `ui.MaterialShader`):

::code-group
```wgsl [fx/tinted_glass.etch.wgsl]
// etch:shader name=tinted_glass blend=premul textures=1 backdrop=true

struct Params {
    tint: vec4f,
    grain: f32,
}

fn etch_main(frag: EtchFrag, p: Params) -> vec4<f32> {
    let bg = etch_sample(0, frag.uv);
    let n = fract(sin(dot(frag.local_px, vec2<f32>(12.9898, 78.233))) * 43758.5453);
    let rgb = mix(bg.rgb, p.tint.rgb, p.tint.a) + vec3<f32>((n - 0.5) * p.grain);
    return vec4<f32>(clamp(rgb, vec3<f32>(0.0), vec3<f32>(1.0)), 1.0);
}
```

```go [glass_card.go]
ui.Shader(c, fx.TintedGlass, ui.ShaderOpts{
	Width:        320,
	Height:       180,
	Radius:       18,
	BackdropBlur: 18, // triggers coalesced RDG backdrop ROI blur bound as Tex0
	Uniforms: fx.TintedGlassParams{
		Tint:  [4]float32{0.12, 0.16, 0.24, 0.35},
		Grain: 0.02,
	}.Uniforms(),
})
```
::

### Deterministic Software Fallback (`WithSoftware`)

When running under the CPU Software renderer (headless [`ui/uitest`](../tooling-and-testing/testing-with-uitest.md) suites, CI environments without a GPU, or fallback desktop sessions), attach a deterministic Go fragment callback to any `gpu.ShaderAsset` using `WithSoftware`:

```go [software_fallback.go]
func brandGlowSoftware(in gpu.CustomFragInput) [4]float32 {
	// in.UV, in.LocalPx, in.SizePx, in.Color, in.U0, in.U1, in.U2,
	// and in.SampleTex0..SampleTex3 mirror the exact GPU ABI.
	a := in.Color[3] * in.U0[1]
	return [4]float32{in.U0[2] * a, in.U0[3] * a, in.U1[0] * a, a}
}

var BrandGlowWithCPU = fx.BrandGlow.WithSoftware(brandGlowSoftware)
```

`WithSoftware` returns an immutable copy of the `ShaderAsset` with the fallback attached. Passing a package-level function preserves cache identity across rebuilds — `c.UseShader(fx.BrandGlow.WithSoftware(brandGlowSoftware))` hits the view's cache without creating duplicate material registrations.

---

## Low-Level Escape Hatch: `gpu.MaterialDesc`

For dynamic runtime-generated shaders (such as a node-based shader graph editor or a plugin supplying precompiled native shader bytecode), Etch exposes `gpu.MaterialDesc` and manual registration on `*ui.Ctx` / `*ui.View`:

```go [manual_material.go]
mat, err := c.RegisterMaterial(gpu.MaterialDesc{
	Name:            "runtime-effect",
	EntryPoint:      "_etch_custom_fs", // defaults to "etch_main" if empty
	BlendMode:       gpu.MaterialBlendPremul,
	ExpectsTextures: 1,
	ReadsBackdrop:   false,

	// Supply native payloads for the backends you target:
	MSLSource:    mslSource,   // Metal (darwin)
	MTLLib:       mtlLibBytes, // Metal precompiled .metallib (optional)
	SPIRV:        spirvBytes,  // Vulkan (linux)
	HLSLSource:   hlslSource,  // D3D12 (windows)
	DXIL:         dxbcBytes,   // D3D12 precompiled bytecode (optional)
	SoftwareFrag: cpuFn,       // Software fallback (optional)

	// Invoked strictly after in-flight GPU frames referencing this generation retire:
	OnRelease: func() { /* free producer resources */ },
})
```

::param-field
+++
name = "c.RegisterMaterial"
type = 'func(desc gpu.MaterialDesc) (gpu.MaterialHandle, error)'
+++
Allocates a generational material handle in the surface's `MaterialRegistry`.
::

::param-field
+++
name = "c.UpdateMaterial"
type = 'func(handle gpu.MaterialHandle, desc gpu.MaterialDesc) (gpu.MaterialHandle, error)'
+++
Hot-swaps the descriptor, bumps the generation so backends recompile pipelines, and retires the previous `OnRelease` hook after the 3-frame GPU retire window.
::

::param-field
+++
name = "c.DeleteMaterial"
type = 'func(handle gpu.MaterialHandle) bool'
+++
Deletes the handle (only if generation matches) and queues `OnRelease` in the retire ring.
::

Because `gpu.MaterialHandle` also implements `gpu.ShaderSource`, you can pass it directly to `ui.Shader`, `ui.MaterialShader`, and `Canvas.DrawShader` identically to a `gpu.ShaderAsset`.

---

## Runtime Failures, Limits & Pitfalls

### Silent Draw-Call Drops on GPU Pipeline Failure

::callout
+++
type = "warning"
title = "Backend pipeline failures silently skip custom shader draws"
+++
On **Metal, Direct3D 12, and Vulkan**, if backend pipeline creation (`customPipeline`) fails at draw time, the executor **silently skips that draw call with zero log output** and renders nothing for the shader rect.
::

Common causes:

1. **Missing OS payload:** Compiling a `gpu.MaterialDesc` without the current OS's payload (`MTLLib`/`MSLSource` on macOS, `HLSLSource`/`DXIL` on Windows, `SPIRV` on Linux), or building on an OS where `shaders_<os>_gen.go` was not generated/committed.
2. **Mismatched `EntryPoint`:** Supplying an entry point name that does not exist in the compiled native shader (AOT-generated shaders always wrap into `_etch_custom_fs`; manual `MaterialDesc` defaults empty `EntryPoint` to `"etch_main"`).
3. **D3D12 SM 6.x DXIL container without `HLSLSource`:** Etch's D3D12 custom vertex stage uses FXC SM 5.1 DXBC (`vs_5_1`), which cannot be paired with SM 6.x DXIL pixel bytecode in a single PSO. D3D12 validates `MaterialDesc.DXIL` for FXC DXBC (`SHDR`/`SHEX` chunks, rejecting `DXIL`/`ILDB` chunks) and falls back to compiling `HLSLSource` via `d3dcompiler_47.dll` (`ps_5_1`). Passing SM 6.x DXIL bytecode with an empty `HLSLSource` fails pipeline creation silently.
4. **Driver shader compilation error:** Malformed hand-written MSL, HLSL, or SPIR-V in a manual `gpu.MaterialDesc`.

**How to diagnose a missing/blank shader:**
- Run `go tool etch ctl xray` to confirm the node and custom shader draw item exist in the scene graph and aren't clipped or 0×0 sized.
- Sample the expected region with `go tool etch ctl pixel <x> <y>` to verify whether the shader emitted transparent pixels vs. was skipped.
- Enable backend validation/debug layers during investigation:
  - **Linux (Vulkan):** `ETCH_VK_VALIDATION=1`
  - **Windows (D3D12):** `ETCH_D3D12_DEBUG=1`
- Re-run `go tool etch shaders --no-cache` to ensure every `shaders_<os>_gen.go` file matches your `.etch.wgsl` source.
- Attach a `WithSoftware` fallback and verify rendering deterministically in `ui/uitest` (`uitest.BackendSoftware`).

### Hard `65,535` Registry & Slot Caps

Etch packs resource handles into compact `uint16` IDs (`1..65535`), imposing a hard **65,535** cap on:

- Process-global **`shaderAssetSlots`** (unique interned `gpu.ShaderAsset` variants across the entire process)
- Per-surface **`MaterialRegistry`** (active registered custom materials)
- Per-surface **`TextureRegistry`** (active external textures)
- Per-surface **`ImageCache`** (active uploaded image handles)

Exceeding `65,535` returns an invalid handle or registration error (`registry closed or full`).

### Never Pass Inline Closures to `WithSoftware`

::callout
+++
type = "caution"
title = "Inline closures leak shaderAssetSlots, MaterialRegistry slots, and PSOs"
+++
`asset.WithSoftware(fn)` keys Etch's internal shader cache on the function identity (`swID`). **Always pass a package-level function** (or store the result in a package-level `var`):

```go [with_software_pitfall.go]
// WRONG — inline closure inside a builder allocates a brand-new swID every frame!
// Leaks process-global shaderAssetSlots (cap 65,535), MaterialRegistry slots (cap 65,535),
// and compiles a new GPU PSO every rebuild:
ui.Shader(c, fx.BrandGlow.WithSoftware(func(in gpu.CustomFragInput) [4]float32 {
	return [4]float32{1, 0, 0, 1}
}), opts)

// RIGHT — package-level function or package-level var hits the O(1) cache:
var brandGlowAsset = fx.BrandGlow.WithSoftware(brandGlowSoftware)
ui.Shader(c, brandGlowAsset, opts)
```
::

### Production Checklist

- Run `go tool etch shaders` (or `go generate ./...`) before raw `go build` / `go test` after any `.etch.wgsl` edit (or commit generated `shaders*_gen.go` files and verify freshness in CI).
- Return **premultiplied linear-sRGB RGBA** (`rgb * a`) from `etch_main`; un-premultiplied RGB produces dark fringes under `blend=premul`.
- Keep `struct Params` at or under **12 floats (48 bytes)**; pack boolean flags into a `u32` bitmask.
- Pair `backdrop=true` with a positive `BackdropBlur` (or `Material.BlurRadius > 0`) and keep blurred bounds tight (see [GPU Backends & Performance](./backends-and-performance.md)).

---

## See Also

- [Canvas, Images & SVG](./canvas-images-and-svg.md) — `Canvas.DrawShader`, `ui.Material`, and corner styles.
- [External Textures & GPU IO](./external-textures-gpu-io.md) — binding up to 4 external RGBA/NV12/I420 GPU textures (`Tex0..Tex3`) into custom WGSL shaders.
- [GPU Backends & Performance](./backends-and-performance.md) — how custom shader passes interact with CPU/GPU culling and RDG backdrop blur ROIs.
- [CLI Reference](../tooling-and-testing/cli-reference.md) — full `go tool etch shaders`, `go tool etch build`, and `go tool etch dev` CLI options.
- [Testing with `uitest`](../tooling-and-testing/testing-with-uitest.md) — pixel-exact visual regression testing using `WithSoftware`.
- [Notes App Tutorial](../getting-started/tutorial-notes-app.md) — end-to-end walkthrough of authoring and wiring a `*.etch.wgsl` shader in an app.
- [API Reference: `gfx/gpu`](../../reference/gfx-sys-native-api.md) and [`etch` & `ui`](../../reference/etch-and-ui-api.md) — full `ShaderAsset`, `MaterialDesc`, and `ui.Shader` signatures.
