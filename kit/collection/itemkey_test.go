package collection_test

import (
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/ekesti/etch/gfx/text"
	"github.com/ekesti/etch/kit/collection"
	"github.com/ekesti/etch/kit/focus"
	"github.com/ekesti/etch/sys/input"
	"github.com/ekesti/etch/ui"
	"github.com/ekesti/etch/ui/uitest"
)

// issue is deliberately non-comparable (it holds a slice).
type issue struct {
	ID   string
	Tags []string
}

func issueKey(i issue) string { return i.ID }

func issueIDs(items []issue) []string {
	out := make([]string, len(items))
	for i, it := range items {
		out[i] = it.ID
	}
	return out
}

func newIssues(ids ...string) []issue {
	out := make([]issue, len(ids))
	for i, id := range ids {
		out[i] = issue{ID: id, Tags: []string{"t-" + id}}
	}
	return out
}

func click(tv *uitest.TestView, x, y float64, mods input.Modifiers) {
	tv.SendEvent(uitest.Event{Kind: uitest.PointerMove, X: x, Y: y})
	tv.SendEvent(uitest.Event{Kind: uitest.PointerDown, X: x, Y: y, Mods: mods, Clicks: 1})
	tv.SendEvent(uitest.Event{Kind: uitest.PointerUp, X: x, Y: y})
}

func TestListboxNonComparableItemsWithItemKey(t *testing.T) {
	t.Parallel()
	items := newIssues("a", "b", "c", "d")
	// active holds a distinct copy (different Tags backing array) of item "a".
	active := ui.NewState(issue{ID: "a", Tags: []string{"copy"}})
	multiSel := focus.NewSelectionModel[issue](focus.SelectionMultiple) // key installed by Listbox
	var selectedRows [4]bool

	tv, err := uitest.NewTestView(func(c *ui.Ctx) {
		ui.Row(c).Size(ui.Fill, ui.Fill).Gap(12).Body(func() {
			collection.Listbox(c, active, items,
				func(c *ui.Ctx, h ui.Handle, it issue, st collection.ListboxItemState) {
					h.Size(ui.Px(100), ui.Px(28)).Body(func() { ui.Text(c, it.ID, text.Style{Size: 12}) })
				},
				collection.ListboxOpts[issue]{Label: "Single", ItemKey: issueKey, ItemLabel: issueKey},
			).Size(ui.Px(110), ui.Hug)
			collection.Listbox(c, nil, items,
				func(c *ui.Ctx, h ui.Handle, it issue, st collection.ListboxItemState) {
					selectedRows[st.Index] = st.Selected
					h.Size(ui.Px(100), ui.Px(28))
				},
				collection.ListboxOpts[issue]{Label: "Multi", Selection: multiSel, ItemKey: issueKey},
			).Size(ui.Px(110), ui.Hug)
		})
	}, uitest.TestViewOptions{Width: 300, Height: 160, Scale: 1, Backend: "software"})
	if err != nil {
		t.Fatalf("NewTestView: %v", err)
	}
	defer tv.Close()
	tv.StepFrame(0)

	// Click "c" in the single listbox.
	click(tv, 40, 70, 0)
	tv.StepFrame(16 * time.Millisecond)
	if got := active.Peek().ID; got != "c" {
		t.Fatalf("active = %q, want c", got)
	}

	// Multi listbox (x >= 122): click "b", Shift+Click "d" -> [b c d] by key.
	click(tv, 160, 42, 0)
	click(tv, 160, 98, input.ModShift)
	tv.StepFrame(16 * time.Millisecond)
	if got := issueIDs(multiSel.Items()); !slices.Equal(got, []string{"b", "c", "d"}) {
		t.Fatalf("multi selection = %v, want [b c d]", got)
	}
	if !multiSel.IsSelected(issue{ID: "c"}) {
		t.Fatal("selection must match by ItemKey, not by value")
	}
	if selectedRows != [4]bool{false, true, true, true} {
		t.Fatalf("rendered Selected flags = %v", selectedRows)
	}
}

func TestListboxNonComparableWithoutItemKeyPanicsClearly(t *testing.T) {
	t.Parallel()
	defer func() {
		r := recover()
		msg, _ := r.(string)
		if !strings.Contains(msg, "ListboxOpts.ItemKey") || !strings.Contains(msg, "not comparable") {
			t.Fatalf("expected descriptive panic naming ListboxOpts.ItemKey, got %v", r)
		}
	}()
	tv, err := uitest.NewTestView(func(c *ui.Ctx) {
		collection.Listbox(c, nil, newIssues("a"), func(*ui.Ctx, ui.Handle, issue, collection.ListboxItemState) {})
	}, uitest.TestViewOptions{Width: 100, Height: 100, Scale: 1, Backend: "software"})
	if err == nil {
		defer tv.Close()
		tv.StepFrame(0)
	}
}

func TestTableRowKeySelectionSurvivesSort(t *testing.T) {
	t.Parallel()
	cols := []collection.TableColumn{{ID: "id", Label: "ID", Width: 120, Sortable: true}}
	rows := ui.NewState(newIssues("a", "b", "c", "d"))
	st := collection.NewTableState(cols, focus.SelectionMultiple)
	selectedByID := map[string]bool{}
	keyByIndex := map[int]string{}

	tv, err := uitest.NewTestView(func(c *ui.Ctx) {
		cur := rows.Get(c)
		collection.Table(c, cur, cols, st,
			func(c *ui.Ctx, p collection.TableHeaderCellParts) {
				p.Handle.Size(ui.Fill, ui.Px(24))
			},
			func(c *ui.Ctx, p collection.TableCellParts[issue]) {
				selectedByID[p.Row.ID] = p.Selected
				keyByIndex[p.RowIndex] = p.RowKey
				p.Handle.H(ui.Px(24)).Body(func() { ui.Text(c, p.Row.ID, text.Style{Size: 12}) })
			},
			collection.TableOpts[issue]{RowKey: issueKey},
		).Size(ui.Px(200), ui.Hug)
	}, uitest.TestViewOptions{Width: 240, Height: 200, Scale: 1, Backend: "software"})
	if err != nil {
		t.Fatalf("NewTestView: %v", err)
	}
	defer tv.Close()
	tv.StepFrame(0)

	// Body rows start at y=24; click row 0 ("a") and Ctrl+Click row 2 ("c").
	click(tv, 40, 36, 0)
	click(tv, 40, 84, input.ModCtrl)
	tv.StepFrame(16 * time.Millisecond)
	if got := st.Selection().Items(); !slices.Equal(got, []string{"a", "c"}) {
		t.Fatalf("selection = %v, want [a c]", got)
	}

	// Reverse the data (simulated sort): selection must follow keys.
	rev := newIssues("d", "c", "b", "a")
	rows.Set(rev)
	clear(selectedByID)
	tv.StepFrame(32 * time.Millisecond)
	if !selectedByID["a"] || !selectedByID["c"] || selectedByID["b"] || selectedByID["d"] {
		t.Fatalf("after reorder rendered selection = %v, want a+c", selectedByID)
	}
	if keyByIndex[0] != "d" || keyByIndex[3] != "a" {
		t.Fatalf("TableCellParts.RowKey mismatch: %v", keyByIndex)
	}

	// Shift+Click row 3 ("a" now) from anchor "c" (row 1) -> [c b a] in display order.
	click(tv, 40, 108, input.ModShift)
	tv.StepFrame(48 * time.Millisecond)
	if got := st.Selection().Items(); !slices.Equal(got, []string{"c", "b", "a"}) {
		t.Fatalf("shift-range after reorder = %v, want [c b a]", got)
	}
}

func TestTreeStateNonComparableItemKey(t *testing.T) {
	t.Parallel()
	root := issue{ID: "root", Tags: []string{"r"}}
	kids := newIssues("x", "y")
	st := collection.NewTreeState[issue](focus.SelectionSingle)
	var rendered []string

	tv, err := uitest.NewTestView(func(c *ui.Ctx) {
		collection.TreeView(c, []issue{root}, st,
			func(c *ui.Ctx, h ui.Handle, it issue, ns collection.TreeNodeState) {
				rendered = append(rendered, it.ID)
				h.Size(ui.Px(120), ui.Px(24))
			},
			collection.TreeOpts[issue]{
				ItemKey: issueKey,
				GetChildren: func(it issue) []issue {
					if it.ID == "root" {
						return kids
					}
					return nil
				},
			},
		)
	}, uitest.TestViewOptions{Width: 200, Height: 200, Scale: 1, Backend: "software"})
	if err != nil {
		t.Fatalf("NewTestView: %v", err)
	}
	defer tv.Close()
	tv.StepFrame(0)
	if !slices.Equal(rendered, []string{"root"}) {
		t.Fatalf("initial rows = %v", rendered)
	}

	// Expand through a different copy of root: keys, not values, identify items.
	if !st.Expand(issue{ID: "root"}) || !st.IsExpanded(root) {
		t.Fatal("Expand/IsExpanded must match by ItemKey")
	}
	rendered = rendered[:0]
	tv.StepFrame(16 * time.Millisecond)
	if !slices.Equal(rendered, []string{"root", "x", "y"}) {
		t.Fatalf("expanded rows = %v", rendered)
	}
	if got := st.ExpandedItems(); len(got) != 1 || got[0].ID != "root" {
		t.Fatalf("ExpandedItems = %v", got)
	}
	st.Selection().Select(issue{ID: "y"})
	if !st.Selection().IsSelected(kids[1]) {
		t.Fatal("tree selection must use the installed ItemKey")
	}
}

func TestNewKeyedTreeStateNonComparableInitialExpanded(t *testing.T) {
	t.Parallel()
	root := issue{ID: "root", Tags: []string{"r"}}
	kids := newIssues("x", "y")
	st := collection.NewKeyedTreeState(focus.SelectionMultiple, issueKey, root)
	if !st.IsExpanded(issue{ID: "root"}) {
		t.Fatal("NewKeyedTreeState did not record initialExpanded by key")
	}
	st.Selection().Select(issue{ID: "x", Tags: []string{"copy"}})
	if !st.Selection().IsSelected(kids[0]) {
		t.Fatal("NewKeyedTreeState did not propagate key to Selection()")
	}

	var rendered []string
	tv, err := uitest.NewTestView(func(c *ui.Ctx) {
		collection.TreeView(c, []issue{root}, st,
			func(c *ui.Ctx, h ui.Handle, it issue, ns collection.TreeNodeState) {
				rendered = append(rendered, it.ID)
				h.Size(ui.Px(120), ui.Px(24))
			},
			collection.TreeOpts[issue]{
				GetChildren: func(it issue) []issue {
					if it.ID == "root" {
						return kids
					}
					return nil
				},
			},
		)
	}, uitest.TestViewOptions{Width: 200, Height: 200, Scale: 1, Backend: "software"})
	if err != nil {
		t.Fatalf("NewTestView: %v", err)
	}
	defer tv.Close()
	tv.StepFrame(0)
	if !slices.Equal(rendered, []string{"root", "x", "y"}) {
		t.Fatalf("initial expanded rows = %v, want [root x y]", rendered)
	}
}
