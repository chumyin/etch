package ui

import (
	"testing"
	"time"

	"ekesti.dev/etch/internal/gpu/software"
	"ekesti.dev/etch/internal/rt"
)

// TestHandleBodyReentrantAppendsAndReusesPositionally verifies that calling
// h.Body(...) while already inside h's own Body appends children into the open
// build frame (keeping the earlier-declared children) and that the composed
// children are reused positionally on the next rebuild.
func TestHandleBodyReentrantAppendsAndReusesPositionally(t *testing.T) {
	var rootID NodeID
	app := func(c *Ctx) {
		Col(c).Size(Fill, Fill).Body(func() {
			root := Box(c).Size(Px(200), Px(200))
			rootID = root.id
			root.Body(func() {
				Box(c).Size(Px(10), Px(10)) // internal part (e.g. Track)
				Box(c).Size(Px(20), Px(20)) // internal part (e.g. Thumb)
				root.Body(func() {          // caller customization via parts.Root.Body
					Box(c).Size(Px(30), Px(30))
				})
			})
		})
	}
	surf := rt.NewSurface(&software.Renderer{}, 400, 400, 1)
	v := newView(surf, app, RootOpts{DisableTasks: true})
	defer v.Detach()
	v.stepFrame(8*time.Millisecond, 8*time.Millisecond)

	children := func() []NodeID {
		var ids []NodeID
		for ch := v.hdr(rootID).FirstChild; ch != 0; ch = v.hdr(ch).NextSibling {
			ids = append(ids, ch)
		}
		return ids
	}
	first := children()
	if len(first) != 3 {
		t.Fatalf("root children = %d, want 3 (2 internal + 1 appended)", len(first))
	}
	wantW := []float32{10, 20, 30}
	for i, id := range first {
		if got := v.box(id).Rect[2]; got != wantW[i] {
			t.Fatalf("child %d width = %v, want %v", i, got, wantW[i])
		}
	}

	v.rebuildFrame()
	v.stepFrame(8*time.Millisecond, 8*time.Millisecond)
	second := children()
	if len(second) != 3 {
		t.Fatalf("after rebuild root children = %d, want 3", len(second))
	}
	for i := range first {
		if first[i] != second[i] {
			t.Fatalf("child %d not reused positionally: %d -> %d", i, first[i], second[i])
		}
	}
}
