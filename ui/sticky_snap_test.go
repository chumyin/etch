package ui_test

import (
	"image"
	"math"
	"testing"
	"time"

	"github.com/ekesti/etch/sys/input"
	"github.com/ekesti/etch/ui"
	"github.com/ekesti/etch/ui/uitest"
)

func TestStickyTopBottomLeftGPUAndDPISnapping(t *testing.T) {
	t.Parallel()
	red := ui.RGBA(1, 0, 0, 1)
	green := ui.RGBA(0, 1, 0, 1)
	blue := ui.RGBA(0, 0, 1, 1)

	st := ui.NewScrollState()
	tv := mustTestView(t, 120, 100, uitest.TestViewOptions{}, func(c *ui.Ctx) {
		ui.Col(c).Size(ui.Px(120), ui.Px(100)).Bg(ui.RGBA(0, 0, 0, 1)).Scroll(ui.ScrollOpts{
			State: st, Axes: ui.ScrollVertical,
		}).Body(func() {
			// Section 0: 100dp red spacer
			ui.Box(c).Size(ui.Px(120), ui.Px(100)).Bg(red)
			// Section 1: 160dp height total -> header 20dp (StickyTop(0)) + 140dp green body
			ui.Col(c).Size(ui.Px(120), ui.Px(160)).Body(func() {
				ui.Box(c).Size(ui.Px(120), ui.Px(20)).Bg(blue).Sticky(ui.StickyTop(0))
				ui.Box(c).Size(ui.Px(120), ui.Px(140)).Bg(green)
			})
			// Section 2: footer test
			ui.Box(c).Size(ui.Px(120), ui.Px(100)).Bg(ui.RGBA(0, 0, 0, 1))
		})
	})
	tv.StepFrame(0)

	// Scroll to 50: blue header not yet sticky, sits at screen Y=[50..70).
	st.ScrollTo(0, 50)
	tv.StepFrame(16 * time.Millisecond)
	if got := pxAt(tv, 20, 60); got[2] < 240 {
		t.Fatalf("expected blue header at y=60 before sticking, got %v", got)
	}

	// Scroll to 150: blue header MUST pin at top screen Y=[0..20) with green underneath at Y=30.
	st.ScrollTo(0, 150)
	tv.StepFrame(16 * time.Millisecond)
	if got := pxAt(tv, 20, 10); got[2] < 240 {
		t.Fatalf("expected sticky blue header pinned at y=10, got %v", got)
	}
	if got := pxAt(tv, 20, 30); got[1] < 240 {
		t.Fatalf("expected green body under sticky header at y=30, got %v", got)
	}

	// Scroll to 250: Section 1 ends at content Y=260, so sticky header pushes off top edge to screen Y=[-10..10).
	st.ScrollTo(0, 250)
	tv.StepFrame(16 * time.Millisecond)
	if got := pxAt(tv, 20, 5); got[2] < 240 {
		t.Fatalf("expected partially pushed sticky blue header at y=5, got %v", got)
	}
	if got := pxAt(tv, 20, 15); got[2] > 15 {
		t.Fatalf("expected black background below pushed section at y=15, got %v", got)
	}

	// Horizontal StickyLeft(0) test inside horizontal Scroll.
	stH := ui.NewScrollState()
	tvH := mustTestView(t, 100, 40, uitest.TestViewOptions{}, func(c *ui.Ctx) {
		ui.Row(c).Size(ui.Px(100), ui.Px(40)).Scroll(ui.ScrollOpts{
			State: stH, Axes: ui.ScrollHorizontal,
		}).Body(func() {
			ui.Row(c).Size(ui.Px(200), ui.Px(40)).Body(func() {
				ui.Box(c).Size(ui.Px(20), ui.Px(40)).Bg(blue).Sticky(ui.StickyLeft(0))
				ui.Box(c).Size(ui.Px(180), ui.Px(40)).Bg(green)
			})
		})
	})
	tvH.StepFrame(0)
	stH.ScrollTo(80, 0)
	tvH.StepFrame(16 * time.Millisecond)
	if got := pxAt(tvH, 10, 20); got[2] < 240 {
		t.Fatalf("expected horizontal StickyLeft header pinned at x=10, got %v", got)
	}

	// Fractional DPI accumulated-edge snapping: 3 touching Flex(1) red cards across 100dp on green bg -> ZERO seams.
	for _, sc := range []float64{1.25, 1.5, 2.0} {
		tvDPI := mustTestView(t, 100, 40, uitest.TestViewOptions{Scale: sc}, func(c *ui.Ctx) {
			ui.Row(c).Size(ui.Px(100), ui.Px(40)).Bg(green).Body(func() {
				ui.Box(c).W(ui.Flex(1)).H(ui.Px(40)).Bg(red)
				ui.Box(c).W(ui.Flex(1)).H(ui.Px(40)).Bg(red)
				ui.Box(c).W(ui.Flex(1)).H(ui.Px(40)).Bg(red)
			})
		})
		tvDPI.StepFrame(0)
		wPx, _, rgba := tvDPI.Readback()
		for x := 0; x < wPx; x++ {
			i := (20*wPx + x) * 4
			if rgba[i] < 240 || rgba[i+1] > 15 {
				t.Fatalf("scale %.2f fractional seam at pixel x=%d/%d: rgba=%v", sc, x, wPx, rgba[i:i+4])
			}
		}
	}
}

func TestStickyHeaderStaysSnappedWithoutJitterDuringScroll(t *testing.T) {
	t.Parallel()
	red := ui.RGBA(1, 0, 0, 1)
	green := ui.RGBA(0, 1, 0, 1)
	blue := ui.RGBA(0, 0, 1, 1)

	st := ui.NewScrollState()
	tv := mustTestView(t, 120, 100, uitest.TestViewOptions{Scale: 1.5}, func(c *ui.Ctx) {
		ui.Col(c).Size(ui.Px(120), ui.Px(100)).Bg(ui.RGBA(0, 0, 0, 1)).Scroll(ui.ScrollOpts{
			State: st, Axes: ui.ScrollVertical,
		}).Body(func() {
			ui.Box(c).Size(ui.Px(120), ui.Px(60)).Bg(red)
			ui.Col(c).Size(ui.Px(120), ui.Px(620)).Body(func() {
				ui.Box(c).Size(ui.Px(120), ui.Px(20)).Bg(blue).Sticky(ui.StickyTop(0))
				ui.Box(c).Size(ui.Px(120), ui.Px(600)).Bg(green)
			})
			ui.Box(c).Size(ui.Px(120), ui.Px(100)).Bg(ui.RGBA(0, 0, 0, 1))
		})
	})
	tv.StepFrame(0)

	// Scroll momentum past stickStart=60 into the pinned range [60..300].
	tv.SendEvent(input.SurfaceEvent{
		Kind:        input.PointerScroll,
		X:           60,
		Y:           50,
		DY:          95,
		Precise:     false,
		ScrollPhase: input.ScrollPhaseChanged,
	})
	tv.SendEvent(input.SurfaceEvent{
		Kind:        input.PointerScroll,
		X:           60,
		Y:           50,
		ScrollPhase: input.ScrollPhaseEnded,
	})

	vp := image.Rect(0, 0, 180, 150)
	for frame := 1; frame <= 8; frame++ {
		tv.StepFrame(16 * time.Millisecond)
		plan := tv.Harness.Surface.Scene().Compile(vp, 1.5, frame)

		stickyCount := 0
		for _, p := range plan.Primitives {
			if p.LayerID == 0 || int(p.LayerID) >= len(plan.Layers) {
				continue
			}
			l := plan.Layers[p.LayerID]
			if !l.Visible() {
				continue
			}
			// Check the blue sticky layer primitives once pinned near screen Y=0.
			if p.Bounds == [4]float32{0, 0, 120, 20} {
				stickyCount++
				if !l.SnapText() {
					t.Fatalf("frame %d: expected sticky layer SnapText=true during scroll, flags=%v", frame, l.Flags)
				}
				if math.Abs(float64(l.Transform[5])) > 1e-4 {
					t.Fatalf("frame %d: sticky header jittered off y=0 while pinned, got ty=%.6f", frame, l.Transform[5])
				}
			}
		}
		if stickyCount == 0 {
			t.Fatalf("frame %d: failed to locate blue sticky header primitives", frame)
		}
		if got := pxAt(tv, 20, 10); got[2] < 240 {
			t.Fatalf("frame %d: expected pinned blue sticky header at y=10, got %v", frame, got)
		}
	}
}
