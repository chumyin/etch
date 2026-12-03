package scene

import (
	"image"
	"math"
	"testing"
)

func TestCurveTableInternCubicsBandsAndDedupe(t *testing.T) {
	sc := NewScene(nil)
	sc.Layers().Set(0, LayerDesc{Transform: IdentityTransform(), Opacity: 1, Flags: LayerVisible})

	id1, bbox1, ok := sc.Curves().Intern(42, true, func(b *CurveBuilder) {
		b.MoveTo(10, 10)
		b.CubicTo(30, -10, 70, 50, 90, 10)
		b.QuadTo(50, 90, 10, 60)
		b.LineTo(10, 10)
	})
	if !ok || id1 == 0 {
		t.Fatalf("expected valid curve id1, got id=%d ok=%v", id1, ok)
	}
	if bbox1[0] > 10 || bbox1[1] > 10 || bbox1[2] < 90 || bbox1[3] < 60 {
		t.Fatalf("unexpected bbox %v", bbox1)
	}

	// Same callerKey returns exact same shape without rebuilding.
	called := false
	idHit, bboxHit, ok := sc.Curves().Intern(42, true, func(b *CurveBuilder) {
		called = true
	})
	if !ok || idHit != id1 || bboxHit != bbox1 || called {
		t.Fatalf("expected callerKey hit without build, got id=%d called=%v", idHit, called)
	}

	// Different callerKey with identical geometry deduplicates via structural curveKey.
	id2, _, ok := sc.Curves().Intern(99, true, func(b *CurveBuilder) {
		b.MoveTo(10, 10)
		b.CubicTo(30, -10, 70, 50, 90, 10)
		b.QuadTo(50, 90, 10, 60)
		b.LineTo(10, 10)
	})
	if !ok || id2 != id1 {
		t.Fatalf("expected structural dedupe to id1=%d, got id2=%d", id1, id2)
	}

	// Open vs closed variants of the same contour remain distinct when endpoint is unclosed.
	idOpen, _, ok := sc.Curves().Intern(77, false, func(b *CurveBuilder) {
		b.MoveTo(0, 0)
		b.LineTo(40, 0)
		b.LineTo(40, 40)
	})
	idClosed, _, ok2 := sc.Curves().Intern(77, true, func(b *CurveBuilder) {
		b.MoveTo(0, 0)
		b.LineTo(40, 0)
		b.LineTo(40, 40)
	})
	if !ok || !ok2 || idOpen == idClosed {
		t.Fatalf("expected open(%d) != closed(%d)", idOpen, idClosed)
	}

	shapes := sc.Curves().Shapes()
	sh := shapes[id1]
	if sh.HBandCount() == 0 || sh.VBandCount() == 0 || sh.SegCount() < 4 {
		t.Fatalf("expected populated H/V bands and quad segments, got H=%d V=%d segs=%d",
			sh.HBandCount(), sh.VBandCount(), sh.SegCount())
	}

	// Verify C1 cubic endpoint & midpoint continuity in CurveSegGPU.
	segs := sc.Curves().Segs()[sh.SegStart : sh.SegStart+sh.SegCount()]
	for i := 1; i < len(segs); i++ {
		if math.Abs(float64(segs[i].P0[0]-segs[i-1].P2[0])) > 1e-4 ||
			math.Abs(float64(segs[i].P0[1]-segs[i-1].P2[1])) > 1e-4 {
			t.Fatalf("segment %d discontinuous with %d: prevEnd=%v curStart=%v",
				i, i-1, segs[i-1].P2, segs[i].P0)
		}
	}

	pr := CurvePrimitive(0, id1, CurveFillNonZero,
		[4]float32{bbox1[0], bbox1[1], bbox1[2] - bbox1[0], bbox1[3] - bbox1[1]},
		[4]float32{1, 0, 0, 1}, 0, 0, 0, 1, 0, 0, PackRGBA8(255, 255, 255, 255))
	sc.AllocChunk(0, 0, []Primitive{pr})

	vp := image.Rect(0, 0, 200, 200)
	p1 := sc.Compile(vp, 1, 0)
	if p1.Flags&PlanHasCurves == 0 || !p1.CurvesDirty || len(p1.CurveShapes) <= int(id1) {
		t.Fatalf("expected PlanHasCurves & CurvesDirty on first compile, flags=%v dirty=%v len=%d",
			p1.Flags, p1.CurvesDirty, len(p1.CurveShapes))
	}
	p2 := sc.Compile(vp, 1, 2)
	if p2.CurvesDirty {
		t.Fatalf("expected steady compile to have CurvesDirty=false")
	}

	// Check Intern allocs on callerKey hit == 0.
	allocs := testing.AllocsPerRun(50, func() {
		id, _, _ := sc.Curves().Intern(42, true, func(b *CurveBuilder) {})
		if id != id1 {
			t.Fatalf("unexpected id %d", id)
		}
	})
	if allocs != 0 {
		t.Fatalf("expected 0 allocs on Intern hit, got %v", allocs)
	}
}
