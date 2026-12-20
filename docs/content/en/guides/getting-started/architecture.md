+++
title = "Etch 1.0 Architecture"
nav_title = "Architecture"
description = "Deep dive into Etch 1.0's four strictly layered tiers (L3 Kit, L2 Retained Arena UI, L1 ChannelBank & Compositor, L0 GPUScene & RDG Compiler) and zero-CGO platform bindings."
badge = "Deep Dive"
+++

# Etch 1.0 Architecture

Vertically integrated pure-Go desktop UI and GPU runtime :badge[CGO_ENABLED=0]{variant="accent"}. Four strictly layered tiers — :badge[L3]{variant="accent"} → :badge[L2]{variant="info"} → :badge[L1]{variant="tip"} → :badge[L0]{variant="important"} — over a pure-Go platform substrate (`sys`, `native`, `internal/os`, `c0`).

::callout{type="important" title="The Guiding Runtime Invariant"}
Steady-state scrolling, hovering, springing, FLIP transitions, and partial repaints run at display refresh rate with :hl[zero Go UI rebuilds]{color="green"}, :hl[zero per-frame heap allocations]{color="green"}, and :hl[zero GC pointer-scan pressure]{color="green"}.
::

## 1. Semantic Tier DAG

`TestSemanticTierImportDAG` ([`imports_test.go`](https://github.com/ekesti/etch/blob/main/imports_test.go)) enforces strictly downward imports so higher layers never leak into lower ones:

::blueprint
+++
label = "Etch's five-tier architecture stack from Application down to OS bindings. Imports only point down; L3 kit reaches L1 motion, L0 gfx, and OS sys packages directly via public APIs."
grid = [42, 26]
projection = "iso"
origin = [11, 17]
parts = [
  { id = "os", at = [0, 0], size = [9, 7], z = 0, label = "OS · sys/* · native/*", fill = "solid" },
  { id = "l0", at = [0, 0], size = [9, 7], z = 3.2, label = "L0 · gfx/* · gpu/*", fill = "hatch" },
  { id = "l1", at = [0, 0], size = [9, 7], z = 6.4, label = "L1 · motion · internal/rt", accent = true },
  { id = "l2", at = [0, 0], size = [9, 7], z = 9.6, label = "L2 · ui · ui/uitest", fill = "grid" },
  { id = "l3", at = [0, 0], size = [9, 7], z = 12.8, label = "L3 · kit/*", fill = "dots" },
  { id = "app", at = [0, 0], size = [9, 7], z = 16, label = "Application" },
]
wires = [
  { from = "l3", to = "l1", at = [8.2, 2.2], style = "signal" },
  { from = "l3", to = "l0", at = [8.2, 4.0], style = "signal" },
  { from = "l3", to = "os", at = [8.2, 5.8], style = "signal" },
]
notes = [
  { to = "app", at = [24, 6.5], text = "Composes any public layer" },
  { to = "l3", at = [24, 9.7], text = "Public imports only — zero internal/*" },
  { to = "l2", at = [24, 12.9], text = "Retained arena, scopes, layout, segments" },
  { to = "l1", at = [24, 16.1], text = "ChannelBank, HitIndex, DirtyGrid, Pacer" },
  { to = "l0", at = [24, 19.3], text = "GPUScene, RDGCompiler, Metal/D3D12/VK/SW" },
  { to = "os", at = [24, 22.5], text = "etch, sys/*, native/*, i18n, c0/purego/wlx" },
]
dims = [
  { from = [1.5, 7], to = [1.5, 22], label = "imports only point down", offset = 0 },
]
+++
::

## 2. End-to-End Frame Lifecycle

When an input event, reactive `State.Set`, or VSync tick arrives, Etch runs only the exact stages needed for that change:

```mermaid
sequenceDiagram
    participant OS as OS / VSync
    participant L1 as L1 Surface
    participant L2 as L2 ui.Root
    participant RDG as RDG Compiler
    participant GPU as GPU Backend

    OS->>L1: SurfaceEvent
    alt L1-only interaction
        L1->>L1: Route & step channels
        L1->>L1: Patch scene & mark dirty
    else State or structure change
        L1->>L2: Deliver event
        L2->>L2: Rebuild, relayout & emit
        L2->>L1: CommitScene
    end
    alt Idle
        L1-->>OS: IdleSkip
    else Dirty
        L1->>RDG: Resolve damage & cull mode
        RDG->>RDG: Compile plan
        RDG->>GPU: Render
        GPU-->>OS: Present
    end
```

## 3. L2: Retained Arena UI (`ui`)

Unlike immediate-mode frameworks that allocate a fresh widget tree every frame—or virtual-DOM frameworks that diff heap-allocated object graphs—`ui.Root` stores the live UI tree in **flat, 256-slot paged parallel slabs** (Structure-of-Arrays):

- **Core dense tables (`pagedTable`):** `headers` (`nodeHeader`), `styles` (`layoutStyle`), `boxes` (`layoutBox`), `visuals` (`visualFacet`), and `caches` (`measureCacheSlot`).
- **Pooled tables:** `textPool` and `interactPool` with free lists, allocated only for nodes that render text or handle input.
- **Sparse feature maps:** `borders`, `shadows`, `brushes`, `transforms`, `filters`, `grids`, `draws`, `images`, `svgs`, `scrolls`, `materials`, `portals`, `unmounts`, `accesses`—paid for only on nodes that opt into them.

### Value Nodes & Fine-Grained Scopes

- **`ui.Node`** is a 16-byte pointer-free value (`*Ctx`, `NodeID`, generational `uint32`). `ui.Size` (8 bytes), `ui.Channel` (8 bytes), `ui.Color` (20 bytes), and [`ui.Material`](../core/styling-and-chrome.md) (88 bytes) are all pointer-free value types, keeping build passes cache-friendly and GC-quiet.
- **Zero-value embeddable controllers:** `ui.State[T]`, `ui.Ref`, and `ui.ScrollState` are usable at their zero value inside plain Go structs. Combined with `ui.Use[T](c, init...) *T`, a stateful widget allocates a single struct on mount instead of separate per-hook allocations.
- **[`ui.Scope`](../core/roots-scopes-and-state.md) & `ui.Memo[P comparable]`**: `State[T].Get(c)` records a subscription on the active `scopeID`. When `State.Set` fires (from any goroutine), only subscribed scopes are enqueued dirty. Clean `ui.Memo(c, props, fn)` subtrees skip in O(1) when `props == prevProps` and inner reactive reads (`State`, `EnvKey`, `Env`, per-node `Ref` focus) are clean—with zero closure allocations when `fn` is a named function.
- **Keyed & auto-virtualized `ui.For` / `ui.ForN`**: Each item gets its own keyed retained `Scope` so reorders, insertions, and filtering preserve unchanged items; for comparable item types, `ui.For` automatically diffs `item != prevItem` on parent rebuild. Both `ui.For` (slice-backed) and `ui.ForN` (count-indexed) share the same Fenwick/uniform prefix tree (`forList`) inside scrollable `Col` or `Row` containers to resolve visible item ranges in O(log N) time and defer offscreen scope realization and layout automatically.

### Layout Cache & Scope-Local Relayout

- `ui.Root.layoutAll` checks `nodeDirtyAnyLayout` and caches per-node measure/arrange results in `measureCacheSlot`.
- When only inner scopes rebuilt and did not alter their outer box constraints, **scope-local relayout (`tryScopeLocalRelayout`)** finishes layout without walking the full tree.
- Layout supports Flexbox (`Row`/`Col`), `Wrap`, CSS-style `Grid` (`TrackFixed`, `TrackFr`, `TrackMinMax`, `TrackAuto`, `TrackMinContent`, `TrackMaxContent`, `TrackFitContent`), `ZStack`, absolute/inset overlays (`Absolute()`), viewport-clamped anchored portals (`PortalOpts.AnchorRef`), and `CustomLayout`.

### Retained-Segment Emission

L2 emits into L1 `SceneStore` using a **unified retained-segment model** (`emit_retained.go`):
- Clean scope subtrees, pure text leaves, large document paragraph bands, and custom `Draw` leaves keep their encoded `rt.SegmentID` payloads across frames.
- On incremental updates, unchanged segments are reused by order reference (`OrderEntry{ID, BaseXF, BaseClip}`) without re-encoding primitives or re-shaping glyph runs.

## 4. L1: Motion & Compositor Runtime (`motion`, `internal/rt`)

`rt.Surface` is the L1 compositor sitting between L2 `ui.Root` and L0 `gpu.Renderer`. It owns six tightly integrated subsystems:

### 4.1 `ChannelBank`: Zero-L2-Rebuild Motion, Hover Leasing & FLIP

`ChannelBank` stores active channels in a flat slice of **100% Go-pointer-free `channelSlot` structs**, eliminating GC scan overhead even with hundreds of animated channels:

- **Channel kinds:** Springs (`motion.SpringState`), cubic-bezier / custom-curve transitions (`motion.TransitionState`), looping/ambient tweens (`motion.TweenState`), momentum/rubber-band scroll channels (`motion.ScrollState`), and reactive expression channels (`ChanExpr` topological DAG: `Lerp`, `Clamp`, `Smoothstep`, `Add`, `Mul`, `Remap`).
- **In-place scene patching:** Every `StepFrame(dt, now)`, `ChannelBank.StepAll` advances only `activeList` channels, evaluates topological expressions, updates hierarchical `TransformNode` matrices, and writes mutated colors/transforms/clips directly into `GPUScene` CPU pools while recording exact damage bounds in `DirtyGrid`. L2 Go code never runs during an animation.
- **Transient Interactive Leasing (`channel_interactive.go`):** `.Interactive(ui.Interactive{Hover, Press, Focus, Spring, Source})` registers declarative Hover, Press, and FocusVisible specs (supporting `Bg`, `Fg`, `Border`, `Opacity`, `Scale`, and `TranslateX`/`TranslateY`) in `SceneMeta.ChannelBinds` with **zero idle channels allocated**. Only when a node is hovered, pressed, or keyboard-focused does `ChannelBank` lease lightweight transient springs; once inactive and settled back to `0`, the leases are reclaimed automatically.
- **Implicit L1 Property & FLIP Animation (`channel_anim.go`):** `.Animate(ui.Anim{Spring, Transition, Layout, Size})` snapshots each animated node's committed visual properties (`Bg`, `Fg`, `Border`, `Opacity`, `Radius`, `Translate`, `Scale`, `Rotate`) and optional layout bounds across `CommitScene` boundaries. When any animated property or layout rect changes (for example, reordering a `ui.For` list or toggling a theme/selection state), `ChannelBank` leases zero-pointer GPU springs or transitions in L1—preserving velocity on mid-flight retargeting and releasing the lease on settle with zero idle channel cost.

### 4.2 `HitIndex` & `Router`

`hit.Index` maintains a flat sorted slice of `hitRegionCore` entries partitioned into per-transform spatial grids (`xfGrids`). `hit.Router` resolves pointer hit-testing (respecting rounded-rect clip chains, 2D/3D inverse homographies, `HitSlop`, `ZOrder`, `PassThrough`, and `Opaque`), manages pointer capture, updates hover chains directly on `ChannelBank`, and routes scroll-wheel deltas straight into L1 scroll channels (`canScrollChannel` + `ApplyWheelEvent`) without waking L2.

### 4.3 `DirtyGrid`, `Pacer` & `Residency`

- **`DirtyGrid` (`dirty.go`):** Maintains a 4-frame history ring (`dirtyRingLen = 4`), storing up to 4 disjoint 1px-inflated damage rectangles per frame (`maxDirtyRects = 4`, merging rectangles within `16` DIPs or by minimal union-area growth). Given a swapchain's `BufferAge`, `Resolve(bufferAge)` unions damage across the exact frames missed by that backbuffer. If damaged area reaches **55%** of the viewport, it promotes cleanly to a full-frame redraw.
- **`pacing.Pacer`:** Coordinates frame urgency (`FramePaced` vs. discrete wakeups) against the display's `RefreshPeriod` and active scroll gestures, while `ReadyForPacedFrame()` lets GPU backends pace against drawable availability (`gpu.FrameWaiter`).
- **`pacing.Residency`:** Automatically steps down GPU memory footprint when a window goes idle:
  1. `ResidencyActive` — full swapchain and warm scratch.
  2. `ResidencyTier1A` (~2–3 s visible idle) — drops transient blur/staging scratch while retaining warm glyph/image atlases.
  3. `ResidencyTier1B` (~15–30 s deep idle / unfocused) — marks cold GPU resources volatile and releases spare backbuffers.
  4. `ResidencyHidden` — stops display-link ticks and makes GPU resources purgeable.
  5. `ResidencyLowMemory` — immediate aggressive trim on OS memory warnings.

## 5. L0: Retained `GPUScene`, RDG Compiler & GPU Backends

### 5.1 Single-Authority `GPUScene` Pools & Epoch Uploads

`scene.GPUScene` is a flat, pointer-free collection of GPU-ready pools (`Items`, `Bounds`, `Transforms`, `Clips`, `Params`, `Glyphs`, `Spans`, `LayerOps`).

- **Single-authority contract:** CPU pools are the single source of truth. L1 writes channel/hover/FLIP mutations directly into `Items[slot]` and `Bounds[slot]`. L0 never dispatches a GPU scatter compute pass or barrier; it uploads only the changed slot ranges directly into each in-flight GPU ring buffer.
- **Tracked `PoolEpoch` dirty ranges:** `Transforms`, `Clips`, and `Params` track per-epoch dirty ranges (`DirtyTransformRanges`, `DirtyClipRanges`, `DirtyParamRanges`). Each in-flight GPU slot remembers its last observed `PoolEpoch` and uploads only the union of missed ranges, falling back to a full pool upload only on reallocation or buffer resize.

### 5.2 Render Dependency Graph Compiler (`RDGCompiler`)

Every frame, `gpu.RDGCompiler.Compile` lowers `GPUScene` into a zero-allocation `RDGPlan` tailored to `gpu.Caps`:

::blueprint
+++
label = "RDGCompiler lowering paths: GPU Caps selects TBDR memoryless on-chip tile SRAM or IMR L2 scratch atlas, then feeds ROI Blur and Main Render."
grid = [54, 13]
parts = [
  { id = "scene", at = [1, 4.5], size = [8.5, 4], label = "GPUScene", note = "pointer-free pools", fill = "solid" },
  { id = "caps", at = [12.5, 4.5], size = [7, 4], label = "gpu.Caps", note = "select path" },
  { id = "tbdr", at = [22.5, 1.2], size = [12, 4], label = "TBDR Memoryless", note = "Tile SRAM · FB Fetch", accent = true },
  { id = "imr", at = [22.5, 7.6], size = [12, 4], label = "IMR L2 Scratch", note = "2 MiB atlas · hoist", fill = "hatch" },
  { id = "blur", at = [37.5, 4.5], size = [7, 4], label = "ROI Blur", note = "compute pass" },
  { id = "main", at = [46.5, 4.5], size = [6.5, 4], label = "Main", note = "RDGPlan", accent = true },
]
wires = [
  { from = "scene.e", to = "caps.w", style = "signal" },
  { from = "caps.e:0.25", to = "tbdr.w", label = "TBDR / UMA", style = "signal" },
  { from = "caps.e:0.75", to = "imr.w", label = "Desktop IMR" },
  { from = "tbdr.e", to = "blur.w:0.35", style = "signal" },
  { from = "imr.e", to = "blur.w:0.65" },
  { from = "blur.e", to = "main.w", style = "signal" },
]
+++
::

- **TBDR Memoryless path (`RDGLowerTBDRMemoryless`):** On Apple Silicon (Metal UMA) and TBDR Vulkan GPUs supporting lazily allocated attachments + dynamic rendering local read, up to `4` nested opacity/blend layers stay entirely inside on-chip Tile-SRAM with zero offscreen texture allocations or DRAM store/load round-trips.
- **IMR L2 Scratch path (`RDGLowerIMRL2Scratch`):** On discrete desktop GPUs (Direct3D 12 and IMR Vulkan), top-level layer groups are shelf-packed into a 2048×2048 scratch atlas capped at `2 MiB` (`DefaultIMRScratchBudgetBytes`) so working sets stay resident in GPU L2 cache. Nested offscreen layers automatically isolate into scissored per-group render targets to prevent scratch read/write hazards. Finally, `coalesceScratchPasses` batches non-overlapping offscreen renders together and `hoistScratchPrePasses` moves independent scratch pre-renders ahead of the main framebuffer pass so the main render target never flushes mid-frame.
- **Compute ROI Blur (`RDGPassComputeROIBlur`):** Backdrop blur and layer blur effects snap their Region of Interest (`CopyROI`) outward onto exact physical pixel centers (`clampAndPixels`) so offscreen results composite 1:1 with zero subpixel shimmer when animations settle.

### 5.3 Adaptive CPU vs. GPU Culling & Partial Dirty Rects

- **Adaptive culling (`SelectSceneCullMode`):**
  - On **TBDR** GPUs (`DefaultTBDRThresholds`), scenes with ≤ `1000` visible items (partial or full frame) cull on the CPU via zero-alloc `CPUDrawListBuilder`, avoiding GPU compute dispatch overhead.
  - On **IMR** GPUs (`DefaultIMRThresholds`), partial frames stay on CPU culling up to `5000` visible items (`1000` full-frame).
  - Above those thresholds—or during active pan gestures with ≥ `256` items (`PanGPUMinItems`)—RDG prepends `RDGPassGPUCull`, letting GPU compute shaders cull items into indirect draw buffers.
- **Partial dirty rect resolution (`ResolveActiveDirtyRects`):** Expands `DirtyGrid` rects against any intersecting `LayerOp` bounds (including `BlurRadius * 3` blur halos), quantizes to physical pixels, iteratively merges overlapping rects so scissored passes never double-blend translucent pixels, and falls back to full-frame rendering once merged area reaches `55%` of the framebuffer.

### 5.4 Rendering Backends & Pure-Go AOT Shaders

| Backend | Platform | Shader Format | Key Hardware Features |
| :--- | :--- | :--- | :--- |
| **Metal (`internal/gpu/metal`)** | macOS (`darwin`) | MSL 3.0 / precompiled `.metallib` | TBDR memoryless tile layers, framebuffer fetch, UMA zero-copy upload, residency sets, IOSurface zero-copy external textures |
| **Direct3D 12 (`internal/gpu/d3d12`)** | Windows (`windows`) | HLSL SM 5.1 / DXBC | DirectComposition swapchain, IMR L2 scratch hoisting, async device prewarming, DXGI shared textures |
| **Vulkan 1.3 (`internal/gpu/vulkan`)** | Linux (`linux`), macOS (`darwin` fallback) | SPIR-V 1.6 | Dynamic rendering, synchronization2, timeline semaphores, Wayland (`wlx` / `xdg-shell`, requires `WAYLAND_DISPLAY`) and Metal fallback WSI, DMA-BUF external textures, optional TBDR local read |
| **Software (`internal/gpu/software`)** | All OSes | Pure Go CPU rasterizer | Deterministic pixel oracle for [`ui/uitest`](../tooling-and-testing/testing-with-uitest.md), `go tool etch ctl screenshot`, headless CI, and automatic GPU fallback |

Custom application shaders are authored once in standard W3C WGSL ([`*.etch.wgsl`](../graphics-and-shaders/shaders-wgsl-aot.md)) and compiled ahead of time by [`go tool etch shaders`](../tooling-and-testing/cli-reference.md) via pure-Go `gogpu/naga` into OS-build-tagged `shaders_<os>_gen.go` files exposing opaque `gpu.ShaderAsset` values and typed `Params` structs.

## 6. L3 Kit, `sys`/`native`, and Zero-CGO (`c0`) Platform Bindings

- **L3 Headless Kit (`kit/*`):** Seven focused packages (`control`, `edit`, `collection`, `nav`, `overlay`, `pane`, `focus`) implement complex interaction state machines—ARIA roles/states/actions, roving tabindex, keyboard navigation, IME composition, virtualized lists/tables/trees, anchored popovers/menus, and split/scroll panes—while leaving 100% of visual styling to the caller.
- **Cross-Platform System Services (`sys/*` & `i18n`):** Native OS menus ([`sys/menu`](../platform-and-system/menus-dialogs-and-clipboard.md)), file/message dialogs (`sys/dialog`), clipboard & drag transfer (`sys/clipboard`, `sys/transfer`), input vocabulary ([`sys/input`](../platform-and-system/native-platform.md)), locale & compiled catalogs ([`sys/locale`](../platform-and-system/i18n-and-localization.md), `i18n`), system themes (`sys/theme`), standard directories (`sys/paths`), spellchecking (`sys/spelling`), and desktop shell integration ([`sys/shell`](../platform-and-system/shell-and-desktop.md): tray icons, notifications, power/network state, global hotkeys, single-instance lock, keychain secrets, deep links).
- **OS Escape Hatches (`native/{macos,windows,linux}`):** Typed, build-tagged APIs for platform-exclusive features (such as macOS Dock/AppKit materials, Windows Mica/Acrylic and taskbar thumb bars, or Linux portal hooks) without breaking cross-platform code organization.
- **Zero-CGO Substrate (`c0`, `purego`, `wlx`):**
  - **Threading model:** `etch.init()` pins the main goroutine to the process's OS main thread (`runtime.LockOSThread()`), satisfying AppKit, Win32, and Wayland thread affinity. All public `etch` and `sys/*` APIs are safe to call from any goroutine and automatically forward work to the main loop (`OnMain` / `PostMain`).
  - **Zero-CGO FFI:** Instead of CGO, Etch uses `c0`-generated Go/assembly ABI thunks (`c0_gen_*.go`, `c0_gen_*.s`) and `purego` for macOS AppKit/Metal/CoreFoundation, Windows Win32/COM/D3D12/DirectComposition/UIA, and Vulkan loader entry points, plus `ekesti/wlx` and `godbus/dbus` for pure-Go Linux Wayland + XDG Desktop Portal communication.

## See Also

- [Backends & Performance](../graphics-and-shaders/backends-and-performance.md) · [WGSL AOT Shaders](../graphics-and-shaders/shaders-wgsl-aot.md) · [Roots, Scopes & State](../core/roots-scopes-and-state.md)
- [Motion](../motion-and-kit/motion.md) · [Presence & FLIP](../motion-and-kit/presence-and-flip.md) · [Live Mode & DevTools](../tooling-and-testing/live-mode-and-devtools.md)
- [Packages](../../reference/packages.md) · [`etch` & `ui` API](../../reference/etch-and-ui-api.md) · [`motion` & `uitest` API](../../reference/motion-and-testing-api.md)
