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
	if len(v.flowContainers) != 1 {
		t.Fatalf("expected 1 windowed flow container, got %d", len(v.flowContainers))
	}
	fi := &v.flowIndices[v.coldLayouts.at(int(v.nodes.at(int(v.flowContainers[0])).coldLayout)).flowIdx]
	if !fi.windowed || fi.visEnd >= 300 {
		t.Fatalf("expected bounded flow window, got windowed=%v vis=[%d,%d)", fi.windowed, fi.visStart, fi.visEnd)
	}
	chunksBefore := tv.Harness.Surface.Scene().Slab().LiveChunks()
	if chunksBefore == 0 || chunksBefore >= 200 {
		t.Fatalf("expected bounded live chunks (<200), got %d", chunksBefore)
	}
	baseStart, baseEnd := fi.visStart, fi.visEnd
	baseScans := v.deferredSubtreeScans

	// Hovering visible rows triggers DirtyPaint without moving scroll offsets: must NOT rescan or shift window.
	for i := range 6 {
		y := float64(20 + (i%3)*40)
		tv.SendEvent(input.SurfaceEvent{Kind: input.PointerMove, X: 100, Y: y})
		tv.StepFrame(16 * time.Millisecond)
	}
	if v.deferredSubtreeScans != baseScans {
		t.Fatalf("paint-only hover scanned deferredSubtrees %d times (want 0 extra)", v.deferredSubtreeScans-baseScans)
	}
	if fi.visStart != baseStart || fi.visEnd != baseEnd {
		t.Fatalf("paint-only hover shifted flow window: [%d,%d) -> [%d,%d)", baseStart, baseEnd, fi.visStart, fi.visEnd)
	}

	// Scrolling down must shift the flow window AND keep live chunks bounded via two-way eviction.
	scroll.ScrollTo(0, 4000)
	tv.StepFrame(8 * time.Millisecond)
	if fi.visStart <= baseStart {
		t.Fatalf("expected scroll to advance flow window past %d, got [%d,%d)", baseStart, fi.visStart, fi.visEnd)
	}
	chunksAfter := tv.Harness.Surface.Scene().Slab().LiveChunks()
	if chunksAfter == 0 || chunksAfter >= 200 {
		t.Fatalf("expected bounded live chunks after scroll (<200), got %d", chunksAfter)
	}
}

func TestDeferredSubtreeSkipScanFallback(t *testing.T) {
	t.Parallel()
	scroll := NewScrollState()

	tv, err := NewTestView(func(c *Ctx) {
		Col(c).
			Size(Fill, Fill).
			Clip(ClipRect).
			Scroll(ScrollOpts{State: scroll, Axes: ScrollVertical}).
			Bg(Hex(0xFFFFFF)).
			Body(func() {
				// Non-zero ZOrder header disqualifies flowIndex, exercising deferredSubtrees fallback.
				Box(c).Size(Fill, Px(20)).ZOrder(1)
				for i := range 250 {
					Key(c, i, func() {
						Row(c).
							Size(Fill, Px(40)).
							Bg(Hex(0xFFFFFF)).
							HoverBg(Hex(0xE2E8F0)).
							Body(func() {
								Text(c, fmt.Sprintf("Card %03d", i), text.Style{Size: 13}).Fg(Hex(0x0F172A))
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
	if len(v.deferredSubtrees) < 150 {
		t.Fatalf("expected >150 deferred subtrees in fallback container, got %d", len(v.deferredSubtrees))
	}
	baseScans := v.deferredSubtreeScans

	tv.SendEvent(input.SurfaceEvent{Kind: input.PointerMove, X: 100, Y: 40})
	tv.StepFrame(16 * time.Millisecond)
	if v.deferredSubtreeScans != baseScans {
		t.Fatalf("paint-only hover scanned deferredSubtrees %d times (want 0 extra)", v.deferredSubtreeScans-baseScans)
	}

	prevDeferred := len(v.deferredSubtrees)
	scroll.ScrollTo(0, 4000)
	tv.StepFrame(8 * time.Millisecond)
	if v.deferredSubtreeScans == baseScans || len(v.deferredSubtrees) >= prevDeferred {
		t.Fatalf("expected scroll to materialize deferred subtrees: scans=%d->%d deferred=%d->%d",
			baseScans, v.deferredSubtreeScans, prevDeferred, len(v.deferredSubtrees))
	}
}
