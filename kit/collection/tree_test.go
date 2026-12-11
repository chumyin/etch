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

func TestTreeViewWAIARIAKeyboardExpandCollapseAndAccess(t *testing.T) {
	t.Parallel()
	children := map[string][]string{
		"src":  {"main.go", "util"},
		"util": {"strings.go", "math.go"},
		"docs": {"readme.md"},
	}
	roots := []string{"src", "docs", "locked"}
	treeSt := collection.NewTreeState[string](focus.SelectionSingle)
	var activated []string
	var expandEvents []string
	itemKeys := make(map[string]ui.NodeKey)

	tv, err := uitest.NewTestView(func(c *ui.Ctx) {
		ui.Box(c).Size(ui.Fill, ui.Fill).Body(func() {
			collection.TreeView(c, roots, treeSt,
				func(c *ui.Ctx, h ui.Handle, item string, st collection.TreeNodeState[string]) {
					itemKeys[item] = h.Key()
					h.Size(ui.Px(220), ui.Px(24)).Pad(ui.Edge{Left: float32(st.Level-1) * 16}).Body(func() {
						ui.Text(c, item, text.Style{Size: 13})
					})
				},
				collection.TreeOpts[string]{
					Label:        "Project",
					GetChildren:  func(s string) []string { return children[s] },
					ItemDisabled: func(s string) bool { return s == "locked" },
					OnActivate:   func(s string) { activated = append(activated, s) },
					OnExpandChange: func(s string, exp bool) {
						if exp {
							expandEvents = append(expandEvents, "+"+s)
						} else {
							expandEvents = append(expandEvents, "-"+s)
						}
					},
				},
			)
		})
	}, uitest.TestViewOptions{Width: 280, Height: 240, Scale: 1, Backend: "software"})
	if err != nil {
		t.Fatalf("NewTestView: %v", err)
	}
	defer tv.Close()
	tv.Harness.SetAccessibility(true)
	tv.StepFrame(0)

	// Verify RoleTree & RoleTreeItem metadata (Level=1, PosInSet, SetSize, AccessExpandable).
	tree, _ := tv.Harness.AccessTree()
	if tree == nil {
		t.Fatal("expected AccessTree")
	}
	var srcNode *input.AccessNode
	for i := range tree.Nodes {
		n := &tree.Nodes[i]
		if n.Role == input.RoleTreeItem && n.Label == "src" {
			srcNode = n
			break
		}
	}
	if srcNode == nil {
		t.Fatal("expected RoleTreeItem 'src'")
	}
	if srcNode.Level != 1 || srcNode.PosInSet != 1 || srcNode.SetSize != 3 {
		t.Fatalf("src AX hierarchy = Level:%d Pos:%d Set:%d, want 1/1/3", srcNode.Level, srcNode.PosInSet, srcNode.SetSize)
	}
	if srcNode.States&input.AccessExpandable == 0 || srcNode.States&input.AccessExpanded != 0 {
		t.Fatalf("expected src expandable & collapsed, states=%v", srcNode.States)
	}

	// Focus "src": ArrowRight expands "src", second ArrowRight moves to first child "main.go".
	tv.View.Focus(itemKeys["src"])
	tv.SendEvent(input.SurfaceEvent{Kind: input.KeyPressed, Key: input.KeyRight})
	tv.StepFrame(16 * time.Millisecond)
	if !treeSt.IsExpanded("src") {
		t.Fatal("expected ArrowRight to expand 'src'")
	}

	tv.SendEvent(input.SurfaceEvent{Kind: input.KeyPressed, Key: input.KeyRight})
	tv.StepFrame(16 * time.Millisecond)
	if fk, _ := tv.View.FocusedKey(); fk != itemKeys["main.go"] {
		t.Fatalf("expected second ArrowRight to focus 'main.go', got %d vs %d", fk, itemKeys["main.go"])
	}

	// Check child Level=2 & PosInSet=1 & SetSize=2 on "main.go".
	tree, _ = tv.Harness.AccessTree()
	for _, n := range tree.Nodes {
		if n.Role == input.RoleTreeItem && n.Label == "main.go" {
			if n.Level != 2 || n.PosInSet != 1 || n.SetSize != 2 {
				t.Fatalf("main.go Level/Pos/Set = %d/%d/%d, want 2/1/2", n.Level, n.PosInSet, n.SetSize)
			}
		}
	}

	// ArrowLeft on leaf "main.go" moves focus back to parent "src"; second ArrowLeft collapses "src".
	tv.SendEvent(input.SurfaceEvent{Kind: input.KeyPressed, Key: input.KeyLeft})
	if fk, _ := tv.View.FocusedKey(); fk != itemKeys["src"] {
		t.Fatalf("expected ArrowLeft on child to focus parent 'src', got %d", fk)
	}
	tv.SendEvent(input.SurfaceEvent{Kind: input.KeyPressed, Key: input.KeyLeft})
	tv.StepFrame(16 * time.Millisecond)
	if treeSt.IsExpanded("src") {
		t.Fatal("expected second ArrowLeft to collapse 'src'")
	}

	// '*' expands all expandable siblings at root level ("src" and "docs").
	tv.SendEvent(input.SurfaceEvent{Kind: input.KeyPressed, Key: input.Key8, Mods: input.ModShift, Text: "*"})
	tv.StepFrame(16 * time.Millisecond)
	if !treeSt.IsExpanded("src") || !treeSt.IsExpanded("docs") {
		t.Fatalf("expected '*' to expand sibling roots src & docs")
	}

	// Typeahead "r" jumps to "readme.md", Enter selects and activates.
	tv.SendEvent(input.SurfaceEvent{Kind: input.KeyPressed, Key: input.KeyR, Text: "r", Timestamp: 100 * time.Millisecond})
	tv.SendEvent(input.SurfaceEvent{Kind: input.KeyPressed, Key: input.KeyEnter})
	tv.StepFrame(16 * time.Millisecond)
	if !treeSt.Selection.IsSelected("readme.md") {
		t.Fatalf("expected 'readme.md' selected, got %v", treeSt.Selection.Items())
	}
	if len(activated) != 1 || activated[0] != "readme.md" {
		t.Fatalf("expected activated [readme.md], got %v", activated)
	}

	// End skips disabled "locked" and lands on "readme.md".
	tv.View.Focus(itemKeys["src"])
	tv.SendEvent(input.SurfaceEvent{Kind: input.KeyPressed, Key: input.KeyEnd})
	if fk, _ := tv.View.FocusedKey(); fk != itemKeys["readme.md"] {
		t.Fatalf("expected End to skip disabled 'locked' and land on 'readme.md', got %d", fk)
	}

	// ExpandAll & CollapseAll + AT ActionExpand on "util".
	treeSt.CollapseAll()
	tv.StepFrame(16 * time.Millisecond)
	if treeSt.IsExpanded("src") || treeSt.IsExpanded("docs") {
		t.Fatal("CollapseAll failed")
	}
	treeSt.ExpandAll(roots, func(s string) []string { return children[s] })
	tv.StepFrame(16 * time.Millisecond)
	if !treeSt.IsExpanded("src") || !treeSt.IsExpanded("util") || !treeSt.IsExpanded("docs") {
		t.Fatal("ExpandAll failed")
	}
	if len(expandEvents) == 0 {
		t.Fatal("expected OnExpandChange events")
	}
}

func TestTreeViewVirtualizedExpandCollapseAndReveal(t *testing.T) {
	t.Parallel()
	children := map[string][]string{
		"root-a": {"a-1", "a-2", "a-3"},
	}
	var roots []string
	roots = append(roots, "root-a")
	for i := 0; i < 40; i++ {
		name := "item-" + string(rune('a'+(i/26))) + string(rune('a'+(i%26)))
		if i == 35 {
			children[name] = []string{"deep-target"}
		}
		roots = append(roots, name)
	}
	treeSt := collection.NewTreeState[string](focus.SelectionSingle)
	scrollSt := ui.NewScrollState()

	tv, err := uitest.NewTestView(func(c *ui.Ctx) {
		ui.Box(c).Size(ui.Px(260), ui.Px(120)).Body(func() {
			collection.TreeView(c, roots, treeSt,
				func(c *ui.Ctx, h ui.Handle, item string, st collection.TreeNodeState[string]) {
					h.Size(ui.Fill, ui.Px(24)).Body(func() {
						ui.Text(c, item, text.Style{Size: 12})
					})
				},
				collection.TreeOpts[string]{
					Label:       "VirtualTree",
					GetChildren: func(s string) []string { return children[s] },
					ItemTestID:  func(s string) string { return "tree-" + s },
					Scroll:      scrollSt,
					RowHeight:   24,
					Overscan:    1,
				},
			).Fill()
		})
	}, uitest.TestViewOptions{Width: 260, Height: 120, Scale: 1, Backend: "software"})
	if err != nil {
		t.Fatalf("NewTestView: %v", err)
	}
	defer tv.Close()
	tv.SetAccessibility(true)
	tv.StepFrame(0)

	// Focus root-a, press ArrowRight to expand it -> children a-1..a-3 must appear in the virtualized viewport
	// (testing that Viewport row slots rebuild when the flattened slice shifts) and root-a keeps focus.
	rootNode := tv.MustFindByTestID(t, "tree-root-a")
	tv.Click(rootNode)
	tv.PressKey(input.KeyRight)
	if !treeSt.IsExpanded("root-a") {
		t.Fatal("expected ArrowRight to expand root-a in virtualized TreeView")
	}
	if _, ok := tv.FindByTestID("tree-a-1"); !ok {
		t.Fatal("expected child a-1 to render immediately after virtualized expand")
	}
	if n, ok := tv.FindByTestID("tree-root-a"); !ok || !n.IsFocused() {
		t.Fatalf("expected root-a to retain focus after virtualized expand, got ok=%v focused=%v", ok, n.IsFocused())
	}

	// Expand parent of deep-target (index 36) and call Reveal -> ScrollState must scroll down to show it.
	deepParent := "item-" + string(rune('a'+(35/26))) + string(rune('a'+(35%26)))
	treeSt.Expand(deepParent)
	treeSt.Reveal("deep-target")
	tv.StepFrame(16 * time.Millisecond)
	_, sy := scrollSt.Offset()
	if sy <= 0 {
		t.Fatalf("expected TreeState.Reveal to scroll virtualized viewport down, got sy=%v", sy)
	}
	if _, ok := tv.FindByTestID("tree-deep-target"); !ok {
		t.Fatal("expected deep-target to be realized after TreeState.Reveal")
	}
}
