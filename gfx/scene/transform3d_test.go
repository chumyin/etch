package scene

import (
	"image"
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

	gpu := BuildTransform3DGPU(m)
	if gpu.Meta[0] <= 0 || gpu.Meta[1] != 1 {
		t.Fatalf("expected front-facing invertible homography, got Meta=%v", gpu.Meta)
	}

	for _, pt := range [][2]float32{{0, 0}, {50, 40}, {100, 80}, {12.5, 67.25}} {
		wx, wy, w, ok := ProjectPoint(gpu.M, pt[0], pt[1])
		if !ok || w <= nearWMin {
			t.Fatalf("ProjectPoint(%v) failed: w=%v ok=%v", pt, w, ok)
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

func TestSceneLayerTransform3DHierarchyBackfaceAndZeroAllocs(t *testing.T) {
	sc := NewScene(nil)
	vp := image.Rect(0, 0, 320, 240)

	parent3D, ok := sc.Layers().Alloc(LayerDesc{
		Parent:    0,
		Flags:     LayerVisible | LayerBackfaceCull,
		Opacity:   1,
		Transform: TranslateTransform(160, 120),
	})
	if !ok {
		t.Fatal("alloc parent3D failed")
	}
	child2D, ok := sc.Layers().Alloc(LayerDesc{
		Parent:    parent3D,
		Flags:     LayerVisible,
		Opacity:   1,
		Transform: TranslateTransform(-40, -30),
	})
	if !ok {
		t.Fatal("alloc child2D failed")
	}

	if h := sc.AllocChunk(child2D, 0, []Primitive{
		InlineRectPrimitive(child2D, 0, 0, 80, 60, [4]float32{8, 8, 8, 8}, 0, PackRGBA8(220, 80, 40, 255)),
	}); h == 0 {
		t.Fatal("AllocChunk failed")
	}

	rot35 := MulMat4(PerspectiveMat4(500), RotateYMat4(35*math.Pi/180))
	if !sc.Layers().SetTransform3D(parent3D, rot35) {
		t.Fatal("SetTransform3D failed")
	}

	plan := sc.Compile(vp, 1, 0)
	if plan.Flags&PlanHasTransform3D == 0 {
		t.Fatal("expected PlanHasTransform3D flag")
	}
	if len(plan.Transforms3D) < 2 || !plan.Layers[parent3D].IsTransform3D() || !plan.Layers[child2D].IsTransform3D() {
		t.Fatalf("expected 3D tree propagation: transforms=%d parent3D=%v child2D=%v",
			len(plan.Transforms3D), plan.Layers[parent3D].IsTransform3D(), plan.Layers[child2D].IsTransform3D())
	}
	if len(plan.Batches) == 0 || plan.Batches[0].Flags&BatchFlag3D == 0 {
		t.Fatalf("expected BatchFlag3D on 3D child batch, got %+v", plan.Batches)
	}

	// Steady-state idle compile with 3D active allocates 0 bytes.
	if allocs := testing.AllocsPerRun(20, func() {
		sc.Compile(vp, 1, 1)
	}); allocs != 0 {
		t.Fatalf("idle 3D Compile allocs = %v, want 0", allocs)
	}

	// Steady-state SetTransform3D mutation also allocates 0 bytes once warm.
	rot36 := MulMat4(PerspectiveMat4(500), RotateYMat4(36*math.Pi/180))
	sc.Layers().SetTransform3D(parent3D, rot36)
	sc.Compile(vp, 1, 1)
	if allocs := testing.AllocsPerRun(20, func() {
		sc.Layers().SetTransform3D(parent3D, rot35)
		sc.Compile(vp, 1, 1)
		sc.Layers().SetTransform3D(parent3D, rot36)
		sc.Compile(vp, 1, 1)
	}); allocs != 0 {
		t.Fatalf("dynamic 3D Compile allocs = %v, want 0", allocs)
	}

	// Rotating child past 90deg triggers LayerBackfaceCull (child inherits culling only if set on child;
	// verify parent culling directly with chunk on parent3D).
	if h := sc.AllocChunk(parent3D, 0, []Primitive{
		InlineRectPrimitive(parent3D, -20, -20, 40, 40, [4]float32{}, 0, PackRGBA8(40, 200, 120, 255)),
	}); h == 0 {
		t.Fatal("AllocChunk on parent3D failed")
	}
	rot135 := MulMat4(PerspectiveMat4(500), RotateYMat4(135*math.Pi/180))
	sc.Layers().SetTransform3D(parent3D, rot135)
	planCulled := sc.Compile(vp, 1, 1)
	for _, b := range planCulled.Batches {
		if b.LayerID == parent3D {
			t.Fatal("expected parent3D chunk to be culled when facing away with LayerBackfaceCull")
		}
	}
	if planCulled.DamageUnion.Empty() {
		t.Fatal("expected damage rect when parent3D transitions from visible to backface-culled")
	}
}
