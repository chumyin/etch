package canvas_test

import (
	"math"
	"testing"

	"github.com/ekesti/etch/gfx/geom"
	"github.com/ekesti/etch/gfx/gpu"
	"github.com/ekesti/etch/gfx/paint"
	"github.com/ekesti/etch/gfx/scene"
	"github.com/ekesti/etch/gfx/text"
	"github.com/ekesti/etch/internal/os/content"
	"github.com/ekesti/etch/rt/canvas"
	"github.com/ekesti/etch/rt/engine"
	"github.com/ekesti/etch/rt/enginetest"
)

func TestCanvasSinkDrawsAndOverlays(t *testing.T) {
	t.Parallel()
	var cv *canvas.Canvas
	var sink canvas.CanvasSink
	var painter paint.Painter

	h, err := enginetest.NewHarness(enginetest.HarnessOptions{
		Width:  96,
		Height: 96,
		Callbacks: engine.Callbacks{
			OnBuild: func(s *engine.Surface, _ content.DirtyScope) {
				cv = canvas.NewCanvas(s, 0, 0)
				lay := s.Runtime().Text.Layout(text.Params{
					Text:  "Hi",
					Style: text.Style{Size: 14},
				})
				sink.Reset(cv, false)
				painter.Reset(&sink)
				painter.PushClip(geom.RectF{X: 0, Y: 0, W: 96, H: 96})
				painter.PushTranslate(8, 8)
				painter.Shadow(geom.RectF{X: 0, Y: 0, W: 40, H: 24}, paint.ShadowStyle{Blur: 4, OffsetY: 2, Color: paint.RGBA(0, 0, 0, 0.5)})
				painter.RoundedRect(geom.RectF{X: 0, Y: 0, W: 40, H: 24}, [4]float32{4, 4, 4, 4}, paint.Hex(0x2563EB))
				painter.Border(geom.RectF{X: 0, Y: 0, W: 40, H: 24}, paint.BorderStyle{Width: 2, Color: paint.White, SubStyle: scene.BorderSolid})
				painter.Border(geom.RectF{X: 44, Y: 0, W: 24, H: 24}, paint.BorderStyle{Width: 2, Color: paint.Hex(0x22C55E), Radii: [4]float32{6, 6, 6, 6}})

				var pb paint.PathBuilder
				pb.Circle(60, 48, 10)
				painter.FillPath(pb.Commands(), paint.FillNonZero, paint.Hex(0xF59E0B))
				painter.StrokePath(pb.Commands(), 2, paint.White)
				painter.Text(paint.PtF{X: 6, Y: 4}, lay, paint.White)

				// Rotated FillRect falls back cleanly to FillPath.
				painter.PushRotate(float32(math.Pi / 6))
				painter.FillRect(geom.RectF{X: 2, Y: 36, W: 16, H: 12}, paint.Hex(0xEC4899))
				painter.PopTransform()
				painter.PopTransform()
				painter.PopClip()
				cv.CommitBase()

				// Overlay stream
				sink.Reset(cv, true)
				painter.Reset(&sink)
				painter.OverlayFill(geom.RectF{X: 12, Y: 12, W: 20, H: 10}, [4]float32{}, paint.HexA(0xFF000080))
				cv.CommitOver()
			},
		},
	})
	if err != nil {
		t.Fatalf("NewHarness: %v", err)
	}
	defer h.Close()

	h.Surface.MarkDirty(content.DirtyTree)
	if !h.StepFrame(0) {
		t.Fatal("frame did not execute")
	}
	if cv == nil || !canvas.BaseChunkForTest(cv).Valid() || !canvas.OverChunkForTest(cv).Valid() {
		t.Fatalf("expected valid base and overlay chunks on Canvas, chunk=%v over=%v", canvas.BaseChunkForTest(cv), canvas.OverChunkForTest(cv))
	}
	_, _, pix := h.Readback()
	if len(pix) == 0 {
		t.Fatal("expected non-empty rendered pixels")
	}
	// Verify blue card pixel around (20, 20) was drawn (accounting for overlay tint).
	off := (20*96 + 20) * 4
	if pix[off+3] == 0 || pix[off+2] == 0 {
		t.Fatalf("expected painted pixels at (20,20), got RGBA=%v", pix[off:off+4])
	}

	// Clear() releases immediate chunks, SetLayer migrates retained sub-chunks cleanly.
	sub := cv.AllocSubChunk(2, []scene.Primitive{
		scene.InlineRectPrimitive(0, 0, 0, 10, 10, [4]float32{}, 0, scene.PackRGBA8(255, 255, 255, 255)),
	})
	newLayer, _ := h.Surface.Scene().Layers().Alloc(scene.LayerDesc{Parent: 0, Flags: scene.LayerVisible, Opacity: 1})
	cv.SetLayer(newLayer, 0, 1)
	if sp := h.Surface.Scene().Slab().ChunkPrimitives(sub); len(sp) != 1 || sp[0].LayerID != newLayer {
		t.Fatalf("expected Canvas.SetLayer to migrate sub-chunks to layer %d, got %v", newLayer, sp)
	}
	cv.Clear()
	if canvas.BaseChunkForTest(cv).Valid() || canvas.OverChunkForTest(cv).Valid() || !sub.Valid() {
		t.Fatal("expected Clear() to release base and overlay chunks while preserving sub-chunks")
	}
	cv.Free()
}

func TestCanvasSinkImageAndClipCull(t *testing.T) {
	t.Parallel()
	h, err := enginetest.NewHarness(enginetest.HarnessOptions{Width: 48, Height: 48})
	if err != nil {
		t.Fatalf("NewHarness: %v", err)
	}
	defer h.Close()

	cv := canvas.NewCanvas(h.Surface, 0, 0)
	defer cv.Free()

	imgPix := make([]byte, 4*4*4)
	for i := 0; i < len(imgPix); i += 4 {
		imgPix[i], imgPix[i+1], imgPix[i+2], imgPix[i+3] = 0, 255, 0, 255
	}
	imgH, ok := cv.PinImage(4, 4, 16, 0, imgPix)
	if !ok {
		t.Fatal("PinImage failed")
	}

	var sink canvas.CanvasSink
	var p paint.Painter
	sink.Reset(cv, false)
	p.Reset(&sink)
	p.PushClip(geom.RectF{X: 0, Y: 0, W: 24, H: 24})
	p.Image(geom.RectF{X: 4, Y: 4, W: 8, H: 8}, [4]float32{}, imgH, geom.RectF{W: 1, H: 1}, paint.White)
	// Outside clip -> culled cleanly.
	p.FillRect(geom.RectF{X: 30, Y: 30, W: 10, H: 10}, paint.Hex(0xFF0000))
	p.PopClip()

	if canvas.PrimCountForTest(cv) != 1 {
		t.Fatalf("expected 1 primitive (second culled by clip), got %d", canvas.PrimCountForTest(cv))
	}
	cv.CommitBase()
	if !canvas.BaseChunkForTest(cv).Valid() {
		t.Fatal("expected valid chunk after Image CommitBase")
	}
}

func BenchmarkCanvasSinkZeroAlloc(b *testing.B) {
	h, err := enginetest.NewHarness(enginetest.HarnessOptions{Width: 256, Height: 256})
	if err != nil {
		b.Fatalf("NewHarness: %v", err)
	}
	defer h.Close()

	cv := canvas.NewCanvas(h.Surface, 0, 0)
	defer cv.Free()

	var pb paint.PathBuilder
	pb.RoundedRect(0, 0, 80, 40, [4]float32{6, 6, 6, 6})
	cmds := pb.Commands()

	var sink canvas.CanvasSink
	var p paint.Painter
	rect := geom.RectF{X: 0, Y: 0, W: 120, H: 60}
	col := paint.Hex(0x3B82F6)
	border := paint.BorderStyle{Width: 1, Color: paint.White, SubStyle: scene.BorderSolid}

	// Warm up slice capacities & PathCache.
	sink.Reset(cv, false)
	p.Reset(&sink)
	p.PushTranslate(12, 16)
	p.RoundedRect(rect, [4]float32{6, 6, 6, 6}, col)
	p.Border(rect, border)
	p.FillPath(cmds, paint.FillNonZero, col)
	p.PopTransform()
	cv.CommitBase()

	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		sink.Reset(cv, false)
		p.Reset(&sink)
		p.PushTranslate(12, 16)
		p.RoundedRect(rect, [4]float32{6, 6, 6, 6}, col)
		p.Border(rect, border)
		p.FillPath(cmds, paint.FillNonZero, col)
		p.PopTransform()
		cv.CommitBase()
	}
}

func TestCanvasSinkPathGradientsAndBrushLeakFree(t *testing.T) {
	t.Parallel()
	var cv *canvas.Canvas
	var sink canvas.CanvasSink
	var painter paint.Painter
	frameIdx := 0

	var pb paint.PathBuilder
	pb.Rect(0, 0, 80, 24)
	unitBox := paint.NewPath(pb.Commands())

	var pbCircle paint.PathBuilder
	pbCircle.Circle(50, 50, 20)
	circle := paint.NewPath(pbCircle.Commands())

	h, err := enginetest.NewHarness(enginetest.HarnessOptions{
		Width:  96,
		Height: 96,
		Callbacks: engine.Callbacks{
			OnBuild: func(s *engine.Surface, _ content.DirtyScope) {
				if cv == nil {
					cv = canvas.NewCanvas(s, 0, 0)
				}
				sink.Reset(cv, false)
				painter.Reset(&sink)
				if frameIdx < 2 {
					// Skewed anisotropic objectBoundingBox-style linear gradient:
					// unit [0,1]^2 mapped to [8..88] x [8..32] with horizontal stops R->G->B.
					lin := paint.LinearGradientBrush(
						paint.PtF{X: 0, Y: 0},
						paint.PtF{X: 1, Y: 0},
						[]paint.GradientStop{
							{Offset: 0, Color: paint.Hex(0xFF0000)},
							{Offset: 0.5, Color: paint.Hex(0x00FF00)},
							{Offset: 1, Color: paint.Hex(0x0000FF)},
						},
					)
					lin.Transform = paint.Scale2D(80, 24)
					painter.PushTranslate(8, 8)
					painter.FillCompiledPathBrush(unitBox, paint.FillNonZero, lin)
					painter.PopTransform()

					// Radial gradient circle at (50,50).
					rad := paint.RadialGradientBrush(
						paint.PtF{X: 50, Y: 50}, 0, 20,
						[]paint.GradientStop{
							{Offset: 0, Color: paint.White},
							{Offset: 1, Color: paint.Hex(0x1E40AF)},
						},
					)
					painter.FillCompiledPathBrush(circle, paint.FillNonZero, rad)
				}
				cv.CommitBase()
			},
		},
	})
	if err != nil {
		t.Fatalf("NewHarness: %v", err)
	}
	defer h.Close()

	baseDirty := len(h.Surface.Scene().Brushes().Entries())
	h.Surface.MarkDirty(content.DirtyTree)
	if !h.StepFrame(0) {
		t.Fatal("frame 0 did not execute")
	}
	w, _, pix := h.Readback()
	// Check left red, middle green, right blue along skewed/scaled linear rect y=20.
	offL := (20*w + 12) * 4
	offM := (20*w + 48) * 4
	offR := (20*w + 84) * 4
	if pix[offL] <= pix[offL+1] || pix[offL] <= pix[offL+2] {
		t.Fatalf("expected red dominant on left, got RGBA=%v", pix[offL:offL+4])
	}
	if pix[offM+1] <= pix[offM] || pix[offM+1] <= pix[offM+2] {
		t.Fatalf("expected green dominant in middle, got RGBA=%v", pix[offM:offM+4])
	}
	if pix[offR+2] <= pix[offR] || pix[offR+2] <= pix[offR+1] {
		t.Fatalf("expected blue dominant on right, got RGBA=%v", pix[offR:offR+4])
	}
	// Check radial center (50, 50) is bright white.
	offC := (50*w + 50) * 4
	if pix[offC] < 220 || pix[offC+1] < 220 || pix[offC+2] < 220 {
		t.Fatalf("expected bright center on radial gradient, got RGBA=%v", pix[offC:offC+4])
	}

	// Second build reuses exact BrushTable slots in place (no BrushTable growth and no Version churn).
	frameIdx = 1
	entriesAfter1 := len(h.Surface.Scene().Brushes().Entries())
	verAfter1 := h.Surface.Scene().Brushes().Version()
	h.Surface.MarkDirty(content.DirtyTree)
	if !h.StepFrame(16 * 1e6) {
		t.Fatal("frame 1 did not execute")
	}
	if got := len(h.Surface.Scene().Brushes().Entries()); got != entriesAfter1 {
		t.Fatalf("expected in-place Brush reuse without table growth: got %d, want %d (base=%d)", got, entriesAfter1, baseDirty)
	}
	if gotVer := h.Surface.Scene().Brushes().Version(); gotVer != verAfter1 {
		t.Fatalf("expected unchanged BrushTable.Version on steady-state multi-stop redraw: got %d, want %d", gotVer, verAfter1)
	}

	// Drawing empty stream + Free() releases all allocated brush slots cleanly (still reusable).
	frameIdx = 2
	h.Surface.MarkDirty(content.DirtyTree)
	h.StepFrame(16 * 1e6)
	cv.Free()
}

func TestCanvasSinkTwoStopSpreadRepeatWithSubOffsets(t *testing.T) {
	t.Parallel()
	h, err := enginetest.NewHarness(enginetest.HarnessOptions{Width: 96, Height: 32})
	if err != nil {
		t.Fatalf("NewHarness: %v", err)
	}
	defer h.Close()

	cv := canvas.NewCanvas(h.Surface, 0, 0)
	defer cv.Free()

	var pb paint.PathBuilder
	pb.Rect(0, 0, 80, 32)
	rect := paint.NewPath(pb.Commands())
	brush := paint.LinearGradientBrush(
		paint.PtF{X: 0, Y: 0},
		paint.PtF{X: 40, Y: 0},
		[]paint.GradientStop{
			{Offset: 0.25, Color: paint.Hex(0xff0000)},
			{Offset: 0.75, Color: paint.Hex(0x0000ff)},
		},
	)
	brush.Spread = paint.SpreadRepeat

	var sink canvas.CanvasSink
	var p paint.Painter
	sink.Reset(cv, false)
	p.Reset(&sink)
	p.FillCompiledPathBrush(rect, paint.FillNonZero, brush)
	cv.CommitBase()
	if !h.StepFrame(0) {
		t.Fatal("StepFrame failed")
	}
	w, _, pix := h.Readback()
	// Period is 40px [0..1]; at x=5 (u=0.125 < 0.25) -> clamped to red; x=35 (u=0.875 > 0.75) -> blue; x=45 wraps to u=0.125 -> red!
	c5 := (16*w + 5) * 4
	c35 := (16*w + 35) * 4
	c45 := (16*w + 45) * 4
	if pix[c5] < 200 || pix[c5+2] > 20 {
		t.Fatalf("expected red plateau at x=5 (u=0.125), got RGBA=%v", pix[c5:c5+4])
	}
	if pix[c35+2] < 200 || pix[c35] > 20 {
		t.Fatalf("expected blue plateau at x=35 (u=0.875), got RGBA=%v", pix[c35:c35+4])
	}
	if pix[c45] < 200 || pix[c45+2] > 20 {
		t.Fatalf("expected wrapped red plateau at x=45 (u=1.125), got RGBA=%v", pix[c45:c45+4])
	}
}

func TestCanvasSinkTextColored(t *testing.T) {
	t.Parallel()
	var cv *canvas.Canvas
	var sink canvas.CanvasSink
	var painter paint.Painter

	h, err := enginetest.NewHarness(enginetest.HarnessOptions{
		Width:   120,
		Height:  48,
		Backend: "software",
		Callbacks: engine.Callbacks{
			OnBuild: func(s *engine.Surface, _ content.DirtyScope) {
				cv = canvas.NewCanvas(s, 0, 0)
				lay := s.Runtime().Text.Layout(text.Params{
					Text:  "MMWW",
					Style: text.Style{Size: 24, Weight: 700},
				})
				sink.Reset(cv, false)
				painter.Reset(&sink)
				painter.FillRect(geom.RectF{X: 0, Y: 0, W: 120, H: 48}, paint.Black)
				painter.TextColored(paint.PtF{X: 8, Y: 8}, lay, paint.Hex(0x22C55E), []paint.TextColorSpan{
					{Start: 2, End: 4, Color: paint.Hex(0xEF4444)},
				})
				cv.CommitBase()
			},
		},
	})
	if err != nil {
		t.Fatalf("NewHarness: %v", err)
	}
	defer h.Close()

	h.Surface.MarkDirty(content.DirtyTree)
	if !h.StepFrame(0) {
		t.Fatal("frame did not execute")
	}
	w, hp, pix := h.Readback()
	var greenCount, redCount int
	for y := 0; y < hp; y++ {
		for x := 0; x < w; x++ {
			i := (y*w + x) * 4
			if pix[i+1] > 100 && pix[i] < 60 {
				greenCount++
			}
			if pix[i] > 100 && pix[i+1] < 60 {
				redCount++
			}
		}
	}
	if greenCount == 0 || redCount == 0 {
		t.Fatalf("expected both green default and red span glyphs, got green=%d red=%d", greenCount, redCount)
	}
}

func TestCanvasSinkSubpixelTextClearsSnapFlag(t *testing.T) {
	t.Parallel()
	var cv *canvas.Canvas
	var sink canvas.CanvasSink
	var painter paint.Painter

	h, err := enginetest.NewHarness(enginetest.HarnessOptions{
		Width:   160,
		Height:  96,
		Backend: "software",
		Callbacks: engine.Callbacks{
			OnBuild: func(s *engine.Surface, _ content.DirtyScope) {
				cv = canvas.NewCanvas(s, 0, 0)
				lay := s.Runtime().Text.Layout(text.Params{
					Text:  "Ab",
					Style: text.Style{Size: 18},
				})
				sink.Reset(cv, false)
				painter.Reset(&sink)
				painter.Text(paint.PtF{X: 8, Y: 8}, lay, paint.White)
				painter.PushSubpixelText(true)
				painter.Text(paint.PtF{X: 8.3, Y: 36.4}, lay, paint.White)
				painter.PopSubpixelText()
				painter.Text(paint.PtF{X: 8, Y: 64}, lay, paint.White)
				cv.CommitBase()
			},
		},
	})
	if err != nil {
		t.Fatalf("NewHarness: %v", err)
	}
	defer h.Close()

	h.Surface.MarkDirty(content.DirtyTree)
	if !h.StepFrame(0) {
		t.Fatal("frame did not execute")
	}
	prims := h.Surface.Scene().Slab().ChunkPrimitives(canvas.BaseChunkForTest(cv))
	var glyphs []scene.Primitive
	for _, pr := range prims {
		if pr.Kind == scene.PrimGlyph {
			glyphs = append(glyphs, pr)
		}
	}
	if len(glyphs) < 6 {
		t.Fatalf("expected at least 6 glyph primitives across 3 lines, got %d", len(glyphs))
	}
	var snappedTop, unsnappedMid, snappedBot int
	for _, g := range glyphs {
		snapped := g.Flags&scene.PrimFlagSnapText != 0
		switch {
		case g.Bounds[1] < 28:
			if !snapped {
				t.Fatalf("default top glyph missing PrimFlagSnapText: %+v", g)
			}
			snappedTop++
		case g.Bounds[1] < 56:
			if snapped {
				t.Fatalf("subpixel middle glyph still has PrimFlagSnapText: %+v", g)
			}
			unsnappedMid++
		default:
			if !snapped {
				t.Fatalf("restored bottom glyph missing PrimFlagSnapText: %+v", g)
			}
			snappedBot++
		}
	}
	if snappedTop == 0 || unsnappedMid == 0 || snappedBot == 0 {
		t.Fatalf("unexpected glyph bucket counts: top=%d mid=%d bot=%d", snappedTop, unsnappedMid, snappedBot)
	}
}

func BenchmarkCanvasSinkCompiledPathGradientZeroAlloc(b *testing.B) {
	h, err := enginetest.NewHarness(enginetest.HarnessOptions{Width: 128, Height: 128})
	if err != nil {
		b.Fatalf("NewHarness: %v", err)
	}
	defer h.Close()

	cv := canvas.NewCanvas(h.Surface, 0, 0)
	defer cv.Free()

	var pb paint.PathBuilder
	pb.RoundedRect(0, 0, 64, 64, [4]float32{8, 8, 8, 8})
	cp := paint.NewPath(pb.Commands())
	stops := []paint.GradientStop{
		{Offset: 0, Color: paint.Hex(0x38BDF8)},
		{Offset: 0.5, Color: paint.Hex(0x6366F1)},
		{Offset: 1, Color: paint.Hex(0xEC4899)},
	}
	lin := paint.LinearGradientBrush(paint.PtF{X: 0, Y: 0}, paint.PtF{X: 64, Y: 64}, stops)

	var sink canvas.CanvasSink
	var p paint.Painter

	// Warmup first pass to intern curve and allocate reusable brush slot.
	sink.Reset(cv, false)
	p.Reset(&sink)
	p.FillCompiledPathBrush(cp, paint.FillNonZero, lin)
	cv.CommitBase()

	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		sink.Reset(cv, false)
		p.Reset(&sink)
		p.FillCompiledPathBrush(cp, paint.FillNonZero, lin)
		cv.CommitBase()
	}
}

func TestCanvasSinkSceneClipAllPrimitives(t *testing.T) {
	t.Parallel()
	for _, be := range enginetest.AvailableBackends() {
		be := be
		t.Run(be, func(t *testing.T) {
			var cv *canvas.Canvas
			var sink canvas.CanvasSink
			var painter paint.Painter
			var imgH gpu.ImageHandle

			const (
				W = 160
				H = 140
			)
			clipRect := geom.RectF{X: 30, Y: 20, W: 70, H: 90}

			h, err := enginetest.NewHarness(enginetest.HarnessOptions{
				Width:   W,
				Height:  H,
				Backend: be,
				Callbacks: engine.Callbacks{
					OnBuild: func(s *engine.Surface, _ content.DirtyScope) {
						if cv == nil {
							cv = canvas.NewCanvas(s, 0, 0)
							imgPix := make([]byte, 4*4*4)
							for i := 0; i < len(imgPix); i += 4 {
								imgPix[i], imgPix[i+1], imgPix[i+2], imgPix[i+3] = 0, 220, 0, 255
							}
							var ok bool
							imgH, ok = cv.PinImage(4, 4, 16, 0, imgPix)
							if !ok {
								t.Fatal("PinImage failed")
							}
						}
						lay := s.Runtime().Text.Layout(text.Params{
							Text:  "MMMMMMMMMMMMMM",
							Style: text.Style{Size: 18, Weight: 700},
						})
						var pb paint.PathBuilder
						pb.Rect(10, 52, 130, 14)

						sink.Reset(cv, false)
						painter.Reset(&sink)
						// Unclipped black backdrop.
						painter.FillRect(geom.RectF{X: 0, Y: 0, W: W, H: H}, paint.Black)

						// Clipped group straddling clipRect on left & right.
						painter.PushClip(clipRect)
						painter.Shadow(geom.RectF{X: 24, Y: 24, W: 84, H: 12}, paint.ShadowStyle{
							Blur:  6,
							Color: paint.Hex(0xFFFFFF),
						})
						painter.TextColored(paint.PtF{X: 8, Y: 26}, lay, paint.Hex(0xEF4444), []paint.TextColorSpan{
							{Start: 4, End: 10, Color: paint.Hex(0x3B82F6)},
						})
						painter.FillPath(pb.Commands(), paint.FillNonZero, paint.Hex(0xF59E0B))
						painter.Image(geom.RectF{X: 10, Y: 72, W: 130, H: 14}, [4]float32{}, imgH, geom.RectF{W: 1, H: 1}, paint.White)
						painter.RoundedRect(geom.RectF{X: 10, Y: 92, W: 130, H: 14}, [4]float32{6, 6, 6, 6}, paint.Hex(0xEC4899))
						painter.PopClip()

						// Unclipped white square drawn AFTER clipped group overlapping (50..66, 52..66)
						// to verify intra-chunk painter's order is preserved.
						painter.FillRect(geom.RectF{X: 50, Y: 52, W: 16, H: 14}, paint.White)
						cv.CommitBase()
					},
				},
			})
			if err != nil {
				t.Fatalf("NewHarness(%s): %v", be, err)
			}
			defer h.Close()

			h.Surface.MarkDirty(content.DirtyTree)
			if !h.StepFrame(0) {
				t.Fatal("StepFrame failed")
			}
			w, hp, pix := h.Readback()
			if w != W || hp != H {
				t.Fatalf("unexpected readback dims %dx%d", w, hp)
			}

			// 1. Zero leaked pixels outside clipRect (entire outside region must stay pure black).
			leaked := 0
			for y := 0; y < H; y++ {
				for x := 0; x < W; x++ {
					if x >= int(clipRect.X) && x < int(clipRect.X+clipRect.W) &&
						y >= int(clipRect.Y) && y < int(clipRect.Y+clipRect.H) {
						continue
					}
					i := (y*w + x) * 4
					if pix[i] > 2 || pix[i+1] > 2 || pix[i+2] > 2 {
						leaked++
					}
				}
			}
			if leaked != 0 {
				t.Fatalf("%s: expected 0 leaked pixels outside clipRect %v, got %d", be, clipRect, leaked)
			}

			// 2. Verify clipped text, path, image, and rounded rect rendered inside clipRect.
			countNonBlack := func(x0, y0, x1, y1 int) int {
				n := 0
				for y := y0; y < y1; y++ {
					for x := x0; x < x1; x++ {
						i := (y*w + x) * 4
						if pix[i] > 30 || pix[i+1] > 30 || pix[i+2] > 30 {
							n++
						}
					}
				}
				return n
			}
			if n := countNonBlack(32, 26, 98, 46); n == 0 {
				t.Fatalf("%s: expected clipped text pixels inside clipRect", be)
			}
			if n := countNonBlack(34, 54, 46, 64); n == 0 {
				t.Fatalf("%s: expected clipped FillPath pixels inside clipRect", be)
			}
			if n := countNonBlack(34, 74, 96, 84); n == 0 {
				t.Fatalf("%s: expected clipped Image pixels inside clipRect", be)
			}
			if n := countNonBlack(34, 94, 96, 104); n == 0 {
				t.Fatalf("%s: expected clipped RoundedRect pixels inside clipRect", be)
			}

			// 3. Verify unclipped white overlay painted ON TOP of the clipped orange path at (58, 59).
			ov := (59*w + 58) * 4
			if pix[ov] < 240 || pix[ov+1] < 240 || pix[ov+2] < 240 {
				t.Fatalf("%s: expected post-clip unclipped white rect on top at (58,59), got RGBA=%v", be, pix[ov:ov+4])
			}
		})
	}
}

func TestCanvasSinkRoundedClipCorners(t *testing.T) {
	t.Parallel()
	for _, be := range enginetest.AvailableBackends() {
		be := be
		t.Run(be, func(t *testing.T) {
			var cv *canvas.Canvas
			var sink canvas.CanvasSink
			var painter paint.Painter

			const (
				W = 96
				H = 96
			)
			clip := geom.RectF{X: 16, Y: 16, W: 64, H: 64}
			radii := [4]float32{20, 20, 20, 20}

			h, err := enginetest.NewHarness(enginetest.HarnessOptions{
				Width:   W,
				Height:  H,
				Backend: be,
				Callbacks: engine.Callbacks{
					OnBuild: func(s *engine.Surface, _ content.DirtyScope) {
						if cv == nil {
							cv = canvas.NewCanvas(s, 0, 0)
						}
						var pb paint.PathBuilder
						pb.Rect(0, 0, W, H)

						sink.Reset(cv, false)
						painter.Reset(&sink)
						painter.FillRect(geom.RectF{X: 0, Y: 0, W: W, H: H}, paint.Black)
						painter.PushRoundedClip(clip, radii)
						painter.FillRect(geom.RectF{X: 0, Y: 0, W: W, H: H}, paint.Hex(0x2563EB))
						painter.FillPath(pb.Commands(), paint.FillNonZero, paint.Hex(0x22C55E))
						painter.PopClip()
						cv.CommitBase()
					},
				},
			})
			if err != nil {
				t.Fatalf("NewHarness(%s): %v", be, err)
			}
			defer h.Close()

			h.Surface.MarkDirty(content.DirtyTree)
			if !h.StepFrame(0) {
				t.Fatal("StepFrame failed")
			}
			w, _, pix := h.Readback()

			// Center must be bright green.
			c := (48*w + 48) * 4
			if pix[c+1] < 180 {
				t.Fatalf("%s: expected green inside rounded clip center, got RGBA=%v", be, pix[c:c+4])
			}
			// All four rounded corners inside clip's bounding box but outside the r=20 arc must remain black.
			corners := [][2]int{{17, 17}, {78, 17}, {17, 78}, {78, 78}}
			for _, pt := range corners {
				i := (pt[1]*w + pt[0]) * 4
				if pix[i] > 5 || pix[i+1] > 5 || pix[i+2] > 5 {
					t.Fatalf("%s: rounded clip corner (%d,%d) leaked RGBA=%v", be, pt[0], pt[1], pix[i:i+4])
				}
			}
		})
	}
}

func TestCanvasSinkClipLayerReuseAndLeakFree(t *testing.T) {
	t.Parallel()
	h, err := enginetest.NewHarness(enginetest.HarnessOptions{Width: 128, Height: 96})
	if err != nil {
		t.Fatalf("NewHarness: %v", err)
	}
	defer h.Close()

	lt := h.Surface.Scene().Layers()
	parentL, _ := lt.Alloc(scene.LayerDesc{Parent: 0, Flags: scene.LayerVisible, Opacity: 1, Transform: scene.IdentityTransform()})
	cv := canvas.NewCanvas(h.Surface, parentL, 0)
	defer cv.Free()

	lay := h.Surface.Runtime().Text.Layout(text.Params{
		Text:  "Hello world clipping",
		Style: text.Style{Size: 16},
	})
	var sink canvas.CanvasSink
	var p paint.Painter

	// 1. Primitives strictly inside PushClip must allocate 0 child clip layers.
	liveBefore := lt.LiveCount()
	sink.Reset(cv, false)
	p.Reset(&sink)
	p.PushClip(geom.RectF{X: 0, Y: 0, W: 128, H: 96})
	p.RoundedRect(geom.RectF{X: 8, Y: 8, W: 40, H: 20}, [4]float32{4, 4, 4, 4}, paint.White)
	p.PopClip()
	cv.CommitBase()
	if got := lt.LiveCount(); got != liveBefore {
		t.Fatalf("strictly-inside clipped draw allocated clip layers: got count=%d want=%d", got, liveBefore)
	}

	// 2. Straddling text under PushClip allocates 1 child clip layer; identical redraw reuses it with 0 Version churn.
	drawClipped := func() {
		sink.Reset(cv, false)
		p.Reset(&sink)
		p.PushClip(geom.RectF{X: 16, Y: 8, W: 40, H: 24})
		p.Text(paint.PtF{X: 4, Y: 10}, lay, paint.White)
		p.PopClip()
		cv.CommitBase()
	}
	drawClipped()
	countAfter1 := lt.LiveCount()
	if countAfter1 != liveBefore+1 {
		t.Fatalf("expected 1 child clip layer, got delta=%d", countAfter1-liveBefore)
	}
	verAfter1 := lt.Version()
	drawClipped()
	if lt.LiveCount() != countAfter1 {
		t.Fatalf("expected in-place clip layer reuse without growth: got %d want %d", lt.LiveCount(), countAfter1)
	}
	if lt.Version() != verAfter1 {
		t.Fatalf("expected unchanged LayerTable.Version on steady-state clipped redraw: got %d want %d", lt.Version(), verAfter1)
	}

	// 3. SetLayer reparents active child clip layers cleanly.
	parentL2, _ := lt.Alloc(scene.LayerDesc{Parent: 0, Flags: scene.LayerVisible, Opacity: 1, Transform: scene.IdentityTransform()})
	cv.SetLayer(parentL2, 0, 1)
	prims := h.Surface.Scene().Slab().ChunkPrimitives(canvas.BaseChunkForTest(cv))
	if len(prims) == 0 {
		t.Fatal("expected emitted glyph primitives")
	}
	clipID := prims[0].LayerID
	if clipID == parentL2 {
		t.Fatal("expected clipped glyph to stay on child clip layer")
	}
	if desc, ok := lt.Get(clipID); !ok || desc.Parent != parentL2 {
		t.Fatalf("expected child clip layer %d to reparent to %d, got ok=%v parent=%d", clipID, parentL2, ok, desc.Parent)
	}

	// 4. Redrawing without clip frees the child clip layer cleanly.
	sink.Reset(cv, false)
	p.Reset(&sink)
	p.FillRect(geom.RectF{X: 0, Y: 0, W: 16, H: 16}, paint.White)
	cv.CommitBase()
	if got := lt.LiveCount(); got != liveBefore+1 { // +1 for parentL2
		t.Fatalf("expected unused clip layer to be freed, got count=%d want=%d", got, liveBefore+1)
	}
}

func BenchmarkCanvasSinkClippedZeroAlloc(b *testing.B) {
	h, err := enginetest.NewHarness(enginetest.HarnessOptions{Width: 256, Height: 256})
	if err != nil {
		b.Fatalf("NewHarness: %v", err)
	}
	defer h.Close()

	cv := canvas.NewCanvas(h.Surface, 0, 0)
	defer cv.Free()

	lay := h.Surface.Runtime().Text.Layout(text.Params{
		Text:  "Clipped zero-alloc steady frame text",
		Style: text.Style{Size: 14},
	})
	var pb paint.PathBuilder
	pb.RoundedRect(0, 0, 120, 40, [4]float32{6, 6, 6, 6})
	cp := paint.NewPath(pb.Commands())

	var sink canvas.CanvasSink
	var p paint.Painter
	clip := geom.RectF{X: 16, Y: 16, W: 90, H: 60}
	radii := [4]float32{8, 8, 8, 8}

	run := func() {
		sink.Reset(cv, false)
		p.Reset(&sink)
		p.PushRoundedClip(clip, radii)
		p.FillCompiledPath(cp, paint.FillNonZero, paint.Hex(0x3B82F6))
		p.Text(paint.PtF{X: 8, Y: 24}, lay, paint.White)
		p.PopClip()
		cv.CommitBase()
	}
	run()

	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		run()
	}
}
