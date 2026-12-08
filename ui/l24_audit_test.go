package ui

import (
	"github.com/ekesti/etch/sys/input"
	"sync/atomic"
	"testing"
	"time"
)


func TestUnlayeredContainerDynamicBgAndSiblingReorderPaintOrder(t *testing.T) {
	t.Parallel()
	active := NewState(false)
	flipped := NewState(false)

	tv, err := NewTestView(func(c *Ctx) {
		Col(c).Size(Px(200), Px(160)).Bg(Hex(0x0F172A)).Body(func() {
			// Unlayered container initially has no background chunk (transparent), while its
			// child allocates a chunk on Frame 0. When active flips true, the container allocates
			// an opaque blue background chunk and inserts a leading indicator; the reused child
			// must still paint ABOVE the newly allocated background.
			rowBg := RGBA(0, 0, 0, 0)
			if active.Get(c) {
				rowBg = Hex(0x2563EB)
			}
			Row(c).Size(Px(160), Px(40)).Bg(rowBg).Pad(Edge{Left: 8, Top: 8}).Gap(8).Body(func() {
				if active.Get(c) {
					Key(c, "ind", func() {
						Box(c).Size(Px(6), Px(20)).Bg(Hex(0x38BDF8))
					})
				}
				Box(c).Size(Px(60), Px(20)).Bg(Hex(0x22C55E))
			})

			// Overlapping unlayered siblings that reorder without reallocating chunks.
			Box(c).Size(Px(80), Px(60)).Body(func() {
				if !flipped.Get(c) {
					Key(c, "red", func() {
						Box(c).Size(Px(40), Px(40)).Pos(0, 0).Bg(Hex(0xFF0000))
					})
					Key(c, "yellow", func() {
						Box(c).Size(Px(40), Px(40)).Pos(10, 10).Bg(Hex(0xFFFF00))
					})
				} else {
					Key(c, "yellow", func() {
						Box(c).Size(Px(40), Px(40)).Pos(10, 10).Bg(Hex(0xFFFF00))
					})
					Key(c, "red", func() {
						Box(c).Size(Px(40), Px(40)).Pos(0, 0).Bg(Hex(0xFF0000))
					})
				}
			})
		})
	}, TestViewOptions{Width: 200, Height: 160, Scale: 1, Backend: "software"})
	if err != nil {
		t.Fatalf("NewTestView: %v", err)
	}
	defer tv.Close()

	pxAt := func(x, y int) [4]uint8 {
		w, _, pix := tv.Readback()
		off := (y*w + x) * 4
		return [4]uint8{pix[off], pix[off+1], pix[off+2], pix[off+3]}
	}

	tv.StepFrame(0)
	// Before active: label sits at (8..68, 8..28) in green, overlap at (20, 60) is yellow on top.
	if c := pxAt(20, 18); c != [4]uint8{0x22, 0xC5, 0x5E, 0xFF} {
		t.Fatalf("initial label pixel = %v, want green", c)
	}
	if c := pxAt(20, 60); c != [4]uint8{0xFF, 0xFF, 0x00, 0xFF} {
		t.Fatalf("initial overlap pixel = %v, want yellow on top", c)
	}

	// Activate container background + insert leading indicator:
	// nav bg at (120, 18) is blue, indicator at (10, 18) is cyan, reused label at (30, 18) must stay green!
	active.Set(true)
	tv.StepFrame(16 * time.Millisecond)
	if c := pxAt(120, 18); c != [4]uint8{0x25, 0x63, 0xEB, 0xFF} {
		t.Fatalf("active nav bg pixel = %v, want blue [37 99 235 255]", c)
	}
	if c := pxAt(10, 18); c != [4]uint8{0x38, 0xBD, 0xF8, 0xFF} {
		t.Fatalf("active indicator pixel = %v, want cyan [56 189 248 255]", c)
	}
	if c := pxAt(30, 18); c != [4]uint8{0x22, 0xC5, 0x5E, 0xFF} {
		t.Fatalf("reused label pixel after container gained Bg = %v, want green (covered by parent Bg!)", c)
	}

	// Reorder overlapping siblings: red moves after yellow, so overlap pixel (20, 60) must become red.
	flipped.Set(true)
	tv.StepFrame(16 * time.Millisecond)
	if c := pxAt(20, 60); c != [4]uint8{0xFF, 0x00, 0x00, 0xFF} {
		t.Fatalf("reordered overlap pixel = %v, want red on top", c)
	}
}

func TestRecycledLayerIDAndReorderedLayeredSiblingsPaintOrder(t *testing.T) {
	t.Parallel()
	tab := NewState(0)
	flipped := NewState(false)
	var scrollSt ScrollState

	tv, err := NewTestView(func(c *Ctx) {
		Box(c).Size(Px(160), Px(120)).Bg(Hex(0x0A0F1C)).Body(func() {
			if tab.Get(c) == 0 {
				Key(c, "tab0", func() {
					// Scroll container allocates parent layer (1) + content layer (2);
					// unmounting frees child (2) before parent (1) so recycled IDs come out [2, 1].
					Col(c).Size(Px(160), Px(120)).Clip(ClipRect).
						Scroll(ScrollOpts{State: &scrollSt, Axes: ScrollVertical}).
						Body(func() {
							Box(c).Size(Px(100), Px(200)).Bg(Hex(0x111827))
						})
				})
			} else {
				Key(c, "tab1", func() {
					ZStack(c).Size(Px(160), Px(120)).Body(func() {
						if !flipped.Get(c) {
							Key(c, "desk", func() {
								Box(c).Size(Px(160), Px(120)).Opacity(0.5).Isolate(BlendNormal).
									Bg(Hex(0xFF0000))
							})
							Key(c, "activePage", func() {
								Box(c).Size(Px(80), Px(80)).Pos(40, 20).
									Clip(ClipRounded).Radius(8).Bg(Hex(0x1B263B))
							})
						} else {
							Key(c, "activePage", func() {
								Box(c).Size(Px(80), Px(80)).Pos(40, 20).
									Clip(ClipRounded).Radius(8).Bg(Hex(0x1B263B))
							})
							Key(c, "desk", func() {
								Box(c).Size(Px(160), Px(120)).Opacity(0.5).Isolate(BlendNormal).
									Bg(Hex(0xFF0000))
							})
						}
					})
				})
			}
		})
	}, TestViewOptions{Width: 160, Height: 120, Scale: 1, Backend: "software"})
	if err != nil {
		t.Fatalf("NewTestView: %v", err)
	}
	defer tv.Close()

	pxAt := func(x, y int) [4]uint8 {
		w, _, pix := tv.Readback()
		off := (y*w + x) * 4
		return [4]uint8{pix[off], pix[off+1], pix[off+2], pix[off+3]}
	}

	tv.StepFrame(0)
	// Switch from scroll tab to ZStack: desk gets recycled LayerID 2, activePage gets LayerID 1.
	// activePage (declared second) must stay solidly on top of desk (no red bleed-through).
	tab.Set(1)
	tv.StepFrame(16 * time.Millisecond)
	if c := pxAt(80, 60); c != [4]uint8{0x1B, 0x26, 0x3B, 0xFF} {
		t.Fatalf("activePage center pixel = %v, want opaque [27 38 59 255] (recycled LayerID inverted paint order!)", c)
	}

	// Reordering desk after activePage must composite translucent red desk on top of activePage.
	flipped.Set(true)
	tv.StepFrame(16 * time.Millisecond)
	if c := pxAt(80, 60); c[0] < 120 {
		t.Fatalf("after moving red desk above activePage, pixel = %v, want red blend > 120", c)
	}
}
