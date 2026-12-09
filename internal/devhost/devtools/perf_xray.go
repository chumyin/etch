package devtools

import (
	"fmt"

	"github.com/ekesti/etch/kit/icon"
	"github.com/ekesti/etch/kit/pane"
	"github.com/ekesti/etch/ui"
)

func init() {
	renderXraySubViewFn = renderXraySubView
}

func renderXraySubView(c *ui.Ctx, st *Store, snap perfSnapshot) {
	scrollSt := ui.UseScrollState(c)
	xr := snap.xray
	tel := xr.Telemetry
	if tel.ItemCount == 0 && snap.l1.Telemetry != nil {
		tel = *snap.l1.Telemetry
	}
	cullStr := nonEmptyOr(xr.CullMode, "cpu")
	if tel.CullMode != 0 {
		cullStr = "gpu"
	}
	rdgStr := nonEmptyOr(xr.RDGMode, "tbdr_memoryless")
	if tel.MemorylessDepth == 0 && xr.RDGMode == "" {
		rdgStr = "imr_l2_scratch"
	}

	pane.ScrollArea(c, scrollSt, func(c *ui.Ctx) {
		ui.Col(c).W(ui.Fill).H(ui.Hug).PadAll(10).Gap(10).Body(func() {
			ui.Row(c).W(ui.Fill).H(ui.Hug).Gap(6).Body(func() {
				DevMetricCell(c, "BACKEND", nonEmptyOr(xr.Backend, "auto"), ColIce)
				DevMetricCell(c, "CULL PATH", cullStr, ColBlue)
				DevMetricCell(c, "RDG LOWER", rdgStr, ColEmerald)
				DevMetricCell(c, "DIRTY AREA", fmt.Sprintf("%.1f%%", xr.DirtyArea*100), ColAmber)
				DevMetricCell(c, "SCRATCH RT", fmt.Sprintf("%d KB", tel.ScratchRTBytes/1024), ColViolet)
			})

			DevCard(c, fmt.Sprintf("RDG PASSES (%d)", len(xr.Passes)), icon.Layers, true, func() {
				Chip(c, fmt.Sprintf("Early-Z %d prims", snap.activeCap.EarlyZPrims), ColEmerald, ColEmeraldFill)
			}, func() {
				if len(xr.Passes) == 0 {
					ui.Text(c, "No RDG passes recorded yet — trigger Refresh or Snap.", StyleMuted()).Fg(ColTextDim)
					return
				}
				for _, p := range xr.Passes {
					ui.Key(c, p.Index, func() {
						ui.Row(c).W(ui.Fill).H(ui.Px(22)).PadXY(6, 0).Gap(6).Radius(4).Bg(ColWell).Cross(ui.AlignCenter).Body(func() {
							Chip(c, fmt.Sprintf("#%d", p.Index), ColTextMuted, ColChrome)
							Chip(c, p.Kind, ColIce, ColIceFill)
							ui.Text(c, fmt.Sprintf("spans [%d+%d]", p.SpanStart, p.SpanCount), StyleMonoSmall()).Fg(ColTextStrong).NoWrap()
							if p.TargetW > 0 && p.TargetH > 0 {
								ui.Text(c, fmt.Sprintf("%dx%d", p.TargetW, p.TargetH), StyleMonoSmall()).Fg(ColTextMuted).NoWrap()
							}
							ui.Spacer(c).W(ui.Flex(1)).H(ui.Px(1))
							if p.Memoryless {
								Chip(c, "memoryless", ColEmerald, ColEmeraldFill)
							}
						})
					})
				}
			})

			DevCard(c, "GPUSCENE & CHANNELBANK TELEMETRY", icon.Cpu, true, nil, func() {
				DevKVRow(c, "Scene Pools", fmt.Sprintf("items=%d · params=%d · xforms=%d · clips=%d · glyph_runs=%d",
					tel.ItemCount, tel.ParamCount, tel.TransformCount, tel.ClipCount, tel.GlyphRunCount), ColTextStrong)
				DevKVRow(c, "L1 Channels", fmt.Sprintf("active=%d · hover_leases=%d · buf_age_hits=%d",
					tel.ActiveChannels, tel.ActiveHoverLeases, tel.BufferAgeHits), ColViolet)
				DevKVRow(c, "Snapshot Build", fmt.Sprintf("%.2f ms (depth_memless=%d)", float64(tel.SnapshotBuildNS)/1e6, tel.MemorylessDepth), ColEmerald)
				if xr.SceneStore != nil {
					ss := xr.SceneStore
					DevKVRow(c, "SceneStore", fmt.Sprintf("segments=%d · order=%d · ver=%d · dirty_ranges=%d",
						ss.Segments, ss.OrderLen, ss.StoreVersion, ss.DirtyItemRange), ColAmber)
				}
			})

			if len(xr.RecentScopes) > 0 || len(xr.RecentInputs) > 0 {
				DevCard(c, "RECENT PIPELINE ATTRIBUTION", icon.Zap, true, nil, func() {
					for i, sc := range xr.RecentScopes {
						if i >= 6 {
							break
						}
						ui.Key(c, i, func() {
							DevKVRow(c, fmt.Sprintf("Scope %d (S%d)", sc.ScopeID, sc.Seq), nonEmptyOr(sc.Label, fmt.Sprintf("reason(%d)", sc.Reason)), ColIce)
						})
					}
					for i, in := range xr.RecentInputs {
						if i >= 6 {
							break
						}
						ui.Key(c, 100+i, func() {
							DevKVRow(c, fmt.Sprintf("Input %s #%d", in.Kind, in.Seq), fmt.Sprintf("%s -> #%d", in.Outcome, in.TargetNodeID), ColEmerald)
						})
					}
				})
			}
		})
	}).Fill()
	_ = st
}
