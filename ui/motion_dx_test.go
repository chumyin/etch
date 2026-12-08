package ui_test

import (
	"image"
	"testing"
	"time"

	"github.com/ekesti/etch/rt/motion"
	"github.com/ekesti/etch/sys/input"
	"github.com/ekesti/etch/ui"
	"github.com/ekesti/etch/ui/uitest"
)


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
			ui.Box(c).TestID("card").Pos(40, 40).Size(ui.Px(80), ui.Px(40)).
				Bg(ui.Hex(0x3B82F6)).
				BindTranslate(dragX.Float(c), dragY.Float(c)).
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
		v := ui.AnimateFloatFrom(c, 100, 0, ui.SpringSpec{Stiffness: 300, Damping: 35, Mass: 1})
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

