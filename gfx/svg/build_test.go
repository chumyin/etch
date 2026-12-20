package svg_test

import (
	"math"
	"sync"
	"testing"

	"ekesti.dev/etch/gfx/geom"
	"ekesti.dev/etch/gfx/svg"
)

func makeSampleLucideDoc() *svg.Doc {
	st := svg.StrokeStyle{
		Width:      2,
		MiterLimit: 4,
		Cap:        svg.CapRound,
		Join:       svg.JoinRound,
	}
	return svg.NewDoc(24, 24,
		svg.StrokeOp(svg.WrapPath(svg.CirclePath(12, 12, 10)), st, svg.CurrentColorPaint()),
		svg.StrokeOp(svg.WrapPath(svg.MustParsePath("M12 6v6l4 2")), st, svg.CurrentColorPaint()),
	)
}

func TestNewDocProgrammaticConstruction(t *testing.T) {
	t.Parallel()

	doc := makeSampleLucideDoc()
	w, h := doc.Size()
	if w != 24 || h != 24 {
		t.Fatalf("Size() = (%v, %v), want (24, 24)", w, h)
	}
	if vb := doc.ViewBox(); vb != (geom.RectF{X: 0, Y: 0, W: 24, H: 24}) {
		t.Fatalf("ViewBox() = %+v, want {0 0 24 24}", vb)
	}
	if !doc.UsesCurrentColor() {
		t.Fatal("expected UsesCurrentColor() = true")
	}
	if doc.UsesColorScheme() {
		t.Fatal("expected UsesColorScheme() = false")
	}
	if doc.HasText() {
		t.Fatal("expected HasText() = false")
	}
	if doc.OpCount() != 2 || doc.PathCount() != 2 {
		t.Fatalf("OpCount=%d PathCount=%d, want 2, 2", doc.OpCount(), doc.PathCount())
	}
	if unsup := doc.Unsupported(); len(unsup) != 0 {
		t.Fatalf("Unsupported() = %v, want empty", unsup)
	}

	// Compare emitted ops against equivalent XML-parsed document.
	xmlDoc := svg.MustParseBasic([]byte(`<svg xmlns="http://www.w3.org/2000/svg" width="24" height="24" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round"><circle cx="12" cy="12" r="10"/><path d="M12 6v6l4 2"/></svg>`))
	sky := [4]float32{0.2, 0.7, 0.95, 1}
	opts := svg.DrawOptions{CurrentColor: sky}
	dst := geom.RectF{W: 48, H: 48}
	gotOps := collectOps(doc, dst, opts)
	wantOps := collectOps(xmlDoc, dst, opts)
	if len(gotOps) != len(wantOps) {
		t.Fatalf("op count mismatch: programmatic=%d xml=%d", len(gotOps), len(wantOps))
	}
	for i := range gotOps {
		if gotOps[i].Kind != wantOps[i].Kind {
			t.Fatalf("op[%d].Kind = %v, want %v", i, gotOps[i].Kind, wantOps[i].Kind)
		}
		if gotOps[i].Kind == svg.OpStrokePath {
			if gotOps[i].Path.Hash() != wantOps[i].Path.Hash() {
				t.Fatalf("op[%d] path hash mismatch: %x vs %x", i, gotOps[i].Path.Hash(), wantOps[i].Path.Hash())
			}
			if gotOps[i].Stroke.Width != wantOps[i].Stroke.Width ||
				gotOps[i].Stroke.Cap != wantOps[i].Stroke.Cap ||
				gotOps[i].Stroke.Join != wantOps[i].Stroke.Join {
				t.Fatalf("op[%d] stroke mismatch: %+v vs %+v", i, gotOps[i].Stroke, wantOps[i].Stroke)
			}
			if gotOps[i].Paint.Color != sky {
				t.Fatalf("op[%d] color = %v, want %v", i, gotOps[i].Paint.Color, sky)
			}
		}
	}

	// Test NewDocWith: explicit ViewBox, FillOp, CurrentColorPaintAlpha, SolidPaint,
	// TransformOp, ClipRectOp, OpacityOp, DashArray immutability, and DarkOps.
	dash := []float32{3, 2}
	red := [4]float32{1, 0, 0, 1}
	white := [4]float32{1, 1, 1, 1}
	rectPath := svg.WrapPath(svg.RectPath(2, 2, 12, 12, 0, 0))
	linePath := svg.WrapPath(svg.LinePath(0, 8, 16, 8))

	rich := svg.NewDocWith(svg.DocConfig{
		ViewBox: geom.RectF{X: 0, Y: 0, W: 16, H: 16},
		Width:   32,
		Height:  32,
		Align:   svg.AlignXMinYMin,
		DarkOps: []svg.DocOp{
			svg.FillOp(rectPath, svg.SolidPaint(white)),
		},
	},
		svg.ClipRectOp(geom.RectF{W: 16, H: 16}, [4]float32{2, 2, 2, 2}),
		svg.OpacityOp(0.5),
		svg.TransformOp(geom.Translate(1, 2)),
		svg.FillOp(rectPath, svg.CurrentColorPaintAlpha(0.5), svg.FillEvenOdd),
		svg.StrokeOp(linePath, svg.StrokeStyle{Width: 1.5, Cap: svg.CapButt, DashArray: dash}, svg.SolidPaint(red)),
		svg.PopTransformOp(),
		svg.PopOpacityOp(),
		svg.PopClipOp(),
	)
	// Mutate caller's dash slice to verify NewDocWith cloned it.
	dash[0] = 99

	if rw, rh := rich.Size(); rw != 32 || rh != 32 {
		t.Fatalf("rich.Size() = (%v, %v), want (32, 32)", rw, rh)
	}
	if !rich.UsesColorScheme() {
		t.Fatal("expected rich.UsesColorScheme() = true")
	}
	if !rich.UsesCurrentColor() {
		t.Fatal("expected rich.UsesCurrentColor() = true")
	}
	if rich.PathCount() != 2 {
		t.Fatalf("rich.PathCount() = %d, want 2", rich.PathCount())
	}

	lightOps := collectOps(rich, geom.RectF{W: 16, H: 16}, svg.DrawOptions{CurrentColor: [4]float32{0.8, 0.4, 0.2, 1}})
	var sawFill, sawStroke, sawClip bool
	for _, op := range lightOps {
		switch op.Kind {
		case svg.OpPushClip:
			if op.Radii == ([4]float32{2, 2, 2, 2}) {
				sawClip = true
			}
		case svg.OpFillPath:
			sawFill = true
			if op.FillRule != svg.FillEvenOdd {
				t.Fatalf("FillRule = %v, want FillEvenOdd", op.FillRule)
			}
			wantCol := [4]float32{0.4, 0.2, 0.1, 0.5}
			if op.Paint.Color != wantCol {
				t.Fatalf("alpha currentColor = %v, want %v", op.Paint.Color, wantCol)
			}
		case svg.OpStrokePath:
			sawStroke = true
			if len(op.Stroke.DashArray) != 2 || op.Stroke.DashArray[0] != 3 {
				t.Fatalf("DashArray was not cloned immutably: %v", op.Stroke.DashArray)
			}
			if op.Stroke.MiterLimit != 4 {
				t.Fatalf("default MiterLimit = %v, want 4", op.Stroke.MiterLimit)
			}
		}
	}
	if !sawClip || !sawFill || !sawStroke {
		t.Fatalf("missing ops: clip=%v fill=%v stroke=%v", sawClip, sawFill, sawStroke)
	}

	darkOps := collectOps(rich, geom.RectF{W: 16, H: 16}, svg.DrawOptions{Dark: true})
	if len(darkOps) != 1 || darkOps[0].Kind != svg.OpFillPath || darkOps[0].Paint.Color != white {
		t.Fatalf("unexpected dark ops: %+v", darkOps)
	}
}

func TestNewDocLowAllocs(t *testing.T) {
	p1 := svg.WrapPath(svg.CirclePath(12, 12, 10))
	p2 := svg.WrapPath(svg.LinePath(12, 6, 12, 12))
	st := svg.StrokeStyle{Width: 2, MiterLimit: 4, Cap: svg.CapRound, Join: svg.JoinRound}
	paint := svg.CurrentColorPaint()

	allocs := testing.AllocsPerRun(100, func() {
		_ = svg.NewDoc(24, 24,
			svg.StrokeOp(p1, st, paint),
			svg.StrokeOp(p2, st, paint),
		)
	})
	if allocs > 3 {
		t.Fatalf("NewDoc allocated %.2f times/call, want <= 3", allocs)
	}
}

func TestDrawOptionsStrokeWidthOverride(t *testing.T) {
	t.Parallel()

	// 1. Programmatic doc stroke width override + immutability check.
	doc := makeSampleLucideDoc()
	opsDef := collectOps(doc, geom.RectF{W: 24, H: 24}, svg.DrawOptions{})
	opsOv := collectOps(doc, geom.RectF{W: 24, H: 24}, svg.DrawOptions{StrokeWidth: 1.5})
	opsAfter := collectOps(doc, geom.RectF{W: 24, H: 24}, svg.DrawOptions{})

	if len(opsDef) != 2 || opsDef[0].Stroke.Width != 2 || opsDef[1].Stroke.Width != 2 {
		t.Fatalf("default stroke widths = %+v, want 2", opsDef)
	}
	if len(opsOv) != 2 || opsOv[0].Stroke.Width != 1.5 || opsOv[1].Stroke.Width != 1.5 {
		t.Fatalf("overridden stroke widths = %+v, want 1.5", opsOv)
	}
	if opsAfter[0].Stroke.Width != 2 {
		t.Fatalf("doc was mutated by StrokeWidth override: got %v, want 2", opsAfter[0].Stroke.Width)
	}

	// 2. XML doc with compile-time pre-expanded butt+miter stroke still honors DrawOptions.StrokeWidth.
	miterXML := svg.MustParseBasic([]byte(`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 24 24"><line x1="4" y1="12" x2="20" y2="12" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="butt"/></svg>`))
	mDef := collectOps(miterXML, geom.RectF{W: 24, H: 24}, svg.DrawOptions{})
	mThick := collectOps(miterXML, geom.RectF{W: 24, H: 24}, svg.DrawOptions{StrokeWidth: 6})
	if len(mDef) != 1 || len(mThick) != 1 {
		t.Fatalf("unexpected miter op counts: def=%d thick=%d", len(mDef), len(mThick))
	}
	if math.Abs(mDef[0].Path.Bounds().H-2) > 1e-3 {
		t.Fatalf("default miter stroke bounds H = %v, want 2", mDef[0].Path.Bounds().H)
	}
	if math.Abs(mThick[0].Path.Bounds().H-6) > 1e-3 {
		t.Fatalf("overridden miter stroke bounds H = %v, want 6", mThick[0].Path.Bounds().H)
	}

	// 3. non-scaling-stroke divides overridden StrokeWidth by scale.
	nsDoc := svg.NewDoc(24, 24, svg.DocOp{
		Kind:       svg.OpStrokePath,
		Path:       svg.WrapPath(svg.LinePath(2, 12, 22, 12)),
		Stroke:     svg.StrokeStyle{Width: 2, Cap: svg.CapRound, Join: svg.JoinRound},
		NonScaling: true,
		Paint:      svg.CurrentColorPaint(),
	})
	nsOps := collectOps(nsDoc, geom.RectF{W: 48, H: 48}, svg.DrawOptions{StrokeWidth: 4})
	var sawNS bool
	for _, op := range nsOps {
		if op.Kind == svg.OpStrokePath {
			sawNS = true
			if math.Abs(float64(op.Stroke.Width-2)) > 1e-4 {
				t.Fatalf("non-scaling overridden width = %v, want 2 (4 / scale 2)", op.Stroke.Width)
			}
		}
	}
	if !sawNS {
		t.Fatal("expected OpStrokePath for non-scaling stroke")
	}
}

func TestOpExpandStrokeCacheZeroAllocAndCorrectness(t *testing.T) {
	doc := makeSampleLucideDoc()

	// Verify exact parity with direct Path.ExpandStroke across styles.
	for _, width := range []float32{0, 1.5, 2.0, 2.5} {
		doc.Emit(geom.RectF{W: 24, H: 24}, svg.DrawOptions{StrokeWidth: width}, func(op *svg.Op) {
			if op.Kind != svg.OpStrokePath {
				return
			}
			got := op.ExpandStroke()
			want := op.Path.ExpandStroke(op.Stroke)
			if got.Hash() != want.Hash() || got.Len() != want.Len() || got.Bounds() != want.Bounds() {
				t.Fatalf("width=%v ExpandStroke mismatch: got (hash=%x len=%d bounds=%+v) want (hash=%x len=%d bounds=%+v)",
					width, got.Hash(), got.Len(), got.Bounds(), want.Hash(), want.Len(), want.Bounds())
			}
		})
	}

	// Verify identical expanded path hash across destination sizes (16px, 20px, 24px, 48px)
	// and zero allocations on cache hit!
	var hash16, hash48 uint64
	doc.Emit(geom.RectF{W: 16, H: 16}, svg.DrawOptions{StrokeWidth: 1.5}, func(op *svg.Op) {
		if op.Kind == svg.OpStrokePath && hash16 == 0 {
			hash16 = op.ExpandStroke().Hash()
		}
	})
	doc.Emit(geom.RectF{W: 48, H: 48}, svg.DrawOptions{StrokeWidth: 1.5}, func(op *svg.Op) {
		if op.Kind == svg.OpStrokePath && hash48 == 0 {
			hash48 = op.ExpandStroke().Hash()
		}
	})
	if hash16 == 0 || hash16 != hash48 {
		t.Fatalf("expected identical expanded hash across sizes: 16px=%x 48px=%x", hash16, hash48)
	}

	// Distinct StrokeWidth values produce distinct expanded hashes.
	var hashW15, hashW25 uint64
	doc.Emit(geom.RectF{W: 24, H: 24}, svg.DrawOptions{StrokeWidth: 1.5}, func(op *svg.Op) {
		if op.Kind == svg.OpStrokePath && hashW15 == 0 {
			hashW15 = op.ExpandStroke().Hash()
		}
	})
	doc.Emit(geom.RectF{W: 24, H: 24}, svg.DrawOptions{StrokeWidth: 2.5}, func(op *svg.Op) {
		if op.Kind == svg.OpStrokePath && hashW25 == 0 {
			hashW25 = op.ExpandStroke().Hash()
		}
	})
	if hashW15 == hashW25 {
		t.Fatalf("expected distinct hashes for StrokeWidth 1.5 vs 2.5, both %x", hashW15)
	}

	// Warmed cache hit allocates 0 times across Emit + ExpandStroke.
	dst := geom.RectF{W: 20, H: 20}
	opts := svg.DrawOptions{StrokeWidth: 1.5, CurrentColor: [4]float32{1, 1, 1, 1}}
	expandVisitor := func(op *svg.Op) {
		if op.Kind == svg.OpStrokePath {
			_ = op.ExpandStroke()
		}
	}
	doc.Emit(dst, opts, expandVisitor)
	allocs := testing.AllocsPerRun(200, func() {
		doc.Emit(dst, opts, expandVisitor)
	})
	if allocs > 0 {
		t.Fatalf("cached Doc.Emit + op.ExpandStroke allocated %.2f times/call, want 0", allocs)
	}

	// Manually constructed Op & mutated copied Op fall back safely without stale cache hit.
	manual := svg.Op{
		Kind:   svg.OpStrokePath,
		Path:   svg.WrapPath(svg.LinePath(0, 10, 20, 10)),
		Stroke: svg.StrokeStyle{Width: 4, Cap: svg.CapSquare},
	}
	if exp := manual.ExpandStroke(); exp.Hash() != manual.Path.ExpandStroke(manual.Stroke).Hash() {
		t.Fatal("manual Op.ExpandStroke fallback mismatch")
	}

	copied := collectOps(doc, geom.RectF{W: 24, H: 24}, svg.DrawOptions{})
	mut := copied[1] // open path M12 6v6l4 2
	mut.Stroke.Cap = svg.CapButt
	if got, want := mut.ExpandStroke(), mut.Path.ExpandStroke(mut.Stroke); got.Hash() != want.Hash() {
		t.Fatalf("mutated copied Op returned stale cache: got=%x want=%x", got.Hash(), want.Hash())
	}
}

func TestOpExpandStrokeCacheConcurrent(t *testing.T) {
	t.Parallel()
	doc := makeSampleLucideDoc()

	// Reference hashes for known widths.
	widths := []float32{1.0, 1.5, 1.75, 2.0, 2.5, 3.0}
	ref := make(map[float32][]uint64, len(widths))
	for _, w := range widths {
		var hs []uint64
		doc.Emit(geom.RectF{W: 24, H: 24}, svg.DrawOptions{StrokeWidth: w}, func(op *svg.Op) {
			if op.Kind == svg.OpStrokePath {
				hs = append(hs, op.Path.ExpandStroke(op.Stroke).Hash())
			}
		})
		ref[w] = hs
	}

	var wg sync.WaitGroup
	for g := range 16 {
		wg.Add(1)
		go func(g int) {
			defer wg.Done()
			for iter := range 100 {
				var w float32
				if g%4 == 0 {
					// Pathological evicting goroutine sweeping distinct widths.
					w = 0.5 + float32((g*100+iter)%40)*0.1
				} else {
					w = widths[(g+iter)%len(widths)]
				}
				size := float64(16 + ((g+iter)%4)*8)
				idx := 0
				doc.Emit(geom.RectF{W: size, H: size}, svg.DrawOptions{StrokeWidth: w}, func(op *svg.Op) {
					if op.Kind != svg.OpStrokePath {
						return
					}
					exp := op.ExpandStroke()
					if exp.Empty() {
						t.Errorf("empty expanded stroke for w=%v", w)
					}
					if expected, ok := ref[w]; ok && idx < len(expected) && exp.Hash() != expected[idx] {
						t.Errorf("concurrent hash mismatch for w=%v op=%d: got=%x want=%x", w, idx, exp.Hash(), expected[idx])
					}
					idx++
				})
			}
		}(g)
	}
	wg.Wait()
}

func BenchmarkNewDocProgrammatic(b *testing.B) {
	st := svg.StrokeStyle{Width: 2, MiterLimit: 4, Cap: svg.CapRound, Join: svg.JoinRound}
	cCmds := svg.CirclePath(12, 12, 10)
	pCmds := svg.MustParsePath("M12 6v6l4 2")
	paint := svg.CurrentColorPaint()
	b.ReportAllocs()
	b.ResetTimer()
	for range b.N {
		_ = svg.NewDoc(24, 24,
			svg.StrokeOp(svg.WrapPath(cCmds), st, paint),
			svg.StrokeOp(svg.WrapPath(pCmds), st, paint),
		)
	}
}

func BenchmarkParseBasicXML(b *testing.B) {
	raw := []byte(`<svg xmlns="http://www.w3.org/2000/svg" width="24" height="24" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round"><circle cx="12" cy="12" r="10"/><path d="M12 6v6l4 2"/></svg>`)
	b.ReportAllocs()
	b.ResetTimer()
	for range b.N {
		_, _ = svg.ParseBasic(raw)
	}
}

func BenchmarkOpExpandStrokeCached(b *testing.B) {
	doc := makeSampleLucideDoc()
	dst := geom.RectF{W: 24, H: 24}
	opts := svg.DrawOptions{StrokeWidth: 1.5, CurrentColor: [4]float32{1, 1, 1, 1}}
	fn := func(op *svg.Op) {
		if op.Kind == svg.OpStrokePath {
			_ = op.ExpandStroke()
		}
	}
	doc.Emit(dst, opts, fn)
	b.ReportAllocs()
	b.ResetTimer()
	for range b.N {
		doc.Emit(dst, opts, fn)
	}
}

func BenchmarkPathExpandStrokeUncached(b *testing.B) {
	doc := makeSampleLucideDoc()
	dst := geom.RectF{W: 24, H: 24}
	opts := svg.DrawOptions{StrokeWidth: 1.5, CurrentColor: [4]float32{1, 1, 1, 1}}
	fn := func(op *svg.Op) {
		if op.Kind == svg.OpStrokePath {
			_ = op.Path.ExpandStroke(op.Stroke)
		}
	}
	b.ReportAllocs()
	b.ResetTimer()
	for range b.N {
		doc.Emit(dst, opts, fn)
	}
}
