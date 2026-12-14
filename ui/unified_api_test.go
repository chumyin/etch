package ui

import (
	"fmt"
	"sync/atomic"
	"testing"
	"time"

	osinput "github.com/ekesti/etch/internal/os/input"
	"github.com/ekesti/etch/internal/rt"
)

func TestScopeRebuildsOnParentPropsAndIsolatesInnerState(t *testing.T) {
	t.Parallel()
	outerProp := NewState("v1")
	innerCount := NewState(0)
	var outerBuilds, innerBuilds int
	var seenProp string
	var seenInner int

	v := newView(rt.NewSurface(nil, 200, 100, 1), func(c *Ctx) {
		outerBuilds++
		prop := outerProp.Get(c)
		Scope(c, func(sc *Ctx) {
			innerBuilds++
			seenProp = prop
			seenInner = innerCount.Get(sc)
			Box(sc).Size(Px(40), Px(20))
		})
	}, ViewOptions{DisableTasks: true})
	defer v.Detach()

	v.rebuildFrame()
	if outerBuilds != 1 || innerBuilds != 1 || seenProp != "v1" || seenInner != 0 {
		t.Fatalf("init: outer=%d inner=%d prop=%q cnt=%d", outerBuilds, innerBuilds, seenProp, seenInner)
	}

	// Updating parent prop MUST re-run Scope with fresh prop (never silently stale).
	outerProp.Set("v2")
	v.rebuildFrame()
	if outerBuilds != 2 || innerBuilds != 2 || seenProp != "v2" {
		t.Fatalf("parent prop update: outer=%d inner=%d prop=%q, want 2/2/v2", outerBuilds, innerBuilds, seenProp)
	}

	// Updating inner State MUST rebuild ONLY Scope, NOT outer parent.
	innerCount.Set(7)
	v.rebuildFrame()
	if outerBuilds != 2 || innerBuilds != 3 || seenProp != "v2" || seenInner != 7 {
		t.Fatalf("inner state update: outer=%d inner=%d prop=%q cnt=%d, want 2/3/v2/7", outerBuilds, innerBuilds, seenProp, seenInner)
	}
}

func TestMemoSkipsCleanSubtreeAndZeroAllocs(t *testing.T) {
	type cardProps struct {
		id       int
		selected bool
		label    string
	}

	parentTick := NewState(0)
	cardPropSt := NewState(cardProps{id: 1, selected: false, label: "Alpha"})
	innerBadge := NewState(10)

	var parentBuilds, pureMemoBuilds, propMemoBuilds int
	var seenProps cardProps
	var seenBadge int

	v := newView(rt.NewSurface(nil, 200, 100, 1), func(c *Ctx) {
		parentBuilds++
		_ = parentTick.Get(c)
		p := cardPropSt.Get(c)

		Memo(c, struct{}{}, func(sc *Ctx) {
			pureMemoBuilds++
			seenBadge = innerBadge.Get(sc)
			Box(sc).Size(Px(20), Px(20))
		})

		Memo(c, p, func(sc *Ctx) {
			propMemoBuilds++
			seenProps = p
			Box(sc).Size(Px(40), Px(20))
		})
	}, ViewOptions{DisableTasks: true})
	defer v.Detach()

	v.rebuildFrame()
	if parentBuilds != 1 || pureMemoBuilds != 1 || propMemoBuilds != 1 || seenBadge != 10 || seenProps.label != "Alpha" {
		t.Fatalf("init: parent=%d pure=%d prop=%d badge=%d props=%+v", parentBuilds, pureMemoBuilds, propMemoBuilds, seenBadge, seenProps)
	}

	// Parent rebuild with unchanged deps -> BOTH Memo scopes must skip!
	parentTick.Set(1)
	v.rebuildFrame()
	if parentBuilds != 2 || pureMemoBuilds != 1 || propMemoBuilds != 1 {
		t.Fatalf("clean skip failed: parent=%d pure=%d prop=%d, want 2/1/1", parentBuilds, pureMemoBuilds, propMemoBuilds)
	}

	// Change cardProps -> propMemo rebuilds, pureMemo stays skipped.
	cardPropSt.Set(cardProps{id: 1, selected: true, label: "Beta"})
	v.rebuildFrame()
	if parentBuilds != 3 || pureMemoBuilds != 1 || propMemoBuilds != 2 || !seenProps.selected || seenProps.label != "Beta" {
		t.Fatalf("prop change: parent=%d pure=%d prop=%d props=%+v", parentBuilds, pureMemoBuilds, propMemoBuilds, seenProps)
	}

	// Change innerBadge -> ONLY pureMemo rebuilds, parent and propMemo stay skipped.
	innerBadge.Set(42)
	v.rebuildFrame()
	if parentBuilds != 3 || pureMemoBuilds != 2 || propMemoBuilds != 2 || seenBadge != 42 {
		t.Fatalf("inner state change: parent=%d pure=%d prop=%d badge=%d", parentBuilds, pureMemoBuilds, propMemoBuilds, seenBadge)
	}

	// Verify 0 heap allocs/op inside Memo itself on steady-state clean skip AND deps-change
	// for both struct{}{} and multi-field comparable struct deps.
	var step int
	var dynProps cardProps
	pureFn := func(sc *Ctx) {
		_ = innerBadge.Get(sc)
		Box(sc).Size(Px(20), Px(20))
	}
	propFn := func(sc *Ctx) {
		Box(sc).Size(Px(40), Px(20))
	}
	vAlloc := newView(rt.NewSurface(nil, 200, 100, 1), func(c *Ctx) {
		_ = parentTick.Get(c)
		Memo(c, struct{}{}, pureFn)
		Memo(c, dynProps, propFn)
	}, ViewOptions{DisableTasks: true})
	defer vAlloc.Detach()
	vAlloc.rebuildFrame()

	allocsSkip := testing.AllocsPerRun(100, func() {
		step++
		parentTick.Set(step)
		vAlloc.rebuildFrame()
	})
	if allocsSkip != 0 {
		t.Fatalf("steady-state Memo clean skip allocs = %v, want 0", allocsSkip)
	}

	allocsDirty := testing.AllocsPerRun(100, func() {
		step++
		dynProps.id = step
		dynProps.selected = step%2 == 0
		parentTick.Set(step)
		vAlloc.rebuildFrame()
	})
	if allocsDirty != 0 {
		t.Fatalf("steady-state Memo deps-change rebuild allocs = %v, want 0", allocsDirty)
	}
}

func TestEnvAutoSubscriptionInMemoAndCleanup(t *testing.T) {
	t.Parallel()
	surf := rt.NewSurface(nil, 300, 200, 1)
	showEnvChild := NewState(true)

	var (
		outerMemoBuilds int
		envMemoBuilds   int
		prefMemoBuilds  int
		seenDark        bool
		seenTextScale   float32
		seenHC          bool
	)

	v := newView(surf, func(c *Ctx) {
		if showEnvChild.Get(c) {
			// Outer clean Memo does NOT read Env; inner Memo DOES read Env.
			Memo(c, struct{}{}, func(c *Ctx) {
				outerMemoBuilds++
				Memo(c, struct{}{}, func(c *Ctx) {
					envMemoBuilds++
					seenDark = c.Env().Dark
					Box(c).Size(Px(20), Px(20))
				})
				Memo(c, struct{}{}, func(c *Ctx) {
					prefMemoBuilds++
					seenTextScale = c.TextScale()
					seenHC = c.HighContrast()
					Box(c).Size(Px(20), Px(20))
				})
			})
		}
	}, ViewOptions{DisableTasks: true})
	defer v.Detach()

	v.rebuildFrame()
	if outerMemoBuilds != 1 || envMemoBuilds != 1 || prefMemoBuilds != 1 || seenDark || seenTextScale != 1 || seenHC {
		t.Fatalf("init: outer=%d env=%d pref=%d dark=%v ts=%v hc=%v",
			outerMemoBuilds, envMemoBuilds, prefMemoBuilds, seenDark, seenTextScale, seenHC)
	}
	if len(v.envScopes) != 2 {
		t.Fatalf("expected 2 subscribed envScopes, got %d", len(v.envScopes))
	}

	// 1. Toggle EnvDark -> ONLY envMemo rebuilds; outerMemo AND prefMemo stay clean!
	surf.SetEnv(osinput.Env{Dark: true, Preferences: osinput.Preferences{TextScale: 1}}, osinput.EnvDark)
	v.rebuildFrame()
	if !seenDark || envMemoBuilds != 2 {
		t.Fatalf("EnvDark did not invalidate Memo reading c.Env(): dark=%v envBuilds=%d", seenDark, envMemoBuilds)
	}
	if outerMemoBuilds != 1 {
		t.Fatalf("outer clean Memo should not rebuild on inner EnvDark change: outer=%d", outerMemoBuilds)
	}
	if prefMemoBuilds != 1 {
		t.Fatalf("Memo reading only TextScale/HighContrast should not rebuild on EnvDark: pref=%d", prefMemoBuilds)
	}

	// 2. Toggle EnvPreferences (TextScale + HighContrast) -> BOTH envMemo and prefMemo rebuild!
	surf.SetEnv(osinput.Env{
		Dark:        true,
		Preferences: osinput.Preferences{TextScale: 1.5, HighContrast: true},
	}, osinput.EnvPreferences)
	v.rebuildFrame()
	if envMemoBuilds != 3 || prefMemoBuilds != 2 || seenTextScale != 1.5 || !seenHC {
		t.Fatalf("EnvPreferences update: env=%d pref=%d ts=%v hc=%v, want 3/2/1.5/true",
			envMemoBuilds, prefMemoBuilds, seenTextScale, seenHC)
	}
	if outerMemoBuilds != 1 {
		t.Fatalf("outer clean Memo should still not rebuild: outer=%d", outerMemoBuilds)
	}

	// 3. Unmount scopes -> v.envScopes must be cleaned up cleanly (no leak).
	showEnvChild.Set(false)
	v.rebuildFrame()
	if len(v.envScopes) != 0 {
		t.Fatalf("expected 0 envScopes after unmount, got %d", len(v.envScopes))
	}

	// 4. For item scope reading c.Env() auto-invalidates when EnvDark changes.
	rows := []int{1, 2}
	var itemBuilds [3]int
	var itemDark [3]bool
	surfFor := rt.NewSurface(nil, 300, 200, 1)
	vFor := newView(surfFor, func(c *Ctx) {
		Col(c).Size(Px(300), Px(200)).Body(func() {
			For(c, rows, func(id int) int { return id }, func(ic *Ctx, id int) {
				itemBuilds[id]++
				itemDark[id] = ic.Env().Dark
				Box(ic).Size(Fill, Px(24))
			})
		})
	}, ViewOptions{DisableTasks: true})
	defer vFor.Detach()
	vFor.rebuildFrame()
	if itemBuilds[1] != 1 || itemBuilds[2] != 1 || itemDark[1] || itemDark[2] {
		t.Fatalf("For Env init: builds=%v dark=%v", itemBuilds, itemDark)
	}
	surfFor.SetEnv(osinput.Env{Dark: true}, osinput.EnvDark)
	vFor.rebuildFrame()
	if itemBuilds[1] != 2 || itemBuilds[2] != 2 || !itemDark[1] || !itemDark[2] {
		t.Fatalf("For item scope did not invalidate on EnvDark: builds=%v dark=%v", itemBuilds, itemDark)
	}
}

func TestForUnifiedOpts(t *testing.T) {
	t.Parallel()
	type item struct{ id int }
	items := make([]item, 120)
	for i := range items {
		items[i] = item{id: i + 1}
	}

	// 1. VirtualizeNever builds all items eagerly even inside a small vertical scroll.
	var eagerBuilds atomic.Int32
	vEager := newView(rt.NewSurface(nil, 300, 200, 1), func(c *Ctx) {
		Col(c).Size(Px(300), Px(200)).Scroll(ScrollOpts{Axes: ScrollVertical}).Body(func() {
			Col(c).Size(Fill, Hug).Body(func() {
				For(c, items, func(it item) int { return it.id }, func(ic *Ctx, it item) {
					eagerBuilds.Add(1)
					Box(ic).Size(Fill, Px(30))
				}, ForOpts{Virtualize: ForVirtualizeNever})
			})
		})
	}, ViewOptions{DisableTasks: true})
	defer vEager.Detach()
	_, _ = vEager.stepFrame(16*time.Millisecond, 16*time.Millisecond)
	if eagerBuilds.Load() != 120 {
		t.Fatalf("For(VirtualizeNever) built %d items, want 120", eagerBuilds.Load())
	}

	// 2. UniformExtent defers offscreen items without probing.
	var lazyBuilds atomic.Int32
	vLazy := newView(rt.NewSurface(nil, 300, 200, 1), func(c *Ctx) {
		Col(c).Size(Px(300), Px(200)).Scroll(ScrollOpts{Axes: ScrollVertical}).Body(func() {
			Col(c).Size(Fill, Hug).Body(func() {
				For(c, items, func(it item) int { return it.id }, func(ic *Ctx, it item) {
					lazyBuilds.Add(1)
					Box(ic).Size(Fill, Px(30))
				}, ForOpts{UniformExtent: 30})
			})
		})
	}, ViewOptions{DisableTasks: true})
	defer vLazy.Detach()
	_, _ = vLazy.stepFrame(16*time.Millisecond, 16*time.Millisecond)
	if lazyBuilds.Load() >= 120 {
		t.Fatalf("For(UniformExtent) expected deferred offscreen items (<120 built), got %d", lazyBuilds.Load())
	}
}

func TestAfterUnifiedOptionalKey(t *testing.T) {
	t.Parallel()
	tick := NewState(0)
	key := NewState(uint64(1))
	var unkeyedFired, keyedFired int

	v := newView(rt.NewSurface(nil, 100, 100, 1), func(c *Ctx) {
		_ = tick.Get(c)
		After(c, true, 40*time.Millisecond, func() { unkeyedFired++ })
		After(c, true, 40*time.Millisecond, func() { keyedFired++ }, key.Get(c))
	}, ViewOptions{DisableTasks: true})
	defer v.Detach()

	_, _ = v.stepFrame(0, 0)
	_, _ = v.stepFrame(50*time.Millisecond, 50*time.Millisecond)
	if unkeyedFired != 1 || keyedFired != 1 {
		t.Fatalf("initial fire: unkeyed=%d keyed=%d, want 1/1", unkeyedFired, keyedFired)
	}

	// Parent rebuild without changing key -> neither re-arms.
	tick.Set(1)
	_, _ = v.stepFrame(50*time.Millisecond, 100*time.Millisecond)
	if unkeyedFired != 1 || keyedFired != 1 {
		t.Fatalf("unexpected re-fire without key change: unkeyed=%d keyed=%d", unkeyedFired, keyedFired)
	}

	// Bump key -> keyed After re-arms and fires; unkeyed stays one-shot.
	key.Set(2)
	_, _ = v.stepFrame(10*time.Millisecond, 110*time.Millisecond)
	_, _ = v.stepFrame(50*time.Millisecond, 160*time.Millisecond)
	if unkeyedFired != 1 || keyedFired != 2 {
		t.Fatalf("after key bump: unkeyed=%d keyed=%d, want 1/2", unkeyedFired, keyedFired)
	}
}

func TestUnifiedMotionConstructorsWithOptionalFrom(t *testing.T) {
	t.Parallel()
	surf := rt.NewSurface(nil, 200, 100, 1)
	var spRest, spFrom, trRest, trFrom Float
	var afRest, afFrom float32

	v := newView(surf, func(c *Ctx) {
		spRest = Spring(c, 1, SpringSnappy())
		spFrom = Spring(c, 1, SpringSnappy(), 0)
		trRest = Transition(c, 1, TransitionSpec{Duration: 100 * time.Millisecond})
		trFrom = Transition(c, 1, TransitionSpec{Duration: 100 * time.Millisecond}, 0)
		afRest = AnimateFloat(c, 100, SpringSnappy().ForDIP())
		afFrom = AnimateFloat(c, 100, SpringSnappy().ForDIP(), 0)
		Box(c).Size(Px(40), Px(40))
	}, ViewOptions{DisableTasks: true})
	defer v.Detach()

	_, _ = v.stepFrame(0, 0)
	if spRest.Value() != 1 || trRest.Value() != 1 || afRest != 100 {
		t.Fatalf("default initial values mismatch: sp=%v tr=%v af=%v", spRest.Value(), trRest.Value(), afRest)
	}
	if spFrom.Value() != 0 || trFrom.Value() != 0 || afFrom != 0 {
		t.Fatalf("explicit from values mismatch on mount: sp=%v tr=%v af=%v", spFrom.Value(), trFrom.Value(), afFrom)
	}

	// Advance time -> all `from` animations must progress toward targets.
	now := time.Duration(0)
	for range 60 {
		now += 16 * time.Millisecond
		_, _ = v.stepFrame(16*time.Millisecond, now)
	}
	if afFrom < 95 {
		t.Fatalf("AnimateFloat(..., from) did not settle toward 100, got %v", afFrom)
	}
	bank := surf.ChannelBank()
	if ch, _, ok := v.resolveFloatChannel(spFrom, &v.ctx); ok {
		if val, valid := bank.Value(ch); !valid || val < 0.95 {
			t.Fatalf("Spring(..., from) did not settle toward 1, got %v (valid=%v)", val, valid)
		}
	}
	if ch, _, ok := v.resolveFloatChannel(trFrom, &v.ctx); ok {
		if val, valid := bank.Value(ch); !valid || val < 0.95 {
			t.Fatalf("Transition(..., from) did not settle toward 1, got %v (valid=%v)", val, valid)
		}
	}
}

func TestContextKeyGetAndGroupAndVariadicZeroAllocs(t *testing.T) {
	key := NewContext("fallback")
	st := NewState("reactive")
	var gotFallback, gotProvided, gotState string

	v := newView(rt.NewSurface(nil, 200, 100, 1), func(c *Ctx) {
		gotFallback = key.Get(c)
		Provide(c, key, "static", func() {
			gotProvided = key.Get(c)
		})
		ProvideState(c, key, st, func() {
			gotState = key.Get(c)
		})
		Group(c, func(gc *Ctx) {
			Box(gc).Size(Px(20), Px(20)).BindOpacity(GroupHover(gc))
		})
		Group(c, func(gc *Ctx) {
			Box(gc).Size(Px(20), Px(20)).BindOpacity(GroupHover(gc))
		}, SpringSnappy())
	}, ViewOptions{DisableTasks: true})
	defer v.Detach()
	v.rebuildFrame()
	if gotFallback != "fallback" || gotProvided != "static" || gotState != "reactive" {
		t.Fatalf("ContextKey.Get = (%q, %q, %q), want (fallback, static, reactive)", gotFallback, gotProvided, gotState)
	}

	// Verify 0 steady-state allocs for variadic After, Spring, Transition, AnimateFloat (both omitted and provided).
	tick := NewState(0)
	noop := func() {}
	specS := SpringSnappy()
	specT := TransitionSpec{Duration: 100 * time.Millisecond}

	vA := newView(rt.NewSurface(nil, 200, 100, 1), func(c *Ctx) {
		_ = tick.Get(c)
		After(c, false, 10*time.Millisecond, noop)
		After(c, false, 10*time.Millisecond, noop, 1)
		_ = Spring(c, 1, specS)
		_ = Spring(c, 1, specS, 0)
		_ = Transition(c, 1, specT)
		_ = Transition(c, 1, specT, 0)
		_ = AnimateFloat(c, 1, specS)
		_ = AnimateFloat(c, 1, specS, 0)
	}, ViewOptions{DisableTasks: true})
	defer vA.Detach()
	vA.rebuildFrame()

	var step int
	allocs := testing.AllocsPerRun(50, func() {
		step++
		tick.Set(step)
		vA.rebuildFrame()
	})
	if allocs != 0 {
		t.Fatalf("steady-state variadic After/Spring/Transition/AnimateFloat allocs = %v, want 0", allocs)
	}
}

func BenchmarkMemoCleanSkip_StructEmpty(b *testing.B) {
	tick := NewState(0)
	v := newView(rt.NewSurface(nil, 400, 300, 1), func(c *Ctx) {
		_ = tick.Get(c)
		Memo(c, struct{}{}, func(sc *Ctx) {
			Box(sc).Size(Px(100), Px(40))
		})
	}, ViewOptions{DisableTasks: true})
	defer v.Detach()
	v.rebuildFrame()

	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		tick.Set(i + 1)
		v.rebuildFrame()
	}
}

func BenchmarkMemoCleanSkip_PropsStruct(b *testing.B) {
	type benchProps struct {
		id       int
		selected bool
		width    float32
		title    string
	}
	tick := NewState(0)
	props := benchProps{id: 42, selected: true, width: 240, title: fmt.Sprintf("Row %d", 42)}
	fn := func(sc *Ctx) {
		Box(sc).Size(Px(props.width), Px(40))
	}
	v := newView(rt.NewSurface(nil, 400, 300, 1), func(c *Ctx) {
		_ = tick.Get(c)
		Memo(c, props, fn)
	}, ViewOptions{DisableTasks: true})
	defer v.Detach()
	v.rebuildFrame()

	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		tick.Set(i + 1)
		v.rebuildFrame()
	}
}
