+++
title = "Etch 1.0 Documentation"
nav_title = "Overview"
description = "Native cross-platform desktop UI framework for pure Go (CGO_ENABLED=0) on Metal, Direct3D 12, Vulkan 1.3, and Software."
badge = "v1.0"
+++

# Etch 1.0 Documentation

Pure-Go native desktop UI framework (`ekesti.dev/etch`) rendering directly on **Metal**, **Direct3D 12**, **Vulkan 1.3**, and deterministic **Software** :badge[CGO_ENABLED=0]{variant="accent"} :badge[Go 1.27.3+]{variant="info"} :badge[Wayland-only Linux]{variant="warning"}.

- **Zero CGO:** Native windows, menus, dialogs, clipboard, accessibility, and text shaping — no Electron, webview, or C compiler.
- **Display-rate motion:** Retained `ui.Scope`/`ui.Memo`, reactive `ui.State[T]`, Flex/Wrap/Grid layout, headless `kit/*`, AOT `*.etch.wgsl` shaders, and :hl[120+ Hz GPU motion]{color="green"} with zero UI rebuilds.
- **Built-in DX:** `go tool etch dev --live` hot reload, `go tool etch ctl` JSON IPC inspection, headless `ui/uitest` in `go test`, and pure-Go `.app`/`.exe`/`.deb`/`.tar.gz` packaging.

::callout
+++
type = "tip"
title = "AI coding agents"
+++
Start with [llms.txt](https://github.com/ekesti/etch/blob/main/llms.txt) and the [AI Agent Guide](./agent-guide.md) (canonical import map, anti-hallucination lookup, hard invariants, and autonomous verification loop). Press :kbd[/] or :kbd[⌘] :kbd[K] to search.
::

## Documentation tracks

:::cards{cols=2}
::card{title="Getting Started" href="/guides/getting-started" badge="Start" description="Install Go 1.27.3+, build your first window, complete the Notes app tutorial, and inspect the architecture."}
::
::card{title="Core App & UI" href="/guides/core" badge="L2 UI" description="etch.App, windows, flyouts, ui.Scope/Memo, reactive state, layout, styling, rich text, input, IME, and a11y."}
::
::card{title="Motion & L3 Kit" href="/guides/motion-and-kit" badge="L1 + L3" description="ChannelBank springs/tweens, Presence, FLIP, GPU scroll, and all 7 headless kit/* widget packages."}
::
::card{title="Graphics & Shaders" href="/guides/graphics-and-shaders" badge="L0 GPU" description="Retained ui.Canvas, PNG/JPEG/SVG assets, AOT *.etch.wgsl shaders, and zero-copy external textures."}
::
::card{title="Platform & System" href="/guides/platform-and-system" badge="Zero-CGO" description="Native menus, dialogs, clipboard, DnD, tray, notifications, keychain, updater, i18n/RTL, and OS escape hatches."}
::
::card{title="Tooling & Testing" href="/guides/tooling-and-testing" badge="DX" description="go tool etch dev --live, DevTools (F12), etch ctl probing, headless ui/uitest, and release packaging."}
::
::card{title="API Reference" href="/reference" badge="Specs" description="Exported Go signatures, package boundaries, ownership, and thread-safety contracts across all public packages."}
::
::card{title="AI Agent Guide" href="/agent-guide" badge="Agents" description="Import map, anti-hallucination table, hard invariants, and autonomous build → test → probe playbook."}
::
:::

## Quickstart in 25 lines

::code-group

```go [main.go]
package main

import (
	"fmt"
	"log"

	"ekesti.dev/etch"
	"ekesti.dev/etch/ui"
)

func main() {
	count := ui.NewState(0)
	view := ui.New(func(c *ui.Ctx) {
		ui.Col(c).Fill().Center().Gap(16).Bg(ui.Hex(0xF8FAFC)).Body(func() {
			ui.Text(c, fmt.Sprintf("Count: %d", count.Get(c))).FontSize(36).Weight(700).Fg(ui.Hex(0x0F172A))
			ui.Box(c).PadXY(18, 10).Bg(ui.Hex(0x4F46E5)).Radius(10).
				OnClick(func(*ui.InputEvent) { count.Set(count.Peek() + 1) }).
				Body(func() { ui.Text(c, "Increment +1").FontSize(14).Weight(600).Fg(ui.Hex(0xFFFFFF)) })
		})
	})
	etch.App.WhenReady(func() {
		if _, err := etch.NewWindow(etch.WindowOptions{Title: "Counter", Width: 360, Height: 240, Content: view.Content()}); err != nil {
			log.Fatal(err)
		}
	})
	log.Fatal(etch.App.Run())
}
```

```sh [setup.sh]
mkdir hello-etch && cd hello-etch
go mod init example.com/hello-etch
go get ekesti.dev/etch
go get -tool ekesti.dev/etch/cmd/etch

# Build-Before-Swap or persistent zero-flicker live mode + DevTools (F12)
go tool etch dev
go tool etch dev --live
```

::

## Package & layer map

Imports flow strictly downward and are enforced on every `go test` by `TestSemanticTierImportDAG` in [`imports_test.go`](https://github.com/ekesti/etch/blob/main/imports_test.go). See [Architecture Overview](./guides/getting-started/architecture.md) for the frame lifecycle and [Package Map](./reference/packages.md) for every package rule.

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
links = [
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
| Install Go 1.27.3+, `go tool etch` & `etch.json` | [Installation](./guides/getting-started/installation.md) | [CLI Reference](./guides/tooling-and-testing/cli-reference.md) |
| First window & counter app | [Quickstart](./guides/getting-started/quickstart.md) | [`etch` & `ui`](./reference/etch-and-ui-api.md) |
| Complete multi-pane desktop app | [Notes App Tutorial](./guides/getting-started/tutorial-notes-app.md) | [Package Map](./reference/packages.md) |
| Scroll, 0px boxes, stale UI & `DevWarning` codes | [Troubleshooting](./guides/getting-started/troubleshooting.md) | [Live Mode & DevTools](./guides/tooling-and-testing/live-mode-and-devtools.md) |
| Background work (`ui.Task`, `State.Set`, `view.Post`) | [Views, Scopes & State](./guides/core/views-scopes-and-state.md) · [App & Windows](./guides/core/app-and-windows.md) | [`etch` & `ui`](./reference/etch-and-ui-api.md) |
| Windows, DPI screens & `StateKey` persistence | [App & Windows](./guides/core/app-and-windows.md) | [`etch` & `ui`](./reference/etch-and-ui-api.md) |
| OS flyouts, portals, dialogs & focus traps | [Flyouts & Portals](./guides/core/flyouts-and-portals.md) · [Overlays & Focus](./guides/motion-and-kit/kit-overlays-and-focus.md) | [`etch` & `ui`](./reference/etch-and-ui-api.md) · [L3 Kit](./reference/kit-api.md) |
| Rebuilds, memoization & unmount cleanup | [Views, Scopes & State](./guides/core/views-scopes-and-state.md) | [`etch` & `ui`](./reference/etch-and-ui-api.md) |
| Flex, Wrap, Grid, Sticky & virtualized lists | [Layout](./guides/core/layout.md) | [`etch` & `ui`](./reference/etch-and-ui-api.md) |
| Colors, gradients, squircles, blur & Light/Dark themes | [Styling & Chrome](./guides/core/styling-and-chrome.md) | [`etch` & `ui`](./reference/etch-and-ui-api.md) · [gfx/sys/native](./reference/gfx-sys-native-api.md) |
| Shortcuts, focus, IME, DnD & accessibility | [Input, Focus & DnD](./guides/core/input-focus-and-dnd.md) | [`etch` & `ui`](./reference/etch-and-ui-api.md) |
| Rich text, selection & native shaping | [Text & Rich Text](./guides/core/text-and-rich-text.md) | [`etch` & `ui`](./reference/etch-and-ui-api.md) · [gfx/sys/native](./reference/gfx-sys-native-api.md) |
| Springs, tweens, hover leases & `ReduceMotion` | [Motion & ChannelBank](./guides/motion-and-kit/motion.md) | [`motion` & `uitest`](./reference/motion-and-testing-api.md) |
| Enter/exit & FLIP layout transitions | [Presence & FLIP](./guides/motion-and-kit/presence-and-flip.md) | [`etch` & `ui`](./reference/etch-and-ui-api.md) |
| Inertial scroll, pan & split panes | [Scroll, Pan & Panes](./guides/motion-and-kit/scroll-and-pan.md) | [L3 Kit](./reference/kit-api.md) |
| Buttons, forms, inputs, tables, trees & nav | [Controls & Edit](./guides/motion-and-kit/kit-controls-and-edit.md) · [Collections & Nav](./guides/motion-and-kit/kit-collections-and-nav.md) | [L3 Kit](./reference/kit-api.md) |
| 2D vector canvas, `//go:embed` images & SVG | [Canvas, Images & SVG](./guides/graphics-and-shaders/canvas-images-and-svg.md) | [`etch` & `ui`](./reference/etch-and-ui-api.md) · [gfx/sys/native](./reference/gfx-sys-native-api.md) |
| Custom AOT `*.etch.wgsl` shaders | [Shaders & AOT WGSL](./guides/graphics-and-shaders/shaders-wgsl-aot.md) | [gfx/sys/native](./reference/gfx-sys-native-api.md) · [CLI Reference](./guides/tooling-and-testing/cli-reference.md) |
| Video & zero-copy external GPU textures | [External Textures](./guides/graphics-and-shaders/external-textures-gpu-io.md) | [gfx/sys/native](./reference/gfx-sys-native-api.md) |
| Frame jank, dirty rects & GPU pass triage | [Live Mode & DevTools](./guides/tooling-and-testing/live-mode-and-devtools.md) · [Backends & Perf](./guides/graphics-and-shaders/backends-and-performance.md) | [`etch` & `ui`](./reference/etch-and-ui-api.md) |
| Native menus, dialogs, clipboard & DnD | [Menus, Dialogs & Clipboard](./guides/platform-and-system/menus-dialogs-and-clipboard.md) | [gfx/sys/native](./reference/gfx-sys-native-api.md) |
| Tray, notifications, hotkeys, keychain & updater | [Shell & Desktop](./guides/platform-and-system/shell-and-desktop.md) | [gfx/sys/native](./reference/gfx-sys-native-api.md) |
| Compiled i18n, plurals & live RTL | [i18n & Localization](./guides/platform-and-system/i18n-and-localization.md) | [gfx/sys/native](./reference/gfx-sys-native-api.md) |
| Liquid Glass, Mica, Vulkan & DMA-BUF handles | [Native Escape Hatches](./guides/platform-and-system/native-platform.md) | [gfx/sys/native](./reference/gfx-sys-native-api.md) |
| Headless tests, virtual clocks & goldens | [Testing with `ui/uitest`](./guides/tooling-and-testing/testing-with-uitest.md) | [`motion` & `uitest`](./reference/motion-and-testing-api.md) |
| Scriptable live inspection (`etch ctl`) | [`etch ctl` Probing](./guides/tooling-and-testing/ctl-automation-and-probing.md) | [CLI Reference](./guides/tooling-and-testing/cli-reference.md) |
| Sign, notarize & package `.app`/`.exe`/`.deb` | [CLI Reference](./guides/tooling-and-testing/cli-reference.md) | [CLI Reference](./guides/tooling-and-testing/cli-reference.md) |
| AI agent rules & anti-hallucination map | [AI Agent Guide](./agent-guide.md) | [Package Map](./reference/packages.md) |

## Full page directory

:::accordion

::accordion-item{title="1. Getting Started (5 guides)" name="dir"}
- [Hub](./guides/getting-started/index.md) · [Installation](./guides/getting-started/installation.md) · [Quickstart](./guides/getting-started/quickstart.md) · [Notes App Tutorial](./guides/getting-started/tutorial-notes-app.md) · [Troubleshooting & FAQ](./guides/getting-started/troubleshooting.md) · [Architecture Overview](./guides/getting-started/architecture.md)
::

::accordion-item{title="2. Core App & UI (7 guides)" name="dir"}
- [Hub](./guides/core/index.md) · [App & Windows](./guides/core/app-and-windows.md) · [Views, Scopes & State](./guides/core/views-scopes-and-state.md) · [Layout](./guides/core/layout.md) · [Styling & Chrome](./guides/core/styling-and-chrome.md) · [Text & Rich Text](./guides/core/text-and-rich-text.md) · [Input, Focus & DnD](./guides/core/input-focus-and-dnd.md) · [Flyouts & Portals](./guides/core/flyouts-and-portals.md)
::

::accordion-item{title="3. Motion & L3 Kit (7 guides)" name="dir"}
- [Hub](./guides/motion-and-kit/index.md) · [Motion & ChannelBank](./guides/motion-and-kit/motion.md) · [Presence & FLIP](./guides/motion-and-kit/presence-and-flip.md) · [Scroll, Pan & Panes](./guides/motion-and-kit/scroll-and-pan.md) · [L3 Kit Overview](./guides/motion-and-kit/kit-overview.md) · [Controls & Edit](./guides/motion-and-kit/kit-controls-and-edit.md) · [Collections & Nav](./guides/motion-and-kit/kit-collections-and-nav.md) · [Overlays & Focus](./guides/motion-and-kit/kit-overlays-and-focus.md)
::

::accordion-item{title="4. Graphics, Shaders & GPU IO (4 guides)" name="dir"}
- [Hub](./guides/graphics-and-shaders/index.md) · [Canvas, Images & SVG](./guides/graphics-and-shaders/canvas-images-and-svg.md) · [Shaders & AOT WGSL](./guides/graphics-and-shaders/shaders-wgsl-aot.md) · [External Textures](./guides/graphics-and-shaders/external-textures-gpu-io.md) · [Backends & Performance](./guides/graphics-and-shaders/backends-and-performance.md)
::

::accordion-item{title="5. Platform, System & i18n (4 guides)" name="dir"}
- [Hub](./guides/platform-and-system/index.md) · [Menus, Dialogs & Clipboard](./guides/platform-and-system/menus-dialogs-and-clipboard.md) · [Shell & Desktop](./guides/platform-and-system/shell-and-desktop.md) · [i18n & Localization](./guides/platform-and-system/i18n-and-localization.md) · [Native Escape Hatches](./guides/platform-and-system/native-platform.md)
::

::accordion-item{title="6. Tooling, DevTools & Testing (4 guides)" name="dir"}
- [Hub](./guides/tooling-and-testing/index.md) · [CLI Reference (13 commands)](./guides/tooling-and-testing/cli-reference.md) · [Live Mode & DevTools](./guides/tooling-and-testing/live-mode-and-devtools.md) · [`etch ctl` Probing](./guides/tooling-and-testing/ctl-automation-and-probing.md) · [Testing with `ui/uitest`](./guides/tooling-and-testing/testing-with-uitest.md)
::

::accordion-item{title="7. API Reference & Agent Entrypoint (7 pages)" name="dir"}
- [AI Agent Guide](./agent-guide.md) · [Reference Hub](./reference/index.md) · [Package Map](./reference/packages.md) · [`etch` & `ui`](./reference/etch-and-ui-api.md) · [`motion` & `ui/uitest`](./reference/motion-and-testing-api.md) · [L3 Kit](./reference/kit-api.md) · [gfx, sys, native & i18n](./reference/gfx-sys-native-api.md)
::

:::
