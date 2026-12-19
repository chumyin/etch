+++
title = "Tooling, DevTools & Testing"
nav_title = "Tooling & Testing"
description = "Pure-Go etch CLI toolchain, two-process live hot reload and GPU DevTools Workbench, scriptable etch ctl control plane, and deterministic headless ui/uitest testing."
badge = "DX"
collapsed = true
+++

# Tooling, DevTools & Testing

Etch ships a pure-Go CLI (`cmd/etch`), a two-process `--live` host with a GPU-rendered DevTools Workbench, a scriptable control plane (`go tool etch ctl`), and a deterministic headless test harness (`ui/uitest`) :badge[Zero CGO]{variant="accent"} :badge[Zero Idle Overhead]{variant="tip"}.

## Section Guide

:::cards{cols=2}
::card{title="CLI Reference (etch)" href="/guides/tooling-and-testing/cli-reference" badge="13 Commands" description="dev, ctl, trace, build, keygen, shaders, icon, sign, notarize, package, i18n, version, completion, etch.json, release checklist, and ETCH_* env vars."}
::
::card{title="Live Mode & DevTools Workbench" href="/guides/tooling-and-testing/live-mode-and-devtools" badge="F12" description="Two-process --live host over ETCHFRM2 SHM, Tier 0–3 hot reload including *.etch.wgsl shaders, StateVault preservation, Reload Diff, and 5 DevTools tabs."}
::
::card{title="Automation & Probing (etch ctl)" href="/guides/tooling-and-testing/ctl-automation-and-probing" badge="JSON IPC" description="Command reference, single-round-trip chain pipelines, zero-overhead rule triggers, software PNG screenshots, trace recording, and debugging recipes."}
::
::card{title="Testing with ui/uitest" href="/guides/tooling-and-testing/testing-with-uitest" badge="Headless" description="TestView, TestID/Role/Text queries, synthetic pointer/keyboard/IME/a11y input, virtual clock settling, MockFlyoutHost, and golden-image assertions."}
::
:::

## Toolchain Flow

::blueprint
+++
label = "Source files feed etch dev --live (persistent host and app over SHM/IPC), etch ctl (local JSON IPC and traces for ui/uitest), and shaders/i18n/build (signing, notarizing, and release packaging)."
grid = [54, 17]
parts = [
  { id = "src", at = [0.5, 6.5], size = [8, 3.5], label = "Source", note = "*.go · *.wgsl" },
  { id = "dev", at = [13, 1], size = [12, 3.5], label = "etch dev --live", note = "watch · tier0 · host", accent = true },
  { id = "ctl", at = [13, 6.5], size = [12, 3.5], label = "etch ctl", note = "JSON IPC · rules" },
  { id = "bld", at = [13, 12], size = [12, 3.5], label = "shaders · i18n · build", note = "AOT codegen", fill = "solid" },
  { id = "app", at = [30, 1], size = [11, 3.5], label = "App (SHM + IPC)", note = "Process A + B" },
  { id = "trc", at = [30, 6.5], size = [11, 3.5], label = "etch trace", note = "Perfetto · gen-test" },
  { id = "shp", at = [30, 12], size = [11, 3.5], label = "sign · notarize", note = "package · deltas" },
  { id = "tst", at = [44, 6.5], size = [9, 3.5], label = "ui/uitest", note = "go test", fill = "hatch" },
  { id = "rel", at = [44, 12], size = [9, 3.5], label = "Release", note = ".app · .exe · .deb", accent = true },
]
wires = [
  { from = "src.e", to = "dev.w", style = "signal" },
  { from = "src.e", to = "ctl.w" },
  { from = "src.e", to = "bld.w" },
  { from = "dev.e", to = "app.w", label = "SHM + IPC", style = "signal" },
  { from = "app.s", to = "ctl.n", style = "dashed" },
  { from = "ctl.e", to = "trc.w", label = "trace" },
  { from = "trc.e", to = "tst.w" },
  { from = "bld.e", to = "shp.w", style = "signal" },
  { from = "shp.e", to = "rel.w", style = "signal" },
]
+++
::

## Common Workflows

| Task | Command | Guide |
| :--- | :--- | :--- |
| Pin CLI in `go.mod` | `go get -tool ekesti.dev/etch/cmd/etch` | [Installing the CLI](./cli-reference.md#installing-the-cli) |
| Zero-flicker live reload | `go tool etch dev --live` | [Live Mode & DevTools](./live-mode-and-devtools.md) |
| Compile `*.etch.wgsl` AOT | `go tool etch shaders` | [`etch shaders`](./cli-reference.md#etch-shaders) |
| Inspect or probe a live app | `go tool etch ctl status \| tree \| pixel <x> <y> \| audit all` | [Automation & Probing](./ctl-automation-and-probing.md) |
| Record flow to `ui/uitest` | `go tool etch trace gen-test flow.json -o flow_test.go` | [Testing with `ui/uitest`](./testing-with-uitest.md) |
| Build, sign & ship bundles | `go tool etch build --bundle && sign && notarize && package` | [Shipping Checklist](./cli-reference.md#end-to-end-shipping-checklist) |

::callout
+++
type = "tip"
title = "Agent / CI Verification Gate"
+++
Pass `--json --no-color --timeout 20s` (and `--addr` for a specific session). On headless Linux CI without Wayland, run `go test ./...` with [`ui/uitest`](./testing-with-uitest.md) instead of launching a live window.

```bash [verify.sh]
go tool etch ctl --json --no-color --timeout 20s --addr "$ADDR" chain \
  'input click --test-id save-btn' \
  'wait_idle_ms 3000' \
  'audit layout' \
  'audit idle' \
  'warnings' \
  'screenshot --out verify.png'
```
::

## See Also

- [Getting Started](../getting-started/index.md) — installation, quickstart, and architecture
- [Custom Shaders (AOT WGSL)](../graphics-and-shaders/shaders-wgsl-aot.md) — authoring `*.etch.wgsl` fragment shaders
- [Internationalization (`i18n`)](../platform-and-system/i18n-and-localization.md) — ICU message catalogs and plural rules
- [API Reference](../../reference/index.md) — exported symbols across `etch`, `ui`, `kit/*`, `gfx/*`, and `sys/*`
