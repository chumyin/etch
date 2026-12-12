package scene_test

import (
	"math"
	"testing"

	"github.com/ekesti/etch/internal/gfx/scene"
)

func TestOklabPremulLerpPreservesWideGamutDisplayP3(t *testing.T) {
	t.Parallel()
	// Display-P3 pure red in extended sRGB has R > 1 and G, B < 0.
	p3Red := [4]float32{1.0931, -0.2268, -0.1501, 1}
	got := scene.OklabPremulLerp(p3Red, p3Red, 0.5)
	for i := range 4 {
		if math.IsNaN(float64(got[i])) || math.Abs(float64(got[i]-p3Red[i])) > 1e-3 {
			t.Fatalf("OklabPremulLerp wide-gamut roundtrip ch %d = %v, want ~%v", i, got[i], p3Red[i])
		}
	}
	// Midpoint between Display-P3 red and white must retain R > 1 or smooth extended-sRGB gamut without NaN/clipping.
	mid := scene.OklabPremulLerp(p3Red, [4]float32{1, 1, 1, 1}, 0.1)
	if !(mid[0] > 1.0) {
		t.Fatalf("expected wide-gamut R > 1 to pass through unclipped, got %+v", mid)
	}
}

func TestBrushTableSetMultiStopNoOpSkipsDirty(t *testing.T) {
	t.Parallel()
	bt := scene.NewBrushTable()
	stops := []scene.GradientStopGPU{
		{Offset: 0, Color: [4]float32{1, 0, 0, 1}},
		{Offset: 0.5, Color: [4]float32{0, 1, 0, 1}},
		{Offset: 1, Color: [4]float32{0, 0, 1, 1}},
	}
	id, ok := bt.AllocMultiStopLinear(0, 0, 100, 0, scene.BrushSpreadClamp, stops)
	if !ok || id == 0 {
		t.Fatal("AllocMultiStopLinear failed")
	}
	_ = bt.DrainDirtyRanges()
	_ = bt.DrainStopsDirty()
	ver := bt.Version()

	// Repeating exact same descriptor + stops must not bump Version or mark dirty.
	b := scene.BrushGPU{
		Kind:  scene.BrushLinearGradient,
		Flags: scene.BrushSpreadClamp,
		P0:    [2]float32{0, 0},
		P1:    [2]float32{100, 0},
		Stops: [2]float32{0, 1},
	}
	if !bt.SetMultiStop(id, b, stops) {
		t.Fatal("SetMultiStop failed")
	}
	if bt.Version() != ver || bt.HasDirty() || bt.DrainStopsDirty() {
		t.Fatalf("expected no-op SetMultiStop to skip dirtying: ver=%d->%d hasDirty=%v", ver, bt.Version(), bt.HasDirty())
	}

	// Mutating a middle stop color must bump Version and mark stops dirty.
	stops2 := append([]scene.GradientStopGPU(nil), stops...)
	stops2[1].Color = [4]float32{1, 1, 0, 1}
	if !bt.SetMultiStop(id, b, stops2) {
		t.Fatal("SetMultiStop failed on update")
	}
	if bt.Version() == ver || !bt.HasDirty() || !bt.DrainStopsDirty() {
		t.Fatal("expected stop edit to mark BrushTable and Stops dirty")
	}
}
