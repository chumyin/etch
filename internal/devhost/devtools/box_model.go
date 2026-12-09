package devtools

import (
	"fmt"
	"math"

	"github.com/ekesti/etch/kit/icon"
	"github.com/ekesti/etch/rt/probe/ctl"
	"github.com/ekesti/etch/ui"
)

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

	DevCard(c, "CONCENTRIC BOX MODEL", icon.LayoutGrid, true, nil, func() {
		ui.Col(c).W(ui.Fill).Align(ui.AlignCenter, ui.AlignStart).PadXY(0, 4).Body(func() {
			ui.Col(c).
				Size(ui.Px(228), ui.Px(114)).
				PadXY(8, 4).
				Gap(2).
				Radius(5).
				Bg(ColEmeraldFill).
				Border(ui.Border{Width: 1, Color: ColEmerald.WithAlpha(0.55), Style: ui.BorderDashed}).
				Align(ui.AlignCenter, ui.AlignSpaceBetween).
				Body(func() {
					ui.Row(c).W(ui.Fill).H(ui.Px(18)).Align(ui.AlignSpaceBetween, ui.AlignCenter).Body(func() {
						ui.Text(c, "padding", StyleMonoSmall()).Fg(ColEmerald).NoWrap()
						ui.Text(c, fmt.Sprintf("%.0f", effPad[0]), StyleMonoSmall()).Fg(ColEmerald).NoWrap()
						ui.Spacer(c).Size(ui.Px(36), ui.Px(1))
					})
					ui.Row(c).W(ui.Fill).H(ui.Flex(1)).Gap(6).Align(ui.AlignCenter, ui.AlignCenter).Body(func() {
						ui.Text(c, fmt.Sprintf("%.0f", effPad[3]), StyleMonoSmall()).Fg(ColEmerald).NoWrap()
						ui.Box(c).
							W(ui.Flex(1)).
							H(ui.Fill).
							Radius(4).
							Bg(ColChrome).
							Border(ui.Stroke(1, ColAmber.WithAlpha(0.65))).
							Center().
							Body(func() {
								ui.Text(c, fmt.Sprintf("%.0f × %.0f", effW, effH), StyleMono()).Fg(ColTextStrong).NoWrap()
							})
						ui.Text(c, fmt.Sprintf("%.0f", effPad[1]), StyleMonoSmall()).Fg(ColEmerald).NoWrap()
					})
					ui.Row(c).W(ui.Fill).H(ui.Px(18)).Align(ui.AlignCenter, ui.AlignCenter).Body(func() {
						ui.Text(c, fmt.Sprintf("%.0f", effPad[2]), StyleMonoSmall()).Fg(ColEmerald).NoWrap()
					})
				})
		})
	})

	DevCard(c, "LAYOUT & CONSTRAINTS", icon.Sliders, true, nil, func() {
		DevKVRow(c, "Screen Bounds", fmt.Sprintf("(%.1f, %.1f) %.1f×%.1f", node.ScreenBounds.X, node.ScreenBounds.Y, node.ScreenBounds.W, node.ScreenBounds.H), ColText)
		DevKVRow(c, "Flex / Align", fmt.Sprintf("%s · %s / %s", nonEmptyOr(node.FlexDir, "—"), nonEmptyOr(node.MainAlign, "—"), nonEmptyOr(node.CrossAlign, "—")), ColViolet)
		DevKVRow(c, "Gap / Clip", fmt.Sprintf("%.1f px · %s", node.Gap, nonEmptyOr(node.Clip, "none")), ColAmber)
		DevKVRow(c, "Border [T R B L]", fmt.Sprintf("[%.0f %.0f %.0f %.0f]", node.Border[0], node.Border[1], node.Border[2], node.Border[3]), ColTextMuted)
		DevKVRow(c, "Radius [TL TR BR BL]", fmt.Sprintf("[%.0f %.0f %.0f %.0f]", node.Radius[0], node.Radius[1], node.Radius[2], node.Radius[3]), ColTextMuted)
		if node.ContentW > 0 || node.ContentH > 0 {
			DevKVRow(c, "Scroll / Content", fmt.Sprintf("(%.0f, %.0f) in %.0f×%.0f", node.ScrollX, node.ScrollY, node.ContentW, node.ContentH), ColOrange)
		}
	})

	// Quick Pad stepper for live debugging without slider noise.
	DevCard(c, "QUICK PAD OVERRIDE", icon.Sliders, true, nil, func() {
		ui.Row(c).W(ui.Fill).Gap(6).Cross(ui.AlignCenter).Body(func() {
			for idx, lbl := range []string{"Top", "Right", "Bottom", "Left"} {
				side := idx
				ui.Key(c, side, func() {
					DevButton(c, fmt.Sprintf("%s %.0f", lbl, effPad[side]), BtnSecondary, DevButtonOpts{
						Compact:   true,
						AriaLabel: "Increment padding " + lbl,
					}, func() {
						pad := effPad
						pad[side] = float32(math.Min(float64(pad[side]+4), 128))
						st.ApplyNodeOverride(ctl.NodeOverridePatch{NodeID: nodeID, Pad: &pad})
					})
				})
			}
		})
	})
}
