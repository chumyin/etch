package etch

import (
	"bytes"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"testing"
	"time"

	devclient "github.com/ekesti/etch/internal/devhost/client"
	devhost "github.com/ekesti/etch/internal/devhost/host"
	"github.com/ekesti/etch/internal/os/driver"
	"github.com/ekesti/etch/internal/os/mock"
	"github.com/ekesti/etch/rt/probe/ctl"
)

type testVaultAppHandler struct {
	appHandler
}

func (testVaultAppHandler) Ready()              {}
func (testVaultAppHandler) Dispatch()           {}
func (testVaultAppHandler) Post(fn func()) bool { return false }
func (testVaultAppHandler) QuitRequested() bool { return true }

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

func TestDevHostStateVaultEndToEndHandover(t *testing.T) {
	resetDevStateForTest(t)
	t.Setenv("ETCH_DEV_CTL", "")
	t.Setenv("ETCH_DEV_STATE", "")

	mockB := mock.New()
	h, err := devhost.New(devhost.Config{
		Backend: mockB,
		Addr:    "127.0.0.1:0",
		SHMDir:  t.TempDir(),
		GPUPref: "software",
		AppName: "DevVaultHandoverTest",
	})
	if err != nil {
		t.Fatalf("host.New: %v", err)
	}
	hostDone := make(chan error, 1)
	go func() { hostDone <- h.Run() }()
	t.Cleanup(func() {
		h.Quit()
		<-hostDone
	})

	t.Setenv("ETCH_DEV", "")
	t.Setenv("ETCH_DEV_HOST", h.Addr())

	// Session 1: register pre-existing + binary hooks, capture reload snapshot into Host State Vault.
	cb1 := devclient.NewBackend(h.Addr())
	if err := cb1.Init(testVaultAppHandler{}, driver.AppOptions{Name: "DevVaultHandoverTest"}); err != nil {
		t.Fatalf("cb1.Init: %v", err)
	}
	rawBin := []byte{0x00, 0xFF, 0xFE, 0x01, 0x7F, 0x80}
	unreg1 := OnReload("pre.route", func() ([]byte, error) { return json.Marshal("/billing") }, nil)
	unreg2 := OnReload("lazy.bin", func() ([]byte, error) { return rawBin, nil }, nil)

	snap := captureDevReloadSnapshot()
	if string(snap.State["pre.route"]) != `"/billing"` {
		t.Fatalf("captured pre.route = %q", snap.State["pre.route"])
	}
	unreg1()
	unreg2()
	cb1.Quit()

	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) && h.ActiveClientConnected() {
		time.Sleep(5 * time.Millisecond)
	}
	if keys, _ := h.StateVaultStats(); keys != 2 {
		t.Fatalf("expected 2 vault keys across reload, got %d", keys)
	}

	// Session 2: reset local process dev state to simulate Process B restart.
	resetDevStateForTest(t)
	var preRestored string
	// Hook registered BEFORE Backend.Init (like package/pre-Run hooks) should hydrate on startDevControl().
	uPre := OnReload("pre.route", nil, func(b []byte) error { return json.Unmarshal(b, &preRestored) })
	defer uPre()
	if preRestored != "" {
		t.Fatalf("expected preRestored empty before backend Init, got %q", preRestored)
	}

	cb2 := devclient.NewBackend(h.Addr())
	if err := cb2.Init(testVaultAppHandler{}, driver.AppOptions{Name: "DevVaultHandoverTest"}); err != nil {
		t.Fatalf("cb2.Init: %v", err)
	}
	t.Cleanup(cb2.Quit)

	hydrateDevHooksFromVault()
	if preRestored != "/billing" {
		t.Fatalf("pre.route after hydrateDevHooksFromVault = %q, want /billing", preRestored)
	}

	// Lazy hook mounted AFTER hydrateDevHooksFromVault pulls raw binary intact.
	var gotBin []byte
	uLazy := OnReload("lazy.bin", nil, func(b []byte) error {
		gotBin = append([]byte(nil), b...)
		return nil
	})
	defer uLazy()
	if !bytes.Equal(gotBin, rawBin) {
		t.Fatalf("lazy raw binary mismatch: got %x, want %x", gotBin, rawBin)
	}

	// ClearReloadState clears both local pending/claimed state and Host State Vault.
	ClearReloadState()
	// StateGetAll acts as a FIFO barrier ensuring Host processed MsgStateClear.
	if allAfterClear, err := cb2.StateGetAll(); err != nil || len(allAfterClear) != 0 {
		t.Fatalf("expected empty client StateGetAll after ClearReloadState, len=%d err=%v", len(allAfterClear), err)
	}
	if keys, total := h.StateVaultStats(); keys != 0 || total != 0 {
		t.Fatalf("expected empty vault after ClearReloadState, got %d/%d", keys, total)
	}
}
