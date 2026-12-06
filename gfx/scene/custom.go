package scene

// CustomTexBinding pairs up to two ExternalTexture IDs bound to a PrimCustom draw.
type CustomTexBinding struct {
	Tex0 uint16
	Tex1 uint16
}

// CustomBindingTable is a lightweight retained slot table storing 2-texture
// bindings referenced by 1-based CustomPrimitiveMultiTex ExtraParamIDs.
type CustomBindingTable struct {
	entries []CustomTexBinding
	alive   []bool
	free    []uint16
	version uint64
}

// NewCustomBindingTable allocates an empty CustomBindingTable with sentinel index 0.
func NewCustomBindingTable() *CustomBindingTable {
	return &CustomBindingTable{
		entries: make([]CustomTexBinding, 1, 8),
		alive:   make([]bool, 1, 8),
		free:    make([]uint16, 0, 4),
	}
}

// Version returns the monotonically increasing mutation counter.
func (t *CustomBindingTable) Version() uint64 {
	if t == nil {
		return 0
	}
	return t.version
}

// Alloc allocates a 1-based binding ID for (tex0, tex1).
func (t *CustomBindingTable) Alloc(tex0, tex1 uint16) (uint16, bool) {
	if t == nil {
		return 0, false
	}
	var id uint16
	if n := len(t.free); n > 0 {
		id = t.free[n-1]
		t.free = t.free[:n-1]
		t.entries[id] = CustomTexBinding{Tex0: tex0, Tex1: tex1}
		t.alive[id] = true
		t.version++
		return id, true
	}
	if len(t.entries) >= 65535 {
		return 0, false
	}
	id = uint16(len(t.entries))
	t.entries = append(t.entries, CustomTexBinding{Tex0: tex0, Tex1: tex1})
	t.alive = append(t.alive, true)
	t.version++
	return id, true
}

// Set updates binding slot id in place.
func (t *CustomBindingTable) Set(id, tex0, tex1 uint16) bool {
	if t == nil || id == 0 || int(id) >= len(t.entries) || !t.alive[id] {
		return false
	}
	val := CustomTexBinding{Tex0: tex0, Tex1: tex1}
	if t.entries[id] != val {
		t.entries[id] = val
		t.version++
	}
	return true
}

// Free returns binding slot id to the free list.
func (t *CustomBindingTable) Free(id uint16) bool {
	if t == nil || id == 0 || int(id) >= len(t.entries) || !t.alive[id] {
		return false
	}
	t.alive[id] = false
	t.entries[id] = CustomTexBinding{}
	t.free = append(t.free, id)
	t.version++
	return true
}

// Get returns the binding at id if alive.
func (t *CustomBindingTable) Get(id uint16) (CustomTexBinding, bool) {
	if t == nil || id == 0 || int(id) >= len(t.entries) || !t.alive[id] {
		return CustomTexBinding{}, false
	}
	return t.entries[id], true
}

// Entries returns the backing slice indexed by 1-based binding IDs (index 0 is zero).
func (t *CustomBindingTable) Entries() []CustomTexBinding {
	if t == nil || len(t.entries) <= 1 {
		return nil
	}
	return t.entries
}
