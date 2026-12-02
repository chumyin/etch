//go:build darwin

package metal

import (
	"runtime"
	"sync"
)

const qosUserInteractive = 0x21

// drawableFetcher prefetches CAMetalLayer drawables on a dedicated OS thread
// after Present() so the main thread does not block waiting for WindowServer
// during Render().
type drawableFetcher struct {
	mu       sync.Mutex
	cond     sync.Cond
	fetchCh  chan id
	doneCh   chan struct{}
	drawable id
	fetching bool
	started  bool
	stopped  bool
	wake     func()

	// Optional test hooks overriding ObjC nextDrawable/release calls.
	nextFn    func(layer id) id // returns an already-retained drawable
	releaseFn func(obj id)
}

func (f *drawableFetcher) ensureInitLocked() {
	if f.cond.L == nil {
		f.cond.L = &f.mu
	}
}

func (f *drawableFetcher) fetchRetained(cs *callScratch, layer id) id {
	if f.nextFn != nil {
		return f.nextFn(layer)
	}
	pool := cs.poolPush()
	d := cs.msg0(layer, selNextDrawable)
	if d != 0 {
		cs.msg0(d, selRetain)
	}
	cs.poolPop(pool)
	return d
}

func (f *drawableFetcher) releaseDrawable(d id) {
	if d == 0 {
		return
	}
	if f.releaseFn != nil {
		f.releaseFn(d)
		return
	}
	releaseObj(d)
}

// ready reports whether a retained drawable is immediately available without
// blocking. If none is buffered yet and layer != 0, it starts a background fetch
// if idle, records wake to run once a drawable arrives, and returns false.
func (f *drawableFetcher) ready(layer id, wake func()) bool {
	if layer == 0 {
		return true
	}
	f.mu.Lock()
	f.ensureInitLocked()
	if f.stopped {
		f.wake = nil
		f.mu.Unlock()
		return true
	}
	if f.drawable != 0 {
		f.wake = nil
		f.mu.Unlock()
		return true
	}
	if wake != nil {
		f.wake = wake
	}
	startFetch := !f.fetching
	var ch chan id
	if startFetch {
		if !f.started {
			f.started = true
			f.fetchCh = make(chan id, 1)
			f.doneCh = make(chan struct{})
			go f.run(f.fetchCh, f.doneCh)
		}
		f.fetching = true
		ch = f.fetchCh
	}
	f.mu.Unlock()
	if startFetch {
		ch <- layer
	}
	return false
}

// start schedules an asynchronous prefetch of layer's next drawable unless one
// is already cached or in flight.
func (f *drawableFetcher) start(layer id) {
	if layer == 0 {
		return
	}
	f.mu.Lock()
	f.ensureInitLocked()
	if f.stopped || f.fetching || f.drawable != 0 {
		f.mu.Unlock()
		return
	}
	if !f.started {
		f.started = true
		f.fetchCh = make(chan id, 1)
		f.doneCh = make(chan struct{})
		go f.run(f.fetchCh, f.doneCh)
	}
	f.fetching = true
	ch := f.fetchCh
	f.mu.Unlock()
	ch <- layer
}

func (f *drawableFetcher) run(ch <-chan id, done chan<- struct{}) {
	runtime.LockOSThread()
	defer func() {
		close(done)
		runtime.UnlockOSThread()
	}()
	if fnPthreadSetQoS != nil {
		fnPthreadSetQoS(qosUserInteractive, 0)
	}
	var cs callScratch
	for layer := range ch {
		d := f.fetchRetained(&cs, layer)
		f.mu.Lock()
		f.drawable = d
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

// take returns a retained CAMetalDrawable if one was prefetched (waiting only
// for an in-flight fetch), or fetches synchronously from layer if none was
// started and layer != 0.
func (f *drawableFetcher) take(cs *callScratch, layer id) id {
	f.mu.Lock()
	f.ensureInitLocked()
	f.wake = nil
	for f.fetching {
		f.cond.Wait()
	}
	d := f.drawable
	f.drawable = 0
	stopped := f.stopped
	f.mu.Unlock()
	if d != 0 || layer == 0 || stopped {
		return d
	}
	return f.fetchRetained(cs, layer)
}

// drain waits for any in-flight fetch to complete and releases any held drawable.
// Call before mutating CAMetalLayer properties such as drawableSize or framebufferOnly.
func (f *drawableFetcher) drain() {
	d := f.take(nil, 0)
	f.releaseDrawable(d)
}

// stop drains any held drawable and shuts down the background thread cleanly.
func (f *drawableFetcher) stop() {
	f.mu.Lock()
	f.ensureInitLocked()
	f.wake = nil
	f.mu.Unlock()
	f.drain()
	f.mu.Lock()
	if f.stopped {
		done := f.doneCh
		f.mu.Unlock()
		if done != nil {
			<-done
		}
		return
	}
	f.stopped = true
	var ch chan id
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
