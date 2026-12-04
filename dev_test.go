package etch

import (
	"encoding/json"
	"os"
	"path/filepath"
	"runtime"
	"testing"

	"github.com/ekesti/etch/internal/os/driver"
	"github.com/ekesti/etch/rt/probe/ctl"
)

func resetDevStateForTest(t *testing.T) {
	t.Helper()
	devMu.Lock()
	devHooks = nil
	devLoaded = false
	devPending = devReloadSnapshot{}
	devMu.Unlock()
}

func TestDevModeInactiveZeroOverhead(t *testing.T) {
	t.Setenv("ETCH_DEV", "")
	t.Setenv("ETCH_DEV_CTL", "")
	t.Setenv("ETCH_PROBE_ADDR", "")
	t.Setenv("ETCH_DEV_STATE", "")
	resetDevStateForTest(t)

	if IsDev() {
		t.Fatal("expected IsDev() == false when dev env vars are unset")
	}
	before := runtime.NumGoroutine()
	startDevControl()
	after := runtime.NumGoroutine()
	if ctl.Active() != nil {
		t.Fatal("expected ctl.Active() == nil when ETCH_DEV_CTL is unset")
	}
	if after > before {
		t.Fatalf("startDevControl leaked goroutines when inactive: before=%d after=%d", before, after)
	}
}

func TestDevOnReloadHandoverAndOneShotStateFile(t *testing.T) {
	resetDevStateForTest(t)
	tmp := t.TempDir()
	stateFile := filepath.Join(tmp, "reload_state.json")

	snap := devReloadSnapshot{
		Windows: map[string]WindowState{
			"main": {X: 120, Y: 140, Width: 960, Height: 640},
		},
		State: map[string]json.RawMessage{
			"app.route": json.RawMessage(`"/orders"`),
		},
	}
	data, err := json.Marshal(snap)
	if err != nil {
		t.Fatalf("marshal snapshot: %v", err)
	}
	if err := os.WriteFile(stateFile, data, 0o600); err != nil {
		t.Fatalf("write state file: %v", err)
	}

	t.Setenv("ETCH_DEV", "1")
	t.Setenv("ETCH_DEV_STATE", stateFile)
	if !IsDev() {
		t.Fatal("expected IsDev() == true")
	}

	var restored string
	unreg := OnReload("app.route",
		func() ([]byte, error) { return json.Marshal("/settings") },
		func(b []byte) error { return json.Unmarshal(b, &restored) },
	)
	defer unreg()

	if restored != "/orders" {
		t.Fatalf("restored route = %q, want %q", restored, "/orders")
	}
	if _, err := os.Stat(stateFile); !os.IsNotExist(err) {
		t.Fatalf("expected one-shot state file to be removed, stat err = %v", err)
	}

	popts := &driver.WindowOptions{Width: 600, Height: 400, Center: true}
	restoreDevWindowState("main", popts)
	if popts.Width != 960 || popts.Height != 640 || popts.Center {
		t.Fatalf("expected restored window geometry 960x640 (Center=false), got %+v", popts)
	}

	captured := captureDevReloadSnapshot()
	if string(captured.State["app.route"]) != `"/settings"` {
		t.Fatalf("captured OnReload state mismatch: %+v", captured.State)
	}
}
