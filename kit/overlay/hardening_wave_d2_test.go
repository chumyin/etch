package overlay_test

import (
	"testing"
	"time"

	"github.com/ekesti/etch/kit/overlay"
	"github.com/ekesti/etch/ui"
	"github.com/ekesti/etch/ui/uitest"
)

func TestWaveD2_ToasterZero60HzPollingAndEdgeDockL1Translate(t *testing.T) {
	t.Parallel()
	// 1. Toaster with a 4s toast must NOT trigger intermediate builds across idle frame steps.
	store := overlay.NewToastStore()
	var renderCount int
	tv, err := uitest.NewTestView(func(c *ui.Ctx) {
		ui.Box(c).Fill().Body(func() {
			overlay.Toaster(c, store, func(c *ui.Ctx, h ui.Handle, _ overlay.ToastItem, _ overlay.OverlayState, _ func()) {
				renderCount++
				h.Size(ui.Px(160), ui.Px(36))
			})
		})
	}, uitest.TestViewOptions{Width: 320, Height: 240, Scale: 1, Backend: "software"})
	if err != nil {
		t.Fatalf("NewTestView toaster: %v", err)
	}
	defer tv.Close()
	tv.StepFrame(0)

	store.Push(overlay.ToastSpec{Title: "Saved", Duration: 4 * time.Second})
	tv.StepFrame(16 * time.Millisecond)
	baseRenders := renderCount
	for range 20 {
		tv.StepFrame(16 * time.Millisecond)
	}
	if renderCount != baseRenders {
		t.Fatalf("Toaster polled/rebuilt during countdown: renders %d -> %d", baseRenders, renderCount)
	}

	// 2. EdgeDock re-dock animates position on L1 BindTranslate with 0 L2 rebuilds during spring flight.
	dock := ui.NewState(overlay.DockState{Edge: overlay.DockBottom, Offset: 0.5})
	var dockBuilds int
	tvDock, err := uitest.NewTestView(func(c *ui.Ctx) {
		ui.Box(c).Fill().Body(func() {
			overlay.EdgeDock(c, dock, func(c *ui.Ctx, d overlay.EdgeDockParts) {
				dockBuilds++
				d.Handle.Body(func() {
					d.Content(func() {
						ui.Box(c).Size(ui.Px(80), ui.Px(30))
					})
				})
			}, overlay.EdgeDockOpts{Margin: 16})
		})
	}, uitest.TestViewOptions{Width: 400, Height: 300, Scale: 1, Backend: "software"})
	if err != nil {
		t.Fatalf("NewTestView EdgeDock: %v", err)
	}
	defer tvDock.Close()
	tvDock.StepFrame(0)

	dock.Set(overlay.DockState{Edge: overlay.DockTop, Offset: 0.5})
	tvDock.StepFrame(16 * time.Millisecond)
	buildsAfterStart := dockBuilds
	tvDock.StepFrame(16 * time.Millisecond)
	tvDock.StepFrame(16 * time.Millisecond)
	if dockBuilds != buildsAfterStart {
		t.Fatalf("expected 0 L2 EdgeDock rebuilds during L1 BindTranslate flight, got %d -> %d", buildsAfterStart, dockBuilds)
	}
	if n := tvDock.View.Surface().ChannelBank().ActiveChannelCount; n == 0 {
		t.Fatal("expected active L1 BindTranslate spring channels on EdgeDock")
	}
	tvDock.Settle(180)
	if n := tvDock.View.Surface().ChannelBank().ActiveChannelCount; n != 0 {
		t.Fatalf("expected EdgeDock spring channels settled, got %d", n)
	}
}
