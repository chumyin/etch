[Etch Docs](../README.md) › **API Reference**

# Etch 1.0 API Reference

This section is the exhaustive, symbol-level API reference for Etch 1.0 (`github.com/ekesti/etch`). Every package, type, function, method, variable, and constant listed here is extracted directly from the Go source tree.

> [!NOTE]
> Looking for guides, mental models, and end-to-end tutorials? Start with [Getting Started](../getting-started/README.md), or jump directly to a conceptual section below.

## Reference Pages

| Document | Scope | Companion Guides |
| --- | --- | --- |
| [Package Map & Import Rules](packages.md) | All 31 public Etch packages, layer/tier breakdown, and `TestSemanticTierImportDAG` rules | [Architecture](../getting-started/architecture.md) |
| [Core & UI API](etch-and-ui-api.md) | `github.com/ekesti/etch` and `github.com/ekesti/etch/ui` | [Core App & UI](../core/README.md) |
| [Motion & UITest API](motion-and-testing-api.md) | `github.com/ekesti/etch/motion` and `github.com/ekesti/etch/ui/uitest` | [Motion & Kit](../motion-and-kit/README.md), [Testing with UITest](../tooling-and-testing/testing-with-uitest.md) |
| [Kit API](kit-api.md) | All 7 headless L3 `kit/*` packages (`control`, `edit`, `collection`, `nav`, `overlay`, `pane`, `focus`) | [Kit Overview](../motion-and-kit/kit-overview.md) |
| [Graphics, System, Native & i18n API](gfx-sys-native-api.md) | `gfx/{geom,gpu,svg,text}`, all 10 `sys/*` packages, `native/{macos,windows,linux}`, and `i18n` | [Graphics & Shaders](../graphics-and-shaders/README.md), [Platform & System](../platform-and-system/README.md) |

---

## API Conventions

The rules below apply consistently across all public Etch packages.

### 1. Ownership & Lifetimes

Etch splits values into **per-frame build values** and **retained controllers/handles**:

| Category | Examples | Lifetime & Ownership Rules |
| --- | --- | --- |
| **Per-frame build values** | `*ui.Ctx`, `ui.Handle`, reactive `ui.Float`/`ui.Color`, `*ui.Canvas` | Backed by per-frame scratch arenas. Valid **only** during the active build or `Draw` callback. Never store across frames or goroutines. |
| **Plain immutable values** | `ui.Size`, literal `ui.Color`, `ui.Edge`, `ui.TextStyle`, `geom.RectF`, `motion.SpringSpec`, `gpu.ShaderAsset` | Value types with no frame-arena references; safe to store, copy, and share across frames and goroutines. |
| **Retained controllers** | `*ui.State[T]`, `*ui.Ref`, `*ui.ScrollState`, `*ui.SpringState`, `kit/*` state controllers | Persist across frames. Created via `New*` (caller-owned) or `Use*` (scope-owned, auto-cleaned on unmount). |
| **OS & runtime objects** | `*etch.Window`, `*ui.Flyout`, `*ui.View`, `*shell.Tray` | Owned until explicitly closed/destroyed (`Window.Close`, `Flyout.Close`, `View.Detach`, `Tray.Destroy`) or process exit. |
| **GPU resource handles** | `gpu.ImageHandle`, `gpu.MaterialHandle`, `gpu.TextureHandle` | Generational `uint32` handles scoped to a `*ui.View`. Auto-freed on `View.Detach()`; release early via `Delete*`. `gpu.ShaderAsset` auto-registers and cleans up lazily. |

### 2. Thread Safety & Main-Thread Rules

- **Root `etch` package:** During `init()`, `etch` calls `runtime.LockOSThread()` to pin the main goroutine to the OS main thread (required by AppKit, Win32, and Wayland). **`etch.App.Run` must be called from `main()`.**
  Every other `etch` and `sys/*` function/method is goroutine-safe — off-main calls marshal to the main thread automatically (or marshal explicitly via `etch.RunOnMain`).
  On Linux, Etch's OS driver is **Wayland-only** (`WAYLAND_DISPLAY` required; use `ui/uitest` for headless Linux CI).
- **`ui` package — strictly UI-thread-only:**
  - Build functions (`func(*ui.Ctx)`), `*ui.Ctx`, `ui.Handle`, `*ui.Canvas`, `State.Get(c)`, and `View.{Focus,Blur,SyncTextInput}` must run on the UI thread only.
  - **`*ui.Ref` methods:** **Only `Ref.RequestDraw()` is goroutine-safe.**
    `Ref.Focus()`, `Ref.ScrollIntoView()`, `Ref.Blur()`, `Ref.IsFocused()`, `Ref.IsFocusVisible()`, `Ref.FocusWithin()`, and `Ref.Bounds()` read/mutate unprotected `View` fields and **must** run on the UI thread (marshal via `view.Post`).
- **`ui` & `gfx/text` — goroutine-safe:**
  - `*ui.State[T]` (`Peek`/`Set`/`Update`/`Touch`), `*ui.ScrollState`, `*ui.SpringState`, `Ref.RequestDraw()`, and `gfx/text.System`.
  - `*ui.View` (`Post`, `RequestFrame`, `UploadImage*`/`DeleteImage`, `Register`/`Update`/`DeleteTexture`, `Register`/`Update`/`DeleteMaterial`, `UseShader`, `ActiveTasks`/`WaitTasks`).
  - **Lock re-entrancy warning:** `State[T].Update(fn)` holds `State`'s mutex across `fn(&val)`. Calling `Peek`/`Set`/`Update`/`Touch` on the **same** `State` inside `fn` deadlocks immediately; locking a second `State` inside `fn` risks lock-order inversion.
  - For component-scoped async work, prefer `ui.Task` (auto-canceled when its key changes or the owning scope unmounts).
- **`gpu` & `OnRelease` callbacks:** When deleting or updating an external texture or custom material, Etch defers `OnRelease` until the GPU fence completes (3-frame retire ring). Do not assume `OnRelease` runs synchronously or on a specific thread.
- **Event handlers:** Window, menu, tray, and UI input callbacks run on the main/UI thread. Never block inside them; offload I/O or CPU work to goroutines (`ui.Task`) and push results back via `State.Set`, `view.Post`, or `etch.RunOnMain`.

### 3. Panic Recovery & Teardown Contract

- **No global panic recovery:** Etch does **not** install `recover()` around UI builders, event handlers, timers (`ui.Every`/`ui.After`), `ui.Task` goroutines, `Window.Update`, `View.Post`, or `OnRelease` hooks — an unrecovered panic terminates the process.
  The only internal recovery boundaries are `sys/transfer.Lazy` providers (converted to `transfer.ErrProviderPanic`) and `Selectable`'s clipboard write hook.
- **Teardown & background tasks:**
  - `Window.Destroy()` and `App.Exit(code)` synchronously run `View.Detach()` (invoking `ui.Use` disposers in LIFO order and canceling `ui.Task` contexts).
  - **`App.Exit(code)` skips `OnBeforeQuit`, `OnWillQuit`, and `OnQuit`**, and calls `os.Exit` immediately without waiting for `ui.Task` goroutines to finish.
  - Apps that need to flush background work cleanly on quit should use `App.Quit()` and call `view.WaitTasks(ctx)` inside `OnWillQuit` or `OnQuit`.

### 4. Handle Validity & Sentinel Errors

- **`ui.Handle`:** Zero value `ui.Handle{}` is an invalid no-op (`h.Valid() == false`). All styling, layout, and event methods on an invalid `Handle` are safe no-ops returning an invalid `Handle`.
- **GPU handles & shaders:** `gpu.ImageHandle`, `gpu.MaterialHandle`, `gpu.TextureHandle`, and `gpu.ShaderAsset` use their zero value as invalid and expose `.Valid() bool`.
- **Sentinel errors** (match with `errors.Is`):
  - `etch.ErrLoopStopped` — main event loop has stopped.
  - `etch.ErrUnsupported` — operation is unsupported on the current OS, windowing system, or GPU backend.
  - `etch.ErrWindowClosed` — target `*etch.Window` has been closed or destroyed.

### 5. Zero-Value Defaults

- **`ui.Color{}` vs `ui.Transparent()`:** Zero `ui.Color{}` means **unset / inherit** (`c.IsZero() == true`), whereas `ui.Transparent()` is an explicit zero-alpha color (`IsZero() == false`). Passing `ui.Color{}` to `Bg`/`Fg` inherits or leaves unset; `ui.Transparent()` explicitly clears it.
- **`ui.Size(0)`:** Zero value is `ui.Auto` (intrinsic/content sizing).
- **Option structs:** `etch.WindowOptions{}`, `etch.FlyoutOptions{}`, `ui.ViewOptions{}`, and `kit/*` option structs select idiomatic defaults when omitted.
- **Style decorators:** Prefer plain Go functions `func(ui.Handle) ui.Handle` over mutable style structs.

### 6. Coordinates: DIP vs Physical Pixels

- **Device-Independent Points (DIP):** Window positions/sizes (`WindowOptions`, `Window.Size`, `Display.Bounds`/`WorkArea`), layout lengths (`ui.Px`), `ui.Canvas` geometry, `gfx/geom`, `sys/input` pointer positions, and `kit/*` metrics use **DIP** with `(0, 0)` at top-left (`+X` right, `+Y` down).
- **Physical pixels / texels** (explicitly labeled in APIs):
  - `Display.ScaleFactor`, `Ctx.Scale()`, and `Env.Scale` report DIP-to-physical scale (e.g., `2.0` on Retina / 200% HiDPI).
  - `View.UploadImageBytes` and `gpu.ExternalTextureDesc.Width` / `Height` operate in physical texels.
  - `WindowState.PixelX` / `PixelY` / `PixelWidth` / `PixelHeight` and `gpu.CustomFragInput.LocalPx` / `SizePx` operate in physical pixels.
- **Pixel snapping:** Etch snaps layout edges to the physical pixel grid during L1/L2 lowering to prevent blurry 1px borders at fractional DPI scales (125%, 150%).

### 7. Colors & Premultiplied Alpha

- `ui.Color` is a pointer-free 20-byte value holding **premultiplied extended-sRGB** `(r, g, b, a float32)` channels, a `ColorSpace` tag (`ColorSpaceSRGB`, `ColorSpaceDisplayP3`, `ColorSpaceOklab`), and reactive expression handle bits.
- Straight-alpha constructors (`ui.RGBA`, `ui.Hex`, `ui.HexA`, `ui.ParseHex`, `ui.DisplayP3`, `ui.Oklch`) automatically premultiply RGB by alpha. Use `ui.PremulRGBA` only for already-premultiplied channels.
- **GPU textures & shaders:** `gpu.TexFormatRGBA8Premul` and `gpu.TexFormatBGRA8Premul` expect premultiplied texels. Custom `.etch.wgsl` shaders with default `blend=premul` must return `vec4f(r*a, g*a, b*a, a)` (see [WGSL AOT Shaders](../graphics-and-shaders/shaders-wgsl-aot.md)).

### 8. 1.0 Stability, Compatibility & Experimental Surface

Etch enforces strict semantic-tier boundaries via automated tests (`TestSemanticTierImportDAG`, `TestNoExportedInternalTypeLeaks` in `imports_test.go`, and `ui/api_freeze_test.go`). No public package may expose any `internal/*` type in an exported signature.

| Tier | Surface | Contract & Caveats |
| --- | --- | --- |
| **Stable 1.x** | All 31 public packages (`etch`, `ui`, `ui/uitest`, `motion`, `kit/*`, `gfx/*`, `sys/*`, `native/*`, `i18n`, `cmd/etch`) | Backwards-compatible within 1.x. Includes frozen `sys/input.TextInputClient` and `ui.Color` `IsZero`/`Transparent` invariants (`ui/api_freeze_test.go`). |
| **Platform-Conditional / Caveated** | `native/macos.SetWindowActiveAppearance` | Uses private AppKit SPI (`_setForceMainAppearance:`) — **not permitted in Mac App Store submissions**. |
| | `gpu.ExternalTextureDesc.HasKeyedMutex` / `KeyedMutexKey` | Forward-compatibility fields; **unwired in 1.0** (D3D12 keyed-mutex sync is not yet executed). |
| | `sys/spelling` | Implemented on macOS (`NSSpellChecker`); safe no-ops (`Available() == false`) on Windows and Linux. |
| | `ETCH_D3D12_ROV=1` | Experimental opt-in D3D12 Rasterizer Ordered Views path on Windows. |
| **Internal / Unstable** | `internal/*` packages, outbound texture export (`OffscreenTargetExporter`/`ExportPassReader`), `ETCHFRM2` SHM wire format, `etch ctl` JSON schema | Subject to change without notice; external modules must not depend on internal wire formats or unexported hooks. |

---

## Conceptual Documentation Map

- [Getting Started](../getting-started/README.md) — installation, quickstart, Notes app tutorial, architecture
- [Core App & UI](../core/README.md) — windows, flyouts, scopes/state, layout, styling, input/focus/DnD, text
- [Motion & Kit](../motion-and-kit/README.md) — springs/tweens, presence & FLIP, scroll/pan, L3 headless kit
- [Graphics & Shaders](../graphics-and-shaders/README.md) — canvas, images/SVG, AOT WGSL shaders, external textures, GPU backends
- [Platform & System](../platform-and-system/README.md) — menus, dialogs, clipboard, desktop shell, i18n, native escape hatches
- [Tooling & Testing](../tooling-and-testing/README.md) — `etch` CLI, live reload & DevTools, `etch ctl`, `ui/uitest`
