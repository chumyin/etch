//go:build darwin

package text

import (
	"math"
	"testing"
)

func TestShapeCacheMultiScriptParityAndReflow(t *testing.T) {
	t.Parallel()
	s := New()
	defer s.CloseEngine()

	refSys := New()
	defer refSys.CloseEngine()
	style := Style{Size: 14}
	_ = refSys.Layout(Params{Text: "warmup", Style: style})
	if ct, ok := refSys.eng.(*coreText); ok {
		font := ct.ctFont(style)
		ct.simpleRuns[numberKey{font, false}] = &simpleRunFont{disagreed: true}
		fk := shapeCacheFontKey{font: font}
		if ct.segCache.fonts == nil {
			ct.segCache.fonts = make(map[shapeCacheFontKey]*shapeCacheFont)
		}
		ct.segCache.fonts[fk] = &shapeCacheFont{disagreed: true}
	}

	cases := []struct {
		name  string
		text  string
		width float32
	}{
		{"plain_latin", "Hello world, we shipped order 1042 and checked delivery status cleanly today.", 180},
		{"ligatures_fi_fl_ff", "Efficient offline workflows fulfill different office filtering features across all profiles.", 170},
		{"diacritics_latin", "Café façade naïve résumé über coopération élégante avec plaisir.", 155},
		{"multi_space", "Multi   space  gap test across several wrapped lines with punctuation, commas, and periods.", 140},
		{"cjk_mixed", "Order 1042 已发货，请查收快递信息。订单状态正常，预计明天送达。", 190},
		{"cjk_ideographs", "Order 1042 汉字排版测试与混排顺序文本测试案例", 140},
		{"emoji_clusters", "Deploy 😀🎉 shipped 🚀✨ cleanly to staging servers without warnings today.", 165},
		{"hyphen_compound", "Hyphenated foo-bar words inside prose should match CoreText cleanly.", 145},
		{"long_unbroken", "SupercalifragilisticexpialidociousUnbrokenIdentifier exceeding line width.", 110},
	}

	for _, tc := range cases {
		for _, w := range []float32{tc.width, tc.width * 0.75, tc.width * 1.25} {
			got := s.Layout(Params{Text: tc.text, Style: style, Width: w})
			want := refSys.Layout(Params{Text: tc.text, Style: style, Width: w})
			if len(got.Lines) != len(want.Lines) {
				t.Fatalf("%s (w=%.0f): line count got=%d want=%d", tc.name, w, len(got.Lines), len(want.Lines))
			}
			for li := range got.Lines {
				gl, wl := &got.Lines[li], &want.Lines[li]
				if gl.Start != wl.Start || gl.End != wl.End || len(gl.Glyphs) != len(wl.Glyphs) {
					t.Fatalf("%s line %d (w=%.0f): range/len got=(%d..%d, %d) want=(%d..%d, %d)",
						tc.name, li, w, gl.Start, gl.End, len(gl.Glyphs), wl.Start, wl.End, len(wl.Glyphs))
				}
				for gi := range gl.Glyphs {
					g, wg := gl.Glyphs[gi], wl.Glyphs[gi]
					if g.ID != wg.ID || g.Cluster != wg.Cluster {
						t.Fatalf("%s line %d glyph %d: got=(%d,%d) want=(%d,%d)",
							tc.name, li, gi, g.ID, g.Cluster, wg.ID, wg.Cluster)
					}
					if math.Abs(float64(g.X-wg.X)) > 1e-2 || math.Abs(float64(g.Advance-wg.Advance)) > 1e-2 {
						t.Fatalf("%s line %d glyph %d: X/Adv got=(%v,%v) want=(%v,%v)",
							tc.name, li, gi, g.X, g.Advance, wg.X, wg.Advance)
					}
				}
			}
		}
	}

	if ct, ok := s.eng.(*coreText); ok {
		font := ct.ctFont(style)
		fk := shapeCacheFontKey{font: font}
		if f := ct.segCache.fonts[fk]; f == nil || f.disagreed {
			t.Fatalf("expected ShapeCache to pass all multi-script parity checks without disagreement, f=%+v", f)
		}
	}
}

func TestShapeCacheZeroAllocSteadyReflow(t *testing.T) {
	s := New()
	defer s.CloseEngine()

	style := Style{Size: 14}
	_ = s.Layout(Params{Text: "warmup", Style: style})
	ct, ok := s.eng.(*coreText)
	if !ok {
		t.Fatal("coreText engine not active after warmup Layout")
	}
	cases := []struct {
		name   string
		runes  []rune
		widths [2]float32
	}{
		{
			name:   "latin_ligatures",
			runes:  []rune("Efficient offline workflows fulfill different office filtering features across all profiles and documents."),
			widths: [2]float32{165, 225},
		},
		{
			name:   "cjk_mixed",
			runes:  []rune("Order 1042 汉字排版测试与混排顺序文本测试案例 Deploy 🚀✨ cleanly across profiles"),
			widths: [2]float32{150, 210},
		},
	}

	for _, tc := range cases {
		// Warm beyond wrapCheckedFirst and ensure scratch capacity settles cleanly.
		for i := range wrapCheckedFirst + 4 {
			ct.resetScratch()
			lines := ct.shapeCachedSegments(tc.runes, style, nil, tc.widths[i&1], false, false)
			if len(lines) < 2 {
				t.Fatalf("%s warmup: expected wrapped lines, got %d", tc.name, len(lines))
			}
		}
		i := 0
		allocs := testing.AllocsPerRun(20, func() {
			i++
			ct.resetScratch()
			lines := ct.shapeCachedSegments(tc.runes, style, nil, tc.widths[i&1], false, false)
			if len(lines) < 2 {
				t.Fatalf("%s steady: expected wrapped lines, got %d", tc.name, len(lines))
			}
		})
		if allocs != 0 {
			t.Fatalf("%s steady reflow allocs = %.1f, want 0", tc.name, allocs)
		}
	}
}
