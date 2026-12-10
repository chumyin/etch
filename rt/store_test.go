package rt

import (
	"testing"
	"time"

	"github.com/ekesti/etch/gfx/geom"
	"github.com/ekesti/etch/gfx/scene"
	"github.com/ekesti/etch/internal/gpu/software"
	"github.com/ekesti/etch/rt/motion"
)

func TestSceneStoreInPlaceGrowShiftAndZeroAlloc(t *testing.T) {
	surf := NewSurface(&software.Renderer{}, 800, 600, 1)
	enc := NewEncoder()
	scratch := &FrameSnapshot{}

	encodeSeg := func(id SegmentID, x, y, w, h float32, nRects int, color [4]float32, d *SegmentDelta) {
		enc.Begin(scratch, 1, 800, 600, 1, [4]float32{}, true)
		m := enc.MarkSegment()
		for i := range nRects {
			enc.FillRect(geom.RectF{X: float64(x + float32(i*4)), Y: float64(y), W: float64(w), H: float64(h)}, [4]float32{}, color, 0, scene.KindRect, scene.BucketUnified)
		}
		enc.FinishSegment(m, id, x, y, false, d)
	}

	// Frame 1: Initial FullReplace with 3 segments.
	b := surf.AcquireCommit()
	b.Gen = 1
	b.LayoutWidth, b.LayoutHeight, b.Scale = 800, 600, 1
	b.FullReplace = true
	b.FullDamage = true
	encodeSeg(101, 10, 10, 40, 20, 2, [4]float32{1, 0, 0, 1}, b.AcquireDelta(101))
	encodeSeg(102, 10, 40, 40, 20, 2, [4]float32{0, 1, 0, 1}, b.AcquireDelta(102))
	encodeSeg(103, 10, 70, 40, 20, 2, [4]float32{0, 0, 1, 1}, b.AcquireDelta(103))
	surf.PublishCommit(b)
	if rendered, err := surf.StepFrame(0, time.Millisecond); err != nil || !rendered {
		t.Fatalf("frame 1 step failed: rendered=%v err=%v", rendered, err)
	}
	ws := surf.WorkScene()
	if len(ws.Items) != 6 || ws.StoreVersion != 1 || !ws.FullPoolDirty {
		t.Fatalf("frame 1 mismatch: items=%d storeVer=%d fullDirty=%v", len(ws.Items), ws.StoreVersion, ws.FullPoolDirty)
	}

	// Frame 2: In-place patch of middle segment (same size <= cap).
	b = surf.AcquireCommit()
	b.Gen = 2
	b.HasExplicitDamage = true
	b.DamageRects = append(b.DamageRects, geom.RectF{X: 10, Y: 40, W: 50, H: 20})
	encodeSeg(102, 10, 40, 40, 20, 2, [4]float32{1, 1, 0, 1}, b.AcquireDelta(102))
	surf.PublishCommit(b)
	if rendered, err := surf.StepFrame(0, 2*time.Millisecond); err != nil || !rendered {
		t.Fatalf("frame 2 step failed: rendered=%v err=%v", rendered, err)
	}
	if ws.FullPoolDirty || ws.StoreVersion != 2 || len(ws.DirtyItemRanges) != 1 {
		t.Fatalf("expected in-place patch: fullDirty=%v ver=%d ranges=%v", ws.FullPoolDirty, ws.StoreVersion, ws.DirtyItemRanges)
	}
	if ws.DirtyItemRanges[0] != (scene.PoolRange{Start: 2, Count: 2}) {
		t.Fatalf("unexpected dirty item range: %+v", ws.DirtyItemRanges[0])
	}
	if ws.Items[2].Color0 != ([4]float32{1, 1, 0, 1}) {
		t.Fatalf("in-place color patch failed: %+v", ws.Items[2].Color0)
	}

	// Frame 3: Overflow middle segment (2 -> 3 items) preserves prefix [101], re-materializes [102, 103]
	// with headroom (cap -> 6), and does NOT set FullPoolDirty! Frame 4 (3 -> 4 items) stays in-place.
	b = surf.AcquireCommit()
	b.Gen = 3
	b.FullDamage = true
	encodeSeg(102, 10, 40, 40, 20, 3, [4]float32{0.5, 0.5, 1, 1}, b.AcquireDelta(102))
	surf.PublishCommit(b)
	_, _ = surf.StepFrame(0, 3*time.Millisecond)
	if ws.FullPoolDirty || len(ws.Items) < 7 || len(ws.DirtyItemRanges) == 0 || ws.DirtyItemRanges[0].Start != 2 {
		t.Fatalf("expected prefix-preserving materialize with headroom: fullDirty=%v len=%d ranges=%+v", ws.FullPoolDirty, len(ws.Items), ws.DirtyItemRanges)
	}

	b = surf.AcquireCommit()
	b.Gen = 4
	b.HasExplicitDamage = true
	b.DamageRects = append(b.DamageRects, geom.RectF{X: 10, Y: 40, W: 60, H: 20})
	encodeSeg(102, 10, 40, 40, 20, 4, [4]float32{0.2, 0.8, 0.3, 1}, b.AcquireDelta(102))
	surf.PublishCommit(b)
	_, _ = surf.StepFrame(0, 4*time.Millisecond)
	if ws.FullPoolDirty {
		t.Fatalf("expected Frame 4 to stay in-place using headroom, got FullPoolDirty=true")
	}

	// Frame 5: Reorder & Shift via OrderEntry DX/DY without re-encoding segment 103.
	b = surf.AcquireCommit()
	b.Gen = 5
	b.OrderChanged = true
	b.FullDamage = true
	b.Order = append(b.Order, OrderEntry{ID: 103, DX: 100, DY: 20}, OrderEntry{ID: 101})
	b.Deletes = append(b.Deletes, 102)
	surf.PublishCommit(b)
	_, _ = surf.StepFrame(0, 5*time.Millisecond)
	xfIdx, _ := scene.UnpackXFFlags(ws.Items[0].XFFlags)
	if len(ws.Items) != 4 || ws.Items[0].Geom[0] != 10 || ws.Items[0].Geom[1] != 70 || int(xfIdx) >= len(ws.Transforms) || ws.Transforms[xfIdx].H[0][3] != 100 || ws.Transforms[xfIdx].H[1][3] != 20 {
		t.Fatalf("shift/delete materialize mismatch: items=%d firstGeom=%v xfIdx=%d", len(ws.Items), ws.Items[0].Geom, xfIdx)
	}

	// Warm zero-alloc check for in-place CommitBatch Apply.
	var batch CommitBatch
	batch.Gen = 6
	batch.HasExplicitDamage = true
	batch.DamageRects = make([]geom.RectF, 1, 4)
	encodeSeg(101, 10, 10, 40, 20, 2, [4]float32{0.9, 0.1, 0.1, 1}, batch.AcquireDelta(101))
	allocs := testing.AllocsPerRun(20, func() {
		batch.Gen++
		surf.store.Apply(&batch, &surf.workScene, &surf.activeSnap, surf.hitIdx, surf.access, &surf.dirty)
	})
	if allocs > 0 {
		t.Fatalf("expected 0 allocs on warm in-place SceneStore.Apply, got %v", allocs)
	}
}

func TestSceneStoreHeightOnlyRectGeometricDamage(t *testing.T) {
	surf := NewSurface(&software.Renderer{}, 800, 600, 1)
	enc := NewEncoder()
	scratch := &FrameSnapshot{}
	scrollCh := surf.CreateChannel(ChanScroll, 0)
	surf.ConfigureScroll(scrollCh, motion.ScrollSpec{MaxOffset: 30000, ViewportSize: 600})

	encodeDocCard := func(w, h float32, color [4]float32, d *SegmentDelta) {
		enc.Begin(scratch, 1, 800, 600, 1, [4]float32{}, true)
		xf := enc.PushTransform2D(scene.Transform2D{1, 0, 0, 1, 0, 0}, true)
		m := enc.MarkSegment()
		enc.BindChannel(ChannelBind{
			TargetKind:    TargetTransform2D,
			Channel:       scrollCh,
			TargetSlot:    uint32(xf),
			BaseTransform: scene.Transform2D{1, 0, 0, 1, 0, 0},
			AxisY:         -1,
			Bounds:        geom.RectF{W: 800, H: 600},
		})
		// Static header rect + dynamic bordered rounded doc card rect.
		enc.FillRect(geom.RectF{X: 0, Y: 0, W: 800, H: 40}, [4]float32{}, [4]float32{0.9, 0.9, 0.9, 1}, 0, scene.KindRect, scene.BucketUnified)
		enc.FillRectBorder(geom.RectF{X: 40, Y: 20, W: float64(w), H: float64(h)}, [4]float32{12, 12, 12, 12}, color, 1, [4]float32{0.8, 0.8, 0.8, 1}, 0, scene.KindRect, scene.BucketUnified)
		enc.PopTransform()
		enc.FinishSegment(m, 201, 0, 0, false, d)
	}

	b := surf.AcquireCommit()
	b.Gen = 1
	b.LayoutWidth, b.LayoutHeight, b.Scale = 800, 600, 1
	b.FullReplace = true
	b.FullDamage = true
	b.HasSharedXFs = true
	encodeDocCard(300, 20000, [4]float32{1, 1, 1, 1}, b.AcquireDelta(201))
	b.Transforms = append(b.Transforms[:0], scratch.Scene.Transforms...)
	surf.PublishCommit(b)
	_, _ = surf.StepFrame(0, time.Millisecond)

	// Scroll to midpoint (ty = -10000), settle once.
	surf.SetChannel(scrollCh, 10000)
	_, _ = surf.StepFrame(0, 2*time.Millisecond)
	surf.dirty.CommitAndResolve(0, nil)

	// Grow card height by 22 DIP while scrolled at 10000: bottom edge is at y=20020-10000 > 600 (offscreen) -> 0 visible damage.
	b = surf.AcquireCommit()
	b.Gen = 2
	b.HasExplicitDamage = true
	b.HasSharedXFs = true
	encodeDocCard(300, 20022, [4]float32{1, 1, 1, 1}, b.AcquireDelta(201))
	b.Transforms = append(b.Transforms[:0], scratch.Scene.Transforms...)
	surf.PublishCommit(b)
	_, _ = surf.StepFrame(0, 3*time.Millisecond)
	if len(surf.WorkScene().DirtyRects) != 0 {
		t.Fatalf("expected offscreen height growth under scroll transform to produce 0 DirtyRects, got %+v", surf.WorkScene().DirtyRects)
	}

	// Scroll near bottom so bottom edge (y=20022 -> screen y=422) IS on screen, then grow height 20022 -> 20044.
	surf.SetChannel(scrollCh, 19600)
	_, _ = surf.StepFrame(0, 4*time.Millisecond)
	surf.dirty.CommitAndResolve(0, nil)

	b = surf.AcquireCommit()
	b.Gen = 3
	b.HasExplicitDamage = true
	b.HasSharedXFs = true
	encodeDocCard(300, 20044, [4]float32{1, 1, 1, 1}, b.AcquireDelta(201))
	b.Transforms = append(b.Transforms[:0], scratch.Scene.Transforms...)
	surf.PublishCommit(b)
	_, _ = surf.StepFrame(0, 5*time.Millisecond)
	drs := surf.WorkScene().DirtyRects
	if len(drs) != 1 || drs[0].H >= 80 || drs[0].Y < 380 || drs[0].Y > 460 {
		t.Fatalf("expected narrow bottom edge strip around screen y=442, got %+v", drs)
	}

	// Changing width damages full visible clipped card (H ~ 464, < 55% viewport area).
	b = surf.AcquireCommit()
	b.Gen = 4
	b.HasExplicitDamage = true
	b.HasSharedXFs = true
	encodeDocCard(280, 20044, [4]float32{1, 1, 1, 1}, b.AcquireDelta(201))
	b.Transforms = append(b.Transforms[:0], scratch.Scene.Transforms...)
	surf.PublishCommit(b)
	_, _ = surf.StepFrame(0, 6*time.Millisecond)
	drs = surf.WorkScene().DirtyRects
	if len(drs) == 0 || drs[0].H < 400 {
		t.Fatalf("expected width change to damage full visible card, got %+v", drs)
	}
}

func TestSceneStorePrefixMaterializeTailAppendAndTruncate(t *testing.T) {
	surf := NewSurface(&software.Renderer{}, 800, 600, 1)
	enc := NewEncoder()
	scratch := &FrameSnapshot{}

	encodeSeg := func(id SegmentID, x, y, w, h float32, nRects int, color [4]float32, d *SegmentDelta) {
		enc.Begin(scratch, 1, 800, 600, 1, [4]float32{}, true)
		m := enc.MarkSegment()
		for i := range nRects {
			enc.FillRect(geom.RectF{X: float64(x + float32(i*4)), Y: float64(y), W: float64(w), H: float64(h)}, [4]float32{}, color, 0, scene.KindRect, scene.BucketUnified)
		}
		enc.FinishSegment(m, id, x, y, false, d)
	}

	// Base scene: segments 10 (5 items) and 20 (3 items).
	b := surf.AcquireCommit()
	b.Gen = 1
	b.LayoutWidth, b.LayoutHeight, b.Scale = 800, 600, 1
	b.FullReplace = true
	b.FullDamage = true
	encodeSeg(10, 0, 0, 20, 20, 5, [4]float32{1, 0, 0, 1}, b.AcquireDelta(10))
	encodeSeg(20, 0, 30, 20, 20, 3, [4]float32{0, 1, 0, 1}, b.AcquireDelta(20))
	surf.PublishCommit(b)
	if rendered, err := surf.StepFrame(0, time.Millisecond); err != nil || !rendered {
		t.Fatalf("frame 1 failed: %v", err)
	}
	ws := surf.WorkScene()
	if len(ws.Items) != 8 || !ws.FullPoolDirty {
		t.Fatalf("frame 1: len=%d fullDirty=%v", len(ws.Items), ws.FullPoolDirty)
	}

	// Tail append (portal mount) + in-place prefix patch on segment 10.
	b = surf.AcquireCommit()
	b.Gen = 2
	b.OrderChanged = true
	b.HasExplicitDamage = true
	b.DamageRects = append(b.DamageRects, geom.RectF{X: 100, Y: 100, W: 60, H: 40})
	b.Order = append(b.Order, OrderEntry{ID: 10, BaseClip: scene.ClipNone}, OrderEntry{ID: 20, BaseClip: scene.ClipNone}, OrderEntry{ID: 30, BaseClip: scene.ClipNone})
	encodeSeg(10, 0, 0, 20, 20, 5, [4]float32{0.5, 0.5, 0.5, 1}, b.AcquireDelta(10))
	encodeSeg(30, 100, 100, 30, 30, 2, [4]float32{0, 0, 1, 1}, b.AcquireDelta(30))
	surf.PublishCommit(b)
	if rendered, err := surf.StepFrame(0, 2*time.Millisecond); err != nil || !rendered {
		t.Fatalf("frame 2 failed: %v", err)
	}
	if ws.FullPoolDirty || len(ws.Items) != 10 {
		t.Fatalf("expected tail append without FullPoolDirty: fullDirty=%v len=%d", ws.FullPoolDirty, len(ws.Items))
	}
	if ws.Items[0].Color0 != ([4]float32{0.5, 0.5, 0.5, 1}) || ws.Items[8].Color0 != ([4]float32{0, 0, 1, 1}) {
		t.Fatalf("unexpected item colors after prefix patch + tail append: %+v %+v", ws.Items[0].Color0, ws.Items[8].Color0)
	}

	// Tail truncate (portal unmount) truncates back to 8 items, marks FullPoolDirty for L0 pool shrink sync, and marks old tail damage.
	surf.dirty.CommitAndResolve(0, nil)
	b = surf.AcquireCommit()
	b.Gen = 3
	b.OrderChanged = true
	b.HasExplicitDamage = true
	b.Deletes = append(b.Deletes, 30)
	b.Order = append(b.Order, OrderEntry{ID: 10, BaseClip: scene.ClipNone}, OrderEntry{ID: 20, BaseClip: scene.ClipNone})
	surf.PublishCommit(b)
	if rendered, err := surf.StepFrame(0, 3*time.Millisecond); err != nil || !rendered {
		t.Fatalf("frame 3 failed: %v", err)
	}
	if !ws.FullPoolDirty || len(ws.Items) != 8 || len(ws.DirtyRects) == 0 {
		t.Fatalf("expected tail truncate with FullPoolDirty and tail damage: fullDirty=%v len=%d dmg=%+v", ws.FullPoolDirty, len(ws.Items), ws.DirtyRects)
	}
}

func TestSceneStoreMidOrderGrowthExactDamageAndInPlaceResize(t *testing.T) {
	surf := NewSurface(&software.Renderer{}, 800, 600, 1)
	enc := NewEncoder()
	snap := &FrameSnapshot{}
	encodeSeg := func(id SegmentID, x, y float32, nItems int, col [4]float32, d *SegmentDelta) {
		enc.Begin(snap, 1, 800, 600, 1, [4]float32{0, 0, 0, 1}, true)
		mark := enc.MarkSegment()
		for i := range nItems {
			enc.FillRect(geom.RectF{X: float64(x + float32(i)*12), Y: float64(y), W: 10, H: 10}, [4]float32{}, col, 0, scene.KindRect, scene.BucketUnified)
		}
		enc.FinishSegment(mark, id, x, y, false, d)
	}

	// Frame 1: Seg10 (left), Seg20 (middle chart), Seg30 (right untouched table at X=600).
	b := surf.AcquireCommit()
	b.Gen = 1
	b.LayoutWidth, b.LayoutHeight, b.Scale = 800, 600, 1
	b.FullReplace = true
	b.FullDamage = true
	b.Order = []OrderEntry{{ID: 10, BaseClip: scene.ClipNone}, {ID: 20, BaseClip: scene.ClipNone}, {ID: 30, BaseClip: scene.ClipNone}}
	encodeSeg(10, 10, 10, 1, [4]float32{1, 0, 0, 1}, b.AcquireDelta(10))
	encodeSeg(20, 100, 100, 2, [4]float32{0, 1, 0, 1}, b.AcquireDelta(20))
	encodeSeg(30, 600, 400, 3, [4]float32{0, 0, 1, 1}, b.AcquireDelta(30))
	surf.PublishCommit(b)
	if rendered, err := surf.StepFrame(0, time.Millisecond); err != nil || !rendered {
		t.Fatalf("frame 1 failed: %v", err)
	}

	// Frame 2: Middle Seg20 grows from 2 -> 4 items; Seg30 is re-emitted unchanged
	// (identical items/bounds, simulating Case B flushChrome on unchanged trailing chrome).
	// Only Seg20's bounds should be marked dirty; Seg30 at X=600 must NOT be damaged.
	b = surf.AcquireCommit()
	b.Gen = 2
	b.LayoutWidth, b.LayoutHeight, b.Scale = 800, 600, 1
	b.OrderChanged = true
	b.HasExplicitDamage = true
	b.Order = []OrderEntry{{ID: 10, BaseClip: scene.ClipNone}, {ID: 20, BaseClip: scene.ClipNone}, {ID: 30, BaseClip: scene.ClipNone}}
	d20 := b.AcquireDelta(20)
	encodeSeg(20, 100, 100, 4, [4]float32{0, 1, 0, 1}, d20)
	d20.LocalDamage = []geom.RectF{{X: 100, Y: 100, W: 50, H: 10}}
	encodeSeg(30, 600, 400, 3, [4]float32{0, 0, 1, 1}, b.AcquireDelta(30))
	surf.PublishCommit(b)
	if rendered, err := surf.StepFrame(0, 2*time.Millisecond); err != nil || !rendered {
		t.Fatalf("frame 2 failed: %v", err)
	}
	ws := surf.WorkScene()
	if len(ws.DirtyRects) == 0 {
		t.Fatal("frame 2 expected partial dirty rects on WorkScene, got none")
	}
	for _, r := range ws.DirtyRects {
		if r.X >= 500 || r.Y >= 300 {
			t.Fatalf("untouched trailing Seg30 falsely marked dirty: %+v (all=%+v)", r, ws.DirtyRects)
		}
	}

	// Frame 3: In-place patch with new LayoutWidth/LayoutHeight updates WorkScene layout dims.
	b = surf.AcquireCommit()
	b.Gen = 3
	b.LayoutWidth, b.LayoutHeight, b.Scale = 1024, 720, 1
	b.HasExplicitDamage = true
	d10 := b.AcquireDelta(10)
	encodeSeg(10, 10, 10, 1, [4]float32{0.5, 0.5, 0.5, 1}, d10)
	d10.LocalDamage = []geom.RectF{{X: 10, Y: 10, W: 10, H: 10}}
	surf.PublishCommit(b)
	if rendered, err := surf.StepFrame(0, 3*time.Millisecond); err != nil || !rendered {
		t.Fatalf("frame 3 failed: %v", err)
	}
	if ws.LayoutWidth != 1024 || ws.LayoutHeight != 720 {
		t.Fatalf("in-place fast path failed to update WorkScene layout dims: got %.0fx%.0f, want 1024x720", ws.LayoutWidth, ws.LayoutHeight)
	}
}
