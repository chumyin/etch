package svg

import (
	"math"
	"sync/atomic"
)

const maxStrokeCacheWidthsPerOp = 8

type strokeCacheEntry struct {
	widthBits uint32
	path      Path
}

type strokeCacheSlot struct {
	snap atomic.Pointer[[]strokeCacheEntry]
	next int // round-robin eviction cursor, guarded by Doc.strokeMu
}

// ExpandStroke expands an OpStrokePath into a filled contour Path.
// When op was emitted by Doc.Emit / Doc.EmitWith, the expanded contour is cached
// per operation and stroke width on the owning *Doc (concurrency-safe, bounded,
// and zero-allocation on cache hits across all destination sizes).
func (op *Op) ExpandStroke() Path {
	if op == nil || op.Kind != OpStrokePath || op.Path.Empty() || !(op.Stroke.Width > 0) || math.IsInf(float64(op.Stroke.Width), 0) {
		return Path{}
	}
	if op.doc != nil && op.opIdx >= 0 {
		if src := op.doc.opAt(op.opIdx); src != nil &&
			src.path.Hash() == op.Path.Hash() &&
			sameStrokeShape(src.stroke, op.Stroke) {
			return op.doc.cachedExpandStroke(op.opIdx, op.Path, op.Stroke)
		}
	}
	return op.Path.ExpandStroke(op.Stroke)
}

func sameStrokeShape(a, b StrokeStyle) bool {
	if a.Cap != b.Cap || a.Join != b.Join || a.MiterLimit != b.MiterLimit ||
		a.DashOffset != b.DashOffset || len(a.DashArray) != len(b.DashArray) {
		return false
	}
	for i := range a.DashArray {
		if a.DashArray[i] != b.DashArray[i] {
			return false
		}
	}
	return true
}

func (d *Doc) opAt(idx int) *drawOp {
	if idx < 0 {
		return nil
	}
	if idx < len(d.ops) {
		return &d.ops[idx]
	}
	di := idx - len(d.ops)
	if di < len(d.darkOps) {
		return &d.darkOps[di]
	}
	return nil
}

func (d *Doc) cachedExpandStroke(opIdx int, src Path, st StrokeStyle) Path {
	if d == nil || src.Empty() || !(st.Width > 0) || math.IsInf(float64(st.Width), 0) {
		return Path{}
	}
	key := math.Float32bits(st.Width)
	if slotsPtr := d.strokeSlots.Load(); slotsPtr != nil {
		slots := *slotsPtr
		if opIdx >= 0 && opIdx < len(slots) {
			if entriesPtr := slots[opIdx].snap.Load(); entriesPtr != nil {
				entries := *entriesPtr
				for i := range entries {
					if entries[i].widthBits == key {
						return entries[i].path
					}
				}
			}
		}
	}
	return d.cachedExpandStrokeSlow(opIdx, src, st, key)
}

func (d *Doc) cachedExpandStrokeSlow(opIdx int, src Path, st StrokeStyle, key uint32) Path {
	totalOps := len(d.ops) + len(d.darkOps)
	if opIdx < 0 || opIdx >= totalOps {
		return src.ExpandStroke(st)
	}
	d.strokeMu.Lock()
	defer d.strokeMu.Unlock()

	slotsPtr := d.strokeSlots.Load()
	if slotsPtr == nil {
		s := make([]strokeCacheSlot, totalOps)
		slotsPtr = &s
		d.strokeSlots.Store(slotsPtr)
	}
	slot := &(*slotsPtr)[opIdx]
	var old []strokeCacheEntry
	if entriesPtr := slot.snap.Load(); entriesPtr != nil {
		old = *entriesPtr
		for i := range old {
			if old[i].widthBits == key {
				return old[i].path
			}
		}
	}

	exp := src.ExpandStroke(st)

	var next []strokeCacheEntry
	if len(old) < maxStrokeCacheWidthsPerOp {
		next = make([]strokeCacheEntry, len(old)+1)
		copy(next, old)
		next[len(old)] = strokeCacheEntry{widthBits: key, path: exp}
	} else {
		next = make([]strokeCacheEntry, len(old))
		copy(next, old)
		next[slot.next] = strokeCacheEntry{widthBits: key, path: exp}
		slot.next = (slot.next + 1) % maxStrokeCacheWidthsPerOp
	}
	slot.snap.Store(&next)
	return exp
}
