package designsystem

import (
	"github.com/ekesti/etch/gfx/text"
	"github.com/ekesti/etch/kit/collection"
	"github.com/ekesti/etch/kit/control"
	"github.com/ekesti/etch/kit/edit"
	"github.com/ekesti/etch/kit/nav"
	"github.com/ekesti/etch/kit/overlay"
	"github.com/ekesti/etch/rt/motion"
	"github.com/ekesti/etch/ui"
)

// Button renders a styled primary/secondary action button built on control.Button.
func Button(c *ui.Ctx, label string, primary bool, onClick func(), opts ...control.ButtonOpts) ui.Handle {
	tok := TokensOf(c)
	var o control.ButtonOpts
	if len(opts) > 0 {
		o = opts[0]
	}
	if o.Label == "" {
		o.Label = label
	}
	bg := tok.Elevated
	fg := tok.Text
	if primary {
		bg = tok.Accent
		fg = ui.Hex(0xFFFFFF)
	}
	return control.Button(c, onClick, o).
		H(ui.Px(32)).
		Pad(ui.PadXY(12, 0)).
		Radius(tok.Radius).
		Bg(bg).
		HoverBg(tok.HoverBg).
		PressBg(tok.PressBg).
		FocusBorder(ui.Border{Width: 1.5, Color: tok.Accent}).
		LookTransition().
		Align(ui.AlignCenter, ui.AlignCenter).
		Body(func() {
			ui.Text(c, label, text.Style{Size: 13, Weight: 600}).Fg(fg).NoWrap(true)
		})
}

// Switch renders a compact themed toggle switch built directly on control.Switch's returned ui.Handle.
func Switch(c *ui.Ctx, label string, checked *ui.State[bool], testID string, onChange ...func(bool)) ui.Handle {
	tok := TokensOf(c)
	var cb func(bool)
	if len(onChange) > 0 {
		cb = onChange[0]
	}
	return control.Switch(c, checked, func(c *ui.Ctx, h ui.Handle, on bool) {
		trackBg := tok.Border
		if on {
			trackBg = tok.Accent
		}
		h.Gap(8).Align(ui.AlignStart, ui.AlignCenter).Body(func() {
			ui.Box(c.KeyStr("track")).Size(ui.Px(34), ui.Px(20)).Radius(10).Bg(trackBg).Pad(ui.PadAll(2)).Body(func() {
				thumbX := ui.Spring(c, func() float32 {
					if on {
						return 14
					}
					return 0
				}(), motion.SpringSnappy)
				ui.Box(c.KeyStr("thumb")).Size(ui.Px(16), ui.Px(16)).Radius(8).Bg(ui.Hex(0xFFFFFF)).TranslateX(thumbX)
			})
			ui.Text(c, label, text.Style{Size: 13}).Fg(tok.Text).NoWrap(true)
		})
	}, control.SwitchOpts{
		Label:    label,
		TestID:   testID,
		OnChange: cb,
	})
}

// TextField renders a complete labeled, described, validated input field via control.FormField.
func TextField(c *ui.Ctx, label, desc, errMsg string, val *ui.State[string], testID string) ui.Handle {
	tok := TokensOf(c)
	return control.FormField(c, func(c *ui.Ctx, p control.FormFieldParts) {
		p.Root.Gap(4)
		p.Label.Body(func() {
			ui.Text(c, label, text.Style{Size: 12, Weight: 600}).Fg(tok.Text)
		})
		borderCol := tok.Border
		if p.Invalid {
			borderCol = tok.Danger
		}
		p.BindControl(edit.TextInput(c.KeyStr("inp"), val, edit.TextInputOpts{
			Label:       label,
			Placeholder: label,
			TestID:      testID + "-input",
			Style:       text.Style{Size: 13},
		})).H(ui.Px(32)).Pad(ui.PadXY(10, 6)).Radius(tok.Radius).Bg(tok.Card).Border(ui.Border{Width: 1, Color: borderCol})
		if p.Description.Key() != 0 {
			p.Description.TestID(testID + "-desc").Body(func() {
				ui.Text(c, desc, text.Style{Size: 11}).Fg(tok.Muted)
			})
		}
		if p.Error.Key() != 0 {
			p.Error.TestID(testID + "-err").Body(func() {
				ui.Text(c, errMsg, text.Style{Size: 11}).Fg(tok.Danger)
			})
		}
	}, control.FormFieldOpts{
		Label:       label,
		Description: desc,
		Error:       errMsg,
		TestID:      testID,
	})
}

// SegmentedBar renders a spring-indicator segmented control built on nav.Segmented.
func SegmentedBar[T comparable](c *ui.Ctx, active *ui.State[T], items []T, labelFn func(T) string, testPrefix string) ui.Handle {
	tok := TokensOf(c)
	return nav.Segmented(c, active, items, func(c *ui.Ctx, parts nav.SegmentedParts[T]) {
		parts.Root.PadAll(3).Gap(2).Radius(tok.Radius).Bg(tok.Elevated)
		if parts.HasIndicator {
			parts.Indicator.Radius(tok.Radius - 2).Bg(tok.Card)
		}
		parts.RenderItems(func(c *ui.Ctx, h ui.Handle, item T, st nav.SegmentedItemState) {
			fg := tok.Muted
			if st.Selected {
				fg = tok.Text
			}
			h.Pad(ui.PadXY(10, 4)).Body(func() {
				ui.Text(c, labelFn(item), text.Style{Size: 12, Weight: 600}).Fg(fg).NoWrap(true)
			})
		})
	}, nav.SegmentedOpts[T]{
		ItemLabel: labelFn,
		ItemTestID: func(item T) string {
			if testPrefix == "" {
				return ""
			}
			return testPrefix + "-" + labelFn(item)
		},
		Spring: motion.SpringSnappy,
	})
}

// CommandPalette renders an inline filterable Command Palette built on collection.Combobox (Inline: true).
func CommandPalette(c *ui.Ctx, items []string, val, query *ui.State[string], onPick func(string), testID string) ui.Handle {
	tok := TokensOf(c)
	return collection.Combobox(c, val, query, items,
		func(c *ui.Ctx, h ui.Handle, item string, st collection.ComboboxItemState) {
			bg := tok.Card
			if st.Highlighted {
				bg = tok.AccentDim
			}
			h.TestID(testID+"-opt-"+item).H(ui.Px(28)).Pad(ui.PadXY(10, 4)).Radius(4).Bg(bg).Body(func() {
				ui.Text(c, item, text.Style{Size: 12}).Fg(tok.Text).NoWrap(true)
			})
		},
		collection.ComboboxOpts[string]{
			Inline:      true,
			Placeholder: "Type a command...",
			Label:       "Command Palette",
			TestID:      testID,
			Style:       text.Style{Size: 13},
			RenderContainer: func(c *ui.Ctx, h ui.Handle, _ ui.PresenceState) {
				h.Gap(2).Pad(ui.PadAll(6)).Bg(tok.Card).Border(ui.Border{Width: 1, Color: tok.Border}).Radius(tok.Radius)
			},
			OnChange: func(v string, ok bool) {
				if ok && onPick != nil {
					onPick(v)
				}
			},
		},
	).Bg(tok.Card).Border(ui.Border{Width: 1, Color: tok.Border}).Radius(tok.Radius).PadAll(6).Gap(6)
}

// ToastHost mounts a styled modal-exempt overlay.Toaster for app notifications.
func ToastHost(c *ui.Ctx, store *overlay.ToastStore) {
	tok := TokensOf(c)
	overlay.Toaster(c.KeyStr("toaster"), store,
		func(c *ui.Ctx, h ui.Handle, item overlay.ToastItem, st ui.PresenceState, dismiss func()) {
			accent := tok.Accent
			if item.Spec.Severity == overlay.ToastError {
				accent = tok.Danger
			}
			h.TestID("ds-toast").
				W(ui.Px(240)).
				PadAll(10).
				Gap(8).
				Radius(tok.Radius).
				Bg(tok.Card).
				Border(ui.Border{Width: 1, Color: accent}).
				Opacity(st.Progress).
				Body(func() {
					ui.Text(c, item.Spec.Title, text.Style{Size: 13, Weight: 600}).Fg(tok.Text)
					ui.Row(c.KeyStr("dismiss")).TestID("ds-toast-dismiss").Focusable().OnClick(func(*ui.InputEvent) {
						dismiss()
					}).Body(func() {
						ui.Text(c, "Dismiss", text.Style{Size: 11}).Fg(tok.Muted)
					})
				})
		},
	)
}
