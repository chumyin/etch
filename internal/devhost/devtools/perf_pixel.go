package devtools

import (
	"fmt"
	"strconv"
	"time"

	"github.com/ekesti/etch/kit/control"
	"github.com/ekesti/etch/rt/probe"
	"github.com/ekesti/etch/rt/probe/ctl"
	"github.com/ekesti/etch/ui"
)

// -----------------------------------------------------------------------------
// Sub-view 3: Pixel X-Ray
// -----------------------------------------------------------------------------

func renderPixelXRaySubView(c *ui.Ctx, st *Store, snap perfSnapshot) {
	px := snap.pixel
	ui.Row(c.KeyStr("px-bar")).W(ui.Fill).H(ui.Hug).
		Bg(ColChrome).
		Pad(ui.PadXY(8, 5)).
		Gap(6).
		Align(ui.AlignSpaceBetween, ui.AlignCenter).
		Body(func() {
			ui.Row(c.KeyStr("left")).H(ui.Hug).Gap(6).Shrink(1).MinW(ui.Px(0)).
				Align(ui.AlignStart, ui.AlignCenter).
				Body(func() {
					Chip(c, fmt.Sprintf("(%d, %d)", px.X, px.Y), ColIce, ColWell)
					ui.Text(c, "Shift+Click live canvas to inspect pixel", StyleMonoSmall()).
						Fg(ColTextMuted).NoWrap(true).Truncate(ui.TruncateEnd).Shrink(1).MinW(ui.Px(0))
				})

			renderActionPill(c.KeyStr("requery"), "Re-query", ColTextMuted, ColWell, ColBorder,
				"Re-query Pixel", "perf-pixel-requery", func() {
					_ = st.JumpToPixel(px.X, px.Y)
				})
		})
	HairlineH(c.KeyStr("px-bar-sep"))

	if px.Hex == "" && len(px.Primitives) == 0 && len(px.L2HitIDs) == 0 {
		ui.Row(c.KeyStr("px-empty")).W(ui.Fill).H(ui.Hug).Bg(ColPlate).Pad(ui.PadXY(8, 10)).Body(func() {
			ui.Text(c, "No pixel inspected yet — Shift+Click live canvas or click Re-query.", StyleMonoSmall()).
				Fg(ColTextDim).Shrink(1).MinW(ui.Px(0))
		})
		return
	}

	swatch := resolvePixelColor(px.Hex, px.RGBA)
	hexLabel := px.Hex
	if hexLabel == "" {
		hexLabel = fmt.Sprintf("#%02X%02X%02X%02X", px.RGBA[0], px.RGBA[1], px.RGBA[2], px.RGBA[3])
	}

	ui.Wrap(c.KeyStr("pixel-head")).W(ui.Fill).H(ui.Hug).
		Bg(ColPlate).
		Pad(ui.PadXY(8, 6)).
		Gap(8).
		Align(ui.AlignSpaceBetween, ui.AlignCenter).
		Body(func() {
			ui.Row(c.KeyStr("left")).H(ui.Hug).Gap(8).Align(ui.AlignStart, ui.AlignCenter).Body(func() {
				ui.Box(c.KeyStr("swatch")).Size(ui.Px(26), ui.Px(26)).
					Radius(4).
					Bg(swatch).
					Border(ui.Border{Width: 1, Color: ColBorderHi})
				ui.Col(c.KeyStr("info")).H(ui.Hug).Gap(2).Body(func() {
					ui.RichText(c.KeyStr("hex"),
						ui.TextSpan{Text: hexLabel + " ", Color: ColText},
						ui.TextSpan{Text: fmt.Sprintf("RGBA(%d,%d,%d,%d)", px.RGBA[0], px.RGBA[1], px.RGBA[2], px.RGBA[3]), Color: ColTextMuted},
					).TextStyle(StyleMonoSmall()).NoWrap(true)
					ui.Text(c, fmt.Sprintf("%d primitives · %d L2 hits", len(px.Primitives), len(px.L2HitIDs)), StyleMonoSmall()).
						Fg(ColTextDim).NoWrap(true)
				})
			})

			if len(px.L2HitIDs) > 0 {
				topID := px.L2HitIDs[len(px.L2HitIDs)-1]
				ownerLabel := formatL2OwnerLabel(px, topID)
				renderActionPill(c.KeyStr("owner-l2"), "Node #"+strconv.FormatUint(topID, 10)+" · "+ownerLabel+" →", ColIce, ColIceFill, ColIce,
					"Inspect L2 Owner "+ownerLabel, "perf-pixel-owner-l2", func() {
						jumpToElementNode(st, topID)
					})
			}
		})
	HairlineH(c.KeyStr("px-head-sep"))

	if len(px.Primitives) == 0 {
		if len(px.L2HitIDs) > 0 {
			renderPixelL2FallbackRows(c, st, snap.nodes, px.L2HitIDs)
		}
		return
	}

	ui.Col(c.KeyStr("stack")).W(ui.Fill).H(ui.Hug).Bg(ColPlate).Body(func() {
		for i, hit := range px.Primitives {
			batchIdx := findBatchForPrim(snap.activeCap.Batches, hit.Index)
			ownerID := resolvePixelOwnerNode(st, snap.nodes, px.L2HitIDs, hit.LayerID)
			renderPixelPrimRow(c.KeyInt(i), st, i, hit, batchIdx, ownerID)
			if i+1 < len(px.Primitives) {
				HairlineH(c.KeyStr("sep-" + strconv.Itoa(i)))
			}
		}
	})
}

func renderPixelL2FallbackRows(c *ui.Ctx, st *Store, nodes []ui.DevNodeInfo, hitIDs []uint64) {
	byID := make(map[uint64]ui.DevNodeInfo, len(nodes))
	for _, n := range nodes {
		byID[uint64(n.ID)] = n
	}
	ui.Col(c.KeyStr("l2-stack")).W(ui.Fill).H(ui.Hug).Bg(ColPlate).Body(func() {
		for i := len(hitIDs) - 1; i >= 0; i-- {
			id := hitIDs[i]
			n, ok := byID[id]
			label := fmt.Sprintf("Node #%d", id)
			if ok && n.TestID != "" {
				label = fmt.Sprintf("%s #%d", n.Kind, id)
			}
			ui.Row(c.KeyInt(i)).W(ui.Fill).H(ui.Hug).
				Pad(ui.PadXY(8, 5)).
				Gap(6).
				Align(ui.AlignSpaceBetween, ui.AlignCenter).
				Body(func() {
					ui.Text(c, label, StyleMonoSmall()).Fg(ColText).NoWrap(true).Truncate(ui.TruncateEnd).Shrink(1).MinW(ui.Px(0))
					renderActionPill(c.KeyStr("jump"), fmt.Sprintf("Node #%d →", id), ColIce, ColIceFill, ColIce,
						fmt.Sprintf("Jump to Node %d", id), fmt.Sprintf("perf-pixel-l2-%d", id), func() {
							jumpToElementNode(st, id)
						})
				})
			if i > 0 {
				HairlineH(c.KeyStr("sep-" + strconv.Itoa(i)))
			}
		}
	})
}

func renderPixelPrimRow(c *ui.Ctx, st *Store, idx int, hit ctl.PixelPrimHit, batchIdx int, ownerID uint64) {
	primCol, ok := ui.ParseHexColor(hit.ColorHex)
	if !ok {
		primCol = ColTrackBg
	}
	batchSpan := ""
	if batchIdx >= 0 {
		batchSpan = fmt.Sprintf(" · B%d", batchIdx)
	}
	flagsSpan := ""
	if hit.EarlyZ {
		flagsSpan += " · EarlyZ"
	}
	if hit.Clipped {
		flagsSpan += " · Clipped"
	}

	ui.Row(c).W(ui.Fill).H(ui.Hug).
		Bg(ColPlate).
		HoverBg(ColHover).
		Pad(ui.PadXY(8, 5)).
		Align(ui.AlignSpaceBetween, ui.AlignCenter).
		Gap(6).
		Body(func() {
			ui.Row(c.KeyStr("left")).H(ui.Hug).Gap(6).Shrink(1).MinW(ui.Px(0)).
				Align(ui.AlignStart, ui.AlignCenter).
				Body(func() {
					ui.Box(c.KeyStr("swatch")).Size(ui.Px(14), ui.Px(14)).
						Radius(3).
						Bg(primCol).
						Border(ui.Border{Width: 1, Color: ColBorder}).
						Shrink(0)

					ui.RichText(c.KeyStr("desc"),
						ui.TextSpan{Text: fmt.Sprintf("#%d ", hit.Index), Color: ColTextMuted},
						ui.TextSpan{Text: hit.Kind, Color: KindColor(hit.Kind)},
						ui.TextSpan{Text: batchSpan, Color: ColBlue},
						ui.TextSpan{Text: fmt.Sprintf(" · %.0fx%.0f @(%.0f,%.0f) · α%.2f", hit.Bounds.W, hit.Bounds.H, hit.Bounds.X, hit.Bounds.Y, hit.Opacity), Color: ColTextDim},
						ui.TextSpan{Text: flagsSpan, Color: ColEmerald},
					).TextStyle(StyleMonoSmall()).NoWrap(true).Truncate(ui.TruncateEnd).Shrink(1).MinW(ui.Px(0))
				})

			ui.Row(c.KeyStr("actions")).H(ui.Hug).Gap(4).Shrink(0).Align(ui.AlignEnd, ui.AlignCenter).Body(func() {
				renderActionPill(c.KeyStr("layer"), fmt.Sprintf("L%d", hit.LayerID), ColOrange, ColWell, ColOrange,
					fmt.Sprintf("Jump to Layer %d", hit.LayerID),
					fmt.Sprintf("perf-pixel-layer-%d-%d", idx, hit.LayerID),
					func() {
						st.JumpToLayer(hit.LayerID)
					})
				if ownerID != 0 {
					renderActionPill(c.KeyStr("node"), fmt.Sprintf("Node #%d →", ownerID), ColIce, ColIceFill, ColIce,
						fmt.Sprintf("Jump to Node #%d", ownerID),
						fmt.Sprintf("perf-pixel-node-%d-%d", idx, ownerID),
						func() {
							jumpToElementNode(st, ownerID)
						})
				}
			})
		})
}

func findBatchForPrim(batches []ctl.BatchSummary, primIdx int) int {
	if primIdx < 0 || len(batches) == 0 {
		return -1
	}
	cursor := 0
	for _, b := range batches {
		if primIdx >= cursor && primIdx < cursor+b.PrimCount {
			return b.Index
		}
		cursor += b.PrimCount
	}
	return -1
}

func resolvePixelOwnerNode(st *Store, nodes []ui.DevNodeInfo, l2Hits []uint64, layerID uint32) uint64 {
	byID := make(map[uint64]ui.DevNodeInfo, len(nodes))
	for _, n := range nodes {
		byID[uint64(n.ID)] = n
	}
	// Prefer the topmost L2 hit whose LayerID matches the primitive's layer.
	for i := len(l2Hits) - 1; i >= 0; i-- {
		id := l2Hits[i]
		if n, ok := byID[id]; ok && n.LayerID == layerID {
			return id
		}
	}
	if id, ok := st.FindNodeForLayer(layerID); ok {
		return id
	}
	if len(l2Hits) > 0 {
		return l2Hits[len(l2Hits)-1]
	}
	return 0
}

func jumpToElementNode(st *Store, nodeID uint64) {
	if st == nil || nodeID == 0 {
		return
	}
	st.JumpToElement(nodeID)
}

// -----------------------------------------------------------------------------
// Shared Compact Helpers
// -----------------------------------------------------------------------------

func renderMonoKV(c *ui.Ctx, label, val string, valCol ui.Color) {
	ui.RichText(c,
		ui.TextSpan{Text: label + " ", Color: ColTextMuted},
		ui.TextSpan{Text: val, Color: valCol},
	).TextStyle(StyleMonoSmall()).NoWrap(true)
}

func renderActionPill(
	c *ui.Ctx,
	text string,
	fg, bg, borderCol ui.Color,
	ariaLabel, testID string,
	onClick func(),
) ui.Handle {
	return control.Button(c, onClick, control.ButtonOpts{
		Label:  ariaLabel,
		TestID: testID,
	}).
		H(ui.Px(20)).
		Pad(ui.PadXY(6, 0)).
		Radius(4).
		Bg(bg).
		HoverBg(ColActive).
		Border(ui.Border{Width: 1, Color: borderCol}).
		Align(ui.AlignCenter, ui.AlignCenter).
		Shrink(0).
		Body(func() {
			ui.Text(c, text, StyleMonoSmall()).Fg(fg).NoWrap(true)
		})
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

func formatL2OwnerLabel(px ctl.ExplainPixelResult, topID uint64) string {
	switch {
	case px.L2TopTestID != "" && px.L2TopLabel != "":
		return px.L2TopTestID + " · " + px.L2TopLabel
	case px.L2TopTestID != "":
		return px.L2TopTestID
	case px.L2TopLabel != "":
		return px.L2TopLabel
	default:
		return fmt.Sprintf("Node #%d", topID)
	}
}

func frameTotalMS(rec probe.FrameRecord) float32 {
	if t := durMS(rec.Total); t > 0 {
		return t
	}
	var sum time.Duration
	for _, ph := range rec.Phases {
		sum += ph
	}
	return durMS(sum)
}

func frameBudgetColor(ms float32) ui.Color {
	if ms > 16.6 {
		return ColCoral
	}
	if ms > 8.3 {
		return ColAmber
	}
	return ColEmerald
}

func durMS(d time.Duration) float32 {
	if d <= 0 {
		return 0
	}
	return float32(d) / float32(time.Millisecond)
}
