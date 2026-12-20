+++
title = "Graphics, Shaders & GPU IO"
nav_title = "Graphics & Shaders"
description = "Unified zero-CGO GPU pipeline for retained 2D Canvas, LRU-cached images, pure-Go SVG, AOT WGSL fragment shaders, zero-copy external textures, and multi-backend performance."
badge = "L0 GPU"
collapsed = true
+++

# Graphics, Shaders & GPU IO

Declarative UI nodes, vector paths, decoded bitmaps, external video/GPU textures, and custom WGSL fragment shaders all flow through one :hl[zero-CGO]{color="accent"} retained GPU scene pipeline. Application code stays backend-agnostic.

::blueprint
+++
label = "Public graphics APIs and AOT WGSL shaders lower through GPUScene and the RDG compiler onto Metal 3, Direct3D 12, Vulkan 1.3, or the deterministic Software rasterizer"
grid = [56, 18]
parts = [
  { id = "ui", at = [0.5, 2], size = [10, 3], label = "ui", note = "Canvas · Image · SVG" },
  { id = "gfx", at = [0.5, 7.5], size = [10, 3], label = "gfx/*", note = "geom · gpu · svg" },
  { id = "wgsl", at = [0.5, 13], size = [10, 3], label = "*.etch.wgsl", note = "AOT compiled" },
  { id = "scene", at = [15, 7], size = [10, 4], label = "GPUScene", note = "retained deltas", fill = "grid" },
  { id = "rdg", at = [29, 7], size = [9, 4], label = "RDG", note = "pass lowering", accent = true },
  { id = "backends", kind = "region", at = [41, 0.75], size = [14, 16.5], label = "backends" },
  { id = "mtl", at = [42, 2], size = [12, 2.8], label = "Metal 3", note = "macOS · TBDR" },
  { id = "d3d", at = [42, 5.7], size = [12, 2.8], label = "Direct3D 12", note = "Windows · IMR" },
  { id = "vk", at = [42, 9.4], size = [12, 2.8], label = "Vulkan 1.3", note = "Linux · IMR/TBDR" },
  { id = "sw", at = [42, 13.1], size = [12, 2.8], label = "Software", note = "deterministic CPU", fill = "hatch" },
]
wires = [
  { from = "ui.e", to = "scene.w" },
  { from = "gfx.e", to = "scene.w" },
  { from = "wgsl.e", to = "scene.w", style = "signal" },
  { from = "scene.e", to = "rdg.w", style = "signal" },
  { from = "rdg.e", to = "mtl.w", style = "signal" },
  { from = "rdg.e", to = "d3d.w", style = "signal" },
  { from = "rdg.e", to = "vk.w", style = "signal" },
  { from = "rdg.e", to = "sw.w", style = "dashed" },
]
+++
::

## Guides in This Section

:::cards{cols=2}
::card{title="Canvas, Images & SVG" href="/guides/graphics-and-shaders/canvas-images-and-svg" badge="2D & Vector" description="Retained ui.Canvas drawing, 128 MiB LRU ImageCache, pure-Go gfx/svg compilation, and gfx/geom primitives."}
::
::card{title="Custom Shaders & AOT WGSL" href="/guides/graphics-and-shaders/shaders-wgsl-aot" badge="WGSL" description="Pure-Go gogpu/naga AOT pipeline: *.etch.wgsl directives, EtchFrag prelude, Params reflection, and WithSoftware."}
::
::card{title="External Textures & GPU IO" href="/guides/graphics-and-shaders/external-textures-gpu-io" badge="Zero-Copy" description="Inbound RGBA/BGRA/NV12/I420 textures, native handles and sync fences, shader slots Tex0..Tex3, and 3-frame retire rings."}
::
::card{title="GPU Backends & Performance" href="/guides/graphics-and-shaders/backends-and-performance" badge="120 Hz" description="Metal/D3D12/Vulkan/Software architectures, RDG lowering, dirty rects, culling thresholds, frame-budget triage, and device-loss recovery."}
::
:::

## Choosing a Primitive

| Use Case | API | Why |
| :--- | :--- | :--- |
| Chrome, borders, gradients, shadows, backdrop blur | `ui.Node` (`Bg`, `BgBrush`, `Border`, `Shadow`, `Material`, `BackdropFilters`) | Zero-rebuild L1 interactive/motion leasing and automatic dirty-rect tracking. |
| Charts, waveforms, vector overlays | `Node.Draw` / `Node.DrawOver` (`*ui.Canvas`) | Retained per-node segments; `ref.RequestDraw()` redraws without layout. |
| PNG/JPEG/WebP bitmaps and thumbnails | `c.Resources().UploadImage` / `UploadImageBytes` + `ui.Image` (+ `ui.Task` for async decode) | Managed :hl[128 MiB]{color="blue"} LRU `ImageCache` with pinning and eviction. |
| Icons, illustrations, themed diagrams | `svg.Parse` / `svg.ParseBasic` / `svg.NewDoc` + `ui.SVG` | Pure-Go DOM/CSS or programmatic compilation, cached stroke expansion, `EnvFg()`/`Interactive` color cascade, and GPU curve rendering. |
| Procedural effects, glass, color grading | `*.etch.wgsl` + `go tool etch shaders` + `ui.Shader` / `ui.MaterialShader` | AOT-compiled SPIR-V 1.6, MSL 3.0/`MTLLib`, and HLSL SM 5.1; zero runtime compiler bloat. |
| Video frames, camera feeds, external 3D surfaces | `c.Resources().RegisterTexture` / `UpdateTexture` + `ui.Texture` or `Tex0..Tex3` | Zero-copy native handle import with fence-gated `OnRelease`. |

## Public Packages

| Symbol | Import Path | Behavior |
| :--- | :--- | :--- |
| `ui` | `ekesti.dev/etch/ui` | Widgets & draw hooks (`Image`, `Texture`, `SVG`, `Shader`, `Node.Draw`/`DrawOver`), `Canvas`, `Brush`, `Shadow`, `Material`, and `c.Resources()`. |
| `geom` | `ekesti.dev/etch/gfx/geom` | `Point`, `Size`, `Insets`, `RectF`, and `Transform2D`. |
| `gpu` | `ekesti.dev/etch/gfx/gpu` | Generational handles, opaque `ShaderAsset` / `ShaderSource`, `MaterialDesc`, and `ExternalTextureDesc`. |
| `svg` | `ekesti.dev/etch/gfx/svg` | Pure-Go SVG parser, CSS cascade, path builder, stroke expander, and immutable `*svg.Doc`. |

::callout{type="note" title="Internal Packages"}
`internal/gfx/gpu` and `internal/gpu/{metal,d3d12,vulkan,software}` are engine internals — documented here strictly for performance and interop mental models, not direct import.
::

## See Also

- [Architecture Overview](../getting-started/architecture.md) · [Styling & Chrome](../core/styling-and-chrome.md) · [Text & Rich Text](../core/text-and-rich-text.md)
- [CLI Reference](../tooling-and-testing/cli-reference.md) · [GFX, Sys & Native API Reference](../../reference/gfx-sys-native-api.md)
