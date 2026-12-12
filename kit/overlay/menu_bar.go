package overlay

import (
	"runtime"

	"github.com/ekesti/etch/gfx/geom"
	"github.com/ekesti/etch/kit/focus"
	"github.com/ekesti/etch/sys/input"
	"github.com/ekesti/etch/ui"
)

type contextMenuSlot struct {
	open         *ui.State[bool]
	posX, posY   *ui.State[float32]
	targetBounds geom.RectF
	pendingFocus int
}

// ContextMenu wraps a target region and opens a positioned menu on secondary
// pointer click (button 2 or optional Ctrl+click) and KeyContextMenu / Shift+F10.
func ContextMenu(
	c *ui.Ctx,
	items []MenuItem,
	renderTarget func(c *ui.Ctx, h ui.Handle),
	renderItem func(c *ui.Ctx, h ui.Handle, item MenuItem, st MenuRenderItemState),
	opts ...ContextMenuOpts,
) {
	var o ContextMenuOpts
	if len(opts) > 0 {
		o = opts[0]
	}
	loop := !o.NoLoop
	subSide := submenuSideOrDefault(o.SubmenuSide)

	ui.Boundary(c, func(c *ui.Ctx) {
		ctrlClick := runtime.GOOS == "darwin"
		switch o.CtrlClick {
		case CtrlClickEnable:
			ctrlClick = true
		case CtrlClickDisable:
			ctrlClick = false
		}

		slot := ui.Use(c, func() *contextMenuSlot {
			return &contextMenuSlot{
				open: ui.NewState(false),
				posX: ui.NewState(float32(0)),
				posY: ui.NewState(float32(0)),
			}
		})
		targetRef := ui.UseRef(c)
		openState := slot.open
		if o.Open != nil {
			openState = o.Open
		}

		isOpen := openState.Get(c)
		px := slot.posX.Get(c)
		py := slot.posY.Get(c)

		setOpen := func(next bool) {
			if openState.Peek() == next {
				return
			}
			openState.Set(next)
			if o.OnOpenChange != nil {
				o.OnOpenChange(next)
			}
		}

		openAt := func(x, y float32, focusFirst bool) {
			if o.OnNativeOpen != nil && o.OnNativeOpen(x, y) {
				return
			}
			slot.posX.Set(x)
			slot.posY.Set(y)
			if focusFirst {
				slot.pendingFocus = 1
			} else {
				slot.pendingFocus = 0
			}
			if !openState.Peek() {
				setOpen(true)
			}
		}

		targetH := ui.Box(c).Ref(targetRef)
		if !o.NonFocusable {
			targetH = targetH.Focusable()
		}
		targetH = targetH.
			OnLayout(func(bounds, _ geom.RectF) {
				slot.targetBounds = bounds
			}).
			Access(ui.Access{
				Role:        input.RoleGroup,
				Label:       o.Label,
				Description: o.Description,
				TestID:      o.TestID,
				Actions:     input.ActionShowMenu,
				OnAction: func(kind input.AccessActionKind, _ input.AccessActionEvent) bool {
					if kind == input.AccessShowMenu {
						openAt(float32(slot.targetBounds.X), float32(slot.targetBounds.Y+slot.targetBounds.H), true)
						return true
					}
					return false
				},
			})
		if renderTarget != nil {
			renderTarget(c, targetH)
		}
		targetH.
			OnPointerDown(func(ev *ui.InputEvent) {
				secondary := ev.Button == input.ButtonSecondary || (ctrlClick && ev.Button == input.ButtonPrimary && ev.Mods&input.ModCtrl != 0)
				if secondary {
					openAt(ev.WindowX, ev.WindowY, false)
					ev.PreventDefault()
					ev.StopPropagation()
				}
			}).
			OnKeyDown(func(ev *ui.InputEvent) {
				if ev.Key == input.KeyContextMenu || (ev.Key == input.KeyF10 && ev.Mods&input.ModShift != 0) {
					openAt(float32(slot.targetBounds.X), float32(slot.targetBounds.Y+slot.targetBounds.H), true)
					ev.StopPropagation()
				}
			})

		anchor := ui.AnchorOpts{
			Side:        ui.AnchorBottom,
			Align:       ui.AnchorStart,
			Offset:      py - float32(slot.targetBounds.Y+slot.targetBounds.H),
			CrossOffset: px - float32(slot.targetBounds.X),
			Margin:      8,
			NoFlip:      false,
		}

		renderContextMenuPanel(c, isOpen, px, py, targetRef, anchor, &slot.pendingFocus, setOpen, items, renderItem, o, loop, subSide)
	})
}

// PopupContextMenu renders a controlled context-menu overlay anchored at
// window DIP coordinates (px, py) relative to targetRef when open is true,
// without wrapping the caller's target node.
func PopupContextMenu(
	c *ui.Ctx,
	open *ui.State[bool],
	px, py float32,
	targetRef *ui.Ref,
	targetBounds geom.RectF,
	items []MenuItem,
	renderItem func(c *ui.Ctx, h ui.Handle, item MenuItem, st MenuRenderItemState),
	opts ...ContextMenuOpts,
) {
	var o ContextMenuOpts
	if len(opts) > 0 {
		o = opts[0]
	}
	loop := !o.NoLoop
	subSide := submenuSideOrDefault(o.SubmenuSide)

	ui.Boundary(c, func(c *ui.Ctx) {
		isOpen := false
		if open != nil {
			isOpen = open.Get(c)
		}
		pendingFocus := ui.Use(c, func() *int { v := 0; return &v })
		setOpen := func(next bool) {
			if open != nil {
				if open.Peek() == next {
					return
				}
				open.Set(next)
			}
			if o.OnOpenChange != nil {
				o.OnOpenChange(next)
			}
		}
		anchor := ui.AnchorOpts{
			Side:        ui.AnchorBottom,
			Align:       ui.AnchorStart,
			Offset:      py - float32(targetBounds.Y+targetBounds.H),
			CrossOffset: px - float32(targetBounds.X),
			Margin:      8,
			NoFlip:      false,
		}
		renderContextMenuPanel(c, isOpen, px, py, targetRef, anchor, pendingFocus, setOpen, items, renderItem, o, loop, subSide)
	})
}

func renderContextMenuPanel(
	c *ui.Ctx,
	isOpen bool,
	px, py float32,
	targetRef *ui.Ref,
	anchor ui.AnchorOpts,
	pendingFocus *int,
	setOpen func(bool),
	items []MenuItem,
	renderItem func(c *ui.Ctx, h ui.Handle, item MenuItem, st MenuRenderItemState),
	o ContextMenuOpts,
	loop bool,
	subSide ui.AnchorSide,
) {
	renderMenuPanel(c, isOpen, o.Transition, menuPanelCfg{
		items:            items,
		zOrder:           o.ZOrder,
		anchorRef:        targetRef,
		anchor:           anchor,
		closeOnSelect:    o.CloseOnSelect,
		loop:             loop,
		submenuSide:      subSide,
		typeaheadReset:   o.TypeaheadReset,
		label:            o.Label,
		transition:       o.Transition,
		flyout:           o.Flyout,
		flyoutMaterial:   o.FlyoutMaterial,
		flyoutRadius:     o.FlyoutRadius,
		flyoutFadeIn:     o.FlyoutFadeIn,
		flyoutSubmenuPad: o.FlyoutSubmenuPad,
		flyoutAnchor:     geom.RectF{X: float64(px), Y: float64(py)},
		flyoutHasAnchor:  true,
		flyoutIsContext:  true,
		initialFocusDir:  pendingFocus,
		onSelect:         o.OnSelect,
		onCloseSelf: func(r focus.DismissReason) {
			setOpen(false)
			if o.OnDismiss != nil {
				o.OnDismiss(r)
			}
			if targetRef != nil && (r == focus.DismissEscape || r == focus.DismissSelection) {
				targetRef.Focus()
			}
		},
		onCloseAll: func(r focus.DismissReason) {
			setOpen(false)
			if o.OnDismiss != nil {
				o.OnDismiss(r)
			}
			if targetRef != nil && (r == focus.DismissEscape || r == focus.DismissSelection) {
				targetRef.Focus()
			}
		},
		renderItem:      renderItem,
		renderContainer: o.RenderContainer,
	})
}

type menuBarSlot struct {
	activeIdx            *ui.State[int]
	roving               *focus.RovingController
	triggerRefs          []*ui.Ref
	justDismissedOutside bool
	dismissedIdx         int
	suppressNextClick    bool
	pendingMenuFocus     int
}

// MenuBar renders a horizontal RoleMenuBar with roving ArrowLeft/ArrowRight
// navigation, hover-switching while any menu is open, and coordinated dropdowns.
func MenuBar(
	c *ui.Ctx,
	sections []MenuBarSection,
	renderTrigger func(c *ui.Ctx, h ui.Handle, sec MenuBarSection, open bool, index int),
	renderItem func(c *ui.Ctx, h ui.Handle, item MenuItem, st MenuRenderItemState),
	opts ...MenuBarOpts,
) ui.Handle {
	var o MenuBarOpts
	if len(opts) > 0 {
		o = opts[0]
	}
	loop := !o.NoLoop
	subSide := submenuSideOrDefault(o.SubmenuSide)

	barH := ui.Row(c).
		Access(ui.Access{
			Role:        input.RoleMenuBar,
			Label:       o.Label,
			Description: o.Description,
			TestID:      o.TestID,
			States:      input.AccessHorizontal,
		})

	slot := ui.Use(c, func() *menuBarSlot {
		return &menuBarSlot{
			activeIdx: ui.NewState(-1),
			roving: focus.NewRovingController(focus.RovingOpts{
				Orientation: focus.Horizontal,
				Loop:        loop,
			}, 0),
			dismissedIdx: -1,
		}
	})
	slot.roving.SetOpts(focus.RovingOpts{
		Orientation: focus.Horizontal,
		Loop:        loop,
	})
	slot.roving.Begin(len(sections))
	if cap(slot.triggerRefs) < len(sections) {
		grown := make([]*ui.Ref, len(sections))
		copy(grown, slot.triggerRefs)
		slot.triggerRefs = grown
	} else {
		slot.triggerRefs = slot.triggerRefs[:len(sections)]
	}
	for i := range sections {
		if slot.triggerRefs[i] == nil {
			slot.triggerRefs[i] = ui.NewRef()
		}
	}

	barH.Body(func() {
		curOpen := slot.activeIdx.Get(c)
		if curOpen < 0 {
			slot.justDismissedOutside = false
			slot.dismissedIdx = -1
		}

		setActive := func(idx int) {
			if slot.activeIdx.Peek() == idx {
				return
			}
			slot.activeIdx.Set(idx)
			if o.OnOpenChange != nil {
				o.OnOpenChange(idx)
			}
		}

		moveSection := func(from, dir int, openMenu bool) {
			nxt, ok := slot.roving.Move(from, dir)
			if !ok {
				return
			}
			slot.roving.FocusItem(nxt)
			if openMenu {
				slot.pendingMenuFocus = 1
				setActive(nxt)
			}
		}

		for i := range sections {
			idx := i
			sec := sections[i]
			secOpen := curOpen == idx && !sec.Disabled
			ui.Key(c, idx, func() {
				trigH := ui.Row(c).Ref(slot.triggerRefs[idx])
				slot.roving.Register(idx, slot.triggerRefs[idx], sec.Disabled)

				states := input.AccessFocusable
				if sec.Disabled {
					states = input.AccessDisabled
				} else if secOpen {
					states |= input.AccessExpanded
				}

				trigH = trigH.
					Focusable().
					Disabled(sec.Disabled).
					TabIndex(slot.roving.TabIndex(c, idx)).
					Access(ui.Access{
						Role:     input.RoleMenuItem,
						Label:    sec.Label,
						HasPopup: input.PopupMenu,
						States:   states,
						PosInSet: idx + 1,
						SetSize:  len(sections),
						Actions:  input.ActionPress,
						OnAction: func(kind input.AccessActionKind, _ input.AccessActionEvent) bool {
							if !sec.Disabled && kind == input.AccessPress {
								slot.suppressNextClick = false
								if slot.activeIdx.Peek() == idx {
									setActive(-1)
								} else {
									slot.pendingMenuFocus = 1
									setActive(idx)
								}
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
							if slot.justDismissedOutside {
								slot.justDismissedOutside = false
								slot.suppressNextClick = slot.dismissedIdx == idx
							} else {
								slot.suppressNextClick = false
							}
						},
						OnPointerCancel: func(*ui.InputEvent) {
							slot.suppressNextClick = false
						},
						OnPointerHover: func(entered bool, _ *ui.InputEvent) {
							if entered && !sec.Disabled {
								cur := slot.activeIdx.Peek()
								if cur >= 0 && cur != idx {
									slot.roving.FocusItem(idx)
									slot.pendingMenuFocus = 0
									setActive(idx)
								}
							}
						},
					}).
					OnClick(func(*ui.InputEvent) {
						if sec.Disabled {
							return
						}
						if slot.suppressNextClick {
							slot.suppressNextClick = false
							return
						}
						if slot.activeIdx.Peek() == idx {
							setActive(-1)
						} else {
							slot.roving.SetActive(idx)
							slot.pendingMenuFocus = 0
							setActive(idx)
						}
					}).
					OnKeyDown(func(ev *ui.InputEvent) {
						if sec.Disabled {
							return
						}
						switch ev.Key {
						case input.KeyLeft:
							slot.suppressNextClick = false
							moveSection(idx, -1, slot.activeIdx.Peek() >= 0)
							ev.StopPropagation()
						case input.KeyRight:
							slot.suppressNextClick = false
							moveSection(idx, 1, slot.activeIdx.Peek() >= 0)
							ev.StopPropagation()
						case input.KeyDown, input.KeyEnter, input.KeySpace:
							slot.suppressNextClick = false
							slot.roving.SetActive(idx)
							slot.pendingMenuFocus = 1
							setActive(idx)
							ev.StopPropagation()
						case input.KeyUp:
							slot.suppressNextClick = false
							slot.roving.SetActive(idx)
							slot.pendingMenuFocus = -1
							setActive(idx)
							ev.StopPropagation()
						case input.KeyEscape:
							if slot.activeIdx.Peek() >= 0 {
								slot.suppressNextClick = false
								setActive(-1)
								ev.StopPropagation()
							}
						}
					})
				if !sec.Disabled {
					trigH = trigH.Cursor(input.CursorPointer)
				}

				if renderTrigger != nil {
					renderTrigger(c, trigH, sec, secOpen, idx)
				}
			})
		}

		ui.Box(c).Float().Body(func() {
			ui.Boundary(c, func(c *ui.Ctx) {
				openIdx := slot.activeIdx.Get(c)
				for i := range sections {
					idx := i
					sec := sections[i]
					secOpen := openIdx == idx && !sec.Disabled
					trigRef := slot.triggerRefs[idx]

					ui.Key(c, idx, func() {
						barTrigBounds, _ := trigRef.Bounds()
						renderMenuPanel(c, secOpen, o.Transition, menuPanelCfg{
							items:            sec.Items,
							zOrder:           o.ZOrder,
							anchorRef:        trigRef,
							anchor:           ui.AnchorOpts{Side: ui.AnchorBottom, Align: ui.AnchorStart, Margin: 8},
							closeOnSelect:    o.CloseOnSelect,
							loop:             loop,
							submenuSide:      subSide,
							typeaheadReset:   o.TypeaheadReset,
							label:            sec.Label,
							transition:       o.Transition,
							flyout:           o.Flyout,
							flyoutMaterial:   o.FlyoutMaterial,
							flyoutRadius:     o.FlyoutRadius,
							flyoutFadeIn:     o.FlyoutFadeIn,
							flyoutSubmenuPad: o.FlyoutSubmenuPad,
							flyoutAnchor:     barTrigBounds,
							flyoutHasAnchor:  true,
							initialFocusDir:  &slot.pendingMenuFocus,
							onSelect: func(it MenuItem) {
								if o.OnSelect != nil {
									o.OnSelect(sec, it)
								}
							},
							onCloseSelf: func(r focus.DismissReason) {
								if r == focus.DismissOutside && slot.activeIdx.Peek() != idx {
									return
								}
								setActive(-1)
								if r == focus.DismissEscape || r == focus.DismissSelection {
									trigRef.Focus()
								}
							},
							onCloseAll: func(r focus.DismissReason) {
								setActive(-1)
								if r == focus.DismissEscape || r == focus.DismissSelection {
									trigRef.Focus()
								}
							},
							onBarPrev: func() { moveSection(idx, -1, true) },
							onBarNext: func() { moveSection(idx, 1, true) },
							onOutsidePortal: func() {
								slot.justDismissedOutside = true
								slot.dismissedIdx = idx
							},
							renderItem:      renderItem,
							renderContainer: o.RenderContainer,
						})
					})
				}
			})
		})
	})

	return barH
}
