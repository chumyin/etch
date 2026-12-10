package edit_test

import (
	"testing"
	"time"

	"github.com/ekesti/etch/gfx/geom"
	"github.com/ekesti/etch/gfx/scene"
	"github.com/ekesti/etch/gfx/text"
	"github.com/ekesti/etch/kit/edit"
	"github.com/ekesti/etch/sys/input"
	"github.com/ekesti/etch/ui"
	"github.com/ekesti/etch/ui/uitest"
)

func TestTextInputUTF16IMEClipboardUndoWordNavAndZeroParentRebuild(t *testing.T) {
	t.Parallel()
	val := ui.NewState("")
	var submitted, clipBuf string
	var canceled int
	var changes []string
	var fieldKey ui.NodeKey
	builds := 0

	tv, err := uitest.NewTestView(func(c *ui.Ctx) {
		builds++
		ui.Box(c).Size(ui.Fill, ui.Fill).Body(func() {
			var h ui.Handle
			ui.Key(c, "search", func() {
				h = edit.TextInput(c, val, edit.TextInputOpts{
					Purpose:        input.TextPurposeSearch,
					Placeholder:    "Search...",
					Style:          text.Style{Size: 14},
					Label:          "Search",
					Description:    "Filter items",
					TestID:         "search-input",
					OnChange:       func(s string) { changes = append(changes, s) },
					OnSubmit:       func(s string) { submitted = s },
					OnCancel:       func() { canceled++ },
					ReadClipboard:  func() string { return clipBuf },
					WriteClipboard: func(s string) { clipBuf = s },
				}).Size(ui.Px(260), ui.Px(36)).PadXY(10, 8)
			})
			fieldKey = h.Key()
		})
	}, uitest.TestViewOptions{Width: 320, Height: 80, Scale: 1, Backend: "software"})
	if err != nil {
		t.Fatalf("NewTestView: %v", err)
	}
	defer tv.Close()
	tv.StepFrame(0)

	if fieldKey == 0 {
		t.Fatal("returned Handle key = 0, want non-zero")
	}

	tv.Harness.SetAccessibility(true)
	tv.StepFrame(0)
	if tree, _ := tv.Harness.AccessTree(); tree != nil {
		found := false
		for _, n := range tree.Nodes {
			if n.Role == input.RoleTextField && n.Label == "Search" && n.TestID == "search-input" && n.States&input.AccessSearch != 0 {
				found = true
				break
			}
		}
		if !found {
			t.Fatalf("expected RoleTextField AccessSearch node, got %+v", tree.Nodes)
		}
	}

	tv.View.Focus(fieldKey)
	st := tv.Harness.TextInputState()
	if !st.Active {
		t.Fatal("expected TextInput to become active on Focus")
	}

	// IME composition -> commit "😀hi"
	st.Client.SetMarkedText(nil, "ni", input.TextRange{Start: 2, End: 2})
	if mr, ok := st.Client.MarkedRange(); !ok || mr != (input.TextRange{Start: 0, End: 2}) {
		t.Fatalf("MarkedRange = %+v (ok=%v), want 0..2", mr, ok)
	}
	st.Client.ReplaceText(nil, "😀hi")
	if val.Peek() != "😀hi" {
		t.Fatalf("val after IME commit = %q, want 😀hi", val.Peek())
	}

	// Shift+Left selection & copy
	tv.SendEvent(input.SurfaceEvent{Kind: input.KeyPressed, Key: input.KeyLeft})
	tv.SendEvent(input.SurfaceEvent{Kind: input.KeyPressed, Key: input.KeyLeft, Mods: input.ModShift})
	tv.SendEvent(input.SurfaceEvent{Kind: input.KeyPressed, Key: input.KeyC, Mods: input.ModSuper})
	if clipBuf != "h" {
		t.Fatalf("clipboard copy = %q, want %q", clipBuf, "h")
	}

	// Home + Delete surrogate deletes whole '😀'.
	tv.SendEvent(input.SurfaceEvent{Kind: input.KeyPressed, Key: input.KeyHome})
	tv.SendEvent(input.SurfaceEvent{Kind: input.KeyPressed, Key: input.KeyDelete})
	if val.Peek() != "hi" {
		t.Fatalf("after Home+Delete surrogate rune val = %q, want %q", val.Peek(), "hi")
	}

	// Paste + Submit + Cancel
	tv.SendEvent(input.SurfaceEvent{Kind: input.KeyPressed, Key: input.KeyV, Mods: input.ModSuper})
	tv.SendEvent(input.SurfaceEvent{Kind: input.KeyPressed, Key: input.KeyEnter})
	if submitted != "hhi" {
		t.Fatalf("OnSubmit = %q, want %q", submitted, "hhi")
	}
	tv.SendEvent(input.SurfaceEvent{Kind: input.KeyPressed, Key: input.KeyEscape})
	if canceled != 1 {
		t.Fatalf("OnCancel count = %d, want 1", canceled)
	}

	// Steady typing must not rebuild parent scope.
	buildsBeforeSteady := builds
	st.Client.ReplaceText(nil, "abc")
	tv.StepFrame(16 * time.Millisecond)
	if builds != buildsBeforeSteady {
		t.Fatalf("steady TextInput typing rebuilt root (%d -> %d)", buildsBeforeSteady, builds)
	}

	// Undo / Redo via Cmd+Z / Cmd+Shift+Z.
	// Caret after Paste("h") at Home was at index 1 ("h|hi"), so "abc" made "habchi".
	tv.SendEvent(input.SurfaceEvent{Kind: input.KeyPressed, Key: input.KeyZ, Mods: input.ModSuper})
	if val.Peek() != "hhi" {
		t.Fatalf("after Cmd+Z, val = %q, want %q", val.Peek(), "hhi")
	}
	tv.SendEvent(input.SurfaceEvent{Kind: input.KeyPressed, Key: input.KeyZ, Mods: input.ModSuper | input.ModShift})
	if val.Peek() != "habchi" {
		t.Fatalf("after Cmd+Shift+Z, val = %q, want %q", val.Peek(), "habchi")
	}

	// Word navigation & Alt+Backspace word delete.
	tv.SendEvent(input.SurfaceEvent{Kind: input.KeyPressed, Key: input.KeyA, Mods: input.ModSuper})
	st.Client.ReplaceText(nil, "one two three")
	tv.SendEvent(input.SurfaceEvent{Kind: input.KeyPressed, Key: input.KeyLeft, Mods: input.ModAlt})
	tv.SendEvent(input.SurfaceEvent{Kind: input.KeyPressed, Key: input.KeyBackspace, Mods: input.ModAlt})
	if val.Peek() != "one three" {
		t.Fatalf("after Alt+Left + Alt+Backspace, val = %q, want %q", val.Peek(), "one three")
	}

	// External clear via val.Set("") syncs cleanly back to empty buffer.
	val.Set("")
	tv.StepFrame(16 * time.Millisecond)
	if st.Client.Selection().Range != (input.TextRange{}) {
		t.Fatalf("expected reset selection after external clear, got %+v", st.Client.Selection())
	}
	_ = changes
}

func TestTextInputBackspaceDoesNotSwallowNextTextInput(t *testing.T) {
	t.Parallel()
	val := ui.NewState("")
	var fieldKey ui.NodeKey
	tv, err := uitest.NewTestView(func(c *ui.Ctx) {
		fieldKey = edit.TextInput(c, val, edit.TextInputOpts{}).
			Size(ui.Px(200), ui.Px(30)).
			Key()
	}, uitest.TestViewOptions{Width: 240, Height: 60, Scale: 1, Backend: "software"})
	if err != nil {
		t.Fatalf("NewTestView: %v", err)
	}
	defer tv.Close()
	tv.StepFrame(0)
	tv.View.Focus(fieldKey)

	steps := []struct {
		ev   input.SurfaceEvent
		want string
	}{
		{input.SurfaceEvent{Kind: input.TextInput, Text: "a"}, "a"},
		{input.SurfaceEvent{Kind: input.KeyPressed, Key: input.KeyBackspace}, ""},
		{input.SurfaceEvent{Kind: input.TextInput, Text: "b"}, "b"},
		{input.SurfaceEvent{Kind: input.KeyPressed, Key: input.KeyBackspace}, ""},
		{input.SurfaceEvent{Kind: input.TextInput, Text: "c"}, "c"},
	}
	for i, s := range steps {
		tv.SendEvent(s.ev)
		if got := val.Peek(); got != s.want {
			t.Fatalf("step %d (%+v): val = %q, want %q", i, s.ev, got, s.want)
		}
	}
}

func TestTextInputPointerClickDoubleTripleAndDragSelect(t *testing.T) {
	t.Parallel()
	val := ui.NewState("hello world")
	var fieldKey ui.NodeKey
	var lastRender edit.TextInputRenderState

	tv, err := uitest.NewTestView(func(c *ui.Ctx) {
		fieldKey = edit.TextInput(c, val, edit.TextInputOpts{
			Style: text.Style{Size: 14},
			Render: func(c *ui.Ctx, st edit.TextInputRenderState) {
				lastRender = st
				ui.Text(c, st.DisplayText, text.Style{Size: 14})
			},
		}).Size(ui.Px(260), ui.Px(36)).PadXY(10, 8).Key()
	}, uitest.TestViewOptions{Width: 300, Height: 80, Scale: 1, Backend: "software"})
	if err != nil {
		t.Fatalf("NewTestView: %v", err)
	}
	defer tv.Close()
	tv.StepFrame(0)

	// Focus first to inspect shaped BoundsForRange in window coords.
	tv.View.Focus(fieldKey)
	st := tv.Harness.TextInputState()
	r1, _, ok1 := st.Client.BoundsForRange(input.TextRange{Start: 1, End: 1})
	r2, _, ok2 := st.Client.BoundsForRange(input.TextRange{Start: 9, End: 9})
	if !ok1 || !ok2 {
		t.Fatal("BoundsForRange failed")
	}

	// Single click inside already-focused field moves caret near offset 1.
	tv.View.Blur()
	tv.SendEvent(input.SurfaceEvent{Kind: input.PointerMove, X: r1.X, Y: r1.Y + r1.H*0.5})
	tv.SendEvent(input.SurfaceEvent{Kind: input.PointerDown, X: r1.X, Y: r1.Y + r1.H*0.5, Button: 0, Clicks: 1})
	tv.SendEvent(input.SurfaceEvent{Kind: input.PointerUp, X: r1.X, Y: r1.Y + r1.H*0.5, Button: 0})
	if !tv.View.IsFocused(fieldKey) {
		t.Fatal("expected PointerDown to focus TextInput")
	}
	if sel := st.Client.Selection().Range; sel.Start != 1 || sel.End != 1 {
		t.Fatalf("single click sel = %+v, want 1..1", sel)
	}

	// Click inside already-focused field at offset 9 moves caret to 9.
	tv.SendEvent(input.SurfaceEvent{Kind: input.PointerMove, X: r2.X, Y: r2.Y + r2.H*0.5})
	tv.SendEvent(input.SurfaceEvent{Kind: input.PointerDown, X: r2.X, Y: r2.Y + r2.H*0.5, Button: 0, Clicks: 1})
	tv.SendEvent(input.SurfaceEvent{Kind: input.PointerUp, X: r2.X, Y: r2.Y + r2.H*0.5, Button: 0})
	if sel := st.Client.Selection().Range; sel.Start != 9 || sel.End != 9 {
		t.Fatalf("click inside already-focused sel = %+v, want 9..9", sel)
	}

	// Drag with SetCapture from offset 1 to offset 9 extends selection.
	tv.SendEvent(input.SurfaceEvent{Kind: input.PointerMove, X: r1.X, Y: r1.Y + r1.H*0.5})
	tv.SendEvent(input.SurfaceEvent{Kind: input.PointerDown, X: r1.X, Y: r1.Y + r1.H*0.5, Button: 0, Clicks: 1})
	tv.SendEvent(input.SurfaceEvent{Kind: input.PointerMove, X: r2.X, Y: r2.Y + r2.H*0.5})
	tv.SendEvent(input.SurfaceEvent{Kind: input.PointerUp, X: r2.X, Y: r2.Y + r2.H*0.5, Button: 0})
	if got := lastRender.Buffer.SelectedText(); got != "ello wor" {
		t.Fatalf("drag SelectedText = %q, want %q", got, "ello wor")
	}

	// Double-click selects word "hello".
	tv.SendEvent(input.SurfaceEvent{Kind: input.PointerDown, X: r1.X, Y: r1.Y + r1.H*0.5, Button: 0, Clicks: 2})
	tv.SendEvent(input.SurfaceEvent{Kind: input.PointerUp, X: r1.X, Y: r1.Y + r1.H*0.5, Button: 0})
	if got := lastRender.Buffer.SelectedText(); got != "hello" {
		t.Fatalf("double-click SelectedText = %q, want %q", got, "hello")
	}

	// Triple-click selects all.
	tv.SendEvent(input.SurfaceEvent{Kind: input.PointerDown, X: r1.X, Y: r1.Y + r1.H*0.5, Button: 0, Clicks: 3})
	tv.SendEvent(input.SurfaceEvent{Kind: input.PointerUp, X: r1.X, Y: r1.Y + r1.H*0.5, Button: 0})
	if got := lastRender.Buffer.SelectedText(); got != "hello world" {
		t.Fatalf("triple-click SelectedText = %q, want %q", got, "hello world")
	}
}

func TestTextInputPasswordAndAccessActions(t *testing.T) {
	t.Parallel()
	val := ui.NewState("secret")
	var clipBuf string
	var fieldKey ui.NodeKey

	tv, err := uitest.NewTestView(func(c *ui.Ctx) {
		fieldKey = edit.TextInput(c, val, edit.TextInputOpts{
			Password:       true,
			Label:          "Password",
			Invalid:        true,
			WriteClipboard: func(s string) { clipBuf = s },
		}).Size(ui.Px(200), ui.Px(32)).Key()
	}, uitest.TestViewOptions{Width: 240, Height: 60, Scale: 1, Backend: "software"})
	if err != nil {
		t.Fatalf("NewTestView: %v", err)
	}
	defer tv.Close()
	tv.Harness.SetAccessibility(true)
	tv.StepFrame(0)

	tree, _ := tv.Harness.AccessTree()
	if tree == nil {
		t.Fatal("expected AccessTree")
	}
	var pwNode input.AccessNode
	found := false
	for _, n := range tree.Nodes {
		if n.Role == input.RoleTextField && n.Label == "Password" {
			pwNode = n
			found = true
			break
		}
	}
	if !found {
		t.Fatalf("expected Password RoleTextField, got %+v", tree.Nodes)
	}
	if pwNode.States&(input.AccessPassword|input.AccessInvalid) != (input.AccessPassword | input.AccessInvalid) {
		t.Fatalf("unexpected States = %v", pwNode.States)
	}
	if pwNode.Value != "••••••" {
		t.Fatalf("password AccessNode.Value = %q, want masked bullets", pwNode.Value)
	}

	// Copy on password field must not leak plaintext to clipboard.
	tv.View.Focus(fieldKey)
	tv.SendEvent(input.SurfaceEvent{Kind: input.KeyPressed, Key: input.KeyA, Mods: input.ModSuper})
	tv.SendEvent(input.SurfaceEvent{Kind: input.KeyPressed, Key: input.KeyC, Mods: input.ModSuper})
	if clipBuf != "" {
		t.Fatalf("password copy leaked %q", clipBuf)
	}

	// AccessSetValue, AccessSelectText, AccessInsertText actions.
	tv.SendEvent(input.SurfaceEvent{Kind: input.AccessAction, ID: pwNode.ID, Action: input.AccessSetValue, Text: "hunter2"})
	if val.Peek() != "hunter2" {
		t.Fatalf("AccessSetValue -> %q, want hunter2", val.Peek())
	}
	tv.SendEvent(input.SurfaceEvent{Kind: input.AccessAction, ID: pwNode.ID, Action: input.AccessSelectText, From: 0, To: 6})
	tv.SendEvent(input.SurfaceEvent{Kind: input.AccessAction, ID: pwNode.ID, Action: input.AccessInsertText, Text: "pw"})
	if val.Peek() != "pw2" {
		t.Fatalf("AccessSelectText+AccessInsertText -> %q, want pw2", val.Peek())
	}
}

func TestTextInputOnKeyDownInterceptAndCustomTextLayout(t *testing.T) {
	t.Parallel()
	val := ui.NewState("hello")
	buf := edit.NewTextBuffer("hello")
	var intercepted []input.Key
	var fieldKey ui.NodeKey

	tv, err := uitest.NewTestView(func(c *ui.Ctx) {
		fieldKey = edit.TextInput(c, val, edit.TextInputOpts{
			Buffer: buf,
			Style:  text.Style{Size: 14},
			OnKeyDown: func(ev *ui.InputEvent) {
				intercepted = append(intercepted, ev.Key)
				if ev.Key == input.KeyUp || ev.Key == input.KeyTab {
					ev.StopPropagation()
				}
			},
			Render: func(c *ui.Ctx, st edit.TextInputRenderState) {
				ui.RichText(c, ui.TextSpan{Text: st.DisplayText}).
					TextStyle(ui.TextStyle{Size: 14}).
					OnLayout(func(bounds, _ geom.RectF) {
						if st.OnTextLayout != nil {
							st.OnTextLayout(bounds)
						}
					})
			},
		}).Size(ui.Px(200), ui.Px(32)).PadXY(8, 6).Key()
	}, uitest.TestViewOptions{Width: 240, Height: 60, Scale: 1, Backend: "software"})
	if err != nil {
		t.Fatalf("NewTestView: %v", err)
	}
	defer tv.Close()
	tv.StepFrame(0)

	tv.View.Focus(fieldKey)
	st := tv.Harness.TextInputState()
	// KeyUp handled in OnKeyDown must not be swallowed into Home by TextInput.
	buf.SetSelectionRunes(3, 3)
	tv.SendEvent(input.SurfaceEvent{Kind: input.KeyPressed, Key: input.KeyUp})
	if st.Client.Selection().Caret() != 3 {
		t.Fatalf("expected KeyUp intercepted by OnKeyDown to leave caret at 3, got %d", st.Client.Selection().Caret())
	}
	// KeyTab handled in OnKeyDown must not move focus away from field.
	tv.SendEvent(input.SurfaceEvent{Kind: input.KeyPressed, Key: input.KeyTab})
	if !tv.View.IsFocused(fieldKey) {
		t.Fatal("expected KeyTab intercepted by OnKeyDown to keep focus on TextInput")
	}
	// Click inside custom OnTextLayout bounds positions caret accurately near end of "hello".
	tv.SendEvent(input.SurfaceEvent{Kind: input.PointerMove, X: 90, Y: 16})
	tv.SendEvent(input.SurfaceEvent{Kind: input.PointerDown, X: 90, Y: 16, Button: 0, Clicks: 1})
	tv.SendEvent(input.SurfaceEvent{Kind: input.PointerUp, X: 90, Y: 16, Button: 0})
	if got := st.Client.Selection().Caret(); got != 5 {
		t.Fatalf("expected click at end of custom RichText to set caret=5, got %d (intercepted=%v)", got, intercepted)
	}
}

func TestTextInputClipsVerticallyCentersAndExposesScrollX(t *testing.T) {
	t.Parallel()
	val := ui.NewState("")
	var fieldKey ui.NodeKey
	var lastScrollX float32
	var textBounds geom.RectF

	tv, err := uitest.NewTestView(func(c *ui.Ctx) {
		fieldKey = edit.TextInput(c, val, edit.TextInputOpts{
			Style: text.Style{Size: 14},
			Render: func(c *ui.Ctx, st edit.TextInputRenderState) {
				lastScrollX = st.ScrollX
				ui.Text(c, st.DisplayText, text.Style{Size: 14}).
					NoWrap().
					TranslateX(-st.ScrollX).
					OnLayout(func(bounds, _ geom.RectF) {
						textBounds = bounds
						if st.OnTextLayout != nil {
							st.OnTextLayout(bounds)
						}
					})
			},
		}).Size(ui.Px(100), ui.Px(40)).Key()
	}, uitest.TestViewOptions{Width: 160, Height: 60, Scale: 1, Backend: "software"})
	if err != nil {
		t.Fatalf("NewTestView: %v", err)
	}
	defer tv.Close()
	tv.StepFrame(0)

	// Centered vertically inside 40px height: Y > 4 (not top-aligned at Y=0).
	if textBounds.Y <= 4 || textBounds.Y+textBounds.H >= 36 {
		t.Fatalf("expected vertically centered text inside 40px field, got %+v", textBounds)
	}
	tv.View.Focus(fieldKey)
	for _, r := range "0123456789abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ" {
		tv.SendEvent(input.SurfaceEvent{Kind: input.TextInput, Text: string(r)})
	}
	tv.StepFrame(0)
	if lastScrollX <= 0 {
		t.Fatalf("expected overflowing single-line input to expose ScrollX > 0, got %v", lastScrollX)
	}
}

func TestDefaultTextInputPaintsCaretSelectionAndMovesCaretOnArrows(t *testing.T) {
	t.Parallel()
	val := ui.NewState("hello")
	caretCol := ui.RGBA(1, 0, 0.6, 1)
	selCol := ui.RGBA(0.1, 0.9, 0.2, 0.5)
	var fieldKey ui.NodeKey
	parentBuilds := 0

	tv, err := uitest.NewTestView(func(c *ui.Ctx) {
		parentBuilds++
		fieldKey = edit.TextInput(c, val, edit.TextInputOpts{
			Style:          text.Style{Size: 14},
			CaretColor:     caretCol,
			SelectionColor: selCol,
		}).Size(ui.Px(180), ui.Px(32)).PadXY(8, 4).Key()
	}, uitest.TestViewOptions{Width: 220, Height: 60, Scale: 1, Backend: "software"})
	if err != nil {
		t.Fatalf("NewTestView: %v", err)
	}
	defer tv.Close()
	tv.StepFrame(0)

	findItemWithColor := func(target ui.Color) (scene.Item, bool) {
		want := target.Premul()
		ws := tv.View.Surface().WorkScene()
		for _, it := range ws.Items {
			k, _, _ := scene.UnpackItemKind(it.Kind)
			if k != scene.KindRect {
				continue
			}
			d := func(a, b float32) float32 {
				if a > b {
					return a - b
				}
				return b - a
			}
			if d(it.Color0[0], want[0]) < 0.01 && d(it.Color0[1], want[1]) < 0.01 &&
				d(it.Color0[2], want[2]) < 0.01 && d(it.Color0[3], want[3]) < 0.01 {
				return it, true
			}
		}
		return scene.Item{}, false
	}

	if _, ok := findItemWithColor(caretCol); ok {
		t.Fatal("unfocused default TextInput must not paint caret")
	}

	tv.View.Focus(fieldKey)
	tv.StepFrame(0)
	caretEnd, ok := findItemWithColor(caretCol)
	if !ok || caretEnd.Geom[2] < 1.5 || caretEnd.Geom[3] < 12 {
		t.Fatalf("expected visible caret rect when focused, got ok=%v item=%+v", ok, caretEnd)
	}

	buildsBeforeArrows := parentBuilds
	tv.SendEvent(input.SurfaceEvent{Kind: input.KeyPressed, Key: input.KeyLeft})
	tv.StepFrame(0)
	caretPrev, ok := findItemWithColor(caretCol)
	if !ok || caretPrev.Geom[0] >= caretEnd.Geom[0] {
		t.Fatalf("expected KeyLeft to move caret left (%v -> %v)", caretEnd.Geom[0], caretPrev.Geom[0])
	}
	if parentBuilds != buildsBeforeArrows {
		t.Fatalf("caret arrow movement rebuilt parent (%d -> %d)", buildsBeforeArrows, parentBuilds)
	}

	tv.SendEvent(input.SurfaceEvent{Kind: input.KeyPressed, Key: input.KeyLeft, Mods: input.ModShift})
	tv.StepFrame(0)
	selItem, ok := findItemWithColor(selCol)
	if !ok || selItem.Geom[2] <= 0 || selItem.Geom[3] <= 0 {
		t.Fatalf("expected selection highlight rect on Shift+Left, got ok=%v item=%+v", ok, selItem)
	}
}
