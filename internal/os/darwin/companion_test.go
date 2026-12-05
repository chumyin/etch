//go:build darwin && !ios

package darwin

import (
	"testing"

	"github.com/ekesti/etch/internal/os/driver"
)

func TestAttachedPanelEligibilityAndStyleMask(t *testing.T) {
	parent := &window{opts: &driver.WindowOptions{Title: "Parent"}}
	closedParent := &window{opts: &driver.WindowOptions{Title: "Closed"}, closed: true}

	if (*window)(nil).isAttachedPanel() {
		t.Fatal("nil window must not report isAttachedPanel")
	}
	if (&window{opts: &driver.WindowOptions{Panel: true, AttachedPanel: true}, parent: closedParent}).isAttachedPanel() {
		t.Fatal("panel with closed parent must not report isAttachedPanel")
	}
	if (&window{opts: &driver.WindowOptions{Panel: true, AttachedPanel: false}, parent: parent}).isAttachedPanel() {
		t.Fatal("floating panel without AttachedPanel must not report isAttachedPanel")
	}
	if (&window{opts: &driver.WindowOptions{Panel: true, AttachedPanel: true}, parent: parent, closed: true}).isAttachedPanel() {
		t.Fatal("closed panel must not report isAttachedPanel")
	}

	panel := &window{
		opts: &driver.WindowOptions{
			Panel:         true,
			AttachedPanel: true,
			Frameless:     true,
			Resizable:     true,
			Parent:        parent,
		},
		parent: parent,
	}
	if !panel.isAttachedPanel() {
		t.Fatal("valid attached panel must report isAttachedPanel")
	}
	if !panel.shouldAttach() {
		t.Fatal("attached panel must be eligible to attach outside parent full screen")
	}

	panel.attached = true
	if panel.shouldAttach() {
		t.Fatal("already-attached panel must not re-attach")
	}

	ordinaryChild := &window{
		opts:   &driver.WindowOptions{Parent: parent},
		parent: parent,
	}
	if ordinaryChild.shouldAttach() {
		t.Fatal("ordinary child window must not attach outside full screen")
	}
	parent.childrenAttached = true
	if !ordinaryChild.shouldAttach() {
		t.Fatal("ordinary child window must attach when parent enters full screen")
	}

	gotMask := windowStyleMask(panel.opts)
	wantMask := uint(styleNonactivatingPanel | styleTitled | styleFullSizeContentView | styleResizable)
	if gotMask != wantMask {
		t.Fatalf("windowStyleMask = %#x, want %#x", gotMask, wantMask)
	}
	if gotMask&(styleClosable|styleMiniaturizable) != 0 {
		t.Fatalf("frameless non-closable attached panel must not include closable/miniaturizable bits: %#x", gotMask)
	}
}
