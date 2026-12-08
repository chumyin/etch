package scene

import (
	"math"
	"testing"

	"github.com/ekesti/etch/gfx/geom"
)

func TestTransform3DProjectUnprojectRoundTrip(t *testing.T) {
	t.Parallel()
	// Pivot around (100, 80) with perspective(600) and rotateY(35deg) * rotateX(-15deg).
	m := Translate3DMat4(100, 80, 0)
	m = MulMat4(m, PerspectiveMat4(600))
	m = MulMat4(m, RotateYMat4(35*math.Pi/180))
	m = MulMat4(m, RotateXMat4(-15*math.Pi/180))
	m = MulMat4(m, Translate3DMat4(-50, -40, 0))

	gpu := TransformGPUFromMat4(m, 1, false)
	if gpu.IsPersp == 0 || gpu.FrontFacing == 0 {
		t.Fatalf("expected front-facing perspective homography, got IsPersp=%d FrontFacing=%d", gpu.IsPersp, gpu.FrontFacing)
	}

	for _, pt := range [][2]float32{{0, 0}, {50, 40}, {100, 80}, {12.5, 67.25}} {
		wx, wy, w, ok := ProjectPointH(gpu, pt[0], pt[1])
		if !ok || w <= nearWMin {
			t.Fatalf("ProjectPointH(%v) failed: w=%v ok=%v", pt, w, ok)
		}
		lx, ly, okU := UnprojectPoint(gpu, wx, wy)
		if !okU {
			t.Fatalf("UnprojectPoint(%v -> %v, %v) failed", pt, wx, wy)
		}
		if math.Abs(float64(lx-pt[0])) > 1e-3 || math.Abs(float64(ly-pt[1])) > 1e-3 {
			t.Fatalf("round-trip mismatch for %v: got (%v, %v)", pt, lx, ly)
		}
	}
}

func TestTransform3DProjectRectNearPlaneClipping(t *testing.T) {
	t.Parallel()
	// Strong perspective rotated so left edge sits in front of near plane and right edge crosses behind w=0.
	m := Translate3DMat4(200, 150, 0)
	m = MulMat4(m, PerspectiveMat4(100))
	m = MulMat4(m, RotateYMat4(-80*math.Pi/180))
	m = MulMat4(m, Translate3DMat4(-150, -50, 0))

	bounds, ok := ProjectRect(m, geom.RectF{X: 0, Y: 0, W: 300, H: 100})
	if !ok {
		t.Fatal("expected partially-in-front rect to yield valid near-clipped bounds")
	}
	if math.IsNaN(float64(bounds.W)) || math.IsInf(float64(bounds.W), 0) || bounds.W <= 0 || bounds.H <= 0 {
		t.Fatalf("unexpected non-finite or empty clipped bounds: %+v", bounds)
	}

	// Entirely behind near plane -> rejected cleanly.
	behind := Translate3DMat4(0, 0, 200)
	behind = MulMat4(PerspectiveMat4(100), behind)
	if _, okBehind := ProjectRect(behind, geom.RectF{X: 0, Y: 0, W: 50, H: 50}); okBehind {
		t.Fatal("expected behind-camera quad to be rejected")
	}
}

