package devtools

import (
	"testing"
	"time"

	"github.com/ekesti/etch/gfx/geom"
	"github.com/ekesti/etch/rt"
	"github.com/ekesti/etch/rt/probe/ctl"
	"github.com/ekesti/etch/ui"
)

func renderTestViewPass(t *testing.T, v *ui.View, label string) {
	t.Helper()
	v.RebuildFrame()
	if _, err := v.StepFrame(16*time.Millisecond, 16*time.Millisecond); err != nil {
		t.Fatalf("%s: StepFrame: %v", label, err)
	}
	audit := v.Dev().AuditLayout()
	if len(audit.Issues) > 0 {
		t.Fatalf("%s: unexpected layout audit issues: %+v", label, audit.Issues)
	}
}

func TestElementsWorkbenchAndLensesRenderCleanly(t *testing.T) {
	cli := &mockDevClient{
		caps: ctl.Capabilities{LiveHost: true, AttachedPanel: true, FrameCapture: true},
		resp: map[string]any{
			"tree": []ui.DevNodeInfo{
				{ID: 1, Kind: "Col", Bounds: geom.RectF{W: 900, H: 600}, Visible: true},
				{ID: 2, Parent: 1, Kind: "Scope", ScopeID: 3, SegmentID: 12, Bounds: geom.RectF{W: 900, H: 80}, Visible: true, Callsite: "app.go:42"},
				{ID: 3, Parent: 2, Kind: "Text", Text: "Welcome", TestID: "welcome-txt", Bounds: geom.RectF{X: 16, Y: 16, W: 120, H: 24}, Opacity: 1, Visible: true, HasBg: true, BgHex: "#1b1b19"},
			},
			ctl.CmdXray + " dump": ctl.FrameCaptureDump{
				Summary: ctl.FrameCaptureSummary{CaptureID: 4, ItemCount: 1, SpanCount: 1},
				Spans:   []ctl.FrameCaptureSpan{{Index: 0, FirstItem: 0, ItemCount: 1}},
				Items:   []ctl.FrameCaptureItem{{Index: 0, Kind: "glyph_run", NodeID: 3, Bounds: ctl.Rect{X: 16, Y: 16, W: 120, H: 24}}},
			},
			ctl.CmdAudit + " layout": ctl.AuditLayoutResult{NodeCount: 3},
		},
	}

	st := NewStore(cli)
	if err := st.RefreshForTabSync(TabElements); err != nil {
		t.Fatalf("RefreshForTabSync: %v", err)
	}
	st.SelectNode(3)

	sr, err := rt.NewOffscreenRenderer("software", 960, 640, 1)
	if err != nil {
		t.Fatalf("NewOffscreenRenderer: %v", err)
	}
	defer sr.Destroy()

	view := ui.NewHeadlessView(sr, 960, 640, 1, func(c *ui.Ctx) {
		RenderView(c, st)
	}, ui.ViewOptions{})
	defer view.Detach()

	renderTestViewPass(t, view, "elements-l2-styles")

	st.ActiveLens.Set(LensL1)
	renderTestViewPass(t, view, "elements-l1-segs")

	st.ActiveLens.Set(LensL0)
	_ = st.RefreshForTabSync(TabElements)
	renderTestViewPass(t, view, "elements-l0-scene")

	st.TreeFilter.Set("welcome")
	st.ActiveLens.Set(LensL2)
	renderTestViewPass(t, view, "elements-filtered")
}
