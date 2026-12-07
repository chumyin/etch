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
