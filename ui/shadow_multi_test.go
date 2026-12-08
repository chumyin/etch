package ui

import (
	"image"
	"testing"
	"time"

	"github.com/ekesti/etch/sys/input"
)

func TestMultiShadowOrderAndClippedParity(t *testing.T) {
	t.Parallel()

	sRing := Shadow{Spread: 2, Color: Hex(0xef4444)}
	sGlow := Shadow{Blur: 10, Spread: 2, Color: HexA(0x38bdf8cc)}
	sInset := Shadow{Inset: true, Spread: 2, Color: Hex(0x22c55e)}

	tv, err := NewTestView(func(c *Ctx) {
		Box(c).Fill().Bg(Hex(0x000000)).Body(func() {
			// Unclipped multi-shadow: outer zero-blur red ring + outer blue glow + inset green ring.
			Box(c).Pos(20, 20).Size(Px(40), Px(40)).
				Bg(Hex(0x111827)).
				Radius(6).
				CornerStyle(CornerContinuous).
				Shadow(sGlow, sRing, sInset)

			// Clipped multi-shadow: hosts outer shadows on unclipped outer chunk via syncClippedOuterShadow,
			// while keeping inset shadow inside clipped layer.
			Box(c).Pos(90, 20).Size(Px(40), Px(40)).
				Bg(Hex(0x111827)).
				Radius(6).
				CornerStyle(CornerContinuous).
				Clip(ClipRounded).
				Shadow(sGlow, sRing, sInset).
				Body(func() {
					Box(c).Size(Px(60), Px(10)).Bg(Hex(0xffffff))
				})
		})
	}, TestViewOptions{Width: 160, Height: 90, Scale: 1, Backend: "software"})
	if err != nil {
		t.Fatalf("NewTestView: %v", err)
	}
	defer tv.Close()

	tv.StepFrame(0)

	w, _, pix := tv.Readback()
	px := func(x, y int) (r, g, b, a uint8) {
		i := (y*w + x) * 4
		return pix[i], pix[i+1], pix[i+2], pix[i+3]
	}

	// Zero-blur spread ring (Spread=2) right outside the box at x=19, y=40 (1px outside x=20..60).
	r, _, b, _ := px(19, 40)
	if r < 200 || b > 80 {
		t.Fatalf("expected unclipped zero-blur red ring on top of blue glow at (19,40), got rgba=(%d,%d,%d)", r, 0, b)
	}
	// Clipped node outer zero-blur ring at x=89, y=40 (1px outside x=90..130).
	r2, _, b2, _ := px(89, 40)
	if r2 < 200 || b2 > 80 {
		t.Fatalf("expected clipped zero-blur red ring on top of blue glow at (89,40), got r=%d b=%d", r2, b2)
	}
	// Zero-blur inset ring (Spread=2, Inset=true) 1px inside bottom edge (x=40, y=58) and (x=110, y=58).
	_, gIn, _, _ := px(40, 58)
	_, gIn2, _, _ := px(110, 58)
	if gIn < 150 || gIn2 < 150 {
		t.Fatalf("expected green inset ring at (40,58) and (110,58), got g=%d g2=%d", gIn, gIn2)
	}

}


func BenchmarkHandleMultiShadowSteady(b *testing.B) {
	tick := NewState(0)
	s1 := Shadow{Blur: 12, OffsetY: 4, Color: HexA(0x00000044)}
	s2 := Shadow{Spread: 1, Color: HexA(0x38bdf8aa)}
	s3 := Shadow{Inset: true, Blur: 2, OffsetY: 1, Color: HexA(0xffffff33)}

	tv, err := NewTestView(func(c *Ctx) {
		_ = tick.Get(c)
		Box(c).Pos(20, 20).Size(Px(160), Px(90)).
			Bg(Hex(0x111827)).
			Radius(14).
			CornerStyle(CornerContinuous).
			Shadow(s1, s2, s3)
	}, TestViewOptions{Width: 220, Height: 150, Scale: 1, Backend: "software"})
	if err != nil {
		b.Fatalf("NewTestView: %v", err)
	}
	defer tv.Close()

	tv.StepFrame(0)
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		tick.Touch()
		tv.StepFrame(16 * time.Millisecond)
	}
}
