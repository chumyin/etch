package devtools

import (
	"fmt"

	"ekesti.dev/etch/internal/devhost/icon"
	"ekesti.dev/etch/kit/pane"
	"ekesti.dev/etch/sys/input"
	"ekesti.dev/etch/ui"
)

func renderXraySubView(c *ui.Ctx, st *Store, snap perfSnapshot) {
	scrollSt := ui.Use[ui.ScrollState](c)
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
				DevMetricCell(c, "BACKEND", FormatBackendDisplayName(xr.Backend), ColIce)
				DevMetricCell(c, "CULL PATH", cullStr, ColBlue)
				DevMetricCell(c, "RDG LOWER", rdgStr, ColEmerald)
				DevMetricCell(c, "DIRTY AREA", fmt.Sprintf("%.1f%%", xr.DirtyArea*100), ColAmber)
				DevMetricCell(c, "SCRATCH RT", fmt.Sprintf("%d KB", tel.ScratchRTBytes/1024), ColViolet)
			})

			DevCard(c, fmt.Sprintf("RDG PASSES (%d)", len(xr.Passes)), icon.Layers, true, func() {
				ToolbarGroup(c, func() {
					Chip(c, fmt.Sprintf("Early-Z %d prims", snap.activeCap.EarlyZPrims), ColEmerald, ColEmeraldFill)
					DevButton(c, "Scrubber →", BtnQuiet, DevButtonOpts{
						Compact:   true,
						TestID:    "perf-xray-open-scrubber",
						AriaLabel: "Open Frame Scrubber",
					}, func() {
						st.PerfSubView.Set("scrubber")
					})
				})
			}, func() {
				if len(xr.Passes) == 0 {
					ui.Text(c, "No RDG passes recorded yet — trigger Capture.", StyleMuted()).Fg(ColTextDim)
					return
				}
				for _, p := range xr.Passes {
					pass := p
					ui.Key(c, pass.Index, func() {
						ui.Row(c).W(ui.Fill).H(ui.Px(22)).PadXY(6, 0).Gap(6).Radius(4).Bg(ColWell).Cross(ui.AlignCenter).Clip(ui.ClipRect).Body(func() {
							Chip(c, fmt.Sprintf("#%d", pass.Index), ColTextMuted, ColChrome)
							Chip(c, pass.Kind, ColIce, ColIceFill)
							ui.Text(c, fmt.Sprintf("spans [%d+%d]", pass.SpanStart, pass.SpanCount), StyleMonoSmall()).Fg(ColTextStrong).NoWrap()
							if pass.TargetW > 0 && pass.TargetH > 0 {
								ui.Text(c, fmt.Sprintf("%dx%d", pass.TargetW, pass.TargetH), StyleMonoSmall()).Fg(ColTextMuted).NoWrap()
							}
							ui.Spacer(c).W(ui.Flex(1)).H(ui.Px(1))
							if pass.Memoryless {
								Chip(c, "memoryless", ColEmerald, ColEmeraldFill)
							}
						})
					})
				}
			})

			DevCard(c, "GPUSCENE & CHANNELBANK TELEMETRY", icon.Cpu, true, nil, func() {
				DevKVRow(c, "Scene Pools", fmt.Sprintf("items=%d · params=%d · xforms=%d · clips=%d · glyph_runs=%d",
					tel.ItemCount, tel.ParamCount, tel.TransformCount, tel.ClipCount, tel.GlyphRunCount), ColTextStrong)
				DevKVRow(c, "L1 Channels", fmt.Sprintf("active=%d · interactive_leases=%d · buf_age_hits=%d",
					tel.ActiveChannels, tel.ActiveInteractiveLeases, tel.BufferAgeHits), ColViolet)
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
						scopeRec := sc
						ui.Key(c, i, func() {
							ui.Row(c).W(ui.Fill).H(ui.Px(22)).PadXY(4, 0).Radius(3).
								Interactive(ui.Interactive{Hover: ui.Visual{}.Bg(ColHover), Spring: ui.SpringSnappy()}).
								Cursor(input.CursorPointer).
								OnClick(func(*ui.InputEvent) {
									if scopeRec.ScopeID != 0 {
										st.JumpToScope(scopeRec.ScopeID)
									}
								}).
								Body(func() {
									DevKVRow(c, fmt.Sprintf("Scope S%d (#%d)", scopeRec.ScopeID, scopeRec.Seq), nonEmptyOr(scopeRec.Label, fmt.Sprintf("reason(%d)", scopeRec.Reason)), ColIce)
								})
						})
					}
					for i, in := range xr.RecentInputs {
						if i >= 6 {
							break
						}
						inpRec := in
						ui.Key(c, 100+i, func() {
							ui.Row(c).W(ui.Fill).H(ui.Px(22)).PadXY(4, 0).Radius(3).
								Interactive(ui.Interactive{Hover: ui.Visual{}.Bg(ColHover), Spring: ui.SpringSnappy()}).
								Cursor(input.CursorPointer).
								OnClick(func(*ui.InputEvent) {
									if inpRec.TargetNodeID != 0 {
										st.JumpToElement(inpRec.TargetNodeID)
									}
								}).
								Body(func() {
									DevKVRow(c, fmt.Sprintf("Input %s #%d", inpRec.Kind, inpRec.Seq), fmt.Sprintf("%s → #%d", inpRec.Outcome, inpRec.TargetNodeID), ColEmerald)
								})
						})
					}
				})
			}
		})
	}, pane.ScrollAreaOpts{
		Axes:          ui.ScrollVertical,
		ScrollbarSize: 7,
		Label:         "X-Ray Pipeline Telemetry",
		TestID:        "perf-xray-scroll",
		RenderVBar:    devScrollVBar,
	}).W(ui.Fill).H(ui.Flex(1)).MinH(ui.Px(0))
}
