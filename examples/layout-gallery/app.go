package main

import (
	"fmt"

	"github.com/ekesti/etch/gfx/geom"
	"github.com/ekesti/etch/ui"
)

// Model tracks scroll and responsive breakpoint state for the layout gallery.
type Model struct {
	PageScroll *ui.ScrollState
	ListScroll *ui.ScrollState
	Width      *ui.State[float32]
	Compact    *ui.State[bool]
}

// NewModel initializes deterministic gallery state.
func NewModel() *Model {
	return &Model{
		PageScroll: ui.NewScrollState(),
		ListScroll: ui.NewScrollState(),
		Width:      ui.NewState(float32(0)),
		Compact:    ui.NewState(false),
	}
}

type galleryPalette struct {
	bg, card, surface, fg, muted, border, accent, accent2, warm, white ui.Color
}

func paletteFor(dark bool) galleryPalette {
	if dark {
		return galleryPalette{
			bg:      ui.Hex(0x0B1120),
			card:    ui.Hex(0x162033),
			surface: ui.Hex(0x1E293B),
			fg:      ui.Hex(0xF8FAFC),
			muted:   ui.Hex(0x94A3B8),
			border:  ui.Hex(0x334155),
			accent:  ui.Hex(0x6366F1),
			accent2: ui.Hex(0x06B6D4),
			warm:    ui.Hex(0xF59E0B),
			white:   ui.Hex(0xFFFFFF),
		}
	}
	return galleryPalette{
		bg:      ui.Hex(0xF8FAFC),
		card:    ui.Hex(0xFFFFFF),
		surface: ui.Hex(0xF1F5F9),
		fg:      ui.Hex(0x0F172A),
		muted:   ui.Hex(0x64748B),
		border:  ui.Hex(0xCBD5E1),
		accent:  ui.Hex(0x4F46E5),
		accent2: ui.Hex(0x0891B2),
		warm:    ui.Hex(0xD97706),
		white:   ui.Hex(0xFFFFFF),
	}
}

func card(c *ui.Ctx, p galleryPalette, title, subtitle string, body func()) ui.Handle {
	return ui.Col(c).
		W(ui.Fill).
		MinW(ui.Px(0)).
		Shrink(1).
		Bg(p.card).
		Radius(14).
		CornerStyle(ui.CornerContinuous).
		Border(ui.Stroke(1, p.border)).
		Shadow(ui.Shadow{Color: ui.RGBA(0, 0, 0, 0.10), Blur: 16, OffsetY: 4}).
		PadAll(16).
		Gap(10).
		Body(func() {
			ui.Col(c).Gap(2).Body(func() {
				ui.Text(c, title).FontSize(14).Weight(700).Fg(p.fg)
				ui.Text(c, subtitle).FontSize(11).Fg(p.muted)
			})
			body()
		})
}

func chip(c *ui.Ctx, label string, bg, fg ui.Color) ui.Handle {
	return ui.Box(c).PadXY(10, 6).Bg(bg).Radius(8).Center().Body(func() {
		ui.Text(c, label).FontSize(11).Weight(600).Fg(fg)
	})
}

// Root builds a responsive gallery showcasing Etch's core layout and visual primitives.
func Root(c *ui.Ctx, m *Model) {
	if m == nil {
		m = NewModel()
	}
	p := paletteFor(c.Env().Dark)

	ui.Col(c).
		Fill().
		Bg(p.bg).
		OnLayout(func(bounds, _ geom.RectF) {
			w := float32(bounds.W)
			if w <= 0 {
				return
			}
			if prev := m.Width.Peek(); prev != w {
				m.Width.Set(w)
			}
			compact := w < 680
			if m.Compact.Peek() != compact {
				m.Compact.Set(compact)
			}
		}).
		Body(func() {
			// Fixed top header bar with Spacer
			ui.Row(c).W(ui.Fill).PadXY(20, 14).Bg(p.card).
				Border(ui.StrokeSides(0, 0, 1, 0, p.border)).
				Cross(ui.AlignCenter).Gap(10).Body(func() {
				ui.Text(c, "Layout & Visual Gallery").FontSize(18).Weight(700).Fg(p.fg).TestID("gallery-title")
				ui.Spacer(c)
				ui.Scope(c, func(c *ui.Ctx) {
					compact := m.Compact.Get(c)
					w := m.Width.Get(c)
					mode := "Wide (2-col)"
					if compact {
						mode = "Compact (1-col)"
					}
					chip(c, fmt.Sprintf("%s · %.0fdp", mode, w), p.accent.WithAlpha(0.16), p.accent).
						TestID("layout-mode-badge")
				})
			})

			// Scrollable gallery canvas
			ui.Col(c).
				W(ui.Fill).
				H(ui.Flex(1)).
				MinH(ui.Px(0)).
				Shrink(1).
				Clip(ui.ClipRect).
				Scroll(ui.ScrollOpts{State: m.PageScroll, Axes: ui.ScrollVertical}).
				PadAll(18).
				Gap(14).
				TestID("gallery-scroll").
				Body(func() {
					ui.Scope(c, func(c *ui.Ctx) {
						compact := m.Compact.Get(c)
						pairRow := func(left, right func()) {
							if compact {
								ui.Col(c).W(ui.Fill).Gap(14).Body(func() {
									left()
									right()
								})
								return
							}
							ui.Row(c).W(ui.Fill).Gap(14).Cross(ui.AlignStretch).Body(func() {
								ui.Box(c).W(ui.Flex(1)).MinW(ui.Px(0)).Shrink(1).Body(left)
								ui.Box(c).W(ui.Flex(1)).MinW(ui.Px(0)).Shrink(1).Body(right)
							})
						}

						ui.Col(c).W(ui.Fill).Gap(14).Body(func() {
							// Row 1: Flex grow/shrink/spacer + Alignment & Justify
							pairRow(
								func() {
									card(c, p, "Flex Grow, Shrink & Spacer", "Row with Flex(1)/Flex(2), Shrink(1), and Spacer", func() {
										ui.Row(c).W(ui.Fill).Gap(8).Cross(ui.AlignCenter).Body(func() {
											ui.Box(c).W(ui.Flex(1)).MinW(ui.Px(48)).Shrink(1).H(ui.Px(34)).Bg(p.accent).Radius(8).Center().TestID("flex-1").Body(func() {
												ui.Text(c, "Flex(1)").FontSize(11).Weight(600).Fg(p.white)
											})
											ui.Box(c).W(ui.Flex(2)).MinW(ui.Px(72)).Shrink(1).H(ui.Px(34)).Bg(p.accent2).Radius(8).Center().TestID("flex-2").Body(func() {
												ui.Text(c, "Flex(2)").FontSize(11).Weight(600).Fg(p.white)
											})
											ui.Box(c).W(ui.Px(64)).H(ui.Px(34)).Bg(p.warm).Radius(8).Center().Body(func() {
												ui.Text(c, "64dp").FontSize(11).Weight(600).Fg(p.white)
											})
										})
										ui.Row(c).W(ui.Fill).PadAll(8).Bg(p.surface).Radius(8).Cross(ui.AlignCenter).Body(func() {
											chip(c, "Start", p.accent.WithAlpha(0.18), p.accent)
											ui.Spacer(c)
											chip(c, "End via Spacer", p.accent2.WithAlpha(0.18), p.accent2)
										})
									})
								},
								func() {
									card(c, p, "Justify & Cross Alignment", "AlignSpaceBetween, AlignSpaceEvenly, AlignSelf", func() {
										ui.Row(c).W(ui.Fill).PadAll(8).Bg(p.surface).Radius(8).Justify(ui.AlignSpaceBetween).Cross(ui.AlignCenter).Body(func() {
											chip(c, "A", p.accent, p.white)
											chip(c, "B", p.accent2, p.white)
											chip(c, "C", p.warm, p.white)
										})
										ui.Row(c).W(ui.Fill).H(ui.Px(64)).PadAll(8).Bg(p.surface).Radius(8).Justify(ui.AlignSpaceEvenly).Cross(ui.AlignCenter).Body(func() {
											chip(c, "Start", p.accent.WithAlpha(0.22), p.fg).AlignSelf(ui.AlignStart)
											chip(c, "Center", p.accent2.WithAlpha(0.22), p.fg).AlignSelf(ui.AlignCenter)
											chip(c, "End", p.warm.WithAlpha(0.22), p.fg).AlignSelf(ui.AlignEnd)
										})
									})
								},
							)

							// Row 2: Wrap + ZStack & Min/Max constraints
							pairRow(
								func() {
									card(c, p, "Wrap Layout", "ui.Wrap reflows chips onto multiple lines", func() {
										tags := []string{"Row", "Col", "Wrap", "ZStack", "Spacer", "Flex", "Shrink", "MinW", "MaxW", "ClipRounded"}
										ui.Wrap(c).W(ui.Fill).RowColGap(8, 8).PadAll(8).Bg(p.surface).Radius(8).Body(func() {
											for i, t := range tags {
												bg := p.accent
												if i%3 == 1 {
													bg = p.accent2
												} else if i%3 == 2 {
													bg = p.warm
												}
												chip(c, t, bg.WithAlpha(0.20), p.fg)
											}
										})
									})
								},
								func() {
									card(c, p, "ZStack & Min/Max Constraints", "Layered badge via InsetTop/InsetRight + clamped box", func() {
										ui.ZStack(c).W(ui.Fill).H(ui.Px(88)).Bg(p.surface).Radius(10).PadAll(12).TestID("zstack-demo").Body(func() {
											ui.Box(c).W(ui.Pct(0.75)).MinW(ui.Px(120)).MaxW(ui.Px(260)).MinH(ui.Px(48)).MaxH(ui.Px(64)).
												Bg(p.card).Radius(8).Border(ui.Stroke(1, p.border)).Center().TestID("constrained-box").
												Body(func() {
													ui.Text(c, "MinW 120 · MaxW 260").FontSize(11).Weight(600).Fg(p.fg)
												})
											chip(c, "NEW", p.warm, p.white).InsetTop(8).InsetRight(8).TestID("zstack-badge")
										})
									})
								},
							)

							// Row 3: Gradients + Borders, Corners & Shadows
							pairRow(
								func() {
									card(c, p, "Gradients", "LinearGradient (135deg) & RadialGradient brushes", func() {
										ui.Row(c).W(ui.Fill).Gap(10).Body(func() {
											ui.Box(c).W(ui.Flex(1)).MinW(ui.Px(0)).Shrink(1).H(ui.Px(80)).Radius(12).
												BgBrush(ui.LinearGradient(135,
													ui.ColorStop(0, ui.Hex(0x6366F1)),
													ui.ColorStop(0.5, ui.Hex(0x06B6D4)),
													ui.ColorStop(1, ui.Hex(0x10B981)),
												)).Center().TestID("linear-gradient").
												Body(func() {
													ui.Text(c, "Linear 135°").FontSize(12).Weight(700).Fg(p.white)
												})
											ui.Box(c).W(ui.Flex(1)).MinW(ui.Px(0)).Shrink(1).H(ui.Px(80)).Radius(12).
												BgBrush(ui.RadialGradient(0.5, 0.5, 0.05, 0.65,
													ui.ColorStop(0, ui.Hex(0xFDE68A)),
													ui.ColorStop(0.55, ui.Hex(0xF59E0B)),
													ui.ColorStop(1, ui.Hex(0x7C2D12)),
												)).Center().TestID("radial-gradient").
												Body(func() {
													ui.Text(c, "Radial").FontSize(12).Weight(700).Fg(p.white)
												})
										})
									})
								},
								func() {
									card(c, p, "Borders, Corners & Shadows", "Solid, dashed, per-side, squircle, outer & inset shadow", func() {
										ui.Row(c).W(ui.Fill).Gap(10).Body(func() {
											ui.Box(c).W(ui.Flex(1)).MinW(ui.Px(0)).Shrink(1).H(ui.Px(80)).Bg(p.surface).
												Corners(20, 4, 20, 4).
												Border(ui.Border{Width: 2, Color: p.accent, Style: ui.BorderDashed}).
												Center().Body(func() {
												ui.Text(c, "Dashed").FontSize(11).Weight(600).Fg(p.fg)
											})
											ui.Box(c).W(ui.Flex(1)).MinW(ui.Px(0)).Shrink(1).H(ui.Px(80)).Bg(p.card).
												Radius(16).CornerStyle(ui.CornerContinuous).
												Border(ui.StrokeSides(2, 2, 2, 6, p.accent2)).
												Shadow(ui.Shadow{Color: p.accent2.WithAlpha(0.28), Blur: 14, OffsetY: 5}).
												Center().Body(func() {
												ui.Text(c, "Shadow").FontSize(11).Weight(600).Fg(p.fg)
											})
											ui.Box(c).W(ui.Flex(1)).MinW(ui.Px(0)).Shrink(1).H(ui.Px(80)).Bg(p.surface).
												Radius(12).
												Shadow(ui.Shadow{Color: ui.RGBA(0, 0, 0, 0.25), Blur: 10, Inset: true}).
												Border(ui.Border{Width: 2, Brush: ui.LinearGradient(90, ui.ColorStop(0, p.accent), ui.ColorStop(1, p.warm))}).
												Center().Body(func() {
												ui.Text(c, "Inset").FontSize(11).Weight(600).Fg(p.fg)
											})
										})
									})
								},
							)

							// Row 4: Clipping + Inner Scroll container
							pairRow(
								func() {
									card(c, p, "Clipping (Rect & Rounded)", ".Radius alone does not clip without .Clip(ui.ClipRounded)", func() {
										ui.Row(c).W(ui.Fill).Gap(10).Body(func() {
											ui.Box(c).W(ui.Flex(1)).MinW(ui.Px(0)).Shrink(1).H(ui.Px(90)).
												Bg(p.surface).Clip(ui.ClipRect).Border(ui.Stroke(1, p.border)).
												TestID("clip-rect").Body(func() {
												ui.Box(c).W(ui.Px(140)).H(ui.Px(60)).Pos(30, 38).Bg(p.accent).Radius(8).Center().Body(func() {
													ui.Text(c, "ClipRect").FontSize(11).Weight(600).Fg(p.white)
												})
											})
											ui.Box(c).W(ui.Flex(1)).MinW(ui.Px(0)).Shrink(1).H(ui.Px(90)).
												Bg(p.surface).Radius(24).Clip(ui.ClipRounded).Border(ui.Stroke(1, p.border)).
												TestID("clip-rounded").Body(func() {
												ui.Box(c).W(ui.Px(180)).H(ui.Px(44)).Pos(-10, -10).Bg(p.accent2)
												ui.Box(c).W(ui.Px(180)).H(ui.Px(44)).Pos(10, 58).Bg(p.warm)
												ui.Text(c, "ClipRounded").FontSize(11).Weight(700).Fg(p.fg).Pos(18, 36)
											})
										})
									})
								},
								func() {
									card(c, p, "Bounded Scroll Container", "Vertical Handle.Scroll with fixed-height items", func() {
										ui.Col(c).
											W(ui.Fill).
											H(ui.Px(130)).
											Bg(p.surface).
											Radius(10).
											Border(ui.Stroke(1, p.border)).
											Clip(ui.ClipRounded).
											Scroll(ui.ScrollOpts{State: m.ListScroll, Axes: ui.ScrollVertical}).
											PadAll(8).
											Gap(6).
											TestID("inner-scroll").
											Body(func() {
												for i := 1; i <= 12; i++ {
													ui.Row(c).W(ui.Fill).H(ui.Px(30)).PadXY(10, 0).Bg(p.card).Radius(6).
														Cross(ui.AlignCenter).TestID(fmt.Sprintf("scroll-row-%d", i)).
														Body(func() {
															ui.Text(c, fmt.Sprintf("Scrollable item #%d", i)).FontSize(12).Fg(p.fg)
															ui.Spacer(c)
															ui.Text(c, "30dp").FontSize(11).Fg(p.muted)
														})
												}
											})
									})
								},
							)
						})
					})
				})
		})
}
