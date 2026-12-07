//go:build darwin

package metal

import (
	"runtime"
	"sync"
)

const qosUserInteractive = 0x21

type fetchReq struct {
	layer id
	gen   uint64
}

// drawableFetcher prefetches CAMetalLayer drawables on a dedicated OS thread
// after Present() so the main thread does not block waiting for WindowServer
// during Render().
type drawableFetcher struct {
	mu       sync.Mutex
	cond     sync.Cond
	fetchCh  chan fetchReq
	doneCh   chan struct{}
	drawable id
	gen      uint64
	fetching bool
	started  bool
	stopped  bool
	wake     func()

	// Optional test hooks overriding ObjC nextDrawable/texture/release calls.
	nextFn    func(layer id) id // returns an already-retained drawable
	texFn     func(d id) id     // returns drawable's backing texture
	releaseFn func(obj id)
}

func (f *drawableFetcher) ensureInitLocked() {
	if f.cond.L == nil {
		f.cond.L = &f.mu
	}
}

func (f *drawableFetcher) fetchRetained(layer id) id {
	if f.nextFn != nil {
		return f.nextFn(layer)
	}
	pool := poolPush()
	d := msg0(layer, selNextDrawable)
	if d != 0 {
		msg0(d, selRetain)
	}
	poolPop(pool)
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

// ready reports whether a frame can acquire a drawable immediately without
// stalling on an in-flight background fetch. When a prefetch is in flight,
// it records wake to run once the drawable arrives and returns false.
func (f *drawableFetcher) ready(layer id, wake func()) bool {
	if layer == 0 {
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
		f.fetchCh = make(chan fetchReq, 1)
		f.doneCh = make(chan struct{})
		go f.run(f.fetchCh, f.doneCh)
	}
	f.fetching = true
	req := fetchReq{layer: layer, gen: f.gen}
	ch := f.fetchCh
	f.mu.Unlock()
	ch <- req
}

func (f *drawableFetcher) run(ch <-chan fetchReq, done chan<- struct{}) {
	runtime.LockOSThread()
	defer func() {
		close(done)
		runtime.UnlockOSThread()
	}()
	pthreadSetQoS(qosUserInteractive, 0)
	for req := range ch {
		d := f.fetchRetained(req.layer)
		f.mu.Lock()
		if f.gen != req.gen || f.stopped {
			f.fetching = false
			f.wake = nil
			f.cond.Broadcast()
			f.mu.Unlock()
			f.releaseDrawable(d)
			continue
		}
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

// peekTexture returns the backing texture of a cached, ready prefetched
// drawable without consuming the drawable, or 0 if none is ready.
func (f *drawableFetcher) peekTexture(layer id) id {
	if layer == 0 {
		return 0
	}
	f.mu.Lock()
	f.ensureInitLocked()
	var tex id
	if !f.stopped && !f.fetching && f.drawable != 0 {
		if f.texFn != nil {
			tex = f.texFn(f.drawable)
		} else {
			tex = msg0(f.drawable, selTexture)
		}
	}
	f.mu.Unlock()
	return tex
}

// take returns a retained CAMetalDrawable if one was prefetched (waiting only
// for an in-flight fetch), or fetches synchronously from layer if none was
// started and layer != 0.
func (f *drawableFetcher) take(layer id) id {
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
	return f.fetchRetained(layer)
}

// drain waits for any in-flight fetch to complete and releases any held drawable.
// Call before mutating CAMetalLayer properties such as drawableSize or framebufferOnly.
func (f *drawableFetcher) drain() {
	d := f.take(0)
	f.releaseDrawable(d)
}

// discardAsync invalidates any in-flight fetch and releases any held drawable
// without waiting for WindowServer's nextDrawable call to return.
func (f *drawableFetcher) discardAsync() {
	f.mu.Lock()
	f.ensureInitLocked()
	f.gen++
	f.wake = nil
	d := f.drawable
	f.drawable = 0
	f.cond.Broadcast()
	f.mu.Unlock()
	if d != 0 {
		f.releaseDrawable(d)
	}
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
	var ch chan fetchReq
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
