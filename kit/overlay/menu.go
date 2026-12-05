package overlay

import (
	"sync/atomic"
	"time"

	"github.com/ekesti/etch/gfx/geom"
	"github.com/ekesti/etch/kit/focus"
	"github.com/ekesti/etch/rt/motion"
	"github.com/ekesti/etch/sys/input"
	"github.com/ekesti/etch/ui"
)

// MenuItemKind distinguishes actionable, toggle, structural, and submenu items.
type MenuItemKind uint8

const (
	MenuAction MenuItemKind = iota
	MenuCheckbox
	MenuRadio
	MenuSeparator
	MenuGroup
	MenuSubmenu
)

// MenuItem describes a single entry in a headless Menu, ContextMenu, or MenuBar.
type MenuItem struct {
	ID         string
	Kind       MenuItemKind
	Label      string
	Shortcut   string
	Disabled   bool
	Checked    bool
	GroupLabel string
	Children   []MenuItem
	Data       any
	OnSelect   func()
}

// MenuRenderItemState passes live interaction and hierarchy state to renderItem.
type MenuRenderItemState struct {
	Highlighted bool
	Focused     bool
	Disabled    bool
	Checked     bool
	SubmenuOpen bool
	Index       int
	Count       int
}

// MenuOpts configures a headless Menu overlay.
type MenuOpts struct {
	Anchor          ui.AnchorOpts
	ZOrder          int32
	Transition      motion.TransitionSpec
	CloseOnSelect   *bool
	Loop            *bool
	SubmenuSide     ui.AnchorSide
	TypeaheadReset  time.Duration
	Label           string
	OnSelect        func(MenuItem)
	OnOpenChange    func(bool)
	RenderContainer func(c *ui.Ctx, h ui.Handle, st ui.PresenceState)
}

// ContextMenuOpts configures a headless ContextMenu attached to a target region.
type ContextMenuOpts struct {
	ZOrder          int32
	Transition      motion.TransitionSpec
	CloseOnSelect   *bool
	Loop            *bool
	SubmenuSide     ui.AnchorSide
	TypeaheadReset  time.Duration
	Label           string
	CtrlClick       bool
	OnSelect        func(MenuItem)
	OnOpenChange    func(bool)
	RenderContainer func(c *ui.Ctx, h ui.Handle, st ui.PresenceState)
}

// MenuBarSection describes one top-level menu trigger and its items inside MenuBar.
type MenuBarSection struct {
	ID       string
	Label    string
	Disabled bool
	Items    []MenuItem
}

// MenuBarOpts configures a horizontal MenuBar with roving focus and hover-switch.
type MenuBarOpts struct {
	ZOrder          int32
	Transition      motion.TransitionSpec
	CloseOnSelect   *bool
	Loop            *bool
	SubmenuSide     ui.AnchorSide
	TypeaheadReset  time.Duration
	Label           string
	OnSelect        func(section MenuBarSection, item MenuItem)
	OnOpenChange    func(activeIndex int)
	RenderContainer func(c *ui.Ctx, h ui.Handle, st ui.PresenceState)
}

type menuTriggerSlot struct {
	controlsBuf          []ui.NodeKey
	justDismissedOutside bool
	suppressNextClick    bool
	pendingFocus         int
}

type menuPanelSlot struct {
	hilite          *ui.State[int]
	openSub         *ui.State[int]
	roving          *focus.RovingController
	ta              focus.Typeahead
	itemKeys        []ui.NodeKey
	subInitialFocus int
}

type menuPanelCfg struct {
	items           []MenuItem
	zOrder          int32
	transition      motion.TransitionSpec
	anchorKey       ui.NodeKey
	anchor          ui.AnchorOpts
	closeOnSelect   *bool
	loop            bool
	submenuSide     ui.AnchorSide
	typeaheadReset  time.Duration
	label           string
	isSubmenu       bool
	parentItemKey   ui.NodeKey
	initialFocusDir *int
	onSelect        func(MenuItem)
	onCloseSelf     func(focus.DismissReason)
	onCloseAll      func(focus.DismissReason)
	onBarPrev       func()
	onBarNext       func()
	onOutsidePortal func()
	renderItem      func(c *ui.Ctx, h ui.Handle, item MenuItem, st MenuRenderItemState)
	renderContainer func(c *ui.Ctx, h ui.Handle, st ui.PresenceState)
	onMountedKey    func(ui.NodeKey)
}

func isMenuNavigable(it MenuItem) bool {
	if it.Disabled {
		return false
	}
	return it.Kind != MenuSeparator && it.Kind != MenuGroup
}

func flattenMenuItems(items []MenuItem) []MenuItem {
	hasNestedGroup := false
	for i := range items {
		if items[i].Kind == MenuGroup && len(items[i].Children) > 0 {
			hasNestedGroup = true
			break
		}
	}
	if !hasNestedGroup {
		return items
	}
	out := make([]MenuItem, 0, len(items))
	for i := range items {
		it := items[i]
		if it.Kind == MenuGroup && len(it.Children) > 0 {
			hdr := it
			hdr.Children = nil
			out = append(out, hdr)
			out = append(out, it.Children...)
			continue
		}
		out = append(out, it)
	}
	return out
}

func menuAnchorOrDefault(a ui.AnchorOpts) ui.AnchorOpts {
	if a == (ui.AnchorOpts{}) {
		return ui.AnchorOpts{
			Side:   ui.AnchorBottom,
			Align:  ui.AnchorStart,
			Offset: 4,
			Margin: 8,
		}
	}
	return a
}

func submenuSideOrDefault(s ui.AnchorSide) ui.AnchorSide {
	if s == 0 {
		return ui.AnchorRight
	}
	return s
}

// Menu renders a trigger button and a headless keyboard-navigable dropdown menu
// supporting actions, checkboxes, radio items, separators, group headers,
// typeahead search, and nested submenus.
func Menu(
	c *ui.Ctx,
	open *ui.State[bool],
	items []MenuItem,
	renderTrigger func(c *ui.Ctx, h ui.Handle, open bool),
	renderItem func(c *ui.Ctx, h ui.Handle, item MenuItem, st MenuRenderItemState),
	opts ...MenuOpts,
) {
	var o MenuOpts
	if len(opts) > 0 {
		o = opts[0]
	}
	loop := boolDefault(o.Loop, true)
	anchor := menuAnchorOrDefault(o.Anchor)
	subSide := submenuSideOrDefault(o.SubmenuSide)

	ui.ScopeWhen(c, true, func(c *ui.Ctx) {
		slot := ui.Use(c, func() *menuTriggerSlot {
			return &menuTriggerSlot{
				controlsBuf: make([]ui.NodeKey, 1),
			}
		})

		isOpen := false
		if open != nil {
			isOpen = open.Get(c)
		}
		if !isOpen {
			slot.controlsBuf[0] = 0
			slot.justDismissedOutside = false
			slot.pendingFocus = 0
		}

		setOpen := func(next bool, reason focus.DismissReason) {
			if open != nil {
				if open.Peek() == next {
					return
				}
				open.Set(next)
			}
			if o.OnOpenChange != nil {
				o.OnOpenChange(next)
			}
			_ = reason
		}

		trigKey := c.KeyStrID("trigger")
		trigStates := input.AccessFocusable
		if isOpen {
			trigStates |= input.AccessExpanded
		}

		trigH := ui.Box(c.KeyStr("trigger")).
			Focusable().
			Cursor(input.CursorPointer).
			Access(ui.Access{
				Role:     input.RoleButton,
				Label:    o.Label,
				States:   trigStates,
				HasPopup: input.PopupMenu,
				Controls: slot.controlsBuf,
				Actions:  input.ActionPress,
				OnAction: func(kind input.AccessActionKind, _ input.SurfaceEvent) bool {
					if kind == input.AccessPress {
						slot.suppressNextClick = false
						if isOpen {
							setOpen(false, focus.DismissProgrammatic)
						} else {
							slot.pendingFocus = 1
							setOpen(true, focus.DismissProgrammatic)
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
						slot.suppressNextClick = true
						slot.justDismissedOutside = false
					} else {
						slot.suppressNextClick = false
					}
				},
				OnPointerCancel: func(*ui.InputEvent) {
					slot.suppressNextClick = false
				},
			}).
			OnClick(func(*ui.InputEvent) {
				if slot.suppressNextClick {
					slot.suppressNextClick = false
					return
				}
				if open != nil && open.Peek() {
					setOpen(false, focus.DismissProgrammatic)
				} else {
					setOpen(true, focus.DismissProgrammatic)
				}
			}).
			OnKeyDown(func(ev *ui.InputEvent) {
				switch ev.Key {
				case input.KeyEnter, input.KeySpace, input.KeyDown:
					slot.suppressNextClick = false
					slot.pendingFocus = 1
					setOpen(true, focus.DismissProgrammatic)
					ev.StopPropagation()
				case input.KeyUp:
					slot.suppressNextClick = false
					slot.pendingFocus = -1
					setOpen(true, focus.DismissProgrammatic)
					ev.StopPropagation()
				case input.KeyEscape:
					if isOpen {
						slot.suppressNextClick = false
						setOpen(false, focus.DismissEscape)
						ev.StopPropagation()
					}
				}
			})

		if renderTrigger != nil {
			renderTrigger(c, trigH, isOpen)
		}

		ui.PresenceWhen(c, isOpen, true, o.Transition, func(c *ui.Ctx, st ui.PresenceState) {
			renderMenuPanel(c, st, menuPanelCfg{
				items:           items,
				zOrder:          o.ZOrder,
				transition:      o.Transition,
				anchorKey:       trigKey,
				anchor:          anchor,
				closeOnSelect:   o.CloseOnSelect,
				loop:            loop,
				submenuSide:     subSide,
				typeaheadReset:  o.TypeaheadReset,
				label:           o.Label,
				initialFocusDir: &slot.pendingFocus,
				onSelect:        o.OnSelect,
				onCloseSelf: func(reason focus.DismissReason) {
					if reason == focus.DismissEscape || reason == focus.DismissSelection {
						c.Focus(trigKey)
					}
					setOpen(false, reason)
				},
				onCloseAll: func(reason focus.DismissReason) {
					if reason == focus.DismissEscape || reason == focus.DismissSelection {
						c.Focus(trigKey)
					}
					setOpen(false, reason)
				},
				onOutsidePortal: func() {
					slot.justDismissedOutside = true
				},
				renderItem:      renderItem,
				renderContainer: o.RenderContainer,
				onMountedKey: func(k ui.NodeKey) {
					if !st.Exiting && isOpen {
						slot.controlsBuf[0] = k
					} else {
						slot.controlsBuf[0] = 0
					}
				},
			})
		})
	})
}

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
	loop := boolDefault(o.Loop, true)
	subSide := submenuSideOrDefault(o.SubmenuSide)

	ui.ScopeWhen(c, true, func(c *ui.Ctx) {
		slot := ui.Use(c, func() *contextMenuSlot {
			return &contextMenuSlot{
				open: ui.NewState(false),
				posX: ui.NewState(float32(0)),
				posY: ui.NewState(float32(0)),
			}
		})

		isOpen := slot.open.Get(c)
		px := slot.posX.Get(c)
		py := slot.posY.Get(c)

		setOpen := func(next bool) {
			if slot.open.Peek() == next {
				return
			}
			slot.open.Set(next)
			if o.OnOpenChange != nil {
				o.OnOpenChange(next)
			}
		}

		openAt := func(x, y float32, focusFirst bool) {
			slot.posX.Set(x)
			slot.posY.Set(y)
			if focusFirst {
				slot.pendingFocus = 1
			} else {
				slot.pendingFocus = 0
			}
			if !slot.open.Peek() {
				setOpen(true)
			}
		}

		targetKey := c.KeyStrID("target")
		targetH := ui.Box(c.KeyStr("target")).
			Focusable().
			OnLayout(func(bounds, _ geom.RectF) {
				slot.targetBounds = bounds
			}).
			Access(ui.Access{
				Role:    input.RoleGroup,
				Label:   o.Label,
				Actions: input.ActionShowMenu,
				OnAction: func(kind input.AccessActionKind, _ input.SurfaceEvent) bool {
					if kind == input.AccessShowMenu {
						openAt(float32(slot.targetBounds.X), float32(slot.targetBounds.Y+slot.targetBounds.H), true)
						return true
					}
					return false
				},
			}).
			Input(ui.Input{
				OnPointerDown: func(ev *ui.InputEvent) {
					secondary := ev.Button == 2 || (o.CtrlClick && ev.Button == 0 && ev.Mods&input.ModCtrl != 0)
					if secondary {
						openAt(ev.WindowX, ev.WindowY, false)
						ev.PreventDefault()
						ev.StopPropagation()
					}
				},
			}).
			OnKeyDown(func(ev *ui.InputEvent) {
				if ev.Key == input.KeyContextMenu || (ev.Key == input.KeyF10 && ev.Mods&input.ModShift != 0) {
					openAt(float32(slot.targetBounds.X), float32(slot.targetBounds.Y+slot.targetBounds.H), true)
					ev.StopPropagation()
				}
			})

		if renderTarget != nil {
			renderTarget(c, targetH)
		}

		anchor := ui.AnchorOpts{
			Side:        ui.AnchorBottom,
			Align:       ui.AnchorStart,
			Offset:      py - float32(slot.targetBounds.Y+slot.targetBounds.H),
			CrossOffset: px - float32(slot.targetBounds.X),
			NoFlip:      true,
		}

		ui.PresenceWhen(c, isOpen, true, o.Transition, func(c *ui.Ctx, st ui.PresenceState) {
			renderMenuPanel(c, st, menuPanelCfg{
				items:           items,
				zOrder:          o.ZOrder,
				transition:      o.Transition,
				anchorKey:       targetKey,
				anchor:          anchor,
				closeOnSelect:   o.CloseOnSelect,
				loop:            loop,
				submenuSide:     subSide,
				typeaheadReset:  o.TypeaheadReset,
				label:           o.Label,
				initialFocusDir: &slot.pendingFocus,
				onSelect:        o.OnSelect,
				onCloseSelf: func(reason focus.DismissReason) {
					if reason == focus.DismissEscape {
						c.Focus(targetKey)
					}
					setOpen(false)
				},
				onCloseAll: func(reason focus.DismissReason) {
					if reason == focus.DismissEscape {
						c.Focus(targetKey)
					}
					setOpen(false)
				},
				renderItem:      renderItem,
				renderContainer: o.RenderContainer,
			})
		})
	})
}

var nextMenuBarID atomic.Uint64

type menuBarSlot struct {
	idBase               uint64
	activeIdx            *ui.State[int]
	roving               *focus.RovingController
	triggerKeys          []ui.NodeKey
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
	loop := boolDefault(o.Loop, true)
	subSide := submenuSideOrDefault(o.SubmenuSide)

	barH := ui.Row(c).
		Access(ui.Access{
			Role:   input.RoleMenuBar,
			Label:  o.Label,
			States: input.AccessHorizontal,
		})

	slot := ui.Use(c, func() *menuBarSlot {
		return &menuBarSlot{
			idBase:    nextMenuBarID.Add(1) << 24,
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
	if cap(slot.triggerKeys) < len(sections) {
		slot.triggerKeys = make([]ui.NodeKey, len(sections))
	} else {
		slot.triggerKeys = slot.triggerKeys[:len(sections)]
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
			slot.roving.FocusItem(c, nxt)
			if openMenu {
				slot.pendingMenuFocus = 1
				setActive(nxt)
			}
		}

		for i := range sections {
			idx := i
			sec := sections[i]
			secOpen := curOpen == idx && !sec.Disabled
			keyU64 := slot.idBase | uint64(idx)
			trigH := ui.Row(c.KeyU64(keyU64))
			trigKey := trigH.Key()
			slot.triggerKeys[idx] = trigKey
			slot.roving.Register(idx, trigKey, sec.Disabled)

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
					OnAction: func(kind input.AccessActionKind, _ input.SurfaceEvent) bool {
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
								slot.roving.FocusItem(c, idx)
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
		}

		ui.Box(c.KeyU64(slot.idBase | 0x800000)).Float().Body(func() {
			ui.ScopeWhen(c, true, func(c *ui.Ctx) {
				openIdx := slot.activeIdx.Get(c)
				for i := range sections {
					idx := i
					sec := sections[i]
					secOpen := openIdx == idx && !sec.Disabled
					trigKey := slot.triggerKeys[idx]

					ui.PresenceWhen(c.KeyU64(uint64(idx)), secOpen, true, o.Transition, func(c *ui.Ctx, st ui.PresenceState) {
						renderMenuPanel(c, st, menuPanelCfg{
							items:           sec.Items,
							zOrder:          o.ZOrder,
							transition:      o.Transition,
							anchorKey:       trigKey,
							anchor:          menuAnchorOrDefault(ui.AnchorOpts{}),
							closeOnSelect:   o.CloseOnSelect,
							loop:            loop,
							submenuSide:     subSide,
							typeaheadReset:  o.TypeaheadReset,
							label:           sec.Label,
							initialFocusDir: &slot.pendingMenuFocus,
							onSelect: func(it MenuItem) {
								if o.OnSelect != nil {
									o.OnSelect(sec, it)
								}
							},
							onCloseSelf: func(reason focus.DismissReason) {
								if reason == focus.DismissEscape || reason == focus.DismissSelection {
									c.Focus(trigKey)
								}
								setActive(-1)
							},
							onCloseAll: func(reason focus.DismissReason) {
								if reason == focus.DismissEscape || reason == focus.DismissSelection {
									c.Focus(trigKey)
								}
								setActive(-1)
							},
							onBarPrev: func() {
								moveSection(idx, -1, true)
							},
							onBarNext: func() {
								moveSection(idx, 1, true)
							},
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

func renderMenuPanel(c *ui.Ctx, st ui.PresenceState, cfg menuPanelCfg) {
	items := flattenMenuItems(cfg.items)
	slot := ui.Use(c, func() *menuPanelSlot {
		return &menuPanelSlot{
			hilite:  ui.NewState(-1),
			openSub: ui.NewState(-1),
			roving: focus.NewRovingController(focus.RovingOpts{
				Orientation: focus.Vertical,
				Loop:        cfg.loop,
			}, 0),
			ta: focus.Typeahead{ResetDelay: cfg.typeaheadReset},
		}
	})
	slot.roving.SetOpts(focus.RovingOpts{
		Orientation: focus.Vertical,
		Loop:        cfg.loop,
	})
	slot.ta.ResetDelay = cfg.typeaheadReset

	if cap(slot.itemKeys) < len(items) {
		slot.itemKeys = make([]ui.NodeKey, len(items))
	} else {
		slot.itemKeys = slot.itemKeys[:len(items)]
		clear(slot.itemKeys)
	}

	// Count actionable items for WAI-ARIA PosInSet / SetSize.
	setSize := 0
	for i := range items {
		if items[i].Kind != MenuSeparator && items[i].Kind != MenuGroup {
			setSize++
		}
	}

	slot.roving.Begin(len(items))
	for i := range items {
		k := c.KeyIntID(i)
		slot.itemKeys[i] = k
		slot.roving.Register(i, k, !isMenuNavigable(items[i]))
	}

	if cfg.initialFocusDir != nil && *cfg.initialFocusDir != 0 && !st.Exiting {
		dir := *cfg.initialFocusDir
		*cfg.initialFocusDir = 0
		var target int
		var ok bool
		if dir > 0 {
			target, ok = slot.roving.FirstEnabled()
		} else {
			target, ok = slot.roving.LastEnabled()
		}
		if ok {
			slot.hilite.Set(target)
			slot.roving.FocusItem(c, target)
		}
	}

	currentIdx := func() int {
		if fk, ok := c.FocusedKey(); ok && fk != 0 {
			for i, k := range slot.itemKeys {
				if k == fk {
					return i
				}
			}
		}
		if cur := slot.hilite.Peek(); cur >= 0 && cur < len(items) {
			return cur
		}
		return -1
	}

	moveTo := func(idx int) {
		if idx < 0 || idx >= len(items) || !isMenuNavigable(items[idx]) {
			return
		}
		slot.hilite.Set(idx)
		slot.roving.FocusItem(c, idx)
	}

	activateIdx := func(idx int) {
		if idx < 0 || idx >= len(items) || !isMenuNavigable(items[idx]) {
			return
		}
		it := items[idx]
		if it.Kind == MenuSubmenu {
			slot.hilite.Set(idx)
			slot.subInitialFocus = 1
			slot.openSub.Set(idx)
			return
		}
		closeSel := it.Kind == MenuAction
		if cfg.closeOnSelect != nil {
			closeSel = *cfg.closeOnSelect
		}
		if closeSel && cfg.onCloseAll != nil {
			cfg.onCloseAll(focus.DismissSelection)
		}
		if it.OnSelect != nil {
			it.OnSelect()
		}
		if cfg.onSelect != nil {
			cfg.onSelect(it)
		}
	}

	handleKeyDown := func(ev *ui.InputEvent) {
		cur := currentIdx()
		switch ev.Key {
		case input.KeyDown:
			if cur < 0 {
				if nxt, ok := slot.roving.FirstEnabled(); ok {
					moveTo(nxt)
					ev.StopPropagation()
				}
				return
			}
			if nxt, ok := slot.roving.Move(cur, 1); ok {
				moveTo(nxt)
				ev.StopPropagation()
			}
		case input.KeyUp:
			if cur < 0 {
				if nxt, ok := slot.roving.LastEnabled(); ok {
					moveTo(nxt)
					ev.StopPropagation()
				}
				return
			}
			if nxt, ok := slot.roving.Move(cur, -1); ok {
				moveTo(nxt)
				ev.StopPropagation()
			}
		case input.KeyHome:
			if nxt, ok := slot.roving.FirstEnabled(); ok {
				moveTo(nxt)
				ev.StopPropagation()
			}
		case input.KeyEnd:
			if nxt, ok := slot.roving.LastEnabled(); ok {
				moveTo(nxt)
				ev.StopPropagation()
			}
		case input.KeyPageUp, input.KeyPageDown:
			if nxt, moved := slot.roving.HandleKey(c, max(cur, 0), ev); moved {
				slot.hilite.Set(nxt)
			}
		case input.KeyEnter, input.KeySpace:
			if cur >= 0 {
				activateIdx(cur)
				ev.StopPropagation()
			}
		case input.KeyRight:
			if cur >= 0 && items[cur].Kind == MenuSubmenu && !items[cur].Disabled {
				slot.subInitialFocus = 1
				slot.openSub.Set(cur)
				ev.StopPropagation()
			} else if !cfg.isSubmenu && cfg.onBarNext != nil {
				cfg.onBarNext()
				ev.StopPropagation()
			}
		case input.KeyLeft:
			if cfg.isSubmenu {
				if cfg.onCloseSelf != nil {
					cfg.onCloseSelf(focus.DismissProgrammatic)
				}
				if cfg.parentItemKey != 0 {
					c.Focus(cfg.parentItemKey)
				}
				ev.StopPropagation()
			} else if cfg.onBarPrev != nil {
				cfg.onBarPrev()
				ev.StopPropagation()
			}
		case input.KeyEscape:
			if cfg.onCloseSelf != nil {
				cfg.onCloseSelf(focus.DismissEscape)
			}
			if cfg.isSubmenu && cfg.parentItemKey != 0 {
				c.Focus(cfg.parentItemKey)
			}
			ev.StopPropagation()
		default:
			if idx, ok := slot.ta.MatchKey(
				ev,
				len(items),
				max(cur, 0),
				func(i int) string { return items[i].Label },
				func(i int) bool { return !isMenuNavigable(items[i]) },
			); ok {
				moveTo(idx)
				ev.StopPropagation()
			}
		}
	}

	handleTextInput := func(ev *ui.InputEvent) {
		if ev.Text == "" || ev.Text == " " {
			return
		}
		cur := currentIdx()
		if idx, ok := slot.ta.MatchText(
			ev.Text,
			ev.Timestamp,
			len(items),
			max(cur, 0),
			func(i int) string { return items[i].Label },
			func(i int) bool { return !isMenuNavigable(items[i]) },
		); ok {
			moveTo(idx)
			ev.StopPropagation()
		}
	}

	portal := ui.Col(c.KeyStr("menu")).
		Float().
		Portal(ui.PortalOpts{
			ZOrder:           cfg.zOrder,
			DismissOnOutside: true,
			DismissOnEscape:  true,
			AnchorKey:        cfg.anchorKey,
			Anchor:           cfg.anchor,
			OnDismiss: func() {
				if cfg.onOutsidePortal != nil {
					cfg.onOutsidePortal()
				}
				if cfg.onCloseSelf != nil {
					cfg.onCloseSelf(focus.DismissOutside)
				}
			},
		}).
		Access(ui.Access{
			Role:   input.RoleMenu,
			Label:  cfg.label,
			States: input.AccessVertical,
		}).
		OnKeyDown(handleKeyDown).
		Input(ui.Input{OnTextInput: handleTextInput})

	if cfg.onMountedKey != nil {
		cfg.onMountedKey(portal.Key())
	}
	if cfg.renderContainer != nil {
		cfg.renderContainer(c, portal, st)
	}

	portal.Body(func() {
		hi := slot.hilite.Get(c)
		openSub := slot.openSub.Get(c)
		posInSet := 0

		for i := range items {
			idx := i
			it := items[i]
			itemKey := slot.itemKeys[idx]
			nav := isMenuNavigable(it)
			subOpen := it.Kind == MenuSubmenu && openSub == idx && !it.Disabled

			if it.Kind == MenuSeparator {
				h := ui.Row(c.KeyInt(idx)).
					Access(ui.Access{
						Role: input.RoleSeparator,
					})
				if cfg.renderItem != nil {
					cfg.renderItem(c, h, it, MenuRenderItemState{
						Disabled: true,
						Index:    idx,
						Count:    len(items),
					})
				}
				continue
			}

			if it.Kind == MenuGroup {
				lbl := it.GroupLabel
				if lbl == "" {
					lbl = it.Label
				}
				h := ui.Row(c.KeyInt(idx)).
					Access(ui.Access{
						Role:  input.RoleHeading,
						Label: lbl,
					})
				if cfg.renderItem != nil {
					cfg.renderItem(c, h, it, MenuRenderItemState{
						Disabled: true,
						Index:    idx,
						Count:    len(items),
					})
				}
				continue
			}

			posInSet++
			var role input.AccessRole
			var states input.AccessStates
			var actions input.AccessActions
			var hasPopup input.AccessPopup

			if !it.Disabled {
				states |= input.AccessFocusable
				actions |= input.ActionPress
			} else {
				states |= input.AccessDisabled
			}

			switch it.Kind {
			case MenuCheckbox:
				role = input.RoleMenuItemCheckBox
				if it.Checked {
					states |= input.AccessChecked
				}
			case MenuRadio:
				role = input.RoleMenuItemRadio
				if it.Checked {
					states |= input.AccessChecked
				}
			case MenuSubmenu:
				role = input.RoleMenuItem
				hasPopup = input.PopupMenu
				states |= input.AccessExpandable
				if subOpen {
					states |= input.AccessExpanded
				}
				actions |= input.ActionExpand | input.ActionCollapse
			default:
				role = input.RoleMenuItem
			}

			itemH := ui.Row(c.KeyInt(idx)).
				Focusable().
				Disabled(it.Disabled).
				TabIndex(slot.roving.TabIndex(c, idx)).
				Access(ui.Access{
					Role:         role,
					Label:        it.Label,
					KeyShortcuts: it.Shortcut,
					States:       states,
					HasPopup:     hasPopup,
					PosInSet:     posInSet,
					SetSize:      setSize,
					Actions:      actions,
					OnAction: func(kind input.AccessActionKind, _ input.SurfaceEvent) bool {
						if it.Disabled {
							return false
						}
						switch kind {
						case input.AccessPress:
							activateIdx(idx)
							return true
						case input.AccessExpand:
							if it.Kind == MenuSubmenu {
								slot.subInitialFocus = 1
								slot.openSub.Set(idx)
								return true
							}
						case input.AccessCollapse:
							if it.Kind == MenuSubmenu && slot.openSub.Peek() == idx {
								slot.openSub.Set(-1)
								return true
							}
						}
						return false
					},
				})

			if nav {
				itemH = itemH.
					Cursor(input.CursorPointer).
					Input(ui.Input{
						OnPointerHover: func(entered bool, _ *ui.InputEvent) {
							if entered {
								slot.hilite.Set(idx)
								slot.roving.SetActive(idx)
								c.Focus(itemKey, ui.FocusOpts{Quiet: true, PreventScroll: true})
								if it.Kind == MenuSubmenu {
									slot.openSub.Set(idx)
								} else if slot.openSub.Peek() != -1 {
									slot.openSub.Set(-1)
								}
							}
						},
					}).
					OnClick(func(*ui.InputEvent) {
						activateIdx(idx)
					})
			}

			if cfg.renderItem != nil {
				cfg.renderItem(c, itemH, it, MenuRenderItemState{
					Highlighted: idx == hi,
					Focused:     c.IsFocused(itemKey),
					Disabled:    it.Disabled,
					Checked:     it.Checked,
					SubmenuOpen: subOpen,
					Index:       idx,
					Count:       len(items),
				})
			}

			if it.Kind == MenuSubmenu {
				subZ := cfg.zOrder
				if subZ != 0 {
					subZ++
				}
				ui.PresenceWhen(c.KeyU64(uint64(idx)), subOpen, true, cfg.transition, func(c *ui.Ctx, subSt ui.PresenceState) {
					renderMenuPanel(c, subSt, menuPanelCfg{
						items:  it.Children,
						zOrder: subZ,
						anchorKey: itemKey,
						anchor: ui.AnchorOpts{
							Side:   cfg.submenuSide,
							Align:  ui.AnchorStart,
							Offset: 2,
							Margin: 8,
						},
						transition:      cfg.transition,
						closeOnSelect:   cfg.closeOnSelect,
						loop:            cfg.loop,
						submenuSide:     cfg.submenuSide,
						typeaheadReset:  cfg.typeaheadReset,
						label:           it.Label,
						isSubmenu:       true,
						parentItemKey:   itemKey,
						initialFocusDir: &slot.subInitialFocus,
						onSelect:        cfg.onSelect,
						onCloseSelf: func(focus.DismissReason) {
							slot.openSub.Set(-1)
						},
						onCloseAll: func(reason focus.DismissReason) {
							slot.openSub.Set(-1)
							if cfg.onCloseAll != nil {
								cfg.onCloseAll(reason)
							}
						},
						renderItem:      cfg.renderItem,
						renderContainer: cfg.renderContainer,
					})
				})
			}
		}
	})
}
