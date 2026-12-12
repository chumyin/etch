### Etch

Native cross-platform UI and GPU runtime written in Go (`CGO_ENABLED=0` across macOS, Windows, and Linux), co-designing a retained UI layer tree, parameter/signal bindings, and direct Metal/GPU presentation without Electron or webviews.

#### Architecture

- **Platform & Text HAL (`internal/os`, `sys`, `native`, `gfx/text`, `i18n`):** Pure-Go (`CGO_ENABLED=0`) native OS windowing, surfaces, flyouts, input methods, spelling, accessibility bridges, text shaping, localization, and app lifecycle primitives across macOS, Windows, and Linux.
- **L0 Retained Scene & GPU (`gfx/gpu`, `gfx/geom`, `gfx/svg`, `internal/gfx/scene`, `internal/gpu`):** Compact retained GPU scene graph with direct Metal, Vulkan, D3D12, and Software renderers, render-graph passes, and GPU-accelerated vector/glyph rendering.
- **L1 Motion & Channel Runtime (`motion`, `internal/rt`):** Public springs, tweens, transitions, and scroll physics backed by a pointer-free `ChannelBank` driving display-rate motion, transient hover leases, and 2D position/size/clip FLIP (`LayoutTransition`) in-place without rebuilding UI trees.
- **L2 Retained UI & L3 Headless Kit (`ui`, `kit`):** Sync retained arena UI tree with scoped invalidation, flexbox/wrap/custom layout, reactive `State`/`Float` bindings, and accessible headless primitives (`control`, `edit`, `focus`, `nav`, `overlay`, `pane`, `collection`).

#### Development

```sh
direnv allow
```

Nix environment and formatter are defined in [`flake.nix`](flake.nix).

#### Dev Mode & CLI (`cmd/etch`)

Run an Etch application in **Standard Dev Mode** (zero-downtime **Build-Before-Swap**, automatic window/scroll/focus state handover, and zero-rebuild token hot-patching):

```sh
go run ./cmd/etch dev [flags] [pkg]
```

- **Build-Before-Swap:** Go edits compile cleanly in the background while your current window keeps running; compile errors leave the running app alive. On clean builds, `etch.OnReload` and `ui.View` preserve window geometry, scroll offsets, and focus across swaps.
- **Zero-Rebuild Token Hot-Patch:** Pass `--watch-tokens tokens.json` alongside `ui.DevColor` / `ui.DevFloat` to push theme colors and scalar tokens straight into L1 GPU `ParamTable`s without recompiling.
- **Live Inspection & Control (`etch ctl`):** Inspect UI trees (`tree`, `pick <x> <y>`, `highlight <id|off>`), toggle GPU overlays (`overlay damage|clips|rebuilds|layout|hits|all`), override environment (`env set dark rtl scale 2`), scrub L1 motion (`motion scale 0.25`, `motion pause`, `motion step`), record/replay input traces (`trace start|stop|replay`), and query 9-phase `internal/rt/probe` telemetry (`status`, `summary`, `memory`, `stream`).
- **Live Hosted Mode (`etch dev --live`):** Keeps the OS window, GPU renderer, DevTools, and native overlays hosted in Process A while hot-reloading the app worker in Process B over IPC with zero window teardown.
- **Release Packaging (`etch build`):** Build stripped binaries or macOS `.app` bundles (`etch build --bundle --name MyApp ./cmd/myapp`).

### License

Copyright © 2026 Yu (Ekesti Labs)

Copyright © 2026 MyGo contributors

- **Source code:** [Apache-2.0](LICENSE); derived platform, text, and shell substrate from MyGo under MIT.
