+++
title = "Etch 1.0 Documentation"
nav_title = "Overview"
description = "Native cross-platform desktop UI framework for pure Go (CGO_ENABLED=0) on Metal, Direct3D 12, Vulkan 1.3, and Software."
badge = "v1.0"
+++

# Etch 1.0 Documentation

Pure-Go native desktop UI framework (`ekesti.dev/etch`, `CGO_ENABLED=0`, Go 1.27.3+) rendering on **Metal**, **Direct3D 12**, **Vulkan 1.3**, and deterministic **Software** (Wayland-only on Linux).

- **Native OS integration without CGO:** Windows, menus, dialogs, clipboard, accessibility, and text shaping with no Electron, webview, or C compiler.
- **Scoped UI and display-rate motion:** Retained `ui.Scope`/`ui.Memo`, reactive `ui.State[T]`, Flex/Wrap/Grid layout, headless `kit/*` widgets, AOT `*.etch.wgsl` shaders, and compositor-stepped GPU motion with zero UI rebuilds.
- **Integrated tooling:** `go tool etch dev --live` hot reload, DevTools (`F12`), `go tool etch ctl` inspection, headless `ui/uitest` in `go test`, and pure-Go `.app`/`.exe`/`.deb`/`.tar.gz` packaging.

New to Etch? Start with [Installation](./guides/getting-started/installation.md) and the 25-line [Quickstart](./guides/getting-started/quickstart.md).

::callout
+++
type = "tip"
title = "AI coding agents"
+++
Start with [llms.txt](https://github.com/ekesti/etch/blob/main/llms.txt) and the [AI Agent Guide](./agent-guide.md) (canonical import map, anti-hallucination lookup, hard invariants, and autonomous verification loop). Press :kbd[/] or :kbd[⌘] :kbd[K] to search.
::

## Documentation tracks

:::cards{cols=2}
::card{title="Getting Started" href="/guides/getting-started" badge="Start" description="Install Go 1.27.3+, build your first 25-line window, and complete the multi-pane Notes app tutorial."}
::
::card{title="Core App and UI" href="/guides/core" badge="L2 UI" description="etch.App, windows, flyouts, ui.Scope/Memo, reactive state, layout, styling, rich text, input, IME, and a11y."}
::
::card{title="Motion and Scrolling" href="/guides/motion" badge="L1" description="ChannelBank springs and tweens, Presence enter/exit, FLIP layout transitions, inertial scroll, sticky headers, and pan gestures."}
::
::card{title="Headless Kit" href="/guides/kit" badge="L3 Kit" description="Unstyled, accessible widgets across 7 kit/* packages: control, edit, collection, nav, overlay, focus, and pane."}
::
::card{title="Graphics and Shaders" href="/guides/graphics-and-shaders" badge="L0 GPU" description="Retained ui.Canvas, PNG/JPEG/SVG assets, AOT *.etch.wgsl shaders, external textures, and backend performance."}
::
::card{title="Platform and System" href="/guides/platform-and-system" badge="Zero-CGO" description="Native menus, dialogs, clipboard, DnD, tray, notifications, keychain, updater, i18n/RTL, and OS escape hatches."}
::
::card{title="Tooling and Testing" href="/guides/tooling-and-testing" badge="DX" description="Live reload, DevTools (F12), etch ctl probing, headless ui/uitest, and troubleshooting."}
::
::card{title="API Reference" href="/reference" badge="Reference" description="Architecture deep dive, package map, exported Go signatures across all 32 public packages, and CLI reference."}
::
:::

## Package and layer map

Imports flow strictly downward and are enforced on every `go test` by `TestSemanticTierImportDAG` in [`imports_test.go`](https://github.com/ekesti/etch/blob/main/imports_test.go). See [Architecture](./reference/architecture.md) for the frame lifecycle and [Package Map](./reference/packages.md) for every package rule.

::blueprint
+++
label = "Etch package layers and strict acyclic import DAG. kit/* and ui/uitest sit on public APIs only; cmd/etch runs and probes the app externally."
grid = [58, 19.6]
parts = [
  { id = "core", kind = "region", at = [13, 0.5], size = [32, 17.5], label = "imports point down · TestSemanticTierImportDAG" },
  { id = "kit", at = [14.5, 2.2], size = [29, 2.5], label = "L3 · kit/*", note = "control · edit · collection · nav · overlay · pane · focus", fill = "dots" },
  { id = "etch", at = [14.5, 6.2], size = [11.5, 2.5], label = "etch", note = "App · Window · Flyout" },
  { id = "ui", at = [27.5, 6.2], size = [16, 2.5], label = "L2 · ui", note = "Scope · State · Layout · Canvas", accent = true },
  { id = "sys", at = [14.5, 10.2], size = [11.5, 2.5], label = "sys/* · i18n", note = "menu · dialog · shell · updater" },
  { id = "motion", at = [27.5, 10.2], size = [8, 2.5], label = "L1 · motion", note = "specs · scroll", fill = "grid" },
  { id = "native", at = [36.5, 10.2], size = [7, 2.5], label = "native/*", note = "OS stubs" },
  { id = "gfx", at = [14.5, 14.2], size = [20.5, 2.5], label = "L0 · gfx/*", note = "geom · gpu · svg · text", fill = "hatch" },
  { id = "gpu", at = [36.5, 14.2], size = [7, 2.5], label = "GPU / OS", note = "VK·DX·M·SW", fill = "solid" },
  { id = "cli", at = [0.5, 6.2], size = [10, 2.5], label = "cmd/etch", note = "dev · ctl · build" },
  { id = "uitest", at = [47.5, 6.2], size = [10, 2.5], label = "ui/uitest", note = "headless test", accent = true },
]
wires = [
  { from = "cli.e", to = "etch.w", style = "dashed", label = "runs" },
  { from = "uitest.w", to = "ui.e", style = "signal", label = "drives" },
  { from = "kit.s:0.198", to = "etch.n:0.5" },
  { from = "kit.s:0.724", to = "ui.n:0.5" },
  { from = "etch.s:0.5", to = "sys.n:0.5" },
  { from = "ui.s:0.25", to = "motion.n:0.5" },
  { from = "sys.s:0.5", to = "gfx.n:0.28" },
  { from = "motion.s:0.5", to = "gfx.n:0.83" },
  { from = "motion.w", to = "sys.e", style = "dashed" },
  { from = "native.s:0.5", to = "gpu.n:0.5", style = "dashed" },
]
dims = [
  { from = [14.5, 18.6], to = [43.5, 18.6], label = "no internal/* imports from app or kit/*", offset = 0, accent = true },
]
+++
::

## Feature-to-docs quick finder

| Task / Goal | Guide | API Reference |
| :--- | :--- | :--- |
| Install Go 1.27.3+, `go tool etch`, and `etch.json` | [Installation](./guides/getting-started/installation.md) | [CLI Reference](./reference/cli.md) |
| First window and counter app | [Quickstart](./guides/getting-started/quickstart.md) | [`etch` and `ui`](./reference/etch-and-ui-api.md) |
| Complete multi-pane desktop app | [Notes App Tutorial](./guides/getting-started/tutorial-notes-app.md) | [Package Map](./reference/packages.md) |
| Scroll traps, 0px boxes, stale UI, and `DevWarning` codes | [Troubleshooting](./guides/tooling-and-testing/troubleshooting.md) | [Live Mode and DevTools](./guides/tooling-and-testing/live-mode-and-devtools.md) |
| Background work (`ui.Task`, `State.Set`, `root.Post`) | [Roots, Scopes, and State](./guides/core/roots-scopes-and-state.md) · [App and Windows](./guides/core/app-and-windows.md) | [`etch` and `ui`](./reference/etch-and-ui-api.md) |
| Windows, DPI screens, and `StateKey` persistence | [App and Windows](./guides/core/app-and-windows.md) | [`etch` and `ui`](./reference/etch-and-ui-api.md) |
| OS flyouts, portals, dialogs, and focus traps | [Flyouts and Portals](./guides/core/flyouts-and-portals.md) · [Overlays and Focus](./guides/kit/overlays-and-focus.md) | [`etch` and `ui`](./reference/etch-and-ui-api.md) · [L3 Kit](./reference/kit-api.md) |
| Rebuilds, memoization, and unmount cleanup | [Roots, Scopes, and State](./guides/core/roots-scopes-and-state.md) | [`etch` and `ui`](./reference/etch-and-ui-api.md) |
| Flex, Wrap, Grid, Sticky, and virtualized lists | [Layout](./guides/core/layout.md) | [`etch` and `ui`](./reference/etch-and-ui-api.md) |
| Colors, gradients, squircles, blur, and Light/Dark themes | [Styling and Chrome](./guides/core/styling-and-chrome.md) | [`etch` and `ui`](./reference/etch-and-ui-api.md) · [Graphics API](./reference/gfx-api.md) |
| Shortcuts, focus, IME, DnD, and accessibility | [Input, Focus, and DnD](./guides/core/input-focus-and-dnd.md) | [`etch` and `ui`](./reference/etch-and-ui-api.md) |
| Rich text, selection, and native shaping | [Text and Rich Text](./guides/core/text-and-rich-text.md) | [`etch` and `ui`](./reference/etch-and-ui-api.md) · [Graphics API](./reference/gfx-api.md) |
| Springs, tweens, hover leases, and `ReduceMotion` | [Motion and ChannelBank](./guides/motion/motion.md) | [`motion` and `uitest`](./reference/motion-and-testing-api.md) |
| Enter/exit and FLIP layout transitions | [Presence and FLIP](./guides/motion/presence-and-flip.md) | [`etch` and `ui`](./reference/etch-and-ui-api.md) |
| Inertial scroll, sticky headers, pan, and split panes | [Scroll and Pan](./guides/motion/scroll-and-pan.md) · [Panes](./guides/kit/pane.md) | [L3 Kit](./reference/kit-api.md) |
| Buttons, forms, inputs, tables, trees, and nav | [Controls](./guides/kit/control.md) · [Text Editing](./guides/kit/edit.md) · [Collections](./guides/kit/collection.md) · [Navigation](./guides/kit/nav.md) | [L3 Kit](./reference/kit-api.md) |
| 2D vector canvas, `//go:embed` images, and SVG | [Canvas, Images, and SVG](./guides/graphics-and-shaders/canvas-images-and-svg.md) | [`etch` and `ui`](./reference/etch-and-ui-api.md) · [Graphics API](./reference/gfx-api.md) |
| Custom AOT `*.etch.wgsl` shaders | [Shaders and AOT WGSL](./guides/graphics-and-shaders/shaders-wgsl-aot.md) | [Graphics API](./reference/gfx-api.md) · [CLI Reference](./reference/cli.md) |
| Video and zero-copy external GPU textures | [External Textures](./guides/graphics-and-shaders/external-textures-gpu-io.md) | [Graphics API](./reference/gfx-api.md) |
| Frame jank, dirty rects, and GPU pass triage | [Live Mode and DevTools](./guides/tooling-and-testing/live-mode-and-devtools.md) · [Backends and Perf](./guides/graphics-and-shaders/backends-and-performance.md) | [`etch` and `ui`](./reference/etch-and-ui-api.md) |
| Native menus, dialogs, clipboard, and DnD | [Menus, Dialogs, and Clipboard](./guides/platform-and-system/menus-dialogs-and-clipboard.md) | [System and i18n API](./reference/sys-api.md) |
| Tray, notifications, hotkeys, keychain, and updater | [Shell and Desktop](./guides/platform-and-system/shell-and-desktop.md) | [System and i18n API](./reference/sys-api.md) |
| Compiled i18n, plurals, and live RTL | [i18n and Localization](./guides/platform-and-system/i18n-and-localization.md) | [System and i18n API](./reference/sys-api.md) |
| Liquid Glass, Mica, Vulkan, and DMA-BUF handles | [Native Escape Hatches](./guides/platform-and-system/native-platform.md) | [Native Platform API](./reference/native-api.md) |
| Headless tests, virtual clocks, and goldens | [Testing with `ui/uitest`](./guides/tooling-and-testing/testing-with-uitest.md) | [`motion` and `uitest`](./reference/motion-and-testing-api.md) |
| Scriptable live inspection (`etch ctl`) | [`etch ctl` Probing](./guides/tooling-and-testing/ctl-automation-and-probing.md) | [CLI Reference](./reference/cli.md) |
| Sign, notarize, and package `.app`/`.exe`/`.deb` | [CLI Reference](./reference/cli.md) | [CLI Reference](./reference/cli.md) |
| AI agent rules and anti-hallucination map | [AI Agent Guide](./agent-guide.md) | [Package Map](./reference/packages.md) |
