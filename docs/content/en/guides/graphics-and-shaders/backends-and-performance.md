+++
title = "GPU Backends and Performance"
nav_title = "Backends and Performance"
description = "Performance handbook: Metal, Direct3D 12, Vulkan 1.3, and Software architectures; RDG lowering and culling; 60/120/240 Hz frame-budget triage; ChannelBank limits; profiling; and GPU device-loss recovery."
badge = "L0"
+++

# GPU Backends and Performance

Etch's rendering pipeline :badge[L0]{variant="important"} :badge[L1]{variant="tip"} targets **sustained 120 Hz (8.33 ms)** UI responsiveness with **zero steady-state heap allocations per frame**.

::callout{type="note" title="Internal scope"}
RDG, `Caps`, `DirtyGrid`, `AtlasSync`, `PagedAtlas`, and `SceneUploadTracker` are engine internals (`internal/*`), documented so you can predict GPU costs and diagnose bottlenecks via DevTools and [`go tool etch ctl`](../tooling-and-testing/ctl-automation-and-probing.md).
::

## Backend Capability Matrix

| Capability | Metal 3.0+ (macOS) | Direct3D 12 (Windows) | Vulkan 1.3 (Linux) | Software (CPU) |
| :--- | :--- | :--- | :--- | :--- |
| **GPU Architecture** | TBDR (UMA) / IMR (Intel) | IMR | IMR or TBDR | Deterministic CPU |
| **RDG Layer Lowering** | `TBDRMemoryless` (UMA, depth ≤ 4) | `IMRL2Scratch` (2 MiB + overflow) | `TBDRMemoryless` if `LazilyAllocated` + `LocalRead`; else `IMRL2Scratch` | CPU target stack |
| **Unified Memory** | `hasUnifiedMemory` | `isUMA` | `unifiedMemory` | `true` |
| **Partial Damage** | `true` (`BufferAge`) | `true` (`Present1` dirty rects) | `true` (swapchain image age) | `false` |
| **Memoryless Stencil/Depth** | `true` | `false` | Conditional (`hasLazilyAllocated`) | `false` |
| **Compute ROI Blur** | `true` | `true` | `true` | CPU ROI |
| **Compositor / Vibrancy** | `CAMetalLayer` + AppKit | `DirectComposition` (`dcomp.dll`) | Wayland (`wlx` / `xdg-shell`) | Offscreen / blit |
| **Wide Gamut** | Yes | Yes | Standard | `false` |
| **Residency** | `MTLResidencySet` (macOS 15+) | Descriptor heaps | Sub-allocated `vkImagePool` | N/A |
| **Max Texture Size** | `16384²` | `16384²` | `maxImageDimension2D` | `8192²` |
| **WGSL AOT Format** | `MTLLib` / MSL 3.0 | HLSL SM 5.1 (`d3dcompiler_47.dll`) | SPIR-V 1.6 | `WithSoftware` Go fn |

### Backend Internals

:::tabs{group="gpu-backend" label="GPU and CPU Backend Architectures"}
::tab{label="Metal 3.0+" value="metal" badge="TBDR / UMA"}
- **Memoryless tile-SRAM layers:** Isolated layers (`Opacity`, `Isolate(blend)`, masks) without blur up to depth **4** (`DefaultMaxMemorylessDepth`) lower to `MTLStorageModeMemoryless` — zero DRAM traffic.
- **UMA uploads:** Default to `MTLStorageModeShared` (`texReplaceRegion`). Updating an in-flight sampled atlas page auto-promotes to a FIFO blit staging copy (force unconditionally with `ETCH_METAL_STAGED_BLIT=1`).
- **Live resize:** Steady state acquires drawables asynchronously off the UI thread; live resize enables `presentsWithTransaction` to prevent rubber-banding.
- **Residency:** macOS 15+ tracks buffers, atlases, images, and external textures via `MTLResidencySet`.
::
::tab{label="Direct3D 12" value="d3d12" badge="IMR + DComp"}
- **2 MiB L2 scratch atlas:** Reusable `2048 × 2048` atlas capped at `DefaultIMRScratchBudgetBytes = 2 << 20` keeps transient layers hot in L2.
- **Per-group overflow:** Layers exceeding 2 MiB, `2048 × 2048`, or nested inside another scratch layer use scissored per-group RTs (`UseScissoredPerGroup`).
- **DirectComposition:** Frameless/transparent windows present via `IDCompositionDevice` with premultiplied alpha.
- **Dirty-rect present:** Submits physical damage rects to `IDXGISwapChain1::Present1`.
- **Diagnostics:** `ETCH_D3D12_ROV=1` (experimental ROV, default off); `ETCH_D3D12_SCISSORED_PER_GROUP=1` (forces per-group RTs).
::
::tab{label="Vulkan 1.3" value="vulkan" badge="IMR / TBDR"}
- **Dynamic rendering:** Uses Vulkan 1.3 dynamic rendering + `VK_KHR_synchronization2` (`vkCmdPipelineBarrier2`, `vkQueueSubmit2`).
- **Adaptive lowering:** Switches to `RDGLowerTBDRMemoryless` (`UseLocalRead: true`) when `LAZILY_ALLOCATED` + `VK_KHR_dynamic_rendering_local_read` are exposed; desktop IMRs use the 2 MiB L2 scratch atlas.
- **Sub-allocation:** Textures ≤ `vkImagePoolMaxSuballoc` share pooled `VkDeviceMemory` blocks.
::
::tab{label="Software" value="software" badge="CPU Oracle"}
- Full pure-Go parity: SDF corners/squircles/bevels, quadratic/cubic curves, Oklab/sRGB gradients, all 21 `BlendMode`s, Gaussian/progressive blur, NV12/I420 conversion, and `WithSoftware` shaders.
- Primary role: deterministic pixel oracle for [`ui/uitest`](../tooling-and-testing/testing-with-uitest.md) and no-GPU fallback.
::
:::

## RDG Compiler and Frame Budget

`RDGCompiler.Compile` lowers `GPUScene` into a linear `RDGPlan` with zero steady-state allocations:

::blueprint
+++
label = "RDG compiler pipeline: GPUScene lowers via TBDR memoryless or IMR 2 MiB L2 scratch paths, snaps ROIs to physical pixels, coalesces non-overlapping scratch passes, hoists pre-passes, and executes on the backend"
grid = [58, 16]
parts = [
  { id = "scene", at = [0.5, 6], size = [9, 4], label = "GPUScene", note = "retained ops", fill = "grid" },
  { id = "tbdr", at = [13.5, 2], size = [12, 3.5], label = "TBDR Memoryless", note = "depth ≤ 4 · tile SRAM", accent = true },
  { id = "imr", at = [13.5, 10.5], size = [12, 3.5], label = "IMR L2 Scratch", note = "2 MiB · 2048² cap" },
  { id = "coal", at = [30, 6], size = [12.5, 4], label = "Coalesce and Hoist", note = "snap ROI · merge passes" },
  { id = "exec", at = [47, 6], size = [10, 4], label = "Executor", note = "GPU cmd buffer", fill = "solid" },
]
wires = [
  { from = "scene.e", to = "tbdr.w", style = "signal" },
  { from = "scene.e", to = "imr.w", style = "signal" },
  { from = "tbdr.e", to = "coal.w", style = "signal" },
  { from = "imr.e", to = "coal.w", style = "signal" },
  { from = "coal.e", to = "exec.w", style = "signal" },
]
notes = [
  { to = "coal", at = [30, 1.8], text = "Hoisting prevents mid-frame Store/Load" },
  { to = "imr", at = [13.5, 15.2], text = "Overflow → per-group scissored RT" },
]
+++
::

Key passes:
1. **Pixel-grid snapping (`clampAndPixels`):** Rounds layer and blur ROIs outward to integer physical pixels — zero shimmer when opacity/filter transitions settle.
2. **Scratch coalescing (`coalesceScratchPasses`):** Groups consecutive top-level non-overlapping scratch renders before compositing, halving RT switches.
3. **Pre-pass hoisting (`hoistScratchPrePasses`):** Moves independent top-level ScratchRT passes ahead of `MainRender(mainFB)` to avoid mid-frame main-FB Store → Load flushes.
4. **Compute ROI blur (`RDGPassComputeROIBlur`):** Pads blur bounds by `ceil(BlurRadius * 3)` DIPs, clamps to viewport, and blurs only that tight ROI.

### 120 Hz Frame Budget and Damage-Rect Pipeline

::blueprint
+++
label = "120 Hz (8.33 ms) frame budget timeline showing CPU phases (< 4 ms), GPU encode + present (< 3 ms), and headroom, alongside partial damage cutoff (< 55%)"
grid = [58, 17]
parts = [
  { kind = "label", at = [0.5, 3], size = [7, 2], label = "CPU" },
  { kind = "label", at = [0.5, 6.2], size = [7, 2], label = "GPU" },
  { kind = "label", at = [0.5, 10.2], size = [7, 2], label = "Damage" },
  { id = "in", kind = "bar", at = [8.5, 3], size = [3.5, 2], label = "input" },
  { id = "an", kind = "bar", at = [12.3, 3], size = [3.5, 2], label = "anim", accent = true },
  { id = "bd", kind = "bar", at = [16.1, 3], size = [5.5, 2], label = "build" },
  { id = "ly", kind = "bar", at = [21.9, 3], size = [5.5, 2], label = "layout" },
  { id = "cp", kind = "bar", at = [27.7, 3], size = [4.5, 2], label = "compile" },
  { id = "en", kind = "bar", at = [28, 6.2], size = [9, 2], label = "gpu_encode", fill = "solid" },
  { id = "pr", kind = "bar", at = [37.4, 6.2], size = [8, 2], label = "gpu_present", fill = "solid" },
  { id = "hr", kind = "region", at = [46.2, 3], size = [10, 5.2], label = "headroom" },
  { id = "dm", kind = "bar", at = [8.5, 10.2], size = [26, 2], label = "partial: ≤ 4 merged rects (< 55% area)", accent = true },
  { id = "fl", kind = "bar", at = [35, 10.2], size = [21.2, 2], label = "≥ 55% / resize / age>4 → full frame", fill = "hatch" },
]
dims = [
  { from = [8.5, 2.2], to = [32.2, 2.2], label = "CPU < 4 ms", offset = -0.3 },
  { from = [28, 8.2], to = [45.4, 8.2], label = "GPU < 3 ms", offset = 0.6 },
  { from = [8.5, 12.6], to = [56.2, 12.6], label = "8.33 ms total budget @ 120 Hz", offset = 1.6, accent = true },
]
+++
::

### Partial Dirty Rects (`DirtyGrid`)

- **4-rect disjoint grid:** Inflates dirty rects by 1 DIP, clamps to viewport, merges rects within `dirtyMergePadDIP = 16.0` DIPs into at most `maxDirtyRects = 4` disjoint rects (merging minimum-area-waste pair on overflow).
- **`BufferAge` history ring:** Keeps `dirtyRingLen = 4` frames and unions the last `BufferAge - 1` frames with current damage.
- **Layer/blur expansion:** Iteratively expands dirty rects to cover intersecting `LayerOp`s (`BlurRadius * 3` pad).
- ****55% full-frame cutoff**:** Switches to full-frame render if merged damage reaches ≥ 55% of framebuffer area, `BufferAge == 0`, `BufferAge > 4`, resize occurred, or a non-`ExportOnly` export pass is active.

## Visibility Culling and Incremental Uploads

Etch picks `CullCPU` vs. `CullGPU` per frame (`internal/gfx/scene/cull.go`):

| Threshold | TBDR (Apple Silicon) | IMR (D3D12 / Vulkan) |
| :--- | :---: | :---: |
| `PanGPUMinItems` (active scroll/pan) | `256` | `256` |
| `PartialCPUMax` (`dirtyAreaFrac < 0.99`) | `1,000` | `5,000` |
| `FullCPUMax` (`dirtyAreaFrac >= 0.99`) | `1,000` | `1,000` |

Rules: active pan with `totalItems >= 256` → `CullGPU`; else partial damage with `estVisible <= PartialCPUMax` → `CullCPU`; else full damage with `estVisible < FullCPUMax || totalItems < FullCPUMax` → `CullCPU`; otherwise → `CullGPU`. Custom shader draws (`KindCustom`) always run on the CPU draw-list path for deterministic PSO/texture ordering. Both modes emit Pass A (front-to-back opaque depth pre-pass) and Pass B (PSO-bucketed instanced draws).

Three incremental trackers minimize uploads:
- **`PagedAtlas` (`AtlasSync`):** `AtlasMask`, `AtlasShape`, `AtlasColor`. Starts at `256` px, grows to `MaxPageSize = 1024`, default `MaxPages = 16`, hard cap `64`. Uploads only dirty `Page.Changes` sub-rects.
- **`SceneUploadTracker`:** `SceneUploadPatchOnly` (L1 animated slots only), `SceneUploadDelta` (dirty `ItemRanges`/`BoundRanges`/`GlyphRanges`), `SceneUploadFull` (init/growth/reset).
- **`ImageCache`:** **128 MiB** LRU (`DefaultImageCacheBudget`), hard cap **65,535** `uint16` slots, lock-free `EvictEpoch`.

## Frame-Budget Triage

| Refresh | Total Budget | CPU Target | GPU Target |
| :---: | :---: | :---: | :---: |
| **60 Hz** | `16.67 ms` | `< 8 ms` | `< 6 ms` |
| **120 Hz** | `8.33 ms` | `< 4 ms` | `< 3 ms` |
| **240 Hz** | `4.17 ms` | `< 2 ms` | `< 1.5 ms` |

| Phase Field | Measures | Root Causes and Fixes |
| :--- | :--- | :--- |
| `phase.input_ms` | Hit-test, routing, L2 handlers | Sync I/O or heavy work inside event handlers. Move I/O to `ui.Task`; target nodes directly via O(1) `Ref.Focus()`. |
| `phase.animate_ms` | `ChannelBank` tick and patch | Thousands of active channels or heavy `OnSettle`. Inspect `active_channels`. |
| `phase.build_ms` | L2 builders and reconciliation | `root_rebuild: true` from root `State.Get`, `win.Update`, `Env()` churn, heavy-scope `Channel.Observe(c)`, or `WakeAfter` loops. Check `etch ctl status`/`perf` (`warnings_count`, `warning_codes`) and run `etch ctl callsites on`, `scopes`, `jank bundle 3`. |
| `phase.layout_ms` | Flex/grid, shaping, virtualization | `layout_cycle`, unvirtualized text/lists, or oversized dirty scopes. Check `etch ctl warnings`; use `TextSource` / `DocLayout` / `ui.For` / `ui.ForN` (`ForOpts{UniformExtent: ...}`). |
| `phase.compile_ms` | Delta packing + `RDGCompiler` | Deep `Isolate` nesting (`> 4`), `full_damage` (> 55%), high item count. |
| `phase.render_ms` | Resource sync + `gpu_encode_ms` | Compare to `gpu_encode_ms` and `UploadedBytes` / `StagedCopies`. |
| `phase.gpu_encode_ms` | Command recording and uploads | LRU thrash (> 128 MiB), atlas churn, `scratch_rt_bytes > 2 MiB`, wide `BackdropFilters(ui.FilterBlur(...))`, inline `WithSoftware` closures. |
| `phase.gpu_present_ms` | Drawable acquire and present wait | Overdraw, huge blur ROI, live-resize `presentsWithTransaction`, VSync backpressure. Export Perfetto trace. |
| `phase.access_ms` | Accessibility diff and OS bridge | Unvirtualized giant lists. Virtualize with `ui.For` / `ui.ForN`. |

## Reactive Tiers and Engine Limits

| Primitive | Tier | Rebuilds Go? | Upload Path | Best For |
| :--- | :---: | :---: | :--- | :--- |
| `ChannelBank` (`Animate`, `Interactive`, `Presence`, `Spring`, `Transition`, `Tween`, `Bind`, `Mix` incl. `Border`, `ShaderOpts.UniformChannels`) | **L1** | **No** | `SceneUploadPatchOnly` | Continuous motion, hover/press/focus, implicit property and FLIP transitions, animated borders, custom shader uniforms, scroll physics. |
| `ui.State[T]` | **L2** | **Yes** (reading scopes) | `SceneUploadDelta` | Discrete state changes, selection, text, routes. |
| `Channel.Observe(c)` | **L1 → L2** | **Yes** (subscribed leaf scope while active) | `SceneUploadDelta` | Rare animated values driving continuous layout reflow, formatted text, or procedural `Canvas.Draw` — confine to a tiny leaf `ui.Scope`. |

### Automatic L2 Motion Performance Guards

In dev mode (`go tool etch dev --live`) and headless tests (`ui/uitest`), Etch automatically detects accidental 60–144 Hz L2 rebuild loops with **zero production overhead** (gated on active dev diagnostics):

- **`l2_anim_heavy_scope`:** Fires when `Channel.Observe(c)` drives the root scope (`> 20` nodes) or any child scope (`> 32` nodes, or `> 20` nodes taking `> 500 µs`) for `≥ 3` consecutive animated frames. Tiny leaf `ui.Scope`s (`≤ 20` nodes) never false-positive.
- **`frequent_root_rebuild`:** Fires when the root scope (`> 32` nodes) rebuilds `≥ 10` times within `250 ms` without input or resize (catching `State.Set` / `WakeAfter` frame loops).

Both warnings surface immediately across every workflow:
- **Humans (DevTools):** Clickable amber **`Warn N`** badge in the floating Live Status Pill, Workbench header, and Perf subbar jumping to the Warnings section (with exact `callsite`, `scope_id`, node count, and fix suggestion).
- **Agents / CLI (`etch ctl`):** `etch ctl status`, `etch ctl perf`, and `etch ctl summary` all expose `warnings_count`, `warning_codes`, and `top_warning` alongside `etch ctl warnings`.
- **CI (`ui/uitest`):** `tv.AssertNoDevWarnings(t)` fails the test immediately if either warning fires.

::callout{type="important" title="Verified runtime limits"}
- **Per-scope expression caps (`ui/view.go`):** Max **511** reactive color expressions and **1,023** reactive channel expressions per `ui.Scope`. Overflow degrades silently to static values — split dense dashboards into smaller scopes.
- **Frame `dt` clamp (`ui/view.go`):** Clamped to `[1ms, 33ms]` so springs never explode after OS sleep or debugger pauses.
- **Focus lookup and subscriptions (`ui/focus.go`):** `Ref.Focus()` is O(1) (inline on the UI thread, auto-marshaled off-thread), and `Ref.IsFocused(c)` / `IsFocusVisible(c)` / `FocusWithin(c)` subscribe only to that node or subtree's focus state.
::

## Profiling Loop (`etch ctl` + `etch trace`)

```bash [profile_loop.sh]
# 1. Start with live reload + probe server
go tool etch dev --live

# 2. Capture diagnostics on first 120 Hz budget breach
go tool etch ctl when 'total_ms > 8.33ms' --once \
  --do 'capture snap' --do 'jank bundle 3' --do 'screenshot -o jank.png' --wait 30s

# 3. Record interactive trace + builder call sites
go tool etch ctl callsites on
go tool etch ctl trace start
# ... reproduce jank ...
go tool etch ctl trace stop -o trace.json

# 4. Export Perfetto JSON (https://ui.perfetto.dev) & generate regression test
go tool etch trace export trace.json -o trace.perfetto.json
go tool etch trace gen-test trace.json -o perf_replay_test.go --pkg myapp_test --name replayJankFlow
```

## Device-Loss and Backend Fallback

Startup order (`pref = "auto"`): macOS `Metal → Vulkan → Software`; Windows `Direct3D 12 → Software`; Linux `Vulkan → Software`.

::callout{type="note" title="No runtime backend env var"}
There is no `ETCH_BACKEND` / `ETCH_SOFTWARE` env var for desktop windows. Explicit backend selection exists only in headless tests (`uitest.BackendSoftware` / `BackendNoop`) and `etch ctl screenshot --backend`.
::

```mermaid
stateDiagram-v2
    [*] --> StartupGPU
    StartupGPU --> ActiveGPU: Init OK
    StartupGPU --> Software: Init failed
    ActiveGPU --> SingleGPURetry: ErrDeviceLost
    ActiveGPU --> Software: Early error
    SingleGPURetry --> ActiveGPU: Recreate OK
    SingleGPURetry --> Software: Retry failed
```

- **First-frame safety net:** Any non-skipped GPU error before `firstPresented` switches that surface permanently to Software.
- **Single retry:** `ErrDeviceLost` increments `DeviceLostCount`, marks full pool/damage dirty, destroys the lost renderer, and retries GPU creation once. Repeated failure falls back permanently to Software.

## Observability and Production Rules

| Symbol | Signature | Behavior |
| :--- | :--- | :--- |
| `log.SetOutput` | `log.SetOutput(w io.Writer)` | Call before `etch.App.Run()`. No custom logger hook exists; all engine notices write to stdlib `log`. |
| `App.OnMemoryWarning` | `etch.App.OnMemoryWarning(fn func())` | Releases app caches on OS memory pressure; Etch concurrently notifies surfaces with `ResidencyLowMemory`. |
| `ETCH_PROBE_ADDR` | Env var (`127.0.0.1:0`) | Unset by default (0 goroutines, 0 bytes). Enables loopback `etch ctl` probing in production builds. |

Key `gpu.FrameStats` fields: `Draws`/`Instances`, `UploadedBytes`/`StagedCopies` (near `0` during L1 motion), `DamageRects`/`FullDamage`, `BlurPasses`/`CustomDraws`, `CompileNS`/`EncodeNS`/`PresentNS`.

Rules to stay on the fast path:
1. Wrap live regions in tight `ui.Scope`s (keep damage well under 55%).
2. Drive motion at L1 (`Animate` with optional `Props` filter, `Interactive`, `Presence`, `Spring`/`Transition`/`Tween` + `Bind()` / `Mix` / `ShaderOpts.UniformChannels`), not `ui.State` timers or root `Channel.Observe(c)`.
3. Redraw live canvases via `ref.RequestDraw()`.
4. Keep `Isolate` nesting ≤ 4 (TBDR tile SRAM) and top-level IMR scratch area ≤ 2 MiB; prefer `PushOpacity` over `PushLayer`.
5. Keep backdrop blur (`BackdropFilters(ui.FilterBlur(...))` / `ShaderOpts.BackdropBlur`) bounds tight; parse SVGs and upload images once; reuse package-level `WithSoftware` assets.
