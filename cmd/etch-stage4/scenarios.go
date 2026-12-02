package main

import (
	"fmt"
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

var (
	noopClick = func(*ui.InputEvent) {}

	sidebarLabels = func() []string {
		out := make([]string, 2000)
		for i := range out {
			out[i] = fmt.Sprintf("src/pkg_%02d/mod_%04d.go", i/100, i)
		}
		return out
	}()

	gridCellLabels = func() [1500][3]string {
		var out [1500][3]string
		for i := range out {
			out[i][0] = fmt.Sprintf("svc-%04d", i)
			out[i][1] = fmt.Sprintf("%.2f ms", 0.35+float64(i%40)*0.04)
			out[i][2] = "healthy"
		}
		return out
	}()

	taskLabels = func() []string {
		out := make([]string, 240)
		for i := range out {
			out[i] = fmt.Sprintf("Task #%03d — Render & Layout Pipeline", i)
		}
		return out
	}()

	morphTitles = func() []string {
		out := make([]string, 48)
		for i := range out {
			out[i] = fmt.Sprintf("Workspace %02d", i+1)
		}
		return out
	}()

	outlineLabels = func() []string {
		out := make([]string, 16)
		for i := range out {
			out[i] = fmt.Sprintf("§ %d. Section Heading", i+1)
		}
		return out
	}()
)

type stage4IMEClient struct {
	units    []uint16
	selStart int
	selEnd   int
	marked   geom.TextRange
	hasMark  bool
}

func newStage4IMEClient(initial string) *stage4IMEClient {
	c := &stage4IMEClient{}
	c.reset(initial)
	return c
}

func (c *stage4IMEClient) reset(s string) {
	c.units = append([]uint16(nil), utf16.Encode([]rune(s))...)
	c.selStart, c.selEnd = len(c.units), len(c.units)
	c.hasMark = false
	c.marked = geom.TextRange{}
}

func (c *stage4IMEClient) String() string  { return string(utf16.Decode(c.units)) }
func (c *stage4IMEClient) clamp(i int) int { return max(0, min(i, len(c.units))) }
func (c *stage4IMEClient) UnmarkText()     { c.hasMark = false; c.marked = geom.TextRange{} }
func (c *stage4IMEClient) Selection() geom.TextSelection {
	return geom.TextSelection{Range: geom.TextRange{Start: c.selStart, End: c.selEnd}}
}
func (c *stage4IMEClient) MarkedRange() (geom.TextRange, bool) { return c.marked, c.hasMark }
func (c *stage4IMEClient) TextForRange(r geom.TextRange) (string, geom.TextRange) {
	r.Start, r.End = c.clamp(min(r.Start, r.End)), c.clamp(max(r.Start, r.End))
	return string(utf16.Decode(c.units[r.Start:r.End])), r
}
func (c *stage4IMEClient) ReplaceText(r *geom.TextRange, s string) {
	rep := geom.TextRange{Start: c.selStart, End: c.selEnd}
	if r != nil {
		rep = *r
	} else if c.hasMark {
		rep = c.marked
	}
	rep.Start, rep.End = c.clamp(min(rep.Start, rep.End)), c.clamp(max(rep.Start, rep.End))
	ins := utf16.Encode([]rune(s))
	next := make([]uint16, 0, len(c.units)-(rep.End-rep.Start)+len(ins))
	next = append(next, c.units[:rep.Start]...)
	next = append(next, ins...)
	next = append(next, c.units[rep.End:]...)
	c.units = next
	caret := rep.Start + len(ins)
	c.selStart, c.selEnd = caret, caret
	c.hasMark = false
	c.marked = geom.TextRange{}
}
func (c *stage4IMEClient) SetMarkedText(r *geom.TextRange, s string, sel geom.TextRange) {
	rep := geom.TextRange{Start: c.selStart, End: c.selEnd}
	if r != nil {
		rep = *r
	} else if c.hasMark {
		rep = c.marked
	}
	rep.Start, rep.End = c.clamp(min(rep.Start, rep.End)), c.clamp(max(rep.Start, rep.End))
	ins := utf16.Encode([]rune(s))
	next := make([]uint16, 0, len(c.units)-(rep.End-rep.Start)+len(ins))
	next = append(next, c.units[:rep.Start]...)
	next = append(next, ins...)
	next = append(next, c.units[rep.End:]...)
	c.units = next
	if len(ins) > 0 {
		c.hasMark = true
		c.marked = geom.TextRange{Start: rep.Start, End: rep.Start + len(ins)}
	} else {
		c.hasMark = false
		c.marked = geom.TextRange{}
	}
	c.selStart = c.clamp(rep.Start + sel.Start)
	c.selEnd = c.clamp(rep.Start + sel.End)
}
func (c *stage4IMEClient) BoundsForRange(r geom.TextRange) (geom.RectF, geom.TextRange, bool) {
	idx := c.clamp(r.Start)
	return geom.RectF{X: float64(idx%80) * 8, Y: 12, W: 2, H: 18}, geom.TextRange{Start: idx, End: idx}, true
}
func (c *stage4IMEClient) IndexForPoint(x, _ float64) (int, bool) { return c.clamp(int(x / 8)), true }

type headlessRunner struct {
	name     string
	chunks   int
	hits     int
	rebuilds *int
	step     func(i int)
	close    func()
	rec      *probe.Recorder
}

func buildHeadlessStage4(name, backend string, w, h int, scale float64, ov probe.OverlayMode) (*headlessRunner, error) {
	rec := probe.NewRecorder(true)
	rec.SetOverlay(ov)

	switch name {
	case "studio-workspace":
		initial := "package main\n// Stage 4 Realistic IDE Workspace"
		docText := ui.NewState(initial)
		ime := newStage4IMEClient(initial)
		sidebarSc := ui.NewScrollState()
		var editorKey ui.NodeKey
		var badges [12]*ui.State[ui.Color]
		idleBadge, hotBadge := ui.Hex(0x1E293B), ui.Hex(0x2563EB)
		for i := range badges {
			badges[i] = ui.NewState(idleBadge)
		}
		pulseSpec := motion.TweenSpec{Duration: 800 * time.Millisecond, Repeat: -1, Reverse: true, Bezier: motion.EaseInOut}
		bgRoot, bgPanel, bgEven, bgOdd := ui.Hex(0x0B1120), ui.Hex(0x111827), ui.Hex(0x162032), ui.Hex(0x1B263B)
		fg, muted := ui.Hex(0xF8FAFC), ui.Hex(0x94A3B8)
		hoverFn := func(bool) {}
		rebuilds := 0

		tv, err := ui.NewTestView(func(c *ui.Ctx) {
			rebuilds++
			ui.Col(c).Size(ui.Fill, ui.Fill).Bg(bgRoot).Body(func() {
				ui.Row(c.KeyStr("toolbar")).Size(ui.Fill, ui.Px(48)).Bg(bgPanel).
					Pad(ui.Edge{Left: 16, Right: 16, Top: 9, Bottom: 9}).Gap(8).
					Body(func() {
						pulse := ui.Tween(c, "syncDot", 0.35, 1.0, pulseSpec)
						ui.Box(c.KeyStr("dot")).Size(ui.Px(10), ui.Px(10)).Radius(5).Opacity(pulse).Bg(ui.Hex(0x22C55E))
						ui.Text(c, "Etch Studio — Complex Workspace", text.Style{Size: 15}).Fg(fg)
						ui.Spacer(c)
						for b := range 6 {
							ui.Box(c.KeyInt(9000+b)).Size(ui.Px(74), ui.Px(28)).Bg(bgEven).Radius(6).
								Pad(ui.Edge{Left: 10, Top: 5}).Cursor(geom.CursorPointer).OnClick(noopClick).
								Body(func() { ui.Text(c, fmt.Sprintf("Action %d", b+1), text.Style{Size: 12}).Fg(fg) })
						}
					})
				ui.Row(c.KeyStr("panes")).Size(ui.Fill, ui.Fill).Body(func() {
					ui.Col(c.KeyStr("sidebar")).Size(ui.Px(260), ui.Fill).Bg(bgPanel).Clip(ui.ClipRect).
						ScrollState(sidebarSc, ui.ScrollOpts{Axes: ui.ScrollVertical}).
						Pad(ui.Edge{Left: 8, Right: 8, Top: 8, Bottom: 8}).Gap(2).
						Body(func() {
							for sec := range 20 {
								ui.Col(c.KeyInt(5000 + sec)).Size(ui.Fill, ui.Hug).Gap(2).Body(func() {
									ui.Box(c.KeyInt(6000+sec)).Size(ui.Fill, ui.Px(24)).Bg(ui.Hex(0x0F172A)).Radius(4).
										Sticky(ui.StickyTop(0)).Pad(ui.Edge{Left: 8, Top: 4}).
										Body(func() { ui.Text(c, fmt.Sprintf("PACKAGE %02d", sec), text.Style{Size: 11}).Fg(ui.Hex(0x38BDF8)) })
									for r := range 100 {
										idx := sec*100 + r
										bg := bgEven
										if idx&1 == 1 {
											bg = bgOdd
										}
										ui.Box(c.KeyInt(idx)).Size(ui.Fill, ui.Px(24)).Bg(bg).Radius(4).
											Pad(ui.Edge{Left: 10, Top: 4}).Cursor(geom.CursorPointer).
											OnHover(hoverFn).OnClick(noopClick).
											Body(func() { ui.Text(c, sidebarLabels[idx], text.Style{Size: 11}).Fg(ui.Hex(0xCBD5E1)) })
									}
								})
							}
						})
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
								editorKey = c.KeyStrID("editorInput")
								ui.Box(c.KeyStr("editorInput")).Size(ui.Fill, ui.Fill).RelayoutBoundary().
									Bg(ui.Hex(0x131C2E)).Radius(8).Border(ui.Border{Width: 1, Color: ui.Hex(0x3B82F6)}).
									Pad(ui.Edge{Left: 16, Top: 14, Right: 16, Bottom: 14}).
									Focusable().TextInput(ime, geom.TextPurposeNormal).
									Body(func() { ui.TextState(c, docText, text.Style{Size: 15}).Fg(fg) })
							})
						})
					ui.Col(c.KeyStr("inspector")).Size(ui.Px(240), ui.Fill).Bg(bgPanel).
						Pad(ui.Edge{Left: 12, Top: 14, Right: 12, Bottom: 14}).Gap(8).
						Body(func() {
							ui.Text(c, "Inspector Diagnostics", text.Style{Size: 13}).Fg(fg)
							for i := range badges {
								st := badges[i]
								ui.Box(c.KeyInt(7000+i)).Size(ui.Fill, ui.Px(46)).Bg(ui.StateColor(c, st)).
									Radius(6).Border(ui.Border{Width: 1, Color: ui.Hex(0x334155)}).
									Pad(ui.Edge{Left: 10, Top: 8}).Cursor(geom.CursorPointer).
									OnHover(func(entered bool) {
										if entered {
											st.Set(hotBadge)
										} else {
											st.Set(idleBadge)
										}
									}).
									OnClick(noopClick).
									Body(func() { ui.Text(c, fmt.Sprintf("Metric Probe #%02d", i+1), text.Style{Size: 12}).Fg(fg) })
							}
						})
				})
			})
		}, ui.TestViewOptions{Width: w, Height: h, Scale: scale, Backend: backend, Probe: rec})
		if err != nil {
			return nil, err
		}
		tv.StepFrame(0)
		tv.View.Focus(editorKey)
		tv.StepFrame(4 * time.Millisecond)
		chunks := tv.Harness.Surface.Scene().Slab().LiveChunks()
		hits := tv.Harness.Surface.Hit().Len()
		return &headlessRunner{
			name: name, chunks: chunks, hits: hits, rebuilds: &rebuilds, rec: rec,
			step: func(i int) {
				ts := time.Duration(i+2) * 8 * time.Millisecond
				switch i % 4 {
				case 0:
					ime.SetMarkedText(nil, "ni", geom.TextRange{Start: 2, End: 2})
				case 1:
					ime.ReplaceText(nil, "日本語 ")
				case 2:
					ime.SetMarkedText(nil, "zh", geom.TextRange{Start: 2, End: 2})
				default:
					ime.ReplaceText(nil, "func ")
				}
				if len(ime.units) > 200 {
					ime.reset("package main\n// ")
				}
				docText.Set(ime.String())
				if i&1 == 0 {
					tv.SendEvent(geom.SurfaceEvent{Kind: geom.PointerMove, X: 1160, Y: float64(100 + (i%12)*54), Timestamp: ts})
				} else {
					tv.SendEvent(geom.SurfaceEvent{Kind: geom.PointerMove, X: 120, Y: float64(90 + (i%16)*26), Timestamp: ts})
				}
				tv.StepFrame(8 * time.Millisecond)
			},
			close: tv.Close,
		}, nil

	case "morph-gallery":
		const cols, rows = 8, 6
		selected := ui.NewState(-1)
		rebuilds := 0
		heroSpec := motion.TransitionSpec{Duration: 260 * time.Millisecond, Bezier: motion.EaseInOut}
		presSpec := motion.TransitionSpec{Duration: 240 * time.Millisecond, Bezier: motion.EaseOutCubic}
		cardBg, borderCol, fg := ui.Hex(0x1E293B), ui.Hex(0x334155), ui.Hex(0xF8FAFC)

		tv, err := ui.NewTestView(func(c *ui.Ctx) {
			rebuilds++
			sel := selected.Get(c)
			heroT := float32(0)
			if sel >= 0 {
				heroT = 1
			}
			master := ui.Transition(c, "heroMaster", heroT, heroSpec)
			ui.ZStack(c).Size(ui.Fill, ui.Fill).Bg(ui.Hex(0x0B1120)).Body(func() {
				ui.Col(c.KeyStr("gallery")).Size(ui.Fill, ui.Fill).
					Scale(ui.Lerp(c, 1.0, 0.94, master)).Opacity(ui.Lerp(c, 1.0, 0.55, master)).
					Pad(ui.Edge{Left: 24, Top: 24, Right: 24, Bottom: 24}).Gap(12).
					Body(func() {
						ui.Text(c, "Stage 4 — Hero Morph Gallery", text.Style{Size: 16}).Fg(fg)
						for r := range rows {
							ui.Row(c.KeyInt(100+r)).Size(ui.Fill, ui.Px(108)).Gap(12).Body(func() {
								for col := range cols {
									idx := r*cols + col
									ui.Box(c.KeyInt(idx)).Size(ui.Px(142), ui.Px(108)).
										Bg(cardBg).Radius(12).Border(ui.Border{Width: 1, Color: borderCol}).
										Pad(ui.Edge{Left: 12, Top: 12}).Cursor(geom.CursorPointer).OnClick(noopClick).
										Body(func() { ui.Text(c, morphTitles[idx], text.Style{Size: 13}).Fg(fg) })
								}
							})
						}
					})
				ui.Presence(c, "heroPortal", sel >= 0, presSpec, func(c *ui.Ctx, st ui.PresenceState) {
					idx := max(sel, 0)
					srcX := float32((idx%cols)*154 + 24)
					srcY := float32((idx/cols)*120 + 60)
					ui.Portal(c, ui.PortalOpts{ZOrder: 120, Modal: true}).Size(ui.Fill, ui.Fill).Body(func() {
						ui.Box(c.KeyStr("scrim")).Size(ui.Fill, ui.Fill).Opacity(st.Progress).
							Bg(ui.RGBA(0.03, 0.05, 0.1, 0.55)).Blur(ui.Blur{Radius: 14, Backdrop: true})
						ui.Col(c.KeyStr("detailSheet")).Size(ui.Px(640), ui.Px(500)).Pos(320, 140).
							Translate(ui.Lerp(c, srcX-320, 0, st.Progress), ui.Lerp(c, srcY-140, 0, st.Progress)).
							Scale(ui.Lerp(c, 0.32, 1.0, st.Progress)).Opacity(st.Progress).
							Bg(ui.Hex(0x162032)).Radius(18).
							Shadow(ui.Shadow{Color: ui.RGBA(0, 0, 0, 0.45), Blur: 28, OffsetY: 14}).
							Border(ui.Border{Width: 1, Color: ui.Hex(0x38BDF8)}).
							Pad(ui.Edge{Left: 28, Top: 28, Right: 28, Bottom: 28}).Gap(14).
							Cursor(geom.CursorPointer).OnClick(noopClick).
							Body(func() {
								ui.Text(c, morphTitles[idx], text.Style{Size: 22}).Fg(fg)
								ui.Text(c, "Hero morph detail: Portal + BackdropBlur + Shadow + Master Transition", text.Style{Size: 13}).Fg(ui.Hex(0x94A3B8))
							})
					})
				})
			})
		}, ui.TestViewOptions{Width: w, Height: h, Scale: scale, Backend: backend, Probe: rec})
		if err != nil {
			return nil, err
		}
		tv.StepFrame(0)
		return &headlessRunner{
			name: name, chunks: tv.Harness.Surface.Scene().Slab().LiveChunks(),
			hits: tv.Harness.Surface.Hit().Len(), rebuilds: &rebuilds, rec: rec,
			step: func(i int) {
				if i%24 == 0 {
					selected.Set((i / 24) % 48)
				} else if i%24 == 12 {
					selected.Set(-1)
				}
				tv.StepFrame(8 * time.Millisecond)
			},
			close: tv.Close,
		}, nil

	case "animated-list":
		const total = 200
		orderGen := ui.NewState(0)
		filterCut := ui.NewState(false)
		scrollSt := ui.NewScrollState()
		rebuilds := 0
		cardA, cardB, fg := ui.Hex(0x162032), ui.Hex(0x1E293B), ui.Hex(0xE2E8F0)

		tv, err := ui.NewTestView(func(c *ui.Ctx) {
			rebuilds++
			gen := orderGen.Get(c)
			cut := filterCut.Get(c)
			ui.Col(c).Size(ui.Fill, ui.Fill).Bg(ui.Hex(0x0B1120)).Body(func() {
				ui.Row(c.KeyStr("head")).Size(ui.Fill, ui.Px(48)).Bg(ui.Hex(0x111827)).
					Pad(ui.Edge{Left: 20, Top: 12}).
					Body(func() { ui.Text(c, "Stage 4 — Animated Reorder/Filter Task List (200 Spring Rows)", text.Style{Size: 15}).Fg(fg) })
				ui.Box(c.KeyStr("listBox")).Size(ui.Fill, ui.Fill).Clip(ui.ClipRect).
					ScrollState(scrollSt, ui.ScrollOpts{Axes: ui.ScrollVertical}).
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
							ui.Row(c.KeyInt(id)).Size(ui.Px(1100), ui.Px(30)).Pos(0, 0).TranslateY(ySpring).
								Bg(bg).Radius(6).Border(ui.Border{Width: 1, Color: ui.Hex(0x334155)}).
								Pad(ui.Edge{Left: 12, Top: 6}).Cursor(geom.CursorPointer).OnClick(noopClick).
								Body(func() { ui.Text(c, taskLabels[id], text.Style{Size: 12}).Fg(fg) })
						}
					})
			})
		}, ui.TestViewOptions{Width: w, Height: h, Scale: scale, Backend: backend, Probe: rec})
		if err != nil {
			return nil, err
		}
		tv.StepFrame(0)
		return &headlessRunner{
			name: name, chunks: tv.Harness.Surface.Scene().Slab().LiveChunks(),
			hits: tv.Harness.Surface.Hit().Len(), rebuilds: &rebuilds, rec: rec,
			step: func(i int) {
				if i%32 == 0 {
					orderGen.Set(orderGen.Peek() + 1)
				} else if i%32 == 16 {
					filterCut.Set(!filterCut.Peek())
				}
				tv.StepFrame(8 * time.Millisecond)
			},
			close: tv.Close,
		}, nil

	case "live-data-grid":
		scrollSt := ui.NewScrollState()
		var liveMetric [8]*ui.State[string]
		var liveColor [8]*ui.State[ui.Color]
		for i := range liveMetric {
			liveMetric[i] = ui.NewState("0.42 ms")
			liveColor[i] = ui.NewState(ui.Hex(0x162032))
		}
		rebuilds := 0
		bgRoot, bgHead, evenBg, oddBg := ui.Hex(0x0B1120), ui.Hex(0x111827), ui.Hex(0x162032), ui.Hex(0x1B263B)
		fg, accent := ui.Hex(0xE2E8F0), ui.Hex(0x38BDF8)
		hoverFn := func(bool) {}

		tv, err := ui.NewTestView(func(c *ui.Ctx) {
			rebuilds++
			ui.Col(c).Size(ui.Fill, ui.Fill).Bg(bgRoot).
				ScrollState(scrollSt, ui.ScrollOpts{Axes: ui.ScrollVertical}).
				Pad(ui.Edge{Left: 20, Right: 20, Top: 12, Bottom: 12}).Gap(4).
				Body(func() {
					ui.Row(c.KeyStr("stickyHeader")).Size(ui.Fill, ui.Px(34)).Bg(bgHead).
						Sticky(ui.StickyTop(0)).Radius(6).Border(ui.Border{Width: 1, Color: ui.Hex(0x334155)}).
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
							Cursor(geom.CursorPointer).OnHover(hoverFn).OnClick(noopClick)
						if r < len(liveColor) {
							row.RelayoutBoundary().Bg(ui.StateColor(c, liveColor[r]))
						} else {
							row.Bg(bg)
						}
						row.Body(func() {
							ui.Box(c.KeyInt(10000+r)).Size(ui.Px(220), ui.Px(18)).Body(func() { ui.Text(c, gridCellLabels[r][0], text.Style{Size: 12}).Fg(fg) })
							ui.Box(c.KeyInt(20000+r)).Size(ui.Px(220), ui.Px(18)).Body(func() {
								if r < len(liveMetric) {
									ui.TextState(c, liveMetric[r], text.Style{Size: 12}).Fg(accent)
								} else {
									ui.Text(c, gridCellLabels[r][1], text.Style{Size: 12}).Fg(ui.Hex(0x94A3B8))
								}
							})
							ui.Box(c.KeyInt(30000+r)).Size(ui.Px(220), ui.Px(18)).Body(func() { ui.Text(c, gridCellLabels[r][2], text.Style{Size: 12}).Fg(ui.Hex(0x4ADE80)) })
							ui.Box(c.KeyInt(40000+r)).Size(ui.Px(120), ui.Px(18)).Body(func() { ui.Text(c, "Inspect", text.Style{Size: 12}).Fg(accent) })
						})
					}
				})
		}, ui.TestViewOptions{Width: w, Height: h, Scale: scale, Backend: backend, Probe: rec})
		if err != nil {
			return nil, err
		}
		tv.StepFrame(0)
		return &headlessRunner{
			name: name, chunks: tv.Harness.Surface.Scene().Slab().LiveChunks(),
			hits: tv.Harness.Surface.Hit().Len(), rebuilds: &rebuilds, rec: rec,
			step: func(i int) {
				ts := time.Duration(i+2) * 8 * time.Millisecond
				liveMetric[i%8].Set(fmt.Sprintf("%.2f ms", 0.30+float64(i%50)*0.02))
				if i&1 == 0 {
					liveColor[i%8].Set(ui.Hex(0x1E3A5F))
				} else {
					liveColor[i%8].Set(ui.Hex(0x162032))
				}
				dy := 18.0
				if i&64 != 0 {
					dy = -18.0
				}
				tv.SendEvent(geom.SurfaceEvent{
					Kind: geom.PointerScroll, X: 480, Y: 360, DY: dy,
					Precise: true, ScrollPhase: geom.ScrollPhaseChanged, Timestamp: ts,
				})
				tv.SendEvent(geom.SurfaceEvent{Kind: geom.PointerMove, X: 480, Y: float64(80 + (i%16)*28), Timestamp: ts})
				tv.StepFrame(8 * time.Millisecond)
			},
			close: tv.Close,
		}, nil

	case "incipit-canvas":
		const numUnits = 64
		rebuilds := 0
		var anchorLayer scene.LayerID
		var canvas *engine.Canvas
		var themeParams [numUnits]scene.ParamID
		paletteOpen := ui.NewState(false)
		paletteQuery := ui.NewState("jump to section")
		palSpec := motion.TransitionSpec{Duration: 180 * time.Millisecond, Bezier: motion.EaseStandard}
		fg := ui.Hex(0xF8FAFC)

		tv, err := ui.NewTestView(func(c *ui.Ctx) {
			rebuilds++
			open := paletteOpen.Get(c)
			ui.ZStack(c).Size(ui.Fill, ui.Fill).Bg(ui.Hex(0x0B1220)).Body(func() {
				ui.Col(c.KeyStr("chrome")).Size(ui.Fill, ui.Fill).Body(func() {
					ui.Row(c.KeyStr("tb")).Size(ui.Fill, ui.Px(48)).Bg(ui.Hex(0x111827)).
						Pad(ui.Edge{Left: 16, Right: 16, Top: 9, Bottom: 9}).Gap(8).
						Body(func() {
							ui.Text(c, "Incipit Studio — 64-Block Anchor + Command Palette", text.Style{Size: 15}).Fg(fg)
							ui.Spacer(c)
							for b := range 8 {
								ui.Box(c.KeyInt(b)).Size(ui.Px(68), ui.Px(28)).Bg(ui.Hex(0x1E293B)).Radius(6).
									Pad(ui.Edge{Left: 10, Top: 6}).Cursor(geom.CursorPointer).OnClick(noopClick).
									Body(func() { ui.Text(c, fmt.Sprintf("Tool %d", b+1), text.Style{Size: 12}).Fg(fg) })
							}
						})
					ui.Row(c.KeyStr("ws")).Size(ui.Fill, ui.Fill).Body(func() {
						ui.Col(c.KeyStr("outline")).Size(ui.Px(220), ui.Fill).Bg(ui.Hex(0x162032)).
							Pad(ui.Edge{Left: 12, Top: 14, Right: 12, Bottom: 14}).Gap(6).
							Body(func() {
								for i := range 16 {
									ui.Box(c.KeyInt(100+i)).Size(ui.Fill, ui.Px(26)).Bg(ui.Hex(0x1E293B)).Radius(5).
										Pad(ui.Edge{Left: 8, Top: 5}).Cursor(geom.CursorPointer).OnClick(noopClick).
										Body(func() { ui.Text(c, outlineLabels[i], text.Style{Size: 11}).Fg(ui.Hex(0xCBD5E1)) })
								}
							})
						ui.Box(c.KeyStr("docViewport")).Size(ui.Fill, ui.Fill).
							Anchor(func(a *ui.NodeAnchor) {
								anchorLayer = a.Layer
								if canvas == nil && a.Visible {
									canvas = engine.NewCanvas(a.Surface, a.Layer, 0)
									sc := a.Surface.Scene()
									for u := range numUnits {
										pID, _ := sc.Params().Alloc(scene.ParamEntry{Color: [4]float32{0.92, 0.94, 0.98, 1}})
										themeParams[u] = pID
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
									}
									a.OnUnmount = func() {
										sc := a.Surface.Scene()
										for u := range numUnits {
											if themeParams[u] != 0 {
												sc.Params().Free(themeParams[u])
												themeParams[u] = 0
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
							ui.TextState(c, paletteQuery, text.Style{Size: 15}).Fg(fg)
							for r := range 4 {
								ui.Row(c.KeyInt(900+r)).Size(ui.Fill, ui.Px(34)).Bg(ui.RGBA(1, 1, 1, 0.08)).Radius(6).
									Pad(ui.Edge{Left: 10, Top: 8}).
									Body(func() { ui.Text(c, fmt.Sprintf("Command Result %d", r+1), text.Style{Size: 12}).Fg(fg) })
							}
						})
				})
			})
		}, ui.TestViewOptions{Width: w, Height: h, Scale: scale, Backend: backend, Probe: rec})
		if err != nil {
			return nil, err
		}
		tv.StepFrame(0)
		return &headlessRunner{
			name: name, chunks: tv.Harness.Surface.Scene().Slab().LiveChunks(),
			hits: tv.Harness.Surface.Hit().Len(), rebuilds: &rebuilds, rec: rec,
			step: func(i int) {
				sc := tv.Harness.Surface.Scene()
				t := float32(i&63) / 63.0
				sc.Layers().SetTransform(anchorLayer, scene.TranslateTransform(0, -float32(i%480)*1.5))
				col := [4]float32{0.92 - 0.80*t, 0.94 - 0.78*t, 0.98 - 0.74*t, 1}
				params := sc.Params()
				for u := range numUnits {
					params.Set(themeParams[u], scene.ParamEntry{Color: col})
				}
				tv.Harness.Surface.MarkDirty(geom.DirtyParam)
				if i%30 == 0 {
					paletteOpen.Set(!paletteOpen.Peek())
				} else if paletteOpen.Peek() && i%3 == 0 {
					paletteQuery.Set(fmt.Sprintf("search frame %d", i))
				}
				tv.StepFrame(8 * time.Millisecond)
			},
			close: tv.Close,
		}, nil

	default:
		return nil, fmt.Errorf("unknown scenario %q (want all|studio-workspace|morph-gallery|animated-list|live-data-grid|incipit-canvas)", name)
	}
}
