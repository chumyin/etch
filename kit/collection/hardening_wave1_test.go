package collection_test

import (
	"testing"
	"time"

	"github.com/ekesti/etch/gfx/text"
	"github.com/ekesti/etch/kit/collection"
	"github.com/ekesti/etch/kit/focus"
	"github.com/ekesti/etch/sys/input"
	"github.com/ekesti/etch/ui"
	"github.com/ekesti/etch/ui/uitest"
)

type wave1TreeAnyItem struct {
	ID   string
	Meta any
}

func TestWave1TreeStateRejectsInterfaceFieldWithoutKey(t *testing.T) {
	t.Parallel()
	panicked := false
	func() {
		defer func() {
			if recover() != nil {
				panicked = true
			}
		}()
		ts := collection.NewTreeState[wave1TreeAnyItem](focus.SelectionSingle)
		ts.Expand(wave1TreeAnyItem{ID: "root", Meta: []int{1}})
	}()
	if !panicked {
		t.Fatal("expected TreeState without ItemKey to reject struct containing interface field")
	}

	ts := collection.NewTreeState[wave1TreeAnyItem](focus.SelectionSingle)
	ts.SetItemKey(func(it wave1TreeAnyItem) string { return it.ID })
	root := wave1TreeAnyItem{ID: "root", Meta: []int{1}}
	ts.Expand(root)
	if !ts.IsExpanded(root) {
		t.Fatal("expected keyed TreeState to expand struct holding slice in interface field")
	}
}

// U5: Combobox Up/Down/Enter must stop propagation before reaching TextInput's Input.OnKeyDown.
func TestWave1ComboboxKeysDoNotLeakIntoTextInput(t *testing.T) {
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
	// so TextInput's KeyDown (which moves caret to End=2!) must NOT run!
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
