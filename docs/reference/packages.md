[Etch Docs](../README.md) › [API Reference](./README.md)

# Package Map & Import Rules

This page maps every public package in `github.com/ekesti/etch`, its architectural layer/tier, the compile-time import DAG enforced by `TestSemanticTierImportDAG`, and the companion deep-dive guide for each package.

> [!IMPORTANT]
> Packages under `internal/*` are **not** part of Etch's public API and are blocked by Go for external modules. `TestNoExportedInternalTypeLeaks` guarantees that no exported symbol in any public package references an `internal/*` type.

---

## Complete Public Package Index

### Core Application, UI, Motion & Testing

| Package | Tier | Summary | Reference | Deep-Dive Guide |
| --- | --- | --- | --- | --- |
| `github.com/ekesti/etch` | App / Windowing | `App`, native `Window`, `NewFlyout`, `Screen`, `Content`, `RunOnMain`, OS drag-out, window state | [Core & UI API](etch-and-ui-api.md#package-etch) | [App & Windows](../core/app-and-windows.md), [Flyouts](../core/flyouts-and-portals.md) |
| `github.com/ekesti/etch/ui` | L2 UI | `View`, `Ctx`, `Handle`, `Scope`, `State[T]`, Flex/Grid, styling, input/IME/a11y, `Canvas`, motion, `Dev()` | [Core & UI API](etch-and-ui-api.md#package-ui) | [Core App & UI](../core/README.md) |
| `github.com/ekesti/etch/motion` | Motion | Pure-Go `SpringSpec`/`State`, `TweenSpec`/`State`, `TransitionSpec`/`State`, `ScrollSpec`/`State` | [Motion & UITest](motion-and-testing-api.md#package-motion) | [Motion](../motion-and-kit/motion.md) |
| `github.com/ekesti/etch/ui/uitest` | Testing | Headless `TestView`, node queries, synthetic events, virtual clock, `MockFlyoutHost`, golden assertions | [Motion & UITest API](motion-and-testing-api.md#package-uiuitest) | [Testing with UITest](../tooling-and-testing/testing-with-uitest.md) |

### L3 Headless Component Kit (`kit/*`)

| Package | Tier | Summary | Reference | Deep-Dive Guide |
| --- | --- | --- | --- | --- |
| `github.com/ekesti/etch/kit` | L3 Overview | Package documentation index for optional L3 headless UI primitives (no runtime symbols) | [Kit API](kit-api.md) | [Kit Overview](../motion-and-kit/kit-overview.md) |
| `github.com/ekesti/etch/kit/control` | L3 Kit | `Button`, `Link`, `Checkbox`, `Switch`, `RadioGroup`, `Slider`, `Progress`, `Meter`, `Accordion`, `FormField`, `ColorPicker` | [Kit API](kit-api.md#package-kitcontrol) | [Kit Controls & Edit](../motion-and-kit/kit-controls-and-edit.md) |
| `github.com/ekesti/etch/kit/edit` | L3 Kit | `gfx/text`-backed `TextBuffer` (UTF-16/IME, undo/redo, word boundaries), `TextInput`, `TextArea`, `NumberInput` | [Kit API](kit-api.md#package-kitedit) | [Kit Controls & Edit](../motion-and-kit/kit-controls-and-edit.md) |
| `github.com/ekesti/etch/kit/collection` | L3 Kit | `Listbox`, `Select`, `Combobox`, `Table` (and interactive grid), `TreeView`, virtualization & selection | [Kit API](kit-api.md#package-kitcollection) | [Kit Collections & Nav](../motion-and-kit/kit-collections-and-nav.md) |
| `github.com/ekesti/etch/kit/nav` | L3 Kit | `Tabs`, `Toolbar`, `Breadcrumb`, `Segmented` | [Kit API](kit-api.md#package-kitnav) | [Kit Collections & Nav](../motion-and-kit/kit-collections-and-nav.md) |
| `github.com/ekesti/etch/kit/overlay` | L3 Kit | `Popover`, `Tooltip`, `Menu`, `ContextMenu`, `MenuBar` (incl. OS `Flyout: true`), `Dialog`, `AlertDialog`, `Sheet`, `Toaster` | [Kit API](kit-api.md#package-kitoverlay) | [Kit Overlays & Focus](../motion-and-kit/kit-overlays-and-focus.md) |
| `github.com/ekesti/etch/kit/pane` | L3 Kit | `SplitPane` (resizable split views) and `ScrollArea` | [Kit API](kit-api.md#package-kitpane) | [Scroll & Pan](../motion-and-kit/scroll-and-pan.md) |
| `github.com/ekesti/etch/kit/focus` | L3 Kit | Roving focus controllers, WAI-ARIA typeahead, selection models, dismiss reasons, hover-delay groups | [Kit API](kit-api.md#package-kitfocus) | [Kit Overlays & Focus](../motion-and-kit/kit-overlays-and-focus.md) |

### Graphics & Text (`gfx/*`)

| Package | Tier | Summary | Reference | Deep-Dive Guide |
| --- | --- | --- | --- | --- |
| `github.com/ekesti/etch/gfx/geom` | Graphics Foundation | Zero-dependency 2D geometry (`Point`, `Size`, `Insets`, `RectF`, `Transform2D`) | [Graphics & Sys API](gfx-sys-native-api.md#package-gfxgeom) | [Canvas & SVG](../graphics-and-shaders/canvas-images-and-svg.md) |
| `github.com/ekesti/etch/gfx/gpu` | GPU | `ImageHandle`, `MaterialHandle`, `TextureHandle`, `ShaderAsset`, `MaterialDesc`, `ExternalTextureDesc` | [Graphics & Sys](gfx-sys-native-api.md#package-gfxgpu) | [Shaders](../graphics-and-shaders/shaders-wgsl-aot.md) |
| `github.com/ekesti/etch/gfx/svg` | Graphics SVG | Pure-Go SVG parser, CSS cascade, path/stroke/paint compiler (`Doc`, `Parse`, `Path`, `PathBuilder`, `StrokeStyle`) | [Graphics & Sys API](gfx-sys-native-api.md#package-gfxsvg) | [Canvas & SVG](../graphics-and-shaders/canvas-images-and-svg.md) |
| `github.com/ekesti/etch/gfx/text` | Graphics Text | Native text shaping (CoreText/DirectWrite/Pango), wrapping, `DocLayout`, caret/selection, glyph outlines | [Graphics & Sys API](gfx-sys-native-api.md#package-gfxtext) | [Text & Rich Text](../core/text-and-rich-text.md) |

### Cross-Platform System Services (`sys/*`) & Localization (`i18n`)

| Package | Tier | Summary | Reference | Deep-Dive Guide |
| --- | --- | --- | --- | --- |
| `github.com/ekesti/etch/sys/clipboard` | System | Read/write text, HTML, images, files, custom MIME/UTI formats, clipboard watching | [Graphics & Sys API](gfx-sys-native-api.md#package-sysclipboard) | [Menus & Clipboard](../platform-and-system/menus-dialogs-and-clipboard.md) |
| `github.com/ekesti/etch/sys/dialog` | System | Native file open/save, directory picker, and alert/confirmation dialogs | [Graphics & Sys API](gfx-sys-native-api.md#package-sysdialog) | [Menus & Clipboard](../platform-and-system/menus-dialogs-and-clipboard.md) |
| `github.com/ekesti/etch/sys/input` | System | Keycodes, `ModPrimary`, pointer/touch events, IME `TextInputState`, UTF-16 helpers, accessibility roles | [Graphics & Sys API](gfx-sys-native-api.md#package-sysinput) | [Input & Focus](../core/input-focus-and-dnd.md) |
| `github.com/ekesti/etch/sys/locale` | System | OS locale, preferred languages, region, calendar/time settings, locale change listeners | [Graphics & Sys API](gfx-sys-native-api.md#package-syslocale) | [i18n](../platform-and-system/i18n-and-localization.md) |
| `github.com/ekesti/etch/sys/menu` | System | Declarative native menu bars & context menus, roles, accelerators, icons, live mutation | [Graphics & Sys API](gfx-sys-native-api.md#package-sysmenu) | [Menus & Clipboard](../platform-and-system/menus-dialogs-and-clipboard.md) |
| `github.com/ekesti/etch/sys/paths` | System | Standard OS directories for config, cache, data, logs, resources, temp, user folders | [Graphics & Sys API](gfx-sys-native-api.md#package-syspaths) | [Shell & Desktop](../platform-and-system/shell-and-desktop.md) |
| `github.com/ekesti/etch/sys/shell` | System | Capability probes, tray, notifications, deeplinks, single-instance, login, power, network, keychain, hotkeys | [Graphics & Sys API](gfx-sys-native-api.md#package-sysshell) | [Shell & Desktop](../platform-and-system/shell-and-desktop.md) |
| `github.com/ekesti/etch/sys/spelling` | System | Native OS spell-checking, suggestions, learned words (macOS; no-op elsewhere) | [Graphics & Sys API](gfx-sys-native-api.md#package-sysspelling) | [Shell & Desktop](../platform-and-system/shell-and-desktop.md) |
| `github.com/ekesti/etch/sys/theme` | System | OS appearance (light/dark), accent color, high-contrast, reduced-motion, change observers | [Graphics & Sys API](gfx-sys-native-api.md#package-systheme) | [Shell & Desktop](../platform-and-system/shell-and-desktop.md) |
| `github.com/ekesti/etch/sys/transfer` | System | Zero-dep DnD & clipboard types (`Data`, `Item`, `Representation`, `Format`, `Operation`, `Offer`) | [Graphics & Sys API](gfx-sys-native-api.md#package-systransfer) | [Menus & Clipboard](../platform-and-system/menus-dialogs-and-clipboard.md) |
| `github.com/ekesti/etch/i18n` | Localization | Message catalogs, interpolation, CLDR plurals, number/date/relative-time formatting, pseudo-l10n | [Graphics & Sys API](gfx-sys-native-api.md#package-i18n) | [i18n](../platform-and-system/i18n-and-localization.md) |

### OS-Specific Escape Hatches (`native/*`)

| Package | Tier | Platforms | Summary | Reference | Deep-Dive Guide |
| --- | --- | --- | --- | --- | --- |
| `github.com/ekesti/etch/native/macos` | Native Escape | macOS (stubs elsewhere) | `Dock`, `ActivationPolicy`, macOS `Vibrancy*` & Liquid Glass, Metal/IOSurface interop | [Graphics & Sys API](gfx-sys-native-api.md#package-nativemacos) | [Native Platform](../platform-and-system/native-platform.md) |
| `github.com/ekesti/etch/native/windows` | Native Escape | Windows (stubs elsewhere) | DWM Mica/Acrylic/Tabbed `Vibrancy*`, `JumpList`, `SetThumbBar` / `ThumbButton` | [Graphics & Sys API](gfx-sys-native-api.md#package-nativewindows) | [Native Platform](../platform-and-system/native-platform.md) |
| `github.com/ekesti/etch/native/linux` | Native Escape | Linux (stubs elsewhere) | `VulkanHandles` (`VulkanContext`), `SupportsDMABuf`, `WithVulkanQueue` | [Graphics & Sys API](gfx-sys-native-api.md#package-nativelinux) | [Native Platform](../platform-and-system/native-platform.md) |

### Developer CLI (`cmd/*`)

| Package | Tier | Summary | Deep-Dive Guide |
| --- | --- | --- | --- |
| `github.com/ekesti/etch/cmd/etch` | CLI | `etch` (`dev`, `ctl`, `trace`, `build`, `shaders`, `icon`, `sign`, `notarize`, `package`, `i18n`, `version`, `completion`) | [CLI Reference](../tooling-and-testing/cli-reference.md), [DevTools](../tooling-and-testing/live-mode-and-devtools.md) |

---

## Semantic-Tier Import DAG (`TestSemanticTierImportDAG`)

Etch organizes its packages into a strict acyclic dependency graph verified on every `go test` run by `TestSemanticTierImportDAG` in [`imports_test.go`](../../imports_test.go).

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
| --- | --- | --- |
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

> [!TIP]
> `kit/*` is forbidden from importing `internal/*`: every component in `kit/*` is built strictly on the public `ui`, `motion`, `gfx/*`, and `sys/*` APIs available to your app. Custom components get identical performance and accessibility.

---

## See Also

- [API Reference Hub & Conventions](README.md)
- [Core & UI API Reference](etch-and-ui-api.md)
- [Motion & UITest API Reference](motion-and-testing-api.md)
- [Kit API Reference](kit-api.md)
- [Graphics, System, Native & i18n API Reference](gfx-sys-native-api.md)
- [Architecture Overview](../getting-started/architecture.md)
