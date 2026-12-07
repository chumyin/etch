package paint

import (
	"math"
	"testing"

	"github.com/ekesti/etch/gfx/geom"
	"github.com/ekesti/etch/gfx/gpu"
	"github.com/ekesti/etch/gfx/scene"
	"github.com/ekesti/etch/gfx/text"
)

func TestColorPremulAndOpacity(t *testing.T) {
	t.Parallel()
	c := RGBA8(200, 100, 50, 255).WithAlpha(0.5)
	if math.Abs(float64(c.A-0.5)) > 1e-4 {
		t.Fatalf("unexpected alpha: %v", c.A)
	}
	pa := c.PremulArray()
	if math.Abs(float64(pa[3]-0.5)) > 1e-4 {
		t.Fatalf("unexpected premul alpha: %v", pa[3])
	}
	if math.Abs(float64(pa[0]-c.R*0.5)) > 1e-4 {
		t.Fatalf("expected premul R=%v, got %v", c.R*0.5, pa[0])
	}
	packed := Hex(0xFF0080).MulAlpha(0.5).PremulRGBA8()
	unpacked := gpu.UnpackRGBA8(packed)
	if math.Abs(float64(unpacked[0]-0.5)) > 0.01 || math.Abs(float64(unpacked[3]-0.5)) > 0.01 {
		t.Fatalf("unexpected unpacked premul color: %v", unpacked)
	}
}

func TestPainterStackAndSpill(t *testing.T) {
	t.Parallel()
	rec := NewRecorder(RecorderOptions{})
	p := NewPainter(rec)

	p.PushTranslate(10, 20)
	p.PushClip(geom.RectF{X: 0, Y: 0, W: 100, H: 80})
	p.PushOpacity(0.5)
	p.PushClip(geom.RectF{X: 25, Y: 15, W: 200, H: 40})
	p.PushOpacity(0.5)

	p.FillRect(geom.RectF{X: 5, Y: 5, W: 30, H: 20}, Hex(0xFF0000))
	p.Line(PtF{X: 0, Y: 0}, PtF{X: 10, Y: 10}, 2, White)
	p.Circle(PtF{X: 15, Y: 15}, 8, Hex(0x00FF00))
	p.Border(geom.RectF{X: 1, Y: 2, W: 20, H: 10}, BorderStyle{Width: 1, Color: Hex(0x0000FF)})
	p.Shadow(geom.RectF{X: 1, Y: 2, W: 20, H: 10}, ShadowStyle{Blur: 4, Color: Black})
	p.Image(geom.RectF{X: 0, Y: 0, W: 16, H: 16}, [4]float32{2, 2, 2, 2}, gpu.ImageHandle{ID: 3, Generation: 1}, geom.RectF{W: 1, H: 1}, White)
	p.OverlayFill(geom.RectF{X: 0, Y: 0, W: 10, H: 10}, [4]float32{}, HexA(0x3366FF80))

	p.PopOpacity()
	p.PopClip()
	p.PopOpacity()
	p.PopClip()
	p.PopTransform()
	// Extra pops must be harmless no-ops.
	p.PopClip()
	p.PopTransform()
	p.PopOpacity()

	ops := rec.Ops()
	if len(ops) != 7 {
		t.Fatalf("expected 7 recorded ops, got %d", len(ops))
	}
	first := ops[0]
	if first.State.Transform != Translate2D(10, 20) {
		t.Fatalf("unexpected transform: %v", first.State.Transform)
	}
	// Outer clip: (10,20,100,80), Inner clip: (35,35,200,40) -> intersection (35,35,75,40)
	wantClip := geom.RectF{X: 35, Y: 35, W: 75, H: 40}
	if first.State.Clip.Rect != wantClip || !first.State.Clip.HasClip {
		t.Fatalf("unexpected intersected clip: got %+v want %+v", first.State.Clip, wantClip)
	}
	if math.Abs(float64(first.State.Opacity-0.25)) > 1e-6 {
		t.Fatalf("unexpected cumulative opacity: %v", first.State.Opacity)
	}

	// Verify spill past inline stack depth (depth > 16).
	rec.Reset()
	p.Reset(rec)
	for i := 0; i < painterInlineDepth+6; i++ {
		p.PushTranslate(1, 2)
		p.PushOpacity(0.99)
		p.PushClip(geom.RectF{X: 0, Y: 0, W: 500, H: 500})
	}
	st := p.State()
	if st.Transform[4] != float32(painterInlineDepth+6) || st.Transform[5] != float32(2*(painterInlineDepth+6)) {
		t.Fatalf("spill transform mismatch: %v", st.Transform)
	}
	for i := 0; i < painterInlineDepth+6; i++ {
		p.PopClip()
		p.PopOpacity()
		p.PopTransform()
	}
	st = p.State()
	if st.Transform != Identity2D() || st.Clip.HasClip || st.Opacity != 1 {
		t.Fatalf("expected stack to unwind to identity, got %+v", st)
	}

	// Zero-opacity and empty-clip calls must be culled before reaching Sink.
	p.PushOpacity(0)
	p.FillRect(geom.RectF{X: 0, Y: 0, W: 10, H: 10}, White)
	p.PopOpacity()
	p.PushClip(geom.RectF{X: 0, Y: 0, W: 0, H: 10})
	p.FillRect(geom.RectF{X: 0, Y: 0, W: 10, H: 10}, White)
	p.PopClip()
	if len(rec.Ops()) != 0 {
		t.Fatalf("expected zero ops when culled by opacity/clip, got %d", len(rec.Ops()))
	}

	// Save/Restore, SetOrigin pop-safety, Radii, FillRoundedRect, StrokeRect, StrokeCircle,
	// and non-inheritance of parent clip radii onto smaller unrounded child clip.
	rec.Reset()
	p.Reset(rec)
	p.SetOrigin(20, 30)
	p.PopTransform() // extra pop must not wipe SetOrigin(20, 30)
	mark := p.Save()
	p.PushRoundedClip(geom.RectF{X: 0, Y: 0, W: 100, H: 100}, Radii(8))
	p.PushClip(geom.RectF{X: 10, Y: 10, W: 40, H: 40})
	p.FillRoundedRect(geom.RectF{X: 0, Y: 0, W: 20, H: 20}, 4, White)
	p.StrokeRect(geom.RectF{X: 0, Y: 0, W: 20, H: 20}, 2, White)
	p.StrokeCircle(PtF{X: 10, Y: 10}, 6, 1.5, White)
	p.Restore(mark)

	st = p.State()
	if st.Transform != Translate2D(20, 30) || st.Clip.HasClip || st.Opacity != 1 {
		t.Fatalf("expected Restore/SetOrigin state cleanly preserved, got %+v", st)
	}
	ops = rec.Ops()
	if len(ops) != 3 {
		t.Fatalf("expected 3 ops (FillRoundedRect, StrokeRect, StrokeCircle), got %d", len(ops))
	}
	if ops[0].State.Clip.Radii != ([4]float32{}) {
		t.Fatalf("expected unrounded smaller child PushClip not to inherit parent rounded clip radii, got %v", ops[0].State.Clip.Radii)
	}
}

func TestRecorderSinglePassVectorAndGlyphOutlines(t *testing.T) {
	t.Parallel()
	sys := text.New()

	layout := sys.Layout(text.Params{
		Text:  "PDF Hello 123",
		Style: text.Style{Size: 18},
	})
	if layout == nil || len(layout.Lines) == 0 {
		t.Fatal("expected non-empty text.Layout")
	}

	rec := NewRecorder(RecorderOptions{OutlineGlyphs: true})
	p := NewPainter(rec)

	var pb PathBuilder
	pb.RoundedRect(10, 10, 120, 48, [4]float32{8, 8, 8, 8})
	pb.Circle(200, 40, 16)

	p.PushClip(geom.RectF{X: 0, Y: 0, W: 400, H: 200})
	p.PushTranslate(12, 16)
	p.PushRotate(float32(math.Pi / 12))
	p.PushOpacity(0.8)

	p.RoundedRect(geom.RectF{X: 0, Y: 0, W: 140, H: 64}, [4]float32{6, 6, 6, 6}, Hex(0x1E293B))
	p.FillPath(pb.Commands(), FillNonZero, Hex(0x38BDF8))
	p.StrokePath(pb.Commands(), 1.5, White)
	p.Text(PtF{X: 16, Y: 20}, layout, Hex(0xF8FAFC))

	p.PopOpacity()
	p.PopTransform()
	p.PopTransform()
	p.PopClip()

	if len(rec.Ops()) < 4 {
		t.Fatalf("expected >=4 ops, got %d", len(rec.Ops()))
	}
}

func TestRecorderGlyphOutlineGeometry(t *testing.T) {
	t.Parallel()
	sys := text.New()

	layout := sys.Layout(text.Params{
		Text:  "Abg",
		Style: text.Style{Size: 24},
	})
	if layout == nil || len(layout.Lines) == 0 || len(layout.Lines[0].Glyphs) == 0 {
		t.Fatal("expected shaped glyphs")
	}

	rec := NewRecorder(RecorderOptions{OutlineGlyphs: true})
	p := NewPainter(rec)

	var pb PathBuilder
	pb.RoundedRect(0, 0, 100, 40, [4]float32{6, 6, 6, 6})

	p.PushClip(geom.RectF{X: 0, Y: 0, W: 300, H: 120})
	p.PushTranslate(20, 30)
	p.PushOpacity(0.5)
	p.RoundedRect(geom.RectF{X: 0, Y: 0, W: 100, H: 40}, [4]float32{6, 6, 6, 6}, Hex(0x223344))
	p.FillPath(pb.Commands(), FillNonZero, Hex(0xAABBCC))
	p.Text(PtF{X: 4, Y: 6}, layout, White)
	p.PopOpacity()
	p.PopTransform()
	p.PopClip()

	ops := rec.Ops()
	if len(ops) < 3 {
		t.Fatalf("expected shapes + OpText ops, got %d", len(ops))
	}
	if rec.GlyphOutlineCount() == 0 {
		// Verify whether platform text engine provides glyph outlines; on macOS/Linux/Windows it should.
		g0 := layout.Lines[0].Glyphs[0]
		if segs := text.GlyphPath(g0.Font, g0.ID); len(segs) > 0 {
			t.Fatalf("GlyphPath returned %d segs but Recorder captured 0 OpGlyphOutline ops", len(segs))
		}
		t.Skip("platform text engine does not provide vector glyph outlines in this environment")
	}
	var outlineOps, nonEmptyCmds int
	for _, op := range ops {
		if op.Kind == OpGlyphOutline {
			outlineOps++
			cmds := rec.OpPath(op)
			if len(cmds) > 0 {
				nonEmptyCmds++
			}
			if op.State.Transform != Translate2D(20, 30) || !op.State.Clip.HasClip || op.State.Opacity != 0.5 {
				t.Fatalf("OpGlyphOutline lost resolved draw state: %+v", op.State)
			}
		}
	}
	if outlineOps == 0 || nonEmptyCmds != outlineOps {
		t.Fatalf("expected non-empty glyph outline paths, got ops=%d nonEmpty=%d", outlineOps, nonEmptyCmds)
	}
}

func TestRecorderTextColoredOutlines(t *testing.T) {
	t.Parallel()
	sys := text.New()
	layout := sys.Layout(text.Params{
		Text:  "Ab",
		Style: text.Style{Size: 20},
	})
	if layout == nil || len(layout.Lines) == 0 || len(layout.Lines[0].Glyphs) < 2 {
		t.Fatal("expected at least 2 shaped glyphs")
	}

	rec := NewRecorder(RecorderOptions{OutlineGlyphs: true})
	p := NewPainter(rec)
	spans := []TextColorSpan{{Start: 1, End: 2, Color: Hex(0xEF4444)}}
	p.TextColored(PtF{X: 2, Y: 4}, layout, Hex(0x111827), spans)

	var seenDefault, seenAccent int
	for _, op := range rec.Ops() {
		if op.Kind != OpGlyphOutline {
			continue
		}
		if op.Color == Hex(0x111827) {
			seenDefault++
		} else if op.Color == Hex(0xEF4444) {
			seenAccent++
		}
	}
	if seenDefault == 0 || seenAccent == 0 {
		t.Fatalf("expected both default and span outline colors, got default=%d accent=%d", seenDefault, seenAccent)
	}
}

func TestMat2DRotationAndMul(t *testing.T) {
	t.Parallel()
	rot := Rotate2D(float32(math.Pi / 2))
	x, y := ApplyMat2D(rot, 10, 0)
	if math.Abs(float64(x)) > 1e-4 || math.Abs(float64(y-10)) > 1e-4 {
		t.Fatalf("Rotate2D(pi/2)*(10,0) = (%v, %v), want (0, 10)", x, y)
	}
	m := MulMat2D(Translate2D(5, 7), rot)
	x, y = ApplyMat2D(m, 10, 0)
	if math.Abs(float64(x-5)) > 1e-4 || math.Abs(float64(y-17)) > 1e-4 {
		t.Fatalf("Translate(5,7)*Rotate(pi/2)*(10,0) = (%v, %v), want (5, 17)", x, y)
	}
}

func TestPainterSubpixelTextStackAndSaveRestore(t *testing.T) {
	t.Parallel()
	var sink noopSink
	p := NewPainter(sink)
	if p.State().SubpixelText {
		t.Fatal("default SubpixelText = true, want false")
	}
	p.PushSubpixelText(true)
	if !p.State().SubpixelText {
		t.Fatal("SubpixelText after Push(true) = false, want true")
	}
	mark := p.Save()
	p.PushSubpixelText(false)
	if p.State().SubpixelText {
		t.Fatal("SubpixelText after nested Push(false) = true, want false")
	}
	p.Restore(mark)
	if !p.State().SubpixelText {
		t.Fatal("SubpixelText after Restore = false, want true")
	}
	p.SetOrigin(4, 8)
	if p.State().SubpixelText {
		t.Fatal("SubpixelText after SetOrigin = true, want false")
	}
	for i := 0; i < painterInlineDepth+3; i++ {
		p.PushSubpixelText(i%2 == 0)
	}
	p.Reset(sink)
	if p.State().SubpixelText {
		t.Fatal("SubpixelText after Reset = true, want false")
	}
	p.PopSubpixelText()
}

type noopSink struct{}

func (noopSink) FillRect(*DrawState, geom.RectF, [4]float32, Color)                           {}
func (noopSink) Border(*DrawState, geom.RectF, BorderStyle)                                   {}
func (noopSink) Shadow(*DrawState, geom.RectF, ShadowStyle)                                   {}
func (noopSink) FillPath(*DrawState, []PathCmd, FillRule, Color)                              {}
func (noopSink) StrokePath(*DrawState, []PathCmd, float32, Color)                             {}
func (noopSink) FillPathBrush(*DrawState, []PathCmd, uint64, FillRule, Brush)                 {}
func (noopSink) StrokePathBrush(*DrawState, []PathCmd, uint64, float32, Brush)                {}
func (noopSink) Image(*DrawState, geom.RectF, [4]float32, gpu.ImageHandle, geom.RectF, Color) {}
func (noopSink) Text(*DrawState, PtF, *text.Layout, Color)                                    {}
func (noopSink) TextColored(*DrawState, PtF, *text.Layout, Color, []TextColorSpan)            {}
func (noopSink) OverlayFill(*DrawState, geom.RectF, [4]float32, Color)                        {}

func BenchmarkPainterZeroAlloc(b *testing.B) {
	var sink noopSink
	p := NewPainter(sink)
	var pb PathBuilder
	pb.RoundedRect(0, 0, 120, 60, [4]float32{6, 6, 6, 6})
	cmds := pb.Commands()
	rect := geom.RectF{X: 0, Y: 0, W: 120, H: 60}
	col := Hex(0x3B82F6)
	border := BorderStyle{Width: 1, Color: White, Radii: [4]float32{6, 6, 6, 6}, SubStyle: scene.BorderSolid}

	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		p.Reset(sink)
		p.PushClip(geom.RectF{X: 0, Y: 0, W: 800, H: 600})
		p.PushTranslate(12, 16)
		p.PushOpacity(0.9)
		p.RoundedRect(rect, [4]float32{6, 6, 6, 6}, col)
		p.Border(rect, border)
		p.Line(PtF{X: 0, Y: 0}, PtF{X: 100, Y: 50}, 1.5, White)
		p.StrokeCircle(PtF{X: 40, Y: 30}, 12, 1.5, White)
		p.FillPath(cmds, FillNonZero, col)
		p.PopOpacity()
		p.PopTransform()
		p.PopClip()
	}
}
