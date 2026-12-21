package rt

import (
	"math"
	"sync"
	"testing"
	"time"

	"ekesti.dev/etch/gfx/geom"
	"ekesti.dev/etch/internal/gfx/scene"
	"ekesti.dev/etch/internal/os/content"
	"ekesti.dev/etch/internal/os/input"
	"ekesti.dev/etch/internal/rt/hit"
	"ekesti.dev/etch/motion"
)

func TestSpanIDPreservationAcrossMaterialize(t *testing.T) {
	store := &SceneStore{}
	work := &scene.GPUScene{}
	meta := &SceneMeta{}
	dirty := &DirtyGrid{}
	dirty.Resize(800, 600)

	enc := NewEncoder()
	txn := store.BeginTxn(nil)
	txn.Gen = 1
	txn.LayoutWidth, txn.LayoutHeight, txn.Scale = 800, 600, 1
	txn.FullReplace, txn.HasExplicitDamage = true, true
	txn.Order = []OrderEntry{{ID: 10, BaseClip: scene.ClipNone}, {ID: 20, BaseClip: scene.ClipNone}}
	enc.BeginScene(txn, true)
	for _, s := range []struct {
		id  SegmentID
		col [4]float32
		x   float64
	}{
		{10, [4]float32{1, 0, 0, 1}, 10},
		{20, [4]float32{0, 1, 0, 1}, 200},
	} {
		enc.PushLayer(scene.LayerOp{Kind: scene.LayerOpPush, Opacity: 0.9, Bounds: geom.RectF{X: s.x, Y: 10, W: 100, H: 60}})
		enc.FillRect(geom.RectF{X: s.x + 4, Y: 14, W: 40, H: 20}, [4]float32{}, s.col, 0, scene.KindRect, scene.BucketUnified)
		enc.PopLayer()
		enc.CommitSegment(s.id, 0, 0, false, false, nil)
	}
	enc.EndScene()
	store.ApplyTxn(txn, work, meta, nil, nil, dirty, false)

	if len(work.Spans) < 3 || len(work.Bounds) < 2 {
		t.Fatalf("expected >= 3 spans across 2 layer segments, got spans=%d bounds=%d", len(work.Spans), len(work.Bounds))
	}
	// Verify every item's CullBounds.SpanID references its actual span (not zeroed or overwritten by SpanStart==0 assumptions).
	for i := range work.Items {
		sid := work.Bounds[i].SpanID
		if sid == 0 || int(sid) >= len(work.Spans) {
			t.Fatalf("item %d invalid SpanID=%d (len(Spans)=%d)", i, sid, len(work.Spans))
		}
		sp := work.Spans[sid]
		if uint32(i) < sp.FirstItem || uint32(i) >= sp.FirstItem+sp.ItemCount {
			t.Fatalf("item %d outside SpanID=%d range [%d, %d)", i, sid, sp.FirstItem, sp.FirstItem+sp.ItemCount)
		}
	}

	// Reorder [20, 10] -> materialization must rebase all SpanIDs cleanly in single pass.
	tReorder := store.BeginTxn(nil)
	tReorder.Gen = 2
	tReorder.LayoutWidth, tReorder.LayoutHeight, tReorder.Scale = 800, 600, 1
	tReorder.HasExplicitDamage = true
	tReorder.Order = []OrderEntry{{ID: 20, BaseClip: scene.ClipNone}, {ID: 10, BaseClip: scene.ClipNone}}
	store.ApplyTxn(tReorder, work, meta, nil, nil, dirty, false)
	for i := range work.Items {
		sid := work.Bounds[i].SpanID
		if sid == 0 || int(sid) >= len(work.Spans) {
			t.Fatalf("post-reorder item %d invalid SpanID=%d", i, sid)
		}
		sp := work.Spans[sid]
		if uint32(i) < sp.FirstItem || uint32(i) >= sp.FirstItem+sp.ItemCount {
			t.Fatalf("post-reorder item %d outside SpanID=%d range [%d, %d)", i, sid, sp.FirstItem, sp.FirstItem+sp.ItemCount)
		}
	}
}

func TestBaseXFRetargetUntouchedGeomAndProjectedDamage(t *testing.T) {
	store := &SceneStore{}
	work := &scene.GPUScene{}
	meta := &SceneMeta{}
	dirty := &DirtyGrid{}
	dirty.Resize(800, 600)

	sharedXFs := []scene.TransformGPU{
		scene.TransformGPUFrom2D(scene.IdentityTransform(), 1, false),
		scene.TransformGPUFrom2D(scene.Transform2D{1, 0, 0, 1, 120, 60}, 1, false),
	}
	sharedNodes := []TransformNode{
		{Local2D: scene.IdentityTransform()},
		{Parent: 0, Local2D: scene.Transform2D{1, 0, 0, 1, 120, 60}},
	}

	enc := NewEncoder()
	t1 := store.BeginTxn(nil)
	t1.Gen = 1
	t1.LayoutWidth, t1.LayoutHeight, t1.Scale = 800, 600, 1
	t1.FullReplace, t1.HasExplicitDamage, t1.HasSharedXFs = true, true, true
	t1.Transforms = append([]scene.TransformGPU(nil), sharedXFs...)
	t1.TransformNodes = append([]TransformNode(nil), sharedNodes...)
	t1.Order = []OrderEntry{{ID: 1, BaseXF: 0, BaseClip: scene.ClipNone}}
	enc.BeginScene(t1, false)
	enc.FillRect(geom.RectF{X: 20, Y: 30, W: 80, H: 40}, [4]float32{}, [4]float32{0.3, 0.5, 0.9, 1}, 0, scene.KindRect, scene.BucketUnified)
	enc.CommitSegment(1, 20, 30, false, false, nil)
	enc.EndScene()
	store.ApplyTxn(t1, work, meta, nil, nil, dirty, false)
	origGeom := work.Items[0].Geom

	// Retarget OrderEntry BaseXF 0 -> 1 (+120, +60) -> item Geom stays untouched while XFFlags rebases to slot 1.
	dirty.Commit()
	t2 := store.BeginTxn(nil)
	t2.Gen = 2
	t2.LayoutWidth, t2.LayoutHeight, t2.Scale = 800, 600, 1
	t2.HasExplicitDamage, t2.HasSharedXFs = true, true
	t2.Transforms = append([]scene.TransformGPU(nil), sharedXFs...)
	t2.TransformNodes = append([]TransformNode(nil), sharedNodes...)
	t2.Order = []OrderEntry{{ID: 1, BaseXF: 1, BaseClip: scene.ClipNone}}
	store.ApplyTxn(t2, work, meta, nil, nil, dirty, false)
	store.FlushLocalDamage(work, dirty)
	if work.Items[0].Geom != origGeom {
		t.Fatalf("expected item Geom immutable across OrderEntry BaseXF change, got %v want %v", work.Items[0].Geom, origGeom)
	}
	xf, _ := scene.UnpackXFFlags(work.Items[0].XFFlags)
	if xf != 1 || work.Transforms[xf].H[0][3] != 120 || work.Transforms[xf].H[1][3] != 60 {
		t.Fatalf("expected BaseXF translation (120, 60) at slot 1, got xf=%d tx=%v ty=%v", xf, work.Transforms[xf].H[0][3], work.Transforms[xf].H[1][3])
	}
	rects, _, full := dirty.Resolve(1, nil)
	if full || len(rects) == 0 {
		t.Fatalf("expected partial projected world damage on BaseXF change, got full=%v len=%d", full, len(rects))
	}
}

func TestMetricCompactionGuardAndTailTruncFullPoolDirty(t *testing.T) {
	store := &SceneStore{}
	work := &scene.GPUScene{}
	meta := &SceneMeta{}
	dirty := &DirtyGrid{}
	dirty.Resize(800, 600)

	// Push 60,000+ unique GlyphMetrics across segments so compaction triggers before 0xFFFF overflow.
	enc := NewEncoder()
	t1 := store.BeginTxn(nil)
	t1.Gen = 1
	t1.LayoutWidth, t1.LayoutHeight, t1.Scale = 800, 600, 1
	t1.FullReplace, t1.HasExplicitDamage = true, true
	t1.Order = []OrderEntry{{ID: 1, BaseClip: scene.ClipNone}, {ID: 2, BaseClip: scene.ClipNone}}
	enc.BeginScene(t1, true)
	for i := range 60050 {
		enc.ResolveGlyphMetric(scene.GlyphMetric{W: float32(i + 1)})
	}
	enc.EmitGlyphRun([]scene.GlyphPosInput{{MetricIdx: 60049}}, 0, 0, [4]float32{1, 1, 1, 1}, 0, scene.BucketUnified)
	enc.CommitSegment(1, 0, 0, false, false, nil)
	enc.FillRect(geom.RectF{X: 10, Y: 10, W: 20, H: 20}, [4]float32{}, [4]float32{1, 1, 1, 1}, 0, scene.KindRect, scene.BucketUnified)
	enc.CommitSegment(2, 0, 0, false, false, nil)
	enc.EndScene()
	store.ApplyTxn(t1, work, meta, nil, nil, dirty, false)

	// Second txn drops segment 2 (tail truncation) and sends CurveTableEpoch -> FullPoolDirty must be set.
	t2 := store.BeginTxn(nil)
	t2.Gen = 2
	t2.LayoutWidth, t2.LayoutHeight, t2.Scale = 800, 600, 1
	t2.HasExplicitDamage, t2.HasCurveTable, t2.CurveTableEpoch = true, true, 1
	t2.Order = []OrderEntry{{ID: 1, BaseClip: scene.ClipNone}}
	t2.Deletes = []SegmentID{2}
	store.ApplyTxn(t2, work, meta, nil, nil, dirty, false)
	if !work.FullPoolDirty {
		t.Fatalf("expected tail truncation to set FullPoolDirty=true")
	}
	if store.curveTableEpoch != 1 {
		t.Fatalf("expected CurveTableEpoch=1 recorded on store, got %d", store.curveTableEpoch)
	}
}

func TestDynamicScopeSuppressesSpeculativeClipAndOpaque(t *testing.T) {
	var dynItem, stItem ItemHandle
	work1, _ := testBuildScene(1, 800, 600, 1, [4]float32{0, 0, 0, 1}, true, func(enc *Encoder) {
		enc.PushClipRect([4]float32{10, 10, 200, 200}, [4]float32{}, 0)
		// Dynamic scope boundary prevents collapsing/unwinding into an ancestor clip pushed at a shallower dynamicXFDepth.
		enc.PushDynamicScope(true, false)
		dynItem = enc.FillRect(geom.RectF{X: 20, Y: 20, W: 50, H: 50}, [4]float32{}, [4]float32{0.2, 0.3, 0.4, 1}, 0, scene.KindRect, scene.BucketUnified)
		enc.PopDynamicScope(true, false)

		// Static scope afterwards collapses strictly inside axis-rect clip cleanly.
		stItem = enc.FillRect(geom.RectF{X: 30, Y: 30, W: 50, H: 50}, [4]float32{}, [4]float32{0.2, 0.3, 0.4, 1}, 0, scene.KindRect, scene.BucketUnified)
		enc.PopClip()
	})

	if work1.Items[dynItem.Slot].ClipIdx < 0 {
		t.Fatalf("expected dynamic scope item to keep explicit ClipIdx, got %d", work1.Items[dynItem.Slot].ClipIdx)
	}
	if _, fl := scene.UnpackXFFlags(work1.Items[dynItem.Slot].XFFlags); fl&scene.FlagOpaqueRect == 0 {
		t.Fatalf("expected dynamic scope opaque rect to preserve FlagOpaqueRect for live Early-Z gating, flags=%v", fl)
	}
	if work1.Items[stItem.Slot].ClipIdx != -1 {
		t.Fatalf("expected static strictly-inside item to collapse ClipIdx=-1, got %d", work1.Items[stItem.Slot].ClipIdx)
	}

	// Same-xfIdx + same-dynXFDepth plain inner ClipRect inside a scroll transform unwinds to the outer world-space scroll clip.
	var scrollClip, roundClip int32
	var innerRow, roundedRow ItemHandle
	work2, _ := testBuildScene(2, 800, 600, 1, [4]float32{0, 0, 0, 1}, true, func(enc *Encoder) {
		scrollClip = enc.PushClipRect([4]float32{0, 0, 600, 500}, [4]float32{}, 0)
		enc.PushLocalTransform2D(scene.IdentityTransform(), false)
		enc.PushDynamicScope(true, false)
		enc.PushClipRect([4]float32{10, 10, 400, 300}, [4]float32{}, 0)
		innerRow = enc.FillRect(geom.RectF{X: 20, Y: 20, W: 200, H: 40}, [4]float32{}, [4]float32{0.1, 0.2, 0.3, 1}, 0, scene.KindRect, scene.BucketUnified)
		enc.PopClip()

		// Never unwind past a rounded parent clip (Radii != 0).
		roundClip = enc.PushClipRect([4]float32{10, 10, 400, 300}, [4]float32{12, 12, 12, 12}, uint32(scene.ClipFlagUniform))
		enc.PushClipRect([4]float32{10, 10, 400, 300}, [4]float32{}, 0)
		roundedRow = enc.FillRect(geom.RectF{X: 20, Y: 20, W: 200, H: 40}, [4]float32{}, [4]float32{0.1, 0.2, 0.3, 1}, 0, scene.KindRect, scene.BucketUnified)
		enc.PopClip()
		enc.PopClip()
		enc.PopDynamicScope(true, false)
		enc.PopTransform()
		enc.PopClip()
	})
	if work2.Items[innerRow.Slot].ClipIdx != scrollClip {
		t.Fatalf("expected inner scroll-space row to unwind to outer world-space scrollClip=%d, got %d", scrollClip, work2.Items[innerRow.Slot].ClipIdx)
	}
	if _, fl := scene.UnpackXFFlags(work2.Items[innerRow.Slot].XFFlags); fl&scene.FlagOpaqueRect == 0 {
		t.Fatalf("expected scroll-space row to preserve FlagOpaqueRect, flags=%v", fl)
	}
	if work2.Items[roundedRow.Slot].ClipIdx != roundClip {
		t.Fatalf("expected row inside rounded card + plain clip to stop at roundClip=%d, got %d", roundClip, work2.Items[roundedRow.Slot].ClipIdx)
	}
}

func TestAncestorRelativeFLIPMidFlightRetargetAndNested(t *testing.T) {
	bank := NewChannelBank()
	scrollCh := bank.Create(ChanScroll, 0)

	// 1. Ancestor scroll change (RelRect unchanged) must NOT spawn FLIP flight even when window Rect changes.
	w1, m1 := testBuildScene(1, 800, 600, 1, [4]float32{0, 0, 0, 1}, true, func(enc *Encoder) {
		sxf1 := enc.PushLocalTransform2D(scene.Transform2D{1, 0, 0, 1, 0, 0}, true)
		enc.BindChannel(ChannelBind{TargetKind: TargetTransform2D, ChannelY: scrollCh, TargetSlot: uint32(sxf1), AxisY: -1, Bounds: geom.RectF{W: 800, H: 600}})
		cxf1 := enc.PushLocalTransform2D(scene.IdentityTransform(), false)
		enc.AddAnimNode(AnimNode{
			Key: 501, ParentKey: 77, Flags: AnimFlagPos, TransformSlot: cxf1, ParentXF: sxf1,
			RelRect: geom.RectF{X: 16, Y: 40, W: 100, H: 32},
			Rect:    geom.RectF{X: 16, Y: 40, W: 100, H: 32},
		})
		enc.PopTransform()
		enc.PopTransform()
	})
	bank.InstallMeta(m1, w1)

	w2, m2 := testBuildScene(2, 800, 600, 1, [4]float32{0, 0, 0, 1}, true, func(enc *Encoder) {
		sxf2 := enc.PushLocalTransform2D(scene.Transform2D{1, 0, 0, 1, 0, 0}, true)
		enc.BindChannel(ChannelBind{TargetKind: TargetTransform2D, ChannelY: scrollCh, TargetSlot: uint32(sxf2), AxisY: -1, Bounds: geom.RectF{W: 800, H: 600}})
		cxf2 := enc.PushLocalTransform2D(scene.IdentityTransform(), false)
		// Simulate viewport/scroll shift in absolute Rect while RelRect is identical!
		enc.AddAnimNode(AnimNode{
			Key: 501, ParentKey: 77, Flags: AnimFlagPos, TransformSlot: cxf2, ParentXF: sxf2,
			RelRect: geom.RectF{X: 16, Y: 40, W: 100, H: 32},
			Rect:    geom.RectF{X: 16, Y: -60, W: 100, H: 32},
		})
		enc.PopTransform()
		enc.PopTransform()
	})
	bank.InstallMeta(m2, w2)
	if bank.ActiveAnimLeaseCount() != 0 {
		t.Fatalf("expected 0 FLIP spawns when ancestor-relative rect is unchanged, got %d", bank.ActiveAnimLeaseCount())
	}

	// 2. Move Key=501 X: 16 -> 216, step mid-flight, then retarget 216 -> 60 and verify velocity continuity.
	w3, m3 := testBuildScene(3, 800, 600, 1, [4]float32{0, 0, 0, 1}, true, func(enc *Encoder) {
		pxf3 := enc.PushLocalTransform2D(scene.IdentityTransform(), false)
		enc.AddAnimNode(AnimNode{
			Key: 77, Flags: AnimFlagPos, TransformSlot: pxf3,
			RelRect: geom.RectF{X: 10, Y: 0, W: 300, H: 200}, Rect: geom.RectF{X: 10, Y: 0, W: 300, H: 200},
		})
		cxf3 := enc.PushLocalTransform2D(scene.IdentityTransform(), false)
		enc.AddAnimNode(AnimNode{
			Key: 501, ParentKey: 77, Flags: AnimFlagPos, TransformSlot: cxf3, ParentXF: pxf3,
			RelRect: geom.RectF{X: 216, Y: 40, W: 100, H: 32},
			Rect:    geom.RectF{X: 226, Y: 40, W: 100, H: 32},
		})
		enc.PopTransform()
		enc.PopTransform()
	})
	bank.InstallMeta(m3, w3)
	for range 4 {
		bank.StepAll(8*time.Millisecond, false)
	}
	var midVelX float64
	if pl := bank.findPropLeaseLocked(501, animPropPosX); pl != nil {
		midVelX = pl.spring.Velocity()
	}
	if midVelX == 0 {
		t.Fatalf("expected non-zero mid-flight FLIP velocity")
	}

	var pxf4, cxf4 uint16
	work4, m4 := testBuildScene(4, 800, 600, 1, [4]float32{0, 0, 0, 1}, true, func(enc *Encoder) {
		pxf4 = enc.PushLocalTransform2D(scene.IdentityTransform(), false)
		enc.AddAnimNode(AnimNode{
			Key: 77, Flags: AnimFlagPos, TransformSlot: pxf4,
			RelRect: geom.RectF{X: 40, Y: 0, W: 300, H: 200}, Rect: geom.RectF{X: 40, Y: 0, W: 300, H: 200},
		})
		cxf4 = enc.PushLocalTransform2D(scene.IdentityTransform(), false)
		enc.AddAnimNode(AnimNode{
			Key: 501, ParentKey: 77, Flags: AnimFlagPos, TransformSlot: cxf4, ParentXF: pxf4,
			RelRect: geom.RectF{X: 60, Y: 40, W: 100, H: 32},
			Rect:    geom.RectF{X: 100, Y: 40, W: 100, H: 32},
		})
		enc.PopTransform()
		enc.PopTransform()
	})
	bank.InstallMeta(m4, work4)
	var retargetVelX float64
	if pl := bank.findPropLeaseLocked(501, animPropPosX); pl != nil {
		retargetVelX = pl.spring.Velocity()
	}
	if retargetVelX != midVelX {
		t.Fatalf("expected mid-flight FLIP retarget to preserve velocity (%v != %v)", retargetVelX, midVelX)
	}
	// Verify parent + child FLIP compose down to cxf4 world transform cleanly.
	bank.applyMetaToScene(m4, work4, nil, true)
	if work4.Transforms[pxf4].H[0][3] >= 0 || work4.Transforms[cxf4].H[0][3] == 0 {
		t.Fatalf("expected nested parent+child FLIP composition, parentTx=%v childTx=%v", work4.Transforms[pxf4].H[0][3], work4.Transforms[cxf4].H[0][3])
	}
}

func TestHierarchicalTransformScaleYAndLiveDamage(t *testing.T) {
	bank := NewChannelBank()
	parCh := bank.Create(ChanConst, 25)
	syCh := bank.Create(ChanConst, 2.0)

	var cxf uint16
	work, meta := testBuildScene(1, 800, 600, 1, [4]float32{0, 0, 0, 1}, true, func(enc *Encoder) {
		pxf := enc.PushLocalTransform2D(scene.Transform2D{2, 0, 0, 1, 0, 0}, false)
		enc.BindChannel(ChannelBind{TargetKind: TargetTransform2D, Channel: parCh, TargetSlot: uint32(pxf), BaseTransform: scene.Transform2D{2, 0, 0, 1, 0, 0}, AxisX: 1})
		cxf = enc.PushLocalTransform2D(scene.Transform2D{1, 0, 0, 1, 10, 5}, true)
		enc.BindChannel(ChannelBind{
			TargetKind: TargetTransform2D, ChannelScaleY: syCh, TargetSlot: uint32(cxf), ParentXF: pxf,
			BaseTransform: scene.Transform2D{1, 0, 0, 1, 10, 5}, HasScale: true, ScaleSpan: 1,
			Bounds: geom.RectF{X: 0, Y: 0, W: 50, H: 20},
		})
		enc.PopTransform()
		enc.PopTransform()
	})

	grid := &DirtyGrid{}
	grid.Resize(800, 600)
	mut, _ := bank.applyMetaToScene(meta, work, grid, true)
	if mut == 0 {
		t.Fatalf("expected transform mutations")
	}
	// Parent has sx=2, tx=25; Child has local sy=2, tx=10, ty=5 -> composed sx=2, sy=2, tx=45, ty=5.
	got := work.Transforms[cxf]
	if math.Abs(float64(got.H[0][0]-2)) > 1e-4 || math.Abs(float64(got.H[1][1]-2)) > 1e-4 ||
		math.Abs(float64(got.H[0][3]-45)) > 1e-4 || math.Abs(float64(got.H[1][3]-5)) > 1e-4 {
		t.Fatalf("unexpected hierarchical TransformGPU H=%v", got.H)
	}
	grid.Commit()
	bank.Set(syCh, 3.0)
	bank.applyMetaToScene(meta, work, grid, true)
	rects, _, full := grid.Resolve(1, nil)
	if full || len(rects) == 0 {
		t.Fatalf("expected live world-projected damage on child transform mutation, full=%v len=%d", full, len(rects))
	}
}

func TestLosslessQueuesFreeIDsDualScrollAndConcurrentRead(t *testing.T) {
	mr := &mockRenderer{bufferAge: 1}
	surf := NewSurface(mr, 800, 600, 1)

	// 1. Burst >64 commits without StepFrame must deliver all 80 commits FIFO cleanly.
	for i := 1; i <= 80; i++ {
		testCommitSurface(surf, SegmentID(i), uint64(i), 800, 600, 1, [4]float32{0, 0, 0, 1}, true, func(enc *Encoder) {
			enc.FillRect(geom.RectF{X: float64(i), Y: 10, W: 20, H: 20}, [4]float32{}, [4]float32{1, 1, 1, 1}, 0, scene.KindRect, scene.BucketUnified)
		})
	}
	if _, err := surf.StepFrame(16*time.Millisecond, 16*time.Millisecond); err != nil {
		t.Fatalf("burst StepFrame err=%v", err)
	}
	if surf.WorkScene().SnapGen != 80 {
		t.Fatalf("expected final SnapGen=80 after lossless 80-commit burst, got %d", surf.WorkScene().SnapGen)
	}

	// 2. Burst >1024 direct SetChannel writes apply synchronously and losslessly.
	chX := surf.CreateChannel(ChanScroll, 0)
	chY := surf.CreateChannel(ChanScroll, 0)
	surf.ConfigureScroll(chX, motion.ScrollSpec{MaxOffset: 1000, ViewportSize: 800})
	surf.ConfigureScroll(chY, motion.ScrollSpec{MaxOffset: 1000, ViewportSize: 600})
	chT := surf.CreateChannel(ChanConst, 0)
	for i := 1; i <= 1200; i++ {
		if !surf.SetChannel(chT, float32(i)) {
			t.Fatalf("SetChannel(%d) returned false", i)
		}
	}
	if v, ok := surf.bank.Value(chT); !ok || v != 1200 {
		t.Fatalf("expected immediate synchronous SetChannel value 1200, got %v ok=%v", v, ok)
	}
	if _, err := surf.StepFrame(16*time.Millisecond, 32*time.Millisecond); err != nil {
		t.Fatalf("cmd burst StepFrame err=%v", err)
	}

	// 3. Dual-axis diagonal PointerScroll updates BOTH ScrollChX and ScrollChY.
	testCommitSurface(surf, 81, 81, 800, 600, 1, [4]float32{0, 0, 0, 1}, true, func(enc *Encoder) {
		enc.AddHit(hit.Region{NodeID: 7, Gen: 1, Bounds: geom.RectF{W: 800, H: 600}, ScrollChX: uint32(chX), ScrollChY: uint32(chY)})
	})
	surf.StepFrame(16*time.Millisecond, 48*time.Millisecond)
	surf.HandleEvent(input.SurfaceEvent{Kind: input.PointerScroll, X: 100, Y: 100, DX: 15, DY: 25, Precise: true, ScrollPhase: input.ScrollPhaseChanged}, 64*time.Millisecond)
	surf.StepFrame(16*time.Millisecond, 64*time.Millisecond)
	if vx, okX := surf.bank.Value(chX); !okX || vx == 0 {
		t.Fatalf("expected diagonal scroll to mutate ScrollChX, got %v ok=%v", vx, okX)
	}
	if vy, okY := surf.bank.Value(chY); !okY || vy == 0 {
		t.Fatalf("expected diagonal scroll to mutate ScrollChY, got %v ok=%v", vy, okY)
	}

	// 4. Concurrent freeIDs churn vs synchronous ProjectNodeRect / WorldToLocalNode + StepFrame under -race.
	var wg sync.WaitGroup
	wg.Add(2)
	go func() {
		defer wg.Done()
		for i := range 200 {
			c := surf.CreateChannel(ChanConst, float32(i))
			surf.ReleaseChannel(c)
		}
	}()
	go func() {
		defer wg.Done()
		for i := range 20 {
			surf.StepFrame(8*time.Millisecond, time.Duration(80+i*8)*time.Millisecond)
			_, _ = surf.ProjectNodeRect(7, 1, geom.RectF{W: 10, H: 10})
			_, _, _ = surf.WorldToLocalNode(7, 20, 30)
		}
	}()
	wg.Wait()
}

func TestStationaryHoverRefreshAndConcentricHitSlopExplicitZ(t *testing.T) {
	mr := &mockRenderer{bufferAge: 1}
	surf := NewSurface(mr, 400, 400, 1)
	moveCh := surf.CreateChannel(ChanConst, 0)

	testCommitSurface(surf, 1, 1, 400, 400, 1, [4]float32{0, 0, 0, 1}, true, func(enc *Encoder) {
		xf := enc.PushLocalTransform2D(scene.IdentityTransform(), false)
		enc.BindChannel(ChannelBind{TargetKind: TargetTransform2D, Channel: moveCh, TargetSlot: uint32(xf), BaseTransform: scene.IdentityTransform(), AxisX: 1})
		item := enc.FillRect(geom.RectF{X: 100, Y: 10, W: 80, H: 40}, [4]float32{}, [4]float32{0.1, 0.1, 0.1, 1}, 0, scene.KindRect, scene.BucketUnified)
		enc.AddHit(hit.Region{
			NodeID: 55, Gen: 1, Bounds: geom.RectF{X: 100, Y: 10, W: 80, H: 40},
			Radii: [4]float32{10, 10, 10, 10}, HitSlop: [4]float32{4, 4, 4, 4},
			Flags: hit.FlagHoverable, Cursor: input.CursorPointer,
		})
		testBindHoverColor(enc, item, 55, 1, [4]float32{0.1, 0.1, 0.1, 1}, [4]float32{0.9, 0.2, 0.2, 1}, geom.RectF{X: 100, Y: 10, W: 80, H: 40}, 0, 0)
		enc.PopTransform()
	})
	surf.StepFrame(8*time.Millisecond, 16*time.Millisecond)

	// Place stationary cursor at (50, 30) — initially misses [100..180].
	surf.HandleEvent(input.SurfaceEvent{Kind: input.PointerMove, X: 50, Y: 30}, 20*time.Millisecond)
	surf.StepFrame(8*time.Millisecond, 24*time.Millisecond)
	if surf.WorkScene().Items[0].Color0[0] > 0.5 {
		t.Fatalf("expected unhovered initial color, got %v", surf.WorkScene().Items[0].Color0)
	}

	// Move button via L1 channel by -80px so it slides under stationary cursor (50, 30)!
	surf.SetChannel(moveCh, -80)
	surf.StepFrame(8*time.Millisecond, 32*time.Millisecond)
	if surf.WorkScene().Items[0].Color0[0] < 0.8 {
		t.Fatalf("expected stationary-cursor RefreshHover to trigger hover color, got %v", surf.WorkScene().Items[0].Color0)
	}

	// Verify concentric radii + HitSlop: outer bounding corner (96.5, 6.5) is outside concentric r=14 rounded corner.
	idx := hit.NewIndex()
	idx.Load([]hit.Region{
		{NodeID: 1, Gen: 1, ClipIdx: -1, Bounds: geom.RectF{X: 100, Y: 10, W: 80, H: 40}, Radii: [4]float32{10, 10, 10, 10}, HitSlop: [4]float32{4, 4, 4, 4}, Flags: hit.FlagHoverable | hit.FlagExplicitZ, ZOrder: 1},
		{NodeID: 2, Gen: 1, ClipIdx: -1, Bounds: geom.RectF{X: 100, Y: 10, W: 80, H: 40}, Flags: hit.FlagHoverable, ZOrder: 0},
	})
	if h := idx.HitTest(96.5, 6.5, nil, nil, geom.RectF{W: 400, H: 400}, nil); len(h) != 0 {
		t.Fatalf("expected outer slopped corner (96.5, 6.5) rejected by concentric rounded corner, got %+v", h)
	}
	if h := idx.HitTest(140, 7, nil, nil, geom.RectF{W: 400, H: 400}, nil); len(h) == 0 || h[0].NodeID != 1 {
		t.Fatalf("expected top edge slop (140, 7) to hit NodeID=1 first via FlagExplicitZ, got %+v", h)
	}
}

func TestPacerExecutionCostAndFirstPresentRetry(t *testing.T) {
	mr := &mockRenderer{bufferAge: 1}
	surf := NewSurface(mr, 800, 600, 1)
	ms := &mockDriverSurface{}
	surf.AttachConn(&content.Conn{Surface: ms})
	anim := surf.CreateChannel(ChanSpring, 0)

	testCommitSurface(surf, 1, 1, 800, 600, 1, [4]float32{0, 0, 0, 1}, true, func(enc *Encoder) {
		xf := enc.PushLocalTransform2D(scene.IdentityTransform(), false)
		enc.BindChannel(ChannelBind{TargetKind: TargetTransform2D, Channel: anim, TargetSlot: uint32(xf), BaseTransform: scene.IdentityTransform(), AxisX: 1})
		enc.PopTransform()
	})

	// 1. First frame with mismatched layout size -> !firstPresented must schedule wakeup retry!
	surf2 := NewSurface(&mockRenderer{bufferAge: 1}, 800, 600, 1)
	ms2 := &mockDriverSurface{}
	surf2.AttachConn(&content.Conn{Surface: ms2})
	testCommitSurface(surf2, 2, 2, 400, 300, 1, [4]float32{0, 0, 0, 1}, true, nil)
	req0 := len(ms2.requests)
	if rendered, _ := surf2.StepFrame(16*time.Millisecond, 16*time.Millisecond); rendered {
		t.Fatalf("expected mismatched initial layout to defer present")
	}
	if len(ms2.requests) <= req0 {
		t.Fatalf("expected !firstPresented layout mismatch to schedule retry wakeup")
	}

	// 2. Normal StepFrame records real execution duration (<< 16ms) into Pacer, and steady wakes use FramePaced.
	if rendered, err := surf.StepFrame(16*time.Millisecond, 16*time.Millisecond); err != nil || !rendered {
		t.Fatalf("initial render failed: rendered=%v err=%v", rendered, err)
	}
	surf.pacerMu.Lock()
	p95 := surf.pacer.P95()
	surf.pacerMu.Unlock()
	if p95 >= 5*time.Millisecond {
		t.Fatalf("expected real execution cost in Pacer.P95 (< 5ms), got %v", p95)
	}
	reqBefore := len(ms.requests)
	surf.SetChannel(anim, 10)
	if len(ms.requests) <= reqBefore || ms.requests[len(ms.requests)-1] != input.FramePaced {
		t.Fatalf("expected warm follow-up wake to route through Pacer as FramePaced, got %v", ms.requests[reqBefore:])
	}
}

func TestDirectBorderColorBindAndZeroAlphaBoundsCull(t *testing.T) {
	mr := &mockRenderer{bufferAge: 1}
	surf := NewSurface(mr, 400, 300, 1)
	borderOp := surf.CreateChannel(ChanSpring, 1)
	fillOp := surf.CreateChannel(ChanSpring, 1)

	var borderH, fillH ItemHandle
	testCommitSurface(surf, 1, 1, 400, 300, 1, [4]float32{0, 0, 0, 1}, true, func(enc *Encoder) {
		borderH = enc.FillRectBorderFlags(geom.RectF{X: 10, Y: 10, W: 200, H: 150}, [4]float32{8, 8, 8, 8}, [4]float32{}, 2, [4]float32{0.5, 0.5, 0.5, 1}, 0, scene.KindRect, 0, scene.BucketUnified)
		enc.BindChannel(ChannelBind{TargetKind: TargetBorderColor, Channel: borderOp, ItemSlot: borderH.Slot, ToColor: [4]float32{0.5, 0.5, 0.5, 1}, Bounds: geom.RectF{X: 10, Y: 10, W: 200, H: 150}})

		fillH = enc.FillRect(geom.RectF{X: 0, Y: 0, W: 400, H: 300}, [4]float32{}, [4]float32{0.2, 0.3, 0.4, 1}, 0, scene.KindRect, scene.BucketUnified)
		enc.BindChannel(ChannelBind{TargetKind: TargetParamColor, Channel: fillOp, ItemSlot: fillH.Slot, ToColor: [4]float32{0.2, 0.3, 0.4, 1}, Bounds: geom.RectF{W: 400, H: 300}})
	})
	_, _ = surf.StepFrame(16*time.Millisecond, 16*time.Millisecond)

	// Fade fill to 0.5 -> FlagOpaqueRect must clear while bounds remain active.
	surf.SetChannel(fillOp, 0.5)
	_, _ = surf.StepFrame(16*time.Millisecond, 32*time.Millisecond)
	ws := surf.WorkScene()
	if _, fl := scene.UnpackXFFlags(ws.Items[fillH.Slot].XFFlags); fl&scene.FlagOpaqueRect != 0 {
		t.Fatalf("expected FlagOpaqueRect cleared at alpha=0.5, flags=%v", fl)
	}
	if ws.Bounds[fillH.Slot].LX1 <= ws.Bounds[fillH.Slot].LX0 {
		t.Fatalf("expected non-empty CullBounds at alpha=0.5: %+v", ws.Bounds[fillH.Slot])
	}

	// Fade both border and fill to 0 -> aux=1 (explicit 0 border alpha) and CullBounds collapsed!
	surf.SetChannel(borderOp, 0)
	surf.SetChannel(fillOp, 0)
	_, _ = surf.StepFrame(16*time.Millisecond, 48*time.Millisecond)
	ws = surf.WorkScene()
	if _, _, aux := scene.UnpackItemKind(ws.Items[borderH.Slot].Kind); aux != 1 {
		t.Fatalf("expected border aux=1 at opacity=0, got %d", aux)
	}
	if ws.Bounds[borderH.Slot].LX1 != ws.Bounds[borderH.Slot].LX0 {
		t.Fatalf("expected border-only rect CullBounds collapsed at opacity=0: %+v", ws.Bounds[borderH.Slot])
	}
	if ws.Bounds[fillH.Slot].LX1 != ws.Bounds[fillH.Slot].LX0 {
		t.Fatalf("expected fill rect CullBounds collapsed at opacity=0: %+v", ws.Bounds[fillH.Slot])
	}

	// Restore opacity to 1 -> CullBounds and FlagOpaqueRect restored!
	surf.SetChannel(borderOp, 1)
	surf.SetChannel(fillOp, 1)
	_, _ = surf.StepFrame(16*time.Millisecond, 64*time.Millisecond)
	ws = surf.WorkScene()
	if ws.Bounds[borderH.Slot].LX1 <= ws.Bounds[borderH.Slot].LX0 {
		t.Fatalf("expected border rect CullBounds restored at opacity=1: %+v", ws.Bounds[borderH.Slot])
	}
	if _, fl := scene.UnpackXFFlags(ws.Items[fillH.Slot].XFFlags); fl&scene.FlagOpaqueRect == 0 {
		t.Fatalf("expected FlagOpaqueRect restored at opacity=1, flags=%v", fl)
	}
}

func TestExprDivAndRadiusBorderWidthBinds(t *testing.T) {
	mr := &mockRenderer{bufferAge: 1}
	surf := NewSurface(mr, 400, 300, 1)
	scaleCh := surf.CreateChannel(ChanSpring, 0.25)
	screenRadCh := surf.CreateChannel(ChanSpring, 10)
	localRadCh := surf.CreateChannel(ChanExpr, 40)
	widthCh := surf.CreateChannel(ChanExpr, 4)
	clipHCh := surf.CreateChannel(ChanConst, 150)
	surf.SetExpr(localRadCh, ExprDiv, screenRadCh, scaleCh, 0, 0, 0)
	surf.SetExpr(widthCh, ExprDiv, 0, scaleCh, 0, 1, 0)

	var rectH ItemHandle
	var clipIdx int32
	testCommitSurface(surf, 1, 1, 400, 300, 1, [4]float32{0, 0, 0, 1}, true, func(enc *Encoder) {
		rectH = enc.FillRectBorderFlags(geom.RectF{X: 0, Y: 0, W: 200, H: 150}, [4]float32{40, 40, 40, 40}, [4]float32{0.8, 0.8, 0.8, 1}, 4, [4]float32{0.3, 0.3, 0.3, 1}, 0, scene.KindRect, 0, scene.BucketUnified)
		enc.BindChannel(ChannelBind{TargetKind: TargetItemRadius, Channel: localRadCh, ItemSlot: rectH.Slot, Bounds: geom.RectF{W: 200, H: 150}})
		enc.BindChannel(ChannelBind{TargetKind: TargetBorderWidth, Channel: widthCh, ItemSlot: rectH.Slot, Bounds: geom.RectF{W: 200, H: 150}})
		clipIdx = enc.PushClipRect([4]float32{0, 0, 200, 150}, [4]float32{}, uint32(scene.ClipFlagUniform))
		enc.BindChannel(ChannelBind{TargetKind: TargetClipRadius, Channel: localRadCh, TargetSlot: uint32(clipIdx), FromScalar: [4]float32{1}, Bounds: geom.RectF{W: 200, H: 150}})
		enc.BindChannel(ChannelBind{TargetKind: TargetClipSize, ChannelY: clipHCh, TargetSlot: uint32(clipIdx), FromScalar: [4]float32{0, -2}, Bounds: geom.RectF{W: 200, H: 150}})
		enc.PopClip()
	})
	_, _ = surf.StepFrame(16*time.Millisecond, 16*time.Millisecond)

	surf.SetChannel(scaleCh, 0.5)
	surf.SetChannel(screenRadCh, 8)
	surf.SetChannel(clipHCh, 90)
	_, _ = surf.StepFrame(16*time.Millisecond, 32*time.Millisecond)
	ws := surf.WorkScene()
	if got := ws.Items[rectH.Slot].Extra0; math.Abs(float64(got-16)) > 1e-4 {
		t.Fatalf("TargetItemRadius = %v, want 16", got)
	}
	if got := ws.Items[rectH.Slot].Param[0]; math.Abs(float64(got-2)) > 1e-4 {
		t.Fatalf("TargetBorderWidth = %v, want 2", got)
	}
	if got := ws.Clips[clipIdx].Radii; math.Abs(float64(got[0]-15)) > 1e-4 || ws.Clips[clipIdx].Flags&uint32(scene.ClipFlagAxisRect) != 0 {
		t.Fatalf("TargetClipRadius = %+v flags=%#x, want 15 non-axis", got, ws.Clips[clipIdx].Flags)
	}
	if got := ws.Clips[clipIdx].Rect[3]; math.Abs(float64(got-88)) > 1e-4 {
		t.Fatalf("TargetClipSize height = %v, want 88", got)
	}
}

func TestCurveTableAppendOnlyReusesPrefixAndSyncsTail(t *testing.T) {
	store := &SceneStore{}
	work := &scene.GPUScene{}
	meta := &SceneMeta{}
	dirty := &DirtyGrid{}
	dirty.Resize(800, 600)
	enc := NewEncoder()

	s0 := scene.CurveShapeGPU{}
	s1 := scene.CurveShapeGPU{BBox: [4]float32{0, 0, 10, 10}, SegStart: 0, Counts: 1 << 16}
	s2 := scene.CurveShapeGPU{BBox: [4]float32{0, 0, 20, 20}, SegStart: 1, Counts: 1 << 16}
	s3 := scene.CurveShapeGPU{BBox: [4]float32{0, 0, 30, 30}, SegStart: 2, Counts: 1 << 16}
	seg1 := scene.CurveSegGPU{P0: [2]float32{0, 0}, P1: [2]float32{5, 5}, P2: [2]float32{10, 0}}
	seg2 := scene.CurveSegGPU{P0: [2]float32{0, 0}, P1: [2]float32{10, 10}, P2: [2]float32{20, 0}}
	seg3 := scene.CurveSegGPU{P0: [2]float32{0, 0}, P1: [2]float32{15, 15}, P2: [2]float32{30, 0}}
	b1 := scene.CurveBandGPU{Start: 0, Count: 1}
	b2 := scene.CurveBandGPU{Start: 1, Count: 1}
	b3 := scene.CurveBandGPU{Start: 2, Count: 1}

	// 1. Initial commit establishes curve table with sentinel + s1.
	t1 := store.BeginTxn(nil)
	t1.Gen, t1.LayoutWidth, t1.LayoutHeight, t1.Scale = 1, 800, 600, 1
	t1.FullReplace, t1.HasExplicitDamage = true, true
	t1.Order = []OrderEntry{{ID: 1, BaseClip: scene.ClipNone}, {ID: 2, BaseClip: scene.ClipNone}}
	t1.HasCurveTable, t1.CurveTableEpoch = true, 1
	t1.CurveShapes = []scene.CurveShapeGPU{s0, s1}
	t1.CurveSegs = []scene.CurveSegGPU{seg1}
	t1.CurveBands = []scene.CurveBandGPU{b1}
	t1.CurveIndices = []uint32{0}
	enc.BeginScene(t1, true)
	enc.FillRect(geom.RectF{X: 0, Y: 0, W: 10, H: 10}, [4]float32{}, [4]float32{1, 0, 0, 1}, 0, scene.KindRect, scene.BucketUnified)
	enc.CommitSegment(1, 0, 0, false, false, nil)
	enc.FillRect(geom.RectF{X: 20, Y: 0, W: 10, H: 10}, [4]float32{}, [4]float32{0, 1, 0, 1}, 0, scene.KindRect, scene.BucketUnified)
	enc.CommitSegment(2, 0, 0, false, false, nil)
	enc.EndScene()
	res1 := store.ApplyTxn(t1, work, meta, nil, nil, dirty, false)
	if !res1.FullMaterialize {
		t.Fatalf("expected initial FullMaterialize=true")
	}
	cv1 := work.CurveVersion

	// 2. Append-only curve growth with unchanged order -> in-place fast path, no full materialize.
	t2 := store.BeginTxn(nil)
	t2.Gen, t2.LayoutWidth, t2.LayoutHeight, t2.Scale = 2, 800, 600, 1
	t2.HasExplicitDamage = true
	t2.Order = []OrderEntry{{ID: 1, BaseClip: scene.ClipNone}, {ID: 2, BaseClip: scene.ClipNone}}
	t2.HasCurveTable, t2.CurveTableEpoch = true, 2
	t2.CurveShapes = []scene.CurveShapeGPU{s0, s1, s2}
	t2.CurveSegs = []scene.CurveSegGPU{seg1, seg2}
	t2.CurveBands = []scene.CurveBandGPU{b1, b2}
	t2.CurveIndices = []uint32{0, 1}
	res2 := store.ApplyTxn(t2, work, meta, nil, nil, dirty, false)
	if res2.FullMaterialize || !res2.AnyChange {
		t.Fatalf("append-only curve growth: got FullMaterialize=%v AnyChange=%v, want false, true", res2.FullMaterialize, res2.AnyChange)
	}
	if len(work.CurveShapes) != 3 || work.CurveShapes[2] != s2 || len(work.CurveSegs) != 2 || len(work.CurveBands) != 2 || len(work.CurveIndices) != 2 {
		t.Fatalf("append-only curve tail not synced to work scene: shapes=%d segs=%d bands=%d idx=%d", len(work.CurveShapes), len(work.CurveSegs), len(work.CurveBands), len(work.CurveIndices))
	}
	if work.CurveVersion <= cv1 {
		t.Fatalf("expected CurveVersion bump on append-only growth: got %d, prev %d", work.CurveVersion, cv1)
	}
	cv2 := work.CurveVersion

	// 3. Append-only curve growth + appended segment -> prefix reused (FullMaterialize=false).
	t3 := store.BeginTxn(nil)
	t3.Gen, t3.LayoutWidth, t3.LayoutHeight, t3.Scale = 3, 800, 600, 1
	t3.HasExplicitDamage = true
	t3.Order = []OrderEntry{{ID: 1, BaseClip: scene.ClipNone}, {ID: 2, BaseClip: scene.ClipNone}, {ID: 3, BaseClip: scene.ClipNone}}
	t3.HasCurveTable, t3.CurveTableEpoch = true, 3
	t3.CurveShapes = []scene.CurveShapeGPU{s0, s1, s2, s3}
	t3.CurveSegs = []scene.CurveSegGPU{seg1, seg2, seg3}
	t3.CurveBands = []scene.CurveBandGPU{b1, b2, b3}
	t3.CurveIndices = []uint32{0, 1, 2}
	enc.BeginScene(t3, false)
	enc.FillRect(geom.RectF{X: 40, Y: 0, W: 10, H: 10}, [4]float32{}, [4]float32{0, 0, 1, 1}, 0, scene.KindRect, scene.BucketUnified)
	enc.CommitSegment(3, 0, 0, false, false, nil)
	enc.EndScene()
	res3 := store.ApplyTxn(t3, work, meta, nil, nil, dirty, false)
	if res3.FullMaterialize {
		t.Fatalf("expected prefix reuse on append-only curve growth + appended segment, got FullMaterialize=true")
	}
	if len(work.CurveShapes) != 4 || work.CurveShapes[3] != s3 || work.CurveVersion <= cv2 {
		t.Fatalf("unexpected work curve state after prefix-reused append: shapes=%d ver=%d (prev %d)", len(work.CurveShapes), work.CurveVersion, cv2)
	}

	// 4. Mutating an existing prefix entry must force FullMaterialize=true.
	mutS1 := s1
	mutS1.BBox[2] = 99
	t4 := store.BeginTxn(nil)
	t4.Gen, t4.LayoutWidth, t4.LayoutHeight, t4.Scale = 4, 800, 600, 1
	t4.HasExplicitDamage = true
	t4.Order = []OrderEntry{{ID: 1, BaseClip: scene.ClipNone}, {ID: 2, BaseClip: scene.ClipNone}, {ID: 3, BaseClip: scene.ClipNone}}
	t4.HasCurveTable, t4.CurveTableEpoch = true, 4
	t4.CurveShapes = []scene.CurveShapeGPU{s0, mutS1, s2, s3}
	t4.CurveSegs = []scene.CurveSegGPU{seg1, seg2, seg3}
	t4.CurveBands = []scene.CurveBandGPU{b1, b2, b3}
	t4.CurveIndices = []uint32{0, 1, 2}
	res4 := store.ApplyTxn(t4, work, meta, nil, nil, dirty, false)
	if !res4.FullMaterialize {
		t.Fatalf("expected FullMaterialize=true when existing curve prefix entry mutates")
	}

	// 5. Shrinking/compacting curve table must force FullMaterialize=true.
	t5 := store.BeginTxn(nil)
	t5.Gen, t5.LayoutWidth, t5.LayoutHeight, t5.Scale = 5, 800, 600, 1
	t5.HasExplicitDamage = true
	t5.Order = []OrderEntry{{ID: 1, BaseClip: scene.ClipNone}, {ID: 2, BaseClip: scene.ClipNone}, {ID: 3, BaseClip: scene.ClipNone}}
	t5.HasCurveTable, t5.CurveTableEpoch = true, 5
	t5.CurveShapes = []scene.CurveShapeGPU{s0, mutS1}
	t5.CurveSegs = []scene.CurveSegGPU{seg1}
	t5.CurveBands = []scene.CurveBandGPU{b1}
	t5.CurveIndices = []uint32{0}
	res5 := store.ApplyTxn(t5, work, meta, nil, nil, dirty, false)
	if !res5.FullMaterialize {
		t.Fatalf("expected FullMaterialize=true when curve table shrinks/compacts")
	}
}

func TestComposeTransformGPU2DReflectionAnd3DBackfacePropagation(t *testing.T) {
	idParent := scene.TransformGPUFrom2D(scene.IdentityTransform(), 1, false)
	flipNode := TransformNode{Parent: 1, Local2D: scene.Transform2D{-1, 0, 0, 1, 24, 0}}
	composedFlip := ComposeTransformGPU(idParent, flipNode, 1, false)
	if composedFlip.FrontFacing != 1 {
		t.Fatalf("composed 2D reflection FrontFacing = %d, want 1", composedFlip.FrontFacing)
	}

	// 2D child inside a 3D backface-culled parent must inherit FrontFacing=0.
	backParent := scene.TransformGPUFromMat4(scene.MulMat4(scene.PerspectiveMat4(600), scene.RotateYMat4(math.Pi)), 1, true)
	if backParent.FrontFacing != 0 {
		t.Fatalf("expected 3D rotated parent FrontFacing=0, got %d", backParent.FrontFacing)
	}
	childNode := TransformNode{Parent: 1, Local2D: scene.Transform2D{1, 0, 0, 1, 10, 0}}
	if childComposed := ComposeTransformGPU(backParent, childNode, 1, false); childComposed.FrontFacing != 0 {
		t.Fatalf("2D child under 3D backface-culled parent FrontFacing = %d, want 0", childComposed.FrontFacing)
	}
	if flipUnderBack := ComposeTransformGPU(backParent, flipNode, 1, false); flipUnderBack.FrontFacing != 0 {
		t.Fatalf("2D reflected child under 3D backface-culled parent FrontFacing = %d, want 0", flipUnderBack.FrontFacing)
	}
}

func TestAnimNodeFgParamsInPlacePatchAndSegmentRebasing(t *testing.T) {
	mr := &mockRenderer{bufferAge: 1}
	surf := NewSurface(mr, 400, 200, 1)

	commit := func(gen uint64, fg [4]float32, full bool) CommitResult {
		txn := surf.BeginScene()
		txn.Gen = gen
		txn.LayoutWidth, txn.LayoutHeight, txn.Scale = 400, 200, 1
		txn.FullReplace = full
		txn.HasExplicitDamage = true
		txn.Order = []OrderEntry{{ID: 1, BaseClip: scene.ClipNone}, {ID: 2, BaseClip: scene.ClipNone}}
		enc := NewEncoder()
		enc.BeginScene(txn, full)
		if full {
			// Segment 1 allocates a ParamEntry so Segment 2's FgParamStart must rebase cleanly.
			_ = enc.AllocParam(scene.ParamEntry{Color: [4]float32{0.5, 0.5, 0.5, 1}, Scalars: [4]float32{1}})
			enc.FillRect(geom.RectF{X: 0, Y: 0, W: 40, H: 40}, [4]float32{}, [4]float32{0.5, 0.5, 0.5, 1}, 0, scene.KindRect, scene.BucketUnified)
			enc.CommitSegment(1, 0, 0, false, false, nil)
		}
		pPrimary := enc.AllocParam(scene.ParamEntry{Color: fg, Scalars: [4]float32{1}})
		pDuotone := enc.AllocParam(scene.ParamEntry{
			Color:   [4]float32{fg[0] * 0.25, fg[1] * 0.25, fg[2] * 0.25, fg[3] * 0.25},
			Scalars: [4]float32{0.25},
		})
		_ = pDuotone
		itP := enc.FillRect(geom.RectF{X: 100, Y: 10, W: 20, H: 20}, [4]float32{}, fg, 0, scene.KindRect, scene.BucketUnified)
		enc.SetItemParam(itP.Slot, pPrimary)
		itD := enc.FillRect(geom.RectF{X: 120, Y: 10, W: 20, H: 20}, [4]float32{}, [4]float32{fg[0] * 0.25, fg[1] * 0.25, fg[2] * 0.25, fg[3] * 0.25}, 0, scene.KindRect, scene.BucketUnified)
		enc.SetItemParam(itD.Slot, pDuotone)
		enc.FillRect(geom.RectF{X: 140, Y: 10, W: 20, H: 20}, [4]float32{}, [4]float32{0, 1, 0, 1}, 0, scene.KindRect, scene.BucketUnified)
		enc.AddAnimNode(AnimNode{
			Key:          909,
			Flags:        AnimFlagFg,
			Spring:       motion.SpringSpec{Stiffness: 600, Damping: 40, Mass: 1},
			Rect:         geom.RectF{X: 100, Y: 10, W: 60, H: 20},
			Fg:           fg,
			FgParamStart: uint32(pPrimary),
			FgParamCount: 2,
		})
		enc.CommitSegment(2, 100, 10, false, true, nil)
		enc.EndScene()
		return surf.CommitScene(txn)
	}

	commit(1, [4]float32{1, 0, 0, 1}, true)
	_, _ = surf.StepFrame(16*time.Millisecond, 16*time.Millisecond)

	res := commit(2, [4]float32{0, 0, 1, 1}, false)
	if res.FullMaterialize {
		t.Fatal("expected in-place patch for AnimNode FgParam update, got FullMaterialize")
	}
	if !res.StructuralBindsDiff {
		t.Fatal("expected StructuralBindsDiff true when AnimNode Fg changed")
	}

	// Step mid-flight: primary and duotone Params animate with preserved 0.25 alpha ratio; seg1 & explicit green stay untouched.
	_, _ = surf.StepFrame(24*time.Millisecond, 40*time.Millisecond)
	ws := surf.WorkScene()
	if ws.Params[1].Color != ([4]float32{0.5, 0.5, 0.5, 1}) {
		t.Fatalf("segment 1 param 1 corrupted: %v", ws.Params[1].Color)
	}
	meta := surf.ActiveMeta()
	if len(meta.AnimNodes) != 1 || meta.AnimNodes[0].FgParamCount != 2 {
		t.Fatalf("unexpected materialized AnimNodes: %+v", meta.AnimNodes)
	}
	pSlot := meta.AnimNodes[0].FgParamStart
	dSlot := pSlot + 1
	pCol, dCol := ws.Params[pSlot].Color, ws.Params[dSlot].Color
	if pCol[0] <= 0.05 || pCol[2] <= 0.05 {
		t.Fatalf("expected mid-flight primary param blending red->blue, got %v", pCol)
	}
	if math.Abs(float64(dCol[0]-pCol[0]*0.25)) > 1e-4 || math.Abs(float64(dCol[2]-pCol[2]*0.25)) > 1e-4 || math.Abs(float64(dCol[3]-pCol[3]*0.25)) > 1e-4 {
		t.Fatalf("duotone param did not preserve 0.25 alpha scale: primary=%v duotone=%v", pCol, dCol)
	}
	// Explicit green item in segment 2 has no ParamID and stays exact green.
	eCol := ws.Items[3].Color0
	if eCol != ([4]float32{0, 1, 0, 1}) {
		t.Fatalf("explicit green item clobbered: %v", eCol)
	}

	// Step until settled -> 0 active leases, final colors exact.
	now := 40 * time.Millisecond
	for range 60 {
		now += 16 * time.Millisecond
		_, _ = surf.StepFrame(16*time.Millisecond, now)
	}
	if got := surf.ChannelBank().ActiveAnimLeaseCount(); got != 0 {
		t.Fatalf("expected 0 idle anim leases after settle, got %d", got)
	}
	ws = surf.WorkScene()
	if math.Abs(float64(ws.Params[pSlot].Color[2]-1)) > 0.01 || math.Abs(float64(ws.Params[dSlot].Color[2]-0.25)) > 0.01 || ws.Items[3].Color0 != ([4]float32{0, 1, 0, 1}) {
		t.Fatalf("settled colors mismatch: primary=%v duotone=%v explicit=%v", ws.Params[pSlot].Color, ws.Params[dSlot].Color, ws.Items[3].Color0)
	}
}

func TestSceneStoreCurveAppendOnlyAndCompactionRemap(t *testing.T) {
	store := &SceneStore{}
	work := &scene.GPUScene{}
	meta := &SceneMeta{}
	dirty := &DirtyGrid{}
	dirty.Resize(400, 300)
	enc := NewEncoder()

	s0 := scene.CurveShapeGPU{}
	s1 := scene.CurveShapeGPU{BBox: [4]float32{0, 0, 10, 10}, SegStart: 0, Counts: 1 << 16}
	s2 := scene.CurveShapeGPU{BBox: [4]float32{0, 0, 20, 20}, SegStart: 1, Counts: 1 << 16}
	seg1 := scene.CurveSegGPU{P0: [2]float32{0, 0}, P1: [2]float32{5, 5}, P2: [2]float32{10, 0}}
	seg2 := scene.CurveSegGPU{P0: [2]float32{0, 0}, P1: [2]float32{10, 10}, P2: [2]float32{20, 0}}
	b1 := scene.CurveBandGPU{Start: 0, Count: 1}
	b2 := scene.CurveBandGPU{Start: 1, Count: 1}

	// 1. Initial commit with two curve segments (seg 1 uses shape 1, seg 2 uses shape 2).
	t1 := store.BeginTxn(nil)
	t1.Gen, t1.LayoutWidth, t1.LayoutHeight, t1.Scale = 1, 400, 300, 1
	t1.FullReplace, t1.HasExplicitDamage = true, true
	t1.Order = []OrderEntry{{ID: 1, BaseClip: scene.ClipNone}, {ID: 2, BaseClip: scene.ClipNone}}
	t1.HasCurveTable, t1.CurveTableEpoch, t1.CurveCompactEpoch = true, 1, 1
	t1.CurveShapes = []scene.CurveShapeGPU{s0, s1}
	t1.CurveSegs = []scene.CurveSegGPU{seg1}
	t1.CurveBands = []scene.CurveBandGPU{b1}
	t1.CurveIndices = []uint32{0}
	enc.BeginScene(t1, true)
	enc.EmitCurve(1, [4]float32{0, 0, 10, 10}, false, 0, [4]float32{1, 0, 0, 1})
	enc.CommitSegment(1, 0, 0, false, false, nil)
	enc.EmitCurve(2, [4]float32{20, 0, 20, 20}, false, 0, [4]float32{0, 1, 0, 1})
	enc.CommitSegment(2, 20, 0, false, false, nil)
	enc.EndScene()
	store.ApplyTxn(t1, work, meta, nil, nil, dirty, false)

	// 2. Append-only tail sync (CurveAppendOnly=true) appends s2 without FullMaterialize.
	t2 := store.BeginTxn(nil)
	t2.Gen, t2.LayoutWidth, t2.LayoutHeight, t2.Scale = 2, 400, 300, 1
	t2.HasExplicitDamage = true
	t2.Order = []OrderEntry{{ID: 1, BaseClip: scene.ClipNone}, {ID: 2, BaseClip: scene.ClipNone}}
	t2.HasCurveTable, t2.CurveAppendOnly, t2.CurveTableEpoch, t2.CurveCompactEpoch = true, true, 2, 1
	t2.CurveShapes = []scene.CurveShapeGPU{s2}
	t2.CurveSegs = []scene.CurveSegGPU{seg2}
	t2.CurveBands = []scene.CurveBandGPU{b2}
	t2.CurveIndices = []uint32{1}
	res2 := store.ApplyTxn(t2, work, meta, nil, nil, dirty, false)
	if res2.FullMaterialize || len(work.CurveShapes) != 3 || work.CurveShapes[2] != s2 || work.CurveCompactEpoch != 1 {
		t.Fatalf("append-only tail sync failed: res=%+v shapes=%d epoch=%d", res2, len(work.CurveShapes), work.CurveCompactEpoch)
	}

	// 3. Drop segment 1 from order (keeping it in st.byID as !inOrder), then compact shape 1 away (shape 2 -> shape 1).
	t3 := store.BeginTxn(nil)
	t3.Gen, t3.LayoutWidth, t3.LayoutHeight, t3.Scale = 3, 400, 300, 1
	t3.HasExplicitDamage = true
	t3.Order = []OrderEntry{{ID: 2, BaseClip: scene.ClipNone}}
	store.ApplyTxn(t3, work, meta, nil, nil, dirty, false)

	remap := []uint16{0, 0, 1}
	evicted := store.ApplyCompactedCurves(remap, []scene.CurveShapeGPU{s0, s2}, []scene.CurveBandGPU{b2}, []uint32{0}, []scene.CurveSegGPU{seg2}, 3, 2, work)
	if len(evicted) != 1 || evicted[0] != 1 {
		t.Fatalf("expected stale out-of-order seg 1 to be evicted, got %v", evicted)
	}
	if _, exists := store.byID[1]; exists {
		t.Fatal("evicted segment 1 still present in SceneStore.byID")
	}
	if len(work.Items) != 1 || math.Float32bits(work.Items[0].Param[0]) != 1 {
		t.Fatalf("expected live work item shape ID remapped 2 -> 1, got %d", math.Float32bits(work.Items[0].Param[0]))
	}
	if seg2Store := store.byID[2]; seg2Store == nil || math.Float32bits(seg2Store.Items[0].Param[0]) != 1 {
		t.Fatalf("expected stored seg 2 item shape ID remapped 2 -> 1")
	}
	if work.CurveCompactEpoch != 2 || len(work.CurveShapes) != 2 || !work.FullPoolDirty {
		t.Fatalf("unexpected post-compaction work state: epoch=%d shapes=%d fullDirty=%v", work.CurveCompactEpoch, len(work.CurveShapes), work.FullPoolDirty)
	}
}
