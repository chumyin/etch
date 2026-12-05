package etch_test

import (
	"bytes"
	"encoding/json"
	"testing"
	"time"

	"github.com/ekesti/etch"
	devclient "github.com/ekesti/etch/internal/devhost/client"
	devhost "github.com/ekesti/etch/internal/devhost/host"
	"github.com/ekesti/etch/internal/os/driver"
	"github.com/ekesti/etch/internal/os/mock"
)

type noopVaultAppHandler struct{}

func (noopVaultAppHandler) Ready()                              {}
func (noopVaultAppHandler) Dispatch()                           {}
func (noopVaultAppHandler) Post(fn func()) bool                 { return false }
func (noopVaultAppHandler) QuitRequested() bool                 { return true }
func (noopVaultAppHandler) Terminating()                        {}
func (noopVaultAppHandler) Activated(bool)                      {}
func (noopVaultAppHandler) DidBecomeActive()                    {}
func (noopVaultAppHandler) DidResignActive()                    {}
func (noopVaultAppHandler) OpenURLs([]string)                   {}
func (noopVaultAppHandler) OpenFiles([]string)                  {}
func (noopVaultAppHandler) MenuItemClicked(int)                 {}
func (noopVaultAppHandler) ThemeChanged()                       {}
func (noopVaultAppHandler) DisplaysChanged()                    {}
func (noopVaultAppHandler) LocaleChanged()                      {}
func (noopVaultAppHandler) PowerEvent(string)                   {}
func (noopVaultAppHandler) NetworkChanged(driver.NetworkStatus) {}
func (noopVaultAppHandler) HotkeyPressed(int)                   {}
func (noopVaultAppHandler) HotkeyBound(int, string)             {}
func (noopVaultAppHandler) NotificationClicked(string)          {}
func (noopVaultAppHandler) MemoryWarning()                      {}

func TestDevHostStateVaultEndToEndHandover(t *testing.T) {
	etch.ResetDevStateForTest(t)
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
	if err := cb1.Init(noopVaultAppHandler{}, driver.AppOptions{Name: "DevVaultHandoverTest"}); err != nil {
		t.Fatalf("cb1.Init: %v", err)
	}
	rawBin := []byte{0x00, 0xFF, 0xFE, 0x01, 0x7F, 0x80}
	unreg1 := etch.OnReload("pre.route", func() ([]byte, error) { return json.Marshal("/billing") }, nil)
	unreg2 := etch.OnReload("lazy.bin", func() ([]byte, error) { return rawBin, nil }, nil)

	state := etch.CaptureDevReloadStateForTest()
	if string(state["pre.route"]) != `"/billing"` {
		t.Fatalf("captured pre.route = %q", state["pre.route"])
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
	etch.ResetDevStateForTest(t)
	var preRestored string
	// Hook registered BEFORE Backend.Init (like package/pre-Run hooks) should hydrate on startDevControl().
	uPre := etch.OnReload("pre.route", nil, func(b []byte) error { return json.Unmarshal(b, &preRestored) })
	defer uPre()
	if preRestored != "" {
		t.Fatalf("expected preRestored empty before backend Init, got %q", preRestored)
	}

	cb2 := devclient.NewBackend(h.Addr())
	if err := cb2.Init(noopVaultAppHandler{}, driver.AppOptions{Name: "DevVaultHandoverTest"}); err != nil {
		t.Fatalf("cb2.Init: %v", err)
	}
	t.Cleanup(cb2.Quit)

	etch.HydrateDevHooksFromVaultForTest()
	if preRestored != "/billing" {
		t.Fatalf("pre.route after HydrateDevHooksFromVaultForTest = %q, want /billing", preRestored)
	}

	// Lazy hook mounted AFTER hydration pulls raw binary intact.
	var gotBin []byte
	uLazy := etch.OnReload("lazy.bin", nil, func(b []byte) error {
		gotBin = append([]byte(nil), b...)
		return nil
	})
	defer uLazy()
	if !bytes.Equal(gotBin, rawBin) {
		t.Fatalf("lazy raw binary mismatch: got %x, want %x", gotBin, rawBin)
	}

	// ClearReloadState clears both local pending/claimed state and Host State Vault.
	etch.ClearReloadState()
	// StateGetAll acts as a FIFO barrier ensuring Host processed MsgStateClear.
	if allAfterClear, err := cb2.StateGetAll(); err != nil || len(allAfterClear) != 0 {
		t.Fatalf("expected empty client StateGetAll after ClearReloadState, len=%d err=%v", len(allAfterClear), err)
	}
	if keys, total := h.StateVaultStats(); keys != 0 || total != 0 {
		t.Fatalf("expected empty vault after ClearReloadState, got %d/%d", keys, total)
	}
}
