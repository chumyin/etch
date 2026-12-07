package control

import (
	"github.com/ekesti/etch/sys/input"
	"github.com/ekesti/etch/ui"
)

// FormFieldOpts configures a headless FormField coordinator linking Label,
// Control, Description, and Error nodes with A11y relationships and focus forwarding.
type FormFieldOpts struct {
	Label       string
	Description string
	Error       string
	Required    bool
	Disabled    bool
	ReadOnly    bool
	Invalid     bool
	TestID      string
	LiveError   *bool // nil defaults to true (announces non-empty Error transitions via c.Alert)
}

// FormFieldParts exposes pre-wired handles and BindControl for composing any L3
// control inside a FormField without duplicating A11y wiring.
type FormFieldParts struct {
	Root        ui.Handle
	Label       ui.Handle
	Description ui.Handle
	Error       ui.Handle
	DescRef     *ui.Ref
	ErrorRef    *ui.Ref
	ControlRef  *ui.Ref
	HasError    bool
	Invalid     bool
	Required    bool
	Disabled    bool
	BindControl func(ui.Handle) ui.Handle
}

type formFieldCtrl struct {
	controlRef *ui.Ref
	descRef    *ui.Ref
	errorRef   *ui.Ref
	lastAnnErr string
	hasAnnErr  bool
}

// FormField links Label, Control, Description, and Error into an accessible field
// container: clicking Label focuses the bound control, Description links via
// DescribedBy, Error links via ErrorMessage + AccessInvalid, and error transitions
// emit polite/assertive alerts when LiveError is enabled.
func FormField(
	c *ui.Ctx,
	render func(c *ui.Ctx, p FormFieldParts),
	opts ...FormFieldOpts,
) ui.Handle {
	var o FormFieldOpts
	if len(opts) > 0 {
		o = opts[0]
	}
	liveErr := o.LiveError == nil || *o.LiveError
	invalid := o.Invalid || o.Error != ""
	hasErr := o.Error != ""

	var root ui.Handle
	ui.ScopeWhen(c, true, func(c *ui.Ctx) {
		ctrl := ui.Use(c, func() *formFieldCtrl {
			return &formFieldCtrl{
				controlRef: ui.NewRef(),
				descRef:    ui.NewRef(),
				errorRef:   ui.NewRef(),
			}
		})

		if liveErr {
			if o.Error != "" && (!ctrl.hasAnnErr || ctrl.lastAnnErr != o.Error) {
				ctrl.lastAnnErr = o.Error
				ctrl.hasAnnErr = true
				c.Alert(o.Error)
			} else if o.Error == "" {
				ctrl.lastAnnErr = ""
				ctrl.hasAnnErr = false
			}
		}

		root = ui.Col(c).Disabled(o.Disabled)
		if o.TestID != "" {
			root = root.TestID(o.TestID)
		}

		root.Body(func() {
			lblH := ui.Row(c).
				OnClick(func(*ui.InputEvent) {
					if !o.Disabled {
						ctrl.controlRef.Focus()
					}
				})
			if !o.Disabled {
				lblH = lblH.Cursor(input.CursorPointer)
			}

			var descH ui.Handle
			var descRef *ui.Ref
			if o.Description != "" {
				ui.Key(c, "desc", func() {
					descRef = ctrl.descRef
					descH = ui.Row(c).Ref(descRef)
				})
			}

			var errH ui.Handle
			var errRef *ui.Ref
			if hasErr {
				ui.Key(c, "error", func() {
					errRef = ctrl.errorRef
					errH = ui.Row(c).
						Ref(errRef).
						Access(ui.Access{
							Role:  input.RoleAlert,
							Label: o.Error,
						})
				})
			}

			parts := FormFieldParts{
				Root:        root,
				Label:       lblH,
				Description: descH,
				Error:       errH,
				DescRef:     descRef,
				ErrorRef:    errRef,
				ControlRef:  ctrl.controlRef,
				HasError:    hasErr,
				Invalid:     invalid,
				Required:    o.Required,
				Disabled:    o.Disabled,
				BindControl: func(h ui.Handle) ui.Handle {
					h = h.Ref(ctrl.controlRef)
					if o.Description != "" && descRef != nil {
						h = h.AddDescribedBy(descRef)
					}
					if invalid {
						h = h.SetInvalid(true)
						if hasErr && errRef != nil {
							h = h.AddErrorMessage(errRef)
						}
					}
					return h
				},
			}
			if render != nil {
				render(c, parts)
			}
		})
	})
	return root
}
