### Etch

Native cross-platform UI and GPU runtime written in Go (`CGO_ENABLED=0` across macOS, Windows, and Linux), co-designing a retained UI layer tree, parameter/signal bindings, and direct Metal/GPU presentation without Electron or webviews.

#### Architecture

- **Platform & Text HAL:** Pure-Go (`CGO_ENABLED=0`) native OS windowing, surfaces, input methods, accessibility bridges, text shaping, and app lifecycle primitives.
- **Retained Layers & Co-Refined GPU:** Retained GPU layers, compact instance/text buffers, GPU-side parameter/palette bindings, and incremental accessibility updates without whole-tree immediate-mode rebuilds.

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
- **Live Inspection & Control (`etch ctl`):** Inspect UI trees (`tree`, `pick <x> <y>`, `highlight <id|off>`), toggle GPU overlays (`overlay damage|clips|rebuilds|layout|hits|all`), override environment (`env set dark rtl scale 2`), scrub L1 motion (`motion scale 0.25`, `motion pause`, `motion step`), record/replay input traces (`trace start|stop|replay`), and query 9-phase `rt/probe` telemetry (`status`, `summary`, `memory`, `stream`).
- **Release Packaging (`etch build`):** Build stripped binaries or macOS `.app` bundles (`etch build --bundle --name MyApp ./cmd/myapp`). *(Always-live hosted window mode via `etch dev --live` is tracked as Phase 2.)*

### License

Copyright © 2026 Yu (Ekesti Labs)

Copyright © 2026 MyGo contributors

- **Source code:** [Apache-2.0](LICENSE); derived platform, text, and shell substrate from MyGo under MIT.
