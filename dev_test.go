package etch

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"testing"
	"time"

	"github.com/ekesti/etch/internal/os/driver"
	"github.com/ekesti/etch/internal/rt/probe/ctl"
)

func ResetDevStateForTest(t *testing.T) { resetDevStateForTest(t) }

func CaptureDevReloadStateForTest() map[string]json.RawMessage {
	return captureDevReloadSnapshot().State
}

func HydrateDevHooksFromVaultForTest() { hydrateDevHooksFromVault() }

func resetDevStateForTest(t *testing.T) {
	t.Helper()
	devMu.Lock()
	devHooks = nil
	devLoadedStatePath = ""
	devPendingAt = time.Time{}
	devPendingState = nil
	devPendingWindows = nil
	devVaultHydrated = false
	devClaimedKeys = nil
	devClaimedWindows = nil
	devMu.Unlock()
	origNow := devNowFn
	t.Cleanup(func() {
		devNowFn = origNow
	})
}

func writeDevStateSnapshotFile(t *testing.T, dir string, snap devReloadSnapshot) string {
	t.Helper()
	path := filepath.Join(dir, "reload_state.json")
	data, err := json.Marshal(snap)
	if err != nil {
		t.Fatalf("marshal snapshot: %v", err)
	}
	if err := os.WriteFile(path, data, 0o600); err != nil {
		t.Fatalf("write state file: %v", err)
	}
	return path
}

func TestDevModeInactiveZeroOverhead(t *testing.T) {
	t.Setenv("ETCH_DEV", "")
	t.Setenv("ETCH_DEV_CTL", "")
	t.Setenv("ETCH_PROBE_ADDR", "")
	t.Setenv("ETCH_DEV_STATE", "")
	t.Setenv("ETCH_DEV_HOST", "")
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

func TestDevIsDevDetectsHostEnv(t *testing.T) {
	t.Setenv("ETCH_DEV", "")
	t.Setenv("ETCH_DEV_CTL", "")
	t.Setenv("ETCH_DEV_STATE", "")
	t.Setenv("ETCH_DEV_HOST", "")
	if IsDev() {
		t.Fatal("expected IsDev() == false")
	}
	t.Setenv("ETCH_DEV_HOST", "127.0.0.1:43210")
	if !IsDev() {
		t.Fatal("expected IsDev() == true when ETCH_DEV_HOST is set")
	}
}

func TestDevOnReloadHandoverAndOneShotStateFile(t *testing.T) {
	resetDevStateForTest(t)
	tmp := t.TempDir()
	stateFile := writeDevStateSnapshotFile(t, tmp, devReloadSnapshot{
		Windows: map[string]WindowState{
			"main": {X: 120, Y: 140, Width: 960, Height: 640},
		},
		State: map[string]json.RawMessage{
			"app.route": json.RawMessage(`"/orders"`),
		},
	})

	t.Setenv("ETCH_DEV", "1")
	t.Setenv("ETCH_DEV_HOST", "")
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

func TestDevOnReloadClaimAndExpireTTL(t *testing.T) {
	resetDevStateForTest(t)
	now := time.Unix(1700000000, 0)
	devNowFn = func() time.Time { return now }

	tmp := t.TempDir()
	stateFile := writeDevStateSnapshotFile(t, tmp, devReloadSnapshot{
		State: map[string]json.RawMessage{
			"k.a":    json.RawMessage(`"alpha"`),
			"k.b":    json.RawMessage(`"beta"`),
			"k.fail": json.RawMessage(`"corrupt"`),
			"k.c":    json.RawMessage(`"gamma"`),
		},
	})

	t.Setenv("ETCH_DEV", "1")
	t.Setenv("ETCH_DEV_HOST", "")
	t.Setenv("ETCH_DEV_STATE", stateFile)

	var a, b, c string
	a = "initA"
	b = "initB"
	c = "initC"

	// Immediate claim for k.a.
	unregA := OnReload("k.a", nil, func(raw []byte) error { return json.Unmarshal(raw, &a) })
	if a != "alpha" {
		t.Fatalf("k.a restored = %q, want alpha", a)
	}
	unregA()

	// Remounting k.a within TTL must not re-apply stale pre-reload state (at-most-once guard).
	a = "userChangedA"
	unregA2 := OnReload("k.a", nil, func(raw []byte) error { return json.Unmarshal(raw, &a) })
	defer unregA2()
	if a != "userChangedA" {
		t.Fatalf("k.a remount overwrote user state with stale payload: got %q", a)
	}

	// Fault-isolated hook error must not block subsequent hooks.
	unregFail := OnReload("k.fail", nil, func([]byte) error { return errors.New("schema mismatch") })
	defer unregFail()

	// Advance clock by 1s (< 3s TTL) and lazily mount k.b -> must still restore.
	now = now.Add(1 * time.Second)
	unregB := OnReload("k.b", nil, func(raw []byte) error { return json.Unmarshal(raw, &b) })
	defer unregB()
	if b != "beta" {
		t.Fatalf("k.b lazy restore within TTL = %q, want beta", b)
	}

	// Advance clock past TTL (+3s more -> total 4s > 3s) -> k.c must expire cleanly.
	now = now.Add(3 * time.Second)
	unregC := OnReload("k.c", nil, func(raw []byte) error { return json.Unmarshal(raw, &c) })
	defer unregC()
	if c != "initC" {
		t.Fatalf("k.c after TTL expiry = %q, want untouched initC", c)
	}
}

func TestHandleDevWindowsCommandValidation(t *testing.T) {
	if _, err := handleDevWindowsCommand([]string{"bogus"}); err == nil {
		t.Fatal("expected error for unknown windows subcommand")
	}
	for _, args := range [][]string{
		{"resize"},
		{"resize", "800"},
		{"resize", "800", "600", "1", "extra"},
		{"resize", "0", "600"},
		{"resize", "800", "-10"},
		{"resize", "abc", "600"},
		{"resize", "800", "600", "0"},
		{"resize", "800", "600", "bad"},
	} {
		if _, err := handleDevWindowsCommand(args); err == nil {
			t.Fatalf("expected validation error for args %v", args)
		}
	}
	if _, err := handleDevWindowsCommand([]string{"resize", "960", "850"}); err == nil {
		t.Fatal("expected error when no open window matches resize")
	}
}

func TestHandleDevI18nCommand(t *testing.T) {
	if _, err := handleDevI18nCommand([]string{"bogus"}); err == nil {
		t.Fatal("expected error for unknown i18n subcommand")
	}
	if _, err := handleDevI18nCommand([]string{"locale"}); err == nil {
		t.Fatal("expected usage error for i18n locale without arg")
	}
	res, err := handleDevI18nCommand(nil)
	if err != nil {
		t.Fatalf("handleDevI18nCommand(): %v", err)
	}
	info, ok := res.(devI18nInfo)
	if !ok {
		t.Fatalf("unexpected type %T", res)
	}
	_ = info
}
