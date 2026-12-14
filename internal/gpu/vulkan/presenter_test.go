//go:build (linux || darwin) && !android && (amd64 || arm64)

package vulkan

import (
	"runtime"
	"sync/atomic"
	"testing"
	"time"
	"unsafe"
)

func TestSwapchainAcquirerReadyDeferAndWake(t *testing.T) {
	beforeGoroutines := runtime.NumGoroutine()
	entered := make(chan struct{}, 2)
	gate := make(chan vkResult, 4)
	var calls atomic.Int32
	var woke atomic.Int32

	a := &swapchainAcquirer{
		acquireFn: func(sc vkSwapchainKHR, sem vkSemaphore, timeoutNS uint64) (uint32, vkResult) {
			calls.Add(1)
			entered <- struct{}{}
			res := <-gate
			return 2, res
		},
	}

	const fakeSC = vkSwapchainKHR(0x2001)
	const fakeSem = vkSemaphore(0x3001)
	a.start(fakeSC, fakeSem)
	<-entered

	// Duplicate start while fetching is a no-op.
	a.start(fakeSC, fakeSem)
	if calls.Load() != 1 {
		t.Fatalf("duplicate start issued %d acquires, want 1", calls.Load())
	}

	if a.ready(fakeSC, func() { woke.Add(1) }) {
		t.Fatal("ready() = true while acquire in flight, want false")
	}

	gate <- vkSuccess
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		if woke.Load() == 1 && a.ready(fakeSC, nil) {
			break
		}
		time.Sleep(time.Millisecond)
	}
	if woke.Load() != 1 {
		t.Fatalf("wake count = %d, want 1", woke.Load())
	}
	if !a.ready(fakeSC, nil) {
		t.Fatal("ready() = false after acquire completed")
	}

	idx, res, ok := a.take(fakeSC)
	if !ok || res != vkSuccess || idx != 2 {
		t.Fatalf("take() = (%d, %v, %v), want (2, vkSuccess, true)", idx, res, ok)
	}
	if calls.Load() != 1 {
		t.Fatalf("take refetched cached image: calls=%d", calls.Load())
	}
	// Consumed cache -> second take reports ok=false.
	if _, _, ok := a.take(fakeSC); ok {
		t.Fatal("second take reported ok=true after consumption")
	}

	a.stop()
	a.stop()
	for time.Now().Before(deadline) {
		if runtime.NumGoroutine() <= beforeGoroutines {
			break
		}
		time.Sleep(time.Millisecond)
	}
}

func TestSwapchainAcquirerTimeoutCancelAndDirtySem(t *testing.T) {
	entered := make(chan struct{}, 8)
	var polls atomic.Int32
	a := &swapchainAcquirer{
		acquireFn: func(sc vkSwapchainKHR, sem vkSemaphore, timeoutNS uint64) (uint32, vkResult) {
			n := polls.Add(1)
			entered <- struct{}{}
			if n == 1 {
				return 0, vkTimeout
			}
			time.Sleep(5 * time.Millisecond)
			return 0, vkTimeout
		},
	}

	const fakeSC = vkSwapchainKHR(0x2002)
	const fakeSem = vkSemaphore(0x3002)
	a.start(fakeSC, fakeSem)
	<-entered
	<-entered // proved vkTimeout retried
	if a.invalidate() {
		t.Fatal("expected discardedSignaled=false after vkTimeout cancellation")
	}

	// Signaled cached result must report discardedSignaled=true on invalidate.
	a2 := &swapchainAcquirer{
		acquireFn: func(sc vkSwapchainKHR, sem vkSemaphore, timeoutNS uint64) (uint32, vkResult) {
			return 1, vkSuccess
		},
	}
	a2.start(fakeSC, fakeSem)
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		if a2.ready(fakeSC, nil) {
			a2.mu.Lock()
			has := a2.hasResult
			a2.mu.Unlock()
			if has {
				break
			}
		}
		time.Sleep(time.Millisecond)
	}
	if !a2.invalidate() {
		t.Fatal("expected discardedSignaled=true when cached vkSuccess is invalidated")
	}
	if a2.invalidate() {
		t.Fatal("second invalidate must report discardedSignaled=false")
	}
	a2.stop()

	// Cached vkErrorOutOfDateKHR does not leave a signaled semaphore.
	a3 := &swapchainAcquirer{
		acquireFn: func(sc vkSwapchainKHR, sem vkSemaphore, timeoutNS uint64) (uint32, vkResult) {
			return 0, vkErrorOutOfDateKHR
		},
	}
	a3.start(fakeSC, fakeSem)
	for time.Now().Before(deadline) {
		a3.mu.Lock()
		has := a3.hasResult
		a3.mu.Unlock()
		if has {
			break
		}
		time.Sleep(time.Millisecond)
	}
	if a3.invalidate() {
		t.Fatal("expected discardedSignaled=false on cached vkErrorOutOfDateKHR")
	}
	a3.stop()
}

func TestIncrementalPresentStructABI(t *testing.T) {
	if sz := unsafe.Sizeof(vkRectLayerKHR{}); sz != 20 {
		t.Fatalf("vkRectLayerKHR size = %d, want 20", sz)
	}
	if sz := unsafe.Sizeof(vkPresentRegionKHR{}); sz != 16 {
		t.Fatalf("vkPresentRegionKHR size = %d, want 16", sz)
	}
	if off := unsafe.Offsetof(vkPresentRegionKHR{}.PRectangles); off != 8 {
		t.Fatalf("vkPresentRegionKHR.PRectangles offset = %d, want 8", off)
	}
	if sz := unsafe.Sizeof(vkPresentRegionsKHR{}); sz != 32 {
		t.Fatalf("vkPresentRegionsKHR size = %d, want 32", sz)
	}
	if off := unsafe.Offsetof(vkPresentRegionsKHR{}.PNext); off != 8 {
		t.Fatalf("vkPresentRegionsKHR.PNext offset = %d, want 8", off)
	}
	if off := unsafe.Offsetof(vkPresentRegionsKHR{}.SwapchainCount); off != 16 {
		t.Fatalf("vkPresentRegionsKHR.SwapchainCount offset = %d, want 16", off)
	}
	if off := unsafe.Offsetof(vkPresentRegionsKHR{}.PRegions); off != 24 {
		t.Fatalf("vkPresentRegionsKHR.PRegions offset = %d, want 24", off)
	}
	if sz := unsafe.Sizeof(vkPhysicalDeviceSwapchainMaintenance1FeaturesEXT{}); sz != 24 {
		t.Fatalf("vkPhysicalDeviceSwapchainMaintenance1FeaturesEXT size = %d, want 24", sz)
	}
	if off := unsafe.Offsetof(vkPhysicalDeviceSwapchainMaintenance1FeaturesEXT{}.PNext); off != 8 {
		t.Fatalf("vkPhysicalDeviceSwapchainMaintenance1FeaturesEXT.PNext offset = %d, want 8", off)
	}
	if off := unsafe.Offsetof(vkPhysicalDeviceSwapchainMaintenance1FeaturesEXT{}.SwapchainMaintenance1); off != 16 {
		t.Fatalf("vkPhysicalDeviceSwapchainMaintenance1FeaturesEXT.SwapchainMaintenance1 offset = %d, want 16", off)
	}
}

func TestRendererBufferAgeConservativeFallback(t *testing.T) {
	r := &Renderer{}
	r.swap.swapchain = 1
	r.swap.lastFrames = []uint64{7, 6, 3}
	r.frameSeq.Store(7)

	// Without a pre-acquired image, BufferAge reports the conservative max age
	// across non-stale slots (7 -> age 1, 6 -> age 2), skipping stale slot 3 (>4).
	if got := r.BufferAge(); got != 2 {
		t.Fatalf("BufferAge = %d, want 2", got)
	}
	if r.lastReportedAge != 2 {
		t.Fatalf("lastReportedAge = %d, want 2", r.lastReportedAge)
	}

	// Dirty swapchain or needFullFrame resets reported age to 0.
	r.swapDirty = true
	if got := r.BufferAge(); got != 0 {
		t.Fatalf("BufferAge with swapDirty = %d, want 0", got)
	}
	r.swapDirty = false
	r.needFullFrame = true
	if got := r.BufferAge(); got != 0 {
		t.Fatalf("BufferAge with needFullFrame = %d, want 0", got)
	}
}

func TestSwapchainReclaimRetiredDeferredDrain(t *testing.T) {
	dev := &Device{dev: 1}
	s := &vkSwapchainState{
		retired: []retiredSwapchain{
			{swapchain: 10, retireVal: 5},
			{swapchain: 11, retireVal: 8},
		},
	}
	s.reclaimRetired(dev, 5+retiredSwapchainDrainLag-1, false)
	if len(s.retired) != 2 {
		t.Fatalf("retired drained early: got %d, want 2", len(s.retired))
	}
	s.reclaimRetired(dev, 5+retiredSwapchainDrainLag, false)
	if len(s.retired) != 1 || s.retired[0].swapchain != 11 {
		t.Fatalf("unexpected retired after first drain: %+v", s.retired)
	}
	s.reclaimRetired(dev, 0, true)
	if len(s.retired) != 0 {
		t.Fatalf("retired not cleared on all=true: %d", len(s.retired))
	}
}
