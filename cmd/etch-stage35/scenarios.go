package main

import (
	"fmt"
	"github.com/ekesti/etch/gfx/geom"
	"github.com/ekesti/etch/gfx/paint"
	"github.com/ekesti/etch/gfx/text"
	"github.com/ekesti/etch/rt/motion"
	"github.com/ekesti/etch/rt/probe"
	"github.com/ekesti/etch/sys/input"
	"github.com/ekesti/etch/ui"
	"github.com/ekesti/etch/ui/uitest"
	"strings"
	"time"
	"unicode/utf16"
)

type headlessRunner struct {
	name         string
	chunks       int
	rebuilds     *int
	strictSteady bool
	step         func(i int)
	close        func()
	rec          *probe.Recorder
}

func longDocSeed(targetBytes int) string {
	const unit = "In complex retained-UI engines, shaping a multi-kilobyte wrapped paragraph requires stable cache keys and incremental line reuse across CJK 排版与混合输入法编辑，确保在高频键盘敲击与光标移动期间仍能保持流畅的 120 Hz 帧率。Let us also mix inline formulas α² + β² = γ² and structured code identifiers renderSubtreeWithRelayoutBoundary() to stress hyphenation, fallback fonts, and bidi boundaries.\n\n"
	var sb strings.Builder
	sb.Grow(targetBytes + len(unit))
	for sb.Len() < targetBytes {
		sb.WriteString(unit)
	}
	return sb.String()[:targetBytes]
}

func cjkParagraph(idx int) string {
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

func richParagraphAndSpans(idx int) (string, string) {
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

func buildFormulaPaths(pb *paint.PathBuilder, variant int) ([]paint.PathCmd, []paint.PathCmd) {
	pb.Reset()
	dy := float32(variant%5) * 1.5
	pb.MoveTo(34, 62+dy)
	pb.CubicTo(30, 62+dy, 27, 56+dy, 31, 44+dy)
	pb.CubicTo(35, 32+dy, 36, 18+dy, 42, 16+dy)
	pb.CubicTo(46, 15+dy, 47, 19+dy, 44, 21+dy)
	pb.CubicTo(41, 20+dy, 39, 25+dy, 36, 38+dy)
	pb.CubicTo(33, 50+dy, 32, 58+dy, 37, 60+dy)
	pb.Close()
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
	pb.Rect(72, 37, 128, 2.5)
	fills := append([]paint.PathCmd(nil), pb.Commands()...)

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

func buildHeadlessStage35(name, backend string, cfg stage35Config) (*headlessRunner, error) {
	rec := probe.NewRecorder(true)
	rec.SetOverlay(cfg.Overlay)
	w, h, scale := cfg.Width, cfg.Height, cfg.Scale

	switch name {
	case "long-doc-edit", "long-doc-1m":
		docKB := cfg.DocKB
		if name == "long-doc-1m" {
			docKB = 1024
		}
		seed := longDocSeed(docKB * 1024)
		docState := ui.NewState(seed)
		ime := newStage35IMEClient(seed)
		baseUnits := len(ime.units)
		scrollSt := ui.NewScrollState()
		rebuilds := 0
		var editorKey ui.NodeKey
		bgRoot, bgPaper, bgRail := ui.Hex(0x0A0F1C), ui.Hex(0x111827), ui.Hex(0x0F172A)
		fg, muted := ui.Hex(0xF1F5F9), ui.Hex(0x94A3B8)

		tv, err := uitest.NewTestView(func(c *ui.Ctx) {
			rebuilds++
			ui.Col(c).Size(ui.Fill, ui.Fill).Bg(bgRoot).Body(func() {
				ui.Row(c.KeyStr("top")).Size(ui.Fill, ui.Px(46)).Bg(bgRail).
					Pad(ui.Edge{Left: 20, Right: 20, Top: 12}).Gap(12).
					Body(func() {
						ui.Text(c, fmt.Sprintf("Stage 3.5 — Long Document Edit (%d KiB)", docKB), text.Style{Size: 14}).Fg(fg)
						ui.Spacer(c)
						ui.Text(c, "Mid-Doc IME + Wrapped CJK/ASCII", text.Style{Size: 12}).Fg(muted)
					})
				ui.Row(c.KeyStr("body")).Size(ui.Fill, ui.Fill).Body(func() {
					ui.Col(c.KeyStr("outline")).Size(ui.Px(220), ui.Fill).Bg(bgRail).
						Pad(ui.Edge{Left: 14, Top: 16, Right: 14}).Gap(6).
						Body(func() {
							for i := range 14 {
								ui.Box(c.KeyInt(i)).Size(ui.Fill, ui.Px(26)).Bg(bgPaper).Radius(5).
									Pad(ui.Edge{Left: 10, Top: 5}).
									Body(func() { ui.Text(c, fmt.Sprintf("§ %d. Section Heading", i+1), text.Style{Size: 11}).Fg(muted) })
							}
						})
					ui.Col(c.KeyStr("docScroll")).Size(ui.Fill, ui.Fill).Clip(ui.ClipRect).
						ScrollState(scrollSt, ui.ScrollOpts{Axes: ui.ScrollVertical}).
						Pad(ui.Edge{Left: 32, Right: 32, Top: 20, Bottom: 20}).
						Body(func() {
							editorKey = c.KeyStrID("longEditor")
							ui.Box(c.KeyStr("longEditor")).Size(ui.Px(760), ui.Hug).RelayoutBoundary().
								Bg(bgPaper).Radius(12).Border(ui.Border{Width: 1, Color: ui.Hex(0x243249)}).
								Pad(ui.Edge{Left: 28, Top: 24, Right: 28, Bottom: 24}).
								Focusable().TextInput(ime, input.TextPurposeNormal).
								DrawOver(func(p *paint.Painter, _ geom.RectF) {
									p.RoundedRect(geom.RectF{X: 28, Y: 64, W: 280, H: 20}, [4]float32{3, 3, 3, 3}, paint.RGBA(0.22, 0.56, 0.96, 0.22))
									p.FillRect(geom.RectF{X: 28, Y: 64, W: 2, H: 20}, paint.Hex(0x38BDF8))
								}).
								Body(func() { ui.TextState(c, docState, text.Style{Size: 15, LineHeight: 1.46}).Fg(fg) })
						})
				})
			})
		}, uitest.TestViewOptions{Width: w, Height: h, Scale: scale, Backend: backend, Probe: rec})
		if err != nil {
			return nil, err
		}
		tv.StepFrame(0)
		tv.View.Focus(editorKey)
		_, ch := scrollSt.ContentSize()
		_, vh := scrollSt.ViewportSize()
		scrollSt.ScrollTo(0, max(ch/2-vh/3, 0))
		tv.StepFrame(4 * time.Millisecond)
		return &headlessRunner{
			name: fmt.Sprintf("%s(%dKiB)", name, docKB), chunks: tv.Harness.Surface.Scene().Slab().LiveChunks(),
			rebuilds: &rebuilds, strictSteady: true, rec: rec,
			step: func(i int) {
				switch i % 4 {
				case 0:
					ime.SetMarkedText(nil, "han", input.TextRange{Start: 3, End: 3})
				case 1:
					ime.ReplaceText(nil, "汉字")
				case 2:
					ime.SetMarkedText(nil, "xy", input.TextRange{Start: 2, End: 2})
				default:
					ime.ReplaceText(nil, "ok ")
				}
				if len(ime.units) > baseUnits+400 {
					ime.resetMid(seed)
				}
				docState.Set(ime.String())
				tv.StepFrame(8 * time.Millisecond)
			},
			close: tv.Close,
		}, nil

	case "theme-morph":
		themeMode := ui.NewState(float32(0))
		paras := make([]string, 24)
		spans := make([]string, 24)
		for i := range paras {
			paras[i], spans[i] = richParagraphAndSpans(i)
		}
		morphSpec := motion.TransitionSpec{Duration: 360 * time.Millisecond, Bezier: motion.EaseInOut}
		lightBg, darkBg := ui.Hex(0xF8FAFC), ui.Hex(0x0B1120)
		lightPaper, darkPaper := ui.Hex(0xFFFFFF), ui.Hex(0x162033)
		lightBorder, darkBorder := ui.Hex(0xE2E8F0), ui.Hex(0x243249)
		lightInk, darkInk := ui.Hex(0x0F172A), ui.Hex(0xF1F5F9)
		lightMuted, darkMuted := ui.Hex(0x475569), ui.Hex(0x94A3B8)
		lightAccent, darkAccent := ui.Hex(0x2563EB), ui.Hex(0x38BDF8)
		rebuilds := 0

		tv, err := uitest.NewTestView(func(c *ui.Ctx) {
			rebuilds++
			t := ui.Transition(c, themeMode.Get(c), morphSpec)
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
						ui.Text(c, "Stage 3.5 — 360ms Theme Color Morph", text.Style{Size: 15, Weight: 600}).Fg(ink)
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
											ui.Text(c, fmt.Sprintf("§ %d. Section", i+1), text.Style{Size: 11}).Fg(muted)
										})
								}
							})
					})
			})
		}, uitest.TestViewOptions{Width: w, Height: h, Scale: scale, Backend: backend, Probe: rec})
		if err != nil {
			return nil, err
		}
		tv.StepFrame(0)
		themeMode.Set(1)
		tv.StepFrame(4 * time.Millisecond)
		return &headlessRunner{
			name: name, chunks: tv.Harness.Surface.Scene().Slab().LiveChunks(),
			rebuilds: &rebuilds, rec: rec,
			step: func(i int) {
				if i > 0 && i%45 == 0 {
					if themeMode.Peek() == 0 {
						themeMode.Set(1)
					} else {
						themeMode.Set(0)
					}
				}
				tv.StepFrame(8 * time.Millisecond)
			},
			close: tv.Close,
		}, nil

	case "desk-page-zoom":
		zoomedIn := ui.NewState(true)
		paras := make([]string, 10)
		spans := make([]string, 10)
		for i := range paras {
			paras[i], spans[i] = richParagraphAndSpans(i)
		}
		zoomSpec := motion.TransitionSpec{Duration: 320 * time.Millisecond, Bezier: motion.EaseInOut}
		bgDesk, bgThumb, bgPaper, fg, muted := ui.Hex(0x0B1120), ui.Hex(0x162033), ui.Hex(0x131C2E), ui.Hex(0xF8FAFC), ui.Hex(0x94A3B8)
		rebuilds := 0

		tv, err := uitest.NewTestView(func(c *ui.Ctx) {
			rebuilds++
			target := float32(0)
			if zoomedIn.Get(c) {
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
						ui.Text(c, fmt.Sprintf("Incipit Desk (%d Notebooks)", cfg.Pages), text.Style{Size: 16, Weight: 600}).Fg(fg)
						ui.Wrap(c).Size(ui.Fill, ui.Fill).Gap(16).Body(func() {
							for i := range cfg.Pages {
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
						ui.Text(c, "Desk <-> Page Morphing Zoom", text.Style{Size: 20, Weight: 700}).Fg(fg)
						for i := range paras {
							ui.Text(c, paras[i], text.Style{Size: 14, LineHeight: 1.43}).
								TextOpts(ui.TextOpts{Spans: spans[i]}).Fg(fg)
						}
					})
			})
		}, uitest.TestViewOptions{Width: w, Height: h, Scale: scale, Backend: backend, Probe: rec})
		if err != nil {
			return nil, err
		}
		tv.StepFrame(0)
		zoomedIn.Set(false)
		tv.StepFrame(4 * time.Millisecond)
		return &headlessRunner{
			name: name, chunks: tv.Harness.Surface.Scene().Slab().LiveChunks(),
			rebuilds: &rebuilds, rec: rec,
			step: func(i int) {
				if i > 0 && i%22 == 0 {
					zoomedIn.Set(!zoomedIn.Peek())
				}
				tv.StepFrame(8 * time.Millisecond)
			},
			close: tv.Close,
		}, nil

	case "progressive-glass-scroll":
		scrollSt := ui.NewScrollState()
		paras := make([]string, cfg.Paragraphs)
		spans := make([]string, cfg.Paragraphs)
		for i := range paras {
			paras[i], spans[i] = richParagraphAndSpans(i)
		}
		bgRoot, bgCard, fg, muted := ui.Hex(0x0A0F1C), ui.Hex(0x162033), ui.Hex(0xF1F5F9), ui.Hex(0x94A3B8)
		rebuilds := 0

		tv, err := uitest.NewTestView(func(c *ui.Ctx) {
			rebuilds++
			ui.ZStack(c).Size(ui.Fill, ui.Fill).Bg(bgRoot).Body(func() {
				ui.Col(c.KeyStr("docScroll")).Size(ui.Fill, ui.Fill).Clip(ui.ClipRect).
					ScrollState(scrollSt, ui.ScrollOpts{Axes: ui.ScrollVertical}).
					Pad(ui.Edge{Left: 200, Right: 200, Top: 90, Bottom: 100}).Gap(14).
					Body(func() {
						for i := range paras {
							ui.Box(c.KeyInt(i)).Size(ui.Fill, ui.Hug).Bg(bgCard).Radius(10).
								Border(ui.Border{Width: 1, Color: ui.Hex(0x243249)}).
								Pad(ui.Edge{Left: 18, Right: 18, Top: 12, Bottom: 12}).
								Body(func() {
									ui.Text(c, paras[i], text.Style{Size: 14, LineHeight: 1.43}).
										TextOpts(ui.TextOpts{Spans: spans[i]}).Fg(fg)
								})
						}
					})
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
				ui.Row(c.KeyStr("botDock")).Size(ui.Px(460), ui.Px(52)).Pos(410, 732).
					Bg(ui.RGBA(0.07, 0.11, 0.2, 0.65)).Radius(22).CornerStyle(ui.CornerContinuous).
					Blur(ui.Blur{Radius: 12, Backdrop: true, Progressive: true, DirY: -1, StartFrac: 0.15}).
					Border(ui.Border{Width: 1, Color: ui.RGBA(1, 1, 1, 0.18)}).
					Pad(ui.Edge{Left: 20, Right: 20, Top: 16}).Gap(10).
					Body(func() { ui.Text(c, "Action Dock · Highlight · Copy · Format · Share", text.Style{Size: 12}).Fg(fg) })
			})
		}, uitest.TestViewOptions{Width: w, Height: h, Scale: scale, Backend: backend, Probe: rec})
		if err != nil {
			return nil, err
		}
		tv.StepFrame(0)
		return &headlessRunner{
			name: name, chunks: tv.Harness.Surface.Scene().Slab().LiveChunks(),
			rebuilds: &rebuilds, strictSteady: true, rec: rec,
			step: func(i int) {
				ts := time.Duration(i+1) * 8 * time.Millisecond
				dy := 22.0
				if i&64 != 0 {
					dy = -22.0
				}
				tv.SendEvent(input.SurfaceEvent{
					Kind: input.PointerScroll, X: 640, Y: 400, DY: dy,
					Precise: true, ScrollPhase: input.ScrollPhaseChanged, Timestamp: ts,
				})
				tv.StepFrame(8 * time.Millisecond)
			},
			close: tv.Close,
		}, nil

	case "math-formula-canvas":
		scrollSt := ui.NewScrollState()
		var pb paint.PathBuilder
		type formulaGeom struct {
			fills   []paint.PathCmd
			strokes []paint.PathCmd
		}
		variants := make([]formulaGeom, 5)
		for v := range variants {
			variants[v].fills, variants[v].strokes = buildFormulaPaths(&pb, v)
		}
		bgRoot, bgCard, fg := ui.Hex(0x0A0F1C), ui.Hex(0x162033), ui.Hex(0xF1F5F9)
		pathColor := paint.Hex(0x38BDF8)
		strokeColor := paint.Hex(0xE2E8F0)
		rebuilds := 0

		tv, err := uitest.NewTestView(func(c *ui.Ctx) {
			rebuilds++
			ui.Col(c).Size(ui.Fill, ui.Fill).Bg(bgRoot).Body(func() {
				ui.Row(c.KeyStr("bar")).Size(ui.Fill, ui.Px(46)).Bg(ui.Hex(0x0F172A)).
					Pad(ui.Edge{Left: 24, Top: 13}).
					Body(func() {
						ui.Text(c, fmt.Sprintf("Stage 3.5 — %d Dense Vector Formula Cards", cfg.Formulas), text.Style{Size: 15, Weight: 600}).Fg(fg)
					})
				ui.Col(c.KeyStr("formulaScroll")).Size(ui.Fill, ui.Fill).Clip(ui.ClipRect).
					ScrollState(scrollSt, ui.ScrollOpts{Axes: ui.ScrollVertical}).
					Pad(ui.Edge{Left: 180, Right: 180, Top: 16, Bottom: 16}).Gap(12).
					Body(func() {
						for i := range cfg.Formulas {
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
		}, uitest.TestViewOptions{Width: w, Height: h, Scale: scale, Backend: backend, Probe: rec})
		if err != nil {
			return nil, err
		}
		tv.StepFrame(0)
		return &headlessRunner{
			name: name, chunks: tv.Harness.Surface.Scene().Slab().LiveChunks(),
			rebuilds: &rebuilds, strictSteady: true, rec: rec,
			step: func(i int) {
				ts := time.Duration(i+1) * 8 * time.Millisecond
				dy := 24.0
				if i&64 != 0 {
					dy = -24.0
				}
				tv.SendEvent(input.SurfaceEvent{
					Kind: input.PointerScroll, X: 640, Y: 400, DY: dy,
					Precise: true, ScrollPhase: input.ScrollPhaseChanged, Timestamp: ts,
				})
				tv.StepFrame(8 * time.Millisecond)
			},
			close: tv.Close,
		}, nil

	case "cjk-atlas-scroll":
		scrollSt := ui.NewScrollState()
		texts := make([]string, cfg.Paragraphs)
		for i := range texts {
			texts[i] = cjkParagraph(i)
		}
		sizes := [4]float32{13, 15, 18, 21}
		weights := [4]int{400, 500, 600, 700}
		bgRoot, bgCard, fg := ui.Hex(0x0A0F1C), ui.Hex(0x162033), ui.Hex(0xF8FAFC)
		rebuilds := 0

		tv, err := uitest.NewTestView(func(c *ui.Ctx) {
			rebuilds++
			ui.Col(c).Size(ui.Fill, ui.Fill).Bg(bgRoot).Body(func() {
				ui.Row(c.KeyStr("bar")).Size(ui.Fill, ui.Px(46)).Bg(ui.Hex(0x0F172A)).
					Pad(ui.Edge{Left: 24, Top: 13}).
					Body(func() {
						ui.Text(c, fmt.Sprintf("Stage 3.5 — High-Diversity CJK Scroll (%d Blocks)", cfg.Paragraphs), text.Style{Size: 15}).Fg(fg)
					})
				ui.Col(c.KeyStr("cjkScroll")).Size(ui.Fill, ui.Fill).Clip(ui.ClipRect).
					ScrollState(scrollSt, ui.ScrollOpts{Axes: ui.ScrollVertical}).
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
		}, uitest.TestViewOptions{Width: w, Height: h, Scale: scale, Backend: backend, Probe: rec})
		if err != nil {
			return nil, err
		}
		tv.StepFrame(0)
		return &headlessRunner{
			name: name, chunks: tv.Harness.Surface.Scene().Slab().LiveChunks(),
			rebuilds: &rebuilds, strictSteady: true, rec: rec,
			step: func(i int) {
				ts := time.Duration(i+1) * 8 * time.Millisecond
				dy := 28.0
				if i&64 != 0 {
					dy = -28.0
				}
				tv.SendEvent(input.SurfaceEvent{
					Kind: input.PointerScroll, X: 640, Y: 400, DY: dy,
					Precise: true, ScrollPhase: input.ScrollPhaseChanged, Timestamp: ts,
				})
				tv.StepFrame(8 * time.Millisecond)
			},
			close: tv.Close,
		}, nil

	case "canvas-glass-pan":
		const (
			cols  = 60
			rows  = 40
			cardW = 180
			cardH = 96
			gap   = 14
		)
		panX := ui.NewState(float32(-120))
		panY := ui.NewState(float32(-90))
		bgRoot, bgCard, bdCard := ui.Hex(0x0A0F1C), ui.Hex(0x162033), ui.Hex(0x243249)
		fg, muted := ui.Hex(0xF8FAFC), ui.Hex(0x94A3B8)
		titles := make([]string, cols*rows)
		for i := range titles {
			titles[i] = fmt.Sprintf("Node #%04d · Stage", i+1)
		}
		rebuilds := 0
		noop := func(*ui.InputEvent) {}

		tv, err := uitest.NewTestView(func(c *ui.Ctx) {
			rebuilds++
			px := ui.StateFloat(c, panX)
			py := ui.StateFloat(c, panY)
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
										Cursor(input.CursorPointer).OnClick(noop).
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
		}, uitest.TestViewOptions{Width: w, Height: h, Scale: scale, Backend: backend, Probe: rec})
		if err != nil {
			return nil, err
		}
		tv.StepFrame(0)
		return &headlessRunner{
			name: name, chunks: tv.Harness.Surface.Scene().Slab().LiveChunks(),
			rebuilds: &rebuilds, strictSteady: true, rec: rec,
			step: func(i int) {
				phase := float32(i % 120)
				if phase >= 60 {
					phase = 120 - phase
				}
				panX.Set(-60 - phase*6)
				panY.Set(-40 - phase*4)
				tv.SendEvent(input.SurfaceEvent{
					Kind: input.PointerMove, X: float64(220 + (i*37)%820), Y: float64(130 + (i*29)%540),
					Timestamp: time.Duration(i+1) * 8 * time.Millisecond,
				})
				tv.StepFrame(8 * time.Millisecond)
			},
			close: tv.Close,
		}, nil

	case "scroll-choreography":
		scrollSt := ui.NewScrollState()
		paras := make([]string, 200)
		spans := make([]string, 200)
		for i := range paras {
			paras[i], spans[i] = richParagraphAndSpans(i)
		}
		bgRoot, bgCardA, bgCardB := ui.Hex(0x0A0F1C), ui.Hex(0x162033), ui.Hex(0x1E293B)
		fg, muted := ui.Hex(0xF8FAFC), ui.Hex(0x94A3B8)
		accentA, accentB := ui.Hex(0x38BDF8), ui.Hex(0xA855F7)
		rebuilds := 0

		tv, err := uitest.NewTestView(func(c *ui.Ctx) {
			rebuilds++
			ui.ZStack(c).Size(ui.Fill, ui.Fill).Bg(bgRoot).Body(func() {
				ui.Col(c.KeyStr("choreoScroll")).Size(ui.Fill, ui.Fill).Clip(ui.ClipRect).
					ScrollState(scrollSt, ui.ScrollOpts{Axes: ui.ScrollVertical}).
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
				frac := scrollSt.ProgressY(c)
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
		}, uitest.TestViewOptions{Width: w, Height: h, Scale: scale, Backend: backend, Probe: rec})
		if err != nil {
			return nil, err
		}
		tv.StepFrame(0)
		return &headlessRunner{
			name: name, chunks: tv.Harness.Surface.Scene().Slab().LiveChunks(),
			rebuilds: &rebuilds, strictSteady: true, rec: rec,
			step: func(i int) {
				ts := time.Duration(i+1) * 8 * time.Millisecond
				dy := 32.0
				if i&64 != 0 {
					dy = -32.0
				}
				tv.SendEvent(input.SurfaceEvent{
					Kind: input.PointerScroll, X: 640, Y: 420, DY: dy,
					Precise: true, ScrollPhase: input.ScrollPhaseChanged, Timestamp: ts,
				})
				tv.StepFrame(8 * time.Millisecond)
			},
			close: tv.Close,
		}, nil

	default:
		return nil, fmt.Errorf("unknown headless scenario %q", name)
	}
}

type stage35IMEClient struct {
	units    []uint16
	selStart int
	selEnd   int
	marked   input.TextRange
	hasMark  bool
}

func newStage35IMEClient(initial string) *stage35IMEClient {
	c := &stage35IMEClient{}
	c.resetMid(initial)
	return c
}

func (c *stage35IMEClient) resetMid(s string) {
	c.units = append([]uint16(nil), utf16.Encode([]rune(s))...)
	c.selStart = len(c.units) / 2
	c.selEnd = c.selStart
	c.hasMark = false
	c.marked = input.TextRange{}
}

func (c *stage35IMEClient) String() string  { return string(utf16.Decode(c.units)) }
func (c *stage35IMEClient) clamp(i int) int { return max(0, min(i, len(c.units))) }
func (c *stage35IMEClient) UnmarkText()     { c.hasMark = false; c.marked = input.TextRange{} }
func (c *stage35IMEClient) Selection() input.TextSelection {
	return input.TextSelection{Range: input.TextRange{Start: c.selStart, End: c.selEnd}}
}
func (c *stage35IMEClient) MarkedRange() (input.TextRange, bool) { return c.marked, c.hasMark }
func (c *stage35IMEClient) TextForRange(r input.TextRange) (string, input.TextRange) {
	r.Start, r.End = c.clamp(min(r.Start, r.End)), c.clamp(max(r.Start, r.End))
	return string(utf16.Decode(c.units[r.Start:r.End])), r
}
func (c *stage35IMEClient) ReplaceText(r *input.TextRange, s string) {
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
func (c *stage35IMEClient) SetMarkedText(r *input.TextRange, s string, sel input.TextRange) {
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
func (c *stage35IMEClient) BoundsForRange(r input.TextRange) (geom.RectF, input.TextRange, bool) {
	idx := c.clamp(r.Start)
	return geom.RectF{X: float64(idx%80) * 8, Y: 12, W: 2, H: 18}, input.TextRange{Start: idx, End: idx}, true
}
func (c *stage35IMEClient) IndexForPoint(x, _ float64) (int, bool) { return c.clamp(int(x / 8)), true }
