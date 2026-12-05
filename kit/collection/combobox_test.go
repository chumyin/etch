package collection_test

import (
	"testing"
	"time"

	"github.com/ekesti/etch/gfx/text"
	"github.com/ekesti/etch/kit/collection"
	"github.com/ekesti/etch/sys/input"
	"github.com/ekesti/etch/ui"
	"github.com/ekesti/etch/ui/uitest"
)

func TestComboboxFilterArrowEnterEscapeAndAccess(t *testing.T) {
	items := []string{"Berlin", "Boston", "Chicago", "Seattle", "Sydney"}
	val := ui.NewState("")
	query := ui.NewState("")
	var changes []string
	var inputChanges []string
	var highlightedSeen []string

	tv, err := uitest.NewTestView(func(c *ui.Ctx) {
		ui.Box(c).Size(ui.Fill, ui.Fill).Body(func() {
			collection.Combobox(c.KeyStr("city"), val, query, items,
				func(c *ui.Ctx, h ui.Handle, item string, highlighted bool, selected bool, disabled bool) {
					if highlighted {
						highlightedSeen = append(highlightedSeen, item)
					}
					h.Size(ui.Px(180), ui.Px(26)).Body(func() {
						ui.Text(c, item, text.Style{Size: 13})
					})
				},
				collection.ComboboxOpts[string]{
					Placeholder:   "City...",
					Label:         "City",
					Style:         text.Style{Size: 13},
					ItemDisabled:  func(s string) bool { return s == "Berlin" },
					OnChange:      func(v string, matched bool) { changes = append(changes, v) },
					OnInputChange: func(q string) { inputChanges = append(inputChanges, q) },
				},
			).Pos(20, 20).Size(ui.Px(180), ui.Px(32))
		})
	}, uitest.TestViewOptions{Width: 320, Height: 260, Scale: 1, Backend: "software"})
	if err != nil {
		t.Fatalf("NewTestView: %v", err)
	}
	defer tv.Close()
	tv.Harness.SetAccessibility(true)
	tv.StepFrame(0)

	tree, _ := tv.Harness.AccessTree()
	var comboNode *input.AccessNode
	for i := range tree.Nodes {
		if tree.Nodes[i].Role == input.RoleComboBox {
			comboNode = &tree.Nodes[i]
			break
		}
	}
	if comboNode == nil {
		t.Fatal("expected RoleComboBox AccessNode")
	}
	if comboNode.AutoComplete != input.AutoCompleteList || comboNode.HasPopup != input.PopupListBox {
		t.Fatalf("unexpected Combobox AX attributes: %+v", comboNode)
	}
	if comboNode.States&input.AccessExpanded != 0 {
		t.Fatal("expected Combobox initially collapsed")
	}

	// Click input to focus, then type "s" -> filters to Boston, Chicago? No: Boston, Seattle, Sydney (case-insensitive substring).
	tv.SendEvent(input.SurfaceEvent{Kind: input.PointerMove, X: 60, Y: 36})
	tv.SendEvent(input.SurfaceEvent{Kind: input.PointerDown, X: 60, Y: 36, Clicks: 1})
	tv.SendEvent(input.SurfaceEvent{Kind: input.PointerUp, X: 60, Y: 36})
	tv.StepFrame(16 * time.Millisecond)

	st := tv.Harness.TextInputState()
	if !st.Active {
		t.Fatal("expected Combobox TextInput active on click")
	}
	st.Client.ReplaceText(nil, "se")
	tv.StepFrame(16 * time.Millisecond)
	if query.Peek() != "se" {
		t.Fatalf("query = %q, want se", query.Peek())
	}

	// Popup should now be open and expanded in AX tree, Controls pointing to RoleList.
	tree, _ = tv.Harness.AccessTree()
	comboNode = nil
	var popupList *input.AccessNode
	for i := range tree.Nodes {
		if tree.Nodes[i].Role == input.RoleComboBox {
			comboNode = &tree.Nodes[i]
		}
		if tree.Nodes[i].Role == input.RoleList {
			popupList = &tree.Nodes[i]
		}
	}
	if comboNode == nil || popupList == nil || comboNode.States&input.AccessExpanded == 0 {
		t.Fatalf("expected expanded Combobox + RoleList popup: combo=%+v list=%+v", comboNode, popupList)
	}
	if len(comboNode.Controls) != 1 || comboNode.Controls[0] != popupList.ID {
		t.Fatalf("Controls = %v, want [%d]", comboNode.Controls, popupList.ID)
	}

	// Commit highlighted "Seattle" via Enter while input still has focus.
	tv.SendEvent(input.SurfaceEvent{Kind: input.KeyPressed, Key: input.KeyEnter})
	tv.StepFrame(16 * time.Millisecond)
	if val.Peek() != "Seattle" || query.Peek() != "Seattle" {
		t.Fatalf("after Enter val=%q query=%q, want Seattle/Seattle", val.Peek(), query.Peek())
	}
	if !tv.Harness.TextInputState().Active {
		t.Fatal("expected TextInput to retain focus after selection")
	}

	// Clear query and test ArrowDown skipping disabled "Berlin" -> highlighting "Boston", then Escape closes.
	st.Client.SetMarkedText(nil, "", input.TextRange{})
	query.Set("")
	tv.StepFrame(16 * time.Millisecond)
	tv.SendEvent(input.SurfaceEvent{Kind: input.KeyPressed, Key: input.KeyDown})
	tv.StepFrame(16 * time.Millisecond)
	if len(highlightedSeen) == 0 || highlightedSeen[len(highlightedSeen)-1] != "Boston" {
		t.Fatalf("expected ArrowDown to skip disabled Berlin and highlight Boston, seen=%v", highlightedSeen)
	}

	// Escape closes popup cleanly.
	tv.SendEvent(input.SurfaceEvent{Kind: input.KeyPressed, Key: input.KeyEscape})
	tv.StepFrame(16 * time.Millisecond)
	tree, _ = tv.Harness.AccessTree()
	for _, n := range tree.Nodes {
		if n.Role == input.RoleComboBox && n.States&input.AccessExpanded != 0 {
			t.Fatal("expected Combobox collapsed after Escape")
		}
	}
	if len(changes) == 0 || len(inputChanges) == 0 {
		t.Fatalf("expected OnChange & OnInputChange calls, got changes=%v input=%v", changes, inputChanges)
	}
}

func TestComboboxInputHorizontalScrollAndCaretVisible(t *testing.T) {
	val := ui.NewState("")
	query := ui.NewState("")
	tc := ui.Hex(0xFF0000)

	tv, err := uitest.NewTestView(func(c *ui.Ctx) {
		ui.Box(c).Size(ui.Fill, ui.Fill).Bg(ui.Hex(0xFFFFFF)).Body(func() {
			collection.Combobox(c.KeyStr("combo"), val, query, []string{"Alpha", "Beta"},
				func(c *ui.Ctx, h ui.Handle, item string, _, _, _ bool) {
					h.Size(ui.Px(140), ui.Px(24)).Body(func() {
						ui.Text(c, item, text.Style{Size: 12})
					})
				},
				collection.ComboboxOpts[string]{
					Label:     "Search",
					Style:     text.Style{Size: 13},
					TextColor: &tc,
				},
			).Size(ui.Px(140), ui.Px(34)).Pad(ui.Edge{Left: 10, Right: 10}).Bg(ui.Hex(0xFFFFFF))
		})
	}, uitest.TestViewOptions{Width: 160, Height: 80, Scale: 1, Backend: "software"})
	if err != nil {
		t.Fatalf("NewTestView: %v", err)
	}
	defer tv.Close()
	tv.StepFrame(0)

	tv.SendEvent(input.SurfaceEvent{Kind: input.PointerDown, X: 40, Y: 16, Button: 0, Clicks: 1})
	tv.SendEvent(input.SurfaceEvent{Kind: input.PointerUp, X: 40, Y: 16, Button: 0})
	tv.StepFrame(16 * time.Millisecond)

	st := tv.Harness.TextInputState()
	if !st.Active || st.Client == nil {
		t.Fatal("expected Combobox TextInput focused")
	}
	st.Client.ReplaceText(nil, "Alex Zhouasdfsdfs事实上是事实再多打一点文字")
	tv.StepFrame(16 * time.Millisecond)

	// Text/caret must stay clipped inside the padded area [10..130] and never bleed into padding.
	w, _, pix := tv.Readback()
	foundRed := false
	for y := 0; y < 34; y++ {
		for x := 0; x < 140; x++ {
			off := (y*w + x) * 4
			r, g, b := pix[off], pix[off+1], pix[off+2]
			if r > 180 && g < 100 && b < 100 && x >= 10 && x <= 130 {
				foundRed = true
			}
			if (x < 9 || x >= 131) && (r < 240 || g < 240 || b < 240) {
				t.Fatalf("Combobox input bled into horizontal padding at (%d,%d): rgb=(%d,%d,%d)", x, y, r, g, b)
			}
		}
	}
	if !foundRed {
		t.Fatal("expected visible Combobox text/caret pixels inside padded viewport")
	}
}
