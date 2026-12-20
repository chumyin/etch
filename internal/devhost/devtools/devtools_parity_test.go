package devtools

import (
	"fmt"
	"slices"
	"testing"
	"time"

	"ekesti.dev/etch/gfx/geom"
	"ekesti.dev/etch/internal/rt"
	"ekesti.dev/etch/internal/rt/probe"
	"ekesti.dev/etch/internal/rt/probe/ctl"
	"ekesti.dev/etch/internal/os/input"
	"ekesti.dev/etch/internal/uibridge"
	"ekesti.dev/etch/ui"
)

func newRichParityStore() (*Store, *mockDevClient) {
	items := make([]ctl.FrameCaptureItem, 56)
	for i := range items {
		nodeID := uint64(2)
		if i%2 == 1 {
			nodeID = 3
		}
		items[i] = ctl.FrameCaptureItem{
			Index:   i,
			Kind:    "rect",
			Aux:     uint16(i % 4),
			ClipIdx: 0,
			XFIdx:   0,
			NodeID:  nodeID,
			Bounds:  ctl.Rect{X: 16 + float32(i%4)*24, Y: float32(i) * 14, W: 180, H: 24},
			Opacity: 1,
		}
	}

	frames := make([]probe.FrameRecord, 36)
	for i := range frames {
		seq := uint64(100 + i)
		tot := time.Duration(3_200_000+(i%5)*900_000) * time.Nanosecond
		if i == 18 {
			tot = 19_400_000 * time.Nanosecond
		}
		var phases [probe.PhaseCount]time.Duration
		phases[probe.PhaseBuild] = tot / 4
		phases[probe.PhaseLayout] = tot / 4
		phases[probe.PhaseCompile] = tot / 5
		phases[probe.PhaseGPUEncode] = tot / 5
		phases[probe.PhaseGPUPresent] = tot / 10
		frames[i] = probe.FrameRecord{
			Seq:    seq,
			Frame:  seq,
			Total:  tot,
			Phases: phases,
			Draws:  uint32(1 + i/14),
		}
	}

	cli := &mockDevClient{
		caps: ctl.Capabilities{
			LiveHost:      true,
			AttachedPanel: true,
			FrameCapture:  true,
			ExplainPixel:  true,
			StateVault:    true,
		},
		resp: map[string]any{
			"tree": []ui.DevNodeInfo{
				{
					ID:           1,
					Kind:         "Col",
					Bounds:       geom.RectF{X: 0, Y: 0, W: 960, H: 640},
					ScreenBounds: geom.RectF{X: 0, Y: 0, W: 960, H: 640},
					VisibleRect:  geom.RectF{X: 0, Y: 0, W: 960, H: 640},
					ScopeID:      1,
					SegmentID:    10,
					LayerID:      1,
					Visible:      true,
					FlexDir:      "Col",
					MainAlign:    "Start",
					CrossAlign:   "Stretch",
					Clip:         "rect",
					HasBg:        true,
					BgHex:        "#14161D",
					Opacity:      1,
					ChildCount:   2,
					RebuildCount: 2,
				},
				{
					ID:           2,
					Parent:       1,
					Kind:         "Row",
					TestID:       "card-header",
					Text:         "Metric Card Header",
					Bounds:       geom.RectF{X: 16, Y: 16, W: 320, H: 48},
					ScreenBounds: geom.RectF{X: 16, Y: 16, W: 320, H: 48},
					VisibleRect:  geom.RectF{X: 16, Y: 16, W: 320, H: 48},
					Pad:          [4]float32{8, 12, 8, 12},
					Border:       [4]float32{1, 1, 1, 1},
					Radius:       [4]float32{8, 8, 8, 8},
					Gap:          8,
					ScopeID:      2,
					SegmentID:    11,
					LayerID:      1,
					Visible:      true,
					FlexDir:      "Row",
					MainAlign:    "Between",
					CrossAlign:   "Center",
					HasBg:        true,
					BgHex:        "#1E2230",
					Opacity:      0.95,
					ChildCount:   1,
					RebuildCount: 3,
				},
				{
					ID:           3,
					Parent:       2,
					Kind:         "Text",
					TestID:       "metric-title",
					Text:         "4,820 active users",
					RoleName:     "text",
					Label:        "Active Users",
					Bounds:       geom.RectF{X: 28, Y: 26, W: 180, H: 20},
					ScreenBounds: geom.RectF{X: 28, Y: 26, W: 180, H: 20},
					VisibleRect:  geom.RectF{X: 28, Y: 26, W: 180, H: 20},
					ScopeID:      2,
					SegmentID:    12,
					Visible:      true,
					Opacity:      1,
				},
			},
			"token list": TokenSnapshot{
				Colors: []string{"bg.accent", "text.primary"},
				Floats: []string{"space.md", "radius.card"},
			},
			"node override": ctl.NodeOverrideResult{
				Active: []ctl.NodeOverridePatch{{NodeID: 2}},
			},
			ctl.CmdWarnings: ctl.DevWarningsResult{
				Total:    1,
				Warnings: []ctl.DevDiagnostic{{Severity: "warn", Code: "clip", Message: "Overflow clip", NodeID: 2}},
			},
			ctl.CmdAudit + " layout": ctl.AuditLayoutResult{
				NodeCount: 3,
				Issues:    []ctl.LayoutIssue{{Kind: "parent_overflow", NodeID: 2, TestID: "card-header", Detail: "sample overflow"}},
			},
			ctl.CmdAudit + " idle":   ctl.AuditIdleResult{Idle: true, ActiveChannels: 0},
			ctl.CmdAudit + " parity": ctl.AuditParityResult{OK: true, Backend: "metal", MaxDelta: 0},
			ctl.CmdInput + " --limit=32": ctl.ExplainInputResult{
				Events: []ctl.InputEventRecord{{Seq: 4, Kind: "pointer_down", Outcome: "handled", TargetNodeID: 2}},
			},
			ctl.CmdL1: ctl.L1Bundle{
				Surface: ctl.L1SurfaceInfo{
					FrameSeq:       135,
					Viewport:       [2]int{1920, 1280},
					DIPViewport:    ctl.Rect{W: 960, H: 640},
					Scale:          2,
					Visible:        true,
					Focused:        true,
					ResidencyTier:  "active",
					LastWakeReason: "input",
					DirtyBits:      []string{"render"},
					ActiveTimers:   []ctl.L1TimerInfo{{ID: 1, Name: "caret", RepeatMS: 500, NextFireMS: 220}},
				},
				Pacer: ctl.L1PacerInfo{TargetHz: 120, P95NS: 3_100_000, SafetyMarginNS: 900_000, MotionActive: true, Frames: 135},
				Channels: []ctl.L1MotionTrack{
					{Kind: "spring", Slot: 2, Gen: 1, Active: true, Value: 0.7, Target: 1.0, Velocity: 1.8},
					{Kind: "scroll", Slot: 4, Gen: 1, Active: false, Value: 24, Target: 24},
				},
				Hit: ctl.L1HitInfo{
					RegionCount:   24,
					Hovered:       2,
					Focused:       3,
					HasPointerPos: true,
					PointerX:      44,
					PointerY:      32,
				},
				Probe: ctl.L1ProbeInfo{
					Enabled:      true,
					TotalFrames:  135,
					Wakeups:      30,
					TotalP50NS:   2_200_000,
					TotalP95NS:   4_400_000,
					WakeInput:    12,
					WakeMotion:   10,
					WakeDirty:    8,
					JankCount:    1,
					Attributions: []ctl.L1ScopeAttribution{{Frame: 135, ScopeID: 2, Reason: "state"}},
				},
				SceneStore: &ctl.SceneStoreStats{Segments: 16, OrderLen: 16, StoreVersion: 135, DirtyItemRange: 2},
				Telemetry: &ctl.RenderTelemetry{
					ItemCount:         56,
					ParamCount:        18,
					TransformCount:    6,
					ClipCount:         4,
					GlyphRunCount:     14,
					ActiveChannels:    1,
					ActiveInteractiveLeases: 1,
					BufferAgeHits:     132,
					MemorylessDepth:   1,
					ScratchRTBytes:    65536,
					SnapshotBuildNS:   320_000,
				},
			},
			ctl.CmdXray: ctl.XrayBundle{
				Backend:  "metal",
				Surfaces: 1,
				Passes: []ctl.RDGPassSummary{
					{Index: 0, Kind: "main_render", SpanStart: 0, SpanCount: 4, TargetW: 1920, TargetH: 1280, Memoryless: true},
				},
				Telemetry: ctl.RenderTelemetry{
					ItemCount:      56,
					ParamCount:     18,
					TransformCount: 6,
					ClipCount:      4,
					GlyphRunCount:  14,
				},
			},
			"frames --limit=240": frames,
			ctl.CmdJank + " bundle --limit=64": ctl.JankBundleResult{
				ThresholdMS: 8.33,
				Frames: []ctl.JankFrameEntry{
					{
						Seq:         118,
						Frame:       118,
						TotalNS:     19_400_000,
						LayoutNS:    6_200_000,
						CompileNS:   5_100_000,
						RenderNS:    4_800_000,
						BuildNS:     1_500_000,
						PrimCount:   82,
						WakeReason:  "resize",
						ScopeIDs:    []uint32{2},
					},
				},
			},
			ctl.CmdCapture + " list": []ctl.FrameCaptureSummary{
				{CaptureID: 1, FrameSeq: 135, ItemCount: len(items), SpanCount: 4},
			},
			ctl.CmdXray + " dump": ctl.FrameCaptureDump{
				Summary: ctl.FrameCaptureSummary{CaptureID: 1, FrameSeq: 135, ItemCount: len(items), SpanCount: 4},
				Items:   items,
			},
			ctl.CmdPixel + " 120 80": ctl.ExplainPixelResult{
				X: 120, Y: 80, RGBA: [4]uint8{56, 143, 235, 255},
				Primitives: []ctl.PixelPrimHit{{Index: 0, Kind: "rect", NodeID: 2}},
			},
			ctl.CmdVault + " list": map[string]any{"keys": []string{"counter", "route", "theme"}, "total_bytes": 192},
			"env":                   EnvState{Dark: true, Scale: 2},
			"motion":                MotionClockState{Paused: false, TimeScale: 1.0, MotionActive: true, TotalTracks: 2, ActiveTracks: 1},
			ctl.CmdTasks: ctl.TasksResult{
				ActiveCount: 1,
				History:     []ctl.TaskInfo{{ID: 1, Key: "sync", ScopeID: 2, Status: "running"}},
			},
			ctl.CmdProbe + " overlay": map[string]any{"overlay": "none"},
		},
	}

	st := NewStore(cli)
	if err := st.RefreshAll(); err != nil {
		panic(fmt.Sprintf("RefreshAll failed: %v", err))
	}
	st.SelectNode(2)
	return st, cli
}

func findTreeNodeByTestID(view *ui.Root, testID string) (ui.DevNodeInfo, bool) {
	for _, n := range view.Dev().TreeSnapshot() {
		if n.TestID == testID {
			return n, true
		}
	}
	return ui.DevNodeInfo{}, false
}

func clickNodeCenter(view *ui.Root, n ui.DevNodeInfo, tick *time.Duration) {
	cx := n.Bounds.X + n.Bounds.W*0.5
	cy := n.Bounds.Y + n.Bounds.H*0.5
	*tick += 16 * time.Millisecond
	uibridge.DispatchEvent(view, input.SurfaceEvent{Kind: input.PointerMove, X: cx, Y: cy, Timestamp: *tick})
	*tick += 16 * time.Millisecond
	uibridge.DispatchEvent(view, input.SurfaceEvent{Kind: input.PointerDown, X: cx, Y: cy, Button: 0, Buttons: 1, Clicks: 1, Timestamp: *tick})
	*tick += 16 * time.Millisecond
	uibridge.DispatchEvent(view, input.SurfaceEvent{Kind: input.PointerUp, X: cx, Y: cy, Button: 0, Buttons: 0, Clicks: 1, Timestamp: *tick})
}

func TestAllTabsAndSubTabsZeroAuditIssues(t *testing.T) {
	st, _ := newRichParityStore()
	sr, err := rt.NewOffscreenRenderer("software", 1040, 680, 1)
	if err != nil {
		t.Fatalf("NewOffscreenRenderer: %v", err)
	}
	defer sr.Destroy()

	view := uibridge.NewHeadlessView(sr, 1040, 680, 1, func(c *ui.Ctx) {
		RenderView(c, st)
	}, ui.RootOpts{}).(*ui.Root)
	defer view.Detach()

	tick := 16 * time.Millisecond

	// Elements x all Lenses.
	st.ActiveTab.Set(TabElements)
	for _, lens := range []TreeLens{LensL2, LensL1, LensL0} {
		st.ActiveLens.Set(lens)
		renderTestViewPass(t, view, "elements-lens-"+string(lens))
	}
	st.ActiveLens.Set(LensL2)
	renderTestViewPass(t, view, "elements-back-l2")

	// Elements x all Inspector sub-tabs via click.
	for _, sub := range inspSubOrder {
		tabNode, ok := findTreeNodeByTestID(view, inspSubTestID(sub))
		if !ok {
			t.Fatalf("missing inspector sub-tab node %q", inspSubTestID(sub))
		}
		clickNodeCenter(view, tabNode, &tick)
		renderTestViewPass(t, view, "elements-insp-"+string(sub))
	}

	// L1 tab.
	st.ActiveTab.Set(TabL1)
	renderTestViewPass(t, view, "tab-l1")

	// Perf x all 7 sub-views.
	st.ActiveTab.Set(TabPerf)
	for _, sub := range perfSubTabs {
		st.PerfSubView.Set(sub)
		renderTestViewPass(t, view, "perf-"+sub)
	}

	// Controls & Vault.
	st.ActiveTab.Set(TabControls)
	renderTestViewPass(t, view, "tab-controls")
	st.ActiveTab.Set(TabVault)
	renderTestViewPass(t, view, "tab-vault")
}

func TestKitChartsColorPickerAndSlidersRenderItems(t *testing.T) {
	st, _ := newRichParityStore()
	sr, err := rt.NewOffscreenRenderer("software", 1040, 680, 1)
	if err != nil {
		t.Fatalf("NewOffscreenRenderer: %v", err)
	}
	defer sr.Destroy()

	view := uibridge.NewHeadlessView(sr, 1040, 680, 1, func(c *ui.Ctx) {
		RenderView(c, st)
	}, ui.RootOpts{}).(*ui.Root)
	defer view.Detach()

	tick := 16 * time.Millisecond

	// 1. TimelineChart in PerfSubTimeline.
	st.ActiveTab.Set(TabPerf)
	st.PerfSubView.Set("timeline")
	renderTestViewPass(t, view, "kit-timeline")
	histNode, ok := findTreeNodeByTestID(view, "perf-frame-histogram")
	if !ok || histNode.Bounds.W <= 0 || histNode.Bounds.H <= 0 {
		t.Fatalf("TimelineChart perf-frame-histogram missing or zero-sized: found=%v node=%+v", ok, histNode)
	}
	if items := uibridge.Surface(view).DevXrayBundle().Telemetry.ItemCount; items == 0 {
		t.Fatal("expected non-zero GPUScene items on TimelineChart view")
	}

	// 2. Dual Sliders in PerfSubScrubber.
	st.PerfSubView.Set("scrubber")
	renderTestViewPass(t, view, "kit-scrubber")
	scrubItems := uibridge.Surface(view).DevXrayBundle().Telemetry.ItemCount
	if scrubItems == 0 {
		t.Fatal("expected non-zero GPUScene items on PerfScrubber sliders")
	}
	if _, ok := findTreeNodeByTestID(view, "perf-scrub-prev-item"); !ok {
		t.Fatal("expected scrubber slider controls in tree")
	}

	// 3. Elements Styles: Sliders + open ColorPicker.
	st.ActiveTab.Set(TabElements)
	st.ActiveLens.Set(LensL2)
	renderTestViewPass(t, view, "kit-elements-styles-closed")
	if opNode, ok := findTreeNodeByTestID(view, "devtools-slider-opacity"); !ok || opNode.Bounds.W <= 0 {
		t.Fatalf("expected visible Opacity slider, ok=%v node=%+v", ok, opNode)
	}
	if radNode, ok := findTreeNodeByTestID(view, "devtools-slider-radius"); !ok || radNode.Bounds.W <= 0 {
		t.Fatalf("expected visible Radius slider, ok=%v node=%+v", ok, radNode)
	}
	baseItems := uibridge.Surface(view).DevXrayBundle().Telemetry.ItemCount

	// Open the inline ColorPicker by clicking the registered color token swatch button.
	tokBtn, ok := findTreeNodeByTestID(view, "devtools-token-color-bg.accent")
	if !ok {
		t.Fatal("missing devtools-token-color-bg.accent button to open ColorPicker")
	}
	clickNodeCenter(view, tokBtn, &tick)
	renderTestViewPass(t, view, "kit-elements-styles-picker-open")

	pickerNode, ok := findTreeNodeByTestID(view, "devtools-color-picker")
	if !ok || pickerNode.Bounds.W <= 0 || pickerNode.Bounds.H <= 0 {
		t.Fatalf("ColorPicker devtools-color-picker missing or collapsed when opened: ok=%v bounds=%+v", ok, pickerNode.Bounds)
	}
	openItems := uibridge.Surface(view).DevXrayBundle().Telemetry.ItemCount
	if openItems <= baseItems {
		t.Fatalf("expected open ColorPicker to add rendered GPUScene items: closed=%d open=%d", baseItems, openItems)
	}
}

func TestLensL0ScrollableAndWheelScrolls(t *testing.T) {
	st, _ := newRichParityStore()
	sr, err := rt.NewOffscreenRenderer("software", 840, 320, 1)
	if err != nil {
		t.Fatalf("NewOffscreenRenderer: %v", err)
	}
	defer sr.Destroy()

	view := uibridge.NewHeadlessView(sr, 840, 320, 1, func(c *ui.Ctx) {
		RenderView(c, st)
	}, ui.RootOpts{}).(*ui.Root)
	defer view.Detach()

	st.ActiveTab.Set(TabElements)
	st.ActiveLens.Set(LensL0)
	renderTestViewPass(t, view, "l0-constrained-viewport")

	scrollNode, ok := findTreeNodeByTestID(view, "devtools-l0-lens-scroll")
	if !ok {
		t.Fatal("missing devtools-l0-lens-scroll node")
	}
	if scrollNode.ContentH <= float32(scrollNode.Bounds.H) {
		t.Fatalf("expected LensL0 to overflow vertically with 56 items: contentH=%v boundsH=%v", scrollNode.ContentH, scrollNode.Bounds.H)
	}
	if scrollNode.ScrollY != 0 {
		t.Fatalf("initial ScrollY = %v, want 0", scrollNode.ScrollY)
	}

	cx := scrollNode.Bounds.X + scrollNode.Bounds.W*0.5
	cy := scrollNode.Bounds.Y + scrollNode.Bounds.H*0.5
	uibridge.DispatchEvent(view, input.SurfaceEvent{
		Kind:        input.PointerScroll,
		X:           cx,
		Y:           cy,
		DY:          180,
		Precise:     true,
		ScrollPhase: input.ScrollPhaseChanged,
		Timestamp:   32 * time.Millisecond,
	})
	if _, err := uibridge.StepFrame(view, 16*time.Millisecond, 48*time.Millisecond); err != nil {
		t.Fatalf("StepFrame 1 after L0 scroll: %v", err)
	}
	if _, err := uibridge.StepFrame(view, 16*time.Millisecond, 64*time.Millisecond); err != nil {
		t.Fatalf("StepFrame 2 after L0 scroll: %v", err)
	}

	afterScroll, ok := findTreeNodeByTestID(view, "devtools-l0-lens-scroll")
	if !ok {
		t.Fatal("missing devtools-l0-lens-scroll after wheel event")
	}
	if afterScroll.ScrollY <= 0 {
		t.Fatalf("expected LensL0 ScrollY > 0 after wheel scroll, got %v", afterScroll.ScrollY)
	}
}

func TestElementsTreeClickSelectsWithoutHoveringAndHoverClears(t *testing.T) {
	st, _ := newRichParityStore()
	sr, err := rt.NewOffscreenRenderer("software", 1040, 680, 1)
	if err != nil {
		t.Fatalf("NewOffscreenRenderer: %v", err)
	}
	defer sr.Destroy()

	var hoverEvents []uint64
	var selectEvents []uint64
	st.OnHoverNodeChange = func(n *ui.DevNodeInfo) {
		if n == nil {
			hoverEvents = append(hoverEvents, 0)
		} else {
			hoverEvents = append(hoverEvents, uint64(n.ID))
		}
	}
	st.OnSelectNodeChange = func(n *ui.DevNodeInfo) {
		if n == nil {
			selectEvents = append(selectEvents, 0)
		} else {
			selectEvents = append(selectEvents, uint64(n.ID))
		}
	}

	view := uibridge.NewHeadlessView(sr, 1040, 680, 1, func(c *ui.Ctx) {
		RenderView(c, st)
	}, ui.RootOpts{}).(*ui.Root)
	defer view.Detach()

	st.ActiveTab.Set(TabElements)
	st.ActiveLens.Set(LensL2)
	renderTestViewPass(t, view, "hover-init")

	rowNode, ok := findTreeNodeByTestID(view, "devtools-tree-node-3")
	if !ok {
		t.Fatal("missing devtools-tree-node-3")
	}

	// Hover over node 3 -> HoveredNodeID must become 3 without selecting node 3.
	prevSelected := st.SelectedNodeID.Peek()
	cx := rowNode.Bounds.X + rowNode.Bounds.W*0.5
	cy := rowNode.Bounds.Y + rowNode.Bounds.H*0.5
	uibridge.DispatchEvent(view, input.SurfaceEvent{Kind: input.PointerMove, X: cx, Y: cy, Timestamp: 32 * time.Millisecond})
	if _, err := uibridge.StepFrame(view, 16*time.Millisecond, 48*time.Millisecond); err != nil {
		t.Fatalf("StepFrame hover: %v", err)
	}
	if got := st.HoveredNodeID.Peek(); got != 3 {
		t.Fatalf("HoveredNodeID while hovering row 3 = %d, want 3", got)
	}
	if st.SelectedNodeID.Peek() != prevSelected {
		t.Fatalf("hover unexpectedly changed SelectedNodeID to %d", st.SelectedNodeID.Peek())
	}

	// Click node 3 -> SelectedNodeID becomes 3, then move pointer away -> HoveredNodeID clears to 0 while SelectedNodeID stays 3.
	uibridge.DispatchEvent(view, input.SurfaceEvent{Kind: input.PointerDown, X: cx, Y: cy, Button: 0, Buttons: 1, Clicks: 1, Timestamp: 64 * time.Millisecond})
	uibridge.DispatchEvent(view, input.SurfaceEvent{Kind: input.PointerUp, X: cx, Y: cy, Button: 0, Buttons: 0, Clicks: 1, Timestamp: 80 * time.Millisecond})
	uibridge.DispatchEvent(view, input.SurfaceEvent{Kind: input.PointerMove, X: 4, Y: 4, Timestamp: 96 * time.Millisecond})
	if _, err := uibridge.StepFrame(view, 16*time.Millisecond, 112*time.Millisecond); err != nil {
		t.Fatalf("StepFrame unhover: %v", err)
	}

	if got := st.SelectedNodeID.Peek(); got != 3 {
		t.Fatalf("SelectedNodeID after click = %d, want 3", got)
	}
	if got := st.HoveredNodeID.Peek(); got != 0 {
		t.Fatalf("HoveredNodeID after pointer moved off tree = %d, want 0", got)
	}
	if !slices.Contains(hoverEvents, 3) || hoverEvents[len(hoverEvents)-1] != 0 {
		t.Fatalf("expected hover trace to include 3 and end at 0, got %v", hoverEvents)
	}
	if !slices.Contains(selectEvents, 3) {
		t.Fatalf("expected selectEvents to include 3, got %v", selectEvents)
	}
}

func TestDevTreeSnapshotSurfaceVisibleRectParityInStore(t *testing.T) {
	sr, err := rt.NewOffscreenRenderer("software", 800, 600, 1)
	if err != nil {
		t.Fatalf("NewOffscreenRenderer: %v", err)
	}
	defer sr.Destroy()

	view := uibridge.NewHeadlessView(sr, 800, 600, 1, func(c *ui.Ctx) {
		ui.Box(c).W(ui.Px(800)).H(ui.Px(600)).Body(func() {
			ui.Box(c).Absolute().Pos(400, 300).W(ui.Px(80)).H(ui.Px(24)).Bg(ui.Hex(0x2d6cdf)).TestID("parity-offset-target")
		})
	}, ui.RootOpts{}).(*ui.Root)
	defer view.Detach()
	view.Dev().SetDiagnostics(true)
	uibridge.RebuildFrame(view)
	if _, err := uibridge.StepFrame(view, 16*time.Millisecond, 16*time.Millisecond); err != nil {
		t.Fatalf("StepFrame: %v", err)
	}

	snap := view.Dev().TreeSnapshot()
	cli := &mockDevClient{
		caps: ctl.Capabilities{LiveHost: true},
		resp: map[string]any{"tree": snap},
	}
	st := NewStore(cli)
	if err := st.RefreshAll(); err != nil {
		t.Fatalf("RefreshAll: %v", err)
	}

	var found ui.DevNodeInfo
	for _, n := range st.Nodes {
		if n.TestID == "parity-offset-target" {
			found = n
			break
		}
	}
	if found.ID == 0 {
		t.Fatal("parity-offset-target missing from Store after RefreshTree")
	}
	if found.VisibleRect.X != 400 || found.VisibleRect.Y != 300 || found.VisibleRect.W != 80 || found.VisibleRect.H != 24 {
		t.Fatalf("Store DevNodeInfo.VisibleRect = %+v, want surface-space {400, 300, 80, 24}", found.VisibleRect)
	}
}

func TestElementsNarrowTreeNoWrapAndAccurateScrollBadge(t *testing.T) {
	// First verify Dev().TreeSnapshot() sets Scrollable accurately (true only on
	// actual Scroll nodes, false on ordinary Box/Row nodes with non-zero ContentW/H).
	probeSR, err := rt.NewOffscreenRenderer("software", 320, 240, 1)
	if err != nil {
		t.Fatalf("NewOffscreenRenderer(probe): %v", err)
	}
	defer probeSR.Destroy()

	probeView := uibridge.NewHeadlessView(probeSR, 320, 240, 1, func(c *ui.Ctx) {
		ui.Col(c).Fill().Body(func() {
			ui.Row(c).W(ui.Fill).H(ui.Px(32)).TestID("plain-row").Body(func() {
				ui.Text(c, "hello")
			})
			ui.Box(c).Scroll().W(ui.Fill).H(ui.Px(80)).TestID("real-scroll").Body(func() {
				ui.Box(c).W(ui.Fill).H(ui.Px(200))
			})
		})
	}, ui.RootOpts{}).(*ui.Root)
	defer probeView.Detach()
	probeView.Dev().SetDiagnostics(true)
	uibridge.RebuildFrame(probeView)
	if _, err := uibridge.StepFrame(probeView, 16*time.Millisecond, 16*time.Millisecond); err != nil {
		t.Fatalf("StepFrame(probe): %v", err)
	}
	var sawPlain, sawScroll bool
	for _, n := range probeView.Dev().TreeSnapshot() {
		switch n.TestID {
		case "plain-row":
			sawPlain = true
			if n.Scrollable {
				t.Fatalf("plain-row unexpectedly marked Scrollable=true (ContentW=%v ContentH=%v)", n.ContentW, n.ContentH)
			}
		case "real-scroll":
			sawScroll = true
			if !n.Scrollable {
				t.Fatalf("real-scroll expected Scrollable=true")
			}
		}
	}
	if !sawPlain || !sawScroll {
		t.Fatalf("missing snapshot nodes: sawPlain=%v sawScroll=%v", sawPlain, sawScroll)
	}

	// Render DevTools Elements tab at narrow side-pane width (340px) with deeply
	// nested nodes, long #TestIDs, and non-zero ContentW/ContentH on non-scroll nodes.
	nodes := []ui.DevNodeInfo{
		{ID: 1, Kind: "Col", Bounds: geom.RectF{W: 1080, H: 654}, ContentW: 1080, ContentH: 654, FlexDir: "Col", Visible: true, ChildCount: 1},
		{ID: 2, Parent: 1, Kind: "Row", Bounds: geom.RectF{W: 1080, H: 654}, ContentW: 1080, ContentH: 654, FlexDir: "Row", Visible: true, ChildCount: 1},
		{ID: 3, Parent: 2, Kind: "Box", Bounds: geom.RectF{W: 590, H: 654}, ContentW: 590, ContentH: 654, Visible: true, ChildCount: 1},
		{ID: 4, Parent: 3, Kind: "Col", Bounds: geom.RectF{W: 590, H: 654}, ContentW: 590, ContentH: 654, FlexDir: "Col", Visible: true, ChildCount: 1},
		{ID: 5, Parent: 4, Kind: "Col", Bounds: geom.RectF{W: 590, H: 77}, ContentW: 590, ContentH: 77, FlexDir: "Col", Visible: true, ChildCount: 1},
		{ID: 6, Parent: 5, Kind: "Row", Bounds: geom.RectF{W: 542, H: 48}, ContentW: 542, ContentH: 48, FlexDir: "Row", Visible: true, ChildCount: 3},
		{ID: 30, Parent: 6, Kind: "Box", TestID: "table-composer", Bounds: geom.RectF{W: 466, H: 38}, ContentW: 466, ContentH: 38, Visible: true},
		{ID: 222, Parent: 6, Kind: "Row", TestID: "drop-note-btn", Bounds: geom.RectF{W: 51, H: 32}, ContentW: 51, ContentH: 32, FlexDir: "Row", Visible: true},
		{ID: 223, Parent: 6, Kind: "Scroll", TestID: "note-stream-scroll", Bounds: geom.RectF{W: 542, H: 300}, ContentW: 542, ContentH: 1200, Scrollable: true, Visible: true},
	}
	cli := &mockDevClient{
		caps: ctl.Capabilities{LiveHost: true, AttachedPanel: true},
		resp: map[string]any{"tree": nodes},
	}
	st := NewStore(cli)
	if err := st.RefreshAll(); err != nil {
		t.Fatalf("RefreshAll: %v", err)
	}
	st.ActiveTab.Set(TabElements)
	st.ActiveLens.Set(LensL2)
	st.SelectNode(30)

	sr, err := rt.NewOffscreenRenderer("software", 340, 640, 1)
	if err != nil {
		t.Fatalf("NewOffscreenRenderer: %v", err)
	}
	defer sr.Destroy()

	view := uibridge.NewHeadlessView(sr, 340, 640, 1, func(c *ui.Ctx) {
		RenderView(c, st)
	}, ui.RootOpts{}).(*ui.Root)
	defer view.Detach()
	renderTestViewPass(t, view, "narrow-elements")

	snap := view.Dev().TreeSnapshot()
	byParent := make(map[ui.NodeID][]ui.DevNodeInfo, len(snap))
	byTestID := make(map[string]ui.DevNodeInfo, len(snap))
	for _, n := range snap {
		byParent[n.Parent] = append(byParent[n.Parent], n)
		if n.TestID != "" {
			byTestID[n.TestID] = n
		}
	}

	var collectTexts func(id ui.NodeID, out *[]ui.DevNodeInfo)
	collectTexts = func(id ui.NodeID, out *[]ui.DevNodeInfo) {
		for _, ch := range byParent[id] {
			if ch.Kind == "Text" {
				*out = append(*out, ch)
			}
			collectTexts(ch.ID, out)
		}
	}

	for _, tc := range []struct {
		testID     string
		wantScroll bool
	}{
		{"devtools-tree-node-30", false},
		{"devtools-tree-node-222", false},
		{"devtools-tree-node-223", true},
	} {
		row, ok := byTestID[tc.testID]
		if !ok {
			t.Fatalf("missing tree row %s", tc.testID)
		}
		if row.Bounds.H > l2TreeRowH+0.5 {
			t.Fatalf("%s height = %.2f, want <= %d", tc.testID, row.Bounds.H, l2TreeRowH)
		}
		var texts []ui.DevNodeInfo
		collectTexts(row.ID, &texts)
		if len(texts) == 0 {
			t.Fatalf("%s has no Text descendants", tc.testID)
		}
		sawScrollBadge := false
		for _, tx := range texts {
			if tx.Text == "scroll" {
				sawScrollBadge = true
			}
			if tx.Bounds.H > l2TreeRowH+0.5 {
				t.Fatalf("%s text %q wrapped to height %.2f (row height %.2f)", tc.testID, tx.Text, tx.Bounds.H, row.Bounds.H)
			}
			if tx.Bounds.Y < row.Bounds.Y-1 || tx.Bounds.Y+tx.Bounds.H > row.Bounds.Y+row.Bounds.H+1 {
				t.Fatalf("%s text %q bounds %+v overflow row bounds %+v", tc.testID, tx.Text, tx.Bounds, row.Bounds)
			}
		}
		if sawScrollBadge != tc.wantScroll {
			t.Fatalf("%s scroll badge present = %v, want %v", tc.testID, sawScrollBadge, tc.wantScroll)
		}
	}
}
