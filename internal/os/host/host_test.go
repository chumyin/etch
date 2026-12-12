package host

import (
	"testing"

	"github.com/ekesti/etch/internal/os/driver"
	"github.com/ekesti/etch/internal/os/mock"
)

func TestAwaitOKExitsOnStoppedOrStoppingBackend(t *testing.T) {
	origBackend := Backend
	origIsMain := IsMainThread
	origStopped := Stopped
	t.Cleanup(func() {
		Backend = origBackend
		IsMainThread = origIsMain
		Stopped = origStopped
	})

	b := mock.New()
	Backend = func() driver.Backend { return b }
	IsMainThread = func() bool { return true }
	Stopped = func() bool { return false }

	// StoppingBackend.Stopping() == true must exit without spinning.
	b.Quit()
	ch := make(chan int, 1)
	if v, ok := AwaitOK(ch); ok || v != 0 {
		t.Fatalf("AwaitOK after Quit = (%d, %v), want (0, false)", v, ok)
	}

	// Stopped() == true must also exit immediately even if backend isn't quitting.
	b2 := mock.New()
	Backend = func() driver.Backend { return b2 }
	Stopped = func() bool { return true }
	if v, ok := AwaitOK(ch); ok || v != 0 {
		t.Fatalf("AwaitOK when Stopped = (%d, %v), want (0, false)", v, ok)
	}

	// Pre-buffered value still delivered even when stopped.
	ch <- 42
	if v, ok := AwaitOK(ch); !ok || v != 42 {
		t.Fatalf("AwaitOK with buffered value = (%d, %v), want (42, true)", v, ok)
	}
}
