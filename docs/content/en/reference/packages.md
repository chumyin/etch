+++
title = "Package Map & Import Rules"
nav_title = "Package Map"
description = "Directory of all 32 public packages in ekesti.dev/etch, architectural tiers, and TestSemanticTierImportDAG import boundary rules."
badge = "32 Pkgs"
+++

# Package Map & Import Rules

Directory of all **32 public packages** in `ekesti.dev/etch` :badge[Strict Acyclic DAG]{variant="accent"} :badge[Zero internal/* Leaks]{variant="tip"}, enforced on every `go test` run by `TestSemanticTierImportDAG` and `TestNoExportedInternalTypeLeaks` in [`imports_test.go`](https://github.com/ekesti/etch/blob/main/imports_test.go).

---

## Semantic-Tier Import DAG

::blueprint
+++
label = "Etch compile-time semantic-tier import DAG verified by TestSemanticTierImportDAG"
grid = [56, 20]
parts = [
  { id = "ext", kind = "region", at = [0.5, 0.5], size = [12, 18.5], label = "Public only" },
  { id = "ex", at = [1.5, 3], size = [10, 3.2], label = "examples/*", note = "no native/uitest" },
  { id = "cmd", at = [1.5, 8], size = [10, 3.2], label = "cmd/etch", note = "CLI toolchain", fill = "solid" },
  { id = "native", at = [1.5, 13.5], size = [10, 3.5], label = "native/*", note = "OS escape hatches", fill = "hatch" },

  { id = "l3", at = [16.5, 1.5], size = [16, 3.2], label = "L3 · kit/*", note = "7 headless pkgs · no internal/*", fill = "dots" },
  { id = "l2", at = [16.5, 6.2], size = [16, 3.2], label = "L2 · ui · ui/uitest", note = "retained UI & test harness", accent = true },
  { id = "core", at = [16.5, 11], size = [16, 3.2], label = "Core · etch · motion · sys/* · i18n", note = "app runtime & OS services" },
  { id = "leaf", at = [16.5, 15.8], size = [16, 3.2], label = "Leaf · gfx/geom · sys/transfer", note = "zero module imports", fill = "solid" },

  { id = "gfx", at = [37, 11], size = [17.5, 3.2], label = "gfx/{gpu,svg,text}", note = "only gfx/* & internal/gfx/*" },
  { id = "priv", kind = "region", at = [37, 1.5], size = [17.5, 7.9], label = "Blocked for external" },
  { id = "int", at = [38.2, 3.5], size = [15.1, 4.4], label = "internal/*", note = "rt · gpu · os · devhost (unexported)", fill = "hatch" },
]
links = [
  { from = "l3.s", to = "l2.n", style = "signal" },
  { from = "l2.s", to = "core.n", style = "signal" },
  { from = "l2.e", to = "gfx.n", via = [[45.75, 7.8]], style = "line" },
  { from = "core.s", to = "leaf.n" },
  { from = "gfx.s", to = "leaf.e", via = [[45.75, 17.4]] },
  { from = "native.e", to = "core.w", via = [[14, 15.25], [14, 12.6]] },
  { from = "ex.e", to = "l3.w", via = [[14, 4.6], [14, 3.1]], style = "dashed" },
  { from = "l2.e", to = "int.w", style = "dashed", label = "whitelisted" },
]
+++
::

---

## Complete Public Package Index

### Core Application, UI, Motion & Testing

| Package | Tier | Summary |
| :--- | :--- | :--- |
| [`ekesti.dev/etch`](./etch-and-ui-api.md#etch) | App / Windowing | `App`, native `Window`, `NewFlyout`, `Screen`, `Content`, `RunOnMain`, OS drag-out, window state. ([App & Windows](../guides/core/app-and-windows.md)) |
| [`ekesti.dev/etch/ui`](./etch-and-ui-api.md#ui) | L2 UI | `View`, `Ctx`, `Handle`, `Scope`, `Memo`, `State[T]`, Flex/Grid, styling, input/IME/a11y, `Canvas`, motion, `DevView`. ([Core App & UI](../guides/core/index.md)) |
| [`ekesti.dev/etch/motion`](./motion-and-testing-api.md#motion) | Motion | Pure-Go `SpringSpec`/`State`, `TweenSpec`/`State`, `TransitionSpec`/`State`, `ScrollSpec`/`State`. ([Motion](../guides/motion-and-kit/motion.md)) |
| [`ekesti.dev/etch/ui/uitest`](./motion-and-testing-api.md#uiuitest) | Testing | Headless `TestView`, node queries, synthetic events, virtual clock, `MockFlyoutHost`, goldens. ([Testing](../guides/tooling-and-testing/testing-with-uitest.md)) |

### L3 Headless Component Kit (`kit/*`)

| Package | Tier | Summary |
| :--- | :--- | :--- |
| [`ekesti.dev/etch/kit`](./kit-api.md) | L3 Overview | Package documentation index for optional L3 headless primitives (no runtime symbols). ([Kit Overview](../guides/motion-and-kit/kit-overview.md)) |
| [`ekesti.dev/etch/kit/control`](./kit-api.md#kitcontrol) | L3 Kit | `Button`, `Link`, `Checkbox`, `Switch`, `RadioGroup`, `Slider`, `Progress`, `Meter`, `Accordion`, `FormField`, `ColorPicker`, `Calendar`, `DatePicker`. ([Controls & Edit](../guides/motion-and-kit/kit-controls-and-edit.md)) |
| [`ekesti.dev/etch/kit/edit`](./kit-api.md#kitedit) | L3 Kit | `gfx/text`-backed `TextBuffer` (UTF-16/IME, undo/redo), `TextInput`, `TextArea`, `NumberInput`. ([Controls & Edit](../guides/motion-and-kit/kit-controls-and-edit.md)) |
| [`ekesti.dev/etch/kit/collection`](./kit-api.md#kitcollection) | L3 Kit | `Listbox`, `Select`, `Combobox`, `Table`, `TreeView`, `Sortable`, `TagInput`. ([Collections & Nav](../guides/motion-and-kit/kit-collections-and-nav.md)) |
| [`ekesti.dev/etch/kit/nav`](./kit-api.md#kitnav) | L3 Kit | `Tabs`, `Toolbar`, `Breadcrumb`, `Segmented`. ([Collections & Nav](../guides/motion-and-kit/kit-collections-and-nav.md)) |
| [`ekesti.dev/etch/kit/overlay`](./kit-api.md#kitoverlay) | L3 Kit | `Popover`, `HoverCard`, `Tooltip`, `Menu`, `ContextMenu`, `MenuBar`, `Dialog`, `AlertDialog`, `Sheet`, `CommandPalette`, `Toaster`. ([Overlays & Focus](../guides/motion-and-kit/kit-overlays-and-focus.md)) |
| [`ekesti.dev/etch/kit/pane`](./kit-api.md#kitpane) | L3 Kit | `SplitPane`, `PanelGroup`, `Sidebar`, `ScrollArea`. ([Scroll & Pan](../guides/motion-and-kit/scroll-and-pan.md)) |
| [`ekesti.dev/etch/kit/focus`](./kit-api.md#kitfocus) | L3 Kit | Roving focus controllers, WAI-ARIA typeahead, selection models, dismiss reasons, hover-delay groups. ([Overlays & Focus](../guides/motion-and-kit/kit-overlays-and-focus.md)) |

### Graphics & Text (`gfx/*`)

| Package | Tier | Summary |
| :--- | :--- | :--- |
| [`ekesti.dev/etch/gfx/geom`](./gfx-sys-native-api.md#gfxgeom) | Leaf | Zero-dependency 2D geometry (`Point`, `Size`, `Insets`, `RectF`, `Transform2D`). ([Canvas & SVG](../guides/graphics-and-shaders/canvas-images-and-svg.md)) |
| [`ekesti.dev/etch/gfx/gpu`](./gfx-sys-native-api.md#gfxgpu) | GPU | `ImageHandle`, `MaterialHandle`, `TextureHandle`, `ShaderAsset`, `MaterialDesc`, `ExternalTextureDesc`. ([Shaders](../guides/graphics-and-shaders/shaders-wgsl-aot.md)) |
| [`ekesti.dev/etch/gfx/svg`](./gfx-sys-native-api.md#gfxsvg) | Graphics | Pure-Go SVG parser, CSS cascade, path/stroke/paint compiler (`Doc`, `Parse`, `PathBuilder`). ([Canvas & SVG](../guides/graphics-and-shaders/canvas-images-and-svg.md)) |
| [`ekesti.dev/etch/gfx/text`](./gfx-sys-native-api.md#gfxtext) | Graphics | Native shaping (CoreText/DirectWrite/Pango), wrapping, `DocLayout`, caret/selection, glyph outlines. ([Text](../guides/core/text-and-rich-text.md)) |

### System Services (`sys/*`) & Localization (`i18n`)

| Package | Tier | Summary |
| :--- | :--- | :--- |
| [`ekesti.dev/etch/sys/clipboard`](./gfx-sys-native-api.md#sysclipboard) | System | Multi-format read/write (text, HTML, image, files, custom MIME/UTI) and change watching. ([Menus & Clipboard](../guides/platform-and-system/menus-dialogs-and-clipboard.md)) |
| [`ekesti.dev/etch/sys/dialog`](./gfx-sys-native-api.md#sysdialog) | System | Native file open/save, directory picker, and alert/confirmation dialogs. ([Menus & Clipboard](../guides/platform-and-system/menus-dialogs-and-clipboard.md)) |
| [`ekesti.dev/etch/sys/input`](./gfx-sys-native-api.md#sysinput) | System | Keycodes, `ModPrimary`, pointer/touch events, IME `TextInputClient`, UTF-16 helpers, a11y roles. ([Input & Focus](../guides/core/input-focus-and-dnd.md)) |
| [`ekesti.dev/etch/sys/locale`](./gfx-sys-native-api.md#syslocale) | System | OS locale, preferred languages, region settings, change listeners. ([i18n](../guides/platform-and-system/i18n-and-localization.md)) |
| [`ekesti.dev/etch/sys/menu`](./gfx-sys-native-api.md#sysmenu) | System | Declarative native menu bars and context menus, roles, accelerators, icons, live mutation. ([Menus & Clipboard](../guides/platform-and-system/menus-dialogs-and-clipboard.md)) |
| [`ekesti.dev/etch/sys/paths`](./gfx-sys-native-api.md#syspaths) | System | Standard OS dirs for config, cache, data, logs, resources, temp, user folders. ([Shell & Desktop](../guides/platform-and-system/shell-and-desktop.md)) |
| [`ekesti.dev/etch/sys/shell`](./gfx-sys-native-api.md#sysshell) | System | Capability probes, tray, notifications, deeplinks, single-instance, login, power, network, secrets, hotkeys. ([Shell & Desktop](../guides/platform-and-system/shell-and-desktop.md)) |
| [`ekesti.dev/etch/sys/spelling`](./gfx-sys-native-api.md#sysspelling) | System | Native spell-checking, suggestions, learned words (macOS; no-op elsewhere). ([Shell & Desktop](../guides/platform-and-system/shell-and-desktop.md)) |
| [`ekesti.dev/etch/sys/theme`](./gfx-sys-native-api.md#systheme) | System | OS appearance (light/dark), accent color, high-contrast, reduced-motion, observers. ([Shell & Desktop](../guides/platform-and-system/shell-and-desktop.md)) |
| [`ekesti.dev/etch/sys/transfer`](./gfx-sys-native-api.md#systransfer) | Leaf | Zero-dep DnD & clipboard types (`Data`, `Item`, `Representation`, `Format`, `Operation`, `Offer`). ([Menus & Clipboard](../guides/platform-and-system/menus-dialogs-and-clipboard.md)) |
| [`ekesti.dev/etch/sys/updater`](./gfx-sys-native-api.md#sysupdater) | System | Ed25519-signed auto-updater with VCDIFF deltas, ETag cache, anti-rollback `Sequence`, lazy/atomic swap. ([CLI Reference](../guides/tooling-and-testing/cli-reference.md#etch-keygen)) |
| [`ekesti.dev/etch/i18n`](./gfx-sys-native-api.md#i18n) | Localization | Catalogs, interpolation, CLDR plurals, number/date/relative-time formatting, pseudo-l10n. ([i18n](../guides/platform-and-system/i18n-and-localization.md)) |

### OS Escape Hatches (`native/*`)

| Package | Tier | Summary |
| :--- | :--- | :--- |
| [`ekesti.dev/etch/native/macos`](./gfx-sys-native-api.md#nativemacos) | Native · macOS | `Dock`, `ActivationPolicy`, macOS `Vibrancy*` & Liquid Glass, Metal/IOSurface interop (stubs elsewhere). ([Native Platform](../guides/platform-and-system/native-platform.md)) |
| [`ekesti.dev/etch/native/windows`](./gfx-sys-native-api.md#nativewindows) | Native · Windows | DWM Mica/Acrylic/Tabbed `Vibrancy*`, `JumpList`, `SetThumbBar` (stubs elsewhere). ([Native Platform](../guides/platform-and-system/native-platform.md)) |
| [`ekesti.dev/etch/native/linux`](./gfx-sys-native-api.md#nativelinux) | Native · Linux | `VulkanHandles` (`VulkanContext`), `SupportsDMABuf`, `WithVulkanQueue` (stubs elsewhere). ([Native Platform](../guides/platform-and-system/native-platform.md)) |

### Developer CLI (`cmd/*`)

| Package | Tier | Summary |
| :--- | :--- | :--- |
| `ekesti.dev/etch/cmd/etch` | CLI | `etch` (`dev`, `ctl`, `trace`, `build`, `shaders`, `icon`, `sign`, `notarize`, `package`, `keygen`, `release`, `i18n`, `version`, `completion`). ([CLI Reference](../guides/tooling-and-testing/cli-reference.md)) |

---

## Enforced Boundary Rules

| Package / Tier | Allowed Module Imports | Forbidden Imports |
| :--- | :--- | :--- |
| `gfx/geom`, `sys/transfer` | None (pure stdlib) | Any `ekesti.dev/etch/*` |
| `gfx/*` (`gpu`, `svg`, `text`) | `gfx/*`, `internal/gfx/*` | `etch`, `ui`, `kit`, `motion`, `sys`, `native`, `i18n`, `internal/rt`, `internal/gpu`, `internal/os` |
| `motion` | `gfx/geom`, `sys/input` | Everything else |
| `sys/input` | `gfx/geom`, `sys/transfer`, `internal/os/input` | Everything else |
| `sys/*` (other) | `gfx/*`, `sys/*`, `etch` (`dialog`/`menu`/`shell`), non-OS internal helpers | `ui`, `kit`, `native`, `internal/rt`, `internal/gpu`, `internal/os/{darwin,windows,linux,mock}` |
| `i18n` | `sys/*`, `internal/i18nicu`, `internal/localeutil` | `etch`, `ui`, `kit`, `native`, `internal/rt`, `internal/gpu`, `internal/os/{darwin,windows,linux,mock}` |
| Root `etch` | `gfx/*`, `sys/*`, `internal/rt`, `internal/os/{bootstrap,content,driver,host}`, `internal/devhost/{client,devparam}` | `ui`, `kit`, `native`, `examples`, `internal/gpu`, `internal/os/{darwin,windows,linux,mock}` |
| `ui` | `etch`, `gfx/*`, `motion`, `sys/*`, `i18n`, whitelisted bridges (`internal/{gfx,rt,probe,uibridge}/*`, `internal/os/{input,host}`) | `kit/*`, `native/*`, `internal/gpu/*`, `internal/os/{darwin,windows,linux,mock}`, `internal/devhost/*`, `cmd/*` |
| `ui/uitest` | Same as `ui` (excl. `cmd/*`) | `kit/*`, `native/*`, `cmd/*` |
| `kit/*` | Public packages only (`ui`, `motion`, `gfx/*`, `sys/*`, `i18n`, `kit/*`) | Any `internal/*`, `ui/uitest`, root `etch` |
| `native/*` | `etch` (`macos`/`windows`), `gfx/*`, `sys/*` | `ui`, `kit`, `internal/rt`, `internal/os/{darwin,windows,linux,mock}` |
| `examples/*` | Public cross-platform APIs only | Any `internal/*`, `native/*`, `ui/uitest` |

::callout
+++
type = "tip"
title = "Why kit/* cannot import internal/*"
+++
Every `kit/*` widget runs strictly on the same public `ui`, `motion`, `gfx/*`, and `sys/*` APIs your app uses — custom components you build get identical performance, virtualization, and WAI-ARIA fidelity.
::

## See Also

- [Overview & Conventions](./index.md) · [Core & UI API](./etch-and-ui-api.md) · [Motion & UITest API](./motion-and-testing-api.md) · [L3 Kit API](./kit-api.md) · [Graphics, Sys, Native & i18n API](./gfx-sys-native-api.md)
