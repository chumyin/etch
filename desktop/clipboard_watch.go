//go:build !js

package desktop

import "github.com/ekesti/etch/internal/host"

type clipboardChangeWatch struct {
	listeners             host.Listeners[func()]
	stop                  func()
	generation            uint64
	dirty, queued, firing bool
	hooked                bool
}

var clipboardChanges clipboardChangeWatch

// WatchClipboard registers fn to run on the main thread after the system
// clipboard changes; off removes the listener and stops observation when none remain.
func WatchClipboard(fn func()) (off func()) {
	w := &clipboardChanges
	remove := w.listeners.Add(fn, false)
	w.update()
	return func() {
		remove()
		w.update()
	}
}

func (w *clipboardChangeWatch) update() {
	if !host.IsReady() {
		host.WhenReady(w.sync)
		return
	}
	host.OnMain(w.sync)
}

func (w *clipboardChangeWatch) sync() {
	if host.ClipboardBusy() {
		return
	}
	if !w.hooked {
		w.hooked = true
		host.OnQuit(w.close)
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
	if !w.dirty || w.queued || w.firing || host.ClipboardBusy() || w.stop == nil {
		return
	}
	w.queued = true
	generation := w.generation
	host.PostMain(func() {
		if generation != w.generation {
			return
		}
		w.queued = false
		if host.ClipboardBusy() || w.firing {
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
