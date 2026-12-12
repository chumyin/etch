package devtools

import (
	"testing"

	"github.com/ekesti/etch/internal/rt"
	"github.com/ekesti/etch/internal/rt/probe/ctl"
	"github.com/ekesti/etch/internal/uibridge"
	"github.com/ekesti/etch/ui"
)

func TestL1TabRenderCleanly(t *testing.T) {
	cli := &mockDevClient{
		caps: ctl.Capabilities{LiveHost: true},
		resp: map[string]any{
			ctl.CmdL1: ctl.L1Bundle{
				Surface: ctl.L1SurfaceInfo{
					FrameSeq:       42,
					Viewport:       [2]int{1920, 1280},
					DIPViewport:    ctl.Rect{W: 960, H: 640},
					Scale:          2,
					Visible:        true,
					Focused:        true,
					ResidencyTier:  "active",
					LastWakeReason: "motion",
					DirtyBits:      []string{"render", "emit"},
					ActiveTimers:   []ctl.L1TimerInfo{{ID: 1, Name: "blink", RepeatMS: 500, NextFireMS: 120}},
				},
				Pacer: ctl.L1PacerInfo{TargetHz: 120, P95NS: 2_100_000, SafetyMarginNS: 900_000, MotionActive: true, Frames: 42},
				Channels: []ctl.L1MotionTrack{
					{Kind: "spring", Slot: 2, Gen: 1, Active: true, Value: 0.75, Target: 1.0, Velocity: 2.4},
					{Kind: "scroll", Slot: 5, Gen: 1, Active: false, Value: 120, Target: 120, Dragging: true},
				},
				Hit: ctl.L1HitInfo{
					RegionCount:   18,
					Hovered:       7,
					HasPointerPos: true,
					PointerX:      140,
					PointerY:      210,
					RecentInput:   []ctl.InputEventRecord{{Seq: 9, Kind: "pointer_move", Outcome: "handled", TargetNodeID: 7, TargetTestID: "nav-btn"}},
				},
				Probe: ctl.L1ProbeInfo{
					Enabled:     true,
					TotalFrames: 42,
					Wakeups:     18,
					TotalP50NS:  1_200_000,
					TotalP95NS:  2_100_000,
					WakeMotion:  10,
					Attributions: []ctl.L1ScopeAttribution{{Frame: 42, ScopeID: 3, Reason: "state"}},
				},
				SceneStore: &ctl.SceneStoreStats{Segments: 14, OrderLen: 14, StoreVersion: 42, DirtyItemRange: 1},
				Telemetry: &ctl.LavenderTelemetry{
					ItemCount:         64,
					ParamCount:        12,
					TransformCount:    4,
					ClipCount:         2,
					GlyphRunCount:     18,
					ActiveChannels:    1,
					ActiveHoverLeases: 3,
					BufferAgeHits:     39,
					MemorylessDepth:   1,
					ScratchRTBytes:    131072,
					SnapshotBuildNS:   450000,
				},
			},
			ctl.CmdXray: ctl.XrayBundle{
				Backend: "metal",
				Passes: []ctl.RDGPassSummary{
					{Index: 0, Kind: "main_render", SpanStart: 0, SpanCount: 1, TargetW: 1920, TargetH: 1280, Memoryless: true},
				},
			},
		},
	}

	st := NewStore(cli)
	st.ActiveTab.Set(TabL1)
	if err := st.RefreshForTabSync(TabL1); err != nil {
		t.Fatalf("RefreshForTabSync(TabL1): %v", err)
	}

	sr, err := rt.NewOffscreenRenderer("software", 960, 640, 1)
	if err != nil {
		t.Fatalf("NewOffscreenRenderer: %v", err)
	}
	defer sr.Destroy()

	view := uibridge.NewHeadlessView(sr, 960, 640, 1, func(c *ui.Ctx) {
		RenderView(c, st)
	}, ui.ViewOptions{}).(*ui.View)
	defer view.Detach()

	renderTestViewPass(t, view, "tab-l1")
}
