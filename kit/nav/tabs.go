// Package nav provides pure headless L3 navigation components (Tabs, Toolbar,
// Breadcrumb) built strictly on Etch's public L2 (ui), kit/focus, motion, and
// sys/input APIs with zero style lock-in and full WAI-ARIA accessibility.
package nav

import (
	"encoding/json"
	"fmt"

	"github.com/ekesti/etch"
	"github.com/ekesti/etch/kit/focus"
	"github.com/ekesti/etch/rt/motion"
	"github.com/ekesti/etch/sys/input"
	"github.com/ekesti/etch/ui"
)

// TabActivationMode controls whether arrow/typeahead focus movement in a tab
// list activates tabs immediately or requires explicit Enter/Space/Click.
type TabActivationMode uint8

const (
	TabAutomatic TabActivationMode = iota
	TabManual
)

// TabsOpts configures a headless Tabs widget.
type TabsOpts[T any] struct {
	Orientation  focus.Orientation
	Activation   TabActivationMode
	Loop         *bool
	RTL          bool
	Disabled     bool
	ItemDisabled func(T) bool
	ItemLabel    func(T) string
	ItemTestID   func(T) string
	KeepMounted  bool
	Transition   motion.TransitionSpec
	Label        string
	Description  string
	TestID       string
	DevStateKey  string
	OnChange     func(T)
}

// TabState describes the current state of an individual tab passed to the
// caller's tab item render callback.
type TabState struct {
	Selected bool
	Focused  bool
	Disabled bool
	Index    int
	Count    int
}

type tabsController[T comparable] struct {
	roving        *focus.RovingController
	ta            focus.Typeahead
	focusedIdx    *ui.State[int]
	fallbackState *ui.State[T]
	tabHandles    []ui.Handle
	panelControls [][]*ui.Ref
	prevActive    T
	hasPrevActive bool
	items         []T
	devKey        string
	devTarget     *ui.State[T]
	devUnsub      func()
}

func (c *tabsController[T]) Dispose() {
	if c.devUnsub != nil {
		c.devUnsub()
		c.devUnsub = nil
	}
	c.devKey = ""
	c.devTarget = nil
}

func (c *tabsController[T]) syncDevState(key string, target *ui.State[T], items []T) {
	c.items = items
	if key == "" && c.devUnsub == nil {
		return
	}
	if !etch.IsDev() {
		return
	}
	if c.devKey == key && c.devTarget == target {
		return
	}
	if c.devUnsub != nil {
		c.devUnsub()
		c.devUnsub = nil
	}
	c.devKey = key
	c.devTarget = target
	if key == "" || target == nil {
		return
	}
	c.devUnsub = etch.OnReload("kit.tabs."+key,
		func() ([]byte, error) {
			return json.Marshal(target.Peek())
		},
		func(b []byte) error {
			var v T
			if err := json.Unmarshal(b, &v); err != nil {
				return err
			}
			if indexOfTab(c.items, v) < 0 {
				return nil
			}
			target.Set(v)
			return nil
		},
	)
}

// TabsAPI provides composable TabList and Panel builders inside a Tabs scope.
type TabsAPI[T comparable] struct {
	ctrl       *tabsController[T]
	active     *ui.State[T]
	activeVal  T
	activeIdx  int
	focusedIdx int
	items      []T
	opts       TabsOpts[T]
}

// Active returns the currently selected tab value.
func (a TabsAPI[T]) Active() T {
	return a.activeVal
}

// Tabs binds a slice of tab items to active inside an isolated ui.Scope so
// switching tabs rebuilds only the Tabs subtree without rebuilding its parent.
func Tabs[T comparable](
	c *ui.Ctx,
	active *ui.State[T],
	items []T,
	render func(c *ui.Ctx, api TabsAPI[T]),
	opts ...TabsOpts[T],
) {
	if render == nil {
		return
	}
	var o TabsOpts[T]
	if len(opts) > 0 {
		o = opts[0]
	}

	ui.ScopeWhen(c, true, func(c *ui.Ctx) {
		loop := true
		if o.Loop != nil {
			loop = *o.Loop
		}
		rovingOpts := focus.RovingOpts{
			Orientation: o.Orientation,
			Loop:        loop,
			RTL:         o.RTL,
		}

		ctrl := ui.Use(c, func() *tabsController[T] {
			var initVal T
			if len(items) > 0 {
				initVal = items[0]
			}
			initIdx := 0
			if active != nil {
				cur := active.Peek()
				if idx := indexOfTab(items, cur); idx >= 0 {
					initIdx = idx
				}
			}
			return &tabsController[T]{
				roving:        focus.NewRovingController(rovingOpts, initIdx),
				focusedIdx:    ui.NewState(-1),
				fallbackState: ui.NewState(initVal),
			}
		})
		ctrl.roving.SetOpts(rovingOpts)

		activeState := active
		if activeState == nil {
			activeState = ctrl.fallbackState
		}
		ctrl.syncDevState(o.DevStateKey, activeState, items)
		activeVal := activeState.Get(c)
		activeIdx := indexOfTab(items, activeVal)

		if !ctrl.hasPrevActive || ctrl.prevActive != activeVal {
			ctrl.prevActive = activeVal
			ctrl.hasPrevActive = true
			if activeIdx >= 0 {
				ctrl.roving.SetActive(activeIdx)
			}
		}

		focusedIdx := ctrl.focusedIdx.Get(c)

		if cap(ctrl.tabHandles) < len(items) {
			ctrl.tabHandles = make([]ui.Handle, len(items))
		} else {
			ctrl.tabHandles = ctrl.tabHandles[:len(items)]
			clear(ctrl.tabHandles)
		}
		if cap(ctrl.panelControls) < len(items) {
			grown := make([][]*ui.Ref, len(items))
			copy(grown, ctrl.panelControls)
			ctrl.panelControls = grown
		} else {
			ctrl.panelControls = ctrl.panelControls[:len(items)]
		}
		for i := range items {
			if len(ctrl.panelControls[i]) == 0 {
				ctrl.panelControls[i] = make([]*ui.Ref, 1)
			}
		}

		api := TabsAPI[T]{
			ctrl:       ctrl,
			active:     activeState,
			activeVal:  activeVal,
			activeIdx:  activeIdx,
			focusedIdx: focusedIdx,
			items:      items,
			opts:       o,
		}
		render(c, api)
	})
}

// TabList creates the root tablist container (ui.Row or ui.Col depending on
// Orientation) with RoleTabList, orientation ARIA state, and roving keyboard
// navigation, and returns its ui.Handle for caller styling.
func (a TabsAPI[T]) TabList(
	c *ui.Ctx,
	body func(renderTabItems func(func(c *ui.Ctx, h ui.Handle, item T, st TabState))),
) ui.Handle {
	var listHandle ui.Handle
	if a.opts.Orientation == focus.Vertical {
		listHandle = ui.Col(c)
	} else {
		listHandle = ui.Row(c)
	}

	var listStates input.AccessStates
	switch a.opts.Orientation {
	case focus.Vertical:
		listStates |= input.AccessVertical
	case focus.Horizontal:
		listStates |= input.AccessHorizontal
	default:
		listStates |= input.AccessHorizontal | input.AccessVertical
	}
	if a.opts.Disabled {
		listStates |= input.AccessDisabled
	}

	listHandle = listHandle.
		Disabled(a.opts.Disabled).
		Access(ui.Access{
			Role:        input.RoleTabList,
			Label:       a.opts.Label,
			Description: a.opts.Description,
			TestID:      a.opts.TestID,
			States:      listStates,
		})

	if body == nil {
		return listHandle
	}

	return listHandle.Body(func() {
		renderTabItems := func(itemRender func(c *ui.Ctx, h ui.Handle, item T, st TabState)) {
			if itemRender == nil {
				return
			}
			ctrl := a.ctrl
			roving := ctrl.roving
			count := len(a.items)
			roving.Begin(count)

			isItemDisabled := func(i int) bool {
				if i < 0 || i >= count {
					return true
				}
				return a.opts.Disabled || (a.opts.ItemDisabled != nil && a.opts.ItemDisabled(a.items[i]))
			}
			itemLabelAt := func(i int) string {
				if i < 0 || i >= count {
					return ""
				}
				return resolveTabLabel(a.items[i], a.opts.ItemLabel)
			}

			// Pre-populate disabled flags so TabIndex sees the full set on iteration 0.
			for i := 0; i < count; i++ {
				roving.Register(i, nil, isItemDisabled(i))
			}

			selectIndex := func(idx int) {
				if isItemDisabled(idx) {
					return
				}
				next := a.items[idx]
				changed := next != a.active.Peek()
				a.active.Set(next)
				if changed && a.opts.OnChange != nil {
					a.opts.OnChange(next)
				}
			}

			for i, itemVal := range a.items {
				idx := i
				item := itemVal
				dis := isItemDisabled(idx)
				sel := idx == a.activeIdx
				foc := idx == a.focusedIdx
				lbl := itemLabelAt(idx)
				var itemTestID string
				if a.opts.ItemTestID != nil {
					itemTestID = a.opts.ItemTestID(item)
				}

				var states input.AccessStates
				if dis {
					states |= input.AccessDisabled
				} else {
					states |= input.AccessFocusable
				}
				if sel {
					states |= input.AccessSelected | input.AccessChecked
				}

				ui.Key(c, idx, func() {
					tabRef := ui.UseRef(c)
					h := ui.Row(c).Ref(tabRef)
					roving.Register(idx, tabRef, dis)
					if idx < len(ctrl.tabHandles) {
						ctrl.tabHandles[idx] = h
					}

					h = h.
						Focusable().
						Disabled(dis).
						TabIndex(roving.TabIndex(c, idx)).
						OnFocus(func(bool) {
							roving.SetActive(idx)
							ctrl.focusedIdx.Set(idx)
						}).
						OnBlur(func() {
							if ctrl.focusedIdx.Peek() == idx {
								ctrl.focusedIdx.Set(-1)
							}
						}).
						Access(ui.Access{
							Role:     input.RoleTab,
							Label:    lbl,
							TestID:   itemTestID,
							States:   states,
							Actions:  input.ActionPress,
							PosInSet: idx + 1,
							SetSize:  count,
							Controls: ctrl.panelControls[idx],
							OnAction: func(kind input.AccessActionKind, _ input.SurfaceEvent) bool {
								if !dis && kind == input.AccessPress {
									roving.FocusItem(idx)
									selectIndex(idx)
									return true
								}
								return false
							},
						}).
						OnClick(func(*ui.InputEvent) {
							if !dis {
								ctrl.ta.Clear()
								roving.FocusItem(idx)
								selectIndex(idx)
							}
						}).
						OnKeyDown(func(ev *ui.InputEvent) {
							if a.opts.Disabled {
								return
							}
							if nxt, moved := roving.HandleKey(c, idx, ev); moved {
								ctrl.ta.Clear()
								if a.opts.Activation == TabAutomatic {
									selectIndex(nxt)
								}
								return
							}
							if a.opts.Activation == TabManual && !dis && (ev.Key == input.KeyEnter || ev.Key == input.KeySpace) {
								ctrl.ta.Clear()
								selectIndex(idx)
								ev.StopPropagation()
								return
							}
							if nxt, ok := ctrl.ta.MatchKey(ev, count, idx, itemLabelAt, isItemDisabled); ok {
								roving.FocusItem(nxt)
								if a.opts.Activation == TabAutomatic {
									selectIndex(nxt)
								}
								ev.StopPropagation()
							}
						})
					if !dis {
						h = h.Cursor(input.CursorPointer)
					}

					itemRender(c, h, item, TabState{
						Selected: sel,
						Focused:  foc,
						Disabled: dis,
						Index:    idx,
						Count:    count,
					})
				})
			}
		}
		body(renderTabItems)
	})
}

// Panel renders the tabpanel associated with item. When KeepMounted is false,
// ui.Presence drives smooth enter/exit transitions and deterministic unmount.
// When KeepMounted is true, inactive panels remain mounted and collapsed so
// inner state is preserved without taking layout space or AT visibility.
func (a TabsAPI[T]) Panel(c *ui.Ctx, item T, body func(c *ui.Ctx, h ui.Handle, st ui.PresenceState)) {
	idx := indexOfTab(a.items, item)
	if idx < 0 {
		return
	}
	isSelected := idx == a.activeIdx
	label := resolveTabLabel(item, a.opts.ItemLabel)
	ctrl := a.ctrl

	if a.opts.KeepMounted {
		ui.Key(c, idx, func() {
			ui.ScopeWhen(c, true, func(c *ui.Ctx) {
				panelRef := ui.UseRef(c)
				p := ui.Col(c).
					Access(ui.Access{
						Role:  input.RoleTabPanel,
						Label: label,
					})
				if isSelected {
					p = p.Ref(panelRef)
					ctrl.panelControls[idx][0] = panelRef
					if idx < len(ctrl.tabHandles) {
						ctrl.tabHandles[idx].AddControls(panelRef)
					}
				} else {
					ctrl.panelControls[idx][0] = nil
					p = p.Collapsed()
				}
				p.Body(func() {
					if body != nil {
						var prog ui.Float
						if isSelected {
							prog = ui.Float{}.Add(c, 1)
						}
						body(c, p, ui.PresenceState{
							Phase:    ui.PresencePresent,
							Shown:    isSelected,
							Progress: prog,
						})
					}
				})
			})
		})
		return
	}

	if !isSelected {
		ctrl.panelControls[idx][0] = nil
	}
	ui.Key(c, idx, func() {
		ui.Presence(c, isSelected, a.opts.Transition, func(c *ui.Ctx, st ui.PresenceState) {
			panelRef := ui.UseRef(c)
			p := ui.Col(c).
				Access(ui.Access{
					Role:  input.RoleTabPanel,
					Label: label,
				})
			if isSelected {
				p = p.Ref(panelRef)
				ctrl.panelControls[idx][0] = panelRef
				if idx < len(ctrl.tabHandles) {
					ctrl.tabHandles[idx].AddControls(panelRef)
				}
			} else {
				ctrl.panelControls[idx][0] = nil
			}
			p.Body(func() {
				if body != nil {
					body(c, p, st)
				}
			})
		})
	})
}

func indexOfTab[T comparable](items []T, target T) int {
	for i := range items {
		if items[i] == target {
			return i
		}
	}
	return -1
}

func resolveTabLabel[T any](item T, fn func(T) string) string {
	if fn != nil {
		return fn(item)
	}
	if s, ok := any(item).(string); ok {
		return s
	}
	if s, ok := any(item).(fmt.Stringer); ok {
		return s.String()
	}
	return ""
}
