[Etch Docs](../README.md) › [Tooling, DevTools & Testing](./README.md)

# CLI Reference (`etch`)

The `etch` command-line tool (`github.com/ekesti/etch/cmd/etch`) is the unified pure-Go toolchain for developing, inspecting, compiling shaders and localization catalogs, building OS bundles, code-signing, notarizing, and packaging Etch desktop applications.

## Installing the CLI

Install directly with Go (zero CGO required):

```bash
go install github.com/ekesti/etch/cmd/etch@latest
etch version
```

Example output (matches `internal/version/version.go`):

```text
etch v0.10.0 (darwin/arm64)
```

## Global Flags & Exit Codes

```text
etch [global-flags] <command> [command-flags] [args...]
```

| Global Flag | Default | Description |
| --- | --- | --- |
| `--no-color` | `false` | Disable ANSI color output (also honored when `NO_COLOR` is set or `TERM=dumb`). |
| `--version`, `-v` | — | Print `etch v<version>` and exit. |
| `--help`, `-h` | — | Print styled help for any command or subcommand. |

**Exit codes:**
- `0` — Success.
- `1` — Runtime, build, signing, or control-plane error.
- `2` — CLI usage or flag parsing error.

## Command Groups

| Group | Commands |
| --- | --- |
| **Development** | [`etch dev`](#etch-dev), [`etch ctl`](#etch-ctl), [`etch trace`](#etch-trace) |
| **Build & Release** | [`etch build`](#etch-build), [`etch shaders`](#etch-shaders), [`etch icon`](#etch-icon), [`etch sign`](#etch-sign), [`etch notarize`](#etch-notarize), [`etch package`](#etch-package) |
| **Tooling** | [`etch i18n`](#etch-i18n), [`etch version`](#etch-version), [`etch completion`](#etch-completion) |

---

## Project Manifest (`etch.json`)

Commands such as `etch dev`, `etch build`, `etch icon`, `etch sign`, `etch package`, `etch i18n`, and dynamic shell completion read project defaults from `etch.json` in the working directory (or via `--config <path>`). Unknown fields are rejected during validation.

```json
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
  "macos": {
    "minVersion": "13.0",
    "icon": "resources/AppIcon.icon",
    "entitlements": "build/entitlements.plist",
    "helperEntitlements": {},
    "dmgTitle": "Notes",
    "category": "public.app-category.productivity",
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
    "formats": ["tar.gz", "deb"]
  }
}
```

### Resource Collection Rules

When `etch build --bundle` packages resources:
1. Any files inside `<root>/resources/` (excluding `*.go` files, `resources/icon.png` when used as the default app icon, and globs listed in `resourcesExclude`) are bundled automatically.
2. Platform-scoped subdirectories inside `resources/` (`darwin`, `windows`, `linux`, or `<os>-<arch>` such as `darwin-arm64`, `darwin-universal`, `linux-amd64`, `windows-amd64`) are filtered to match the build target and stripped of their platform prefix in the output bundle.
3. Explicit entries in `resources` (files or directories) are copied into the bundle under their basename.

---

## `etch dev`

Runs an Etch application with automatic file watching, Build-Before-Swap reloads, state handover, automatic `*.etch.wgsl` and `locales/*.json` regeneration, live terminal shortcuts, and (with `--live`) the persistent Scene Host and integrated DevTools Workbench.

```text
etch dev [flags] [package] [-- app-args...]
```

If `[package]` is omitted, `etch dev` uses `etch.json`'s `main` field or `.`.

### Flags

| Flag | Type | Default | Description |
| --- | --- | --- | --- |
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

When `etch dev` runs in an interactive terminal, single-key shortcuts operate directly on the live session:

| Key | Action |
| --- | --- |
| `r` | Trigger a state-preserving Build-Before-Swap reload. |
| `R` | Cold reset: clear the session state vault / handover snapshot and rebuild clean. |
| `o` | Cycle visual overlay (`off → damage → clips → rebuilds → layout → hits → all`). |
| `f` | Toggle the reload changed-area diff flash overlay (`--live` mode only). |
| `d` | Toggle Light / Dark appearance override (`env set dark=...`). |
| `l` | Toggle LTR / RTL layout direction override (`env set rtl=...`). |
| `L` | Cycle active locale across registered catalog languages, `en-XA`, `ar-XB`, and `reset`. |
| `m` | Cycle motion clock speed (`1.0x → 0.25x → paused → 1.0x`). |
| `s` | Pause motion (if running) and single-step `+16.67ms`. |
| `p` | Print a live 9-phase probe and memory summary. |
| `c` | Clear terminal and reprint the status header. |
| `h` / `?` | Print shortcut help. |
| `q` / `Ctrl+C` | Stop child app cleanly and exit dev mode. |

### Examples

```bash
# Standard Build-Before-Swap dev mode
etch dev

# Always-Live Scene Host with DevTools Workbench and forwarded app arguments
etch dev --live ./cmd/myapp -- --open demo.md

# Live mode with diff highlights, damage overlay, and full telemetry
etch dev --live --live-diff --overlay damage --probe all

# Replay an interaction trace after every save while tuning UI
etch dev --live --replay flows/onboarding.json
```

See [Live Mode & DevTools Workbench](live-mode-and-devtools.md) for architecture details and DevTools keyboard shortcuts (`F12`, `Cmd+Opt+I`, `Ctrl+Shift+I`).

---

## `etch build`

Builds a release Go binary or OS-native application bundle using settings from `etch.json` and CLI flags. Unless disabled, `etch build` automatically compiles configured `i18n` catalogs and all `*.etch.wgsl` AOT shaders before invoking `go build`.

```text
etch build [flags] [package]
```

### Flags

| Flag | Type | Default | Description |
| --- | --- | --- | --- |
| `-o`, `--out` | `string` | `""` | Output binary, bundle path, or directory. When `etch.json` defines `"out": "dist"`, defaults to `dist/<goos>-<goarch>/`. |
| `--tags` | `string` | `""` | Build tags forwarded to `go build -tags`. |
| `--ldflags` | `string` | `""` | Additional `-ldflags` forwarded to `go build`. |
| `--strip` | `bool` | `true` | Strip DWARF and symbol tables (`-s -w`). Pass `--strip=false` to retain symbols. |
| `--bundle` | `bool` | `false` | Package target-OS bundle (`.app` on macOS, `.exe` + embedded `.syso` manifest/icon + resources on Windows, `.AppDir` on Linux). |
| `--name` | `string` | manifest/dir | Application display and bundle name. |
| `--id` | `string` | manifest or `com.ekesti.etch.app` | Reverse-DNS bundle identifier (e.g. `com.acme.notes`). |
| `--version` | `string` | manifest or `0.1.0` | Bundle short version string (`CFBundleShortVersionString` / Windows version resource). |
| `--icon` | `string` | manifest | Application icon source (`.png`, `.icns`, `.ico`, `.svg`, or macOS `.icon` bundle). |
| `--console` | `bool` | `false` | Keep the Windows console subsystem instead of linking with `-H=windowsgui`. |
| `--url-scheme` | `string` | manifest | Comma-separated custom URL schemes registered in `Info.plist` / `.desktop`. |
| `--platform` | `string` | host OS/arch | Target `GOOS/GOARCH` (e.g. `darwin/arm64`, `darwin/amd64`, `darwin/universal`, `linux/amd64`, `linux/arm64`, `windows/amd64`, `windows/arm64`). |
| `--config` | `string` | `<workdir>/etch.json` | Path to a custom `etch.json` manifest. |
| `--no-i18n` | `bool` | `false` | Skip automatic `etch i18n gen` before building. |
| `--no-shaders` | `bool` | `false` | Skip automatic `*.etch.wgsl` AOT shader compilation before building. |
| `--skip-sign` | `bool` | `false` | Skip automatic ad-hoc `codesign --force --sign -` on macOS `.app` bundles. |

### Platform Bundle Layouts

- **macOS (`--bundle`, `darwin/arm64`, `darwin/amd64`, or `darwin/universal`):**
  Creates `<Name>.app` atomically via a staging directory with `Contents/MacOS/<Name>` (Mach-O fat universal binary when `darwin/universal`), `Contents/Info.plist`, `Contents/PkgInfo`, `Contents/Resources/` (compiled `Assets.car` / `.icns`, collected resources, and `<lang>.lproj` localization directories). On macOS hosts, ad-hoc signs automatically unless `--skip-sign` is passed.
- **Windows (`--bundle`, `windows/amd64` or `windows/arm64`):**
  Links with `-H=windowsgui` (unless `--console`), generates a temporary Windows `.syso` resource object embedding the multi-size `.ico`, DPI-aware manifest, and version metadata, compiles `<Name>.exe`, and copies collected resources alongside the executable.
- **Linux (`--bundle`, `linux/amd64` or `linux/arm64`):**
  Creates `<Name>.AppDir` containing `AppRun`, `usr/bin/<Name>`, `<Name>.desktop` (with `StartupWMClass`, `Categories`, URL scheme `x-scheme-handler/*`, and file association MIME types), `usr/share/icons/hicolor/...` (`.svg` or `.png`), and `usr/share/<slug>/` resources.

### Examples

```bash
# Build native bundle from etch.json
etch build --bundle

# Build a macOS Universal (arm64 + amd64) .app bundle
etch build --bundle --platform darwin/universal

# Cross-compile a Windows GUI executable from macOS/Linux (zero CGO)
etch build --bundle --platform windows/amd64 -o dist/windows-amd64 ./cmd/notes

# Build a raw binary skipping AOT shader regeneration
etch build --no-shaders -o bin/notes ./cmd/notes
```

---

## `etch shaders`

Discovers all `*.etch.wgsl` custom fragment shaders recursively under `[dir]` (default `.`), compiles them ahead of time using pure-Go `gogpu/naga` to **SPIR-V 1.6** (Vulkan), **MSL 3.0** + optional precompiled **MTLLib** (Metal), and **HLSL SM 5.1** (D3D12), and emits OS-build-tagged Go files per package.

```text
etch shaders [flags] [dir]
```

### Flags

| Flag | Type | Default | Description |
| --- | --- | --- | --- |
| `--no-cache` | `bool` | `false` | Bypass the `.etch/cache/shaders` content-hash incremental cache and force recompilation. |
| `--force-metallib` | `bool` | `false` | Fail if macOS `xcrun -sdk macosx metal` / `metallib` tools are unavailable. |
| `--no-metallib` | `bool` | `false` | Embed MSL source on `darwin` instead of invoking `xcrun metal` to compile a binary `.metallib`. |

### Generated Files per Package

For each Go package containing one or more `*.etch.wgsl` files, `etch shaders` writes (only when content changes):

- `shaders_gen.go` — Exported `gpu.ShaderAsset` variables, reflected `struct <Name>Params` uniform packers, and common metadata.
- `shaders_darwin_gen.go` — `//go:build darwin` Metal payload (`MTLLib` bytes or `MSL` source).
- `shaders_linux_gen.go` — `//go:build linux` Vulkan `SPIRV` bytecode.
- `shaders_windows_gen.go` — `//go:build windows` D3D12 `HLSL` source.
- `shaders_other_gen.go` — Fallback payload for other platforms / software testing.

Directories skipped during discovery: hidden directories (`.git`, `.etch`, etc.), `vendor`, `node_modules`, `dist`, `tmp`, `references`, and `testdata`. Stale generated files in packages where all `*.etch.wgsl` files were removed are cleaned up automatically.

### `go:generate` Integration

While `etch dev` and `etch build` compile `*.etch.wgsl` automatically, you can also integrate `etch shaders` with `go generate` for standard `go test` or IDE workflows:

```go
//go:generate etch shaders .
package theme
```

Example transcript:

```bash
$ etch shaders
shaders 2 shader(s) (1 compiled, 1 cached, 5 file(s) updated)
```

See [Custom Shaders (AOT WGSL)](../graphics-and-shaders/shaders-wgsl-aot.md) for WGSL directives, `EtchFrag` inputs, and typed `struct Params`.

---

## `etch icon`

Compiles or converts application icons (`.icon`, `.png`, `.svg`, `.icns`, `.ico`, `.car`) into target-OS formats.

```text
etch icon [flags]
```

| Flag | Type | Default | Description |
| --- | --- | --- | --- |
| `--in` | `string` | manifest | Input icon (`.icon` directory, `.png`, `.svg`, `.icns`, `.ico`, or `.car`). |
| `--png` | `string` | `""` | Optional square PNG fallback source for Windows/Linux outputs. |
| `-o`, `--out` | `string` | `"dist/icons"` | Output directory for compiled icon assets. |
| `--format` | `string` | all for host | Comma-separated formats: `car`, `icns`, `ico`, `png`. |
| `--min-macos` | `string` | `"13.0"` | Minimum macOS deployment target passed to Xcode `actool` when compiling `.icon` → `Assets.car`. |

```bash
etch icon --in resources/icon.png --format icns,ico,png --out dist/icons
```

---

## `etch sign`

Signs and strictly verifies a macOS `.app` / `.dmg` (bottom-up nested binaries, hardened runtime, optional entitlements) or Windows `.exe`.

```text
etch sign [flags] <artifact>
```

| Flag | Type | Default | Description |
| --- | --- | --- | --- |
| `--identity` | `string` | `$ETCH_APPLE_SIGN_IDENTITY` or `"-"` | macOS codesigning identity (`"-"` for ad-hoc local signing). |
| `--entitlements` | `string` | manifest | macOS entitlements `.plist` path. |
| `--verify` | `bool` | `false` | Strictly verify an existing signature without re-signing. |
| `--no-verify` | `bool` | `false` | Skip post-sign verification. |
| `--cert` | `string` | `$ETCH_WINDOWS_CERT` | Windows `.pfx` code-signing certificate path. |
| `--cert-password` | `string` | `$ETCH_WINDOWS_CERT_PASSWORD` | Windows `.pfx` certificate password. |
| `--timestamp-url` | `string` | `$ETCH_WINDOWS_TIMESTAMP_URL` | RFC 3161 timestamp server URL for Windows Authenticode. |
| `--config` | `string` | `<workdir>/etch.json` | Path to `etch.json`. |

```bash
etch sign --identity "Developer ID Application: Acme Inc. (TEAMID)" dist/darwin-arm64/Notes.app
etch sign --verify dist/darwin-arm64/Notes.app
```

---

## `etch notarize`

Submits a macOS `.app`, `.dmg`, `.pkg`, or `.zip` to Apple's notary service via `xcrun notarytool` and staples the ticket automatically (printing Apple's notarization log automatically on failure).

```text
etch notarize [flags] <.app|.dmg|.pkg|.zip>
```

| Flag | Type | Default | Description |
| --- | --- | --- | --- |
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
etch notarize --keychain-profile acme-notary dist/darwin-universal/Notes.dmg
```

---

## `etch package`

Packages a built bundle or executable into distributable release archives (`.dmg`, `.tar.gz`, `.deb`, `.zip`) and optional `SHA256SUMS` manifests.

```text
etch package [flags] <bundle-or-exe>
```

| Flag | Type | Default | Description |
| --- | --- | --- | --- |
| `--format` | `string` | platform default | Comma-separated output formats: `dmg`, `tar.gz`, `deb`, `zip`. |
| `-o`, `--out` | `string` | artifact parent dir | Output directory for packaged artifacts. |
| `--arch` | `string` | host `GOARCH` | Architecture label (`arm64`, `amd64`, `universal`, `386`). |
| `--volume-name` | `string` | manifest `macos.dmgTitle` | macOS DMG volume title. |
| `--sign` | `string` | `""` | Signing identity for the output package. |
| `--notarize` | `bool` | `false` | Notarize the `.app` before DMG creation and notarize the resulting `.dmg`. |
| `--checksums` | `bool` | `false` | Write a `SHA256SUMS` checksum manifest alongside artifacts. |
| `--config` | `string` | `<workdir>/etch.json` | Path to `etch.json`. |

```bash
# macOS DMG with SHA256SUMS
etch package --checksums dist/darwin-universal/Notes.app

# Linux portable tarball + Debian package
etch package --format tar.gz,deb --arch amd64 --checksums dist/linux-amd64/Notes.AppDir
```

---

## End-to-End Shipping Checklist (macOS / Windows / Linux)

Follow this checklist to go from a working `etch dev` project to signed, distributable installers:

1. **Create `etch.json` at the repo root** with `name`, `slug`, `id` (reverse-DNS), `version`, `main`, and `out`.
2. **Place your app icon:** Put a `1024×1024` square PNG at `resources/icon.png` (or a macOS `.icon` bundle in `macos.icon` / `.svg` for Linux). `etch build --bundle` converts it automatically into macOS `.icns`/`Assets.car`, Windows multi-size `.ico` inside `.syso`, and Linux `hicolor` icons.
3. **Decide how to ship runtime assets:**
   - **Small static assets (fonts, SVGs, default PNGs, templates):** Prefer Go `//go:embed` so your app works identically under `go test`, `go run`, and bundled binaries with zero filesystem lookups.
   - **Large or user-inspectable bundled files (dictionaries, media, native data files):** Place them in `resources/` (or add paths to `etch.json`'s `resources` array) and resolve them at runtime with `sys/paths.Get(paths.Resources)` (`Contents/Resources` on macOS, executable directory on Windows, `usr/share/<slug>` on Linux, or `./resources` under `go run`/`go test`). Override during testing with `ETCH_RESOURCES`.
4. **Build, sign, and package per target OS:**
   - **macOS (local test vs. public release):**
     - Local testing: `etch build --bundle` auto-applies ad-hoc signing (`codesign --force --sign -`).
     - Public distribution (Gatekeeper requires Developer ID + Notarization):
       ```bash
       etch build --bundle --platform darwin/universal
       etch sign --identity "Developer ID Application: Acme Inc. (TEAMID)" dist/darwin-universal/Notes.app
       etch notarize dist/darwin-universal/Notes.app
       etch package --format dmg --sign "Developer ID Application: Acme Inc. (TEAMID)" --notarize --checksums dist/darwin-universal/Notes.app
       ```
   - **Windows (`.exe` + `.zip`):**
     ```bash
     etch build --bundle --platform windows/amd64
     # On a Windows runner with signtool in PATH:
     etch sign --cert cert.pfx --cert-password "$CERT_PW" --timestamp-url http://timestamp.digicert.com dist/windows-amd64/Notes.exe
     etch package --format zip --arch amd64 --checksums dist/windows-amd64/Notes.exe
     ```
   - **Linux (`.AppDir` + `.tar.gz` / `.deb`):**
     ```bash
     etch build --bundle --platform linux/amd64
     etch package --format tar.gz,deb --arch amd64 --checksums dist/linux-amd64/Notes.AppDir
     ```

## CI/CD Runner & Tooling Requirements Matrix

Because Etch builds with `CGO_ENABLED=0`, most release steps are 100% pure Go and cross-compile from any OS runner. Only OS-vendor signing, notarization, DMG creation, and optional precompiled `.metallib` shaders require a host OS runner:

| Command / Artifact | Runner OS Required | External Host Tools Needed | Notes |
| --- | --- | --- | --- |
| `etch build --bundle` (`darwin/arm64`, `darwin/amd64`, `darwin/universal`, `windows/*`, `linux/*`) | **Any OS** (pure Go) | Go toolchain only | Pure-Go fat Mach-O universal binaries (no `lipo`), Windows `.syso` resource embedding, and Linux `.AppDir`. Ad-hoc macOS `codesign` runs automatically only on macOS hosts. |
| `etch package --format tar.gz,deb,zip` | **Any OS** (pure Go) | None | `.deb` `ar` archives are written in pure Go (`pkgcmd/linux_pkg.go`) — **`dpkg-deb` is not required**. |
| `etch shaders` (default) | **Any OS** (pure Go) | None | Pure-Go `gogpu/naga` emits SPIR-V 1.6 (Linux), HLSL SM 5.1 (Windows), and MSL 3.0 source (macOS). |
| `etch shaders --force-metallib` | **macOS** | Xcode CLI (`xcrun metal`, `xcrun metallib`) | Precompiles binary `.metallib` for macOS instead of embedding MSL 3.0 source. |
| `etch icon --format car` (`.icon` → `Assets.car`) | **macOS** | Xcode `actool` | `.icns`, `.ico`, and `.png` conversions are pure Go on any OS. |
| `etch sign` (`.app` / `.dmg`) | **macOS** | `codesign` | Run `security unlock-keychain` and `security set-key-partition-list` on headless macOS CI runners to prevent keychain prompts. |
| `etch sign` (`.exe`) | **Windows** | `signtool` on `PATH` | Windows Authenticode signing requires a Windows runner; `.exe` files cannot be cross-signed from macOS or Linux. |
| `etch notarize` | **macOS** | `ditto`, `xcrun notarytool`, `xcrun stapler` | `ETCH_APPLE_API_KEY` accepts a **base64-encoded `.p8` key** (or raw PEM / file path) directly for clean CI secret injection. |
| `etch package --format dmg` | **macOS** | `hdiutil` | Formats and compresses ULMO `.dmg` disk images; combine with `--sign` and `--notarize` on a macOS runner. |

---

## `etch i18n`

Manages multi-locale ICU message catalogs (`locales/*.json`) and generates zero-allocation static Go tables (`catalog_gen.go`). Defaults are read from `etch.json`'s `i18n` block.

| Subcommand | Description | Key Flags |
| --- | --- | --- |
| `etch i18n gen` | Compile `locales/*.json` into static Go code (`catalog_gen.go`). | `--dir` (`locales`), `--source` (`en`), `--pkg`, `-o`/`--out` (`catalog_gen.go`), `--lookup` (`false`) |
| `etch i18n sync` | Sync target locale files against source, trim plural categories, and track drift in `.i18n-state.json`. | `--dir` (`locales`), `--source` (`en`), `--state` (`.i18n-state.json`) |
| `etch i18n check` | Validate ICU syntax, placeholder parity, plurals, drift, and optionally unused keys. | `--dir` (`locales`), `--source` (`en`), `--state` (`.i18n-state.json`), `--scan`, `--strict` (`false`) |
| `etch i18n extract` | Extract inline `i18n.T("...")` calls from Go source into the source catalog. | `--dir` (`locales`), `--source` (`en`), `--scan` (`.`), `--state` (`.i18n-state.json`) |

```bash
etch i18n extract --scan ./internal
etch i18n sync
etch i18n check --scan ./internal --strict
etch i18n gen
```

See [Internationalization (`i18n`)](../platform-and-system/i18n-and-localization.md) for catalog format and plural rules.

---

## `etch trace`

Converts input/frame traces recorded via `etch ctl trace stop -o trace.json` into Perfetto timeline traces or runnable Go [`ui/uitest`](testing-with-uitest.md) replay helpers.

| Subcommand | Usage | Flags |
| --- | --- | --- |
| `etch trace export` | `etch trace export <input.json>` | `-o`, `--out` (output Perfetto JSON file; default stdout) |
| `etch trace gen-test` | `etch trace gen-test <input.json>` | `-o`, `--out` (output Go file; default stdout), `--pkg` (`app_test`), `--name` (`replayTrace`) |

```bash
# Export to Chrome/Perfetto Trace Event Format (input events + frame spans)
etch trace export flow.json -o flow.perfetto.json

# Generate a Go ui/uitest replay function (merges click pairs into tv.ClickAt, etc.)
etch trace gen-test flow.json -o flow_replay_test.go --pkg notes_test --name replayOnboarding
```

---

## `etch ctl`

Connects to a running Etch dev or probe-enabled session over its local control socket (auto-discovered from `.etch-dev.addr`, active session registry, or `ETCH_DEV_CTL` / `ETCH_PROBE_ADDR`).

```text
etch ctl [--addr <addr>] [--json] [--timeout <dur>] <command> [args...]
```

Persistent flags on `etch ctl`:
- `--addr` — Control socket path or loopback TCP address (auto-discovered when omitted).
- `--json` — Emit raw single-line JSON protocol envelopes (`{"ok":true,"data":...}`).
- `--timeout` — Override command dial/execution timeout.

Top-level utility subcommands: `sessions` (list active sessions), `raw <command> [args...]` (send protocol lines verbatim), plus all protocol groups (`session`, `ui`, `input`, `audit`, `perf`, `capture`, `env`).

See the full [Automation, Control Plane & Probing (`etch ctl`)](ctl-automation-and-probing.md) reference for every command, flag, `chain` pipeline, and `rule` trigger.

---

## `etch version`

Prints the `etch` version and host `GOOS/GOARCH`:

```bash
etch version
```

---

## `etch completion`

Generates dynamic shell completion scripts powered by `etch __complete`, which completes subcommands, flags, platforms, signing identities, project locales from `etch.json`, and even **live runtime tokens/windows/locales** queried from an active `etch dev` session (within a 50ms budget).

```text
etch completion [bash|zsh|fish|powershell] [--no-descriptions]
```

```bash
# Zsh (current shell)
source <(etch completion zsh)

# Zsh (persistent)
etch completion zsh > "${fpath[1]}/_etch"

# Bash
source <(etch completion bash)

# Fish
etch completion fish | source

# PowerShell
etch completion powershell | Out-String | Invoke-Expression
```

---

## Environment Variables (`ETCH_*`)

All environment variables read directly by the Etch CLI, runtime, GPU backends, and test harness:

### Development, Probing & Control Plane

| Variable | Values / Format | Description |
| --- | --- | --- |
| `ETCH_DEV` | `1` | Marks the process as running in dev mode (set automatically by `etch dev`). Enables state handover and dev tooling hooks; when unset, dev hooks have zero overhead. |
| `ETCH_DEV_CTL` | socket path or `127.0.0.1:PORT` | Primary control-plane address for `etch ctl` and the in-app control server (takes precedence over `ETCH_PROBE_ADDR`). |
| `ETCH_PROBE_ADDR` | socket path or `127.0.0.1:PORT` | Opt-in probe control server address for non-`etch dev` runs (loopback TCP or Unix socket only). When unset, `ctl.ListenEnv` allocates 0 goroutines and 0 bytes. |
| `ETCH_PROBE` | `off`, `default`, `all`, or CSV | Initial probe telemetry category mask (`frame`, `phases`, `jank`, `attribution`, `gpu`, `memory`, `input`, `spans`). |
| `ETCH_PROBE_OVERLAY` | `off`, `damage`, `clips`, `rebuilds`, `layout`, `hits`, `all` | Initial visual debug overlay mode. |
| `ETCH_DEV_HOST` | socket path or `tcp://127.0.0.1:PORT` | Process A Always-Live Scene Host IPC address (set automatically by `etch dev --live`). |
| `ETCH_DEV_STATE` | file path | One-shot JSON state-handover snapshot read and deleted on startup during standard `etch dev` reloads. |
| `ETCH_DEV_SESSIONS_FILE` | file path | Override path to the active dev-session discovery registry file. |
| `ETCH_DEV_SUPERVISED` | non-empty | Suppresses standalone session auto-registration when supervised by `etch dev`. |

### GPU, Frame Pacing & Rendering Diagnostics

| Variable | Platform | Values | Description |
| --- | --- | --- | --- |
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
| --- | --- | --- |
| `ETCH_LOCALE` | BCP 47 tag (e.g. `zh-Hans`, `en-XA`, `ar-XB`) | Overrides the application's detected OS locale at launch. |
| `ETCH_DIRECTION` | `ltr` or `rtl` | Overrides layout text direction at launch. |
| `ETCH_RESOURCES` | directory path | Overrides the bundled resources directory resolved by [`sys/paths`](../platform-and-system/shell-and-desktop.md). |
| `ETCH_UPDATE_GOLDENS` | `1` | Instructs `uitest.TestView.AssertGolden` to write/update reference PNG files instead of failing on diffs. |
| `ETCH_GOLDEN_DIFF_DIR` | directory path | Directory where `AssertGolden` writes `<name>.actual.png`, `<name>.expected.png`, and `<name>.diff.png` on mismatch. |

### Signing & Notarization (`etch sign` / `etch notarize`)

| Variable | Used By | Description |
| --- | --- | --- |
| `ETCH_APPLE_SIGN_IDENTITY` | `etch sign` | Default macOS `codesign` identity (falls back to `"-"` ad-hoc). |
| `ETCH_APPLE_API_KEY` | `etch notarize` | App Store Connect `.p8` key path, PEM contents, or base64. |
| `ETCH_APPLE_API_KEY_ID` | `etch notarize` | App Store Connect API Key ID. |
| `ETCH_APPLE_API_ISSUER` | `etch notarize` | App Store Connect Issuer UUID. |
| `ETCH_APPLE_ID` | `etch notarize` | Apple ID email for `notarytool` authentication. |
| `ETCH_APPLE_APP_PASSWORD` | `etch notarize` | Apple ID app-specific password. |
| `ETCH_APPLE_TEAM_ID` | `etch notarize` | Apple Developer Team ID. |
| `ETCH_APPLE_KEYCHAIN_PROFILE` | `etch notarize` | Stored `notarytool` keychain profile name. |
| `ETCH_APPLE_KEYCHAIN` | `etch notarize` | Custom keychain file path for `--keychain-profile`. |
| `ETCH_WINDOWS_CERT` | `etch sign` | Default Windows `.pfx` code-signing certificate path. |
| `ETCH_WINDOWS_CERT_PASSWORD` | `etch sign` | Password for `ETCH_WINDOWS_CERT`. |
| `ETCH_WINDOWS_TIMESTAMP_URL` | `etch sign` | RFC 3161 timestamp server URL. |

---

## See Also

- [Installation & Setup](../getting-started/installation.md)
- [Live Mode & DevTools Workbench](live-mode-and-devtools.md)
- [Automation, Control Plane & Probing (`etch ctl`)](ctl-automation-and-probing.md)
- [Testing with `ui/uitest`](testing-with-uitest.md)
- [Custom Shaders (AOT WGSL)](../graphics-and-shaders/shaders-wgsl-aot.md)
- [Internationalization (`i18n`)](../platform-and-system/i18n-and-localization.md)
- [Notes App Tutorial (Step 6)](../getting-started/tutorial-notes-app.md#step-6-bundle--package-for-release) — Building and packaging a release bundle from `etch.json`.
- [Package Map: Developer CLI (`cmd/etch`)](../reference/packages.md#developer-cli-cmd)
