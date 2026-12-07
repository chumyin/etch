package collection

import (
	"strings"

	"github.com/ekesti/etch/gfx/text"
	"github.com/ekesti/etch/kit/edit"
	"github.com/ekesti/etch/kit/focus"
	"github.com/ekesti/etch/rt/motion"
	"github.com/ekesti/etch/sys/input"
	"github.com/ekesti/etch/ui"
)

// ComboboxItemState describes the live per-item state passed to Combobox's
// renderOption callback.
type ComboboxItemState struct {
	Highlighted bool
	Selected    bool
	Disabled    bool
	Index       int
	Count       int
}

// ComboboxOpts configures a headless filterable Combobox composing
// edit.TextInput and an anchored option popup with RoleComboBox semantics.
type ComboboxOpts[T any] struct {
	Placeholder      string
	AutoComplete     input.AccessAutoComplete
	Anchor           ui.AnchorOpts
	ZOrder           int32
	Transition       motion.TransitionSpec
	Style            text.Style
	TextColor        *ui.Color
	PlaceholderColor *ui.Color
	Disabled         bool
	ReadOnly         bool
	Invalid          bool
	Inline           bool
	OpenOnFocus      bool
	AllowCustomValue bool
	ClearOnEscape    bool
	ItemLabel        func(T) string
	ItemDisabled     func(T) bool
	ItemTestID       func(T) string
	Filter           func(query string, item T) bool
	Label            string
	Description      string
	TestID           string
	DescribedBy      []*ui.Ref
	ErrorMessage     []*ui.Ref
	OnChange         func(T, bool)
	OnInputChange    func(string)
	OnDismiss        func(focus.DismissReason)
	RenderContainer  func(c *ui.Ctx, h ui.Handle, st ui.PresenceState)
}

type comboboxController[T comparable] struct {
	open           *ui.State[bool]
	hilite         *ui.State[int]
	fallbackVal    *ui.State[T]
	fallbackQuery  *ui.State[string]
	controlsBuf    []*ui.Ref
	committing     bool
	filteredIdxBuf []int
}

func defaultComboboxFilter[T any](query string, item T, itemLabel func(T) string) bool {
	if query == "" {
		return true
	}
	lbl := resolveItemLabel(item, itemLabel)
	return strings.Contains(strings.ToLower(lbl), strings.ToLower(query))
}

// Combobox renders a headless filterable combobox composing edit.TextInput and
// an anchored listbox popup portal. The input keeps keyboard focus while typing
// filters options, ArrowUp/ArrowDown navigate highlighted options, Enter commits,
// and Escape dismisses.
func Combobox[T comparable](
	c *ui.Ctx,
	value *ui.State[T],
	query *ui.State[string],
	items []T,
	renderOption func(c *ui.Ctx, h ui.Handle, item T, st ComboboxItemState),
	opts ...ComboboxOpts[T],
) ui.Handle {
	var o ComboboxOpts[T]
	if len(opts) > 0 {
		o = opts[0]
	}
	autoComplete := o.AutoComplete
	if autoComplete == 0 {
		autoComplete = input.AutoCompleteList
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

	var root ui.Handle
	ui.ScopeWhen(c, true, func(c *ui.Ctx) {
		ctrl := ui.Use(c, func() *comboboxController[T] {
			var zero T
			return &comboboxController[T]{
				open:          ui.NewState(false),
				hilite:        ui.NewState(-1),
				fallbackVal:   ui.NewState(zero),
				fallbackQuery: ui.NewState(""),
				controlsBuf:   make([]*ui.Ref, 1),
			}
		})
		inputRef := ui.UseRef(c)
		listRef := ui.UseRef(c)

		valState := value
		if valState == nil {
			valState = ctrl.fallbackVal
		}
		qState := query
		if qState == nil {
			qState = ctrl.fallbackQuery
		}

		curVal := valState.Get(c)
		curQuery := qState.Get(c)
		isOpen := o.Inline || ctrl.open.Get(c)
		curHilite := ctrl.hilite.Get(c)
		hasVal := indexOfItem(items, curVal) >= 0

		if !isOpen {
			ctrl.controlsBuf[0] = nil
		}

		filtered := ctrl.filteredIdxBuf[:0]
		for i, it := range items {
			match := false
			if o.Filter != nil {
				match = o.Filter(curQuery, it)
			} else {
				match = defaultComboboxFilter(curQuery, it, o.ItemLabel)
			}
			if match {
				filtered = append(filtered, i)
			}
		}
		ctrl.filteredIdxBuf = filtered

		isItemDisabled := func(origIdx int) bool {
			if origIdx < 0 || origIdx >= len(items) {
				return true
			}
			return o.Disabled || (o.ItemDisabled != nil && o.ItemDisabled(items[origIdx]))
		}

		firstEnabledInFiltered := func(indices []int) int {
			for fi, origIdx := range indices {
				if !isItemDisabled(origIdx) {
					return fi
				}
			}
			return -1
		}
		firstEnabledFiltered := func() int {
			return firstEnabledInFiltered(filtered)
		}
		if curHilite >= 0 && curHilite < len(filtered) && isItemDisabled(filtered[curHilite]) {
			curHilite = firstEnabledFiltered()
			ctrl.hilite.Set(curHilite)
		}
		lastEnabledFiltered := func() int {
			for fi := len(filtered) - 1; fi >= 0; fi-- {
				if !isItemDisabled(filtered[fi]) {
					return fi
				}
			}
			return -1
		}
		stepFiltered := func(cur, dir int) int {
			if len(filtered) == 0 {
				return -1
			}
			if cur < 0 || cur >= len(filtered) {
				if dir < 0 {
					return lastEnabledFiltered()
				}
				return firstEnabledFiltered()
			}
			for off := 1; off <= len(filtered); off++ {
				cand := (cur + off*dir) % len(filtered)
				if cand < 0 {
					cand += len(filtered)
				}
				if !isItemDisabled(filtered[cand]) {
					return cand
				}
			}
			return cur
		}

		commitFiltered := func(fi int) {
			if fi < 0 || fi >= len(filtered) || o.Disabled || o.ReadOnly {
				return
			}
			origIdx := filtered[fi]
			if isItemDisabled(origIdx) {
				return
			}
			chosen := items[origIdx]
			lbl := resolveItemLabel(chosen, o.ItemLabel)
			valState.Set(chosen)
			ctrl.committing = true
			qState.Set(lbl)
			ctrl.committing = false
			ctrl.hilite.Set(fi)
			ctrl.open.Set(false)
			if o.OnChange != nil {
				o.OnChange(chosen, true)
			}
		}

		buildComboAccess := func(st edit.TextInputRenderState, openNow bool) ui.Access {
			var states input.AccessStates
			if o.Disabled {
				states |= input.AccessDisabled
			} else {
				states |= input.AccessFocusable
			}
			if o.ReadOnly {
				states |= input.AccessReadOnly
			}
			if o.Invalid {
				states |= input.AccessInvalid
			}
			if openNow {
				states |= input.AccessExpanded
			}
			var actions input.AccessActions
			if !o.Disabled && !o.ReadOnly {
				actions = input.ActionSetValue | input.ActionExpand | input.ActionCollapse
			}
			var errMsg []*ui.Ref
			if o.Invalid {
				errMsg = o.ErrorMessage
			}
			return ui.Access{
				Role:         input.RoleComboBox,
				Label:        o.Label,
				Value:        st.Text,
				Placeholder:  o.Placeholder,
				Description:  o.Description,
				TestID:       o.TestID,
				States:       states,
				Actions:      actions,
				AutoComplete: autoComplete,
				HasPopup:     input.PopupListBox,
				Controls:     ctrl.controlsBuf,
				DescribedBy:  o.DescribedBy,
				ErrorMessage: errMsg,
				SelStart:     st.RuneSelection[0],
				SelEnd:       st.RuneSelection[1],
				OnAction: func(kind input.AccessActionKind, ev input.SurfaceEvent) bool {
					if o.Disabled {
						return false
					}
					switch kind {
					case input.AccessExpand:
						if !o.ReadOnly {
							ctrl.open.Set(true)
							if ctrl.hilite.Peek() < 0 {
								ctrl.hilite.Set(firstEnabledFiltered())
							}
							return true
						}
					case input.AccessCollapse:
						ctrl.open.Set(false)
						return true
					case input.AccessSetValue:
						if o.ReadOnly {
							return false
						}
						st.Buffer.SetText(ev.Text)
						c.SyncTextInput()
						return true
					case input.AccessInsertText:
						if o.ReadOnly {
							return false
						}
						st.Buffer.ReplaceText(nil, ev.Text)
						c.SyncTextInput()
						return true
					case input.AccessSelectText:
						st.Buffer.SetSelectionRunes(ev.From, ev.To)
						c.SyncTextInput()
						return true
					}
					return false
				},
			}
		}

		if o.Inline {
			root = ui.Col(c).Disabled(o.Disabled)
		} else {
			root = ui.Row(c).Disabled(o.Disabled)
		}

		root.Body(func() {
			inpErrMsg := []*ui.Ref(nil)
			if o.Invalid {
				inpErrMsg = o.ErrorMessage
			}
			inputH := edit.TextInput(c, qState, edit.TextInputOpts{
				Placeholder:  o.Placeholder,
				Style:        o.Style,
				Disabled:     o.Disabled,
				ReadOnly:     o.ReadOnly,
				Invalid:      o.Invalid,
				Label:        o.Label,
				Description:  o.Description,
				TestID:       o.TestID,
				DescribedBy:  o.DescribedBy,
				ErrorMessage: inpErrMsg,
				OnChange: func(s string) {
					if !ctrl.committing && !o.Disabled && !o.ReadOnly {
						ctrl.open.Set(true)
						best := -1
						for fi, it := range items {
							_ = fi
							_ = it
						}
						idxMatch := 0
						for i, it := range items {
							match := false
							if o.Filter != nil {
								match = o.Filter(s, it)
							} else {
								match = defaultComboboxFilter(s, it, o.ItemLabel)
							}
							if match {
								if !isItemDisabled(i) {
									best = idxMatch
									break
								}
								idxMatch++
							}
						}
						ctrl.hilite.Set(best)
					}
					if o.OnInputChange != nil {
						o.OnInputChange(s)
					}
				},
				OnFocus: func(bool) {
					if o.OpenOnFocus && !o.Disabled && !o.ReadOnly {
						ctrl.open.Set(true)
						if ctrl.hilite.Peek() < 0 {
							ctrl.hilite.Set(firstEnabledFiltered())
						}
					}
				},
				Render: func(c *ui.Ctx, st edit.TextInputRenderState) {
					openNow := ctrl.open.Get(c)
					if o.Inline {
						openNow = true
					}
					st.Handle.Access(buildComboAccess(st, openNow))
					shown := st.DisplayText
					if st.Empty {
						shown = st.Placeholder
					}
					th := ui.Text(c, shown, o.Style).NoWrap()
					if st.Empty && o.PlaceholderColor != nil {
						th = th.Fg(*o.PlaceholderColor)
					} else if o.TextColor != nil {
						th = th.Fg(*o.TextColor)
					}
					if o.Inline {
						st.Handle.W(ui.Fill)
					} else {
						st.Handle.Fill()
					}
				},
			}).
				OnKeyDown(func(ev *ui.InputEvent) {
					if o.Disabled {
						return
					}
					switch ev.Key {
					case input.KeyDown:
						if o.ReadOnly {
							return
						}
						if !(o.Inline || ctrl.open.Peek()) {
							ctrl.open.Set(true)
							ctrl.hilite.Set(firstEnabledFiltered())
						} else {
							cur := ctrl.hilite.Peek()
							if o.Inline && cur < 0 {
								cur = firstEnabledFiltered()
							}
							ctrl.hilite.Set(stepFiltered(cur, 1))
						}
						ev.StopPropagation()
					case input.KeyUp:
						if o.ReadOnly {
							return
						}
						if !(o.Inline || ctrl.open.Peek()) {
							ctrl.open.Set(true)
							ctrl.hilite.Set(lastEnabledFiltered())
						} else {
							cur := ctrl.hilite.Peek()
							if o.Inline && cur < 0 {
								cur = lastEnabledFiltered()
							}
							ctrl.hilite.Set(stepFiltered(cur, -1))
						}
						ev.StopPropagation()
					case input.KeyEnter:
						if o.Inline || ctrl.open.Peek() {
							hi := ctrl.hilite.Peek()
							if o.Inline && hi < 0 {
								hi = firstEnabledFiltered()
							}
							if hi >= 0 && hi < len(filtered) && !isItemDisabled(filtered[hi]) {
								commitFiltered(hi)
								ev.StopPropagation()
								return
							}
							if o.AllowCustomValue {
								ctrl.open.Set(false)
								if o.OnChange != nil {
									var zero T
									o.OnChange(zero, false)
								}
								ev.StopPropagation()
								return
							}
						} else if o.AllowCustomValue {
							if o.OnChange != nil {
								var zero T
								o.OnChange(zero, false)
							}
							ev.StopPropagation()
						}
					case input.KeyEscape:
						if !o.Inline && ctrl.open.Peek() {
							ctrl.open.Set(false)
							if o.OnDismiss != nil {
								o.OnDismiss(focus.DismissEscape)
							}
							ev.StopPropagation()
						} else if o.ClearOnEscape && qState.Peek() != "" && !o.ReadOnly {
							qState.Set("")
							ev.StopPropagation()
						}
					}
				}).Ref(inputRef)

			renderOptionsList := func(optCol ui.Handle, st ui.PresenceState) {
				if o.RenderContainer != nil {
					o.RenderContainer(c, optCol, st)
				}
				optCol.Body(func() {
					if renderOption == nil {
						return
					}
					effHilite := curHilite
					if o.Inline && (effHilite < 0 || effHilite >= len(filtered)) {
						effHilite = firstEnabledFiltered()
					}
					for fi, origIdx := range filtered {
						fIdx := fi
						item := items[origIdx]
						dis := isItemDisabled(origIdx)
						selected := hasVal && item == curVal
						highlighted := !dis && fIdx == effHilite
						lbl := resolveItemLabel(item, o.ItemLabel)
						var itemTestID string
						if o.ItemTestID != nil {
							itemTestID = o.ItemTestID(item)
						}

						var states input.AccessStates
						if dis {
							states |= input.AccessDisabled
						}
						states |= input.AccessSelectable
						if selected {
							states |= input.AccessSelected | input.AccessChecked
						}
						var actions input.AccessActions
						if !dis {
							actions = input.ActionPress
						}

						ui.Key(c, origIdx, func() {
							optH := ui.Row(c).
								PreserveFocus().
								Disabled(dis).
								Access(ui.Access{
									Role:     input.RoleListItem,
									Label:    lbl,
									TestID:   itemTestID,
									PosInSet: fIdx + 1,
									SetSize:  len(filtered),
									States:   states,
									Actions:  actions,
									OnAction: func(kind input.AccessActionKind, _ input.SurfaceEvent) bool {
										if dis || kind != input.AccessPress {
											return false
										}
										commitFiltered(fIdx)
										return true
									},
								}).
								OnClick(func(*ui.InputEvent) {
									if !dis {
										commitFiltered(fIdx)
									}
								}).
								OnHover(func(entered bool) {
									if entered && !dis {
										ctrl.hilite.Set(fIdx)
									}
								})

							if !dis {
								optH = optH.Cursor(input.CursorPointer)
							}
							renderOption(c, optH, item, ComboboxItemState{
								Highlighted: highlighted,
								Selected:    selected,
								Disabled:    dis,
								Index:       fIdx,
								Count:       len(filtered),
							})
						})
					}
				})
			}

			if o.Inline {
				optCol := ui.Col(c).
					Ref(listRef).
					Access(ui.Access{
						Role:   input.RoleList,
						Label:  o.Label,
						States: input.AccessVertical,
					})
				ctrl.controlsBuf[0] = listRef
				inputH.AddControls(listRef)
				renderOptionsList(optCol, ui.PresenceState{
					Phase:    ui.PresencePresent,
					Shown:    true,
					Progress: ui.Float{}.Add(c, 1),
				})
				return
			}

			ui.Presence(c, isOpen, o.Transition, func(c *ui.Ctx, st ui.PresenceState) {
				p := ui.Portal(c, ui.PortalOpts{
					ZOrder:           o.ZOrder,
					DismissOnOutside: true,
					DismissOnEscape:  true,
					AnchorRef:        inputRef,
					Anchor:           anchor,
					OnDismiss: func() {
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
					})

				if !st.Exiting && isOpen {
					ctrl.controlsBuf[0] = listRef
					inputH.AddControls(listRef)
				} else {
					ctrl.controlsBuf[0] = nil
				}

				p.Body(func() {
					renderOptionsList(ui.Col(c), st)
				})
			})
		})
	})

	return root
}
