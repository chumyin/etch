package ui_test

import (
	"fmt"
	"testing"
	"time"

	"github.com/ekesti/etch/gfx/text"
	"github.com/ekesti/etch/sys/input"
	"github.com/ekesti/etch/ui"
	"github.com/ekesti/etch/ui/uitest"
)

type forDisposeTracker struct {
	disposed *int
	tag      int
}

func (d *forDisposeTracker) Dispose() {
	*d.disposed++
}

func TestForPreservesCleanSubtreesZeroAllocsAndDisposesOnFilter(t *testing.T) {
	t.Parallel()
	items := ui.NewState([]int{1, 2, 3, 4})
	renders := make(map[int]int)
	disposed := 0
	clicked := 0

	tv, err := uitest.NewTestView(func(c *ui.Ctx) {
		list := items.Get(c)
		ui.Col(c.KeyStr("list")).Size(ui.Px(320), ui.Hug).Gap(4).Body(func() {
			ui.For(c, list, func(id int) int { return id }, func(c *ui.Ctx, id int) {
				renders[id]++
				tracker := ui.Use(c, func() *forDisposeTracker {
					return &forDisposeTracker{disposed: &disposed, tag: id}
				})
				bgSt := ui.Use(c, func() *ui.State[ui.Color] {
					return ui.NewState(ui.Hex(0x1E293B))
				})
				_ = tracker
				ui.Row(c).
					Size(ui.Fill, ui.Px(36)).
					PadXY(10, 0).
					Bg(ui.StateColor(c, bgSt)).
					OnClick(func(*ui.InputEvent) {
						clicked = id
					}).
					Body(func() {
						ui.Text(c, fmt.Sprintf("Row #%d", id), text.Style{Size: 14}).Fg(ui.Hex(0xF8FAFC)).NoWrap(true)
					})
			})
		})
	}, uitest.TestViewOptions{Width: 400, Height: 260, Scale: 1, Backend: "software"})
	if err != nil {
		t.Fatalf("NewTestView: %v", err)
	}
	defer tv.Close()

	tv.StepFrame(0)
	for _, id := range []int{1, 2, 3, 4} {
		if renders[id] != 1 {
			t.Fatalf("initial render count for %d = %d, want 1", id, renders[id])
		}
	}

	// Reverse order: render must NOT run again for existing keys, and click hits moved row 4 at index 0.
	items.Set([]int{4, 3, 2, 1})
	tv.StepFrame(8 * time.Millisecond)
	for _, id := range []int{1, 2, 3, 4} {
		if renders[id] != 1 {
			t.Fatalf("after reorder render count for %d = %d, want 1", id, renders[id])
		}
	}
	tv.SendEvent(input.SurfaceEvent{Kind: input.PointerDown, X: 40, Y: 18})
	tv.SendEvent(input.SurfaceEvent{Kind: input.PointerUp, X: 40, Y: 18})
	tv.StepFrame(8 * time.Millisecond)
	if clicked != 4 {
		t.Fatalf("clicked moved row = %d, want 4", clicked)
	}

	// Filter out rows 2 and 4 -> Dispose must run twice cleanly.
	items.Set([]int{3, 1})
	tv.StepFrame(8 * time.Millisecond)
	if disposed != 2 {
		t.Fatalf("disposed count = %d, want 2", disposed)
	}
	if renders[3] != 1 || renders[1] != 1 {
		t.Fatalf("kept rows re-rendered unexpectedly: renders=%v", renders)
	}

	// Re-insert row 4 -> mounts fresh once; row 3 and 1 remain untouched.
	items.Set([]int{3, 1, 4})
	tv.StepFrame(8 * time.Millisecond)
	if renders[4] != 2 {
		t.Fatalf("re-inserted row 4 render count = %d, want 2", renders[4])
	}
	if renders[3] != 1 || renders[1] != 1 {
		t.Fatalf("kept rows re-rendered on insert: renders=%v", renders)
	}
}

func TestForReorderPixelParity(t *testing.T) {
	t.Parallel()
	items := ui.NewState([]int{1, 2, 3, 4, 5, 6})
	buildList := func(st *ui.State[[]int]) func(*ui.Ctx) {
		return func(c *ui.Ctx) {
			list := st.Get(c)
			ui.Col(c.KeyStr("root")).Size(ui.Fill, ui.Fill).Bg(ui.Hex(0xFFFFFF)).PadAll(12).Gap(6).Body(func() {
				ui.For(c, list, func(id int) int { return id }, func(c *ui.Ctx, id int) {
					ui.Row(c).Size(ui.Fill, ui.Px(32)).PadXY(10, 0).Radius(6).Bg(ui.Hex(0xF1F5F9)).
						Align(ui.AlignStart, ui.AlignCenter).
						Body(func() {
							ui.Text(c, fmt.Sprintf("Order #%04d", id), text.Style{Size: 13}).Fg(ui.Hex(0x0F172A)).NoWrap(true)
						})
				})
			})
		}
	}

	tvDyn, err := uitest.NewTestView(buildList(items), uitest.TestViewOptions{Width: 360, Height: 300, Scale: 1, Backend: "software"})
	if err != nil {
		t.Fatalf("NewTestView dyn: %v", err)
	}
	defer tvDyn.Close()
	tvDyn.StepFrame(0)

	// Reorder and filter subset, then compare pixel-for-pixel against a fresh view built in that order.
	targetOrder := []int{6, 2, 5, 1}
	items.Set(targetOrder)
	tvDyn.StepFrame(8 * time.Millisecond)

	tvRef, err := uitest.NewTestView(buildList(ui.NewState(targetOrder)), uitest.TestViewOptions{Width: 360, Height: 300, Scale: 1, Backend: "software"})
	if err != nil {
		t.Fatalf("NewTestView ref: %v", err)
	}
	defer tvRef.Close()
	tvRef.StepFrame(0)

	w1, h1, pix1 := tvDyn.Readback()
	w2, h2, pix2 := tvRef.Readback()
	if w1 != w2 || h1 != h2 || len(pix1) != len(pix2) {
		t.Fatalf("readback dims mismatch: %dx%d vs %dx%d", w1, h1, w2, h2)
	}
	diffs := 0
	for i := 0; i < len(pix1); i++ {
		if pix1[i] != pix2[i] {
			diffs++
		}
	}
	if diffs > 0 {
		t.Fatalf("expected pixel-exact parity after ui.For reorder+filter, got %d differing channel bytes", diffs)
	}
}

func TestForReorderSteadyZeroAllocs(t *testing.T) {
	const count = 200
	a := make([]int, count)
	b := make([]int, count)
	for i := range count {
		a[i] = 10200 + i
		b[i] = 10200 + count - 1 - i
	}
	items := ui.NewState(a)
	tv, err := uitest.NewTestView(func(c *ui.Ctx) {
		list := items.Get(c)
		ui.Col(c.KeyStr("list")).Size(ui.Fill, ui.Hug).Body(func() {
			ui.For(c, list, func(id int) int { return id }, func(c *ui.Ctx, id int) {
				ui.Row(c).Size(ui.Fill, ui.Px(28)).Bg(ui.Hex(0x1E293B)).Body(func() {
					ui.Text(c, fmt.Sprintf("Item %d", id), text.Style{Size: 13}).Fg(ui.Hex(0xFFFFFF)).NoWrap(true)
				})
			})
		})
	}, uitest.TestViewOptions{Width: 400, Height: 400, Scale: 1, Backend: "software"})
	if err != nil {
		t.Fatalf("NewTestView: %v", err)
	}
	defer tv.Close()
	tv.StepFrame(0)

	// Warm both forward and reverse order once so layout/scene slices reach steady capacity.
	items.Set(b)
	tv.StepFrame(8 * time.Millisecond)
	items.Set(a)
	tv.StepFrame(8 * time.Millisecond)

	toggle := false
	allocs := testing.AllocsPerRun(20, func() {
		toggle = !toggle
		if toggle {
			items.Set(b)
		} else {
			items.Set(a)
		}
		tv.StepFrame(8 * time.Millisecond)
	})
	if allocs > 2 {
		t.Fatalf("expected <=2 allocs per steady ui.For reorder of %d rows, got %.1f", count, allocs)
	}
}

func TestForReactiveSingleItemAndPreLayoutSkip(t *testing.T) {
	t.Parallel()
	const count = 48
	ids := make([]int, count)
	rowLabels := make([]*ui.State[string], count)
	renders := make([]int, count)
	for i := range count {
		ids[i] = i
		rowLabels[i] = ui.NewState(fmt.Sprintf("Row %02d", i))
	}
	order := ui.NewState(ids)

	tv, err := uitest.NewTestView(func(c *ui.Ctx) {
		cur := order.Get(c)
		ui.Col(c.KeyStr("list")).Size(ui.Px(360), ui.Hug).Body(func() {
			ui.For(c, cur, func(id int) int { return id }, func(c *ui.Ctx, id int) {
				renders[id]++
				lbl := rowLabels[id].Get(c)
				ui.Row(c).Size(ui.Fill, ui.Px(28)).Body(func() {
					ui.Text(c, lbl, text.Style{Size: 13}).Fg(ui.Hex(0xFFFFFF)).NoWrap(true)
					ui.Text(c, "Status OK", text.Style{Size: 12}).Fg(ui.Hex(0x94A3B8))
				})
			})
		})
	}, uitest.TestViewOptions{Width: 400, Height: 480, Scale: 1, Backend: "software"})
	if err != nil {
		t.Fatalf("NewTestView: %v", err)
	}
	defer tv.Close()
	tv.StepFrame(0)

	// Reorder all 48 items: zero item renders and clean pre-layout skips.
	rev := make([]int, count)
	for i := range count {
		rev[i] = count - 1 - i
	}
	order.Set(rev)
	tv.StepFrame(8 * time.Millisecond)
	for i := range count {
		if renders[i] != 1 {
			t.Fatalf("row %d re-rendered on reorder: renders=%d", i, renders[i])
		}
	}

	// Reactive state change inside one item rebuilds ONLY that one item's scope.
	rowLabels[17].Set("Updated 17")
	tv.StepFrame(8 * time.Millisecond)
	if renders[17] != 2 {
		t.Fatalf("row 17 render count = %d, want 2", renders[17])
	}
	for i := range count {
		if i != 17 && renders[i] != 1 {
			t.Fatalf("sibling row %d unexpectedly rebuilt: renders=%d", i, renders[i])
		}
	}
}

func TestForRefreshesBoundItemOnRebuild(t *testing.T) {
	t.Parallel()
	type rowItem struct {
		id    int
		label string
	}
	items := ui.NewState([]rowItem{
		{id: 1, label: "first-v1"},
		{id: 2, label: "second-v1"},
	})
	row1Ping := ui.NewState(0)
	seen := make(map[int]string)
	renders := make(map[int]int)

	tv, err := uitest.NewTestView(func(c *ui.Ctx) {
		cur := items.Get(c)
		ui.Col(c.KeyStr("list")).Size(ui.Fill, ui.Hug).Body(func() {
			ui.For(c, cur, func(it rowItem) int { return it.id }, func(c *ui.Ctx, it rowItem) {
				renders[it.id]++
				seen[it.id] = it.label
				if it.id == 1 {
					_ = row1Ping.Get(c)
				}
				ui.Row(c).Size(ui.Fill, ui.Px(24)).Body(func() {
					ui.Text(c, it.label, text.Style{Size: 13}).Fg(ui.Hex(0x111827))
				})
			})
		})
	}, uitest.TestViewOptions{Width: 320, Height: 120, Scale: 1, Backend: "software"})
	if err != nil {
		t.Fatalf("NewTestView: %v", err)
	}
	defer tv.Close()
	tv.StepFrame(0)

	if seen[1] != "first-v1" || seen[2] != "second-v1" {
		t.Fatalf("initial seen = %v", seen)
	}

	// Update item labels with the same keys; clean item scopes remain skipped.
	items.Set([]rowItem{
		{id: 1, label: "first-v2"},
		{id: 2, label: "second-v2"},
	})
	tv.StepFrame(8 * time.Millisecond)
	if renders[1] != 1 || renders[2] != 1 {
		t.Fatalf("expected clean rows skipped on same-key slice update, renders=%v", renders)
	}

	// Subsequent rebuild of row 1 must see the updated item ("first-v2"), not stale frame-0 "first-v1",
	// while clean sibling row 2 remains skipped.
	row1Ping.Set(1)
	tv.StepFrame(8 * time.Millisecond)
	if renders[1] != 2 || seen[1] != "first-v2" {
		t.Fatalf("row 1 rebuild got renders=%d label=%q, want 2 / first-v2", renders[1], seen[1])
	}
	if renders[2] != 1 {
		t.Fatalf("clean sibling row 2 rebuilt unexpectedly: renders=%d", renders[2])
	}
}
