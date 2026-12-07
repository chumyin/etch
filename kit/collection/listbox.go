package collection

import (
	"fmt"
	"time"

	"github.com/ekesti/etch/kit/focus"
	"github.com/ekesti/etch/rt/motion"
	"github.com/ekesti/etch/sys/input"
	"github.com/ekesti/etch/ui"
)

// ListboxItemState describes the live per-item state passed to Listbox and
// Select option render callbacks.
type ListboxItemState[T any] struct {
	Selected bool
	Focused  bool
	Disabled bool
	Index    int
	Count    int
}

// ListboxOpts configures a headless Listbox with roving focus, typeahead, and
// single or multi-item selection.
type ListboxOpts[T comparable] struct {
	Orientation    focus.Orientation
	SelectionMode  focus.SelectionMode
	Selection      *focus.SelectionModel[T]
	Loop           *bool
	Disabled       bool
	Invalid        bool
	ItemDisabled   func(T) bool
	ItemLabel      func(T) string
	ItemTestID     func(T) string
	Label          string
	Description    string
	TestID         string
	DescribedBy    []*ui.Ref
	ErrorMessage   []*ui.Ref
	TypeaheadReset time.Duration
	OnChange       func([]T)
	OnActivate     func(T)
}

type listboxController[T comparable] struct {
	roving     *focus.RovingController
	ta         focus.Typeahead
	focusedIdx *ui.State[int]
	ownSel     *focus.SelectionModel[T]
	prevActive T
	hasActive  bool
}

func resolveItemLabel[T any](item T, fn func(T) string) string {
	if fn != nil {
		return fn(item)
	}
	if s, ok := any(item).(string); ok {
		return s
	}
	return fmt.Sprint(item)
}

func indexOfItem[T comparable](items []T, target T) int {
	for i, it := range items {
		if it == target {
			return i
		}
	}
	return -1
}

// Listbox renders a headless, WAI-ARIA compliant single- or multi-select list
// inside an isolated ui.Scope with roving focus, typeahead search, Shift-range,
// Ctrl/Cmd-toggle, and Arrow/Home/End/PageUp/PageDown/Enter/Space keyboarding.
func Listbox[T comparable](
	c *ui.Ctx,
	active *ui.State[T],
	items []T,
	render func(c *ui.Ctx, h ui.Handle, item T, st ListboxItemState[T]),
	opts ...ListboxOpts[T],
) ui.Handle {
	var o ListboxOpts[T]
	if len(opts) > 0 {
		o = opts[0]
	}
	orient := o.Orientation
	if orient == 0 {
		orient = focus.Vertical
	}
	loop := false
	if o.Loop != nil {
		loop = *o.Loop
	}

	var root ui.Handle
	ui.ScopeWhen(c, true, func(c *ui.Ctx) {
		rovingOpts := focus.RovingOpts{
			Orientation: orient,
			Loop:        loop,
		}

		ctrl := ui.Use(c, func() *listboxController[T] {
			initIdx := 0
			if active != nil {
				if idx := indexOfItem(items, active.Peek()); idx >= 0 {
					initIdx = idx
				}
			}
			var own *focus.SelectionModel[T]
			if o.Selection == nil {
				if active != nil {
					if idx := indexOfItem(items, active.Peek()); idx >= 0 {
						own = focus.NewSelectionModel[T](o.SelectionMode, items[idx])
					} else {
						own = focus.NewSelectionModel[T](o.SelectionMode)
					}
				} else {
					own = focus.NewSelectionModel[T](o.SelectionMode)
				}
			}
			return &listboxController[T]{
				roving:     focus.NewRovingController(rovingOpts, initIdx),
				focusedIdx: ui.NewState(-1),
				ownSel:     own,
			}
		})
		ctrl.roving.SetOpts(rovingOpts)
		if o.TypeaheadReset > 0 {
			ctrl.ta.ResetDelay = o.TypeaheadReset
		}

		sel := o.Selection
		if sel == nil {
			sel = ctrl.ownSel
			sel.SetMode(o.SelectionMode)
			sel.SetOnChange(o.OnChange)
		}
		selMode := sel.Mode()

		if active != nil {
			curActive := active.Get(c)
			if !ctrl.hasActive || ctrl.prevActive != curActive {
				ctrl.prevActive = curActive
				ctrl.hasActive = true
				if idx := indexOfItem(items, curActive); idx >= 0 {
					if selMode == focus.SelectionSingle && !sel.IsSelected(curActive) {
						sel.Select(curActive)
					}
					ctrl.roving.SetActive(idx)
				}
			}
		}

		_ = sel.Version(c)
		focusedIdx := ctrl.focusedIdx.Get(c)

		count := len(items)
		ctrl.roving.Begin(count)

		isItemDisabled := func(i int) bool {
			if i < 0 || i >= count {
				return true
			}
			return o.Disabled || (o.ItemDisabled != nil && o.ItemDisabled(items[i]))
		}
		itemLabelAt := func(i int) string {
			if i < 0 || i >= count {
				return ""
			}
			return resolveItemLabel(items[i], o.ItemLabel)
		}

		for i := range count {
			ctrl.roving.Register(i, nil, isItemDisabled(i))
		}

		syncActiveFromSel := func() {
			if active != nil {
				if first, ok := sel.First(); ok {
					ctrl.prevActive = first
					ctrl.hasActive = true
					active.Set(first)
				}
			}
			if o.Selection != nil && o.OnChange != nil {
				o.OnChange(sel.Items())
			}
		}

		if orient == focus.Horizontal {
			root = ui.Row(c)
		} else {
			root = ui.Col(c)
		}

		var listStates input.AccessStates
		switch orient {
		case focus.Horizontal:
			listStates |= input.AccessHorizontal
		case focus.Both:
			listStates |= input.AccessHorizontal | input.AccessVertical
		default:
			listStates |= input.AccessVertical
		}
		if o.Disabled {
			listStates |= input.AccessDisabled
		}
		if selMode == focus.SelectionMultiple {
			listStates |= input.AccessMultiselectable
		}

		root = root.
			Disabled(o.Disabled).
			Access(ui.Access{
				Role:        input.RoleList,
				Label:       o.Label,
				Description: o.Description,
				TestID:      o.TestID,
				States:      listStates,
			})

		root.Body(func() {
			if render == nil {
				return
			}
			for i, itemVal := range items {
				idx := i
				item := itemVal
				dis := isItemDisabled(idx)
				selected := selMode != focus.SelectionNone && sel.IsSelected(item)
				focused := focusedIdx == idx
				lbl := itemLabelAt(idx)

				var itemStates input.AccessStates
				if dis {
					itemStates |= input.AccessDisabled
				} else {
					itemStates |= input.AccessFocusable
				}
				if selMode != focus.SelectionNone {
					itemStates |= input.AccessSelectable
				}
				if selected {
					itemStates |= input.AccessSelected | input.AccessChecked
				}

				var actions input.AccessActions
				if !dis {
					actions = input.ActionPress
				}

				commitPress := func() {
					if dis {
						return
					}
					if selMode == focus.SelectionMultiple {
						sel.Toggle(item)
					} else if selMode == focus.SelectionSingle {
						sel.Select(item)
					}
					syncActiveFromSel()
					if o.OnActivate != nil {
						o.OnActivate(item)
					}
				}

				var itemTestID string
				if o.ItemTestID != nil {
					itemTestID = o.ItemTestID(item)
				}
				ui.Key(c, idx, func() {
					itemRef := ui.UseRef(c)
					h := ui.Row(c).
						Ref(itemRef).
						Focusable().
						TabIndex(ctrl.roving.TabIndex(c, idx)).
						Disabled(dis).
						Access(ui.Access{
							Role:     input.RoleListItem,
							Label:    lbl,
							TestID:   itemTestID,
							PosInSet: idx + 1,
							SetSize:  count,
							States:   itemStates,
							Actions:  actions,
							OnAction: func(kind input.AccessActionKind, _ input.SurfaceEvent) bool {
								if dis || kind != input.AccessPress {
									return false
								}
								ctrl.roving.FocusItem(idx)
								commitPress()
								return true
							},
						}).
						OnFocus(func(bool) {
							ctrl.roving.SetActive(idx)
							ctrl.focusedIdx.Set(idx)
						}).
						OnBlur(func() {
							if ctrl.focusedIdx.Peek() == idx {
								ctrl.focusedIdx.Set(-1)
							}
						}).
						Input(func() ui.Input {
							var downMods input.Modifiers
							return ui.Input{
								OnPointerDown: func(ev *ui.InputEvent) {
									downMods = ev.Mods
								},
								OnClick: func(ev *ui.InputEvent) {
									mods := ev.Mods | downMods
									downMods = 0
									if dis {
										return
									}
									ctrl.roving.FocusItem(idx)
									if selMode != focus.SelectionNone {
										if sel.HandleClick(items, item, mods, o.ItemDisabled) {
											syncActiveFromSel()
										}
									}
									if o.OnActivate != nil && (selMode == focus.SelectionNone || ev.Clicks >= 2) {
										o.OnActivate(item)
									}
								},
							}
						}()).
						OnKeyDown(func(ev *ui.InputEvent) {
							if o.Disabled {
								return
							}
							shift := ev.Mods&input.ModShift != 0
							cmd := ev.Mods&(input.ModCtrl|input.ModSuper) != 0

							if nxt, moved := ctrl.roving.HandleKey(c, idx, ev); moved {
								ctrl.roving.RefAt(nxt).ScrollIntoView(ui.ScrollIntoOpts{Margin: ui.PadAll(4)})
								if shift && selMode == focus.SelectionMultiple {
									sel.SelectRange(items, items[nxt], o.ItemDisabled)
									syncActiveFromSel()
								}
								return
							}

							switch ev.Key {
							case input.KeyA:
								if cmd && selMode == focus.SelectionMultiple {
									sel.SelectAll(items, o.ItemDisabled)
									syncActiveFromSel()
									ev.StopPropagation()
								}
							case input.KeySpace:
								if !dis {
									if selMode == focus.SelectionMultiple {
										if shift {
											sel.SelectRange(items, item, o.ItemDisabled)
										} else {
											sel.Toggle(item)
										}
										syncActiveFromSel()
									} else if selMode == focus.SelectionSingle {
										sel.Select(item)
										syncActiveFromSel()
									}
									if o.OnActivate != nil && selMode != focus.SelectionMultiple {
										o.OnActivate(item)
									}
									ev.StopPropagation()
								}
							case input.KeyEnter:
								if !dis {
									if selMode == focus.SelectionMultiple {
										if shift {
											sel.SelectRange(items, item, o.ItemDisabled)
										} else if cmd {
											sel.Toggle(item)
										} else {
											sel.Select(item)
										}
										syncActiveFromSel()
									} else if selMode == focus.SelectionSingle {
										sel.Select(item)
										syncActiveFromSel()
									}
									if o.OnActivate != nil {
										o.OnActivate(item)
									}
									ev.StopPropagation()
								}
							default:
								if match, ok := ctrl.ta.MatchKey(ev, count, idx, itemLabelAt, isItemDisabled); ok {
									ctrl.roving.FocusItem(match)
									ctrl.roving.RefAt(match).ScrollIntoView(ui.ScrollIntoOpts{Margin: ui.PadAll(4)})
									ev.StopPropagation()
								}
							}
						})

					if !dis {
						h = h.Cursor(input.CursorPointer)
					}
					ctrl.roving.Register(idx, itemRef, dis)

					render(c, h, item, ListboxItemState[T]{
						Selected: selected,
						Focused:  focused,
						Disabled: dis,
						Index:    idx,
						Count:    count,
					})
				})
			}
		})
	})

	return root
}

// SelectOpts configures a headless dropdown Select trigger + listbox popup.
type SelectOpts[T any] struct {
	Placeholder     string
	Anchor          ui.AnchorOpts
	ZOrder          int32
	Transition      motion.TransitionSpec
	Disabled        bool
	ReadOnly        bool
	Invalid         bool
	ItemDisabled    func(T) bool
	ItemLabel       func(T) string
	ItemTestID      func(T) string
	Label           string
	Description     string
	TestID          string
	DescribedBy     []*ui.Ref
	ErrorMessage    []*ui.Ref
	TypeaheadReset  time.Duration
	OnChange        func(T)
	OnDismiss       func(focus.DismissReason)
	RenderContainer func(c *ui.Ctx, h ui.Handle, st ui.PresenceState)
}

type selectController[T comparable] struct {
	open                 *ui.State[bool]
	fallbackVal          *ui.State[T]
	roving               *focus.RovingController
	ta                   focus.Typeahead
	focusedIdx           *ui.State[int]
	controlsBuf          []*ui.Ref
	justDismissedOutside bool
	suppressNextClick    bool
	pendingFocus         int
}

// Select renders an accessible RolePopUpButton trigger paired with an anchored
// Listbox popup portal. Supports closed-trigger typeahead, Up/Down/Enter/Space
// opening, option selection, Escape dismissal, and trigger focus restoration.
func Select[T comparable](
	c *ui.Ctx,
	value *ui.State[T],
	items []T,
	renderTrigger func(c *ui.Ctx, h ui.Handle, cur T, hasVal bool, open bool),
	renderOption func(c *ui.Ctx, h ui.Handle, item T, st ListboxItemState[T]),
	opts ...SelectOpts[T],
) ui.Handle {
	var o SelectOpts[T]
	if len(opts) > 0 {
		o = opts[0]
	}
	anchor := o.Anchor
	if anchor == (ui.AnchorOpts{}) {
		anchor = ui.AnchorOpts{
			Side:   ui.AnchorBottom,
			Align:  ui.AnchorStart,
			Offset: 4,
			Margin: 8,
		}
	}

	var trigH ui.Handle
	ui.ScopeWhen(c, true, func(c *ui.Ctx) {
		ctrl := ui.Use(c, func() *selectController[T] {
			var zero T
			return &selectController[T]{
				open:         ui.NewState(false),
				fallbackVal:  ui.NewState(zero),
				roving:       focus.NewRovingController(focus.RovingOpts{Orientation: focus.Vertical, Loop: true}),
				focusedIdx:   ui.NewState(-1),
				controlsBuf:  make([]*ui.Ref, 1),
				pendingFocus: -1,
			}
		})
		trigRef := ui.UseRef(c)
		listRef := ui.UseRef(c)
		if o.TypeaheadReset > 0 {
			ctrl.ta.ResetDelay = o.TypeaheadReset
		}

		valState := value
		if valState == nil {
			valState = ctrl.fallbackVal
		}
		curVal := valState.Get(c)
		isOpen := ctrl.open.Get(c)
		focusedIdx := ctrl.focusedIdx.Get(c)

		if !isOpen {
			ctrl.controlsBuf[0] = nil
			ctrl.justDismissedOutside = false
		}

		count := len(items)
		curIdx := indexOfItem(items, curVal)
		hasVal := curIdx >= 0
		curLabel := ""
		if hasVal {
			curLabel = resolveItemLabel(curVal, o.ItemLabel)
		}

		isItemDisabled := func(i int) bool {
			if i < 0 || i >= count {
				return true
			}
			return o.Disabled || (o.ItemDisabled != nil && o.ItemDisabled(items[i]))
		}
		itemLabelAt := func(i int) string {
			if i < 0 || i >= count {
				return ""
			}
			return resolveItemLabel(items[i], o.ItemLabel)
		}
		firstEnabled := func() int {
			for i := range count {
				if !isItemDisabled(i) {
					return i
				}
			}
			return -1
		}
		lastEnabled := func() int {
			for i := count - 1; i >= 0; i-- {
				if !isItemDisabled(i) {
					return i
				}
			}
			return -1
		}

		openPopup := func(preferLast bool) {
			if o.Disabled || o.ReadOnly || count == 0 {
				return
			}
			target := -1
			if curIdx >= 0 && !isItemDisabled(curIdx) {
				target = curIdx
			} else if preferLast {
				target = lastEnabled()
			} else {
				target = firstEnabled()
			}
			if target >= 0 {
				ctrl.pendingFocus = target
				ctrl.roving.SetActive(target)
			}
			ctrl.open.Set(true)
		}

		closePopup := func(restoreFocus bool, reason ...focus.DismissReason) {
			ctrl.pendingFocus = -1
			wasOpen := ctrl.open.Peek()
			if wasOpen {
				ctrl.open.Set(false)
			}
			if restoreFocus {
				trigRef.Focus()
			}
			if wasOpen && len(reason) > 0 && o.OnDismiss != nil {
				o.OnDismiss(reason[0])
			}
		}

		commitIndex := func(idx int) {
			if o.Disabled || o.ReadOnly || isItemDisabled(idx) {
				return
			}
			next := items[idx]
			changed := !hasVal || valState.Peek() != next
			valState.Set(next)
			if changed && o.OnChange != nil {
				o.OnChange(next)
			}
			closePopup(true)
		}

		var trigStates input.AccessStates
		if o.Disabled {
			trigStates |= input.AccessDisabled
		} else {
			trigStates |= input.AccessFocusable
		}
		if o.ReadOnly {
			trigStates |= input.AccessReadOnly
		}
		if o.Invalid {
			trigStates |= input.AccessInvalid
		}
		if isOpen {
			trigStates |= input.AccessExpanded
		}

		var trigActions input.AccessActions
		if !o.Disabled && !o.ReadOnly {
			trigActions = input.ActionPress | input.ActionExpand | input.ActionCollapse
		}

		var trigErrMsg []*ui.Ref
		if o.Invalid {
			trigErrMsg = o.ErrorMessage
		}
		trigH = ui.Row(c).
			Ref(trigRef).
			Focusable().
			Disabled(o.Disabled).
			Access(ui.Access{
				Role:         input.RolePopUpButton,
				Label:        o.Label,
				Value:        curLabel,
				Placeholder:  o.Placeholder,
				Description:  o.Description,
				TestID:       o.TestID,
				States:       trigStates,
				Actions:      trigActions,
				HasPopup:     input.PopupListBox,
				Controls:     ctrl.controlsBuf,
				DescribedBy:  o.DescribedBy,
				ErrorMessage: trigErrMsg,
				OnAction: func(kind input.AccessActionKind, _ input.SurfaceEvent) bool {
					if o.Disabled || o.ReadOnly {
						return false
					}
					switch kind {
					case input.AccessPress:
						ctrl.suppressNextClick = false
						if ctrl.open.Peek() {
							closePopup(true)
						} else {
							openPopup(false)
						}
						return true
					case input.AccessExpand:
						ctrl.suppressNextClick = false
						openPopup(false)
						return true
					case input.AccessCollapse:
						ctrl.suppressNextClick = false
						closePopup(true)
						return true
					}
					return false
				},
			}).
			Input(ui.Input{
				OnPointerDown: func(ev *ui.InputEvent) {
					if ev.Button != 0 {
						return
					}
					if ctrl.justDismissedOutside {
						ctrl.suppressNextClick = true
						ctrl.justDismissedOutside = false
					} else {
						ctrl.suppressNextClick = false
					}
				},
				OnPointerCancel: func(*ui.InputEvent) {
					ctrl.suppressNextClick = false
				},
			}).
			OnClick(func(*ui.InputEvent) {
				if o.Disabled || o.ReadOnly {
					return
				}
				if ctrl.suppressNextClick {
					ctrl.suppressNextClick = false
					return
				}
				if ctrl.open.Peek() {
					closePopup(true)
				} else {
					openPopup(false)
				}
			}).
			OnKeyDown(func(ev *ui.InputEvent) {
				if o.Disabled || o.ReadOnly {
					return
				}
				switch ev.Key {
				case input.KeyDown, input.KeyEnter, input.KeySpace:
					if !ctrl.open.Peek() {
						ctrl.suppressNextClick = false
						openPopup(false)
						ev.StopPropagation()
					}
				case input.KeyUp:
					if !ctrl.open.Peek() {
						ctrl.suppressNextClick = false
						openPopup(true)
						ev.StopPropagation()
					}
				case input.KeyEscape:
					if ctrl.open.Peek() {
						ctrl.suppressNextClick = false
						closePopup(true, focus.DismissEscape)
						ev.StopPropagation()
					}
				default:
					if !ctrl.open.Peek() {
						start := max(curIdx, 0)
						if match, ok := ctrl.ta.MatchKey(ev, count, start, itemLabelAt, isItemDisabled); ok {
							next := items[match]
							changed := !hasVal || valState.Peek() != next
							valState.Set(next)
							if changed && o.OnChange != nil {
								o.OnChange(next)
							}
							ev.StopPropagation()
						}
					}
				}
			})

		if !o.Disabled {
			trigH = trigH.Cursor(input.CursorPointer)
		}

		if renderTrigger != nil {
			renderTrigger(c, trigH, curVal, hasVal, isOpen)
		}

		ui.Presence(c, isOpen, o.Transition, func(c *ui.Ctx, st ui.PresenceState) {
			p := ui.Portal(c, ui.PortalOpts{
				ZOrder:           o.ZOrder,
				DismissOnOutside: true,
				DismissOnEscape:  true,
				AnchorRef:        trigRef,
				Anchor:           anchor,
				OnDismiss: func() {
					ctrl.justDismissedOutside = true
					ctrl.pendingFocus = -1
					if ctrl.open.Peek() {
						ctrl.open.Set(false)
						if o.OnDismiss != nil {
							o.OnDismiss(focus.DismissOutside)
						}
					}
				},
			}).
				Ref(listRef).
				BindOpacity(st.Progress).
				Access(ui.Access{
					Role:   input.RoleList,
					Label:  o.Label,
					States: input.AccessVertical,
				}).
				OnKeyDown(func(ev *ui.InputEvent) {
					if ev.Key == input.KeyEscape {
						closePopup(true, focus.DismissEscape)
						ev.StopPropagation()
					}
				})

			if !st.Exiting && isOpen {
				ctrl.controlsBuf[0] = listRef
				trigH.AddControls(listRef)
			} else {
				ctrl.controlsBuf[0] = nil
			}

			ctrl.roving.Begin(count)
			for i := range count {
				ctrl.roving.Register(i, nil, isItemDisabled(i))
			}

			p.Body(func() {
				col := ui.Col(c)
				if o.RenderContainer != nil {
					o.RenderContainer(c, col, st)
				}
				col.Body(func() {
					for i, itemVal := range items {
						idx := i
						item := itemVal
						dis := isItemDisabled(idx)
						selected := hasVal && item == curVal
						focused := focusedIdx == idx
						lbl := itemLabelAt(idx)
						var itemTestID string
						if o.ItemTestID != nil {
							itemTestID = o.ItemTestID(item)
						}

						var states input.AccessStates
						if dis {
							states |= input.AccessDisabled
						} else {
							states |= input.AccessFocusable
						}
						states |= input.AccessSelectable
						if selected {
							states |= input.AccessSelected | input.AccessChecked
						}
						var actions input.AccessActions
						if !dis {
							actions = input.ActionPress
						}

						ui.Key(c, idx, func() {
							optRef := ui.UseRef(c)
							optH := ui.Row(c).
								Ref(optRef).
								Focusable().
								TabIndex(ctrl.roving.TabIndex(c, idx)).
								Disabled(dis).
								Access(ui.Access{
									Role:     input.RoleListItem,
									Label:    lbl,
									TestID:   itemTestID,
									PosInSet: idx + 1,
									SetSize:  count,
									States:   states,
									Actions:  actions,
									OnAction: func(kind input.AccessActionKind, _ input.SurfaceEvent) bool {
										if dis || kind != input.AccessPress {
											return false
										}
										commitIndex(idx)
										return true
									},
								}).
								OnFocus(func(bool) {
									ctrl.roving.SetActive(idx)
									ctrl.focusedIdx.Set(idx)
								}).
								OnBlur(func() {
									if ctrl.focusedIdx.Peek() == idx {
										ctrl.focusedIdx.Set(-1)
									}
								}).
								OnClick(func(*ui.InputEvent) {
									commitIndex(idx)
								}).
								OnKeyDown(func(ev *ui.InputEvent) {
									if nxt, moved := ctrl.roving.HandleKey(c, idx, ev); moved {
										ctrl.roving.RefAt(nxt).ScrollIntoView(ui.ScrollIntoOpts{Margin: ui.PadAll(4)})
										return
									}
									switch ev.Key {
									case input.KeyEnter, input.KeySpace:
										commitIndex(idx)
										ev.StopPropagation()
									case input.KeyEscape:
										closePopup(true, focus.DismissEscape)
										ev.StopPropagation()
									default:
										if match, ok := ctrl.ta.MatchKey(ev, count, idx, itemLabelAt, isItemDisabled); ok {
											ctrl.roving.FocusItem(match)
											ctrl.roving.RefAt(match).ScrollIntoView(ui.ScrollIntoOpts{Margin: ui.PadAll(4)})
											ev.StopPropagation()
										}
									}
								})

							if !dis {
								optH = optH.Cursor(input.CursorPointer)
							}
							ctrl.roving.Register(idx, optRef, dis)
							if renderOption != nil {
								renderOption(c, optH, item, ListboxItemState[T]{
									Selected: selected,
									Focused:  focused,
									Disabled: dis,
									Index:    idx,
									Count:    count,
								})
							}
						})
					}
				})

				if ctrl.pendingFocus >= 0 && !st.Exiting && isOpen {
					target := ctrl.pendingFocus
					ctrl.pendingFocus = -1
					if target < count && !isItemDisabled(target) {
						ctrl.roving.FocusItem(target)
					}
				}
			})
		})
	})

	return trigH
}
