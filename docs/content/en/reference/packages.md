+++
title = "Package Map & Import Rules"
nav_title = "Package Map"
description = "Complete directory of all 32 public packages in github.com/ekesti/etch, their architectural tiers, and the TestSemanticTierImportDAG boundary rules."
badge = "32 Pkgs"
+++

# Package Map & Import Rules

This page maps every public package in `github.com/ekesti/etch`, its architectural layer/tier, the compile-time import DAG enforced by `TestSemanticTierImportDAG`, and the companion deep-dive guide for each package.

::callout
+++
type = "important"
title = "Strict internal/* isolation"
+++
Packages under `internal/*` are **not** part of Etch's public API and are blocked by Go for external modules. `TestNoExportedInternalTypeLeaks` guarantees that no exported symbol in any public package references an `internal/*` type.
::

---

## Complete Public Package Index

### Core Application, UI, Motion & Testing

::param-field
+++
name = "github.com/ekesti/etch"
type = "App / Windowing"
+++
`App`, native `Window`, `NewFlyout`, `Screen`, `Content`, `RunOnMain`, OS drag-out, and window state.

Reference: [Core & UI API](./etch-and-ui-api.md#package-etch) · Deep-Dive Guide: [App & Windows](../guides/core/app-and-windows.md), [Flyouts](../guides/core/flyouts-and-portals.md)
::

::param-field
+++
name = "github.com/ekesti/etch/ui"
type = "L2 UI"
+++
`View`, `Ctx`, `Handle`, `Scope`, `Memo`, `State[T]`, Flex/Grid, styling, input/IME/a11y, `Canvas`, motion, and `Dev()`.

Reference: [Core & UI API](./etch-and-ui-api.md#package-ui) · Deep-Dive Guide: [Core App & UI](../guides/core/index.md)
::

::param-field
+++
name = "github.com/ekesti/etch/motion"
type = "Motion"
+++
Pure-Go `SpringSpec`/`State`, `TweenSpec`/`State`, `TransitionSpec`/`State`, and `ScrollSpec`/`State`.

Reference: [Motion & UITest](./motion-and-testing-api.md#package-motion) · Deep-Dive Guide: [Motion](../guides/motion-and-kit/motion.md)
::

::param-field
+++
name = "github.com/ekesti/etch/ui/uitest"
type = "Testing"
+++
Headless `TestView`, node queries, synthetic events, virtual clock, `MockFlyoutHost`, and golden assertions.

Reference: [Motion & UITest API](./motion-and-testing-api.md#package-uiuitest) · Deep-Dive Guide: [Testing with UITest](../guides/tooling-and-testing/testing-with-uitest.md)
::

### L3 Headless Component Kit (`kit/*`)

::param-field
+++
name = "github.com/ekesti/etch/kit"
type = "L3 Overview"
+++
Package documentation index for optional L3 headless UI primitives (no runtime symbols).

Reference: [Kit API](./kit-api.md) · Deep-Dive Guide: [Kit Overview](../guides/motion-and-kit/kit-overview.md)
::

::param-field
+++
name = "github.com/ekesti/etch/kit/control"
type = "L3 Kit"
+++
`Button`, `Link`, `Checkbox`, `Switch`, `RadioGroup`, `Slider`, `Progress`, `Meter`, `Accordion`, `FormField`, and `ColorPicker`.

Reference: [Kit API](./kit-api.md#package-kitcontrol) · Deep-Dive Guide: [Kit Controls & Edit](../guides/motion-and-kit/kit-controls-and-edit.md)
::

::param-field
+++
name = "github.com/ekesti/etch/kit/edit"
type = "L3 Kit"
+++
`gfx/text`-backed `TextBuffer` (UTF-16/IME, undo/redo, word boundaries), `TextInput`, `TextArea`, and `NumberInput`.

Reference: [Kit API](./kit-api.md#package-kitedit) · Deep-Dive Guide: [Kit Controls & Edit](../guides/motion-and-kit/kit-controls-and-edit.md)
::

::param-field
+++
name = "github.com/ekesti/etch/kit/collection"
type = "L3 Kit"
+++
`Listbox`, `Select`, `Combobox`, `Table` (and interactive grid), `TreeView`, virtualization, and selection.

Reference: [Kit API](./kit-api.md#package-kitcollection) · Deep-Dive Guide: [Kit Collections & Nav](../guides/motion-and-kit/kit-collections-and-nav.md)
::

::param-field
+++
name = "github.com/ekesti/etch/kit/nav"
type = "L3 Kit"
+++
`Tabs`, `Toolbar`, `Breadcrumb`, and `Segmented`.

Reference: [Kit API](./kit-api.md#package-kitnav) · Deep-Dive Guide: [Kit Collections & Nav](../guides/motion-and-kit/kit-collections-and-nav.md)
::

::param-field
+++
name = "github.com/ekesti/etch/kit/overlay"
type = "L3 Kit"
+++
`Popover`, `Tooltip`, `Menu`, `ContextMenu`, `MenuBar` (incl. OS `Flyout: true`), `Dialog`, `AlertDialog`, `Sheet`, and `Toaster`.

Reference: [Kit API](./kit-api.md#package-kitoverlay) · Deep-Dive Guide: [Kit Overlays & Focus](../guides/motion-and-kit/kit-overlays-and-focus.md)
::

::param-field
+++
name = "github.com/ekesti/etch/kit/pane"
type = "L3 Kit"
+++
`SplitPane` (resizable split views) and `ScrollArea`.

Reference: [Kit API](./kit-api.md#package-kitpane) · Deep-Dive Guide: [Scroll & Pan](../guides/motion-and-kit/scroll-and-pan.md)
::

::param-field
+++
name = "github.com/ekesti/etch/kit/focus"
type = "L3 Kit"
+++
Roving focus controllers, WAI-ARIA typeahead, selection models, dismiss reasons, and hover-delay groups.

Reference: [Kit API](./kit-api.md#package-kitfocus) · Deep-Dive Guide: [Kit Overlays & Focus](../guides/motion-and-kit/kit-overlays-and-focus.md)
::

### Graphics & Text (`gfx/*`)

::param-field
+++
name = "github.com/ekesti/etch/gfx/geom"
type = "Leaf"
+++
Zero-dependency 2D geometry (`Point`, `Size`, `Insets`, `RectF`, `Transform2D`).

Reference: [Graphics & Sys API](./gfx-sys-native-api.md#package-gfxgeom) · Deep-Dive Guide: [Canvas & SVG](../guides/graphics-and-shaders/canvas-images-and-svg.md)
::

::param-field
+++
name = "github.com/ekesti/etch/gfx/gpu"
type = "GPU"
+++
`ImageHandle`, `MaterialHandle`, `TextureHandle`, `ShaderAsset`, `MaterialDesc`, and `ExternalTextureDesc`.

Reference: [Graphics & Sys API](./gfx-sys-native-api.md#package-gfxgpu) · Deep-Dive Guide: [Shaders](../guides/graphics-and-shaders/shaders-wgsl-aot.md)
::

::param-field
+++
name = "github.com/ekesti/etch/gfx/svg"
type = "Graphics SVG"
+++
Pure-Go SVG parser, CSS cascade, and path/stroke/paint compiler (`Doc`, `Parse`, `Path`, `PathBuilder`, `StrokeStyle`).

Reference: [Graphics & Sys API](./gfx-sys-native-api.md#package-gfxsvg) · Deep-Dive Guide: [Canvas & SVG](../guides/graphics-and-shaders/canvas-images-and-svg.md)
::

::param-field
+++
name = "github.com/ekesti/etch/gfx/text"
type = "Graphics Text"
+++
Native text shaping (CoreText/DirectWrite/Pango), wrapping, `DocLayout`, caret/selection, and glyph outlines.

Reference: [Graphics & Sys API](./gfx-sys-native-api.md#package-gfxtext) · Deep-Dive Guide: [Text & Rich Text](../guides/core/text-and-rich-text.md)
::

### Cross-Platform System Services (`sys/*`) & Localization (`i18n`)

::param-field
+++
name = "github.com/ekesti/etch/sys/clipboard"
type = "System"
+++
Read/write text, HTML, images, files, custom MIME/UTI formats, and clipboard watching.

Reference: [Graphics & Sys API](./gfx-sys-native-api.md#package-sysclipboard) · Deep-Dive Guide: [Menus & Clipboard](../guides/platform-and-system/menus-dialogs-and-clipboard.md)
::

::param-field
+++
name = "github.com/ekesti/etch/sys/dialog"
type = "System"
+++
Native file open/save, directory picker, and alert/confirmation dialogs.

Reference: [Graphics & Sys API](./gfx-sys-native-api.md#package-sysdialog) · Deep-Dive Guide: [Menus & Clipboard](../guides/platform-and-system/menus-dialogs-and-clipboard.md)
::

::param-field
+++
name = "github.com/ekesti/etch/sys/input"
type = "System"
+++
Keycodes, `ModPrimary`, pointer/touch events, IME `TextInputState`, UTF-16 helpers, and accessibility roles.

Reference: [Graphics & Sys API](./gfx-sys-native-api.md#package-sysinput) · Deep-Dive Guide: [Input & Focus](../guides/core/input-focus-and-dnd.md)
::

::param-field
+++
name = "github.com/ekesti/etch/sys/locale"
type = "System"
+++
OS locale, preferred languages, region, calendar/time settings, and locale change listeners.

Reference: [Graphics & Sys API](./gfx-sys-native-api.md#package-syslocale) · Deep-Dive Guide: [i18n](../guides/platform-and-system/i18n-and-localization.md)
::

::param-field
+++
name = "github.com/ekesti/etch/sys/menu"
type = "System"
+++
Declarative native menu bars & context menus, roles, accelerators, icons, and live mutation.

Reference: [Graphics & Sys API](./gfx-sys-native-api.md#package-sysmenu) · Deep-Dive Guide: [Menus & Clipboard](../guides/platform-and-system/menus-dialogs-and-clipboard.md)
::

::param-field
+++
name = "github.com/ekesti/etch/sys/paths"
type = "System"
+++
Standard OS directories for config, cache, data, logs, resources, temp, and user folders.

Reference: [Graphics & Sys API](./gfx-sys-native-api.md#package-syspaths) · Deep-Dive Guide: [Shell & Desktop](../guides/platform-and-system/shell-and-desktop.md)
::

::param-field
+++
name = "github.com/ekesti/etch/sys/shell"
type = "System"
+++
Capability probes, tray, notifications, deeplinks, single-instance, login, power, network, keychain, and hotkeys.

Reference: [Graphics & Sys API](./gfx-sys-native-api.md#package-sysshell) · Deep-Dive Guide: [Shell & Desktop](../guides/platform-and-system/shell-and-desktop.md)
::

::param-field
+++
name = "github.com/ekesti/etch/sys/spelling"
type = "System"
+++
Native OS spell-checking, suggestions, and learned words (macOS; no-op elsewhere).

Reference: [Graphics & Sys API](./gfx-sys-native-api.md#package-sysspelling) · Deep-Dive Guide: [Shell & Desktop](../guides/platform-and-system/shell-and-desktop.md)
::

::param-field
+++
name = "github.com/ekesti/etch/sys/theme"
type = "System"
+++
OS appearance (light/dark), accent color, high-contrast, reduced-motion, and change observers.

Reference: [Graphics & Sys API](./gfx-sys-native-api.md#package-systheme) · Deep-Dive Guide: [Shell & Desktop](../guides/platform-and-system/shell-and-desktop.md)
::

::param-field
+++
name = "github.com/ekesti/etch/sys/transfer"
type = "Leaf"
+++
Zero-dep DnD & clipboard types (`Data`, `Item`, `Representation`, `Format`, `Operation`, `Offer`).

Reference: [Graphics & Sys API](./gfx-sys-native-api.md#package-systransfer) · Deep-Dive Guide: [Menus & Clipboard](../guides/platform-and-system/menus-dialogs-and-clipboard.md)
::

::param-field
+++
name = "github.com/ekesti/etch/sys/updater"
type = "System"
+++
Ed25519-signed auto-updater with VCDIFF deltas, persistent ETag cache, anti-rollback `Sequence`, and lazy macOS / atomic Windows & Linux swaps.

Reference: [Graphics & Sys API](./gfx-sys-native-api.md#package-sysupdater) · Deep-Dive Guide: [CLI Reference & Signed Releases](../guides/tooling-and-testing/cli-reference.md#etch-keygen)
::

::param-field
+++
name = "github.com/ekesti/etch/i18n"
type = "Localization"
+++
Message catalogs, interpolation, CLDR plurals, number/date/relative-time formatting, and pseudo-l10n.

Reference: [Graphics & Sys API](./gfx-sys-native-api.md#package-i18n) · Deep-Dive Guide: [i18n](../guides/platform-and-system/i18n-and-localization.md)
::

### OS-Specific Escape Hatches (`native/*`)

::param-field
+++
name = "github.com/ekesti/etch/native/macos"
type = "Native Escape · macOS (stubs elsewhere)"
+++
`Dock`, `ActivationPolicy`, macOS `Vibrancy*` & Liquid Glass, and Metal/IOSurface interop.

Reference: [Graphics & Sys API](./gfx-sys-native-api.md#package-nativemacos) · Deep-Dive Guide: [Native Platform](../guides/platform-and-system/native-platform.md)
::

::param-field
+++
name = "github.com/ekesti/etch/native/windows"
type = "Native Escape · Windows (stubs elsewhere)"
+++
DWM Mica/Acrylic/Tabbed `Vibrancy*`, `JumpList`, and `SetThumbBar` / `ThumbButton`.

Reference: [Graphics & Sys API](./gfx-sys-native-api.md#package-nativewindows) · Deep-Dive Guide: [Native Platform](../guides/platform-and-system/native-platform.md)
::

::param-field
+++
name = "github.com/ekesti/etch/native/linux"
type = "Native Escape · Linux (stubs elsewhere)"
+++
`VulkanHandles` (`VulkanContext`), `SupportsDMABuf`, and `WithVulkanQueue`.

Reference: [Graphics & Sys API](./gfx-sys-native-api.md#package-nativelinux) · Deep-Dive Guide: [Native Platform](../guides/platform-and-system/native-platform.md)
::

### Developer CLI (`cmd/*`)

::param-field
+++
name = "github.com/ekesti/etch/cmd/etch"
type = "CLI"
+++
`etch` (`dev`, `ctl`, `trace`, `build`, `shaders`, `icon`, `sign`, `notarize`, `package`, `i18n`, `version`, `completion`).

Deep-Dive Guide: [CLI Reference](../guides/tooling-and-testing/cli-reference.md), [DevTools](../guides/tooling-and-testing/live-mode-and-devtools.md)
::

---

## Semantic-Tier Import DAG (`TestSemanticTierImportDAG`)

Etch organizes its packages into a strict acyclic dependency graph verified on every `go test` run by `TestSemanticTierImportDAG` in [`imports_test.go`](https://github.com/ekesti/etch/blob/main/imports_test.go).

```mermaid
flowchart TD
    kit["L3: kit/* (control, edit, collection, nav, overlay, pane, focus)"]
    uitest["Testing: ui/uitest"]
    ui["L2: ui"]
    etch["App & Windowing: github.com/ekesti/etch"]
    native["OS Escape Hatches: native/{macos,windows,linux}"]
    sys["System Services: sys/*"]
    i18n["Localization: i18n"]
    motion["Motion: motion"]
    gfx["Graphics: gfx/{gpu,svg,text}"]
    leaf["Zero-Dep Leaves: gfx/geom, sys/transfer"]

    kit --> ui
    kit --> motion
    kit --> sys
    kit --> gfx
    kit --> i18n

    uitest --> ui
    ui --> etch
    ui --> motion
    ui --> sys
    ui --> gfx
    ui --> i18n

    native --> etch
    sys --> etch
    sys --> leaf
    i18n --> sys
    motion --> leaf
    motion --> sys
    gfx --> leaf
```

### Enforced Boundary Rules

| Package / Tier | Allowed Module Dependencies | Explicitly Forbidden Imports |
| :--- | :--- | :--- |
| `gfx/geom`, `sys/transfer` | **None** (pure stdlib leaf packages) | Any `github.com/ekesti/etch/*` package |
| `gfx/*` (`gpu`, `svg`, `text`) | Only `gfx/*` and `internal/gfx/*` | `etch`, `ui`, `kit`, `motion`, `sys`, `native`, `i18n`, `internal/rt`, `internal/gpu`, `internal/os` |
| `motion` | Only `gfx/geom` and `sys/input` | Everything else in the module |
| `sys/input` | Only `gfx/geom`, `sys/transfer`, `internal/os/input` | Everything else in the module |
| `sys/*` (other) | `gfx/*`, `sys/*`, `etch` (`dialog`/`menu`/`shell`), non-OS internal helpers | `ui`, `kit`, `native`, `internal/rt`, `internal/gpu`, `internal/os/{darwin,windows,linux,mock}` |
| `i18n` | `sys/*`, `internal/i18nicu`, `internal/localeutil` | `etch`, `ui`, `kit`, `native`, `internal/rt`, `internal/gpu`, `internal/os/{darwin,windows,linux,mock}` |
| Root `etch` | `gfx/*`, `sys/*`, `internal/rt`, `internal/os/{bootstrap,content,driver,host}`, `internal/devhost/{client,devparam}` | `ui`, `kit`, `native`, `examples`, `internal/gpu`, `internal/os/{darwin,windows,linux,mock}` |
| `ui` | `etch`, `gfx/*`, `motion`, `sys/*`, `i18n`, whitelisted runtime bridges (`internal/{gfx,rt,probe,uibridge}/*`, `internal/os/{input,host}`) | `kit/*`, `native/*`, `internal/gpu/*`, `internal/os/{darwin,windows,linux,mock}`, `internal/devhost/*`, `cmd/*` |
| `ui/uitest` | Same as `ui` (excluding `cmd/*`) | `kit/*`, `native/*`, `cmd/*` |
| `kit/*` | Public packages only (`ui`, `motion`, `gfx/*`, `sys/*`, `i18n`, other `kit/*`) | **Any** `internal/*` package, `ui/uitest`, root `etch` |
| `native/*` | `etch` (`native/macos`, `native/windows`), `gfx/*`, `sys/*` | `ui`, `kit`, `internal/rt`, `internal/os/{darwin,windows,linux,mock}` |
| `examples/*` | Public cross-platform APIs only | **Any** `internal/*`, `native/*`, or `ui/uitest` |

::callout
+++
type = "tip"
title = "Why kit/* is forbidden from importing internal/*"
+++
Every component in `kit/*` is built strictly on the public `ui`, `motion`, `gfx/*`, and `sys/*` APIs available to your app. Custom components you write get identical performance, virtualization, and WAI-ARIA accessibility.
::

---

## See Also

- [API Reference Hub & Conventions](./index.md)
- [Core & UI API Reference](./etch-and-ui-api.md)
- [Motion & UITest API Reference](./motion-and-testing-api.md)
- [Kit API Reference](./kit-api.md)
- [Graphics, System, Native & i18n API Reference](./gfx-sys-native-api.md)
- [Architecture Overview](../guides/getting-started/architecture.md)
