package devtools

import (
	"encoding/json"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/ekesti/etch/gfx/geom"
	"github.com/ekesti/etch/rt/engine"
	"github.com/ekesti/etch/rt/probe/ctl"
	"github.com/ekesti/etch/sys/input"
	"github.com/ekesti/etch/ui"
	"github.com/ekesti/etch/ui/uitest"
)

type mockWorkbenchClient struct {
	mu          sync.Mutex
	cmds        []string
	caps        ctl.Capabilities
	nodes       []ui.DevNodeInfo
	auditLayout ctl.AuditLayoutResult
	auditIdle   ctl.AuditIdleResult
	overrides   ctl.NodeOverrideResult
	captures    []ctl.FrameCaptureSummary
	env         EnvState
	motion      engine.MotionClockState
	overlay     string
	inputs      ctl.ExplainInputResult
	vaultKeys   []string
	tokens      TokenState
	mount       ctl.MountConfig
}

func newMockWorkbenchClient() *mockWorkbenchClient {
	return &mockWorkbenchClient{
		caps: ctl.Capabilities{
			LiveHost:      true,
			AttachedPanel: true,
			FrameCapture:  true,
			ExplainPixel:  true,
			StateVault:    true,
		},
		nodes: []ui.DevNodeInfo{
			{
				ID:           1,
				Kind:         "Col",
				TestID:       "app-root",
				Label:        "Root",
				Bounds:       geom.RectF{X: 0, Y: 0, W: 800, H: 600},
				Visible:      true,
				FlexDir:      "col",
				MainAlign:    "start",
				CrossAlign:   "stretch",
				Gap:          8,
				Pad:          [4]float32{12, 12, 12, 12},
				ScopeID:      1,
				ChildCount:   2,
				RebuildCount: 1,
			},
			{
				ID:           2,
				Parent:       1,
				Kind:         "Row",
				TestID:       "hero-card",
				Label:        "Hero Card",
				Bounds:       geom.RectF{X: 12, Y: 12, W: 320, H: 120},
				Visible:      true,
				LayerID:      4,
				ScopeID:      2,
				FlexDir:      "row",
				MainAlign:    "space-between",
				CrossAlign:   "center",
				Gap:          10,
				Pad:          [4]float32{8, 16, 8, 16},
				Clip:         "rounded",
				BgHex:        "#1e293bff",
				Radius:       [4]float32{8, 8, 8, 8},
				Opacity:      0.92,
				ChildCount:   1,
				RebuildCount: 4,
			},
			{
				ID:           3,
				Parent:       2,
				Kind:         "Text",
				TestID:       "hero-title",
				Label:        "Welcome Title",
				Text:         "Welcome to Etch",
				Bounds:       geom.RectF{X: 28, Y: 20, W: 140, H: 24},
				Visible:      true,
				LayerID:      4,
				ScopeID:      2,
				Role:         "heading",
				RebuildCount: 1,
			},
		},
		auditLayout: ctl.AuditLayoutResult{
			NodeCount: 3,
			Issues: []ctl.LayoutIssue{
				{
					Kind:   "clipped_overflow",
					NodeID: 3,
					TestID: "hero-title",
					Detail: "simulated issue",
				},
			},
		},
		auditIdle: ctl.AuditIdleResult{
			Idle:          false,
			ActiveMotions: 1,
			Blockers: []ctl.IdleBlocker{
				{Kind: "transition", ID: "node:2", Detail: "layout transition active"},
			},
		},
		captures: []ctl.FrameCaptureSummary{
			{
				CaptureID:  9,
				Viewport:   [2]int{800, 600},
				Scale:      1,
				PrimCount:  42,
				BatchCount: 2,
				LayerCount: 2,
				Layers: []ctl.LayerSummary{
					{ID: 1, Parent: 0, Opacity: 1, PrimCount: 18, Visible: true},
					{ID: 4, Parent: 1, Opacity: 0.92, Clip: "rounded", PrimCount: 24, Visible: true},
				},
				Batches: []ctl.BatchSummary{
					{Index: 0, Kind: "rect", LayerID: 1, PrimCount: 18},
					{Index: 1, Kind: "text", LayerID: 4, PrimCount: 24, BreakReason: "layer-clip"},
				},
			},
		},
		env:     EnvState{Dark: true, Scale: 1, Locale: "en-US"},
		motion:  engine.MotionClockState{TimeScale: 1, Paused: false},
		overlay: "off",
		inputs: ctl.ExplainInputResult{
			Events: []ctl.InputEventRecord{
				{
					Seq:          11,
					Kind:         "PointerDown",
					X:            40,
					Y:            30,
					Outcome:      "handled",
					TargetNodeID: 2,
					TargetTestID: "hero-card",
				},
			},
		},
		vaultKeys: []string{"ui.state.sidebar_open", "scroll.main_feed"},
		tokens:    TokenState{Colors: []string{"accent"}, Floats: []string{"card_gap"}},
		mount:     ctl.MountConfig{Mode: ctl.MountInWindow, Edge: "bottom", Open: true, Width: 460, Height: 300},
	}
}

func (m *mockWorkbenchClient) Capabilities() (ctl.Capabilities, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.caps, nil
}

func (m *mockWorkbenchClient) Command(line string) (ctl.Response, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.cmds = append(m.cmds, line)

	fields := strings.Fields(line)
	if len(fields) == 0 {
		return ctl.Response{OK: true}, nil
	}
	marshal := func(v any) (ctl.Response, error) {
		b, _ := json.Marshal(v)
		return ctl.Response{OK: true, Data: b}, nil
	}

	switch fields[0] {
	case ctl.CmdCapabilities:
		return marshal(m.caps)
	case "tree":
		return marshal(m.nodes)
	case ctl.CmdAuditLayout:
		return marshal(m.auditLayout)
	case ctl.CmdAuditIdle:
		return marshal(m.auditIdle)
	case ctl.CmdNodeOverride:
		if len(fields) >= 3 && fields[1] == "set" {
			raw := strings.TrimSpace(strings.TrimPrefix(line, ctl.CmdNodeOverride+" set"))
			var patch ctl.NodeOverridePatch
			if err := json.Unmarshal([]byte(raw), &patch); err == nil {
				m.upsertOverrideLocked(patch)
			}
		} else if len(fields) >= 2 && fields[1] == "clear" {
			if len(fields) == 2 {
				m.overrides = ctl.NodeOverrideResult{}
			} else {
				var filtered []ctl.NodeOverridePatch
				for _, p := range m.overrides.Active {
					if p.NodeID != 0 && fields[2] != "0" && !strings.Contains(fields[2], "") {
						filtered = append(filtered, p)
					}
				}
				m.overrides.Active = filtered
				m.overrides.GoSnippet = ""
			}
		}
		return marshal(m.overrides)
	case ctl.CmdFrameCapture:
		return marshal(m.captures)
	case ctl.CmdJankBundle:
		return marshal(ctl.JankBundleResult{ThresholdMS: 16.6})
	case "frames":
		return marshal([]any{})
	case "env":
		if len(fields) >= 2 && fields[1] == "reset" {
			m.env = EnvState{Dark: false, Scale: 1}
		} else if len(fields) >= 3 && fields[1] == "set" {
			kv := fields[2]
			switch {
			case kv == "dark=true":
				m.env.Dark = true
			case kv == "dark=false":
				m.env.Dark = false
			case kv == "rtl=true":
				m.env.RightToLeft = true
			case kv == "rtl=false":
				m.env.RightToLeft = false
			case kv == "scale=2":
				m.env.Scale = 2
			case kv == "scale=3":
				m.env.Scale = 3
			case kv == "scale=1":
				m.env.Scale = 1
			}
		}
		return marshal(m.env)
	case "motion":
		if len(fields) >= 2 {
			switch fields[1] {
			case "pause":
				m.motion.Paused = true
			case "resume":
				m.motion.Paused = false
			case "scale":
				if len(fields) >= 3 {
					switch {
					case strings.HasPrefix(fields[2], "0.1"):
						m.motion.TimeScale = 0.1
					case strings.HasPrefix(fields[2], "0.25"):
						m.motion.TimeScale = 0.25
					default:
						m.motion.TimeScale = 1.0
					}
				}
			}
		}
		return marshal(m.motion)
	case "overlay":
		if len(fields) >= 3 && fields[1] == "set" {
			m.overlay = fields[2]
		}
		return marshal(map[string]string{"overlay": m.overlay})
	case ctl.CmdExplainInput:
		return marshal(m.inputs)
	case "token":
		return marshal(m.tokens)
	case ctl.CmdVault:
		if len(fields) >= 2 && fields[1] == "clear" {
			m.vaultKeys = nil
		}
		return marshal(map[string]any{"keys": m.vaultKeys})
	case ctl.CmdDevMount:
		if len(fields) >= 3 && fields[1] == "set" {
			raw := strings.TrimSpace(strings.TrimPrefix(line, ctl.CmdDevMount+" set"))
			var cfg ctl.MountConfig
			if err := json.Unmarshal([]byte(raw), &cfg); err == nil {
				m.mount = cfg
			}
		}
		return marshal(m.mount)
	default:
		return ctl.Response{OK: true}, nil
	}
}

func (m *mockWorkbenchClient) upsertOverrideLocked(patch ctl.NodeOverridePatch) {
	found := false
	for i := range m.overrides.Active {
		if m.overrides.Active[i].NodeID == patch.NodeID {
			dst := &m.overrides.Active[i]
			if patch.Pad != nil {
				p := *patch.Pad
				dst.Pad = &p
			}
			if patch.Gap != nil {
				g := *patch.Gap
				dst.Gap = &g
			}
			if patch.W != nil {
				w := *patch.W
				dst.W = &w
			}
			if patch.H != nil {
				h := *patch.H
				dst.H = &h
			}
			if patch.Radius != nil {
				r := *patch.Radius
				dst.Radius = &r
			}
			if patch.Opacity != nil {
				o := *patch.Opacity
				dst.Opacity = &o
			}
			if patch.Bg != nil {
				b := *patch.Bg
				dst.Bg = &b
			}
			if patch.Hidden != nil {
				hd := *patch.Hidden
				dst.Hidden = &hd
			}
			found = true
			break
		}
	}
	if !found {
		m.overrides.Active = append(m.overrides.Active, patch)
	}
	for i := range m.nodes {
		if uint64(m.nodes[i].ID) == patch.NodeID {
			if patch.Pad != nil {
				m.nodes[i].Pad = *patch.Pad
			}
			if patch.Gap != nil {
				m.nodes[i].Gap = *patch.Gap
			}
			if patch.W != nil {
				m.nodes[i].Bounds.W = float64(*patch.W)
			}
			if patch.H != nil {
				m.nodes[i].Bounds.H = float64(*patch.H)
			}
			if patch.Bg != nil {
				m.nodes[i].BgHex = *patch.Bg
			}
			if patch.Hidden != nil {
				m.nodes[i].Visible = !*patch.Hidden
			}
		}
	}
	m.overrides.GoSnippet = "ui.Box(c).Pad(ui.PadTRBL(10, 16, 8, 16))"
}

func (m *mockWorkbenchClient) DoJSON(line string, dst any) error {
	resp, err := m.Command(line)
	if err != nil || dst == nil || len(resp.Data) == 0 {
		return err
	}
	return json.Unmarshal(resp.Data, dst)
}

func (m *mockWorkbenchClient) hasCmdPrefix(prefix string) bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, c := range m.cmds {
		if strings.HasPrefix(c, prefix) {
			return true
		}
	}
	return false
}

func mustFindElementsNodeByTestID(t *testing.T, tv *uitest.TestView, testID string) ui.DevNodeInfo {
	t.Helper()
	for _, n := range tv.View.DevTreeSnapshot() {
		if n.TestID == testID {
			return n
		}
	}
	t.Fatalf("DevNodeInfo with TestID=%q not found", testID)
	return ui.DevNodeInfo{}
}

func elementsClickCenter(tv *uitest.TestView, b geom.RectF) {
	cx := b.X + b.W*0.5
	cy := b.Y + b.H*0.5
	tv.SendEvent(input.SurfaceEvent{Kind: input.PointerMove, X: cx, Y: cy})
	tv.SendEvent(input.SurfaceEvent{Kind: input.PointerDown, X: cx, Y: cy, Button: 0, Clicks: 1})
	tv.SendEvent(input.SurfaceEvent{Kind: input.PointerUp, X: cx, Y: cy, Button: 0})
	tv.Settle(60)
}

func TestWorkbenchShellTabsLensHoverSelectBoxScrubLiveEditAndControls(t *testing.T) {
	cli := newMockWorkbenchClient()
	st := NewStore(cli)
	st.RefreshAll()

	var hoverLog []uint64
	st.OnHoverNodeChange = func(n *ui.DevNodeInfo) {
		if n == nil {
			hoverLog = append(hoverLog, 0)
		} else {
			hoverLog = append(hoverLog, uint64(n.ID))
		}
	}

	prevPerf := perfTabRenderer
	var perfRenderCalls int
	RegisterPerfTab(func(c *ui.Ctx, s *Store) {
		perfRenderCalls++
		ui.Box(c.KeyStr("perf-stub")).Size(ui.Px(200), ui.Px(40)).Body(func() {
			ui.Text(c, "Perf Stub", StyleLabel()).Fg(ColIce)
		})
	})
	defer RegisterPerfTab(prevPerf)

	tv, err := uitest.NewTestView(func(c *ui.Ctx) {
		RenderView(c, st)
	}, uitest.TestViewOptions{Width: 1060, Height: 680, Scale: 1, Backend: "software"})
	if err != nil {
		t.Fatalf("NewTestView: %v", err)
	}
	defer tv.Close()
	tv.Harness.SetAccessibility(true)
	tv.Settle(180)

	// 1. Verify workbench root and tree node hover + selection callbacks.
	_ = mustFindElementsNodeByTestID(t, tv, "devtools-workbench")

	var heroTreeBounds geom.RectF
	for _, n := range tv.View.DevTreeSnapshot() {
		if n.Kind == "Row" && strings.Contains(n.Label, "hero-card") {
			heroTreeBounds = n.Bounds
			break
		}
	}
	if heroTreeBounds.W <= 0 {
		t.Fatal("expected hero-card tree row in L2 tree")
	}

	// Hover tree row -> OnHoverNodeChange(2), move away -> OnHoverNodeChange(0), click -> SelectNode(2).
	tv.SendEvent(input.SurfaceEvent{
		Kind: input.PointerMove,
		X:    heroTreeBounds.X + 40,
		Y:    heroTreeBounds.Y + heroTreeBounds.H*0.5,
	})
	tv.Settle(30)
	if st.HoveredNodeID.Peek() != 2 {
		t.Fatalf("expected HoveredNodeID=2 on tree row hover, got %d (log=%v)", st.HoveredNodeID.Peek(), hoverLog)
	}
	tv.SendEvent(input.SurfaceEvent{
		Kind: input.PointerMove,
		X:    800,
		Y:    500,
	})
	tv.Settle(30)
	if st.HoveredNodeID.Peek() != 0 {
		t.Fatalf("expected HoveredNodeID=0 after pointer left tree row, got %d", st.HoveredNodeID.Peek())
	}

	elementsClickCenter(tv, heroTreeBounds)
	if st.SelectedNodeID.Peek() != 2 {
		t.Fatalf("expected SelectedNodeID=2 on tree row click, got %d", st.SelectedNodeID.Peek())
	}

	// Verify breadcrumb rendered for selected node #2, and clicking root crumb selects node #1.
	bcNode := mustFindElementsNodeByTestID(t, tv, "devtools-breadcrumb")
	elementsClickCenter(tv, geom.RectF{X: bcNode.Bounds.X + 20, Y: bcNode.Bounds.Y, W: 20, H: bcNode.Bounds.H})
	if st.SelectedNodeID.Peek() != 1 {
		t.Fatalf("expected clicking first breadcrumb to select root node 1, got %d", st.SelectedNodeID.Peek())
	}
	// Re-select node 2 by looking up its current row bounds.
	var heroBounds2 geom.RectF
	for _, n := range tv.View.DevTreeSnapshot() {
		if n.Kind == "Row" && strings.Contains(n.Label, "hero-card") {
			heroBounds2 = n.Bounds
			break
		}
	}
	elementsClickCenter(tv, heroBounds2)
	if st.SelectedNodeID.Peek() != 2 {
		t.Fatalf("expected re-selecting node 2, got %d (bounds1=%+v bounds2=%+v)", st.SelectedNodeID.Peek(), heroTreeBounds, heroBounds2)
	}

	// 2. Box Model interactive scrub override on top padding edge.
	padTopNode := mustFindElementsNodeByTestID(t, tv, "devtools-pad-top")
	var padTopScrubBounds geom.RectF
	for _, n := range tv.View.DevTreeSnapshot() {
		if n.Parent == padTopNode.ID && n.Kind == "Box" && n.Bounds.W > 0 {
			padTopScrubBounds = n.Bounds
			break
		}
	}
	if padTopScrubBounds.W <= 0 {
		t.Fatal("expected non-zero ScrubHandle inside devtools-pad-top")
	}
	sx := padTopScrubBounds.X + padTopScrubBounds.W*0.5
	sy := padTopScrubBounds.Y + padTopScrubBounds.H*0.5
	tv.SendEvent(input.SurfaceEvent{Kind: input.PointerDown, X: sx, Y: sy, Button: 0, Clicks: 1, Timestamp: 10 * time.Millisecond})
	tv.SendEvent(input.SurfaceEvent{Kind: input.PointerMove, X: sx + 12, Y: sy, Timestamp: 26 * time.Millisecond})
	tv.SendEvent(input.SurfaceEvent{Kind: input.PointerUp, X: sx + 12, Y: sy, Button: 0, Timestamp: 42 * time.Millisecond})
	tv.Settle(60)
	if !cli.hasCmdPrefix(ctl.CmdNodeOverride + " set") {
		t.Fatalf("expected Box Model scrub to send node-override set, cmds=%v", cli.cmds)
	}
	if st.Overrides.GoSnippet == "" {
		t.Fatal("expected non-empty GoSnippet after Box Model scrub")
	}

	// 3. Live Edit: toggle ColorPicker, toggle Hidden, reset overrides.
	bgToggle := mustFindElementsNodeByTestID(t, tv, "devtools-bg-picker-toggle")
	elementsClickCenter(tv, bgToggle.Bounds)
	pickerNode := mustFindElementsNodeByTestID(t, tv, "devtools-color-picker")
	if pickerNode.Bounds.W <= 0 {
		t.Fatal("expected expanded ColorPicker")
	}
	// Click inside SVPlane (first child Box of ColorPicker) to update Bg.
	var svBounds geom.RectF
	for _, n := range tv.View.DevTreeSnapshot() {
		if n.Parent == pickerNode.ID && n.Bounds.H > 40 {
			svBounds = n.Bounds
			break
		}
	}
	if svBounds.W <= 0 {
		t.Fatal("expected SVPlane bounds in ColorPicker")
	}
	elementsClickCenter(tv, svBounds)

	closePickerBtn := mustFindElementsNodeByTestID(t, tv, "devtools-bg-picker-close")
	elementsClickCenter(tv, closePickerBtn.Bounds)

	hidBtn := mustFindElementsNodeByTestID(t, tv, "devtools-edit-hidden")
	elementsClickCenter(tv, hidBtn.Bounds)
	if st.NodeByID[2].Visible {
		t.Fatal("expected node #2 Visible=false after clicking Hidden toggle")
	}

	resetBtn := mustFindElementsNodeByTestID(t, tv, "devtools-snippet-reset")
	elementsClickCenter(tv, resetBtn.Bounds)
	if !cli.hasCmdPrefix(ctl.CmdNodeOverride + " clear") {
		t.Fatalf("expected Reset All to send node-override clear, cmds=%v", cli.cmds)
	}

	// 4. Filter L2 tree via TextInput.
	st.TreeFilter.Set("hero-title")
	tv.Settle(40)
	var foundRootInFiltered bool
	for _, n := range tv.View.DevTreeSnapshot() {
		if n.Kind == "Row" && strings.Contains(n.Label, "app-root") {
			foundRootInFiltered = true
		}
	}
	if foundRootInFiltered {
		t.Fatal("expected app-root to be filtered out when TreeFilter=\"hero-title\"")
	}
	st.TreeFilter.Set("")
	tv.Settle(40)

	// 5. L0 Lens switch & jump back to L2 node.
	lensSwitch := mustFindElementsNodeByTestID(t, tv, "devtools-lens-switch")
	// Click right half ("L0") of lens segmented control.
	elementsClickCenter(tv, geom.RectF{
		X: lensSwitch.Bounds.X + lensSwitch.Bounds.W*0.75,
		Y: lensSwitch.Bounds.Y,
		W: lensSwitch.Bounds.W * 0.25,
		H: lensSwitch.Bounds.H,
	})
	if st.ActiveLens.Peek() != LensL0 {
		t.Fatalf("expected ActiveLens=LensL0, got %v", st.ActiveLens.Peek())
	}
	jumpL2Btn := mustFindElementsNodeByTestID(t, tv, "devtools-layer-l2-4")
	elementsClickCenter(tv, jumpL2Btn.Bounds)
	if st.ActiveLens.Peek() != LensL2 || st.SelectedNodeID.Peek() != 2 {
		t.Fatalf("expected jump from L0 layer 4 to LensL2 node 2, got lens=%v id=%d", st.ActiveLens.Peek(), st.SelectedNodeID.Peek())
	}

	// 6. Tab switching -> Perf & X-Ray -> Controls -> Vault.
	tabsNode := mustFindElementsNodeByTestID(t, tv, "devtools-tabs")
	elementsClickCenter(tv, geom.RectF{
		X: tabsNode.Bounds.X + tabsNode.Bounds.W*0.38,
		Y: tabsNode.Bounds.Y,
		W: 10,
		H: tabsNode.Bounds.H,
	})
	if st.ActiveTab.Peek() != TabPerf || perfRenderCalls == 0 {
		t.Fatalf("expected TabPerf active and perfRenderCalls>0, got tab=%v calls=%d", st.ActiveTab.Peek(), perfRenderCalls)
	}

	// Controls tab: Env Simulation, Motion Time Lab, Overlay Mask, Input Attribution.
	st.ActiveTab.Set(TabControls)
	tv.Settle(60)

	darkBtn := mustFindElementsNodeByTestID(t, tv, "devtools-env-dark")
	elementsClickCenter(tv, darkBtn.Bounds)
	if !cli.hasCmdPrefix("env set dark=false") {
		t.Fatalf("expected env set dark=false command, cmds=%v", cli.cmds)
	}

	stepBtn := mustFindElementsNodeByTestID(t, tv, "devtools-motion-step")
	elementsClickCenter(tv, stepBtn.Bounds)
	if !cli.hasCmdPrefix("motion step 16.667") {
		t.Fatalf("expected motion step command, cmds=%v", cli.cmds)
	}

	dmgBtn := mustFindElementsNodeByTestID(t, tv, "devtools-overlay-damage")
	elementsClickCenter(tv, dmgBtn.Bounds)
	if !cli.hasCmdPrefix("overlay set damage") {
		t.Fatalf("expected overlay set damage command, cmds=%v", cli.cmds)
	}

	// Click recent input attribution event row -> highlights & selects TargetNodeID=2.
	var inputRowBounds geom.RectF
	for _, n := range tv.View.DevTreeSnapshot() {
		if n.Kind == "Row" && n.Bounds.H == 24 && n.Bounds.W > 300 {
			inputRowBounds = n.Bounds
		}
	}
	if inputRowBounds.W > 0 {
		st.SelectedNodeID.Set(0)
		elementsClickCenter(tv, inputRowBounds)
		if st.SelectedNodeID.Peek() != 2 {
			t.Fatalf("expected clicking input attribution row to select node 2, got %d", st.SelectedNodeID.Peek())
		}
	}

	// Vault tab + 2-step Clear Vault.
	st.ActiveTab.Set(TabVault)
	tv.Settle(60)
	clearBtn := mustFindElementsNodeByTestID(t, tv, "devtools-vault-clear")
	elementsClickCenter(tv, clearBtn.Bounds)
	confirmBtn := mustFindElementsNodeByTestID(t, tv, "devtools-vault-clear-confirm")
	elementsClickCenter(tv, confirmBtn.Bounds)
	if !cli.hasCmdPrefix(ctl.CmdVault + " clear") {
		t.Fatalf("expected vault clear command, cmds=%v", cli.cmds)
	}

	// 7. Header audit pills & picker toggle.
	pickerBtn := mustFindElementsNodeByTestID(t, tv, "devtools-picker-btn")
	elementsClickCenter(tv, pickerBtn.Bounds)
	if !st.PickerActive.Peek() {
		t.Fatal("expected PickerActive=true after clicking picker button")
	}
	elementsClickCenter(tv, pickerBtn.Bounds)
	if st.PickerActive.Peek() {
		t.Fatal("expected PickerActive=false after second click")
	}

	auditLayoutPill := mustFindElementsNodeByTestID(t, tv, "devtools-audit-layout-pill")
	elementsClickCenter(tv, auditLayoutPill.Bounds)
	if st.ActiveTab.Peek() != TabElements || st.SelectedNodeID.Peek() != 3 {
		t.Fatalf("expected audit-layout pill to jump to Elements node 3, got tab=%v id=%d", st.ActiveTab.Peek(), st.SelectedNodeID.Peek())
	}

	auditIdlePill := mustFindElementsNodeByTestID(t, tv, "devtools-audit-idle-pill")
	elementsClickCenter(tv, auditIdlePill.Bounds)
	if st.ActiveTab.Peek() != TabControls {
		t.Fatalf("expected audit-idle pill to jump to TabControls, got %v", st.ActiveTab.Peek())
	}

	// 8. Mount Switcher: verify Outside enabled when AttachedPanel=true, and gated when false.
	mountSwitch := mustFindElementsNodeByTestID(t, tv, "devtools-mount-switcher")
	elementsClickCenter(tv, geom.RectF{
		X: mountSwitch.Bounds.X + mountSwitch.Bounds.W*0.5,
		Y: mountSwitch.Bounds.Y,
		W: 10,
		H: mountSwitch.Bounds.H,
	})
	if st.Mount.Peek().Mode != ctl.MountAttachedPanel {
		t.Fatalf("expected MountAttachedPanel when AttachedPanel=true, got %v", st.Mount.Peek().Mode)
	}

	cli.mu.Lock()
	cli.caps.AttachedPanel = false
	cli.mu.Unlock()
	st.RefreshAll()
	tv.Settle(60)
	tree, _ := tv.Harness.AccessTree()
	if tree == nil {
		t.Fatal("expected AccessTree")
	}
	for _, an := range tree.Nodes {
		if an.Role == input.RoleRadio && an.Label == "Outside" && an.States&input.AccessDisabled == 0 {
			t.Fatalf("expected Outside mount radio disabled when AttachedPanel=false, states=%v", an.States)
		}
	}
}

func TestWorkbenchSelfAuditLayoutAndIdleZeroIssues(t *testing.T) {
	cli := newMockWorkbenchClient()
	// Keep initial self-audit tree crisp and concise so all visible rows fit viewport.
	cli.nodes = cli.nodes[:2]
	cli.auditLayout = ctl.AuditLayoutResult{NodeCount: 2}
	cli.auditIdle = ctl.AuditIdleResult{Idle: true}

	st := NewStore(cli)
	st.RefreshAll()
	st.SelectNode(2)

	tv, err := uitest.NewTestView(func(c *ui.Ctx) {
		RenderView(c, st)
	}, uitest.TestViewOptions{Width: 1120, Height: 760, Scale: 1, Backend: "software"})
	if err != nil {
		t.Fatalf("NewTestView: %v", err)
	}
	defer tv.Close()

	assertCleanAudit := func(label string) {
		t.Helper()
		tv.Settle(180)
		layoutRes := tv.View.DevAuditLayout()
		if len(layoutRes.Issues) != 0 {
			t.Fatalf("[%s] DevAuditLayout found %d issues: %+v", label, len(layoutRes.Issues), layoutRes.Issues)
		}
		idleRes := tv.View.DevAuditIdle()
		if !idleRes.Idle || idleRes.ActiveMotions != 0 || idleRes.PendingScopes != 0 || len(idleRes.Blockers) != 0 {
			t.Fatalf("[%s] DevAuditIdle not idle: %+v", label, idleRes)
		}
	}

	assertCleanAudit("TabElements-L2")

	st.ActiveLens.Set(LensL0)
	assertCleanAudit("TabElements-L0")

	st.ActiveTab.Set(TabControls)
	assertCleanAudit("TabControls")

	st.ActiveTab.Set(TabVault)
	assertCleanAudit("TabVault")
}
