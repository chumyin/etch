package ui_test

import (
	"testing"
	"time"

	"github.com/ekesti/etch/gfx/geom"
	"github.com/ekesti/etch/ui"
	"github.com/ekesti/etch/ui/uitest"
)

type diagonalSplitLayout struct {
	lastVis geom.RectF
}

func (d *diagonalSplitLayout) Measure(lc *ui.LayoutCtx, avail ui.Constraints) ui.Size2D {
	var totalH, maxW float32
	for i := range lc.ChildCount() {
		sz := lc.MeasureChild(i, ui.Constraints{MaxW: avail.MaxW, MaxH: avail.MaxH})
		totalH += sz.H
		if sz.W > maxW {
			maxW = sz.W
		}
	}
	if avail.MinW > maxW {
		maxW = avail.MinW
	}
	if avail.MinH > totalH {
		totalH = avail.MinH
	}
	return ui.Size2D{W: maxW, H: totalH}
}

func (d *diagonalSplitLayout) Arrange(lc *ui.LayoutCtx, final ui.Size2D) {
	d.lastVis = lc.VisibleRect()
	y := float32(0)
	for i := range lc.ChildCount() {
		sz := lc.MeasureChild(i, ui.Constraints{MaxW: final.W, MaxH: final.H})
		x := float32(i) * 20
		lc.PlaceChild(i, x, y, sz.W, sz.H)
		y += sz.H
	}
}

func TestCustomLayoutFoldOneFrameAndOscillationGuard(t *testing.T) {
	t.Parallel()
	red := ui.RGBA(1, 0, 0, 1)
	green := ui.RGBA(0, 1, 0, 1)
	blue := ui.RGBA(0, 0, 1, 1)

	diag := &diagonalSplitLayout{}
	compact := ui.NewState(false)
	var diagVisibleAfterFrame geom.RectF

	// 1. CustomLayout + OnLayout VisibleRect test.
	tvCustom := mustTestView(t, 120, 80, uitest.TestViewOptions{}, func(c *ui.Ctx) {
		ui.Box(c).Size(ui.Px(120), ui.Px(80)).Bg(ui.RGBA(0, 0, 0, 1)).Body(func() {
			ui.Custom(c, diag).Pad(ui.PadTRBL(10, 0, 0, 10)).
				OnLayout(func(bounds, vis geom.RectF) {
					diagVisibleAfterFrame = vis
				}).
				Body(func() {
					ui.Box(c).Size(ui.Px(20), ui.Px(20)).Bg(green)
					ui.Box(c).Size(ui.Px(20), ui.Px(20)).Bg(blue)
				})
		})
	})
	tvCustom.StepFrame(0)

	// Child 0 placed at (10+0, 10+0) -> pixel (15,15) green.
	if got := pxAt(tvCustom, 15, 15); got[1] < 240 {
		t.Fatalf("CustomLayout child 0 missing at (15,15), got %v", got)
	}
	// Child 1 placed at (10+20, 10+20) = (30,30) -> pixel (35,35) blue.
	if got := pxAt(tvCustom, 35, 35); got[2] < 240 {
		t.Fatalf("CustomLayout child 1 missing at (35,35), got %v", got)
	}
	if diagVisibleAfterFrame.W <= 0 || diagVisibleAfterFrame.H <= 0 {
		t.Fatalf("expected non-empty OnLayout visible rect, got %+v", diagVisibleAfterFrame)
	}
	if err := tvCustom.AuditParity(0); err != nil {
		t.Fatalf("AuditParity CustomLayout: %v", err)
	}

	// 2. 1-Frame Fold responsive collapse test: wide=240 shows red at (180,20);
	// resizing to 120x80 flips compact=true inside OnLayout -> same-frame commit hides red cleanly!
	tvFold := mustTestView(t, 240, 80, uitest.TestViewOptions{}, func(c *ui.Ctx) {
		isCompact := compact.Get(c)
		ui.Row(c).Fill().Bg(ui.RGBA(0, 0, 0, 1)).
			OnLayout(func(bounds, _ geom.RectF) {
				wantCompact := bounds.W < 160
				if wantCompact != compact.Peek() {
					compact.Set(wantCompact)
				}
			}).
			Body(func() {
				ui.Box(c).Size(ui.Px(80), ui.Px(80)).Bg(green)
				if !isCompact {
					ui.Box(c).Size(ui.Px(120), ui.Px(80)).Bg(red)
				}
			})
	})
	tvFold.StepFrame(0)
	if got := pxAt(tvFold, 120, 20); got[0] < 240 {
		t.Fatalf("wide Fold expected red pane at (120,20), got %v", got)
	}

	tvFold.Resize(120, 80, 1)
	tvFold.StepFrame(16 * time.Millisecond)
	// Same single frame after Resize MUST already collapse red pane without 1-frame flicker!
	if got := pxAt(tvFold, 100, 20); got[0] > 15 {
		t.Fatalf("expected red pane collapsed on same resize frame at (100,20), got %v", got)
	}
	if got := pxAt(tvFold, 40, 20); got[1] < 240 {
		t.Fatalf("expected green pane intact at (40,20), got %v", got)
	}

	// 3. Oscillation guard: an OnLayout hook that bumps state on bounds change terminates within 1 follow-up pass.
	oscCount := ui.NewState(0)
	hookCalls := 0
	tvOsc := mustTestView(t, 100, 60, uitest.TestViewOptions{}, func(c *ui.Ctx) {
		n := oscCount.Get(c)
		ui.Box(c).Size(ui.Px(float32(40+n)), ui.Px(20)).
			OnLayout(func(_, _ geom.RectF) {
				hookCalls++
				oscCount.Set(oscCount.Peek() + 1)
			})
	})
	tvOsc.StepFrame(0)
	if hookCalls != 1 {
		t.Fatalf("oscillation guard expected 1 hook call on frame 0, got %d", hookCalls)
	}
}
