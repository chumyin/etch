package ui_test

import (
	"sync/atomic"
	"testing"
	"time"

	"github.com/ekesti/etch/gfx/text"
	"github.com/ekesti/etch/rt/motion"
	"github.com/ekesti/etch/ui"
	"github.com/ekesti/etch/ui/uitest"
)

type posDispose struct {
	id       int
	disposed *atomic.Int32
}

func (d *posDispose) Dispose() {
	d.disposed.Add(1)
}

func TestPositionalKeyIdentityAndExplicitPrefixDisjoint(t *testing.T) {
	t.Parallel()
	tick := ui.NewState(0)
	cond := ui.NewState(false)
	showPres := ui.NewState(true)
	showCust := ui.NewState(true)
	dirtyWhen := false
	var disposed atomic.Int32
	var presMounts, custMounts, whenBuilds, condRuns int
	var seenA, seenB int

	tv, err := uitest.NewTestView(func(c *ui.Ctx) {
		_ = tick.Get(c)
		ui.Col(c).Size(ui.Fill, ui.Fill).Body(func() {
			// Two positional Use slots in one scope remain independent.
			a := ui.Use(c, func() *posDispose { return &posDispose{id: 1, disposed: &disposed} })
			b := ui.Use(c, func() *posDispose { return &posDispose{id: 2, disposed: &disposed} })
			seenA = a.id
			seenB = b.id

			// Dynamic branch uses lexical ui.Key while sibling positional Scope below stays unaffected.
			if cond.Get(c) {
				ui.Key(c, "branch", func() {
					ui.Scope(c, func(c *ui.Ctx) {
						condRuns++
						ui.Text(c, "branch", text.Style{Size: 12})
					})
				})
			}

			ui.Scope(c, func(c *ui.Ctx) {
				sp := ui.Spring(c, float32(tick.Get(c)*10), ui.SpringSnappy)
				tw := ui.TransitionFrom(c, 0, 1, ui.TransitionSpec{Duration: 100 * time.Millisecond})
				tr := ui.Transition(c, 1, motion.TransitionSpec{Duration: 100 * time.Millisecond})
				ui.Box(c).Size(ui.Px(20), ui.Px(20)).BindTranslateX(sp).BindOpacity(tw).BindScale(tr).Bg(ui.Hex(0x2563EB))
			})

			ui.ScopeWhen(c, dirtyWhen, func(c *ui.Ctx) {
				whenBuilds++
				ui.Box(c).Size(ui.Px(10), ui.Px(10)).Bg(ui.Hex(0x10B981))
			})

			ui.Presence(c, showPres.Get(c), motion.TransitionSpec{Instant: true}, func(c *ui.Ctx, st ui.PresenceState) {
				_ = ui.Use(c, func() *posDispose {
					presMounts++
					return &posDispose{id: 3, disposed: &disposed}
				})
				ui.Box(c).Size(ui.Px(12), ui.Px(12)).BindOpacity(st.Progress).Bg(ui.Hex(0xF59E0B))
			})

			ui.PresenceWith(c, showCust.Get(c), ui.PresenceOpts{Enter: motion.TransitionSpec{Instant: true}}, func(c *ui.Ctx, st ui.PresenceState) {
				_ = ui.Use(c, func() *posDispose {
					custMounts++
					return &posDispose{id: 4, disposed: &disposed}
				})
				ui.Box(c).Size(ui.Px(12), ui.Px(12)).Bg(ui.Hex(0xEF4444))
			})
		})
	}, uitest.TestViewOptions{Width: 240, Height: 200, Scale: 1, Backend: "software"})
	if err != nil {
		t.Fatalf("NewTestView: %v", err)
	}
	defer tv.Close()

	tv.StepFrame(0)
	if seenA != 1 || seenB != 2 || whenBuilds != 1 || presMounts != 1 || custMounts != 1 {
		t.Fatalf("initial state mismatch: seen=(%d,%d) when=%d pres=%d cust=%d",
			seenA, seenB, whenBuilds, presMounts, custMounts)
	}

	// Rebuild root + toggle conditional keyed branch: positional Use/ScopeWhen/Presence keep identity.
	cond.Set(true)
	tick.Set(1)
	tv.StepFrame(16 * time.Millisecond)
	if condRuns != 1 || seenA != 1 || seenB != 2 || whenBuilds != 1 || presMounts != 1 || custMounts != 1 || disposed.Load() != 0 {
		t.Fatalf("positional identity drifted after rebuild: cond=%d seen=(%d,%d) when=%d pres=%d cust=%d disp=%d",
			condRuns, seenA, seenB, whenBuilds, presMounts, custMounts, disposed.Load())
	}

	// Dirty positional ScopeWhen synchronously.
	dirtyWhen = true
	tick.Set(2)
	tv.StepFrame(16 * time.Millisecond)
	if whenBuilds != 2 {
		t.Fatalf("dirty ScopeWhen builds = %d, want 2", whenBuilds)
	}

	// Unmount Presence and PresenceCustom: positional Use slots inside dispose cleanly.
	showPres.Set(false)
	showCust.Set(false)
	tv.StepFrame(16 * time.Millisecond)
	tv.Settle(8)
	if disposed.Load() != 2 {
		t.Fatalf("expected 2 disposes from Presence unmounts, got %d", disposed.Load())
	}
}

func TestPositionalScopeUseSpringZeroAllocs(t *testing.T) {
	tick := ui.NewState(0)
	targ := float32(0)

	tv, err := uitest.NewTestView(func(c *ui.Ctx) {
		ui.Col(c).Size(ui.Fill, ui.Fill).Body(func() {
			ui.Scope(c, func(c *ui.Ctx) {
				v := tick.Get(c)
				stateVal := ui.Use(c, func() *int { x := 7; return &x })
				_ = *stateVal + v
				sp := ui.Spring(c, targ, ui.SpringSnappy)
				ui.Box(c).Size(ui.Px(40), ui.Px(20)).BindTranslateX(sp).Bg(ui.Hex(0x3B82F6))
			})
		})
	}, uitest.TestViewOptions{Width: 200, Height: 80, Scale: 1, Backend: "software"})
	if err != nil {
		t.Fatalf("NewTestView: %v", err)
	}
	defer tv.Close()
	tv.StepFrame(0)

	// Warm up both branches.
	tick.Set(1)
	tv.StepFrame(16 * time.Millisecond)
	tick.Set(2)
	tv.StepFrame(16 * time.Millisecond)

	i := 2
	allocs := testing.AllocsPerRun(50, func() {
		i++
		tick.Set(i)
		tv.StepFrame(16 * time.Millisecond)
	})
	if allocs != 0 {
		t.Fatalf("positional Scope+Use+Spring rebuild allocs = %v, want 0", allocs)
	}
}

func TestExplicitSlotKeysScopedByParentAndDisambiguatedOnCollision(t *testing.T) {
	t.Parallel()
	tick := ui.NewState(0)

	// 1. Two sibling keyed containers in the SAME scope calling Use/AnimateFloat/Presence with identical keys.
	var ptrA, ptrB *int
	var animA, animB float32
	var presPtrA, presPtrB *posDispose
	var presDisposed atomic.Int32

	tv1, err := uitest.NewTestView(func(c *ui.Ctx) {
		step := tick.Get(c)
		ui.Col(c).Size(ui.Fill, ui.Fill).Body(func() {
			ui.Key(c, "card-a", func() {
				ui.Box(c).Size(ui.Px(80), ui.Px(40)).Body(func() {
					ui.Key(c, "hover", func() {
						ptrA = ui.Use(c, func() *int { x := 1; return &x })
					})
					target := float32(0)
					if step > 0 {
						target = 100
					}
					ui.Key(c, "anim", func() {
						animA = ui.AnimateFloat(c, target, ui.SpringSpec{Stiffness: 400, Damping: 35, Mass: 1})
					})
					ui.Key(c, "pres", func() {
						ui.Presence(c, true, motion.TransitionSpec{Instant: true}, func(c *ui.Ctx, _ ui.PresenceState) {
							ui.Key(c, "pstate", func() {
								presPtrA = ui.Use(c, func() *posDispose {
									return &posDispose{id: 1, disposed: &presDisposed}
								})
							})
							ui.Box(c).Size(ui.Px(10), ui.Px(10))
						})
					})
				})
			})
			ui.Key(c, "card-b", func() {
				ui.Box(c).Size(ui.Px(80), ui.Px(40)).Body(func() {
					ui.Key(c, "hover", func() {
						ptrB = ui.Use(c, func() *int { x := 2; return &x })
					})
					ui.Key(c, "anim", func() {
						animB = ui.AnimateFloat(c, 0, ui.SpringSpec{Stiffness: 400, Damping: 35, Mass: 1})
					})
					ui.Key(c, "pres", func() {
						ui.Presence(c, true, motion.TransitionSpec{Instant: true}, func(c *ui.Ctx, _ ui.PresenceState) {
							ui.Key(c, "pstate", func() {
								presPtrB = ui.Use(c, func() *posDispose {
									return &posDispose{id: 2, disposed: &presDisposed}
								})
							})
							ui.Box(c).Size(ui.Px(10), ui.Px(10))
						})
					})
				})
			})
		})
	}, uitest.TestViewOptions{Width: 200, Height: 120, Scale: 1, Backend: "software"})
	if err != nil {
		t.Fatalf("NewTestView tv1: %v", err)
	}
	defer tv1.Close()

	tv1.View.Dev().SetDiagnostics(true)
	tv1.StepFrame(0)
	if ptrA == nil || ptrB == nil || ptrA == ptrB || *ptrA != 1 || *ptrB != 2 {
		t.Fatalf("Use slots aliased across distinct parents: ptrA=%p(%v) ptrB=%p(%v)", ptrA, ptrA, ptrB, ptrB)
	}
	if presPtrA == nil || presPtrB == nil || presPtrA == presPtrB || presPtrA.id != 1 || presPtrB.id != 2 {
		t.Fatalf("Presence slots aliased across distinct parents: A=%v B=%v", presPtrA, presPtrB)
	}
	tick.Set(1)
	tv1.StepFrame(16 * time.Millisecond)
	tv1.StepFrame(16 * time.Millisecond)
	tv1.StepFrame(16 * time.Millisecond)
	if animA <= 0 || animB != 0 {
		t.Fatalf("AnimateFloat tracks aliased across parents: animA=%v animB=%v", animA, animB)
	}
	tv1.AssertNoDevWarnings(t)

	// 2. Duplicate explicit keys under the SAME parent emit dev warnings and stay isolated,
	// while Snap+Follow on the same key reuses cleanly without warnings.
	dupTick := ui.NewState(0)
	var dupPtr1, dupPtr2 *int
	var dupAnim1, dupAnim2, jumpVal float32
	var dupPres1, dupPres2 *posDispose
	var dupDisposed atomic.Int32

	tv2, err := uitest.NewTestView(func(c *ui.Ctx) {
		step := dupTick.Get(c)
		ui.Col(c).Size(ui.Fill, ui.Fill).Body(func() {
			ui.Key(c, "dup-use", func() {
				dupPtr1 = ui.Use(c, func() *int { x := 10; return &x })
			})
			ui.Key(c, "dup-use", func() {
				dupPtr2 = ui.Use(c, func() *int { x := 20; return &x })
			})

			t1 := float32(0)
			if step > 0 {
				t1 = 100
			}
			ui.Key(c, "dup-anim", func() {
				dupAnim1 = ui.AnimateFloat(c, t1, ui.SpringSpec{Stiffness: 400, Damping: 35, Mass: 1})
			})
			ui.Key(c, "dup-anim", func() {
				dupAnim2 = ui.AnimateFloat(c, 0, ui.SpringSpec{Stiffness: 400, Damping: 35, Mass: 1})
			})

			ui.Key(c, "dup-pres", func() {
				ui.Presence(c, true, motion.TransitionSpec{Instant: true}, func(c *ui.Ctx, _ ui.PresenceState) {
					dupPres1 = ui.Use(c, func() *posDispose {
						return &posDispose{id: 11, disposed: &dupDisposed}
					})
					ui.Box(c).Size(ui.Px(10), ui.Px(10))
				})
			})
			ui.Key(c, "dup-pres", func() {
				ui.Presence(c, true, motion.TransitionSpec{Instant: true}, func(c *ui.Ctx, _ ui.PresenceState) {
					dupPres2 = ui.Use(c, func() *posDispose {
						return &posDispose{id: 22, disposed: &dupDisposed}
					})
					ui.Box(c).Size(ui.Px(10), ui.Px(10))
				})
			})

			// Initial Snap immediately followed by non-snap Follow reuses cleanly without duplicate warning.
			if step == 0 {
				ui.Key(c, "jump-follow", func() {
					_ = ui.AnimateFloat(c, 0, ui.SpringSpec{Stiffness: 400, Damping: 35, Mass: 1, Instant: true})
				})
			}
			ui.Key(c, "jump-follow", func() {
				jumpVal = ui.AnimateFloat(c, 100, ui.SpringSpec{Stiffness: 400, Damping: 35, Mass: 1})
			})
		})
	}, uitest.TestViewOptions{Width: 200, Height: 120, Scale: 1, Backend: "software"})
	if err != nil {
		t.Fatalf("NewTestView tv2: %v", err)
	}
	defer tv2.Close()

	tv2.View.Dev().SetDiagnostics(true)
	tv2.StepFrame(0)
	if dupPtr1 == dupPtr2 || *dupPtr1 != 10 || *dupPtr2 != 20 {
		t.Fatalf("same-parent duplicate Use aliased: %p(%d) vs %p(%d)", dupPtr1, *dupPtr1, dupPtr2, *dupPtr2)
	}
	if dupPres1 == dupPres2 || dupPres1.id != 11 || dupPres2.id != 22 {
		t.Fatalf("same-parent duplicate Presence aliased: %v vs %v", dupPres1, dupPres2)
	}

	dupTick.Set(1)
	tv2.StepFrame(16 * time.Millisecond)
	tv2.StepFrame(16 * time.Millisecond)
	tv2.StepFrame(16 * time.Millisecond)
	if dupAnim1 <= 0 || dupAnim2 != 0 {
		t.Fatalf("same-parent duplicate AnimateFloat aliased: anim1=%v anim2=%v", dupAnim1, dupAnim2)
	}
	if jumpVal <= 0 || jumpVal >= 100 {
		t.Fatalf("Snap+Follow expected animated intermediate value in (0, 100), got %v", jumpVal)
	}

	counts := map[string]int{}
	for _, w := range tv2.DevWarnings() {
		counts[w.Code]++
	}
	for _, code := range []string{"duplicate_use_key", "duplicate_motion_key", "duplicate_presence_key"} {
		if counts[code] != 1 {
			t.Fatalf("expected 1 %q warning, got %d (all=%+v)", code, counts[code], tv2.DevWarnings())
		}
	}
}

func TestShapeBPlusKeyRefUseStateAndDiagnostics(t *testing.T) {
	t.Parallel()
	showBanner := ui.NewState(false)
	showTarget := ui.NewState(true)
	var stA, stB *ui.State[int]
	var unkeyedRef, targetRef, popRef *ui.Ref
	var tailInst *posDispose
	var tailDisposed atomic.Int32

	// 1. Default uitest diagnostics are ON, lexical ui.Key preserves trailing unkeyed sibling,
	// UseState stays per-keyed item across reorder, AnchorTo/Focus/Bounds work, and unmount clears Ref.
	order := ui.NewState([]string{"a", "b"})
	statesByID := map[string]*ui.State[int]{}

	tv, err := uitest.NewTestView(func(c *ui.Ctx) {
		ui.Col(c).Size(ui.Px(240), ui.Px(200)).Body(func() {
			if showBanner.Get(c) {
				ui.Key(c, "banner", func() {
					ui.Box(c).Size(ui.Px(200), ui.Px(20))
				})
			}

			// Trailing unkeyed sibling keeps identity & positional Use across banner toggles.
			tailInst = ui.Use(c, func() *posDispose {
				return &posDispose{id: 99, disposed: &tailDisposed}
			})
			unkeyedRef = ui.UseRef(c)
			ui.Box(c).Ref(unkeyedRef).Size(ui.Px(100), ui.Px(20))

			for _, id := range order.Get(c) {
				ui.Key(c, id, func() {
					st := ui.UseState(c, 0)
					statesByID[id] = st
					_ = st.Get(c)
					ui.Box(c).Size(ui.Px(80), ui.Px(20))
				})
			}

			targetRef = ui.UseRef(c)
			popRef = ui.UseRef(c)
			if showTarget.Get(c) {
				ui.Key(c, "tgt", func() {
					ui.Box(c).Ref(targetRef).Size(ui.Px(60), ui.Px(20)).Focusable()
				})
			}
			ui.Box(c).Float().Ref(popRef).Size(ui.Px(40), ui.Px(16)).AnchorTo(targetRef, ui.AnchorOpts{
				Side:   ui.AnchorBottom,
				Offset: 4,
			})
		})
	}, uitest.TestViewOptions{Width: 240, Height: 200, Scale: 1, Backend: "software"})
	if err != nil {
		t.Fatalf("NewTestView: %v", err)
	}
	defer tv.Close()

	tv.StepFrame(0)
	tv.AssertNoDevWarnings(t)
	stA, stB = statesByID["a"], statesByID["b"]
	if stA == nil || stB == nil || stA == stB {
		t.Fatalf("expected distinct UseState per keyed item: stA=%p stB=%p", stA, stB)
	}
	stA.Set(11)
	stB.Set(22)

	// Toggle banner on -> off while reordering keyed items: unkeyed sibling & keyed UseState preserve identity!
	prevTail := tailInst
	prevUnkeyedKey := unkeyedRef.Key()
	showBanner.Set(true)
	order.Set([]string{"b", "a"})
	tv.StepFrame(16 * time.Millisecond)
	showBanner.Set(false)
	tv.StepFrame(16 * time.Millisecond)
	if tailInst != prevTail || tailDisposed.Load() != 0 || unkeyedRef.Key() != prevUnkeyedKey {
		t.Fatalf("toggling keyed branch disrupted unkeyed sibling: tailDisposed=%d key %v->%v",
			tailDisposed.Load(), prevUnkeyedKey, unkeyedRef.Key())
	}
	if statesByID["a"] != stA || statesByID["a"].Peek() != 11 || statesByID["b"] != stB || statesByID["b"].Peek() != 22 {
		t.Fatalf("reordered UseState drifted: a=%d b=%d", statesByID["a"].Peek(), statesByID["b"].Peek())
	}

	// Ref Focus, Bounds, and AnchorTo resolution work cleanly.
	targetRef.Focus()
	if !targetRef.IsFocused() {
		t.Fatal("expected targetRef.IsFocused() == true")
	}
	tb, ok := targetRef.Bounds()
	pb, okPop := popRef.Bounds()
	if !ok || !okPop || pb.Y < tb.Y+tb.H {
		t.Fatalf("AnchorTo bounds unexpected: target=(%+v,%v) pop=(%+v,%v)", tb, ok, pb, okPop)
	}

	// Unmounting target invalidates targetRef and emits anchor_missing via default-on diagnostics.
	showTarget.Set(false)
	tv.StepFrame(16 * time.Millisecond)
	if targetRef.IsFocused() || targetRef.Key() != 0 {
		t.Fatalf("expected unmounted Ref invalidated, got focused=%v key=%d", targetRef.IsFocused(), targetRef.Key())
	}
	sawMissing := false
	for _, w := range tv.DevWarnings() {
		if w.Code == "anchor_missing" {
			sawMissing = true
		}
	}
	if !sawMissing {
		t.Fatalf("expected default-on diagnostics to record anchor_missing, got %+v", tv.DevWarnings())
	}

	// 2. Duplicate Ref binding emits duplicate_ref.
	sharedRef := ui.NewRef()
	tvDup, err := uitest.NewTestView(func(c *ui.Ctx) {
		ui.Col(c).Size(ui.Px(100), ui.Px(80)).Body(func() {
			ui.Box(c).Ref(sharedRef).Size(ui.Px(20), ui.Px(20))
			ui.Box(c).Ref(sharedRef).Size(ui.Px(20), ui.Px(20))
		})
	}, uitest.TestViewOptions{Width: 100, Height: 80, Scale: 1, Backend: "software"})
	if err != nil {
		t.Fatalf("NewTestView tvDup: %v", err)
	}
	defer tvDup.Close()
	tvDup.StepFrame(0)
	sawDupRef := false
	for _, w := range tvDup.DevWarnings() {
		if w.Code == "duplicate_ref" {
			sawDupRef = true
		}
	}
	if !sawDupRef {
		t.Fatalf("expected duplicate_ref warning, got %+v", tvDup.DevWarnings())
	}
}

// 3. UseState incurs zero heap allocations on steady-state rebuilds.
func TestUseStateSteadyStateZeroAllocs(t *testing.T) {
	tick := ui.NewState(0)
	tvAlloc, err := uitest.NewTestView(func(c *ui.Ctx) {
		ui.Scope(c, func(c *ui.Ctx) {
			v := tick.Get(c)
			local := ui.UseState(c, 5)
			_ = local.Peek() + v
			ui.Box(c).Size(ui.Px(20), ui.Px(20))
		})
	}, uitest.TestViewOptions{Width: 80, Height: 40, Scale: 1, Backend: "software", DisableDiagnostics: true})
	if err != nil {
		t.Fatalf("NewTestView tvAlloc: %v", err)
	}
	defer tvAlloc.Close()
	tvAlloc.StepFrame(0)
	tick.Set(1)
	tvAlloc.StepFrame(16 * time.Millisecond)
	tick.Set(2)
	tvAlloc.StepFrame(16 * time.Millisecond)
	i := 2
	allocs := testing.AllocsPerRun(50, func() {
		i++
		tick.Set(i)
		tvAlloc.StepFrame(16 * time.Millisecond)
	})
	if allocs != 0 {
		t.Fatalf("UseState steady-state rebuild allocs = %v, want 0", allocs)
	}
}
