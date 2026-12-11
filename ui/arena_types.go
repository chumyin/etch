package ui

import (
	"time"

	"github.com/ekesti/etch/gfx/geom"
	"github.com/ekesti/etch/gfx/scene"
	"github.com/ekesti/etch/gfx/text"
	"github.com/ekesti/etch/rt"
	"github.com/ekesti/etch/sys/input"
)

// NodeID identifies a retained slot inside View's dense 5-table arena (0 is invalid).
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
	nodeFlagAlive uint32 = 1 << iota
	nodeFlagExplicitPos
	nodeFlagHasBg
	nodeFlagHidden
	nodeFlagExplicitKey
	nodeFlagCollapsed
	nodeFlagFloat
	nodeFlagRelayoutBound
	nodeFlagPortal
	nodeFlagAnchor
	nodeFlagFocusTrap
	nodeFlagDisabled
	nodeFlagTextInput
	nodeFlagAccess
	nodeFlagInteractive
	nodeFlagViewport
	nodeFlagReusedBuild
	nodeFlagEmitted
	nodeFlagDeferredLayout
	nodeFlagSubtreeDeferred
	nodeFlagDirtySeg
	nodeFlagExiting

	// nodeFlagsPersistent lists node header flags owned by node lifetime, layout deferral,
	// or emit scheduling rather than declarative builder calls. Every other flag resets on reuse.
	nodeFlagsPersistent = nodeFlagAlive | nodeFlagExplicitKey | nodeFlagReusedBuild |
		nodeFlagEmitted | nodeFlagDeferredLayout | nodeFlagSubtreeDeferred | nodeFlagDirtySeg
)

const (
	nodeDirtyBuild uint8 = 1 << iota
	nodeDirtyLayout
	nodeDirtySubtreeLayout
	nodeDirtySubtreeEmit
	nodeDirtyBoundary
	nodeDirtyPendingChildren
	nodeDirtyEmitSelf
)

const (
	sparseBorder uint32 = 1 << iota
	sparseShadow
	sparseBrush
	sparseTransform
	sparseColorBind
	sparseFilter
	sparseGrid
	sparseCustom
	sparseDraw
	sparseImage
	sparseSVG
	sparseScroll
	sparseViewport
	sparseAccess
	sparseAccessProvider
	sparseTestID
	sparseAccessRel
	sparsePortal
	sparseAnchor
	sparseTextInput
	sparseDragSource
	sparseDropTarget
	sparseOnLayout
	sparseNegZParent
	sparseHoverChannel
	sparseFLIPSpec
	sparseSticky
	sparsePaintMask = sparseDraw | sparseImage | sparseSVG
)

// Table 1: NodeHeader holds dense tree topology, scope ownership, generation, and flags (0 Go pointers).
type NodeHeader struct {
	Key         NodeKey
	Parent      NodeID
	FirstChild  NodeID
	NextSibling NodeID
	Scope       ScopeID
	OwnedScope  ScopeID
	Gen         uint32
	TextIdx     uint32
	InteractIdx uint32
	Flags       uint32
	SparseMask  uint32
	ZOrder      int32
	Kind        nodeKind
	Dirty       uint8
	Dir         Dir
	ClipMode    ClipMode
	CornerStyle CornerStyle
	Cursor      input.Cursor
	HitFlags    uint16 // hit.NodeFlags
}

func (n *NodeHeader) isAlive() bool            { return n.Flags&nodeFlagAlive != 0 }
func (n *NodeHeader) isRelayoutBoundary() bool { return n.Flags&nodeFlagRelayoutBound != 0 }

// Table 2: LayoutStyle holds dense layout constraints & grid placement (0 Go pointers).
type LayoutStyle struct {
	W, H           Size
	MinW, MaxW     Size
	MinH, MaxH     Size
	Aspect         float32
	Pad            Edge
	Margin         Edge
	GapRow, GapCol float32
	Shrink         float32
	HasShrink      bool
	MainAlign      Align
	CrossAlign     Align
	AlignContent   Align
	AlignSelf      Align
	HasAlignSelf   bool
	PosX, PosY     float32
	Inset          Edge
	InsetMask      uint8 // 0=top, 1=right, 2=bottom, 3=left
	GridColStart   int16
	GridRowStart   int16
	GridColSpan    uint16
	GridRowSpan    uint16
	GridFlow       GridAutoFlow
	HasScroll      bool
	HasCustom      bool
	HasOnLayout    bool
}

// Table 3: LayoutBox holds dense resolved layout geometry, visible clip bounds, and hit slop (0 Go pointers).
type LayoutBox struct {
	Rect               [4]float32 // parent-relative x, y, w, h DIPs
	AbsX, AbsY         float32    // surface-space x, y DIPs
	ContentW, ContentH float32
	Baseline           float32
	Visible            geom.RectF
	HitSlop            [4]float32
	HasHitSlop         bool
}

// Table 4: VisualFacet holds dense background, foreground, radii, blend/mask/effect, FLIP, and Export metadata.
type VisualFacet struct {
	BgRGBA         [4]float32
	FgRGBA         [4]float32
	HasBg, HasFg   bool
	Radii          [4]float32
	Opacity        float32
	HasOpacity     bool
	Blend          BlendMode
	Isolate        bool
	Mask           MaskMode
	BlurRadius        float32
	BackdropBlur      float32
	BackdropProgDir   [2]float32
	BackdropProgStart float32
	ColorFilter       [4]float32
	HasColorFilter bool
	FLIPKey        uint64
	HasFLIP        bool
	HasFLIPSpec    bool
	ExportID       uint16
	ExportOnly     bool
	HasExport      bool
	HasShadow      bool
	HasBorder      bool
	HasBrush       bool
	HasTransform   bool
}

// Measure cache bits shared with layout_cache.go.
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
	availW    float32
	availH    float32
	arrAvailW float32
	arrAvailH float32
	outW      float32
	outH      float32
	baseline  float32
	flags     uint8
	arrFlags  uint8
	_         [2]byte
}

const docBandSize = 4

type docBandCache struct {
	segID       rt.SegmentID
	startPara   int
	endPara     int
	bandHash    uint64
	repackEpoch uint64
	paraGens    [docBandSize]uint64
	paraY       [docBandSize]float32
	paraH       [docBandSize]float32
	ox, oy      float32
	scale       float32
	col         [4]float32
	baseXF      uint16
	baseClip    int32
	localBounds geom.RectF
	valid       bool
	devOn       bool
}

type segEmitCtx struct {
	xfIdx          uint16
	clipIdx        int32
	hasParClip     bool
	axisClip       bool
	hasClip        bool
	inDynamicXF    bool
	inDynamicScale bool
	scale          float32
	parentXF       scene.TransformGPU
	parClip        scene.ClipNode
	axisRect       [4]float32
	clip           geom.RectF
}

func (sc *segEmitCtx) clipXFInvalid() bool {
	return sc.hasParClip && sc.parClip.XFIdx != 0 && sc.parClip.XFIdx != uint32(sc.xfIdx)
}

// retainedSeg holds shared L1 segment ownership, capture context, local damage bounds,
// and validity state across scope, text, and draw retained segments.
type retainedSeg struct {
	segID      rt.SegmentID
	orderIdx   uint32
	ctx        segEmitCtx
	absX, absY float32
	localBnds  geom.RectF
	hasLocal   bool
	valid      bool
	devOn      bool
}

func (rs *retainedSeg) active() bool {
	return rs.valid && rs.segID != 0
}

func (rs *retainedSeg) ctxMatches(sc *segEmitCtx, devOn, hasClip bool, clip geom.RectF) bool {
	return rs.valid && rs.segID != 0 && rs.devOn == devOn &&
		rs.ctx.scale == sc.scale && rs.ctx.inDynamicScale == sc.inDynamicScale &&
		rs.ctx.parentXF == sc.parentXF && rs.ctx.hasParClip == sc.hasParClip &&
		(!sc.hasParClip || rs.ctx.parClip == sc.parClip) &&
		(!hasClip || (rs.ctx.hasClip && rs.ctx.clip == clip))
}

func (rs *retainedSeg) retire(deletes *[]rt.SegmentID) {
	if rs.segID != 0 {
		*deletes = append(*deletes, rs.segID)
		rs.segID = 0
	}
	rs.valid, rs.hasLocal = false, false
}

func (rs *retainedSeg) queueLocalDamage(delta *rt.SegmentDelta, nb geom.RectF, hasNB bool) {
	if rs.hasLocal {
		delta.LocalDamage = append(delta.LocalDamage, rs.localBnds)
	}
	if hasNB {
		delta.LocalDamage = append(delta.LocalDamage, nb)
	}
}

// Table 5 sparse entries (allocated only on nodes using these features).
type textNodeState struct {
	str            string
	st             *State[string]
	src            *text.Source
	srcVer         uint64
	style          TextStyle
	opts           TextOpts
	layout         *text.Layout
	doc            *text.DocLayout
	docBands       []docBandCache
	seg            retainedSeg
	segCol         [4]float32
	segLayout      *text.Layout
	segW           float32
	docClipped     bool
	spans          []TextSpan
	selectable     bool
	dirty          bool
	hasSel         bool
	selStart       int
	selEnd         int
	selColor       Color
	docScrollID    NodeID
	docBaseClip    geom.RectF
	docActiveFirst int
	docActiveLast  int
}

type transformNodeState struct {
	tx, ty, sx, sy, rot, ox, oy float32
	hasScale, hasRot            bool
	hasOrigin, hasMat4          bool
	mat4                        [16]float32
	chX, chY, chSX, chSY, chRot Float
	chW, chH                    Float
	chOpacity                   Float
}

type colorBindNode struct {
	bg, fg Color
}

type filterNodeState struct {
	filters  []Filter
	backdrop []Filter
}

type gridTracksState struct {
	cols, rows []Track
	autoRow    Track
	autoCol    Track
}

type interactNodeState struct {
	input            Input
	hasInput         bool
	focusNode        FocusNode
	hasFocusNode     bool
	focusable        bool
	preserveFocus    bool
	opaque           bool
	passThrough      bool
	dragWindow       bool
	tabIndex         int
	hasTabIndex      bool
	captureShortcuts bool
	hasHover         bool
	hover            HoverSpec
	onClick          func(*InputEvent)
	onPointerDown    func(*InputEvent)
	onHover          func(bool)
	onKeyDown        func(*InputEvent)
	onFocus          func(bool)
	onBlur           func()
}

func (in *interactNodeState) isEmpty() bool {
	return !in.hasInput && !in.hasFocusNode && !in.focusable && !in.preserveFocus &&
		!in.opaque && !in.passThrough && !in.dragWindow && !in.hasTabIndex &&
		!in.captureShortcuts && !in.hasHover && in.onClick == nil &&
		in.onPointerDown == nil && in.onHover == nil && in.onKeyDown == nil &&
		in.onFocus == nil && in.onBlur == nil
}

// HoverSpec configures GPU-accelerated Transient Hover Leasing on interactive nodes.
type HoverSpec struct {
	Style  Style
	Spring SpringSpec
}

type scrollNodeState struct {
	state             *ScrollState
	opts              ScrollOpts
	chX, chY          rt.ChannelID
	lastEmitScrollX   float32
	lastEmitScrollY   float32
	hasDeferred       bool
	lastLayoutScrollY float32
	lastOverscan      float32
	vpScrollX         float32
	vpScrollY         float32
	hasVPScroll       bool
	lastNotifiedX     float32
	lastNotifiedY     float32
	notifiedOnce      bool
}

type anchorNodeState struct {
	target *Ref
	opts   AnchorOpts
}

type accessRelNode struct {
	controls     []*Ref
	describedBy  []*Ref
	errorMessage []*Ref
	invalid      bool
}

type scopeSubSlot struct {
	ptr   uintptr
	unsub func(*View, ScopeID)
	used  bool
}

type scopeSlot struct {
	alive           bool
	dirty           bool
	forDeferred      bool
	forHeterogeneous bool
	unmounting       bool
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
	forDeferH       float32
	forDeferCross   Size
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
	colorScratch  []colorExpr
	floatScratch  []floatExpr
	seg           retainedSeg
	segHasBounds  bool
	segInsideClip bool
	segSkipped    bool
	segAccessOn   bool
	segCanShift   bool
	segOriginX    float32
	segOriginY    float32
	segZ          int32
	segBounds     geom.RectF
}

func (ss *scopeSlot) hasBuilder() bool { return ss.fn != nil || ss.forRun != nil }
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
	kind          rt.ChannelKind
	ch            rt.ChannelID
	target        float32
	curVal        float32
	pendingCmdSeq uint64
	pendingVal    float32
	used          bool
	drivesScope bool
	snapped     bool
	tweenDur    time.Duration
	tweenDelay  time.Duration
	tweenBezier [4]float32
	tweenReset  uint64
	springSpec  SpringSpec
	transSpec   TransitionSpec
}

// DevArenaStats reports 5-table node/scope occupancy and average bytes per node.
type DevArenaStats struct {
	LiveNodes     int
	LiveScopes    int
	HotBytes      int
	ColdBytes     int
	TotalBytes    int
	BytesPerNode  float64
	HotNodeSizeOf int
}

func boolToInt(b bool) int {
	if b {
		return 0
	}
	return 2
}
