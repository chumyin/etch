package ui

import (
	"testing"
	"time"

	"github.com/ekesti/etch/internal/rt"
)

func TestResponsiveRerunsOnParentPropUpdateAndIsolatesResize(t *testing.T) {
	sr, err := rt.NewOffscreenRenderer("software", 400, 200, 1)
	if err != nil {
		t.Fatalf("NewOffscreenRenderer: %v", err)
	}
	defer sr.Destroy()

	outerBuilds := 0
	innerBuilds := 0
	lastLabel := ""
	lastW := float32(0)

	labelSt := NewState("initial")
	view := newHeadlessView(sr, 400, 200, 1, func(c *Ctx) {
		outerBuilds++
		lbl := labelSt.Get(c)
		Responsive(c, func(c *Ctx, w, _ float32) {
			innerBuilds++
			lastLabel = lbl
			lastW = w
			Text(c, lbl, TextStyle{Size: 13})
		})
	}, ViewOptions{})
	defer view.Detach()

	view.rebuildFrame()
	if _, err := view.stepFrame(16*time.Millisecond, 16*time.Millisecond); err != nil {
		t.Fatalf("initial StepFrame: %v", err)
	}
	// Run a follow-up build/step so the OnLayout measured size takes effect cleanly.
	view.rebuildFrame()
	if _, err := view.stepFrame(16*time.Millisecond, 32*time.Millisecond); err != nil {
		t.Fatalf("second StepFrame: %v", err)
	}
	if lastW != 400 {
		t.Fatalf("Responsive measured width = %v, want 400", lastW)
	}

	outerAfterInit := outerBuilds
	innerAfterInit := innerBuilds

	// 1. Update outer state without changing container size -> inner Responsive callback MUST re-run with updated closure props.
	labelSt.Set("updated-prop")
	view.rebuildFrame()
	if _, err := view.stepFrame(16*time.Millisecond, 48*time.Millisecond); err != nil {
		t.Fatalf("prop-update StepFrame: %v", err)
	}
	if lastLabel != "updated-prop" {
		t.Fatalf("Responsive closure saw stale label %q, want %q", lastLabel, "updated-prop")
	}
	if innerBuilds <= innerAfterInit {
		t.Fatalf("expected inner Responsive callback to rebuild on parent prop change (before=%d after=%d)", innerAfterInit, innerBuilds)
	}

	// 2. Resize viewport without changing outer label -> Responsive isolates size rebuild to inner scope without extra outer builds beyond initial resize check.
	outerBeforeResize := outerBuilds
	innerBeforeResize := innerBuilds
	view.surf.Resize(280, 200, 1)
	view.rebuildFrame()
	if _, err := view.stepFrame(16*time.Millisecond, 64*time.Millisecond); err != nil {
		t.Fatalf("resize StepFrame 1: %v", err)
	}
	view.rebuildFrame()
	if _, err := view.stepFrame(16*time.Millisecond, 80*time.Millisecond); err != nil {
		t.Fatalf("resize StepFrame 2: %v", err)
	}
	if lastW != 280 {
		t.Fatalf("Responsive width after resize = %v, want 280", lastW)
	}
	if innerBuilds <= innerBeforeResize {
		t.Fatalf("expected inner Responsive callback to rebuild on resize (before=%d after=%d)", innerBeforeResize, innerBuilds)
	}
	if outerBuilds != outerBeforeResize {
		t.Fatalf("expected outer build count (%d -> %d) not to re-run when only Responsive size changed (afterInit=%d)", outerBeforeResize, outerBuilds, outerAfterInit)
	}
}
