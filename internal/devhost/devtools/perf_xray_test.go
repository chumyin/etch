package devtools

import (
	"testing"

	"github.com/ekesti/etch/internal/rt"
	"github.com/ekesti/etch/internal/rt/probe"
	"github.com/ekesti/etch/internal/rt/probe/ctl"
	"github.com/ekesti/etch/internal/uibridge"
	"github.com/ekesti/etch/ui"
)

func TestPerfXrayPixelTasksAtlasRenderCleanly(t *testing.T) {
	cli := &mockDevClient{
		caps: ctl.Capabilities{LiveHost: true, ExplainPixel: true, FrameCapture: true},
		resp: map[string]any{
			ctl.CmdXray: ctl.XrayBundle{
				Backend:   "metal",
				CullMode:  "gpu",
				RDGMode:   "tbdr_memoryless",
				DirtyArea: 0.12,
				Passes: []ctl.RDGPassSummary{
					{Index: 0, Kind: "gpu_cull", SpanStart: 0, SpanCount: 1},
					{Index: 1, Kind: "main_render", SpanStart: 0, SpanCount: 1, TargetW: 1920, TargetH: 1280, Memoryless: true},
				},
				SceneStore: &ctl.SceneStoreStats{Segments: 12, OrderLen: 12, StoreVersion: 30},
				Telemetry: ctl.LavenderTelemetry{
					ItemCount:      48,
					ParamCount:     8,
					TransformCount: 4,
					ClipCount:      2,
					GlyphRunCount:  12,
					ScratchRTBytes: 65536,
					BufferAgeHits:  28,
				},
				RecentScopes: []ctl.ScopeAttributionOut{{Seq: 30, ScopeID: 4, Reason: probe.ReasonStateMutation, Label: "Header"}},
				RecentInputs: []ctl.InputEventRecord{{Seq: 5, Kind: "click", Outcome: "handled", TargetNodeID: 3}},
			},
			ctl.CmdPixel + " 40.0 20.0": ctl.ExplainPixelResult{
				X:           40,
				Y:           20,
				RGBA:        [4]uint8{27, 27, 25, 255},
				Hex:         "#1b1b19ff",
				L2HitIDs:    []uint64{3},
				L2TopTestID: "hero-btn",
				Primitives: []ctl.PixelPrimHit{
					{Index: 0, Kind: "rect", NodeID: 3, Transform: 0, Opacity: 1, Bounds: ctl.Rect{X: 10, Y: 10, W: 100, H: 40}},
				},
			},
			ctl.CmdTasks: ctl.TasksResult{
				ActiveCount:  1,
				TotalStarted: 3,
				Active: []ctl.TaskInfo{
					{ID: 1, ScopeID: 4, NodeID: 3, Key: "fetchOrders", Status: "running", AgeMS: 145.2, Callsite: "orders.go:28"},
				},
				History: []ctl.TaskInfo{
					{ID: 2, ScopeID: 2, Key: "boot", Status: "completed", DurationMS: 12.4},
				},
			},
		},
	}

	st := NewStore(cli)
	st.ActiveTab.Set(TabPerf)
	_ = st.RefreshForTabSync(TabPerf)
	st.InspectPixelAt(40, 20)
	st.RefreshMask(RefreshMaskTasks)

	sr, err := rt.NewOffscreenRenderer("software", 960, 640, 1)
	if err != nil {
		t.Fatalf("NewOffscreenRenderer: %v", err)
	}
	defer sr.Destroy()

	view := uibridge.NewHeadlessView(sr, 960, 640, 1, func(c *ui.Ctx) {
		RenderView(c, st)
	}, ui.ViewOptions{}).(*ui.View)
	defer view.Detach()

	for _, sub := range []string{"xray", "pixel", "tasks", "atlas"} {
		st.PerfSubView.Set(sub)
		renderTestViewPass(t, view, "perf-"+sub)
	}
}
