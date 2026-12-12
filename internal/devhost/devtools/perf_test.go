package devtools

import (
	"testing"

	"github.com/ekesti/etch/internal/rt"
	"github.com/ekesti/etch/internal/rt/probe"
	"github.com/ekesti/etch/internal/rt/probe/ctl"
	"github.com/ekesti/etch/internal/uibridge"
	"github.com/ekesti/etch/ui"
)

func TestPerfTimelineScrubberJankRenderCleanly(t *testing.T) {
	cli := &mockDevClient{
		caps: ctl.Capabilities{LiveHost: true, FrameCapture: true},
		resp: map[string]any{
			"frames --limit=240": []probe.FrameRecord{
				{Seq: 1, Frame: 1, Total: 4_200_000, ItemCount: 16, Draws: 2},
				{Seq: 2, Frame: 2, Total: 19_500_000, ItemCount: 20, Draws: 3},
			},
			ctl.CmdJank + " bundle --limit=64": ctl.JankBundleResult{
				ThresholdMS: 16.6,
				Frames: []ctl.JankFrameEntry{
					{
						Seq:       2,
						TotalNS:   19_500_000,
						BuildNS:   6_000_000,
						LayoutNS:  8_000_000,
						RenderNS:  5_500_000,
						Cause:     "layout spike",
						CaptureID: 1,
						Host:      &ctl.HostFrameTiming{FrameSeq: 2, HostDecodeNS: 200_000, HostRenderAppNS: 1_800_000, HostDraws: 3},
					},
				},
			},
			ctl.CmdCapture + " list": []ctl.FrameCaptureSummary{
				{CaptureID: 1, FrameSeq: 2, ItemCount: 20, SpanCount: 1},
			},
			ctl.CmdXray + " dump": ctl.FrameCaptureDump{
				Summary: ctl.FrameCaptureSummary{CaptureID: 1, ItemCount: 20, SpanCount: 1},
				Spans:   []ctl.FrameCaptureSpan{{Index: 0, FirstItem: 0, ItemCount: 20, DepthBiasPassA: true}},
				Items:   []ctl.FrameCaptureItem{{Index: 0, Kind: "rect", NodeID: 5, Bounds: ctl.Rect{W: 100, H: 40}}},
			},
		},
	}

	st := NewStore(cli)
	st.ActiveTab.Set(TabPerf)
	if err := st.RefreshForTabSync(TabPerf); err != nil {
		t.Fatalf("RefreshForTabSync(TabPerf): %v", err)
	}
	st.SelectedPerfFrame.Set(1)

	sr, err := rt.NewOffscreenRenderer("software", 960, 640, 1)
	if err != nil {
		t.Fatalf("NewOffscreenRenderer: %v", err)
	}
	defer sr.Destroy()

	view := uibridge.NewHeadlessView(sr, 960, 640, 1, func(c *ui.Ctx) {
		RenderView(c, st)
	}, ui.ViewOptions{}).(*ui.View)
	defer view.Detach()

	for _, sub := range []string{"timeline", "scrubber", "jank"} {
		st.PerfSubView.Set(sub)
		renderTestViewPass(t, view, "perf-"+sub)
	}

	st.SetScrubLimit(1, 1)
	foundScrub := false
	for _, cmd := range cli.cmds {
		if cmd == "capture scrub 1 1 1" {
			foundScrub = true
			break
		}
	}
	if !foundScrub {
		t.Fatalf("expected capture scrub command, got cmds=%v", cli.cmds)
	}
}
