package pane_test

import (
	"testing"
	"time"

	"github.com/ekesti/etch/kit/pane"
	"github.com/ekesti/etch/sys/input"
	"github.com/ekesti/etch/ui"
	"github.com/ekesti/etch/ui/uitest"
)

func TestWaveD2_SplitPaneSashHoverFocusIsolatesPaneBodies(t *testing.T) {
	t.Parallel()
	ratio := ui.NewState[float32](0.5)
	var firstBuilds, secondBuilds, sashBuilds int

	tv, err := uitest.NewTestView(func(c *ui.Ctx) {
		ui.Box(c).Size(ui.Px(406), ui.Px(200)).Body(func() {
			pane.SplitPane(c, ratio,
				func(c *ui.Ctx, h ui.Handle) {
					firstBuilds++
					h.Bg(ui.Hex(0x111111))
				},
				func(c *ui.Ctx, h ui.Handle) {
					secondBuilds++
					h.Bg(ui.Hex(0x222222))
				},
				func(c *ui.Ctx, h ui.Handle, _ pane.SashState) {
					sashBuilds++
					h.Bg(ui.Hex(0x444444))
				},
				pane.SplitPaneOpts{SashSize: 6},
			).Fill()
		})
	}, uitest.TestViewOptions{Width: 406, Height: 200, Scale: 1, Backend: "software"})
	if err != nil {
		t.Fatalf("NewTestView: %v", err)
	}
	defer tv.Close()
	tv.StepFrame(0)
	tv.StepFrame(16 * time.Millisecond)

	baseFirst := firstBuilds
	baseSecond := secondBuilds
	baseSash := sashBuilds

	// Hover sash at center x=203, y=100 -> only sash rebuilds, panes stay untouched.
	tv.SendEvent(input.SurfaceEvent{Kind: input.PointerMove, X: 203, Y: 100})
	tv.StepFrame(16 * time.Millisecond)

	if sashBuilds <= baseSash {
		t.Fatalf("expected sash to rebuild on hover: %d -> %d", baseSash, sashBuilds)
	}
	if firstBuilds != baseFirst || secondBuilds != baseSecond {
		t.Fatalf("SplitPane sash hover rebuilt pane bodies: first=%d->%d second=%d->%d",
			baseFirst, firstBuilds, baseSecond, secondBuilds)
	}
}
