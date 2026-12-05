//go:build linux && !android && (amd64 || arm64)

package text

import (
	"math/rand/v2"
	"os"
	"strconv"
	"strings"
	"testing"
)

// Latin text wrapped from one line is what Pango wraps, for any text made of
// what wrapping takes, at any width, in a font's first checks and beyond.
func TestPangoWrapFuzz(t *testing.T) {
	t.Parallel()
	iterations := 400
	if n, err := strconv.Atoi(os.Getenv("ETCH_WRAP_FUZZ")); err == nil {
		iterations = n
	}
	words := []string{"a", "I", "to", "the", "window", "layout", "AVATAR", "Type", "fi", "ffl", "office", "don't", "well-known", "e.g.", "U.S.A.", "1,234.56", "3.14", "$5", "50%", "a/b", "http://example.com/path?q=1&r=2", "(paren)", "[box]", "{curly}", "\"quoted\"", "'single'", "end.", "yes,", "stop;", "wait:", "what?", "no!", "x+y", "a=b", "#tag", "@me", "under_score", "<tag>", "~", "*star*", "pipe|", `back\slash`, "café", "Über", "señor", "naïve", "Ærø", "garçon", "verylongwordthatdoesnotfitalineandhastobrokenbypango", "--", "-", "...", "A-1", "1-2", "T.", "V,", "Y.", "L'", "f)", "ß"}
	seps := []string{" ", " ", " ", " ", "  ", "   ", "", "-", "/"}
	styles := []Style{{Size: 13}, {Size: 14, Weight: 700}, {Size: 13, Italic: true}, {Size: 15, Family: "serif"}, {Size: 12, Family: "sans-serif"}, {Size: 13, Family: "monospace"}, {Size: 13, Lang: "en-US"}}
	rng := rand.New(rand.NewPCG(1, 2))
	s := newSystem()
	s.mu.Lock()
	defer s.mu.Unlock()
	e, ok := s.engine().(*pangoEngine)
	if !ok {
		t.Skip("pango engine unavailable")
	}
	wrapped, leftOut := 0, 0
	defer func() { t.Logf("%d wrappings compared, %d left to Pango", wrapped, leftOut) }()
	for it := range iterations {
		var b strings.Builder
		for range 1 + rng.IntN(80) {
			b.WriteString(words[rng.IntN(len(words))])
			b.WriteString(seps[rng.IntN(len(seps))])
		}
		text := []rune(b.String())
		style := styles[it%len(styles)]
		if !wrapsFromWhole(text, style, nil, 1, false, false) {
			continue
		}
		sk := makePangoStyleKey(style)
		for _, width := range []float32{float32(20 + rng.IntN(100)), float32(100 + rng.IntN(400)), float32(300+rng.IntN(500)) + rng.Float32()} {
			e.resetScratch()
			if f := e.wrapFonts[sk]; f != nil {
				f.checked = wrapCheckedFirst
				f.lines = 1
			}
			got := e.wrapWhole(text, style, width)
			if got == nil {
				leftOut++
				continue
			}
			wrapped++
			want := e.layoutLines(text, style, nil, width, false, false, nil)
			if !sameLines(got, want) {
				t.Fatalf("mismatch for style=%+v width=%v text=%q:\ngot=%+v\nwant=%+v", style, width, string(text), got, want)
			}
		}
	}
	for k, f := range e.wrapFonts {
		if f.disagreed {
			t.Errorf("%+v disagreed with Pango", k)
		}
	}
	if wrapped == 0 {
		t.Error("nothing was wrapped from one line")
	}
}

// A text wrapped across widths is kept while frames wrap it, and let go of
// after.
func TestPangoWrapKept(t *testing.T) {
	t.Parallel()
	s := newSystem()
	s.mu.Lock()
	defer s.mu.Unlock()
	e, ok := s.engine().(*pangoEngine)
	if !ok {
		t.Skip("pango engine unavailable")
	}
	text := []rune("the window layout wraps again at every width of the window")
	style := Style{Size: 13}
	for w := 100; w < 140; w++ {
		e.resetScratch()
		if e.wrapWhole(text, style, float32(w)) == nil {
			t.Fatalf("not wrapped from one line at %d", w)
		}
		e.endFrame()
	}
	if len(e.wholes) != 1 {
		t.Fatalf("%d texts kept, want 1", len(e.wholes))
	}
	for range keptWholeFrames + 1 {
		e.endFrame()
	}
	if len(e.wholes) != 0 {
		t.Errorf("%d texts kept after they stopped wrapping", len(e.wholes))
	}
}
