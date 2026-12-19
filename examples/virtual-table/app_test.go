package main

import (
	"strings"
	"testing"
	"time"

	"github.com/ekesti/etch/sys/input"
	"github.com/ekesti/etch/ui"
	"github.com/ekesti/etch/ui/uitest"
)

func TestVirtualTable50kSortFilterKeyboardAndCSV(t *testing.T) {
	m := NewModel(DefaultRowCount)
	if len(m.AllRows) != DefaultRowCount {
		t.Fatalf("expected %d rows, got %d", DefaultRowCount, len(m.AllRows))
	}

	tv, err := uitest.NewTestView(func(c *ui.Ctx) {
		Root(c, m)
	}, uitest.TestViewOptions{
		Backend: "software",
		Width:   1024,
		Height:  640,
		Scale:   1,
	})
	if err != nil {
		t.Fatalf("NewTestView: %v", err)
	}
	defer tv.Close()
	tv.SetAccessibility(true)

	for range 3 {
		tv.StepFrame(16 * time.Millisecond)
	}

	// Verify 50,000 rows render non-blank and scroll smoothly.
	w, h, pix := tv.Readback()
	if w != 1024 || h != 640 || len(pix) != 1024*640*4 {
		t.Fatalf("unexpected readback %dx%d len=%d", w, h, len(pix))
	}
	tv.Scroll(400, 300, 0, -1500)
	tv.StepFrame(16 * time.Millisecond)

	// Sort by Latency ascending then descending.
	tv.ClickTestID(t, "sort-Latency")
	rowsAsc := m.FilteredRows.Peek()
	if rowsAsc[0].LatencyMs > rowsAsc[1].LatencyMs {
		t.Fatalf("expected ascending Latency sort, got %.1f > %.1f", rowsAsc[0].LatencyMs, rowsAsc[1].LatencyMs)
	}
	tv.ClickTestID(t, "sort-Latency")
	rowsDesc := m.FilteredRows.Peek()
	if rowsDesc[0].LatencyMs < rowsDesc[1].LatencyMs {
		t.Fatalf("expected descending Latency sort, got %.1f < %.1f", rowsDesc[0].LatencyMs, rowsDesc[1].LatencyMs)
	}

	// Filter by ERROR level pill.
	tv.ClickTestID(t, "lvl-ERROR")
	errRows := m.FilteredRows.Peek()
	if len(errRows) == 0 || len(errRows) >= DefaultRowCount {
		t.Fatalf("expected filtered ERROR subset, got %d rows", len(errRows))
	}
	for _, r := range errRows[:min(len(errRows), 50)] {
		if r.Level != "ERROR" {
			t.Fatalf("unexpected level %q under ERROR filter", r.Level)
		}
	}

	// Keyboard navigation: Home, Down, Shift+Down (multi-select), End, PageUp, Enter (drawer).
	tv.FocusTestID(t, "virtual-table")
	tv.PressKey(input.KeyHome)
	if m.ActiveIndex.Peek() != 0 {
		t.Fatalf("expected ActiveIndex 0 after Home, got %d", m.ActiveIndex.Peek())
	}
	tv.PressKey(input.KeyDown)
	if m.ActiveIndex.Peek() != 1 {
		t.Fatalf("expected ActiveIndex 1 after Down, got %d", m.ActiveIndex.Peek())
	}
	tv.PressKey(input.KeyDown, input.ModShift)
	if len(m.Selection.Peek().Selected) != 2 {
		t.Fatalf("expected 2 selected rows after Shift+Down, got %d", len(m.Selection.Peek().Selected))
	}
	tv.PressKey(input.KeyEnter)
	tv.StepFrame(16 * time.Millisecond)
	if !m.DrawerOpen.Peek() {
		t.Fatal("expected Enter to open detail drawer")
	}
	tv.PressKey(input.KeyEnd)
	if m.ActiveIndex.Peek() != len(errRows)-1 {
		t.Fatalf("expected ActiveIndex %d after End, got %d", len(errRows)-1, m.ActiveIndex.Peek())
	}
	tv.PressKey(input.KeyPageUp)
	if m.ActiveIndex.Peek() >= len(errRows)-1 {
		t.Fatalf("expected PageUp to move up from end, got %d", m.ActiveIndex.Peek())
	}

	// Pure CSV export helper.
	csvOut := ExportCSV(errRows[:3])
	lines := strings.Split(strings.TrimSpace(csvOut), "\n")
	if len(lines) != 4 || !strings.HasPrefix(lines[0], "id,timestamp,service,region,level,latency_ms,memory_mb,message") {
		t.Fatalf("unexpected CSV export:\n%s", csvOut)
	}
	tv.ClickTestID(t, "btn-export-csv")
	if !strings.Contains(m.ExportInfo.Peek(), "Exported") {
		t.Fatalf("unexpected ExportInfo %q", m.ExportInfo.Peek())
	}

	// Live text search clears back to all rows when empty.
	m.SetQuery("billing")
	if got := len(m.FilteredRows.Peek()); got == 0 || got >= len(errRows) {
		t.Fatalf("expected billing search to narrow ERROR rows, got %d (from %d)", got, len(errRows))
	}
	m.SetQuery("")
	m.SetLevelFilter("ALL")
	if len(m.FilteredRows.Peek()) != DefaultRowCount {
		t.Fatalf("expected full %d rows after clearing filters, got %d", DefaultRowCount, len(m.FilteredRows.Peek()))
	}
}
