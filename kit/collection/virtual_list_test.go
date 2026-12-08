package collection_test

import (
	"fmt"
	"testing"
	"time"

	"github.com/ekesti/etch/gfx/geom"
	"github.com/ekesti/etch/gfx/text"
	"github.com/ekesti/etch/kit/collection"
	"github.com/ekesti/etch/kit/focus"
	"github.com/ekesti/etch/sys/input"
	"github.com/ekesti/etch/ui"
	"github.com/ekesti/etch/ui/uitest"
)

func TestVirtualList1MRecyclingSelectionAndAccessProvider(t *testing.T) {
	t.Parallel()
	const count = 1_000_000
	const itemH = float32(40)
	var scroll ui.ScrollState
	ver := ui.NewState(uint64(1))
	sel := focus.NewSelectionModel[int](focus.SelectionSingle)
	renders := make(map[int]int)
	totalRenders := 0
	axQueries := 0
	var activated []int
	var listKey ui.NodeKey

	tv, err := uitest.NewTestView(func(c *ui.Ctx) {
		v := ver.Get(c)
		ui.Col(c).Size(ui.Fill, ui.Fill).Bg(ui.Hex(0xFFFFFF)).Body(func() {
			h := collection.VirtualList(c, collection.VirtualListOpts{
				Scroll:         &scroll,
				ItemCount:      count,
				RowHeight:      itemH,
				ViewportHeight: 240,
				Overscan:       2,
				Version:        v,
				Selection:      sel,
				Label:          "Million Rows",
				OnActivate: func(idx int) {
					activated = append(activated, idx)
				},
				AccessChild: func(index int) input.AccessNode {
					axQueries++
					return input.AccessNode{
						Role:  input.RoleListItem,
						Label: fmt.Sprintf("Row %d", index),
					}
				},
				RenderRow: func(c *ui.Ctx, h ui.Handle, rowIndex int) {
					renders[rowIndex]++
					totalRenders++
					bg := ui.Hex(0xF1F5F9)
					if sel.IsSelected(rowIndex) {
						bg = ui.Hex(0xBFDBFE)
					}
					h.PadXY(10, 0).Bg(bg).Align(ui.AlignStart, ui.AlignCenter).Body(func() {
						ui.Text(c, fmt.Sprintf("v%d row %d", v, rowIndex), text.Style{Size: 13}).
							Fg(ui.Hex(0x0F172A)).NoWrap()
					})
				},
			})
			listKey = h.Key()
		})
	}, uitest.TestViewOptions{Width: 400, Height: 240, Scale: 1, Backend: "software"})
	if err != nil {
		t.Fatalf("NewTestView: %v", err)
	}
	defer tv.Close()
	tv.StepFrame(0)

	// poolSize = ceil(240/40) + 2*2 + 2 = 12 slots out of 1,000,000 items.
	if totalRenders != 12 {
		t.Fatalf("initial totalRenders = %d, want 12", totalRenders)
	}
	if axQueries != 0 {
		t.Fatalf("expected 0 AccessChild queries while AT inactive, got %d", axQueries)
	}
	if ch := tv.Harness.Surface.Scene().Slab().LiveChunks(); ch >= 60 {
		t.Fatalf("expected bounded chunk count (<60), got %d", ch)
	}

	// Sub-pixel scroll within the first row window must rebuild ZERO slots.
	beforeSubpixel := totalRenders
	tv.SendEvent(input.SurfaceEvent{
		Kind: input.PointerScroll, X: 200, Y: 120, DY: 10,
		Precise: true, ScrollPhase: input.ScrollPhaseChanged, Timestamp: 16 * time.Millisecond,
	})
	tv.StepFrame(16 * time.Millisecond)
	if totalRenders != beforeSubpixel {
		t.Fatalf("sub-pixel scroll rebuilt %d slots, want 0", totalRenders-beforeSubpixel)
	}

	// Scroll past overscan so row 0 recycles to row 12: only newly exposed slots rebuild.
	rendersBefore := totalRenders
	for i := range 3 {
		tv.SendEvent(input.SurfaceEvent{
			Kind: input.PointerScroll, X: 200, Y: 120, DY: 44,
			Precise: true, ScrollPhase: input.ScrollPhaseChanged, Timestamp: time.Duration(i+2) * 16 * time.Millisecond,
		})
		tv.StepFrame(16 * time.Millisecond)
	}
	delta := totalRenders - rendersBefore
	if delta == 0 || delta > 5 {
		t.Fatalf("expected incremental slot recycling (1..5), got %d", delta)
	}

	// Keyboard navigation & activation when focused.
	scroll.ScrollTo(0, 0)
	tv.StepFrame(16 * time.Millisecond)
	tv.View.Focus(listKey)
	tv.SendEvent(input.SurfaceEvent{Kind: input.KeyPressed, Key: input.KeyDown})
	tv.StepFrame(16 * time.Millisecond)
	if !sel.IsSelected(0) {
		t.Fatalf("expected first KeyDown to select row 0, got %v", sel.Items())
	}
	tv.SendEvent(input.SurfaceEvent{Kind: input.KeyPressed, Key: input.KeyDown})
	tv.StepFrame(16 * time.Millisecond)
	if !sel.IsSelected(1) {
		t.Fatalf("expected second KeyDown to select row 1, got %v", sel.Items())
	}
	tv.SendEvent(input.SurfaceEvent{Kind: input.KeyPressed, Key: input.KeyEnter})
	if len(activated) != 1 || activated[0] != 1 {
		t.Fatalf("expected OnActivate(1), got %v", activated)
	}

	// Version bump refreshes active slots.
	beforeVer := totalRenders
	ver.Set(2)
	tv.StepFrame(16 * time.Millisecond)
	if got := totalRenders - beforeVer; got != 12 {
		t.Fatalf("version bump rebuilt %d slots, want 12", got)
	}
}

func TestVirtualListAccessProvider10KAndAccessAction(t *testing.T) {
	t.Parallel()
	const count = 10_000
	scroll := ui.NewScrollState()
	sel := focus.NewSelectionModel(focus.SelectionSingle, 0)
	axQueries := 0
	var pressed []int

	tv, err := uitest.NewTestView(func(c *ui.Ctx) {
		ui.Box(c).Size(ui.Fill, ui.Fill).Body(func() {
			collection.VirtualList(c, collection.VirtualListOpts{
				Scroll:    scroll,
				ItemCount: count,
				RowHeight: 24,
				Selection: sel,
				Label:     "Rows",
				RenderRow: func(c *ui.Ctx, h ui.Handle, rowIndex int) {
					h.Body(func() {
						ui.Text(c, fmt.Sprintf("Row %d", rowIndex), text.Style{Size: 12})
					})
				},
				AccessChild: func(rowIndex int) input.AccessNode {
					axQueries++
					return input.AccessNode{
						Role:  input.RoleListItem,
						Label: fmt.Sprintf("Row %d", rowIndex),
					}
				},
				OnActivate: func(idx int) {
					pressed = append(pressed, idx)
				},
			})
		})
	}, uitest.TestViewOptions{Width: 300, Height: 240, Scale: 1, Backend: "software"})
	if err != nil {
		t.Fatalf("NewTestView: %v", err)
	}
	defer tv.Close()
	tv.StepFrame(0)
	if axQueries != 0 {
		t.Fatalf("expected 0 AccessChild queries while AT off, got %d", axQueries)
	}

	// Enable AT and verify lazy virtual AccessProvider + AccessPress on row 5000.
	tv.Harness.SetAccessibility(true)
	tv.View.Surface().MarkScopeDirty(1)
	tv.StepFrame(16 * time.Millisecond)
	if axQueries == 0 {
		t.Fatal("expected AccessChild queries when AT enabled")
	}
	tree, _ := tv.Harness.AccessTree()
	if tree == nil {
		t.Fatal("expected AccessTree")
	}
	var row5000 *input.AccessNode
	for i := range tree.Nodes {
		if tree.Nodes[i].Label == "Row 5000" {
			row5000 = &tree.Nodes[i]
			break
		}
	}
	if row5000 == nil {
		t.Fatalf("expected virtual AccessNode 'Row 5000' in tree of len %d", len(tree.Nodes))
	}
	if row5000.PosInSet != 5001 || row5000.SetSize != count {
		t.Fatalf("row5000 PosInSet=%d SetSize=%d, want 5001/%d", row5000.PosInSet, row5000.SetSize, count)
	}
	tv.SendEvent(input.SurfaceEvent{Kind: input.AccessAction, ID: row5000.ID, Action: input.AccessPress})
	if len(pressed) != 1 || pressed[0] != 5000 {
		t.Fatalf("expected AccessPress on virtual row 5000, got %v", pressed)
	}
	tv.StepFrame(16 * time.Millisecond)
	if !sel.IsSelected(5000) {
		t.Fatalf("expected AccessPress on Row 5000 to select 5000, got %v", sel.Items())
	}
}

func TestVirtualListRenderSlotAndSteadyHoverZeroRebuild(t *testing.T) {
	t.Parallel()
	var scroll ui.ScrollState
	totalRenders := 0
	hovers := 0
	var lastTopYs []float32

	tv, err := uitest.NewTestView(func(c *ui.Ctx) {
		ui.Col(c).Size(ui.Fill, ui.Fill).Body(func() {
			collection.VirtualList(c, collection.VirtualListOpts{
				Scroll:         &scroll,
				ItemCount:      200,
				RowHeight:      32,
				ViewportHeight: 160,
				Overscan:       1,
				Render: func(c *ui.Ctx, slot *ui.Handle, rowIndex int, topY float32) {
					totalRenders++
					lastTopYs = append(lastTopYs, topY)
					*slot = slot.OnHover(func(bool) { hovers++ }).Body(func() {
						ui.Text(c, fmt.Sprintf("Item %d", rowIndex), text.Style{Size: 12})
					})
				},
			})
		})
	}, uitest.TestViewOptions{Width: 300, Height: 160, Scale: 1, Backend: "software"})
	if err != nil {
		t.Fatalf("NewTestView: %v", err)
	}
	defer tv.Close()
	tv.StepFrame(0)

	initRenders := totalRenders
	if initRenders == 0 || lastTopYs[0] != 0 || lastTopYs[1] != 32 {
		t.Fatalf("unexpected initial renders=%d topYs=%v", initRenders, lastTopYs)
	}

	// Moving pointer over visible rows fires OnHover with 0 slot rebuilds.
	for i := range 5 {
		tv.SendEvent(input.SurfaceEvent{Kind: input.PointerMove, X: 50, Y: float64(10 + i*32)})
		tv.StepFrame(16 * time.Millisecond)
	}
	if hovers == 0 {
		t.Fatal("expected hover callbacks on VirtualList slots")
	}
	if totalRenders != initRenders {
		t.Fatalf("steady hover rebuilt %d slots, want 0", totalRenders-initRenders)
	}
}

func TestVirtualGrid2DRecyclingAndAccess(t *testing.T) {
	t.Parallel()
	var scroll ui.ScrollState
	cellRenders := 0
	rendered := make(map[[2]int]geom.RectF)

	tv, err := uitest.NewTestView(func(c *ui.Ctx) {
		ui.Box(c).Size(ui.Fill, ui.Fill).Body(func() {
			collection.VirtualGrid(c, collection.VirtualGridOpts{
				Scroll:       &scroll,
				RowCount:     1000,
				ColCount:     500,
				RowHeight:    40,
				ColWidth:     80,
				RowGap:       4,
				ColGap:       8,
				OverscanRows: 1,
				OverscanCols: 1,
				ViewportW:    240,
				ViewportH:    160,
				Label:        "Huge Grid",
				RenderCell: func(c *ui.Ctx, row, col int, bounds geom.RectF) {
					cellRenders++
					rendered[[2]int{row, col}] = bounds
					ui.Box(c).Size(ui.Fill, ui.Fill).Body(func() {
						ui.Text(c, fmt.Sprintf("%d,%d", row, col), text.Style{Size: 11})
					})
				},
			})
		})
	}, uitest.TestViewOptions{Width: 240, Height: 160, Scale: 1, Backend: "software"})
	if err != nil {
		t.Fatalf("NewTestView: %v", err)
	}
	defer tv.Close()
	tv.Harness.SetAccessibility(true)
	tv.StepFrame(0)

	// Verify bounded cell pool (way less than 500,000 cells).
	if cellRenders == 0 || cellRenders > 120 {
		t.Fatalf("initial cellRenders = %d, want bounded viewport pool (1..120)", cellRenders)
	}
	b12, ok := rendered[[2]int{1, 2}]
	if !ok || b12.X != 2*(80+8) || b12.Y != 1*(40+4) || b12.W != 80 || b12.H != 40 {
		t.Fatalf("cell (1,2) bounds = %+v (ok=%v)", b12, ok)
	}

	tree, _ := tv.Harness.AccessTree()
	if tree == nil {
		t.Fatal("expected AccessTree")
	}
	foundGrid := false
	for _, n := range tree.Nodes {
		if n.Role == input.RoleGrid && n.Label == "Huge Grid" {
			foundGrid = true
			if n.RowCount != 1000 || n.ColCount != 500 {
				t.Fatalf("RoleGrid RowCount=%d ColCount=%d, want 1000x500", n.RowCount, n.ColCount)
			}
		}
	}
	if !foundGrid {
		t.Fatal("expected RoleGrid AccessNode")
	}

	// Scroll both horizontally and vertically cleanly.
	beforeScroll := cellRenders
	scroll.ScrollTo(880, 440)
	tv.StepFrame(16 * time.Millisecond)
	if cellRenders <= beforeScroll {
		t.Fatalf("expected cell recycling on ScrollTo, renders stayed %d", cellRenders)
	}
	if _, ok := rendered[[2]int{10, 10}]; !ok {
		t.Fatalf("expected cell (10,10) to render after scrolling to (880,440)")
	}
}

func TestVirtualListAccessOffscreenState(t *testing.T) {
	t.Parallel()
	var scroll ui.ScrollState
	tv, err := uitest.NewTestView(func(c *ui.Ctx) {
		ui.Box(c).Size(ui.Fill, ui.Fill).Body(func() {
			collection.VirtualList(c, collection.VirtualListOpts{
				Scroll:         &scroll,
				ItemCount:      50,
				RowHeight:      40,
				ViewportHeight: 120,
				Label:          "Items",
				RenderRow: func(c *ui.Ctx, h ui.Handle, index int) {
					h.Body(func() {
						ui.Text(c, fmt.Sprintf("Item %d", index), text.Style{Size: 12})
					})
				},
				AccessChild: func(index int) input.AccessNode {
					return input.AccessNode{
						Role:  input.RoleListItem,
						Label: fmt.Sprintf("Item %d", index),
					}
				},
			})
		})
	}, uitest.TestViewOptions{Width: 240, Height: 120, Scale: 1, Backend: "software"})
	if err != nil {
		t.Fatalf("NewTestView: %v", err)
	}
	defer tv.Close()
	tv.Harness.SetAccessibility(true)
	tv.StepFrame(0)

	findItem := func(lbl string) input.AccessNode {
		tree, _ := tv.Harness.AccessTree()
		for _, n := range tree.Nodes {
			if n.Label == lbl {
				return n
			}
		}
		t.Fatalf("missing virtual access node %q", lbl)
		return input.AccessNode{}
	}
	if n := findItem("Item 0"); n.States&input.AccessOffscreen != 0 {
		t.Fatalf("Item 0 unexpectedly offscreen: %v", n.States)
	}
	if n := findItem("Item 10"); n.States&input.AccessOffscreen == 0 {
		t.Fatalf("Item 10 expected AccessOffscreen, got %v", n.States)
	}

	scroll.ScrollTo(0, 400)
	tv.StepFrame(16 * time.Millisecond)
	if n := findItem("Item 0"); n.States&input.AccessOffscreen == 0 {
		t.Fatalf("Item 0 after scroll expected AccessOffscreen, got %v", n.States)
	}
	if n := findItem("Item 10"); n.States&input.AccessOffscreen != 0 {
		t.Fatalf("Item 10 after scroll unexpectedly offscreen: %v", n.States)
	}
}

func TestVirtualListMillionRowSelectAllAndRangeO1(t *testing.T) {
	t.Parallel()
	var scroll ui.ScrollState
	sel := focus.NewSelectionModel[int](focus.SelectionMultiple)
	var listKey ui.NodeKey

	tv, err := uitest.NewTestView(func(c *ui.Ctx) {
		ui.Box(c).Size(ui.Fill, ui.Fill).Body(func() {
			h := collection.VirtualList(c, collection.VirtualListOpts{
				Scroll:         &scroll,
				ItemCount:      1_000_000,
				RowHeight:      40,
				ViewportHeight: 160,
				Selection:      sel,
				RenderRow: func(c *ui.Ctx, h ui.Handle, index int) {
					h.Body(func() {
						ui.Text(c, fmt.Sprintf("Row %d", index), text.Style{Size: 12})
					})
				},
			})
			listKey = h.Key()
		})
	}, uitest.TestViewOptions{Width: 240, Height: 160, Scale: 1, Backend: "software"})
	if err != nil {
		t.Fatalf("NewTestView: %v", err)
	}
	defer tv.Close()
	tv.StepFrame(0)

	tv.View.Focus(listKey)
	tv.SendEvent(input.SurfaceEvent{Kind: input.KeyPressed, Key: input.KeyDown})
	tv.StepFrame(16 * time.Millisecond)
	tv.SendEvent(input.SurfaceEvent{Kind: input.KeyPressed, Key: input.KeyEnd, Mods: input.ModShift})
	tv.StepFrame(16 * time.Millisecond)
	if sel.Count() != 1_000_000 {
		t.Fatalf("Shift+End on 1M VirtualList Count = %d, want 1000000", sel.Count())
	}

	sel.Clear()
	tv.SendEvent(input.SurfaceEvent{Kind: input.KeyPressed, Key: input.KeyA, Mods: input.ModSuper})
	tv.StepFrame(16 * time.Millisecond)

	if sel.Count() != 1_000_000 {
		t.Fatalf("Cmd+A on 1M VirtualList Count = %d, want 1000000", sel.Count())
	}
	if !sel.IsSelected(0) || !sel.IsSelected(500_000) || !sel.IsSelected(999_999) {
		t.Fatalf("expected 1M range selected after Cmd+A")
	}

	sel.Toggle(500_000)
	if sel.Count() != 999_999 || sel.IsSelected(500_000) {
		t.Fatalf("after Toggle(500000): Count=%d IsSelected=%v", sel.Count(), sel.IsSelected(500_000))
	}
	sel.Clear()
	if sel.Count() != 0 {
		t.Fatalf("after Clear(): Count=%d", sel.Count())
	}
}
