package ui

import (
	"testing"
	"time"

	"github.com/ekesti/etch/gfx/geom"
	"github.com/ekesti/etch/gfx/paint"
)

func TestDrawSiblingPaintOrderPreserved(t *testing.T) {
	frac := NewState(float32(0.5))
	tv, err := NewTestView(func(c *Ctx) {
		f := frac.Get(c)
		Box(c.KeyStr("root")).Size(Px(200), Px(40)).Bg(Hex(0xFFFFFF)).Body(func() {
			// Preceding sibling with .Bg + .Draw (like a slider track fill)
			Box(c.KeyStr("track")).Size(Fill, Px(6)).Pos(0, 17).Bg(Hex(0xE2E8F0)).Radius(3).
				Draw(func(p *paint.Painter, b geom.RectF) {
					p.FillRoundedRect(geom.RectF{X: 0, Y: 0, W: b.W * float64(f), H: b.H}, 3, paint.Hex(0x2563EB))
				})
			// Trailing overlapping sibling with .Bg + .Border (like a slider thumb)
			Box(c.KeyStr("thumb")).Size(Px(16), Px(16)).Pos(f*184, 12).Bg(Hex(0xFFFFFF)).Radius(8).
				Border(Border{Width: 2, Color: Hex(0x2563EB)})
		})
	}, TestViewOptions{Width: 200, Height: 40, Scale: 1, Backend: "software"})
	if err != nil {
		t.Fatalf("NewTestView: %v", err)
	}
	defer tv.Close()

	checkWhite := func(step string, x, y int) {
		t.Helper()
		w, _, pix := tv.Readback()
		off := (y*w + x) * 4
		got := [4]uint8{pix[off], pix[off+1], pix[off+2], pix[off+3]}
		if got != ([4]uint8{255, 255, 255, 255}) {
			t.Fatalf("%s: trailing sibling center (%d,%d) overwritten by preceding .Draw: got %v, want white [255 255 255 255]", step, x, y, got)
		}
	}

	tv.StepFrame(0)
	checkWhite("frame1", 97, 20)

	seqBefore := tv.View.surf.Scene().Slab().AllocSeq()
	frac.Set(0.7)
	tv.StepFrame(16 * time.Millisecond)
	checkWhite("frame2", 136, 20)
	if tv.View.paintOrderDirty {
		t.Fatal("steady Draw update left paintOrderDirty=true")
	}
	if gotSeq := tv.View.surf.Scene().Slab().AllocSeq(); gotSeq != seqBefore {
		t.Fatalf("steady Draw update bumped Slab AllocSeq (%d -> %d); must stay O(1) without full-tree paint-order sync", seqBefore, gotSeq)
	}
}

func TestDrawLayerMigrationPreservesSiblingPaintOrder(t *testing.T) {
	hasZChild := NewState(true)
	tv, err := NewTestView(func(c *Ctx) {
		zChild := hasZChild.Get(c)
		Box(c.KeyStr("root")).Size(Px(200), Px(40)).Bg(Hex(0xFFFFFF)).Body(func() {
			Box(c.KeyStr("track")).Size(Fill, Px(10)).Pos(0, 15).Bg(Hex(0xE2E8F0)).
				Draw(func(p *paint.Painter, b geom.RectF) {
					p.FillRect(geom.RectF{X: 0, Y: 0, W: b.W, H: b.H}, paint.Hex(0x2563EB))
				}).
				Body(func() {
					if zChild {
						Box(c.KeyStr("badge")).Size(Px(4), Px(4)).ZOrder(5).Bg(Hex(0x10B981))
					}
				})
			Box(c.KeyStr("thumb")).Size(Px(16), Px(16)).Pos(90, 12).Bg(Hex(0xFFFFFF))
		})
	}, TestViewOptions{Width: 200, Height: 40, Scale: 1, Backend: "software"})
	if err != nil {
		t.Fatalf("NewTestView: %v", err)
	}
	defer tv.Close()

	tv.StepFrame(0)
	// Transition track from layered (due to ZOrder(5) child) back to unlayered on root layer.
	hasZChild.Set(false)
	tv.StepFrame(16 * time.Millisecond)

	w, _, pix := tv.Readback()
	off := (20*w + 98) * 4
	got := [4]uint8{pix[off], pix[off+1], pix[off+2], pix[off+3]}
	if got != ([4]uint8{255, 255, 255, 255}) {
		t.Fatalf("after layer->unlayered Draw migration, trailing sibling center (98,20) overwritten: got %v, want white", got)
	}
}
