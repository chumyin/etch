package ui_test

import (
	"bytes"
	"github.com/ekesti/etch/gfx/text"
	"github.com/ekesti/etch/rt/probe"
	"github.com/ekesti/etch/sys/input"
	"github.com/ekesti/etch/ui"
	"testing"
	"time"
)

func TestScrollChoreographyExprDAGAndCleanup(t *testing.T) {
	t.Parallel()
	scrollSt := ui.NewScrollState()
	showHeader := ui.NewState(true)
	rootBuilds := 0

	tv, err := workloadNewView("software", probe.NewRecorder(true), func(c *ui.Ctx) {
		rootBuilds++
		ui.ZStack(c).Size(ui.Fill, ui.Fill).Bg(ui.Hex(0x0A0F1C)).Body(func() {
			// Reference ProgressY even before the Scroll container is declared below.
			prog := scrollSt.ProgressY(c)
			smooth := prog.Clamp(c, 0, 1)
			accent := ui.Mix(c, ui.Hex(0x38BDF8), ui.Hex(0xF43F5E), prog)

			if showHeader.Get(c) {
				ui.Key(c, "hdr", func() {
					ui.Col(c).Size(ui.Px(600), ui.Px(64)).Pos(40, 12).
						TransformOrigin(0, 0).
						BindScaleXY(smooth.Remap(c, 0, 1, 0.5, 1.0), ui.Lerp(c, 1, 1, ui.Float{})).
						BindTranslateX(prog.Mul(c, 40).Add(c, 4)).
						BindOpacity(prog.Remap(c, 0, 1, 0.7, 1.0).Clamp(c, 0.7, 1.0)).
						Bg(accent).Radius(8).
						Body(func() {
							ui.Text(c, "Expr Header", text.Style{Size: 13}).Fg(ui.Hex(0x0A0F1C))
						})
				})
			}

			ui.Col(c).Size(ui.Fill, ui.Fill).Clip(ui.ClipRect).
				Scroll(ui.ScrollOpts{State: scrollSt, Axes: ui.ScrollVertical}).
				Pad(ui.Edge{Top: 96, Left: 40, Right: 40, Bottom: 40}).Gap(12).
				Body(func() {
					for i := range 60 {
						ui.Key(c, i, func() {
							ui.Box(c).Size(ui.Fill, ui.Px(48)).Bg(ui.Hex(0x1E293B)).Radius(6)
						})
					}
				})
		})
	})
	if err != nil {
		t.Fatalf("NewTestView: %v", err)
	}
	defer tv.Close()

	tv.StepFrame(0)
	if rootBuilds != 1 {
		t.Fatalf("expected 1 initial build, got %d", rootBuilds)
	}
	_, _, f0 := tv.Readback()

	for i := range 12 {
		tv.SendEvent(input.SurfaceEvent{
			Kind: input.PointerScroll, X: 300, Y: 300, DY: 48,
			Precise: true, ScrollPhase: input.ScrollPhaseChanged,
			Timestamp: time.Duration(i+1) * 8 * time.Millisecond,
		})
		tv.StepFrame(8 * time.Millisecond)
	}
	if rootBuilds != 1 {
		t.Fatalf("scroll choreography triggered rebuilds: %d", rootBuilds)
	}
	_, _, f1 := tv.Readback()
	if bytes.Equal(f0, f1) {
		t.Fatal("expected scroll choreography Expr DAG to update pixels")
	}

	// Unmount & remount header to exercise expr cleanup paths cleanly.
	showHeader.Set(false)
	tv.StepFrame(8 * time.Millisecond)
	showHeader.Set(true)
	tv.StepFrame(8 * time.Millisecond)
}

func TestTextModeSwitchingDetachesSources(t *testing.T) {
	t.Parallel()
	st := ui.NewState("from state")
	mode := ui.NewState(0)

	tv, err := workloadNewView("software", probe.NewRecorder(true), func(c *ui.Ctx) {
		m := mode.Get(c)
		ui.Key(c, "leaf", func() {
			if m == 0 {
				ui.TextState(c, st, text.Style{Size: 14}).Fg(ui.Hex(0xF8FAFC))
			} else {
				ui.Text(c, "literal text", text.Style{Size: 14}).Fg(ui.Hex(0xF8FAFC))
			}
		})
	})
	if err != nil {
		t.Fatalf("NewTestView: %v", err)
	}
	defer tv.Close()

	tv.StepFrame(0)
	_, _, b0 := tv.Readback()

	mode.Set(1)
	tv.StepFrame(8 * time.Millisecond)
	_, _, b1 := tv.Readback()
	if bytes.Equal(b0, b1) {
		t.Fatal("expected switching TextState -> Text literal to change pixels")
	}

	// Mutating detached state must not panic or overwrite literal leaf.
	st.Set("mutated detached")
	tv.StepFrame(8 * time.Millisecond)
	_, _, b1After := tv.Readback()
	if !bytes.Equal(b1, b1After) {
		t.Fatal("detached State modified literal Text leaf")
	}
}
