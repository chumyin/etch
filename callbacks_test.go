//go:build !js

package etch

import "testing"

// TestWindowOnMove checks that the window is told when it was moved, and
// that a listener turned off is not told again.
func TestWindowOnMove(t *testing.T) {
	w, fw := testWindow(t, WindowOptions{})
	moves := 0
	off := w.OnMove(func() { moves++ })
	onMain(func() { fw.H.Moved() })
	if moves != 1 {
		t.Errorf("OnMove ran %d times, want 1", moves)
	}
	off()
	onMain(func() { fw.H.Moved() })
	if moves != 1 {
		t.Errorf("the listener turned off was told of the move again: %d times", moves)
	}
}
