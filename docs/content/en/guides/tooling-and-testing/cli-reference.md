+++
title = "CLI Reference (etch)"
nav_title = "CLI Reference"
description = "Complete reference for all 13 etch CLI commands, etch.json project manifest, signed auto-updates, release shipping checklist, CI/CD runner requirements, and every ETCH_* environment variable."
badge = "CLI"
+++

# CLI Reference (`etch`)

The `etch` command-line tool (`github.com/ekesti/etch/cmd/etch`) is the unified pure-Go toolchain for developing, inspecting, compiling shaders and localization catalogs, building OS bundles, code-signing, notarizing, and packaging Etch desktop applications :badge[Pure Go]{variant="tip"} :badge[CGO_ENABLED=0]{variant="accent"}.

## Installing the CLI

Add `cmd/etch` as a **project-scoped Go tool** in your `go.mod` (recommended, zero CGO required):

```bash [install.sh]
go get -tool github.com/ekesti/etch/cmd/etch
go tool etch version
```

This records `tool github.com/ekesti/etch/cmd/etch` in your `go.mod`, pinning the exact CLI version alongside your `github.com/ekesti/etch` module dependency so every developer and CI runner invokes the same toolchain via `go tool etch <command>` with no global installation or `PATH` setup.

Example output (matches `internal/version/version.go`):

```text
etch v0.10.0 (darwin/arm64)
```

::callout
+++
type = "note"
title = "Optional global install fallback"
+++
If you occasionally want `etch` on your `PATH` outside a Go module, you can optionally install it globally with `go install github.com/ekesti/etch/cmd/etch@latest`. For project repositories, `//go:generate`, and CI pipelines, prefer `go get -tool github.com/ekesti/etch/cmd/etch` and `go tool etch` so the CLI version stays locked to `go.mod`.
::

## Global Flags & Exit Codes

```text
go tool etch [global-flags] <command> [command-flags] [args...]
```

| Global Flag | Default | Description |
| :--- | :--- | :--- |
| `--no-color` | `false` | Disable ANSI color output (also honored when `NO_COLOR` is set or `TERM=dumb`). |
| `--version`, `-v` | — | Print `etch v<version>` and exit. |
| `--help`, `-h` | — | Print styled help for any command or subcommand. |

**Exit codes:**
- `0` — Success.
- `1` — Runtime, build, signing, or control-plane error.
- `2` — CLI usage or flag parsing error.

## Command Groups

| Group | Commands |
| :--- | :--- |
| **Development** | [`etch dev`](#etch-dev), [`etch ctl`](#etch-ctl), [`etch trace`](#etch-trace) |
| **Build & Release** | [`etch build`](#etch-build), [`etch keygen`](#etch-keygen), [`etch shaders`](#etch-shaders), [`etch icon`](#etch-icon), [`etch sign`](#etch-sign), [`etch notarize`](#etch-notarize), [`etch package`](#etch-package) |
| **Tooling** | [`etch i18n`](#etch-i18n), [`etch version`](#etch-version), [`etch completion`](#etch-completion) |

---

## Project Manifest (`etch.json`)

Commands such as `go tool etch dev`, `go tool etch build`, `go tool etch icon`, `go tool etch sign`, `go tool etch package`, `go tool etch i18n`, and dynamic shell completion read project defaults from `etch.json` in the working directory (or via `--config <path>`). Unknown fields are rejected during validation.

```json [etch.json]
{
  "name": "Notes",
  "slug": "notes",
  "id": "com.acme.notes",
  "version": "1.2.0",
  "copyright": "Copyright 2026 Acme Inc.",
  "publisher": "Acme Inc.",
  "license": "MIT",
  "main": "./cmd/notes",
  "out": "dist",
  "icon": "resources/icon.png",
  "resources": ["assets/templates"],
  "resourcesExclude": ["**/*.bak", "**/scratch/**"],
  "urlSchemes": ["notes"],
  "fileAssociations": [
    {
      "ext": ["note", "md"],
      "name": "Notes Document",
      "mimeType": "text/markdown",
      "role": "Editor"
    }
  ],
  "i18n": {
    "dir": "locales",
    "source": "en",
    "lookup": false
  },
  "updates": {
    "publicKey": "<base64-ed25519-pub-from-etch-keygen>",
    "feedUrl": "https://updates.acme.example",
    "url": "https://dl.acme.example",
    "artifactsUrl": "https://dl.acme.example/releases/v{version}",
    "mirrors": ["https://github.com/acme/notes/releases/download/v{version}"],
    "changelog": "changelogs",
    "deltas": 3
  },
  "macos": {
    "minVersion": "13.0",
    "icon": "resources/AppIcon.icon",
    "signingIdentity": "Developer ID Application: Acme Inc. (TEAMID)",
    "entitlements": "build/entitlements.plist",
    "helperEntitlements": {},
    "dmgTitle": "Notes",
    "category": "public.app-category.productivity",
    "notarize": {
      "keychainProfile": "notes-notarize"
    },
    "infoPlist": {}
  },
  "windows": {
    "displayName": "Notes",
    "installDirName": "Notes",
    "console": false,
    "installerInclude": ""
  },
  "linux": {
    "maintainer": "Acme Inc. <dev@acme.example>",
    "comment": "Fast desktop notes",
    "categories": ["Utility", "Office"],
    "command": ["notes"],
    "formats": ["tar.gz", "deb", "rpm"]
  }
}
```

### Resource Collection Rules

When `go tool etch build --bundle` packages resources:
1. Any files inside `<root>/resources/` (excluding `*.go` files, `resources/icon.png` when used as the default app icon, and globs listed in `resourcesExclude`) are bundled automatically.
2. Platform-scoped subdirectories inside `resources/` (`darwin`, `windows`, `linux`, or `<os>-<arch>` such as `darwin-arm64`, `darwin-universal`, `linux-amd64`, `windows-amd64`) are filtered to match the build target and stripped of their platform prefix in the output bundle.
3. Explicit entries in `resources` (files or directories) are copied into the bundle under their basename.

---

## `etch dev`

Runs an Etch application with automatic file watching, Build-Before-Swap reloads, state handover, automatic `*.etch.wgsl` and `locales/*.json` regeneration, live terminal shortcuts, and (with `--live`) the persistent Scene Host and integrated DevTools Workbench.

```text
go tool etch dev [flags] [package] [-- app-args...]
```

If `[package]` is omitted, `go tool etch dev` uses `etch.json`'s `main` field or `.`.

### Flags

| Flag | Type | Default | Description |
| :--- | :--- | :--- | :--- |
| `--watch` | `stringSlice` | working dir | Directory to watch for file changes (repeatable or comma-separated). |
| `--watch-tokens` | `stringSlice` | `nil` | JSON design-token file to hot-patch live without recompiling (repeatable). |
| `--addr` | `string` | auto-managed | Control socket/address (Unix socket on macOS/Linux, loopback TCP on Windows). |
| `--probe` | `string` | `"default"` | Initial probe telemetry mask (`off`, `default`, `all`, or comma-separated categories: `frame`, `phases`, `jank`, `attribution`, `gpu`, `memory`, `input`, `spans`). |
| `--overlay` | `string` | `"off"` | Initial debug overlay (`off`, `damage`, `clips`, `rebuilds`, `layout`, `hits`, `all`). |
| `--interval` | `duration` | `120ms` | File watcher poll interval (events are debounced by `120ms`). |
| `--tags` | `string` | `""` | Additional `go build -tags` passed when compiling the app. |
| `--args` | `string` | `""` | Space-separated arguments forwarded to the child app (combined with `-- app-args...`). |
| `--no-reload-state` | `bool` | `false` | Disable automatic window and session state handover across restarts. |
| `--live` | `bool` | `false` | Enable Always-Live Scene Host mode (Process A persistent OS/GPU host + Process B app + integrated DevTools Workbench). |
| `--live-diff` | `bool` | `false` | Flash added/modified/removed UI regions for 1.8s after each `--live` reload. |
| `--no-tier0` | `bool` | `false` | Disable Tier 0 AST literal hot-patching (`go build -overlay`) under `--live`. |
| `--replay` | `string` | `""` | Path to a recorded trace JSON file to replay automatically on launch and after every reload. |

### Interactive Terminal Shortcuts

When `go tool etch dev` runs in an interactive terminal, single-key shortcuts operate directly on the live session:

| Key | Action |
| :--- | :--- |
| :kbd[r] | Trigger a state-preserving Build-Before-Swap reload. |
| :kbd[R] | Cold reset: clear the session state vault / handover snapshot and rebuild clean. |
| :kbd[o] | Cycle visual overlay (`off → damage → clips → rebuilds → layout → hits → all`). |
| :kbd[f] | Toggle the reload changed-area diff flash overlay (`--live` mode only). |
| :kbd[d] | Toggle Light / Dark appearance override (`env set dark=...`). |
| :kbd[l] | Toggle LTR / RTL layout direction override (`env set rtl=...`). |
| :kbd[L] | Cycle active locale across registered catalog languages, `en-XA`, `ar-XB`, and `reset`. |
| :kbd[m] | Cycle motion clock speed (`1.0x → 0.25x → paused → 1.0x`). |
| :kbd[s] | Pause motion (if running) and single-step `+16.67ms`. |
| :kbd[p] | Print a live 9-phase probe and memory summary. |
| :kbd[c] | Clear terminal and reprint the status header. |
| :kbd[h] / :kbd[?] | Print shortcut help. |
| :kbd[q] / :kbd[Ctrl+C] | Stop child app cleanly and exit dev mode. |

### Examples

```bash [dev-examples.sh]
# Standard Build-Before-Swap dev mode
go tool etch dev

# Always-Live Scene Host with DevTools Workbench and forwarded app arguments
go tool etch dev --live ./cmd/myapp -- --open demo.md

# Live mode with diff highlights, damage overlay, and full telemetry
go tool etch dev --live --live-diff --overlay damage --probe all

# Replay an interaction trace after every save while tuning UI
go tool etch dev --live --replay flows/onboarding.json
```

See [Live Mode & DevTools Workbench](./live-mode-and-devtools.md) for architecture details and DevTools keyboard shortcuts: :kbd[F12], :kbd[Cmd+Opt+I], :kbd[Ctrl+Shift+I].

---

## `etch build`

Builds a release Go binary or OS-native application bundle using settings from `etch.json` and CLI flags. Unless disabled, `go tool etch build` automatically compiles configured `i18n` catalogs and all `*.etch.wgsl` AOT shaders before invoking `go build`.

```text
go tool etch build [flags] [package]
```

### Flags

| Flag | Type | Default | Description |
| :--- | :--- | :--- | :--- |
| `-o`, `--out` | `string` | `""` | Output binary, bundle path, or directory. When `etch.json` defines `"out": "dist"`, defaults to `dist/<goos>-<goarch>/`. |
| `--tags` | `string` | `""` | Build tags forwarded to `go build -tags`. |
| `--ldflags` | `string` | `""` | Additional `-ldflags` forwarded to `go build`. |
| `--strip` | `bool` | `true` | Strip DWARF and symbol tables (`-s -w`). Pass `--strip=false` to retain symbols. |
| `--bundle` | `bool` | `false` | Package target-OS bundle (`.app` on macOS, `.exe` + embedded `.syso` manifest/icon + resources on Windows, `.AppDir` on Linux). When `updates` is configured in `etch.json`, automatically runs full release packaging. |
| `--release` | `bool` | `false` | Build full release deliverables for every target in `--platform`: installers (`.dmg`, NSIS `-setup-.exe`, `.deb`, `.rpm`), `install.sh` / `install.ps1`, signed `.tar.zst` (+ Linux `.tar.gz`), VCDIFF `.delta`s, `update-<target>.json`, `history-<target>.json`, and `SHA256SUMS`. |
| `--name` | `string` | manifest/dir | Application display and bundle name. |
| `--id` | `string` | manifest or `com.ekesti.etch.app` | Reverse-DNS bundle identifier (e.g. `com.acme.notes`). |
| `--version` | `string` | manifest or `0.1.0` | Bundle short version string (leading `v` optional). |
| `--icon` | `string` | manifest | Application icon source (`.png`, `.icns`, `.ico`, `.svg`, or macOS `.icon` bundle). |
| `--console` | `bool` | `false` | Keep the Windows console subsystem instead of linking with `-H=windowsgui`. |
| `--url-scheme` | `string` | manifest | Comma-separated custom URL schemes registered in `Info.plist` / `.desktop`. |
| `--platform` | `string` | host OS/arch | Comma-separated `GOOS/GOARCH` targets (e.g. `darwin/arm64,darwin/amd64`, `darwin/universal`, `linux/amd64,linux/arm64`, `windows/amd64,windows/arm64`). |
| `--config` | `string` | `<workdir>/etch.json` | Path to a custom `etch.json` manifest. |
| `--no-i18n` | `bool` | `false` | Skip automatic `go tool etch i18n gen` before building. |
| `--no-shaders` | `bool` | `false` | Skip automatic `*.etch.wgsl` AOT shader compilation before building. |
| `--sign` | `string` | manifest / env / `"-"` | macOS code signing identity (`macos.signingIdentity`, `$ETCH_APPLE_SIGN_IDENTITY`, or `"-"` ad-hoc). |
| `--skip-sign` | `bool` | `false` | Skip automatic `codesign` on macOS `.app` bundles. |
| `--notarize` | `bool` | `false` | Notarize macOS `.app` and `.dmg` via Apple notary service (also enabled automatically when `macos.notarize` is set in `etch.json`). |
| `--skip-notarize` | `bool` | `false` | Skip notarization even when `macos.notarize` is configured in `etch.json`. |
| `--skip-dmg` | `bool` | `false` | Skip macOS `.dmg` creation in release mode. |
| `--skip-installer` | `bool` | `false` | Skip Windows NSIS installer creation (`<slug>-setup-<ver>-<arch>.exe`) in release mode. |
| `--update-key` | `string` | `$ETCH_UPDATER_PRIVATE_KEY` | Ed25519 update private key string(s) or `.key` file path (overrides `$ETCH_UPDATER_PRIVATE_KEY` and `updates.privateKey`). |

### Platform Bundle Layouts

::::tabs{group="os" label="Target OS"}
:::tab{label="macOS (.app)" value="macos" badge="Metal"}
Creates `<Name>.app` atomically via a staging directory (`darwin/arm64`, `darwin/amd64`, or `darwin/universal` Mach-O fat universal binary). On macOS hosts, ad-hoc signs automatically unless `--skip-sign` is passed.

::file-tree
+++
title = "Notes.app"
+++
- Contents/
  - MacOS/
    - Notes *(arm64, amd64, or universal Mach-O fat binary)*
  - Info.plist
  - PkgInfo
  - Resources/
    - Assets.car *(or .icns)*
    - en.lproj/ *(<lang>.lproj localization directories)*
    - ... *(collected resources)*
::
:::

:::tab{label="Windows (.exe)" value="windows" badge="D3D12"}
Links with `-H=windowsgui` (unless `--console`), generates a temporary Windows `.syso` resource object embedding the multi-size `.ico`, DPI-aware manifest, and version metadata, compiles `<Name>.exe`, and copies collected resources alongside the executable (`windows/amd64` or `windows/arm64`).
:::

:::tab{label="Linux (.AppDir)" value="linux" badge="Wayland"}
Creates `<Name>.AppDir` (`linux/amd64` or `linux/arm64`) with `StartupWMClass`, `Categories`, URL scheme `x-scheme-handler/*`, and file association MIME types.

::file-tree
+++
title = "Notes.AppDir"
+++
- AppRun
- Notes.desktop
- usr/
  - bin/
    - Notes
  - share/
    - icons/hicolor/ *(.svg or .png icons)*
    - notes/ *(collected resources under <slug>)*
::
:::
::::

### Examples

```bash [build-examples.sh]
# Build native bundle from etch.json
go tool etch build --bundle

# Build a macOS Universal (arm64 + amd64) .app bundle
go tool etch build --bundle --platform darwin/universal

# Cross-compile a Windows GUI executable from macOS/Linux (zero CGO)
go tool etch build --bundle --platform windows/amd64 -o dist/windows-amd64 ./cmd/notes

# Build a raw binary skipping AOT shader regeneration
go tool etch build --no-shaders -o bin/notes ./cmd/notes

# Build full signed multi-platform release with VCDIFF deltas and SHA256SUMS
ETCH_UPDATER_PRIVATE_KEY=... go tool etch build --release --platform darwin/arm64,darwin/amd64 --version 1.2.0 --sign "Developer ID Application: Acme Inc. (TEAMID)"
```

---

## `etch keygen`

Generates an Ed25519 signing key pair (`etch-update.key` with mode `0600` and `etch-update.pub` with mode `0644`) for signed updates consumed by [`sys/updater`](../../reference/gfx-sys-native-api.md#package-sysupdater), and prints the Key ID and ready-to-paste `etch.json` `"updates"` snippet.

```text
go tool etch keygen [flags]
```

### Flags

| Flag | Type | Default | Description |
| :--- | :--- | :--- | :--- |
| `-o`, `--out` | `string` | `<UserConfigDir>/etch/update-keys` | Output directory for `etch-update.key` and `etch-update.pub`. |
| `--force` | `bool` | `false` | Overwrite existing key files in the target directory. |

### Examples

```bash [keygen-examples.sh]
# Generate keys in the default user config directory
go tool etch keygen

# Generate keys in a custom directory
go tool etch keygen -o ./keys
```

---

## `etch shaders`

Discovers all `*.etch.wgsl` custom fragment shaders recursively under `[dir]` (default `.`), compiles them ahead of time using pure-Go `gogpu/naga` to **SPIR-V 1.6** (Vulkan), **MSL 3.0** + optional precompiled **MTLLib** (Metal), and **HLSL SM 5.1** (D3D12), and emits OS-build-tagged Go files per package.

```text
go tool etch shaders [flags] [dir]
```

### Flags

| Flag | Type | Default | Description |
| :--- | :--- | :--- | :--- |
| `--no-cache` | `bool` | `false` | Bypass the `.etch/cache/shaders` content-hash incremental cache and force recompilation. |
| `--force-metallib` | `bool` | `false` | Fail if macOS `xcrun -sdk macosx metal` / `metallib` tools are unavailable. |
| `--no-metallib` | `bool` | `false` | Embed MSL source on `darwin` instead of invoking `xcrun metal` to compile a binary `.metallib`. |

### Generated Files per Package

For each Go package containing one or more `*.etch.wgsl` files, `go tool etch shaders` writes (only when content changes):

::file-tree
+++
title = "Generated shader artifacts"
highlight = ["shaders_gen.go"]
+++
- shaders_gen.go *(Exported gpu.ShaderAsset vars, reflected struct <Name>Params packers, common metadata)*
- shaders_darwin_gen.go *(//go:build darwin — Metal MTLLib bytes or MSL source)*
- shaders_linux_gen.go *(//go:build linux — Vulkan SPIR-V bytecode)*
- shaders_windows_gen.go *(//go:build windows — D3D12 HLSL source)*
- shaders_other_gen.go *(Fallback payload for other platforms / software testing)*
::

Directories skipped during discovery: hidden directories (`.git`, `.etch`, etc.), `vendor`, `node_modules`, `dist`, `tmp`, `references`, and `testdata`. Stale generated files in packages where all `*.etch.wgsl` files were removed are cleaned up automatically.

### `go:generate` Integration

While `go tool etch dev` and `go tool etch build` compile `*.etch.wgsl` automatically, you can also integrate `go tool etch shaders` with `go generate` for standard `go test` or IDE workflows:

```go [theme.go]
//go:generate go tool etch shaders .
package theme
```

Example transcript:

```bash
$ go tool etch shaders
shaders 2 shader(s) (1 compiled, 1 cached, 5 file(s) updated)
```

See [Custom Shaders (AOT WGSL)](../graphics-and-shaders/shaders-wgsl-aot.md) for WGSL directives, `EtchFrag` inputs, and typed `struct Params`.

---

## `etch icon`

Compiles or converts application icons (`.icon`, `.png`, `.svg`, `.icns`, `.ico`, `.car`) into target-OS formats.

```text
go tool etch icon [flags]
```

| Flag | Type | Default | Description |
| :--- | :--- | :--- | :--- |
| `--in` | `string` | manifest | Input icon (`.icon` directory, `.png`, `.svg`, `.icns`, `.ico`, or `.car`). |
| `--png` | `string` | `""` | Optional square PNG fallback source for Windows/Linux outputs. |
| `-o`, `--out` | `string` | `"dist/icons"` | Output directory for compiled icon assets. |
| `--format` | `string` | all for host | Comma-separated formats: `car`, `icns`, `ico`, `png`. |
| `--min-macos` | `string` | `"13.0"` | Minimum macOS deployment target passed to Xcode `actool` when compiling `.icon` → `Assets.car`. |

```bash
go tool etch icon --in resources/icon.png --format icns,ico,png --out dist/icons
```

---

## `etch sign`

Signs and strictly verifies a macOS `.app` / `.dmg` (bottom-up nested binaries, hardened runtime, optional entitlements) or Windows `.exe`.

```text
go tool etch sign [flags] <artifact>
```

| Flag | Type | Default | Description |
| :--- | :--- | :--- | :--- |
| `--identity` | `string` | `$ETCH_APPLE_SIGN_IDENTITY` or `"-"` | macOS codesigning identity (`"-"` for ad-hoc local signing). |
| `--entitlements` | `string` | manifest | macOS entitlements `.plist` path. |
| `--verify` | `bool` | `false` | Strictly verify an existing signature without re-signing. |
| `--no-verify` | `bool` | `false` | Skip post-sign verification. |
| `--cert` | `string` | `$ETCH_WINDOWS_CERT` | Windows `.pfx` code-signing certificate path. |
| `--cert-password` | `string` | `$ETCH_WINDOWS_CERT_PASSWORD` | Windows `.pfx` certificate password. |
| `--timestamp-url` | `string` | `$ETCH_WINDOWS_TIMESTAMP_URL` | RFC 3161 timestamp server URL for Windows Authenticode. |
| `--config` | `string` | `<workdir>/etch.json` | Path to `etch.json`. |

```bash
go tool etch sign --identity "Developer ID Application: Acme Inc. (TEAMID)" dist/darwin-arm64/Notes.app
go tool etch sign --verify dist/darwin-arm64/Notes.app
```

---

## `etch notarize`

Submits a macOS `.app`, `.dmg`, `.pkg`, or `.zip` to Apple's notary service via `xcrun notarytool` and staples the ticket automatically (printing Apple's notarization log automatically on failure).

```text
go tool etch notarize [flags] <.app|.dmg|.pkg|.zip>
```

| Flag | Type | Default | Description |
| :--- | :--- | :--- | :--- |
| `--key` | `string` | `$ETCH_APPLE_API_KEY` | App Store Connect API `.p8` key path, raw PEM, or base64. |
| `--key-id` | `string` | `$ETCH_APPLE_API_KEY_ID` | App Store Connect API key ID. |
| `--issuer` | `string` | `$ETCH_APPLE_API_ISSUER` | App Store Connect issuer UUID. |
| `--apple-id` | `string` | `$ETCH_APPLE_ID` | Apple ID email (alternative to API key). |
| `--app-password` | `string` | `$ETCH_APPLE_APP_PASSWORD` | Apple ID app-specific password. |
| `--team-id` | `string` | `$ETCH_APPLE_TEAM_ID` | Apple Developer Team ID. |
| `--keychain-profile` | `string` | `$ETCH_APPLE_KEYCHAIN_PROFILE` | `notarytool` stored keychain profile name. |
| `--keychain` | `string` | `$ETCH_APPLE_KEYCHAIN` | Keychain path for `--keychain-profile`. |
| `--no-staple` | `bool` | `false` | Skip `xcrun stapler staple` after an `Accepted` verdict. |

```bash
go tool etch notarize --keychain-profile acme-notary dist/darwin-universal/Notes.dmg
```

---

## `etch package`

Packages a built bundle or executable into distributable release archives (`.dmg`, `.tar.gz`, `.deb`, `.zip`) and optional `SHA256SUMS` manifests.

```text
go tool etch package [flags] <bundle-or-exe>
```

| Flag | Type | Default | Description |
| :--- | :--- | :--- | :--- |
| `--format` | `string` | platform default | Comma-separated output formats: `dmg`, `tar.gz`, `deb`, `zip`. |
| `-o`, `--out` | `string` | artifact parent dir | Output directory for packaged artifacts. |
| `--arch` | `string` | host `GOARCH` | Architecture label (`arm64`, `amd64`, `universal`, `386`). |
| `--volume-name` | `string` | manifest `macos.dmgTitle` | macOS DMG volume title. |
| `--sign` | `string` | `""` | Signing identity for the output package. |
| `--notarize` | `bool` | `false` | Notarize the `.app` before DMG creation and notarize the resulting `.dmg`. |
| `--checksums` | `bool` | `false` | Write a `SHA256SUMS` checksum manifest alongside artifacts. |
| `--config` | `string` | `<workdir>/etch.json` | Path to `etch.json`. |

```bash [package-examples.sh]
# macOS DMG with SHA256SUMS
go tool etch package --checksums dist/darwin-universal/Notes.app

# Linux portable tarball + Debian package
go tool etch package --format tar.gz,deb --arch amd64 --checksums dist/linux-amd64/Notes.AppDir
```

---

## End-to-End Shipping Checklist (macOS / Windows / Linux)

Follow this checklist to go from a working `go tool etch dev` project to signed, distributable installers:

:::::steps
::::step{title="Create etch.json at the repo root"}
Define `name`, `slug`, `id` (reverse-DNS), `version`, `main`, and `out`.
::::

::::step{title="Place your application icon"}
Put a `1024×1024` square PNG at `resources/icon.png` (or a macOS `.icon` bundle in `macos.icon` / `.svg` for Linux). `go tool etch build --bundle` converts it automatically into macOS `.icns`/`Assets.car`, Windows multi-size `.ico` inside `.syso`, and Linux `hicolor` icons.
::::

::::step{title="Decide how to ship runtime assets"}
- **Small static assets (fonts, SVGs, default PNGs, templates):** Prefer Go `//go:embed` so your app works identically under `go test`, `go run`, and bundled binaries with zero filesystem lookups.
- **Large or user-inspectable bundled files (dictionaries, media, native data files):** Place them in `resources/` (or add paths to `etch.json`'s `resources` array) and resolve them at runtime with `sys/paths.Get(paths.Resources)` (`Contents/Resources` on macOS, executable directory on Windows, `usr/share/<slug>` on Linux, or `./resources` under `go run`/`go test`). Override during testing with `ETCH_RESOURCES`.
::::

::::step{title="Build, sign, and package per target OS"}
:::tabs{group="os" label="Release Commands"}
::tab{label="macOS" value="macos" badge=".app / .dmg"}
Local testing (`go tool etch build --bundle`) auto-applies ad-hoc signing (`codesign --force --sign -`). For public distribution (Gatekeeper requires Developer ID + Notarization):

```bash [release-macos.sh]
go tool etch build --bundle --platform darwin/universal
go tool etch sign --identity "Developer ID Application: Acme Inc. (TEAMID)" dist/darwin-universal/Notes.app
go tool etch notarize dist/darwin-universal/Notes.app
go tool etch package --format dmg --sign "Developer ID Application: Acme Inc. (TEAMID)" --notarize --checksums dist/darwin-universal/Notes.app
```
::

::tab{label="Windows" value="windows" badge=".exe / .zip"}
```bash [release-windows.sh]
go tool etch build --bundle --platform windows/amd64
# On a Windows runner with signtool in PATH:
go tool etch sign --cert cert.pfx --cert-password "$CERT_PW" --timestamp-url http://timestamp.digicert.com dist/windows-amd64/Notes.exe
go tool etch package --format zip --arch amd64 --checksums dist/windows-amd64/Notes.exe
```
::

::tab{label="Linux" value="linux" badge=".AppDir / .deb"}
```bash [release-linux.sh]
go tool etch build --bundle --platform linux/amd64
go tool etch package --format tar.gz,deb --arch amd64 --checksums dist/linux-amd64/Notes.AppDir
```
::
:::
::::
:::::

## CI/CD Runner & Tooling Requirements Matrix

Because Etch builds with `CGO_ENABLED=0` and `tool github.com/ekesti/etch/cmd/etch` is pinned in `go.mod`, CI runners do not need a separate global `go install` step — invoke `go tool etch ...` directly with only the Go toolchain installed. Most release steps are 100% pure Go and cross-compile from any OS runner; only OS-vendor signing, notarization, DMG creation, and optional precompiled `.metallib` shaders require a host OS runner:

| Command / Artifact | Runner OS Required | External Host Tools Needed | Notes |
| :--- | :--- | :--- | :--- |
| `go tool etch build --bundle` (`darwin/arm64`, `darwin/amd64`, `darwin/universal`, `windows/*`, `linux/*`) | :badge[Any OS]{variant="tip"} (pure Go) | Go toolchain only | Pure-Go fat Mach-O universal binaries (no `lipo`), Windows `.syso` resource embedding, and Linux `.AppDir`. Ad-hoc macOS `codesign` runs automatically only on macOS hosts. |
| `go tool etch package --format tar.gz,deb,zip` | :badge[Any OS]{variant="tip"} (pure Go) | None | `.deb` `ar` archives are written in pure Go (`pkgcmd/linux_pkg.go`) — **`dpkg-deb` is not required**. |
| `go tool etch shaders` (default) | :badge[Any OS]{variant="tip"} (pure Go) | None | Pure-Go `gogpu/naga` emits SPIR-V 1.6 (Linux), HLSL SM 5.1 (Windows), and MSL 3.0 source (macOS). |
| `go tool etch shaders --force-metallib` | :badge[macOS]{variant="warning"} | Xcode CLI (`xcrun metal`, `xcrun metallib`) | Precompiles binary `.metallib` for macOS instead of embedding MSL 3.0 source. |
| `go tool etch icon --format car` (`.icon` → `Assets.car`) | :badge[macOS]{variant="warning"} | Xcode `actool` | `.icns`, `.ico`, and `.png` conversions are pure Go on any OS. |
| `go tool etch sign` (`.app` / `.dmg`) | :badge[macOS]{variant="warning"} | `codesign` | Run `security unlock-keychain` and `security set-key-partition-list` on headless macOS CI runners to prevent keychain prompts. |
| `go tool etch sign` (`.exe`) | :badge[Windows]{variant="warning"} | `signtool` on `PATH` | Windows Authenticode signing requires a Windows runner; `.exe` files cannot be cross-signed from macOS or Linux. |
| `go tool etch notarize` | :badge[macOS]{variant="warning"} | `ditto`, `xcrun notarytool`, `xcrun stapler` | `ETCH_APPLE_API_KEY` accepts a **base64-encoded `.p8` key** (or raw PEM / file path) directly for clean CI secret injection. |
| `go tool etch package --format dmg` | :badge[macOS]{variant="warning"} | `hdiutil` | Formats and compresses ULMO `.dmg` disk images; combine with `--sign` and `--notarize` on a macOS runner. |

---

## `etch i18n`

Manages multi-locale ICU message catalogs (`locales/*.json`) and generates zero-allocation static Go tables (`catalog_gen.go`). Defaults are read from `etch.json`'s `i18n` block.

| Subcommand | Description | Key Flags |
| :--- | :--- | :--- |
| `go tool etch i18n gen` | Compile `locales/*.json` into static Go code (`catalog_gen.go`). | `--dir` (`locales`), `--source` (`en`), `--pkg`, `-o`/`--out` (`catalog_gen.go`), `--lookup` (`false`) |
| `go tool etch i18n sync` | Sync target locale files against source, trim plural categories, and track drift in `.i18n-state.json`. | `--dir` (`locales`), `--source` (`en`), `--state` (`.i18n-state.json`) |
| `go tool etch i18n check` | Validate ICU syntax, placeholder parity, plurals, drift, and optionally unused keys. | `--dir` (`locales`), `--source` (`en`), `--state` (`.i18n-state.json`), `--scan`, `--strict` (`false`) |
| `go tool etch i18n extract` | Extract inline `i18n.T("...")` calls from Go source into the source catalog. | `--dir` (`locales`), `--source` (`en`), `--scan` (`.`), `--state` (`.i18n-state.json`) |

```bash [i18n-workflow.sh]
go tool etch i18n extract --scan ./internal
go tool etch i18n sync
go tool etch i18n check --scan ./internal --strict
go tool etch i18n gen
```

See [Internationalization (`i18n`)](../platform-and-system/i18n-and-localization.md) for catalog format and plural rules.

---

## `etch trace`

Converts input/frame traces recorded via `go tool etch ctl trace stop -o trace.json` into Perfetto timeline traces or runnable Go [`ui/uitest`](./testing-with-uitest.md) replay helpers.

| Subcommand | Usage | Flags |
| :--- | :--- | :--- |
| `go tool etch trace export` | `go tool etch trace export <input.json>` | `-o`, `--out` (output Perfetto JSON file; default stdout) |
| `go tool etch trace gen-test` | `go tool etch trace gen-test <input.json>` | `-o`, `--out` (output Go file; default stdout), `--pkg` (`app_test`), `--name` (`replayTrace`) |

```bash [trace-examples.sh]
# Export to Chrome/Perfetto Trace Event Format (input events + frame spans)
go tool etch trace export flow.json -o flow.perfetto.json

# Generate a Go ui/uitest replay function (merges click pairs into tv.ClickAt, etc.)
go tool etch trace gen-test flow.json -o flow_replay_test.go --pkg notes_test --name replayOnboarding
```

---

## `etch ctl`

Connects to a running Etch dev or probe-enabled session over its local control socket (auto-discovered from `.etch-dev.addr`, active session registry, or `ETCH_DEV_CTL` / `ETCH_PROBE_ADDR`).

```text
go tool etch ctl [--addr <addr>] [--json] [--timeout <dur>] <command> [args...]
```

Persistent flags on `go tool etch ctl`:
- `--addr` — Control socket path or loopback TCP address (auto-discovered when omitted).
- `--json` — Emit raw single-line JSON protocol envelopes (`{"ok":true,"data":...}`).
- `--timeout` — Override command dial/execution timeout.

Top-level utility subcommands: `sessions` (list active sessions), `raw <command> [args...]` (send protocol lines verbatim), plus all protocol groups (`session`, `ui`, `input`, `audit`, `perf`, `capture`, `env`).

See the full [Automation, Control Plane & Probing (`etch ctl`)](./ctl-automation-and-probing.md) reference for every command, flag, `chain` pipeline, and `rule` trigger.

---

## `etch version`

Prints the `etch` version and host `GOOS/GOARCH`:

```bash
go tool etch version
```

---

## `etch completion`

Generates dynamic shell completion scripts powered by `etch __complete`, which completes subcommands, flags, platforms, signing identities, project locales from `etch.json`, and even **live runtime tokens/windows/locales** queried from an active `go tool etch dev` session (within a 50ms budget).

```text
go tool etch completion [bash|zsh|fish|powershell] [--no-descriptions]
```

Because shell completions bind to the `etch` command name, define a tiny shell wrapper function forwarding `etch` to `go tool etch` alongside the generated completion script (if you installed `etch` globally with `go install`, you can omit the wrapper function):

:::tabs{group="shell" label="Shell"}
::tab{label="Zsh" value="zsh"}
```bash
# Forward `etch` to project-scoped `go tool etch` (add to ~/.zshrc)
etch() { go tool etch "$@"; }

# Current shell
source <(go tool etch completion zsh)

# Persistent
go tool etch completion zsh > "${fpath[1]}/_etch"
```
::
::tab{label="Bash" value="bash"}
```bash
# Forward `etch` to project-scoped `go tool etch` (add to ~/.bashrc)
etch() { go tool etch "$@"; }

source <(go tool etch completion bash)
```
::
::tab{label="Fish" value="fish"}
```fish
# Forward `etch` to project-scoped `go tool etch` (add to ~/.config/fish/config.fish)
function etch; go tool etch $argv; end

go tool etch completion fish | source
```
::
::tab{label="PowerShell" value="powershell"}
```text
# Forward `etch` to project-scoped `go tool etch` (add to $PROFILE)
function etch { go tool etch @args }

go tool etch completion powershell | Out-String | Invoke-Expression
```
::
:::

---

## Environment Variables (`ETCH_*`)

All environment variables read directly by the Etch CLI, runtime, GPU backends, and test harness:

### Development, Probing & Control Plane

| Variable | Values / Format | Description |
| :--- | :--- | :--- |
| `ETCH_DEV` | `1` | Marks the process as running in dev mode (set automatically by `go tool etch dev`). Enables state handover and dev tooling hooks; when unset, dev hooks have zero overhead. |
| `ETCH_DEV_CTL` | socket path or `127.0.0.1:PORT` | Primary control-plane address for `go tool etch ctl` and the in-app control server (takes precedence over `ETCH_PROBE_ADDR`). |
| `ETCH_PROBE_ADDR` | socket path or `127.0.0.1:PORT` | Opt-in probe control server address for non-`go tool etch dev` runs (loopback TCP or Unix socket only). When unset, `ctl.ListenEnv` allocates 0 goroutines and 0 bytes. |
| `ETCH_PROBE` | `off`, `default`, `all`, or CSV | Initial probe telemetry category mask (`frame`, `phases`, `jank`, `attribution`, `gpu`, `memory`, `input`, `spans`). |
| `ETCH_PROBE_OVERLAY` | `off`, `damage`, `clips`, `rebuilds`, `layout`, `hits`, `all` | Initial visual debug overlay mode. |
| `ETCH_DEV_HOST` | socket path or `tcp://127.0.0.1:PORT` | Process A Always-Live Scene Host IPC address (set automatically by `go tool etch dev --live`). |
| `ETCH_DEV_STATE` | file path | One-shot JSON state-handover snapshot read and deleted on startup during standard `go tool etch dev` reloads. |
| `ETCH_DEV_SESSIONS_FILE` | file path | Override path to the active dev-session discovery registry file. |
| `ETCH_DEV_SUPERVISED` | non-empty | Suppresses standalone session auto-registration when supervised by `go tool etch dev`. |

### GPU, Frame Pacing & Rendering Diagnostics

| Variable | Platform | Values | Description |
| :--- | :--- | :--- | :--- |
| `ETCH_UNCAPPED` | All | `1` or `0` | When `1`, disables display VSync pacing for throughput benchmarking (frames present immediately). |
| `ETCH_D3D12_DEBUG` | Windows | `1` | Enables the Direct3D 12 debug validation layer (`ID3D12Debug`) on device creation. |
| `ETCH_D3D12_ROV` | Windows | `1` | Opts into D3D12 Rasterizer Ordered Views (`ROV`) path where supported. |
| `ETCH_D3D12_SCISSORED_PER_GROUP` | Windows | `1` | Enables per-group scissor binning diagnostic mode on D3D12. |
| `ETCH_NO_GPU_PREWARM` | Windows / Linux | `1` | Disables background startup GPU device & pipeline pre-warming on Windows (D3D12) and Linux (Vulkan). |
| `ETCH_VK_VALIDATION` | Linux / Vulkan | `1` | Enables Vulkan Khronos validation layers (also enabled if `VK_INSTANCE_LAYERS` contains `VK_LAYER_KHRONOS_validation`). |
| `ETCH_SHADER_SOURCE` | macOS | `1` | Forces Metal to compile built-in shaders from embedded MSL source instead of the precompiled binary `.metallib`. |
| `ETCH_METAL_STAGED_BLIT` | macOS | `1` | Forces staged blit uploads instead of unified-memory direct uploads on Apple Silicon / UMA Metal devices. |

### Localization, Paths & Testing

| Variable | Values | Description |
| :--- | :--- | :--- |
| `ETCH_LOCALE` | BCP 47 tag (e.g. `zh-Hans`, `en-XA`, `ar-XB`) | Overrides the application's detected OS locale at launch. |
| `ETCH_DIRECTION` | `ltr` or `rtl` | Overrides layout text direction at launch. |
| `ETCH_RESOURCES` | directory path | Overrides the bundled resources directory resolved by [`sys/paths`](../platform-and-system/shell-and-desktop.md). |
| `ETCH_UPDATE_GOLDENS` | `1` | Instructs `uitest.TestView.AssertGolden` to write/update reference PNG files instead of failing on diffs. |
| `ETCH_GOLDEN_DIFF_DIR` | directory path | Directory where `AssertGolden` writes `<name>.actual.png`, `<name>.expected.png`, and `<name>.diff.png` on mismatch. |

### Signing & Notarization (`etch sign` / `etch notarize`)

| Variable | Used By | Description |
| :--- | :--- | :--- |
| `ETCH_APPLE_SIGN_IDENTITY` | `go tool etch sign` | Default macOS `codesign` identity (falls back to `"-"` ad-hoc). |
| `ETCH_APPLE_API_KEY` | `go tool etch notarize` | App Store Connect `.p8` key path, PEM contents, or base64. |
| `ETCH_APPLE_API_KEY_ID` | `go tool etch notarize` | App Store Connect API Key ID. |
| `ETCH_APPLE_API_ISSUER` | `go tool etch notarize` | App Store Connect Issuer UUID. |
| `ETCH_APPLE_ID` | `go tool etch notarize` | Apple ID email for `notarytool` authentication. |
| `ETCH_APPLE_APP_PASSWORD` | `go tool etch notarize` | Apple ID app-specific password. |
| `ETCH_APPLE_TEAM_ID` | `go tool etch notarize` | Apple Developer Team ID. |
| `ETCH_APPLE_KEYCHAIN_PROFILE` | `go tool etch notarize` | Stored `notarytool` keychain profile name. |
| `ETCH_APPLE_KEYCHAIN` | `go tool etch notarize` | Custom keychain file path for `--keychain-profile`. |
| `ETCH_WINDOWS_CERT` | `go tool etch sign` | Default Windows `.pfx` code-signing certificate path. |
| `ETCH_WINDOWS_CERT_PASSWORD` | `go tool etch sign` | Password for `ETCH_WINDOWS_CERT`. |
| `ETCH_WINDOWS_TIMESTAMP_URL` | `go tool etch sign` | RFC 3161 timestamp server URL. |
| `ETCH_UPDATER_PRIVATE_KEY` | `go tool etch build` | Base64 Ed25519 private key(s) (or key file path) for signing update manifests, `.tar.zst`/`.tar.gz` archives, and VCDIFF `.delta` patches. |
| `ETCH_UPDATER_ALLOW_HTTP` | `go tool etch build` | When `1`, allows non-loopback `http://` update URLs during manifest validation (loopback `http://127.0.0.1` / `http://localhost` is always permitted for local tests). |

---

## See Also

- [Installation & Setup](../getting-started/installation.md)
- [Live Mode & DevTools Workbench](./live-mode-and-devtools.md)
- [Automation, Control Plane & Probing (`etch ctl`)](./ctl-automation-and-probing.md)
- [Testing with `ui/uitest`](./testing-with-uitest.md)
- [Custom Shaders (AOT WGSL)](../graphics-and-shaders/shaders-wgsl-aot.md)
- [Internationalization (`i18n`)](../platform-and-system/i18n-and-localization.md)
- [Notes App Tutorial](../getting-started/tutorial-notes-app.md) — Building and packaging a release bundle from `etch.json`.
- [Package Map: Developer CLI (`cmd/etch`)](../../reference/packages.md#developer-cli-cmd)
