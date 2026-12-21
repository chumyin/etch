package ui

import (
	"math"
	"testing"
	"time"

	"ekesti.dev/etch/internal/rt"
	"ekesti.dev/etch/motion"
	"ekesti.dev/etch/sys/input"
)

func TestChannelObserveSpringTransitionTweenAndZeroIdleCost(t *testing.T) {
	surf := rt.NewSurface(nil, 300, 200, 1)
	var spVal, trVal, twVal float32
	var spBuilds, trBuilds, twBuilds int

	v := newView(surf, func(c *Ctx) {
		Scope(c, func(c *Ctx) {
			spBuilds++
			spVal = Spring(c, 100, SpringSnappy().ForDIP(), 0).Observe(c)
			Box(c).Size(Px(max(spVal, 1)), Px(20))
		})
		Scope(c, func(c *Ctx) {
			trBuilds++
			trVal = Transition(c, 50, TransitionSpec{Duration: 120 * time.Millisecond}, 0).Observe(c)
			Box(c).Size(Px(max(trVal, 1)), Px(20))
		})
		Scope(c, func(c *Ctx) {
			twBuilds++
			twVal = Tween(c, true, 10, 90, motion.TweenSpec{Duration: 120 * time.Millisecond}, 1).Observe(c)
			Box(c).Size(Px(max(twVal, 1)), Px(20))
		})
	}, RootOpts{DisableTasks: true})
	defer v.Detach()

	now := time.Duration(0)
	_, _ = v.stepFrame(0, now)
	if spVal != 0 || trVal != 0 || twVal != 10 {
		t.Fatalf("initial observed values = (sp=%v, tr=%v, tw=%v), want (0, 0, 10)", spVal, trVal, twVal)
	}

	var sawMidSp, sawMidTr, sawMidTw bool
	for range 120 {
		now += 16 * time.Millisecond
		_, _ = v.stepFrame(16*time.Millisecond, now)
		if spVal > 1 && spVal < 99 {
			sawMidSp = true
		}
		if trVal > 1 && trVal < 49 {
			sawMidTr = true
		}
		if twVal > 11 && twVal < 89 {
			sawMidTw = true
		}
	}
	if !sawMidSp || !sawMidTr || !sawMidTw {
		t.Fatalf("expected intermediate observed values: sp=%v tr=%v tw=%v", sawMidSp, sawMidTr, sawMidTw)
	}
	if math.Abs(float64(spVal-100)) > 0.5 || math.Abs(float64(trVal-50)) > 0.01 || math.Abs(float64(twVal-90)) > 0.01 {
		t.Fatalf("settled observed values = (sp=%v, tr=%v, tw=%v), want (100, 50, 90)", spVal, trVal, twVal)
	}

	// Zero idle cost once settled: no renders and no scope rebuilds.
	spB, trB, twB := spBuilds, trBuilds, twBuilds
	for range 20 {
		now += 16 * time.Millisecond
		if rendered, _ := v.stepFrame(16*time.Millisecond, now); rendered {
			t.Fatal("expected zero renders after observed channels settled")
		}
	}
	if spBuilds != spB || trBuilds != trB || twBuilds != twB {
		t.Fatalf("expected zero idle rebuilds after settle, got sp=%d->%d tr=%d->%d tw=%d->%d",
			spB, spBuilds, trB, trBuilds, twB, twBuilds)
	}
	if v.hasPendingDrivenUpdates() {
		t.Fatal("expected hasPendingDrivenUpdates()==false after settle")
	}
}

func TestChannelObserveLerpAndDerivedExpr(t *testing.T) {
	surf := rt.NewSurface(nil, 300, 200, 1)
	target := NewState[float32](0)
	var parentBuilds, childBuilds int
	var lerpVal, remapVal float32
	var lerpActive, remapActive bool

	v := newView(surf, func(c *Ctx) {
		parentBuilds++
		raw := Transition(c, target.Get(c), TransitionSpec{Duration: 120 * time.Millisecond})
		lerped := Lerp(c, 10, 110, raw)
		remapped := raw.Remap(c, 0, 1, 0, 100).Clamp(c, 20, 80)
		Scope(c, func(c *Ctx) {
			childBuilds++
			lerpVal = lerped.Observe(c)
			remapVal = remapped.Observe(c)
			lerpActive = lerped.Active(c)
			remapActive = remapped.Active(c)
			Box(c).Size(Px(max(lerpVal, 1)), Px(20))
		})
	}, RootOpts{DisableTasks: true})
	defer v.Detach()

	now := time.Duration(0)
	_, _ = v.stepFrame(0, now)
	if lerpVal != 10 || remapVal != 20 {
		t.Fatalf("initial expr observe = (lerp=%v, remap=%v), want (10, 20)", lerpVal, remapVal)
	}
	if lerpActive || remapActive {
		t.Fatalf("expected settled expr channels to report Active()==false, got lerp=%v remap=%v", lerpActive, remapActive)
	}

	target.Set(1)
	now += 16 * time.Millisecond
	_, _ = v.stepFrame(16*time.Millisecond, now)
	pbAfterRetarget := parentBuilds
	var sawActiveLerp, sawActiveRemap, sawMidLerp bool
	for range 30 {
		now += 16 * time.Millisecond
		_, _ = v.stepFrame(16*time.Millisecond, now)
		if lerpActive {
			sawActiveLerp = true
		}
		if remapActive {
			sawActiveRemap = true
		}
		if lerpVal > 15 && lerpVal < 105 {
			sawMidLerp = true
		}
	}
	if !sawMidLerp {
		t.Fatalf("expected Lerp.Observe to report intermediate values, last=%v", lerpVal)
	}
	if !sawActiveLerp || !sawActiveRemap {
		t.Fatalf("expected ChanExpr.Active to propagate upstream activity: lerp=%v remap=%v", sawActiveLerp, sawActiveRemap)
	}
	if math.Abs(float64(lerpVal-110)) > 0.01 || math.Abs(float64(remapVal-80)) > 0.01 {
		t.Fatalf("settled expr observe = (lerp=%v, remap=%v), want (110, 80)", lerpVal, remapVal)
	}
	if lerpActive || remapActive {
		t.Fatalf("expected settled expr channels to become inactive, got lerp=%v remap=%v", lerpActive, remapActive)
	}
	if parentBuilds != pbAfterRetarget {
		t.Fatalf("parent rebuilt during child expr observation: %d -> %d", pbAfterRetarget, parentBuilds)
	}

	cbSettled := childBuilds
	for range 15 {
		now += 16 * time.Millisecond
		if rendered, _ := v.stepFrame(16*time.Millisecond, now); rendered {
			t.Fatal("expected zero idle renders after ChanExpr settled")
		}
	}
	if childBuilds != cbSettled {
		t.Fatalf("expected zero idle child rebuilds after ChanExpr settled: %d -> %d", cbSettled, childBuilds)
	}
}

func TestChannelObserveCrossScopeCaptureWithoutParentRebuild(t *testing.T) {
	surf := rt.NewSurface(nil, 300, 200, 1)
	target := NewState[float32](0)
	var parentBuilds, childBuilds int
	var gotVal float32

	v := newView(surf, func(c *Ctx) {
		parentBuilds++
		ch := Spring(c, target.Get(c), SpringSnappy().ForDIP())
		Scope(c, func(c *Ctx) {
			childBuilds++
			gotVal = ch.Observe(c)
			Box(c).Size(Px(max(gotVal, 1)), Px(24))
		})
	}, RootOpts{DisableTasks: true})
	defer v.Detach()

	now := time.Duration(0)
	_, _ = v.stepFrame(0, now)
	if parentBuilds != 1 || childBuilds != 1 || gotVal != 0 {
		t.Fatalf("mount state = (parent=%d child=%d val=%v), want (1, 1, 0)", parentBuilds, childBuilds, gotVal)
	}

	// Retarget spring: parent rebuilds ONCE to update target, then ONLY child Scope rebuilds.
	target.Set(120)
	now += 16 * time.Millisecond
	_, _ = v.stepFrame(16*time.Millisecond, now)
	if parentBuilds != 2 {
		t.Fatalf("expected parentBuilds=2 after retarget, got %d", parentBuilds)
	}

	for range 80 {
		now += 16 * time.Millisecond
		_, _ = v.stepFrame(16*time.Millisecond, now)
	}
	if parentBuilds != 2 {
		t.Fatalf("parent must NOT rebuild while child Scope observes captured Channel: got parentBuilds=%d", parentBuilds)
	}
	if childBuilds <= 4 {
		t.Fatalf("expected child Scope to rebuild across animated frames, got childBuilds=%d", childBuilds)
	}
	if math.Abs(float64(gotVal-120)) > 0.5 {
		t.Fatalf("expected child observed value to reach 120, got %v", gotVal)
	}

	cbSettled := childBuilds
	for range 20 {
		now += 16 * time.Millisecond
		if rendered, _ := v.stepFrame(16*time.Millisecond, now); rendered {
			t.Fatal("expected zero renders once cross-scope Spring settled")
		}
	}
	if childBuilds != cbSettled || parentBuilds != 2 {
		t.Fatalf("expected zero idle rebuilds after settle, parent=%d child=%d->%d", parentBuilds, cbSettled, childBuilds)
	}
}

func TestChannelObserveMemoRetargetWakeup(t *testing.T) {
	surf := rt.NewSurface(nil, 300, 200, 1)
	target := NewState[float32](0)
	var parentBuilds, memoBuilds int
	var observed float32

	v := newView(surf, func(c *Ctx) {
		parentBuilds++
		ch := Spring(c, target.Get(c), SpringSnappy().ForDIP())
		// Memo props are constant struct{}{}: parent rebuilds will NOT rebuild Memo,
		// so Memo keeps the Channel value captured on build 1 (stale scratchGen handle,
		// live persistent rt.ChannelID).
		Memo(c, struct{}{}, func(c *Ctx, _ struct{}) {
			memoBuilds++
			observed = ch.Observe(c)
			Box(c).Size(Px(max(observed, 1)), Px(20))
		})
	}, RootOpts{DisableTasks: true})
	defer v.Detach()

	now := time.Duration(0)
	_, _ = v.stepFrame(0, now)
	if parentBuilds != 1 || memoBuilds != 1 || observed != 0 {
		t.Fatalf("mount = (parent=%d memo=%d obs=%v), want (1, 1, 0)", parentBuilds, memoBuilds, observed)
	}

	// Verify idle before first retarget.
	for range 10 {
		now += 16 * time.Millisecond
		if rendered, _ := v.stepFrame(16*time.Millisecond, now); rendered {
			t.Fatal("expected idle before retarget")
		}
	}
	if memoBuilds != 1 {
		t.Fatalf("expected memoBuilds=1 while idle, got %d", memoBuilds)
	}

	// First retarget from settled 0 -> 100.
	target.Set(100)
	for range 80 {
		now += 16 * time.Millisecond
		_, _ = v.stepFrame(16*time.Millisecond, now)
	}
	if parentBuilds != 2 {
		t.Fatalf("expected parentBuilds=2 on first retarget, got %d", parentBuilds)
	}
	if memoBuilds <= 2 {
		t.Fatalf("expected Memo to wake and track retargeted channel, got memoBuilds=%d", memoBuilds)
	}
	if math.Abs(float64(observed-100)) > 0.5 {
		t.Fatalf("expected Memo observed value to settle at 100, got %v", observed)
	}

	// Idle check after first settle.
	mb1 := memoBuilds
	for range 15 {
		now += 16 * time.Millisecond
		if rendered, _ := v.stepFrame(16*time.Millisecond, now); rendered {
			t.Fatal("expected zero idle renders after first Memo settle")
		}
	}
	if memoBuilds != mb1 {
		t.Fatalf("expected zero idle Memo rebuilds, got %d -> %d", mb1, memoBuilds)
	}

	// Second retarget from settled 100 -> 25 (tests settled subscription re-arming).
	target.Set(25)
	for range 80 {
		now += 16 * time.Millisecond
		_, _ = v.stepFrame(16*time.Millisecond, now)
	}
	if parentBuilds != 3 {
		t.Fatalf("expected parentBuilds=3 on second retarget, got %d", parentBuilds)
	}
	if math.Abs(float64(observed-25)) > 0.5 {
		t.Fatalf("expected Memo observed value to settle at 25 after second retarget, got %v", observed)
	}
}

func TestChannelObserveScrollNoIdleSpin(t *testing.T) {
	surf := rt.NewSurface(nil, 300, 200, 1)
	var scroll ScrollState
	var obsBuilds int
	var obsOff, obsProg float32

	v := newView(surf, func(c *Ctx) {
		Col(c).Size(Px(200), Px(100)).Scroll(ScrollOpts{Axes: ScrollVertical, State: &scroll}).Body(func() {
			Box(c).Size(Px(200), Px(500))
		})
		Scope(c, func(c *Ctx) {
			obsBuilds++
			obsOff = scroll.OffsetY(c).Observe(c)
			obsProg = scroll.ProgressY(c).Observe(c)
			Box(c).Size(Px(max(obsOff, 1)), Px(12))
		})
	}, RootOpts{DisableTasks: true})
	defer v.Detach()

	now := time.Duration(0)
	_, _ = v.stepFrame(0, now)
	if obsOff != 0 || obsProg != 0 {
		t.Fatalf("initial scroll observe = (off=%v, prog=%v), want (0, 0)", obsOff, obsProg)
	}

	// Idle scroll must NOT spin VSync or rebuild observing scope.
	b0 := obsBuilds
	for range 20 {
		now += 16 * time.Millisecond
		if rendered, _ := v.stepFrame(16*time.Millisecond, now); rendered {
			t.Fatal("observed idle ChanScroll must not spin VSync")
		}
	}
	if obsBuilds != b0 {
		t.Fatalf("observed idle ChanScroll rebuilt scope %d -> %d times", b0, obsBuilds)
	}

	// Programmatic ScrollTo wakes observing scope and updates both offset and progress.
	scroll.ScrollTo(0, 200)
	for range 4 {
		now += 16 * time.Millisecond
		_, _ = v.stepFrame(16*time.Millisecond, now)
	}
	if math.Abs(float64(obsOff-200)) > 0.5 {
		t.Fatalf("expected scroll OffsetY.Observe == 200, got %v", obsOff)
	}
	if math.Abs(float64(obsProg-0.5)) > 0.02 {
		t.Fatalf("expected scroll ProgressY.Observe == 0.5, got %v", obsProg)
	}

	// Immediately goes idle again after ScrollTo.
	b1 := obsBuilds
	for range 15 {
		now += 16 * time.Millisecond
		if rendered, _ := v.stepFrame(16*time.Millisecond, now); rendered {
			t.Fatal("expected zero renders after ScrollTo settled")
		}
	}
	if obsBuilds != b1 {
		t.Fatalf("expected zero idle rebuilds after ScrollTo: %d -> %d", b1, obsBuilds)
	}

	// ApplyScroll wheel delta wakes observing scope, then settles cleanly.
	scroll.ApplyScroll(0, 100, input.ScrollPhaseChanged, true)
	for range 10 {
		now += 16 * time.Millisecond
		_, _ = v.stepFrame(16*time.Millisecond, now)
	}
	if obsOff <= 200 {
		t.Fatalf("expected ApplyScroll to advance observed scroll offset > 200, got %v", obsOff)
	}
}

func TestChannelObserveConditionalStopObservingCleanup(t *testing.T) {
	surf := rt.NewSurface(nil, 300, 200, 1)
	target := NewState[float32](0)
	watch := NewState(true)
	var childBuilds int
	var lastVal float32

	v := newView(surf, func(c *Ctx) {
		ch := Spring(c, target.Get(c), SpringSpec{Stiffness: 120, Damping: 18, Mass: 1}.ForDIP())
		Scope(c, func(c *Ctx) {
			childBuilds++
			if watch.Get(c) {
				lastVal = ch.Observe(c)
			}
			Box(c).Size(Px(40), Px(20))
		})
	}, RootOpts{DisableTasks: true})
	defer v.Detach()

	now := time.Duration(0)
	_, _ = v.stepFrame(0, now)

	// Start animation while watching.
	target.Set(200)
	for range 4 {
		now += 16 * time.Millisecond
		_, _ = v.stepFrame(16*time.Millisecond, now)
	}
	if lastVal <= 0 || lastVal >= 190 {
		t.Fatalf("expected mid-flight observed value in (0, 190), got %v", lastVal)
	}

	// Stop observing mid-flight!
	watch.Set(false)
	now += 16 * time.Millisecond
	_, _ = v.stepFrame(16*time.Millisecond, now)

	v.drivenMu.Lock()
	remainingSubs := len(v.drivenChans)
	v.drivenMu.Unlock()
	if remainingSubs != 0 {
		t.Fatalf("expected conditional stop-observing to sweep driven subscription, got %d remaining", remainingSubs)
	}

	buildsAfterStop := childBuilds
	for range 60 {
		now += 16 * time.Millisecond
		_, _ = v.stepFrame(16*time.Millisecond, now)
	}
	if childBuilds != buildsAfterStop {
		t.Fatalf("child scope must not rebuild after stopping Observe(c): %d -> %d", buildsAfterStop, childBuilds)
	}
}

func TestChannelObserveMultipleObserversAndPartialUnmount(t *testing.T) {
	surf := rt.NewSurface(nil, 300, 200, 1)
	target := NewState[float32](0)
	showA := NewState(true)
	var parentBuilds, buildsA, buildsB int
	var valA, valB float32

	v := newView(surf, func(c *Ctx) {
		parentBuilds++
		ch := Spring(c, target.Get(c), SpringSnappy().ForDIP())
		if showA.Get(c) {
			Key(c, "obs-a", func() {
				Scope(c, func(c *Ctx) {
					buildsA++
					valA = ch.Observe(c)
					Box(c).Size(Px(max(valA, 1)), Px(16))
				})
			})
		}
		Key(c, "obs-b", func() {
			Scope(c, func(c *Ctx) {
				buildsB++
				valB = ch.Observe(c)
				Box(c).Size(Px(max(valB, 1)), Px(16))
			})
		})
	}, RootOpts{DisableTasks: true})
	defer v.Detach()

	now := time.Duration(0)
	_, _ = v.stepFrame(0, now)
	if buildsA != 1 || buildsB != 1 {
		t.Fatalf("mount builds = (A=%d, B=%d), want (1, 1)", buildsA, buildsB)
	}

	// Animate while both A and B observe the same channel.
	target.Set(100)
	for range 5 {
		now += 16 * time.Millisecond
		_, _ = v.stepFrame(16*time.Millisecond, now)
	}
	if valA <= 0 || valB <= 0 || valA != valB {
		t.Fatalf("expected both observers to track live channel equally, got A=%v B=%v", valA, valB)
	}
	if parentBuilds != 2 {
		t.Fatalf("expected parentBuilds=2, got %d", parentBuilds)
	}

	// Unmount A mid-flight: only A's subscription should be removed; B must keep updating!
	showA.Set(false)
	now += 16 * time.Millisecond
	_, _ = v.stepFrame(16*time.Millisecond, now)
	buildsAAfterUnmount := buildsA

	v.drivenMu.Lock()
	subsAfterUnmount := len(v.drivenChans)
	v.drivenMu.Unlock()
	if subsAfterUnmount != 1 {
		t.Fatalf("expected exactly 1 remaining subscription for observer B after A unmounts, got %d", subsAfterUnmount)
	}

	for range 80 {
		now += 16 * time.Millisecond
		_, _ = v.stepFrame(16*time.Millisecond, now)
	}
	if buildsA != buildsAAfterUnmount {
		t.Fatalf("unmounted observer A must not rebuild: %d -> %d", buildsAAfterUnmount, buildsA)
	}
	if math.Abs(float64(valB-100)) > 0.5 {
		t.Fatalf("observer B must continue tracking to 100 after A unmounted, got %v", valB)
	}

	// Subsequent retarget must still wake observer B.
	target.Set(200)
	for range 80 {
		now += 16 * time.Millisecond
		_, _ = v.stepFrame(16*time.Millisecond, now)
	}
	if math.Abs(float64(valB-200)) > 0.5 {
		t.Fatalf("observer B must track subsequent retarget to 200, got %v", valB)
	}
}

func TestChannelObserveConstAndZeroAllocSteadyState(t *testing.T) {
	surf := rt.NewSurface(nil, 200, 100, 1)
	tick := NewState(0)
	var constVal float32

	v := newView(surf, func(c *Ctx) {
		_ = tick.Get(c)
		constVal = ConstChannel(42).Observe(c)
		_ = Spring(c, 10, SpringSnappy()).Observe(c)
		Box(c).Size(Px(20), Px(20))
	}, RootOpts{DisableTasks: true})
	defer v.Detach()

	v.rebuildFrame()
	if constVal != 42 {
		t.Fatalf("ConstChannel(42).Observe(c) = %v, want 42", constVal)
	}

	v.drivenMu.Lock()
	subCount := len(v.drivenChans)
	v.drivenMu.Unlock()
	if subCount != 1 {
		t.Fatalf("ConstChannel must not register a driven subscription; got %d drivenChans, want 1", subCount)
	}

	var step int
	allocs := testing.AllocsPerRun(50, func() {
		step++
		tick.Set(step)
		v.rebuildFrame()
	})
	if allocs != 0 {
		t.Fatalf("steady-state Channel.Observe rebuild allocs = %v, want 0", allocs)
	}
}
