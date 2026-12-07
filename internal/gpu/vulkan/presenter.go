//go:build (linux || darwin) && !android && (amd64 || arm64)

package vulkan

import (
	"sync"
	"unsafe"
)

// acquirePollTimeoutNS bounds each vkAcquireNextImageKHR poll on the background
// pre-acquire thread so swapchain invalidation/destruction never deadlocks on
// Wayland compositors withholding frames while occluded or unmapped.
const acquirePollTimeoutNS uint64 = 50_000_000 // 50 ms

type vkAcquireReq struct {
	sc  vkSwapchainKHR
	sem vkSemaphore
	gen uint64
}

// swapchainAcquirer prefetches the next Vulkan swapchain image in a background
// worker after Present() so Ready() can defer compositing without blocking the
// host main thread in vkAcquireNextImageKHR when the compositor withholds frames.
type swapchainAcquirer struct {
	dev *Device

	mu        sync.Mutex
	cond      sync.Cond
	fetchCh   chan vkAcquireReq
	doneCh    chan struct{}
	gen       uint64
	fetching  bool
	hasResult bool
	dirtySem  bool
	imgIdx    uint32
	res       vkResult
	started   bool
	stopped   bool
	wake      func()

	// Optional test hook overriding vkAcquireNextImageKHR.
	acquireFn func(sc vkSwapchainKHR, sem vkSemaphore, timeoutNS uint64) (uint32, vkResult)
}

func (f *swapchainAcquirer) ensureInitLocked() {
	if f.cond.L == nil {
		f.cond.L = &f.mu
	}
}

func (f *swapchainAcquirer) acquire(sc vkSwapchainKHR, sem vkSemaphore, timeoutNS uint64) (uint32, vkResult) {
	if f.acquireFn != nil {
		return f.acquireFn(sc, sem, timeoutNS)
	}
	if f.dev == nil || f.dev.dev == 0 || sc == 0 || sem == 0 {
		return 0, vkErrorOutOfDateKHR
	}
	var imgIdx uint32
	acqRes := vkCall6(f.dev.dp.acquireNextImageKHR, f.dev.dev, uintptr(sc),
		uintptr(timeoutNS), uintptr(sem), 0, uintptr(unsafe.Pointer(&imgIdx)))
	return imgIdx, acqRes
}

// ready reports whether the swapchain can immediately proceed without stalling
// on an in-flight background acquire. When an acquire is in flight, it stores
// wake to notify once an image arrives and returns false.
func (f *swapchainAcquirer) ready(sc vkSwapchainKHR, wake func()) bool {
	if sc == 0 {
		return true
	}
	f.mu.Lock()
	f.ensureInitLocked()
	if f.stopped || !f.fetching {
		f.wake = nil
		f.mu.Unlock()
		return true
	}
	if wake != nil {
		f.wake = wake
	}
	f.mu.Unlock()
	return false
}

// start schedules an asynchronous swapchain acquire unless one is already
// cached, in flight, or stopped.
func (f *swapchainAcquirer) start(sc vkSwapchainKHR, sem vkSemaphore) {
	if sc == 0 || sem == 0 {
		return
	}
	f.mu.Lock()
	f.ensureInitLocked()
	if f.stopped || f.fetching || f.hasResult {
		f.mu.Unlock()
		return
	}
	if !f.started {
		f.started = true
		f.fetchCh = make(chan vkAcquireReq, 1)
		f.doneCh = make(chan struct{})
		go f.run(f.fetchCh, f.doneCh)
	}
	f.fetching = true
	req := vkAcquireReq{sc: sc, sem: sem, gen: f.gen}
	ch := f.fetchCh
	f.mu.Unlock()
	ch <- req
}

func (f *swapchainAcquirer) run(ch <-chan vkAcquireReq, done chan<- struct{}) {
	defer close(done)
	for req := range ch {
		var imgIdx uint32
		var res vkResult
		stale := false
		for {
			imgIdx, res = f.acquire(req.sc, req.sem, acquirePollTimeoutNS)
			f.mu.Lock()
			if f.gen != req.gen || f.stopped {
				if res == vkSuccess || res == vkSuboptimalKHR {
					f.dirtySem = true
				}
				stale = true
				break
			}
			if res != vkTimeout && res != vkNotReady {
				break
			}
			f.mu.Unlock()
		}
		if stale {
			f.fetching = false
			f.wake = nil
			f.cond.Broadcast()
			f.mu.Unlock()
			continue
		}
		f.imgIdx = imgIdx
		f.res = res
		f.hasResult = true
		f.fetching = false
		cb := f.wake
		f.wake = nil
		f.cond.Broadcast()
		f.mu.Unlock()
		if cb != nil {
			cb()
		}
	}
}

// peek returns the swapchain image index of a completed, unconsumed prefetch
// without consuming it. Returns ok=false when no ready prefetch exists.
func (f *swapchainAcquirer) peek(sc vkSwapchainKHR) (uint32, bool) {
	if sc == 0 {
		return 0, false
	}
	f.mu.Lock()
	f.ensureInitLocked()
	ok := !f.stopped && !f.fetching && f.hasResult && (f.res == vkSuccess || f.res == vkSuboptimalKHR)
	imgIdx := f.imgIdx
	f.mu.Unlock()
	return imgIdx, ok
}

// take consumes a cached or in-flight prefetched acquire result if one was
// initiated (waiting for completion if currently in flight). Returns ok=false
// if no prefetch was active so the caller can acquire synchronously.
func (f *swapchainAcquirer) take(sc vkSwapchainKHR) (imgIdx uint32, res vkResult, ok bool) {
	f.mu.Lock()
	f.ensureInitLocked()
	f.wake = nil
	for f.fetching {
		f.cond.Wait()
	}
	if !f.hasResult || sc == 0 || f.stopped {
		f.mu.Unlock()
		return 0, 0, false
	}
	imgIdx = f.imgIdx
	res = f.res
	f.hasResult = false
	f.imgIdx = 0
	f.res = 0
	f.mu.Unlock()
	return imgIdx, res, true
}

// invalidate cancels any pending prefetch, waits for an active acquire poll to
// observe cancellation, clears cached state, and reports whether a signaled
// semaphore from a completed acquire was discarded unconsumed.
func (f *swapchainAcquirer) invalidate() (discardedSignaled bool) {
	f.mu.Lock()
	f.ensureInitLocked()
	f.gen++
	f.wake = nil
	for f.fetching {
		f.cond.Wait()
	}
	if f.hasResult && (f.res == vkSuccess || f.res == vkSuboptimalKHR) {
		discardedSignaled = true
	}
	if f.dirtySem {
		discardedSignaled = true
		f.dirtySem = false
	}
	f.hasResult = false
	f.imgIdx = 0
	f.res = 0
	f.mu.Unlock()
	return discardedSignaled
}

// stop cancels any active prefetch and shuts down the background worker cleanly.
func (f *swapchainAcquirer) stop() {
	f.mu.Lock()
	f.ensureInitLocked()
	f.gen++
	f.wake = nil
	if f.stopped {
		done := f.doneCh
		f.mu.Unlock()
		if done != nil {
			<-done
		}
		return
	}
	f.stopped = true
	for f.fetching {
		f.cond.Wait()
	}
	f.hasResult = false
	f.imgIdx = 0
	f.res = 0
	f.dirtySem = false
	var ch chan vkAcquireReq
	var done chan struct{}
	if f.started {
		ch = f.fetchCh
		done = f.doneCh
	}
	f.mu.Unlock()
	if ch != nil {
		close(ch)
		<-done
	}
}
