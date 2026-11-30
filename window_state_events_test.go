package etch

import (
	"strings"
	"sync"
	"testing"
)

// TestWindowBlur checks that a window asked to drop the keyboard does, and
// tells its listeners until they are turned off.
func TestWindowBlur(t *testing.T) {
	w, _ := testWindow(t, WindowOptions{})
	w.Focus()
	if FocusedWindow() != w {
		t.Fatal("the window is not the focused one")
	}
	var blurred int
	off := w.OnBlur(func() { blurred++ })
	w.Blur()
	if FocusedWindow() != nil {
		t.Error("a blurred window is still the focused one")
	}
	if blurred != 1 {
		t.Errorf("OnBlur ran %d times, want 1", blurred)
	}
	off()
	w.Focus()
	w.Blur()
	if blurred != 1 {
		t.Errorf("the listener turned off was told of a blur again: %d times", blurred)
	}
}

// TestWindowUnmaximize checks that a maximized window is restored, telling
// its listeners as the system does.
func TestWindowUnmaximize(t *testing.T) {
	w, _ := testWindow(t, WindowOptions{})
	w.Maximize()
	if !w.IsMaximized() {
		t.Fatal("Maximize did not maximize the window")
	}
	var restored int
	off := w.OnUnmaximize(func() { restored++ })
	w.Unmaximize()
	if w.IsMaximized() {
		t.Error("Unmaximize left the window maximized")
	}
	if restored != 1 {
		t.Errorf("OnUnmaximize ran %d times, want 1", restored)
	}
	off()
	w.Maximize()
	w.Unmaximize()
	if restored != 1 {
		t.Errorf("the listener turned off was told of a restore again: %d times", restored)
	}
}

// TestWindowFullScreen checks entering and leaving full screen: the window
// says where it is, tells its listeners as the system does, and toggling
// follows where it is.
func TestWindowFullScreen(t *testing.T) {
	w, fw := testWindow(t, WindowOptions{})
	if w.IsFullScreen() {
		t.Fatal("a window starts out of full screen")
	}
	var entered, left int
	offEnter := w.OnEnterFullScreen(func() { entered++ })
	defer offEnter()
	offLeave := w.OnLeaveFullScreen(func() { left++ })
	defer offLeave()

	w.SetFullScreen(true)
	if !w.IsFullScreen() {
		t.Error("SetFullScreen(true) did not enter full screen")
	}
	onMain(func() { fw.H.EnteredFullScreen() })
	if entered != 1 {
		t.Errorf("OnEnterFullScreen ran %d times, want 1", entered)
	}

	w.SetFullScreen(false)
	if w.IsFullScreen() {
		t.Error("SetFullScreen(false) did not leave full screen")
	}
	onMain(func() { fw.H.LeftFullScreen() })
	if left != 1 {
		t.Errorf("OnLeaveFullScreen ran %d times, want 1", left)
	}

	// Toggling follows the window's own state.
	w.ToggleFullScreen()
	if !w.IsFullScreen() {
		t.Error("ToggleFullScreen did not enter full screen")
	}
	w.ToggleFullScreen()
	if w.IsFullScreen() {
		t.Error("ToggleFullScreen did not leave full screen")
	}

	offEnter()
	offLeave()
	onMain(func() { fw.H.EnteredFullScreen() })
	onMain(func() { fw.H.LeftFullScreen() })
	if entered != 1 || left != 1 {
		t.Errorf("the listeners turned off were told of %d entries and %d leaves", entered-1, left-1)
	}
}

func TestWindowStateAndEvents(t *testing.T) {
	w, _ := testWindow(t, WindowOptions{})
	var events []string
	var mu sync.Mutex
	record := func(name string) func() {
		return func() { mu.Lock(); events = append(events, name); mu.Unlock() }
	}
	w.OnMaximize(record("maximize"))
	w.OnUnmaximize(record("unmaximize"))
	w.OnMinimize(record("minimize"))
	w.OnRestore(record("restore"))
	w.OnResize(record("resize"))
	w.OnFocus(record("focus"))

	w.ToggleMaximize()
	if !w.IsMaximized() {
		t.Error("ToggleMaximize did not maximize")
	}
	w.ToggleMaximize()
	w.Minimize()
	w.Restore()
	w.SetSize(640, 480)
	w.Focus()
	if FocusedWindow() != w {
		t.Error("FocusedWindow")
	}
	if width, height := w.Size(); width != 640 || height != 480 {
		t.Errorf("Size = %d,%d", width, height)
	}
	mu.Lock()
	defer mu.Unlock()
	want := "maximize,unmaximize,minimize,restore,resize,focus"
	if got := strings.Join(events, ","); got != want {
		t.Errorf("events = %s, want %s", got, want)
	}
}
