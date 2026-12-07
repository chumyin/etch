package ui_test

import (
	"testing"
	"time"

	"github.com/ekesti/etch/ui"
	"github.com/ekesti/etch/ui/uitest"
)

func TestViewportReactiveResizeRebuildsSubscribedScopesOnly(t *testing.T) {
	t.Parallel()
	builds := 0
	tv, err := uitest.NewTestView(func(c *ui.Ctx) {
		builds++
		vp := c.Viewport()
		ui.Box(c.KeyStr("root")).Fill().Clip(ui.ClipRect).Body(func() {
			ui.Box(c.KeyStr("vp-box")).TestID("vp-box").
				Size(ui.Px(float32(vp.W)), ui.Px(float32(vp.H))).
				Bg(ui.Hex(0x2563EB))
		})
	}, uitest.TestViewOptions{Width: 400, Height: 240, Scale: 1, Backend: "software"})
	if err != nil {
		t.Fatalf("NewTestView: %v", err)
	}
	defer tv.Close()
	tv.StepFrame(0)
	if builds != 1 {
		t.Fatalf("initial builds = %d, want 1", builds)
	}

	// Resizing WITHOUT manual RequestFrame must immediately rebuild the Ctx.Viewport()
	// subscriber on the very next frame with zero clipping/lag.
	tv.Resize(300, 180, 1)
	tv.StepFrame(16 * time.Millisecond)
	if builds != 2 {
		t.Fatalf("builds after viewport resize = %d, want 2", builds)
	}
	box := tv.MustFindByTestID(t, "vp-box")
	if box.Bounds.W != 300 || box.Bounds.H != 180 {
		t.Fatalf("vp-box bounds after resize = %+v, want 300x180 on first frame", box.Bounds)
	}
	_, _, px := tv.Readback()
	// Bottom-right pixel inside new bounds (290, 170) should be filled blue (#2563EB).
	off := (170*300 + 290) * 4
	if px[off] > 80 || px[off+1] > 140 || px[off+2] < 200 {
		t.Fatalf("expected blue vp-box fill at (290,170), got RGBA=%v", px[off:off+4])
	}

	// Redundant Resize with identical DIP size and scale must not rebuild.
	tv.Resize(300, 180, 1)
	tv.StepFrame(16 * time.Millisecond)
	if builds != 2 {
		t.Fatalf("redundant Resize caused unexpected rebuild: builds=%d, want 2", builds)
	}
}

func TestFlexOnlyResizeSkipsGoRebuild(t *testing.T) {
	t.Parallel()
	builds := 0
	tv, err := uitest.NewTestView(func(c *ui.Ctx) {
		builds++
		ui.Box(c.KeyStr("root")).Fill().Body(func() {
			ui.Box(c.KeyStr("flex-box")).TestID("flex-box").Fill().Bg(ui.Hex(0x16A34A))
		})
	}, uitest.TestViewOptions{Width: 400, Height: 240, Scale: 1, Backend: "software"})
	if err != nil {
		t.Fatalf("NewTestView: %v", err)
	}
	defer tv.Close()
	tv.StepFrame(0)
	if builds != 1 {
		t.Fatalf("initial builds = %d, want 1", builds)
	}

	tv.Resize(300, 180, 1)
	tv.StepFrame(16 * time.Millisecond)
	if builds != 1 {
		t.Fatalf("flex-only Resize caused %d unexpected Go rebuild(s)", builds-1)
	}
	box := tv.MustFindByTestID(t, "flex-box")
	if box.Bounds.W != 300 || box.Bounds.H != 180 {
		t.Fatalf("flex-box bounds after resize = %+v, want 300x180", box.Bounds)
	}
}

func TestScaleReactiveResizeRebuildsSubscribedScope(t *testing.T) {
	t.Parallel()
	var seen []float32
	tv, err := uitest.NewTestView(func(c *ui.Ctx) {
		seen = append(seen, c.Scale())
		ui.Box(c.KeyStr("root")).Fill()
	}, uitest.TestViewOptions{Width: 200, Height: 100, Scale: 1, Backend: "software"})
	if err != nil {
		t.Fatalf("NewTestView: %v", err)
	}
	defer tv.Close()
	tv.StepFrame(0)
	if len(seen) != 1 || seen[0] != 1 {
		t.Fatalf("initial seen scales = %v, want [1]", seen)
	}

	// Same DIP size (200x100) with scale 1->2 triggers SurfaceResize and must rebuild Ctx.Scale() subscriber.
	tv.Resize(200, 100, 2)
	tv.StepFrame(16 * time.Millisecond)
	if len(seen) != 2 || seen[1] != 2 {
		t.Fatalf("seen scales after scale change = %v, want [1 2]", seen)
	}
}

func TestLayoutTransitionSnapsOnViewportResize(t *testing.T) {
	t.Parallel()
	offset := ui.NewState[float32](0)
	tv, err := uitest.NewTestView(func(c *ui.Ctx) {
		off := offset.Get(c)
		ui.Box(c.KeyStr("root")).Fill().Body(func() {
			ui.Box(c.KeyStr("panel")).TestID("panel").
				Float().InsetLeft(off).InsetRight(0).InsetTop(0).H(ui.Px(48)).
				Bg(ui.Hex(0x2563EB)).
				LayoutTransition(ui.SpringGentle)
		})
	}, uitest.TestViewOptions{Width: 400, Height: 200, Scale: 1, Backend: "software"})
	if err != nil {
		t.Fatalf("NewTestView: %v", err)
	}
	defer tv.Close()
	tv.StepFrame(0)

	// Resizing the viewport must snap LayoutTransition nodes without starting a FLIP spring.
	tv.Resize(280, 160, 1)
	tv.StepFrame(16 * time.Millisecond)
	if got := tv.Harness.Surface.Motion().ActiveCount(); got != 0 {
		t.Fatalf("ActiveCount after viewport resize = %d, want 0", got)
	}
	panel := tv.MustFindByTestID(t, "panel")
	if panel.Bounds.W != 280 {
		t.Fatalf("panel width after resize = %v, want 280", panel.Bounds.W)
	}

	// Mutating layout at a steady viewport must still animate via FLIP.
	offset.Set(40)
	tv.StepFrame(32 * time.Millisecond)
	if got := tv.Harness.Surface.Motion().ActiveCount(); got == 0 {
		t.Fatal("expected active FLIP motion after steady-viewport state change")
	}
}
