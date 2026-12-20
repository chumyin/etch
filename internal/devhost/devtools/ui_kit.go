package devtools

import (
	"math"

	"ekesti.dev/etch/gfx/geom"
	"ekesti.dev/etch/internal/devhost/icon"
	"ekesti.dev/etch/kit/control"
	"ekesti.dev/etch/kit/edit"
	"ekesti.dev/etch/kit/nav"
	"ekesti.dev/etch/kit/pane"
	"ekesti.dev/etch/sys/input"
	"ekesti.dev/etch/ui"
)

// Starfield geometric & spacing tokens for the DevTools workbench.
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
	BtnToggle                         // Stateful pill: recessed well when off, tinted accent when on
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
	KeyShortcuts  string
}

// DevButton renders an L3 control.Button with explicit visual hierarchy,
// optional vector icon, and transient L1 hover states.
func DevButton(c *ui.Ctx, label string, variant ButtonVariant, opts DevButtonOpts, onClick func()) ui.Node {
	hPx := BtnH
	padX := float32(10)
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
			iconSz = 12
		} else {
			iconSz = 13.5
		}
	}

	var clickHandler func()
	if onClick != nil && !opts.Disabled {
		clickHandler = onClick
	}

	b := control.Button(c, clickHandler, control.ButtonOpts{
		Label:           opts.AriaLabel,
		TestID:          opts.TestID,
		KeyShortcuts:    opts.KeyShortcuts,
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
	if bg.Premul()[3] > 0 {
		b = b.Bg(bg)
	}
	if borderCol.Premul()[3] > 0 {
		b = b.Border(ui.Stroke(1, borderCol))
	}
	if !opts.Disabled {
		var hSt ui.Visual
		if hoverBg.Premul()[3] > 0 {
			hSt = hSt.Bg(hoverBg)
		}
		if hoverBorder.Premul()[3] > 0 {
			hSt = hSt.Border(ui.Stroke(1, hoverBorder))
		}
		b = b.Interactive(ui.Interactive{Hover: hSt, Spring: ui.SpringSnappy()})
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

// DevIconButton renders a square icon-only DevButton.
func DevIconButton(c *ui.Ctx, def icon.Def, variant ButtonVariant, opts DevButtonOpts, onClick func()) ui.Node {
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
			if accent.Premul()[3] <= 0 {
				accent = ColIce
			}
			fill := opts.Fill
			if fill.Premul()[3] <= 0 {
				fill = ColIceFill
			}
			return accent, fill, accent.WithAlpha(0.45), fill.WithAlpha(0.95), accent.WithAlpha(0.75)
		}
		return ColTextMuted, ui.Color{}, ui.Color{}, ColHover, ColBorder
	case BtnToggle:
		if opts.Active {
			accent := opts.Accent
			if accent.Premul()[3] <= 0 {
				accent = ColIce
			}
			fill := opts.Fill
			if fill.Premul()[3] <= 0 {
				fill = ColIceFill
			}
			return accent, fill, accent.WithAlpha(0.60), fill.WithAlpha(0.95), accent.WithAlpha(0.88)
		}
		return ColTextMuted, ColWell, ColHairline, ColHover, ColBorder
	default: // BtnSecondary
		return ColTextStrong, ColTrackBg, ColHairline, ColActive, ColBorder
	}
}

// DevSegmented renders a Starfield-styled segmented control backed by kit/nav.Segmented
// with undistorted BindSize indicator animation and optional item icons.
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
) ui.Node {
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
			Border(ui.Stroke(1, ColHairline)).
			Cross(ui.AlignCenter)

		parts.Indicator().
			Bg(ColActive).
			Radius(CtrlRadius - 1).
			Border(ui.Stroke(1, ColBorder))

		parts.RenderItems(func(c *ui.Ctx, h ui.Node, item T, st nav.SegmentedItemState) {
			fg := ColTextMuted
			if st.Disabled {
				fg = ColTextDim
			} else if st.Selected {
				fg = ColTextStrong
			}
			lbl := labelFn(item)
			ih := h.
				H(ui.Px(itemH)).
				PadXY(padX, 0).
				Gap(4).
				Radius(CtrlRadius - 1).
				Center()
			if !st.Selected && !st.Disabled {
				ih = ih.Interactive(ui.Interactive{Hover: ui.Visual{}.Bg(ColHover), Spring: ui.SpringSnappy()})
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
		Spring:     ui.SpringSnappy(),
		Label:      ariaLabel,
		TestID:     groupTestID,
		OnChange:   onChange,
	})
}

// DevCard renders a ruled panel card with an uppercase tracked header band.
func DevCard(c *ui.Ctx, title string, titleIcon icon.Def, hasIcon bool, rightSlot func(), body func()) ui.Node {
	return DevSpotlightCard(c, title, titleIcon, hasIcon, false, rightSlot, body)
}

// DevSpotlightCard renders a DevCard with spring-interpolated spotlight tint.
func DevSpotlightCard(c *ui.Ctx, title string, titleIcon icon.Def, hasIcon, spotlight bool, rightSlot func(), body func()) ui.Node {
	target := float32(0)
	var borderW float32 = 1
	if spotlight {
		target = 1
		borderW = 1.5
	}
	return ui.Box(c).W(ui.Fill).H(ui.Hug).Body(func() {
		spotT := ui.Spring(c, target, ui.SpringSnappy())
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
					H(ui.Px(26)).
					PadXY(10, 0).
					Gap(6).
					Bg(hdrBg).
					Align(ui.AlignSpaceBetween, ui.AlignCenter).
					Clip(ui.ClipRect).
					Body(func() {
						ui.Row(c).W(ui.Flex(1)).MinW(ui.Px(0)).Gap(6).Cross(ui.AlignCenter).Shrink(1).Body(func() {
							if hasIcon {
								ui.Key(c, "ico", func() {
									icon.Icon(c, titleIcon, icon.IconOpts{Size: 13, Color: ColIce})
								})
							}
							ui.Text(c, title, StyleSection()).Fg(titleCol).Truncate(ui.TruncateEnd)
							ui.Box(c).Size(ui.Px(6), ui.Px(6)).Radius(3).Bg(ColIce).Bind().Opacity(spotT)
						})
						if rightSlot != nil {
							ui.Key(c, "right", func() {
								ui.Row(c).Gap(5).Align(ui.AlignEnd, ui.AlignCenter).Body(rightSlot)
							})
						}
					})
				HairlineH(c)
				ui.Col(c).W(ui.Fill).H(ui.Hug).PadXY(10, 6).Gap(5).Body(body)
			})
	})
}

// DevStatusBanner renders a floating pill banner with an icon, truncating message,
// optional primary CTA, and dismiss control.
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
) ui.Node {
	borderCol := accent.WithAlpha(0.65)
	if borderCol.Premul()[3] <= 0 {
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
		ui.Row(c).W(ui.Flex(1)).MinW(ui.Px(0)).Gap(6).Cross(ui.AlignCenter).Shrink(1).Body(func() {
			icon.Icon(c, ico, icon.IconOpts{Size: 12, Color: accent})
			ui.Text(c, msg, StyleMonoSmall()).Fg(accent).Truncate(ui.TruncateEnd)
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

// DevSwitch renders an L3 control.Switch synchronized with external bool state.
func DevSwitch(c *ui.Ctx, on bool, accent ui.Color, testID, ariaLabel string, onToggle func()) ui.Node {
	if accent.Premul()[3] <= 0 {
		accent = ColIce
	}
	var root ui.Node
	ui.Scope(c, func(c *ui.Ctx) {
		checked := ui.UseState(c, on)
		if checked.Peek() != on {
			checked.Set(on)
		}
		root = control.Switch(c, checked, func(c *ui.Ctx, h ui.Node, cur bool) {
			tVal := float32(0)
			thumbTarget := float32(2)
			if cur {
				tVal = 1
				thumbTarget = 16
			}
			prog := ui.Spring(c, tVal, ui.SpringSnappy())
			thumbX := ui.Spring(c, thumbTarget, ui.SpringSnappy())
			trackBg := ui.Mix(c, ColTrackBg, accent.WithAlpha(0.55), prog)
			trackBorder := ui.Mix(c, ColBorder, accent.WithAlpha(0.85), prog)
			thumbCol := ui.Mix(c, ColTextMuted, ColTextStrong, prog)

			h.W(ui.Px(30)).
				H(ui.Px(16)).
				Radius(8).
				Clip(ui.ClipRounded).
				Interactive(ui.Interactive{Hover: ui.Visual{}.Border(ui.Stroke(1, accent.WithAlpha(0.9))), Spring: ui.SpringSnappy()}).
				Body(func() {
					ui.Box(c).Fill().Radius(8).Bg(trackBg).Border(ui.Stroke(1, trackBorder))
					ui.Box(c).Absolute().Pos(0, 2).Size(ui.Px(12), ui.Px(12)).Radius(6).Bg(thumbCol).Bind().TranslateX(thumbX)
				})
		}, control.SwitchOpts{
			Label:  ariaLabel,
			TestID: testID,
			OnChange: func(bool) {
				if onToggle != nil {
					onToggle()
				}
			},
		})
	})
	return root
}

// DevSettingRow renders a ruled settings row with a label, optional caption, and right-aligned control.
func DevSettingRow(c *ui.Ctx, title, desc string, rightSlot func()) ui.Node {
	return ui.Row(c).
		W(ui.Fill).
		H(ui.Hug).
		PadXY(2, 4).
		Gap(8).
		Align(ui.AlignSpaceBetween, ui.AlignCenter).
		Clip(ui.ClipRect).
		Body(func() {
			ui.Col(c).W(ui.Flex(1)).MinW(ui.Px(0)).H(ui.Hug).Gap(1).Body(func() {
				ui.Text(c, title, StyleLabel()).Fg(ColTextStrong).Truncate(ui.TruncateEnd)
				if desc != "" {
					ui.Key(c, "desc", func() {
						ui.Text(c, desc, StyleMonoSmall()).Fg(ColTextDim).Truncate(ui.TruncateEnd)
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

// DevStatusLight renders a fixed-slot status indicator whose dot & fill animate smoothly without reflow.
func DevStatusLight(c *ui.Ctx, label string, active bool, accent ui.Color, testID string) ui.Node {
	if accent.Premul()[3] <= 0 {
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
		prog := ui.Spring(c, target, ui.SpringSnappy())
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
			Clip(ui.ClipRect).
			Body(func() {
				ui.Box(c).Size(ui.Px(6), ui.Px(6)).Radius(3).Bg(dotCol)
				ui.Text(c, label, StyleMonoSmall()).Fg(fgCol).Truncate(ui.TruncateEnd)
			})
	})
}

// DevMetricCell renders an equal-width flex KPI cell intended for fixed-column rows without wrap reflow.
func DevMetricCell(c *ui.Ctx, label, value string, accent ui.Color) ui.Node {
	if accent.Premul()[3] <= 0 {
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
			ui.Text(c, label, StyleSection()).W(ui.Fill).Fg(ColTextDim).Truncate(ui.TruncateEnd)
			ui.Text(c, value, StyleMetricValue()).W(ui.Fill).Fg(accent).Truncate(ui.TruncateEnd)
		})
}

// DevKVRow renders a fixed-height 22px key-value row with clear visual hierarchy.
func DevKVRow(c *ui.Ctx, label, value string, valCol ui.Color) ui.Node {
	if valCol.Premul()[3] <= 0 {
		valCol = ColTextStrong
	}
	return ui.Row(c).
		W(ui.Fill).
		H(ui.Px(22)).
		Gap(8).
		Align(ui.AlignSpaceBetween, ui.AlignCenter).
		Clip(ui.ClipRect).
		Body(func() {
			ui.Text(c, label, StyleMonoSmall()).Fg(ColTextMuted).NoWrap()
			ui.Text(c, value, StyleMonoSmall()).Fg(valCol).Truncate(ui.TruncateEnd)
		})
}

// DevMetricTile renders a KPI tile with uppercase micro-label and crisp tabular figure.
func DevMetricTile(c *ui.Ctx, label, value string, accent ui.Color) ui.Node {
	if accent.Premul()[3] <= 0 {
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

// DevBadge renders a compact status pill with optional hollow outline styling.
func DevBadge(c *ui.Ctx, label string, fg, bg, borderCol ui.Color) ui.Node {
	if borderCol.Premul()[3] <= 0 {
		borderCol = ColHairline
	}
	h := ui.Box(c).H(ui.Px(18)).PadXY(6, 0).Radius(4).Border(ui.Stroke(1, borderCol)).Center()
	if bg.Premul()[3] > 0 {
		h = h.Bg(bg)
	}
	return h.Body(func() {
		ui.Text(c, label, StyleMonoSmall()).Fg(fg).NoWrap()
	})
}

// DevTextInput renders a Starfield-styled L3 edit.TextInput with rounded clipping,
// high-contrast caret & selection highlight, and crisp hover border.
func DevTextInput(c *ui.Ctx, val *ui.State[string], placeholder, label, testID string, onSubmit func(string)) ui.Node {
	return edit.TextInput(c, val, edit.TextInputOpts{
		Placeholder:      placeholder,
		Style:            StyleMonoSmall(),
		TextColor:        ColTextStrong,
		PlaceholderColor: ColTextDim,
		CaretColor:       ColIce,
		SelectionColor:   ColIceFill,
		Label:            label,
		TestID:           testID,
		OnSubmit:         onSubmit,
	}).
		H(ui.Px(BtnH)).
		Radius(CtrlRadius).
		Bg(ColWell).
		Border(ui.Stroke(1, ColHairline)).
		Interactive(ui.Interactive{Hover: ui.Visual{}.Border(ui.Stroke(1, ColBorder)), Spring: ui.SpringSnappy()}).
		Clip(ui.ClipRounded).
		PadXY(8, 0).
		Align(ui.AlignStart, ui.AlignCenter)
}

// DevNumberInput renders a Starfield-styled L3 edit.NumberInput without replacing
// its pre-built parts.Root child graph.
func DevNumberInput(c *ui.Ctx, val *ui.State[float64], opts edit.NumberInputOpts, showSteppers, compact bool) ui.Node {
	if opts.Style == (ui.TextStyle{}) {
		opts.Style = StyleMonoSmall()
	}
	if opts.TextColor == (ui.Color{}) {
		opts.TextColor = ColTextStrong
	}
	hPx := BtnH
	if compact {
		hPx = BtnCompactH
	}
	return edit.NumberInput(c, val, func(c *ui.Ctx, parts edit.NumberInputParts) {
		parts.Root.
			H(ui.Px(hPx)).
			Radius(CtrlRadius).
			Bg(ColWell).
			Border(ui.Stroke(1, ColHairline)).
			Clip(ui.ClipRounded).
			Cross(ui.AlignCenter).
			Interactive(ui.Interactive{Hover: ui.Visual{}.Border(ui.Stroke(1, ColBorder)), Spring: ui.SpringSnappy()})

		decCol := ColTextDim
		if parts.CanDecrement {
			decCol = ColTextMuted
		}
		incCol := ColTextDim
		if parts.CanIncrement {
			incCol = ColTextMuted
		}
		if showSteppers {
			parts.DecrementBtn().
				W(ui.Px(18)).
				H(ui.Fill).
				Bg(ColChrome).
				Center().
				Interactive(ui.Interactive{Hover: ui.Visual{}.Bg(ColHover), Spring: ui.SpringSnappy()}).
				Body(func() {
					ui.Text(c, "-", StyleMonoSmall()).Fg(decCol).NoWrap()
				})
		}
		parts.Input().
			W(ui.Flex(1)).
			H(ui.Fill).
			PadXY(6, 0).
			Align(ui.AlignStart, ui.AlignCenter)
		if showSteppers {
			parts.IncrementBtn().
				W(ui.Px(18)).
				H(ui.Fill).
				Bg(ColChrome).
				Center().
				Interactive(ui.Interactive{Hover: ui.Visual{}.Bg(ColHover), Spring: ui.SpringSnappy()}).
				Body(func() {
					ui.Text(c, "+", StyleMonoSmall()).Fg(incCol).NoWrap()
				})
		}

		if opts.AllowScrub {
			parts.ScrubHandle().
				W(ui.Px(14)).
				H(ui.Fill).
				Bg(ColChrome).
				Center().
				Interactive(ui.Interactive{Hover: ui.Visual{}.Bg(ColHover), Spring: ui.SpringSnappy()}).
				Body(func() {
					ui.Text(c, "↔", StyleMonoSmall()).Fg(ColTextDim).NoWrap()
				})
		}
	}, opts)
}

// ToolbarGroup arranges cohesive actions tightly while allowing toolbars to breathe between groups.
func ToolbarGroup(c *ui.Ctx, body func()) ui.Node {
	return ui.Row(c).H(ui.Hug).Gap(4).Cross(ui.AlignCenter).Body(body)
}

// ToolbarDivider draws a crisp 1px vertical hairline separator between toolbar groups.
func ToolbarDivider(c *ui.Ctx) ui.Node {
	return ui.Box(c).W(ui.Px(1)).H(ui.Px(16)).Bg(ColHairline)
}

func devScrollVBar(c *ui.Ctx, bar pane.ScrollbarParts) {
	bar.Track.Bg(ColWell).Radius(4)
	thumbCol := ColBorder
	if bar.Dragging {
		thumbCol = ColIce
	} else if bar.Hovered {
		thumbCol = ColBorderHi
	}
	bar.Thumb.Bg(thumbCol).Radius(3)
}

func devResponsive(c *ui.Ctx, fn func(c *ui.Ctx, w, h float32)) ui.Node {
	box := ui.Box(c).Fill()
	st := ui.UseState(c, ui.Size2D{})
	box.OnLayout(func(bounds, _ geom.RectF) {
		w, h, prev := float32(bounds.W), float32(bounds.H), st.Peek()
		if (w <= 0 && h <= 0 && (prev.W > 0 || prev.H > 0)) ||
			(math.Abs(float64(w-prev.W)) < 0.5 && math.Abs(float64(h-prev.H)) < 0.5) {
			return
		}
		st.Set(ui.Size2D{W: w, H: h})
	})
	box.Body(func() {
		ui.Scope(c, func(c *ui.Ctx) {
			sz := st.Get(c)
			if fn != nil {
				fn(c, sz.W, sz.H)
			}
		})
	})
	return box
}
