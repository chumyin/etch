package edit

import (
	"testing"

	"github.com/ekesti/etch/sys/input"
	"github.com/ekesti/etch/ui"
)

func pressEditKey(buf *TextBuffer, mac bool, key input.Key, mods input.Modifiers, multiline bool) bool {
	ev := &ui.InputEvent{Key: key, Mods: mods}
	return handleCommonEditKeyDown(ev, buf, false, false, multiline, mac, func() string { return "" }, func(string) {}, nil)
}

func TestEditShortcutsFollowPlatformConventions(t *testing.T) {
	t.Parallel()
	const s = "hello world"
	caret := func(b *TextBuffer) int { return b.Selection().Range.End }

	// Mac: Ctrl+A/E are Emacs line ends, not select-all.
	b := NewTextBuffer(s)
	b.SetSelection(5, 5)
	pressEditKey(b, true, input.KeyA, input.ModCtrl, false)
	if b.HasSelection() || caret(b) != 0 {
		t.Fatalf("mac Ctrl+A: sel=%v, want caret 0 without selection", b.Selection().Range)
	}
	pressEditKey(b, true, input.KeyE, input.ModCtrl, false)
	if caret(b) != b.Len() {
		t.Fatalf("mac Ctrl+E: caret=%d, want %d", caret(b), b.Len())
	}
	pressEditKey(b, true, input.KeyB, input.ModCtrl, false)
	pressEditKey(b, true, input.KeyH, input.ModCtrl, false)
	if b.Text() != "hello word" {
		t.Fatalf("mac Ctrl+B, Ctrl+H: text=%q", b.Text())
	}
	b.SetSelection(5, 5)
	pressEditKey(b, true, input.KeyK, input.ModCtrl, false)
	if b.Text() != "hello" {
		t.Fatalf("mac Ctrl+K: text=%q, want hello", b.Text())
	}
	// Mac: Cmd+A selects all; Option+Left moves by word.
	b = NewTextBuffer(s)
	pressEditKey(b, true, input.KeyA, input.ModSuper, false)
	if r := b.Selection().Range; r.Start != 0 || r.End != b.Len() {
		t.Fatalf("mac Cmd+A: sel=%v", r)
	}
	b.SetSelection(b.Len(), b.Len())
	pressEditKey(b, true, input.KeyLeft, input.ModAlt, false)
	if caret(b) != 6 {
		t.Fatalf("mac Option+Left: caret=%d, want 6", caret(b))
	}
	// Mac: Ctrl+Left is not a word move (it falls through to a plain move).
	b.SetSelection(b.Len(), b.Len())
	pressEditKey(b, true, input.KeyLeft, input.ModCtrl, false)
	if caret(b) != b.Len()-1 {
		t.Fatalf("mac Ctrl+Left: caret=%d, want %d", caret(b), b.Len()-1)
	}

	// Elsewhere: Ctrl+A selects all, Ctrl+Left moves by word, Super does nothing.
	b = NewTextBuffer(s)
	pressEditKey(b, false, input.KeyA, input.ModCtrl, false)
	if r := b.Selection().Range; r.Start != 0 || r.End != b.Len() {
		t.Fatalf("Ctrl+A: sel=%v", r)
	}
	b.SetSelection(b.Len(), b.Len())
	pressEditKey(b, false, input.KeyLeft, input.ModCtrl, false)
	if caret(b) != 6 {
		t.Fatalf("Ctrl+Left: caret=%d, want 6", caret(b))
	}
	b.SetSelection(3, 3)
	if pressEditKey(b, false, input.KeyA, input.ModSuper, false) || b.HasSelection() {
		t.Fatalf("Super+A off-Mac should not be handled: sel=%v", b.Selection().Range)
	}
	b.SetSelection(b.Len(), b.Len())
	pressEditKey(b, false, input.KeyLeft, input.ModSuper, false)
	if caret(b) != b.Len()-1 {
		t.Fatalf("Super+Left off-Mac: caret=%d, want plain move to %d", caret(b), b.Len()-1)
	}
}
