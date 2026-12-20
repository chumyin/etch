+++
title = "L3 Kit Overview"
nav_title = "L3 Kit Overview"
description = "Pure headless, accessible UI primitives across seven kit/* packages — full WAI-ARIA behavior, roving focus, typeahead, IME, and virtualization with zero style lock-in."
badge = "L3 Kit"
+++

# L3 Kit Overview

`ekesti.dev/etch/kit/*` provides seven optional, unstyled, accessible widget packages :badge[Zero internal/*]{variant="tip"} :badge[Headless]{variant="accent"} :badge[WAI-ARIA]{variant="info"}. Every widget imports strictly public `ui`, `gfx`, and `sys` APIs — imposing **zero themes, colors, or fonts**.

```go [imports.go]
import (
	"ekesti.dev/etch/kit/control"
	"ekesti.dev/etch/ui"
)
```

## Public-API-Only L3 Boundary

`kit/*` handles WAI-ARIA roles/states, relationships (`Controls`, `DescribedBy`, `ErrorMessage`), live regions (`c.Announce`, `c.Alert`), roving tabindex, buffered typeahead, UTF-16 IME, safe-triangle submenu hover intent, focus restoration, and [`ui.ForN`](../core/layout.md) virtualization. Your design system owns 100% of spacing, typography, color, motion, and child layout.

::blueprint
+++
label = "L3 Kit dependency boundary: the app's design system builds on kit/* packages, which share kit/focus and import strictly public ui, gfx, and sys APIs with zero internal/* imports."
grid = [56, 15.8]
parts = [
  { id = "ds", at = [1, 5.5], size = [10, 4.4], label = "Design System", note = "100% visual craft", fill = "solid" },
  { id = "l3", kind = "region", at = [14, 1.2], size = [24.5, 13.2], label = "L3 Headless Kit (zero internal/*)", accent = true },
  { id = "shared", at = [15.5, 2.7], size = [21.5, 3], label = "control · collection · nav · overlay", note = "WAI-ARIA + state" },
  { id = "focus", at = [15.5, 6.7], size = [21.5, 2.7], label = "kit/focus", note = "roving · selection · typeahead", accent = true },
  { id = "direct", at = [15.5, 10.4], size = [21.5, 2.8], label = "edit · pane", note = "IME · scroll · splitters", fill = "dots" },
  { id = "pub", kind = "region", at = [41.5, 2.2], size = [13.5, 11.2], label = "Public APIs only" },
  { id = "ui", at = [43, 3.8], size = [10.5, 2.5], label = "ui", note = "Handle · Scope · Portal" },
  { id = "gfx", at = [43, 7], size = [10.5, 2.5], label = "gfx", note = "text · canvas" },
  { id = "sys", at = [43, 10.2], size = [10.5, 2.5], label = "sys", note = "input · clipboard" },
]
wires = [
  { from = "ds.e", to = "shared.w", style = "signal" },
  { from = "ds.e", to = "direct.w" },
  { from = "shared.s", to = "focus.n" },
  { from = "focus.e", to = "ui.w", style = "signal" },
  { from = "direct.e", to = "gfx.w" },
  { from = "direct.e", to = "sys.w" },
]
+++
::

## The Seven `kit/*` Packages

| Package | Primitives | Guide |
| --- | --- | --- |
| `kit/focus` | `RovingController`, `Typeahead`, `SelectionModel[T]`, `DismissReason`, `HoverDelayGroup` | [Overlays & Focus](./kit-overlays-and-focus.md) |
| `kit/control` | `Button`, `ToggleButton`, `Link`, `Checkbox`, `Toggle`, `Switch`, `CheckboxGroup`, `RadioGroup`, `Slider`, `RangeSlider`, `Progress`, `Meter`, `Disclosure`, `Accordion`, `FormField`, `ColorPicker` | [Controls & Edit](./kit-controls-and-edit.md) |
| `kit/edit` | `TextBuffer`, `TextInput`, `TextArea`, `NumberInput` | [Controls & Edit](./kit-controls-and-edit.md) |
| `kit/collection` | `Listbox`, `Select`, `Combobox`, `Table` (`GridMode`), `TreeView` | [Collections & Nav](./kit-collections-and-nav.md) |
| `kit/nav` | `Tabs`, `Segmented`, `Breadcrumb`, `Toolbar` | [Collections & Nav](./kit-collections-and-nav.md) |
| `kit/overlay` | `Dialog`, `AlertDialog`, `Sheet`, `Popover`, `Tooltip`, `Menu`, `ContextMenu`, `MenuBar`, `MenuFlyout`, `ToastStore`, `Toaster` | [Overlays & Focus](./kit-overlays-and-focus.md) |
| `kit/pane` | `ScrollArea` (`ScrollbarStyle`, `ScrollbarParts`), `SplitPane` (`SashState`) | [Scroll, Pan & Panes](./scroll-and-pan.md) |

## Four Composition Patterns

:::tabs{label="Composition patterns"}
::tab{label="1. Direct Handle" value="handle" badge="Simple"}
`Button`, `Link`, `Progress`, `Meter`, `Breadcrumb`, `Toolbar`, `TextInput`, `TextArea` allocate their root node first (preserving enclosing `ui.Key`) and return a pre-wired `ui.Handle`.

```go [primary_button.go]
func PrimaryButton(c *ui.Ctx, label string, onClick func()) ui.Handle {
	return control.Button(c, onClick, control.ButtonOpts{Label: label}).
		PadXY(14, 8).
		Radius(6).
		Bg(ui.Hex(0x2563EB)).
		Interactive(ui.Interactive{
			Hover:  ui.Style{}.Bg(ui.Hex(0x1D4ED8)),
			Spring: ui.SpringSnappy(),
		}).
		Body(func() {
			ui.Text(c, label, ui.TextStyle{Size: 13, Weight: 500}).Fg(ui.Hex(0xFFFFFF))
		})
}
```
::
::tab{label="2. Isolated Callback" value="callback" badge="Scoped"}
`Toggle`, `Switch`, `Checkbox`, `ToggleButton`, `RadioGroup`, `CheckboxGroup`, `Listbox`, `TreeView` wrap state reads in an inner `ui.Scope` and pass `(c, h, state)` so toggles and focus moves never rebuild the parent scope.
::
::tab{label="3. Lazy *Parts Slots" value="parts" badge="Multi-part"}
`Slider`, `RangeSlider`, `ColorPicker`, `FormField`, `NumberInput`, `Segmented` pass a `*Parts` struct with `Root` plus idempotent slot builders. Slots are created only where and when you call them — omitted slots are never allocated.

```go [volume_slider.go]
control.Slider(c, vol, func(c *ui.Ctx, p control.SliderParts) {
	p.Root.Size(ui.Px(220), ui.Px(24)).Cross(ui.AlignCenter).Body(func() {
		p.Track().W(ui.Fill).H(ui.Px(4)).Radius(2).Bg(ui.Hex(0x334155)).Body(func() {
			ui.Box(c).Size(ui.Pct(p.Fraction), ui.Fill).Radius(2).Bg(ui.Hex(0x3B82F6))
			p.Thumb().Float().Pos(0, -6).Size(ui.Px(16), ui.Px(16)).Radius(8).Bg(ui.Hex(0xF8FAFC))
		})
	})
}, control.SliderOpts{Label: "Volume", Min: 0, Max: 100})
```
::
::tab{label="4. Attach* Decorators" value="attach" badge="Overlays"}
`AttachPopover`, `AttachTooltip`, `AttachContextMenu` wire overlay triggers onto an existing `ui.Handle` in the same build pass, keeping handlers in the caller's scope so open/close rebuilds never duplicate trigger listeners.
::
:::

### Lazy `*Parts` Slot Composition

::blueprint
+++
label = "Lazy *Parts slot composition for control.Slider: p.Root owns layout; caller invokes p.Track() and nests a fill Box plus p.Thumb() inside it. Any omitted slot is never allocated."
grid = [56, 13.8]
parts = [
  { id = "fn", at = [0.5, 4.4], size = [13.5, 4], label = "control.Slider", note = "wires drag + RoleSlider", accent = true },
  { id = "root", kind = "region", at = [17.5, 1.2], size = [26.5, 11.2], label = "p.Root (caller-styled container)" },
  { id = "track", kind = "region", at = [19.5, 3.2], size = [22.5, 5.4], label = "p.Track() — created when called" },
  { id = "fill", at = [21, 4.7], size = [10, 2.7], label = "fill Box", note = "Pct(p.Fraction)", fill = "dots" },
  { id = "thumb", at = [32.2, 4.7], size = [8.5, 2.7], label = "p.Thumb()", note = "drag handle", accent = true },
  { id = "omit", kind = "region", at = [19.5, 9.6], size = [22.5, 2], label = "omitted optional slot → 0 nodes allocated" },
  { id = "at", at = [46.5, 4.4], size = [9, 4], label = "AT / Pointer", note = "linked via refs", fill = "solid" },
]
wires = [
  { from = "fn.e", to = "root.w", label = "parts", style = "signal" },
  { from = "track.e", to = "at.w", style = "dashed" },
]
+++
::

## Scope Isolation & Performance

Every stateful `kit/*` widget isolates its dynamic reads inside [`ui.Scope`](../core/views-scopes-and-state.md) or `ui.Memo`:

- Typing in `edit.TextInput` / `TextArea`, toggling `control.Switch`, dragging `control.Slider`, or hovering `overlay.Menu` stays local to that widget.
- `collection.Table` uses per-column `ui.State[float32]` signals so column resizing updates only that column.
- `overlay.Toaster` arms one `c.WakeAfter` deadline for the earliest expiring toast — zero polling.
- `nav.Segmented` animates its indicator pill via L1 [`ui.Spring`](./motion.md) + `h.Bind().TranslateX`/`TranslateY`/`Width`/`Height` with zero rebuilds.

## Generic `[T any]` Identity (`ItemKey` & `RowKey`)

- **Comparable `T`** (`string`, `int`, enums, comparable structs): works automatically with stack-allocated `==` and zero per-item allocations.
- **Non-comparable `T`** (slices, maps, funcs, interfaces): provide :hl[`ItemKey func(T) string`]{color="amber" variant="soft"} (or `RowKey` on `TableOpts`, or `focus.NewKeyedSelectionModel` / `SetKey`). Comparability is checked once per controller and panics immediately with the exact option name if missing.

::callout
+++
type = "tip"
title = "Mutable item structs"
+++
Provide `ItemKey` / `RowKey` even for comparable structs if fields like `Count` or `Unread` mutate, so selection and expansion track logical identity across sorts and filters.
::

## Shared Keyboard & Accessibility Model (`kit/focus`)

| Symbol | Signature | Behavior |
| --- | --- | --- |
| `RovingController` | `focus.RovingController` | Keeps one item at `TabIndex(0)` and siblings at `-1`; handles arrows (RTL-aware), :kbd[Home], :kbd[End], :kbd[PageUp], :kbd[PageDown] |
| `BeginVirtual` | `BeginVirtual(count, isDisabled)` | Virtualized `O(1)`-memory roving mode for `Listbox`, `Select`, `TreeView` via bounded `refMountSlot` maps |
| `Typeahead` | `focus.Typeahead` | Printable prefix buffer (`500ms` default reset) with repeated-letter cycling |
| `DismissReason` | `type DismissReason = ui.DismissReason` | Unified close reason (`Programmatic`, `Escape`, `Outside`, `Selection`, `Blur`) + `OnBeforeDismiss` veto |
| `HoverDelayGroup` | `focus.HoverDelayGroup` | Virtual-clock warmup/cooldown (`400ms` open / `300ms` `SkipDelay`) for toolbar tooltip groups |

## See Also

- [Controls & Text Editing](./kit-controls-and-edit.md) — `kit/control` & `kit/edit`
- [Collections & Navigation](./kit-collections-and-nav.md) — `kit/collection` & `kit/nav`
- [Overlays & Focus Primitives](./kit-overlays-and-focus.md) — `kit/overlay` & `kit/focus`
- [Scroll, Pan, Sticky & Panes](./scroll-and-pan.md) — `kit/pane`
- [Kit API Reference](../../reference/kit-api.md) · [Package Import DAG](../../reference/packages.md)
