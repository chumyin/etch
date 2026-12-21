package ui

import (
	"math"
	"slices"
	"testing"
	"time"

	"ekesti.dev/etch/internal/os/input"
	"ekesti.dev/etch/internal/rt"
)

func TestPointerZoomHitTestLocalCoordsAndFields(t *testing.T) {
	t.Parallel()
	var got InputEvent
	var calls int
	var targetKey NodeKey

	v := newView(rt.NewSurface(nil, 400, 300, 1), func(c *Ctx) {
		Box(c).Pos(40, 60).Size(Px(200), Px(120)).OnPointerZoom(func(ev *InputEvent) {
			calls++
			got = *ev
			ev.PreventDefault()
		})
		// Second target via Input{OnPointerZoom: ...}
		h := Box(c).Pos(260, 60).Size(Px(100), Px(100)).Input(Input{
			OnPointerZoom: func(ev *InputEvent) {
				calls++
				got = *ev
				ev.StopPropagation()
			},
		})
		targetKey = h.Key()
	}, RootOpts{})
	defer v.Detach()
	v.stepFrame(16*time.Millisecond, 100*time.Millisecond)

	// Hit first box (registered via Node.OnPointerZoom).
	out := v.dispatchEvent(input.SurfaceEvent{
		Kind:      input.PointerZoom,
		X:         90,
		Y:         105,
		Scale:     1.25,
		Mods:      input.ModCtrl | input.ModShift,
		Timestamp: 120 * time.Millisecond,
	})
	if out != input.OutcomeHandled {
		t.Fatalf("first box PointerZoom outcome = %v, want OutcomeHandled", out)
	}
	if calls != 1 {
		t.Fatalf("calls = %d, want 1", calls)
	}
	if got.Kind != EventPointerZoom || got.Phase != PhaseTarget {
		t.Fatalf("Kind=%v Phase=%v, want EventPointerZoom/PhaseTarget", got.Kind, got.Phase)
	}
	if got.WindowX != 90 || got.WindowY != 105 || got.LocalX != 50 || got.LocalY != 45 {
		t.Fatalf("coords = win(%v,%v) local(%v,%v), want win(90,105) local(50,45)",
			got.WindowX, got.WindowY, got.LocalX, got.LocalY)
	}
	if math.Abs(float64(got.Scale-1.25)) > 1e-5 {
		t.Fatalf("Scale = %v, want 1.25", got.Scale)
	}
	if got.Mods != input.ModCtrl|input.ModShift {
		t.Fatalf("Mods = %v, want Ctrl|Shift", got.Mods)
	}
	if got.Timestamp != 120*time.Millisecond {
		t.Fatalf("Timestamp = %v, want 120ms", got.Timestamp)
	}

	// Hit second box (registered via Input{OnPointerZoom: ...}).
	out = v.dispatchEvent(input.SurfaceEvent{
		Kind:  input.PointerZoom,
		X:     300,
		Y:     100,
		Scale: 0.75,
	})
	if out != input.OutcomeHandled || calls != 2 {
		t.Fatalf("second box outcome=%v calls=%d, want OutcomeHandled/2", out, calls)
	}
	if got.Target != targetKey || got.Current != targetKey {
		t.Fatalf("Target/Current = %v/%v, want %v", got.Target, got.Current, targetKey)
	}
	if got.LocalX != 40 || got.LocalY != 40 || math.Abs(float64(got.Scale-0.75)) > 1e-5 {
		t.Fatalf("second box local=(%v,%v) scale=%v, want (40,40) 0.75", got.LocalX, got.LocalY, got.Scale)
	}
	if got.Timestamp != v.Now() {
		t.Fatalf("zero-timestamp event Timestamp = %v, want v.Now()=%v", got.Timestamp, v.Now())
	}

	// Miss both boxes -> OutcomeIgnored, no callback.
	out = v.dispatchEvent(input.SurfaceEvent{Kind: input.PointerZoom, X: 10, Y: 10, Scale: 1.5})
	if out != input.OutcomeIgnored || calls != 2 {
		t.Fatalf("miss outcome=%v calls=%d, want OutcomeIgnored/2", out, calls)
	}
}

func TestPointerZoomCaptureBubbleStopPropagationAndChaining(t *testing.T) {
	t.Parallel()
	var order []string
	stopChild := false
	stopCapture := false
	preventParent := false
	tick := NewState(0)
	var parentKey, childKey NodeKey

	v := newView(rt.NewSurface(nil, 400, 300, 1), func(c *Ctx) {
		_ = tick.Get(c)
		p := Box(c).Pos(20, 20).Size(Px(300), Px(220)).
			Input(Input{
				OnCapture: func(ev *InputEvent) {
					if ev.Kind == EventPointerZoom {
						order = append(order, "parent:capture")
						if stopCapture {
							ev.StopPropagation()
						}
					}
				},
				OnPointerZoom: func(ev *InputEvent) {
					if ev.Phase != PhaseBubble || ev.Target != childKey || ev.Current != parentKey {
						t.Errorf("parent bubble mismatch: phase=%v target=%v current=%v", ev.Phase, ev.Target, ev.Current)
					}
					if ev.LocalX != 80 || ev.LocalY != 70 {
						t.Errorf("parent local = (%v,%v), want (80,70)", ev.LocalX, ev.LocalY)
					}
					order = append(order, "parent:bubble1")
					if preventParent {
						ev.PreventDefault()
					}
				},
			}).
			OnPointerZoom(func(ev *InputEvent) {
				order = append(order, "parent:bubble2")
			})
		parentKey = p.Key()
		p.Body(func() {
			ch := Box(c).Pos(30, 40).Size(Px(120), Px(100)).
				OnPointerZoom(func(ev *InputEvent) {
					if ev.Phase != PhaseTarget || ev.LocalX != 50 || ev.LocalY != 30 {
						t.Errorf("child target mismatch: phase=%v local=(%v,%v)", ev.Phase, ev.LocalX, ev.LocalY)
					}
					order = append(order, "child:target1")
					if stopChild {
						ev.StopPropagation()
					}
				}).
				Input(Input{
					OnPointerZoom: func(ev *InputEvent) {
						order = append(order, "child:target2")
					},
				})
			childKey = ch.Key()
		})
	}, RootOpts{})
	defer v.Detach()
	v.stepFrame(16*time.Millisecond, 16*time.Millisecond)

	// Trigger a rebuild so reused-node handler chaining is exercised (no duplicates).
	tick.Set(1)
	v.stepFrame(16*time.Millisecond, 32*time.Millisecond)

	// 1. Unhandled: full capture -> target -> bubble order, returns OutcomeIgnored.
	out := v.dispatchEvent(input.SurfaceEvent{Kind: input.PointerZoom, X: 100, Y: 90, Scale: 1.1})
	if out != input.OutcomeIgnored {
		t.Fatalf("unhandled outcome = %v, want OutcomeIgnored", out)
	}
	want := []string{"parent:capture", "child:target1", "child:target2", "parent:bubble1", "parent:bubble2"}
	if !slices.Equal(order, want) {
		t.Fatalf("order = %v, want %v", order, want)
	}

	// 2. PreventDefault in parent marks OutcomeHandled without stopping same-node chain.
	order = order[:0]
	preventParent = true
	out = v.dispatchEvent(input.SurfaceEvent{Kind: input.PointerZoom, X: 100, Y: 90, Scale: 1.2})
	if out != input.OutcomeHandled {
		t.Fatalf("prevented outcome = %v, want OutcomeHandled", out)
	}
	if !slices.Equal(order, want) {
		t.Fatalf("prevented order = %v, want %v", order, want)
	}

	// 3. StopPropagation in child's first handler stops both child's second handler and parent bubble.
	order = order[:0]
	preventParent = false
	stopChild = true
	out = v.dispatchEvent(input.SurfaceEvent{Kind: input.PointerZoom, X: 100, Y: 90, Scale: 1.3})
	if out != input.OutcomeHandled {
		t.Fatalf("child stopProp outcome = %v, want OutcomeHandled", out)
	}
	if !slices.Equal(order, []string{"parent:capture", "child:target1"}) {
		t.Fatalf("child stopProp order = %v, want [parent:capture child:target1]", order)
	}

	// 4. StopPropagation in capture halts before target.
	order = order[:0]
	stopCapture = true
	out = v.dispatchEvent(input.SurfaceEvent{Kind: input.PointerZoom, X: 100, Y: 90, Scale: 1.4})
	if out != input.OutcomeHandled {
		t.Fatalf("capture stopProp outcome = %v, want OutcomeHandled", out)
	}
	if !slices.Equal(order, []string{"parent:capture"}) {
		t.Fatalf("capture stopProp order = %v, want [parent:capture]", order)
	}
}

func TestPointerZoomTransformsClipsOpaquePassThroughAndModal(t *testing.T) {
	t.Parallel()
	var lastLocalX, lastLocalY float32
	var xfHits, clipHits, underHits, modalBehindHits, modalInsideHits int
	showModal := NewState(false)

	v := newView(rt.NewSurface(nil, 600, 400, 1), func(c *Ctx) {
		// 1. Transformed node: Pos(10, 20) Size(100, 60), Translate(50, 40), Scale(2) around default center (60, 50)
		// -> screen center is (110, 90), screen bounds [10..210, 30..150].
		Box(c).Pos(10, 20).Size(Px(100), Px(60)).Translate(50, 40).Scale(2).
			OnPointerZoom(func(ev *InputEvent) {
				xfHits++
				lastLocalX, lastLocalY = ev.LocalX, ev.LocalY
				ev.StopPropagation()
			})

		// 2. Clipped child: parent clips to [240..320, 20..100], child extends to [240..400, 20..100].
		Box(c).Pos(240, 20).Size(Px(80), Px(80)).Clip(ClipRect).Body(func() {
			Box(c).Pos(0, 0).Size(Px(160), Px(80)).OnPointerZoom(func(ev *InputEvent) {
				clipHits++
				ev.StopPropagation()
			})
		})

		// 3. Opaque vs PassThrough vs PassThroughSubtree overlays on top of a zoom target at [20..220, 200..340].
		ZStack(c).Pos(20, 200).Size(Px(200), Px(140)).Body(func() {
			Box(c).Pos(0, 0).Size(Px(200), Px(140)).OnPointerZoom(func(ev *InputEvent) {
				underHits++
				ev.StopPropagation()
			})
			// Left third [20..80, 200..340]: Opaque blocker (no zoom handler).
			Box(c).Pos(0, 0).Size(Px(60), Px(140)).Opaque()
			// Middle third [80..140, 200..340]: PassThrough sibling (must let zoom reach under).
			Box(c).Pos(60, 0).Size(Px(60), Px(140)).OnClick(func(*InputEvent) {}).PassThrough()
			// Right third [140..200, 200..340]: PassThroughSubtree with an Opaque child inside (must let zoom reach under).
			Box(c).Pos(120, 0).Size(Px(60), Px(140)).PassThroughSubtree().Body(func() {
				Box(c).Pos(0, 0).Size(Px(60), Px(140)).Opaque()
			})
		})

		// 4. Modal portal blocking behind-modal zoom while allowing inside-modal zoom.
		Box(c).Pos(380, 200).Size(Px(180), Px(140)).OnPointerZoom(func(ev *InputEvent) {
			modalBehindHits++
			ev.StopPropagation()
		})
		if showModal.Get(c) {
			Box(c).Portal(PortalOpts{Modal: true, ZOrder: 100}).Pos(400, 220).Size(Px(100), Px(80)).
				OnPointerZoom(func(ev *InputEvent) {
					modalInsideHits++
					ev.StopPropagation()
				})
		}
	}, RootOpts{})
	defer v.Detach()
	v.stepFrame(16*time.Millisecond, 16*time.Millisecond)

	// Transformed hit: screen (150, 110) is (+40, +20) from center (110, 90) at 2x scale -> local (50+20, 30+10) = (70, 40).
	if out := v.dispatchEvent(input.SurfaceEvent{Kind: input.PointerZoom, X: 150, Y: 110, Scale: 1.5}); out != input.OutcomeHandled || xfHits != 1 {
		t.Fatalf("transformed hit failed: out=%v xfHits=%d", out, xfHits)
	}
	if math.Abs(float64(lastLocalX-70)) > 0.5 || math.Abs(float64(lastLocalY-40)) > 0.5 {
		t.Fatalf("transformed local = (%v,%v), want ~(70,40)", lastLocalX, lastLocalY)
	}
	// Transformed miss outside scaled bounds [10..210, 30..150].
	if out := v.dispatchEvent(input.SurfaceEvent{Kind: input.PointerZoom, X: 215, Y: 90, Scale: 1.5}); out != input.OutcomeIgnored || xfHits != 1 {
		t.Fatalf("transformed miss failed: out=%v xfHits=%d", out, xfHits)
	}

	// Clipped node: inside [240..320] hits, clipped-out [350, 60] misses.
	if out := v.dispatchEvent(input.SurfaceEvent{Kind: input.PointerZoom, X: 280, Y: 60, Scale: 1.2}); out != input.OutcomeHandled || clipHits != 1 {
		t.Fatalf("inside clip hit failed: out=%v clipHits=%d", out, clipHits)
	}
	if out := v.dispatchEvent(input.SurfaceEvent{Kind: input.PointerZoom, X: 350, Y: 60, Scale: 1.2}); out != input.OutcomeIgnored || clipHits != 1 {
		t.Fatalf("outside clip must miss: out=%v clipHits=%d", out, clipHits)
	}

	// Opaque blocker stops zoom from reaching under-box.
	if out := v.dispatchEvent(input.SurfaceEvent{Kind: input.PointerZoom, X: 50, Y: 270, Scale: 1.2}); out != input.OutcomeIgnored || underHits != 0 {
		t.Fatalf("opaque overlay must block zoom: out=%v underHits=%d", out, underHits)
	}
	// PassThrough sibling allows zoom through to under-box.
	if out := v.dispatchEvent(input.SurfaceEvent{Kind: input.PointerZoom, X: 110, Y: 270, Scale: 1.2}); out != input.OutcomeHandled || underHits != 1 {
		t.Fatalf("PassThrough must allow zoom through: out=%v underHits=%d", out, underHits)
	}
	// PassThroughSubtree allows zoom through even when subtree contains an Opaque child.
	if out := v.dispatchEvent(input.SurfaceEvent{Kind: input.PointerZoom, X: 170, Y: 270, Scale: 1.2}); out != input.OutcomeHandled || underHits != 2 {
		t.Fatalf("PassThroughSubtree must allow zoom through: out=%v underHits=%d", out, underHits)
	}

	// Modal portal open: behind-modal box is blocked, inside-modal box receives zoom.
	showModal.Set(true)
	v.stepFrame(16*time.Millisecond, 32*time.Millisecond)
	if out := v.dispatchEvent(input.SurfaceEvent{Kind: input.PointerZoom, X: 390, Y: 210, Scale: 1.2}); out != input.OutcomeIgnored || modalBehindHits != 0 {
		t.Fatalf("behind modal must be blocked: out=%v behindHits=%d", out, modalBehindHits)
	}
	if out := v.dispatchEvent(input.SurfaceEvent{Kind: input.PointerZoom, X: 450, Y: 260, Scale: 1.2}); out != input.OutcomeHandled || modalInsideHits != 1 {
		t.Fatalf("inside modal must receive zoom: out=%v insideHits=%d", out, modalInsideHits)
	}
}

func TestPointerZoomZeroOverheadAndNoSpuriousRebuilds(t *testing.T) {
	enableZoom := NewState(false)
	builds := 0
	zoomCalls := 0

	v := newView(rt.NewSurface(nil, 400, 300, 1), func(c *Ctx) {
		builds++
		b := Box(c).Fill().OnClick(func(*InputEvent) {})
		if enableZoom.Get(c) {
			b.OnPointerZoom(func(ev *InputEvent) {
				zoomCalls++
			})
		}
	}, RootOpts{})
	defer v.Detach()
	v.stepFrame(16*time.Millisecond, 16*time.Millisecond)

	if v.pointerZoomCount != 0 {
		t.Fatalf("initial pointerZoomCount = %d, want 0", v.pointerZoomCount)
	}
	buildsBefore := builds

	// 1. No listener registered: OutcomeIgnored, zero rebuilds, zero allocs.
	ev := input.SurfaceEvent{Kind: input.PointerZoom, X: 100, Y: 100, Scale: 1.15}
	if out := v.dispatchEvent(ev); out != input.OutcomeIgnored {
		t.Fatalf("unused PointerZoom outcome = %v, want OutcomeIgnored", out)
	}
	if v.needsBuild.Load() || v.needsLayout.Load() || v.needsEmit.Load() {
		t.Fatalf("unused PointerZoom dirtied view: build=%v layout=%v emit=%v",
			v.needsBuild.Load(), v.needsLayout.Load(), v.needsEmit.Load())
	}
	v.stepFrame(16*time.Millisecond, 32*time.Millisecond)
	if builds != buildsBefore {
		t.Fatalf("unused PointerZoom caused spurious rebuild (%d -> %d)", buildsBefore, builds)
	}
	if allocs := testing.AllocsPerRun(50, func() {
		_ = v.dispatchEvent(ev)
	}); allocs != 0 {
		t.Fatalf("unused PointerZoom allocs = %v, want 0", allocs)
	}

	// 2. Enable zoom listener (unhandled): fires cleanly, zero rebuilds, zero allocs.
	enableZoom.Set(true)
	v.stepFrame(16*time.Millisecond, 48*time.Millisecond)
	if v.pointerZoomCount != 1 {
		t.Fatalf("enabled pointerZoomCount = %d, want 1", v.pointerZoomCount)
	}
	buildsBefore = builds
	if out := v.dispatchEvent(ev); out != input.OutcomeIgnored || zoomCalls != 1 {
		t.Fatalf("unhandled PointerZoom out=%v calls=%d, want OutcomeIgnored/1", out, zoomCalls)
	}
	if v.needsBuild.Load() || v.needsLayout.Load() || v.needsEmit.Load() {
		t.Fatalf("unhandled PointerZoom dirtied view: build=%v layout=%v emit=%v",
			v.needsBuild.Load(), v.needsLayout.Load(), v.needsEmit.Load())
	}
	v.stepFrame(16*time.Millisecond, 64*time.Millisecond)
	if builds != buildsBefore {
		t.Fatalf("unhandled PointerZoom caused spurious rebuild (%d -> %d)", buildsBefore, builds)
	}
	if allocs := testing.AllocsPerRun(50, func() {
		_ = v.dispatchEvent(ev)
	}); allocs != 0 {
		t.Fatalf("live PointerZoom dispatch allocs = %v, want 0", allocs)
	}

	// 3. Remove zoom listener on rebuild -> pointerZoomCount returns to 0 cleanly.
	enableZoom.Set(false)
	v.stepFrame(16*time.Millisecond, 80*time.Millisecond)
	if v.pointerZoomCount != 0 {
		t.Fatalf("disabled pointerZoomCount = %d, want 0", v.pointerZoomCount)
	}
	callsBefore := zoomCalls
	if out := v.dispatchEvent(ev); out != input.OutcomeIgnored || zoomCalls != callsBefore {
		t.Fatalf("removed listener still fired: out=%v calls=%d->%d", out, callsBefore, zoomCalls)
	}

	// 4. Verify L1 hit.Router.Handle(PointerZoom) directly reports HasHit and NeedsL2.
	ws := v.surf.WorkScene()
	res := v.surf.Router().Handle(ev, v.surf.HitIndex(), ws.Transforms, ws.Clips, v.surf.DIPViewport())
	if !res.HasHit || !res.NeedsL2 {
		t.Fatalf("Router.Handle(PointerZoom) HasHit=%v NeedsL2=%v, want true/true", res.HasHit, res.NeedsL2)
	}
}
