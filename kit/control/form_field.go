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
	NoLiveError bool // disables c.Alert announcements on non-empty Error transitions
}

// FormFieldParts exposes lazy slot builders and BindControl for composing any L3
// control inside a FormField in caller-defined visual order without duplicating A11y wiring.
type FormFieldParts struct {
	Root           ui.Handle
	Label          func() ui.Handle
	Description    func() ui.Handle
	Error          func() ui.Handle
	DescRef        *ui.Ref
	ErrorRef       *ui.Ref
	ControlRef     *ui.Ref
	HasDescription bool
	HasError       bool
	Invalid        bool
	Required       bool
	Disabled       bool
	BindControl    func(ui.Handle) ui.Handle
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
// emit alerts unless NoLiveError is set. Call p.Label(), p.BindControl(...),
// p.Description(), and p.Error() in the desired layout order.
func FormField(
	c *ui.Ctx,
	render func(c *ui.Ctx, p FormFieldParts),
	opts ...FormFieldOpts,
) ui.Handle {
	var o FormFieldOpts
	if len(opts) > 0 {
		o = opts[0]
	}
	liveErr := !o.NoLiveError
	invalid := o.Invalid || o.Error != ""
	hasDesc := o.Description != ""
	hasErr := o.Error != ""

	var root ui.Handle
	ui.Boundary(c, func(c *ui.Ctx) {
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

		var descRef *ui.Ref
		if hasDesc {
			descRef = ctrl.descRef
		}
		var errRef *ui.Ref
		if hasErr {
			errRef = ctrl.errorRef
		}

		root.Body(func() {
			parts := FormFieldParts{
				Root: root,
				Label: func() ui.Handle {
					lblH := ui.Row(c).
						OnClick(func(*ui.InputEvent) {
							if !o.Disabled {
								ctrl.controlRef.Focus()
							}
						})
					if !o.Disabled {
						lblH = lblH.Cursor(input.CursorPointer)
					}
					return lblH
				},
				Description: func() ui.Handle {
					if !hasDesc {
						return ui.Handle{}
					}
					var descH ui.Handle
					ui.Key(c, "desc", func() {
						descH = ui.Row(c).Ref(ctrl.descRef)
					})
					return descH
				},
				Error: func() ui.Handle {
					if !hasErr {
						return ui.Handle{}
					}
					var errH ui.Handle
					ui.Key(c, "error", func() {
						errH = ui.Row(c).
							Ref(ctrl.errorRef).
							Access(ui.Access{
								Role:  input.RoleAlert,
								Label: o.Error,
							})
					})
					return errH
				},
				DescRef:        descRef,
				ErrorRef:       errRef,
				ControlRef:     ctrl.controlRef,
				HasDescription: hasDesc,
				HasError:       hasErr,
				Invalid:        invalid,
				Required:       o.Required,
				Disabled:       o.Disabled,
				BindControl: func(h ui.Handle) ui.Handle {
					h = h.Ref(ctrl.controlRef)
					if hasDesc {
						h = h.AddDescribedBy(ctrl.descRef)
					}
					if invalid {
						h = h.SetInvalid(true)
						if hasErr {
							h = h.AddErrorMessage(ctrl.errorRef)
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
