package gpu

import (
	"slices"

	"github.com/ekesti/etch/internal/gfx/scene"
)

// PoolSyncKind selects one epoch-tracked GPUScene pool (see the pool upload
// contract in gfx/scene/gpuscene.go).
type PoolSyncKind uint8

const (
	PoolSyncTransforms PoolSyncKind = iota
	PoolSyncClips
	PoolSyncParams
	PoolSyncKinds
)

// poolSyncHistory is the number of publish epochs whose dirty ranges are retained.
// It must be >= the deepest in-flight frame ring of any backend.
const poolSyncHistory = 4

var poolSyncTrackBit = [PoolSyncKinds]uint8{scene.DirtyTrackTransforms, scene.DirtyTrackClips, scene.DirtyTrackParams}

// TrackBit returns the scene.DirtyTrack* bit of k.
func (k PoolSyncKind) TrackBit() uint8 { return poolSyncTrackBit[k] }

// PoolLen returns len(sc pool k).
func (k PoolSyncKind) PoolLen(sc *scene.GPUScene) int {
	switch k {
	case PoolSyncTransforms:
		return len(sc.Transforms)
	case PoolSyncClips:
		return len(sc.Clips)
	default:
		return len(sc.Params)
	}
}

func (k PoolSyncKind) ranges(sc *scene.GPUScene) []scene.PoolRange {
	switch k {
	case PoolSyncTransforms:
		return sc.DirtyTransformRanges
	case PoolSyncClips:
		return sc.DirtyClipRanges
	default:
		return sc.DirtyParamRanges
	}
}

type poolSyncEpoch struct {
	epoch   uint64
	tracked uint8
	ranges  [PoolSyncKinds][]scene.PoolRange
}

// PoolSlotState is the per in-flight GPU buffer slot view of what PoolSync has
// already delivered into that slot's Transforms/Clips/Params buffers.
type PoolSlotState struct {
	Epoch uint64
	Len   [PoolSyncKinds]int
	Valid [PoolSyncKinds]bool
}

// Invalidate forces the next Plan for every pool of this slot to be a full upload
// (call after the slot buffers were destroyed or reallocated).
func (st *PoolSlotState) Invalidate() { *st = PoolSlotState{} }

// PoolSync implements the L0 side of the GPUScene epoch dirty-range contract for
// Transforms, Clips, and Params, shared by every GPU backend. Per frame:
//
//	ps.Record(sc)
//	for each pool k: full, rgs := ps.Plan(&slotState, sc, k, bufReallocated)
//	    full -> upload the whole pool; else upload each range in rgs
//	ps.Commit(&slotState, sc)
//
// It is allocation-free once its retained range buffers reach steady state.
type PoolSync struct {
	hist    [poolSyncHistory]poolSyncEpoch
	last    uint64
	scratch []scene.PoolRange
}

// Reset drops all retained history (all slots fall back to full uploads).
func (p *PoolSync) Reset() {
	for i := range p.hist {
		p.hist[i].epoch = 0
	}
	p.last = 0
}

// Record retains sc's per-epoch dirty ranges. Re-recording the same epoch is a
// no-op; a non-consecutive epoch invalidates older history.
func (p *PoolSync) Record(sc *scene.GPUScene) {
	if sc == nil || sc.PoolEpoch == 0 || sc.DirtyTracked == 0 {
		return
	}
	e := sc.PoolEpoch
	if e == p.last {
		return
	}
	if e != p.last+1 {
		p.Reset()
	}
	h := &p.hist[e%poolSyncHistory]
	h.epoch, h.tracked = e, sc.DirtyTracked
	for k := range PoolSyncKinds {
		h.ranges[k] = append(h.ranges[k][:0], k.ranges(sc)...)
	}
	p.last = e
}

// Plan reports whether pool k of the slot described by st needs a full upload.
// When full is false, rgs lists the merged, sorted, in-bounds element ranges to
// upload (possibly empty when nothing changed). rgs aliases internal scratch
// storage and is valid until the next Plan call. bufReset must be true when the
// destination buffer was (re)allocated since the last Commit for this slot.
func (p *PoolSync) Plan(st *PoolSlotState, sc *scene.GPUScene, k PoolSyncKind, bufReset bool) (full bool, rgs []scene.PoolRange) {
	n := k.PoolLen(sc)
	bit := k.TrackBit()
	if bufReset || !st.Valid[k] || st.Len[k] != n || sc.FullPoolDirty || sc.DirtyTracked&bit == 0 ||
		sc.PoolEpoch == 0 || st.Epoch == 0 || sc.PoolEpoch < st.Epoch || sc.PoolEpoch != p.last ||
		sc.PoolEpoch-st.Epoch > poolSyncHistory {
		return true, nil
	}
	p.scratch = p.scratch[:0]
	for e := st.Epoch + 1; e <= sc.PoolEpoch; e++ {
		h := &p.hist[e%poolSyncHistory]
		if h.epoch != e || h.tracked&bit == 0 {
			return true, nil
		}
		p.scratch = append(p.scratch, h.ranges[k]...)
	}
	return false, mergePoolRanges(p.scratch, n)
}

// Commit records that the slot now mirrors sc's Transforms/Clips/Params.
func (p *PoolSync) Commit(st *PoolSlotState, sc *scene.GPUScene) {
	st.Epoch = 0
	if sc.PoolEpoch != 0 && sc.DirtyTracked != 0 && sc.PoolEpoch == p.last {
		st.Epoch = sc.PoolEpoch
	}
	for k := range PoolSyncKinds {
		st.Len[k] = k.PoolLen(sc)
		st.Valid[k] = st.Epoch != 0
	}
}

// mergePoolRanges clamps rgs to [0, n), sorts them, and coalesces overlapping or
// touching ranges in place.
func mergePoolRanges(rgs []scene.PoolRange, n int) []scene.PoolRange {
	out := rgs[:0]
	for _, r := range rgs {
		if int(r.Start) >= n || r.Count == 0 {
			continue
		}
		r.Count = min(r.Count, uint32(n)-r.Start)
		out = append(out, r)
	}
	if len(out) < 2 {
		return out
	}
	slices.SortFunc(out, func(a, b scene.PoolRange) int {
		switch {
		case a.Start < b.Start:
			return -1
		case a.Start > b.Start:
			return 1
		}
		return 0
	})
	m := out[:1]
	for _, r := range out[1:] {
		last := &m[len(m)-1]
		if r.Start <= last.Start+last.Count {
			last.Count = max(last.Start+last.Count, r.Start+r.Count) - last.Start
			continue
		}
		m = append(m, r)
	}
	return m
}
