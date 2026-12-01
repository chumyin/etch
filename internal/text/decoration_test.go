package text

import (
	"testing"

	"github.com/ekesti/etch/internal/scene"
)

func TestAppendDecorationsCachedZeroAllocAndParity(t *testing.T) {
	s := newSystem()
	l := s.Layout(Params{Text: "Underline parity & zero-alloc cache", Style: Style{Size: 16}})
	if len(l.Lines) == 0 || len(l.Lines[0].Glyphs) == 0 {
		t.Fatal("missing shaped glyphs")
	}
	n := len(l.Lines[0].Glyphs)
	first := s.AppendDecorations(nil, l, 0, 0, n, 1, 7, 0, 2, Underline, LineStyle{Thick: 1.5})
	if len(first) == 0 {
		t.Fatal("expected decoration primitives")
	}
	second := s.AppendDecorations(nil, l, 0, 0, n, 1, 7, 0, 2, Underline, LineStyle{Thick: 1.5})
	if len(first) != len(second) {
		t.Fatalf("decoration cache count mismatch: %d vs %d", len(first), len(second))
	}
	for i := range first {
		if first[i] != second[i] {
			t.Fatalf("decoration[%d] mismatch: %+v vs %+v", i, first[i], second[i])
		}
	}

	buf := make([]scene.Primitive, 0, len(first)+4)
	allocs := testing.AllocsPerRun(100, func() {
		buf = s.AppendDecorations(buf[:0], l, 0, 0, n, 1, 7, 0, 2, Underline, LineStyle{Thick: 1.5})
	})
	if allocs != 0 {
		t.Fatalf("expected 0 allocs/op on cached AppendDecorations, got %v", allocs)
	}
}
