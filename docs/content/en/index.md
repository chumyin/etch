+++
title = "Etch 1.0 Documentation"
nav_title = "Overview"
description = "Native cross-platform desktop UI framework for pure Go (CGO_ENABLED=0) on Metal, Direct3D 12, Vulkan 1.3, and Software."
badge = "v1.0"
+++

# Etch 1.0 Documentation

Welcome to the official documentation for **Etch 1.0** (`github.com/ekesti/etch`) — a native, cross-platform desktop UI framework written in pure Go :badge[CGO_ENABLED=0]{variant="accent"} :badge[Go 1.27.3+]{variant="info"} :badge[Metal · D3D12 · Vulkan 1.3 · Software]{variant="tip"}.

- **Pure-Go native apps with zero CGO:** Direct **Metal**, **Direct3D 12**, **Vulkan 1.3**, and deterministic **Software** rendering plus native OS windows, menus, dialogs, clipboard, accessibility, and system text shaping — no Electron, no webview, and no C compiler.
- **Declarative Go UI with 120+ Hz GPU motion:** Retained UI scopes (`ui.Scope` and `ui.Memo`), reactive `ui.State[T]` bindings, Flex/Wrap/Grid layout, headless accessible `kit/*` widgets, pure-Go AOT `*.etch.wgsl` shaders, and smooth springs/FLIP animations that run without rebuilding Go UI trees.
- **Built-in hot reload, DevTools & headless testing:** Zero-flicker `go tool etch dev --live` reloading, scriptable `go tool etch ctl` live inspection, deterministic headless `ui/uitest` suites in standard `go test`, and pure-Go `.app`/`.exe`/`.deb`/`.tar.gz` packaging.

::callout
+++
type = "tip"
title = "Using an AI coding agent?"
+++
Start with [llms.txt](https://github.com/ekesti/etch/blob/main/llms.txt) (compact task router + token-budgeted doc index), [AGENTS.md](https://github.com/ekesti/etch/blob/main/AGENTS.md), and the [AI Agent Guide](./agent-guide.md) (canonical import map, anti-hallucination lookup, hard invariants, and autonomous `ui/uitest` + `go tool etch ctl` verification loop). Press :kbd[/] or :kbd[⌘] :kbd[K] anywhere to search the full documentation.
::

## Explore the documentation

:::cards{cols=2}
::card{title="Getting Started" href="/guides/getting-started" badge="Start" description="Install Go 1.27.3+ with CGO_ENABLED=0, build your first GPU window, complete a multi-pane Notes app tutorial, and explore the layered architecture."}
::
::card{title="Core App & UI" href="/guides/core" badge="L2 UI" description="Master etch.App, windows and flyouts, retained ui.Scope/ui.Memo and reactive state, Flex/Wrap/Grid layout, styling, rich text, input, IME, and accessibility."}
::
::card{title="Motion & L3 Kit" href="/guides/motion-and-kit" badge="L1 + L3" description="Animate at 120+ Hz on ChannelBank with zero UI rebuilds, choreograph Presence and FLIP transitions, configure GPU scroll, and compose all 7 headless kit/* packages."}
::
::card{title="Graphics & Shaders" href="/guides/graphics-and-shaders" badge="L0 GPU" description="Draw with retained 2D ui.Canvas, embed PNG/JPEG/SVG assets, author pure-Go AOT *.etch.wgsl fragment shaders, and composite zero-copy external textures."}
::
::card{title="Platform & System" href="/guides/platform-and-system" badge="Zero-CGO" description="Integrate native menus, dialogs, clipboard, drag-and-drop, system tray, notifications, keychain, compiled i18n/RTL, and OS escape hatches."}
::
::card{title="Tooling & Testing" href="/guides/tooling-and-testing" badge="DX" description="Run zero-flicker go tool etch dev --live, inspect frames with DevTools (F12) and go tool etch ctl, write headless ui/uitest suites, and package releases."}
::
::card{title="API Reference" href="/reference" badge="Specs" description="Exact exported Go signatures, package boundaries, ownership and thread-safety contracts across etch, ui, motion, kit/*, gfx/*, sys/*, native/*, and i18n."}
::
::card{title="AI Agent Guide" href="/agent-guide" badge="Agents" description="Canonical import map, anti-hallucination lookup table, consolidated hard invariants, and autonomous build/test/probe verification workflow."}
::
:::

## Quickstart in 25 lines

Create a pure-Go native counter window with `etch` and `ui`, then run it with live hot reload:

::code-group

```go [main.go]
package main

import (
	"fmt"
	"log"

	"github.com/ekesti/etch"
	"github.com/ekesti/etch/ui"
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
go get github.com/ekesti/etch
go get -tool github.com/ekesti/etch/cmd/etch

# Run with Build-Before-Swap or persistent zero-flicker live mode + DevTools (F12)
go tool etch dev
go tool etch dev --live
```

::

## Reading paths by role & goal

Choose the sequence that matches what you want to build or understand right now:

1. **New to Etch** — [Installation](./guides/getting-started/installation.md) → [Quickstart](./guides/getting-started/quickstart.md) → [Notes App Tutorial](./guides/getting-started/tutorial-notes-app.md) → [Troubleshooting & FAQ](./guides/getting-started/troubleshooting.md) → [Architecture Overview](./guides/getting-started/architecture.md)
2. **Building Desktop UIs** — [App & Windows](./guides/core/app-and-windows.md) → [Views, Scopes & State](./guides/core/views-scopes-and-state.md) → [Layout](./guides/core/layout.md) → [Styling & Chrome](./guides/core/styling-and-chrome.md) → [Text & Rich Text](./guides/core/text-and-rich-text.md) → [Input, Focus & DnD](./guides/core/input-focus-and-dnd.md) → [Flyouts & Portals](./guides/core/flyouts-and-portals.md)
3. **Motion & Headless Kit** — [Motion & ChannelBank](./guides/motion-and-kit/motion.md) → [Presence & FLIP](./guides/motion-and-kit/presence-and-flip.md) → [Scroll, Pan, Sticky & Panes](./guides/motion-and-kit/scroll-and-pan.md) → [L3 Kit Overview](./guides/motion-and-kit/kit-overview.md) → [Controls & Edit](./guides/motion-and-kit/kit-controls-and-edit.md) → [Collections & Nav](./guides/motion-and-kit/kit-collections-and-nav.md) → [Overlays & Focus](./guides/motion-and-kit/kit-overlays-and-focus.md)
4. **Custom WGSL Shaders & GPU IO** — [Canvas, Images & SVG](./guides/graphics-and-shaders/canvas-images-and-svg.md) → [Custom Shaders & AOT WGSL](./guides/graphics-and-shaders/shaders-wgsl-aot.md) → [External Textures & GPU IO](./guides/graphics-and-shaders/external-textures-gpu-io.md) → [GPU Backends & Performance](./guides/graphics-and-shaders/backends-and-performance.md)
5. **Native OS Integration & i18n** — [Menus, Dialogs & Clipboard](./guides/platform-and-system/menus-dialogs-and-clipboard.md) → [Shell & Desktop Integration](./guides/platform-and-system/shell-and-desktop.md) → [Internationalization & Localization](./guides/platform-and-system/i18n-and-localization.md) → [Native Platform Escape Hatches](./guides/platform-and-system/native-platform.md)
6. **DevTools, Testing & Packaging** — [CLI Reference](./guides/tooling-and-testing/cli-reference.md) → [Live Mode & DevTools](./guides/tooling-and-testing/live-mode-and-devtools.md) → [Automation & Probing (`go tool etch ctl`)](./guides/tooling-and-testing/ctl-automation-and-probing.md) → [Testing with `ui/uitest`](./guides/tooling-and-testing/testing-with-uitest.md)
7. **API Reference** — [Reference Hub & Conventions](./reference/index.md) → [Package Map & Import DAG](./reference/packages.md) → [`etch` & `ui` API](./reference/etch-and-ui-api.md) → [`motion` & `ui/uitest` API](./reference/motion-and-testing-api.md) → [L3 Kit API](./reference/kit-api.md) → [Graphics, System, Native & i18n API](./reference/gfx-sys-native-api.md)
8. **AI Coding Agents** — [llms.txt](https://github.com/ekesti/etch/blob/main/llms.txt) → [AI Agent Guide](./agent-guide.md) → [Package Map & Import DAG](./reference/packages.md) → [`go tool etch ctl` Automation](./guides/tooling-and-testing/ctl-automation-and-probing.md)

## Architecture at a glance

Etch separates headless widgets, retained UI, display-rate motion, GPU rendering, and pure-Go OS integration into strict tiers (see [Architecture Overview](./guides/getting-started/architecture.md) for the full breakdown):

```mermaid
flowchart TB
    L3["L3 Headless Kit (kit/control, edit, collection, nav, overlay, pane, focus)"]
    L2["L2 Retained UI (ui: View, Ctx, Scopes, State, Layout, Styling, Text, Canvas, Shader)"]
    L1["L1 Motion & Compositor (motion, ChannelBank, Hover Leasing, FLIP, Scroll, HitIndex)"]
    L0["L0 GPU Scene & RDG (Metal 3.0+ / Direct3D 12 / Vulkan 1.3 / Software)"]
    OS["Zero-CGO OS, Text & i18n (etch, sys/*, native/*, gfx/text, i18n)"]
    Tools["Toolchain & Testing (go tool etch dev --live, DevTools, go tool etch ctl, go tool etch shaders, ui/uitest)"]

    L3 --> L2
    L2 --> L1
    L1 --> L0
    L2 --> OS
    L0 --> OS
    Tools -.-> L2
    Tools -.-> L1
    Tools -.-> L0
```

## Feature-to-docs quick finder

Jump directly from a concrete development task to the conceptual guide and API reference page:

| Task / Goal | Guide | API Reference |
| :--- | :--- | :--- |
| Install Go 1.27.3+, `go tool etch` CLI & `etch.json` | [Installation & Environment Setup](./guides/getting-started/installation.md) | [CLI Reference](./guides/tooling-and-testing/cli-reference.md) |
| Build your first Etch window & counter | [Quickstart](./guides/getting-started/quickstart.md) | [`etch` & `ui` API](./reference/etch-and-ui-api.md) |
| Study a complete multi-pane desktop app | [Notes App Tutorial](./guides/getting-started/tutorial-notes-app.md) | [Package Map & Import DAG](./reference/packages.md) |
| Troubleshoot scroll, 0px boxes, stale UI & dev warnings | [Troubleshooting & FAQ](./guides/getting-started/troubleshooting.md) | [Live Mode & DevTools](./guides/tooling-and-testing/live-mode-and-devtools.md) |
| Run background HTTP/DB work (`ui.Task`, `State.Set`, `view.Post`) | [Views, Scopes & State](./guides/core/views-scopes-and-state.md) · [App & Windows](./guides/core/app-and-windows.md) | [`etch` & `ui` API](./reference/etch-and-ui-api.md) |
| Embed `//go:embed` PNG/JPEG images, SVGs & fonts | [Canvas, Images & SVG](./guides/graphics-and-shaders/canvas-images-and-svg.md) · [Text & Rich Text](./guides/core/text-and-rich-text.md) | [`etch` & `ui` API](./reference/etch-and-ui-api.md) · [Graphics & System API](./reference/gfx-sys-native-api.md) |
| Switch Light/Dark themes & custom design tokens | [Styling & Chrome](./guides/core/styling-and-chrome.md) | [Graphics & System API](./reference/gfx-sys-native-api.md) · [`etch` & `ui` API](./reference/etch-and-ui-api.md) |
| Build validated forms & accessible inputs | [Controls & Edit](./guides/motion-and-kit/kit-controls-and-edit.md) | [L3 Kit API](./reference/kit-api.md) |
| Build multi-view navigation, sidebar routing & back/forward stack | [Collections & Nav](./guides/motion-and-kit/kit-collections-and-nav.md) | [L3 Kit API](./reference/kit-api.md) |
| Manage windows, DPI screens & state persistence | [Application Lifecycle & Windows](./guides/core/app-and-windows.md) | [`etch` & `ui` API](./reference/etch-and-ui-api.md) |
| Build OS popovers, menus, modals & tooltips | [Flyouts & Portals](./guides/core/flyouts-and-portals.md) · [Overlays & Focus](./guides/motion-and-kit/kit-overlays-and-focus.md) | [`etch` & `ui` API](./reference/etch-and-ui-api.md) · [L3 Kit API](./reference/kit-api.md) |
| Isolate rebuilds, manage state & unmount cleanup | [Views, Scopes & State](./guides/core/views-scopes-and-state.md) | [`etch` & `ui` API](./reference/etch-and-ui-api.md) |
| Build Flex, Wrap, Grid, Sticky & virtualized layouts | [Layout](./guides/core/layout.md) | [`etch` & `ui` API](./reference/etch-and-ui-api.md) |
| Style colors, gradients, squircles, blur & glass | [Styling & Chrome](./guides/core/styling-and-chrome.md) | [`etch` & `ui` API](./reference/etch-and-ui-api.md) |
| Handle keyboard shortcuts, focus traps, IME & DnD | [Input, Focus, IME, DnD & Accessibility](./guides/core/input-focus-and-dnd.md) | [`etch` & `ui` API](./reference/etch-and-ui-api.md) |
| Render rich text, selectable copy & custom shaping | [Text & Rich Text](./guides/core/text-and-rich-text.md) | [`etch` & `ui` API](./reference/etch-and-ui-api.md) · [Graphics & System API](./reference/gfx-sys-native-api.md) |
| Animate springs, tweens & zero-cost hover states | [Motion & L1 ChannelBank](./guides/motion-and-kit/motion.md) | [`motion` & `ui/uitest` API](./reference/motion-and-testing-api.md) · [`etch` & `ui` API](./reference/etch-and-ui-api.md) |
| Animate enter/exit & FLIP layout transitions | [Presence & Layout Transitions (FLIP)](./guides/motion-and-kit/presence-and-flip.md) | [`etch` & `ui` API](./reference/etch-and-ui-api.md) |
| Add inertial scroll, pan gestures & split panes | [Scroll, Pan, Sticky & Panes](./guides/motion-and-kit/scroll-and-pan.md) | [L3 Kit API](./reference/kit-api.md) |
| Use headless buttons, sliders, inputs, tables & trees | [Controls & Edit](./guides/motion-and-kit/kit-controls-and-edit.md) · [Collections & Nav](./guides/motion-and-kit/kit-collections-and-nav.md) | [L3 Kit API](./reference/kit-api.md) |
| Draw custom 2D vector charts, images & SVGs | [Canvas, Images & SVG](./guides/graphics-and-shaders/canvas-images-and-svg.md) | [`etch` & `ui` API](./reference/etch-and-ui-api.md) · [Graphics & System API](./reference/gfx-sys-native-api.md) |
| Write a custom GPU shader (`*.etch.wgsl`) | [Custom Shaders & AOT WGSL](./guides/graphics-and-shaders/shaders-wgsl-aot.md) | [Graphics & System API](./reference/gfx-sys-native-api.md) · [CLI Reference](./guides/tooling-and-testing/cli-reference.md) |
| Composite live video or zero-copy external GPU textures | [External Textures & GPU IO](./guides/graphics-and-shaders/external-textures-gpu-io.md) | [Graphics & System API](./reference/gfx-sys-native-api.md) |
| Add a native menu bar, file dialog or clipboard watch | [Menus, Dialogs & Clipboard](./guides/platform-and-system/menus-dialogs-and-clipboard.md) | [Graphics & System API](./reference/gfx-sys-native-api.md) |
| Add system tray, notifications, hotkeys or keychain | [Shell & Desktop Integration](./guides/platform-and-system/shell-and-desktop.md) | [Graphics & System API](./reference/gfx-sys-native-api.md) |
| Localize text, plurals & live RTL switching | [Internationalization & Localization](./guides/platform-and-system/i18n-and-localization.md) | [Graphics & System API](./reference/gfx-sys-native-api.md) |
| Use macOS Liquid Glass, Windows Mica or Vulkan handles | [Native Platform Escape Hatches](./guides/platform-and-system/native-platform.md) | [Graphics & System API](./reference/gfx-sys-native-api.md) |
| Debug frame jank, dirty rects & GPU passes | [Live Mode & DevTools](./guides/tooling-and-testing/live-mode-and-devtools.md) · [`go tool etch ctl` Probing](./guides/tooling-and-testing/ctl-automation-and-probing.md) · [Backends & Performance](./guides/graphics-and-shaders/backends-and-performance.md) | [`etch` & `ui` API](./reference/etch-and-ui-api.md) |
| Test UI headlessly with virtual clocks & goldens | [Testing with `ui/uitest`](./guides/tooling-and-testing/testing-with-uitest.md) | [`motion` & `ui/uitest` API](./reference/motion-and-testing-api.md) |
| Ship & CI/CD: build, sign, notarize & package `.app` / `.exe` / `.deb` | [CLI Reference](./guides/tooling-and-testing/cli-reference.md) · [Installation](./guides/getting-started/installation.md) | [CLI Reference](./guides/tooling-and-testing/cli-reference.md) |
| AI coding agent workflow, anti-hallucination rules & verification loop | [AI Agent Guide](./agent-guide.md) | [Package Map & Import DAG](./reference/packages.md) · [`go tool etch ctl` Probing](./guides/tooling-and-testing/ctl-automation-and-probing.md) |

## Complete section & page directory

Every guide and reference page in the Etch 1.0 documentation tree:

### AI Agent Entrypoint
- [AI Agent Guide](./agent-guide.md) — Canonical import map, anti-hallucination lookup table, consolidated hard invariants & silent-bug traps, and autonomous build/test/probe verification playbook

### 1. [Getting Started](./guides/getting-started/index.md)
- [Getting Started Hub](./guides/getting-started/index.md) — Learning path overview and prerequisites
- [Installation & Environment Setup](./guides/getting-started/installation.md) — Go 1.27.3+, `CGO_ENABLED=0`, platform runtimes (including Linux Wayland), `etch` CLI, and cross-compilation
- [Quickstart](./guides/getting-started/quickstart.md) — Minimal 25-line counter upgraded to production polish with dark mode, `kit/control`, motion, menus, and hot reload
- [Tutorial: Build a Multi-Pane Notes App](./guides/getting-started/tutorial-notes-app.md) — Complete end-to-end app covering scopes, `kit/*`, motion/FLIP, menus, `ui/uitest`, bundling, plus optional `i18n` and `.etch.wgsl` shader extensions
- [Troubleshooting & FAQ](./guides/getting-started/troubleshooting.md) — Fast fixes for scroll containers, 0px/overflowing boxes, stale UI updates, state/focus resets, blank windows, and all 6 runtime `DevWarning` codes
- [Architecture Overview](./guides/getting-started/architecture.md) — Semantic tier DAG, frame lifecycle, L0 GPU/RDG, L1 `ChannelBank`, L2 arena UI, L3 `kit`, and pure-Go platform bindings

### 2. [Core App & UI](./guides/core/index.md)
- [Core App & UI Hub](./guides/core/index.md) — Mental map of `etch` and `ui`
- [Application Lifecycle and Windows](./guides/core/app-and-windows.md) — `etch.App`, `etch.Window`, `WindowState`, `etch.Screen`, main-thread dispatch (`view.Post` vs `win.Update`), teardown & panic contracts
- [Views, Scopes, and State](./guides/core/views-scopes-and-state.md) — Retained arena, `ui.Scope`/`ui.Memo`, auto-subscribed `c.Env()`, `ui.State[T]`, `ui.Use` cleanup, unified `ui.For`, `ui.Provide`/`ContextKey.Get`, `ui.Ref`, `ui.Task`, timers, and thread-safety matrix
- [Layout](./guides/core/layout.md) — Box model, sizing (`Auto`/`Hug`/`Fill`/`Flex`/`Pct`), Flex (`Row`/`Col`), `Wrap`, `Grid`, `ZStack`/`Float`, `Sticky`, `ui.Custom`, `ui.Responsive`, and `ui.Viewport` vs `ui.For`
- [Styling and Chrome](./guides/core/styling-and-chrome.md) — Extended-sRGB/P3/Oklch colors, gradient brushes, borders, squircles, shadows, filters, `ui.Material`, and Light/Dark theme switching with custom design tokens
- [Text and Rich Text](./guides/core/text-and-rich-text.md) — `ui.Text`, `ui.TextState`, `ui.RichText`, `Handle.Selectable`, and `gfx/text` native platform shaping
- [Input, Focus, IME, Drag & Drop, and Accessibility](./guides/core/input-focus-and-dnd.md) — Pointer/keyboard routing, shortcuts, focus scopes/traps, IME `TextInput` edge cases, DnD, and `ui.Access`
- [Flyouts and Portals](./guides/core/flyouts-and-portals.md) — OS-backed `etch.NewFlyout` / `c.OpenFlyout` windows vs. in-window `ui.Portal`, anchoring, and focus-trap edge cases

### 3. [Motion & L3 Kit](./guides/motion-and-kit/index.md)
- [Motion & L3 Kit Hub](./guides/motion-and-kit/index.md) — Decision guide for animation and headless widget primitives
- [Motion & L1 ChannelBank](./guides/motion-and-kit/motion.md) — Zero-rebuild display-rate motion, `motion` specs, unified `Spring`/`Transition`/`AnimateFloat`, `ui.Float` expressions, `Handle.Interactive` hover leasing, `ReduceMotion`, and pitfalls checklist
- [Presence & Layout Transitions (FLIP)](./guides/motion-and-kit/presence-and-flip.md) — Mount/unmount animations with `ui.Presence` and L1 FLIP choreography with `Handle.LayoutTransition`
- [Scroll, Pan, Sticky & Panes](./guides/motion-and-kit/scroll-and-pan.md) — GPU-bound inertial scroll, `Handle.Sticky`, `Handle.OnPan`, scrollport sizing traps, and `kit/pane` (`ScrollArea`, `SplitPane`)
- [L3 Kit Overview](./guides/motion-and-kit/kit-overview.md) — Headless philosophy, public-API-only boundary, `*Parts` slot styling, `ui.Scope` isolation, and WAI-ARIA guarantees
- [Controls (`kit/control`) & Text Editing (`kit/edit`)](./guides/motion-and-kit/kit-controls-and-edit.md) — Buttons, toggles, sliders, validated forms, color pickers, and `TextBuffer`/`TextInput`/`TextArea`/`NumberInput`
- [Collections (`kit/collection`) & Navigation (`kit/nav`)](./guides/motion-and-kit/kit-collections-and-nav.md) — `Listbox`, `Select`, `Combobox`, `Table`/`GridMode`, `TreeView`, `Tabs`, `Segmented`, `Breadcrumb`, `Toolbar`, and multi-view sidebar routing
- [Overlays (`kit/overlay`) & Focus Primitives (`kit/focus`)](./guides/motion-and-kit/kit-overlays-and-focus.md) — `Dialog`, `AlertDialog`, `Sheet`, `Popover`, `Tooltip`, `Menu`/`ContextMenu`/`MenuBar` (`Flyout`), `Toaster`, roving focus, selection, and typeahead

### 4. [Graphics, Shaders & GPU IO](./guides/graphics-and-shaders/index.md)
- [Graphics, Shaders & GPU IO Hub](./guides/graphics-and-shaders/index.md) — Pipeline overview and choosing the right graphics primitive
- [Canvas, Images & SVG](./guides/graphics-and-shaders/canvas-images-and-svg.md) — Retained `ui.Canvas` drawing, `//go:embed` images (`ui.AsyncImage` & `UploadImage`), pure-Go `gfx/svg`, and `gfx/geom`
- [Custom Shaders & AOT WGSL](./guides/graphics-and-shaders/shaders-wgsl-aot.md) — Pure-Go `gogpu/naga` AOT `*.etch.wgsl` pipeline, directives, typed `struct Params`, `gpu.ShaderAsset`, `WithSoftware`, `gpu.MaterialDesc`, and runtime failure pitfalls
- [External Textures & GPU IO](./guides/graphics-and-shaders/external-textures-gpu-io.md) — Zero-copy `RegisterTexture`/`UpdateTexture`, RGBA/BGRA/NV12/I420 formats, native handles & fences, and shader sampling (`Tex0..Tex3`)
- [GPU Backends & Performance](./guides/graphics-and-shaders/backends-and-performance.md) — Metal TBDR vs. D3D12/Vulkan IMR RDG lowering, 60/120/240 Hz frame-budget triage, profiling loop, device-loss recovery, and residency observability

### 5. [Platform, System Services & Localization](./guides/platform-and-system/index.md)
- [Platform, System & Localization Hub](./guides/platform-and-system/index.md) — Zero-CGO `sys/*`, `i18n`, `native/*` conventions, and consolidated cross-platform OS parity matrix
- [Menus, Dialogs & Clipboard](./guides/platform-and-system/menus-dialogs-and-clipboard.md) — Native `sys/menu` vs `kit/overlay` menus, `sys/dialog`, rich/watched `sys/clipboard`, and `sys/transfer` DnD payloads
- [Shell & Desktop Integration](./guides/platform-and-system/shell-and-desktop.md) — `sys/shell` (tray, notifications, deep links, single-instance, power/network, keychain, hotkeys), `sys/paths`, `sys/theme`, and `sys/spelling`
- [Internationalization & Localization](./guides/platform-and-system/i18n-and-localization.md) — `go tool etch i18n` compiled catalogs, CLDR plurals, number/date formatting, pseudo-localization, `sys/locale`, and live RTL switching
- [Native Platform Escape Hatches & Input Types](./guides/platform-and-system/native-platform.md) — `native/macos` (Vibrancy/Liquid Glass, Dock, Metal/IOSurface), `native/windows` (Mica/Acrylic, JumpList, ThumbBar), `native/linux` (Vulkan/DMA-BUF), and `sys/input`

### 6. [Tooling, DevTools & Testing](./guides/tooling-and-testing/index.md)
- [Tooling, DevTools & Testing Hub](./guides/tooling-and-testing/index.md) — End-to-end toolchain architecture, quick workflows, and agent/CI verification recipe
- [CLI Reference (`etch`)](./guides/tooling-and-testing/cli-reference.md) — All 12 `etch` commands, `etch.json` manifest schema, shipping checklist, CI/CD runner matrix, and `ETCH_*` environment variables
- [Live Mode & DevTools Workbench](./guides/tooling-and-testing/live-mode-and-devtools.md) — `go tool etch dev` vs `go tool etch dev --live` decision table, Tier 0/1/2/3 reload, `StateVault`, DevTools Workbench tabs (`F12`), and `DevWarning` codes
- [Automation, Control Plane & Probing (`go tool etch ctl`)](./guides/tooling-and-testing/ctl-automation-and-probing.md) — Scriptable live inspection, `chain` verification gate, `input` synthesis, `audit`, `pixel` X-Ray, `rule` triggers, and `screenshot`
- [Testing with `ui/uitest`](./guides/tooling-and-testing/testing-with-uitest.md) — Headless `TestView`, node queries, synthetic events, virtual clocks & motion settling, `MockFlyoutHost`, `DevWarning` assertions, and golden-image testing

### 7. [API Reference](./reference/index.md)
- [API Reference Hub & Conventions](./reference/index.md) — Ownership/lifetimes, thread safety, panic & teardown contracts, handle validity, zero-value defaults, DIP vs. physical pixels, and 1.0 stability table
- [Package Map & Import Rules](./reference/packages.md) — Complete public package index and `TestSemanticTierImportDAG` boundary rules
- [Core & UI API Reference](./reference/etch-and-ui-api.md) — Exported symbols for `etch` and `ui`
- [Motion & UITest API Reference](./reference/motion-and-testing-api.md) — Exported symbols for `motion` and `ui/uitest`
- [L3 Kit API Reference](./reference/kit-api.md) — Exported symbols for all 7 `kit/*` packages
- [Graphics, System, Native & i18n API Reference](./reference/gfx-sys-native-api.md) — Exported symbols for `gfx/*`, `sys/*`, `native/*`, and `i18n`
