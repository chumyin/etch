//go:build linux && !android && (amd64 || arm64)

package linux

import (
	"testing"

	"github.com/ekesti/etch/internal/os/driver"
)

func TestModalChildWindowBlocksParentInput(t *testing.T) {
	parent := &window{h: &testWindowHandler{}, visible: true}
	other := &window{h: &testWindowHandler{}, visible: true}
	child := &window{
		h:       &testWindowHandler{},
		visible: false,
		opts:    &driver.WindowOptions{Modal: true, Parent: parent},
	}
	grandchild := &window{
		h:       &testWindowHandler{},
		visible: false,
		opts:    &driver.WindowOptions{Modal: true, Parent: child},
	}

	b := &Backend{
		windows: map[uint32]*window{
			1: parent,
			2: other,
			3: child,
			4: grandchild,
		},
	}

	// Hidden modal child must not block parent.
	if b.modalBlocksWindow(parent) || !b.canDeliverInput(parent) {
		t.Fatal("hidden modal child blocked parent window")
	}

	// Visible modal child blocks parent (and chrome) without blocking child or unrelated window.
	child.visible = true
	if !b.modalBlocksWindow(parent) || b.canDeliverInput(parent) {
		t.Fatal("visible modal child failed to block parent window")
	}
	if !b.modalBlocksChrome(&windowButtonsOverlay{w: parent}) || !b.modalBlocksChrome(&csdTitleBar{w: parent}) {
		t.Fatal("visible modal child failed to block parent chrome")
	}
	if b.modalBlocksWindow(child) || !b.canDeliverInput(child) {
		t.Fatal("modal child blocked itself")
	}
	if b.modalBlocksWindow(other) || !b.canDeliverInput(other) {
		t.Fatal("modal child blocked unrelated top-level window")
	}

	// Visible nested modal grandchild blocks both child and grandparent parent.
	grandchild.visible = true
	if !b.modalBlocksWindow(child) || !b.modalBlocksWindow(parent) {
		t.Fatal("nested modal grandchild failed to block ancestor chain")
	}

	// Closing child and grandchild restores parent input.
	grandchild.closed = true
	child.closed = true
	if b.modalBlocksWindow(parent) || !b.canDeliverInput(parent) {
		t.Fatal("closing modal child failed to unblock parent")
	}

	// Cyclic parent pointers must terminate cleanly without hanging.
	cycA := &window{h: &testWindowHandler{}, visible: true}
	cycB := &window{h: &testWindowHandler{}, visible: true, opts: &driver.WindowOptions{Modal: true, Parent: cycA}}
	cycA.opts = &driver.WindowOptions{Modal: true, Parent: cycB}
	b.windows[5] = cycA
	b.windows[6] = cycB
	if b.modalBlocksWindow(other) {
		t.Fatal("cyclic modal pair unexpectedly blocked unrelated window")
	}
}
