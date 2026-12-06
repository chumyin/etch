package devtools

import (
	"fmt"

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
	perfSubTasks    perfSubView = "tasks"
)

var perfSubViews = []perfSubView{
	perfSubTimeline,
	perfSubScrubber,
	perfSubPixel,
	perfSubAtlas,
	perfSubTasks,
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
	case perfSubTasks:
		return "Tasks"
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
	case perfSubTasks:
		return "Tasks"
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
	case perfSubTasks:
		return icon.Cpu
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
								case perfSubTasks:
									renderPerfTasksSubView(c, st)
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
