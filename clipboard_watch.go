package etch

type clipboardChangeWatch struct {
	listeners             listeners[func()]
	stop                  func()
	generation            uint64
	dirty, queued, firing bool
	hooked                bool
}

var clipboardChanges clipboardChangeWatch

// Watch registers fn to run on the main thread after the system clipboard
// changes; off removes the listener and stops observation when none remain.
func (ClipboardModule) Watch(fn func()) (off func()) {
	w := &clipboardChanges
	remove := w.listeners.add(fn, false)
	w.update()
	return func() {
		remove()
		w.update()
	}
}

func (w *clipboardChangeWatch) update() {
	if !App.IsReady() {
		App.WhenReady(w.sync)
		return
	}
	onMain(w.sync)
}

func (w *clipboardChangeWatch) sync() {
	if clipboardBusy() {
		return
	}
	if !w.hooked {
		w.hooked = true
		App.OnQuit(w.close)
	}
	switch n := w.listeners.len(); {
	case n == 0 && w.stop != nil:
		w.halt()
	case n != 0 && w.stop == nil:
		w.generation++
		generation := w.generation
		stop, err := backend().Clipboard().WatchChanges(func() {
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
	if !w.dirty || w.queued || w.firing || clipboardBusy() || w.stop == nil {
		return
	}
	w.queued = true
	generation := w.generation
	postMain(func() {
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
