package canvas_test

import (
	"fmt"
	"image"
	"testing"
	"time"

	"github.com/ekesti/etch/gfx/scene"
	"github.com/ekesti/etch/gfx/text"
	"github.com/ekesti/etch/internal/os/content"
	"github.com/ekesti/etch/internal/os/driver"
	"github.com/ekesti/etch/rt/binding"
	"github.com/ekesti/etch/rt/canvas"
	"github.com/ekesti/etch/rt/engine"
	"github.com/ekesti/etch/rt/enginetest"
)

type testTextInputClient struct{}

func (*testTextInputClient) TextForRange(r driver.TextRange) (string, driver.TextRange) {
	return "", r
}
func (*testTextInputClient) Selection() driver.TextSelection { return driver.TextSelection{} }
func (*testTextInputClient) MarkedRange() (driver.TextRange, bool) {
	return driver.TextRange{}, false
}
func (*testTextInputClient) ReplaceText(*driver.TextRange, string)                     {}
func (*testTextInputClient) SetMarkedText(*driver.TextRange, string, driver.TextRange) {}
func (*testTextInputClient) UnmarkText()                                               {}
func (*testTextInputClient) BoundsForRange(driver.TextRange) (driver.RectF, driver.TextRange, bool) {
	return driver.RectF{}, driver.TextRange{}, false
}
func (*testTextInputClient) IndexForPoint(float64, float64) (int, bool) { return 0, false }

func TestTextBlockOriginAffinityLazyChunksZOrderAndIMEOptions(t *testing.T) {
	t.Parallel()
	h, err := enginetest.NewHarness(enginetest.HarnessOptions{Width: 320, Height: 200})
	if err != nil {
		t.Fatalf("NewHarness: %v", err)
	}
	defer h.Close()

	fg, _ := h.Surface.Scene().Params().Alloc(scene.ParamEntry{Color: binding.PremulRGBA(1, 1, 1, 1)})
	sel, _ := h.Surface.Scene().Params().Alloc(scene.ParamEntry{Color: binding.PremulRGBA(0.2, 0.5, 0.9, 0.4)})

	tb := canvas.NewTextBlock(h.Surface, canvas.TextBlockSpec{
		Layer:    0,
		ZOrder:   3,
		OriginX:  24,
		OriginY:  40,
		FgParam:  fg,
		SelParam: sel,
		Params: text.Params{
			Text:  "alpha beta gamma delta",
			Style: text.Style{Size: 16},
			Width: 95,
		},
	})
	defer tb.Free()

	// Static label: allocates only 1 chunk (selChunk == 0, caretChunk == 0) and offsets primitives by OriginX/OriginY.
	if !tb.Sync() {
		t.Fatal("expected initial Sync to emit glyph chunk")
	}
	if !tb.ChunkID().Valid() || canvas.TextBlockSelChunkForTest(tb) != 0 || canvas.TextBlockCaretChunkForTest(tb) != 0 {
		t.Fatalf("expected lazy overlays unallocated on static block, got chunk=%v sel=%v caret=%v", tb.ChunkID(), canvas.TextBlockSelChunkForTest(tb), canvas.TextBlockCaretChunkForTest(tb))
	}
	prims := append([]scene.Primitive(nil), h.Surface.Scene().Slab().ChunkPrimitives(tb.ChunkID())...)
	if len(prims) == 0 || prims[0].Bounds[0] < 20 || prims[0].Bounds[1] < 30 {
		t.Fatalf("expected OriginX=24 OriginY=40 reflected in primitives, got %+v", prims)
	}

	// SetOrigin shifts primitives cleanly.
	tb.SetOrigin(50, 70)
	if !tb.Sync() {
		t.Fatal("expected SetOrigin Sync to update primitives")
	}
	primsShifted := h.Surface.Scene().Slab().ChunkPrimitives(tb.ChunkID())
	if len(primsShifted) == 0 || primsShifted[0].Bounds[0] <= prims[0].Bounds[0]+10 || primsShifted[0].Bounds[1] <= prims[0].Bounds[1]+10 {
		t.Fatalf("expected SetOrigin(50,70) to shift primitives, before=%+v after=%+v", prims[0], primsShifted[0])
	}

	// Find soft-wrap boundary where Upstream vs Downstream caret Y differs.
	l := tb.Layout()
	if l == nil || len(l.Lines) < 2 {
		t.Fatalf("expected wrapped multi-line layout, got %+v", l)
	}
	wrapBoundary := l.Lines[1].Start
	upX, upY, _ := l.CaretAt(text.CaretPosition{Index: wrapBoundary, Affinity: text.Upstream})
	dnX, dnY, _ := l.CaretAt(text.CaretPosition{Index: wrapBoundary, Affinity: text.Downstream})
	if upY == dnY && upX == dnX {
		t.Fatalf("expected distinct Upstream vs Downstream geometry at wrap boundary %d", wrapBoundary)
	}

	// Enable selection + caret: selChunk must order before chunk, and caretChunk after chunk.
	tb.SetSelection(0, 5, wrapBoundary, true)
	tb.SetCaretPosition(text.CaretPosition{Index: wrapBoundary, Affinity: text.Upstream}, true)
	if !tb.Sync() {
		t.Fatal("expected overlay Sync to return true")
	}
	if !canvas.TextBlockSelChunkForTest(tb).Valid() || !tb.ChunkID().Valid() || !canvas.TextBlockCaretChunkForTest(tb).Valid() {
		t.Fatalf("expected sel, glyph, and caret chunks valid, got %v %v %v", canvas.TextBlockSelChunkForTest(tb), tb.ChunkID(), canvas.TextBlockCaretChunkForTest(tb))
	}
	caretUpPrims := h.Surface.Scene().Slab().ChunkPrimitives(canvas.TextBlockCaretChunkForTest(tb))
	if len(caretUpPrims) != 1 || caretUpPrims[0].Bounds[1] != upY+70 {
		t.Fatalf("expected Upstream caret at Y=%v, got %+v", upY+70, caretUpPrims)
	}

	// Downstream affinity changes caret coordinates cleanly.
	tb.SetCaretPosition(text.CaretPosition{Index: wrapBoundary, Affinity: text.Downstream}, true)
	tb.Sync()
	caretDnPrims := h.Surface.Scene().Slab().ChunkPrimitives(canvas.TextBlockCaretChunkForTest(tb))
	if len(caretDnPrims) != 1 || caretDnPrims[0].Bounds[1] != dnY+70 {
		t.Fatalf("expected Downstream caret at Y=%v, got %+v", dnY+70, caretDnPrims)
	}

	// Verify compiled frame draw order preserves selChunk -> chunk -> caretChunk.
	framePlan := h.Surface.Scene().Compile(image.Rect(0, 0, 320, 200), 1, 0)
	selIdx, glyphIdx, caretIdx := -1, -1, -1
	pos := 0
	for _, b := range framePlan.Batches {
		for pi := int(b.Range.Start); pi < int(b.Range.Start+b.Range.Count); pi++ {
			pr := framePlan.Primitives[pi]
			switch {
			case pr.ParamID == sel && selIdx == -1:
				selIdx = pos
			case pr.ShaderClass() == scene.ShaderGlyphMask && glyphIdx == -1:
				glyphIdx = pos
			case pr.ParamID == fg && pr.Bounds[0] == caretDnPrims[0].Bounds[0] && pr.Bounds[1] == caretDnPrims[0].Bounds[1] && pr.Bounds[2] == caretDnPrims[0].Bounds[2]:
				caretIdx = pos
			}
			pos++
		}
	}
	if selIdx < 0 || glyphIdx <= selIdx || caretIdx <= glyphIdx {
		t.Fatalf("expected draw order sel < glyph < caret, got sel=%d glyph=%d caret=%d", selIdx, glyphIdx, caretIdx)
	}

	// Hiding caret must free caretChunk!
	tb.SetCaretPosition(text.CaretPosition{Index: wrapBoundary, Affinity: text.Downstream}, false)
	tb.Sync()
	if canvas.TextBlockCaretChunkForTest(tb) != 0 {
		t.Fatalf("expected hiding caret to free caretChunk, got %v", canvas.TextBlockCaretChunkForTest(tb))
	}

	// Verify SyncIMEWithOptions forwards Client, NoInputMethod, OriginX/Y, and Caret affinity.
	client := &testTextInputClient{}
	tb.SetCaretPosition(text.CaretPosition{Index: wrapBoundary, Affinity: text.Upstream}, true)
	tb.SyncIMEWithOptions(10, 12, driver.TextPurposeMultiline, true, client, true)
	tis := h.TextInputState()
	if !tis.Active || tis.Purpose != driver.TextPurposeMultiline || tis.Client != client || !tis.NoInputMethod {
		t.Fatalf("expected Client/NoInputMethod/Purpose propagated in TextInputState, got %+v", tis)
	}
	if tis.Caret.X != 10+50+float64(upX) || tis.Caret.Y != 12+70+float64(upY) {
		t.Fatalf("expected SyncIMEWithOptions caret at (%v,%v), got %+v", 10+50+float64(upX), 12+70+float64(upY), tis.Caret)
	}

	// SetZOrder and SetLayer update chunks cleanly without panics or dangling state.
	tb.Sync()
	tb.SetZOrder(9)
	layer2, ok := h.Surface.Scene().Layers().Alloc(scene.LayerDesc{Parent: 0, Flags: scene.LayerVisible, Opacity: 1})
	if !ok {
		t.Fatal("failed to allocate layer2")
	}
	tb.SetLayer(layer2)
	if !tb.Sync() {
		t.Fatal("expected SetLayer Sync to re-encode primitives with new layer")
	}
	if primsLayer := h.Surface.Scene().Slab().ChunkPrimitives(tb.ChunkID()); len(primsLayer) == 0 || primsLayer[0].LayerID != layer2 {
		t.Fatalf("expected chunk primitives updated to layer %v, got %+v", layer2, primsLayer)
	}
}

func TestTextBlockSpansDecorationsOrderAndZeroAlloc(t *testing.T) {
	rt := engine.NewRuntime(engine.RuntimeOptions{Backend: "software"})
	defer rt.Close()

	s := engine.NewSurface(engine.SurfaceOptions{Runtime: rt, NoResidencyTimer: true})
	defer s.Detach()
	s.AttachTarget(engine.SurfaceTarget{InitialWidth: 320, InitialHeight: 160, InitialScale: 1})

	sc := s.Scene()
	fgParam, _ := sc.Params().Alloc(scene.ParamEntry{Color: binding.PremulRGBA(0.95, 0.95, 0.95, 1)})
	spanParam, _ := sc.Params().Alloc(scene.ParamEntry{Color: binding.PremulRGBA(0.95, 0.25, 0.25, 1)})
	bgParam, _ := sc.Params().Alloc(scene.ParamEntry{Color: binding.PremulRGBA(0.2, 0.5, 0.9, 0.35)})
	selParam, _ := sc.Params().Alloc(scene.ParamEntry{Color: binding.PremulRGBA(0.15, 0.4, 0.85, 0.5)})
	caretParam, _ := sc.Params().Alloc(scene.ParamEntry{Color: binding.PremulRGBA(1, 1, 1, 1)})
	decoParam, _ := sc.Params().Alloc(scene.ParamEntry{Color: binding.PremulRGBA(0.9, 0.8, 0.2, 1)})

	// JoinedRuns: true exercises color-span run breaking; second block with JoinedRuns: false exercises AppendLinePrimitivesSpanned.
	for _, joined := range []bool{true, false} {
		tb := canvas.NewTextBlock(s, canvas.TextBlockSpec{
			FgParam:    fgParam,
			SelParam:   selParam,
			CaretParam: caretParam,
			Params:     text.Params{Text: "Hello World\nSecond Line!", Style: text.Style{Size: 16}, Width: 280},
			Opaque:     joined,
			JoinedRuns: joined,
		})
		// Unsorted spans should be sorted cleanly without corrupting output.
		tb.SetFgSpans([]canvas.TextColorSpan{
			{Start: 12, End: 18, InlineRGBA: scene.PackRGBA8(80, 220, 120, 255)},
			{Start: 6, End: 11, Param: spanParam},
		})
		tb.SetBgSpans([]canvas.TextBgSpan{
			{Start: 12, End: 18, Param: bgParam, Radii: [4]float32{3, 3, 3, 3}, PadY: 1},
			{Start: 0, End: 5, InlineRGBA: scene.PackRGBA8(60, 60, 140, 200)},
		})
		tb.SetDecorations([]canvas.TextDecorationSpan{
			{Start: 12, End: 18, Kind: text.Underline, Style: text.LineStyle{Pattern: text.PatternWavy, Thick: 1.5, Period: 8}, Param: decoParam},
			{Start: 0, End: 5, Kind: text.Underline, Style: text.LineStyle{Pattern: text.PatternDotted, Thick: 1.5}, Param: decoParam},
			{Start: 6, End: 11, Kind: text.Strikethrough, Style: text.LineStyle{Pattern: text.PatternDashed, Thick: 1.5}, Param: decoParam},
			{Start: 19, End: 23, Kind: text.Underline, Style: text.LineStyle{Pattern: text.PatternDouble, Thick: 1}, Param: decoParam},
		})
		tb.SetSelection(2, 9, 9, true)
		tb.Sync()

		if !canvas.TextBlockSelChunkForTest(tb).Valid() || !tb.ChunkID().Valid() || !canvas.TextBlockCaretChunkForTest(tb).Valid() {
			t.Fatalf("joined=%v expected sel/glyph/caret chunks valid, got %d/%d/%d", joined, canvas.TextBlockSelChunkForTest(tb), tb.ChunkID(), canvas.TextBlockCaretChunkForTest(tb))
		}
		selPrims := sc.Slab().ChunkPrimitives(canvas.TextBlockSelChunkForTest(tb))
		if len(selPrims) < 3 {
			t.Fatalf("joined=%v expected >= 3 overlay prims (2 bg + sel), got %d", joined, len(selPrims))
		}
		if selPrims[0].ParamID != 0 || (selPrims[0].Flags&scene.PrimFlagInlineColor) == 0 || selPrims[len(selPrims)-1].ParamID != selParam {
			t.Fatalf("joined=%v expected bg spans ordered before selection rect, got %+v", joined, selPrims)
		}

		glyphPrims := sc.Slab().ChunkPrimitives(tb.ChunkID())
		var sawDefaultFg, sawSpanParam, sawInlineSpan, sawDeco bool
		for _, p := range glyphPrims {
			if p.Kind == scene.PrimGlyph {
				if p.ParamID == fgParam {
					sawDefaultFg = true
				}
				if p.ParamID == spanParam {
					sawSpanParam = true
				}
				if p.ParamID == 0 && (p.Flags&scene.PrimFlagInlineColor) != 0 {
					sawInlineSpan = true
				}
			}
			if p.Kind == scene.PrimDecoration {
				sawDeco = true
			}
		}
		if !sawDefaultFg || !sawSpanParam || !sawInlineSpan || !sawDeco {
			t.Fatalf("joined=%v missing prim types: default=%v spanParam=%v inline=%v deco=%v", joined, sawDefaultFg, sawSpanParam, sawInlineSpan, sawDeco)
		}

		// Clearing bg+sel keeps selChunk alive cleanly and allocates 0 in steady Sync().
		tb.Sync()
		allocs := testing.AllocsPerRun(50, func() {
			tb.Sync()
		})
		if allocs != 0 {
			t.Fatalf("joined=%v expected 0 allocs/op on steady TextBlock.Sync(), got %v", joined, allocs)
		}
		tb.SetBgSpans(nil)
		tb.SetSelection(0, 0, 0, false)
		tb.Sync()
		if !canvas.TextBlockSelChunkForTest(tb).Valid() {
			t.Fatalf("joined=%v expected empty selChunk kept alive cleanly", joined)
		}
		tb.Free()
	}

	// Render a frame with spans and verify pixels were produced.
	tb2 := canvas.NewTextBlock(s, canvas.TextBlockSpec{
		OriginX:    12,
		OriginY:    12,
		FgParam:    fgParam,
		SelParam:   selParam,
		CaretParam: caretParam,
		Params:     text.Params{Text: "Etch Spans", Style: text.Style{Size: 18}},
	})
	tb2.SetDecorations([]canvas.TextDecorationSpan{{Start: 0, End: 10, Kind: text.Underline, Style: text.LineStyle{Pattern: text.PatternWavy, Thick: 1.5}, Param: decoParam}})
	tb2.Sync()
	defer tb2.Free()
	s.StepFrame(driver.SurfaceEvent{Timestamp: 8 * time.Millisecond})
	_, _, px := s.Capture()
	nonZero := false
	for _, b := range px {
		if b != 0 {
			nonZero = true
			break
		}
	}
	if !nonZero {
		t.Fatal("expected TextBlock spans + wavy underline to render non-zero pixels")
	}
}

func TestTextBlockSetColorNoRelayoutAndSurfaceMarkScopeDirty(t *testing.T) {
	rt := engine.NewRuntime(engine.RuntimeOptions{Backend: "software"})
	defer rt.Close()

	s := engine.NewSurface(engine.SurfaceOptions{Runtime: rt, NoResidencyTimer: true})
	defer s.Detach()
	s.AttachTarget(engine.SurfaceTarget{InitialWidth: 200, InitialHeight: 80, InitialScale: 1})

	tb := canvas.NewTextBlock(s, canvas.TextBlockSpec{
		InlineRGBA: scene.PackRGBA8(255, 0, 0, 255),
		Params:     text.Params{Text: "Hello Color", Style: text.Style{Size: 16}},
	})
	tb.Sync()
	defer tb.Free()
	origLayout := tb.Layout()

	// Switch to ParamID in place without re-shaping.
	pBlue, _ := s.Scene().Params().Alloc(scene.ParamEntry{Color: [4]float32{0, 0, 1, 1}})
	if !tb.SetColor(pBlue, 0) {
		t.Fatal("SetColor(pBlue) returned false")
	}
	if canvas.TextBlockLayoutDirtyForTest(tb) {
		t.Fatal("SetColor should not dirty layout")
	}
	if !tb.Sync() {
		t.Fatal("expected Sync to update glyph chunk after SetColor")
	}
	if tb.Layout() != origLayout {
		t.Fatal("SetColor should preserve cached text.Layout pointer without reshaping")
	}
	prims := s.Scene().Slab().ChunkPrimitives(tb.ChunkID())
	if len(prims) == 0 || prims[0].ParamID != pBlue || prims[0].Flags&scene.PrimFlagInlineColor != 0 {
		t.Fatalf("unexpected primitives after SetColor(pBlue): %+v", prims)
	}

	// Concurrent MarkScopeDirty + L1 WatchToken merged & deduplicated in DrainDirtyScopes with 0 allocs.
	tok := s.Bindings().AddColorToken([4]float32{1, 1, 1, 1})
	s.Bindings().WatchToken(tok, 4)
	s.Bindings().SetTokenColor(tok, [4]float32{0.5, 0.5, 0.5, 1})

	done := make(chan struct{})
	go func() {
		defer close(done)
		s.MarkScopeDirty(2)
		s.MarkScopeDirty(4)
		s.MarkScopeDirty(9)
	}()
	<-done

	var buf []uint32
	got := s.DrainDirtyScopes(buf)
	if len(got) != 3 || got[0] != 2 || got[1] != 4 || got[2] != 9 {
		t.Fatalf("DrainDirtyScopes = %v, want [2 4 9]", got)
	}
	allocs := testing.AllocsPerRun(50, func() {
		s.MarkScopeDirty(2)
		s.MarkScopeDirty(9)
		got = s.DrainDirtyScopes(got)
	})
	if allocs != 0 {
		t.Fatalf("expected 0 allocs in MarkScopeDirty+DrainDirtyScopes, got %v", allocs)
	}
}

func TestTextBlockEditAuditParityRecolorAndIME(t *testing.T) {
	var tb *canvas.TextBlock
	var fgParam, selParam scene.ParamID
	h, err := enginetest.NewHarness(enginetest.HarnessOptions{
		Width:   220,
		Height:  100,
		Backend: canvasAuditBackend(),
		Callbacks: engine.Callbacks{
			OnBuild: func(s *engine.Surface, dirty content.DirtyScope) {
				if dirty&content.DirtyTree == 0 {
					return
				}
				sc := s.Scene()
				fgParam, _ = sc.Params().Alloc(scene.ParamEntry{Color: binding.PremulRGBA(0.95, 0.95, 0.98, 1)})
				selParam, _ = sc.Params().Alloc(scene.ParamEntry{Color: binding.PremulRGBA(0.2, 0.45, 0.85, 0.45)})
				sc.AllocChunk(0, 0, []scene.Primitive{
					scene.InlineRectPrimitive(0, 0, 0, 220, 100, [4]float32{}, 0, scene.PackRGBA8(18, 22, 28, 255)),
				})
				tb = canvas.NewTextBlock(s, canvas.TextBlockSpec{
					Layer:    0,
					ZOrder:   1,
					FgParam:  fgParam,
					SelParam: selParam,
					Shade:    text.Flat,
					Params:   text.Params{Text: "Hello", Style: text.Style{Size: 16}, Width: 200},
				})
				tb.Sync()
			},
			OnCommit: func(s *engine.Surface, dirty content.DirtyScope) {
				if dirty&(content.DirtyLayout|content.DirtyPaint) != 0 && tb != nil {
					tb.Sync()
				}
			},
		},
	})
	if err != nil {
		t.Fatalf("NewHarness(metal): %v", err)
	}
	defer h.Close()

	h.Surface.MarkDirty(content.DirtyTree)
	h.StepFrame(0)

	// Incremental TextBlock edit + selection + IME without DirtyTree rebuild.
	beforeRebuilds := h.Runtime.Probe.Summary().RootRebuilds
	tb.SetText("Hello Etch!")
	tb.SetSelection(0, 5, 11, true)
	tb.SyncIME(10, 12, driver.TextPurposeNormal, true)
	h.StepFrame(8 * time.Millisecond)

	if h.Runtime.Probe.Summary().RootRebuilds != beforeRebuilds {
		t.Fatalf("TextBlock edit triggered unwanted RootRebuild (%d -> %d)", beforeRebuilds, h.Runtime.Probe.Summary().RootRebuilds)
	}
	tis := h.TextInputState()
	if !tis.Active || tis.Caret.H <= 0 {
		t.Fatalf("expected active IME caret rect, got on=%v caret=%+v", tis.Active, tis.Caret)
	}

	// Verify Metal incremental edit pixel-matches a clean fresh full rebuild.
	h.AssertAuditParity(t, func(sc *scene.Scene) {
		pFg, _ := sc.Params().Alloc(scene.ParamEntry{Color: binding.PremulRGBA(0.95, 0.95, 0.98, 1)})
		pSel, _ := sc.Params().Alloc(scene.ParamEntry{Color: binding.PremulRGBA(0.2, 0.45, 0.85, 0.45)})
		sc.AllocChunk(0, 0, []scene.Primitive{
			scene.InlineRectPrimitive(0, 0, 0, 220, 100, [4]float32{}, 0, scene.PackRGBA8(18, 22, 28, 255)),
		})
		l := h.Runtime.Text.Layout(text.Params{Text: "Hello Etch!", Style: text.Style{Size: 16}, Width: 200})
		var prims []scene.Primitive
		for _, r := range l.SelectionVisual(0, 5, false) {
			prims = append(prims, scene.RectPrimitive(0, r.X, r.Y, r.W, r.H, [4]float32{}, 0, pSel, 0))
		}
		for li := range l.Lines {
			prims = h.Runtime.Text.AppendLinePrimitives(prims, l, li, 0, pFg, 0, 1, text.Flat, false)
		}
		cx, cy, ch := l.Caret(11)
		prims = append(prims, scene.RectPrimitive(0, cx, cy, 1.5, ch, [4]float32{}, 0, pFg, 0))
		sc.AllocChunk(0, 1, prims)
	}, 1)

	// Verify selection/caret updates leave glyph ChunkID primitives untouched and allocate 0 bytes.
	glyphPrimsBefore := append([]scene.Primitive(nil), h.Surface.Scene().Slab().ChunkPrimitives(tb.ChunkID())...)
	// Warm once so selPrims/selBuf hit steady-state capacity, then assert 0 allocs/op.
	tb.SetSelection(1, 6, 6, true)
	tb.Sync()
	tb.SyncIME(10, 12, driver.TextPurposeNormal, true)
	caretFlip := 0
	allocs := testing.AllocsPerRun(50, func() {
		caretFlip++
		if caretFlip&1 == 0 {
			tb.SetSelection(0, 5, 5, true)
		} else {
			tb.SetSelection(1, 6, 6, true)
		}
		tb.Sync()
		tb.SyncIME(10, 12, driver.TextPurposeNormal, true)
	})
	if allocs != 0 {
		t.Fatalf("expected 0 allocs/op on TextBlock SetSelection+Sync+SyncIME, got %v", allocs)
	}
	glyphPrimsAfter := h.Surface.Scene().Slab().ChunkPrimitives(tb.ChunkID())
	if len(glyphPrimsAfter) != len(glyphPrimsBefore) || glyphPrimsAfter[0] != glyphPrimsBefore[0] {
		t.Fatal("expected selection/caret update not to rewrite glyph ChunkID")
	}
}

func TestTextBlockSimpleFastPathParityAndZeroAlloc(t *testing.T) {
	h, err := enginetest.NewHarness(enginetest.HarnessOptions{Width: 320, Height: 200})
	if err != nil {
		t.Fatalf("NewHarness: %v", err)
	}
	defer h.Close()

	fg, _ := h.Surface.Scene().Params().Alloc(scene.ParamEntry{Color: binding.PremulRGBA(0.95, 0.95, 0.98, 1)})
	sel, _ := h.Surface.Scene().Params().Alloc(scene.ParamEntry{Color: binding.PremulRGBA(0.2, 0.45, 0.85, 0.45)})
	style := text.Style{Size: 14}

	scale := h.Surface.Scale()
	if scale <= 0 {
		scale = 1
	}

	// Warm simpleRunFont glyph & pair caches and raster atlas for digits and labels.
	warmVals := []string{"12.3%", "45.6%", "78.9%", "90.4%", "0123456789.%"}
	for i := range 40 {
		txt := fmt.Sprintf("%s %d", warmVals[i%len(warmVals)], i)
		l := h.Runtime.Text.Layout(text.Params{Text: txt, Style: style})
		for li := range l.Lines {
			_ = h.Runtime.Text.AppendLinePrimitives(nil, l, li, 0, fg, 0, scale, text.Flat, false)
		}
	}

	tb := canvas.NewTextBlock(h.Surface, canvas.TextBlockSpec{
		Layer:    0,
		ZOrder:   2,
		OriginX:  12,
		OriginY:  20,
		FgParam:  fg,
		SelParam: sel,
		Shade:    text.Flat,
		Params:   text.Params{Text: "12.3%", Style: style, Align: text.Center, Width: 100},
	})
	defer tb.Free()

	if !tb.Sync() {
		t.Fatal("expected initial Sync to emit primitives")
	}
	if tb.Sync() {
		t.Fatal("expected clean repeat Sync to be a no-op")
	}

	gotPrims := append([]scene.Primitive(nil), h.Surface.Scene().Slab().ChunkPrimitives(tb.ChunkID())...)
	wFast, hFast := tb.Size()
	cwFast, chFast := tb.CachedSize()
	baseFast := tb.FirstBaseline()

	// Lazy Layout() must materialize full layout cleanly with identical metrics/primitives.
	l := tb.Layout()
	if l == nil || len(l.Lines) != 1 {
		t.Fatalf("expected materialized single-line layout, got %v", l)
	}
	if wFast != l.Width || hFast != l.Height || cwFast != l.Width || chFast != l.Height || baseFast != l.Lines[0].Baseline {
		t.Fatalf("size/baseline mismatch fast=(%v,%v,%v,%v,%v) layout=(%v,%v,%v)",
			wFast, hFast, cwFast, chFast, baseFast, l.Width, l.Height, l.Lines[0].Baseline)
	}
	wantPrims := h.Runtime.Text.AppendLinePrimitives(nil, l, 0, 0, fg, 0, scale, text.Flat, false)
	for i := range wantPrims {
		wantPrims[i].Bounds[0] += 12
		wantPrims[i].Bounds[1] += 20
	}
	if len(gotPrims) != len(wantPrims) {
		t.Fatalf("prim count got=%d want=%d", len(gotPrims), len(wantPrims))
	}
	for i := range wantPrims {
		if gotPrims[i] != wantPrims[i] {
			t.Fatalf("prim[%d] mismatch:\n got=%+v\nwant=%+v", i, gotPrims[i], wantPrims[i])
		}
	}

	// Verify steady-state SetText + Sync allocates 0 bytes on simple fast path.
	cycle := []string{"12.3%", "45.6%", "78.9%", "90.4%"}
	for _, s := range cycle {
		tb.SetText(s)
		tb.Sync()
	}
	idx := 0
	allocs := testing.AllocsPerRun(50, func() {
		idx++
		tb.SetText(cycle[idx%len(cycle)])
		tb.Sync()
	})
	if allocs != 0 {
		t.Fatalf("expected 0 allocs/op on steady TextBlock SetText+Sync, got %v", allocs)
	}

	// Transitioning to selection overlay must materialize layout and emit selChunk cleanly.
	tb.SetSelection(0, 2, 2, true)
	if !tb.Sync() {
		t.Fatal("expected Sync after SetSelection to update chunks")
	}
	if !tb.HasActiveOverlay() || tb.Layout() == nil {
		t.Fatal("expected active overlay and materialized layout after SetSelection")
	}
}
