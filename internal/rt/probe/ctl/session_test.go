package ctl

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestSessionRegistryLifecycleAndCrossCWDDiscovery(t *testing.T) {
	regFile := filepath.Join(t.TempDir(), "sessions.json")
	t.Setenv("ETCH_DEV_SESSIONS_FILE", regFile)

	base := t.TempDir()
	projA := filepath.Join(base, "proj-a")
	subA := filepath.Join(projA, "examples", "showcase")
	otherDir := filepath.Join(base, "unrelated")
	for _, d := range []string{subA, otherDir} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}

	// Register one live session in projA + one stale dead PID entry.
	if err := RegisterSession(SessionRecord{
		PID:       99999999,
		Addr:      "127.0.0.1:9999",
		CWD:       projA,
		App:       "dead",
		StartedAt: 1,
	}); err != nil {
		t.Fatalf("RegisterSession dead: %v", err)
	}
	if err := RegisterSession(SessionRecord{
		PID:       os.Getpid(),
		Addr:      "127.0.0.1:50001",
		CWD:       projA,
		App:       "./examples/showcase",
		Mode:      "live",
		StartedAt: 100,
	}); err != nil {
		t.Fatalf("RegisterSession live: %v", err)
	}

	// ListSessions prunes dead PIDs automatically.
	sessions, err := ListSessions()
	if err != nil {
		t.Fatalf("ListSessions: %v", err)
	}
	if len(sessions) != 1 || sessions[0].Addr != "127.0.0.1:50001" {
		t.Fatalf("expected 1 live session after pruning, got %+v", sessions)
	}

	// Single global live session resolves even from an unrelated CWD or sub-directory!
	for _, wd := range []string{projA, subA, otherDir} {
		got, rerr := ResolveSessionAddr(wd)
		if rerr != nil || got != "127.0.0.1:50001" {
			t.Fatalf("ResolveSessionAddr(%q) = %q, %v; want 127.0.0.1:50001", wd, got, rerr)
		}
	}

	// Register a second live session in projB -> exact/ancestor CWD wins; unrelated CWD reports ambiguity.
	projB := filepath.Join(base, "proj-b")
	if err := os.MkdirAll(projB, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := RegisterSession(SessionRecord{
		PID:       os.Getpid(),
		Addr:      "127.0.0.1:50002",
		CWD:       projB,
		App:       "./cmd/app",
		Mode:      "dev",
		StartedAt: 200,
	}); err != nil {
		t.Fatalf("RegisterSession projB: %v", err)
	}

	if got, rerr := ResolveSessionAddr(subA); rerr != nil || got != "127.0.0.1:50001" {
		t.Fatalf("expected subA to resolve projA ancestor, got %q, %v", got, rerr)
	}
	if got, rerr := ResolveSessionAddr(projB); rerr != nil || got != "127.0.0.1:50002" {
		t.Fatalf("expected projB to resolve exact match, got %q, %v", got, rerr)
	}
	if got, rerr := ResolveSessionAddr(otherDir); rerr == nil || !strings.Contains(rerr.Error(), "multiple live sessions") {
		t.Fatalf("expected ambiguity error for unrelated dir with 2 sessions, got %q, %v", got, rerr)
	}

	if err := UnregisterSession(os.Getpid(), "127.0.0.1:50001"); err != nil {
		t.Fatalf("UnregisterSession: %v", err)
	}
	if got, rerr := ResolveSessionAddr(otherDir); rerr != nil || got != "127.0.0.1:50002" {
		t.Fatalf("expected remaining single session from otherDir, got %q, %v", got, rerr)
	}
}

func TestProcessAliveHelper(t *testing.T) {
	if os.Getenv("ETCH_CTL_TEST_HELPER") != "1" {
		return
	}
	os.Exit(0)
}

func TestProcessAlive(t *testing.T) {
	if !processAlive(os.Getpid()) {
		t.Fatalf("expected current process %d to be alive", os.Getpid())
	}
	if processAlive(0) {
		t.Fatal("expected pid 0 not to be alive")
	}
	if processAlive(-1) {
		t.Fatal("expected negative pid not to be alive")
	}

	exe, err := os.Executable()
	if err != nil {
		t.Fatalf("os.Executable: %v", err)
	}
	cmd := exec.Command(exe, "-test.run=^TestProcessAliveHelper$")
	cmd.Env = append(os.Environ(), "ETCH_CTL_TEST_HELPER=1")
	if err := cmd.Run(); err != nil {
		t.Fatalf("helper child failed: %v", err)
	}
	if processAlive(cmd.Process.Pid) {
		t.Fatalf("expected exited child pid %d not to be alive", cmd.Process.Pid)
	}
}

func TestWriteSessionsLockedCleansTempFileOnRenameFailure(t *testing.T) {
	dir := t.TempDir()
	// Make target path a non-empty directory so os.Rename(file, dir) always fails.
	badTarget := filepath.Join(dir, "sessions-dir")
	if err := os.MkdirAll(badTarget, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(badTarget, "keep"), []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := writeSessionsLocked(badTarget, []SessionRecord{{PID: os.Getpid(), Addr: "127.0.0.1:1234"}}); err == nil {
		t.Fatal("expected writeSessionsLocked to fail when target is a non-empty directory")
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range entries {
		if strings.HasPrefix(e.Name(), ".etch-dev-sessions-") {
			t.Fatalf("expected temp file to be cleaned up on rename failure, found %q", e.Name())
		}
	}
}
