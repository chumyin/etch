package ui

import (
	"fmt"
	"testing"
	"time"

	"github.com/ekesti/etch/gfx/geom"
	"github.com/ekesti/etch/gfx/text"
	"github.com/ekesti/etch/sys/input"
)

func TestFlowIndexFixedRowsAutoDeferralAndEviction(t *testing.T) {
	t.Parallel()
	scroll := NewScrollState()
	items := make([]int, 3000)
	for i := range items {
		items[i] = i
	}

	tv, err := NewTestView(func(c *Ctx) {
		Col(c).
			Size(Fill, Fill).
			Clip(ClipRect).
			Scroll(ScrollOpts{State: scroll, Axes: ScrollVertical}).
			Body(func() {
				For(c, items, func(i int) int { return i }, func(c *Ctx, i int) {
					Row(c).
						Size(Fill, Px(36)).
						Bg(Hex(0xFFFFFF)).
						HoverBg(Hex(0xE2E8F0)).
						OnClick(func(*InputEvent) {}).
						Body(func() {
							Text(c, fmt.Sprintf("Row %04d", i), text.Style{Size: 13}).Fg(Hex(0x0F172A))
						})
				})
			})
	}, TestViewOptions{Width: 420, Height: 360, Scale: 1, Backend: "software"})
	if err != nil {
		t.Fatalf("NewTestView: %v", err)
	}
	defer tv.Close()

	tv.StepFrame(0)
	if live := tv.View.Dev().ArenaStats().LiveNodes; live < 6000 {
		t.Fatalf("expected >=6000 L2 nodes preserved, got %d", live)
	}
	if len(tv.View.deferredSubtrees) != 0 {
		t.Fatalf("expected 0 deferredSubtrees under flowIndex windowing, got %d", len(tv.View.deferredSubtrees))
	}

	checkBounded := func(tag string, sy float32) {
		scroll.ScrollTo(0, sy)
		tv.StepFrame(16 * time.Millisecond)
		stats := tv.Harness.Surface.Scene().Slab().Stats()
		hits := tv.Harness.Surface.Hit().Len()
		if stats.LivePrimitives == 0 || stats.LivePrimitives >= 500 {
			t.Fatalf("%s: expected bounded LivePrimitives (1..499), got %d", tag, stats.LivePrimitives)
		}
		if hits == 0 || hits >= 120 {
			t.Fatalf("%s: expected bounded HitIndex (<120), got %d", tag, hits)
		}
	}

	checkBounded("top", 0)
	checkBounded("mid", 45000)
	checkBounded("bottom", 107000)
	checkBounded("back-top", 0)
}

func TestFlowIndexHugCardsWithShadowTwoWayEviction(t *testing.T) {
	t.Parallel()
	scroll := NewScrollState()
	items := make([]int, 3000)
	for i := range items {
		items[i] = i
	}

	tv, err := NewTestView(func(c *Ctx) {
		Col(c).
			Size(Fill, Fill).
			Clip(ClipRect).
			Scroll(ScrollOpts{State: scroll, Axes: ScrollVertical}).
			Body(func() {
				Col(c).Size(Fill, Hug).Gap(8).Body(func() {
					For(c, items, func(i int) int { return i }, func(c *Ctx, i int) {
						Col(c).
							Size(Fill, Hug).
							PadAll(10).
							Radius(8).
							Bg(Hex(0xFFFFFF)).
							Shadow(Shadow{Color: HexA(0x00000020), Blur: 12, OffsetY: 4}).
							Body(func() {
								Text(c, fmt.Sprintf("Message #%d: hello wrapped world", i), text.Style{Size: 13}).
									Fg(Hex(0x111827))
							})
					})
				})
			})
	}, TestViewOptions{Width: 420, Height: 360, Scale: 1, Backend: "software"})
	if err != nil {
		t.Fatalf("NewTestView: %v", err)
	}
	defer tv.Close()

	tv.StepFrame(0)
	topPrims := tv.Harness.Surface.Scene().Slab().Stats().LivePrimitives
	if topPrims == 0 || topPrims >= 1000 {
		t.Fatalf("initial hug cards: expected bounded LivePrimitives (<1000), got %d", topPrims)
	}

	scroll.ScrollTo(0, 60000)
	tv.StepFrame(16 * time.Millisecond)
	midPrims := tv.Harness.Surface.Scene().Slab().Stats().LivePrimitives
	if midPrims == 0 || midPrims >= 1000 {
		t.Fatalf("mid scroll hug cards: expected bounded LivePrimitives (<1000), got %d", midPrims)
	}
	if len(tv.View.flowContainers) != 1 {
		t.Fatalf("expected 1 flowContainer, got %d", len(tv.View.flowContainers))
	}
	fi := &tv.View.flowIndices[tv.View.coldLayouts.at(int(tv.View.nodes.at(int(tv.View.flowContainers[0])).coldLayout)).flowIdx]
	if fi.inkPad <= 0 {
		t.Fatalf("expected positive inkPad for shadow cards, got %v", fi.inkPad)
	}
	if len(fi.liveNodes) == 0 || len(fi.liveNodes) >= 80 {
		t.Fatalf("expected bounded liveNodes (<80), got %d", len(fi.liveNodes))
	}
}

func TestFlowIndexForReorderAndFilterThreshold(t *testing.T) {
	t.Parallel()
	scroll := NewScrollState()
	listState := NewState([]int{})
	initItems := make([]int, 120)
	for i := range initItems {
		initItems[i] = i
	}
	listState.Set(initItems)

	tv, err := NewTestView(func(c *Ctx) {
		items := listState.Get(c)
		Col(c).
			Size(Fill, Fill).
			Clip(ClipRect).
			Scroll(ScrollOpts{State: scroll, Axes: ScrollVertical}).
			Body(func() {
				For(c, items, func(i int) int { return i }, func(c *Ctx, i int) {
					Row(c).Size(Fill, Px(30)).Bg(Hex(0xF8FAFC)).OnClick(func(*InputEvent) {}).Body(func() {
						Text(c, fmt.Sprintf("Item %03d", i), text.Style{Size: 12}).Fg(Hex(0x0F172A))
					})
				})
			})
	}, TestViewOptions{Width: 360, Height: 240, Scale: 1, Backend: "software"})
	if err != nil {
		t.Fatalf("NewTestView: %v", err)
	}
	defer tv.Close()

	tv.StepFrame(0)
	if len(tv.View.flowContainers) != 1 {
		t.Fatalf("expected active flowContainer for 120 items, got %d", len(tv.View.flowContainers))
	}

	// Reverse order while scrolled.
	scroll.ScrollTo(0, 1200)
	tv.StepFrame(16 * time.Millisecond)
	rev := make([]int, 120)
	for i := range rev {
		rev[i] = 119 - i
	}
	listState.Set(rev)
	tv.StepFrame(16 * time.Millisecond)
	if len(tv.View.flowContainers) != 1 {
		t.Fatalf("expected flowContainer after reorder, got %d", len(tv.View.flowContainers))
	}

	// Shrink below 32 items: windowing must disable cleanly and commit all 12 items.
	small := make([]int, 12)
	for i := range small {
		small[i] = i
	}
	scroll.ScrollTo(0, 0)
	listState.Set(small)
	tv.StepFrame(16 * time.Millisecond)
	if len(tv.View.flowContainers) != 0 {
		t.Fatalf("expected flowContainers == 0 below threshold (12 items), got %d", len(tv.View.flowContainers))
	}
	if hits := tv.Harness.Surface.Hit().Len(); hits < 12 {
		t.Fatalf("expected all 12 small items in HitIndex, got %d", hits)
	}

	// Grow back above threshold: windowing re-enables cleanly.
	listState.Set(initItems)
	tv.StepFrame(16 * time.Millisecond)
	if len(tv.View.flowContainers) != 1 {
		t.Fatalf("expected flowContainer re-enabled at 120 items, got %d", len(tv.View.flowContainers))
	}
}

func TestFlowIndexProtectionAndOffscreenSignalUpdate(t *testing.T) {
	t.Parallel()
	scroll := NewScrollState()
	items := make([]int, 120)
	for i := range items {
		items[i] = i
	}
	row100Text := NewState("Initial 100")

	tv, err := NewTestView(func(c *Ctx) {
		Col(c).
			Size(Fill, Fill).
			Clip(ClipRect).
			Scroll(ScrollOpts{State: scroll, Axes: ScrollVertical}).
			Body(func() {
				For(c, items, func(i int) int { return i }, func(c *Ctx, i int) {
					if i == 0 {
						Row(c).Size(Fill, Px(36)).Focusable().Bg(Hex(0xFFFFFF)).OnClick(func(*InputEvent) {}).Body(func() {
							Text(c, "Focused Row 0", text.Style{Size: 12}).Fg(Hex(0x000000))
						})
						return
					}
					if i == 100 {
						Row(c).Size(Fill, Px(36)).Bg(Hex(0xFFFFFF)).OnClick(func(*InputEvent) {}).Body(func() {
							Text(c, row100Text.Get(c), text.Style{Size: 12}).Fg(Hex(0x000000))
						})
						return
					}
					Row(c).Size(Fill, Px(36)).Bg(Hex(0xFFFFFF)).Body(func() {
						Text(c, fmt.Sprintf("Row %d", i), text.Style{Size: 12}).Fg(Hex(0x000000))
					})
				})
			})
	}, TestViewOptions{Width: 360, Height: 240, Scale: 1, Backend: "software"})
	if err != nil {
		t.Fatalf("NewTestView: %v", err)
	}
	defer tv.Close()

	tv.StepFrame(0)
	// Focus row 0 via click.
	tv.SendEvent(input.SurfaceEvent{Kind: input.PointerMove, X: 40, Y: 18})
	tv.StepFrame(8 * time.Millisecond)
	tv.SendEvent(input.SurfaceEvent{Kind: input.PointerDown, X: 40, Y: 18, Buttons: 1, Clicks: 1})
	tv.StepFrame(8 * time.Millisecond)
	tv.SendEvent(input.SurfaceEvent{Kind: input.PointerUp, X: 40, Y: 18, Clicks: 1})
	tv.StepFrame(8 * time.Millisecond)
	if tv.View.focusedNode == 0 {
		t.Fatalf("expected focusedNode != 0 on row 0")
	}
	focused := tv.View.focusedNode

	// Scroll to row 100 (y = 3600). Focused row 0 must remain protected from eviction!
	scroll.ScrollTo(0, 3600)
	tv.StepFrame(16 * time.Millisecond)
	if _, ok := tv.Harness.Surface.Hit().Find(uint64(focused)); !ok {
		t.Fatalf("focused offscreen row %d was unexpectedly evicted from HitIndex", focused)
	}

	// Scroll back to top (row 100 is now evicted).
	scroll.ScrollTo(0, 0)
	tv.StepFrame(16 * time.Millisecond)
	chunksBefore := tv.Harness.Surface.Scene().Slab().LiveChunks()

	// Update signal inside evicted row 100 while offscreen: must not leak chunks into Scene.
	row100Text.Set("Updated 100")
	tv.StepFrame(16 * time.Millisecond)
	chunksAfter := tv.Harness.Surface.Scene().Slab().LiveChunks()
	if chunksAfter > chunksBefore {
		t.Fatalf("offscreen update leaked scene chunks: before=%d after=%d", chunksBefore, chunksAfter)
	}

	// Scroll to row 100 again and verify pixels change cleanly when updated text commits.
	scroll.ScrollTo(0, 3550)
	tv.StepFrame(16 * time.Millisecond)
	_, _, pxAfter := tv.Readback()
	row100Text.Set("Second Update 100")
	tv.StepFrame(16 * time.Millisecond)
	w, h, pxFinal := tv.Readback()
	diff := 0
	for i := 0; i+3 < len(pxAfter) && i+3 < len(pxFinal); i += 4 {
		if pxAfter[i] != pxFinal[i] || pxAfter[i+1] != pxFinal[i+1] || pxAfter[i+2] != pxFinal[i+2] {
			diff++
		}
	}
	if w == 0 || h == 0 || diff == 0 {
		t.Fatalf("expected visible row 100 re-entry update to render changed pixels (w=%d h=%d diff=%d)", w, h, diff)
	}
}

func TestFlowIndexAccessibilityRetainsAllNodes(t *testing.T) {
	t.Parallel()
	scroll := NewScrollState()
	items := make([]int, 100)
	for i := range items {
		items[i] = i
	}

	tv, err := NewTestView(func(c *Ctx) {
		Col(c).
			Size(Fill, Fill).
			Clip(ClipRect).
			Scroll(ScrollOpts{State: scroll, Axes: ScrollVertical}).
			Body(func() {
				For(c, items, func(i int) int { return i }, func(c *Ctx, i int) {
					Row(c).
						Size(Fill, Px(32)).
						Access(Access{Role: input.RoleButton, Label: fmt.Sprintf("btn-%d", i)}).
						OnClick(func(*InputEvent) {}).
						Body(func() {
							Text(c, fmt.Sprintf("Btn %d", i), text.Style{Size: 12})
						})
				})
			})
	}, TestViewOptions{
		Width:   320,
		Height:  200,
		Scale:   1,
		Backend: "software",
	})
	if err != nil {
		t.Fatalf("NewTestView: %v", err)
	}
	defer tv.Close()

	tv.Harness.SetAccessibility(true)
	tv.StepFrame(0)
	tree, _ := tv.Harness.AccessTree()
	if tree == nil {
		t.Fatalf("expected non-nil AccessTree")
	}
	btnCount := 0
	for _, an := range tree.Nodes {
		if len(an.Label) >= 4 && an.Label[:4] == "btn-" {
			btnCount++
		}
	}
	if btnCount != 100 {
		t.Fatalf("expected all 100 L2 accessibility nodes preserved despite flow windowing, got %d", btnCount)
	}
}

func TestFlowIndexLocalScopeRelayoutKeepsOffscreenDeferredAndNoDoubleLayout(t *testing.T) {
	t.Parallel()
	scroll := NewScrollState()
	base := make([]int, 3000)
	for i := range base {
		base[i] = i
	}
	mode := NewState(0)

	tv, err := NewTestView(func(c *Ctx) {
		Col(c).
			Size(Fill, Fill).
			Clip(ClipRect).
			Scroll(ScrollOpts{State: scroll, Axes: ScrollVertical}).
			Body(func() {
				Scope(c, func(c *Ctx) {
					m := mode.Get(c)
					items := base
					if m == 1 {
						items = base[500:2500]
					}
					Col(c).Size(Fill, Hug).Body(func() {
						For(c, items, func(i int) int { return i }, func(c *Ctx, i int) {
							Row(c).Size(Fill, Px(36)).Body(func() {
								Text(c, fmt.Sprintf("Row %04d", i), text.Style{Size: 13})
								Text(c, "Status", text.Style{Size: 12})
							})
						})
					})
				})
			})
	}, TestViewOptions{Width: 420, Height: 320, Scale: 1, Backend: "software"})
	if err != nil {
		t.Fatalf("NewTestView: %v", err)
	}
	defer tv.Close()

	tv.StepFrame(0)
	// Mutating local Scope state inside Scroll container changes content height and
	// drops 1000 rows: local relayout must preserve scroll context (so offscreen rows
	// defer layout) and must NOT re-layout the scope subtree a second time.
	mode.Set(1)
	tv.StepFrame(16 * time.Millisecond)
	if got := tv.View.subLayoutNodes; got > 6500 {
		t.Fatalf("expected local relayout with scroll context to skip offscreen layout & double pass, subLayoutNodes=%d", got)
	}
	if got := tv.Harness.Surface.Scene().Slab().Stats().LivePrimitives; got == 0 || got >= 500 {
		t.Fatalf("expected bounded LivePrimitives after scope relayout, got %d", got)
	}
}

func TestFlowIndexTextBlockPoolRecyclingAndBlockerIsolation(t *testing.T) {
	t.Parallel()
	scroll := NewScrollState()
	search := NewState("")
	items := make([]int, 120)
	for i := range items {
		items[i] = i
	}
	onLayoutCount := 0

	tv, err := NewTestView(func(c *Ctx) {
		Col(c).Size(Fill, Fill).Body(func() {
			// Blocker sibling outside scroll container (TextInput + OnLayout + Portal-like anchor).
			Row(c).Size(Fill, Px(32)).OnLayout(func(bounds, visible geom.RectF) {
				onLayoutCount++
			}).Body(func() {
				Text(c, search.Get(c), text.Style{Size: 12}).
					TextInput(TextInputOpts{})
			})
			Col(c).
				Size(Fill, Fill).
				Clip(ClipRect).
				Scroll(ScrollOpts{State: scroll, Axes: ScrollVertical}).
				Body(func() {
					For(c, items, func(i int) int { return i }, func(c *Ctx, i int) {
						Row(c).Size(Fill, Px(36)).Bg(Hex(0xFFFFFF)).Body(func() {
							Text(c, fmt.Sprintf("Pooled Row %03d", i), text.Style{Size: 13}).Fg(Hex(0x111827))
						})
					})
				})
		})
	}, TestViewOptions{Width: 400, Height: 300, Scale: 1, Backend: "software"})
	if err != nil {
		t.Fatalf("NewTestView: %v", err)
	}
	defer tv.Close()

	tv.StepFrame(0)
	if onLayoutCount == 0 {
		t.Fatalf("expected header OnLayout to fire")
	}
	// None of the scroll list rows should have deferBlockerBits set.
	if len(tv.View.flowContainers) != 1 {
		t.Fatalf("expected 1 flowContainer, got %d", len(tv.View.flowContainers))
	}
	fi := &tv.View.flowIndices[tv.View.coldLayouts.at(int(tv.View.nodes.at(int(tv.View.flowContainers[0])).coldLayout)).flowIdx]
	for _, sp := range fi.spans {
		if tv.View.hasDeferBlockerSubtree(sp.id) {
			t.Fatalf("offscreen/list row %d unexpectedly flagged with deferBlockerBit", sp.id)
		}
	}

	// Scroll down to middle (evicted top blocks are immediately reused by incoming rows),
	// then to the bottom edge where fewer rows overlap overscan so surplus blocks remain pooled.
	scroll.ScrollTo(0, 2000)
	tv.StepFrame(16 * time.Millisecond)
	scroll.ScrollTo(0, 4050)
	tv.StepFrame(16 * time.Millisecond)
	if len(tv.View.textBlockPool) == 0 {
		t.Fatalf("expected surplus evicted TextBlocks in textBlockPool at scroll bottom, got 0")
	}
	scroll.ScrollTo(0, 0)
	tv.StepFrame(16 * time.Millisecond)
	if len(tv.View.textBlockPool) > maxTextBlockPool {
		t.Fatalf("textBlockPool exceeded max %d: got %d", maxTextBlockPool, len(tv.View.textBlockPool))
	}
}

func TestFlowIndexScrollHysteresisZeroChurn(t *testing.T) {
	t.Parallel()
	scroll := NewScrollState()
	items := make([]int, 200)
	for i := range items {
		items[i] = i
	}

	tv, err := NewTestView(func(c *Ctx) {
		Col(c).
			Size(Fill, Fill).
			Clip(ClipRect).
			Scroll(ScrollOpts{State: scroll, Axes: ScrollVertical}).
			Body(func() {
				For(c, items, func(i int) int { return i }, func(c *Ctx, i int) {
					Row(c).Size(Fill, Px(36)).Bg(Hex(0xFFFFFF)).Body(func() {
						Text(c, fmt.Sprintf("Hyst Row %03d", i), text.Style{Size: 13}).Fg(Hex(0x111827))
					})
				})
			})
	}, TestViewOptions{Width: 400, Height: 360, Scale: 1, Backend: "software"})
	if err != nil {
		t.Fatalf("NewTestView: %v", err)
	}
	defer tv.Close()

	tv.StepFrame(0)
	fi := &tv.View.flowIndices[tv.View.coldLayouts.at(int(tv.View.nodes.at(int(tv.View.flowContainers[0])).coldLayout)).flowIdx]
	initVisEnd := fi.visEnd
	seqBefore := tv.Harness.Surface.Scene().Slab().AllocSeq()

	// Scroll within the 192 DIP lead margin (scrollDeferOverscan 256 - flowWindowLeadMargin 64).
	for _, sy := range []float32{24, 60, 120, 180} {
		scroll.ScrollTo(0, sy)
		tv.StepFrame(16 * time.Millisecond)
		if gotSeq := tv.Harness.Surface.Scene().Slab().AllocSeq(); gotSeq != seqBefore {
			t.Fatalf("scroll to %.0f within hysteresis margin churned slab chunks: AllocSeq %d -> %d", sy, seqBefore, gotSeq)
		}
		if fi.visEnd != initVisEnd {
			t.Fatalf("scroll to %.0f within hysteresis margin unexpectedly re-windowed: visEnd %d -> %d", sy, initVisEnd, fi.visEnd)
		}
	}

	// Cross the lead margin threshold so incoming rows materialize well before entering the viewport.
	scroll.ScrollTo(0, 220)
	tv.StepFrame(16 * time.Millisecond)
	if fi.visEnd <= initVisEnd {
		t.Fatalf("expected scroll past hysteresis threshold (220) to advance visEnd beyond %d, got %d", initVisEnd, fi.visEnd)
	}
}
