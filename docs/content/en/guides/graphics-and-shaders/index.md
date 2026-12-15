+++
title = "Graphics, Shaders & GPU IO"
nav_title = "Graphics & Shaders"
description = "Unified zero-CGO GPU pipeline for retained 2D Canvas, LRU-cached images, pure-Go SVG, AOT WGSL fragment shaders, zero-copy external textures, and multi-backend performance."
badge = "L0 GPU"
collapsed = true
+++

# Graphics, Shaders & GPU IO

Etch 1.0 renders declarative UI trees, vector paths, decoded bitmaps, external video/GPU textures, and custom WGSL fragment shaders through a single unified GPU scene pipeline across **Metal** (macOS), **Direct3D 12** (Windows), **Vulkan 1.3** (Linux & cross-platform), and a deterministic **Software** CPU rasterizer.

Every layer of the graphics stack is :badge[CGO_ENABLED=0]{variant="accent"} :badge[Metal 3.0+]{variant="info"} :badge[Direct3D 12]{variant="info"} :badge[Vulkan 1.3]{variant="info"} :badge[Software]{variant="tip"} and designed so application code remains completely backend-agnostic — even when authoring custom shaders or binding zero-copy GPU textures.

```mermaid
flowchart LR
    subgraph Public["Public Application APIs"]
        UI["ui.Canvas / ui.Image / ui.SVG<br/>ui.Texture / ui.Shader / ui.Material"]
        GFX["gfx/geom · gfx/svg · gfx/gpu"]
        WGSL["*.etch.wgsl<br/>(go tool etch shaders AOT via gogpu/naga)"]
    end

    subgraph Runtime["Engine Runtime (L1 → L0 Internals)"]
        SCENE["Retained GPUScene<br/>Pool Deltas & Dirty Rects"]
        RDG["RDG Compiler<br/>TBDR Memoryless vs IMR L2 Scratch"]
    end

    subgraph Backends["GPU & CPU Backends"]
        MTL["Metal 3.0+<br/>(macOS TBDR / UMA)"]
        D3D["Direct3D 12<br/>(Windows IMR + DComp)"]
        VK["Vulkan 1.3<br/>(Linux IMR / TBDR Local Read)"]
        SW["Software Rasterizer<br/>(Deterministic CPU / uitest)"]
    end

    UI --> SCENE
    GFX --> UI
    WGSL -->|"gpu.ShaderAsset"| UI
    SCENE --> RDG
    RDG --> MTL
    RDG --> D3D
    RDG --> VK
    RDG --> SW
```

## Guides in This Section

:::cards{cols=2}
::card{title="Canvas, Images & SVG" href="/guides/graphics-and-shaders/canvas-images-and-svg" badge="2D & Vector" description="Retained drawing with ui.Canvas (Draw, DrawOver, Ref.RequestDraw), LRU-cached bitmaps (UploadImage, ui.Image, ui.AsyncImage), pure-Go gfx/svg compilation, and gfx/geom primitives."}
::
::card{title="Custom Shaders & AOT WGSL" href="/guides/graphics-and-shaders/shaders-wgsl-aot" badge="WGSL" description="Flagship 1.0 pure-Go gogpu/naga AOT WGSL pipeline: *.etch.wgsl directives, EtchFrag prelude, typed struct Params reflection, OS-build-tagged codegen, WithSoftware, and gpu.MaterialDesc."}
::
::card{title="External Textures & GPU IO" href="/guides/graphics-and-shaders/external-textures-gpu-io" badge="Zero-Copy" description="Inbound GPU textures (RegisterTexture, UpdateTexture, ui.Texture, shader Tex0..Tex3), RGBA/BGRA/NV12/I420 formats, native handles & sync fences, and 3-frame retire rings."}
::
::card{title="GPU Backends & Performance" href="/guides/graphics-and-shaders/backends-and-performance" badge="120 Hz" description="Metal, D3D12, Vulkan 1.3, and Software architectures; RDG lowering & culling; 60/120/240 Hz frame-budget triage; ChannelBank vs State limits; profiling; and device-loss recovery."}
::
:::

## Choosing the Right Graphics Primitive

| Use Case | Recommended API | Why |
| :--- | :--- | :--- |
| Cards, chrome, borders, gradients, shadows, backdrop blur | Declarative `ui.Handle` facets (`Bg`, `BgBrush`, `Border`, `Shadow`, `Material`, `BackdropBlur`) | Zero-rebuild L1 motion/hover leasing and automatic dirty-rect tracking. |
| Charts, waveforms, custom vector overlays, bespoke 2D graphics | `ui.Draw` / `Handle.Draw` / `Handle.DrawOver` with `*ui.Canvas` | Retained per-node command segments; redraw on demand with `ref.RequestDraw()` without running layout. |
| Static or decoded raster assets (PNG/JPEG/WebP, thumbnails) | `c.UploadImage` / `c.UploadImageBytes` + `ui.Image` or `ui.AsyncImage` | Managed 128 MiB LRU `ImageCache` with automatic pinning and eviction. |
| Icons, illustrations, theme-aware diagrams | `svg.Parse` / `svg.ParseBasic` + `ui.SVG` | Pure-Go DOM/CSS compilation, zero-alloc emission, resolution-independent GPU curve rendering. |
| Procedural effects, color grading, custom glass, video shaders | `*.etch.wgsl` + `go tool etch shaders` + `ui.Shader` / `ui.MaterialShader` | Standard W3C WGSL compiled AOT to SPIR-V 1.6, MSL 3.0/`MTLLib`, and HLSL SM 5.1 with zero runtime compiler bloat. |
| Live video frames, camera feeds, external 3D/OpenGL/Metal/Vulkan/D3D12 surfaces | `c.RegisterTexture` / `c.UpdateTexture` + `ui.Texture` or WGSL `Tex0..Tex3` | Zero-copy native handle import (`IOSurface`, `MTLTexture`, `DXGIShared`, `VkImage`, `DMABuf`) with hardware sync & fence-gated `OnRelease`. |

## Public Packages vs. Engine Internals

Application code imports only the stable public graphics packages:

- `github.com/ekesti/etch/ui` — declarative widgets (`Image`, `AsyncImage`, `Texture`, `SVG`, `Shader`, `Draw`), `Canvas`, `Brush`, `Shadow`, `Material`, and resource lifecycle methods on `*ui.Ctx` / `*ui.View`.
- `github.com/ekesti/etch/gfx/geom` — `Point`, `Size`, `Insets`, `RectF`, and `Transform2D`.
- `github.com/ekesti/etch/gfx/gpu` — lightweight generational handles (`ImageHandle`, `TextureHandle`, `MaterialHandle`), opaque `ShaderAsset` / `ShaderSource`, `MaterialDesc`, and `ExternalTextureDesc`.
- `github.com/ekesti/etch/gfx/svg` — pure-Go SVG parser, CSS cascade, path builder, stroke expander, and `Doc` emitter.

::callout
+++
type = "note"
title = "Engine internals are documented for mental models, not direct import"
+++
Packages under `internal/gfx/gpu` and `internal/gpu/{metal,d3d12,vulkan,software}` are engine internals. These guides document their internal behavior (such as RDG lowering, culling thresholds, and backend synchronization) solely so you can reason accurately about performance, memory residency, and cross-platform interop.
::

## See Also

- [Architecture Overview](../getting-started/architecture.md) — end-to-end L0 → L1 → L2 → L3 mental model.
- [Styling & Chrome](../core/styling-and-chrome.md) — declarative colors, brushes, corner styles, shadows, filters, and materials.
- [Text & Rich Text](../core/text-and-rich-text.md) — platform text shaping (`gfx/text`) and glyph atlas rendering.
- [CLI Reference](../tooling-and-testing/cli-reference.md) — `go tool etch shaders`, `go tool etch build`, and `go tool etch dev` flags.
- [GFX, Sys & Native API Reference](../../reference/gfx-sys-native-api.md) — full symbol catalog for `gfx/*`.
