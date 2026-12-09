package devtools

import (
	"fmt"
	"strconv"
	"strings"

	"github.com/ekesti/etch/kit/icon"
	"github.com/ekesti/etch/kit/pane"
	"github.com/ekesti/etch/sys/input"
	"github.com/ekesti/etch/ui"
)

func init() {
	renderPixelSubViewFn = renderPixelSubView
}

func renderPixelSubView(c *ui.Ctx, st *Store, snap perfSnapshot) {
	scrollSt := ui.UseScrollState(c)
	xText := ui.UseState(c, fmt.Sprintf("%.0f", snap.pixel.X))
	yText := ui.UseState(c, fmt.Sprintf("%.0f", snap.pixel.Y))

	px := snap.pixel
	swatchCol := ui.RGBA(float32(px.RGBA[0])/255, float32(px.RGBA[1])/255, float32(px.RGBA[2])/255, max(float32(px.RGBA[3])/255, 1))

	runQuery := func() {
		xv, errX := strconv.ParseFloat(strings.TrimSpace(xText.Peek()), 32)
		yv, errY := strconv.ParseFloat(strings.TrimSpace(yText.Peek()), 32)
		if errX == nil && errY == nil {
			st.InspectPixelAt(float32(xv), float32(yv))
		}
	}

	pane.ScrollArea(c, scrollSt, func(c *ui.Ctx) {
		ui.Col(c).W(ui.Fill).H(ui.Hug).PadAll(10).Gap(10).Body(func() {
			DevCard(c, "PIXEL INSPECTOR", icon.Crosshair, true, nil, func() {
				ui.Row(c).W(ui.Fill).H(ui.Px(28)).Gap(6).Cross(ui.AlignCenter).Body(func() {
					ui.Text(c, "X:", StyleMonoSmall()).Fg(ColTextMuted).NoWrap()
					DevTextInput(c, xText, "X DIP", "Pixel X coordinate", "devtools-pixel-x", func(string) { runQuery() }).W(ui.Px(72))
					ui.Text(c, "Y:", StyleMonoSmall()).Fg(ColTextMuted).NoWrap()
					DevTextInput(c, yText, "Y DIP", "Pixel Y coordinate", "devtools-pixel-y", func(string) { runQuery() }).W(ui.Px(72))
					DevButton(c, "Inspect", BtnPrimary, DevButtonOpts{
						Compact:   true,
						TestID:    "devtools-pixel-inspect-btn",
						AriaLabel: "Explain Pixel",
					}, runQuery)
				})

				HairlineH(c)

				ui.Row(c).W(ui.Fill).H(ui.Px(28)).Gap(8).Cross(ui.AlignCenter).Body(func() {
					ui.Box(c).Size(ui.Px(20), ui.Px(20)).Radius(4).Bg(swatchCol).Border(ui.Stroke(1, ColBorder))
					ui.Text(c, nonEmptyOr(px.Hex, "#00000000"), StyleMono()).Fg(ColTextStrong).NoWrap()
					ui.Text(c, fmt.Sprintf("rgba(%d, %d, %d, %d)", px.RGBA[0], px.RGBA[1], px.RGBA[2], px.RGBA[3]), StyleMonoSmall()).Fg(ColTextMuted).Ellipsis()
				})
				if px.L2TopTestID != "" || len(px.L2HitIDs) > 0 {
					DevKVRow(c, "L2 Top Hit", fmt.Sprintf("nodes=%v  test_id=%s", px.L2HitIDs, nonEmptyOr(px.L2TopTestID, "—")), ColIce)
				}
			})

			DevCard(c, fmt.Sprintf("COVERING GPUSCENE ITEMS (%d)", len(px.Primitives)), icon.Layers, true, nil, func() {
				if len(px.Primitives) == 0 {
					ui.Text(c, "Enter DIP coordinates or click with Picker to inspect rasterized items.", StyleMuted()).Fg(ColTextDim)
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
							Cross(ui.AlignCenter).
							Cursor(input.CursorPointer).
							OnClick(func(*ui.InputEvent) {
								if prim.NodeID != 0 {
									st.HighlightNode(prim.NodeID)
									st.JumpTo(TabElements, "", fmt.Sprintf("Node #%d", prim.NodeID), "Pixel")
								}
							}).
							Body(func() {
								ui.Text(c, fmt.Sprintf("#%d", prim.Index), StyleMonoSmall()).Fg(ColTextDim).NoWrap()
								Chip(c, prim.Kind, ColIce, ColIceFill)
								ui.Text(c, fmt.Sprintf("%.0fx%.0f@(%.0f,%.0f)", prim.Bounds.W, prim.Bounds.H, prim.Bounds.X, prim.Bounds.Y), StyleMonoSmall()).Fg(ColText).Ellipsis()
								ui.Spacer(c).W(ui.Flex(1)).H(ui.Px(1))
								ui.Text(c, fmt.Sprintf("xf:%d a=%.2f", prim.Transform, prim.Opacity), StyleMonoSmall()).Fg(ColViolet).NoWrap()
								if prim.NodeID != 0 {
									ui.Text(c, fmt.Sprintf("#%d", prim.NodeID), StyleMonoSmall()).Fg(ColEmerald).NoWrap()
								}
							})
					})
				}
			})
		})
	}).Fill()
}
