+++
title = "Getting Started with Etch 1.0"
nav_title = "Getting Started"
description = "Install Go 1.27.3+ with CGO_ENABLED=0, build your first GPU-rendered desktop window, complete a multi-pane Notes app tutorial, and explore Etch's layered architecture."
badge = "Start"
+++

# Getting Started with Etch 1.0

Pure-Go desktop UI :badge[CGO_ENABLED=0]{variant="accent"} :badge[Go 1.27.3+]{variant="info"} :badge[Metal · D3D12 · Vulkan 1.3 · Software]{variant="tip"}. No Electron, no webview, no C compiler.

## Learning Path

:::cards{cols=2}
::card{title="1. Installation & Setup" href="/guides/getting-started/installation" badge="Setup" description="Go 1.27.3+, CGO_ENABLED=0, macOS/Windows/Linux runtime requirements (Wayland-only on Linux), go get -tool, etch.json, and cross-compilation."}
::
::card{title="2. Quickstart" href="/guides/getting-started/quickstart" badge="5 min" description="25-line minimal counter upgraded to dark mode, control.Button, GPU hover motion, native menus, live reload, and release bundles."}
::
::card{title="3. Tutorial: Multi-Pane Notes App" href="/guides/getting-started/tutorial-notes-app" badge="Tutorial" description="Build Folio end to end: reactive ui.State, keyed ui.For + FLIP, SplitPane, editors, Presence, native menus/dialogs, ui/uitest, plus optional i18n and WGSL shaders."}
::
::card{title="4. Troubleshooting & FAQ" href="/guides/getting-started/troubleshooting" badge="FAQ" description="Fixes for .Scroll() traps, 0px/overflow boxes, stale UI, state resets, blank windows, and all 6 runtime DevWarning codes."}
::
::card{title="5. Architecture" href="/guides/getting-started/architecture" badge="Deep Dive" description="Four-tier DAG (L3–L0), frame lifecycle, retained arena UI, ChannelBank compositor, RDG compiler, and pure-Go OS bindings."}
::
:::

## Next Steps

| Section | Focus | Guides |
| :--- | :--- | :--- |
| **Core App & UI** | Windows, flyouts, scopes, layout, styling, input, focus, DnD, text | [App & Windows](../core/app-and-windows.md) · [Views, Scopes & State](../core/views-scopes-and-state.md) · [Layout](../core/layout.md) · [Styling & Chrome](../core/styling-and-chrome.md) · [Text](../core/text-and-rich-text.md) · [Input, Focus & DnD](../core/input-focus-and-dnd.md) · [Flyouts & Portals](../core/flyouts-and-portals.md) |
| **Motion & Kit** | Springs, tweens, `Presence`, FLIP, scroll physics, 7 `kit/*` packages | [Motion](../motion-and-kit/motion.md) · [Presence & FLIP](../motion-and-kit/presence-and-flip.md) · [Scroll & Pan](../motion-and-kit/scroll-and-pan.md) · [Kit Overview](../motion-and-kit/kit-overview.md) |
| **Graphics & Shaders** | `Canvas`, images, SVG, AOT `.etch.wgsl`, external textures, backends | [Canvas, Images & SVG](../graphics-and-shaders/canvas-images-and-svg.md) · [WGSL AOT](../graphics-and-shaders/shaders-wgsl-aot.md) · [External Textures](../graphics-and-shaders/external-textures-gpu-io.md) · [Backends](../graphics-and-shaders/backends-and-performance.md) |
| **Platform & System** | Native menus, dialogs, clipboard, shell, `i18n`, OS escape hatches | [Menus & Dialogs](../platform-and-system/menus-dialogs-and-clipboard.md) · [Shell & Desktop](../platform-and-system/shell-and-desktop.md) · [i18n](../platform-and-system/i18n-and-localization.md) · [Native](../platform-and-system/native-platform.md) |
| **Tooling & Testing** | `go tool etch`, live mode, DevTools, `ctl` probing, `ui/uitest` | [CLI](../tooling-and-testing/cli-reference.md) · [Live Mode](../tooling-and-testing/live-mode-and-devtools.md) · [Automation (`ctl`)](../tooling-and-testing/ctl-automation-and-probing.md) · [`uitest`](../tooling-and-testing/testing-with-uitest.md) |
| **API Reference** | Package map, import DAG, exported signatures | [Packages](../../reference/packages.md) · [`etch` & `ui`](../../reference/etch-and-ui-api.md) · [`motion` & `uitest`](../../reference/motion-and-testing-api.md) · [`kit`](../../reference/kit-api.md) · [`gfx`/`sys`/`native`](../../reference/gfx-sys-native-api.md) |
