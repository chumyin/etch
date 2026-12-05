package devtools

import (
	"fmt"
	"math"
	"slices"
	"strconv"

	"github.com/ekesti/etch/kit/control"
	"github.com/ekesti/etch/kit/icon"
	"github.com/ekesti/etch/rt/probe"
	"github.com/ekesti/etch/sys/input"
	"github.com/ekesti/etch/ui"
)

// -----------------------------------------------------------------------------
// Sub-view 1: Timeline
// -----------------------------------------------------------------------------

func renderTimelineSubView(c *ui.Ctx, st *Store, subView *ui.State[perfSubView], snap perfSnapshot, selFrameIdx int, vpW float32) {
	vp := control.TimelineViewport{Span: 120, FollowLive: true}
	if st.TimelineViewport != nil {
		vp = st.TimelineViewport.Peek()
	}
	if st.PerfZoomWindow != nil && st.PerfZoomWindow.Peek() > 0 && vp.Span <= 0 {
		vp.Span = float64(st.PerfZoomWindow.Peek())
	}

	totalFrames := len(snap.frames)
	clamped := vp.Clamp(totalFrames, 8, float64(max(totalFrames, 8)))
	start := min(max(int(math.Floor(clamped.Start)), 0), totalFrames)
	end := min(max(int(math.Ceil(clamped.Start+clamped.Span)), start), totalFrames)
	if start == end && totalFrames > 0 {
		start = max(totalFrames-min(int(math.Round(clamped.Span)), totalFrames), 0)
		end = totalFrames
	}
	window := snap.frames[start:end]
	zoomWin := max(int(math.Round(clamped.Span)), 1)
	panOff := max(totalFrames-end, 0)
	if clamped.FollowLive {
		panOff = 0
	}

	hoveredHistIdx := ui.Use(c.KeyStr("hist-hover"), func() *ui.State[int] {
		return ui.NewState(-1)
	})
	hoveredAllIdx := hoveredHistIdx.Get(c)

	renderPerfProfilerToolbar(c, st, subView, totalFrames, zoomWin, panOff, clamped, snap.activeCap.CaptureID, vpW)
	HairlineH(c.KeyStr("prof-tb-sep"))
	renderTimelineKPIStrip(c, snap, window, start, end, totalFrames, vpW)
	HairlineH(c.KeyStr("kpi-sep"))
	renderTimelineHistogramAndLegend(c, st, subView, snap, selFrameIdx, hoveredHistIdx)
	HairlineH(c.KeyStr("hist-sep"))
	renderTimelineBreakdownAndJank(c, st, subView, snap, hoveredAllIdx, selFrameIdx, vpW)
}

func renderPerfProfilerToolbar(c *ui.Ctx, st *Store, subView *ui.State[perfSubView], totalFrames, zoomWin, panOff int, vp control.TimelineViewport, activeCapID uint64, vpW float32) {
	perfRec := st.PerfRecording == nil || st.PerfRecording.Peek()
	perfLive := st.PerfLive != nil && st.PerfLive.Peek()

	recIco, recAccent, recFill := icon.Record, ColCoral, ColCoralFill
	if !perfRec {
		recIco, recAccent, recFill = icon.Pause, ColAmber, ColAmberFill
	}
	liveAccent, liveFill := ColEmerald, ColEmeraldFill
	if !perfLive {
		liveAccent, liveFill = ColTextMuted, ColWell
	}

	maxSpan := float64(max(totalFrames, 8))

	narrow := vpW < 460
	showCounter := vpW >= 560

	recLbl := "Record"
	if !perfRec {
		recLbl = "Paused"
	}
	liveLbl := "Live"
	snapLbl, expLbl, clrLbl := "Snap L0", "Export", "Clear"
	panLbl, selLbl, latestLbl := "Pan", "Select", "Latest"
	if narrow {
		if perfRec {
			recLbl = "Rec"
		} else {
			recLbl = "Pause"
		}
		if !perfLive {
			liveLbl = "Man"
		}
		snapLbl, expLbl, clrLbl = "", "", ""
		selLbl, latestLbl = "Sel", ""
	} else if !perfLive {
		liveLbl = "Manual"
	}

	ui.Col(c.KeyStr("tb-rows")).W(ui.Fill).H(ui.Px(68)).Bg(ColChrome).Pad(ui.PadXY(10, 7)).Gap(6).Body(func() {
		// Row 1: Recording, Live, Drag Tool | Capture, Export, Clear (strict single line).
		ui.Row(c.KeyStr("tb-r1")).W(ui.Fill).H(ui.Px(24)).Gap(4).Align(ui.AlignSpaceBetween, ui.AlignCenter).Body(func() {
			ui.Row(c.KeyStr("l")).Gap(4).Align(ui.AlignStart, ui.AlignCenter).Shrink(0).Body(func() {
				DevButton(c.KeyStr("rec"), recLbl, BtnToggle, DevButtonOpts{
					Icon:      recIco,
					HasIcon:   true,
					Compact:   true,
					Active:    true,
					Accent:    recAccent,
					Fill:      recFill,
					TestID:    "perf-rec-toggle",
					AriaLabel: "Toggle Frame Recording",
				}, func() {
					if st.PerfRecording != nil {
						next := !st.PerfRecording.Peek()
						st.PerfRecording.Set(next)
						if next {
							_ = st.RefreshPerf()
						}
					}
				})
				DevButton(c.KeyStr("live"), liveLbl, BtnToggle, DevButtonOpts{
					Icon:      icon.Zap,
					HasIcon:   true,
					Compact:   true,
					Active:    perfLive,
					Accent:    liveAccent,
					Fill:      liveFill,
					TestID:    "perf-live-toggle",
					AriaLabel: "Toggle Live Frame Streaming",
				}, func() {
					if st.PerfLive != nil {
						next := !st.PerfLive.Peek()
						st.PerfLive.Set(next)
						if next {
							_ = st.RefreshPerf()
						}
					}
				})
				curTool := control.TimelineDragPan
				if st.TimelineTool != nil {
					curTool = st.TimelineTool.Peek()
				}
				DevButton(c.KeyStr("tool-pan"), panLbl, BtnToggle, DevButtonOpts{
					Compact:   true,
					Active:    curTool == control.TimelineDragPan,
					Accent:    ColIce,
					Fill:      ColIceFill,
					TestID:    "perf-tool-pan",
					AriaLabel: "Pan Timeline Drag Tool",
				}, func() {
					if st.TimelineTool != nil {
						st.TimelineTool.Set(control.TimelineDragPan)
					}
				})
				DevButton(c.KeyStr("tool-sel"), selLbl, BtnToggle, DevButtonOpts{
					Compact:   true,
					Active:    curTool == control.TimelineDragSelect,
					Accent:    ColIce,
					Fill:      ColIceFill,
					TestID:    "perf-tool-select",
					AriaLabel: "Range Select Timeline Tool",
				}, func() {
					if st.TimelineTool != nil {
						st.TimelineTool.Set(control.TimelineDragSelect)
					}
				})
			})

			ui.Row(c.KeyStr("r")).Gap(4).Align(ui.AlignEnd, ui.AlignCenter).Shrink(0).Body(func() {
				DevButton(c.KeyStr("snap-l0"), snapLbl, BtnPrimary, DevButtonOpts{
					Icon:      icon.Camera,
					HasIcon:   true,
					Compact:   true,
					TestID:    "perf-snap-l0-btn",
					AriaLabel: "Capture FramePlan Snapshot",
				}, func() {
					_ = st.CaptureFrameNow()
				})
				DevButton(c.KeyStr("export"), expLbl, BtnSecondary, DevButtonOpts{
					Icon:      icon.Copy,
					HasIcon:   true,
					Compact:   true,
					TestID:    "perf-export-json",
					AriaLabel: "Export Perf Trace JSON",
				}, func() {
					_, _ = st.ExportPerfTraceJSON()
				})
				DevButton(c.KeyStr("clear"), clrLbl, BtnQuiet, DevButtonOpts{
					Icon:      icon.Trash,
					HasIcon:   true,
					Compact:   true,
					TestID:    "perf-clear-btn",
					AriaLabel: "Clear Perf Timeline",
				}, func() {
					st.ClearPerf()
				})
			})
		})

		// Row 2: Zoom presets + +/-/pan | Latest + buffer counter (strict single line).
		ui.Row(c.KeyStr("tb-r2")).W(ui.Fill).H(ui.Px(24)).Gap(4).Align(ui.AlignSpaceBetween, ui.AlignCenter).Body(func() {
			ui.Row(c.KeyStr("l")).Gap(4).Align(ui.AlignStart, ui.AlignCenter).Shrink(0).Body(func() {
				zoomPresets := []struct {
					win   int
					label string
				}{
					{60, "60f"},
					{120, "120f"},
					{240, "240f"},
					{480, "All"},
				}
				segPadX := float32(6)
				if narrow {
					segPadX = 4
				}
				ui.Row(c.KeyStr("zoom-seg")).
					H(ui.Px(22)).
					Pad(ui.PadAll(2)).
					Gap(2).
					Radius(CtrlRadius).
					Bg(ColWell).
					Border(ui.Border{Width: 1, Color: ColHairline}).
					Align(ui.AlignStart, ui.AlignCenter).
					Body(func() {
						for _, zp := range zoomPresets {
							zp := zp
							active := zoomWin == zp.win || (zp.win == 480 && totalFrames > 0 && zoomWin >= totalFrames && zp.label == "All" && zoomWin > 240)
							fg := ColTextMuted
							var bg ui.Color
							if active {
								fg = ColTextStrong
								bg = ColActive
							}
							btn := control.Button(c.KeyStr(fmt.Sprintf("z%d", zp.win)), func() {
								next := vp
								if zp.win == 480 && totalFrames > 0 {
									next = vp.FitAll(totalFrames, 8)
								} else {
									next.Span = float64(zp.win)
									if st.PerfZoomWindow != nil {
										st.PerfZoomWindow.Set(zp.win)
									}
								}
								st.SyncTimelineViewport(next)
							}, control.ButtonOpts{
								Label:  fmt.Sprintf("Zoom %s window", zp.label),
								TestID: fmt.Sprintf("perf-zoom-%d", zp.win),
							}).
								H(ui.Px(16)).
								Pad(ui.PadTRBL(0, segPadX, 0, segPadX)).
								Radius(CtrlRadius-2).
								Align(ui.AlignCenter, ui.AlignCenter)
							if bg.A > 0 {
								btn = btn.Bg(bg)
							} else {
								btn = btn.HoverBg(ColHover).PressBg(ColActive).LookTransition()
							}
							btn.Body(func() {
								ui.Text(c, zp.label, StyleMonoSmall()).Fg(fg).NoWrap(true)
							})
						}
					})

				DevIconButton(c.KeyStr("zoom-in"), icon.ZoomIn, BtnSecondary, DevButtonOpts{
					Compact:   true,
					TestID:    "perf-zoom-in",
					AriaLabel: "Zoom in timeline",
				}, func() {
					st.SyncTimelineViewport(vp.ZoomAt(0.75, 0.5, totalFrames, 8, maxSpan))
				})
				DevIconButton(c.KeyStr("zoom-out"), icon.ZoomOut, BtnSecondary, DevButtonOpts{
					Compact:   true,
					TestID:    "perf-zoom-out",
					AriaLabel: "Zoom out timeline",
				}, func() {
					st.SyncTimelineViewport(vp.ZoomAt(1.33, 0.5, totalFrames, 8, maxSpan))
				})

				panStep := max(vp.Span*0.25, 4)
				DevButton(c.KeyStr("pan-prev"), "‹", BtnSecondary, DevButtonOpts{
					Compact:   true,
					TestID:    "perf-pan-prev",
					AriaLabel: "Pan earlier frames",
				}, func() {
					st.SyncTimelineViewport(vp.PanBy(-panStep, totalFrames, 8, maxSpan))
				})
				DevButton(c.KeyStr("pan-next"), "›", BtnSecondary, DevButtonOpts{
					Compact:   true,
					TestID:    "perf-pan-next",
					AriaLabel: "Pan newer frames",
				}, func() {
					st.SyncTimelineViewport(vp.PanBy(panStep, totalFrames, 8, maxSpan))
				})
			})

			ui.Row(c.KeyStr("r")).Gap(4).Align(ui.AlignEnd, ui.AlignCenter).Shrink(0).Body(func() {
				following := vp.FollowLive && panOff == 0
				latestVariant := BtnToggle
				if following {
					latestVariant = BtnQuiet
				}
				DevButton(c.KeyStr("pan-latest"), latestLbl, latestVariant, DevButtonOpts{
					Icon:      icon.Play,
					HasIcon:   true,
					Compact:   true,
					Active:    !following,
					Accent:    ColIce,
					Fill:      ColIceFill,
					TestID:    "perf-pan-latest",
					AriaLabel: "Follow latest live frames",
				}, func() {
					next := vp
					next.FollowLive = true
					st.SyncTimelineViewport(next)
				})
				if showCounter {
					DevBadge(c.KeyStr("buf-cap"), fmt.Sprintf("%d/%df", totalFrames, maxPerfFrameWindow), ColTextMuted, ColWell, ColHairline)
				}
			})
		})
	})
	_ = subView
	_ = activeCapID
}

func renderTimelineKPIStrip(c *ui.Ctx, snap perfSnapshot, window []probe.FrameRecord, start, end, totalFrames int, vpW float32) {
	var lastMS, avgMS, p95MS, maxMS float32
	var fps float32
	var prims, batches uint32
	hasFrames := len(window) > 0
	if hasFrames {
		var sum float32
		totals := make([]float32, len(window))
		for i, rec := range window {
			t := frameTotalMS(rec)
			totals[i] = t
			sum += t
			if t > maxMS {
				maxMS = t
			}
		}
		slices.Sort(totals)
		p95Idx := min(int(float64(len(totals)-1)*0.95), len(totals)-1)
		p95MS = totals[p95Idx]

		lastRec := window[len(window)-1]
		lastMS = frameTotalMS(lastRec)
		avgMS = sum / float32(len(window))
		if avgMS > 0 {
			fps = min(1000.0/avgMS, 240.0)
		}
		prims = lastRec.Instances
		batches = lastRec.Draws
	} else {
		prims = uint32(snap.activeCap.PrimCount)
		batches = uint32(snap.activeCap.BatchCount)
	}

	budgetMS := snap.jank.ThresholdMS
	if budgetMS <= 0 {
		budgetMS = 16.6
	}
	jankCount := len(snap.jank.Frames)
	budgetCol := ColEmerald
	if jankCount > 0 {
		budgetCol = ColCoral
	}

	lastStr, avgStr, p95Str, maxStr, fpsStr := "--", "--", "--", "--", "--"
	lastCol, avgCol, p95Col, maxCol := ColTextDim, ColTextDim, ColTextDim, ColTextDim
	if hasFrames {
		lastStr = fmt.Sprintf("%.2fms", lastMS)
		avgStr = fmt.Sprintf("%.2fms", avgMS)
		p95Str = fmt.Sprintf("%.2fms", p95MS)
		maxStr = fmt.Sprintf("%.2fms", maxMS)
		if fps > 0 {
			fpsStr = fmt.Sprintf("%.0f", fps)
		}
		lastCol = frameBudgetColor(lastMS)
		avgCol = frameBudgetColor(avgMS)
		p95Col = frameBudgetColor(p95MS)
		maxCol = frameBudgetColor(maxMS)
	}

	// Responsive fixed-row KPI grid: 1x6 when wide, 2x3 when narrow (zero live reflow).
	ui.Box(c.KeyStr("kpi-strip")).W(ui.Fill).H(ui.Hug).
		Bg(ColWell).
		Pad(ui.PadXY(10, 8)).
		Access(ui.Access{
			Role:   input.RoleGroup,
			Label:  "Performance KPI Strip",
			TestID: "perf-kpi-strip",
		}).
		Body(func() {
			if vpW >= 640 {
				ui.Row(c.KeyStr("kpi-r1")).W(ui.Fill).H(ui.Hug).Gap(6).Body(func() {
					DevMetricCell(c.KeyStr("fps"), "FPS", fpsStr, avgCol)
					DevMetricCell(c.KeyStr("last"), "LAST", lastStr, lastCol)
					DevMetricCell(c.KeyStr("p95"), "P95", p95Str, p95Col)
					DevMetricCell(c.KeyStr("max"), "MAX", maxStr, maxCol)
					DevMetricCell(c.KeyStr("budget"), "BUDGET", fmt.Sprintf("%.1fms", budgetMS), budgetCol)
					DevMetricCell(c.KeyStr("scene"), "PRIMS/B", fmt.Sprintf("%d/%d", prims, batches), ColBlue)
				})
				return
			}
			ui.Col(c.KeyStr("kpi-cols")).W(ui.Fill).H(ui.Hug).Gap(6).Body(func() {
				ui.Row(c.KeyStr("kpi-r1")).W(ui.Fill).H(ui.Hug).Gap(6).Body(func() {
					DevMetricCell(c.KeyStr("fps"), "FPS", fpsStr, avgCol)
					DevMetricCell(c.KeyStr("p95"), "P95", p95Str, p95Col)
					DevMetricCell(c.KeyStr("max"), "MAX", maxStr, maxCol)
				})
				ui.Row(c.KeyStr("kpi-r2")).W(ui.Fill).H(ui.Hug).Gap(6).Body(func() {
					DevMetricCell(c.KeyStr("last"), "LAST", lastStr, lastCol)
					DevMetricCell(c.KeyStr("budget"), "BUDGET", fmt.Sprintf("%.1fms", budgetMS), budgetCol)
					DevMetricCell(c.KeyStr("scene"), "PRIMS/B", fmt.Sprintf("%d/%d", prims, batches), ColBlue)
				})
			})
		})
	_ = avgStr
	_ = start
	_ = end
	_ = totalFrames
}

func renderTimelineHistogramAndLegend(c *ui.Ctx, st *Store, subView *ui.State[perfSubView], snap perfSnapshot, selFrameIdx int, hoveredHistIdx *ui.State[int]) {
	samples := make([]control.BarSample, len(snap.frames))
	var markers []control.TimelineMarker
	jankSeqByIdx := make(map[int]uint64, len(snap.jank.Frames))
	for _, jf := range snap.jank.Frames {
		if jf.Seq == 0 {
			continue
		}
		for fi, rec := range snap.frames {
			if rec.Seq == jf.Seq {
				jankSeqByIdx[fi] = jf.Seq
				break
			}
		}
	}

	var peakMS float32
	for i, rec := range snap.frames {
		bMS := durMS(rec.Phases[probe.PhaseBuild])
		lMS := durMS(rec.Phases[probe.PhaseLayout])
		cmMS := durMS(rec.Phases[probe.PhaseCommit])
		cpMS := durMS(rec.Phases[probe.PhaseCompile])
		encMS := durMS(rec.Phases[probe.PhaseGPUEncode])
		presMS := durMS(rec.Phases[probe.PhaseGPUPresent])
		sum := bMS + lMS + cmMS + cpMS + encMS + presMS
		peakMS = max(peakMS, max(sum, durMS(rec.Total)))
		id := rec.Frame
		if id == 0 {
			id = rec.Seq
		}
		samples[i] = control.BarSample{
			ID:    id,
			Label: fmt.Sprintf("F%d", id),
			Segments: []control.BarSegment{
				{Value: bMS, Color: ColIce, Label: "Build"},
				{Value: lMS, Color: ColViolet, Label: "Layout"},
				{Value: cmMS, Color: ColBlue, Label: "Commit"},
				{Value: cpMS, Color: ColAmber, Label: "Compile"},
				{Value: encMS, Color: ColEmerald, Label: "GPU Enc"},
				{Value: presMS, Color: ColOrange, Label: "Present"},
			},
		}
		if rec.Flags&probe.FrameFlagJank != 0 || jankSeqByIdx[i] != 0 {
			markers = append(markers, control.TimelineMarker{
				Index: i,
				Color: ColCoral,
				Label: fmt.Sprintf("Jank F%d", id),
			})
		}
	}

	chartMax := max(float32(20.0), peakMS*1.15)
	minSpan := 8.0
	maxSpan := float64(max(len(samples), 8))
	dragTool := control.TimelineDragPan
	if st.TimelineTool != nil {
		dragTool = st.TimelineTool.Peek()
	}
	var activeSel control.TimelineSelection
	if st.TimelineSelection != nil {
		activeSel = st.TimelineSelection.Peek().Normalized(len(snap.frames))
	}

	ui.Col(c.KeyStr("hist-sec")).W(ui.Fill).H(ui.Hug).
		Bg(ColPlate).
		Pad(ui.PadXY(10, 8)).
		Gap(6).
		Body(func() {
			control.TimelineChart(c.KeyStr("chart"), samples, st.TimelineViewport, func(c *ui.Ctx, parts control.TimelineChartParts) {
				parts.Canvas.
					W(ui.Fill).
					H(ui.Px(172)).
					Bg(ColWell).
					Radius(CtrlRadius).
					Border(ui.Border{Width: 1, Color: ColHairline})
			}, control.TimelineChartOpts{
				MaxValue:       chartMax,
				MinSpan:        minSpan,
				MaxSpan:        maxSpan,
				BarGap:         1,
				Radius:         1.5,
				SelectedIndex:  selFrameIdx,
				DragTool:       dragTool,
				Selection:      activeSel,
				SelectionColor: ColIce.WithAlpha(0.20),
				SelectedColor:  ColIceFill,
				HoverColor:     ui.RGBA(1, 1, 1, 0.14),
				CrosshairColor: ColIce.WithAlpha(0.70),
				RulerBg:        ColChrome,
				MinimapBg:      ColPlate,
				TextColor:      ColTextMuted,
				AccentColor:    ColIce,
				ShowRuler:      true,
				ShowMinimap:    true,
				Thresholds: []control.ThresholdLine{
					{Value: 16.6, Color: ColCoral, Label: "16.6ms (60fps)"},
					{Value: 8.3, Color: ColAmber, Label: "8.3ms (120fps)"},
				},
				Markers: markers,
				Label:   "Interactive Frame Timeline",
				TestID:  "perf-frame-histogram",
				OnHover: func(idx int) {
					if hoveredHistIdx != nil && hoveredHistIdx.Peek() != idx {
						hoveredHistIdx.Set(idx)
					}
				},
				OnSelect: func(idx int) {
					st.SelectedPerfFrame.Set(idx)
					if seq := jankSeqByIdx[idx]; seq != 0 && st.SelectedJankSeq != nil {
						st.SelectedJankSeq.Set(seq)
					}
				},
				OnSelectionChange: func(sel control.TimelineSelection) {
					if st.TimelineSelection != nil {
						st.TimelineSelection.Set(sel)
					}
				},
				OnMarkerClick: func(markerIdx, sampleIdx int) {
					_ = markerIdx
					st.SelectedPerfFrame.Set(sampleIdx)
					if seq := jankSeqByIdx[sampleIdx]; seq != 0 {
						st.SelectJank(seq)
					}
				},
				OnViewportChange: func(vp control.TimelineViewport) {
					st.SyncTimelineViewport(vp)
				},
			})

			if activeSel.Active && activeSel.End < len(snap.frames) {
				renderTimelineSelectionBar(c, st, snap.frames, activeSel)
			}

			renderPhaseLegendWrap(c)
			ui.Text(c.KeyStr("hint"), "Drag to pan (Shift+Drag or Select tool for range) · Wheel to zoom · Minimap to scrub", StyleMonoSmall()).
				W(ui.Fill).Fg(ColTextDim).NoWrap(true).Truncate(ui.TruncateEnd)
		})
	_ = subView
}

func renderTimelineSelectionBar(c *ui.Ctx, st *Store, frames []probe.FrameRecord, sel control.TimelineSelection) {
	slice := frames[sel.Start : sel.End+1]
	if len(slice) == 0 {
		return
	}
	var sum, maxV float32
	janks := 0
	vals := make([]float32, len(slice))
	for i, rec := range slice {
		v := frameTotalMS(rec)
		vals[i] = v
		sum += v
		if v > maxV {
			maxV = v
		}
		if rec.Flags&probe.FrameFlagJank != 0 || v > 16.6 {
			janks++
		}
	}
	slices.Sort(vals)
	avgV := sum / float32(len(slice))
	p95V := vals[min(int(float64(len(vals)-1)*0.95), len(vals)-1)]

	jankCol := ColEmerald
	if janks > 0 {
		jankCol = ColCoral
	}

	ui.Wrap(c.KeyStr("sel-bar")).W(ui.Fill).H(ui.Hug).
		Bg(ColIceFill.WithAlpha(0.55)).
		Pad(ui.PadXY(8, 5)).
		Gap(6).
		Radius(CtrlRadius).
		Border(ui.Border{Width: 1, Color: ColIce.WithAlpha(0.5)}).
		Align(ui.AlignSpaceBetween, ui.AlignCenter).
		Access(ui.Access{
			Role:   input.RoleGroup,
			Label:  "Timeline Range Selection",
			TestID: "perf-selection-bar",
		}).
		Body(func() {
			ui.Wrap(c.KeyStr("stats")).Gap(8).Align(ui.AlignStart, ui.AlignCenter).Body(func() {
				DevBadge(c.KeyStr("rng"), fmt.Sprintf("Slice %d..%d (%df)", sel.Start+1, sel.End+1, len(slice)), ColIce, ColChrome, ColIce.WithAlpha(0.5))
				renderMonoKV(c.KeyStr("avg"), "Avg", fmt.Sprintf("%.2fms", avgV), ColTextStrong)
				renderMonoKV(c.KeyStr("p95"), "P95", fmt.Sprintf("%.2fms", p95V), frameBudgetColor(p95V))
				renderMonoKV(c.KeyStr("max"), "Max", fmt.Sprintf("%.2fms", maxV), frameBudgetColor(maxV))
				renderMonoKV(c.KeyStr("tot"), "Sum", fmt.Sprintf("%.1fms", sum), ColTextMuted)
				renderMonoKV(c.KeyStr("jnk"), "Jank", strconv.Itoa(janks), jankCol)
			})
			ui.Row(c.KeyStr("acts")).Gap(4).Align(ui.AlignEnd, ui.AlignCenter).Body(func() {
				DevButton(c.KeyStr("zoom"), "Zoom Slice", BtnPrimary, DevButtonOpts{
					Icon:      icon.ZoomIn,
					HasIcon:   true,
					Compact:   true,
					TestID:    "perf-sel-zoom",
					AriaLabel: "Zoom Timeline to Selected Range",
				}, func() {
					st.SyncTimelineViewport(control.TimelineViewport{
						Start:      float64(sel.Start),
						Span:       max(float64(sel.Count()), 8),
						FollowLive: false,
					})
				})
				DevButton(c.KeyStr("exp"), "Export", BtnSecondary, DevButtonOpts{
					Icon:      icon.Copy,
					HasIcon:   true,
					Compact:   true,
					TestID:    "perf-sel-export",
					AriaLabel: "Export Selected Range JSON",
				}, func() {
					_, _ = st.ExportPerfTraceJSON()
				})
				DevIconButton(c.KeyStr("clr"), icon.Close, BtnQuiet, DevButtonOpts{
					Compact:   true,
					TestID:    "perf-sel-clear",
					AriaLabel: "Clear Timeline Selection",
				}, func() {
					if st.TimelineSelection != nil {
						st.TimelineSelection.Set(control.TimelineSelection{})
					}
				})
			})
		})
}

func renderPhaseLegendWrap(c *ui.Ctx) {
	items := []struct {
		label string
		col   ui.Color
	}{
		{"Build", ColIce},
		{"Layout", ColViolet},
		{"Commit", ColBlue},
		{"Compile", ColAmber},
		{"GPU Enc", ColEmerald},
		{"Present", ColOrange},
		{"16.6ms", ColCoral},
		{"8.3ms", ColAmber},
	}
	ui.Wrap(c.KeyStr("legend")).W(ui.Fill).H(ui.Hug).Gap(8).
		Align(ui.AlignStart, ui.AlignCenter).
		Body(func() {
			for i, it := range items {
				it := it
				ui.Row(c.KeyInt(i)).H(ui.Hug).Gap(4).Align(ui.AlignStart, ui.AlignCenter).Body(func() {
					ui.Box(c).Size(ui.Px(6), ui.Px(6)).Radius(2).Bg(it.col)
					ui.Text(c, it.label, StyleMonoSmall()).Fg(ColTextMuted).NoWrap(true)
				})
			}
		})
}

func renderTimelineBreakdownAndJank(
	c *ui.Ctx,
	st *Store,
	subView *ui.State[perfSubView],
	snap perfSnapshot,
	hoveredIdx, selFrameIdx int,
	vpW float32,
) {
	renderInspectedFrameStrip(c, st, subView, snap, snap.frames, hoveredIdx, selFrameIdx, vpW)
	HairlineH(c.KeyStr("brk-sep"))
	ui.Box(c.KeyStr("jank-pad")).W(ui.Fill).H(ui.Hug).Bg(ColWell).Pad(ui.PadXY(10, 10)).Body(func() {
		renderJankTriageSection(c, st, subView, snap)
	})
}

func renderInspectedFrameStrip(
	c *ui.Ctx,
	st *Store,
	subView *ui.State[perfSubView],
	snap perfSnapshot,
	frames []probe.FrameRecord,
	hoveredIdx, selectedIdx int,
	vpW float32,
) {
	// Fixed-height 2-row breakdown strip: hovering frames with varying flags causes 0px vertical reflow.
	renderPhaseCell := func(key, name, val string, col ui.Color) {
		ui.Row(c.KeyStr(key)).W(ui.Flex(1)).MinW(ui.Px(0)).H(ui.Px(18)).Gap(3).Align(ui.AlignStart, ui.AlignCenter).Body(func() {
			ui.Box(c.KeyStr("d")).Size(ui.Px(5), ui.Px(5)).Radius(2.5).Bg(col).Shrink(0)
			ui.Text(c.KeyStr("k"), name, StyleMonoSmall()).Fg(ColTextDim).NoWrap(true).Shrink(0)
			ui.Text(c.KeyStr("v"), val, StyleMonoSmall()).Fg(col).NoWrap(true).Truncate(ui.TruncateEnd).Shrink(1).MinW(ui.Px(0))
		})
	}

	if len(frames) == 0 {
		ui.Box(c.KeyStr("empty-strip")).W(ui.Fill).H(ui.Px(34)).
			Bg(ColChrome).Pad(ui.PadXY(10, 6)).
			Access(ui.Access{
				Role:   input.RoleGroup,
				Label:  "Inspected Frame Breakdown",
				TestID: "perf-frame-breakdown",
			}).
			Body(func() {
				ui.Row(c.KeyStr("r1")).Fill().Gap(6).Align(ui.AlignSpaceBetween, ui.AlignCenter).Body(func() {
					ui.Text(c, "No frames recorded yet — interact with app.", StyleMonoSmall()).
						Fg(ColTextDim).NoWrap(true).Truncate(ui.TruncateEnd).Shrink(1).MinW(ui.Px(0))
					ui.Row(c.KeyStr("q")).Gap(4).Shrink(0).Body(func() {
						renderQuickSubButtons(c, st, subView, true)
					})
				})
			})
		return
	}

	idx := len(frames) - 1
	tag := "LATEST"
	tagCol := ColTextMuted
	if hoveredIdx >= 0 && hoveredIdx < len(frames) {
		idx = hoveredIdx
		tag = "HOVER"
		tagCol = ColIce
	} else if selectedIdx >= 0 && selectedIdx < len(frames) {
		idx = selectedIdx
		tag = "SELECT"
		tagCol = ColViolet
	}

	rec := frames[idx]
	totalMS := frameTotalMS(rec)
	totCol := frameBudgetColor(totalMS)
	capID, hasCap := findCaptureForFrame(rec, snap.jank, snap.captures)

	meta := fmt.Sprintf("#%d · %.2fms", rec.Frame, totalMS)
	if rec.Wake != probe.WakeNone {
		meta += " · " + rec.Wake.String()
	}
	if rec.RebuiltScopes > 0 {
		meta += fmt.Sprintf(" · S:%d", rec.RebuiltScopes)
	}
	if rec.RootRebuild {
		meta += " · Root"
	}

	// Fixed-height breakdown strip keyed strictly by viewport width so hovering across frames has 0px reflow.
	ui.Box(c.KeyStr("strip")).W(ui.Fill).H(ui.Hug).
		Bg(ColChrome).
		Pad(ui.PadXY(10, 6)).
		Access(ui.Access{
			Role:   input.RoleGroup,
			Label:  "Inspected Frame Breakdown",
			TestID: "perf-frame-breakdown",
		}).
		Body(func() {
			if vpW >= 660 {
				ui.Row(c.KeyStr("r1")).W(ui.Fill).H(ui.Px(22)).Gap(6).Align(ui.AlignSpaceBetween, ui.AlignCenter).Body(func() {
					ui.Row(c.KeyStr("l")).Gap(6).Align(ui.AlignStart, ui.AlignCenter).Shrink(1).MinW(ui.Px(0)).Body(func() {
						DevBadge(c, tag, tagCol, ColWell, tagCol.WithAlpha(0.45)).Shrink(0)
						ui.Text(c.KeyStr("meta"), meta, StyleMonoSmall()).Fg(totCol).NoWrap(true).Shrink(0)
						ui.Text(c.KeyStr("phases"),
							fmt.Sprintf("B:%.1f L:%.1f C:%.1f S:%.1f E:%.1f P:%.1f",
								durMS(rec.Phases[probe.PhaseBuild]),
								durMS(rec.Phases[probe.PhaseLayout]),
								durMS(rec.Phases[probe.PhaseCommit]),
								durMS(rec.Phases[probe.PhaseCompile]),
								durMS(rec.Phases[probe.PhaseGPUEncode]),
								durMS(rec.Phases[probe.PhaseGPUPresent])),
							StyleMonoSmall()).Fg(ColTextMuted).NoWrap(true).Truncate(ui.TruncateEnd).Shrink(1).MinW(ui.Px(0))
					})
					ui.Row(c.KeyStr("r")).Gap(4).Align(ui.AlignEnd, ui.AlignCenter).Shrink(0).Body(func() {
						if hasCap {
							DevButton(c.KeyStr("jump-cap"), fmt.Sprintf("Cap #%d", capID), BtnToggle, DevButtonOpts{
								Icon:      icon.Film,
								HasIcon:   true,
								Compact:   true,
								Active:    true,
								Accent:    ColIce,
								Fill:      ColIceFill,
								TestID:    "perf-frame-jump-capture",
								AriaLabel: fmt.Sprintf("Inspect Capture #%d", capID),
							}, func() {
								st.JumpToCapture(capID)
								subView.Set(perfSubScrubber)
							})
						}
						renderQuickSubButtons(c, st, subView, hasCap)
					})
				})
				return
			}
			ui.Col(c.KeyStr("col2")).W(ui.Fill).H(ui.Px(46)).Gap(4).Body(func() {
				ui.Row(c.KeyStr("r1")).W(ui.Fill).H(ui.Px(22)).Gap(6).Align(ui.AlignSpaceBetween, ui.AlignCenter).Body(func() {
					ui.Row(c.KeyStr("l")).Gap(6).Align(ui.AlignStart, ui.AlignCenter).Shrink(1).MinW(ui.Px(0)).Body(func() {
						DevBadge(c, tag, tagCol, ColWell, tagCol.WithAlpha(0.45)).Shrink(0)
						ui.Text(c.KeyStr("meta"), meta, StyleMonoSmall()).Fg(totCol).NoWrap(true).Truncate(ui.TruncateEnd).Shrink(1).MinW(ui.Px(0))
					})
					ui.Row(c.KeyStr("r")).Gap(4).Align(ui.AlignEnd, ui.AlignCenter).Shrink(0).Body(func() {
						if hasCap {
							DevButton(c.KeyStr("jump-cap"), fmt.Sprintf("#%d", capID), BtnToggle, DevButtonOpts{
								Icon:      icon.Film,
								HasIcon:   true,
								Compact:   true,
								Active:    true,
								Accent:    ColIce,
								Fill:      ColIceFill,
								TestID:    "perf-frame-jump-capture",
								AriaLabel: fmt.Sprintf("Inspect Capture #%d", capID),
							}, func() {
								st.JumpToCapture(capID)
								subView.Set(perfSubScrubber)
							})
						}
						renderQuickSubButtons(c, st, subView, true)
					})
				})
				ui.Row(c.KeyStr("r2")).W(ui.Fill).H(ui.Px(20)).Gap(4).Body(func() {
					renderPhaseCell("b", "B", fmt.Sprintf("%.1f", durMS(rec.Phases[probe.PhaseBuild])), ColIce)
					renderPhaseCell("l", "L", fmt.Sprintf("%.1f", durMS(rec.Phases[probe.PhaseLayout])), ColViolet)
					renderPhaseCell("cm", "C", fmt.Sprintf("%.1f", durMS(rec.Phases[probe.PhaseCommit])), ColBlue)
					renderPhaseCell("cp", "S", fmt.Sprintf("%.1f", durMS(rec.Phases[probe.PhaseCompile])), ColAmber)
					renderPhaseCell("ge", "E", fmt.Sprintf("%.1f", durMS(rec.Phases[probe.PhaseGPUEncode])), ColEmerald)
					renderPhaseCell("gp", "P", fmt.Sprintf("%.1f", durMS(rec.Phases[probe.PhaseGPUPresent])), ColOrange)
				})
			})
		})
}

func renderQuickSubButtons(c *ui.Ctx, st *Store, subView *ui.State[perfSubView], iconCompact bool) {
	l1Lbl, scrubLbl, pixLbl := "L1", "Scrub", "Pixel"
	if iconCompact {
		l1Lbl, scrubLbl, pixLbl = "", "", ""
	}
	DevButton(c.KeyStr("go-l1"), l1Lbl, BtnQuiet, DevButtonOpts{
		Icon:      icon.Cpu,
		HasIcon:   true,
		Compact:   true,
		TestID:    "perf-quick-l1",
		AriaLabel: "Open L1 Runtime",
	}, func() {
		st.JumpToL1()
	})
	DevButton(c.KeyStr("go-scrub"), scrubLbl, BtnQuiet, DevButtonOpts{
		Icon:      icon.Film,
		HasIcon:   true,
		Compact:   true,
		TestID:    "perf-quick-scrubber",
		AriaLabel: "Open Scrubber",
	}, func() {
		subView.Set(perfSubScrubber)
	})
	DevButton(c.KeyStr("go-pixel"), pixLbl, BtnQuiet, DevButtonOpts{
		Icon:      icon.Target,
		HasIcon:   true,
		Compact:   true,
		TestID:    "perf-quick-pixel",
		AriaLabel: "Open Pixel X-Ray",
	}, func() {
		subView.Set(perfSubPixel)
	})
}
