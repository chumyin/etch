package watch

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"
)

const eventTimeout = 5 * time.Second

func waitForEvent(t *testing.T, w *Watcher, desc string, match func(Event) bool) Event {
	t.Helper()
	timer := time.NewTimer(eventTimeout)
	defer timer.Stop()
	var seen []Event
	for {
		select {
		case ev, ok := <-w.Events():
			if !ok {
				t.Fatalf("watcher closed while waiting for %s (err=%v, seen=%+v)", desc, w.Err(), seen)
			}
			seen = append(seen, ev)
			if match(ev) {
				return ev
			}
		case <-timer.C:
			t.Fatalf("timed out after %v waiting for %s (seen=%+v)", eventTimeout, desc, seen)
		}
	}
}

func TestOpStringAndHas(t *testing.T) {
	if got := Op(0).String(); got != "none" {
		t.Fatalf("Op(0).String() = %q, want %q", got, "none")
	}
	if Op(0).Has(0) {
		t.Fatal("Op(0).Has(0) = true, want false")
	}
	op := OpCreate | OpWrite | OpChmod
	if !op.Has(OpCreate) || !op.Has(OpWrite) || !op.Has(OpCreate|OpWrite) {
		t.Fatalf("unexpected Has result for %v", op)
	}
	if op.Has(OpRemove) || op.Has(OpCreate|OpRemove) {
		t.Fatalf("unexpected Has true for missing bit on %v", op)
	}
	if got := op.String(); got != "create|write|chmod" {
		t.Fatalf("op.String() = %q, want %q", got, "create|write|chmod")
	}
	all := OpCreate | OpWrite | OpRemove | OpRename | OpChmod | OpOverflow
	if got := all.String(); got != "create|write|remove|rename|chmod|overflow" {
		t.Fatalf("all.String() = %q", got)
	}
}

func requireSupported(t *testing.T) {
	t.Helper()
	if !backendSupported() {
		if _, err := Open(context.Background(), []string{t.TempDir()}); !errors.Is(err, ErrUnsupported) {
			t.Fatalf("Open on unsupported platform = %v, want ErrUnsupported", err)
		}
		t.Skip("unsupported platform")
	}
}

func TestOpenValidationErrors(t *testing.T) {
	requireSupported(t)
	ctx := context.Background()

	if _, err := Open(ctx, nil); err == nil {
		t.Fatal("Open(nil roots) succeeded, want error")
	}
	if _, err := Open(ctx, []string{""}); err == nil {
		t.Fatal("Open(empty root) succeeded, want error")
	}

	missing := filepath.Join(t.TempDir(), "does-not-exist")
	if _, err := Open(ctx, []string{missing}); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("Open(nonexistent) = %v, want os.ErrNotExist", err)
	}

	file := filepath.Join(t.TempDir(), "regular.txt")
	if err := os.WriteFile(file, []byte("hi"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := Open(ctx, []string{file}); err == nil {
		t.Fatal("Open(regular file) succeeded, want error")
	}

	canceledCtx, cancel := context.WithCancel(ctx)
	cancel()
	if _, err := Open(canceledCtx, []string{t.TempDir()}); !errors.Is(err, context.Canceled) {
		t.Fatalf("Open(canceled ctx) = %v, want context.Canceled", err)
	}
}

func TestCreateWriteChmodRenameRemove(t *testing.T) {
	requireSupported(t)
	root := t.TempDir()
	w, err := Open(context.Background(), []string{root}, WithLatency(10*time.Millisecond))
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer w.Close()

	// Create
	fileA := filepath.Join(root, "alpha.txt")
	if err := os.WriteFile(fileA, []byte("v1"), 0o644); err != nil {
		t.Fatal(err)
	}
	waitForEvent(t, w, "create alpha.txt", func(ev Event) bool {
		return ev.Path == fileA && (ev.Op.Has(OpCreate) || ev.Op.Has(OpWrite))
	})

	// Write
	if err := os.WriteFile(fileA, []byte("version-2-content"), 0o644); err != nil {
		t.Fatal(err)
	}
	waitForEvent(t, w, "write alpha.txt", func(ev Event) bool {
		return ev.Path == fileA && ev.Op.Has(OpWrite)
	})

	// Chmod (toggle read-only bit so Windows also observes attribute change,
	// then restore write permission before rename/remove).
	if err := os.Chmod(fileA, 0o444); err != nil {
		t.Fatal(err)
	}
	waitForEvent(t, w, "chmod alpha.txt", func(ev Event) bool {
		return ev.Path == fileA && (ev.Op.Has(OpChmod) || ev.Op.Has(OpWrite))
	})
	if err := os.Chmod(fileA, 0o644); err != nil {
		t.Fatal(err)
	}

	// Rename
	fileB := filepath.Join(root, "beta.txt")
	if err := os.Rename(fileA, fileB); err != nil {
		t.Fatal(err)
	}
	waitForEvent(t, w, "rename to beta.txt", func(ev Event) bool {
		return (ev.Path == fileB || ev.Path == fileA) && ev.Op.Has(OpRename)
	})

	// Remove
	if err := os.Remove(fileB); err != nil {
		t.Fatal(err)
	}
	waitForEvent(t, w, "remove beta.txt", func(ev Event) bool {
		return ev.Path == fileB && (ev.Op.Has(OpRemove) || ev.Op.Has(OpRename))
	})
}

func TestNestedAndNewDeepSubdirectories(t *testing.T) {
	requireSupported(t)
	root := t.TempDir()
	existingSub := filepath.Join(root, "existing", "nested")
	if err := os.MkdirAll(existingSub, 0o755); err != nil {
		t.Fatal(err)
	}

	w, err := Open(context.Background(), []string{root}, WithLatency(10*time.Millisecond))
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer w.Close()

	// Modify file in pre-existing nested subdir.
	existingFile := filepath.Join(existingSub, "first.txt")
	if err := os.WriteFile(existingFile, []byte("nested"), 0o644); err != nil {
		t.Fatal(err)
	}
	waitForEvent(t, w, "create existing/nested/first.txt", func(ev Event) bool {
		return ev.Path == existingFile && (ev.Op.Has(OpCreate) || ev.Op.Has(OpWrite))
	})

	// Dynamically create a brand-new deep directory hierarchy and a file inside it.
	deepDir := filepath.Join(root, "fresh", "level1", "level2")
	if err := os.MkdirAll(deepDir, 0o755); err != nil {
		t.Fatal(err)
	}
	deepFile := filepath.Join(deepDir, "leaf.txt")
	if err := os.WriteFile(deepFile, []byte("deep-leaf"), 0o644); err != nil {
		t.Fatal(err)
	}
	waitForEvent(t, w, "create fresh/level1/level2/leaf.txt", func(ev Event) bool {
		return ev.Path == deepFile && (ev.Op.Has(OpCreate) || ev.Op.Has(OpWrite))
	})

	// Subsequent modification in the dynamically created deep directory.
	if err := os.WriteFile(deepFile, []byte("deep-leaf-updated"), 0o644); err != nil {
		t.Fatal(err)
	}
	waitForEvent(t, w, "write fresh/level1/level2/leaf.txt", func(ev Event) bool {
		return ev.Path == deepFile && ev.Op.Has(OpWrite)
	})
}

func TestMultipleRoots(t *testing.T) {
	requireSupported(t)
	rootA := t.TempDir()
	rootB := t.TempDir()

	// Include a duplicate of rootA to verify deduplication.
	w, err := Open(context.Background(), []string{rootA, rootB, rootA}, WithLatency(10*time.Millisecond))
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer w.Close()

	fileA := filepath.Join(rootA, "from_a.txt")
	fileB := filepath.Join(rootB, "from_b.txt")
	if err := os.WriteFile(fileA, []byte("a"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(fileB, []byte("b"), 0o644); err != nil {
		t.Fatal(err)
	}

	gotA, gotB := false, false
	timer := time.NewTimer(eventTimeout)
	defer timer.Stop()
	for !gotA || !gotB {
		select {
		case ev, ok := <-w.Events():
			if !ok {
				t.Fatalf("watcher closed early: err=%v", w.Err())
			}
			if ev.Path == fileA {
				gotA = true
			}
			if ev.Path == fileB {
				gotB = true
			}
		case <-timer.C:
			t.Fatalf("timed out waiting for multi-root events (gotA=%v gotB=%v)", gotA, gotB)
		}
	}
}

func TestWithIgnore(t *testing.T) {
	requireSupported(t)
	root := t.TempDir()
	ignoredDir := filepath.Join(root, "ignored_dir", "sub")
	if err := os.MkdirAll(ignoredDir, 0o755); err != nil {
		t.Fatal(err)
	}

	ignore := func(p string, isDir bool) bool {
		base := filepath.Base(p)
		if isDir && base == "ignored_dir" {
			return true
		}
		return strings.HasSuffix(base, ".tmp")
	}

	w, err := Open(context.Background(), []string{root}, WithLatency(10*time.Millisecond), WithIgnore(ignore))
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer w.Close()

	ignoredFile1 := filepath.Join(ignoredDir, "hidden.txt")
	ignoredFile2 := filepath.Join(root, "scratch.tmp")
	visibleFile := filepath.Join(root, "visible.txt")

	if err := os.WriteFile(ignoredFile1, []byte("no"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(ignoredFile2, []byte("no"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(visibleFile, []byte("yes"), 0o644); err != nil {
		t.Fatal(err)
	}

	waitForEvent(t, w, "visible.txt without ignored events", func(ev Event) bool {
		if ev.Path == ignoredFile1 || ev.Path == ignoredFile2 || strings.Contains(ev.Path, "ignored_dir") {
			t.Errorf("received event for ignored path: %+v", ev)
		}
		return ev.Path == visibleFile
	})
}

func TestOverflowDeliveredWhenBufferFull(t *testing.T) {
	root := t.TempDir()
	w := &Watcher{
		roots:     []watchedRoot{{abs: root, real: root}},
		bufCap:    2,
		events:    make(chan Event, 2),
		notifyCh:  make(chan struct{}, 1),
		stopCh:    make(chan struct{}),
		fatalCh:   make(chan struct{}),
		pumpDone:  make(chan struct{}),
		overflows: make(map[string]struct{}),
		closeDone: make(chan struct{}),
	}

	// Push more events than bufCap before starting the pump so the internal
	// queue overflows deterministically without blocking.
	for i := range 10 {
		w.push(Event{
			Path: filepath.Join(root, fmt.Sprintf("f%d.txt", i)),
			Op:   OpCreate,
		})
	}

	go w.pump()
	defer w.Close()

	waitForEvent(t, w, "overflow event", func(ev Event) bool {
		return ev.Overflow && ev.Op.Has(OpOverflow) && ev.Path == root
	})
}

func TestCoalescingPump(t *testing.T) {
	root := t.TempDir()
	w := &Watcher{
		roots:     []watchedRoot{{abs: root, real: root}},
		bufCap:    32,
		coalesce:  30 * time.Millisecond,
		events:    make(chan Event, 32),
		notifyCh:  make(chan struct{}, 1),
		stopCh:    make(chan struct{}),
		fatalCh:   make(chan struct{}),
		pumpDone:  make(chan struct{}),
		overflows: make(map[string]struct{}),
		closeDone: make(chan struct{}),
	}
	go w.pump()
	defer w.Close()

	target := filepath.Join(root, "coalesced.txt")
	w.push(Event{Path: target, Op: OpCreate})
	w.push(Event{Path: target, Op: OpWrite})
	w.push(Event{Path: target, Op: OpChmod})

	ev := waitForEvent(t, w, "coalesced event", func(ev Event) bool {
		return ev.Path == target
	})
	if !ev.Op.Has(OpCreate | OpWrite | OpChmod) {
		t.Fatalf("coalesced event Op = %v, want create|write|chmod", ev.Op)
	}
}

func TestContextCancelAndCloseIdempotent(t *testing.T) {
	requireSupported(t)
	root := t.TempDir()
	ctx, cancel := context.WithCancel(context.Background())
	w, err := Open(ctx, []string{root}, WithLatency(10*time.Millisecond), WithBufferSize(2))
	if err != nil {
		t.Fatalf("Open: %v", err)
	}

	// Generate events without draining Events() to ensure Close/cancel never deadlocks.
	for i := range 8 {
		_ = os.WriteFile(filepath.Join(root, fmt.Sprintf("unread_%d.txt", i)), []byte("x"), 0o644)
	}

	cancel()

	// Drain until Events() closes.
	timer := time.NewTimer(eventTimeout)
	defer timer.Stop()
drain:
	for {
		select {
		case _, ok := <-w.Events():
			if !ok {
				break drain
			}
		case <-timer.C:
			t.Fatal("timed out waiting for Events() to close after context cancel")
		}
	}

	if err := w.Err(); err != nil {
		t.Fatalf("w.Err() = %v, want nil after clean context cancel", err)
	}

	// Concurrent & repeated Close calls must all succeed cleanly.
	var wg sync.WaitGroup
	for range 4 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if err := w.Close(); err != nil {
				t.Errorf("concurrent Close: %v", err)
			}
		}()
	}
	wg.Wait()
}

func TestNoGoroutineLeak(t *testing.T) {
	requireSupported(t)
	root := t.TempDir()

	// Warm up any one-time initialization (e.g. purego dlopen/callbacks).
	warm, err := Open(context.Background(), []string{root})
	if err != nil {
		t.Fatalf("warmup Open: %v", err)
	}
	if err := warm.Close(); err != nil {
		t.Fatalf("warmup Close: %v", err)
	}

	runtime.GC()
	time.Sleep(20 * time.Millisecond)
	before := runtime.NumGoroutine()

	for i := range 10 {
		ctx, cancel := context.WithCancel(context.Background())
		w, err := Open(ctx, []string{root}, WithLatency(10*time.Millisecond))
		if err != nil {
			cancel()
			t.Fatalf("iter %d Open: %v", i, err)
		}
		_ = os.WriteFile(filepath.Join(root, fmt.Sprintf("leak_%d.txt", i)), []byte("ok"), 0o644)
		if i%2 == 0 {
			if err := w.Close(); err != nil {
				cancel()
				t.Fatalf("iter %d Close: %v", i, err)
			}
			cancel()
		} else {
			cancel()
			for range w.Events() {
			}
			if err := w.Close(); err != nil {
				t.Fatalf("iter %d Close after cancel: %v", i, err)
			}
		}
	}

	deadline := time.Now().Add(2 * time.Second)
	for {
		runtime.GC()
		if runtime.NumGoroutine() <= before {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("goroutine count grew: before=%d after=%d", before, runtime.NumGoroutine())
		}
		time.Sleep(10 * time.Millisecond)
	}
}
