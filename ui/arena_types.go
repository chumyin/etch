package ui

import (
	"time"
	"unsafe"

	"github.com/ekesti/etch/gfx/geom"
	"github.com/ekesti/etch/gfx/scene"
	"github.com/ekesti/etch/gfx/text"
	"github.com/ekesti/etch/rt/binding"
	"github.com/ekesti/etch/rt/canvas"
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
	nodeDirtyStatePaint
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
	sizeFlagShrink1         uint8 = 1 << 3 // packed into axis-0 unused high bit of sizeKinds
	sizeFlagHasExtraShrink  uint8 = 1 << 7 // packed into axis-1 unused high bit of sizeKinds
	sizeFlagShrinkExplicit0 uint8 = sizeFlagShrink1 | sizeFlagHasExtraShrink
)

func (n *hotNode) sizeKind(axis int) SizeKind {
	return SizeKind((n.sizeKinds >> (axis * 4)) & 0x7)
}

func (n *hotNode) setSizeKind(axis int, k SizeKind) {
	shift := axis * 4
	n.sizeKinds = (n.sizeKinds &^ (0x7 << shift)) | ((uint8(k) & 0x7) << shift)
}

func (n *hotNode) shrinkInline() (float32, bool) {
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

func (n *hotNode) sizeAt(axis int) Size {
	return Size{Kind: n.sizeKind(axis), Val: n.sizeVal[axis]}
}

func (n *hotNode) setSizeAt(axis int, sz Size) {
	n.setSizeKind(axis, sz.Kind)
	n.sizeVal[axis] = sz.Val
}

func (n *hotNode) mainAlign() Align { return Align(n.align & 0x7) }

func (n *hotNode) crossAlign() Align { return Align((n.align >> 4) & 0x7) }

func (n *hotNode) setAlign(main, cross Align) {
	n.align = (n.align & alignFlagTextTruncate) | (uint8(main) & 0x7) | ((uint8(cross) & 0x7) << 4)
}

const alignFlagTextTruncate uint8 = 1 << 7

func (n *hotNode) textTruncates() bool {
	return n.align&alignFlagTextTruncate != 0
}

func (n *hotNode) setTextTruncates(on bool) {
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

const (
	coldLayoutDeferred uint8 = 1 << iota
	coldLayoutMaterialized
)

type coldLayout struct {
	pad         Edge
	gap         [2]float32
	posX        float32
	posY        float32
	memoAvailW  float32
	memoAvailH  float32
	baseline    float32
	cacheGen    uint32
	measIdx     uint32
	extraIdx    uint32
	gridIdx     uint32
	scrollIdx   uint32
	stickyIdx   uint32
	anchorIdx   uint32
	hookIdx     uint32
	transIdx    uint32
	flowIdx     uint32
	memoFlags   uint8
	layoutState uint8
	_           [2]byte
}

type coldMeasureCache struct {
	cache     [2]measureCacheSlot
	intrMinW  float32
	intrMaxW  float32
	intrGen   uint32
	cacheLen  uint8
	cacheNext uint8
	_         [2]byte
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
	contentW                float32
	contentH                float32
	viewportW               float32
	viewportH               float32
	snapIntX                float32
	snapIntY                float32
	friction                float64
	bounceStiff             float64
	bounceDamp              float64
	trackX                  motion.TrackID
	trackY                  motion.TrackID
	contentLayer            scene.LayerID
	layerBind               binding.LayerBindingID
	offsetXExpr             binding.ExprID
	progressXRawExpr        binding.ExprID
	progressXExpr           binding.ExprID
	offsetYExpr             binding.ExprID
	progressYRawExpr        binding.ExprID
	progressYExpr           binding.ExprID
	axes                    ScrollAxes
	hitSynced               bool
	deferredSyncPosValid    bool
	deferredSubtreePosValid bool
	pendHasOffset           bool
	pendX                   float32
	pendY                   float32
	deferredSyncSX          float32
	deferredSyncSY          float32
	deferredSubtreeSX       float32
	deferredSubtreeSY       float32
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
	node             NodeID
	interactIdx      uint32
	drawIdx          uint32
	rtAnchorIdx      uint32
	hasHitRegion     bool
	custom           CustomLayout
	onLayout         func(bounds, visible geom.RectF)
	scrollState      *ScrollState
	onScrollOffset   func(x, y float32)
	snapPointsX      []float32
	snapPointsY      []float32
	lastBounds       geom.RectF
	lastVisible      geom.RectF
	lastScrollX      float32
	lastScrollY      float32
	lastOnLayoutGen  uint64
	firedOnce        bool
	scrollOffsetInit bool
}

const (
	paintFlagCorners     uint8 = 1 << 0
	paintFlagCornerShift       = 1
	paintFlagCornerMask  uint8 = 0x3 << paintFlagCornerShift
)

type coldPaint struct {
	radii               [4]float32
	bgHandle            uint32
	bgRes               uint32
	brushIdx            uint32
	borderIdx           uint32
	shadowIdx           uint32
	blurIdx             uint32
	filterIdx           uint32
	backdropEffectIdx   uint32
	stateIdx            uint32
	backdropChunk       scene.ChunkID
	isolateLayer        scene.LayerID
	backdropFilterParam scene.ParamID
	flags               uint8
	_                   byte
}

func (cp *coldPaint) cornerStyle() CornerStyle {
	return CornerStyle((cp.flags & paintFlagCornerMask) >> paintFlagCornerShift)
}

func (cp *coldPaint) setCornerStyle(cs CornerStyle) {
	cp.flags = (cp.flags &^ paintFlagCornerMask) | ((uint8(cs) & 0x3) << paintFlagCornerShift)
}

const (
	stateMaskBg uint8 = 1 << iota
	stateMaskFg
	stateMaskBorder
	stateMaskOpacity
)

// coldStatePaint stores compact, pointer-free per-channel visual overrides
// for interactive node states (indexed by binding.LookChannel: Hover, Press, Focus, Disabled).
type coldStatePaint struct {
	bgRGBA      [4]uint32
	fgRGBA      [4]uint32
	opacity     [4]float32
	masks       [4]uint8
	activeFlags binding.LookFlags
	hasTrans    bool
	_           [2]byte
	extraIdx    uint32
}

// coldStateExtra holds rare state border overrides, LookSpec spring configs,
// and lazy L1 Look/ColorBinding handles (only allocated for Border overrides or LookTransition).
type coldStateExtra struct {
	borders          [4]borderSpec
	spec             binding.LookSpec
	look             binding.LookID
	bgParam          scene.ParamID
	bgBind           binding.ColorBindingID
	borderParam      scene.ParamID
	borderBind       binding.ColorBindingID
	fgParam          scene.ParamID
	fgBind           binding.ColorBindingID
	stateBorderParam scene.ParamID
	stateBorderRGBA  uint32
	inActiveList     bool
	_                [3]byte
}

type coldBorder struct {
	border        borderSpec
	brushIdx      uint32
	colorRes      uint32
	internedParam scene.ParamID
	clipLayer     scene.LayerID
}

// nodeBrushSlot holds managed gradient Brushes and retained L0 BrushIDs outside noscan geometry slabs.
type nodeBrushSlot struct {
	brush    Brush
	brushID  scene.BrushID
	lastRect [4]float32
	active   bool
	dirty    bool
}

type coldShadow struct {
	shadow      Shadow
	colorRes    uint32
	next        uint32
	shadowChunk scene.ChunkID
	clipLayer   scene.LayerID
}

type coldBlur struct {
	blur Blur
}

type coldFilter struct {
	filter   Filter
	next     uint32
	backdrop bool
	_        [3]byte
}

type coldTransform3D struct {
	m3d [16]float32
}

type coldLayerLinks struct {
	links       [16]binding.LinkID
	scalarSlots [6]uint32
	exprs       [16]binding.ExprID
	linkCount   uint8
	scalarCount uint8
	exprCount   uint8
	_           byte
}

type coldLayer struct {
	tx, ty     Float
	sx, sy     Float
	rot, op    Float
	opacity    float32
	originX    float32
	originY    float32
	layerBind  binding.LayerBindingID
	blurParam  scene.ParamID
	linksIdx   uint32
	tr3dIdx    uint32
	effectIdx  uint32
	lastSig    layerBindSig
	clip       ClipMode
	blend      scene.BlendMode
	exportID   uint16
	isolate    bool
	has3D      bool
	exportOnly bool
}

// coldCustomEffect stores pointer-free (noscan) custom shader material params
// for LayerEffect (layer post-process) and BackdropEffect (behind-node shader).
type coldCustomEffect struct {
	u0            [4]float32
	u1            [4]float32
	u2            [4]float32
	pad           float32
	backdropBlur  float32
	tint          uint32
	matGen        uint32
	paramID       scene.ParamID
	tex           [3]uint16
	matID         uint16
	bindingID     uint16
	filterNearest bool
	dirty         bool
}

type layerBindSig struct {
	tx, ty, sx, sy, rot, op motion.TrackID
	look                    binding.LookID
	stateOpacityMask        uint8
	hasLinks                bool
	transEpoch              uint32
	exprHash                uint64
}

const (
	transFlagLayout uint16 = 1 << iota
	transFlagShared
	transFlagHasPrev
	transFlagActive
	transFlagPromoted
	transFlagNoPromote
	transFlagCrossfade
	transFlagExiting
	transFlagHiddenSource
	transFlagUseClip
	transFlagUniformScale
	transFlagScaleChanged
	transFlagNeedExitFlight
	transFlagNeedReenterFlight
)

type coldTransition struct {
	node       NodeID
	epoch      uint32
	spec       motion.SpringSpec
	lastRect   [4]float32
	lastRadius float32
	velX       float32
	velY       float32
	sharedKey  uint64
	trDX       motion.TrackID
	trDY       motion.TrackID
	trSX       motion.TrackID
	trSY       motion.TrackID
	trClipW    motion.TrackID
	trClipH    motion.TrackID
	trClipR    motion.TrackID
	trAlpha    motion.TrackID
	flags      uint16
	mode       SharedMode
	_          byte
}

type textStyleEntry struct {
	style text.Style
	opts  TextOpts
}

type coldText struct {
	str                string
	block              *canvas.TextBlock
	color              Color
	styleIdx           uint32
	colorRes           uint32
	node               NodeID
	gen                uint32
	extraIdx           uint32
	lastMaxW           float32
	lastMeasAvailW     float32
	lastMeasW          float32
	lastMeasH          float32
	lastMeasBase       float32
	lastInlineRGBA     uint32
	lastFgParam        scene.ParamID
	dirty              bool
	hasMeas            bool
	lastMeasRTL        bool
	lastMeasSingleLine bool
}

type textHitSpan struct {
	start   int
	end     int
	onClick func(*InputEvent)
}

type coldTextExtra struct {
	spans           []canvas.TextColorSpan
	bgSpans         []canvas.TextBgSpan
	decs            []canvas.TextDecorationSpan
	encodedSpans    string
	hitSpans        []textHitSpan
	st              *State[string]
	src             *text.Source
	srcVer          uint64
	deferredLayer   scene.LayerID
	scrollAnc       NodeID
	deferredIdx     uint32
	deferredOX      float32
	deferredOY      float32
	scrollRelX      float32
	scrollRelY      float32
	scrollW         float32
	scrollH         float32
	winY0           float32
	winY1           float32
	selParam        scene.ParamID
	selStart        int32
	selEnd          int32
	selColorRGBA    uint32
	hasSel          bool
	selApplied      bool
	winActive       bool
	scrollInvalid   bool
	inWindowList    bool
	deferredSync    bool
	deferredOutline bool
}

func (ct *coldText) invalidate() {
	ct.dirty = true
	ct.hasMeas = false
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
	exitingPresence bool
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
	presences       []presenceSlot
	presenceIndex   map[NodeKey]int
	presenceCursor  int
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
