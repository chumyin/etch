+++
title = "Tooling, DevTools & Testing"
nav_title = "Tooling & Testing"
description = "Pure-Go etch CLI toolchain, two-process live hot reload and GPU DevTools Workbench, scriptable etch ctl control plane, and deterministic headless ui/uitest testing."
badge = "DX"
collapsed = true
+++

# Tooling, DevTools & Testing

Etch ships a self-contained, pure-Go toolchain (`cmd/etch`), a two-process live development host with an integrated GPU-rendered DevTools Workbench, a scriptable control plane (`go tool etch ctl`), and a deterministic headless UI testing library (`ui/uitest`) :badge[Zero-CGO Builds]{variant="accent"} :badge[Zero Inactive Overhead]{variant="tip"} :badge[macOS · Windows · Linux]{variant="info"}. Every layer is designed around **zero-CGO builds**, **zero runtime overhead when inactive**, and **identical behavior across macOS, Windows, and Linux**.

## Section Guide

:::cards{cols=2}
::card{title="CLI Reference (etch)" href="/guides/tooling-and-testing/cli-reference" badge="12 Commands" description="Every etch command (dev, build, shaders, icon, sign, notarize, package, i18n, trace, ctl, version, completion), etch.json manifest, shipping checklist, and all ETCH_* env vars."}
::
::card{title="Live Mode & DevTools Workbench" href="/guides/tooling-and-testing/live-mode-and-devtools" badge="F12" description="Two-process --live architecture over ETCHFRM2 SHM, Tier 0/1/2/3 hot reload including *.etch.wgsl shaders, StateVault preservation, Reload Diff overlay, and all 5 DevTools tabs."}
::
::card{title="Automation & Probing (etch ctl)" href="/guides/tooling-and-testing/ctl-automation-and-probing" badge="JSON IPC" description="Complete etch ctl command reference, single-round-trip chain pipelines, zero-overhead rule triggers, screenshot, trace, and step-by-step debugging recipes."}
::
::card{title="Testing with ui/uitest" href="/guides/tooling-and-testing/testing-with-uitest" badge="Headless" description="Headless TestView construction, querying by TestID/Role/Text, pointer/keyboard/IME/a11y synthesis, deterministic virtual clock, MockFlyoutHost, and golden-image assertions."}
::
:::

## How the Toolchain Fits Together

```mermaid
flowchart LR
    Code["Go + *.etch.wgsl + locales/*.json"] --> Dev["go tool etch dev / go tool etch dev --live"]
    Code --> Shaders["go tool etch shaders (AOT WGSL)"]
    Code --> I18n["go tool etch i18n (gen / sync / check)"]
    Code --> Build["go tool etch build --bundle"]

    Dev --> Host["Process A: Persistent OS/GPU Host + DevTools"]
    Host <-->|"ETCHFRM2 SHM + IPC"| App["Process B: Your Etch App"]
    Ctl["go tool etch ctl"] <-->|"Unix sock / loopback TCP"| Host

    Ctl -->|"trace stop -o trace.json"| Trace["go tool etch trace (export / gen-test)"]
    Trace -->|"Perfetto JSON"| Perfetto["Chrome / Perfetto UI"]
    Trace -->|"Go replay helper"| UITest["go test (ui/uitest)"]

    Build --> Sign["go tool etch sign / go tool etch notarize"]
    Sign --> Pkg["go tool etch package (.dmg / .deb / .tar.gz / .zip)"]
```

## Quick Workflow Index

- **Add the project-scoped CLI to `go.mod`:** Run `go get -tool github.com/ekesti/etch/cmd/etch` once to pin `tool github.com/ekesti/etch/cmd/etch` in your module, then run any command with `go tool etch <command>`. See [Installing the CLI](./cli-reference.md#installing-the-cli).
- **Iterate with zero-flicker hot reload:** Run `go tool etch dev --live` to keep OS windows and the GPU context alive across edits while automatically hot-patching scalar literals (Tier 0) or swapping the compiled binary (Tier 1). See [Live Mode & DevTools Workbench](./live-mode-and-devtools.md).
- **Compile custom WGSL shaders ahead of time:** Place `*.etch.wgsl` files in any Go package and run `go tool etch shaders` (or let `go tool etch dev` and `go tool etch build` run it automatically). See [CLI Reference](./cli-reference.md#etch-shaders) and [Custom Shaders (AOT WGSL)](../graphics-and-shaders/shaders-wgsl-aot.md).
- **Inspect or automate a running app from your terminal or agent:** Run `go tool etch ctl status`, `go tool etch ctl tree`, `go tool etch ctl pixel <x> <y>`, `go tool etch ctl audit all`, or `go tool etch ctl screenshot -o frame.png`. See [Automation, Control Plane & Probing](./ctl-automation-and-probing.md).
- **Record user flows and turn them into unit tests:** Capture events with `go tool etch ctl trace start` / `go tool etch ctl trace stop -o flow.json`, then generate a deterministic `ui/uitest` helper with `go tool etch trace gen-test flow.json -o flow_test.go`. See [Testing with `ui/uitest`](./testing-with-uitest.md).
- **Ship signed, notarized release bundles:** Configure `etch.json`, then run `go tool etch build --bundle`, `go tool etch sign`, `go tool etch notarize`, and `go tool etch package --checksums`. See [End-to-End Shipping Checklist](./cli-reference.md#end-to-end-shipping-checklist-macos--windows--linux) and [CI/CD Runner & Tooling Requirements Matrix](./cli-reference.md#cicd-runner--tooling-requirements-matrix).

::callout
+++
type = "tip"
title = "Agent / CI Verification Quick-Recipe"
+++
For non-interactive scripts and AI coding agents, always pass `--json --no-color --timeout 15s` (and `--addr` when targeting a specific session). Launch an app with `ETCH_PROBE_ADDR=127.0.0.1:0` (or `go tool etch dev --live`), discover its address via `go tool etch ctl --json sessions`, and run a deterministic single-round-trip verification gate:

```bash [verify.sh]
go tool etch ctl --json --no-color --timeout 20s --addr "$ADDR" chain \
  'input click --test-id save-btn' \
  'wait_idle_ms 3000' \
  'audit layout' \
  'audit idle' \
  'warnings' \
  'screenshot --out verify.png'
```

For headless Linux CI without a Wayland compositor, run `go test ./...` with [`ui/uitest`](./testing-with-uitest.md) instead of launching a live window. See [Automation, Control Plane & Probing](./ctl-automation-and-probing.md#agent--ci-verification-quick-recipe) for full details.
::

## See Also

- [Getting Started](../getting-started/index.md) — installation, quickstart, and architecture overview
- [Custom Shaders (AOT WGSL)](../graphics-and-shaders/shaders-wgsl-aot.md) — authoring `*.etch.wgsl` fragment shaders and typed `struct Params`
- [Internationalization (`i18n`)](../platform-and-system/i18n-and-localization.md) — ICU message catalogs, plural rules, and locale switching
- [API Reference](../../reference/index.md) — full exported symbol index for `etch`, `ui`, `ui/uitest`, `kit/*`, `gfx/*`, and `sys/*`
