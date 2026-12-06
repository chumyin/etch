package devtools

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/ekesti/etch/gfx/geom"
	"github.com/ekesti/etch/kit/control"
	"github.com/ekesti/etch/rt/probe/ctl"
	"github.com/ekesti/etch/sys/input"
	"github.com/ekesti/etch/ui"
	"github.com/ekesti/etch/ui/uitest"
)

type l1RichMockClient struct {
	*xrayFakeClient
	l1 ctl.L1StateResult
}

func (c *l1RichMockClient) Command(line string) (ctl.Response, error) {
	fields := strings.Fields(line)
	if len(fields) > 0 && fields[0] == ctl.CmdL1State {
		c.cmds = append(c.cmds, line)
		b, _ := json.Marshal(c.l1)
		return ctl.Response{OK: true, Data: b}, nil
	}
	return c.xrayFakeClient.Command(line)
}

func (c *l1RichMockClient) DoJSON(line string, dst any) error {
	resp, err := c.Command(line)
	if err != nil || dst == nil || len(resp.Data) == 0 {
		return err
	}
	return json.Unmarshal(resp.Data, dst)
}

func makeRichL1AndXRayClient() *l1RichMockClient {
	base := makeSampleXRayClient()
	base.caps.L1State = true
	base.nodes = []ui.DevNodeInfo{
		{ID: 1, Parent: 0, Kind: "Col", TestID: "root", ScopeID: 1, LayerID: 0, Bounds: geom.RectF{X: 0, Y: 0, W: 800, H: 600}, Visible: true, FlexDir: "col"},
		{ID: 2, Parent: 1, Kind: "Row", TestID: "header-bar", ScopeID: 7, LayerID: 5, RebuildCount: 3, Bounds: geom.RectF{X: 16, Y: 16, W: 760, H: 48}, Visible: true, FlexDir: "row"},
		{ID: 4, Parent: 1, Kind: "Box", TestID: "sidebar", Label: "Sidebar Panel", ScopeID: 9, LayerID: 5, Bounds: geom.RectF{X: 16, Y: 72, W: 220, H: 400}, Visible: true},
	}
	base.jank.Frames = append(base.jank.Frames, ctl.JankFrameEntry{
		Seq:           999,
		Frame:         999,
		TimestampNS:   2_200_000_000,
		TotalNS:       26_400_000,
		BuildNS:       9_000_000,
		LayoutNS:      11_200_000,
		CommitNS:      1_800_000,
		CompileNS:     900_000,
		RenderNS:      3_500_000,
		WakeReason:    "input",
		ResidencyTier: "Active",
		DirtyMask:     []string{"tree", "layout"},
		DirtyScopes:   []string{"header-bar"},
		ScopeIDs:      []uint32{7},
		RebuiltScopes: 14,
		RootRebuild:   true,
		UploadedBytes: 16384,
		ClipTiers:     [4]uint16{3, 2, 0, 1},
		PrimCount:     128,
		BatchCount:    6,
		CaptureID:     42,
		Cause:         "Root rebuild + Layout spike (11.2ms) under Wake:input",
	})

	l1 := ctl.L1StateResult{
		TimestampNS: 2_300_000_000,
		Surface: ctl.L1SurfaceInfo{
			Viewport:        [2]int{1280, 720},
			Scale:           2,
			Visible:         true,
			Focused:         true,
			ResidencyTier:   "Active",
			LastWakeReason:  "input",
			DirtyBits:       []string{"layout"},
			PendingScopes:   1,
			PendingScopeIDs: []uint32{7},
			FrameSeq:        140,
			AsyncPipeline:   true,
		},
		Pacer: ctl.L1PacerInfo{
			RefreshNS:    8_333_333,
			TargetHz:     120,
			P95NS:        6_200_000,
			MotionActive: true,
			Frames:       140,
			ColdWakes:    2,
		},
		Motion: ctl.L1MotionInfo{
			ActiveCount: 1,
			Springs:     1,
			Scrolls:     1,
			TimeScale:   1,
			Tracks: []ctl.L1MotionTrack{
				{Kind: "spring", Slot: 1, Gen: 1, Active: true, Value: 18.5, Target: 32.0, Velocity: 140.0},
				{Kind: "scroll", Slot: 2, Gen: 1, Active: false, Value: 120.0, Target: 120.0, Velocity: 0},
			},
		},
		Bindings: ctl.L1BindingsInfo{
			Epoch:             12,
			Tokens:            8,
			Looks:             6,
			ActiveLooks:       2,
			Scalars:           5,
			ActiveScalars:     1,
			Exprs:             3,
			Colors:            10,
			Layers:            4,
			Links:             2,
			ActiveLinks:       1,
			PendingScopeCount: 1,
			PendingScopeIDs:   []uint32{7},
		},
		Hit: ctl.L1HitInfo{
			RegionCount:   24,
			Hovered:       2,
			HoveredChain:  []uint64{2, 1},
			Focused:       4,
			Cursor:        "pointer",
			HasPointerPos: true,
			PointerX:      44,
			PointerY:      28,
			RecentInput: []ctl.InputEventRecord{
				{Seq: 19, Kind: "PointerDown", Outcome: "Handled", TargetNodeID: 2, TargetTestID: "header-bar", X: 44, Y: 28},
			},
		},
		Probe: ctl.L1ProbeInfo{
			Enabled:      true,
			TotalFrames:  140,
			Wakeups:      84,
			RootRebuilds: 1,
			JankCount:    2,
			WakeInput:    52,
			WakeMotion:   24,
			WakeDirty:    8,
			Attributions: []ctl.L1ScopeAttribution{
				{Seq: 90, Frame: 136, ScopeID: 7, Reason: "dirty-scope"},
			},
		},
		Scene: ctl.L1SceneInfo{
			Layers:       5,
			Primitives:   64,
			Batches:      4,
			EarlyZPrims:  32,
			DamageRects:  2,
			ExportPasses: 1,
			CustomDraws:  1,
		},
		GPUIO: ctl.L1GPUIOInfo{
			Caps: ctl.L1GPUCapsInfo{
				Backend:         "metal",
				UnifiedMemory:   true,
				ExternalTexture: true,
				ExternalYCbCr:   true,
				SubtreeExport:   true,
				CustomShaders:   true,
				MaxTextureSize:  16384,
			},
			ExternalTextures: []ctl.L1ExternalTextureInfo{
				{ID: 1, Gen: 2, HasCur: true, Kind: "iosurface", Width: 1280, Height: 720, Format: "nv12", ColorSpace: "bt709", Range: "limited", WatcherCount: 1},
			},
			TotalTextureWatchers: 1,
			Materials: []ctl.L1MaterialInfo{
				{ID: 3, Gen: 1, Name: "post-blur", EntryPoint: "etch_main", BlendMode: "premul", ExpectsTextures: 1, ReadsBackdrop: true, Backends: []string{"metal", "vulkan", "software"}},
			},
			ExportPasses: []ctl.L1ExportPassInfo{
				{ExportID: 7, LayerID: 5, Width: 320, Height: 240, ExportOnly: true},
			},
			CustomBatchCount:  1,
			CustomPrimCount:   1,
			LayerEffectPasses: 1,
		},
	}

	return &l1RichMockClient{
		xrayFakeClient: base,
		l1:             l1,
	}
}

func TestL1RuntimeTabCardsAndCrossPaneJumps(t *testing.T) {
	t.Parallel()
	cli := makeRichL1AndXRayClient()
	st := NewStore(cli)
	st.RefreshAll()

	tv, err := uitest.NewTestView(func(c *ui.Ctx) {
		RenderView(c, st)
	}, uitest.TestViewOptions{Width: 920, Height: 680, Scale: 1, Backend: "software"})
	if err != nil {
		t.Fatalf("NewTestView: %v", err)
	}
	defer tv.Close()
	tv.Harness.SetAccessibility(true)
	tv.Settle(90)

	// Switch to L1 Runtime tab.
	xrayClickTestID(t, tv, "devtools-tab-l1")
	if st.ActiveTab.Peek() != TabL1 {
		t.Fatalf("expected ActiveTab=TabL1, got %v", st.ActiveTab.Peek())
	}
	if _, ok := xrayFindByTestID(tv, "devtools-l1-tab"); !ok {
		t.Fatal("expected devtools-l1-tab root group")
	}
	if _, ok := xrayFindByTestID(tv, "devtools-l1-gpuio-card"); !ok {
		t.Fatal("expected devtools-l1-gpuio-card in L1 Runtime tab")
	}

	// Click Hovered node chip -> jumps directly to TabElements selecting node #2.
	xrayClickTestID(t, tv, "devtools-l1-hit-hovered")
	if st.ActiveTab.Peek() != TabElements || st.SelectedNodeID.Peek() != 2 {
		t.Fatalf("expected hit-hovered jump to TabElements/#2, got tab=%v node=%d", st.ActiveTab.Peek(), st.SelectedNodeID.Peek())
	}

	// Switch back to TabL1 and click Scope S7 chip -> resolves node #2 and selects it.
	xrayClickTestID(t, tv, "devtools-tab-l1")
	st.SelectNode(0)
	tv.Settle(30)
	xrayClickTestID(t, tv, "devtools-l1-scope-7")
	if st.ActiveTab.Peek() != TabElements || st.SelectedNodeID.Peek() != 2 {
		t.Fatalf("expected scope-7 jump to TabElements/#2, got tab=%v node=%d", st.ActiveTab.Peek(), st.SelectedNodeID.Peek())
	}

	// Switch back to TabL1 and click Jank chip -> opens TabPerf with latest jank (#999) selected & inline waterfall open.
	xrayClickTestID(t, tv, "devtools-tab-l1")
	xrayClickTestID(t, tv, "devtools-l1-open-jank")
	if st.ActiveTab.Peek() != TabPerf || st.SelectedJankSeq.Peek() != 999 {
		t.Fatalf("expected open-jank to jump to TabPerf/#999, got tab=%v seq=%d", st.ActiveTab.Peek(), st.SelectedJankSeq.Peek())
	}
	if _, ok := xrayFindByTestID(tv, "perf-jank-waterfall"); !ok {
		t.Fatal("expected perf-jank-waterfall open immediately after L1 jank jump")
	}
}

func TestElementsL1LensAndNodeInspectorL1SubTab(t *testing.T) {
	t.Parallel()
	cli := makeRichL1AndXRayClient()
	st := NewStore(cli)
	st.RefreshAll()

	tv, err := uitest.NewTestView(func(c *ui.Ctx) {
		RenderView(c, st)
	}, uitest.TestViewOptions{Width: 920, Height: 680, Scale: 1, Backend: "software"})
	if err != nil {
		t.Fatalf("NewTestView: %v", err)
	}
	defer tv.Close()
	tv.Harness.SetAccessibility(true)
	tv.Settle(90)

	// Left lens: L2 -> L1 -> L2.
	xrayClickTestID(t, tv, "devtools-lens-l1")
	if st.ActiveLens.Peek() != LensL1 {
		t.Fatalf("expected ActiveLens=LensL1, got %v", st.ActiveLens.Peek())
	}
	if _, ok := xrayFindByTestID(tv, "devtools-lens-l1-open-tab"); !ok {
		t.Fatal("expected devtools-lens-l1-open-tab inside L1 left lens")
	}
	xrayClickTestID(t, tv, "devtools-lens-l2")
	if st.ActiveLens.Peek() != LensL2 {
		t.Fatalf("expected ActiveLens=LensL2, got %v", st.ActiveLens.Peek())
	}

	// Select node #2 and inspect its right-pane L1 sub-tab.
	st.SelectNode(2)
	tv.Settle(30)
	xrayClickTestID(t, tv, "devtools-insp-tab-l1")
	if _, ok := xrayFindByTestID(tv, "devtools-insp-open-l1"); !ok {
		t.Fatal("expected devtools-insp-open-l1 button inside node inspector L1 sub-tab")
	}
	xrayClickTestID(t, tv, "devtools-insp-open-l1")
	if st.ActiveTab.Peek() != TabL1 {
		t.Fatalf("expected inspector L1 deep-link to activate TabL1, got %v", st.ActiveTab.Peek())
	}
}

func TestPerfTimelineInteractiveZoomPanAndInlineJankWaterfall(t *testing.T) {
	t.Parallel()
	cli := makeRichL1AndXRayClient()
	st := NewStore(cli)
	st.RefreshAll()
	st.ActiveTab.Set(TabPerf)

	tv, err := uitest.NewTestView(func(c *ui.Ctx) {
		RenderView(c, st)
	}, uitest.TestViewOptions{Width: 920, Height: 1080, Scale: 1, Backend: "software"})
	if err != nil {
		t.Fatalf("NewTestView: %v", err)
	}
	defer tv.Close()
	tv.Harness.SetAccessibility(true)
	tv.Settle(90)

	// 1. Wheel zoom in on TimelineChart -> decreases Span below 120 and clears FollowLive.
	chartNode, ok := xrayFindByTestID(tv, "perf-frame-histogram")
	if !ok {
		t.Fatal("expected perf-frame-histogram")
	}
	beforeSpan := st.TimelineViewport.Peek().Span
	cx := chartNode.Bounds.X + chartNode.Bounds.W*0.5
	cy := chartNode.Bounds.Y + chartNode.Bounds.H*0.5
	tv.SendEvent(input.SurfaceEvent{Kind: input.PointerMove, X: cx, Y: cy})
	tv.SendEvent(input.SurfaceEvent{Kind: input.PointerScroll, X: cx, Y: cy, DY: 120})
	tv.Settle(30)
	afterVP := st.TimelineViewport.Peek()
	if !(afterVP.Span < beforeSpan) || afterVP.FollowLive {
		t.Fatalf("expected wheel zoom to reduce Span (<%v) and clear FollowLive, got %+v", beforeSpan, afterVP)
	}

	// 2. Drag-to-pan across TimelineChart shifts Start left.
	beforeStart := afterVP.Start
	tv.SendEvent(input.SurfaceEvent{Kind: input.PointerDown, X: cx - 40, Y: cy, Button: 0, Clicks: 1})
	tv.SendEvent(input.SurfaceEvent{Kind: input.PointerMove, X: cx + 40, Y: cy})
	tv.SendEvent(input.SurfaceEvent{Kind: input.PointerUp, X: cx + 40, Y: cy, Button: 0})
	tv.Settle(30)
	if !(st.TimelineViewport.Peek().Start < beforeStart) {
		t.Fatalf("expected right drag to pan Start earlier (<%v), got %+v", beforeStart, st.TimelineViewport.Peek())
	}

	// 3. Click first jank card (#136) -> inline waterfall expands directly beneath card #136 (and above card #999!).
	card136, ok := xrayFindByTestID(tv, "perf-jank-card-136")
	if !ok {
		t.Fatal("expected perf-jank-card-136")
	}
	xrayClickNode(t, tv, card136)
	if st.SelectedJankSeq.Peek() != 136 {
		t.Fatalf("expected SelectedJankSeq=136, got %d", st.SelectedJankSeq.Peek())
	}
	wf, ok := xrayFindByTestID(tv, "perf-jank-waterfall")
	if !ok {
		t.Fatal("expected inline perf-jank-waterfall after clicking card #136")
	}
	card136After, _ := xrayFindByTestID(tv, "perf-jank-card-136")
	card999After, ok := xrayFindByTestID(tv, "perf-jank-card-999")
	if !ok {
		t.Fatal("expected second jank card #999")
	}
	if wf.Bounds.Y < card136After.Bounds.Y+card136After.Bounds.H-1 {
		t.Fatalf("expected waterfall (Y=%v) below clicked card #136 (bottom=%v)", wf.Bounds.Y, card136After.Bounds.Y+card136After.Bounds.H)
	}
	if wf.Bounds.Y+wf.Bounds.H > card999After.Bounds.Y+1 {
		t.Fatalf("expected inline waterfall (bottom=%v) strictly ABOVE subsequent card #999 (Y=%v)", wf.Bounds.Y+wf.Bounds.H, card999After.Bounds.Y)
	}

	// 4. Deep-link from inline waterfall to L1 Runtime.
	xrayClickTestID(t, tv, "perf-waterfall-l1")
	if st.ActiveTab.Peek() != TabL1 {
		t.Fatalf("expected perf-waterfall-l1 to switch to TabL1, got %v", st.ActiveTab.Peek())
	}
}

func TestAllFiveTabsResponsiveZeroAuditAndIdleAcross300to960(t *testing.T) {
	t.Parallel()
	cli := makeRichL1AndXRayClient()
	st := NewStore(cli)
	st.RefreshAll()
	st.SelectNode(2)
	st.SelectJank(999)

	sizes := []struct {
		name string
		w, h int
	}{
		{"300x600", 300, 600},
		{"360x640", 360, 640},
		{"480x700", 480, 700},
		{"680x720", 680, 720},
		{"960x700", 960, 700},
	}

	for _, sz := range sizes {
		sz := sz
		t.Run(sz.name, func(t *testing.T) {
			tv, err := uitest.NewTestView(func(c *ui.Ctx) {
				RenderView(c, st)
			}, uitest.TestViewOptions{Width: sz.w, Height: sz.h, Scale: 1, Backend: "software"})
			if err != nil {
				t.Fatalf("NewTestView: %v", err)
			}
			defer tv.Close()
			tv.Harness.SetAccessibility(true)

			for _, tab := range workbenchTabs {
				st.ActiveTab.Set(tab)
				tv.Settle(90)

				layoutRes := tv.View.Dev().AuditLayout()
				if len(layoutRes.Issues) > 0 {
					t.Fatalf("[%s/%s] DevAuditLayout issues: %+v", sz.name, tab, layoutRes.Issues)
				}
				idleRes := tv.View.Dev().AuditIdle()
				if !idleRes.Idle || idleRes.ActiveMotions != 0 || idleRes.PendingScopes != 0 {
					t.Fatalf("[%s/%s] DevAuditIdle not idle: %+v", sz.name, tab, idleRes)
				}
			}
			_ = control.TimelineViewport{}
			_ = time.Millisecond
		})
	}
}

func TestPerfTimelineRangeSelectionAndExportJSON(t *testing.T) {
	t.Parallel()
	cli := makeRichL1AndXRayClient()
	st := NewStore(cli)
	var exported string
	st.OnCopyText = func(txt string) {
		exported = txt
	}
	st.RefreshAll()
	st.ActiveTab.Set(TabPerf)

	tv, err := uitest.NewTestView(func(c *ui.Ctx) {
		RenderView(c, st)
	}, uitest.TestViewOptions{Width: 920, Height: 1080, Scale: 1, Backend: "software"})
	if err != nil {
		t.Fatalf("NewTestView: %v", err)
	}
	defer tv.Close()
	tv.Harness.SetAccessibility(true)
	tv.Settle(90)

	// Switch timeline tool to Select and verify store state.
	xrayClickTestID(t, tv, "perf-tool-select")
	if st.TimelineTool.Peek() != control.TimelineDragSelect {
		t.Fatalf("expected TimelineTool=TimelineDragSelect, got %v", st.TimelineTool.Peek())
	}

	// Drag across the histogram to create a range selection.
	chartNode, ok := xrayFindByTestID(tv, "perf-frame-histogram")
	if !ok {
		t.Fatal("expected perf-frame-histogram")
	}
	x0 := chartNode.Bounds.X + chartNode.Bounds.W*0.25
	x1 := chartNode.Bounds.X + chartNode.Bounds.W*0.75
	yMid := chartNode.Bounds.Y + chartNode.Bounds.H*0.60
	tv.SendEvent(input.SurfaceEvent{Kind: input.PointerDown, X: x0, Y: yMid, Button: 0, Clicks: 1})
	tv.SendEvent(input.SurfaceEvent{Kind: input.PointerMove, X: x1, Y: yMid})
	tv.SendEvent(input.SurfaceEvent{Kind: input.PointerUp, X: x1, Y: yMid, Button: 0})
	tv.Settle(30)

	if !st.TimelineSelection.Peek().Active {
		t.Fatalf("expected TimelineSelection.Active=true after drag select, got %+v", st.TimelineSelection.Peek())
	}
	if _, ok := xrayFindByTestID(tv, "perf-selection-bar"); !ok {
		t.Fatal("expected perf-selection-bar to appear when selection is active")
	}

	// Zoom to the selected slice.
	beforeZoom := st.TimelineViewport.Peek().Span
	xrayClickTestID(t, tv, "perf-sel-zoom")
	vp := st.TimelineViewport.Peek()
	st.mu.RLock()
	totalFrames := float64(len(st.Frames))
	st.mu.RUnlock()
	if !(vp.Span < beforeZoom && vp.Span < totalFrames) || vp.FollowLive {
		t.Fatalf("expected perf-sel-zoom to narrow Span (<%v, <%v) and clear FollowLive, got %+v", beforeZoom, totalFrames, vp)
	}

	// Export JSON and verify valid JSON payload + toast banner.
	xrayClickTestID(t, tv, "perf-export-json")
	if exported == "" || !json.Valid([]byte(exported)) {
		t.Fatalf("expected valid exported JSON, got %q", exported)
	}
	if _, ok := xrayFindByTestID(tv, "devtools-toast-banner"); !ok {
		t.Fatal("expected devtools-toast-banner after exporting JSON")
	}

	// Clear selection and verify clean layout + idle audit.
	xrayClickTestID(t, tv, "perf-sel-clear")
	tv.Settle(90)
	if st.TimelineSelection.Peek().Active {
		t.Fatalf("expected TimelineSelection.Active=false after perf-sel-clear, got %+v", st.TimelineSelection.Peek())
	}
	if issues := tv.View.Dev().AuditLayout().Issues; len(issues) > 0 {
		t.Fatalf("DevAuditLayout issues: %+v", issues)
	}
	if idle := tv.View.Dev().AuditIdle(); !idle.Idle {
		t.Fatalf("DevAuditIdle not idle: %+v", idle)
	}
}

func TestCrossPaneJumpFocusSpotlightAndBackNavigation(t *testing.T) {
	t.Parallel()
	cli := makeRichL1AndXRayClient()
	st := NewStore(cli)
	st.RefreshAll()
	st.ActiveTab.Set(TabPerf)

	tv, err := uitest.NewTestView(func(c *ui.Ctx) {
		RenderView(c, st)
	}, uitest.TestViewOptions{Width: 920, Height: 1080, Scale: 1, Backend: "software"})
	if err != nil {
		t.Fatalf("NewTestView: %v", err)
	}
	defer tv.Close()
	tv.Harness.SetAccessibility(true)
	tv.Settle(90)

	// Open inline waterfall and jump to L1 Runtime.
	xrayClickTestID(t, tv, "perf-jank-card-136")
	xrayClickTestID(t, tv, "perf-waterfall-l1")

	if st.ActiveTab.Peek() != TabL1 {
		t.Fatalf("expected ActiveTab=TabL1, got %v", st.ActiveTab.Peek())
	}
	if jf := st.JumpFocus.Peek(); jf.TargetKey == "" && jf.SourceLabel == "" {
		t.Fatalf("expected JumpFocus active after cross-pane jump, got %+v", jf)
	}
	if _, ok := xrayFindByTestID(tv, "devtools-jump-banner"); !ok {
		t.Fatal("expected devtools-jump-banner to be visible after cross-pane jump")
	}

	// Check L1 section nav buttons keep layout clean and idle.
	xrayClickTestID(t, tv, "devtools-l1-nav-l1-pacer")
	xrayClickTestID(t, tv, "devtools-l1-nav-l1-motion")
	tv.Settle(90)
	if issues := tv.View.Dev().AuditLayout().Issues; len(issues) > 0 {
		t.Fatalf("DevAuditLayout issues on L1 nav: %+v", issues)
	}
	if idle := tv.View.Dev().AuditIdle(); !idle.Idle {
		t.Fatalf("DevAuditIdle not idle on L1 nav: %+v", idle)
	}

	// Jump back to Perf tab and verify JumpFocus cleared.
	xrayClickTestID(t, tv, "devtools-jump-back")
	tv.Settle(30)
	if st.ActiveTab.Peek() != TabPerf {
		t.Fatalf("expected devtools-jump-back to return to TabPerf, got %v", st.ActiveTab.Peek())
	}
	if jf := st.JumpFocus.Peek(); jf.TargetKey != "" || jf.SourceLabel != "" {
		t.Fatalf("expected JumpFocus cleared after devtools-jump-back, got %+v", jf)
	}
	if _, ok := xrayFindByTestID(tv, "devtools-jump-banner"); ok {
		t.Fatal("expected devtools-jump-banner to disappear after devtools-jump-back")
	}
}

func TestScrubberExitBannerAndEnlargedSlider(t *testing.T) {
	t.Parallel()
	cli := makeRichL1AndXRayClient()
	st := NewStore(cli)
	st.RefreshAll()
	st.ActiveTab.Set(TabPerf)

	tv, err := uitest.NewTestView(func(c *ui.Ctx) {
		RenderView(c, st)
	}, uitest.TestViewOptions{Width: 920, Height: 1080, Scale: 1, Backend: "software"})
	if err != nil {
		t.Fatalf("NewTestView: %v", err)
	}
	defer tv.Close()
	tv.Harness.SetAccessibility(true)
	tv.Settle(90)

	// Switch to Scrubber subtab and ensure a capture is active.
	xrayClickTestID(t, tv, "perf-subtab-scrubber")
	xrayClickTestID(t, tv, "perf-capture-now")

	slider, ok := xrayFindByTestID(tv, "perf-prim-scrubber")
	if !ok {
		t.Fatal("expected perf-prim-scrubber slider")
	}
	if slider.Bounds.H < 16 {
		t.Fatalf("expected enlarged slider thumb height >= 16px, got %.1f", slider.Bounds.H)
	}
	var sliderRoot ui.DevNodeInfo
	for _, n := range tv.View.Dev().TreeSnapshot() {
		if n.ID == slider.Parent {
			sliderRoot = n
			break
		}
	}
	if sliderRoot.Bounds.H < 28 {
		t.Fatalf("expected enlarged slider root height >= 28px, got %.1f", sliderRoot.Bounds.H)
	}

	// Click near top edge (Y+3) outside the thin 6px visual rail to verify enlarged 28px hit target activates scrub.
	sx := sliderRoot.Bounds.X + sliderRoot.Bounds.W*0.40
	sy := sliderRoot.Bounds.Y + 3
	tv.SendEvent(input.SurfaceEvent{Kind: input.PointerDown, X: sx, Y: sy, Button: 0, Clicks: 1})
	tv.SendEvent(input.SurfaceEvent{Kind: input.PointerUp, X: sx, Y: sy, Button: 0})
	tv.Settle(30)

	if st.ScrubMaxPrim.Peek() < 0 {
		t.Fatalf("expected clicking top edge of enlarged slider to activate scrub (ScrubMaxPrim>=0), got %d", st.ScrubMaxPrim.Peek())
	}

	// Switch to Elements tab and verify global Scrub banner stays visible across tabs.
	xrayClickTestID(t, tv, "devtools-tab-elements")
	if _, ok := xrayFindByTestID(tv, "devtools-scrub-banner"); !ok {
		t.Fatal("expected devtools-scrub-banner to remain visible across tabs")
	}

	// Exit scrub via banner button and verify state + banner cleared.
	xrayClickTestID(t, tv, "devtools-scrub-exit-banner")
	tv.Settle(90)
	if st.ScrubMaxPrim.Peek() != -1 || st.ScrubMaxBatch.Peek() != -1 {
		t.Fatalf("expected scrub reset to (-1, -1), got (%d, %d)", st.ScrubMaxPrim.Peek(), st.ScrubMaxBatch.Peek())
	}
	if _, ok := xrayFindByTestID(tv, "devtools-scrub-banner"); ok {
		t.Fatal("expected devtools-scrub-banner to disappear after exit")
	}

	if issues := tv.View.Dev().AuditLayout().Issues; len(issues) > 0 {
		t.Fatalf("DevAuditLayout issues: %+v", issues)
	}
	if idle := tv.View.Dev().AuditIdle(); !idle.Idle {
		t.Fatalf("DevAuditIdle not idle: %+v", idle)
	}
}

func TestDevToolsZeroReflowOnFloatingBannersAndLiveUpdates(t *testing.T) {
	t.Parallel()
	cli := makeRichL1AndXRayClient()
	// Give frame 134 vs 135 distinct Wake / RebuiltScopes / RootRebuild flags to verify fixed breakdown height.
	if len(cli.frames) > 136 {
		cli.frames[134].Wake = 1 // WakeInput
		cli.frames[134].RebuiltScopes = 0
		cli.frames[134].RootRebuild = false
		cli.frames[135].Wake = 2 // WakeMotion
		cli.frames[135].RebuiltScopes = 14
		cli.frames[135].RootRebuild = true
	}

	st := NewStore(cli)
	st.RefreshAll()
	st.ActiveTab.Set(TabPerf)

	tv, err := uitest.NewTestView(func(c *ui.Ctx) {
		RenderView(c, st)
	}, uitest.TestViewOptions{Width: 920, Height: 900, Scale: 1, Backend: "software"})
	if err != nil {
		t.Fatalf("NewTestView: %v", err)
	}
	defer tv.Close()
	tv.Harness.SetAccessibility(true)
	tv.Settle(90)

	// 1. Floating banners (JumpFocus, Toast on Perf; Scrub, JumpFocus, Toast on Elements) must NEVER shift content Y.
	histBase, ok := xrayFindByTestID(tv, "perf-frame-histogram")
	if !ok {
		t.Fatal("missing perf-frame-histogram")
	}
	baseHistY := histBase.Bounds.Y

	st.JumpFocus.Set(JumpFocus{
		Tab:         TabPerf,
		SubView:     "timeline",
		TargetKey:   "jank-136",
		SourceLabel: "L1",
		BackTab:     TabL1,
		Rev:         1,
	})
	st.ToastMessage.Set("Exported trace JSON")
	tv.Settle(90)

	if _, ok := xrayFindByTestID(tv, "devtools-jump-banner"); !ok {
		t.Fatal("expected floating devtools-jump-banner")
	}
	if _, ok := xrayFindByTestID(tv, "devtools-toast-banner"); !ok {
		t.Fatal("expected floating devtools-toast-banner")
	}
	histWithBanners, ok := xrayFindByTestID(tv, "perf-frame-histogram")
	if !ok {
		t.Fatal("missing perf-frame-histogram with banners")
	}
	if histWithBanners.Bounds.Y != baseHistY {
		t.Fatalf("floating banners shifted perf-frame-histogram Y: base=%.1f withBanners=%.1f", baseHistY, histWithBanners.Bounds.Y)
	}

	// Clear banners back and verify histogram Y remains identical.
	st.ClearJumpFocus()
	st.ClearToast()
	tv.Settle(90)
	histCleared, _ := xrayFindByTestID(tv, "perf-frame-histogram")
	if histCleared.Bounds.Y != baseHistY {
		t.Fatalf("clearing banners shifted perf-frame-histogram Y: base=%.1f cleared=%.1f", baseHistY, histCleared.Bounds.Y)
	}

	// Verify Scrub + Jump + Toast floating banners on Elements leave devtools-node-tree Y untouched.
	xrayClickTestID(t, tv, "devtools-tab-elements")
	tv.Settle(60)
	treeBase, ok := xrayFindByTestID(tv, "devtools-node-tree")
	if !ok {
		t.Fatal("missing devtools-node-tree")
	}
	baseTreeY := treeBase.Bounds.Y
	st.ScrubMaxPrim.Set(12)
	st.JumpFocus.Set(JumpFocus{Tab: TabElements, TargetKey: "node:2", SourceLabel: "Perf", BackTab: TabPerf, Rev: 2})
	st.ToastMessage.Set("Captured L0 frame")
	tv.Settle(90)
	if _, ok := xrayFindByTestID(tv, "devtools-scrub-banner"); !ok {
		t.Fatal("expected floating devtools-scrub-banner on Elements")
	}
	treeWithBanners, _ := xrayFindByTestID(tv, "devtools-node-tree")
	if treeWithBanners.Bounds.Y != baseTreeY {
		t.Fatalf("floating banners shifted devtools-node-tree Y: base=%.1f withBanners=%.1f", baseTreeY, treeWithBanners.Bounds.Y)
	}
	st.ScrubMaxPrim.Set(-1)
	st.ScrubMaxBatch.Set(-1)
	st.ClearJumpFocus()
	st.ClearToast()
	xrayClickTestID(t, tv, "devtools-tab-perf")
	tv.Settle(90)
	histCleared, _ = xrayFindByTestID(tv, "perf-frame-histogram")

	// 2. Perf hover across histogram bars with differing Wake/Scopes/RootRebuild must not shift jank cards below.
	jankBase, ok := xrayFindByTestID(tv, "perf-jank-card-136")
	if !ok {
		t.Fatal("missing perf-jank-card-136")
	}
	baseJankY := jankBase.Bounds.Y
	for _, frac := range []float64{0.2, 0.5, 0.85, 0.96} {
		tv.SendEvent(input.SurfaceEvent{
			Kind: input.PointerMove,
			X:    histCleared.Bounds.X + histCleared.Bounds.W*frac,
			Y:    histCleared.Bounds.Y + histCleared.Bounds.H*0.5,
		})
		tv.Settle(30)
		jc, ok := xrayFindByTestID(tv, "perf-jank-card-136")
		if !ok {
			t.Fatal("missing perf-jank-card-136 during hover sweep")
		}
		if jc.Bounds.Y != baseJankY {
			t.Fatalf("hovering histogram at frac=%.2f shifted perf-jank-card-136 Y: base=%.1f got=%.1f", frac, baseJankY, jc.Bounds.Y)
		}
	}

	// 3. L1 live status light toggles (Focused, MotionActive, FullDamage, DirtyBits) must produce 0px reflow.
	xrayClickTestID(t, tv, "devtools-tab-l1")
	tv.Settle(90)
	jankBtnBase, ok := xrayFindByTestID(tv, "devtools-l1-open-jank")
	if !ok {
		t.Fatal("missing devtools-l1-open-jank")
	}
	baseL1JankY := jankBtnBase.Bounds.Y

	for _, step := range []struct {
		focused bool
		motion  bool
		fullDmg bool
		dirty   []string
	}{
		{false, false, true, []string{"tree", "layout", "paint", "compositor"}},
		{true, true, false, nil},
		{false, true, true, []string{"dirty"}},
	} {
		cli.l1.Surface.Focused = step.focused
		cli.l1.Pacer.MotionActive = step.motion
		cli.l1.Scene.FullDamage = step.fullDmg
		cli.l1.Surface.DirtyBits = step.dirty
		_ = st.RefreshL1()
		tv.Settle(90)

		jankBtnCur, ok := xrayFindByTestID(tv, "devtools-l1-open-jank")
		if !ok {
			t.Fatal("missing devtools-l1-open-jank after L1 update")
		}
		if jankBtnCur.Bounds.Y != baseL1JankY {
			t.Fatalf("L1 live state update shifted devtools-l1-open-jank Y: base=%.1f got=%.1f", baseL1JankY, jankBtnCur.Bounds.Y)
		}
	}

	// 4. Controls DevSwitch toggles must animate smoothly and settle cleanly with 0 layout audit issues.
	xrayClickTestID(t, tv, "devtools-tab-controls")
	tv.Settle(90)
	for _, switchID := range []string{"devtools-env-dark", "devtools-env-rtl", "devtools-overlay-audit-outlines"} {
		xrayClickTestID(t, tv, switchID)
		tv.Settle(90)
	}
	if issues := tv.View.Dev().AuditLayout().Issues; len(issues) > 0 {
		t.Fatalf("DevAuditLayout issues after DevSwitch toggles: %+v", issues)
	}
	if idle := tv.View.Dev().AuditIdle(); !idle.Idle {
		t.Fatalf("DevAuditIdle not idle after DevSwitch toggles: %+v", idle)
	}
}

func TestUnderlineTabAndStatusLightIndependentSprings(t *testing.T) {
	t.Parallel()
	cli := makeRichL1AndXRayClient()
	st := NewStore(cli)
	st.RefreshAll()
	st.ActiveTab.Set(TabVault)

	tv, err := uitest.NewTestView(func(c *ui.Ctx) {
		RenderView(c, st)
	}, uitest.TestViewOptions{Width: 920, Height: 700, Scale: 1, Backend: "software"})
	if err != nil {
		t.Fatalf("NewTestView: %v", err)
	}
	defer tv.Close()
	tv.Harness.SetAccessibility(true)
	tv.Settle(90)

	w, h, rgba := tv.Readback()
	px := func(x, y float64) [4]byte {
		ix, iy := int(x), int(y)
		if ix < 0 || iy < 0 || ix >= w || iy >= h {
			return [4]byte{}
		}
		i := (iy*w + ix) * 4
		return [4]byte{rgba[i], rgba[i+1], rgba[i+2], rgba[i+3]}
	}

	// Compare the 2px bottom underline bar of each tab against the ColChrome header baseline pixel.
	hdrBG := px(4, float64(HeaderH-2))
	vaultTab, ok := xrayFindByTestID(tv, "devtools-tab-vault")
	if !ok {
		t.Fatal("missing devtools-tab-vault")
	}
	vaultBar := px(vaultTab.Bounds.X+vaultTab.Bounds.W*0.5, vaultTab.Bounds.Y+vaultTab.Bounds.H-1)
	if vaultBar[2] <= hdrBG[2]+20 {
		t.Fatalf("expected active devtools-tab-vault underline to show accent blue tint vs chrome bg %v, got %v", hdrBG, vaultBar)
	}

	for _, inactiveTID := range []string{"devtools-tab-elements", "devtools-tab-l1", "devtools-tab-perf", "devtools-tab-controls"} {
		tabNode, ok := xrayFindByTestID(tv, inactiveTID)
		if !ok {
			t.Fatalf("missing %s", inactiveTID)
		}
		barPx := px(tabNode.Bounds.X+tabNode.Bounds.W*0.5, tabNode.Bounds.Y+tabNode.Bounds.H-1)
		if barPx != hdrBG {
			t.Fatalf("expected inactive %s underline to be hidden (match header bg %v), got %v", inactiveTID, hdrBG, barPx)
		}
	}

	// Verify L1 status lights animate independently: Focused=true, MotionActive=false, FullDamage=true, Dirty=false.
	cli.l1.Surface.Focused = true
	cli.l1.Pacer.MotionActive = false
	cli.l1.Scene.FullDamage = true
	cli.l1.Surface.DirtyBits = nil
	_ = st.RefreshL1()
	xrayClickTestID(t, tv, "devtools-tab-l1")
	tv.Settle(90)

	w, h, rgba = tv.Readback()
	focusL, ok1 := xrayFindByTestID(tv, "devtools-l1-light-focus")
	motionL, ok2 := xrayFindByTestID(tv, "devtools-l1-light-motion")
	fullL, ok3 := xrayFindByTestID(tv, "devtools-l1-light-fulldmg")
	dirtyL, ok4 := xrayFindByTestID(tv, "devtools-l1-light-dirty")
	if !ok1 || !ok2 || !ok3 || !ok4 {
		t.Fatalf("missing L1 status lights: ok=(%v,%v,%v,%v)", ok1, ok2, ok3, ok4)
	}
	sampleRightBG := func(n ui.DevNodeInfo) [4]byte {
		return px(n.Bounds.X+n.Bounds.W-3, n.Bounds.Y+n.Bounds.H*0.5)
	}
	focBG := sampleRightBG(focusL)
	motBG := sampleRightBG(motionL)
	fdmBG := sampleRightBG(fullL)
	drtBG := sampleRightBG(dirtyL)
	if focBG == motBG || fdmBG == drtBG || motBG != drtBG {
		t.Fatalf("expected distinct active vs inactive L1 status light backgrounds (Focus=%v Motion=%v FullDmg=%v Dirty=%v)", focBG, motBG, fdmBG, drtBG)
	}
}
