package ui_test

import (
	"context"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/ekesti/etch/gfx/geom"
	"github.com/ekesti/etch/ui"
	"github.com/ekesti/etch/ui/uitest"
)

func TestDevDiagnosticsDuplicateKeyHookMismatchLayoutAndTaskLeak(t *testing.T) {
	t.Parallel()
	modeSwap := ui.NewState(false)
	cycleRev := ui.NewState(0)
	runCycle := ui.NewState(false)
	spawnLeakyTask := ui.NewState(true)
	leakRelease := make(chan struct{})
	var closeOnce sync.Once
	defer closeOnce.Do(func() { close(leakRelease) })

	tv, err := uitest.NewTestView(func(c *ui.Ctx) {
		ui.Col(c.KeyStr("root")).Size(ui.Fill, ui.Fill).Body(func() {
			// 1. Duplicate sibling explicit keys.
			ui.Box(c.KeyStr("dup")).Size(ui.Px(20), ui.Px(10))
			ui.Box(c.KeyStr("dup")).Size(ui.Px(20), ui.Px(10))

			// 2. Conditional Use[T] slot mismatch across frames.
			if modeSwap.Get(c) {
				_ = ui.Use(c, func() string { return "str" })
			} else {
				_ = ui.Use(c, func() int { return 42 })
			}

			// 3. Conflicting MinW > MaxW constraints + missing AnchorTo target.
			ui.Box(c.KeyStr("bad-lim")).MinSize(ui.Px(100), ui.Px(20)).MaxSize(ui.Px(50), ui.Px(20))
			ui.Box(c.KeyStr("dangling-anchor")).Float().Size(ui.Px(20), ui.Px(20)).
				AnchorTo(ui.NodeKey(999999), ui.AnchorOpts{Side: ui.AnchorBottom})

			// 4. Layout cycle when runCycle is true (>3 OnLayout -> State.Set iterations in one frame).
			cycW := float32(40 + cycleRev.Get(c))
			ui.Box(c.KeyStr("cyc")).Size(ui.Px(cycW), ui.Px(20)).OnLayout(func(_, _ geom.RectF) {
				if runCycle.Peek() {
					cycleRev.Set(cycleRev.Peek() + 1)
				}
			})

			// 5. Proactive ui.Task leak detector vs clean ctx-respecting Task.
			if spawnLeakyTask.Get(c) {
				ui.Task(c.KeyStr("leaky"), "leak-k", func(ctx context.Context) {
					<-leakRelease // intentionally ignores <-ctx.Done()!
				})
				ui.Task(c.KeyStr("clean"), "clean-k", func(ctx context.Context) {
					<-ctx.Done()
				})
			}
		})
	}, uitest.TestViewOptions{Width: 240, Height: 160, Scale: 1, Backend: "software"})
	if err != nil {
		t.Fatalf("NewTestView: %v", err)
	}
	defer tv.Close()

	tv.View.Dev().SetDiagnostics(true)
	tv.StepFrame(0)

	// Trigger hook_type_mismatch, layout_cycle (3+ consecutive changing frames), and task cancel.
	modeSwap.Set(true)
	runCycle.Set(true)
	cycleRev.Set(1)
	spawnLeakyTask.Set(false)
	for range 4 {
		tv.StepFrame(16 * time.Millisecond)
	}
	runCycle.Set(false)

	// Wait past devTaskLeakThreshold (500ms) for proactive task_leak diagnostic.
	deadline := time.Now().Add(2 * time.Second)
	hasCode := func(code string) bool {
		for _, w := range tv.DevWarnings() {
			if w.Code == code {
				return true
			}
		}
		return false
	}
	for time.Now().Before(deadline) && !hasCode("task_leak") {
		time.Sleep(25 * time.Millisecond)
	}

	wantCodes := []string{"duplicate_key", "hook_type_mismatch", "constraint_conflict", "anchor_missing", "layout_cycle", "task_leak"}
	for _, code := range wantCodes {
		if !hasCode(code) {
			t.Fatalf("expected diagnostic code %q, got %+v", code, tv.DevWarnings())
		}
	}
	for _, w := range tv.DevWarnings() {
		if w.Code == "task_leak" {
			if strings.Contains(w.Message, "clean-k") {
				t.Fatalf("clean ctx-respecting task reported as leak: %+v", w)
			}
			if !strings.Contains(w.Message, "leak-k") || w.Callsite == "" {
				t.Fatalf("task_leak missing key/callsite: %+v", w)
			}
		}
	}

	closeOnce.Do(func() { close(leakRelease) })
	tv.WaitTasks(t, 2*time.Second)

	tv.View.Dev().ClearDiagnostics()
	if got := len(tv.DevWarnings()); got != 0 {
		t.Fatalf("expected 0 diagnostics after ClearDiagnostics, got %d", got)
	}
	tv.AssertNoDevWarnings(t)
}

func TestDevWarningsSuppressLayoutCycleDuringActiveMotion(t *testing.T) {
	t.Parallel()
	targetW := ui.NewState(float32(40))
	tv, err := uitest.NewTestView(func(c *ui.Ctx) {
		ui.Box(c.KeyStr("root")).Size(ui.Fill, ui.Fill).Body(func() {
			w := ui.AnimateFloat(c, targetW.Get(c), ui.SpringSpec{Stiffness: 400, Damping: 32})
			ui.Box(c.KeyStr("animated")).Size(ui.Px(w), ui.Px(20)).OnLayout(func(_, _ geom.RectF) {})
		})
	}, uitest.TestViewOptions{Width: 240, Height: 120, Scale: 1, Backend: "software"})
	if err != nil {
		t.Fatalf("NewTestView: %v", err)
	}
	defer tv.Close()

	tv.View.Dev().SetDiagnostics(true)
	tv.StepFrame(0)
	targetW.Set(180)
	for range 6 {
		tv.StepFrame(16 * time.Millisecond)
	}
	for _, w := range tv.DevWarnings() {
		if w.Code == "layout_cycle" {
			t.Fatalf("unexpected layout_cycle warning during active spring: %+v", w)
		}
	}
}
