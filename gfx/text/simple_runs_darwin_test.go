package text

import (
	"fmt"
	"math"
	"testing"

	"github.com/ekesti/etch/gfx/scene"
)

func TestSimpleRunParityAndDisagreementFallback(t *testing.T) {
	t.Parallel()
	s := New()
	defer s.CloseEngine()

	style := Style{Size: 14}
	samples := []string{
		"Order #0042",
		"Alice Johnson",
		"Shipped",
		"Pending",
		"AVATAR",
		"To",
		"Wa",
		"office",
		"fluent",
		"affine",
		"汉字排版测试",
		"Section 001: 汉字排版与混排",
	}

	// Warm both CoreText direct baseline (with fresh System where simpleRuns is disabled via disagreed)
	// and normal System with simpleRuns enabled.
	refSys := New()
	defer refSys.CloseEngine()
	if ct, ok := refSys.eng.(*coreText); ok {
		font := ct.ctFont(style)
		refSys.eng.(*coreText).simpleRuns[numberKey{font, false}] = &simpleRunFont{disagreed: true}
	}

	for _, txt := range samples {
		got := s.Layout(Params{Text: txt, Style: style})
		want := refSys.Layout(Params{Text: txt, Style: style})
		if len(got.Lines) != len(want.Lines) || len(got.Lines) != 1 {
			t.Fatalf("%q: line count got=%d want=%d", txt, len(got.Lines), len(want.Lines))
		}
		gl, wl := got.Lines[0].Glyphs, want.Lines[0].Glyphs
		if len(gl) != len(wl) {
			t.Fatalf("%q: glyph count got=%d want=%d", txt, len(gl), len(wl))
		}
		for i := range gl {
			if gl[i].ID != wl[i].ID || gl[i].Cluster != wl[i].Cluster {
				t.Fatalf("%q glyph[%d]: got=(ID=%d,Cl=%d) want=(ID=%d,Cl=%d)",
					txt, i, gl[i].ID, gl[i].Cluster, wl[i].ID, wl[i].Cluster)
			}
			if math.Abs(float64(gl[i].X-wl[i].X)) > 1e-3 || math.Abs(float64(gl[i].Advance-wl[i].Advance)) > 1e-3 {
				t.Fatalf("%q glyph[%d]: X/Adv got=(%v,%v) want=(%v,%v)",
					txt, i, gl[i].X, gl[i].Advance, wl[i].X, wl[i].Advance)
			}
		}
	}

	// Verify disagreement fallback permanently disables fast path cleanly on advance mismatch.
	ct, ok := s.eng.(*coreText)
	if !ok {
		return
	}
	font := ct.ctFont(style)
	f := ct.simpleRuns[numberKey{font, false}]
	if f == nil || f.disagreed {
		t.Fatalf("expected active simpleRunFont without disagreement, f=%+v", f)
	}
	// Reset checked counter and corrupt a pair advance, then trigger a check.
	f.checked = 0
	f.pairs['T'-simpleASCIIStart]['o'-simpleASCIIStart].advance += 5
	gotFallback := s.Layout(Params{Text: "To check fallback", Style: style})
	wantFallback := refSys.Layout(Params{Text: "To check fallback", Style: style})
	if !f.disagreed {
		t.Fatalf("expected simpleRunFont.disagreed=true after corrupted pair check")
	}
	if len(gotFallback.Lines) != 1 || len(gotFallback.Lines[0].Glyphs) != len(wantFallback.Lines[0].Glyphs) {
		t.Fatalf("fallback glyph length mismatch: got=%d want=%d", len(gotFallback.Lines[0].Glyphs), len(wantFallback.Lines[0].Glyphs))
	}
	for i := range gotFallback.Lines[0].Glyphs {
		g := gotFallback.Lines[0].Glyphs[i]
		w := wantFallback.Lines[0].Glyphs[i]
		if math.Abs(float64(g.X-w.X)) > 1e-3 {
			t.Fatalf("fallback did not return exact CoreText X at %d: %v vs %v", i, g.X, w.X)
		}
	}
}

func TestSystemMeasureParityAndAllocs(t *testing.T) {
	s := New()
	defer s.CloseEngine()

	refSys := New()
	defer refSys.CloseEngine()

	cases := []Params{
		{Text: "", Style: Style{Size: 14}},
		{Text: "Order #0042", Style: Style{Size: 14}, NoWrap: true},
		{Text: "Pending", Style: Style{Size: 12, Weight: 600}, NoWrap: true},
		{Text: "Hi Alice, we checked order 1042 and everything looks great for delivery tomorrow morning.", Style: Style{Size: 14, LineHeight: 1.43}, Width: 420},
		{Text: "Short line.\nSecond paragraph that wraps across multiple lines when constrained cleanly.", Style: Style{Size: 14, LineHeight: 1.5}, Width: 260},
		{Text: "Hello   world   spaced", Style: Style{Size: 14}, Width: 95},
		{Text: "Leading ff fi fl ligatures wrap test with enough words to cross multiple lines.", Style: Style{Size: 14}, Width: 220},
		{Text: "订单 1042 已发货，请查收快递信息。", Style: Style{Size: 14}, Width: 200},
		{Text: "   ", Style: Style{Size: 14}, Width: 80},
		{Text: "Fits", Style: Style{Size: 14}, Width: 100, MaxLines: 1, Ellipsis: "..."},
	}

	for _, p := range cases {
		w, h, base, single := s.Measure(p)
		want := refSys.Layout(p)
		var wantBase float32
		if len(want.Lines) > 0 {
			wantBase = want.Lines[0].Baseline
		}
		wantSingle := len(want.Lines) <= 1
		if math.Abs(float64(w-want.Width)) > 1e-2 ||
			math.Abs(float64(h-want.Height)) > 1e-2 ||
			math.Abs(float64(base-wantBase)) > 1e-2 ||
			single != wantSingle {
			t.Fatalf("Measure(%+v) = (w=%.3f, h=%.3f, base=%.3f, single=%v), want (w=%.3f, h=%.3f, base=%.3f, single=%v)",
				p, w, h, base, single, want.Width, want.Height, wantBase, wantSingle)
		}
	}

	// After warmup, wrapped and unwrapped ASCII measurements must allocate 0 B.
	warmStyle := Style{Size: 14, LineHeight: 1.4}
	s.Measure(Params{Text: "ABCDEFGHIJKLMNOPQRSTUVWXYZ abcdefghijklmnopqrstuvwxyz 0123456789.,;:!?", Style: warmStyle, Width: 240})
	allocs := testing.AllocsPerRun(50, func() {
		_, _, _, _ = s.Measure(Params{
			Text:  "Hello world, we shipped order 1042 and checked delivery status cleanly today.",
			Style: warmStyle,
			Width: 260,
		})
	})
	if allocs != 0 {
		t.Fatalf("warm Measure allocs = %v, want 0", allocs)
	}

	boldStyle := Style{Size: 12, Weight: 600}
	s.Measure(Params{Text: "Pending", Style: boldStyle, NoWrap: true})
	allocsNoWrap := testing.AllocsPerRun(50, func() {
		_, _, _, _ = s.Measure(Params{
			Text:   "Delivered",
			Style:  boldStyle,
			NoWrap: true,
		})
	})
	if allocsNoWrap != 0 {
		t.Fatalf("warm NoWrap Measure allocs = %v, want 0", allocsNoWrap)
	}
}

func TestAppendSimpleLinePrimitivesParity(t *testing.T) {
	t.Parallel()
	s := New()
	defer s.CloseEngine()

	style := Style{Size: 14}
	// Warm simpleRunFont glyph & pair caches and exceed simpleCheckedFirst.
	warmWords := []string{
		"AVATAR", "To", "42.8%", "Order #0042", "Pending", "Shipped", "Delivered",
		"性能测试", "Hello 性能", "0123456789.", "Abcdefg", "xyz", "Mix 01",
	}
	for i := range simpleCheckedFirst + 8 {
		txt := fmt.Sprintf("%s %d", warmWords[i%len(warmWords)], i)
		l := s.Layout(Params{Text: txt, Style: style})
		for li := range l.Lines {
			_ = s.AppendLinePrimitives(nil, l, li, 1, 7, 0, 1, Flat, false)
			_ = s.AppendLinePrimitives(nil, l, li, 1, 0, 0x11223344, 2, Flat, false)
		}
	}

	parityCases := []struct {
		name       string
		params     Params
		layerID    scene.LayerID
		colorParam scene.ParamID
		inlineRGBA uint32
		scale      float32
	}{
		{name: "left", params: Params{Text: "42.8%", Style: style, Align: Left}, layerID: 1, colorParam: 7, scale: 1},
		{name: "start", params: Params{Text: "AVATAR To", Style: style, Align: Start, Width: 200}, layerID: 2, colorParam: 7, scale: 1},
		{name: "center_width", params: Params{Text: "Order #0042", Style: style, Align: Center, Width: 220}, layerID: 1, colorParam: 0, inlineRGBA: 0xAABBCCFF, scale: 1},
		{name: "end_width_scale2", params: Params{Text: "Shipped", Style: style, Align: End, Width: 220}, layerID: 3, colorParam: 5, scale: 2},
		{name: "right_width", params: Params{Text: "Pending", Style: style, Align: Right, Width: 180}, layerID: 1, colorParam: 0, inlineRGBA: 0xFF00AAFF, scale: 1},
		{name: "cjk_ascii", params: Params{Text: "性能测试 42", Style: style}, layerID: 1, colorParam: 7, scale: 1},
		{name: "empty", params: Params{Text: "", Style: style, Width: 120}, layerID: 1, colorParam: 7, scale: 1},
	}

	for _, tc := range parityCases {
		wantLayout := s.Layout(tc.params)
		var wantPrims []scene.Primitive
		for li := range wantLayout.Lines {
			wantPrims = s.AppendLinePrimitives(wantPrims, wantLayout, li, tc.layerID, tc.colorParam, tc.inlineRGBA, tc.scale, Flat, false)
		}
		var wantBase float32
		if len(wantLayout.Lines) > 0 {
			wantBase = wantLayout.Lines[0].Baseline
		}

		gotPrims, gotW, gotH, gotBase, ok := s.AppendSimpleLinePrimitives(nil, tc.params, tc.layerID, tc.colorParam, tc.inlineRGBA, tc.scale, Flat, false)
		if !ok {
			t.Fatalf("%s: expected AppendSimpleLinePrimitives ok=true", tc.name)
		}
		if gotW != wantLayout.Width || gotH != wantLayout.Height || gotBase != wantBase {
			t.Fatalf("%s: metrics mismatch got=(%v,%v,%v) want=(%v,%v,%v)",
				tc.name, gotW, gotH, gotBase, wantLayout.Width, wantLayout.Height, wantBase)
		}
		if len(gotPrims) != len(wantPrims) {
			t.Fatalf("%s: prim count got=%d want=%d", tc.name, len(gotPrims), len(wantPrims))
		}
		for i := range wantPrims {
			if gotPrims[i] != wantPrims[i] {
				t.Fatalf("%s: prim[%d] mismatch:\n got=%+v\nwant=%+v", tc.name, i, gotPrims[i], wantPrims[i])
			}
		}
	}

	// Fallback checks.
	sp := EncodeSpans([]Span{{End: 3, Weight: 700}})
	fallbackCases := []struct {
		name   string
		params Params
	}{
		{name: "ligature_fi", params: Params{Text: "figure", Style: style}},
		{name: "newline", params: Params{Text: "a\nb", Style: style}},
		{name: "rtl", params: Params{Text: "42", Style: style, RTL: true}},
		{name: "spans", params: Params{Text: "Order", Style: style, Spans: sp}},
		{name: "trailing_space", params: Params{Text: "abc ", Style: style}},
		{name: "wrap_overflow", params: Params{Text: "Order #0042", Style: style, Width: 20}},
	}
	for _, tc := range fallbackCases {
		if _, _, _, _, ok := s.AppendSimpleLinePrimitives(nil, tc.params, 1, 7, 0, 1, Flat, false); ok {
			t.Fatalf("%s: expected fallback ok=false", tc.name)
		}
	}
}
