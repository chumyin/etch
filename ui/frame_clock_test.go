package ui_test

import (
	"testing"
	"time"

	"github.com/ekesti/etch/ui"
	"github.com/ekesti/etch/ui/uitest"
)


func TestViewRequestFrameOutsideFramePass(t *testing.T) {
	t.Parallel()
	builds := 0
	tv, err := uitest.NewTestView(func(c *ui.Ctx) {
		builds++
		ui.Box(c).Size(ui.Px(40), ui.Px(40))
	}, uitest.TestViewOptions{Width: 80, Height: 80, Scale: 1, Backend: "software"})
	if err != nil {
		t.Fatalf("NewTestView: %v", err)
	}
	defer tv.Close()

	tv.StepFrame(16 * time.Millisecond)
	if builds != 1 {
		t.Fatalf("initial builds = %d, want 1", builds)
	}
	tv.View.RequestFrame()
	tv.StepFrame(16 * time.Millisecond)
	if builds != 2 {
		t.Fatalf("builds after external RequestFrame = %d, want 2", builds)
	}
}
