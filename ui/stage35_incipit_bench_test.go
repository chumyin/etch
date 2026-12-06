package ui_test

import (
	"fmt"
	"github.com/ekesti/etch/gfx/geom"
	"github.com/ekesti/etch/gfx/paint"
	"github.com/ekesti/etch/gfx/scene"
	"github.com/ekesti/etch/gfx/text"
	"github.com/ekesti/etch/rt/canvas"
	"github.com/ekesti/etch/rt/enginetest"
	"github.com/ekesti/etch/rt/motion"
	"github.com/ekesti/etch/rt/probe"
	"github.com/ekesti/etch/sys/input"
	"github.com/ekesti/etch/ui"
	"github.com/ekesti/etch/ui/uitest"
	"math"
	"strings"
	"testing"
	"time"
	"unicode/utf16"
	"unicode/utf8"
)

func stage35LongDocSeed(targetBytes int) string {
	const unit = "In complex retained-UI engines, shaping a multi-kilobyte wrapped paragraph requires stable cache keys and incremental line reuse across CJK 排版与混合输入法编辑，确保在高频键盘敲击与光标移动期间仍能保持流畅的 120 Hz 帧率。Let us also mix inline formulas α² + β² = γ² and structured code identifiers renderSubtreeWithRelayoutBoundary() to stress hyphenation, fallback fonts, and bidi boundaries.\n\n"
	var sb strings.Builder
	sb.Grow(targetBytes + len(unit))
	for sb.Len() < targetBytes {
		sb.WriteString(unit)
	}
	return sb.String()[:targetBytes]
}

func stage35CJKParagraph(idx int) string {
	// Generate diverse U+4E00..U+9FFF CJK codepoints so each paragraph exercises fresh glyph packing.
	var sb strings.Builder
	fmt.Fprintf(&sb, "第 %03d 节 · 多字号字形缓存与连续滚动压力测试：", idx+1)
	base := rune(0x4E00 + (idx*37)%3800)
	for k := range 72 {
		r := base + rune((k*17)%420)
		if r > 0x9FA0 {
			r = 0x4E00 + (r - 0x9FA0)
		}
		sb.WriteRune(r)
	}
	sb.WriteString(" — Mixed inline prose & typographic fallback check.")
	return sb.String()
}

func stage35RichParagraphAndSpans(idx int) (string, string) {
	prefix := fmt.Sprintf("§%02d Retained Scene Graph & Typography: ", idx+1)
	boldPart := "incremental invalidation"
	mid := " avoids rebuilding unaffected layout subtrees while "
	codePart := "encodeRichSpans(ctx, bounds)"
	tail := " preserves 120Hz frame pacing across混合中文排版与英文混排段落。"
	full := prefix + boldPart + mid + codePart + tail
	r1 := len([]rune(prefix))
	r2 := r1 + len([]rune(boldPart))
	r3 := r2 + len([]rune(mid))
	r4 := r3 + len([]rune(codePart))
	spans := text.EncodeSpans([]text.Span{
		{End: r1},
		{End: r2, Weight: 700},
		{End: r3, Italic: true},
		{End: r4, Family: "Menlo", Size: 13},
	})
	return full, spans
}

func stage35AppendFormulaPaths(pb *paint.PathBuilder, variant int) ([]paint.PathCmd, []paint.PathCmd) {
	// Solid fills: integral symbol + fraction bar
	pb.Reset()
	dy := float32(variant%5) * 1.5
	// Stylized integral curve using cubic Beziers
	pb.MoveTo(34, 62+dy)
	pb.CubicTo(30, 62+dy, 27, 56+dy, 31, 44+dy)
	pb.CubicTo(35, 32+dy, 36, 18+dy, 42, 16+dy)
	pb.CubicTo(46, 15+dy, 47, 19+dy, 44, 21+dy)
	pb.CubicTo(41, 20+dy, 39, 25+dy, 36, 38+dy)
	pb.CubicTo(33, 50+dy, 32, 58+dy, 37, 60+dy)
	pb.Close()
	// Summation sigma polygon
	pb.MoveTo(220, 20)
	pb.LineTo(246, 20)
	pb.LineTo(246, 25)
	pb.LineTo(228, 25)
	pb.LineTo(239, 39)
	pb.LineTo(228, 53)
	pb.LineTo(246, 53)
	pb.LineTo(246, 58)
	pb.LineTo(220, 58)
	pb.LineTo(232, 39)
	pb.Close()
	// Fraction bar
	pb.Rect(72, 37, 128, 2.5)
	fills := append([]paint.PathCmd(nil), pb.Commands()...)

	// Strokes: radical, curved wave, and parenthesized quadratic curves
	pb.Reset()
	pb.MoveTo(82, 24)
	pb.LineTo(88, 32)
	pb.LineTo(97, 14)
	pb.LineTo(192, 14)
	pb.MoveTo(56, 16)
	pb.QuadTo(48, 38, 56, 62)
	pb.MoveTo(202, 16)
	pb.QuadTo(210, 38, 202, 62)
	pb.MoveTo(270, 54)
	pb.CubicTo(295, 16+dy, 320, 62-dy, 355, 22+dy)
	strokes := append([]paint.PathCmd(nil), pb.Commands()...)
	return fills, strokes
}

// ---------------------------------------------------------------------------
// 1. LONG DOC EDIT (64 KiB wrapped CJK+ASCII paragraph + middle splice IME)
// ---------------------------------------------------------------------------

type stage35LongDocScenario struct {
	tv         *uitest.TestView
	rootBuilds int
	docState   *ui.State[string]
	ime        *stage3IMEClient
	scrollSt   *ui.ScrollState
	editorKey  ui.NodeKey
	seed       string
	baseUnits  int
}

func newStage35LongDocScenario(tb testing.TB, backend string, rec *probe.Recorder, docKB int) *stage35LongDocScenario {
	tb.Helper()
	seed := stage35LongDocSeed(max(docKB, 8) * 1024)
	ime := newStage3IMEClient(seed)
	// Place IME caret near the middle of the document to stress mid-document reflow.
	midUnits := len(ime.units) / 2
	ime.selStart = midUnits
	ime.selEnd = midUnits
	s := &stage35LongDocScenario{
		docState:  ui.NewState(seed),
		ime:       ime,
		scrollSt:  ui.NewScrollState(),
		seed:      seed,
		baseUnits: len(ime.units),
	}

	bgRoot, bgPaper, bgRail := ui.Hex(0x0A0F1C), ui.Hex(0x111827), ui.Hex(0x0F172A)
	fg, muted := ui.Hex(0xF1F5F9), ui.Hex(0x94A3B8)

	tv, err := stage3NewView(backend, rec, func(c *ui.Ctx) {
		s.rootBuilds++
		ui.Col(c).Size(ui.Fill, ui.Fill).Bg(bgRoot).Body(func() {
			ui.Row(c.KeyStr("top")).Size(ui.Fill, ui.Px(46)).Bg(bgRail).
				Pad(ui.Edge{Left: 20, Right: 20, Top: 12}).Gap(12).
				Body(func() {
					ui.Text(c, fmt.Sprintf("Stage 3.5 — Long Wrapped Document Edit (%d KiB)", docKB), text.Style{Size: 14}).Fg(fg)
					ui.Spacer(c)
					ui.Text(c, "Mid-Doc IME Composition + Wrapped CJK/ASCII", text.Style{Size: 12}).Fg(muted)
				})
			ui.Row(c.KeyStr("body")).Size(ui.Fill, ui.Fill).Body(func() {
				ui.Col(c.KeyStr("outline")).Size(ui.Px(220), ui.Fill).Bg(bgRail).
					Pad(ui.Edge{Left: 14, Top: 16, Right: 14}).Gap(6).
					Body(func() {
						for i := range 14 {
							ui.Box(c.KeyInt(i)).Size(ui.Fill, ui.Px(26)).Bg(bgPaper).Radius(5).
								Pad(ui.Edge{Left: 10, Top: 5}).
								Body(func() { ui.Text(c, stage3OutlineLabels[i], text.Style{Size: 11}).Fg(muted) })
						}
					})
				ui.Col(c.KeyStr("docScroll")).Size(ui.Fill, ui.Fill).Clip(ui.ClipRect).
					ScrollState(s.scrollSt, ui.ScrollOpts{Axes: ui.ScrollVertical}).
					Pad(ui.Edge{Left: 32, Right: 32, Top: 20, Bottom: 20}).
					Body(func() {
						s.editorKey = c.KeyStrID("longEditor")
						ui.Box(c.KeyStr("longEditor")).Size(ui.Px(760), ui.Hug).RelayoutBoundary().
							Bg(bgPaper).Radius(12).Border(ui.Border{Width: 1, Color: ui.Hex(0x243249)}).
							Pad(ui.Edge{Left: 28, Top: 24, Right: 28, Bottom: 24}).
							Focusable().TextInput(s.ime, input.TextPurposeNormal).
							DrawOver(func(p *paint.Painter, _ geom.RectF) {
								p.RoundedRect(geom.RectF{X: 28, Y: 64, W: 280, H: 20}, [4]float32{3, 3, 3, 3}, paint.RGBA(0.22, 0.56, 0.96, 0.22))
								p.FillRect(geom.RectF{X: 28, Y: 64, W: 2, H: 20}, paint.Hex(0x38BDF8))
							}).
							Body(func() {
								ui.TextState(c, s.docState, text.Style{Size: 15, LineHeight: 1.46}).Fg(fg)
							})
					})
			})
		})
	})
	if err != nil {
		tb.Fatalf("stage35 longDoc NewTestView(%s): %v", backend, err)
	}
	s.tv = tv
	tv.StepFrame(0)
	tv.View.Focus(s.editorKey)
	_, ch := s.scrollSt.ContentSize()
	_, vh := s.scrollSt.ViewportSize()
	s.scrollSt.ScrollTo(0, max(ch/2-vh/3, 0))
	tv.StepFrame(4 * time.Millisecond)
	return s
}

func (s *stage35LongDocScenario) step(i int) {
	switch i % 4 {
	case 0:
		s.ime.SetMarkedText(nil, "han", input.TextRange{Start: 3, End: 3})
	case 1:
		s.ime.ReplaceText(nil, "汉字")
	case 2:
		s.ime.SetMarkedText(nil, "xy", input.TextRange{Start: 2, End: 2})
	default:
		s.ime.ReplaceText(nil, "ok ")
	}
	if len(s.ime.units) > s.baseUnits+400 {
		u := utf16.Encode([]rune(s.seed))
		s.ime.units = u
		s.ime.selStart = len(u) / 2
		s.ime.selEnd = s.ime.selStart
		s.ime.hasMark = false
	}
	s.docState.Set(s.ime.String())
	s.tv.StepFrame(8 * time.Millisecond)
}

// ---------------------------------------------------------------------------
// 2. THEME MORPH (360ms live color transition over 24 rich wrapped paragraphs)
// ---------------------------------------------------------------------------

type stage35ThemeMorphScenario struct {
	tv         *uitest.TestView
	rootBuilds int
	themeMode  *ui.State[float32]
}

func newStage35ThemeMorphScenario(tb testing.TB, backend string, rec *probe.Recorder) *stage35ThemeMorphScenario {
	tb.Helper()
	s := &stage35ThemeMorphScenario{
		themeMode: ui.NewState(float32(0)),
	}
	paras := make([]string, 24)
	spans := make([]string, 24)
	for i := range paras {
		paras[i], spans[i] = stage35RichParagraphAndSpans(i)
	}
	morphSpec := motion.TransitionSpec{Duration: 360 * time.Millisecond, Bezier: motion.EaseInOut}
	lightBg, darkBg := ui.Hex(0xF8FAFC), ui.Hex(0x0B1120)
	lightPaper, darkPaper := ui.Hex(0xFFFFFF), ui.Hex(0x162033)
	lightBorder, darkBorder := ui.Hex(0xE2E8F0), ui.Hex(0x243249)
	lightInk, darkInk := ui.Hex(0x0F172A), ui.Hex(0xF1F5F9)
	lightMuted, darkMuted := ui.Hex(0x475569), ui.Hex(0x94A3B8)
	lightAccent, darkAccent := ui.Hex(0x2563EB), ui.Hex(0x38BDF8)

	tv, err := stage3NewView(backend, rec, func(c *ui.Ctx) {
		s.rootBuilds++
		target := s.themeMode.Get(c)
		t := ui.Transition(c, target, morphSpec)
		bgRoot := ui.Mix(c, lightBg, darkBg, t)
		bgPaper := ui.Mix(c, lightPaper, darkPaper, t)
		bd := ui.Mix(c, lightBorder, darkBorder, t)
		ink := ui.Mix(c, lightInk, darkInk, t)
		muted := ui.Mix(c, lightMuted, darkMuted, t)
		acc := ui.Mix(c, lightAccent, darkAccent, t)

		ui.Col(c).Size(ui.Fill, ui.Fill).Bg(bgRoot).Body(func() {
			ui.Row(c.KeyStr("bar")).Size(ui.Fill, ui.Px(48)).Bg(bgPaper).
				Border(ui.Border{Sides: [4]float32{0, 0, 1, 0}, Color: bd}).
				Pad(ui.Edge{Left: 24, Right: 24, Top: 12}).Gap(12).
				Body(func() {
					ui.Text(c, "Stage 3.5 — 360ms Theme Color Morph (Rich Text)", text.Style{Size: 15, Weight: 600}).Fg(ink)
					ui.Spacer(c)
					ui.Box(c.KeyStr("pill")).Size(ui.Px(110), ui.Px(24)).Bg(acc).Radius(12).
						Pad(ui.Edge{Left: 12, Top: 4}).
						Body(func() { ui.Text(c, "Oklab Mix", text.Style{Size: 11}).Fg(bgPaper) })
				})
			ui.Row(c.KeyStr("workspace")).Size(ui.Fill, ui.Fill).Pad(ui.Edge{Left: 24, Right: 24, Top: 18}).Gap(20).
				Body(func() {
					ui.Col(c.KeyStr("page")).Size(ui.Fill, ui.Fill).Bg(bgPaper).Radius(14).
						Border(ui.Border{Width: 1, Color: bd}).
						Pad(ui.Edge{Left: 28, Right: 28, Top: 22, Bottom: 22}).Gap(12).
						Body(func() {
							for i := range paras {
								ui.Text(c, paras[i], text.Style{Size: 14, LineHeight: 1.43}).
									TextOpts(ui.TextOpts{Spans: spans[i]}).Fg(ink)
							}
						})
					ui.Col(c.KeyStr("rail")).Size(ui.Px(180), ui.Fill).Bg(bgPaper).Radius(12).
						Border(ui.Border{Width: 1, Color: bd}).
						Pad(ui.Edge{Left: 14, Top: 14}).Gap(8).
						Body(func() {
							ui.Text(c, "OUTLINE RAILS", text.Style{Size: 11, Weight: 700}).Fg(acc)
							for i := range 12 {
								ui.Row(c.KeyInt(100+i)).Size(ui.Fill, ui.Px(20)).Gap(8).Align(ui.AlignStart, ui.AlignCenter).
									Body(func() {
										ui.Box(c.KeyInt(200+i)).Size(ui.Px(14), ui.Px(3)).Radius(2).Bg(acc)
										ui.Text(c, stage3OutlineLabels[i], text.Style{Size: 11}).Fg(muted)
									})
							}
						})
				})
		})
	})
	if err != nil {
		tb.Fatalf("stage35 themeMorph NewTestView(%s): %v", backend, err)
	}
	s.tv = tv
	tv.StepFrame(0)
	s.themeMode.Set(1)
	tv.StepFrame(4 * time.Millisecond)
	return s
}

func (s *stage35ThemeMorphScenario) step(i int) {
	if i > 0 && i%45 == 0 {
		if s.themeMode.Peek() == 0 {
			s.themeMode.Set(1)
		} else {
			s.themeMode.Set(0)
		}
	}
	s.tv.StepFrame(8 * time.Millisecond)
}

// ---------------------------------------------------------------------------
// 3. DESK PAGE ZOOM (12 Desk thumbnails + continuous scaled squircle Page)
// ---------------------------------------------------------------------------

type stage35DeskPageScenario struct {
	tv       *uitest.TestView
	builds   int
	zoomedIn *ui.State[bool]
}

func newStage35DeskPageScenario(tb testing.TB, backend string, rec *probe.Recorder) *stage35DeskPageScenario {
	tb.Helper()
	s := &stage35DeskPageScenario{
		zoomedIn: ui.NewState(true),
	}
	paras := make([]string, 10)
	spans := make([]string, 10)
	for i := range paras {
		paras[i], spans[i] = stage35RichParagraphAndSpans(i)
	}
	zoomSpec := motion.TransitionSpec{Duration: 320 * time.Millisecond, Bezier: motion.EaseInOut}
	bgDesk, bgThumb, bgPaper, fg, muted := ui.Hex(0x0B1120), ui.Hex(0x162033), ui.Hex(0x131C2E), ui.Hex(0xF8FAFC), ui.Hex(0x94A3B8)

	tv, err := stage3NewView(backend, rec, func(c *ui.Ctx) {
		s.builds++
		in := s.zoomedIn.Get(c)
		target := float32(0)
		if in {
			target = 1
		}
		t := ui.Transition(c, target, zoomSpec)
		sc := ui.Lerp(c, 0.38, 1.0, t)
		dx := ui.Lerp(c, -260, 0, t)
		dy := ui.Lerp(c, -120, 0, t)
		deskOp := ui.Lerp(c, 1.0, 0.35, t)

		ui.ZStack(c).Size(ui.Fill, ui.Fill).Bg(bgDesk).Body(func() {
			ui.Col(c.KeyStr("deskGrid")).Size(ui.Fill, ui.Fill).Opacity(deskOp).Isolate(ui.BlendNormal).
				Pad(ui.Edge{Left: 28, Top: 24, Right: 28, Bottom: 24}).Gap(16).
				Body(func() {
					ui.Text(c, "Incipit Desk (12 Live Document Thumbnails)", text.Style{Size: 16, Weight: 600}).Fg(fg)
					ui.Wrap(c).Size(ui.Fill, ui.Fill).Gap(16).Body(func() {
						for i := range 12 {
							ui.Col(c.KeyInt(i)).Size(ui.Px(280), ui.Px(190)).Bg(bgThumb).Radius(14).CornerStyle(ui.CornerContinuous).Clip(ui.ClipRounded).
								Border(ui.Border{Width: 1, Color: ui.Hex(0x243249)}).
								Pad(ui.Edge{Left: 16, Top: 14, Right: 16, Bottom: 12}).Gap(8).
								Body(func() {
									ui.Text(c, fmt.Sprintf("Notebook %02d", i+1), text.Style{Size: 14, Weight: 600}).Fg(fg)
									ui.Text(c, paras[i%len(paras)], text.Style{Size: 11, LineHeight: 1.45}).Fg(muted).
										TextOpts(ui.TextOpts{MaxLines: 4, Truncate: ui.TruncateEnd})
								})
						}
					})
				})

			ui.Col(c.KeyStr("activePage")).Size(ui.Px(900), ui.Px(700)).Pos(190, 50).
				TransformOrigin(0.5, 0.5).Translate(dx, dy).Scale(sc).
				Bg(bgPaper).Radius(18).CornerStyle(ui.CornerContinuous).Clip(ui.ClipRounded).
				Shadow(ui.Shadow{Color: ui.RGBA(0, 0, 0, 0.48), Blur: 30, OffsetY: 14}).
				Border(ui.Border{Width: 1, Color: ui.Hex(0x38BDF8)}).
				Pad(ui.Edge{Left: 36, Right: 36, Top: 30, Bottom: 30}).Gap(14).
				Body(func() {
					ui.Text(c, "Desk <-> Page Morphing Zoom (ClipSquircle + Rich Spans)", text.Style{Size: 20, Weight: 700}).Fg(fg)
					for i := range paras {
						ui.Text(c, paras[i], text.Style{Size: 14, LineHeight: 1.43}).
							TextOpts(ui.TextOpts{Spans: spans[i]}).Fg(fg)
					}
					ui.Box(c.KeyStr("codeCard")).Size(ui.Fill, ui.Px(74)).Bg(ui.Hex(0x0B1120)).Radius(10).
						Border(ui.Border{Width: 1, Color: ui.Hex(0x334155)}).Pad(ui.Edge{Left: 14, Top: 12}).
						Body(func() {
							ui.Text(c, "func (s *Scene) RetainScalePhase(scale float32) { /* steady */ }", text.Style{Family: "Menlo", Size: 12}).Fg(ui.Hex(0x38BDF8))
						})
				})
		})
	})
	if err != nil {
		tb.Fatalf("stage35 deskPage NewTestView(%s): %v", backend, err)
	}
	s.tv = tv
	tv.StepFrame(0)
	s.zoomedIn.Set(false)
	tv.StepFrame(4 * time.Millisecond)
	return s
}

func (s *stage35DeskPageScenario) step(i int) {
	if i > 0 && i%22 == 0 {
		s.zoomedIn.Set(!s.zoomedIn.Peek())
	}
	s.tv.StepFrame(8 * time.Millisecond)
}

// ---------------------------------------------------------------------------
// 4. PROGRESSIVE GLASS SCROLL (120 wrapped paras scrolling under progressive blur pill)
// ---------------------------------------------------------------------------

type stage35ProgressiveGlassScenario struct {
	tv         *uitest.TestView
	rootBuilds int
	scrollSt   *ui.ScrollState
}

func newStage35ProgressiveGlassScenario(tb testing.TB, backend string, rec *probe.Recorder) *stage35ProgressiveGlassScenario {
	tb.Helper()
	s := &stage35ProgressiveGlassScenario{
		scrollSt: ui.NewScrollState(),
	}
	paras := make([]string, 120)
	spans := make([]string, 120)
	for i := range paras {
		paras[i], spans[i] = stage35RichParagraphAndSpans(i)
	}
	bgRoot, bgCard, fg, muted := ui.Hex(0x0A0F1C), ui.Hex(0x162033), ui.Hex(0xF1F5F9), ui.Hex(0x94A3B8)

	tv, err := stage3NewView(backend, rec, func(c *ui.Ctx) {
		s.rootBuilds++
		ui.ZStack(c).Size(ui.Fill, ui.Fill).Bg(bgRoot).Body(func() {
			ui.Col(c.KeyStr("docScroll")).Size(ui.Fill, ui.Fill).Clip(ui.ClipRect).
				ScrollState(s.scrollSt, ui.ScrollOpts{Axes: ui.ScrollVertical}).
				Pad(ui.Edge{Left: 200, Right: 200, Top: 90, Bottom: 100}).Gap(14).
				Body(func() {
					for i := range paras {
						if i%6 == 0 {
							ui.Text(c, stage3OutlineLabels[(i/6)%len(stage3OutlineLabels)], text.Style{Size: 18, Weight: 700}).Fg(ui.Hex(0x38BDF8))
						}
						ui.Box(c.KeyInt(i)).Size(ui.Fill, ui.Hug).Bg(bgCard).Radius(10).
							Border(ui.Border{Width: 1, Color: ui.Hex(0x243249)}).
							Pad(ui.Edge{Left: 18, Right: 18, Top: 12, Bottom: 12}).
							Body(func() {
								ui.Text(c, paras[i], text.Style{Size: 14, LineHeight: 1.43}).
									TextOpts(ui.TextOpts{Spans: spans[i]}).Fg(fg)
							})
					}
				})

			// Top progressive frosted backdrop pill header
			ui.Row(c.KeyStr("topPill")).Size(ui.Px(680), ui.Px(54)).Pos(300, 14).
				Bg(ui.RGBA(0.06, 0.09, 0.16, 0.62)).Radius(24).CornerStyle(ui.CornerContinuous).
				Blur(ui.Blur{Radius: 14, Backdrop: true, Progressive: true, DirY: 1, StartFrac: 0.1}).
				Shadow(ui.Shadow{Color: ui.RGBA(0, 0, 0, 0.35), Blur: 18, OffsetY: 6}).
				Border(ui.Border{Width: 1, Color: ui.RGBA(1, 1, 1, 0.18)}).
				Pad(ui.Edge{Left: 20, Right: 20, Top: 16}).Gap(12).
				Body(func() {
					ui.Text(c, "Incipit Progressive Pill Header", text.Style{Size: 14, Weight: 600}).Fg(fg)
					ui.Spacer(c)
					ui.Text(c, "BackdropBlur + Progressive DirY", text.Style{Size: 12}).Fg(muted)
				})

			// Bottom progressive scroll-edge fade dock
			ui.Row(c.KeyStr("botDock")).Size(ui.Px(460), ui.Px(52)).Pos(410, 732).
				Bg(ui.RGBA(0.07, 0.11, 0.2, 0.65)).Radius(22).CornerStyle(ui.CornerContinuous).
				Blur(ui.Blur{Radius: 12, Backdrop: true, Progressive: true, DirY: -1, StartFrac: 0.15}).
				Border(ui.Border{Width: 1, Color: ui.RGBA(1, 1, 1, 0.18)}).
				Pad(ui.Edge{Left: 20, Right: 20, Top: 16}).Gap(10).
				Body(func() {
					ui.Text(c, "Action Dock · Highlight · Copy · Format · Share", text.Style{Size: 12}).Fg(fg)
				})
		})
	})
	if err != nil {
		tb.Fatalf("stage35 progGlass NewTestView(%s): %v", backend, err)
	}
	s.tv = tv
	tv.StepFrame(0)
	return s
}

func (s *stage35ProgressiveGlassScenario) step(i int) {
	ts := time.Duration(i+1) * 8 * time.Millisecond
	dy := 22.0
	if i&64 != 0 {
		dy = -22.0
	}
	s.tv.SendEvent(input.SurfaceEvent{
		Kind: input.PointerScroll, X: 640, Y: 400, DY: dy,
		Precise: true, ScrollPhase: input.ScrollPhaseChanged, Timestamp: ts,
	})
	s.tv.StepFrame(8 * time.Millisecond)
}

// ---------------------------------------------------------------------------
// 5. MATH FORMULA CANVAS (48 dense Bezier FillPath/StrokePath cards panning)
// ---------------------------------------------------------------------------

type stage35MathFormulaScenario struct {
	tv         *uitest.TestView
	rootBuilds int
	scrollSt   *ui.ScrollState
}

func newStage35MathFormulaScenario(tb testing.TB, backend string, rec *probe.Recorder) *stage35MathFormulaScenario {
	tb.Helper()
	s := &stage35MathFormulaScenario{
		scrollSt: ui.NewScrollState(),
	}
	var pb paint.PathBuilder
	type formulaGeom struct {
		fills   []paint.PathCmd
		strokes []paint.PathCmd
	}
	variants := make([]formulaGeom, 5)
	for v := range variants {
		variants[v].fills, variants[v].strokes = stage35AppendFormulaPaths(&pb, v)
	}
	bgRoot, bgCard, fg := ui.Hex(0x0A0F1C), ui.Hex(0x162033), ui.Hex(0xF1F5F9)
	pathColor := paint.Hex(0x38BDF8)
	strokeColor := paint.Hex(0xE2E8F0)

	tv, err := stage3NewView(backend, rec, func(c *ui.Ctx) {
		s.rootBuilds++
		ui.Col(c).Size(ui.Fill, ui.Fill).Bg(bgRoot).Body(func() {
			ui.Row(c.KeyStr("bar")).Size(ui.Fill, ui.Px(46)).Bg(ui.Hex(0x0F172A)).
				Pad(ui.Edge{Left: 24, Top: 13}).
				Body(func() {
					ui.Text(c, "Stage 3.5 — 48 Dense Cubic/Quad Bezier Math Formula Cards", text.Style{Size: 15, Weight: 600}).Fg(fg)
				})
			ui.Col(c.KeyStr("formulaScroll")).Size(ui.Fill, ui.Fill).Clip(ui.ClipRect).
				ScrollState(s.scrollSt, ui.ScrollOpts{Axes: ui.ScrollVertical}).
				Pad(ui.Edge{Left: 180, Right: 180, Top: 16, Bottom: 16}).Gap(12).
				Body(func() {
					for i := range 48 {
						g := variants[i%len(variants)]
						ui.Row(c.KeyInt(i)).Size(ui.Fill, ui.Px(88)).Bg(bgCard).Radius(12).
							Border(ui.Border{Width: 1, Color: ui.Hex(0x243249)}).
							Pad(ui.Edge{Left: 18, Right: 18, Top: 10}).Gap(18).
							Draw(func(p *paint.Painter, _ geom.RectF) {
								p.PushTranslate(420, 8)
								p.FillPath(g.fills, paint.FillNonZero, pathColor)
								p.StrokePath(g.strokes, 2.0, strokeColor)
								p.PopTransform()
							}).
							Body(func() {
								ui.Col(c.KeyInt(1000+i)).Size(ui.Px(380), ui.Fill).Gap(4).Body(func() {
									ui.Text(c, fmt.Sprintf("Equation (%d): Variational Energy Integral", i+1), text.Style{Size: 13, Weight: 600}).Fg(fg)
									ui.Text(c, "Cubic + quadratic Bezier glyph outlines, summation, & curve plot", text.Style{Size: 11}).Fg(ui.Hex(0x94A3B8))
								})
							})
					}
				})
		})
	})
	if err != nil {
		tb.Fatalf("stage35 mathFormula NewTestView(%s): %v", backend, err)
	}
	s.tv = tv
	tv.StepFrame(0)
	return s
}

func (s *stage35MathFormulaScenario) step(i int) {
	ts := time.Duration(i+1) * 8 * time.Millisecond
	dy := 24.0
	if i&64 != 0 {
		dy = -24.0
	}
	s.tv.SendEvent(input.SurfaceEvent{
		Kind: input.PointerScroll, X: 640, Y: 400, DY: dy,
		Precise: true, ScrollPhase: input.ScrollPhaseChanged, Timestamp: ts,
	})
	s.tv.StepFrame(8 * time.Millisecond)
}

// ---------------------------------------------------------------------------
// 6. CJK ATLAS SCROLL (High-diversity U+4E00..U+9FFF multi-size/weight scroll)
// ---------------------------------------------------------------------------

type stage35CJKAtlasScenario struct {
	tv         *uitest.TestView
	rootBuilds int
	scrollSt   *ui.ScrollState
}

func newStage35CJKAtlasScenario(tb testing.TB, backend string, rec *probe.Recorder) *stage35CJKAtlasScenario {
	tb.Helper()
	s := &stage35CJKAtlasScenario{
		scrollSt: ui.NewScrollState(),
	}
	texts := make([]string, 120)
	for i := range texts {
		texts[i] = stage35CJKParagraph(i)
	}
	sizes := [4]float32{13, 15, 18, 21}
	weights := [4]int{400, 500, 600, 700}
	bgRoot, bgCard, fg := ui.Hex(0x0A0F1C), ui.Hex(0x162033), ui.Hex(0xF8FAFC)

	tv, err := stage3NewView(backend, rec, func(c *ui.Ctx) {
		s.rootBuilds++
		ui.Col(c).Size(ui.Fill, ui.Fill).Bg(bgRoot).Body(func() {
			ui.Row(c.KeyStr("bar")).Size(ui.Fill, ui.Px(46)).Bg(ui.Hex(0x0F172A)).
				Pad(ui.Edge{Left: 24, Top: 13}).
				Body(func() {
					ui.Text(c, "Stage 3.5 — High-Diversity CJK Glyph Atlas Scroll (120 Blocks)", text.Style{Size: 15}).Fg(fg)
				})
			ui.Col(c.KeyStr("cjkScroll")).Size(ui.Fill, ui.Fill).Clip(ui.ClipRect).
				ScrollState(s.scrollSt, ui.ScrollOpts{Axes: ui.ScrollVertical}).
				Pad(ui.Edge{Left: 120, Right: 120, Top: 16, Bottom: 16}).Gap(10).
				Body(func() {
					for i := range texts {
						st := text.Style{Size: sizes[i%4], Weight: weights[(i/2)%4], Italic: i%5 == 0, LineHeight: 1.45}
						ui.Box(c.KeyInt(i)).Size(ui.Fill, ui.Hug).Bg(bgCard).Radius(8).
							Border(ui.Border{Width: 1, Color: ui.Hex(0x243249)}).
							Pad(ui.Edge{Left: 16, Right: 16, Top: 12, Bottom: 12}).
							Body(func() { ui.Text(c, texts[i], st).Fg(fg) })
					}
				})
		})
	})
	if err != nil {
		tb.Fatalf("stage35 cjkAtlas NewTestView(%s): %v", backend, err)
	}
	s.tv = tv
	tv.StepFrame(0)
	return s
}

func (s *stage35CJKAtlasScenario) step(i int) {
	ts := time.Duration(i+1) * 8 * time.Millisecond
	dy := 28.0
	if i&64 != 0 {
		dy = -28.0
	}
	s.tv.SendEvent(input.SurfaceEvent{
		Kind: input.PointerScroll, X: 640, Y: 400, DY: dy,
		Precise: true, ScrollPhase: input.ScrollPhaseChanged, Timestamp: ts,
	})
	s.tv.StepFrame(8 * time.Millisecond)
}

// ---------------------------------------------------------------------------
// 7. CANVAS GLASS PAN (2,400 interactive cards + pan layer + BackdropBlur HUD)
// ---------------------------------------------------------------------------

type stage35CanvasPanScenario struct {
	tv         *uitest.TestView
	rootBuilds int
	panX       *ui.State[float32]
	panY       *ui.State[float32]
}

func newStage35CanvasPanScenario(tb testing.TB, backend string, rec *probe.Recorder) *stage35CanvasPanScenario {
	tb.Helper()
	const (
		cols  = 60
		rows  = 40
		cardW = 180
		cardH = 96
		gap   = 14
	)
	s := &stage35CanvasPanScenario{
		panX: ui.NewState(float32(-120)),
		panY: ui.NewState(float32(-90)),
	}
	bgRoot := ui.Hex(0x0A0F1C)
	bgCard := ui.Hex(0x162033)
	bdCard := ui.Hex(0x243249)
	fg := ui.Hex(0xF8FAFC)
	muted := ui.Hex(0x94A3B8)

	titles := make([]string, cols*rows)
	for i := range titles {
		titles[i] = fmt.Sprintf("Node #%04d · Stage", i+1)
	}

	tv, err := stage3NewView(backend, rec, func(c *ui.Ctx) {
		s.rootBuilds++
		px := ui.StateFloat(c, s.panX)
		py := ui.StateFloat(c, s.panY)
		ui.ZStack(c).Size(ui.Fill, ui.Fill).Bg(bgRoot).Clip(ui.ClipRect).Body(func() {
			ui.Col(c.KeyStr("panCanvas")).Size(ui.Px(cols*(cardW+gap)), ui.Px(rows*(cardH+gap))).
				Translate(px, py).Gap(gap).
				Body(func() {
					for r := range rows {
						ui.Row(c.KeyInt(10000+r)).Size(ui.Fill, ui.Px(cardH)).Gap(gap).Body(func() {
							for col := range cols {
								idx := r*cols + col
								ui.Col(c.KeyInt(idx)).Size(ui.Px(cardW), ui.Px(cardH)).
									Bg(bgCard).Radius(10).Border(ui.Border{Width: 1, Color: bdCard}).
									Pad(ui.Edge{Left: 12, Right: 12, Top: 10, Bottom: 10}).Gap(4).
									Cursor(input.CursorPointer).OnClick(stage3NoopClick).
									Body(func() {
										ui.Text(c, titles[idx], text.Style{Size: 12, Weight: 600}).Fg(fg)
										ui.Text(c, "Spatial grid + GPU pan node", text.Style{Size: 10}).Fg(muted)
									})
							}
						})
					}
				})

			ui.Row(c.KeyStr("canvasHud")).Size(ui.Px(540), ui.Px(48)).Pos(370, 16).
				Bg(ui.RGBA(0.06, 0.09, 0.16, 0.62)).Radius(22).CornerStyle(ui.CornerContinuous).
				Blur(ui.Blur{Radius: 14, Backdrop: true, Progressive: true, DirY: 1, StartFrac: 0.1}).
				Shadow(ui.Shadow{Color: ui.RGBA(0, 0, 0, 0.35), Blur: 16, OffsetY: 6}).
				Border(ui.Border{Width: 1, Color: ui.RGBA(1, 1, 1, 0.18)}).
				Pad(ui.Edge{Left: 18, Right: 18, Top: 14}).Gap(12).
				Body(func() {
					ui.Text(c, "Stage 3.5 — 2,400 Card Infinite Canvas + Glass HUD", text.Style{Size: 13, Weight: 600}).Fg(fg)
					ui.Spacer(c)
					ui.Text(c, "O(dirty) Gate", text.Style{Size: 11}).Fg(ui.Hex(0x38BDF8))
				})
		})
	})
	if err != nil {
		tb.Fatalf("stage35 canvasPan NewTestView(%s): %v", backend, err)
	}
	s.tv = tv
	tv.StepFrame(0)
	return s
}

func (s *stage35CanvasPanScenario) step(i int) {
	phase := float32(i % 120)
	if phase >= 60 {
		phase = 120 - phase
	}
	s.panX.Set(-60 - phase*6)
	s.panY.Set(-40 - phase*4)
	px := float64(220 + (i*37)%820)
	py := float64(130 + (i*29)%540)
	s.tv.SendEvent(input.SurfaceEvent{
		Kind:      input.PointerMove,
		X:         px,
		Y:         py,
		Timestamp: time.Duration(i+1) * 8 * time.Millisecond,
	})
	s.tv.StepFrame(8 * time.Millisecond)
}

// ---------------------------------------------------------------------------
// 8. SCROLL CHOREOGRAPHY (200 cards + scroll-linked collapsing glass header)
// ---------------------------------------------------------------------------

type stage35ScrollChoreoScenario struct {
	tv         *uitest.TestView
	rootBuilds int
	scrollSt   *ui.ScrollState
}

func newStage35ScrollChoreoScenario(tb testing.TB, backend string, rec *probe.Recorder) *stage35ScrollChoreoScenario {
	tb.Helper()
	s := &stage35ScrollChoreoScenario{
		scrollSt: ui.NewScrollState(),
	}
	paras := make([]string, 200)
	spans := make([]string, 200)
	for i := range paras {
		paras[i], spans[i] = stage35RichParagraphAndSpans(i)
	}
	bgRoot := ui.Hex(0x0A0F1C)
	bgCardA := ui.Hex(0x162033)
	bgCardB := ui.Hex(0x1E293B)
	fg := ui.Hex(0xF8FAFC)
	muted := ui.Hex(0x94A3B8)
	accentA := ui.Hex(0x38BDF8)
	accentB := ui.Hex(0xA855F7)

	tv, err := stage3NewView(backend, rec, func(c *ui.Ctx) {
		s.rootBuilds++
		ui.ZStack(c).Size(ui.Fill, ui.Fill).Bg(bgRoot).Body(func() {
			ui.Col(c.KeyStr("choreoScroll")).Size(ui.Fill, ui.Fill).Clip(ui.ClipRect).
				ScrollState(s.scrollSt, ui.ScrollOpts{Axes: ui.ScrollVertical}).
				Pad(ui.Edge{Left: 180, Right: 180, Top: 96, Bottom: 80}).Gap(12).
				Body(func() {
					for i := range paras {
						ui.Box(c.KeyInt(i)).Size(ui.Fill, ui.Hug).
							Bg(ui.Mix(c, bgCardA, bgCardB, ui.F(float32(i%5)*0.2))).
							Radius(10).Border(ui.Border{Width: 1, Color: ui.Hex(0x243249)}).
							Pad(ui.Edge{Left: 16, Right: 16, Top: 12, Bottom: 12}).
							Body(func() {
								ui.Text(c, paras[i], text.Style{Size: 13, LineHeight: 1.42}).
									TextOpts(ui.TextOpts{Spans: spans[i]}).Fg(fg)
							})
					}
				})

			// Scroll-linked collapsing glass header + progress bar + Oklab accent driven purely via L1 Expr DAG.
			frac := s.scrollSt.ProgressY(c)
			badgeCol := ui.Mix(c, accentA, accentB, frac)

			ui.Col(c.KeyStr("choreoHeader")).Size(ui.Px(840), ui.Px(72)).Pos(220, 14).
				TransformOrigin(0.5, 0).
				ScaleXY(ui.F(1), frac.Remap(c, 0, 1, 1.0, 50.0/72.0)).
				Opacity(frac.Remap(c, 0, 1, 1.0, 0.82)).
				Bg(ui.RGBA(0.06, 0.09, 0.16, 0.65)).Radius(18).CornerStyle(ui.CornerContinuous).
				Blur(ui.Blur{Radius: 14, Backdrop: true}).
				Border(ui.Border{Width: 1, Color: ui.RGBA(1, 1, 1, 0.18)}).
				Pad(ui.Edge{Left: 20, Right: 20, Top: 10, Bottom: 8}).Gap(6).
				Body(func() {
					ui.Row(c.KeyStr("hdrTop")).Size(ui.Fill, ui.Hug).Gap(10).Align(ui.AlignStart, ui.AlignCenter).Body(func() {
						ui.Text(c, "Stage 3.5 — Scroll Choreography Header", text.Style{Size: 14, Weight: 600}).Fg(fg)
						ui.Spacer(c)
						ui.Box(c.KeyStr("stickyBadge")).Size(ui.Px(84), ui.Px(20)).
							Translate(frac.Remap(c, 0, 1, 0, -24), ui.F(0)).
							Bg(badgeCol).Radius(10).Pad(ui.Edge{Left: 10, Top: 3}).
							Body(func() {
								ui.Text(c, "Scroll DAG", text.Style{Size: 10, Weight: 700}).Fg(bgRoot)
							})
						ui.Text(c, "200 cards", text.Style{Size: 11}).Fg(muted)
					})
					ui.Box(c.KeyStr("progressTrack")).Size(ui.Px(800), ui.Px(4)).Bg(ui.RGBA(1, 1, 1, 0.12)).Radius(2).Body(func() {
						ui.Box(c.KeyStr("progressFill")).Size(ui.Px(800), ui.Px(4)).
							TransformOrigin(0, 0.5).
							ScaleXY(frac.Remap(c, 0, 1, 0.15, 1.0), ui.F(1)).
							Bg(badgeCol).Radius(2)
					})
				})
		})
	})
	if err != nil {
		tb.Fatalf("stage35 scrollChoreo NewTestView(%s): %v", backend, err)
	}
	s.tv = tv
	tv.StepFrame(0)
	return s
}

func (s *stage35ScrollChoreoScenario) step(i int) {
	ts := time.Duration(i+1) * 8 * time.Millisecond
	dy := 32.0
	if i&64 != 0 {
		dy = -32.0
	}
	s.tv.SendEvent(input.SurfaceEvent{
		Kind: input.PointerScroll, X: 640, Y: 420, DY: dy,
		Precise: true, ScrollPhase: input.ScrollPhaseChanged, Timestamp: ts,
	})
	s.tv.StepFrame(8 * time.Millisecond)
}

type stage35LongDocSourceScenario struct {
	tv         *uitest.TestView
	rootBuilds int
	src        *ui.TextSource
	scrollSt   *ui.ScrollState
	editOff    int
	pendingDel int
}

func newStage35LongDocSourceScenario(tb testing.TB, backend string, rec *probe.Recorder, docKB int) *stage35LongDocSourceScenario {
	tb.Helper()
	seed := stage35LongDocSeed(max(docKB, 8) * 1024)
	mid := len(seed) / 2
	editOff := mid
	if rel := strings.Index(seed[mid:], "In complex"); rel >= 0 {
		editOff = mid + rel
	}
	s := &stage35LongDocSourceScenario{
		src:      ui.NewTextSource(seed),
		scrollSt: ui.NewScrollState(),
		editOff:  editOff,
	}
	bgRoot, bgPaper, bgRail := ui.Hex(0x0A0F1C), ui.Hex(0x111827), ui.Hex(0x0F172A)
	fg, muted := ui.Hex(0xF1F5F9), ui.Hex(0x94A3B8)

	tv, err := stage3NewView(backend, rec, func(c *ui.Ctx) {
		s.rootBuilds++
		ui.Col(c).Size(ui.Fill, ui.Fill).Bg(bgRoot).Body(func() {
			ui.Row(c.KeyStr("top")).Size(ui.Fill, ui.Px(46)).Bg(bgRail).
				Pad(ui.Edge{Left: 20, Right: 20, Top: 12}).Gap(12).
				Body(func() {
					ui.Text(c, fmt.Sprintf("Stage 3.5 — Piece-Table TextDocument (%d KiB)", docKB), text.Style{Size: 14}).Fg(fg)
					ui.Spacer(c)
					ui.Text(c, "O(log P) Mid-Doc Edit + Fenwick Height", text.Style{Size: 12}).Fg(muted)
				})
			ui.Col(c.KeyStr("docScroll")).Size(ui.Fill, ui.Fill).Clip(ui.ClipRect).
				ScrollState(s.scrollSt, ui.ScrollOpts{Axes: ui.ScrollVertical}).
				Pad(ui.Edge{Left: 32, Right: 32, Top: 20, Bottom: 20}).
				Body(func() {
					ui.Box(c.KeyStr("longEditor")).Size(ui.Px(760), ui.Hug).RelayoutBoundary().
						Bg(bgPaper).Radius(12).Border(ui.Border{Width: 1, Color: ui.Hex(0x243249)}).
						Pad(ui.Edge{Left: 28, Top: 24, Right: 28, Bottom: 24}).
						Body(func() {
							ui.TextDocument(c, s.src, text.Style{Size: 15, LineHeight: 1.46}).Fg(fg)
						})
				})
		})
	})
	if err != nil {
		tb.Fatalf("stage35 longDocSource NewTestView(%s): %v", backend, err)
	}
	s.tv = tv
	tv.StepFrame(0)
	_, ch := s.scrollSt.ContentSize()
	_, vh := s.scrollSt.ViewportSize()
	s.scrollSt.ScrollTo(0, max(ch/2-vh/3, 0))
	tv.StepFrame(4 * time.Millisecond)
	return s
}

func (s *stage35LongDocSourceScenario) step(i int) {
	var ins string
	switch i % 4 {
	case 0:
		ins = "han"
	case 1:
		ins = "汉字"
	case 2:
		ins = "xy"
	default:
		ins = "ok "
	}
	if s.pendingDel > 120 {
		s.src.Edit(s.editOff, s.pendingDel, "")
		s.pendingDel = 0
	} else {
		s.src.Edit(s.editOff+s.pendingDel, 0, ins)
		s.pendingDel += len(ins)
	}
	s.src.Touch()
	s.tv.StepFrame(8 * time.Millisecond)
}

// ---------------------------------------------------------------------------
// WAVE 3 SCENARIOS (P3.1, P3.2, P6.1, P6.2)
// ---------------------------------------------------------------------------

// 10. VECTOR ZOOM CURVES (P3.1: 120 distinct multi-curve Bezier items @ live zoom+rot)

type stage35VectorZoomItem struct {
	fills   []paint.PathCmd
	strokes []paint.PathCmd
	colFill paint.Color
	colStrk paint.Color
}

func stage35BuildVectorZoomItems(n int) []stage35VectorZoomItem {
	items := make([]stage35VectorZoomItem, n)
	var pb paint.PathBuilder
	for i := range items {
		ang := float32(i) * 0.37
		rx := 14 + float32(i%7)*1.4
		ry := 10 + float32(i%5)*1.6
		k := float32(0.55)

		// Closed 14-segment multi-curve emblem (MoveTo + 6 Cubics + 6 Quads + Close).
		pb.Reset()
		pb.MoveTo(0, -ry)
		for seg := range 6 {
			a0 := float64(seg)*math.Pi/3.0 + float64(ang)*0.1
			a1 := float64(seg+1)*math.Pi/3.0 + float64(ang)*0.1
			x0, y0 := float32(math.Sin(a0))*rx, -float32(math.Cos(a0))*ry
			x1, y1 := float32(math.Sin(a1))*rx, -float32(math.Cos(a1))*ry
			pb.CubicTo(
				x0*(1+k*0.35)+float32(seg), y0*(1-k*0.25),
				x1*(1-k*0.25), y1*(1+k*0.35)-float32(seg%3),
				x1, y1,
			)
		}
		for seg := range 6 {
			a := float64(seg)*math.Pi/3.0 + 0.4
			qx := float32(math.Cos(a)) * (rx * 0.48)
			qy := float32(math.Sin(a)) * (ry * 0.48)
			pb.QuadTo(qx*1.4, qy*0.6, qx, qy)
		}
		pb.Close()
		fills := append([]paint.PathCmd(nil), pb.Commands()...)

		// Stroked 10-segment cubic + quadratic wave ribbon.
		pb.Reset()
		pb.MoveTo(-rx, ry*0.6)
		for seg := range 5 {
			t0 := float32(seg) / 5.0
			t1 := float32(seg+1) / 5.0
			sx0 := -rx + t0*rx*2
			sx1 := -rx + t1*rx*2
			sy0 := float32(math.Sin(float64(seg+i)*0.7)) * (ry * 0.45)
			sy1 := float32(math.Cos(float64(seg+i)*0.7)) * (ry * 0.45)
			pb.CubicTo((sx0+sx1)*0.5, sy0-6, (sx0+sx1)*0.5, sy1+6, sx1, sy1)
		}
		for seg := range 5 {
			t1 := float32(seg+1) / 5.0
			sx1 := rx - t1*rx*2
			sy1 := float32(math.Sin(float64(seg+i)*0.9)) * (ry * 0.35)
			pb.QuadTo(sx1*0.9, -sy1*1.3, sx1, sy1)
		}
		strokes := append([]paint.PathCmd(nil), pb.Commands()...)

		items[i] = stage35VectorZoomItem{
			fills:   fills,
			strokes: strokes,
			colFill: paint.RGBA(0.22+0.55*float32(i%5)/4.0, 0.45+0.4*float32((i/3)%4)/3.0, 0.85, 0.88),
			colStrk: paint.RGBA(0.92, 0.95, 1.0-0.35*float32(i%4)/3.0, 0.92),
		}
	}
	return items
}

type stage35VectorZoomScenario struct {
	tv         *uitest.TestView
	rootBuilds int
	zoomStep   *ui.State[int]
}

func newStage35VectorZoomScenario(tb testing.TB, backend string, rec *probe.Recorder) *stage35VectorZoomScenario {
	tb.Helper()
	items := stage35BuildVectorZoomItems(120)
	s := &stage35VectorZoomScenario{
		zoomStep: ui.NewState(0),
	}
	bgRoot, fg, muted := ui.Hex(0x0A0F1C), ui.Hex(0xF8FAFC), ui.Hex(0x94A3B8)

	tv, err := stage3NewView(backend, rec, func(c *ui.Ctx) {
		s.rootBuilds++
		ui.Col(c).Size(ui.Fill, ui.Fill).Bg(bgRoot).Body(func() {
			ui.Row(c.KeyStr("bar")).Size(ui.Fill, ui.Px(44)).Bg(ui.Hex(0x0F172A)).
				Pad(ui.Edge{Left: 24, Right: 24, Top: 12}).Gap(12).
				Body(func() {
					ui.Text(c, "Stage 3.5 — P3.1 Vector Zoom Curves (120 Items × 24 Cubics/Quads)", text.Style{Size: 14, Weight: 600}).Fg(fg)
					ui.Spacer(c)
					ui.Text(c, "Live 0.55x–2.8x Scale + Rotate", text.Style{Size: 12}).Fg(muted)
				})
			ui.Scope(c, func(c *ui.Ctx) {
				step := s.zoomStep.Get(c)
				phase := step % 24
				if phase >= 12 {
					phase = 24 - phase
				}
				u := float32(phase) / 12.0
				sc := float32(0.55 + (2.8-0.55)*u)
				rotRad := float32((-12.0 + 24.0*float64(u)) * math.Pi / 180.0)
				ui.Box(c.KeyStr("vecCanvas")).Size(ui.Fill, ui.Fill).Clip(ui.ClipRect).
					Draw(func(p *paint.Painter, _ geom.RectF) {
						const (
							cols  = 12
							cellW = 96.0
							cellH = 68.0
						)
						for idx := range items {
							it := &items[idx]
							col := idx % cols
							row := idx / cols
							cx := float32(72 + col*cellW)
							cy := float32(48 + row*cellH)
							p.PushTranslate(cx, cy)
							p.PushScale(sc, sc)
							p.PushRotate(rotRad)
							p.FillPath(it.fills, paint.FillNonZero, it.colFill)
							p.StrokePath(it.strokes, 1.8, it.colStrk)
							p.PopTransform()
							p.PopTransform()
							p.PopTransform()
						}
					})
			})
		})
	})
	if err != nil {
		tb.Fatalf("stage35 vectorZoom NewTestView(%s): %v", backend, err)
	}
	s.tv = tv
	tv.StepFrame(0)
	return s
}

func (s *stage35VectorZoomScenario) step(i int) {
	s.zoomStep.Set(i + 1)
	s.tv.StepFrame(8 * time.Millisecond)
}

// 11. ZOOM ROTATE GLYPH CANVAS (P3.2: 24 floating typography cards @ live Scale + Rotate)

type stage35ZoomGlyphScenario struct {
	tv         *uitest.TestView
	rootBuilds int
	zoomedIn   *ui.State[bool]
}

func newStage35ZoomGlyphScenario(tb testing.TB, backend string, rec *probe.Recorder) *stage35ZoomGlyphScenario {
	tb.Helper()
	s := &stage35ZoomGlyphScenario{
		zoomedIn: ui.NewState(false),
	}
	cards := make([]string, 24)
	for i := range cards {
		cards[i] = fmt.Sprintf("卡片 %02d · GPU Bezier 文本缩放旋转 α²+β²=γ² — Resolution-independent crisp outlines across 0.45x–3.2x zoom.", i+1)
	}
	zoomSpec := motion.TransitionSpec{Duration: 360 * time.Millisecond, Bezier: motion.EaseInOut}
	bgRoot, bgCard, bd, fg, muted := ui.Hex(0x0A0F1C), ui.Hex(0x162033), ui.Hex(0x2B3B55), ui.Hex(0xF8FAFC), ui.Hex(0x94A3B8)

	tv, err := stage3NewView(backend, rec, func(c *ui.Ctx) {
		s.rootBuilds++
		ui.ZStack(c).Size(ui.Fill, ui.Fill).Bg(bgRoot).Clip(ui.ClipRect).Body(func() {
			ui.Scope(c, func(c *ui.Ctx) {
				target := float32(0)
				if s.zoomedIn.Get(c) {
					target = 1
				}
				t := ui.Transition(c, target, zoomSpec)
				sc := ui.Lerp(c, 0.45, 3.2, t)
				rotRad := ui.Lerp(c, float32(-14.0*math.Pi/180.0), float32(14.0*math.Pi/180.0), t)

				ui.Wrap(c.KeyStr("glyphCanvas")).Size(ui.Px(1120), ui.Px(680)).Pos(80, 60).
					TransformOrigin(0.5, 0.5).Scale(sc).Rotate(rotRad).Gap(12).
					Body(func() {
						for i := range cards {
							ui.Col(c.KeyInt(i)).Size(ui.Px(268), ui.Px(102)).Bg(bgCard).Radius(12).
								Border(ui.Border{Width: 1, Color: bd}).
								Pad(ui.Edge{Left: 12, Right: 12, Top: 10, Bottom: 10}).Gap(4).
								Body(func() {
									ui.Text(c, fmt.Sprintf("Note #%02d — Typographic Node", i+1), text.Style{Size: 13, Weight: 600}).Fg(fg)
									ui.Text(c, cards[i], text.Style{Size: 11, LineHeight: 1.38}).Fg(muted).
										TextOpts(ui.TextOpts{MaxLines: 3, Truncate: ui.TruncateEnd})
								})
						}
					})
			})
		})
	})
	if err != nil {
		tb.Fatalf("stage35 zoomGlyph NewTestView(%s): %v", backend, err)
	}
	s.tv = tv
	tv.StepFrame(0)
	s.zoomedIn.Set(true)
	tv.StepFrame(4 * time.Millisecond)
	return s
}

func (s *stage35ZoomGlyphScenario) step(i int) {
	if i > 0 && i%30 == 0 {
		s.zoomedIn.Set(!s.zoomedIn.Peek())
	}
	s.tv.StepFrame(8 * time.Millisecond)
}

// 12. PARALLEL GRID REFLOW (P6.2: 240 independent multi-line cards reflowing & re-wrapping)

type stage35GridReflowScenario struct {
	tv         *uitest.TestView
	rootBuilds int
	wide       *ui.State[bool]
	scrollSt   *ui.ScrollState
}

func newStage35GridReflowScenario(tb testing.TB, backend string, rec *probe.Recorder) *stage35GridReflowScenario {
	tb.Helper()
	s := &stage35GridReflowScenario{
		wide:     ui.NewState(true),
		scrollSt: ui.NewScrollState(),
	}
	bodies := make([]string, 240)
	for i := range bodies {
		bodies[i] = fmt.Sprintf("Card %03d summary: mixed 中文排版 and English metrics force multi-line paragraph wrapping on container resize.", i+1)
	}
	bgRoot, bgCard, bd, fg, muted, acc := ui.Hex(0x0A0F1C), ui.Hex(0x162033), ui.Hex(0x243249), ui.Hex(0xF8FAFC), ui.Hex(0x94A3B8), ui.Hex(0x38BDF8)

	tv, err := stage3NewView(backend, rec, func(c *ui.Ctx) {
		s.rootBuilds++
		ui.Col(c).Size(ui.Fill, ui.Fill).Bg(bgRoot).Body(func() {
			ui.Row(c.KeyStr("bar")).Size(ui.Fill, ui.Px(44)).Bg(ui.Hex(0x0F172A)).
				Pad(ui.Edge{Left: 24, Right: 24, Top: 12}).Gap(12).
				Body(func() {
					ui.Text(c, "Stage 3.5 — P6.2 Parallel Grid Reflow (240 Cards)", text.Style{Size: 14, Weight: 600}).Fg(fg)
					ui.Spacer(c)
					ui.Text(c, "Width 1220 <-> 960 Subtree Layout + Text Wrap", text.Style{Size: 12}).Fg(muted)
				})
			ui.Col(c.KeyStr("gridScroll")).Size(ui.Fill, ui.Fill).Clip(ui.ClipRect).
				ScrollState(s.scrollSt, ui.ScrollOpts{Axes: ui.ScrollVertical}).
				Pad(ui.Edge{Left: 20, Right: 20, Top: 16, Bottom: 16}).
				Body(func() {
					ui.Scope(c, func(c *ui.Ctx) {
						gridW := float32(960)
						cardW := float32(226)
						if s.wide.Get(c) {
							gridW = 1220
							cardW = 188
						}
						ui.Wrap(c.KeyStr("wrapGrid")).Size(ui.Px(gridW), ui.Hug).Gap(10).Body(func() {
							for i := range bodies {
								ui.Col(c.KeyInt(i)).Size(ui.Px(cardW), ui.Hug).Bg(bgCard).Radius(10).
									Border(ui.Border{Width: 1, Color: bd}).
									Pad(ui.Edge{Left: 12, Right: 12, Top: 10, Bottom: 10}).Gap(6).
									Body(func() {
										ui.Row(c.KeyInt(1000+i)).Size(ui.Fill, ui.Hug).Gap(6).Body(func() {
											ui.Text(c, fmt.Sprintf("Item #%03d", i+1), text.Style{Size: 12, Weight: 600}).Fg(fg)
											ui.Spacer(c)
											ui.Box(c.KeyInt(2000+i)).Size(ui.Px(34), ui.Px(14)).Bg(acc).Radius(7)
										})
										ui.Text(c, bodies[i], text.Style{Size: 11, LineHeight: 1.38}).Fg(muted)
									})
							}
						})
					})
				})
		})
	})
	if err != nil {
		tb.Fatalf("stage35 gridReflow NewTestView(%s): %v", backend, err)
	}
	s.tv = tv
	tv.StepFrame(0)
	return s
}

func (s *stage35GridReflowScenario) step(i int) {
	s.wide.Set(i%2 != 0)
	s.tv.StepFrame(8 * time.Millisecond)
}

// 13. STALL MOTION ISOLATION (P6.1: 120Hz scroll burst across 15ms L2 rebuild stall)

type stage35StallIsolationScenario struct {
	tv         *uitest.TestView
	rootBuilds int
	scrollSt   *ui.ScrollState
	stallTick  *ui.State[int]
	stallArmed bool
	maxFrameNs int64
	dropped    int
}

func newStage35StallIsolationScenario(tb testing.TB, backend string, rec *probe.Recorder) *stage35StallIsolationScenario {
	tb.Helper()
	s := &stage35StallIsolationScenario{
		scrollSt:  ui.NewScrollState(),
		stallTick: ui.NewState(0),
	}
	paras := make([]string, 120)
	spans := make([]string, 120)
	for i := range paras {
		paras[i], spans[i] = stage35RichParagraphAndSpans(i)
	}
	bgRoot, bgCard, fg, acc := ui.Hex(0x0A0F1C), ui.Hex(0x162033), ui.Hex(0xF1F5F9), ui.Hex(0x38BDF8)

	tv, err := stage3NewView(backend, rec, func(c *ui.Ctx) {
		s.rootBuilds++
		ui.ZStack(c).Size(ui.Fill, ui.Fill).Bg(bgRoot).Body(func() {
			ui.Col(c.KeyStr("docScroll")).Size(ui.Fill, ui.Fill).Clip(ui.ClipRect).
				ScrollState(s.scrollSt, ui.ScrollOpts{Axes: ui.ScrollVertical}).
				Pad(ui.Edge{Left: 200, Right: 200, Top: 74, Bottom: 40}).Gap(12).
				Body(func() {
					for i := range paras {
						ui.Box(c.KeyInt(i)).Size(ui.Fill, ui.Hug).Bg(bgCard).Radius(10).
							Border(ui.Border{Width: 1, Color: ui.Hex(0x243249)}).
							Pad(ui.Edge{Left: 16, Right: 16, Top: 12, Bottom: 12}).
							Body(func() {
								ui.Text(c, paras[i], text.Style{Size: 14, LineHeight: 1.43}).
									TextOpts(ui.TextOpts{Spans: spans[i]}).Fg(fg)
							})
					}
				})

			ui.Scope(c, func(c *ui.Ctx) {
				tick := s.stallTick.Get(c)
				if s.stallArmed && tick > 0 {
					time.Sleep(15 * time.Millisecond)
				}
				ui.Row(c.KeyStr("stallHud")).Size(ui.Px(540), ui.Px(46)).Pos(370, 14).
					Bg(ui.RGBA(0.06, 0.09, 0.16, 0.72)).Radius(18).
					Border(ui.Border{Width: 1, Color: ui.RGBA(1, 1, 1, 0.18)}).
					Pad(ui.Edge{Left: 18, Right: 18, Top: 13}).Gap(12).
					Body(func() {
						ui.Text(c, "Stage 3.5 — P6.1 Motion Isolation", text.Style{Size: 13, Weight: 600}).Fg(fg)
						ui.Spacer(c)
						ui.Box(c.KeyStr("tickBar")).Size(ui.Px(float32(36+(tick%6)*8)), ui.Px(14)).Bg(acc).Radius(7)
					})
			})
		})
	})
	if err != nil {
		tb.Fatalf("stage35 stallIsolation NewTestView(%s): %v", backend, err)
	}
	s.tv = tv
	tv.Harness.Surface.SetAsyncPipeline(true)
	tv.StepFrame(0)
	s.stallArmed = true
	return s
}

func (s *stage35StallIsolationScenario) step(i int) {
	for f := range 12 {
		t0 := time.Now()
		if f == 6 {
			s.stallTick.Set(s.stallTick.Peek() + 1)
		}
		dy := 22.0
		if (i*12+f)&64 != 0 {
			dy = -22.0
		}
		ts := time.Duration(i*12+f+1) * 8 * time.Millisecond
		s.tv.SendEvent(input.SurfaceEvent{
			Kind: input.PointerScroll, X: 640, Y: 400, DY: dy,
			Precise: true, ScrollPhase: input.ScrollPhaseChanged, Timestamp: ts,
		})
		s.tv.StepFrame(8 * time.Millisecond)
		dt := time.Since(t0)
		if dt.Nanoseconds() > s.maxFrameNs {
			s.maxFrameNs = dt.Nanoseconds()
		}
		if dt > 8333*time.Microsecond {
			s.dropped += int(dt / (8333 * time.Microsecond))
		}
	}
}

// ---------------------------------------------------------------------------
// Fairness & Multi-Backend Verification
// ---------------------------------------------------------------------------

func TestStage35IncipitFairnessAndParity(t *testing.T) {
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
			t.Run("long-doc-edit", func(t *testing.T) {
				if bk == "software" {
					t.Parallel()
				}
				s := newStage35LongDocScenario(t, bk, probe.NewRecorder(true), 64)
				defer s.tv.Close()
				w, h, before := s.tv.Readback()
				stage3AssertNonBlank(t, "longDoc-before", w, h, before)
				for i := range 8 {
					s.step(i)
				}
				if s.rootBuilds != 1 {
					t.Fatalf("longDoc caused unexpected root rebuilds: %d", s.rootBuilds)
				}
				_, _, after := s.tv.Readback()
				stage3AssertPixelsDiffer(t, "longDoc-delta", before, after, w, h)
			})

			t.Run("theme-morph", func(t *testing.T) {
				if bk == "software" {
					t.Parallel()
				}
				s := newStage35ThemeMorphScenario(t, bk, probe.NewRecorder(true))
				defer s.tv.Close()
				w, h, f0 := s.tv.Readback()
				stage3AssertNonBlank(t, "themeMorph-f0", w, h, f0)
				builds0 := s.rootBuilds
				for i := 1; i <= 20; i++ {
					s.step(i)
				}
				if s.rootBuilds != builds0 {
					t.Fatalf("themeMorph rebuilt root during active transition: %d -> %d", builds0, s.rootBuilds)
				}
				_, _, f1 := s.tv.Readback()
				stage3AssertPixelsDiffer(t, "themeMorph-delta", f0, f1, w, h)
			})

			t.Run("desk-page-zoom", func(t *testing.T) {
				if bk == "software" {
					t.Parallel()
				}
				s := newStage35DeskPageScenario(t, bk, probe.NewRecorder(true))
				defer s.tv.Close()
				w, h, f0 := s.tv.Readback()
				stage3AssertNonBlank(t, "deskPage-f0", w, h, f0)
				for i := 1; i <= 16; i++ {
					s.step(i)
				}
				_, _, f1 := s.tv.Readback()
				stage3AssertPixelsDiffer(t, "deskPage-delta", f0, f1, w, h)
			})

			t.Run("progressive-glass-scroll", func(t *testing.T) {
				if bk == "software" {
					t.Parallel()
				}
				s := newStage35ProgressiveGlassScenario(t, bk, probe.NewRecorder(true))
				defer s.tv.Close()
				w, h, f0 := s.tv.Readback()
				stage3AssertNonBlank(t, "progGlass-f0", w, h, f0)
				for i := range 8 {
					s.step(i)
				}
				if s.rootBuilds != 1 {
					t.Fatalf("progGlass caused unexpected root rebuilds: %d", s.rootBuilds)
				}
				if _, sy := s.scrollSt.Offset(); sy <= 0 {
					t.Fatalf("progGlass expected positive scrollY, got %v", sy)
				}
				_, _, f1 := s.tv.Readback()
				stage3AssertPixelsDiffer(t, "progGlass-delta", f0, f1, w, h)
			})

			t.Run("math-formula-canvas", func(t *testing.T) {
				if bk == "software" {
					t.Parallel()
				}
				s := newStage35MathFormulaScenario(t, bk, probe.NewRecorder(true))
				defer s.tv.Close()
				w, h, f0 := s.tv.Readback()
				stage3AssertNonBlank(t, "mathFormula-f0", w, h, f0)
				for i := range 8 {
					s.step(i)
				}
				if s.rootBuilds != 1 {
					t.Fatalf("mathFormula caused unexpected root rebuilds: %d", s.rootBuilds)
				}
				_, _, f1 := s.tv.Readback()
				stage3AssertPixelsDiffer(t, "mathFormula-delta", f0, f1, w, h)
			})

			t.Run("cjk-atlas-scroll", func(t *testing.T) {
				if bk == "software" {
					t.Parallel()
				}
				s := newStage35CJKAtlasScenario(t, bk, probe.NewRecorder(true))
				defer s.tv.Close()
				w, h, f0 := s.tv.Readback()
				stage3AssertNonBlank(t, "cjkAtlas-f0", w, h, f0)
				for i := range 8 {
					s.step(i)
				}
				if s.rootBuilds != 1 {
					t.Fatalf("cjkAtlas caused unexpected root rebuilds: %d", s.rootBuilds)
				}
				_, _, f1 := s.tv.Readback()
				stage3AssertPixelsDiffer(t, "cjkAtlas-delta", f0, f1, w, h)
			})
		})
	}
}

func TestStage35Wave1ScenariosSmoke(t *testing.T) {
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
			t.Run("long-doc-1m", func(t *testing.T) {
				if bk == "software" {
					t.Parallel()
				}
				s := newStage35LongDocScenario(t, bk, probe.NewRecorder(true), 1024)
				defer s.tv.Close()
				w, h, before := s.tv.Readback()
				stage3AssertNonBlank(t, "longDoc1M-before", w, h, before)
				for i := range 4 {
					s.step(i)
				}
				if s.rootBuilds != 1 {
					t.Fatalf("longDoc1M caused unexpected root rebuilds: %d", s.rootBuilds)
				}
				_, _, after := s.tv.Readback()
				stage3AssertPixelsDiffer(t, "longDoc1M-delta", before, after, w, h)
			})

			t.Run("long-doc-1m-source", func(t *testing.T) {
				if bk == "software" {
					t.Parallel()
				}
				s := newStage35LongDocSourceScenario(t, bk, probe.NewRecorder(true), 1024)
				defer s.tv.Close()
				w, h, before := s.tv.Readback()
				stage3AssertNonBlank(t, "longDoc1MSource-before", w, h, before)
				for i := range 4 {
					s.step(i)
				}
				if s.rootBuilds != 1 {
					t.Fatalf("longDoc1MSource caused unexpected root rebuilds: %d", s.rootBuilds)
				}
				_, _, after := s.tv.Readback()
				stage3AssertPixelsDiffer(t, "longDoc1MSource-delta", before, after, w, h)
			})

			t.Run("canvas-glass-pan", func(t *testing.T) {
				if bk == "software" {
					t.Parallel()
				}
				s := newStage35CanvasPanScenario(t, bk, probe.NewRecorder(true))
				defer s.tv.Close()
				w, h, f0 := s.tv.Readback()
				stage3AssertNonBlank(t, "canvasPan-f0", w, h, f0)
				for i := 1; i <= 8; i++ {
					s.step(i)
				}
				if s.rootBuilds != 1 {
					t.Fatalf("canvasPan caused unexpected root rebuilds: %d", s.rootBuilds)
				}
				_, _, f1 := s.tv.Readback()
				stage3AssertPixelsDiffer(t, "canvasPan-delta", f0, f1, w, h)
			})

			t.Run("scroll-choreography", func(t *testing.T) {
				if bk == "software" {
					t.Parallel()
				}
				s := newStage35ScrollChoreoScenario(t, bk, probe.NewRecorder(true))
				defer s.tv.Close()
				w, h, f0 := s.tv.Readback()
				stage3AssertNonBlank(t, "scrollChoreo-f0", w, h, f0)
				for i := range 8 {
					s.step(i)
				}
				if s.rootBuilds != 1 {
					t.Fatalf("scrollChoreo caused unexpected root rebuilds: %d", s.rootBuilds)
				}
				_, _, f1 := s.tv.Readback()
				stage3AssertPixelsDiffer(t, "scrollChoreo-delta", f0, f1, w, h)
			})
		})
	}
}

func TestStage35Wave3ScenariosSmoke(t *testing.T) {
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
			t.Run("vector-zoom-curves", func(t *testing.T) {
				if bk == "software" {
					t.Parallel()
				}
				s := newStage35VectorZoomScenario(t, bk, probe.NewRecorder(true))
				defer s.tv.Close()
				w, h, f0 := s.tv.Readback()
				stage3AssertNonBlank(t, "vectorZoom-f0", w, h, f0)
				for i := range 4 {
					s.step(i)
				}
				if s.rootBuilds != 1 {
					t.Fatalf("vectorZoom caused unexpected root rebuilds: %d", s.rootBuilds)
				}
				_, _, f1 := s.tv.Readback()
				stage3AssertPixelsDiffer(t, "vectorZoom-delta", f0, f1, w, h)
			})

			t.Run("zoom-rotate-glyph-canvas", func(t *testing.T) {
				if bk == "software" {
					t.Parallel()
				}
				s := newStage35ZoomGlyphScenario(t, bk, probe.NewRecorder(true))
				defer s.tv.Close()
				w, h, f0 := s.tv.Readback()
				stage3AssertNonBlank(t, "zoomGlyph-f0", w, h, f0)
				for i := range 8 {
					s.step(i)
				}
				if s.rootBuilds != 1 {
					t.Fatalf("zoomGlyph caused unexpected root rebuilds: %d", s.rootBuilds)
				}
				_, _, f1 := s.tv.Readback()
				stage3AssertPixelsDiffer(t, "zoomGlyph-delta", f0, f1, w, h)
			})

			t.Run("parallel-grid-reflow", func(t *testing.T) {
				if bk == "software" {
					t.Parallel()
				}
				s := newStage35GridReflowScenario(t, bk, probe.NewRecorder(true))
				defer s.tv.Close()
				w, h, f0 := s.tv.Readback()
				stage3AssertNonBlank(t, "gridReflow-f0", w, h, f0)
				for i := range 3 {
					s.step(i)
				}
				if s.rootBuilds != 1 {
					t.Fatalf("gridReflow caused unexpected root rebuilds: %d", s.rootBuilds)
				}
				_, _, f1 := s.tv.Readback()
				stage3AssertPixelsDiffer(t, "gridReflow-delta", f0, f1, w, h)
			})

			t.Run("stall-motion-isolation", func(t *testing.T) {
				if bk == "software" {
					t.Parallel()
				}
				s := newStage35StallIsolationScenario(t, bk, probe.NewRecorder(true))
				defer s.tv.Close()
				w, h, f0 := s.tv.Readback()
				stage3AssertNonBlank(t, "stallIso-f0", w, h, f0)
				s.step(0)
				if s.rootBuilds != 1 {
					t.Fatalf("stallIso caused unexpected root rebuilds: %d", s.rootBuilds)
				}
				if _, sy := s.scrollSt.Offset(); sy <= 0 {
					t.Fatalf("stallIso expected positive scrollY, got %v", sy)
				}
				_, _, f1 := s.tv.Readback()
				stage3AssertPixelsDiffer(t, "stallIso-delta", f0, f1, w, h)
			})
		})
	}
}

func stage35CustomEditorSeed(targetBytes int) string {
	var sb strings.Builder
	sb.Grow(targetBytes + 256)
	for p := 0; sb.Len() < targetBytes; p++ {
		if p > 0 {
			sb.WriteByte('\n')
		}
		switch p % 12 {
		case 0:
			fmt.Fprintf(&sb, "Heading %04d: Incremental Rich Blocks & Scene Choreography", p)
		case 5:
			fmt.Fprintf(&sb, "Quote %04d: Retained GPU chunks keep 120 Hz scrolling and localized edits isolated from unaffected prose.", p)
		case 9:
			fmt.Fprintf(&sb, "func updateVisibleBlock%04d(start, end int) int { return end - start } // CJK 注释", p)
		default:
			fmt.Fprintf(&sb, "Para %04d: Graceful bold prose, inline codeToken(), mixed 汉字排版 with α+β, and clean wrapping.", p)
		}
	}
	return sb.String()
}

func stage35CustomEditorColorSpans(p int, paraText string, dst []text.ColorSpan) []text.ColorSpan {
	dst = dst[:0]
	if p%12 == 9 {
		rLen := utf8.RuneCountInString(paraText)
		if cIdx := strings.Index(paraText, "//"); cIdx >= 0 {
			rComment := utf8.RuneCountInString(paraText[:cIdx])
			dst = append(dst,
				text.ColorSpan{Start: 0, End: 4, InlineRGBA: scene.PackRGBA8(125, 211, 252, 255)},
				text.ColorSpan{Start: rComment, End: rLen, InlineRGBA: scene.PackRGBA8(148, 163, 184, 255)},
			)
		}
		return dst
	}
	if p%12 != 0 && p%12 != 5 {
		if tok := strings.Index(paraText, "codeToken()"); tok >= 0 {
			rTok := utf8.RuneCountInString(paraText[:tok])
			dst = append(dst, text.ColorSpan{Start: rTok, End: rTok + len("codeToken()"), InlineRGBA: scene.PackRGBA8(56, 189, 248, 255)})
		}
	}
	return dst
}

type customEditorChunk struct {
	id    scene.ChunkID
	y     float32
	h     float32
	dirty bool
}

type stage35CustomEditorScenario struct {
	tv             *uitest.TestView
	rootBuilds     int
	unmountCount   int
	scrollSt       *ui.ScrollState
	src            *text.Source
	doc            *text.DocLayout
	canvas         *canvas.Canvas
	chunks         map[int]customEditorChunk
	overlayChunk   scene.ChunkID
	primsBuf       []scene.Primitive
	colorBuf       []text.ColorSpan
	rectBuf        []text.Rect
	visSeen        map[int]struct{}
	evictBuf       []int
	lastLayer      scene.LayerID
	lastScale      float32
	lastAtlasEpoch uint64
	lastVisY0      float32
	lastVisY1      float32
	editPara       int
	pendingDel     int
}

func newStage35CustomEditorScenario(tb testing.TB, backend string, rec *probe.Recorder) *stage35CustomEditorScenario {
	tb.Helper()
	seed := stage35CustomEditorSeed(1024 * 1024)
	src := text.NewSource(seed)
	midPara := (src.ParagraphCount() / 2)
	for midPara%12 != 3 && midPara > 0 {
		midPara--
	}

	s := &stage35CustomEditorScenario{
		scrollSt:  ui.NewScrollState(),
		src:       src,
		chunks:    make(map[int]customEditorChunk, 48),
		visSeen:   make(map[int]struct{}, 48),
		lastScale: 0,
		editPara:  midPara,
	}

	const (
		colW = float32(760 - 56)
	)
	bgRoot, bgPaper, bgRail := ui.Hex(0x0A0F1C), ui.Hex(0x111827), ui.Hex(0x0F172A)
	fg, muted := ui.Hex(0xF1F5F9), ui.Hex(0x94A3B8)

	styler := func(p int, paraText string) text.ParagraphStyle {
		switch p % 12 {
		case 0:
			return text.ParagraphStyle{
				Style:       text.Style{Size: 20, Weight: 700, LineHeight: 1.3},
				SpaceBefore: 10,
				SpaceAfter:  4,
			}
		case 5:
			return text.ParagraphStyle{
				Style:       text.Style{Italic: true},
				MarginLeft:  20,
				SpaceBefore: 4,
				SpaceAfter:  4,
			}
		case 9:
			return text.ParagraphStyle{
				Style:       text.Style{Size: 13.5, LineHeight: 1.4},
				MarginLeft:  14,
				MarginRight: 14,
				SpaceBefore: 6,
				SpaceAfter:  6,
			}
		default:
			var spans []text.Span
			boldStart := strings.Index(paraText, "bold prose")
			italicStart := strings.Index(paraText, "mixed")
			if boldStart >= 0 && italicStart > boldStart {
				rBold := utf8.RuneCountInString(paraText[:boldStart])
				rBoldEnd := rBold + len("bold prose")
				rIt := utf8.RuneCountInString(paraText[:italicStart])
				rItEnd := rIt + len("mixed")
				rLen := utf8.RuneCountInString(paraText)
				spans = []text.Span{
					{End: rBold},
					{End: rBoldEnd, Weight: 700},
					{End: rIt},
					{End: rItEnd, Italic: true},
					{End: rLen},
				}
			}
			return text.ParagraphStyle{Spans: spans}
		}
	}

	tv, err := stage3NewView(backend, rec, func(c *ui.Ctx) {
		s.rootBuilds++
		if s.doc == nil {
			baseParams := text.Params{
				Style: text.Style{Size: 15, LineHeight: 1.46},
				Width: colW,
			}
			s.doc = text.NewDocLayout(c.Runtime().Text, baseParams, s.src)
			s.doc.SetParagraphStyler(styler)
		}
		docH := max(s.doc.TotalHeight(), 800)

		ui.Col(c).Size(ui.Fill, ui.Fill).Bg(bgRoot).Body(func() {
			ui.Row(c.KeyStr("top")).Size(ui.Fill, ui.Px(46)).Bg(bgRail).
				Pad(ui.Edge{Left: 20, Right: 20, Top: 12}).Gap(12).
				Body(func() {
					ui.Text(c, "Stage 3.5 — Custom Editor (1 MiB Rich Prose + NodeAnchor/DocLayout)", text.Style{Size: 14}).Fg(fg)
					ui.Spacer(c)
					ui.Text(c, "L0 DocLayout + L1 Retained SubChunks (0 UI Leakage)", text.Style{Size: 12}).Fg(muted)
				})
			ui.Col(c.KeyStr("docScroll")).Size(ui.Fill, ui.Fill).Clip(ui.ClipRect).
				ScrollState(s.scrollSt, ui.ScrollOpts{Axes: ui.ScrollVertical}).
				Pad(ui.Edge{Left: 32, Right: 32, Top: 20, Bottom: 20}).
				Body(func() {
					ui.Box(c.KeyStr("longEditor")).Size(ui.Px(760), ui.Hug).
						Bg(bgPaper).Radius(12).Border(ui.Border{Width: 1, Color: ui.Hex(0x243249)}).
						Pad(ui.Edge{Left: 28, Top: 24, Right: 28, Bottom: 24}).
						Body(func() {
							ui.Box(c.KeyStr("customEditor")).Size(ui.Px(colW), ui.Px(docH)).Anchor(func(a *ui.NodeAnchor) {
								if !a.Visible {
									if s.canvas != nil {
										s.canvas.Free()
										s.canvas = nil
										clear(s.chunks)
										s.overlayChunk = 0
									}
									return
								}
								if s.canvas == nil {
									s.canvas = canvas.NewCanvas(a.Surface, a.Layer, 0)
									a.OnUnmount = func() {
										s.unmountCount++
										if s.canvas != nil {
											s.canvas.Free()
											s.canvas = nil
										}
										clear(s.chunks)
										s.overlayChunk = 0
									}
								} else if s.lastLayer != a.Layer {
									s.canvas.SetLayer(a.Layer, 0, 1)
								}
								forceAll := s.lastLayer != a.Layer || s.lastScale != a.Scale || s.lastAtlasEpoch != a.AtlasEpoch
								s.lastLayer = a.Layer
								s.lastScale = a.Scale
								s.lastAtlasEpoch = a.AtlasEpoch

								visY0 := max(float32(a.VisibleRect.Y-a.Bounds.Y)-40, 0)
								visY1 := max(float32(a.VisibleRect.Y+a.VisibleRect.H-a.Bounds.Y)+40, visY0+800)
								s.lastVisY0, s.lastVisY1 = visY0, visY1
								s.syncVisibleChunks(forceAll)
							})
						})
				})
		})
	})
	if err != nil {
		tb.Fatalf("stage35 customEditor NewTestView(%s): %v", backend, err)
	}
	s.tv = tv
	tv.StepFrame(0)

	midY := s.doc.ParagraphY(s.editPara)
	s.scrollSt.ScrollTo(0, max(midY-240, 0))
	tv.StepFrame(4 * time.Millisecond)
	return s
}

func (s *stage35CustomEditorScenario) syncVisibleChunks(forceAll bool) {
	if s.canvas == nil || s.doc == nil {
		return
	}
	layer := s.canvas.Layer()
	scale := s.lastScale
	if scale <= 0 {
		scale = 1
	}
	y0, y1 := s.lastVisY0, s.lastVisY1
	if y1 <= y0 {
		y1 = y0 + 800
	}
	const (
		colW = float32(760 - 56)
	)
	fgRGBA := scene.PackRGBA8(241, 245, 249, 255)
	headRGBA := scene.PackRGBA8(248, 250, 252, 255)
	headBarRGBA := scene.PackRGBA8(56, 189, 248, 255)
	quoteBarRGBA := scene.PackRGBA8(100, 116, 139, 255)
	codeBgRGBA := scene.PackRGBA8(11, 18, 32, 255)
	codeFgRGBA := scene.PackRGBA8(203, 213, 225, 255)
	selRGBA := scene.PackRGBA8(56, 143, 245, 56)
	caretRGBA := scene.PackRGBA8(56, 189, 248, 255)

	s.doc.EnsureWindow(y0, y1)
	clear(s.visSeen)
	s.doc.ForEachVisibleParagraph(y0, y1, func(p int, paraY, paraH float32) bool {
		s.visSeen[p] = struct{}{}
		cur, ok := s.chunks[p]
		if ok && !forceAll && !cur.dirty && cur.y == paraY && cur.h == paraH && cur.id != 0 {
			return true
		}

		prims := s.primsBuf[:0]
		paraText := s.src.Paragraph(p)
		defRGBA := fgRGBA
		switch p % 12 {
		case 0:
			defRGBA = headRGBA
			prims = append(prims, scene.InlineRectPrimitive(layer, 0, paraY+11, 3, max(paraH-16, 12), [4]float32{1.5, 1.5, 1.5, 1.5}, 0, headBarRGBA))
		case 5:
			prims = append(prims, scene.InlineRectPrimitive(layer, 6, paraY+4, 3, max(paraH-8, 12), [4]float32{1.5, 1.5, 1.5, 1.5}, 0, quoteBarRGBA))
		case 9:
			defRGBA = codeFgRGBA
			prims = append(prims, scene.InlineRectPrimitive(layer, 4, paraY+3, colW-8, max(paraH-6, 18), [4]float32{6, 6, 6, 6}, 0, codeBgRGBA))
		}
		s.colorBuf = stage35CustomEditorColorSpans(p, paraText, s.colorBuf)
		prims = s.doc.AppendParagraphPrimitives(prims, p, 0, paraY, layer, 0, defRGBA, s.colorBuf, scale, text.Shade(0), false)
		s.primsBuf = prims[:0]

		if cur.id == 0 {
			cur.id = s.canvas.AllocSubChunk(0, prims)
		} else {
			s.canvas.UpdateSubChunk(cur.id, prims)
		}
		cur.y = paraY
		cur.h = paraH
		cur.dirty = false
		s.chunks[p] = cur
		return true
	})

	s.evictBuf = s.evictBuf[:0]
	for p := range s.chunks {
		if _, ok := s.visSeen[p]; !ok {
			s.evictBuf = append(s.evictBuf, p)
		}
	}
	for _, p := range s.evictBuf {
		if ch := s.chunks[p]; ch.id != 0 {
			s.canvas.FreeSubChunk(ch.id)
		}
		delete(s.chunks, p)
	}

	// Sync selection + caret overlay sub-chunk on the active edited paragraph.
	rStart, rEnd := s.src.ParagraphRuneRange(s.editPara)
	selStart := min(rStart+4, rEnd)
	selEnd := min(selStart+18, rEnd)
	s.rectBuf = s.doc.AppendSelection(s.rectBuf[:0], selStart, selEnd, y0, y1)
	ovPrims := s.primsBuf[:0]
	for i := range s.rectBuf {
		rc := s.rectBuf[i]
		ovPrims = append(ovPrims, scene.InlineRectPrimitive(layer, rc.X, rc.Y, rc.W, rc.H, [4]float32{2, 2, 2, 2}, 0, selRGBA))
	}
	caretIdx := min(rStart+14+(s.pendingDel%40), rEnd)
	cx, cy, ch := s.doc.CaretAt(text.CaretPosition{Index: caretIdx})
	if ch > 0 {
		ovPrims = append(ovPrims, scene.InlineRectPrimitive(layer, cx, cy, 2, ch, [4]float32{}, 0, caretRGBA))
	}
	s.primsBuf = ovPrims[:0]
	if s.overlayChunk == 0 {
		s.overlayChunk = s.canvas.AllocSubChunk(1, ovPrims)
	} else {
		s.canvas.UpdateSubChunk(s.overlayChunk, ovPrims)
	}
}

func (s *stage35CustomEditorScenario) step(i int) {
	var ins string
	switch i % 4 {
	case 0:
		ins = "han"
	case 1:
		ins = "汉字"
	case 2:
		ins = "xy"
	default:
		ins = "ok "
	}
	bStart, bEnd := s.src.ParagraphByteRange(s.editPara)
	editAt := min(bStart+len("Para 0000: "), bEnd)
	if s.pendingDel > 120 && editAt+s.pendingDel <= bEnd {
		s.src.Edit(editAt, s.pendingDel, "")
		s.pendingDel = 0
	} else {
		s.src.Edit(editAt+s.pendingDel, 0, ins)
		s.pendingDel += len(ins)
	}
	if sp, oe, ne, changed := s.doc.SyncSourceDelta(); changed {
		if oe != ne {
			for p, ch := range s.chunks {
				ch.dirty = true
				s.chunks[p] = ch
			}
		} else {
			for p := sp; p < ne; p++ {
				if ch, ok := s.chunks[p]; ok {
					ch.dirty = true
					s.chunks[p] = ch
				}
			}
		}
	}
	s.syncVisibleChunks(false)
	s.tv.StepFrame(8 * time.Millisecond)
}

func TestStage35CustomEditorSmoke(t *testing.T) {
	t.Parallel()
	for _, bk := range enginetest.AvailableBackends() {
		bk := bk
		t.Run(bk, func(t *testing.T) {
			if bk == "software" {
				t.Parallel()
			}
			s := newStage35CustomEditorScenario(t, bk, probe.NewRecorder(true))
			w, h, before := s.tv.Readback()
			stage3AssertNonBlank(t, "customEditor-before", w, h, before)
			if shaped, total := s.doc.ShapedCount(), s.src.ParagraphCount(); shaped == 0 || shaped >= 120 || total < 4000 {
				t.Fatalf("unexpected lazy shaping ratio: shaped=%d total=%d", shaped, total)
			}
			for i := range 4 {
				s.step(i)
			}
			if s.rootBuilds != 1 {
				t.Fatalf("customEditor caused unexpected root rebuilds: %d", s.rootBuilds)
			}
			_, _, after := s.tv.Readback()
			stage3AssertPixelsDiffer(t, "customEditor-delta", before, after, w, h)
			s.tv.Close()
			if s.unmountCount != 1 {
				t.Fatalf("expected OnUnmount once on Close, got %d", s.unmountCount)
			}
		})
	}
}

// ---------------------------------------------------------------------------
// Stage 3.5 Incipit Benchmarks
// ---------------------------------------------------------------------------

func BenchmarkStage35LongDocEdit(b *testing.B) {
	for _, bk := range enginetest.AvailableBackends() {
		b.Run(bk, func(b *testing.B) {
			s := newStage35LongDocScenario(b, bk, probe.NewRecorder(true), 64)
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

func BenchmarkStage35ThemeMorph(b *testing.B) {
	for _, bk := range enginetest.AvailableBackends() {
		b.Run(bk, func(b *testing.B) {
			s := newStage35ThemeMorphScenario(b, bk, probe.NewRecorder(true))
			defer s.tv.Close()
			b.ReportAllocs()
			b.ResetTimer()
			for i := 0; i < b.N; i++ {
				s.step(i)
			}
		})
	}
}

func BenchmarkStage35DeskPageZoom(b *testing.B) {
	for _, bk := range enginetest.AvailableBackends() {
		b.Run(bk, func(b *testing.B) {
			s := newStage35DeskPageScenario(b, bk, probe.NewRecorder(true))
			defer s.tv.Close()
			b.ReportAllocs()
			b.ResetTimer()
			for i := 0; i < b.N; i++ {
				s.step(i)
			}
		})
	}
}

func BenchmarkStage35ProgressiveGlassScroll(b *testing.B) {
	for _, bk := range enginetest.AvailableBackends() {
		b.Run(bk, func(b *testing.B) {
			s := newStage35ProgressiveGlassScenario(b, bk, probe.NewRecorder(true))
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

func BenchmarkStage35MathFormulaCanvas(b *testing.B) {
	for _, bk := range enginetest.AvailableBackends() {
		b.Run(bk, func(b *testing.B) {
			s := newStage35MathFormulaScenario(b, bk, probe.NewRecorder(true))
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

func BenchmarkStage35CJKAtlasScroll(b *testing.B) {
	for _, bk := range enginetest.AvailableBackends() {
		b.Run(bk, func(b *testing.B) {
			s := newStage35CJKAtlasScenario(b, bk, probe.NewRecorder(true))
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

func BenchmarkStage35LongDoc1MEdit(b *testing.B) {
	for _, bk := range enginetest.AvailableBackends() {
		b.Run(bk, func(b *testing.B) {
			s := newStage35LongDocScenario(b, bk, probe.NewRecorder(true), 1024)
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

func BenchmarkStage35LongDoc1MSourceEdit(b *testing.B) {
	for _, bk := range enginetest.AvailableBackends() {
		b.Run(bk, func(b *testing.B) {
			s := newStage35LongDocSourceScenario(b, bk, probe.NewRecorder(true), 1024)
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

func BenchmarkStage35CustomEditor1MEdit(b *testing.B) {
	for _, bk := range enginetest.AvailableBackends() {
		b.Run(bk, func(b *testing.B) {
			s := newStage35CustomEditorScenario(b, bk, probe.NewRecorder(true))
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

func BenchmarkStage35LongDoc1MColdOpen(b *testing.B) {
	seed := stage35LongDocSeed(1024 * 1024)
	bgRoot, bgPaper, bgRail := ui.Hex(0x0A0F1C), ui.Hex(0x111827), ui.Hex(0x0F172A)
	fg, muted := ui.Hex(0xF1F5F9), ui.Hex(0x94A3B8)
	for _, bk := range enginetest.AvailableBackends() {
		b.Run(bk, func(b *testing.B) {
			b.ReportAllocs()
			for i := 0; i < b.N; i++ {
				docState := ui.NewState(seed)
				scrollSt := ui.NewScrollState()
				tv, err := stage3NewView(bk, probe.NewRecorder(true), func(c *ui.Ctx) {
					ui.Col(c).Size(ui.Fill, ui.Fill).Bg(bgRoot).Body(func() {
						ui.Row(c.KeyStr("top")).Size(ui.Fill, ui.Px(46)).Bg(bgRail).
							Pad(ui.Edge{Left: 20, Right: 20, Top: 12}).Gap(12).
							Body(func() {
								ui.Text(c, "Stage 3.5 — 1 MiB Cold Open", text.Style{Size: 14}).Fg(fg)
								ui.Spacer(c)
								ui.Text(c, "Viewport First Frame", text.Style{Size: 12}).Fg(muted)
							})
						ui.Col(c.KeyStr("docScroll")).Size(ui.Fill, ui.Fill).Clip(ui.ClipRect).
							ScrollState(scrollSt, ui.ScrollOpts{Axes: ui.ScrollVertical}).
							Pad(ui.Edge{Left: 32, Right: 32, Top: 20, Bottom: 20}).
							Body(func() {
								ui.Box(c.KeyStr("longEditor")).Size(ui.Px(760), ui.Hug).
									Bg(bgPaper).Radius(12).Border(ui.Border{Width: 1, Color: ui.Hex(0x243249)}).
									Pad(ui.Edge{Left: 28, Top: 24, Right: 28, Bottom: 24}).
									Body(func() {
										ui.TextState(c, docState, text.Style{Size: 15, LineHeight: 1.46}).Fg(fg)
									})
							})
					})
				})
				if err != nil {
					b.Fatalf("coldOpen NewTestView(%s): %v", bk, err)
				}
				tv.StepFrame(0)
				tv.Close()
			}
		})
	}
}

func BenchmarkStage35CanvasGlassPan(b *testing.B) {
	for _, bk := range enginetest.AvailableBackends() {
		b.Run(bk, func(b *testing.B) {
			s := newStage35CanvasPanScenario(b, bk, probe.NewRecorder(true))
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

func BenchmarkStage35ScrollChoreography(b *testing.B) {
	for _, bk := range enginetest.AvailableBackends() {
		b.Run(bk, func(b *testing.B) {
			s := newStage35ScrollChoreoScenario(b, bk, probe.NewRecorder(true))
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

func BenchmarkStage35VectorZoomCurves(b *testing.B) {
	for _, bk := range enginetest.AvailableBackends() {
		b.Run(bk, func(b *testing.B) {
			s := newStage35VectorZoomScenario(b, bk, probe.NewRecorder(true))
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

func BenchmarkStage35ZoomRotateGlyphCanvas(b *testing.B) {
	for _, bk := range enginetest.AvailableBackends() {
		b.Run(bk, func(b *testing.B) {
			s := newStage35ZoomGlyphScenario(b, bk, probe.NewRecorder(true))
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

func BenchmarkStage35ParallelGridReflow(b *testing.B) {
	for _, bk := range enginetest.AvailableBackends() {
		b.Run(bk, func(b *testing.B) {
			s := newStage35GridReflowScenario(b, bk, probe.NewRecorder(true))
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

func BenchmarkStage35StallMotionIsolation(b *testing.B) {
	for _, bk := range enginetest.AvailableBackends() {
		b.Run(bk, func(b *testing.B) {
			s := newStage35StallIsolationScenario(b, bk, probe.NewRecorder(true))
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
			if b.N > 0 {
				b.ReportMetric(float64(s.maxFrameNs)/1e6, "max-frame-ms")
				b.ReportMetric(float64(s.dropped)/float64(b.N), "dropped-vsyncs/op")
			}
		})
	}
}
