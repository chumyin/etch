package ui

import (
	"testing"
	"time"

	"github.com/ekesti/etch/gfx/text"
	"github.com/ekesti/etch/sys/input"
)

func TestScopeWhenSyncRebuildAndSkip(t *testing.T) {
	t.Parallel()
	parentTick := NewState(0)
	dirtyChild := false
	childBuilds := 0
	lastSeenTick := -1

	tv, err := NewTestView(func(c *Ctx) {
		tick := parentTick.Get(c)
		Col(c.KeyStr("root")).Size(Fill, Fill).Body(func() {
			ScopeWhen(c, dirtyChild, func(c *Ctx) {
				childBuilds++
				lastSeenTick = tick
				Text(c, "ok", text.Style{Size: 14})
			})
		})
	}, TestViewOptions{Width: 200, Height: 200, Scale: 1, Backend: "software"})
	if err != nil {
		t.Fatalf("NewTestView: %v", err)
	}
	defer tv.Close()

	tv.StepFrame(0)
	if childBuilds != 1 || lastSeenTick != 0 {
		t.Fatalf("initial childBuilds=%d lastSeenTick=%d, want 1 and 0", childBuilds, lastSeenTick)
	}

	// dirtyChild == false: parent rebuilds, child scope skips cleanly.
	parentTick.Set(1)
	tv.StepFrame(16 * time.Millisecond)
	if childBuilds != 1 || lastSeenTick != 0 {
		t.Fatalf("clean ScopeWhen rebuilt unexpectedly: childBuilds=%d lastSeenTick=%d", childBuilds, lastSeenTick)
	}

	// dirtyChild == true: child rebuilds synchronously in the SAME frame.
	dirtyChild = true
	parentTick.Set(2)
	tv.StepFrame(32 * time.Millisecond)
	if childBuilds != 2 || lastSeenTick != 2 {
		t.Fatalf("dirty ScopeWhen did not rebuild synchronously: childBuilds=%d lastSeenTick=%d, want 2 and 2", childBuilds, lastSeenTick)
	}
}

func TestScrollOffsetHookLifecycleAndEvents(t *testing.T) {
	t.Parallel()
	mounted := NewState(true)
	hookEnabled := NewState(true)
	scroll := NewScrollState()

	var calls int
	var lastX, lastY float32

	tv, err := NewTestView(func(c *Ctx) {
		Col(c.KeyStr("root")).Size(Px(200), Px(200)).Body(func() {
			if mounted.Get(c) {
				opts := ScrollOpts{Axes: ScrollVertical}
				if hookEnabled.Get(c) {
					opts.OnOffset = func(x, y float32) {
						calls++
						lastX, lastY = x, y
					}
				}
				Col(c.KeyStr("scroller")).
					Size(Px(200), Px(200)).
					Clip(ClipRect).
					ScrollState(scroll, opts).
					Body(func() {
						Box(c.KeyStr("content")).Size(Px(200), Px(2000))
					})
			}
		})
	}, TestViewOptions{Width: 200, Height: 200, Scale: 1, Backend: "software"})
	if err != nil {
		t.Fatalf("NewTestView: %v", err)
	}
	defer tv.Close()

	tv.StepFrame(0)
	if len(tv.View.scrollOffsetNodes) != 1 {
		t.Fatalf("expected 1 active scrollOffsetNode on mount, got %d", len(tv.View.scrollOffsetNodes))
	}

	// Idle frames must not fire OnOffset.
	tv.StepFrame(16 * time.Millisecond)
	tv.StepFrame(32 * time.Millisecond)
	if calls != 0 {
		t.Fatalf("expected 0 OnOffset calls on idle frames, got %d (last=%v,%v)", calls, lastX, lastY)
	}

	// Wheel scroll must fire OnOffset on change and stop firing once settled.
	tv.SendEvent(input.SurfaceEvent{
		Kind:        input.PointerScroll,
		X:           100,
		Y:           100,
		DY:          80,
		Precise:     true,
		ScrollPhase: input.ScrollPhaseChanged,
		Timestamp:   48 * time.Millisecond,
	})
	tv.StepFrame(48 * time.Millisecond)
	if calls == 0 || lastY <= 0 {
		t.Fatalf("expected OnOffset after wheel scroll with positive Y, got calls=%d lastY=%v", calls, lastY)
	}

	// Programmatic ScrollState.ScrollTo must fire OnOffset on the next frame.
	prevCalls := calls
	scroll.ScrollTo(0, 640)
	tv.StepFrame(64 * time.Millisecond)
	if calls != prevCalls+1 || lastY != 640 {
		t.Fatalf("expected OnOffset(0, 640) after ScrollTo, got calls=%d (prev=%d) lastY=%v", calls, prevCalls, lastY)
	}

	// Repeated idle frame at y=640 must not re-fire OnOffset.
	tv.StepFrame(80 * time.Millisecond)
	if calls != prevCalls+1 {
		t.Fatalf("expected no OnOffset on idle frame after ScrollTo, got calls=%d want %d", calls, prevCalls+1)
	}

	// Disabling OnOffset must unregister from scrollOffsetNodes.
	hookEnabled.Set(false)
	tv.StepFrame(96 * time.Millisecond)
	if len(tv.View.scrollOffsetNodes) != 0 {
		t.Fatalf("expected 0 scrollOffsetNodes after clearing OnOffset, got %d", len(tv.View.scrollOffsetNodes))
	}

	// Re-enabling registers again, and unmounting removes it cleanly.
	hookEnabled.Set(true)
	tv.StepFrame(112 * time.Millisecond)
	if len(tv.View.scrollOffsetNodes) != 1 {
		t.Fatalf("expected 1 scrollOffsetNode after re-enable, got %d", len(tv.View.scrollOffsetNodes))
	}
	mounted.Set(false)
	tv.StepFrame(128 * time.Millisecond)
	if len(tv.View.scrollOffsetNodes) != 0 {
		t.Fatalf("expected 0 scrollOffsetNodes after unmount, got %d", len(tv.View.scrollOffsetNodes))
	}
}
