package ui_test

import (
	"fmt"
	"github.com/ekesti/etch/gfx/geom"
	"github.com/ekesti/etch/gfx/paint"
	"github.com/ekesti/etch/gfx/scene"
	"github.com/ekesti/etch/gfx/text"
	rtcanvas "github.com/ekesti/etch/rt/canvas"
	"github.com/ekesti/etch/rt/enginetest"
	"github.com/ekesti/etch/rt/hit"
	"github.com/ekesti/etch/rt/motion"
	"github.com/ekesti/etch/rt/probe"
	"github.com/ekesti/etch/sys/input"
	"github.com/ekesti/etch/ui"
	"github.com/ekesti/etch/ui/uitest"
	"testing"
	"time"
	"unicode/utf16"
)

var (
	workloadComplexSidebarLabels = func() []string {
		out := make([]string, 2000)
		for i := range out {
			out[i] = fmt.Sprintf("src/pkg_%02d/mod_%04d.go", i/100, i)
		}
		return out
	}()

	workloadComplexGridCellLabels = func() [1500][3]string {
		var out [1500][3]string
		for i := range out {
			out[i][0] = fmt.Sprintf("svc-%04d", i)
			out[i][1] = fmt.Sprintf("%.2f ms", 0.35+float64(i%40)*0.04)
			out[i][2] = "healthy"
		}
		return out
	}()

	workloadComplexTaskLabels = func() []string {
		out := make([]string, 240)
		for i := range out {
			out[i] = fmt.Sprintf("Task #%03d — Render & Layout Pipeline", i)
		}
		return out
	}()

	workloadComplexMorphTitles = func() []string {
		out := make([]string, 48)
		for i := range out {
			out[i] = fmt.Sprintf("Workspace %02d", i+1)
		}
		return out
	}()
)

// ---------------------------------------------------------------------------
// 1. STUDIO WORKSPACE (2,000-row sticky sidebar + pulsing toolbar + RelayoutBoundary typing + inspector)
// ---------------------------------------------------------------------------

type workloadStudioScenario struct {
	tv         *uitest.TestView
	rootBuilds int
	docText    *ui.State[string]
	ime        *workloadIMEClient
	editorKey  ui.NodeKey
	badges     [12]*ui.State[ui.Color]
	sidebarSc  *ui.ScrollState
	hovers     int
}

func newWorkloadStudioScenario(tb testing.TB, backend string, rec *probe.Recorder) *workloadStudioScenario {
	tb.Helper()
	initial := "package main\n// Workload Realistic IDE Workspace"
	s := &workloadStudioScenario{
		docText:   ui.NewState(initial),
		ime:       newWorkloadIMEClient(initial),
		sidebarSc: ui.NewScrollState(),
	}
	idleBadge := ui.Hex(0x1E293B)
	hotBadge := ui.Hex(0x2563EB)
	for i := range s.badges {
		s.badges[i] = ui.NewState(idleBadge)
	}
	pulseSpec := ui.TransitionSpec{Duration: 800 * time.Millisecond, Bezier: motion.EaseInOut}
	bgRoot, bgPanel, bgRowEven, bgRowOdd := ui.Hex(0x0B1120), ui.Hex(0x111827), ui.Hex(0x162032), ui.Hex(0x1B263B)
	fg, muted := ui.Hex(0xF8FAFC), ui.Hex(0x94A3B8)
	hoverFn := func(bool) { s.hovers++ }

	tv, err := workloadNewView(backend, rec, func(c *ui.Ctx) {
		s.rootBuilds++
		ui.Col(c).Size(ui.Fill, ui.Fill).Bg(bgRoot).Body(func() {
			ui.Row(c).Size(ui.Fill, ui.Px(48)).Bg(bgPanel).
				Pad(ui.Edge{Left: 16, Right: 16, Top: 9, Bottom: 9}).Gap(8).
				Body(func() {
					pulse := ui.TransitionFrom(c, 0.35, 1.0, pulseSpec)
					ui.Box(c).Size(ui.Px(10), ui.Px(10)).Radius(5).BindOpacity(pulse).Bg(ui.Hex(0x22C55E))
					ui.Text(c, "Etch Studio — Complex Workspace", text.Style{Size: 15}).Fg(fg)
					ui.Spacer(c)
					for b := range 6 {
						ui.Key(c, b, func() {
							ui.Box(c).Size(ui.Px(74), ui.Px(28)).Bg(bgRowEven).Radius(6).
								Pad(ui.Edge{Left: 10, Top: 5}).Cursor(input.CursorPointer).OnClick(workloadNoopClick).
								Body(func() { ui.Text(c, fmt.Sprintf("Action %d", b+1), text.Style{Size: 12}).Fg(fg) })
						})
					}
				})

			ui.Row(c).Size(ui.Fill, ui.Fill).Body(func() {
				ui.Col(c).Size(ui.Px(260), ui.Fill).Bg(bgPanel).Clip(ui.ClipRect).
					Scroll(ui.ScrollOpts{State: s.sidebarSc, Axes: ui.ScrollVertical}).
					Pad(ui.Edge{Left: 8, Right: 8, Top: 8, Bottom: 8}).Gap(2).
					Body(func() {
						for sec := range 20 {
							ui.Key(c, sec, func() {
								ui.Col(c).Size(ui.Fill, ui.Hug).Gap(2).Body(func() {
									ui.Box(c).Size(ui.Fill, ui.Px(24)).Bg(ui.Hex(0x0F172A)).Radius(4).
										Sticky(ui.StickyTop(0)).Pad(ui.Edge{Left: 8, Top: 4}).
										Body(func() {
											ui.Text(c, fmt.Sprintf("PACKAGE %02d", sec), text.Style{Size: 11}).Fg(ui.Hex(0x38BDF8))
										})
									for r := range 100 {
										idx := sec*100 + r
										bg := bgRowEven
										if idx&1 == 1 {
											bg = bgRowOdd
										}
										ui.Key(c, r, func() {
											ui.Box(c).Size(ui.Fill, ui.Px(24)).Bg(bg).Radius(4).
												Pad(ui.Edge{Left: 10, Top: 4}).Cursor(input.CursorPointer).
												OnHover(hoverFn).OnClick(workloadNoopClick).
												Body(func() {
													ui.Text(c, workloadComplexSidebarLabels[idx], text.Style{Size: 11}).Fg(ui.Hex(0xCBD5E1))
												})
										})
									}
								})
							})
						}
					})

				ui.Col(c).Size(ui.Fill, ui.Fill).Pad(ui.Edge{Left: 20, Top: 16, Right: 20, Bottom: 16}).Gap(12).
					Body(func() {
						ui.Text(c, "main.go — Document Editor (RelayoutBoundary)", text.Style{Size: 14}).Fg(muted)
						ui.Row(c).Size(ui.Fill, ui.Fill).Gap(8).Body(func() {
							ui.Box(c).Size(ui.Px(36), ui.Fill).Bg(bgPanel).Radius(6).
								Draw(func(p *paint.Painter, b geom.RectF) {
									for ln := range 14 {
										p.FillRect(geom.RectF{X: 10, Y: float64(16 + ln*26), W: 14, H: 4}, paint.Hex(0x475569))
									}
								})
							s.editorKey = ui.Box(c).Size(ui.Fill, ui.Fill).RelayoutBoundary().
								Bg(ui.Hex(0x131C2E)).Radius(8).Border(ui.Border{Width: 1, Color: ui.Hex(0x3B82F6)}).
								Pad(ui.Edge{Left: 16, Top: 14, Right: 16, Bottom: 14}).
								Focusable().TextInput(ui.TextInputOpts{Client: s.ime, Purpose: input.TextPurposeNormal}).
								Body(func() {
									ui.TextState(c, s.docText, text.Style{Size: 15}).Fg(fg)
								}).Key()
						})
					})

				ui.Col(c).Size(ui.Px(240), ui.Fill).Bg(bgPanel).
					Pad(ui.Edge{Left: 12, Top: 14, Right: 12, Bottom: 14}).Gap(8).
					Body(func() {
						ui.Text(c, "Inspector Diagnostics", text.Style{Size: 13}).Fg(fg)
						for i := range s.badges {
							st := s.badges[i]
							ui.Key(c, i, func() {
								ui.Box(c).Size(ui.Fill, ui.Px(46)).Bg(ui.StateColor(c, st)).
									Radius(6).Border(ui.Border{Width: 1, Color: ui.Hex(0x334155)}).
									Pad(ui.Edge{Left: 10, Top: 8}).Cursor(input.CursorPointer).
									OnHover(func(entered bool) {
										s.hovers++
										if entered {
											st.Set(hotBadge)
										} else {
											st.Set(idleBadge)
										}
									}).
									OnClick(workloadNoopClick).
									Body(func() {
										ui.Text(c, fmt.Sprintf("Metric Probe #%02d", i+1), text.Style{Size: 12}).Fg(fg)
									})
							})
						}
					})
			})
		})
	})
	if err != nil {
		tb.Fatalf("workload studio NewTestView(%s): %v", backend, err)
	}
	s.tv = tv
	tv.StepFrame(0)
	tv.View.Focus(s.editorKey)
	tv.StepFrame(4 * time.Millisecond)

	if s.rootBuilds != 1 {
		tb.Fatalf("studio initial rootBuilds=%d, want 1", s.rootBuilds)
	}
	if live := tv.View.Dev().ArenaStats().LiveNodes; live < 2020 {
		tb.Fatalf("studio fairness: expected >=2020 L2 live nodes, got %d", live)
	}
	if chunks := tv.Harness.Surface.Scene().Slab().LiveChunks(); chunks == 0 || chunks >= 600 {
		tb.Fatalf("studio viewport windowing: expected bounded non-zero live chunks (<600), got %d", chunks)
	}
	if hits := tv.Harness.Surface.Hit().Len(); hits == 0 {
		tb.Fatalf("studio expected non-zero hit regions, got %d", hits)
	}
	return s
}

func (s *workloadStudioScenario) step(i int) {
	ts := time.Duration(i+2) * 8 * time.Millisecond
	switch i % 4 {
	case 0:
		s.ime.SetMarkedText(nil, "ni", input.TextRange{Start: 2, End: 2})
	case 1:
		s.ime.ReplaceText(nil, "日本語 ")
	case 2:
		s.ime.SetMarkedText(nil, "zh", input.TextRange{Start: 2, End: 2})
	default:
		s.ime.ReplaceText(nil, "func ")
	}
	if len(s.ime.units) > 200 {
		u := utf16.Encode([]rune("package main\n// "))
		s.ime.units = append([]uint16(nil), u...)
		s.ime.selStart, s.ime.selEnd, s.ime.hasMark = len(u), len(u), false
	}
	s.docText.Set(s.ime.String())

	if i&1 == 0 {
		s.tv.SendEvent(input.SurfaceEvent{Kind: input.PointerMove, X: 1160, Y: float64(100 + (i%12)*54), Timestamp: ts})
	} else {
		s.tv.SendEvent(input.SurfaceEvent{Kind: input.PointerMove, X: 120, Y: float64(90 + (i%16)*26), Timestamp: ts})
	}
	s.tv.StepFrame(8 * time.Millisecond)
}

// ---------------------------------------------------------------------------
// 2. MORPH GALLERY (Hero card -> Transition/Presence/Portal BackdropBlur morph)
// ---------------------------------------------------------------------------

type workloadMorphScenario struct {
	tv       *uitest.TestView
	builds   int
	selected *ui.State[int]
}

func newWorkloadMorphScenario(tb testing.TB, backend string, rec *probe.Recorder) *workloadMorphScenario {
	tb.Helper()
	const cols, rows = 8, 6
	s := &workloadMorphScenario{
		selected: ui.NewState(-1),
	}
	heroSpec := motion.TransitionSpec{Duration: 260 * time.Millisecond, Bezier: motion.EaseInOut}
	presSpec := motion.TransitionSpec{Duration: 240 * time.Millisecond, Bezier: motion.EaseOutCubic}
	cardBg, borderCol, fg := ui.Hex(0x1E293B), ui.Hex(0x334155), ui.Hex(0xF8FAFC)

	tv, err := workloadNewView(backend, rec, func(c *ui.Ctx) {
		s.builds++
		sel := s.selected.Get(c)
		heroT := float32(0)
		if sel >= 0 {
			heroT = 1
		}
		master := ui.Transition(c, heroT, heroSpec)
		gridScale := ui.Lerp(c, 1.0, 0.94, master)
		gridOp := ui.Lerp(c, 1.0, 0.55, master)

		ui.ZStack(c).Size(ui.Fill, ui.Fill).Bg(ui.Hex(0x0B1120)).Body(func() {
			ui.Col(c).Size(ui.Fill, ui.Fill).
				BindScale(gridScale).BindOpacity(gridOp).
				Pad(ui.Edge{Left: 24, Top: 24, Right: 24, Bottom: 24}).Gap(12).
				Body(func() {
					ui.Text(c, "Workload — Hero Morph Gallery (48 Cards + BackdropBlur Portal)", text.Style{Size: 16}).Fg(fg)
					for r := range rows {
						ui.Key(c, r, func() {
							ui.Row(c).Size(ui.Fill, ui.Px(108)).Gap(12).Body(func() {
								for col := range cols {
									idx := r*cols + col
									ui.Key(c, col, func() {
										ui.Box(c).Size(ui.Px(142), ui.Px(108)).
											Bg(cardBg).Radius(12).Border(ui.Border{Width: 1, Color: borderCol}).
											Pad(ui.Edge{Left: 12, Top: 12}).
											Cursor(input.CursorPointer).
											OnClick(workloadNoopClick).
											Body(func() {
												ui.Text(c, workloadComplexMorphTitles[idx], text.Style{Size: 13}).Fg(fg)
											})
									})
								}
							})
						})
					}
				})

			ui.Presence(c, sel >= 0, presSpec, func(c *ui.Ctx, st ui.PresenceState) {
				idx := max(sel, 0)
				srcX := float32((idx%cols)*154 + 24)
				srcY := float32((idx/cols)*120 + 60)
				dx := ui.Lerp(c, srcX-320, 0, st.Progress)
				dy := ui.Lerp(c, srcY-140, 0, st.Progress)
				sc := ui.Lerp(c, 0.32, 1.0, st.Progress)

				ui.Portal(c, ui.PortalOpts{ZOrder: 120, Modal: true}).Size(ui.Fill, ui.Fill).Body(func() {
					ui.Box(c).Size(ui.Fill, ui.Fill).
						BindOpacity(st.Progress).Bg(ui.RGBA(0.03, 0.05, 0.1, 0.55)).
						Blur(ui.Blur{Radius: 14, Backdrop: true})

					ui.Col(c).Size(ui.Px(640), ui.Px(500)).Pos(320, 140).
						BindTranslate(dx, dy).BindScale(sc).BindOpacity(st.Progress).
						Bg(ui.Hex(0x162032)).Radius(18).
						Shadow(ui.Shadow{Color: ui.RGBA(0, 0, 0, 0.45), Blur: 28, OffsetY: 14}).
						Border(ui.Border{Width: 1, Color: ui.Hex(0x38BDF8)}).
						Pad(ui.Edge{Left: 28, Top: 28, Right: 28, Bottom: 28}).Gap(14).
						Cursor(input.CursorPointer).OnClick(workloadNoopClick).
						Body(func() {
							ui.Text(c, workloadComplexMorphTitles[idx], text.Style{Size: 22}).Fg(fg)
							ui.Text(c, "Hero morph detail: Portal + BackdropBlur + Shadow + Master Transition", text.Style{Size: 13}).Fg(ui.Hex(0x94A3B8))
						})
				})
			})
		})
	})
	if err != nil {
		tb.Fatalf("workload morph NewTestView(%s): %v", backend, err)
	}
	s.tv = tv
	tv.StepFrame(0)
	if chunks := tv.Harness.Surface.Scene().Slab().LiveChunks(); chunks < 48 {
		tb.Fatalf("morph fairness: expected >=48 live chunks, got %d", chunks)
	}
	return s
}

func (s *workloadMorphScenario) step(i int) {
	if i%24 == 0 {
		s.selected.Set((i / 24) % 48)
	} else if i%24 == 12 {
		s.selected.Set(-1)
	}
	s.tv.StepFrame(8 * time.Millisecond)
}

// ---------------------------------------------------------------------------
// 3. ANIMATED LIST (200 keyed rows + key-pinned Springs + periodic reorder/filter churn)
// ---------------------------------------------------------------------------

type workloadAnimListScenario struct {
	tv        *uitest.TestView
	builds    int
	orderGen  *ui.State[int]
	filterCut *ui.State[bool]
	scrollSt  *ui.ScrollState
}

func newWorkloadAnimListScenario(tb testing.TB, backend string, rec *probe.Recorder) *workloadAnimListScenario {
	tb.Helper()
	const total = 200
	s := &workloadAnimListScenario{
		orderGen:  ui.NewState(0),
		filterCut: ui.NewState(false),
		scrollSt:  ui.NewScrollState(),
	}
	cardA, cardB, fg := ui.Hex(0x162032), ui.Hex(0x1E293B), ui.Hex(0xE2E8F0)

	tv, err := workloadNewView(backend, rec, func(c *ui.Ctx) {
		s.builds++
		gen := s.orderGen.Get(c)
		cut := s.filterCut.Get(c)

		ui.Col(c).Size(ui.Fill, ui.Fill).Bg(ui.Hex(0x0B1120)).Body(func() {
			ui.Row(c).Size(ui.Fill, ui.Px(48)).Bg(ui.Hex(0x111827)).
				Pad(ui.Edge{Left: 20, Top: 12}).
				Body(func() {
					ui.Text(c, "Workload — Animated Reorder/Filter Task List (200 Spring Rows)", text.Style{Size: 15}).Fg(fg)
				})

			ui.Box(c).Size(ui.Fill, ui.Fill).Clip(ui.ClipRect).
				Scroll(ui.ScrollOpts{State: s.scrollSt, Axes: ui.ScrollVertical}).
				Pad(ui.Edge{Left: 24, Right: 24, Top: 12, Bottom: 12}).
				Body(func() {
					slot := 0
					for idx := range total {
						id := idx
						if gen&1 == 1 {
							id = (idx*7 + gen*13) % total
						}
						if cut && id%3 != 0 {
							continue
						}
						targetY := float32(slot * 36)
						slot++
						ui.Key(c, id, func() {
							ySpring := ui.Spring(c, targetY, ui.SpringSnappy)
							bg := cardA
							if id&1 == 1 {
								bg = cardB
							}
							ui.Row(c).Size(ui.Px(1100), ui.Px(30)).
								Pos(0, 0).BindTranslateY(ySpring).
								Bg(bg).Radius(6).Border(ui.Border{Width: 1, Color: ui.Hex(0x334155)}).
								Pad(ui.Edge{Left: 12, Top: 6}).Cursor(input.CursorPointer).OnClick(workloadNoopClick).
								Body(func() {
									ui.Text(c, workloadComplexTaskLabels[id], text.Style{Size: 12}).Fg(fg)
								})
						})
					}
				})
		})
	})
	if err != nil {
		tb.Fatalf("workload animList NewTestView(%s): %v", backend, err)
	}
	s.tv = tv
	tv.StepFrame(0)
	if chunks := tv.Harness.Surface.Scene().Slab().LiveChunks(); chunks < 200 {
		tb.Fatalf("animList fairness: expected >=200 live chunks, got %d", chunks)
	}
	return s
}

func (s *workloadAnimListScenario) step(i int) {
	if i%32 == 0 {
		s.orderGen.Set(s.orderGen.Peek() + 1)
	} else if i%32 == 16 {
		s.filterCut.Set(!s.filterCut.Peek())
	}
	s.tv.StepFrame(8 * time.Millisecond)
}

// ---------------------------------------------------------------------------
// 4. LIVE DATA GRID (1,500x4 sticky table + 120 Hz scroll + 8 streaming live cells)
// ---------------------------------------------------------------------------

type workloadDataGridScenario struct {
	tv         *uitest.TestView
	rootBuilds int
	scrollSt   *ui.ScrollState
	liveMetric [8]*ui.State[string]
	liveColor  [8]*ui.State[ui.Color]
}

func newWorkloadDataGridScenario(tb testing.TB, backend string, rec *probe.Recorder) *workloadDataGridScenario {
	tb.Helper()
	s := &workloadDataGridScenario{
		scrollSt: ui.NewScrollState(),
	}
	for i := range s.liveMetric {
		s.liveMetric[i] = ui.NewState("0.42 ms")
		s.liveColor[i] = ui.NewState(ui.Hex(0x162032))
	}
	bgRoot, bgHead, evenBg, oddBg := ui.Hex(0x0B1120), ui.Hex(0x111827), ui.Hex(0x162032), ui.Hex(0x1B263B)
	fg, accent := ui.Hex(0xE2E8F0), ui.Hex(0x38BDF8)
	hoverFn := func(bool) {}

	tv, err := workloadNewView(backend, rec, func(c *ui.Ctx) {
		s.rootBuilds++
		ui.Col(c).Size(ui.Fill, ui.Fill).Bg(bgRoot).
			Scroll(ui.ScrollOpts{State: s.scrollSt, Axes: ui.ScrollVertical}).
			Pad(ui.Edge{Left: 20, Right: 20, Top: 12, Bottom: 12}).Gap(4).
			Body(func() {
				ui.Row(c).Size(ui.Fill, ui.Px(34)).Bg(bgHead).
					Sticky(ui.StickyTop(0)).Radius(6).
					Border(ui.Border{Width: 1, Color: ui.Hex(0x334155)}).
					Pad(ui.Edge{Left: 12, Right: 12, Top: 8}).Gap(16).
					Body(func() {
						ui.Box(c).Size(ui.Px(220), ui.Px(18)).Body(func() { ui.Text(c, "SERVICE", text.Style{Size: 12}).Fg(accent) })
						ui.Box(c).Size(ui.Px(220), ui.Px(18)).Body(func() { ui.Text(c, "LATENCY", text.Style{Size: 12}).Fg(accent) })
						ui.Box(c).Size(ui.Px(220), ui.Px(18)).Body(func() { ui.Text(c, "STATUS", text.Style{Size: 12}).Fg(accent) })
						ui.Box(c).Size(ui.Px(220), ui.Px(18)).Body(func() { ui.Text(c, "ACTION", text.Style{Size: 12}).Fg(accent) })
					})

				for r := range 1500 {
					bg := evenBg
					if r&1 == 1 {
						bg = oddBg
					}
					ui.Key(c, r, func() {
						row := ui.Row(c).Size(ui.Fill, ui.Px(28)).Radius(4).
							Pad(ui.Edge{Left: 12, Right: 12, Top: 5}).Gap(16).
							Cursor(input.CursorPointer).OnHover(hoverFn).OnClick(workloadNoopClick)
						if r < len(s.liveColor) {
							row.RelayoutBoundary().Bg(ui.StateColor(c, s.liveColor[r]))
						} else {
							row.Bg(bg)
						}
						row.Body(func() {
							ui.Box(c).Size(ui.Px(220), ui.Px(18)).
								Body(func() { ui.Text(c, workloadComplexGridCellLabels[r][0], text.Style{Size: 12}).Fg(fg) })
							ui.Box(c).Size(ui.Px(220), ui.Px(18)).
								Body(func() {
									if r < len(s.liveMetric) {
										ui.TextState(c, s.liveMetric[r], text.Style{Size: 12}).Fg(accent)
									} else {
										ui.Text(c, workloadComplexGridCellLabels[r][1], text.Style{Size: 12}).Fg(ui.Hex(0x94A3B8))
									}
								})
							ui.Box(c).Size(ui.Px(220), ui.Px(18)).
								Body(func() { ui.Text(c, workloadComplexGridCellLabels[r][2], text.Style{Size: 12}).Fg(ui.Hex(0x4ADE80)) })
							ui.Box(c).Size(ui.Px(120), ui.Px(18)).
								Body(func() { ui.Text(c, "Inspect", text.Style{Size: 12}).Fg(accent) })
						})
					})
				}
			})
	})
	if err != nil {
		tb.Fatalf("workload datagrid NewTestView(%s): %v", backend, err)
	}
	s.tv = tv
	tv.StepFrame(0)
	if s.rootBuilds != 1 {
		tb.Fatalf("datagrid initial rootBuilds=%d, want 1", s.rootBuilds)
	}
	if live := tv.View.Dev().ArenaStats().LiveNodes; live < 1500 {
		tb.Fatalf("datagrid fairness: expected >=1500 L2 live nodes, got %d", live)
	}
	if chunks := tv.Harness.Surface.Scene().Slab().LiveChunks(); chunks == 0 || chunks >= 600 {
		tb.Fatalf("datagrid viewport windowing: expected bounded non-zero chunks (<600), got %d", chunks)
	}
	return s
}

func (s *workloadDataGridScenario) step(i int) {
	ts := time.Duration(i+2) * 8 * time.Millisecond
	s.liveMetric[i%8].Set(fmt.Sprintf("%.2f ms", 0.30+float64(i%50)*0.02))
	if i&1 == 0 {
		s.liveColor[i%8].Set(ui.Hex(0x1E3A5F))
	} else {
		s.liveColor[i%8].Set(ui.Hex(0x162032))
	}
	dy := 18.0
	if i&64 != 0 {
		dy = -18.0
	}
	s.tv.SendEvent(input.SurfaceEvent{
		Kind: input.PointerScroll, X: 480, Y: 360, DY: dy,
		Precise: true, ScrollPhase: input.ScrollPhaseChanged, Timestamp: ts,
	})
	s.tv.SendEvent(input.SurfaceEvent{Kind: input.PointerMove, X: 480, Y: float64(80 + (i%16)*28), Timestamp: ts})
	s.tv.StepFrame(8 * time.Millisecond)
}

// ---------------------------------------------------------------------------
// 5. INCIPIT CANVAS (Chrome + 64-unit Anchor Canvas + DrawOver + Frosted Command Palette)
// ---------------------------------------------------------------------------

const workloadComplexIncipitUnits = 64

type workloadIncipitCanvasScenario struct {
	tv            *uitest.TestView
	builds        int
	subChunkSyncs int
	unmounts      int
	anchorLayer   scene.LayerID
	themeParams   [workloadComplexIncipitUnits]scene.ParamID
	paletteOpen   *ui.State[bool]
	paletteQuery  *ui.State[string]
}

func newWorkloadIncipitCanvasScenario(tb testing.TB, backend string, rec *probe.Recorder) *workloadIncipitCanvasScenario {
	tb.Helper()
	s := &workloadIncipitCanvasScenario{
		paletteOpen:  ui.NewState(false),
		paletteQuery: ui.NewState("jump to section"),
	}
	var canvas *rtcanvas.Canvas
	palSpec := motion.TransitionSpec{Duration: 180 * time.Millisecond, Bezier: motion.EaseStandard}
	fg := ui.Hex(0xF8FAFC)

	tv, err := workloadNewView(backend, rec, func(c *ui.Ctx) {
		s.builds++
		open := s.paletteOpen.Get(c)
		ui.ZStack(c).Size(ui.Fill, ui.Fill).Bg(ui.Hex(0x0B1220)).Body(func() {
			ui.Col(c).Size(ui.Fill, ui.Fill).Body(func() {
				ui.Row(c).Size(ui.Fill, ui.Px(48)).Bg(ui.Hex(0x111827)).
					Pad(ui.Edge{Left: 16, Right: 16, Top: 9, Bottom: 9}).Gap(8).
					Body(func() {
						ui.Text(c, "Workload — 64-Block Anchor Canvas + Frosted Command Palette", text.Style{Size: 15}).Fg(fg)
						ui.Spacer(c)
						for b := range 8 {
							ui.Key(c, b, func() {
								ui.Box(c).Size(ui.Px(68), ui.Px(28)).Bg(ui.Hex(0x1E293B)).Radius(6).
									Pad(ui.Edge{Left: 10, Top: 6}).Cursor(input.CursorPointer).OnClick(workloadNoopClick).
									Body(func() { ui.Text(c, fmt.Sprintf("Tool %d", b+1), text.Style{Size: 12}).Fg(fg) })
							})
						}
					})
				ui.Row(c).Size(ui.Fill, ui.Fill).Body(func() {
					ui.Col(c).Size(ui.Px(220), ui.Fill).Bg(ui.Hex(0x162032)).
						Pad(ui.Edge{Left: 12, Top: 14, Right: 12, Bottom: 14}).Gap(6).
						Body(func() {
							for i := range 16 {
								ui.Key(c, i, func() {
									ui.Box(c).Size(ui.Fill, ui.Px(26)).Bg(ui.Hex(0x1E293B)).Radius(5).
										Pad(ui.Edge{Left: 8, Top: 5}).Cursor(input.CursorPointer).OnClick(workloadNoopClick).
										Body(func() { ui.Text(c, workloadOutlineLabels[i], text.Style{Size: 11}).Fg(ui.Hex(0xCBD5E1)) })
								})
							}
						})
					ui.Box(c).Size(ui.Fill, ui.Fill).
						Anchor(func(a *ui.NodeAnchor) {
							s.anchorLayer = a.Layer
							if canvas == nil && a.Visible {
								canvas = rtcanvas.NewCanvas(a.Surface, a.Layer, 0)
								sc := a.Surface.Scene()
								for u := range workloadComplexIncipitUnits {
									pID, _ := sc.Params().Alloc(scene.ParamEntry{Color: [4]float32{0.92, 0.94, 0.98, 1}})
									s.themeParams[u] = pID
									y := float32(u * 72)
									canvas.AllocSubChunk(int32(u), []scene.Primitive{
										scene.RectPrimitive(a.Layer, 24, y+8, 960, 60, [4]float32{8, 8, 8, 8}, 0, pID, 0),
										scene.InlineRectPrimitive(a.Layer, 48, y+20, 460, 12, [4]float32{2, 2, 2, 2}, 0, scene.PackRGBA8(56, 189, 248, 220)),
									})
									canvas.AddPersistentHitRegion(hit.Region{
										NodeID: uint64(60000 + u),
										Bounds: geom.RectF{X: 24, Y: float64(y + 8), W: 960, H: 60},
										Flags:  hit.FlagHoverable | hit.FlagFocusable,
									})
									s.subChunkSyncs++
								}
								a.OnUnmount = func() {
									s.unmounts++
									sc := a.Surface.Scene()
									for u := range workloadComplexIncipitUnits {
										if s.themeParams[u] != 0 {
											sc.Params().Free(s.themeParams[u])
											s.themeParams[u] = 0
										}
									}
									if canvas != nil {
										canvas.Free()
										canvas = nil
									}
								}
							} else if canvas != nil {
								canvas.SetLayer(a.Layer, 0, 1)
							}
						}).
						DrawOver(func(p *paint.Painter, _ geom.RectF) {
							p.RoundedRect(geom.RectF{X: 48, Y: 48, W: 360, H: 22}, [4]float32{3, 3, 3, 3}, paint.RGBA(0.22, 0.56, 0.96, 0.25))
							p.FillRect(geom.RectF{X: 48, Y: 48, W: 2, H: 22}, paint.Hex(0x38BDF8))
						})
				})
			})

			ui.Presence(c, open, palSpec, func(c *ui.Ctx, st ui.PresenceState) {
				ui.Portal(c, ui.PortalOpts{ZOrder: 100}).Size(ui.Px(520), ui.Px(260)).
					Pos(380, 110).BindTranslateY(ui.Lerp(c, -16, 0, st.Progress)).BindOpacity(st.Progress).
					Bg(ui.RGBA(0.1, 0.14, 0.24, 0.65)).Radius(14).
					Blur(ui.Blur{Radius: 16, Backdrop: true}).
					Shadow(ui.Shadow{Color: ui.RGBA(0, 0, 0, 0.45), Blur: 24, OffsetY: 10}).
					Border(ui.Border{Width: 1, Color: ui.RGBA(1, 1, 1, 0.22)}).
					Pad(ui.Edge{Left: 18, Top: 16, Right: 18, Bottom: 16}).Gap(10).
					Body(func() {
						ui.TextState(c, s.paletteQuery, text.Style{Size: 15}).Fg(fg)
						for r := range 4 {
							ui.Key(c, r, func() {
								ui.Row(c).Size(ui.Fill, ui.Px(34)).Bg(ui.RGBA(1, 1, 1, 0.08)).Radius(6).
									Pad(ui.Edge{Left: 10, Top: 8}).
									Body(func() { ui.Text(c, fmt.Sprintf("Command Result %d", r+1), text.Style{Size: 12}).Fg(fg) })
							})
						}
					})
			})
		})
	})
	if err != nil {
		tb.Fatalf("workload incipit NewTestView(%s): %v", backend, err)
	}
	s.tv = tv
	tv.StepFrame(0)
	if s.subChunkSyncs != workloadComplexIncipitUnits || s.anchorLayer == 0 {
		tb.Fatalf("incipit initial setup failed: syncs=%d layer=%d", s.subChunkSyncs, s.anchorLayer)
	}
	return s
}

func (s *workloadIncipitCanvasScenario) step(i int) {
	sc := s.tv.Harness.Surface.Scene()
	t := float32(i&63) / 63.0
	sc.Layers().SetTransform(s.anchorLayer, scene.TranslateTransform(0, -float32(i%480)*1.5))
	col := [4]float32{0.92 - 0.80*t, 0.94 - 0.78*t, 0.98 - 0.74*t, 1}
	params := sc.Params()
	for u := range workloadComplexIncipitUnits {
		params.Set(s.themeParams[u], scene.ParamEntry{Color: col})
	}
	s.tv.Harness.Surface.MarkDirty(input.DirtyParam)
	if i%30 == 0 {
		s.paletteOpen.Set(!s.paletteOpen.Peek())
	} else if s.paletteOpen.Peek() && i%3 == 0 {
		s.paletteQuery.Set(fmt.Sprintf("search frame %d", i))
	}
	s.tv.StepFrame(8 * time.Millisecond)
}

// ---------------------------------------------------------------------------
// Fairness & Multi-Backend Correctness Verification
// ---------------------------------------------------------------------------

func TestComplexWorkloadScenariosFairnessAndParity(t *testing.T) {
	t.Parallel()
	backends := enginetest.AvailableBackends()
	if len(backends) == 0 {
		t.Fatal("expected at least software backend")
	}
	for _, bk := range backends {
		bk := bk
		t.Run(bk, func(t *testing.T) {
			if bk == "software" {
				t.Parallel()
			}
			t.Run("studio-workspace", func(t *testing.T) {
				if bk == "software" {
					t.Parallel()
				}
				s := newWorkloadStudioScenario(t, bk, probe.NewRecorder(true))
				defer s.tv.Close()
				w, h, before := s.tv.Readback()
				workloadAssertNonBlank(t, "studio-before", w, h, before)
				for i := range 8 {
					s.step(i)
				}
				if s.rootBuilds != 1 {
					t.Fatalf("studio caused unexpected root rebuilds: %d", s.rootBuilds)
				}
				_, _, after := s.tv.Readback()
				workloadAssertPixelsDiffer(t, "studio-delta", before, after, w, h)
			})

			t.Run("morph-gallery", func(t *testing.T) {
				if bk == "software" {
					t.Parallel()
				}
				s := newWorkloadMorphScenario(t, bk, probe.NewRecorder(true))
				defer s.tv.Close()
				w, h, f0 := s.tv.Readback()
				workloadAssertNonBlank(t, "morph-f0", w, h, f0)
				for i := range 16 {
					s.step(i)
				}
				_, _, f1 := s.tv.Readback()
				workloadAssertPixelsDiffer(t, "morph-delta", f0, f1, w, h)
				s.selected.Set(-1)
				s.tv.Settle(90)
				if got := s.tv.Harness.Surface.Hit().Len(); got != 48 {
					t.Fatalf("morph expected 48 hit regions after dismiss settle, got %d", got)
				}
			})

			t.Run("animated-list", func(t *testing.T) {
				if bk == "software" {
					t.Parallel()
				}
				s := newWorkloadAnimListScenario(t, bk, probe.NewRecorder(true))
				defer s.tv.Close()
				w, h, f0 := s.tv.Readback()
				workloadAssertNonBlank(t, "animList-f0", w, h, f0)
				for i := range 36 {
					s.step(i)
				}
				_, _, f1 := s.tv.Readback()
				workloadAssertPixelsDiffer(t, "animList-delta", f0, f1, w, h)
			})

			t.Run("live-data-grid", func(t *testing.T) {
				if bk == "software" {
					t.Parallel()
				}
				s := newWorkloadDataGridScenario(t, bk, probe.NewRecorder(true))
				defer s.tv.Close()
				w, h, f0 := s.tv.Readback()
				workloadAssertNonBlank(t, "datagrid-f0", w, h, f0)
				for i := range 8 {
					s.step(i)
				}
				if s.rootBuilds != 1 {
					t.Fatalf("datagrid caused unexpected root rebuilds: %d", s.rootBuilds)
				}
				if _, sy := s.scrollSt.Offset(); sy <= 0 {
					t.Fatalf("datagrid expected positive scroll Y offset, got %v", sy)
				}
				_, _, f1 := s.tv.Readback()
				workloadAssertPixelsDiffer(t, "datagrid-delta", f0, f1, w, h)
			})

			t.Run("incipit-canvas", func(t *testing.T) {
				if bk == "software" {
					t.Parallel()
				}
				s := newWorkloadIncipitCanvasScenario(t, bk, probe.NewRecorder(true))
				w, h, f0 := s.tv.Readback()
				workloadAssertNonBlank(t, "incipit-f0", w, h, f0)
				for i := range 10 {
					s.step(i)
				}
				if s.subChunkSyncs != workloadComplexIncipitUnits {
					t.Fatalf("incipit canvas repainted subchunks unexpectedly: %d", s.subChunkSyncs)
				}
				_, _, f1 := s.tv.Readback()
				workloadAssertPixelsDiffer(t, "incipit-delta", f0, f1, w, h)
				s.tv.Close()
				if s.unmounts != 1 {
					t.Fatalf("incipit expected Anchor OnUnmount=1, got %d", s.unmounts)
				}
			})
		})
	}
}

// ---------------------------------------------------------------------------
