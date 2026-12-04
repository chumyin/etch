//go:build darwin && !ios

package darwin

import (
	"testing"

	"github.com/ekesti/etch/internal/os/driver"
)

// TestOcclusionChange tells a popover flyout's surface shown and hidden once
// for each change, though its window's occlusion, popoverDidShow: and
// forgetting its window may each tell the same, over repeated shows (#2053).
func TestOcclusionChange(t *testing.T) {
	var shown bool
	for i, c := range []struct {
		visible bool
		want    driver.SurfaceEventKind
		ok      bool
	}{
		{false, 0, false},                   // made hidden: nothing to tell
		{true, driver.SurfaceShown, true},   // the window's occlusion as it shows
		{true, 0, false},                    // popoverDidShow:
		{false, driver.SurfaceHidden, true}, // the window's occlusion as it hides
		{false, 0, false},                   // popoverDidClose: forgets the window
		{true, driver.SurfaceShown, true},   // popoverDidShow:, the occlusion not told
		{true, 0, false},                    // the window's occlusion after it
		{false, driver.SurfaceHidden, true}, // popoverDidClose: forgets the window
	} {
		kind, ok := occlusionChange(&shown, c.visible)
		if kind != c.want || ok != c.ok || shown != c.visible {
			t.Errorf("%d: visible %v: %v %v, shown %v; want %v %v", i, c.visible, kind, ok, shown, c.want, c.ok)
		}
	}
}
