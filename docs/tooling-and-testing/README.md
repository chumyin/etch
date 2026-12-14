[Etch Docs](../README.md) › **Tooling, DevTools & Testing**

# Tooling, DevTools & Testing

Etch ships a self-contained, pure-Go toolchain (`cmd/etch`), a two-process live development host with an integrated GPU-rendered DevTools Workbench, a scriptable control plane (`etch ctl`), and a deterministic headless UI testing library (`ui/uitest`). Every layer is designed around **zero-CGO builds**, **zero runtime overhead when inactive**, and **identical behavior across macOS, Windows, and Linux**.

## Section Guide

| Guide | What You Will Learn |
| --- | --- |
| [CLI Reference](cli-reference.md) | Every `etch` command (`dev`, `build`, `shaders`, `icon`, `sign`, `notarize`, `package`, `i18n`, `trace`, `ctl`, `version`, `completion`), `etch.json` project manifest, and all `ETCH_*` environment variables. |
| [Live Mode & DevTools Workbench](live-mode-and-devtools.md) | Two-process `--live` architecture (Process A host + Process B app over `ETCHFRM2` SHM), Tier 0/1/3 hot reload including `*.etch.wgsl` shader reloads, `StateVault` preservation, reload Diff overlay, and every DevTools Workbench tab (`Elem`, `L1`, `Perf`, `Ctrl`, `Vault`). |
| [Automation, Control Plane & Probing (`etch ctl`)](ctl-automation-and-probing.md) | Complete `etch ctl` reference across all command groups, `chain` pipelines, zero-overhead `rule` triggers, `screenshot`, `trace`, and step-by-step debugging recipes. |
| [Testing with `ui/uitest`](testing-with-uitest.md) | Headless `TestView` construction, querying by TestID/Role/Text, driving pointer/keyboard/IME/accessibility interactions, deterministic virtual-clock stepping (`StepFrame`, `Settle`), OS `Flyout` testing (`MockFlyoutHost`), golden-image regression tests, and CI best practices. |

## How the Toolchain Fits Together

```mermaid
flowchart LR
    Code["Go + *.etch.wgsl + locales/*.json"] --> Dev["etch dev / etch dev --live"]
    Code --> Shaders["etch shaders (AOT WGSL)"]
    Code --> I18n["etch i18n (gen / sync / check)"]
    Code --> Build["etch build --bundle"]

    Dev --> Host["Process A: Persistent OS/GPU Host + DevTools"]
    Host <-->|"ETCHFRM2 SHM + IPC"| App["Process B: Your Etch App"]
    Ctl["etch ctl"] <-->|"Unix sock / loopback TCP"| Host

    Ctl -->|"trace stop -o trace.json"| Trace["etch trace (export / gen-test)"]
    Trace -->|"Perfetto JSON"| Perfetto["Chrome / Perfetto UI"]
    Trace -->|"Go replay helper"| UITest["go test (ui/uitest)"]

    Build --> Sign["etch sign / etch notarize"]
    Sign --> Pkg["etch package (.dmg / .deb / .tar.gz / .zip)"]
```

## Quick Workflow Index

- **Iterate with zero-flicker hot reload:** Run `etch dev --live` to keep OS windows and the GPU context alive across edits while automatically hot-patching scalar literals (Tier 0) or swapping the compiled binary (Tier 1). See [Live Mode & DevTools Workbench](live-mode-and-devtools.md).
- **Compile custom WGSL shaders ahead of time:** Place `*.etch.wgsl` files in any Go package and run `etch shaders` (or let `etch dev` and `etch build` run it automatically). See [CLI Reference](cli-reference.md#etch-shaders) and [Custom Shaders (AOT WGSL)](../graphics-and-shaders/shaders-wgsl-aot.md).
- **Inspect or automate a running app from your terminal or agent:** Run `etch ctl status`, `etch ctl tree`, `etch ctl pixel <x> <y>`, `etch ctl audit all`, or `etch ctl screenshot -o frame.png`. See [Automation, Control Plane & Probing](ctl-automation-and-probing.md).
- **Record user flows and turn them into unit tests:** Capture events with `etch ctl trace start` / `etch ctl trace stop -o flow.json`, then generate a deterministic `ui/uitest` helper with `etch trace gen-test flow.json -o flow_test.go`. See [Testing with `ui/uitest`](testing-with-uitest.md).
- **Ship signed, notarized release bundles:** Configure `etch.json`, then run `etch build --bundle`, `etch sign`, `etch notarize`, and `etch package --checksums`. See [End-to-End Shipping Checklist](cli-reference.md#end-to-end-shipping-checklist-macos--windows--linux) and [CI/CD Runner & Tooling Requirements Matrix](cli-reference.md#cicd-runner--tooling-requirements-matrix).

> [!TIP]
> **Agent / CI Verification Quick-Recipe**
> For non-interactive scripts and AI coding agents, always pass `--json --no-color --timeout 15s` (and `--addr` when targeting a specific session). Launch an app with `ETCH_PROBE_ADDR=127.0.0.1:0` (or `etch dev --live`), discover its address via `etch ctl --json sessions`, and run a deterministic single-round-trip verification gate:
>
> ```bash
> etch ctl --json --no-color --timeout 20s --addr "$ADDR" chain \
>   'input click --test-id save-btn' \
>   'wait_idle_ms 3000' \
>   'audit layout' \
>   'audit idle' \
>   'warnings' \
>   'screenshot --out verify.png'
> ```
>
> For headless Linux CI without a Wayland compositor, run `go test ./...` with [`ui/uitest`](testing-with-uitest.md) instead of launching a live window. See [Automation, Control Plane & Probing](ctl-automation-and-probing.md#agent--ci-verification-quick-recipe) for full details.

## See Also

- [Getting Started](../getting-started/README.md) — installation, quickstart, and architecture overview
- [Custom Shaders (AOT WGSL)](../graphics-and-shaders/shaders-wgsl-aot.md) — authoring `*.etch.wgsl` fragment shaders and typed `struct Params`
- [Internationalization (`i18n`)](../platform-and-system/i18n-and-localization.md) — ICU message catalogs, plural rules, and locale switching
- [API Reference](../reference/README.md) — full exported symbol index for `etch`, `ui`, `ui/uitest`, `kit/*`, `gfx/*`, and `sys/*`
