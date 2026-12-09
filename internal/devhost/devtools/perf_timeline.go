package devtools

import (
	"fmt"
	"slices"

	"github.com/ekesti/etch/kit/control"
	"github.com/ekesti/etch/kit/icon"
	"github.com/ekesti/etch/kit/pane"
	"github.com/ekesti/etch/rt/probe"
	"github.com/ekesti/etch/rt/probe/ctl"
	"github.com/ekesti/etch/ui"
)

func init() {
	RegisterPerfTab(renderPerfTab)
}

type perfSnapshot struct {
	frames    []probe.FrameRecord
	hostTimes map[uint64]ctl.HostFrameTiming
	janks     ctl.JankBundleResult
	captures  []ctl.FrameCaptureSummary
	activeCap ctl.FrameCaptureSummary
	dump      ctl.FrameCaptureDump
	xray      ctl.XrayBundle
	l1        ctl.L1Bundle
	tasks     ctl.TasksResult
	pixel     ctl.ExplainPixelResult
	atlas     AtlasSnapshot
}

var (
	renderXraySubViewFn  = func(c *ui.Ctx, st *Store, snap perfSnapshot) { renderSubPlaceholder(c, "X-Ray") }
	renderPixelSubViewFn = func(c *ui.Ctx, st *Store, snap perfSnapshot) { renderSubPlaceholder(c, "Pixel Inspector") }
	renderTasksSubViewFn = func(c *ui.Ctx, st *Store, snap perfSnapshot) { renderSubPlaceholder(c, "Tasks") }
	renderAtlasSubViewFn = func(c *ui.Ctx, st *Store, snap perfSnapshot) { renderSubPlaceholder(c, "Atlas") }
)

func renderSubPlaceholder(c *ui.Ctx, title string) {
	ui.Box(c).Fill().Center().Body(func() {
		ui.Text(c, title+" loading…", StyleMuted()).Fg(ColTextMuted)
	})
}

var perfSubTabs = []string{"timeline", "scrubber", "jank", "xray", "pixel", "tasks", "atlas"}

func perfSubLabel(k string) string {
	switch k {
	case "timeline":
		return "Timeline"
	case "scrubber":
		return "Scrubber"
	case "jank":
		return "Jank"
	case "xray":
		return "X-Ray"
	case "pixel":
		return "Pixel"
	case "tasks":
		return "Tasks"
	case "atlas":
		return "Atlas"
	default:
		return k
	}
}

func renderPerfTab(c *ui.Ctx, st *Store) {
	_ = st.Rev.Get(c)
	sub := st.PerfSubView.Get(c)
	recording := st.PerfRecording.Get(c)
	selFrame := st.SelectedPerfFrame.Get(c)
	selCapIdx := st.SelectedCaptureIdx.Get(c)
	scrubItem := st.ScrubMaxItem.Get(c)
	scrubSpan := st.ScrubMaxSpan.Get(c)

	st.mu.RLock()
	snap := perfSnapshot{
		frames:    slices.Clone(st.Frames),
		hostTimes: st.HostTimings,
		janks:     st.JankBundle,
		captures:  slices.Clone(st.Captures),
		activeCap: st.ActiveCapture,
		dump:      st.ActiveDump,
		xray:      st.Xray,
		l1:        st.L1State,
		tasks:     st.Tasks,
		pixel:     st.PixelExplain,
		atlas:     st.Atlas,
	}
	st.mu.RUnlock()

	ui.Col(c).Fill().Body(func() {
		// Sub-view switcher & Perf action toolbar.
		ui.Row(c).
			W(ui.Fill).
			H(ui.Px(SubbarH)).
			Bg(ColChrome).
			PadXY(8, 0).
			Gap(6).
			Align(ui.AlignSpaceBetween, ui.AlignCenter).
			Body(func() {
				DevSegmented(c, st.PerfSubView, perfSubTabs, perfSubLabel, nil,
					func(k string) string { return "devtools-perf-sub-" + k },
					"devtools-perf-subtabs",
					"Performance Sub-Views",
					true,
					func(k string) {
						if k == "tasks" {
							st.RefreshMask(RefreshMaskTasks)
						} else if k == "xray" || k == "scrubber" {
							st.RefreshMask(RefreshMaskPerf)
						}
					},
				)

				ToolbarGroup(c, func() {
					ico := icon.Pause
					if !recording {
						ico = icon.Play
					}
					DevIconButton(c, ico, BtnToggle, DevButtonOpts{
						Compact:   true,
						Active:    recording,
						Accent:    ColEmerald,
						TestID:    "devtools-perf-record-btn",
						AriaLabel: "Toggle Frame Recording",
					}, func() {
						st.PerfRecording.Set(!st.PerfRecording.Peek())
					})
					DevIconButton(c, icon.Camera, BtnSecondary, DevButtonOpts{
						Compact:   true,
						TestID:    "devtools-perf-snap-btn",
						AriaLabel: "Capture Frame Snapshot",
					}, func() {
						_ = st.CaptureSnapshotNow()
					})
					DevButton(c, "Export", BtnQuiet, DevButtonOpts{
						Icon:      icon.Copy,
						HasIcon:   true,
						Compact:   true,
						TestID:    "devtools-perf-export-btn",
						AriaLabel: "Export Perf Trace JSON",
					}, func() {
						_, _ = st.ExportPerfTraceJSON()
					})
				})
			})

		HairlineH(c)

		ui.Box(c).W(ui.Fill).H(ui.Flex(1)).MinH(ui.Px(0)).Body(func() {
			switch sub {
			case "scrubber":
				renderScrubberSubView(c, st, snap, selCapIdx, scrubItem, scrubSpan)
			case "jank":
				renderJankSubView(c, st, snap)
			case "xray":
				renderXraySubViewFn(c, st, snap)
			case "pixel":
				renderPixelSubViewFn(c, st, snap)
			case "tasks":
				renderTasksSubViewFn(c, st, snap)
			case "atlas":
				renderAtlasSubViewFn(c, st, snap)
			default:
				renderTimelineSubView(c, st, snap, selFrame)
			}
		})
	})
}

func renderTimelineSubView(c *ui.Ctx, st *Store, snap perfSnapshot, selIdx int) {
	scrollSt := ui.UseScrollState(c)
	tool := st.TimelineTool.Get(c)
	sel := st.TimelineSelection.Get(c)

	samples := make([]control.BarSample, len(snap.frames))
	var maxMS float32 = 16.7
	var sumNS int64
	var maxNS int64
	for i, f := range snap.frames {
		if f.Total.Nanoseconds() > maxNS {
			maxNS = f.Total.Nanoseconds()
		}
		sumNS += f.Total.Nanoseconds()

		buildMS := float32(f.Phases[probe.PhaseBuild]) / 1e6
		layoutMS := float32(f.Phases[probe.PhaseLayout]) / 1e6
		compMS := float32(f.Phases[probe.PhaseCompile]) / 1e6
		animMS := float32(f.Phases[probe.PhaseAnimate]) / 1e6
		rendMS := float32(f.Phases[probe.PhaseGPUEncode]+f.Phases[probe.PhaseGPUPresent]) / 1e6
		totMS := buildMS + layoutMS + compMS + animMS + rendMS
		if totMS <= 0 && f.Total > 0 {
			totMS = float32(f.Total) / 1e6
			rendMS = totMS
		}
		if totMS > maxMS {
			maxMS = totMS
		}
		samples[i] = control.BarSample{
			ID:    f.Seq,
			Label: fmt.Sprintf("F%d", f.Seq),
			Segments: []control.BarSegment{
				{Value: buildMS, Color: ColIce, Label: "Build"},
				{Value: layoutMS, Color: ColViolet, Label: "Layout"},
				{Value: compMS, Color: ColAmber, Label: "Compile"},
				{Value: animMS, Color: ColBlue, Label: "Animate"},
				{Value: rendMS, Color: ColEmerald, Label: "GPU/Present"},
			},
		}
	}

	avgMS := 0.0
	if len(snap.frames) > 0 {
		avgMS = float64(sumNS) / float64(len(snap.frames)) / 1e6
	}

	pane.ScrollArea(c, scrollSt, func(c *ui.Ctx) {
		ui.Col(c).W(ui.Fill).H(ui.Hug).PadAll(10).Gap(10).Body(func() {
			ui.Row(c).W(ui.Fill).H(ui.Hug).Gap(6).Body(func() {
				DevMetricCell(c, "FRAMES", fmt.Sprintf("%d", len(snap.frames)), ColIce)
				DevMetricCell(c, "MEAN FRAME", fmt.Sprintf("%.2f ms", avgMS), ColEmerald)
				DevMetricCell(c, "PEAK FRAME", fmt.Sprintf("%.2f ms", float64(maxNS)/1e6), ColAmber)
				DevMetricCell(c, "JANK COUNT", fmt.Sprintf("%d", len(snap.janks.Frames)), ColCoral)
			})

			DevCard(c, "FRAME TIMELINE (8.3ms · 16.7ms)", icon.Activity, true, func() {
				ToolbarGroup(c, func() {
					panAct := tool == control.TimelineDragPan
					DevButton(c, "Pan", BtnToggle, DevButtonOpts{
						Compact:   true,
						Active:    panAct,
						TestID:    "perf-tool-pan",
						AriaLabel: "Pan timeline tool",
					}, func() { st.TimelineTool.Set(control.TimelineDragPan) })
					DevButton(c, "Range", BtnToggle, DevButtonOpts{
						Compact:   true,
						Active:    !panAct,
						TestID:    "perf-tool-range",
						AriaLabel: "Select range tool",
					}, func() { st.TimelineTool.Set(control.TimelineDragSelect) })
				})
			}, func() {
				if len(samples) == 0 {
					ui.Text(c, "Waiting for probe frame samples…", StyleMuted()).Fg(ColTextDim)
					return
				}
				control.TimelineChart(c, samples, st.TimelineViewport, func(c *ui.Ctx, tp control.TimelineChartParts) {
					tp.Root.W(ui.Fill).H(ui.Px(168)).Body(func() {
						tp.Canvas.Fill()
					})
				}, control.TimelineChartOpts{
					MaxValue:       maxMS * 1.1,
					BarGap:         1,
					Radius:         1.5,
					SelectedIndex:  selIdx,
					DragTool:       tool,
					Selection:      sel,
					SelectionColor: ColIce.WithAlpha(0.24),
					SelectedColor:  ColTextStrong,
					HoverColor:     ColHover,
					CrosshairColor: ColIce,
					RulerBg:        ColWell,
					MinimapBg:      ColChrome,
					TextColor:      ColTextMuted,
					AccentColor:    ColIce,
					ShowRuler:      true,
					ShowMinimap:    true,
					Thresholds: []control.ThresholdLine{
						{Value: 8.33, Color: ColEmerald.WithAlpha(0.55), Label: "120Hz"},
						{Value: 16.67, Color: ColCoral.WithAlpha(0.65), Label: "60Hz"},
					},
					OnSelect: func(idx int) {
						st.SelectedPerfFrame.Set(idx)
					},
					OnSelectionChange: func(ns control.TimelineSelection) {
						st.TimelineSelection.Set(ns)
					},
				})
			})

			if selIdx >= 0 && selIdx < len(snap.frames) {
				f := snap.frames[selIdx]
				DevCard(c, fmt.Sprintf("SELECTED FRAME #%d", f.Seq), icon.Cpu, true, nil, func() {
					DevKVRow(c, "Total / Budget", fmt.Sprintf("%.2f ms / %.2f ms (skipped=%v)",
						float64(f.Total)/1e6, float64(f.FrameBudget)/1e6, f.Skipped), ColTextStrong)
					DevKVRow(c, "Phases (B / L / C / G)", fmt.Sprintf("%.2f / %.2f / %.2f / %.2f ms",
						float64(f.Phases[probe.PhaseBuild])/1e6,
						float64(f.Phases[probe.PhaseLayout])/1e6,
						float64(f.Phases[probe.PhaseCompile])/1e6,
						float64(f.Phases[probe.PhaseGPUEncode]+f.Phases[probe.PhaseGPUPresent])/1e6), ColIce)
					DevKVRow(c, "GPUScene Counts", fmt.Sprintf("items=%d · params=%d · xforms=%d · glyph_runs=%d · draws=%d",
						f.ItemCount, f.ParamCount, f.TransformCount, f.GlyphRunCount, f.Draws), ColEmerald)
					if ht, ok := snap.hostTimes[f.Seq]; ok {
						DevKVRow(c, "Process A Host", fmt.Sprintf("decode=%.2fms · render=%.2fms · present=%.2fms · draws=%d",
							float64(ht.HostDecodeNS)/1e6, float64(ht.HostRenderAppNS)/1e6, float64(ht.HostPresentNS)/1e6, ht.HostDraws), ColAmber)
					}
				})
			}
		})
	}).Fill()
}
