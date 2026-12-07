package devtools

import (
	"encoding/json"
	"fmt"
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
	case ctl.CmdAudit:
		if len(fields) > 1 && fields[1] == "idle" {
			return marshal(m.auditIdle)
		}
		return marshal(m.auditLayout)
	case ctl.CmdNode:
		if len(fields) >= 4 && fields[1] == "override" && fields[2] == "set" {
			raw := strings.TrimSpace(strings.TrimPrefix(line, ctl.CmdNode+" override set"))
			var patch ctl.NodeOverridePatch
			if err := json.Unmarshal([]byte(raw), &patch); err == nil {
				m.upsertOverrideLocked(patch)
			}
		} else if len(fields) >= 3 && fields[1] == "override" && fields[2] == "clear" {
			if len(fields) == 3 {
				m.overrides = ctl.NodeOverrideResult{}
			} else {
				var filtered []ctl.NodeOverridePatch
				for _, p := range m.overrides.Active {
					if p.NodeID != 0 && fields[3] != "0" && !strings.Contains(fields[3], "") {
						filtered = append(filtered, p)
					}
				}
				m.overrides.Active = filtered
				m.overrides.GoSnippet = ""
			}
		}
		return marshal(m.overrides)
	case ctl.CmdXray:
		return marshal(m.captures)
	case ctl.CmdJank:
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
	case ctl.CmdProbe:
		if len(fields) >= 4 && fields[1] == "overlay" && fields[2] == "set" {
			m.overlay = fields[3]
		}
		return marshal(map[string]string{"overlay": m.overlay})
	case ctl.CmdInput:
		return marshal(m.inputs)
	case "token":
		return marshal(m.tokens)
	case ctl.CmdVault:
		if len(fields) >= 2 && fields[1] == "clear" {
			m.vaultKeys = nil
		}
		return marshal(map[string]any{"keys": m.vaultKeys})
	case ctl.CmdMount:
		if len(fields) >= 3 && fields[1] == "set" {
			raw := strings.TrimSpace(strings.TrimPrefix(line, ctl.CmdMount+" set"))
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
	for _, n := range tv.View.Dev().TreeSnapshot() {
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
		ui.Box(c).Size(ui.Px(200), ui.Px(40)).Body(func() {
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

	// 1. Verify workbench root and virtualized 20px tree node hover + selection callbacks.
	_ = mustFindElementsNodeByTestID(t, tv, "devtools-workbench")
	treeNode := mustFindElementsNodeByTestID(t, tv, "devtools-node-tree")
	if treeNode.Bounds.W <= 0 || treeNode.Bounds.H <= 0 {
		t.Fatalf("expected non-zero devtools-node-tree bounds, got %+v", treeNode.Bounds)
	}

	// Row 1 (index 1) is node #2 ("hero-card") at Y = treeTop + 1*20 + 10.
	heroRowRect := geom.RectF{
		X: treeNode.Bounds.X,
		Y: treeNode.Bounds.Y + 20,
		W: treeNode.Bounds.W,
		H: 20,
	}

	tv.SendEvent(input.SurfaceEvent{
		Kind: input.PointerMove,
		X:    heroRowRect.X + 60,
		Y:    heroRowRect.Y + 10,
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

	elementsClickCenter(tv, heroRowRect)
	if st.SelectedNodeID.Peek() != 2 {
		t.Fatalf("expected SelectedNodeID=2 on tree row click, got %d", st.SelectedNodeID.Peek())
	}

	// Verify breadcrumb rendered for selected node #2, and clicking root crumb selects node #1.
	bcNode := mustFindElementsNodeByTestID(t, tv, "devtools-breadcrumb")
	elementsClickCenter(tv, geom.RectF{X: bcNode.Bounds.X + 20, Y: bcNode.Bounds.Y, W: 20, H: bcNode.Bounds.H})
	if st.SelectedNodeID.Peek() != 1 {
		t.Fatalf("expected clicking first breadcrumb to select root node 1, got %d", st.SelectedNodeID.Peek())
	}
	// Re-select node 2 via tree row 1.
	elementsClickCenter(tv, heroRowRect)
	if st.SelectedNodeID.Peek() != 2 {
		t.Fatalf("expected re-selecting node 2, got %d", st.SelectedNodeID.Peek())
	}

	// 2. Styles sub-tab interactive scrub override on top padding token.
	padTopNode := mustFindElementsNodeByTestID(t, tv, "devtools-pad-top")
	var padTopScrubBounds geom.RectF
	for _, n := range tv.View.Dev().TreeSnapshot() {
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
	if !cli.hasCmdPrefix(ctl.CmdNode + " override set") {
		t.Fatalf("expected Styles scrub to send node override set, cmds=%v", cli.cmds)
	}
	if st.Overrides.GoSnippet == "" {
		t.Fatal("expected non-empty GoSnippet after Styles scrub")
	}

	// 3. Live Edit in Styles: toggle ColorPicker, toggle visible, copy & reset overrides via on-demand diff strip.
	var copiedSnippet string
	prevCopy := copyClipboardFunc
	copyClipboardFunc = func(s string) { copiedSnippet = s }
	defer func() { copyClipboardFunc = prevCopy }()

	copyBtn := mustFindElementsNodeByTestID(t, tv, "devtools-snippet-copy")
	elementsClickCenter(tv, copyBtn.Bounds)
	if copiedSnippet == "" {
		t.Fatal("expected Copy Go button to copy non-empty GoSnippet")
	}

	bgToggle := mustFindElementsNodeByTestID(t, tv, "devtools-bg-picker-toggle")
	elementsClickCenter(tv, bgToggle.Bounds)
	pickerNode := mustFindElementsNodeByTestID(t, tv, "devtools-color-picker")
	if pickerNode.Bounds.W <= 0 {
		t.Fatal("expected expanded ColorPicker")
	}
	var svBounds geom.RectF
	for _, n := range tv.View.Dev().TreeSnapshot() {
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
		t.Fatal("expected node #2 Visible=false after clicking visible toggle")
	}

	resetBtn := mustFindElementsNodeByTestID(t, tv, "devtools-snippet-reset")
	elementsClickCenter(tv, resetBtn.Bounds)
	if !cli.hasCmdPrefix(ctl.CmdNode + " override clear") {
		t.Fatalf("expected Reset to send node override clear, cmds=%v", cli.cmds)
	}

	// 3b. Switch Inspector sub-tabs: Computed -> Props -> L0 -> Styles.
	compTab := mustFindElementsNodeByTestID(t, tv, "devtools-insp-tab-computed")
	elementsClickCenter(tv, compTab.Bounds)
	_ = mustFindElementsNodeByTestID(t, tv, "devtools-computed-pad-top")

	propsTab := mustFindElementsNodeByTestID(t, tv, "devtools-insp-tab-props")
	elementsClickCenter(tv, propsTab.Bounds)

	l0SubTab := mustFindElementsNodeByTestID(t, tv, "devtools-insp-tab-l0")
	elementsClickCenter(tv, l0SubTab.Bounds)
	_ = mustFindElementsNodeByTestID(t, tv, "devtools-l0-open-perf")

	stylesTab := mustFindElementsNodeByTestID(t, tv, "devtools-insp-tab-styles")
	elementsClickCenter(tv, stylesTab.Bounds)

	// 4. Filter L2 tree via TextInput.
	st.TreeFilter.Set("hero-title")
	tv.Settle(40)
	for _, n := range tv.View.Dev().TreeSnapshot() {
		if n.Kind == "Row" && strings.Contains(n.Label, "app-root") {
			t.Fatal("expected app-root to be filtered out when TreeFilter=\"hero-title\"")
		}
	}
	st.TreeFilter.Set("")
	tv.Settle(40)

	// 5. L0 Lens switch & jump back to L2 node.
	l0LensBtn := mustFindElementsNodeByTestID(t, tv, "devtools-lens-l0")
	elementsClickCenter(tv, l0LensBtn.Bounds)
	if st.ActiveLens.Peek() != LensL0 {
		t.Fatalf("expected ActiveLens=LensL0, got %v", st.ActiveLens.Peek())
	}
	jumpL2Btn := mustFindElementsNodeByTestID(t, tv, "devtools-layer-l2-4")
	elementsClickCenter(tv, jumpL2Btn.Bounds)
	if st.ActiveLens.Peek() != LensL2 || st.SelectedNodeID.Peek() != 2 {
		t.Fatalf("expected jump from L0 layer 4 to LensL2 node 2, got lens=%v id=%d", st.ActiveLens.Peek(), st.SelectedNodeID.Peek())
	}

	// 6. Tab switching via underline tabs -> Perf -> Controls -> Vault.
	perfTabBtn := mustFindElementsNodeByTestID(t, tv, "devtools-tab-perf")
	elementsClickCenter(tv, perfTabBtn.Bounds)
	if st.ActiveTab.Peek() != TabPerf || perfRenderCalls == 0 {
		t.Fatalf("expected TabPerf active and perfRenderCalls>0, got tab=%v calls=%d", st.ActiveTab.Peek(), perfRenderCalls)
	}

	ctrlTabBtn := mustFindElementsNodeByTestID(t, tv, "devtools-tab-controls")
	elementsClickCenter(tv, ctrlTabBtn.Bounds)
	if st.ActiveTab.Peek() != TabControls {
		t.Fatalf("expected TabControls active, got %v", st.ActiveTab.Peek())
	}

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
	if !cli.hasCmdPrefix("probe overlay set damage") {
		t.Fatalf("expected probe overlay set damage command, cmds=%v", cli.cmds)
	}

	// Click recent input attribution event row -> highlights & selects TargetNodeID=2.
	var inputRowBounds geom.RectF
	for _, n := range tv.View.Dev().TreeSnapshot() {
		if n.Kind == "Row" && n.Bounds.H == 22 && n.Bounds.W > 300 {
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
	vaultTabBtn := mustFindElementsNodeByTestID(t, tv, "devtools-tab-vault")
	elementsClickCenter(tv, vaultTabBtn.Bounds)
	if st.ActiveTab.Peek() != TabVault {
		t.Fatalf("expected TabVault active, got %v", st.ActiveTab.Peek())
	}
	clearBtn := mustFindElementsNodeByTestID(t, tv, "devtools-vault-clear")
	elementsClickCenter(tv, clearBtn.Bounds)
	confirmBtn := mustFindElementsNodeByTestID(t, tv, "devtools-vault-clear-confirm")
	elementsClickCenter(tv, confirmBtn.Bounds)
	if !cli.hasCmdPrefix(ctl.CmdVault + " clear") {
		t.Fatalf("expected vault clear command, cmds=%v", cli.cmds)
	}

	// 7. Header pick toggle, !N audit jump, mount cycler, and close button.
	pickerBtn := mustFindElementsNodeByTestID(t, tv, "devtools-pick-toggle")
	elementsClickCenter(tv, pickerBtn.Bounds)
	if !st.PickerActive.Peek() {
		t.Fatal("expected PickerActive=true after clicking pick toggle")
	}
	elementsClickCenter(tv, pickerBtn.Bounds)
	if st.PickerActive.Peek() {
		t.Fatal("expected PickerActive=false after second click")
	}

	elemTabBtn := mustFindElementsNodeByTestID(t, tv, "devtools-tab-elements")
	elementsClickCenter(tv, elemTabBtn.Bounds)
	auditJump := mustFindElementsNodeByTestID(t, tv, "devtools-audit-jump")
	elementsClickCenter(tv, auditJump.Bounds)
	if st.ActiveTab.Peek() != TabElements || st.SelectedNodeID.Peek() != 3 {
		t.Fatalf("expected audit jump to select node 3, got tab=%v id=%d", st.ActiveTab.Peek(), st.SelectedNodeID.Peek())
	}

	// 8. Mount cycler: cycles In -> Wing (when AttachedPanel=true), and skips Wing when AttachedPanel=false.
	mountCycleBtn := mustFindElementsNodeByTestID(t, tv, "devtools-mount-cycle")
	elementsClickCenter(tv, mountCycleBtn.Bounds)
	if st.Mount.Peek().Mode != ctl.MountAttachedPanel {
		t.Fatalf("expected MountAttachedPanel on mount cycle when AttachedPanel=true, got %v", st.Mount.Peek().Mode)
	}

	cli.mu.Lock()
	cli.caps.AttachedPanel = false
	cli.mu.Unlock()
	st.RefreshAll()
	tv.Settle(60)
	// Reset to MountInWindow and cycle -> should skip MountAttachedPanel and land on MountDetachedWindow.
	_ = st.RequestMount(ctl.MountConfig{Mode: ctl.MountInWindow, Open: true})
	tv.Settle(40)
	mountCycleBtn = mustFindElementsNodeByTestID(t, tv, "devtools-mount-cycle")
	elementsClickCenter(tv, mountCycleBtn.Bounds)
	if st.Mount.Peek().Mode != ctl.MountDetachedWindow {
		t.Fatalf("expected mount cycle to skip AttachedPanel and select MountDetachedWindow, got %v", st.Mount.Peek().Mode)
	}

	closeBtn := mustFindElementsNodeByTestID(t, tv, "devtools-close")
	elementsClickCenter(tv, closeBtn.Bounds)
	if st.Mount.Peek().Open {
		t.Fatal("expected devtools-close to set Mount.Open=false")
	}
}

func TestWorkbenchSelfAuditLayoutAndIdleZeroIssues(t *testing.T) {
	t.Parallel()
	cli := newMockWorkbenchClient()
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
		layoutRes := tv.View.Dev().AuditLayout()
		if len(layoutRes.Issues) != 0 {
			t.Fatalf("[%s] DevAuditLayout found %d issues: %+v", label, len(layoutRes.Issues), layoutRes.Issues)
		}
		idleRes := tv.View.Dev().AuditIdle()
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

func TestWorkbenchResponsiveZeroAuditIssues(t *testing.T) {
	t.Parallel()
	sizes := []struct {
		name string
		w, h int
	}{
		{"320x600", 320, 600},
		{"420x700", 420, 700},
		{"680x560", 680, 560},
		{"1100x700", 1100, 700},
	}

	for _, sz := range sizes {
		t.Run(sz.name, func(t *testing.T) {
			t.Parallel()
			cli := newMockWorkbenchClient()
			cli.auditLayout = ctl.AuditLayoutResult{NodeCount: 3}
			cli.auditIdle = ctl.AuditIdleResult{Idle: true}

			st := NewStore(cli)
			st.RefreshAll()
			st.SelectNode(2)

			tv, err := uitest.NewTestView(func(c *ui.Ctx) {
				RenderView(c, st)
			}, uitest.TestViewOptions{Width: sz.w, Height: sz.h, Scale: 1, Backend: "software"})
			if err != nil {
				t.Fatalf("NewTestView(%s): %v", sz.name, err)
			}
			defer tv.Close()
			tv.Harness.SetAccessibility(true)

			assertClean := func(label string) {
				t.Helper()
				tv.Settle(180)
				layoutRes := tv.View.Dev().AuditLayout()
				if len(layoutRes.Issues) != 0 {
					t.Fatalf("[%s/%s] DevAuditLayout found %d issues: %+v", sz.name, label, len(layoutRes.Issues), layoutRes.Issues)
				}
				idleRes := tv.View.Dev().AuditIdle()
				if !idleRes.Idle || idleRes.ActiveMotions != 0 || idleRes.PendingScopes != 0 || len(idleRes.Blockers) != 0 {
					t.Fatalf("[%s/%s] DevAuditIdle not idle: %+v", sz.name, label, idleRes)
				}
			}

			// TabElements + Styles subtab (default)
			assertClean("Elements-Styles")

			// TabElements + Computed, Props, L0 subtabs
			for _, sub := range []struct {
				name   string
				testID string
			}{
				{"Computed", "devtools-insp-tab-computed"},
				{"Props", "devtools-insp-tab-props"},
				{"L0", "devtools-insp-tab-l0"},
			} {
				btn := mustFindElementsNodeByTestID(t, tv, sub.testID)
				elementsClickCenter(tv, btn.Bounds)
				assertClean("Elements-" + sub.name)
			}

			// TabControls
			st.ActiveTab.Set(TabControls)
			assertClean("Controls")

			// TabVault
			st.ActiveTab.Set(TabVault)
			assertClean("Vault")
		})
	}
}

func TestElementsTreeVirtualized2000Nodes(t *testing.T) {
	t.Parallel()
	cli := newMockWorkbenchClient()
	nodes := make([]ui.DevNodeInfo, 0, 2000)
	nodes = append(nodes, ui.DevNodeInfo{
		ID: 1, Kind: "Col", TestID: "app-root",
		Bounds: geom.RectF{W: 1200, H: 800}, Visible: true, ChildCount: 199,
	})
	// 199 group nodes at depth 1 (IDs 2..200) and 1800 leaf nodes at depth 2..3 (IDs 201..2000).
	for id := 2; id <= 200; id++ {
		nodes = append(nodes, ui.DevNodeInfo{
			ID: ui.NodeID(id), Parent: 1, Kind: "Row",
			TestID: fmt.Sprintf("grp-%d", id),
			Bounds: geom.RectF{W: 400, H: 32}, Visible: true, ChildCount: 9,
		})
	}
	for id := 201; id <= 2000; id++ {
		parent := 2 + ((id - 201) % 199)
		if id > 1500 {
			// Put deeper nodes under id 201..400 so depth >= 2 exercises auto-expand on selection.
			parent = 201 + ((id - 1501) % 100)
		}
		nodes = append(nodes, ui.DevNodeInfo{
			ID: ui.NodeID(id), Parent: ui.NodeID(parent), Kind: "Text",
			Text:   fmt.Sprintf("Item %d", id),
			Bounds: geom.RectF{W: 120, H: 20}, Visible: true,
		})
	}
	cli.nodes = nodes
	cli.auditLayout = ctl.AuditLayoutResult{NodeCount: len(nodes)}
	cli.auditIdle = ctl.AuditIdleResult{Idle: true}

	st := NewStore(cli)
	st.RefreshAll()
	if len(st.Nodes) != 2000 {
		t.Fatalf("expected 2000 nodes in store, got %d", len(st.Nodes))
	}

	tv, err := uitest.NewTestView(func(c *ui.Ctx) {
		RenderView(c, st)
	}, uitest.TestViewOptions{Width: 960, Height: 640, Scale: 1, Backend: "software"})
	if err != nil {
		t.Fatalf("NewTestView: %v", err)
	}
	defer tv.Close()
	tv.Harness.SetAccessibility(true)
	tv.Settle(120)

	treeItemRole := fmt.Sprintf("role(%d)", input.RoleTreeItem)
	treeRows := 0
	for _, n := range tv.View.Dev().TreeSnapshot() {
		if n.Role == treeItemRole {
			treeRows++
		}
	}
	if treeRows == 0 || treeRows >= 80 {
		t.Fatalf("expected virtualized O(viewport) tree rows (1..79) for 2000 nodes, got %d", treeRows)
	}

	// Selecting a deep node (#1600) should auto-expand its ancestors without hanging or exploding row count.
	st.SelectNode(1600)
	tv.Settle(60)
	treeRowsAfter := 0
	for _, n := range tv.View.Dev().TreeSnapshot() {
		if n.Role == treeItemRole {
			treeRowsAfter++
		}
	}
	if treeRowsAfter == 0 || treeRowsAfter >= 80 {
		t.Fatalf("expected virtualized O(viewport) tree rows (<80) after deep selection, got %d", treeRowsAfter)
	}
}

func TestElementsTreeUpdatesOnAsyncRevBumpInsideResponsive(t *testing.T) {
	t.Parallel()
	cli := newMockWorkbenchClient()
	populatedNodes := append([]ui.DevNodeInfo(nil), cli.nodes...)
	cli.nodes = nil
	cli.auditLayout = ctl.AuditLayoutResult{NodeCount: 0}
	cli.auditIdle = ctl.AuditIdleResult{Idle: true}

	st := NewStore(cli)
	st.RefreshAll()
	if len(st.Nodes) != 0 {
		t.Fatalf("expected initially empty Store.Nodes, got %d", len(st.Nodes))
	}

	tv, err := uitest.NewTestView(func(c *ui.Ctx) {
		RenderView(c, st)
	}, uitest.TestViewOptions{Width: 960, Height: 640, Scale: 1, Backend: "software"})
	if err != nil {
		t.Fatalf("NewTestView: %v", err)
	}
	defer tv.Close()
	tv.Harness.SetAccessibility(true)
	tv.Settle(120)

	treeItemRole := fmt.Sprintf("role(%d)", input.RoleTreeItem)
	countTreeRows := func() int {
		n := 0
		for _, nd := range tv.View.Dev().TreeSnapshot() {
			if nd.Role == treeItemRole {
				n++
			}
		}
		return n
	}

	if got := countTreeRows(); got != 0 {
		t.Fatalf("expected 0 tree rows before async populate, got %d", got)
	}
	_ = mustFindElementsNodeByTestID(t, tv, "devtools-tree-sync")

	// Simulate async RPC completion populating Store.Nodes + calling st.Bump()
	// with ZERO pointer movement or viewport resize.
	st.mu.Lock()
	st.Nodes = populatedNodes
	st.NodeByID = map[uint64]ui.DevNodeInfo{
		1: populatedNodes[0],
		2: populatedNodes[1],
		3: populatedNodes[2],
	}
	st.NodeChildren = map[uint64][]uint64{
		1: {2},
		2: {3},
	}
	st.RootIDs = []uint64{1}
	st.AuditLayout = ctl.AuditLayoutResult{
		NodeCount: len(populatedNodes),
		Issues: []ctl.LayoutIssue{
			{Kind: "clipped_overflow", NodeID: 3, TestID: "hero-title", Detail: "async issue"},
		},
	}
	st.mu.Unlock()
	st.Bump()
	tv.Settle(60)

	if got := countTreeRows(); got != 3 {
		t.Fatalf("expected 3 RoleTreeItem rows after st.Bump() without pointer/resize, got %d", got)
	}
	// Verify header Responsive scope also rebuilt on st.Bump() to show Controls issue badge / audit jump.
	_ = mustFindElementsNodeByTestID(t, tv, "devtools-audit-jump")
	if layoutRes := tv.View.Dev().AuditLayout(); len(layoutRes.Issues) != 0 {
		t.Fatalf("expected 0 layout audit issues, got %+v", layoutRes.Issues)
	}
	if idleRes := tv.View.Dev().AuditIdle(); !idleRes.Idle || idleRes.ActiveMotions != 0 || idleRes.PendingScopes != 0 {
		t.Fatalf("expected idle state after settle, got %+v", idleRes)
	}
}

func readbackSampleRGB(t *testing.T, tv *uitest.TestView, b geom.RectF) (r, g, bl uint8) {
	t.Helper()
	w, h, pix := tv.Readback()
	x := int(b.X + 3)
	y := int(b.Y + 4)
	if x < 0 || y < 0 || x >= w || y >= h {
		t.Fatalf("sample point (%d,%d) out of readback bounds (%d,%d) for rect %+v", x, y, w, h, b)
	}
	off := (y*w + x) * 4
	return pix[off], pix[off+1], pix[off+2]
}

func approxRGB(r, g, b uint8, col ui.Color) bool {
	wr := uint8(col.R*255 + 0.5)
	wg := uint8(col.G*255 + 0.5)
	wb := uint8(col.B*255 + 0.5)
	absDiff := func(a, b uint8) int {
		d := int(a) - int(b)
		if d < 0 {
			return -d
		}
		return d
	}
	return absDiff(r, wr) <= 3 && absDiff(g, wg) <= 3 && absDiff(b, wb) <= 3
}

func TestButtonGroupHoverDoesNotLeakToSiblings(t *testing.T) {
	t.Parallel()
	cli := newMockWorkbenchClient()
	cli.auditLayout = ctl.AuditLayoutResult{NodeCount: 3}
	cli.auditIdle = ctl.AuditIdleResult{Idle: true}

	st := NewStore(cli)
	st.RefreshAll()

	tv, err := uitest.NewTestView(func(c *ui.Ctx) {
		RenderView(c, st)
	}, uitest.TestViewOptions{Width: 1060, Height: 680, Scale: 1, Backend: "software"})
	if err != nil {
		t.Fatalf("NewTestView: %v", err)
	}
	defer tv.Close()
	tv.Harness.SetAccessibility(true)
	tv.Settle(120)

	// 1. Header tabs: Elements is active; hovering Elements must NOT highlight Perf/Controls/Vault.
	elemTab := mustFindElementsNodeByTestID(t, tv, "devtools-tab-elements")
	perfTab := mustFindElementsNodeByTestID(t, tv, "devtools-tab-perf")
	ctrlTab := mustFindElementsNodeByTestID(t, tv, "devtools-tab-controls")
	perfRestR, perfRestG, perfRestB := readbackSampleRGB(t, tv, perfTab.Bounds)

	tv.SendEvent(input.SurfaceEvent{
		Kind: input.PointerMove,
		X:    elemTab.Bounds.X + elemTab.Bounds.W*0.5,
		Y:    elemTab.Bounds.Y + elemTab.Bounds.H*0.5,
	})
	tv.Settle(30)

	elemTab = mustFindElementsNodeByTestID(t, tv, "devtools-tab-elements")
	perfTab = mustFindElementsNodeByTestID(t, tv, "devtools-tab-perf")
	ctrlTab = mustFindElementsNodeByTestID(t, tv, "devtools-tab-controls")
	if !elemTab.Hovered || perfTab.Hovered || ctrlTab.Hovered {
		t.Fatalf("unexpected header tab hover flags when hovering Elements: elem=%v perf=%v ctrl=%v",
			elemTab.Hovered, perfTab.Hovered, ctrlTab.Hovered)
	}
	pr, pg, pb := readbackSampleRGB(t, tv, perfTab.Bounds)
	if pr != perfRestR || pg != perfRestG || pb != perfRestB {
		t.Fatalf("Perf tab bg changed when hovering Elements: got (%d,%d,%d), want resting (%d,%d,%d)",
			pr, pg, pb, perfRestR, perfRestG, perfRestB)
	}

	// Hover inactive Perf tab -> ONLY Perf gets ColHover; Controls stays at resting bg.
	tv.SendEvent(input.SurfaceEvent{
		Kind: input.PointerMove,
		X:    perfTab.Bounds.X + perfTab.Bounds.W*0.5,
		Y:    perfTab.Bounds.Y + perfTab.Bounds.H*0.5,
	})
	tv.Settle(30)

	elemTab = mustFindElementsNodeByTestID(t, tv, "devtools-tab-elements")
	perfTab = mustFindElementsNodeByTestID(t, tv, "devtools-tab-perf")
	ctrlTab = mustFindElementsNodeByTestID(t, tv, "devtools-tab-controls")
	if elemTab.Hovered || !perfTab.Hovered || ctrlTab.Hovered {
		t.Fatalf("unexpected header tab hover flags when hovering Perf: elem=%v perf=%v ctrl=%v",
			elemTab.Hovered, perfTab.Hovered, ctrlTab.Hovered)
	}
	pr, pg, pb = readbackSampleRGB(t, tv, perfTab.Bounds)
	if !approxRGB(pr, pg, pb, ColHover) {
		t.Fatalf("expected hovered Perf tab to use ColHover, got (%d,%d,%d)", pr, pg, pb)
	}
	cr, cg, cb := readbackSampleRGB(t, tv, ctrlTab.Bounds)
	if approxRGB(cr, cg, cb, ColHover) {
		t.Fatalf("Controls tab leaked hover background (%d,%d,%d) while Perf hovered", cr, cg, cb)
	}

	// 2. Switch to TabControls, select 2x so 1x is inactive, then hover 1x inside Scale group.
	elementsClickCenter(tv, ctrlTab.Bounds)
	scale2x := mustFindElementsNodeByTestID(t, tv, "devtools-env-scale-2x")
	elementsClickCenter(tv, scale2x.Bounds)

	// Move pointer away from the Scale group first to record clean resting colors.
	tv.SendEvent(input.SurfaceEvent{Kind: input.PointerMove, X: 900, Y: 500})
	tv.Settle(30)

	scale1x := mustFindElementsNodeByTestID(t, tv, "devtools-env-scale-1x")
	scale2x = mustFindElementsNodeByTestID(t, tv, "devtools-env-scale-2x")
	scale3x := mustFindElementsNodeByTestID(t, tv, "devtools-env-scale-3x")
	r2Rest, g2Rest, b2Rest := readbackSampleRGB(t, tv, scale2x.Bounds)
	r3Rest, g3Rest, b3Rest := readbackSampleRGB(t, tv, scale3x.Bounds)

	tv.SendEvent(input.SurfaceEvent{
		Kind: input.PointerMove,
		X:    scale1x.Bounds.X + scale1x.Bounds.W*0.5,
		Y:    scale1x.Bounds.Y + scale1x.Bounds.H*0.5,
	})
	tv.Settle(30)

	scale1x = mustFindElementsNodeByTestID(t, tv, "devtools-env-scale-1x")
	scale2x = mustFindElementsNodeByTestID(t, tv, "devtools-env-scale-2x")
	scale3x = mustFindElementsNodeByTestID(t, tv, "devtools-env-scale-3x")
	if !scale1x.Hovered || scale2x.Hovered || scale3x.Hovered {
		t.Fatalf("unexpected Scale button hover flags: 1x=%v 2x=%v 3x=%v",
			scale1x.Hovered, scale2x.Hovered, scale3x.Hovered)
	}

	r1, g1, b1 := readbackSampleRGB(t, tv, scale1x.Bounds)
	if !approxRGB(r1, g1, b1, ColHover) {
		t.Fatalf("expected hovered 1x pill to have ColHover background, got (%d,%d,%d)", r1, g1, b1)
	}
	r2, g2, b2 := readbackSampleRGB(t, tv, scale2x.Bounds)
	if r2 != r2Rest || g2 != g2Rest || b2 != b2Rest {
		t.Fatalf("2x pill background changed on 1x hover: got (%d,%d,%d), want resting (%d,%d,%d)",
			r2, g2, b2, r2Rest, g2Rest, b2Rest)
	}
	r3, g3, b3 := readbackSampleRGB(t, tv, scale3x.Bounds)
	if r3 != r3Rest || g3 != g3Rest || b3 != b3Rest {
		t.Fatalf("3x pill background changed on 1x hover: got (%d,%d,%d), want resting (%d,%d,%d)",
			r3, g3, b3, r3Rest, g3Rest, b3Rest)
	}
}

func TestFlexBadgeTogglePinsOverlayAndAuditOutlinesToggle(t *testing.T) {
	t.Parallel()
	cli := newMockWorkbenchClient()
	st := NewStore(cli)
	if err := st.RefreshTreeSync(); err != nil {
		t.Fatalf("RefreshTreeSync: %v", err)
	}
	st.SelectNode(1)

	tv, err := uitest.NewTestView(func(c *ui.Ctx) {
		RenderView(c, st)
	}, uitest.TestViewOptions{Width: 960, Height: 640, Scale: 1, Backend: "software"})
	if err != nil {
		t.Fatalf("NewTestView: %v", err)
	}
	defer tv.Close()
	tv.Harness.SetAccessibility(true)
	tv.Settle(90)

	treeNode := mustFindElementsNodeByTestID(t, tv, "devtools-node-tree")
	flexToggle := mustFindElementsNodeByTestID(t, tv, "devtools-flex-toggle-2")
	// VirtualList positions row 1 via TranslateY at treeNode.Bounds.Y + 20.
	flexRect := geom.RectF{
		X: flexToggle.Bounds.X,
		Y: treeNode.Bounds.Y + 20,
		W: flexToggle.Bounds.W,
		H: 20,
	}
	// Hovering over the flex badge / row before clicking must NOT break click activation.
	tv.SendEvent(input.SurfaceEvent{
		Kind: input.PointerMove,
		X:    flexRect.X + flexRect.W*0.5,
		Y:    flexRect.Y + flexRect.H*0.5,
	})
	tv.Settle(30)
	elementsClickCenter(tv, flexRect)

	if !st.IsFlexPinned(2) {
		t.Fatal("expected clicking devtools-flex-toggle-2 to pin flex overlay for node #2")
	}
	if st.SelectedNodeID.Peek() != 1 {
		t.Fatalf("expected clicking flex toggle not to clobber SelectedNodeID=1, got %d", st.SelectedNodeID.Peek())
	}

	// Second click unpins cleanly.
	elementsClickCenter(tv, flexRect)
	if st.IsFlexPinned(2) {
		t.Fatal("expected second click on devtools-flex-toggle-2 to unpin flex overlay for node #2")
	}

	// Switch to Controls and toggle Audit Outlines pill.
	ctrlTab := mustFindElementsNodeByTestID(t, tv, "devtools-tab-controls")
	elementsClickCenter(tv, ctrlTab.Bounds)
	auditBtn := mustFindElementsNodeByTestID(t, tv, "devtools-overlay-audit-outlines")
	if st.ShowAuditOverlay.Peek() {
		t.Fatal("expected ShowAuditOverlay default false")
	}
	elementsClickCenter(tv, auditBtn.Bounds)
	if !st.ShowAuditOverlay.Peek() {
		t.Fatal("expected clicking Audit Outlines toggle to enable ShowAuditOverlay")
	}
}

func TestControlsL2WarningsRenderAndJump(t *testing.T) {
	t.Parallel()
	cli := newMockWorkbenchClient()
	cli.auditLayout = ctl.AuditLayoutResult{NodeCount: 3}
	cli.auditIdle = ctl.AuditIdleResult{Idle: true}

	st := NewStore(cli)
	st.RefreshAll()
	st.mu.Lock()
	st.Warnings = ctl.DevWarningsResult{
		Warnings: []ctl.DevDiagnostic{{
			Code:     "DUPLICATE_KEY",
			Severity: "warn",
			Message:  "duplicate key",
			Callsite: "view.go:19",
			NodeID:   2,
			Count:    1,
		}},
		Total: 1,
	}
	st.mu.Unlock()
	st.ActiveTab.Set(TabControls)
	st.bump()

	tv, err := uitest.NewTestView(func(c *ui.Ctx) {
		RenderView(c, st)
	}, uitest.TestViewOptions{Width: 680, Height: 600, Scale: 1, Backend: "software"})
	if err != nil {
		t.Fatalf("NewTestView: %v", err)
	}
	defer tv.Close()
	tv.Harness.SetAccessibility(true)
	tv.Settle(90)

	if _, ok := mustFindElementsNodeByTestID(t, tv, "devtools-controls-warnings"), true; !ok {
		t.Fatal("missing devtools-controls-warnings")
	}
	warnRow := mustFindElementsNodeByTestID(t, tv, "devtools-warning-row-0")
	elementsClickCenter(tv, warnRow.Bounds)
	if st.ActiveTab.Peek() != TabElements || st.SelectedNodeID.Peek() != 2 {
		t.Fatalf("expected warning row click to jump to TabElements node 2, got tab=%v node=%d",
			st.ActiveTab.Peek(), st.SelectedNodeID.Peek())
	}
}
