package collection

import (
	"strings"

	"github.com/ekesti/etch/gfx/text"
	"github.com/ekesti/etch/kit/edit"
	"github.com/ekesti/etch/rt/motion"
	"github.com/ekesti/etch/sys/input"
	"github.com/ekesti/etch/ui"
)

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
	OpenOnFocus      bool
	AllowCustomValue bool
	ClearOnEscape    bool
	ItemLabel        func(T) string
	ItemDisabled     func(T) bool
	Filter           func(query string, item T) bool
	Label            string
	Description      string
	TestID           string
	OnChange         func(T, bool)
	OnInputChange    func(string)
}

type comboboxController[T comparable] struct {
	open           *ui.State[bool]
	hilite         *ui.State[int]
	fallbackVal    *ui.State[T]
	fallbackQuery  *ui.State[string]
	controlsBuf    []ui.NodeKey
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
	renderOption func(c *ui.Ctx, h ui.Handle, item T, highlighted bool, selected bool, disabled bool),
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

	root := ui.Row(c).Disabled(o.Disabled)
	root.Body(func() {
		ui.ScopeWhen(c.KeyStr("_body"), true, func(c *ui.Ctx) {
			ctrl := ui.Use(c, func() *comboboxController[T] {
				var zero T
				return &comboboxController[T]{
					open:          ui.NewState(false),
					hilite:        ui.NewState(-1),
					fallbackVal:   ui.NewState(zero),
					fallbackQuery: ui.NewState(""),
					controlsBuf:   make([]ui.NodeKey, 1),
				}
			})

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
			isOpen := ctrl.open.Get(c)
			curHilite := ctrl.hilite.Get(c)
			hasVal := indexOfItem(items, curVal) >= 0

			if !isOpen {
				ctrl.controlsBuf[0] = 0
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

			var inputKey ui.NodeKey
			ui.Box(c.KeyStr("_inner")).Size(ui.Fill, ui.Fill).Body(func() {
				inputKey = c.KeyStrID("input")
				inputH := edit.TextInput(c.KeyStr("input"), qState, edit.TextInputOpts{
					Placeholder: o.Placeholder,
					Style:       o.Style,
					Disabled:    o.Disabled,
					ReadOnly:    o.ReadOnly,
					Invalid:     o.Invalid,
					Label:       o.Label,
					Description: o.Description,
					TestID:      o.TestID,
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
						st.Handle.Access(buildComboAccess(st, openNow))
						showCaret := st.Focused && !st.Disabled
						if showCaret && len(st.SelectionRects) > 0 {
							selCol := ui.RGBA(37.0/255.0, 99.0/255.0, 235.0/255.0, 0.22)
							for i, sr := range st.SelectionRects {
								sh := float32(sr.H)
								if sh <= 0 {
									sh = max(o.Style.Size*1.2, 14)
								}
								ui.Box(c.KeyInt(i)).Float().
									Pos(float32(sr.X), float32(sr.Y)).
									Size(ui.Px(float32(sr.W)), ui.Px(sh)).
									Bg(selCol).Radius(2)
							}
						}
						shown := st.DisplayText
						if st.Empty {
							shown = st.Placeholder
						}
						th := ui.Text(c, shown, o.Style).NoWrap(true)
						if st.ScrollX != 0 {
							th = th.TranslateX(ui.F(-st.ScrollX))
						}
						if st.Empty && o.PlaceholderColor != nil {
							th = th.Fg(*o.PlaceholderColor)
						} else if o.TextColor != nil {
							th = th.Fg(*o.TextColor)
						}
						if showCaret {
							cx := float32(st.CaretRect.X)
							if st.Empty || cx < 0 {
								cx = 0
							}
							ch := float32(st.CaretRect.H)
							if ch < 12 {
								ch = max(o.Style.Size*1.2, 14)
							}
							caretCol := ui.Hex(0x0F172A)
							if o.TextColor != nil {
								caretCol = *o.TextColor
							}
							ui.Box(c.KeyStr("_caret")).Float().
								Pos(cx, 1).
								Size(ui.Px(1.5), ui.Px(max(ch-2, 12))).
								Bg(caretCol).Radius(0.75)
						}
					},
				}).
					Size(ui.Fill, ui.Fill).
					OnKeyDown(func(ev *ui.InputEvent) {
						if o.Disabled {
							return
						}
						switch ev.Key {
						case input.KeyDown:
							if o.ReadOnly {
								return
							}
							if !ctrl.open.Peek() {
								ctrl.open.Set(true)
								ctrl.hilite.Set(firstEnabledFiltered())
							} else {
								ctrl.hilite.Set(stepFiltered(ctrl.hilite.Peek(), 1))
							}
							ev.StopPropagation()
						case input.KeyUp:
							if o.ReadOnly {
								return
							}
							if !ctrl.open.Peek() {
								ctrl.open.Set(true)
								ctrl.hilite.Set(lastEnabledFiltered())
							} else {
								ctrl.hilite.Set(stepFiltered(ctrl.hilite.Peek(), -1))
							}
							ev.StopPropagation()
						case input.KeyEnter:
							if ctrl.open.Peek() {
								hi := ctrl.hilite.Peek()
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
							if ctrl.open.Peek() {
								ctrl.open.Set(false)
								ev.StopPropagation()
							} else if o.ClearOnEscape && qState.Peek() != "" && !o.ReadOnly {
								qState.Set("")
								ev.StopPropagation()
							}
						}
					})
				_ = inputH

				ui.Presence(c, isOpen, o.Transition, func(c *ui.Ctx, st ui.PresenceState) {
					p := ui.Portal(c.KeyStr("popup"), ui.PortalOpts{
						ZOrder:           o.ZOrder,
						DismissOnOutside: true,
						DismissOnEscape:  true,
						AnchorKey:        inputKey,
						Anchor:           anchor,
						OnDismiss: func() {
							if ctrl.open.Peek() {
								ctrl.open.Set(false)
							}
						},
					}).
						Opacity(st.Progress).
						Access(ui.Access{
							Role:   input.RoleList,
							Label:  o.Label,
							States: input.AccessVertical,
						})

					if !st.Exiting && isOpen {
						ctrl.controlsBuf[0] = p.Key()
					} else {
						ctrl.controlsBuf[0] = 0
					}

					p.Body(func() {
						ui.Col(c.KeyStr("options")).Body(func() {
							if renderOption == nil {
								return
							}
							for fi, origIdx := range filtered {
								fIdx := fi
								item := items[origIdx]
								dis := isItemDisabled(origIdx)
								selected := hasVal && item == curVal
								highlighted := !dis && fIdx == curHilite
								lbl := resolveItemLabel(item, o.ItemLabel)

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

								optH := ui.Row(c.KeyInt(origIdx)).
									PreserveFocus().
									Disabled(dis).
									Access(ui.Access{
										Role:     input.RoleListItem,
										Label:    lbl,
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
								renderOption(c, optH, item, highlighted, selected, dis)
							}
						})
					})
				})
			})
		})
	})

	return root
}
