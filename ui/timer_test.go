package ui

import (
	"testing"
	"time"
)

func TestEveryTicksAndCancelsCleanly(t *testing.T) {
	t.Parallel()
	active := NewState(true)
	ticks := 0

	tv, err := NewTestView(func(c *Ctx) {
		Every(c.KeyStr("ticker"), active.Get(c), 50*time.Millisecond, func() {
			ticks++
		})
	}, TestViewOptions{Width: 100, Height: 40, Scale: 1, Backend: "software"})
	if err != nil {
		t.Fatalf("NewTestView: %v", err)
	}
	defer tv.Close()
	tv.StepFrame(0)
	if tv.Harness.Surface.ActiveTimerCount() == 0 {
		t.Fatal("expected active surface timer while Every is running")
	}
	if tv.Harness.FramePending() {
		t.Fatal("expected FramePending() == false while Every sleeps between ticks")
	}

	// 25ms hasn't reached the 50ms interval yet.
	tv.StepFrame(16 * time.Millisecond)
	tv.StepFrame(25 * time.Millisecond)
	if ticks != 0 {
		t.Fatalf("ticks at 41ms = %d, want 0", ticks)
	}
	tv.StepFrame(25 * time.Millisecond)
	if ticks != 1 {
		t.Fatalf("ticks at 66ms = %d, want 1", ticks)
	}
	tv.StepFrame(16 * time.Millisecond)
	tv.StepFrame(50 * time.Millisecond)
	if ticks != 2 {
		t.Fatalf("ticks at 132ms = %d, want 2", ticks)
	}

	active.Set(false)
	tv.StepFrame(16 * time.Millisecond)
	if got := tv.Harness.Surface.ActiveTimerCount(); got != 0 {
		t.Fatalf("ActiveTimerCount after stopping Every = %d, want 0", got)
	}
	tv.StepFrame(200 * time.Millisecond)
	if ticks != 2 {
		t.Fatalf("ticks after stopping = %d, want 2", ticks)
	}
}

func TestAfterFiresOnceCancelsEarlyAndRearms(t *testing.T) {
	t.Parallel()
	active := NewState(true)
	fired := 0

	tv, err := NewTestView(func(c *Ctx) {
		After(c.KeyStr("once"), active.Get(c), 80*time.Millisecond, func() {
			fired++
		})
	}, TestViewOptions{Width: 100, Height: 40, Scale: 1, Backend: "software"})
	if err != nil {
		t.Fatalf("NewTestView: %v", err)
	}
	defer tv.Close()
	tv.StepFrame(0)

	// Cancel before 80ms elapses.
	tv.StepFrame(40 * time.Millisecond)
	if fired != 0 {
		t.Fatalf("fired at 40ms = %d, want 0", fired)
	}
	active.Set(false)
	tv.StepFrame(16 * time.Millisecond)
	if got := tv.Harness.Surface.ActiveTimerCount(); got != 0 {
		t.Fatalf("ActiveTimerCount after cancel = %d, want 0", got)
	}
	tv.StepFrame(100 * time.Millisecond)
	if fired != 0 {
		t.Fatalf("canceled After still fired (%d)", fired)
	}

	// Re-arm and let it fire once, then ensure extra builds don't double-fire.
	active.Set(true)
	tv.StepFrame(16 * time.Millisecond)
	for range 6 {
		tv.StepFrame(16 * time.Millisecond)
	}
	if fired != 1 {
		t.Fatalf("fired after rearm = %d, want 1", fired)
	}
	for range 15 {
		tv.StepFrame(16 * time.Millisecond)
	}
	if fired != 1 {
		t.Fatalf("After fired more than once (%d)", fired)
	}
}

func TestFloatMulAddReactiveLayerTransform(t *testing.T) {
	t.Parallel()
	s := NewState[float32](0.5)
	tv, err := NewTestView(func(c *Ctx) {
		f := StateFloat(c, s)
		Box(c.KeyStr("mover")).
			Size(Px(20), Px(20)).
			Bg(Hex(0x2563EB)).
			Translate(f.Mul(c, 40), f.Add(c, 10))
	}, TestViewOptions{Width: 160, Height: 80, Scale: 2, Backend: "software"})
	if err != nil {
		t.Fatalf("NewTestView: %v", err)
	}
	defer tv.Close()
	tv.StepFrame(0)

	checkTranslate := func(wantX, wantY float32) {
		t.Helper()
		plan := tv.Harness.Surface.Scene().LastPlan()
		for _, lg := range plan.Layers {
			if lg.Transform[4] == wantX && lg.Transform[5] == wantY {
				return
			}
		}
		t.Fatalf("no layer with Translate(%v, %v) in plan %+v", wantX, wantY, plan.Layers)
	}
	checkTranslate(20, 10.5)

	s.Set(1.5)
	tv.StepFrame(16 * time.Millisecond)
	checkTranslate(60, 11.5)
}
