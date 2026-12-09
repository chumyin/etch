package scene

import "github.com/ekesti/etch/gfx/geom"

// LayerOpKind identifies a compositing, mask, effect, or export operation wrapping a span.
type LayerOpKind uint8

const (
	LayerOpPush LayerOpKind = iota
	LayerOpPop
	LayerOpMaskBegin
	LayerOpMaskEnd
	LayerOpEffect
	LayerOpExport
	LayerOpBackdrop
)

// LayerOp describes a pointer-free layer/mask/effect/export boundary in GPUScene.
type LayerOp struct {
	Kind          LayerOpKind
	Blend         BlendMode
	Mask          MaskMode
	ExportOnly    bool
	ExportID      uint16
	EffectPad     uint16
	SpanIdx       uint32
	Opacity       float32
	BlurRadius    float32
	ColorFilter   [4]float32
	ProgDir       [2]float32
	ProgStartFrac float32
	Bounds        geom.RectF
}

// SpanDesc partitions Items into contiguous z-ordered ranges separated by layer boundaries.
type SpanDesc struct {
	FirstItem      uint32
	ItemCount      uint32
	LayerOpIdx     int32
	Bounds         geom.RectF
	DepthBiasPassA bool
}

// OverlayLayer describes a pointer-free OS floating overlay candidate.
type OverlayLayer struct {
	ID         uint32
	ZOrder     int32
	Opacity    float32
	ClipRadius float32
	Flags      uint32
	Handle     uintptr
	Rect       geom.RectF
	Clip       geom.RectF
}

// AnchorDesc links a retained L1 anchor slot to a live GPUScene transform & clip.
type AnchorDesc struct {
	NodeID    uint64
	XFIdx     uint16
	_         uint16
	ClipIdx   int32
	LocalRect geom.RectF
	ZOrder    int32
	Visible   bool
}

// LayerID uniquely identifies a persistent scrollable/exported cached surface across L2->L1->L0.
type LayerID uint64

// CachedLayerDesc describes a scrollable/cached layer and its item pool range for RDG tile caching.
type CachedLayerDesc struct {
	LayerID      LayerID
	XFIdx        uint16
	ClipIdx      int32
	ItemStart    uint32
	ItemCount    uint32
	ViewportRect geom.RectF
	ContentW     float32
	ContentH     float32
	ScrollX      float32
	ScrollY      float32
	ScrollChanX  uint32
	ScrollChanY  uint32
	Opaque       bool
	HasBackdrop  bool
	TileDirty    bool
	DirtyRects   []geom.RectF
}

// PoolRange identifies a contiguous slice [Start, Start+Count) inside a GPUScene pool.
type PoolRange struct {
	Start uint32
	Count uint32
}

// SceneFlags summarize static primitive kinds present in GPUScene so backends
// can skip linear scans when no images or custom materials exist.
const (
	SceneFlagHasImages uint8 = 1 << 0
	SceneFlagHasCustom uint8 = 1 << 1
)

// GPUScene holds the unified, pointer-free GPU pool state emitted per frame snapshot.
// Call Reset between frames to retain all backing slice capacities with zero allocations.
type GPUScene struct {
	SnapGen          uint64
	StoreVersion     uint64
	LayoutWidth      float32
	LayoutHeight     float32
	Scale            float32
	ClearColor       [4]float32
	SceneFlags       uint8
	FullPoolDirty    bool

	Items            []Item
	Bounds           []CullBounds
	Params           []ParamEntry
	Transforms       []TransformGPU
	Clips            []ClipNode
	Glyphs           []GlyphInst
	GlyphMetrics     []GlyphMetric
	CurveShapes      []CurveShapeGPU
	CurveBands       []CurveBandGPU
	CurveIndices     []uint32
	CurveSegs        []CurveSegGPU
	Brushes          []BrushGPU
	GradStops        []GradientStopGPU
	CustomBindings   []CustomTexBinding
	Patches          []PatchRec
	DirtyItemRanges  []PoolRange
	DirtyGlyphRanges []PoolRange
	DirtyParamRanges []PoolRange
	Spans            []SpanDesc
	LayerOps         []LayerOp
	DirtyRects       []geom.RectF
	CachedLayers     []CachedLayerDesc

	CompositorLayers []CompositorLayer
	OverlayLayers    []OverlayLayer
	Anchors          []AnchorDesc
}

// Reset clears all slices while retaining backing storage for 0-alloc snapshot reuse.
func (s *GPUScene) Reset() {
	s.SceneFlags = 0
	s.StoreVersion = 0
	s.FullPoolDirty = false
	s.Items = s.Items[:0]
	s.Bounds = s.Bounds[:0]
	s.Params = s.Params[:0]
	s.Transforms = s.Transforms[:0]
	s.Clips = s.Clips[:0]
	s.Glyphs = s.Glyphs[:0]
	s.GlyphMetrics = s.GlyphMetrics[:0]
	s.CurveShapes = s.CurveShapes[:0]
	s.CurveBands = s.CurveBands[:0]
	s.CurveIndices = s.CurveIndices[:0]
	s.CurveSegs = s.CurveSegs[:0]
	s.Brushes = s.Brushes[:0]
	s.GradStops = s.GradStops[:0]
	s.CustomBindings = s.CustomBindings[:0]
	s.Patches = s.Patches[:0]
	s.DirtyItemRanges = s.DirtyItemRanges[:0]
	s.DirtyGlyphRanges = s.DirtyGlyphRanges[:0]
	s.DirtyParamRanges = s.DirtyParamRanges[:0]
	s.Spans = s.Spans[:0]
	s.LayerOps = s.LayerOps[:0]
	s.DirtyRects = s.DirtyRects[:0]
	s.CachedLayers = s.CachedLayers[:0]
	s.CompositorLayers = s.CompositorLayers[:0]
	s.OverlayLayers = s.OverlayLayers[:0]
	s.Anchors = s.Anchors[:0]
}
