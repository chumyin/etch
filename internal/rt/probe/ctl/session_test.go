package ctl

import (
	"os"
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
