package kit_test

import (
	"testing"
	"time"

	"github.com/ekesti/etch/gfx/text"
	"github.com/ekesti/etch/kit"
	"github.com/ekesti/etch/sys/input"
	"github.com/ekesti/etch/ui"
	"github.com/ekesti/etch/ui/uitest"
)

func TestTextInputUTF16EditingSelectionIMEClipboardAndSubmit(t *testing.T) {
	val := ui.NewState("")
	var submitted string
	var changes []string
	var clipBuf string
	var fieldKey ui.NodeKey
	builds := 0

	tv, err := uitest.NewTestView(func(c *ui.Ctx) {
		builds++
		ui.Box(c).Size(ui.Fill, ui.Fill).Body(func() {
			h := kit.TextInput(c.KeyStr("search"), val, kit.TextInputOpts{
				Purpose:          input.TextPurposeSearch,
				Placeholder:      "Search...",
				Style:            text.Style{Size: 14},
				TextColor:        ui.Hex(0x111827),
				PlaceholderColor: ui.Hex(0x9CA3AF),
				Label:            "Search",
				OnChange:         func(s string) { changes = append(changes, s) },
				OnSubmit:         func(s string) { submitted = s },
				ReadClipboard:    func() string { return clipBuf },
				WriteClipboard:   func(s string) { clipBuf = s },
			}).Size(ui.Px(260), ui.Px(36)).PadXY(10, 8)
			fieldKey = h.Key()
		})
	}, uitest.TestViewOptions{Width: 320, Height: 80, Scale: 1, Backend: "software"})
	if err != nil {
		t.Fatalf("NewTestView: %v", err)
	}
	defer tv.Close()
	tv.StepFrame(0)

	tv.Harness.SetAccessibility(true)
	tv.StepFrame(0)
	if tree, _ := tv.Harness.AccessTree(); tree != nil {
		found := false
		for _, n := range tree.Nodes {
			if n.Role == input.RoleTextField && n.Label == "Search" && n.States&input.AccessSearch != 0 {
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

	// Caret & Shift+Left selection: move left twice (past 'i', 'h'), copy/paste.
	tv.SendEvent(input.SurfaceEvent{Kind: input.KeyPressed, Key: input.KeyLeft})
	tv.SendEvent(input.SurfaceEvent{Kind: input.KeyPressed, Key: input.KeyLeft, Mods: input.ModShift})
	tv.SendEvent(input.SurfaceEvent{Kind: input.KeyPressed, Key: input.KeyC, Mods: input.ModSuper})
	if clipBuf != "h" {
		t.Fatalf("clipboard copy = %q, want %q", clipBuf, "h")
	}

	// Home + Backspace shouldn't delete before 0; End + Delete surrogate safely deletes whole '😀'.
	tv.SendEvent(input.SurfaceEvent{Kind: input.KeyPressed, Key: input.KeyHome})
	tv.SendEvent(input.SurfaceEvent{Kind: input.KeyPressed, Key: input.KeyDelete})
	if val.Peek() != "hi" {
		t.Fatalf("after Home+Delete surrogate rune val = %q, want %q", val.Peek(), "hi")
	}

	// Paste + Submit
	tv.SendEvent(input.SurfaceEvent{Kind: input.KeyPressed, Key: input.KeyV, Mods: input.ModSuper})
	tv.SendEvent(input.SurfaceEvent{Kind: input.KeyPressed, Key: input.KeyEnter})
	if submitted != "hhi" {
		t.Fatalf("OnSubmit = %q, want %q", submitted, "hhi")
	}
	buildsBeforeSteady := builds
	st.Client.ReplaceText(nil, "abc")
	tv.StepFrame(16 * time.Millisecond)
	if builds != buildsBeforeSteady {
		t.Fatalf("steady non-empty TextInput typing rebuilt root (%d -> %d)", buildsBeforeSteady, builds)
	}

	// External clear via val.Set("") syncs cleanly back to empty buffer.
	val.Set("")
	tv.StepFrame(16 * time.Millisecond)
	if st.Client.Selection().Range != (input.TextRange{}) {
		t.Fatalf("expected reset selection after external clear, got %+v", st.Client.Selection())
	}
	_ = changes
}

func TestTextEditStateReadOnly(t *testing.T) {
	val := ui.NewState("locked")
	edit := kit.NewTextEditState("")
	tv, err := uitest.NewTestView(func(c *ui.Ctx) {
		kit.TextInput(c, val, kit.TextInputOpts{
			State:    edit,
			ReadOnly: true,
		}).Size(ui.Px(200), ui.Px(30))
	}, uitest.TestViewOptions{Width: 240, Height: 60, Scale: 1, Backend: "software"})
	if err != nil {
		t.Fatalf("NewTestView: %v", err)
	}
	defer tv.Close()
	tv.StepFrame(0)

	edit.Insert("xyz")
	edit.Backspace()
	edit.DeleteForward()
	if edit.Text() != "locked" || val.Peek() != "locked" {
		t.Fatalf("ReadOnly TextInput mutated to %q / %q", edit.Text(), val.Peek())
	}
}

func TestTextInputBackspaceDoesNotSwallowNextTextInput(t *testing.T) {
	val := ui.NewState("")
	var fieldKey ui.NodeKey
	tv, err := uitest.NewTestView(func(c *ui.Ctx) {
		fieldKey = kit.TextInput(c.KeyStr("field"), val, kit.TextInputOpts{}).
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
