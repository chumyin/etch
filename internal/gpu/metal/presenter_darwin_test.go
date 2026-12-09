//go:build darwin

package metal

import (
	"runtime"
	"sync/atomic"
	"testing"
	"time"

	"github.com/ekesti/etch/internal/os/driver"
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

	got := f.take(fakeLayer)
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
	if got := f.take(fakeLayer); got != 0 {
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
	if got := f.take(layer); got != id(0xBB01) {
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

func TestRendererResizeSyncAndAbortState(t *testing.T) {
	entered := make(chan struct{}, 1)
	gate := make(chan id, 1)
	defer close(gate)
	r := &Renderer{
		metalLayer:   id(0x1234),
		layerChanged: false,
		curSync:      true,
		residency:    driver.ResidencyActive,
		fetcher: drawableFetcher{
			nextFn: func(layer id) id {
				entered <- struct{}{}
				return <-gate
			},
			releaseFn: func(obj id) {},
		},
	}
	defer func() {
		gate <- 0
		r.fetcher.stop()
	}()
	r.fetcher.start(r.metalLayer)
	<-entered

	// Normal steady-state frame waits for in-flight prefetch.
	if r.Ready(nil) {
		t.Fatal("expected Ready()=false while steady prefetch is in flight")
	}

	// After a layer geometry/backing change, Ready() must report true so resize
	// frames are not deferred behind a stale prefetch.
	r.layerChanged = true
	if !r.Ready(nil) {
		t.Fatal("expected Ready()=true when layerChanged=true")
	}

	// Failed/skipped drawable acquisition does not clear layerChanged so the next
	// valid frame still presents synchronously with Core Animation.
	if !r.layerChanged {
		t.Fatal("expected layerChanged=true to persist")
	}
}

func TestDrawableFetcherAcquireCachesAndTakeConsumes(t *testing.T) {
	var calls atomic.Int32
	var released atomic.Int32
	const fakeLayer = id(0x1111)
	f := &drawableFetcher{
		nextFn: func(layer id) id {
			calls.Add(1)
			return id(0xCAFE)
		},
		releaseFn: func(obj id) {
			if obj != 0 {
				released.Add(1)
			}
		},
	}
	if d := f.acquire(fakeLayer); d != id(0xCAFE) || calls.Load() != 1 {
		t.Fatalf("first acquire = (%v, calls=%d), want (0xCAFE, 1)", d, calls.Load())
	}
	// Second acquire and subsequent take reuse the cached drawable without calling nextFn again.
	if d := f.acquire(fakeLayer); d != id(0xCAFE) || calls.Load() != 1 {
		t.Fatalf("second acquire = (%v, calls=%d), want (0xCAFE, 1)", d, calls.Load())
	}
	if d := f.take(fakeLayer); d != id(0xCAFE) || calls.Load() != 1 {
		t.Fatalf("take = (%v, calls=%d), want (0xCAFE, 1)", d, calls.Load())
	}
	if released.Load() != 0 {
		t.Fatalf("unexpected release count = %d", released.Load())
	}
}
