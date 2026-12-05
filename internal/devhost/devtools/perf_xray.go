package devtools

import (
	"fmt"
	"math"
	"strconv"
	"strings"
	"time"

	"github.com/ekesti/etch/gfx/geom"
	"github.com/ekesti/etch/kit/control"
	"github.com/ekesti/etch/kit/nav"
	"github.com/ekesti/etch/kit/pane"
	"github.com/ekesti/etch/rt/probe"
	"github.com/ekesti/etch/rt/probe/ctl"
	"github.com/ekesti/etch/sys/input"
	"github.com/ekesti/etch/ui"
)

func init() {
	RegisterPerfTab(renderPerfXRayTab)
}

type perfSubView string

const (
	perfSubTimeline perfSubView = "timeline"
	perfSubAtlas    perfSubView = "atlas"
)

type perfSnapshot struct {
	frames    []probe.FrameRecord
	jank      ctl.JankBundleResult
	captures  []ctl.FrameCaptureSummary
	activeCap ctl.FrameCaptureSummary
	pixel     ctl.ExplainPixelResult
	nodes     []ui.DevNodeInfo
	lastErr   string
}

func snapshotPerfStore(st *Store) perfSnapshot {
	st.mu.RLock()
	defer st.mu.RUnlock()

	var snap perfSnapshot
	if len(st.Frames) > 0 {
		snap.frames = make([]probe.FrameRecord, len(st.Frames))
		copy(snap.frames, st.Frames)
	}
	snap.jank = st.JankBundle
	if len(st.JankBundle.Frames) > 0 {
		snap.jank.Frames = make([]ctl.JankFrameEntry, len(st.JankBundle.Frames))
		copy(snap.jank.Frames, st.JankBundle.Frames)
	}
	if len(st.Captures) > 0 {
		snap.captures = make([]ctl.FrameCaptureSummary, len(st.Captures))
		copy(snap.captures, st.Captures)
	}
	snap.activeCap = st.ActiveCapture
	snap.pixel = st.PixelExplain
	if len(st.Nodes) > 0 {
		snap.nodes = make([]ui.DevNodeInfo, len(st.Nodes))
		copy(snap.nodes, st.Nodes)
	}
	snap.lastErr = st.LastError
	return snap
}

func renderPerfXRayTab(c *ui.Ctx, st *Store) {
	if c == nil || st == nil {
		return
	}
	_ = st.Rev.Get(c)
	selFrameIdx := st.SelectedPerfFrame.Get(c)
	selCapIdx := st.SelectedCaptureIdx.Get(c)
	scrubPrim := st.ScrubMaxPrim.Get(c)
	scrubBatch := st.ScrubMaxBatch.Get(c)

	snap := snapshotPerfStore(st)

	subView := ui.Use(c, func() *ui.State[perfSubView] {
		return ui.NewState(perfSubTimeline)
	})
	activeSub := subView.Get(c)

	ui.Col(c).W(ui.Fill).H(ui.Fill).Bg(ColWell).
		Access(ui.Access{
			Role:   input.RoleGroup,
			Label:  "Performance & X-Ray Workbench",
			TestID: "perf-xray-tab",
		}).
		Body(func() {
			// Top workbench sub-view toolbar.
			ui.Row(c.KeyStr("topbar")).W(ui.Fill).H(ui.Px(38)).
				Bg(ColChrome).
				Pad(ui.PadXY(10, 5)).
				Align(ui.AlignSpaceBetween, ui.AlignCenter).
				Body(func() {
					renderPerfSubViewToggle(c, subView)

					ui.Row(c).H(ui.Hug).Gap(6).Align(ui.AlignEnd, ui.AlignCenter).Body(func() {
						Chip(c, fmt.Sprintf("%d frames", len(snap.frames)), ColTextMuted, ColWell)
						jankCol, jankBg := ColEmerald, ColEmeraldFill
						if len(snap.jank.Frames) > 0 {
							jankCol, jankBg = ColCoral, ColCoralFill
						}
						Chip(c, fmt.Sprintf("%d janks", len(snap.jank.Frames)), jankCol, jankBg)
						Chip(c, fmt.Sprintf("%d captures", len(snap.captures)), ColIce, ColIceSoft)
						control.Button(c.KeyStr("refresh"), func() {
							_ = st.RefreshPerf()
						}, control.ButtonOpts{
							Label:  "Refresh",
							TestID: "perf-refresh-btn",
						}).
							H(ui.Px(24)).
							Pad(ui.PadXY(8, 0)).
							Radius(4).
							Bg(ColActive).
							HoverBg(ColHover).
							Border(ui.Border{Width: 1, Color: ColBorder}).
							Align(ui.AlignCenter, ui.AlignCenter).
							Body(func() {
								ui.Text(c, "Refresh", StyleMonoSmall()).Fg(ColText).NoWrap(true)
							})
					})
				})
			HairlineH(c)

			if snap.lastErr != "" {
				ui.Row(c.KeyStr("err")).W(ui.Fill).H(ui.Hug).
					Bg(ColCoralFill).
					Pad(ui.PadXY(10, 4)).
					Body(func() {
						ui.Text(c, snap.lastErr, StyleMonoSmall()).Fg(ColCoral)
					})
				HairlineH(c)
			}

			perfScroll := ui.Use(c.KeyStr("perf-scroll"), func() *ui.ScrollState {
				return ui.NewScrollState()
			})

			pane.ScrollArea(c.KeyStr("scroll"), perfScroll, func(c *ui.Ctx) {
				ui.Col(c.KeyStr("body")).W(ui.Fill).H(ui.Hug).
					Pad(ui.PadAll(10)).
					Gap(10).
					Body(func() {
						if activeSub == perfSubAtlas {
							renderAtlasPanel(c, st)
							return
						}
						renderFrameHistogramSection(c, st, snap, selFrameIdx)
						renderJankTriageSection(c, st, snap)
						renderCaptureScrubberSection(c, st, snap, selCapIdx, scrubPrim, scrubBatch)
						renderPixelXRaySection(c, st, snap)
					})
			}, pane.ScrollAreaOpts{
				Axes:          ui.ScrollVertical,
				ScrollbarSize: 7,
				Label:         "Performance & X-Ray Scroll",
				TestID:        "perf-xray-scroll",
				RenderVBar:    devScrollVBar,
			}).W(ui.Fill).H(ui.Flex(1))
		})
}

func renderPerfSubViewToggle(c *ui.Ctx, subView *ui.State[perfSubView]) {
	items := []perfSubView{perfSubTimeline, perfSubAtlas}
	nav.Segmented(c.KeyStr("subview"), subView, items, func(c *ui.Ctx, parts nav.SegmentedParts[perfSubView]) {
		parts.Root.
			H(ui.Px(26)).
			Pad(ui.PadAll(2)).
			Gap(2).
			Radius(5).
			Bg(ColWell).
			Border(ui.Border{Width: 1, Color: ColHairline})
		parts.Indicator.
			Radius(4).
			Bg(ColActive).
			Border(ui.Border{Width: 1, Color: ColBorderHi})
		parts.RenderItems(func(c *ui.Ctx, h ui.Handle, item perfSubView, st nav.SegmentedItemState) {
			label := "Timeline & Scrubber"
			if item == perfSubAtlas {
				label = "GPU Atlases"
			}
			fg := ColTextMuted
			if st.Selected {
				fg = ColText
			}
			h.H(ui.Fill).Pad(ui.PadXY(10, 0)).Radius(4).
				Align(ui.AlignCenter, ui.AlignCenter).
				Body(func() {
					ui.Text(c, label, StyleLabel()).Fg(fg).NoWrap(true)
				})
		})
	}, nav.SegmentedOpts[perfSubView]{
		Label:  "Perf Sub-View",
		TestID: "perf-subview-segmented",
		ItemLabel: func(v perfSubView) string {
			if v == perfSubAtlas {
				return "GPU Atlases"
			}
			return "Timeline & Scrubber"
		},
	})
}

// Section 1 — Live Stacked Frame Budget Histogram.
func renderFrameHistogramSection(c *ui.Ctx, st *Store, snap perfSnapshot, selFrameIdx int) {
	start := 0
	if len(snap.frames) > 120 {
		start = len(snap.frames) - 120
	}
	window := snap.frames[start:]

	samples := make([]control.BarSample, len(window))
	var peakMS float32
	for i, rec := range window {
		bMS := durMS(rec.Phases[probe.PhaseBuild])
		lMS := durMS(rec.Phases[probe.PhaseLayout])
		cmMS := durMS(rec.Phases[probe.PhaseCommit])
		cpMS := durMS(rec.Phases[probe.PhaseCompile])
		gMS := durMS(rec.Phases[probe.PhaseGPUEncode] + rec.Phases[probe.PhaseGPUPresent])
		sum := bMS + lMS + cmMS + cpMS + gMS
		if tot := durMS(rec.Total); tot > sum {
			peakMS = max(peakMS, tot)
		} else {
			peakMS = max(peakMS, sum)
		}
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
				{Value: gMS, Color: ColEmerald, Label: "GPU/Submit"},
			},
		}
	}

	chartMax := max(float32(20.0), peakMS*1.15)
	selectedBarIdx := -1
	if selFrameIdx >= start && selFrameIdx < start+len(window) {
		selectedBarIdx = selFrameIdx - start
	}

	hoveredHistIdx := ui.Use(c.KeyStr("hist-hover"), func() *ui.State[int] {
		return ui.NewState(-1)
	})

	ui.Col(c.KeyStr("sec-hist")).W(ui.Fill).H(ui.Hug).
		Bg(ColPlate).
		Radius(6).
		Border(ui.Border{Width: 1, Color: ColBorder}).
		Clip(ui.ClipRect).
		Body(func() {
			SectionHeader(c, "FRAME BUDGET HISTOGRAM (L2 + L1 + L0)", func() {
				renderPhaseLegend(c)
			})
			HairlineH(c)

			ui.Col(c).W(ui.Fill).H(ui.Hug).Pad(ui.PadAll(10)).Gap(8).Body(func() {
				control.StackedBarChart(c.KeyStr("chart"), samples, func(c *ui.Ctx, parts control.StackedBarChartParts) {
					parts.Canvas.
						W(ui.Fill).
						H(ui.Px(124)).
						Bg(ColWell).
						Radius(4).
						Border(ui.Border{Width: 1, Color: ColHairline}).
						Pad(ui.PadXY(6, 6))
				}, control.StackedBarChartOpts{
					MaxValue:      chartMax,
					BarGap:        1,
					Radius:        2,
					SelectedIndex: selectedBarIdx,
					SelectedColor: ColIceFill,
					HoverColor:    ui.RGBA(1, 1, 1, 0.14),
					Thresholds: []control.ThresholdLine{
						{Value: 16.6, Color: ColCoral, Label: "16.6ms (60fps)"},
						{Value: 8.3, Color: ColAmber, Label: "8.3ms (120fps)"},
					},
					Label:  "Frame Budget Histogram",
					TestID: "perf-frame-histogram",
					OnHover: func(idx int) {
						hoveredHistIdx.Set(idx)
					},
					OnSelect: func(idx int) {
						st.SelectedPerfFrame.Set(start + idx)
					},
				})

				ui.ScopeWhen(c.KeyStr("strip-scope"), true, func(c *ui.Ctx) {
					hIdx := hoveredHistIdx.Get(c)
					renderInspectedFrameStrip(c, st, snap, window, hIdx, selectedBarIdx)
				})
			})
		})
}

func renderPhaseLegend(c *ui.Ctx) {
	items := []struct {
		label string
		col   ui.Color
	}{
		{"Build", ColIce},
		{"Layout", ColViolet},
		{"Commit", ColBlue},
		{"Compile", ColAmber},
		{"GPU", ColEmerald},
		{"16.6ms", ColCoral},
		{"8.3ms", ColAmber},
	}
	ui.Row(c).H(ui.Hug).Gap(8).Align(ui.AlignEnd, ui.AlignCenter).Body(func() {
		for i, it := range items {
			it := it
			ui.Row(c.KeyInt(i)).H(ui.Hug).Gap(4).Align(ui.AlignStart, ui.AlignCenter).Body(func() {
				ui.Box(c).Size(ui.Px(7), ui.Px(7)).Radius(2).Bg(it.col)
				ui.Text(c, it.label, StyleMonoSmall()).Fg(ColTextMuted).NoWrap(true)
			})
		}
	})
}

func renderInspectedFrameStrip(
	c *ui.Ctx,
	st *Store,
	snap perfSnapshot,
	window []probe.FrameRecord,
	hoveredIdx, selectedIdx int,
) {
	if len(window) == 0 {
		ui.Row(c.KeyStr("empty-strip")).W(ui.Fill).H(ui.Hug).
			Bg(ColChrome).Radius(4).Pad(ui.PadXY(10, 6)).
			Body(func() {
				ui.Text(c, "No sampled frames yet — run Refresh or render frames to populate histogram.", StyleMuted()).
					Fg(ColTextDim)
			})
		return
	}

	idx := len(window) - 1
	tag := "LATEST"
	tagCol := ColTextMuted
	if hoveredIdx >= 0 && hoveredIdx < len(window) {
		idx = hoveredIdx
		tag = "HOVER"
		tagCol = ColIce
	} else if selectedIdx >= 0 && selectedIdx < len(window) {
		idx = selectedIdx
		tag = "SELECTED"
		tagCol = ColViolet
	}

	rec := window[idx]
	totalMS := durMS(rec.Total)
	totCol, totBg := ColEmerald, ColEmeraldFill
	if totalMS > 16.6 {
		totCol, totBg = ColCoral, ColCoralFill
	} else if totalMS > 8.3 {
		totCol, totBg = ColAmber, ColAmberFill
	}

	capID, hasCap := findCaptureForFrame(rec, snap.jank, snap.captures)

	ui.Wrap(c.KeyStr("strip")).W(ui.Fill).H(ui.Hug).
		Bg(ColChrome).
		Radius(4).
		Border(ui.Border{Width: 1, Color: ColHairline}).
		Pad(ui.PadXY(8, 6)).
		Gap(6).
		Align(ui.AlignStart, ui.AlignCenter).
		Access(ui.Access{
			Role:   input.RoleGroup,
			Label:  "Inspected Frame Breakdown",
			TestID: "perf-frame-breakdown",
		}).
		Body(func() {
			Chip(c, tag, tagCol, ColWell)
			Chip(c, fmt.Sprintf("Frame #%d", rec.Frame), ColText, ColWell)
			Chip(c, fmt.Sprintf("Total %.2fms", totalMS), totCol, totBg)
			Chip(c, fmt.Sprintf("Build %.2f", durMS(rec.Phases[probe.PhaseBuild])), ColIce, ColWell)
			Chip(c, fmt.Sprintf("Layout %.2f", durMS(rec.Phases[probe.PhaseLayout])), ColViolet, ColWell)
			Chip(c, fmt.Sprintf("Commit %.2f", durMS(rec.Phases[probe.PhaseCommit])), ColBlue, ColWell)
			Chip(c, fmt.Sprintf("Compile %.2f", durMS(rec.Phases[probe.PhaseCompile])), ColAmber, ColWell)
			Chip(c, fmt.Sprintf("GPU %.2f", durMS(rec.Phases[probe.PhaseGPUEncode]+rec.Phases[probe.PhaseGPUPresent])), ColEmerald, ColWell)
			Chip(c, fmt.Sprintf("Prims %d", rec.Instances), ColTextMuted, ColWell)
			Chip(c, fmt.Sprintf("Batches %d", rec.Draws), ColTextMuted, ColWell)
			if rec.RootRebuild {
				Chip(c, "Root Rebuild", ColCoral, ColCoralFill)
			}
			if hasCap {
				control.Button(c.KeyStr("jump-cap"), func() {
					st.JumpToCapture(capID)
				}, control.ButtonOpts{
					Label:  fmt.Sprintf("Inspect Capture #%d", capID),
					TestID: "perf-frame-jump-capture",
				}).
					H(ui.Px(20)).
					Pad(ui.PadXY(7, 0)).
					Radius(4).
					Bg(ColIceFill).
					HoverBg(ColActive).
					Border(ui.Border{Width: 1, Color: ColIce}).
					Align(ui.AlignCenter, ui.AlignCenter).
					Body(func() {
						ui.Text(c, fmt.Sprintf("Jump to Capture #%d", capID), StyleMonoSmall()).
							Fg(ColIce).NoWrap(true)
					})
			}
		})
}

func findCaptureForFrame(rec probe.FrameRecord, jank ctl.JankBundleResult, captures []ctl.FrameCaptureSummary) (uint64, bool) {
	for _, jf := range jank.Frames {
		if jf.CaptureID != 0 && ((rec.Seq != 0 && jf.Seq == rec.Seq) || (rec.Timestamp > 0 && jf.TimestampNS == rec.Timestamp.Nanoseconds())) {
			return jf.CaptureID, true
		}
	}
	if rec.Timestamp > 0 {
		ts := rec.Timestamp.Nanoseconds()
		for _, cp := range captures {
			if cp.CaptureID != 0 && cp.TimestampNS == ts {
				return cp.CaptureID, true
			}
		}
	}
	if rec.Flags&probe.FrameFlagJank != 0 && len(captures) > 0 && captures[0].CaptureID != 0 {
		return captures[0].CaptureID, true
	}
	return 0, false
}

// Section 2 — Visual Jank Triage Strip.
func renderJankTriageSection(c *ui.Ctx, st *Store, snap perfSnapshot) {
	ui.Col(c.KeyStr("sec-jank")).W(ui.Fill).H(ui.Hug).
		Bg(ColPlate).
		Radius(6).
		Border(ui.Border{Width: 1, Color: ColBorder}).
		Clip(ui.ClipRect).
		Body(func() {
			SectionHeader(c, "VISUAL JANK TRIAGE STRIP", func() {
				thr := snap.jank.ThresholdMS
				if thr <= 0 {
					thr = 16.6
				}
				Chip(c, fmt.Sprintf("> %.1fms · %d outliers", thr, len(snap.jank.Frames)), ColCoral, ColCoralFill)
			})
			HairlineH(c)

			if len(snap.jank.Frames) == 0 {
				ui.Row(c.KeyStr("no-jank")).W(ui.Fill).H(ui.Hug).Pad(ui.PadAll(10)).Gap(6).
					Align(ui.AlignStart, ui.AlignCenter).
					Body(func() {
						ui.Box(c).Size(ui.Px(8), ui.Px(8)).Radius(4).Bg(ColEmerald)
						ui.Text(c, "No slow frames captured above budget threshold.", StyleMuted()).Fg(ColTextMuted)
					})
				return
			}

			ui.Row(c.KeyStr("jank-strip")).W(ui.Fill).H(ui.Hug).
				Scroll(ui.ScrollOpts{Axes: ui.ScrollHorizontal}).
				Pad(ui.PadAll(10)).
				Gap(8).
				Body(func() {
					for i, entry := range snap.jank.Frames {
						renderJankCard(c.KeyInt(i), st, snap, i, entry)
					}
				})
		})
}

func renderJankCard(c *ui.Ctx, st *Store, snap perfSnapshot, idx int, entry ctl.JankFrameEntry) {
	totalMS := float64(entry.TotalNS) / 1e6
	phases := []struct {
		name string
		ns   int64
		col  ui.Color
	}{
		{"Build", entry.BuildNS, ColIce},
		{"Layout", entry.LayoutNS, ColViolet},
		{"Commit", entry.CommitNS, ColBlue},
		{"Compile", entry.CompileNS, ColAmber},
		{"GPU", entry.RenderNS, ColEmerald},
	}

	topName := "GPU"
	var topNS int64
	for _, ph := range phases {
		if ph.ns > topNS {
			topNS = ph.ns
			topName = ph.name
		}
	}

	ui.Col(c).W(ui.Px(264)).H(ui.Hug).
		Bg(ColChrome).
		HoverBg(ColHover).
		Radius(6).
		Border(ui.Border{Width: 1, Color: ColBorder}).
		Pad(ui.PadAll(8)).
		Gap(6).
		Access(ui.Access{
			Role:   input.RoleGroup,
			Label:  fmt.Sprintf("Jank Frame %d", entry.Seq),
			TestID: fmt.Sprintf("perf-jank-card-%d", entry.Seq),
		}).
		OnClick(func(*ui.InputEvent) {
			for fi, fr := range snap.frames {
				if fr.Seq == entry.Seq && entry.Seq != 0 {
					st.SelectedPerfFrame.Set(fi)
					break
				}
			}
		}).
		Body(func() {
			ui.Row(c).W(ui.Fill).H(ui.Hug).Align(ui.AlignSpaceBetween, ui.AlignCenter).Body(func() {
				ui.Row(c).H(ui.Hug).Gap(5).Align(ui.AlignStart, ui.AlignCenter).Body(func() {
					ui.Text(c, fmt.Sprintf("Seq #%d", entry.Seq), StyleLabel()).Fg(ColText).NoWrap(true)
					if entry.PrimCount > 0 || entry.BatchCount > 0 {
						ui.Text(c, fmt.Sprintf("%dp/%db", entry.PrimCount, entry.BatchCount), StyleMonoSmall()).
							Fg(ColTextDim).NoWrap(true)
					}
				})
				Chip(c, fmt.Sprintf("%.2f ms", totalMS), ColCoral, ColCoralFill)
			})

			// Proportional mini phase-distribution bar.
			ui.Row(c.KeyStr("phase-bar")).W(ui.Fill).H(ui.Px(8)).
				Radius(4).
				Bg(ColWell).
				Clip(ui.ClipRect).
				Body(func() {
					hasPos := false
					for pi, ph := range phases {
						if ph.ns <= 0 {
							continue
						}
						hasPos = true
						ui.Box(c.KeyInt(pi)).W(ui.Flex(float32(ph.ns))).H(ui.Fill).Bg(ph.col)
					}
					if !hasPos {
						ui.Box(c.KeyStr("none")).W(ui.Fill).H(ui.Fill).Bg(ColCoral.WithAlpha(0.4))
					}
				})

			ui.Text(c, fmt.Sprintf("Peak phase: %s (%.2fms)", topName, float64(topNS)/1e6), StyleMonoSmall()).
				Fg(ColTextMuted).NoWrap(true)

			if len(entry.DirtyScopes) > 0 {
				ui.Wrap(c.KeyStr("scopes")).W(ui.Fill).H(ui.Hug).Gap(4).Body(func() {
					for si, scope := range entry.DirtyScopes {
						scope := scope
						control.Button(c.KeyInt(si), func() {
							selectScopeNodeOrFilter(st, snap.nodes, scope)
						}, control.ButtonOpts{
							Label:  "Scope " + scope,
							TestID: fmt.Sprintf("perf-jank-scope-%d-%d", idx, si),
						}).
							H(ui.Px(18)).
							Pad(ui.PadXY(6, 0)).
							Radius(4).
							Bg(ColWell).
							HoverBg(ColActive).
							Border(ui.Border{Width: 1, Color: ColHairline}).
							Align(ui.AlignCenter, ui.AlignCenter).
							Body(func() {
								ui.Text(c, scope, StyleMonoSmall()).Fg(ColAmber).NoWrap(true)
							})
					}
				})
			}

			if entry.CaptureID != 0 {
				control.Button(c.KeyStr("inspect"), func() {
					st.JumpToCapture(entry.CaptureID)
				}, control.ButtonOpts{
					Label:  fmt.Sprintf("Inspect in X-Ray #%d", entry.CaptureID),
					TestID: fmt.Sprintf("perf-jank-inspect-%d", entry.CaptureID),
				}).
					W(ui.Fill).
					H(ui.Px(24)).
					Radius(4).
					Bg(ColIceFill).
					HoverBg(ColActive).
					Border(ui.Border{Width: 1, Color: ColIce}).
					Align(ui.AlignCenter, ui.AlignCenter).
					Body(func() {
						ui.Text(c, fmt.Sprintf("Inspect in X-Ray (#%d)", entry.CaptureID), StyleMonoSmall()).
							Fg(ColIce).NoWrap(true)
					})
			}
		})
}

func selectScopeNodeOrFilter(st *Store, nodes []ui.DevNodeInfo, scope string) {
	if st == nil {
		return
	}
	for _, n := range nodes {
		if n.TestID == scope || n.Label == scope {
			st.SelectNode(uint64(n.ID))
			st.ActiveTab.Set(TabElements)
			return
		}
	}
	trimmed := strings.TrimPrefix(scope, "node:")
	if id, err := strconv.ParseUint(trimmed, 10, 64); err == nil && id != 0 {
		st.SelectNode(id)
		st.ActiveTab.Set(TabElements)
		return
	}
	st.TreeFilter.Set(scope)
	st.ActiveTab.Set(TabElements)
}

// Section 3 — RenderDoc-Lite Frame Capture & Draw-Order Scrubber.
func renderCaptureScrubberSection(
	c *ui.Ctx,
	st *Store,
	snap perfSnapshot,
	selCapIdx, scrubPrim, scrubBatch int,
) {
	ui.Col(c.KeyStr("sec-cap")).W(ui.Fill).H(ui.Hug).
		Bg(ColPlate).
		Radius(6).
		Border(ui.Border{Width: 1, Color: ColBorder}).
		Clip(ui.ClipRect).
		Body(func() {
			SectionHeader(c, "RENDERDOC-LITE FRAME CAPTURE & DRAW-ORDER SCRUBBER", func() {
				control.Button(c.KeyStr("capture-now"), func() {
					_ = st.CaptureFrameNow()
				}, control.ButtonOpts{
					Label:  "Capture Frame",
					TestID: "perf-capture-now",
				}).
					H(ui.Px(20)).
					Pad(ui.PadXY(8, 0)).
					Radius(4).
					Bg(ColIceFill).
					HoverBg(ColActive).
					Border(ui.Border{Width: 1, Color: ColIce}).
					Align(ui.AlignCenter, ui.AlignCenter).
					Body(func() {
						ui.Text(c, "Capture Frame", StyleMonoSmall()).Fg(ColIce).NoWrap(true)
					})
			})
			HairlineH(c)

			ui.Col(c).W(ui.Fill).H(ui.Hug).Pad(ui.PadAll(10)).Gap(8).Body(func() {
				if len(snap.captures) > 0 {
					ui.Wrap(c.KeyStr("cap-list")).W(ui.Fill).H(ui.Hug).Gap(6).Body(func() {
						for i, cp := range snap.captures {
							cp := cp
							active := cp.CaptureID == snap.activeCap.CaptureID || i == selCapIdx
							bg, borderCol, fg := ColChrome, ColHairline, ColTextMuted
							if active {
								bg, borderCol, fg = ColIceFill, ColIce, ColIce
							}
							control.Button(c.KeyU64(cp.CaptureID), func() {
								st.JumpToCapture(cp.CaptureID)
							}, control.ButtonOpts{
								Label:  fmt.Sprintf("Capture #%d", cp.CaptureID),
								TestID: fmt.Sprintf("perf-capture-chip-%d", cp.CaptureID),
							}).
								H(ui.Px(22)).
								Pad(ui.PadXY(8, 0)).
								Radius(4).
								Bg(bg).
								HoverBg(ColHover).
								Border(ui.Border{Width: 1, Color: borderCol}).
								Align(ui.AlignCenter, ui.AlignCenter).
								Body(func() {
									ui.Text(c, fmt.Sprintf("#%d · %dp · %db", cp.CaptureID, cp.PrimCount, cp.BatchCount), StyleMonoSmall()).
										Fg(fg).NoWrap(true)
								})
						}
					})
				}

				capSum := snap.activeCap
				hasCap := capSum.CaptureID != 0 || capSum.PrimCount > 0 || len(capSum.Batches) > 0 || len(capSum.Layers) > 0
				if !hasCap {
					ui.Text(c, "No active FramePlan capture — click Capture Frame to snapshot L0 primitives, batches, and layers.", StyleMuted()).
						Fg(ColTextDim)
					return
				}

				// Summary chips + EarlyZ Efficiency Bar.
				earlyZRatio := float32(0)
				if capSum.PrimCount > 0 && capSum.EarlyZPrims > 0 {
					earlyZRatio = min(float32(capSum.EarlyZPrims)/float32(capSum.PrimCount), 1)
				}

				ui.Wrap(c.KeyStr("cap-summary")).W(ui.Fill).H(ui.Hug).Gap(6).Body(func() {
					Chip(c, fmt.Sprintf("Prims %d", capSum.PrimCount), ColText, ColChrome)
					Chip(c, fmt.Sprintf("Batches %d", capSum.BatchCount), ColBlue, ColChrome)
					Chip(c, fmt.Sprintf("Layers %d", capSum.LayerCount), ColOrange, ColChrome)
					Chip(c, fmt.Sprintf("EarlyZ %d/%d (%.0f%%)", capSum.EarlyZPrims, capSum.PrimCount, earlyZRatio*100), ColEmerald, ColEmeraldFill)
					if capSum.Viewport[0] > 0 && capSum.Viewport[1] > 0 {
						Chip(c, fmt.Sprintf("%dx%d @%.1fx", capSum.Viewport[0], capSum.Viewport[1], capSum.Scale), ColTextMuted, ColChrome)
					}
				})

				ui.Col(c.KeyStr("earlyz-wrap")).W(ui.Fill).H(ui.Hug).Gap(3).Body(func() {
					ui.Row(c).W(ui.Fill).H(ui.Hug).Align(ui.AlignSpaceBetween, ui.AlignCenter).Body(func() {
						ui.Text(c, "EarlyZ Opaque Occlusion Efficiency", StyleMonoSmall()).Fg(ColTextMuted).NoWrap(true)
						ui.Text(c, fmt.Sprintf("%.1f%%", earlyZRatio*100), StyleMonoSmall()).Fg(ColEmerald).NoWrap(true)
					})
					ui.Row(c.KeyStr("earlyz-bar")).W(ui.Fill).H(ui.Px(8)).
						Radius(4).
						Bg(ColTrackBg).
						Clip(ui.ClipRect).
						Access(ui.Access{
							Role:   input.RoleGroup,
							Label:  "EarlyZ Efficiency Bar",
							TestID: "perf-earlyz-bar",
						}).
						Body(func() {
							if earlyZRatio > 0 {
								ui.Box(c.KeyStr("fill")).W(ui.Pct(earlyZRatio)).H(ui.Fill).Bg(ColEmerald)
							}
						})
				})

				// Draw-Order Scrubber via control.Slider.
				renderDrawOrderSlider(c, st, capSum.PrimCount, scrubPrim)

				// Proportional Batch Timeline Strip.
				renderBatchTimelineStrip(c, st, capSum.Batches, scrubBatch)

				// Clickable Scene Layer Badges.
				if len(capSum.Layers) > 0 {
					renderCaptureLayerStrip(c, st, capSum.Layers)
				}
			})
		})
}

func renderDrawOrderSlider(c *ui.Ctx, st *Store, primCount, scrubPrim int) {
	desired := float64(primCount)
	if scrubPrim >= 0 {
		desired = min(max(float64(scrubPrim), 0), float64(max(primCount, 0)))
	}
	sliderVal := ui.Use(c, func() *ui.State[float64] {
		return ui.NewState(desired)
	})
	if sliderVal.Peek() != desired {
		sliderVal.Set(desired)
	}

	trackW := ui.Use(c, func() *ui.State[float32] {
		return ui.NewState[float32](320)
	})

	limitLabel := "Full Frame"
	if scrubPrim >= 0 {
		limitLabel = fmt.Sprintf("Prim 0..%d / %d", scrubPrim, primCount)
	}

	ui.Col(c.KeyStr("scrubber-box")).W(ui.Fill).H(ui.Hug).
		Bg(ColChrome).
		Radius(5).
		Border(ui.Border{Width: 1, Color: ColHairline}).
		Pad(ui.PadAll(8)).
		Gap(6).
		Body(func() {
			ui.Row(c).W(ui.Fill).H(ui.Hug).Align(ui.AlignSpaceBetween, ui.AlignCenter).Body(func() {
				ui.Row(c).H(ui.Hug).Gap(6).Align(ui.AlignStart, ui.AlignCenter).Body(func() {
					ui.Text(c, "Draw-Order Scrubber", StyleLabel()).Fg(ColText).NoWrap(true)
					Chip(c, limitLabel, ColIce, ColWell)
				})
				control.Button(c.KeyStr("reset"), func() {
					st.SetScrubLimit(-1, -1)
				}, control.ButtonOpts{
					Label:  "Reset Full Frame",
					TestID: "perf-scrub-reset",
				}).
					H(ui.Px(20)).
					Pad(ui.PadXY(7, 0)).
					Radius(4).
					Bg(ColWell).
					HoverBg(ColActive).
					Border(ui.Border{Width: 1, Color: ColBorder}).
					Align(ui.AlignCenter, ui.AlignCenter).
					Body(func() {
						ui.Text(c, "Reset Full Frame", StyleMonoSmall()).Fg(ColTextMuted).NoWrap(true)
					})
			})

			maxSlider := float64(max(primCount, 1))
			control.Slider(c.KeyStr("slider"), sliderVal, func(c *ui.Ctx, parts control.SliderParts) {
				tw := trackW.Get(c)
				parts.Root.W(ui.Fill).H(ui.Px(24)).
					Align(ui.AlignStart, ui.AlignCenter).
					OnLayout(func(bounds, _ geom.RectF) {
						if bounds.W > 0 && float32(bounds.W) != trackW.Peek() {
							trackW.Set(float32(bounds.W))
						}
					})
				parts.Track.W(ui.Fill).H(ui.Px(8)).Radius(4).
					Bg(ColTrackBg).
					Border(ui.Border{Width: 1, Color: ColHairline}).
					Clip(ui.ClipRect).
					Body(func() {
						if parts.Fraction > 0 {
							ui.Box(c.KeyStr("fill")).W(ui.Pct(parts.Fraction)).H(ui.Fill).Bg(ColIce)
						}
					})
				thumbCol := ColText
				if parts.Dragging {
					thumbCol = ColIce
				}
				thumbX := parts.Fraction * max(tw-14, 0)
				parts.Thumb.Float().Pos(thumbX, 5).Size(ui.Px(14), ui.Px(14)).Radius(7).
					Bg(thumbCol).Border(ui.Border{Width: 2, Color: ColIce})
			}, control.SliderOpts{
				Min:      0,
				Max:      maxSlider,
				Step:     1,
				Disabled: primCount <= 0,
				Label:    "Draw-Order Primitive Scrubber",
				TestID:   "perf-prim-scrubber",
				ValueText: func(v float64) string {
					return fmt.Sprintf("%.0f / %d", v, primCount)
				},
				OnChange: func(v float64) {
					st.SetScrubLimit(int(math.Round(v)), -1)
				},
			})
		})
}

func renderBatchTimelineStrip(c *ui.Ctx, st *Store, batches []ctl.BatchSummary, scrubBatch int) {
	ui.Col(c.KeyStr("batches")).W(ui.Fill).H(ui.Hug).Gap(5).Body(func() {
		ui.Row(c).W(ui.Fill).H(ui.Hug).Align(ui.AlignSpaceBetween, ui.AlignCenter).Body(func() {
			batchTxt := "All Batches"
			if scrubBatch >= 0 {
				batchTxt = fmt.Sprintf("Batch #%d", scrubBatch)
			}
			ui.Row(c).H(ui.Hug).Gap(6).Align(ui.AlignStart, ui.AlignCenter).Body(func() {
				ui.Text(c, "Batch Timeline", StyleLabel()).Fg(ColText).NoWrap(true)
				Chip(c, batchTxt, ColBlue, ColWell)
			})
			ui.Row(c).H(ui.Hug).Gap(6).Align(ui.AlignEnd, ui.AlignCenter).Body(func() {
				renderBreakTag(c.KeyStr("layer"), "layer", ColOrange)
				renderBreakTag(c.KeyStr("clip"), "clip", ColAmber)
				renderBreakTag(c.KeyStr("kind"), "kind", ColViolet)
				renderBreakTag(c.KeyStr("blend"), "blend", ColCoral)
			})
		})

		if len(batches) == 0 {
			ui.Text(c, "No GPU batches recorded in capture.", StyleMuted()).Fg(ColTextDim)
			return
		}

		ui.Row(c.KeyStr("strip")).W(ui.Fill).H(ui.Px(34)).
			Bg(ColWell).
			Radius(5).
			Border(ui.Border{Width: 1, Color: ColHairline}).
			Pad(ui.PadAll(3)).
			Gap(2).
			Body(func() {
				for _, b := range batches {
					b := b
					breakCol := breakReasonColor(b.BreakReason)
					selected := scrubBatch == b.Index
					bg := ColChrome
					borderCol := ColHairline
					if selected {
						bg = ColActive
						borderCol = ColIce
					}
					weight := float32(max(b.PrimCount, 1))
					control.Button(c.KeyInt(b.Index), func() {
						st.SetScrubLimit(-1, b.Index)
					}, control.ButtonOpts{
						Label:  fmt.Sprintf("Batch %d %s (%d prims)", b.Index, b.Kind, b.PrimCount),
						TestID: fmt.Sprintf("perf-batch-%d", b.Index),
					}).
						W(ui.Flex(weight)).
						H(ui.Fill).
						Radius(3).
						Bg(bg).
						HoverBg(ColHover).
						Border(ui.Border{Width: 1, Color: borderCol}).
						Clip(ui.ClipRect).
						Align(ui.AlignStart, ui.AlignCenter).
						Body(func() {
							ui.Box(c.KeyStr("brk")).W(ui.Px(3)).H(ui.Fill).Bg(breakCol)
							ui.Row(c).W(ui.Flex(1)).H(ui.Fill).Pad(ui.PadXY(5, 0)).Align(ui.AlignStart, ui.AlignCenter).Body(func() {
								ui.Text(c, fmt.Sprintf("B%d %s (%d)", b.Index, b.Kind, b.PrimCount), StyleMonoSmall()).
									Fg(ColText).NoWrap(true).Truncate(ui.TruncateEnd)
							})
						})
				}
			})
	})
}

func renderBreakTag(c *ui.Ctx, label string, col ui.Color) {
	ui.Row(c).H(ui.Hug).Gap(3).Align(ui.AlignStart, ui.AlignCenter).Body(func() {
		ui.Box(c).Size(ui.Px(6), ui.Px(6)).Radius(2).Bg(col)
		ui.Text(c, label, StyleMonoSmall()).Fg(ColTextDim).NoWrap(true)
	})
}

func breakReasonColor(reason string) ui.Color {
	switch strings.ToLower(strings.TrimSpace(reason)) {
	case "layer_change":
		return ColOrange
	case "clip_change":
		return ColAmber
	case "kind_change":
		return ColViolet
	case "blend_change":
		return ColCoral
	default:
		return ColBlue
	}
}

func renderCaptureLayerStrip(c *ui.Ctx, st *Store, layers []ctl.LayerSummary) {
	ui.Col(c.KeyStr("layers")).W(ui.Fill).H(ui.Hug).Gap(4).Body(func() {
		ui.Text(c, "Scene Layers (click to inspect in L0 Tree)", StyleMonoSmall()).Fg(ColTextMuted)
		ui.Wrap(c).W(ui.Fill).H(ui.Hug).Gap(6).Body(func() {
			for _, layer := range layers {
				layer := layer
				fg := ColOrange
				if !layer.Visible {
					fg = ColTextDim
				}
				label := fmt.Sprintf("L%d · %dp · α%.2f", layer.ID, layer.PrimCount, layer.Opacity)
				if layer.Clip != "" {
					label += " · " + layer.Clip
				}
				control.Button(c.KeyU64(uint64(layer.ID)), func() {
					st.JumpToLayer(layer.ID)
				}, control.ButtonOpts{
					Label:  fmt.Sprintf("Layer %d", layer.ID),
					TestID: fmt.Sprintf("perf-layer-%d", layer.ID),
				}).
					H(ui.Px(22)).
					Pad(ui.PadXY(8, 0)).
					Radius(4).
					Bg(ColChrome).
					HoverBg(ColHover).
					Border(ui.Border{Width: 1, Color: ColHairline}).
					Align(ui.AlignCenter, ui.AlignCenter).
					Body(func() {
						ui.Text(c, label, StyleMonoSmall()).Fg(fg).NoWrap(true)
					})
			}
		})
	})
}

// Section 4 — Pixel X-Ray Paint Stack.
func renderPixelXRaySection(c *ui.Ctx, st *Store, snap perfSnapshot) {
	px := snap.pixel
	ui.Col(c.KeyStr("sec-pixel")).W(ui.Fill).H(ui.Hug).
		Bg(ColPlate).
		Radius(6).
		Border(ui.Border{Width: 1, Color: ColBorder}).
		Clip(ui.ClipRect).
		Body(func() {
			SectionHeader(c, "PIXEL X-RAY PAINT STACK", func() {
				ui.Row(c).H(ui.Hug).Gap(6).Align(ui.AlignEnd, ui.AlignCenter).Body(func() {
					Chip(c, fmt.Sprintf("X:%d  Y:%d", px.X, px.Y), ColIce, ColWell)
					control.Button(c.KeyStr("requery"), func() {
						_ = st.JumpToPixel(px.X, px.Y)
					}, control.ButtonOpts{
						Label:  "Re-query Pixel",
						TestID: "perf-pixel-requery",
					}).
						H(ui.Px(20)).
						Pad(ui.PadXY(7, 0)).
						Radius(4).
						Bg(ColWell).
						HoverBg(ColActive).
						Border(ui.Border{Width: 1, Color: ColBorder}).
						Align(ui.AlignCenter, ui.AlignCenter).
						Body(func() {
							ui.Text(c, "Re-query", StyleMonoSmall()).Fg(ColTextMuted).NoWrap(true)
						})
				})
			})
			HairlineH(c)

			ui.Col(c).W(ui.Fill).H(ui.Hug).Pad(ui.PadAll(10)).Gap(8).Body(func() {
				if px.Hex == "" && len(px.Primitives) == 0 && len(px.L2HitIDs) == 0 {
					ui.Text(c, "No pixel inspected yet — click an element on canvas or run explain-pixel.", StyleMuted()).
						Fg(ColTextDim)
					return
				}

				swatch := resolvePixelColor(px.Hex, px.RGBA)
				hexLabel := px.Hex
				if hexLabel == "" {
					hexLabel = fmt.Sprintf("#%02X%02X%02X%02X", px.RGBA[0], px.RGBA[1], px.RGBA[2], px.RGBA[3])
				}

				ui.Row(c.KeyStr("pixel-head")).W(ui.Fill).H(ui.Hug).
					Bg(ColChrome).
					Radius(5).
					Border(ui.Border{Width: 1, Color: ColHairline}).
					Pad(ui.PadAll(8)).
					Align(ui.AlignSpaceBetween, ui.AlignCenter).
					Gap(8).
					Body(func() {
						ui.Row(c).H(ui.Hug).Gap(10).Align(ui.AlignStart, ui.AlignCenter).Body(func() {
							ui.Box(c.KeyStr("swatch")).Size(ui.Px(34), ui.Px(34)).
								Radius(6).
								Bg(swatch).
								Border(ui.Border{Width: 1, Color: ColBorderHi})
							ui.Col(c).H(ui.Hug).Gap(3).Body(func() {
								ui.Row(c).H(ui.Hug).Gap(6).Align(ui.AlignStart, ui.AlignCenter).Body(func() {
									Chip(c, hexLabel, ColText, ColWell)
									ui.Text(c, fmt.Sprintf("RGBA(%d, %d, %d, %d)", px.RGBA[0], px.RGBA[1], px.RGBA[2], px.RGBA[3]), StyleMonoSmall()).
										Fg(ColTextMuted).NoWrap(true)
								})
								ui.Text(c, fmt.Sprintf("%d covering primitives · %d L2 hits", len(px.Primitives), len(px.L2HitIDs)), StyleMuted()).
									Fg(ColTextDim).NoWrap(true)
							})
						})

						if len(px.L2HitIDs) > 0 {
							topID := px.L2HitIDs[len(px.L2HitIDs)-1]
							ownerLabel := formatL2OwnerLabel(px, topID)
							control.Button(c.KeyStr("owner-l2"), func() {
								st.SelectNode(topID)
								st.ActiveTab.Set(TabElements)
							}, control.ButtonOpts{
								Label:  "Inspect L2 Owner " + ownerLabel,
								TestID: "perf-pixel-owner-l2",
							}).
								H(ui.Px(26)).
								Pad(ui.PadXY(9, 0)).
								Radius(4).
								Bg(ColIceFill).
								HoverBg(ColActive).
								Border(ui.Border{Width: 1, Color: ColIce}).
								Align(ui.AlignCenter, ui.AlignCenter).
								Body(func() {
									ui.Text(c, "L2: "+ownerLabel, StyleMonoSmall()).Fg(ColIce).NoWrap(true)
								})
						}
					})

				if len(px.Primitives) > 0 {
					ui.Col(c.KeyStr("stack")).W(ui.Fill).H(ui.Hug).Gap(5).Body(func() {
						for i, hit := range px.Primitives {
							renderPixelPrimCard(c.KeyInt(i), st, i, hit)
						}
					})
				}
			})
		})
}

func renderPixelPrimCard(c *ui.Ctx, st *Store, idx int, hit ctl.PixelPrimHit) {
	primCol, ok := ui.ParseHexColor(hit.ColorHex)
	if !ok {
		primCol = ColTrackBg
	}
	ui.Row(c).W(ui.Fill).H(ui.Hug).
		Bg(ColChrome).
		Radius(5).
		Border(ui.Border{Width: 1, Color: ColHairline}).
		Pad(ui.PadXY(8, 6)).
		Align(ui.AlignSpaceBetween, ui.AlignCenter).
		Gap(8).
		Body(func() {
			ui.Row(c).H(ui.Hug).Gap(8).Align(ui.AlignStart, ui.AlignCenter).Body(func() {
				ui.Box(c.KeyStr("swatch")).Size(ui.Px(18), ui.Px(18)).
					Radius(4).
					Bg(primCol).
					Border(ui.Border{Width: 1, Color: ColBorder})
				Chip(c, fmt.Sprintf("#%d", hit.Index), ColTextMuted, ColWell)
				ui.Text(c, hit.Kind, StyleLabel()).Fg(KindColor(hit.Kind)).NoWrap(true)
				ui.Text(c, fmt.Sprintf("%.0fx%.0f @(%.0f,%.0f)", hit.Bounds.W, hit.Bounds.H, hit.Bounds.X, hit.Bounds.Y), StyleMonoSmall()).
					Fg(ColTextDim).NoWrap(true)
			})

			ui.Row(c).H(ui.Hug).Gap(5).Align(ui.AlignEnd, ui.AlignCenter).Body(func() {
				Chip(c, fmt.Sprintf("α %.2f", hit.Opacity), ColTextMuted, ColWell)
				if hit.EarlyZ {
					Chip(c, "EarlyZ", ColEmerald, ColEmeraldFill)
				}
				if hit.Clipped {
					Chip(c, "Clipped", ColAmber, ColAmberFill)
				}
				control.Button(c.KeyStr("layer"), func() {
					st.JumpToLayer(hit.LayerID)
				}, control.ButtonOpts{
					Label:  fmt.Sprintf("Jump to Layer %d", hit.LayerID),
					TestID: fmt.Sprintf("perf-pixel-layer-%d-%d", idx, hit.LayerID),
				}).
					H(ui.Px(20)).
					Pad(ui.PadXY(6, 0)).
					Radius(4).
					Bg(ColWell).
					HoverBg(ColActive).
					Border(ui.Border{Width: 1, Color: ColOrange}).
					Align(ui.AlignCenter, ui.AlignCenter).
					Body(func() {
						ui.Text(c, fmt.Sprintf("L%d", hit.LayerID), StyleMonoSmall()).Fg(ColOrange).NoWrap(true)
					})
			})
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

func durMS(d time.Duration) float32 {
	if d <= 0 {
		return 0
	}
	return float32(d) / float32(time.Millisecond)
}
