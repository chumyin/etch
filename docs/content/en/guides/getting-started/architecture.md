+++
title = "Etch 1.0 Architecture"
nav_title = "Architecture"
description = "Deep dive into Etch 1.0's four strictly layered tiers (L3 Kit, L2 Retained Arena UI, L1 ChannelBank & Compositor, L0 GPUScene & RDG Compiler) and zero-CGO platform bindings."
badge = "Deep Dive"
+++

# Etch 1.0 Architecture

Etch 1.0 is a vertically integrated desktop UI and GPU runtime written in pure Go :badge[CGO_ENABLED=0]{variant="accent"}. Instead of wrapping a browser engine or bolting a retained scene graph onto a generic immediate-mode canvas, Etch co-designs **four strictly layered tiers** — :badge[L3]{variant="accent"} → :badge[L2]{variant="info"} → :badge[L1]{variant="tip"} → :badge[L0]{variant="important"} — alongside a pure-Go platform substrate (`sys`, `native`, `internal/os`, `c0`).

::callout
+++
type = "important"
title = "The Guiding Runtime Invariant"
+++
Steady-state interaction—scrolling, hovering, springing, FLIP layout transitions, and partial repaints—must run at display refresh rate with **zero Go UI rebuilds**, **zero per-frame heap allocations**, and **zero GC pointer-scan pressure**.
::

## 1. System Overview & Semantic Tier DAG

Etch enforces a strict acyclic import graph (`TestSemanticTierImportDAG` in [`imports_test.go`](https://github.com/ekesti/etch/blob/main/imports_test.go)) so higher layers never leak into lower layers and public packages never export internal types.

```mermaid
flowchart TD
    App["Your Application"]

    subgraph L3["L3: Headless Primitives"]
        Kit["kit/{control, edit, collection, nav, overlay, pane, focus}"]
    end

    subgraph L2["L2: Retained Arena UI"]
        UI["ui (View, Ctx, Scope, State, Layout, Retained Emit)"]
        UITest["ui/uitest (Headless Virtual-Clock Harness)"]
    end

    subgraph L1["L1: Motion & Compositor Runtime"]
        Motion["motion (Springs, Tweens, Transitions, Scroll Physics)"]
        RT["internal/rt (Surface, ChannelBank, SceneStore, HitIndex, DirtyGrid, Pacer, Residency)"]
    end

    subgraph L0["L0: Scene, Text, Shaders & GPU"]
        GFX["gfx/{geom, gpu, svg, text}"]
        Scene["internal/gfx/{scene, gpu} (GPUScene, RDGCompiler, DirtyRects)"]
        Backends["internal/gpu/{metal, d3d12, vulkan, software}"]
    end

    subgraph OS["Platform, System & Zero-CGO Substrate"]
        RootEtch["etch (App, Window, Flyout, Main Loop)"]
        Sys["sys/{menu, dialog, clipboard, input, locale, theme, shell, paths, spelling, transfer} + i18n"]
        Native["native/{macos, windows, linux}"]
        OSDrv["internal/os/{darwin, windows, linux} via c0 + purego + wlx"]
    end

    App --> Kit
    App --> UI
    App --> RootEtch
    App --> Sys
    App --> Native
    Kit --> UI
    Kit --> Sys
    UITest --> UI
    UI --> RT
    UI --> Motion
    UI --> GFX
    UI --> RootEtch
    RT --> Scene
    RT --> Backends
    RT --> Motion
    Backends --> Scene
    RootEtch --> OSDrv
    Sys --> RootEtch
    Native --> RootEtch
```

Key architectural boundaries:
- **[`kit/*`](../motion-and-kit/kit-overview.md)** :badge[L3]{variant="accent"} imports only public packages (`ui`, `gfx/*`, `sys/*`, `motion`)—never `internal/*`. Every `kit` primitive is 100% reproducible by external user code.
- **`ui`** :badge[L2]{variant="info"} owns the retained node arena, reactive subscriptions, layout engine, and retained-segment encoder. It pushes compact scene transactions (`SceneTxn`) into L1 `rt.Surface`.
- **`internal/rt`** :badge[L1]{variant="tip"} owns display-rate motion ([`ChannelBank`](../motion-and-kit/motion.md)), hit-testing (`hit.Index` / `hit.Router`), dirty-rect tracking (`DirtyGrid`), frame pacing (`pacing.Pacer`), GPU memory residency (`pacing.Residency`), and accessibility synchronization (`AccessSync`). It never imports `ui` or `kit`.
- **`internal/gfx/scene`, `internal/gfx/gpu`, and `internal/gpu/*`** :badge[L0]{variant="important"} compile pointer-free `GPUScene` snapshots into hardware-adapted render dependency graphs (`RDGPlan`) and execute them directly on Metal, Direct3D 12, Vulkan 1.3, or Software.

## 2. End-to-End Frame Lifecycle

When an input event, reactive `State.Set`, or VSync tick arrives, Etch runs only the exact stages needed for that change:

```mermaid
sequenceDiagram
    participant OS as OS Event / VSync
    participant L1 as L1 Surface (Router + ChannelBank)
    participant L2 as L2 ui.View (Scopes + Layout + Emit)
    participant RDG as L0 RDGCompiler + Culling
    participant GPU as L0 GPU Backend (Metal / D3D12 / Vulkan / SW)

    OS->>L1: SurfaceEvent (Pointer / Scroll / Key / Frame)
    alt L1-only interaction (scroll wheel, hover lease, active spring/FLIP)
        L1->>L1: Router.Handle + ChannelBank.StepAll (0 L2 rebuilds)
        L1->>L1: Patch GPUScene pools in-place + DirtyGrid.MarkRect
    else Structural or State change
        L1->>L2: Deliver event / wake dirty scopes
        L2->>L2: Rebuild dirty Scopes only -> Scope-local relayout -> Retained segment emit
        L2->>L1: Surface.CommitScene(SceneTxn)
    end
    alt Completely idle (no damage, no active channels)
        L1-->>OS: IdleSkip (0 GPU work) + Residency timer
    else Dirty damage or motion active
        L1->>RDG: DirtyGrid.CommitAndResolve(BufferAge) + SelectSceneCullMode
        RDG->>RDG: RDGCompiler.Compile(GPUScene, Caps, CullMode)
        RDG->>GPU: Renderer.Render(GPUScene, RDGPlan, Resources)
        GPU-->>OS: Present swapchain (partial or full damage)
    end
```

## 3. L2: Retained Arena UI (`ui`)

Unlike immediate-mode frameworks that allocate a fresh widget tree every frame—or virtual-DOM frameworks that diff heap-allocated object graphs—`ui.View` stores the live UI tree in **flat, 256-slot paged parallel slabs** (Structure-of-Arrays):

- **Core dense tables (`pagedTable`):** `headers` (`nodeHeader`), `styles` (`layoutStyle`), `boxes` (`layoutBox`), `visuals` (`visualFacet`), and `caches` (`measureCacheSlot`).
- **Pooled tables:** `textPool` and `interactPool` with free lists, allocated only for nodes that render text or handle input.
- **Sparse feature maps:** `borders`, `shadows`, `brushes`, `transforms`, `filters`, `grids`, `draws`, `images`, `svgs`, `scrolls`, `materials`, `portals`, `anchors`, `accesses`—paid for only on nodes that opt into them.

### Value Handles & Fine-Grained Scopes

- **`ui.Handle`** is a 16-byte pointer-free value (`*Ctx`, `NodeID`, generational `uint32`). `ui.Size` (8 bytes), `ui.Float` (8 bytes), `ui.Color` (20 bytes), and [`ui.Material`](../core/styling-and-chrome.md) (88 bytes) are all pointer-free value types, keeping build passes cache-friendly and GC-quiet.
- **[`ui.Scope`](../core/views-scopes-and-state.md) & `ui.Memo`**: `State[T].Get(c)` records a subscription on the active `scopeID`. When `State.Set` fires (from any goroutine), only subscribed scopes are enqueued dirty. Clean `ui.Memo` subtrees (and unchanged `ui.For` item scopes) are skipped completely without invoking their Go closures, preserving their entire retained node subtree and cached layout.
- **Zero-rebuild leaf bindings**: `ui.TextState`, `ui.StateColor`, and `ui.StateFloat` attach direct leaf subscribers (`leafSubs`) that patch text, color, or L1 channels directly without re-running even the enclosing scope closure.
- **Keyed & auto-virtualized `ui.For`**: Each item gets its own keyed retained `Scope` so reorders, insertions, and filtering preserve unchanged items. Inside a scrollable `Col` or `Row`, `ui.For` maintains an internal Fenwick prefix tree (`forList`) to resolve visible item ranges in O(log N) time and defer offscreen scope realization and layout automatically.

### Layout Cache & Relayout Boundaries

- `ui.View.layoutAll` checks `nodeDirtyAnyLayout` and caches per-node measure/arrange results in `measureCacheSlot`.
- When only inner scopes rebuilt and did not alter their outer box constraints, **scope-local relayout (`tryScopeLocalRelayout`)** and explicit **`RelayoutBoundary()`** subtrees finish layout without walking the full tree.
- Layout supports Flexbox (`Row`/`Col`), `Wrap`, CSS-style `Grid` (`TrackFixed`, `TrackFr`, `TrackMinMax`, `TrackAuto`, `TrackMinContent`, `TrackMaxContent`, `TrackFitContent`), `ZStack`, floating/inset overlays, `AnchorTo` viewport-clamped positioning, and `CustomLayout`.

### Retained-Segment Emission

L2 emits into L1 `SceneStore` using a **unified retained-segment model** (`emit_retained.go`):
- Clean scope subtrees, pure text leaves, large document paragraph bands, and custom `Draw` leaves keep their encoded `rt.SegmentID` payloads across frames.
- On incremental updates, unchanged segments are reused by order reference (`OrderEntry{ID, BaseXF, BaseClip}`) without re-encoding primitives or re-shaping glyph runs.

## 4. L1: Motion & Compositor Runtime (`motion`, `internal/rt`)

`rt.Surface` is the L1 compositor sitting between L2 `ui.View` and L0 `gpu.Renderer`. It owns six tightly integrated subsystems:

### 4.1 `ChannelBank`: Zero-L2-Rebuild Motion, Hover Leasing & FLIP

`ChannelBank` stores active channels in a flat slice of **100% Go-pointer-free `channelSlot` structs**, eliminating GC scan overhead even with hundreds of animated channels:

- **Channel kinds:** Springs (`motion.SpringState`), cubic-bezier / custom-curve transitions (`motion.TransitionState`), looping/ambient tweens (`motion.TweenState`), momentum/rubber-band scroll channels (`motion.ScrollState`), and reactive expression channels (`ChanExpr` topological DAG: `Lerp`, `Clamp`, `Smoothstep`, `Add`, `Mul`, `Remap`).
- **In-place scene patching:** Every `StepFrame(dt, now)`, `ChannelBank.StepAll` advances only `activeList` channels, evaluates topological expressions, updates hierarchical `TransformNode` matrices, and writes mutated colors/transforms/clips directly into `GPUScene` CPU pools while recording exact damage bounds in `DirtyGrid`. L2 Go code never runs during an animation.
- **Transient Hover Leasing (`channel_hover.go`):** `.Interactive(ui.Style{...}, spring)` registers declarative hover specs in `SceneMeta.ChannelBinds` with **zero idle channels allocated**. Only when the pointer enters a node does `ChannelBank` lease a lightweight `hoverLease` spring; once the pointer leaves and the spring settles back to `0`, the lease is reclaimed automatically.
- **2D L1 FLIP (`channel_flip.go`):** `.LayoutTransition(ui.LayoutTransitionOpts{Position, Size, Spring})` snapshots each keyed node's bounds across `CommitScene` boundaries. When a node moves or resizes (for example, reordering a `ui.For` list), `ChannelBank` computes the delta `(dx, dy, dw, dh)` and springs it back to zero in L1—including mid-flight retargeting (`OffsetValue`) if another reorder happens before the first settles.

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

Every frame, `gpu.RDGCompiler.Compile` lowers `GPUScene` into a zero-allocation `RDGPlan` tailored to the active hardware `gpu.Caps`:

```mermaid
flowchart LR
    Scene["GPUScene (Spans + LayerOps)"] --> Mode{"Hardware Caps Check"}

    Mode -->|"Metal UMA or Vulkan LazilyAllocated\n(MaxMemorylessDepth = 4)"| TBDR["RDGLowerTBDRMemoryless"]
    Mode -->|"Desktop D3D12 or Vulkan IMR\n(IMRScratchBudgetBytes = 2 MiB)"| IMR["RDGLowerIMRL2Scratch"]

    TBDR --> T1["RDGPassLayerPush / Pop\nOn-chip Tile-SRAM (Memoryless)"]
    TBDR --> T2["Framebuffer Fetch / Local Read\n0 offscreen DRAM traffic"]

    IMR --> I1["2048x2048 L2 Scratch Atlas\n(Scissored per-group RT for nested layers)"]
    IMR --> I2["coalesceScratchPasses\nBatch non-overlapping groups"]
    IMR --> I3["hoistScratchPrePasses\nAvoid mid-frame mainFB Store+Load flush"]

    T1 --> Blur["RDGPassComputeROIBlur\n(Pixel-snapped 1:1 ROI Gaussian / Progressive Blur)"]
    I3 --> Blur
    Blur --> Main["RDGPassMainRender\n(Pass A Early-Z Opaque + Pass B Unified Blend)"]
```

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

- [Backends & Performance](../graphics-and-shaders/backends-and-performance.md) — GPU pipeline internals, telemetry, and performance tuning.
- [WGSL AOT Shaders](../graphics-and-shaders/shaders-wgsl-aot.md) — deep dive into the Naga compiler, `EtchFrag` ABI, and `Params` reflection.
- [Views, Scopes & State](../core/views-scopes-and-state.md) — practical patterns for `Scope`, `Memo`, `Key`, `For`, and `State`.
- [Motion](../motion-and-kit/motion.md) & [Presence & FLIP](../motion-and-kit/presence-and-flip.md) — using L1 `ChannelBank` channels effectively.
- [Live Mode & DevTools](../tooling-and-testing/live-mode-and-devtools.md) — how Process A + Process B shared-memory live hosting works on top of L1/L0.
- [Packages](../../reference/packages.md) — complete public package index and import DAG rules.
- [API Reference: `etch` & `ui`](../../reference/etch-and-ui-api.md) & [`motion` & `ui/uitest`](../../reference/motion-and-testing-api.md) — Complete exported symbols across L1/L2 and headless testing.
