package ui

import (
	"fmt"
	"math"
	"reflect"
	"unsafe"

	"github.com/ekesti/etch/gfx/scene"
	"github.com/ekesti/etch/gfx/text"
	"github.com/ekesti/etch/rt/binding"
	"github.com/ekesti/etch/rt/engine"
	"github.com/ekesti/etch/rt/motion"
)

// NodeID identifies a retained slot inside View's dense node arena (0 is invalid).
type NodeID uint32

// ScopeID identifies an incremental rebuild boundary inside View (0 is invalid; 1 is root).
type ScopeID uint32

// NodeKey uniquely identifies a node or resource within its parent scope.
type NodeKey uint64

type nodeKind uint8

const (
	nodeNone nodeKind = iota
	nodeBox
	nodeRow
	nodeCol
	nodeWrap
	nodeGrid
	nodeZStack
	nodeSpacer
	nodeText
	nodeScope
)

const (
	compPaint uint16 = 1 << iota
	compLayer
	compText
	compLayout
)

const (
	nodeFlagExplicitPos uint8 = 1 << iota
	nodeFlagHasBg
	nodeFlagHidden
	nodeFlagExplicitKey
)

const (
	nodeDirtyBuild uint16 = 1 << iota
	nodeDirtyLayout
	nodeDirtyCommit
)

// hotNode is the pointer-free hot per-node record kept in one contiguous arena
// slice (~120 B, 0 GC pointers) so tree traversals stay cache-dense.
type hotNode struct {
	key         NodeKey       // 8 B
	chunk       scene.ChunkID // 8 B (head of static run chunk or own single chunk)
	parent      NodeID        // 4 B
	firstChild  NodeID        // 4 B
	lastChild   NodeID        // 4 B
	nextSibling NodeID        // 4 B
	prevSibling NodeID        // 4 B
	scope       ScopeID       // 4 B
	ownedScope  ScopeID       // 4 B (non-zero for nodeScope boundaries)
	zOrder      int32         // 4 B
	dirty       uint16        // 2 B
	layer       scene.LayerID // 2 B
	kind        nodeKind      // 1 B
	flags       uint8         // 1 B
	align       [2]Align      // 2 B (main, cross)
	compMask    uint16        // 2 B
	alive       bool          // 1 B
	_           byte          // 1 B pad
	bgRGBA      uint32        // 4 B
	opacity     float32       // 4 B
	rect        [4]float32    // 16 B: x, y, w, h resolved DIPs (parent-relative during layout)
	size        [2]Size       // 16 B: width, height constraints
	gap         [2]float32    // 8 B: gapX, gapY
	coldPaint   uint32        // 4 B (1-based index into coldPaints)
	coldLayer   uint32        // 4 B (1-based index into coldLayers)
	coldText    uint32        // 4 B (1-based index into coldTexts)
	coldLayout  uint32        // 4 B (1-based index into coldLayouts)
}

var _ = [1]struct{}{}[boolToInt(unsafe.Sizeof(hotNode{}) <= 128)]

func boolToInt(b bool) int {
	if b {
		return 0
	}
	return 2
}

type coldLayout struct {
	pad  Edge
	posX float32
	posY float32
}

type coldPaint struct {
	bg          Color
	bgRes       uint32
	radii       [4]float32
	squircle    bool
	border      Border
	borderRes   uint32
	shadow      Shadow
	shadowRes   uint32
	shadowChunk scene.ChunkID
	blur        Blur
}

type coldLayer struct {
	clip      ClipMode
	blend     scene.BlendMode
	isolate   bool
	tx, ty    Float
	sx, sy    Float
	rot       Float
	op        Float
	has3D     bool
	m3d       [16]float32
	layerBind binding.LayerBindingID
	links     []binding.LinkID
	scalars   []scalarRefKey
	blurParam scene.ParamID
	lastSig   layerBindSig
}

type layerBindSig struct {
	tx, ty, sx, sy, rot, op motion.TrackID
	hasLinks                bool
}

type scalarRefKey struct {
	state *State[float32]
	slot  uint32
}

type coldText struct {
	str            string
	st             *State[string]
	style          text.Style
	color          Color
	colorRes       uint32
	block          *engine.TextBlock
	node           NodeID
	gen            uint32
	lastMaxW       float32
	lastFgParam    scene.ParamID
	lastInlineRGBA uint32
	unsub          func()
	dirty          bool
}

type scopeSubSlot struct {
	ptr   uintptr
	unsub func(*View, ScopeID)
	used  bool
}

type scopeSlot struct {
	alive        bool
	dirty        bool
	depth        uint16
	node         NodeID
	parent       ScopeID
	key          NodeKey
	fn           func(*Ctx)
	inheritedCtx []contextEntry
	unsubs       []scopeSubSlot
	uses         []useSlot
	motions      []motionSlot
}

type useSlot struct {
	key     NodeKey
	val     any
	used    bool
	dispose func()
}

type motionSlot struct {
	key    NodeKey
	isTw   bool
	track  motion.TrackID
	target float32
	curVal float32
	used   bool
}

type sharedTokenSlot struct {
	alive bool
	gen   uint32
	refs  uint32
	state *State[Color]
	token binding.TokenID
	param scene.ParamID
	bind  binding.ColorBindingID
	unsub func()
}

type sharedScalarSlot struct {
	alive  bool
	gen    uint32
	refs   uint32
	state  *State[float32]
	scalar binding.ScalarID
	unsub  func()
}

// ArenaStats reports live node/scope/cold-slab occupancy and average bytes per node.
type ArenaStats struct {
	LiveNodes     int
	LiveScopes    int
	HotBytes      int
	ColdBytes     int
	TotalBytes    int
	BytesPerNode  float64
	HotNodeSizeOf int
}

// Scope isolates reactive rebuilds at the current position in parent's child list.
// When clean and ancestor Context[T] entries are unchanged, fn is skipped completely.
func Scope(c *Ctx, key any, fn func(*Ctx)) {
	if fn == nil {
		return
	}
	if c == nil || c.v == nil {
		fn(c)
		return
	}
	v := c.v
	var nk NodeKey
	if key != nil {
		nk = c.KeyID(key)
	} else if c.hasNextKey {
		nk = c.consumeNextKey()
	}
	parentNode := c.curParent
	id := v.reconcileChild(parentNode, nk, nodeScope)
	n := &v.nodes[id]
	n.dirty |= nodeDirtyBuild | nodeDirtyCommit

	scID := n.ownedScope
	var ss *scopeSlot
	isNew := false
	if scID == 0 || int(scID) >= len(v.scopes) || !v.scopes[scID].alive {
		scID = v.allocScope()
		n.ownedScope = scID
		ss = &v.scopes[scID]
		ss.alive = true
		ss.dirty = true
		ss.node = id
		ss.parent = c.curScope
		if int(c.curScope) < len(v.scopes) {
			ss.depth = v.scopes[c.curScope].depth + 1
		}
		ss.key = nk
		isNew = true
	} else {
		ss = &v.scopes[scID]
	}
	ss.fn = fn

	// Check if ancestor Context[T] slice changed since last build of this scope.
	ctxChanged := !contextsEqual(ss.inheritedCtx, c.ctxStack)
	if ctxChanged {
		ss.inheritedCtx = append(ss.inheritedCtx[:0], c.ctxStack...)
		ss.dirty = true
	}

	if !isNew && !ss.dirty && !c.forceRebuild {
		// Clean child scope: preserve its entire retained subtree without executing fn.
		return
	}

	v.runScopeBuild(c, scID, false)
}

// Use pins a stateful value created by init across rebuilds of the active scope
// (keyed by (ScopeID, key)), and deterministically invokes Dispose() or Close()
// if T implements either when the slot or scope unmounts.
func Use[T any](c *Ctx, key any, init func() T) T {
	if c == nil || c.v == nil || c.curScope == 0 {
		if init != nil {
			return init()
		}
		var zero T
		return zero
	}
	nk := c.KeyID(key)
	ss := &c.v.scopes[c.curScope]
	for i := range ss.uses {
		if ss.uses[i].key == nk {
			ss.uses[i].used = true
			if typed, ok := ss.uses[i].val.(T); ok {
				return typed
			}
			// Key collision with different type: dispose old cleanly before re-init.
			if ss.uses[i].dispose != nil {
				ss.uses[i].dispose()
			}
			var val T
			if init != nil {
				val = init()
			}
			ss.uses[i].val = val
			ss.uses[i].dispose = extractDisposer(val)
			return val
		}
	}
	var val T
	if init != nil {
		val = init()
	}
	ss.uses = append(ss.uses, useSlot{
		key:     nk,
		val:     val,
		used:    true,
		dispose: extractDisposer(val),
	})
	return val
}

func extractDisposer(v any) func() {
	if d, ok := v.(interface{ Dispose() }); ok {
		return d.Dispose
	}
	if cl, ok := v.(interface{ Close() error }); ok {
		return func() { _ = cl.Close() }
	}
	return nil
}

func contextsEqual(a, b []contextEntry) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i].keyID != b[i].keyID {
			return false
		}
		av, bv := a[i].val, b[i].val
		if av == nil && bv == nil {
			continue
		}
		if av == nil || bv == nil {
			return false
		}
		ta, tb := reflect.TypeOf(av), reflect.TypeOf(bv)
		if ta != tb || !ta.Comparable() || av != bv {
			return false
		}
	}
	return true
}

const (
	fnvOffset64 uint64 = 14695981039346656037
	fnvPrime64  uint64 = 1099511628211
)

func fnvMixByte(h uint64, b byte) uint64 {
	return (h ^ uint64(b)) * fnvPrime64
}

func fnvMixU32(h uint64, v uint32) uint64 {
	h = (h ^ uint64(byte(v))) * fnvPrime64
	h = (h ^ uint64(byte(v>>8))) * fnvPrime64
	h = (h ^ uint64(byte(v>>16))) * fnvPrime64
	h = (h ^ uint64(byte(v>>24))) * fnvPrime64
	return h
}

func fnvMixU64(h, v uint64) uint64 {
	for i := range 8 {
		h = (h ^ uint64(byte(v>>(8*i)))) * fnvPrime64
	}
	return h
}

func fnvMixStr(h uint64, s string) uint64 {
	for i := 0; i < len(s); i++ {
		h = (h ^ uint64(s[i])) * fnvPrime64
	}
	return h
}

func deriveIntKey(scope ScopeID, k int) NodeKey {
	h := fnvMixU32(fnvOffset64, uint32(scope))
	h = fnvMixByte(h, 2)
	h = fnvMixU64(h, uint64(k))
	if h == 0 {
		h = 1
	}
	return NodeKey(h)
}

func deriveStrKey(scope ScopeID, k string) NodeKey {
	h := fnvMixU32(fnvOffset64, uint32(scope))
	h = fnvMixByte(h, 1)
	h = fnvMixStr(h, k)
	if h == 0 {
		h = 1
	}
	return NodeKey(h)
}

func deriveU64Key(scope ScopeID, k uint64) NodeKey {
	h := fnvMixU32(fnvOffset64, uint32(scope))
	h = fnvMixByte(h, 3)
	h = fnvMixU64(h, k)
	if h == 0 {
		h = 1
	}
	return NodeKey(h)
}

func deriveNodeKey(scope ScopeID, salt any, ordinal uint32) NodeKey {
	h := fnvMixU32(fnvOffset64, uint32(scope))
	if salt == nil {
		h = fnvMixByte(h, 0)
		h = fnvMixU32(h, ordinal)
		sum := h | (uint64(ordinal) & 0x1)
		if sum == 0 {
			sum = 1
		}
		return NodeKey(sum)
	}
	switch k := salt.(type) {
	case NodeKey:
		h = fnvMixByte(h, 4)
		h = fnvMixU64(h, uint64(k))
	case string:
		h = fnvMixByte(h, 1)
		h = fnvMixStr(h, k)
	case int:
		h = fnvMixByte(h, 2)
		h = fnvMixU64(h, uint64(k))
	case int64:
		h = fnvMixByte(h, 5)
		h = fnvMixU64(h, uint64(k))
	case int32:
		h = fnvMixByte(h, 6)
		h = fnvMixU32(h, uint32(k))
	case int16:
		h = fnvMixByte(h, 7)
		h = fnvMixU32(h, uint32(uint16(k)))
	case int8:
		h = fnvMixByte(h, 8)
		h = fnvMixByte(h, byte(k))
	case uint:
		h = fnvMixByte(h, 9)
		h = fnvMixU64(h, uint64(k))
	case uint64:
		h = fnvMixByte(h, 3)
		h = fnvMixU64(h, k)
	case uint32:
		h = fnvMixByte(h, 10)
		h = fnvMixU32(h, k)
	case uint16:
		h = fnvMixByte(h, 11)
		h = fnvMixU32(h, uint32(k))
	case uint8:
		h = fnvMixByte(h, 12)
		h = fnvMixByte(h, k)
	case uintptr:
		h = fnvMixByte(h, 13)
		h = fnvMixU64(h, uint64(k))
	case bool:
		h = fnvMixByte(h, 14)
		if k {
			h = fnvMixByte(h, 1)
		} else {
			h = fnvMixByte(h, 0)
		}
	default:
		rt := reflect.TypeOf(salt)
		if rt != nil {
			h = fnvMixByte(h, 15)
			h = fnvMixStr(h, rt.PkgPath())
			h = fnvMixStr(h, rt.Name())
			if rt.Kind() == reflect.Pointer {
				h = fnvMixU64(h, uint64(reflect.ValueOf(salt).Pointer()))
				if h == 0 {
					h = 1
				}
				return NodeKey(h)
			}
		}
		if st, ok := salt.(interface{ String() string }); ok {
			h = fnvMixStr(h, st.String())
		} else {
			h = fnvMixStr(h, fmt.Sprint(salt))
		}
	}
	if h == 0 {
		h = 1
	}
	return NodeKey(h)
}

func (v *View) allocNode(scope ScopeID, key NodeKey, kind nodeKind) NodeID {
	var id NodeID
	if n := len(v.freeNodes); n > 0 {
		id = v.freeNodes[n-1]
		v.freeNodes = v.freeNodes[:n-1]
	} else {
		id = NodeID(len(v.nodes))
		v.nodes = append(v.nodes, hotNode{})
	}
	v.nodes[id] = hotNode{
		key:     key,
		scope:   scope,
		kind:    kind,
		alive:   true,
		dirty:   nodeDirtyBuild | nodeDirtyLayout | nodeDirtyCommit,
		opacity: 1,
	}
	v.liveNodes++
	return id
}

func (v *View) allocScope() ScopeID {
	var id ScopeID
	if n := len(v.freeScopes); n > 0 {
		id = v.freeScopes[n-1]
		v.freeScopes = v.freeScopes[:n-1]
	} else {
		id = ScopeID(len(v.scopes))
		v.scopes = append(v.scopes, scopeSlot{})
	}
	v.scopes[id] = scopeSlot{alive: true, dirty: true}
	v.liveScopes++
	return id
}

func (v *View) allocColdPaint(n *hotNode) *coldPaint {
	if n.coldPaint != 0 {
		return &v.coldPaints[n.coldPaint]
	}
	var idx uint32
	if c := len(v.freePaints); c > 0 {
		idx = v.freePaints[c-1]
		v.freePaints = v.freePaints[:c-1]
	} else {
		idx = uint32(len(v.coldPaints))
		v.coldPaints = append(v.coldPaints, coldPaint{})
	}
	v.coldPaints[idx] = coldPaint{}
	n.coldPaint = idx
	n.compMask |= compPaint
	return &v.coldPaints[idx]
}

func (v *View) allocColdLayer(n *hotNode) *coldLayer {
	if n.coldLayer != 0 {
		return &v.coldLayers[n.coldLayer]
	}
	var idx uint32
	if c := len(v.freeLayers); c > 0 {
		idx = v.freeLayers[c-1]
		v.freeLayers = v.freeLayers[:c-1]
	} else {
		idx = uint32(len(v.coldLayers))
		v.coldLayers = append(v.coldLayers, coldLayer{})
	}
	v.coldLayers[idx] = coldLayer{sx: Const(1), sy: Const(1), op: Const(1)}
	n.coldLayer = idx
	n.compMask |= compLayer
	return &v.coldLayers[idx]
}

func (v *View) allocColdText(n *hotNode) *coldText {
	if n.coldText != 0 {
		return &v.coldTexts[n.coldText]
	}
	var idx uint32
	if c := len(v.freeTexts); c > 0 {
		idx = v.freeTexts[c-1]
		v.freeTexts = v.freeTexts[:c-1]
	} else {
		idx = uint32(len(v.coldTexts))
		v.coldTexts = append(v.coldTexts, coldText{})
		v.pendingMu.Lock()
		v.pendingTxtQueued = append(v.pendingTxtQueued, false)
		v.pendingMu.Unlock()
	}
	gen := v.coldTexts[idx].gen + 1
	if gen == 0 {
		gen = 1
	}
	v.coldTexts[idx] = coldText{gen: gen}
	n.coldText = idx
	n.compMask |= compText
	return &v.coldTexts[idx]
}

func (v *View) allocColdLayout(n *hotNode) *coldLayout {
	if n.coldLayout != 0 {
		return &v.coldLayouts[n.coldLayout]
	}
	var idx uint32
	if c := len(v.freeLayouts); c > 0 {
		idx = v.freeLayouts[c-1]
		v.freeLayouts = v.freeLayouts[:c-1]
	} else {
		idx = uint32(len(v.coldLayouts))
		v.coldLayouts = append(v.coldLayouts, coldLayout{})
	}
	v.coldLayouts[idx] = coldLayout{}
	n.coldLayout = idx
	n.compMask |= compLayout
	return &v.coldLayouts[idx]
}

// buildCursor records where the next reconciled child should land inside a parent.
type buildFrame struct {
	parent      NodeID
	prevCursor  NodeID
	newLast     NodeID
	ordinal     uint32
	unmatched   []NodeID
	usedKeys    map[NodeKey]struct{}
	oldKeyCache map[NodeKey]NodeID
}

func (v *View) pushParent(c *Ctx, parent NodeID) {
	first := v.nodes[parent].firstChild
	// Detach children temporarily from parent while building, tracking old cursor for O(1) ordered reuse.
	c.buildFrames = append(c.buildFrames, buildFrame{
		parent:     parent,
		prevCursor: first,
	})
	v.nodes[parent].firstChild = 0
	v.nodes[parent].lastChild = 0
	c.curParent = parent
}

func (v *View) popParent(c *Ctx) {
	nFrames := len(c.buildFrames)
	if nFrames == 0 {
		return
	}
	fr := &c.buildFrames[nFrames-1]
	// Free any remaining old children from prevCursor onward (plus unmatched slots skipped during out-of-order lookups).
	for cur := fr.prevCursor; cur != 0; {
		nxt := v.nodes[cur].nextSibling
		v.nodes[cur].prevSibling = 0
		v.nodes[cur].nextSibling = 0
		v.freeSubtree(cur)
		cur = nxt
	}
	for _, id := range fr.unmatched {
		if id != 0 && int(id) < len(v.nodes) && v.nodes[id].alive && v.nodes[id].parent == fr.parent {
			v.freeSubtree(id)
		}
	}
	c.buildFrames = c.buildFrames[:nFrames-1]
	if nFrames >= 2 {
		c.curParent = c.buildFrames[nFrames-2].parent
	} else {
		c.curParent = 0
	}
}

func (v *View) reconcileChild(parent NodeID, key NodeKey, kind nodeKind) NodeID {
	if parent == 0 || len(v.ctx.buildFrames) == 0 {
		return 0
	}
	fr := &v.ctx.buildFrames[len(v.ctx.buildFrames)-1]
	explicit := key != 0
	if !explicit {
		fr.ordinal++
		key = deriveNodeKey(v.ctx.curScope, nil, fr.ordinal)
	}

	var reused NodeID
	cur := fr.prevCursor
	if cur != 0 {
		curExplicit := v.nodes[cur].flags&nodeFlagExplicitKey != 0
		if v.nodes[cur].key == key && v.nodes[cur].kind == kind && curExplicit == explicit {
			reused = cur
			if explicit && fr.oldKeyCache != nil {
				delete(fr.oldKeyCache, key)
			}
			fr.prevCursor = v.nodes[cur].nextSibling
			if fr.prevCursor != 0 {
				v.nodes[fr.prevCursor].prevSibling = 0
			}
		} else if explicit {
			reused = v.findAndSpliceOldChild(fr, parent, key, kind)
		}
	}

	var id NodeID
	if reused != 0 {
		id = reused
		n := &v.nodes[id]
		n.prevSibling = fr.newLast
		n.nextSibling = 0
		n.scope = v.ctx.curScope
		n.dirty |= nodeDirtyBuild | nodeDirtyCommit
	} else {
		id = v.allocNode(v.ctx.curScope, key, kind)
		v.nodes[id].parent = parent
		v.nodes[id].prevSibling = fr.newLast
		if explicit {
			v.nodes[id].flags |= nodeFlagExplicitKey
		}
	}

	// Append id to parent's rebuilt child list.
	pNode := &v.nodes[parent]
	if fr.newLast == 0 {
		pNode.firstChild = id
	} else {
		v.nodes[fr.newLast].nextSibling = id
	}
	pNode.lastChild = id
	fr.newLast = id
	return id
}

func (v *View) findAndSpliceOldChild(fr *buildFrame, parent NodeID, key NodeKey, kind nodeKind) NodeID {
	if fr.prevCursor == 0 {
		return 0
	}
	scan := fr.prevCursor
	steps := 0
	var reused NodeID
	for scan != 0 && steps < 4 {
		if v.nodes[scan].key == key {
			reused = scan
			break
		}
		scan = v.nodes[scan].nextSibling
		steps++
	}
	if reused == 0 && fr.oldKeyCache == nil {
		m := make(map[NodeKey]NodeID, 8)
		for p := fr.prevCursor; p != 0; p = v.nodes[p].nextSibling {
			if _, exists := m[v.nodes[p].key]; !exists {
				m[v.nodes[p].key] = p
			}
		}
		fr.oldKeyCache = m
	}
	if reused == 0 && fr.oldKeyCache != nil {
		if cand, ok := fr.oldKeyCache[key]; ok && cand != 0 && v.nodes[cand].alive && v.nodes[cand].parent == parent {
			reused = cand
		}
	}
	if reused != 0 {
		if fr.oldKeyCache != nil {
			delete(fr.oldKeyCache, key)
		}
		if reused == fr.prevCursor {
			fr.prevCursor = v.nodes[reused].nextSibling
			if fr.prevCursor != 0 {
				v.nodes[fr.prevCursor].prevSibling = 0
			}
		}
		prev := v.nodes[reused].prevSibling
		nxt := v.nodes[reused].nextSibling
		if prev != 0 {
			v.nodes[prev].nextSibling = nxt
		}
		if nxt != 0 {
			v.nodes[nxt].prevSibling = prev
		}
		v.nodes[reused].prevSibling = 0
		v.nodes[reused].nextSibling = 0
		if v.nodes[reused].kind != kind {
			fr.unmatched = append(fr.unmatched, reused)
			return 0
		}
	}
	return reused
}

func (v *View) freeSubtree(id NodeID) {
	if id == 0 || int(id) >= len(v.nodes) || !v.nodes[id].alive {
		return
	}
	// First recursively unmount all children.
	for ch := v.nodes[id].firstChild; ch != 0; {
		nxt := v.nodes[ch].nextSibling
		v.freeSubtree(ch)
		ch = nxt
	}
	n := &v.nodes[id]

	// Free owned scope if this was a scope boundary node.
	if n.ownedScope != 0 {
		v.freeScope(n.ownedScope)
		n.ownedScope = 0
	}

	// Free retained scene ChunkID owned by this node.
	if n.chunk != 0 && v.surf != nil && v.surf.Scene() != nil {
		v.surf.Scene().FreeChunk(n.chunk)
		n.chunk = 0
	}

	// Free cold slabs & their GPU/binding/text/State resources.
	if n.coldText != 0 {
		v.freeColdText(id, n)
	}
	if n.coldPaint != 0 {
		v.freeColdPaint(n)
	}
	if n.coldLayer != 0 {
		v.freeColdLayer(n)
	}
	if n.coldLayout != 0 {
		v.coldLayouts[n.coldLayout] = coldLayout{}
		v.freeLayouts = append(v.freeLayouts, n.coldLayout)
		n.coldLayout = 0
	}

	// Free owned scene LayerID after bindings referencing it are freed.
	if n.layer != 0 && v.surf != nil && v.surf.Scene() != nil {
		v.surf.Scene().Layers().Free(n.layer)
		n.layer = 0
	}

	*n = hotNode{}
	v.freeNodes = append(v.freeNodes, id)
	v.liveNodes--
}

func (v *View) freeScope(scID ScopeID) {
	if scID == 0 || int(scID) >= len(v.scopes) || !v.scopes[scID].alive {
		return
	}
	ss := &v.scopes[scID]
	for _, sub := range ss.unsubs {
		if sub.unsub != nil {
			sub.unsub(v, scID)
		}
	}
	for i := len(ss.uses) - 1; i >= 0; i-- {
		if ss.uses[i].dispose != nil {
			ss.uses[i].dispose()
		}
	}
	if v.surf != nil && v.surf.Motion() != nil {
		mot := v.surf.Motion()
		for i := range ss.motions {
			if ss.motions[i].track.IsValid() {
				mot.Release(ss.motions[i].track)
			}
		}
	}
	*ss = scopeSlot{}
	if scID != 1 {
		v.freeScopes = append(v.freeScopes, scID)
	}
	v.liveScopes--
}

func (v *View) allocColorBind(slot *uint32) *colorBindingRes {
	if *slot != 0 {
		return &v.colorBinds[*slot]
	}
	var idx uint32
	if n := len(v.freeColorBinds); n > 0 {
		idx = v.freeColorBinds[n-1]
		v.freeColorBinds = v.freeColorBinds[:n-1]
	} else {
		idx = uint32(len(v.colorBinds))
		v.colorBinds = append(v.colorBinds, colorBindingRes{})
	}
	v.colorBinds[idx] = colorBindingRes{}
	*slot = idx
	return &v.colorBinds[idx]
}

func (v *View) freeColorBind(slot *uint32) {
	if *slot == 0 {
		return
	}
	idx := *slot
	res := &v.colorBinds[idx]
	v.freeColorRes(res)
	v.freeColorBinds = append(v.freeColorBinds, idx)
	*slot = 0
}

func (v *View) freeColorRes(res *colorBindingRes) {
	if v.surf == nil {
		*res = colorBindingRes{}
		return
	}
	sc := v.surf.Scene()
	tbl := v.surf.Bindings()
	if tbl != nil && res.link != 0 {
		tbl.FreeLink(res.link)
	}
	if tbl != nil && res.bind != 0 {
		tbl.FreeColorBinding(res.bind)
	}
	if tbl != nil && res.ownTok != 0 {
		tbl.FreeToken(res.ownTok)
	}
	if tbl != nil && res.mixTok != 0 {
		tbl.FreeToken(res.mixTok)
	}
	if res.baseSt != nil {
		v.releaseStateColorToken(res.baseSt)
	}
	if res.mixSt != nil {
		v.releaseStateColorToken(res.mixSt)
	}
	if res.scSt != nil {
		v.releaseStateScalar(res.scSt)
	} else if tbl != nil && res.scalar != 0 {
		tbl.FreeScalar(nil, res.scalar)
	}
	if res.opSt != nil {
		v.releaseStateScalar(res.opSt)
	} else if tbl != nil && res.opSc != 0 {
		tbl.FreeScalar(nil, res.opSc)
	}
	if sc != nil && res.param != 0 && !res.isSharedParam {
		if res.isInterned {
			sc.Params().ReleaseColor(res.param)
		} else {
			sc.Params().Free(res.param)
		}
	}
	*res = colorBindingRes{}
}

func (v *View) freeColdPaint(n *hotNode) {
	idx := n.coldPaint
	cp := &v.coldPaints[idx]
	v.freeColorBind(&cp.bgRes)
	v.freeColorBind(&cp.borderRes)
	v.freeColorBind(&cp.shadowRes)
	if cp.shadowChunk != 0 && v.surf != nil && v.surf.Scene() != nil {
		v.surf.Scene().FreeChunk(cp.shadowChunk)
	}
	*cp = coldPaint{}
	v.freePaints = append(v.freePaints, idx)
	n.coldPaint = 0
	n.compMask &^= compPaint
}

func (v *View) freeColdLayer(n *hotNode) {
	idx := n.coldLayer
	cl := &v.coldLayers[idx]
	if v.surf != nil {
		tbl := v.surf.Bindings()
		sc := v.surf.Scene()
		if tbl != nil {
			for _, lk := range cl.links {
				tbl.FreeLink(lk)
			}
			if cl.layerBind != 0 {
				tbl.FreeLayerBinding(cl.layerBind)
			}
			for _, sr := range cl.scalars {
				if sr.state != nil {
					v.releaseStateScalar(sr.state)
				}
			}
		}
		if sc != nil && cl.blurParam != 0 {
			sc.Params().Free(cl.blurParam)
		}
	}
	*cl = coldLayer{}
	v.freeLayers = append(v.freeLayers, idx)
	n.coldLayer = 0
	n.compMask &^= compLayer
}

func (v *View) freeColdText(nodeID NodeID, n *hotNode) {
	idx := n.coldText
	ct := &v.coldTexts[idx]
	if ct.unsub != nil {
		ct.unsub()
	}
	if ct.block != nil {
		ct.block.Free()
	}
	v.freeColorBind(&ct.colorRes)
	gen := ct.gen
	*ct = coldText{gen: gen}
	v.freeTexts = append(v.freeTexts, idx)
	n.coldText = 0
	n.compMask &^= compText
	_ = nodeID
}

func (v *View) resetNodePaintOnReuse(id NodeID) {
	n := &v.nodes[id]
	n.bgRGBA = 0
	n.flags &^= nodeFlagHasBg | nodeFlagExplicitPos
	n.opacity = 1
	n.size = [2]Size{}
	n.gap = [2]float32{}
	n.align = [2]Align{}
	n.zOrder = 0
	if n.coldPaint != 0 {
		cp := &v.coldPaints[n.coldPaint]
		cp.bg = Color{}
		cp.radii = [4]float32{}
		cp.squircle = false
		cp.border = Border{}
		cp.shadow = Shadow{}
		cp.blur = Blur{}
		// Preserve bgRes / borderRes / shadowRes for diff-in-place during commit!
	}
	if n.coldLayer != 0 {
		cl := &v.coldLayers[n.coldLayer]
		cl.clip = ClipNone
		cl.blend = scene.BlendNormal
		cl.isolate = false
		cl.tx, cl.ty = Float{}, Float{}
		cl.sx, cl.sy = Const(1), Const(1)
		cl.rot = Float{}
		cl.op = Const(1)
		cl.has3D = false
		cl.m3d = [16]float32{}
		// Preserve layerBind / links / scalars / blurParam for diff-in-place during commit!
	}
	if n.coldLayout != 0 {
		v.coldLayouts[n.coldLayout] = coldLayout{}
	}
	if n.coldText != 0 {
		ct := &v.coldTexts[n.coldText]
		if ct.color != (Color{}) {
			ct.color = Color{}
			ct.dirty = true
			n.dirty |= nodeDirtyCommit
		}
	}
}

func (v *View) ArenaStats() ArenaStats {
	hotB := len(v.nodes) * int(unsafe.Sizeof(hotNode{}))
	coldB := len(v.coldLayouts)*int(unsafe.Sizeof(coldLayout{})) +
		len(v.coldPaints)*int(unsafe.Sizeof(coldPaint{})) +
		len(v.coldLayers)*int(unsafe.Sizeof(coldLayer{})) +
		len(v.coldTexts)*int(unsafe.Sizeof(coldText{})) +
		len(v.colorBinds)*int(unsafe.Sizeof(colorBindingRes{})) +
		len(v.scopes)*int(unsafe.Sizeof(scopeSlot{}))
	tot := hotB + coldB
	per := 0.0
	if v.liveNodes > 0 {
		per = float64(tot) / float64(v.liveNodes)
	}
	return ArenaStats{
		LiveNodes:     v.liveNodes,
		LiveScopes:    v.liveScopes,
		HotBytes:      hotB,
		ColdBytes:     coldB,
		TotalBytes:    tot,
		BytesPerNode:  per,
		HotNodeSizeOf: int(unsafe.Sizeof(hotNode{})),
	}
}

func almostEqual32(a, b float32) bool { return math.Abs(float64(a-b)) <= 1e-6 }
