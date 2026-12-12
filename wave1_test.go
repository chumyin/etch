package etch

import (
	"errors"
	"sync/atomic"
	"testing"
	"time"

	"github.com/ekesti/etch/internal/os/content"
	"github.com/ekesti/etch/internal/os/driver"
	"github.com/ekesti/etch/sys/transfer"
)

func TestNewWindowAndFlyoutErrors(t *testing.T) {
	if _, err := NewWindow(WindowOptions{BackgroundColor: "not-a-color"}); err == nil {
		t.Error("NewWindow accepted invalid BackgroundColor")
	}
	if _, err := NewWindow(WindowOptions{VibrancyTint: "not-a-color"}); err == nil {
		t.Error("NewWindow accepted invalid VibrancyTint")
	}

	parent, _ := testWindow(t, WindowOptions{Hidden: true})
	parent.Destroy()
	before := len(Windows())
	if w, err := NewWindow(WindowOptions{Parent: parent}); !errors.Is(err, ErrWindowClosed) {
		if w != nil {
			w.Destroy()
		}
		t.Errorf("NewWindow with destroyed parent = (%v, %v), want ErrWindowClosed", w, err)
	}
	if got := len(Windows()); got != before {
		t.Errorf("destroyed parent left orphaned window: before=%d after=%d", before, got)
	}

	if _, err := NewFlyout(FlyoutOptions{}); err == nil {
		t.Error("NewFlyout with neither Parent nor Tray succeeded")
	}
	live, _ := testWindow(t, WindowOptions{Hidden: true})
	if _, err := NewFlyout(FlyoutOptions{Parent: live, Placement: "bogus"}); err == nil {
		t.Error("NewFlyout with unknown placement succeeded")
	}
	if _, err := NewFlyout(FlyoutOptions{Parent: parent}); !errors.Is(err, ErrWindowClosed) {
		t.Errorf("NewFlyout with destroyed parent = %v, want ErrWindowClosed", err)
	}
	deadTray := &TrayAnchor{get: func() (driver.Tray, bool) { return nil, false }}
	if _, err := NewFlyout(FlyoutOptions{Tray: deadTray}); err == nil {
		t.Error("NewFlyout with destroyed tray succeeded")
	}
}

func TestWindowCloseReentrantInOnClose(t *testing.T) {
	w, _ := testWindow(t, WindowOptions{Hidden: true})
	var calls atomic.Int32
	w.OnClose(func(e *CloseEvent) {
		if calls.Add(1) == 1 {
			// Re-entrant Close inside OnClose must not recurse or stack overflow.
			w.Close()
		}
	})
	w.Close()
	if !w.IsDestroyed() {
		t.Fatal("window was not closed")
	}
	if got := calls.Load(); got != 1 {
		t.Errorf("OnClose fired %d times, want 1", got)
	}
}

func TestWindowSetIconDestroyedReturnsErrWindowClosed(t *testing.T) {
	w, _ := testWindow(t, WindowOptions{Hidden: true})
	w.Destroy()
	if err := w.SetIcon([]byte("png")); !errors.Is(err, ErrWindowClosed) {
		t.Errorf("SetIcon on destroyed window = %v, want ErrWindowClosed", err)
	}
}

func TestStartDataDragCleansUpWhenConnCleared(t *testing.T) {
	w, _ := testWindow(t, WindowOptions{
		Hidden:  true,
		Content: Content{attach: func(*content.Conn) {}},
	})
	doneCh := make(chan transfer.Result, 2)
	var doneCount atomic.Int32
	onMain(func() {
		err := w.startDataDragPrepared(
			transfer.TextData("drag-payload"),
			nil,
			transfer.DragOptions{
				Operations: transfer.Copy,
				Done: func(r transfer.Result) {
					doneCount.Add(1)
					doneCh <- r
				},
			},
			0, 0, nil, 0, 0,
		)
		if err != nil {
			t.Errorf("startDataDragPrepared: %v", err)
			return
		}
		// Simulate content detaching before the posted drag callback executes.
		w.conn.Store(nil)
	})
	select {
	case res := <-doneCh:
		if !res.Canceled {
			t.Errorf("expected Canceled result, got %+v", res)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("timed out waiting for StartDataDrag Done callback")
	}
	onMain(func() {
		if activeDataDrag != nil {
			t.Error("activeDataDrag was not cleared")
		}
	})
	if got := doneCount.Load(); got != 1 {
		t.Errorf("Done called %d times, want 1", got)
	}
}

func TestScreenSnapshotNilSafe(t *testing.T) {
	s := &ScreenModule{}
	if ds := s.displays.Load(); ds != nil {
		t.Fatal("fresh ScreenModule should start uncached")
	}
	_ = Screen.snapshot()
	_ = Screen.rawSnapshot()
}
