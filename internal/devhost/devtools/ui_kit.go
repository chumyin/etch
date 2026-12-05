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

	fg, bg, borderCol, hoverBg, pressBg, hoverBorder, pressBorder := resolveButtonColors(variant, opts)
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
	if !opts.Disabled {
		var hoverSt, pressSt ui.Style
		hasHover, hasPress := false, false
		if hoverBg.A > 0 {
			hoverSt = hoverSt.Bg(hoverBg)
			hasHover = true
		}
		if hoverBorder.A > 0 {
			hoverSt = hoverSt.Border(ui.Border{Width: 1, Color: hoverBorder})
			hasHover = true
		}
		if pressBg.A > 0 {
			pressSt = pressSt.Bg(pressBg)
			hasPress = true
		}
		if pressBorder.A > 0 {
			pressSt = pressSt.Border(ui.Border{Width: 1, Color: pressBorder})
			hasPress = true
		}
		if hasHover {
			b = b.Hover(hoverSt)
		}
		if hasPress {
			b = b.Press(pressSt)
		}
		b = b.FocusBorder(ui.Border{Width: 1, Color: ColIce.WithAlpha(0.85)}).LookTransition()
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

func resolveButtonColors(variant ButtonVariant, opts DevButtonOpts) (fg, bg, borderCol, hoverBg, pressBg, hoverBorder, pressBorder ui.Color) {
	if opts.Disabled {
		return ColTextDim, ColWell, ColHairline, ui.Color{}, ui.Color{}, ui.Color{}, ui.Color{}
	}
	switch variant {
	case BtnPrimary:
		return ColWell, ColTextStrong, ColTextStrong, ColText, ColTextMuted, ColText, ColTextMuted
	case BtnDanger:
		return ColCoral, ColCoralFill, ColCoral.WithAlpha(0.55), ColCoralFill.WithAlpha(0.95), ColCoralFill, ColCoral.WithAlpha(0.85), ColCoral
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
			return accent, fill, accent.WithAlpha(0.45), fill.WithAlpha(0.95), fill, accent.WithAlpha(0.75), accent
		}
		return ColTextMuted, ui.Color{}, ui.Color{}, ColHover, ColActive, ui.Color{}, ColBorder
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
			return accent, fill, accent.WithAlpha(0.60), fill.WithAlpha(0.95), fill, accent.WithAlpha(0.88), accent
		}
		return ColTextMuted, ColWell, ColHairline, ColHover, ColActive, ColBorder, ColBorderHi
	default: // BtnSecondary
		return ColTextStrong, ColTrackBg, ColHairline, ColActive, ColChrome, ColBorder, ColBorderHi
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
				ih = ih.HoverBg(ColHover).PressBg(ColActive).FocusBorder(ui.Border{Width: 1, Color: ColIce.WithAlpha(0.75)}).LookTransition()
			} else if !st.Disabled {
				ih = ih.FocusBorder(ui.Border{Width: 1, Color: ColIce.WithAlpha(0.75)})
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

// DevSpotlightCard renders a DevCard with spring-interpolated border/header tint
// and a persistent spotlight indicator dot (never shifting title layout on toggle).
func DevSpotlightCard(c *ui.Ctx, title string, titleIcon icon.Def, hasIcon, spotlight bool, rightSlot func(), body func()) ui.Handle {
	target := float32(0)
	if spotlight {
		target = 1
	}
	var borderW float32 = 1
	if spotlight {
		borderW = 1.5
	}
	return ui.Box(c).
		W(ui.Fill).
		H(ui.Hug).
		Body(func() {
			spotT := ui.Spring(c, target, ui.SpringSnappy)
			borderCol := ui.Mix(c, ColHairline, ColIce.WithAlpha(0.85), spotT)
			hdrBg := ui.Mix(c, ColChrome, ColIceFill.WithAlpha(0.55), spotT)
			titleCol := ui.Mix(c, ColTextMuted, ColTextStrong, spotT)
			ui.Col(c.KeyStr("card")).
				W(ui.Fill).
				H(ui.Hug).
				Radius(CardRadius).
				Bg(ColPlate).
				Border(ui.Border{Width: borderW, Color: borderCol}).
				Clip(ui.ClipRounded).
				Body(func() {
					ui.Row(c.KeyStr("hdr")).
						W(ui.Fill).
						H(ui.Px(26)).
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
									// Permanent indicator slot: smoothly glows when spotlight is active without reflow.
									ui.Box(c.KeyStr("linked-dot")).
										Size(ui.Px(6), ui.Px(6)).
										Radius(3).
										Bg(ColIce).
										Opacity(spotT).
										Shrink(0)
								})
							if rightSlot != nil {
								ui.Row(c.KeyStr("right")).Gap(5).Align(ui.AlignEnd, ui.AlignCenter).Shrink(0).Body(rightSlot)
							}
						})
					HairlineH(c.KeyStr("sep"))
					ui.Col(c.KeyStr("body")).
						W(ui.Fill).
						H(ui.Hug).
						Pad(ui.PadXY(10, 5)).
						Gap(4).
						Body(body)
				})
		})
}

// DevStatusBanner renders a compact floating pill banner with an icon, truncating message,
// optional primary CTA, and dismiss control, without disturbing flow layout underneath.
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
	borderCol := accent.WithAlpha(0.65)
	if borderCol.A <= 0 {
		borderCol = ColBorderHi
	}
	h := ui.Row(c).
		W(ui.Fill).
		H(ui.Hug).
		Radius(10).
		Bg(bg).
		Border(ui.Border{Width: 1, Color: borderCol}).
		Shadow(ui.Shadow{Blur: 14, OffsetY: 4, Color: ui.RGBA(0, 0, 0, 0.45)}).
		Pad(ui.PadXY(10, 6)).
		Gap(6).
		Align(ui.AlignSpaceBetween, ui.AlignCenter).
		Input(ui.Input{Opaque: true})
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

// DevSwitch renders a spring-animated 30x16px hardware pill switch with RoleSwitch accessibility.
func DevSwitch(c *ui.Ctx, on bool, accent ui.Color, testID, ariaLabel string, onToggle func()) ui.Handle {
	if accent.A <= 0 {
		accent = ColIce
	}
	tVal := float32(0)
	thumbTarget := float32(2)
	if on {
		tVal = 1
		thumbTarget = 16
	}
	states := input.AccessFocusable
	if on {
		states |= input.AccessChecked
	}

	return ui.Box(c).
		W(ui.Px(30)).
		H(ui.Px(16)).
		Radius(8).
		Clip(ui.ClipRounded).
		Hover(ui.Style{}.Border(ui.Border{Width: 1, Color: accent.WithAlpha(0.9)})).
		Press(ui.Style{}.Bg(ColActive)).
		FocusBorder(ui.Border{Width: 1, Color: ColIce}).
		LookTransition().
		Focusable().
		Cursor(input.CursorPointer).
		OnClick(func(*ui.InputEvent) {
			if onToggle != nil {
				onToggle()
			}
		}).
		OnKeyDown(func(ev *ui.InputEvent) {
			if onToggle != nil && (ev.Key == input.KeySpace || ev.Key == input.KeyEnter) {
				onToggle()
				ev.StopPropagation()
			}
		}).
		Access(ui.Access{
			Role:    input.RoleSwitch,
			Label:   ariaLabel,
			TestID:  testID,
			States:  states,
			Actions: input.ActionPress,
			OnAction: func(kind input.AccessActionKind, _ input.SurfaceEvent) bool {
				if kind == input.AccessPress && onToggle != nil {
					onToggle()
					return true
				}
				return false
			},
		}).
		Body(func() {
			prog := ui.Spring(c, tVal, ui.SpringSnappy)
			thumbX := ui.Spring(c, thumbTarget, ui.SpringSnappy)
			trackBg := ui.Mix(c, ColTrackBg, accent.WithAlpha(0.55), prog)
			trackBorder := ui.Mix(c, ColBorder, accent.WithAlpha(0.85), prog)
			thumbCol := ui.Mix(c, ColTextMuted, ColTextStrong, prog)

			ui.Box(c.KeyStr("track")).
				Fill().
				Radius(8).
				Bg(trackBg).
				Border(ui.Border{Width: 1, Color: trackBorder})
			ui.Box(c.KeyStr("thumb")).
				Float().
				Pos(0, 2).
				TranslateX(thumbX).
				Size(ui.Px(12), ui.Px(12)).
				Radius(6).
				Bg(thumbCol)
		})
}

// DevSettingRow renders a ruled settings row with a label, optional caption, and right-aligned control.
func DevSettingRow(c *ui.Ctx, title, desc string, rightSlot func()) ui.Handle {
	return ui.Row(c).
		W(ui.Fill).
		H(ui.Hug).
		Pad(ui.PadXY(2, 4)).
		Gap(8).
		Align(ui.AlignSpaceBetween, ui.AlignCenter).
		Body(func() {
			ui.Col(c.KeyStr("txt")).W(ui.Flex(1)).H(ui.Hug).Gap(1).MinW(ui.Px(0)).Body(func() {
				ui.Text(c, title, StyleLabel()).Fg(ColTextStrong).NoWrap(true).Truncate(ui.TruncateEnd)
				if desc != "" {
					ui.Text(c, desc, StyleMonoSmall()).Fg(ColTextDim).NoWrap(true).Truncate(ui.TruncateEnd)
				}
			})
			if rightSlot != nil {
				ui.Row(c.KeyStr("ctrl")).Gap(4).Align(ui.AlignEnd, ui.AlignCenter).Shrink(0).Body(rightSlot)
			}
		})
}

// DevStatusLight renders a fixed-slot status indicator whose dot & fill animate smoothly without mount/unmount reflow.
func DevStatusLight(c *ui.Ctx, label string, active bool, accent ui.Color, testID string) ui.Handle {
	if accent.A <= 0 {
		accent = ColIce
	}
	target := float32(0)
	if active {
		target = 1
	}

	h := ui.Box(c).
		W(ui.Flex(1)).
		MinW(ui.Px(0)).
		H(ui.Px(20))
	if testID != "" {
		h = h.Access(ui.Access{
			Role:   input.RoleStatus,
			Label:  label,
			TestID: testID,
		})
	}
	return h.Body(func() {
		prog := ui.Spring(c, target, ui.SpringSnappy)
		bg := ui.Mix(c, ColWell, accent.WithAlpha(0.18), prog)
		borderCol := ui.Mix(c, ColHairline, accent.WithAlpha(0.55), prog)
		dotCol := ui.Mix(c, ColTextDim, accent, prog)
		fgCol := ui.Mix(c, ColTextDim, ColTextStrong, prog)

		ui.Row(c.KeyStr("pill")).
			Fill().
			Pad(ui.PadTRBL(0, 6, 0, 6)).
			Gap(5).
			Radius(4).
			Bg(bg).
			Border(ui.Border{Width: 1, Color: borderCol}).
			Align(ui.AlignStart, ui.AlignCenter).
			Body(func() {
				ui.Box(c.KeyStr("dot")).Size(ui.Px(6), ui.Px(6)).Radius(3).Bg(dotCol).Shrink(0)
				ui.Text(c.KeyStr("lbl"), label, StyleMonoSmall()).
					Fg(fgCol).
					NoWrap(true).
					Truncate(ui.TruncateEnd).
					Shrink(1).
					MinW(ui.Px(0))
			})
	})
}

// DevMetricCell renders an equal-width flex KPI cell intended for fixed-column rows without wrap reflow.
func DevMetricCell(c *ui.Ctx, label, value string, accent ui.Color) ui.Handle {
	if accent.A <= 0 {
		accent = ColTextStrong
	}
	return ui.Col(c).
		W(ui.Flex(1)).
		MinW(ui.Px(0)).
		H(ui.Hug).
		Pad(ui.PadXY(7, 3)).
		Gap(1).
		Radius(CtrlRadius).
		Bg(ColTrackBg).
		Border(ui.Border{Width: 1, Color: ColHairline}).
		Body(func() {
			ui.Text(c.KeyStr("lbl"), label, StyleSection()).W(ui.Fill).MinW(ui.Px(0)).Fg(ColTextDim).NoWrap(true).Truncate(ui.TruncateEnd)
			ui.Text(c.KeyStr("val"), value, StyleMetricValue()).W(ui.Fill).MinW(ui.Px(0)).Fg(accent).NoWrap(true).Truncate(ui.TruncateEnd)
		})
}

// DevKVRow renders a fixed-height 22px key-value row with clear visual hierarchy.
func DevKVRow(c *ui.Ctx, label, value string, valCol ui.Color) ui.Handle {
	if valCol.A <= 0 {
		valCol = ColTextStrong
	}
	return ui.Row(c).
		W(ui.Fill).
		H(ui.Px(22)).
		Gap(8).
		Align(ui.AlignSpaceBetween, ui.AlignCenter).
		Body(func() {
			ui.Text(c.KeyStr("k"), label, StyleMonoSmall()).Fg(ColTextMuted).NoWrap(true).Shrink(0)
			ui.Text(c.KeyStr("v"), value, StyleMonoSmall()).Fg(valCol).NoWrap(true).Truncate(ui.TruncateEnd).Shrink(1).MinW(ui.Px(0))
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
