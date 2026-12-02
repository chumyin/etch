package ui_test

import (
	"fmt"
	"testing"
	"time"
	"unicode/utf16"

	"github.com/ekesti/etch/gfx/geom"
	"github.com/ekesti/etch/gfx/paint"
	"github.com/ekesti/etch/gfx/scene"
	"github.com/ekesti/etch/gfx/text"
	"github.com/ekesti/etch/rt/engine"
	"github.com/ekesti/etch/rt/hit"
	"github.com/ekesti/etch/rt/motion"
	"github.com/ekesti/etch/rt/probe"
	"github.com/ekesti/etch/ui"
)

const (
	stage4Width  = 1280
	stage4Height = 800
	stage4Scale  = 2.0
)

var (
	stage4NoopClick = func(*ui.InputEvent) {}

	stage4SidebarLabels = func() []string {
		out := make([]string, 2000)
		for i := range out {
			out[i] = fmt.Sprintf("src/pkg_%02d/mod_%04d.go", i/100, i)
		}
		return out
	}()

	stage4GridCellLabels = func() [1500][3]string {
		var out [1500][3]string
		for i := range out {
			out[i][0] = fmt.Sprintf("svc-%04d", i)
			out[i][1] = fmt.Sprintf("%.2f ms", 0.35+float64(i%40)*0.04)
			out[i][2] = "healthy"
		}
		return out
	}()

	stage4TaskLabels = func() []string {
		out := make([]string, 240)
		for i := range out {
			out[i] = fmt.Sprintf("Task #%03d — Render & Layout Pipeline", i)
		}
		return out
	}()

	stage4MorphTitles = func() []string {
		out := make([]string, 48)
		for i := range out {
			out[i] = fmt.Sprintf("Workspace %02d", i+1)
		}
		return out
	}()
)

func stage4NewView(backend string, rec *probe.Recorder, root func(*ui.Ctx)) (*ui.TestView, error) {
	return ui.NewTestView(root, ui.TestViewOptions{
		Width:   stage4Width,
		Height:  stage4Height,
		Scale:   stage4Scale,
		Backend: backend,
		Probe:   rec,
	})
}

// ---------------------------------------------------------------------------
// 1. STUDIO WORKSPACE (2,000-row sticky sidebar + pulsing toolbar + RelayoutBoundary typing + inspector)
// ---------------------------------------------------------------------------

type stage4StudioScenario struct {
	tv         *ui.TestView
	rootBuilds int
	docText    *ui.State[string]
	ime        *stage3IMEClient
	editorKey  ui.NodeKey
	badges     [12]*ui.State[ui.Color]
	sidebarSc  *ui.ScrollState
	hovers     int
}

func newStage4StudioScenario(tb testing.TB, backend string, rec *probe.Recorder) *stage4StudioScenario {
	tb.Helper()
	initial := "package main\n// Stage 4 Realistic IDE Workspace"
	s := &stage4StudioScenario{
		docText:   ui.NewState(initial),
		ime:       newStage3IMEClient(initial),
		sidebarSc: ui.NewScrollState(),
	}
	idleBadge := ui.Hex(0x1E293B)
	hotBadge := ui.Hex(0x2563EB)
	for i := range s.badges {
		s.badges[i] = ui.NewState(idleBadge)
	}
	pulseSpec := motion.TweenSpec{Duration: 800 * time.Millisecond, Repeat: -1, Reverse: true, Bezier: motion.EaseInOut}
	bgRoot, bgPanel, bgRowEven, bgRowOdd := ui.Hex(0x0B1120), ui.Hex(0x111827), ui.Hex(0x162032), ui.Hex(0x1B263B)
	fg, muted := ui.Hex(0xF8FAFC), ui.Hex(0x94A3B8)
	hoverFn := func(bool) { s.hovers++ }

	tv, err := stage4NewView(backend, rec, func(c *ui.Ctx) {
		s.rootBuilds++
		ui.Col(c).Size(ui.Fill, ui.Fill).Bg(bgRoot).Body(func() {
			// Toolbar with pulsing sync indicator + 6 interactive buttons
			ui.Row(c.KeyStr("toolbar")).Size(ui.Fill, ui.Px(48)).Bg(bgPanel).
				Pad(ui.Edge{Left: 16, Right: 16, Top: 9, Bottom: 9}).Gap(8).
				Body(func() {
					pulse := ui.Tween(c, "syncDot", 0.35, 1.0, pulseSpec)
					ui.Box(c.KeyStr("dot")).Size(ui.Px(10), ui.Px(10)).Radius(5).Opacity(pulse).Bg(ui.Hex(0x22C55E))
					ui.Text(c, "Etch Studio — Complex Workspace", text.Style{Size: 15}).Fg(fg)
					ui.Spacer(c)
					for b := range 6 {
						ui.Box(c.KeyInt(9000+b)).Size(ui.Px(74), ui.Px(28)).Bg(bgRowEven).Radius(6).
							Pad(ui.Edge{Left: 10, Top: 5}).Cursor(geom.CursorPointer).OnClick(stage4NoopClick).
							Body(func() { ui.Text(c, fmt.Sprintf("Action %d", b+1), text.Style{Size: 12}).Fg(fg) })
					}
				})

			// 3-pane body
			ui.Row(c.KeyStr("panes")).Size(ui.Fill, ui.Fill).Body(func() {
				// Left sidebar: 2,000 painted+text interactive rows + Sticky headers
				ui.Col(c.KeyStr("sidebar")).Size(ui.Px(260), ui.Fill).Bg(bgPanel).Clip(ui.ClipRect).
					ScrollState(s.sidebarSc, ui.ScrollOpts{Axes: ui.ScrollVertical}).
					Pad(ui.Edge{Left: 8, Right: 8, Top: 8, Bottom: 8}).Gap(2).
					Body(func() {
						for sec := range 20 {
							ui.Col(c.KeyInt(5000 + sec)).Size(ui.Fill, ui.Hug).Gap(2).Body(func() {
								ui.Box(c.KeyInt(6000+sec)).Size(ui.Fill, ui.Px(24)).Bg(ui.Hex(0x0F172A)).Radius(4).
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
									ui.Box(c.KeyInt(idx)).Size(ui.Fill, ui.Px(24)).Bg(bg).Radius(4).
										Pad(ui.Edge{Left: 10, Top: 4}).Cursor(geom.CursorPointer).
										OnHover(hoverFn).OnClick(stage4NoopClick).
										Body(func() {
											ui.Text(c, stage4SidebarLabels[idx], text.Style{Size: 11}).Fg(ui.Hex(0xCBD5E1))
										})
								}
							})
						}
					})

				// Center isolated editor + .Draw gutter
				ui.Col(c.KeyStr("editorPane")).Size(ui.Fill, ui.Fill).Pad(ui.Edge{Left: 20, Top: 16, Right: 20, Bottom: 16}).Gap(12).
					Body(func() {
						ui.Text(c, "main.go — Document Editor (RelayoutBoundary)", text.Style{Size: 14}).Fg(muted)
						ui.Row(c.KeyStr("editorRow")).Size(ui.Fill, ui.Fill).Gap(8).Body(func() {
							ui.Box(c.KeyStr("gutter")).Size(ui.Px(36), ui.Fill).Bg(bgPanel).Radius(6).
								Draw(func(p *paint.Painter, b geom.RectF) {
									for ln := range 14 {
										p.FillRect(geom.RectF{X: 10, Y: float64(16 + ln*26), W: 14, H: 4}, paint.Hex(0x475569))
									}
								})
							s.editorKey = c.KeyStrID("editorInput")
							ui.Box(c.KeyStr("editorInput")).Size(ui.Fill, ui.Fill).RelayoutBoundary().
								Bg(ui.Hex(0x131C2E)).Radius(8).Border(ui.Border{Width: 1, Color: ui.Hex(0x3B82F6)}).
								Pad(ui.Edge{Left: 16, Top: 14, Right: 16, Bottom: 14}).
								Focusable().TextInput(s.ime, geom.TextPurposeNormal).
								Body(func() {
									ui.TextState(c, s.docText, text.Style{Size: 15}).Fg(fg)
								})
						})
					})

				// Right inspector: 12 reactive StateColor cards
				ui.Col(c.KeyStr("inspector")).Size(ui.Px(240), ui.Fill).Bg(bgPanel).
					Pad(ui.Edge{Left: 12, Top: 14, Right: 12, Bottom: 14}).Gap(8).
					Body(func() {
						ui.Text(c, "Inspector Diagnostics", text.Style{Size: 13}).Fg(fg)
						for i := range s.badges {
							st := s.badges[i]
							ui.Box(c.KeyInt(7000+i)).Size(ui.Fill, ui.Px(46)).Bg(ui.StateColor(c, st)).
								Radius(6).Border(ui.Border{Width: 1, Color: ui.Hex(0x334155)}).
								Pad(ui.Edge{Left: 10, Top: 8}).Cursor(geom.CursorPointer).
								OnHover(func(entered bool) {
									s.hovers++
									if entered {
										st.Set(hotBadge)
									} else {
										st.Set(idleBadge)
									}
								}).
								OnClick(stage4NoopClick).
								Body(func() {
									ui.Text(c, fmt.Sprintf("Metric Probe #%02d", i+1), text.Style{Size: 12}).Fg(fg)
								})
						}
					})
			})
		})
	})
	if err != nil {
		tb.Fatalf("stage4 studio NewTestView(%s): %v", backend, err)
	}
	s.tv = tv
	tv.StepFrame(0)
	tv.View.Focus(s.editorKey)
	tv.StepFrame(4 * time.Millisecond)

	if s.rootBuilds != 1 {
		tb.Fatalf("studio initial rootBuilds=%d, want 1", s.rootBuilds)
	}
	if chunks := tv.Harness.Surface.Scene().Slab().LiveChunks(); chunks < 2020 {
		tb.Fatalf("studio fairness: expected >=2020 live chunks, got %d", chunks)
	}
	if hits := tv.Harness.Surface.Hit().Len(); hits < 2018 {
		tb.Fatalf("studio fairness: expected >=2018 hit regions, got %d", hits)
	}
	return s
}

func (s *stage4StudioScenario) step(i int) {
	ts := time.Duration(i+2) * 8 * time.Millisecond
	switch i % 4 {
	case 0:
		s.ime.SetMarkedText(nil, "ni", geom.TextRange{Start: 2, End: 2})
	case 1:
		s.ime.ReplaceText(nil, "日本語 ")
	case 2:
		s.ime.SetMarkedText(nil, "zh", geom.TextRange{Start: 2, End: 2})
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
		s.tv.SendEvent(geom.SurfaceEvent{Kind: geom.PointerMove, X: 1160, Y: float64(100 + (i%12)*54), Timestamp: ts})
	} else {
		s.tv.SendEvent(geom.SurfaceEvent{Kind: geom.PointerMove, X: 120, Y: float64(90 + (i%16)*26), Timestamp: ts})
	}
	s.tv.StepFrame(8 * time.Millisecond)
}

// ---------------------------------------------------------------------------
// 2. MORPH GALLERY (Hero card -> Transition/Presence/Portal BackdropBlur morph)
// ---------------------------------------------------------------------------

type stage4MorphScenario struct {
	tv       *ui.TestView
	builds   int
	selected *ui.State[int]
}

func newStage4MorphScenario(tb testing.TB, backend string, rec *probe.Recorder) *stage4MorphScenario {
	tb.Helper()
	const cols, rows = 8, 6
	s := &stage4MorphScenario{
		selected: ui.NewState(-1),
	}
	heroSpec := motion.TransitionSpec{Duration: 260 * time.Millisecond, Bezier: motion.EaseInOut}
	presSpec := motion.TransitionSpec{Duration: 240 * time.Millisecond, Bezier: motion.EaseOutCubic}
	cardBg, borderCol, fg := ui.Hex(0x1E293B), ui.Hex(0x334155), ui.Hex(0xF8FAFC)

	tv, err := stage4NewView(backend, rec, func(c *ui.Ctx) {
		s.builds++
		sel := s.selected.Get(c)
		heroT := float32(0)
		if sel >= 0 {
			heroT = 1
		}
		master := ui.Transition(c, "heroMaster", heroT, heroSpec)
		gridScale := ui.Lerp(c, 1.0, 0.94, master)
		gridOp := ui.Lerp(c, 1.0, 0.55, master)

		ui.ZStack(c).Size(ui.Fill, ui.Fill).Bg(ui.Hex(0x0B1120)).Body(func() {
			ui.Col(c.KeyStr("gallery")).Size(ui.Fill, ui.Fill).
				Scale(gridScale).Opacity(gridOp).
				Pad(ui.Edge{Left: 24, Top: 24, Right: 24, Bottom: 24}).Gap(12).
				Body(func() {
					ui.Text(c, "Stage 4 — Hero Morph Gallery (48 Cards + BackdropBlur Portal)", text.Style{Size: 16}).Fg(fg)
					for r := range rows {
						ui.Row(c.KeyInt(100+r)).Size(ui.Fill, ui.Px(108)).Gap(12).Body(func() {
							for col := range cols {
								idx := r*cols + col
								ui.Box(c.KeyInt(idx)).Size(ui.Px(142), ui.Px(108)).
									Bg(cardBg).Radius(12).Border(ui.Border{Width: 1, Color: borderCol}).
									Pad(ui.Edge{Left: 12, Top: 12}).
									Cursor(geom.CursorPointer).
									OnClick(stage4NoopClick).
									Body(func() {
										ui.Text(c, stage4MorphTitles[idx], text.Style{Size: 13}).Fg(fg)
									})
							}
						})
					}
				})

			ui.Presence(c, "heroPortal", sel >= 0, presSpec, func(c *ui.Ctx, st ui.PresenceState) {
				idx := max(sel, 0)
				srcX := float32((idx%cols)*154 + 24)
				srcY := float32((idx/cols)*120 + 60)
				dx := ui.Lerp(c, srcX-320, 0, st.Progress)
				dy := ui.Lerp(c, srcY-140, 0, st.Progress)
				sc := ui.Lerp(c, 0.32, 1.0, st.Progress)

				ui.Portal(c, ui.PortalOpts{ZOrder: 120, Modal: true}).Size(ui.Fill, ui.Fill).Body(func() {
					// Translucent backdrop scrim
					ui.Box(c.KeyStr("scrim")).Size(ui.Fill, ui.Fill).
						Opacity(st.Progress).Bg(ui.RGBA(0.03, 0.05, 0.1, 0.55)).
						Blur(ui.Blur{Radius: 14, Backdrop: true})

					// Morphing hero detail card
					ui.Col(c.KeyStr("detailSheet")).Size(ui.Px(640), ui.Px(500)).Pos(320, 140).
						Translate(dx, dy).Scale(sc).Opacity(st.Progress).
						Bg(ui.Hex(0x162032)).Radius(18).
						Shadow(ui.Shadow{Color: ui.RGBA(0, 0, 0, 0.45), Blur: 28, OffsetY: 14}).
						Border(ui.Border{Width: 1, Color: ui.Hex(0x38BDF8)}).
						Pad(ui.Edge{Left: 28, Top: 28, Right: 28, Bottom: 28}).Gap(14).
						Cursor(geom.CursorPointer).OnClick(stage4NoopClick).
						Body(func() {
							ui.Text(c, stage4MorphTitles[idx], text.Style{Size: 22}).Fg(fg)
							ui.Text(c, "Hero morph detail: Portal + BackdropBlur + Shadow + Master Transition", text.Style{Size: 13}).Fg(ui.Hex(0x94A3B8))
						})
				})
			})
		})
	})
	if err != nil {
		tb.Fatalf("stage4 morph NewTestView(%s): %v", backend, err)
	}
	s.tv = tv
	tv.StepFrame(0)
	if chunks := tv.Harness.Surface.Scene().Slab().LiveChunks(); chunks < 48 {
		tb.Fatalf("morph fairness: expected >=48 live chunks, got %d", chunks)
	}
	return s
}

func (s *stage4MorphScenario) step(i int) {
	// Flip selection every 12 frames (including mid-exit reversals!).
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

type stage4AnimListScenario struct {
	tv        *ui.TestView
	builds    int
	orderGen  *ui.State[int]
	filterCut *ui.State[bool]
	scrollSt  *ui.ScrollState
}

func newStage4AnimListScenario(tb testing.TB, backend string, rec *probe.Recorder) *stage4AnimListScenario {
	tb.Helper()
	const total = 200
	s := &stage4AnimListScenario{
		orderGen:  ui.NewState(0),
		filterCut: ui.NewState(false),
		scrollSt:  ui.NewScrollState(),
	}
	ids := make([]int, total)
	for i := range ids {
		ids[i] = i
	}
	cardA, cardB, fg := ui.Hex(0x162032), ui.Hex(0x1E293B), ui.Hex(0xE2E8F0)

	tv, err := stage4NewView(backend, rec, func(c *ui.Ctx) {
		s.builds++
		gen := s.orderGen.Get(c)
		cut := s.filterCut.Get(c)

		ui.Col(c).Size(ui.Fill, ui.Fill).Bg(ui.Hex(0x0B1120)).Body(func() {
			ui.Row(c.KeyStr("head")).Size(ui.Fill, ui.Px(48)).Bg(ui.Hex(0x111827)).
				Pad(ui.Edge{Left: 20, Top: 12}).
				Body(func() {
					ui.Text(c, "Stage 4 — Animated Reorder/Filter Task List (200 Spring Rows)", text.Style{Size: 15}).Fg(fg)
				})

			ui.Box(c.KeyStr("listBox")).Size(ui.Fill, ui.Fill).Clip(ui.ClipRect).
				ScrollState(s.scrollSt, ui.ScrollOpts{Axes: ui.ScrollVertical}).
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
						ySpring := ui.Spring(c, id, targetY, ui.SpringSnappy)
						bg := cardA
						if id&1 == 1 {
							bg = cardB
						}
						ui.Row(c.KeyInt(id)).Size(ui.Px(1100), ui.Px(30)).
							Pos(0, 0).TranslateY(ySpring).
							Bg(bg).Radius(6).Border(ui.Border{Width: 1, Color: ui.Hex(0x334155)}).
							Pad(ui.Edge{Left: 12, Top: 6}).Cursor(geom.CursorPointer).OnClick(stage4NoopClick).
							Body(func() {
								ui.Text(c, stage4TaskLabels[id], text.Style{Size: 12}).Fg(fg)
							})
					}
				})
		})
	})
	if err != nil {
		tb.Fatalf("stage4 animList NewTestView(%s): %v", backend, err)
	}
	s.tv = tv
	tv.StepFrame(0)
	if chunks := tv.Harness.Surface.Scene().Slab().LiveChunks(); chunks < 200 {
		tb.Fatalf("animList fairness: expected >=200 live chunks, got %d", chunks)
	}
	return s
}

func (s *stage4AnimListScenario) step(i int) {
	// Exercise structural reorder and filter churn every 16 frames on top of active springs.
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

type stage4DataGridScenario struct {
	tv         *ui.TestView
	rootBuilds int
	scrollSt   *ui.ScrollState
	liveMetric [8]*ui.State[string]
	liveColor  [8]*ui.State[ui.Color]
}

func newStage4DataGridScenario(tb testing.TB, backend string, rec *probe.Recorder) *stage4DataGridScenario {
	tb.Helper()
	s := &stage4DataGridScenario{
		scrollSt: ui.NewScrollState(),
	}
	for i := range s.liveMetric {
		s.liveMetric[i] = ui.NewState("0.42 ms")
		s.liveColor[i] = ui.NewState(ui.Hex(0x162032))
	}
	bgRoot, bgHead, evenBg, oddBg := ui.Hex(0x0B1120), ui.Hex(0x111827), ui.Hex(0x162032), ui.Hex(0x1B263B)
	fg, accent := ui.Hex(0xE2E8F0), ui.Hex(0x38BDF8)
	hoverFn := func(bool) {}

	tv, err := stage4NewView(backend, rec, func(c *ui.Ctx) {
		s.rootBuilds++
		ui.Col(c).Size(ui.Fill, ui.Fill).Bg(bgRoot).
			ScrollState(s.scrollSt, ui.ScrollOpts{Axes: ui.ScrollVertical}).
			Pad(ui.Edge{Left: 20, Right: 20, Top: 12, Bottom: 12}).Gap(4).
			Body(func() {
				// Sticky table header
				ui.Row(c.KeyStr("stickyHeader")).Size(ui.Fill, ui.Px(34)).Bg(bgHead).
					Sticky(ui.StickyTop(0)).Radius(6).
					Border(ui.Border{Width: 1, Color: ui.Hex(0x334155)}).
					Pad(ui.Edge{Left: 12, Right: 12, Top: 8}).Gap(16).
					Body(func() {
						ui.Box(c.KeyStr("h0")).Size(ui.Px(220), ui.Px(18)).Body(func() { ui.Text(c, "SERVICE", text.Style{Size: 12}).Fg(accent) })
						ui.Box(c.KeyStr("h1")).Size(ui.Px(220), ui.Px(18)).Body(func() { ui.Text(c, "LATENCY", text.Style{Size: 12}).Fg(accent) })
						ui.Box(c.KeyStr("h2")).Size(ui.Px(220), ui.Px(18)).Body(func() { ui.Text(c, "STATUS", text.Style{Size: 12}).Fg(accent) })
						ui.Box(c.KeyStr("h3")).Size(ui.Px(220), ui.Px(18)).Body(func() { ui.Text(c, "ACTION", text.Style{Size: 12}).Fg(accent) })
					})

				for r := range 1500 {
					bg := evenBg
					if r&1 == 1 {
						bg = oddBg
					}
					row := ui.Row(c.KeyInt(r)).Size(ui.Fill, ui.Px(28)).Radius(4).
						Pad(ui.Edge{Left: 12, Right: 12, Top: 5}).Gap(16).
						Cursor(geom.CursorPointer).OnHover(hoverFn).OnClick(stage4NoopClick)
					if r < len(s.liveColor) {
						row.RelayoutBoundary().Bg(ui.StateColor(c, s.liveColor[r]))
					} else {
						row.Bg(bg)
					}
					row.Body(func() {
						ui.Box(c.KeyInt(10000+r)).Size(ui.Px(220), ui.Px(18)).
							Body(func() { ui.Text(c, stage4GridCellLabels[r][0], text.Style{Size: 12}).Fg(fg) })
						ui.Box(c.KeyInt(20000+r)).Size(ui.Px(220), ui.Px(18)).
							Body(func() {
								if r < len(s.liveMetric) {
									ui.TextState(c, s.liveMetric[r], text.Style{Size: 12}).Fg(accent)
								} else {
									ui.Text(c, stage4GridCellLabels[r][1], text.Style{Size: 12}).Fg(ui.Hex(0x94A3B8))
								}
							})
						ui.Box(c.KeyInt(30000+r)).Size(ui.Px(220), ui.Px(18)).
							Body(func() { ui.Text(c, stage4GridCellLabels[r][2], text.Style{Size: 12}).Fg(ui.Hex(0x4ADE80)) })
						ui.Box(c.KeyInt(40000+r)).Size(ui.Px(120), ui.Px(18)).
							Body(func() { ui.Text(c, "Inspect", text.Style{Size: 12}).Fg(accent) })
					})
				}
			})
	})
	if err != nil {
		tb.Fatalf("stage4 datagrid NewTestView(%s): %v", backend, err)
	}
	s.tv = tv
	tv.StepFrame(0)
	if s.rootBuilds != 1 {
		tb.Fatalf("datagrid initial rootBuilds=%d, want 1", s.rootBuilds)
	}
	if chunks := tv.Harness.Surface.Scene().Slab().LiveChunks(); chunks < 1500 {
		tb.Fatalf("datagrid fairness: expected >=1500 chunks, got %d", chunks)
	}
	return s
}

func (s *stage4DataGridScenario) step(i int) {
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
	s.tv.SendEvent(geom.SurfaceEvent{
		Kind: geom.PointerScroll, X: 480, Y: 360, DY: dy,
		Precise: true, ScrollPhase: geom.ScrollPhaseChanged, Timestamp: ts,
	})
	s.tv.SendEvent(geom.SurfaceEvent{Kind: geom.PointerMove, X: 480, Y: float64(80 + (i%16)*28), Timestamp: ts})
	s.tv.StepFrame(8 * time.Millisecond)
}

// ---------------------------------------------------------------------------
// 5. INCIPIT CANVAS (Chrome + 64-unit Anchor Canvas + DrawOver + Frosted Command Palette)
// ---------------------------------------------------------------------------

const stage4IncipitUnits = 64

type stage4IncipitScenario struct {
	tv            *ui.TestView
	builds        int
	subChunkSyncs int
	unmounts      int
	anchorLayer   scene.LayerID
	themeParams   [stage4IncipitUnits]scene.ParamID
	paletteOpen   *ui.State[bool]
	paletteQuery  *ui.State[string]
}

func newStage4IncipitScenario(tb testing.TB, backend string, rec *probe.Recorder) *stage4IncipitScenario {
	tb.Helper()
	s := &stage4IncipitScenario{
		paletteOpen:  ui.NewState(false),
		paletteQuery: ui.NewState("jump to section"),
	}
	var canvas *engine.Canvas
	palSpec := motion.TransitionSpec{Duration: 180 * time.Millisecond, Bezier: motion.EaseStandard}
	fg := ui.Hex(0xF8FAFC)

	tv, err := stage4NewView(backend, rec, func(c *ui.Ctx) {
		s.builds++
		open := s.paletteOpen.Get(c)
		ui.ZStack(c).Size(ui.Fill, ui.Fill).Bg(ui.Hex(0x0B1220)).Body(func() {
			ui.Col(c.KeyStr("chrome")).Size(ui.Fill, ui.Fill).Body(func() {
				ui.Row(c.KeyStr("tb")).Size(ui.Fill, ui.Px(48)).Bg(ui.Hex(0x111827)).
					Pad(ui.Edge{Left: 16, Right: 16, Top: 9, Bottom: 9}).Gap(8).
					Body(func() {
						ui.Text(c, "Incipit Studio — 64-Block Anchor + Frosted Command Palette", text.Style{Size: 15}).Fg(fg)
						ui.Spacer(c)
						for b := range 8 {
							ui.Box(c.KeyInt(b)).Size(ui.Px(68), ui.Px(28)).Bg(ui.Hex(0x1E293B)).Radius(6).
								Pad(ui.Edge{Left: 10, Top: 6}).Cursor(geom.CursorPointer).OnClick(stage4NoopClick).
								Body(func() { ui.Text(c, fmt.Sprintf("Tool %d", b+1), text.Style{Size: 12}).Fg(fg) })
						}
					})
				ui.Row(c.KeyStr("ws")).Size(ui.Fill, ui.Fill).Body(func() {
					ui.Col(c.KeyStr("outline")).Size(ui.Px(220), ui.Fill).Bg(ui.Hex(0x162032)).
						Pad(ui.Edge{Left: 12, Top: 14, Right: 12, Bottom: 14}).Gap(6).
						Body(func() {
							for i := range 16 {
								ui.Box(c.KeyInt(100+i)).Size(ui.Fill, ui.Px(26)).Bg(ui.Hex(0x1E293B)).Radius(5).
									Pad(ui.Edge{Left: 8, Top: 5}).Cursor(geom.CursorPointer).OnClick(stage4NoopClick).
									Body(func() { ui.Text(c, stage3OutlineLabels[i], text.Style{Size: 11}).Fg(ui.Hex(0xCBD5E1)) })
							}
						})
					ui.Box(c.KeyStr("docViewport")).Size(ui.Fill, ui.Fill).
						Anchor(func(a *ui.NodeAnchor) {
							s.anchorLayer = a.Layer
							if canvas == nil && a.Visible {
								canvas = engine.NewCanvas(a.Surface, a.Layer, 0)
								sc := a.Surface.Scene()
								for u := range stage4IncipitUnits {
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
									for u := range stage4IncipitUnits {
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

			ui.Presence(c, "cmdPalette", open, palSpec, func(c *ui.Ctx, st ui.PresenceState) {
				ui.Portal(c, ui.PortalOpts{ZOrder: 100}).Size(ui.Px(520), ui.Px(260)).
					Pos(380, 110).TranslateY(ui.Lerp(c, -16, 0, st.Progress)).Opacity(st.Progress).
					Bg(ui.RGBA(0.1, 0.14, 0.24, 0.65)).Radius(14).
					Blur(ui.Blur{Radius: 16, Backdrop: true}).
					Shadow(ui.Shadow{Color: ui.RGBA(0, 0, 0, 0.45), Blur: 24, OffsetY: 10}).
					Border(ui.Border{Width: 1, Color: ui.RGBA(1, 1, 1, 0.22)}).
					Pad(ui.Edge{Left: 18, Top: 16, Right: 18, Bottom: 16}).Gap(10).
					Body(func() {
						ui.TextState(c, s.paletteQuery, text.Style{Size: 15}).Fg(fg)
						for r := range 4 {
							ui.Row(c.KeyInt(900+r)).Size(ui.Fill, ui.Px(34)).Bg(ui.RGBA(1, 1, 1, 0.08)).Radius(6).
								Pad(ui.Edge{Left: 10, Top: 8}).
								Body(func() { ui.Text(c, fmt.Sprintf("Command Result %d", r+1), text.Style{Size: 12}).Fg(fg) })
						}
					})
			})
		})
	})
	if err != nil {
		tb.Fatalf("stage4 incipit NewTestView(%s): %v", backend, err)
	}
	s.tv = tv
	tv.StepFrame(0)
	if s.subChunkSyncs != stage4IncipitUnits || s.anchorLayer == 0 {
		tb.Fatalf("incipit initial setup failed: syncs=%d layer=%d", s.subChunkSyncs, s.anchorLayer)
	}
	return s
}

func (s *stage4IncipitScenario) step(i int) {
	sc := s.tv.Harness.Surface.Scene()
	t := float32(i&63) / 63.0
	sc.Layers().SetTransform(s.anchorLayer, scene.TranslateTransform(0, -float32(i%480)*1.5))
	col := [4]float32{0.92 - 0.80*t, 0.94 - 0.78*t, 0.98 - 0.74*t, 1}
	params := sc.Params()
	for u := range stage4IncipitUnits {
		params.Set(s.themeParams[u], scene.ParamEntry{Color: col})
	}
	s.tv.Harness.Surface.MarkDirty(geom.DirtyParam)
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

func TestStage4ScenariosFairnessAndParity(t *testing.T) {
	backends := engine.AvailableBackends()
	if len(backends) == 0 {
		t.Fatal("expected at least software backend")
	}
	for _, bk := range backends {
		t.Run(bk, func(t *testing.T) {
			t.Run("studio-workspace", func(t *testing.T) {
				s := newStage4StudioScenario(t, bk, probe.NewRecorder(true))
				defer s.tv.Close()
				w, h, before := s.tv.Readback()
				stage3AssertNonBlank(t, "studio-before", w, h, before)
				for i := range 8 {
					s.step(i)
				}
				if s.rootBuilds != 1 {
					t.Fatalf("studio caused unexpected root rebuilds: %d", s.rootBuilds)
				}
				_, _, after := s.tv.Readback()
				stage3AssertPixelsDiffer(t, "studio-delta", before, after, w, h)
			})

			t.Run("morph-gallery", func(t *testing.T) {
				s := newStage4MorphScenario(t, bk, probe.NewRecorder(true))
				defer s.tv.Close()
				w, h, f0 := s.tv.Readback()
				stage3AssertNonBlank(t, "morph-f0", w, h, f0)
				for i := range 16 {
					s.step(i)
				}
				_, _, f1 := s.tv.Readback()
				stage3AssertPixelsDiffer(t, "morph-delta", f0, f1, w, h)
				s.selected.Set(-1)
				s.tv.Settle(90)
				if got := s.tv.Harness.Surface.Hit().Len(); got != 48 {
					t.Fatalf("morph expected 48 hit regions after dismiss settle, got %d", got)
				}
			})

			t.Run("animated-list", func(t *testing.T) {
				s := newStage4AnimListScenario(t, bk, probe.NewRecorder(true))
				defer s.tv.Close()
				w, h, f0 := s.tv.Readback()
				stage3AssertNonBlank(t, "animList-f0", w, h, f0)
				for i := range 36 {
					s.step(i)
				}
				_, _, f1 := s.tv.Readback()
				stage3AssertPixelsDiffer(t, "animList-delta", f0, f1, w, h)
			})

			t.Run("live-data-grid", func(t *testing.T) {
				s := newStage4DataGridScenario(t, bk, probe.NewRecorder(true))
				defer s.tv.Close()
				w, h, f0 := s.tv.Readback()
				stage3AssertNonBlank(t, "datagrid-f0", w, h, f0)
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
				stage3AssertPixelsDiffer(t, "datagrid-delta", f0, f1, w, h)
			})

			t.Run("incipit-canvas", func(t *testing.T) {
				s := newStage4IncipitScenario(t, bk, probe.NewRecorder(true))
				w, h, f0 := s.tv.Readback()
				stage3AssertNonBlank(t, "incipit-f0", w, h, f0)
				for i := range 10 {
					s.step(i)
				}
				if s.subChunkSyncs != stage4IncipitUnits {
					t.Fatalf("incipit canvas repainted subchunks unexpectedly: %d", s.subChunkSyncs)
				}
				_, _, f1 := s.tv.Readback()
				stage3AssertPixelsDiffer(t, "incipit-delta", f0, f1, w, h)
				s.tv.Close()
				if s.unmounts != 1 {
					t.Fatalf("incipit expected Anchor OnUnmount=1, got %d", s.unmounts)
				}
			})
		})
	}
}

// ---------------------------------------------------------------------------
// Stage 4 Realistic App Benchmarks
// ---------------------------------------------------------------------------

func BenchmarkStage4StudioWorkspace(b *testing.B) {
	for _, bk := range engine.AvailableBackends() {
		b.Run(bk, func(b *testing.B) {
			s := newStage4StudioScenario(b, bk, probe.NewRecorder(true))
			defer s.tv.Close()
			b.ReportAllocs()
			b.ResetTimer()
			for i := 0; i < b.N; i++ {
				s.step(i)
			}
			b.StopTimer()
			if s.rootBuilds != 1 {
				b.Fatalf("unexpected rootBuilds=%d", s.rootBuilds)
			}
		})
	}
}

func BenchmarkStage4MorphGallery(b *testing.B) {
	for _, bk := range engine.AvailableBackends() {
		b.Run(bk, func(b *testing.B) {
			s := newStage4MorphScenario(b, bk, probe.NewRecorder(true))
			defer s.tv.Close()
			b.ReportAllocs()
			b.ResetTimer()
			for i := 0; i < b.N; i++ {
				s.step(i)
			}
		})
	}
}

func BenchmarkStage4AnimatedList(b *testing.B) {
	for _, bk := range engine.AvailableBackends() {
		b.Run(bk, func(b *testing.B) {
			s := newStage4AnimListScenario(b, bk, probe.NewRecorder(true))
			defer s.tv.Close()
			b.ReportAllocs()
			b.ResetTimer()
			for i := 0; i < b.N; i++ {
				s.step(i)
			}
		})
	}
}

func BenchmarkStage4LiveDataGrid(b *testing.B) {
	for _, bk := range engine.AvailableBackends() {
		b.Run(bk, func(b *testing.B) {
			s := newStage4DataGridScenario(b, bk, probe.NewRecorder(true))
			defer s.tv.Close()
			b.ReportAllocs()
			b.ResetTimer()
			for i := 0; i < b.N; i++ {
				s.step(i)
			}
			b.StopTimer()
			if s.rootBuilds != 1 {
				b.Fatalf("unexpected rootBuilds=%d", s.rootBuilds)
			}
		})
	}
}

func BenchmarkStage4IncipitCanvas(b *testing.B) {
	for _, bk := range engine.AvailableBackends() {
		b.Run(bk, func(b *testing.B) {
			s := newStage4IncipitScenario(b, bk, probe.NewRecorder(true))
			defer s.tv.Close()
			b.ReportAllocs()
			b.ResetTimer()
			for i := 0; i < b.N; i++ {
				s.step(i)
			}
			b.StopTimer()
			if s.subChunkSyncs != stage4IncipitUnits {
				b.Fatalf("unexpected subChunkSyncs=%d", s.subChunkSyncs)
			}
		})
	}
}
