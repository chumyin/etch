package binding

import (
	"math"
	"math/bits"
	"time"

	"github.com/ekesti/etch/gfx/geom"
	"github.com/ekesti/etch/gfx/scene"
	"github.com/ekesti/etch/rt/motion"
)

const (
	lookIndexBits = 20
	lookIndexMask = (1 << lookIndexBits) - 1
	lookGenMask   = (1 << (32 - lookIndexBits)) - 1 // 12 bits: 1..4095
)

func makeLookID(idx, gen uint32) LookID {
	g := gen & lookGenMask
	if g == 0 {
		g = 1
	}
	return LookID((g << lookIndexBits) | (idx & lookIndexMask))
}

func makeScalarID(idx, gen uint32) ScalarID {
	g := gen & lookGenMask
	if g == 0 {
		g = 1
	}
	return ScalarID((g << lookIndexBits) | (idx & lookIndexMask))
}

// Dense handle types (0 is unset/invalid). LookID and ScalarID pack a 12-bit generation
// and 20-bit slot index so freed slots never alias active handles.
type (
	TokenID        uint32
	LookID         uint32
	ScalarID       uint32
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

type tokenSlot struct {
	alive     bool
	gen       uint32
	epoch     uint64
	color     [4]float32
	colorDeps []ColorBindingID
	brushDeps []BrushBindingID
	scopeDeps []uint32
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
}

// ColorBindingSpec declaratively composes a GPU ParamEntry from Tokens + Look + Scalars + Motion.
type ColorBindingSpec struct {
	Target         scene.ParamID
	Base           TokenID
	BaseColor      [4]float32 // literal premultiplied RGBA used when Base == 0
	Hover          TokenID
	Press          TokenID
	Focus          TokenID
	Disabled       TokenID
	Look           LookID
	Mix            MixSpace
	OpacityMotion  motion.TrackID
	MixMotion      motion.TrackID
	Scalars        [4]float32
	MixScalar      ScalarID
	MixTarget      TokenID
	MixColor       [4]float32 // literal premultiplied RGBA mix target when MixTarget == 0 && HasMixColor
	HasMixColor    bool
	OpacityScalar  ScalarID
	ScalarChannels [4]ScalarID
}

type colorBindSlot struct {
	alive        bool
	initialized  bool
	dirty        bool
	lastMotion   bool
	inMotionList bool
	gen          uint32
	flushEpoch   uint64
	spec         ColorBindingSpec
	last         scene.ParamEntry
	links        []LinkID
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
	MixScalar  ScalarID
	StartMix   TokenID
	EndMix     TokenID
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
	Target            scene.LayerID
	BaseX             float32
	BaseY             float32
	BaseScaleX        float32 // 0 defaults to 1 unless ExplicitBaseScale is set
	BaseScaleY        float32 // 0 defaults to 1 unless ExplicitBaseScale is set
	ExplicitBaseScale bool
	BaseRot           float32
	BaseOpacity       float32
	OriginX           float32 // pivot X in layer-local DIPs
	OriginY           float32 // pivot Y in layer-local DIPs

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
	BaseClip      geom.RectF
	BaseClipRadii [4]float32
	ClipMaskSlot  uint16
}

type layerBindSlot struct {
	alive           bool
	initialized     bool
	dirty           bool
	lastMotion      bool
	inMotionList    bool
	hasMotionTracks bool
	lastHasClip     bool
	gen             uint32
	flushEpoch      uint64
	spec            LayerBindingSpec
	lastTr          scene.Transform2D
	lastOpacity     float32
	lastClip        geom.RectF
	lastClipFlags   scene.LayerFlags
	lastClipRadii   [4]float32
	lastClipMask    uint16
	links           []LinkID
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
	LinkLayerScaleX
	LinkLayerScaleY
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
	linkLayerBitScaleX
	linkLayerBitScaleY
)

const (
	linkParamBitAlpha uint8 = 1 << iota
	linkParamBitScalar0
	linkParamBitScalar1
	linkParamBitScalar2
	linkParamBitScalar3
	linkParamBitActive
)

// LinkSpec maps a scalar Motion track, Look channel, or ScalarID through [InMin..InMax] ->
// [OutMin..OutMax] directly onto a GPU slot.
type LinkSpec struct {
	Motion      motion.TrackID
	Look        LookID
	Channel     LookChannel
	Scalar      ScalarID
	TargetKind  LinkTargetKind
	LayerBind   LayerBindingID
	ColorBind   ColorBindingID
	TargetParam scene.ParamID
	InMin       float32
	InMax       float32
	OutMin      float32
	OutMax      float32
	Clamp       bool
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
	epoch   uint64
	tokens  []tokenSlot
	looks   []lookSlot
	scalars []scalarSlot
	colors  []colorBindSlot
	brushes []brushBindSlot
	layers  []layerBindSlot
	links   []linkSlot

	freeTokens  []TokenID
	freeLooks   []uint32
	freeScalars []uint32
	freeColors  []ColorBindingID
	freeBrushes []BrushBindingID
	freeLayers  []LayerBindingID
	freeLinks   []LinkID

	dirtyColors              []ColorBindingID
	dirtyBrushes             []BrushBindingID
	dirtyLayers              []LayerBindingID
	dirtyLinks               []LinkID
	activeLooks              []uint32
	activeScalars            []uint32
	trackScalars             []uint32
	motionColors             []ColorBindingID
	trackColors              []ColorBindingID
	motionLayers             []LayerBindingID
	trackLayers              []LayerBindingID
	activeLinks              []LinkID
	motionLinks              []LinkID
	dirtyLinkLayers          []LayerBindingID
	dirtyLinkColors          []ColorBindingID
	dirtyLinkParams          []scene.ParamID
	evalLinkLayers           []LayerBindingID
	evalLinkColors           []ColorBindingID
	evalLinkParams           []scene.ParamID
	linkLayerEvalEpoch       []uint64
	linkColorEvalEpoch       []uint64
	linkParamTargetEvalEpoch []uint64
	paramLinkTargets         [][]LinkID
	paramLinkScalars         [][4]float32
	clearMotionLayers        []scene.LayerID
	flushEpoch               uint64
	lastMot                  *motion.Manager
	lastMotMutSeq            uint64
	lastMotSnapSeq           uint64

	Scopes ScopeSet

	// Scratch per-frame deltas accumulated from active Links before applying to layers/params.
	linkDX          []float32
	linkDY          []float32
	linkScale       []float32
	linkScaleX      []float32
	linkScaleY      []float32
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
		scalars: make([]scalarSlot, 1, 32),
		colors:  make([]colorBindSlot, 1, 32),
		brushes: make([]brushBindSlot, 1, 16),
		layers:  make([]layerBindSlot, 1, 32),
		links:   make([]linkSlot, 1, 16),
	}
}

// Reset clears all tokens, looks, scalars, bindings, links, and scratch buffers cleanly.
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
	clear(t.scalars[1:])
	t.scalars = t.scalars[:1]
	t.freeScalars = t.freeScalars[:0]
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
	t.activeLooks = t.activeLooks[:0]
	t.activeScalars = t.activeScalars[:0]
	t.trackScalars = t.trackScalars[:0]
	t.motionColors = t.motionColors[:0]
	t.trackColors = t.trackColors[:0]
	t.motionLayers = t.motionLayers[:0]
	t.trackLayers = t.trackLayers[:0]
	t.activeLinks = t.activeLinks[:0]
	t.motionLinks = t.motionLinks[:0]
	t.dirtyLinkLayers = t.dirtyLinkLayers[:0]
	t.dirtyLinkColors = t.dirtyLinkColors[:0]
	t.dirtyLinkParams = t.dirtyLinkParams[:0]
	t.evalLinkLayers = t.evalLinkLayers[:0]
	t.evalLinkColors = t.evalLinkColors[:0]
	t.evalLinkParams = t.evalLinkParams[:0]
	t.linkLayerEvalEpoch = t.linkLayerEvalEpoch[:0]
	t.linkColorEvalEpoch = t.linkColorEvalEpoch[:0]
	t.linkParamTargetEvalEpoch = t.linkParamTargetEvalEpoch[:0]
	clear(t.paramLinkTargets)
	t.paramLinkTargets = t.paramLinkTargets[:0]
	t.paramLinkScalars = t.paramLinkScalars[:0]
	t.linkDX = t.linkDX[:0]
	t.linkDY = t.linkDY[:0]
	t.linkScale = t.linkScale[:0]
	t.linkScaleX = t.linkScaleX[:0]
	t.linkScaleY = t.linkScaleY[:0]
	t.linkRot = t.linkRot[:0]
	t.linkAlpha = t.linkAlpha[:0]
	t.linkClipW = t.linkClipW[:0]
	t.linkClipH = t.linkClipH[:0]
	t.linkHasLayer = t.linkHasLayer[:0]
	t.linkParamScalar = t.linkParamScalar[:0]
	t.linkParamAlpha = t.linkParamAlpha[:0]
	t.linkHasParam = t.linkHasParam[:0]
	t.clearMotionLayers = t.clearMotionLayers[:0]
	clear(t.Scopes.bits)
	t.lastMot = nil
	t.lastMotMutSeq = 0
	t.lastMotSnapSeq = 0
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

func (t *Table) lookSlotFor(id LookID) (uint32, *lookSlot) {
	if id == 0 {
		return 0, nil
	}
	idx := uint32(id) & lookIndexMask
	gen := (uint32(id) >> lookIndexBits) & lookGenMask
	if idx == 0 || int(idx) >= len(t.looks) {
		return 0, nil
	}
	l := &t.looks[idx]
	if !l.alive || l.gen != gen {
		return 0, nil
	}
	return idx, l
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
	gen := (t.looks[idx].gen + 1) & lookGenMask
	if gen == 0 {
		gen = 1
	}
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

func (t *Table) scalarSlotFor(id ScalarID) (uint32, *scalarSlot) {
	if id == 0 {
		return 0, nil
	}
	idx := uint32(id) & lookIndexMask
	gen := (uint32(id) >> lookIndexBits) & lookGenMask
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
	gen := (t.scalars[idx].gen + 1) & lookGenMask
	if gen == 0 {
		gen = 1
	}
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
	if markScopes {
		for _, scID := range s.scopeDeps {
			t.Scopes.Mark(scID)
		}
	}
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

func (t *Table) attachColorDeps(id ColorBindingID, spec ColorBindingSpec) {
	for _, tok := range [6]TokenID{spec.Base, spec.Hover, spec.Press, spec.Focus, spec.Disabled, spec.MixTarget} {
		if tok != 0 && int(tok) < len(t.tokens) && t.tokens[tok].alive {
			t.tokens[tok].colorDeps = appendUniqueID(t.tokens[tok].colorDeps, id)
		}
	}
	if _, l := t.lookSlotFor(spec.Look); l != nil {
		l.colorDeps = appendUniqueID(l.colorDeps, id)
	}
	for _, scID := range [6]ScalarID{spec.MixScalar, spec.OpacityScalar, spec.ScalarChannels[0], spec.ScalarChannels[1], spec.ScalarChannels[2], spec.ScalarChannels[3]} {
		if _, scSlot := t.scalarSlotFor(scID); scSlot != nil {
			scSlot.colorDeps = appendUniqueID(scSlot.colorDeps, id)
		}
	}
	if spec.OpacityMotion.IsValid() || spec.MixMotion.IsValid() {
		t.trackColors = appendUniqueID(t.trackColors, id)
	}
}

func (t *Table) detachColorDeps(id ColorBindingID, spec ColorBindingSpec) {
	for _, tok := range [6]TokenID{spec.Base, spec.Hover, spec.Press, spec.Focus, spec.Disabled, spec.MixTarget} {
		if tok != 0 && int(tok) < len(t.tokens) && t.tokens[tok].alive {
			t.tokens[tok].colorDeps = swapRemoveID(t.tokens[tok].colorDeps, id)
		}
	}
	if _, l := t.lookSlotFor(spec.Look); l != nil {
		l.colorDeps = swapRemoveID(l.colorDeps, id)
	}
	for _, scID := range [6]ScalarID{spec.MixScalar, spec.OpacityScalar, spec.ScalarChannels[0], spec.ScalarChannels[1], spec.ScalarChannels[2], spec.ScalarChannels[3]} {
		if _, scSlot := t.scalarSlotFor(scID); scSlot != nil {
			scSlot.colorDeps = swapRemoveID(scSlot.colorDeps, id)
		}
	}
	if spec.OpacityMotion.IsValid() || spec.MixMotion.IsValid() {
		t.trackColors = swapRemoveID(t.trackColors, id)
	}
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
	t.attachColorDeps(id, spec)
	t.markColorDirty(id)
	return id
}

// SetColorBinding updates ColorBinding id in place while preserving slot id/gen and live Links.
func (t *Table) SetColorBinding(id ColorBindingID, spec ColorBindingSpec) bool {
	if id == 0 || int(id) >= len(t.colors) || !t.colors[id].alive {
		return false
	}
	cb := &t.colors[id]
	if cb.spec == spec {
		return true
	}
	t.detachColorDeps(id, cb.spec)
	cb.spec = spec
	t.attachColorDeps(id, spec)
	t.markColorDirty(id)
	return true
}

// FreeColorBinding releases id and cleans reverse dependencies without disturbing scene.ParamTable directly.
func (t *Table) FreeColorBinding(id ColorBindingID) {
	if id == 0 || int(id) >= len(t.colors) || !t.colors[id].alive {
		return
	}
	cb := &t.colors[id]
	t.detachColorDeps(id, cb.spec)
	if cb.inMotionList {
		t.motionColors = swapRemoveID(t.motionColors, id)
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
	for _, tok := range [10]TokenID{
		spec.StartBase, spec.StartHover, spec.StartPress, spec.StartFocus,
		spec.EndBase, spec.EndHover, spec.EndPress, spec.EndFocus,
		spec.StartMix, spec.EndMix,
	} {
		if tok != 0 && int(tok) < len(t.tokens) && t.tokens[tok].alive {
			t.tokens[tok].brushDeps = appendUniqueID(t.tokens[tok].brushDeps, id)
		}
	}
	if _, l := t.lookSlotFor(spec.Look); l != nil {
		l.brushDeps = appendUniqueID(l.brushDeps, id)
	}
	if _, scSlot := t.scalarSlotFor(spec.MixScalar); scSlot != nil {
		scSlot.brushDeps = appendUniqueID(scSlot.brushDeps, id)
	}
	t.markBrushDirty(id)
	return id
}

// SetBrushGeometry updates P0, P1, and Stops of BrushBinding id in place while preserving slot gen.
func (t *Table) SetBrushGeometry(id BrushBindingID, p0, p1, stops [2]float32) bool {
	if id == 0 || int(id) >= len(t.brushes) || !t.brushes[id].alive {
		return false
	}
	s := &t.brushes[id].spec
	if s.P0 == p0 && s.P1 == p1 && s.Stops == stops {
		return true
	}
	s.P0, s.P1, s.Stops = p0, p1, stops
	t.markBrushDirty(id)
	return true
}

// FreeBrushBinding releases id and removes reverse dependencies.
func (t *Table) FreeBrushBinding(id BrushBindingID) {
	if id == 0 || int(id) >= len(t.brushes) || !t.brushes[id].alive {
		return
	}
	bb := &t.brushes[id]
	for _, tok := range [10]TokenID{
		bb.spec.StartBase, bb.spec.StartHover, bb.spec.StartPress, bb.spec.StartFocus,
		bb.spec.EndBase, bb.spec.EndHover, bb.spec.EndPress, bb.spec.EndFocus,
		bb.spec.StartMix, bb.spec.EndMix,
	} {
		if tok != 0 && int(tok) < len(t.tokens) && t.tokens[tok].alive {
			t.tokens[tok].brushDeps = swapRemoveID(t.tokens[tok].brushDeps, id)
		}
	}
	if _, l := t.lookSlotFor(bb.spec.Look); l != nil {
		l.brushDeps = swapRemoveID(l.brushDeps, id)
	}
	if _, scSlot := t.scalarSlotFor(bb.spec.MixScalar); scSlot != nil {
		scSlot.brushDeps = swapRemoveID(scSlot.brushDeps, id)
	}
	gen := bb.gen
	*bb = brushBindSlot{gen: gen}
	t.freeBrushes = append(t.freeBrushes, id)
}

func layerSpecHasTracks(spec LayerBindingSpec) bool {
	return spec.ScrollX.IsValid() || spec.ScrollY.IsValid() ||
		spec.TranslateX.IsValid() || spec.TranslateY.IsValid() ||
		spec.ScaleX.IsValid() || spec.ScaleY.IsValid() ||
		spec.Rotation.IsValid() || spec.Opacity.IsValid()
}

// AddLayerBinding registers a composed LayerBinding driving spec.Target LayerID.
func (t *Table) AddLayerBinding(spec LayerBindingSpec) LayerBindingID {
	if !spec.ExplicitBaseScale {
		if spec.BaseScaleX == 0 {
			spec.BaseScaleX = 1
		}
		if spec.BaseScaleY == 0 {
			spec.BaseScaleY = 1
		}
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
	hasTracks := layerSpecHasTracks(spec)
	t.layers[id] = layerBindSlot{alive: true, gen: gen, hasMotionTracks: hasTracks, spec: spec}
	if _, l := t.lookSlotFor(spec.Look); l != nil {
		l.layerDeps = appendUniqueID(l.layerDeps, id)
	}
	if hasTracks {
		t.trackLayers = appendUniqueID(t.trackLayers, id)
	}
	t.markLayerDirty(id)
	return id
}

// SetLayerBinding updates LayerBinding id in place while preserving slot id/gen and live Links.
func (t *Table) SetLayerBinding(id LayerBindingID, spec LayerBindingSpec) bool {
	if id == 0 || int(id) >= len(t.layers) || !t.layers[id].alive {
		return false
	}
	if !spec.ExplicitBaseScale {
		if spec.BaseScaleX == 0 {
			spec.BaseScaleX = 1
		}
		if spec.BaseScaleY == 0 {
			spec.BaseScaleY = 1
		}
	}
	lb := &t.layers[id]
	if lb.spec == spec {
		return true
	}
	if _, l := t.lookSlotFor(lb.spec.Look); l != nil {
		l.layerDeps = swapRemoveID(l.layerDeps, id)
	}
	if lb.hasMotionTracks {
		t.trackLayers = swapRemoveID(t.trackLayers, id)
	}
	hasTracks := layerSpecHasTracks(spec)
	lb.spec = spec
	lb.hasMotionTracks = hasTracks
	if _, l := t.lookSlotFor(spec.Look); l != nil {
		l.layerDeps = appendUniqueID(l.layerDeps, id)
	}
	if hasTracks {
		t.trackLayers = appendUniqueID(t.trackLayers, id)
	}
	t.markLayerDirty(id)
	return true
}

// SetLayerClip updates the clip configuration of LayerBinding id in place while
// preserving slot generation and live Links targeting id.
func (t *Table) SetLayerClip(id LayerBindingID, hasClip bool, flags scene.LayerFlags, bounds geom.RectF, radii [4]float32, maskSlot uint16) bool {
	if id == 0 || int(id) >= len(t.layers) || !t.layers[id].alive {
		return false
	}
	s := &t.layers[id].spec
	if s.HasClip == hasClip && s.ClipFlags == flags && s.BaseClip == bounds && s.BaseClipRadii == radii && s.ClipMaskSlot == maskSlot {
		return true
	}
	s.HasClip, s.ClipFlags, s.BaseClip, s.BaseClipRadii, s.ClipMaskSlot = hasClip, flags, bounds, radii, maskSlot
	t.markLayerDirty(id)
	return true
}

// SetLayerBase updates the layout base coordinates/opacity of LayerBinding id and marks dirty.
func (t *Table) SetLayerBase(id LayerBindingID, x, y, scaleX, scaleY, rot, opacity float32) {
	if id == 0 || int(id) >= len(t.layers) || !t.layers[id].alive {
		return
	}
	if !t.layers[id].spec.ExplicitBaseScale {
		if scaleX == 0 {
			scaleX = 1
		}
		if scaleY == 0 {
			scaleY = 1
		}
	}
	t.SetLayerBaseExact(id, x, y, scaleX, scaleY, rot, opacity)
}

// SetLayerBaseExact updates the base coordinates/scale/rotation/opacity without coercing 0 scale to 1.
func (t *Table) SetLayerBaseExact(id LayerBindingID, x, y, scaleX, scaleY, rot, opacity float32) {
	if id == 0 || int(id) >= len(t.layers) || !t.layers[id].alive {
		return
	}
	s := &t.layers[id].spec
	if s.BaseX == x && s.BaseY == y && s.BaseScaleX == scaleX && s.BaseScaleY == scaleY && s.BaseRot == rot && s.BaseOpacity == opacity {
		return
	}
	s.BaseX, s.BaseY, s.BaseScaleX, s.BaseScaleY, s.BaseRot, s.BaseOpacity = x, y, scaleX, scaleY, rot, opacity
	t.markLayerDirty(id)
}

// SetLayerOrigin updates the pivot origin (in layer-local DIPs) of LayerBinding id in place.
func (t *Table) SetLayerOrigin(id LayerBindingID, ox, oy float32) {
	if id == 0 || int(id) >= len(t.layers) || !t.layers[id].alive {
		return
	}
	s := &t.layers[id].spec
	if s.OriginX == ox && s.OriginY == oy {
		return
	}
	s.OriginX, s.OriginY = ox, oy
	t.markLayerDirty(id)
}

// FreeLayerBinding releases id, clears reverse dependencies, and queues clearing
// LayerInMotion on the target layer if it was mid-motion.
func (t *Table) FreeLayerBinding(id LayerBindingID) {
	if id == 0 || int(id) >= len(t.layers) || !t.layers[id].alive {
		return
	}
	lb := &t.layers[id]
	if _, l := t.lookSlotFor(lb.spec.Look); l != nil {
		l.layerDeps = swapRemoveID(l.layerDeps, id)
	}
	if lb.hasMotionTracks {
		t.trackLayers = swapRemoveID(t.trackLayers, id)
	}
	if lb.inMotionList {
		t.motionLayers = swapRemoveID(t.motionLayers, id)
	}
	if lb.lastMotion && lb.spec.Target != 0 {
		t.clearMotionLayers = append(t.clearMotionLayers, lb.spec.Target)
	}
	t.resetLinkLayer(id)
	gen := lb.gen
	*lb = layerBindSlot{gen: gen}
	t.freeLayers = append(t.freeLayers, id)
}

func (t *Table) attachLinkDeps(id LinkID, spec LinkSpec) uint32 {
	var targGen uint32
	if spec.LayerBind != 0 && int(spec.LayerBind) < len(t.layers) && t.layers[spec.LayerBind].alive {
		targGen = t.layers[spec.LayerBind].gen
		t.layers[spec.LayerBind].links = appendUniqueID(t.layers[spec.LayerBind].links, id)
	} else if spec.ColorBind != 0 && int(spec.ColorBind) < len(t.colors) && t.colors[spec.ColorBind].alive {
		targGen = t.colors[spec.ColorBind].gen
		t.colors[spec.ColorBind].links = appendUniqueID(t.colors[spec.ColorBind].links, id)
	} else if pid := int(spec.TargetParam); pid > 0 {
		if pid >= len(t.paramLinkTargets) {
			grow := make([][]LinkID, pid+1)
			copy(grow, t.paramLinkTargets)
			t.paramLinkTargets = grow
		}
		t.paramLinkTargets[pid] = appendUniqueID(t.paramLinkTargets[pid], id)
	}
	if spec.Motion.IsValid() {
		t.motionLinks = appendUniqueID(t.motionLinks, id)
	}
	if _, l := t.lookSlotFor(spec.Look); l != nil {
		l.linkDeps = appendUniqueID(l.linkDeps, id)
	}
	if _, scSlot := t.scalarSlotFor(spec.Scalar); scSlot != nil {
		scSlot.linkDeps = appendUniqueID(scSlot.linkDeps, id)
	}
	return targGen
}

func (t *Table) detachLinkDeps(id LinkID, lk *linkSlot) {
	if _, l := t.lookSlotFor(lk.spec.Look); l != nil {
		l.linkDeps = swapRemoveID(l.linkDeps, id)
	}
	if _, scSlot := t.scalarSlotFor(lk.spec.Scalar); scSlot != nil {
		scSlot.linkDeps = swapRemoveID(scSlot.linkDeps, id)
	}
	if lk.spec.Motion.IsValid() {
		t.motionLinks = swapRemoveID(t.motionLinks, id)
	}
	if lk.lastActive {
		t.activeLinks = swapRemoveID(t.activeLinks, id)
	}
	if lk.spec.LayerBind != 0 && int(lk.spec.LayerBind) < len(t.layers) &&
		t.layers[lk.spec.LayerBind].alive && t.layers[lk.spec.LayerBind].gen == lk.targetGen {
		lb := lk.spec.LayerBind
		t.layers[lb].links = swapRemoveID(t.layers[lb].links, id)
		t.dirtyLinkLayers = appendUniqueID(t.dirtyLinkLayers, lb)
		t.markLayerDirty(lb)
	} else if lk.spec.ColorBind != 0 && int(lk.spec.ColorBind) < len(t.colors) &&
		t.colors[lk.spec.ColorBind].alive && t.colors[lk.spec.ColorBind].gen == lk.targetGen {
		cb := lk.spec.ColorBind
		t.colors[cb].links = swapRemoveID(t.colors[cb].links, id)
		t.dirtyLinkColors = appendUniqueID(t.dirtyLinkColors, cb)
		t.markColorDirty(cb)
	} else if pid := int(lk.spec.TargetParam); pid > 0 && pid < len(t.paramLinkTargets) {
		t.paramLinkTargets[pid] = swapRemoveID(t.paramLinkTargets[pid], id)
		t.dirtyLinkParams = appendUniqueID(t.dirtyLinkParams, lk.spec.TargetParam)
	}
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
	targGen := t.attachLinkDeps(id, spec)
	t.links[id] = linkSlot{alive: true, targetGen: targGen, spec: spec}
	t.markLinkDirty(id)
	return id
}

// SetLink updates Link id in place, re-wiring old/new reverse dependencies cleanly.
func (t *Table) SetLink(id LinkID, spec LinkSpec) bool {
	if id == 0 || int(id) >= len(t.links) || !t.links[id].alive {
		return false
	}
	lk := &t.links[id]
	if lk.spec == spec {
		return true
	}
	t.detachLinkDeps(id, lk)
	targGen := t.attachLinkDeps(id, spec)
	*lk = linkSlot{alive: true, targetGen: targGen, spec: spec}
	t.markLinkDirty(id)
	return true
}

// FreeLink releases id and recomputes only its target's link accumulators on the next Flush.
func (t *Table) FreeLink(id LinkID) {
	if id == 0 || int(id) >= len(t.links) || !t.links[id].alive {
		return
	}
	lk := &t.links[id]
	t.detachLinkDeps(id, lk)
	*lk = linkSlot{}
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

func (t *Table) resetLinkLayer(lb LayerBindingID) {
	if int(lb) < len(t.linkHasLayer) {
		t.linkHasLayer[lb] = 0
		t.linkDX[lb] = 0
		t.linkDY[lb] = 0
		t.linkScale[lb] = 1
		t.linkScaleX[lb] = 1
		t.linkScaleY[lb] = 1
		t.linkRot[lb] = 0
		t.linkAlpha[lb] = 1
		t.linkClipW[lb] = 0
		t.linkClipH[lb] = 0
	}
}

func (t *Table) resetLinkColor(cb ColorBindingID) {
	if int(cb) < len(t.linkHasParam) {
		t.linkHasParam[cb] = 0
		t.linkParamAlpha[cb] = 1
		t.linkParamScalar[cb] = [4]float32{}
	}
}

func (t *Table) prepareLinkScratch() {
	nL := len(t.layers)
	oldL := len(t.linkHasLayer)
	if nL > cap(t.linkHasLayer) {
		growF := func(prev []float32, fill float32) []float32 {
			dst := make([]float32, nL)
			copy(dst, prev)
			for i := oldL; i < nL; i++ {
				dst[i] = fill
			}
			return dst
		}
		t.linkDX = growF(t.linkDX, 0)
		t.linkDY = growF(t.linkDY, 0)
		t.linkScale = growF(t.linkScale, 1)
		t.linkScaleX = growF(t.linkScaleX, 1)
		t.linkScaleY = growF(t.linkScaleY, 1)
		t.linkRot = growF(t.linkRot, 0)
		t.linkAlpha = growF(t.linkAlpha, 1)
		t.linkClipW = growF(t.linkClipW, 0)
		t.linkClipH = growF(t.linkClipH, 0)
		has := make([]uint16, nL)
		copy(has, t.linkHasLayer)
		t.linkHasLayer = has
		ep := make([]uint64, nL)
		copy(ep, t.linkLayerEvalEpoch)
		t.linkLayerEvalEpoch = ep
	} else if nL > oldL {
		t.linkDX = t.linkDX[:nL]
		t.linkDY = t.linkDY[:nL]
		t.linkScale = t.linkScale[:nL]
		t.linkScaleX = t.linkScaleX[:nL]
		t.linkScaleY = t.linkScaleY[:nL]
		t.linkRot = t.linkRot[:nL]
		t.linkAlpha = t.linkAlpha[:nL]
		t.linkClipW = t.linkClipW[:nL]
		t.linkClipH = t.linkClipH[:nL]
		t.linkHasLayer = t.linkHasLayer[:nL]
		t.linkLayerEvalEpoch = t.linkLayerEvalEpoch[:nL]
		clear(t.linkDX[oldL:])
		clear(t.linkDY[oldL:])
		clear(t.linkRot[oldL:])
		clear(t.linkClipW[oldL:])
		clear(t.linkClipH[oldL:])
		clear(t.linkHasLayer[oldL:])
		clear(t.linkLayerEvalEpoch[oldL:])
		for i := oldL; i < nL; i++ {
			t.linkScale[i] = 1
			t.linkScaleX[i] = 1
			t.linkScaleY[i] = 1
			t.linkAlpha[i] = 1
		}
	}
	nC := len(t.colors)
	oldC := len(t.linkHasParam)
	if nC > cap(t.linkHasParam) {
		sc := make([][4]float32, nC)
		copy(sc, t.linkParamScalar)
		t.linkParamScalar = sc
		al := make([]float32, nC)
		copy(al, t.linkParamAlpha)
		for i := oldC; i < nC; i++ {
			al[i] = 1
		}
		t.linkParamAlpha = al
		hp := make([]uint8, nC)
		copy(hp, t.linkHasParam)
		t.linkHasParam = hp
		ep := make([]uint64, nC)
		copy(ep, t.linkColorEvalEpoch)
		t.linkColorEvalEpoch = ep
	} else if nC > oldC {
		t.linkParamScalar = t.linkParamScalar[:nC]
		t.linkParamAlpha = t.linkParamAlpha[:nC]
		t.linkHasParam = t.linkHasParam[:nC]
		t.linkColorEvalEpoch = t.linkColorEvalEpoch[:nC]
		clear(t.linkParamScalar[oldC:])
		clear(t.linkHasParam[oldC:])
		clear(t.linkColorEvalEpoch[oldC:])
		for i := oldC; i < nC; i++ {
			t.linkParamAlpha[i] = 1
		}
	}
	nP := len(t.paramLinkTargets)
	oldP := len(t.linkParamTargetEvalEpoch)
	if nP > cap(t.linkParamTargetEvalEpoch) {
		ep := make([]uint64, nP)
		copy(ep, t.linkParamTargetEvalEpoch)
		t.linkParamTargetEvalEpoch = ep
		ps := make([][4]float32, nP)
		copy(ps, t.paramLinkScalars)
		t.paramLinkScalars = ps
	} else if nP > oldP {
		t.linkParamTargetEvalEpoch = t.linkParamTargetEvalEpoch[:nP]
		t.paramLinkScalars = t.paramLinkScalars[:nP]
		clear(t.linkParamTargetEvalEpoch[oldP:])
		clear(t.paramLinkScalars[oldP:])
	}
}

func layerHasActiveTrack(lb *layerBindSlot, mot *motion.Manager) bool {
	if mot == nil {
		return false
	}
	for _, tr := range [8]motion.TrackID{
		lb.spec.ScrollX, lb.spec.ScrollY, lb.spec.TranslateX, lb.spec.TranslateY,
		lb.spec.ScaleX, lb.spec.ScaleY, lb.spec.Rotation, lb.spec.Opacity,
	} {
		if tr.IsValid() && mot.IsActive(tr) {
			return true
		}
	}
	return false
}

func (t *Table) syncExternalMotion(mot *motion.Manager) {
	if mot == nil || (mot == t.lastMot && mot.MutateSeq() == t.lastMotMutSeq) {
		return
	}
	snapped := mot != t.lastMot || mot.SnapSeq() != t.lastMotSnapSeq
	for _, lkID := range t.motionLinks {
		lk := &t.links[lkID]
		if !lk.alive {
			continue
		}
		if snapped || mot.IsActive(lk.spec.Motion) {
			t.markLinkDirty(lkID)
		} else if v, ok := mot.Value(lk.spec.Motion); ok && v != lk.lastSrc {
			t.markLinkDirty(lkID)
		}
	}
	for _, idx := range t.trackScalars {
		s := &t.scalars[idx]
		if !s.alive || !s.track.IsValid() {
			continue
		}
		v, ok := mot.Value(s.track)
		if snapped || mot.IsActive(s.track) || (ok && v != s.value) {
			s.dirty = true
			if !s.inActiveList {
				s.inActiveList = true
				t.activeScalars = append(t.activeScalars, idx)
			}
		}
	}
	for _, cid := range t.trackColors {
		cb := &t.colors[cid]
		if !cb.alive {
			continue
		}
		if snapped ||
			(cb.spec.OpacityMotion.IsValid() && mot.IsActive(cb.spec.OpacityMotion)) ||
			(cb.spec.MixMotion.IsValid() && mot.IsActive(cb.spec.MixMotion)) {
			t.markColorDirty(cid)
		}
	}
	for _, lid := range t.trackLayers {
		lb := &t.layers[lid]
		if !lb.alive {
			continue
		}
		if snapped || layerHasActiveTrack(lb, mot) {
			t.markLayerDirty(lid)
		}
	}
	t.lastMot = mot
	t.lastMotMutSeq = mot.MutateSeq()
	t.lastMotSnapSeq = mot.SnapSeq()
}

func (t *Table) flushColorBinding(sc *scene.Scene, mot *motion.Manager, id ColorBindingID) bool {
	cb := &t.colors[id]
	if !cb.alive || cb.flushEpoch == t.flushEpoch {
		return false
	}
	cb.flushEpoch = t.flushEpoch
	cb.dirty = false
	opActive := cb.spec.OpacityMotion.IsValid() && mot != nil && mot.IsActive(cb.spec.OpacityMotion)
	mixActive := cb.spec.MixMotion.IsValid() && mot != nil && mot.IsActive(cb.spec.MixMotion)
	cb.lastMotion = opActive || mixActive
	if cb.lastMotion && !cb.inMotionList {
		cb.inMotionList = true
		t.motionColors = append(t.motionColors, id)
	}
	if cb.spec.Target == 0 {
		return false
	}
	baseCol := cb.spec.BaseColor
	if cb.spec.Base != 0 {
		baseCol = t.tokenColor(cb.spec.Base)
	}
	col := t.resolveColorFromBase(baseCol, cb.spec.Hover, cb.spec.Press, cb.spec.Focus, cb.spec.Disabled, cb.spec.Look, cb.spec.Mix)
	if cb.spec.MixTarget != 0 || cb.spec.HasMixColor {
		w := float32(0)
		if cb.spec.MixMotion.IsValid() && mot != nil {
			if v, ok := mot.Value(cb.spec.MixMotion); ok {
				w = clamp01f(v)
			}
		} else {
			w = clamp01f(t.scalarValueOrZero(cb.spec.MixScalar))
		}
		if w > 0 {
			targetCol := cb.spec.MixColor
			if cb.spec.MixTarget != 0 {
				targetCol = t.tokenColor(cb.spec.MixTarget)
			}
			col = MixPremul(cb.spec.Mix, col, targetCol, w)
		}
	}
	alphaScale := float32(1)
	if cb.spec.OpacityMotion.IsValid() && mot != nil {
		if v, ok := mot.Value(cb.spec.OpacityMotion); ok {
			alphaScale *= clamp01f(v)
		}
	}
	if cb.spec.OpacityScalar != 0 {
		alphaScale *= clamp01f(t.scalarValueOrZero(cb.spec.OpacityScalar))
	}
	if int(id) < len(t.linkHasParam) && t.linkHasParam[id]&linkParamBitAlpha != 0 {
		alphaScale *= t.linkParamAlpha[id]
	}
	if alphaScale != 1 {
		col[0] *= alphaScale
		col[1] *= alphaScale
		col[2] *= alphaScale
		col[3] *= alphaScale
	}
	scalars := cb.spec.Scalars
	for sIdx := range 4 {
		if cb.spec.ScalarChannels[sIdx] != 0 {
			scalars[sIdx] += t.scalarValueOrZero(cb.spec.ScalarChannels[sIdx])
		}
	}
	if int(id) < len(t.linkHasParam) && t.linkHasParam[id]&(linkParamBitScalar0|linkParamBitScalar1|linkParamBitScalar2|linkParamBitScalar3) != 0 {
		for sIdx := range 4 {
			scalars[sIdx] += t.linkParamScalar[id][sIdx]
		}
	}
	entry := scene.ParamEntry{Color: col, Scalars: scalars}
	if !cb.initialized || entry != cb.last {
		cb.initialized = true
		cb.last = entry
		return sc.Params().Set(cb.spec.Target, entry)
	}
	return false
}

func (t *Table) flushLayerBinding(sc *scene.Scene, mot *motion.Manager, id LayerBindingID) bool {
	lb := &t.layers[id]
	if !lb.alive || lb.flushEpoch == t.flushEpoch {
		return false
	}
	lb.flushEpoch = t.flushEpoch
	lb.dirty = false
	hasActiveTrack := lb.hasMotionTracks && layerHasActiveTrack(lb, mot)
	_, lookPtr := t.lookSlotFor(lb.spec.Look)
	if !hasActiveTrack && lookPtr != nil && lookPtr.active &&
		(lb.spec.PressScale != 0 || lb.spec.HoverLiftY != 0 || lb.spec.HoverOpacity != 0) {
		hasActiveTrack = true
	}
	if !hasActiveTrack && int(id) < len(t.linkHasLayer) && t.linkHasLayer[id]&linkLayerBitActive != 0 {
		hasActiveTrack = true
	}
	if hasActiveTrack && !lb.inMotionList {
		lb.inMotionList = true
		t.motionLayers = append(t.motionLayers, id)
	}
	if lb.spec.Target == 0 {
		lb.initialized = true
		lb.lastMotion = hasActiveTrack
		return false
	}

	x := lb.spec.BaseX
	y := lb.spec.BaseY
	sx := lb.spec.BaseScaleX
	sy := lb.spec.BaseScaleY
	rot := lb.spec.BaseRot
	op := lb.spec.BaseOpacity
	if mot != nil && lb.hasMotionTracks {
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
	if lookPtr != nil {
		l := lookPtr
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
	if int(id) < len(t.linkHasLayer) {
		lmask = t.linkHasLayer[id]
	}
	if lmask&^linkLayerBitActive != 0 {
		if lmask&linkLayerBitDX != 0 {
			x += t.linkDX[id]
		}
		if lmask&linkLayerBitDY != 0 {
			y += t.linkDY[id]
		}
		if lmask&linkLayerBitScale != 0 {
			sx *= t.linkScale[id]
			sy *= t.linkScale[id]
		}
		if lmask&linkLayerBitScaleX != 0 {
			sx *= t.linkScaleX[id]
		}
		if lmask&linkLayerBitScaleY != 0 {
			sy *= t.linkScaleY[id]
		}
		if lmask&linkLayerBitRot != 0 {
			rot += t.linkRot[id]
		}
		if lmask&linkLayerBitAlpha != 0 {
			op *= clamp01f(t.linkAlpha[id])
		}
	}

	var a, b, c, d float32
	if rot == 0 {
		a, b, c, d = sx, 0, 0, sy
	} else {
		sn, cs := math.Sincos(float64(rot))
		s32, c32 := float32(sn), float32(cs)
		a, b, c, d = c32*sx, s32*sx, -s32*sy, c32*sy
	}
	ox, oy := lb.spec.OriginX, lb.spec.OriginY
	tx, ty := x, y
	if ox != 0 || oy != 0 {
		tx = x + ox - (a*ox + c*oy)
		ty = y + oy - (b*ox + d*oy)
	}
	tr := scene.Transform2D{a, b, c, d, tx, ty}

	firstInit := !lb.initialized
	lb.initialized = true
	changed := false
	if firstInit || tr != lb.lastTr || op != lb.lastOpacity || hasActiveTrack != lb.lastMotion {
		lb.lastTr = tr
		lb.lastOpacity = op
		lb.lastMotion = hasActiveTrack
		if dyChanged, _ := sc.Layers().SetDynamic(lb.spec.Target, tr, op, hasActiveTrack); dyChanged {
			changed = true
		}
	}
	if lb.spec.HasClip {
		clip := lb.spec.BaseClip
		if lmask&linkLayerBitClipW != 0 {
			clip.W = float64(maxFloat32f(t.linkClipW[id], 0))
		}
		if lmask&linkLayerBitClipH != 0 {
			clip.H = float64(maxFloat32f(t.linkClipH[id], 0))
		}
		if firstInit || !lb.lastHasClip || clip != lb.lastClip ||
			lb.spec.ClipFlags != lb.lastClipFlags ||
			lb.spec.BaseClipRadii != lb.lastClipRadii ||
			lb.spec.ClipMaskSlot != lb.lastClipMask {
			lb.lastHasClip = true
			lb.lastClip = clip
			lb.lastClipFlags = lb.spec.ClipFlags
			lb.lastClipRadii = lb.spec.BaseClipRadii
			lb.lastClipMask = lb.spec.ClipMaskSlot
			if sc.Layers().SetClip(lb.spec.Target, lb.spec.ClipFlags, clip, lb.spec.BaseClipRadii, lb.spec.ClipMaskSlot) {
				changed = true
			}
		}
	} else if lb.lastHasClip {
		lb.lastHasClip = false
		if sc.Layers().SetClip(lb.spec.Target, 0, geom.RectF{}, [4]float32{}, 0) {
			changed = true
		}
	}
	return changed
}

func (t *Table) evalLinkValue(mot *motion.Manager, lk *linkSlot) (out float32, srcActive, changed bool) {
	wasDirty := lk.dirty
	lk.dirty = false
	srcVal := float32(0)
	if lk.spec.Motion.IsValid() && mot != nil {
		srcVal, _ = mot.Value(lk.spec.Motion)
		srcActive = mot.IsActive(lk.spec.Motion)
	} else if lk.spec.Scalar != 0 {
		if _, scSlot := t.scalarSlotFor(lk.spec.Scalar); scSlot != nil {
			srcVal = scSlot.value
			srcActive = scSlot.active
		}
	} else if _, look := t.lookSlotFor(lk.spec.Look); look != nil {
		if int(lk.spec.Channel) < len(look.weights) {
			srcVal = look.weights[lk.spec.Channel]
		}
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
	out = lk.spec.OutMin + (lk.spec.OutMax-lk.spec.OutMin)*norm
	changed = out != lk.last || srcActive != lk.lastActive || wasDirty
	lk.last = out
	lk.lastActive = srcActive
	return out, srcActive, changed
}

// Flush updates active Looks and active/dirty Bindings + Links and writes
// resulting deltas straight into sc's Params, Brushes, and Layers tables with
// zero steady-state heap allocations in O(dirty + active) time.
func (t *Table) Flush(sc *scene.Scene, mot *motion.Manager, _ time.Duration) (paramChanged, brushChanged, layerChanged bool) {
	if t == nil || sc == nil {
		return false, false, false
	}
	t.flushEpoch++

	// Detect external track mutations/snaps (SetSpringTarget, ApplyScroll, SetSpringValue, etc.) once per mutation.
	t.syncExternalMotion(mot)

	// 1. Update active Looks from their motion tracks.
	for i := 0; i < len(t.activeLooks); {
		id := t.activeLooks[i]
		l := &t.looks[id]
		if !l.alive {
			l.inActiveList = false
			last := len(t.activeLooks) - 1
			t.activeLooks[i] = t.activeLooks[last]
			t.activeLooks = t.activeLooks[:last]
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
			t.markLookDepsDirty(id)
		}
		if !nowActive && !l.dirty {
			l.inActiveList = false
			last := len(t.activeLooks) - 1
			t.activeLooks[i] = t.activeLooks[last]
			t.activeLooks = t.activeLooks[:last]
			continue
		}
		i++
	}

	// 1b. Update active Scalars from optional motion tracks.
	for i := 0; i < len(t.activeScalars); {
		idx := t.activeScalars[i]
		s := &t.scalars[idx]
		if !s.alive {
			s.inActiveList = false
			last := len(t.activeScalars) - 1
			t.activeScalars[i] = t.activeScalars[last]
			t.activeScalars = t.activeScalars[:last]
			continue
		}
		changed := s.dirty
		valChanged := false
		s.dirty = false
		wasActive := s.active
		nowActive := false
		if mot != nil && s.track.IsValid() {
			if v, ok := mot.Value(s.track); ok && v != s.value {
				s.value = v
				changed = true
				valChanged = true
			}
			if mot.IsActive(s.track) {
				nowActive = true
				changed = true
			}
		}
		s.active = nowActive
		if changed || (wasActive && !nowActive) {
			t.markScalarDepsDirty(idx, valChanged)
		}
		if !nowActive && !s.dirty {
			s.inActiveList = false
			last := len(t.activeScalars) - 1
			t.activeScalars[i] = t.activeScalars[last]
			t.activeScalars = t.activeScalars[:last]
			continue
		}
		i++
	}

	// 2. Evaluate only targets touched by dirty, active, or recently freed Tier-2 Links.
	hasActiveLinks := len(t.dirtyLinks) > 0 || len(t.activeLinks) > 0 ||
		len(t.dirtyLinkLayers) > 0 || len(t.dirtyLinkColors) > 0 || len(t.dirtyLinkParams) > 0
	if hasActiveLinks {
		t.prepareLinkScratch()
		t.evalLinkLayers = t.evalLinkLayers[:0]
		t.evalLinkColors = t.evalLinkColors[:0]
		t.evalLinkParams = t.evalLinkParams[:0]

		enqueueLink := func(id LinkID) {
			if int(id) >= len(t.links) || !t.links[id].alive {
				return
			}
			lk := &t.links[id]
			if lb := lk.spec.LayerBind; lb != 0 && int(lb) < len(t.layers) &&
				t.layers[lb].alive && t.layers[lb].gen == lk.targetGen &&
				t.linkLayerEvalEpoch[lb] != t.flushEpoch {
				t.linkLayerEvalEpoch[lb] = t.flushEpoch
				t.evalLinkLayers = append(t.evalLinkLayers, lb)
			} else if cb := lk.spec.ColorBind; cb != 0 && int(cb) < len(t.colors) &&
				t.colors[cb].alive && t.colors[cb].gen == lk.targetGen &&
				t.linkColorEvalEpoch[cb] != t.flushEpoch {
				t.linkColorEvalEpoch[cb] = t.flushEpoch
				t.evalLinkColors = append(t.evalLinkColors, cb)
			} else if pid := lk.spec.TargetParam; pid != 0 && int(pid) < len(t.linkParamTargetEvalEpoch) &&
				t.linkParamTargetEvalEpoch[pid] != t.flushEpoch {
				t.linkParamTargetEvalEpoch[pid] = t.flushEpoch
				t.evalLinkParams = append(t.evalLinkParams, pid)
			}
		}
		for _, id := range t.dirtyLinks {
			enqueueLink(id)
		}
		for _, id := range t.activeLinks {
			enqueueLink(id)
		}
		for _, lb := range t.dirtyLinkLayers {
			if lb != 0 && int(lb) < len(t.layers) && t.layers[lb].alive && t.linkLayerEvalEpoch[lb] != t.flushEpoch {
				t.linkLayerEvalEpoch[lb] = t.flushEpoch
				t.evalLinkLayers = append(t.evalLinkLayers, lb)
			}
		}
		for _, cb := range t.dirtyLinkColors {
			if cb != 0 && int(cb) < len(t.colors) && t.colors[cb].alive && t.linkColorEvalEpoch[cb] != t.flushEpoch {
				t.linkColorEvalEpoch[cb] = t.flushEpoch
				t.evalLinkColors = append(t.evalLinkColors, cb)
			}
		}
		for _, pid := range t.dirtyLinkParams {
			if pid != 0 && int(pid) < len(t.linkParamTargetEvalEpoch) && t.linkParamTargetEvalEpoch[pid] != t.flushEpoch {
				t.linkParamTargetEvalEpoch[pid] = t.flushEpoch
				t.evalLinkParams = append(t.evalLinkParams, pid)
			}
		}
		t.dirtyLinks = t.dirtyLinks[:0]
		t.activeLinks = t.activeLinks[:0]
		t.dirtyLinkLayers = t.dirtyLinkLayers[:0]
		t.dirtyLinkColors = t.dirtyLinkColors[:0]
		t.dirtyLinkParams = t.dirtyLinkParams[:0]

		for _, lb := range t.evalLinkLayers {
			t.resetLinkLayer(lb)
			slot := &t.layers[lb]
			targetDirty := false
			for _, id := range slot.links {
				lk := &t.links[id]
				if !lk.alive {
					continue
				}
				out, srcActive, changed := t.evalLinkValue(mot, lk)
				if changed {
					targetDirty = true
				}
				if srcActive {
					t.activeLinks = append(t.activeLinks, id)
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
				case LinkLayerScaleX:
					t.linkHasLayer[lb] |= linkLayerBitScaleX
					t.linkScaleX[lb] *= out
				case LinkLayerScaleY:
					t.linkHasLayer[lb] |= linkLayerBitScaleY
					t.linkScaleY[lb] *= out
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
			}
			if targetDirty {
				t.markLayerDirty(lb)
			}
		}

		for _, cb := range t.evalLinkColors {
			t.resetLinkColor(cb)
			slot := &t.colors[cb]
			targetDirty := false
			for _, id := range slot.links {
				lk := &t.links[id]
				if !lk.alive {
					continue
				}
				out, srcActive, changed := t.evalLinkValue(mot, lk)
				if changed {
					targetDirty = true
				}
				if srcActive {
					t.activeLinks = append(t.activeLinks, id)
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
			if targetDirty {
				t.markColorDirty(cb)
			}
		}

		for _, pid := range t.evalLinkParams {
			if int(pid) >= len(t.paramLinkTargets) {
				continue
			}
			var scalars [4]float32
			targetDirty := false
			for _, id := range t.paramLinkTargets[pid] {
				lk := &t.links[id]
				if !lk.alive {
					continue
				}
				out, srcActive, changed := t.evalLinkValue(mot, lk)
				if changed {
					targetDirty = true
				}
				if srcActive {
					t.activeLinks = append(t.activeLinks, id)
				}
				switch lk.spec.TargetKind {
				case LinkParamAlpha, LinkParamScalar0:
					scalars[0] += out
				case LinkParamScalar1:
					scalars[1] += out
				case LinkParamScalar2:
					scalars[2] += out
				case LinkParamScalar3:
					scalars[3] += out
				}
			}
			if targetDirty || scalars != t.paramLinkScalars[pid] {
				t.paramLinkScalars[pid] = scalars
				if sc.Params().SetScalars(pid, scalars) {
					paramChanged = true
				}
			}
		}
	}

	// 3. Flush dirty and motion-active ColorBindings -> sc.Params().
	for _, cid := range t.dirtyColors {
		if int(cid) < len(t.colors) && t.flushColorBinding(sc, mot, cid) {
			paramChanged = true
		}
	}
	t.dirtyColors = t.dirtyColors[:0]
	for i := 0; i < len(t.motionColors); {
		cid := t.motionColors[i]
		if int(cid) >= len(t.colors) || !t.colors[cid].alive {
			if int(cid) < len(t.colors) {
				t.colors[cid].inMotionList = false
			}
			last := len(t.motionColors) - 1
			t.motionColors[i] = t.motionColors[last]
			t.motionColors = t.motionColors[:last]
			continue
		}
		if t.colors[cid].flushEpoch != t.flushEpoch {
			if t.flushColorBinding(sc, mot, cid) {
				paramChanged = true
			}
		}
		if !t.colors[cid].lastMotion {
			t.colors[cid].inMotionList = false
			last := len(t.motionColors) - 1
			t.motionColors[i] = t.motionColors[last]
			t.motionColors = t.motionColors[:last]
			continue
		}
		i++
	}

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
		if bb.spec.MixScalar != 0 {
			if w := clamp01f(t.scalarValueOrZero(bb.spec.MixScalar)); w > 0 {
				if bb.spec.StartMix != 0 {
					c0 = MixPremul(bb.spec.Mix, c0, t.tokenColor(bb.spec.StartMix), w)
				}
				if bb.spec.EndMix != 0 {
					c1 = MixPremul(bb.spec.Mix, c1, t.tokenColor(bb.spec.EndMix), w)
				}
			}
		}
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

	// 5. Clear LayerInMotion for freed mid-motion bindings, then flush dirty and motion-active LayerBindings -> sc.Layers().
	for _, lid := range t.clearMotionLayers {
		if sc.Layers().SetInMotion(lid, false) {
			layerChanged = true
		}
	}
	t.clearMotionLayers = t.clearMotionLayers[:0]

	for _, lid := range t.dirtyLayers {
		if int(lid) < len(t.layers) && t.flushLayerBinding(sc, mot, lid) {
			layerChanged = true
		}
	}
	t.dirtyLayers = t.dirtyLayers[:0]
	for i := 0; i < len(t.motionLayers); {
		lid := t.motionLayers[i]
		if int(lid) >= len(t.layers) || !t.layers[lid].alive {
			if int(lid) < len(t.layers) {
				t.layers[lid].inMotionList = false
			}
			last := len(t.motionLayers) - 1
			t.motionLayers[i] = t.motionLayers[last]
			t.motionLayers = t.motionLayers[:last]
			continue
		}
		if t.layers[lid].flushEpoch != t.flushEpoch {
			if t.flushLayerBinding(sc, mot, lid) {
				layerChanged = true
			}
		}
		if !t.layers[lid].lastMotion {
			t.layers[lid].inMotionList = false
			last := len(t.motionLayers) - 1
			t.motionLayers[i] = t.motionLayers[last]
			t.motionLayers = t.motionLayers[:last]
			continue
		}
		i++
	}

	return paramChanged, brushChanged, layerChanged
}

func maxFloat32f(a, b float32) float32 {
	if a > b {
		return a
	}
	return b
}

func (t *Table) resolveColor(baseTok, hoverTok, pressTok, focusTok, disTok TokenID, lookID LookID, space MixSpace) [4]float32 {
	return t.resolveColorFromBase(t.tokenColor(baseTok), hoverTok, pressTok, focusTok, disTok, lookID, space)
}

func (t *Table) resolveColorFromBase(col [4]float32, hoverTok, pressTok, focusTok, disTok TokenID, lookID LookID, space MixSpace) [4]float32 {
	_, l := t.lookSlotFor(lookID)
	if l == nil {
		return col
	}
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
