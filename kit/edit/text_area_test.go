package edit_test

import (
	"testing"
	"time"

	"github.com/ekesti/etch/gfx/text"
	"github.com/ekesti/etch/kit/edit"
	"github.com/ekesti/etch/sys/input"
	"github.com/ekesti/etch/ui"
	"github.com/ekesti/etch/ui/uitest"
)

func TestTextAreaMultilineEnterUpDownTabAndZeroParentRebuild(t *testing.T) {
	t.Parallel()
	val := ui.NewState("alpha beta\nhi\nalpha gamma")
	var submitted string
	var editorKey ui.NodeKey
	var lastRender edit.TextAreaRenderState
	builds := 0

	tv, err := uitest.NewTestView(func(c *ui.Ctx) {
		builds++
		h := edit.TextArea(c, val, edit.TextAreaOpts{
			Style:     text.Style{Size: 14},
			AcceptTab: true,
			Label:     "Notes",
			OnSubmit:  func(s string) { submitted = s },
			Render: func(c *ui.Ctx, st edit.TextAreaRenderState) {
				lastRender = st
				ui.Text(c, st.DisplayText, text.Style{Size: 14})
			},
		}).Size(ui.Px(260), ui.Px(140)).PadAll(8)
		editorKey = h.Key()
	}, uitest.TestViewOptions{Width: 300, Height: 180, Scale: 1, Backend: "software"})
	if err != nil {
		t.Fatalf("NewTestView: %v", err)
	}
	defer tv.Close()
	tv.Harness.SetAccessibility(true)
	tv.StepFrame(0)

	if editorKey == 0 {
		t.Fatal("returned Handle key = 0, want non-zero")
	}

	if tree, _ := tv.Harness.AccessTree(); tree != nil {
		found := false
		for _, n := range tree.Nodes {
			if n.Role == input.RoleTextField && n.Label == "Notes" && n.States&input.AccessMultiline != 0 {
				found = true
				break
			}
		}
		if !found {
			t.Fatalf("expected RoleTextField with AccessMultiline, got %+v", tree.Nodes)
		}
	}
	if len(lastRender.LineBoxes) != 3 {
		t.Fatalf("LineBoxes count = %d, want 3", len(lastRender.LineBoxes))
	}

	tv.View.Focus(editorKey)
	st := tv.Harness.TextInputState()
	if !st.Active {
		t.Fatal("expected TextArea TextInput active on Focus")
	}

	// Caret starts at end (line 2, col 11). Up -> end of "hi" (offset 13). Up -> col ~10 on line 0.
	tv.SendEvent(input.SurfaceEvent{Kind: input.KeyPressed, Key: input.KeyUp})
	if c := st.Client.Selection().Caret(); c != 13 {
		t.Fatalf("after Up to short line, caret = %d, want 13", c)
	}
	tv.SendEvent(input.SurfaceEvent{Kind: input.KeyPressed, Key: input.KeyUp})
	if c := st.Client.Selection().Caret(); c < 8 || c > 10 {
		t.Fatalf("after Up to line 0, caret = %d, expected column preserved near 10", c)
	}

	// Home / End move within current line, not whole document.
	tv.SendEvent(input.SurfaceEvent{Kind: input.KeyPressed, Key: input.KeyHome})
	if c := st.Client.Selection().Caret(); c != 0 {
		t.Fatalf("Home on line 0 caret = %d, want 0", c)
	}
	tv.SendEvent(input.SurfaceEvent{Kind: input.KeyPressed, Key: input.KeyEnd})
	if c := st.Client.Selection().Caret(); c != 10 {
		t.Fatalf("End on line 0 caret = %d, want 10", c)
	}

	// Enter inserts newline; Tab inserts '\t'; Cmd+Enter calls OnSubmit.
	tv.SendEvent(input.SurfaceEvent{Kind: input.KeyPressed, Key: input.KeyEnter})
	tv.SendEvent(input.SurfaceEvent{Kind: input.KeyPressed, Key: input.KeyTab})
	buildsBeforeSteady := builds
	tv.SendEvent(input.SurfaceEvent{Kind: input.TextInput, Text: "mid"})
	tv.StepFrame(16 * time.Millisecond)
	if builds != buildsBeforeSteady {
		t.Fatalf("steady TextArea typing rebuilt parent scope (%d -> %d)", buildsBeforeSteady, builds)
	}
	want := "alpha beta\n\tmid\nhi\nalpha gamma"
	if val.Peek() != want {
		t.Fatalf("after Enter+Tab+text, val = %q, want %q", val.Peek(), want)
	}

	tv.SendEvent(input.SurfaceEvent{Kind: input.KeyPressed, Key: input.KeyEnter, Mods: input.ModSuper})
	if submitted != want {
		t.Fatalf("Cmd+Enter OnSubmit = %q, want %q", submitted, want)
	}
}

func TestTextAreaPointerTripleClickLineSelectAndScroll(t *testing.T) {
	t.Parallel()
	val := ui.NewState("line zero\nline one\nline two\nline three\nline four\nline five\nline six")
	sc := ui.NewScrollState()
	var editorKey ui.NodeKey
	var lastRender edit.TextAreaRenderState

	tv, err := uitest.NewTestView(func(c *ui.Ctx) {
		editorKey = edit.TextArea(c, val, edit.TextAreaOpts{
			Style:  text.Style{Size: 14},
			Scroll: sc,
			Render: func(c *ui.Ctx, st edit.TextAreaRenderState) {
				lastRender = st
				ui.Text(c, st.DisplayText, text.Style{Size: 14})
			},
		}).Size(ui.Px(220), ui.Px(60)).PadAll(4).Key()
	}, uitest.TestViewOptions{Width: 260, Height: 100, Scale: 1, Backend: "software"})
	if err != nil {
		t.Fatalf("NewTestView: %v", err)
	}
	defer tv.Close()
	tv.StepFrame(0)

	tv.View.Focus(editorKey)
	st := tv.Harness.TextInputState()

	// Triple-click on line 1 ("line one", starting at rune/UTF-16 offset 10) selects only line 1.
	r, _, ok := st.Client.BoundsForRange(input.TextRange{Start: 12, End: 12})
	if !ok {
		t.Fatal("BoundsForRange failed")
	}
	tv.SendEvent(input.SurfaceEvent{Kind: input.PointerMove, X: r.X, Y: r.Y + r.H*0.5})
	tv.SendEvent(input.SurfaceEvent{Kind: input.PointerDown, X: r.X, Y: r.Y + r.H*0.5, Button: 0, Clicks: 3})
	tv.SendEvent(input.SurfaceEvent{Kind: input.PointerUp, X: r.X, Y: r.Y + r.H*0.5, Button: 0})
	if got := lastRender.Buffer.SelectedText(); got != "line one" {
		t.Fatalf("triple-click SelectedText = %q, want %q", got, "line one")
	}

	// PageDown from start scrolls viewport to keep bottom lines visible.
	tv.SendEvent(input.SurfaceEvent{Kind: input.KeyPressed, Key: input.KeyHome, Mods: input.ModSuper})
	tv.SendEvent(input.SurfaceEvent{Kind: input.KeyPressed, Key: input.KeyPageDown})
	tv.SendEvent(input.SurfaceEvent{Kind: input.KeyPressed, Key: input.KeyPageDown})
	tv.SendEvent(input.SurfaceEvent{Kind: input.KeyPressed, Key: input.KeyEnd, Mods: input.ModSuper})
	tv.StepFrame(16 * time.Millisecond)
	_, sy := sc.Offset()
	if sy <= 0 {
		t.Fatalf("expected vertical scroll offset > 0 after moving to bottom, got %.2f", sy)
	}

	// Accessibility LineBoxes are populated on TextArea when AT is active.
	tv.Harness.SetAccessibility(true)
	tv.StepFrame(16 * time.Millisecond)
	tree, _ := tv.Harness.AccessTree()
	if tree == nil {
		t.Fatal("expected AccessTree")
	}
	var taNode *input.AccessNode
	for i := range tree.Nodes {
		if tree.Nodes[i].Role == input.RoleTextField {
			taNode = &tree.Nodes[i]
			break
		}
	}
	if taNode == nil || len(taNode.LineBoxes) < 2 {
		t.Fatalf("expected TextArea LineBoxes >= 2, got %+v", taNode)
	}
}

func TestTextAreaTextScaleAndAccessToggleSync(t *testing.T) {
	t.Parallel()
	val := ui.NewState("alpha beta\ngamma delta")
	var lastRender edit.TextAreaRenderState

	tv, err := uitest.NewTestView(func(c *ui.Ctx) {
		edit.TextArea(c, val, edit.TextAreaOpts{
			Style: text.Style{Size: 14},
			Label: "ScaledNotes",
			Render: func(c *ui.Ctx, st edit.TextAreaRenderState) {
				lastRender = st
				ui.Text(c, st.DisplayText, text.Style{Size: 14})
			},
		}).Size(ui.Px(220), ui.Px(120)).PadAll(6)
	}, uitest.TestViewOptions{Width: 260, Height: 160, Scale: 1, Backend: "software"})
	if err != nil {
		t.Fatalf("NewTestView: %v", err)
	}
	defer tv.Close()
	tv.StepFrame(0)
	baseCaretH := lastRender.CaretRect.H
	if baseCaretH <= 0 {
		t.Fatalf("expected positive base CaretRect.H, got %v", baseCaretH)
	}

	// Typing while AT is OFF leaves AccessTree nil and keeps CaretRect unscaled.
	tv.SendEvent(input.SurfaceEvent{Kind: input.PointerDown, X: 20, Y: 20, Button: 0})
	tv.SendEvent(input.SurfaceEvent{Kind: input.PointerUp, X: 20, Y: 20, Button: 0})
	tv.SendEvent(input.SurfaceEvent{Kind: input.TextInput, Text: "x"})
	tv.StepFrame(16 * time.Millisecond)
	if tree, _ := tv.Harness.AccessTree(); tree != nil {
		t.Fatalf("expected nil AccessTree while AT is off, got %+v", tree)
	}

	// Changing TextScale to 1.5x updates CaretRect height and triggers LineBoxes when AT turns ON.
	tv.SetTextScale(1.5)
	tv.SetAccessibility(true)
	if lastRender.CaretRect.H <= baseCaretH*1.3 {
		t.Fatalf("expected CaretRect.H to scale with TextScale=1.5: base=%.2f scaled=%.2f", baseCaretH, lastRender.CaretRect.H)
	}
	tree, _ := tv.Harness.AccessTree()
	if tree == nil {
		t.Fatal("expected non-nil AccessTree after SetAccessibility(true)")
	}
	var taNode *input.AccessNode
	for i := range tree.Nodes {
		if tree.Nodes[i].Role == input.RoleTextField && tree.Nodes[i].Label == "ScaledNotes" {
			taNode = &tree.Nodes[i]
			break
		}
	}
	if taNode == nil || len(taNode.LineBoxes) < 2 {
		t.Fatalf("expected scaled TextArea LineBoxes >= 2, got %+v", taNode)
	}
	if taNode.LineBoxes[0].Bounds.H <= baseCaretH*1.3 {
		t.Fatalf("expected AX LineBox[0].Bounds.H scaled >= %.2f, got %.2f", baseCaretH*1.3, taNode.LineBoxes[0].Bounds.H)
	}
}

func TestTextAreaDefaultPaintBlinkCommandsAndContextMenu(t *testing.T) {
	t.Parallel()
	val := ui.NewState("alpha\nbeta")
	caretCol := ui.RGBA(0.9, 0.1, 0.5, 1)
	selCol := ui.RGBA(0.2, 0.6, 0.9, 0.4)
	clipBuf := "gamma"
	var areaKey ui.NodeKey

	tv, err := uitest.NewTestView(func(c *ui.Ctx) {
		areaKey = edit.TextArea(c, val, edit.TextAreaOpts{
			Style:          text.Style{Size: 14},
			CaretColor:     caretCol,
			SelectionColor: selCol,
			ReadClipboard:  func() string { return clipBuf },
			WriteClipboard: func(s string) { clipBuf = s },
		}).Size(ui.Px(200), ui.Px(100)).PadAll(6).Key()
	}, uitest.TestViewOptions{Width: 240, Height: 160, Scale: 1, Backend: "software"})
	if err != nil {
		t.Fatalf("NewTestView: %v", err)
	}
	defer tv.Close()
	tv.Harness.SetAccessibility(true)
	tv.StepFrame(0)

	if _, ok := findSceneRectByColor(tv, caretCol); ok {
		t.Fatal("unfocused default TextArea must not paint caret")
	}

	tv.View.Focus(areaKey)
	tv.StepFrame(0)
	if _, ok := findSceneRectByColor(tv, caretCol); !ok {
		t.Fatal("focused default TextArea should paint caret")
	}

	// Caret blinks off after 530ms and resets on command.
	tv.StepFrame(540 * time.Millisecond)
	if _, ok := findSceneRectByColor(tv, caretCol); ok {
		t.Fatal("expected TextArea caret to blink off after 530ms")
	}

	tv.SendEvent(input.SurfaceEvent{Kind: input.SurfaceCommand, Text: "selectAll"})
	tv.StepFrame(0)
	if _, ok := findSceneRectByColor(tv, selCol); !ok {
		t.Fatal("expected TextArea selection highlight after selectAll command")
	}
	if out := tv.SendEvent(input.SurfaceEvent{Kind: input.SurfaceCommandEnabled, Text: "copy"}); out != input.OutcomeHandled {
		t.Fatalf("SurfaceCommandEnabled(copy) = %v, want OutcomeHandled", out)
	}

	// Right-click context menu Copy works on TextArea.
	clipBuf = ""
	tv.SendEvent(input.SurfaceEvent{Kind: input.PointerDown, X: 30, Y: 30, Button: input.ButtonSecondary})
	tv.SendEvent(input.SurfaceEvent{Kind: input.PointerUp, X: 30, Y: 30, Button: input.ButtonSecondary})
	tv.StepFrame(16 * time.Millisecond)
	copyItem, ok := tv.FindByRole(input.RoleMenuItem, "Copy")
	if !ok {
		t.Fatal("expected TextArea right-click context menu with Copy item")
	}
	tv.Click(copyItem)
	tv.StepFrame(16 * time.Millisecond)
	if clipBuf != "alpha\nbeta" {
		t.Fatalf("after context menu Copy, clipBuf=%q, want %q", clipBuf, "alpha\nbeta")
	}
}
