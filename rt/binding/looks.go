package binding

import "github.com/ekesti/etch/rt/motion"

// LookFlags identifies boolean interaction states driving a Look's weights.
type LookFlags uint8

const (
	LookHovered LookFlags = 1 << iota
	LookPressed
	LookFocused
	LookDisabled
)

// LookChannel selects a single animated 0..1 channel inside a Look.
type LookChannel uint8

const (
	ChannelHover LookChannel = iota
	ChannelPress
	ChannelFocus
	ChannelDisabled
)

// LookSpec configures spring/tween dynamics used when a Look transitions.
type LookSpec struct {
	HoverIn  motion.SpringSpec
	HoverOut motion.SpringSpec
	PressIn  motion.SpringSpec
	PressOut motion.SpringSpec
	FocusIn  motion.SpringSpec
	FocusOut motion.SpringSpec
	Disable  motion.SpringSpec
}

// DefaultLookSpec provides responsive desktop hover/press/focus springs.
var DefaultLookSpec = LookSpec{
	HoverIn:  motion.SpringSnappy,
	HoverOut: motion.SpringSpec{Stiffness: 320, Damping: 32, Mass: 1},
	PressIn:  motion.SpringSpec{Stiffness: 600, Damping: 40, Mass: 1},
	PressOut: motion.SpringSnappy,
	FocusIn:  motion.SpringSnappy,
	FocusOut: motion.SpringGentle,
	Disable:  motion.SpringGentle,
}

type lookSlot struct {
	alive        bool
	gen          uint32
	flags        LookFlags
	spec         LookSpec
	tracks       [4]motion.TrackID // [hover, press, focus, disabled]
	weights      [4]float32
	dirty        bool
	active       bool
	inActiveList bool
	colorDeps    []ColorBindingID
	brushDeps    []BrushBindingID
	layerDeps    []LayerBindingID
	linkDeps     []LinkID
	scopeDeps    []uint32
	exprHead     uint32
}

func (t *Table) lookSlotFor(id LookID) (uint32, *lookSlot) {
	if id == 0 {
		return 0, nil
	}
	idx, gen := unpackGenID(uint32(id))
	if idx == 0 || int(idx) >= len(t.looks) {
		return 0, nil
	}
	l := &t.looks[idx]
	if !l.alive || l.gen != gen {
		return 0, nil
	}
	return idx, l
}

// LiveLooks returns the number of currently allocated live LookIDs.
func (t *Table) LiveLooks() int {
	if t == nil || len(t.looks) <= 1 {
		return 0
	}
	return len(t.looks) - 1 - len(t.freeLooks)
}

// AddLook creates an interactive Look state handle.
func (t *Table) AddLook(spec LookSpec) LookID {
	if spec.HoverIn.Stiffness == 0 {
		spec = DefaultLookSpec
	}
	var idx uint32
	if n := len(t.freeLooks); n > 0 {
		idx = t.freeLooks[n-1]
		t.freeLooks = t.freeLooks[:n-1]
	} else {
		idx = uint32(len(t.looks))
		t.looks = append(t.looks, lookSlot{})
	}
	gen := nextGen12(t.looks[idx].gen)
	t.looks[idx] = lookSlot{alive: true, gen: gen, spec: spec}
	return makeLookID(idx, gen)
}

// FreeLook releases id, frees its motion tracks in mot (if non-nil), and marks dependents dirty.
func (t *Table) FreeLook(mot *motion.Manager, id LookID) {
	idx, l := t.lookSlotFor(id)
	if l == nil {
		return
	}
	if mot != nil {
		for ch := range 4 {
			if l.tracks[ch].IsValid() {
				mot.Release(l.tracks[ch])
			}
		}
	}
	if l.inActiveList {
		t.activeLooks = swapRemoveID(t.activeLooks, idx)
	}
	t.markLookDepsDirty(idx)
	t.freeExprEdgeList(&l.exprHead)
	for _, scID := range l.scopeDeps {
		t.Scopes.Mark(scID)
	}
	gen := l.gen
	*l = lookSlot{gen: gen}
	t.freeLooks = append(t.freeLooks, idx)
}

// WatchLook subscribes scopeID to structural change notifications when look's boolean flags flip.
func (t *Table) WatchLook(look LookID, scopeID uint32) {
	if _, l := t.lookSlotFor(look); l != nil {
		l.scopeDeps = appendUniqueID(l.scopeDeps, scopeID)
	}
}

// UnwatchLook unsubscribes scopeID from look flag-change notifications.
func (t *Table) UnwatchLook(look LookID, scopeID uint32) {
	if _, l := t.lookSlotFor(look); l != nil {
		l.scopeDeps = swapRemoveID(l.scopeDeps, scopeID)
	}
}

// SetLookFlag toggles a LookFlags bit (Hovered/Pressed/Focused/Disabled), launching
// or retargeting its underlying motion tracks in mot (or snapping when mot == nil).
// Reports true when the flag actually changed.
func (t *Table) SetLookFlag(mot *motion.Manager, id LookID, flag LookFlags, on bool) bool {
	idx, l := t.lookSlotFor(id)
	if l == nil {
		return false
	}
	var nextFlags LookFlags
	if on {
		nextFlags = l.flags | flag
	} else {
		nextFlags = l.flags &^ flag
	}
	if nextFlags == l.flags {
		return false
	}
	l.flags = nextFlags
	for _, scID := range l.scopeDeps {
		t.Scopes.Mark(scID)
	}

	updateCh := func(ch int, active bool, inSpec, outSpec motion.SpringSpec) {
		target := float32(0)
		sp := outSpec
		if active {
			target = 1
			sp = inSpec
		}
		if mot == nil {
			l.weights[ch] = target
			return
		}
		tr := &l.tracks[ch]
		if !tr.IsValid() || !mot.SetSpringTarget(*tr, target, &sp, nil) {
			*tr = mot.AddSpring(sp, l.weights[ch], target, nil)
		}
	}

	if flag&LookHovered != 0 {
		updateCh(int(ChannelHover), nextFlags&LookHovered != 0, l.spec.HoverIn, l.spec.HoverOut)
	}
	if flag&LookPressed != 0 {
		updateCh(int(ChannelPress), nextFlags&LookPressed != 0, l.spec.PressIn, l.spec.PressOut)
	}
	if flag&LookFocused != 0 {
		updateCh(int(ChannelFocus), nextFlags&LookFocused != 0, l.spec.FocusIn, l.spec.FocusOut)
	}
	if flag&LookDisabled != 0 {
		updateCh(int(ChannelDisabled), nextFlags&LookDisabled != 0, l.spec.Disable, l.spec.Disable)
	}

	if mot != nil && !l.inActiveList {
		l.inActiveList = true
		t.activeLooks = append(t.activeLooks, idx)
	}
	t.markLookDepsDirty(idx)
	return true
}

// LookFlagsOf returns the current flags on id.
func (t *Table) LookFlagsOf(id LookID) LookFlags {
	if _, l := t.lookSlotFor(id); l != nil {
		return l.flags
	}
	return 0
}

// SetLookSpec updates the spring/tween dynamics used for future transitions on id.
func (t *Table) SetLookSpec(id LookID, spec LookSpec) {
	if _, l := t.lookSlotFor(id); l != nil {
		if spec.HoverIn.Stiffness == 0 {
			spec = DefaultLookSpec
		}
		l.spec = spec
	}
}

// LookWeight returns the current [0..1] weight of channel ch on id.
func (t *Table) LookWeight(id LookID, ch LookChannel) float32 {
	if int(ch) >= 4 {
		return 0
	}
	if _, l := t.lookSlotFor(id); l != nil {
		return l.weights[ch]
	}
	return 0
}

// LookIsAtRest reports whether id has no active flags and all channels have settled to 0.
func (t *Table) LookIsAtRest(mot *motion.Manager, id LookID) bool {
	_, l := t.lookSlotFor(id)
	if l == nil {
		return true
	}
	if l.flags != 0 {
		return false
	}
	for ch := range 4 {
		tr := l.tracks[ch]
		if mot != nil && tr.IsValid() {
			if mot.IsActive(tr) {
				return false
			}
			if v, ok := mot.Value(tr); ok && clamp01f(v) != 0 {
				return false
			}
		} else if l.weights[ch] != 0 {
			return false
		}
	}
	return true
}

func (t *Table) markLookDepsDirty(idx uint32) {
	l := &t.looks[idx]
	for _, cid := range l.colorDeps {
		t.markColorDirty(cid)
	}
	for _, bid := range l.brushDeps {
		t.markBrushDirty(bid)
	}
	for _, lid := range l.layerDeps {
		t.markLayerDirty(lid)
	}
	for _, lk := range l.linkDeps {
		t.markLinkDirty(lk)
	}
	for edge := l.exprHead; edge != 0; edge = t.exprEdges[edge].next {
		t.markExprDirty(t.exprEdges[edge].target, false)
	}
}
