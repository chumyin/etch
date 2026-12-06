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
		collection.Table(c.KeyStr("tbl"), rows, cols, tblState,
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

func TestVirtualListDragAndKeyboardReorderAndCommandPalette(t *testing.T) {
	t.Parallel()
	items := ui.NewState([]string{"Alpha", "Beta", "Gamma", "Delta"})
	scroll := ui.NewScrollState()
	sel := focus.NewSelectionModel[int](focus.SelectionSingle)
	paletteVal := ui.NewState("")
	paletteQuery := ui.NewState("")
	var cmdRan string

	tv, err := uitest.NewTestView(func(c *ui.Ctx) {
		listItems := items.Get(c)
		ui.Col(c).Size(ui.Fill, ui.Fill).Gap(8).Body(func() {
			collection.VirtualList(c.KeyStr("vlist"), collection.VirtualListOpts{
				Scroll:         scroll,
				ItemCount:      len(listItems),
				RowHeight:      30,
				ViewportHeight: 120,
				Selection:      sel,
				RowLabel:       func(i int) string { return listItems[i] },
				OnReorder: func(from, to int) {
					cur := slices.Clone(items.Peek())
					moved := cur[from]
					cur = append(cur[:from], cur[from+1:]...)
					cur = append(cur[:to], append([]string{moved}, cur[to:]...)...)
					items.Set(cur)
				},
				RenderRow: func(c *ui.Ctx, h ui.Handle, idx int) {
					h.TestID("vrow-" + listItems[idx]).Body(func() {
						ui.Text(c, listItems[idx], text.Style{Size: 13})
					})
				},
			}).Size(ui.Px(200), ui.Px(120))

			collection.Combobox(c.KeyStr("palette"), paletteVal, paletteQuery, []string{"Open File", "Format Document", "Toggle Sidebar"},
				func(c *ui.Ctx, h ui.Handle, item string, st collection.ComboboxItemState) {
					h.TestID("pal-" + item).Size(ui.Px(200), ui.Px(24)).Body(func() {
						ui.Text(c, item, text.Style{Size: 12})
					})
				},
				collection.ComboboxOpts[string]{
					Inline:      true,
					Placeholder: "Run command...",
					TestID:      "pal-input",
					Label:       "Command Palette",
					OnChange:    func(v string, _ bool) { cmdRan = v },
				},
			).Size(ui.Px(200), ui.Px(110))
		})
	}, uitest.TestViewOptions{Width: 300, Height: 260, Scale: 1, Backend: "software"})
	if err != nil {
		t.Fatalf("NewTestView: %v", err)
	}
	defer tv.Close()
	tv.SetAccessibility(true)
	tv.StepFrame(0)

	// Drag row 0 ("Alpha", y~15) down onto row 2 ("Gamma", y~75).
	tv.Drag(50, 15, 50, 75)
	tv.StepFrame(16 * time.Millisecond)
	if got := items.Peek(); !slices.Equal(got, []string{"Beta", "Gamma", "Alpha", "Delta"}) {
		t.Fatalf("drag reorder mismatch: got %v", got)
	}

	// Keyboard Alt+ArrowUp moves active item back up with announcement.
	tv.ClearAnnouncements()
	tv.PressKey(input.KeyUp, input.ModAlt)
	if got := items.Peek(); !slices.Equal(got, []string{"Beta", "Alpha", "Gamma", "Delta"}) {
		t.Fatalf("Alt+Up reorder mismatch: got %v", got)
	}
	if len(tv.Announcements()) == 0 {
		t.Fatal("expected A11y announcement on keyboard reorder")
	}

	// Inline Command Palette renders options without portal, stays focused while filtering, Enter commits.
	tv.MustFindByTestID(t, "pal-Format Document")
	tv.ClickTestID(t, "pal-input")
	tv.TypeText("side")
	tv.PressKey(input.KeyEnter)
	if cmdRan != "Toggle Sidebar" {
		t.Fatalf("CommandPalette OnChange = %q, want Toggle Sidebar", cmdRan)
	}
}
