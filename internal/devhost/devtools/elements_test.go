package devtools

import (
	"testing"
	"time"

	"github.com/ekesti/etch/gfx/geom"
	"github.com/ekesti/etch/internal/rt"
	"github.com/ekesti/etch/internal/rt/probe/ctl"
	"github.com/ekesti/etch/internal/uibridge"
	"github.com/ekesti/etch/ui"
)

func renderTestViewPass(t *testing.T, v *ui.View, label string) {
	t.Helper()
	uibridge.RebuildFrame(v)
	if _, err := uibridge.StepFrame(v, 16*time.Millisecond, 16*time.Millisecond); err != nil {
		t.Fatalf("%s: StepFrame: %v", label, err)
	}
	audit := uibridge.AuditLayout(v)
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

	view := uibridge.NewHeadlessView(sr, 960, 640, 1, func(c *ui.Ctx) {
		RenderView(c, st)
	}, ui.ViewOptions{}).(*ui.View)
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

func TestElementsTreeViewSelectionExpandAndReveal(t *testing.T) {
	nodes := []ui.DevNodeInfo{
		{ID: 1, Kind: "Col", Bounds: geom.RectF{W: 900, H: 600}, Visible: true, FlexDir: "col"},
		{ID: 2, Parent: 1, Kind: "Row", Bounds: geom.RectF{W: 900, H: 80}, Visible: true},
		{ID: 3, Parent: 2, Kind: "Box", Bounds: geom.RectF{W: 100, H: 40}, Visible: true},
		{ID: 4, Parent: 3, Kind: "Text", Text: "NestedLeaf", TestID: "nested-leaf", Bounds: geom.RectF{W: 80, H: 20}, Visible: true},
	}
	for i := 5; i <= 40; i++ {
		nodes = append(nodes, ui.DevNodeInfo{
			ID: ui.NodeID(i), Parent: 1, Kind: "Box", Bounds: geom.RectF{W: 100, H: 20}, Visible: true,
		})
	}
	nodes = append(nodes, ui.DevNodeInfo{
		ID: 41, Parent: 40, Kind: "Text", Text: "DeepTarget", TestID: "deep-leaf", Bounds: geom.RectF{W: 80, H: 20}, Visible: true,
	})

	cli := &mockDevClient{
		caps: ctl.Capabilities{LiveHost: true, AttachedPanel: true},
		resp: map[string]any{
			"tree":                   nodes,
			ctl.CmdAudit + " layout": ctl.AuditLayoutResult{NodeCount: len(nodes), Issues: []ctl.LayoutIssue{{NodeID: 3, Kind: "clip"}}},
		},
	}

	st := NewStore(cli)
	if err := st.RefreshForTabSync(TabElements); err != nil {
		t.Fatalf("RefreshForTabSync: %v", err)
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

	renderTestViewPass(t, view, "initial-tree")

	// Default 2 levels expanded: 1 -> 2 -> 3 should be mounted, 4 (depth 3) collapsed until selected.
	st.SelectNode(41)
	renderTestViewPass(t, view, "reveal-deep-node")

	if got := st.SelectedNodeID.Peek(); got != 41 {
		t.Fatalf("SelectedNodeID = %d, want 41", got)
	}
	// Node 41's ancestor (40) should now be expanded and breadcrumb visible.
	st.SelectNode(3)
	renderTestViewPass(t, view, "select-node-3")
	if got := st.SelectedNodeID.Peek(); got != 3 {
		t.Fatalf("SelectedNodeID = %d, want 3", got)
	}
}
