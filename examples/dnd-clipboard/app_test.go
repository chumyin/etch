package main

import (
	"testing"
	"time"

	"github.com/ekesti/etch/sys/input"
	"github.com/ekesti/etch/ui"
	"github.com/ekesti/etch/ui/uitest"
)

type fakeClipboard struct {
	text   string
	writes int
	clears int
}

func (f *fakeClipboard) ReadText() string { return f.text }
func (f *fakeClipboard) WriteText(s string) error {
	f.text = s
	f.writes++
	return nil
}
func (f *fakeClipboard) Clear() {
	f.text = ""
	f.clears++
}

func TestDnDClipboardAllInteractions(t *testing.T) {
	clip := &fakeClipboard{}
	m := NewModel(clip)
	tv, err := uitest.NewTestView(func(c *ui.Ctx) {
		Root(c, m)
	}, uitest.TestViewOptions{
		Backend: "software",
		Width:   1080,
		Height:  760,
		Scale:   1,
	})
	if err != nil {
		t.Fatalf("NewTestView: %v", err)
	}
	defer tv.Close()

	tv.Settle(8)
	tv.AssertNoDevWarnings(t)

	// Confirm non-blank framebuffer.
	w, h, pix := tv.Readback()
	if w != 1080 || h != 760 || len(pix) != 1080*760*4 {
		t.Fatalf("unexpected Readback %dx%d len=%d", w, h, len(pix))
	}
	nonZero := false
	for i := 0; i < len(pix); i += 4 {
		if pix[i] != 0 || pix[i+1] != 0 || pix[i+2] != 0 {
			nonZero = true
			break
		}
	}
	if !nonZero {
		t.Fatal("rendered blank black framebuffer")
	}

	// 1. Internal Kanban drag: move c1 from Todo -> Done.
	cardNode := tv.MustFindByTestID(t, "card-c1")
	doneCol := tv.MustFindByTestID(t, "col-Done")
	fx, fy := cardNode.Center()
	tx, ty := doneCol.Center()
	tv.Drag(fx, fy, tx, ty)
	tv.Settle(6)

	var movedCol ColumnID
	for _, card := range m.Cards.Peek() {
		if card.ID == "c1" {
			movedCol = card.Column
			break
		}
	}
	if movedCol != ColDone {
		t.Fatalf("expected card c1 in Done after drag, got %q", movedCol)
	}

	// 2. External file drop onto drop zone.
	dropNode := tv.MustFindByTestID(t, "file-drop-zone")
	dx, dy := dropNode.Center()
	tv.SendEvent(uitest.Event{Kind: uitest.FileDragOver, X: dx, Y: dy, Files: []string{"/tmp/notes.md"}})
	tv.SendEvent(uitest.Event{Kind: uitest.FileDrop, X: dx, Y: dy, Files: []string{"/tmp/notes.md"}})
	tv.Settle(4)
	if len(m.DroppedFiles.Peek()) != 1 || m.DroppedFiles.Peek()[0] != "/tmp/notes.md" {
		t.Fatalf("expected dropped file /tmp/notes.md, got %v", m.DroppedFiles.Peek())
	}

	// 3. ui.OnPan gesture box drag.
	puck := tv.MustFindByTestID(t, "pan-puck")
	px, py := puck.Center()
	tv.Drag(px, py, px+40, py+12)
	tv.Settle(4)
	if m.PanX.Peek() <= 0 {
		t.Fatalf("expected PanX > 0 after drag, got %.1f (phase=%q)", m.PanX.Peek(), m.PanPhaseLabel.Peek())
	}
	tv.ClickTestID(t, "btn-pan-reset")
	tv.Settle(2)
	if m.PanX.Peek() != 0 || m.PanY.Peek() != 0 {
		t.Fatalf("expected pan reset to (0,0), got (%.1f, %.1f)", m.PanX.Peek(), m.PanY.Peek())
	}

	// 4. Mocked clipboard write/read/clear (never touches real OS clipboard).
	tv.ClickTestID(t, "btn-clip-copy")
	tv.Settle(2)
	if clip.text != "Hello from Etch clipboard!" || clip.writes != 1 {
		t.Fatalf("expected mocked clipboard copy, got text=%q writes=%d", clip.text, clip.writes)
	}
	clip.text = "Replaced externally"
	tv.ClickTestID(t, "btn-clip-paste")
	tv.Settle(2)
	if m.ClipDraft.Peek() != "Replaced externally" {
		t.Fatalf("expected pasted text, got %q", m.ClipDraft.Peek())
	}
	tv.ClickTestID(t, "btn-clip-clear")
	tv.Settle(2)
	if clip.text != "" || clip.clears != 1 {
		t.Fatalf("expected cleared mocked clipboard, got text=%q clears=%d", clip.text, clip.clears)
	}

	// 5. Selectable text block: Mod+A then Mod+C via mocked clipboard hook.
	tv.FocusTestID(t, "selectable-block")
	tv.PressKey(input.KeyA, input.ModPrimary)
	tv.PressKey(input.KeyC, input.ModPrimary)
	tv.StepFrame(16 * time.Millisecond)
	tv.Settle(2)
	if m.LastCopiedSel.Peek() == "" || clip.text == "" {
		t.Fatalf("expected selectable text copied to mocked clipboard, got sel=%q clip=%q",
			m.LastCopiedSel.Peek(), clip.text)
	}

	// 6. Cursor gallery hover updates cursor readout and reports cursor style.
	grabSwatch := tv.MustFindByTestID(t, "cursor-Grab")
	tv.Hover(grabSwatch)
	tv.Settle(2)
	if tv.Cursor() != input.CursorGrab {
		t.Fatalf("expected CursorGrab, got %v (hovered=%q)", tv.Cursor(), m.HoveredCursor.Peek())
	}
	if m.HoveredCursor.Peek() != "CursorGrab" {
		t.Fatalf("expected HoveredCursor CursorGrab, got %q", m.HoveredCursor.Peek())
	}
}

func TestDnDClipboardNilModelPersistsState(t *testing.T) {
	tv, err := uitest.NewTestView(func(c *ui.Ctx) {
		Root(c, nil)
	}, uitest.TestViewOptions{
		Backend: "software",
		Width:   1080,
		Height:  760,
		Scale:   1,
	})
	if err != nil {
		t.Fatalf("NewTestView: %v", err)
	}
	defer tv.Close()
	tv.Settle(4)

	// Avoid clipboard actions here so tests never touch the OS clipboard.
	grabSwatch := tv.MustFindByTestID(t, "cursor-Grab")
	tv.Hover(grabSwatch)
	tv.Settle(4)
	if _, ok := tv.FindByText("CursorGrab"); !ok {
		t.Fatal("expected hovered cursor readout to persist across rebuilds when model is nil")
	}
}
