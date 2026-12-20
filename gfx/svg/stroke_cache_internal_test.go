package svg

import (
	"testing"

	"ekesti.dev/etch/gfx/geom"
)

func TestStrokeCacheBoundedAndLazy(t *testing.T) {
	t.Parallel()

	doc := NewDoc(24, 24,
		StrokeOp(WrapPath(LinePath(4, 12, 20, 12)), StrokeStyle{Width: 2, Cap: CapRound, Join: JoinRound}, CurrentColorPaint()),
	)
	if doc.strokeSlots.Load() != nil {
		t.Fatal("expected strokeSlots to be lazily nil before first ExpandStroke")
	}

	// First expand creates 1 entry.
	doc.Emit(geom.RectF{W: 24, H: 24}, DrawOptions{}, func(op *Op) {
		if op.Kind == OpStrokePath {
			_ = op.ExpandStroke()
		}
	})
	slots := doc.strokeSlots.Load()
	if slots == nil || len(*slots) != 1 {
		t.Fatalf("unexpected strokeSlots: %v", slots)
	}
	entries := (*slots)[0].snap.Load()
	if entries == nil || len(*entries) != 1 {
		t.Fatalf("expected 1 cached entry, got %v", entries)
	}

	// Sweep 500 distinct widths; cache must stay strictly bounded at maxStrokeCacheWidthsPerOp.
	for i := range 500 {
		w := 0.5 + float32(i)*0.05
		doc.Emit(geom.RectF{W: 24, H: 24}, DrawOptions{StrokeWidth: w}, func(op *Op) {
			if op.Kind == OpStrokePath {
				_ = op.ExpandStroke()
			}
		})
	}
	entries = (*slots)[0].snap.Load()
	if entries == nil || len(*entries) > maxStrokeCacheWidthsPerOp {
		t.Fatalf("stroke cache exceeded bound %d: got %d entries", maxStrokeCacheWidthsPerOp, len(*entries))
	}
	if len(*entries) != maxStrokeCacheWidthsPerOp {
		t.Fatalf("expected full bounded cache of %d entries, got %d", maxStrokeCacheWidthsPerOp, len(*entries))
	}
}
