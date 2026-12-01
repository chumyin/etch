package binding

import (
	"math"
	"math/bits"
	"time"

	"github.com/ekesti/etch/internal/motion"
	"github.com/ekesti/etch/internal/platform"
	"github.com/ekesti/etch/internal/scene"
)

// Dense handle types (0 is unset/invalid).
type (
	TokenID        uint32
	LookID         uint32
	ColorBindingID uint32
	BrushBindingID uint32
	LayerBindingID uint32
	LinkID         uint32
)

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
	HoverIn   motion.SpringSpec
	HoverOut  motion.SpringSpec
	PressIn   motion.SpringSpec
	PressOut  motion.SpringSpec
	FocusIn   motion.SpringSpec
	FocusOut  motion.SpringSpec
	Disable   motion.SpringSpec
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

type tokenSlot struct {
	alive     bool
	gen       uint32
	epoch     uint64
	color     [4]float32
	scalar    float32
	brush     scene.BrushGPU
	colorDeps []ColorBindingID
	brushDeps []BrushBindingID
	scopeDeps []uint32
}

type lookSlot struct {
	alive     bool
	gen       uint32
	flags     LookFlags
	spec      LookSpec
	tracks    [4]motion.TrackID // [hover, press, focus, disabled]
	weights   [4]float32
	dirty     bool
	active    bool
	colorDeps []ColorBindingID
	brushDeps []BrushBindingID
	layerDeps []LayerBindingID
	linkDeps  []LinkID
	scopeDeps []uint32
}

// ColorBindingSpec declaratively composes a GPU ParamEntry from Tokens + Look + Motion.
type ColorBindingSpec struct {
	Target        scene.ParamID
	Base          TokenID
	Hover         TokenID
	Press         TokenID
	Focus         TokenID
	Disabled      TokenID
	Look          LookID
	Mix           MixSpace
	OpacityMotion motion.TrackID
	Scalars       [4]float32
}

type colorBindSlot struct {
	alive       bool
	initialized bool
	dirty       bool
	lastMotion  bool
	gen         uint32
	spec        ColorBindingSpec
	last        scene.ParamEntry
}

// BrushBindingSpec declaratively composes a GPU BrushGPU fill from Tokens + Look.
type BrushBindingSpec struct {
	Target     scene.BrushID
	Kind       scene.BrushKind
	Flags      uint32
	P0         [2]float32
	P1         [2]float32
	Stops      [2]float32
	StartBase  TokenID
	StartHover TokenID
	StartPress TokenID
	StartFocus TokenID
	EndBase    TokenID
	EndHover   TokenID
	EndPress   TokenID
	EndFocus   TokenID
	Look       LookID
	Mix        MixSpace
}

type brushBindSlot struct {
	alive       bool
	initialized bool
	dirty       bool
	gen         uint32
	spec        BrushBindingSpec
	last        scene.BrushGPU
}

// LayerBindingSpec declaratively composes a LayerGPU slot from layout base coords,
// Scroll/Spring/Tween motion tracks, and optional interaction look offsets.
type LayerBindingSpec struct {
	Target      scene.LayerID
	BaseX       float32
	BaseY       float32
	BaseScaleX  float32 // 0 defaults to 1
	BaseScaleY  float32 // 0 defaults to 1
	BaseRot     float32
	BaseOpacity float32

	ScrollX    motion.TrackID
	ScrollY    motion.TrackID
	TranslateX motion.TrackID
	TranslateY motion.TrackID
	ScaleX     motion.TrackID
	ScaleY     motion.TrackID
	Rotation   motion.TrackID
	Opacity    motion.TrackID

	Look          LookID
	HoverLiftY    float32
	HoverOpacity  float32 // optional hover opacity multiplier when non-zero
	PressScale    float32 // e.g. 0.97 on press when non-zero
	HasClip       bool
	ClipFlags     scene.LayerFlags
	BaseClip      platform.RectF
	BaseClipRadii [4]float32
	ClipMaskSlot  uint16
}

type layerBindSlot struct {
	alive       bool
	initialized bool
	dirty       bool
	lastMotion  bool
	gen         uint32
	spec        LayerBindingSpec
	lastTr      scene.Transform2D
	lastOpacity float32
	lastClip    platform.RectF
}

// LinkTargetKind identifies which GPU field a Tier-2 Link drives.
type LinkTargetKind uint8

const (
	LinkLayerDX LinkTargetKind = iota
	LinkLayerDY
	LinkLayerScale
	LinkLayerRot
	LinkLayerOpacity
	LinkLayerClipW
	LinkLayerClipH
	LinkParamAlpha
	LinkParamScalar0
	LinkParamScalar1
	LinkParamScalar2
	LinkParamScalar3
)

const (
	linkLayerBitDX uint16 = 1 << iota
	linkLayerBitDY
	linkLayerBitScale
	linkLayerBitRot
	linkLayerBitAlpha
	linkLayerBitClipW
	linkLayerBitClipH
	linkLayerBitActive
)

const (
	linkParamBitAlpha uint8 = 1 << iota
	linkParamBitScalar0
	linkParamBitScalar1
	linkParamBitScalar2
	linkParamBitScalar3
	linkParamBitActive
)

// LinkSpec maps a scalar Motion track or Look channel through [InMin..InMax] ->
// [OutMin..OutMax] directly onto a GPU slot.
type LinkSpec struct {
	Motion     motion.TrackID
	Look       LookID
	Channel    LookChannel
	TargetKind LinkTargetKind
	LayerBind  LayerBindingID
	ColorBind  ColorBindingID
	InMin      float32
	InMax      float32
	OutMin     float32
	OutMax     float32
	Clamp      bool
}

type linkSlot struct {
	alive      bool
	dirty      bool
	lastActive bool
	targetGen  uint32
	spec       LinkSpec
	last       float32
	lastSrc    float32
}

// ScopeSet stores dirty L2 ScopeIDs in a flat uint64 bitset with zero allocations.
type ScopeSet struct {
	bits []uint64
}

// Mark marks scopeID dirty in the bitset.
func (s *ScopeSet) Mark(scopeID uint32) {
	word := int(scopeID >> 6)
	if word >= len(s.bits) {
		grow := make([]uint64, word+1)
		copy(grow, s.bits)
		s.bits = grow
	}
	s.bits[word] |= 1 << (scopeID & 63)
}

// HasDirty reports whether any scope bit is set.
func (s *ScopeSet) HasDirty() bool {
	for _, w := range s.bits {
		if w != 0 {
			return true
		}
	}
	return false
}

// Count returns the number of dirty ScopeIDs currently marked in s.
func (s *ScopeSet) Count() uint32 {
	if s == nil {
		return 0
	}
	var total uint32
	for _, w := range s.bits {
		if w != 0 {
			total += uint32(bits.OnesCount64(w))
		}
	}
	return total
}

// Drain appends all dirty ScopeIDs in ascending order into dst[:0] and clears s.
func (s *ScopeSet) Drain(dst []uint32) []uint32 {
	out := dst[:0]
	for wi, w := range s.bits {
		if w == 0 {
			continue
		}
		s.bits[wi] = 0
		base := uint32(wi) << 6
		for w != 0 {
			b := bits.TrailingZeros64(w)
			out = append(out, base+uint32(b))
			w &= w - 1
		}
	}
	return out
}

// Table owns dense binding registries, tokens, Looks, Tier-2 range-mapped links,
// and ScopeSet watch lists for one retained Surface.
type Table struct {
	epoch  uint64
	tokens []tokenSlot
	looks  []lookSlot
	colors []colorBindSlot
	brushes []brushBindSlot
	layers []layerBindSlot
	links  []linkSlot

	freeTokens  []TokenID
	freeLooks   []LookID
	freeColors  []ColorBindingID
	freeBrushes []BrushBindingID
	freeLayers  []LayerBindingID
	freeLinks   []LinkID

	dirtyColors       []ColorBindingID
	dirtyBrushes      []BrushBindingID
	dirtyLayers       []LayerBindingID
	dirtyLinks        []LinkID
	clearMotionLayers []scene.LayerID
	forceLinkEval     bool

	Scopes ScopeSet

	// Scratch per-frame deltas accumulated from active Links before applying to layers/params.
	linkDX          []float32
	linkDY          []float32
	linkScale       []float32
	linkRot         []float32
	linkAlpha       []float32
	linkClipW       []float32
	linkClipH       []float32
	linkHasLayer    []uint16
	linkParamScalar [][4]float32
	linkParamAlpha  []float32
	linkHasParam    []uint8
}

// NewTable constructs a binding Table with reserved sentinel 0 slots.
func NewTable() *Table {
	return &Table{
		epoch:   1,
		tokens:  make([]tokenSlot, 1, 32),
		looks:   make([]lookSlot, 1, 32),
		colors:  make([]colorBindSlot, 1, 32),
		brushes: make([]brushBindSlot, 1, 16),
		layers:  make([]layerBindSlot, 1, 32),
		links:   make([]linkSlot, 1, 16),
	}
}

// Reset clears all tokens, looks, bindings, links, and scratch buffers cleanly.
func (t *Table) Reset() {
	if t == nil {
		return
	}
	clear(t.tokens[1:])
	t.tokens = t.tokens[:1]
	t.freeTokens = t.freeTokens[:0]
	clear(t.looks[1:])
	t.looks = t.looks[:1]
	t.freeLooks = t.freeLooks[:0]
	clear(t.colors[1:])
	t.colors = t.colors[:1]
	t.freeColors = t.freeColors[:0]
	clear(t.brushes[1:])
	t.brushes = t.brushes[:1]
	t.freeBrushes = t.freeBrushes[:0]
	clear(t.layers[1:])
	t.layers = t.layers[:1]
	t.freeLayers = t.freeLayers[:0]
	clear(t.links[1:])
	t.links = t.links[:1]
	t.freeLinks = t.freeLinks[:0]
	t.dirtyColors = t.dirtyColors[:0]
	t.dirtyBrushes = t.dirtyBrushes[:0]
	t.dirtyLayers = t.dirtyLayers[:0]
	t.dirtyLinks = t.dirtyLinks[:0]
	t.clearMotionLayers = t.clearMotionLayers[:0]
	clear(t.Scopes.bits)
	t.forceLinkEval = false
	t.epoch++
}

// Epoch returns the monotonic table mutation epoch.
func (t *Table) Epoch() uint64 { return t.epoch }

// LiveBindings returns the number of currently allocated color, brush, layer,
// and link bindings across t in O(1).
func (t *Table) LiveBindings() int {
	if t == nil {
		return 0
	}
	return max(len(t.colors)-1-len(t.freeColors), 0) +
		max(len(t.brushes)-1-len(t.freeBrushes), 0) +
		max(len(t.layers)-1-len(t.freeLayers), 0) +
		max(len(t.links)-1-len(t.freeLinks), 0)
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
	t.tokens[id] = tokenSlot{alive: true, gen: gen, epoch: t.epoch, color: premulRGBA, scalar: 1}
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
	t.tokens[tok].scopeDeps = append(t.tokens[tok].scopeDeps, scopeID)
}

// AddLook creates an interactive Look state handle.
func (t *Table) AddLook(spec LookSpec) LookID {
	if spec.HoverIn.Stiffness == 0 {
		spec = DefaultLookSpec
	}
	var id LookID
	if n := len(t.freeLooks); n > 0 {
		id = t.freeLooks[n-1]
		t.freeLooks = t.freeLooks[:n-1]
	} else {
		id = LookID(len(t.looks))
		t.looks = append(t.looks, lookSlot{})
	}
	gen := t.looks[id].gen + 1
	if gen == 0 {
		gen = 1
	}
	t.looks[id] = lookSlot{alive: true, gen: gen, spec: spec}
	return id
}

// FreeLook releases id, frees its motion tracks in mot (if non-nil), and marks dependents dirty.
func (t *Table) FreeLook(mot *motion.Manager, id LookID) {
	if id == 0 || int(id) >= len(t.looks) || !t.looks[id].alive {
		return
	}
	l := &t.looks[id]
	if mot != nil {
		for ch := range 4 {
			if l.tracks[ch].IsValid() {
				mot.Release(l.tracks[ch])
			}
		}
	}
	t.markLookDepsDirty(id)
	for _, scID := range l.scopeDeps {
		t.Scopes.Mark(scID)
	}
	gen := l.gen
	*l = lookSlot{gen: gen}
	t.freeLooks = append(t.freeLooks, id)
}

// WatchLook subscribes scopeID to structural change notifications when look's boolean flags flip.
func (t *Table) WatchLook(look LookID, scopeID uint32) {
	if look == 0 || int(look) >= len(t.looks) || !t.looks[look].alive {
		return
	}
	t.looks[look].scopeDeps = append(t.looks[look].scopeDeps, scopeID)
}

// SetLookFlag toggles a LookFlags bit (Hovered/Pressed/Focused/Disabled), launching
// or retargeting its underlying motion tracks in mot (or snapping when mot == nil).
// Reports true when the flag actually changed.
func (t *Table) SetLookFlag(mot *motion.Manager, id LookID, flag LookFlags, on bool) bool {
	if id == 0 || int(id) >= len(t.looks) || !t.looks[id].alive {
		return false
	}
	l := &t.looks[id]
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

	t.markLookDepsDirty(id)
	return true
}

// LookFlagsOf returns the current flags on id.
func (t *Table) LookFlagsOf(id LookID) LookFlags {
	if id == 0 || int(id) >= len(t.looks) || !t.looks[id].alive {
		return 0
	}
	return t.looks[id].flags
}

func (t *Table) markLookDepsDirty(id LookID) {
	l := &t.looks[id]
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
}

func appendUniqueID[T comparable](dst []T, id T) []T {
	for _, x := range dst {
		if x == id {
			return dst
		}
	}
	return append(dst, id)
}

func swapRemoveID[T comparable](dst []T, id T) []T {
	for i := len(dst) - 1; i >= 0; i-- {
		if dst[i] == id {
			last := len(dst) - 1
			dst[i] = dst[last]
			dst = dst[:last]
		}
	}
	return dst
}

// AddColorBinding registers a composed ColorBinding driving spec.Target ParamID.
func (t *Table) AddColorBinding(spec ColorBindingSpec) ColorBindingID {
	var id ColorBindingID
	if n := len(t.freeColors); n > 0 {
		id = t.freeColors[n-1]
		t.freeColors = t.freeColors[:n-1]
	} else {
		id = ColorBindingID(len(t.colors))
		t.colors = append(t.colors, colorBindSlot{})
	}
	gen := t.colors[id].gen + 1
	if gen == 0 {
		gen = 1
	}
	t.colors[id] = colorBindSlot{alive: true, gen: gen, spec: spec}
	for _, tok := range [5]TokenID{spec.Base, spec.Hover, spec.Press, spec.Focus, spec.Disabled} {
		if tok != 0 && int(tok) < len(t.tokens) && t.tokens[tok].alive {
			t.tokens[tok].colorDeps = appendUniqueID(t.tokens[tok].colorDeps, id)
		}
	}
	if spec.Look != 0 && int(spec.Look) < len(t.looks) && t.looks[spec.Look].alive {
		t.looks[spec.Look].colorDeps = appendUniqueID(t.looks[spec.Look].colorDeps, id)
	}
	t.markColorDirty(id)
	return id
}

// FreeColorBinding releases id and cleans reverse dependencies without disturbing scene.ParamTable directly.
func (t *Table) FreeColorBinding(id ColorBindingID) {
	if id == 0 || int(id) >= len(t.colors) || !t.colors[id].alive {
		return
	}
	cb := &t.colors[id]
	for _, tok := range [5]TokenID{cb.spec.Base, cb.spec.Hover, cb.spec.Press, cb.spec.Focus, cb.spec.Disabled} {
		if tok != 0 && int(tok) < len(t.tokens) && t.tokens[tok].alive {
			t.tokens[tok].colorDeps = swapRemoveID(t.tokens[tok].colorDeps, id)
		}
	}
	if cb.spec.Look != 0 && int(cb.spec.Look) < len(t.looks) && t.looks[cb.spec.Look].alive {
		t.looks[cb.spec.Look].colorDeps = swapRemoveID(t.looks[cb.spec.Look].colorDeps, id)
	}
	if int(id) < len(t.linkHasParam) {
		t.linkHasParam[id] = 0
		t.linkParamAlpha[id] = 1
		t.linkParamScalar[id] = [4]float32{}
	}
	gen := cb.gen
	*cb = colorBindSlot{gen: gen}
	t.freeColors = append(t.freeColors, id)
}

// AddBrushBinding registers a composed BrushBinding driving spec.Target BrushID.
func (t *Table) AddBrushBinding(spec BrushBindingSpec) BrushBindingID {
	var id BrushBindingID
	if n := len(t.freeBrushes); n > 0 {
		id = t.freeBrushes[n-1]
		t.freeBrushes = t.freeBrushes[:n-1]
	} else {
		id = BrushBindingID(len(t.brushes))
		t.brushes = append(t.brushes, brushBindSlot{})
	}
	gen := t.brushes[id].gen + 1
	if gen == 0 {
		gen = 1
	}
	t.brushes[id] = brushBindSlot{alive: true, gen: gen, spec: spec}
	for _, tok := range [8]TokenID{
		spec.StartBase, spec.StartHover, spec.StartPress, spec.StartFocus,
		spec.EndBase, spec.EndHover, spec.EndPress, spec.EndFocus,
	} {
		if tok != 0 && int(tok) < len(t.tokens) && t.tokens[tok].alive {
			t.tokens[tok].brushDeps = appendUniqueID(t.tokens[tok].brushDeps, id)
		}
	}
	if spec.Look != 0 && int(spec.Look) < len(t.looks) && t.looks[spec.Look].alive {
		t.looks[spec.Look].brushDeps = appendUniqueID(t.looks[spec.Look].brushDeps, id)
	}
	t.markBrushDirty(id)
	return id
}

// FreeBrushBinding releases id and removes reverse dependencies.
func (t *Table) FreeBrushBinding(id BrushBindingID) {
	if id == 0 || int(id) >= len(t.brushes) || !t.brushes[id].alive {
		return
	}
	bb := &t.brushes[id]
	for _, tok := range [8]TokenID{
		bb.spec.StartBase, bb.spec.StartHover, bb.spec.StartPress, bb.spec.StartFocus,
		bb.spec.EndBase, bb.spec.EndHover, bb.spec.EndPress, bb.spec.EndFocus,
	} {
		if tok != 0 && int(tok) < len(t.tokens) && t.tokens[tok].alive {
			t.tokens[tok].brushDeps = swapRemoveID(t.tokens[tok].brushDeps, id)
		}
	}
	if bb.spec.Look != 0 && int(bb.spec.Look) < len(t.looks) && t.looks[bb.spec.Look].alive {
		t.looks[bb.spec.Look].brushDeps = swapRemoveID(t.looks[bb.spec.Look].brushDeps, id)
	}
	gen := bb.gen
	*bb = brushBindSlot{gen: gen}
	t.freeBrushes = append(t.freeBrushes, id)
}

// AddLayerBinding registers a composed LayerBinding driving spec.Target LayerID.
func (t *Table) AddLayerBinding(spec LayerBindingSpec) LayerBindingID {
	if spec.BaseScaleX == 0 {
		spec.BaseScaleX = 1
	}
	if spec.BaseScaleY == 0 {
		spec.BaseScaleY = 1
	}
	var id LayerBindingID
	if n := len(t.freeLayers); n > 0 {
		id = t.freeLayers[n-1]
		t.freeLayers = t.freeLayers[:n-1]
	} else {
		id = LayerBindingID(len(t.layers))
		t.layers = append(t.layers, layerBindSlot{})
	}
	gen := t.layers[id].gen + 1
	if gen == 0 {
		gen = 1
	}
	t.layers[id] = layerBindSlot{alive: true, gen: gen, spec: spec}
	if spec.Look != 0 && int(spec.Look) < len(t.looks) && t.looks[spec.Look].alive {
		t.looks[spec.Look].layerDeps = appendUniqueID(t.looks[spec.Look].layerDeps, id)
	}
	t.markLayerDirty(id)
	return id
}

// SetLayerBase updates the layout base coordinates/opacity of LayerBinding id and marks dirty.
func (t *Table) SetLayerBase(id LayerBindingID, x, y, scaleX, scaleY, rot, opacity float32) {
	if id == 0 || int(id) >= len(t.layers) || !t.layers[id].alive {
		return
	}
	if scaleX == 0 {
		scaleX = 1
	}
	if scaleY == 0 {
		scaleY = 1
	}
	s := &t.layers[id].spec
	if s.BaseX == x && s.BaseY == y && s.BaseScaleX == scaleX && s.BaseScaleY == scaleY && s.BaseRot == rot && s.BaseOpacity == opacity {
		return
	}
	s.BaseX, s.BaseY, s.BaseScaleX, s.BaseScaleY, s.BaseRot, s.BaseOpacity = x, y, scaleX, scaleY, rot, opacity
	t.markLayerDirty(id)
}

// FreeLayerBinding releases id, clears reverse dependencies, and queues clearing
// LayerInMotion on the target layer if it was mid-motion.
func (t *Table) FreeLayerBinding(id LayerBindingID) {
	if id == 0 || int(id) >= len(t.layers) || !t.layers[id].alive {
		return
	}
	lb := &t.layers[id]
	if lb.spec.Look != 0 && int(lb.spec.Look) < len(t.looks) && t.looks[lb.spec.Look].alive {
		t.looks[lb.spec.Look].layerDeps = swapRemoveID(t.looks[lb.spec.Look].layerDeps, id)
	}
	if lb.lastMotion && lb.spec.Target != 0 {
		t.clearMotionLayers = append(t.clearMotionLayers, lb.spec.Target)
	}
	if int(id) < len(t.linkHasLayer) {
		t.linkHasLayer[id] = 0
		t.linkDX[id] = 0
		t.linkDY[id] = 0
		t.linkScale[id] = 1
		t.linkRot[id] = 0
		t.linkAlpha[id] = 1
		t.linkClipW[id] = 0
		t.linkClipH[id] = 0
	}
	gen := lb.gen
	*lb = layerBindSlot{gen: gen}
	t.freeLayers = append(t.freeLayers, id)
}

// AddLink registers a Tier-2 declarative range-mapped link.
func (t *Table) AddLink(spec LinkSpec) LinkID {
	var id LinkID
	if n := len(t.freeLinks); n > 0 {
		id = t.freeLinks[n-1]
		t.freeLinks = t.freeLinks[:n-1]
	} else {
		id = LinkID(len(t.links))
		t.links = append(t.links, linkSlot{})
	}
	var targGen uint32
	if spec.LayerBind != 0 && int(spec.LayerBind) < len(t.layers) && t.layers[spec.LayerBind].alive {
		targGen = t.layers[spec.LayerBind].gen
	} else if spec.ColorBind != 0 && int(spec.ColorBind) < len(t.colors) && t.colors[spec.ColorBind].alive {
		targGen = t.colors[spec.ColorBind].gen
	}
	t.links[id] = linkSlot{alive: true, targetGen: targGen, spec: spec}
	if spec.Look != 0 && int(spec.Look) < len(t.looks) && t.looks[spec.Look].alive {
		t.looks[spec.Look].linkDeps = appendUniqueID(t.looks[spec.Look].linkDeps, id)
	}
	t.markLinkDirty(id)
	return id
}

// FreeLink releases id and recomputes link accumulators on the next Flush.
func (t *Table) FreeLink(id LinkID) {
	if id == 0 || int(id) >= len(t.links) || !t.links[id].alive {
		return
	}
	lk := &t.links[id]
	if lk.spec.Look != 0 && int(lk.spec.Look) < len(t.looks) && t.looks[lk.spec.Look].alive {
		t.looks[lk.spec.Look].linkDeps = swapRemoveID(t.looks[lk.spec.Look].linkDeps, id)
	}
	if lk.spec.LayerBind != 0 && int(lk.spec.LayerBind) < len(t.layers) &&
		t.layers[lk.spec.LayerBind].alive && t.layers[lk.spec.LayerBind].gen == lk.targetGen {
		t.markLayerDirty(lk.spec.LayerBind)
	}
	if lk.spec.ColorBind != 0 && int(lk.spec.ColorBind) < len(t.colors) &&
		t.colors[lk.spec.ColorBind].alive && t.colors[lk.spec.ColorBind].gen == lk.targetGen {
		t.markColorDirty(lk.spec.ColorBind)
	}
	*lk = linkSlot{}
	t.forceLinkEval = true
	t.freeLinks = append(t.freeLinks, id)
}

func (t *Table) markColorDirty(id ColorBindingID) {
	if int(id) < len(t.colors) && t.colors[id].alive && !t.colors[id].dirty {
		t.colors[id].dirty = true
		t.dirtyColors = append(t.dirtyColors, id)
	}
}

func (t *Table) markBrushDirty(id BrushBindingID) {
	if int(id) < len(t.brushes) && t.brushes[id].alive && !t.brushes[id].dirty {
		t.brushes[id].dirty = true
		t.dirtyBrushes = append(t.dirtyBrushes, id)
	}
}

func (t *Table) markLayerDirty(id LayerBindingID) {
	if int(id) < len(t.layers) && t.layers[id].alive && !t.layers[id].dirty {
		t.layers[id].dirty = true
		t.dirtyLayers = append(t.dirtyLayers, id)
	}
}

func (t *Table) markLinkDirty(id LinkID) {
	if int(id) < len(t.links) && t.links[id].alive && !t.links[id].dirty {
		t.links[id].dirty = true
		t.dirtyLinks = append(t.dirtyLinks, id)
	}
}

func (t *Table) ensureLinkScratch() {
	nL := len(t.layers)
	if cap(t.linkHasLayer) < nL {
		t.linkDX = make([]float32, nL)
		t.linkDY = make([]float32, nL)
		t.linkScale = make([]float32, nL)
		t.linkRot = make([]float32, nL)
		t.linkAlpha = make([]float32, nL)
		t.linkClipW = make([]float32, nL)
		t.linkClipH = make([]float32, nL)
		t.linkHasLayer = make([]uint16, nL)
	} else {
		t.linkDX = t.linkDX[:nL]
		t.linkDY = t.linkDY[:nL]
		t.linkScale = t.linkScale[:nL]
		t.linkRot = t.linkRot[:nL]
		t.linkAlpha = t.linkAlpha[:nL]
		t.linkClipW = t.linkClipW[:nL]
		t.linkClipH = t.linkClipH[:nL]
		t.linkHasLayer = t.linkHasLayer[:nL]
		clear(t.linkDX)
		clear(t.linkDY)
		clear(t.linkRot)
		clear(t.linkClipW)
		clear(t.linkClipH)
		clear(t.linkHasLayer)
	}
	for i := range nL {
		t.linkScale[i] = 1
		t.linkAlpha[i] = 1
	}
	nC := len(t.colors)
	if cap(t.linkHasParam) < nC {
		t.linkParamScalar = make([][4]float32, nC)
		t.linkParamAlpha = make([]float32, nC)
		t.linkHasParam = make([]uint8, nC)
	} else {
		t.linkParamScalar = t.linkParamScalar[:nC]
		t.linkParamAlpha = t.linkParamAlpha[:nC]
		t.linkHasParam = t.linkHasParam[:nC]
		clear(t.linkParamScalar)
		clear(t.linkHasParam)
	}
	for i := range nC {
		t.linkParamAlpha[i] = 1
	}
}

// Flush updates active Looks and active/dirty Bindings + Links and writes
// resulting deltas straight into sc's Params, Brushes, and Layers tables with
// zero steady-state heap allocations.
func (t *Table) Flush(sc *scene.Scene, mot *motion.Manager, _ time.Duration) (paramChanged, brushChanged, layerChanged bool) {
	if t == nil || sc == nil {
		return false, false, false
	}

	// 1. Update Look weights from active motion tracks.
	for i := 1; i < len(t.looks); i++ {
		l := &t.looks[i]
		if !l.alive {
			continue
		}
		changed := l.dirty
		l.dirty = false
		wasActive := l.active
		nowActive := false
		if mot != nil {
			for ch := range 4 {
				tr := l.tracks[ch]
				if !tr.IsValid() {
					continue
				}
				if v, ok := mot.Value(tr); ok && clamp01f(v) != l.weights[ch] {
					l.weights[ch] = clamp01f(v)
					changed = true
				}
				if mot.IsActive(tr) {
					nowActive = true
					changed = true
				}
			}
		}
		l.active = nowActive
		if changed || (wasActive && !nowActive) {
			t.markLookDepsDirty(LookID(i))
		}
	}

	// 2. Evaluate active/changed Tier-2 Links into zero-alloc layer/param accumulators.
	hasActiveLinks := t.forceLinkEval || len(t.dirtyLinks) > 0
	if !hasActiveLinks {
		for i := 1; i < len(t.links); i++ {
			lk := &t.links[i]
			if !lk.alive {
				continue
			}
			if lk.lastActive {
				hasActiveLinks = true
				break
			}
			if mot != nil && lk.spec.Motion.IsValid() {
				if mot.IsActive(lk.spec.Motion) {
					hasActiveLinks = true
					break
				}
				if v, ok := mot.Value(lk.spec.Motion); ok && v != lk.lastSrc {
					hasActiveLinks = true
					break
				}
			}
		}
	}
	if hasActiveLinks {
		t.ensureLinkScratch()
		t.forceLinkEval = false
		t.dirtyLinks = t.dirtyLinks[:0]
		for i := 1; i < len(t.links); i++ {
			lk := &t.links[i]
			if !lk.alive {
				continue
			}
			wasDirty := lk.dirty
			lk.dirty = false
			srcVal := float32(0)
			srcActive := false
			if lk.spec.Motion.IsValid() && mot != nil {
				srcVal, _ = mot.Value(lk.spec.Motion)
				srcActive = mot.IsActive(lk.spec.Motion)
			} else if lk.spec.Look != 0 && int(lk.spec.Look) < len(t.looks) && t.looks[lk.spec.Look].alive {
				look := &t.looks[lk.spec.Look]
				srcVal = look.weights[lk.spec.Channel]
				srcActive = look.active
			}
			lk.lastSrc = srcVal
			norm := float32(0)
			span := lk.spec.InMax - lk.spec.InMin
			if span != 0 {
				norm = (srcVal - lk.spec.InMin) / span
			}
			if lk.spec.Clamp {
				norm = clamp01f(norm)
			}
			out := lk.spec.OutMin + (lk.spec.OutMax-lk.spec.OutMin)*norm
			if out != lk.last || srcActive != lk.lastActive || wasDirty {
				lk.last = out
				if lk.spec.LayerBind != 0 && int(lk.spec.LayerBind) < len(t.layers) &&
					t.layers[lk.spec.LayerBind].alive && t.layers[lk.spec.LayerBind].gen == lk.targetGen {
					t.markLayerDirty(lk.spec.LayerBind)
				}
				if lk.spec.ColorBind != 0 && int(lk.spec.ColorBind) < len(t.colors) &&
					t.colors[lk.spec.ColorBind].alive && t.colors[lk.spec.ColorBind].gen == lk.targetGen {
					t.markColorDirty(lk.spec.ColorBind)
				}
			}
			lk.lastActive = srcActive
			if lk.spec.LayerBind != 0 && int(lk.spec.LayerBind) < len(t.layers) &&
				t.layers[lk.spec.LayerBind].alive && t.layers[lk.spec.LayerBind].gen == lk.targetGen &&
				int(lk.spec.LayerBind) < len(t.linkHasLayer) {
				lb := lk.spec.LayerBind
				if srcActive {
					t.linkHasLayer[lb] |= linkLayerBitActive
				}
				switch lk.spec.TargetKind {
				case LinkLayerDX:
					t.linkHasLayer[lb] |= linkLayerBitDX
					t.linkDX[lb] += out
				case LinkLayerDY:
					t.linkHasLayer[lb] |= linkLayerBitDY
					t.linkDY[lb] += out
				case LinkLayerScale:
					t.linkHasLayer[lb] |= linkLayerBitScale
					t.linkScale[lb] *= out
				case LinkLayerRot:
					t.linkHasLayer[lb] |= linkLayerBitRot
					t.linkRot[lb] += out
				case LinkLayerOpacity:
					t.linkHasLayer[lb] |= linkLayerBitAlpha
					t.linkAlpha[lb] *= out
				case LinkLayerClipW:
					t.linkHasLayer[lb] |= linkLayerBitClipW
					t.linkClipW[lb] = out
				case LinkLayerClipH:
					t.linkHasLayer[lb] |= linkLayerBitClipH
					t.linkClipH[lb] = out
				}
			} else if lk.spec.ColorBind != 0 && int(lk.spec.ColorBind) < len(t.colors) &&
				t.colors[lk.spec.ColorBind].alive && t.colors[lk.spec.ColorBind].gen == lk.targetGen &&
				int(lk.spec.ColorBind) < len(t.linkHasParam) {
				cb := lk.spec.ColorBind
				if srcActive {
					t.linkHasParam[cb] |= linkParamBitActive
				}
				switch lk.spec.TargetKind {
				case LinkParamAlpha:
					t.linkHasParam[cb] |= linkParamBitAlpha
					t.linkParamAlpha[cb] *= clamp01f(out)
				case LinkParamScalar0:
					t.linkHasParam[cb] |= linkParamBitScalar0
					t.linkParamScalar[cb][0] += out
				case LinkParamScalar1:
					t.linkHasParam[cb] |= linkParamBitScalar1
					t.linkParamScalar[cb][1] += out
				case LinkParamScalar2:
					t.linkHasParam[cb] |= linkParamBitScalar2
					t.linkParamScalar[cb][2] += out
				case LinkParamScalar3:
					t.linkHasParam[cb] |= linkParamBitScalar3
					t.linkParamScalar[cb][3] += out
				}
			}
		}
	}

	// 3. Flush dirty or motion-bound ColorBindings -> sc.Params().
	for i := 1; i < len(t.colors); i++ {
		cb := &t.colors[i]
		if !cb.alive {
			continue
		}
		opActive := cb.spec.OpacityMotion.IsValid() && mot != nil && mot.IsActive(cb.spec.OpacityMotion)
		if cb.initialized && !cb.dirty && !opActive && !cb.lastMotion {
			continue
		}
		cb.dirty = false
		cb.lastMotion = opActive
		if cb.spec.Target == 0 {
			continue
		}
		col := t.resolveColor(cb.spec.Base, cb.spec.Hover, cb.spec.Press, cb.spec.Focus, cb.spec.Disabled, cb.spec.Look, cb.spec.Mix)
		alphaScale := float32(1)
		if cb.spec.OpacityMotion.IsValid() && mot != nil {
			if v, ok := mot.Value(cb.spec.OpacityMotion); ok {
				alphaScale *= clamp01f(v)
			}
		}
		if i < len(t.linkHasParam) && t.linkHasParam[i]&linkParamBitAlpha != 0 {
			alphaScale *= t.linkParamAlpha[i]
		}
		if alphaScale != 1 {
			col[0] *= alphaScale
			col[1] *= alphaScale
			col[2] *= alphaScale
			col[3] *= alphaScale
		}
		scalars := cb.spec.Scalars
		if i < len(t.linkHasParam) && t.linkHasParam[i]&(linkParamBitScalar0|linkParamBitScalar1|linkParamBitScalar2|linkParamBitScalar3) != 0 {
			for sIdx := range 4 {
				scalars[sIdx] += t.linkParamScalar[i][sIdx]
			}
		}
		entry := scene.ParamEntry{Color: col, Scalars: scalars}
		if !cb.initialized || entry != cb.last {
			cb.initialized = true
			cb.last = entry
			if sc.Params().Set(cb.spec.Target, entry) {
				paramChanged = true
			}
		}
	}
	t.dirtyColors = t.dirtyColors[:0]

	// 4. Flush dirty BrushBindings -> sc.Brushes().
	for _, bid := range t.dirtyBrushes {
		if int(bid) >= len(t.brushes) || !t.brushes[bid].alive {
			continue
		}
		bb := &t.brushes[bid]
		bb.dirty = false
		if bb.spec.Target == 0 {
			continue
		}
		c0 := t.resolveColor(bb.spec.StartBase, bb.spec.StartHover, bb.spec.StartPress, bb.spec.StartFocus, 0, bb.spec.Look, bb.spec.Mix)
		c1 := t.resolveColor(bb.spec.EndBase, bb.spec.EndHover, bb.spec.EndPress, bb.spec.EndFocus, 0, bb.spec.Look, bb.spec.Mix)
		gpuB := scene.BrushGPU{
			Kind:   bb.spec.Kind,
			Flags:  bb.spec.Flags,
			P0:     bb.spec.P0,
			P1:     bb.spec.P1,
			Color0: c0,
			Color1: c1,
			Stops:  bb.spec.Stops,
		}
		if !bb.initialized || gpuB != bb.last {
			bb.initialized = true
			bb.last = gpuB
			if sc.Brushes().Set(bb.spec.Target, gpuB) {
				brushChanged = true
			}
		}
	}
	t.dirtyBrushes = t.dirtyBrushes[:0]

	// 5. Clear LayerInMotion for freed mid-motion bindings, then flush active/dirty LayerBindings -> sc.Layers().
	for _, lid := range t.clearMotionLayers {
		if sc.Layers().SetInMotion(lid, false) {
			layerChanged = true
		}
	}
	t.clearMotionLayers = t.clearMotionLayers[:0]

	for i := 1; i < len(t.layers); i++ {
		lb := &t.layers[i]
		if !lb.alive {
			continue
		}
		hasActiveTrack := false
		if mot != nil {
			for _, tr := range [8]motion.TrackID{
				lb.spec.ScrollX, lb.spec.ScrollY, lb.spec.TranslateX, lb.spec.TranslateY,
				lb.spec.ScaleX, lb.spec.ScaleY, lb.spec.Rotation, lb.spec.Opacity,
			} {
				if tr.IsValid() && mot.IsActive(tr) {
					hasActiveTrack = true
					break
				}
			}
		}
		if !hasActiveTrack && lb.spec.Look != 0 && int(lb.spec.Look) < len(t.looks) && t.looks[lb.spec.Look].alive &&
			t.looks[lb.spec.Look].active && (lb.spec.PressScale != 0 || lb.spec.HoverLiftY != 0 || lb.spec.HoverOpacity != 0) {
			hasActiveTrack = true
		}
		if !hasActiveTrack && i < len(t.linkHasLayer) && t.linkHasLayer[i]&linkLayerBitActive != 0 {
			hasActiveTrack = true
		}
		if lb.initialized && !lb.dirty && !hasActiveTrack && !lb.lastMotion {
			continue
		}
		lb.dirty = false
		if lb.spec.Target == 0 {
			lb.initialized = true
			lb.lastMotion = hasActiveTrack
			continue
		}

		x := lb.spec.BaseX
		y := lb.spec.BaseY
		sx := lb.spec.BaseScaleX
		sy := lb.spec.BaseScaleY
		rot := lb.spec.BaseRot
		op := lb.spec.BaseOpacity
		if mot != nil {
			if v, ok := mot.Value(lb.spec.ScrollX); ok {
				x -= v
			}
			if v, ok := mot.Value(lb.spec.ScrollY); ok {
				y -= v
			}
			if v, ok := mot.Value(lb.spec.TranslateX); ok {
				x += v
			}
			if v, ok := mot.Value(lb.spec.TranslateY); ok {
				y += v
			}
			if v, ok := mot.Value(lb.spec.ScaleX); ok {
				sx *= v
			}
			if v, ok := mot.Value(lb.spec.ScaleY); ok {
				sy *= v
			}
			if v, ok := mot.Value(lb.spec.Rotation); ok {
				rot += v
			}
			if v, ok := mot.Value(lb.spec.Opacity); ok {
				op *= clamp01f(v)
			}
		}
		if lb.spec.Look != 0 && int(lb.spec.Look) < len(t.looks) && t.looks[lb.spec.Look].alive {
			l := &t.looks[lb.spec.Look]
			if lb.spec.PressScale != 0 {
				sDelta := (lb.spec.PressScale - 1) * l.weights[ChannelPress]
				sx *= 1 + sDelta
				sy *= 1 + sDelta
			}
			if lb.spec.HoverLiftY != 0 {
				y += lb.spec.HoverLiftY * l.weights[ChannelHover]
			}
			if lb.spec.HoverOpacity != 0 {
				op *= clamp01f(1 + (lb.spec.HoverOpacity-1)*l.weights[ChannelHover])
			}
		}
		var lmask uint16
		if i < len(t.linkHasLayer) {
			lmask = t.linkHasLayer[i]
		}
		if lmask&^linkLayerBitActive != 0 {
			if lmask&linkLayerBitDX != 0 {
				x += t.linkDX[i]
			}
			if lmask&linkLayerBitDY != 0 {
				y += t.linkDY[i]
			}
			if lmask&linkLayerBitScale != 0 {
				sx *= t.linkScale[i]
				sy *= t.linkScale[i]
			}
			if lmask&linkLayerBitRot != 0 {
				rot += t.linkRot[i]
			}
			if lmask&linkLayerBitAlpha != 0 {
				op *= clamp01f(t.linkAlpha[i])
			}
		}

		var tr scene.Transform2D
		if rot == 0 {
			tr = scene.Transform2D{sx, 0, 0, sy, x, y}
		} else {
			sn, cs := math.Sincos(float64(rot))
			s32, c32 := float32(sn), float32(cs)
			tr = scene.Transform2D{c32 * sx, s32 * sx, -s32 * sy, c32 * sy, x, y}
		}

		firstInit := !lb.initialized
		lb.initialized = true
		if firstInit || tr != lb.lastTr {
			lb.lastTr = tr
			if sc.Layers().SetTransform(lb.spec.Target, tr) {
				layerChanged = true
			}
		}
		if firstInit || op != lb.lastOpacity {
			lb.lastOpacity = op
			if sc.Layers().SetOpacity(lb.spec.Target, op) {
				layerChanged = true
			}
		}
		if lb.spec.HasClip {
			clip := lb.spec.BaseClip
			if lmask&linkLayerBitClipW != 0 {
				clip.W = float64(maxFloat32f(t.linkClipW[i], 0))
			}
			if lmask&linkLayerBitClipH != 0 {
				clip.H = float64(maxFloat32f(t.linkClipH[i], 0))
			}
			if firstInit || clip != lb.lastClip {
				lb.lastClip = clip
				if sc.Layers().SetClip(lb.spec.Target, lb.spec.ClipFlags, clip, lb.spec.BaseClipRadii, lb.spec.ClipMaskSlot) {
					layerChanged = true
				}
			}
		}
		if hasActiveTrack != lb.lastMotion {
			lb.lastMotion = hasActiveTrack
			if sc.Layers().SetInMotion(lb.spec.Target, hasActiveTrack) {
				layerChanged = true
			}
		}
	}
	t.dirtyLayers = t.dirtyLayers[:0]

	return paramChanged, brushChanged, layerChanged
}

func maxFloat32f(a, b float32) float32 {
	if a > b {
		return a
	}
	return b
}

func (t *Table) resolveColor(baseTok, hoverTok, pressTok, focusTok, disTok TokenID, lookID LookID, space MixSpace) [4]float32 {
	col := t.tokenColor(baseTok)
	if lookID == 0 || int(lookID) >= len(t.looks) || !t.looks[lookID].alive {
		return col
	}
	l := &t.looks[lookID]
	if hoverTok != 0 && l.weights[ChannelHover] > 0 {
		col = MixPremul(space, col, t.tokenColor(hoverTok), l.weights[ChannelHover])
	}
	if pressTok != 0 && l.weights[ChannelPress] > 0 {
		col = MixPremul(space, col, t.tokenColor(pressTok), l.weights[ChannelPress])
	}
	if focusTok != 0 && l.weights[ChannelFocus] > 0 {
		col = MixPremul(space, col, t.tokenColor(focusTok), l.weights[ChannelFocus])
	}
	if disTok != 0 && l.weights[ChannelDisabled] > 0 {
		col = MixPremul(space, col, t.tokenColor(disTok), l.weights[ChannelDisabled])
	}
	return col
}

func (t *Table) tokenColor(tok TokenID) [4]float32 {
	if tok == 0 || int(tok) >= len(t.tokens) || !t.tokens[tok].alive {
		return [4]float32{}
	}
	return t.tokens[tok].color
}
