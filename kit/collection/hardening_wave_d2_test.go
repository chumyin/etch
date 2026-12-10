package collection

import (
	"fmt"
	"testing"
	"time"

	"github.com/ekesti/etch/kit/focus"
	"github.com/ekesti/etch/sys/input"
	"github.com/ekesti/etch/ui"
	"github.com/ekesti/etch/ui/uitest"
)

func TestWaveD2_VirtualizedMountedRefsBoundedAndHomeEndFocusRestore(t *testing.T) {
	t.Parallel()
	items := make([]string, 10000)
	for i := range items {
		items[i] = fmt.Sprintf("Item %05d", i)
	}
	scroll := ui.NewScrollState()
	active := ui.NewState("")
	sel := focus.NewSelectionModel[string](focus.SelectionSingle)
	mounted := make(map[int]*ui.Ref)

	tv, err := uitest.NewTestView(func(c *ui.Ctx) {
		ui.Col(c).Size(ui.Px(260), ui.Px(200)).Body(func() {
			Listbox(c, active, items, func(c *ui.Ctx, h ui.Handle, item string, st ListboxItemState[string]) {
				r := ui.UseRef(c)
				trackMountedRef(c, mounted, st.Index, r)
				h.Size(ui.Fill, ui.Px(20)).Body(func() {
					ui.Box(c).Ref(r).Fill()
				})
			}, ListboxOpts[string]{
				Scroll:         scroll,
				ItemHeight:     20,
				ViewportHeight: 200,
				Selection:      sel,
			}).Fill()
		})
	}, uitest.TestViewOptions{Width: 260, Height: 200, Scale: 1, Backend: "software"})
	if err != nil {
		t.Fatalf("NewTestView: %v", err)
	}
	defer tv.Close()
	tv.StepFrame(0)

	// Scroll across large range and verify mounted map stays bounded via unmount eviction.
	scroll.ScrollTo(0, 50000)
	tv.StepFrame(16 * time.Millisecond)
	tv.StepFrame(16 * time.Millisecond)
	scroll.ScrollTo(0, 120000)
	tv.StepFrame(16 * time.Millisecond)
	tv.StepFrame(16 * time.Millisecond)
	if len(mounted) == 0 || len(mounted) > 40 {
		t.Fatalf("expected unmount cleanup to keep mountedRefs bounded to visible+overscan window (~34 of 10000), got len=%d", len(mounted))
	}

	// Scroll back to top, click Item 0, press End -> Enter -> selects Item 09999 (proves focus restoration).
	scroll.ScrollTo(0, 0)
	tv.StepFrame(16 * time.Millisecond)
	tv.StepFrame(16 * time.Millisecond)
	tv.ClickAt(20, 10)
	if !sel.IsSelected("Item 00000") {
		_, oy0 := scroll.Offset()
		b0, ok0 := mounted[0].Bounds()
		t.Fatalf("expected click on Item 00000 to select it, selected=%v offsetY=%v mounted=%d ok0=%v bounds0=%+v", sel.Items(), oy0, len(mounted), ok0, b0)
	}
	tv.PressKey(input.KeyEnd)
	tv.StepFrame(16 * time.Millisecond)
	tv.PressKey(input.KeyEnter)
	tv.StepFrame(16 * time.Millisecond)
	if !sel.IsSelected("Item 09999") {
		t.Fatalf("expected End->Enter to select Item 09999 via restored focus, selected=%v", sel.Items())
	}
	tv.PressKey(input.KeyHome)
	tv.StepFrame(16 * time.Millisecond)
	tv.PressKey(input.KeyEnter)
	tv.StepFrame(16 * time.Millisecond)
	_, offsetY := scroll.Offset()
	if !sel.IsSelected("Item 00000") || offsetY != 0 {
		t.Fatalf("expected Home->Enter to select Item 00000 at top, selected=%v offsetY=%v", sel.Items(), offsetY)
	}
}

func TestWaveD2_TreeViewSelectionNoFlattenAndTableColResizeIsolation(t *testing.T) {
	t.Parallel()
	// 1. TreeView selection change must not re-run flattenVisibleTree (GetChildren calls stay flat).
	roots := []string{"Root"}
	children := map[string][]string{"Root": {"A", "B", "C"}}
	var getChildrenCalls int
	treeState := NewTreeState[string](focus.SelectionSingle, "Root")

	tvTree, err := uitest.NewTestView(func(c *ui.Ctx) {
		TreeView(c, roots, treeState, func(c *ui.Ctx, h ui.Handle, item string, _ TreeNodeState[string]) {
			h.Size(ui.Px(160), ui.Px(24))
		}, TreeOpts[string]{
			GetChildren: func(k string) []string {
				getChildrenCalls++
				return children[k]
			},
		})
	}, uitest.TestViewOptions{Width: 220, Height: 200, Scale: 1, Backend: "software"})
	if err != nil {
		t.Fatalf("NewTestView tree: %v", err)
	}
	defer tvTree.Close()
	tvTree.StepFrame(0)
	baseCalls := getChildrenCalls

	treeState.Selection.Select("B")
	tvTree.StepFrame(16 * time.Millisecond)
	treeState.Selection.Select("C")
	tvTree.StepFrame(16 * time.Millisecond)
	if getChildrenCalls != baseCalls {
		t.Fatalf("TreeView selection triggered flatten/GetChildren rebuild: %d -> %d", baseCalls, getChildrenCalls)
	}

	// 2. Table resizing column 0 must NOT rebuild untouched column 1 header or cells!
	cols := []TableColumn[int]{
		{ID: "c0", Label: "C0", Width: 100, Resizable: true},
		{ID: "c1", Label: "C1", Width: 120, Resizable: true},
	}
	rows := []int{1, 2, 3}
	tblState := NewTableState(cols, focus.SelectionSingle)
	var c0HdrBuilds, c1HdrBuilds, c1CellBuilds int

	tvTbl, err := uitest.NewTestView(func(c *ui.Ctx) {
		Table(c, rows, cols, tblState,
			func(c *ui.Ctx, p TableHeaderCellParts[int]) {
				if p.ColIndex == 0 {
					c0HdrBuilds++
				} else {
					c1HdrBuilds++
				}
				p.Handle.Body(func() {
					ui.Box(c).Size(ui.Px(p.Width-6), ui.Px(24))
					p.ResizeHandle.Size(ui.Px(6), ui.Px(24))
				})
			},
			func(c *ui.Ctx, h ui.Handle, row int, rowIdx int, col TableColumn[int], colIdx int) {
				if colIdx == 1 {
					c1CellBuilds++
				}
				h.Size(ui.Fill, ui.Px(24))
			},
		)
	}, uitest.TestViewOptions{Width: 300, Height: 200, Scale: 1, Backend: "software"})
	if err != nil {
		t.Fatalf("NewTestView table: %v", err)
	}
	defer tvTbl.Close()
	tvTbl.StepFrame(0)

	baseC0Hdr := c0HdrBuilds
	baseC1Hdr := c1HdrBuilds
	baseC1Cells := c1CellBuilds

	// Drag column 0's resize handle (x=97, y=12) right by +40px.
	tvTbl.SendEvent(input.SurfaceEvent{Kind: input.PointerDown, X: 97, Y: 12, Button: 0, Clicks: 1})
	tvTbl.SendEvent(input.SurfaceEvent{Kind: input.PointerMove, X: 137, Y: 12})
	tvTbl.StepFrame(16 * time.Millisecond)
	tvTbl.SendEvent(input.SurfaceEvent{Kind: input.PointerUp, X: 137, Y: 12, Button: 0})
	tvTbl.StepFrame(16 * time.Millisecond)

	if c0HdrBuilds == baseC0Hdr {
		t.Fatal("expected column 0 header to rebuild on column 0 resize")
	}
	if c1HdrBuilds != baseC1Hdr || c1CellBuilds != baseC1Cells {
		t.Fatalf("expected column 1 untouched during column 0 resize: hdr %d->%d cells %d->%d",
			baseC1Hdr, c1HdrBuilds, baseC1Cells, c1CellBuilds)
	}
}
