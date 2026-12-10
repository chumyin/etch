package overlay

import (
	"github.com/ekesti/etch/kit/focus"
	"github.com/ekesti/etch/sys/input"
	"github.com/ekesti/etch/ui"
)

// OverlayState reports the visibility and ChannelBank-driven transition progress
// of a portal overlay (Dialog, Popover, Toast, Tooltip, Menu).
type OverlayState struct {
	Open     bool
	Entering bool
	Exiting  bool
	Progress ui.Float
}

func runOverlayTransition(
	c *ui.Ctx,
	shown bool,
	spec ui.TransitionSpec,
	fn func(c *ui.Ctx, st OverlayState),
) (mounted bool) {
	if fn == nil {
		return false
	}
	instant := spec.Instant || (spec.Duration <= 0 && spec.Delay <= 0)
	ui.Boundary(c, func(c *ui.Ctx) {
		settledClosed := ui.Use(c, func() *ui.State[bool] { return ui.NewState(!shown) })
		prevShown := ui.Use(c, func() *bool { b := shown; return &b })
		curShownRef := ui.Use(c, func() *bool { return new(bool) })
		wasShown := *prevShown
		*prevShown = shown
		*curShownRef = shown

		if shown {
			if settledClosed.Peek() {
				settledClosed.Set(false)
			}
		} else if instant && !settledClosed.Peek() {
			settledClosed.Set(true)
		}

		closed := !shown && (instant || settledClosed.Get(c))
		if closed {
			return
		}
		mounted = true

		initProg := float32(0)
		target := float32(0)
		if shown {
			if !wasShown && !instant {
				initProg = 0
			} else {
				initProg = 1
			}
			target = 1
		} else if wasShown {
			initProg = 1
		}
		prog := ui.TransitionFrom(c, initProg, target, spec)

		if !shown && !instant {
			ui.Key(c, "overlay.settle", func() {
				ui.OnSettle(c, prog, func() {
					if !*curShownRef {
						settledClosed.Set(true)
					}
				})
			})
		}

		ui.Key(c, "overlay.body", func() {
			fn(c, OverlayState{
				Open:     shown,
				Entering: shown && !instant && prog.Value() < 1,
				Exiting:  !shown,
				Progress: prog,
			})
		})
	})
	return mounted
}

// DialogParts exposes the backdrop, content panel, transition state, and Close /
// SetInitialFocus callbacks for Dialog, AlertDialog, and Sheet builders.
type DialogParts struct {
	Backdrop        ui.Handle
	Panel           ui.Handle
	State           OverlayState
	Close           func()
	SetInitialFocus func(*ui.Ref)
}

// DialogOpts configures a headless Dialog, AlertDialog, or Sheet overlay.
type DialogOpts struct {
	Label              string
	Description        string
	TestID             string
	Alert              bool
	NonModal           bool
	NoDismissOnOutside bool
	NoDismissOnEscape  bool
	NoFocusTrap        bool
	InitialFocus       *ui.Ref
	ZOrder             int32
	Transition         ui.TransitionSpec
	OnDismiss          func(focus.DismissReason)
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
	o.NoDismissOnOutside = true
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
	modal := !o.NonModal
	dismissOutside := !o.NoDismissOnOutside && !o.Alert
	dismissEscape := !o.NoDismissOnEscape
	focusTrap := !o.NoFocusTrap
	role := input.RoleDialog
	if o.Alert {
		role = input.RoleAlertDialog
	}

	ui.Boundary(c, func(c *ui.Ctx) {
		slot := ui.Use(c, func() *dialogSlot { return &dialogSlot{} })
		panelRef := ui.UseRef(c)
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

		runOverlayTransition(c, isOpen, o.Transition, func(c *ui.Ctx, st OverlayState) {
			if !isOpen {
				// Disable modality/trapping while exiting.
			}
			portalModal := modal && isOpen
			portal := ui.Portal(c, ui.PortalOpts{
				ZOrder:           o.ZOrder,
				Modal:            portalModal,
				DismissOnOutside: !portalModal && dismissOutside,
				DismissOnEscape:  dismissEscape,
				FocusTrap:        focusTrap && isOpen,
				OnDismiss: func() {
					if dismissEscape && (!portalModal && dismissOutside) {
						dismissWith(focus.DismissOutside)
					} else {
						dismissWith(focus.DismissEscape)
					}
				},
			}).Inset(ui.Edge{})
			if !portalModal {
				portal = portal.PassThrough()
			} else {
				portal = portal.Opaque()
				if !docked {
					portal = portal.Align(ui.AlignCenter, ui.AlignCenter)
				}
			}
			if !modal && !docked {
				portal = portal.Align(ui.AlignCenter, ui.AlignCenter)
			}

			backdropKey := portal.Key()
			if portalModal {
				portal = portal.OnClick(func(ev *ui.InputEvent) {
					if dismissOutside && ev.Target == backdropKey {
						dismissWith(focus.DismissOutside)
					}
				})
			}

			portal.Body(func() {
				panel := ui.Col(c).
					Ref(panelRef).
					Float().
					Opaque().
					Focusable().
					TabIndex(-1).
					Access(ui.Access{
						Role:        role,
						Label:       o.Label,
						Description: o.Description,
						TestID:      o.TestID,
					})
				if docked {
					switch side {
					case SheetLeft:
						panel = panel.InsetTop(0).InsetBottom(0).InsetLeft(0)
					case SheetTop:
						panel = panel.InsetLeft(0).InsetRight(0).InsetTop(0)
					case SheetBottom:
						panel = panel.InsetLeft(0).InsetRight(0).InsetBottom(0)
					default: // SheetRight
						panel = panel.InsetTop(0).InsetBottom(0).InsetRight(0)
					}
				}

				initFocus := o.InitialFocus
				d := DialogParts{
					Backdrop: portal,
					Panel:    panel,
					State:    st,
					Close:    func() { dismissWith(focus.DismissProgrammatic) },
					SetInitialFocus: func(r *ui.Ref) {
						if r != nil {
							initFocus = r
						}
					},
				}
				if render != nil {
					render(c, d)
				}
				if isOpen && !slot.wasOpen {
					slot.wasOpen = true
					if initFocus != nil {
						initFocus.Focus()
					} else {
						panelRef.Focus()
					}
				}
			})
		})
	})
}
