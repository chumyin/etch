+++
title = "Core App and UI"
nav_title = "Core App & UI"
description = "Foundational guides for root etch process/window lifecycle and declarative ui retained-arena views, scopes, layout, styling, text, input, and portals."
badge = "L2 UI"
collapsed = true
+++

# Core App and UI

Foundational packages every Etch app imports: **`etch`** (`ekesti.dev/etch` — process, windows, flyouts, screens) and **`ui`** (`ekesti.dev/etch/ui` — retained-arena views, scopes, layout, styling, input, text) :badge[L2]{variant="info"}.

::blueprint
+++
label = "Core architecture map: etch.App manages Window, Screen, and Flyout, which host ui.View containing Scopes/State/Layout, Styling/Chrome/Portals, and Input/Focus/DnD/Text."
grid = [52, 13]
parts = [
  { id = "app", at = [0.5, 4.5], size = [8.5, 4], label = "etch.App", note = "main thread", fill = "solid" },
  { id = "win", at = [12, 4.5], size = [10, 4], label = "Window · Flyout", note = "Screen metrics" },
  { id = "view", at = [25, 4.5], size = [8.5, 4], label = "ui.View", note = "retained arena", accent = true },
  { id = "core", at = [36.5, 0.8], size = [15, 3.2], label = "Scopes · State · Layout", note = "L2 reactivity" },
  { id = "look", at = [36.5, 4.9], size = [15, 3.2], label = "Styling · Chrome · Portals", note = "materials · z-order" },
  { id = "io", at = [36.5, 9.0], size = [15, 3.2], label = "Input · Focus · DnD · Text", note = "IME · a11y · shaping" },
]
wires = [
  { from = "app.e", to = "win.w", style = "signal" },
  { from = "win.e", to = "view.w", style = "signal" },
  { from = "view.e", to = "core.w" },
  { from = "view.e", to = "look.w" },
  { from = "view.e", to = "io.w" },
]
+++
::

1. :hl[One main thread, thread-safe everywhere else]{color="accent"} — `etch` locks `main()` to the OS main thread and marshals cross-goroutine calls and `ui.State.Set` automatically.
2. **Retained L2, zero-rebuild L1 motion** — Isolate rebuilds with `ui.Scope`/`Memo`/`For`/`ForN`; run 60–120 Hz transitions directly on GPU via `Handle.Animate`, `Handle.Interactive`, `ui.Presence`, and `Handle.Bind`.
3. **Plain Go composition** — Decorators are `func(ui.Handle) ui.Handle`; zero-value embeddable `State`/`Ref`/`ScrollState` group into `ui.Use[T](c)` with LIFO `Dispose()` / `Close() error` and conditional-safe `Handle.OnUnmount`.

## Guides

:::cards{cols=2}
::card{title="App & Windows" href="/guides/core/app-and-windows" badge="etch" description="etch.App, WhenReady/Run, WindowOptions, runtime props & events, StateKey persistence, Screen DPI, main-thread dispatch, shutdown, and Dock reopen."}
::
::card{title="Views, Scopes & State" href="/guides/core/views-scopes-and-state" badge="L2" description="Retained slabs, ui.New, Scope/Memo, c.Env(), zero-value embeddable State/Ref/ScrollState, ui.Use[T], Key & virtualized For/ForN, Provide, targeted focus, Task, WakeAfter, and thread safety."}
::
::card{title="Layout" href="/guides/core/layout" badge="Layout" description="Border-box & RTL padding, Size modes, Flex (Row/Col), Wrap, Grid, ZStack/Float/Inset, scrollports, caching, CustomLayout, responsive breakpoints, and virtualized For/ForN."}
::
::card{title="Styling & Chrome" href="/guides/core/styling-and-chrome" badge="Visuals" description="Extended-sRGB/P3/Oklch Color, Brush, Border, CornerStyle, Shadow, BlendMode, Clip, backdrop/progressive blur, Material, c.Env(), theming, and cascades."}
::
::card{title="Text & Rich Text" href="/guides/core/text-and-rich-text" badge="Typography" description="ui.Text, TextSource, clickable RichText, Selectable, and gfx/text (CoreText/DirectWrite/Pango) shaping, wrap/balance, DocLayout, and glyph outlines."}
::
::card{title="Input, Focus & DnD" href="/guides/core/input-focus-and-dnd" badge="Interaction" description="Pointer/wheel/key routing, capture & hit-testing, shortcuts, focus traps, Handle.TextInput IME, internal & native sys/transfer DnD, and ui.Access."}
::
::card{title="Flyouts & Portals" href="/guides/core/flyouts-and-portals" badge="Overlays" description="OS-backed etch.NewFlyout / c.OpenFlyout (FitContent, flipping, NSPopover, live proxy) vs. in-window Handle.Portal (z-order, modal/focus-trap, AnchorRef), OnLayout & OnUnmount."}
::
:::

## See Also

- [Getting Started](../getting-started/index.md) · [Motion & Kit](../motion-and-kit/index.md) · [Graphics & Shaders](../graphics-and-shaders/index.md)
- [Platform & System](../platform-and-system/index.md) · [Tooling & Testing](../tooling-and-testing/index.md) · [Reference](../../reference/index.md)
