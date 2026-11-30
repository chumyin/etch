package platform

import (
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
