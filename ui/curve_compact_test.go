package ui

import (
	"math"
	"testing"
	"time"

	"ekesti.dev/etch/gfx/geom"
	"ekesti.dev/etch/gfx/svg"
	"ekesti.dev/etch/gfx/text"
	"ekesti.dev/etch/internal/gfx/scene"
	"ekesti.dev/etch/internal/gpu/software"
)

func countNonTransparentPixels(pix []byte, stride, x0, y0, x1, y1 int) int {
	n := 0
	for y := y0; y < y1; y++ {
		row := pix[y*stride:]
		for x := x0; x < x1; x++ {
			if row[x*4+3] > 20 {
				n++
			}
		}
	}
	return n
}

func TestVectorTextTranslationReusesCurveShapeAndPositionsAccurately(t *testing.T) {
	sw := software.NewRenderer(500, 320, 1)
	posX := NewState(float32(20))
	posY := NewState(float32(20))

	v := newHeadlessView(sw, 500, 320, 1, func(c *Ctx) {
		Box(c).Size(Px(500), Px(320)).Body(func() {
			Box(c).Pos(posX.Get(c), posY.Get(c)).Body(func() {
				Text(c, "HH", text.Style{Size: 72}).Fg(Hex(0xFFFFFF))
			})
			Box(c).Pos(posX.Get(c), posY.Get(c)+100).Body(func() {
				RichText(c,
					TextSpan{Text: "AA", FontSize: 72, Color: Hex(0xFF8800)},
					TextSpan{Text: "BB", FontSize: 72, Color: Hex(0x00CCFF)},
				)
			})
		})
	}, RootOpts{DisableTasks: true})
	defer v.Detach()

	_, _ = v.stepFrame(8*time.Millisecond, 8*time.Millisecond)
	ws0 := v.surf.WorkScene()
	initShapes := len(v.svgCurveTbl.Shapes())
	if initShapes <= 1 {
		t.Skip("platform text engine does not return GlyphPath outlines")
	}
	if len(ws0.CurveShapes) != initShapes {
		t.Fatalf("WorkScene.CurveShapes = %d, want %d", len(ws0.CurveShapes), initShapes)
	}

	pix0 := sw.Pixels()
	stride := 500 * 4
	if got := countNonTransparentPixels(pix0, stride, 15, 15, 180, 110); got == 0 {
		t.Fatalf("expected non-empty rendered vector text at initial position (20,20)")
	}
	if got := countNonTransparentPixels(pix0, stride, 235, 115, 420, 210); got != 0 {
		t.Fatalf("expected empty region at target position before move, got %d pixels", got)
	}

	// Translate across 50 positions: CurveTable shape count must remain strictly constant.
	for i := 1; i <= 50; i++ {
		posX.Set(20 + float32(i)*4.5)
		posY.Set(20 + float32(i)*2.0)
		_, _ = v.stepFrame(8*time.Millisecond, time.Duration(8+i*8)*time.Millisecond)
		if got := len(v.svgCurveTbl.Shapes()); got != initShapes {
			t.Fatalf("step %d: translating vector text grew CurveTable shapes from %d to %d", i, initShapes, got)
		}
	}

	// Verify final rendered ink moved to the new position (245, 120) and cleared old (20, 20).
	pixEnd := sw.Pixels()
	if got := countNonTransparentPixels(pixEnd, stride, 15, 15, 180, 110); got != 0 {
		t.Fatalf("expected old position (20,20) to be empty after move, got %d pixels", got)
	}
	if got := countNonTransparentPixels(pixEnd, stride, 240, 115, 440, 215); got == 0 {
		t.Fatalf("expected rendered vector text at translated position (245,120)")
	}
}

func makeRectSVGPath(x, y, w, h float32) svg.Path {
	return svg.WrapPath([]svg.PathCmd{
		{Op: svg.PathMove, X0: x, Y0: y},
		{Op: svg.PathLine, X0: x + w, Y0: y},
		{Op: svg.PathLine, X0: x + w, Y0: y + h},
		{Op: svg.PathLine, X0: x, Y0: y + h},
		{Op: svg.PathClose},
	})
}

func TestCurveTableCompactsDeadPathsAndPreservesRetainedShapes(t *testing.T) {
	sw := software.NewRenderer(320, 240, 1)
	step := NewState(0)
	showStatic := NewState(true)
	showDynamic := NewState(true)
	staticPath := makeRectSVGPath(10, 10, 40, 40)

	v := newHeadlessView(sw, 320, 240, 1, func(c *Ctx) {
		Box(c).Size(Px(320), Px(240)).Body(func() {
			// Static retained draw leaf (never dirtied during dynamic churn).
			if showStatic.Get(c) {
				Box(c).Pos(0, 0).Size(Px(60), Px(60)).Draw(func(cv *Canvas, _ geom.RectF) {
					cv.FillPath(staticPath, svg.FillNonZero, Hex(0xFF0000))
				})
			}
			// Dynamic draw leaf that interns a fresh unique path on every step.
			if showDynamic.Get(c) {
				cur := step.Get(c)
				dynPath := makeRectSVGPath(100, 10, 30+float32(cur%150)*0.25, 30+float32(cur)*0.1)
				Box(c).Pos(0, 0).Size(Px(260), Px(200)).Draw(func(cv *Canvas, _ geom.RectF) {
					cv.FillPath(dynPath, svg.FillNonZero, Hex(0x0000FF))
				})
			}
		})
	}, RootOpts{DisableTasks: true})
	defer v.Detach()

	_, _ = v.stepFrame(8*time.Millisecond, 8*time.Millisecond)

	// Churn 220 distinct temporary paths, surpassing the 128-shape compaction threshold.
	for i := 1; i <= 220; i++ {
		step.Set(i)
		_, _ = v.stepFrame(8*time.Millisecond, time.Duration(8+i*8)*time.Millisecond)
	}

	if v.svgCurveTbl == nil {
		t.Fatal("expected svgCurveTbl to be initialized")
	}
	if v.svgCurveTbl.CompactEpoch() == 0 {
		t.Fatalf("expected CurveTable compaction to trigger during 220-shape churn (shapes=%d)", len(v.svgCurveTbl.Shapes()))
	}
	if got := len(v.svgCurveTbl.Shapes()); got > 135 {
		t.Fatalf("expected CurveTable shapes to remain bounded after compaction, got %d", got)
	}

	ws := v.surf.WorkScene()
	if len(ws.CurveShapes) != len(v.svgCurveTbl.Shapes()) {
		t.Fatalf("WorkScene.CurveShapes len %d != svgCurveTbl len %d", len(ws.CurveShapes), len(v.svgCurveTbl.Shapes()))
	}
	curveItems := 0
	for _, it := range ws.Items {
		if k, _, _ := scene.UnpackItemKind(it.Kind); k == scene.KindCurve {
			curveItems++
			sid := int(math.Float32bits(it.Param[0]))
			if sid <= 0 || sid >= len(ws.CurveShapes) {
				t.Fatalf("KindCurve item has out-of-range shapeID %d (CurveShapes len=%d)", sid, len(ws.CurveShapes))
			}
		}
	}
	if curveItems < 2 {
		t.Fatalf("expected at least 2 live KindCurve items after compaction, got %d", curveItems)
	}

	// Verify pixel output: static retained red square at (30,30) and latest dynamic blue rect at (115,25).
	pix := sw.Pixels()
	stride := 320 * 4
	redOff := 30*stride + 30*4
	if pix[redOff+0] < 200 || pix[redOff+1] > 20 || pix[redOff+2] > 20 || pix[redOff+3] < 200 {
		t.Fatalf("static retained curve corrupted after compaction at (30,30): rgba=(%d,%d,%d,%d)",
			pix[redOff+0], pix[redOff+1], pix[redOff+2], pix[redOff+3])
	}
	blueOff := 25*stride + 115*4
	if pix[blueOff+2] < 200 || pix[blueOff+0] > 20 || pix[blueOff+1] > 20 || pix[blueOff+3] < 200 {
		t.Fatalf("dynamic curve corrupted after compaction at (115,25): rgba=(%d,%d,%d,%d)",
			pix[blueOff+0], pix[blueOff+1], pix[blueOff+2], pix[blueOff+3])
	}

	// Now churn again past threshold, then hide all curve nodes and verify compaction clears to empty cleanly.
	prevEpoch := v.svgCurveTbl.CompactEpoch()
	for i := 221; i <= 360; i++ {
		step.Set(i)
		_, _ = v.stepFrame(8*time.Millisecond, time.Duration(8+i*8)*time.Millisecond)
	}
	if v.svgCurveTbl.CompactEpoch() <= prevEpoch {
		t.Fatalf("expected another compaction epoch during second churn (epoch=%d)", v.svgCurveTbl.CompactEpoch())
	}

	// Intern >128 shapes into the table while hiding all curve nodes on the next frame to exercise liveShapes==0 Clear().
	for k := 0; k < 140; k++ {
		p := makeRectSVGPath(1, 1, float32(10+k), float32(20+k))
		v.svgCurveTbl.Intern(p.Hash(), true, func(b *scene.CurveBuilder) {
			b.MoveTo(1, 1)
			b.LineTo(float32(11+k), 1)
			b.LineTo(float32(11+k), float32(21+k))
			b.LineTo(1, float32(21+k))
			b.Close()
		})
	}
	showStatic.Set(false)
	showDynamic.Set(false)
	_, _ = v.stepFrame(8*time.Millisecond, 4*time.Second)
	if v.svgCurveTbl.HasCurves() {
		t.Fatalf("expected svgCurveTbl to clear when 0 curve items are live, still has %d shapes", len(v.svgCurveTbl.Shapes()))
	}
	if len(v.surf.WorkScene().CurveShapes) != 0 {
		t.Fatalf("expected WorkScene.CurveShapes to clear when 0 curve items are live, got %d", len(v.surf.WorkScene().CurveShapes))
	}
}

func TestCurveTableCompactionRemapsInPlacePreservingRetainedSVGScopes(t *testing.T) {
	sw := software.NewRenderer(320, 240, 1)
	defer sw.Destroy()
	step := NewState(0)
	showHidden := NewState(true)

	staticDoc := svg.NewDoc(40, 40,
		svg.FillOp(svg.WrapPath(svg.RectPath(0, 0, 40, 40, 0, 0)), svg.CurrentColorPaint()),
	)
	toggleDoc := svg.NewDoc(40, 40,
		svg.FillOp(svg.WrapPath(svg.CirclePath(20, 20, 18)), svg.CurrentColorPaint()),
	)

	var staticScopeID scopeID
	v := newHeadlessView(sw, 320, 240, 1, func(c *Ctx) {
		Box(c).Size(Px(320), Px(240)).Body(func() {
			// Static SVG inside its own retained scope (never dirtied during churn).
			Scope(c, func(sc *Ctx) {
				staticScopeID = sc.curScope
				Box(sc).Pos(10, 10).Size(Px(40), Px(40)).Body(func() {
					SVG(sc, staticDoc, SVGOpts{Width: 40, Height: 40}).Fg(Hex(0xFF0000))
				})
			})
			// Toggleable SVG scope: hidden before compaction so its curve is reclaimed, then shown again.
			if showHidden.Get(c) {
				Scope(c, func(sc *Ctx) {
					Box(sc).Pos(10, 80).Size(Px(40), Px(40)).Body(func() {
						SVG(sc, toggleDoc, SVGOpts{Width: 40, Height: 40}).Fg(Hex(0x00FF00))
					})
				})
			}
			// Dynamic churn scope creating >128 unique shapes to force compaction.
			Scope(c, func(sc *Ctx) {
				cur := step.Get(sc)
				dynPath := makeRectSVGPath(100, 10, 30+float32(cur%150)*0.25, 30+float32(cur)*0.1)
				Box(sc).Pos(0, 0).Size(Px(260), Px(200)).Draw(func(cv *Canvas, _ geom.RectF) {
					cv.FillPath(dynPath, svg.FillNonZero, Hex(0x0000FF))
				})
			})
		})
	}, RootOpts{DisableTasks: true})
	defer v.Detach()

	_, _ = v.stepFrame(8*time.Millisecond, 8*time.Millisecond)
	if staticScopeID < 2 || !v.scopes[staticScopeID].seg.valid {
		t.Fatalf("expected static SVG scope %d to hold a valid retained segment", staticScopeID)
	}
	staticSegID := v.scopes[staticScopeID].seg.segID

	// Hide toggleDoc before churn so its curve becomes dead and gets reclaimed during compaction.
	showHidden.Set(false)
	_, _ = v.stepFrame(8*time.Millisecond, 16*time.Millisecond)

	compactedOnce := false
	for i := 1; i <= 220; i++ {
		epochBefore := v.svgCurveTbl.CompactEpoch()
		snapBefore := v.snapGen
		step.Set(i)
		_, _ = v.stepFrame(8*time.Millisecond, time.Duration(16+i*8)*time.Millisecond)
		if v.svgCurveTbl.CompactEpoch() > epochBefore {
			compactedOnce = true
			if v.snapGen-snapBefore != 1 {
				t.Fatalf("step %d: CurveTable compaction triggered double emitSnapshot (snapGen %d -> %d)", i, snapBefore, v.snapGen)
			}
			if !v.scopes[staticScopeID].seg.valid || v.scopes[staticScopeID].seg.segID != staticSegID {
				t.Fatalf("step %d: static SVG retained segment was invalidated by in-place compaction", i)
			}
		}
	}
	if !compactedOnce {
		t.Fatal("expected CurveTable compaction during churn")
	}

	// Verify static retained SVG still renders exact red pixels at (30,30).
	pix := sw.Pixels()
	stride := 320 * 4
	redOff := 30*stride + 30*4
	if pix[redOff+0] < 200 || pix[redOff+1] > 20 || pix[redOff+2] > 20 || pix[redOff+3] < 200 {
		t.Fatalf("retained static SVG corrupted after in-place compaction: rgba=(%d,%d,%d,%d)",
			pix[redOff+0], pix[redOff+1], pix[redOff+2], pix[redOff+3])
	}

	// Re-show toggleDoc after compaction and verify its green circle renders cleanly.
	showHidden.Set(true)
	_, _ = v.stepFrame(8*time.Millisecond, 3*time.Second)
	pix2 := sw.Pixels()
	greenOff := 100*stride + 30*4
	if pix2[greenOff+1] < 200 || pix2[greenOff+0] > 20 || pix2[greenOff+2] > 20 || pix2[greenOff+3] < 200 {
		t.Fatalf("re-shown SVG corrupted after compaction: rgba=(%d,%d,%d,%d)",
			pix2[greenOff+0], pix2[greenOff+1], pix2[greenOff+2], pix2[greenOff+3])
	}
}
