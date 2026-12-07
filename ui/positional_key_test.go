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

			// Dynamic branch uses explicit KeyStr while sibling positional Scope below stays unaffected.
			if cond.Get(c) {
				ui.Scope(c.KeyStr("branch"), func(c *ui.Ctx) {
					condRuns++
					ui.Text(c, "branch", text.Style{Size: 12})
				})
			}

			ui.Scope(c, func(c *ui.Ctx) {
				sp := ui.Spring(c, float32(tick.Get(c)*10), ui.SpringSnappy)
				tw := ui.Tween(c, 0, 1, motion.TweenSpec{Duration: 100 * time.Millisecond})
				tr := ui.Transition(c, 1, motion.TransitionSpec{Duration: 100 * time.Millisecond})
				ui.Box(c).Size(ui.Px(20), ui.Px(20)).TranslateX(sp).Opacity(tw).Scale(tr).Bg(ui.Hex(0x2563EB))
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
				ui.Box(c).Size(ui.Px(12), ui.Px(12)).Opacity(st.Progress).Bg(ui.Hex(0xF59E0B))
			})

			ui.PresenceCustom(c, showCust.Get(c), func(c *ui.Ctx, st ui.PresenceState) {
				if !st.Exiting {
					_ = ui.Use(c, func() *posDispose {
						custMounts++
						return &posDispose{id: 4, disposed: &disposed}
					})
				}
				if st.Exiting {
					st.Done()
				}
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
				ui.Box(c).Size(ui.Px(40), ui.Px(20)).TranslateX(sp).Bg(ui.Hex(0x3B82F6))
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
			ui.Box(c.KeyStr("card-a")).Size(ui.Px(80), ui.Px(40)).Body(func() {
				ptrA = ui.Use(c.KeyStr("hover"), func() *int { x := 1; return &x })
				target := float32(0)
				if step > 0 {
					target = 100
				}
				animA = ui.AnimateFloat(c.KeyStr("anim"), target, ui.SpringSpec{Stiffness: 400, Damping: 35, Mass: 1})
				ui.Presence(c.KeyStr("pres"), true, motion.TransitionSpec{Instant: true}, func(c *ui.Ctx, _ ui.PresenceState) {
					presPtrA = ui.Use(c.KeyStr("pstate"), func() *posDispose {
						return &posDispose{id: 1, disposed: &presDisposed}
					})
					ui.Box(c).Size(ui.Px(10), ui.Px(10))
				})
			})
			ui.Box(c.KeyStr("card-b")).Size(ui.Px(80), ui.Px(40)).Body(func() {
				ptrB = ui.Use(c.KeyStr("hover"), func() *int { x := 2; return &x })
				animB = ui.AnimateFloat(c.KeyStr("anim"), 0, ui.SpringSpec{Stiffness: 400, Damping: 35, Mass: 1})
				ui.Presence(c.KeyStr("pres"), true, motion.TransitionSpec{Instant: true}, func(c *ui.Ctx, _ ui.PresenceState) {
					presPtrB = ui.Use(c.KeyStr("pstate"), func() *posDispose {
						return &posDispose{id: 2, disposed: &presDisposed}
					})
					ui.Box(c).Size(ui.Px(10), ui.Px(10))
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
		ui.Col(c.KeyStr("root")).Size(ui.Fill, ui.Fill).Body(func() {
			dupPtr1 = ui.Use(c.KeyStr("dup-use"), func() *int { x := 10; return &x })
			dupPtr2 = ui.Use(c.KeyStr("dup-use"), func() *int { x := 20; return &x })

			t1 := float32(0)
			if step > 0 {
				t1 = 100
			}
			dupAnim1 = ui.AnimateFloat(c.KeyStr("dup-anim"), t1, ui.SpringSpec{Stiffness: 400, Damping: 35, Mass: 1})
			dupAnim2 = ui.AnimateFloat(c.KeyStr("dup-anim"), 0, ui.SpringSpec{Stiffness: 400, Damping: 35, Mass: 1})

			ui.Presence(c.KeyStr("dup-pres"), true, motion.TransitionSpec{Instant: true}, func(c *ui.Ctx, _ ui.PresenceState) {
				dupPres1 = ui.Use(c.KeyStr("inner"), func() *posDispose {
					return &posDispose{id: 11, disposed: &dupDisposed}
				})
				ui.Box(c).Size(ui.Px(10), ui.Px(10))
			})
			ui.Presence(c.KeyStr("dup-pres"), true, motion.TransitionSpec{Instant: true}, func(c *ui.Ctx, _ ui.PresenceState) {
				dupPres2 = ui.Use(c.KeyStr("inner"), func() *posDispose {
					return &posDispose{id: 22, disposed: &dupDisposed}
				})
				ui.Box(c).Size(ui.Px(10), ui.Px(10))
			})

			// Initial Snap immediately followed by non-snap Follow reuses cleanly without duplicate warning.
			if step == 0 {
				_ = ui.AnimateFloatSnap(c.KeyStr("jump-follow"), 0, true, ui.SpringSpec{Stiffness: 400, Damping: 35, Mass: 1})
			}
			jumpVal = ui.AnimateFloatSnap(c.KeyStr("jump-follow"), 100, false, ui.SpringSpec{Stiffness: 400, Damping: 35, Mass: 1})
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
