package focus_test

import (
	"testing"
	"time"

	"github.com/ekesti/etch/kit/focus"
	"github.com/ekesti/etch/ui"
	"github.com/ekesti/etch/ui/uitest"
)

type useKeyedItem struct {
	ID   string
	Meta []string
}

func TestUseHelpersPersistAcrossRebuilds(t *testing.T) {
	t.Parallel()
	tick := ui.NewState(0)

	var (
		sel      *focus.SelectionModel[string]
		keyed    *focus.SelectionModel[useKeyedItem]
		roving   *focus.RovingController
		hoverGrp *focus.HoverDelayGroup

		selEmpty    *focus.SelectionModel[string]
		keyedEmpty  *focus.SelectionModel[useKeyedItem]
		rovingEmpty *focus.RovingController
		hoverEmpty  *focus.HoverDelayGroup

		builds int
	)

	tv, err := uitest.NewTestView(func(c *ui.Ctx) {
		_ = tick.Get(c)
		builds++

		s := focus.UseSelectionModel(c, focus.SelectionMultiple, "alpha")
		k := focus.UseKeyedSelectionModel(c, focus.SelectionMultiple, func(it useKeyedItem) string {
			return it.ID
		}, useKeyedItem{ID: "one", Meta: []string{"a"}})
		r := focus.UseRovingController(c, focus.RovingOpts{Orientation: focus.Horizontal}, 2)
		h := focus.UseHoverDelayGroup(c, focus.HoverDelayOpts{
			OpenDelay: 120 * time.Millisecond,
			SkipDelay: 250 * time.Millisecond,
		})

		se := focus.UseSelectionModel[string](c, focus.SelectionSingle)
		ke := focus.UseKeyedSelectionModel[useKeyedItem](c, focus.SelectionSingle, nil)
		re := focus.UseRovingController(c, focus.RovingOpts{Orientation: focus.Vertical})
		he := focus.UseHoverDelayGroup(c)

		if builds == 1 {
			sel, keyed, roving, hoverGrp = s, k, r, h
			selEmpty, keyedEmpty, rovingEmpty, hoverEmpty = se, ke, re, he
		} else {
			if s != sel {
				t.Fatalf("UseSelectionModel returned new instance across rebuild")
			}
			if k != keyed {
				t.Fatalf("UseKeyedSelectionModel returned new instance across rebuild")
			}
			if r != roving {
				t.Fatalf("UseRovingController returned new instance across rebuild")
			}
			if h != hoverGrp {
				t.Fatalf("UseHoverDelayGroup returned new instance across rebuild")
			}
			if se != selEmpty || ke != keyedEmpty || re != rovingEmpty || he != hoverEmpty {
				t.Fatalf("empty-variadic Use* helpers returned new instances across rebuild")
			}
		}
		ui.Box(c).Size(ui.Px(40), ui.Px(40))
	}, uitest.TestViewOptions{Width: 80, Height: 80, Scale: 1, Backend: "software"})
	if err != nil {
		t.Fatalf("NewTestView: %v", err)
	}
	defer tv.Close()
	tv.StepFrame(0)

	if builds != 1 {
		t.Fatalf("expected 1 initial build, got %d", builds)
	}
	if !sel.IsSelected("alpha") || !keyed.IsSelected(useKeyedItem{ID: "one"}) {
		t.Fatalf("initial selection not applied")
	}
	if hoverGrp.OpenDelay() != 120*time.Millisecond {
		t.Fatalf("OpenDelay = %v, want 120ms", hoverGrp.OpenDelay())
	}
	if hoverEmpty.OpenDelay() != 400*time.Millisecond {
		t.Fatalf("default OpenDelay = %v, want 400ms", hoverEmpty.OpenDelay())
	}

	// Mutate state on each retained helper.
	sel.Toggle("beta")
	keyed.Toggle(useKeyedItem{ID: "two", Meta: []string{"b"}})
	roving.Begin(5)
	roving.SetActive(4)
	id := hoverGrp.AllocID()
	hoverGrp.Activate(id)

	// Trigger rebuild.
	tick.Set(1)
	tv.StepFrame(16 * time.Millisecond)

	if builds < 2 {
		t.Fatalf("expected rebuild after tick.Set, got builds=%d", builds)
	}
	if sel.Count() != 2 || !sel.IsSelected("alpha") || !sel.IsSelected("beta") {
		t.Fatalf("UseSelectionModel state lost across rebuild: %v", sel.Items())
	}
	if keyed.Count() != 2 || !keyed.IsSelected(useKeyedItem{ID: "two"}) {
		t.Fatalf("UseKeyedSelectionModel state lost across rebuild: count=%d", keyed.Count())
	}
	if got := roving.ActiveIndex(); got != 4 {
		t.Fatalf("UseRovingController active index lost across rebuild: got %d, want 4", got)
	}
	if got := hoverGrp.ActiveID(nil); got != id {
		t.Fatalf("UseHoverDelayGroup active ID lost across rebuild: got %d, want %d", got, id)
	}
}

func TestUseHelpersNilCtxAndEmptyArgs(t *testing.T) {
	t.Parallel()
	s := focus.UseSelectionModel[string](nil, focus.SelectionSingle)
	if s == nil {
		t.Fatal("UseSelectionModel(nil, ...) returned nil")
	}
	s.Select("x")
	if !s.IsSelected("x") {
		t.Fatal("UseSelectionModel(nil, ...) failed to select item")
	}

	k := focus.UseKeyedSelectionModel(nil, focus.SelectionMultiple, func(it useKeyedItem) string {
		return it.ID
	})
	if k == nil {
		t.Fatal("UseKeyedSelectionModel(nil, ...) returned nil")
	}
	k.Select(useKeyedItem{ID: "k1", Meta: []string{"m"}})
	if !k.IsSelected(useKeyedItem{ID: "k1"}) {
		t.Fatal("UseKeyedSelectionModel(nil, ...) failed to select keyed item")
	}

	r := focus.UseRovingController(nil, focus.RovingOpts{Orientation: focus.Horizontal})
	if r == nil {
		t.Fatal("UseRovingController(nil, ...) returned nil")
	}
	r.Begin(3)
	r.SetActive(2)
	if r.ActiveIndex() != 2 {
		t.Fatalf("UseRovingController(nil, ...) ActiveIndex = %d, want 2", r.ActiveIndex())
	}

	h := focus.UseHoverDelayGroup(nil)
	if h == nil {
		t.Fatal("UseHoverDelayGroup(nil) returned nil")
	}
	id := h.AllocID()
	h.Activate(id)
	if h.ActiveID(nil) != id {
		t.Fatalf("UseHoverDelayGroup(nil) ActiveID = %d, want %d", h.ActiveID(nil), id)
	}
	if h.OpenDelay() != 400*time.Millisecond {
		t.Fatalf("UseHoverDelayGroup(nil) OpenDelay = %v, want 400ms", h.OpenDelay())
	}
}
