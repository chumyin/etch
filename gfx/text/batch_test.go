package text

import (
	"fmt"
	"strings"
	"sync"
	"testing"
)

func TestPreLayoutBatchAndDocLayoutParallel(t *testing.T) {
	t.Parallel()
	sys := New()
	defer sys.CloseEngine()
	seq := New()
	defer seq.CloseEngine()

	params := make([]Params, 64)
	for i := range params {
		params[i] = Params{
			Text:  fmt.Sprintf("Card %03d — mixed 中文排版 and English wrapping metrics for parallel shaping test.", i),
			Style: Style{Size: 12, LineHeight: 1.38},
			Width: 162,
		}
	}

	// Verify concurrent PreLayoutBatch and Layout calls are race-free and match sequential Layout.
	var wg sync.WaitGroup
	wg.Add(3)
	go func() {
		defer wg.Done()
		sys.PreLayoutBatch(params[:32])
	}()
	go func() {
		defer wg.Done()
		sys.PreLayoutBatch(params[16:])
	}()
	go func() {
		defer wg.Done()
		_ = sys.Layout(params[0])
	}()
	wg.Wait()

	for i, p := range params {
		got := sys.Layout(p)
		want := seq.Layout(p)
		if len(got.Lines) != len(want.Lines) || got.Height != want.Height || got.Width != want.Width {
			t.Fatalf("param %d mismatch: got (%d lines, %.3fx%.3f), want (%d lines, %.3fx%.3f)",
				i, len(got.Lines), got.Width, got.Height, len(want.Lines), want.Width, want.Height)
		}
	}

	// Verify DocLayout parallel cold EnsureWindow on 72 paragraphs.
	var b strings.Builder
	for i := range 72 {
		fmt.Fprintf(&b, "Paragraph %02d: mixed 中文段落 formatting and multi-line English prose that wraps inside 420 DIPs.\n", i)
	}
	src := NewSource(b.String())
	pDoc := Params{Style: Style{Size: 13, LineHeight: 1.4}, Width: 420}
	docPar := NewDocLayout(sys, pDoc, src)
	docSeq := NewDocLayout(seq, pDoc, NewSource(b.String()))

	docPar.EnsureWindow(0, 8000)
	docSeq.EnsureWindow(0, 8000)

	if docPar.ParagraphCount() != docSeq.ParagraphCount() || docPar.ShapedCount() == 0 {
		t.Fatalf("DocLayout counts mismatch: par=(%d/%d) seq=(%d/%d)",
			docPar.ShapedCount(), docPar.ParagraphCount(), docSeq.ShapedCount(), docSeq.ParagraphCount())
	}
	if docPar.TotalHeight() != docSeq.TotalHeight() {
		t.Fatalf("DocLayout TotalHeight mismatch: par=%.3f seq=%.3f", docPar.TotalHeight(), docSeq.TotalHeight())
	}
}
