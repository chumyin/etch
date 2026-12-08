package ui

import (
	"testing"
	"time"

	"github.com/ekesti/etch/rt/motion"
	"github.com/ekesti/etch/sys/input"
)

func TestOnPanClickFallbackCaptureDeltaVelocityAndCancel(t *testing.T) {
	t.Parallel()
	var phases []PanPhase
	var lastEv PanEvent
	clicks := 0

	tv, err := NewTestView(func(c *Ctx) {
		Box(c).Size(Fill, Fill).Body(func() {
			Box(c).Pos(20, 20).Size(Px(80), Px(40)).
				OnPan(PanOpts{
					Slop: 5,
					OnPan: func(ev *PanEvent) {
						phases = append(phases, ev.Phase)
						lastEv = *ev
					},
					OnClick: func(*InputEvent) {
						clicks++
					},
				})
		})
	}, TestViewOptions{Width: 240, Height: 160, Scale: 1, Backend: "software"})
	if err != nil {
		t.Fatalf("NewTestView: %v", err)
	}
	defer tv.Close()
	tv.StepFrame(0)

	// 1. Press + small move below 5 DIP slop + release -> triggers OnClick, not PanStart.
	tv.SendEvent(input.SurfaceEvent{Kind: input.PointerDown, X: 40, Y: 35, Button: 0, Timestamp: 10 * time.Millisecond})
	tv.SendEvent(input.SurfaceEvent{Kind: input.PointerMove, X: 42, Y: 36, Timestamp: 20 * time.Millisecond})
	tv.SendEvent(input.SurfaceEvent{Kind: input.PointerUp, X: 42, Y: 36, Button: 0, Timestamp: 30 * time.Millisecond})
	if clicks != 1 || len(phases) != 0 {
		t.Fatalf("below-slop click mismatch: clicks=%d phases=%v", clicks, phases)
	}

	// 2. Drag past slop outside initial box bounds -> capture keeps delivering until PointerUp with velocity.
	phases = phases[:0]
	tv.SendEvent(input.SurfaceEvent{Kind: input.PointerDown, X: 40, Y: 35, Button: 0, Timestamp: 100 * time.Millisecond})
	tv.SendEvent(input.SurfaceEvent{Kind: input.PointerMove, X: 60, Y: 35, Timestamp: 120 * time.Millisecond})
	tv.SendEvent(input.SurfaceEvent{Kind: input.PointerMove, X: 140, Y: 55, Timestamp: 140 * time.Millisecond}) // even outside 100px box
	tv.SendEvent(input.SurfaceEvent{Kind: input.PointerUp, X: 140, Y: 55, Button: 0, Timestamp: 150 * time.Millisecond})
	if len(phases) != 4 || phases[0] != PanStart || phases[1] != PanMove || phases[2] != PanMove || phases[3] != PanEnd {
		t.Fatalf("unexpected pan phases: got=%v, want [Start Move Move End]", phases)
	}
	if lastEv.DX != 100 || lastEv.DY != 20 || lastEv.VelX <= 0 {
		t.Fatalf("unexpected PanEnd geometry/velocity: %+v", lastEv)
	}
	if clicks != 1 {
		t.Fatalf("drag should not fire OnClick: clicks=%d", clicks)
	}

	// 3. PointerCancel while dragging emits PanCancel and releases capture.
	phases = phases[:0]
	tv.SendEvent(input.SurfaceEvent{Kind: input.PointerDown, X: 40, Y: 35, Button: 0, Timestamp: 200 * time.Millisecond})
	tv.SendEvent(input.SurfaceEvent{Kind: input.PointerMove, X: 80, Y: 35, Timestamp: 216 * time.Millisecond})
	tv.SendEvent(input.SurfaceEvent{Kind: input.PointerCancel, X: 80, Y: 35, Timestamp: 232 * time.Millisecond})
	if len(phases) == 0 || phases[len(phases)-1] != PanCancel {
		t.Fatalf("expected trailing PanCancel phase, got %v", phases)
	}
}

func TestAnimateFloatSpringRebuildAndSnap(t *testing.T) {
	t.Parallel()
	targetW := NewState[float32](60)
	snapMode := NewState(false)
	builds := 0
	var lastW float32

	tv, err := NewTestView(func(c *Ctx) {
		builds++
		spec := motion.SpringSnappy.ForDIP()
		spec.Instant = snapMode.Get(c)
		w := AnimateFloat(c, targetW.Get(c), spec)
		lastW = w
		Box(c).Pos(10, 10).Size(Px(w), Px(32)).Bg(RGBA(1, 0, 0, 1))
	}, TestViewOptions{Width: 260, Height: 100, Scale: 1, Backend: "software"})
	if err != nil {
		t.Fatalf("NewTestView: %v", err)
	}
	defer tv.Close()
	tv.StepFrame(0)
	if lastW != 60 {
		t.Fatalf("initial animated width = %v, want 60", lastW)
	}
	if tv.Harness.Surface.Motion().ActiveCount() != 0 {
		t.Fatal("expected 0 active tracks at initial rest")
	}

	// Animate 60 -> 180 smoothly across multiple frames (frame 1 starts track, frame 2 anchors motion clock dt=0, frame 3 steps dt=16ms).
	targetW.Set(180)
	tv.StepFrame(16 * time.Millisecond)
	tv.StepFrame(16 * time.Millisecond)
	tv.StepFrame(16 * time.Millisecond)
	midW := lastW
	if !(midW > 60 && midW < 180) {
		t.Fatalf("expected intermediate AnimateFloat width in (60, 180), got %v", midW)
	}
	if len(tv.View.scopeSpringScopes) == 0 {
		t.Fatal("expected scopeSpringScopes active mid-flight")
	}

	tv.Settle(180)
	if lastW != 180 {
		t.Fatalf("settled width = %v, want 180", lastW)
	}
	if tv.Harness.Surface.Motion().ActiveCount() != 0 || len(tv.View.scopeSpringScopes) != 0 {
		t.Fatalf("expected clean settle with 0 active tracks/scopes, got mot=%d scopes=%d",
			tv.Harness.Surface.Motion().ActiveCount(), len(tv.View.scopeSpringScopes))
	}

	// Idle frames trigger zero extra builds.
	settledBuilds := builds
	tv.StepFrame(16 * time.Millisecond)
	tv.StepFrame(16 * time.Millisecond)
	if builds != settledBuilds {
		t.Fatalf("idle frames rebuilt settled AnimateFloat scope (%d -> %d)", settledBuilds, builds)
	}

	// snap=true jumps immediately to target in a single frame with zero ongoing spring flight.
	snapMode.Set(true)
	targetW.Set(95)
	tv.StepFrame(16 * time.Millisecond)
	if lastW != 95 || tv.Harness.Surface.Motion().ActiveCount() != 0 {
		t.Fatalf("snap=true did not jump cleanly: lastW=%v active=%d", lastW, tv.Harness.Surface.Motion().ActiveCount())
	}
}

func TestLayoutTransitionOptsSharedPosition(t *testing.T) {
	t.Parallel()
	posX := NewState[float32](10)
	sizeW := NewState[float32](40)

	tv, err := NewTestView(func(c *Ctx) {
		Box(c).Size(Fill, Fill).Bg(RGBA(0, 0, 0, 1)).Body(func() {
			Box(c).
				Pos(posX.Get(c), 20).
				Size(Px(sizeW.Get(c)), Px(30)).
				Bg(RGBA(1, 0, 0, 1)).
				LayoutTransition(LayoutTransitionOpts{
					Spring: motion.SpringSnappy.ForDIP(),
					Mode:   SharedPosition,
				})
		})
	}, TestViewOptions{Width: 240, Height: 100, Scale: 1, Backend: "software"})
	if err != nil {
		t.Fatalf("NewTestView: %v", err)
	}
	defer tv.Close()
	tv.StepFrame(0)

	posX.Set(100)
	sizeW.Set(80)
	tv.StepFrame(16 * time.Millisecond)
	tv.StepFrame(16 * time.Millisecond)
	if len(tv.View.activeTransitionNodes) != 1 {
		t.Fatalf("expected 1 active LayoutTransitionOpts node, got %d", len(tv.View.activeTransitionNodes))
	}
	id := tv.View.activeTransitionNodes[0]
	ct := &tv.View.coldTransitions[tv.View.coldLayouts.at(int(tv.View.nodes.at(int(id)).coldLayout)).transIdx]
	if !ct.trDX.IsValid() || ct.trSX.IsValid() || ct.trSY.IsValid() {
		t.Fatalf("SharedPosition must translate without scale tracks: dx=%v sx=%v sy=%v", ct.trDX.IsValid(), ct.trSX.IsValid(), ct.trSY.IsValid())
	}

	tv.Settle(180)
	if len(tv.View.activeTransitionNodes) != 0 {
		t.Fatalf("expected settled activeTransitionNodes=0, got %d", len(tv.View.activeTransitionNodes))
	}
}

func TestReconcileContainerDroppingBodyPrunesStaleChildren(t *testing.T) {
	t.Parallel()
	withBody := NewState(true)
	tv, err := NewTestView(func(c *Ctx) {
		Box(c).Size(Px(100), Px(100)).Body(func() {
			b := Box(c).Size(Px(40), Px(20))
			if withBody.Get(c) {
				b.Body(func() {
					Box(c).Size(Px(10), Px(10)).Access(Access{TestID: "stale-child"})
				})
			}
		})
	}, TestViewOptions{Width: 100, Height: 100, Scale: 1, Backend: "software"})
	if err != nil {
		t.Fatalf("NewTestView: %v", err)
	}
	defer tv.Close()

	hasChild := func() bool {
		for _, n := range tv.View.Dev().TreeSnapshot() {
			if n.TestID == "stale-child" {
				return true
			}
		}
		return false
	}

	tv.StepFrame(0)
	if !hasChild() {
		t.Fatal("expected initial frame to contain stale-child")
	}

	withBody.Set(false)
	tv.StepFrame(16 * time.Millisecond)
	if hasChild() {
		t.Fatal("expected container omitting Body on rebuild to prune previous child subtree")
	}
}
