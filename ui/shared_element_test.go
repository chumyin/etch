package ui

import (
	"math"
	"testing"
	"time"

	"github.com/ekesti/etch/gfx/scene"
	"github.com/ekesti/etch/rt/motion"
)

func TestSharedTabPillCrossTreeFlightAndZeroLayerAtRest(t *testing.T) {
	t.Parallel()
	activeTab := NewState(0)

	tv, err := NewTestView(func(c *Ctx) {
		cur := activeTab.Get(c)
		Row(c).Size(Px(300), Px(40)).Bg(RGBA(0, 0, 0, 1)).Body(func() {
			for i := range 3 {
				Key(c, i, func() {
					Box(c).Size(Px(100), Px(40)).Body(func() {
						if i == cur {
							Key(c, "pill", func() {
								Box(c).
									Pos(10, 8).
									Size(Px(80), Px(24)).
									Radius(12).
									Bg(RGBA(1, 0, 0, 1)).
									Shared("tab-pill", SharedOpts{Spring: motion.SpringGentle})
							})
						}
					})
				})
			}
		})
	}, TestViewOptions{Width: 320, Height: 60, Scale: 1, Backend: "software"})
	if err != nil {
		t.Fatalf("NewTestView: %v", err)
	}
	defer tv.Close()
	tv.StepFrame(0)

	sc := tv.Harness.Surface.Scene()
	tbl := tv.Harness.Surface.Bindings()
	mot := tv.Harness.Surface.Motion()

	if sc.Layers().LiveCount() != 1 || tbl.LiveBindings() != 0 || mot.ActiveCount() != 0 {
		t.Fatalf("at rest expected 1 layer / 0 bindings / 0 tracks, got layers=%d bind=%d mot=%d",
			sc.Layers().LiveCount(), tbl.LiveBindings(), mot.ActiveCount())
	}

	// Switch Tab 0 -> Tab 2: pill flies from x=10 to x=210 smoothly across tabs.
	activeTab.Set(2)
	for range 4 {
		tv.StepFrame(16 * time.Millisecond)
	}
	if sc.Layers().LiveCount() <= 1 || mot.ActiveCount() == 0 {
		t.Fatalf("mid-flight expected lazy layer and active springs, layers=%d mot=%d", sc.Layers().LiveCount(), mot.ActiveCount())
	}
	pillNode := tv.View.activeTransitionNodes[0]
	pillCT := tv.View.activeColdTransition(tv.View.nodes.at(int(pillNode)))
	visMid, _, velBefore, _ := tv.View.currentTransitionVisualRect(pillCT, pillCT.lastRect, pillCT.lastRadius, mot)
	if visMid[0] <= 10 || visMid[0] >= 210 {
		t.Fatalf("expected mid-flight visual X between 10 and 210, got %v", visMid[0])
	}

	// Rapid retarget mid-flight A->C->B (tab 2 -> tab 1): must take off from visMid with preserved momentum!
	activeTab.Set(1)
	tv.StepFrame(0)
	if len(tv.View.activeTransitionNodes) == 0 {
		t.Fatal("expected active transition after rapid cross-tree retarget")
	}
	newPillNode := tv.View.activeTransitionNodes[0]
	newCT := tv.View.activeColdTransition(tv.View.nodes.at(int(newPillNode)))
	visAfter, _, velAfter, _ := tv.View.currentTransitionVisualRect(newCT, newCT.lastRect, newCT.lastRadius, mot)
	if math.Abs(float64(visAfter[0]-visMid[0])) > 1 {
		t.Fatalf("rapid cross-tree handoff popped X: before=%v after=%v", visMid[0], visAfter[0])
	}
	if velBefore <= 0 || math.Abs(float64(velAfter-velBefore)) > 1 {
		t.Fatalf("rapid cross-tree handoff did not preserve velocity: before=%v after=%v", velBefore, velAfter)
	}

	tv.Settle(240)
	if sc.Layers().LiveCount() != 1 || tbl.LiveBindings() != 0 || mot.ActiveCount() != 0 {
		t.Fatalf("after settle expected 1 root layer / 0 bindings / 0 tracks, got layers=%d bind=%d mot=%d",
			sc.Layers().LiveCount(), tbl.LiveBindings(), mot.ActiveCount())
	}
	settledR, _, _, _ := readbackPixelAt(tv, 150, 20)
	if settledR != 255 {
		t.Fatalf("settled tab 1 pill red=%d, want 255", settledR)
	}
}

func TestSharedDualMountPortalHeroMorph(t *testing.T) {
	t.Parallel()
	openHero := NewState(false)
	scroll := NewScrollState()
	var srcID, heroID NodeID

	tv, err := NewTestView(func(c *Ctx) {
		Box(c).Size(Fill, Fill).Bg(RGBA(0, 0, 0, 1)).Body(func() {
			Col(c).Size(Px(200), Px(140)).Scroll(ScrollOpts{State: scroll, Axes: ScrollVertical}).Body(func() {
				h := Box(c).
					Size(Px(100), Px(60)).
					Radius(8).
					Bg(RGBA(0, 1, 0, 1)).
					Shared("42")
				srcID = h.id
			})
			if openHero.Get(c) {
				Key(c, "hero", func() {
					Portal(c, PortalOpts{}).Size(Fill, Fill).Body(func() {
						h := Box(c).
							Pos(40, 20).
							Size(Px(240), Px(160)).
							Radius(24).
							Bg(RGBA(0, 1, 0, 1)).
							Shared("42", SharedOpts{Spring: motion.SpringGentle}).
							Body(func() {
								Box(c).Size(Px(20), Px(20)).Bg(RGBA(1, 1, 1, 1))
							})
						heroID = h.id
					})
				})
			}
		})
	}, TestViewOptions{Width: 320, Height: 240, Scale: 1, Backend: "software"})
	if err != nil {
		t.Fatalf("NewTestView: %v", err)
	}
	defer tv.Close()
	tv.StepFrame(0)

	sc := tv.Harness.Surface.Scene()
	mot := tv.Harness.Surface.Motion()

	// Scroll container keeps 1 scroll layer at rest (layers=2 total including root).
	baseLayers := sc.Layers().LiveCount()

	// Open hero: destination must promote above clip (Parent == 0), animate bounds+radius, and hide source card.
	openHero.Set(true)
	tv.StepFrame(16 * time.Millisecond)
	tv.StepFrame(16 * time.Millisecond)
	tv.StepFrame(16 * time.Millisecond)

	heroLayer := tv.View.nodes.at(int(heroID)).layer
	if heroLayer == 0 {
		t.Fatal("expected hero node to allocate lazy GPU layer during morph")
	}
	if ld, ok := sc.Layers().Get(heroLayer); !ok || ld.Parent != 0 {
		t.Fatalf("expected promoted hero layer Parent==0 above Scroll clip, got ok=%v parent=%d", ok, ld.Parent)
	} else {
		if ld.Flags&(scene.LayerClipRect|scene.LayerClipRounded) == 0 {
			t.Fatalf("expected SharedEnvelope hero to animate rounded clip bounds, flags=%v", ld.Flags)
		}
		if ld.ClipRadii[0] <= 0 || ld.ClipRadii[0] >= 24 {
			t.Fatalf("expected intermediate animated clip radius between 8 and 24, got %v", ld.ClipRadii[0])
		}
	}

	// Source card must be hidden (opacity == 0) while hero is mounted so no double card appears.
	srcLayer := tv.View.nodes.at(int(srcID)).layer
	if srcLayer == 0 {
		t.Fatal("expected paired source card to hide via opacity=0 layer while hero open")
	}
	if sld, ok := sc.Layers().Get(srcLayer); !ok || sld.Opacity != 0 {
		t.Fatalf("expected paired source card opacity=0, got ok=%v opacity=%v", ok, sld.Opacity)
	}

	// While hero settles (still open): hero keeps clean static layout, source stays hidden.
	tv.Settle(240)
	if mot.ActiveCount() != 0 {
		t.Fatalf("expected settled open hero to release motion tracks, active=%d", mot.ActiveCount())
	}

	// Close hero: source restores cleanly and all temporary transition layers reclaim!
	openHero.Set(false)
	tv.Settle(180)
	if sc.Layers().LiveCount() != baseLayers || mot.ActiveCount() != 0 {
		t.Fatalf("after hero close expected baseLayers=%d mot=0, got layers=%d mot=%d",
			baseLayers, sc.Layers().LiveCount(), mot.ActiveCount())
	}
	_, g, _, _ := readbackPixelAt(tv, 50, 30)
	if g != 255 {
		t.Fatalf("expected restored visible source card green=255 at (50,30), got %d", g)
	}
}

func TestSharedGestureVelocityHandoff(t *testing.T) {
	t.Parallel()
	tab := NewState(0)
	var useVel float32

	tv, err := NewTestView(func(c *Ctx) {
		cur := tab.Get(c)
		Row(c).Size(Px(300), Px(40)).Body(func() {
			for i := range 2 {
				Key(c, i, func() {
					Box(c).Size(Px(100), Px(40)).Body(func() {
						if i == cur {
							Key(c, "p", func() {
								Box(c).Size(Px(80), Px(30)).Bg(RGBA(1, 0, 0, 1)).
									Shared("vel-pill", SharedOpts{
										Spring:    motion.SpringGentle,
										VelocityX: useVel,
									})
							})
						}
					})
				})
			}
		})
	}, TestViewOptions{Width: 300, Height: 60, Scale: 1, Backend: "software"})
	if err != nil {
		t.Fatalf("NewTestView: %v", err)
	}
	defer tv.Close()
	tv.StepFrame(0)

	useVel = 800
	tab.Set(1)
	tv.StepFrame(0)

	mot := tv.Harness.Surface.Motion()
	if len(tv.View.activeTransitionNodes) == 0 {
		t.Fatal("expected active shared transition after VelocityX handoff")
	}
	nid := tv.View.activeTransitionNodes[0]
	ct := tv.View.activeColdTransition(tv.View.nodes.at(int(nid)))
	vel, ok := mot.SpringVelocity(ct.trDX)
	if !ok || math.Abs(float64(vel-800)) > 1 {
		t.Fatalf("expected inherited initial velocity 800 on trDX, got vel=%v ok=%v", vel, ok)
	}
	tv.Settle(240)
}

func TestSharedPresenceHeroOpenCloseAndMidExitReopen(t *testing.T) {
	t.Parallel()
	openHero := NewState(false)
	srcY := NewState(float32(20))
	var srcID, heroID NodeID

	tv, err := NewTestView(func(c *Ctx) {
		Box(c).Size(Fill, Fill).Bg(RGBA(0, 0, 0, 1)).Body(func() {
			hSrc := Box(c).
				Pos(20, srcY.Get(c)).
				Size(Px(80), Px(50)).
				Radius(8).
				Bg(RGBA(0, 0, 1, 1)).
				Shared("99")
			srcID = hSrc.id

			Presence(c, openHero.Get(c), motion.TransitionSpec{Duration: 280 * time.Millisecond}, func(c *Ctx, st PresenceState) {
				Portal(c, PortalOpts{}).Size(Fill, Fill).Body(func() {
					hDst := Box(c).
						Pos(80, 40).
						Size(Px(200), Px(140)).
						Radius(24).
						Bg(RGBA(0, 0, 1, 1)).
						Shared("99", SharedOpts{Spring: motion.SpringGentle}).
						Body(func() {
							Box(c).Size(Px(24), Px(24)).Bg(RGBA(1, 1, 1, 1))
						})
					heroID = hDst.id
				})
			})
		})
	}, TestViewOptions{Width: 320, Height: 240, Scale: 1, Backend: "software"})
	if err != nil {
		t.Fatalf("NewTestView: %v", err)
	}
	defer tv.Close()
	tv.StepFrame(0)

	sc := tv.Harness.Surface.Scene()
	mot := tv.Harness.Surface.Motion()

	// 1. Open hero inside Presence -> source hides, hero flies to open rect (80, 40, 200, 140).
	openHero.Set(true)
	tv.Settle(240)
	if mot.ActiveCount() != 0 {
		t.Fatalf("expected settled open hero, active=%d", mot.ActiveCount())
	}

	// Move source card downward while hero is open (simulating scroll or list shift).
	srcY.Set(150)
	tv.StepFrame(16 * time.Millisecond)

	// 2. Close hero -> must reverse-fly cleanly toward the NEW live source rect (20, 150, 80, 50)!
	openHero.Set(false)
	for range 4 {
		tv.StepFrame(16 * time.Millisecond)
	}
	heroCT := tv.View.activeColdTransition(tv.View.nodes.at(int(heroID)))
	if heroCT == nil || heroCT.flags&transFlagExiting == 0 {
		t.Fatal("expected hero node to be actively reverse-flying during PresenceExiting")
	}
	visExitMid, _, velXBeforeReopen, velYBeforeReopen := tv.View.currentTransitionVisualRect(heroCT, heroCT.lastRect, heroCT.lastRadius, mot)
	if visExitMid[1] <= 40 || visExitMid[1] >= 150 {
		t.Fatalf("expected hero exiting Y heading toward new source y=150 (from 40), got %v", visExitMid[1])
	}
	if velYBeforeReopen <= 0 {
		t.Fatalf("expected positive downward velocity toward y=150, got %v (vx=%v)", velYBeforeReopen, velXBeforeReopen)
	}

	// 3. Mid-exit re-open: flip openHero back to true while still flying down toward source!
	// Velocity & visual position must stay continuous and smoothly return to (80, 40, 200, 140).
	openHero.Set(true)
	tv.StepFrame(0)
	heroCTAfter := tv.View.activeColdTransition(tv.View.nodes.at(int(heroID)))
	if heroCTAfter == nil || heroCTAfter.flags&transFlagExiting != 0 {
		t.Fatal("expected hero node to exit exiting state cleanly on mid-exit reopen")
	}
	visReopen, _, _, velYAfterReopen := tv.View.currentTransitionVisualRect(heroCTAfter, heroCTAfter.lastRect, heroCTAfter.lastRadius, mot)
	if math.Abs(float64(visReopen[1]-visExitMid[1])) > 1 {
		t.Fatalf("mid-exit reopen popped visual Y: before=%v after=%v", visExitMid[1], visReopen[1])
	}
	if math.Abs(float64(velYAfterReopen-velYBeforeReopen)) > 1 {
		t.Fatalf("mid-exit reopen dropped Y velocity: before=%v after=%v", velYBeforeReopen, velYAfterReopen)
	}

	// 4. Full close & settle -> source card visible at y=150 and zero extra layers/tracks remain!
	openHero.Set(false)
	tv.Settle(240)
	if sc.Layers().LiveCount() != 1 || mot.ActiveCount() != 0 || tv.Harness.Surface.Bindings().LiveBindings() != 0 {
		t.Fatalf("after Presence hero close expected 1 root layer / 0 tracks / 0 bindings, got layers=%d mot=%d bind=%d",
			sc.Layers().LiveCount(), mot.ActiveCount(), tv.Harness.Surface.Bindings().LiveBindings())
	}
	if tv.View.isTransitionHiddenSource(tv.View.nodes.at(int(srcID))) {
		t.Fatal("source card remained hidden after hero close")
	}
	_, _, b, _ := readbackPixelAt(tv, 50, 175)
	if b != 255 {
		t.Fatalf("expected visible blue source card at new pos (50,175), got b=%d", b)
	}
}
