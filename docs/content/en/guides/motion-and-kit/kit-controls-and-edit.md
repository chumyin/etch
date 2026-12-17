+++
title = "Controls & Text Editing"
nav_title = "Controls & Edit"
description = "Complete guide to every headless interactive control in kit/control and the UTF-16 IME text and numeric editing stack in kit/edit."
badge = "L3"
+++

# Controls (`kit/control`) & Text Editing (`kit/edit`)

This guide covers every interactive control in `github.com/ekesti/etch/kit/control` and the complete text and numeric editing stack in `github.com/ekesti/etch/kit/edit`.

```go [imports.go]
// Imports used on this page
import (
	"fmt"
	"strings"

	"github.com/ekesti/etch/kit/control"
	"github.com/ekesti/etch/kit/edit"
	"github.com/ekesti/etch/kit/focus"
	"github.com/ekesti/etch/sys/input"
	"github.com/ekesti/etch/ui"
)
```

## Part 1: `kit/control`

### `Button`, `ToggleButton`, and `Link`

| Widget | Signature | Role & Keyboard Activation |
| --- | --- | --- |
| `control.Button` | `Button(c *ui.Ctx, onClick func(), opts ...ButtonOpts) ui.Handle` | `RoleButton` (or custom `opts.Role`). Activates on click, :kbd[Enter], :kbd[Space], middle-click (via `OnPress`), and AT `AccessPress`. |
| `control.ToggleButton` | `ToggleButton(c *ui.Ctx, pressed *ui.State[bool], render func(*ui.Ctx, ui.Handle, bool), opts ...ToggleButtonOpts) ui.Handle` | `RoleToggleButton` + `AccessChecked` inside an isolated [`ui.Scope`](../core/views-scopes-and-state.md). Activates on click, :kbd[Enter], :kbd[Space], and `AccessPress`. |
| `control.Link` | `Link(c *ui.Ctx, onNavigate func(), opts ...LinkOpts) ui.Handle` | `RoleLink` (+ optional `Current: input.AccessCurrent`). WAI-ARIA compliant: activates on click, :kbd[Enter], and `AccessPress` (**not** :kbd[Space]). |

#### Key Options (`ButtonOpts` / `ToggleButtonOpts` / `LinkOpts`)

| Option | Applies To | Description |
| --- | --- | --- |
| `Label`, `Description`, `TestID`, `KeyShortcuts` | All three | Accessibility metadata and test query ID. |
| `Disabled`, `DescribedBy` | All three | Disables input/focus (`AccessDisabled`) and links descriptive refs. |
| `Busy` | `ButtonOpts` | Sets `AccessBusy` state. |
| `Role` | `ButtonOpts` | Overrides default `RoleButton`. |
| `States` | `ButtonOpts` | Additional `input.AccessStates` (e.g. `AccessChecked`, `AccessSelected`) merged with `Disabled`/`Focusable`/`Busy`. |
| `PreserveFocus` | `ButtonOpts`, `ToggleButtonOpts` | Keeps keyboard focus on the previously focused element (ideal for formatting toolbar buttons that act on a `TextArea` selection). |
| `StopPropagation` | `ButtonOpts`, `ToggleButtonOpts` | Stops pointer-down, click, and key-down bubbling. |
| `OnPress func(*ui.InputEvent)` | `ButtonOpts`, `LinkOpts` | Runs before `onClick`/`onNavigate` with full pointer button (including middle-click) and modifier keys (`ModSuper`/`ModCtrl` to open in a new window). |
| `OnAction func(input.AccessActionKind)` | `ButtonOpts` | Handles custom AT actions. |
| `OnChange func(bool)` | `ToggleButtonOpts` | Called after `pressed` flips. |
| `Current input.AccessCurrent` | `LinkOpts` | Marks current navigation destination (e.g. `input.CurrentPage`). |

### `Checkbox`, `Toggle`, `Switch`, and `CheckboxGroup`

| Widget | Signature | State Type & Semantics |
| --- | --- | --- |
| `control.Checkbox` | `Checkbox(c, state *ui.State[CheckState], render, opts ...CheckboxOpts)` | Tri-state `CheckState` (`CheckUnchecked`, `CheckChecked`, `CheckMixed`). `RoleCheckBox` with `AccessChecked` / `AccessMixed`. Activates on click, :kbd[Space], and `AccessPress`. Set `AllowMixedCycle: true` to cycle `Unchecked -> Checked -> Mixed -> Unchecked`. |
| `control.Toggle` | `Toggle(c, checked *ui.State[bool], render, opts ...ToggleOpts)` | Two-state boolean (`RoleCheckBox` by default; override via `ToggleOpts.Role`). Activates on click, :kbd[Space], :kbd[Enter], and `AccessPress`. |
| `control.Switch` | `Switch(c, checked *ui.State[bool], render, opts ...SwitchOpts)` | Thin wrapper over `Toggle` with `RoleSwitch`. Activates on click, :kbd[Space], :kbd[Enter], and `AccessPress`. |
| `control.CheckboxGroup[T]` | `CheckboxGroup(c, sel *focus.SelectionModel[T], items []T, render, opts ...CheckboxGroupOpts[T])` | `RoleGroup` wrapping per-item isolated `RoleCheckBox` boundaries with `PosInSet`/`SetSize`. Pair with `control.GroupCheckState(sel, items, disabled)` to drive a "Select All" parent tri-state `Checkbox`. |

All four respect `Disabled`, `ReadOnly`, `Invalid`, `DescribedBy`, and `ErrorMessage` (attached only when `Invalid` is true). Non-comparable `T` in `CheckboxGroup[T]` requires `ItemKey` (or a keyed `SelectionModel`).

#### Example: Styled `control.Switch`

```go [switch_example.go]
notifications := ui.UseState(c, true)

control.Switch(c, notifications, func(c *ui.Ctx, h ui.Handle, on bool) {
	t := float32(0)
	if on {
		t = 1
	}
	prog := ui.Spring(c, t, ui.SpringSnappy())
	trackBg := ui.Mix(c, ui.Hex(0x334155), ui.Hex(0x2563EB), prog)
	thumbX := ui.Lerp(c, 0, 16, prog)

	h.Gap(10).Cross(ui.AlignCenter).Body(func() {
		ui.Box(c).Size(ui.Px(36), ui.Px(20)).Radius(10).PadAll(2).Bg(trackBg).Body(func() {
			ui.Box(c).Size(ui.Px(16), ui.Px(16)).Radius(8).Bg(ui.Hex(0xF8FAFC)).
				BindTranslateX(thumbX)
		})
		ui.Text(c, "Desktop notifications", ui.TextStyle{Size: 13})
	})
}, control.SwitchOpts{
	Label: "Desktop notifications",
})
```

### `RadioGroup[T]`

```go [radio_signature.go]
func RadioGroup[T any](
	c *ui.Ctx,
	active *ui.State[T],
	items []T,
	render func(c *ui.Ctx, h ui.Handle, item T, st RadioItemState),
	opts ...RadioGroupOpts[T],
) ui.Handle
```

Builds a `RoleRadioGroup` containing isolated per-item `RoleRadio` boundaries coordinated by `focus.RovingController`.

- **`RadioItemState`**: `{Selected, Focused, Disabled bool; Index, Count int}`.
- **`RadioGroupOpts[T]`**: `Orientation` (`Horizontal` default `Row`, `Vertical` `Col`), `NoLoop`, `RTL`, `Disabled`, `ReadOnly`, `Invalid`, `Segment` (adds `AccessSegment`), `Label`, `Description`, `TestID`, `DescribedBy`, `ErrorMessage`, `ItemKey` (required if `T` is non-comparable), `ItemLabel`, `ItemDisabled`, `ItemTestID`, `Container func(*ui.Ctx) ui.Handle`, `OnChange func(T)`.
- **Keyboard**: Arrow keys move focus and immediately select the focused radio (unless `ReadOnly`); :kbd[Home] / :kbd[End] jump to first/last enabled item; :kbd[Space] / :kbd[Enter] confirm selection.

#### Example: Styled `control.RadioGroup`

```go [radio_group.go]
plan := ui.UseState(c, "Pro")
plans := []string{"Free", "Pro", "Team"}

control.RadioGroup(c, plan, plans, func(c *ui.Ctx, h ui.Handle, item string, st control.RadioItemState) {
	ringCol := ui.Hex(0x475569)
	if st.Selected {
		ringCol = ui.Hex(0x3B82F6)
	}
	h.Gap(8).PadXY(10, 6).Radius(6).Cross(ui.AlignCenter).
		Interactive(ui.Style{}.Bg(ui.RGBA(1, 1, 1, 0.05)), ui.SpringSnappy()).
		Body(func() {
			ui.Box(c).Size(ui.Px(16), ui.Px(16)).Radius(8).Center().
				Border(ui.Stroke(2, ringCol)).
				Body(func() {
					if st.Selected {
						ui.Box(c).Size(ui.Px(8), ui.Px(8)).Radius(4).Bg(ui.Hex(0x3B82F6))
					}
				})
			ui.Text(c, item, ui.TextStyle{Size: 13})
		})
}, control.RadioGroupOpts[string]{
	Orientation: focus.Vertical,
	Label:       "Billing plan",
}).Gap(4)
```

### `Slider` and `RangeSlider`

Both sliders use **lazy `*Parts` slot builders** inside an isolated `ui.Scope` so you control nesting and visual appearance while `kit/control` handles pointer capture, track geometry measurement, step snapping, `Inverted` axis mapping, and `RoleSlider` AT actions.

```go [slider_signatures.go]
func Slider(c *ui.Ctx, value *ui.State[float64], render func(*ui.Ctx, SliderParts), opts ...SliderOpts) ui.Handle
func RangeSlider(c *ui.Ctx, low, high *ui.State[float64], render func(*ui.Ctx, RangeSliderParts), opts ...RangeSliderOpts) ui.Handle
```

::param-field
+++
name = "SliderOpts"
type = 'struct'
+++
`Min`, `Max` (defaults to `100` if `Min==0 && Max==0 && !HasMax`), `HasMax`, `Step` (defaults to `1` when span > 1, else `span/100`), `LargeStep`, `Orientation`, `Inverted`, `Disabled`, `ReadOnly`, `Invalid`, `Label`, `Description`, `TestID`, `DescribedBy`, `ErrorMessage`, `ValueText func(float64) string`, `OnChange func(float64)`, `OnChangeEnd func(float64)`.
::

::param-field
+++
name = "SliderParts"
type = 'struct'
+++
`Root ui.Handle`, `Track func() ui.Handle`, `Thumb func() ui.Handle`, `Value float64`, `Fraction float32`, `Dragging bool`, `Disabled bool`.
::

::param-field
+++
name = "RangeSliderOpts"
type = 'struct'
+++
Same fields as `SliderOpts` plus `MinGap float64`, `LowLabel`, `HighLabel`, `OnChange func(low, high float64)`, `OnChangeEnd func(low, high float64)`.
::

::param-field
+++
name = "RangeSliderParts"
type = 'struct'
+++
`Root`, `Track()`, `LowThumb()`, `HighThumb()`, `Low`, `High`, `LowFraction`, `HighFraction`, `DraggingLow`, `DraggingHigh`, `Disabled`.
::

**Keyboard & Pointer Behavior**:
- Clicking the track jumps the thumb (or nearest thumb in `RangeSlider`) and begins a captured drag.
- :kbd[←] / :kbd[→] / :kbd[↑] / :kbd[↓] step by `Step`; :kbd[PageUp] / :kbd[PageDown] step by `LargeStep`; :kbd[Home] / :kbd[End] jump to min/max (respecting `MinGap` on `RangeSlider`).
- AT exposes `RoleSlider`, `Min`, `Max`, `Now`, `Step`, `ValueText`, and `ActionIncrement | ActionDecrement | ActionSetValue`.

### `Progress` and `Meter`

- **`control.Progress(c, value float64, opts ...ProgressOpts) ui.Handle`**: Emits `RoleProgress` with clamped `Min`/`Max`/`Now` (defaults to `0..100`). When `Indeterminate: true`, sets `Now = Min - 1` per platform AT convention.
- **`control.Meter(c, value float64, opts ...MeterOpts) ui.Handle`**: Emits `RoleMeter` with `Min`, `Max`, `Low`, `High`, `Optimum` (with `HasLow`/`HasHigh`/`HasOptimum` flags to disambiguate explicit `0`). Call **`control.ClassifyMeter(val, opts)`** to classify a reading into `MeterOptimum`, `MeterSuboptimum`, or `MeterCritical` using HTML `<meter>` optimum-region rules.

### `Disclosure` and `Accordion[T]`

Both pair WAI-ARIA `RoleDisclosure` headers (`AccessExpanded`, `Controls` pointing to the `RoleRegion` panel, `ActionPress | ActionExpand | ActionCollapse`) with [`ui.Presence`](./presence-and-flip.md) (`Transition`, `KeepMounted`) for smooth enter/exit panel animations.

| Widget | Options & Parts | Keyboard |
| --- | --- | --- |
| `control.Disclosure` | `DisclosureOpts{Label, Description, TestID, Disabled, Transition, KeepMounted, OnOpenChange}` and `DisclosureState{Open, Entering, Exiting, Progress ui.Float}` | :kbd[Enter] / :kbd[Space] / click toggles panel. |
| `control.Accordion[T]` | `AccordionOpts[T]{Multiple, Collapsible, Orientation, NoLoop, Disabled, Label, Description, TestID, ItemKey, ItemDisabled, ItemLabel, ItemTestID, Transition, KeepMounted, OnOpenChange}` and `AccordionItemParts{Header, Open, Focused, Disabled, Index, Count, RenderContent}` | :kbd[↑] / :kbd[↓] (or :kbd[←] / :kbd[→] if horizontal), :kbd[Home] / :kbd[End] rove across headers; :kbd[Enter] / :kbd[Space] toggle sections. Single-open by default unless `Multiple: true`; set `Collapsible: true` to allow closing the last open section in single mode. |

### `FormField`

`control.FormField(c, render func(*ui.Ctx, FormFieldParts), opts ...FormFieldOpts) ui.Handle` coordinates accessible form fields without duplicating ref wiring:

- **Options (`FormFieldOpts`)**: `Label`, `Description`, `Error`, `Required`, `Disabled`, `Invalid`, `TestID`, `NoLiveError` (by default, transitions to a new non-empty `Error` emit `c.Alert(o.Error)`).
- **Parts (`FormFieldParts`)**: `Root`, lazy slot builders `Label()`, `Description()`, `Error()`, refs `LabelRef`/`DescRef`/`ErrorRef`/`ControlRef`, state booleans `HasDescription`/`HasError`/`Invalid`/`Required`/`Disabled`, and **`BindControl(h ui.Handle) ui.Handle`**.
- **Behavior**: Clicking `Label()` focuses the bound control (`ControlRef.Focus()`). `BindControl(h)` attaches `ControlRef`, links `Description()` via `AddDescribedBy` (and `Label()` too when `opts.Label == ""`), marks `SetInvalid(true)` when `Invalid || Error != ""`, and links `Error()` (`RoleAlert`) via `AddErrorMessage`.

::callout
+++
type = "important"
title = "Slot ordering when opts.Label is empty"
+++
Call `p.Label()` before `p.BindControl(...)` whenever `opts.Label == ""` so `BindControl` can link the lazily created label node's ref to the control.
::

```go [email_field.go]
import (
	"github.com/ekesti/etch/kit/control"
	"github.com/ekesti/etch/kit/edit"
	"github.com/ekesti/etch/ui"
)

func EmailField(c *ui.Ctx, email *ui.State[string], errText string) {
	borderCol := ui.Hex(0x334155)
	if errText != "" {
		borderCol = ui.Hex(0xEF4444)
	}
	control.FormField(c, func(c *ui.Ctx, p control.FormFieldParts) {
		p.Root.Gap(4)
		p.Label().Body(func() {
			ui.Text(c, "Email address", ui.TextStyle{Size: 12, Weight: 500})
		})
		p.BindControl(
			edit.TextInput(c, email, edit.TextInputOpts{
				Placeholder: "you@example.com",
				Invalid:     p.Invalid,
				Style:       ui.TextStyle{Size: 13},
			}).W(ui.Fill).PadXY(10, 6).Radius(6).Border(ui.Stroke(1, borderCol)),
		)
		if p.HasError {
			p.Error().Body(func() {
				ui.Text(c, errText, ui.TextStyle{Size: 11}).Fg(ui.Hex(0xEF4444))
			})
		}
	}, control.FormFieldOpts{
		Label: "Email address",
		Error: errText,
	})
}
```

### `ColorPicker`

```go [color_picker_sig.go]
func ColorPicker(
	c *ui.Ctx,
	color *ui.State[ui.Color],
	render func(c *ui.Ctx, parts ColorPickerParts),
	opts ...ColorPickerOpts,
) ui.Handle
```

Headless HSV/Alpha color picker pre-wired with immediate-response [`Handle.OnPan`](./scroll-and-pan.md) (`Slop: -1`) and GPU-native gradient `ui.Canvas.FillBrush` rendering on its lazy slots (`SVPlane()`, `HueBar()`, and optional `AlphaBar()` when `ShowAlpha: true`). Hue and saturation remain stable internally even when `Val` or `Alpha` drops to `0`.

- **`ColorPickerOpts`**: `ShowAlpha`, `Disabled`, `Label`, `TestID`, `OnChange func(ui.Color)`.
- **`ColorPickerParts`**: `Root`, `SVPlane()`, `HueBar()`, `AlphaBar()`, `Color`, `Hex` (`#RRGGBBAA`), `Hue` (`[0..360)`), `Sat`, `Val`, `Alpha`.
- **Keyboard**:
  - On `SVPlane`: arrow keys nudge saturation/value by `0.05` (with :kbd[Shift]: `0.01`).
  - On `HueBar` (`RoleSlider`, `0..360`): arrows step `5°` (with :kbd[Shift]: `1°`), :kbd[Home] / :kbd[End] jump `0°` / `360°`.
  - On `AlphaBar` (`RoleSlider`, `0..100%`): arrows step `5%` (with :kbd[Shift]: `1%`), :kbd[Home] / :kbd[End] jump `0%` / `100%`.
- **Exported Helpers**: `control.RGBToHSV(c)`, `control.HSVToRGB(h, s, v, a)`, `control.FormatHexRGBA(c)`.

## Part 2: `kit/edit`

Package `github.com/ekesti/etch/kit/edit` provides full desktop text editing backed by [`gfx/text`](../core/text-and-rich-text.md) shaping, UTF-16 IME (`input.TextInputClient`), pointer capture drag selection (char, double-click word, triple-click line), clipboard integration, context menus, and undo/redo history.

### `edit.TextBuffer` (`buffer.go` & `buffer_ops.go`)

`TextBuffer` is a reusable headless editing controller implementing `input.TextInputClient`. You can let `TextInput`/`TextArea` manage one internally or pass your own via `opts.Buffer` for programmatic control.

#### Configuration Fields

| Field | Type | Default / Behavior |
| --- | --- | --- |
| `Multiline` | `bool` | Normalizes `\r\n`/`\r` to `\n` when true; strips newlines when false. |
| `ReadOnly` | `bool` | Blocks mutating edits while still allowing selection and copy. |
| `MaxLength` | `int` | Maximum length in Unicode runes (`0` = unlimited). |
| `MaskChar` | `rune` | Non-zero masks `DisplayText()` (e.g. `'•'`) while preserving real `Text()`. |
| `MaxUndo` | `int` | Max undo deltas (`0` defaults to `100`; `< 0` disables undo). |
| `Filter` | `func(string) string` | Normalizes/filters incoming text before insertion. |
| `OnChange` | `func(string)` | Callback on user/programmatic text mutations. |

#### Core Editing, Selection, Undo & IME Capabilities

- **UTF-16 / Rune / Grapheme / Word safety**: Stores UTF-16 code units alongside decoded runes (never splitting surrogate pairs), with `UTF16ToRune` / `RuneToUTF16`, `RuneSelection`, `DirectedRuneSelection`, `SelectedText`, `Len` (UTF-16), and `RuneCount`.
- **Mutations**: `Insert`, `Backspace`, `DeleteForward`, `DeleteWordBackward`, `DeleteWordForward`, `SetText` (clears undo), `SetTextSilent` (preserves undo & skips `OnChange`), `Clear`.
- **Navigation**: `MoveLeft`, `MoveRight`, `MoveWordLeft`, `MoveWordRight`, `MoveHome`, `MoveEnd`, `MoveDocStart`, `MoveDocEnd`, `MoveUp`, `MoveDown`, `MoveLines` (preserves preferred visual X column across variable-width lines), `SelectAll`, `SelectWordAt`, `SelectLineAt`, `SetSelection`, `SetSelectionRunes`, `SetSelectionWithAffinity`.
- **Undo/Redo Coalescing & Transactions**: Sequential single-character inserts, backspaces, or forward deletes at contiguous caret offsets automatically coalesce into one undo step. Wrap multi-step programmatic edits in `BeginTransaction()` / `CommitHistory()` to group them into a single atomic `Undo()`/`Redo()` entry; call `CommitHistory()` outside a transaction to break coalescing.
- **IME (`input.TextInputClient`)**: Full `TextForRange`, `Selection`, `MarkedRange`, `ReplaceText`, `SetMarkedText`, `UnmarkText`, `BoundsForRange`, `IndexForPoint`. Marked composition edits capture pre-mark state so committing an IME candidate records a single clean undo step.

::callout
+++
type = "info"
title = "Automatic Large-Document Scaling"
+++
In multiline mode without masking, buffers `>= 4096` UTF-16 units automatically switch rendering to incremental `ui.TextSource`, and buffers `>= 16 KB` with newlines switch shaping and navigation to paragraph-cached `text.DocLayout`.
::

### `edit.TextInput` and `edit.TextArea`

```go [text_signatures.go]
func TextInput(c *ui.Ctx, value *ui.State[string], opts ...TextInputOpts) ui.Handle
func TextArea(c *ui.Ctx, value *ui.State[string], opts ...TextAreaOpts) ui.Handle
```

Both bind bidirectionally to `value *ui.State[string]` inside an inner `ui.Memo` so typing never rebuilds parent scopes, while returning the root handle (`Row` for `TextInput`, `Box` for `TextArea`) for direct styling.

#### Key Options (`TextInputOpts` & `TextAreaOpts`)

| Option | Input | Area | Description |
| --- | :---: | :---: | --- |
| `Buffer *TextBuffer` | Yes | Yes | Optional external buffer (unset opts never clobber caller-configured buffer fields). |
| `Purpose input.TextInputPurpose` | Yes | — | IME/AT hint (`TextPurposeNormal`, `TextPurposePassword`, `TextPurposeSearch`, `TextPurposeNumber`, etc.). |
| `Password bool`, `MaskChar rune` | Yes | — | Masks display text (`'•'` default), sets `AccessPassword`, and blocks Cut/Copy. |
| `Dir ui.Dir` | Yes | Yes | Text/layout direction (`DirAuto`, `DirLTR`, `DirRTL`). |
| `Placeholder string`, `Style text.Style` | Yes | Yes | Placeholder string and base font style (automatically scaled by `c.TextScale()`). |
| `TextColor`, `PlaceholderColor`, `CaretColor`, `SelectionColor` | Yes | Yes | Default renderer colors when `Render == nil`. |
| `Disabled`, `ReadOnly`, `Invalid`, `MaxLength`, `Filter` | Yes | Yes | Editing constraints and accessibility states. |
| `AcceptTab bool`, `NoWrap bool`, `Scroll *ui.ScrollState` | — | Yes | `AcceptTab` inserts `\t` instead of moving focus; `NoWrap` disables soft wrapping; `Scroll` attaches GPU scrolling and keeps the caret scrolled into view. |
| `Label`, `Description`, `TestID`, `DescribedBy`, `ErrorMessage` | Yes | Yes | Full `RoleTextField` accessibility (plus `AccessMultiline`, `LineBoxes`, `SelStart`/`SelEnd`, and AT `AccessSetValue`/`AccessInsertText`/`AccessSelectText`). |
| `OnChange`, `OnSubmit`, `OnCancel`, `OnFocus`, `OnBlur`, `OnKeyDown` | Yes | Yes | `OnSubmit` fires on :kbd[Enter] in `TextInput` and on :kbd[⌘] :kbd[Enter] / :kbd[Ctrl] :kbd[Enter] in `TextArea`; `OnCancel` fires on :kbd[Esc]. |
| `ReadClipboard`, `WriteClipboard` | Yes | Yes | Optional clipboard hooks (defaults to [`sys/clipboard`](../platform-and-system/menus-dialogs-and-clipboard.md)). |
| `Render` | Yes | Yes | Custom renderer receiving `TextInputRenderState` or `TextAreaRenderState` (remember to wire `st.OnTextLayout` onto your text node so caret/hit-test coordinates align). |
| `RenderContextMenu func(*ui.Ctx, TextContextMenuParts)` | Yes | Yes | Replaces the built-in edit context menu (native `c.PopupMenu` on macOS, neutral `overlay.PopupContextMenu` elsewhere). |

#### Platform Keyboard Shortcuts (`TextInput` & `TextArea`)

| Action | macOS | Windows / Linux |
| --- | --- | --- |
| Word move / delete | :kbd[⌥] :kbd[←] / :kbd[→], :kbd[⌥] :kbd[Backspace] / :kbd[Delete] | :kbd[Ctrl] :kbd[←] / :kbd[→], :kbd[Ctrl] :kbd[Backspace] / :kbd[Delete] |
| Line start / end | :kbd[⌘] :kbd[←] / :kbd[→], :kbd[Home] / :kbd[End] | :kbd[Home] / :kbd[End] |
| Document start / end | :kbd[⌘] :kbd[↑] / :kbd[↓], :kbd[⌘] :kbd[Home] / :kbd[End] | :kbd[Ctrl] :kbd[Home] / :kbd[End] |
| Delete to line start | :kbd[⌘] :kbd[Backspace] | — |
| Emacs bindings | :kbd[Ctrl] :kbd[A] / :kbd[E] / :kbd[B] / :kbd[F] / :kbd[P] / :kbd[N] / :kbd[D] / :kbd[H] / :kbd[K] | — |
| Cut / Copy / Paste / Select All | :kbd[⌘] :kbd[X] / :kbd[C] / :kbd[V] / :kbd[A] | :kbd[Ctrl] :kbd[X] / :kbd[C] / :kbd[V] / :kbd[A] |
| Undo / Redo | :kbd[⌘] :kbd[Z] / :kbd[⌘] :kbd[⇧] :kbd[Z] | :kbd[Ctrl] :kbd[Z] / :kbd[Ctrl] :kbd[⇧] :kbd[Z] or :kbd[Ctrl] :kbd[Y] |
| Submit | :kbd[Enter] (`TextInput`), :kbd[⌘] :kbd[Enter] (`TextArea`) | :kbd[Enter] (`TextInput`), :kbd[Ctrl] :kbd[Enter] (`TextArea`) |
| Context menu | Right-click, :kbd[Ctrl] + Click, :kbd[⇧] :kbd[F10], `KeyContextMenu` | Right-click, :kbd[⇧] :kbd[F10], `KeyContextMenu` |

Caret blinking automatically pauses while selecting, dragging, unfocused, or when `c.Env().Preferences.ReduceMotion` is enabled.

#### Examples: Search Input, Password Input with Reveal Toggle, and Scrollable `TextArea`

::code-group

```go [search_input.go]
// Search input (Escape clears query, Enter runs search)
query := ui.UseState(c, "")
edit.TextInput(c, query, edit.TextInputOpts{
	Purpose:     input.TextPurposeSearch,
	Placeholder: "Search files...",
	Label:       "Search files",
	Style:       ui.TextStyle{Size: 13},
	OnCancel:    func() { query.Set("") },
	OnSubmit:    func(q string) { runSearch(q) },
}).W(ui.Px(260)).PadXY(10, 7).Radius(6).
	Bg(ui.Hex(0x0F172A)).Border(ui.Stroke(1, ui.Hex(0x334155)))
```

```go [password_input.go]
// Password input paired with a PreserveFocus show/hide ToggleButton
secret := ui.UseState(c, "")
reveal := ui.UseState(c, false)
ui.Row(c).W(ui.Px(280)).Cross(ui.AlignCenter).Radius(6).
	Bg(ui.Hex(0x0F172A)).Border(ui.Stroke(1, ui.Hex(0x334155))).
	Body(func() {
		edit.TextInput(c, secret, edit.TextInputOpts{
			Purpose:     input.TextPurposePassword,
			Password:    !reveal.Get(c),
			Placeholder: "Password",
			Label:       "Password",
			Style:       ui.TextStyle{Size: 13},
		}).W(ui.Flex(1)).PadXY(10, 7)

		control.ToggleButton(c, reveal, func(c *ui.Ctx, h ui.Handle, shown bool) {
			txt := "Show"
			if shown {
				txt = "Hide"
			}
			h.PadXY(8, 6).Body(func() {
				ui.Text(c, txt, ui.TextStyle{Size: 12}).Fg(ui.Hex(0x94A3B8))
			})
		}, control.ToggleButtonOpts{
			Label:         "Show password",
			PreserveFocus: true, // Keeps caret in the password field when toggled
		})
	})
```

```go [notes_textarea.go]
// Scrollable multiline TextArea (Cmd/Ctrl+Enter submits)
notes := ui.UseState(c, "")
notesScroll := ui.UseScrollState(c)
edit.TextArea(c, notes, edit.TextAreaOpts{
	Scroll:      notesScroll,
	Placeholder: "Write notes… (Cmd/Ctrl+Enter to save)",
	Label:       "Notes",
	Style:       ui.TextStyle{Size: 13},
	OnSubmit:    func(s string) { saveNotes(s) },
}).Size(ui.Fill, ui.Px(140)).PadAll(10).Radius(6).
	Bg(ui.Hex(0x0F172A)).Border(ui.Stroke(1, ui.Hex(0x334155)))
```

::

### `edit.NumberInput`

```go [number_input_sig.go]
func NumberInput(
	c *ui.Ctx,
	value *ui.State[float64],
	render func(c *ui.Ctx, parts NumberInputParts),
	opts ...NumberInputOpts,
) ui.Handle
```

Headless numeric stepper field with lazy `*Parts` slots (`Input()`, `IncrementBtn()`, `DecrementBtn()`, `ScrubHandle()`), `RoleStepper` accessibility (`Min`/`Max`/`Now`/`Step` + `ActionIncrement`/`ActionDecrement`/`ActionSetValue`), keyboard stepping, optional wheel stepping, and optional horizontal pointer scrubbing.

#### `NumberInputOpts` Highlights

| Field | Type | Default / Behavior |
| --- | --- | --- |
| `Min`, `Max`, `HasMin`, `HasMax` | `float64` / `bool` | Active when non-zero or `HasMin`/`HasMax` is set (enables explicit `0` bounds). |
| `Step`, `LargeStep` | `float64` | Default `Step = 1`, `LargeStep = 10 * Step`. |
| `Precision`, `HasPrecision` | `int` / `bool` | Fixed decimal places (set `HasPrecision: true, Precision: 0` for integer formatting). |
| `NoClampOnBlur` | `bool` | By default, invalid text reverts and valid text clamps to `[Min, Max]` on blur. |
| `AllowWheel` | `bool` | Enables mouse-wheel stepping while the input is focused. |
| `AllowScrub`, `ScrubSensitivity` | `bool` / `float64` | Enables horizontal drag scrubbing on `parts.ScrubHandle()` (default `4` DIPs per step; hold :kbd[Shift] for `LargeStep`, :kbd[Alt] for `0.1 * Step`). |
| `Format`, `Parse`, `ValueText` | funcs | Custom formatting/parsing (e.g. currency, degrees, percentages) and AT spoken value text. |

**Keyboard**: :kbd[↑] / :kbd[↓] step by `Step`; :kbd[PageUp] / :kbd[PageDown] step by `LargeStep`; :kbd[Home] / :kbd[End] jump to `Min`/`Max` (when bounded); :kbd[Enter] commits and clamps.

#### Example: Styled `edit.NumberInput` with Scrubbing & Stepper Buttons

```go [opacity_number_input.go]
opacity := ui.UseState(c, 80.0)

edit.NumberInput(c, opacity, func(c *ui.Ctx, p edit.NumberInputParts) {
	p.Root.Cross(ui.AlignCenter).Radius(6).
		Bg(ui.Hex(0x0F172A)).Border(ui.Stroke(1, ui.Hex(0x334155)))

	// Optional horizontal drag-to-scrub label (4 DIPs/step; Shift = LargeStep, Alt = 0.1*Step)
	p.ScrubHandle().PadXY(8, 6).Body(func() {
		ui.Text(c, "Opacity", ui.TextStyle{Size: 12}).Fg(ui.Hex(0x94A3B8))
	})
	p.DecrementBtn().Size(ui.Px(26), ui.Px(28)).Center().Body(func() {
		ui.Text(c, "−", ui.TextStyle{Size: 14})
	})
	p.Input().W(ui.Px(64)).PadXY(6, 5)
	p.IncrementBtn().Size(ui.Px(26), ui.Px(28)).Center().Body(func() {
		ui.Text(c, "+", ui.TextStyle{Size: 14})
	})
}, edit.NumberInputOpts{
	Min:          0,
	Max:          100,
	HasMin:       true,
	HasMax:       true,
	Step:         1,
	LargeStep:    10,
	Precision:    0,
	HasPrecision: true,
	AllowWheel:   true,
	AllowScrub:   true,
	Label:        "Opacity percentage",
	ValueText:    func(v float64) string { return fmt.Sprintf("%.0f%%", v) },
	Style:        ui.TextStyle{Size: 13},
})
```

## Complete Recipe: Validated Form

Combining controlled `edit.TextInput`, `control.FormField`, `control.Switch`, `control.Checkbox`, `control.Button`, `OnSubmit`, and focusing the first invalid control via `Ref.Focus()`:

```go [signup_form.go]
import (
	"strings"

	"github.com/ekesti/etch/kit/control"
	"github.com/ekesti/etch/kit/edit"
	"github.com/ekesti/etch/sys/input"
	"github.com/ekesti/etch/ui"
)

type signupErrors struct {
	Email    string
	Password string
	Terms    string
}

func SignupForm(c *ui.Ctx, onCreate func(email, password string, updates bool)) {
	email := ui.UseState(c, "")
	password := ui.UseState(c, "")
	updates := ui.UseState(c, true)
	terms := ui.UseState(c, control.CheckUnchecked)
	errs := ui.UseState(c, signupErrors{})

	emailRef := ui.UseRef(c)
	passRef := ui.UseRef(c)
	termsRef := ui.UseRef(c)

	submit := func() {
		var next signupErrors
		var firstInvalid *ui.Ref

		e := strings.TrimSpace(email.Peek())
		p := password.Peek()
		if !strings.Contains(e, "@") || !strings.Contains(e, ".") {
			next.Email = "Enter a valid email address."
			firstInvalid = emailRef
		}
		if len(p) < 8 {
			next.Password = "Password must be at least 8 characters."
			if firstInvalid == nil {
				firstInvalid = passRef
			}
		}
		if terms.Peek() != control.CheckChecked {
			next.Terms = "You must accept the terms to continue."
			if firstInvalid == nil {
				firstInvalid = termsRef
			}
		}

		errs.Set(next)
		if firstInvalid != nil {
			firstInvalid.Focus() // Move keyboard focus directly to the first invalid control
			return
		}
		onCreate(e, p, updates.Peek())
	}

	curErr := errs.Get(c)
	fieldBorder := func(invalid bool) ui.Color {
		if invalid {
			return ui.Hex(0xEF4444)
		}
		return ui.Hex(0x334155)
	}

	ui.Col(c).W(ui.Px(340)).Gap(14).PadAll(20).Radius(10).
		Bg(ui.Hex(0x0F172A)).Border(ui.Stroke(1, ui.Hex(0x1E293B))).
		Body(func() {
			// Email field
			control.FormField(c, func(c *ui.Ctx, p control.FormFieldParts) {
				p.Root.Gap(4)
				p.Label().Body(func() {
					ui.Text(c, "Email *", ui.TextStyle{Size: 12, Weight: 500})
				})
				p.BindControl(
					edit.TextInput(c, email, edit.TextInputOpts{
						Purpose:     input.TextPurposeEmail,
						Placeholder: "you@example.com",
						Invalid:     p.Invalid,
						Style:       ui.TextStyle{Size: 13},
						OnSubmit:    func(string) { passRef.Focus() },
					}).W(ui.Fill).PadXY(10, 7).Radius(6).Border(ui.Stroke(1, fieldBorder(p.Invalid))),
				).Ref(emailRef)
				if p.HasError {
					p.Error().Body(func() {
						ui.Text(c, curErr.Email, ui.TextStyle{Size: 11}).Fg(ui.Hex(0xEF4444))
					})
				}
			}, control.FormFieldOpts{Label: "Email", Error: curErr.Email, Required: true})

			// Password field (Enter submits the form)
			control.FormField(c, func(c *ui.Ctx, p control.FormFieldParts) {
				p.Root.Gap(4)
				p.Label().Body(func() {
					ui.Text(c, "Password *", ui.TextStyle{Size: 12, Weight: 500})
				})
				p.BindControl(
					edit.TextInput(c, password, edit.TextInputOpts{
						Purpose:     input.TextPurposePassword,
						Password:    true,
						Placeholder: "At least 8 characters",
						Invalid:     p.Invalid,
						Style:       ui.TextStyle{Size: 13},
						OnSubmit:    func(string) { submit() },
					}).W(ui.Fill).PadXY(10, 7).Radius(6).Border(ui.Stroke(1, fieldBorder(p.Invalid))),
				).Ref(passRef)
				if p.HasError {
					p.Error().Body(func() {
						ui.Text(c, curErr.Password, ui.TextStyle{Size: 11}).Fg(ui.Hex(0xEF4444))
					})
				}
			}, control.FormFieldOpts{Label: "Password", Error: curErr.Password, Required: true})

			// Optional preference Switch
			control.Switch(c, updates, func(c *ui.Ctx, h ui.Handle, on bool) {
				bg := ui.Hex(0x334155)
				if on {
					bg = ui.Hex(0x2563EB)
				}
				h.Gap(8).Cross(ui.AlignCenter).Body(func() {
					ui.Box(c).Size(ui.Px(32), ui.Px(18)).Radius(9).Bg(bg)
					ui.Text(c, "Send release notes", ui.TextStyle{Size: 12})
				})
			}, control.SwitchOpts{Label: "Send release notes"})

			// Required terms Checkbox inside FormField
			control.FormField(c, func(c *ui.Ctx, p control.FormFieldParts) {
				p.Root.Gap(4)
				p.BindControl(
					control.Checkbox(c, terms, func(c *ui.Ctx, h ui.Handle, st control.CheckState) {
						checked := st == control.CheckChecked
						boxBg := ui.Transparent()
						if checked {
							boxBg = ui.Hex(0x2563EB)
						}
						h.Gap(8).Cross(ui.AlignCenter).Body(func() {
							ui.Box(c).Size(ui.Px(16), ui.Px(16)).Radius(4).Center().
								Bg(boxBg).Border(ui.Stroke(1, fieldBorder(p.Invalid))).
								Body(func() {
									if checked {
										ui.Text(c, "✓", ui.TextStyle{Size: 11}).Fg(ui.Hex(0xFFFFFF))
									}
								})
							ui.Text(c, "I agree to the Terms of Service", ui.TextStyle{Size: 12})
						})
					}, control.CheckboxOpts{
						Label:   "I agree to the Terms of Service",
						Invalid: p.Invalid,
					}),
				).Ref(termsRef)
				if p.HasError {
					p.Error().Body(func() {
						ui.Text(c, curErr.Terms, ui.TextStyle{Size: 11}).Fg(ui.Hex(0xEF4444))
					})
				}
			}, control.FormFieldOpts{Label: "Terms of Service", Error: curErr.Terms, Required: true})

			control.Button(c, submit, control.ButtonOpts{Label: "Create Account"}).
				W(ui.Fill).Center().PadXY(14, 9).Radius(6).
				Bg(ui.Hex(0x2563EB)).
				Interactive(ui.Style{}.Bg(ui.Hex(0x1D4ED8)), ui.SpringSnappy()).
				Body(func() {
					ui.Text(c, "Create Account", ui.TextStyle{Size: 13, Weight: 600}).Fg(ui.Hex(0xFFFFFF))
				})
		})
}
```

## See Also

- [L3 Kit Overview](./kit-overview.md) — Headless architecture, lazy `*Parts` builders, and `ItemKey` rules
- [Collections & Navigation](./kit-collections-and-nav.md) — `Combobox` (built on `edit.TextInput`), `Listbox`, `Table`, and `Tabs`
- [Text & Rich Text](../core/text-and-rich-text.md) — `gfx/text` shaping, `ui.TextSource`, and `ui.TextState`
- [Input, Focus & Drag-and-Drop](../core/input-focus-and-dnd.md) — IME integration and OS menu commands
- [Kit API Reference](../../reference/kit-api.md) — Complete `kit/control` and `kit/edit` symbol and option reference
- [Notes App Tutorial](../getting-started/tutorial-notes-app.md) — Styling `kit/control` buttons and `kit/edit` inputs in a real app
