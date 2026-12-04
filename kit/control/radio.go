package control

import (
	"github.com/ekesti/etch/kit/focus"
	"github.com/ekesti/etch/sys/input"
	"github.com/ekesti/etch/ui"
)

// RadioItemState describes the live per-item state passed to RadioGroup / Segmented renderers.
type RadioItemState struct {
	Selected bool
	Focused  bool
	Disabled bool
	Index    int
	Count    int
}

// RadioGroupOpts configures a headless RadioGroup or Segmented control.
type RadioGroupOpts[T any] struct {
	Orientation  focus.Orientation
	Loop         *bool
	RTL          bool
	Disabled     bool
	ReadOnly     bool
	Invalid      bool
	Segment      bool
	Label        string
	Description  string
	TestID       string
	DescribedBy  []ui.NodeKey
	ErrorMessage []ui.NodeKey
	ItemLabel    func(T) string
	ItemDisabled func(T) bool
	Container    func(c *ui.Ctx) ui.Handle
	OnChange     func(T)
}

// RadioGroup binds a slice of mutually exclusive options to active inside an
// isolated ui.Scope using focus.RovingController for Arrow/Home/End navigation
// and WAI-ARIA RoleRadioGroup / RoleRadio semantics.
func RadioGroup[T comparable](
	c *ui.Ctx,
	active *ui.State[T],
	items []T,
	render func(c *ui.Ctx, h ui.Handle, item T, st RadioItemState),
	opts ...RadioGroupOpts[T],
) ui.Handle {
	var o RadioGroupOpts[T]
	if len(opts) > 0 {
		o = opts[0]
	}
	loop := true
	if o.Loop != nil {
		loop = *o.Loop
	}

	var container ui.Handle
	if o.Container != nil {
		container = o.Container(c)
	} else if o.Orientation == focus.Vertical {
		container = ui.Col(c)
	} else {
		container = ui.Row(c)
	}

	var groupStates input.AccessStates
	if o.Orientation == focus.Vertical {
		groupStates |= input.AccessVertical
	} else {
		groupStates |= input.AccessHorizontal
	}
	if o.Disabled {
		groupStates |= input.AccessDisabled
	}
	if o.ReadOnly {
		groupStates |= input.AccessReadOnly
	}
	if o.Invalid {
		groupStates |= input.AccessInvalid
	}
	var errMsg []ui.NodeKey
	if o.Invalid {
		errMsg = o.ErrorMessage
	}

	return container.
		Disabled(o.Disabled).
		Access(ui.Access{
			Role:         input.RoleRadioGroup,
			Label:        o.Label,
			Description:  o.Description,
			TestID:       o.TestID,
			States:       groupStates,
			DescribedBy:  o.DescribedBy,
			ErrorMessage: errMsg,
		}).
		Body(func() {
			ui.ScopeWhen(c, true, func(c *ui.Ctx) {
				roving := ui.Use(c, func() *focus.RovingController {
					return focus.NewRovingController(focus.RovingOpts{
						Orientation: o.Orientation,
						Loop:        loop,
						RTL:         o.RTL,
					})
				})
				roving.SetOpts(focus.RovingOpts{
					Orientation: o.Orientation,
					Loop:        loop,
					RTL:         o.RTL,
				})
				focusedIdx := ui.Use(c, func() *ui.State[int] { return ui.NewState(-1) })
				lastActive := ui.Use(c, func() *T { var z T; return &z })
				hasLast := ui.Use(c, func() *bool { return new(bool) })

				var curVal T
				if active != nil {
					curVal = active.Get(c)
				}

				roving.Begin(len(items))
				selectedIdx := -1
				for i, itemVal := range items {
					itemDis := o.Disabled || (o.ItemDisabled != nil && o.ItemDisabled(itemVal))
					roving.Register(i, c.KeyIntID(i), itemDis)
					if selectedIdx < 0 && itemVal == curVal {
						selectedIdx = i
					}
				}
				if !*hasLast || curVal != *lastActive {
					*lastActive = curVal
					*hasLast = true
					if selectedIdx >= 0 {
						selDis := o.Disabled || (o.ItemDisabled != nil && o.ItemDisabled(items[selectedIdx]))
						if !selDis {
							roving.SetActive(selectedIdx)
						}
					}
				}

				curFocused := focusedIdx.Get(c)
				if render == nil {
					return
				}

				selectIndex := func(idx int) {
					if o.Disabled || o.ReadOnly || idx < 0 || idx >= len(items) {
						return
					}
					v := items[idx]
					if o.ItemDisabled != nil && o.ItemDisabled(v) {
						return
					}
					changed := active == nil || active.Peek() != v
					if active != nil {
						active.Set(v)
					}
					*lastActive = v
					*hasLast = true
					roving.SetActive(idx)
					if changed && o.OnChange != nil {
						o.OnChange(v)
					}
				}

				for i, itemVal := range items {
					idx := i
					v := itemVal
					itemDis := o.Disabled || (o.ItemDisabled != nil && o.ItemDisabled(v))
					isSel := idx == selectedIdx

					var itemStates input.AccessStates
					if itemDis {
						itemStates |= input.AccessDisabled
					} else {
						itemStates |= input.AccessFocusable
					}
					if isSel {
						itemStates |= input.AccessChecked
					}
					if o.Segment {
						itemStates |= input.AccessSegment
					}
					if o.ReadOnly {
						itemStates |= input.AccessReadOnly
					}
					var itemLabel string
					if o.ItemLabel != nil {
						itemLabel = o.ItemLabel(v)
					}

					ih := ui.Row(c.KeyInt(idx)).
						Focusable().
						Disabled(itemDis).
						TabIndex(roving.TabIndex(c, idx)).
						OnFocus(func(bool) {
							focusedIdx.Set(idx)
						}).
						OnBlur(func() {
							if focusedIdx.Peek() == idx {
								focusedIdx.Set(-1)
							}
						}).
						Access(ui.Access{
							Role:     input.RoleRadio,
							Label:    itemLabel,
							States:   itemStates,
							Actions:  input.ActionPress,
							PosInSet: idx + 1,
							SetSize:  len(items),
							OnAction: func(kind input.AccessActionKind, _ input.SurfaceEvent) bool {
								if !itemDis && !o.ReadOnly && kind == input.AccessPress {
									roving.SetActive(idx)
									selectIndex(idx)
									return true
								}
								return false
							},
						}).
						OnClick(func(*ui.InputEvent) {
							if itemDis {
								return
							}
							roving.SetActive(idx)
							if !o.ReadOnly {
								selectIndex(idx)
							}
						}).
						OnKeyDown(func(ev *ui.InputEvent) {
							if itemDis {
								return
							}
							if nxt, moved := roving.HandleKey(c, idx, ev); moved {
								if !o.ReadOnly {
									selectIndex(nxt)
								}
								return
							}
							if ev.Key == input.KeySpace || ev.Key == input.KeyEnter {
								if !o.ReadOnly {
									selectIndex(idx)
								}
								ev.StopPropagation()
							}
						})
					if !itemDis {
						ih = ih.Cursor(input.CursorPointer)
					}
					roving.Register(idx, ih.Key(), itemDis)
					render(c, ih, v, RadioItemState{
						Selected: isSel,
						Focused:  curFocused == idx,
						Disabled: itemDis,
						Index:    idx,
						Count:    len(items),
					})
				}
			})
		})
}

// Segmented builds a segmented radio control with Segment: true enabled by default
// so each item carries AccessSegment alongside RoleRadio semantics.
func Segmented[T comparable](
	c *ui.Ctx,
	active *ui.State[T],
	items []T,
	render func(c *ui.Ctx, h ui.Handle, item T, st RadioItemState),
	opts ...RadioGroupOpts[T],
) ui.Handle {
	var o RadioGroupOpts[T]
	if len(opts) > 0 {
		o = opts[0]
	}
	o.Segment = true
	return RadioGroup(c, active, items, render, o)
}
