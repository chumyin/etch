+++
title = "Live Mode & DevTools Workbench"
nav_title = "Live Mode & DevTools"
description = "Two-process etch dev --live Scene Host architecture, Tier 0/1/2/3 hot reload, StateVault preservation, Reload Diff overlay, DevTools Workbench tabs, and DevWarning diagnostics."
badge = "F12"
+++

# Live Mode & DevTools Workbench

Etch provides two development modes under `go tool etch dev`:

1. **Standard Dev Mode (`go tool etch dev`)** — Watches your source tree, compiles the new binary *before* stopping the old process (**Build-Before-Swap**), hands off window geometry and session state via a one-shot `ETCH_DEV_STATE` snapshot file, and swaps the app cleanly. If a compile fails, the previous binary stays running.
2. **Always-Live Mode (`go tool etch dev --live`)** — Separates OS window/GPU ownership (**Process A**) from your Go application logic (**Process B**), adding zero-flicker reloads, **Tier 0 instant scalar literal hot-patching**, a persistent **Session State Vault**, a **Reload Diff overlay**, and the built-in **DevTools Workbench**.

---

## `etch dev` vs `etch dev --live`

| Feature | `go tool etch dev` (Standard) | `go tool etch dev --live` (Always-Live Scene Host) |
| :--- | :--- | :--- |
| **Window & GPU lifetime** | Recreated on every Go rebuild (Build-Before-Swap) | **Persistent** in Process A — zero window flicker, focus preserved |
| **Tier 0 scalar hot-patching** | No (recompiles Go) | **Yes** — edits to `int`/`float`/`string`/`bool` literals patch in ms |
| **Design token hot-patch (`--watch-tokens`)** | Yes | Yes |
| **State handover across reloads** | One-shot `ETCH_DEV_STATE` JSON file (3s TTL) | In-memory **Process A `StateVault`** (64 MiB cap) |
| **Built-in DevTools Workbench (`F12`)** | No (CLI `go tool etch ctl` only) | **Yes** (`Elem`, `L1`, `Perf`, `Ctrl`, `Vault`, Element Picker) |
| **Reload Diff flash overlay (`--live-diff` / `f`)** | No | **Yes** (flashes added/modified/removed regions for 1.8s) |
| **`go tool etch ctl screenshot` & Frame Scrubber** | No | **Yes** |
| **Best for** | Quick smoke runs or debugging native window creation | Everyday UI iteration, layout/perf debugging, and visual verification |

::callout
+++
type = "tip"
title = "Jump straight to DevTools"
+++
Launch with `go tool etch dev --live`, then press :kbd[F12] (or :kbd[Cmd+Opt+I] on macOS, :kbd[Ctrl+Shift+I] on Windows/Linux) or click the floating **Live Status Pill** to open the [Built-In DevTools Workbench](#built-in-devtools-workbench).
::

---

## Two-Process Live Architecture (`etch dev --live`)

In standard desktop development, restarting an application tears down the OS window, loses keyboard focus, destroys the Metal/D3D12/Vulkan swapchain and shader pipelines, and flickers the screen.

`go tool etch dev --live` eliminates that entirely with a split-process design:

```mermaid
flowchart LR
    subgraph ProcA["Process A — Persistent Scene Host (go tool etch dev --live)"]
        OSWin["OS Window(s) + Native Menus + Focus"]
        GPU["Metal / D3D12 / Vulkan Renderer & Swapchain"]
        Vault["Session StateVault (bounded 64 MiB)"]
        DT["DevTools Workbench + Status Pill + Diff Overlay"]
        CtlA["Public Control Server (go tool etch ctl)"]
    end

    subgraph IPC["Local IPC + Zero-Copy Shared Memory"]
        SHM["2-Slot Double-Buffered SHM Ring\n(8 MiB/slot, ETCHFRM2 frames)"]
        Sock["Unix Socket / Loopback TCP\n(FrameReady / FrameAck / Input / RPC)"]
    end

    subgraph ProcB["Process B — Your Compiled Etch App"]
        UI["ui.View + L1 Surface + ChannelBank"]
        AppState["App Logic & State"]
        CtlB["Child Control Server (proxied by Process A)"]
    end

    UI -->|"Encode ETCHFRM2"| SHM
    SHM -->|"Decode on OS main thread"| GPU
    ProcB <-->|"32B FrameReady / 56B FrameAck + Input"| Sock
    Sock <--> ProcA
    CtlA <-->|"Upstream proxy for L2 tree/node/input"| CtlB
```

### Why Windows & GPU Context Survive Reloads with Zero Flicker

- **Process A owns the OS window, swapchain, and GPU device.** When you edit Go code and Process B recompiles and restarts, Process A never destroys the OS window or GPU device. The last rendered frame stays pinned on screen while the floating Live Status Pill animates to **Building…**.
- **Seamless Frame Handover over Shared Memory:** Process B streams each rendered frame into a double-buffered `mmap` shared-memory ring (`8 MiB` per slot by default, falling back to inline IPC for oversized frames) using Etch's internal zero-allocation `ETCHFRM2` binary wire format (see the [Appendix](#appendix-etchfrm2-binary-wire-format) for section internals).
- **1:1 VSync Backpressure (`FrameReady` / `FrameAck`):** Process B writes a 32-byte `FrameReady` notification over the control socket; Process A decodes and presents strictly on the OS main thread, then replies with a 56-byte `FrameAck` carrying host decode/render/present timings and the exact `BufferAge` for partial-damage preservation. This prevents swapchain queue pileups on Metal, D3D12, and Vulkan.
- **Native Menus, Flyouts, Clipboard & RPC Proxying:** Process B proxies native menu updates, OS flyout windows, clipboard calls, and window operations to Process A over the same IPC channel, so menus and flyouts behave identically to standalone builds.

---

## Hot Reload Tiers (Tier 0 / Tier 1 / Tier 2 / Tier 3)

The `go tool etch dev` file watcher polls watched directories (default `120ms`, debounced `120ms`) and classifies every save into the lowest-cost reload tier possible:

| Tier | Trigger | What Happens | Recompile? | Window / GPU Preserved? |
| :--- | :--- | :--- | :--- | :--- |
| :badge[Tier 0 No-op]{variant="tip"} | Comments or whitespace/formatting-only edits in Go files (under `--live`). | Logged as `tier 0 no-op (comments/formatting)`. | No | Yes |
| :badge[Tier 0 Hot-Patch]{variant="tip"} | Scalar literal edits (`int`, `uint`, `float`, `string`, `bool`) in tracked Go files under `--live`, or edits to `--watch-tokens` JSON files. | Sends `devparam patch` or `token apply` over `ctl`; Process B updates live values and redraws immediately in a few milliseconds. | No | Yes |
| :badge[Tier 1 Swap]{variant="info"} | Structural Go changes, `go.mod`/`go.sum`, [`*.etch.wgsl`](../graphics-and-shaders/shaders-wgsl-aot.md) custom shaders, or `locales/*.json` catalogs. | Recompiles shaders/locales if changed, runs `go build` into a staging binary (Build-Before-Swap), snapshots state into `StateVault`, swaps Process B cleanly. | Yes | Yes (`--live`) |
| :badge[Tier 2 Recreate]{variant="warning"} | Window-level structural changes or explicit cold window rebuild. | Process A recreates the target surface/window while retaining `StateVault` entries. | Yes | `StateVault` preserved |
| :badge[Tier 3 Reset]{variant="danger"} | Native/host files (`.m`, `.mm`, `.c`, `.h`, `.metal`, raw `.wgsl`, `.hlsl`) or edits inside `internal/devhost/`, `internal/gpu/`, `internal/os/`, or `gfx/`. | Invalidates Tier 0 overlay cache, clears `StateVault`, and performs a cold rebuild/swap. | Yes | Cold reset |

### How Tier 0 Automatic Literal Hot-Patching Works

Under `go tool etch dev --live` (unless `--no-tier0` is passed), you do **not** have to annotate literals manually:

1. Before compiling Process B, the Tier 0 engine (`cmd/etch/internal/tier0`) parses and typechecks your main module's Go packages using `go list -export -deps -json` and `go/types`.
2. It generates a temporary `go build -overlay` replacing eligible scalar literals (`int`, `uint`, `float`, `string`, `bool`) with indexed `DevParam` reads backed by a synthetic bridge file in the overlay.
3. On subsequent saves, `Engine.DiffFiles` compares the new AST token stream against the instrumented snapshot:
   - If the token structure is identical and only instrumented scalar literals changed, the supervisor dispatches `devparam patch [...]` over [`go tool etch ctl`](./ctl-automation-and-probing.md). Process B updates the values in memory and triggers an immediate rebuild of affected UI scopes — **zero recompilation, zero restart**.
   - If you add/remove statements, change types, or edit a non-instrumented literal (or if a syntax error occurs), it automatically promotes to a **Tier 1 Process Swap** (or keeps the previous build live with an error overlay on compile errors).

You can also inspect or override active Tier 0 slots manually from the CLI:

```bash
go tool etch ctl devparam reset
```

### Tier 1 Shader (`*.etch.wgsl`) & Locale Hot Reload with Loop Suppression

Notice how `*.etch.wgsl` files are treated differently from raw engine `.wgsl` files:

- Raw `.wgsl` / `.metal` / `.hlsl` files under the engine are classified as **Tier 3** (native host/shader change).
- Application **`*.etch.wgsl`** shaders are classified as **Tier 1** (`changeShader`):
  1. When you save `card_glow.etch.wgsl`, `go tool etch dev` runs the pure-Go AOT compiler ([`go tool etch shaders`](./cli-reference.md#etch-shaders)) incrementally using `.etch/cache/shaders`.
  2. If compilation fails (e.g., a WGSL syntax or type error), Process B stays alive and Process A displays a **Shader Compile Error** banner with the exact line number.
  3. When compilation succeeds, `go tool etch shaders` updates `shaders_gen.go` and `shaders_<os>_gen.go`.
  4. **Self-generation loop suppression:** The supervisor records `lastShaderGenAt` and ignores any watcher event within **2 seconds** whose changed Go files are exclusively generated shader files (`shaders_gen.go`, `shaders_darwin_gen.go`, `shaders_linux_gen.go`, `shaders_windows_gen.go`, `shaders_other_gen.go`). The same 2-second suppression applies to `catalog_gen.go` after `locales/*.json` edits, preventing double-build loops!

### Zero-Rebuild Design Token Hot-Patching (`--watch-tokens`)

Pass one or more JSON token files to `go tool etch dev` to push live color and float overrides without recompiling:

```bash
go tool etch dev --live --watch-tokens theme/tokens.json
```

Whenever `theme/tokens.json` changes, the supervisor merges the JSON map and sends `token apply <json>` to Process B (taking a few milliseconds with `0 rebuilds`).

---

## State Preservation (`StateVault`) & Window Handover

Etch preserves developer context across reloads automatically:

1. **Window Geometry & Placement:** Every non-flyout [`etch.Window`](../core/app-and-windows.md) is keyed by `WindowOptions.StateKey` (or an auto-assigned `__dev_win_<id>` key). Before a reload swap, Process B captures window position, size, maximized, and fullscreen state.
   - In **standard `go tool etch dev`**, state is written to a one-shot temporary JSON file passed via `ETCH_DEV_STATE` (read once and deleted on startup, with a 3-second restore TTL).
   - In **`go tool etch dev --live`**, state is persisted directly into **Process A's `StateVault`** (`etch.win.<key>` and `etch.state.<key>`), which lives in Process A's memory and survives Process B reloads and Tier 2 window recreates.
2. **Bounded Memory Safety:** Process A's `StateVault` enforces a default budget of **16 MiB per value** and **64 MiB total** across all keys.
3. **Cold Reset:** Press :kbd[R] in the `go tool etch dev` terminal, run `go tool etch ctl vault clear`, or click **Clear** in the DevTools **Vault** tab to discard all preserved state and start fresh. Pass `--no-reload-state` to disable handover altogether.

---

## Live Status Pill & Reload Diff Overlay

In `go tool etch dev --live`, Process A renders a draggable, edge-docking **Live Status Pill** directly in the host compositor overlay (it never alters your app's layout tree):

- **Status Dot & Label:** Shows **Live** (emerald), **Building…** with elapsed timer (amber), **Synced** with total reload duration (ice blue), or an alert accent (coral) when jank frames or `DevWarning`s are present.
- **Click the Etch badge** on the pill to toggle the DevTools Workbench open or closed.
- **Reload Diff Overlay (`--live-diff` or press :kbd[f]):** When enabled, Process A hashes each primitive in the `GPUScene` before and after a reload (including glyph run geometry) using FNV-64, classifies deltas as **`added`**, **`modified`**, or **`removed`**, merges nearby boxes within 10 DIP (capped at 16 boxes), and flashes them on screen for **1.8 seconds** so you can visually verify exactly what changed.

---

## Built-In DevTools Workbench

The DevTools Workbench is a full GPU-rendered inspector built with Etch's own `ui` and `kit` components and hosted inside Process A.

### Opening, Shortcuts & Mount Modes

| Shortcut (macOS) | Shortcut (Windows / Linux) | Action |
| :--- | :--- | :--- |
| :kbd[F12] or :kbd[Cmd+Opt+I] | :kbd[F12] or :kbd[Ctrl+Shift+I] | Toggle DevTools Workbench open / closed |
| :kbd[Cmd+Shift+C] | :kbd[Ctrl+Shift+C] | Toggle interactive **Element Picker** crosshair |
| :kbd[Cmd+R] or :kbd[F5] | :kbd[Ctrl+R] or :kbd[F5] | Refresh telemetry for the active tab |
| :kbd[Cmd+W] | :kbd[Ctrl+W] | Close DevTools Workbench |
| :kbd[Esc] | :kbd[Esc] | Exit frozen Scrubber mode, dismiss toast, or clear jump banner |

Click the **Mount Cycle** button in the top-right workbench toolbar (or use `go tool etch ctl mount`) to switch between three mount modes:

- **`in_window` (`In`)** — Docked inside the app window.
- **`attached_panel` (`Wing`)** — Native sidecar panel docked seamlessly beside the app window (where supported by the OS driver; default on macOS).
- **`detached_window` (`Win`)** — Independent floating OS window.

### Workbench Tabs

The top bar provides five primary tabs (compact labels shown in narrow panes):

#### 1. Elements (`Elem`)
A split-pane inspector for the live retained tree:
- **Left Pane:** Switch between **L2** (retained `ui.View` node tree), **L1** (runtime surface/segment view), and **L0** (captured GPU scene items). Includes substring search filter, layout-audit issue badges, and a toggle for **Callsites** (source `file:line` attribution).
- **Right Pane:** Inspect the selected node's **Box Model** (margin/border/padding/content bounds), screen & visible clipped rects, accessibility role/label/states/actions, flex/grid/clip/scroll properties, scope rebuild count, and active tasks.
- **Live Overrides & Sliders:** Non-destructively tweak `Pad`, `Gap`, `W`, `H`, `Radius`, `Opacity`, `Bg` hex color, or `Hidden` on any node in real time (`ui/dev_override.go`), export the Go snippet, or revert individual/all overrides cleanly.

#### 2. L1 Runtime (`L1`)
Real-time observability for Etch's L1 runtime (`rt.Surface`), with quick-jump navigation pills to five cards:
- **Pacer:** Display refresh period, target Hz, P95 frame time, safety margin, uncapped flag, total frames, and cold wakes.
- **Wakeups:** Residency tier (`Active` / idle transitions), last wake reason (`input`, `motion`, `dirty`, `env`, `resize`, `explicit`), dirty bitmask, pending scopes, active timers, and wake histogram.
- **Hit Router:** Active `HitIndex` region count, hovered node & chain, pressed/captured/focused node IDs, modal stack depth, cursor shape, pointer coordinates, and recent input dispatch records.
- **Motion:** Live [`ChannelBank`](../motion-and-kit/motion.md) tracks (`spring`, `tween`, `transition`, `scroll`, `expr`, `const`) with slot/generation, current value, target, velocity, dragging/bouncing flags, and active hover lease count.
- **SceneStore:** Retained segment count, ordering length, `StoreVersion`, `FullPoolDirty` flag, dirty item ranges, and dirty area fraction.

#### 3. Perf (`Perf`)
Comprehensive performance profiling organized into **7 sub-tabs**:

| Sub-Tab | What It Shows |
| :--- | :--- |
| **Timeline** | Interactive zoomable/pannable frame-time bar chart across recent frames with per-phase breakdown (Input, Animate, Build, Layout, Compile, GPU Encode, GPU Present, Access) plus Process A host decode/render/present timings. |
| **Scrubber** | Freezes a captured L0 `GPUScene` + `RDGPlan` frame (`capture snap`) and lets you scrub **draw-order items (`0..N`)** and **RDG spans (`0..M`)** live in the app viewport — with a bottom **SCRUBBING (Frozen)** banner to return to live rendering at any time. |
| **Jank** | Lists sticky jank outlier frames exceeding the frame budget (default `16.67ms`), correlated with wake reason, root-rebuild flags, dirty scopes, damage rects, blur passes, GC cycles/pauses, and Process A host timings. |
| **X-Ray** | Inspects the compiled **RDG Passes** (kind, blend/mask, span ranges, target dimensions, TBDR memoryless flag), 12 **GPUScene & ChannelBank Telemetry** counters (`CullMode`, `MemorylessDepth`, `ScratchRTBytes`, `BufferAgeHits`, etc.), and recent scope rebuild attributions. |
| **Pixel** | Interactive **Pixel X-Ray**: pick any `(x, y)` coordinate to see its final RGBA/hex color, every covering `GPUScene` primitive in paint order (index, kind, layer, transform, bounds, opacity), and the matching L2 node hit stack (`TestID` & label). |
| **Tasks** | Inspects all active and historical scope-bound [`ui.Task`](../core/views-scopes-and-state.md) goroutines — showing `ScopeID`, key, status (`running`/`completed`/`canceled`), cancel reason, age/duration, restart count, leak-suspect indicators, and source callsite. |
| **Atlas** | Visualizes UMA pools, glyph/color/shape atlas pages, image residency, hit regions, UI arena capacity/bytes, and Go heap memory metrics. |

#### 4. Controls (`Ctrl`)
Interactive simulation, audit runner, and live `ctl` monitor:
- **External `go tool etch ctl` Activity:** Live feed of commands executed by external CLI sessions or automation agents (background DevTools polling is excluded).
- **Environment Simulator:** Toggle Dark mode, RTL direction, High Contrast, Reduce Motion, DPI scale (`1x`, `1.5x`, `2x`), and live locale switching (including `en-XA` pseudo-accents and `ar-XB` pseudo-RTL).
- **Motion Clock:** Switch speed (`pause`, `0.1x`, `0.25x`, `1x`), single-step paused animations, and see active idle blockers.
- **Overlay Masks:** Switch GPU/compositor overlays (`Off`, `Damage`, `Layout`, `Hits`, `Rebuilds`, `All`), toggle the Layout Audit overlay, and toggle Callsites.
- **Audits & Warnings:** Run on-demand **Layout**, **Idle**, and **Parity** audits and inspect deduplicated runtime `DevWarning`s with actionable hints and click-to-jump node selection.

#### 5. Vault (`Vault`)
Inspects Process A's preserved session state and live theme tokens:
- Displays **Vault Keys** count, **Retained Bytes**, and **Design Tokens** count.
- Lists every persisted `StateVault` key grouped by namespace chip (e.g., `etch.win.*`, `etch.state.*`), with **Refresh** and two-step **Clear → Confirm** controls.
- Lists all registered live color and float design tokens.

---

## Programmatic Dev Diagnostics (`ui.View.Dev()`)

Application code and tests can access the same inspection and diagnostic layer through `(*ui.View).Dev()`, which returns a zero-allocation `ui.DevView`{.ts-type} handle (`ui/dev.go`, `ui/dev_diag.go`, `ui/dev_override.go`, `ui/dev_audit.go`):

```go [dev_diagnostics.go]
dv := view.Dev()

// Enable runtime invariant diagnostics & source callsite tracking
dv.SetDiagnostics(true)
dv.SetCallsites(true)

// Snapshot the live retained UI tree or hit-pick a coordinate
nodes := dv.TreeSnapshot()
if id, ok := dv.Pick(120, 48); ok {
    fmt.Println("hit node:", id)
}

// Read deduplicated warnings and scope rebuild counters
diag := dv.Diagnostics()
fmt.Printf("warnings=%d scope_rebuilds=%d\n", len(diag.Warnings), diag.ScopeRebuilds)

// Clear transient overrides or task history
dv.ClearAllOverrides()
dv.ClearTaskHistory()

// Verify incremental rendering matches a fresh full software rebuild within delta <= 2
if err := dv.AuditParity(2); err != nil {
    log.Printf("parity mismatch: %v", err)
}
```

When diagnostics and control servers are inactive (production builds without `ETCH_DEV` or `ETCH_PROBE_ADDR`), `ui.View` skips callsite capture, warning tracking, and `DevItemToNode` emission with zero overhead.

### Runtime `DevWarning` Codes

When diagnostics are active (automatically in `go tool etch dev --live` and `ui/uitest`, or via `dv.SetDiagnostics(true)`), Etch emits deduplicated warnings visible in the DevTools **Ctrl** tab, `go tool etch ctl warnings`, and `dv.Diagnostics().Warnings`:

| Code | Trigger | Fix |
| :--- | :--- | :--- |
| `layout_cycle` | `OnLayout` state mutation exceeded 3 relayout passes in one frame | Guard `State.Set` inside `OnLayout` so it only fires when bounds actually change. |
| `constraint_conflict` | Conflicting or non-finite size limits (`MinW > MaxW`, `MinH > MaxH`, `NaN`/`Inf`) | Ensure `MinW <= MaxW`, `MinH <= MaxH`, and all size bounds are finite. |
| `duplicate_ref` | The same `*ui.Ref` was bound to multiple nodes in the same build pass | Create a distinct `ui.UseRef(c)` / `ui.NewRef()` per target node. |
| `duplicate_use_key` | Duplicate `ui.Use` key under the same parent in a scope (disambiguated to avoid aliasing) | Provide distinct `ui.Key(...)` keys or wrap repeated items in `ui.For` / `ui.Scope`. |
| `hook_type_mismatch` | Conditional `Use` / `UseState` / `Task` shifted a positional hook slot onto a different Go type | Keep hooks unconditional at the top of a scope or guard conditional branches with `ui.Key(...)`. |
| `duplicate_key` | Duplicate sibling `ui.NodeKey` under the same parent | Use unique stable keys in `ui.For` / `ui.Key` (never duplicate IDs or unstable indices). |

---

## Appendix: `ETCHFRM2` Binary Wire Format

:::accordion
::accordion-item{title="Internal 6-section SHM frame layout used between Process B and Process A (unstable internal format)"}
Process B serializes each rendered scene into the double-buffered `mmap` shared-memory ring (`8 MiB` per slot default) using the 6-section **`ETCHFRM2`** wire format:

- **Section 0 (`SecHeader`, 168 B):** Magic `"ETCHFRM2"`, version `2`, flags (`Opaque`, `Release`, `HasDevNodes`, `HasRes`, `FullReset`), `FrameSeq`, `SnapGen`, `TimestampNS`, layout dimensions, DPI scale, clear color, and section directory.
- **Section 1 (`SecScenePools`):** Flat GPU primitive pools (`Items`, `Bounds`, `Params`, `Transforms`, `Clips`, `Glyphs`, `GlyphMetrics`, `CurveShapes/Bands/Indices/Segs`, `Brushes`, `GradStops`, `CustomBindings`, `Patches`, and dirty pool ranges).
- **Section 2 (`SecLayersSpans`):** `LayerOps`, draw `Spans`, `DirtyRects`, `CompositorLayers`, `OverlayLayers`, and `Anchors`.
- **Section 3 (`SecTelemetry`):** Per-frame runtime counters (`ItemCount`, `ActiveChannels`, `ActiveHoverLeases`, `BufferAgeHits`, `CullMode`, `RDGMode`, `ScratchRTBytes`, channel samples).
- **Section 4 (`SecDevItemToNode`):** Maps GPU primitive indices back to L2 `ui.NodeID` values for hit-picking and Pixel X-Ray (omitted in release frames).
- **Section 5 (`SecResources`):** Incremental atlas page deltas, image uploads, and external texture updates (stripped automatically when archiving frames into Process A's bounded `.etch-snap` history ring of 64 frames / 8 MiB).
::
:::

---

## See Also

- [CLI Reference (`etch`)](./cli-reference.md)
- [Automation, Control Plane & Probing (`etch ctl`)](./ctl-automation-and-probing.md)
- [Testing with `ui/uitest`](./testing-with-uitest.md)
- [Views, Scopes & State](../core/views-scopes-and-state.md)
- [Custom Shaders (AOT WGSL)](../graphics-and-shaders/shaders-wgsl-aot.md)
- [Architecture Overview](../getting-started/architecture.md)
- [API Reference: `ui.View.Dev()` (`DevView`)](../../reference/etch-and-ui-api.md#dev--diagnostics-devview) — Programmatic dev diagnostics and telemetry API.
