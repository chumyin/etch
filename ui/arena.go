package ui

import (
	"fmt"
	"math"
	"reflect"
	"unsafe"

	"github.com/ekesti/etch/gfx/geom"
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
	nodeFlagAlive uint8 = 1 << iota
	nodeFlagExplicitPos
	nodeFlagHasBg
	nodeFlagHidden
	nodeFlagExplicitKey
	nodeFlagCollapsed
	nodeFlagFloat
	nodeFlagRelayoutBound
)

const (
	nodeDirtyBuild uint8 = 1 << iota
	nodeDirtyLayout
	nodeDirtyCommit
	nodeDirtySubtreeLayout
	nodeDirtySubtreeCommit
	nodeDirtyBoundary
)

const (
	layoutFlagAlignSelfMask uint8 = 0x07
	layoutFlagDirShift            = 3
	layoutFlagDirMask       uint8 = 0x18
	layoutFlagCustom        uint8 = 1 << 5
	layoutFlagOnLayout      uint8 = 1 << 6
	layoutFlagScroll        uint8 = 1 << 7
)

// hotNode is the pointer-free hot per-node record kept in one contiguous arena
// slice (96 B exact, 0 GC pointers) so tree traversals stay cache-dense.
type hotNode struct {
	key         NodeKey       // 8 B
	chunk       scene.ChunkID // 8 B (head of static run chunk or own single chunk)
	parent      NodeID        // 4 B
	firstChild  NodeID        // 4 B
	nextSibling NodeID        // 4 B
	scope       ScopeID       // 4 B
	ownedScope  ScopeID       // 4 B (non-zero for nodeScope boundaries)
	zOrder      int32         // 4 B
	bgRGBA      uint32        // 4 B
	radius      float32       // 4 B (uniform corner radius; 0 coldPaint alloc when uniform)
	rect        [4]float32    // 16 B: x, y, w, h resolved DIPs (parent-relative during layout)
	sizeVal     [2]float32    // 8 B: width, height constraint values
	coldPaint   uint32        // 4 B (1-based index into coldPaints)
	coldLayer   uint32        // 4 B (1-based index into coldLayers)
	coldText    uint32        // 4 B (1-based index into coldTexts)
	coldLayout  uint32        // 4 B (1-based index into coldLayouts)
	layer       scene.LayerID // 2 B
	kind        nodeKind      // 1 B
	flags       uint8         // 1 B
	dirty       uint8         // 1 B
	sizeKinds   uint8         // 1 B: low 4 bits W Kind, high 4 bits H Kind
	align       uint8         // 1 B: low 4 bits Main, high 4 bits Cross
	layoutFlags uint8         // 1 B: bits 0..2 alignSelf(+1), 3..4 dir, 5 custom, 6 onLayout, 7 scroll -> 96 B
}

var _ = [1]struct{}{}[boolToInt(unsafe.Sizeof(hotNode{}) <= 96)]

func boolToInt(b bool) int {
	if b {
		return 0
	}
	return 2
}

func (n *hotNode) isAlive() bool     { return n.flags&nodeFlagAlive != 0 }
func (n *hotNode) isHidden() bool    { return n.flags&nodeFlagHidden != 0 }
func (n *hotNode) isCollapsed() bool { return n.flags&nodeFlagCollapsed != 0 }
func (n *hotNode) isFloat() bool     { return n.flags&nodeFlagFloat != 0 }

func (n *hotNode) isRelayoutBoundary() bool {
	if n.flags&nodeFlagRelayoutBound != 0 {
		return true
	}
	if n.kind == nodeScope {
		return false
	}
	wk, hk := n.sizeKind(0), n.sizeKind(1)
	return (wk == SizeFixed || wk == SizePercent) && (hk == SizeFixed || hk == SizePercent)
}

func (n *hotNode) alignSelf() (Align, bool) {
	v := n.layoutFlags & layoutFlagAlignSelfMask
	if v == 0 {
		return AlignStart, false
	}
	return Align(v - 1), true
}

func (n *hotNode) setAlignSelf(a Align) {
	if a > AlignBaseline {
		n.layoutFlags &^= layoutFlagAlignSelfMask
		return
	}
	n.layoutFlags = (n.layoutFlags &^ layoutFlagAlignSelfMask) | (uint8(a) + 1)
}

func (n *hotNode) dir() Dir { return Dir((n.layoutFlags & layoutFlagDirMask) >> layoutFlagDirShift) }

func (n *hotNode) setDir(d Dir) {
	n.layoutFlags = (n.layoutFlags &^ layoutFlagDirMask) | ((uint8(d) & 0x3) << layoutFlagDirShift)
}

const (
	sizeFlagShrink1        uint8 = 1 << 3 // packed into axis-0 unused high bit of sizeKinds
	sizeFlagHasExtraShrink uint8 = 1 << 7 // packed into axis-1 unused high bit of sizeKinds
)

func (n *hotNode) sizeKind(axis int) SizeKind {
	return SizeKind((n.sizeKinds >> (axis * 4)) & 0x7)
}

func (n *hotNode) setSizeKind(axis int, k SizeKind) {
	shift := axis * 4
	n.sizeKinds = (n.sizeKinds &^ (0x7 << shift)) | ((uint8(k) & 0x7) << shift)
}

func (n *hotNode) shrinkInline() (float32, bool) {
	if n.sizeKinds&sizeFlagShrink1 != 0 {
		return 1, true
	}
	if n.sizeKinds&sizeFlagHasExtraShrink == 0 {
		return 0, true
	}
	return 0, false
}

func (n *hotNode) sizeAt(axis int) Size {
	return Size{Kind: n.sizeKind(axis), Val: n.sizeVal[axis]}
}

func (n *hotNode) setSizeAt(axis int, sz Size) {
	n.setSizeKind(axis, sz.Kind)
	n.sizeVal[axis] = sz.Val
}

func (n *hotNode) mainAlign() Align { return Align(n.align & 0xF) }

func (n *hotNode) crossAlign() Align { return Align((n.align >> 4) & 0xF) }

func (n *hotNode) setAlign(main, cross Align) {
	n.align = (uint8(main) & 0xF) | ((uint8(cross) & 0xF) << 4)
}

const (
	memoValid uint8 = 1 << iota
	memoForceW
	memoForceH
	memoHasBaseline
	memoRTL
	memoIndepW
	memoIndepH
	memoFitW
)

type measureCacheSlot struct {
	availW   float32
	availH   float32
	outW     float32
	outH     float32
	baseline float32
	flags    uint8
	_        [3]byte
}

type coldLayout struct {
	pad        Edge
	gap        [2]float32
	posX       float32
	posY       float32
	memoX      float32
	memoY      float32
	memoAvailW float32
	memoAvailH float32
	baseline   float32
	intrMinW   float32
	intrMaxW   float32
	intrGen    uint32
	cacheGen   uint32
	extraIdx   uint32
	gridIdx    uint32
	scrollIdx  uint32
	stickyIdx  uint32
	anchorIdx  uint32
	hookIdx    uint32
	cache      [4]measureCacheSlot
	memoFlags  uint8
	cacheLen   uint8
	cacheNext  uint8
	_          byte
}

const (
	extraFlagShrink uint8 = 1 << iota
	extraFlagLogicalPad
	extraFlagInsetTop
	extraFlagInsetRight
	extraFlagInsetBottom
	extraFlagInsetLeft
)

type coldLayoutExtra struct {
	minW         Size
	minH         Size
	maxW         Size
	maxH         Size
	inset        Edge
	aspect       float32
	shrink       float32
	gridColStart uint16
	gridRowStart uint16
	gridColSpan  uint16
	gridRowSpan  uint16
	alignContent Align
	flags        uint8
	_            [2]byte
}

const (
	gridFlagAlignMain uint8 = 1 << iota
	gridFlagAlignCross
)

type coldGrid struct {
	colOff  uint32
	colLen  uint16
	colCap  uint16
	rowOff  uint32
	rowLen  uint16
	rowCap  uint16
	autoRow Track
	autoCol Track
	flow    GridAutoFlow
	flags   uint8
	_       [2]byte
}

const (
	anchorFlagNoFlip uint8 = 1 << iota
	anchorFlagNoClamp
)

type coldAnchor struct {
	targetKey   NodeKey
	node        NodeID
	offset      float32
	crossOffset float32
	margin      float32
	side        AnchorSide
	align       AnchorAlign
	flags       uint8
	_           byte
}

// coldScroll stores pointer-free (noscan) layout bounds and L1 GPU motion/layer handles
// for scrollable containers; managed *ScrollState and snap slices live in nodeHook.
type coldScroll struct {
	contentW     float32
	contentH     float32
	viewportW    float32
	viewportH    float32
	snapIntX     float32
	snapIntY     float32
	friction     float64
	bounceStiff  float64
	bounceDamp   float64
	trackX       motion.TrackID
	trackY       motion.TrackID
	contentLayer scene.LayerID
	layerBind    binding.LayerBindingID
	axes         ScrollAxes
	hitSynced    bool
	_            [2]byte
}

const (
	stickyPinTop uint8 = 1 << iota
	stickyPinBottom
	stickyPinLeft
	stickyPinRight
	stickyActive
)

// coldSticky stores pointer-free (noscan) sticky offsets and GPU L1 link handles.
type coldSticky struct {
	top       float32
	bottom    float32
	left      float32
	right     float32
	layerBind binding.LayerBindingID
	linkX     binding.LinkID
	linkY     binding.LinkID
	flags     uint8
	_         [3]byte
}

// nodeHook lives in a separate sparse slice on View so all hot/cold geometry
// slabs remain 100% pointer-free (noscan).
type nodeHook struct {
	node         NodeID
	interactIdx  uint32
	drawIdx      uint32
	rtAnchorIdx  uint32
	hasHitRegion bool
	custom       CustomLayout
	onLayout     func(bounds, visible geom.RectF)
	scrollState  *ScrollState
	snapPointsX  []float32
	snapPointsY  []float32
	lastBounds   geom.RectF
	lastVisible  geom.RectF
	firedOnce    bool
}

const (
	paintFlagSquircle uint8 = 1 << iota
	paintFlagCorners
)

type coldPaint struct {
	radii     [4]float32
	bgHandle  uint32
	bgRes     uint32
	borderIdx uint32
	shadowIdx uint32
	blurIdx   uint32
	flags     uint8
	_         [3]byte
}

type coldBorder struct {
	border        Border
	colorRes      uint32
	internedParam scene.ParamID
}

type coldShadow struct {
	shadow      Shadow
	colorRes    uint32
	shadowChunk scene.ChunkID
	clipLayer   scene.LayerID
}

type coldBlur struct {
	blur Blur
}

type coldTransform3D struct {
	m3d [16]float32
}

type coldLayerLinks struct {
	links       [6]binding.LinkID
	scalarSlots [6]uint32
	linkCount   uint8
	scalarCount uint8
	_           [2]byte
}

type coldLayer struct {
	tx, ty    Float
	sx, sy    Float
	rot, op   Float
	opacity   float32
	originX   float32
	originY   float32
	layerBind binding.LayerBindingID
	blurParam scene.ParamID
	linksIdx  uint32
	tr3dIdx   uint32
	lastSig   layerBindSig
	clip      ClipMode
	blend     scene.BlendMode
	isolate   bool
	has3D     bool
}

type layerBindSig struct {
	tx, ty, sx, sy, rot, op motion.TrackID
	hasLinks                bool
}

type coldText struct {
	str            string
	st             *State[string]
	style          text.Style
	opts           TextOpts
	color          Color
	colorRes       uint32
	block          *engine.TextBlock
	node           NodeID
	scrollAnc      NodeID
	gen            uint32
	lastMaxW       float32
	scrollRelY     float32
	winY0          float32
	winY1          float32
	lastFgParam    scene.ParamID
	lastInlineRGBA uint32
	dirty          bool
	winActive      bool
	scrollInvalid  bool
	inWindowList   bool
}

type scopeSubSlot struct {
	ptr   uintptr
	unsub func(*View, ScopeID)
	used  bool
}

type scopeSlot struct {
	alive           bool
	dirty           bool
	exitingPresence bool
	depth           uint16
	node            NodeID
	parent          ScopeID
	key             NodeKey
	fn              func(*Ctx)
	inheritedCtx    []contextEntry
	unsubs          []scopeSubSlot
	uses            []useSlot
	useIndex        map[NodeKey]int
	useCursor       int
	motions         []motionSlot
	motionIndex     map[NodeKey]int
	motionCursor    int
	presences       []presenceSlot
	presenceIndex   map[NodeKey]int
	presenceCursor  int
}

type useSlot struct {
	key     NodeKey
	val     any
	used    bool
	dispose func()
}

type motionSlot struct {
	key    NodeKey
	kind   motion.TrackKind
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
}

type sharedScalarSlot struct {
	alive  bool
	gen    uint32
	refs   uint32
	state  *State[float32]
	scalar binding.ScalarID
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
	var nk NodeKey
	if key != nil {
		nk = c.KeyID(key)
	} else if c.hasNextKey {
		nk = c.consumeNextKey()
	}
	scopeWithNodeKey(c, nk, fn)
}

func scopeWithNodeKey(c *Ctx, nk NodeKey, fn func(*Ctx)) {
	if fn == nil {
		return
	}
	if c == nil || c.v == nil {
		fn(c)
		return
	}
	// Never leak a staged c.Key(...) from an enclosing scope into nested fn builds.
	c.hasNextKey = false
	v := c.v
	parentNode := c.curParent
	id := v.reconcileChild(parentNode, nk, nodeScope)
	n := &v.nodes[id]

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
	matchIdx := -1
	if cur := ss.useCursor; cur < len(ss.uses) && ss.uses[cur].key == nk {
		matchIdx = cur
		ss.useCursor = cur + 1
	} else if ss.useIndex != nil {
		if idx, ok := ss.useIndex[nk]; ok && idx < len(ss.uses) && ss.uses[idx].key == nk {
			matchIdx = idx
			ss.useCursor = idx + 1
		}
	} else {
		for i := range ss.uses {
			if ss.uses[i].key == nk {
				matchIdx = i
				ss.useCursor = i + 1
				break
			}
		}
	}
	if matchIdx >= 0 {
		u := &ss.uses[matchIdx]
		u.used = true
		if typed, ok := u.val.(T); ok {
			return typed
		}
		if u.dispose != nil {
			u.dispose()
		}
		var val T
		if init != nil {
			val = init()
		}
		u.val = val
		u.dispose = extractDisposer(val)
		return val
	}
	var val T
	if init != nil {
		val = init()
	}
	newIdx := len(ss.uses)
	ss.uses = append(ss.uses, useSlot{
		key:     nk,
		val:     val,
		used:    true,
		dispose: extractDisposer(val),
	})
	ss.useCursor = newIdx + 1
	if ss.useIndex != nil {
		ss.useIndex[nk] = newIdx
	} else if len(ss.uses) > 8 {
		ss.useIndex = make(map[NodeKey]int, len(ss.uses))
		for i := range ss.uses {
			ss.useIndex[ss.uses[i].key] = i
		}
	}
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

func (v *View) markNodeDirty(id NodeID, bits uint8) {
	if id == 0 || int(id) >= len(v.nodes) || !v.nodes[id].isAlive() {
		return
	}
	v.nodes[id].dirty |= bits
	stopLayout := v.nodes[id].isRelayoutBoundary() && bits&nodeDirtyBuild == 0
	var prop uint8
	if bits&nodeDirtyLayout != 0 {
		if stopLayout {
			if v.nodes[id].dirty&nodeDirtyBoundary == 0 {
				v.nodes[id].dirty |= nodeDirtyBoundary
				v.dirtyBoundaries = append(v.dirtyBoundaries, id)
			}
		} else {
			prop |= nodeDirtySubtreeLayout
		}
	}
	if bits&nodeDirtyCommit != 0 {
		prop |= nodeDirtySubtreeCommit
	}
	if prop == 0 {
		return
	}
	for p := v.nodes[id].parent; p != 0 && int(p) < len(v.nodes); p = v.nodes[p].parent {
		pn := &v.nodes[p]
		if !pn.isAlive() || pn.dirty&prop == prop {
			break
		}
		pn.dirty |= prop
		if prop&nodeDirtySubtreeLayout != 0 && pn.isRelayoutBoundary() {
			if pn.dirty&nodeDirtyBoundary == 0 {
				pn.dirty |= nodeDirtyBoundary
				v.dirtyBoundaries = append(v.dirtyBoundaries, p)
			}
			prop &^= nodeDirtySubtreeLayout
			if prop == 0 {
				break
			}
		}
	}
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
		key:   key,
		scope: scope,
		kind:  kind,
		flags: nodeFlagAlive,
		dirty: nodeDirtyBuild | nodeDirtyLayout | nodeDirtyCommit,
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
	return &v.coldPaints[idx]
}

func (v *View) allocColdBorder(cp *coldPaint) *coldBorder {
	if cp.borderIdx != 0 {
		return &v.coldBorders[cp.borderIdx]
	}
	var idx uint32
	if c := len(v.freeBorders); c > 0 {
		idx = v.freeBorders[c-1]
		v.freeBorders = v.freeBorders[:c-1]
	} else {
		idx = uint32(len(v.coldBorders))
		v.coldBorders = append(v.coldBorders, coldBorder{})
	}
	v.coldBorders[idx] = coldBorder{}
	cp.borderIdx = idx
	return &v.coldBorders[idx]
}

func (v *View) freeColdBorder(cp *coldPaint) {
	if cp.borderIdx == 0 {
		return
	}
	idx := cp.borderIdx
	cb := &v.coldBorders[idx]
	v.freeColorBind(&cb.colorRes)
	if cb.internedParam != 0 && v.surf != nil && v.surf.Scene() != nil {
		v.surf.Scene().Params().ReleaseColor(cb.internedParam)
	}
	*cb = coldBorder{}
	v.freeBorders = append(v.freeBorders, idx)
	cp.borderIdx = 0
}

func (v *View) allocColdShadow(cp *coldPaint) *coldShadow {
	if cp.shadowIdx != 0 {
		return &v.coldShadows[cp.shadowIdx]
	}
	var idx uint32
	if c := len(v.freeShadows); c > 0 {
		idx = v.freeShadows[c-1]
		v.freeShadows = v.freeShadows[:c-1]
	} else {
		idx = uint32(len(v.coldShadows))
		v.coldShadows = append(v.coldShadows, coldShadow{})
	}
	v.coldShadows[idx] = coldShadow{}
	cp.shadowIdx = idx
	return &v.coldShadows[idx]
}

func (v *View) freeColdShadow(cp *coldPaint) {
	if cp.shadowIdx == 0 {
		return
	}
	idx := cp.shadowIdx
	cs := &v.coldShadows[idx]
	v.freeColorBind(&cs.colorRes)
	if cs.shadowChunk != 0 && v.surf != nil && v.surf.Scene() != nil {
		v.surf.Scene().FreeChunk(cs.shadowChunk)
	}
	if cs.clipLayer != 0 && v.surf != nil && v.surf.Scene() != nil {
		v.surf.Scene().Layers().Free(cs.clipLayer)
	}
	*cs = coldShadow{}
	v.freeShadows = append(v.freeShadows, idx)
	cp.shadowIdx = 0
}

func (v *View) allocColdBlur(cp *coldPaint) *coldBlur {
	if cp.blurIdx != 0 {
		return &v.coldBlurs[cp.blurIdx]
	}
	var idx uint32
	if c := len(v.freeBlurs); c > 0 {
		idx = v.freeBlurs[c-1]
		v.freeBlurs = v.freeBlurs[:c-1]
	} else {
		idx = uint32(len(v.coldBlurs))
		v.coldBlurs = append(v.coldBlurs, coldBlur{})
	}
	v.coldBlurs[idx] = coldBlur{}
	cp.blurIdx = idx
	return &v.coldBlurs[idx]
}

func (v *View) freeColdBlur(cp *coldPaint) {
	if cp.blurIdx == 0 {
		return
	}
	idx := cp.blurIdx
	v.coldBlurs[idx] = coldBlur{}
	v.freeBlurs = append(v.freeBlurs, idx)
	cp.blurIdx = 0
}

func (v *View) allocColdTransform3D(cl *coldLayer) *coldTransform3D {
	if cl.tr3dIdx != 0 {
		return &v.coldTransforms3D[cl.tr3dIdx]
	}
	var idx uint32
	if c := len(v.freeTransforms3D); c > 0 {
		idx = v.freeTransforms3D[c-1]
		v.freeTransforms3D = v.freeTransforms3D[:c-1]
	} else {
		idx = uint32(len(v.coldTransforms3D))
		v.coldTransforms3D = append(v.coldTransforms3D, coldTransform3D{})
	}
	v.coldTransforms3D[idx] = coldTransform3D{}
	cl.tr3dIdx = idx
	return &v.coldTransforms3D[idx]
}

func (v *View) allocColdLayerLinks(cl *coldLayer) *coldLayerLinks {
	if cl.linksIdx != 0 {
		return &v.coldLayerLinks[cl.linksIdx]
	}
	var idx uint32
	if c := len(v.freeLayerLinks); c > 0 {
		idx = v.freeLayerLinks[c-1]
		v.freeLayerLinks = v.freeLayerLinks[:c-1]
	} else {
		idx = uint32(len(v.coldLayerLinks))
		v.coldLayerLinks = append(v.coldLayerLinks, coldLayerLinks{})
	}
	v.coldLayerLinks[idx] = coldLayerLinks{}
	cl.linksIdx = idx
	return &v.coldLayerLinks[idx]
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
	v.coldLayers[idx] = coldLayer{sx: Const(1), sy: Const(1), op: Const(1), opacity: 1}
	n.coldLayer = idx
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
	return &v.coldLayouts[idx]
}

func (v *View) allocColdLayoutExtra(cl *coldLayout) *coldLayoutExtra {
	if cl.extraIdx != 0 {
		return &v.coldLayoutExtras[cl.extraIdx]
	}
	var idx uint32
	if c := len(v.freeLayoutExtras); c > 0 {
		idx = v.freeLayoutExtras[c-1]
		v.freeLayoutExtras = v.freeLayoutExtras[:c-1]
	} else {
		idx = uint32(len(v.coldLayoutExtras))
		v.coldLayoutExtras = append(v.coldLayoutExtras, coldLayoutExtra{})
	}
	v.coldLayoutExtras[idx] = coldLayoutExtra{}
	cl.extraIdx = idx
	return &v.coldLayoutExtras[idx]
}

func (v *View) freeColdLayoutExtra(cl *coldLayout) {
	if cl.extraIdx == 0 {
		return
	}
	idx := cl.extraIdx
	v.coldLayoutExtras[idx] = coldLayoutExtra{}
	v.freeLayoutExtras = append(v.freeLayoutExtras, idx)
	cl.extraIdx = 0
}

func (v *View) allocColdGrid(cl *coldLayout) *coldGrid {
	if cl.gridIdx != 0 {
		return &v.coldGrids[cl.gridIdx]
	}
	var idx uint32
	if c := len(v.freeGrids); c > 0 {
		idx = v.freeGrids[c-1]
		v.freeGrids = v.freeGrids[:c-1]
	} else {
		idx = uint32(len(v.coldGrids))
		v.coldGrids = append(v.coldGrids, coldGrid{})
	}
	v.coldGrids[idx] = coldGrid{}
	v.liveGrids++
	cl.gridIdx = idx
	return &v.coldGrids[idx]
}

func (v *View) setGridTracks(off *uint32, curLen, curCap *uint16, tracks []Track) bool {
	if len(tracks) == 0 {
		changed := *curLen != 0
		*curLen = 0
		return changed
	}
	if len(tracks) <= int(*curCap) {
		dst := v.gridTracks[*off : *off+uint32(len(tracks))]
		changed := int(*curLen) != len(tracks)
		if !changed {
			for i := range tracks {
				if dst[i] != tracks[i] {
					changed = true
					break
				}
			}
		}
		copy(dst, tracks)
		*curLen = uint16(len(tracks))
		return changed
	}
	*off = uint32(len(v.gridTracks))
	v.gridTracks = append(v.gridTracks, tracks...)
	*curLen = uint16(len(tracks))
	*curCap = uint16(len(tracks))
	return true
}

func (v *View) freeColdGrid(cl *coldLayout) {
	if cl.gridIdx == 0 {
		return
	}
	idx := cl.gridIdx
	v.coldGrids[idx] = coldGrid{}
	v.freeGrids = append(v.freeGrids, idx)
	cl.gridIdx = 0
	if v.liveGrids > 0 {
		v.liveGrids--
		if v.liveGrids == 0 {
			v.gridTracks = v.gridTracks[:0]
		}
	}
}

func (v *View) allocColdAnchor(cl *coldLayout) *coldAnchor {
	if cl.anchorIdx != 0 {
		return &v.coldAnchors[cl.anchorIdx]
	}
	var idx uint32
	if c := len(v.freeAnchors); c > 0 {
		idx = v.freeAnchors[c-1]
		v.freeAnchors = v.freeAnchors[:c-1]
	} else {
		idx = uint32(len(v.coldAnchors))
		v.coldAnchors = append(v.coldAnchors, coldAnchor{})
	}
	v.coldAnchors[idx] = coldAnchor{}
	v.liveAnchors++
	cl.anchorIdx = idx
	return &v.coldAnchors[idx]
}

func (v *View) freeColdAnchor(cl *coldLayout) {
	if cl.anchorIdx == 0 {
		return
	}
	idx := cl.anchorIdx
	v.coldAnchors[idx] = coldAnchor{}
	v.freeAnchors = append(v.freeAnchors, idx)
	cl.anchorIdx = 0
	if v.liveAnchors > 0 {
		v.liveAnchors--
	}
}

func (v *View) allocNodeHook(id NodeID, cl *coldLayout) *nodeHook {
	if cl.hookIdx != 0 {
		hk := &v.nodeHooks[cl.hookIdx]
		hk.node = id
		return hk
	}
	var idx uint32
	if c := len(v.freeHooks); c > 0 {
		idx = v.freeHooks[c-1]
		v.freeHooks = v.freeHooks[:c-1]
	} else {
		idx = uint32(len(v.nodeHooks))
		v.nodeHooks = append(v.nodeHooks, nodeHook{})
	}
	v.nodeHooks[idx] = nodeHook{node: id}
	cl.hookIdx = idx
	return &v.nodeHooks[idx]
}

func (v *View) freeNodeHook(cl *coldLayout) {
	if cl.hookIdx == 0 {
		return
	}
	idx := cl.hookIdx
	hk := &v.nodeHooks[idx]
	if hk.onLayout != nil {
		removeNodeIDFromSlice(&v.onLayoutNodes, hk.node)
	}
	if hk.hasHitRegion {
		v.removeNodeHitRegion(hk.node)
	}
	if hk.interactIdx != 0 {
		v.freeNodeInteract(hk)
	}
	if hk.drawIdx != 0 {
		v.freeNodeDraw(hk)
	}
	if hk.rtAnchorIdx != 0 {
		v.freeNodeAnchor(hk)
	}
	*hk = nodeHook{}
	v.freeHooks = append(v.freeHooks, idx)
	cl.hookIdx = 0
}

type buildFrame struct {
	parent       NodeID
	oldStart     int
	oldCursor    int
	oldEnd       int
	newLast      NodeID
	ordinal      uint32
	listChanged  bool
	reordered    bool
	oldKeyCache  map[NodeKey]int
}

func (v *View) pushParent(c *Ctx, parent NodeID) {
	oldStart := len(c.oldSibScratch)
	for cur := v.nodes[parent].firstChild; cur != 0; {
		nxt := v.nodes[cur].nextSibling
		v.nodes[cur].nextSibling = 0
		c.oldSibScratch = append(c.oldSibScratch, cur)
		cur = nxt
	}
	v.nodes[parent].firstChild = 0
	c.buildFrames = append(c.buildFrames, buildFrame{
		parent:    parent,
		oldStart:  oldStart,
		oldCursor: oldStart,
		oldEnd:    len(c.oldSibScratch),
	})
	c.curParent = parent
}

func (v *View) popParent(c *Ctx) {
	nFrames := len(c.buildFrames)
	if nFrames == 0 {
		return
	}
	fr := &c.buildFrames[nFrames-1]
	if hint := int(fr.ordinal) + nFrames*4; hint > v.layoutScratchHint {
		v.layoutScratchHint = hint
	}
	removed := false
	for i := fr.oldStart; i < fr.oldEnd; i++ {
		if id := c.oldSibScratch[i]; id != 0 {
			removed = true
			v.freeSubtree(id)
		}
	}
	if fr.reordered && v.hasHitSubtree(fr.parent) {
		v.hitOrderDirty = true
	}
	if removed || fr.listChanged {
		v.markNodeDirty(fr.parent, nodeDirtyLayout|nodeDirtyCommit)
	}
	if fr.oldEnd > fr.oldStart {
		clear(c.oldSibScratch[fr.oldStart:fr.oldEnd])
	}
	c.oldSibScratch = c.oldSibScratch[:fr.oldStart]
	clear(c.buildFrames[nFrames-1 : nFrames])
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
	c := &v.ctx
	fr := &c.buildFrames[len(c.buildFrames)-1]
	explicit := key != 0
	if !explicit {
		fr.ordinal++
		key = deriveNodeKey(c.curScope, nil, fr.ordinal)
	}

	for fr.oldCursor < fr.oldEnd && c.oldSibScratch[fr.oldCursor] == 0 {
		fr.oldCursor++
	}

	var reused NodeID
	if fr.oldCursor < fr.oldEnd {
		cur := c.oldSibScratch[fr.oldCursor]
		curExplicit := v.nodes[cur].flags&nodeFlagExplicitKey != 0
		if v.nodes[cur].key == key && v.nodes[cur].kind == kind && curExplicit == explicit {
			reused = cur
			c.oldSibScratch[fr.oldCursor] = 0
			fr.oldCursor++
			if explicit && fr.oldKeyCache != nil {
				delete(fr.oldKeyCache, key)
			}
		} else if explicit {
			reused = v.findAndRemoveOldChild(c, fr, key, kind)
			fr.listChanged = true
			if reused != 0 {
				fr.reordered = true
			}
		}
	}

	var id NodeID
	if reused != 0 {
		id = reused
		n := &v.nodes[id]
		n.nextSibling = 0
		n.scope = c.curScope
		if explicit && v.keyToNode[key] != id {
			if v.keyToNode == nil {
				v.keyToNode = make(map[NodeKey]NodeID, 8)
			}
			v.keyToNode[key] = id
		}
		if kind != nodeScope {
			n.dirty |= nodeDirtyBuild | nodeDirtyCommit
		}
	} else {
		id = v.allocNode(c.curScope, key, kind)
		v.nodes[id].parent = parent
		if explicit {
			v.nodes[id].flags |= nodeFlagExplicitKey
			if v.keyToNode == nil {
				v.keyToNode = make(map[NodeKey]NodeID, 8)
			}
			v.keyToNode[key] = id
		}
		fr.listChanged = true
	}

	pNode := &v.nodes[parent]
	if fr.newLast == 0 {
		pNode.firstChild = id
	} else {
		v.nodes[fr.newLast].nextSibling = id
	}
	fr.newLast = id
	return id
}

func (v *View) findAndRemoveOldChild(c *Ctx, fr *buildFrame, key NodeKey, kind nodeKind) NodeID {
	if fr.oldCursor >= fr.oldEnd {
		return 0
	}
	matchIdx := -1
	scanLimit := min(fr.oldCursor+4, fr.oldEnd)
	for i := fr.oldCursor; i < scanLimit; i++ {
		if id := c.oldSibScratch[i]; id != 0 && v.nodes[id].key == key {
			matchIdx = i
			break
		}
	}
	if matchIdx < 0 && fr.oldKeyCache == nil && fr.oldEnd-fr.oldCursor > 4 {
		m := make(map[NodeKey]int, fr.oldEnd-fr.oldCursor)
		for i := fr.oldCursor; i < fr.oldEnd; i++ {
			if id := c.oldSibScratch[i]; id != 0 {
				if _, exists := m[v.nodes[id].key]; !exists {
					m[v.nodes[id].key] = i
				}
			}
		}
		fr.oldKeyCache = m
	}
	if matchIdx < 0 && fr.oldKeyCache != nil {
		if idx, ok := fr.oldKeyCache[key]; ok {
			matchIdx = idx
		}
	}
	if matchIdx < 0 {
		return 0
	}
	cand := c.oldSibScratch[matchIdx]
	c.oldSibScratch[matchIdx] = 0
	if fr.oldKeyCache != nil {
		delete(fr.oldKeyCache, key)
	}
	if cand == 0 || !v.nodes[cand].isAlive() || v.nodes[cand].kind != kind {
		if cand != 0 {
			v.freeSubtree(cand)
		}
		return 0
	}
	return cand
}

func (v *View) freeSubtree(id NodeID) {
	if id == 0 || int(id) >= len(v.nodes) || !v.nodes[id].isAlive() {
		return
	}
	for ch := v.nodes[id].firstChild; ch != 0; {
		nxt := v.nodes[ch].nextSibling
		v.freeSubtree(ch)
		ch = nxt
	}
	n := &v.nodes[id]

	if n.ownedScope != 0 {
		v.freeScope(n.ownedScope)
		n.ownedScope = 0
	}
	if n.chunk != 0 && v.surf != nil && v.surf.Scene() != nil {
		v.surf.Scene().FreeChunk(n.chunk)
		n.chunk = 0
	}
	if v.chunkMemos != nil {
		delete(v.chunkMemos, id)
	}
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
		cl := &v.coldLayouts[n.coldLayout]
		if cl.scrollIdx != 0 && v.coldScrolls[cl.scrollIdx].hitSynced {
			v.removeNodeHitRegion(id)
			v.coldScrolls[cl.scrollIdx].hitSynced = false
		}
		v.freeColdLayoutExtra(cl)
		v.freeColdGrid(cl)
		v.freeColdAnchor(cl)
		v.freeColdScroll(cl)
		v.freeColdSticky(cl)
		v.freeNodeHook(cl)
		*cl = coldLayout{}
		v.freeLayouts = append(v.freeLayouts, n.coldLayout)
		n.coldLayout = 0
	}
	if n.flags&nodeFlagExplicitKey != 0 && v.keyToNode != nil {
		if v.keyToNode[n.key] == id {
			delete(v.keyToNode, n.key)
		}
	}
	if n.layer != 0 && v.surf != nil && v.surf.Scene() != nil {
		v.surf.Scene().Layers().Free(n.layer)
		n.layer = 0
	}

	v.clearHitSubtreeBit(id)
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
	if ss.exitingPresence && v.exitingPresenceCount > 0 {
		v.exitingPresenceCount--
	}
	if v.surf != nil && v.surf.Motion() != nil {
		mot := v.surf.Motion()
		for i := range ss.motions {
			if ss.motions[i].track.IsValid() {
				mot.Release(ss.motions[i].track)
			}
		}
		for i := range ss.presences {
			if ss.presences[i].track.IsValid() {
				mot.Release(ss.presences[i].track)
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
	if res.baseTokSlot != 0 {
		v.releaseStateColorSlot(res.baseTokSlot)
	}
	if res.mixTokSlot != 0 {
		v.releaseStateColorSlot(res.mixTokSlot)
	}
	if res.scSlot != 0 {
		v.releaseStateScalarSlot(res.scSlot)
	} else if tbl != nil && res.scalar != 0 {
		tbl.FreeScalar(nil, res.scalar)
	}
	if res.opSlot != 0 {
		v.releaseStateScalarSlot(res.opSlot)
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
	v.freeColdBorder(cp)
	v.freeColdShadow(cp)
	v.freeColdBlur(cp)
	*cp = coldPaint{}
	v.freePaints = append(v.freePaints, idx)
	n.coldPaint = 0
}

func (v *View) freeColdLayer(n *hotNode) {
	idx := n.coldLayer
	cl := &v.coldLayers[idx]
	v.freeColdLayerBindingsOnly(cl)
	if cl.tr3dIdx != 0 {
		v.coldTransforms3D[cl.tr3dIdx] = coldTransform3D{}
		v.freeTransforms3D = append(v.freeTransforms3D, cl.tr3dIdx)
		cl.tr3dIdx = 0
	}
	if v.surf != nil && cl.blurParam != 0 {
		if sc := v.surf.Scene(); sc != nil {
			sc.Params().Free(cl.blurParam)
		}
	}
	*cl = coldLayer{}
	v.freeLayers = append(v.freeLayers, idx)
	n.coldLayer = 0
}

func (v *View) freeColdText(nodeID NodeID, n *hotNode) {
	idx := n.coldText
	ct := &v.coldTexts[idx]
	if ct.inWindowList {
		v.removeWindowedText(idx)
	}
	if ct.st != nil {
		ct.st.detachLeaf(v, packSlotGen(idx, ct.gen))
	}
	if ct.block != nil {
		ct.block.Free()
	}
	v.freeColorBind(&ct.colorRes)
	gen := ct.gen
	*ct = coldText{gen: gen}
	v.freeTexts = append(v.freeTexts, idx)
	n.coldText = 0
	_ = nodeID
}

func (v *View) resetNodePaintOnReuse(id NodeID) {
	n := &v.nodes[id]
	n.bgRGBA = 0
	n.radius = 0
	n.flags &^= nodeFlagHasBg | nodeFlagExplicitPos | nodeFlagHidden | nodeFlagCollapsed | nodeFlagFloat | nodeFlagRelayoutBound
	n.sizeKinds = 0
	n.sizeVal = [2]float32{}
	n.align = 0
	n.layoutFlags = 0
	n.zOrder = 0
	if n.coldPaint != 0 {
		cp := &v.coldPaints[n.coldPaint]
		cp.bgHandle = 0
		cp.radii = [4]float32{}
		cp.flags = 0
		if cp.borderIdx != 0 {
			cb := &v.coldBorders[cp.borderIdx]
			cb.border = Border{}
		}
		if cp.shadowIdx != 0 {
			cs := &v.coldShadows[cp.shadowIdx]
			cs.shadow = Shadow{}
		}
		if cp.blurIdx != 0 {
			v.coldBlurs[cp.blurIdx] = coldBlur{}
		}
	}
	if n.coldLayer != 0 {
		cl := &v.coldLayers[n.coldLayer]
		cl.clip = ClipNone
		cl.blend = scene.BlendNormal
		cl.isolate = false
		cl.opacity = 1
		cl.tx, cl.ty = Float{}, Float{}
		cl.sx, cl.sy = Const(1), Const(1)
		cl.rot = Float{}
		cl.op = Const(1)
		cl.originX = 0
		cl.originY = 0
		cl.has3D = false
		if cl.tr3dIdx != 0 {
			v.coldTransforms3D[cl.tr3dIdx] = coldTransform3D{}
		}
	}
	if n.coldLayout != 0 {
		cl := &v.coldLayouts[n.coldLayout]
		cl.pad = Edge{}
		cl.gap = [2]float32{}
		cl.posX = 0
		cl.posY = 0
		cl.baseline = 0
		cl.intrGen = 0
		cl.cacheGen = 0
		cl.cacheLen = 0
		cl.cacheNext = 0
		if cl.extraIdx != 0 {
			v.coldLayoutExtras[cl.extraIdx] = coldLayoutExtra{}
		}
		if cl.gridIdx != 0 {
			g := &v.coldGrids[cl.gridIdx]
			g.colLen = 0
			g.rowLen = 0
			g.autoRow = Track{}
			g.autoCol = Track{}
			g.flow = 0
			g.flags = 0
		}
		if cl.anchorIdx != 0 {
			v.freeColdAnchor(cl)
		}
		if cl.stickyIdx != 0 {
			v.coldStickies[cl.stickyIdx].flags &^= stickyActive
		}
		if cl.hookIdx != 0 {
			hk := &v.nodeHooks[cl.hookIdx]
			hk.custom = nil
			if hk.onLayout != nil {
				hk.onLayout = nil
				removeNodeIDFromSlice(&v.onLayoutNodes, hk.node)
			}
			if hk.interactIdx != 0 {
				v.resetNodeInteractOnReuse(hk)
			}
			if hk.drawIdx != 0 {
				nd := &v.drawNodes[hk.drawIdx]
				nd.drawFn = nil
				nd.overFn = nil
				nd.dirty = true
			}
			if hk.rtAnchorIdx != 0 {
				sa := &v.rtAnchors[hk.rtAnchorIdx]
				sa.fn = nil
				sa.dirty = true
			}
		}
	}
	if n.coldText != 0 {
		ct := &v.coldTexts[n.coldText]
		if ct.color != (Color{}) || ct.opts != (TextOpts{}) {
			ct.color = Color{}
			ct.opts = TextOpts{}
			ct.dirty = true
			n.dirty |= nodeDirtyLayout | nodeDirtyCommit
		}
	}
}

func (v *View) ArenaStats() ArenaStats {
	hotB := len(v.nodes) * int(unsafe.Sizeof(hotNode{}))
	coldB := len(v.coldLayouts)*int(unsafe.Sizeof(coldLayout{})) +
		len(v.coldLayoutExtras)*int(unsafe.Sizeof(coldLayoutExtra{})) +
		len(v.coldGrids)*int(unsafe.Sizeof(coldGrid{})) +
		len(v.gridTracks)*int(unsafe.Sizeof(Track{})) +
		len(v.coldAnchors)*int(unsafe.Sizeof(coldAnchor{})) +
		len(v.coldScrolls)*int(unsafe.Sizeof(coldScroll{})) +
		len(v.coldStickies)*int(unsafe.Sizeof(coldSticky{})) +
		len(v.coldPaints)*int(unsafe.Sizeof(coldPaint{})) +
		len(v.coldBorders)*int(unsafe.Sizeof(coldBorder{})) +
		len(v.coldShadows)*int(unsafe.Sizeof(coldShadow{})) +
		len(v.coldBlurs)*int(unsafe.Sizeof(coldBlur{})) +
		len(v.coldLayers)*int(unsafe.Sizeof(coldLayer{})) +
		len(v.coldLayerLinks)*int(unsafe.Sizeof(coldLayerLinks{})) +
		len(v.coldTransforms3D)*int(unsafe.Sizeof(coldTransform3D{})) +
		len(v.coldTexts)*int(unsafe.Sizeof(coldText{})) +
		len(v.colorBinds)*int(unsafe.Sizeof(colorBindingRes{})) +
		len(v.nodeHooks)*int(unsafe.Sizeof(nodeHook{})) +
		len(v.drawNodes)*int(unsafe.Sizeof(nodeDraw{})) +
		len(v.rtAnchors)*int(unsafe.Sizeof(nodeSurfaceAnchor{})) +
		len(v.interacts)*int(unsafe.Sizeof(nodeInteract{})) +
		len(v.accessNodes)*int(unsafe.Sizeof(nodeAccess{})) +
		len(v.dragSources)*int(unsafe.Sizeof(DragSource{})) +
		len(v.dropTargets)*int(unsafe.Sizeof(DropTarget{})) +
		len(v.portalConfigs)*int(unsafe.Sizeof(PortalOpts{})) +
		len(v.textInputs)*int(unsafe.Sizeof(TextInputOpts{})) +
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
