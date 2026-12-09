package devtools

import (
	"github.com/ekesti/etch/kit/control"
	"github.com/ekesti/etch/kit/edit"
	"github.com/ekesti/etch/kit/icon"
	"github.com/ekesti/etch/kit/nav"
	"github.com/ekesti/etch/sys/input"
	"github.com/ekesti/etch/ui"
)

const (
	HeaderH     float32 = 34
	SubbarH     float32 = 28
	BtnH        float32 = 24
	BtnCompactH float32 = 21
	CardRadius  float32 = 7
	CtrlRadius  float32 = 5
)

type ButtonVariant uint8

const (
	BtnSecondary ButtonVariant = iota
	BtnPrimary
	BtnQuiet
	BtnDanger
	BtnToggle
)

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

func DevButton(c *ui.Ctx, label string, variant ButtonVariant, opts DevButtonOpts, onClick func()) ui.Handle {
	hPx := BtnH
	padX := float32(9)
	if opts.Compact {
		hPx = BtnCompactH
		padX = 7
	}
	if opts.AriaLabel == "" {
		opts.AriaLabel = label
	}

	fg, bg, borderCol, hoverBg, hoverBorder := resolveButtonColors(variant, opts)
	iconSz := opts.IconSize
	if iconSz <= 0 {
		if opts.Compact {
			iconSz = 11.5
		} else {
			iconSz = 13
		}
	}

	var clickHandler func()
	if onClick != nil && !opts.Disabled {
		clickHandler = onClick
	}

	b := control.Button(c, clickHandler, control.ButtonOpts{
		Label:           opts.AriaLabel,
		TestID:          opts.TestID,
		Disabled:        opts.Disabled,
		PreserveFocus:   opts.PreserveFocus,
		StopPropagation: opts.StopProp,
	}).
		H(ui.Px(hPx)).
		Radius(CtrlRadius).
		Gap(5).
		Center()

	if label == "" && opts.HasIcon {
		b = b.W(ui.Px(hPx))
	} else {
		b = b.PadXY(padX, 0)
	}
	if bg.A > 0 {
		b = b.Bg(bg)
	}
	if borderCol.A > 0 {
		b = b.Border(ui.Stroke(1, borderCol))
	}
	if !opts.Disabled {
		var hSt ui.Style
		if hoverBg.A > 0 {
			hSt = hSt.Bg(hoverBg)
		}
		if hoverBorder.A > 0 {
			hSt = hSt.Border(ui.Stroke(1, hoverBorder))
		}
		b = b.Interactive(hSt, ui.SpringSnappy)
	}

	lblStyle := StyleLabel()
	if opts.Compact {
		lblStyle = StyleMonoSmall()
	}

	return b.Body(func() {
		if opts.HasIcon {
			ui.Key(c, "ico", func() {
				icon.Icon(c, opts.Icon, icon.IconOpts{Size: iconSz, Color: fg})
			})
		}
		if label != "" {
			ui.Key(c, "lbl", func() {
				ui.Text(c, label, lblStyle).Fg(fg).NoWrap()
			})
		}
	})
}

func DevIconButton(c *ui.Ctx, def icon.Def, variant ButtonVariant, opts DevButtonOpts, onClick func()) ui.Handle {
	opts.Icon = def
	opts.HasIcon = true
	return DevButton(c, "", variant, opts, onClick)
}

func resolveButtonColors(variant ButtonVariant, opts DevButtonOpts) (fg, bg, borderCol, hoverBg, hoverBorder ui.Color) {
	if opts.Disabled {
		return ColTextDim, ColWell, ColHairline, ui.Color{}, ui.Color{}
	}
	switch variant {
	case BtnPrimary:
		return ColWell, ColTextStrong, ColTextStrong, ColText, ColText
	case BtnDanger:
		return ColCoral, ColCoralFill, ColCoral.WithAlpha(0.55), ColCoralFill.WithAlpha(0.95), ColCoral.WithAlpha(0.85)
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
			return accent, fill, accent.WithAlpha(0.45), fill.WithAlpha(0.95), accent.WithAlpha(0.75)
		}
		return ColTextMuted, ui.Color{}, ui.Color{}, ColHover, ColBorder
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
			return accent, fill, accent.WithAlpha(0.60), fill.WithAlpha(0.95), accent.WithAlpha(0.88)
		}
		return ColTextMuted, ColWell, ColHairline, ColHover, ColBorder
	default:
		return ColTextStrong, ColTrackBg, ColHairline, ColActive, ColBorder
	}
}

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
	rootH := float32(26)
	itemH := float32(20)
	padX := float32(8)
	icoSz := float32(11.5)
	if compact {
		rootH = 22
		itemH = 16
		padX = 6
		icoSz = 10.5
	}

	return nav.Segmented(c, active, items, func(c *ui.Ctx, parts nav.SegmentedParts[T]) {
		parts.Root.
			H(ui.Px(rootH)).
			PadAll(2).
			Gap(2).
			Radius(CtrlRadius + 1).
			Bg(ColWell).
			Border(ui.Stroke(1, ColHairline)).
			Cross(ui.AlignCenter)

		parts.Indicator.
			Bg(ColActive).
			Radius(CtrlRadius - 1).
			Border(ui.Stroke(1, ColBorder))

		parts.RenderItems(func(c *ui.Ctx, h ui.Handle, item T, st nav.SegmentedItemState) {
			fg := ColTextMuted
			if st.Disabled {
				fg = ColTextDim
			} else if st.Selected {
				fg = ColTextStrong
			}
			lbl := labelFn(item)
			ih := h.H(ui.Px(itemH)).PadXY(padX, 0).Gap(4).Radius(CtrlRadius - 1).Center()
			if !st.Selected && !st.Disabled {
				ih = ih.Interactive(ui.Style{}.Bg(ColHover), ui.SpringSnappy)
			}
			ih.Body(func() {
				if iconFn != nil {
					if ico, ok := iconFn(item); ok {
						ui.Key(c, "ico", func() {
							icon.Icon(c, ico, icon.IconOpts{Size: icoSz, Color: fg})
						})
					}
				}
				if lbl != "" {
					ui.Key(c, "lbl", func() {
						ui.Text(c, lbl, StyleMonoSmall()).Fg(fg).NoWrap()
					})
				}
			})
		})
	}, nav.SegmentedOpts[T]{
		ItemLabel:  labelFn,
		ItemTestID: testIDFn,
		Spring:     ui.SpringSnappy,
		Label:      ariaLabel,
		TestID:     groupTestID,
		OnChange:   onChange,
	})
}

func DevCard(c *ui.Ctx, title string, titleIcon icon.Def, hasIcon bool, rightSlot func(), body func()) ui.Handle {
	return DevSpotlightCard(c, title, titleIcon, hasIcon, false, rightSlot, body)
}

func DevSpotlightCard(c *ui.Ctx, title string, titleIcon icon.Def, hasIcon, spotlight bool, rightSlot func(), body func()) ui.Handle {
	target := float32(0)
	var borderW float32 = 1
	if spotlight {
		target = 1
		borderW = 1.5
	}
	return ui.Box(c).W(ui.Fill).H(ui.Hug).Body(func() {
		spotT := ui.Spring(c, target, ui.SpringSnappy)
		borderCol := ui.Mix(c, ColHairline, ColIce.WithAlpha(0.85), spotT)
		hdrBg := ui.Mix(c, ColChrome, ColIceFill.WithAlpha(0.55), spotT)
		titleCol := ui.Mix(c, ColTextMuted, ColTextStrong, spotT)
		ui.Col(c).
			W(ui.Fill).
			H(ui.Hug).
			Radius(CardRadius).
			Bg(ColPlate).
			Border(ui.Stroke(borderW, borderCol)).
			Clip(ui.ClipRounded).
			Body(func() {
				ui.Row(c).
					W(ui.Fill).
					H(ui.Px(25)).
					PadXY(10, 0).
					Gap(6).
					Bg(hdrBg).
					Align(ui.AlignSpaceBetween, ui.AlignCenter).
					Body(func() {
						ui.Row(c).Gap(6).Cross(ui.AlignCenter).Shrink(1).Body(func() {
							if hasIcon {
								ui.Key(c, "ico", func() {
									icon.Icon(c, titleIcon, icon.IconOpts{Size: 12.5, Color: ColIce})
								})
							}
							ui.Text(c, title, StyleSection()).Fg(titleCol).Ellipsis()
							ui.Box(c).Size(ui.Px(6), ui.Px(6)).Radius(3).Bg(ColIce).BindOpacity(spotT)
						})
						if rightSlot != nil {
							ui.Key(c, "right", func() {
								ui.Row(c).Gap(5).Align(ui.AlignEnd, ui.AlignCenter).Body(rightSlot)
							})
						}
					})
				HairlineH(c)
				ui.Col(c).W(ui.Fill).H(ui.Hug).PadXY(10, 5).Gap(4).Body(body)
			})
	})
}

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
		Radius(9).
		Bg(bg).
		Border(ui.Stroke(1, borderCol)).
		Shadow(ui.Shadow{Blur: 12, OffsetY: 3, Color: ui.RGBA(0, 0, 0, 0.45)}).
		PadXY(10, 5).
		Gap(6).
		Align(ui.AlignSpaceBetween, ui.AlignCenter).
		Opaque()
	if bannerTestID != "" {
		h = h.Access(ui.Access{Role: input.RoleGroup, Label: msg, TestID: bannerTestID})
	}
	return h.Body(func() {
		ui.Row(c).Gap(6).Cross(ui.AlignCenter).Shrink(1).Body(func() {
			icon.Icon(c, ico, icon.IconOpts{Size: 12, Color: accent})
			ui.Text(c, msg, StyleMonoSmall()).Fg(accent).Ellipsis()
		})
		ui.Row(c).Gap(4).Align(ui.AlignEnd, ui.AlignCenter).Body(func() {
			if primaryLabel != "" && onPrimary != nil {
				ui.Key(c, "act", func() {
					DevButton(c, primaryLabel, BtnToggle, DevButtonOpts{
						Compact:   true,
						Active:    true,
						Accent:    accent,
						Fill:      ColPlate,
						TestID:    primaryTestID,
						AriaLabel: primaryLabel,
					}, onPrimary)
				})
			}
			if onDismiss != nil {
				lbl := dismissLabel
				if lbl == "" {
					lbl = "Dismiss"
				}
				ui.Key(c, "close", func() {
					DevIconButton(c, icon.Close, BtnQuiet, DevButtonOpts{
						Compact:   true,
						TestID:    dismissTestID,
						AriaLabel: lbl,
					}, onDismiss)
				})
			}
		})
	})
}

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
		Interactive(ui.Style{}.Border(ui.Stroke(1, accent.WithAlpha(0.9))), ui.SpringSnappy).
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

			ui.Box(c).Fill().Radius(8).Bg(trackBg).Border(ui.Stroke(1, trackBorder))
			ui.Box(c).Float().Pos(0, 2).BindTranslateX(thumbX).Size(ui.Px(12), ui.Px(12)).Radius(6).Bg(thumbCol)
		})
}

func DevSettingRow(c *ui.Ctx, title, desc string, rightSlot func()) ui.Handle {
	return ui.Row(c).
		W(ui.Fill).
		H(ui.Hug).
		PadXY(2, 4).
		Gap(8).
		Align(ui.AlignSpaceBetween, ui.AlignCenter).
		Body(func() {
			ui.Col(c).W(ui.Flex(1)).H(ui.Hug).Gap(1).Body(func() {
				ui.Text(c, title, StyleLabel()).Fg(ColTextStrong).Ellipsis()
				if desc != "" {
					ui.Key(c, "desc", func() {
						ui.Text(c, desc, StyleMonoSmall()).Fg(ColTextDim).Ellipsis()
					})
				}
			})
			if rightSlot != nil {
				ui.Key(c, "ctrl", func() {
					ui.Row(c).Gap(4).Align(ui.AlignEnd, ui.AlignCenter).Body(rightSlot)
				})
			}
		})
}

func DevStatusLight(c *ui.Ctx, label string, active bool, accent ui.Color, testID string) ui.Handle {
	if accent.A <= 0 {
		accent = ColIce
	}
	target := float32(0)
	if active {
		target = 1
	}
	h := ui.Box(c).W(ui.Flex(1)).H(ui.Px(20))
	if testID != "" {
		h = h.Access(ui.Access{Role: input.RoleStatus, Label: label, TestID: testID})
	}
	return h.Body(func() {
		prog := ui.Spring(c, target, ui.SpringSnappy)
		bg := ui.Mix(c, ColWell, accent.WithAlpha(0.18), prog)
		borderCol := ui.Mix(c, ColHairline, accent.WithAlpha(0.55), prog)
		dotCol := ui.Mix(c, ColTextDim, accent, prog)
		fgCol := ui.Mix(c, ColTextDim, ColTextStrong, prog)

		ui.Row(c).
			Fill().
			PadXY(6, 0).
			Gap(5).
			Radius(4).
			Bg(bg).
			Border(ui.Stroke(1, borderCol)).
			Cross(ui.AlignCenter).
			Body(func() {
				ui.Box(c).Size(ui.Px(6), ui.Px(6)).Radius(3).Bg(dotCol)
				ui.Text(c, label, StyleMonoSmall()).Fg(fgCol).Ellipsis()
			})
	})
}

func DevMetricCell(c *ui.Ctx, label, value string, accent ui.Color) ui.Handle {
	if accent.A <= 0 {
		accent = ColTextStrong
	}
	return ui.Col(c).
		W(ui.Flex(1)).
		H(ui.Hug).
		PadXY(7, 3).
		Gap(1).
		Radius(CtrlRadius).
		Bg(ColTrackBg).
		Border(ui.Stroke(1, ColHairline)).
		Body(func() {
			ui.Text(c, label, StyleSection()).W(ui.Fill).Fg(ColTextDim).Ellipsis()
			ui.Text(c, value, StyleMetricValue()).W(ui.Fill).Fg(accent).Ellipsis()
		})
}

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
			ui.Text(c, label, StyleMonoSmall()).Fg(ColTextMuted).NoWrap()
			ui.Text(c, value, StyleMonoSmall()).Fg(valCol).Ellipsis()
		})
}

func DevMetricTile(c *ui.Ctx, label, value string, accent ui.Color) ui.Handle {
	if accent.A <= 0 {
		accent = ColTextStrong
	}
	return ui.Col(c).
		H(ui.Hug).
		PadXY(9, 6).
		Gap(2).
		Radius(CtrlRadius).
		Bg(ColTrackBg).
		Border(ui.Stroke(1, ColHairline)).
		Body(func() {
			ui.Text(c, label, StyleSection()).Fg(ColTextDim).NoWrap()
			ui.Text(c, value, StyleMetricValue()).Fg(accent).NoWrap()
		})
}

func DevBadge(c *ui.Ctx, label string, fg, bg, borderCol ui.Color) ui.Handle {
	if borderCol.A <= 0 {
		borderCol = ColHairline
	}
	h := ui.Box(c).H(ui.Px(18)).PadXY(6, 0).Radius(4).Border(ui.Stroke(1, borderCol)).Center()
	if bg.A > 0 {
		h = h.Bg(bg)
	}
	return h.Body(func() {
		ui.Text(c, label, StyleMonoSmall()).Fg(fg).NoWrap()
	})
}

func DevTextInput(c *ui.Ctx, val *ui.State[string], placeholder, label, testID string, onSubmit func(string)) ui.Handle {
	return edit.TextInput(c, val, edit.TextInputOpts{
		Placeholder:      placeholder,
		Style:            StyleMonoSmall(),
		TextColor:        ColTextStrong,
		PlaceholderColor: ColTextDim,
		Label:            label,
		TestID:           testID,
		OnSubmit:         onSubmit,
	}).
		H(ui.Px(BtnH)).
		Radius(CtrlRadius).
		Bg(ColWell).
		Border(ui.Stroke(1, ColHairline)).
		PadXY(8, 0).
		Align(ui.AlignStart, ui.AlignCenter)
}

func ToolbarGroup(c *ui.Ctx, body func()) ui.Handle {
	return ui.Row(c).H(ui.Hug).Gap(4).Cross(ui.AlignCenter).Body(body)
}

func ToolbarDivider(c *ui.Ctx) ui.Handle {
	return ui.Box(c).W(ui.Px(1)).H(ui.Px(16)).Bg(ColHairline)
}

// DevPresence keeps an anchored toast or status pill mounted during its exit transition
// and unmounts it once settled.
func DevPresence(c *ui.Ctx, visible bool, body func(opacity ui.Float)) {
	ui.Boundary(c, func(c *ui.Ctx) {
		mounted := ui.UseState(c, visible)
		if visible && !mounted.Peek() {
			mounted.Set(true)
		}
		if !mounted.Get(c) {
			return
		}
		target := float32(0)
		initVal := float32(0)
		if visible {
			target = 1
		} else {
			initVal = 1
		}
		prog := ui.SpringFrom(c, initVal, target, ui.SpringSnappy)
		if !visible {
			ui.OnSettle(c, prog, func() {
				mounted.Set(false)
			})
		}
		if body != nil {
			body(prog)
		}
	})
}
