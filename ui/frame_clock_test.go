package ui_test

import (
	"testing"
	"time"

	"github.com/ekesti/etch/gfx/geom"
	"github.com/ekesti/etch/gfx/paint"
	"github.com/ekesti/etch/ui"
	"github.com/ekesti/etch/ui/uitest"
)

func TestViewFrameNowAndRequestFrame(t *testing.T) {
	t.Parallel()
	var buildTimes []time.Time
	var drawFrames int
	wantNext := true

	tv, err := uitest.NewTestView(func(c *ui.Ctx) {
		buildTimes = append(buildTimes, c.Now())
		v := c.View()
		ui.Box(c).Size(ui.Px(40), ui.Px(40)).Draw(func(p *paint.Painter, bounds geom.RectF) {
			drawFrames++
			_ = p
			if wantNext {
				v.RequestFrame()
			}
		})
	}, uitest.TestViewOptions{Width: 80, Height: 80, Scale: 1, Backend: "software"})
	if err != nil {
		t.Fatalf("NewTestView: %v", err)
	}
	defer tv.Close()

	tv.StepFrame(16 * time.Millisecond)
	tv.StepFrame(16 * time.Millisecond)
	tv.StepFrame(16 * time.Millisecond)
	wantNext = false
	tv.StepFrame(16 * time.Millisecond)

	if drawFrames < 3 {
		t.Fatalf("expected RequestFrame to advance draw frames >= 3, got %d", drawFrames)
	}
	if len(buildTimes) < 3 {
		t.Fatalf("expected at least 3 builds, got %d", len(buildTimes))
	}
	if !buildTimes[len(buildTimes)-1].After(buildTimes[0]) {
		t.Fatalf("expected FrameNow to advance strictly: first=%v last=%v", buildTimes[0], buildTimes[len(buildTimes)-1])
	}
	if buildTimes[0].Year() < 2024 {
		t.Fatalf("expected FrameNow to reflect creation wall clock (>= 2024), got %v", buildTimes[0])
	}
}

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
