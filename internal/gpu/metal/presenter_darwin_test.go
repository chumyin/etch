//go:build darwin

package metal

import (
	"runtime"
	"sync/atomic"
	"testing"
	"time"
)

func TestDrawableFetcherPrefetchDrainStopAndZero(t *testing.T) {
	beforeGoroutines := runtime.NumGoroutine()

	entered := make(chan struct{}, 2)
	gate := make(chan id, 4)
	var released atomic.Int32
	var calls atomic.Int32

	f := &drawableFetcher{
		nextFn: func(layer id) id {
			calls.Add(1)
			entered <- struct{}{}
			return <-gate
		},
		releaseFn: func(obj id) {
			if obj != 0 {
				released.Add(1)
			}
		},
	}

	const fakeLayer = id(0x1234)
	f.start(fakeLayer)
	<-entered

	// Duplicate start while fetching must be a no-op.
	f.start(fakeLayer)
	if calls.Load() != 1 {
		t.Fatalf("duplicate start issued %d fetches, want 1", calls.Load())
	}

	// Complete prefetch, then verify take returns it immediately without calling nextFn again.
	gate <- id(0xAA01)
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		f.mu.Lock()
		ready := !f.fetching && f.drawable == id(0xAA01)
		f.mu.Unlock()
		if ready {
			break
		}
		time.Sleep(time.Millisecond)
	}

	got := f.take(nil, fakeLayer)
	if got != id(0xAA01) {
		t.Fatalf("take() = %v, want 0xAA01", got)
	}
	if calls.Load() != 1 {
		t.Fatalf("take consumed prefetched drawable without refetch, calls=%d", calls.Load())
	}

	// Start another fetch, drain must wait and release it cleanly.
	f.start(fakeLayer)
	<-entered
	drainDone := make(chan struct{})
	go func() {
		f.drain()
		close(drainDone)
	}()
	select {
	case <-drainDone:
		t.Fatal("drain returned while fetch was still in flight")
	case <-time.After(15 * time.Millisecond):
	}
	gate <- id(0xAA02)
	<-drainDone
	if released.Load() != 1 {
		t.Fatalf("drain released %d drawables, want 1", released.Load())
	}

	// Synchronous fallback when no prefetch is in flight returns nextFn's drawable (including 0 timeout).
	gate <- 0
	if got := f.take(nil, fakeLayer); got != 0 {
		t.Fatalf("take fallback 0 = %v, want 0", got)
	}
	<-entered

	// Stop drains cleanly and terminates goroutine without leaks.
	f.start(fakeLayer)
	<-entered
	gate <- id(0xAA03)
	f.stop()
	if released.Load() != 2 {
		t.Fatalf("stop drain released total=%d, want 2", released.Load())
	}
	// Idempotent stop.
	f.stop()

	runtime.Gosched()
	if cur := runtime.NumGoroutine(); cur > beforeGoroutines+1 {
		t.Fatalf("goroutine count after stop=%d (before=%d)", cur, beforeGoroutines)
	}
}

func TestDrawableFetcherReadyWakeAndDrain(t *testing.T) {
	entered := make(chan struct{}, 2)
	gate := make(chan id, 2)
	var released atomic.Int32
	f := &drawableFetcher{
		nextFn: func(layer id) id {
			entered <- struct{}{}
			return <-gate
		},
		releaseFn: func(obj id) {
			if obj != 0 {
				released.Add(1)
			}
		},
	}
	defer f.stop()

	const layer = id(0x5678)
	// Idle fetcher reports ready immediately so VSync frames do not bounce off-VSync.
	if !f.ready(layer, nil) {
		t.Fatal("ready() returned false while no prefetch was in flight")
	}

	woke := make(chan struct{}, 2)
	f.start(layer)
	<-entered
	if f.ready(layer, func() { woke <- struct{}{} }) {
		t.Fatal("ready() returned true while drawable fetch was in flight")
	}
	select {
	case <-woke:
		t.Fatal("wake invoked before drawable arrived")
	case <-time.After(15 * time.Millisecond):
	}

	gate <- id(0xBB01)
	select {
	case <-woke:
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for ready() wake callback")
	}
	if !f.ready(layer, nil) {
		t.Fatal("ready() should return true once drawable is buffered")
	}
	if got := f.take(nil, layer); got != id(0xBB01) {
		t.Fatalf("take() = %v, want 0xBB01", got)
	}

	// drain() cancels pending wake before waiting.
	wokeDropped := make(chan struct{}, 1)
	f.start(layer)
	<-entered
	if f.ready(layer, func() { wokeDropped <- struct{}{} }) {
		t.Fatal("expected ready()=false while prefetch is in flight")
	}
	done := make(chan struct{})
	go func() {
		f.drain()
		close(done)
	}()
	time.Sleep(15 * time.Millisecond)
	gate <- id(0xBB02)
	<-done
	if len(wokeDropped) != 0 {
		t.Fatal("drain() should cancel pending wake callback")
	}
	if released.Load() != 1 {
		t.Fatalf("released = %d, want 1", released.Load())
	}
}
