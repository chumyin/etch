package devtools

import (
	"encoding/json"
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/ekesti/etch/rt/probe"
	"github.com/ekesti/etch/rt/probe/ctl"
	"github.com/ekesti/etch/sys/input"
	"github.com/ekesti/etch/ui"
	"github.com/ekesti/etch/ui/uitest"
)

type xrayFakeClient struct {
	mu       sync.Mutex
	cmds     []string
	nodes    []ui.DevNodeInfo
	caps     ctl.Capabilities
	frames   []probe.FrameRecord
	jank     ctl.JankBundleResult
	captures []ctl.FrameCaptureSummary
	nextCap  ctl.FrameCaptureSummary
	pixel    ctl.ExplainPixelResult
}

func (f *xrayFakeClient) Command(line string) (ctl.Response, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.cmds = append(f.cmds, line)
	fields := strings.Fields(line)
	if len(fields) == 0 {
		return ctl.Response{OK: true}, nil
	}
	cmd := fields[0]
	marshal := func(v any) (ctl.Response, error) {
		b, _ := json.Marshal(v)
		return ctl.Response{OK: true, Data: b}, nil
	}
	switch cmd {
	case ctl.CmdCapabilities:
		return marshal(f.caps)
	case "tree":
		return marshal(f.nodes)
	case ctl.CmdAuditLayout:
		return marshal(ctl.AuditLayoutResult{NodeCount: len(f.nodes)})
	case ctl.CmdAuditIdle:
		return marshal(ctl.AuditIdleResult{Idle: true})
	case ctl.CmdNodeOverride:
		return marshal(ctl.NodeOverrideResult{})
	case ctl.CmdFrameCapture:
		if len(fields) > 1 && fields[1] == "list" {
			return marshal(f.captures)
		}
		if len(fields) > 1 && fields[1] == "now" && f.nextCap.CaptureID != 0 {
			f.captures = append(f.captures, f.nextCap)
			return marshal(f.nextCap)
		}
		if len(f.captures) > 0 {
			return marshal(f.captures[len(f.captures)-1])
		}
		return marshal(ctl.FrameCaptureSummary{})
	case ctl.CmdExplainPixel:
		return marshal(f.pixel)
	case ctl.CmdJankBundle:
		return marshal(f.jank)
	case ctl.CmdExplainInput:
		return marshal(ctl.ExplainInputResult{})
	case ctl.CmdVault:
		return marshal(map[string]any{"keys": []string{}})
	case ctl.CmdDevMount:
		return marshal(ctl.MountConfig{Mode: ctl.MountInWindow, Edge: "bottom", Open: true})
	case "frames":
		return marshal(f.frames)
	default:
		return ctl.Response{OK: true}, nil
	}
}

func (f *xrayFakeClient) DoJSON(line string, dst any) error {
	resp, err := f.Command(line)
	if err != nil || dst == nil || len(resp.Data) == 0 {
		return err
	}
	return json.Unmarshal(resp.Data, dst)
}

func (f *xrayFakeClient) Capabilities() (ctl.Capabilities, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.caps, nil
}

func makeSampleXRayClient() *xrayFakeClient {
	frames := make([]probe.FrameRecord, 140)
	for i := range frames {
		seq := uint64(i + 1)
		buildDur := 1500 * time.Microsecond
		layoutDur := 1200 * time.Microsecond
		commitDur := 800 * time.Microsecond
		compileDur := 600 * time.Microsecond
		gpuEncDur := 1100 * time.Microsecond
		gpuPresDur := 500 * time.Microsecond
		var flags probe.FrameFlags
		rootRebuild := false
		if i == 135 {
			buildDur = 11 * time.Millisecond
			layoutDur = 6 * time.Millisecond
			flags |= probe.FrameFlagJank
			rootRebuild = true
		}
		tot := buildDur + layoutDur + commitDur + compileDur + gpuEncDur + gpuPresDur
		var ph [probe.PhaseCount]time.Duration
		ph[probe.PhaseBuild] = buildDur
		ph[probe.PhaseLayout] = layoutDur
		ph[probe.PhaseCommit] = commitDur
		ph[probe.PhaseCompile] = compileDur
		ph[probe.PhaseGPUEncode] = gpuEncDur
		ph[probe.PhaseGPUPresent] = gpuPresDur
		frames[i] = probe.FrameRecord{
			Seq:         seq,
			Frame:       seq,
			Timestamp:   time.Duration(i+1) * 16 * time.Millisecond,
			FrameBudget: 16667 * time.Microsecond,
			Total:       tot,
			Phases:      ph,
			Flags:       flags,
			RootRebuild: rootRebuild,
			Draws:       4,
			Instances:   64,
		}
	}

	cap42 := ctl.FrameCaptureSummary{
		CaptureID:   42,
		TimestampNS: (136 * 16 * time.Millisecond).Nanoseconds(),
		Viewport:    [2]int{1280, 720},
		Scale:       2.0,
		PrimCount:   64,
		BatchCount:  4,
		LayerCount:  2,
		EarlyZPrims: 48,
		Layers: []ctl.LayerSummary{
			{ID: 0, Parent: 0, Opacity: 1.0, PrimCount: 40, Visible: true},
			{ID: 5, Parent: 0, Opacity: 0.92, Clip: "rounded", PrimCount: 24, Visible: true},
		},
		Batches: []ctl.BatchSummary{
			{Index: 0, Kind: "Rect", LayerID: 0, PrimCount: 20},
			{Index: 1, Kind: "Text", LayerID: 0, PrimCount: 20, BreakReason: "kind_change"},
			{Index: 2, Kind: "Rect", LayerID: 5, PrimCount: 16, BreakReason: "layer_change"},
			{Index: 3, Kind: "Mask", LayerID: 5, PrimCount: 8, BreakReason: "clip_change"},
		},
	}

	cap99 := ctl.FrameCaptureSummary{
		CaptureID:   99,
		TimestampNS: (141 * 16 * time.Millisecond).Nanoseconds(),
		Viewport:    [2]int{1280, 720},
		Scale:       2.0,
		PrimCount:   80,
		BatchCount:  3,
		LayerCount:  2,
		EarlyZPrims: 60,
		Layers: []ctl.LayerSummary{
			{ID: 0, Parent: 0, Opacity: 1.0, PrimCount: 50, Visible: true},
			{ID: 5, Parent: 0, Opacity: 1.0, Clip: "scissor", PrimCount: 30, Visible: true},
		},
		Batches: []ctl.BatchSummary{
			{Index: 0, Kind: "Rect", LayerID: 0, PrimCount: 35},
			{Index: 1, Kind: "Rect", LayerID: 5, PrimCount: 30, BreakReason: "layer_change"},
			{Index: 2, Kind: "Shadow", LayerID: 5, PrimCount: 15, BreakReason: "blend_change"},
		},
	}

	return &xrayFakeClient{
		caps: ctl.Capabilities{
			LiveHost:     true,
			FrameCapture: true,
			ExplainPixel: true,
		},
		nodes: []ui.DevNodeInfo{
			{ID: 1, Kind: "Col", TestID: "root", LayerID: 0},
			{ID: 2, Parent: 1, Kind: "Row", TestID: "header-bar", LayerID: 0},
			{ID: 4, Parent: 1, Kind: "Box", TestID: "sidebar", Label: "Sidebar Panel", LayerID: 5},
		},
		frames: frames,
		jank: ctl.JankBundleResult{
			ThresholdMS: 16.6,
			Frames: []ctl.JankFrameEntry{
				{
					Seq:         136,
					TimestampNS: (136 * 16 * time.Millisecond).Nanoseconds(),
					TotalNS:     int64(20200 * time.Microsecond),
					BuildNS:     int64(11 * time.Millisecond),
					LayoutNS:    int64(6 * time.Millisecond),
					CommitNS:    int64(800 * time.Microsecond),
					CompileNS:   int64(600 * time.Microsecond),
					RenderNS:    int64(1600 * time.Microsecond),
					DirtyScopes: []string{"header-bar", "sidebar"},
					PrimCount:   64,
					BatchCount:  4,
					CaptureID:   42,
				},
			},
		},
		captures: []ctl.FrameCaptureSummary{cap42},
		nextCap:  cap99,
		pixel: ctl.ExplainPixelResult{
			X:           120,
			Y:           88,
			RGBA:        [4]uint8{56, 189, 248, 255},
			Hex:         "#38BDF8FF",
			L2HitIDs:    []uint64{1, 4},
			L2TopTestID: "sidebar",
			L2TopLabel:  "Sidebar Panel",
			Primitives: []ctl.PixelPrimHit{
				{
					Index:    12,
					Kind:     "RoundedRect",
					LayerID:  5,
					Bounds:   ctl.Rect{X: 100, Y: 60, W: 220, H: 80},
					Opacity:  0.92,
					EarlyZ:   true,
					Clipped:  true,
					ColorHex: "#38BDF8FF",
				},
				{
					Index:    3,
					Kind:     "FillRect",
					LayerID:  0,
					Bounds:   ctl.Rect{X: 0, Y: 0, W: 1280, H: 720},
					Opacity:  1.0,
					EarlyZ:   false,
					Clipped:  false,
					ColorHex: "#141519FF",
				},
			},
		},
	}
}

func xrayFindByTestID(tv *uitest.TestView, testID string) (ui.DevNodeInfo, bool) {
	for _, n := range tv.View.Dev().TreeSnapshot() {
		if n.TestID == testID {
			return n, true
		}
	}
	return ui.DevNodeInfo{}, false
}

func xrayClickNode(t *testing.T, tv *uitest.TestView, n ui.DevNodeInfo) {
	t.Helper()
	if n.Bounds.W <= 0 || n.Bounds.H <= 0 {
		t.Fatalf("cannot click zero-bounds node %q (%s): %+v", n.TestID, n.Label, n.Bounds)
	}
	cx := n.Bounds.X + n.Bounds.W*0.5
	cy := n.Bounds.Y + n.Bounds.H*0.5
	tv.SendEvent(input.SurfaceEvent{Kind: input.PointerMove, X: cx, Y: cy})
	tv.SendEvent(input.SurfaceEvent{Kind: input.PointerDown, X: cx, Y: cy, Button: 0, Clicks: 1})
	tv.SendEvent(input.SurfaceEvent{Kind: input.PointerUp, X: cx, Y: cy, Button: 0})
	tv.StepFrame(16 * time.Millisecond)
}

func xrayClickTestID(t *testing.T, tv *uitest.TestView, testID string) {
	t.Helper()
	n, ok := xrayFindByTestID(tv, testID)
	if !ok {
		t.Fatalf("missing node with TestID=%q", testID)
	}
	xrayClickNode(t, tv, n)
}

func TestPerfXRayHistogram120FramesAndJankTriage(t *testing.T) {
	RegisterPerfTab(renderPerfXRayTab)
	cli := makeSampleXRayClient()
	st := NewStore(cli)
	st.RefreshAll()

	tv, err := uitest.NewTestView(func(c *ui.Ctx) {
		RenderPerfTab(c, st)
	}, uitest.TestViewOptions{Width: 960, Height: 700, Scale: 1, Backend: "software"})
	if err != nil {
		t.Fatalf("NewTestView: %v", err)
	}
	defer tv.Close()
	tv.Harness.SetAccessibility(true)
	tv.StepFrame(0)

	// 1. Verify 120-frame StackedBarChart renders inside single canvas (not 120 child boxes).
	histNode, ok := xrayFindByTestID(tv, "perf-frame-histogram")
	if !ok || histNode.Bounds.W <= 0 || histNode.Bounds.H <= 0 {
		t.Fatalf("expected perf-frame-histogram with valid bounds, ok=%v node=%+v", ok, histNode)
	}
	if histNode.ChildCount > 0 {
		t.Fatalf("expected single-canvas histogram with 0 child nodes, got %d", histNode.ChildCount)
	}
	if histNode.Bounds.H < 130 {
		t.Fatalf("expected ~136px histogram height, got %v", histNode.Bounds.H)
	}

	// Click near midpoint of histogram to select a frame in the trailing 120-frame window [20..139].
	xrayClickNode(t, tv, histNode)
	selIdx := st.SelectedPerfFrame.Peek()
	if selIdx < 20 || selIdx >= 140 {
		t.Fatalf("expected SelectedPerfFrame in trailing 120-frame window [20..139], got %d", selIdx)
	}

	// Click bar index 115 (frame 135, which matches jank Seq=136 -> CaptureID=42) and jump to capture via breakdown strip.
	jankBarX := histNode.Bounds.X + (float64(115)+0.5)*(histNode.Bounds.W/120.0)
	jankBarY := histNode.Bounds.Y + histNode.Bounds.H*0.5
	tv.SendEvent(input.SurfaceEvent{Kind: input.PointerMove, X: jankBarX, Y: jankBarY})
	tv.SendEvent(input.SurfaceEvent{Kind: input.PointerDown, X: jankBarX, Y: jankBarY, Button: 0, Clicks: 1})
	tv.SendEvent(input.SurfaceEvent{Kind: input.PointerUp, X: jankBarX, Y: jankBarY, Button: 0})
	tv.StepFrame(16 * time.Millisecond)
	if st.SelectedPerfFrame.Peek() < 134 || st.SelectedPerfFrame.Peek() > 136 {
		t.Fatalf("expected click near bar 115 to select ~135, got %d", st.SelectedPerfFrame.Peek())
	}
	xrayClickTestID(t, tv, "perf-frame-jump-capture")
	if st.ActiveCapture.CaptureID != 42 {
		t.Fatalf("expected perf-frame-jump-capture to activate capture 42, got %d", st.ActiveCapture.CaptureID)
	}
	// Jumping to capture activates Scrubber sub-view.
	if _, ok := xrayFindByTestID(tv, "perf-capture-now"); !ok {
		t.Fatal("expected perf-frame-jump-capture to navigate to Scrubber sub-view")
	}

	// Switch back to Timeline sub-view for Jank triage strip checks.
	xrayClickTestID(t, tv, "perf-subtab-timeline")
	if _, ok := xrayFindByTestID(tv, "perf-jank-card-136"); !ok {
		t.Fatal("expected jank card perf-jank-card-136")
	}
	xrayClickTestID(t, tv, "perf-jank-inspect-42")
	if st.ActiveCapture.CaptureID != 42 || st.ActiveTab.Peek() != TabPerf {
		t.Fatalf("expected ActiveCapture=42 on TabPerf, got cap=%d tab=%v", st.ActiveCapture.CaptureID, st.ActiveTab.Peek())
	}

	// Switch back to Timeline and click dirty scope chip "header-bar" -> selects L2 node #2 and switches to TabElements.
	xrayClickTestID(t, tv, "perf-subtab-timeline")
	xrayClickTestID(t, tv, "perf-jank-scope-0-0")
	if st.SelectedNodeID.Peek() != 2 || st.ActiveTab.Peek() != TabElements {
		t.Fatalf("expected scope click to select node 2 and switch to TabElements, got node=%d tab=%v",
			st.SelectedNodeID.Peek(), st.ActiveTab.Peek())
	}
}

func TestPerfXRayCaptureScrubberBatchAndLayerNavigation(t *testing.T) {
	RegisterPerfTab(renderPerfXRayTab)
	cli := makeSampleXRayClient()
	st := NewStore(cli)
	st.RefreshAll()

	type scrubCall struct {
		capID    uint64
		maxPrim  int
		maxBatch int
	}
	var scrubCalls []scrubCall
	st.OnScrubChange = func(capID uint64, maxPrim, maxBatch int) {
		scrubCalls = append(scrubCalls, scrubCall{capID: capID, maxPrim: maxPrim, maxBatch: maxBatch})
	}

	tv, err := uitest.NewTestView(func(c *ui.Ctx) {
		RenderPerfTab(c, st)
	}, uitest.TestViewOptions{Width: 960, Height: 700, Scale: 1, Backend: "software"})
	if err != nil {
		t.Fatalf("NewTestView: %v", err)
	}
	defer tv.Close()
	tv.Harness.SetAccessibility(true)
	tv.StepFrame(0)

	// Switch to Scrubber sub-tab.
	xrayClickTestID(t, tv, "perf-subtab-scrubber")

	// 1. Click "Capture Now" CTA -> captures #99 and resets scrub (-1, -1).
	xrayClickTestID(t, tv, "perf-capture-now")
	if st.ActiveCapture.CaptureID != 99 {
		t.Fatalf("expected CaptureFrameNow to activate capture 99, got %d", st.ActiveCapture.CaptureID)
	}
	if len(scrubCalls) == 0 || scrubCalls[len(scrubCalls)-1] != (scrubCall{99, -1, -1}) {
		t.Fatalf("expected OnScrubChange(99, -1, -1) after CaptureFrameNow, got %+v", scrubCalls)
	}

	// 2. Scrub primitive slider via accessibility AccessSetValue ("40" out of 80).
	tree, _ := tv.Harness.AccessTree()
	var sliderNode input.AccessNode
	var foundSlider bool
	for _, an := range tree.Nodes {
		if an.TestID == "perf-prim-scrubber" {
			sliderNode = an
			foundSlider = true
			break
		}
	}
	if !foundSlider || sliderNode.Role != input.RoleSlider || sliderNode.Max != 80 {
		t.Fatalf("unexpected scrubber AccessNode: found=%v %+v", foundSlider, sliderNode)
	}
	tv.SendEvent(input.SurfaceEvent{Kind: input.AccessAction, ID: sliderNode.ID, Action: input.AccessSetValue, Text: "40"})
	tv.StepFrame(16 * time.Millisecond)
	if st.ScrubMaxPrim.Peek() != 40 || scrubCalls[len(scrubCalls)-1] != (scrubCall{99, 40, -1}) {
		t.Fatalf("expected OnScrubChange(99, 40, -1), got scrub=%d calls=%+v", st.ScrubMaxPrim.Peek(), scrubCalls)
	}

	// Stepper increment -> 41.
	xrayClickTestID(t, tv, "perf-prim-step-inc")
	if st.ScrubMaxPrim.Peek() != 41 {
		t.Fatalf("expected prim stepper +1 to reach 41, got %d", st.ScrubMaxPrim.Peek())
	}

	// 3. Click Reset -> (-1, -1).
	xrayClickTestID(t, tv, "perf-scrub-reset")
	if st.ScrubMaxPrim.Peek() != -1 || scrubCalls[len(scrubCalls)-1] != (scrubCall{99, -1, -1}) {
		t.Fatalf("expected Reset Full Frame to emit (99, -1, -1), got %+v", scrubCalls)
	}

	// 4. Click Batch #1 in Batch List -> OnScrubChange(99, -1, 1).
	xrayClickTestID(t, tv, "perf-batch-1")
	if st.ScrubMaxBatch.Peek() != 1 || scrubCalls[len(scrubCalls)-1] != (scrubCall{99, -1, 1}) {
		t.Fatalf("expected batch click to emit (99, -1, 1), got %+v", scrubCalls)
	}

	// Batch stepper increment -> 2.
	xrayClickTestID(t, tv, "perf-batch-step-inc")
	if st.ScrubMaxBatch.Peek() != 2 || scrubCalls[len(scrubCalls)-1] != (scrubCall{99, -1, 2}) {
		t.Fatalf("expected batch stepper +1 to emit (99, -1, 2), got batch=%d calls=%+v", st.ScrubMaxBatch.Peek(), scrubCalls)
	}

	// 5. Switch between capture chips (#42 -> #99).
	xrayClickTestID(t, tv, "perf-capture-chip-42")
	if st.ActiveCapture.CaptureID != 42 {
		t.Fatalf("expected perf-capture-chip-42 to switch to capture 42, got %d", st.ActiveCapture.CaptureID)
	}

	// 6. Click Layer 5 badge -> JumpToLayer(5).
	xrayClickTestID(t, tv, "perf-layer-5")
	if st.SelectedLayerID.Peek() != 5 || st.ActiveLens.Peek() != LensL0 || st.ActiveTab.Peek() != TabElements {
		t.Fatalf("unexpected JumpToLayer(5) state: layer=%d lens=%v tab=%v",
			st.SelectedLayerID.Peek(), st.ActiveLens.Peek(), st.ActiveTab.Peek())
	}
}

func TestPerfXRayPixelExplainStackAndOwnerNavigation(t *testing.T) {
	RegisterPerfTab(renderPerfXRayTab)
	cli := makeSampleXRayClient()
	st := NewStore(cli)
	st.RefreshAll()
	if err := st.JumpToPixel(120, 88); err != nil {
		t.Fatalf("JumpToPixel: %v", err)
	}

	tv, err := uitest.NewTestView(func(c *ui.Ctx) {
		RenderPerfTab(c, st)
	}, uitest.TestViewOptions{Width: 960, Height: 700, Scale: 1, Backend: "software"})
	if err != nil {
		t.Fatalf("NewTestView: %v", err)
	}
	defer tv.Close()
	tv.Harness.SetAccessibility(true)
	tv.StepFrame(0)

	// Switch to Pixel X-Ray sub-tab.
	xrayClickTestID(t, tv, "perf-subtab-pixel")

	// 1. Click Layer badge inside first PixelPrimHit row -> JumpToLayer(5).
	xrayClickTestID(t, tv, "perf-pixel-layer-0-5")
	if st.SelectedLayerID.Peek() != 5 || st.ActiveLens.Peek() != LensL0 || st.ActiveTab.Peek() != TabElements {
		t.Fatalf("pixel hit layer click failed: layer=%d lens=%v tab=%v",
			st.SelectedLayerID.Peek(), st.ActiveLens.Peek(), st.ActiveTab.Peek())
	}

	// 2. Click Node #4 -> jump button inside hit row -> SelectNode(4) + TabElements.
	st.ActiveTab.Set(TabPerf)
	tv.StepFrame(16 * time.Millisecond)
	xrayClickTestID(t, tv, "perf-pixel-node-0-4")
	if st.SelectedNodeID.Peek() != 4 || st.ActiveTab.Peek() != TabElements {
		t.Fatalf("pixel node jump click failed: node=%d tab=%v", st.SelectedNodeID.Peek(), st.ActiveTab.Peek())
	}

	// 3. Click owning L2 button -> SelectNode(4) + switch to TabElements.
	st.ActiveTab.Set(TabPerf)
	tv.StepFrame(16 * time.Millisecond)
	xrayClickTestID(t, tv, "perf-pixel-owner-l2")
	if st.SelectedNodeID.Peek() != 4 || st.ActiveTab.Peek() != TabElements {
		t.Fatalf("pixel owner L2 click failed: node=%d tab=%v", st.SelectedNodeID.Peek(), st.ActiveTab.Peek())
	}

	// 4. Click Re-query Pixel button -> sends explain-pixel 120 88.
	st.ActiveTab.Set(TabPerf)
	tv.StepFrame(16 * time.Millisecond)
	xrayClickTestID(t, tv, "perf-pixel-requery")
	cli.mu.Lock()
	lastCmd := cli.cmds[len(cli.cmds)-1]
	cli.mu.Unlock()
	if lastCmd != "explain-pixel 120 88" {
		t.Fatalf("expected last command 'explain-pixel 120 88', got %q", lastCmd)
	}
}

func TestPerfXRayAtlasVisualizationAndSubViewToggle(t *testing.T) {
	RegisterPerfTab(renderPerfXRayTab)
	cli := makeSampleXRayClient()
	st := NewStore(cli)
	st.RefreshAll()
	st.UpdateAtlas(AtlasSnapshot{
		TotalBytes: 18 * 1024 * 1024,
		ImageCount: 7,
		ImageBytes: 6 * 1024 * 1024,
		Kinds: []AtlasKindStats{
			{Kind: "Mask", Pages: 6, ActivePages: 4, PinnedPages: 2, UsedArea: 720, TotalArea: 1000, BackingBytes: 4 * 1024 * 1024},
			{Kind: "Shape", Pages: 4, ActivePages: 3, PinnedPages: 1, UsedArea: 540, TotalArea: 1000, BackingBytes: 3 * 1024 * 1024},
			{Kind: "Color", Pages: 8, ActivePages: 5, PinnedPages: 1, UsedArea: 610, TotalArea: 1000, BackingBytes: 5 * 1024 * 1024},
		},
	})

	tv, err := uitest.NewTestView(func(c *ui.Ctx) {
		RenderPerfTab(c, st)
	}, uitest.TestViewOptions{Width: 960, Height: 700, Scale: 1, Backend: "software"})
	if err != nil {
		t.Fatalf("NewTestView: %v", err)
	}
	defer tv.Close()
	tv.Harness.SetAccessibility(true)
	tv.StepFrame(0)

	// Switch to Atlas sub-view via underline sub-tab.
	xrayClickTestID(t, tv, "perf-subtab-atlas")
	tv.Settle(30)

	for _, id := range []string{"perf-atlas-panel", "atlas-memory-bar", "atlas-grid-mask", "atlas-grid-shape", "atlas-grid-color"} {
		n, ok := xrayFindByTestID(tv, id)
		if !ok || n.Bounds.W <= 0 || n.Bounds.H <= 0 {
			t.Fatalf("expected atlas node %q with non-zero bounds, ok=%v node=%+v", id, ok, n)
		}
	}

	// Verify software readback rendered non-empty pixels inside the mask occupancy grid.
	maskGrid, _ := xrayFindByTestID(tv, "atlas-grid-mask")
	w, h, pix := tv.Readback()
	if w <= 0 || h <= 0 || len(pix) == 0 {
		t.Fatal("empty software readback for atlas view")
	}
	cx := int(maskGrid.Bounds.X + maskGrid.Bounds.W*0.25)
	cy := int(maskGrid.Bounds.Y + maskGrid.Bounds.H*0.4)
	off := (cy*w + cx) * 4
	if off+3 >= len(pix) || pix[off+3] == 0 {
		t.Fatalf("expected opaque rendered pixels in atlas grid at (%d,%d)", cx, cy)
	}
	_ = fmt.Sprintf("verified %d bytes", len(pix))
}

func TestPerfXRayResponsiveZeroAuditIssues(t *testing.T) {
	RegisterPerfTab(renderPerfXRayTab)
	cli := makeSampleXRayClient()
	st := NewStore(cli)
	st.RefreshAll()
	_ = st.JumpToPixel(120, 88)
	st.ActiveTab.Set(TabPerf)
	st.UpdateAtlas(AtlasSnapshot{
		TotalBytes: 18 * 1024 * 1024,
		ImageCount: 7,
		ImageBytes: 6 * 1024 * 1024,
		Kinds: []AtlasKindStats{
			{Kind: "Mask", Pages: 6, ActivePages: 4, PinnedPages: 2, UsedArea: 720, TotalArea: 1000, BackingBytes: 4 * 1024 * 1024},
			{Kind: "Shape", Pages: 4, ActivePages: 3, PinnedPages: 1, UsedArea: 540, TotalArea: 1000, BackingBytes: 3 * 1024 * 1024},
			{Kind: "Color", Pages: 0, ActivePages: 0, PinnedPages: 0, UsedArea: 0, TotalArea: 0, BackingBytes: 0},
		},
	})

	viewports := []struct {
		name string
		w, h int
	}{
		{"320x600", 320, 600},
		{"420x700", 420, 700},
		{"900x600", 900, 600},
	}

	subTabs := []struct {
		name   string
		testID string
	}{
		{"Timeline", "perf-subtab-timeline"},
		{"Scrubber", "perf-subtab-scrubber"},
		{"PixelXRay", "perf-subtab-pixel"},
		{"Atlas", "perf-subtab-atlas"},
	}

	assertClean := func(t *testing.T, tv *uitest.TestView, label string) {
		t.Helper()
		tv.Settle(120)
		layoutRes := tv.View.Dev().AuditLayout()
		if len(layoutRes.Issues) != 0 {
			t.Fatalf("[%s] DevAuditLayout reported %d issues: %+v", label, len(layoutRes.Issues), layoutRes.Issues)
		}
		idleRes := tv.View.Dev().AuditIdle()
		if !idleRes.Idle || idleRes.ActiveMotions != 0 || idleRes.PendingScopes != 0 || len(idleRes.Blockers) != 0 {
			t.Fatalf("[%s] DevAuditIdle not idle: %+v", label, idleRes)
		}
	}

	// 1. Mount renderPerfXRayTab directly across 300x600, 320x600, 420x700, 900x600 and all 4 sub-views.
	perfOnlyViewports := append([]struct {
		name string
		w, h int
	}{{"300x600", 300, 600}}, viewports...)
	for _, vp := range perfOnlyViewports {
		t.Run("PerfTab_"+vp.name, func(t *testing.T) {
			tv, err := uitest.NewTestView(func(c *ui.Ctx) {
				renderPerfXRayTab(c, st)
			}, uitest.TestViewOptions{Width: vp.w, Height: vp.h, Scale: 1, Backend: "software"})
			if err != nil {
				t.Fatalf("NewTestView(%s): %v", vp.name, err)
			}
			defer tv.Close()
			tv.Harness.SetAccessibility(true)
			tv.StepFrame(0)

			for _, sub := range subTabs {
				xrayClickTestID(t, tv, sub.testID)
				assertClean(t, tv, "PerfTab/"+vp.name+"/"+sub.name)
			}
			// Also verify empty/zero-allocation Atlas state is audit-clean.
			st.UpdateAtlas(AtlasSnapshot{})
			assertClean(t, tv, "PerfTab/"+vp.name+"/AtlasEmpty")
			st.UpdateAtlas(AtlasSnapshot{
				TotalBytes: 18 * 1024 * 1024,
				ImageCount: 7,
				ImageBytes: 6 * 1024 * 1024,
				Kinds: []AtlasKindStats{
					{Kind: "Mask", Pages: 6, ActivePages: 4, PinnedPages: 2, UsedArea: 720, TotalArea: 1000, BackingBytes: 4 * 1024 * 1024},
					{Kind: "Shape", Pages: 4, ActivePages: 3, PinnedPages: 1, UsedArea: 540, TotalArea: 1000, BackingBytes: 3 * 1024 * 1024},
					{Kind: "Color", Pages: 0, ActivePages: 0, PinnedPages: 0, UsedArea: 0, TotalArea: 0, BackingBytes: 0},
				},
			})
		})
	}

	subtreeIDs := func(tv *uitest.TestView, rootTestID string) map[uint64]bool {
		nodes := tv.View.Dev().TreeSnapshot()
		var rootID uint64
		for _, n := range nodes {
			if n.TestID == rootTestID {
				rootID = uint64(n.ID)
				break
			}
		}
		out := make(map[uint64]bool)
		if rootID == 0 {
			return out
		}
		out[rootID] = true
		changed := true
		for changed {
			changed = false
			for _, n := range nodes {
				if !out[uint64(n.ID)] && out[uint64(n.Parent)] {
					out[uint64(n.ID)] = true
					changed = true
				}
			}
		}
		return out
	}

	// 2. Also verify RenderView on TabPerf across all viewports and sub-views:
	// zero layout issues in the perf-xray-tab subtree and Idle == true.
	for _, vp := range viewports {
		t.Run("RenderView_TabPerf_"+vp.name, func(t *testing.T) {
			st.ActiveTab.Set(TabPerf)
			tv, err := uitest.NewTestView(func(c *ui.Ctx) {
				RenderView(c, st)
			}, uitest.TestViewOptions{Width: vp.w, Height: vp.h, Scale: 1, Backend: "software"})
			if err != nil {
				t.Fatalf("NewTestView(RenderView %s): %v", vp.name, err)
			}
			defer tv.Close()
			tv.Harness.SetAccessibility(true)
			tv.StepFrame(0)
			tv.Settle(120)

			for _, sub := range subTabs {
				xrayClickTestID(t, tv, sub.testID)
				tv.Settle(120)
				perfIDs := subtreeIDs(tv, "perf-xray-tab")
				if len(perfIDs) == 0 {
					t.Fatalf("[RenderView/%s/%s] missing perf-xray-tab subtree", vp.name, sub.name)
				}
				layoutRes := tv.View.Dev().AuditLayout()
				for _, iss := range layoutRes.Issues {
					if perfIDs[iss.NodeID] {
						t.Fatalf("[RenderView/%s/%s] DevAuditLayout issue in perf-xray-tab: %+v", vp.name, sub.name, iss)
					}
				}
				idleRes := tv.View.Dev().AuditIdle()
				if !idleRes.Idle || idleRes.ActiveMotions != 0 || idleRes.PendingScopes != 0 || len(idleRes.Blockers) != 0 {
					t.Fatalf("[RenderView/%s/%s] DevAuditIdle not idle: %+v", vp.name, sub.name, idleRes)
				}
			}
		})
	}
}

func TestPerfLiveStreamingMergePauseClearZoomPanAndJankWaterfall(t *testing.T) {
	RegisterPerfTab(renderPerfXRayTab)
	cli := makeSampleXRayClient()
	st := NewStore(cli)
	if err := st.RefreshPerfSync(); err != nil {
		t.Fatalf("RefreshPerfSync: %v", err)
	}
	if len(st.Frames) != 140 {
		t.Fatalf("expected 140 frames, got %d", len(st.Frames))
	}

	// Stream additional newer frames (Seq 141..160) -> rolling merge grows to 160 without duplicates.
	cli.mu.Lock()
	for s := 141; s <= 160; s++ {
		cli.frames = append(cli.frames, probe.FrameRecord{
			Seq:   uint64(s),
			Frame: uint64(s),
			Total: 5 * time.Millisecond,
		})
	}
	cli.mu.Unlock()
	if err := st.RefreshPerfSync(); err != nil {
		t.Fatalf("RefreshPerfSync append: %v", err)
	}
	if len(st.Frames) != 160 {
		t.Fatalf("expected rolling merge of 160 frames, got %d", len(st.Frames))
	}

	// Pause recording -> new incoming frames must NOT overwrite frozen timeline.
	st.PerfRecording.Set(false)
	cli.mu.Lock()
	cli.frames = append(cli.frames, probe.FrameRecord{Seq: 161, Frame: 161, Total: 7 * time.Millisecond})
	cli.mu.Unlock()
	if err := st.RefreshPerfSync(); err != nil {
		t.Fatalf("RefreshPerfSync paused: %v", err)
	}
	if len(st.Frames) != 160 {
		t.Fatalf("expected paused timeline to freeze at 160 frames, got %d", len(st.Frames))
	}
	st.PerfRecording.Set(true)

	// Add an aged-out jank entry (Seq=999) not present in st.Frames -> must still be clickable and open Waterfall card!
	st.mu.Lock()
	st.JankBundle.Frames = append(st.JankBundle.Frames, ctl.JankFrameEntry{
		Seq:        999,
		TotalNS:    24_500_000,
		BuildNS:    8_000_000,
		LayoutNS:   9_500_000,
		RenderNS:   7_000_000,
		PrimCount:  120,
		BatchCount: 5,
		CaptureID:  42,
	})
	st.mu.Unlock()

	tv, err := uitest.NewTestView(func(c *ui.Ctx) {
		RenderPerfTab(c, st)
	}, uitest.TestViewOptions{Width: 900, Height: 700, Scale: 1, Backend: "software"})
	if err != nil {
		t.Fatalf("NewTestView: %v", err)
	}
	defer tv.Close()
	tv.Harness.SetAccessibility(true)
	tv.Settle(90)

	// Zoom 60f and Pan prev/latest.
	xrayClickTestID(t, tv, "perf-zoom-60")
	if st.PerfZoomWindow.Peek() != 60 {
		t.Fatalf("expected PerfZoomWindow=60, got %d", st.PerfZoomWindow.Peek())
	}
	xrayClickTestID(t, tv, "perf-pan-prev")
	if st.PerfPanOffset.Peek() == 0 {
		t.Fatal("expected PerfPanOffset > 0 after pan prev")
	}
	xrayClickTestID(t, tv, "perf-pan-latest")
	if st.PerfPanOffset.Peek() != 0 {
		t.Fatalf("expected PerfPanOffset=0 after Latest, got %d", st.PerfPanOffset.Peek())
	}

	// Click aged-out Jank card #999 -> sets SelectedJankSeq=999 and opens Waterfall detail card.
	xrayClickTestID(t, tv, "perf-jank-card-999")
	if st.SelectedJankSeq.Peek() != 999 {
		t.Fatalf("expected SelectedJankSeq=999, got %d", st.SelectedJankSeq.Peek())
	}
	if _, ok := xrayFindByTestID(tv, "perf-jank-waterfall"); !ok {
		t.Fatal("expected perf-jank-waterfall card visible after clicking jank card #999")
	}
	xrayClickTestID(t, tv, "perf-jank-waterfall-close")
	if st.SelectedJankSeq.Peek() != 0 {
		t.Fatalf("expected SelectedJankSeq=0 after close, got %d", st.SelectedJankSeq.Peek())
	}

	// Clear button empties frames & jank records.
	xrayClickTestID(t, tv, "perf-clear-btn")
	if len(st.Frames) != 0 || len(st.JankBundle.Frames) != 0 {
		t.Fatalf("expected ClearPerf to clear frames & jank records, got frames=%d jank=%d",
			len(st.Frames), len(st.JankBundle.Frames))
	}
}
