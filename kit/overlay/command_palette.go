package overlay

import (
	"fmt"
	"strings"
	"unicode/utf8"

	"github.com/ekesti/etch/sys/input"
	"github.com/ekesti/etch/ui"
)

// CommandItem describes a single command entry inside CommandPalette.
type CommandItem struct {
	ID       string
	Label    string
	Group    string
	Keywords []string
	Shortcut string
	Disabled bool
	OnSelect func()
}

// CommandItemState passes live active/disabled/position state to RenderItem.
type CommandItemState struct {
	Active   bool
	Disabled bool
	Index    int
	Count    int
}

// CommandPaletteInputParts passes the pre-wired RoleComboBox input handle and
// live query helpers to CommandPaletteOpts.RenderInput.
type CommandPaletteInputParts struct {
	Handle      ui.Handle
	Query       string
	Placeholder string
	SetQuery    func(string)
}

// CommandPaletteParts passes the modal dialog backdrop/panel handles and slot
// builders to CommandPaletteOpts.RenderPanel.
type CommandPaletteParts struct {
	Backdrop    ui.Handle
	Panel       ui.Handle
	State       OverlayState
	Query       string
	Close       func()
	RenderInput func()
	RenderList  func()
}

// CommandPaletteOpts configures a headless modal CommandPalette overlay.
type CommandPaletteOpts struct {
	Label               string
	Description         string
	Placeholder         string
	TestID              string
	ZOrder              int32
	NoDismissOnOutside  bool
	NoDismissOnEscape   bool
	NoFocusTrap         bool
	KeepOpenOnSelect    bool
	NoResetQueryOnClose bool
	Transition          ui.TransitionSpec
	ReturnFocus         *ui.Ref
	Filter              func(query string, item CommandItem) bool
	RenderPanel         func(c *ui.Ctx, p CommandPaletteParts)
	RenderInput         func(c *ui.Ctx, p CommandPaletteInputParts)
	RenderList          func(c *ui.Ctx, h ui.Handle, body func())
	RenderGroup         func(c *ui.Ctx, h ui.Handle, group string)
	RenderItem          func(c *ui.Ctx, h ui.Handle, item CommandItem, st CommandItemState)
	RenderEmpty         func(c *ui.Ctx, h ui.Handle, query string)
	OnSelect            func(CommandItem)
	OnQueryChange       func(string)
	OnBeforeDismiss     func(ui.DismissReason) bool
	OnDismiss           func(ui.DismissReason)
}

type commandPaletteSlot struct {
	active         *ui.State[int]
	fallbackQuery  *ui.State[string]
	inputRef       *ui.Ref
	listRef        *ui.Ref
	wasOpen        bool
	activeValid    bool
	activeQuery    string
	resolvedActive int
	ordered        []CommandItem
}

func defaultCommandFilter(query string, item CommandItem) bool {
	q := strings.ToLower(strings.TrimSpace(query))
	if q == "" {
		return true
	}
	if strings.Contains(strings.ToLower(item.Label), q) {
		return true
	}
	for _, kw := range item.Keywords {
		if strings.Contains(strings.ToLower(kw), q) {
			return true
		}
	}
	return false
}

// groupCommandItems filters items and orders matches by first-seen Group while
// preserving relative order within each group.
func groupCommandItems(items []CommandItem, query string, filter func(string, CommandItem) bool) []CommandItem {
	if filter == nil {
		filter = defaultCommandFilter
	}
	var out []CommandItem
	var groupOrder []string
	groups := make(map[string][]CommandItem)
	for _, it := range items {
		if !filter(query, it) {
			continue
		}
		if _, seen := groups[it.Group]; !seen {
			groupOrder = append(groupOrder, it.Group)
		}
		groups[it.Group] = append(groups[it.Group], it)
	}
	for _, g := range groupOrder {
		out = append(out, groups[g]...)
	}
	return out
}

func firstEnabledCommand(items []CommandItem) int {
	for i := range items {
		if !items[i].Disabled {
			return i
		}
	}
	return -1
}

func lastEnabledCommand(items []CommandItem) int {
	for i := len(items) - 1; i >= 0; i-- {
		if !items[i].Disabled {
			return i
		}
	}
	return -1
}

func stepEnabledCommand(items []CommandItem, cur, delta int) int {
	n := len(items)
	if n == 0 {
		return -1
	}
	if cur < 0 || cur >= n {
		if delta >= 0 {
			return firstEnabledCommand(items)
		}
		return lastEnabledCommand(items)
	}
	for step := 1; step <= n; step++ {
		idx := (cur + delta*step) % n
		if idx < 0 {
			idx += n
		}
		if !items[idx].Disabled {
			return idx
		}
	}
	return -1
}

func hasControlRune(s string) bool {
	for _, r := range s {
		if r < 0x20 || r == 0x7f {
			return true
		}
	}
	return false
}

// CommandPalette renders a headless modal command palette built on Dialog's
// modal backdrop, focus trap, Escape/outside dismissal, and focus restoration.
// It exposes RoleDialog, RoleComboBox, RoleList, and RoleListItem accessibility
// semantics, built-in case-insensitive label/keyword filtering, grouping, and
// keyboard navigation (ArrowUp/ArrowDown/Home/End/plain Enter/Escape).
func CommandPalette(
	c *ui.Ctx,
	open *ui.State[bool],
	query *ui.State[string],
	items []CommandItem,
	opts ...CommandPaletteOpts,
) {
	var o CommandPaletteOpts
	if len(opts) > 0 {
		o = opts[0]
	}
	ui.Scope(c, func(c *ui.Ctx) {
		slot := ui.Use(c, func() *commandPaletteSlot {
			return &commandPaletteSlot{
				active:         ui.NewState(-1),
				fallbackQuery:  ui.NewState(""),
				inputRef:       ui.NewRef(),
				listRef:        ui.NewRef(),
				resolvedActive: -1,
			}
		})
		qState := query
		if qState == nil {
			qState = slot.fallbackQuery
		}

		isOpen := open != nil && open.Get(c)
		if !isOpen && slot.wasOpen {
			slot.wasOpen = false
			slot.activeValid = false
			slot.activeQuery = ""
			slot.resolvedActive = -1
			slot.ordered = nil
			if !o.NoResetQueryOnClose && qState.Peek() != "" {
				qState.Set("")
				if o.OnQueryChange != nil {
					o.OnQueryChange("")
				}
			}
		}

		dlgOpts := DialogOpts{
			Label:              o.Label,
			Description:        o.Description,
			TestID:             o.TestID,
			NoDismissOnOutside: o.NoDismissOnOutside,
			NoDismissOnEscape:  o.NoDismissOnEscape,
			NoFocusTrap:        o.NoFocusTrap,
			InitialFocus:       slot.inputRef,
			ReturnFocus:        o.ReturnFocus,
			ZOrder:             o.ZOrder,
			Transition:         o.Transition,
			OnBeforeDismiss:    o.OnBeforeDismiss,
			OnDismiss: func(r ui.DismissReason) {
				slot.activeValid = false
				slot.activeQuery = ""
				if !o.NoResetQueryOnClose && qState.Peek() != "" {
					qState.Set("")
					if o.OnQueryChange != nil {
						o.OnQueryChange("")
					}
				}
				if o.OnDismiss != nil {
					o.OnDismiss(r)
				}
			},
		}

		renderDialogWith(c, open, false, 0, func(c *ui.Ctx, d DialogParts, dismiss func(ui.DismissReason)) {
			justOpened := isOpen && !slot.wasOpen
			if isOpen {
				slot.wasOpen = true
			}
			d.SetInitialFocus(slot.inputRef)

			q := qState.Get(c)
			ordered := groupCommandItems(items, q, o.Filter)
			storedActive := slot.active.Get(c)
			curActive := storedActive
			if justOpened || !slot.activeValid || q != slot.activeQuery {
				if justOpened {
					slot.activeValid = false
					slot.activeQuery = q
				}
				curActive = firstEnabledCommand(ordered)
			} else if curActive < 0 || curActive >= len(ordered) || ordered[curActive].Disabled {
				curActive = firstEnabledCommand(ordered)
			}
			slot.ordered = ordered
			slot.resolvedActive = curActive

			setActive := func(idx int) {
				slot.activeValid = true
				slot.activeQuery = qState.Peek()
				slot.resolvedActive = idx
				slot.active.Set(idx)
			}

			setQuery := func(next string) {
				if qState.Peek() == next {
					return
				}
				slot.activeValid = false
				slot.activeQuery = next
				qState.Set(next)
				if o.OnQueryChange != nil {
					o.OnQueryChange(next)
				}
			}

			selectIdx := func(idx int) {
				if idx < 0 || idx >= len(slot.ordered) {
					return
				}
				it := slot.ordered[idx]
				if it.Disabled {
					return
				}
				if it.OnSelect != nil {
					it.OnSelect()
				}
				if o.OnSelect != nil {
					o.OnSelect(it)
				}
				if !o.KeepOpenOnSelect {
					dismiss(ui.DismissSelection)
				}
			}

			onInputKey := func(ev *ui.InputEvent) {
				switch ev.Key {
				case input.KeyDown:
					if nxt := stepEnabledCommand(slot.ordered, slot.resolvedActive, 1); nxt >= 0 {
						setActive(nxt)
					}
					ev.StopPropagation()
				case input.KeyUp:
					if nxt := stepEnabledCommand(slot.ordered, slot.resolvedActive, -1); nxt >= 0 {
						setActive(nxt)
					}
					ev.StopPropagation()
				case input.KeyHome:
					if nxt := firstEnabledCommand(slot.ordered); nxt >= 0 {
						setActive(nxt)
					}
					ev.StopPropagation()
				case input.KeyEnd:
					if nxt := lastEnabledCommand(slot.ordered); nxt >= 0 {
						setActive(nxt)
					}
					ev.StopPropagation()
				case input.KeyEnter:
					if !isPlainKey(ev, input.KeyEnter) {
						return
					}
					if slot.resolvedActive >= 0 {
						selectIdx(slot.resolvedActive)
						ev.StopPropagation()
					}
				case input.KeyBackspace:
					if ev.Mods&(input.ModCtrl|input.ModSuper|input.ModAlt) != 0 {
						return
					}
					cur := qState.Peek()
					if cur != "" {
						_, size := utf8.DecodeLastRuneInString(cur)
						setQuery(cur[:len(cur)-size])
					}
					ev.StopPropagation()
				}
			}

			onTextInput := func(ev *ui.InputEvent) {
				if ev == nil || ev.Text == "" || hasControlRune(ev.Text) {
					return
				}
				setQuery(qState.Peek() + ev.Text)
				ev.StopPropagation()
			}

			renderInput := func() {
				inputLabel := o.Label
				if inputLabel == "" {
					inputLabel = o.Placeholder
				}
				inputH := ui.Box(c).
					Ref(slot.inputRef).
					Focusable().
					Access(ui.Access{
						Role:         input.RoleComboBox,
						Label:        inputLabel,
						Value:        q,
						Placeholder:  o.Placeholder,
						States:       input.AccessFocusable | input.AccessExpanded,
						HasPopup:     input.PopupListBox,
						AutoComplete: input.AutoCompleteList,
						Controls:     []*ui.Ref{slot.listRef},
						Actions:      input.ActionSetValue,
						OnAction: func(kind input.AccessActionKind, ev input.AccessActionEvent) bool {
							if kind == input.AccessSetValue {
								setQuery(ev.Text)
								return true
							}
							return false
						},
					}).
					Input(ui.Input{
						OnKeyDown:   onInputKey,
						OnTextInput: onTextInput,
					})
				if o.RenderInput != nil {
					o.RenderInput(c, CommandPaletteInputParts{
						Handle:      inputH,
						Query:       q,
						Placeholder: o.Placeholder,
						SetQuery:    setQuery,
					})
				}
			}

			renderListBody := func() {
				if len(ordered) == 0 {
					ui.Key(c, "empty", func() {
						emptyH := ui.Box(c)
						if o.RenderEmpty != nil {
							o.RenderEmpty(c, emptyH, q)
						}
					})
					return
				}
				lastGroup := ""
				hasGroup := false
				groupSeq := 0
				total := len(ordered)
				for i, it := range ordered {
					if it.Group != "" && (!hasGroup || it.Group != lastGroup) {
						hasGroup = true
						lastGroup = it.Group
						groupSeq++
						gKey := fmt.Sprintf("grp-%d-%s", groupSeq, it.Group)
						gName := it.Group
						ui.Key(c, gKey, func() {
							gh := ui.Box(c).Access(ui.Access{
								Role:  input.RoleGroup,
								Label: gName,
							})
							if o.RenderGroup != nil {
								o.RenderGroup(c, gh, gName)
							}
						})
					}
					idx := i
					item := it
					isActive := idx == curActive && !item.Disabled
					states := input.AccessSelectable
					if item.Disabled {
						states = input.AccessDisabled
					} else if isActive {
						states |= input.AccessSelected
					}
					itemKey := fmt.Sprintf("cmd-%d-%s", idx, item.ID)
					ui.Key(c, itemKey, func() {
						ih := ui.Box(c).
							Access(ui.Access{
								Role:         input.RoleListItem,
								Label:        item.Label,
								KeyShortcuts: item.Shortcut,
								States:       states,
								PosInSet:     idx + 1,
								SetSize:      total,
								Actions:      input.ActionPress,
								OnAction: func(kind input.AccessActionKind, _ input.AccessActionEvent) bool {
									if kind == input.AccessPress && !item.Disabled {
										setActive(idx)
										selectIdx(idx)
										return true
									}
									return false
								},
							}).
							OnClick(func(*ui.InputEvent) {
								if !item.Disabled {
									setActive(idx)
									selectIdx(idx)
								}
							})
						if o.RenderItem != nil {
							o.RenderItem(c, ih, item, CommandItemState{
								Active:   isActive,
								Disabled: item.Disabled,
								Index:    idx,
								Count:    total,
							})
						}
					})
				}
			}

			renderList := func() {
				listH := ui.Col(c).
					Ref(slot.listRef).
					Access(ui.Access{
						Role:  input.RoleList,
						Label: o.Label,
					})
				if o.RenderList != nil {
					o.RenderList(c, listH, renderListBody)
					return
				}
				listH.Body(renderListBody)
			}

			if o.RenderPanel != nil {
				o.RenderPanel(c, CommandPaletteParts{
					Backdrop:    d.Backdrop,
					Panel:       d.Panel,
					State:       d.State,
					Query:       q,
					Close:       d.Close,
					RenderInput: renderInput,
					RenderList:  renderList,
				})
				return
			}
			d.Panel.Body(func() {
				renderInput()
				renderList()
			})
		}, dlgOpts)
	})
}
