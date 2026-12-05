package driver

import "testing"

func TestPlaceCompanionEdgesFlipAndClamp(t *testing.T) {
	work := Rect{X: 0, Y: 25, Width: 1440, Height: 875}
	parent := Rect{X: 400, Y: 100, Width: 600, Height: 400}

	// 1. Right edge flush with default parent height.
	b, edge := PlaceCompanion(parent, CompanionRight, Size{Width: 320}, 8, work)
	if edge != CompanionRight || b != (Rect{X: 1008, Y: 100, Width: 320, Height: 400}) {
		t.Fatalf("right placement = (%+v, %v)", b, edge)
	}

	// 2. Left edge explicit size.
	b, edge = PlaceCompanion(parent, CompanionLeft, Size{Width: 300, Height: 350}, 10, work)
	if edge != CompanionLeft || b != (Rect{X: 90, Y: 100, Width: 300, Height: 350}) {
		t.Fatalf("left placement = (%+v, %v)", b, edge)
	}

	// 3. Bottom edge matches parent width when Width <= 0.
	b, edge = PlaceCompanion(parent, CompanionBottom, Size{Height: 220}, 6, work)
	if edge != CompanionBottom || b != (Rect{X: 400, Y: 506, Width: 600, Height: 220}) {
		t.Fatalf("bottom placement = (%+v, %v)", b, edge)
	}

	// 4. Parent near right screen edge auto-flips Right -> Left.
	nearRight := Rect{X: 900, Y: 100, Width: 500, Height: 400}
	b, edge = PlaceCompanion(nearRight, CompanionRight, Size{Width: 320}, 8, work)
	if edge != CompanionLeft || b != (Rect{X: 572, Y: 100, Width: 320, Height: 400}) {
		t.Fatalf("auto-flip Right->Left = (%+v, %v)", b, edge)
	}

	// 5. Parent near top edge auto-flips Top -> Bottom.
	nearTop := Rect{X: 300, Y: 40, Width: 500, Height: 300}
	b, edge = PlaceCompanion(nearTop, CompanionTop, Size{Height: 200}, 8, work)
	if edge != CompanionBottom || b != (Rect{X: 300, Y: 348, Width: 500, Height: 200}) {
		t.Fatalf("auto-flip Top->Bottom = (%+v, %v)", b, edge)
	}

	// 6. Clamps within work area when oversized or pushed past top.
	tightWork := Rect{X: 10, Y: 30, Width: 400, Height: 300}
	b, _ = PlaceCompanion(Rect{X: 20, Y: 10, Width: 200, Height: 200}, CompanionBottom, Size{Width: 500, Height: 180}, 8, tightWork)
	if b.X != 10 || b.Width != 400 || b.Y+b.Height > tightWork.Y+tightWork.Height {
		t.Fatalf("expected workArea clamp, got %+v", b)
	}

	// 7. Explicit zero gap and DefaultCompanionGap (2 DIPs) both work cleanly.
	if DefaultCompanionGap != 2 {
		t.Fatalf("DefaultCompanionGap = %d, want 2", DefaultCompanionGap)
	}
	b, edge = PlaceCompanion(parent, CompanionRight, Size{Width: 320}, 0, work)
	if edge != CompanionRight || b != (Rect{X: 1000, Y: 100, Width: 320, Height: 400}) {
		t.Fatalf("zero-gap placement = (%+v, %v)", b, edge)
	}
	b, edge = PlaceCompanion(parent, CompanionRight, Size{Width: 320}, DefaultCompanionGap, work)
	if edge != CompanionRight || b != (Rect{X: 1002, Y: 100, Width: 320, Height: 400}) {
		t.Fatalf("default-gap placement = (%+v, %v)", b, edge)
	}
}
