package text

import (
	"math"
	"testing"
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

func TestSimpleRunWrappedParityAndFallback(t *testing.T) {
	t.Parallel()
	s := New()
	defer s.CloseEngine()

	refSys := New()
	defer refSys.CloseEngine()
	style := Style{Size: 14}
	if ct, ok := refSys.eng.(*coreText); ok {
		font := ct.ctFont(style)
		ct.simpleRuns[numberKey{font, false}] = &simpleRunFont{disagreed: true}
	}

	wrappedCases := []struct {
		text  string
		width float32
	}{
		{"Hello world, we shipped order 1042 and checked delivery status cleanly today.", 180},
		{"Multi   space  gap test across several wrapped lines with punctuation, commas, and periods.", 140},
		{"This is a longer paragraph exceeding ninety-six runes so the wrapped ASCII fast-path handles document prose without falling back to CTTypesetter line breaking.", 220},
		{"Leading     spaces before wrapped words should match CoreText safely.", 120},
		{"UnbrokenLongIdentifierWordExceedingLineWidth should fall back cleanly.", 110},
		{"Hyphenated foo-bar words inside prose should match CoreText safely.", 130},
	}

	for _, tc := range wrappedCases {
		got := s.Layout(Params{Text: tc.text, Style: style, Width: tc.width})
		want := refSys.Layout(Params{Text: tc.text, Style: style, Width: tc.width})
		if len(got.Lines) != len(want.Lines) {
			t.Fatalf("%q (w=%.0f): line count got=%d want=%d", tc.text, tc.width, len(got.Lines), len(want.Lines))
		}
		for li := range got.Lines {
			gl, wl := &got.Lines[li], &want.Lines[li]
			if gl.Start != wl.Start || gl.End != wl.End || len(gl.Glyphs) != len(wl.Glyphs) {
				t.Fatalf("%q line %d: range/len got=(%d..%d, %d) want=(%d..%d, %d)",
					tc.text, li, gl.Start, gl.End, len(gl.Glyphs), wl.Start, wl.End, len(wl.Glyphs))
			}
			for gi := range gl.Glyphs {
				g, w := gl.Glyphs[gi], wl.Glyphs[gi]
				if g.ID != w.ID || g.Cluster != w.Cluster {
					t.Fatalf("%q line %d glyph %d: got=(%d,%d) want=(%d,%d)",
						tc.text, li, gi, g.ID, g.Cluster, w.ID, w.Cluster)
				}
				if math.Abs(float64(g.X-w.X)) > 1e-2 || math.Abs(float64(g.Advance-w.Advance)) > 1e-2 {
					t.Fatalf("%q line %d glyph %d: X/Adv got=(%v,%v) want=(%v,%v)",
						tc.text, li, gi, g.X, g.Advance, w.X, w.Advance)
				}
			}
		}
	}

	if ct, ok := s.eng.(*coreText); ok {
		font := ct.ctFont(style)
		f := ct.simpleRuns[numberKey{font, false}]
		if f == nil || f.disagreed {
			t.Fatalf("expected simpleRunFont to pass all wrapped parity checks without disagreement, f=%+v", f)
		}
	}
}
