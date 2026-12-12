package focus_test

import (
	"testing"

	"github.com/ekesti/etch/kit/focus"
)

type wave1AnyFieldItem struct {
	ID   string
	Meta any
}

func TestWave1SelectionModelRejectsInterfaceFieldWithoutKey(t *testing.T) {
	t.Parallel()
	// Without a key function, selecting an item whose struct contains an interface
	// field must fail with SelectionModel's descriptive panic, not Go's map hash panic.
	panicked := false
	func() {
		defer func() {
			if recover() != nil {
				panicked = true
			}
		}()
		m := focus.NewSelectionModel[wave1AnyFieldItem](focus.SelectionSingle)
		m.Select(wave1AnyFieldItem{ID: "a", Meta: []int{1, 2}})
	}()
	if !panicked {
		t.Fatal("expected SelectionModel without key to reject struct containing interface field")
	}

	// With a key function, structs holding slices/maps in interface fields work cleanly.
	km := focus.NewKeyedSelectionModel(focus.SelectionMultiple, func(it wave1AnyFieldItem) string {
		return it.ID
	})
	a := wave1AnyFieldItem{ID: "a", Meta: []int{1, 2}}
	b := wave1AnyFieldItem{ID: "b", Meta: map[string]int{"k": 1}}
	km.Select(a)
	km.Toggle(b)
	if !km.IsSelected(a) || !km.IsSelected(b) || km.Count() != 2 {
		t.Fatalf("keyed SelectionModel failed for uncomparable interface payloads: count=%d", km.Count())
	}
}
