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

func TestCurveTableCompactReclaimsDeadAnimatedCurves(t *testing.T) {
	sc := NewScene(nil)
	sc.Layers().Set(0, LayerDesc{Transform: IdentityTransform(), Opacity: 1, Flags: LayerVisible})
	vp := image.Rect(0, 0, 200, 200)

	internTriangle := func(callerKey uint64, offset float32, autoClose bool) (uint16, [4]float32) {
		id, bbox, ok := sc.Curves().Intern(callerKey, autoClose, func(b *CurveBuilder) {
			b.MoveTo(offset, offset)
			b.CubicTo(offset+15, offset-8, offset+35, offset+28, offset+50, offset+5)
			b.QuadTo(offset+25, offset+45, offset, offset+30)
			if autoClose {
				b.LineTo(offset, offset)
			}
		})
		if !ok || id == 0 {
			t.Fatalf("Intern failed for key=%d", callerKey)
		}
		return id, bbox
	}

	makePrim := func(id uint16, bbox [4]float32) Primitive {
		return CurvePrimitive(0, id, CurveFillNonZero,
			[4]float32{bbox[0], bbox[1], bbox[2] - bbox[0], bbox[3] - bbox[1]},
			[4]float32{1, 0, 0, 1}, 0, 0, 0, 1, 0, 0, PackRGBA8(255, 255, 255, 255))
	}

	// Intern 2 static curve shapes and snapshot their exact geometry/band/index payloads.
	staticID1, staticBox1 := internTriangle(1001, 2, true)
	staticID2, staticBox2 := internTriangle(1002, 20, true)
	shOrig1 := sc.Curves().Shapes()[staticID1]
	segsOrig1 := append([]CurveSegGPU(nil), sc.Curves().Segs()[shOrig1.SegStart:shOrig1.SegStart+shOrig1.SegCount()]...)
	shOrig2 := sc.Curves().Shapes()[staticID2]
	segsOrig2 := append([]CurveSegGPU(nil), sc.Curves().Segs()[shOrig2.SegStart:shOrig2.SegStart+shOrig2.SegCount()]...)

	c1 := sc.AllocChunk(0, 0, []Primitive{makePrim(staticID1, staticBox1)})
	c2 := sc.AllocChunk(0, 0, []Primitive{makePrim(staticID2, staticBox2)})
	animChunk := ChunkID(0)

	var lastPlan *FramePlan
	sawCompact := false
	for frame := range 400 {
		callerKey := uint64(5000 + frame)
		animID, animBox := internTriangle(callerKey, float32(frame%97)+0.25*float32(frame), false)
		pr := makePrim(animID, animBox)
		if !animChunk.Valid() {
			animChunk = sc.AllocChunk(0, 0, []Primitive{pr})
		} else if !sc.UpdateChunk(animChunk, []Primitive{pr}) {
			t.Fatalf("UpdateChunk failed at frame %d", frame)
		}
		prevEpoch := sc.Curves().CompactEpoch()
		lastPlan = sc.Compile(vp, 1, 0)
		if sc.Curves().CompactEpoch() > prevEpoch {
			sawCompact = true
			if !lastPlan.CurvesDirty {
				t.Fatalf("expected CurvesDirty=true on compaction frame %d", frame)
			}
		}
	}

	if !sawCompact || sc.Curves().CompactEpoch() == 0 {
		t.Fatalf("expected CurveTable compaction to trigger over 400 animated frames")
	}
	if got := len(sc.Curves().Shapes()); got > 256 {
		t.Fatalf("expected CurveTable shapes bounded <= 256, got %d", got)
	}

	// Verify static chunks survive with valid remapped AuxIDs and identical segments.
	lookup1, _, ok1 := sc.Curves().Lookup(1001, true)
	lookup2, _, ok2 := sc.Curves().Lookup(1002, true)
	if !ok1 || !ok2 {
		t.Fatalf("expected static callerKeys to survive compaction: ok1=%v ok2=%v", ok1, ok2)
	}
	pr1 := sc.Slab().Primitives()[sc.Slab().slotFor(c1).start]
	pr2 := sc.Slab().Primitives()[sc.Slab().slotFor(c2).start]
	if pr1.AuxID != lookup1 || pr2.AuxID != lookup2 {
		t.Fatalf("slab AuxIDs (%d,%d) do not match compacted lookup (%d,%d)", pr1.AuxID, pr2.AuxID, lookup1, lookup2)
	}
	sh1 := sc.Curves().Shapes()[pr1.AuxID]
	sh2 := sc.Curves().Shapes()[pr2.AuxID]
	segsNow1 := sc.Curves().Segs()[sh1.SegStart : sh1.SegStart+sh1.SegCount()]
	segsNow2 := sc.Curves().Segs()[sh2.SegStart : sh2.SegStart+sh2.SegCount()]
	if len(segsNow1) != len(segsOrig1) || len(segsNow2) != len(segsOrig2) {
		t.Fatalf("compacted seg count mismatch: (%d vs %d), (%d vs %d)", len(segsNow1), len(segsOrig1), len(segsNow2), len(segsOrig2))
	}
	for i := range segsOrig1 {
		if segsNow1[i] != segsOrig1[i] {
			t.Fatalf("static shape 1 seg %d corrupted: %+v vs %+v", i, segsNow1[i], segsOrig1[i])
		}
	}
	for i := range segsOrig2 {
		if segsNow2[i] != segsOrig2[i] {
			t.Fatalf("static shape 2 seg %d corrupted: %+v vs %+v", i, segsNow2[i], segsOrig2[i])
		}
	}
	// Verify H/V band indices remain within seg range for every live shape.
	for id := 1; id < len(sc.Curves().Shapes()); id++ {
		sh := sc.Curves().Shapes()[id]
		hBands := sc.Curves().Bands()[sh.HBandStart : sh.HBandStart+sh.HBandCount()]
		vBands := sc.Curves().Bands()[sh.VBandStart : sh.VBandStart+sh.VBandCount()]
		for _, band := range append(append([]CurveBandGPU(nil), hBands...), vBands...) {
			idxs := sc.Curves().Indices()[band.Start : band.Start+band.Count]
			for _, segIdx := range idxs {
				if segIdx < sh.SegStart || segIdx >= sh.SegStart+sh.SegCount() {
					t.Fatalf("shape %d out-of-range segment index %d not in [%d,%d)", id, segIdx, sh.SegStart, sh.SegStart+sh.SegCount())
				}
			}
		}
	}
	// Dead early animated callerKey must have been pruned.
	if _, _, stillThere := sc.Curves().Lookup(5000, false); stillThere {
		t.Fatalf("expected dead animated callerKey 5000 to be pruned")
	}

	// Force one more compaction while static chunk 1 still has a high AuxID, checking SlabDirty.
	for i := range 200 {
		animID, animBox := internTriangle(uint64(9000+i), float32(i)*0.7+3, false)
		sc.UpdateChunk(animChunk, []Primitive{makePrim(animID, animBox)})
	}
	// Free c1? Keep c2, delete staticID1 chunk so staticID2 (or newly allocated id) shifts down!
	sc.FreeChunk(c1)
	planAfter := sc.Compile(vp, 1, 0)
	if !planAfter.CurvesDirty || len(planAfter.SlabDirty) == 0 {
		t.Fatalf("expected compaction with shifted live chunk to emit CurvesDirty and SlabDirty, dirty=%v slabDirty=%v",
			planAfter.CurvesDirty, planAfter.SlabDirty)
	}
}

func TestCurveTableCompactAllDeadClearsToEmpty(t *testing.T) {
	sc := NewScene(nil)
	sc.Layers().Set(0, LayerDesc{Transform: IdentityTransform(), Opacity: 1, Flags: LayerVisible})
	vp := image.Rect(0, 0, 200, 200)

	var chunk ChunkID
	for i := range 160 {
		id, bbox, ok := sc.Curves().Intern(uint64(20000+i), true, func(b *CurveBuilder) {
			off := float32(i)
			b.MoveTo(off, off)
			b.LineTo(off+20, off)
			b.LineTo(off+20, off+20)
		})
		if !ok {
			t.Fatalf("Intern failed at %d", i)
		}
		pr := CurvePrimitive(0, id, CurveFillNonZero,
			[4]float32{bbox[0], bbox[1], bbox[2] - bbox[0], bbox[3] - bbox[1]},
			[4]float32{1, 0, 0, 1}, 0, 0, 0, 1, 0, 0, PackRGBA8(255, 255, 255, 255))
		if !chunk.Valid() {
			chunk = sc.AllocChunk(0, 0, []Primitive{pr})
		} else {
			sc.UpdateChunk(chunk, []Primitive{pr})
		}
	}
	sc.FreeChunk(chunk)
	plan := sc.Compile(vp, 1, 0)
	if sc.Curves().HasCurves() || sc.Curves().Shapes() != nil {
		t.Fatalf("expected all-dead CurveTable compaction to clear to empty")
	}
	if !plan.CurvesDirty || plan.CurveShapes != nil {
		t.Fatalf("expected empty compacted CurveTable with CurvesDirty=true, dirty=%v shapes=%d",
			plan.CurvesDirty, len(plan.CurveShapes))
	}
}
