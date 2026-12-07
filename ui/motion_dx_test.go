package ui_test

import (
	"image"
	"testing"
	"time"

	"github.com/ekesti/etch/gfx/scene"
	"github.com/ekesti/etch/rt/motion"
	"github.com/ekesti/etch/sys/input"
	"github.com/ekesti/etch/ui"
	"github.com/ekesti/etch/ui/uitest"
)

func TestNamespaceSharedInIsolationAndPresenceExitExclusion(t *testing.T) {
	t.Parallel()
	step := ui.NewState(0)
	reopen := ui.NewState(false)

	tv, err := uitest.NewTestView(func(c *ui.Ctx) {
		nsA := ui.UseNamespace(c)
		nsB := ui.UseNamespace(c)
		st := step.Get(c)
		showDest := reopen.Get(c)

		ui.Col(c).Size(ui.Fill, ui.Fill).Body(func() {
			if st == 0 {
				c.KeyStr("srcA")
				ui.Box(c).Pos(10, 10).Size(ui.Px(40), ui.Px(40)).
					Bg(ui.Hex(0x2563EB)).
					SharedIn(nsA, "pill")
				c.KeyStr("srcB")
				ui.Box(c).Pos(200, 10).Size(ui.Px(40), ui.Px(40)).
					Bg(ui.Hex(0xDC2626)).
					SharedIn(nsB, "pill")
			} else {
				c.KeyStr("dstA")
				ui.Box(c).TestID("dstA").Pos(180, 10).Size(ui.Px(80), ui.Px(40)).
					Bg(ui.Hex(0x2563EB)).
					SharedIn(nsA, "pill")
				c.KeyStr("dstB")
				ui.Box(c).TestID("dstB").Pos(20, 140).Size(ui.Px(80), ui.Px(40)).
					Bg(ui.Hex(0xDC2626)).
					SharedIn(nsB, "pill")
			}

			// Exiting Presence hero must not steal Shared src matching from live slot.
			ui.PresenceWith(c, !showDest, ui.PresenceOpts{
				Enter:  ui.TransitionSpec{Duration: 120 * time.Millisecond},
				Exit:   ui.TransitionSpec{Duration: 120 * time.Millisecond},
				Spring: &motion.SpringGentle,
			}, func(c *ui.Ctx, pst ui.PresenceState) {
				c.KeyStr("exitingHero")
				ui.Box(c).Pos(20, 80).Size(ui.Px(48), ui.Px(48)).
					Bg(ui.Hex(0x16A34A)).
					PresenceEffect(pst, ui.PresenceScaleFade(0.8)).
					SharedIn(nsA, "hero")
			})
			if showDest {
				c.KeyStr("liveHero")
				ui.Box(c).TestID("liveHero").Pos(120, 80).Size(ui.Px(64), ui.Px(64)).
					Bg(ui.Hex(0x16A34A)).
					SharedIn(nsA, "hero")
			}
		})
	}, uitest.TestViewOptions{Width: 320, Height: 240, Scale: 1, Backend: "software"})
	if err != nil {
		t.Fatalf("NewTestView: %v", err)
	}
	defer tv.Close()
	tv.StepFrame(0)

	// Move both SharedIn slots independently.
	step.Set(1)
	tv.StepFrame(16 * time.Millisecond)

	dstA := tv.MustFindByTestID(t, "dstA")
	dstB := tv.MustFindByTestID(t, "dstB")
	if dstA.Bounds.W != 80 || dstB.Bounds.W != 80 || dstA.Bounds.Y >= 50 || dstB.Bounds.Y < 100 {
		t.Fatalf("expected dstA (top row) and dstB (bottom row) layout rects, got rectA=%+v rectB=%+v", dstA.Bounds, dstB.Bounds)
	}

	// Trigger Presence exit while simultaneously mounting liveHero in same namespace.
	reopen.Set(true)
	tv.StepFrame(16 * time.Millisecond)
	tv.StepFrame(16 * time.Millisecond)
	tv.Settle(30)
	tv.MustFindByTestID(t, "liveHero")
}

func TestSpringStatePanZeroGoRebuildAndPreservedHandlers(t *testing.T) {
	t.Parallel()
	builds := 0
	var lastKey input.Key
	var scrollDY float32
	var panPhases []ui.PanPhase

	tv, err := uitest.NewTestView(func(c *ui.Ctx) {
		builds++
		dragX := ui.UseSpringState(c, 0, motion.SpringSnappy)
		dragY := ui.UseSpringState(c, 0, motion.SpringSnappy)

		ui.Box(c).Size(ui.Fill, ui.Fill).Body(func() {
			c.KeyStr("card")
			ui.Box(c).TestID("card").Pos(40, 40).Size(ui.Px(80), ui.Px(40)).
				Bg(ui.Hex(0x3B82F6)).
				Translate(dragX.Float(c), dragY.Float(c)).
				Focusable().
				Input(ui.Input{
					OnScroll: func(ev *ui.InputEvent) {
						scrollDY += ev.DY
					},
				}).
				OnKeyDown(func(ev *ui.InputEvent) {
					lastKey = ev.Key
				}).
				OnPan(ui.PanOpts{
					Slop: 4,
					OnPan: func(ev *ui.PanEvent) {
						panPhases = append(panPhases, ev.Phase)
						switch ev.Phase {
						case ui.PanStart, ui.PanMove:
							dragX.Set(ev.DX)
							dragY.Set(ev.DY)
						case ui.PanEnd, ui.PanCancel:
							dragX.AnimateTo(0, motion.SpringBouncy)
							dragY.AnimateTo(0, motion.SpringBouncy)
						}
					},
				})
		})
	}, uitest.TestViewOptions{Width: 260, Height: 180, Scale: 1, Backend: "software"})
	if err != nil {
		t.Fatalf("NewTestView: %v", err)
	}
	defer tv.Close()
	tv.StepFrame(0)
	baseBuilds := builds

	// Hover before pan shows open-hand CursorGrab.
	card := tv.MustFindByTestID(t, "card")
	tv.Hover(card)
	if got := tv.Cursor(); got != input.CursorGrab {
		t.Fatalf("expected CursorGrab before drag, got %v", got)
	}

	// Wheel and KeyDown attached alongside OnPan must survive intact!
	tv.FocusTestID(t, "card")
	tv.PressKey(input.KeyK)
	tv.Wheel(60, 55, 0, -12)
	if lastKey != input.KeyK {
		t.Fatalf("OnKeyDown clobbered by OnPan: got %v, want KeyK", lastKey)
	}
	if scrollDY != -12 {
		t.Fatalf("OnWheel clobbered by OnPan: got %v, want -12", scrollDY)
	}

	// Drag across screen -> CursorGrabbing during drag, 0 Go rebuilds, settles back cleanly.
	tv.SendEvent(input.SurfaceEvent{Kind: input.PointerDown, X: 60, Y: 55, Button: 0, Timestamp: 10 * time.Millisecond})
	tv.SendEvent(input.SurfaceEvent{Kind: input.PointerMove, X: 110, Y: 75, Timestamp: 26 * time.Millisecond})
	if got := tv.Cursor(); got != input.CursorGrabbing {
		t.Fatalf("expected CursorGrabbing during drag, got %v", got)
	}
	tv.SendEvent(input.SurfaceEvent{Kind: input.PointerUp, X: 110, Y: 75, Button: 0, Timestamp: 42 * time.Millisecond})
	tv.StepFrame(16 * time.Millisecond)
	if got := tv.Cursor(); got != input.CursorGrab {
		t.Fatalf("expected CursorGrab restored after drag end, got %v", got)
	}
	if builds != baseBuilds {
		t.Fatalf("SpringState pan caused %d unexpected Go rebuild(s)", builds-baseBuilds)
	}
	if len(panPhases) < 2 || panPhases[0] != ui.PanStart || panPhases[len(panPhases)-1] != ui.PanEnd {
		t.Fatalf("unexpected pan phases: %v", panPhases)
	}
	tv.Settle(40)
	if builds != baseBuilds {
		t.Fatalf("SpringState settle caused %d unexpected Go rebuild(s)", builds-baseBuilds)
	}
}

func TestAnimateFloatFromAndSnapJump(t *testing.T) {
	t.Parallel()
	var vals []float32
	tv, err := uitest.NewTestView(func(c *ui.Ctx) {
		v := ui.AnimateFloatFrom(c.KeyStr("slide"), 100, 0, ui.SpringSpec{Stiffness: 300, Damping: 35, Mass: 1})
		vals = append(vals, v)
	}, uitest.TestViewOptions{Width: 100, Height: 60, Scale: 1, Backend: "software"})
	if err != nil {
		t.Fatalf("NewTestView: %v", err)
	}
	defer tv.Close()
	tv.StepFrame(0)
	if len(vals) == 0 || vals[0] != 100 {
		t.Fatalf("initial AnimateFloatFrom value = %v, want 100", vals)
	}
	tv.StepFrame(16 * time.Millisecond)
	tv.StepFrame(16 * time.Millisecond)
	last := vals[len(vals)-1]
	if !(last < 100 && last > 0) {
		t.Fatalf("expected spring value strictly between 0 and 100 after stepping, got %v", last)
	}
}

func countInMotionLayers(sc *scene.Scene) int {
	if sc == nil {
		return 0
	}
	n := 0
	for id := scene.LayerID(0); int(id) < sc.Layers().Len(); id++ {
		if d, ok := sc.Layers().Get(id); ok && d.Flags&scene.LayerInMotion != 0 {
			n++
		}
	}
	return n
}

func TestGoMotionLayerInMotionAnimateFloatAndSettle(t *testing.T) {
	t.Parallel()
	target := ui.NewState[float32](0)
	tv, err := uitest.NewTestView(func(c *ui.Ctx) {
		x := ui.AnimateFloat(c, target.Get(c), ui.SpringSpec{Stiffness: 300, Damping: 35, Mass: 1})
		ui.Col(c).Size(ui.Fill, ui.Fill).Body(func() {
			ui.Box(c).TestID("mover").Size(ui.Px(40), ui.Px(20)).Translate(ui.F(x), ui.F(0))
		})
	}, uitest.TestViewOptions{Width: 200, Height: 100, Scale: 1, Backend: "software"})
	if err != nil {
		t.Fatalf("NewTestView: %v", err)
	}
	defer tv.Close()
	tv.StepFrame(0)
	sc := tv.View.Surface().Scene()
	if got := countInMotionLayers(sc); got != 0 {
		t.Fatalf("initial in-motion layer count = %d, want 0", got)
	}

	// Start AnimateFloat transition: should set LayerInMotion as soon as the layer begins moving.
	target.Set(100)
	for range 4 {
		tv.StepFrame(16 * time.Millisecond)
		if countInMotionLayers(sc) > 0 {
			break
		}
	}
	if got := countInMotionLayers(sc); got == 0 {
		t.Fatalf("expected LayerInMotion=true while AnimateFloat is driving layer transform")
	}

	// After settling + 48ms timer cooldown, LayerInMotion should clear automatically.
	tv.Settle(100)
	for range 8 {
		tv.StepFrame(16 * time.Millisecond)
	}
	if got := countInMotionLayers(sc); got != 0 {
		t.Fatalf("settled in-motion layer count = %d, want 0", got)
	}
}

func TestGoMotionLayerInMotionManualRequestFrameAndDiscreteJump(t *testing.T) {
	t.Parallel()
	pos := ui.NewState[float32](0)
	tv, err := uitest.NewTestView(func(c *ui.Ctx) {
		ui.Col(c).Size(ui.Fill, ui.Fill).Body(func() {
			ui.Box(c).TestID("manual").Size(ui.Px(40), ui.Px(20)).Translate(ui.F(pos.Get(c)), ui.F(0))
		})
	}, uitest.TestViewOptions{Width: 200, Height: 100, Scale: 1, Backend: "software"})
	if err != nil {
		t.Fatalf("NewTestView: %v", err)
	}
	defer tv.Close()
	tv.StepFrame(0)
	sc := tv.View.Surface().Scene()

	// Single discrete jump without active motion or consecutive frames must stay crisp (LayerInMotion=false).
	pos.Set(50)
	tv.StepFrame(16 * time.Millisecond)
	if got := countInMotionLayers(sc); got != 0 {
		t.Fatalf("discrete 1-frame jump in-motion count = %d, want 0", got)
	}

	// Consecutive per-frame changes must mark LayerInMotion until cooldown elapses.
	pos.Set(60)
	tv.StepFrame(16 * time.Millisecond)
	pos.Set(70)
	tv.StepFrame(16 * time.Millisecond)
	if got := countInMotionLayers(sc); got == 0 {
		t.Fatalf("consecutive manual frames should set LayerInMotion=true")
	}
	for range 8 {
		tv.StepFrame(16 * time.Millisecond)
	}
	if got := countInMotionLayers(sc); got != 0 {
		t.Fatalf("after manual motion stops, in-motion count = %d, want 0", got)
	}
}

func TestGoMotionLayerSettleRestoresSnapText(t *testing.T) {
	t.Parallel()
	target := ui.NewState[float32](0)
	tv, err := uitest.NewTestView(func(c *ui.Ctx) {
		x := ui.AnimateFloat(c, target.Get(c), ui.SpringSpec{Stiffness: 400, Damping: 40, Mass: 1})
		ui.Col(c).Size(ui.Fill, ui.Fill).Body(func() {
			ui.Box(c).Size(ui.Px(80), ui.Px(30)).Translate(ui.F(x), ui.F(0.3)).Body(func() {
				ui.Text(c, "Hello", ui.TextStyle{})
			})
		})
	}, uitest.TestViewOptions{Width: 200, Height: 100, Scale: 1, Backend: "software"})
	if err != nil {
		t.Fatalf("NewTestView: %v", err)
	}
	defer tv.Close()
	tv.StepFrame(0)

	target.Set(40)
	tv.StepFrame(16 * time.Millisecond)
	tv.StepFrame(16 * time.Millisecond)
	sc := tv.View.Surface().Scene()
	vp := image.Rect(0, 0, 200, 100)
	planMoving := sc.Compile(vp, 1, 0)
	for id, gl := range planMoving.Layers {
		if d, ok := sc.Layers().Get(scene.LayerID(id)); ok && d.Flags&scene.LayerInMotion != 0 && gl.SnapText() {
			t.Fatalf("moving layer %d should have SnapText()=false", id)
		}
	}

	tv.Settle(80)
	for range 8 {
		tv.StepFrame(16 * time.Millisecond)
	}
	planSettled := sc.Compile(vp, 1, 0)
	foundSnapped := false
	for id, gl := range planSettled.Layers {
		if d, ok := sc.Layers().Get(scene.LayerID(id)); ok && d.Transform[4] > 39 && gl.SnapText() {
			foundSnapped = true
		}
	}
	if !foundSnapped {
		t.Fatalf("expected settled translated layer to restore SnapText()=true")
	}
}
