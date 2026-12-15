+++
title = "Getting Started with Etch 1.0"
nav_title = "Getting Started"
description = "Install Go 1.27.3+ with CGO_ENABLED=0, build your first GPU-rendered desktop window, complete a multi-pane Notes app tutorial, and explore Etch's layered architecture."
badge = "Start"
+++

# Getting Started with Etch 1.0

Etch is a native, cross-platform desktop UI framework written in pure Go :badge[CGO_ENABLED=0]{variant="accent"} :badge[Go 1.27.3+]{variant="info"} :badge[Metal · D3D12 · Vulkan 1.3 · Software]{variant="tip"}. It renders directly on Metal, Direct3D 12, Vulkan 1.3, and a deterministic CPU Software backend—with no Electron, no embedded webview, and no C compiler required.

Whether you are installing Go and building your first window, hitting a common layout or state question, or digging into Etch's layered runtime architecture, start here.

## Learning Path

Follow these guides in order, or jump straight to what you need:

:::cards{cols=2}
::card{title="1. Installation & Environment Setup" href="/guides/getting-started/installation" badge="Setup" description="Install Go 1.27.3+, configure your zero-CGO (CGO_ENABLED=0) environment, check macOS/Windows/Linux runtime requirements (including Linux Wayland), add the project-scoped etch CLI via go get -tool, create etch.json, and review the cross-compilation matrix."}
::
::card{title="2. Quickstart" href="/guides/getting-started/quickstart" badge="5 min" description="Start with a 25-line minimal counter using just etch and ui, then upgrade it with dark mode, headless control.Button, smooth GPU hover animations, native menus and shortcuts, go tool etch dev live reload, and go tool etch build."}
::
::card{title="3. Tutorial: Build a Multi-Pane Notes App" href="/guides/getting-started/tutorial-notes-app" badge="Tutorial" description="Build Folio step by step: reactive ui.State & ui.Scope boundaries, keyed ui.For lists with FLIP reorder motion, pane.SplitPane & pane.ScrollArea, kit/edit & kit/control, ui.Presence & keyed ui.After, native sys/menu & sys/dialog, headless ui/uitest tests, and go tool etch build --bundle—plus optional i18n and .etch.wgsl shader extensions."}
::
::card{title="4. Troubleshooting & FAQ" href="/guides/getting-started/troubleshooting" badge="FAQ" description="Fast answers to the most common issues: why .Scroll() isn't scrolling, 0px/overflowing boxes, UI not updating, state/focus resetting on re-render, blank-window triage, and the complete runtime Dev Warning reference."}
::
::card{title="5. Architecture Overview" href="/guides/getting-started/architecture" badge="Deep Dive" description="A deep dive into Etch 1.0: semantic tier DAG, frame lifecycle, L2 retained arena UI, L1 Surface/ChannelBank motion & hit-testing runtime, L0 GPUScene/RDG compiler & GPU backends, L3 kit headless primitives, and pure-Go platform bindings."}
::
:::

## Where to Go Next

Once you have completed the Getting Started track, explore the rest of the Etch 1.0 documentation tree:

| Section | What You'll Learn | Key Guides |
| :--- | :--- | :--- |
| **Core App & UI** | Windows, flyouts, reactive state, scopes, layout engines, styling, input, focus, DnD, and rich text | [App & Windows](../core/app-and-windows.md) · [Flyouts & Portals](../core/flyouts-and-portals.md) · [Views, Scopes & State](../core/views-scopes-and-state.md) · [Layout](../core/layout.md) · [Styling & Chrome](../core/styling-and-chrome.md) · [Input, Focus & DnD](../core/input-focus-and-dnd.md) · [Text & Rich Text](../core/text-and-rich-text.md) |
| **Motion & Headless Kit** | Springs, tweens, `Presence`, FLIP `LayoutTransition`, scroll physics, and all 7 `kit/*` packages | [Motion](../motion-and-kit/motion.md) · [Presence & FLIP](../motion-and-kit/presence-and-flip.md) · [Scroll & Pan](../motion-and-kit/scroll-and-pan.md) · [Kit Overview](../motion-and-kit/kit-overview.md) · [Controls & Edit](../motion-and-kit/kit-controls-and-edit.md) · [Collections & Nav](../motion-and-kit/kit-collections-and-nav.md) · [Overlays & Focus](../motion-and-kit/kit-overlays-and-focus.md) |
| **Graphics & Shaders** | 2D `Canvas`, images, SVG, pure-Go AOT `.etch.wgsl` shaders, external GPU textures, and backend performance | [Canvas, Images & SVG](../graphics-and-shaders/canvas-images-and-svg.md) · [WGSL AOT Shaders](../graphics-and-shaders/shaders-wgsl-aot.md) · [External Textures & GPU I/O](../graphics-and-shaders/external-textures-gpu-io.md) · [Backends & Performance](../graphics-and-shaders/backends-and-performance.md) |
| **Platform & System** | Native menus, dialogs, clipboard, desktop shell integration, compiled `i18n`, and OS escape hatches | [Menus, Dialogs & Clipboard](../platform-and-system/menus-dialogs-and-clipboard.md) · [Shell & Desktop](../platform-and-system/shell-and-desktop.md) · [i18n & Localization](../platform-and-system/i18n-and-localization.md) · [Native Platform](../platform-and-system/native-platform.md) |
| **Tooling & Testing** | The `etch` CLI (`go tool etch`), two-process live mode, DevTools Workbench, `go tool etch ctl` probing, and `ui/uitest` | [CLI Reference](../tooling-and-testing/cli-reference.md) · [Live Mode & DevTools](../tooling-and-testing/live-mode-and-devtools.md) · [`go tool etch ctl` Automation & Probing](../tooling-and-testing/ctl-automation-and-probing.md) · [Testing with `uitest`](../tooling-and-testing/testing-with-uitest.md) |
| **API Reference** | Package map, semantic tier import DAG, and complete exported API signatures | [Packages](../../reference/packages.md) · [`etch` & `ui` API](../../reference/etch-and-ui-api.md) · [`motion` & `uitest` API](../../reference/motion-and-testing-api.md) · [`kit` API](../../reference/kit-api.md) · [`gfx`, `sys` & `native` API](../../reference/gfx-sys-native-api.md) |
