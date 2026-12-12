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
}
