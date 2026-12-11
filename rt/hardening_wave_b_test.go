package rt

import (
	"math"
	"sync"
	"testing"
	"time"

	"github.com/ekesti/etch/gfx/geom"
	"github.com/ekesti/etch/gfx/scene"
	"github.com/ekesti/etch/internal/os/content"
	"github.com/ekesti/etch/rt/hit"
	"github.com/ekesti/etch/rt/motion"
	"github.com/ekesti/etch/sys/input"
)

func TestWaveBS1SpanIDPreservationAcrossMaterialize(t *testing.T) {
	store := &SceneStore{}
	work := &scene.GPUScene{}
	snap := &FrameSnapshot{}
	dirty := &DirtyGrid{}
	dirty.Resize(800, 600)

	enc := NewEncoder()
	buildSpanSeg := func(gen uint64, segID SegmentID, col [4]float32, x float64) *CommitBatch {
		var fs FrameSnapshot
		enc.Begin(&fs, gen, 800, 600, 1, [4]float32{0, 0, 0, 1}, true)
		mark := enc.MarkSegment()
		enc.PushLayer(scene.LayerOp{Kind: scene.LayerOpPush, Opacity: 0.9, Bounds: geom.RectF{X: x, Y: 10, W: 100, H: 60}})
		enc.FillRect(geom.RectF{X: x + 4, Y: 14, W: 40, H: 20}, [4]float32{}, col, 0, scene.KindRect, scene.BucketUnified)
		enc.PopLayer()
		var b CommitBatch
		b.Reset()
		b.Gen = gen
		b.LayoutWidth, b.LayoutHeight, b.Scale = 800, 600, 1
		b.HasExplicitDamage = true
		d := b.AcquireDelta(segID)
		enc.FinishSegment(mark, segID, 0, 0, false, d)
		return &b
	}

	// Segment 1 (two spans: root + layer span) and Segment 2.
	b1 := buildSpanSeg(1, 10, [4]float32{1, 0, 0, 1}, 10)
	b2 := buildSpanSeg(1, 20, [4]float32{0, 1, 0, 1}, 200)
	bInit := &CommitBatch{Gen: 1, LayoutWidth: 800, LayoutHeight: 600, Scale: 1, FullReplace: true, HasExplicitDamage: true}
	bInit.Order = []OrderEntry{{ID: 10}, {ID: 20}}
	bInit.Deltas = append(bInit.Deltas, b1.Deltas[0], b2.Deltas[0])
	store.ApplyBatch(bInit, work, snap, nil, nil, dirty, false)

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
	bReorder := &CommitBatch{Gen: 2, LayoutWidth: 800, LayoutHeight: 600, Scale: 1, HasExplicitDamage: true}
	bReorder.Order = []OrderEntry{{ID: 20}, {ID: 10}}
	store.ApplyBatch(bReorder, work, snap, nil, nil, dirty, false)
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

func TestWaveBS2BaseXFRetargetUntouchedGeomAndProjectedDamage(t *testing.T) {
	store := &SceneStore{}
	work := &scene.GPUScene{}
	snap := &FrameSnapshot{}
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
	var fs FrameSnapshot
	enc.Begin(&fs, 1, 800, 600, 1, [4]float32{0, 0, 0, 1}, true)
	mark := enc.MarkSegment()
	enc.FillRect(geom.RectF{X: 20, Y: 30, W: 80, H: 40}, [4]float32{}, [4]float32{0.3, 0.5, 0.9, 1}, 0, scene.KindRect, scene.BucketUnified)
	b1 := &CommitBatch{
		Gen: 1, LayoutWidth: 800, LayoutHeight: 600, Scale: 1,
		FullReplace: true, HasExplicitDamage: true, HasSharedXFs: true,
		Transforms:     append([]scene.TransformGPU(nil), sharedXFs...),
		TransformNodes: append([]TransformNode(nil), sharedNodes...),
	}
	b1.Order = []OrderEntry{{ID: 1, BaseXF: 0, BaseClip: scene.ClipNone}}
	enc.FinishSegment(mark, 1, 20, 30, false, b1.AcquireDelta(1))
	store.ApplyBatch(b1, work, snap, nil, nil, dirty, false)
	origGeom := work.Items[0].Geom

	// Retarget OrderEntry BaseXF 0 -> 1 (+120, +60) -> item Geom stays untouched while XFFlags rebases to slot 1.
	dirty.Commit()
	b2 := &CommitBatch{
		Gen: 2, LayoutWidth: 800, LayoutHeight: 600, Scale: 1,
		HasExplicitDamage: true, HasSharedXFs: true,
		Transforms:     append([]scene.TransformGPU(nil), sharedXFs...),
		TransformNodes: append([]TransformNode(nil), sharedNodes...),
	}
	b2.Order = []OrderEntry{{ID: 1, BaseXF: 1, BaseClip: scene.ClipNone}}
	store.ApplyBatch(b2, work, snap, nil, nil, dirty, false)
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

func TestWaveBS3MetricCompactionGuardAndTailTruncFullPoolDirty(t *testing.T) {
	store := &SceneStore{}
	work := &scene.GPUScene{}
	snap := &FrameSnapshot{}
	dirty := &DirtyGrid{}
	dirty.Resize(800, 600)

	// Push 60,000+ unique GlyphMetrics across segments so compaction triggers before 0xFFFF overflow.
	enc := NewEncoder()
	var fs FrameSnapshot
	enc.Begin(&fs, 1, 800, 600, 1, [4]float32{0, 0, 0, 1}, true)
	m := enc.MarkSegment()
	for i := range 60050 {
		fs.Scene.GlyphMetrics = append(fs.Scene.GlyphMetrics, scene.GlyphMetric{W: float32(i + 1)})
	}
	fs.Scene.Glyphs = append(fs.Scene.Glyphs, scene.GlyphInst{MetricIdx: 60049})
	b1 := &CommitBatch{Gen: 1, LayoutWidth: 800, LayoutHeight: 600, Scale: 1, FullReplace: true, HasExplicitDamage: true}
	b1.Order = []OrderEntry{{ID: 1}, {ID: 2}}
	enc.FinishSegment(m, 1, 0, 0, false, b1.AcquireDelta(1))

	enc.Begin(&fs, 1, 800, 600, 1, [4]float32{0, 0, 0, 1}, true)
	m2 := enc.MarkSegment()
	enc.FillRect(geom.RectF{X: 10, Y: 10, W: 20, H: 20}, [4]float32{}, [4]float32{1, 1, 1, 1}, 0, scene.KindRect, scene.BucketUnified)
	enc.FinishSegment(m2, 2, 0, 0, false, b1.AcquireDelta(2))
	store.ApplyBatch(b1, work, snap, nil, nil, dirty, false)

	// Second batch drops segment 2 (tail truncation) and sends CurveTableEpoch -> FullPoolDirty must be set.
	b2 := &CommitBatch{
		Gen: 2, LayoutWidth: 800, LayoutHeight: 600, Scale: 1,
		HasExplicitDamage: true, HasCurveTable: true, CurveTableEpoch: 1,
	}
	b2.Order = []OrderEntry{{ID: 1}}
	b2.Deletes = []SegmentID{2}
	store.ApplyBatch(b2, work, snap, nil, nil, dirty, false)
	if !work.FullPoolDirty {
		t.Fatalf("expected tail truncation to set FullPoolDirty=true")
	}
	if store.curveTableEpoch != 1 {
		t.Fatalf("expected CurveTableEpoch=1 recorded on store, got %d", store.curveTableEpoch)
	}
}

func TestWaveBS4DynamicScopeSuppressesSpeculativeClipAndOpaque(t *testing.T) {
	enc := NewEncoder()
	var snap FrameSnapshot
	enc.Begin(&snap, 1, 800, 600, 1, [4]float32{0, 0, 0, 1}, true)

	enc.PushClipRect([4]float32{10, 10, 200, 200}, [4]float32{}, 0)
	// Dynamic scope boundary prevents collapsing/unwinding into an ancestor clip pushed at a shallower dynamicXFDepth.
	enc.PushDynamicScope(true, false)
	dynItem := enc.FillRect(geom.RectF{X: 20, Y: 20, W: 50, H: 50}, [4]float32{}, [4]float32{0.2, 0.3, 0.4, 1}, 0, scene.KindRect, scene.BucketUnified)
	enc.PopDynamicScope(true, false)

	// Static scope afterwards collapses strictly inside axis-rect clip cleanly.
	stItem := enc.FillRect(geom.RectF{X: 30, Y: 30, W: 50, H: 50}, [4]float32{}, [4]float32{0.2, 0.3, 0.4, 1}, 0, scene.KindRect, scene.BucketUnified)
	enc.PopClip()

	if snap.Scene.Items[dynItem.Slot].ClipIdx < 0 {
		t.Fatalf("expected dynamic scope item to keep explicit ClipIdx, got %d", snap.Scene.Items[dynItem.Slot].ClipIdx)
	}
	if _, fl := scene.UnpackXFFlags(snap.Scene.Items[dynItem.Slot].XFFlags); fl&scene.FlagOpaqueRect == 0 {
		t.Fatalf("expected dynamic scope opaque rect to preserve FlagOpaqueRect for live Early-Z gating, flags=%v", fl)
	}
	if snap.Scene.Items[stItem.Slot].ClipIdx != -1 {
		t.Fatalf("expected static strictly-inside item to collapse ClipIdx=-1, got %d", snap.Scene.Items[stItem.Slot].ClipIdx)
	}

	// Same-xfIdx + same-dynXFDepth plain inner ClipRect inside a scroll transform unwinds to the outer world-space scroll clip.
	enc.Begin(&snap, 2, 800, 600, 1, [4]float32{0, 0, 0, 1}, true)
	scrollClip := enc.PushClipRect([4]float32{0, 0, 600, 500}, [4]float32{}, 0)
	enc.PushLocalTransform2D(scene.IdentityTransform(), false)
	enc.PushDynamicScope(true, false)
	enc.PushClipRect([4]float32{10, 10, 400, 300}, [4]float32{}, 0)
	innerRow := enc.FillRect(geom.RectF{X: 20, Y: 20, W: 200, H: 40}, [4]float32{}, [4]float32{0.1, 0.2, 0.3, 1}, 0, scene.KindRect, scene.BucketUnified)
	enc.PopClip()
	if snap.Scene.Items[innerRow.Slot].ClipIdx != scrollClip {
		t.Fatalf("expected inner scroll-space row to unwind to outer world-space scrollClip=%d, got %d", scrollClip, snap.Scene.Items[innerRow.Slot].ClipIdx)
	}
	if _, fl := scene.UnpackXFFlags(snap.Scene.Items[innerRow.Slot].XFFlags); fl&scene.FlagOpaqueRect == 0 {
		t.Fatalf("expected scroll-space row to preserve FlagOpaqueRect, flags=%v", fl)
	}

	// Never unwind past a rounded parent clip (Radii != 0).
	roundClip := enc.PushClipRect([4]float32{10, 10, 400, 300}, [4]float32{12, 12, 12, 12}, uint32(scene.ClipFlagUniform))
	enc.PushClipRect([4]float32{10, 10, 400, 300}, [4]float32{}, 0)
	roundedRow := enc.FillRect(geom.RectF{X: 20, Y: 20, W: 200, H: 40}, [4]float32{}, [4]float32{0.1, 0.2, 0.3, 1}, 0, scene.KindRect, scene.BucketUnified)
	enc.PopClip()
	enc.PopClip()
	enc.PopDynamicScope(true, false)
	enc.PopTransform()
	enc.PopClip()
	if snap.Scene.Items[roundedRow.Slot].ClipIdx != roundClip {
		t.Fatalf("expected row inside rounded card + plain clip to stop at roundClip=%d, got %d", roundClip, snap.Scene.Items[roundedRow.Slot].ClipIdx)
	}
}

func TestWaveBC1AncestorRelativeFLIPMidFlightRetargetAndNested(t *testing.T) {
	bank := NewChannelBank()
	enc := NewEncoder()
	scrollCh := bank.Create(ChanScroll, 0)

	// 1. Ancestor scroll change (FLIPRelRect unchanged) must NOT spawn FLIP flight even when window relRect changes.
	s1 := &FrameSnapshot{}
	enc.Begin(s1, 1, 800, 600, 1, [4]float32{0, 0, 0, 1}, true)
	sxf1 := enc.PushLocalTransform2D(scene.Transform2D{1, 0, 0, 1, 0, 0}, true)
	enc.BindChannel(ChannelBind{TargetKind: TargetTransform2D, ChannelY: scrollCh, TargetSlot: uint32(sxf1), AxisY: -1, Bounds: geom.RectF{W: 800, H: 600}})
	cxf1 := enc.PushLocalTransform2D(scene.IdentityTransform(), false)
	enc.BindChannel(ChannelBind{
		TargetKind: TargetTransform2D, TargetSlot: uint32(cxf1), ParentXF: sxf1,
		FLIPKey: 501, FLIPParentKey: 77, FLIPRelRect: geom.RectF{X: 16, Y: 40, W: 100, H: 32},
		Bounds: geom.RectF{X: 16, Y: 40, W: 100, H: 32},
	})
	enc.PopTransform()
	enc.PopTransform()
	bank.InstallSnapshot(s1)

	s2 := &FrameSnapshot{}
	enc.Begin(s2, 2, 800, 600, 1, [4]float32{0, 0, 0, 1}, true)
	sxf2 := enc.PushLocalTransform2D(scene.Transform2D{1, 0, 0, 1, 0, 0}, true)
	enc.BindChannel(ChannelBind{TargetKind: TargetTransform2D, ChannelY: scrollCh, TargetSlot: uint32(sxf2), AxisY: -1, Bounds: geom.RectF{W: 800, H: 600}})
	cxf2 := enc.PushLocalTransform2D(scene.IdentityTransform(), false)
	// Simulate viewport/scroll shift in absolute Bounds while FLIPRelRect is identical!
	enc.BindChannel(ChannelBind{
		TargetKind: TargetTransform2D, TargetSlot: uint32(cxf2), ParentXF: sxf2,
		FLIPKey: 501, FLIPParentKey: 77, FLIPRelRect: geom.RectF{X: 16, Y: 40, W: 100, H: 32},
		Bounds: geom.RectF{X: 16, Y: -60, W: 100, H: 32},
	})
	enc.PopTransform()
	enc.PopTransform()
	bank.InstallSnapshot(s2)
	if len(bank.flips) != 0 {
		t.Fatalf("expected 0 FLIP spawns when ancestor-relative rect is unchanged, got %d", len(bank.flips))
	}

	// 2. Move FLIPKey=501 X: 16 -> 216, step mid-flight, then retarget 216 -> 60 and verify velocity continuity.
	s3 := &FrameSnapshot{}
	enc.Begin(s3, 3, 800, 600, 1, [4]float32{0, 0, 0, 1}, true)
	pxf3 := enc.PushLocalTransform2D(scene.IdentityTransform(), false)
	enc.BindChannel(ChannelBind{
		TargetKind: TargetTransform2D, TargetSlot: uint32(pxf3),
		FLIPKey: 77, FLIPRelRect: geom.RectF{X: 10, Y: 0, W: 300, H: 200}, Bounds: geom.RectF{X: 10, Y: 0, W: 300, H: 200},
	})
	cxf3 := enc.PushLocalTransform2D(scene.IdentityTransform(), false)
	enc.BindChannel(ChannelBind{
		TargetKind: TargetTransform2D, TargetSlot: uint32(cxf3), ParentXF: pxf3,
		FLIPKey: 501, FLIPParentKey: 77, FLIPRelRect: geom.RectF{X: 216, Y: 40, W: 100, H: 32},
		Bounds: geom.RectF{X: 226, Y: 40, W: 100, H: 32},
	})
	enc.PopTransform()
	enc.PopTransform()
	bank.InstallSnapshot(s3)
	for range 4 {
		bank.StepAll(8*time.Millisecond, false)
	}
	var midVelX float64
	for i := range bank.flips {
		if bank.flips[i].key == 501 {
			midVelX = bank.flips[i].springX.Velocity
		}
	}
	if midVelX == 0 {
		t.Fatalf("expected non-zero mid-flight FLIP velocity")
	}

	s4 := &FrameSnapshot{}
	enc.Begin(s4, 4, 800, 600, 1, [4]float32{0, 0, 0, 1}, true)
	pxf4 := enc.PushLocalTransform2D(scene.IdentityTransform(), false)
	enc.BindChannel(ChannelBind{
		TargetKind: TargetTransform2D, TargetSlot: uint32(pxf4),
		FLIPKey: 77, FLIPRelRect: geom.RectF{X: 40, Y: 0, W: 300, H: 200}, Bounds: geom.RectF{X: 40, Y: 0, W: 300, H: 200},
	})
	cxf4 := enc.PushLocalTransform2D(scene.IdentityTransform(), false)
	enc.BindChannel(ChannelBind{
		TargetKind: TargetTransform2D, TargetSlot: uint32(cxf4), ParentXF: pxf4,
		FLIPKey: 501, FLIPParentKey: 77, FLIPRelRect: geom.RectF{X: 60, Y: 40, W: 100, H: 32},
		Bounds: geom.RectF{X: 100, Y: 40, W: 100, H: 32},
	})
	enc.PopTransform()
	enc.PopTransform()
	bank.InstallSnapshot(s4)
	var retargetVelX float64
	for i := range bank.flips {
		if bank.flips[i].key == 501 {
			retargetVelX = bank.flips[i].springX.Velocity
		}
	}
	if retargetVelX != midVelX {
		t.Fatalf("expected mid-flight FLIP retarget to preserve velocity (%v != %v)", retargetVelX, midVelX)
	}
	// Verify parent + child FLIP compose down to cxf4 world transform cleanly.
	work4 := s4.Scene
	bank.ApplyToScene(s4, &work4, nil)
	if work4.Transforms[pxf4].H[0][3] >= 0 || work4.Transforms[cxf4].H[0][3] == 0 {
		t.Fatalf("expected nested parent+child FLIP composition, parentTx=%v childTx=%v", work4.Transforms[pxf4].H[0][3], work4.Transforms[cxf4].H[0][3])
	}
}

func TestWaveBC2HierarchicalTransformScaleYAndLiveDamage(t *testing.T) {
	bank := NewChannelBank()
	enc := NewEncoder()
	parCh := bank.Create(ChanConst, 25)
	syCh := bank.Create(ChanConst, 2.0)

	snap := &FrameSnapshot{}
	enc.Begin(snap, 1, 800, 600, 1, [4]float32{0, 0, 0, 1}, true)
	pxf := enc.PushLocalTransform2D(scene.Transform2D{2, 0, 0, 1, 0, 0}, false)
	enc.BindChannel(ChannelBind{TargetKind: TargetTransform2D, Channel: parCh, TargetSlot: uint32(pxf), BaseTransform: scene.Transform2D{2, 0, 0, 1, 0, 0}, AxisX: 1})
	cxf := enc.PushLocalTransform2D(scene.Transform2D{1, 0, 0, 1, 10, 5}, true)
	enc.BindChannel(ChannelBind{
		TargetKind: TargetTransform2D, ChannelScaleY: syCh, TargetSlot: uint32(cxf), ParentXF: pxf,
		BaseTransform: scene.Transform2D{1, 0, 0, 1, 10, 5}, HasScale: true, ScaleSpan: 1,
		Bounds: geom.RectF{X: 0, Y: 0, W: 50, H: 20},
	})
	enc.PopTransform()
	enc.PopTransform()

	work := snap.Scene
	grid := &DirtyGrid{}
	grid.Resize(800, 600)
	mut, _ := bank.ApplyToScene(snap, &work, grid)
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
	bank.ApplyToScene(snap, &work, grid)
	rects, _, full := grid.Resolve(1, nil)
	if full || len(rects) == 0 {
		t.Fatalf("expected live world-projected damage on child transform mutation, full=%v len=%d", full, len(rects))
	}
}

func TestWaveBC3LosslessQueuesFreeIDsDualScrollAndConcurrentRead(t *testing.T) {
	mr := &mockRenderer{bufferAge: 1}
	surf := NewSurface(mr, 800, 600, 1)

	// 1. Burst >64 commits without StepFrame must deliver all 80 commits FIFO cleanly.
	enc := NewEncoder()
	for i := 1; i <= 80; i++ {
		var fs FrameSnapshot
		enc.Begin(&fs, uint64(i), 800, 600, 1, [4]float32{0, 0, 0, 1}, true)
		enc.FillRect(geom.RectF{X: float64(i), Y: 10, W: 20, H: 20}, [4]float32{}, [4]float32{1, 1, 1, 1}, 0, scene.KindRect, scene.BucketUnified)
		surf.CommitSnapshot(&fs, SegmentID(i))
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
	var sScroll FrameSnapshot
	enc.Begin(&sScroll, 81, 800, 600, 1, [4]float32{0, 0, 0, 1}, true)
	enc.AddHit(hit.Region{NodeID: 7, Gen: 1, Bounds: geom.RectF{W: 800, H: 600}, ScrollChX: uint32(chX), ScrollChY: uint32(chY)})
	surf.CommitSnapshot(&sScroll, 81)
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

func TestWaveBC4StationaryHoverRefreshAndConcentricHitSlopExplicitZ(t *testing.T) {
	mr := &mockRenderer{bufferAge: 1}
	surf := NewSurface(mr, 400, 400, 1)
	enc := NewEncoder()
	moveCh := surf.CreateChannel(ChanConst, 0)

	var fs FrameSnapshot
	enc.Begin(&fs, 1, 400, 400, 1, [4]float32{0, 0, 0, 1}, true)
	xf := enc.PushLocalTransform2D(scene.IdentityTransform(), false)
	enc.BindChannel(ChannelBind{TargetKind: TargetTransform2D, Channel: moveCh, TargetSlot: uint32(xf), BaseTransform: scene.IdentityTransform(), AxisX: 1})
	item := enc.FillRect(geom.RectF{X: 100, Y: 10, W: 80, H: 40}, [4]float32{}, [4]float32{0.1, 0.1, 0.1, 1}, 0, scene.KindRect, scene.BucketUnified)
	enc.AddHit(hit.Region{
		NodeID: 55, Gen: 1, Bounds: geom.RectF{X: 100, Y: 10, W: 80, H: 40},
		Radii: [4]float32{10, 10, 10, 10}, HitSlop: [4]float32{4, 4, 4, 4},
		Flags: hit.FlagHoverable, Cursor: input.CursorPointer,
	})
	enc.BindTransientHover(item, 55, 1, 0, [4]float32{0.1, 0.1, 0.1, 1}, [4]float32{0.9, 0.2, 0.2, 1}, geom.RectF{X: 100, Y: 10, W: 80, H: 40}, 0, 0)
	enc.PopTransform()
	surf.CommitSnapshot(&fs, 1)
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

func TestWaveBOS1PacerExecutionCostAndFirstPresentRetry(t *testing.T) {
	mr := &mockRenderer{bufferAge: 1}
	surf := NewSurface(mr, 800, 600, 1)
	ms := &mockDriverSurface{}
	surf.AttachConn(&content.Conn{Surface: ms})
	anim := surf.CreateChannel(ChanSpring, 0)

	enc := NewEncoder()
	var fs FrameSnapshot
	enc.Begin(&fs, 1, 800, 600, 1, [4]float32{0, 0, 0, 1}, true)
	xf := enc.PushLocalTransform2D(scene.IdentityTransform(), false)
	enc.BindChannel(ChannelBind{TargetKind: TargetTransform2D, Channel: anim, TargetSlot: uint32(xf), BaseTransform: scene.IdentityTransform(), AxisX: 1})
	enc.PopTransform()
	surf.CommitSnapshot(&fs, 1)

	// 1. First frame with mismatched layout size -> !firstPresented must schedule wakeup retry!
	enc.Begin(&fs, 2, 400, 300, 1, [4]float32{0, 0, 0, 1}, true)
	surf2 := NewSurface(&mockRenderer{bufferAge: 1}, 800, 600, 1)
	ms2 := &mockDriverSurface{}
	surf2.AttachConn(&content.Conn{Surface: ms2})
	bBad := surf2.BeginCommit()
	CommitFromSnapshot(bBad, &fs, 2)
	bBad.FullReplace = true
	surf2.Commit(bBad)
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
