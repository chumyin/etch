package devtools

import (
	"fmt"
	"math"

	"github.com/ekesti/etch/kit/edit"
	"github.com/ekesti/etch/internal/devhost/icon"
	"github.com/ekesti/etch/kit/pane"
	"github.com/ekesti/etch/sys/input"
	"github.com/ekesti/etch/ui"
)

func renderPixelSubView(c *ui.Ctx, st *Store, snap perfSnapshot) {
	scrollSt := ui.UseScrollState(c)
	px := snap.pixel

	xVal := ui.Use(c, func() *ui.State[float64] { return ui.NewState(float64(px.X)) })
	yVal := ui.Use(c, func() *ui.State[float64] { return ui.NewState(float64(px.Y)) })
	lastExtX := ui.Use(c, func() *ui.State[float64] { return ui.NewState(float64(px.X)) })
	lastExtY := ui.Use(c, func() *ui.State[float64] { return ui.NewState(float64(px.Y)) })
	if math.Abs(float64(px.X)-lastExtX.Peek()) > 0.05 {
		lastExtX.Set(float64(px.X))
		xVal.Set(float64(px.X))
	}
	if math.Abs(float64(px.Y)-lastExtY.Peek()) > 0.05 {
		lastExtY.Set(float64(px.Y))
		yVal.Set(float64(px.Y))
	}

	swatchCol := resolvePixelColor(px.Hex, px.RGBA)
	runQuery := func() {
		st.InspectPixelAt(float32(xVal.Peek()), float32(yVal.Peek()))
	}

	pane.ScrollArea(c, scrollSt, func(c *ui.Ctx) {
		ui.Col(c).W(ui.Fill).H(ui.Hug).PadAll(10).Gap(10).Body(func() {
			DevCard(c, "PIXEL X-RAY", icon.Crosshair, true, func() {
				Chip(c, fmt.Sprintf("(%.0f, %.0f)", px.X, px.Y), ColIce, ColWell)
			}, func() {
				ui.Row(c).W(ui.Fill).H(ui.Px(28)).Gap(6).Cross(ui.AlignCenter).Body(func() {
					ui.Text(c, "X:", StyleMonoSmall()).Fg(ColTextMuted).NoWrap()
					DevNumberInput(c, xVal, edit.NumberInputOpts{
						Min:              0,
						Max:              8192,
						HasMin:           true,
						HasMax:           true,
						Step:             1,
						Precision:        0,
						HasPrecision:     true,
						AllowScrub:       true,
						AllowWheel:       true,
						ScrubSensitivity: 2,
						Label:            "Pixel X coordinate",
						TestID:           "devtools-pixel-x",
					}, false, true).W(ui.Px(74))

					ui.Text(c, "Y:", StyleMonoSmall()).Fg(ColTextMuted).NoWrap()
					DevNumberInput(c, yVal, edit.NumberInputOpts{
						Min:              0,
						Max:              8192,
						HasMin:           true,
						HasMax:           true,
						Step:             1,
						Precision:        0,
						HasPrecision:     true,
						AllowScrub:       true,
						AllowWheel:       true,
						ScrubSensitivity: 2,
						Label:            "Pixel Y coordinate",
						TestID:           "devtools-pixel-y",
					}, false, true).W(ui.Px(74))

					DevButton(c, "Inspect", BtnPrimary, DevButtonOpts{
						Compact:   true,
						TestID:    "devtools-pixel-inspect-btn",
						AriaLabel: "Explain Pixel",
					}, runQuery)
				})

				HairlineH(c)

				ui.Row(c).W(ui.Fill).H(ui.Px(30)).Gap(8).Align(ui.AlignSpaceBetween, ui.AlignCenter).Body(func() {
					ui.Row(c).Gap(8).Cross(ui.AlignCenter).Shrink(1).Body(func() {
						ui.Box(c).Size(ui.Px(22), ui.Px(22)).Radius(4).Bg(swatchCol).Border(ui.Stroke(1, ColBorderHi))
						ui.Col(c).H(ui.Hug).Gap(1).Body(func() {
							ui.RichText(c,
								ui.TextSpan{Text: nonEmptyOr(px.Hex, "#00000000") + " ", Color: ColTextStrong},
								ui.TextSpan{Text: fmt.Sprintf("RGBA(%d,%d,%d,%d)", px.RGBA[0], px.RGBA[1], px.RGBA[2], px.RGBA[3]), Color: ColTextMuted},
							).TextStyle(StyleMonoSmall()).NoWrap()
							ui.Text(c, fmt.Sprintf("%d primitives · %d L2 hits", len(px.Primitives), len(px.L2HitIDs)), StyleMonoSmall()).Fg(ColTextDim).NoWrap()
						})
					})

					if len(px.L2HitIDs) > 0 {
						topID := px.L2HitIDs[len(px.L2HitIDs)-1]
						lbl := nonEmptyOr(px.L2TopTestID, fmt.Sprintf("Node #%d", topID))
						DevButton(c, fmt.Sprintf("#%d · %s →", topID, lbl), BtnToggle, DevButtonOpts{
							Compact:   true,
							Active:    true,
							Accent:    ColIce,
							Fill:      ColIceFill,
							TestID:    "perf-pixel-owner-l2",
							AriaLabel: "Inspect L2 Owner " + lbl,
						}, func() {
							st.JumpToElement(topID)
						})
					}
				})
			})

			DevCard(c, fmt.Sprintf("COVERING GPUSCENE ITEMS (%d)", len(px.Primitives)), icon.Layers, true, nil, func() {
				if len(px.Primitives) == 0 {
					if len(px.L2HitIDs) == 0 {
						ui.Text(c, "Enter DIP coordinates or Shift+Click with Picker to inspect pixel layers.", StyleMuted()).Fg(ColTextDim)
						return
					}
					byID := make(map[uint64]ui.DevNodeInfo, len(snap.nodes))
					for _, n := range snap.nodes {
						byID[uint64(n.ID)] = n
					}
					for i := len(px.L2HitIDs) - 1; i >= 0; i-- {
						id := px.L2HitIDs[i]
						nd, ok := byID[id]
						desc := fmt.Sprintf("Node #%d", id)
						if ok {
							desc = FormatNodeShort(nd)
						}
						ui.Key(c, i, func() {
							ui.Row(c).
								W(ui.Fill).
								H(ui.Px(22)).
								PadXY(6, 0).
								Gap(6).
								Radius(4).
								Bg(ColWell).
								Interactive(ui.Style{}.Bg(ColHover), ui.SpringSnappy()).
								Align(ui.AlignSpaceBetween, ui.AlignCenter).
								Cursor(input.CursorPointer).
								OnClick(func(*ui.InputEvent) { st.JumpToElement(id) }).
								Body(func() {
									ui.Text(c, desc, StyleMonoSmall()).Fg(ColTextStrong).Ellipsis()
									Chip(c, fmt.Sprintf("L2 #%d →", id), ColIce, ColIceFill)
								})
						})
					}
					return
				}

				for _, p := range px.Primitives {
					prim := p
					ui.Key(c, prim.Index, func() {
						ui.Row(c).
							W(ui.Fill).
							H(ui.Px(22)).
							PadXY(6, 0).
							Gap(6).
							Radius(4).
							Bg(ColWell).
							Interactive(ui.Style{}.Bg(ColHover), ui.SpringSnappy()).
							Cross(ui.AlignCenter).
							Cursor(input.CursorPointer).
							OnClick(func(*ui.InputEvent) {
								if prim.NodeID != 0 {
									st.JumpToElement(prim.NodeID)
								}
							}).
							Body(func() {
								ui.Text(c, fmt.Sprintf("#%d", prim.Index), StyleMonoSmall()).Fg(ColTextDim).NoWrap()
								Chip(c, prim.Kind, KindColor(prim.Kind), ColChrome)
								ui.Text(c, fmt.Sprintf("%.0fx%.0f@(%.0f,%.0f)", prim.Bounds.W, prim.Bounds.H, prim.Bounds.X, prim.Bounds.Y), StyleMonoSmall()).Fg(ColText).Ellipsis()
								ui.Spacer(c).W(ui.Flex(1)).H(ui.Px(1))
								ui.Text(c, fmt.Sprintf("xf:%d α%.2f", prim.Transform, prim.Opacity), StyleMonoSmall()).Fg(ColViolet).NoWrap()
								if prim.NodeID != 0 {
									Chip(c, fmt.Sprintf("#%d →", prim.NodeID), ColEmerald, ColEmeraldFill)
								}
							})
					})
				}
			})
		})
	}, pane.ScrollAreaOpts{
		Axes:          ui.ScrollVertical,
		ScrollbarSize: 7,
		Label:         "Pixel Inspector",
		TestID:        "perf-pixel-scroll",
		RenderVBar:    devScrollVBar,
	}).W(ui.Fill).H(ui.Flex(1)).MinH(ui.Px(0))
}

func resolvePixelColor(hex string, rgba [4]uint8) ui.Color {
	if col, ok := ui.ParseHexColor(hex); ok {
		return col
	}
	return ui.RGBA(
		float32(rgba[0])/255.0,
		float32(rgba[1])/255.0,
		float32(rgba[2])/255.0,
		float32(rgba[3])/255.0,
	)
}
