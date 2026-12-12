package devtools

import (
	"fmt"
	"math"
	"strconv"
	"strings"

	"github.com/ekesti/etch/kit/edit"
	"github.com/ekesti/etch/internal/devhost/icon"
	"github.com/ekesti/etch/internal/rt/probe/ctl"
	"github.com/ekesti/etch/sys/input"
	"github.com/ekesti/etch/ui"
)

type scrubSyncMem struct {
	val     *ui.State[float64]
	lastExt float64
	inited  bool
}

func renderComputedSubTab(c *ui.Ctx, st *Store, node ui.DevNodeInfo) {
	nodeID := uint64(node.ID)
	nodePatch, hasPatch := st.OverrideForNode(nodeID)

	effPad := node.Pad
	if hasPatch && nodePatch.Pad != nil {
		effPad = *nodePatch.Pad
	}
	effW := node.Bounds.W
	if hasPatch && nodePatch.W != nil {
		effW = float64(*nodePatch.W)
	}
	effH := node.Bounds.H
	if hasPatch && nodePatch.H != nil {
		effH = float64(*nodePatch.H)
	}

	ui.Col(c).
		W(ui.Fill).
		H(ui.Hug).
		Gap(6).
		Align(ui.AlignCenter, ui.AlignStart).
		Body(func() {
			// Concentric 216x108 Box Model with 6 live scrubbable NumberInputs.
			ui.Col(c).
				Size(ui.Px(224), ui.Px(112)).
				PadXY(6, 4).
				Gap(2).
				Radius(4).
				Bg(ColEmeraldFill).
				Border(ui.Border{Width: 1, Color: ColEmerald.WithAlpha(0.55), Style: ui.BorderDashed}).
				Align(ui.AlignCenter, ui.AlignSpaceBetween).
				Body(func() {
					ui.Row(c).W(ui.Fill).H(ui.Px(18)).Align(ui.AlignSpaceBetween, ui.AlignCenter).Body(func() {
						ui.Text(c, "padding", StyleMonoSmall()).Fg(ColEmerald).NoWrap()
						renderInlineScrubToken(c, float64(effPad[0]), 32, ColEmerald, "Pad Top", "devtools-computed-pad-top", 0, 512, 1, 0, true, func(v float64) {
							pad := effPad
							pad[0] = float32(v)
							st.ApplyNodeOverride(ctl.NodeOverridePatch{NodeID: nodeID, Pad: &pad})
						})
						ui.Spacer(c).Size(ui.Px(40), ui.Px(12))
					})

					ui.Row(c).W(ui.Fill).H(ui.Flex(1)).Gap(4).Align(ui.AlignSpaceBetween, ui.AlignCenter).Body(func() {
						renderInlineScrubToken(c, float64(effPad[3]), 32, ColEmerald, "Pad Left", "devtools-computed-pad-left", 0, 512, 1, 0, true, func(v float64) {
							pad := effPad
							pad[3] = float32(v)
							st.ApplyNodeOverride(ctl.NodeOverridePatch{NodeID: nodeID, Pad: &pad})
						})

						ui.Row(c).
							W(ui.Flex(1)).
							H(ui.Fill).
							Gap(2).
							Radius(3).
							Bg(ColWell).
							Border(ui.Stroke(1, ColIce.WithAlpha(0.7))).
							Center().
							Body(func() {
								renderInlineScrubToken(c, effW, 42, ColIce, "Content Width", "devtools-computed-w", 0, 4096, 1, 0, false, func(v float64) {
									w := float32(v)
									st.ApplyNodeOverride(ctl.NodeOverridePatch{NodeID: nodeID, W: &w})
								})
								ui.Text(c, "×", StyleMonoSmall()).Fg(ColTextMuted).NoWrap()
								renderInlineScrubToken(c, effH, 42, ColIce, "Content Height", "devtools-computed-h", 0, 4096, 1, 0, false, func(v float64) {
									h := float32(v)
									st.ApplyNodeOverride(ctl.NodeOverridePatch{NodeID: nodeID, H: &h})
								})
							})

						renderInlineScrubToken(c, float64(effPad[1]), 32, ColEmerald, "Pad Right", "devtools-computed-pad-right", 0, 512, 1, 0, true, func(v float64) {
							pad := effPad
							pad[1] = float32(v)
							st.ApplyNodeOverride(ctl.NodeOverridePatch{NodeID: nodeID, Pad: &pad})
						})
					})

					ui.Row(c).W(ui.Fill).H(ui.Px(18)).Center().Body(func() {
						renderInlineScrubToken(c, float64(effPad[2]), 32, ColEmerald, "Pad Bottom", "devtools-computed-pad-bottom", 0, 512, 1, 0, true, func(v float64) {
							pad := effPad
							pad[2] = float32(v)
							st.ApplyNodeOverride(ctl.NodeOverridePatch{NodeID: nodeID, Pad: &pad})
						})
					})
				})

			ui.Col(c).
				W(ui.Fill).
				PadXY(8, 6).
				Gap(2).
				Radius(4).
				Bg(ColRuleBg).
				Border(ui.Stroke(1, ColHairline)).
				Body(func() {
					renderPropKV(c, "origin", fmt.Sprintf("(%.1f, %.1f)", node.Bounds.X, node.Bounds.Y), ColNum)
					renderPropKV(c, "screen", fmt.Sprintf("(%.1f, %.1f) %.1f×%.1f", node.ScreenBounds.X, node.ScreenBounds.Y, node.ScreenBounds.W, node.ScreenBounds.H), ColText)
					renderPropKV(c, "children", fmt.Sprintf("%d", node.ChildCount), ColNum)
					if node.FlexDir != "" || node.MainAlign != "" || node.CrossAlign != "" {
						alignStr := fmt.Sprintf("%s · %s · %s", nonEmptyOr(node.FlexDir, "none"), nonEmptyOr(node.MainAlign, "start"), nonEmptyOr(node.CrossAlign, "start"))
						ui.Key(c, "ct-align", func() {
							renderPropKV(c, "align", alignStr, ColAttr)
						})
					}
					if node.Kind == "Scroll" || node.ContentW > 0 || node.ContentH > 0 {
						ui.Key(c, "ct-scroll", func() {
							renderPropKV(c, "scroll", fmt.Sprintf("(%.0f, %.0f) / %.0f×%.0f", node.ScrollX, node.ScrollY, node.ContentW, node.ContentH), ColOrange)
						})
					}
					renderPropKV(c, "clip", nonEmptyOr(node.Clip, "none"), ColAmber)
					renderPropKV(c, "border", formatRadiiReadout(node.Border), ColTextMuted)
					renderPropKV(c, "radius", formatRadiiReadout(node.Radius), ColNum)
					if node.RoleName != "" || node.Label != "" {
						ui.Key(c, "ct-a11y", func() {
							renderPropKV(c, "a11y", fmt.Sprintf("%s · %q", nonEmptyOr(node.RoleName, fmt.Sprintf("role(%d)", node.Role)), nonEmptyOr(node.Label, node.Text)), ColIce)
						})
					}
				})
		})
}

func renderPropKV(c *ui.Ctx, key, val string, valCol ui.Color) {
	ui.Row(c).
		W(ui.Fill).
		H(ui.Px(16)).
		Gap(6).
		Cross(ui.AlignCenter).
		Body(func() {
			ui.RichText(c,
				ui.TextSpan{Text: key + ": ", Color: ColAttr},
				ui.TextSpan{Text: val + ";", Color: valCol},
			).TextStyle(StyleMonoSmall()).Ellipsis()
		})
}

func renderInlineScrubToken(
	c *ui.Ctx,
	extVal float64,
	width float32,
	accent ui.Color,
	label, testID string,
	minVal, maxVal, step float64,
	precision int,
	dashZero bool,
	onChange func(float64),
) ui.Handle {
	mem := ui.Use(c, func() *scrubSyncMem {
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

	opts := edit.NumberInputOpts{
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
		TextColor:        accent,
		Label:            label,
		TestID:           testID,
		OnChange: func(v float64) {
			mem.lastExt = v
			if onChange != nil {
				onChange(v)
			}
		},
	}
	if dashZero {
		opts.Format = func(v float64) string {
			if math.Abs(v) < 1e-6 {
				return "-"
			}
			return strconv.FormatFloat(v, 'f', precision, 64)
		}
		opts.Parse = func(s string) (float64, bool) {
			s = strings.TrimSpace(s)
			if s == "-" || s == "" {
				return 0, true
			}
			v, err := strconv.ParseFloat(s, 64)
			return v, err == nil
		}
	}

	return edit.NumberInput(c, mem.val, func(c *ui.Ctx, parts edit.NumberInputParts) {
		borderCol := ColHairline
		if parts.Scrubbing {
			borderCol = accent
		}
		parts.Root.
			Size(ui.Px(width), ui.Px(17)).
			Radius(2).
			Bg(ColWell.WithAlpha(0.7)).
			Border(ui.Stroke(1, borderCol)).
			Clip(ui.ClipRounded).
			Gap(1).
			PadXY(2, 0).
			Cross(ui.AlignCenter)

		parts.DecrementBtn.Collapsed()
		parts.IncrementBtn.Collapsed()

		parts.ScrubHandle.
			Size(ui.Px(6), ui.Px(14)).
			Cursor(input.CursorResizeEW).
			Center().
			Body(func() {
				ui.Box(c).Size(ui.Px(2), ui.Px(8)).Radius(1).Bg(accent.WithAlpha(0.5))
			})

		parts.Input.
			W(ui.Flex(1)).
			H(ui.Px(16)).
			Cross(ui.AlignCenter)
	}, opts)
}

func formatRadiiReadout(r [4]float32) string {
	if r[0] == r[1] && r[0] == r[2] && r[0] == r[3] {
		return fmt.Sprintf("%.0f", r[0])
	}
	return fmt.Sprintf("%.0f %.0f %.0f %.0f", r[0], r[1], r[2], r[3])
}

func nonEmptyOr(a, b string) string {
	if strings.TrimSpace(a) != "" {
		return a
	}
	return b
}

var _ = icon.Close
