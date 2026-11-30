package scene

import (
	"slices"
	"structs"
)

// BrushKind selects the fill evaluation mode in BrushGPU.
type BrushKind uint32

const (
	BrushSolid BrushKind = iota
	BrushLinearGradient
	BrushRadialGradient
)

// BrushID indexes a retained BrushTable entry (0 means unset / invalid).
type BrushID uint16

// BrushGPU is a 64-byte pointer-free GPU fill descriptor stored in FramePlan.Brushes.
type BrushGPU struct {
	_      structs.HostLayout
	Kind   BrushKind  // solid, linear, or radial gradient (4 B)
	Flags  uint32     // gradient spread/dither options (4 B)
	P0     [2]float32 // start point (linear) or center (radial) in layer DIPs (8 B)
	P1     [2]float32 // end point (linear) or (innerR, outerR) for radial in DIPs (8 B)
	Color0 [4]float32 // premultiplied start RGBA (16 B)
	Color1 [4]float32 // premultiplied end RGBA (16 B)
	Stops  [2]float32 // normalized stop offsets [t0, t1], defaulting [0, 1] (8 B)
}

// BrushTable holds flat GPU-uploadable gradient/fill descriptors indexed by BrushID.
// BrushID 0 is reserved as an unset sentinel slot.
type BrushTable struct {
	entries    []BrushGPU
	alive      []bool
	free       []BrushID
	dirtyBits  []uint64
	dirtyIDs   []BrushID
	dirtyFlags []bool
	rangesBuf  []ParamRange
	version    uint64
}

// NewBrushTable creates a BrushTable with reserved sentinel slot 0.
func NewBrushTable() *BrushTable {
	return &BrushTable{
		entries:    make([]BrushGPU, 1, 16),
		alive:      make([]bool, 1, 16),
		dirtyFlags: make([]bool, 1, 16),
		dirtyBits:  make([]uint64, 1, 4),
	}
}

// Alloc allocates a new BrushID initialized to b.
func (t *BrushTable) Alloc(b BrushGPU) (BrushID, bool) {
	var id BrushID
	if n := len(t.free); n > 0 {
		id = t.free[n-1]
		t.free = t.free[:n-1]
	} else {
		if len(t.entries) >= int(^BrushID(0)) {
			return 0, false
		}
		id = BrushID(len(t.entries))
		t.entries = append(t.entries, BrushGPU{})
		t.alive = append(t.alive, false)
		t.dirtyFlags = append(t.dirtyFlags, false)
		if word := int(id) >> 6; word >= len(t.dirtyBits) {
			t.dirtyBits = append(t.dirtyBits, 0)
		}
	}
	t.alive[id] = true
	t.entries[id] = b
	t.markDirty(id)
	return id, true
}

// Free releases id back to the pool and marks the zeroed slot dirty.
func (t *BrushTable) Free(id BrushID) bool {
	if id == 0 || int(id) >= len(t.alive) || !t.alive[id] {
		return false
	}
	t.alive[id] = false
	t.entries[id] = BrushGPU{}
	t.free = append(t.free, id)
	t.markDirty(id)
	return true
}

// Set replaces the BrushGPU descriptor for id, marking dirty only if changed.
func (t *BrushTable) Set(id BrushID, b BrushGPU) bool {
	if id == 0 || int(id) >= len(t.alive) || !t.alive[id] {
		return false
	}
	if t.entries[id] == b {
		return true
	}
	t.entries[id] = b
	t.markDirty(id)
	return true
}

// Get reads the BrushGPU entry for id.
func (t *BrushTable) Get(id BrushID) (BrushGPU, bool) {
	if id == 0 || int(id) >= len(t.alive) || !t.alive[id] {
		return BrushGPU{}, false
	}
	return t.entries[id], true
}

// Entries returns the flat slice of entries for GPU upload.
func (t *BrushTable) Entries() []BrushGPU { return t.entries }

// Version increments on any mutation.
func (t *BrushTable) Version() uint64 { return t.version }

// HasDirty reports whether any BrushID changed since the last DrainDirtyRanges.
func (t *BrushTable) HasDirty() bool { return len(t.dirtyIDs) > 0 }

// IsDirty reports exact dirtiness of id since the last DrainDirtyRanges.
func (t *BrushTable) IsDirty(id BrushID) bool {
	w := int(id) >> 6
	if w >= len(t.dirtyBits) {
		return false
	}
	return (t.dirtyBits[w] & (uint64(1) << (uint(id) & 63))) != 0
}

func (t *BrushTable) markDirty(id BrushID) {
	t.version++
	w := int(id) >> 6
	t.dirtyBits[w] |= uint64(1) << (uint(id) & 63)
	if !t.dirtyFlags[id] {
		t.dirtyFlags[id] = true
		t.dirtyIDs = append(t.dirtyIDs, id)
	}
}

// DrainDirtyRanges coalesces dirty brush indices into sorted contiguous spans
// into reusable storage (0 allocs in steady state) and clears dirty state.
func (t *BrushTable) DrainDirtyRanges() []ParamRange {
	if len(t.dirtyIDs) == 0 {
		return nil
	}
	slices.Sort(t.dirtyIDs)
	out := t.rangesBuf[:0]
	start := t.dirtyIDs[0]
	count := uint32(1)
	t.dirtyFlags[start] = false
	for _, id := range t.dirtyIDs[1:] {
		t.dirtyFlags[id] = false
		if uint32(id) == uint32(start)+count {
			count++
			continue
		}
		out = append(out, ParamRange{Start: uint32(start), Count: count})
		start = id
		count = 1
	}
	out = append(out, ParamRange{Start: uint32(start), Count: count})
	t.rangesBuf = out
	t.dirtyIDs = t.dirtyIDs[:0]
	clear(t.dirtyBits)
	return out
}
