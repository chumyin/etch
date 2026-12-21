package uitest_test

import (
	"math"
	"testing"

	"ekesti.dev/etch/sys/input"
	"ekesti.dev/etch/ui"
	"ekesti.dev/etch/ui/uitest"
)

func TestUITestZoomAction(t *testing.T) {
	zoom := ui.NewState[float32](1.0)
	var lastLocalX, lastLocalY, lastScale float32
	var lastMods input.Modifiers

	tv, err := uitest.NewTestRoot(func(c *ui.Ctx) {
		ui.Box(c).Pos(30, 40).Size(ui.Px(140), ui.Px(100)).
			TestID("canvas").
			OnPointerZoom(func(ev *ui.InputEvent) {
				lastLocalX, lastLocalY, lastScale, lastMods = ev.LocalX, ev.LocalY, ev.Scale, ev.Mods
				zoom.Set(zoom.Peek() * ev.Scale)
				ev.StopPropagation()
			})
	}, uitest.TestRootOpts{Width: 300, Height: 200, Scale: 1, Backend: "software"})
	if err != nil {
		t.Fatalf("NewTestRoot: %v", err)
	}
	defer tv.Close()
	tv.StepFrame(0)

	// Zoom outside canvas -> OutcomeIgnored.
	if out := tv.Zoom(10, 10, 1.5); out != uitest.OutcomeIgnored {
		t.Fatalf("miss Zoom outcome = %v, want OutcomeIgnored", out)
	}
	if zoom.Peek() != 1.0 {
		t.Fatalf("miss mutated zoom = %v, want 1.0", zoom.Peek())
	}

	// Zoom inside canvas with modifier -> OutcomeHandled, local coords & scale updated.
	if out := tv.Zoom(80, 95, 1.5, input.ModCtrl); out != uitest.OutcomeHandled {
		t.Fatalf("hit Zoom outcome = %v, want OutcomeHandled", out)
	}
	if lastLocalX != 50 || lastLocalY != 55 || math.Abs(float64(lastScale-1.5)) > 1e-5 || lastMods != input.ModCtrl {
		t.Fatalf("zoom event = local(%v,%v) scale=%v mods=%v, want (50,55) 1.5 ModCtrl",
			lastLocalX, lastLocalY, lastScale, lastMods)
	}
	if math.Abs(float64(zoom.Peek()-1.5)) > 1e-5 {
		t.Fatalf("zoom state = %v, want 1.5", zoom.Peek())
	}

	// Second pinch out compounds cleanly.
	if out := tv.Zoom(80, 95, 0.5); out != uitest.OutcomeHandled {
		t.Fatalf("second Zoom outcome = %v, want OutcomeHandled", out)
	}
	if math.Abs(float64(zoom.Peek()-0.75)) > 1e-5 {
		t.Fatalf("compounded zoom state = %v, want 0.75", zoom.Peek())
	}
}
