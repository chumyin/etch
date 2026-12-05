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
