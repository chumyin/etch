package kit

import (
	"time"

	"github.com/ekesti/etch/rt/motion"
	"github.com/ekesti/etch/sys/input"
	"github.com/ekesti/etch/ui"
)

// ButtonOpts configures a headless kit.Button.
type ButtonOpts struct {
	Disabled    bool
	Label       string
	Description string
}

// Button creates a focusable, keyboard-activated (Enter/Space), ARIA-labeled
// interactive handle. Chain visual modifiers (.Bg, .HoverBg, .PressBg, .Radius,
// .Size, .Body) directly on the returned Handle with zero style lock-in.
func Button(c *ui.Ctx, onClick func(), opts ...ButtonOpts) ui.Handle {
	h := ui.Row(c)
	var o ButtonOpts
	if len(opts) > 0 {
		o = opts[0]
	}
	var states input.AccessStates
	if !o.Disabled {
		states |= input.AccessFocusable
	} else {
		states |= input.AccessDisabled
	}
	h = h.
		Focusable().
		Disabled(o.Disabled).
		Access(ui.Access{
			Role:        input.RoleButton,
			Label:       o.Label,
			Description: o.Description,
			States:      states,
			Actions:     input.ActionPress,
			OnAction: func(kind input.AccessActionKind, _ input.SurfaceEvent) bool {
				if !o.Disabled && kind == input.AccessPress && onClick != nil {
					onClick()
					return true
				}
				return false
			},
		})
	if !o.Disabled {
		h = h.Cursor(input.CursorPointer)
	}
	if onClick != nil {
		h = h.
			OnClick(func(*ui.InputEvent) {
				if !o.Disabled {
					onClick()
				}
			}).
			OnKeyDown(func(ev *ui.InputEvent) {
				if !o.Disabled && (ev.Key == input.KeyEnter || ev.Key == input.KeySpace) {
					onClick()
					ev.StopPropagation()
				}
			})
	}
	return h
}

// ToggleOpts configures a headless two-state kit.Toggle (Checkbox or Switch).
type ToggleOpts struct {
	Role        input.AccessRole
	Disabled    bool
	Label       string
	Description string
	OnChange    func(bool)
}

// Toggle binds a two-state boolean control to checked inside an isolated ui.Scope
// so toggling redraws/rebuilds only the toggle itself while leaving visual
// presentation completely up to render.
func Toggle(c *ui.Ctx, checked *ui.State[bool], render func(c *ui.Ctx, h ui.Handle, on bool), opts ...ToggleOpts) {
	if render == nil {
		return
	}
	var o ToggleOpts
	if len(opts) > 0 {
		o = opts[0]
	}
	role := o.Role
	if role == 0 {
		role = input.RoleCheckBox
	}
	ui.Scope(c, func(c *ui.Ctx) {
		on := false
		if checked != nil {
			on = checked.Get(c)
		}
		flip := func() {
			if o.Disabled {
				return
			}
			next := !on
			if checked != nil {
				next = !checked.Peek()
				checked.Set(next)
			}
			if o.OnChange != nil {
				o.OnChange(next)
			}
		}

		var states input.AccessStates
		if !o.Disabled {
			states |= input.AccessFocusable
		} else {
			states |= input.AccessDisabled
		}
		if on {
			states |= input.AccessChecked
		}

		h := ui.Row(c).
			Focusable().
			Disabled(o.Disabled).
			Access(ui.Access{
				Role:        role,
				Label:       o.Label,
				Description: o.Description,
				States:      states,
				Actions:     input.ActionPress,
				OnAction: func(kind input.AccessActionKind, _ input.SurfaceEvent) bool {
					if !o.Disabled && kind == input.AccessPress {
						flip()
						return true
					}
					return false
				},
			}).
			OnClick(func(*ui.InputEvent) {
				flip()
			}).
			OnKeyDown(func(ev *ui.InputEvent) {
				if !o.Disabled && (ev.Key == input.KeySpace || ev.Key == input.KeyEnter) {
					flip()
					ev.StopPropagation()
				}
			})
		if !o.Disabled {
			h = h.Cursor(input.CursorPointer)
		}
		render(c, h, on)
	})
}

// SelectGroupOpts configures a headless kit.SelectGroup single-selection control
// such as segmented controls, tab strips, radio groups, or sidebar navigation.
type SelectGroupOpts struct {
	Role     input.AccessRole
	ItemRole input.AccessRole
	Vertical bool
	Wrap     bool
	Disabled bool
	Label    string
	OnSelect func(index int)
}

// SelectGroup binds a slice of selectable values to selected inside an isolated
// inner scope with roving Arrow/Home/End keyboard navigation and ARIA selection
// semantics. Return Handle lets callers style the group container directly.
func SelectGroup[T comparable](
	c *ui.Ctx,
	selected *ui.State[T],
	items []T,
	render func(c *ui.Ctx, item ui.Handle, val T, selected bool),
	opts ...SelectGroupOpts,
) ui.Handle {
	var o SelectGroupOpts
	if len(opts) > 0 {
		o = opts[0]
	}
	var container ui.Handle
	if o.Vertical {
		container = ui.Col(c)
	} else {
		container = ui.Row(c)
	}
	groupRole := o.Role
	if groupRole == 0 {
		groupRole = input.RoleRadioGroup
	}
	itemRole := o.ItemRole
	if itemRole == 0 {
		if groupRole == input.RoleTabList {
			itemRole = input.RoleTab
		} else {
			itemRole = input.RoleRadio
		}
	}
	orient := input.AccessHorizontal
	if o.Vertical {
		orient = input.AccessVertical
	}
	groupStates := orient
	if o.Disabled {
		groupStates |= input.AccessDisabled
	}

	itemKeys := ui.Use(c, func() *[]ui.NodeKey {
		s := make([]ui.NodeKey, len(items))
		return &s
	})
	if len(*itemKeys) < len(items) {
		*itemKeys = make([]ui.NodeKey, len(items))
	} else {
		*itemKeys = (*itemKeys)[:len(items)]
	}

	selectIndex := func(idx int, moveFocus bool) {
		if o.Disabled || idx < 0 || idx >= len(items) {
			return
		}
		if selected != nil {
			selected.Set(items[idx])
		}
		if moveFocus && idx < len(*itemKeys) && (*itemKeys)[idx] != 0 {
			c.Focus((*itemKeys)[idx])
		}
		if o.OnSelect != nil {
			o.OnSelect(idx)
		}
	}

	return container.
		Disabled(o.Disabled).
		Access(ui.Access{
			Role:   groupRole,
			Label:  o.Label,
			States: groupStates,
		}).
		OnKeyDown(func(ev *ui.InputEvent) {
			if o.Disabled || len(items) == 0 {
				return
			}
			curIdx := 0
			if selected != nil {
				cur := selected.Peek()
				for i := range items {
					if items[i] == cur {
						curIdx = i
						break
					}
				}
			}
			prevKey, nextKey := input.KeyLeft, input.KeyRight
			if o.Vertical {
				prevKey, nextKey = input.KeyUp, input.KeyDown
			}
			switch ev.Key {
			case prevKey:
				nxt := curIdx - 1
				if nxt < 0 {
					if o.Wrap {
						nxt = len(items) - 1
					} else {
						nxt = 0
					}
				}
				selectIndex(nxt, true)
				ev.StopPropagation()
			case nextKey:
				nxt := curIdx + 1
				if nxt >= len(items) {
					if o.Wrap {
						nxt = 0
					} else {
						nxt = len(items) - 1
					}
				}
				selectIndex(nxt, true)
				ev.StopPropagation()
			case input.KeyHome:
				selectIndex(0, true)
				ev.StopPropagation()
			case input.KeyEnd:
				selectIndex(len(items)-1, true)
				ev.StopPropagation()
			}
		}).
		Body(func() {
			if render == nil {
				return
			}
			var curVal T
			if selected != nil {
				curVal = selected.Get(c)
			}
			for i, itemVal := range items {
				idx := i
				v := itemVal
				isSel := v == curVal
				var itemStates input.AccessStates
				if !o.Disabled {
					itemStates |= input.AccessFocusable
				} else {
					itemStates |= input.AccessDisabled
				}
				if isSel {
					itemStates |= input.AccessSelected | input.AccessChecked
				}
				if itemRole == input.RoleRadio && !o.Vertical {
					itemStates |= input.AccessSegment
				}
				ih := ui.Row(c.KeyInt(idx)).
					Focusable().
					Disabled(o.Disabled).
					Access(ui.Access{
						Role:     itemRole,
						States:   itemStates,
						Actions:  input.ActionPress,
						PosInSet: idx + 1,
						SetSize:  len(items),
						OnAction: func(kind input.AccessActionKind, _ input.SurfaceEvent) bool {
							if !o.Disabled && kind == input.AccessPress {
								selectIndex(idx, false)
								return true
							}
							return false
						},
					}).
					OnClick(func(*ui.InputEvent) {
						selectIndex(idx, false)
					}).
					OnKeyDown(func(ev *ui.InputEvent) {
						if !o.Disabled && (ev.Key == input.KeySpace || ev.Key == input.KeyEnter) {
							selectIndex(idx, false)
							ev.StopPropagation()
						}
					})
				if !o.Disabled {
					ih = ih.Cursor(input.CursorPointer)
				}
				(*itemKeys)[idx] = ih.Key()
				render(c, ih, v, isSel)
			}
		})
}

// Every drives a periodic callback on the L1 motion clock when active is true.
// Turning active false immediately tears down the underlying tween track so idle
// intervals hold zero motion tracks and cause zero wakeups.
func Every(c *ui.Ctx, active bool, interval time.Duration, onTick func()) {
	if c == nil || !active || interval <= 0 || onTick == nil {
		return
	}
	ui.Scope(c, func(c *ui.Ctx) {
		tk := ui.Use(c, func() *ui.State[int] { return ui.NewState(0) })
		cur := tk.Get(c)
		tr := ui.Tween(c.KeyInt(cur&1), 0, 1, motion.TweenSpec{Duration: interval})
		ui.OnSettle(c, tr, func() {
			tk.Set(cur + 1)
			onTick()
		})
	})
}
