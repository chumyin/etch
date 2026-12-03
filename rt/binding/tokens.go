package binding

import "github.com/ekesti/etch/rt/motion"

type tokenSlot struct {
	alive     bool
	gen       uint32
	epoch     uint64
	color     [4]float32
	colorDeps []ColorBindingID
	brushDeps []BrushBindingID
	scopeDeps []uint32
}

// AddColorToken creates a theme/palette color token initialized to premulRGBA.
func (t *Table) AddColorToken(premulRGBA [4]float32) TokenID {
	var id TokenID
	if n := len(t.freeTokens); n > 0 {
		id = t.freeTokens[n-1]
		t.freeTokens = t.freeTokens[:n-1]
	} else {
		id = TokenID(len(t.tokens))
		t.tokens = append(t.tokens, tokenSlot{})
	}
	gen := t.tokens[id].gen + 1
	if gen == 0 {
		gen = 1
	}
	t.tokens[id] = tokenSlot{alive: true, gen: gen, epoch: t.epoch, color: premulRGBA}
	return id
}

// FreeToken releases tok and marks any surviving dependents dirty.
func (t *Table) FreeToken(tok TokenID) {
	if tok == 0 || int(tok) >= len(t.tokens) || !t.tokens[tok].alive {
		return
	}
	slot := &t.tokens[tok]
	for _, cid := range slot.colorDeps {
		t.markColorDirty(cid)
	}
	for _, bid := range slot.brushDeps {
		t.markBrushDirty(bid)
	}
	for _, scID := range slot.scopeDeps {
		t.Scopes.Mark(scID)
	}
	gen := slot.gen
	*slot = tokenSlot{gen: gen}
	t.freeTokens = append(t.freeTokens, tok)
}

// SetTokenColor updates tok and marks dependent bindings + watched scopes dirty.
func (t *Table) SetTokenColor(tok TokenID, premulRGBA [4]float32) bool {
	if tok == 0 || int(tok) >= len(t.tokens) || !t.tokens[tok].alive {
		return false
	}
	slot := &t.tokens[tok]
	if slot.color == premulRGBA {
		return true
	}
	slot.color = premulRGBA
	t.epoch++
	slot.epoch = t.epoch
	for _, cid := range slot.colorDeps {
		t.markColorDirty(cid)
	}
	for _, bid := range slot.brushDeps {
		t.markBrushDirty(bid)
	}
	for _, scID := range slot.scopeDeps {
		t.Scopes.Mark(scID)
	}
	return true
}

// WatchToken subscribes scopeID to dirty notifications when tok changes.
func (t *Table) WatchToken(tok TokenID, scopeID uint32) {
	if tok == 0 || int(tok) >= len(t.tokens) || !t.tokens[tok].alive {
		return
	}
	t.tokens[tok].scopeDeps = appendUniqueID(t.tokens[tok].scopeDeps, scopeID)
}

// UnwatchToken unsubscribes scopeID from tok dirty notifications.
func (t *Table) UnwatchToken(tok TokenID, scopeID uint32) {
	if tok == 0 || int(tok) >= len(t.tokens) || !t.tokens[tok].alive {
		return
	}
	t.tokens[tok].scopeDeps = swapRemoveID(t.tokens[tok].scopeDeps, scopeID)
}

func (t *Table) tokenColor(tok TokenID) [4]float32 {
	if tok == 0 || int(tok) >= len(t.tokens) || !t.tokens[tok].alive {
		return [4]float32{}
	}
	return t.tokens[tok].color
}

type scalarSlot struct {
	alive        bool
	dirty        bool
	active       bool
	inActiveList bool
	gen          uint32
	value        float32
	track        motion.TrackID
	colorDeps    []ColorBindingID
	brushDeps    []BrushBindingID
	linkDeps     []LinkID
	scopeDeps    []uint32
	exprHead     uint32
}

func (t *Table) scalarSlotFor(id ScalarID) (uint32, *scalarSlot) {
	if id == 0 {
		return 0, nil
	}
	idx, gen := unpackGenID(uint32(id))
	if idx == 0 || int(idx) >= len(t.scalars) {
		return 0, nil
	}
	s := &t.scalars[idx]
	if !s.alive || s.gen != gen {
		return 0, nil
	}
	return idx, s
}

func (t *Table) scalarValueOrZero(id ScalarID) float32 {
	if _, s := t.scalarSlotFor(id); s != nil {
		return s.value
	}
	return 0
}

// AddScalar creates a generic float32 binding channel initialized to initial.
func (t *Table) AddScalar(initial float32) ScalarID {
	var idx uint32
	if n := len(t.freeScalars); n > 0 {
		idx = t.freeScalars[n-1]
		t.freeScalars = t.freeScalars[:n-1]
	} else {
		idx = uint32(len(t.scalars))
		t.scalars = append(t.scalars, scalarSlot{})
	}
	gen := nextGen12(t.scalars[idx].gen)
	t.scalars[idx] = scalarSlot{alive: true, gen: gen, value: initial}
	return makeScalarID(idx, gen)
}

// AddScalarTrack creates a generic scalar channel bound to mot TrackID tr.
func (t *Table) AddScalarTrack(track motion.TrackID, initial float32) ScalarID {
	id := t.AddScalar(initial)
	if track.IsValid() {
		t.SetScalarTrack(id, track)
	}
	return id
}

// SetScalar writes v onto scalar id and marks dependents dirty when changed.
func (t *Table) SetScalar(id ScalarID, v float32) bool {
	idx, s := t.scalarSlotFor(id)
	if s == nil {
		return false
	}
	if s.value == v {
		return true
	}
	s.value = v
	s.dirty = true
	t.markScalarDepsDirty(idx, true)
	return true
}

// SetScalarTrack attaches or replaces the motion.TrackID driving scalar id.
func (t *Table) SetScalarTrack(id ScalarID, track motion.TrackID) bool {
	idx, s := t.scalarSlotFor(id)
	if s == nil {
		return false
	}
	hadTrack := s.track.IsValid()
	hasTrack := track.IsValid()
	s.track = track
	if hasTrack && !hadTrack {
		t.trackScalars = append(t.trackScalars, idx)
	} else if !hasTrack && hadTrack {
		t.trackScalars = swapRemoveID(t.trackScalars, idx)
	}
	if hasTrack && !s.inActiveList {
		s.inActiveList = true
		t.activeScalars = append(t.activeScalars, idx)
	}
	s.dirty = true
	t.markScalarDepsDirty(idx, false)
	return true
}

// ScalarValue reads the current cached value of scalar id.
func (t *Table) ScalarValue(id ScalarID) (float32, bool) {
	if _, s := t.scalarSlotFor(id); s != nil {
		return s.value, true
	}
	return 0, false
}

// WatchScalar subscribes scopeID to dirty notifications when scalar id changes value.
func (t *Table) WatchScalar(id ScalarID, scopeID uint32) {
	if _, s := t.scalarSlotFor(id); s != nil {
		s.scopeDeps = appendUniqueID(s.scopeDeps, scopeID)
	}
}

// UnwatchScalar unsubscribes scopeID from scalar id notifications.
func (t *Table) UnwatchScalar(id ScalarID, scopeID uint32) {
	if _, s := t.scalarSlotFor(id); s != nil {
		s.scopeDeps = swapRemoveID(s.scopeDeps, scopeID)
	}
}

// FreeScalar releases id, clears track registration, and marks dependents dirty.
func (t *Table) FreeScalar(mot *motion.Manager, id ScalarID) {
	idx, s := t.scalarSlotFor(id)
	if s == nil {
		return
	}
	if mot != nil && s.track.IsValid() {
		mot.Release(s.track)
	}
	if s.track.IsValid() {
		t.trackScalars = swapRemoveID(t.trackScalars, idx)
	}
	if s.inActiveList {
		t.activeScalars = swapRemoveID(t.activeScalars, idx)
	}
	t.markScalarDepsDirty(idx, true)
	t.freeExprEdgeList(&s.exprHead)
	gen := s.gen
	*s = scalarSlot{gen: gen}
	t.freeScalars = append(t.freeScalars, idx)
}

func (t *Table) markScalarDepsDirty(idx uint32, markScopes bool) {
	s := &t.scalars[idx]
	for _, cid := range s.colorDeps {
		t.markColorDirty(cid)
	}
	for _, bid := range s.brushDeps {
		t.markBrushDirty(bid)
	}
	for _, lk := range s.linkDeps {
		t.markLinkDirty(lk)
	}
	for edge := s.exprHead; edge != 0; edge = t.exprEdges[edge].next {
		t.markExprDirty(t.exprEdges[edge].target, false)
	}
	if markScopes {
		for _, scID := range s.scopeDeps {
			t.Scopes.Mark(scID)
		}
	}
}
