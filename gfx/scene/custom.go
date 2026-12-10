package scene

const (
	// CustomBindBackdrop requests capturing and binding the rendered backdrop (optionally
	// blurred by BackdropBlur DIPs) as tex0 when the bound MaterialDesc sets ReadsBackdrop.
	CustomBindBackdrop uint32 = 1 << 0
)

// CustomTexBinding stores up to 4 ExternalTexture IDs, optional Material ID, and
// backdrop-capture parameters referenced by KindCustom items.
type CustomTexBinding struct {
	Tex          [4]uint16
	MatID        uint16
	_            uint16
	BackdropBlur float32
	Flags        uint32
}

// PackCustomRef packs a 16-bit MaterialID and 16-bit CustomBindingID into CullBounds.PSOBucket
// so KindCustom items never collide with corner-radius data in Item.Extra0.
func PackCustomRef(matID, bindID uint16) uint32 {
	return uint32(matID) | (uint32(bindID) << 16)
}

// UnpackCustomRef extracts (matID, bindID) from CullBounds.PSOBucket.
func UnpackCustomRef(v uint32) (matID, bindID uint16) {
	return uint16(v & 0xFFFF), uint16(v >> 16)
}

// ResolveCustomItem resolves (matID, bindID) for KindCustom item itemIdx in sc without reading Item.Extra0.
func ResolveCustomItem(sc *GPUScene, itemIdx uint32) (matID, bindID uint16) {
	if sc == nil || int(itemIdx) >= len(sc.Items) {
		return 0, 0
	}
	if int(itemIdx) < len(sc.Bounds) {
		matID, bindID = UnpackCustomRef(sc.Bounds[itemIdx].PSOBucket)
		if matID == 0 && bindID > 0 && int(bindID) < len(sc.CustomBindings) {
			matID = sc.CustomBindings[bindID].MatID
		}
		if matID != 0 || bindID != 0 {
			return matID, bindID
		}
	}
	it := sc.Items[itemIdx]
	_, pid, aux := UnpackItemKind(it.Kind)
	_, flags := UnpackXFFlags(it.XFFlags)
	if aux != 0 {
		return uint16(aux), 0
	}
	if flags&FlagParamColor == 0 && pid > 0 && int(pid) >= len(sc.Params) {
		return uint16(pid), 0
	}
	return 0, 0
}

// CustomBindingTable is a lightweight retained slot table storing 4-texture and
// backdrop bindings referenced by 1-based CustomPrimitiveMultiTex ExtraParamIDs.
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

// Alloc allocates a 1-based binding ID for bind.
func (t *CustomBindingTable) Alloc(bind CustomTexBinding) (uint16, bool) {
	if t == nil {
		return 0, false
	}
	var id uint16
	if n := len(t.free); n > 0 {
		id = t.free[n-1]
		t.free = t.free[:n-1]
		t.entries[id] = bind
		t.alive[id] = true
		t.version++
		return id, true
	}
	if len(t.entries) >= 65535 {
		return 0, false
	}
	id = uint16(len(t.entries))
	t.entries = append(t.entries, bind)
	t.alive = append(t.alive, true)
	t.version++
	return id, true
}

// Set updates binding slot id in place.
func (t *CustomBindingTable) Set(id uint16, bind CustomTexBinding) bool {
	if t == nil || id == 0 || int(id) >= len(t.entries) || !t.alive[id] {
		return false
	}
	if t.entries[id] != bind {
		t.entries[id] = bind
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
