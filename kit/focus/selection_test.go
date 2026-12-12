package focus_test

import (
	"slices"
	"strings"
	"testing"

	"github.com/ekesti/etch/kit/focus"
	"github.com/ekesti/etch/sys/input"
)

type tagged struct {
	ID   string
	Tags []string // makes tagged non-comparable
}

func taggedKey(t tagged) string { return t.ID }

func TestSelectionModelSelectRangeGeneric(t *testing.T) {
	t.Parallel()
	items := []string{"a", "b", "c", "d", "e"}
	sel := focus.NewSelectionModel[string](focus.SelectionMultiple)

	if !sel.SelectRange(items, "d", "b") {
		t.Fatal("SelectRange(d..b) returned false")
	}
	if got := sel.Items(); !slices.Equal(got, []string{"b", "c", "d"}) {
		t.Fatalf("SelectRange(d..b) = %v, want [b c d]", got)
	}
	// The range is anchored at from ("d"): Shift-extending to "e" yields [d e].
	sel.HandleClick(items, "e", input.ModShift, nil)
	if got := sel.Items(); !slices.Equal(got, []string{"d", "e"}) {
		t.Fatalf("Shift-extend from anchor = %v, want [d e]", got)
	}
	if sel.SelectRange(items, "a", "zz") {
		t.Fatal("SelectRange with unknown endpoint must report false")
	}
	if got := sel.Items(); !slices.Equal(got, []string{"d", "e"}) {
		t.Fatalf("failed SelectRange must not mutate selection, got %v", got)
	}
	if sel.SelectRange(nil, "a", "b") {
		t.Fatal("dense nil-ordered SelectRange is only valid for SelectionModel[int]")
	}

	single := focus.NewSelectionModel[string](focus.SelectionSingle)
	if single.SelectRange(items, "a", "c") || single.Count() != 0 {
		t.Fatal("SelectRange must be a no-op outside SelectionMultiple")
	}
}

func TestSelectionModelKeyedNonComparable(t *testing.T) {
	t.Parallel()
	items := []tagged{{ID: "x", Tags: []string{"1"}}, {ID: "y"}, {ID: "z"}}
	sel := focus.NewKeyedSelectionModel(focus.SelectionMultiple, taggedKey)

	if !sel.SelectRange(items, items[0], tagged{ID: "y", Tags: []string{"other copy"}}) {
		t.Fatal("keyed SelectRange returned false")
	}
	if !sel.IsSelected(tagged{ID: "x"}) || !sel.IsSelected(items[1]) || sel.IsSelected(items[2]) {
		t.Fatalf("keyed membership wrong: %v", sel.Items())
	}
	sel.Toggle(tagged{ID: "x"})
	if sel.Count() != 1 || sel.IsSelected(items[0]) {
		t.Fatalf("keyed Toggle failed: %v", sel.Items())
	}

	// Late key installation (as Listbox/TreeView do with ItemKey).
	late := focus.NewSelectionModel[tagged](focus.SelectionSingle)
	late.SetKey(taggedKey)
	late.Select(items[2])
	if !late.HasKey() || !late.IsSelected(tagged{ID: "z"}) {
		t.Fatal("SetKey must make the model usable for non-comparable T")
	}
}

func TestSelectionModelNonComparableWithoutKeyPanics(t *testing.T) {
	t.Parallel()
	defer func() {
		msg, _ := recover().(string)
		if !strings.Contains(msg, "not comparable") || !strings.Contains(msg, "ItemKey") {
			t.Fatalf("expected descriptive panic, got %q", msg)
		}
	}()
	focus.NewSelectionModel(focus.SelectionSingle, tagged{ID: "boom"})
}

func TestSelectionModelIsSelectedZeroAlloc(t *testing.T) {
	strSel := focus.NewSelectionModel(focus.SelectionMultiple, "alpha", "beta")
	keyed := focus.NewKeyedSelectionModel(focus.SelectionMultiple, taggedKey, tagged{ID: "k"})
	probe := tagged{ID: "k", Tags: []string{"t"}}
	type pair struct{ A, B int }
	structSel := focus.NewSelectionModel(focus.SelectionMultiple, pair{1, 2})

	allocs := testing.AllocsPerRun(100, func() {
		_ = strSel.IsSelected("beta")
		_ = strSel.IsSelected("gamma")
		_ = keyed.IsSelected(probe)
		_ = structSel.IsSelected(pair{1, 2})
	})
	if allocs != 0 {
		t.Fatalf("IsSelected allocated %.1f times per run, want 0", allocs)
	}
}
