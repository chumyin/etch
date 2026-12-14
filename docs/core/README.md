[Etch Docs](../README.md) › **Core App & UI**

# Core App and UI

The Core section documents the two foundational packages every Etch 1.0 desktop application builds on:

- **Root `etch` (`github.com/ekesti/etch`)** — Process lifecycle (`etch.App`), native event loop and main-thread dispatch, OS windows (`*etch.Window`), child flyouts (`etch.NewFlyout`), display metrics (`etch.Screen`), window state persistence, and native data drags.
- **Declarative UI `ui` (`github.com/ekesti/etch/ui`)** — Retained-arena node tree (`ui.View`, `*ui.Ctx`), fine-grained `ui.Scope`/`ui.Boundary` reactivity, `ui.State[T]`, Flex/Wrap/Grid/Custom layout, wide-gamut styling and GPU materials, input/focus/IME/DnD/accessibility, and native-shaped text backed by `gfx/text`.

---

## Mental Map of Core App & UI

```mermaid
flowchart TD
    App["etch.App (OS Main Thread Event Loop)"] --> Win["etch.Window & Screen / WindowState"]
    App --> Flyout["etch.NewFlyout (OS Child Windows & FitContent)"]
    Win -- "WindowOptions.Content: view.Content()" --> View["ui.View (Retained Arena Tree)"]
    View --> State["Scopes, Boundaries, ui.State, Context, ui.Task & Timers"]
    View --> Layout["Layout: Flex (Row/Col), Wrap, Grid, ZStack, Sticky, Custom, Viewport"]
    View --> Style["Styling & Chrome: Color, Brush, Border, Squircle, Shadows, Filters, Material"]
    View --> Input["Input, Focus Traps, IME, Drag & Drop, Accessibility"]
    View --> Text["Text, TextState, TextSource, RichText, Selectable -> gfx/text"]
    View --> Portal["In-Window ui.Portal & AnchorTo / c.OpenFlyout"]
```

### How the Pieces Connect

1. **One Main Thread, Thread-Safe Everything Else:** `etch` pins `main()` to the OS main thread and forwards cross-goroutine `Window` calls and `ui.State.Set` notifications automatically.
2. **Retained L2 Tree, Zero-Rebuild L1 Fast Paths:** Build your UI declaratively inside `ui.View`, isolate updates with `ui.Scope`/`ui.Boundary`/`ui.For`, and bypass Go rebuilds entirely for live text (`ui.TextState`), colors (`ui.StateColor`), hover transitions (`Handle.Interactive`), and GPU motion (`ui.Spring` + `Bind*`).
3. **Composable Go Functions, Not Template Languages:** Styling decorators are ordinary `func(ui.Handle) ui.Handle` functions; containers compose via `.Body(func() { ... })`; cleanup hooks attach deterministically via `ui.Use` (`Dispose()` / `Close() error`).

---

## Guides in This Section

| Guide | What You Will Learn |
| :--- | :--- |
| [Application Lifecycle and Windows](app-and-windows.md) | `etch.App`, `Run` & `WhenReady`, `WindowOptions`, runtime window properties & events, `WindowState`/`StateKey` persistence, `etch.Screen` multi-DPI metrics, active window appearance, main-thread dispatch (`view.Post`, `win.Update`, `RunOnMain`), teardown/panic contracts, graceful shutdown, and macOS Dock reopen. |
| [Flyouts and Portals](flyouts-and-portals.md) | OS-backed `etch.NewFlyout` & `c.OpenFlyout` windows (`FitContent`, placement flipping, native shadows & `NSPopover`, live-mode proxying) vs. in-window `ui.Portal` (z-order bands, modal/focus-trap edge cases), `Handle.AnchorTo`, and `Handle.Anchor`. |
| [Views, Scopes, and State](views-scopes-and-state.md) | Retained arena slabs, `ui.New` & `*ui.Ctx` lifetimes, `ui.Scope`/`ui.Boundary`/`ui.ScopeWhen`, `ui.State`/`ui.UseState`, `ui.Use` unmount cleanup, `ui.Key` & virtualized `ui.For`, `ui.Provide`/`ui.ProvideState`/`ui.Read`, `ui.Ref`, `ui.Task` async recipes, timers, thread-safety/reentrancy/panic matrix, and L2 vs. L1 update paths. |
| [Layout](layout.md) | Border-box & logical RTL padding, `Size` (`Px`, `Pct`, `Auto`, `Hug`, `Fill`, `Flex`, `Min`/`Max`, `Aspect`), Flex (`Row`/`Col`, alignment, gap, shrink), `Wrap`, CSS-style `Grid`, `ZStack`/floats/insets, scrollport rules, intrinsic caching, `RelayoutBoundary`, `ui.Custom`, `ui.Responsive`, and `ui.Viewport` vs. `ui.For`. |
| [Styling and Chrome](styling-and-chrome.md) | Extended-sRGB / Display P3 / Oklch `ui.Color`, gradient `ui.Brush`, borders, `CornerStyle` (circular, squircle, bevel), box shadows, opacity & `BlendMode` isolation, `Clip`, `BackdropBlur` & progressive blur filters, `ui.Material`, `c.Env()`, Light/Dark theme switching & custom design tokens, and `WithFg`/`WithTextStyle`/`WithDisabled` cascade. |
| [Input, Focus, IME, Drag & Drop, and Accessibility](input-focus-and-dnd.md) | Pointer/click/wheel/keyboard handlers, capture & hit-testing (`HitSlop`, `Opaque`, `PassThrough`, `PreserveFocus`), shortcuts, focus scopes & traps, `Handle.TextInput` IME composition, internal & native `sys/transfer` Drag & Drop, and `ui.Access` assistive trees & live regions. |
| [Text and Rich Text](text-and-rich-text.md) | `ui.Text`, `ui.TextState`, `ui.TextSource`, clickable `ui.RichText` spans, `Handle.Selectable` copy/selection, and `gfx/text` native shaping (CoreText / DirectWrite / Pango), word wrap & balancing, grapheme-safe ellipsis, incremental `DocLayout`, font registration/fallback, decorations, and vector glyph outlines. |

---

## See Also

- [Getting Started](../getting-started/README.md) — Installation, Quickstart, end-to-end Notes App tutorial, and Lavender architecture overview.
- [Motion and Kit](../motion-and-kit/README.md) — Springs, transitions, FLIP layout animations, scroll physics, and headless `kit` components.
- [Graphics and Shaders](../graphics-and-shaders/README.md) — 2D `ui.Canvas`, images/SVG, AOT `.etch.wgsl` shaders, external GPU textures, and backend performance.
- [Platform and System](../platform-and-system/README.md) — Menus, dialogs, clipboard, desktop shell/tray, `i18n` localization, and OS-specific `native/*` escape hatches.
- [Tooling and Testing](../tooling-and-testing/README.md) — `etch` CLI, `etch dev` live mode, `ctl` automation, and `ui/uitest` deterministic testing.
- [Reference](../reference/README.md) — Package map and complete public API indexes.
