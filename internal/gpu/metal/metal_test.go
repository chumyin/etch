//go:build darwin

package metal

import (
	"testing"
	"time"

)


func TestDrawableFetcherDiscardAsyncNonBlocking(t *testing.T) {
	entered := make(chan struct{}, 1)
	gate := make(chan id, 1)
	released := make(chan id, 2)
	woke := make(chan struct{}, 1)

	f := &drawableFetcher{
		nextFn: func(layer id) id {
			entered <- struct{}{}
			return <-gate
		},
		releaseFn: func(obj id) {
			if obj != 0 {
				released <- obj
			}
		},
	}
	defer f.stop()

	const layer = id(0x4321)
	f.start(layer)
	<-entered

	if f.ready(layer, func() { woke <- struct{}{} }) {
		t.Fatal("ready() returned true while nextFn was blocked")
	}

	// discardAsync must return immediately without waiting on nextFn.
	discardDone := make(chan struct{})
	go func() {
		f.discardAsync()
		close(discardDone)
	}()
	select {
	case <-discardDone:
	case <-time.After(time.Second):
		t.Fatal("discardAsync() blocked while nextFn was in flight")
	}

	// Unblock nextFn with a mock drawable handle; it must be released cleanly
	// without being stored in f.drawable or invoking the cancelled wake callback.
	const mockDrawable = id(0xDEAD)
	gate <- mockDrawable

	select {
	case got := <-released:
		if got != mockDrawable {
			t.Fatalf("releaseFn got %#x, want %#x", got, mockDrawable)
		}
	case <-time.After(time.Second):
		t.Fatal("timed out waiting for stale drawable release")
	}

	f.mu.Lock()
	for f.fetching {
		f.cond.Wait()
	}
	gotDrawable := f.drawable
	f.mu.Unlock()
	if gotDrawable != 0 {
		t.Fatalf("f.drawable = %#x after discardAsync, want 0", gotDrawable)
	}
	if len(woke) != 0 {
		t.Fatal("discardAsync() did not cancel pending wake callback")
	}

	// Also verify discardAsync releases an already-cached drawable immediately.
	f.start(layer)
	<-entered
	const cachedDrawable = id(0xBEEF)
	gate <- cachedDrawable
	f.mu.Lock()
	for f.fetching {
		f.cond.Wait()
	}
	f.mu.Unlock()
	f.discardAsync()
	select {
	case got := <-released:
		if got != cachedDrawable {
			t.Fatalf("cached releaseFn got %#x, want %#x", got, cachedDrawable)
		}
	case <-time.After(time.Second):
		t.Fatal("timed out waiting for cached drawable release")
	}
	f.mu.Lock()
	gotDrawable = f.drawable
	f.mu.Unlock()
	if gotDrawable != 0 {
		t.Fatalf("f.drawable = %#x after cached discardAsync, want 0", gotDrawable)
	}
}

