package motion

import (
	"testing"
	"time"

	"github.com/ekesti/etch/sys/input"
)

func TestManagerSnapshotCountsAndActivePriority(t *testing.T) {
	t.Parallel()
	var nilMgr *Manager
	if got := nilMgr.Snapshot(10); got.ActiveCount != 0 || len(got.Tracks) != 0 {
		t.Fatalf("nil Snapshot = %+v, want zero", got)
	}

	m := NewManager()
	m.SetReducedMotion(false)

	// Settled spring + active spring.
	settledSpring := m.AddSpring(SpringSnappy, 1, 1, nil)
	activeSpring := m.AddSpring(SpringSnappy, 0, 100, nil)
	// Active tween + settled transition.
	activeTween := m.AddTween(TweenSpec{Duration: 200 * time.Millisecond}, 0, 50, nil)
	settledTrans := m.AddTransition(DefaultTransitionSpec, 10, 10, nil)
	activeTrans := m.AddTransition(DefaultTransitionSpec, 0, 1, nil)
	// Scroll track with active coast.
	scrollID := m.AddScroll(ScrollSpec{MinOffset: 0, MaxOffset: 500, ViewportSize: 100}, 10)
	m.ApplyScroll(scrollID, 40, input.ScrollPhaseNone, false, 1.0/60.0, nil)
	// Stepper.
	stepID := m.AddStepper(func(_, _ time.Duration) bool { return true })

	stats := m.Snapshot(0)
	if stats.Springs != 2 || stats.Tweens != 1 || stats.Scrolls != 1 || stats.Transitions != 2 || stats.Steppers != 1 {
		t.Fatalf("unexpected counts: %+v", stats)
	}
	if stats.ActiveCount != m.ActiveCount() || stats.ActiveCount != 5 {
		t.Fatalf("ActiveCount=%d stats.ActiveCount=%d, want 5", m.ActiveCount(), stats.ActiveCount)
	}
	if len(stats.Tracks) != 6 {
		t.Fatalf("len(Tracks)=%d, want 6", len(stats.Tracks))
	}
	// Active tracks must precede inactive tracks.
	for i := range 4 {
		if !stats.Tracks[i].Active {
			t.Fatalf("expected Tracks[%d] to be active: %+v", i, stats.Tracks[i])
		}
	}
	for i := 4; i < 6; i++ {
		if stats.Tracks[i].Active {
			t.Fatalf("expected Tracks[%d] to be inactive: %+v", i, stats.Tracks[i])
		}
	}

	// Cap at maxTracks=3: all 3 returned must be active, while counts stay full.
	capped := m.Snapshot(3)
	if capped.Springs != 2 || capped.Tweens != 1 || capped.Scrolls != 1 || capped.Transitions != 2 || capped.Steppers != 1 {
		t.Fatalf("capped counts mismatch: %+v", capped)
	}
	if len(capped.Tracks) != 3 {
		t.Fatalf("len(capped.Tracks)=%d, want 3", len(capped.Tracks))
	}
	for _, tr := range capped.Tracks {
		if !tr.Active {
			t.Fatalf("expected capped track to be active: %+v", tr)
		}
	}

	// Verify release updates counts cleanly.
	m.ReleaseSpring(settledSpring)
	m.ReleaseSpring(activeSpring)
	m.ReleaseTween(activeTween)
	m.ReleaseTransition(settledTrans)
	m.ReleaseTransition(activeTrans)
	m.RemoveStepper(stepID)
	after := m.Snapshot(10)
	if after.Springs != 0 || after.Tweens != 0 || after.Scrolls != 1 || after.Transitions != 0 || after.Steppers != 0 {
		t.Fatalf("unexpected counts after release: %+v", after)
	}
	if len(after.Tracks) != 1 || after.Tracks[0].ID != scrollID || after.Tracks[0].Kind != "scroll" {
		t.Fatalf("unexpected remaining track: %+v", after.Tracks)
	}
}
