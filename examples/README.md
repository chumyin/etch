## Etch Examples

Thirteen examples demonstrating Etch's public APIs, ordered from minimal single-counter apps to a multi-window desktop workspace. Every example uses public packages only (zero `internal/` imports) and ships with headless tests under `ui/uitest`.

### Quick Start

Run any runnable example (`package main`):

```sh
go run ./examples/<name>
```

Run the full example test suite:

```sh
go test ./examples/...
```

Regenerate AOT-compiled WGSL shaders for `shader-studio`:

```sh
go tool etch shaders ./examples/shader-studio
```

> **Note:** `examples/showcase` is an importable library package (`package showcase`) rather than a standalone binary, so it is exercised via `go test ./examples/showcase` and `go build ./examples/...`.

### State & Architecture (MV)

Etch favors a SwiftUI-style **Model + View** shape over dedicated ViewModels:

- **Root-local state** (`hello`, `counter-todo`, `layout-gallery`): `func Root(c *ui.Ctx)` owns reactive state directly with `ui.UseState`, `ui.Use[ui.ScrollState](c)`, and `state.Set(...)` — no wrapper `Model` struct needed.
- **Shared domain state / injectable services** (`showcase` through `workspace-app`): keep a plain `Model` struct when holding multi-field app state, lifecycle resources, or test hooks, and pin default creation with `ui.Use[Model](c, func(dst *Model) { *dst = *NewModel() })` rather than `if m == nil { m = NewModel() }` (which would reset state on every rebuild).

### Index (Simple to Complex)

| # | Example | Run | Summary |
|---:|---|---|---|
| 1 | [`hello`](./hello) | `go run ./examples/hello` | Minimal greeting and counter with light/dark-aware colors. |
| 2 | [`counter-todo`](./counter-todo) | `go run ./examples/counter-todo` | Stateful todo list with keyed `ui.For`, inline add, filters, toggle, delete, and bounded scrolling. |
| 3 | [`layout-gallery`](./layout-gallery) | `go run ./examples/layout-gallery` | Flex, `ZStack`, `Wrap`, min/max bounds, borders, shadows, gradients, clipping, nested scroll, and responsive breakpoints. |
| 4 | [`showcase`](./showcase) | library (`go test ./examples/showcase`) | Compact multi-tab library demo combining controls, `ui.ForN`, `ui.SVG`, and a popover. |
| 5 | [`controls-forms`](./controls-forms) | `go run ./examples/controls-forms` | Comprehensive form controls, validation errors, tab focus, `SelectionModel`, and window shortcuts. |
| 6 | [`overlays-nav`](./overlays-nav) | `go run ./examples/overlays-nav` | Tabs, breadcrumbs, segmented control, toolbar, split panes, menu bar, tooltips, popover, context menu, dialogs, sheet, toasts, and anchored flyouts. |
| 7 | [`dnd-clipboard`](./dnd-clipboard) | `go run ./examples/dnd-clipboard` | Internal Kanban drag-and-drop, external file drop, `OnPan` gesture pad, selectable text copy hooks, `sys/clipboard`, and cursor gallery. |
| 8 | [`motion-physics`](./motion-physics) | `go run ./examples/motion-physics` | Spring presets, live stiffness/damping tuner, easing tracks, continuous `h.Bind()` + L1 `Border` `ui.Mix` animations, `ui.Presence`, staggered transitions, and `ReduceMotion`. |
| 9 | [`canvas-svg`](./canvas-svg) | `go run ./examples/canvas-svg` | Immediate-mode `ui.Canvas` gradients/paths/text/charts, freehand drawing pad with pointer capture, `gfx/svg` tinting, and procedural `ui.Image` uploads. |
| 10 | [`shader-studio`](./shader-studio) | `go run ./examples/shader-studio` | AOT-compiled `aurora.etch.wgsl` shader with CPU software fallback, L1 `UniformChannels` bindings, pointer/mode/slider uniforms, `ui.Shader`, and `Canvas.DrawShader`. |
| 11 | [`system-desktop`](./system-desktop) | `go run ./examples/system-desktop` | Desktop integration: theme override, live `i18n`/locale switching, paths, guarded dialogs/shell/spelling, native menus, screen/window controls, and signed mock updater. |
| 12 | [`virtual-table`](./virtual-table) | `go run ./examples/virtual-table` | Virtualized 50,000-row table with pinned header, sorting, search/level filtering, keyboard and `Shift` range selection, detail drawer, and CSV export. |
| 13 | [`workspace-app`](./workspace-app) | `go run ./examples/workspace-app` | 3-column split-pane notes workspace with tree explorer, tabs, `Cmd/Ctrl+K` command palette, editor/preview, sparkline, overlays, `sys/theme`, `i18n`, and a secondary Preferences window. |

### Feature Coverage Matrix

| Example | Core `ui` / Layout | `kit/control` & `kit/edit` | `kit/nav`, `kit/pane`, `kit/overlay`, `kit/collection` | `motion` | `gfx/*` (Canvas, SVG, Shader) | `sys/*` & `i18n` |
|---|---|---|---|---|---|---|
| `hello` | `Scope`, `Col`, `State`, light/dark `Env` | `Button` | — | — | — | — |
| `counter-todo` | Keyed `ui.For`, `RichText`, `.Scroll` | `Button`, `TextInput` | — | — | — | `sys/input` (tests) |
| `layout-gallery` | `Row`, `Col`, `ZStack`, `Wrap`, `Flex`, `OnLayout`, gradients, shadows, clipping, nested scroll | — | — | — | `gfx/geom` | — |
| `showcase` | `ForN`, `SVG` | `Button`, `Toggle`, `Slider`, `TextInput` | `Tabs`, `Popover` | `ui.Spring` | `gfx/svg` | `sys/input` (tests) |
| `controls-forms` | Focus rings, `OnWindowShortcut` | `Button`, `ToggleButton`, `Link`, `Checkbox`, `CheckboxGroup`, `Switch`/`Toggle`, `RadioGroup`, `Slider`, `RangeSlider`, `Progress`, `Meter`, `FormField`, `Disclosure`, `ColorPicker`, `TextInput`, `NumberInput`, `TextArea` | `Select`, `Combobox`, `kit/focus` (`SelectionModel`) | — | `gfx/geom` | `sys/input` |
| `overlays-nav` | Anchored `OpenFlyout` | `Button`, `Toggle` | `Tabs`, `Breadcrumb`, `Segmented`, `Toolbar`, `SplitPane`, `ScrollArea`, `MenuBar`, `Tooltip`, `Popover`, `ContextMenu`, `Dialog`, `AlertDialog`, `Sheet`, `Toaster` | — | `gfx/geom` | `sys/input` |
| `dnd-clipboard` | `DragSource`, `DropTarget`, `FileDrop`, `OnPan`, `Selectable` | `Button`, `TextInput` | — | — | — | `sys/clipboard`, `sys/transfer`, `sys/input` |
| `motion-physics` | `Presence`, `h.Bind()` (`TranslateX/Y`, `Scale`, `Rotate`, `Opacity`), L1 `Border` `ui.Mix`, `ReduceMotion` | `Button`, `Slider` | — | `SpringSnappy`/`Gentle`/`Bouncy`/`Critical`, custom `SpringSpec`, `Ease*`, `TransitionSpec` | — | `sys/input` (tests) |
| `canvas-svg` | `Canvas`, pointer capture, `Resources().UploadImage` | `Button` | — | — | `gfx/geom`, `gfx/gpu`, `gfx/svg`, `gfx/text` | `sys/input` (tests) |
| `shader-studio` | `ui.Shader`, `UniformChannels`, `Canvas.DrawShader`, `c.WakeAfter` | `Button`, `Slider` | — | `ui.Spring` | `gfx/geom`, `gfx/gpu`, WGSL AOT + software fallback | `sys/input` (tests) |
| `system-desktop` | `Window` / `Screen` controls, `TitleBar` insets | `Button`, `TextInput` | `Tabs` | — | `gfx/text` | `i18n`, `sys/theme`, `sys/locale`, `sys/paths`, `sys/dialog`, `sys/menu`, `sys/shell`, `sys/spelling`, `sys/updater` |
| `virtual-table` | Virtualized `ui.For` (50k rows), `Presence`, keyboard navigation | `Button`, `TextInput` | — | — | `gfx/geom`, `gfx/text` | `sys/input` |
| `workspace-app` | `Canvas`, `Presence`, `OnWindowShortcut`, secondary `NewWindow` | `Button`, `TextArea` | `SplitPane`, `Tabs`, `TreeView`, `Dialog`, `Combobox`, `Tooltip`, `ContextMenu`, `Toaster`, `kit/focus` | `SpringGentle` | `gfx/geom`, `gfx/text` | `i18n`, `sys/theme`, `sys/input` |
