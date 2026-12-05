package ui_test

import (
	"bytes"
	"fmt"
	"testing"
	"time"

	"github.com/ekesti/etch/gfx/text"
	"github.com/ekesti/etch/sys/input"
	"github.com/ekesti/etch/ui"
	"github.com/ekesti/etch/ui/uitest"
)

func TestDeferredRelayoutBoundaryScrollAndForParity(t *testing.T) {
	t.Parallel()
	const count = 240
	baseIDs := make([]int, count)
	for i := range count {
		baseIDs[i] = i + 1
	}

	buildView := func(order *ui.State[[]int], onClickID *int, clicks *int) (*uitest.TestView, *ui.ScrollState, error) {
		var scroll ui.ScrollState
		tv, err := uitest.NewTestView(func(c *ui.Ctx) {
			cur := order.Get(c)
			ui.Col(c.KeyStr("scroll")).
				Size(ui.Fill, ui.Fill).
				Clip(ui.ClipRect).
				ScrollState(&scroll, ui.ScrollOpts{Axes: ui.ScrollVertical}).
				Bg(ui.Hex(0xFFFFFF)).
				PadAll(12).
				Body(func() {
					ui.Col(c).Size(ui.Fill, ui.Hug).Gap(4).Body(func() {
						ui.For(c, cur, func(id int) int { return id }, func(c *ui.Ctx, id int) {
							ui.Row(c).
								Size(ui.Fill, ui.Px(40)).
								RelayoutBoundary().
								PadXY(10, 0).
								Radius(6).
								Bg(ui.Hex(0xE2E8F0)).
								Align(ui.AlignStart, ui.AlignCenter).
								Gap(12).
								OnClick(func(*ui.InputEvent) {
									if onClickID != nil {
										*onClickID = id
									}
									if clicks != nil {
										*clicks++
									}
								}).
								Body(func() {
									ui.Box(c).Size(ui.Px(16), ui.Px(16)).Radius(8).Bg(ui.Hex(0x2563EB))
									ui.Text(c, fmt.Sprintf("Order #%04d", id), text.Style{Size: 13}).Fg(ui.Hex(0x0F172A)).NoWrap(true)
								})
						})
					})
				})
		}, uitest.TestViewOptions{Width: 420, Height: 320, Scale: 1, Backend: "software"})
		return tv, &scroll, err
	}

	orderDyn := ui.NewState(baseIDs)
	var clickedID, clicks int
	tvDyn, scrollDyn, err := buildView(orderDyn, &clickedID, &clicks)
	if err != nil {
		t.Fatalf("NewTestView dyn: %v", err)
	}
	defer tvDyn.Close()
	tvDyn.StepFrame(0)

	// Frame 0 only materializes rows intersecting viewport + overscan (~320 + 256 px << 240 rows).
	chunksInit := tvDyn.Harness.Surface.Scene().Slab().LiveChunks()
	hitsInit := tvDyn.Harness.Surface.Hit().Len()
	if chunksInit >= 80 {
		t.Fatalf("expected offscreen RelayoutBoundary rows to defer chunks on Frame 0 (<80), got %d", chunksInit)
	}
	if hitsInit >= 60 {
		t.Fatalf("expected offscreen RelayoutBoundary rows to defer hit regions on Frame 0 (<60), got %d", hitsInit)
	}

	// Scroll to middle: newly materialized rows must render pixel-for-pixel identical to a scrolled fresh view,
	// and clicking a newly materialized row must dispatch OnClick with exact item ID.
	_, ch := scrollDyn.ContentSize()
	_, vh := scrollDyn.ViewportSize()
	midY := max(ch*0.5-vh*0.5, 0)
	scrollDyn.ScrollTo(0, midY)
	tvDyn.StepFrame(8 * time.Millisecond)

	tvDyn.SendEvent(input.SurfaceEvent{Kind: input.PointerDown, X: 80, Y: 40})
	tvDyn.SendEvent(input.SurfaceEvent{Kind: input.PointerUp, X: 80, Y: 40})
	tvDyn.StepFrame(8 * time.Millisecond)
	if clicks != 1 || clickedID <= 50 {
		t.Fatalf("expected click on newly materialized mid row (>50), got clicks=%d id=%d", clicks, clickedID)
	}

	// Reverse order via ui.For so previously offscreen bottom rows move into viewport at y=0,
	// and verify pixel-exact parity vs fresh view built directly in reversed order.
	rev := make([]int, count)
	for i := range count {
		rev[i] = count - i
	}
	scrollDyn.ScrollTo(0, 0)
	orderDyn.Set(rev)
	tvDyn.StepFrame(8 * time.Millisecond)
	tvDyn.StepFrame(8 * time.Millisecond)

	tvRef, _, err := buildView(ui.NewState(rev), nil, nil)
	if err != nil {
		t.Fatalf("NewTestView ref: %v", err)
	}
	defer tvRef.Close()
	tvRef.StepFrame(0)

	_, _, got := tvDyn.Readback()
	_, _, want := tvRef.Readback()
	if !bytes.Equal(got, want) {
		firstDiff := -1
		minX, minY, maxX, maxY := 420, 320, -1, -1
		diffs := 0
		for i := 0; i+3 < len(got); i += 4 {
			if got[i] != want[i] || got[i+1] != want[i+1] || got[i+2] != want[i+2] || got[i+3] != want[i+3] {
				idx := i / 4
				x, y := idx%420, idx/420
				if firstDiff < 0 {
					firstDiff = idx
				}
				minX, minY = min(minX, x), min(minY, y)
				maxX, maxY = max(maxX, x), max(maxY, y)
				diffs++
			}
		}
		px := firstDiff % 420
		py := firstDiff / 420
		t.Fatalf("pixel mismatch after reversing deferred ui.For RelayoutBoundary rows: %d pixels differ bbox=(%d,%d)-(%d,%d), first at (%d,%d) got=[%d %d %d %d] want=[%d %d %d %d]",
			diffs, minX, minY, maxX, maxY, px, py,
			got[firstDiff*4], got[firstDiff*4+1], got[firstDiff*4+2], got[firstDiff*4+3],
			want[firstDiff*4], want[firstDiff*4+1], want[firstDiff*4+2], want[firstDiff*4+3],
		)
	}
}
