package ui

import (
	"fmt"
	"testing"
	"time"

	"github.com/ekesti/etch/gfx/text"
	"github.com/ekesti/etch/sys/input"
)

func TestDeferredSubtreeSkipScanOnPaintOnlyCommit(t *testing.T) {
	t.Parallel()
	scroll := NewScrollState()

	tv, err := NewTestView(func(c *Ctx) {
		Col(c).
			Size(Fill, Fill).
			Clip(ClipRect).
			Scroll(ScrollOpts{State: scroll, Axes: ScrollVertical}).
			Bg(Hex(0xFFFFFF)).
			Body(func() {
				for i := range 300 {
					Key(c, i, func() {
						Row(c).
							Size(Fill, Px(40)).
							RelayoutBoundary().
							Bg(Hex(0xFFFFFF)).
							HoverBg(Hex(0xE2E8F0)).
							Body(func() {
								Text(c, fmt.Sprintf("Row %03d", i), text.Style{Size: 13}).Fg(Hex(0x0F172A))
							})
					})
				}
			})
	}, TestViewOptions{Width: 400, Height: 320, Scale: 1, Backend: "software"})
	if err != nil {
		t.Fatalf("NewTestView: %v", err)
	}
	defer tv.Close()

	tv.StepFrame(0)
	v := tv.View
	if len(v.deferredSubtrees) < 200 {
		t.Fatalf("expected >200 deferred subtrees, got %d", len(v.deferredSubtrees))
	}
	baseScans := v.deferredSubtreeScans

	// Hovering visible rows triggers DirtyPaint without moving scroll offsets: must NOT rescan deferredSubtrees.
	for i := range 6 {
		y := float64(20 + (i%3)*40)
		tv.SendEvent(input.SurfaceEvent{Kind: input.PointerMove, X: 100, Y: y})
		tv.StepFrame(16 * time.Millisecond)
	}
	if v.deferredSubtreeScans != baseScans {
		t.Fatalf("paint-only hover scanned deferredSubtrees %d times (want 0 extra, before=%d after=%d)",
			v.deferredSubtreeScans-baseScans, baseScans, v.deferredSubtreeScans)
	}

	// Scrolling must immediately detect offset change and materialize newly visible rows.
	prevDeferred := len(v.deferredSubtrees)
	scroll.ScrollTo(0, 4000)
	tv.StepFrame(8 * time.Millisecond)
	if v.deferredSubtreeScans == baseScans {
		t.Fatalf("expected scroll to scan deferredSubtrees, scans stuck at %d", v.deferredSubtreeScans)
	}
	if len(v.deferredSubtrees) >= prevDeferred {
		t.Fatalf("expected scroll to materialize offscreen rows, deferred %d -> %d", prevDeferred, len(v.deferredSubtrees))
	}
}
