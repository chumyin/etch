+++
title = "L3 Kit Overview"
nav_title = "L3 Kit Overview"
description = "Pure headless, accessible UI primitives across seven kit/* packages — full WAI-ARIA behavior, roving focus, typeahead, IME, and virtualization with zero style lock-in."
badge = "L3 Kit"
+++

# L3 Kit Overview

Etch's **L3 Kit** (`github.com/ekesti/etch/kit/*`) is an optional collection of **pure headless, accessible UI primitives** organized into seven focused packages :badge[Zero internal/*]{variant="tip"} :badge[Headless]{variant="accent"} :badge[WAI-ARIA]{variant="info"}. Every `kit/*` widget is built strictly on Etch's public `ui`, `gfx`, and `sys` APIs — importing **zero `internal/*` packages** and imposing **zero visual themes, colors, or fonts**.

```go [imports.go]
// Imports used on this page
import (
	"github.com/ekesti/etch/kit/control"
	"github.com/ekesti/etch/ui"
)
```

## Philosophy: Behavior & Accessibility Without Style Lock-In

Building production-grade desktop controls from scratch requires solving dozens of subtle interaction and accessibility problems:

- WAI-ARIA roles, states (`AccessChecked`, `AccessExpanded`, `AccessSelected`, `AccessInvalid`, `AccessDisabled`, `AccessMultiselectable`), relationships (`Controls`, `DescribedBy`, `ErrorMessage`), and live-region announcements (`c.Announce`, `c.Alert`)
- Roving `TabIndex` focus groups with arrow, :kbd[Home], :kbd[End], :kbd[PageUp], and :kbd[PageDown] navigation and RTL awareness
- Buffered WAI-ARIA typeahead with repeated-character cycling
- UTF-16 IME composition, grapheme/word boundaries, undo/redo coalescing, and platform-native editing shortcuts (macOS Cmd/Option/Emacs vs Windows/Linux Ctrl)
- Safe-triangle hover intent for nested submenus, outside-click dismissal with trigger click suppression, and focus restoration on modal close
- Pull-based [`ui.Viewport`](../core/layout.md) virtualization with bounded mounted-ref tracking

L3 Kit encapsulates all of that behavior so your design system owns **100% of the visual craft** (spacing, typography, radii, shadows, materials, shaders, animations, and custom child layouts).

```mermaid
flowchart TD
    DS["Your Design System (Visual Craft & Layout)"]
    DS --> CTRL["kit/control"]
    DS --> EDIT["kit/edit"]
    DS --> COLL["kit/collection"]
    DS --> NAV["kit/nav"]
    DS --> OVR["kit/overlay"]
    DS --> PANE["kit/pane"]
    CTRL --> FOCUS["kit/focus (Roving, Selection, Typeahead, HoverDelay)"]
    COLL --> FOCUS
    NAV --> FOCUS
    OVR --> FOCUS
    EDIT --> OVR
    FOCUS --> PUB["Public L0–L2 APIs (ui, gfx, sys — zero internal/*)"]
    EDIT --> PUB
    PANE --> PUB
```

## The Seven `kit/*` Packages

| Package | Primitives | Guide |
| --- | --- | --- |
| `kit/focus` | `RovingController`, `Typeahead`, `SelectionModel[T]`, `DismissReason`, `HoverDelayGroup` | [Overlays & Focus Primitives](./kit-overlays-and-focus.md) |
| `kit/control` | `Button`, `ToggleButton`, `Link`, `Checkbox`, `Toggle`, `Switch`, `CheckboxGroup`, `RadioGroup`, `Slider`, `RangeSlider`, `Progress`, `Meter`, `Disclosure`, `Accordion`, `FormField`, `ColorPicker` | [Controls & Text Editing](./kit-controls-and-edit.md) |
| `kit/edit` | `TextBuffer`, `TextInput`, `TextArea`, `NumberInput` | [Controls & Text Editing](./kit-controls-and-edit.md) |
| `kit/collection` | `Listbox`, `Select`, `Combobox`, `Table` (and interactive `GridMode`), `TreeView` | [Collections & Navigation](./kit-collections-and-nav.md) |
| `kit/nav` | `Tabs`, `Segmented`, `Breadcrumb`, `Toolbar` | [Collections & Navigation](./kit-collections-and-nav.md) |
| `kit/overlay` | `Dialog`, `AlertDialog`, `Sheet`, `Popover` (`AttachPopover`), `Tooltip` (`AttachTooltip`, `ProvideTooltipGroup`), `Menu`, `ContextMenu` (`AttachContextMenu`, `PopupContextMenu`, `EditMenuItems`), `MenuBar`, OS-backed `MenuFlyout`, `ToastStore` & `Toaster` | [Overlays & Focus Primitives](./kit-overlays-and-focus.md) |
| `kit/pane` | `ScrollArea` (`ScrollbarStyle`, `ScrollbarParts`), `SplitPane` (`SashState`) | [Scroll, Pan, Sticky & Panes](./scroll-and-pan.md) |

## How `kit/*` Integrates with `ui` and Your Design System

Because `kit/*` operates exclusively through public `ui.Handle`, `ui.State`, `ui.Ref`, [`ui.Scope`](../core/views-scopes-and-state.md), and [`ui.Presence`](./presence-and-flip.md) APIs, every widget fits seamlessly into ordinary Go wrapper functions in your app's design system.

### Four Consistent Composition Patterns

:::tabs{label="Composition patterns"}
::tab{label="1. Direct Handle" value="handle" badge="Simple"}
Applies to `Button`, `Link`, `Progress`, `Meter`, `Breadcrumb`, `Toolbar`, `TextInput`, and `TextArea`.

The function allocates its root node first (preserving enclosing `ui.Key` binding) and returns a pre-wired `ui.Handle` that you style directly:

```go [primary_button.go]
func PrimaryButton(c *ui.Ctx, label string, onClick func()) ui.Handle {
	return control.Button(c, onClick, control.ButtonOpts{Label: label}).
		PadXY(14, 8).
		Radius(6).
		Bg(ui.Hex(0x2563EB)).
		Interactive(ui.Style{}.Bg(ui.Hex(0x1D4ED8)), ui.SpringSnappy()).
		Body(func() {
			ui.Text(c, label, ui.TextStyle{Size: 13, Weight: 500}).Fg(ui.Hex(0xFFFFFF))
		})
}
```
::
::tab{label="2. Isolated Render Callback" value="callback" badge="Scoped"}
Applies to `Toggle`, `Switch`, `Checkbox`, `ToggleButton`, `RadioGroup`, `CheckboxGroup`, `Listbox`, and `TreeView`.

The widget wraps its state subscriptions in an inner `ui.Scope` and passes you the pre-wired item `ui.Handle` and live state snapshot (`on bool`, `RadioItemState`, `ListboxItemState`, `TreeNodeState`) so toggling a switch or moving focus **never rebuilds the parent scope**.
::
::tab{label="3. Lazy *Parts Slots" value="parts" badge="Multi-part"}
Applies to `Slider`, `RangeSlider`, `ColorPicker`, `FormField`, `NumberInput`, and `Segmented`.

Multi-part controls pass a `*Parts` struct containing `Root` plus idempotent slot constructor functions (for example `parts.Track()`, `parts.Thumb()`, `parts.Label()`, `parts.Indicator()`). Each builder creates its node **where and when you call it**, so **you own the exact child nesting and order** — and any slot you omit is never allocated at all.

```go [volume_slider.go]
control.Slider(c, vol, func(c *ui.Ctx, p control.SliderParts) {
	p.Root.Size(ui.Px(220), ui.Px(24)).Cross(ui.AlignCenter).Body(func() {
		p.Track().W(ui.Fill).H(ui.Px(4)).Radius(2).Bg(ui.Hex(0x334155)).Body(func() {
			// Active fill bar + Thumb nested inside Track
			ui.Box(c).Size(ui.Pct(p.Fraction), ui.Fill).Radius(2).Bg(ui.Hex(0x3B82F6))
			p.Thumb().Float().Pos(0, -6).Size(ui.Px(16), ui.Px(16)).Radius(8).Bg(ui.Hex(0xF8FAFC))
		})
	})
}, control.SliderOpts{Label: "Volume", Min: 0, Max: 100})
```
::
::tab{label="4. Attach* Decorators" value="attach" badge="Overlays"}
Applies to `AttachPopover`, `AttachTooltip`, and `AttachContextMenu`.

Attach overlay triggers directly onto an already-created `ui.Handle` (such as a `control.Button` or custom toolbar icon) in the same build pass, registering handlers in the caller's scope so overlay open/close rebuilds never duplicate handlers on the trigger node.
::
:::

## Scope Isolation & Performance Architecture

Every stateful `kit/*` widget wraps its dynamic reads (`state.Get(c)`, `sel.Version(c)`, `focusedIdx.Get(c)`) inside **`ui.Scope`** (or `ui.Memo`):

- Typing in `edit.TextInput` or `edit.TextArea` rebuilds only the text field's inner scope — never the parent form or window.
- Toggling `control.Switch`, dragging `control.Slider`, or hovering a `kit/overlay.Menu` item stays localized to that widget's boundary.
- `kit/collection.Table` uses per-column `ui.State[float32]` signals so dragging a column resize handle updates only that column's header and visible cells without rebuilding the rest of the table.
- `kit/overlay.Toaster` schedules a single keyed `ui.After` deadline for the earliest expiring toast — **zero 60 Hz polling wakeups**.
- `kit/nav.Segmented` drives its sliding selection pill via L1 [`ui.Spring`](./motion.md) + `BindTranslate` / `BindSize` channels for zero-rebuild 120 Hz glides.

## Generic `[T any]` Identity Rules (`ItemKey` & `RowKey`)

Generic controls across `kit/focus`, `kit/control`, `kit/nav`, and `kit/collection` accept **any item type `T`**:

- **Comparable `T`** (e.g. `string`, `int`, enums, structs containing only comparable fields): works out of the box with zero extra configuration, using stack-allocated value equality (`==`) with zero per-item allocations.
- **Non-comparable `T`** (e.g. structs holding slices, maps, or funcs, or interface types): supply a stable string identity function via **`ItemKey func(T) string`** (or **`RowKey func(T) string`** on `TableOpts`, or `focus.NewKeyedSelectionModel` / `SetKey`).
- **Fail-fast safety**: Comparability is checked **once per controller** (never per item per frame). Using a non-comparable `T` without providing `ItemKey`/`RowKey` panics immediately with a descriptive message naming the exact option to set.

::callout
+++
type = "tip"
title = "Supply ItemKey / RowKey for mutable item structs"
+++
Even when `T` is comparable, providing `ItemKey` or `RowKey` is good practice whenever items carry mutable fields (such as a `Count` or `Unread` badge) so selection and expansion track the logical ID across updates, sorting, and filtering.
::

## Focus & Keyboard Architecture

All composite widgets in `kit/*` share the same WAI-ARIA keyboard model powered by `kit/focus`:

| Mechanism | Role in L3 Kit |
| --- | --- |
| **Roving `TabIndex`** (`focus.RovingController`) | Exactly one item in a composite widget (`RadioGroup`, `Tabs`, `Segmented`, `Toolbar`, `Listbox`, `TreeView`, `Menu`, `MenuBar`, `Accordion`) has `TabIndex(0)`; all siblings have `TabIndex(-1)`. :kbd[Tab] enters and leaves the group in a single stop while arrow keys, :kbd[Home], :kbd[End], and :kbd[PageUp] / :kbd[PageDown] move within it (skipping disabled items and respecting `RTL`). |
| **Virtualization-aware roving** (`BeginVirtual`) | Virtualized `Listbox`, `Select`, and `TreeView` avoid `O(N)` ref registration by switching `RovingController` to `BeginVirtual(count, isDisabled)`, scrolling off-screen targets into view, and focusing them as soon as their row mounts via bounded `refMountSlot` maps. |
| **Buffered Typeahead** (`focus.Typeahead`) | Printable keystrokes build a prefix buffer (default `500ms` reset) to jump focus to matching items; repeating the same letter cycles through items starting with that letter. |
| **Unified `DismissReason`** | All transient overlays (`Dialog`, `Popover`, `Menu`, `ContextMenu`, `Select`, `Combobox`) report why they closed (`DismissProgrammatic`, `DismissEscape`, `DismissOutside`, `DismissSelection`, `DismissBlur`) and support `OnBeforeDismiss` veto hooks. |
| **Shared Hover Cooldown** (`focus.HoverDelayGroup`) | `overlay.ProvideTooltipGroup` coordinates warmup/cooldown windows on the virtual clock (zero goroutines) so hovering across toolbar icons opens the first tooltip after `400ms` and subsequent tooltips instantaneously within the `300ms` `SkipDelay` window. |

## Explore the L3 Kit Guides

:::cards{cols=2}
::card{title="Controls & Text Editing" href="/guides/motion-and-kit/kit-controls-and-edit" badge="kit/control · kit/edit" description="Buttons, toggles, radios, sliders, disclosures, accordions, form fields, color pickers, and full UTF-16 IME text & numeric editing."}
::
::card{title="Collections & Navigation" href="/guides/motion-and-kit/kit-collections-and-nav" badge="kit/collection · kit/nav" description="Virtualized Listbox, Select, Combobox, sortable/resizable Table & GridMode, TreeView, Tabs, spring Segmented, Breadcrumb, and Toolbar."}
::
::card{title="Overlays & Focus Primitives" href="/guides/motion-and-kit/kit-overlays-and-focus" badge="kit/overlay · kit/focus" description="Dialogs, Sheets, Popovers, Tooltip groups, Menus with OS-backed Flyout windows, Toasts, RovingController, SelectionModel, and Typeahead."}
::
::card{title="Scroll, Pan, Sticky & Panes" href="/guides/motion-and-kit/scroll-and-pan" badge="kit/pane" description="GPU scroll containers, pan gestures, sticky headers, ScrollArea custom scrollbars, and SplitPane resizable sashes."}
::
:::

## See Also

- [Views, Scopes & State](../core/views-scopes-and-state.md) — `ui.Scope`, `ui.Memo`, `ui.Use`, `ui.State`, and `ui.Ref`
- [Kit API Reference](../../reference/kit-api.md) — Full exported symbol reference for all 7 `kit/*` packages
- [Package Map & Semantic-Tier Import DAG](../../reference/packages.md) — Why `kit/*` imports only public APIs
