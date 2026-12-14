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

type treeAnyFieldItem struct {
	ID   string
	Meta any
}

func TestTreeStateRejectsInterfaceFieldWithoutKey(t *testing.T) {
	t.Parallel()
	panicked := false
	func() {
		defer func() {
			if recover() != nil {
				panicked = true
			}
		}()
		ts := collection.NewTreeState[treeAnyFieldItem](focus.SelectionSingle)
		ts.Expand(treeAnyFieldItem{ID: "root", Meta: []int{1}})
	}()
	if !panicked {
		t.Fatal("expected TreeState without ItemKey to reject struct containing interface field")
	}

	ts := collection.NewTreeState[treeAnyFieldItem](focus.SelectionSingle)
	ts.SetItemKey(func(it treeAnyFieldItem) string { return it.ID })
	root := treeAnyFieldItem{ID: "root", Meta: []int{1}}
	ts.Expand(root)
	if !ts.IsExpanded(root) {
		t.Fatal("expected keyed TreeState to expand struct holding slice in interface field")
	}
}

// Combobox Up/Down/Enter must stop propagation before reaching TextInput's Input.OnKeyDown.
func TestComboboxKeysDoNotLeakIntoTextInput(t *testing.T) {
	t.Parallel()
	items := []string{"Alpha", "Beta", "Gamma"}
	val := ui.NewState("")
	query := ui.NewState("Al")
	var caretPos int
	var inputKey ui.NodeKey

	tv, err := uitest.NewTestView(func(c *ui.Ctx) {
		collection.Combobox(c, val, query, items,
			func(c *ui.Ctx, h ui.Handle, it string, _ collection.ComboboxItemState) {
				h.Size(ui.Px(140), ui.Px(24)).Body(func() {
					ui.Text(c, it, text.Style{Size: 13})
				})
			},
			collection.ComboboxOpts[string]{
				OpenOnFocus: true,
				Style:       text.Style{Size: 13},
				RenderInput: func(c *ui.Ctx, p collection.ComboboxInputParts) {
					inputKey = p.Handle.Key()
					caretPos = p.RuneSelection[0]
					ui.Text(c, p.DisplayText, text.Style{Size: 13})
				},
			},
		)
	}, uitest.TestViewOptions{Width: 260, Height: 200, Scale: 1, Backend: "software"})
	if err != nil {
		t.Fatalf("NewTestView: %v", err)
	}
	defer tv.Close()
	tv.StepFrame(0)

	tv.View().Focus(inputKey)
	tv.StepFrame(16 * time.Millisecond)
	// Put caret at start (index 0) via Home, then press Down: Combobox handles Down and stops propagation,
	// so TextInput's KeyDown (which moves caret to End=2) must NOT run.
	tv.SendEvent(uitest.Event{Kind: uitest.KeyPressed, Key: input.KeyHome})
	tv.StepFrame(16 * time.Millisecond)
	if caretPos != 0 {
		t.Fatalf("caret after Home = %d, want 0", caretPos)
	}
	tv.SendEvent(uitest.Event{Kind: uitest.KeyPressed, Key: input.KeyDown})
	tv.StepFrame(16 * time.Millisecond)
	if caretPos != 0 {
		t.Fatalf("Combobox Down key leaked into TextInput and moved caret to %d, want 0", caretPos)
	}
}

func TestTableKeyboardResizeAndVirtualizedGrid2DNavigation(t *testing.T) {
	t.Parallel()
	cols := []collection.TableColumn{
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
			func(c *ui.Ctx, p collection.TableHeaderCellParts) {
				p.Handle.Size(ui.Px(p.Width-6), ui.Px(24))
				p.ResizeHandle.TestID("resize-" + p.Column.ID)
			},
			func(c *ui.Ctx, p collection.TableCellParts[string]) {
				h, row, rowIdx, colIdx := p.Handle, p.Row, p.RowIndex, p.ColIndex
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
	if fk, _ := tv.View().FocusedKey(); fk != spl.Key {
		t.Fatalf("focus mismatch: fk=%v spl=%+v", fk, spl)
	}
	tv.PressKey(input.KeyRight)
	if tblState.ColWidths()[0] != 110 {
		t.Fatalf("expected width 110 after Right, got %v", tblState.ColWidths()[0])
	}
	tv.PressKey(input.KeyLeft, input.ModShift)
	if tblState.ColWidths()[0] != 85 {
		t.Fatalf("expected width 85 after Shift+Left, got %v", tblState.ColWidths()[0])
	}
	if len(resizeEvents) != 2 || len(resizeEnds) != 2 {
		t.Fatalf("expected OnResize/OnResizeEnd counts 2/2, got %d/%d", len(resizeEvents), len(resizeEnds))
	}

	// Virtualized GridMode 2D arrow navigation across scrolled rows.
	c00 := tv.MustFindByTestID(t, "cell-0-0")
	tv.Focus(c00.Key)
	tv.PressKey(input.KeyRight)
	c01 := tv.MustFindByTestID(t, "cell-0-1")
	if fk, _ := tv.View().FocusedKey(); fk != c01.Key {
		t.Fatalf("after Right in virtual grid focused=%v want (0,1)=%v", fk, c01.Key)
	}
	for range 8 {
		tv.PressKey(input.KeyDown)
	}
	c81 := tv.MustFindByTestID(t, "cell-8-1")
	if fk, _ := tv.View().FocusedKey(); fk != c81.Key {
		t.Fatalf("expected focused cell (8,1)=%v after scrolling down in virtual grid, got %v", c81.Key, fk)
	}
}
