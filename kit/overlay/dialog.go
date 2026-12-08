package overlay

import (
	"github.com/ekesti/etch/kit/focus"
	"github.com/ekesti/etch/sys/input"
	"github.com/ekesti/etch/ui"
)

// DialogParts exposes the backdrop, content panel, presence state, and Close /
// SetInitialFocus callbacks for Dialog, AlertDialog, and Sheet builders.
type DialogParts struct {
	Backdrop        ui.Handle
	Panel           ui.Handle
	Close           func()
	SetInitialFocus func(*ui.Ref)
}

// DialogOpts configures a headless Dialog, AlertDialog, or Sheet overlay.
type DialogOpts struct {
	Label            string
	Description      string
	TestID             string
	Alert              bool
	NonModal           bool
	NoDismissOnOutside bool
	NoDismissOnEscape  bool
	NoFocusTrap        bool
	InitialFocus       *ui.Ref
	ZOrder           int32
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

	})
}
