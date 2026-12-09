package rt

import (
	"testing"
	"time"

	"github.com/ekesti/etch/gfx/geom"
	"github.com/ekesti/etch/gfx/scene"
	"github.com/ekesti/etch/internal/gpu/software"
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

	// Frame 3: Overflow middle segment (2 -> 3 items) triggers headroom allocation (cap -> 6),
	// then Frame 4 (3 -> 4 items) stays in-place!
	b = surf.AcquireCommit()
	b.Gen = 3
	b.FullDamage = true
	encodeSeg(102, 10, 40, 40, 20, 3, [4]float32{0.5, 0.5, 1, 1}, b.AcquireDelta(102))
	surf.PublishCommit(b)
	_, _ = surf.StepFrame(0, 3*time.Millisecond)
	if !ws.FullPoolDirty || len(ws.Items) < 7 {
		t.Fatalf("expected materialize with headroom: fullDirty=%v len=%d", ws.FullPoolDirty, len(ws.Items))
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
	if len(ws.Items) != 4 || ws.Items[0].Geom[0] != 110 || ws.Items[0].Geom[1] != 90 {
		t.Fatalf("shift/delete materialize mismatch: items=%d firstGeom=%v", len(ws.Items), ws.Items[0].Geom)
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
