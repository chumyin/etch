//go:build windows && (amd64 || arm64)

package windows

import (
	"testing"

	"github.com/ekesti/etch/internal/os/driver"
)

// sentEvents records the events a surface sends its window's handler.
type sentEvents struct {
	driver.WindowHandler
	events []driver.SurfaceEvent
}

func (s *sentEvents) SurfaceEvent(ev driver.SurfaceEvent) driver.EventOutcome {
	s.events = append(s.events, ev)
	return driver.OutcomeHandled
}

// An element only unavailable (aria-disabled) is not enabled but keeps
// the keyboard focus, which assistive technology moves to it, as
// Chromium's, while it presses neither it nor one disabled.
func TestUIAUnavailable(t *testing.T) {
	tree := newTestTree(t, false)
	sent := &sentEvents{}
	tree.s = &surface{w: &window{h: sent}}
	tree.update(&driver.AccessTree{Nodes: []driver.AccessNode{
		{ID: 1, Parent: -1, Role: driver.RoleGroup, Label: "Form"},
		{ID: 2, Parent: 0, Role: driver.RoleButton, Label: "Delete project",
			States: driver.AccessDisabled | driver.AccessFocusable, Actions: driver.ActionFocus},
		{ID: 3, Parent: 0, Role: driver.RoleButton, Label: "Close", States: driver.AccessDisabled},
	}})
	del, closeButton := tree.nodes[2], tree.nodes[3]
	for _, c := range []struct {
		e                  *uiaElement
		enabled, focusable bool
	}{{del, false, true}, {closeButton, false, false}} {
		var enabled, focusable variant
		c.e.property(uiaIsEnabledProperty, &enabled)
		c.e.property(uiaIsFocusableProperty, &focusable)
		if enabled != boolVariant(c.enabled) || focusable != boolVariant(c.focusable) {
			t.Errorf("%s: IsEnabled %+v, IsKeyboardFocusable %+v", c.e.n.Label, enabled, focusable)
		}
	}
	if hr := del.act(driver.AccessPress, ""); hr != uiaElementNotEnabled {
		t.Errorf("pressing Delete project: %#x", hr)
	}
	if hr := closeButton.act(driver.AccessFocus, ""); hr != uiaElementNotEnabled {
		t.Errorf("focusing Close: %#x", hr)
	}
	if hr := del.act(driver.AccessFocus, ""); hr != sOK {
		t.Errorf("focusing Delete project: %#x", hr)
	}
	if len(sent.events) != 1 || sent.events[0].Action != driver.AccessFocus || sent.events[0].ID != 2 {
		t.Errorf("events sent: %+v", sent.events)
	}
}
