package overlay

import (
	"github.com/ekesti/etch/kit/focus"
	"github.com/ekesti/etch/rt/motion"
	"github.com/ekesti/etch/sys/input"
	"github.com/ekesti/etch/ui"
)

// DialogParts exposes the backdrop, content panel, presence state, and Close /
// SetInitialFocus callbacks for Dialog, AlertDialog, and Sheet builders.
type DialogParts struct {
	Backdrop        ui.Handle
	Panel           ui.Handle
	Presence        ui.PresenceState
	Close           func()
	SetInitialFocus func(ui.NodeKey)
}

// DialogOpts configures a headless Dialog, AlertDialog, or Sheet overlay.
type DialogOpts struct {
	Label            string
	Description      string
	TestID           string
	Alert            bool
	Modal            *bool
	DismissOnOutside *bool
	DismissOnEscape  *bool
	FocusTrap        *bool
	InitialFocus     ui.NodeKey
	ZOrder           int32
	Transition       motion.TransitionSpec
	OnDismiss        func(focus.DismissReason)
}

// SheetSide selects which viewport edge a Sheet docks against.
type SheetSide uint8

const (
	SheetRight SheetSide = iota
	SheetLeft
	SheetTop
	SheetBottom
)

type dialogSlot struct {
	wasOpen bool
}

// Dialog renders a centered modal/non-modal dialog overlay with backdrop,
// focus trapping, Escape/outside dismissal, and ui.Presence transitions.
func Dialog(
	c *ui.Ctx,
	open *ui.State[bool],
	render func(c *ui.Ctx, d DialogParts),
	opts ...DialogOpts,
) {
	var o DialogOpts
	if len(opts) > 0 {
		o = opts[0]
	}
	renderDialog(c, open, false, 0, render, o)
}

// AlertDialog renders an assertive RoleAlertDialog overlay where outside clicks
// do not dismiss by default.
func AlertDialog(
	c *ui.Ctx,
	open *ui.State[bool],
	render func(c *ui.Ctx, d DialogParts),
	opts ...DialogOpts,
) {
	var o DialogOpts
	if len(opts) > 0 {
		o = opts[0]
	}
	o.Alert = true
	if o.DismissOnOutside == nil {
		f := false
		o.DismissOnOutside = &f
	}
	renderDialog(c, open, false, 0, render, o)
}

// Sheet renders an edge-docked dialog/drawer overlay on the chosen SheetSide.
func Sheet(
	c *ui.Ctx,
	open *ui.State[bool],
	side SheetSide,
	render func(c *ui.Ctx, d DialogParts),
	opts ...DialogOpts,
) {
	var o DialogOpts
	if len(opts) > 0 {
		o = opts[0]
	}
	renderDialog(c, open, true, side, render, o)
}

func renderDialog(
	c *ui.Ctx,
	open *ui.State[bool],
	docked bool,
	side SheetSide,
	render func(c *ui.Ctx, d DialogParts),
	o DialogOpts,
) {
	modal := boolDefault(o.Modal, true)
	defaultOutside := !o.Alert
	dismissOutside := boolDefault(o.DismissOnOutside, defaultOutside)
	dismissEscape := boolDefault(o.DismissOnEscape, true)
	focusTrap := boolDefault(o.FocusTrap, true)
	role := input.RoleDialog
	if o.Alert {
		role = input.RoleAlertDialog
	}

	ui.ScopeWhen(c, true, func(c *ui.Ctx) {
		slot := ui.Use(c, func() *dialogSlot { return &dialogSlot{} })
		isOpen := false
		if open != nil {
			isOpen = open.Get(c)
		}
		if !isOpen {
			slot.wasOpen = false
		}

		dismissWith := func(reason focus.DismissReason) {
			if open != nil {
				if !open.Peek() {
					return
				}
				open.Set(false)
			}
			if o.OnDismiss != nil {
				o.OnDismiss(reason)
			}
		}

		ui.Presence(c, isOpen, o.Transition, func(c *ui.Ctx, st ui.PresenceState) {
			portalDismissOutside := !modal && dismissOutside
			root := ui.Portal(c.KeyStr("portal"), ui.PortalOpts{
				ZOrder:           o.ZOrder,
				Modal:            modal,
				DismissOnOutside: portalDismissOutside,
				DismissOnEscape:  dismissEscape,
				FocusTrap:        focusTrap,
				OnDismiss: func() {
					dismissWith(focus.DismissOutside)
				},
			}).
				InsetAll(0).
				Align(ui.AlignCenter, ui.AlignCenter).
				OnKeyDown(func(ev *ui.InputEvent) {
					if dismissEscape && ev.Key == input.KeyEscape {
						dismissWith(focus.DismissEscape)
						ev.StopPropagation()
					}
				})
			if !modal {
				root = root.PassThrough()
			}

			root.Body(func() {
				backdrop := ui.Box(c.KeyStr("backdrop")).
					Float().
					InsetAll(0)
				if modal {
					if dismissOutside {
						backdrop = backdrop.Input(ui.Input{
							OnPointerDown: func(ev *ui.InputEvent) {
								if ev.Button == 0 {
									dismissWith(focus.DismissOutside)
									ev.StopPropagation()
								}
							},
						})
					}
				} else {
					backdrop = backdrop.PassThrough()
				}

				panelKey := c.KeyStrID("panel")
				panel := ui.Box(c.KeyStr("panel")).
					Opaque().
					Focusable().
					TabIndex(-1).
					Access(ui.Access{
						Role:        role,
						Label:       o.Label,
						Description: o.Description,
						TestID:      o.TestID,
					}).
					OnKeyDown(func(ev *ui.InputEvent) {
						if dismissEscape && ev.Key == input.KeyEscape {
							dismissWith(focus.DismissEscape)
							ev.StopPropagation()
						}
					})

				if docked {
					switch side {
					case SheetLeft:
						panel = panel.Float().InsetLeft(0).InsetTop(0).InsetBottom(0)
					case SheetRight:
						panel = panel.Float().InsetRight(0).InsetTop(0).InsetBottom(0)
					case SheetTop:
						panel = panel.Float().InsetTop(0).InsetLeft(0).InsetRight(0)
					case SheetBottom:
						panel = panel.Float().InsetBottom(0).InsetLeft(0).InsetRight(0)
					}
				}

				initialFocus := o.InitialFocus
				if render != nil {
					render(c, DialogParts{
						Backdrop: backdrop,
						Panel:    panel,
						Presence: st,
						Close:    func() { dismissWith(focus.DismissProgrammatic) },
						SetInitialFocus: func(k ui.NodeKey) {
							if k != 0 {
								initialFocus = k
							}
						},
					})
				}

				if (modal || focusTrap || initialFocus != 0) && isOpen && !st.Exiting && !slot.wasOpen {
					slot.wasOpen = true
					if initialFocus != 0 {
						c.Focus(initialFocus)
					} else {
						c.Focus(panelKey)
					}
				}
			})
		})
	})
}
