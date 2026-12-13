package ctl

import (
	"os"
	"path/filepath"
	"runtime"
	"testing"
	"time"

	"github.com/ekesti/etch/internal/os/driver"
	"github.com/ekesti/etch/internal/os/input"
	"github.com/ekesti/etch/internal/rt/probe"
)

func TestResolveSessionAddrPrefersLiveOverApp(t *testing.T) {
	dir := t.TempDir()
	regFile := filepath.Join(dir, "sessions.json")
	t.Setenv("ETCH_DEV_SESSIONS_FILE", regFile)

	proj := filepath.Join(dir, "proj")
	if err := os.MkdirAll(proj, 0o755); err != nil {
		t.Fatalf("mkdir: %v", err)
	}
	now := time.Now().UnixNano()
	if err := RegisterSession(SessionRecord{
		PID:       os.Getpid(),
		Addr:      "127.0.0.1:49735",
		CWD:       proj,
		App:       "IncipitLiveHost",
		Mode:      "live",
		StartedAt: now,
	}); err != nil {
		t.Fatalf("register live: %v", err)
	}
	// Child app starts AFTER live host; ResolveSessionAddr must still prefer mode=="live".
	if err := RegisterSession(SessionRecord{
		PID:       os.Getpid(),
		Addr:      "127.0.0.1:49736",
		CWD:       proj,
		App:       "Incipit",
		Mode:      "app",
		StartedAt: now + int64(time.Second),
	}); err != nil {
		t.Fatalf("register app: %v", err)
	}

	got, err := ResolveSessionAddr(proj)
	if err != nil || got != "127.0.0.1:49735" {
		t.Fatalf("ResolveSessionAddr(exact) = (%q, %v), want 127.0.0.1:49735", got, err)
	}
	// Cross-CWD single project pair should also resolve cleanly to live host without ambiguity.
	other := filepath.Join(dir, "unrelated")
	_ = os.MkdirAll(other, 0o755)
	got, err = ResolveSessionAddr(other)
	if err != nil || got != "127.0.0.1:49735" {
		t.Fatalf("ResolveSessionAddr(cross-cwd pair) = (%q, %v), want 127.0.0.1:49735", got, err)
	}
}

func TestExecuteInputCommandSelectorsScrollDragKeyType(t *testing.T) {
	nodes := []NodeTargetCandidate{
		{ID: 10, TestID: "new-btn", Label: "New Sheet", Text: "New Sheet", Bounds: Rect{X: 100, Y: 200, W: 80, H: 40}, Visible: true},
		{ID: 11, TestID: "list", Bounds: Rect{X: 300, Y: 100, W: 200, H: 400}, Visible: true},
	}

	var got []driver.SurfaceEvent
	var menuClicked int
	menus := []*driver.Menu{
		{
			Items: []*driver.MenuItem{
				{ID: 42, Label: "New Sheet", Accelerator: "CmdOrCtrl+N", Enabled: true, Visible: true},
			},
		},
	}
	deps := InputExecDeps{
		Dispatch: func(ev driver.SurfaceEvent) (driver.EventOutcome, error) {
			got = append(got, ev)
			if ev.Kind == input.KeyPressed && ev.Mods == 0 && ev.Text != "" {
				return driver.OutcomeTextInput, nil
			}
			return driver.OutcomeHandled, nil
		},
		Nodes:    func() ([]NodeTargetCandidate, error) { return nodes, nil },
		Viewport: func() (float64, float64) { return 800, 600 },
		TryMenuShortcut: func(k input.Key, mods input.Modifiers, roles bool) bool {
			if id, ok := MatchMenuShortcut(menus, k, mods, roles); ok {
				menuClicked = id
				return true
			}
			return false
		},
	}

	// 1. click --test-id
	resAny, err := ExecuteInputCommand([]string{"click", "--test-id", "new-btn"}, "click --test-id new-btn", deps)
	if err != nil {
		t.Fatalf("click --test-id: %v", err)
	}
	res := resAny.(InputActionResult)
	if res.NodeID != 10 || res.TestID != "new-btn" || res.X != 140 || res.Y != 220 || res.Events != 3 {
		t.Fatalf("unexpected click --test-id result: %+v", res)
	}
	if len(got) != 3 || got[0].Timestamp <= 0 || got[1].Timestamp <= got[0].Timestamp {
		t.Fatalf("expected realistic monotonic timestamps on click: %+v", got)
	}

	// 2. click --text with quoted spaces
	got = got[:0]
	resAny, err = ExecuteInputCommand([]string{"click", "--text", `"New`, `Sheet"`}, `click --text "New Sheet"`, deps)
	if err != nil {
		t.Fatalf("click --text: %v", err)
	}
	res = resAny.(InputActionResult)
	if res.NodeID != 10 || res.X != 140 || res.Y != 220 {
		t.Fatalf("unexpected click --text result: %+v", res)
	}

	// 3. scroll with --at and negative delta, plus 4-arg backward-compat form
	got = got[:0]
	resAny, err = ExecuteInputCommand([]string{"scroll", "0", "-30", "--at", "400,420"}, "scroll 0 -30 --at 400,420", deps)
	if err != nil {
		t.Fatalf("scroll --at: %v", err)
	}
	res = resAny.(InputActionResult)
	if res.X != 400 || res.Y != 420 || res.DX != 0 || res.DY != -30 {
		t.Fatalf("unexpected scroll --at result: %+v", res)
	}

	got = got[:0]
	resAny, err = ExecuteInputCommand([]string{"scroll", "400", "420", "0", "-30"}, "scroll 400 420 0 -30", deps)
	if err != nil {
		t.Fatalf("scroll 4-arg: %v", err)
	}
	res = resAny.(InputActionResult)
	if res.X != 400 || res.Y != 420 || res.DX != 0 || res.DY != -30 {
		t.Fatalf("unexpected scroll 4-arg result: %+v", res)
	}

	// 4. drag
	got = got[:0]
	resAny, err = ExecuteInputCommand([]string{"drag", "10", "20", "110", "120", "--steps", "4"}, "drag 10 20 110 120 --steps 4", deps)
	if err != nil {
		t.Fatalf("drag: %v", err)
	}
	res = resAny.(InputActionResult)
	if res.Action != "drag" || res.Events != 7 || res.DX != 100 || res.DY != 100 {
		t.Fatalf("unexpected drag result: %+v", res)
	}
	if got[1].Kind != input.PointerDown || got[len(got)-1].Kind != input.PointerUp {
		t.Fatalf("unexpected drag sequence: %+v", got)
	}

	// 5. key primary+n triggers menu shortcut (OS-aware primary modifier)
	got = got[:0]
	menuClicked = 0
	resAny, err = ExecuteInputCommand([]string{"key", "primary+n"}, "key primary+n", deps)
	if err != nil {
		t.Fatalf("key primary+n: %v", err)
	}
	res = resAny.(InputActionResult)
	if menuClicked != 42 || res.Outcome != "handled" {
		t.Fatalf("expected primary+n to invoke menu item 42, got menu=%d res=%+v", menuClicked, res)
	}

	// 6. key a synthesizes KeyPressed (with Code & Text) -> TextInput -> KeyReleased
	got = got[:0]
	resAny, err = ExecuteInputCommand([]string{"key", "a"}, "key a", deps)
	if err != nil {
		t.Fatalf("key a: %v", err)
	}
	res = resAny.(InputActionResult)
	if len(got) != 3 || got[0].Kind != input.KeyPressed || got[0].Code != input.CodeKeyA || got[0].Text != "a" ||
		got[1].Kind != input.TextInput || got[1].Text != "a" || got[2].Kind != input.KeyReleased {
		t.Fatalf("unexpected key a event sequence: %+v", got)
	}

	// 7. type "Hi 你好\n"
	got = got[:0]
	resAny, err = ExecuteInputCommand([]string{"type", `"Hi`, `你好\n"`}, `type "Hi 你好\n"`, deps)
	if err != nil {
		t.Fatalf("type: %v", err)
	}
	res = resAny.(InputActionResult)
	// 'H','i',' ' -> 3*3 = 9 events, "你好" -> 1 TextInput, '\n' -> 2 Enter events = 12 total
	if res.Events != 12 || len(got) != 12 {
		t.Fatalf("unexpected type event count: res=%+v got=%d", res, len(got))
	}
	if got[0].Kind != input.KeyPressed || got[0].Key != input.KeyH || got[0].Mods != input.ModShift || got[1].Kind != input.TextInput || got[1].Text != "H" {
		t.Fatalf("unexpected 'H' events: %+v", got[:3])
	}
	if got[9].Kind != input.TextInput || got[9].Text != "你好" {
		t.Fatalf("unexpected CJK event: %+v", got[9])
	}
	if got[10].Kind != input.KeyPressed || got[10].Key != input.KeyEnter {
		t.Fatalf("unexpected newline event: %+v", got[10])
	}

	// Verify primary modifier resolves per GOOS.
	_, pMods, err := ParseKeySpec("primary+k")
	if err != nil {
		t.Fatalf("ParseKeySpec primary+k: %v", err)
	}
	wantPrimary := input.ModCtrl
	if runtime.GOOS == "darwin" || runtime.GOOS == "ios" {
		wantPrimary = input.ModSuper
	}
	if pMods != wantPrimary {
		t.Fatalf("primary modifier = %v, want %v on %s", pMods, wantPrimary, runtime.GOOS)
	}
}

func TestServerInputLogRecordsAndClears(t *testing.T) {
	rec := probe.NewRecorderMask(probe.MaskOff)
	srv, err := ListenWithOptions("127.0.0.1:0", rec, ServerOptions{DisableGlobals: true})
	if err != nil {
		t.Fatalf("Listen: %v", err)
	}
	defer srv.Close()

	srv.RecordInjectedInput(driver.SurfaceEvent{Kind: input.PointerDown, X: 10, Y: 20, Timestamp: time.Millisecond}, driver.OutcomeHandled, time.Millisecond)
	srv.RecordInjectedInput(driver.SurfaceEvent{Kind: input.TextInput, Text: "hi", Timestamp: 2 * time.Millisecond}, driver.OutcomeHandled, time.Millisecond)

	res, err := srv.HandleInputLog([]string{"log"})
	if err != nil || len(res.Events) != 2 {
		t.Fatalf("expected 2 logged injected events, got err=%v events=%+v", err, res.Events)
	}
	if res.Events[0].Kind != "pointer_down" || res.Events[1].Kind != "text_input" || res.Events[1].Key != "hi" {
		t.Fatalf("unexpected logged events: %+v", res.Events)
	}

	res, err = srv.HandleInputLog([]string{"log", "clear"})
	if err != nil || len(res.Events) != 0 {
		t.Fatalf("expected cleared log, got err=%v events=%+v", err, res.Events)
	}
	res, err = srv.HandleInputLog([]string{"log"})
	if err != nil || len(res.Events) != 0 {
		t.Fatalf("expected empty log after clear, got err=%v events=%+v", err, res.Events)
	}
}
