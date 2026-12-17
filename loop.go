package etch

import (
	"sync"

	"github.com/ekesti/etch/internal/os/driver"
)

// mainLoop is a FIFO of functions waiting to run on the main thread. The
// backend drains it (AppHandler.Dispatch) whenever it has been signaled.
type mainLoop struct {
	mu       sync.Mutex
	buf      []func()
	head     int
	n        int
	signaled bool
	closed   bool
	closedCh chan struct{}
	signalFn func() // nil uses backend().Signal()
}

var loop mainLoop

func (l *mainLoop) signal() {
	if l.signalFn != nil {
		l.signalFn()
		return
	}
	backend().Signal()
}

// post schedules fn on the main thread. It reports false when the event
// loop has already shut down and fn will never run.
func (l *mainLoop) post(fn func()) bool {
	if fn == nil {
		return false
	}
	l.mu.Lock()
	if l.closed {
		l.mu.Unlock()
		return false
	}
	shouldSignal := l.pushLocked(fn)
	l.mu.Unlock()
	if shouldSignal {
		l.signal()
	}
	return true
}

func (l *mainLoop) pushLocked(fn func()) (shouldSignal bool) {
	if l.n == len(l.buf) {
		newCap := max(len(l.buf)*2, 16)
		grown := make([]func(), newCap)
		if l.n > 0 {
			copied := copy(grown, l.buf[l.head:])
			copy(grown[copied:], l.buf[:l.head])
		}
		l.buf = grown
		l.head = 0
	}
	tail := (l.head + l.n) % len(l.buf)
	l.buf[tail] = fn
	l.n++
	if !l.signaled {
		l.signaled = true
		return true
	}
	return false
}

// drain runs queued functions, one at a time, until the queue is empty.
// Main thread only. A function running a loop of its own, as a context
// menu, a modal dialog or await does, runs those queued behind it, which
// it may be waiting for: the backend is signaled at most once per burst
// while queued items remain.
func (l *mainLoop) drain() {
	// Entry consumes the signal that woke this dispatch turn.
	cleared := false
	for {
		l.mu.Lock()
		if !cleared {
			l.signaled = false
			cleared = true
		}
		if l.n == 0 {
			l.signaled = false
			if len(l.buf) > 64 {
				l.buf = nil
				l.head = 0
			}
			l.mu.Unlock()
			return
		}
		fn := l.buf[l.head]
		l.buf[l.head] = nil
		l.head = (l.head + 1) % len(l.buf)
		l.n--
		needSignal := l.n > 0 && !l.signaled
		if needSignal {
			l.signaled = true
		}
		l.mu.Unlock()
		if needSignal {
			l.signal()
		}
		fn()
	}
}

// stopped reports whether the loop has shut down.
func (l *mainLoop) stopped() bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.closed
}

// done returns a channel that is closed once the loop has shut down.
func (l *mainLoop) done() <-chan struct{} {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.closedCh == nil {
		l.closedCh = make(chan struct{})
		if l.closed {
			close(l.closedCh)
		}
	}
	return l.closedCh
}

// shutdown runs whatever is still queued and rejects later posts. The
// queue is closed in the same critical section that finds it empty, so no
// post is accepted without running.
func (l *mainLoop) shutdown() {
	for {
		l.drain()
		l.mu.Lock()
		if l.n == 0 {
			alreadyClosed := l.closed
			l.closed = true
			l.buf = nil
			l.head = 0
			if !alreadyClosed && l.closedCh != nil {
				close(l.closedCh)
			}
			l.mu.Unlock()
			return
		}
		l.mu.Unlock()
	}
}

func isMainThread() bool { return backend().IsMainThread() }

// RunOnMain runs fn on the main (UI) thread and waits for it to return.
// Use it to call native APIs directly, e.g. through Window.NativeHandle,
// or to read and change the state a window's Content shows without
// the redraw that Window.Update makes.
// It runs fn right away when called on the main thread, and drops it after
// the application has quit.
func RunOnMain(fn func()) { onMain(fn) }

// PostOnMain schedules fn to run asynchronously on the main (UI) thread and
// returns immediately without blocking the caller. It reports false when fn
// is nil or the event loop has already shut down.
func PostOnMain(fn func()) bool { return loop.post(fn) }

var onMainWaitPool = sync.Pool{
	New: func() any { return make(chan struct{}, 1) },
}

// onMain runs fn on the main thread and waits for it to return. It runs fn
// directly when called on the main thread. After the event loop has shut
// down fn is dropped.
func onMain(fn func()) {
	if isMainThread() {
		fn()
		return
	}
	done := onMainWaitPool.Get().(chan struct{})
	if !loop.post(func() {
		defer func() { done <- struct{}{} }()
		fn()
	}) {
		onMainWaitPool.Put(done)
		return
	}
	<-done
	onMainWaitPool.Put(done)
}

// onMainValue is onMain for functions returning a value.
func onMainValue[T any](fn func() T) T {
	if isMainThread() {
		return fn()
	}
	var v T
	onMain(func() { v = fn() })
	return v
}

// await blocks until a value arrives on ch. On the main thread it keeps
// processing native events so the UI stays responsive and the value can
// actually be produced. Whoever sends on ch must call wake afterwards.
func await[T any](ch <-chan T) T {
	if !isMainThread() {
		return <-ch
	}
	b := backend()
	sb, _ := b.(driver.StoppingBackend)
	for {
		select {
		case v := <-ch:
			return v
		default:
		}
		if loop.stopped() || (sb != nil && sb.Stopping()) {
			select {
			case v := <-ch:
				return v
			default:
				var zero T
				return zero
			}
		}
		b.Step()
	}
}

// deliver sends v on a buffered channel consumed by await and wakes the main
// thread in case it is waiting.
func deliver[T any](ch chan<- T, v T) {
	ch <- v
	backend().Wake()
}
