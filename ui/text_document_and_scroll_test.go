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

func TestTextDocumentLazy1MEdit(t *testing.T) {
	t.Parallel()
	seed := editorLongDocSeed(1024 * 1024)
	src := ui.NewTextSource(seed)
	scrollSt := ui.NewScrollState()
	rootBuilds := 0

	tv, err := workloadNewView("software", probe.NewRecorder(true), func(c *ui.Ctx) {
		rootBuilds++
		ui.Col(c).Size(ui.Fill, ui.Fill).Bg(ui.Hex(0x0A0F1C)).Body(func() {
			ui.Col(c.KeyStr("docScroll")).Size(ui.Fill, ui.Fill).Clip(ui.ClipRect).
				ScrollState(scrollSt, ui.ScrollOpts{Axes: ui.ScrollVertical}).
				Pad(ui.Edge{Left: 24, Right: 24, Top: 16, Bottom: 16}).
				Body(func() {
					ui.TextDocument(c, src, text.Style{Size: 15, LineHeight: 1.45}).Fg(ui.Hex(0xF8FAFC))
				})
		})
	})
	if err != nil {
		t.Fatalf("NewTestView: %v", err)
	}
	defer tv.Close()

	tv.StepFrame(0)
	if rootBuilds != 1 {
		t.Fatalf("expected 1 build on cold open, got %d", rootBuilds)
	}
	w, h, before := tv.Readback()
	workloadAssertNonBlank(t, "textdoc-cold", w, h, before)

	if _, contentH := scrollSt.ContentSize(); contentH < 100000 {
		t.Fatalf("expected large virtual document height from Fenwick index, got %v", contentH)
	}

	// Edit first visible paragraph in place and wake leaf with Touch.
	src.Edit(0, 6, "EDITED")
	src.Touch()
	tv.StepFrame(8 * time.Millisecond)

	if rootBuilds != 1 {
		t.Fatalf("TextDocument Touch triggered scope rebuilds: %d", rootBuilds)
	}
	_, _, after := tv.Readback()
	if bytes.Equal(before, after) {
		t.Fatal("expected TextDocument in-place edit + Touch to update rendered pixels")
	}
}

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
			smooth := ui.Smoothstep(c, 0, 1, prog)
			accent := ui.Mix(c, ui.Hex(0x38BDF8), ui.Hex(0xF43F5E), prog)

			if showHeader.Get(c) {
				ui.Col(c.KeyStr("hdr")).Size(ui.Px(600), ui.Px(64)).Pos(40, 12).
					TransformOrigin(0, 0).
					ScaleXY(smooth.Remap(c, 0, 1, 0.5, 1.0), ui.F(1)).
					Translate(prog.Mul(c, 40).Add(c, 4), ui.F(0)).
					Opacity(prog.Remap(c, 0, 1, 0.7, 1.0).Clamp(c, 0.7, 1.0)).
					Bg(accent).Radius(8).
					Body(func() {
						ui.Text(c, "Expr Header", text.Style{Size: 13}).Fg(ui.Hex(0x0A0F1C))
					})
			}

			ui.Col(c.KeyStr("scroller")).Size(ui.Fill, ui.Fill).Clip(ui.ClipRect).
				ScrollState(scrollSt, ui.ScrollOpts{Axes: ui.ScrollVertical}).
				Pad(ui.Edge{Top: 96, Left: 40, Right: 40, Bottom: 40}).Gap(12).
				Body(func() {
					for i := range 60 {
						ui.Box(c.KeyInt(i)).Size(ui.Fill, ui.Px(48)).Bg(ui.Hex(0x1E293B)).Radius(6)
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
	src := ui.NewTextSource("from source")
	st := ui.NewState("from state")
	mode := ui.NewState(0)

	tv, err := workloadNewView("software", probe.NewRecorder(true), func(c *ui.Ctx) {
		m := mode.Get(c)
		switch m {
		case 0:
			ui.TextDocument(c.KeyStr("leaf"), src, text.Style{Size: 14}).Fg(ui.Hex(0xF8FAFC))
		case 1:
			ui.TextState(c.KeyStr("leaf"), st, text.Style{Size: 14}).Fg(ui.Hex(0xF8FAFC))
		default:
			ui.Text(c.KeyStr("leaf"), "literal text", text.Style{Size: 14}).Fg(ui.Hex(0xF8FAFC))
		}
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
		t.Fatal("expected switching TextDocument -> TextState to change pixels")
	}

	// Touching detached source must not panic or overwrite TextState.
	src.Edit(0, 4, "XXXX")
	src.Touch()
	tv.StepFrame(8 * time.Millisecond)
	_, _, b1After := tv.Readback()
	if !bytes.Equal(b1, b1After) {
		t.Fatal("detached TextSource modified TextState leaf")
	}

	mode.Set(2)
	tv.StepFrame(8 * time.Millisecond)
	_, _, b2 := tv.Readback()
	if bytes.Equal(b1, b2) {
		t.Fatal("expected switching TextState -> Text literal to change pixels")
	}
}

func TestTextDocumentNewlineGrowsHugContainer(t *testing.T) {
	t.Parallel()
	src := ui.NewTextSource(editorLongDocSeed(32 * 1024))
	scrollSt := ui.NewScrollState()
	rootBuilds := 0

	tv, err := workloadNewView("software", probe.NewRecorder(true), func(c *ui.Ctx) {
		rootBuilds++
		ui.Col(c).Size(ui.Fill, ui.Fill).Bg(ui.Hex(0x0A0F1C)).Body(func() {
			ui.Col(c.KeyStr("docScroll")).Size(ui.Fill, ui.Fill).Clip(ui.ClipRect).
				ScrollState(scrollSt, ui.ScrollOpts{Axes: ui.ScrollVertical}).
				Body(func() {
					ui.Box(c.KeyStr("hugCard")).Size(ui.Px(640), ui.Hug).
						Pad(ui.Edge{Left: 16, Right: 16, Top: 12, Bottom: 12}).
						Body(func() {
							ui.TextDocument(c, src, text.Style{Size: 15, LineHeight: 1.45}).Fg(ui.Hex(0xF8FAFC))
						})
				})
		})
	})
	if err != nil {
		t.Fatalf("NewTestView: %v", err)
	}
	defer tv.Close()

	tv.StepFrame(0)
	_, beforeH := scrollSt.ContentSize()
	if beforeH <= 0 {
		t.Fatalf("expected positive initial content height, got %v", beforeH)
	}

	b0Start, _ := src.ParagraphByteRange(0)
	src.Edit(b0Start, 0, "Inserted para 1\nInserted para 2\n")
	src.Touch()
	tv.StepFrame(8 * time.Millisecond)

	if rootBuilds != 1 {
		t.Fatalf("newline edit triggered scope rebuilds: %d", rootBuilds)
	}
	_, afterH := scrollSt.ContentSize()
	if afterH <= beforeH {
		t.Fatalf("expected Hug container height to grow on newline insert: before=%v after=%v", beforeH, afterH)
	}
}
