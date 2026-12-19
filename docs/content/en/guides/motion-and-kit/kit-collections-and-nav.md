+++
title = "Collections & Navigation"
nav_title = "Collections & Nav"
description = "Headless data-display and selection widgets in kit/collection and navigation primitives in kit/nav."
badge = "L3"
+++

# Collections (`kit/collection`) & Navigation (`kit/nav`)

Data-display/selection widgets (`ekesti.dev/etch/kit/collection`) and navigation primitives (`ekesti.dev/etch/kit/nav`). See [L3 Kit Overview](./kit-overview.md) for headless architecture, scope isolation, and `ItemKey`/`RowKey` identity rules.

```go [imports.go]
import (
	"ekesti.dev/etch/kit/collection"
	"ekesti.dev/etch/kit/control"
	"ekesti.dev/etch/kit/focus"
	"ekesti.dev/etch/kit/nav"
	"ekesti.dev/etch/kit/pane"
	"ekesti.dev/etch/sys/input"
	"ekesti.dev/etch/ui"
)
```

## Virtualized Viewport Windowing (`ui.Viewport` + `refMountSlot`)

Passing `Scroll *ui.ScrollState` and a fixed `ItemHeight` / `RowHeight` switches `Listbox`, `Select`, `Combobox`, `Table`, and `TreeView` to `O(visible)` rendering. Only visible rows plus `Overscan` buffers mount; `refMountSlot` tracks live refs in a bounded map and evicts them on unmount so keyboard jumps (`pendingFocusIdx`) never leak memory.

::blueprint
+++
label = "Virtualized viewport windowing: unmounted prefixH and suffixH gaps bracket the mounted overscan buffers and visible ViewportHeight window, with refMountSlot tracking only live realized rows."
grid = [56, 17.5]
parts = [
  { id = "pre", kind = "region", at = [8, 1.2], size = [24, 2.4], label = "prefixH (unmounted · 0 nodes)" },
  { id = "ov1", at = [8, 3.8], size = [24, 2.2], label = "Top Overscan buffer", note = "mounted off-screen", fill = "dots" },
  { id = "vp", kind = "region", at = [7, 6.2], size = [26, 5.2], label = "Visible viewport", accent = true },
  { id = "r1", at = [8, 7.2], size = [24, 1.7], label = "Row i  · refMountSlot[i]", accent = true },
  { id = "r2", at = [8, 9.1], size = [24, 1.7], label = "Row i+1 · refMountSlot[i+1]", accent = true },
  { id = "ov2", at = [8, 11.6], size = [24, 2.2], label = "Bottom Overscan buffer", note = "mounted off-screen", fill = "dots" },
  { id = "suf", kind = "region", at = [8, 14], size = [24, 2.4], label = "suffixH (unmounted · 0 nodes)" },
  { id = "ctrl", at = [37, 5.8], size = [18, 3.6], label = "RovingController", note = "BeginVirtual(N) · O(1) memory", accent = true },
  { id = "jump", at = [37, 11], size = [18, 3.4], label = "pendingFocusIdx", note = "scrolls into view → focuses", fill = "hatch" },
]
links = [
  { from = "ctrl.w", to = "r1.e", style = "signal" },
  { from = "jump.n", to = "ctrl.s", style = "dashed" },
  { from = "jump.w", to = "ov2.e", style = "dashed" },
]
dims = [
  { from = [7, 3.8], to = [7, 6], label = "ov", offset = -1.1 },
  { from = [7, 6.2], to = [7, 11.4], label = "ViewportHeight", offset = -1.1, accent = true },
  { from = [7, 11.6], to = [7, 13.8], label = "ov", offset = -1.1 },
]
+++
::

## Part 1: `kit/collection`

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

`RoleList` / `RoleListItem` with single/multi-select, roving tabindex, typeahead, and optional virtualization. `ListboxItemState{Selected, Focused, Disabled bool; Index, Count int}`.

::param-field
+++
name = "Orientation / SelectionMode / Selection"
type = 'focus.Orientation / SelectionMode / *SelectionModel[T]'
default = "Vertical"
+++
Axis, selection mode (`Single`, `Multiple`, `None`), or external model (overrides `SelectionMode`).
::

::param-field
+++
name = "Scroll / ItemHeight / ViewportHeight / Overscan"
type = '*ui.ScrollState / float32 / int'
+++
Setting `Scroll != nil && ItemHeight > 0` enables vertical `ui.Viewport` virtualization.
::

::param-field
+++
name = "ItemKey / ItemDisabled / ItemLabel / ItemTestID"
type = 'funcs'
+++
Identity, disable state, ARIA/typeahead label, and test ID.
::

::param-field
+++
name = "Loop / Disabled / Invalid / TypeaheadReset"
type = 'bool / time.Duration'
default = "500ms reset"
+++
Wrapping, ARIA states, and typeahead timeout.
::

::param-field
+++
name = "OnChange / OnActivate"
type = 'func([]T) / func(T)'
+++
Selection callback and :kbd[Enter] / double-click activation.
::

Keys: Arrows, :kbd[Home], :kbd[End], :kbd[PageUp], :kbd[PageDown]; in multi-select, :kbd[Shift]+Arrow/Click extends range, :kbd[⌘]/:kbd[Ctrl]+Click or :kbd[Space] toggles, :kbd[⌘]/:kbd[Ctrl]+:kbd[A] selects all.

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

`RolePopUpButton` trigger (`HasPopup: PopupListBox`, `AccessExpanded`, `Controls`) paired with an anchored [`ui.Portal`](../core/flyouts-and-portals.md) listbox. Supports virtualization (`Scroll`, `ItemHeight`, `MaxHeight`), typeahead selection while closed, and focus restoration on :kbd[Enter]/:kbd[Space]/:kbd[Esc].

Parts: `SelectTriggerParts[T]{Handle, Value, HasValue, Label, Placeholder, Open, Disabled, ReadOnly, Invalid}` · `SelectPopupParts{List, Options(), Count}`.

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

Composes `edit.TextInput` (`RoleComboBox`) with a portal option list (or `Inline: true` for command palettes). Focus stays in the input while :kbd[↑] / :kbd[↓] highlight options (`ComboboxItemState{Highlighted, Selected, Disabled, Index, Count}`). Key options: `Filter` (default case-insensitive substring), `OpenOnFocus`, `AllowCustomValue`, `ClearOnEscape`, `RenderInput`, `RenderPopup`, `Scroll`/`ItemHeight`/`MaxHeight`.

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

### `collection.Table[T]` & `GridMode`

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

`RoleTable` (or `RoleGrid` when `GridMode: true`) with sticky header (`ui.StickyTop(0)`), per-column width signals (resizing updates only that column; arrows ±10 DIP, :kbd[Shift] ±25 DIP), keyed row selection (`RowKey`), 2D cell navigation in `GridMode`, and virtualization (`Scroll != nil && RowHeight > 0`).

::param-field
+++
name = "ID / Label"
type = 'string'
+++
`TableColumn` identifier and header label.
::

::param-field
+++
name = "Width / MinWidth / MaxWidth"
type = 'float32'
default = "120 / 32 / 0"
+++
`TableColumn` width bounds in DIPs.
::

::param-field
+++
name = "Sortable / Resizable"
type = 'bool'
+++
Enables sort header toggling and `ResizeHandle` splitter.
::

::param-field
+++
name = "RowKey / Scroll / RowHeight / ViewportHeight / Overscan"
type = 'func / *ScrollState / float32 / int'
+++
`TableOpts[T]` identity and virtualization config.
::

::param-field
+++
name = "GridMode"
type = 'bool'
default = "false"
+++
Switches to `RoleGrid` with 2D arrow / :kbd[Home] / :kbd[End] cell focus.
::

| Symbol | Signature | Behavior |
| --- | --- | --- |
| `NewTableState` | `NewTableState(cols, mode) *TableState` | Allocates sort, width, selection, and version state |
| `Sort` / `SetSort` | `Sort(c) (string, SortDir)` | Reactive sort column/direction (`SortNone`, `SortAsc`, `SortDesc`) |
| `Selection` | `Selection() *focus.SelectionModel[string]` | Keyed row selection surviving sorts/filters |
| `ColWidths` / `Version` / `BumpVersion` | controller helpers | Width signals and table data version |

```go [file_table.go]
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

### `collection.TreeView[T]` & `TreeState[T]`

```go [treeview_sig.go]
func TreeView[T any](
	c *ui.Ctx,
	roots []T,
	state *TreeState[T],
	renderNode func(c *ui.Ctx, h ui.Handle, item T, st TreeNodeState),
	opts ...TreeOpts[T],
) ui.Handle
```

Flattens visible expanded descendants on demand (cycle/duplicate-safe) into `RoleTree`/`RoleTreeItem` with optional virtualization (`Scroll != nil && RowHeight > 0`).

| Symbol | Signature | Behavior |
| --- | --- | --- |
| `NewTreeState` / `NewKeyedTreeState` | `(mode, [keyFn,] initialExpanded...)` | Creates expansion + selection controller |
| `Expand` / `Collapse` / `Toggle` | `(item T)` | Mutates node expansion |
| `ExpandAll` / `CollapseAll` | `ExpandAll(roots, getChildren)` | Bulk expansion |
| `Reveal` | `Reveal(item T)` | Scrolls expanded descendant into view on next build (even when virtualized) |
| `IsExpanded` / `ExpandedItems` / `Selection` / `Version` | query/reactivity | Reads expansion and selection |

Keys: :kbd[↑]/:kbd[↓]/:kbd[Home]/:kbd[End]/:kbd[PageUp]/:kbd[PageDown] rove (+ :kbd[Shift] multi-select); :kbd[→] expands or enters first child; :kbd[←] collapses or moves to parent; :kbd[*] expands siblings; :kbd[Space]/:kbd[Enter] selects/activates; typeahead jumps.

```go [file_tree.go]
type FileNode struct {
	Path     string
	Name     string
	Children []FileNode
}

func FileTree(c *ui.Ctx, roots []FileNode, onOpen func(FileNode)) {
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

`RoleTabList` / `RoleTab` / `RoleTabPanel` with `Controls` linkage, `TabAutomatic` (default) vs `TabManual` activation, and [`ui.Presence`](./presence-and-flip.md) panel transitions (`SkipInitialEnter: true`, `KeepMounted`, `Transition`).

| Symbol | Signature | Behavior |
| --- | --- | --- |
| `api.Active` | `func() T` | Currently active tab value |
| `api.TabList` | `func(c, func(renderItems)) ui.Handle` | Builds `RoleTabList` (`Row`/`Col`); `TabState{Selected, Focused, Disabled, Index, Count}` |
| `api.Panel` | `func(c, item, func(*Ctx, Handle, TabPanelState))` | Mounts `RoleTabPanel` with `TabPanelState{Shown, Entering, Exiting, Progress}` |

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

`RoleRadioGroup` with `AccessSegment` items and a zero-rebuild L1 spring indicator (`Spring` is `.ForDIP()`-adjusted automatically).

::callout
+++
type = "important"
title = "Call p.Indicator() before p.RenderItems(...)"
+++
So the floating spring-driven pill paints beneath the segment labels instead of covering them.
::

```go [time_range_segmented.go]
rangeMode := ui.UseState(c, "Week")
ranges := []string{"Day", "Week", "Month", "Year"}

nav.Segmented(c, rangeMode, ranges, func(c *ui.Ctx, p nav.SegmentedParts[string]) {
	p.Root.PadAll(3).Gap(2).Radius(8).Bg(ui.Hex(0x0F172A))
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

### `nav.Breadcrumb[T]` & `nav.Toolbar`

```go [breadcrumb_toolbar_sigs.go]
func Breadcrumb[T any](c *ui.Ctx, items []T, render func(*ui.Ctx, ui.Handle, T, BreadcrumbItemState), opts ...BreadcrumbOpts[T]) ui.Handle
func Toolbar(c *ui.Ctx, body func(tb *ToolbarScope), opts ...ToolbarOpts) ui.Handle
```

- **`Breadcrumb`**: `RoleNavigation` row of `RoleLink` entries; final entry gets `Current: input.CurrentPage`. Earlier entries invoke `OnNavigate(item, idx)`. Use `RenderSeparator` for slashes/chevrons.
- **`Toolbar`**: `RoleToolbar` roving across mixed controls via `tb.Item(h, disabled...)` and perpendicular `tb.Separator(c)`.

```go [formatting_toolbar.go]
func FormattingToolbar(c *ui.Ctx, onBold, onItalic, onLink func()) {
	nav.Toolbar(c, func(tb *nav.ToolbarScope) {
		tb.Item(control.Button(c, onBold, control.ButtonOpts{Label: "Bold", PreserveFocus: true}).PadAll(6))
		tb.Item(control.Button(c, onItalic, control.ButtonOpts{Label: "Italic", PreserveFocus: true}).PadAll(6))
		tb.Separator(c).Size(ui.Px(1), ui.Px(16)).Bg(ui.RGBA(1, 1, 1, 0.15))
		tb.Item(control.Button(c, onLink, control.ButtonOpts{Label: "Insert Link"}).PadAll(6))
	}, nav.ToolbarOpts{Label: "Formatting"}).Gap(4).Cross(ui.AlignCenter)
}
```

## Recipe: Multi-View Shell with History

No router package is needed: combine `ui.State[Route]`, `ui.Key` (reset transient views), `ui.Presence{KeepMounted: true}` + `.Collapsed()` (preserve editor scroll/draft), `pane.SplitPane`, `nav.Breadcrumb`, and `ui.OnWindowShortcut` (`KeyBack`/`KeyForward` + `Cmd/Ctrl+[` / `]`).

```go [app_shell.go]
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

	ui.OnWindowShortcut(c, input.KeyBack, 0, goBack)
	ui.OnWindowShortcut(c, input.KeyForward, 0, goForward)
	ui.OnWindowShortcut(c, input.KeyBracketLeft, input.ModPrimary, goBack)
	ui.OnWindowShortcut(c, input.KeyBracketRight, input.ModPrimary, goForward)

	cur := history.Get(c)
	route := cur.Current()
	sidebarItems := []AppRoute{RouteInbox, RouteEditor, RouteSettings}

	pane.SplitPane(c, splitRatio,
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
		func(c *ui.Ctx, h ui.Handle) {
			h.Bg(ui.Hex(0x111827)).Body(func() {
				ui.Col(c).Fill().Body(func() {
					ui.Row(c).W(ui.Fill).PadXY(14, 10).Gap(8).Cross(ui.AlignCenter).
						Border(ui.Stroke(1, ui.Hex(0x1E293B))).
						Body(func() {
							control.Button(c, goBack, control.ButtonOpts{Label: "Back", Disabled: !cur.CanBack()}).
								PadXY(8, 4).Radius(4).Body(func() { ui.Text(c, "←", ui.TextStyle{Size: 13}) })
							control.Button(c, goForward, control.ButtonOpts{Label: "Forward", Disabled: !cur.CanForward()}).
								PadXY(8, 4).Radius(4).Body(func() { ui.Text(c, "→", ui.TextStyle{Size: 13}) })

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

					ui.Box(c).W(ui.Fill).H(ui.Flex(1)).Body(func() {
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

- [L3 Kit Overview](./kit-overview.md) — `ItemKey`, composition patterns, scope isolation
- [Scroll, Pan, Sticky & Panes](./scroll-and-pan.md) — `ui.ScrollState`, `Sticky`, `ScrollArea`, `SplitPane`
- [Overlays & Focus Primitives](./kit-overlays-and-focus.md) — `SelectionModel`, `RovingController`, `Typeahead`
- [Layout](../core/layout.md) — `ui.Viewport` & `FixedViewportSource`
- [Kit API Reference](../../reference/kit-api.md) — Complete `kit/collection` & `kit/nav` signatures
