//go:build darwin && !ios

package darwin

import (
	"testing"

	"github.com/ekesti/etch/internal/os/driver"
)

type stubTextClient struct {
	sel      driver.TextSelection
	inserted []string
}

func (c *stubTextClient) TextForRange(r driver.TextRange) (string, driver.TextRange) {
	return "", r
}
func (c *stubTextClient) Selection() driver.TextSelection       { return c.sel }
func (c *stubTextClient) MarkedRange() (driver.TextRange, bool) { return driver.TextRange{}, false }
func (c *stubTextClient) ReplaceText(_ *driver.TextRange, s string) {
	c.inserted = append(c.inserted, s)
}
func (c *stubTextClient) SetMarkedText(_ *driver.TextRange, _ string, _ driver.TextRange) {
}
func (c *stubTextClient) UnmarkText() {}
func (c *stubTextClient) BoundsForRange(r driver.TextRange) (driver.RectF, driver.TextRange, bool) {
	return driver.RectF{X: 10, Y: 20, W: 1, H: 16}, r, true
}
func (c *stubTextClient) IndexForPoint(_, _ float64) (int, bool) { return 0, false }

func TestSurfaceInsertTextWhileBlurred(t *testing.T) {
	client := &stubTextClient{sel: driver.TextSelection{Range: driver.TextRange{Start: 3, End: 5}}}
	s := &surface{
		blurred: driver.TextInputState{Active: true, Client: client},
	}

	if got := s.selectedRange(); got != (nsRange{Location: 3, Length: 2}) {
		t.Fatalf("selectedRange while blurred = %+v, want {3 2}", got)
	}

	s.insertText("😀", nsRange{Location: nsNotFound})
	if len(client.inserted) != 1 || client.inserted[0] != "😀" {
		t.Fatalf("insertText while blurred delivered %q, want [😀]", client.inserted)
	}

	// Clearing blurred (e.g. on resignFirstResponder) disables fallback.
	s.blurred = driver.TextInputState{}
	if got := s.selectedRange(); got.Location != nsNotFound {
		t.Fatalf("selectedRange after clearing blurred = %+v, want nsNotFound", got)
	}
}
