package devtools

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/ekesti/etch/rt/probe"
	"github.com/ekesti/etch/rt/probe/ctl"
	"github.com/ekesti/etch/ui"
	"github.com/ekesti/etch/ui/uitest"
)

type fakeDevClient struct {
	cmds    []string
	nodes   []ui.DevNodeInfo
	caps    ctl.Capabilities
	capture ctl.FrameCaptureSummary
}

func (f *fakeDevClient) Command(line string) (ctl.Response, error) {
	f.cmds = append(f.cmds, line)
	cmd := strings.Fields(line)[0]
	marshal := func(v any) (ctl.Response, error) {
		b, _ := json.Marshal(v)
		return ctl.Response{OK: true, Data: b}, nil
	}
	switch cmd {
	case ctl.CmdCapabilities:
		return marshal(f.caps)
	case "tree":
		return marshal(f.nodes)
	case ctl.CmdAudit:
		if strings.Contains(line, "idle") {
			return marshal(ctl.AuditIdleResult{Idle: true})
		}
		return marshal(ctl.AuditLayoutResult{NodeCount: len(f.nodes)})
	case ctl.CmdNode:
		return marshal(ctl.NodeOverrideResult{})
	case ctl.CmdXray:
		if strings.Contains(line, "list") {
			return marshal([]ctl.FrameCaptureSummary{f.capture})
		}
		return marshal(f.capture)
	case ctl.CmdPixel:
		return marshal(ctl.ExplainPixelResult{X: 12, Y: 24, Hex: "#38BDF8FF"})
	case ctl.CmdJank:
		return marshal(ctl.JankBundleResult{ThresholdMS: 16.6})
	case ctl.CmdInput:
		return marshal(ctl.ExplainInputResult{})
	case ctl.CmdVault:
		return marshal(map[string]any{"keys": []string{"scroll.main"}})
	case ctl.CmdMount:
		return marshal(ctl.MountConfig{Mode: ctl.MountInWindow, Edge: "bottom", Open: true})
	case "env":
		return marshal(EnvState{Dark: true, Scale: 2})
	case "motion":
		return marshal(map[string]any{"scale": 1.0})
	case ctl.CmdProbe:
		return marshal(map[string]string{"overlay": "off"})
	case "token":
		return marshal(TokenState{Colors: []string{"accent"}, Floats: []string{"gap"}})
	case "frames":
		return marshal([]any{})
	default:
		return ctl.Response{OK: true}, nil
	}
}

func (f *fakeDevClient) DoJSON(line string, dst any) error {
	resp, err := f.Command(line)
	if err != nil || dst == nil || len(resp.Data) == 0 {
		return err
	}
	return json.Unmarshal(resp.Data, dst)
}

func (f *fakeDevClient) Capabilities() (ctl.Capabilities, error) {
	return f.caps, nil
}

func TestStoreCrossNavigationAndEtchMark(t *testing.T) {
	t.Parallel()
	cli := &fakeDevClient{
		caps: ctl.Capabilities{LiveHost: true, AttachedPanel: true, FrameCapture: true, ExplainPixel: true, StateVault: true},
		nodes: []ui.DevNodeInfo{
			{ID: 1, Kind: "Col", TestID: "root", LayerID: 0},
			{ID: 2, Parent: 1, Kind: "Row", TestID: "header", LayerID: 2},
			{ID: 3, Parent: 2, Kind: "Text", Label: "Etch", LayerID: 2},
		},
		capture: ctl.FrameCaptureSummary{CaptureID: 7, PrimCount: 40, BatchCount: 3},
	}

	st := NewStore(cli)
	var lastHoverID uint64
	st.OnHoverNodeChange = func(n *ui.DevNodeInfo) {
		if n != nil {
			lastHoverID = uint64(n.ID)
		} else {
			lastHoverID = 0
		}
	}

	st.RefreshAll()
	if len(st.Nodes) != 3 || len(st.RootIDs) != 1 || st.VaultKeys[0] != "scroll.main" {
		t.Fatalf("unexpected store refresh state: nodes=%d roots=%v vault=%v", len(st.Nodes), st.RootIDs, st.VaultKeys)
	}

	st.HoverNode(2)
	if lastHoverID != 2 {
		t.Fatalf("expected OnHoverNodeChange id=2, got %d", lastHoverID)
	}

	chain := st.AncestorChain(3)
	if len(chain) != 3 || chain[0].ID != 1 || chain[2].ID != 3 {
		t.Fatalf("unexpected ancestor chain: %+v", chain)
	}

	st.JumpToLayer(2)
	if st.ActiveTab.Peek() != TabElements || st.ActiveLens.Peek() != LensL0 || st.SelectedLayerID.Peek() != 2 {
		t.Fatalf("unexpected JumpToLayer state: tab=%v lens=%v layer=%d", st.ActiveTab.Peek(), st.ActiveLens.Peek(), st.SelectedLayerID.Peek())
	}

	if err := st.JumpToPixel(12, 24); err != nil {
		t.Fatalf("JumpToPixel: %v", err)
	}
	if st.ActiveTab.Peek() != TabPerf || st.PixelExplain.Hex != "#38BDF8FF" {
		t.Fatalf("unexpected JumpToPixel state: tab=%v explain=%+v", st.ActiveTab.Peek(), st.PixelExplain)
	}

	st.JumpToCapture(7)
	if st.ActiveCapture.CaptureID != 7 || st.SelectedCaptureIdx.Peek() != 0 {
		t.Fatalf("unexpected JumpToCapture state: cap=%+v idx=%d", st.ActiveCapture, st.SelectedCaptureIdx.Peek())
	}

	// Render pure-geometry RenderEtchMark cleanly in software test view.
	tv, err := uitest.NewTestView(func(c *ui.Ctx) {
		ui.Box(c).Size(ui.Px(40), ui.Px(40)).Body(func() {
			RenderEtchMark(c, 18, ColIce)
		})
	}, uitest.TestViewOptions{Width: 40, Height: 40, Scale: 1, Backend: "software"})
	if err != nil {
		t.Fatalf("NewTestView: %v", err)
	}
	defer tv.Close()
	tv.StepFrame(0)
	if len(tv.View.Dev().TreeSnapshot()) < 4 {
		t.Fatalf("expected RenderEtchMark child bars, got %d nodes", len(tv.View.Dev().TreeSnapshot()))
	}
}

func TestStoreResetForReloadClearsDiagnosticsPreservesPrefs(t *testing.T) {
	t.Parallel()
	st := NewStore(nil)

	// Populate user preferences / workbench workflow state (must survive reload).
	st.ActiveTab.Set(TabPerf)
	st.ActiveLens.Set(LensL0)
	st.PerfLive.Set(false)
	st.PerfRecording.Set(false)
	st.ShowAuditOverlay.Set(true)
	st.TreeFilter.Set("btn")

	// Populate per-build diagnostics, perf history, captures, and transient banners (must clear).
	st.Frames = []probe.FrameRecord{{Seq: 1, Frame: 1, Draws: 2, Instances: 4}}
	st.JankBundle = ctl.JankBundleResult{
		ThresholdMS: 16.6,
		Frames: []ctl.JankFrameEntry{
			{Seq: 1, TotalNS: int64(22 * time.Millisecond)},
			{Seq: 2, TotalNS: int64(25 * time.Millisecond)},
		},
	}
	st.Captures = []ctl.FrameCaptureSummary{{CaptureID: 5}}
	st.ActiveCapture = ctl.FrameCaptureSummary{CaptureID: 5}
	st.Warnings = ctl.DevWarningsResult{
		Warnings: []ctl.DevDiagnostic{{Code: "dup_key", Message: "duplicate key"}},
		Total:    1,
	}
	st.AuditLayout = ctl.AuditLayoutResult{
		Issues: []ctl.LayoutIssue{{Kind: "overflow", Detail: "clipped"}},
	}
	st.Tasks = ctl.TasksResult{LeakSuspects: 1}
	st.LastError = "transient swap error"
	st.ToastMessage.Set("Copied")
	st.JumpFocus.Set(JumpFocus{Tab: TabElements, TargetKey: "n2", SourceLabel: "Perf"})
	st.SelectedCaptureIdx.Set(0)
	st.SelectedPerfFrame.Set(0)
	st.SelectedJankSeq.Set(2)
	st.ScrubMaxPrim.Set(10)
	st.ScrubMaxBatch.Set(2)

	ovr, scrub, warnCount, jankCount := st.DiagnosticsSummary()
	if !ovr || !scrub || warnCount != 3 || jankCount != 2 {
		t.Fatalf("pre-reset DiagnosticsSummary = (%v,%v,%d,%d), want (true,true,3,2)", ovr, scrub, warnCount, jankCount)
	}

	st.ResetForReload()

	ovr, scrub, warnCount, jankCount = st.DiagnosticsSummary()
	if ovr || scrub || warnCount != 0 || jankCount != 0 {
		t.Fatalf("post-reset DiagnosticsSummary = (%v,%v,%d,%d), want (false,false,0,0)", ovr, scrub, warnCount, jankCount)
	}
	if len(st.Frames) != 0 || len(st.JankBundle.Frames) != 0 || st.JankBundle.ThresholdMS != 16.6 {
		t.Fatalf("expected Frames/JankBundle.Frames cleared and ThresholdMS preserved: frames=%d jank=%+v", len(st.Frames), st.JankBundle)
	}
	if len(st.Captures) != 0 || st.ActiveCapture.CaptureID != 0 || len(st.Warnings.Warnings) != 0 ||
		len(st.AuditLayout.Issues) != 0 || st.Tasks.LeakSuspects != 0 || st.LastError != "" ||
		st.ToastMessage.Peek() != "" || st.JumpFocus.Peek().TargetKey != "" ||
		st.SelectedCaptureIdx.Peek() != -1 || st.SelectedPerfFrame.Peek() != -1 || st.SelectedJankSeq.Peek() != 0 {
		t.Fatal("expected per-build diagnostics, banners, and selections cleared")
	}

	if st.ActiveTab.Peek() != TabPerf || st.ActiveLens.Peek() != LensL0 ||
		st.PerfLive.Peek() || st.PerfRecording.Peek() || !st.ShowAuditOverlay.Peek() ||
		st.TreeFilter.Peek() != "btn" {
		t.Fatal("expected user preferences preserved across ResetForReload")
	}
}
