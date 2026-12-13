//go:build windows && (amd64 || arm64)

package text

import (
	"runtime"
	"slices"
	"testing"

	"golang.org/x/image/font/gofont/gomono"
)

// Each engine's in-memory loader reads font data where the app keeps it via the
// owner passed at registration (fontData), rather than copying it per engine and
// duplicating large font buffers across surfaces. DirectWrite keeps the owner
// alive for the uncopied data, and each engine lays out text using the font.
// Go Mono is monospaced, so "iiiiiiii" is as wide as "mmmmmmmm" only in it.
func TestDWriteRegisterKeepsFontDataInPlace(t *testing.T) {
	const family = "Etch Test Owned Mono"
	data := slices.Clone(gomono.TTF) // on the heap, which register pins
	monospaced := func(s *System) bool {
		width := func(text string) float32 {
			return s.Layout(Params{Text: text, Style: Style{Size: 20, Family: family}}).Lines[0].Width
		}
		i, m := width("iiiiiiii"), width("mmmmmmmm")
		return i > m-0.5 && i < m+0.5
	}
	var systems []*System
	for i := range 3 {
		s := newSystem()
		if i == 0 {
			s.mu.Lock()
			added := s.engine().(*dwrite).factory5 != 0
			s.mu.Unlock()
			if !added {
				t.Skip("no IDWriteFactory5 (Windows 10 version 1703)")
			}
		}
		before := fontData.owner.refs.Load()
		if err := s.RegisterFont(data, family); err != nil {
			t.Fatal(err)
		}
		if got := fontData.owner.refs.Load(); got <= before {
			t.Errorf("engine %d: DirectWrite holds the owner of the font's data %d times, as before registering it: it copied the data", i+1, got)
		}
		if !monospaced(s) {
			t.Errorf("engine %d: text does not use the registered font", i+1)
		}
		systems = append(systems, s)
	}
	fontData.mu.Lock()
	pinned := fontData.pinned[&data[0]]
	fontData.mu.Unlock()
	if !pinned {
		t.Error("the font's data is not pinned")
	}
	runtime.KeepAlive(systems)
}

func TestDWriteSerifCJKFallback(t *testing.T) {
	t.Parallel()
	s := newSystem()
	defer s.closeEngine()
	s.mu.Lock()
	defer s.mu.Unlock()
	e := s.engine().(*dwrite)
	if !e.hasSystem("SimSun") && !e.hasSystem("NSimSun") && !e.hasSystem("PMingLiU") && !e.hasSystem("Yu Mincho") {
		t.Skip("no Windows CJK serif font installed")
	}
	serifCJK := map[string]bool{
		"SimSun": true, "NSimSun": true, "PMingLiU": true, "MingLiU": true,
		"Yu Mincho": true, "MS PMincho": true, "MS Mincho": true, "Batang": true, "Gungsuh": true,
	}
	for _, fam := range []string{"serif", "Georgia, serif"} {
		e.resetScratch()
		lines := e.shapeText([]rune("Ag 衬线体"), Style{Size: 18, Family: fam}, nil, 0, false, false)
		foundCJK := false
		for _, ln := range lines {
			for _, run := range ln.runs {
				if run.font == nil {
					continue
				}
				name := faceFamily(run.font.native)
				for _, r := range []rune("Ag 衬线体")[run.start:run.end] {
					if isCJK(r) {
						foundCJK = true
						if !serifCJK[name] {
							t.Errorf("family %q rendered CJK in %q, want a CJK serif font", fam, name)
						}
					}
				}
			}
		}
		if !foundCJK {
			t.Errorf("family %q produced no CJK run", fam)
		}
	}
}

func TestDWriteSpanFallbackList(t *testing.T) {
	t.Parallel()
	s := newSystem()
	defer s.closeEngine()
	s.mu.Lock()
	defer s.mu.Unlock()
	e := s.engine().(*dwrite)
	if !e.hasSystem("Georgia") || !e.hasSystem("SimSun") {
		t.Skip("Georgia or SimSun not installed")
	}
	e.resetScratch()
	txt := []rune("Hello 衬线体")
	lines := e.shapeText(txt, Style{Size: 16}, []Span{{End: len(txt), Family: "Georgia, SimSun"}}, 0, false, false)
	var latinFam, cjkFam string
	for _, ln := range lines {
		for _, run := range ln.runs {
			if run.font == nil {
				continue
			}
			fam := faceFamily(run.font.native)
			for _, r := range txt[run.start:run.end] {
				if r == 'H' {
					latinFam = fam
				} else if r == '衬' {
					cjkFam = fam
				}
			}
		}
	}
	if latinFam != "Georgia" || cjkFam != "SimSun" {
		t.Errorf("span fallback list got latin=%q cjk=%q, want Georgia / SimSun", latinFam, cjkFam)
	}
}

func TestDWriteWantsEmojiPresentationAndKeycap(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name string
		u16  []uint16
		want bool
	}{
		{"keycap 1", []uint16{'1', 0xFE0F, 0x20E3}, true},
		{"star", []uint16{0x2B50}, true},
		{"star text VS15", []uint16{0x2B50, 0xFE0E}, false},
		{"sun VS16", []uint16{0x2600, 0xFE0F}, true},
		{"ascii A with VS16", []uint16{'A', 0xFE0F}, false},
		{"cjk", []uint16{'中'}, false},
	}
	for _, tc := range cases {
		if got := wantsEmojiPresentation(tc.u16); got != tc.want {
			t.Errorf("%s: wantsEmojiPresentation(%x) = %v, want %v", tc.name, tc.u16, got, tc.want)
		}
	}

	s := newSystem()
	defer s.closeEngine()
	// Keycap emoji cluster should keep emoji presentation and not degrade to plain monochrome '1'.
	l := s.Layout(Params{Text: "1\uFE0F\u20E3", Style: Style{Size: 24}})
	if len(l.Lines) != 1 || len(l.Lines[0].Glyphs) == 0 {
		t.Fatalf("unexpected keycap layout: %+v", l.Lines)
	}
	if g := l.Lines[0].Glyphs[0]; g.Font == nil || !g.Font.Color() {
		t.Logf("keycap glyph font color=%v (host may lack Segoe UI Emoji color keycaps)", g.Font != nil && g.Font.Color())
	}
}

func TestDWriteGrayscaleContrastLUT(t *testing.T) {
	t.Parallel()
	e := &dwrite{gamma: 1.8, text: textParams{Contrast: 1.0}}
	e.buildGrayLUTs()
	for s := range shadesCount + 1 {
		if e.grayLUT[s][0] != 0 || e.grayLUT[s][255] != 255 {
			t.Fatalf("shade %d endpoints = (%d,%d), want (0,255)", s, e.grayLUT[s][0], e.grayLUT[s][255])
		}
		if e.thinLUT[s][128] <= e.grayLUT[s][128] {
			t.Fatalf("shade %d thin LUT mid=%d <= normal=%d", s, e.thinLUT[s][128], e.grayLUT[s][128])
		}
		if s > 0 && e.grayLUT[s][128] <= e.grayLUT[s-1][128] {
			t.Fatalf("grayLUT not monotonic across shades at mid=128: shade %d (%d) <= shade %d (%d)", s, e.grayLUT[s][128], s-1, e.grayLUT[s-1][128])
		}
	}
	if e.grayLUT[0][128] <= 128 {
		t.Fatalf("dark shade contrast boost missing at mid=128: got %d", e.grayLUT[0][128])
	}
}

func TestDWriteMissingGlyphTofu(t *testing.T) {
	t.Parallel()
	b := dwMissingGlyphTofu(&Font{Size: 16, CapHeight: 12}, 1)
	if b.w < 4 || b.h < 6 || len(b.pix) != b.w*b.h || isBlankMask(b.pix) {
		t.Fatalf("invalid tofu bitmap: %+v", b)
	}
}
