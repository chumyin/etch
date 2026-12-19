# Etch

Native cross-platform desktop UI framework for pure Go (`CGO_ENABLED=0`) on macOS, Windows, and Linux Wayland. Etch renders directly via **Metal**, **Direct3D 12**, **Vulkan 1.3**, and a deterministic **Software** backend — with native OS windows, text shaping, 120+ Hz GPU animations, AOT WGSL shaders, and headless `go test` support. No Electron, webviews, or C compiler.

[Docs](docs/content/en/index.md) (`etch.ekesti.dev`, coming soon) · [Examples](examples/README.md) · [llms.txt](llms.txt) · [AGENTS.md](AGENTS.md) · [License](LICENSE)

## Quick Start

Requires Go 1.27.3+ (`CGO_ENABLED=0`). Linux desktop windows require Wayland (`WAYLAND_DISPLAY`); use `ui/uitest` for headless CI.

```sh
mkdir hello-etch && cd hello-etch
go mod init example.com/hello-etch
go get github.com/ekesti/etch
go get -tool github.com/ekesti/etch/cmd/etch
```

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

```sh
go tool etch dev          # build-before-swap hot reload
go tool etch dev --live   # persistent window, live reload, DevTools (F12)
```

## Tooling

- **`go tool etch dev [--live]`** — Build-before-swap hot reload, persistent GPU/state window, and DevTools Workbench.
- **`go tool etch shaders`** — Ahead-of-time `*.etch.wgsl` compilation to SPIR-V, MSL/metallib, and HLSL.
- **`go tool etch ctl` / `trace`** — Scriptable UI tree inspection, pixel probing, audits, input synthesis, and screenshots.
- **`go tool etch build` / `package`** — Cross-compiled binaries, `.app` bundles, signing, notarization, and release archives.
- **`ui/uitest`** — Deterministic headless testing in `go test` with virtual clocks and golden assertions.

## Architecture

- **Platform & Text** (`etch`, `sys/*`, `native/*`, `gfx/text`, `i18n`) — Pure-Go windowing, menus, dialogs, clipboard, accessibility, CoreText/DirectWrite/Pango shaping, and localization.
- **L0 GPU Scene** (`gfx/gpu`, `gfx/geom`, `gfx/svg`) — Retained scene graph with Metal, D3D12, Vulkan 1.3, and Software renderers plus AOT WGSL shaders.
- **L1 Motion** (`motion`) — Display-rate springs, tweens, scroll physics, hover leases, and FLIP transitions without UI tree rebuilds.
- **L2 UI & L3 Kit** (`ui`, `kit/*`) — Retained-arena UI tree with Flex/Wrap/Grid layout, reactive `State[T]`, and 7 headless accessible primitive packages.

## Contributing

```sh
direnv allow           # Nix dev shell from flake.nix
CGO_ENABLED=0 go test ./...
```

## License

Copyright © 2026 Yu (Ekesti Labs) · Copyright © 2026 MyGo contributors

Apache-2.0 for Etch source code; derived platform, text, and shell substrate from MyGo under MIT. See [LICENSE](LICENSE).
