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

func TestUseTextBufferPersistenceAndNilCtx(t *testing.T) {
	t.Parallel()
	nilBuf := edit.UseTextBuffer(nil, "detached")
	if nilBuf == nil || nilBuf.Text() != "detached" {
		t.Fatalf("UseTextBuffer(nil, ...) = %v, want text \"detached\"", nilBuf)
	}
	nilBuf.Insert("!")
	if nilBuf.Text() != "detached!" {
		t.Fatalf("UseTextBuffer(nil, ...) after Insert = %q, want \"detached!\"", nilBuf.Text())
	}

	tick := ui.NewState(0)
	var first *edit.TextBuffer
	var builds int

	tv, err := uitest.NewTestView(func(c *ui.Ctx) {
		_ = tick.Get(c)
		builds++
		buf := edit.UseTextBuffer(c, "hello")
		if builds == 1 {
			first = buf
		} else if buf != first {
			t.Fatalf("UseTextBuffer returned new instance across rebuild")
		}
		ui.Box(c).Size(ui.Px(40), ui.Px(40))
	}, uitest.TestViewOptions{Width: 80, Height: 80, Scale: 1, Backend: "software"})
	if err != nil {
		t.Fatalf("NewTestView: %v", err)
	}
	defer tv.Close()
	tv.StepFrame(0)

	if first.Text() != "hello" {
		t.Fatalf("initial text = %q, want \"hello\"", first.Text())
	}
	first.Insert(" world")

	tick.Set(1)
	tv.StepFrame(16 * time.Millisecond)

	if builds < 2 {
		t.Fatalf("expected rebuild after tick.Set, got builds=%d", builds)
	}
	if first.Text() != "hello world" {
		t.Fatalf("UseTextBuffer text lost across rebuild: %q", first.Text())
	}
}

func TestTextInputModifiedEnterAllowsShortcutAndPreservesShift(t *testing.T) {
	t.Parallel()
	mods := []struct {
		name string
		mod  input.Modifiers
	}{
		{"ModPrimary", input.ModPrimary},
		{"ModCtrl", input.ModCtrl},
		{"ModSuper", input.ModSuper},
		{"ModAlt", input.ModAlt},
	}

	for _, tc := range mods {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			val := ui.NewState("abc")
			var fieldKey ui.NodeKey
			submits := 0
			shortcutHits := 0

			tv, err := uitest.NewTestView(func(c *ui.Ctx) {
				ui.OnWindowShortcut(c, input.KeyEnter, tc.mod, func() {
					shortcutHits++
				}, ui.ShortcutOpts{AllowInTextInput: true})
				fieldKey = edit.TextInput(c, val, edit.TextInputOpts{
					Style: text.Style{Size: 13},
					OnSubmit: func(string) {
						submits++
					},
				}).Size(ui.Px(160), ui.Px(32)).Key()
			}, uitest.TestViewOptions{Width: 200, Height: 60, Scale: 1, Backend: "software"})
			if err != nil {
				t.Fatalf("NewTestView: %v", err)
			}
			defer tv.Close()
			tv.StepFrame(0)
			tv.View().Focus(fieldKey)
			tv.StepFrame(16 * time.Millisecond)

			tv.SendEvent(uitest.Event{Kind: uitest.KeyPressed, Key: input.KeyEnter, Mods: tc.mod})
			tv.StepFrame(16 * time.Millisecond)
			if submits != 0 || shortcutHits != 1 {
				t.Fatalf("%s+Enter: submits=%d shortcutHits=%d, want 0 / 1", tc.name, submits, shortcutHits)
			}

			// Shift+Enter preserves submit behavior.
			tv.SendEvent(uitest.Event{Kind: uitest.KeyPressed, Key: input.KeyEnter, Mods: input.ModShift})
			tv.StepFrame(16 * time.Millisecond)
			if submits != 1 || shortcutHits != 1 {
				t.Fatalf("Shift+Enter: submits=%d shortcutHits=%d, want 1 / 1", submits, shortcutHits)
			}

			// Plain Enter still submits.
			tv.SendEvent(uitest.Event{Kind: uitest.KeyPressed, Key: input.KeyEnter})
			tv.StepFrame(16 * time.Millisecond)
			if submits != 2 || shortcutHits != 1 {
				t.Fatalf("plain Enter: submits=%d shortcutHits=%d, want 2 / 1", submits, shortcutHits)
			}
		})
	}
}

func TestNumberInputModifiedEnterAndSpaceAllowShortcutAndPreserveShift(t *testing.T) {
	t.Parallel()
	mods := []struct {
		name string
		mod  input.Modifiers
	}{
		{"ModPrimary", input.ModPrimary},
		{"ModCtrl", input.ModCtrl},
		{"ModSuper", input.ModSuper},
		{"ModAlt", input.ModAlt},
	}

	for _, tc := range mods {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			val := ui.NewState(5.0)
			var decKey, inpKey, incKey ui.NodeKey
			var textState *ui.State[string]
			enterShortcuts := 0
			spaceShortcuts := 0

			tv, err := uitest.NewTestView(func(c *ui.Ctx) {
				ui.OnWindowShortcut(c, input.KeyEnter, tc.mod, func() {
					enterShortcuts++
				}, ui.ShortcutOpts{AllowInTextInput: true})
				ui.OnWindowShortcut(c, input.KeySpace, tc.mod, func() {
					spaceShortcuts++
				})
				edit.NumberInput(c, val, func(c *ui.Ctx, p edit.NumberInputParts) {
					p.Root.Size(ui.Px(200), ui.Px(36))
					decKey = p.DecrementBtn().Size(ui.Px(32), ui.Px(32)).Key()
					inpKey = p.Input().Size(ui.Px(120), ui.Px(32)).Key()
					incKey = p.IncrementBtn().Size(ui.Px(32), ui.Px(32)).Key()
					textState = p.Text
				}, edit.NumberInputOpts{
					Min:   0,
					Max:   10,
					Step:  1,
					Style: text.Style{Size: 13},
				})
			}, uitest.TestViewOptions{Width: 240, Height: 80, Scale: 1, Backend: "software"})
			if err != nil {
				t.Fatalf("NewTestView: %v", err)
			}
			defer tv.Close()
			tv.StepFrame(0)

			// Decrement button: modified Enter/Space do not step and fire shortcuts.
			tv.View().Focus(decKey)
			tv.StepFrame(16 * time.Millisecond)
			tv.SendEvent(uitest.Event{Kind: uitest.KeyPressed, Key: input.KeyEnter, Mods: tc.mod})
			tv.SendEvent(uitest.Event{Kind: uitest.KeyPressed, Key: input.KeySpace, Mods: tc.mod})
			tv.StepFrame(16 * time.Millisecond)
			if val.Peek() != 5 || enterShortcuts != 1 || spaceShortcuts != 1 {
				t.Fatalf("decBtn modified keys: val=%v enter=%d space=%d, want 5 / 1 / 1", val.Peek(), enterShortcuts, spaceShortcuts)
			}
			// Shift+Enter and Shift+Space still decrement.
			tv.SendEvent(uitest.Event{Kind: uitest.KeyPressed, Key: input.KeyEnter, Mods: input.ModShift})
			tv.SendEvent(uitest.Event{Kind: uitest.KeyPressed, Key: input.KeySpace, Mods: input.ModShift})
			tv.StepFrame(16 * time.Millisecond)
			if val.Peek() != 3 || enterShortcuts != 1 || spaceShortcuts != 1 {
				t.Fatalf("decBtn Shift+Enter/Space: val=%v enter=%d space=%d, want 3 / 1 / 1", val.Peek(), enterShortcuts, spaceShortcuts)
			}

			// Increment button: modified Enter/Space do not step and fire shortcuts.
			tv.View().Focus(incKey)
			tv.StepFrame(16 * time.Millisecond)
			tv.SendEvent(uitest.Event{Kind: uitest.KeyPressed, Key: input.KeyEnter, Mods: tc.mod})
			tv.SendEvent(uitest.Event{Kind: uitest.KeyPressed, Key: input.KeySpace, Mods: tc.mod})
			tv.StepFrame(16 * time.Millisecond)
			if val.Peek() != 3 || enterShortcuts != 2 || spaceShortcuts != 2 {
				t.Fatalf("incBtn modified keys: val=%v enter=%d space=%d, want 3 / 2 / 2", val.Peek(), enterShortcuts, spaceShortcuts)
			}
			// Shift+Enter and Shift+Space still increment.
			tv.SendEvent(uitest.Event{Kind: uitest.KeyPressed, Key: input.KeyEnter, Mods: input.ModShift})
			tv.SendEvent(uitest.Event{Kind: uitest.KeyPressed, Key: input.KeySpace, Mods: input.ModShift})
			tv.StepFrame(16 * time.Millisecond)
			if val.Peek() != 5 || enterShortcuts != 2 || spaceShortcuts != 2 {
				t.Fatalf("incBtn Shift+Enter/Space: val=%v enter=%d space=%d, want 5 / 2 / 2", val.Peek(), enterShortcuts, spaceShortcuts)
			}

			// Inner input: type uncommitted "99"; modified Enter must NOT commit/clamp and must fire shortcut.
			tv.View().Focus(inpKey)
			tv.StepFrame(16 * time.Millisecond)
			tv.SendEvent(uitest.Event{Kind: uitest.KeyPressed, Key: input.KeyA, Mods: primaryMod()})
			tv.SendEvent(uitest.Event{Kind: uitest.TextInput, Text: "99"})
			tv.StepFrame(16 * time.Millisecond)
			tv.SendEvent(uitest.Event{Kind: uitest.KeyPressed, Key: input.KeyEnter, Mods: tc.mod})
			tv.StepFrame(16 * time.Millisecond)
			if val.Peek() != 5 || textState.Peek() != "99" || enterShortcuts != 3 {
				t.Fatalf("input modified Enter: val=%v text=%q enter=%d, want 5 / \"99\" / 3", val.Peek(), textState.Peek(), enterShortcuts)
			}
			// Shift+Enter still commits and clamps to Max (10).
			tv.SendEvent(uitest.Event{Kind: uitest.KeyPressed, Key: input.KeyEnter, Mods: input.ModShift})
			tv.StepFrame(16 * time.Millisecond)
			if val.Peek() != 10 || textState.Peek() != "10" || enterShortcuts != 3 {
				t.Fatalf("input Shift+Enter: val=%v text=%q enter=%d, want 10 / \"10\" / 3", val.Peek(), textState.Peek(), enterShortcuts)
			}
		})
	}
}
