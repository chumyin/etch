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

### License

Copyright © 2026 Yu (Ekesti Labs)

Copyright © 2026 MyGo contributors

- **Source code:** [Apache-2.0](LICENSE); derived platform, text, and shell substrate from MyGo under MIT.
