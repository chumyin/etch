package collection_test

import (
	"fmt"
	"testing"
	"time"

	"github.com/ekesti/etch/gfx/text"
	"github.com/ekesti/etch/kit/collection"
	"github.com/ekesti/etch/kit/focus"
	"github.com/ekesti/etch/sys/input"
	"github.com/ekesti/etch/ui"
	"github.com/ekesti/etch/ui/uitest"
)

type tableRow struct {
	Name  string
	Score int
}

func TestTableSortResizeSelectionAndVirtualization(t *testing.T) {
	t.Parallel()
	cols := []collection.TableColumn[tableRow]{
		{ID: "name", Label: "Name", Width: 120, MinWidth: 60, MaxWidth: 220, Sortable: true, Resizable: true},
		{ID: "score", Label: "Score", Width: 80, Sortable: true},
	}
	rows := make([]tableRow, 200)
	for i := range rows {
		rows[i] = tableRow{Name: fmt.Sprintf("User %d", i), Score: i * 10}
	}

	st := collection.NewTableState(cols, focus.SelectionMultiple)
	var scroll ui.ScrollState
	var sortEvents []string
	var clickedRows []int

	tv, err := uitest.NewTestView(func(c *ui.Ctx) {
		ui.Box(c.KeyStr("root")).Size(ui.Fill, ui.Fill).Body(func() {
			collection.Table(c.KeyStr("tbl"), rows, cols, st,
				func(c *ui.Ctx, p collection.TableHeaderCellParts[tableRow]) {
					p.Handle.Size(ui.Fill, ui.Px(28)).Body(func() {
						ui.Text(c, p.Column.Label, text.Style{Size: 13})
					})
					p.ResizeHandle.Bg(ui.Hex(0xCBD5E1))
				},
				func(c *ui.Ctx, h ui.Handle, row tableRow, rowIdx int, col collection.TableColumn[tableRow], colIdx int) {
					txt := row.Name
					if colIdx == 1 {
						txt = fmt.Sprintf("%d", row.Score)
					}
					h.Align(ui.AlignStart, ui.AlignCenter).Body(func() {
						ui.Text(c, txt, text.Style{Size: 12})
					})
				},
				collection.TableOpts[tableRow]{
					Scroll:         &scroll,
					RowHeight:      28,
					ViewportHeight: 160,
					Label:          "Users",
					OnSort: func(colID string, dir collection.SortDir) {
						sortEvents = append(sortEvents, fmt.Sprintf("%s:%d", colID, dir))
					},
					OnRowClick: func(idx int, _ tableRow) { clickedRows = append(clickedRows, idx) },
				},
			).Size(ui.Fill, ui.Fill)
		})
	}, uitest.TestViewOptions{Width: 320, Height: 220, Scale: 1, Backend: "software"})
	if err != nil {
		t.Fatalf("NewTestView: %v", err)
	}
	defer tv.Close()
	tv.Harness.SetAccessibility(true)
	tv.StepFrame(0)

	// Verify RoleTable, RowCount = 201 (1 header + 200 rows), ColCount = 2, RoleColumnHeader.
	tree, _ := tv.Harness.AccessTree()
	var tblNode, nameHdr *input.AccessNode
	for i := range tree.Nodes {
		n := &tree.Nodes[i]
		if n.Role == input.RoleTable && n.Label == "Users" {
			tblNode = n
		}
		if n.Role == input.RoleColumnHeader && n.Label == "Name" {
			nameHdr = n
		}
	}
	if tblNode == nil || tblNode.RowCount != 201 || tblNode.ColCount != 2 {
		t.Fatalf("unexpected RoleTable AccessNode: %+v", tblNode)
	}
	if nameHdr == nil || nameHdr.ColIndex != 1 {
		t.Fatalf("unexpected Name RoleColumnHeader: %+v", nameHdr)
	}

	// Click Name header twice: SortAsc -> SortDesc, verify ARIA sort states.
	tv.SendEvent(input.SurfaceEvent{Kind: input.PointerMove, X: 40, Y: 14})
	tv.SendEvent(input.SurfaceEvent{Kind: input.PointerDown, X: 40, Y: 14, Clicks: 1})
	tv.SendEvent(input.SurfaceEvent{Kind: input.PointerUp, X: 40, Y: 14})
	tv.StepFrame(16 * time.Millisecond)
	if st.SortColumn.Peek() != "name" || st.SortDir.Peek() != collection.SortAsc {
		t.Fatalf("after 1st click sort=%q dir=%d", st.SortColumn.Peek(), st.SortDir.Peek())
	}
	tree, _ = tv.Harness.AccessTree()
	for _, n := range tree.Nodes {
		if n.Role == input.RoleColumnHeader && n.Label == "Name" && n.States&input.AccessSortAscending == 0 {
			t.Fatal("expected AccessSortAscending on Name header")
		}
	}

	tv.SendEvent(input.SurfaceEvent{Kind: input.PointerDown, X: 40, Y: 14, Clicks: 1})
	tv.SendEvent(input.SurfaceEvent{Kind: input.PointerUp, X: 40, Y: 14})
	tv.StepFrame(16 * time.Millisecond)
	if st.SortDir.Peek() != collection.SortDesc {
		t.Fatalf("after 2nd click sort dir=%d, want SortDesc", st.SortDir.Peek())
	}
	tree, _ = tv.Harness.AccessTree()
	for _, n := range tree.Nodes {
		if n.Role == input.RoleColumnHeader && n.Label == "Name" && n.States&input.AccessSortDescending == 0 {
			t.Fatal("expected AccessSortDescending on Name header")
		}
	}

	// Drag resize handle of column 0 (at X ~ 117, Y = 14) by +40px -> width 120 -> 160.
	tv.SendEvent(input.SurfaceEvent{Kind: input.PointerMove, X: 117, Y: 14})
	tv.SendEvent(input.SurfaceEvent{Kind: input.PointerDown, X: 117, Y: 14, Clicks: 1})
	tv.SendEvent(input.SurfaceEvent{Kind: input.PointerMove, X: 157, Y: 14})
	tv.SendEvent(input.SurfaceEvent{Kind: input.PointerUp, X: 157, Y: 14})
	tv.StepFrame(16 * time.Millisecond)
	widths := st.ColWidths.Peek()
	if widths[0] != 160 {
		t.Fatalf("after resize drag col0 width = %v, want 160", widths[0])
	}

	// Click row 0 (Y ~ 40) and Shift+Click row 2 (Y ~ 96) -> multi-selection [0,1,2].
	tv.SendEvent(input.SurfaceEvent{Kind: input.PointerMove, X: 40, Y: 40})
	tv.SendEvent(input.SurfaceEvent{Kind: input.PointerDown, X: 40, Y: 40, Clicks: 1})
	tv.SendEvent(input.SurfaceEvent{Kind: input.PointerUp, X: 40, Y: 40})
	tv.SendEvent(input.SurfaceEvent{Kind: input.PointerMove, X: 40, Y: 96})
	tv.SendEvent(input.SurfaceEvent{Kind: input.PointerDown, X: 40, Y: 96, Mods: input.ModShift, Clicks: 1})
	tv.SendEvent(input.SurfaceEvent{Kind: input.PointerUp, X: 40, Y: 96})
	tv.StepFrame(16 * time.Millisecond)
	selItems := st.Selection.Items()
	if len(selItems) != 3 || selItems[0] != 0 || selItems[2] != 2 {
		t.Fatalf("expected multi-selection [0 1 2], got %v", selItems)
	}
	if len(sortEvents) != 2 || len(clickedRows) < 2 {
		t.Fatalf("expected sortEvents=%v clickedRows=%v", sortEvents, clickedRows)
	}
}

func TestTableGridMode2DCellKeyboardNavigation(t *testing.T) {
	t.Parallel()
	cols := []collection.TableColumn[tableRow]{
		{ID: "a", Label: "A", Width: 80},
		{ID: "b", Label: "B", Width: 80},
		{ID: "c", Label: "C", Width: 80},
	}
	rows := []tableRow{
		{Name: "R0", Score: 1},
		{Name: "R1", Score: 2},
	}
	var cellKeys [2][3]ui.NodeKey

	tv, err := uitest.NewTestView(func(c *ui.Ctx) {
		ui.Box(c.KeyStr("root")).Size(ui.Fill, ui.Fill).Body(func() {
			collection.Table(c.KeyStr("grid"), rows, cols, nil,
				func(c *ui.Ctx, p collection.TableHeaderCellParts[tableRow]) {
					p.Handle.Size(ui.Fill, ui.Px(24)).Body(func() {
						ui.Text(c, p.Column.Label, text.Style{Size: 12})
					})
				},
				func(c *ui.Ctx, h ui.Handle, row tableRow, rowIdx int, col collection.TableColumn[tableRow], colIdx int) {
					cellKeys[rowIdx][colIdx] = h.Key()
					h.Size(ui.Px(col.Width), ui.Px(24)).Body(func() {
						ui.Text(c, fmt.Sprintf("%d:%d", rowIdx, colIdx), text.Style{Size: 12})
					})
				},
				collection.TableOpts[tableRow]{
					GridMode: true,
					Label:    "Data Grid",
				},
			)
		})
	}, uitest.TestViewOptions{Width: 300, Height: 160, Scale: 1, Backend: "software"})
	if err != nil {
		t.Fatalf("NewTestView: %v", err)
	}
	defer tv.Close()
	tv.Harness.SetAccessibility(true)
	tv.StepFrame(0)

	tree, _ := tv.Harness.AccessTree()
	foundGrid := false
	for _, n := range tree.Nodes {
		if n.Role == input.RoleGrid && n.Label == "Data Grid" {
			foundGrid = true
			break
		}
	}
	if !foundGrid {
		t.Fatal("expected RoleGrid AccessNode")
	}

	// Focus cell (0,0), move Right -> (0,1), Down -> (1,1), End -> (1,2), Left -> (1,1), Up -> (0,1).
	tv.View.Focus(cellKeys[0][0])
	tv.SendEvent(input.SurfaceEvent{Kind: input.KeyPressed, Key: input.KeyRight})
	if fk, _ := tv.View.FocusedKey(); fk != cellKeys[0][1] {
		t.Fatalf("after Right focused=%d, want (0,1)=%d", fk, cellKeys[0][1])
	}
	tv.SendEvent(input.SurfaceEvent{Kind: input.KeyPressed, Key: input.KeyDown})
	if fk, _ := tv.View.FocusedKey(); fk != cellKeys[1][1] {
		t.Fatalf("after Down focused=%d, want (1,1)=%d", fk, cellKeys[1][1])
	}
	tv.SendEvent(input.SurfaceEvent{Kind: input.KeyPressed, Key: input.KeyEnd})
	if fk, _ := tv.View.FocusedKey(); fk != cellKeys[1][2] {
		t.Fatalf("after End focused=%d, want (1,2)=%d", fk, cellKeys[1][2])
	}
	tv.SendEvent(input.SurfaceEvent{Kind: input.KeyPressed, Key: input.KeyLeft})
	if fk, _ := tv.View.FocusedKey(); fk != cellKeys[1][1] {
		t.Fatalf("after Left focused=%d, want (1,1)=%d", fk, cellKeys[1][1])
	}
	tv.SendEvent(input.SurfaceEvent{Kind: input.KeyPressed, Key: input.KeyUp})
	if fk, _ := tv.View.FocusedKey(); fk != cellKeys[0][1] {
		t.Fatalf("after Up focused=%d, want (0,1)=%d", fk, cellKeys[0][1])
	}
}
