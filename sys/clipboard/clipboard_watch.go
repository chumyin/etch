package clipboard

import (
	"github.com/ekesti/etch/internal/os/driver"
	"github.com/ekesti/etch/internal/os/host"
)

type clipboardChangeWatch struct {
	listeners             host.Listeners[func()]
	stop                  func()
	generation            uint64
	dirty, queued, firing bool
	hooked                bool
}

var clipboardChanges clipboardChangeWatch

// WatchSupported reports whether the platform backend can observe system clipboard changes.
func WatchSupported() bool {
	needsApp("clipboard.WatchSupported")
	if !hostReady() {
		return false
	}
	return host.OnMainValue(func() bool {
		if cb, ok := host.Backend().(driver.CapabilityBackend); ok {
			return cb.Capabilities()&driver.CapClipboardWatch != 0
		}
		return true
	})
}

// Watch registers fn to run on the main thread after the system clipboard
// changes; off removes the listener and stops observation when none remain.
func Watch(fn func()) (off func()) {
	w := &clipboardChanges
	remove := w.listeners.Add(fn, false)
	w.update()
	return func() {
		remove()
		w.update()
	}
}

func (w *clipboardChangeWatch) update() {
	if host.IsReady == nil || host.WhenReady == nil || host.OnMain == nil || host.Backend == nil {
		return
	}
	if !host.IsReady() {
		host.WhenReady(w.sync)
		return
	}
	host.OnMain(w.sync)
}

func (w *clipboardChangeWatch) sync() {
	if clipboardBusy() || host.Backend == nil || host.Backend() == nil {
		return
	}
	if !w.hooked {
		w.hooked = true
		if host.OnQuit != nil {
			host.OnQuit(w.close)
		}
	}
	switch n := w.listeners.Len(); {
	case n == 0 && w.stop != nil:
		w.halt()
	case n != 0 && w.stop == nil:
		w.generation++
		generation := w.generation
		stop, err := host.Backend().Clipboard().WatchChanges(func() {
			if generation == w.generation {
				w.dirty = true
				w.schedule()
			}
		})
		if err == nil {
			w.stop = stop
		}
	}
}

func (w *clipboardChangeWatch) afterOperation() {
	w.sync()
	w.schedule()
}

func (w *clipboardChangeWatch) schedule() {
	if !w.dirty || w.queued || w.firing || clipboardBusy() || w.stop == nil || host.PostMain == nil {
		return
	}
	w.queued = true
	generation := w.generation
	host.PostMain(func() {
		if generation != w.generation {
			return
		}
		w.queued = false
		if clipboardBusy() || w.firing {
			return
		}
		w.dirty, w.firing = false, true
		defer func() { w.firing = false; w.schedule() }()
		for _, fn := range w.listeners.Snapshot() {
			if generation != w.generation {
				return
			}
			fn()
		}
	})
}

func (w *clipboardChangeWatch) halt() {
	w.generation++
	w.dirty, w.queued = false, false
	if w.stop != nil {
		stop := w.stop
		w.stop = nil
		stop()
	}
}

func (w *clipboardChangeWatch) close() {
	w.listeners.Clear()
	w.halt()
}
