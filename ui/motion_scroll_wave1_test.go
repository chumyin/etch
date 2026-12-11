package ui

import (
	"testing"
	"time"

	"github.com/ekesti/etch/rt"
	"github.com/ekesti/etch/sys/input"
)

func TestAnimateFloatBouncyDrivesScopeThroughTargetCrossing(t *testing.T) {
	surf := rt.NewSurface(nil, 400, 300, 1)
	var samples []float32
	v := NewView(surf, func(c *Ctx) {
		val := AnimateFloatFrom(c, 0, 100, SpringBouncy.ForDIP())
		samples = append(samples, val)
		Box(c).Size(Px(100), Px(40))
	}, ViewOptions{DisableTasks: true})
	defer v.Detach()

	now := time.Duration(0)
	_, _ = v.StepFrame(0, now)
	var maxSeen float32
	for range 120 {
		now += 8333 * time.Microsecond
		if _, err := v.StepFrame(8333*time.Microsecond, now); err != nil {
			t.Fatalf("StepFrame: %v", err)
		}
		if len(samples) > 0 && samples[len(samples)-1] > maxSeen {
			maxSeen = samples[len(samples)-1]
		}
	}
	if maxSeen <= 105 {
		t.Fatalf("expected SpringBouncy AnimateFloat to overshoot > 105 without freezing at target crossing, maxSeen=%v", maxSeen)
	}
	if last := samples[len(samples)-1]; last != 100 {
		t.Fatalf("expected final settled value 100, got %v", last)
	}
}

func TestInteractiveOptsAsymmetricHoverAndPressedSuppression(t *testing.T) {
	surf := rt.NewSurface(nil, 400, 200, 1)
	pressed := NewState(false)
	baseCol := RGBA(0.1, 0.1, 0.1, 1)
	hoverCol := RGBA(0.9, 0.9, 0.9, 1)
	pressCol := RGBA(0.2, 0.3, 0.8, 1)

	v := NewView(surf, func(c *Ctx) {
		isPressed := pressed.Get(c)
		bg := baseCol
		if isPressed {
			bg = pressCol
		}
		Box(c).Size(Px(120), Px(40)).Bg(bg).InteractiveOpts(InteractiveOpts{
			Hover:    Style{}.Bg(hoverCol),
			HoverIn:  SpringSpec{Stiffness: 900, Damping: 60, Mass: 1},
			HoverOut: SpringSpec{Stiffness: 120, Damping: 22, Mass: 1},
			Pressed:  isPressed,
		})
	}, ViewOptions{DisableTasks: true})
	defer v.Detach()

	now := time.Duration(0)
	_, _ = v.StepFrame(0, now)

	// Hover the box.
	surf.HandleEvent(input.SurfaceEvent{Kind: input.PointerMove, X: 20, Y: 20}, 8*time.Millisecond)
	now = 8 * time.Millisecond
	for range 30 {
		now += 8 * time.Millisecond
		_, _ = v.StepFrame(8*time.Millisecond, now)
	}
	ws := surf.WorkScene()
	if len(ws.Items) == 0 || ws.Items[0].Color0[0] < 0.8 {
		t.Fatalf("expected hovered item color near hoverCol, got %+v", ws.Items)
	}

	// Press while hovered: pressed fill must NOT be clobbered by hover lease.
	pressed.Set(true)
	now += 8 * time.Millisecond
	_, _ = v.StepFrame(8*time.Millisecond, now)
	if ws.Items[0].Color0 != pressCol.Premul() {
		t.Fatalf("expected pressed fill %v while hovered, got %v", pressCol.Premul(), ws.Items[0].Color0)
	}

	// Release while still hovered: hover fill resumes immediately.
	pressed.Set(false)
	now += 8 * time.Millisecond
	_, _ = v.StepFrame(8*time.Millisecond, now)
	if ws.Items[0].Color0[0] < 0.8 {
		t.Fatalf("expected hover fill resumed after release, got %v", ws.Items[0].Color0)
	}
}

func TestScrollOptsSpringAndAnimatedScrollIntoView(t *testing.T) {
	surf := rt.NewSurface(nil, 200, 100, 1)
	sc := NewScrollState()
	targetRef := NewRef()

	v := NewView(surf, func(c *Ctx) {
		Col(c).Size(Px(200), Px(100)).Scroll(ScrollOpts{
			State:  sc,
			Axes:   ScrollVertical,
			Spring: SpringSpec{Stiffness: 260, Damping: 32, Mass: 1},
		}).Body(func() {
			Box(c).Size(Px(200), Px(400))
			Box(c).Size(Px(200), Px(40)).Ref(targetRef)
			Box(c).Size(Px(200), Px(200))
		})
	}, ViewOptions{DisableTasks: true})
	defer v.Detach()

	now := time.Duration(0)
	_, _ = v.StepFrame(0, now)

	// Animated ScrollIntoView glides smoothly rather than snapping on frame 0.
	targetRef.ScrollIntoView(ScrollIntoOpts{Margin: PadAll(4), Animate: true})
	_, y0 := sc.Offset()
	if y0 != 0 {
		t.Fatalf("expected animated ScrollIntoView to start gliding from 0, got %v", y0)
	}
	now += 16 * time.Millisecond
	_, _ = v.StepFrame(16*time.Millisecond, now)
	_, yMid := sc.Offset()
	if yMid <= 0 || yMid >= 340 {
		t.Fatalf("expected mid-flight animated ScrollIntoView offset in (0, 340), got %v", yMid)
	}
	for range 120 {
		now += 8333 * time.Microsecond
		_, _ = v.StepFrame(8333*time.Microsecond, now)
	}
	_, yEnd := sc.Offset()
	if yEnd < 340 || yEnd > 348 {
		t.Fatalf("expected settled ScrollIntoView near 344, got %v", yEnd)
	}

	// Default (Animate: false) still snaps immediately.
	sc.ScrollTo(0, 0)
	targetRef.ScrollIntoView(ScrollIntoOpts{Margin: PadAll(4)})
	_, ySnap := sc.Offset()
	if ySnap < 340 || ySnap > 348 {
		t.Fatalf("expected instant ScrollIntoView near 344, got %v", ySnap)
	}
}
