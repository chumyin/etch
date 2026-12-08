package collection_test

import (
	"fmt"
	"slices"
	"testing"
	"time"

	"github.com/ekesti/etch/gfx/text"
	"github.com/ekesti/etch/kit/collection"
	"github.com/ekesti/etch/kit/focus"
	"github.com/ekesti/etch/sys/input"
	"github.com/ekesti/etch/ui"
	"github.com/ekesti/etch/ui/uitest"
)

func TestTableKeyboardResizeAndVirtualizedGrid2DNavigation(t *testing.T) {
	t.Parallel()
	cols := []collection.TableColumn[string]{
		{ID: "name", Label: "Name", Width: 100, MinWidth: 60, MaxWidth: 200, Resizable: true},
		{ID: "val", Label: "Val", Width: 100, MinWidth: 60, MaxWidth: 200},
	}
	var rows []string
	for i := range 30 {
		rows = append(rows, fmt.Sprintf("Row-%d", i))
	}
	tblState := collection.NewTableState(cols, focus.SelectionSingle)
	scroll := ui.NewScrollState()
	var resizeEvents []float32
	var resizeEnds []float32

	tv, err := uitest.NewTestView(func(c *ui.Ctx) {
		collection.Table(c, rows, cols, tblState,
			func(c *ui.Ctx, p collection.TableHeaderCellParts[string]) {
				p.Handle.Size(ui.Px(p.Width-6), ui.Px(24))
				p.ResizeHandle.TestID("resize-" + p.Column.ID)
			},
			func(c *ui.Ctx, h ui.Handle, row string, rowIdx int, _ collection.TableColumn[string], colIdx int) {
				h.TestID(fmt.Sprintf("cell-%d-%d", rowIdx, colIdx)).Size(ui.Fill, ui.Px(24)).Body(func() {
					ui.Text(c, row, text.Style{Size: 12})
				})
			},
			collection.TableOpts[string]{
				Scroll:         scroll,
				RowHeight:      24,
				ViewportHeight: 120,
				GridMode:       true,
				Label:          "VirtGrid",
				OnResize:       func(_ string, w float32) { resizeEvents = append(resizeEvents, w) },
				OnResizeEnd:    func(_ string, w float32) { resizeEnds = append(resizeEnds, w) },
			},
		).Size(ui.Px(240), ui.Px(160))
	}, uitest.TestViewOptions{Width: 260, Height: 180, Scale: 1, Backend: "software"})
	if err != nil {
		t.Fatalf("NewTestView: %v", err)
	}
	defer tv.Close()
	tv.SetAccessibility(true)
	tv.StepFrame(0)

	// Splitter accessibility role + keyboard resize (Right +10, Shift+Left -25).
	spl := tv.MustFindByTestID(t, "resize-name")
	if spl.Role != input.RoleSplitter {
		t.Fatalf("expected RoleSplitter on resize handle, got %v", spl.Role)
	}
	tv.FocusTestID(t, "resize-name")
	if fk, _ := tv.View.FocusedKey(); fk != spl.Key {
		t.Fatalf("focus mismatch: fk=%v spl=%+v", fk, spl)
	}
	tv.PressKey(input.KeyRight)
	if tblState.ColWidths.Peek()[0] != 110 {
		t.Fatalf("expected width 110 after Right, got %v", tblState.ColWidths.Peek()[0])
	}
	tv.PressKey(input.KeyLeft, input.ModShift)
	if tblState.ColWidths.Peek()[0] != 85 {
		t.Fatalf("expected width 85 after Shift+Left, got %v", tblState.ColWidths.Peek()[0])
	}
	if len(resizeEvents) != 2 || len(resizeEnds) != 2 {
		t.Fatalf("expected OnResize/OnResizeEnd counts 2/2, got %d/%d", len(resizeEvents), len(resizeEnds))
	}

	// Virtualized GridMode 2D arrow navigation across scrolled rows!
	c00 := tv.MustFindByTestID(t, "cell-0-0")
	tv.Focus(c00.Key)
	tv.PressKey(input.KeyRight)
	c01 := tv.MustFindByTestID(t, "cell-0-1")
	if fk, _ := tv.View.FocusedKey(); fk != c01.Key {
		t.Fatalf("after Right in virtual grid focused=%v want (0,1)=%v", fk, c01.Key)
	}
	for range 8 {
		tv.PressKey(input.KeyDown)
	}
	c81 := tv.MustFindByTestID(t, "cell-8-1")
	if fk, _ := tv.View.FocusedKey(); fk != c81.Key {
		t.Fatalf("expected focused cell (8,1)=%v after scrolling down in virtual grid, got %v", c81.Key, fk)
	}
}

