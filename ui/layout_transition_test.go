package ui

import (
	"math"
	"testing"
	"time"

	"github.com/ekesti/etch/rt/motion"
)

func TestLayoutTransitionLazyFLIPAndZeroLayerAtRest(t *testing.T) {
	t.Parallel()
	posState := NewState(float32(10))
	sizeState := NewState(float32(40))
	builds := 0

	tv, err := NewTestView(func(c *Ctx) {
		builds++
		x := posState.Get(c)
		w := sizeState.Get(c)

		Box(c).Size(Fill, Fill).Bg(RGBA(0, 0, 0, 1)).Body(func() {
			Box(c).
				Pos(x, 20).
				Size(Px(w), Px(40)).
				Bg(RGBA(1, 0, 0, 1)).
				LayoutTransition()
		})
	}, TestViewOptions{Width: 240, Height: 120, Scale: 1, Backend: "software"})
	if err != nil {
		t.Fatalf("NewTestView: %v", err)
	}
	defer tv.Close()
	tv.StepFrame(0)

	sc := tv.Harness.Surface.Scene()
	tbl := tv.Harness.Surface.Bindings()
	mot := tv.Harness.Surface.Motion()

	if sc.Layers().LiveCount() != 1 {
		t.Fatalf("at rest before flight expected 1 root layer, got %d", sc.Layers().LiveCount())
	}
	if tbl.LiveBindings() != 0 || mot.ActiveCount() != 0 {
		t.Fatalf("at rest expected 0 bindings/tracks, got bindings=%d mot=%d", tbl.LiveBindings(), mot.ActiveCount())
	}

	// Move & resize box -> lazy layer and FLIP springs appear only during flight.
	posState.Set(120)
	sizeState.Set(80)
	tv.StepFrame(16 * time.Millisecond)
	tv.StepFrame(16 * time.Millisecond)

	if sc.Layers().LiveCount() <= 1 {
		t.Fatalf("during LayoutTransition flight expected lazy layer allocation, got LiveCount=%d", sc.Layers().LiveCount())
	}
	if mot.ActiveCount() == 0 {
		t.Fatal("expected active FLIP motion tracks mid-flight")
	}
	if builds != 2 {
		t.Fatalf("expected 2 builds, got %d", builds)
	}

	// Mid-flight pixel check: old start x=10..50 should no longer be fully covered if box slid rightward,
	// and destination x=160..200 shouldn't be full red before settle.
	endR, _, _, _ := readbackPixelAt(tv, 185, 40)
	if endR != 0 {
		t.Fatalf("mid-flight destination edge already solid red (%d); FLIP did not start from old rect", endR)
	}

	// Settle completely -> lazy layer, bindings, and tracks reclaim back to 0!
	tv.Settle(180)
	if sc.Layers().LiveCount() != 1 {
		t.Fatalf("after settle expected 1 root layer, got %d", sc.Layers().LiveCount())
	}
	if tbl.LiveBindings() != 0 || mot.ActiveCount() != 0 {
		t.Fatalf("after settle expected 0 bindings/tracks, got bindings=%d mot=%d", tbl.LiveBindings(), mot.ActiveCount())
	}
	if len(tv.View.activeTransitionNodes) != 0 {
		t.Fatalf("expected activeTransitionNodes empty after settle, got %d", len(tv.View.activeTransitionNodes))
	}
	settledR, _, _, _ := readbackPixelAt(tv, 185, 40)
	if settledR != 255 {
		t.Fatalf("settled destination pixel red = %d, want 255", settledR)
	}
	if builds != 2 {
		t.Fatalf("settle reclaim must not trigger view rebuilds, builds=%d", builds)
	}
}

func TestLayoutTransitionForReorderAndMidFlightRetarget(t *testing.T) {
	t.Parallel()
	order := NewState(false)
	var rowID1 NodeID

	tv, err := NewTestView(func(c *Ctx) {
		items := []int{1, 2}
		if order.Get(c) {
			items = []int{2, 1}
		}
		Col(c).Size(Fill, Fill).Bg(RGBA(0, 0, 0, 1)).Body(func() {
			For(c, items, func(v int) int { return v }, func(c *Ctx, v int) {
				color := RGBA(0, 1, 0, 1)
				if v == 1 {
					color = RGBA(1, 0, 0, 1)
				}
				h := Box(c).Size(Px(100), Px(40)).Bg(color).LayoutTransition(LayoutTransitionOpts{Spring: motion.SpringGentle})
				if v == 1 {
					rowID1 = h.id
				}
			})
		})
	}, TestViewOptions{Width: 120, Height: 100, Scale: 1, Backend: "software"})
	if err != nil {
		t.Fatalf("NewTestView: %v", err)
	}
	defer tv.Close()
	tv.StepFrame(0)

	sc := tv.Harness.Surface.Scene()
	mot := tv.Harness.Surface.Motion()

	// Reorder [1, 2] -> [2, 1]. Row 1 moves y=0 -> y=40.
	order.Set(true)
	tv.StepFrame(16 * time.Millisecond)
	tv.StepFrame(16 * time.Millisecond)
	tv.StepFrame(16 * time.Millisecond)
	tv.StepFrame(16 * time.Millisecond)

	ct1 := tv.View.activeColdTransition(tv.View.nodes.at(int(rowID1)))
	if ct1 == nil {
		t.Fatalf("expected active transition on reordered item rowID1=%d", rowID1)
	}
	dyMid, _ := mot.Value(ct1.trDY)
	if dyMid >= 0 || dyMid <= -39.9 {
		t.Fatalf("expected intermediate negative DY mid-flight (moving 0->40), got dy=%v", dyMid)
	}
	velBeforeRev, _ := mot.SpringVelocity(ct1.trDY)

	// Mid-flight reverse back [2, 1] -> [1, 2] while moving downward: velocity must stay continuous (no jump!).
	visBeforeRev, _, _, _ := tv.View.currentTransitionVisualRect(ct1, ct1.lastRect, ct1.lastRadius, mot)
	order.Set(false)
	tv.StepFrame(0)
	ct1After := tv.View.activeColdTransition(tv.View.nodes.at(int(rowID1)))
	if ct1After == nil {
		t.Fatal("expected item 1 to remain active after mid-flight reversal")
	}
	visAfterRev, _, _, velAfterRev := tv.View.currentTransitionVisualRect(ct1After, ct1After.lastRect, ct1After.lastRadius, mot)
	if d := visAfterRev[1] - visBeforeRev[1]; d < -1 || d > 1 {
		t.Fatalf("mid-flight reversal popped visual Y: before=%v after=%v", visBeforeRev[1], visAfterRev[1])
	}
	if math.Abs(float64(velAfterRev-velBeforeRev)) > 1 {
		t.Fatalf("mid-flight reversal dropped velocity (%v -> %v)", velBeforeRev, velAfterRev)
	}

	tv.Settle(240)
	if sc.Layers().LiveCount() != 1 || mot.ActiveCount() != 0 {
		t.Fatalf("expected 0 active tracks and 1 root layer after settle, layers=%d mot=%d", sc.Layers().LiveCount(), mot.ActiveCount())
	}
}

func TestLayoutTransitionReducedMotionSnaps(t *testing.T) {
	t.Parallel()
	posState := NewState(float32(0))
	rm := true

	tv, err := NewTestView(func(c *Ctx) {
		Box(c).Size(Fill, Fill).Bg(RGBA(0, 0, 0, 1)).Body(func() {
			Box(c).Pos(posState.Get(c), 10).Size(Px(40), Px(40)).Bg(RGBA(0, 0, 1, 1)).LayoutTransition()
		})
	}, TestViewOptions{Width: 160, Height: 80, Scale: 1, Backend: "software", ReducedMotion: &rm})
	if err != nil {
		t.Fatalf("NewTestView: %v", err)
	}
	defer tv.Close()
	tv.StepFrame(0)

	posState.Set(80)
	tv.StepFrame(16 * time.Millisecond)

	if tv.Harness.Surface.Scene().Layers().LiveCount() != 1 || tv.Harness.Surface.Motion().ActiveCount() != 0 {
		t.Fatalf("ReducedMotion should snap immediately with 0 lazy layers/tracks, layers=%d mot=%d",
			tv.Harness.Surface.Scene().Layers().LiveCount(), tv.Harness.Surface.Motion().ActiveCount())
	}
	_, _, b, _ := readbackPixelAt(tv, 100, 30)
	if b != 255 {
		t.Fatalf("expected snapped blue pixel at new position (100,30), got b=%d", b)
	}
}
