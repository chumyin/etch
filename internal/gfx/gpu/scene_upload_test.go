package gpu

import (
	"testing"

	"github.com/ekesti/etch/internal/gfx/scene"
)

func TestSceneUploadTrackerStateMachine(t *testing.T) {
	const numSlots = 3
	var tr SceneUploadTracker
	var slots [numSlots]SceneSlotState
	allFit := SceneSlotFits{BaseOK: true, BrushesOK: true, CurvesOK: true, MetricsOK: true, MetricsPrevOK: true}

	sc := &scene.GPUScene{
		StoreVersion: 1,
		BrushVersion: 1,
		Items:        make([]scene.Item, 16),
		Bounds:       make([]scene.CullBounds, 16),
		Glyphs:       make([]scene.GlyphInst, 8),
		GlyphMetrics: make([]scene.GlyphMetric, 4),
		Brushes:      make([]scene.BrushGPU, 2),
		GradStops:    make([]scene.GradientStopGPU, 2),
	}

	var seq uint64
	step := func(slotIdx int, fits SceneSlotFits) SceneUploadPlan {
		seq++
		p := tr.Plan(slotIdx, numSlots, &slots[slotIdx], sc, seq, fits)
		tr.Commit(&slots[slotIdx], sc, seq, p.Mode)
		return p
	}

	// Warm all 3 slots -> must be SceneUploadFull.
	for s := range numSlots {
		if p := step(s, allFit); p.Mode != SceneUploadFull {
			t.Fatalf("warm slot %d: mode=%v, want Full", s, p.Mode)
		}
	}

	// Sparse StoreVersion bump without BrushVersion bump -> Delta, no brushes/curves/metrics.
	sc.StoreVersion = 2
	sc.DirtyItemRanges = []scene.PoolRange{{Start: 2, Count: 1}}
	p := step(0, allFit)
	if p.Mode != SceneUploadDelta || len(p.ItemRanges) != 1 || p.ItemRanges[0] != (scene.PoolRange{Start: 2, Count: 1}) {
		t.Fatalf("unexpected delta plan: %+v", p)
	}
	if p.BrushesFull || p.CurvesFull || p.MetricsFull || p.MetricsTail.Count != 0 {
		t.Fatalf("unexpected secondary pool upload on item-only bump: %+v", p)
	}

	// Next slot catches up on slot 0's item range AND picks up BrushVersion bump + appended GlyphMetrics.
	sc.StoreVersion = 3
	sc.BrushVersion = 2
	sc.DirtyItemRanges = []scene.PoolRange{{Start: 3, Count: 1}}
	sc.GlyphMetrics = append(sc.GlyphMetrics, scene.GlyphMetric{}, scene.GlyphMetric{})
	p1 := step(1, allFit)
	if p1.Mode != SceneUploadDelta || !p1.BrushesFull || p1.MetricsFull || p1.MetricsTail != (scene.PoolRange{Start: 4, Count: 2}) {
		t.Fatalf("slot 1 delta mismatch: %+v", p1)
	}
	if len(p1.ItemRanges) != 1 || p1.ItemRanges[0] != (scene.PoolRange{Start: 2, Count: 2}) {
		t.Fatalf("expected merged item range [2..4), got %+v", p1.ItemRanges)
	}

	// FullPoolDirty with SAME StoreVersion forces full upload on all 3 slots!
	sc.DirtyItemRanges = nil
	sc.FullPoolDirty = true
	for s := range numSlots {
		idx := (2 + s) % numSlots
		if s > 0 {
			sc.FullPoolDirty = false
		}
		if pf := step(idx, allFit); pf.Mode != SceneUploadFull {
			t.Fatalf("FullPoolDirty propagation slot %d: mode=%v, want Full", idx, pf.Mode)
		}
	}

	// Zero-alloc steady-state verification.
	sc.DirtyItemRanges = []scene.PoolRange{{Start: 1, Count: 2}}
	sc.Patches = []scene.PatchRec{{Slot: 5}}
	allocs := testing.AllocsPerRun(100, func() {
		sc.StoreVersion++
		seq++
		s := int(seq % numSlots)
		pl := tr.Plan(s, numSlots, &slots[s], sc, seq, allFit)
		tr.Commit(&slots[s], sc, seq, pl.Mode)
	})
	if allocs != 0 {
		t.Fatalf("expected 0 allocs in steady state, got %v", allocs)
	}
}
