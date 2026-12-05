package collection_test

import (
	"testing"
	"time"

	"github.com/ekesti/etch/gfx/geom"
	"github.com/ekesti/etch/gfx/text"
	"github.com/ekesti/etch/kit/collection"
	"github.com/ekesti/etch/kit/focus"
	"github.com/ekesti/etch/rt/motion"
	"github.com/ekesti/etch/sys/input"
	"github.com/ekesti/etch/ui"
	"github.com/ekesti/etch/ui/uitest"
)

func TestListboxSingleMultiShiftCtrlTypeaheadAndAccess(t *testing.T) {
	items := []string{"Apple", "Banana", "Cherry", "Date", "Elderberry"}
	active := ui.NewState("Apple")
	multiSel := focus.NewSelectionModel[string](focus.SelectionMultiple)
	var singleChanges [][]string
	var multiChanges [][]string
	var activated []string
	var itemKeys [5]ui.NodeKey
	rootBuilds := 0

	tv, err := uitest.NewTestView(func(c *ui.Ctx) {
		rootBuilds++
		ui.Row(c.KeyStr("root")).Size(ui.Fill, ui.Fill).Gap(12).Body(func() {
			collection.Listbox(c.KeyStr("single"), active, items,
				func(c *ui.Ctx, h ui.Handle, item string, st collection.ListboxItemState[string]) {
					itemKeys[st.Index] = h.Key()
					h.Size(ui.Px(140), ui.Px(28)).Body(func() {
						ui.Text(c, item, text.Style{Size: 13})
					})
				},
				collection.ListboxOpts[string]{
					Label:        "Single Fruit",
					ItemDisabled: func(s string) bool { return s == "Banana" },
					OnChange:     func(sel []string) { singleChanges = append(singleChanges, sel) },
					OnActivate:   func(s string) { activated = append(activated, s) },
				},
			).Size(ui.Px(150), ui.Hug)

			collection.Listbox(c.KeyStr("multi"), nil, items,
				func(c *ui.Ctx, h ui.Handle, item string, st collection.ListboxItemState[string]) {
					h.Size(ui.Px(140), ui.Px(28)).Body(func() {
						ui.Text(c, item, text.Style{Size: 13})
					})
				},
				collection.ListboxOpts[string]{
					SelectionMode: focus.SelectionMultiple,
					Selection:     multiSel,
					Label:         "Multi Fruit",
					ItemDisabled:  func(s string) bool { return s == "Banana" },
					OnChange:      func(sel []string) { multiChanges = append(multiChanges, sel) },
				},
			).Size(ui.Px(150), ui.Hug)
		})
	}, uitest.TestViewOptions{Width: 360, Height: 220, Scale: 1, Backend: "software"})
	if err != nil {
		t.Fatalf("NewTestView: %v", err)
	}
	defer tv.Close()
	tv.Harness.SetAccessibility(true)
	tv.StepFrame(0)

	if rootBuilds != 1 {
		t.Fatalf("initial rootBuilds = %d, want 1", rootBuilds)
	}

	// Verify ARIA: RoleList, AccessMultiselectable, RoleListItem, AccessSelectable/Selected/Checked, PosInSet/SetSize.
	tree, _ := tv.Harness.AccessTree()
	if tree == nil {
		t.Fatal("expected AccessTree")
	}
	var singleList, multiList *input.AccessNode
	var appleNode, bananaNode *input.AccessNode
	for i := range tree.Nodes {
		n := &tree.Nodes[i]
		if n.Role == input.RoleList && n.Label == "Single Fruit" {
			singleList = n
		}
		if n.Role == input.RoleList && n.Label == "Multi Fruit" {
			multiList = n
		}
		if n.Role == input.RoleListItem && n.Label == "Apple" && appleNode == nil {
			appleNode = n
		}
		if n.Role == input.RoleListItem && n.Label == "Banana" && bananaNode == nil {
			bananaNode = n
		}
	}
	if singleList == nil || multiList == nil || appleNode == nil || bananaNode == nil {
		t.Fatalf("missing expected list/item access nodes: single=%v multi=%v apple=%v banana=%v",
			singleList, multiList, appleNode, bananaNode)
	}
	if multiList.States&input.AccessMultiselectable == 0 {
		t.Fatal("expected AccessMultiselectable on multi Listbox")
	}
	if appleNode.PosInSet != 1 || appleNode.SetSize != 5 ||
		appleNode.States&(input.AccessSelectable|input.AccessSelected|input.AccessChecked) != (input.AccessSelectable|input.AccessSelected|input.AccessChecked) {
		t.Fatalf("unexpected Apple AccessNode: %+v", appleNode)
	}
	if bananaNode.States&input.AccessDisabled == 0 {
		t.Fatal("expected Banana AccessDisabled")
	}

	// Single Listbox keyboard: ArrowDown skips disabled "Banana" -> lands on "Cherry", Enter selects & activates.
	tv.View.Focus(itemKeys[0])
	tv.SendEvent(input.SurfaceEvent{Kind: input.KeyPressed, Key: input.KeyDown})
	tv.SendEvent(input.SurfaceEvent{Kind: input.KeyPressed, Key: input.KeyEnter})
	tv.StepFrame(16 * time.Millisecond)
	if active.Peek() != "Cherry" {
		t.Fatalf("active = %q, want Cherry (after skipping disabled Banana)", active.Peek())
	}
	if len(activated) != 1 || activated[0] != "Cherry" {
		t.Fatalf("activated = %v, want [Cherry]", activated)
	}
	if rootBuilds != 1 {
		t.Fatalf("Listbox mutation rebuilt parent scope: rootBuilds=%d", rootBuilds)
	}

	// Typeahead jump from "Cherry" to "Elderberry" via "e".
	tv.SendEvent(input.SurfaceEvent{Kind: input.KeyPressed, Key: input.KeyE, Text: "e", Timestamp: 100 * time.Millisecond})
	tv.SendEvent(input.SurfaceEvent{Kind: input.KeyPressed, Key: input.KeySpace})
	tv.StepFrame(16 * time.Millisecond)
	if active.Peek() != "Elderberry" {
		t.Fatalf("after typeahead 'e' + Space active = %q, want Elderberry", active.Peek())
	}

	// Multi Listbox pointer Shift-range & Ctrl-toggle.
	// Multi listbox starts at x = 162, items at y = 0..28, 28..56, 56..84, 84..112.
	tv.SendEvent(input.SurfaceEvent{Kind: input.PointerMove, X: 200, Y: 14})
	tv.SendEvent(input.SurfaceEvent{Kind: input.PointerDown, X: 200, Y: 14, Clicks: 1})
	tv.SendEvent(input.SurfaceEvent{Kind: input.PointerUp, X: 200, Y: 14}) // selects Apple
	tv.SendEvent(input.SurfaceEvent{Kind: input.PointerMove, X: 200, Y: 98})
	tv.SendEvent(input.SurfaceEvent{Kind: input.PointerDown, X: 200, Y: 98, Mods: input.ModShift, Clicks: 1})
	tv.SendEvent(input.SurfaceEvent{Kind: input.PointerUp, X: 200, Y: 98}) // Shift-range Apple..Date skipping Banana -> [Apple, Cherry, Date]
	tv.StepFrame(16 * time.Millisecond)

	gotMulti := multiSel.Items()
	if len(gotMulti) != 3 || gotMulti[0] != "Apple" || gotMulti[1] != "Cherry" || gotMulti[2] != "Date" {
		t.Fatalf("after Shift-range multiSel = %v, want [Apple Cherry Date]", gotMulti)
	}

	// Ctrl+Click toggles Cherry off -> [Apple, Date].
	tv.SendEvent(input.SurfaceEvent{Kind: input.PointerMove, X: 200, Y: 70})
	tv.SendEvent(input.SurfaceEvent{Kind: input.PointerDown, X: 200, Y: 70, Mods: input.ModCtrl, Clicks: 1})
	tv.SendEvent(input.SurfaceEvent{Kind: input.PointerUp, X: 200, Y: 70})
	tv.StepFrame(16 * time.Millisecond)
	gotMulti = multiSel.Items()
	if len(gotMulti) != 2 || gotMulti[0] != "Apple" || gotMulti[1] != "Date" {
		t.Fatalf("after Ctrl+Click toggle multiSel = %v, want [Apple Date]", gotMulti)
	}
	if len(singleChanges) == 0 || len(multiChanges) == 0 {
		t.Fatalf("expected OnChange callbacks on both listboxes")
	}
}

func TestSelectTriggerTypeaheadPopupAndFocusRestore(t *testing.T) {
	items := []string{"Alpha", "Beta", "Gamma", "Delta"}
	val := ui.NewState("")
	var changes []string
	var trigKey ui.NodeKey

	tv, err := uitest.NewTestView(func(c *ui.Ctx) {
		ui.Box(c).Size(ui.Fill, ui.Fill).Body(func() {
			h := collection.Select(c.KeyStr("sel"), val, items,
				func(c *ui.Ctx, h ui.Handle, cur string, hasVal bool, open bool) {
					h.Pos(20, 20).Size(ui.Px(140), ui.Px(32)).Body(func() {
						lbl := "Pick..."
						if hasVal {
							lbl = cur
						}
						ui.Text(c, lbl, text.Style{Size: 13})
					})
				},
				func(c *ui.Ctx, h ui.Handle, item string, st collection.ListboxItemState[string]) {
					h.Size(ui.Px(140), ui.Px(26)).Body(func() {
						ui.Text(c, item, text.Style{Size: 13})
					})
				},
				collection.SelectOpts[string]{
					Label:       "Greek",
					Placeholder: "Pick...",
					Transition:  motion.TransitionSpec{Duration: 60 * time.Millisecond},
					OnChange:    func(v string) { changes = append(changes, v) },
				},
			)
			trigKey = h.Key()
		})
	}, uitest.TestViewOptions{Width: 320, Height: 260, Scale: 1, Backend: "software"})
	if err != nil {
		t.Fatalf("NewTestView: %v", err)
	}
	defer tv.Close()
	tv.Harness.SetAccessibility(true)
	tv.StepFrame(0)

	// Verify RolePopUpButton & PopupListBox.
	tree, _ := tv.Harness.AccessTree()
	if tree == nil {
		t.Fatal("expected AccessTree")
	}
	var trigNode *input.AccessNode
	for i := range tree.Nodes {
		if tree.Nodes[i].Role == input.RolePopUpButton && tree.Nodes[i].Label == "Greek" {
			trigNode = &tree.Nodes[i]
			break
		}
	}
	if trigNode == nil || trigNode.HasPopup != input.PopupListBox || trigNode.States&input.AccessExpanded != 0 {
		t.Fatalf("unexpected closed Select trigger AccessNode: %+v", trigNode)
	}

	// Closed-trigger typeahead 'g' -> jumps straight to "Gamma".
	tv.View.Focus(trigKey)
	tv.SendEvent(input.SurfaceEvent{Kind: input.KeyPressed, Key: input.KeyG, Text: "g", Timestamp: 50 * time.Millisecond})
	tv.StepFrame(16 * time.Millisecond)
	if val.Peek() != "Gamma" {
		t.Fatalf("after closed-trigger typeahead 'g' val = %q, want Gamma", val.Peek())
	}

	// ArrowDown opens popup and focuses active option ("Gamma"), then ArrowDown -> "Delta", Enter commits & restores focus to trigger.
	tv.SendEvent(input.SurfaceEvent{Kind: input.KeyPressed, Key: input.KeyDown})
	tv.Settle(30)

	tree, _ = tv.Harness.AccessTree()
	trigNode = nil
	var listNode *input.AccessNode
	for i := range tree.Nodes {
		if tree.Nodes[i].Role == input.RolePopUpButton {
			trigNode = &tree.Nodes[i]
		}
		if tree.Nodes[i].Role == input.RoleList {
			listNode = &tree.Nodes[i]
		}
	}
	if trigNode == nil || listNode == nil || trigNode.States&input.AccessExpanded == 0 {
		t.Fatalf("expected expanded Select trigger and RoleList popup: trig=%+v list=%+v", trigNode, listNode)
	}
	if len(trigNode.Controls) != 1 || trigNode.Controls[0] != listNode.ID {
		t.Fatalf("Controls = %v, want [%d]", trigNode.Controls, listNode.ID)
	}

	// Move to Delta and press Enter.
	tv.SendEvent(input.SurfaceEvent{Kind: input.KeyPressed, Key: input.KeyDown})
	tv.SendEvent(input.SurfaceEvent{Kind: input.KeyPressed, Key: input.KeyEnter})
	tv.Settle(30)

	if val.Peek() != "Delta" {
		t.Fatalf("after ArrowDown+Enter val = %q, want Delta", val.Peek())
	}
	if fk, ok := tv.View.FocusedKey(); !ok || fk != trigKey {
		t.Fatalf("expected focus restored to trigger %d, got %d (ok=%v)", trigKey, fk, ok)
	}

	// Open with Space and dismiss with Escape without changing value.
	tv.SendEvent(input.SurfaceEvent{Kind: input.KeyPressed, Key: input.KeySpace})
	tv.Settle(30)
	tv.SendEvent(input.SurfaceEvent{Kind: input.KeyPressed, Key: input.KeyEscape})
	tv.Settle(30)
	if val.Peek() != "Delta" {
		t.Fatalf("Escape changed value unexpectedly to %q", val.Peek())
	}
	if fk, ok := tv.View.FocusedKey(); !ok || fk != trigKey {
		t.Fatalf("expected focus restored to trigger after Escape, got %d (ok=%v)", fk, ok)
	}
	if len(changes) < 2 {
		t.Fatalf("expected OnChange calls, got %v", changes)
	}
}

func TestSelectStationaryRepeatedToggleWithFrameBetweenDownAndUp(t *testing.T) {
	items := []string{"Alpha", "Beta", "Gamma"}
	val := ui.NewState("Alpha")

	tv, err := uitest.NewTestView(func(c *ui.Ctx) {
		ui.Box(c).Size(ui.Px(300), ui.Px(220)).Body(func() {
			collection.Select(c.KeyStr("sel"), val, items,
				func(c *ui.Ctx, h ui.Handle, cur string, _ bool, isOpen bool) {
					h.Pos(10, 10).Size(ui.Px(140), ui.Px(30)).Bg(ui.Hex(0xe2e8f0))
				},
				func(c *ui.Ctx, h ui.Handle, item string, st collection.ListboxItemState[string]) {
					h.Size(ui.Px(140), ui.Px(24)).Bg(ui.Hex(0xffffff))
				},
				collection.SelectOpts[string]{Label: "Greek"},
			)
		})
	}, uitest.TestViewOptions{Width: 300, Height: 220, Scale: 1, Backend: "software"})
	if err != nil {
		t.Fatalf("NewTestView: %v", err)
	}
	defer tv.Close()
	tv.Harness.SetAccessibility(true)
	tv.StepFrame(0)

	isSelectOpen := func() bool {
		tree, _ := tv.Harness.AccessTree()
		if tree == nil {
			return false
		}
		for i := range tree.Nodes {
			if tree.Nodes[i].Role == input.RolePopUpButton && tree.Nodes[i].Label == "Greek" {
				return tree.Nodes[i].States&input.AccessExpanded != 0
			}
		}
		return false
	}

	clickHold := func(x, y float64, clicks int) {
		tv.SendEvent(input.SurfaceEvent{Kind: input.PointerDown, X: x, Y: y, Button: 0, Buttons: 1, Clicks: clicks})
		tv.StepFrame(16 * time.Millisecond)
		tv.SendEvent(input.SurfaceEvent{Kind: input.PointerUp, X: x, Y: y, Button: 0, Buttons: 0, Clicks: clicks})
		tv.StepFrame(16 * time.Millisecond)
	}

	tv.SendEvent(input.SurfaceEvent{Kind: input.PointerMove, X: 50, Y: 22})
	tv.StepFrame(16 * time.Millisecond)
	for i := range 6 {
		want := (i % 2) == 0
		clickHold(50, 22, (i%2)+1)
		if got := isSelectOpen(); got != want {
			t.Fatalf("Select stationary click %d: open=%v, want %v", i+1, got, want)
		}
	}

	// Open -> press down on trigger, drag off, release outside -> next click on trigger opens immediately.
	clickHold(50, 22, 1)
	if !isSelectOpen() {
		t.Fatal("expected Select open before drag-off check")
	}
	tv.SendEvent(input.SurfaceEvent{Kind: input.PointerDown, X: 50, Y: 22, Button: 0, Buttons: 1, Clicks: 1})
	tv.StepFrame(16 * time.Millisecond)
	tv.SendEvent(input.SurfaceEvent{Kind: input.PointerMove, X: 250, Y: 180, Button: 0, Buttons: 1})
	tv.StepFrame(16 * time.Millisecond)
	tv.SendEvent(input.SurfaceEvent{Kind: input.PointerUp, X: 250, Y: 180, Button: 0, Buttons: 0, Clicks: 1})
	tv.StepFrame(16 * time.Millisecond)
	if isSelectOpen() {
		t.Fatal("expected Select closed after drag-off")
	}
	tv.SendEvent(input.SurfaceEvent{Kind: input.PointerMove, X: 50, Y: 22})
	tv.StepFrame(16 * time.Millisecond)
	clickHold(50, 22, 1)
	if !isSelectOpen() {
		t.Fatal("expected Select to open on next click after drag-off release")
	}
}

func TestListboxCallerRootPropsPreservedAcrossPointerDownAndSelection(t *testing.T) {
	items := []string{
		"Short Title",
		"Very Long Unwrapped Article Title That Must Wrap Inside Fill Width",
		"Third Item",
	}
	active := ui.NewState(items[0])
	var bounds [3]geom.RectF

	tv, err := uitest.NewTestView(func(c *ui.Ctx) {
		ui.Col(c).Size(ui.Px(260), ui.Px(300)).Body(func() {
			collection.Listbox(c.KeyStr("list"), active, items, func(c *ui.Ctx, h ui.Handle, item string, st collection.ListboxItemState[string]) {
				idx := st.Index
				h.Size(ui.Fill, ui.Hug).Pad(ui.PadAll(8)).
					OnLayout(func(b, _ geom.RectF) { bounds[idx] = b }).
					Body(func() {
						ui.Text(c, item, text.Style{Size: 13})
					})
			}, collection.ListboxOpts[string]{
				Orientation:   focus.Vertical,
				SelectionMode: focus.SelectionSingle,
			}).Size(ui.Fill, ui.Hug).Pad(ui.Edge{Left: 10, Right: 12, Top: 10, Bottom: 10}).Gap(6)
		})
	}, uitest.TestViewOptions{Width: 260, Height: 300, Scale: 1, Backend: "software"})
	if err != nil {
		t.Fatalf("NewTestView: %v", err)
	}
	defer tv.Close()
	tv.StepFrame(0)

	checkLayout := func(step string) {
		t.Helper()
		if bounds[0].X != 10 || bounds[0].W != 238 {
			t.Fatalf("%s: item0 bounds=%+v, want X=10 W=238 (caller Pad/Fill lost)", step, bounds[0])
		}
		if bounds[1].X != 10 || bounds[1].W != 238 {
			t.Fatalf("%s: item1 bounds=%+v, want X=10 W=238 (caller Pad/Fill lost)", step, bounds[1])
		}
		gap := bounds[1].Y - (bounds[0].Y + bounds[0].H)
		if gap < 5.5 || gap > 6.5 {
			t.Fatalf("%s: gap between item0 and item1 = %.2f, want 6 (caller Gap lost)", step, gap)
		}
	}

	checkLayout("initial")

	// PointerDown triggers OnFocus -> focusedIdx.Set() without rebuilding parent scope.
	// Caller-chained Size/Pad/Gap on Listbox root must remain intact on this frame.
	tv.SendEvent(input.SurfaceEvent{
		Kind:    input.PointerDown,
		X:       bounds[1].X + 20,
		Y:       bounds[1].Y + 10,
		Button:  0,
		Buttons: 1,
		Clicks:  1,
	})
	tv.StepFrame(16 * time.Millisecond)
	checkLayout("after PointerDown")

	tv.SendEvent(input.SurfaceEvent{
		Kind:    input.PointerUp,
		X:       bounds[1].X + 20,
		Y:       bounds[1].Y + 10,
		Button:  0,
		Buttons: 0,
		Clicks:  1,
	})
	tv.StepFrame(32 * time.Millisecond)
	checkLayout("after PointerUp")
	if active.Peek() != items[1] {
		t.Fatalf("active after click = %q, want %q", active.Peek(), items[1])
	}
}
