package collection_test

import (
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

func TestUseCollectionStateHelpersPersistAcrossRebuilds(t *testing.T) {
	t.Parallel()
	type node struct {
		id   string
		meta []int // non-comparable forces keyed tree state
	}
	cols := []collection.TableColumn{{ID: "name", Label: "Name", Width: 100}}
	tick := ui.NewState(0)
	var firstTable, curTable *collection.TableState
	var firstTree, curTree *collection.TreeState[string]
	var firstKeyed, curKeyed *collection.TreeState[node]

	tv, err := uitest.NewTestView(func(c *ui.Ctx) {
		_ = tick.Get(c)
		curTable = collection.UseTableState(c, cols, focus.SelectionSingle)
		curTree = collection.UseTreeState(c, focus.SelectionMultiple, "root")
		curKeyed = collection.UseKeyedTreeState(c, focus.SelectionSingle, func(n node) string { return n.id }, node{id: "n1"})
		if firstTable == nil {
			firstTable = curTable
			firstTree = curTree
			firstKeyed = curKeyed
		}
		ui.Box(c).Size(ui.Px(10), ui.Px(10))
	}, uitest.TestViewOptions{Width: 100, Height: 100, Scale: 1, Backend: "software"})
	if err != nil {
		t.Fatalf("NewTestView: %v", err)
	}
	defer tv.Close()
	tv.StepFrame(0)

	curTable.SetSort("name", collection.SortDesc)
	curTree.Expand("child")
	curKeyed.Expand(node{id: "n2"})
	tick.Set(1)
	tv.StepFrame(16 * time.Millisecond)

	if curTable != firstTable || curTree != firstTree || curKeyed != firstKeyed {
		t.Fatal("Use* helpers returned new pointers on rebuild")
	}
	col, dir := curTable.Sort(nil)
	if col != "name" || dir != collection.SortDesc {
		t.Fatalf("table sort lost across rebuild: col=%q dir=%v", col, dir)
	}
	if !curTree.IsExpanded("root") || !curTree.IsExpanded("child") {
		t.Fatal("tree expansion lost across rebuild")
	}
	if !curKeyed.IsExpanded(node{id: "n1"}) || !curKeyed.IsExpanded(node{id: "n2"}) {
		t.Fatal("keyed tree expansion lost across rebuild")
	}
}

func TestModifiedEnterSpacePassThroughToWindowShortcuts(t *testing.T) {
	t.Parallel()
	t.Run("TableHeader", func(t *testing.T) {
		t.Parallel()
		cols := []collection.TableColumn{{ID: "name", Label: "Name", Width: 120, Sortable: true}}
		st := collection.NewTableState(cols, focus.SelectionSingle)
		var hdrKey ui.NodeKey
		enterHits, spaceHits, altEnterHits := 0, 0, 0

		tv, err := uitest.NewTestView(func(c *ui.Ctx) {
			ui.OnWindowShortcut(c, input.KeyEnter, input.ModPrimary, func() { enterHits++ })
			ui.OnWindowShortcut(c, input.KeySpace, input.ModPrimary, func() { spaceHits++ })
			ui.OnWindowShortcut(c, input.KeyEnter, input.ModAlt, func() { altEnterHits++ })

			collection.Table(c, []string{"a"}, cols, st,
				func(c *ui.Ctx, p collection.TableHeaderCellParts) {
					hdrKey = p.Handle.Key()
					p.Handle.Size(ui.Px(120), ui.Px(28))
				},
				func(c *ui.Ctx, p collection.TableCellParts[string]) {
					p.Handle.Size(ui.Px(120), ui.Px(24))
				},
			)
		}, uitest.TestViewOptions{Width: 200, Height: 120, Scale: 1, Backend: "software"})
		if err != nil {
			t.Fatalf("NewTestView: %v", err)
		}
		defer tv.Close()
		tv.StepFrame(0)

		tv.View().Focus(hdrKey)
		tv.StepFrame(16 * time.Millisecond)

		tv.PressKey(input.KeyEnter, input.ModPrimary)
		tv.PressKey(input.KeySpace, input.ModPrimary)
		tv.PressKey(input.KeyEnter, input.ModAlt)
		tv.StepFrame(16 * time.Millisecond)

		if enterHits != 1 || spaceHits != 1 || altEnterHits != 1 {
			t.Fatalf("shortcuts = (%d, %d, %d), want (1, 1, 1)", enterHits, spaceHits, altEnterHits)
		}
		if _, dir := st.Sort(nil); dir != collection.SortNone {
			t.Fatalf("modified keys should not sort table header, got dir=%v", dir)
		}
		tv.PressKey(input.KeyEnter)
		tv.StepFrame(16 * time.Millisecond)
		if _, dir := st.Sort(nil); dir != collection.SortAsc {
			t.Fatalf("plain Enter should sort header, got dir=%v", dir)
		}
	})

	t.Run("ListboxSingleAndMulti", func(t *testing.T) {
		t.Parallel()
		active := ui.NewState("a")
		var singleKey, multiKey ui.NodeKey
		var singleActivated int
		ctrlEnterHits, altEnterHits, ctrlSpaceHits := 0, 0, 0
		multiSel := focus.NewSelectionModel[string](focus.SelectionMultiple)

		tv, err := uitest.NewTestView(func(c *ui.Ctx) {
			ui.OnWindowShortcut(c, input.KeyEnter, input.ModCtrl, func() { ctrlEnterHits++ })
			ui.OnWindowShortcut(c, input.KeyEnter, input.ModAlt, func() { altEnterHits++ })
			ui.OnWindowShortcut(c, input.KeySpace, input.ModCtrl, func() { ctrlSpaceHits++ })

			ui.Row(c).Body(func() {
				collection.Listbox(c, active, []string{"a", "b"},
					func(c *ui.Ctx, h ui.Handle, it string, _ collection.ListboxItemState) {
						if it == "a" {
							singleKey = h.Key()
						}
						h.Size(ui.Px(80), ui.Px(24))
					},
					collection.ListboxOpts[string]{
						SelectionMode: focus.SelectionSingle,
						OnActivate:    func(string) { singleActivated++ },
					},
				)
				collection.Listbox(c, nil, []string{"x", "y"},
					func(c *ui.Ctx, h ui.Handle, it string, _ collection.ListboxItemState) {
						if it == "x" {
							multiKey = h.Key()
						}
						h.Size(ui.Px(80), ui.Px(24))
					},
					collection.ListboxOpts[string]{Selection: multiSel},
				)
			})
		}, uitest.TestViewOptions{Width: 220, Height: 120, Scale: 1, Backend: "software"})
		if err != nil {
			t.Fatalf("NewTestView: %v", err)
		}
		defer tv.Close()
		tv.StepFrame(0)

		// Single-select: Ctrl+Enter, Alt+Enter, Ctrl+Space all fire window shortcuts without activating.
		tv.View().Focus(singleKey)
		tv.StepFrame(16 * time.Millisecond)
		tv.PressKey(input.KeyEnter, input.ModCtrl)
		tv.PressKey(input.KeyEnter, input.ModAlt)
		tv.PressKey(input.KeySpace, input.ModCtrl)
		tv.StepFrame(16 * time.Millisecond)
		if ctrlEnterHits != 1 || altEnterHits != 1 || ctrlSpaceHits != 1 || singleActivated != 0 {
			t.Fatalf("single listbox: hits=(%d,%d,%d) activated=%d, want (1,1,1) activated=0",
				ctrlEnterHits, altEnterHits, ctrlSpaceHits, singleActivated)
		}

		// Multi-select: Ctrl+Enter preserves toggle semantics; Alt+Enter and Ctrl+Space hit shortcuts.
		tv.View().Focus(multiKey)
		tv.StepFrame(16 * time.Millisecond)
		tv.PressKey(input.KeyEnter, input.ModCtrl)
		tv.StepFrame(16 * time.Millisecond)
		if !slices.Equal(multiSel.Items(), []string{"x"}) {
			t.Fatalf("multi-select Ctrl+Enter should toggle 'x', got %v", multiSel.Items())
		}
		tv.PressKey(input.KeyEnter, input.ModAlt)
		tv.PressKey(input.KeySpace, input.ModCtrl)
		tv.StepFrame(16 * time.Millisecond)
		if altEnterHits != 2 || ctrlSpaceHits != 2 {
			t.Fatalf("multi listbox shortcut hits: altEnter=%d ctrlSpace=%d, want (2,2)", altEnterHits, ctrlSpaceHits)
		}
	})

	t.Run("SelectTriggerAndOption", func(t *testing.T) {
		t.Parallel()
		val := ui.NewState("a")
		var trigKey, optKey ui.NodeKey
		enterHits, spaceHits := 0, 0
		isOpen := false

		tv, err := uitest.NewTestView(func(c *ui.Ctx) {
			ui.OnWindowShortcut(c, input.KeyEnter, input.ModPrimary, func() { enterHits++ })
			ui.OnWindowShortcut(c, input.KeySpace, input.ModPrimary, func() { spaceHits++ })

			collection.Select(c, val, []string{"a", "b"},
				func(c *ui.Ctx, p collection.SelectTriggerParts[string]) {
					trigKey = p.Handle.Key()
					isOpen = p.Open
					p.Handle.Size(ui.Px(100), ui.Px(28))
				},
				func(c *ui.Ctx, h ui.Handle, it string, _ collection.ListboxItemState) {
					if it == "b" {
						optKey = h.Key()
					}
					h.Size(ui.Px(100), ui.Px(24))
				},
			).Pos(10, 10)
		}, uitest.TestViewOptions{Width: 220, Height: 160, Scale: 1, Backend: "software"})
		if err != nil {
			t.Fatalf("NewTestView: %v", err)
		}
		defer tv.Close()
		tv.StepFrame(0)

		tv.View().Focus(trigKey)
		tv.StepFrame(16 * time.Millisecond)
		tv.PressKey(input.KeyEnter, input.ModPrimary)
		tv.PressKey(input.KeySpace, input.ModPrimary)
		tv.StepFrame(16 * time.Millisecond)
		if enterHits != 1 || spaceHits != 1 || isOpen {
			t.Fatalf("select trigger: hits=(%d,%d) isOpen=%v, want (1,1) isOpen=false", enterHits, spaceHits, isOpen)
		}

		// Open with plain Enter, then modified keys on option must hit shortcuts without committing.
		tv.PressKey(input.KeyEnter)
		tv.StepFrame(16 * time.Millisecond)
		tv.View().Focus(optKey)
		tv.StepFrame(16 * time.Millisecond)
		tv.PressKey(input.KeyEnter, input.ModPrimary)
		tv.PressKey(input.KeySpace, input.ModPrimary)
		tv.StepFrame(16 * time.Millisecond)
		if enterHits != 2 || spaceHits != 2 || val.Peek() != "a" {
			t.Fatalf("select option: hits=(%d,%d) val=%q, want (2,2) val='a'", enterHits, spaceHits, val.Peek())
		}
	})

	t.Run("TreeViewAndCombobox", func(t *testing.T) {
		t.Parallel()
		ts := collection.NewTreeState[string](focus.SelectionMultiple)
		var treeKey, comboKey ui.NodeKey
		altEnterHits, ctrlSpaceHits, primaryEnterHits := 0, 0, 0
		val := ui.NewState("")
		query := ui.NewState("Al")

		tv, err := uitest.NewTestView(func(c *ui.Ctx) {
			ui.OnWindowShortcut(c, input.KeyEnter, input.ModAlt, func() { altEnterHits++ }, ui.ShortcutOpts{AllowInTextInput: true})
			ui.OnWindowShortcut(c, input.KeySpace, input.ModCtrl, func() { ctrlSpaceHits++ })
			ui.OnWindowShortcut(c, input.KeyEnter, input.ModPrimary, func() { primaryEnterHits++ }, ui.ShortcutOpts{AllowInTextInput: true})

			ui.Row(c).Body(func() {
				collection.TreeView(c, []string{"root"}, ts,
					func(c *ui.Ctx, h ui.Handle, it string, _ collection.TreeNodeState) {
						treeKey = h.Key()
						h.Size(ui.Px(80), ui.Px(24))
					},
					collection.TreeOpts[string]{
						GetChildren: func(string) []string { return nil },
					},
				)
				collection.Combobox(c, val, query, []string{"Alpha"},
					func(c *ui.Ctx, h ui.Handle, it string, _ collection.ComboboxItemState) {
						h.Size(ui.Px(80), ui.Px(24))
					},
					collection.ComboboxOpts[string]{
						OpenOnFocus: true,
						Style:       text.Style{Size: 13},
						RenderInput: func(c *ui.Ctx, p collection.ComboboxInputParts) {
							comboKey = p.Handle.Key()
							p.Handle.Size(ui.Px(80), ui.Px(24))
						},
					},
				)
			})
		}, uitest.TestViewOptions{Width: 260, Height: 160, Scale: 1, Backend: "software"})
		if err != nil {
			t.Fatalf("NewTestView: %v", err)
		}
		defer tv.Close()
		tv.StepFrame(0)

		tv.View().Focus(treeKey)
		tv.StepFrame(16 * time.Millisecond)
		// Multi-select Ctrl+Enter toggles node selection.
		tv.PressKey(input.KeyEnter, input.ModCtrl)
		tv.StepFrame(16 * time.Millisecond)
		if !slices.Equal(ts.Selection().Items(), []string{"root"}) {
			t.Fatalf("tree Ctrl+Enter should toggle 'root', got %v", ts.Selection().Items())
		}
		// Alt+Enter and Ctrl+Space hit shortcuts.
		tv.PressKey(input.KeyEnter, input.ModAlt)
		tv.PressKey(input.KeySpace, input.ModCtrl)
		tv.StepFrame(16 * time.Millisecond)
		if altEnterHits != 1 || ctrlSpaceHits != 1 {
			t.Fatalf("tree shortcut hits: altEnter=%d ctrlSpace=%d, want (1,1)", altEnterHits, ctrlSpaceHits)
		}

		// Combobox: ModPrimary+Enter and Alt+Enter fire window shortcuts without committing.
		tv.View().Focus(comboKey)
		tv.StepFrame(16 * time.Millisecond)
		tv.PressKey(input.KeyEnter, input.ModPrimary)
		tv.PressKey(input.KeyEnter, input.ModAlt)
		tv.StepFrame(16 * time.Millisecond)
		if primaryEnterHits != 1 || altEnterHits != 2 || val.Peek() != "" {
			t.Fatalf("combobox: primaryEnter=%d altEnter=%d val=%q, want (1,2) val=''", primaryEnterHits, altEnterHits, val.Peek())
		}
	})
}
