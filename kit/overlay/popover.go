package overlay

import (
	"github.com/ekesti/etch/kit/focus"
	"github.com/ekesti/etch/rt/motion"
	"github.com/ekesti/etch/sys/input"
	"github.com/ekesti/etch/ui"
)

// PopoverOpts configures a headless Popover anchored to its trigger.
type PopoverOpts struct {
	Anchor           ui.AnchorOpts
	ZOrder           int32
	Modal            bool
	DismissOnOutside *bool
	DismissOnEscape  *bool
	FocusTrap        bool
	HasPopup         input.AccessPopup
	Label            string
	Description      string
	TestID           string
	Transition       motion.TransitionSpec
	OnDismiss        func(focus.DismissReason)
}

// PopoverContent exposes the live overlay portal handle, presence lifecycle,
// trigger key, and programmatic Close callback to renderContent.
type PopoverContent struct {
	Handle     ui.Handle
	Presence   ui.PresenceState
	TriggerKey ui.NodeKey
	Close      func()
}

type popoverSlot struct {
	controlsBuf          []*ui.Ref
	justDismissedOutside bool
	suppressNextClick    bool
}

func boolDefault(p *bool, def bool) bool {
	if p == nil {
		return def
	}
	return *p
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
// open subscription is isolated inside ui.Scope with ui.Presence enter/exit.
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
	dismissOutside := boolDefault(o.DismissOnOutside, true)
	dismissEscape := boolDefault(o.DismissOnEscape, true)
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

	ui.ScopeWhen(c, true, func(c *ui.Ctx) {
		slot := ui.Use(c, func() *popoverSlot {
			return &popoverSlot{
				controlsBuf: make([]*ui.Ref, 1),
			}
		})
		trigRef := ui.UseRef(c)
		portalRef := ui.UseRef(c)

		isOpen := false
		if open != nil {
			isOpen = open.Get(c)
		}
		if !isOpen {
			slot.controlsBuf[0] = nil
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
				Controls:    slot.controlsBuf,
				Actions:     input.ActionPress,
				OnAction: func(kind input.AccessActionKind, _ input.SurfaceEvent) bool {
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
		ui.Presence(c, isOpen, o.Transition, func(c *ui.Ctx, st ui.PresenceState) {
			p := ui.Portal(c, ui.PortalOpts{
				ZOrder:           o.ZOrder,
				Modal:            o.Modal,
				DismissOnOutside: dismissOutside,
				DismissOnEscape:  dismissEscape,
				FocusTrap:        o.FocusTrap,
				AnchorRef:        trigRef,
				Anchor:           anchor,
				OnDismiss: func() {
					slot.justDismissedOutside = true
					dismissWith(focus.DismissOutside)
				},
			}).
				Ref(portalRef).
				Access(ui.Access{
					Role:        contentRole,
					Label:       o.Label,
					Description: o.Description,
				}).
				OnKeyDown(func(ev *ui.InputEvent) {
					if dismissEscape && ev.Key == input.KeyEscape {
						dismissWith(focus.DismissEscape)
						ev.StopPropagation()
					}
				})

			if !st.Exiting && isOpen {
				slot.controlsBuf[0] = portalRef
				trigH.AddControls(portalRef)
			} else {
				slot.controlsBuf[0] = nil
			}

			if renderContent != nil {
				renderContent(c, PopoverContent{
					Handle:     p,
					Presence:   st,
					TriggerKey: trigKey,
					Close:      func() { dismissWith(focus.DismissProgrammatic) },
				})
			}
		})
	})
}
