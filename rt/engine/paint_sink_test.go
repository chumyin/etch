package engine_test

import (
	"math"
	"testing"

	"github.com/ekesti/etch/gfx/geom"
	"github.com/ekesti/etch/gfx/paint"
	"github.com/ekesti/etch/gfx/scene"
	"github.com/ekesti/etch/gfx/text"
	"github.com/ekesti/etch/internal/os/content"
	"github.com/ekesti/etch/rt/engine"
	"github.com/ekesti/etch/rt/enginetest"
)

func TestCanvasSinkDrawsAndOverlays(t *testing.T) {
	var canvas *engine.Canvas
	var sink engine.CanvasSink
	var painter paint.Painter

	h, err := enginetest.NewHarness(enginetest.HarnessOptions{
		Width:  96,
		Height: 96,
		Callbacks: engine.Callbacks{
			OnBuild: func(s *engine.Surface, _ content.DirtyScope) {
				canvas = engine.NewCanvas(s, 0, 0)
				lay := s.Runtime().Text.Layout(text.Params{
					Text:  "Hi",
					Style: text.Style{Size: 14},
				})
				sink.Reset(canvas, false)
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
				canvas.CommitBase()

				// Overlay stream
				sink.Reset(canvas, true)
				painter.Reset(&sink)
				painter.OverlayFill(geom.RectF{X: 12, Y: 12, W: 20, H: 10}, [4]float32{}, paint.HexA(0xFF000080))
				canvas.CommitOver()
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
	if canvas == nil || !engine.CanvasBaseChunkForTest(canvas).Valid() || !engine.CanvasOverChunkForTest(canvas).Valid() {
		t.Fatalf("expected valid base and overlay chunks on Canvas, chunk=%v over=%v", engine.CanvasBaseChunkForTest(canvas), engine.CanvasOverChunkForTest(canvas))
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
	sub := canvas.AllocSubChunk(2, []scene.Primitive{
		scene.InlineRectPrimitive(0, 0, 0, 10, 10, [4]float32{}, 0, scene.PackRGBA8(255, 255, 255, 255)),
	})
	newLayer, _ := h.Surface.Scene().Layers().Alloc(scene.LayerDesc{Parent: 0, Flags: scene.LayerVisible, Opacity: 1})
	canvas.SetLayer(newLayer, 0, 1)
	if sp := h.Surface.Scene().Slab().ChunkPrimitives(sub); len(sp) != 1 || sp[0].LayerID != newLayer {
		t.Fatalf("expected Canvas.SetLayer to migrate sub-chunks to layer %d, got %v", newLayer, sp)
	}
	canvas.Clear()
	if engine.CanvasBaseChunkForTest(canvas).Valid() || engine.CanvasOverChunkForTest(canvas).Valid() || !sub.Valid() {
		t.Fatal("expected Clear() to release base and overlay chunks while preserving sub-chunks")
	}
	canvas.Free()
}

func TestCanvasSinkImageAndClipCull(t *testing.T) {
	h, err := enginetest.NewHarness(enginetest.HarnessOptions{Width: 48, Height: 48})
	if err != nil {
		t.Fatalf("NewHarness: %v", err)
	}
	defer h.Close()

	canvas := engine.NewCanvas(h.Surface, 0, 0)
	defer canvas.Free()

	imgPix := make([]byte, 4*4*4)
	for i := 0; i < len(imgPix); i += 4 {
		imgPix[i], imgPix[i+1], imgPix[i+2], imgPix[i+3] = 0, 255, 0, 255
	}
	imgH, ok := canvas.PinImage(4, 4, 16, 0, imgPix)
	if !ok {
		t.Fatal("PinImage failed")
	}

	var sink engine.CanvasSink
	var p paint.Painter
	sink.Reset(canvas, false)
	p.Reset(&sink)
	p.PushClip(geom.RectF{X: 0, Y: 0, W: 24, H: 24})
	p.Image(geom.RectF{X: 4, Y: 4, W: 8, H: 8}, [4]float32{}, imgH, geom.RectF{W: 1, H: 1}, paint.White)
	// Outside clip -> culled cleanly.
	p.FillRect(geom.RectF{X: 30, Y: 30, W: 10, H: 10}, paint.Hex(0xFF0000))
	p.PopClip()

	if engine.CanvasPrimCountForTest(canvas) != 1 {
		t.Fatalf("expected 1 primitive (second culled by clip), got %d", engine.CanvasPrimCountForTest(canvas))
	}
	canvas.CommitBase()
	if !engine.CanvasBaseChunkForTest(canvas).Valid() {
		t.Fatal("expected valid chunk after Image CommitBase")
	}
}

func BenchmarkCanvasSinkZeroAlloc(b *testing.B) {
	h, err := enginetest.NewHarness(enginetest.HarnessOptions{Width: 256, Height: 256})
	if err != nil {
		b.Fatalf("NewHarness: %v", err)
	}
	defer h.Close()

	canvas := engine.NewCanvas(h.Surface, 0, 0)
	defer canvas.Free()

	var pb paint.PathBuilder
	pb.RoundedRect(0, 0, 80, 40, [4]float32{6, 6, 6, 6})
	cmds := pb.Commands()

	var sink engine.CanvasSink
	var p paint.Painter
	rect := geom.RectF{X: 0, Y: 0, W: 120, H: 60}
	col := paint.Hex(0x3B82F6)
	border := paint.BorderStyle{Width: 1, Color: paint.White, SubStyle: scene.BorderSolid}

	// Warm up slice capacities & PathCache.
	sink.Reset(canvas, false)
	p.Reset(&sink)
	p.PushTranslate(12, 16)
	p.RoundedRect(rect, [4]float32{6, 6, 6, 6}, col)
	p.Border(rect, border)
	p.FillPath(cmds, paint.FillNonZero, col)
	p.PopTransform()
	canvas.CommitBase()

	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		sink.Reset(canvas, false)
		p.Reset(&sink)
		p.PushTranslate(12, 16)
		p.RoundedRect(rect, [4]float32{6, 6, 6, 6}, col)
		p.Border(rect, border)
		p.FillPath(cmds, paint.FillNonZero, col)
		p.PopTransform()
		canvas.CommitBase()
	}
}
