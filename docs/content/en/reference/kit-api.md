+++
title = "L3 Kit API Reference"
nav_title = "L3 Kit (kit/*)"
description = "Complete symbol reference for all 7 headless L3 UI packages under github.com/ekesti/etch/kit/*: control, edit, collection, nav, overlay, pane, and focus."
badge = "7 Pkgs"
+++

# L3 Kit API Reference

Complete symbol reference for Etch's 7 headless L3 UI packages under `github.com/ekesti/etch/kit/*` :badge[Headless L3]{variant="accent"} :badge[WAI-ARIA]{variant="tip"} :badge[Zero internal/* Imports]{variant="info"}:

- [`kit/control`](#package-kitcontrol) — Buttons, links, toggles, checkboxes, radios, sliders, color picker, progress/meter, form fields, disclosure & accordion
- [`kit/edit`](#package-kitedit) — `TextBuffer`, `TextInput`, `TextArea`, `NumberInput`
- [`kit/collection`](#package-kitcollection) — `Listbox`, `Select`, `Combobox`, `Table`, `TreeView`
- [`kit/nav`](#package-kitnav) — `Tabs`, `Toolbar`, `Breadcrumb`, `Segmented`
- [`kit/overlay`](#package-kitoverlay) — `Dialog`, `AlertDialog`, `Sheet`, `Popover`, `Tooltip`, `Menu`, `ContextMenu`, `MenuBar`, `Toaster`
- [`kit/pane`](#package-kitpane) — `SplitPane`, `ScrollArea`
- [`kit/focus`](#package-kitfocus) — `RovingController`, `SelectionModel`, `Typeahead`, `HoverDelayGroup`, `DismissReason`

::callout
+++
type = "note"
title = "Headless architecture & generic item keys"
+++
Every `kit/*` package is strictly headless (zero forced visual theme, zero `internal/*` imports) with full WAI-ARIA roles, keyboard navigation, and lazy `*Parts` builders. Generic widgets accept any `T`: comparable `T` matches by `==`; non-comparable `T` supplies `ItemKey` (`RowKey` for `Table`).

For guides, see [Kit Overview](../guides/motion-and-kit/kit-overview.md), [Controls & Edit](../guides/motion-and-kit/kit-controls-and-edit.md), [Collections & Nav](../guides/motion-and-kit/kit-collections-and-nav.md), [Overlays & Focus](../guides/motion-and-kit/kit-overlays-and-focus.md), and [Scroll & Pan](../guides/motion-and-kit/scroll-and-pan.md).
::

---

## Package `kit/control`

Import path: `github.com/ekesti/etch/kit/control` :badge[L3 Kit]{variant="info"} · Guide: [Kit Controls & Edit](../guides/motion-and-kit/kit-controls-and-edit.md)

### Component Functions & Helpers

::param-field
+++
name = "control.Button"
lang = "go"
type = 'func Button(c *ui.Ctx, onClick func(), opts ...ButtonOpts) ui.Handle'
+++
Focusable `RoleButton` activated by click, :kbd[Enter], :kbd[Space], and `AccessPress`.
::

::param-field
+++
name = "control.ToggleButton"
lang = "go"
type = 'func ToggleButton(c *ui.Ctx, pressed *ui.State[bool], render func(*ui.Ctx, ui.Handle, bool), opts ...ToggleButtonOpts) ui.Handle'
+++
Scope-isolated pressable toggle button.
::

::param-field
+++
name = "control.Link"
lang = "go"
type = 'func Link(c *ui.Ctx, onNavigate func(), opts ...LinkOpts) ui.Handle'
+++
Focusable `RoleLink` activated by click and :kbd[Enter] (not :kbd[Space]).
::

::param-field
+++
name = "control.Toggle"
lang = "go"
type = 'func Toggle(c *ui.Ctx, checked *ui.State[bool], render func(*ui.Ctx, ui.Handle, bool), opts ...ToggleOpts) ui.Handle'
+++
Scope-isolated two-state boolean control (`RoleCheckBox` default).
::

::param-field
+++
name = "control.Switch"
lang = "go"
type = 'func Switch(c *ui.Ctx, checked *ui.State[bool], render func(*ui.Ctx, ui.Handle, bool), opts ...SwitchOpts) ui.Handle'
+++
Scope-isolated `RoleSwitch` control activated by :kbd[Enter], :kbd[Space], or click.
::

::param-field
+++
name = "control.Checkbox"
lang = "go"
type = 'func Checkbox(c *ui.Ctx, state *ui.State[CheckState], render func(*ui.Ctx, ui.Handle, CheckState), opts ...CheckboxOpts) ui.Handle'
+++
Tri-state (`CheckUnchecked`, `CheckChecked`, `CheckMixed`) checkbox.
::

::param-field
+++
name = "control.CheckboxGroup"
lang = "go"
type = 'func CheckboxGroup[T any](c *ui.Ctx, sel *focus.SelectionModel[T], items []T, render func(*ui.Ctx, ui.Handle, T, bool), opts ...CheckboxGroupOpts[T]) ui.Handle'
+++
`RoleGroup` multi-item checkbox collection bound to a `SelectionModel`.
::

::param-field
+++
name = "control.GroupCheckState"
lang = "go"
type = 'func GroupCheckState[T any](sel *focus.SelectionModel[T], items []T, disabled func(T) bool) CheckState'
+++
Computes aggregate tri-state (`Unchecked` / `Checked` / `Mixed`) across `items`.
::

::param-field
+++
name = "control.RadioGroup"
lang = "go"
type = 'func RadioGroup[T any](c *ui.Ctx, active *ui.State[T], items []T, render func(*ui.Ctx, ui.Handle, T, RadioItemState), opts ...RadioGroupOpts[T]) ui.Handle'
+++
`RoleRadioGroup` / `RoleRadio` with `RovingController` Arrow, :kbd[Home], and :kbd[End] navigation.
::

::param-field
+++
name = "control.Slider"
lang = "go"
type = 'func Slider(c *ui.Ctx, value *ui.State[float64], render func(*ui.Ctx, SliderParts), opts ...SliderOpts) ui.Handle'
+++
Continuous/stepped single-thumb `RoleSlider` with drag capture and keyboard stepping.
::

::param-field
+++
name = "control.RangeSlider"
lang = "go"
type = 'func RangeSlider(c *ui.Ctx, low, high *ui.State[float64], render func(*ui.Ctx, RangeSliderParts), opts ...RangeSliderOpts) ui.Handle'
+++
Dual-thumb slider with `MinGap`, nearest-thumb track jump, and independent thumb a11y.
::

::param-field
+++
name = "control.Progress"
lang = "go"
type = 'func Progress(c *ui.Ctx, value float64, opts ...ProgressOpts) ui.Handle'
+++
`RoleProgress` indicator supporting determinate and indeterminate modes.
::

::param-field
+++
name = "control.Meter"
lang = "go"
type = 'func Meter(c *ui.Ctx, value float64, opts ...MeterOpts) ui.Handle'
+++
`RoleMeter` scalar gauge with clamped `Min`/`Max`/`Now`.
::

::param-field
+++
name = "control.ClassifyMeter"
lang = "go"
type = 'func ClassifyMeter(val float64, opts MeterOpts) MeterStatus'
+++
Evaluates `val` against HTML `<meter>` optimum/low/high rules (`MeterOptimum`, `MeterSuboptimum`, `MeterCritical`).
::

::param-field
+++
name = "control.Disclosure"
lang = "go"
type = 'func Disclosure(c *ui.Ctx, open *ui.State[bool], renderTrigger func(*ui.Ctx, ui.Handle, bool), renderContent func(*ui.Ctx, ui.Handle, DisclosureState), opts ...DisclosureOpts) ui.Handle'
+++
Expandable `RoleDisclosure` with ChannelBank enter/exit transitions.
::

::param-field
+++
name = "control.Accordion"
lang = "go"
type = 'func Accordion[T any](c *ui.Ctx, openItems *ui.State[[]T], items []T, renderItem func(*ui.Ctx, T, AccordionItemParts), opts ...AccordionOpts[T]) ui.Handle'
+++
Multi-section keyboard-navigable accordion (`Multiple`, `Collapsible`, `KeepMounted`).
::

::param-field
+++
name = "control.FormField"
lang = "go"
type = 'func FormField(c *ui.Ctx, render func(*ui.Ctx, FormFieldParts), opts ...FormFieldOpts) ui.Handle'
+++
Coordinates `Label`, `Control`, `Description`, and `Error` with focus forwarding, `DescribedBy`/`ErrorMessage`, and error alerts.
::

::param-field
+++
name = "control.ColorPicker"
lang = "go"
type = 'func ColorPicker(c *ui.Ctx, color *ui.State[ui.Color], render func(*ui.Ctx, ColorPickerParts), opts ...ColorPickerOpts) ui.Handle'
+++
Interactive HSV/Alpha color picker with `SVPlane`, `HueBar`, and optional `AlphaBar`.
::

::param-field
+++
name = "control.HSVToRGB"
lang = "go"
type = 'func HSVToRGB(h, s, v, a float32) ui.Color'
+++
Converts HSV + alpha channels to a premultiplied `ui.Color`.
::

::param-field
+++
name = "control.RGBToHSV"
lang = "go"
type = 'func RGBToHSV(c ui.Color) (h, s, v float32)'
+++
Extracts hue, saturation, and value components from a premultiplied `ui.Color`.
::

::param-field
+++
name = "control.FormatHexRGBA"
lang = "go"
type = 'func FormatHexRGBA(c ui.Color) string'
+++
Formats a premultiplied `ui.Color` as `#RRGGBBAA`.
::

### Key Types, Options & Parts

```go [kit_control.go]
type CheckState uint8  // CheckUnchecked, CheckChecked, CheckMixed
type MeterStatus uint8 // MeterOptimum, MeterSuboptimum, MeterCritical

type ButtonOpts struct {
    Label, Description, TestID, KeyShortcuts string
    Role input.AccessRole; States input.AccessStates
    Disabled, Busy, PreserveFocus, StopPropagation bool
    DescribedBy []*ui.Ref
    OnAction func(input.AccessActionKind); OnPress func(*ui.InputEvent)
}
type ToggleButtonOpts struct {
    Label, Description, TestID, KeyShortcuts string
    Disabled, PreserveFocus, StopPropagation bool
    DescribedBy []*ui.Ref; OnChange func(bool)
}
type LinkOpts struct {
    Label, Description, TestID, KeyShortcuts string; Disabled bool
    Current input.AccessCurrent; DescribedBy []*ui.Ref; OnPress func(*ui.InputEvent)
}
type ToggleOpts struct {
    Role input.AccessRole; Label, Description, TestID, KeyShortcuts string
    Disabled, ReadOnly, Invalid bool; DescribedBy, ErrorMessage []*ui.Ref; OnChange func(bool)
}
type SwitchOpts struct {
    Label, Description, TestID, KeyShortcuts string
    Disabled, ReadOnly, Invalid bool; DescribedBy, ErrorMessage []*ui.Ref; OnChange func(bool)
}
type CheckboxOpts struct {
    Label, Description, TestID, KeyShortcuts string
    Disabled, ReadOnly, Invalid, AllowMixedCycle bool
    DescribedBy, ErrorMessage []*ui.Ref; OnChange func(CheckState)
}
type CheckboxGroupOpts[T any] struct {
    Orientation focus.Orientation; Disabled, ReadOnly, Invalid bool
    Label, Description, TestID string; DescribedBy, ErrorMessage []*ui.Ref
    ItemKey, ItemLabel, ItemTestID func(T) string; ItemDisabled func(T) bool
    Container func(*ui.Ctx) ui.Handle; OnChange func([]T)
}
type RadioGroupOpts[T any] struct {
    Orientation focus.Orientation; NoLoop, RTL, Disabled, ReadOnly, Invalid, Segment bool
    Label, Description, TestID string; DescribedBy, ErrorMessage []*ui.Ref
    ItemKey, ItemLabel, ItemTestID func(T) string; ItemDisabled func(T) bool
    Container func(*ui.Ctx) ui.Handle; OnChange func(T)
}
type RadioItemState struct { Selected, Focused, Disabled bool; Index, Count int }

type SliderOpts struct {
    Min, Max float64; HasMax bool; Step, LargeStep float64
    Orientation focus.Orientation; Inverted, Disabled, ReadOnly, Invalid bool
    Label, Description, TestID string; DescribedBy, ErrorMessage []*ui.Ref
    ValueText func(float64) string; OnChange, OnChangeEnd func(float64)
}
type SliderParts struct {
    Root ui.Handle; Track, Thumb func() ui.Handle
    Value float64; Fraction float32; Dragging, Disabled bool
}
type RangeSliderOpts struct {
    Min, Max float64; HasMax bool; Step, LargeStep, MinGap float64
    Orientation focus.Orientation; Inverted, Disabled, ReadOnly, Invalid bool
    Label, LowLabel, HighLabel, Description, TestID string; DescribedBy, ErrorMessage []*ui.Ref
    ValueText func(float64) string; OnChange, OnChangeEnd func(low, high float64)
}
type RangeSliderParts struct {
    Root ui.Handle; Track, LowThumb, HighThumb func() ui.Handle
    Low, High float64; LowFraction, HighFraction float32
    DraggingLow, DraggingHigh, Disabled bool
}

type ProgressOpts struct { Min, Max float64; Indeterminate bool; Label, ValueText, TestID, Description string }
type MeterOpts struct {
    Min, Max, Low, High, Optimum float64; HasLow, HasHigh, HasOptimum bool
    Label, ValueText, TestID, Description string
}

type DisclosureOpts struct {
    Label, Description, TestID string; Disabled, KeepMounted bool
    Transition ui.TransitionSpec; OnOpenChange func(bool)
}
type DisclosureState struct { Open, Entering, Exiting bool; Progress ui.Float }
type AccordionOpts[T any] struct {
    Multiple, Collapsible, NoLoop, Disabled, KeepMounted bool
    Orientation focus.Orientation; Label, Description, TestID string
    ItemKey, ItemLabel, ItemTestID func(T) string; ItemDisabled func(T) bool
    Transition ui.TransitionSpec; OnOpenChange func([]T)
}
type AccordionItemParts struct {
    Header ui.Handle; Open, Focused, Disabled bool; Index, Count int
    RenderContent func(c *ui.Ctx, body func(c *ui.Ctx, h ui.Handle, st DisclosureState))
}

type FormFieldOpts struct {
    Label, Description, Error, TestID string
    Required, Disabled, Invalid, NoLiveError bool
}
type FormFieldParts struct {
    Root ui.Handle; Label, Description, Error func() ui.Handle
    LabelRef, DescRef, ErrorRef, ControlRef *ui.Ref
    HasDescription, HasError, Invalid, Required, Disabled bool
    BindControl func(ui.Handle) ui.Handle
}

type ColorPickerOpts struct { ShowAlpha, Disabled bool; Label, TestID string; OnChange func(ui.Color) }
type ColorPickerParts struct {
    Root ui.Handle; SVPlane, HueBar, AlphaBar func() ui.Handle
    Color ui.Color; Hex string; Hue, Sat, Val, Alpha float32
}
```

---

## Package `kit/edit`

Import path: `github.com/ekesti/etch/kit/edit` :badge[L3 Kit]{variant="info"} :badge[UTF-16 IME]{variant="tip"} · Guide: [Kit Controls & Edit](../guides/motion-and-kit/kit-controls-and-edit.md)

### Component Functions

::param-field
+++
name = "edit.TextInput"
lang = "go"
type = 'func TextInput(c *ui.Ctx, value *ui.State[string], opts ...TextInputOpts) ui.Handle'
+++
Headless, IME-aware single-line input with isolated inner scope.
::

::param-field
+++
name = "edit.TextArea"
lang = "go"
type = 'func TextArea(c *ui.Ctx, value *ui.State[string], opts ...TextAreaOpts) ui.Handle'
+++
Headless, IME-aware multi-line text area with scroll support; :kbd[Cmd+Enter] / :kbd[Ctrl+Enter] submits.
::

::param-field
+++
name = "edit.NumberInput"
lang = "go"
type = 'func NumberInput(c *ui.Ctx, value *ui.State[float64], render func(*ui.Ctx, NumberInputParts), opts ...NumberInputOpts) ui.Handle'
+++
Numeric field with stepper buttons, keyboard/wheel stepping, pointer scrubbing, and `RoleStepper` a11y.
::

### `TextBuffer` (Headless Editing & IME Engine)

::param-field
+++
name = "edit.TextBuffer"
lang = "go"
type = 'implements input.TextInputClient'
+++
Exported configuration fields: `Multiline, ReadOnly bool`, `MaxLength int`, `MaskChar rune`, `MaxUndo int`, `Filter func(string) string`, `OnChange func(string)`.
::

```go [kit_edit_buffer.go]
func NewTextBuffer(initial string) *TextBuffer
// *TextBuffer methods:
// State: BindState(*ui.State[string]); SyncFromState(string); Text() string; DisplayText() string;
//   SetText(string); SetTextSilent(string); Clear(); Len() int (UTF-16); RuneCount() int
// Edit & Undo: Insert(string); Backspace(); DeleteForward(); DeleteWordBackward(); DeleteWordForward();
//   ReplaceText(*input.TextRange, string); BeginTransaction(); CommitHistory();
//   Undo() bool; Redo() bool; CanUndo() bool; CanRedo() bool
// Selection & Nav: HasSelection() bool; SelectedText() string; Selection() input.TextSelection;
//   RuneSelection() [2]int; DirectedRuneSelection() (anchor, caret int);
//   SetSelection(anchor, caret int); SetSelectionRunes(anchor, caret int);
//   SetSelectionWithAffinity(anchor, caret int, aff text.Affinity);
//   SelectAll(); SelectWordAt(int); SelectLineAt(int); MoveLines(delta int, extend bool);
//   MoveLeft/Right/Up/Down/Home/End/DocStart/DocEnd/WordLeft/WordRight(extend bool)
// IME & UTF-16: MarkedRange() (input.TextRange, bool); UnmarkText();
//   SetMarkedText(*input.TextRange, string, input.TextRange);
//   TextForRange(input.TextRange) (string, input.TextRange); RuneToUTF16(int) int; UTF16ToRune(int) int
// Layout & Hit-Test: SetLayout(*text.Layout, scrollX, scrollY, lineHeight float32);
//   SetOrigin(ox, oy float32); SetCharAdvance(float32); CaretRect() geom.RectF;
//   SelectionRects() []geom.RectF; MarkedRects() []geom.RectF; LineCount() int;
//   LineBoxes(originX, originY float64) []input.AccessLineBox;
//   IndexForLocalPoint(x, y float32) int; IndexForPoint(x, y float64) (int, bool);
//   BoundsForRange(input.TextRange) (geom.RectF, input.TextRange, bool)
```

### Options, Render States & Context Menu Parts

```go [kit_edit_opts.go]
type TextContextMenuParts struct {
    Open *ui.State[bool]; IsOpen bool; X, Y float32
    Target *ui.Ref; TargetBounds geom.RectF; Items []overlay.MenuItem
    CanCommand func(cmd string) bool; RunCommand func(cmd string)
}
func (p TextContextMenuParts) MenuOpts() overlay.PopupContextMenuOpts

type TextInputOpts struct {
    Buffer *TextBuffer; Purpose input.TextInputPurpose; Dir ui.Dir; Placeholder string
    Style text.Style; TextColor, PlaceholderColor, CaretColor, SelectionColor ui.Color
    Disabled, ReadOnly, Invalid, Password bool; MaxLength int; MaskChar rune
    Filter func(string) string; Label, Description, TestID string; DescribedBy, ErrorMessage []*ui.Ref
    OnChange, OnSubmit func(string); OnCancel, OnBlur func(); OnFocus func(bool)
    OnKeyDown, OnTextInput func(*ui.InputEvent)
    ReadClipboard func() string; WriteClipboard func(string)
    Render func(*ui.Ctx, TextInputRenderState); RenderContextMenu func(*ui.Ctx, TextContextMenuParts)
}
type TextInputRenderState struct {
    Handle ui.Handle; Text, DisplayText, Placeholder string
    Empty, Focused, CaretVisible, HasMarked, Disabled, ReadOnly, Invalid bool
    Selection, MarkedRange input.TextRange; RuneSelection [2]int
    CaretRect geom.RectF; ScrollX float32; SelectionRects, MarkedRects []geom.RectF
    Buffer *TextBuffer; OnTextLayout func(bounds geom.RectF)
}

type TextAreaOpts struct {
    Buffer *TextBuffer; Dir ui.Dir; Placeholder string
    Style text.Style; TextColor, PlaceholderColor, CaretColor, SelectionColor ui.Color
    Disabled, ReadOnly, Invalid, AcceptTab, NoWrap bool; MaxLength int
    Scroll *ui.ScrollState; Filter func(string) string
    Label, Description, TestID string; DescribedBy, ErrorMessage []*ui.Ref
    OnChange, OnSubmit func(string); OnCancel, OnBlur func(); OnFocus func(bool)
    OnKeyDown, OnTextInput func(*ui.InputEvent)
    ReadClipboard func() string; WriteClipboard func(string)
    Render func(*ui.Ctx, TextAreaRenderState); RenderContextMenu func(*ui.Ctx, TextContextMenuParts)
}
type TextAreaRenderState struct {
    /* Same fields as TextInputRenderState plus: */
    ScrollY float32; LineCount int; LineBoxes []input.AccessLineBox
}

type NumberInputOpts struct {
    Min, Max float64; HasMin, HasMax bool; Step, LargeStep float64
    Precision int; HasPrecision bool
    Disabled, ReadOnly, Invalid, NoClampOnBlur, AllowWheel, AllowScrub bool
    ScrubSensitivity float64; Style text.Style; TextColor ui.Color
    Placeholder, Label, Description, TestID string; DescribedBy, ErrorMessage []*ui.Ref
    ValueText, Format func(float64) string; Parse func(string) (float64, bool); OnChange func(float64)
}
type NumberInputParts struct {
    Root ui.Handle; Input, IncrementBtn, DecrementBtn, ScrubHandle func() ui.Handle
    Text *ui.State[string]; Value float64; CanIncrement, CanDecrement, Scrubbing bool
}
```

---

## Package `kit/collection`

Import path: `github.com/ekesti/etch/kit/collection` :badge[L3 Kit]{variant="info"} :badge[Virtualization]{variant="tip"} · Guide: [Kit Collections & Nav](../guides/motion-and-kit/kit-collections-and-nav.md)

### Component Functions

::param-field
+++
name = "collection.Listbox"
lang = "go"
type = 'func Listbox[T any](c *ui.Ctx, active *ui.State[T], items []T, render func(*ui.Ctx, ui.Handle, T, ListboxItemState), opts ...ListboxOpts[T]) ui.Handle'
+++
Single/multi-select list with roving focus, typeahead, and optional virtualization.
::

::param-field
+++
name = "collection.Select"
lang = "go"
type = 'func Select[T any](c *ui.Ctx, value *ui.State[T], items []T, renderTrigger func(*ui.Ctx, SelectTriggerParts[T]), renderOption func(*ui.Ctx, ui.Handle, T, ListboxItemState), opts ...SelectOpts[T]) ui.Handle'
+++
`RolePopUpButton` + anchored listbox portal.
::

::param-field
+++
name = "collection.Combobox"
lang = "go"
type = 'func Combobox[T any](c *ui.Ctx, value *ui.State[T], query *ui.State[string], items []T, renderOption func(*ui.Ctx, ui.Handle, T, ComboboxItemState), opts ...ComboboxOpts[T]) ui.Handle'
+++
Filterable `edit.TextInput` + anchored listbox popup (`RoleComboBox`).
::

::param-field
+++
name = "collection.Table"
lang = "go"
type = 'func Table[T any](c *ui.Ctx, rows []T, cols []TableColumn, state *TableState, renderHeader func(*ui.Ctx, TableHeaderCellParts), renderCell func(*ui.Ctx, TableCellParts[T]), opts ...TableOpts[T]) ui.Handle'
+++
Table/Grid (`GridMode`) with sorting, resizing, and virtualization.
::

::param-field
+++
name = "collection.TreeView"
lang = "go"
type = 'func TreeView[T any](c *ui.Ctx, roots []T, state *TreeState[T], renderNode func(*ui.Ctx, ui.Handle, T, TreeNodeState), opts ...TreeOpts[T]) ui.Handle'
+++
Flattened visible-node WAI-ARIA tree with expand/collapse keyboarding (`*`, arrows), typeahead, and virtualization.
::

### Controllers & Key Types

```go [kit_collection.go]
// Listbox, Select, Combobox:
type ListboxItemState struct { Selected, Focused, Disabled bool; Index, Count int }
type ListboxOpts[T any] struct {
    Orientation focus.Orientation; SelectionMode focus.SelectionMode; Selection *focus.SelectionModel[T]
    ItemKey, ItemLabel, ItemTestID func(T) string; ItemDisabled func(T) bool
    Scroll *ui.ScrollState; ItemHeight, ViewportHeight float32; Overscan int
    Loop, Disabled, Invalid bool; Label, Description, TestID string
    DescribedBy, ErrorMessage []*ui.Ref; TypeaheadReset time.Duration
    OnChange func([]T); OnActivate func(T)
}

type SelectTriggerParts[T any] struct {
    Handle ui.Handle; Value T; HasValue, Open, Disabled, ReadOnly, Invalid bool
    Label, Placeholder string
}
type SelectPopupParts struct { List ui.Handle; Options func(); Count int }
type SelectOpts[T any] struct {
    Placeholder string; Anchor ui.AnchorOpts; ZOrder int32
    Scroll *ui.ScrollState; ItemHeight, MaxHeight float32; Overscan int
    Disabled, ReadOnly, Invalid bool
    ItemKey, ItemLabel, ItemTestID func(T) string; ItemDisabled func(T) bool
    Label, Description, TestID string; DescribedBy, ErrorMessage []*ui.Ref
    TypeaheadReset time.Duration; OnChange func(T); OnDismiss func(focus.DismissReason)
    RenderPopup func(*ui.Ctx, SelectPopupParts)
}

type ComboboxInputParts struct { edit.TextInputRenderState; Open bool }
type ComboboxItemState struct { Highlighted, Selected, Disabled bool; Index, Count int }
type ComboboxPopupParts struct { List ui.Handle; Options func(); Count int; Inline bool }
type ComboboxOpts[T any] struct {
    Placeholder string; AutoComplete input.AccessAutoComplete; Anchor ui.AnchorOpts; ZOrder int32
    Scroll *ui.ScrollState; ItemHeight, MaxHeight float32; Overscan int; Style text.Style
    Disabled, ReadOnly, Invalid, Inline, OpenOnFocus, AllowCustomValue, ClearOnEscape bool
    ItemKey, ItemLabel, ItemTestID func(T) string; ItemDisabled func(T) bool
    Filter func(query string, item T) bool; Label, Description, TestID string
    DescribedBy, ErrorMessage []*ui.Ref
    OnChange func(T, bool); OnInputChange func(string); OnDismiss func(focus.DismissReason)
    RenderInput func(*ui.Ctx, ComboboxInputParts); RenderPopup func(*ui.Ctx, ComboboxPopupParts)
}

// Table:
type SortDir uint8 // SortNone, SortAsc, SortDesc
type TableColumn struct { ID, Label string; Width, MinWidth, MaxWidth float32; Sortable, Resizable bool }
type TableHeaderCellParts struct { Handle, ResizeHandle ui.Handle; Column TableColumn; ColIndex int; SortDir SortDir; Width float32 }
type TableRowParts[T any] struct { Handle ui.Handle; Row T; RowIndex int; RowKey string; Selected bool; ColWidths []float32 }
type TableCellParts[T any] struct { Handle ui.Handle; Row T; RowIndex int; RowKey string; Column TableColumn; ColIndex int; Width float32; Selected bool }
type TableOpts[T any] struct {
    RowKey func(T) string; Scroll *ui.ScrollState; RowHeight, ViewportHeight float32; Overscan int
    GridMode bool; Label, Description, TestID string
    OnSort func(colID string, dir SortDir); OnResize, OnResizeEnd func(colID string, width float32)
    OnRowClick, OnActivate func(idx int, row T)
    AccessRow, RowTestID func(idx int, row T) string
    RenderRow func(*ui.Ctx, TableRowParts[T], func())
}
type TableState struct { /* unexported */ }
func NewTableState(cols []TableColumn, mode focus.SelectionMode) *TableState
func (s *TableState) Selection() *focus.SelectionModel[string]
func (s *TableState) Sort(c *ui.Ctx) (colID string, dir SortDir)
func (s *TableState) SetSort(colID string, dir SortDir)
func (s *TableState) ColWidths() []float32
func (s *TableState) Version(c *ui.Ctx) uint64
func (s *TableState) BumpVersion()

// TreeView:
type TreeNodeState struct {
    Level, PosInSet, SetSize int
    Expandable, Expanded, Selected, Focused, Disabled, HasChildren bool
}
type TreeOpts[T any] struct {
    ItemKey, ItemLabel, ItemTestID func(T) string
    GetChildren func(T) []T; IsExpandable, ItemDisabled func(T) bool
    Scroll *ui.ScrollState; RowHeight, ViewportHeight float32; Overscan int
    Disabled, Loop bool; SelectionMode focus.SelectionMode; TypeaheadReset time.Duration
    Label, Description, TestID string
    OnActivate func(T); OnChange func([]T); OnExpandChange func(T, bool)
}
type TreeState[T any] struct { /* unexported */ }
func NewTreeState[T any](mode focus.SelectionMode, initialExpanded ...T) *TreeState[T]
func NewKeyedTreeState[T any](mode focus.SelectionMode, key func(T) string, initialExpanded ...T) *TreeState[T]
func (s *TreeState[T]) Selection() *focus.SelectionModel[T]
func (s *TreeState[T]) SetItemKey(key func(T) string)
func (s *TreeState[T]) Expand(item T) bool; func (s *TreeState[T]) Collapse(item T) bool
func (s *TreeState[T]) Toggle(item T) bool; func (s *TreeState[T]) IsExpanded(item T) bool
func (s *TreeState[T]) ExpandAll(roots []T, getChildren func(T) []T); func (s *TreeState[T]) CollapseAll()
func (s *TreeState[T]) ExpandedItems() []T; func (s *TreeState[T]) Reveal(item T)
func (s *TreeState[T]) Version(c *ui.Ctx) uint64
```

---

## Package `kit/nav`

Import path: `github.com/ekesti/etch/kit/nav` :badge[L3 Kit]{variant="info"} · Guide: [Kit Collections & Nav](../guides/motion-and-kit/kit-collections-and-nav.md)

::param-field
+++
name = "nav.Tabs"
lang = "go"
type = 'func Tabs[T any](c *ui.Ctx, active *ui.State[T], items []T, render func(*ui.Ctx, TabsAPI[T]), opts ...TabsOpts[T])'
+++
Scope-isolated `RoleTabList` + `Panel` transitions (`TabAutomatic` or `TabManual`).
::

::param-field
+++
name = "nav.Segmented"
lang = "go"
type = 'func Segmented[T any](c *ui.Ctx, active *ui.State[T], items []T, render func(*ui.Ctx, SegmentedParts[T]), opts ...SegmentedOpts[T]) ui.Handle'
+++
`RoleRadioGroup` segmented control with lazy spring-animated floating `Indicator()`.
::

::param-field
+++
name = "nav.Breadcrumb"
lang = "go"
type = 'func Breadcrumb[T any](c *ui.Ctx, items []T, render func(*ui.Ctx, ui.Handle, T, BreadcrumbItemState), opts ...BreadcrumbOpts[T]) ui.Handle'
+++
`RoleNavigation` trail marking last item `CurrentPage` with optional separators.
::

::param-field
+++
name = "nav.Toolbar"
lang = "go"
type = 'func Toolbar(c *ui.Ctx, body func(tb *ToolbarScope), opts ...ToolbarOpts) ui.Handle'
+++
`RoleToolbar` with roving focus over heterogeneous controls registered via `tb.Item(h)` and `tb.Separator(c)`.
::

```go [kit_nav.go]
type TabActivationMode uint8 // TabAutomatic, TabManual
type TabState struct { Selected, Focused, Disabled bool; Index, Count int }
type TabPanelState struct { Shown, Entering, Exiting bool; Progress ui.Float }
type TabsOpts[T any] struct {
    Orientation focus.Orientation; Activation TabActivationMode
    NoLoop, RTL, Disabled, KeepMounted bool
    ItemKey, ItemLabel, ItemTestID func(T) string; ItemDisabled func(T) bool
    Transition ui.TransitionSpec; Label, Description, TestID string; OnChange func(T)
}
type TabsAPI[T any] struct { /* unexported */ }
func (a TabsAPI[T]) Active() T
func (a TabsAPI[T]) TabList(c *ui.Ctx, body func(renderTabItems func(func(*ui.Ctx, ui.Handle, T, TabState)))) ui.Handle
func (a TabsAPI[T]) Panel(c *ui.Ctx, item T, body func(*ui.Ctx, ui.Handle, TabPanelState))

type SegmentedItemState struct { Selected, Focused, FocusVisible, Disabled bool; Index, Count int }
type SegmentedOpts[T any] struct {
    Orientation focus.Orientation; NoLoop, RTL, Disabled bool
    ItemKey, ItemLabel, ItemTestID func(T) string; ItemDisabled func(T) bool
    Label, Description, TestID string; DescribedBy []*ui.Ref
    Spring ui.SpringSpec; OnChange func(T)
}
type SegmentedParts[T any] struct {
    Root ui.Handle; IndicatorX, IndicatorY, IndicatorW, IndicatorH float32
    HasIndicator bool; Active T
}
func (p SegmentedParts[T]) Indicator() ui.Handle
func (p SegmentedParts[T]) RenderItems(itemRender func(*ui.Ctx, ui.Handle, T, SegmentedItemState))

type BreadcrumbItemState struct { Index, Count int; IsCurrent, Disabled bool }
type BreadcrumbOpts[T any] struct {
    Label, Description, TestID string; ItemLabel, ItemTestID func(T) string
    ItemDisabled func(T) bool; OnNavigate func(item T, index int)
    RenderSeparator func(c *ui.Ctx, index int)
}

type ToolbarOpts struct { Orientation focus.Orientation; NoLoop, RTL bool; Label, TestID string }
type ToolbarScope struct { /* unexported */ }
func (tb *ToolbarScope) Item(h ui.Handle, disabled ...bool) ui.Handle
func (tb *ToolbarScope) Separator(c *ui.Ctx) ui.Handle
```

---

## Package `kit/overlay`

Import path: `github.com/ekesti/etch/kit/overlay` :badge[L3 Kit]{variant="info"} :badge[Portals & OS Flyouts]{variant="accent"} · Guide: [Kit Overlays & Focus](../guides/motion-and-kit/kit-overlays-and-focus.md)

### Variables & Component Functions

::param-field
+++
name = "overlay.TooltipGroup"
lang = "go"
type = 'var TooltipGroup ui.ContextKey[*focus.HoverDelayGroup]'
+++
Context key coordinating hover warmup/handoff across sibling tooltips.
::

::param-field
+++
name = "overlay.ProvideTooltipGroup"
lang = "go"
type = 'func ProvideTooltipGroup(c *ui.Ctx, opts focus.HoverDelayOpts, body func())'
+++
Retains and provides a `*focus.HoverDelayGroup` for descendant tooltips.
::

::param-field
+++
name = "overlay.Dialog"
lang = "go"
type = 'func Dialog(c *ui.Ctx, open *ui.State[bool], render func(*ui.Ctx, DialogParts), opts ...DialogOpts)'
+++
Modal (or `NonModal`) `RoleDialog` with backdrop, focus trap, :kbd[Escape] and outside-click dismiss, and focus restoration.
::

::param-field
+++
name = "overlay.AlertDialog"
lang = "go"
type = 'func AlertDialog(c *ui.Ctx, open *ui.State[bool], render func(*ui.Ctx, DialogParts), opts ...DialogOpts)'
+++
Assertive `RoleAlertDialog` where outside click does not dismiss by default.
::

::param-field
+++
name = "overlay.Sheet"
lang = "go"
type = 'func Sheet(c *ui.Ctx, open *ui.State[bool], side SheetSide, render func(*ui.Ctx, DialogParts), opts ...DialogOpts)'
+++
Edge-docked drawer (`SheetRight`, `SheetLeft`, `SheetTop`, `SheetBottom`).
::

::param-field
+++
name = "overlay.Popover"
lang = "go"
type = 'func Popover(c *ui.Ctx, open *ui.State[bool], renderTrigger func(c *ui.Ctx, h ui.Handle, open bool), renderContent func(c *ui.Ctx, p PopoverContent), opts ...PopoverOpts) ui.Handle'
+++
Anchored portal overlay toggled by a built-in trigger button.
::

::param-field
+++
name = "overlay.AttachPopover"
lang = "go"
type = 'func AttachPopover(c *ui.Ctx, el ui.Handle, open *ui.State[bool], renderContent func(c *ui.Ctx, p PopoverContent), opts ...PopoverOpts) ui.Handle'
+++
Attaches anchored portal popover trigger behavior and overlay rendering to an existing `ui.Handle`.
::

::param-field
+++
name = "overlay.Tooltip"
lang = "go"
type = 'func Tooltip(c *ui.Ctx, renderTrigger func(c *ui.Ctx, h ui.Handle), renderTip func(c *ui.Ctx, h ui.Handle, st OverlayState), opts ...TooltipOpts) ui.Handle'
+++
Virtual-clock hover & keyboard-focus `RoleTooltip` with `DescribedBy` linkage and a built-in trigger container.
::

::param-field
+++
name = "overlay.AttachTooltip"
lang = "go"
type = 'func AttachTooltip(c *ui.Ctx, el ui.Handle, renderTip func(c *ui.Ctx, h ui.Handle, st OverlayState), opts ...TooltipOpts) ui.Handle'
+++
Attaches virtual-clock hover & keyboard-focus `RoleTooltip` with `DescribedBy` linkage directly to an existing `ui.Handle`.
::

::param-field
+++
name = "overlay.Menu"
lang = "go"
type = 'func Menu(c *ui.Ctx, open *ui.State[bool], items []MenuItem, renderTrigger func(*ui.Ctx, ui.Handle, bool), renderItem func(*ui.Ctx, ui.Handle, MenuItem, MenuRenderItemState), opts ...MenuOpts) ui.Handle'
+++
Dropdown menu (actions, submenus, typeahead, OS `Flyout`).
::

::param-field
+++
name = "overlay.ContextMenu"
lang = "go"
type = 'func ContextMenu(c *ui.Ctx, items []MenuItem, renderTarget func(c *ui.Ctx, h ui.Handle), renderItem func(c *ui.Ctx, h ui.Handle, item MenuItem, st MenuRenderItemState), opts ...ContextMenuOpts) ui.Handle'
+++
Secondary-click / :kbd[Shift+F10] context menu wrapper (`OnNativeOpen` or `Flyout`).
::

::param-field
+++
name = "overlay.AttachContextMenu"
lang = "go"
type = 'func AttachContextMenu(c *ui.Ctx, el ui.Handle, items []MenuItem, renderItem func(c *ui.Ctx, h ui.Handle, item MenuItem, st MenuRenderItemState), opts ...ContextMenuOpts) ui.Handle'
+++
Attaches secondary-click / :kbd[Shift+F10] context menu behavior (`OnNativeOpen` or `Flyout`) directly to an existing `ui.Handle`.
::

::param-field
+++
name = "overlay.PopupContextMenu"
lang = "go"
type = 'func PopupContextMenu(c *ui.Ctx, opts PopupContextMenuOpts)'
+++
Renders a controlled context-menu overlay anchored at window DIP coordinates (`opts.X`, `opts.Y`) relative to `opts.Target` without wrapping the target node.
::

::param-field
+++
name = "overlay.MenuBar"
lang = "go"
type = 'func MenuBar(c *ui.Ctx, sections []MenuBarSection, renderTrigger func(*ui.Ctx, MenuBarTriggerParts), renderItem func(*ui.Ctx, ui.Handle, MenuItem, MenuRenderItemState), opts ...MenuBarOpts) ui.Handle'
+++
Horizontal `RoleMenuBar` with hover-switch & OS `Flyout`.
::

::param-field
+++
name = "overlay.EditMenuItems"
lang = "go"
type = 'func EditMenuItems(enabled func(cmd string) bool, run func(cmd string)) []MenuItem'
+++
Standard Cut/Copy/Paste/Select All menu items with platform shortcuts.
::

::param-field
+++
name = "overlay.Toaster"
lang = "go"
type = 'func Toaster(c *ui.Ctx, store *ToastStore, renderToast func(*ui.Ctx, ToastParts), opts ...ToasterOpts)'
+++
Pass-through toast portal with single-deadline timers, hover/focus pause, and `Presence` transitions.
::

### Key Types, Enums & `ToastStore`

```go [kit_overlay.go]
type OverlayState struct { Open, Entering, Exiting, InFlyout, HasMaterial bool; Progress ui.Float }
type SheetSide uint8     // SheetRight, SheetLeft, SheetTop, SheetBottom
type CtrlClickMode uint8 // CtrlClickAuto, CtrlClickEnable, CtrlClickDisable
type MenuCloseMode uint8 // MenuCloseDefault, MenuCloseAlways, MenuCloseNever
type MenuItemKind uint8  // MenuAction, MenuCheckbox, MenuRadio, MenuSeparator, MenuGroup, MenuSubmenu, MenuPalette

type DialogParts struct {
    Backdrop, Panel ui.Handle; State OverlayState
    Close func(); SetInitialFocus func(*ui.Ref)
}
type DialogOpts struct {
    Label, Description, TestID string
    Alert, NonModal, NoDismissOnOutside, NoDismissOnEscape, NoFocusTrap bool
    InitialFocus, ReturnFocus *ui.Ref; ZOrder int32; Transition ui.TransitionSpec
    OnBeforeDismiss func(ui.DismissReason) bool; OnDismiss func(ui.DismissReason)
}

type PopoverContent struct { Handle ui.Handle; State OverlayState; TriggerKey ui.NodeKey; Close func() }
type PopoverOpts struct {
    Anchor ui.AnchorOpts; ZOrder int32
    Modal, Disabled, NoDismissOnOutside, NoDismissOnEscape, FocusTrap bool
    HasPopup input.AccessPopup; Label, Description, TestID string; Transition ui.TransitionSpec
    OnBeforeDismiss func(ui.DismissReason) bool; OnDismiss func(ui.DismissReason)
}

type TooltipOpts struct {
    Group *focus.HoverDelayGroup
    OpenDelay, CloseDelay, BridgeGrace time.Duration; HasOpenDelay, HasCloseDelay, Interactive, Disabled bool
    ZOrder int32; Anchor ui.AnchorOpts; Label, Description, TestID string; Transition ui.TransitionSpec
}

type MenuItem struct {
    ID string; Kind MenuItemKind; Label, Shortcut, GroupLabel string
    Disabled, Checked bool; Swatch ui.Color; Children []MenuItem; Data any
    OnSelect func(); OnSelectEvent func(*ui.InputEvent)
}
type MenuRenderItemState struct {
    Highlighted, Focused, Disabled, Checked, SubmenuOpen bool
    PaletteIndex int; SelectSwatch func(swatchIndex int); Index, Count int
}
type MenuOpts struct {
    Anchor ui.AnchorOpts; ZOrder int32; Disabled, NoLoop bool
    CloseOnSelect MenuCloseMode; SubmenuSide ui.AnchorSide; TypeaheadReset time.Duration
    Label, Description, TestID string; Transition ui.TransitionSpec
    Flyout, FlyoutMaterial, FlyoutFadeIn bool; FlyoutRadius, FlyoutSubmenuPad float32
    RenderContainer func(*ui.Ctx, ui.Handle, OverlayState)
    OnSelect func(MenuItem); OnOpenChange func(bool)
    OnBeforeDismiss func(focus.DismissReason) bool; OnDismiss func(focus.DismissReason)
}
type ContextMenuOpts struct {
    Open *ui.State[bool]; NonFocusable, Disabled, NoLoop bool; ZOrder int32
    CloseOnSelect MenuCloseMode; SubmenuSide ui.AnchorSide; TypeaheadReset time.Duration
    Label, Description, TestID string; CtrlClick CtrlClickMode; Transition ui.TransitionSpec
    Flyout, FlyoutMaterial, FlyoutFadeIn bool; FlyoutRadius, FlyoutSubmenuPad float32
    RenderContainer func(*ui.Ctx, ui.Handle, OverlayState)
    OnNativeOpen func(x, y float32) bool; OnSelect func(MenuItem); OnOpenChange func(bool)
    OnBeforeDismiss func(focus.DismissReason) bool; OnDismiss func(focus.DismissReason)
}
type PopupContextMenuOpts struct {
    ContextMenuOpts
    X, Y float32; Target *ui.Ref; TargetBounds geom.RectF
    Items []MenuItem; RenderItem func(*ui.Ctx, ui.Handle, MenuItem, MenuRenderItemState)
}
type MenuBarSection struct { ID, Label string; Disabled bool; Items []MenuItem }
type MenuBarTriggerParts struct { Handle ui.Handle; Section MenuBarSection; Index int; Open bool }
type MenuBarOpts struct {
    ZOrder int32; CloseOnSelect MenuCloseMode; NoLoop bool; SubmenuSide ui.AnchorSide
    TypeaheadReset time.Duration; Label, Description, TestID string; Transition ui.TransitionSpec
    Flyout, FlyoutMaterial, FlyoutFadeIn bool; FlyoutRadius, FlyoutSubmenuPad float32
    RenderContainer func(*ui.Ctx, ui.Handle, OverlayState)
    OnSelect func(MenuBarSection, MenuItem); OnOpenChange func(activeIndex int)
}

type ToastSeverity uint8 // ToastInfo, ToastSuccess, ToastWarning, ToastError
type ToastPosition uint8 // ToastBottomRight, ToastBottomLeft, ToastTopRight, ToastTopLeft, ToastTopCenter, ToastBottomCenter
type ToastSpec struct {
    Title, Description string; Severity ToastSeverity; Duration time.Duration
    Data any; NonDismissible bool; OnDismiss func()
}
type ToastItem struct { ID uint64; Spec ToastSpec; Elapsed time.Duration; Paused bool }
type ToastParts struct { Handle ui.Handle; Item ToastItem; State OverlayState; Dismiss func() }
type ToasterOpts struct {
    MaxVisible int; ZOrder int32; NoModalExempt, NoPauseOnHover, NoPauseOnFocus bool
    Position ToastPosition; Margin ui.Edge; Gap float32
    Label, TestID string; Transition ui.TransitionSpec
}
type ToastStore struct { /* thread-safe reactive toast queue */ }
func NewToastStore() *ToastStore
func (s *ToastStore) Push(spec ToastSpec) uint64
func (s *ToastStore) Update(id uint64, spec ToastSpec) bool
func (s *ToastStore) Dismiss(id uint64); func (s *ToastStore) DismissAll()
func (s *ToastStore) Pause(id uint64, paused bool); func (s *ToastStore) Step(dt time.Duration)
func (s *ToastStore) Items(c *ui.Ctx) []ToastItem; func (s *ToastStore) Len() int
```

---

## Package `kit/pane`

Import path: `github.com/ekesti/etch/kit/pane` :badge[L3 Kit]{variant="info"} · Guide: [Scroll & Pan](../guides/motion-and-kit/scroll-and-pan.md)

::param-field
+++
name = "pane.SplitPane"
lang = "go"
type = 'func SplitPane(c *ui.Ctx, ratio *ui.State[float32], renderFirst func(*ui.Ctx, ui.Handle), renderSecond func(*ui.Ctx, ui.Handle), renderSash func(*ui.Ctx, ui.Handle, SashState), opts ...SplitPaneOpts) ui.Handle'
+++
Resizable two-pane ARIA splitter.
::

::param-field
+++
name = "pane.ScrollArea"
lang = "go"
type = 'func ScrollArea(c *ui.Ctx, scroll *ui.ScrollState, renderContent func(*ui.Ctx), opts ...ScrollAreaOpts) ui.Handle'
+++
Clipped GPU-scrollable viewport with headless or built-in overlay scrollbars driven by `ui.ScrollState`.
::

```go [kit_pane.go]
type SashState struct { Ratio float32; Dragging, Hovered, Focused, Collapsed bool; Index int }
type SplitPaneOpts struct {
    Orientation focus.Orientation
    MinFirst, MinSecond, MinRatio, MaxRatio, SashSize, Step, LargeStep, DefaultRatio float32
    Collapsible, Disabled bool; Label, Description, TestID string
    OnChange, OnDragEnd func(float32)
}

type ScrollbarOrientation uint8 // ScrollVertical, ScrollHorizontal
type ScrollbarParts struct {
    Orientation ScrollbarOrientation; Track, Thumb ui.Handle
    Progress, Opacity ui.Float; ThumbSize, ThumbOffset, MaxOffset float32
    Visible, Dragging, Hovered, Active bool
}
type ScrollbarStyle struct {
    Enabled bool; ThumbColor, HoverColor, TrackColor ui.Color
    Thickness, HoverThickness, Inset, EndInset, Radius float32
    AutoHide bool; IdleDelay, FadeDuration time.Duration; ReserveGutter bool
}
type ScrollAreaOpts struct {
    Axes ui.ScrollAxes; Dir ui.Dir; MinThumbSize, ScrollbarSize float32
    ScrollOpts ui.ScrollOpts; Scrollbar ScrollbarStyle
    Label, Description, TestID string
    RenderVBar, RenderHBar func(*ui.Ctx, ScrollbarParts)
}
```

---

## Package `kit/focus`

Import path: `github.com/ekesti/etch/kit/focus` :badge[L3 Kit]{variant="info"} · Guide: [Kit Overlays & Focus](../guides/motion-and-kit/kit-overlays-and-focus.md)

::param-field
+++
name = "focus.DismissReason"
lang = "go"
type = 'type DismissReason = ui.DismissReason'
+++
Aliases `ui.DismissReason` (`DismissProgrammatic`, `DismissEscape`, `DismissOutside`, `DismissSelection`, `DismissBlur`).
::

::param-field
+++
name = "focus.NewRovingController"
lang = "go"
type = 'func NewRovingController(opts RovingOpts, activeIndex ...int) *RovingController'
+++
Creates a WAI-ARIA roving tabindex controller with keyboard navigation (`HandleKey`, `Move`, `FirstEnabled`, `LastEnabled`) and virtual list support (`BeginVirtual`).
::

::param-field
+++
name = "focus.NewSelectionModel"
lang = "go"
type = 'func NewSelectionModel[T any](mode SelectionMode, initial ...T) *SelectionModel[T]'
+++
Creates a reactive single-, multi-, or range-selection model for comparable item types `T`.
::

::param-field
+++
name = "focus.NewKeyedSelectionModel"
lang = "go"
type = 'func NewKeyedSelectionModel[T any](mode SelectionMode, key func(T) string, initial ...T) *SelectionModel[T]'
+++
Creates a reactive selection model keyed by `key(item)` for non-comparable item types `T`.
::

::param-field
+++
name = "focus.Typeahead"
lang = "go"
type = 'type Typeahead struct { ResetDelay time.Duration }'
+++
WAI-ARIA buffered prefix typeahead matcher (`MatchKey`, `MatchText`, `Clear`).
::

::param-field
+++
name = "focus.NewHoverDelayGroup"
lang = "go"
type = 'func NewHoverDelayGroup(opts ...HoverDelayOpts) *HoverDelayGroup'
+++
Creates a shared hover-delay warmup/cooldown group for coordinating sibling tooltip delays.
::

```go [kit_focus.go]
// DismissReason aliases ui.DismissReason:
type DismissReason = ui.DismissReason
const (DismissProgrammatic, DismissEscape, DismissOutside, DismissSelection, DismissBlur)

type Orientation uint8   // Horizontal, Vertical, Both
type SelectionMode uint8 // SelectionSingle, SelectionMultiple, SelectionNone

// Roving tabindex controller:
type RovingOpts struct { Orientation Orientation; Loop, RTL bool; PageStep int }
type RovingController struct { /* unexported */ }
func NewRovingController(opts RovingOpts, activeIndex ...int) *RovingController
func (r *RovingController) Begin(count int)
func (r *RovingController) BeginVirtual(count int, isDisabled func(int) bool)
func (r *RovingController) Register(i int, ref *ui.Ref, disabled bool)
func (r *RovingController) SetOpts(opts RovingOpts)
func (r *RovingController) Count() int; func (r *RovingController) RefAt(i int) *ui.Ref
func (r *RovingController) ActiveIndex() int; func (r *RovingController) TrackActive(c *ui.Ctx) int
func (r *RovingController) SetActive(i int); func (r *RovingController) FocusItem(i int) bool
func (r *RovingController) TabIndex(c *ui.Ctx, i int) int
func (r *RovingController) FirstEnabled() (int, bool); func (r *RovingController) LastEnabled() (int, bool)
func (r *RovingController) Move(cur, step int) (int, bool)
func (r *RovingController) HandleKey(c *ui.Ctx, cur int, ev *ui.InputEvent) (int, bool)

// Reactive single/multi/range selection model:
type SelectionModel[T any] struct { /* unexported */ }
func NewSelectionModel[T any](mode SelectionMode, initial ...T) *SelectionModel[T]
func NewKeyedSelectionModel[T any](mode SelectionMode, key func(T) string, initial ...T) *SelectionModel[T]
func (m *SelectionModel[T]) Mode() SelectionMode; func (m *SelectionModel[T]) SetMode(mode SelectionMode)
func (m *SelectionModel[T]) HasKey() bool; func (m *SelectionModel[T]) SetKey(key func(T) string)
func (m *SelectionModel[T]) SetOnChange(fn func([]T))
func (m *SelectionModel[T]) Version(c *ui.Ctx) uint64
func (m *SelectionModel[T]) Count() int; func (m *SelectionModel[T]) Items() []T
func (m *SelectionModel[T]) First() (T, bool); func (m *SelectionModel[T]) IsSelected(item T) bool
func (m *SelectionModel[T]) Select(item T); func (m *SelectionModel[T]) Deselect(item T)
func (m *SelectionModel[T]) Toggle(item T); func (m *SelectionModel[T]) SetSelected(items ...T)
func (m *SelectionModel[T]) Clear()
func (m *SelectionModel[T]) SelectAll(ordered []T, disabled func(T) bool)
func (m *SelectionModel[T]) SelectFromAnchor(ordered []T, target T, disabled func(T) bool)
func (m *SelectionModel[T]) SelectRange(ordered []T, from, to T) bool
func (m *SelectionModel[T]) HandleClick(ordered []T, target T, mods input.Modifiers, disabled func(T) bool) bool

// WAI-ARIA buffered prefix typeahead:
type Typeahead struct { ResetDelay time.Duration /* unexported */ }
func (t *Typeahead) Clear()
func (t *Typeahead) MatchKey(ev *ui.InputEvent, count, start int, label func(int) string, disabled func(int) bool) (int, bool)
func (t *Typeahead) MatchText(s string, now time.Duration, count, start int, label func(int) string, disabled func(int) bool) (int, bool)

// Shared hover-delay warmup/cooldown group:
type HoverDelayOpts struct { OpenDelay, CloseDelay, SkipDelay time.Duration }
type HoverDelayGroup struct { /* unexported */ }
func NewHoverDelayGroup(opts ...HoverDelayOpts) *HoverDelayGroup
func (g *HoverDelayGroup) AllocID() uint64
func (g *HoverDelayGroup) Activate(id uint64); func (g *HoverDelayGroup) Deactivate(id uint64, now time.Duration)
func (g *HoverDelayGroup) ActiveID(c *ui.Ctx) uint64
func (g *HoverDelayGroup) OpenDelay() time.Duration; func (g *HoverDelayGroup) CloseDelay() time.Duration
func (g *HoverDelayGroup) EffectiveOpenDelay(now time.Duration) time.Duration
func (g *HoverDelayGroup) IsWarm(now time.Duration) bool
```

---

## See Also

- [API Reference Hub & Conventions](./index.md)
- [Package Map & Import Rules](./packages.md)
- [Core & UI API Reference](./etch-and-ui-api.md)
- [Motion & UITest API Reference](./motion-and-testing-api.md)
- [Graphics, System, Native & i18n API Reference](./gfx-sys-native-api.md)
- [L3 Kit Overview](../guides/motion-and-kit/kit-overview.md) · [Controls & Edit](../guides/motion-and-kit/kit-controls-and-edit.md) · [Collections & Nav](../guides/motion-and-kit/kit-collections-and-nav.md)
- [Overlays & Focus](../guides/motion-and-kit/kit-overlays-and-focus.md) · [Scroll & Panes](../guides/motion-and-kit/scroll-and-pan.md)
