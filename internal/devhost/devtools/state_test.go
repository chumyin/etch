package devtools

import (
	"encoding/json/jsontext"
	"encoding/json/v2"
	"strings"
	"testing"

	"github.com/ekesti/etch/internal/rt/probe"
	"github.com/ekesti/etch/internal/rt/probe/ctl"
	"github.com/ekesti/etch/ui"
)

type mockDevClient struct {
	caps ctl.Capabilities
	cmds []string
	resp map[string]any
}

func (m *mockDevClient) Command(line string) (ctl.Response, error) {
	m.cmds = append(m.cmds, line)
	if v, ok := m.resp[line]; ok {
		b, err := json.Marshal(v, ctl.JSONOptions())
		return ctl.Response{OK: true, Data: jsontext.Value(b)}, err
	}
	for k, v := range m.resp {
		if strings.HasPrefix(line, k) {
			b, err := json.Marshal(v, ctl.JSONOptions())
			return ctl.Response{OK: true, Data: jsontext.Value(b)}, err
		}
	}
	return ctl.Response{OK: true}, nil
}

func (m *mockDevClient) DoJSON(line string, dst any) error {
	resp, err := m.Command(line)
	if err != nil {
		return err
	}
	if len(resp.Data) == 0 || dst == nil {
		return nil
	}
	return json.Unmarshal(resp.Data, dst, ctl.JSONOptions())
}

func (m *mockDevClient) Capabilities() (ctl.Capabilities, error) {
	return m.caps, nil
}

func TestStoreRefreshAllTabsAndActions(t *testing.T) {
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
				{ID: 1, Kind: "Col", SegmentID: 10, Visible: true},
				{ID: 2, Parent: 1, Kind: "Text", Text: "Hello", TestID: "greeting", Visible: true},
			},
			"node override": ctl.NodeOverrideResult{
				Active: []ctl.NodeOverridePatch{{NodeID: 2}},
			},
			ctl.CmdWarnings: ctl.DevWarningsResult{Total: 1},
			ctl.CmdAudit + " layout": ctl.AuditLayoutResult{
				NodeCount: 2,
				Issues:    []ctl.LayoutIssue{{Kind: "overflow", NodeID: 2}},
			},
			ctl.CmdAudit + " idle":   ctl.AuditIdleResult{Idle: true},
			ctl.CmdAudit + " parity": ctl.AuditParityResult{OK: true, Backend: "metal"},
			ctl.CmdL1: ctl.L1Bundle{
				Surface: ctl.L1SurfaceInfo{FrameSeq: 12},
				Pacer:   ctl.L1PacerInfo{TargetHz: 120},
				Channels: []ctl.L1MotionTrack{
					{Kind: "spring", Slot: 1, Active: true, Value: 1, Target: 1},
				},
			},
			ctl.CmdXray: ctl.XrayBundle{Backend: "metal", Surfaces: 1},
			"frames --limit=240": []probe.FrameRecord{
				{Seq: 11, Frame: 11, Total: 4_000_000, ItemCount: 25},
				{Seq: 12, Frame: 12, Total: 5_000_000, ItemCount: 28},
			},
			ctl.CmdJank + " bundle --limit=64": ctl.JankBundleResult{
				ThresholdMS: 8.33,
				Frames:      []ctl.JankFrameEntry{{Seq: 12, TotalNS: 9_000_000}},
			},
			ctl.CmdCapture + " list": []ctl.FrameCaptureSummary{
				{CaptureID: 1, FrameSeq: 12, ItemCount: 28, SpanCount: 2},
			},
			ctl.CmdXray + " dump": ctl.FrameCaptureDump{
				Summary: ctl.FrameCaptureSummary{CaptureID: 1, ItemCount: 28, SpanCount: 2},
				Items:   []ctl.FrameCaptureItem{{Index: 0, Kind: "rect", NodeID: 2}},
			},
			ctl.CmdVault + " list": map[string]any{"keys": []string{"k1", "k2"}, "total_bytes": 128},
			"env":                  EnvState{Dark: true, Scale: 2},
			ctl.CmdTasks:           ctl.TasksResult{ActiveCount: 1},
		},
	}

	st := NewStore(cli)
	if err := st.RefreshAll(); err != nil {
		t.Fatalf("RefreshAll: %v", err)
	}
	if len(st.Nodes) != 2 || len(st.RootIDs) != 1 || st.RootIDs[0] != 1 {
		t.Fatalf("unexpected tree: nodes=%d roots=%v", len(st.Nodes), st.RootIDs)
	}
	if st.L1State.Pacer.TargetHz != 120 || len(st.L1State.Channels) != 1 {
		t.Fatalf("unexpected L1State: %+v", st.L1State)
	}
	if len(st.Frames) != 2 || len(st.Captures) != 1 || st.ActiveDump.Summary.CaptureID != 1 {
		t.Fatalf("unexpected perf state: frames=%d caps=%d", len(st.Frames), len(st.Captures))
	}
	if len(st.VaultKeys) != 2 || st.VaultBytes != 128 || !st.Env.Dark {
		t.Fatalf("unexpected vault/env state: keys=%v bytes=%d env=%+v", st.VaultKeys, st.VaultBytes, st.Env)
	}

	var copied string
	st.OnCopyText = func(txt string) { copied = txt }
	if _, err := st.ExportPerfTraceJSON(); err != nil || !strings.Contains(copied, "l1_bundle") {
		t.Fatalf("ExportPerfTraceJSON: err=%v copied=%q", err, copied)
	}
	if _, err := st.ExportCaptureJSON(1); err != nil || !strings.Contains(copied, `"capture_id": 1`) {
		t.Fatalf("ExportCaptureJSON: err=%v copied=%q", err, copied)
	}

	st.JumpTo(TabPerf, "timeline", "12", "Elements")
	if st.ActiveTab.Peek() != TabPerf || !st.IsJumpSpotlight(TabPerf, "timeline", "12") {
		t.Fatal("expected JumpTo spotlight to activate TabPerf")
	}
	st.ReturnFromJump()
	if st.ActiveTab.Peek() != TabElements {
		t.Fatalf("ReturnFromJump tab = %s, want elements", st.ActiveTab.Peek())
	}
}
