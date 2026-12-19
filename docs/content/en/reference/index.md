+++
title = "Etch 1.0 API Reference"
nav_title = "Overview & Conventions"
description = "Symbol-level API reference for Etch 1.0 (ekesti.dev/etch) plus ownership, thread-safety, panic, coordinate, color, and stability contracts."
badge = "v1.0"
+++

# Etch 1.0 API Reference

Exhaustive, source-verified API reference for **Etch 1.0** (`ekesti.dev/etch`) :badge[32 Public Packages]{variant="accent"} :badge[CGO_ENABLED=0]{variant="info"} :badge[Stable 1.x]{variant="tip"}.

For mental models and walkthroughs, start at [Getting Started](../guides/getting-started/index.md) or browse the [Conceptual Guides](#conceptual-guides).

## Reference Pages

:::cards{cols=2}
::card{title="Package Map & Import Rules" href="/reference/packages" badge="32 Pkgs" description="All 32 public packages, semantic tiers, and TestSemanticTierImportDAG rules."}
::
::card{title="Core & UI API" href="/reference/etch-and-ui-api" badge="etch · ui" description="App lifecycle, windows, flyouts, screens, retained View/Ctx/Scope/Memo, layout, styling, input, Canvas, motion, and DevView."}
::
::card{title="Motion & UITest API" href="/reference/motion-and-testing-api" badge="motion · uitest" description="Pure-Go springs, tweens, transitions, scroll physics, and the deterministic headless ui/uitest harness."}
::
::card{title="L3 Kit API" href="/reference/kit-api" badge="7 kit/* Pkgs" description="Headless L3 kit/* packages: control, edit, collection, nav, overlay, pane, and focus."}
::
::card{title="Graphics, System, Native & i18n API" href="/reference/gfx-sys-native-api" badge="gfx · sys · native" description="gfx/{geom,gpu,svg,text}, all 11 sys/* packages, native/{macos,windows,linux}, and i18n."}
::
:::

---

## Reference Entry Contract

Every package section across this reference follows one fixed layout:

1. Heading `## \`pkg\`` (e.g., `## \`etch\``, `## \`kit/control\``).
2. One metadata line: import path, 1–2 concise `:badge` pills (layer & thread rule), and companion guide link.
3. One-sentence package summary.
4. Uniform `Symbol | Signature | Notes` index tables, grouped `go` blocks for full API surface, and `::param-field` strictly for major config/options structs where defaults or constraints matter.
5. Critical invariants and traps in a concise `::callout` or bullet list.

---

## API Conventions

### Ownership, Lifetimes & Thread Boundary

::blueprint
+++
label = "Value lifetime tiers and thread-safety boundary in Etch"
grid = [56, 17]
parts = [
  { id = "ui_zone", kind = "region", at = [0.5, 0.5], size = [26.5, 16], label = "UI thread only (build / Draw)" },
  { id = "frame", at = [2, 2.5], size = [23.5, 3.8], label = "Per-frame build values", note = "*ui.Ctx · Handle · Float · *Canvas", accent = true },
  { id = "ref_ui", at = [2, 7.2], size = [23.5, 3.8], label = "UI-only Ref & View calls", note = "Ref.Focus/Bounds · State.Get" },
  { id = "main", at = [2, 11.9], size = [23.5, 3.6], label = "etch.App.Run()", note = "must run on main()", fill = "solid" },

  { id = "safe_zone", kind = "region", at = [29, 0.5], size = [26.5, 16], label = "Cross-frame / goroutine-safe" },
  { id = "plain", at = [30.5, 2.5], size = [23.5, 3.8], label = "Plain immutable values", note = "Size · Color literal · RectF · Spec" },
  { id = "retained", at = [30.5, 7.2], size = [23.5, 3.8], label = "Retained controllers", note = "State[T] · ScrollState · text.System", fill = "dots" },
  { id = "os_gpu", at = [30.5, 11.9], size = [23.5, 3.6], label = "OS & GPU handles", note = "Window · Flyout · View · ImageHandle", fill = "hatch" },
]
wires = [
  { from = "retained.w", to = "ref_ui.e", style = "signal", label = "Post / Set" },
  { from = "os_gpu.w", to = "main.e", style = "dashed", label = "marshal" },
]
+++
::

| Category | Representative Types | Lifetime & Thread Rule |
| :--- | :--- | :--- |
| Per-frame build values | `*ui.Ctx`, `ui.Handle`, reactive `ui.Float` / `ui.Color`, `*ui.Canvas` | Backed by frame scratch arenas; valid :hl[only during active build or `Draw`]{color="amber"}. Never store across frames or goroutines. |
| Plain immutable values | `ui.Size`, literal `ui.Color`, `ui.Edge`, `ui.TextStyle`, `geom.RectF`, `motion.SpringSpec`, `gpu.ShaderAsset` | No frame-arena pointers; safe to copy and share across frames and goroutines. |
| Retained controllers | `*ui.State[T]`, `*ui.Ref`, `*ui.ScrollState`, `*ui.SpringState`, `kit/*` controllers | Persist across frames. `New*` is caller-owned; `Use*` is scope-owned (auto-cleaned on unmount). |
| OS & runtime objects | `*etch.Window`, `*ui.Flyout`, `*ui.View`, `*shell.Tray` | Live until explicit close/destroy (`Close`, `Detach`, `Destroy`) or process exit. |
| GPU resource handles | `gpu.ImageHandle`, `gpu.MaterialHandle`, `gpu.TextureHandle` | Generational `uint32` handles scoped to a `*ui.View`; auto-freed on `View.Detach()` or early via `Delete*`. |

### Thread Safety Rules

| Scope | Rule | Notes |
| :--- | :--- | :--- |
| `etch` & `sys/*` | Goroutine-safe | `etch`'s `init()` calls `runtime.LockOSThread()`. **`etch.App.Run()` must be called from `main()`.** All other calls marshal automatically (or explicitly via `etch.RunOnMain`). Linux OS driver is **Wayland-only** (`WAYLAND_DISPLAY`); use `ui/uitest` for headless CI. |
| `ui` builders & `Draw` | UI-thread-only | `func(*ui.Ctx)`, `*ui.Ctx`, `ui.Handle`, `*ui.Canvas`, `State.Get(c)`, and `View.{Focus,Blur,SyncTextInput}`. |
| `*ui.Ref` | :hl[Only `RequestDraw()`]{color="amber"} is goroutine-safe | `Focus`, `ScrollIntoView`, `Blur`, `IsFocused`, `IsFocusVisible`, `FocusWithin`, and `Bounds` touch unprotected `View` fields; marshal via `view.Post`. |
| Goroutine-safe `ui` / `gfx/text` | Goroutine-safe | `*ui.State[T]` (`Peek`/`Set`/`Update`/`Touch`), `*ui.ScrollState`, `*ui.SpringState`, `Ref.RequestDraw()`, `gfx/text.System`, `*ui.View` (`Post`, `RequestFrame`, GPU upload/register/delete, `ActiveTasks`, `WaitTasks`). Prefer `ui.Task` for scope-bound async work. |

::callout
+++
type = "warning"
title = "Deadlocks, deferred GPU release & event handlers"
+++
- **`State[T].Update(fn)`:** Holds `State`'s mutex across `fn(&val)`. Calling `Peek`/`Set`/`Update`/`Touch` on the :hl[same `State` inside `fn` deadlocks immediately]{color="red"}; locking a second `State` risks lock-order inversion.
- **`OnRelease` callbacks:** Deleting or updating external textures/materials defers `OnRelease` until the GPU fence clears (**3-frame retire ring**). Do not assume synchronous execution or a specific thread.
- **Event handlers:** Window, menu, tray, and input callbacks run on the main/UI thread. Never block inside them; offload I/O to goroutines (`ui.Task`) and push updates via `State.Set`, `view.Post`, or `etch.RunOnMain`.
::

### Panic Recovery & Teardown

::callout
+++
type = "caution"
title = "No global panic recovery"
+++
Etch does **not** install `recover()` around UI builders, event handlers, timers (`Every`/`After`), `ui.Task` goroutines, `Window.Update`, `View.Post`, or `OnRelease` hooks — an unrecovered panic terminates the process. The only internal recovery boundaries are `sys/transfer.Lazy` providers (`transfer.ErrProviderPanic`) and `Selectable`'s clipboard write hook.
::

- `Window.Destroy()` and `App.Exit(code)` synchronously run `View.Detach()` (LIFO `ui.Use` disposers + canceling `ui.Task` contexts).
- :hl[`App.Exit(code)` skips `OnBeforeQuit`, `OnWillQuit`, and `OnQuit`]{color="amber"} and calls `os.Exit` without waiting for `ui.Task` goroutines. Use `App.Quit()` and call `view.WaitTasks(ctx)` in `OnWillQuit`/`OnQuit` to flush background work.

### Handle Validity, Sentinel Errors & Zero Values

| Item | Contract |
| :--- | :--- |
| `ui.Handle{}` | Invalid no-op (`Valid() == false`). All methods on an invalid `Handle` safely return an invalid `Handle`. |
| GPU handles & `gpu.ShaderAsset` | Zero value is invalid; all expose `.Valid() bool`. |
| `etch.ErrLoopStopped` | Main event loop has stopped (match with `errors.Is`). |
| `etch.ErrUnsupported` | Operation unsupported on the current OS, display server, or GPU backend. |
| `etch.ErrWindowClosed` | Target `*etch.Window` has been closed or destroyed. |
| `ui.Color{}` vs `ui.Transparent()` | Zero `ui.Color{}` is **unset/inherit** (`IsZero() == true`); `ui.Transparent()` is explicit zero-alpha clear (`IsZero() == false`). |
| `ui.Size(0)` | Equivalent to `ui.Auto` (intrinsic/content sizing). |
| Option structs | `WindowOptions{}`, `FlyoutOptions{}`, `ViewOptions{}`, and `kit/*` option structs apply idiomatic defaults when omitted. |
| Style decorators | Prefer plain Go functions `func(ui.Handle) ui.Handle` over mutable style structs. |

### Coordinates & Colors

- **DIP (default):** Window geometry (`WindowOptions`, `Window.Size`, `Display.Bounds`/`WorkArea`), layout lengths (`ui.Px`), `ui.Canvas`, `gfx/geom`, `sys/input` pointer coords, and `kit/*` metrics use top-left `(0, 0)` DIPs (`+X` right, `+Y` down). Layout edges snap to physical pixels during L1/L2 lowering.
- **Physical pixels / texels (explicit):** `Display.ScaleFactor`, `Ctx.Scale()`, and `Env.Scale` give DIP-to-physical scale. `View.UploadImageBytes`, `gpu.ExternalTextureDesc.{Width,Height}`, `WindowState.Pixel{X,Y,Width,Height}`, and `gpu.CustomFragInput.{LocalPx,SizePx}` operate in physical units.
- **Premultiplied alpha:** `ui.Color` is a pointer-free 20-byte **premultiplied extended-sRGB** value with a `ColorSpace` tag (`SRGB`, `DisplayP3`, `Oklab`) and reactive expression handle bits. Straight-alpha constructors (`RGBA`, `Hex`, `HexA`, `ParseHex`, `DisplayP3`, `Oklch`) premultiply automatically; use `PremulRGBA` only for already-premultiplied channels. `gpu.TexFormatRGBA8Premul`/`BGRA8Premul` and default `blend=premul` `.etch.wgsl` shaders expect premultiplied output (`vec4f(r*a, g*a, b*a, a)`).

### 1.0 Stability & Caveated Surface

`TestSemanticTierImportDAG` and `TestNoExportedInternalTypeLeaks` in [`imports_test.go`](https://github.com/ekesti/etch/blob/main/imports_test.go) enforce strict package boundaries and zero `internal/*` type leaks on every `go test` run.

| Surface | Status | Notes |
| :--- | :--- | :--- |
| All 32 public packages | :badge[Stable 1.x]{variant="tip"} | Covers `etch`, `ui`, `ui/uitest`, `motion`, `kit` + 7 `kit/*`, `gfx/*`, `sys/*`, `native/*`, `i18n`, `cmd/etch`. Backwards-compatible within 1.x. |
| `native/macos.SetWindowActiveAppearance` | :badge[Caveated]{variant="warning"} | Private AppKit SPI (`_setForceMainAppearance:`) — not permitted in Mac App Store submissions. |
| `gpu.ExternalTextureDesc.HasKeyedMutex` / `KeyedMutexKey` | :badge[Caveated]{variant="warning"} | Forward-compatibility fields; **unwired in 1.0** (D3D12 keyed-mutex sync not executed). |
| `sys/spelling` | :badge[Caveated]{variant="warning"} | Implemented on macOS (`NSSpellChecker`); safe no-ops (`Available() == false`) on Windows and Linux. |
| `ETCH_D3D12_ROV=1` | :badge[Experimental]{variant="note"} | Opt-in D3D12 Rasterizer Ordered Views path on Windows. |
| `internal/*` & private wire formats | :badge[Internal]{variant="danger"} | `internal/*`, outbound export hooks (`OffscreenTargetExporter`/`ExportPassReader`), `ETCHFRM2` SHM, and `etch ctl` JSON schema may change without notice. |

---

## Conceptual Guides

- [Getting Started](../guides/getting-started/index.md) — installation, quickstart, Notes app tutorial, architecture
- [Core App & UI](../guides/core/index.md) — windows, flyouts, scopes/state, layout, styling, input/focus/DnD, text
- [Motion & Kit](../guides/motion-and-kit/index.md) — springs/tweens, presence & FLIP, scroll/pan, L3 headless kit
- [Graphics & Shaders](../guides/graphics-and-shaders/index.md) — canvas, images/SVG, AOT WGSL shaders, external textures, GPU backends
- [Platform & System](../guides/platform-and-system/index.md) — menus, dialogs, clipboard, desktop shell, i18n, native escape hatches
- [Tooling & Testing](../guides/tooling-and-testing/index.md) — `go tool etch` CLI, live reload & DevTools, `go tool etch ctl`, `ui/uitest`
