+++
title = "Collections & Navigation"
nav_title = "Collections & Nav"
description = "Headless data-display and selection widgets in kit/collection (Listbox, Select, Combobox, Table/GridMode, TreeView) and navigation primitives in kit/nav (Tabs, Segmented, Breadcrumb, Toolbar)."
badge = "L3"
+++

# Collections (`kit/collection`) & Navigation (`kit/nav`)

This guide covers Etch's headless data-display and selection widgets in `github.com/ekesti/etch/kit/collection` (`Listbox`, `Select`, `Combobox`, `Table` / `GridMode`, `TreeView`) and navigation widgets in `github.com/ekesti/etch/kit/nav` (`Tabs`, `Segmented`, `Breadcrumb`, `Toolbar`).

```go [imports.go]
// Imports used on this page
import (
	"github.com/ekesti/etch/kit/collection"
	"github.com/ekesti/etch/kit/control"
	"github.com/ekesti/etch/kit/focus"
	"github.com/ekesti/etch/kit/nav"
	"github.com/ekesti/etch/kit/pane"
	"github.com/ekesti/etch/sys/input"
	"github.com/ekesti/etch/ui"
)
```

## Part 1: `kit/collection`

### Identity (`ItemKey` / `RowKey`) & Pull-Based Virtualization

Two shared foundations power all five `kit/collection` widgets:

1. **Zero-allocation identity (`key.go`)**: Every generic widget accepts `[T any]`. Comparable `T` matches by value (`==`) with zero reflection per frame; non-comparable `T` (or structs with mutable fields) requires **`ItemKey func(T) string`** (or **`RowKey func(T) string`** on `Table`, so row selection survives sorting and filtering).
2. **Pull-based [`ui.Viewport`](../core/layout.md) virtualization & bounded refs (`mount_slot.go`)**: Pass `Scroll *ui.ScrollState` plus a fixed row height (`ItemHeight` on `Listbox`/`Select`/`Combobox`, or `RowHeight` on `Table`/`TreeView`) to enable `O(visible)` rendering over tens or hundreds of thousands of rows. Virtualized widgets track only currently realized row/cell refs in a bounded map using `refMountSlot`, evicting refs immediately on scope unmount so off-screen keyboard focus jumps (`pendingFocusIdx`) scroll smoothly and never leak memory.

### `collection.Listbox[T]`

```go [listbox_sig.go]
func Listbox[T any](
	c *ui.Ctx,
	active *ui.State[T],
	items []T,
	render func(c *ui.Ctx, h ui.Handle, item T, st ListboxItemState),
	opts ...ListboxOpts[T],
) ui.Handle
```

Headless WAI-ARIA `RoleList` + `RoleListItem` supporting single-select, multi-select (`focus.SelectionModel[T]`), roving tabindex, typeahead search, and optional `ui.Viewport` virtualization.

| Option (`ListboxOpts[T]`) | Type | Description |
| --- | --- | --- |
| `Orientation` | `focus.Orientation` | `Vertical` (default `Col`), `Horizontal` (`Row`), or `Both`. |
| `SelectionMode` | `focus.SelectionMode` | `SelectionSingle`, `SelectionMultiple`, or `SelectionNone`. |
| `Selection` | `*focus.SelectionModel[T]` | Optional external selection model (overrides `SelectionMode` with `Selection.Mode()`). |
| `ItemKey` | `func(T) string` | Stable string identity (required for non-comparable `T`; also installed on `Selection`). |
| `Scroll`, `ItemHeight`, `ViewportHeight`, `Overscan` | `*ui.ScrollState`, `float32`, `int` | Setting `Scroll != nil && ItemHeight > 0` (vertical) enables `ui.Viewport` virtualization. |
| `Loop`, `Disabled`, `Invalid` | `bool` | Arrow wrapping and ARIA states. |
| `ItemDisabled`, `ItemLabel`, `ItemTestID` | funcs | Per-item disable state, label (used for ARIA + typeahead), and test ID. |
| `Label`, `Description`, `TestID`, `DescribedBy`, `ErrorMessage` | strings / refs | Listbox accessibility metadata. |
| `TypeaheadReset` | `time.Duration` | Typeahead buffer timeout (default `500ms`). |
| `OnChange func([]T)`, `OnActivate func(T)` | funcs | Selection change callback and double-click / :kbd[Enter] activation callback. |

**`ListboxItemState`**: `{Selected, Focused, Disabled bool; Index, Count int}`.

**Keyboard & Pointer Behavior**:
- :kbd[↑] / :kbd[↓] (or :kbd[←] / :kbd[→]), :kbd[Home], :kbd[End], :kbd[PageUp], :kbd[PageDown] move focus and scroll items into view.
- In `SelectionMultiple`: :kbd[Shift] + Arrow or :kbd[Shift] + Click extends range from anchor; :kbd[⌘] / :kbd[Ctrl] + Click or :kbd[Space] toggles; :kbd[⌘] :kbd[A] / :kbd[Ctrl] :kbd[A] selects all non-disabled items.
- :kbd[Enter] selects and calls `OnActivate`; double-click calls `OnActivate`.
- Typing characters jumps focus via `focus.Typeahead`.

#### Example: Virtualized `collection.Listbox`

```go [virtualized_listbox.go]
active := ui.UseState(c, items[0])
scroll := ui.UseScrollState(c)

collection.Listbox(c, active, items,
	func(c *ui.Ctx, h ui.Handle, item string, st collection.ListboxItemState) {
		bg := ui.Transparent()
		if st.Selected {
			bg = ui.Hex(0x1D4ED8)
		} else if st.Focused {
			bg = ui.RGBA(1, 1, 1, 0.08)
		}
		h.Size(ui.Fill, ui.Px(30)).PadXY(10, 0).Radius(6).Cross(ui.AlignCenter).
			Bg(bg).
			Body(func() {
				ui.Text(c, item, ui.TextStyle{Size: 13})
			})
	},
	collection.ListboxOpts[string]{
		Label:          "Channels",
		Scroll:         scroll,
		ItemHeight:     30,
		ViewportHeight: 240,
		OnActivate:     func(item string) { openChannel(item) },
	},
).W(ui.Px(220)).Radius(8).Bg(ui.Hex(0x0F172A))
```

### `collection.Select[T]`

```go [select_sig.go]
func Select[T any](
	c *ui.Ctx,
	value *ui.State[T],
	items []T,
	renderTrigger func(c *ui.Ctx, p SelectTriggerParts[T]),
	renderOption func(c *ui.Ctx, h ui.Handle, item T, st ListboxItemState),
	opts ...SelectOpts[T],
) ui.Handle
```

Accessible dropdown pairing a `RolePopUpButton` trigger (`HasPopup: PopupListBox`, `AccessExpanded`, `Controls`) with an anchored [`ui.Portal`](../core/flyouts-and-portals.md) listbox popup (supporting `ui.Viewport` virtualization when `Scroll` and `ItemHeight` are supplied, capped by `MaxHeight`).

- **`SelectTriggerParts[T]`**: `{Handle, Value, HasValue, Label, Placeholder, Open, Disabled, ReadOnly, Invalid}`.
- **`SelectPopupParts`**: `{List ui.Handle, Options func(), Count int}` passed to `SelectOpts.RenderPopup` so you can style the popup panel and call `p.List.Body(p.Options)`.
- **`SelectOpts[T]`**: `Placeholder`, `Anchor` (default bottom-start, offset 4, margin 8), `ZOrder`, `Scroll`, `ItemHeight`, `MaxHeight`, `Overscan`, `Disabled`, `ReadOnly`, `Invalid`, `ItemKey`, `ItemDisabled`, `ItemLabel`, `ItemTestID`, `Label`, `Description`, `TestID`, `DescribedBy`, `ErrorMessage`, `TypeaheadReset`, `OnChange func(T)`, `OnDismiss func(focus.DismissReason)`, `RenderPopup`.
- **Keyboard**: When closed, :kbd[↓] / :kbd[Enter] / :kbd[Space] opens focused on current (or first) option; :kbd[↑] opens on last option; typing characters selects the next matching option directly without opening! When open, arrows, :kbd[Home], :kbd[End], :kbd[PageUp], :kbd[PageDown], and typeahead navigate, :kbd[Enter] / :kbd[Space] commits and restores focus to trigger, and :kbd[Esc] dismisses and restores focus. Outside click dismisses without re-triggering if you click the trigger itself.

#### Example: Styled `collection.Select`

```go [region_select.go]
region := ui.UseState(c, "us-east-1")
regions := []string{"us-east-1", "us-west-2", "eu-central-1", "ap-northeast-1"}

collection.Select(c, region, regions,
	func(c *ui.Ctx, p collection.SelectTriggerParts[string]) {
		label := p.Placeholder
		if p.HasValue {
			label = p.Label
		}
		p.Handle.Size(ui.Px(200), ui.Px(32)).PadXY(10, 0).Radius(6).
			Cross(ui.AlignCenter).Justify(ui.AlignSpaceBetween).
			Bg(ui.Hex(0x0F172A)).Border(ui.Stroke(1, ui.Hex(0x334155))).
			Body(func() {
				ui.Text(c, label, ui.TextStyle{Size: 13})
				ui.Text(c, "▾", ui.TextStyle{Size: 11}).Fg(ui.Hex(0x94A3B8))
			})
	},
	func(c *ui.Ctx, h ui.Handle, item string, st collection.ListboxItemState) {
		bg := ui.Transparent()
		if st.Selected {
			bg = ui.Hex(0x1D4ED8)
		} else if st.Focused {
			bg = ui.RGBA(1, 1, 1, 0.08)
		}
		h.W(ui.Fill).PadXY(10, 6).Radius(4).Bg(bg).Body(func() {
			ui.Text(c, item, ui.TextStyle{Size: 13})
		})
	},
	collection.SelectOpts[string]{
		Label:       "Deployment region",
		Placeholder: "Choose region…",
		RenderPopup: func(c *ui.Ctx, p collection.SelectPopupParts) {
			p.List.W(ui.Px(200)).PadAll(4).Radius(8).
				Bg(ui.Hex(0x1E293B)).Border(ui.Stroke(1, ui.Hex(0x334155))).
				Shadow(ui.Shadow{Color: ui.RGBA(0, 0, 0, 0.35), Blur: 14, OffsetY: 6}).
				Body(p.Options)
		},
	},
)
```

### `collection.Combobox[T]`

```go [combobox_sig.go]
func Combobox[T any](
	c *ui.Ctx,
	value *ui.State[T],
	query *ui.State[string],
	items []T,
	renderOption func(c *ui.Ctx, h ui.Handle, item T, st ComboboxItemState),
	opts ...ComboboxOpts[T],
) ui.Handle
```

Filterable autocomplete composing `edit.TextInput` (`RoleComboBox`, `HasPopup: PopupListBox`, `AutoComplete`) with an anchored portal option list (or an inline list when `Inline: true`, ideal for command palettes). Keyboard focus stays in the text input while :kbd[↑] / :kbd[↓] move the highlighted option (`ComboboxItemState{Highlighted, Selected, Disabled, Index, Count}`).

- **Key `ComboboxOpts[T]`**: `Placeholder`, `AutoComplete` (default `AutoCompleteList`), `Anchor`, `ZOrder`, `Scroll`, `ItemHeight`, `MaxHeight`, `Overscan`, `Style`, `Disabled`, `ReadOnly`, `Invalid`, `Inline`, `OpenOnFocus`, `AllowCustomValue`, `ClearOnEscape`, `ItemKey`, `ItemLabel`, `ItemDisabled`, `ItemTestID`, `Filter func(query string, item T) bool` (defaults to case-insensitive substring match), `OnChange func(item T, matched bool)`, `OnInputChange func(string)`, `OnDismiss`, `RenderInput func(*ui.Ctx, ComboboxInputParts)`, `RenderPopup func(*ui.Ctx, ComboboxPopupParts)`.
- **Keyboard**: Typing opens the popup and highlights the first matching enabled item; :kbd[↓] / :kbd[↑] open or wrap highlight (scrolling virtualized lists into view); :kbd[Enter] commits the highlighted option (or calls `OnChange(zero, false)` if `AllowCustomValue`); :kbd[Esc] closes the popup (or clears the query when `ClearOnEscape: true` and already closed).

#### Example: Filterable `collection.Combobox`

```go [city_combobox.go]
city := ui.UseState(c, "")
query := ui.UseState(c, "")
cities := []string{"Berlin", "Boston", "Chicago", "Seattle", "Sydney", "Tokyo"}

collection.Combobox(c, city, query, cities,
	func(c *ui.Ctx, h ui.Handle, item string, st collection.ComboboxItemState) {
		bg := ui.Transparent()
		if st.Highlighted {
			bg = ui.Hex(0x2563EB)
		} else if st.Selected {
			bg = ui.RGBA(1, 1, 1, 0.08)
		}
		h.W(ui.Fill).PadXY(10, 6).Radius(4).Bg(bg).Body(func() {
			ui.Text(c, item, ui.TextStyle{Size: 13})
		})
	},
	collection.ComboboxOpts[string]{
		Label:         "City",
		Placeholder:   "Search cities…",
		Style:         ui.TextStyle{Size: 13},
		OpenOnFocus:   true,
		ClearOnEscape: true,
		RenderPopup: func(c *ui.Ctx, p collection.ComboboxPopupParts) {
			p.List.W(ui.Px(220)).PadAll(4).Radius(8).
				Bg(ui.Hex(0x1E293B)).Border(ui.Stroke(1, ui.Hex(0x334155))).
				Shadow(ui.Shadow{Color: ui.RGBA(0, 0, 0, 0.35), Blur: 14, OffsetY: 6}).
				Body(p.Options)
		},
	},
).Size(ui.Px(220), ui.Px(32)).PadXY(10, 6).Radius(6).
	Bg(ui.Hex(0x0F172A)).Border(ui.Stroke(1, ui.Hex(0x334155)))
```

### `collection.Table[T]` & Interactive `GridMode`

```go [table_sig.go]
func Table[T any](
	c *ui.Ctx,
	rows []T,
	cols []TableColumn,
	state *TableState,
	renderHeader func(c *ui.Ctx, p TableHeaderCellParts),
	renderCell func(c *ui.Ctx, p TableCellParts[T]),
	opts ...TableOpts[T],
) ui.Handle
```

Headless WAI-ARIA `RoleTable` (or `RoleGrid` when `GridMode: true`) with:

- **Sticky header row** (`ui.StickyTop(0)`, ARIA `RowIndex: 1`, `RoleColumnHeader` with `AccessSortAscending`/`AccessSortDescending`)
- **Per-column width signals** so dragging a column resize handle (`RoleSplitter`, pointer capture, or :kbd[←] / :kbd[→] arrow keys for ±10 DIP / :kbd[Shift]: ±25 DIP) updates only that column's header and visible cells without rebuilding the table
- **Keyed row selection** (`TableState.Selection() *focus.SelectionModel[string]`, keyed by `TableOpts.RowKey`, surviving sorting and filtering; supports click, :kbd[Shift] + Click range, :kbd[⌘] / :kbd[Ctrl] + Click toggle, and double-click `OnActivate`)
- **2D Cell Keyboard Navigation (`GridMode: true`)**: Makes every `RoleCell` focusable with :kbd[←] / :kbd[→] / :kbd[↑] / :kbd[↓] / :kbd[Home] / :kbd[End], automatically scrolling virtualized rows into view and focusing newly mounted cells
- **Pull-based virtualization** when `Scroll != nil && RowHeight > 0`

::param-field
+++
name = "TableColumn"
type = 'struct'
+++
`ID`, `Label`, `Width` (default `120`), `MinWidth` (default `32`), `MaxWidth`, `Sortable`, `Resizable`.
::

::param-field
+++
name = "TableState"
type = 'struct'
+++
`NewTableState(cols, mode)`, `Selection()`, `Sort(c) (colID, SortDir)`, `SetSort(colID, dir)`, `ColWidths()`, `Version(c)`, `BumpVersion()`. (`SortDir`: `SortNone`, `SortAsc`, `SortDesc`).
::

::param-field
+++
name = "TableHeaderCellParts"
type = 'struct'
+++
`Handle`, `Column`, `ColIndex`, `SortDir`, `Width`, `ResizeHandle` (collapsed when `!Column.Resizable`).
::

::param-field
+++
name = "TableCellParts[T]"
type = 'struct'
+++
`Handle`, `Row`, `RowIndex`, `RowKey`, `Column`, `ColIndex`, `Width`, `Selected`.
::

::param-field
+++
name = "TableRowParts[T]"
type = 'struct'
+++
`Handle`, `Row`, `RowIndex`, `RowKey`, `Selected`, `ColWidths` (passed to optional `TableOpts.RenderRow`).
::

::param-field
+++
name = "TableOpts[T]"
type = 'struct'
+++
`RowKey`, `Scroll`, `RowHeight`, `ViewportHeight`, `Overscan`, `GridMode`, `Label`, `Description`, `TestID`, `OnSort`, `OnResize`, `OnResizeEnd`, `OnRowClick`, `OnActivate`, `AccessRow`, `RowTestID`, `RenderRow`.
::

#### Example: Virtualized Sortable Table

```go [file_table.go]
import (
	"github.com/ekesti/etch/kit/collection"
	"github.com/ekesti/etch/kit/focus"
	"github.com/ekesti/etch/ui"
)

func FileTable(c *ui.Ctx, sortedRows []FileRow, cols []collection.TableColumn, resort func(string, collection.SortDir)) {
	tblState := ui.Use(c, func() *collection.TableState {
		return collection.NewTableState(cols, focus.SelectionMultiple)
	})
	scroll := ui.UseScrollState(c)

	collection.Table(c, sortedRows, cols, tblState,
		func(c *ui.Ctx, p collection.TableHeaderCellParts) {
			p.Handle.PadXY(8, 6).Body(func() {
				ui.Text(c, p.Column.Label, ui.TextStyle{Size: 12, Weight: 600})
			})
			p.ResizeHandle.Bg(ui.RGBA(1, 1, 1, 0.12))
		},
		func(c *ui.Ctx, p collection.TableCellParts[FileRow]) {
			p.Handle.PadXY(8, 0).Cross(ui.AlignCenter).Body(func() {
				ui.Text(c, cellText(p.Row, p.Column.ID), ui.TextStyle{Size: 13})
			})
		},
		collection.TableOpts[FileRow]{
			RowKey:    func(r FileRow) string { return r.ID },
			Scroll:    scroll,
			RowHeight: 28,
			Label:     "Files",
			OnSort:    resort,
		},
	).Fill()
}
```

### `collection.TreeView[T]` & `collection.TreeState[T]`

```go [treeview_sig.go]
func TreeView[T any](
	c *ui.Ctx,
	roots []T,
	state *TreeState[T],
	renderNode func(c *ui.Ctx, h ui.Handle, item T, st TreeNodeState),
	opts ...TreeOpts[T],
) ui.Handle
```

Flattens visible expanded descendants on demand (with cycle/duplicate protection and stable interned `uint64` row keys) into a `RoleTree` / `RoleTreeItem` hierarchy supporting full WAI-ARIA tree navigation and optional `ui.Viewport` virtualization (`Scroll != nil && RowHeight > 0`).

- **`TreeState[T]`**: `NewTreeState[T](mode, initialExpanded...)` or `NewKeyedTreeState[T](mode, keyFn, initialExpanded...)`; methods `SetItemKey`, `Selection()`, `Version(c)`, `IsExpanded`, `ExpandedItems`, `Expand`, `Collapse`, `Toggle`, `ExpandAll(roots, getChildren)`, `CollapseAll`, and **`Reveal(item)`** (scrolls an expanded descendant into view on the next build, even in virtualized trees).
- **`TreeNodeState`**: `{Level (1-based), PosInSet, SetSize, Expandable, Expanded, Selected, Focused, Disabled, HasChildren}`.
- **`TreeOpts[T]`**: `ItemKey`, `GetChildren func(T) []T`, `IsExpandable func(T) bool` (useful for lazy-loaded folders before children are fetched), `ItemLabel`, `ItemDisabled`, `ItemTestID`, `Scroll`, `RowHeight`, `ViewportHeight`, `Overscan`, `Disabled`, `SelectionMode`, `Loop`, `TypeaheadReset`, `Label`, `Description`, `TestID`, `OnActivate`, `OnChange`, `OnExpandChange func(T, bool)`.
- **WAI-ARIA Tree Keyboarding**:
  - :kbd[↑] / :kbd[↓] / :kbd[Home] / :kbd[End] / :kbd[PageUp] / :kbd[PageDown]: rove across visible nodes (hold :kbd[Shift] + Arrow to extend multi-selection).
  - :kbd[→]: expands a collapsed expandable node; on an already-expanded node, moves focus to its first enabled direct child.
  - :kbd[←]: collapses an expanded node; on a collapsed or leaf node, moves focus to its parent node.
  - :kbd[*]: expands all expandable siblings at the current level.
  - :kbd[Space] / :kbd[Enter]: selects (with :kbd[Shift] range / :kbd[⌘] or :kbd[Ctrl] toggle in multi-select) and invokes `OnActivate`.
  - :kbd[⌘] :kbd[A] / :kbd[Ctrl] :kbd[A]: selects all visible non-disabled nodes in `SelectionMultiple`.
  - Printable characters: typeahead search across visible nodes.

#### Example: File Explorer `collection.TreeView`

```go [file_tree.go]
type FileNode struct {
	Path     string
	Name     string
	Children []FileNode
}

func FileTree(c *ui.Ctx, roots []FileNode, onOpen func(FileNode)) {
	// FileNode contains a slice, so supply a stable ItemKey to NewKeyedTreeState and TreeOpts.
	keyFn := func(n FileNode) string { return n.Path }
	treeSt := ui.Use(c, func() *collection.TreeState[FileNode] {
		return collection.NewKeyedTreeState(focus.SelectionSingle, keyFn)
	})
	scroll := ui.UseScrollState(c)

	collection.TreeView(c, roots, treeSt,
		func(c *ui.Ctx, h ui.Handle, node FileNode, st collection.TreeNodeState) {
			bg := ui.Transparent()
			if st.Selected {
				bg = ui.Hex(0x1D4ED8)
			} else if st.Focused {
				bg = ui.RGBA(1, 1, 1, 0.08)
			}
			chevron := "  "
			if st.Expandable {
				if st.Expanded {
					chevron = "▾ "
				} else {
					chevron = "▸ "
				}
			}
			h.Size(ui.Fill, ui.Px(26)).
				Pad(ui.Edge{Left: 8 + float32(st.Level-1)*16, Right: 8}).
				Radius(4).Cross(ui.AlignCenter).Bg(bg).
				Body(func() {
					ui.Text(c, chevron+node.Name, ui.TextStyle{Size: 13})
				})
		},
		collection.TreeOpts[FileNode]{
			Label:       "Workspace files",
			ItemKey:     keyFn,
			ItemLabel:   func(n FileNode) string { return n.Name },
			GetChildren: func(n FileNode) []FileNode { return n.Children },
			Scroll:      scroll,
			RowHeight:   26,
			OnActivate:  onOpen,
		},
	).Fill()
}
```

## Part 2: `kit/nav`

### `nav.Tabs[T]`

```go [tabs_sig.go]
func Tabs[T any](
	c *ui.Ctx,
	active *ui.State[T],
	items []T,
	render func(c *ui.Ctx, api TabsAPI[T]),
	opts ...TabsOpts[T],
)
```

Composable WAI-ARIA `RoleTabList` / `RoleTab` / `RoleTabPanel` with `Controls` linkage, roving focus, typeahead, `TabAutomatic` vs `TabManual` activation, and [`ui.Presence`](./presence-and-flip.md)-powered panel transitions (`Transition`, `KeepMounted`, `SkipInitialEnter: true`).

- **`TabsOpts[T]`**: `Orientation`, `Activation` (`TabAutomatic` default: arrows select immediately; `TabManual`: arrows move focus only and :kbd[Enter] / :kbd[Space] activates), `NoLoop`, `RTL`, `Disabled`, `ItemDisabled`, `ItemLabel`, `ItemTestID`, `ItemKey` (required for non-comparable `T`), `KeepMounted`, `Transition`, `Label`, `Description`, `TestID`, `OnChange`.
- **`TabsAPI[T]`**:
  - `api.Active() T`
  - `api.TabList(c, func(renderTabItems func(func(*ui.Ctx, ui.Handle, T, TabState)))) ui.Handle` — builds the `RoleTabList` (`Row` or `Col`), returning its handle for styling. `TabState` provides `{Selected, Focused, Disabled, Index, Count}`.
  - `api.Panel(c, item, func(*ui.Ctx, ui.Handle, TabPanelState))` — mounts the `RoleTabPanel` for `item` with `TabPanelState{Shown, Entering, Exiting, Progress}`.

```go [settings_tabs.go]
tab := ui.UseState(c, "general")
tabs := []string{"general", "editor", "shortcuts"}

nav.Tabs(c, tab, tabs, func(c *ui.Ctx, api nav.TabsAPI[string]) {
	ui.Col(c).Fill().Body(func() {
		api.TabList(c, func(renderItems func(func(*ui.Ctx, ui.Handle, string, nav.TabState))) {
			renderItems(func(c *ui.Ctx, h ui.Handle, item string, st nav.TabState) {
				bg := ui.Transparent()
				if st.Selected {
					bg = ui.Hex(0x1E293B)
				}
				h.PadXY(12, 6).Radius(6).Bg(bg).Body(func() {
					ui.Text(c, item, ui.TextStyle{Size: 13})
				})
			})
		}).Gap(4)

		for _, t := range tabs {
			api.Panel(c, t, func(c *ui.Ctx, h ui.Handle, st nav.TabPanelState) {
				h.Fill().BindOpacity(st.Progress).Body(func() {
					renderTabContent(c, t)
				})
			})
		}
	})
}, nav.TabsOpts[string]{
	Label:      "Settings",
	Transition: ui.TransitionDefault(),
})
```

### `nav.Segmented[T]`

```go [segmented_sig.go]
func Segmented[T any](
	c *ui.Ctx,
	active *ui.State[T],
	items []T,
	render func(c *ui.Ctx, parts SegmentedParts[T]),
	opts ...SegmentedOpts[T],
) ui.Handle
```

Headless segmented control (`RoleRadioGroup` root, `RoleRadio` items with `AccessSegment | AccessChecked`, roving keyboard navigation) featuring a **zero-L2-rebuild L1 spring-animated selection indicator**.

- **`SegmentedOpts[T]`**: `Orientation`, `NoLoop`, `RTL`, `Disabled`, `ItemDisabled`, `ItemLabel`, `ItemTestID`, `ItemKey` (required for non-comparable `T`), `Label`, `Description`, `TestID`, `DescribedBy`, `Spring ui.SpringSpec` (automatically `.ForDIP()`-adjusted), `OnChange`.
- **`SegmentedParts[T]`**: `Root`, `IndicatorX`/`Y`/`W`/`H`, `HasIndicator`, `Active`, plus lazy slot methods:
  - `p.Indicator() ui.Handle` — builds a floating, pass-through indicator `Box` pre-bound with `BindTranslate` and `BindSize` to the active segment's measured bounds.
  - `p.RenderItems(func(*ui.Ctx, ui.Handle, T, SegmentedItemState))` — emits the pre-wired segment handles.

::callout
+++
type = "important"
title = "Paint the sliding indicator beneath segment labels"
+++
Call **`p.Indicator()` before `p.RenderItems(...)`** so the floating spring-driven pill paints underneath the segment labels rather than covering them.
::

#### Example: Spring-Animated `nav.Segmented`

```go [time_range_segmented.go]
rangeMode := ui.UseState(c, "Week")
ranges := []string{"Day", "Week", "Month", "Year"}

nav.Segmented(c, rangeMode, ranges, func(c *ui.Ctx, p nav.SegmentedParts[string]) {
	p.Root.PadAll(3).Gap(2).Radius(8).Bg(ui.Hex(0x0F172A))

	// IMPORTANT: Call p.Indicator() BEFORE p.RenderItems(...) so the sliding pill
	// paints underneath the segment labels.
	p.Indicator().Radius(6).Bg(ui.Hex(0x2563EB))

	p.RenderItems(func(c *ui.Ctx, h ui.Handle, item string, st nav.SegmentedItemState) {
		fg := ui.Hex(0x94A3B8)
		if st.Selected {
			fg = ui.Hex(0xFFFFFF)
		}
		h.PadXY(12, 6).Radius(6).Center().Body(func() {
			ui.Text(c, item, ui.TextStyle{Size: 12, Weight: 500}).Fg(fg)
		})
	})
}, nav.SegmentedOpts[string]{
	Label:  "Time range",
	Spring: ui.SpringSnappy(),
})
```

### `nav.Breadcrumb[T]`

```go [breadcrumb_sig.go]
func Breadcrumb[T any](
	c *ui.Ctx,
	items []T,
	render func(c *ui.Ctx, h ui.Handle, item T, st BreadcrumbItemState),
	opts ...BreadcrumbOpts[T],
) ui.Handle
```

Builds a `RoleNavigation` `Row` (default label `"Breadcrumb"`) where every entry receives `RoleLink` with `PosInSet`/`SetSize`. The final item is automatically marked `Current: input.CurrentPage` (non-interactive); all earlier enabled items are focusable and trigger `OnNavigate(item, index)` on click, :kbd[Enter], or `AccessPress`. Provide `RenderSeparator func(*ui.Ctx, int)` to render chevrons or slashes between items.

### `nav.Toolbar`

```go [toolbar_sig.go]
func Toolbar(c *ui.Ctx, body func(tb *ToolbarScope), opts ...ToolbarOpts) ui.Handle
```

Heterogeneous `RoleToolbar` container (`Row` for horizontal, `Col` for vertical) that coordinates roving `TabIndex` and arrow / :kbd[Home] / :kbd[End] navigation across arbitrary mixed child controls (buttons, toggle buttons, dropdown triggers, inputs):

- **`ToolbarOpts`**: `Orientation`, `NoLoop`, `RTL`, `Label`, `TestID`.
- **`tb.Item(h ui.Handle, disabled ...bool) ui.Handle`**: Registers any handle `h` as a roving toolbar item, attaches `Focusable`/`Disabled`/`TabIndex`, and returns `h`.
- **`tb.Separator(c *ui.Ctx) ui.Handle`**: Emits a `RoleSeparator` `Box` with perpendicular orientation (`AccessVertical` inside a horizontal toolbar, `AccessHorizontal` inside a vertical toolbar).

```go [formatting_toolbar.go]
import (
	"github.com/ekesti/etch/kit/control"
	"github.com/ekesti/etch/kit/nav"
	"github.com/ekesti/etch/ui"
)

func FormattingToolbar(c *ui.Ctx, onBold, onItalic, onLink func()) {
	nav.Toolbar(c, func(tb *nav.ToolbarScope) {
		tb.Item(control.Button(c, onBold, control.ButtonOpts{Label: "Bold", PreserveFocus: true}).PadAll(6))
		tb.Item(control.Button(c, onItalic, control.ButtonOpts{Label: "Italic", PreserveFocus: true}).PadAll(6))
		tb.Separator(c).Size(ui.Px(1), ui.Px(16)).Bg(ui.RGBA(1, 1, 1, 0.15))
		tb.Item(control.Button(c, onLink, control.ButtonOpts{Label: "Insert Link"}).PadAll(6))
	}, nav.ToolbarOpts{Label: "Formatting"}).Gap(4).Cross(ui.AlignCenter)
}
```

## Multi-View Navigation, Sidebar Routing & Back/Forward Stack

Etch does not require a separate router package: views are ordinary Go functions switched declaratively from a `ui.State` route value. Combine:

- **`ui.State[Route]` + `switch` + `ui.Key(c, route, ...)`** so switching screens cleanly resets local screen state when desired.
- **`ui.Presence` with `KeepMounted: true` + `.Collapsed()`** for heavy views (such as an editor or log viewer) whose scroll offset and form inputs should survive tab switches.
- **`pane.SplitPane`** for a resizable sidebar + detail layout, **`nav.Breadcrumb`** for the active location trail, and **`ui.OnWindowShortcut`** with `input.KeyBack` / `input.KeyForward` (plus `Cmd/Ctrl+[` and `Cmd/Ctrl+]`) for browser-style history navigation.

```go [app_shell.go]
import (
	"github.com/ekesti/etch/kit/control"
	"github.com/ekesti/etch/kit/nav"
	"github.com/ekesti/etch/kit/pane"
	"github.com/ekesti/etch/sys/input"
	"github.com/ekesti/etch/ui"
)

type AppRoute int

const (
	RouteInbox AppRoute = iota
	RouteEditor
	RouteSettings
)

func (r AppRoute) Label() string {
	switch r {
	case RouteInbox:
		return "Inbox"
	case RouteEditor:
		return "Editor"
	default:
		return "Settings"
	}
}

type navStack struct {
	Entries []AppRoute
	Index   int
}

func (s navStack) Current() AppRoute { return s.Entries[s.Index] }
func (s navStack) CanBack() bool     { return s.Index > 0 }
func (s navStack) CanForward() bool  { return s.Index < len(s.Entries)-1 }

func AppShell(c *ui.Ctx) {
	history := ui.UseState(c, navStack{Entries: []AppRoute{RouteInbox}, Index: 0})
	splitRatio := ui.UseState(c, float32(0.24))

	navigate := func(next AppRoute) {
		history.Update(func(s *navStack) {
			if s.Current() == next {
				return
			}
			// Truncate forward branch and push the new route
			s.Entries = append(append([]AppRoute(nil), s.Entries[:s.Index+1]...), next)
			s.Index = len(s.Entries) - 1
		})
	}
	goBack := func() {
		history.Update(func(s *navStack) {
			if s.CanBack() {
				s.Index--
			}
		})
	}
	goForward := func() {
		history.Update(func(s *navStack) {
			if s.CanForward() {
				s.Index++
			}
		})
	}

	// Wire hardware Back/Forward keys and Cmd/Ctrl+[ / ] window shortcuts
	ui.OnWindowShortcut(c, input.KeyBack, 0, goBack)
	ui.OnWindowShortcut(c, input.KeyForward, 0, goForward)
	ui.OnWindowShortcut(c, input.KeyBracketLeft, input.ModPrimary, goBack)
	ui.OnWindowShortcut(c, input.KeyBracketRight, input.ModPrimary, goForward)

	cur := history.Get(c)
	route := cur.Current()
	sidebarItems := []AppRoute{RouteInbox, RouteEditor, RouteSettings}

	pane.SplitPane(c, splitRatio,
		// Left sidebar
		func(c *ui.Ctx, h ui.Handle) {
			h.PadAll(10).Gap(4).Bg(ui.Hex(0x0F172A)).Body(func() {
				for _, r := range sidebarItems {
					item := r
					bg := ui.Transparent()
					if route == item {
						bg = ui.Hex(0x1E293B)
					}
					control.Button(c, func() { navigate(item) }, control.ButtonOpts{
						Label: item.Label(),
					}).W(ui.Fill).PadXY(10, 7).Radius(6).Bg(bg).Body(func() {
						ui.Text(c, item.Label(), ui.TextStyle{Size: 13})
					})
				}
			})
		},
		// Main content area: header bar (Back/Forward + Breadcrumb) + active view
		func(c *ui.Ctx, h ui.Handle) {
			h.Bg(ui.Hex(0x111827)).Body(func() {
				ui.Col(c).Fill().Body(func() {
					// Top navigation bar
					ui.Row(c).W(ui.Fill).PadXY(14, 10).Gap(8).Cross(ui.AlignCenter).
						Border(ui.Stroke(1, ui.Hex(0x1E293B))).
						Body(func() {
							control.Button(c, goBack, control.ButtonOpts{
								Label:    "Back",
								Disabled: !cur.CanBack(),
							}).PadXY(8, 4).Radius(4).Body(func() { ui.Text(c, "←", ui.TextStyle{Size: 13}) })

							control.Button(c, goForward, control.ButtonOpts{
								Label:    "Forward",
								Disabled: !cur.CanForward(),
							}).PadXY(8, 4).Radius(4).Body(func() { ui.Text(c, "→", ui.TextStyle{Size: 13}) })

							trail := []string{"Workspace", route.Label()}
							nav.Breadcrumb(c, trail, func(c *ui.Ctx, bh ui.Handle, seg string, st nav.BreadcrumbItemState) {
								bh.Body(func() { ui.Text(c, seg, ui.TextStyle{Size: 13}) })
							}, nav.BreadcrumbOpts[string]{
								RenderSeparator: func(c *ui.Ctx, _ int) {
									ui.Text(c, "/", ui.TextStyle{Size: 12}).Fg(ui.Hex(0x64748B)).PadXY(6, 0)
								},
								OnNavigate: func(_ string, idx int) {
									if idx == 0 {
										navigate(RouteInbox)
									}
								},
							})
						})

					// Body: mount transient routes by ui.Key, and keep stateful Editor mounted
					ui.Box(c).W(ui.Fill).H(ui.Flex(1)).Body(func() {
						// Preserve Editor scroll & draft state across route changes:
						ui.Presence(c, route == RouteEditor, ui.PresenceSpec{
							KeepMounted:      true,
							SkipInitialEnter: true,
						}, func(c *ui.Ctx, ps ui.PresenceState) {
							panel := ui.Box(c).Fill().BindOpacity(ps.Progress)
							if ps.Closed {
								panel = panel.Collapsed()
							}
							panel.Body(func() { renderEditorScreen(c) })
						})

						// Transient routes reset cleanly via ui.Key when switched:
						if route != RouteEditor {
							ui.Key(c, route, func() {
								switch route {
								case RouteInbox:
									renderInboxScreen(c)
								case RouteSettings:
									renderSettingsScreen(c)
								}
							})
						}
					})
				})
			})
		},
		// Resizable sash
		func(c *ui.Ctx, h ui.Handle, st pane.SashState) {
			col := ui.Hex(0x1E293B)
			if st.Dragging || st.Hovered || st.Focused {
				col = ui.Hex(0x3B82F6)
			}
			h.Bg(col)
		},
		pane.SplitPaneOpts{MinFirst: 160, MinSecond: 320, DefaultRatio: 0.24, Label: "Resize sidebar"},
	).Fill()
}
```

## See Also

- [L3 Kit Overview](./kit-overview.md) — `ItemKey` comparability rules and scope isolation
- [Scroll, Pan, Sticky & Panes](./scroll-and-pan.md) — `ui.ScrollState`, `Handle.Sticky`, and `pane.ScrollArea`
- [Overlays & Focus Primitives](./kit-overlays-and-focus.md) — `kit/focus.SelectionModel`, `RovingController`, and `Typeahead`
- [Layout](../core/layout.md) — `ui.Viewport` and `ui.FixedViewportSource`
- [Kit API Reference](../../reference/kit-api.md) — Complete `kit/collection` and `kit/nav` symbol and option reference
