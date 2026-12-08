package ui

import (
	"time"
	"unsafe"

	"github.com/ekesti/etch/gfx/geom"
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
	nodeDirtySubtreeLayout
	nodeDirtySubtreeCommit
	nodeDirtyBoundary
	nodeDirtyPendingChildren
)

const (
	layoutFlagAlignSelfMask uint8 = 0x07
	layoutFlagDirShift            = 3
	layoutFlagDirMask       uint8 = 0x18
	layoutFlagCustom        uint8 = 1 << 5
	layoutFlagOnLayout      uint8 = 1 << 6
	layoutFlagScroll        uint8 = 1 << 7
)

// TODO(lavender-wave4): replace Classic arena node fields with Lavender ~5 contiguous tables.
	key         NodeKey       // 8 B
	parent      NodeID        // 4 B
	firstChild  NodeID        // 4 B
	nextSibling NodeID        // 4 B
	scope       ScopeID       // 4 B
	ownedScope  ScopeID       // 4 B (non-zero for nodeScope boundaries)
	zOrder      int32         // 4 B
	bgRGBA      uint32        // 4 B
	rect        [4]float32    // 16 B: x, y, w, h resolved DIPs (parent-relative during layout)
	sizeVal     [2]float32    // 8 B: width, height constraint values
	kind        nodeKind      // 1 B
	flags       uint8         // 1 B
	dirty       uint8         // 1 B
	sizeKinds   uint8         // 1 B: low 4 bits W Kind, high 4 bits H Kind
	align       uint8         // 1 B: low 4 bits Main, high 4 bits Cross
	layoutFlags uint8         // 1 B: bits 0..2 alignSelf(+1), 3..4 dir, 5 custom, 6 onLayout, 7 scroll -> 96 B
}


func boolToInt(b bool) int {
	if b {
		return 0
	}
	return 2
}


	if n.flags&nodeFlagRelayoutBound != 0 {
		return true
	}
	if n.kind == nodeScope {
		return false
	}
	wk, hk := n.sizeKind(0), n.sizeKind(1)
	return (wk == SizeFixed || wk == SizePercent) && (hk == SizeFixed || hk == SizePercent)
}

	v := n.layoutFlags & layoutFlagAlignSelfMask
	if v == 0 {
		return AlignStart, false
	}
	return Align(v - 1), true
}

	if a > AlignBaseline {
		n.layoutFlags &^= layoutFlagAlignSelfMask
		return
	}
	n.layoutFlags = (n.layoutFlags &^ layoutFlagAlignSelfMask) | (uint8(a) + 1)
}


	n.layoutFlags = (n.layoutFlags &^ layoutFlagDirMask) | ((uint8(d) & 0x3) << layoutFlagDirShift)
}

const (
	sizeFlagShrink1         uint8 = 1 << 3 // packed into axis-0 unused high bit of sizeKinds
	sizeFlagHasExtraShrink  uint8 = 1 << 7 // packed into axis-1 unused high bit of sizeKinds
	sizeFlagShrinkExplicit0 uint8 = sizeFlagShrink1 | sizeFlagHasExtraShrink
)

	return SizeKind((n.sizeKinds >> (axis * 4)) & 0x7)
}

	shift := axis * 4
	n.sizeKinds = (n.sizeKinds &^ (0x7 << shift)) | ((uint8(k) & 0x7) << shift)
}

	bits := n.sizeKinds & sizeFlagShrinkExplicit0
	switch bits {
	case 0, sizeFlagShrinkExplicit0:
		return 0, true
	case sizeFlagShrink1:
		return 1, true
	default:
		return 0, false
	}
}

	return Size{Kind: n.sizeKind(axis), Val: n.sizeVal[axis]}
}

	n.setSizeKind(axis, sz.Kind)
	n.sizeVal[axis] = sz.Val
}



	n.align = (n.align & alignFlagTextTruncate) | (uint8(main) & 0x7) | ((uint8(cross) & 0x7) << 4)
}

const alignFlagTextTruncate uint8 = 1 << 7

	return n.align&alignFlagTextTruncate != 0
}

	if on {
		n.align |= alignFlagTextTruncate
	} else {
		n.align &^= alignFlagTextTruncate
	}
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


type scopeSubSlot struct {
	ptr   uintptr
	unsub func(*View, ScopeID)
	used  bool
}

type scopeSlot struct {
	alive           bool
	dirty           bool
	unmounting      bool
	readsViewport   bool
	readsScale      bool
	depth           uint16
	node            NodeID
	parent          ScopeID
	key             NodeKey
	fn              func(*Ctx)
	forRun          func(*Ctx, any)
	forBox          any
	forBoxFree      []any
	inheritedCtx    []contextEntry
	ctxReads        []uint32
	ctxSubtreeReads []uint32
	unsubs          []scopeSubSlot
	uses            []useSlot
	useIndex        map[NodeKey]int
	useCursor       int
	motions         []motionSlot
	motionIndex     map[NodeKey]int
	motionCursor    int
}

func (ss *scopeSlot) hasBuilder() bool {
	return ss.fn != nil || ss.forRun != nil
}

func (ss *scopeSlot) callBuilder(c *Ctx) {
	if ss.forRun != nil {
		ss.forRun(c, ss.forBox)
		return
	}
	if ss.fn != nil {
		ss.fn(c)
	}
}

type useSlot struct {
	key     NodeKey
	val     any
	used    bool
	dispose func()
}

type motionSlot struct {
	key           NodeKey
	kind          motion.TrackKind
	track         motion.TrackID
	target        float32
	curVal        float32
	used          bool
	drivesScope   bool
	snapped       bool
	tweenActive   bool
	tweenReverse  bool
	tweenCurve    motion.CurveKind
	tweenCadence  motion.Cadence
	tweenFrom     float32
	tweenMaxFPS   float32
	tweenRepeat   int32
	tweenDuration time.Duration
	tweenDelay    time.Duration
	tweenBezier   [4]float32
	tweenResetKey uint64
}


// DevArenaStats reports live node/scope/cold-slab occupancy and average bytes per node.
type DevArenaStats struct {
	LiveNodes     int
	LiveScopes    int
	HotBytes      int
	ColdBytes     int
	TotalBytes    int
	BytesPerNode  float64
	HotNodeSizeOf int
}
