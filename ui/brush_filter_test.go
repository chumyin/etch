package ui

import (
	"math"
	"testing"
	"time"

	"github.com/ekesti/etch/gfx/scene"
)

func liveBrushes(bt *scene.BrushTable) int {
	n := 0
	for i := 1; i < len(bt.Entries()); i++ {
		if _, ok := bt.Get(scene.BrushID(i)); ok {
			n++
		}
	}
	return n
}

func TestBrushLinearRadialConicAndBorderPosition(t *testing.T) {
	t.Parallel()

	tv, err := NewTestView(func(c *Ctx) {
		Box(c).Fill().Bg(Hex(0x000000)).Body(func() {
			// 2-stop left->right linear gradient fill.
			Box(c.KeyStr("lin2")).Pos(10, 10).Size(Px(80), Px(30)).
				BgBrush(LinearGradient(90, ColorStop(0, Hex(0xff0000)), ColorStop(1, Hex(0x0000ff))))

			// 3-stop multi-stop left->right linear gradient fill.
			Box(c.KeyStr("lin3")).Pos(10, 50).Size(Px(80), Px(30)).
				BgBrush(LinearGradient(90,
					ColorStop(0, Hex(0xff0000)),
					ColorStop(0.5, Hex(0x00ff00)),
					ColorStop(1, Hex(0x0000ff)),
				))

			// Radial gradient center->edge.
			Box(c.KeyStr("rad")).Pos(110, 10).Size(Px(40), Px(40)).
				BgBrush(RadialGradient(0.5, 0.5, 0, 0.5, ColorStop(0, Hex(0xffffff)), ColorStop(1, Hex(0x000000))))

			// Conic gradient.
			Box(c.KeyStr("con")).Pos(160, 10).Size(Px(40), Px(40)).
				BgBrush(ConicGradient(0.5, 0.5, 0, math.Pi*2, ColorStop(0, Hex(0xff0000)), ColorStop(1, Hex(0x00ff00))))

			// BorderPosition BorderOutside with gradient border: stroke stays outside [110..150, 60..90].
			Box(c.KeyStr("bpos")).Pos(110, 60).Size(Px(40), Px(30)).
				Bg(Hex(0x111111)).
				Border(Border{
					Width:    4,
					Position: BorderOutside,
					Brush:    LinearGradient(90, ColorStop(0, Hex(0x22c55e)), ColorStop(1, Hex(0x38bdf8))),
				})
		})
	}, TestViewOptions{Width: 220, Height: 110, Scale: 1, Backend: "software"})
	if err != nil {
		t.Fatalf("NewTestView: %v", err)
	}
	defer tv.Close()

	tv.StepFrame(0)
	w, _, pix := tv.Readback()
	px := func(x, y int) (r, g, b uint8) {
		i := (y*w + x) * 4
		return pix[i], pix[i+1], pix[i+2]
	}

	// 2-stop linear gradient: left is red, right is blue.
	rL, _, bL := px(12, 25)
	rR, _, bR := px(88, 25)
	if rL < 200 || bL > 50 || bR < 200 || rR > 50 {
		t.Fatalf("lin2 gradient mismatch: left=(%d,?,%d) right=(%d,?,%d)", rL, bL, rR, bR)
	}

	// 3-stop linear gradient: center is green.
	rM, gM, bM := px(50, 65)
	if gM < 200 || rM > 60 || bM > 60 {
		t.Fatalf("lin3 midpoint expected green, got (%d,%d,%d)", rM, gM, bM)
	}

	// Radial gradient: center bright white, outer edge dark.
	rrC, _, _ := px(130, 30)
	rrE, _, _ := px(110, 10)
	if rrC < 220 || rrE > 40 {
		t.Fatalf("radial gradient expected bright center / dark corner, got center=%d corner=%d", rrC, rrE)
	}

	// Conic gradient: distinct color quadrants around center (180, 30).
	cr1, cg1, _ := px(195, 30)
	cr2, cg2, _ := px(180, 45)
	if cr1 == cr2 && cg1 == cg2 {
		t.Fatalf("conic gradient did not vary across angles: q1=(%d,%d) q2=(%d,%d)", cr1, cg1, cr2, cg2)
	}

	// BorderOutside: (108, 75) 2px outside left box edge is bordered green; interior (111, 75) stays fill #111111.
	brOut, bgOut, _ := px(108, 75)
	brIn, bgIn, bbIn := px(111, 75)
	if bgOut < 150 || brOut > 80 {
		t.Fatalf("expected BorderOutside green stroke at (108,75), got (%d,%d)", brOut, bgOut)
	}
	if brIn > 30 || bgIn > 30 || bbIn > 30 {
		t.Fatalf("expected unshrunk dark fill inside BorderOutside at (111,75), got (%d,%d,%d)", brIn, bgIn, bbIn)
	}
}

func TestBrushChurnAndStyleMergeZeroLeak(t *testing.T) {
	t.Parallel()

	mode := NewState(2)
	grad2 := LinearGradient(90, ColorStop(0, Hex(0xf43f5e)), ColorStop(1, Hex(0x3b82f6)))
	grad3 := LinearGradient(180, ColorStop(0, Hex(0x22c55e)), ColorStop(0.5, Hex(0xeab308)), ColorStop(1, Hex(0xa855f7))).WithSpread(SpreadRepeat)
	st := Style{}.Size(Px(40), Px(40)).BgBrush(grad2).Merge(Style{}.Radius(6))

	tv, err := NewTestView(func(c *Ctx) {
		m := mode.Get(c)
		bx := Box(c.KeyStr("g"))
		switch m {
		case 2:
			bx.Apply(st).Border(Border{Width: 2, Brush: grad2})
		case 3:
			bx.Size(Px(40), Px(40)).BgBrush(grad3)
		case 0:
			bx.Size(Px(40), Px(40)).Bg(Hex(0x1e293b))
		}
	}, TestViewOptions{Width: 100, Height: 100, Scale: 1, Backend: "software"})
	if err != nil {
		t.Fatalf("NewTestView: %v", err)
	}
	defer tv.Close()

	tv.StepFrame(0)
	if live := liveBrushes(tv.View.surf.Scene().Brushes()); live != 2 {
		t.Fatalf("expected 2 live brushes (fill + border), got %d", live)
	}

	seq := []int{3, 0, 2, 3, 0, 2}
	for range 20 {
		for _, m := range seq {
			mode.Set(m)
			tv.StepFrame(16 * time.Millisecond)
		}
	}
	mode.Set(0)
	tv.StepFrame(16 * time.Millisecond)

	if live := liveBrushes(tv.View.surf.Scene().Brushes()); live != 0 {
		t.Fatalf("brush leak detected in BrushTable after clearing: LiveCount=%d", live)
	}
	liveSlots := len(tv.View.brushSlots) - 1 - len(tv.View.freeBrushSlots)
	if liveSlots != 0 {
		t.Fatalf("brushSlot leak detected: liveSlots=%d", liveSlots)
	}
}

func BenchmarkHandleBgBrushSteady(b *testing.B) {
	tick := NewState(0)
	g := LinearGradient(135, ColorStop(0, Hex(0x38bdf8)), ColorStop(1, Hex(0x8b5cf6)))

	tv, err := NewTestView(func(c *Ctx) {
		_ = tick.Get(c)
		Box(c.KeyStr("card")).Pos(10, 10).Size(Px(160), Px(90)).
			Radius(12).
			BgBrush(g)
	}, TestViewOptions{Width: 200, Height: 130, Scale: 1, Backend: "software"})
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

func TestFiltersAndBackdropFiltersSemanticsAndChurnZeroLeak(t *testing.T) {
	t.Parallel()

	// Verify explicit FilterSaturate(0) stays active/distinct from unset Filter{}.
	if !(FilterSaturate(0).active()) || (Filter{}).active() {
		t.Fatal("expected FilterSaturate(0) active and zero Filter inactive")
	}

	mode := NewState(1)
	tv, err := NewTestView(func(c *Ctx) {
		Box(c).Fill().Bg(Hex(0x000000)).Body(func() {
			// High-contrast stripe behind glass card to make backdrop blur observable.
			Box(c.KeyStr("stripe")).Pos(35, 10).Size(Px(10), Px(60)).Bg(Hex(0xffffff))

			glass := Box(c.KeyStr("glass")).Pos(10, 10).Size(Px(60), Px(60)).
				Bg(RGBA(0.05, 0.08, 0.15, 0.35)).
				Radius(10).
				CornerStyle(CornerContinuous)
			switch mode.Get(c) {
			case 1:
				glass.Apply(Style{}.
					Filters(FilterSaturate(0), FilterContrast(1.1)).
					BackdropFilters(FilterBlur(12), FilterSaturate(1.6)))
			case 2:
				glass.Filters(FilterBrightness(0.9))
			case 3:
				glass.BackdropFilters(FilterBlur(12)).Filters(FilterBrightness(0.9))
			case 4:
				glass.BackdropFilters(FilterBlur(12)).Filters(FilterBrightness(0.9), FilterContrast(1.2))
			case 0:
				// Zero filters.
			}
		})
	}, TestViewOptions{Width: 100, Height: 90, Scale: 1, Backend: "software"})
	if err != nil {
		t.Fatalf("NewTestView: %v", err)
	}
	defer tv.Close()

	tv.StepFrame(0)

	// Verify both FilterSaturate(0) (element) and FilterBlur+FilterSaturate (backdrop) coexist cleanly in arena.
	glassID := NodeID(0)
	for i := 1; i < len(tv.View.nodes); i++ {
		n := &tv.View.nodes[i]
		if n.isAlive() && n.coldPaint != 0 && tv.View.coldPaints[n.coldPaint].filterIdx != 0 {
			glassID = NodeID(i)
			break
		}
	}
	if glassID == 0 {
		t.Fatal("expected glass node to hold coldFilters")
	}
	elemCount, backdropCount := 0, 0
	for idx := tv.View.coldPaints[tv.View.nodes[glassID].coldPaint].filterIdx; idx != 0; idx = tv.View.coldFilters[idx].next {
		cf := tv.View.coldFilters[idx]
		if cf.backdrop {
			backdropCount++
		} else {
			elemCount++
		}
	}
	if elemCount != 2 || backdropCount != 2 {
		t.Fatalf("expected 2 element filters and 2 backdrop filters, got elem=%d backdrop=%d", elemCount, backdropCount)
	}

	// Capture blurred state (mode 1), then unblurred state (mode 0) to compare glow + softening.
	w, _, blurPix := tv.Readback()
	glowOff := (40*w + 32) * 4
	centerOff := (40*w + 40) * 4
	blurGlowR := blurPix[glowOff]
	blurCenterR := blurPix[centerOff]

	mode.Set(0)
	tv.StepFrame(16 * time.Millisecond)
	_, _, sharpPix := tv.Readback()
	sharpGlowR := sharpPix[glowOff]
	sharpCenterR := sharpPix[centerOff]

	if sharpGlowR > 10 {
		t.Fatalf("expected unblurred dark glass at (32,40), got r=%d", sharpGlowR)
	}
	if blurGlowR < 40 || blurGlowR <= sharpGlowR+30 {
		t.Fatalf("expected blurred stripe glow at (32,40) via BackdropFilters(FilterBlur(12)): blurR=%d sharpR=%d", blurGlowR, sharpGlowR)
	}
	if blurCenterR >= sharpCenterR-20 {
		t.Fatalf("expected blurred center stripe softening at (40,40): blurR=%d sharpR=%d", blurCenterR, sharpCenterR)
	}

	// Verify interleaved BackdropFilters head + growing/shrinking Filters chain (modes 3 <-> 4).
	mode.Set(3)
	tv.StepFrame(16 * time.Millisecond)
	mode.Set(4)
	tv.StepFrame(16 * time.Millisecond)
	interElem, interBackdrop := 0, 0
	for idx := tv.View.coldPaints[tv.View.nodes[glassID].coldPaint].filterIdx; idx != 0; idx = tv.View.coldFilters[idx].next {
		cf := tv.View.coldFilters[idx]
		if cf.backdrop {
			interBackdrop++
		} else {
			interElem++
		}
	}
	if interElem != 2 || interBackdrop != 1 {
		t.Fatalf("expected interleaved chain elem=2 backdrop=1 in mode 4, got elem=%d backdrop=%d", interElem, interBackdrop)
	}

	// Churn 1 -> 3 -> 4 -> 2 -> 0 repeatedly and confirm zero coldFilter leaks.
	seq := []int{1, 3, 4, 2, 0}
	for range 20 {
		for _, m := range seq {
			mode.Set(m)
			tv.StepFrame(16 * time.Millisecond)
		}
	}
	mode.Set(0)
	tv.StepFrame(16 * time.Millisecond)

	liveFilters := len(tv.View.coldFilters) - 1 - len(tv.View.freeFilters)
	if len(tv.View.coldFilters) > 12 || liveFilters != 0 {
		t.Fatalf("coldFilter leak detected after clearing: cap=%d live=%d", len(tv.View.coldFilters), liveFilters)
	}
}

func BenchmarkHandleBackdropFiltersSteady(b *testing.B) {
	tick := NewState(0)
	st := Style{}.
		Bg(RGBA(0.08, 0.12, 0.2, 0.55)).
		Radius(12).
		CornerStyle(CornerContinuous).
		Filters(FilterSaturate(1.1)).
		BackdropFilters(FilterBlur(12), FilterSaturate(1.5))

	tv, err := NewTestView(func(c *Ctx) {
		_ = tick.Get(c)
		Box(c.KeyStr("bg")).Pos(20, 20).Size(Px(40), Px(40)).Bg(Hex(0x38bdf8))
		Box(c.KeyStr("card")).Pos(10, 10).Size(Px(160), Px(90)).Apply(st)
	}, TestViewOptions{Width: 200, Height: 130, Scale: 1, Backend: "software"})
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
