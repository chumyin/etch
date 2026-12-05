package devtools

import (
	"fmt"
	"math"

	"github.com/ekesti/etch/kit/edit"
	"github.com/ekesti/etch/rt/probe/ctl"
	"github.com/ekesti/etch/ui"
)

type scrubSyncMem struct {
	val     *ui.State[float64]
	lastExt float64
	inited  bool
}

func renderBoxModelSection(c *ui.Ctx, st *Store, node ui.DevNodeInfo) {
	nodeID := uint64(node.ID)

	st.mu.RLock()
	activeOverrides := st.Overrides.Active
	st.mu.RUnlock()

	var nodePatch *ctl.NodeOverridePatch
	for i := range activeOverrides {
		if activeOverrides[i].NodeID == nodeID {
			p := activeOverrides[i]
			nodePatch = &p
			break
		}
	}

	ui.Col(c.KeyStr("box-model-card")).
		W(ui.Fill).
		Radius(6).
		Bg(ColChrome).
		Border(ui.Border{Width: 1, Color: ColHairline}).
		Clip(ui.ClipRect).
		Body(func() {
			posText := fmt.Sprintf("(%.0f, %.0f) · %d children", node.Bounds.X, node.Bounds.Y, node.ChildCount)
			SectionHeader(c.KeyStr("bm-hdr"), "BOX MODEL & LAYOUT", func() {
				ui.Text(c, posText, StyleMonoSmall()).Fg(ColTextDim).NoWrap(true)
			})
			HairlineH(c.KeyStr("bm-sep"))

			ui.Col(c.KeyStr("bm-body")).
				W(ui.Fill).
				Pad(ui.PadAll(8)).
				Gap(8).
				Body(func() {
					// Visual concentric Chrome-DevTools Padding -> Content box model.
					ui.Col(c.KeyStr("bm-padding-box")).
						W(ui.Fill).
						Pad(ui.PadTRBL(6, 8, 6, 8)).
						Gap(6).
						Radius(6).
						Bg(ColEmeraldFill).
						Border(ui.Border{Width: 1, Color: ColEmerald.WithAlpha(0.55), Style: ui.BorderDashed}).
						Align(ui.AlignStart, ui.AlignCenter).
						Body(func() {
							// Top padding edge.
							ui.Row(c.KeyStr("bm-pad-top-row")).
								W(ui.Fill).
								Align(ui.AlignSpaceBetween, ui.AlignCenter).
								Body(func() {
									ui.Text(c, "padding", StyleMonoSmall()).Fg(ColEmerald).NoWrap(true)
									renderScrubChip(c.KeyStr("pad-top"), float64(node.Pad[0]), 54, ColEmerald, "Pad Top", "devtools-pad-top", 0, 512, 1, 0, func(v float64) {
										pad := node.Pad
										pad[0] = float32(v)
										_ = st.ApplyNodeOverride(ctl.NodeOverridePatch{NodeID: nodeID, Pad: &pad})
									})
									ui.Box(c.KeyStr("pad-top-bal")).Size(ui.Px(40), ui.Px(14))
								})

							// Middle row: Left padding | Content core (W × H) | Right padding.
							ui.Row(c.KeyStr("bm-mid-row")).
								W(ui.Fill).
								Gap(6).
								Align(ui.AlignSpaceBetween, ui.AlignCenter).
								Body(func() {
									renderScrubChip(c.KeyStr("pad-left"), float64(node.Pad[3]), 48, ColEmerald, "Pad Left", "devtools-pad-left", 0, 512, 1, 0, func(v float64) {
										pad := node.Pad
										pad[3] = float32(v)
										_ = st.ApplyNodeOverride(ctl.NodeOverridePatch{NodeID: nodeID, Pad: &pad})
									})

									// Inner Optical-Ice Content Core.
									ui.Col(c.KeyStr("bm-content-core")).
										W(ui.Flex(1)).
										Pad(ui.PadTRBL(8, 6, 8, 6)).
										Gap(4).
										Radius(4).
										Bg(ColWell).
										Border(ui.Border{Width: 1, Color: ColIce.WithAlpha(0.7)}).
										Align(ui.AlignCenter, ui.AlignCenter).
										Body(func() {
											ui.Text(c, "content", StyleMonoSmall()).Fg(ColIce).NoWrap(true)
											ui.Row(c.KeyStr("bm-wh-row")).
												Gap(4).
												Align(ui.AlignCenter, ui.AlignCenter).
												Body(func() {
													renderScrubChip(c.KeyStr("box-w"), node.Bounds.W, 56, ColIce, "Content Width", "devtools-box-w", 0, 4096, 1, 0, func(v float64) {
														w := float32(v)
														_ = st.ApplyNodeOverride(ctl.NodeOverridePatch{NodeID: nodeID, W: &w})
													})
													ui.Text(c, "×", StyleMonoSmall()).Fg(ColTextMuted).NoWrap(true)
													renderScrubChip(c.KeyStr("box-h"), node.Bounds.H, 56, ColIce, "Content Height", "devtools-box-h", 0, 4096, 1, 0, func(v float64) {
														h := float32(v)
														_ = st.ApplyNodeOverride(ctl.NodeOverridePatch{NodeID: nodeID, H: &h})
													})
												})
										})

									renderScrubChip(c.KeyStr("pad-right"), float64(node.Pad[1]), 48, ColEmerald, "Pad Right", "devtools-pad-right", 0, 512, 1, 0, func(v float64) {
										pad := node.Pad
										pad[1] = float32(v)
										_ = st.ApplyNodeOverride(ctl.NodeOverridePatch{NodeID: nodeID, Pad: &pad})
									})
								})

							// Bottom padding edge.
							ui.Row(c.KeyStr("bm-pad-bot-row")).
								W(ui.Fill).
								Align(ui.AlignCenter, ui.AlignCenter).
								Body(func() {
									renderScrubChip(c.KeyStr("pad-bottom"), float64(node.Pad[2]), 54, ColEmerald, "Pad Bottom", "devtools-pad-bottom", 0, 512, 1, 0, func(v float64) {
										pad := node.Pad
										pad[2] = float32(v)
										_ = st.ApplyNodeOverride(ctl.NodeOverridePatch{NodeID: nodeID, Pad: &pad})
									})
								})
						})

					// Flex / Layout Visual Badges.
					if node.FlexDir != "" || node.MainAlign != "" || node.CrossAlign != "" || node.Gap != 0 {
						ui.Row(c.KeyStr("flex-strip")).
							W(ui.Fill).
							Gap(6).
							Align(ui.AlignStart, ui.AlignCenter).
							Body(func() {
								if node.FlexDir != "" {
									Chip(c.KeyStr("flex-dir"), flexDirLabel(node.FlexDir), ColViolet, ColVioletFill)
								}
								if node.MainAlign != "" {
									Chip(c.KeyStr("main-align"), "M:"+alignGlyph(node.MainAlign)+" "+node.MainAlign, ColText, ColWell)
								}
								if node.CrossAlign != "" {
									Chip(c.KeyStr("cross-align"), "C:"+alignGlyph(node.CrossAlign)+" "+node.CrossAlign, ColTextMuted, ColWell)
								}
								ui.Row(c.KeyStr("gap-wrap")).Gap(4).Align(ui.AlignStart, ui.AlignCenter).Body(func() {
									ui.Text(c, "Gap", StyleMonoSmall()).Fg(ColViolet).NoWrap(true)
									renderScrubChip(c.KeyStr("flex-gap"), float64(node.Gap), 50, ColViolet, "Flex Gap", "devtools-box-gap", 0, 256, 1, 0, func(v float64) {
										g := float32(v)
										_ = st.ApplyNodeOverride(ctl.NodeOverridePatch{NodeID: nodeID, Gap: &g})
									})
								})
							})
					}

					// Clip, Radius 4-corner, Scroll viewport, and Opacity bar.
					effOpacity := effectiveNodeOpacity(node, nodePatch)
					ui.Row(c.KeyStr("traits-strip")).
						W(ui.Fill).
						Gap(6).
						Align(ui.AlignSpaceBetween, ui.AlignCenter).
						Body(func() {
							ui.Row(c.KeyStr("traits-l")).Gap(6).Align(ui.AlignStart, ui.AlignCenter).Shrink(1).Body(func() {
								clipText := "clip:none"
								clipFg, clipBg := ColTextDim, ColWell
								if node.Clip != "" {
									clipText = "clip:" + node.Clip
									clipFg, clipBg = ColAmber, ColAmberFill
								}
								Chip(c.KeyStr("clip-chip"), clipText, clipFg, clipBg)
								Chip(c.KeyStr("rad-chip"), formatRadiiReadout(node.Radius), ColIce, ColWell)

								if node.Kind == "Scroll" || node.ContentW > 0 || node.ContentH > 0 {
									scrTxt := fmt.Sprintf("scroll (%.0f,%.0f)/%.0f×%.0f", node.ScrollX, node.ScrollY, node.ContentW, node.ContentH)
									Chip(c.KeyStr("scr-chip"), scrTxt, ColOrange, ColAmberFill)
								}
							})

							// Opacity bar meter.
							ui.Row(c.KeyStr("op-meter")).
								Gap(5).
								Align(ui.AlignEnd, ui.AlignCenter).
								Body(func() {
									ui.Text(c, fmt.Sprintf("α %.2f", effOpacity), StyleMonoSmall()).Fg(ColTextMuted).NoWrap(true)
									barW := float32(44)
									fillW := max(barW*effOpacity, 2)
									if effOpacity <= 0 {
										fillW = 0
									}
									ui.Box(c.KeyStr("op-track")).
										Size(ui.Px(barW), ui.Px(6)).
										Radius(3).
										Bg(ColWell).
										Border(ui.Border{Width: 1, Color: ColHairline}).
										Body(func() {
											if fillW > 0 {
												ui.Box(c.KeyStr("op-fill")).
													Size(ui.Px(fillW), ui.Fill).
													Radius(3).
													Bg(ColIce)
											}
										})
								})
						})

					// Accessibility preview card.
					renderA11yPreviewCard(c, node)
				})
		})
}

func renderA11yPreviewCard(c *ui.Ctx, node ui.DevNodeInfo) {
	role := node.Role
	if role == "" {
		role = "—"
	}
	label := node.Label
	if label == "" {
		label = node.Text
	}
	if label == "" {
		label = "—"
	}

	ui.Row(c.KeyStr("a11y-card")).
		W(ui.Fill).
		Pad(ui.PadTRBL(6, 8, 6, 8)).
		Gap(8).
		Radius(5).
		Bg(ColWell).
		Border(ui.Border{Width: 1, Color: ColHairline}).
		Align(ui.AlignSpaceBetween, ui.AlignCenter).
		Body(func() {
			ui.Row(c.KeyStr("a11y-meta")).Gap(6).Align(ui.AlignStart, ui.AlignCenter).Shrink(1).Body(func() {
				ui.Text(c, "A11Y", StyleSection()).Fg(ColTextDim).NoWrap(true)
				Chip(c.KeyStr("a11y-role"), role, ColIce, ColIceSoft)
				ui.Text(c, label, StyleMonoSmall()).
					Fg(ColText).
					MaxLines(1).
					Truncate(ui.TruncateEnd).
					NoWrap(true).
					Shrink(1)
			})
			ui.Row(c.KeyStr("a11y-states")).Gap(4).Align(ui.AlignEnd, ui.AlignCenter).Body(func() {
				if node.Focused {
					Chip(c.KeyStr("st-foc"), "focused", ColIce, ColIceFill)
				}
				if node.Hovered {
					Chip(c.KeyStr("st-hov"), "hovered", ColViolet, ColVioletFill)
				}
				if node.Pressed {
					Chip(c.KeyStr("st-prs"), "pressed", ColAmber, ColAmberFill)
				}
				if node.Visible {
					Chip(c.KeyStr("st-vis"), "visible", ColEmerald, ColEmeraldFill)
				} else {
					Chip(c.KeyStr("st-hid"), "hidden", ColCoral, ColCoralFill)
				}
			})
		})
}

func renderScrubChip(
	c *ui.Ctx,
	extVal float64,
	width float32,
	accent ui.Color,
	label, testID string,
	minVal, maxVal, step float64,
	precision int,
	onChange func(float64),
) ui.Handle {
	mem := ui.Use(c.KeyStr("mem"), func() *scrubSyncMem {
		return &scrubSyncMem{
			val:     ui.NewState(extVal),
			lastExt: extVal,
			inited:  true,
		}
	})
	if !mem.inited || math.Abs(extVal-mem.lastExt) > 1e-4 {
		mem.lastExt = extVal
		mem.inited = true
		mem.val.Set(extVal)
	}

	return edit.NumberInput(c.KeyStr("num"), mem.val, func(c *ui.Ctx, parts edit.NumberInputParts) {
		borderCol := ColHairline
		if parts.Scrubbing {
			borderCol = accent
		}
		parts.Root.
			Size(ui.Px(width), ui.Px(20)).
			Radius(4).
			Bg(ColPlate).
			Border(ui.Border{Width: 1, Color: borderCol}).
			Gap(2).
			Pad(ui.PadTRBL(0, 3, 0, 3)).
			Align(ui.AlignStart, ui.AlignCenter)

		parts.DecrementBtn.Collapsed()
		parts.IncrementBtn.Collapsed()

		parts.ScrubHandle.
			Size(ui.Px(11), ui.Px(16)).
			Align(ui.AlignCenter, ui.AlignCenter).
			Body(func() {
				ui.Text(c, "↔", StyleMonoSmall()).Fg(accent).NoWrap(true)
			})

		parts.Input.
			W(ui.Flex(1)).
			H(ui.Px(18)).
			Align(ui.AlignStart, ui.AlignCenter)
	}, edit.NumberInputOpts{
		Min:              minVal,
		Max:              maxVal,
		HasMin:           true,
		HasMax:           maxVal > minVal,
		Step:             step,
		LargeStep:        step * 10,
		Precision:        precision,
		HasPrecision:     true,
		AllowWheel:       true,
		AllowScrub:       true,
		ScrubSensitivity: 3,
		Style:            StyleMonoSmall(),
		TextColor:        &accent,
		Label:            label,
		TestID:           testID,
		OnChange: func(v float64) {
			mem.lastExt = v
			if onChange != nil {
				onChange(v)
			}
		},
	})
}

func flexDirLabel(dir string) string {
	switch dir {
	case "row":
		return "Row →"
	case "col":
		return "Col ↓"
	case "stack":
		return "Stack ⧉"
	default:
		return dir
	}
}

func alignGlyph(a string) string {
	switch a {
	case "start":
		return "⊢"
	case "center":
		return "⫼"
	case "end":
		return "⊣"
	case "stretch":
		return "⇕"
	case "baseline":
		return "⎁"
	case "space-between":
		return "⇄"
	case "space-around":
		return "⋯"
	case "space-evenly":
		return "⋮"
	default:
		return "•"
	}
}

func formatRadiiReadout(r [4]float32) string {
	if r[0] == r[1] && r[0] == r[2] && r[0] == r[3] {
		return fmt.Sprintf("R:%.0f", r[0])
	}
	return fmt.Sprintf("R:%.0f/%.0f/%.0f/%.0f", r[0], r[1], r[2], r[3])
}

func effectiveNodeOpacity(node ui.DevNodeInfo, patch *ctl.NodeOverridePatch) float32 {
	if patch != nil && patch.Opacity != nil {
		return *patch.Opacity
	}
	if node.Opacity > 0 {
		return node.Opacity
	}
	return 1
}
