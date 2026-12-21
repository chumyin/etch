package main

import (
	"testing"
	"time"

	"ekesti.dev/etch/ui"
	"ekesti.dev/etch/ui/uitest"
)

func TestMotionPhysicsInteractionsAndReducedMotion(t *testing.T) {
	m := NewModel()
	tv, err := uitest.NewTestRoot(func(c *ui.Ctx) {
		Root(c, m)
	}, uitest.TestRootOpts{
		Width:        880,
		Height:       660,
		DisableTasks: true,
	})
	if err != nil {
		t.Fatalf("NewTestView: %v", err)
	}
	defer tv.Close()

	// Switch spring preset to Bouncy.
	tv.ClickTestID(t, "preset-Bouncy")
	if got := m.Preset.Peek(); got != PresetBouncy {
		t.Fatalf("preset = %q, want %q", got, PresetBouncy)
	}
	if m.Damping.Peek() >= 25 {
		t.Fatalf("expected Bouncy damping < 25, got %v", m.Damping.Peek())
	}

	// Trigger live target animation and step partway + settle.
	tv.ClickTestID(t, "trigger-target")
	if !m.TargetOn.Peek() {
		t.Fatalf("expected TargetOn=true after clicking trigger-target")
	}
	tv.StepFrame(16 * time.Millisecond)
	tv.StepFrame(16 * time.Millisecond)
	tv.Settle(120)

	// Toggle ui.Presence panel off and verify it unmounts after exit settles.
	if _, ok := tv.FindByTestID("presence-panel"); !ok {
		t.Fatalf("expected presence-panel mounted initially")
	}
	tv.ClickTestID(t, "toggle-presence")
	if m.CardVisible.Peek() {
		t.Fatalf("expected CardVisible=false after toggle-presence")
	}
	// Immediately after toggle, panel stays mounted while exiting.
	tv.StepFrame(16 * time.Millisecond)
	if _, ok := tv.FindByTestID("presence-panel"); !ok {
		t.Fatalf("expected presence-panel to stay mounted during exit transition")
	}
	tv.Settle(120)
	if _, ok := tv.FindByTestID("presence-panel"); ok {
		t.Fatalf("expected presence-panel to unmount after exit settles")
	}

	// Toggle stagger list off and verify state updates cleanly.
	tv.ClickTestID(t, "toggle-stagger")
	if m.StaggerOn.Peek() {
		t.Fatalf("expected StaggerOn=false after toggle-stagger")
	}
	tv.Settle(120)

	// Verify ReducedMotion env override updates badge and snaps transitions immediately.
	rm := true
	tv.OverrideEnv(uitest.EnvOverride{ReduceMotion: &rm})
	tv.StepFrame(16 * time.Millisecond)
	if _, ok := tv.FindByText("Motion: Reduced"); !ok {
		t.Fatalf("expected reduced motion badge text")
	}
	tv.ClickTestID(t, "toggle-presence")
	tv.StepFrame(16 * time.Millisecond)
	if _, ok := tv.FindByTestID("presence-panel"); !ok {
		t.Fatalf("expected presence-panel mounted immediately under ReduceMotion")
	}
	tv.ClickTestID(t, "toggle-presence")
	tv.StepFrame(16 * time.Millisecond)
	if _, ok := tv.FindByTestID("presence-panel"); ok {
		t.Fatalf("expected presence-panel unmounted immediately under ReduceMotion")
	}
	tv.AssertNoDevWarnings(t)
}

func TestMotionPhysicsNilModelPersistsState(t *testing.T) {
	tv, err := uitest.NewTestRoot(func(c *ui.Ctx) {
		Root(c, nil)
	}, uitest.TestRootOpts{
		Width:        880,
		Height:       660,
		DisableTasks: true,
	})
	if err != nil {
		t.Fatalf("NewTestView: %v", err)
	}
	defer tv.Close()

	tv.ClickTestID(t, "toggle-presence")
	tv.Settle(4)
	if _, ok := tv.FindByText("Show Panel"); !ok {
		t.Fatal("expected presence toggle state to persist across rebuilds when model is nil")
	}
}
