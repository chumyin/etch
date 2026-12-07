package ui

import (
	"github.com/ekesti/etch/gfx/geom"
	"github.com/ekesti/etch/gfx/paint"
	"github.com/ekesti/etch/gfx/scene"
	rtcanvas "github.com/ekesti/etch/rt/canvas"
	"github.com/ekesti/etch/rt/engine"
	"github.com/ekesti/etch/rt/hit"
	"github.com/ekesti/etch/rt/motion"
	"github.com/ekesti/etch/sys/input"
	"sync/atomic"
	"testing"
	"time"
)

func TestDrawUnlayeredBgBorderAndSiblingZOrder(t *testing.T) {
	t.Parallel()
	leafDrawCalls := 0
	contDrawCalls := 0
	contOverCalls := 0

	tv, err := NewTestView(func(c *Ctx) {
		Col(c).Size(Px(200), Px(200)).Body(func() {
			// Leaf .Bg + .Border + .Draw (with unbalanced PushTransform/PopTransform guard):
			// .Draw must appear ABOVE .Bg (unlayered isolation) without corrupting siblings.
			Box(c).
				Size(Px(40), Px(40)).
				Bg(Hex(0x0000FF)).
				Border(Border{Width: 2, Color: Hex(0xFFFFFF)}).
				Draw(func(p *paint.Painter, b geom.RectF) {
					leafDrawCalls++
					p.PopTransform() // Empty-stack pop must safely no-op.
					p.PushTransform(paint.Translate2D(4, 4))
					p.FillRect(geom.RectF{X: 0, Y: 0, W: 16, H: 16}, paint.Hex(0xFF0000))
					// Intentionally omit PopTransform(); Draw cleanup must pop residual stack.
				})

			// Container .Bg + .Draw + .DrawOver with child + trailing sibling.
			Box(c).
				Size(Px(60), Px(60)).
				Bg(Hex(0x111111)).
				Draw(func(p *paint.Painter, b geom.RectF) {
					contDrawCalls++
					p.FillRect(b, paint.Hex(0xEAB308))
				}).
				DrawOver(func(p *paint.Painter, b geom.RectF) {
					contOverCalls++
					p.FillRect(geom.RectF{X: 35, Y: 0, W: 20, H: 60}, paint.Hex(0x00FFFF))
				}).
				Body(func() {
					Box(c).Size(Px(20), Px(20)).Pos(10, 10).Bg(Hex(0x00FF00))
				})

			Box(c).Size(Px(20), Px(20)).Bg(Hex(0x22C55E))
		})
	}, TestViewOptions{Width: 200, Height: 200, Scale: 1, Backend: "software"})
	if err != nil {
		t.Fatalf("NewTestView: %v", err)
	}
	defer tv.Close()

	tv.StepFrame(0)
	if leafDrawCalls != 1 || contDrawCalls != 1 || contOverCalls != 1 {
		t.Fatalf("unexpected initial draw calls: leaf=%d cont=%d over=%d", leafDrawCalls, contDrawCalls, contOverCalls)
	}

	w, _, pix := tv.Readback()
	pxAt := func(x, y int) [4]uint8 {
		off := (y*w + x) * 4
		return [4]uint8{pix[off], pix[off+1], pix[off+2], pix[off+3]}
	}
	// Leaf corner inside border shows .Bg blue, while (8, 8) shows translated .Draw red.
	if c := pxAt(30, 30); c != [4]uint8{0, 0, 255, 255} {
		t.Fatalf("leaf corner pixel = %v, want .Bg blue [0 0 255 255]", c)
	}
	if c := pxAt(8, 8); c != [4]uint8{255, 0, 0, 255} {
		t.Fatalf("leaf drawn pixel = %v, want .Draw red [255 0 0 255]", c)
	}
	// Container starts at y=40: (45, 45) yellow Draw -> (15, 55) green child -> (40, 55) cyan DrawOver.
	if c := pxAt(2, 42); c != [4]uint8{234, 179, 8, 255} {
		t.Fatalf("container Draw pixel = %v, want yellow [234 179 8 255]", c)
	}
	if c := pxAt(15, 55); c != [4]uint8{0, 255, 0, 255} {
		t.Fatalf("container child pixel = %v, want green [0 255 0 255]", c)
	}
	if c := pxAt(40, 55); c != [4]uint8{0, 255, 255, 255} {
		t.Fatalf("container DrawOver pixel = %v, want cyan [0 255 255 255]", c)
	}

	// DPI change (1x -> 2x) must automatically invalidate and re-run .Draw callbacks without widget rebuild.
	tv.Resize(200, 200, 2)
	tv.StepFrame(16 * time.Millisecond)
	if leafDrawCalls != 2 || contDrawCalls != 2 || contOverCalls != 2 {
		t.Fatalf("expected DPI 1x->2x rescale to re-invoke Draw/DrawOver, got leaf=%d cont=%d over=%d",
			leafDrawCalls, contDrawCalls, contOverCalls)
	}
}

func TestAnchorCustomHitRegionNoPanicAndHideLayerSafety(t *testing.T) {
	t.Parallel()
	hideAnchor := NewState(false)
	showDecoyLayer := NewState(false)
	boxW := NewState(float32(160))
	txOff := NewState(float32(0))

	uiClicks := 0
	uiHovers := 0
	unmountCalls := 0
	var lastAnchor NodeAnchor
	var canvas *rtcanvas.Canvas
	var scrollSt ScrollState
	var tv *TestView
	var err error

	tv, err = NewTestView(func(c *Ctx) {
		Col(c).Size(Px(240), Px(140)).Body(func() {
			Box(c).
				Size(Px(80), Px(30)).
				Bg(Hex(0x334155)).
				OnHover(func(h bool) {
					if h {
						uiHovers++
					}
				}).
				OnClick(func(e *InputEvent) { uiClicks++ })

			if showDecoyLayer.Get(c) {
				Key(c, "decoy", func() {
					Box(c).
						Size(Px(40), Px(20)).
						TranslateX(F(1)).
						Bg(Hex(0x64748B))
				})
			}

			Col(c).Size(Px(240), Px(100)).
				ScrollState(&scrollSt, ScrollOpts{Axes: ScrollVertical}).
				Body(func() {
					ah := Box(c).
						Size(Px(boxW.Get(c)), Px(200)).
						TranslateX(F(txOff.Get(c)))
					if hideAnchor.Get(c) {
						ah.Hidden()
					}
					ah.Anchor(func(a *NodeAnchor) {
						lastAnchor = *a
						if !a.Visible {
							return
						}
						if canvas == nil {
							canvas = rtcanvas.NewCanvas(a.Surface, a.Layer, 0)
							canvas.AllocSubChunk(0, []scene.Primitive{
								scene.InlineRectPrimitive(a.Layer, 0, 0, 260, 200, [4]float32{}, 0, scene.PackRGBA8(220, 38, 38, 255)),
							})
							// Register both OOB NodeID and colliding NodeID=2 under custom HitOwner.
							canvas.AddPersistentHitRegion(hit.Region{
								NodeID: 999111,
								Bounds: geom.RectF{X: 0, Y: 0, W: 40, H: 40},
							})
							canvas.AddPersistentHitRegion(hit.Region{
								NodeID: 2,
								Bounds: geom.RectF{X: 40, Y: 0, W: 40, H: 40},
							})
							a.OnUnmount = func() {
								unmountCalls++
								if a.Surface == nil || a.Surface.Scene() == nil || a.Layer == 0 {
									t.Errorf("expected valid Surface/Scene/Layer inside OnUnmount, got surf=%v layer=%d", a.Surface, a.Layer)
								}
								if canvas != nil {
									canvas.Free()
									canvas = nil
								}
								// Re-entrant Detach inside OnUnmount must not panic or double-fire OnUnmount.
								tv.View.Detach()
							}
						} else {
							canvas.SetLayer(a.Layer, 0, 1)
						}
					})
				})
		})
	}, TestViewOptions{Width: 240, Height: 140, Scale: 1, Backend: "software"})
	if err != nil {
		t.Fatalf("NewTestView: %v", err)
	}
	defer tv.Close()

	sc := tv.Harness.Surface.Scene()
	tv.StepFrame(0)
	origLayer := lastAnchor.Layer
	if origLayer == 0 || !lastAnchor.Visible {
		t.Fatalf("expected active Anchor layer, got %+v", lastAnchor)
	}
	if lastAnchor.VisibleRect != (geom.RectF{X: 0, Y: 0, W: 160, H: 100}) {
		t.Fatalf("unexpected initial VisibleRect = %+v", lastAnchor.VisibleRect)
	}

	// Scrolling updates NodeAnchor.VisibleRect live without rebuilding widgets.
	scrollSt.ScrollTo(0, 50)
	tv.StepFrame(16 * time.Millisecond)
	if lastAnchor.VisibleRect != (geom.RectF{X: 0, Y: 50, W: 160, H: 90}) && lastAnchor.VisibleRect.Y != 50 {
		t.Fatalf("expected VisibleRect.Y == 50 after scroll, got %+v", lastAnchor.VisibleRect)
	}

	// Resizing a LayerBinding-backed Anchor updates scene Layer ClipBounds.
	boxW.Set(210)
	tv.StepFrame(16 * time.Millisecond)
	desc, ok := sc.Layers().Get(origLayer)
	if !ok || desc.ClipBounds.W != 210 {
		t.Fatalf("expected updated Anchor ClipBounds.W == 210, got ok=%v desc=%+v", ok, desc)
	}

	// Pointer events over custom hit.Regions (y=45 sits inside anchor viewport) must not panic or hijack uiBtn.
	for _, x := range []float64{10, 50} {
		tv.SendEvent(input.SurfaceEvent{Kind: input.PointerMove, X: x, Y: 45, Timestamp: 20 * time.Millisecond})
		tv.SendEvent(input.SurfaceEvent{Kind: input.PointerDown, X: x, Y: 45, Button: 0, Timestamp: 24 * time.Millisecond})
		tv.SendEvent(input.SurfaceEvent{Kind: input.PointerUp, X: x, Y: 45, Button: 0, Timestamp: 28 * time.Millisecond})
		tv.SendEvent(input.SurfaceEvent{Kind: input.PointerScroll, X: x, Y: 45, DY: 5, Timestamp: 32 * time.Millisecond})
	}
	tv.SendEvent(input.SurfaceEvent{Kind: input.PointerCancel, Timestamp: 36 * time.Millisecond})
	if uiClicks != 0 || uiHovers != 0 {
		t.Fatalf("custom HitOwner hijacked UI node events: clicks=%d hovers=%d", uiClicks, uiHovers)
	}

	// Hide Anchor while allocating unrelated decoy layer: Anchor's LayerID must stay reserved & invisible,
	// so SubChunks cannot collide and unhide restores the exact same layer cleanly.
	hideAnchor.Set(true)
	showDecoyLayer.Set(true)
	tv.StepFrame(48 * time.Millisecond)
	if hiddenDesc, ok := sc.Layers().Get(origLayer); !ok || hiddenDesc.Flags&scene.LayerVisible != 0 {
		t.Fatalf("expected hidden Anchor layer %d preserved with LayerVisible=0, got ok=%v desc=%+v", origLayer, ok, hiddenDesc)
	}

	hideAnchor.Set(false)
	tv.StepFrame(64 * time.Millisecond)
	if !lastAnchor.Visible || lastAnchor.Layer != origLayer {
		t.Fatalf("expected Anchor restored on same Layer %d, got %+v", origLayer, lastAnchor)
	}
	w, _, pix := tv.Readback()
	// Row 55 is inside the unhidden Anchor (below uiBtn 30px + decoy 20px = 50px).
	off := (60*w + 10) * 4
	if got := [4]uint8{pix[off], pix[off+1], pix[off+2], pix[off+3]}; got != [4]uint8{220, 38, 38, 255} {
		t.Fatalf("unhidden Anchor pixel = %v, want red [220 38 38 255]", got)
	}

	// Re-entrant Detach/Close must invoke OnUnmount once cleanly without double-free.
	tv.View.Detach()
	if unmountCalls != 1 {
		t.Fatalf("expected OnUnmount called once on Detach, got %d", unmountCalls)
	}
}

func TestPresenceModalPortalNestedScopeDragHoverAndCustomWaitFor(t *testing.T) {
	t.Parallel()
	// Subtest A: exiting Presence immediately deactivates modal Portal, Escape/outside interception,
	// nested clean Scope hit regions, active hover, and pending drag; mid-exit reversal restores cleanly.
	t.Run("ExitingInteractionAndPortal", func(t *testing.T) {
		t.Parallel()
		showModal := NewState(true)
		modalDismiss := 0
		bgClicks := 0
		nestedClicks := 0
		hoverState := false
		hoverExitCount := 0
		dragStarts := 0

		spec := motion.TransitionSpec{
			Duration: 300 * time.Millisecond,
		}

		tv, err := NewTestView(func(c *Ctx) {
			Box(c).Size(Px(200), Px(200)).Body(func() {
				Box(c).
					Size(Px(180), Px(180)).
					OnClick(func(e *InputEvent) { bgClicks++ })

				Presence(c, showModal.Get(c), spec, func(c *Ctx, st PresenceState) {
					Box(c).
						Size(Px(100), Px(100)).
						Opacity(st.Progress).
						Portal(PortalOpts{
							Modal:            true,
							DismissOnEscape:  true,
							DismissOnOutside: true,
							OnDismiss:        func() { modalDismiss++ },
						}).
						Body(func() {
							// Nested clean Scope that will NOT rebuild on every frame.
							Scope(c, func(c *Ctx) {
								Box(c).
									Size(Px(80), Px(80)).
									Bg(Hex(0x2563EB)).
									OnHover(func(h bool) {
										if hoverState && !h {
											hoverExitCount++
										}
										hoverState = h
									}).
									OnClick(func(e *InputEvent) { nestedClicks++ }).
									DragSource(DragSource{
										Threshold: 4,
										OnDragStart: func(e *InputEvent) (DragPayload, bool) {
											dragStarts++
											return DragPayload{Local: "drag"}, true
										},
									})
							})
						})
				})
			})
		}, TestViewOptions{Width: 200, Height: 200, Scale: 1, Backend: "software"})
		if err != nil {
			t.Fatalf("NewTestView: %v", err)
		}
		defer tv.Close()

		tv.StepFrame(0)
		tv.Settle(30)

		// Move onto nestedTarget and press pointer down (hover active + drag armed).
		tv.SendEvent(input.SurfaceEvent{Kind: input.PointerMove, X: 20, Y: 20, Timestamp: 16 * time.Millisecond})
		tv.SendEvent(input.SurfaceEvent{Kind: input.PointerDown, X: 20, Y: 20, Button: 0, Timestamp: 20 * time.Millisecond})
		if !hoverState {
			t.Fatal("expected hover active on nestedTarget before exit")
		}

		// Flip showModal -> false: Presence enters PresenceExiting immediately.
		showModal.Set(false)
		tv.StepFrame(16 * time.Millisecond)

		if hoverExitCount != 1 || hoverState {
			t.Fatalf("expected hover exit fired immediately on PresenceExiting, exitCount=%d state=%v", hoverExitCount, hoverState)
		}
		// Router modal must already be popped: outside click hits bgBtn instead of triggering exiting Portal OnDismiss.
		tv.SendEvent(input.SurfaceEvent{Kind: input.PointerDown, X: 150, Y: 150, Button: 0, Timestamp: 40 * time.Millisecond})
		tv.SendEvent(input.SurfaceEvent{Kind: input.PointerUp, X: 150, Y: 150, Button: 0, Timestamp: 44 * time.Millisecond})
		if modalDismiss != 0 {
			t.Fatalf("exiting Portal still intercepted outside click: dismiss=%d", modalDismiss)
		}
		if bgClicks != 1 {
			t.Fatalf("expected outside click to reach background after exiting modal popped, bgClicks=%d", bgClicks)
		}

		// Nested clean Scope hit region must be stripped during PresenceExiting, and pending drag cancelled.
		tv.SendEvent(input.SurfaceEvent{Kind: input.PointerMove, X: 40, Y: 40, Timestamp: 48 * time.Millisecond})
		tv.SendEvent(input.SurfaceEvent{Kind: input.PointerDown, X: 20, Y: 20, Button: 0, Timestamp: 52 * time.Millisecond})
		tv.SendEvent(input.SurfaceEvent{Kind: input.PointerUp, X: 20, Y: 20, Button: 0, Timestamp: 56 * time.Millisecond})
		if dragStarts != 0 {
			t.Fatalf("expected pending drag cancelled on PresenceExiting, got dragStarts=%d", dragStarts)
		}
		if nestedClicks != 0 {
			t.Fatalf("expected nested clean Scope click suppressed during PresenceExiting, got %d", nestedClicks)
		}
		if bgClicks < 2 {
			t.Fatalf("expected click at (20,20) to fall through stripped nested Scope to bgBtn, bgClicks=%d", bgClicks)
		}

		// Escape must NOT trigger exiting Portal OnDismiss.
		tv.SendEvent(input.SurfaceEvent{Kind: input.KeyPressed, Key: input.KeyEscape, Timestamp: 60 * time.Millisecond})
		if modalDismiss != 0 {
			t.Fatalf("exiting Portal responded to Escape: dismiss=%d", modalDismiss)
		}

		// Mid-exit reversal must restore nested clean Scope hit regions & modal behavior.
		showModal.Set(true)
		tv.StepFrame(16 * time.Millisecond)
		tv.Settle(30)
		tv.SendEvent(input.SurfaceEvent{Kind: input.PointerDown, X: 20, Y: 20, Button: 0, Timestamp: 80 * time.Millisecond})
		tv.SendEvent(input.SurfaceEvent{Kind: input.PointerUp, X: 20, Y: 20, Button: 0, Timestamp: 84 * time.Millisecond})
		if nestedClicks != 1 {
			t.Fatalf("expected restored nested Scope click after mid-exit reversal, got %d", nestedClicks)
		}
	})

	// Subtest B: ReducedMotion / Instant exit has 0 ghost frames + stale childScope reuse safety.
	t.Run("InstantZeroGhostAndStaleScopeReuse", func(t *testing.T) {
		t.Parallel()
		showInst := NewState(true)
		showOther := NewState(false)
		sawExiting := 0

		tv, err := NewTestView(func(c *Ctx) {
			Col(c).Size(Px(100), Px(100)).Body(func() {
				Presence(c, showInst.Get(c), motion.TransitionSpec{Instant: true}, func(c *Ctx, st PresenceState) {
					if st.Exiting {
						sawExiting++
					}
					Box(c).Size(Px(40), Px(40)).Bg(Hex(0xEF4444))
				})
				if showOther.Get(c) {
					Key(c, "other", func() {
						Scope(c, func(c *Ctx) {
							Box(c).Size(Px(40), Px(40)).Bg(Hex(0x22C55E))
						})
					})
				}
			})
		}, TestViewOptions{Width: 100, Height: 100, Scale: 1, Backend: "software"})
		if err != nil {
			t.Fatalf("NewTestView: %v", err)
		}
		defer tv.Close()

		tv.StepFrame(0)
		showInst.Set(false)
		tv.StepFrame(16 * time.Millisecond)
		if sawExiting != 0 {
			t.Fatalf("instant Presence should unmount immediately without 1-frame PresenceExiting ghost, sawExiting=%d", sawExiting)
		}
		_, _, pix := tv.Readback()
		if pix[0] != 0 || pix[3] != 0 {
			t.Fatalf("expected instant unmount to clear pixels on same frame, got top-left %v", pix[:4])
		}

		// Recycle freed Scope slot via another Scope, then remount Presence cleanly.
		showOther.Set(true)
		tv.StepFrame(16 * time.Millisecond)
		showInst.Set(true)
		tv.StepFrame(16 * time.Millisecond)
		w, _, pix := tv.Readback()
		if pix[0] != 239 || pix[1] != 68 || pix[2] != 68 {
			t.Fatalf("expected remounted Presence at top-left after Scope reuse, w=%d got %v", w, pix[:4])
		}
	})

	// Subtest C: PresenceCustom duplicate WaitFor on same track + mid-exit parent rebuild.
	t.Run("CustomWaitForDedupAndMidExitRebuild", func(t *testing.T) {
		t.Parallel()
		showCustom := NewState(true)
		parentBump := NewState(0)
		exitDraws := 0
		unmountCalls := 0

		tv, err := NewTestView(func(c *Ctx) {
			_ = parentBump.Get(c)
			Col(c).Size(Px(80), Px(80)).Body(func() {
				PresenceCustom(c, showCustom.Get(c), func(c *Ctx, st PresenceState) {
					target := float32(1)
					if st.Exiting {
						exitDraws++
						target = 0
					}
					opVal := SpringFrom(c, 1, target, motion.SpringSnappy)
					if st.Exiting {
						// Register the same track twice.
						st.WaitFor(opVal)
						st.WaitFor(opVal)
					}
					Box(c).
						Size(Px(60), Px(60)).
						Opacity(opVal).
						Bg(Hex(0xF97316)).
						Anchor(func(a *NodeAnchor) {
							if a.Visible && a.OnUnmount == nil {
								a.OnUnmount = func() { unmountCalls++ }
							}
						})
				})
			})
		}, TestViewOptions{Width: 80, Height: 80, Scale: 1, Backend: "software"})
		if err != nil {
			t.Fatalf("NewTestView: %v", err)
		}
		defer tv.Close()

		tv.StepFrame(0)
		tv.Settle(40)

		showCustom.Set(false)
		tv.StepFrame(16 * time.Millisecond)
		if exitDraws != 1 {
			t.Fatalf("expected 1 exiting build, got %d", exitDraws)
		}
		// Trigger a mid-exit parent rebuild before spring settles.
		parentBump.Set(1)
		tv.StepFrame(16 * time.Millisecond)

		tv.Settle(80)
		if unmountCalls != 1 {
			t.Fatalf("expected PresenceCustom to settle and unmount once after duplicate WaitFor + mid-exit rebuild, got %d", unmountCalls)
		}
	})
}

func TestColorPaintConversionRoundTrip(t *testing.T) {
	t.Parallel()
	opaque := Hex(0x38BDF8)
	p := opaque.Paint()
	gotOpaque := FromPaint(p)
	if gotOpaque != opaque {
		t.Fatalf("opaque round-trip mismatch: got %+v want %+v", gotOpaque, opaque)
	}

	// Translucent color un-premultiplies cleanly via FromPaint.
	semi := HexA(0xC8643280)
	semiPaint := semi.Paint()
	if semiPaint.R <= 0 || semiPaint.R >= 0.8 || semiPaint.A == 0 {
		t.Fatalf("expected premultiplied Paint color, got %+v", semiPaint)
	}
	rt := FromPaint(semiPaint)
	if rt.A == 0 || rt.R < semi.R-0.01 || rt.R > semi.R+0.01 || rt.G < semi.G-0.01 || rt.G > semi.G+0.01 {
		t.Fatalf("translucent FromPaint round-trip mismatch: got %+v want ~%+v", rt, semi)
	}

	if z := FromPaint(paint.Color{R: 1, G: 1, B: 1, A: 0}); z != (Color{}) {
		t.Fatalf("zero alpha should return zero Color, got %+v", z)
	}
}

func BenchmarkPresenceSteadyZeroAlloc(b *testing.B) {
	tick := NewState(0)
	steadySpec := TransitionDefault
	bodyFn := func(c *Ctx, st PresenceState) {
		Box(c).Size(Px(64), Px(32)).Opacity(st.Progress).Bg(Hex(0x10B981))
	}

	rt := engine.NewRuntime(engine.RuntimeOptions{Backend: "software"})
	defer rt.Close()
	v := NewView(rt, func(c *Ctx) {
		_ = tick.Get(c)
		Presence(c, true, steadySpec, bodyFn)
	}, ViewOptions{})
	defer v.Detach()
	surf := v.Surface()
	surf.AttachTarget(engine.SurfaceTarget{
		InitialWidth:  128,
		InitialHeight: 64,
		InitialScale:  1,
		InitialEnv:    input.Env{Scale: 1, Active: true, Focused: true},
	})
	surf.MarkDirty(input.DirtyTree)
	surf.StepFrame(input.SurfaceEvent{Timestamp: 8 * time.Millisecond})
	// Advance past initial enter animation so Presence rests in PresencePresent.
	ts := 16 * time.Millisecond
	for i := 0; i < 30; i++ {
		ts += 16 * time.Millisecond
		surf.StepFrame(input.SurfaceEvent{Timestamp: ts})
	}

	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		tick.Set(i + 1)
		ts += 8 * time.Millisecond
		surf.StepFrame(input.SurfaceEvent{Timestamp: ts})
	}
}

func BenchmarkDrawHoisted120Hz(b *testing.B) {
	phase := NewState(0)
	var curVal atomic.Uint32
	drawFn := func(p *paint.Painter, bounds geom.RectF) {
		v := float32(curVal.Load()%64) * 2
		p.RoundedRect(bounds, [4]float32{8, 8, 8, 8}, paint.Hex(0x1E293B))
		p.Border(bounds, paint.BorderStyle{Width: 1, Color: paint.Hex(0x64748B), SubStyle: scene.BorderSolid})
		p.FillRect(geom.RectF{X: float64(12 + v), Y: 20, W: 36, H: 36}, paint.Hex(0x38BDF8))
		p.Line(paint.PtF{X: 8, Y: 90}, paint.PtF{X: 192, Y: 90}, 2, paint.White)
	}

	rt := engine.NewRuntime(engine.RuntimeOptions{Backend: "software"})
	defer rt.Close()
	v := NewView(rt, func(c *Ctx) {
		curVal.Store(uint32(phase.Get(c)))
		Box(c).Size(Px(200), Px(120)).Draw(drawFn)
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

func TestAnchorScaleAndAtlasEpochInvalidation(t *testing.T) {
	t.Parallel()
	calls := 0
	var lastScale float32
	var lastEpoch uint64

	tv, err := NewTestView(func(c *Ctx) {
		Box(c).Size(Px(180), Px(90)).Anchor(func(a *NodeAnchor) {
			if !a.Visible {
				return
			}
			calls++
			lastScale = a.Scale
			lastEpoch = a.AtlasEpoch
		})
	}, TestViewOptions{Width: 200, Height: 120, Scale: 1, Backend: "software"})
	if err != nil {
		t.Fatalf("NewTestView: %v", err)
	}
	defer tv.Close()

	tv.StepFrame(0)
	if calls != 1 || lastScale != 1 {
		t.Fatalf("initial anchor call = (%d, scale=%v), want (1, 1)", calls, lastScale)
	}

	// Steady clean frame must not re-fire anchor callback.
	tv.StepFrame(8 * time.Millisecond)
	if calls != 1 {
		t.Fatalf("expected steady frame not to re-fire anchor, got %d", calls)
	}

	// Scale change fires anchor with new Scale.
	tv.Harness.Surface.Resize(200, 120, 2)
	tv.StepFrame(8 * time.Millisecond)
	if calls != 2 || lastScale != 2 {
		t.Fatalf("expected scale change to fire anchor with scale=2, got calls=%d scale=%v", calls, lastScale)
	}

	// Forced AtlasPool repack fires anchor with updated AtlasEpoch.
	prevEpoch := lastEpoch
	tv.Harness.Runtime.AtlasPool.Mask.ForceReset()
	tv.Harness.Surface.MarkDirty(input.DirtyPaint)
	tv.StepFrame(8 * time.Millisecond)
	if calls != 3 || lastEpoch <= prevEpoch {
		t.Fatalf("expected ForceReset repack to fire anchor with bumped epoch: calls=%d epoch=%d prev=%d", calls, lastEpoch, prevEpoch)
	}
}

func TestUnlayeredContainerDynamicBgAndSiblingReorderPaintOrder(t *testing.T) {
	t.Parallel()
	active := NewState(false)
	flipped := NewState(false)

	tv, err := NewTestView(func(c *Ctx) {
		Col(c).Size(Px(200), Px(160)).Bg(Hex(0x0F172A)).Body(func() {
			// Unlayered container initially has no background chunk (transparent), while its
			// child allocates a chunk on Frame 0. When active flips true, the container allocates
			// an opaque blue background chunk and inserts a leading indicator; the reused child
			// must still paint ABOVE the newly allocated background.
			rowBg := RGBA(0, 0, 0, 0)
			if active.Get(c) {
				rowBg = Hex(0x2563EB)
			}
			Row(c).Size(Px(160), Px(40)).Bg(rowBg).Pad(Edge{Left: 8, Top: 8}).Gap(8).Body(func() {
				if active.Get(c) {
					Key(c, "ind", func() {
						Box(c).Size(Px(6), Px(20)).Bg(Hex(0x38BDF8))
					})
				}
				Box(c).Size(Px(60), Px(20)).Bg(Hex(0x22C55E))
			})

			// Overlapping unlayered siblings that reorder without reallocating chunks.
			Box(c).Size(Px(80), Px(60)).Body(func() {
				if !flipped.Get(c) {
					Key(c, "red", func() {
						Box(c).Size(Px(40), Px(40)).Pos(0, 0).Bg(Hex(0xFF0000))
					})
					Key(c, "yellow", func() {
						Box(c).Size(Px(40), Px(40)).Pos(10, 10).Bg(Hex(0xFFFF00))
					})
				} else {
					Key(c, "yellow", func() {
						Box(c).Size(Px(40), Px(40)).Pos(10, 10).Bg(Hex(0xFFFF00))
					})
					Key(c, "red", func() {
						Box(c).Size(Px(40), Px(40)).Pos(0, 0).Bg(Hex(0xFF0000))
					})
				}
			})
		})
	}, TestViewOptions{Width: 200, Height: 160, Scale: 1, Backend: "software"})
	if err != nil {
		t.Fatalf("NewTestView: %v", err)
	}
	defer tv.Close()

	pxAt := func(x, y int) [4]uint8 {
		w, _, pix := tv.Readback()
		off := (y*w + x) * 4
		return [4]uint8{pix[off], pix[off+1], pix[off+2], pix[off+3]}
	}

	tv.StepFrame(0)
	// Before active: label sits at (8..68, 8..28) in green, overlap at (20, 60) is yellow on top.
	if c := pxAt(20, 18); c != [4]uint8{0x22, 0xC5, 0x5E, 0xFF} {
		t.Fatalf("initial label pixel = %v, want green", c)
	}
	if c := pxAt(20, 60); c != [4]uint8{0xFF, 0xFF, 0x00, 0xFF} {
		t.Fatalf("initial overlap pixel = %v, want yellow on top", c)
	}

	// Activate container background + insert leading indicator:
	// nav bg at (120, 18) is blue, indicator at (10, 18) is cyan, reused label at (30, 18) must stay green!
	active.Set(true)
	tv.StepFrame(16 * time.Millisecond)
	if c := pxAt(120, 18); c != [4]uint8{0x25, 0x63, 0xEB, 0xFF} {
		t.Fatalf("active nav bg pixel = %v, want blue [37 99 235 255]", c)
	}
	if c := pxAt(10, 18); c != [4]uint8{0x38, 0xBD, 0xF8, 0xFF} {
		t.Fatalf("active indicator pixel = %v, want cyan [56 189 248 255]", c)
	}
	if c := pxAt(30, 18); c != [4]uint8{0x22, 0xC5, 0x5E, 0xFF} {
		t.Fatalf("reused label pixel after container gained Bg = %v, want green (covered by parent Bg!)", c)
	}

	// Reorder overlapping siblings: red moves after yellow, so overlap pixel (20, 60) must become red.
	flipped.Set(true)
	tv.StepFrame(16 * time.Millisecond)
	if c := pxAt(20, 60); c != [4]uint8{0xFF, 0x00, 0x00, 0xFF} {
		t.Fatalf("reordered overlap pixel = %v, want red on top", c)
	}
}

func TestRecycledLayerIDAndReorderedLayeredSiblingsPaintOrder(t *testing.T) {
	t.Parallel()
	tab := NewState(0)
	flipped := NewState(false)
	var scrollSt ScrollState

	tv, err := NewTestView(func(c *Ctx) {
		Box(c).Size(Px(160), Px(120)).Bg(Hex(0x0A0F1C)).Body(func() {
			if tab.Get(c) == 0 {
				Key(c, "tab0", func() {
					// Scroll container allocates parent layer (1) + content layer (2);
					// unmounting frees child (2) before parent (1) so recycled IDs come out [2, 1].
					Col(c).Size(Px(160), Px(120)).Clip(ClipRect).
						ScrollState(&scrollSt, ScrollOpts{Axes: ScrollVertical}).
						Body(func() {
							Box(c).Size(Px(100), Px(200)).Bg(Hex(0x111827))
						})
				})
			} else {
				Key(c, "tab1", func() {
					ZStack(c).Size(Px(160), Px(120)).Body(func() {
						if !flipped.Get(c) {
							Key(c, "desk", func() {
								Box(c).Size(Px(160), Px(120)).Opacity(F(0.5)).Isolate(BlendNormal).
									Bg(Hex(0xFF0000))
							})
							Key(c, "activePage", func() {
								Box(c).Size(Px(80), Px(80)).Pos(40, 20).
									Clip(ClipRounded).Radius(8).Bg(Hex(0x1B263B))
							})
						} else {
							Key(c, "activePage", func() {
								Box(c).Size(Px(80), Px(80)).Pos(40, 20).
									Clip(ClipRounded).Radius(8).Bg(Hex(0x1B263B))
							})
							Key(c, "desk", func() {
								Box(c).Size(Px(160), Px(120)).Opacity(F(0.5)).Isolate(BlendNormal).
									Bg(Hex(0xFF0000))
							})
						}
					})
				})
			}
		})
	}, TestViewOptions{Width: 160, Height: 120, Scale: 1, Backend: "software"})
	if err != nil {
		t.Fatalf("NewTestView: %v", err)
	}
	defer tv.Close()

	pxAt := func(x, y int) [4]uint8 {
		w, _, pix := tv.Readback()
		off := (y*w + x) * 4
		return [4]uint8{pix[off], pix[off+1], pix[off+2], pix[off+3]}
	}

	tv.StepFrame(0)
	// Switch from scroll tab to ZStack: desk gets recycled LayerID 2, activePage gets LayerID 1.
	// activePage (declared second) must stay solidly on top of desk (no red bleed-through).
	tab.Set(1)
	tv.StepFrame(16 * time.Millisecond)
	if c := pxAt(80, 60); c != [4]uint8{0x1B, 0x26, 0x3B, 0xFF} {
		t.Fatalf("activePage center pixel = %v, want opaque [27 38 59 255] (recycled LayerID inverted paint order!)", c)
	}

	// Reordering desk after activePage must composite translucent red desk on top of activePage.
	flipped.Set(true)
	tv.StepFrame(16 * time.Millisecond)
	if c := pxAt(80, 60); c[0] < 120 {
		t.Fatalf("after moving red desk above activePage, pixel = %v, want red blend > 120", c)
	}
}
