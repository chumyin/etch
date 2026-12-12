package clipboard

import (
	"sync"
	"sync/atomic"
	"testing"

	"github.com/ekesti/etch/internal/os/driver"
	"github.com/ekesti/etch/internal/os/host"
	"github.com/ekesti/etch/sys/transfer"
)

func watchClipboard(t *testing.T, fn func()) func() {
	t.Helper()
	off := Watch(fn)
	t.Cleanup(off)
	return off
}

func drainClipboardChanges() { host.OnMain(host.DrainMainLoop) }

func TestClipboardChangesSharedWatchAndNoReads(t *testing.T) {
	t.Cleanup(Clear)
	var reads, calls atomic.Int32
	if err := Write(transfer.New(transfer.NewItem(transfer.Lazy(transfer.Text, func() ([]byte, error) {
		reads.Add(1)
		return []byte("private"), nil
	})))); err != nil {
		t.Fatal(err)
	}
	starts := host.OnMainValue(func() int { return fb.ClipboardWatchStarts })
	stops := host.OnMainValue(func() int { return fb.ClipboardWatchStops })
	notify := func() {
		if !host.IsMainThread() {
			t.Error("callback outside main thread")
		}
		calls.Add(1)
	}
	one, two := watchClipboard(t, notify), watchClipboard(t, notify)
	drainClipboardChanges()
	if calls.Load() != 0 || reads.Load() != 0 {
		t.Fatal("subscribing read or reported existing contents")
	}
	host.OnMain(func() {
		fb.EmitClipboardChange()
		fb.EmitClipboardChange()
	})
	drainClipboardChanges()
	if calls.Load() != 2 || reads.Load() != 0 {
		t.Fatalf("calls=%d reads=%d", calls.Load(), reads.Load())
	}
	one()
	one()
	host.OnMain(func() { fb.EmitClipboardChange() })
	drainClipboardChanges()
	if calls.Load() != 3 {
		t.Fatalf("remaining listener: %d", calls.Load())
	}
	two()
	host.OnMain(func() {
		if fb.ClipboardWatchStarts-starts != 1 || fb.ClipboardWatchStops-stops != 1 {
			t.Error("listeners did not share one native watch")
		}
		fb.EmitClipboardChange()
	})
	drainClipboardChanges()
	if calls.Load() != 3 || reads.Load() != 0 {
		t.Fatal("removed listener called or provider read")
	}
}

func TestClipboardChangesCanReadAndWriteWithoutReentry(t *testing.T) {
	t.Cleanup(Clear)
	var calls int
	inCallback := false
	watchClipboard(t, func() {
		if inCallback {
			t.Error("nested clipboard callback")
		}
		inCallback = true
		defer func() { inCallback = false }()
		calls++
		want := "first"
		if calls > 1 {
			want = "second"
		}
		b, err := ReadFormat(transfer.Text)
		if err != nil || string(b) != want {
			t.Errorf("read in callback: %q, %v", b, err)
		}
		if calls == 1 {
			WriteText("second")
			host.DrainMainLoop() // a nested native modal loop must not reenter fn
		}
	})
	// In one call: the callback's nested loop runs what is posted meanwhile.
	host.OnMain(func() {
		WriteText("first")
		host.DrainMainLoop()
		if calls != 2 {
			t.Errorf("want two settled changes, got %d", calls)
		}
	})
}

func TestClipboardChangesWaitForNativeOperation(t *testing.T) {
	t.Cleanup(Clear)
	var calls int
	var inProvider bool
	if err := Write(transfer.New(transfer.NewItem(transfer.Lazy(transfer.Text, func() ([]byte, error) {
		inProvider = true
		host.DrainMainLoop()
		fb.EmitClipboardChange()
		host.DrainMainLoop()
		if calls != 0 {
			t.Error("callback ran from the nested loop")
		}
		return []byte("op"), nil
	})))); err != nil {
		t.Fatal(err)
	}
	watchClipboard(t, func() {
		calls++
		if clipboardBusy() {
			t.Error("callback ran inside a native clipboard operation")
		}
	})
	host.OnMain(func() {
		fb.EmitClipboardChange() // queue before the native operation starts
		_, _ = ReadFormat(transfer.Text)
	})
	if !inProvider {
		t.Fatal("lazy provider did not run")
	}
	drainClipboardChanges()
	host.OnMain(func() {
		if calls != 1 {
			t.Errorf("deferred changes = %d", calls)
		}
	})
}

func TestClipboardChangesCancelQueuedAndRestart(t *testing.T) {
	var old, current atomic.Int32
	off := watchClipboard(t, func() { old.Add(1) })
	var next func()
	host.OnMain(func() {
		fb.EmitClipboardChange()
		off()
		next = Watch(func() { current.Add(1) })
	})
	t.Cleanup(next)
	drainClipboardChanges()
	if old.Load() != 0 || current.Load() != 0 {
		t.Fatal("a stale event crossed a watch restart")
	}
	host.OnMain(func() { fb.EmitClipboardChange() })
	drainClipboardChanges()
	if current.Load() != 1 {
		t.Fatal("restarted watch missed the next change")
	}
}

func TestClipboardChangesCancelFromCallback(t *testing.T) {
	var first, second atomic.Int32
	var offFirst, offSecond func()
	offFirst = watchClipboard(t, func() {
		first.Add(1)
		offFirst()
		offSecond()
	})
	offSecond = watchClipboard(t, func() { second.Add(1) })
	host.OnMain(func() { fb.EmitClipboardChange() })
	drainClipboardChanges()
	if first.Load() != 1 || second.Load() != 0 {
		t.Fatal("a listener heard a change after the last ones were removed")
	}
}

// A backend that cannot observe the clipboard leaves the listeners
// uncalled, and the next listener asks it again.
func TestClipboardChangesUnobservable(t *testing.T) {
	var calls atomic.Int32
	host.OnMain(func() { fb.ClipboardWatchError = driver.ErrUnsupported })
	starts := host.OnMainValue(func() int { return fb.ClipboardWatchStarts })
	off := Watch(func() { calls.Add(1) })
	t.Cleanup(off)
	host.OnMain(func() {
		fb.EmitClipboardChange()
		if fb.ClipboardWatchStarts != starts {
			t.Error("a failed watch counts as started")
		}
		fb.ClipboardWatchError = nil
	})
	drainClipboardChanges()
	if calls.Load() != 0 {
		t.Fatal("a listener heard a clipboard nobody watches")
	}
	watchClipboard(t, func() { calls.Add(1) })
	host.OnMain(func() { fb.EmitClipboardChange() })
	drainClipboardChanges()
	if calls.Load() != 2 {
		t.Fatalf("listeners heard %d changes once the backend watched, want 2", calls.Load())
	}
}

func TestClipboardChangesShutdown(t *testing.T) {
	var calls atomic.Int32
	off := watchClipboard(t, func() { calls.Add(1) })
	stops := host.OnMainValue(func() int { return fb.ClipboardWatchStops })
	host.OnMain(func() {
		fb.EmitClipboardChange()
		clipboardChanges.close() // the cleanup the app runs when it quits (App.OnQuit)
		if fb.ClipboardWatchStops-stops != 1 {
			t.Error("quitting left the native watch running")
		}
	})
	off()
	drainClipboardChanges()
	if calls.Load() != 0 {
		t.Fatal("callback survived shutdown cleanup")
	}
	host.OnMain(func() {
		clipboardStopped = true
		defer func() { clipboardStopped = false }()
		starts := fb.ClipboardWatchStarts
		Watch(func() {})()
		if fb.ClipboardWatchStarts != starts {
			t.Error("a listener added after shutdown started a native watch")
		}
	})
}

// Watching touches nothing the clipboard holds, so a provider, which may
// not read or write the clipboard, may add a listener.
func TestClipboardChangesFromProvider(t *testing.T) {
	t.Cleanup(Clear)
	var calls atomic.Int32
	var off func()
	if err := Write(transfer.New(transfer.NewItem(transfer.Lazy(transfer.Text, func() ([]byte, error) {
		off = Watch(func() { calls.Add(1) })
		return []byte("text"), nil
	})))); err != nil {
		t.Fatal(err)
	}
	if _, err := ReadFormat(transfer.Text); err != nil {
		t.Fatal(err)
	}
	if off == nil {
		t.Fatal("the provider did not run")
	}
	t.Cleanup(off)
	drainClipboardChanges()
	before := calls.Load()
	host.OnMain(func() { fb.EmitClipboardChange() })
	drainClipboardChanges()
	if calls.Load() != before+1 {
		t.Fatalf("a listener added by a provider heard %d changes, want 1", calls.Load()-before)
	}
}

// A listener added before the app is ready, as main's are before App.Run,
// is watched for once it is.
func TestClipboardChangesBeforeReady(t *testing.T) {
	var calls atomic.Int32
	starts := host.OnMainValue(func() int { return fb.ClipboardWatchStarts })

	origIsReady, origWhenReady := host.IsReady, host.WhenReady
	var mu sync.Mutex
	ready := false
	var pending []func()
	host.IsReady = func() bool {
		mu.Lock()
		defer mu.Unlock()
		return ready
	}
	host.WhenReady = func(fn func()) {
		mu.Lock()
		if ready {
			mu.Unlock()
			host.PostMain(fn)
			return
		}
		pending = append(pending, fn)
		mu.Unlock()
	}
	t.Cleanup(func() { host.IsReady, host.WhenReady = origIsReady, origWhenReady })

	off := Watch(func() { calls.Add(1) })
	t.Cleanup(off)

	// What the app does when it finishes launching.
	mu.Lock()
	ready = true
	fns := pending
	pending = nil
	mu.Unlock()

	host.OnMain(func() {
		if fb.ClipboardWatchStarts != starts {
			t.Error("the native watch started before the app was ready")
		}
		for _, fn := range fns {
			fn()
		}
		if fb.ClipboardWatchStarts-starts != 1 {
			t.Errorf("the app becoming ready started %d native watches, want 1", fb.ClipboardWatchStarts-starts)
		}
		fb.EmitClipboardChange()
	})
	drainClipboardChanges()
	if calls.Load() != 1 {
		t.Fatalf("a listener added before the app was ready heard %d changes, want 1", calls.Load())
	}
}

func TestClipboardTextRoundTrip(t *testing.T) {
	t.Cleanup(Clear)
	if err := WriteText("copied"); err != nil {
		t.Fatalf("WriteText: %v", err)
	}
	if got := ReadText(); got != "copied" {
		t.Errorf("ReadText = %q, want %q", got, "copied")
	}
}

func TestClipboardWriteHTMLDoesNotPollutePlainText(t *testing.T) {
	t.Cleanup(Clear)
	if err := WriteHTML("<b>hello</b>"); err != nil {
		t.Fatalf("WriteHTML: %v", err)
	}
	if got := ReadHTML(); got != "<b>hello</b>" {
		t.Errorf("ReadHTML = %q, want %q", got, "<b>hello</b>")
	}
	if got := ReadText(); got != "" {
		t.Errorf("ReadText after WriteHTML = %q, want empty (no raw markup copied as plain text)", got)
	}
}

func TestClipboardWatchSupported(t *testing.T) {
	if !WatchSupported() {
		t.Fatal("WatchSupported = false on default mock backend, want true")
	}
	host.OnMain(func() { fb.UnsupportedCaps |= driver.CapClipboardWatch })
	t.Cleanup(func() {
		host.OnMain(func() { fb.UnsupportedCaps &^= driver.CapClipboardWatch })
	})
	if WatchSupported() {
		t.Fatal("WatchSupported = true with CapClipboardWatch disabled, want false")
	}
}

func TestClipboardWriteMultipleOptionsReturnsError(t *testing.T) {
	if err := Write(transfer.TextData("hi"), Options{}, Options{Concealed: true}); err == nil {
		t.Fatal("expected error when passing more than one Options to clipboard.Write")
	}
}
