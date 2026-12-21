package etch

import (
	"sync/atomic"
	"testing"

	"ekesti.dev/etch/internal/os/content"
	"ekesti.dev/etch/internal/os/driver"
)

type a11yInitBackend struct {
	driver.Backend
	events []driver.SurfaceEventKind
}

func (b *a11yInitBackend) NewWindow(opts *driver.WindowOptions, h driver.WindowHandler) (driver.Window, error) {
	nw, err := b.Backend.NewWindow(opts, h)
	if err != nil {
		return nil, err
	}
	for _, kind := range b.events {
		h.SurfaceEvent(driver.SurfaceEvent{Kind: kind})
	}
	return nw, nil
}

// TestWindowAccessibilityEnabledDuringNewWindowPropagatesToContent verifies
// Finding #57: AccessibilityOn emitted synchronously by Backend.NewWindow
// (before Window.attachContent installs w.conn) must initialize
// content.Env.AccessibilityOn on the attached content rather than being dropped.
func TestWindowAccessibilityEnabledDuringNewWindowPropagatesToContent(t *testing.T) {
	runCase := func(t *testing.T, initEvents []driver.SurfaceEventKind, wantInitial bool) {
		t.Helper()
		var gotInitial atomic.Bool
		var envChangedCount atomic.Int32
		var latestEnvA11y atomic.Bool
		var ct *hostTestContent
		ct = &hostTestContent{}

		attach := func(conn *content.Conn) {
			gotInitial.Store(conn.Env.AccessibilityOn)
			latestEnvA11y.Store(conn.Env.AccessibilityOn)
			ct.AttachContent(conn)
			conn.EnvChanged = func(env content.Env, mask content.EnvMask) {
				if mask&content.EnvAccessibility != 0 {
					envChangedCount.Add(1)
					latestEnvA11y.Store(env.AccessibilityOn)
				}
			}
		}

		var w *Window
		var err error
		onMain(func() {
			orig := theBackend
			theBackend = &a11yInitBackend{Backend: orig, events: initEvents}
			defer func() { theBackend = orig }()
			w, err = newWindow(WindowOptions{
				Hidden:  true,
				Content: Content{attach: attach},
			}, nil, nil, nil)
		})
		if err != nil {
			t.Fatalf("newWindow: %v", err)
		}
		t.Cleanup(w.Destroy)

		if got := gotInitial.Load(); got != wantInitial {
			t.Fatalf("initial Env.AccessibilityOn = %v, want %v", got, wantInitial)
		}

		// Subsequent live toggle must still update Env.AccessibilityOn and fire EnvChanged.
		onMain(func() {
			nextKind := driver.AccessibilityOff
			if !wantInitial {
				nextKind = driver.AccessibilityOn
			}
			(&windowHandler{w}).SurfaceEvent(driver.SurfaceEvent{Kind: nextKind})
		})
		if got := latestEnvA11y.Load(); got == wantInitial {
			t.Fatalf("post-attach Env.AccessibilityOn = %v, want %v", got, !wantInitial)
		}
		if got := envChangedCount.Load(); got != 1 {
			t.Fatalf("EnvChanged(EnvAccessibility) count = %d, want 1", got)
		}
	}

	t.Run("AccessibilityOnDuringNewWindow", func(t *testing.T) {
		runCase(t, []driver.SurfaceEventKind{driver.AccessibilityOn}, true)
	})
	t.Run("AccessibilityOnThenOffDuringNewWindow", func(t *testing.T) {
		runCase(t, []driver.SurfaceEventKind{driver.AccessibilityOn, driver.AccessibilityOff}, false)
	})
}
