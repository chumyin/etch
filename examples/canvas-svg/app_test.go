package main

import (
	"testing"

	"github.com/ekesti/etch/ui"
	"github.com/ekesti/etch/ui/uitest"
)

func TestCanvasSVGInteractions(t *testing.T) {
	m := NewModel()
	tv, err := uitest.NewTestView(func(c *ui.Ctx) {
		Root(c, m)
	}, uitest.TestViewOptions{
		Width:        920,
		Height:       660,
		DisableTasks: true,
	})
	if err != nil {
		t.Fatalf("NewTestView: %v", err)
	}
	defer tv.Close()

	// Switch chart dataset to FPS.
	tv.ClickTestID(t, "dataset-FPS")
	if got := m.DatasetIdx.Peek(); got != 1 {
		t.Fatalf("DatasetIdx = %d, want 1", got)
	}

	// Click on the chart canvas to select a bar.
	chart := tv.MustFindByTestID(t, "chart-canvas")
	tv.ClickAt(chart.Bounds.X+chart.Bounds.W*0.15, chart.Bounds.Y+chart.Bounds.H*0.5)
	if got := m.SelectedBar.Peek(); got == 3 {
		t.Fatalf("expected clicking left side of chart to change SelectedBar from 3")
	}

	// Draw a freehand stroke on the pad via Drag.
	pad := tv.MustFindByTestID(t, "draw-pad")
	tv.Drag(pad.Bounds.X+20, pad.Bounds.Y+20, pad.Bounds.X+120, pad.Bounds.Y+90)
	if got := m.StrokeCount.Peek(); got != 1 {
		t.Fatalf("StrokeCount = %d, want 1", got)
	}

	// Clear the drawing pad.
	tv.ClickTestID(t, "clear-canvas")
	if got := m.StrokeCount.Peek(); got != 0 {
		t.Fatalf("StrokeCount after clear = %d, want 0", got)
	}

	// Cycle SVG tint and procedural image pattern.
	tv.ClickTestID(t, "tint-2")
	if got := m.TintIdx.Peek(); got != 2 {
		t.Fatalf("TintIdx = %d, want 2", got)
	}
	tv.ClickTestID(t, "next-pattern")
	if got := m.PatternMode.Peek(); got != 1 {
		t.Fatalf("PatternMode = %d, want 1", got)
	}
	if _, ok := tv.FindByText("Gradient Checker"); !ok {
		t.Fatalf("expected updated procedural pattern label")
	}
}

func TestCanvasSVGNilModelPersistsState(t *testing.T) {
	tv, err := uitest.NewTestView(func(c *ui.Ctx) {
		Root(c, nil)
	}, uitest.TestViewOptions{
		Width:        920,
		Height:       660,
		DisableTasks: true,
	})
	if err != nil {
		t.Fatalf("NewTestView: %v", err)
	}
	defer tv.Close()

	tv.ClickTestID(t, "next-pattern")
	tv.Settle(4)
	if _, ok := tv.FindByText("Gradient Checker"); !ok {
		t.Fatal("expected pattern mode to persist across rebuilds when model is nil")
	}
	tv.ClickTestID(t, "next-pattern")
	tv.Settle(4)
	if _, ok := tv.FindByText("Harmonic Mesh"); !ok {
		t.Fatal("expected second pattern update to persist across rebuilds when model is nil")
	}
}
