package platform

import (
	"reflect"
	"slices"
	"testing"
)

func TestAccessDeltaApply(t *testing.T) {
	initial := (&AccessDelta{
		Upserts: []AccessNode{
			{ID: 1, ParentID: 0, Role: RoleGroup, Label: "Root"},
			{ID: 2, ParentID: 1, Role: RoleButton, Label: "Save"},
			{ID: 3, ParentID: 1, Role: RoleButton, Label: "Cancel"},
		},
		SetFocus: true,
		Focus:    2,
	}).Apply(nil)

	if len(initial.Nodes) != 3 || initial.Nodes[0].Parent != -1 || initial.Nodes[1].Parent != 0 || initial.Nodes[2].Parent != 0 || initial.Focus != 2 {
		t.Fatalf("unexpected initial tree: %+v", initial)
	}

	// Update label on node 2 and insert node 4 under node 2.
	updated := (&AccessDelta{
		Upserts: []AccessNode{
			{ID: 4, ParentID: 2, Role: RoleText, Label: "Badge"},
			{ID: 2, ParentID: 1, Role: RoleButton, Label: "Saved"},
		},
		Announcements: []string{"Saved"},
	}).Apply(initial)

	if len(updated.Nodes) != 4 || updated.Nodes[1].Label != "Saved" || updated.Nodes[3].Parent != 1 || updated.Focus != 2 {
		t.Fatalf("unexpected updated tree: %+v", updated)
	}
	if !slices.Equal(updated.Announcements, []string{"Saved"}) {
		t.Fatalf("unexpected announcements: %v", updated.Announcements)
	}

	// Removing node 2 cascades to descendant node 4 and clears stale focus.
	pruned := (&AccessDelta{
		Removes: []uint64{2},
	}).Apply(updated)

	if len(pruned.Nodes) != 2 || pruned.Nodes[0].ID != 1 || pruned.Nodes[1].ID != 3 || pruned.Focus != 0 {
		t.Fatalf("unexpected pruned tree: %+v", pruned)
	}
}

func TestAccessDeltaApplyBreaksCycles(t *testing.T) {
	cyclic := (&AccessDelta{
		Upserts: []AccessNode{
			{ID: 1, ParentID: 2, Role: RoleGroup, Label: "A"},
			{ID: 2, ParentID: 1, Role: RoleGroup, Label: "B"},
			{ID: 3, ParentID: 0, Role: RoleButton, Label: "OK"},
		},
	}).Apply(nil)
	if len(cyclic.Nodes) != 3 {
		t.Fatalf("cyclic Apply returned %d nodes, want 3", len(cyclic.Nodes))
	}
}

func TestAccessDeltaOrdersAndTestIDActions(t *testing.T) {
	base := (&AccessDelta{
		Upserts: []AccessNode{
			{ID: 1, ParentID: 0, Role: RoleList, Label: "List"},
			{ID: 2, ParentID: 1, Role: RoleListItem, Label: "First", TestID: "item-1", Actions: ActionPress | ActionShowMenu},
			{ID: 3, ParentID: 1, Role: RoleListItem, Label: "Second", TestID: "item-2"},
			{ID: 4, ParentID: 1, Role: RoleListItem, Label: "Third", TestID: "item-3"},
		},
	}).Apply(nil)

	reordered := (&AccessDelta{
		Orders: []AccessChildOrder{
			{ParentID: 1, Children: []uint64{4, 2}},
		},
	}).Apply(base)

	var ids []uint64
	for _, n := range reordered.Nodes {
		ids = append(ids, n.ID)
	}
	want := []uint64{1, 4, 2, 3}
	if !slices.Equal(ids, want) {
		t.Fatalf("reordered node IDs = %v, want %v", ids, want)
	}
	if reordered.Nodes[2].TestID != "item-1" || reordered.Nodes[2].Actions&(ActionPress|ActionShowMenu) != (ActionPress|ActionShowMenu) {
		t.Fatalf("expected TestID and widened AccessActions preserved, got %+v", reordered.Nodes[2])
	}
}

type testEmbeddedView struct{ tag int }

func (*testEmbeddedView) Focus()        {}
func (*testEmbeddedView) TabInto(bool)  {}
func (*testEmbeddedView) Close()        {}

func TestAccessNodeEqualExhaustive(t *testing.T) {
	evA := &testEmbeddedView{tag: 1}
	evB := &testEmbeddedView{tag: 2}
	base := AccessNode{
		Bounds:          RectF{X: 1, Y: 2, W: 30, H: 40},
		Min:             0,
		Max:             100,
		Now:             25,
		Step:            5,
		ID:              10,
		ParentID:        1,
		Parent:          0,
		Label:           "L",
		Value:           "V",
		Placeholder:     "P",
		Description:     "D",
		TestID:          "T",
		KeyShortcuts:    "K",
		RoleDescription: "RD",
		Controls:        []uint64{2},
		DescribedBy:     []uint64{3},
		ErrorMessage:    []uint64{4},
		View:            evA,
		TextRuns:        []AccessTextRun{{Family: "Mono", Start: 0, End: 1, Weight: 700}},
		LineBoxes:       []AccessLineBox{{Line: 0, Count: 1, Bounds: RectF{W: 10, H: 12}}},
		SelStart:        1,
		SelEnd:          2,
		Level:           1,
		PosInSet:        1,
		SetSize:         3,
		RowCount:        4,
		ColCount:        5,
		RowIndex:        2,
		ColIndex:        3,
		RowSpan:         1,
		ColSpan:         1,
		States:          AccessFocusable,
		Role:            RoleCell,
		Current:         CurrentPage,
		AutoComplete:    AutoCompleteList,
		Actions:         ActionPress,
		HasPopup:        PopupMenu,
	}
	clone := base
	clone.Controls = slices.Clone(base.Controls)
	clone.DescribedBy = slices.Clone(base.DescribedBy)
	clone.ErrorMessage = slices.Clone(base.ErrorMessage)
	clone.TextRuns = slices.Clone(base.TextRuns)
	clone.LineBoxes = slices.Clone(base.LineBoxes)
	if !base.Equal(clone) {
		t.Fatal("cloned identical AccessNode should be Equal")
	}

	// Mutate every exported field via reflect and assert Equal returns false for every single field.
	rt := reflect.TypeFor[AccessNode]()
	for i := range rt.NumField() {
		f := rt.Field(i)
		m := clone
		fv := reflect.ValueOf(&m).Elem().Field(i)
		switch f.Name {
		case "Bounds":
			m.Bounds.X = 999
		case "View":
			m.View = evB
		case "Controls":
			m.Controls = []uint64{99}
		case "DescribedBy":
			m.DescribedBy = []uint64{99}
		case "ErrorMessage":
			m.ErrorMessage = []uint64{99}
		case "TextRuns":
			m.TextRuns = []AccessTextRun{{Family: "Sans", Start: 0, End: 1}}
		case "LineBoxes":
			m.LineBoxes = []AccessLineBox{{Line: 9, Count: 2}}
		default:
			switch fv.Kind() {
			case reflect.Float64:
				fv.SetFloat(fv.Float() + 1)
			case reflect.Uint64:
				fv.SetUint(fv.Uint() + 1)
			case reflect.Uint8, reflect.Uint32:
				fv.SetUint(fv.Uint() ^ 1)
			case reflect.Int:
				fv.SetInt(fv.Int() + 1)
			case reflect.String:
				fv.SetString(fv.String() + "!")
			default:
				t.Fatalf("unhandled field kind in test for %s: %v", f.Name, fv.Kind())
			}
		}
		if base.Equal(m) {
			t.Fatalf("AccessNode.Equal failed to detect change in field %s", f.Name)
		}
	}
}

func TestAccessDeltaTopLevelReorder(t *testing.T) {
	base := (&AccessDelta{
		Upserts: []AccessNode{
			{ID: 1, ParentID: 0, Role: RoleGroup, Label: "First"},
			{ID: 2, ParentID: 0, Role: RoleGroup, Label: "Second"},
			{ID: 3, ParentID: 0, Role: RoleGroup, Label: "Third"},
			{ID: 4, ParentID: 2, Role: RoleButton, Label: "SecondChild"},
		},
	}).Apply(nil)

	reordered := (&AccessDelta{
		Orders: []AccessChildOrder{
			{ParentID: 0, Children: []uint64{3, 1}},
		},
	}).Apply(base)

	var ids []uint64
	for _, n := range reordered.Nodes {
		ids = append(ids, n.ID)
	}
	want := []uint64{3, 1, 2, 4}
	if !slices.Equal(ids, want) {
		t.Fatalf("top-level reordered node IDs = %v, want %v", ids, want)
	}
}
