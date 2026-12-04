//go:build darwin && !ios

package darwin

import (
	"sync"

	"github.com/ebitengine/purego"
	"github.com/ebitengine/purego/objc"
)

type macClipboardWatchState struct {
	once     sync.Once
	timer    id
	gen      uint64
	active   bool
	change   int
	notify   func()
	newTimer func(id, objc.SEL, float64, id, objc.SEL, id, bool) id
}

var macClipboardWatch macClipboardWatchState

func (w *macClipboardWatchState) pollNow() {
	if w.notify == nil {
		return
	}
	withPool(func() {
		if w.notify == nil {
			return
		}
		change := sendInt(pasteboard(), "changeCount")
		if change != w.change {
			w.change = change
			w.notify()
		}
	})
}

func (w *macClipboardWatchState) stopTimer() {
	if old := w.timer; old != 0 {
		w.timer = 0
		send(old, "invalidate")
		release(old)
	}
}

func (w *macClipboardWatchState) startTimer() {
	if w.timer != 0 || w.notify == nil {
		return
	}
	observer := alloc("EtchClipboardObserver")
	w.timer = retain(w.newTimer(class("NSTimer"), sel("timerWithTimeInterval:target:selector:userInfo:repeats:"), .25, observer, sel("clipboardTick:"), 0, true))
	release(observer) // NSTimer retains its target until invalidated.
	// A tenth of the interval, as Apple asks of repeating timers, lets
	// the system fire it with its other wakeups: nobody notices a
	// change 25 ms later, and the app idles in fewer of them.
	msgSetFloat(w.timer, sel("setTolerance:"), .025)
	send(send(class("NSRunLoop"), "mainRunLoop"), "addTimer:forMode:", uintptr(w.timer), kCFRunLoopCommonModes)
}

func clipboardWatchSetActive(active bool) {
	w := &macClipboardWatch
	w.active = active
	if !active {
		withPool(w.stopTimer)
		return
	}
	if w.notify == nil {
		return
	}
	w.pollNow()
	if w.notify != nil && w.active {
		withPool(w.startTimer)
	}
}

// AppKit has no public pasteboard-change notification. Poll only its change
// count while active and asked, never its types/data (which can invoke lazy providers).
func (clipboard) WatchChanges(changed func()) (func(), error) {
	w := &macClipboardWatch
	w.gen++
	gen := w.gen
	withPool(func() {
		w.once.Do(func() {
			purego.RegisterFunc(&w.newTimer, msgSendAddr)
			classDef("EtchClipboardObserver", "NSObject", nil, []objc.MethodDef{
				method("clipboardTick:", func(_ id, _ objc.SEL, timer id) {
					if timer != w.timer {
						return
					}
					w.pollNow()
				}),
			})
		})
		w.stopTimer()
		w.change = sendInt(pasteboard(), "changeCount")
		w.notify = changed
		w.active = sendBool(send(class("NSApplication"), "sharedApplication"), "isActive")
		if w.active {
			w.startTimer()
		}
	})
	return func() {
		if w.gen != gen {
			return
		}
		w.notify = nil
		w.stopTimer()
	}, nil
}
