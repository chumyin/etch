package gpu

import "github.com/ekesti/etch/internal/gfx/scene"

const maxSceneUploadSlots = 4

// SceneUploadMode selects the per-slot base-pool upload path for a frame.
type SceneUploadMode uint8

const (
	SceneUploadFull SceneUploadMode = iota
	SceneUploadDelta
	SceneUploadPatchOnly
)

type sceneUploadRingEntry struct {
	patchSlots  []uint32
	patchSeq    uint64
	dirtyItems  []scene.PoolRange
	dirtyGlyphs []scene.PoolRange
	storeVer    uint64
	fullDirty   bool
}

// SceneSlotState tracks what a single in-flight GPU slot has already uploaded
// for all GPUScene pools (base pools + epoch-tracked Transforms/Clips/Params).
type SceneSlotState struct {
	epoch, frameSeq, storeVer, curveVer, metricVer, brushVer uint64
	items, bounds, glyphs, gMetrics, curves, brushes, stops  int
	Pools                                                    PoolSlotState
}

// Invalidate forces the next upload for this slot to perform a full re-upload.
func (st *SceneSlotState) Invalidate() { *st = SceneSlotState{} }

// UploadedGlyphMetrics returns the count of GlyphMetrics previously uploaded to this slot.
func (st *SceneSlotState) UploadedGlyphMetrics() int { return st.gMetrics }

// SceneSlotFits reports whether the destination GPU buffers of a slot are
// resident, non-volatile, and large enough for the current scene without reallocation.
type SceneSlotFits struct {
	BaseOK        bool // items, bounds, glyphInsts buffers fit len(sc.Items/Bounds/Glyphs)
	BrushesOK     bool // brushes & gradStops buffers fit
	CurvesOK      bool // curveShapes/Segs/Bands/Indices buffers fit
	MetricsOK     bool // glyphMetrics buffer fits len(sc.GlyphMetrics)
	MetricsPrevOK bool // glyphMetrics buffer is valid for previously uploaded st.gMetrics
	ForceFull     bool // backend-specific full-upload trigger (e.g. Vulkan slot.sceneDirty)
}

// SceneUploadPlan describes the exact zero-alloc upload actions for one slot.
// Slices alias internal scratch storage in SceneUploadTracker and remain valid
// until the next Plan call.
type SceneUploadPlan struct {
	Mode        SceneUploadMode
	ItemRanges  []scene.PoolRange
	BoundRanges []scene.PoolRange
	GlyphRanges []scene.PoolRange
	PatchSlots  []uint32
	BrushesFull bool
	CurvesFull  bool
	MetricsFull bool
	MetricsTail scene.PoolRange
}

// SceneUploadTracker unifies the per-frame in-flight slot/epoch/version/patch-ring
// upload state machine shared by Metal, Vulkan, and D3D12 (0 steady-state allocs).
type SceneUploadTracker struct {
	Pools       PoolSync
	lastSnapGen uint64
	snapEpoch   uint64
	ring        [maxSceneUploadSlots]sceneUploadRingEntry

	itemRanges  []scene.PoolRange
	boundRanges []scene.PoolRange
	glyphRanges []scene.PoolRange
	patchSlots  []uint32
}

// Reset drops all retained ring and epoch history (call on ResetSession).
func (t *SceneUploadTracker) Reset() {
	t.Pools.Reset()
	t.lastSnapGen = 0
	t.snapEpoch = 0
	for i := range t.ring {
		t.ring[i].patchSlots = t.ring[i].patchSlots[:0]
		t.ring[i].patchSeq = 0
		t.ring[i].dirtyItems = t.ring[i].dirtyItems[:0]
		t.ring[i].dirtyGlyphs = t.ring[i].dirtyGlyphs[:0]
		t.ring[i].storeVer = 0
		t.ring[i].fullDirty = false
	}
}

// Plan records the current frame's scene delta into curSlot, records epoch-tracked
// pool ranges into t.Pools, and computes the minimal upload plan for slot state st.
func (t *SceneUploadTracker) Plan(curSlot, numSlots int, st *SceneSlotState, sc *scene.GPUScene, seq uint64, fits SceneSlotFits) SceneUploadPlan {
	if numSlots <= 0 || numSlots > maxSceneUploadSlots {
		numSlots = maxSceneUploadSlots
	}
	cur := &t.ring[curSlot]
	cur.patchSlots = cur.patchSlots[:0]
	for i := range sc.Patches {
		cur.patchSlots = append(cur.patchSlots, sc.Patches[i].Slot)
	}
	cur.patchSeq = seq
	cur.dirtyItems = append(cur.dirtyItems[:0], sc.DirtyItemRanges...)
	cur.dirtyGlyphs = append(cur.dirtyGlyphs[:0], sc.DirtyGlyphRanges...)
	cur.storeVer = sc.StoreVersion
	cur.fullDirty = sc.FullPoolDirty
	t.Pools.Record(sc)

	if sc.SnapGen != 0 && sc.SnapGen != t.lastSnapGen {
		t.lastSnapGen = sc.SnapGen
		t.snapEpoch++
	}
	curveCount := len(sc.CurveShapes) + len(sc.CurveSegs) + len(sc.CurveBands) + len(sc.CurveIndices)
	needFullForVer := sc.FullPoolDirty || fits.ForceFull
	if !needFullForVer {
		for k := range numSlots {
			rk := &t.ring[k]
			if rk.fullDirty && (rk.storeVer > st.storeVer || rk.patchSeq > st.frameSeq) {
				needFullForVer = true
				break
			}
		}
	}
	storeSynced := sc.StoreVersion != 0 &&
		!needFullForVer &&
		st.storeVer != 0 &&
		sc.StoreVersion >= st.storeVer &&
		sc.StoreVersion-st.storeVer <= uint64(numSlots) &&
		seq > st.frameSeq &&
		seq-st.frameSeq <= uint64(numSlots) &&
		fits.BaseOK &&
		len(sc.Items) >= st.items &&
		len(sc.Bounds) >= st.bounds &&
		len(sc.Glyphs) >= st.glyphs
	sameSnap := !storeSynced &&
		sc.StoreVersion == 0 &&
		sc.SnapGen != 0 &&
		!needFullForVer &&
		st.epoch == t.snapEpoch &&
		seq > st.frameSeq &&
		seq-st.frameSeq <= uint64(numSlots) &&
		fits.BaseOK && fits.BrushesOK && fits.CurvesOK && fits.MetricsOK &&
		len(sc.Items) == st.items &&
		len(sc.Bounds) == st.bounds &&
		len(sc.Glyphs) == st.glyphs &&
		len(sc.GlyphMetrics) == st.gMetrics &&
		len(sc.Brushes) == st.brushes &&
		len(sc.GradStops) == st.stops &&
		curveCount == st.curves &&
		(sc.CurveVersion == 0 || sc.CurveVersion == st.curveVer) &&
		(sc.MetricVersion == 0 || sc.MetricVersion == st.metricVer) &&
		(sc.BrushVersion == 0 || sc.BrushVersion == st.brushVer)

	if storeSynced {
		t.itemRanges, t.boundRanges, t.glyphRanges, t.patchSlots = t.itemRanges[:0], t.boundRanges[:0], t.glyphRanges[:0], t.patchSlots[:0]
		maxItemEnd, maxGlyphEnd := st.items, st.glyphs
		for k := range numSlots {
			rk := &t.ring[k]
			if rk.storeVer > st.storeVer || (rk.patchSeq > st.frameSeq && (len(rk.dirtyItems) > 0 || len(rk.dirtyGlyphs) > 0)) {
				for _, rg := range rk.dirtyItems {
					t.itemRanges = append(t.itemRanges, rg)
					t.boundRanges = append(t.boundRanges, rg)
					if end := int(rg.Start + rg.Count); end > maxItemEnd {
						maxItemEnd = end
					}
				}
				for _, rg := range rk.dirtyGlyphs {
					t.glyphRanges = append(t.glyphRanges, rg)
					if end := int(rg.Start + rg.Count); end > maxGlyphEnd {
						maxGlyphEnd = end
					}
				}
			}
			if rk.patchSeq > st.frameSeq {
				t.patchSlots = append(t.patchSlots, rk.patchSlots...)
			}
		}
		if len(sc.Items) > maxItemEnd {
			t.itemRanges = append(t.itemRanges, scene.PoolRange{Start: uint32(maxItemEnd), Count: uint32(len(sc.Items) - maxItemEnd)})
		}
		if bStart := max(st.bounds, maxItemEnd); len(sc.Bounds) > bStart {
			t.boundRanges = append(t.boundRanges, scene.PoolRange{Start: uint32(bStart), Count: uint32(len(sc.Bounds) - bStart)})
		}
		if len(sc.Glyphs) > maxGlyphEnd {
			t.glyphRanges = append(t.glyphRanges, scene.PoolRange{Start: uint32(maxGlyphEnd), Count: uint32(len(sc.Glyphs) - maxGlyphEnd)})
		}
		plan := SceneUploadPlan{
			Mode:        SceneUploadDelta,
			ItemRanges:  mergePoolRanges(t.itemRanges, len(sc.Items)),
			BoundRanges: mergePoolRanges(t.boundRanges, len(sc.Bounds)),
			GlyphRanges: mergePoolRanges(t.glyphRanges, len(sc.Glyphs)),
			PatchSlots:  t.patchSlots,
			BrushesFull: (sc.BrushVersion != 0 && sc.BrushVersion != st.brushVer) ||
				(sc.BrushVersion == 0 && sc.StoreVersion > st.storeVer && (len(sc.Brushes) > 0 || len(sc.GradStops) > 0)) ||
				len(sc.Brushes) != st.brushes ||
				len(sc.GradStops) != st.stops ||
				!fits.BrushesOK,
			CurvesFull: (sc.CurveVersion != 0 && sc.CurveVersion != st.curveVer) ||
				curveCount != st.curves ||
				!fits.CurvesOK,
			MetricsFull: (sc.MetricVersion != 0 && sc.MetricVersion != st.metricVer) ||
				len(sc.GlyphMetrics) < st.gMetrics ||
				!fits.MetricsPrevOK,
		}
		if !plan.MetricsFull && len(sc.GlyphMetrics) > st.gMetrics {
			if fits.MetricsOK {
				plan.MetricsTail = scene.PoolRange{Start: uint32(st.gMetrics), Count: uint32(len(sc.GlyphMetrics) - st.gMetrics)}
			} else {
				plan.MetricsFull = true
			}
		}
		return plan
	}
	if sameSnap {
		t.patchSlots = t.patchSlots[:0]
		for k := range numSlots {
			if t.ring[k].patchSeq > st.frameSeq {
				t.patchSlots = append(t.patchSlots, t.ring[k].patchSlots...)
			}
		}
		return SceneUploadPlan{Mode: SceneUploadPatchOnly, PatchSlots: t.patchSlots}
	}
	return SceneUploadPlan{Mode: SceneUploadFull}
}

// Commit updates st after the backend has executed plan and all PoolSync uploads.
func (t *SceneUploadTracker) Commit(st *SceneSlotState, sc *scene.GPUScene, seq uint64, mode SceneUploadMode) {
	switch mode {
	case SceneUploadPatchOnly:
		st.frameSeq = seq
	case SceneUploadDelta:
		st.storeVer, st.frameSeq = sc.StoreVersion, seq
		st.curveVer, st.metricVer, st.brushVer = sc.CurveVersion, sc.MetricVersion, sc.BrushVersion
		st.items, st.bounds, st.glyphs = len(sc.Items), len(sc.Bounds), len(sc.Glyphs)
		st.gMetrics, st.brushes, st.stops = len(sc.GlyphMetrics), len(sc.Brushes), len(sc.GradStops)
		st.curves = len(sc.CurveShapes) + len(sc.CurveSegs) + len(sc.CurveBands) + len(sc.CurveIndices)
	default:
		if sc.SnapGen != 0 || sc.StoreVersion != 0 {
			st.epoch, st.frameSeq = t.snapEpoch, seq
			st.storeVer, st.curveVer, st.metricVer, st.brushVer = sc.StoreVersion, sc.CurveVersion, sc.MetricVersion, sc.BrushVersion
			st.items, st.bounds, st.glyphs = len(sc.Items), len(sc.Bounds), len(sc.Glyphs)
			st.gMetrics, st.brushes, st.stops = len(sc.GlyphMetrics), len(sc.Brushes), len(sc.GradStops)
			st.curves = len(sc.CurveShapes) + len(sc.CurveSegs) + len(sc.CurveBands) + len(sc.CurveIndices)
		} else {
			st.epoch, st.storeVer, st.curveVer, st.metricVer, st.brushVer = 0, 0, 0, 0, 0
		}
	}
	t.Pools.Commit(&st.Pools, sc)
}
