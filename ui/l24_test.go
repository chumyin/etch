package ui

import (
	"github.com/ekesti/etch/gfx/geom"
	"github.com/ekesti/etch/gfx/paint"
	"github.com/ekesti/etch/gfx/scene"
	"github.com/ekesti/etch/internal/os/content"
	rtcanvas "github.com/ekesti/etch/rt/canvas"
	"github.com/ekesti/etch/rt/engine"
	"github.com/ekesti/etch/rt/hit"
	"github.com/ekesti/etch/rt/motion"
	"github.com/ekesti/etch/sys/input"
	"math"
	"sync/atomic"
	"testing"
	"time"
)

func TestDrawAndDrawOverOrderingIdleHideAndUnmount(t *testing.T) {
	t.Parallel()
	showBox := NewState(true)
	hiddenBox := NewState(false)
	siblingBump := NewState(0)
	enableOver := NewState(true)

	drawCalls := 0
	overCalls := 0
	var seenBounds geom.RectF

	tv, err := NewTestView(func(c *Ctx) {
		Col(c).Size(Px(120), Px(120)).Body(func() {
			if showBox.Get(c) {
				Key(c, "canvasBox", func() {
					box := Box(c).
						Size(Px(80), Px(80)).
						Bg(Hex(0x0000FF))
					if hiddenBox.Get(c) {
						box.hidden()
					}
					box.Draw(func(p *paint.Painter, b geom.RectF) {
						drawCalls++
						seenBounds = b
						p.FillRect(geom.RectF{X: 0, Y: 0, W: 80, H: 80}, paint.Hex(0xFF0000))
					}).
						Body(func() {
							Box(c).Size(Px(40), Px(40)).Pos(20, 20).Bg(Hex(0x00FF00))
						})
					if enableOver.Get(c) {
						box.DrawOver(func(p *paint.Painter, b geom.RectF) {
							overCalls++
							p.FillRect(geom.RectF{X: 30, Y: 0, W: 20, H: 80}, paint.Hex(0x00FFFF))
						})
					}
				})
			}

			Scope(c, func(c *Ctx) {
				_ = siblingBump.Get(c)
				Box(c).Size(Px(20), Px(20)).Bg(Hex(0x333333))
			})
		})
	}, TestViewOptions{Width: 120, Height: 120, Scale: 1, Backend: "software"})
	if err != nil {
		t.Fatalf("NewTestView: %v", err)
	}
	defer tv.Close()

	sc := tv.Harness.Surface.Scene()
	tv.StepFrame(0)

	if drawCalls != 1 || overCalls != 1 {
		t.Fatalf("expected 1 draw + 1 over call on mount, got draw=%d over=%d", drawCalls, overCalls)
	}
	if seenBounds != (geom.RectF{X: 0, Y: 0, W: 80, H: 80}) {
		t.Fatalf("expected node-local bounds 80x80 at (0,0), got %+v", seenBounds)
	}

	w, _, pix := tv.Readback()
	pxAt := func(x, y int) [4]uint8 {
		off := (y*w + x) * 4
		return [4]uint8{pix[off], pix[off+1], pix[off+2], pix[off+3]}
	}
	if c := pxAt(10, 10); c != [4]uint8{255, 0, 0, 255} {
		t.Fatalf("pixel (10,10) = %v, want pure red [255 0 0 255]", c)
	}
	if c := pxAt(24, 24); c != [4]uint8{0, 255, 0, 255} {
		t.Fatalf("pixel (24,24) = %v, want green child [0 255 0 255]", c)
	}
	if c := pxAt(40, 40); c != [4]uint8{0, 255, 255, 255} {
		t.Fatalf("pixel (40,40) = %v, want cyan DrawOver [0 255 255 255]", c)
	}

	// Unrelated sibling update must NOT re-run .Draw or .DrawOver.
	siblingBump.Set(1)
	tv.StepFrame(16 * time.Millisecond)
	if drawCalls != 1 || overCalls != 1 {
		t.Fatalf("expected idle skip on unrelated sibling update, got draw=%d over=%d", drawCalls, overCalls)
	}

	// Hide frees canvas chunks without losing hooks; Unhide restores cleanly.
	chunksBeforeHide := sc.Slab().LiveChunks()
	hiddenBox.Set(true)
	tv.StepFrame(16 * time.Millisecond)
	if sc.Slab().LiveChunks() >= chunksBeforeHide {
		t.Fatalf("expected Hide to free Draw/child chunks: before=%d after=%d", chunksBeforeHide, sc.Slab().LiveChunks())
	}
	hiddenBox.Set(false)
	tv.StepFrame(16 * time.Millisecond)
	if drawCalls != 2 || overCalls != 2 {
		t.Fatalf("expected Draw/DrawOver restore after Unhide, got draw=%d over=%d", drawCalls, overCalls)
	}
	w, _, pix = tv.Readback()
	if c := pxAt(40, 40); c != [4]uint8{0, 255, 255, 255} {
		t.Fatalf("pixel (40,40) after unhide = %v, want cyan", c)
	}

	// Dropping DrawOver on rebuild updates cleanly (green child visible at 40,40 again).
	enableOver.Set(false)
	tv.StepFrame(16 * time.Millisecond)
	w, _, pix = tv.Readback()
	if c := pxAt(40, 40); c != [4]uint8{0, 255, 0, 255} {
		t.Fatalf("pixel (40,40) after dropping DrawOver = %v, want green child", c)
	}

	// Unmounting box frees all chunks & layers back to sibling baseline.
	showBox.Set(false)
	tv.StepFrame(16 * time.Millisecond)
	if sc.Slab().LiveChunks() != 1 {
		t.Fatalf("expected only unrelated sibling chunk (1) remaining after unmount, got %d", sc.Slab().LiveChunks())
	}
	if sc.Layers().LiveCount() != 1 {
		t.Fatalf("expected only root layer (1) remaining after unmount, got %d", sc.Layers().LiveCount())
	}
}

func TestDrawOverPaintsAboveLayeredClippedChild(t *testing.T) {
	t.Parallel()
	enableOver := NewState(true)

	tv, err := NewTestView(func(c *Ctx) {
		Box(c).Size(Px(120), Px(120)).Body(func() {
			card := Box(c).Size(Px(100), Px(100)).Bg(Hex(0xFF0000)).Body(func() {
				Box(c).Size(Px(80), Px(80)).Pos(10, 10).Radius(8).Clip(ClipRounded).Bg(Hex(0x00FF00))
			})
			if enableOver.Get(c) {
				card.DrawOver(func(p *paint.Painter, b geom.RectF) {
					p.FillRect(geom.RectF{X: 20, Y: 20, W: 50, H: 50}, paint.Hex(0x00FFFF))
				})
			}
			// Trailing overlapping layered sibling must still paint above card's DrawOver.
			Box(c).Size(Px(40), Px(40)).Pos(50, 50).Clip(ClipRect).Bg(Hex(0x0000FF))
		})
	}, TestViewOptions{Width: 120, Height: 120, Scale: 1, Backend: "software"})
	if err != nil {
		t.Fatalf("NewTestView: %v", err)
	}
	defer tv.Close()

	sc := tv.Harness.Surface.Scene()
	tv.StepFrame(0)

	w, _, pix := tv.Readback()
	pxAt := func(x, y int) [4]uint8 {
		off := (y*w + x) * 4
		return [4]uint8{pix[off], pix[off+1], pix[off+2], pix[off+3]}
	}

	if c := pxAt(5, 5); c != [4]uint8{255, 0, 0, 255} {
		t.Fatalf("card bg (5,5) = %v, want red [255 0 0 255]", c)
	}
	if c := pxAt(15, 15); c != [4]uint8{0, 255, 0, 255} {
		t.Fatalf("clipped child (15,15) = %v, want green [0 255 0 255]", c)
	}
	if c := pxAt(30, 30); c != [4]uint8{0, 255, 255, 255} {
		t.Fatalf("drawOver over clipped child (30,30) = %v, want cyan [0 255 255 255]", c)
	}
	if c := pxAt(60, 60); c != [4]uint8{0, 0, 255, 255} {
		t.Fatalf("trailing sibling (60,60) = %v, want blue [0 0 255 255]", c)
	}

	// Dropping DrawOver restores green clipped child and frees overLayer.
	layersBefore := sc.Layers().LiveCount()
	enableOver.Set(false)
	tv.StepFrame(16 * time.Millisecond)
	w, _, pix = tv.Readback()
	if c := pxAt(30, 30); c != [4]uint8{0, 255, 0, 255} {
		t.Fatalf("after dropping DrawOver (30,30) = %v, want green [0 255 0 255]", c)
	}
	if got := sc.Layers().LiveCount(); got >= layersBefore {
		t.Fatalf("expected dropping DrawOver to free overLayer: before=%d after=%d", layersBefore, got)
	}
}

func TestAnchorLifecycleClipScrollHideAndDetach(t *testing.T) {
	t.Parallel()
	showAnchor := NewState(true)
	hideAnchor := NewState(false)
	mountCalls := 0
	unmountCalls := 0
	var lastAnchor NodeAnchor
	var canvas *rtcanvas.Canvas
	var scrollSt ScrollState

	buildFn := func(c *Ctx) {
		Col(c).Size(Px(200), Px(120)).
			Scroll(ScrollOpts{State: &scrollSt, Axes: ScrollVertical}).
			Body(func() {
				Box(c).Size(Px(100), Px(30))
				if showAnchor.Get(c) {
					Key(c, "doc", func() {
						ah := Box(c).
							Size(Px(160), Px(180))
						if hideAnchor.Get(c) {
							ah.hidden()
						}
						ah.Anchor(func(a *NodeAnchor) {
							lastAnchor = *a
							if !a.Visible {
								return
							}
							if canvas == nil {
								mountCalls++
								canvas = rtcanvas.NewCanvas(a.Surface, a.Layer, 0)
								canvas.AllocSubChunk(0, []scene.Primitive{
									scene.InlineRectPrimitive(a.Layer, 0, 0, 300, 300, [4]float32{}, 0, scene.PackRGBA8(220, 40, 40, 255)),
								})
								canvas.AddPersistentHitRegion(hit.Region{
									NodeID: 999111,
									Bounds: geom.RectF{X: 0, Y: 0, W: 40, H: 40},
								})
								a.OnUnmount = func() {
									unmountCalls++
									if canvas != nil {
										canvas.Free()
										canvas = nil
									}
								}
							} else {
								canvas.SetLayer(a.Layer, 0, 1)
							}
						})
					})
				}
			})
	}

	tv, err := NewTestView(buildFn, TestViewOptions{Width: 200, Height: 120, Scale: 1, Backend: "software"})
	if err != nil {
		t.Fatalf("NewTestView: %v", err)
	}
	sc := tv.Harness.Surface.Scene()
	tv.StepFrame(0)

	if mountCalls != 1 || unmountCalls != 0 || lastAnchor.Layer == 0 || !lastAnchor.Visible || lastAnchor.HitOwner == 0 {
		t.Fatalf("unexpected initial NodeAnchor state: mount=%d unmount=%d anchor=%+v", mountCalls, unmountCalls, lastAnchor)
	}
	if lastAnchor.Bounds != (geom.RectF{X: 0, Y: 30, W: 160, H: 180}) {
		t.Fatalf("unexpected initial Anchor Bounds: %+v", lastAnchor.Bounds)
	}
	desc, ok := sc.Layers().Get(lastAnchor.Layer)
	if !ok || desc.Flags&scene.LayerClipRect == 0 || desc.ClipBounds.W != 160 || desc.ClipBounds.H != 180 {
		t.Fatalf("expected isolated clipped Anchor layer, got ok=%v desc=%+v", ok, desc)
	}

	scrollSt.ScrollTo(0, 20)
	tv.StepFrame(16 * time.Millisecond)
	_, _, pix := tv.Readback()
	offEmpty := (5*200 + 10) * 4
	if pix[offEmpty+3] != 0 {
		t.Fatalf("expected transparent above scrolled anchor, got RGBA=%v", pix[offEmpty:offEmpty+4])
	}
	offIn := (15*200 + 10) * 4
	if pix[offIn] != 220 || pix[offIn+3] != 255 {
		t.Fatalf("expected red SubChunk inside anchor at (10,15), got RGBA=%v", pix[offIn:offIn+4])
	}
	offClipped := (15*200 + 170) * 4
	if pix[offClipped+3] != 0 {
		t.Fatalf("expected Anchor LayerClipRect to clip overflow at x=170, got RGBA=%v", pix[offClipped:offClipped+4])
	}

	hideAnchor.Set(true)
	tv.StepFrame(16 * time.Millisecond)
	if lastAnchor.Visible || unmountCalls != 0 {
		t.Fatalf("hide should set Visible=false without OnUnmount: visible=%v unmountCalls=%d", lastAnchor.Visible, unmountCalls)
	}
	hideAnchor.Set(false)
	tv.StepFrame(16 * time.Millisecond)
	if !lastAnchor.Visible || unmountCalls != 0 {
		t.Fatalf("unhide should restore Visible=true without remounting: visible=%v unmountCalls=%d", lastAnchor.Visible, unmountCalls)
	}

	showAnchor.Set(false)
	tv.StepFrame(16 * time.Millisecond)
	if unmountCalls != 1 {
		t.Fatalf("expected OnUnmount=1 after anchor unmount, got %d", unmountCalls)
	}
	if _, ok := tv.Harness.Surface.Hit().Find(999111); ok {
		t.Fatal("expected Anchor HitOwner regions cleaned up on unmount")
	}

	showAnchor.Set(true)
	tv.StepFrame(16 * time.Millisecond)
	tv.Close()
	if unmountCalls != 2 {
		t.Fatalf("expected OnUnmount=2 after View.Detach, got %d", unmountCalls)
	}
}

func TestTransitionMasterClockLockstep50Cards(t *testing.T) {
	t.Parallel()
	open := NewState(false)
	spec := motion.TransitionSpec{
		Duration: 200 * time.Millisecond,
		Bezier:   motion.EaseStandard,
	}
	builds := 0
	var cardRef0, cardRef49 *Ref

	tv, err := NewTestView(func(c *Ctx) {
		builds++
		targ := float32(0)
		if open.Get(c) {
			targ = 1
		}
		master := Transition(c, targ, spec)
		Col(c).Size(Px(300), Px(300)).Body(func() {
			for i := range 50 {
				Key(c, i, func() {
					h := Box(c).Size(Px(40), Px(4)).
						BindTranslateX(Lerp(c, 0, float32(10+i*2), master)).
						BindOpacity(Lerp(c, 0.2, 1.0, master)).
						Bg(Hex(0x3B82F6))
					if i == 0 {
						cardRef0 = UseRef(c)
						h.Ref(cardRef0)
					}
					if i == 49 {
						cardRef49 = UseRef(c)
						h.Ref(cardRef49)
					}
				})
			}
		})
	}, TestViewOptions{Width: 300, Height: 300, Scale: 1, Backend: "software"})
	if err != nil {
		t.Fatalf("NewTestView: %v", err)
	}
	defer tv.Close()

	tv.StepFrame(0)
	mot := tv.Harness.Surface.Motion()
	if mot.ActiveCount() != 0 {
		t.Fatalf("initial ActiveCount = %d, want 0", mot.ActiveCount())
	}

	open.Set(true)
	tv.StepFrame(0)
	if builds != 2 {
		t.Fatalf("builds = %d, want 2", builds)
	}
	if mot.ActiveCount() != 1 {
		t.Fatalf("expected O(1) 1 active master Transition track driving 50 cards, got %d", mot.ActiveCount())
	}

	tv.StepFrame(16 * time.Millisecond)
	for range 6 {
		tv.StepFrame(16 * time.Millisecond)
	}
	if builds != 2 {
		t.Fatalf("animation must not trigger UI rebuilds, got builds=%d", builds)
	}
	sc := tv.Harness.Surface.Scene()
	n0 := cardRef0.nodeID()
	n49 := cardRef49.nodeID()
	d0, _ := sc.Layers().Get(tv.View.nodes.at(int(n0)).layer)
	d49, _ := sc.Layers().Get(tv.View.nodes.at(int(n49)).layer)
	p0 := d0.Transform[4] / 10.0
	p49 := d49.Transform[4] / float32(10+49*2)
	if p0 <= 0.05 || p0 >= 0.99 || math.Abs(float64(p0-p49)) > 1e-4 {
		t.Fatalf("cards not in lockstep: p0=%v p49=%v", p0, p49)
	}

	tv.Settle(60)
	if mot.ActiveCount() != 0 {
		t.Fatalf("expected ActiveCount=0 after settle, got %d", mot.ActiveCount())
	}
	d49, _ = sc.Layers().Get(tv.View.nodes.at(int(n49)).layer)
	if math.Abs(float64(d49.Transform[4]-108)) > 0.1 || math.Abs(float64(d49.Opacity-1.0)) > 0.01 {
		t.Fatalf("card 49 settled transform=%v opacity=%v, want tx=108 op=1", d49.Transform[4], d49.Opacity)
	}
}

func TestPresenceLifecycleMidExitReenterInputFocusAndReducedMotion(t *testing.T) {
	t.Parallel()
	show := NewState(false)
	spec := motion.TransitionSpec{
		Duration: 120 * time.Millisecond,
		Bezier:   motion.EaseStandard,
	}
	mounts := 0
	unmounts := 0
	modalClicks := 0
	var seenCounter int
	var phases []PresencePhase
	var drawerRef *Ref

	tv, err := NewTestView(func(c *Ctx) {
		Col(c).Size(Px(240), Px(160)).Body(func() {
			Box(c).Size(Px(80), Px(30)).Focusable()

			Presence(c, show.Get(c), spec, func(c *Ctx, st PresenceState) {
				phases = append(phases, st.Phase)
				counter := Use(c, func() *int {
					mounts++
					v := 7
					return &v
				})
				seenCounter = *counter

				drawerRef = UseRef(c)
				Box(c).Ref(drawerRef).
					Pos(20, 40).
					Size(Px(160), Px(80)).
					BindOpacity(st.Progress).
					FocusTrap().
					Focusable().
					OnClick(func(*InputEvent) { modalClicks++ }).
					Anchor(func(a *NodeAnchor) {
						if a.Visible && a.OnUnmount == nil {
							a.OnUnmount = func() { unmounts++ }
						}
					})
			})
		})
	}, TestViewOptions{Width: 240, Height: 160, Scale: 1, Backend: "software"})
	if err != nil {
		t.Fatalf("NewTestView: %v", err)
	}
	defer tv.Close()

	// 1. Initial shown=false -> never mounts!
	tv.StepFrame(0)
	if mounts != 0 || tv.Harness.Surface.Motion().ActiveCount() != 0 {
		t.Fatalf("initial hidden Presence mounted prematurely: mounts=%d", mounts)
	}

	// 2. Flip shown=true -> enters smoothly, focus works.
	show.Set(true)
	tv.StepFrame(16 * time.Millisecond)
	if mounts != 1 || len(phases) == 0 || phases[len(phases)-1] != PresenceEntering {
		t.Fatalf("expected PresenceEntering after mount, mounts=%d phases=%v", mounts, phases)
	}
	drawerRef.Focus()
	if !drawerRef.IsFocused() {
		t.Fatalf("expected focus inside mounted Presence subtree, focused=%d", tv.View.focusedNode)
	}

	tv.Settle(40)
	if len(phases) == 0 || phases[len(phases)-1] != PresencePresent {
		t.Fatalf("expected PresencePresent after settle, phases=%v", phases)
	}

	// 3. Flip shown=false -> enters PresenceExiting, stays mounted until settle,
	//    AND suppresses clicks + blurs focus immediately!
	show.Set(false)
	tv.StepFrame(16 * time.Millisecond)
	if phases[len(phases)-1] != PresenceExiting || unmounts != 0 {
		t.Fatalf("expected subtree retained in PresenceExiting without unmount yet, phases=%v unmounts=%d", phases, unmounts)
	}
	if drawerRef.IsFocused() {
		t.Fatal("expected focus blurred out of PresenceExiting subtree immediately")
	}
	tv.SendEvent(input.SurfaceEvent{Kind: input.PointerDown, X: 60, Y: 70})
	tv.SendEvent(input.SurfaceEvent{Kind: input.PointerUp, X: 60, Y: 70})
	if modalClicks != 0 {
		t.Fatalf("exiting Presence subtree accepted click: modalClicks=%d", modalClicks)
	}

	// 4. Mid-exit re-entry after ~32ms -> cancels pending exit, preserves mounts==1 & counter==7!
	tv.StepFrame(16 * time.Millisecond)
	tv.StepFrame(16 * time.Millisecond)
	if unmounts != 0 {
		t.Fatalf("mid-exit unmounted early: unmounts=%d", unmounts)
	}
	show.Set(true)
	tv.StepFrame(16 * time.Millisecond)
	if mounts != 1 || unmounts != 0 || seenCounter != 7 || phases[len(phases)-1] != PresenceEntering {
		t.Fatalf("mid-exit re-entry failed: mounts=%d unmounts=%d counter=%d phase=%v", mounts, unmounts, seenCounter, phases[len(phases)-1])
	}
	tv.SendEvent(input.SurfaceEvent{Kind: input.PointerDown, X: 60, Y: 70})
	tv.SendEvent(input.SurfaceEvent{Kind: input.PointerUp, X: 60, Y: 70})
	if modalClicks != 1 {
		t.Fatalf("expected click after mid-exit re-entry, modalClicks=%d", modalClicks)
	}
	tv.Settle(40)

	// 5. Full exit settle -> unmounts deterministically and frees Anchor/layers/chunks/tracks!
	show.Set(false)
	tv.StepFrame(16 * time.Millisecond)
	tv.Settle(40)
	if unmounts != 1 {
		t.Fatalf("expected OnUnmount=1 after Presence exit settle, got %d", unmounts)
	}
	if tv.Harness.Surface.Motion().ActiveCount() != 0 {
		t.Fatalf("expected 0 active tracks after exit settle, got %d", tv.Harness.Surface.Motion().ActiveCount())
	}
	if tv.Harness.Surface.Scene().Layers().LiveCount() != 1 {
		t.Fatalf("expected root layer only after exit settle, got %d", tv.Harness.Surface.Scene().Layers().LiveCount())
	}

	// 6. ReducedMotion instant exit unmounts cleanly.
	rmTrue := true
	showRM := NewState(true)
	rmUnmounts := 0
	tvRM, err := NewTestView(func(c *Ctx) {
		Presence(c, showRM.Get(c), spec, func(c *Ctx, st PresenceState) {
			Box(c).Size(Px(40), Px(40)).Anchor(func(a *NodeAnchor) {
				if a.Visible && a.OnUnmount == nil {
					a.OnUnmount = func() { rmUnmounts++ }
				}
			})
		})
	}, TestViewOptions{Width: 80, Height: 80, Scale: 1, Backend: "software", ReducedMotion: &rmTrue})
	if err != nil {
		t.Fatalf("NewTestView(RM): %v", err)
	}
	defer tvRM.Close()
	tvRM.StepFrame(0)
	showRM.Set(false)
	tvRM.StepFrame(16 * time.Millisecond)
	tvRM.Settle(8)
	if rmUnmounts != 1 {
		t.Fatalf("ReducedMotion exit did not unmount cleanly: rmUnmounts=%d", rmUnmounts)
	}
}

func TestL24ChurnZeroLeaks10K(t *testing.T) {
	t.Parallel()
	const N = 10000
	mounted := NewState(true)
	var unmounts atomic.Int32
	rmTrue := true

	tv, err := NewTestView(func(c *Ctx) {
		Col(c).Size(Fill, Fill).Body(func() {
			if mounted.Get(c) {
				for i := range N {
					Key(c, i, func() {
						switch i % 3 {
						case 0:
							Box(c).Size(Px(16), Px(4)).
								Draw(func(p *paint.Painter, b geom.RectF) {
									p.FillRect(b, paint.Hex(0x2563EB))
								})
						case 1:
							Box(c).Size(Px(16), Px(4)).
								Anchor(func(a *NodeAnchor) {
									if a.Visible && a.OnUnmount == nil {
										a.OnUnmount = func() { unmounts.Add(1) }
									}
								})
						default:
							Presence(c, true, motion.TransitionSpec{Instant: true}, func(c *Ctx, st PresenceState) {
								Box(c).Size(Px(16), Px(4)).BindOpacity(st.Progress).Bg(Hex(0x10B981))
							})
						}
					})
				}
			}
		})
	}, TestViewOptions{Width: 64, Height: 64, Scale: 1, Backend: "software", ReducedMotion: &rmTrue})
	if err != nil {
		t.Fatalf("NewTestView: %v", err)
	}
	defer tv.Close()

	sc := tv.Harness.Surface.Scene()
	tbl := tv.Harness.Surface.Bindings()
	mot := tv.Harness.Surface.Motion()
	hitIdx := tv.Harness.Surface.Hit()

	baseLayers := sc.Layers().LiveCount()
	baseParams := sc.Params().LiveCount()
	baseChunks := sc.Slab().LiveChunks()
	baseBindings := tbl.LiveBindings()
	baseMotion := mot.ActiveCount()
	baseHits := hitIdx.Len()

	tv.StepFrame(0)
	tv.Settle(4)

	stats := tv.View.Dev().ArenaStats()
	if stats.HotNodeSizeOf != 96 {
		t.Fatalf("HotNodeSizeOf = %d, want 96", stats.HotNodeSizeOf)
	}

	mounted.Set(false)
	tv.StepFrame(16 * time.Millisecond)
	tv.Settle(4)

	wantUnmounts := int32((N + 1) / 3)
	if unmounts.Load() != wantUnmounts {
		t.Fatalf("Anchor OnUnmount count = %d, want %d", unmounts.Load(), wantUnmounts)
	}
	if sc.Layers().LiveCount() != baseLayers ||
		sc.Params().LiveCount() != baseParams ||
		sc.Slab().LiveChunks() != baseChunks ||
		tbl.LiveBindings() != baseBindings ||
		mot.ActiveCount() != baseMotion ||
		hitIdx.Len() != baseHits {
		t.Fatalf("resource leak after 10K L2.4 churn: layers=%d/%d params=%d/%d chunks=%d/%d binds=%d/%d mot=%d/%d hits=%d/%d",
			sc.Layers().LiveCount(), baseLayers,
			sc.Params().LiveCount(), baseParams,
			sc.Slab().LiveChunks(), baseChunks,
			tbl.LiveBindings(), baseBindings,
			mot.ActiveCount(), baseMotion,
			hitIdx.Len(), baseHits,
		)
	}
}

func BenchmarkAnchor120HzScrollAndThemeCrossFade(b *testing.B) {
	const numUnits = 24
	var anchorLayer scene.LayerID
	var canvas *rtcanvas.Canvas
	var themeParams [numUnits]scene.ParamID
	builds := 0
	subChunkSyncs := 0

	rt := engine.NewRuntime(engine.RuntimeOptions{Backend: "software"})
	defer rt.Close()
	v := NewView(rt, func(c *Ctx) {
		builds++
		Col(c).Size(Px(800), Px(600)).Body(func() {
			Box(c).Size(Px(800), Px(600)).
				Anchor(func(a *NodeAnchor) {
					anchorLayer = a.Layer
					if canvas == nil && a.Visible {
						canvas = rtcanvas.NewCanvas(a.Surface, a.Layer, 0)
						sc := a.Surface.Scene()
						for u := range numUnits {
							pID, _ := sc.Params().Alloc(scene.ParamEntry{
								Color: [4]float32{0.1, 0.2, 0.4, 1},
							})
							themeParams[u] = pID
							prims := []scene.Primitive{
								scene.RectPrimitive(a.Layer, 16, float32(u*64), 768, 56, [4]float32{6, 6, 6, 6}, 0, pID, 0),
								scene.RectPrimitive(a.Layer, 32, float32(u*64+12), 400, 12, [4]float32{2, 2, 2, 2}, 0, pID, 0),
							}
							canvas.AllocSubChunk(int32(u), prims)
							subChunkSyncs++
						}
						a.OnUnmount = func() {
							sc := a.Surface.Scene()
							for u := range numUnits {
								if themeParams[u] != 0 {
									sc.Params().Free(themeParams[u])
									themeParams[u] = 0
								}
							}
							if canvas != nil {
								canvas.Free()
								canvas = nil
							}
						}
					}
				})
		})
	}, ViewOptions{})
	defer v.Detach()
	surf := v.Surface()
	surf.AttachTarget(engine.SurfaceTarget{
		InitialWidth:  800,
		InitialHeight: 600,
		InitialScale:  1,
		InitialEnv:    input.Env{Scale: 1, Active: true, Focused: true},
	})
	surf.MarkDirty(input.DirtyTree)
	surf.StepFrame(input.SurfaceEvent{Timestamp: 8 * time.Millisecond})

	if builds != 1 || subChunkSyncs != numUnits || anchorLayer == 0 {
		b.Fatalf("unexpected initial Anchor setup: builds=%d syncs=%d layer=%d", builds, subChunkSyncs, anchorLayer)
	}

	sc := surf.Scene()
	layers := sc.Layers()
	params := sc.Params()
	light := [4]float32{0.92, 0.94, 0.98, 1}
	dark := [4]float32{0.12, 0.14, 0.20, 1}
	ts := 16 * time.Millisecond

	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		t := float32(i&63) / 63.0
		scrollY := -float32(i%600) * 1.5
		layers.SetTransform(anchorLayer, scene.TranslateTransform(0, scrollY))
		col := [4]float32{
			light[0] + (dark[0]-light[0])*t,
			light[1] + (dark[1]-light[1])*t,
			light[2] + (dark[2]-light[2])*t,
			1,
		}
		for u := range numUnits {
			params.Set(themeParams[u], scene.ParamEntry{Color: col})
		}
		surf.MarkDirty(content.DirtyParam)
		ts += 8 * time.Millisecond
		surf.StepFrame(input.SurfaceEvent{Timestamp: ts})
	}
	b.StopTimer()
	if builds != 1 || subChunkSyncs != numUnits {
		b.Fatalf("Anchor 120Hz frame caused unexpected rebuild/repaint: builds=%d syncs=%d", builds, subChunkSyncs)
	}
}

func BenchmarkDraw120Hz(b *testing.B) {
	phase := NewState(0)
	rt := engine.NewRuntime(engine.RuntimeOptions{Backend: "software"})
	defer rt.Close()
	v := NewView(rt, func(c *Ctx) {
		pVal := float32(phase.Get(c)%64) * 2
		Box(c).Size(Px(200), Px(120)).
			Draw(func(p *paint.Painter, bounds geom.RectF) {
				p.RoundedRect(bounds, [4]float32{8, 8, 8, 8}, paint.Hex(0x1E293B))
				p.Border(bounds, paint.BorderStyle{Width: 1, Color: paint.Hex(0x64748B), SubStyle: scene.BorderSolid})
				p.FillRect(geom.RectF{X: float64(12 + pVal), Y: 20, W: 36, H: 36}, paint.Hex(0x38BDF8))
				p.Line(paint.PtF{X: 8, Y: 90}, paint.PtF{X: 192, Y: 90}, 2, paint.White)
			})
	}, ViewOptions{})
	defer v.Detach()
	surf := v.Surface()
	surf.AttachTarget(engine.SurfaceTarget{
		InitialWidth:  200,
		InitialHeight: 120,
		InitialScale:  1,
		InitialEnv:    input.Env{Scale: 1, Active: true, Focused: true},
	})
	surf.MarkDirty(input.DirtyTree)
	surf.StepFrame(input.SurfaceEvent{Timestamp: 8 * time.Millisecond})
	ts := 16 * time.Millisecond

	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		phase.Set(i + 1)
		ts += 8 * time.Millisecond
		surf.StepFrame(input.SurfaceEvent{Timestamp: ts})
	}
}
