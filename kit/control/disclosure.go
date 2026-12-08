package control

import (
	"slices"

	"github.com/ekesti/etch/kit/focus"
	"github.com/ekesti/etch/sys/input"
	"github.com/ekesti/etch/ui"
)

// DisclosureState describes the live visibility and ChannelBank transition state
// of a Disclosure or Accordion panel.
type DisclosureState struct {
	Open     bool
	Entering bool
	Exiting  bool
	Progress ui.Float
}

// DisclosureOpts configures a headless collapsible Disclosure control.
type DisclosureOpts struct {
	Label        string
	Description  string
	TestID       string
	Disabled     bool
	Transition   ui.TransitionSpec
	KeepMounted  bool
	OnOpenChange func(bool)
}

// Disclosure binds an expandable/collapsible section to open inside an isolated
// ui.Scope, attaching RoleDisclosure, AccessExpanded, Controls, and ChannelBank
// enter/exit transitions (or collapsed retention when KeepMounted is true),
// and returning the container root ui.Handle.
func Disclosure(
	c *ui.Ctx,
	open *ui.State[bool],
	renderTrigger func(c *ui.Ctx, h ui.Handle, open bool),
	renderContent func(c *ui.Ctx, h ui.Handle, st DisclosureState),
	opts ...DisclosureOpts,
) ui.Handle {
	var o DisclosureOpts
	if len(opts) > 0 {
		o = opts[0]
	}
	var root ui.Handle
	ui.Boundary(c, func(c *ui.Ctx) {
		localOpen := ui.Use(c, func() *ui.State[bool] { return ui.NewState(false) })
		openState := open
		if openState == nil {
			openState = localOpen
		}
		isOpen := openState.Get(c)
		panelRef := ui.UseRef(c)

		setOpen := func(next bool) {
			if o.Disabled {
				return
			}
			cur := openState.Peek()
			if cur == next {
				return
			}
			openState.Set(next)
			if o.OnOpenChange != nil {
				o.OnOpenChange(next)
			}
		}
		toggle := func() {
			setOpen(!openState.Peek())
		}

		var states input.AccessStates
		if o.Disabled {
			states |= input.AccessDisabled
		} else {
			states |= input.AccessFocusable
		}
		if isOpen {
			states |= input.AccessExpanded
		}

		var actions input.AccessActions
		if !o.Disabled {
			actions = input.ActionPress | input.ActionExpand | input.ActionCollapse
		}

		root = ui.Col(c)
		root.Body(func() {
			trigger := ui.Row(c).
				Focusable().
				Disabled(o.Disabled).
				Access(ui.Access{
					Role:        input.RoleDisclosure,
					Label:       o.Label,
					Description: o.Description,
					TestID:      o.TestID,
					States:      states,
					Actions:     actions,
					OnAction: func(kind input.AccessActionKind, _ input.SurfaceEvent) bool {
						if o.Disabled {
							return false
						}
						switch kind {
						case input.AccessPress:
							toggle()
							return true
						case input.AccessExpand:
							setOpen(true)
							return true
						case input.AccessCollapse:
							setOpen(false)
							return true
						}
						return false
					},
				}).
				OnClick(func(*ui.InputEvent) {
					toggle()
				}).
				OnKeyDown(func(ev *ui.InputEvent) {
					if !o.Disabled && (ev.Key == input.KeySpace || ev.Key == input.KeyEnter) {
						toggle()
						ev.StopPropagation()
					}
				})
			if !o.Disabled {
				trigger = trigger.Cursor(input.CursorPointer)
			}

			if renderTrigger != nil {
				renderTrigger(c, trigger, isOpen)
			}

			if renderContent != nil {
				panelMounted := renderCollapsiblePanel(c, isOpen, o.Transition, o.KeepMounted, o.Label, panelRef, renderContent)
				if isOpen && panelMounted {
					trigger.AddControls(panelRef)
				}
			}
		})
	})
	return root
}

// AccordionOpts configures a headless multi-section Accordion control.
type AccordionOpts[T any] struct {
	Multiple     bool
	Collapsible  bool
	Orientation  focus.Orientation
	NoLoop       bool
	Disabled     bool
	Label        string
	Description  string
	TestID       string
	ItemDisabled func(T) bool
	ItemLabel    func(T) string
	ItemTestID   func(T) string
	Transition   ui.TransitionSpec
	KeepMounted  bool
	OnOpenChange func([]T)
}

// AccordionItemParts provides the pre-wired header Handle, item state, and
// ChannelBank-backed RenderContent helper for each section of an Accordion.
type AccordionItemParts struct {
	Header        ui.Handle
	Open          bool
	Focused       bool
	Disabled      bool
	Index         int
	Count         int
	RenderContent func(c *ui.Ctx, body func(c *ui.Ctx, h ui.Handle, st DisclosureState))
}

type accordionState struct {
	roving     *focus.RovingController
	focusedIdx *ui.State[int]
	panelRefs  []*ui.Ref
}

// Accordion builds a keyboard-navigable (ArrowUp/ArrowDown/Home/End across headers)
// collapsible section group inside an isolated ui.Scope.
func Accordion[T comparable](
	c *ui.Ctx,
	openItems *ui.State[[]T],
	items []T,
	renderItem func(c *ui.Ctx, item T, parts AccordionItemParts),
	opts ...AccordionOpts[T],
) ui.Handle {
	var o AccordionOpts[T]
	if len(opts) > 0 {
		o = opts[0]
	}
	orient := o.Orientation
	if orient == 0 {
		orient = focus.Vertical
	}
	loop := !o.NoLoop

	container := ui.Col(c)
	var groupStates input.AccessStates
	if orient == focus.Vertical {
		groupStates |= input.AccessVertical
	} else if orient == focus.Horizontal {
		groupStates |= input.AccessHorizontal
	}
	if o.Disabled {
		groupStates |= input.AccessDisabled
	}

	return container.
		Disabled(o.Disabled).
		Access(ui.Access{
			Role:        input.RoleGroup,
			Label:       o.Label,
			Description: o.Description,
			TestID:      o.TestID,
			States:      groupStates,
		}).
		Body(func() {
			rovingOpts := focus.RovingOpts{
				Orientation: orient,
				Loop:        loop,
			}
			st := ui.Use(c, func() *accordionState {
				return &accordionState{
					roving:     focus.NewRovingController(rovingOpts),
					focusedIdx: ui.NewState(-1),
				}
			})
			st.roving.SetOpts(rovingOpts)
			if cap(st.panelRefs) < len(items) {
				grown := make([]*ui.Ref, len(items))
				copy(grown, st.panelRefs)
				st.panelRefs = grown
			} else {
				st.panelRefs = st.panelRefs[:len(items)]
			}
			for i := range items {
				if st.panelRefs[i] == nil {
					st.panelRefs[i] = ui.NewRef()
				}
			}

			st.roving.Begin(len(items))
			for i, itemVal := range items {
				itemDis := o.Disabled || (o.ItemDisabled != nil && o.ItemDisabled(itemVal))
				st.roving.Register(i, nil, itemDis)
			}

			setItemOpen := func(v T, wantOpen bool) {
				if o.Disabled || (o.ItemDisabled != nil && o.ItemDisabled(v)) {
					return
				}
				var cur []T
				if openItems != nil {
					cur = openItems.Peek()
				}
				currentlyOpen := slices.Contains(cur, v)
				if currentlyOpen == wantOpen {
					return
				}
				var next []T
				if o.Multiple {
					if wantOpen {
						next = append(slices.Clone(cur), v)
					} else {
						next = make([]T, 0, len(cur))
						for _, x := range cur {
							if x != v {
								next = append(next, x)
							}
						}
					}
				} else {
					if wantOpen {
						next = []T{v}
					} else {
						if !o.Collapsible {
							return
						}
						next = nil
					}
				}
				if openItems != nil {
					openItems.Set(next)
				}
				if o.OnOpenChange != nil {
					o.OnOpenChange(slices.Clone(next))
				}
			}
			toggleItem := func(v T) {
				var cur []T
				if openItems != nil {
					cur = openItems.Peek()
				}
				setItemOpen(v, !slices.Contains(cur, v))
			}

			if renderItem == nil {
				return
			}

			for i, itemVal := range items {
				idx := i
				v := itemVal
				ui.Key(c, idx, func() {
					ui.Boundary(c, func(c *ui.Ctx) {
						headerRef := ui.UseRef(c)
						var curOpen []T
						if openItems != nil {
							curOpen = openItems.Get(c)
						}
						curFocused := st.focusedIdx.Get(c)
						itemDis := o.Disabled || (o.ItemDisabled != nil && o.ItemDisabled(v))
						itemOpen := slices.Contains(curOpen, v)
						var itemLabel, itemTestID string
						if o.ItemLabel != nil {
							itemLabel = o.ItemLabel(v)
						}
						if o.ItemTestID != nil {
							itemTestID = o.ItemTestID(v)
						}

						ui.Col(c).Body(func() {
							var hStates input.AccessStates
							if itemDis {
								hStates |= input.AccessDisabled
							} else {
								hStates |= input.AccessFocusable
							}
							if itemOpen {
								hStates |= input.AccessExpanded
							}
							var hActions input.AccessActions
							if !itemDis {
								hActions = input.ActionPress | input.ActionExpand | input.ActionCollapse
							}

							header := ui.Row(c).
								Ref(headerRef).
								Focusable().
								Disabled(itemDis).
								TabIndex(st.roving.TabIndex(c, idx)).
								OnFocus(func(bool) {
									st.focusedIdx.Set(idx)
								}).
								OnBlur(func() {
									if st.focusedIdx.Peek() == idx {
										st.focusedIdx.Set(-1)
									}
								}).
								Access(ui.Access{
									Role:     input.RoleDisclosure,
									Label:    itemLabel,
									TestID:   itemTestID,
									States:   hStates,
									Actions:  hActions,
									PosInSet: idx + 1,
									SetSize:  len(items),
									OnAction: func(kind input.AccessActionKind, _ input.SurfaceEvent) bool {
										if itemDis {
											return false
										}
										switch kind {
										case input.AccessPress:
											st.roving.SetActive(idx)
											toggleItem(v)
											return true
										case input.AccessExpand:
											st.roving.SetActive(idx)
											setItemOpen(v, true)
											return true
										case input.AccessCollapse:
											st.roving.SetActive(idx)
											setItemOpen(v, false)
											return true
										}
										return false
									},
								}).
								OnClick(func(*ui.InputEvent) {
									if itemDis {
										return
									}
									st.roving.SetActive(idx)
									toggleItem(v)
								}).
								OnKeyDown(func(ev *ui.InputEvent) {
									if itemDis {
										return
									}
									if _, moved := st.roving.HandleKey(c, idx, ev); moved {
										return
									}
									if ev.Key == input.KeySpace || ev.Key == input.KeyEnter {
										toggleItem(v)
										ev.StopPropagation()
									}
								})
							if !itemDis {
								header = header.Cursor(input.CursorPointer)
							}
							st.roving.Register(idx, headerRef, itemDis)

							panelRef := st.panelRefs[idx]
							renderContent := func(rc *ui.Ctx, body func(c *ui.Ctx, h ui.Handle, st DisclosureState)) {
								if body == nil {
									return
								}
								panelMounted := renderCollapsiblePanel(rc, itemOpen, o.Transition, o.KeepMounted, itemLabel, panelRef, body)
								if itemOpen && panelMounted {
									header.AddControls(panelRef)
								}
							}

							renderItem(c, v, AccordionItemParts{
								Header:        header,
								Open:          itemOpen,
								Focused:       curFocused == idx,
								Disabled:      itemDis,
								Index:         idx,
								Count:         len(items),
								RenderContent: renderContent,
							})
						})
					})
				})
			}
		})
}

func renderCollapsiblePanel(
	c *ui.Ctx,
	isOpen bool,
	spec ui.TransitionSpec,
	keepMounted bool,
	label string,
	panelRef *ui.Ref,
	body func(c *ui.Ctx, h ui.Handle, st DisclosureState),
) bool {
	if body == nil {
		return false
	}
	instant := spec.Instant || (spec.Duration <= 0 && spec.Delay <= 0)
	mountedOut := false

	ui.Boundary(c, func(c *ui.Ctx) {
		settledClosed := ui.Use(c, func() *ui.State[bool] { return ui.NewState(!isOpen) })
		prevOpen := ui.Use(c, func() *bool { b := isOpen; return &b })
		curOpenRef := ui.Use(c, func() *bool { return new(bool) })
		wasOpen := *prevOpen
		*prevOpen = isOpen
		*curOpenRef = isOpen

		if isOpen {
			if settledClosed.Peek() {
				settledClosed.Set(false)
			}
		} else if instant && !settledClosed.Peek() {
			settledClosed.Set(true)
		}

		closed := !isOpen && (instant || settledClosed.Get(c))
		if !keepMounted && closed {
			return
		}
		mountedOut = true

		initProg := float32(0)
		target := float32(0)
		if isOpen {
			if !wasOpen && !instant {
				initProg = 0
			} else {
				initProg = 1
			}
			target = 1
		} else if wasOpen {
			initProg = 1
		}
		prog := ui.TransitionFrom(c, initProg, target, spec)

		if !isOpen && !instant && !closed {
			ui.OnSettle(c, prog, func() {
				if !*curOpenRef {
					settledClosed.Set(true)
				}
			})
		}

		entering := isOpen && !instant && prog.Value() < 1
		exiting := !isOpen && !closed
		if keepMounted && closed {
			prog = ui.ConstFloat(0)
			exiting = false
		}

		panel := ui.Col(c).Ref(panelRef).Access(ui.Access{
			Role:  input.RoleRegion,
			Label: label,
		})
		if keepMounted && closed {
			panel = panel.Collapsed()
		}
		panel.Body(func() {
			body(c, panel, DisclosureState{
				Open:     isOpen,
				Entering: entering,
				Exiting:  exiting,
				Progress: prog,
			})
		})
	})
	return mountedOut
}
