package rt

import (
	"testing"
	"time"

	"github.com/ekesti/etch/gfx/geom"
	"github.com/ekesti/etch/gfx/scene"
	"github.com/ekesti/etch/internal/gpu/software"
	"github.com/ekesti/etch/rt/hit"
	"github.com/ekesti/etch/rt/motion"
	"github.com/ekesti/etch/rt/probe"
	"github.com/ekesti/etch/rt/probe/ctl"
	"github.com/ekesti/etch/sys/input"
)

func TestSurfaceDevBundlesAndZeroAllocWhenProbeDisabled(t *testing.T) {
	rec := probe.Default()
	prevMask := rec.Mask()
	rec.SetMask(probe.MaskOff)
	defer rec.SetMask(prevMask)

	sr := software.NewRenderer(320, 200, 1)
	defer sr.Destroy()
	surf := NewSurface(sr, 320, 200, 1)
	defer surf.DetachDev()

	ch := surf.CreateChannel(ChanSpring, 0)
	snap := &FrameSnapshot{}
	enc := NewEncoder()
	enc.Begin(snap, 1, 320, 200, 1, [4]float32{0.05, 0.05, 0.05, 1}, true)
	r := geom.RectF{X: 20, Y: 20, W: 120, H: 60}
	item := enc.FillRect(r, [4]float32{}, [4]float32{0.2, 0.6, 0.9, 1}, 0, scene.KindRect, 0)
	enc.AddHit(hit.Region{NodeID: 42, Gen: 1, Bounds: r, Flags: hit.FlagHoverable | hit.FlagPressable, Cursor: input.CursorPointer})
	enc.BindChannel(ChannelBind{
		TargetKind: TargetParamColor,
		EventMask:  EventHover,
		Channel:    ch,
		ItemSlot:   item.Slot,
		FromColor:  [4]float32{0.2, 0.6, 0.9, 1},
		ToColor:    [4]float32{0.9, 0.6, 0.2, 1},
	})
	snap.DevItemToNode = append(snap.DevItemToNode, 42)
	b := surf.AcquireCommit()
	CommitFromSnapshot(b, snap, 1)
	surf.PublishCommit(b)
	if rendered, err := surf.StepFrame(16*time.Millisecond, 16*time.Millisecond); !rendered || err != nil {
		t.Fatalf("StepFrame failed: rendered=%v err=%v", rendered, err)
	}

	// Verify 0 allocs/op on idle StepFrame and HandleEvent when probe is disabled.
	allocStep := testing.AllocsPerRun(50, func() {
		_, _ = surf.StepFrame(16*time.Millisecond, 32*time.Millisecond)
	})
	if allocStep != 0 {
		t.Fatalf("disabled-probe idle StepFrame allocs = %v, want 0", allocStep)
	}
	ev := input.SurfaceEvent{Kind: input.PointerMove, X: 40, Y: 40, Timestamp: 40 * time.Millisecond}
	allocEvt := testing.AllocsPerRun(50, func() {
		_ = surf.HandleEvent(ev, 40*time.Millisecond)
	})
	if allocEvt != 0 {
		t.Fatalf("disabled-probe HandleEvent allocs = %v, want 0", allocEvt)
	}

	// Enable probe, trigger motion, and verify DevL1Bundle, DevXrayBundle, and DevExplainPixel.
	rec.SetMask(probe.MaskAll)
	surf.AnimateChannel(ch, 1, AnimSpec{Kind: ChanSpring, Spring: motion.SpringSpec{Stiffness: 300, Damping: 30}})
	if rendered, err := surf.StepFrame(16*time.Millisecond, 48*time.Millisecond); !rendered || err != nil {
		t.Fatalf("StepFrame with probe enabled failed: rendered=%v err=%v", rendered, err)
	}
	_ = surf.HandleEvent(ev, 64*time.Millisecond)

	l1 := surf.DevL1Bundle()
	if l1.Surface.Viewport[0] != 320 || l1.Surface.Viewport[1] != 200 || !l1.Probe.Enabled {
		t.Fatalf("unexpected L1Bundle surface/probe: %+v", l1)
	}
	if len(l1.Channels) == 0 || l1.SceneStore == nil || l1.SceneStore.Segments == 0 {
		t.Fatalf("expected channels and SceneStore stats in L1Bundle: %+v", l1)
	}
	if l1.Hit.RegionCount != 1 {
		t.Fatalf("expected Hit.RegionCount=1, got %d", l1.Hit.RegionCount)
	}

	xb := surf.DevXrayBundle()
	if xb.Backend != "software" || len(xb.Passes) == 0 || xb.Telemetry.ItemCount == 0 {
		t.Fatalf("unexpected XrayBundle: %+v", xb)
	}

	px := surf.DevExplainPixel(40, 40)
	if len(px.Primitives) == 0 || px.Primitives[0].NodeID != 42 || px.RGBA[3] == 0 {
		t.Fatalf("unexpected ExplainPixel at (40,40): %+v", px)
	}

	// Verify live ctl server round-trip.
	t.Setenv("ETCH_PROBE_ADDR", "127.0.0.1:0")
	srv, err := ctl.StartEnv(rec)
	if err != nil || srv == nil {
		t.Fatalf("ctl.StartEnv: srv=%v err=%v", srv, err)
	}
	defer func() { _ = ctl.CloseActive() }()
	surf.AttachDevControl()
	cl, err := ctl.Dial(srv.Addr())
	if err != nil {
		t.Fatalf("ctl.Dial: %v", err)
	}
	defer func() { _ = cl.Close() }()

	var gotL1 ctl.L1Bundle
	if err := cl.DoJSON(ctl.CmdL1, &gotL1); err != nil {
		t.Fatalf("ctl l1: %v", err)
	}
	if gotL1.SceneStore == nil || gotL1.SceneStore.Segments == 0 {
		t.Fatalf("ctl l1 missing SceneStore stats: %+v", gotL1)
	}
	var gotXray ctl.XrayBundle
	if err := cl.DoJSON(ctl.CmdXray, &gotXray); err != nil {
		t.Fatalf("ctl xray: %v", err)
	}
	if gotXray.Backend != "software" || len(gotXray.Passes) == 0 {
		t.Fatalf("ctl xray missing backend/passes: %+v", gotXray)
	}
	var gotPx ctl.ExplainPixelResult
	if err := cl.DoJSON("pixel 40 40", &gotPx); err != nil {
		t.Fatalf("ctl pixel: %v", err)
	}
	if len(gotPx.Primitives) == 0 || gotPx.Primitives[0].NodeID != 42 {
		t.Fatalf("ctl pixel missing hit: %+v", gotPx)
	}
}
