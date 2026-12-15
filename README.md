# Etch

Native cross-platform desktop UI framework for pure Go (**`CGO_ENABLED=0`** across macOS, Windows, and Linux Wayland). Etch renders directly on **Metal**, **Direct3D 12**, **Vulkan 1.3**, and a deterministic **Software** backend — with native OS windows, menus, dialogs, text shaping, 120+ Hz GPU animations, pure-Go Ahead-of-Time (AOT) WGSL custom shaders, and headless `go test` support, without Electron, embedded webviews, or a C compiler.

---

## Quick Start

Requires Go 1.27.3+ (`CGO_ENABLED=0`). On Linux, desktop windows require a Wayland session (`WAYLAND_DISPLAY`); pure X11 / `Xvfb` is unsupported (use `ui/uitest` for headless Linux CI).

```sh
mkdir hello-etch && cd hello-etch
go mod init example.com/hello-etch
go get github.com/ekesti/etch
go get -tool github.com/ekesti/etch/cmd/etch
```

> **Why `go tool etch`?** Adding `tool github.com/ekesti/etch/cmd/etch` to `go.mod` pins the CLI in exact lockstep with `github.com/ekesti/etch` — zero version drift across teammates or CI and no `$GOPATH/bin` `PATH` setup needed. *(Optional: add `etch() { go tool etch "$@"; }` to your shell profile for shorthand, or install globally with `go install github.com/ekesti/etch/cmd/etch@latest`.)*

Create `main.go` (25 lines, `etch` + `ui` only):

```go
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

Run with live hot-reload:

```sh
go tool etch dev          # zero-downtime Build-Before-Swap with window geometry handover
go tool etch dev --live   # persistent OS window, zero-flicker reload, and DevTools (F12)
```

---

## Documentation

Start at the **[Etch 1.0 Documentation Hub](docs/content/en/index.md)** for role-based reading paths, a feature-to-docs quick finder, and the full page directory — or jump straight into a section:

> **Using an AI coding agent?** Point it to [`llms.txt`](llms.txt), [`AGENTS.md`](AGENTS.md), and the [AI Agent Guide](docs/content/en/agent-guide.md) for the canonical import map, anti-hallucination rules, hard invariants, and autonomous `ui/uitest` + `go tool etch ctl` verification loop.

| Section | Highlights |
| :--- | :--- |
| **[Getting Started](docs/content/en/guides/getting-started/index.md)** | [Installation (`CGO_ENABLED=0`)](docs/content/en/guides/getting-started/installation.md), [Quickstart](docs/content/en/guides/getting-started/quickstart.md), [Multi-Pane Notes App Tutorial](docs/content/en/guides/getting-started/tutorial-notes-app.md), [Troubleshooting & FAQ](docs/content/en/guides/getting-started/troubleshooting.md), and [Architecture Overview](docs/content/en/guides/getting-started/architecture.md) |
| **[Core App & UI](docs/content/en/guides/core/index.md)** | [App & Windows](docs/content/en/guides/core/app-and-windows.md), [Flyouts & Portals](docs/content/en/guides/core/flyouts-and-portals.md), [Views, Scopes & State](docs/content/en/guides/core/views-scopes-and-state.md), [Layout](docs/content/en/guides/core/layout.md), [Styling & Chrome](docs/content/en/guides/core/styling-and-chrome.md), [Input, Focus & DnD](docs/content/en/guides/core/input-focus-and-dnd.md), [Text & Rich Text](docs/content/en/guides/core/text-and-rich-text.md) |
| **[Motion & L3 Kit](docs/content/en/guides/motion-and-kit/index.md)** | [Motion & `ChannelBank`](docs/content/en/guides/motion-and-kit/motion.md), [Presence & FLIP](docs/content/en/guides/motion-and-kit/presence-and-flip.md), [Scroll, Pan & Panes](docs/content/en/guides/motion-and-kit/scroll-and-pan.md), and all 7 headless accessible [`kit/*`](docs/content/en/guides/motion-and-kit/kit-overview.md) packages |
| **[Graphics, Shaders & GPU IO](docs/content/en/guides/graphics-and-shaders/index.md)** | [Canvas, Images & SVG](docs/content/en/guides/graphics-and-shaders/canvas-images-and-svg.md), [Custom AOT WGSL Shaders (`*.etch.wgsl`)](docs/content/en/guides/graphics-and-shaders/shaders-wgsl-aot.md), [External Textures & GPU IO](docs/content/en/guides/graphics-and-shaders/external-textures-gpu-io.md), [Backends & Performance](docs/content/en/guides/graphics-and-shaders/backends-and-performance.md) |
| **[Platform, System & i18n](docs/content/en/guides/platform-and-system/index.md)** | [Menus, Dialogs & Clipboard](docs/content/en/guides/platform-and-system/menus-dialogs-and-clipboard.md), [Shell & Desktop Integration](docs/content/en/guides/platform-and-system/shell-and-desktop.md), [Compiled `i18n` & RTL](docs/content/en/guides/platform-and-system/i18n-and-localization.md), and [`native/*`](docs/content/en/guides/platform-and-system/native-platform.md) escape hatches |
| **[Tooling, DevTools & Testing](docs/content/en/guides/tooling-and-testing/index.md)** | [`etch` CLI Reference](docs/content/en/guides/tooling-and-testing/cli-reference.md), [Live Mode & DevTools Workbench](docs/content/en/guides/tooling-and-testing/live-mode-and-devtools.md), [`go tool etch ctl` Probing & Automation](docs/content/en/guides/tooling-and-testing/ctl-automation-and-probing.md), and [Headless `ui/uitest`](docs/content/en/guides/tooling-and-testing/testing-with-uitest.md) |
| **[API Reference](docs/content/en/reference/index.md)** | [Conventions](docs/content/en/reference/index.md#api-conventions), [Package Map & Import DAG](docs/content/en/reference/packages.md), [`etch` & `ui`](docs/content/en/reference/etch-and-ui-api.md), [`motion` & `ui/uitest`](docs/content/en/reference/motion-and-testing-api.md), [`kit/*`](docs/content/en/reference/kit-api.md), and [`gfx/*` / `sys/*` / `native/*` / `i18n`](docs/content/en/reference/gfx-sys-native-api.md) |

---

## Developer Toolchain (`etch` CLI)

- **Build-Before-Swap & Live Reload (`go tool etch dev` / `go tool etch dev --live`):** Go edits compile cleanly in the background while your current window stays responsive; compile errors leave the running app alive. Under `--live`, Process A preserves the OS window, GPU swapchain, and `StateVault` across reloads, hot-patches scalar literals (Tier 0) and `--watch-tokens` JSON files with zero recompilation, and opens the built-in DevTools Workbench (`F12`).
- **AOT WGSL Shaders (`go tool etch shaders`):** Compile `*.etch.wgsl` fragment shaders ahead of time into typed Go bindings (`gpu.ShaderAsset`) targeting SPIR-V 1.6, MSL 3.0/`.metallib`, and HLSL SM 5.1 with zero runtime compiler bloat.
- **Live Inspection & Probing (`go tool etch ctl`):** Scriptable local control plane (`--json`, `chain`) for inspecting retained UI trees (`tree`, `pick`, `highlight`), explaining pixels (`pixel`), auditing layout/idle/warnings (`audit layout`, `audit idle`, `warnings`), toggling GPU overlays, overriding dark/RTL/locale/scale, scrubbing motion clocks, synthesizing input, recording traces (`go tool etch trace`), and capturing deterministic screenshots.
- **Headless Testing (`ui/uitest`):** Drive real retained `ui.View` trees deterministically in `go test` with virtual clocks, accessibility queries, `MockFlyoutHost`, layout parity audits, and golden-image assertions — no OS window or display server required.
- **Release Packaging (`go tool etch build`, `icon`, `sign`, `notarize`, `package`):** Cross-compile stripped binaries, macOS `.app` bundles (`go tool etch build --bundle --name MyApp ./cmd/myapp`), icons, code signing, notarization, and distribution archives (`.dmg`, `.deb`, `.tar.gz`, `.zip`).

---

## Architecture

Etch co-designs four strictly layered tiers alongside a zero-CGO platform substrate (see [Architecture Overview](docs/content/en/guides/getting-started/architecture.md) and [Package Map & Import DAG](docs/content/en/reference/packages.md)):

- **Platform, System & Text (`etch`, `sys/*`, `native/*`, `gfx/text`, `i18n`):** Pure-Go (`CGO_ENABLED=0`) native OS windowing (AppKit on macOS, Win32/DirectComposition on Windows, Wayland `xdg-shell` on Linux), flyouts, menus, dialogs, clipboard, desktop shell/tray, input methods, spelling, accessibility bridges, platform text shaping (CoreText / DirectWrite / Pango), localization, and app lifecycle primitives.
- **L0 Retained Scene & GPU (`gfx/gpu`, `gfx/geom`, `gfx/svg`, internal `GPUScene` & RDG):** Compact retained GPU scene graph with direct **Metal 3.0+**, **Direct3D 12**, **Vulkan 1.3**, and deterministic **Software** renderers, render-graph lowering, pure-Go AOT `*.etch.wgsl` fragment shaders, zero-copy external textures, and GPU-accelerated vector/glyph rendering.
- **L1 Motion & Compositor Runtime (`motion`, internal `ChannelBank` & `Surface`):** Public springs, tweens, transitions, and scroll physics backed by a pointer-free `ChannelBank` driving display-rate motion, zero-idle-cost transient hover leases (`Handle.Interactive`), and 2D position/size/clip FLIP (`Handle.LayoutTransition`) in place without rebuilding UI trees.
- **L2 Retained UI & L3 Headless Kit (`ui`, `kit/*`):** Synchronous retained-arena UI tree with fine-grained `Scope`/`Memo` invalidation, Flex/Wrap/Grid/Custom layout, reactive `State[T]`/`Float` bindings, and 7 accessible headless primitives (`kit/control`, `kit/edit`, `kit/focus`, `kit/nav`, `kit/overlay`, `kit/pane`, `kit/collection`).

---

## Contributing to Etch

Contributors working directly inside the Etch repository can use the reproducible Nix shell (`go_1_27`, `CGO_ENABLED=0`, formatter, linters, and Vulkan validation layers) defined in [`flake.nix`](flake.nix):

```sh
direnv allow
CGO_ENABLED=0 go test ./...
```

---

## License

Copyright © 2026 Yu (Ekesti Labs)

Copyright © 2026 MyGo contributors

- **Source code:** [Apache-2.0](LICENSE); derived platform, text, and shell substrate from MyGo under MIT.
