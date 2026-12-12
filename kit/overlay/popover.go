package overlay

import (
	"github.com/ekesti/etch/kit/focus"
	"github.com/ekesti/etch/sys/input"
	"github.com/ekesti/etch/ui"
)

// PopoverOpts configures a headless Popover anchored to its trigger.
type PopoverOpts struct {
	Anchor             ui.AnchorOpts
	ZOrder             int32
	Modal              bool
	NoDismissOnOutside bool
	NoDismissOnEscape  bool
	FocusTrap          bool
	HasPopup           input.AccessPopup
	Label              string
	Description        string
	TestID             string
	Transition         ui.TransitionSpec
	OnDismiss          func(focus.DismissReason)
}

// PopoverContent exposes the live overlay portal handle, transition lifecycle,
// trigger key, and programmatic Close callback to renderContent.
type PopoverContent struct {
	Handle     ui.Handle
	State      OverlayState
	TriggerKey ui.NodeKey
	Close      func()
}

type popoverSlot struct {
	justDismissedOutside bool
	suppressNextClick    bool
}

func popoverContentRole(popup input.AccessPopup) input.AccessRole {
	switch popup {
	case input.PopupMenu:
		return input.RoleMenu
	case input.PopupListBox:
		return input.RoleList
	case input.PopupTree:
		return input.RoleTree
	case input.PopupGrid:
		return input.RoleGrid
	case input.PopupDialog:
		return input.RoleDialog
	default:
		return input.RolePopup
	}
}

// Popover renders an accessible trigger and an anchored portal overlay whose
func Popover(
	c *ui.Ctx,
	open *ui.State[bool],
	renderTrigger func(c *ui.Ctx, h ui.Handle, open bool),
	renderContent func(c *ui.Ctx, p PopoverContent),
	opts ...PopoverOpts,
) {
	var o PopoverOpts
	if len(opts) > 0 {
		o = opts[0]
	}
	dismissOutside := !o.NoDismissOnOutside
	dismissEscape := !o.NoDismissOnEscape
	hasPopup := o.HasPopup
	if hasPopup == 0 {
		hasPopup = input.PopupDialog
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

	ui.Boundary(c, func(c *ui.Ctx) {
		slot := ui.Use(c, func() *popoverSlot {
			return &popoverSlot{}
		})
		trigRef := ui.UseRef(c)
		portalRef := ui.UseRef(c)

		isOpen := false
		if open != nil {
			isOpen = open.Get(c)
		}
		if !isOpen {
			slot.justDismissedOutside = false
		}

		dismissWith := func(reason focus.DismissReason) {
			if open != nil {
				if !open.Peek() {
					return
				}
				open.Set(false)
			}
			if reason == focus.DismissEscape {
				trigRef.Focus()
			}
			if o.OnDismiss != nil {
				o.OnDismiss(reason)
			}
		}

		toggle := func() {
			if open == nil {
				return
			}
			if open.Peek() {
				dismissWith(focus.DismissProgrammatic)
			} else {
				open.Set(true)
			}
		}
		trigStates := input.AccessFocusable
		if isOpen {
			trigStates |= input.AccessExpanded
		}

		trigH := ui.Box(c).
			Ref(trigRef).
			Focusable().
			Cursor(input.CursorPointer).
			Access(ui.Access{
				Role:        input.RoleButton,
				Label:       o.Label,
				Description: o.Description,
				TestID:      o.TestID,
				States:      trigStates,
				HasPopup:    hasPopup,
				Actions:     input.ActionPress,
				OnAction: func(kind input.AccessActionKind, _ input.AccessActionEvent) bool {
					if kind == input.AccessPress {
						slot.suppressNextClick = false
						toggle()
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
				toggle()
			}).
			OnKeyDown(func(ev *ui.InputEvent) {
				switch ev.Key {
				case input.KeyEnter, input.KeySpace:
					slot.suppressNextClick = false
					toggle()
					ev.StopPropagation()
				case input.KeyEscape:
					if isOpen && dismissEscape {
						slot.suppressNextClick = false
						dismissWith(focus.DismissEscape)
						ev.StopPropagation()
					}
				}
			})

		if renderTrigger != nil {
			renderTrigger(c, trigH, isOpen)
		}
		trigKey := trigH.Key()

		contentRole := popoverContentRole(hasPopup)
		if isOpen {
			trigH.AddControls(portalRef)
		}

		runOverlayTransition(c, isOpen, o.Transition, func(c *ui.Ctx, st OverlayState) {
			portal := ui.Portal(c, ui.PortalOpts{
				ZOrder:           o.ZOrder,
				Modal:            o.Modal && isOpen,
				DismissOnOutside: dismissOutside,
				DismissOnEscape:  dismissEscape,
				FocusTrap:        o.FocusTrap && isOpen,
				AnchorRef:        trigRef,
				Anchor:           anchor,
				OnDismiss: func(r ui.DismissReason) {
					switch r {
					case ui.DismissEscape:
						dismissWith(focus.DismissEscape)
					case ui.DismissOutside:
						slot.justDismissedOutside = true
						dismissWith(focus.DismissOutside)
					default:
						dismissWith(focus.DismissProgrammatic)
					}
				},
			}).
				Ref(portalRef).
				Access(ui.Access{
					Role:        contentRole,
					Label:       o.Label,
					Description: o.Description,
				}).
				OnKeyDown(func(ev *ui.InputEvent) {
					if ev.Key == input.KeyEscape && dismissEscape && isOpen {
						slot.suppressNextClick = false
						dismissWith(focus.DismissEscape)
						ev.StopPropagation()
					}
				})

			if renderContent != nil {
				renderContent(c, PopoverContent{
					Handle:     portal,
					State:      st,
					TriggerKey: trigKey,
					Close:      func() { dismissWith(focus.DismissProgrammatic) },
				})
			}
		})
	})
}
