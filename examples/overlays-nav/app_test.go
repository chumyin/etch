package main

import (
	"testing"
	"time"

	"github.com/ekesti/etch/sys/input"
	"github.com/ekesti/etch/ui"
	"github.com/ekesti/etch/ui/uitest"
)

func TestOverlaysNavSplitPanesDialogsAndToast(t *testing.T) {
	m := NewModel()
	tv, err := uitest.NewTestView(func(c *ui.Ctx) {
		Root(c, m)
	}, uitest.TestViewOptions{
		Backend: "software",
		Width:   1080,
		Height:  720,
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
	if w != 1080 || h != 720 || len(pix) != 1080*720*4 {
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

	// Toggle inspector pane off & on.
	tv.ClickTestID(t, "btn-toggle-inspector")
	tv.Settle(4)
	if m.ShowInspector.Peek() {
		t.Fatal("expected inspector collapsed")
	}
	tv.ClickTestID(t, "btn-toggle-inspector")
	tv.Settle(4)
	if !m.ShowInspector.Peek() {
		t.Fatal("expected inspector expanded")
	}

	// Open & dismiss Popover.
	tv.ClickTestID(t, "btn-popover")
	tv.Settle(4)
	if !m.PopoverOpen.Peek() {
		t.Fatal("expected popover open")
	}
	tv.ClickTestID(t, "btn-popover-close")
	tv.Settle(4)
	if m.PopoverOpen.Peek() {
		t.Fatal("expected popover closed")
	}

	// Open Modal Dialog & push modal-exempt Toast inside it.
	tv.ClickTestID(t, "btn-open-dialog")
	tv.Settle(4)
	if !m.DialogOpen.Peek() {
		t.Fatal("expected modal dialog open")
	}
	tv.ClickTestID(t, "btn-dialog-toast")
	tv.Settle(4)
	if m.Toasts.Len() != 1 {
		t.Fatalf("expected 1 toast pushed over modal dialog, got %d", m.Toasts.Len())
	}
	tv.PressKey(input.KeyEscape)
	tv.Settle(4)
	if m.DialogOpen.Peek() {
		t.Fatal("expected Escape to close modal dialog")
	}

	// Open AlertDialog & confirm.
	tv.ClickTestID(t, "btn-open-alert")
	tv.Settle(4)
	if !m.AlertOpen.Peek() {
		t.Fatal("expected alert dialog open")
	}
	tv.ClickTestID(t, "btn-alert-confirm")
	tv.Settle(4)
	if m.AlertOpen.Peek() {
		t.Fatal("expected alert dialog closed after confirm")
	}

	// Open & close right Sheet drawer.
	tv.ClickTestID(t, "btn-open-sheet")
	tv.Settle(4)
	if !m.SheetOpen.Peek() {
		t.Fatal("expected sheet open")
	}
	tv.ClickTestID(t, "btn-sheet-close")
	tv.Settle(4)
	if m.SheetOpen.Peek() {
		t.Fatal("expected sheet closed")
	}

	// Right-click context menu card.
	card := tv.MustFindByTestID(t, "context-menu-card")
	tv.RightClick(card)
	tv.Settle(4)
	dup := tv.MustFindByText(t, "Duplicate Card")
	tv.Click(dup)
	tv.Settle(4)
	if m.LastAction.Peek() != "Duplicated card" {
		t.Fatalf("expected context menu action, got %q", m.LastAction.Peek())
	}

	// Switch workspace tab.
	tab := tv.MustFindByText(t, "Overlays")
	tv.Click(tab)
	tv.StepFrame(16 * time.Millisecond)
	tv.Settle(4)
	if m.ActiveTab.Peek() != TabOverlays {
		t.Fatalf("expected TabOverlays, got %v", m.ActiveTab.Peek())
	}
}

func TestOverlaysNavAnchoredFlyout(t *testing.T) {
	m := NewModel()
	tv, err := uitest.NewTestView(func(c *ui.Ctx) {
		Root(c, m)
	}, uitest.TestViewOptions{
		Backend: "software",
		Width:   1080,
		Height:  720,
		Scale:   1,
	})
	if err != nil {
		t.Fatalf("NewTestView: %v", err)
	}
	defer tv.Close()
	host := tv.EnableFlyouts()
	tv.Settle(4)

	tv.ClickTestID(t, "btn-flyout")
	tv.Settle(4)
	if len(host.Opened) != 1 || !host.Opened[0].Shown {
		t.Fatalf("expected 1 shown flyout, got len=%d", len(host.Opened))
	}
	host.Opened[0].Close()
	tv.Settle(2)
}

func TestOverlaysNavNilModelPersistsState(t *testing.T) {
	tv, err := uitest.NewTestView(func(c *ui.Ctx) {
		Root(c, nil)
	}, uitest.TestViewOptions{
		Backend: "software",
		Width:   1080,
		Height:  720,
		Scale:   1,
	})
	if err != nil {
		t.Fatalf("NewTestView: %v", err)
	}
	defer tv.Close()
	tv.Settle(4)

	tv.ClickTestID(t, "btn-toggle-inspector")
	tv.Settle(4)
	if _, ok := tv.FindByText("Show Inspector"); !ok {
		t.Fatal("expected inspector toggle state to persist across rebuilds when model is nil")
	}
}
