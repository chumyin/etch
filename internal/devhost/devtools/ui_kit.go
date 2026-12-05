package devtools

import (
	"github.com/ekesti/etch/kit/control"
	"github.com/ekesti/etch/kit/icon"
	"github.com/ekesti/etch/kit/nav"
	"github.com/ekesti/etch/sys/input"
	"github.com/ekesti/etch/ui"
)

// Incipit-inspired geometric & spacing tokens for the DevTools workbench.
const (
	HeaderH     float32 = 36
	SubbarH     float32 = 30
	BtnH        float32 = 26
	BtnCompactH float32 = 22
	CardRadius  float32 = 8
	CtrlRadius  float32 = 6
)

// ButtonVariant defines the semantic visual hierarchy of DevButton controls.
type ButtonVariant uint8

const (
	BtnSecondary ButtonVariant = iota // Raised structural control with hairline border
	BtnPrimary                        // Chosen action: high-contrast warm parchment fill + dark ink
	BtnQuiet                          // Low-emphasis ghost action (transparent until hover)
	BtnDanger                         // Destructive or warning action
	BtnToggle                         // Stateful pill: quiet/secondary when off, tinted accent when on
)

// DevButtonOpts configures a DevButton or DevIconButton.
type DevButtonOpts struct {
	Icon          icon.Def
	HasIcon       bool
	IconSize      float32
	Compact       bool
	Active        bool
	Accent        ui.Color
	Fill          ui.Color
	TestID        string
	AriaLabel     string
	Disabled      bool
	PreserveFocus bool
	StopProp      bool
}

// DevButton renders an Incipit-styled interactive button with explicit visual hierarchy,
// optional vector SVG icon, and clean hover/focus/disabled states.
func DevButton(c *ui.Ctx, label string, variant ButtonVariant, opts DevButtonOpts, onClick func()) ui.Handle {
	hPx := BtnH
	padX := float32(10)
	if opts.Compact {
		hPx = BtnCompactH
		padX = 7
	}
	if opts.AriaLabel == "" {
		opts.AriaLabel = label
	}

	fg, bg, borderCol, hoverBg := resolveButtonColors(variant, opts)
	iconSz := opts.IconSize
	if iconSz <= 0 {
		if opts.Compact {
			iconSz = 12
		} else {
			iconSz = 13.5
		}
	}

	var clickHandler func()
	if onClick != nil && !opts.Disabled {
		clickHandler = onClick
	}

	btnOnClick := clickHandler
	var a11yAction func(input.AccessActionKind)
	if opts.StopProp {
		btnOnClick = nil
		if clickHandler != nil {
			a11yAction = func(kind input.AccessActionKind) {
				if kind == input.AccessPress {
					clickHandler()
				}
			}
		}
	}

	b := control.Button(c, btnOnClick, control.ButtonOpts{
		Label:         opts.AriaLabel,
		TestID:        opts.TestID,
		Disabled:      opts.Disabled,
		PreserveFocus: opts.PreserveFocus,
		OnAction:      a11yAction,
	}).
		H(ui.Px(hPx)).
		Radius(CtrlRadius).
		Gap(5).
		Align(ui.AlignCenter, ui.AlignCenter)

	if label == "" && opts.HasIcon {
		b = b.W(ui.Px(hPx))
	} else {
		b = b.Pad(ui.PadTRBL(0, padX, 0, padX))
	}

	if bg.A > 0 {
		b = b.Bg(bg)
	}
	if borderCol.A > 0 {
		b = b.Border(ui.Border{Width: 1, Color: borderCol})
	}
	if hoverBg.A > 0 && !opts.Disabled {
		b = b.HoverBg(hoverBg)
	}

	if opts.StopProp {
		b = b.Input(ui.Input{
			Opaque: true,
			OnPointerDown: func(ev *ui.InputEvent) {
				ev.StopPropagation()
			},
		})
		if clickHandler != nil {
			b = b.OnClick(func(ev *ui.InputEvent) {
				if ev != nil {
					ev.StopPropagation()
				}
				clickHandler()
			}).OnKeyDown(func(ev *ui.InputEvent) {
				if ev != nil && (ev.Key == input.KeyEnter || ev.Key == input.KeySpace) {
					ev.StopPropagation()
					clickHandler()
				}
			})
		}
	}

	lblStyle := StyleLabel()
	if opts.Compact {
		lblStyle = StyleMonoSmall()
	}

	return b.Body(func() {
		if opts.HasIcon {
			icon.Icon(c.KeyStr("ico"), opts.Icon, icon.IconOpts{
				Size:  iconSz,
				Color: fg,
			}).Shrink(0)
		}
		if label != "" {
			ui.Text(c.KeyStr("lbl"), label, lblStyle).Fg(fg).NoWrap(true)
		}
	})
}

// DevIconButton renders a square icon-only DevButton.
func DevIconButton(c *ui.Ctx, def icon.Def, variant ButtonVariant, opts DevButtonOpts, onClick func()) ui.Handle {
	opts.Icon = def
	opts.HasIcon = true
	return DevButton(c, "", variant, opts, onClick)
}

func resolveButtonColors(variant ButtonVariant, opts DevButtonOpts) (fg, bg, borderCol, hoverBg ui.Color) {
	if opts.Disabled {
		return ColTextDim, ColWell, ColHairline, ui.Color{}
	}
	switch variant {
	case BtnPrimary:
		return ColWell, ColTextStrong, ColTextStrong, ColText
	case BtnDanger:
		return ColCoral, ColCoralFill, ColCoral.WithAlpha(0.55), ColCoralFill.WithAlpha(0.95)
	case BtnQuiet:
		if opts.Active {
			accent := opts.Accent
			if accent.A <= 0 {
				accent = ColIce
			}
			fill := opts.Fill
			if fill.A <= 0 {
				fill = ColIceFill
			}
			return accent, fill, accent.WithAlpha(0.45), ui.Color{}
		}
		return ColTextMuted, ui.Color{}, ui.Color{}, ColHover
	case BtnToggle:
		if opts.Active {
			accent := opts.Accent
			if accent.A <= 0 {
				accent = ColIce
			}
			fill := opts.Fill
			if fill.A <= 0 {
				fill = ColIceFill
			}
			return accent, fill, accent.WithAlpha(0.60), ui.Color{}
		}
		return ColTextMuted, ColWell, ColHairline, ColHover
	default: // BtnSecondary
		return ColTextStrong, ColTrackBg, ColHairline, ColHover
	}
}

// DevSegmented renders a Cosmofi-styled segmented control backed by kit/nav.Segmented
// with a recessed track, spring-animated thumb indicator, optional item icons,
// per-item TestIDs, and strict hover background isolation on inactive segments.
func DevSegmented[T comparable](
	c *ui.Ctx,
	active *ui.State[T],
	items []T,
	labelFn func(T) string,
	iconFn func(T) (icon.Def, bool),
	testIDFn func(T) string,
	groupTestID, ariaLabel string,
	compact bool,
	onChange func(T),
) ui.Handle {
	rootH := float32(28)
	itemH := float32(22)
	padX := float32(9)
	icoSz := float32(12)
	if compact {
		rootH = 22
		itemH = 16
		padX = 7
		icoSz = 11
	}

	return nav.Segmented(c, active, items, func(c *ui.Ctx, parts nav.SegmentedParts[T]) {
		parts.Root.
			H(ui.Px(rootH)).
			PadAll(2).
			Gap(2).
			Radius(CtrlRadius + 1).
			Bg(ColWell).
			Border(ui.Border{Width: 1, Color: ColHairline}).
			Align(ui.AlignStart, ui.AlignCenter)

		parts.Indicator.
			Bg(ColActive).
			Radius(CtrlRadius - 1).
			Border(ui.Border{Width: 1, Color: ColBorder})

		parts.RenderItems(func(c *ui.Ctx, h ui.Handle, item T, st nav.SegmentedItemState) {
			fg := ColTextMuted
			if st.Disabled {
				fg = ColTextDim
			} else if st.Selected {
				fg = ColTextStrong
			}
			lbl := labelFn(item)
			itemTID := ""
			if testIDFn != nil {
				itemTID = testIDFn(item)
			}
			var states input.AccessStates
			if st.Disabled {
				states |= input.AccessDisabled
			} else {
				states |= input.AccessFocusable | input.AccessSelectable
			}
			if st.Selected {
				states |= input.AccessSelected | input.AccessChecked
			}

			ih := h.
				H(ui.Px(itemH)).
				Pad(ui.PadTRBL(0, padX, 0, padX)).
				Gap(4).
				Radius(CtrlRadius - 1).
				Align(ui.AlignCenter, ui.AlignCenter).
				Access(ui.Access{
					Role:        input.RoleRadio,
					Label:       lbl,
					TestID:      itemTID,
					States:      states,
					Actions:     input.ActionPress,
					PosInSet:    st.Index + 1,
					SetSize:     st.Count,
					OnAction: func(kind input.AccessActionKind, _ input.SurfaceEvent) bool {
						if st.Disabled || kind != input.AccessPress {
							return false
						}
						if active != nil {
							active.Set(item)
						}
						if onChange != nil {
							onChange(item)
						}
						return true
					},
				})
			if !st.Selected && !st.Disabled {
				ih = ih.HoverBg(ColHover)
			}
			ih.Body(func() {
				if iconFn != nil {
					if ico, ok := iconFn(item); ok {
						icon.Icon(c.KeyStr("ico"), ico, icon.IconOpts{
							Size:  icoSz,
							Color: fg,
						}).Shrink(0)
					}
				}
				if lbl != "" {
					ui.Text(c.KeyStr("lbl"), lbl, StyleMonoSmall()).Fg(fg).NoWrap(true)
				}
			})
		})
	}, nav.SegmentedOpts[T]{
		ItemLabel: labelFn,
		Spring:    ui.SpringSnappy,
		Label:     ariaLabel,
		TestID:    groupTestID,
		OnChange:  onChange,
	})
}

// DevCard renders a ruled Incipit panel card with an uppercase tracked header band
// and a generously padded body.
func DevCard(c *ui.Ctx, title string, titleIcon icon.Def, hasIcon bool, rightSlot func(), body func()) ui.Handle {
	return DevSpotlightCard(c, title, titleIcon, hasIcon, false, rightSlot, body)
}

// DevSpotlightCard renders a DevCard with an accented border, header tint, and
// "LINKED" pill when spotlight is true (used after cross-pane jumps).
func DevSpotlightCard(c *ui.Ctx, title string, titleIcon icon.Def, hasIcon, spotlight bool, rightSlot func(), body func()) ui.Handle {
	borderCol := ColHairline
	hdrBg := ColChrome
	titleCol := ColTextMuted
	var borderW float32 = 1
	if spotlight {
		borderCol = ColIce.WithAlpha(0.85)
		hdrBg = ColIceFill.WithAlpha(0.55)
		titleCol = ColTextStrong
		borderW = 1.5
	}
	return ui.Col(c).
		W(ui.Fill).
		H(ui.Hug).
		Radius(CardRadius).
		Bg(ColPlate).
		Border(ui.Border{Width: borderW, Color: borderCol}).
		Clip(ui.ClipRounded).
		Body(func() {
			ui.Row(c.KeyStr("hdr")).
				W(ui.Fill).
				H(ui.Px(30)).
				Pad(ui.PadTRBL(0, 10, 0, 10)).
				Gap(6).
				Bg(hdrBg).
				Align(ui.AlignSpaceBetween, ui.AlignCenter).
				Body(func() {
					ui.Row(c.KeyStr("title-grp")).
						Gap(6).
						Align(ui.AlignStart, ui.AlignCenter).
						Shrink(1).
						MinW(ui.Px(0)).
						Body(func() {
							if hasIcon {
								icon.Icon(c.KeyStr("ico"), titleIcon, icon.IconOpts{
									Size:  13,
									Color: ColIce,
								}).Shrink(0)
							}
							ui.Text(c.KeyStr("t"), title, StyleSection()).
								Fg(titleCol).
								NoWrap(true).
								Truncate(ui.TruncateEnd).
								Shrink(1).
								MinW(ui.Px(0))
							if spotlight {
								DevBadge(c.KeyStr("linked"), "LINKED", ColIce, ColIceFill, ColIce.WithAlpha(0.6)).Shrink(0)
							}
						})
					if rightSlot != nil {
						ui.Row(c.KeyStr("right")).Gap(5).Align(ui.AlignEnd, ui.AlignCenter).Shrink(0).Body(rightSlot)
					}
				})
			HairlineH(c.KeyStr("sep"))
			ui.Col(c.KeyStr("body")).
				W(ui.Fill).
				H(ui.Hug).
				Pad(ui.PadXY(10, 9)).
				Gap(7).
				Body(body)
		})
}

// DevStatusBanner renders a compact global strip beneath the workbench header with
// an icon, truncating message, optional primary CTA, and dismiss control.
func DevStatusBanner(
	c *ui.Ctx,
	ico icon.Def,
	msg string,
	accent, bg ui.Color,
	bannerTestID string,
	primaryLabel, primaryTestID string,
	onPrimary func(),
	dismissLabel, dismissTestID string,
	onDismiss func(),
) ui.Handle {
	h := ui.Row(c).
		W(ui.Fill).
		H(ui.Hug).
		Bg(bg).
		Pad(ui.PadXY(8, 4)).
		Gap(6).
		Align(ui.AlignSpaceBetween, ui.AlignCenter)
	if bannerTestID != "" {
		h = h.Access(ui.Access{
			Role:   input.RoleGroup,
			Label:  msg,
			TestID: bannerTestID,
		})
	}
	return h.Body(func() {
		ui.Row(c.KeyStr("msg-grp")).Gap(6).Align(ui.AlignStart, ui.AlignCenter).Shrink(1).MinW(ui.Px(0)).Body(func() {
			icon.Icon(c.KeyStr("ico"), ico, icon.IconOpts{Size: 12, Color: accent}).Shrink(0)
			ui.Text(c.KeyStr("msg"), msg, StyleMonoSmall()).
				Fg(accent).
				NoWrap(true).
				Truncate(ui.TruncateEnd).
				Shrink(1).
				MinW(ui.Px(0))
		})
		ui.Row(c.KeyStr("acts")).Gap(4).Align(ui.AlignEnd, ui.AlignCenter).Shrink(0).Body(func() {
			if primaryLabel != "" && onPrimary != nil {
				DevButton(c.KeyStr("act"), primaryLabel, BtnToggle, DevButtonOpts{
					Compact:   true,
					Active:    true,
					Accent:    accent,
					Fill:      ColPlate,
					TestID:    primaryTestID,
					AriaLabel: primaryLabel,
				}, onPrimary)
			}
			if onDismiss != nil {
				lbl := dismissLabel
				if lbl == "" {
					lbl = "Dismiss"
				}
				DevIconButton(c.KeyStr("close"), icon.Close, BtnQuiet, DevButtonOpts{
					Compact:   true,
					TestID:    dismissTestID,
					AriaLabel: lbl,
				}, onDismiss)
			}
		})
	})
}

// DevMetricTile renders an Incipit KPI card with uppercase micro-label and crisp tabular figure.
func DevMetricTile(c *ui.Ctx, label, value string, accent ui.Color) ui.Handle {
	if accent.A <= 0 {
		accent = ColTextStrong
	}
	return ui.Col(c).
		H(ui.Hug).
		Pad(ui.PadXY(9, 6)).
		Gap(2).
		Radius(CtrlRadius).
		Bg(ColTrackBg).
		Border(ui.Border{Width: 1, Color: ColHairline}).
		Body(func() {
			ui.Text(c.KeyStr("lbl"), label, StyleSection()).Fg(ColTextDim).NoWrap(true)
			ui.Text(c.KeyStr("val"), value, StyleMetricValue()).Fg(accent).NoWrap(true)
		})
}

// DevBadge renders a compact status pill with optional hollow outline styling.
func DevBadge(c *ui.Ctx, label string, fg, bg, borderCol ui.Color) ui.Handle {
	if borderCol.A <= 0 {
		borderCol = ColHairline
	}
	h := ui.Box(c).
		H(ui.Px(18)).
		Pad(ui.PadTRBL(0, 6, 0, 6)).
		Radius(4).
		Border(ui.Border{Width: 1, Color: borderCol}).
		Align(ui.AlignCenter, ui.AlignCenter)
	if bg.A > 0 {
		h = h.Bg(bg)
	}
	return h.Body(func() {
		ui.Text(c.KeyStr("t"), label, StyleMonoSmall()).Fg(fg).NoWrap(true)
	})
}

// ToolbarGroup arranges cohesive actions tightly while allowing toolbars to breathe between groups.
func ToolbarGroup(c *ui.Ctx, body func()) ui.Handle {
	return ui.Row(c).H(ui.Hug).Gap(4).Align(ui.AlignStart, ui.AlignCenter).Body(body)
}

// ToolbarDivider draws a crisp 1px vertical hairline separator between toolbar groups.
func ToolbarDivider(c *ui.Ctx) ui.Handle {
	return ui.Box(c).W(ui.Px(1)).H(ui.Px(16)).Bg(ColHairline).Shrink(0)
}
