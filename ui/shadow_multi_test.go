package ui

import (
	"image"
	"testing"
	"time"

	"github.com/ekesti/etch/gfx/scene"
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
			Box(c.KeyStr("unclipped")).Pos(20, 20).Size(Px(40), Px(40)).
				Bg(Hex(0x111827)).
				Radius(6).
				CornerStyle(CornerContinuous).
				Shadows(sGlow, sRing, sInset)

			// Clipped multi-shadow: hosts outer shadows on unclipped outer chunk via syncClippedOuterShadow,
			// while keeping inset shadow inside clipped layer.
			Box(c.KeyStr("clipped")).Pos(90, 20).Size(Px(40), Px(40)).
				Bg(Hex(0x111827)).
				Radius(6).
				CornerStyle(CornerContinuous).
				Clip(ClipRounded).
				Shadows(sGlow, sRing, sInset).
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

	// Verify PrimFlagSquircle is propagated to Shadow primitives for CornerContinuous.
	plan := tv.View.surf.Scene().Compile(image.Rect(0, 0, 160, 90), 1, 0)
	shadowPrims := 0
	squircleShadows := 0
	for _, bch := range plan.Batches {
		start := int(bch.Range.Start)
		end := start + int(bch.Range.Count)
		if end > len(plan.Primitives) {
			continue
		}
		for _, p := range plan.Primitives[start:end] {
			if p.Kind == scene.PrimShadow {
				shadowPrims++
				if p.Flags&scene.PrimFlagSquircle != 0 {
					squircleShadows++
				}
			}
		}
	}
	if shadowPrims != 6 || squircleShadows != 6 {
		t.Fatalf("expected 6 squircle PrimShadow primitives (3 unclipped + 3 clipped), got total=%d squircle=%d", shadowPrims, squircleShadows)
	}
}

func TestMultiShadowGrowthShrinkChurnZeroLeak(t *testing.T) {
	t.Parallel()

	mode := NewState(3)
	tv, err := NewTestView(func(c *Ctx) {
		m := mode.Get(c)
		bx := Box(c.KeyStr("target")).Size(Px(40), Px(40)).Bg(Hex(0x1e293b))
		switch m {
		case 3:
			bx.Shadows(
				Shadow{Blur: 8, OffsetY: 4, Color: HexA(0x00000044)},
				Shadow{Spread: 1, Color: Hex(0x38bdf8)},
				Shadow{Inset: true, Spread: 1, Color: HexA(0xffffff33)},
			)
		case 1:
			bx.Shadow(Shadow{Blur: 4, Color: HexA(0x00000066)})
		case 0:
			// Zero shadows this build.
		case 2:
			bx.Shadows(
				Shadow{Blur: 6, Color: HexA(0x00000055)},
				Shadow{Spread: 2, Color: Hex(0x22c55e)},
			)
		}
	}, TestViewOptions{Width: 120, Height: 120, Scale: 1, Backend: "software"})
	if err != nil {
		t.Fatalf("NewTestView: %v", err)
	}
	defer tv.Close()

	tv.StepFrame(0)
	if len(tv.View.coldShadows) < 4 {
		t.Fatalf("expected at least 3 live shadow slots + 0 sentinel, got len=%d", len(tv.View.coldShadows))
	}

	// Cycle 3 -> 1 -> 0 -> 2 repeatedly and verify free + live slots never leak.
	seq := []int{1, 0, 2, 3, 1, 0, 2, 3}
	for range 25 {
		for _, m := range seq {
			mode.Set(m)
			tv.StepFrame(16 * time.Millisecond)
		}
	}
	mode.Set(0)
	tv.StepFrame(16 * time.Millisecond)

	liveSlots := len(tv.View.coldShadows) - 1 - len(tv.View.freeShadows)
	if len(tv.View.coldShadows) > 8 || liveSlots > 1 {
		t.Fatalf("shadow slot leak detected after churn: capLen=%d free=%d live=%d", len(tv.View.coldShadows), len(tv.View.freeShadows), liveSlots)
	}
	liveColorBinds := len(tv.View.colorBinds) - 1 - len(tv.View.freeColorBinds)
	if liveColorBinds != 0 {
		t.Fatalf("colorBind leak detected after shadows cleared: live=%d", liveColorBinds)
	}
}

func TestStyleShadowsCornerCursorZOrderAndMerge(t *testing.T) {
	t.Parallel()

	base := Style{}.
		Size(Px(32), Px(32)).
		Radius(8).
		CornerStyle(CornerContinuous).
		Shadows(
			Shadow{Spread: 2, Color: Hex(0xf43f5e)},
			Shadow{Inset: true, Blur: 3, Color: HexA(0x00000088)},
		).
		Cursor(input.CursorPointer).
		ZOrder(7)
	over := Style{}.ZOrder(12)
	merged := base.Merge(over)

	tv, err := NewTestView(func(c *Ctx) {
		Box(c).Fill().Body(func() {
			Box(c.KeyStr("styled")).Pos(10, 10).Apply(merged).Bg(Hex(0x0f172a))
		})
	}, TestViewOptions{Width: 100, Height: 100, Scale: 1, Backend: "software"})
	if err != nil {
		t.Fatalf("NewTestView: %v", err)
	}
	defer tv.Close()

	tv.StepFrame(0)

	var targetID NodeID
	for i := 1; i < len(tv.View.nodes); i++ {
		if tv.View.nodes[i].zOrder == 12 {
			targetID = NodeID(i)
			break
		}
	}
	if targetID == 0 {
		t.Fatal("expected Style.Merge(ZOrder(12)) to apply zOrder=12")
	}
	n := &tv.View.nodes[targetID]
	if n.coldPaint == 0 || tv.View.coldPaints[n.coldPaint].cornerStyle() != CornerContinuous {
		t.Fatal("expected merged Style CornerStyle(CornerContinuous) to apply")
	}
	if in := tv.View.nodeInteractIf(targetID); in == nil || in.cursor != input.CursorPointer {
		t.Fatal("expected Style.Cursor(CursorPointer) to apply")
	}
	count := 0
	for idx := tv.View.coldPaints[n.coldPaint].shadowIdx; idx != 0; idx = tv.View.coldShadows[idx].next {
		if tv.View.coldShadows[idx].shadow.active() {
			count++
		}
	}
	if count != 2 {
		t.Fatalf("expected 2 stacked shadows from merged Style.Shadows, got %d", count)
	}
}

func BenchmarkHandleMultiShadowSteady(b *testing.B) {
	tick := NewState(0)
	s1 := Shadow{Blur: 12, OffsetY: 4, Color: HexA(0x00000044)}
	s2 := Shadow{Spread: 1, Color: HexA(0x38bdf8aa)}
	s3 := Shadow{Inset: true, Blur: 2, OffsetY: 1, Color: HexA(0xffffff33)}

	tv, err := NewTestView(func(c *Ctx) {
		_ = tick.Get(c)
		Box(c.KeyStr("card")).Pos(20, 20).Size(Px(160), Px(90)).
			Bg(Hex(0x111827)).
			Radius(14).
			CornerStyle(CornerContinuous).
			Shadows(s1, s2, s3)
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
