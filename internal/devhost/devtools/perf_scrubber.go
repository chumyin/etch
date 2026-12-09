package devtools

import (
	"fmt"

	"github.com/ekesti/etch/kit/icon"
	"github.com/ekesti/etch/kit/pane"
	"github.com/ekesti/etch/sys/input"
	"github.com/ekesti/etch/ui"
)

func renderScrubberSubView(c *ui.Ctx, st *Store, snap perfSnapshot, selCapIdx, scrubItem, scrubSpan int) {
	scrollSt := ui.UseScrollState(c)
	scrubbing := scrubItem >= 0 || scrubSpan >= 0
	capSum := snap.activeCap
	hasCap := capSum.CaptureID != 0 || capSum.ItemCount > 0 || len(snap.dump.Spans) > 0

	ui.Col(c).Fill().Body(func() {
		// Status & Capture Control Bar.
		ui.Col(c).W(ui.Fill).H(ui.Hug).Bg(ColChrome).PadXY(10, 8).Gap(6).Body(func() {
			ui.Row(c).W(ui.Fill).H(ui.Px(22)).Gap(6).Align(ui.AlignSpaceBetween, ui.AlignCenter).Body(func() {
				if scrubbing {
					DevBadge(c, fmt.Sprintf("FROZEN SCRUB · Cap #%d", capSum.CaptureID), ColAmber, ColAmberFill, ColAmber.WithAlpha(0.7))
				} else if hasCap {
					DevBadge(c, fmt.Sprintf("LIVE · Cap #%d", capSum.CaptureID), ColIce, ColIceFill, ColIce.WithAlpha(0.5))
				} else {
					DevBadge(c, "NO CAPTURE", ColTextDim, ColWell, ColHairline)
				}
				DevBadge(c, fmt.Sprintf("%d captures", len(snap.captures)), ColTextMuted, ColWell, ColHairline)
			})

			ui.Row(c).W(ui.Fill).H(ui.Px(24)).Gap(5).Cross(ui.AlignCenter).Body(func() {
				DevButton(c, "Capture Now", BtnPrimary, DevButtonOpts{
					Icon:      icon.Camera,
					HasIcon:   true,
					Compact:   true,
					TestID:    "perf-capture-now",
					AriaLabel: "Capture Frame",
				}, func() {
					_ = st.CaptureSnapshotNow()
				})
				if hasCap {
					DevButton(c, "Export", BtnSecondary, DevButtonOpts{
						Icon:      icon.Copy,
						HasIcon:   true,
						Compact:   true,
						TestID:    "perf-scrub-export",
						AriaLabel: "Export Capture JSON",
					}, func() {
						_, _ = st.ExportCaptureJSON(capSum.CaptureID)
					})
				}
				resetVariant := BtnQuiet
				resetLbl := "Exit Scrub"
				if scrubbing {
					resetVariant = BtnDanger
				}
				DevButton(c, resetLbl, resetVariant, DevButtonOpts{
					Icon:      icon.RotateCcw,
					HasIcon:   true,
					Compact:   true,
					Disabled:  !scrubbing,
					TestID:    "perf-scrub-exit",
					AriaLabel: "Exit Scrubbing Mode",
				}, func() {
					st.ExitScrub()
				})
			})
		})

		HairlineH(c)

		pane.ScrollArea(c, scrollSt, func(c *ui.Ctx) {
			ui.Col(c).W(ui.Fill).H(ui.Hug).PadAll(10).Gap(10).Body(func() {
				if !hasCap {
					DevCard(c, "GPUSCENE FRAME SCRUBBER", icon.Film, true, nil, func() {
						ui.Text(c, "Click Capture Now to freeze and inspect Process A GPUScene items & spans.", StyleBody()).Fg(ColTextMuted)
					})
					return
				}

				if len(snap.captures) > 1 {
					ui.Row(c).W(ui.Fill).H(ui.Hug).Gap(4).Cross(ui.AlignCenter).Body(func() {
						for idx, cs := range snap.captures {
							i := idx
							active := idx == selCapIdx || (selCapIdx < 0 && cs.CaptureID == capSum.CaptureID)
							ui.Key(c, cs.CaptureID, func() {
								DevButton(c, fmt.Sprintf("#%d", cs.CaptureID), BtnToggle, DevButtonOpts{
									Compact: true,
									Active:  active,
								}, func() {
									st.SelectedCaptureIdx.Set(i)
									st.mu.Lock()
									st.ActiveCapture = cs
									st.mu.Unlock()
									_ = st.RefreshForTab(TabPerf)
								})
							})
						}
					})
				}

				DevCard(c, fmt.Sprintf("DRAW-ORDER SCRUB (Cap #%d · %d items · %d spans)", capSum.CaptureID, capSum.ItemCount, capSum.SpanCount), icon.Film, true, nil, func() {
					maxIt := max(capSum.ItemCount, 1)
					curIt := scrubItem
					if curIt < 0 || curIt > maxIt {
						curIt = maxIt
					}
					curSp := scrubSpan
					if curSp < 0 || curSp > max(capSum.SpanCount, 1) {
						curSp = capSum.SpanCount
					}
					DevKVRow(c, "Replay Window", fmt.Sprintf("Items 0..%d / %d  ·  Spans 0..%d / %d", curIt, capSum.ItemCount, curSp, capSum.SpanCount), ColAmber)
					ui.Row(c).W(ui.Fill).Gap(6).Cross(ui.AlignCenter).Body(func() {
						DevButton(c, "-1 Item", BtnSecondary, DevButtonOpts{Compact: true, TestID: "perf-scrub-prev-item"}, func() {
							st.SetScrubLimit(max(curIt-1, 0), scrubSpan)
						})
						DevButton(c, "+1 Item", BtnSecondary, DevButtonOpts{Compact: true, TestID: "perf-scrub-next-item"}, func() {
							st.SetScrubLimit(min(curIt+1, maxIt), scrubSpan)
						})
						DevButton(c, "50% Draw", BtnSecondary, DevButtonOpts{Compact: true, TestID: "perf-scrub-half"}, func() {
							st.SetScrubLimit(max(maxIt/2, 1), -1)
						})
						DevButton(c, "Full", BtnSecondary, DevButtonOpts{Compact: true, TestID: "perf-scrub-full"}, func() {
							st.ExitScrub()
						})
					})
				})

				if len(snap.dump.Spans) > 0 {
					DevCard(c, fmt.Sprintf("RDG / SCENE SPANS (%d)", len(snap.dump.Spans)), icon.Layers, true, nil, func() {
						for _, sp := range snap.dump.Spans {
							spanEnd := int(sp.FirstItem + sp.ItemCount)
							ui.Key(c, sp.Index, func() {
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
										st.SetScrubLimit(spanEnd, sp.Index+1)
									}).
									Body(func() {
										Chip(c, fmt.Sprintf("Span %d", sp.Index), ColIce, ColIceFill)
										ui.Text(c, fmt.Sprintf("items [%d..%d) · earlyZ=%v", sp.FirstItem, spanEnd, sp.DepthBiasPassA), StyleMonoSmall()).Fg(ColText)
									})
							})
						}
					})
				}

				if len(snap.dump.Items) > 0 {
					DevCard(c, fmt.Sprintf("CAPTURED ITEMS (%d)", len(snap.dump.Items)), icon.Grid, true, nil, func() {
						for idx, it := range snap.dump.Items {
							if idx >= 48 {
								ui.Text(c, fmt.Sprintf("… +%d more items (click Span/Items limit to slice)", len(snap.dump.Items)-48), StyleMonoSmall()).Fg(ColTextDim)
								break
							}
							ui.Key(c, it.Index, func() {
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
										st.SetScrubLimit(it.Index+1, -1)
										if it.NodeID != 0 {
											st.HighlightNode(it.NodeID)
										}
									}).
									Body(func() {
										ui.Text(c, fmt.Sprintf("#%d", it.Index), StyleMonoSmall()).Fg(ColTextDim).NoWrap()
										Chip(c, it.Kind, ColViolet, ColVioletFill)
										ui.Text(c, fmt.Sprintf("%.0fx%.0f@(%.0f,%.0f)", it.Bounds.W, it.Bounds.H, it.Bounds.X, it.Bounds.Y), StyleMonoSmall()).Fg(ColTextMuted).Ellipsis()
										if it.NodeID != 0 {
											ui.Text(c, fmt.Sprintf("node #%d", it.NodeID), StyleMonoSmall()).Fg(ColEmerald).NoWrap()
										}
									})
							})
						}
					})
				}
			})
		}).W(ui.Fill).H(ui.Flex(1))
	})
}
