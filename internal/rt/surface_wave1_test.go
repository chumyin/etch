package rt

import (
	"testing"
	"time"

	"github.com/ekesti/etch/gfx/geom"
	"github.com/ekesti/etch/internal/gfx/scene"
	"github.com/ekesti/etch/internal/rt/hit"
	"github.com/ekesti/etch/motion"
	"github.com/ekesti/etch/internal/os/input"
)

func TestSurfaceFocusBlurHoverRefreshAndScrollRouting(t *testing.T) {
	surf := NewSurface(nil, 400, 300, 1)
	var events []Event
	surf.SetEventSink(func(ev Event) { events = append(events, ev) })

	chX := surf.CreateChannel(ChanScroll, 0)
	chInnerY := surf.CreateChannel(ChanScroll, 0)
	chOuterY := surf.CreateChannel(ChanScroll, 100)
	surf.ConfigureScroll(chX, motion.ScrollSpec{MaxOffset: 300, ViewportSize: 400})
	surf.ConfigureScroll(chInnerY, motion.ScrollSpec{MaxOffset: 200, ViewportSize: 150})
	surf.ConfigureScroll(chOuterY, motion.ScrollSpec{MaxOffset: 500, ViewportSize: 300})

	testCommitSurface(surf, 1, 1, 400, 300, 1, [4]float32{0, 0, 0, 1}, true, func(enc *Encoder) {
		enc.AddHit(hit.Region{NodeID: 1, Gen: 1, Bounds: geom.RectF{W: 400, H: 300}, Flags: hit.FlagScrollable, ScrollChX: uint32(chX), ScrollChY: uint32(chOuterY)})
		enc.AddHit(hit.Region{NodeID: 2, Gen: 1, Bounds: geom.RectF{W: 200, H: 150}, Flags: hit.FlagScrollable | hit.FlagHoverable, Cursor: input.CursorPointer, ScrollChY: uint32(chInnerY), HasHandler: true})
		slot := enc.FillRect(geom.RectF{W: 200, H: 150}, [4]float32{}, [4]float32{0.2, 0.2, 0.2, 1}, 0, scene.KindRect, scene.BucketUnified)
		enc.BindChannel(ChannelBind{
			TargetKind: TargetParamColor, EventMask: EventHover, NodeID: 2, NodeGen: 1,
			ItemSlot: slot.Slot, FromColor: [4]float32{0.2, 0.2, 0.2, 1}, ToColor: [4]float32{0.8, 0.2, 0.2, 1},
		})
	})
	surf.StepFrame(16*time.Millisecond, 16*time.Millisecond)

	// Hover node 2 -> sets cursor + hover lease.
	surf.HandleEvent(input.SurfaceEvent{Kind: input.PointerMove, X: 50, Y: 50}, 32*time.Millisecond)
	if surf.Cursor() != input.CursorPointer {
		t.Fatalf("cursor = %v, want CursorPointer", surf.Cursor())
	}

	// E1: SurfaceBlur returns OutcomeHandled, clears cursor & hover leases, forwards to L2.
	events = events[:0]
	if out := surf.HandleEvent(input.SurfaceEvent{Kind: input.SurfaceBlur}, 48*time.Millisecond); out != input.OutcomeHandled {
		t.Fatalf("SurfaceBlur outcome = %v, want OutcomeHandled", out)
	}
	if surf.Cursor() != input.CursorDefault {
		t.Fatalf("cursor after blur = %v, want CursorDefault", surf.Cursor())
	}
	if len(events) != 1 || events[0].Input.Kind != input.SurfaceBlur {
		t.Fatalf("expected SurfaceBlur forwarded to L2, got %+v", events)
	}

	// E1: SurfaceFocus returns OutcomeHandled and forwards to L2.
	events = events[:0]
	if out := surf.HandleEvent(input.SurfaceEvent{Kind: input.SurfaceFocus}, 64*time.Millisecond); out != input.OutcomeHandled {
		t.Fatalf("SurfaceFocus outcome = %v, want OutcomeHandled", out)
	}
	if len(events) != 1 || events[0].Input.Kind != input.SurfaceFocus {
		t.Fatalf("expected SurfaceFocus forwarded to L2, got %+v", events)
	}

	// E6/E7: Shift+wheel scrolls horizontal channel chX.
	surf.HandleEvent(input.SurfaceEvent{Kind: input.PointerScroll, X: 50, Y: 50, DY: 35, Mods: input.ModShift, Precise: true, ScrollPhase: input.ScrollPhaseChanged}, 80*time.Millisecond)
	if vx, _ := surf.ChannelBank().Value(chX); vx <= 0 {
		t.Fatalf("Shift+wheel expected chX > 0, got %v", vx)
	}
	surf.HandleEvent(input.SurfaceEvent{Kind: input.PointerScroll, X: 50, Y: 50, ScrollPhase: input.ScrollPhaseEnded}, 96*time.Millisecond)

	// E6/E7: Nested scroll chaining: chInnerY is at 0, scrolling up (DY=-25) chains to chOuterY (at 100).
	surf.HandleEvent(input.SurfaceEvent{Kind: input.PointerScroll, X: 50, Y: 50, DY: -25, Precise: true, ScrollPhase: input.ScrollPhaseBegan}, 112*time.Millisecond)
	if vyOuter, _ := surf.ChannelBank().Value(chOuterY); vyOuter >= 100 {
		t.Fatalf("expected chained scroll to decrease chOuterY from 100, got %v", vyOuter)
	}
	surf.HandleEvent(input.SurfaceEvent{Kind: input.PointerScroll, X: 50, Y: 50, ScrollPhase: input.ScrollPhaseEnded}, 128*time.Millisecond)

	// E5: Hover node 2, then commit scene with node 2 removed -> StepFrame emits EventKindHoverRefresh!
	surf.HandleEvent(input.SurfaceEvent{Kind: input.PointerMove, X: 50, Y: 50}, 144*time.Millisecond)
	events = events[:0]
	testCommitSurface(surf, 1, 2, 400, 300, 1, [4]float32{0, 0, 0, 1}, true, func(enc *Encoder) {
		enc.AddHit(hit.Region{NodeID: 3, Gen: 1, Bounds: geom.RectF{W: 400, H: 300}, Flags: hit.FlagHoverable, HasHandler: true})
	})
	surf.StepFrame(16*time.Millisecond, 160*time.Millisecond)
	foundRefresh := false
	for _, e := range events {
		if e.Kind == EventKindHoverRefresh && e.NodeID == 3 {
			foundRefresh = true
		}
	}
	if !foundRefresh {
		t.Fatalf("expected EventKindHoverRefresh for node 3 on layout change, got %+v", events)
	}

	// E9: PointerLookUp hitting a region with HasHandler=false returns OutcomeIgnored.
	testCommitSurface(surf, 1, 3, 400, 300, 1, [4]float32{0, 0, 0, 1}, true, func(enc *Encoder) {
		enc.AddHit(hit.Region{NodeID: 4, Gen: 1, Bounds: geom.RectF{W: 400, H: 300}, Flags: hit.FlagHoverable, HasHandler: false})
	})
	surf.StepFrame(16*time.Millisecond, 176*time.Millisecond)
	if out := surf.HandleEvent(input.SurfaceEvent{Kind: input.PointerLookUp, X: 50, Y: 50}, 192*time.Millisecond); out != input.OutcomeIgnored {
		t.Fatalf("PointerLookUp without handler = %v, want OutcomeIgnored", out)
	}
}
