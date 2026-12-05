package devtools

import (
	"fmt"
	"math"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/ekesti/etch/gfx/geom"
	"github.com/ekesti/etch/kit/collection"
	"github.com/ekesti/etch/kit/control"
	"github.com/ekesti/etch/kit/icon"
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
	perfSubScrubber perfSubView = "scrubber"
	perfSubPixel    perfSubView = "pixel"
	perfSubAtlas    perfSubView = "atlas"
)

var perfSubViews = []perfSubView{
	perfSubTimeline,
	perfSubScrubber,
	perfSubPixel,
	perfSubAtlas,
}

func perfSubViewLabel(v perfSubView) string {
	switch v {
	case perfSubTimeline:
		return "Timeline"
	case perfSubScrubber:
		return "Scrubber"
	case perfSubPixel:
		return "Pixel X-Ray"
	case perfSubAtlas:
		return "Atlas"
	default:
		return string(v)
	}
}

func perfSubViewCompactLabel(v perfSubView) string {
	switch v {
	case perfSubTimeline:
		return "Time"
	case perfSubScrubber:
		return "Scrub"
	case perfSubPixel:
		return "Pixel"
	case perfSubAtlas:
		return "Atlas"
	default:
		return string(v)
	}
}

func perfSubViewIcon(v perfSubView) icon.Def {
	switch v {
	case perfSubTimeline:
		return icon.Activity
	case perfSubScrubber:
		return icon.Film
	case perfSubPixel:
		return icon.Target
	case perfSubAtlas:
		return icon.Grid
	default:
		return icon.Activity
	}
}

type perfTabRouter struct {
	sub             *ui.State[perfSubView]
	initDone        bool
	lastPixelKey    string
	lastScrubActive bool
	lastStoreSub    string
}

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

func pixelExplainKey(px ctl.ExplainPixelResult) (key string, hasData bool) {
	hasData = px.Hex != "" || len(px.Primitives) > 0 || len(px.L2HitIDs) > 0
	if !hasData {
		return "", false
	}
	return fmt.Sprintf("%d:%d:%s:%d:%d", px.X, px.Y, px.Hex, len(px.Primitives), len(px.L2HitIDs)), true
}

func renderPerfXRayTab(c *ui.Ctx, st *Store) {
	if c == nil || st == nil {
		return
	}
	router := ui.Use(c, func() *perfTabRouter {
		initSub := perfSubTimeline
		if st.PerfSubView != nil && st.PerfSubView.Peek() != "" {
			initSub = perfSubView(st.PerfSubView.Peek())
		}
		return &perfTabRouter{
			sub:          ui.NewState(initSub),
			lastStoreSub: string(initSub),
		}
	})
	perfScroll := ui.Use(c.KeyStr("perf-scroll"), func() *ui.ScrollState {
		return ui.NewScrollState()
	})

	ui.Col(c).W(ui.Fill).H(ui.Fill).Bg(ColWell).
		Access(ui.Access{
			Role:   input.RoleGroup,
			Label:  "Performance & X-Ray Workbench",
			TestID: "perf-xray-tab",
		}).
		Body(func() {
			ui.Responsive(c.KeyStr("perf-resp"), func(c *ui.Ctx, vpW, _ float32) {
				_ = st.Rev.Get(c)
				selFrameIdx := st.SelectedPerfFrame.Get(c)
				selCapIdx := st.SelectedCaptureIdx.Get(c)
				scrubPrim := st.ScrubMaxPrim.Get(c)
				scrubBatch := st.ScrubMaxBatch.Get(c)
				if st.PerfLive != nil {
					_ = st.PerfLive.Get(c)
				}
				if st.PerfRecording != nil {
					_ = st.PerfRecording.Get(c)
				}
				if st.SelectedJankSeq != nil {
					_ = st.SelectedJankSeq.Get(c)
				}
				if st.PerfZoomWindow != nil {
					_ = st.PerfZoomWindow.Get(c)
				}
				if st.PerfPanOffset != nil {
					_ = st.PerfPanOffset.Get(c)
				}
				if st.TimelineViewport != nil {
					_ = st.TimelineViewport.Get(c)
				}
				if st.TimelineTool != nil {
					_ = st.TimelineTool.Get(c)
				}
				if st.TimelineSelection != nil {
					_ = st.TimelineSelection.Get(c)
				}
				storeSub := ""
				if st.PerfSubView != nil {
					storeSub = st.PerfSubView.Get(c)
				}

				snap := snapshotPerfStore(st)

				if storeSub != "" && storeSub != router.lastStoreSub {
					router.lastStoreSub = storeSub
					if router.sub.Peek() != perfSubView(storeSub) {
						router.sub.Set(perfSubView(storeSub))
					}
				} else if st.PerfSubView != nil {
					curLocal := string(router.sub.Peek())
					if curLocal != router.lastStoreSub {
						router.lastStoreSub = curLocal
						if st.PerfSubView.Peek() != curLocal {
							st.PerfSubView.Set(curLocal)
						}
					}
				}

				pxKey, hasPx := pixelExplainKey(snap.pixel)
				scrubActive := scrubPrim >= 0 || scrubBatch >= 0
				if !router.initDone {
					router.initDone = true
					router.lastPixelKey = pxKey
					router.lastScrubActive = scrubActive
					if hasPx && storeSub == "" && router.sub.Peek() == perfSubTimeline {
						router.sub.Set(perfSubPixel)
					}
				} else {
					if hasPx && pxKey != router.lastPixelKey {
						router.lastPixelKey = pxKey
						if router.sub.Peek() != perfSubPixel {
							router.sub.Set(perfSubPixel)
							if st.PerfSubView != nil {
								st.PerfSubView.Set(string(perfSubPixel))
								router.lastStoreSub = string(perfSubPixel)
							}
						}
					}
					if scrubActive && !router.lastScrubActive {
						if router.sub.Peek() != perfSubScrubber {
							router.sub.Set(perfSubScrubber)
							if st.PerfSubView != nil {
								st.PerfSubView.Set(string(perfSubScrubber))
								router.lastStoreSub = string(perfSubScrubber)
							}
						}
					}
					router.lastScrubActive = scrubActive
				}

				activeSub := router.sub.Get(c)

				ui.Col(c.KeyStr("perf-col")).Fill().Body(func() {
					renderPerfSubTabBar(c, st, router.sub, vpW)
					HairlineH(c.KeyStr("subbar-sep"))

					if snap.lastErr != "" {
						ui.Row(c.KeyStr("err")).W(ui.Fill).H(ui.Hug).
							Bg(ColCoralFill).
							Pad(ui.PadXY(8, 3)).
							Body(func() {
								ui.Text(c, snap.lastErr, StyleMonoSmall()).
									Fg(ColCoral).NoWrap(true).Truncate(ui.TruncateEnd).Shrink(1).MinW(ui.Px(0))
							})
						HairlineH(c.KeyStr("err-sep"))
					}

					pane.ScrollArea(c.KeyStr("scroll"), perfScroll, func(c *ui.Ctx) {
						ui.Col(c.KeyStr("body")).W(ui.Fill).H(ui.Hug).
							Body(func() {
								switch activeSub {
								case perfSubScrubber:
									renderScrubberSubView(c, st, snap, selCapIdx, scrubPrim, scrubBatch)
								case perfSubPixel:
									renderPixelXRaySubView(c, st, snap)
								case perfSubAtlas:
									renderAtlasPanel(c, st)
								default:
									renderTimelineSubView(c, st, router.sub, snap, selFrameIdx, vpW)
								}
							})
					}, pane.ScrollAreaOpts{
						Axes:          ui.ScrollVertical,
						ScrollbarSize: 6,
						Label:         "Performance & X-Ray Scroll",
						TestID:        "perf-xray-scroll",
						RenderVBar:    devScrollVBar,
					}).W(ui.Fill).H(ui.Flex(1))
				})
			})
		})
}

func renderPerfSubTabBar(c *ui.Ctx, st *Store, subView *ui.State[perfSubView], vpW float32) {
	compact := vpW < 460
	showIcons := vpW >= 480
	ui.Row(c.KeyStr("subbar")).
		W(ui.Fill).
		H(ui.Px(SubbarH)).
		Bg(ColChrome).
		Pad(ui.PadXY(8, 0)).
		Gap(6).
		Align(ui.AlignSpaceBetween, ui.AlignCenter).
		Body(func() {
			nav.Tabs(c.KeyStr("subtabs"), subView, perfSubViews, func(c *ui.Ctx, api nav.TabsAPI[perfSubView]) {
				api.TabList(c, func(renderItems func(func(c *ui.Ctx, h ui.Handle, item perfSubView, st nav.TabState))) {
					renderItems(func(c *ui.Ctx, h ui.Handle, item perfSubView, ts nav.TabState) {
						fg := ColTextMuted
						pad := ui.PadTRBL(0, 8, 2, 8)
						if compact {
							pad = ui.PadTRBL(0, 5, 2, 5)
						}
						var border ui.Border
						if ts.Selected {
							fg = ColTextStrong
							pad.Bottom = 0
							border = ui.Border{Sides: [4]float32{0, 0, 2, 0}, Color: ColIce}
						}
						lbl := perfSubViewLabel(item)
						if compact {
							lbl = perfSubViewCompactLabel(item)
						}
						ih := h.H(ui.Fill).
							Pad(pad).
							Gap(5).
							Border(border).
							Align(ui.AlignCenter, ui.AlignCenter).
							Access(ui.Access{
								Role:     input.RoleTab,
								Label:    perfSubViewLabel(item),
								TestID:   "perf-subtab-" + string(item),
								States:   tabItemAccessStates(ts),
								Actions:  input.ActionPress,
								PosInSet: ts.Index + 1,
								SetSize:  ts.Count,
							})
						if !ts.Selected {
							ih = ih.HoverBg(ColHover)
						}
						ih.Body(func() {
							if showIcons {
								icoCol := ColTextMuted
								if ts.Selected {
									icoCol = ColIce
								}
								icon.Icon(c.KeyStr("ico"), perfSubViewIcon(item), icon.IconOpts{
									Size:  12,
									Color: icoCol,
								}).Shrink(0)
							}
							ui.Text(c, lbl, StyleMonoSmall()).Fg(fg).NoWrap(true)
						})
					})
				}).H(ui.Fill).Gap(2).Align(ui.AlignStart, ui.AlignCenter)
			}, nav.TabsOpts[perfSubView]{
				ItemLabel: perfSubViewLabel,
				Label:     "Perf & X-Ray Sub-Tabs",
				TestID:    "perf-subview-tabs",
			})

			DevIconButton(c.KeyStr("refresh"), icon.Refresh, BtnQuiet, DevButtonOpts{
				Compact:   true,
				TestID:    "perf-refresh-btn",
				AriaLabel: "Refresh",
			}, func() {
				_ = st.RefreshPerf()
			}).Shrink(0)
		})
}

func tabItemAccessStates(ts nav.TabState) input.AccessStates {
	var s input.AccessStates
	if ts.Disabled {
		s |= input.AccessDisabled
	} else {
		s |= input.AccessFocusable
	}
	if ts.Selected {
		s |= input.AccessSelected | input.AccessChecked
	}
	return s
}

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
										Radius(CtrlRadius - 2).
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

func jankEntryKey(entry ctl.JankFrameEntry, idx int) uint64 {
	if entry.Seq != 0 {
		return entry.Seq
	}
	if entry.TimestampNS > 0 {
		return uint64(entry.TimestampNS)
	}
	return uint64(idx + 1)
}

func renderJankTriageSection(c *ui.Ctx, st *Store, subView *ui.State[perfSubView], snap perfSnapshot) {
	thr := snap.jank.ThresholdMS
	if thr <= 0 {
		thr = 16.6
	}
	outCol, outBg := ColEmerald, ColEmeraldFill
	if len(snap.jank.Frames) > 0 {
		outCol, outBg = ColCoral, ColCoralFill
	}
	var selJankSeq uint64
	if st.SelectedJankSeq != nil {
		selJankSeq = st.SelectedJankSeq.Peek()
	}

	DevCard(c.KeyStr("sec-jank"), fmt.Sprintf("JANK OUTLIERS > %.1fms", thr), icon.Flame, true, func() {
		DevBadge(c.KeyStr("cnt"), fmt.Sprintf("%d outliers", len(snap.jank.Frames)), outCol, outBg, outCol.WithAlpha(0.45))
	}, func() {
		if len(snap.jank.Frames) == 0 {
			ui.Row(c.KeyStr("no-jank")).W(ui.Fill).H(ui.Hug).Gap(6).
				Align(ui.AlignStart, ui.AlignCenter).
				Body(func() {
					icon.Icon(c.KeyStr("ok-ico"), icon.Check, icon.IconOpts{Size: 13, Color: ColEmerald}).Shrink(0)
					ui.Text(c, "No slow frames captured above budget.", StyleMonoSmall()).
						Fg(ColTextDim).Shrink(1).MinW(ui.Px(0))
				})
			return
		}

		for i, entry := range snap.jank.Frames {
			key := jankEntryKey(entry, i)
			isSel := selJankSeq != 0 && key == selJankSeq
			renderJankRow(c.KeyInt(i), st, subView, snap, i, key, entry, isSel)
			if isSel {
				renderJankWaterfallDetailCard(c.KeyStr(fmt.Sprintf("wf-%d", key)), st, subView, snap, entry, thr)
			}
			if i+1 < len(snap.jank.Frames) {
				HairlineH(c.KeyStr("jank-sep-" + strconv.Itoa(i)))
			}
		}
	})
}

func renderJankRow(c *ui.Ctx, st *Store, subView *ui.State[perfSubView], snap perfSnapshot, idx int, key uint64, entry ctl.JankFrameEntry, selected bool) {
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

	bg := ColPlate
	if selected {
		bg = ColActive
	}
	chev := icon.ChevronRight
	if selected {
		chev = icon.ChevronDown
	}

	toggleSelect := func() {
		if selected {
			st.SelectJank(0)
		} else {
			st.SelectJank(key)
		}
	}

	ui.Col(c).W(ui.Fill).H(ui.Hug).
		Bg(bg).
		HoverBg(ColHover).
		PressBg(ColActive).
		FocusBorder(ui.Border{Width: 1, Color: ColIce.WithAlpha(0.7)}).
		LookTransition().
		Radius(CtrlRadius).
		Pad(ui.PadXY(8, 7)).
		Gap(5).
		Focusable().
		Cursor(input.CursorPointer).
		Access(ui.Access{
			Role:    input.RoleButton,
			Label:   fmt.Sprintf("Inspect Jank Frame %d", key),
			TestID:  fmt.Sprintf("perf-jank-card-%d", key),
			Actions: input.ActionPress,
			OnAction: func(kind input.AccessActionKind, _ input.SurfaceEvent) bool {
				if kind == input.AccessPress {
					toggleSelect()
					return true
				}
				return false
			},
		}).
		OnClick(func(*ui.InputEvent) {
			toggleSelect()
		}).
		Body(func() {
			ui.Row(c.KeyStr("top")).W(ui.Fill).H(ui.Hug).Gap(6).
				Align(ui.AlignSpaceBetween, ui.AlignCenter).
				Body(func() {
					ui.Row(c.KeyStr("meta-grp")).Gap(5).Align(ui.AlignStart, ui.AlignCenter).Shrink(1).MinW(ui.Px(0)).Body(func() {
						icon.Icon(c.KeyStr("chev"), chev, icon.IconOpts{
							Size:  12,
							Color: ColTextMuted,
						}).Shrink(0)
						ui.RichText(c.KeyStr("meta"),
							ui.TextSpan{Text: fmt.Sprintf("Seq #%d ", key), Color: ColTextStrong},
							ui.TextSpan{Text: fmt.Sprintf("%.2fms ", totalMS), Color: ColCoral},
							ui.TextSpan{Text: fmt.Sprintf("· Peak %s (%.1fms) · %dp/%db", topName, float64(topNS)/1e6, entry.PrimCount, entry.BatchCount), Color: ColTextMuted},
						).TextStyle(StyleMonoSmall()).NoWrap(true).Truncate(ui.TruncateEnd).Shrink(1).MinW(ui.Px(0))
					})

					if entry.CaptureID != 0 {
						DevButton(c.KeyStr("inspect"), fmt.Sprintf("Cap #%d", entry.CaptureID), BtnToggle, DevButtonOpts{
							Icon:      icon.Film,
							HasIcon:   true,
							Compact:   true,
							Active:    true,
							Accent:    ColIce,
							Fill:      ColIceFill,
							StopProp:  true,
							TestID:    fmt.Sprintf("perf-jank-inspect-%d", entry.CaptureID),
							AriaLabel: fmt.Sprintf("Inspect in X-Ray #%d", entry.CaptureID),
						}, func() {
							st.JumpToCapture(entry.CaptureID)
							subView.Set(perfSubScrubber)
						})
					}
				})

			if entry.Cause != "" {
				ui.Text(c.KeyStr("cause"), entry.Cause, StyleMonoSmall()).
					Fg(ColAmber).NoWrap(true).Truncate(ui.TruncateEnd).W(ui.Fill)
			}

			// Proportional 4px phase micro-bar.
			ui.Row(c.KeyStr("phase-bar")).W(ui.Fill).H(ui.Px(4)).
				Radius(2).
				Bg(ColWell).
				Clip(ui.ClipRounded).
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
						ui.Box(c.KeyStr("none")).W(ui.Fill).H(ui.Fill).Bg(ColCoral.WithAlpha(0.45))
					}
				})

			if len(entry.DirtyScopes) > 0 {
				ui.Wrap(c.KeyStr("scopes")).W(ui.Fill).H(ui.Hug).Gap(4).Body(func() {
					for si, scope := range entry.DirtyScopes {
						scope := scope
						DevButton(c.KeyInt(si), scope, BtnSecondary, DevButtonOpts{
							Compact:   true,
							StopProp:  true,
							TestID:    fmt.Sprintf("perf-jank-scope-%d-%d", idx, si),
							AriaLabel: "Scope " + scope,
						}, func() {
							selectScopeNodeOrFilter(st, snap.nodes, scope)
						})
					}
				})
			}
		})
}

func synthesizeJankCause(entry ctl.JankFrameEntry) string {
	if entry.Cause != "" {
		return entry.Cause
	}
	parts := make([]string, 0, 3)
	if entry.RootRebuild {
		parts = append(parts, "Root rebuild")
	} else if entry.RebuiltScopes > 0 {
		parts = append(parts, fmt.Sprintf("%d rebuilt scopes", entry.RebuiltScopes))
	}
	if entry.WakeReason != "" && entry.WakeReason != "none" {
		parts = append(parts, "Wake:"+entry.WakeReason)
	}
	if entry.FullDamage {
		parts = append(parts, "Full damage")
	}
	if entry.BlurPasses > 0 {
		parts = append(parts, fmt.Sprintf("%d blur passes", entry.BlurPasses))
	}
	if len(parts) == 0 {
		return fmt.Sprintf("Frame exceeded budget with %dp / %db", entry.PrimCount, entry.BatchCount)
	}
	return strings.Join(parts, " · ")
}

func renderJankWaterfallDetailCard(c *ui.Ctx, st *Store, subView *ui.State[perfSubView], snap perfSnapshot, entry ctl.JankFrameEntry, thr float64) {
	totalNS := entry.TotalNS
	if totalNS <= 0 {
		totalNS = entry.InputNS + entry.AnimateNS + entry.BuildNS + entry.LayoutNS + entry.CommitNS + entry.CompileNS + entry.RenderNS + entry.AccessNS
	}
	totalMS := float64(totalNS) / 1e6
	overMS := max(totalMS-thr, 0)

	type wfPhase struct {
		name string
		ns   int64
		col  ui.Color
	}
	phases := make([]wfPhase, 0, 8)
	if entry.InputNS > 0 {
		phases = append(phases, wfPhase{"Input", entry.InputNS, ColTextMuted})
	}
	if entry.AnimateNS > 0 {
		phases = append(phases, wfPhase{"Animate", entry.AnimateNS, ColLife})
	}
	phases = append(phases,
		wfPhase{"Build", entry.BuildNS, ColIce},
		wfPhase{"Layout", entry.LayoutNS, ColViolet},
		wfPhase{"Commit", entry.CommitNS, ColBlue},
		wfPhase{"Compile", entry.CompileNS, ColAmber},
		wfPhase{"GPU Render", entry.RenderNS, ColEmerald},
	)
	if entry.AccessNS > 0 {
		phases = append(phases, wfPhase{"Access", entry.AccessNS, ColOrange})
	}

	ui.Col(c).
		W(ui.Fill).
		H(ui.Hug).
		Bg(ColChrome).
		Pad(ui.PadXY(10, 9)).
		Gap(7).
		Radius(CtrlRadius).
		Border(ui.Border{Width: 1, Color: ColCoral.WithAlpha(0.75)}).
		Access(ui.Access{
			Role:   input.RoleGroup,
			Label:  fmt.Sprintf("Jank Waterfall Frame %d", entry.Seq),
			TestID: "perf-jank-waterfall",
		}).
		Body(func() {
			ui.Row(c.KeyStr("wf-hdr")).W(ui.Fill).H(ui.Hug).Gap(6).
				Align(ui.AlignSpaceBetween, ui.AlignCenter).
				Body(func() {
					ui.RichText(c.KeyStr("wf-title"),
						ui.TextSpan{Text: fmt.Sprintf("WATERFALL · Seq #%d ", entry.Seq), Color: ColIce},
						ui.TextSpan{Text: fmt.Sprintf("%.2fms ", totalMS), Color: ColCoral},
						ui.TextSpan{Text: fmt.Sprintf("(+%.2fms > %.1fms)", overMS, thr), Color: ColTextMuted},
					).TextStyle(StyleMonoSmall()).NoWrap(true).Truncate(ui.TruncateEnd).Shrink(1).MinW(ui.Px(0))

					DevIconButton(c.KeyStr("wf-close"), icon.Close, BtnQuiet, DevButtonOpts{
						Compact:   true,
						StopProp:  true,
						TestID:    "perf-jank-waterfall-close",
						AriaLabel: "Close Waterfall Detail",
					}, func() {
						st.SelectJank(0)
					}).Shrink(0)
				})

			// Root-cause banner.
			ui.Row(c.KeyStr("wf-cause")).W(ui.Fill).H(ui.Hug).Pad(ui.PadXY(8, 5)).Gap(6).
				Radius(CtrlRadius - 1).
				Bg(ColCoralFill.WithAlpha(0.65)).
				Border(ui.Border{Width: 1, Color: ColCoral.WithAlpha(0.4)}).
				Align(ui.AlignStart, ui.AlignCenter).
				Body(func() {
					icon.Icon(c.KeyStr("ico"), icon.AlertTriangle, icon.IconOpts{Size: 13, Color: ColCoral}).Shrink(0)
					ui.Text(c.KeyStr("txt"), synthesizeJankCause(entry), StyleMonoSmall()).
						Fg(ColTextStrong).Shrink(1).MinW(ui.Px(0))
				})

			for pi, ph := range phases {
				pct := float32(0)
				if totalNS > 0 && ph.ns > 0 {
					pct = min(max(float32(ph.ns)/float32(totalNS), 0.02), 1)
				}
				phMS := float64(ph.ns) / 1e6
				pctWhole := float64(0)
				if totalNS > 0 {
					pctWhole = float64(ph.ns) * 100.0 / float64(totalNS)
				}
				ui.Row(c.KeyInt(100+pi)).W(ui.Fill).H(ui.Px(17)).Gap(6).
					Align(ui.AlignStart, ui.AlignCenter).
					Body(func() {
						ui.Text(c.KeyStr("n"), ph.name, StyleMonoSmall()).W(ui.Px(74)).Fg(ColTextMuted).NoWrap(true).Shrink(0)
						ui.Row(c.KeyStr("trk")).W(ui.Flex(1)).MinW(ui.Px(40)).H(ui.Px(7)).
							Radius(3).Bg(ColWell).Border(ui.Border{Width: 1, Color: ColHairline}).Clip(ui.ClipRounded).
							Body(func() {
								if pct > 0 {
									ui.Box(c.KeyStr("fill")).W(ui.Pct(pct)).H(ui.Fill).Bg(ph.col)
								}
							})
						ui.Text(c.KeyStr("v"), fmt.Sprintf("%.2fms (%2.0f%%)", phMS, pctWhole), StyleMonoSmall()).
							W(ui.Px(82)).Fg(ph.col).NoWrap(true).Shrink(0)
					})
			}

			// L1 & L0 Signal Badges + Clickable Scope IDs.
			ui.Wrap(c.KeyStr("wf-sigs")).W(ui.Fill).H(ui.Hug).Gap(5).Align(ui.AlignStart, ui.AlignCenter).Body(func() {
				renderMonoKV(c.KeyStr("wf-pb"), "Scene", fmt.Sprintf("%dp / %db", entry.PrimCount, entry.BatchCount), ColTextStrong)
				if entry.ResidencyTier != "" {
					DevBadge(c.KeyStr("wf-res"), "Res:"+entry.ResidencyTier, ColEmerald, ColEmeraldFill, ColEmerald.WithAlpha(0.4))
				}
				if entry.UploadedBytes > 0 {
					DevBadge(c.KeyStr("wf-up"), "Up:"+fmtBytes(entry.UploadedBytes), ColAmber, ColAmberFill, ColAmber.WithAlpha(0.4))
				}
				if entry.ClipTiers != [4]uint16{} {
					DevBadge(c.KeyStr("wf-cl"), fmt.Sprintf("Clips %d/%d/%d/%d", entry.ClipTiers[0], entry.ClipTiers[1], entry.ClipTiers[2], entry.ClipTiers[3]), ColViolet, ColVioletFill, ColViolet.WithAlpha(0.4))
				}
				for si, sid := range entry.ScopeIDs {
					sid := sid
					DevButton(c.KeyInt(2000+si), fmt.Sprintf("Scope S%d", sid), BtnToggle, DevButtonOpts{
						Compact:   true,
						Active:    true,
						Accent:    ColAmber,
						Fill:      ColAmberFill,
						StopProp:  true,
						TestID:    fmt.Sprintf("perf-waterfall-scope-%d", sid),
						AriaLabel: fmt.Sprintf("Inspect Scope S%d in Elements", sid),
					}, func() {
						st.JumpToScope(sid)
					})
				}
			})

			ui.Wrap(c.KeyStr("wf-acts")).W(ui.Fill).H(ui.Hug).Gap(6).Align(ui.AlignStart, ui.AlignCenter).Body(func() {
				if entry.CaptureID != 0 {
					DevButton(c.KeyStr("wf-cap"), fmt.Sprintf("Scrub L0 Cap #%d", entry.CaptureID), BtnPrimary, DevButtonOpts{
						Icon:      icon.Film,
						HasIcon:   true,
						Compact:   true,
						StopProp:  true,
						TestID:    "perf-waterfall-inspect-cap",
						AriaLabel: "Inspect in Draw-Order Scrubber",
					}, func() {
						st.JumpToCapture(entry.CaptureID)
						subView.Set(perfSubScrubber)
					})
				} else {
					DevButton(c.KeyStr("wf-snap"), "Snap L0 Frame", BtnPrimary, DevButtonOpts{
						Icon:      icon.Camera,
						HasIcon:   true,
						Compact:   true,
						StopProp:  true,
						TestID:    "perf-waterfall-snap-l0",
						AriaLabel: "Capture L0 Frame",
					}, func() {
						_ = st.CaptureFrameNow()
						subView.Set(perfSubScrubber)
					})
				}
				DevButton(c.KeyStr("wf-l1"), "L1 Runtime", BtnSecondary, DevButtonOpts{
					Icon:      icon.Cpu,
					HasIcon:   true,
					Compact:   true,
					StopProp:  true,
					TestID:    "perf-waterfall-l1",
					AriaLabel: "Open L1 Runtime tab",
				}, func() {
					target := "l1-pacer"
					if entry.RootRebuild || entry.RebuiltScopes > 0 || entry.WakeReason != "" {
						target = "l1-wake"
					}
					st.JumpToL1Section(target, fmt.Sprintf("Perf Jank #%d", entry.Seq))
				})
				DevButton(c.KeyStr("wf-atlas"), "Atlas Memory", BtnSecondary, DevButtonOpts{
					Icon:      icon.Grid,
					HasIcon:   true,
					Compact:   true,
					StopProp:  true,
					TestID:    "perf-waterfall-atlas",
					AriaLabel: "Open Atlas Memory",
				}, func() {
					st.JumpToAtlas(fmt.Sprintf("Perf Jank #%d", entry.Seq))
				})
				if len(snap.nodes) > 0 {
					firstID := uint64(snap.nodes[0].ID)
					DevButton(c.KeyStr("wf-elem"), "Elements", BtnQuiet, DevButtonOpts{
						Icon:      icon.Layers,
						HasIcon:   true,
						Compact:   true,
						StopProp:  true,
						TestID:    "perf-waterfall-elements",
						AriaLabel: "Jump to Elements Tree",
					}, func() {
						id := st.SelectedNodeID.Peek()
						if id == 0 {
							id = firstID
						}
						st.JumpToElement(id)
					})
				}
			})
		})
}

func selectScopeNodeOrFilter(st *Store, nodes []ui.DevNodeInfo, scope string) {
	if st == nil {
		return
	}
	for _, n := range nodes {
		if n.TestID == scope || n.Label == scope {
			jumpToElementNode(st, uint64(n.ID))
			return
		}
	}
	trimmed := strings.TrimPrefix(scope, "node:")
	if id, err := strconv.ParseUint(trimmed, 10, 64); err == nil && id != 0 {
		jumpToElementNode(st, id)
		return
	}
	st.TreeFilter.Set(scope)
	st.ActiveTab.Set(TabElements)
}

// -----------------------------------------------------------------------------
// Sub-view 2: Scrubber (RenderDoc-lite Frame Capture & Draw-Order Scrubber)
// -----------------------------------------------------------------------------

func renderScrubberSubView(c *ui.Ctx, st *Store, snap perfSnapshot, selCapIdx, scrubPrim, scrubBatch int) {
	scrubbing := scrubPrim >= 0 || scrubBatch >= 0
	capSum := snap.activeCap
	hasCap := capSum.CaptureID != 0 || capSum.PrimCount > 0 || len(capSum.Batches) > 0 || len(capSum.Layers) > 0

	// Clear Capture <-> Scrub Mode header & action bar (structured non-wrapping rows).
	ui.Col(c.KeyStr("cap-bar-col")).W(ui.Fill).H(ui.Hug).Bg(ColChrome).Pad(ui.PadXY(10, 8)).Gap(6).Body(func() {
		ui.Row(c.KeyStr("cap-status")).W(ui.Fill).H(ui.Px(22)).Gap(6).
			Align(ui.AlignSpaceBetween, ui.AlignCenter).
			Body(func() {
				if scrubbing {
					DevBadge(c.KeyStr("mode"), fmt.Sprintf("FROZEN SCRUB · Cap #%d", capSum.CaptureID), ColAmber, ColAmberFill, ColAmber.WithAlpha(0.7)).Shrink(1).MinW(ui.Px(0))
				} else if hasCap {
					DevBadge(c.KeyStr("mode"), fmt.Sprintf("LIVE · Cap #%d", capSum.CaptureID), ColIce, ColIceFill, ColIce.WithAlpha(0.5)).Shrink(1).MinW(ui.Px(0))
				} else {
					DevBadge(c.KeyStr("mode"), "NO CAPTURE", ColTextDim, ColWell, ColHairline).Shrink(0)
				}
				DevBadge(c.KeyStr("ring"), fmt.Sprintf("%d/8 FIFO", len(snap.captures)), ColTextMuted, ColWell, ColHairline).Shrink(0)
			})

		ui.Row(c.KeyStr("acts")).W(ui.Fill).H(ui.Px(24)).Gap(5).Align(ui.AlignStart, ui.AlignCenter).Body(func() {
			DevButton(c.KeyStr("capture-now"), "Capture Now", BtnPrimary, DevButtonOpts{
				Icon:      icon.Camera,
				HasIcon:   true,
				Compact:   true,
				TestID:    "perf-capture-now",
				AriaLabel: "Capture Frame",
			}, func() {
				_ = st.CaptureFrameNow()
			})
			if hasCap {
				DevButton(c.KeyStr("export"), "Export", BtnSecondary, DevButtonOpts{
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
			resetLbl := "Reset"
			if scrubbing {
				resetVariant = BtnDanger
				resetLbl = "Exit to Live"
			}
			DevButton(c.KeyStr("reset"), resetLbl, resetVariant, DevButtonOpts{
				Icon:      icon.Close,
				HasIcon:   scrubbing,
				Compact:   true,
				TestID:    "perf-scrub-reset",
				AriaLabel: "Reset Full Frame",
			}, func() {
				st.ExitScrub()
				if !scrubbing {
					st.SetScrubLimit(-1, -1)
				}
			})
		})

		if len(snap.captures) > 0 {
			ui.Wrap(c.KeyStr("cap-bar")).W(ui.Fill).H(ui.Hug).Gap(5).
				Align(ui.AlignStart, ui.AlignCenter).
				Body(func() {
					for i, cp := range snap.captures {
						cp := cp
						active := cp.CaptureID == capSum.CaptureID || i == selCapIdx
						DevButton(c.KeyU64(cp.CaptureID), fmt.Sprintf("Cap #%d · %dp/%db", cp.CaptureID, cp.PrimCount, cp.BatchCount), BtnToggle, DevButtonOpts{
							Icon:      icon.Film,
							HasIcon:   true,
							Compact:   true,
							Active:    active,
							Accent:    ColIce,
							Fill:      ColIceFill,
							TestID:    fmt.Sprintf("perf-capture-chip-%d", cp.CaptureID),
							AriaLabel: fmt.Sprintf("Capture #%d", cp.CaptureID),
						}, func() {
							st.JumpToCapture(cp.CaptureID)
						})
					}
				})
		}
	})
	HairlineH(c.KeyStr("cap-bar-sep"))

	if !hasCap {
		ui.Row(c.KeyStr("no-cap")).W(ui.Fill).H(ui.Hug).Pad(ui.PadXY(10, 12)).Body(func() {
			ui.Text(c, "No active FramePlan capture — click Capture Now to snapshot primitives and batches.", StyleMonoSmall()).
				Fg(ColTextDim).Shrink(1).MinW(ui.Px(0))
		})
		return
	}

	// Summary metrics & EarlyZ bar.
	earlyZRatio := float32(0)
	if capSum.PrimCount > 0 && capSum.EarlyZPrims > 0 {
		earlyZRatio = min(float32(capSum.EarlyZPrims)/float32(capSum.PrimCount), 1)
	}
	ui.Col(c.KeyStr("cap-sum")).W(ui.Fill).H(ui.Hug).Bg(ColPlate).Pad(ui.PadXY(8, 5)).Gap(5).Body(func() {
		ui.Wrap(c.KeyStr("kpis")).W(ui.Fill).H(ui.Hug).Gap(10).Body(func() {
			renderMonoKV(c.KeyStr("cap"), "Cap", fmt.Sprintf("#%d", capSum.CaptureID), ColIce)
			renderMonoKV(c.KeyStr("prims"), "Prims", strconv.Itoa(capSum.PrimCount), ColText)
			renderMonoKV(c.KeyStr("batches"), "Batches", strconv.Itoa(capSum.BatchCount), ColBlue)
			renderMonoKV(c.KeyStr("layers"), "Layers", strconv.Itoa(capSum.LayerCount), ColOrange)
			renderMonoKV(c.KeyStr("ez"), "EarlyZ", fmt.Sprintf("%.0f%%", earlyZRatio*100), ColEmerald)
			if capSum.Viewport[0] > 0 && capSum.Viewport[1] > 0 {
				renderMonoKV(c.KeyStr("vp"), "VP", fmt.Sprintf("%dx%d@%.1fx", capSum.Viewport[0], capSum.Viewport[1], capSum.Scale), ColTextMuted)
			}
		})

		ui.Row(c.KeyStr("earlyz-bar")).W(ui.Fill).H(ui.Px(5)).
			Radius(3).
			Bg(ColTrackBg).
			Clip(ui.ClipRounded).
			Access(ui.Access{
				Role:   input.RoleGroup,
				Label:  "EarlyZ Efficiency Bar",
				TestID: "perf-earlyz-bar",
			}).
			Body(func() {
				if earlyZRatio > 0 {
					ui.Box(c.KeyStr("fill")).W(ui.Pct(max(earlyZRatio, 0.005))).H(ui.Fill).Bg(ColEmerald)
				}
			})
	})
	HairlineH(c.KeyStr("sum-sep"))

	// Draw-Order Primitive & Batch scrubber sliders + steppers.
	renderScrubberSlider(c.KeyStr("prim-scrub"), scrubberSliderCfg{
		title:       "Prim",
		curVal:      scrubPrim,
		maxVal:      capSum.PrimCount,
		accent:      ColIce,
		label:       "Draw-Order Primitive Scrubber",
		testID:      "perf-prim-scrubber",
		decTestID:   "perf-prim-step-dec",
		incTestID:   "perf-prim-step-inc",
		valuePrefix: "0..",
		onSet: func(next int) {
			st.SetScrubLimit(next, -1)
		},
	})
	HairlineH(c.KeyStr("prim-sep"))

	maxBatchIdx := max(len(capSum.Batches)-1, 0)
	renderScrubberSlider(c.KeyStr("batch-scrub"), scrubberSliderCfg{
		title:       "Batch",
		curVal:      scrubBatch,
		maxVal:      maxBatchIdx,
		disabled:    len(capSum.Batches) == 0,
		accent:      ColBlue,
		label:       "Draw-Order Batch Scrubber",
		testID:      "perf-batch-scrubber",
		decTestID:   "perf-batch-step-dec",
		incTestID:   "perf-batch-step-inc",
		valuePrefix: "#",
		onSet: func(next int) {
			st.SetScrubLimit(-1, next)
		},
	})
	HairlineH(c.KeyStr("batch-sep"))

	// Dense clickable batch list (VirtualList).
	renderScrubberBatchList(c, st, capSum.Batches, scrubBatch)

	// Scene Layers strip.
	if len(capSum.Layers) > 0 {
		HairlineH(c.KeyStr("layer-sep"))
		renderCaptureLayerStrip(c, st, capSum.Layers)
	}
}

type scrubberSliderCfg struct {
	title       string
	curVal      int
	maxVal      int
	disabled    bool
	accent      ui.Color
	label       string
	testID      string
	decTestID   string
	incTestID   string
	valuePrefix string
	onSet       func(int)
}

func renderScrubberSlider(c *ui.Ctx, cfg scrubberSliderCfg) {
	upper := max(cfg.maxVal, 0)
	desired := float64(upper)
	if cfg.curVal >= 0 {
		desired = min(max(float64(cfg.curVal), 0), float64(upper))
	}
	sliderVal := ui.Use(c.KeyStr("sv-"+cfg.decTestID), func() *ui.State[float64] {
		return ui.NewState(desired)
	})
	if sliderVal.Peek() != desired {
		sliderVal.Set(desired)
	}

	trackW := ui.Use(c.KeyStr("tw-"+cfg.decTestID), func() *ui.State[float32] {
		return ui.NewState[float32](280)
	})

	readout := fmt.Sprintf("All (%d)", upper)
	if cfg.disabled {
		readout = "None"
	} else if cfg.curVal >= 0 {
		readout = fmt.Sprintf("%s%d / %d", cfg.valuePrefix, cfg.curVal, upper)
	}

	effectiveCur := upper
	if cfg.curVal >= 0 {
		effectiveCur = min(cfg.curVal, upper)
	}

	ui.Col(c.KeyStr("col-" + cfg.decTestID)).W(ui.Fill).H(ui.Hug).Bg(ColPlate).Pad(ui.PadXY(10, 7)).Gap(4).Body(func() {
		ui.Row(c.KeyStr("hdr")).W(ui.Fill).H(ui.Hug).
			Align(ui.AlignSpaceBetween, ui.AlignCenter).Gap(6).Body(func() {
			ui.RichText(c.KeyStr("lbl"),
				ui.TextSpan{Text: cfg.title + " ", Color: ColTextMuted},
				ui.TextSpan{Text: readout, Color: cfg.accent},
			).TextStyle(StyleMonoSmall()).NoWrap(true).Truncate(ui.TruncateEnd).Shrink(1).MinW(ui.Px(0))

			ui.Row(c.KeyStr("steppers")).H(ui.Hug).Gap(4).Shrink(0).Align(ui.AlignEnd, ui.AlignCenter).Body(func() {
				if upper >= 10 {
					renderActionPill(c.KeyStr("dec10"), "-10", ColTextMuted, ColWell, ColBorder,
						"Decrease "+cfg.title+" by 10", cfg.decTestID+"10", func() {
							if cfg.disabled {
								return
							}
							cfg.onSet(max(effectiveCur-10, 0))
						})
				}
				renderActionPill(c.KeyStr("dec"), "-", ColText, ColWell, ColBorder,
					"Decrease "+cfg.title, cfg.decTestID, func() {
						if cfg.disabled {
							return
						}
						cfg.onSet(max(effectiveCur-1, 0))
					})
				renderActionPill(c.KeyStr("inc"), "+", ColText, ColWell, ColBorder,
					"Increase "+cfg.title, cfg.incTestID, func() {
						if cfg.disabled {
							return
						}
						cfg.onSet(min(effectiveCur+1, upper))
					})
				if upper >= 10 {
					renderActionPill(c.KeyStr("inc10"), "+10", ColTextMuted, ColWell, ColBorder,
						"Increase "+cfg.title+" by 10", cfg.incTestID+"10", func() {
							if cfg.disabled {
								return
							}
							cfg.onSet(min(effectiveCur+10, upper))
						})
				}
			})
		})

		maxSlider := float64(max(upper, 1))
		control.Slider(c.KeyStr("slider"), sliderVal, func(c *ui.Ctx, parts control.SliderParts) {
			tw := trackW.Get(c)
			parts.Root.W(ui.Fill).H(ui.Px(28)).
				Align(ui.AlignStart, ui.AlignCenter).
				OnLayout(func(bounds, _ geom.RectF) {
					if bounds.W > 0 && float32(bounds.W) != trackW.Peek() {
						trackW.Set(float32(bounds.W))
					}
				})
			parts.Track.W(ui.Fill).H(ui.Px(28)).
				Align(ui.AlignStart, ui.AlignCenter).
				Body(func() {
					ui.Row(c.KeyStr("rail")).W(ui.Fill).H(ui.Px(6)).Radius(3).
						Bg(ColTrackBg).
						Border(ui.Border{Width: 1, Color: ColHairline}).
						Clip(ui.ClipRounded).
						Body(func() {
							if parts.Fraction > 0 {
								ui.Box(c.KeyStr("fill")).W(ui.Pct(max(parts.Fraction, 0.005))).H(ui.Fill).Bg(cfg.accent)
							}
						})
				})
			thumbCol := ColText
			if parts.Dragging {
				thumbCol = cfg.accent
			}
			thumbX := parts.Fraction * max(tw-16, 0)
			parts.Thumb.Float().Pos(thumbX, 6).Size(ui.Px(16), ui.Px(16)).Radius(8).
				Bg(thumbCol).Border(ui.Border{Width: 2, Color: cfg.accent})
		}, control.SliderOpts{
			Min:      0,
			Max:      maxSlider,
			Step:     1,
			Disabled: cfg.disabled,
			Label:    cfg.label,
			TestID:   cfg.testID,
			ValueText: func(v float64) string {
				return fmt.Sprintf("%.0f / %d", v, upper)
			},
			OnChange: func(v float64) {
				cfg.onSet(int(math.Round(v)))
			},
		})
	})
}

func renderScrubberBatchList(c *ui.Ctx, st *Store, batches []ctl.BatchSummary, scrubBatch int) {
	ui.Col(c.KeyStr("batches")).W(ui.Fill).H(ui.Hug).Bg(ColPlate).Body(func() {
		ui.Wrap(c.KeyStr("hdr")).W(ui.Fill).H(ui.Hug).
			Bg(ColChrome).
			Pad(ui.PadXY(8, 4)).
			Gap(8).
			Align(ui.AlignSpaceBetween, ui.AlignCenter).
			Body(func() {
				batchTxt := "All"
				if scrubBatch >= 0 {
					batchTxt = fmt.Sprintf("#%d", scrubBatch)
				}
				ui.RichText(c.KeyStr("title"),
					ui.TextSpan{Text: "BATCHES ", Color: ColTextMuted},
					ui.TextSpan{Text: batchTxt, Color: ColBlue},
				).TextStyle(StyleSection()).NoWrap(true)

				ui.Row(c.KeyStr("tags")).H(ui.Hug).Gap(6).Align(ui.AlignEnd, ui.AlignCenter).Body(func() {
					renderBreakTag(c.KeyStr("layer"), "layer", ColOrange)
					renderBreakTag(c.KeyStr("clip"), "clip", ColAmber)
					renderBreakTag(c.KeyStr("kind"), "kind", ColViolet)
					renderBreakTag(c.KeyStr("blend"), "blend", ColCoral)
				})
			})
		HairlineH(c.KeyStr("hdr-sep"))

		if len(batches) == 0 {
			ui.Row(c.KeyStr("empty")).W(ui.Fill).H(ui.Hug).Pad(ui.PadXY(8, 6)).Body(func() {
				ui.Text(c, "No GPU batches recorded in capture.", StyleMonoSmall()).Fg(ColTextDim)
			})
			return
		}

		// Compute cumulative primitive ranges per batch.
		primStarts := make([]int, len(batches))
		running := 0
		for i, b := range batches {
			primStarts[i] = running
			running += b.PrimCount
		}

		const rowH = float32(24)
		listH := min(float32(len(batches))*rowH, 120)
		listScroll := ui.Use(c.KeyStr("batch-scroll"), func() *ui.ScrollState {
			return ui.NewScrollState()
		})

		if len(batches) <= 48 {
			pane.ScrollArea(c.KeyStr("batch-area"), listScroll, func(c *ui.Ctx) {
				ui.Col(c.KeyStr("rows")).W(ui.Fill).H(ui.Hug).
					Access(ui.Access{
						Role:   input.RoleList,
						Label:  "Draw-Order Batch List",
						TestID: "perf-batch-list",
					}).
					Body(func() {
						for idx, b := range batches {
							pStart := primStarts[idx]
							pEnd := pStart + max(b.PrimCount-1, 0)
							if b.PrimCount == 0 {
								pEnd = pStart
							}
							h := ui.Row(c.KeyInt(idx)).W(ui.Fill).H(ui.Px(rowH)).
								OnClick(func(*ui.InputEvent) {
									st.SetScrubLimit(-1, b.Index)
								})
							renderBatchRow(c, st, h, idx, b, pStart, pEnd, scrubBatch)
						}
					})
			}, pane.ScrollAreaOpts{
				Axes:          ui.ScrollVertical,
				ScrollbarSize: 5,
				Label:         "Batch List Scroll",
				RenderVBar:    devScrollVBar,
			}).W(ui.Fill).H(ui.Px(listH)).Bg(ColWell)
			return
		}

		ver := uint64(len(batches))<<32 | uint64(uint32(scrubBatch+1))
		collection.VirtualList(c.KeyStr("batch-vlist"), collection.VirtualListOpts{
			Scroll:         listScroll,
			ItemCount:      len(batches),
			RowHeight:      rowH,
			ViewportHeight: listH,
			Overscan:       1,
			Version:        ver,
			Label:          "Draw-Order Batch List",
			TestID:         "perf-batch-list",
			Container: func(c *ui.Ctx) ui.Handle {
				return ui.Col(c.KeyStr("root")).W(ui.Fill).H(ui.Px(listH)).Bg(ColWell)
			},
			OnActivate: func(idx int) {
				if idx >= 0 && idx < len(batches) {
					st.SetScrubLimit(-1, batches[idx].Index)
				}
			},
			RenderRow: func(c *ui.Ctx, h ui.Handle, idx int) {
				b := batches[idx]
				pStart := primStarts[idx]
				pEnd := pStart + max(b.PrimCount-1, 0)
				if b.PrimCount == 0 {
					pEnd = pStart
				}
				renderBatchRow(c, st, h, idx, b, pStart, pEnd, scrubBatch)
			},
		})
	})
}

func renderBatchRow(c *ui.Ctx, st *Store, h ui.Handle, idx int, b ctl.BatchSummary, pStart, pEnd, scrubBatch int) {
	breakCol := breakReasonColor(b.BreakReason)
	selected := scrubBatch == b.Index
	bg := ColPlate
	if idx%2 == 1 {
		bg = ColChrome
	}
	if selected {
		bg = ColActive
	}

	h.Bg(bg).
		HoverBg(ColHover).
		PressBg(ColActive).
		LookTransition().
		Border(ui.Border{Sides: [4]float32{0, 0, 1, 0}, Color: ColHairline}).
		Pad(ui.PadTRBL(0, 8, 0, 0)).
		Gap(6).
		Align(ui.AlignStart, ui.AlignCenter).
		Cursor(input.CursorPointer).
		Access(ui.Access{
			Role:    input.RoleButton,
			Label:   fmt.Sprintf("Batch %d %s (%d prims)", b.Index, b.Kind, b.PrimCount),
			TestID:  fmt.Sprintf("perf-batch-%d", b.Index),
			States:  input.AccessFocusable,
			Actions: input.ActionPress,
			OnAction: func(kind input.AccessActionKind, _ input.SurfaceEvent) bool {
				if kind == input.AccessPress {
					st.SetScrubLimit(-1, b.Index)
					return true
				}
				return false
			},
		}).
		Body(func() {
			ui.Box(c.KeyStr("brk")).W(ui.Px(3)).H(ui.Fill).Bg(breakCol).Shrink(0)
			ui.RichText(c.KeyStr("summary"),
				ui.TextSpan{Text: fmt.Sprintf("#%d ", b.Index), Color: ColIce},
				ui.TextSpan{Text: b.Kind + " ", Color: KindColor(b.Kind)},
				ui.TextSpan{Text: fmt.Sprintf("%d..%d (%dp)", pStart, pEnd, b.PrimCount), Color: ColText},
			).TextStyle(StyleMonoSmall()).NoWrap(true).Truncate(ui.TruncateEnd).Shrink(1).MinW(ui.Px(0))

			ui.Row(c.KeyStr("badges")).H(ui.Hug).Gap(4).Shrink(0).Align(ui.AlignEnd, ui.AlignCenter).Body(func() {
				if shortBrk := shortBreakLabel(b.BreakReason); shortBrk != "" {
					Chip(c, shortBrk, breakCol, ColWell)
				}
				Chip(c, fmt.Sprintf("L%d", b.LayerID), ColOrange, ColWell)
			})
		})
}

func shortBreakLabel(reason string) string {
	switch strings.ToLower(strings.TrimSpace(reason)) {
	case "layer_change":
		return "layer"
	case "clip_change":
		return "clip"
	case "kind_change":
		return "kind"
	case "blend_change":
		return "blend"
	default:
		return strings.TrimSpace(reason)
	}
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
	ui.Col(c.KeyStr("layers")).W(ui.Fill).H(ui.Hug).Bg(ColPlate).Pad(ui.PadXY(8, 5)).Gap(4).Body(func() {
		ui.Text(c, "SCENE LAYERS", StyleSection()).Fg(ColTextMuted).NoWrap(true)
		ui.Wrap(c).W(ui.Fill).H(ui.Hug).Gap(5).Body(func() {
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
				renderActionPill(c.KeyU64(uint64(layer.ID)), label, fg, ColChrome, ColHairline,
					fmt.Sprintf("Layer %d", layer.ID), fmt.Sprintf("perf-layer-%d", layer.ID), func() {
						st.JumpToLayer(layer.ID)
					})
			}
		})
	})
}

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
