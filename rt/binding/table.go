package binding

import (
	"math/bits"

	"github.com/ekesti/etch/gfx/scene"
	"github.com/ekesti/etch/rt/motion"
)

const (
	lookIndexBits = 20
	lookIndexMask = (1 << lookIndexBits) - 1
	lookGenMask   = (1 << (32 - lookIndexBits)) - 1 // 12 bits: 1..4095
)

func packGenID(idx, gen uint32) uint32 {
	g := gen & lookGenMask
	if g == 0 {
		g = 1
	}
	return (g << lookIndexBits) | (idx & lookIndexMask)
}

func unpackGenID(id uint32) (idx, gen uint32) {
	return id & lookIndexMask, (id >> lookIndexBits) & lookGenMask
}

func makeLookID(idx, gen uint32) LookID     { return LookID(packGenID(idx, gen)) }
func makeScalarID(idx, gen uint32) ScalarID { return ScalarID(packGenID(idx, gen)) }

func nextGen12(prev uint32) uint32 {
	g := (prev + 1) & lookGenMask
	if g == 0 {
		g = 1
	}
	return g
}

func nextGen32(prev uint32) uint32 {
	g := prev + 1
	if g == 0 {
		g = 1
	}
	return g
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

// Take checks if scopeID is set, clears it, and reports whether it was dirty.
func (s *ScopeSet) Take(scopeID uint32) bool {
	if s == nil {
		return false
	}
	word := int(scopeID >> 6)
	if word >= len(s.bits) {
		return false
	}
	mask := uint64(1) << (scopeID & 63)
	if s.bits[word]&mask == 0 {
		return false
	}
	s.bits[word] &^= mask
	return true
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
	exprs   []exprSlot

	freeTokens    []TokenID
	freeLooks     []uint32
	freeScalars   []uint32
	freeColors    []ColorBindingID
	freeBrushes   []BrushBindingID
	freeLayers    []LayerBindingID
	freeLinks     []LinkID
	freeExprs     []uint32
	exprEdges     []exprEdge
	freeExprEdges []uint32

	dirtyColors              []ColorBindingID
	dirtyBrushes             []BrushBindingID
	dirtyLayers              []LayerBindingID
	dirtyLinks               []LinkID
	dirtyExprs               []uint32
	activeLooks              []uint32
	activeScalars            []uint32
	activeExprs              []uint32
	trackScalars             []uint32
	trackExprs               []uint32
	evalExprSubgraph         []uint32
	exprQueue                []uint32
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
	linkClipRadius  []float32
	linkHasLayer    []uint16
	linkParamScalar [][4]float32
	linkParamAlpha  []float32
	linkHasParam    []uint8
}

// NewTable constructs a binding Table with reserved sentinel 0 slots.
func NewTable() *Table {
	return &Table{
		epoch:     1,
		tokens:    make([]tokenSlot, 1, 32),
		looks:     make([]lookSlot, 1, 32),
		scalars:   make([]scalarSlot, 1, 32),
		colors:    make([]colorBindSlot, 1, 32),
		brushes:   make([]brushBindSlot, 1, 16),
		layers:    make([]layerBindSlot, 1, 32),
		links:     make([]linkSlot, 1, 16),
		exprs:     make([]exprSlot, 1, 32),
		exprEdges: make([]exprEdge, 1, 64),
	}
}

// Reset clears all tokens, looks, scalars, expressions, bindings, links, and scratch buffers cleanly.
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
	clear(t.exprs[1:])
	t.exprs = t.exprs[:1]
	t.freeExprs = t.freeExprs[:0]
	clear(t.exprEdges[1:])
	t.exprEdges = t.exprEdges[:1]
	t.freeExprEdges = t.freeExprEdges[:0]
	t.dirtyColors = t.dirtyColors[:0]
	t.dirtyBrushes = t.dirtyBrushes[:0]
	t.dirtyLayers = t.dirtyLayers[:0]
	t.dirtyLinks = t.dirtyLinks[:0]
	t.dirtyExprs = t.dirtyExprs[:0]
	t.activeLooks = t.activeLooks[:0]
	t.activeScalars = t.activeScalars[:0]
	t.activeExprs = t.activeExprs[:0]
	t.trackScalars = t.trackScalars[:0]
	t.trackExprs = t.trackExprs[:0]
	t.evalExprSubgraph = t.evalExprSubgraph[:0]
	t.exprQueue = t.exprQueue[:0]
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
	t.linkClipRadius = t.linkClipRadius[:0]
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

func appendUniqueID[T comparable](dst []T, id T) []T {
	for _, x := range dst {
		if x == id {
			return dst
		}
	}
	return append(dst, id)
}

func swapRemoveAt[T any](dst []T, i int) []T {
	last := len(dst) - 1
	dst[i] = dst[last]
	var zero T
	dst[last] = zero
	return dst[:last]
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

func maxFloat32f(a, b float32) float32 {
	if a > b {
		return a
	}
	return b
}
