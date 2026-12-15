+++
title = "Core App and UI"
nav_title = "Core App & UI"
description = "Foundational guides for root etch process/window lifecycle and declarative ui retained-arena views, scopes, layout, styling, text, input, and portals."
badge = "L2 UI"
collapsed = true
+++

# Core App and UI

The Core section documents the two foundational packages every Etch 1.0 desktop application builds on:

- **Root `etch`** (`github.com/ekesti/etch`) — Process lifecycle (`etch.App`), native event loop and main-thread dispatch, OS windows (`*etch.Window`{.ts-type}), child flyouts (`etch.NewFlyout`), display metrics (`etch.Screen`), window state persistence, and native data drags.
- **Declarative UI `ui`** (`github.com/ekesti/etch/ui`) — Retained-arena node tree (`ui.View`, `*ui.Ctx`{.ts-type}), fine-grained `ui.Scope`/`ui.Memo` reactivity, `ui.State[T]`{.ts-type}, Flex/Wrap/Grid/Custom layout, wide-gamut styling and GPU materials, input/focus/IME/DnD/accessibility, and native-shaped text backed by `gfx/text`.

## Mental Map of Core App & UI

```mermaid
flowchart TD
    App["etch.App (OS Main Thread Event Loop)"] --> Win["etch.Window & Screen / WindowState"]
    App --> Flyout["etch.NewFlyout (OS Child Windows & FitContent)"]
    Win -- "WindowOptions.Content: view.Content()" --> View["ui.View (Retained Arena Tree)"]
    View --> State["Scopes, Memo, ui.State, Context, ui.Task & Timers"]
    View --> Layout["Layout: Flex (Row/Col), Wrap, Grid, ZStack, Sticky, Custom, Viewport"]
    View --> Style["Styling & Chrome: Color, Brush, Border, Squircle, Shadows, Filters, Material"]
    View --> Input["Input, Focus Traps, IME, Drag & Drop, Accessibility"]
    View --> Text["Text, TextState, TextSource, RichText, Selectable -> gfx/text"]
    View --> Portal["In-Window ui.Portal & AnchorTo / c.OpenFlyout"]
```

### How the Pieces Connect

1. **One Main Thread, Thread-Safe Everything Else:** `etch` pins `main()` to the OS main thread and forwards cross-goroutine `Window` calls and `ui.State.Set` notifications automatically.
2. **Retained L2 Tree, Zero-Rebuild L1 Fast Paths:** Build your UI declaratively inside `ui.View`, isolate updates with `ui.Scope`/`ui.Memo`/`ui.For`, and bypass Go rebuilds entirely for live text (`ui.TextState`), colors (`ui.StateColor`), hover transitions (`Handle.Interactive`), and GPU motion (`ui.Spring` + `Bind*`).
3. **Composable Go Functions, Not Template Languages:** Styling decorators are ordinary `func(ui.Handle) ui.Handle`{.ts-type} functions; containers compose via `.Body(func() { ... })`; cleanup hooks attach deterministically via `ui.Use` (`Dispose()` / `Close() error`).

## Guides in This Section

:::cards{cols=2}
::card{title="Application Lifecycle and Windows" href="/guides/core/app-and-windows" badge="etch" description="etch.App, Run & WhenReady, WindowOptions, runtime window properties & events, WindowState/StateKey persistence, etch.Screen multi-DPI metrics, active window appearance, main-thread dispatch, teardown/panic contracts, graceful shutdown, and macOS Dock reopen."}
::
::card{title="Views, Scopes, and State" href="/guides/core/views-scopes-and-state" badge="L2" description="Retained arena slabs, ui.New & *ui.Ctx lifetimes, ui.Scope/ui.Memo, auto-subscribed c.Env(), ui.State/ui.UseState, ui.Use unmount cleanup, ui.Key & virtualized ui.For, ui.Provide/ContextKey.Get, ui.Ref, ui.Task async recipes, timers, thread-safety matrix, and L2 vs. L1 update paths."}
::
::card{title="Layout" href="/guides/core/layout" badge="Layout" description="Border-box & logical RTL padding, Size (Px, Pct, Auto, Hug, Fill, Flex, Min/Max, Aspect), Flex (Row/Col, alignment, gap, shrink), Wrap, CSS-style Grid, ZStack/floats/insets, scrollport rules, intrinsic caching, RelayoutBoundary, ui.Custom, ui.Responsive, and ui.Viewport vs. ui.For."}
::
::card{title="Styling and Chrome" href="/guides/core/styling-and-chrome" badge="Visuals" description="Extended-sRGB / Display P3 / Oklch ui.Color, gradient ui.Brush, borders, CornerStyle (circular, squircle, bevel), box shadows, opacity & BlendMode isolation, Clip, BackdropBlur & progressive blur filters, ui.Material, c.Env(), Light/Dark theme switching & design tokens, and WithFg/WithTextStyle/WithDisabled cascade."}
::
::card{title="Text and Rich Text" href="/guides/core/text-and-rich-text" badge="Typography" description="ui.Text, ui.TextState, ui.TextSource, clickable ui.RichText spans, Handle.Selectable copy/selection, and gfx/text native shaping (CoreText / DirectWrite / Pango), word wrap & balancing, grapheme-safe ellipsis, incremental DocLayout, font registration/fallback, decorations, and vector glyph outlines."}
::
::card{title="Input, Focus, IME, DnD & Accessibility" href="/guides/core/input-focus-and-dnd" badge="Interaction" description="Pointer/click/wheel/keyboard handlers, capture & hit-testing (HitSlop, Opaque, PassThrough, PreserveFocus), shortcuts, focus scopes & traps, Handle.TextInput IME composition, internal & native sys/transfer Drag & Drop, and ui.Access assistive trees & live regions."}
::
::card{title="Flyouts and Portals" href="/guides/core/flyouts-and-portals" badge="Overlays" description="OS-backed etch.NewFlyout & c.OpenFlyout windows (FitContent, placement flipping, native shadows & NSPopover, live-mode proxying) vs. in-window ui.Portal (z-order bands, modal/focus-trap edge cases), Handle.AnchorTo, and Handle.Anchor."}
::
:::

## See Also

- [Getting Started](../getting-started/index.md) — Installation, Quickstart, end-to-end Notes App tutorial, and Etch architecture overview.
- [Motion and Kit](../motion-and-kit/index.md) — Springs, transitions, FLIP layout animations, scroll physics, and headless `kit` components.
- [Graphics and Shaders](../graphics-and-shaders/index.md) — 2D `ui.Canvas`, images/SVG, AOT `.etch.wgsl` shaders, external GPU textures, and backend performance.
- [Platform and System](../platform-and-system/index.md) — Menus, dialogs, clipboard, desktop shell/tray, `i18n` localization, and OS-specific `native/*` escape hatches.
- [Tooling and Testing](../tooling-and-testing/index.md) — `etch` CLI (`go tool etch`), `go tool etch dev` live mode, `go tool etch ctl` automation, and `ui/uitest` deterministic testing.
- [Reference](../../reference/index.md) — Package map and complete public API indexes.
