+++
title = "GPU Backends & Performance"
description = "Authoritative performance handbook: Metal, Direct3D 12, Vulkan 1.3, and Software architectures; RDG lowering & culling; 60/120/240 Hz frame-budget triage; ChannelBank limits; profiling; and GPU device-loss recovery."
badge = "120 Hz"
+++

# GPU Backends & Performance

Etch 1.0 is engineered around a single goal: **sustained 120 Hz desktop UI responsiveness with zero steady-state heap allocations per frame** across Apple Silicon, Windows Direct3D 12, Linux Vulkan 1.3, and deterministic Software fallback.

This guide explains how the internal L0/L1 rendering pipeline (`internal/gfx/gpu`, `internal/gpu/*`, `internal/rt`) adapts to each GPU architecture — and how to structure your Etch UI code so it stays on the fastest hardware paths.

::callout
+++
type = "note"
title = "Public vs. Internal Scope"
+++
The RDG compiler, `Caps`, `DirtyGrid`, `AtlasSync`, `PagedAtlas`, and `SceneUploadTracker` described here are **engine internals** (`internal/*`), not public packages to import. Understanding them lets you predict exact GPU costs and diagnose bottlenecks with DevTools and [`go tool etch ctl`](../tooling-and-testing/ctl-automation-and-probing.md).
::

```go [imports.go]
import (
	"log"

	"github.com/ekesti/etch"
	"github.com/ekesti/etch/gfx/gpu"
	"github.com/ekesti/etch/motion"
	"github.com/ekesti/etch/ui"
)
```

---

## Backend Capability Matrix

| Capability | Metal 3.0+ (macOS) | Direct3D 12 (Windows) | Vulkan 1.3 (Linux) | Software (CPU) |
| :--- | :--- | :--- | :--- | :--- |
| **Primary GPU Architecture** | TBDR (Apple Silicon UMA) / IMR (Intel) | IMR (Discrete & Integrated) | IMR (Desktop) or TBDR (Mobile/Tile GPUs) | Deterministic CPU |
| **RDG Layer Lowering** | `TBDRMemoryless` (on UMA, depth ≤ 4) | `IMRL2Scratch` (2 MiB L2 atlas + per-group overflow) | `TBDRMemoryless` if `LazilyAllocated` + `LocalRead`; else `IMRL2Scratch` | CPU target stack |
| **Unified Memory** | Hardware (`hasUnifiedMemory`) | Hardware (`isUMA`) | Hardware (`unifiedMemory`) | `true` |
| **Partial Damage (`DirtyRects`)** | `true` (IOSurface-tracked `BufferAge`) | `true` (`IDXGISwapChain1::Present1` dirty rects) | `true` (swapchain image age) | `false` (full target) |
| **Memoryless Stencil / Depth** | `true` | `false` | Conditional (`hasLazilyAllocated`) | `false` |
| **Compute ROI Backdrop Blur** | `true` | `true` | `true` | `true` (CPU ROI) |
| **Native Compositor / Vibrancy** | `CAMetalLayer` + AppKit vibrancy | `DirectComposition` (`dcomp.dll`) | Wayland (`wlx` / `xdg-shell`, requires `WAYLAND_DISPLAY`) | Offscreen / blit |
| **Wide Gamut** | Supported (`WideGamut`) | Supported (`WideGamut`) | Standard | `false` |
| **Residency Management** | `MTLResidencySet` (macOS 15+) | Static/dynamic descriptor heaps | Sub-allocated `vkImagePool` | N/A |
| **Max Texture Size** | `16384 × 16384` | `16384 × 16384` | Device `maxImageDimension2D` | `8192 × 8192` |
| **Max In-Flight Frames** | Multi-buffered (`maxInFlight`) | Multi-buffered (`maxInFlight`) | Multi-buffered (`maxInFlight`) | `1` |
| **Custom WGSL AOT Format** | `MTLLib` bytecode or MSL 3.0 | HLSL SM 5.1 (compiled via `d3dcompiler_47.dll`) | SPIR-V 1.6 bytecode | `WithSoftware` Go fn |

---

## Architecture Deep Dive by Backend

:::tabs{group="gpu-backend" label="GPU & CPU Backend Architectures"}
::tab{label="Metal 3.0+ (macOS)" value="metal" badge="TBDR / UMA"}
- **TBDR Tile-SRAM Memoryless Layers:** On Apple Silicon (unified memory), isolated layers (`Opacity`, `Isolate(blend)`, masks) without blur up to depth **4** (`DefaultMaxMemorylessDepth = 4`) lower to `MTLStorageModeMemoryless` attachments. Pixel data never leaves on-chip tile SRAM — zero main-memory read/write traffic during layer push and pop.
- **Zero-Copy UMA Uploads:** On unified-memory Macs, atlas and image uploads default to `MTLStorageModeShared` (`texReplaceRegion`) for initial writes. When updating an already-sampled atlas page in flight, Etch automatically promotes the update to a FIFO GPU blit staging copy so the CPU never stalls on `waitAllInFlight()`. (Force staged blits unconditionally for diagnostics with `ETCH_METAL_STAGED_BLIT=1`.)
- **Presentation & Live Resize:** Steady-state frames fetch drawables asynchronously off the UI thread. During live window resize or layer reconfiguration, Metal temporarily enables `presentsWithTransaction` so content stays locked to the macOS window frame with zero rubber-banding.
- **Residency Sets:** On macOS 15+, Metal tracks persistent buffers, atlases, images, and external textures via `MTLResidencySet` to minimize per-encoder `useResource` overhead.
::
::tab{label="Direct3D 12 (Windows)" value="d3d12" badge="IMR + DComp"}
- **IMR 2 MiB L2 Scratch Atlas:** Desktop Windows GPUs are immediate-mode renderers (IMRs) without tile-memoryless attachments. Etch allocates a reusable `2048 × 2048` scratch atlas capped at **2 MiB** (`DefaultIMRScratchBudgetBytes = 2 << 20`) so transient layer targets stay hot inside the GPU's L2 cache.
- **Per-Group Overflow & Nested Isolation:** If a layer exceeds the 2 MiB L2 budget, exceeds `2048 × 2048`, or is nested inside another non-memoryless scratch layer, RDG automatically assigns a dedicated **scissored per-group render target** (`UseScissoredPerGroup`) to avoid ScratchRT read/write feedback hazards.
- **DirectComposition (`dcomp.dll`):** Frameless and transparent windows present through `IDCompositionDevice` (`DCompositionCreateDevice2`) with premultiplied alpha so shadows, rounded window corners, and OS acrylic/Mica composite seamlessly.
- **Dirty-Rect Present:** When partial damage is active, D3D12 submits exact physical pixel dirty rectangles to `IDXGISwapChain1::Present1` (`DXGI_PRESENT_PARAMETERS.PDirtyRects`), cutting desktop compositor copy bandwidth.
- **Calibration Env Vars:** `ETCH_D3D12_ROV=1` enables experimental Rasterizer Ordered Views (disabled by default); `ETCH_D3D12_SCISSORED_PER_GROUP=1` forces per-group render targets instead of L2 scratch packing.
::
::tab{label="Vulkan 1.3 (Linux)" value="vulkan" badge="IMR / TBDR"}
- **Modern Core Path:** Built directly on Vulkan 1.3 **Dynamic Rendering** (no legacy `VkRenderPass`/`VkFramebuffer` combinatorial churn) and **`VK_KHR_synchronization2`** (`vkCmdPipelineBarrier2`, `vkQueueSubmit2`).
- **Adaptive TBDR vs. IMR Lowering:** If the device exposes both `VK_MEMORY_PROPERTY_LAZILY_ALLOCATED_BIT` and **`VK_KHR_dynamic_rendering_local_read`** (plus input-attachment support on the swapchain or offscreen target), Vulkan automatically switches to `RDGLowerTBDRMemoryless` using local read (`UseLocalRead: true`) for zero-DRAM-bandwidth layer composition. Desktop IMR GPUs (RADV, NVIDIA, Intel) use the `2 MiB` IMR L2 scratch atlas path.
- **Sub-Allocated Memory Pool:** Textures up to `vkImagePoolMaxSuballoc` are sub-allocated from pooled `VkDeviceMemory` blocks (`vkImagePool`) to avoid hitting driver allocation count limits.
::
::tab{label="Software Rasterizer" value="software" badge="Deterministic CPU"}
- Pure-Go CPU implementation supporting the full feature set: analytic rounded/squircle/bevel SDFs, quadratic/cubic vector curves, Oklab/sRGB gradients, all 21 `BlendMode`s, Gaussian & progressive blur, YCbCr NV12/I420 conversion, and `WithSoftware` custom shaders.
- Primary role: deterministic pixel oracle for [`ui/uitest`](../tooling-and-testing/testing-with-uitest.md) headless visual tests and fallback rendering when no GPU driver is available.
::
:::

---

## Render Dependency Graph (RDG) Compiler

Every frame, `RDGCompiler.Compile` lowers the retained `GPUScene` into a linear `RDGPlan` with **zero steady-state heap allocations**:

```mermaid
flowchart TD
    SCENE["GPUScene<br/>(Items, Spans, LayerOps)"] --> MODE{"Backend Caps?"}
    MODE -->|"Metal UMA or<br/>Vulkan LazilyAllocated + LocalRead"| TBDR["RDGLowerTBDRMemoryless<br/>(Tile-SRAM depth ≤ 4)"]
    MODE -->|"D3D12 / Desktop Vulkan IMR"| IMR["RDGLowerIMRL2Scratch<br/>(2 MiB L2 Scratch Atlas +<br/>Per-Group RT Overflow)"]
    TBDR --> PASSES["Emit Pass Sequence<br/>(GPUCull, MainRender, LayerPush/Pop,<br/>ComputeROIBlur, Export)"]
    IMR --> PASSES
    PASSES --> COAL["1. coalesceScratchPasses<br/>Batch non-overlapping scratch pre-renders"]
    COAL --> HOIST["2. hoistScratchPrePasses<br/>Hoist top-level scratch renders before<br/>MainRender(mainFB)"]
    HOIST --> EXEC["Backend Executor<br/>(Metal / D3D12 / Vulkan / Software)"]
```

### Key RDG Optimizations

1. **Physical Pixel-Grid Snapping (`clampAndPixels`):** Every offscreen layer and blur ROI is snapped outward to exact physical pixel boundaries (`CopyROI * scale == integer pixel rect`). Offscreen layers composite 1:1 onto the main framebuffer with **zero subpixel shift or shimmer** when an opacity or filter transition finishes and disappears.
2. **Scratch Pass Coalescing (`coalesceScratchPasses`):** When two or more consecutive top-level offscreen layers have **non-overlapping `CopyROI`s** in the IMR scratch atlas, the compiler reorders all their `MainRender(scratch)` passes together before all their `ScratchGroup` composite passes — cutting render-target switches in half.
3. **Scratch Pre-Pass Hoisting (`hoistScratchPrePasses`):** Independent top-level ScratchRT pre-render passes that follow the initial `MainRender(mainFB)` are hoisted *before* `MainRender(mainFB)`. This prevents a costly mid-frame main-framebuffer Store → Load flush on both IMR and TBDR GPUs.
4. **Compute ROI Blur (`RDGPassComputeROIBlur`):** Backdrop blurs and element blur filters never blur the entire window. RDG pads the layer bounds by `ceil(BlurRadius * 3)` DIPs, clamps to the viewport, and dispatches separable compute blur strictly over that tight ROI.

---

## Partial Dirty Rects & Swapchain `BufferAge`

Instead of repainting the entire window when a cursor blinks or a single counter updates, Etch tracks fine-grained damage in `DirtyGrid` (`internal/rt/dirty.go`) and resolves physical scissor passes in `ResolveActiveDirtyRects` (`internal/gfx/gpu/dirty_rects.go`):

1. **4-Rect Disjoint Grid:** `DirtyGrid` inflates each dirty node rect by 1 DIP, clamps to the viewport, and merges rectangles within **16 DIPs** (`dirtyMergePadDIP = 16.0`) into at most **4 disjoint dirty rectangles** (`maxDirtyRects = 4`). If a 5th rect arrives, the minimum-area-waste pair is merged.
2. **`BufferAge` History Ring:** Because swapchains are double- or triple-buffered, the newly acquired backbuffer may be 2 or 3 frames old. `DirtyGrid` maintains a 4-frame history ring (`dirtyRingLen = 4`) and unions the last `BufferAge - 1` frames' damage with current pending damage.
3. **Layer & Blur Expansion:** `ResolveActiveDirtyRects` iteratively expands dirty rects to cover any intersecting `LayerOp` (including `BlurRadius * 3` padding) so partial updates never cut across a blur or composited layer edge.
4. **55% Full-Frame Cutoff:** If the merged physical pixel area of all dirty rects reaches **≥ 55%** of the framebuffer — or if `BufferAge == 0`, `BufferAge > 4`, the window resized, or a non-`ExportOnly` export pass is active — Etch switches cleanly to a single full-frame render to avoid multi-scissor overhead.

---

## CPU vs. GPU Visibility Culling

Etch dynamically switches between **CPU draw-list culling** (`CullCPU`) and **GPU compute culling** (`CullGPU`) per frame based on calibrated hardware thresholds (`internal/gfx/scene/cull.go`):

| Threshold | TBDR (Apple Silicon / `MemorylessStencil`) | IMR (Desktop D3D12 / Vulkan) |
| :--- | :---: | :---: |
| **`PanGPUMinItems`** (active scroll/pan motion) | `256` items | `256` items |
| **`PartialCPUMax`** (`dirtyAreaFrac < 0.99`) | `1,000` est. visible items | `5,000` est. visible items |
| **`FullCPUMax`** (`dirtyAreaFrac >= 0.99`) | `1,000` items | `1,000` items |

**Selection rules:**
1. If active pan/scroll motion is running and `totalItems >= 256` → **`CullGPU`** (keeps scrolling off the CPU critical path).
2. Else if partial damage (`dirtyAreaFrac < 0.99`) and `estVisible <= PartialCPUMax` → **`CullCPU`** (avoids compute dispatch + barrier latency on small edits).
3. Else if full damage and `estVisible < FullCPUMax || totalItems < FullCPUMax` → **`CullCPU`**.
4. Otherwise → **`CullGPU`**.

::callout
+++
type = "note"
title = "Custom Shader Path"
+++
When a frame contains custom shader draws (`KindCustom`), Metal, D3D12, and Vulkan execute on the CPU draw-list path so per-material pipeline switches and custom texture bindings (`Tex0..Tex3`) are emitted deterministically in order.
::

Both culling modes produce two passes per span:
- **Pass A (Opaque Depth Pre-Pass):** Front-to-back opaque rectangular backgrounds write depth to reject overdraw early.
- **Pass B (Unified Draw Pass):** Instanced draws grouped into contiguous PSO buckets (`DrawBucket`) to minimize pipeline state switches.

---

## Incremental Uploads: Atlases, Scene Pools & Image Cache

Etch avoids re-uploading unchanged GPU data on every frame via three incremental trackers:

1. **Paged Atlas Sync (`AtlasSync` / `PagedAtlas`):** Manages three paged atlases — `AtlasMask` (alpha glyphs), `AtlasShape`, and `AtlasColor` (color emoji/glyphs). Each `PagedAtlas` starts at `InitialSize = 256` px, grows pages up to `MaxPageSize = 1024` px, defaults to `MaxPages = 16`, and enforces a hard upper bound of **`MaxPages = 64`** pages so GPU texture tables stay fixed-size across backends. Only dirty sub-rectangles reported by `Page.Changes` are uploaded via staged copies, with zero steady-state allocations.
2. **Scene Pool Delta Tracker (`SceneUploadTracker`):** Tracks per-in-flight-slot upload epochs across three fast paths:
   - **`SceneUploadPatchOnly`:** Uploads only patched transform/color/opacity slots changed by L1 animations or hover leasing — zero base-pool re-upload!
   - **`SceneUploadDelta`:** Uploads only dirty `ItemRanges`, `BoundRanges`, and `GlyphRanges` after localized scope edits.
   - **`SceneUploadFull`:** Triggered only on initial upload, buffer growth, or session reset.
3. **128 MiB LRU `ImageCache`:** Tracks decoded `UploadImage` / `AsyncImage` textures under a **128 MiB** (`DefaultImageCacheBudget`) LRU byte budget and a hard **65,535** `uint16` slot cap, with O(1) LRU promotion, explicit pinning, and a lock-free `EvictEpoch` counter so GPU backends skip dead-texture sweeps completely in steady state.

---

## 60 / 120 / 240 Hz Frame-Budget Triage Matrix

Keep total frame time strictly below your display refresh budget:

| Refresh Rate | Total Frame Budget | Recommended CPU (`input` + `animate` + `build` + `layout` + `compile`) | Recommended GPU Encode + Present |
| :---: | :---: | :---: | :---: |
| **60 Hz** | `16.67 ms` | `< 8 ms` | `< 6 ms` |
| **120 Hz** | `8.33 ms` | `< 4 ms` | `< 3 ms` |
| **240 Hz** | `4.17 ms` | `< 2 ms` | `< 1.5 ms` |

When frames breach budget, inspect the 9 probe phases reported by `go tool etch ctl` and `go tool etch trace`:

| Probe Phase Field | What It Measures | Common Root Causes | Diagnostic Commands & Fixes |
| :--- | :--- | :--- | :--- |
| `phase.input_ms` | Hit-testing (`HitIndex`), pointer/key routing, L2 event handlers | Heavy synchronous I/O, JSON decoding, or `View.Focus(key)` O(N) scans inside input handlers | Offload work to `ui.Task` / goroutines; replace `View.Focus(key)` with O(1) `Ref.Focus()`. |
| `phase.animate_ms` | L1 `ChannelBank` spring/transition ticking & patch emission | Rarely hot; spikes only with thousands of concurrent active channels or heavy `OnSettle` callbacks | Check `active_channels` in `go tool etch ctl`; avoid creating new spring channels for offscreen items. |
| `phase.build_ms` | L2 Go builder execution & scope reconciliation | `root_rebuild: true` from root-level `State.Get(c)`, `win.Invalidate()`, `win.Update(...)`, `c.Env()` churn, or `ui.AnimateFloat` driving L2 rebuilds | Run `go tool etch ctl callsites on`, `go tool etch ctl scopes`, and `go tool etch ctl jank bundle 3`. Push reads into leaf `ui.Scope`s; replace `win.Update` with `view.Post` + scoped `ui.State`. |
| `phase.layout_ms` | Flex/grid measurement, text shaping, virtualization | Missing `RelayoutBoundary()`, `layout_cycle` (un-guarded `State.Set` in `OnLayout`), unvirtualized long text, or O(N) non-uniform `ui.Viewport` | Check `go tool etch ctl warnings` for `layout_cycle`. For large text buffers, use `ui.TextSource` / `text.DocLayout` (`kit/edit` automatically switches to `ui.TextSource` at `>= 4096` UTF-16 code units and `text.DocLayout` at `>= 16 KB`). Use `ui.For` for variable-height lists or `UniformViewportSource` for fixed-height `ui.Viewport`. |
| `phase.compile_ms` | L1 scene delta packing + `RDGCompiler.Compile` | Excessive nested isolated layers, `full_damage` (>55% viewport dirty), or high primitive counts | Keep `Isolate` nesting shallow (`<= 4`), avoid full-window opacity layers, inspect `DamageRects` / `FullDamage`. |
| `phase.render_ms` | Combined L0 render submission wrapper | Sum of resource sync (`AtlasSync`, `ImageCache`, pool uploads) + `gpu_encode_ms` | Compare against `gpu_encode_ms` and `UploadedBytes` / `StagedCopies` to isolate upload stalls vs. draw encoding. |
| `phase.gpu_encode_ms` | GPU command-buffer recording & pipeline/upload encoding | Per-frame `UploadImage` (LRU thrash > `128 MiB`), `PagedAtlas` page churn (`InitialSize=256`, `MaxPageSize=1024`, default `MaxPages=16`, hard cap `64`), `scratch_rt_bytes > 2 MiB` on IMR, nested `Isolate > 4` on TBDR, wide `BackdropBlur` (`blur_passes`), or inline `WithSoftware` closures compiling PSOs every frame | Check `UploadedBytes`, `StagedCopies`, `blur_passes`, `scratch_rt_bytes`, `memoryless_depth`, and `CustomDraws`. Shrink `BackdropBlur` bounds, cache images/SVGs, and use package-level `WithSoftware` functions. |
| `phase.gpu_present_ms` | Swapchain drawable acquisition & present wait | GPU-bound previous frame (overdraw, huge blur ROI), `presentsWithTransaction` during live resize, or VSync backpressure | Inspect `DamageRects` / `FullDamage`, `Draws`, and `Instances`; capture a Perfetto trace (`go tool etch trace export`) to see GPU vs. CPU overlap. |
| `phase.access_ms` | Accessibility tree diffing & OS assistive bridge updates | Frequent structural rebuilds of very large accessible trees (thousands of unvirtualized rows) | Virtualize lists with `ui.For` / `ui.Viewport` so only visible rows enter the live accessibility tree. |

---

## `ChannelBank` vs. `ui.State` vs. `ui.AnimateFloat` & Hard Runtime Limits

Choosing the right reactive primitive determines whether an animation costs **0 Go allocations** (`SceneUploadPatchOnly`) or forces an L2 scope rebuild every frame:

| Primitive | Execution Tier | Rebuilds Go Scope? | GPU Upload Path | Best For |
| :--- | :---: | :---: | :--- | :--- |
| **`ChannelBank` (`ui.Spring`, `ui.Transition`, `ui.Tween`, `ui.Pulse`, `Handle.Interactive`, `Handle.LayoutTransition`)** | **L1** | **No** (0 builder / layout work) | `SceneUploadPatchOnly` | All continuous visual motion: translate, scale, rotate, opacity, hover/press color & border fills, FLIP layout transitions, scroll physics. |
| **`ui.State[T]` (`ui.NewState` / `ui.UseState`)** | **L2** | **Yes** (dirty reading `ui.Scope`s only) | `SceneUploadDelta` | Discrete UI state changes: selection, open/closed toggles, text content, list mutations, theme/route changes. |
| **`ui.AnimateFloat`** | **L1 → L2** | **Yes** (rebuilds reading scope every frame while moving!) | `SceneUploadDelta` | Rare cases where an animated scalar **must** drive layout geometry (e.g., animated flex weight, grid track, or formatted counter text). Prefer `ui.Spring` + `Bind*` whenever possible. |

### Hard Runtime Limits & Complexity Guarantees

::callout
+++
type = "important"
title = "Verified Engine Limits"
+++
- **Per-scope reactive expression scratch caps (`ui/view.go`):** Each `ui.Scope` packs reactive expression handles into fixed bitfields — at most **511** reactive color expressions (`2^9 - 1`) and **1,023** reactive float expressions (`2^10 - 1`) per scope. Expressions created beyond the per-scope cap silently degrade to their static instantaneous value. Split massive dashboards into smaller `ui.Scope`s rather than binding >500 reactive channels inside a single scope.
- **Live frame `dt` clamping (`ui/view.go`):** Live surface frame deltas are clamped to **`[1ms, 33ms]`** (`time.Millisecond` .. `33*time.Millisecond`). Springs and transitions never explode or tunnel after an OS sleep, tab switch, or debugger pause.
- **Focus lookup complexity (`ui/focus.go`):** `(*ui.View).Focus(key)` performs an **O(N)** linear scan over the entire live node arena to resolve `NodeKey`. For focus-heavy lists or hot shortcuts, bind a `ui.Ref` and call **`(*ui.Ref).Focus()`**, which resolves in **O(1)** directly from the cached `NodeID` (on the UI thread).
::

---

## End-to-End Profiling Loop (`etch ctl` + `etch trace`)

When hunting a 120 Hz jank spike (`> 8.33 ms`), run this five-step closed loop:

```bash [profile_loop.sh]
# 1. Run your app with live reload + probe server enabled
go tool etch dev --live

# 2. Arm a one-shot trigger to capture diagnostics on the first 120 Hz budget breach
go tool etch ctl when 'total_ms > 8.33ms' --once \
  --do 'capture snap' \
  --do 'jank bundle 3' \
  --do 'screenshot -o jank.png' \
  --wait 30s

# 3. Record an interactive trace while reproducing the slow interaction
go tool etch ctl callsites on
go tool etch ctl trace start
# ... scroll, type, or resize in the running window ...
go tool etch ctl trace stop -o trace.json

# 4. Export to Perfetto JSON and open in https://ui.perfetto.dev
go tool etch trace export trace.json -o trace.perfetto.json

# 5. Lock in a deterministic ui/uitest regression test from the exact recorded flow
go tool etch trace gen-test trace.json -o perf_replay_test.go --pkg myapp_test --name replayJankFlow
```

Inspect `jank bundle` and `trace.perfetto.json` alongside the Frame-Budget Triage Matrix above to pinpoint whether time went into `phase.build_ms` (`root_rebuild: true`), `phase.layout_ms`, `phase.gpu_encode_ms`, or `phase.gpu_present_ms`.

---

## GPU Device-Loss & Software Fallback State Machine

Etch's L1 surface (`internal/rt/surface.go` + `internal/rt/renderer.go`) automatically handles GPU driver resets, display switches, and missing/broken GPU drivers without crashing your application.

### Startup Backend Selection Order

| Target OS | Automatic Backend Order (`pref = "auto"`) |
| :--- | :--- |
| **macOS (`darwin`)** | `Metal` → `Vulkan` → `Software` |
| **Windows (`windows`)** | `Direct3D 12` → `Software` |
| **Linux (`linux`)** | `Vulkan` → `Software` |

::callout
+++
type = "note"
title = "No Runtime ETCH_BACKEND / ETCH_SOFTWARE Env Var"
+++
Production desktop apps always use the OS-native backend order above; there is **no** runtime environment variable to force Software rendering on desktop windows. Explicit backend selection exists only for headless tests (`uitest.BackendSoftware` / `uitest.BackendNoop`) and probe screenshots (`go tool etch ctl screenshot --backend`).
::

### Runtime Recovery & Fallback Flow

```mermaid
stateDiagram-v2
    [*] --> StartupGPU: darwin Metal->Vulkan | windows D3D12 | linux Vulkan
    StartupGPU --> ActiveGPU: Init OK
    StartupGPU --> PermanentSoftware: All GPU backends failed

    ActiveGPU --> ActiveGPU: Frame OK (firstPresented = true)
    ActiveGPU --> PermanentSoftware: Non-skipped error BEFORE firstPresented
    ActiveGPU --> SingleGPURetry: ErrDeviceLost (Render / Resize / Present)

    SingleGPURetry --> ActiveGPU: Recreate GPU + FullPoolDirty + Render OK
    SingleGPURetry --> PermanentSoftware: Repeated ErrDeviceLost or GPU recreate failed

    PermanentSoftware --> PermanentSoftware: Software host renderer (CPU blit)
```

- **First-frame safety net:** If the GPU renderer returns a non-skipped error before the surface has presented its very first frame (`!firstPresented`), Etch logs the error, destroys the GPU renderer, and switches that surface permanently to the Software host renderer so users never get stuck on a blank window.
- **Single retry on `ErrDeviceLost`:** During `Render`, `Resize`, or `Present`, `ErrDeviceLost` increments `DeviceLostCount`, marks `FullPoolDirty = true` and full damage, destroys the lost GPU renderer, and attempts **one** fresh GPU host-renderer creation (`recreateHostRendererLocked(false)`).
- **Permanent Software fallback:** If the recreated GPU renderer fails again with `ErrDeviceLost` (or fails to initialize), Etch destroys it and switches the surface permanently to the Software host renderer (`recreateHostRendererLocked(true)`), logging `"etch: falling back to software host renderer after repeated GPU device loss"`.

---

## Logging, Memory Residency & Production Observability

- **Standard library logging (`log.Printf`):** Etch 1.0 does **not** expose a custom logger hook (`SetLogger` or `log/slog` adapter). All internal runtime diagnostics — such as GPU fallback notices (`"etch: ..."`), D3D12 errors (`"d3d12: ..."`), and Vulkan validation messages (`"vulkan validation: ..."`) — write to Go's standard `log` package. Call `log.SetOutput(yourLogWriter)` **before** `etch.App.Run()` so production logs capture engine warnings and device-loss transitions.
- **Memory pressure (`etch.App.OnMemoryWarning`):** Register a handler with `etch.App.OnMemoryWarning(func() { ... })` to release application-level caches on OS low-memory signals. On every OS memory warning, Etch also automatically notifies every open window surface with `ResidencyLowMemory`, allowing backends to trim transient scratch targets and caches.
- **Opt-in loopback diagnostics (`ETCH_PROBE_ADDR`):** When `ETCH_PROBE_ADDR` is unset (the production default), Etch's probe control server starts **zero goroutines** and allocates **0 bytes**. For field troubleshooting or support bundles, launch the binary with a loopback-only address such as `ETCH_PROBE_ADDR=127.0.0.1:0` (or a specific loopback port) and query it locally with `go tool etch ctl`.

---

## Measuring Performance (`FrameStats` & DevTools)

Every rendered frame records allocation-free telemetry (`gpu.FrameStats`), inspectable live via [`go tool etch dev`](../tooling-and-testing/live-mode-and-devtools.md) DevTools and `go tool etch ctl`:

| Metric | Meaning |
| :--- | :--- |
| `Draws` / `Instances` | Total GPU draw calls and rendered primitive/glyph instances. |
| `UploadedBytes` / `StagedCopies` | Bytes and copy commands uploaded this frame (should approach `0` during L1 motion or steady state). |
| `DamageRects` / `FullDamage` | Active partial dirty rect count vs. full-frame fallback. |
| `BlurPasses` / `CustomDraws` | Compute ROI blur dispatches and custom WGSL shader draws. |
| `CompileNS` / `EncodeNS` / `PresentNS` | CPU time spent in RDG compile, GPU command encoding, and swapchain present. |

---

## Practical Guide: Writing High-FPS Etch UIs

Follow these rules to stay on Etch's zero-rebuild, partial-damage, memoryless/L2-hot fast paths:

1. **Isolate dynamic regions with `ui.Scope`:** Wrap ticking clocks, progress bars, or live counters in small `ui.Scope` boundaries so edits dirty a tiny rectangle (staying well under the 55% partial-damage threshold and triggering `SceneUploadDelta` instead of full rebuilds).
2. **Animate at L1, not L2:** Use [`ui.Spring` / `ui.Transition`](../motion-and-kit/motion.md) (`BindTranslate`, `BindScale`, `BindOpacity`), [`Handle.Interactive`](../core/styling-and-chrome.md) (zero-idle-cost hover leasing), and [`Handle.LayoutTransition`](../motion-and-kit/presence-and-flip.md) (FLIP) instead of mutating `ui.State` on a 60/120 Hz timer. L1 motion runs on `SceneUploadPatchOnly` with zero Go builder or layout execution.
3. **Use `Ref.RequestDraw()` for live canvases:** For charts, waveforms, or video overlays inside [`Handle.Draw`](./canvas-images-and-svg.md), call `canvasRef.RequestDraw()` to re-emit only that node's retained segment without running layout.
4. **Keep isolated layer nesting shallow (≤ 4) and compact:**
   - Prefer `Canvas.PushOpacity` over `Canvas.PushLayer` when drawn shapes don't overlap.
   - On Metal/Vulkan TBDR, keeping nested `Isolate` / group-opacity layers ≤ 4 keeps every layer inside zero-bandwidth tile SRAM.
   - On D3D12/Vulkan IMR, keeping total top-level offscreen layer pixel area under **2 MiB** (`~512k` physical pixels) keeps all scratch layers inside the L2-hot atlas and enables RDG scratch coalescing & hoisting.
5. **Scope `BackdropBlur` tightly:** Blur cost scales linearly with blurred ROI pixel area (`bounds + 3 * BlurRadius`). Avoid putting large `BackdropBlur` radii on full-window containers that change every frame.
6. **Parse SVGs and upload images once:** Call `svg.MustParse` / `svg.MustParseBasic` at init time (or cache by path), and use `ui.AsyncImage` or [`ui.Use`](../core/views-scopes-and-state.md) with a `Dispose()`/`Close()` cleanup method for `UploadImage` — never re-parse SVGs or re-upload bitmaps inside a builder body.
7. **Reuse [`gpu.ShaderAsset`](./shaders-wgsl-aot.md) directly:** Pass generated `gpu.ShaderAsset` variables (and package-level functions to `WithSoftware`) straight into `ui.Shader`, `ui.MaterialShader`, or `Canvas.DrawShader` so `View`'s internal cache hits in O(1) with zero duplicate pipeline compilations.

---

## See Also

- [Architecture Overview](../getting-started/architecture.md) — L0/L1/L2/L3 pipeline diagram and data flow.
- [Views, Scopes & State](../core/views-scopes-and-state.md) — fine-grained `ui.Scope` invalidation and reconciliation.
- [Motion & Springs](../motion-and-kit/motion.md) — zero-L2-rebuild L1 `ChannelBank` animation.
- [Live Mode & DevTools](../tooling-and-testing/live-mode-and-devtools.md) — inspecting live `FrameStats`, dirty rects, and RDG passes.
- [`etch ctl` Automation & Probing](../tooling-and-testing/ctl-automation-and-probing.md) — querying frame telemetry and profiling from the CLI.
- [API Reference: `etch` & `ui`](../../reference/etch-and-ui-api.md) and [`gfx/gpu`](../../reference/gfx-sys-native-api.md) — frame telemetry (`DevView`) and GPU handle types.
