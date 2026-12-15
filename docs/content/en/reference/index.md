+++
title = "Etch 1.0 API Reference"
nav_title = "Overview & Conventions"
description = "Exhaustive symbol-level API reference for Etch 1.0 (github.com/ekesti/etch) plus ownership, thread-safety, panic, coordinate, color, and stability contracts."
badge = "v1.0"
+++

# Etch 1.0 API Reference

This section is the exhaustive, symbol-level API reference for **Etch 1.0** (`github.com/ekesti/etch`) :badge[31 Public Packages]{variant="accent"} :badge[CGO_ENABLED=0]{variant="info"} :badge[Stable 1.x]{variant="tip"}. Every package, type, function, method, variable, and constant listed here is extracted directly from the Go source tree.

::callout
+++
type = "note"
title = "Looking for conceptual guides?"
+++
If you want mental models, walkthroughs, and end-to-end tutorials, start with [Getting Started](../guides/getting-started/index.md), or jump directly to any conceptual guide in the [Conceptual Documentation Map](#conceptual-documentation-map) below.
::

## Reference Pages

:::cards{cols=2}
::card{title="Package Map & Import Rules" href="/reference/packages" badge="31 Pkgs" description="All 31 public Etch packages, semantic layer/tier breakdown, and TestSemanticTierImportDAG boundary rules."}
::
::card{title="Core & UI API" href="/reference/etch-and-ui-api" badge="etch · ui" description="Application lifecycle, native windows, flyouts, screens, retained View/Ctx/Scope/Memo, layout, styling, input, Canvas, motion, and DevView."}
::
::card{title="Motion & UITest API" href="/reference/motion-and-testing-api" badge="motion · uitest" description="Pure-Go springs, tweens, transitions, scroll physics, and the deterministic headless ui/uitest harness."}
::
::card{title="L3 Kit API" href="/reference/kit-api" badge="7 kit/* Pkgs" description="All 7 headless L3 kit/* packages: control, edit, collection, nav, overlay, pane, and focus."}
::
::card{title="Graphics, System, Native & i18n API" href="/reference/gfx-sys-native-api" badge="gfx · sys · native" description="gfx/{geom,gpu,svg,text}, all 10 sys/* packages, native/{macos,windows,linux}, and i18n localization."}
::
:::

---

## API Conventions

The rules below apply consistently across all public Etch packages.

### 1. Ownership & Lifetimes

Etch splits values into **per-frame build values** and **retained controllers/handles**:

::param-field
+++
name = "Per-frame build values"
type = '*ui.Ctx | ui.Handle | reactive ui.Float / ui.Color | *ui.Canvas'
+++
Backed by per-frame scratch arenas. Valid **only** during the active build or `Draw` callback. Never store across frames or goroutines.
::

::param-field
+++
name = "Plain immutable values"
type = 'ui.Size | literal ui.Color | ui.Edge | ui.TextStyle | geom.RectF | motion.SpringSpec | gpu.ShaderAsset'
+++
Value types with no frame-arena references; safe to store, copy, and share across frames and goroutines.
::

::param-field
+++
name = "Retained controllers"
type = '*ui.State[T] | *ui.Ref | *ui.ScrollState | *ui.SpringState | kit/* state controllers'
+++
Persist across frames. Created via `New*` (caller-owned) or `Use*` (scope-owned, auto-cleaned on unmount).
::

::param-field
+++
name = "OS & runtime objects"
type = '*etch.Window | *ui.Flyout | *ui.View | *shell.Tray'
+++
Owned until explicitly closed/destroyed (`Window.Close`, `Flyout.Close`, `View.Detach`, `Tray.Destroy`) or process exit.
::

::param-field
+++
name = "GPU resource handles"
type = 'gpu.ImageHandle | gpu.MaterialHandle | gpu.TextureHandle'
+++
Generational `uint32` handles scoped to a `*ui.View`{.ts-type}. Auto-freed on `View.Detach()`; release early via `Delete*`. `gpu.ShaderAsset`{.ts-type} auto-registers and cleans up lazily.
::

### 2. Thread Safety & Main-Thread Rules

::param-field
+++
name = "Root etch & sys/* packages"
type = 'Goroutine-safe (except App.Run on main())'
+++
During `init()`, `etch` calls `runtime.LockOSThread()` to pin the main goroutine to the OS main thread (required by AppKit, Win32, and Wayland). **`etch.App.Run` must be called from `main()`.** Every other `etch` and `sys/*` function/method is goroutine-safe — off-main calls marshal to the main thread automatically (or marshal explicitly via `etch.RunOnMain`). On Linux, Etch's OS driver is **Wayland-only** (`WAYLAND_DISPLAY` required; use `ui/uitest` for headless Linux CI).
::

::param-field
+++
name = "ui package — strictly UI-thread-only"
type = 'UI-thread-only'
+++
- Build functions (`func(*ui.Ctx)`{.ts-type}), `*ui.Ctx`{.ts-type}, `ui.Handle`{.ts-type}, `*ui.Canvas`{.ts-type}, `State.Get(c)`, and `View.{Focus,Blur,SyncTextInput}` must run on the UI thread only.
- **`*ui.Ref` methods:** **Only `Ref.RequestDraw()` is goroutine-safe.** `Ref.Focus()`, `Ref.ScrollIntoView()`, `Ref.Blur()`, `Ref.IsFocused()`, `Ref.IsFocusVisible()`, `Ref.FocusWithin()`, and `Ref.Bounds()` read/mutate unprotected `View` fields and **must** run on the UI thread (marshal via `view.Post`).
::

::param-field
+++
name = "ui & gfx/text — goroutine-safe"
type = 'Goroutine-safe'
+++
- `*ui.State[T]`{.ts-type} (`Peek`/`Set`/`Update`/`Touch`), `*ui.ScrollState`{.ts-type}, `*ui.SpringState`{.ts-type}, `Ref.RequestDraw()`, and `gfx/text.System`{.ts-type}.
- `*ui.View`{.ts-type} (`Post`, `RequestFrame`, `UploadImage*`/`DeleteImage`, `Register`/`Update`/`DeleteTexture`, `Register`/`Update`/`DeleteMaterial`, `UseShader`, `ActiveTasks`/`WaitTasks`).
- For component-scoped async work, prefer `ui.Task` (auto-canceled when its key changes or the owning scope unmounts).
::

::callout
+++
type = "warning"
title = "Lock re-entrancy, OnRelease deferral & event handlers"
+++
- **Lock re-entrancy warning:** `State[T].Update(fn)` holds `State`'s mutex across `fn(&val)`. Calling `Peek`/`Set`/`Update`/`Touch` on the **same** `State` inside `fn` deadlocks immediately; locking a second `State` inside `fn` risks lock-order inversion.
- **`gpu` & `OnRelease` callbacks:** When deleting or updating an external texture or custom material, Etch defers `OnRelease` until the GPU fence completes (3-frame retire ring). Do not assume `OnRelease` runs synchronously or on a specific thread.
- **Event handlers:** Window, menu, tray, and UI input callbacks run on the main/UI thread. Never block inside them; offload I/O or CPU work to goroutines (`ui.Task`) and push results back via `State.Set`, `view.Post`, or `etch.RunOnMain`.
::

### 3. Panic Recovery & Teardown Contract

::callout
+++
type = "caution"
title = "No global panic recovery"
+++
Etch does **not** install `recover()` around UI builders, event handlers, timers (`ui.Every`/`ui.After`), `ui.Task` goroutines, `Window.Update`, `View.Post`, or `OnRelease` hooks — an unrecovered panic terminates the process.

The only internal recovery boundaries are `sys/transfer.Lazy` providers (converted to `transfer.ErrProviderPanic`) and `Selectable`'s clipboard write hook.
::

- **Teardown & background tasks:**
  - `Window.Destroy()` and `App.Exit(code)` synchronously run `View.Detach()` (invoking `ui.Use` disposers in LIFO order and canceling `ui.Task` contexts).
  - **`App.Exit(code)` skips `OnBeforeQuit`, `OnWillQuit`, and `OnQuit`**, and calls `os.Exit` immediately without waiting for `ui.Task` goroutines to finish.
  - Apps that need to flush background work cleanly on quit should use `App.Quit()` and call `view.WaitTasks(ctx)` inside `OnWillQuit` or `OnQuit`.

### 4. Handle Validity & Sentinel Errors

::param-field
+++
name = "ui.Handle"
type = 'Zero value is an invalid no-op'
+++
Zero value `ui.Handle{}` is an invalid no-op (`h.Valid() == false`). All styling, layout, and event methods on an invalid `Handle` are safe no-ops returning an invalid `Handle`.
::

::param-field
+++
name = "GPU handles & shaders"
type = 'gpu.ImageHandle | gpu.MaterialHandle | gpu.TextureHandle | gpu.ShaderAsset'
+++
All GPU handles and `gpu.ShaderAsset` use their zero value as invalid and expose `.Valid() bool`.
::

::param-field
+++
name = "Sentinel errors"
type = 'errors.Is(err, target)'
+++
- `etch.ErrLoopStopped` — main event loop has stopped.
- `etch.ErrUnsupported` — operation is unsupported on the current OS, windowing system, or GPU backend.
- `etch.ErrWindowClosed` — target `*etch.Window`{.ts-type} has been closed or destroyed.
::

### 5. Zero-Value Defaults

- **`ui.Color{}` vs `ui.Transparent()`:** Zero `ui.Color{}` means **unset / inherit** (`c.IsZero() == true`), whereas `ui.Transparent()` is an explicit zero-alpha color (`IsZero() == false`). Passing `ui.Color{}` to `Bg`/`Fg` inherits or leaves unset; `ui.Transparent()` explicitly clears it.
- **`ui.Size(0)`:** Zero value is `ui.Auto` (intrinsic/content sizing).
- **Option structs:** `etch.WindowOptions{}`, `etch.FlyoutOptions{}`, `ui.ViewOptions{}`, and `kit/*` option structs select idiomatic defaults when omitted.
- **Style decorators:** Prefer plain Go functions `func(ui.Handle) ui.Handle`{.ts-type} over mutable style structs.

### 6. Coordinates: DIP vs Physical Pixels

- **Device-Independent Points (DIP):** Window positions/sizes (`WindowOptions`, `Window.Size`, `Display.Bounds`/`WorkArea`), layout lengths (`ui.Px`), `ui.Canvas` geometry, `gfx/geom`, `sys/input` pointer positions, and `kit/*` metrics use **DIP** with `(0, 0)` at top-left (`+X` right, `+Y` down).
- **Physical pixels / texels** (explicitly labeled in APIs):
  - `Display.ScaleFactor`, `Ctx.Scale()`, and `Env.Scale` report DIP-to-physical scale (e.g., `2.0` on Retina / 200% HiDPI).
  - `View.UploadImageBytes` and `gpu.ExternalTextureDesc.Width` / `Height` operate in physical texels.
  - `WindowState.PixelX` / `PixelY` / `PixelWidth` / `PixelHeight` and `gpu.CustomFragInput.LocalPx` / `SizePx` operate in physical pixels.
- **Pixel snapping:** Etch snaps layout edges to the physical pixel grid during L1/L2 lowering to prevent blurry 1px borders at fractional DPI scales (125%, 150%).

### 7. Colors & Premultiplied Alpha

- `ui.Color`{.ts-type} is a pointer-free 20-byte value holding **premultiplied extended-sRGB** `(r, g, b, a float32)` channels, a `ColorSpace` tag (`ColorSpaceSRGB`, `ColorSpaceDisplayP3`, `ColorSpaceOklab`), and reactive expression handle bits.
- Straight-alpha constructors (`ui.RGBA`, `ui.Hex`, `ui.HexA`, `ui.ParseHex`, `ui.DisplayP3`, `ui.Oklch`) automatically premultiply RGB by alpha. Use `ui.PremulRGBA` only for already-premultiplied channels.
- **GPU textures & shaders:** `gpu.TexFormatRGBA8Premul` and `gpu.TexFormatBGRA8Premul` expect premultiplied texels. Custom `.etch.wgsl` shaders with default `blend=premul` must return `vec4f(r*a, g*a, b*a, a)` (see [WGSL AOT Shaders](../guides/graphics-and-shaders/shaders-wgsl-aot.md)).

### 8. 1.0 Stability, Compatibility & Experimental Surface

Etch enforces strict semantic-tier boundaries via automated tests (`TestSemanticTierImportDAG`, `TestNoExportedInternalTypeLeaks` in [`imports_test.go`](https://github.com/ekesti/etch/blob/main/imports_test.go), and `ui/api_freeze_test.go`). No public package may expose any `internal/*` type in an exported signature.

::param-field
+++
name = "All 31 public packages"
type = 'Stable 1.x'
+++
Covers `etch`, `ui`, `ui/uitest`, `motion`, `kit/*`, `gfx/*`, `sys/*`, `native/*`, `i18n`, and `cmd/etch`. Backwards-compatible within 1.x. Includes frozen `sys/input.TextInputClient` and `ui.Color` `IsZero`/`Transparent` invariants (`ui/api_freeze_test.go`).
::

::param-field
+++
name = "native/macos.SetWindowActiveAppearance"
type = 'Caveated'
+++
Uses private AppKit SPI (`_setForceMainAppearance:`) — **not permitted in Mac App Store submissions**.
::

::param-field
+++
name = "gpu.ExternalTextureDesc.HasKeyedMutex / KeyedMutexKey"
type = 'Caveated'
+++
Forward-compatibility fields; **unwired in 1.0** (D3D12 keyed-mutex sync is not yet executed).
::

::param-field
+++
name = "sys/spelling"
type = 'Caveated'
+++
Implemented on macOS (`NSSpellChecker`); safe no-ops (`Available() == false`) on Windows and Linux.
::

::param-field
+++
name = "ETCH_D3D12_ROV=1"
type = 'Experimental'
+++
Experimental opt-in D3D12 Rasterizer Ordered Views path on Windows.
::

::param-field
+++
name = "internal/* & private wire formats"
type = 'Internal'
+++
`internal/*` packages, outbound texture export (`OffscreenTargetExporter`/`ExportPassReader`), `ETCHFRM2` SHM wire format, and `etch ctl` JSON schema. Subject to change without notice; external modules must not depend on internal wire formats or unexported hooks.
::

---

## Conceptual Documentation Map

- [Getting Started](../guides/getting-started/index.md) — installation, quickstart, Notes app tutorial, architecture
- [Core App & UI](../guides/core/index.md) — windows, flyouts, scopes/state, layout, styling, input/focus/DnD, text
- [Motion & Kit](../guides/motion-and-kit/index.md) — springs/tweens, presence & FLIP, scroll/pan, L3 headless kit
- [Graphics & Shaders](../guides/graphics-and-shaders/index.md) — canvas, images/SVG, AOT WGSL shaders, external textures, GPU backends
- [Platform & System](../guides/platform-and-system/index.md) — menus, dialogs, clipboard, desktop shell, i18n, native escape hatches
- [Tooling & Testing](../guides/tooling-and-testing/index.md) — `go tool etch` CLI, live reload & DevTools, `go tool etch ctl`, `ui/uitest`
