package devtools

import (
	"encoding/json"
	"strings"
	"sync"
	"testing"

	"github.com/ekesti/etch/rt/engine"
	"github.com/ekesti/etch/rt/probe"
	"github.com/ekesti/etch/rt/probe/ctl"
	"github.com/ekesti/etch/ui"
	"github.com/ekesti/etch/ui/uitest"
)

type tasksFakeClient struct {
	mu      sync.Mutex
	cleared bool
	nodes   []ui.DevNodeInfo
	tasks   ctl.TasksResult
}

func (f *tasksFakeClient) Command(line string) (ctl.Response, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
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
		return marshal(ctl.Capabilities{FrameCapture: true, StateVault: true, L1State: true})
	case "tree":
		return marshal(f.nodes)
	case ctl.CmdAuditLayout:
		return marshal(ctl.AuditLayoutResult{NodeCount: len(f.nodes)})
	case ctl.CmdTasks:
		if len(fields) > 1 && fields[1] == "clear" {
			f.cleared = true
			f.tasks.History = nil
		}
		return marshal(f.tasks)
	case ctl.CmdFrameCapture:
		return marshal([]ctl.FrameCaptureSummary{})
	case ctl.CmdJankBundle:
		return marshal(ctl.JankBundleResult{})
	case "frames":
		return marshal([]probe.FrameRecord{})
	default:
		return ctl.Response{OK: true}, nil
	}
}

func (f *tasksFakeClient) DoJSON(line string, dst any) error {
	resp, err := f.Command(line)
	if err != nil || dst == nil || len(resp.Data) == 0 {
		return err
	}
	return json.Unmarshal(resp.Data, dst)
}

func (f *tasksFakeClient) Capabilities() (ctl.Capabilities, error) {
	return ctl.Capabilities{FrameCapture: true, StateVault: true, L1State: true}, nil
}

func TestStoreTasksRefreshClearAndScopeLookup(t *testing.T) {
	t.Parallel()
	fc := &tasksFakeClient{
		nodes: []ui.DevNodeInfo{
			{ID: 1, Kind: "Col", Visible: true},
			{ID: 2, Parent: 1, Kind: "Box", ScopeID: 5, TestID: "worker", Visible: true, ActiveTasks: 1},
		},
		tasks: ctl.TasksResult{
			ActiveCount:    1,
			CancelingCount: 1,
			LeakSuspects:   1,
			TotalStarted:   3,
			TotalCompleted: 1,
			TotalCanceled:  1,
			TotalRestarts:  1,
			Active: []ctl.TaskInfo{
				{
					ID:           3,
					ScopeID:      5,
					NodeID:       2,
					TestID:       "worker",
					Key:          "user=42",
					KeyType:      "string",
					Status:       "canceling",
					CancelReason: "key_changed",
					AgeMS:        910,
					DrainMS:      650,
					Restarts:     1,
					LeakSuspect:  true,
				},
			},
			History: []ctl.TaskInfo{
				{
					ID:           2,
					ScopeID:      5,
					NodeID:       2,
					Key:          "user=41",
					Status:       "canceled",
					CancelReason: "key_changed",
					DurationMS:   25,
					DrainMS:      0.3,
				},
			},
		},
	}

	st := NewStore(fc)
	if err := st.RefreshForTabSync(TabElements); err != nil {
		t.Fatalf("RefreshForTabSync(TabElements): %v", err)
	}

	act, hist := st.TasksForScope(5)
	if len(act) != 1 || act[0].Key != "user=42" || !act[0].LeakSuspect {
		t.Fatalf("unexpected TasksForScope active: %+v", act)
	}
	if len(hist) != 1 || hist[0].CancelReason != "key_changed" {
		t.Fatalf("unexpected TasksForScope history: %+v", hist)
	}

	st.JumpToTasks()
	if got := st.ActiveTab.Peek(); got != TabPerf {
		t.Fatalf("JumpToTasks ActiveTab = %q, want %q", got, TabPerf)
	}
	if got := st.PerfSubView.Peek(); got != "tasks" {
		t.Fatalf("JumpToTasks PerfSubView = %q, want tasks", got)
	}

	if err := st.ClearTaskHistory(); err != nil {
		t.Fatalf("ClearTaskHistory: %v", err)
	}
	fc.mu.Lock()
	wasCleared := fc.cleared
	fc.mu.Unlock()
	if !wasCleared {
		t.Fatal("expected ClearTaskHistory to send 'tasks clear'")
	}
	if _, histAfter := st.TasksForScope(5); len(histAfter) != 0 {
		t.Fatalf("expected cleared scope history, got %+v", histAfter)
	}
}

func TestDevToolsRenderTasksXRayAndL2PropsIntegration(t *testing.T) {
	t.Parallel()
	fc := &tasksFakeClient{
		nodes: []ui.DevNodeInfo{
			{ID: 1, Kind: "Col", Bounds: ui.DevNodeInfo{}.Bounds, Visible: true},
			{ID: 2, Parent: 1, Kind: "Box", ScopeID: 5, TestID: "worker", Visible: true, ActiveTasks: 1},
		},
		tasks: ctl.TasksResult{
			ActiveCount:  1,
			TotalStarted: 2,
			Active: []ctl.TaskInfo{
				{
					ID:      2,
					ScopeID: 5,
					NodeID:  2,
					TestID:  "worker",
					Key:     "sync-feed",
					KeyType: "string",
					Status:  "running",
					AgeMS:   120,
				},
			},
			History: []ctl.TaskInfo{
				{
					ID:           1,
					ScopeID:      5,
					NodeID:       2,
					Key:          "init-feed",
					Status:       "done",
					DurationMS:   18.4,
				},
			},
		},
	}

	st := NewStore(fc)
	if err := st.RefreshForTabSync(TabElements); err != nil {
		t.Fatalf("RefreshForTabSync: %v", err)
	}
	st.SelectNode(2)

	tv, err := uitest.NewTestView(func(c *ui.Ctx) {
		RenderView(c, st)
	}, uitest.TestViewOptions{Width: 720, Height: 480, Scale: 1, Backend: "software"})
	if err != nil {
		t.Fatalf("NewTestView: %v", err)
	}
	defer tv.Close()

	// Frame 0 renders L2 Elements tab with T:1 tree badge and Props SCOPE TASKS card.
	tv.Settle(90)
	hasTestID := func(tid string) bool {
		for _, nd := range tv.View.Dev().TreeSnapshot() {
			if nd.TestID == tid {
				return true
			}
		}
		return false
	}
	if !hasTestID("devtools-insp-tab-props") {
		t.Fatal("expected Props sub-tab in Elements inspector")
	}
	xrayClickTestID(t, tv, "devtools-insp-tab-props")
	tv.Settle(30)
	if !hasTestID("devtools-props-open-tasks") {
		t.Fatal("expected SCOPE TASKS card (devtools-props-open-tasks) in Elements Props sub-tab")
	}

	// Click "Tasks X-Ray ->" in Props card to jump to Perf -> Tasks X-Ray sub-view.
	xrayClickTestID(t, tv, "devtools-props-open-tasks")
	tv.Settle(90)
	if st.ActiveTab.Peek() != TabPerf || st.PerfSubView.Peek() != "tasks" {
		t.Fatalf("expected TabPerf/tasks after JumpToTasks click, got tab=%q sub=%q", st.ActiveTab.Peek(), st.PerfSubView.Peek())
	}
	if !hasTestID("devtools-task-jump-2") || !hasTestID("devtools-tasks-refresh") || !hasTestID("devtools-tasks-clear") {
		t.Fatal("expected Tasks X-Ray toolbar buttons and row jump chip in rendered tree")
	}

	// Dismiss transient jump banner, settle, and compare against a fresh settled Perf/Tasks view.
	st.ClearJumpFocus()
	tv.Settle(90)
	w, hPx, got := tv.Readback()

	fresh, err := uitest.NewTestView(func(c *ui.Ctx) {
		RenderView(c, st)
	}, uitest.TestViewOptions{Width: 720, Height: 480, Scale: 1, Backend: "software"})
	if err != nil {
		t.Fatalf("fresh NewTestView: %v", err)
	}
	defer fresh.Close()
	fresh.Settle(90)
	_, _, want := fresh.Readback()
	if err := engine.ComparePixels("devtools-tasks-xray-settled-parity", got, want, w, hPx, 0); err != nil {
		t.Fatalf("settled Tasks X-Ray parity failed: %v", err)
	}

	// Clicking "-> #2" inside Tasks X-Ray jumps back to L2 node #2 in Elements.
	xrayClickTestID(t, tv, "devtools-task-jump-2")
	tv.Settle(90)
	if st.ActiveTab.Peek() != TabElements || st.SelectedNodeID.Peek() != 2 {
		t.Fatalf("expected jump back to Elements node #2, got tab=%q sel=%d", st.ActiveTab.Peek(), st.SelectedNodeID.Peek())
	}
}
