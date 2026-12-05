package ui_test

import (
	"fmt"
	"github.com/ekesti/etch/gfx/geom"
	"github.com/ekesti/etch/gfx/paint"
	"github.com/ekesti/etch/gfx/scene"
	"github.com/ekesti/etch/gfx/text"
	rtcanvas "github.com/ekesti/etch/rt/canvas"
	"github.com/ekesti/etch/rt/engine"
	"github.com/ekesti/etch/rt/enginetest"
	"github.com/ekesti/etch/rt/hit"
	"github.com/ekesti/etch/rt/motion"
	"github.com/ekesti/etch/rt/probe"
	"github.com/ekesti/etch/sys/input"
	"github.com/ekesti/etch/ui"
	"github.com/ekesti/etch/ui/uitest"
	"sync/atomic"
	"testing"
	"time"
	"unicode/utf16"
)

const (
	stage3Width  = 1280
	stage3Height = 800
	stage3Scale  = 2.0
)

var (
	stage3NoopClick = func(*ui.InputEvent) {}

	stage3ListLabels = func() []string {
		out := make([]string, 3000)
		for i := range out {
			out[i] = fmt.Sprintf("Item %04d — Retained Reality Check", i)
		}
		return out
	}()

	stage3CardLabels = func() []string {
		out := make([]string, 120)
		for i := range out {
			out[i] = fmt.Sprintf("Card %03d", i)
		}
		return out
	}()

	stage3OutlineLabels = func() []string {
		out := make([]string, 16)
		for i := range out {
			out[i] = fmt.Sprintf("§ %d. Section Heading", i+1)
		}
		return out
	}()
)

func stage3NewView(backend string, rec *probe.Recorder, root func(*ui.Ctx)) (*uitest.TestView, error) {
	return uitest.NewTestView(root, uitest.TestViewOptions{
		Width:   stage3Width,
		Height:  stage3Height,
		Scale:   stage3Scale,
		Backend: backend,
		Probe:   rec,
	})
}

func stage3AssertNonBlank(t testing.TB, label string, w, h int, rgba []byte) {
	t.Helper()
	if w <= 0 || h <= 0 || len(rgba) < w*h*4 {
		t.Fatalf("%s: invalid readback dimensions %dx%d len=%d", label, w, h, len(rgba))
	}
	nonZero := 0
	for i := 3; i < len(rgba); i += 4 {
		if rgba[i] != 0 {
			nonZero++
			if nonZero >= 64 {
				return
			}
		}
	}
	t.Fatalf("%s: readback frame appears blank (opaque/translucent pixels=%d)", label, nonZero)
}

func stage3AssertPixelsDiffer(t testing.TB, label string, a, b []byte, w, h int) {
	t.Helper()
	if err := engine.ComparePixels(label, a, b, w, h, 2); err == nil {
		t.Fatalf("%s: expected visible pixel difference between frames, but pixels matched", label)
	}
}

// stage3IMEClient implements geom.TextInputClient for ASCII + CJK IME typing scenarios.
type stage3IMEClient struct {
	units    []uint16
	selStart int
	selEnd   int
	marked   input.TextRange
	hasMark  bool
}

func newStage3IMEClient(initial string) *stage3IMEClient {
	u := utf16.Encode([]rune(initial))
	return &stage3IMEClient{
		units:    u,
		selStart: len(u),
		selEnd:   len(u),
	}
}

func (c *stage3IMEClient) String() string { return string(utf16.Decode(c.units)) }

func (c *stage3IMEClient) clamp(i int) int { return max(0, min(i, len(c.units))) }

func (c *stage3IMEClient) TextForRange(r input.TextRange) (string, input.TextRange) {
	r.Start, r.End = c.clamp(min(r.Start, r.End)), c.clamp(max(r.Start, r.End))
	return string(utf16.Decode(c.units[r.Start:r.End])), r
}

func (c *stage3IMEClient) Selection() input.TextSelection {
	return input.TextSelection{Range: input.TextRange{Start: c.selStart, End: c.selEnd}}
}

func (c *stage3IMEClient) MarkedRange() (input.TextRange, bool) { return c.marked, c.hasMark }

func (c *stage3IMEClient) ReplaceText(r *input.TextRange, s string) {
	rep := input.TextRange{Start: c.selStart, End: c.selEnd}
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
	c.marked = input.TextRange{}
}

func (c *stage3IMEClient) SetMarkedText(r *input.TextRange, s string, sel input.TextRange) {
	rep := input.TextRange{Start: c.selStart, End: c.selEnd}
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
		c.marked = input.TextRange{Start: rep.Start, End: rep.Start + len(ins)}
	} else {
		c.hasMark = false
		c.marked = input.TextRange{}
	}
	c.selStart = c.clamp(rep.Start + sel.Start)
	c.selEnd = c.clamp(rep.Start + sel.End)
}

func (c *stage3IMEClient) UnmarkText() {
	c.hasMark = false
	c.marked = input.TextRange{}
}

func (c *stage3IMEClient) BoundsForRange(r input.TextRange) (geom.RectF, input.TextRange, bool) {
	idx := c.clamp(r.Start)
	return geom.RectF{X: float64(idx%80) * 8, Y: 12, W: 2, H: 18}, input.TextRange{Start: idx, End: idx}, true
}

func (c *stage3IMEClient) IndexForPoint(x, _ float64) (int, bool) {
	return c.clamp(int(x / 8)), true
}

type stage3Virtual10kProvider struct {
	queries atomic.Int64
	actions atomic.Int64
}

func (p *stage3Virtual10kProvider) AccessChildCount() int {
	p.queries.Add(1)
	return 10000
}

func (p *stage3Virtual10kProvider) AccessChild(index int) input.AccessNode {
	p.queries.Add(1)
	return input.AccessNode{
		Role:    input.RoleListItem,
		Label:   fmt.Sprintf("Virtual Row %05d", index),
		Bounds:  geom.RectF{X: 24, Y: float64(index * 28), W: 960, H: 24},
		Actions: input.ActionPress,
	}
}

func (p *stage3Virtual10kProvider) AccessAction(_ int, _ input.AccessActionKind, _ input.SurfaceEvent) bool {
	p.actions.Add(1)
	return true
}

// ---------------------------------------------------------------------------
// 1. HOVER (120 painted + text + interactive cards across desktop window)
// ---------------------------------------------------------------------------

type stage3HoverScenario struct {
	tv        *uitest.TestView
	builds    int
	layouts   int
	hovers    int
	cardState []*ui.State[ui.Color]
}

func newStage3HoverScenario(tb testing.TB, backend string, rec *probe.Recorder) *stage3HoverScenario {
	tb.Helper()
	const (
		cols     = 12
		rows     = 10
		toolbarH = 56
		pad      = 24
		gap      = 12
		cardW    = float32((stage3Width - 2*pad - (cols-1)*gap) / cols)
		cardH    = float32((stage3Height - toolbarH - 2*pad - (rows-1)*gap) / rows)
	)
	baseCol := ui.Hex(0x1E293B)
	hoverCol := ui.Hex(0x2563EB)
	borderCol := ui.Hex(0x334155)
	textCol := ui.Hex(0xE2E8F0)

	s := &stage3HoverScenario{
		cardState: make([]*ui.State[ui.Color], cols*rows),
	}
	for i := range s.cardState {
		s.cardState[i] = ui.NewState(baseCol)
	}

	tv, err := stage3NewView(backend, rec, func(c *ui.Ctx) {
		s.builds++
		ui.Col(c).Size(ui.Fill, ui.Fill).Bg(ui.Hex(0x0F172A)).
			OnLayout(func(_, _ geom.RectF) { s.layouts++ }).
			Body(func() {
				// Chrome top toolbar
				ui.Row(c.KeyStr("toolbar")).Size(ui.Fill, ui.Px(toolbarH)).
					Bg(ui.Hex(0x162032)).
					Pad(ui.Edge{Left: 24, Right: 24, Top: 12, Bottom: 12}).
					Gap(12).
					Body(func() {
						ui.Text(c, "Etch Stage 3 — Dense Card Grid", text.Style{Size: 16}).Fg(ui.Hex(0xF8FAFC))
						ui.Spacer(c)
						for b := range 4 {
							ui.Box(c.KeyInt(1000+b)).Size(ui.Px(88), ui.Px(30)).
								Bg(ui.Hex(0x1E293B)).
								Radius(6).
								Pad(ui.Edge{Left: 10, Top: 6}).
								Cursor(input.CursorPointer).
								OnClick(stage3NoopClick).
								Body(func() {
									ui.Text(c, fmt.Sprintf("Filter %d", b+1), text.Style{Size: 12}).Fg(textCol)
								})
						}
					})

				// 12x10 painted, text-bearing, interactive card grid
				ui.Col(c.KeyStr("grid")).Size(ui.Fill, ui.Fill).
					Pad(ui.Edge{Left: pad, Top: pad, Right: pad, Bottom: pad}).
					Gap(gap).
					Body(func() {
						for r := range rows {
							ui.Row(c.KeyInt(2000+r)).Size(ui.Fill, ui.Px(cardH)).Gap(gap).Body(func() {
								for col := range cols {
									idx := r*cols + col
									st := s.cardState[idx]
									ui.Box(c.KeyInt(idx)).
										Size(ui.Px(cardW), ui.Px(cardH)).
										Bg(ui.StateColor(c, st)).
										Radius(8).
										Border(ui.Border{Width: 1, Color: borderCol}).
										Pad(ui.Edge{Left: 10, Top: 10, Right: 10, Bottom: 10}).
										Cursor(input.CursorPointer).
										OnHover(func(entered bool) {
											s.hovers++
											if entered {
												st.Set(hoverCol)
											} else {
												st.Set(baseCol)
											}
										}).
										OnClick(stage3NoopClick).
										Body(func() {
											ui.Text(c, stage3CardLabels[idx], text.Style{Size: 12}).Fg(textCol)
										})
								}
							})
						}
					})
			})
	})
	if err != nil {
		tb.Fatalf("stage3 hover NewTestView(%s): %v", backend, err)
	}
	s.tv = tv
	tv.StepFrame(0)

	if s.builds != 1 || s.layouts != 1 {
		tb.Fatalf("hover initial builds=%d layouts=%d, want 1,1", s.builds, s.layouts)
	}
	if chunks := tv.Harness.Surface.Scene().Slab().LiveChunks(); chunks < 120 {
		tb.Fatalf("hover fairness: expected >=120 live chunks, got %d", chunks)
	}
	if hits := tv.Harness.Surface.Hit().Len(); hits < 124 {
		tb.Fatalf("hover fairness: expected >=124 hit regions, got %d", hits)
	}
	return s
}

func stage3HoverPoint(cell int) (float64, float64) {
	const (
		cols     = 12
		rows     = 10
		toolbarH = 56
		pad      = 24
		gap      = 12
		cardW    = (stage3Width - 2*pad - (cols-1)*gap) / cols
		cardH    = (stage3Height - toolbarH - 2*pad - (rows-1)*gap) / rows
	)
	cell = cell % (cols * rows)
	r := cell / cols
	c := cell % cols
	return float64(pad + c*(cardW+gap) + cardW/2), float64(toolbarH + pad + r*(cardH+gap) + cardH/2)
}

// ---------------------------------------------------------------------------
// 2. FIELD (80 simultaneously animating painted+text cards + Presence drawer)
// ---------------------------------------------------------------------------

type stage3FieldScenario struct {
	tv         *uitest.TestView
	builds     int
	drawerOpen *ui.State[bool]
}

func newStage3FieldScenario(tb testing.TB, backend string, rec *probe.Recorder) *stage3FieldScenario {
	tb.Helper()
	loopSpec := motion.TweenSpec{
		Duration: 600 * time.Millisecond,
		Repeat:   -1,
		Reverse:  true,
		Bezier:   motion.EaseStandard,
	}
	presSpec := motion.TransitionSpec{
		Duration: 180 * time.Millisecond,
		Bezier:   motion.EaseStandard,
	}
	s := &stage3FieldScenario{
		drawerOpen: ui.NewState(false),
	}
	textCol := ui.Hex(0xF1F5F9)
	cardBg := ui.Hex(0x1E293B)
	cardBorder := ui.Hex(0x38BDF8)

	tv, err := stage3NewView(backend, rec, func(c *ui.Ctx) {
		s.builds++
		open := s.drawerOpen.Get(c)
		ui.ZStack(c).Size(ui.Fill, ui.Fill).Bg(ui.Hex(0x0B1220)).Body(func() {
			ui.Box(c.KeyStr("field")).Size(ui.Fill, ui.Fill).Body(func() {
				for i := range 80 {
					tw := ui.Tween(c.KeyInt(i), 0, 28, loopSpec)
					x := float32((i%10)*120 + 24)
					y := float32((i/10)*92 + 28)
					ui.Box(c.KeyInt(i)).
						Size(ui.Px(96), ui.Px(72)).
						Pos(x, y).
						Translate(tw, ui.Const(0)).
						Bg(cardBg).
						Radius(10).
						Border(ui.Border{Width: 1, Color: cardBorder}).
						Pad(ui.Edge{Left: 8, Top: 8, Right: 8, Bottom: 8}).
						Cursor(input.CursorPointer).
						OnClick(stage3NoopClick).
						Body(func() {
							ui.Text(c, stage3CardLabels[i], text.Style{Size: 12}).Fg(textCol)
						})
				}
			})

			ui.Presence(c, open, presSpec, func(c *ui.Ctx, st ui.PresenceState) {
				ui.Col(c.KeyStr("drawer")).
					Size(ui.Px(320), ui.Fill).
					Pos(float32(stage3Width-320), 0).
					TranslateX(ui.Lerp(c, 320, 0, st.Progress)).
					Opacity(st.Progress).
					Bg(ui.Hex(0x162032)).
					Border(ui.Border{Width: 1, Color: ui.Hex(0x475569)}).
					Pad(ui.Edge{Left: 20, Top: 24, Right: 20, Bottom: 24}).
					Gap(12).
					Body(func() {
						ui.Text(c, "Inspector Drawer", text.Style{Size: 16}).Fg(textCol)
						ui.Text(c, "Presence enter / reverse / unmount", text.Style{Size: 12}).Fg(ui.Hex(0x94A3B8))
					})
			})
		})
	})
	if err != nil {
		tb.Fatalf("stage3 field NewTestView(%s): %v", backend, err)
	}
	s.tv = tv
	tv.StepFrame(0)

	if s.builds != 1 {
		tb.Fatalf("field initial builds=%d, want 1", s.builds)
	}
	if chunks := tv.Harness.Surface.Scene().Slab().LiveChunks(); chunks < 80 {
		tb.Fatalf("field fairness: expected >=80 live chunks, got %d", chunks)
	}
	if active := tv.Harness.Surface.Motion().ActiveCount(); active < 80 {
		tb.Fatalf("field fairness: expected >=80 active tweens, got %d", active)
	}
	return s
}

// ---------------------------------------------------------------------------
// 3. TYPING (Sidebar + RelayoutBoundary TextState + active IME Client)
// ---------------------------------------------------------------------------

type stage3TypingScenario struct {
	tv         *uitest.TestView
	rootBuilds int
	docText    *ui.State[string]
	ime        *stage3IMEClient
	editorKey  ui.NodeKey
}

func newStage3TypingScenario(tb testing.TB, backend string, rec *probe.Recorder) *stage3TypingScenario {
	tb.Helper()
	initial := "Etch Document Editor — Line 1"
	s := &stage3TypingScenario{
		docText: ui.NewState(initial),
		ime:     newStage3IMEClient(initial),
	}
	sidebarBg := ui.Hex(0x111827)
	navBg := ui.Hex(0x1F2937)
	editorBg := ui.Hex(0x0F172A)
	fg := ui.Hex(0xF8FAFC)

	tv, err := stage3NewView(backend, rec, func(c *ui.Ctx) {
		s.rootBuilds++
		ui.Row(c).Size(ui.Fill, ui.Fill).Bg(editorBg).Body(func() {
			// Sidebar with 20 interactive painted+text items
			ui.Col(c.KeyStr("sidebar")).Size(ui.Px(240), ui.Fill).
				Bg(sidebarBg).
				Pad(ui.Edge{Left: 12, Top: 16, Right: 12, Bottom: 16}).
				Gap(6).
				Body(func() {
					ui.Text(c, "Files", text.Style{Size: 14}).Fg(fg)
					for i := range 20 {
						ui.Box(c.KeyInt(i)).Size(ui.Fill, ui.Px(28)).
							Bg(navBg).
							Radius(6).
							Pad(ui.Edge{Left: 10, Top: 6}).
							Cursor(input.CursorPointer).
							OnClick(stage3NoopClick).
							Body(func() {
								ui.Text(c, fmt.Sprintf("chapter_%02d.md", i+1), text.Style{Size: 12}).Fg(ui.Hex(0xCBD5E1))
							})
					}
				})

			// Isolated editor viewport with TextInput + TextState inside RelayoutBoundary
			ui.Col(c.KeyStr("main")).Size(ui.Fill, ui.Fill).Pad(ui.Edge{Left: 32, Top: 28, Right: 32, Bottom: 28}).Gap(16).Body(func() {
				ui.Text(c, "Document Compose (ASCII + CJK IME)", text.Style{Size: 16}).Fg(fg)
				s.editorKey = c.KeyStrID("editorInput")
				ui.Box(c.KeyStr("editorInput")).
					Size(ui.Fill, ui.Px(240)).
					RelayoutBoundary().
					Bg(ui.Hex(0x1E293B)).
					Radius(8).
					Border(ui.Border{Width: 1, Color: ui.Hex(0x3B82F6)}).
					Pad(ui.Edge{Left: 16, Top: 16, Right: 16, Bottom: 16}).
					Focusable().
					TextInput(s.ime, input.TextPurposeNormal).
					Body(func() {
						ui.TextState(c, s.docText, text.Style{Size: 16}).Fg(fg)
					})
			})
		})
	})
	if err != nil {
		tb.Fatalf("stage3 typing NewTestView(%s): %v", backend, err)
	}
	s.tv = tv
	tv.StepFrame(0)
	tv.View.Focus(s.editorKey)
	tv.StepFrame(4 * time.Millisecond)

	if s.rootBuilds != 1 {
		tb.Fatalf("typing initial rootBuilds=%d, want 1", s.rootBuilds)
	}
	if !tv.Harness.TextInputState().Active {
		tb.Fatal("typing fairness: expected active IME TextInputState after Focus")
	}
	if chunks := tv.Harness.Surface.Scene().Slab().LiveChunks(); chunks < 22 {
		tb.Fatalf("typing fairness: expected >=22 live chunks, got %d", chunks)
	}
	return s
}

func (s *stage3TypingScenario) applyStep(i int) {
	switch i % 4 {
	case 0:
		s.ime.SetMarkedText(nil, "ni", input.TextRange{Start: 2, End: 2})
	case 1:
		s.ime.ReplaceText(nil, "日本語 ")
	case 2:
		s.ime.SetMarkedText(nil, "zh", input.TextRange{Start: 2, End: 2})
	default:
		s.ime.ReplaceText(nil, "abc ")
	}
	if len(s.ime.units) > 220 {
		s.ime.units = append([]uint16(nil), utf16.Encode([]rune("Etch Document Editor — "))...)
		s.ime.selStart = len(s.ime.units)
		s.ime.selEnd = len(s.ime.units)
		s.ime.hasMark = false
	}
	s.docText.Set(s.ime.String())
}

// ---------------------------------------------------------------------------
// 4. LIST-3000 (3,000 painted, text-bearing, interactive rows + virtual AT + modal)
// ---------------------------------------------------------------------------

type stage3List3000Scenario struct {
	tv         *uitest.TestView
	rootBuilds int
	row0Text   *ui.State[string]
	showModal  *ui.State[bool]
	scrollSt   *ui.ScrollState
	virtualAX  *stage3Virtual10kProvider
	hovers     int
}

func newStage3List3000Scenario(tb testing.TB, backend string, rec *probe.Recorder) *stage3List3000Scenario {
	tb.Helper()
	s := &stage3List3000Scenario{
		row0Text:  ui.NewState("Live Row 0000 — tick 0"),
		showModal: ui.NewState(false),
		scrollSt:  ui.NewScrollState(),
		virtualAX: &stage3Virtual10kProvider{},
	}
	evenBg := ui.Hex(0x162032)
	oddBg := ui.Hex(0x1E293B)
	fg := ui.Hex(0xE2E8F0)
	hoverFn := func(bool) { s.hovers++ }

	tv, err := stage3NewView(backend, rec, func(c *ui.Ctx) {
		s.rootBuilds++
		ui.ZStack(c).Size(ui.Fill, ui.Fill).Bg(ui.Hex(0x0F172A)).Body(func() {
			ui.Col(c).Size(ui.Fill, ui.Fill).Body(func() {
				ui.Row(c.KeyStr("header")).Size(ui.Fill, ui.Px(48)).
					Bg(ui.Hex(0x111827)).
					Pad(ui.Edge{Left: 24, Top: 12}).
					Body(func() {
						ui.Text(c, "Stage 3 — 3,000 Painted+Text Interactive Rows", text.Style{Size: 15}).Fg(fg)
					})

				ui.Col(c.KeyStr("list")).
					Size(ui.Fill, ui.Fill).
					Clip(ui.ClipRect).
					ScrollState(s.scrollSt, ui.ScrollOpts{Axes: ui.ScrollVertical}).
					AccessVirtual(s.virtualAX).
					Pad(ui.Edge{Left: 24, Right: 24, Top: 8, Bottom: 8}).
					Gap(4).
					Body(func() {
						// Row 0 isolated via RelayoutBoundary + TextState
						ui.Row(c.KeyInt(0)).
							Size(ui.Px(960), ui.Px(28)).
							RelayoutBoundary().
							Bg(evenBg).
							Radius(4).
							Pad(ui.Edge{Left: 12, Top: 6}).
							Cursor(input.CursorPointer).
							OnHover(hoverFn).
							OnClick(stage3NoopClick).
							Body(func() {
								ui.TextState(c, s.row0Text, text.Style{Size: 12}).Fg(ui.Hex(0x38BDF8))
							})

						for i := 1; i < 3000; i++ {
							bg := evenBg
							if i&1 == 1 {
								bg = oddBg
							}
							ui.Row(c.KeyInt(i)).
								Size(ui.Px(960), ui.Px(28)).
								Bg(bg).
								Radius(4).
								Pad(ui.Edge{Left: 12, Top: 6}).
								Cursor(input.CursorPointer).
								OnHover(hoverFn).
								OnClick(stage3NoopClick).
								Body(func() {
									ui.Text(c, stage3ListLabels[i], text.Style{Size: 12}).Fg(fg)
								})
						}
					})
			})

			ui.Scope(c, func(c *ui.Ctx) {
				if s.showModal.Get(c) {
					ui.Portal(c, ui.PortalOpts{ZOrder: 100, Modal: true}).
						Size(ui.Px(420), ui.Px(220)).
						Pos(430, 260).
						Bg(ui.Hex(0x1E293B)).
						Radius(12).
						Border(ui.Border{Width: 1, Color: ui.Hex(0x60A5FA)}).
						Pad(ui.Edge{Left: 24, Top: 24, Right: 24, Bottom: 24}).
						Gap(12).
						Cursor(input.CursorPointer).
						OnClick(stage3NoopClick).
						Body(func() {
							ui.Text(c, "Portal Modal Over 3,000 Rows", text.Style{Size: 16}).Fg(fg)
							ui.Text(c, "Verifies O(K) hit-order delta & Portal barrier", text.Style{Size: 12}).Fg(ui.Hex(0x94A3B8))
						})
				}
			})
		})
	})
	if err != nil {
		tb.Fatalf("stage3 list3000 NewTestView(%s): %v", backend, err)
	}
	s.tv = tv
	tv.StepFrame(0)

	if s.rootBuilds != 1 {
		tb.Fatalf("list3000 initial rootBuilds=%d, want 1", s.rootBuilds)
	}
	if chunks := tv.Harness.Surface.Scene().Slab().LiveChunks(); chunks < 3000 {
		tb.Fatalf("list3000 fairness: expected >=3000 live chunks, got %d", chunks)
	}
	if hits := tv.Harness.Surface.Hit().Len(); hits < 3000 {
		tb.Fatalf("list3000 fairness: expected >=3000 hit regions, got %d", hits)
	}
	return s
}

// ---------------------------------------------------------------------------
// 5. GLASS (Dual-Kawase BackdropBlur sidebar & animated floating Portal)
// ---------------------------------------------------------------------------

type stage3GlassScenario struct {
	tv     *uitest.TestView
	builds int
}

func newStage3GlassScenario(tb testing.TB, backend string, rec *probe.Recorder) *stage3GlassScenario {
	tb.Helper()
	s := &stage3GlassScenario{}
	loopSpec := motion.TweenSpec{
		Duration: 900 * time.Millisecond,
		Repeat:   -1,
		Reverse:  true,
		Bezier:   motion.EaseInOut,
	}
	palette := [4]ui.Color{
		ui.Hex(0xEC4899),
		ui.Hex(0x3B82F6),
		ui.Hex(0x10B981),
		ui.Hex(0xF59E0B),
	}
	fg := ui.Hex(0xF8FAFC)

	tv, err := stage3NewView(backend, rec, func(c *ui.Ctx) {
		s.builds++
		ui.ZStack(c).Size(ui.Fill, ui.Fill).Bg(ui.Hex(0x0B1120)).Body(func() {
			// Colorful backdrop cards
			ui.Box(c.KeyStr("backdrop")).Size(ui.Fill, ui.Fill).Body(func() {
				for i := range 24 {
					col := palette[i%len(palette)]
					x := float32((i%6)*200 + 30)
					y := float32((i/6)*180 + 40)
					ui.Box(c.KeyInt(i)).
						Size(ui.Px(160), ui.Px(140)).
						Pos(x, y).
						Bg(col).
						Radius(18).
						Pad(ui.Edge{Left: 14, Top: 14}).
						Body(func() {
							ui.Text(c, stage3CardLabels[i], text.Style{Size: 13}).Fg(fg)
						})
				}
			})

			// Translucent sidebar with BackdropBlur
			ui.Col(c.KeyStr("glassSidebar")).
				Size(ui.Px(280), ui.Fill).
				Bg(ui.RGBA(0.08, 0.12, 0.2, 0.55)).
				Blur(ui.Blur{Radius: 18, Backdrop: true}).
				Border(ui.Border{Width: 1, Color: ui.RGBA(1, 1, 1, 0.16)}).
				Pad(ui.Edge{Left: 20, Top: 28, Right: 20, Bottom: 20}).
				Gap(10).
				Body(func() {
					ui.Text(c, "Frosted Glass Sidebar", text.Style{Size: 16}).Fg(fg)
					ui.Text(c, "Dual-Kawase BackdropBlur", text.Style{Size: 12}).Fg(ui.Hex(0xCBD5E1))
				})

			// Animated floating glass Portal popover
			popMove := ui.Tween(c, 0, 220, loopSpec)
			ui.Portal(c, ui.PortalOpts{ZOrder: 50}).
				Size(ui.Px(360), ui.Px(220)).
				Pos(360, 220).
				Translate(popMove, ui.Const(0)).
				Bg(ui.RGBA(0.1, 0.14, 0.24, 0.52)).
				Radius(16).
				Blur(ui.Blur{Radius: 16, Backdrop: true}).
				Shadow(ui.Shadow{Color: ui.RGBA(0, 0, 0, 0.4), Blur: 24, OffsetY: 10}).
				Border(ui.Border{Width: 1, Color: ui.RGBA(1, 1, 1, 0.24)}).
				Pad(ui.Edge{Left: 20, Top: 20, Right: 20, Bottom: 20}).
				Gap(8).
				Body(func() {
					ui.Text(c, "Glass Popover Surface", text.Style{Size: 15}).Fg(fg)
					ui.Text(c, "Drives blur damage expansion + PassGraph", text.Style{Size: 12}).Fg(ui.Hex(0xCBD5E1))
				})
		})
	})
	if err != nil {
		tb.Fatalf("stage3 glass NewTestView(%s): %v", backend, err)
	}
	s.tv = tv
	tv.StepFrame(0)

	if s.builds != 1 {
		tb.Fatalf("glass initial builds=%d, want 1", s.builds)
	}
	if chunks := tv.Harness.Surface.Scene().Slab().LiveChunks(); chunks < 24 {
		tb.Fatalf("glass fairness: expected >=24 live chunks, got %d", chunks)
	}
	if tv.Harness.Surface.Motion().ActiveCount() == 0 {
		tb.Fatal("glass fairness: expected active popover motion")
	}
	return s
}

// ---------------------------------------------------------------------------
// 6. PAGE (Incipit-grade hybrid UI chrome + Anchor Engine Canvas + DrawOver)
// ---------------------------------------------------------------------------

const stage3PageUnits = 32

type stage3PageScenario struct {
	tv            *uitest.TestView
	builds        int
	subChunkSyncs int
	unmounts      int
	anchorLayer   scene.LayerID
	themeParams   [stage3PageUnits]scene.ParamID
	caretX        float64
}

func newStage3PageScenario(tb testing.TB, backend string, rec *probe.Recorder) *stage3PageScenario {
	tb.Helper()
	s := &stage3PageScenario{caretX: 48}
	var canvas *rtcanvas.Canvas
	fg := ui.Hex(0xF8FAFC)

	tv, err := stage3NewView(backend, rec, func(c *ui.Ctx) {
		s.builds++
		ui.Col(c).Size(ui.Fill, ui.Fill).Bg(ui.Hex(0x0B1220)).Body(func() {
			// Toolbar (8 interactive painted+text buttons)
			ui.Row(c.KeyStr("pageToolbar")).
				Size(ui.Fill, ui.Px(48)).
				Bg(ui.Hex(0x111827)).
				Pad(ui.Edge{Left: 16, Right: 16, Top: 9, Bottom: 9}).
				Gap(8).
				Body(func() {
					ui.Text(c, "Incipit Document", text.Style{Size: 15}).Fg(fg)
					ui.Spacer(c)
					for b := range 8 {
						ui.Box(c.KeyInt(b)).Size(ui.Px(68), ui.Px(30)).
							Bg(ui.Hex(0x1E293B)).
							Radius(6).
							Pad(ui.Edge{Left: 10, Top: 6}).
							Cursor(input.CursorPointer).
							OnClick(stage3NoopClick).
							Body(func() {
								ui.Text(c, fmt.Sprintf("Tool %d", b+1), text.Style{Size: 12}).Fg(fg)
							})
					}
				})

			// Body row: outline sidebar + hybrid Anchor document canvas
			ui.Row(c.KeyStr("workspace")).Size(ui.Fill, ui.Fill).Body(func() {
				ui.Col(c.KeyStr("outline")).
					Size(ui.Px(220), ui.Fill).
					Bg(ui.Hex(0x162032)).
					Pad(ui.Edge{Left: 12, Top: 14, Right: 12, Bottom: 14}).
					Gap(6).
					Body(func() {
						for i := range 16 {
							ui.Box(c.KeyInt(100+i)).Size(ui.Fill, ui.Px(26)).
								Bg(ui.Hex(0x1E293B)).
								Radius(5).
								Pad(ui.Edge{Left: 8, Top: 5}).
								Cursor(input.CursorPointer).
								OnClick(stage3NoopClick).
								Body(func() {
									ui.Text(c, stage3OutlineLabels[i], text.Style{Size: 11}).Fg(ui.Hex(0xCBD5E1))
								})
						}
					})

				ui.Box(c.KeyStr("docViewport")).
					Size(ui.Fill, ui.Fill).
					Anchor(func(a *ui.NodeAnchor) {
						s.anchorLayer = a.Layer
						if canvas == nil && a.Visible {
							canvas = rtcanvas.NewCanvas(a.Surface, a.Layer, 0)
							sc := a.Surface.Scene()
							for u := range stage3PageUnits {
								pID, _ := sc.Params().Alloc(scene.ParamEntry{
									Color: [4]float32{0.92, 0.94, 0.98, 1},
								})
								s.themeParams[u] = pID
								y := float32(u * 76)
								prims := []scene.Primitive{
									scene.RectPrimitive(a.Layer, 24, y+8, 960, 64, [4]float32{8, 8, 8, 8}, 0, pID, 0),
									scene.InlineRectPrimitive(a.Layer, 48, y+22, 420, 12, [4]float32{2, 2, 2, 2}, 0, scene.PackRGBA8(56, 189, 248, 220)),
									scene.InlineRectPrimitive(a.Layer, 48, y+42, 760, 10, [4]float32{2, 2, 2, 2}, 0, scene.PackRGBA8(100, 116, 139, 180)),
								}
								canvas.AllocSubChunk(int32(u), prims)
								canvas.AddPersistentHitRegion(hit.Region{
									NodeID: uint64(50000 + u),
									Bounds: geom.RectF{X: 24, Y: float64(y + 8), W: 960, H: 64},
									Flags:  hit.FlagHoverable | hit.FlagFocusable,
								})
								s.subChunkSyncs++
							}
							a.OnUnmount = func() {
								s.unmounts++
								sc := a.Surface.Scene()
								for u := range stage3PageUnits {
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
						// Document selection band + cursor overlay
						p.RoundedRect(geom.RectF{X: 48, Y: 48, W: 320, H: 22}, [4]float32{3, 3, 3, 3}, paint.RGBA(0.22, 0.56, 0.96, 0.25))
						p.FillRect(geom.RectF{X: s.caretX, Y: 48, W: 2, H: 22}, paint.Hex(0x38BDF8))
					})
			})
		})
	})
	if err != nil {
		tb.Fatalf("stage3 page NewTestView(%s): %v", backend, err)
	}
	s.tv = tv
	tv.StepFrame(0)

	if s.builds != 1 || s.subChunkSyncs != stage3PageUnits || s.anchorLayer == 0 {
		tb.Fatalf("page initial setup unexpected: builds=%d syncs=%d layer=%d", s.builds, s.subChunkSyncs, s.anchorLayer)
	}
	if chunks := tv.Harness.Surface.Scene().Slab().LiveChunks(); chunks < 56 {
		tb.Fatalf("page fairness: expected >=56 live chunks, got %d", chunks)
	}
	if hits := tv.Harness.Surface.Hit().Len(); hits < 56 {
		tb.Fatalf("page fairness: expected >=56 hit regions (24 chrome + 32 canvas), got %d", hits)
	}
	return s
}

func (s *stage3PageScenario) tickScrollAndTheme(step int) {
	sc := s.tv.Harness.Surface.Scene()
	t := float32(step&63) / 63.0
	scrollY := -float32(step%480) * 1.5
	sc.Layers().SetTransform(s.anchorLayer, scene.TranslateTransform(0, scrollY))
	light := [4]float32{0.92, 0.94, 0.98, 1}
	dark := [4]float32{0.12, 0.16, 0.24, 1}
	col := [4]float32{
		light[0] + (dark[0]-light[0])*t,
		light[1] + (dark[1]-light[1])*t,
		light[2] + (dark[2]-light[2])*t,
		1,
	}
	params := sc.Params()
	for u := range stage3PageUnits {
		params.Set(s.themeParams[u], scene.ParamEntry{Color: col})
	}
	s.tv.Harness.Surface.MarkDirty(input.DirtyParam)
}

// ---------------------------------------------------------------------------
// Fairness, Parity, Presence & Virtual AX Verification (All Backends)
// ---------------------------------------------------------------------------

func TestStage3ScenariosFairnessAndParity(t *testing.T) {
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
			t.Run("hover", func(t *testing.T) {
				if bk == "software" {
					t.Parallel()
				}
				rec := probe.NewRecorder(true)
				s := newStage3HoverScenario(t, bk, rec)
				defer s.tv.Close()

				w, h, before := s.tv.Readback()
				stage3AssertNonBlank(t, "hover-before", w, h, before)

				px, py := stage3HoverPoint(0)
				s.tv.SendEvent(input.SurfaceEvent{Kind: input.PointerMove, X: px, Y: py})
				s.tv.StepFrame(8 * time.Millisecond)

				if s.hovers == 0 {
					t.Fatal("expected hover callback to fire on card 0")
				}
				if s.builds != 1 || s.layouts != 1 {
					t.Fatalf("hover must cause 0 rebuilds/relayouts: builds=%d layouts=%d", s.builds, s.layouts)
				}
				_, _, after := s.tv.Readback()
				stage3AssertPixelsDiffer(t, "hover-before-vs-after", before, after, w, h)
			})

			t.Run("field", func(t *testing.T) {
				if bk == "software" {
					t.Parallel()
				}
				rec := probe.NewRecorder(true)
				s := newStage3FieldScenario(t, bk, rec)
				defer s.tv.Close()

				w, h, f0 := s.tv.Readback()
				stage3AssertNonBlank(t, "field-f0", w, h, f0)
				for range 6 {
					s.tv.StepFrame(16 * time.Millisecond)
				}
				if s.builds != 1 {
					t.Fatalf("steady field animation caused rebuild: builds=%d", s.builds)
				}
				_, _, f6 := s.tv.Readback()
				stage3AssertPixelsDiffer(t, "field-motion", f0, f6, w, h)

				// Presence drawer open -> partial exit -> mid-exit reverse -> close cleanly.
				s.drawerOpen.Set(true)
				s.tv.StepFrame(16 * time.Millisecond)
				s.tv.StepFrame(64 * time.Millisecond)
				s.drawerOpen.Set(false)
				s.tv.StepFrame(48 * time.Millisecond)
				s.drawerOpen.Set(true)
				s.tv.StepFrame(48 * time.Millisecond)
				s.drawerOpen.Set(false)
				for range 20 {
					s.tv.StepFrame(16 * time.Millisecond)
				}
			})

			t.Run("typing", func(t *testing.T) {
				if bk == "software" {
					t.Parallel()
				}
				rec := probe.NewRecorder(true)
				s := newStage3TypingScenario(t, bk, rec)
				defer s.tv.Close()

				w, h, before := s.tv.Readback()
				stage3AssertNonBlank(t, "typing-before", w, h, before)

				for i := range 6 {
					s.applyStep(i)
					s.tv.StepFrame(8 * time.Millisecond)
				}
				if s.rootBuilds != 1 {
					t.Fatalf("typing must not trigger root rebuild: got %d", s.rootBuilds)
				}
				_, _, after := s.tv.Readback()
				stage3AssertPixelsDiffer(t, "typing-after", before, after, w, h)
				if err := s.tv.AuditParity(1); err != nil {
					t.Fatalf("typing AuditParity: %v", err)
				}
			})

			t.Run("list3000", func(t *testing.T) {
				if bk == "software" {
					t.Parallel()
				}
				rec := probe.NewRecorder(true)
				s := newStage3List3000Scenario(t, bk, rec)
				defer s.tv.Close()

				w, h, before := s.tv.Readback()
				stage3AssertNonBlank(t, "list3000-before", w, h, before)

				// 1. Single-row live edit
				s.row0Text.Set("Live Row 0000 — updated via TextState")
				s.tv.StepFrame(8 * time.Millisecond)
				if s.rootBuilds != 1 {
					t.Fatalf("list3000 edit caused root rebuild: %d", s.rootBuilds)
				}
				_, _, afterEdit := s.tv.Readback()
				stage3AssertPixelsDiffer(t, "list3000-edit", before, afterEdit, w, h)

				// 2. 120 Hz scroll + pointer hover
				for range 4 {
					s.tv.SendEvent(input.SurfaceEvent{
						Kind:        input.PointerScroll,
						X:           400,
						Y:           300,
						DY:          36,
						Precise:     true,
						ScrollPhase: input.ScrollPhaseChanged,
					})
					s.tv.SendEvent(input.SurfaceEvent{Kind: input.PointerMove, X: 400, Y: 300})
					s.tv.StepFrame(8 * time.Millisecond)
				}
				if _, sy := s.scrollSt.Offset(); sy <= 0 {
					t.Fatalf("list3000 expected positive scroll Y offset after scroll, got %v", sy)
				}
				if s.rootBuilds != 1 {
					t.Fatalf("list3000 scroll caused root rebuild: %d", s.rootBuilds)
				}

				// 3. Portal modal overlay mount + unmount over 3,000 hit regions
				baseHits := s.tv.Harness.Surface.Hit().Len()
				s.showModal.Set(true)
				s.tv.StepFrame(8 * time.Millisecond)
				if got := s.tv.Harness.Surface.Hit().Len(); got <= baseHits {
					t.Fatalf("list3000 modal mount hit count = %d, want > %d", got, baseHits)
				}
				s.showModal.Set(false)
				s.tv.StepFrame(8 * time.Millisecond)
				if got := s.tv.Harness.Surface.Hit().Len(); got != baseHits {
					t.Fatalf("list3000 modal unmount hit count = %d, want %d", got, baseHits)
				}

				// 4. Virtual 10k AT synchronization on demand
				s.tv.Harness.SetAccessibility(true)
				s.tv.StepFrame(16 * time.Millisecond)
				tree, _ := s.tv.Harness.AccessTree()
				if tree == nil || len(tree.Nodes) < 10000 {
					t.Fatalf("expected >=10000 AX nodes when AT enabled, got %v", len(tree.Nodes))
				}
				s.tv.Harness.SetAccessibility(false)

				// 5. Reset scroll and verify full-rebuild parity at end (AuditParity rebinds s.scrollSt to fresh view).
				s.scrollSt.ScrollTo(0, 0)
				s.tv.StepFrame(8 * time.Millisecond)
				if err := s.tv.AuditParity(1); err != nil {
					t.Fatalf("list3000 AuditParity: %v", err)
				}
			})

			t.Run("glass", func(t *testing.T) {
				if bk == "software" {
					t.Parallel()
				}
				rec := probe.NewRecorder(true)
				s := newStage3GlassScenario(t, bk, rec)
				defer s.tv.Close()

				w, h, f0 := s.tv.Readback()
				stage3AssertNonBlank(t, "glass-f0", w, h, f0)
				for range 6 {
					s.tv.StepFrame(16 * time.Millisecond)
				}
				if s.builds != 1 {
					t.Fatalf("glass animation caused rebuild: builds=%d", s.builds)
				}
				_, _, f6 := s.tv.Readback()
				stage3AssertPixelsDiffer(t, "glass-motion", f0, f6, w, h)
			})

			t.Run("page", func(t *testing.T) {
				if bk == "software" {
					t.Parallel()
				}
				rec := probe.NewRecorder(true)
				s := newStage3PageScenario(t, bk, rec)

				w, h, f0 := s.tv.Readback()
				stage3AssertNonBlank(t, "page-f0", w, h, f0)
				s.tickScrollAndTheme(45)
				s.tv.StepFrame(8 * time.Millisecond)

				if s.builds != 1 || s.subChunkSyncs != stage3PageUnits {
					t.Fatalf("page scroll/theme caused rebuild/repaint: builds=%d syncs=%d", s.builds, s.subChunkSyncs)
				}
				_, _, f1 := s.tv.Readback()
				stage3AssertPixelsDiffer(t, "page-theme-scroll", f0, f1, w, h)

				s.tv.Close()
				if s.unmounts != 1 {
					t.Fatalf("expected Anchor OnUnmount=1 on Close, got %d", s.unmounts)
				}
			})

			t.Run("vector-export", func(t *testing.T) {
				if bk == "software" {
					t.Parallel()
				}
				rt := engine.NewRuntime(engine.RuntimeOptions{Backend: bk})
				defer rt.Close()
				layout := rt.Text.Layout(text.Params{
					Text:  "Etch Vector PDF/SVG Pipeline 1234",
					Style: text.Style{Size: 18},
				})
				if layout == nil || len(layout.Lines) == 0 {
					t.Fatal("expected non-empty text.Layout")
				}
				rec := paint.NewRecorder(paint.RecorderOptions{OutlineGlyphs: true})
				p := paint.NewPainter(rec)
				var pb paint.PathBuilder
				pb.RoundedRect(24, 24, 320, 120, [4]float32{8, 8, 8, 8})
				pb.Circle(420, 84, 32)
				p.RoundedRect(geom.RectF{X: 0, Y: 0, W: 640, H: 400}, [4]float32{6, 6, 6, 6}, paint.Hex(0xFFFFFF))
				p.FillPath(pb.Commands(), paint.FillNonZero, paint.Hex(0x38BDF8))
				p.StrokePath(pb.Commands(), 1.5, paint.Hex(0x0F172A))
				p.Text(paint.PtF{X: 32, Y: 180}, layout, paint.Hex(0x0F172A))
				if len(rec.Ops()) < 4 {
					t.Fatalf("expected >=4 vector ops, got %d", len(rec.Ops()))
				}
			})
		})
	}
}

// ---------------------------------------------------------------------------
// Stage 3 Reality Benchmarks (Multi-Backend, Full Desktop Scale)
// ---------------------------------------------------------------------------

func BenchmarkStage3Hover(b *testing.B) {
	for _, bk := range enginetest.AvailableBackends() {
		b.Run(bk, func(b *testing.B) {
			rec := probe.NewRecorder(true)
			s := newStage3HoverScenario(b, bk, rec)
			defer s.tv.Close()

			ts := 16 * time.Millisecond
			b.ReportAllocs()
			b.ResetTimer()
			for i := 0; i < b.N; i++ {
				px, py := stage3HoverPoint(i)
				ts += 8 * time.Millisecond
				s.tv.SendEvent(input.SurfaceEvent{Kind: input.PointerMove, X: px, Y: py, Timestamp: ts})
				s.tv.StepFrame(8 * time.Millisecond)
			}
			b.StopTimer()
			if s.builds != 1 || s.layouts != 1 {
				b.Fatalf("unexpected rebuilds=%d layouts=%d", s.builds, s.layouts)
			}
			if b.N > 0 && s.hovers == 0 {
				b.Fatal("fairness failure: 0 hover callbacks fired")
			}
		})
	}
}

func BenchmarkStage3Field(b *testing.B) {
	for _, bk := range enginetest.AvailableBackends() {
		b.Run(bk, func(b *testing.B) {
			rec := probe.NewRecorder(true)
			s := newStage3FieldScenario(b, bk, rec)
			defer s.tv.Close()

			b.ReportAllocs()
			b.ResetTimer()
			for i := 0; i < b.N; i++ {
				s.tv.StepFrame(8 * time.Millisecond)
			}
			b.StopTimer()
			if s.builds != 1 {
				b.Fatalf("unexpected builds=%d during steady field animation", s.builds)
			}
			if s.tv.Harness.Surface.Motion().ActiveCount() < 80 {
				b.Fatalf("fairness failure: expected >=80 active tracks")
			}
		})
	}
}

func BenchmarkStage3Typing(b *testing.B) {
	for _, bk := range enginetest.AvailableBackends() {
		b.Run(bk, func(b *testing.B) {
			rec := probe.NewRecorder(true)
			s := newStage3TypingScenario(b, bk, rec)
			defer s.tv.Close()

			b.ReportAllocs()
			b.ResetTimer()
			for i := 0; i < b.N; i++ {
				s.applyStep(i)
				s.tv.StepFrame(8 * time.Millisecond)
			}
			b.StopTimer()
			if s.rootBuilds != 1 {
				b.Fatalf("unexpected rootBuilds=%d during typing", s.rootBuilds)
			}
		})
	}
}

func BenchmarkStage3List3000Edit(b *testing.B) {
	for _, bk := range enginetest.AvailableBackends() {
		b.Run(bk, func(b *testing.B) {
			rec := probe.NewRecorder(true)
			s := newStage3List3000Scenario(b, bk, rec)
			defer s.tv.Close()

			labels := [2]string{"Live Row 0000 — tick A", "Live Row 0000 — tick B"}
			b.ReportAllocs()
			b.ResetTimer()
			for i := 0; i < b.N; i++ {
				s.row0Text.Set(labels[i&1])
				s.tv.StepFrame(8 * time.Millisecond)
			}
			b.StopTimer()
			if s.rootBuilds != 1 {
				b.Fatalf("unexpected rootBuilds=%d during list3000 edit", s.rootBuilds)
			}
		})
	}
}

func BenchmarkStage3List3000Scroll(b *testing.B) {
	for _, bk := range enginetest.AvailableBackends() {
		b.Run(bk, func(b *testing.B) {
			rec := probe.NewRecorder(true)
			s := newStage3List3000Scenario(b, bk, rec)
			defer s.tv.Close()

			ts := 16 * time.Millisecond
			b.ReportAllocs()
			b.ResetTimer()
			for i := 0; i < b.N; i++ {
				ts += 8 * time.Millisecond
				dy := 24.0
				if i&64 != 0 {
					dy = -24.0
				}
				s.tv.SendEvent(input.SurfaceEvent{
					Kind:        input.PointerScroll,
					X:           480,
					Y:           360,
					DY:          dy,
					Precise:     true,
					ScrollPhase: input.ScrollPhaseChanged,
					Timestamp:   ts,
				})
				s.tv.SendEvent(input.SurfaceEvent{Kind: input.PointerMove, X: 480, Y: float64(120 + (i%16)*28), Timestamp: ts})
				s.tv.StepFrame(8 * time.Millisecond)
			}
			b.StopTimer()
			if s.rootBuilds != 1 {
				b.Fatalf("unexpected rootBuilds=%d during list3000 scroll", s.rootBuilds)
			}
		})
	}
}

func BenchmarkStage3List3000ModalOverlay(b *testing.B) {
	for _, bk := range enginetest.AvailableBackends() {
		b.Run(bk, func(b *testing.B) {
			rec := probe.NewRecorder(true)
			s := newStage3List3000Scenario(b, bk, rec)
			defer s.tv.Close()

			b.ReportAllocs()
			b.ResetTimer()
			for i := 0; i < b.N; i++ {
				s.showModal.Set(i&1 == 0)
				s.tv.StepFrame(8 * time.Millisecond)
			}
			b.StopTimer()
			if s.rootBuilds != 1 {
				b.Fatalf("unexpected rootBuilds=%d during modal overlay toggle", s.rootBuilds)
			}
		})
	}
}

func BenchmarkStage3Glass(b *testing.B) {
	for _, bk := range enginetest.AvailableBackends() {
		b.Run(bk, func(b *testing.B) {
			rec := probe.NewRecorder(true)
			s := newStage3GlassScenario(b, bk, rec)
			defer s.tv.Close()

			b.ReportAllocs()
			b.ResetTimer()
			for i := 0; i < b.N; i++ {
				s.tv.StepFrame(8 * time.Millisecond)
			}
			b.StopTimer()
			if s.builds != 1 {
				b.Fatalf("unexpected builds=%d during glass animation", s.builds)
			}
		})
	}
}

func BenchmarkStage3Page(b *testing.B) {
	for _, bk := range enginetest.AvailableBackends() {
		b.Run(bk, func(b *testing.B) {
			rec := probe.NewRecorder(true)
			s := newStage3PageScenario(b, bk, rec)
			defer s.tv.Close()

			b.ReportAllocs()
			b.ResetTimer()
			for i := 0; i < b.N; i++ {
				s.tickScrollAndTheme(i)
				s.tv.StepFrame(8 * time.Millisecond)
			}
			b.StopTimer()
			if s.builds != 1 || s.subChunkSyncs != stage3PageUnits {
				b.Fatalf("unexpected page rebuild/repaint: builds=%d syncs=%d", s.builds, s.subChunkSyncs)
			}
		})
	}
}

func BenchmarkStage3VectorExport(b *testing.B) {
	sys := text.New()
	layout := sys.Layout(text.Params{
		Text:  "Etch Single-Pass Vector PDF/SVG Document Export",
		Style: text.Style{Size: 18},
	})
	if layout == nil {
		b.Fatal("expected non-empty layout")
	}
	rec := paint.NewRecorder(paint.RecorderOptions{OutlineGlyphs: true})
	p := paint.NewPainter(rec)
	var pb paint.PathBuilder
	pb.RoundedRect(24, 24, 480, 180, [4]float32{8, 8, 8, 8})
	pb.Circle(560, 114, 42)
	cmds := pb.Commands()

	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		rec.Reset()
		p.Reset(rec)
		p.RoundedRect(geom.RectF{X: 0, Y: 0, W: 800, H: 600}, [4]float32{6, 6, 6, 6}, paint.Hex(0xFFFFFF))
		p.FillPath(cmds, paint.FillNonZero, paint.Hex(0x38BDF8))
		p.StrokePath(cmds, 1.5, paint.Hex(0x0F172A))
		p.Text(paint.PtF{X: 32, Y: 240}, layout, paint.Hex(0x0F172A))
	}
}
