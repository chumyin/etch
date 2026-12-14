[Etch Docs](../README.md) › [Getting Started](./README.md)

# Installation & Environment Setup

Etch 1.0 compiles and ships as **pure Go (`CGO_ENABLED=0`)** across macOS, Windows, and Linux. You do not need Xcode's C compiler, MinGW, MSVC, or C/GTK development headers to build or cross-compile an Etch application.

---

## 1. Go Toolchain & Zero-CGO Requirement

Check the module's minimum Go toolchain in `go.mod`:

- **Go version:** **Go 1.27.3** or newer (`go 1.27.3`).
- **CGO:** **`CGO_ENABLED=0`** is the default and supported configuration for normal builds, unit tests, and cross-compilation.
  - **Race detector note:** Go's `-race` flag requires CGO and a host C compiler. Use `CGO_ENABLED=0` for normal builds/tests/cross-compiles, and switch to `CGO_ENABLED=1 go test -race ./...` only when running the race detector locally or on a CI runner with a C toolchain installed.

Because Etch talks to native OS windowing and GPU libraries dynamically at runtime with zero CGO:

- `go build` and `go test` remain fast and hermetic.
- Cross-compiling from macOS to Windows or Linux (or vice versa) requires only `GOOS` and `GOARCH` (or `etch build --platform`).
- No C headers, `pkg-config`, or platform SDKs are required at compile time.

Verify your Go toolchain:

```sh
go version
# e.g. go version go1.27.3 ...

go env CGO_ENABLED GOOS GOARCH
```

---

## 2. Platform Runtime Requirements

While building requires only Go, **running** an Etch app dynamically loads the host OS's native windowing and GPU libraries at startup. Every platform also includes a deterministic **CPU Software renderer** fallback (`software`) if a hardware GPU is unavailable or if repeated GPU device loss occurs.

### macOS (`darwin/arm64`, `darwin/amd64`)

- **OS:** macOS 13.0+ (default bundle `LSMinimumSystemVersion` is `13.0`, configurable in `etch.json`).
- **Windowing:** Native AppKit / CoreAnimation.
- **GPU backend order (`auto`):**
  1. **Metal 3.0+** (`metal`) — primary backend.
  2. **Vulkan 1.3** (`vulkan`, e.g. via MoltenVK) — secondary fallback if Metal cannot initialize.
  3. **Software** (`software`) — automatic fallback if no GPU initializes.
- **Optional Xcode Command Line Tools:** Only needed if you want:
  - Precompiled `.metallib` bytecode embedded by `etch shaders` (otherwise `etch shaders` embeds MSL 3.0 source, which Metal compiles cleanly at runtime—or pass `--no-metallib` to skip `xcrun` explicitly).
  - macOS `.icon` asset catalog compilation (`actool`), code signing (`codesign` via `etch sign`), or Apple notarization (`xcrun notarytool` / `stapler` via `etch notarize`).

### Windows (`windows/amd64`, `windows/arm64`)

- **OS:** Windows 10 (1903+) or Windows 11 (22H2+ for native Mica/Acrylic backdrop vibrancy).
- **Windowing:** Native Win32 + DirectComposition + UI Automation (UIA).
- **GPU backend order (`auto`):**
  1. **Direct3D 12** (`d3d12`, Shader Model 5.1) — primary backend.
  2. **Software** (`software`) — automatic fallback.
- **No MSVC / Windows SDK required to build:** `etch build --bundle` synthesizes Windows PE resource `.syso` files (application icon and version metadata) in pure Go.

### Linux (`linux/amd64`, `linux/arm64`)

- **Display Server:** **Wayland-only** (`xdg-shell`, requires `WAYLAND_DISPLAY`) with D-Bus / XDG Desktop Portal integration for themes, file dialogs, notifications, and shell services.
  - Pure X11 sessions and `Xvfb` are **not** supported by Etch 1.0's Linux windowing driver (`App.Run()` returns `wayland: connect failed (is WAYLAND_DISPLAY set?)`). For headless Linux CI without a Wayland compositor, use [`ui/uitest`](../tooling-and-testing/testing-with-uitest.md) instead of `Xvfb`.
- **Runtime shared libraries:** Standard desktop libraries loaded dynamically at runtime:
  - `libvulkan.so.1` (Vulkan 1.3 driver, e.g. Mesa RADV/ANV or NVIDIA) for hardware rendering.
  - `libxkbcommon.so.0` (keyboard layout/keymap handling), Fontconfig / system fonts.
  - A Wayland compositor implementing `xdg-shell` (GNOME, KDE Plasma, Sway, Hyprland, etc.).
- **GPU backend order (`auto`):**
  1. **Vulkan 1.3** (`vulkan`) — requires a physical graphics device exposing Vulkan 1.3 (`VK_KHR_surface`, `VK_KHR_wayland_surface`, synchronization2, dynamic rendering).
  2. **Software** (`software`) — automatic fallback when Vulkan 1.3 or a compatible GPU is absent.

> [!TIP]
> - On **Windows (Direct3D 12)** and **Linux (Vulkan)**, Etch warms up the shared GPU device asynchronously at startup; set `ETCH_NO_GPU_PREWARM=1` to disable startup prewarming on either platform.
> - You can inspect the active GPU backend and device diagnostics of a running dev app with `etch ctl diag` or `etch ctl status`, or enable Vulkan validation layers with `ETCH_VK_VALIDATION=1`. See [Backends & Performance](../graphics-and-shaders/backends-and-performance.md) and [CLI Reference](../tooling-and-testing/cli-reference.md) for all runtime flags and environment variables.

---

## 3. Installing the `etch` CLI

The `etch` CLI (`cmd/etch`) provides live development ([`etch dev`](../tooling-and-testing/live-mode-and-devtools.md)), runtime inspection ([`etch ctl`](../tooling-and-testing/ctl-automation-and-probing.md)), AOT WGSL shader compilation (`etch shaders`), `i18n` catalog codegen ([`etch i18n`](../platform-and-system/i18n-and-localization.md)), icon conversion (`etch icon`), OS bundle builds (`etch build --bundle`), signing/notarization (`etch sign`, `etch notarize`), and release packaging (`etch package`).

Install it globally into `$GOPATH/bin` (or `$GOBIN`):

```sh
CGO_ENABLED=0 go install github.com/ekesti/etch/cmd/etch@latest
```

Verify the installation:

```sh
etch version
# Example output: etch v0.10.0 (darwin/arm64)
```

Or run it directly inside an Etch module without installing globally:

```sh
go run github.com/ekesti/etch/cmd/etch version
```

Enable shell tab-completion (Bash, Zsh, Fish, or PowerShell):

```sh
# Zsh example
etch completion zsh > "${fpath[1]}/_etch"
```

---

## 4. Creating a New Project

Etch applications are standard Go modules. Create a directory, initialize `go.mod`, and add `github.com/ekesti/etch`:

```sh
mkdir hello-etch && cd hello-etch
go mod init example.com/hello-etch
go get github.com/ekesti/etch
```

Optionally add an `etch.json` manifest in the project root. `etch build`, `etch dev`, `etch i18n`, `etch icon`, `etch sign`, and `etch package` read defaults from `etch.json` automatically:

```json
{
  "name": "Hello Etch",
  "slug": "hello-etch",
  "id": "com.example.helloetch",
  "version": "0.1.0",
  "main": ".",
  "out": "dist",
  "icon": "resources/icon.png",
  "macos": {
    "minVersion": "13.0"
  },
  "linux": {
    "categories": ["Utility"]
  }
}
```

Every field in `etch.json` is optional—omitted fields fall back to sensible conventions (directory name, `0.1.0`, `main: "."`, `out: "dist"`, and `resources/icon.png` if present). Unknown JSON fields are rejected at load time so typos fail fast.

### Verifying Your Environment

Before running `etch dev` or `go test ./...`, add a `main.go` (follow Step 2a of the **[Quickstart](quickstart.md)**—it takes ~25 lines). Once `main.go` is in place, you can verify your setup end to end:

1. Launch your app in dev mode and query live diagnostics from a second terminal:
   ```sh
   etch dev
   # In another terminal:
   etch ctl status
   etch ctl diag
   ```
   `etch ctl diag` prints the active GPU backend, viewport scale, surface capabilities, and live frame telemetry.
2. Once you add [`ui/uitest`](../tooling-and-testing/testing-with-uitest.md) tests (no display server required on macOS, Windows, or Linux CI):
   ```sh
   CGO_ENABLED=0 go test ./...
   # Optional: when a C toolchain is available, run Go's race detector with CGO_ENABLED=1:
   # CGO_ENABLED=1 go test -race ./...
   ```

---

## 5. Cross-Compilation Matrix

Because Etch uses `CGO_ENABLED=0` and AOT-compiled build-tagged shader files (`shaders_darwin_gen.go`, `shaders_linux_gen.go`, `shaders_windows_gen.go`), you can cross-compile binaries and OS bundles from **any** host OS using `etch build --platform <GOOS>/<GOARCH>`.

| Target `--platform` | Bundle Output (`--bundle`) | Graphics Backend | Notes |
| :--- | :--- | :--- | :--- |
| `darwin/arm64` | `<Name>.app` | Metal 3.0 / Software | Ad-hoc signed automatically when built on macOS (`--skip-sign` to disable) |
| `darwin/amd64` | `<Name>.app` | Metal 3.0 / Software | Intel macOS bundle |
| `darwin/universal` | `<Name>.app` (fat Mach-O) | Metal 3.0 / Software | Builds both `arm64` and `amd64` and links a Universal Mach-O binary in pure Go—works from Linux and Windows hosts too! |
| `windows/amd64` | `<Name>.exe` (+ resources) | Direct3D 12 / Software | Embeds `-H=windowsgui` (disable with `--console`) and synthesizes `.syso` icon/version resources in pure Go |
| `windows/arm64` | `<Name>.exe` (+ resources) | Direct3D 12 / Software | ARM64 Windows executable + resources |
| `linux/amd64` | `<Name>.AppDir` | Vulkan 1.3 / Software | Generates `.desktop` entry, icon hierarchy, and `AppRun`; package to `.tar.gz`/`.deb` with `etch package` |
| `linux/arm64` | `<Name>.AppDir` | Vulkan 1.3 / Software | ARM64 Linux AppDir |

Example cross-platform build commands from a single machine:

```sh
# Universal macOS .app bundle
etch build --bundle --platform darwin/universal

# Windows GUI executable with embedded icon & version metadata
etch build --bundle --platform windows/amd64

# Linux AppDir ready for `etch package --format tar.gz,deb`
etch build --bundle --platform linux/amd64
```

> [!NOTE]
> When your project contains [`*.etch.wgsl`](../graphics-and-shaders/shaders-wgsl-aot.md) custom shaders, `etch build` automatically runs the pure-Go Naga AOT compiler (`etch shaders`) before compiling Go, generating SPIR-V 1.6 (Linux), HLSL SM 5.1 (Windows), and MSL 3.0 / optional `.metallib` (macOS). Pass `--no-shaders` only if you have already run `etch shaders` separately.

---

## 6. Contributing to Etch (Optional Nix Shell)

Application developers do **not** need Nix. If you are contributing directly to the Etch repository itself, it includes a reproducible [`flake.nix`](../../flake.nix) shell pinning Go 1.27 (`CGO_ENABLED=0`), `golangci-lint`, `gopls`, and Vulkan loader/validation layers:

```sh
nix develop
# or, with direnv installed:
direnv allow
```

---

## See Also

- [Quickstart](quickstart.md) — build and run your first interactive Etch app.
- [Troubleshooting & FAQ](troubleshooting.md) — common layout, state, blank-window, and Wayland/GPU fixes.
- [CLI Reference](../tooling-and-testing/cli-reference.md) — full flag reference for `etch dev`, `etch build`, `etch shaders`, `etch sign`, `etch notarize`, and `etch package`.
- [Backends & Performance](../graphics-and-shaders/backends-and-performance.md) — GPU backend architecture, fallback rules, and frame-budget profiling.
- [Architecture Overview](architecture.md) — how Etch's pure-Go OS bindings, motion runtime, and GPU renderers work under the hood.
- [Packages](../reference/packages.md) — public package map and import boundaries.
- [API Reference Conventions](../reference/README.md#api-conventions) — Ownership, main-thread rules, DIP vs. physical pixels, and import boundaries.
