package edit_test

import (
	"testing"
	"time"

	"github.com/ekesti/etch/gfx/geom"
	"github.com/ekesti/etch/gfx/text"
	"github.com/ekesti/etch/kit/edit"
	"github.com/ekesti/etch/sys/input"
	"github.com/ekesti/etch/ui"
	"github.com/ekesti/etch/ui/uitest"
)

func TestTextBufferCJKIMEUndoCancelAndUnmark(t *testing.T) {
	t.Parallel()
	// Replace selection "lo" via multi-step CJK preedit -> single Undo restores "hello" + [3,5].
	b := edit.NewTextBuffer("hello")
	b.SetSelection(3, 5)
	b.SetMarkedText(nil, "n", input.TextRange{Start: 1, End: 1})
	if b.CanUndo() {
		t.Fatal("expected preedit SetMarkedText step 1 not to push undo snapshot")
	}
	b.SetMarkedText(nil, "ni", input.TextRange{Start: 2, End: 2})
	b.SetMarkedText(nil, "你", input.TextRange{Start: 1, End: 1})
	if b.CanUndo() {
		t.Fatal("expected preedit SetMarkedText steps not to pollute undo stack")
	}
	b.ReplaceText(nil, "你好")
	if b.Text() != "hel你好" {
		t.Fatalf("after commit Text=%q, want hel你好", b.Text())
	}
	if !b.Undo() {
		t.Fatal("expected single Undo after IME commit")
	}
	if b.Text() != "hello" || b.Selection().Range != (input.TextRange{Start: 3, End: 5}) {
		t.Fatalf("after Undo: Text=%q Sel=%+v, want hello / 3..5", b.Text(), b.Selection().Range)
	}
	if b.CanUndo() {
		t.Fatal("expected no extra preedit undo entries")
	}

	// Cancel preedit at caret without replacing existing text -> leaves undo stack empty.
	b2 := edit.NewTextBuffer("abc")
	b2.SetMarkedText(nil, "wo", input.TextRange{Start: 2, End: 2})
	b2.SetMarkedText(nil, "", input.TextRange{})
	if b2.Text() != "abc" || b2.CanUndo() {
		t.Fatalf("after canceled IME: Text=%q CanUndo=%v, want abc / false", b2.Text(), b2.CanUndo())
	}

	// UnmarkText commits marked composition into a single undo entry.
	b2.SetMarkedText(nil, "测试", input.TextRange{Start: 2, End: 2})
	if b2.CanUndo() {
		t.Fatal("expected UnmarkText preedit not to push undo before unmark")
	}
	b2.UnmarkText()
	if !b2.Undo() || b2.Text() != "abc" || b2.CanUndo() {
		t.Fatalf("after UnmarkText+Undo: Text=%q CanUndo=%v, want abc / false", b2.Text(), b2.CanUndo())
	}
}

func TestTextInputAndAreaMarkedRectsAndRTLShaper(t *testing.T) {
	t.Parallel()
	valIn := ui.NewState("אבג")
	valArea := ui.NewState("שלום")
	var inMarked, areaMarked []geom.RectF
	var inKey, areaKey ui.NodeKey

	tv, err := uitest.NewTestView(func(c *ui.Ctx) {
		ui.Col(c).Size(ui.Fill, ui.Fill).Body(func() {
			inKey = edit.TextInput(c.KeyStr("in"), valIn, edit.TextInputOpts{
				Dir:   ui.DirRTL,
				Style: text.Style{Family: "system-ui", Size: 16},
				Render: func(c *ui.Ctx, st edit.TextInputRenderState) {
					inMarked = st.MarkedRects
					ui.Text(c, st.DisplayText, text.Style{Family: "system-ui", Size: 16})
				},
			}).Size(ui.Px(240), ui.Px(32)).Key()

			areaKey = edit.TextArea(c.KeyStr("area"), valArea, edit.TextAreaOpts{
				Dir:   ui.DirRTL,
				Style: text.Style{Family: "system-ui", Size: 16},
				Render: func(c *ui.Ctx, st edit.TextAreaRenderState) {
					areaMarked = st.MarkedRects
					ui.Text(c, st.DisplayText, text.Style{Family: "system-ui", Size: 16})
				},
			}).Size(ui.Px(240), ui.Px(80)).Key()
		})
	}, uitest.TestViewOptions{Width: 260, Height: 140, Scale: 1, Backend: "software"})
	if err != nil {
		t.Fatalf("NewTestView: %v", err)
	}
	defer tv.Close()
	tv.StepFrame(0)

	// Verify RTL visual caret movement on TextInput ("אבג", caret starts at end rune=3 on visual left).
	tv.View.Focus(inKey)
	inState := tv.Harness.TextInputState()
	if !inState.Active || inState.Client == nil {
		t.Fatal("expected TextInput focused and active")
	}
	// Right arrow moves from logical end (rune 3, visual left) toward logical start (rune 0, visual right).
	tv.SendEvent(input.SurfaceEvent{Kind: input.KeyPressed, Key: input.KeyRight})
	tv.StepFrame(16 * time.Millisecond)
	sel := inState.Client.Selection()
	if sel.Range.Start >= 3 {
		t.Fatalf("expected RTL KeyRight to move toward logical start (<3), got %+v", sel)
	}

	// MarkedRects populated during SetMarkedText and cleared after ReplaceText.
	inState.Client.SetMarkedText(nil, "你好", input.TextRange{Start: 2, End: 2})
	tv.StepFrame(16 * time.Millisecond)
	if len(inMarked) == 0 || inMarked[0].W <= 0 {
		t.Fatalf("expected non-empty TextInput MarkedRects during preedit, got %+v", inMarked)
	}
	inState.Client.ReplaceText(nil, "你好")
	tv.StepFrame(16 * time.Millisecond)
	if len(inMarked) != 0 {
		t.Fatalf("expected empty TextInput MarkedRects after commit, got %+v", inMarked)
	}

	// Same MarkedRects lifecycle on TextArea.
	tv.View.Focus(areaKey)
	areaState := tv.Harness.TextInputState()
	if !areaState.Active || areaState.Client == nil {
		t.Fatal("expected TextArea focused and active")
	}
	areaState.Client.SetMarkedText(nil, "测试", input.TextRange{Start: 2, End: 2})
	tv.StepFrame(16 * time.Millisecond)
	if len(areaMarked) == 0 || areaMarked[0].W <= 0 {
		t.Fatalf("expected non-empty TextArea MarkedRects during preedit, got %+v", areaMarked)
	}
	areaState.Client.UnmarkText()
	tv.StepFrame(16 * time.Millisecond)
	if len(areaMarked) != 0 {
		t.Fatalf("expected empty TextArea MarkedRects after UnmarkText, got %+v", areaMarked)
	}
}

func TestTextBufferVisualBiDiSelectionCollapseAndGraphemeDelete(t *testing.T) {
	t.Parallel()
	ts := text.New()
	lay := ts.Layout(text.Params{
		Text:       "שלום",
		Style:      text.Style{Family: "system-ui", Size: 16},
		Width:      200,
		RTL:        true,
		KeepSpaces: true,
	})
	b := edit.NewTextBuffer("שלום")
	b.SetLayout(lay, 0, 0, 20)
	b.SetSelection(0, 4)
	// On pure RTL text, rune 4 is visually left and rune 0 is visually right.
	b.MoveLeft(false)
	if b.RuneSelection()[0] != 4 {
		t.Fatalf("MoveLeft collapse on RTL selection landed at rune %d, want 4 (visual left)", b.RuneSelection()[0])
	}
	b.SetSelection(0, 4)
	b.MoveRight(false)
	if b.RuneSelection()[0] != 0 {
		t.Fatalf("MoveRight collapse on RTL selection landed at rune %d, want 0 (visual right)", b.RuneSelection()[0])
	}

	// Grapheme Backspace & DeleteForward across combining mark, ZWJ emoji, and regional flag.
	for _, tc := range []struct {
		name string
		text string
	}{
		{"combining", "ae\u0301b"},
		{"zwj", "a👨‍👩‍👧‍👦b"},
		{"flag", "a🇺🇸b"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			gb := edit.NewTextBuffer(tc.text)
			gb.MoveLeft(false) // before 'b'
			gb.Backspace()     // deletes whole middle grapheme cluster
			if gb.Text() != "ab" {
				t.Fatalf("Backspace on %s: got %q, want %q", tc.name, gb.Text(), "ab")
			}
			gb.SetText(tc.text)
			gb.MoveDocStart(false)
			gb.MoveRight(false) // after 'a'
			gb.DeleteForward()  // deletes whole middle grapheme cluster
			if gb.Text() != "ab" {
				t.Fatalf("DeleteForward on %s: got %q, want %q", tc.name, gb.Text(), "ab")
			}
		})
	}

	// MoveLines inside an active transaction must not close the transaction prematurely.
	mb := edit.NewTextBuffer("ab\ncd")
	mb.Multiline = true
	mb.BeginTransaction()
	mb.MoveLines(-1, false)
	mb.Insert("X")
	if mb.CanUndo() {
		t.Fatal("expected CommitHistory not to flush while transaction is open after MoveLines")
	}
	mb.CommitHistory()
	if !mb.Undo() {
		t.Fatal("expected transaction to commit one undo entry")
	}
	if mb.Text() != "ab\ncd" {
		t.Fatalf("after single Undo of transaction: got %q, want %q", mb.Text(), "ab\ncd")
	}
}
