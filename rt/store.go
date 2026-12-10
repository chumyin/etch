package rt

import (
	"math"
	"slices"

	"github.com/ekesti/etch/gfx/geom"
	"github.com/ekesti/etch/gfx/gpu"
	"github.com/ekesti/etch/gfx/scene"
	"github.com/ekesti/etch/rt/hit"
	"github.com/ekesti/etch/sys/input"
)

// SegmentID identifies a persistent segment owned by L1's SceneStore.
type SegmentID uint64

// OrderEntry references an ordered segment in a CommitBatch with optional
// layout translation (DX, DY) and inherited parent transform/clip slots.
type OrderEntry struct {
	ID       SegmentID
	DX       float32
	DY       float32
	BaseXF   uint16
	BaseClip int32
}

// SegmentDelta carries incremental scene primitives, binds, hits, and accessibility
// records for one SegmentID across the lock-free L2->L1 boundary.
type SegmentDelta struct {
	ID               SegmentID
	Delete           bool
	HasImages        bool
	HasCustom        bool
	DevOn            bool
	CanShift         bool
	HasLayerOp       bool
	Dynamic          bool
	Standalone       bool
	OriginX, OriginY float32
	BaseXF           uint16
	BaseClip         int32
	XFStart          uint16
	ClipStart        int32
	ParamStart       uint32
	GlyphStart       uint32
	BrushStart       uint32
	StopStart        uint32
	ItemStart        uint32
	CustomBindStart  uint16
	CurveShapeStart  uint32
	CurveBandStart   uint32
	CurveIndexStart  uint32
	CurveSegStart    uint32
	SpanStart        int32
	LayerOpStart     int32

	Items            []scene.Item
	Bounds           []scene.CullBounds
	Params           []scene.ParamEntry
	Transforms       []scene.TransformGPU
	TransformNodes   []TransformNode
	Clips            []scene.ClipNode
	Glyphs           []scene.GlyphInst
	GlyphMetrics     []scene.GlyphMetric
	Brushes          []scene.BrushGPU
	GradStops        []scene.GradientStopGPU
	CustomBindings   []scene.CustomTexBinding
	CurveShapes      []scene.CurveShapeGPU
	CurveBands       []scene.CurveBandGPU
	CurveIndices     []uint32
	CurveSegs        []scene.CurveSegGPU
	Spans            []scene.SpanDesc
	LayerOps         []scene.LayerOp
	Hits             []hit.Region
	DropTargets      []DropTargetDesc
	ChannelBinds     []ChannelBind
	AccessNodes      []input.AccessNode
	AccessGeos       []AccessGeo
	LayerGeos        []LayerGeo
	Anchors          []scene.AnchorDesc
	Viewports        []ViewportWindow
	CompositorLayers []scene.CompositorLayer
	OverlayLayers    []scene.OverlayLayer
	DriverOverlays   []scene.DriverOverlayLayer
	DevItemToNode    []uint64
	LocalDamage      []geom.RectF
}

func (d *SegmentDelta) Reset() {
	d.ID = 0
	d.Delete = false
	d.HasImages = false
	d.HasCustom = false
	d.DevOn = false
	d.CanShift = false
	d.HasLayerOp = false
	d.Dynamic = false
	d.Standalone = false
	d.OriginX, d.OriginY = 0, 0
	d.BaseXF, d.BaseClip = 0, scene.ClipNone
	d.XFStart, d.ClipStart = 0, 0
	d.ParamStart, d.GlyphStart, d.BrushStart, d.StopStart, d.ItemStart = 0, 0, 0, 0, 0
	d.CustomBindStart = 0
	d.CurveShapeStart, d.CurveBandStart, d.CurveIndexStart, d.CurveSegStart = 0, 0, 0, 0
	d.SpanStart, d.LayerOpStart = 0, 0
	d.Items = d.Items[:0]
	d.Bounds = d.Bounds[:0]
	d.Params = d.Params[:0]
	d.Transforms = d.Transforms[:0]
	d.TransformNodes = d.TransformNodes[:0]
	d.Clips = d.Clips[:0]
	d.Glyphs = d.Glyphs[:0]
	d.GlyphMetrics = d.GlyphMetrics[:0]
	d.Brushes = d.Brushes[:0]
	d.GradStops = d.GradStops[:0]
	d.CustomBindings = d.CustomBindings[:0]
	d.CurveShapes = d.CurveShapes[:0]
	d.CurveBands = d.CurveBands[:0]
	d.CurveIndices = d.CurveIndices[:0]
	d.CurveSegs = d.CurveSegs[:0]
	d.Spans = d.Spans[:0]
	d.LayerOps = d.LayerOps[:0]
	d.Hits = d.Hits[:0]
	d.DropTargets = d.DropTargets[:0]
	d.ChannelBinds = d.ChannelBinds[:0]
	d.AccessNodes = d.AccessNodes[:0]
	d.AccessGeos = d.AccessGeos[:0]
	d.LayerGeos = d.LayerGeos[:0]
	d.Anchors = d.Anchors[:0]
	d.Viewports = d.Viewports[:0]
	d.CompositorLayers = d.CompositorLayers[:0]
	d.OverlayLayers = d.OverlayLayers[:0]
	d.DriverOverlays = d.DriverOverlays[:0]
	d.DevItemToNode = d.DevItemToNode[:0]
	d.LocalDamage = d.LocalDamage[:0]
}

// CommitBatch is the lock-free SPSC L2->L1 commit payload owning segment deltas
// and optional frame order replacement. Recycled via a 2-slot atomic pool on Surface.
type CommitBatch struct {
	Gen               uint64
	LayoutWidth       float32
	LayoutHeight      float32
	Scale             float32
	ClearColor        [4]float32
	Opaque            bool
	HasExplicitDamage bool
	FullDamage        bool
	FullReplace       bool
	OrderChanged      bool
	HasSharedXFs      bool
	HasCurveTable     bool
	CurveTableEpoch   uint64
	HasAccessFocus    bool
	AccessFocus       uint64
	Resources         gpu.Resources

	DamageRects    []geom.RectF
	Deletes        []SegmentID
	Order          []OrderEntry
	Deltas         []SegmentDelta
	Transforms     []scene.TransformGPU
	TransformNodes []TransformNode
	Clips          []scene.ClipNode

	// Shared curves merged from L2 vector SVG table when HasCurveTable is true.
	CurveShapes  []scene.CurveShapeGPU
	CurveBands   []scene.CurveBandGPU
	CurveIndices []uint32
	CurveSegs    []scene.CurveSegGPU

	pooled bool
}

// Reset clears CommitBatch slices while preserving backing allocations for zero-alloc reuse.
func (b *CommitBatch) Reset() {
	if b == nil {
		return
	}
	b.Gen = 0
	b.LayoutWidth, b.LayoutHeight, b.Scale = 0, 0, 0
	b.ClearColor = [4]float32{}
	b.Opaque = false
	b.HasExplicitDamage = false
	b.FullDamage = false
	b.FullReplace = false
	b.OrderChanged = false
	b.HasSharedXFs = false
	b.HasCurveTable = false
	b.CurveTableEpoch = 0
	b.HasAccessFocus = false
	b.AccessFocus = 0
	b.Resources = gpu.Resources{}
	b.DamageRects = b.DamageRects[:0]
	b.Deletes = b.Deletes[:0]
	b.Order = b.Order[:0]
	b.Transforms = b.Transforms[:0]
	b.TransformNodes = b.TransformNodes[:0]
	b.Clips = b.Clips[:0]
	for i := range b.Deltas {
		b.Deltas[i].Reset()
	}
	b.Deltas = b.Deltas[:0]
	b.CurveShapes = b.CurveShapes[:0]
	b.CurveBands = b.CurveBands[:0]
	b.CurveIndices = b.CurveIndices[:0]
	b.CurveSegs = b.CurveSegs[:0]
}

// AcquireDelta returns a reset SegmentDelta slot appended to b.Deltas, reusing prior slice caps.
func (b *CommitBatch) AcquireDelta(id SegmentID) *SegmentDelta {
	n := len(b.Deltas)
	if cap(b.Deltas) > n {
		b.Deltas = b.Deltas[:n+1]
		d := &b.Deltas[n]
		d.Reset()
		d.ID = id
		return d
	}
	b.Deltas = append(b.Deltas, SegmentDelta{ID: id})
	return &b.Deltas[n]
}

type storeSeg struct {
	id               SegmentID
	originX, originY float32
	offsetX, offsetY float32
	offsetXF         uint16
	baseXF           uint16
	baseClip         int32
	xfStart          uint16
	clipStart        int32
	paramStart       uint32
	glyphStart       uint32
	brushStart       uint32
	stopStart        uint32
	itemStartOrig    uint32
	customBindStart  uint16
	customBindOff    uint16
	curveShapeStart  uint32
	curveBandStart   uint32
	curveIndexStart  uint32
	curveSegStart    uint32
	curveShapeOff    uint32
	spanStart        int32
	layerOpStart     int32
	activeSpan       uint32
	hasImages        bool
	hasCustom        bool
	devOn            bool
	canShift         bool
	hasLayerOp       bool
	inOrder          bool
	touchedInBatch   bool
	canPrefixPatch   bool
	endCursorsValid  bool
	endSceneFlags    uint8
	endCurSpan       uint32
	xfEnd            uint32
	clipEnd          uint32
	paramEnd         uint32
	glyphEnd         uint32
	brushEnd         uint32
	stopEnd          uint32
	customBindEnd    uint32
	itemEnd          uint32
	spanEnd          uint32
	layerOpEnd       uint32
	curveShapeEnd    uint32
	curveSegEnd      uint32
	curveBandEnd     uint32
	curveIdxEnd      uint32
	anchorEnd        uint32
	hitEnd           uint32
	dropEnd          uint32
	bindEnd          uint32
	accessEnd        uint32
	layerGeoEnd      uint32
	vpEnd            uint32
	compEnd          uint32
	overlayEnd       uint32
	drvOvEnd         uint32
	devNodeEnd       uint32

	// Live pool coordinates in materialized FrameSnapshot / GPUScene.
	itemStart, itemCap   uint32
	layerOpOff           uint32
	glyphStartPool       uint32
	glyphCap             uint32
	paramStartPool       uint32
	paramCap             uint32
	brushStartPool       uint32
	brushCap             uint32
	stopStartPool        uint32
	stopCap              uint32
	xfOff                uint16
	clipOff              int32
	globalBaseXF         uint16
	globalBaseClip       int32
	hitStart, hitCount       uint32
	dropStart, dropCount     uint32
	bindStart, bindCount     uint32
	accessStart, accessCount uint32
	vpStart, vpCount         uint32
	needsHeadroom            bool
	itemsChanged             bool
	glyphsChanged            bool
	inNewOrder               bool
	tailMoved                bool
	wasInOrderBefore         bool

	items      []scene.Item
	bounds     []scene.CullBounds
	params     []scene.ParamEntry
	transforms []scene.TransformGPU
	xfNodes    []TransformNode
	clips      []scene.ClipNode
	glyphs     []scene.GlyphInst
	metrics    []scene.GlyphMetric
	brushes        []scene.BrushGPU
	gradStops      []scene.GradientStopGPU
	customBindings []scene.CustomTexBinding
	curveShapes    []scene.CurveShapeGPU
	curveBands  []scene.CurveBandGPU
	curveIdxs   []uint32
	curveSegs   []scene.CurveSegGPU
	spans       []scene.SpanDesc
	layerOps   []scene.LayerOp
	hits        []hit.Region
	dropTargets []DropTargetDesc
	binds       []ChannelBind
	access     []input.AccessNode
	accessGeos []AccessGeo
	layerGeos  []LayerGeo
	anchors    []scene.AnchorDesc
	viewports  []ViewportWindow
	comps      []scene.CompositorLayer
	overlays   []scene.OverlayLayer
	drvOv      []scene.DriverOverlayLayer
	devNodes   []uint64
}

func (s *storeSeg) copyFromDelta(d *SegmentDelta) {
	s.originX, s.originY = d.OriginX, d.OriginY
	s.baseXF, s.baseClip = d.BaseXF, d.BaseClip
	s.xfStart, s.clipStart = d.XFStart, d.ClipStart
	s.paramStart, s.glyphStart = d.ParamStart, d.GlyphStart
	s.brushStart, s.stopStart, s.itemStartOrig = d.BrushStart, d.StopStart, d.ItemStart
	s.customBindStart = d.CustomBindStart
	s.curveShapeStart, s.curveBandStart = d.CurveShapeStart, d.CurveBandStart
	s.curveIndexStart, s.curveSegStart = d.CurveIndexStart, d.CurveSegStart
	s.spanStart, s.layerOpStart = d.SpanStart, d.LayerOpStart
	s.hasImages, s.hasCustom, s.devOn = d.HasImages, d.HasCustom, d.DevOn
	s.canShift, s.hasLayerOp = d.CanShift && len(d.Brushes) == 0, d.HasLayerOp
	if d.Dynamic {
		s.needsHeadroom = true
	}

	s.items = append(s.items[:0], d.Items...)
	s.bounds = append(s.bounds[:0], d.Bounds...)
	s.params = append(s.params[:0], d.Params...)
	s.transforms = append(s.transforms[:0], d.Transforms...)
	s.xfNodes = append(s.xfNodes[:0], d.TransformNodes...)
	s.clips = append(s.clips[:0], d.Clips...)
	s.glyphs = append(s.glyphs[:0], d.Glyphs...)
	s.metrics = append(s.metrics[:0], d.GlyphMetrics...)
	s.brushes = append(s.brushes[:0], d.Brushes...)
	s.gradStops = append(s.gradStops[:0], d.GradStops...)
	s.customBindings = append(s.customBindings[:0], d.CustomBindings...)
	s.curveShapes = append(s.curveShapes[:0], d.CurveShapes...)
	s.curveBands = append(s.curveBands[:0], d.CurveBands...)
	s.curveIdxs = append(s.curveIdxs[:0], d.CurveIndices...)
	s.curveSegs = append(s.curveSegs[:0], d.CurveSegs...)
	s.spans = append(s.spans[:0], d.Spans...)
	s.layerOps = append(s.layerOps[:0], d.LayerOps...)
	s.hits = append(s.hits[:0], d.Hits...)
	s.dropTargets = append(s.dropTargets[:0], d.DropTargets...)
	s.binds = append(s.binds[:0], d.ChannelBinds...)
	s.access = append(s.access[:0], d.AccessNodes...)
	s.accessGeos = append(s.accessGeos[:0], d.AccessGeos...)
	s.layerGeos = append(s.layerGeos[:0], d.LayerGeos...)
	s.anchors = append(s.anchors[:0], d.Anchors...)
	s.viewports = append(s.viewports[:0], d.Viewports...)
	s.comps = append(s.comps[:0], d.CompositorLayers...)
	s.overlays = append(s.overlays[:0], d.OverlayLayers...)
	s.drvOv = append(s.drvOv[:0], d.DriverOverlays...)
	s.devNodes = append(s.devNodes[:0], d.DevItemToNode...)
}

type localDamageRec struct {
	xfIdx uint16
	rect  geom.RectF
}

// SceneStore is the L1-owned persistent retained segment store.
// It applies L2 CommitBatch deltas in-place into GPUScene pools when capacities fit,
// emitting minimal Dirty*Ranges for L0 partial UMA sync, and deterministically
// re-materializes ordered pools when segments reorder, insert, delete, or overflow.
type SceneStore struct {
	version         uint64
	curveVersion    uint64
	metricVersion   uint64
	brushVersion    uint64
	byID            map[SegmentID]*storeSeg
	order           []SegmentID
	oldOrderScratch []SegmentID
	freeSegs        []*storeSeg
	metricMap       map[scene.GlyphMetric]uint16
	metricRemap     []uint16
	sharedXFs       []scene.TransformGPU
	sharedXFNodes   []TransformNode
	sharedClips     []scene.ClipNode
	curveShapes     []scene.CurveShapeGPU
	curveBands      []scene.CurveBandGPU
	curveIndices    []uint32
	curveSegs       []scene.CurveSegGPU
	curveTableEpoch uint64
	sharedCurveOff  uint16
	hasCurveTable   bool
	resources       gpu.Resources
	layoutW         float32
	layoutH         float32
	scale           float32
	clearColor      [4]float32
	opaque          bool
	accessFocus     uint64
	dirtyApplied    bool
	pendingLocalDmg []localDamageRec
	pendingWorldDmg []geom.RectF
}

func (st *SceneStore) ensureInit() {
	if st.byID == nil {
		st.byID = make(map[SegmentID]*storeSeg, 64)
		st.metricMap = make(map[scene.GlyphMetric]uint16, 256)
		st.pendingLocalDmg = make([]localDamageRec, 0, 16)
		st.pendingWorldDmg = make([]geom.RectF, 0, 16)
	}
}

func (st *SceneStore) allocSeg(id SegmentID) *storeSeg {
	if n := len(st.freeSegs); n > 0 {
		seg := st.freeSegs[n-1]
		st.freeSegs = st.freeSegs[:n-1]
		*seg = storeSeg{
			id: id, items: seg.items[:0], bounds: seg.bounds[:0], params: seg.params[:0],
			transforms: seg.transforms[:0], xfNodes: seg.xfNodes[:0], clips: seg.clips[:0], glyphs: seg.glyphs[:0],
			metrics: seg.metrics[:0], brushes: seg.brushes[:0], gradStops: seg.gradStops[:0], customBindings: seg.customBindings[:0],
			curveShapes: seg.curveShapes[:0], curveBands: seg.curveBands[:0], curveIdxs: seg.curveIdxs[:0], curveSegs: seg.curveSegs[:0],
			spans: seg.spans[:0], layerOps: seg.layerOps[:0], hits: seg.hits[:0], dropTargets: seg.dropTargets[:0],
			binds: seg.binds[:0], access: seg.access[:0], accessGeos: seg.accessGeos[:0], layerGeos: seg.layerGeos[:0], anchors: seg.anchors[:0],
			viewports: seg.viewports[:0], comps: seg.comps[:0], overlays: seg.overlays[:0],
			drvOv: seg.drvOv[:0], devNodes: seg.devNodes[:0],
		}
		return seg
	}
	return &storeSeg{id: id}
}

func (st *SceneStore) freeSeg(seg *storeSeg) {
	if seg != nil && len(st.freeSegs) < 256 {
		st.freeSegs = append(st.freeSegs, seg)
	}
}

func (st *SceneStore) resetAll() {
	for id, seg := range st.byID {
		delete(st.byID, id)
		st.freeSeg(seg)
	}
	st.order = st.order[:0]
}

// CommitResult summarizes an L1 SceneStore.Apply step.
type CommitResult struct {
	AnyChange           bool
	FullMaterialize     bool
	StructuralBindsDiff bool
	HitsChanged         bool
	DropTargetsChanged  bool
	AccessChanged       bool
}

// Apply merges batch into SceneStore, patching work and snap in-place when possible
// or re-materializing ordered pools when layout order, resources, or segment capacities change.
func (st *SceneStore) Apply(batch *CommitBatch, work *scene.GPUScene, snap *FrameSnapshot, hitIdx *hit.Index, access *AccessSync, dirty *DirtyGrid) CommitResult {
	return st.ApplyBatch(batch, work, snap, hitIdx, access, dirty, false)
}

// ApplyBatch merges batch into SceneStore; when accumulate is true, previously recorded
// Dirty*Ranges, FullPoolDirty, and pendingLocalDmg from earlier batches in the same frame are preserved.
func (st *SceneStore) ApplyBatch(batch *CommitBatch, work *scene.GPUScene, snap *FrameSnapshot, hitIdx *hit.Index, access *AccessSync, dirty *DirtyGrid, accumulate bool) CommitResult {
	var res CommitResult
	if batch == nil || work == nil || snap == nil {
		return res
	}
	st.ensureInit()
	if !accumulate {
		st.pendingLocalDmg = st.pendingLocalDmg[:0]
		st.pendingWorldDmg = st.pendingWorldDmg[:0]
	}

	orderSame := !batch.FullReplace && len(st.order) > 0 && len(batch.Deletes) == 0 && work.StoreVersion != 0
	if orderSame && len(batch.Order) > 0 {
		if len(batch.Order) != len(st.order) {
			orderSame = false
		} else {
			for i, oe := range batch.Order {
				seg := st.byID[oe.ID]
				if oe.ID != st.order[i] || seg == nil || oe.DX != seg.offsetX || oe.DY != seg.offsetY || oe.BaseXF != seg.globalBaseXF || oe.BaseClip != seg.globalBaseClip {
					orderSame = false
					break
				}
			}
		}
	}
	sharedSame := true
	if batch.HasSharedXFs {
		sharedSame = slices.Equal(st.sharedXFs, batch.Transforms) && slices.Equal(st.sharedXFNodes, batch.TransformNodes) && slices.Equal(st.sharedClips, batch.Clips)
	}
	curveSame := true
	if batch.HasCurveTable {
		if batch.CurveTableEpoch != 0 && st.curveTableEpoch != 0 {
			curveSame = st.hasCurveTable && batch.CurveTableEpoch == st.curveTableEpoch
		} else {
			curveSame = st.hasCurveTable &&
				slices.Equal(st.curveShapes, batch.CurveShapes) &&
				slices.Equal(st.curveBands, batch.CurveBands) &&
				slices.Equal(st.curveIndices, batch.CurveIndices) &&
				slices.Equal(st.curveSegs, batch.CurveSegs)
		}
	}
	needMaterialize := !orderSame || !sharedSame || !curveSame

	if batch.HasCurveTable {
		if !curveSame {
			st.curveShapes = append(st.curveShapes[:0], batch.CurveShapes...)
			st.curveBands = append(st.curveBands[:0], batch.CurveBands...)
			st.curveIndices = append(st.curveIndices[:0], batch.CurveIndices...)
			st.curveSegs = append(st.curveSegs[:0], batch.CurveSegs...)
		}
		st.curveTableEpoch = batch.CurveTableEpoch
		st.hasCurveTable = len(st.curveShapes) > 0
	} else if batch.FullReplace {
		st.hasCurveTable = false
		st.curveTableEpoch = 0
	}
	if batch.HasSharedXFs {
		st.sharedXFs = append(st.sharedXFs[:0], batch.Transforms...)
		st.sharedXFNodes = append(st.sharedXFNodes[:0], batch.TransformNodes...)
		st.sharedClips = append(st.sharedClips[:0], batch.Clips...)
	} else if batch.FullReplace {
		st.sharedXFs = st.sharedXFs[:0]
		st.sharedXFNodes = st.sharedXFNodes[:0]
		st.sharedClips = st.sharedClips[:0]
	}
	if batch.HasAccessFocus {
		st.accessFocus = batch.AccessFocus
	}
	if batch.LayoutWidth > 0 {
		st.layoutW = batch.LayoutWidth
	}
	if batch.LayoutHeight > 0 {
		st.layoutH = batch.LayoutHeight
	}
	if batch.Scale > 0 {
		st.scale = batch.Scale
	}
	if batch.FullReplace || len(st.order) == 0 {
		st.clearColor = batch.ClearColor
		st.opaque = batch.Opaque
		if batch.Resources != (gpu.Resources{}) {
			st.resources = batch.Resources
		}
	} else if batch.Resources != (gpu.Resources{}) {
		st.resources = batch.Resources
	}

	if batch.FullReplace {
		st.resetAll()
		for i := range batch.Deltas {
			d := &batch.Deltas[i]
			if d.Delete || d.ID == 0 {
				continue
			}
			seg := st.allocSeg(d.ID)
			seg.copyFromDelta(d)
			st.byID[d.ID] = seg
		}
		if len(batch.Order) > 0 {
			for _, oe := range batch.Order {
				if seg := st.byID[oe.ID]; seg != nil {
					seg.offsetX, seg.offsetY = oe.DX, oe.DY
					seg.globalBaseXF, seg.globalBaseClip = oe.BaseXF, oe.BaseClip
					st.order = append(st.order, oe.ID)
				}
			}
		} else {
			for i := range batch.Deltas {
				d := &batch.Deltas[i]
				if !d.Delete && d.ID != 0 {
					if seg := st.byID[d.ID]; seg != nil {
						seg.globalBaseXF, seg.globalBaseClip = d.BaseXF, d.BaseClip
					}
					st.order = append(st.order, d.ID)
				}
			}
		}
		st.materializeFrom(0, batch.Gen, work, snap, hitIdx, access, dirty, batch, false)
		res.AnyChange, res.FullMaterialize, res.StructuralBindsDiff, res.HitsChanged, res.DropTargetsChanged, res.AccessChanged = true, true, true, true, true, true
		return res
	}

	for _, id := range batch.Deletes {
		if seg := st.byID[id]; seg != nil {
			if !batch.FullDamage && batch.HasExplicitDamage && seg.inOrder {
				st.recordWorkRangeDamage(work, seg.itemStart, seg.itemEnd)
			}
			delete(st.byID, id)
			st.freeSeg(seg)
			needMaterialize = true
		}
	}

	var accessChanged, hitsChanged, dropsChanged, bindsChanged bool
	pendingNewMetrics := 0
	for i := range batch.Deltas {
		d := &batch.Deltas[i]
		if d.ID == 0 {
			continue
		}
		pendingNewMetrics += len(d.GlyphMetrics)
		if d.Delete {
			if seg := st.byID[d.ID]; seg != nil {
				if !batch.FullDamage && batch.HasExplicitDamage && seg.inOrder {
					st.recordWorkRangeDamage(work, seg.itemStart, seg.itemEnd)
				}
				delete(st.byID, d.ID)
				st.freeSeg(seg)
				needMaterialize = true
			}
			continue
		}
		seg := st.byID[d.ID]
		if seg == nil {
			seg = st.allocSeg(d.ID)
			st.byID[d.ID] = seg
			needMaterialize = true
			if len(d.AccessNodes) > 0 {
				accessChanged = true
			}
			if len(d.Hits) > 0 {
				hitsChanged = true
			}
			if len(d.DropTargets) > 0 {
				dropsChanged = true
			}
			if len(d.ChannelBinds) > 0 {
				bindsChanged = true
			}
		} else {
			if seg.inOrder {
				recordItemDmg := !batch.FullDamage && batch.HasExplicitDamage && len(d.LocalDamage) == 0
				ic, gc := st.collectSegItemDamage(work, seg, d, recordItemDmg)
				seg.itemsChanged, seg.glyphsChanged = ic, gc
				canPatch := st.canPatchInPlace(seg, d)
				seg.touchedInBatch = true
				seg.canPrefixPatch = canPatch
				if !canPatch {
					seg.needsHeadroom = true
					needMaterialize = true
				}
			}
			if len(seg.access) != len(d.AccessNodes) {
				accessChanged = true
			}
			if len(seg.hits) > 0 || len(d.Hits) > 0 {
				hitsChanged = true
			}
			if len(seg.dropTargets) > 0 || len(d.DropTargets) > 0 {
				dropsChanged = true
			}
			if len(seg.binds) > 0 || len(d.ChannelBinds) > 0 {
				bindsChanged = true
			}
		}
		seg.copyFromDelta(d)
	}

	forceMetricCompact := len(work.GlyphMetrics) >= 60000 || len(work.GlyphMetrics)+pendingNewMetrics >= 65500
	if forceMetricCompact && len(st.order) > 0 {
		needMaterialize = true
	}

	if needMaterialize {
		prefixLen := 0
		if !batch.FullReplace && !forceMetricCompact && work.StoreVersion != 0 && sharedSame && curveSame && len(st.order) > 0 {
			switch {
			case len(batch.Order) > 0:
				limit := min(len(st.order), len(batch.Order))
				for prefixLen < limit {
					oe := batch.Order[prefixLen]
					if oe.ID != st.order[prefixLen] {
						break
					}
					seg := st.byID[oe.ID]
					if seg == nil || !seg.inOrder || !seg.endCursorsValid || oe.DX != seg.offsetX || oe.DY != seg.offsetY ||
						oe.BaseXF != seg.globalBaseXF || oe.BaseClip != seg.globalBaseClip ||
						(seg.touchedInBatch && !seg.canPrefixPatch) {
						break
					}
					prefixLen++
				}
			case len(batch.Deletes) > 0:
				for prefixLen < len(st.order) {
					seg := st.byID[st.order[prefixLen]]
					if seg == nil || !seg.inOrder || !seg.endCursorsValid || (seg.touchedInBatch && !seg.canPrefixPatch) {
						break
					}
					prefixLen++
				}
			default:
				for prefixLen < len(st.order) {
					seg := st.byID[st.order[prefixLen]]
					if seg == nil || !seg.inOrder || !seg.endCursorsValid || (seg.touchedInBatch && !seg.canPrefixPatch) {
						break
					}
					prefixLen++
				}
			}
		}

		st.oldOrderScratch = append(st.oldOrderScratch[:0], st.order...)
		if len(batch.Order) > 0 {
			newOrder := st.order[:0]
			for _, oe := range batch.Order {
				if seg := st.byID[oe.ID]; seg != nil {
					seg.inNewOrder = true
					seg.tailMoved = oe.DX != seg.offsetX || oe.DY != seg.offsetY || oe.BaseXF != seg.globalBaseXF || oe.BaseClip != seg.globalBaseClip
					seg.offsetX, seg.offsetY = oe.DX, oe.DY
					seg.globalBaseXF, seg.globalBaseClip = oe.BaseXF, oe.BaseClip
					newOrder = append(newOrder, oe.ID)
				}
			}
			st.order = newOrder
		} else {
			if len(batch.Deletes) > 0 {
				kept := st.order[:0]
				for _, id := range st.order {
					if st.byID[id] != nil {
						kept = append(kept, id)
					}
				}
				st.order = kept
			}
			for _, id := range st.order {
				if seg := st.byID[id]; seg != nil {
					seg.inNewOrder = true
					seg.tailMoved = false
				}
			}
		}
		if prefixLen > len(st.order) {
			prefixLen = len(st.order)
		}
		bindsDiff, hitsDiff, dropsDiff, accessDiff := st.materializeFrom(prefixLen, batch.Gen, work, snap, hitIdx, access, dirty, batch, accumulate)
		for i := range batch.Deltas {
			if seg := st.byID[batch.Deltas[i].ID]; seg != nil {
				seg.touchedInBatch = false
				seg.canPrefixPatch = false
			}
		}
		for _, id := range st.oldOrderScratch {
			if seg := st.byID[id]; seg != nil {
				seg.inNewOrder = false
				seg.tailMoved = false
				seg.wasInOrderBefore = false
			}
		}
		for _, id := range st.order {
			if seg := st.byID[id]; seg != nil {
				seg.inNewOrder = false
				seg.tailMoved = false
				seg.wasInOrderBefore = false
			}
		}
		res.AnyChange = true
		res.FullMaterialize = prefixLen == 0
		res.StructuralBindsDiff = prefixLen == 0 || bindsDiff || len(st.order) != len(st.oldOrderScratch) || len(st.order) > prefixLen
		res.HitsChanged = hitsDiff || (prefixLen == 0 && len(snap.Hits) > 0) || hitsChanged || len(st.order) != len(st.oldOrderScratch)
		res.DropTargetsChanged = dropsDiff || prefixLen == 0 || dropsChanged || len(st.order) != len(st.oldOrderScratch)
		res.AccessChanged = accessDiff || (prefixLen == 0 && len(snap.AccessNodes) > 0) || accessChanged || len(st.order) != len(st.oldOrderScratch)
		return res
	}
	for i := range batch.Deltas {
		if seg := st.byID[batch.Deltas[i].ID]; seg != nil {
			seg.touchedInBatch = false
			seg.canPrefixPatch = false
		}
	}

	// Lock-free in-place patch fast path: mutate only dirty segment slot ranges.
	if !accumulate {
		work.DirtyItemRanges = work.DirtyItemRanges[:0]
		work.DirtyGlyphRanges = work.DirtyGlyphRanges[:0]
		work.DirtyParamRanges = work.DirtyParamRanges[:0]
		work.FullPoolDirty = false
		work.Patches = work.Patches[:0]
	}
	snap.SnapGen = batch.Gen
	work.SnapGen = batch.Gen
	work.LayoutWidth = st.layoutW
	work.LayoutHeight = st.layoutH
	work.Scale = max(st.scale, 1)
	snap.Resources = st.resources
	hitsChanged = false
	dropsChanged = false
	bindsChanged = false
	if batch.HasAccessFocus && snap.AccessFocus != st.accessFocus {
		snap.AccessFocus = st.accessFocus
		accessChanged = true
	}

	for i := range batch.Deltas {
		d := &batch.Deltas[i]
		if d.Delete || d.ID == 0 {
			continue
		}
		seg := st.byID[d.ID]
		if seg == nil || !seg.inOrder {
			continue
		}
		bindsDiff, hitsDiff, dropsDiff, accessDiff := st.patchSegmentInPlace(seg, work, snap)
		bindsChanged = bindsChanged || bindsDiff
		hitsChanged = hitsChanged || hitsDiff
		dropsChanged = dropsChanged || dropsDiff
		accessChanged = accessChanged || accessDiff
	}

	st.version++
	work.StoreVersion = st.version
	work.CurveVersion = st.curveVersion
	work.MetricVersion = st.metricVersion
	work.BrushVersion = st.brushVersion

	if dirty != nil {
		if !batch.HasExplicitDamage || batch.FullDamage {
			dirty.MarkFull()
		} else {
			for _, dr := range batch.DamageRects {
				dirty.MarkRect(dr)
			}
		}
	}
	if hitsChanged && hitIdx != nil {
		hitIdx.Load(snap.Hits)
	}
	if accessChanged && access != nil {
		st.rebuildAccess(snap, access)
	}
	res.AnyChange = len(batch.Deltas) > 0 || batch.FullDamage
	res.StructuralBindsDiff = bindsChanged
	res.HitsChanged = hitsChanged
	res.DropTargetsChanged = dropsChanged
	res.AccessChanged = accessChanged
	return res
}

// recordWorkRangeDamage projects the current world bounds of work.Items[start:end] into pendingWorldDmg
// BEFORE work.Transforms or segment mappings are mutated.
func (st *SceneStore) recordWorkRangeDamage(work *scene.GPUScene, start, end uint32) {
	if work == nil || end <= start {
		return
	}
	lim := min(int(end), min(len(work.Items), len(work.Bounds)))
	for i := int(start); i < lim; i++ {
		b := &work.Bounds[i]
		if b.LX1 <= b.LX0 || b.LY1 <= b.LY0 {
			continue
		}
		xf, _ := scene.UnpackXFFlags(work.Items[i].XFFlags)
		lr := cullBoundsRect(b)
		if int(xf) < len(work.Transforms) {
			if sr, ok := scene.ProjectRectH(work.Transforms[xf], lr); ok {
				if sr.W > 0 && sr.H > 0 {
					st.pendingWorldDmg = append(st.pendingWorldDmg, sr)
				}
				continue
			}
		}
		st.pendingWorldDmg = append(st.pendingWorldDmg, lr)
	}
}

func (st *SceneStore) recordLocalRangeDamage(work *scene.GPUScene, start, end uint32) {
	if work == nil || end <= start {
		return
	}
	lim := min(int(end), min(len(work.Items), len(work.Bounds)))
	for i := int(start); i < lim; i++ {
		b := &work.Bounds[i]
		if b.LX1 <= b.LX0 || b.LY1 <= b.LY0 {
			continue
		}
		xf, _ := scene.UnpackXFFlags(work.Items[i].XFFlags)
		st.pendingLocalDmg = append(st.pendingLocalDmg, localDamageRec{xfIdx: xf, rect: cullBoundsRect(b)})
	}
}

// MarkLocalDamage projects L1-derived item damage and explicit L2 LocalDamage through live transforms into dirty.
func (st *SceneStore) MarkLocalDamage(batch *CommitBatch, work *scene.GPUScene, dirty *DirtyGrid) {
	if st == nil || work == nil || dirty == nil {
		return
	}
	markRectXF := func(xfIdx uint16, lr geom.RectF) {
		if lr.W <= 0 || lr.H <= 0 {
			return
		}
		if int(xfIdx) < len(work.Transforms) {
			if sr, ok := scene.ProjectRectH(work.Transforms[xfIdx], lr); ok {
				dirty.MarkRect(sr)
			}
			return
		}
		dirty.MarkRect(lr)
	}
	if batch != nil && batch.HasExplicitDamage && !batch.FullDamage {
		for _, wr := range st.pendingWorldDmg {
			if wr.W > 0 && wr.H > 0 {
				dirty.MarkRect(wr)
			}
		}
		for _, rec := range st.pendingLocalDmg {
			markRectXF(rec.xfIdx, rec.rect)
		}
	}
	st.pendingWorldDmg = st.pendingWorldDmg[:0]
	st.pendingLocalDmg = st.pendingLocalDmg[:0]
	if batch == nil || !batch.HasExplicitDamage || batch.FullDamage {
		return
	}
	for i := range batch.Deltas {
		d := &batch.Deltas[i]
		if d.Delete || d.ID == 0 || len(d.LocalDamage) == 0 {
			continue
		}
		xfIdx := d.BaseXF
		if seg := st.byID[d.ID]; seg != nil {
			xfIdx = segEffectiveBaseXF(seg)
		}
		for _, lr := range d.LocalDamage {
			markRectXF(xfIdx, lr)
		}
	}
}

func segEffectiveBaseXF(seg *storeSeg) uint16 {
	if seg.offsetXF != 0 {
		return seg.offsetXF
	}
	return seg.globalBaseXF
}

func maxItemRadius(it *scene.Item) float32 {
	if _, fl := scene.UnpackXFFlags(it.XFFlags); fl&scene.FlagRadii4Packed != 0 {
		bits := math.Float32bits(it.Extra0)
		return float32(max(max(bits&0xff, (bits>>8)&0xff), max((bits>>16)&0xff, (bits>>24)&0xff)))
	}
	return max(it.Extra0, 0)
}

func rectHeightDiffStrip(oldIt, newIt *scene.Item, oldB, newB *scene.CullBounds) (geom.RectF, bool) {
	kind, _, _ := scene.UnpackItemKind(oldIt.Kind)
	if kind != scene.KindRect || oldIt.Kind != newIt.Kind || oldIt.XFFlags != newIt.XFFlags ||
		oldIt.ClipIdx != newIt.ClipIdx || oldIt.Color0 != newIt.Color0 || oldIt.Param != newIt.Param || oldIt.Extra0 != newIt.Extra0 ||
		oldIt.Geom[0] != newIt.Geom[0] || oldIt.Geom[1] != newIt.Geom[1] || oldIt.Geom[2] != newIt.Geom[2] || oldIt.Geom[3] == newIt.Geom[3] ||
		oldIt.Geom[2] <= 0 || oldIt.Geom[3] <= 0 || newIt.Geom[3] <= 0 ||
		oldB.SpanID != newB.SpanID || oldB.PSOBucket != newB.PSOBucket {
		return geom.RectF{}, false
	}
	pad := float64(maxItemRadius(oldIt) + max(oldIt.Param[0], 0) + 2)
	y0 := float64(oldIt.Geom[1]+min(oldIt.Geom[3], newIt.Geom[3])) - pad
	y1 := float64(oldIt.Geom[1]+max(oldIt.Geom[3], newIt.Geom[3])) + pad
	return geom.RectF{X: float64(oldIt.Geom[0]) - pad, Y: y0, W: float64(oldIt.Geom[2]) + 2*pad, H: max(y1-y0, 0)}, true
}

func cullBoundsRect(b *scene.CullBounds) geom.RectF {
	return geom.RectF{X: float64(b.LX0), Y: float64(b.LY0), W: float64(b.LX1 - b.LX0), H: float64(b.LY1 - b.LY0)}
}

func (st *SceneStore) collectSegItemDamage(work *scene.GPUScene, seg *storeSeg, d *SegmentDelta, recordDamage bool) (itemsChanged, glyphsChanged bool) {
	glyphsChanged = !slices.Equal(seg.glyphs, d.Glyphs) || !slices.Equal(seg.metrics, d.GlyphMetrics)
	paramsDiff := (len(seg.params) > 0 || len(d.Params) > 0) && !slices.Equal(seg.params, d.Params)
	brushesDiff := (len(seg.brushes) > 0 || len(d.Brushes) > 0 || len(seg.gradStops) > 0 || len(d.GradStops) > 0) &&
		(!slices.Equal(seg.brushes, d.Brushes) || !slices.Equal(seg.gradStops, d.GradStops))

	itemPayloadDiff := func(it *scene.Item) bool {
		kind, pid, _ := scene.UnpackItemKind(it.Kind)
		return (glyphsChanged && (kind == scene.KindGlyphRun || kind == scene.KindGlyph)) ||
			(brushesDiff && kind == scene.KindGradient) ||
			(paramsDiff && pid != 0)
	}
	effBaseXF := segEffectiveBaseXF(seg)
	resolveOldXF := func(xfFlags uint32) uint16 {
		raw, _ := scene.UnpackXFFlags(xfFlags)
		return rebaseSegXF(raw, seg.baseXF, effBaseXF, seg.xfOff, seg.xfStart)
	}
	resolveNewXF := func(xfFlags uint32) uint16 {
		raw, _ := scene.UnpackXFFlags(xfFlags)
		return rebaseSegXF(raw, d.BaseXF, effBaseXF, seg.xfOff, d.XFStart)
	}
	addOldWorldDmg := func(xf uint16, r geom.RectF) {
		if !recordDamage || r.W <= 0 || r.H <= 0 {
			return
		}
		if work != nil && int(xf) < len(work.Transforms) {
			if sr, ok := scene.ProjectRectH(work.Transforms[xf], r); ok {
				if sr.W > 0 && sr.H > 0 {
					st.pendingWorldDmg = append(st.pendingWorldDmg, sr)
				}
				return
			}
		}
		st.pendingWorldDmg = append(st.pendingWorldDmg, r)
	}
	addDmg := func(xf uint16, r geom.RectF) {
		if recordDamage && r.W > 0 && r.H > 0 {
			st.pendingLocalDmg = append(st.pendingLocalDmg, localDamageRec{xfIdx: xf, rect: r})
		}
	}

	oldN, newN := len(seg.items), len(d.Items)
	if oldN == newN && oldN == len(seg.bounds) && newN == len(d.Bounds) {
		for i := range oldN {
			oi, ni := &seg.items[i], &d.Items[i]
			ob, nb := &seg.bounds[i], &d.Bounds[i]
			pDiff := itemPayloadDiff(ni)
			if *oi == *ni && *ob == *nb && !pDiff {
				continue
			}
			itemsChanged = true
			if !pDiff {
				if strip, ok := rectHeightDiffStrip(oi, ni, ob, nb); ok {
					addDmg(resolveNewXF(ni.XFFlags), strip)
					continue
				}
			}
			addOldWorldDmg(resolveOldXF(oi.XFFlags), cullBoundsRect(ob))
			addDmg(resolveNewXF(ni.XFFlags), cullBoundsRect(nb))
		}
		return itemsChanged, glyphsChanged
	}

	itemsChanged = true
	prefix := 0
	for prefix < oldN && prefix < newN && prefix < len(seg.bounds) && prefix < len(d.Bounds) &&
		seg.items[prefix] == d.Items[prefix] && seg.bounds[prefix] == d.Bounds[prefix] && !itemPayloadDiff(&d.Items[prefix]) {
		prefix++
	}
	oldEnd, newEnd := oldN, newN
	for oldEnd > prefix && newEnd > prefix && oldEnd-1 < len(seg.bounds) && newEnd-1 < len(d.Bounds) &&
		seg.items[oldEnd-1] == d.Items[newEnd-1] && seg.bounds[oldEnd-1] == d.Bounds[newEnd-1] && !itemPayloadDiff(&d.Items[newEnd-1]) {
		oldEnd--
		newEnd--
	}
	for i := prefix; i < oldEnd && i < len(seg.bounds); i++ {
		addOldWorldDmg(resolveOldXF(seg.items[i].XFFlags), cullBoundsRect(&seg.bounds[i]))
	}
	for i := prefix; i < newEnd && i < len(d.Bounds); i++ {
		addDmg(resolveNewXF(d.Items[i].XFFlags), cullBoundsRect(&d.Bounds[i]))
	}
	return itemsChanged, glyphsChanged
}

func (st *SceneStore) canPatchInPlace(seg *storeSeg, d *SegmentDelta) bool {
	if !seg.inOrder ||
		seg.devOn != d.DevOn ||
		len(d.Items) > int(seg.itemCap) ||
		len(d.Glyphs) > int(seg.glyphCap) ||
		len(d.Params) > int(seg.paramCap) ||
		len(d.Brushes) > int(seg.brushCap) ||
		len(d.GradStops) > int(seg.stopCap) ||
		len(d.CustomBindings) != len(seg.customBindings) ||
		len(d.CurveShapes) != len(seg.curveShapes) ||
		len(d.CurveSegs) != len(seg.curveSegs) ||
		len(d.Transforms) != len(seg.transforms) ||
		len(d.Clips) != len(seg.clips) ||
		len(d.LayerOps) != len(seg.layerOps) ||
		len(d.Spans) != len(seg.spans) ||
		len(d.ChannelBinds) != int(seg.bindCount) ||
		len(d.Hits) != int(seg.hitCount) ||
		len(d.DropTargets) != int(seg.dropCount) ||
		len(d.AccessNodes) != int(seg.accessCount) ||
		!slices.Equal(d.Anchors, seg.anchors) ||
		len(d.Viewports) != int(seg.vpCount) ||
		!slices.Equal(d.CompositorLayers, seg.comps) ||
		!slices.Equal(d.OverlayLayers, seg.overlays) ||
		len(d.DriverOverlays) > 0 || len(seg.drvOv) > 0 ||
		seg.hasLayerOp || d.HasLayerOp ||
		len(d.Transforms) > 0 || len(d.Clips) > 0 {
		return false
	}
	return (d.Standalone || d.BaseXF == seg.baseXF || d.BaseXF == seg.globalBaseXF) &&
		(d.Standalone || d.BaseClip == seg.baseClip || d.BaseClip == seg.globalBaseClip)
}

func (st *SceneStore) patchSegmentInPlace(seg *storeSeg, work *scene.GPUScene, snap *FrameSnapshot) (bindsChanged, hitsChanged, dropsChanged, accessChanged bool) {
	if n := len(seg.params); n > 0 && int(seg.paramStartPool)+n <= len(work.Params) {
		copy(work.Params[seg.paramStartPool:seg.paramStartPool+uint32(n)], seg.params)
		work.DirtyParamRanges = append(work.DirtyParamRanges, scene.PoolRange{Start: seg.paramStartPool, Count: uint32(n)})
	}
	if n := len(seg.gradStops); n > 0 && int(seg.stopStartPool)+n <= len(work.GradStops) {
		copy(work.GradStops[seg.stopStartPool:seg.stopStartPool+uint32(n)], seg.gradStops)
		st.brushVersion++
	}
	if n := len(seg.customBindings); n > 0 && int(seg.customBindOff)+n <= len(work.CustomBindings) {
		dstCB := work.CustomBindings[seg.customBindOff : seg.customBindOff+uint16(n)]
		if !slices.Equal(dstCB, seg.customBindings) {
			copy(dstCB, seg.customBindings)
			work.FullPoolDirty = true
		}
	}
	if n := len(seg.brushes); n > 0 && int(seg.brushStartPool)+n <= len(work.Brushes) {
		dst := work.Brushes[seg.brushStartPool : seg.brushStartPool+uint32(n)]
		copy(dst, seg.brushes)
		for i := range dst {
			if dst[i].Flags&scene.BrushFlagMultiStop != 0 && len(seg.gradStops) > 0 {
				oldStop := uint32((dst[i].Flags >> 8) & 0xFFFF)
				dst[i].Flags = scene.PackMultiStopBrushFlags(dst[i].Flags, uint16(seg.stopStartPool+(oldStop-seg.stopStart)), uint8(dst[i].Flags>>24))
			}
		}
		st.brushVersion++
	}

	if seg.glyphsChanged && len(seg.glyphs) > 0 && int(seg.glyphStartPool)+len(seg.glyphs) <= len(work.Glyphs) {
		if len(seg.metrics) > 0 {
			if cap(st.metricRemap) < len(seg.metrics) {
				st.metricRemap = make([]uint16, len(seg.metrics))
			} else {
				st.metricRemap = st.metricRemap[:len(seg.metrics)]
			}
			for i, m := range seg.metrics {
				st.metricRemap[i] = st.internMetric(work, m)
			}
		}
		dst := work.Glyphs[seg.glyphStartPool : seg.glyphStartPool+uint32(len(seg.glyphs))]
		copy(dst, seg.glyphs)
		for i := range dst {
			if int(dst[i].MetricIdx) < len(st.metricRemap) {
				dst[i].MetricIdx = st.metricRemap[dst[i].MetricIdx]
			}
		}
		work.DirtyGlyphRanges = append(work.DirtyGlyphRanges, scene.PoolRange{Start: seg.glyphStartPool, Count: uint32(len(seg.glyphs))})
	}

	if seg.itemCap > 0 && seg.itemsChanged && int(seg.itemStart+seg.itemCap) <= len(work.Items) {
		n := len(seg.items)
		dstItems := work.Items[seg.itemStart : seg.itemStart+seg.itemCap]
		dstBounds := work.Bounds[seg.itemStart : seg.itemStart+seg.itemCap]
		if n > 0 {
			copy(dstItems[:n], seg.items)
			copy(dstBounds[:n], seg.bounds)
			st.rebaseItemsRange(dstItems[:n], dstBounds[:n], seg, segEffectiveBaseXF(seg), seg.globalBaseClip, seg.activeSpan, 0, st.sharedCurveOff, false)
		}
		if n < int(seg.itemCap) {
			clear(dstItems[n:])
			clear(dstBounds[n:])
		}
		if seg.hasImages {
			work.SceneFlags |= scene.SceneFlagHasImages
		}
		if seg.hasCustom {
			work.SceneFlags |= scene.SceneFlagHasCustom
		}
		work.DirtyItemRanges = append(work.DirtyItemRanges, scene.PoolRange{Start: seg.itemStart, Count: seg.itemCap})
	}
	if seg.itemCap > 0 && seg.devOn && len(seg.devNodes) == len(seg.items) && int(seg.itemStart+seg.itemCap) <= len(snap.DevItemToNode) {
		n := len(seg.items)
		dstDev := snap.DevItemToNode[seg.itemStart : seg.itemStart+seg.itemCap]
		if n > 0 && (seg.itemsChanged || !slices.Equal(dstDev[:n], seg.devNodes)) {
			copy(dstDev[:n], seg.devNodes)
		}
		if n < int(seg.itemCap) && seg.itemsChanged {
			clear(dstDev[n:])
		}
	}

	if seg.hitCount > 0 && int(seg.hitStart+seg.hitCount) <= len(snap.Hits) {
		dstH := snap.Hits[seg.hitStart : seg.hitStart+seg.hitCount]
		effBaseXF := segEffectiveBaseXF(seg)
		for i := range seg.hits {
			h := seg.hits[i]
			h.XFIdx = rebaseSegXF(h.XFIdx, seg.baseXF, effBaseXF, seg.xfOff, seg.xfStart)
			h.ClipIdx = rebaseSegClip(h.ClipIdx, seg.baseClip, seg.globalBaseClip, seg.clipOff, seg.clipStart)
			if hitRegionDiff(&dstH[i], &h) {
				hitsChanged = true
			}
			dstH[i] = h
		}
	}
	if seg.dropCount > 0 && int(seg.dropStart+seg.dropCount) <= len(snap.DropTargets) {
		dstD := snap.DropTargets[seg.dropStart : seg.dropStart+seg.dropCount]
		for i := range seg.dropTargets {
			dt := seg.dropTargets[i]
			if !dropTargetDescEqual(&dstD[i], &dt) {
				dropsChanged = true
			}
			dstD[i] = dt
		}
	}

	if seg.bindCount > 0 && int(seg.bindStart+seg.bindCount) <= len(snap.ChannelBinds) {
		dstB := snap.ChannelBinds[seg.bindStart : seg.bindStart+seg.bindCount]
		for i := range seg.binds {
			cb := seg.binds[i]
			rebaseSegBind(&cb, seg)
			if dstB[i] != cb {
				dstB[i] = cb
				bindsChanged = true
			}
		}
	}
	if seg.accessCount > 0 && int(seg.accessStart+seg.accessCount) <= len(snap.AccessNodes) {
		dstA := snap.AccessNodes[seg.accessStart : seg.accessStart+seg.accessCount]
		for i := range seg.access {
			if !dstA[i].Equal(seg.access[i]) {
				dstA[i] = seg.access[i]
				accessChanged = true
			}
		}
		if len(seg.accessGeos) == len(seg.access) && int(seg.accessStart+seg.accessCount) <= len(snap.AccessGeos) {
			dstG := snap.AccessGeos[seg.accessStart : seg.accessStart+seg.accessCount]
			effBaseXF := segEffectiveBaseXF(seg)
			for i := range seg.accessGeos {
				g := seg.accessGeos[i]
				g.XFIdx = rebaseSegXF(g.XFIdx, seg.baseXF, effBaseXF, seg.xfOff, seg.xfStart)
				if dstG[i] != g {
					dstG[i] = g
					accessChanged = true
				}
			}
		}
	}
	if seg.vpCount > 0 && int(seg.vpStart+seg.vpCount) <= len(snap.Viewports) {
		copy(snap.Viewports[seg.vpStart:seg.vpStart+seg.vpCount], seg.viewports)
	}
	return bindsChanged, hitsChanged, dropsChanged, accessChanged
}

func (st *SceneStore) internMetric(work *scene.GPUScene, m scene.GlyphMetric) uint16 {
	if idx, ok := st.metricMap[m]; ok {
		return idx
	}
	if len(work.GlyphMetrics) >= 0xFFFF {
		return 0xFFFF
	}
	idx := uint16(len(work.GlyphMetrics))
	work.GlyphMetrics = append(work.GlyphMetrics, m)
	st.metricMap[m] = idx
	st.metricVersion++
	return idx
}

func rebaseSegXF(xf, baseXF, globalBaseXF, xfOff, xfStart uint16) uint16 {
	if xf == baseXF {
		return globalBaseXF
	}
	if xf < xfStart {
		return xf
	}
	return xfOff + (xf - xfStart)
}

func rebaseSegClip(clip, baseClip, globalBaseClip, clipOff, clipStart int32) int32 {
	if clip == scene.ClipNone {
		return scene.ClipNone
	}
	if clip == baseClip {
		return globalBaseClip
	}
	if clip < clipStart {
		return clip
	}
	return clipOff + (clip - clipStart)
}

func rebaseSegBind(cb *ChannelBind, seg *storeSeg) {
	effBaseXF := segEffectiveBaseXF(seg)
	switch cb.TargetKind {
	case TargetParamColor:
		cb.ItemSlot = seg.itemStart + (cb.ItemSlot - seg.itemStartOrig)
		if cb.TargetSlot != 0 && len(seg.params) > 0 {
			cb.TargetSlot = seg.paramStartPool + (cb.TargetSlot - seg.paramStart)
		}
		if cb.BaseParamID != 0 && len(seg.params) > 0 {
			cb.BaseParamID = scene.ParamID(seg.paramStartPool + (uint32(cb.BaseParamID) - seg.paramStart))
		}
	case TargetTransform2D, TargetTransform3D:
		cb.TargetSlot = uint32(rebaseSegXF(uint16(cb.TargetSlot), seg.baseXF, effBaseXF, seg.xfOff, seg.xfStart))
		if cb.ParentXF != 0 {
			cb.ParentXF = rebaseSegXF(cb.ParentXF, seg.baseXF, effBaseXF, seg.xfOff, seg.xfStart)
		}
	case TargetClipRect, TargetClipRadii:
		cb.TargetSlot = uint32(rebaseSegClip(int32(cb.TargetSlot), seg.baseClip, seg.globalBaseClip, seg.clipOff, seg.clipStart))
	case TargetParamScalar:
		if cb.TargetSlot != 0 && len(seg.params) > 0 {
			cb.TargetSlot = seg.paramStartPool + (cb.TargetSlot - seg.paramStart)
		}
	case TargetLayerOpacity:
		if len(seg.layerOps) > 0 {
			cb.TargetSlot = uint32(int32(seg.layerOpOff) + (int32(cb.TargetSlot) - seg.layerOpStart))
		}
	}
}

func (st *SceneStore) rebaseItemsRange(items []scene.Item, bounds []scene.CullBounds, seg *storeSeg, effBaseXF uint16, globalBaseClip int32, curSpan, spanOff uint32, sharedCurveOff uint16, hasMultiSpan bool) {
	for i := range items {
		it, bd := &items[i], &bounds[i]
		origSpan := bd.SpanID
		oldXF, fl := scene.UnpackXFFlags(it.XFFlags)
		newXF := rebaseSegXF(oldXF, seg.baseXF, effBaseXF, seg.xfOff, seg.xfStart)
		newXFFlags := scene.PackXFFlags(newXF, fl)
		it.XFFlags = newXFFlags
		it.ClipIdx = rebaseSegClip(it.ClipIdx, seg.baseClip, globalBaseClip, seg.clipOff, seg.clipStart)
		bd.XFFlags = newXFFlags
		if !hasMultiSpan || int32(origSpan) < seg.spanStart {
			bd.SpanID = curSpan
		} else {
			bd.SpanID = spanOff + (origSpan - uint32(seg.spanStart))
		}

		kind, pid, aux := scene.UnpackItemKind(it.Kind)
		if kind == scene.KindGlyphRun {
			oldG := math.Float32bits(it.Param[0])
			newG := seg.glyphStartPool + (oldG - seg.glyphStart)
			it.Param[0] = math.Float32frombits(newG)
			it.Geom[2] = float32(newG)
		} else if kind == scene.KindGradient {
			if pid != 0 && fl&scene.FlagParamColor == 0 && len(seg.brushes) > 0 && uint32(pid) >= seg.brushStart {
				pid = scene.ParamID(seg.brushStartPool + (uint32(pid) - seg.brushStart))
			}
		} else if kind == scene.KindCustom && len(seg.customBindings) > 0 {
			matID, bindID := scene.UnpackCustomRef(bd.PSOBucket)
			if bindID != 0 && bindID >= seg.customBindStart {
				bindID = seg.customBindOff + (bindID - seg.customBindStart)
				bd.PSOBucket = scene.PackCustomRef(matID, bindID)
			}
		} else if kind == scene.KindCurve {
			if aux == 0 && len(seg.curveShapes) > 0 {
				oldSID := math.Float32bits(it.Param[0])
				if oldSID >= seg.curveShapeStart {
					it.Param[0] = math.Float32frombits(seg.curveShapeOff + (oldSID - seg.curveShapeStart))
				}
			} else if aux == 1 && sharedCurveOff > 0 {
				oldSID := math.Float32bits(it.Param[0])
				it.Param[0] = math.Float32frombits(oldSID + uint32(sharedCurveOff))
			}
		}
		if kind != scene.KindImage && (kind != scene.KindGradient || fl&scene.FlagParamColor != 0) && pid != 0 && len(seg.params) > 0 && uint32(pid) >= seg.paramStart {
			pid = scene.ParamID(seg.paramStartPool + (uint32(pid) - seg.paramStart))
		}
		it.Kind = scene.PackItemKind(kind, pid, aux)
	}
}

func (st *SceneStore) materializeFrom(prefixLen int, gen uint64, work *scene.GPUScene, snap *FrameSnapshot, hitIdx *hit.Index, access *AccessSync, dirty *DirtyGrid, batch *CommitBatch, accumulate bool) (bindsChanged, hitsChanged, dropsChanged, accessChanged bool) {
	var prev *storeSeg
	if prefixLen > 0 && prefixLen <= len(st.order) {
		cand := st.byID[st.order[prefixLen-1]]
		if cand == nil || !cand.inOrder || !cand.endCursorsValid {
			prefixLen = 0
		} else {
			prev = cand
		}
	} else {
		prefixLen = 0
	}

	prevItemLen, prevGlyphLen, prevParamLen, prevCustomBindLen := len(work.Items), len(work.Glyphs), len(work.Params), len(work.CustomBindings)
	prevSharedCurveOff := st.sharedCurveOff
	if len(st.oldOrderScratch) > prefixLen {
		emitTailDmg := batch != nil && !batch.FullReplace && batch.HasExplicitDamage && !batch.FullDamage
		for _, id := range st.oldOrderScratch[prefixLen:] {
			if seg := st.byID[id]; seg != nil {
				seg.wasInOrderBefore = true
				if emitTailDmg && (!seg.inNewOrder || seg.tailMoved) {
					st.recordWorkRangeDamage(work, seg.itemStart, seg.itemEnd)
				}
			}
		}
	}
	curSpan := uint32(0)
	if prefixLen == 0 {
		work.Reset()
		clear(st.metricMap)
		work.SnapGen = gen
		work.LayoutWidth = st.layoutW
		work.LayoutHeight = st.layoutH
		work.Scale = max(st.scale, 1)
		work.ClearColor = st.clearColor
		work.FullPoolDirty = true

		// Reserved sentinel entries at slot 0, plus shared parent transforms/clips when provided.
		work.Params = append(work.Params, scene.ParamEntry{})
		snap.TransformNodes = snap.TransformNodes[:0]
		if len(st.sharedXFs) > 0 {
			work.Transforms = append(work.Transforms, st.sharedXFs...)
			if len(st.sharedXFNodes) == len(st.sharedXFs) {
				snap.TransformNodes = append(snap.TransformNodes, st.sharedXFNodes...)
			} else {
				for _, xf := range st.sharedXFs {
					snap.TransformNodes = append(snap.TransformNodes, TransformNodeFromGPU(xf, false))
				}
			}
		} else {
			work.Transforms = append(work.Transforms, scene.TransformGPUFrom2D(scene.Transform2D{1, 0, 0, 1, 0, 0}, work.Scale, false))
			snap.TransformNodes = append(snap.TransformNodes, TransformNode{Local2D: scene.IdentityTransform()})
		}
		if len(st.sharedClips) > 0 {
			work.Clips = append(work.Clips, st.sharedClips...)
		}
		for i := range work.Clips {
			if work.Clips[i].Flags&uint32(scene.ClipFlagAxisRect) != 0 {
				work.SceneFlags |= scene.SceneFlagHasAxisRectClips
				break
			}
		}
		work.Spans = append(work.Spans, scene.SpanDesc{LayerOpIdx: -1, DepthBiasPassA: true, Bounds: geom.RectF{W: float64(st.layoutW), H: float64(st.layoutH)}})
		st.curveVersion++
		st.metricVersion++
		st.brushVersion++

		st.sharedCurveOff = 0
		if st.hasCurveTable && len(st.curveShapes) > 1 {
			st.sharedCurveOff = mergeCurveTable(work, st.curveShapes, st.curveSegs, st.curveBands, st.curveIndices)
		}

		snap.SnapGen = gen
		snap.Opaque = st.opaque
		snap.Resources = st.resources
		snap.Hits = snap.Hits[:0]
		snap.DropTargets = snap.DropTargets[:0]
		snap.ChannelBinds = snap.ChannelBinds[:0]
		snap.AccessNodes = snap.AccessNodes[:0]
		snap.AccessGeos = snap.AccessGeos[:0]
		snap.LayerGeos = snap.LayerGeos[:0]
		snap.AccessFocus = st.accessFocus
		snap.DriverOverlays = snap.DriverOverlays[:0]
		snap.Viewports = snap.Viewports[:0]
		snap.DevItemToNode = snap.DevItemToNode[:0]

		for _, seg := range st.byID {
			if seg != nil {
				seg.inOrder = false
				seg.endCursorsValid = false
			}
		}
	} else {
		if !accumulate {
			work.DirtyItemRanges = work.DirtyItemRanges[:0]
			work.DirtyGlyphRanges = work.DirtyGlyphRanges[:0]
			work.DirtyParamRanges = work.DirtyParamRanges[:0]
			work.FullPoolDirty = false
			work.Patches = work.Patches[:0]
		}
		work.SnapGen = gen
		snap.SnapGen = gen
		work.LayoutWidth = st.layoutW
		work.LayoutHeight = st.layoutH
		work.Scale = max(st.scale, 1)
		snap.Opaque = st.opaque
		snap.Resources = st.resources
		if batch != nil && batch.HasAccessFocus && snap.AccessFocus != st.accessFocus {
			snap.AccessFocus = st.accessFocus
			accessChanged = true
		}
		for _, id := range st.order[:prefixLen] {
			if seg := st.byID[id]; seg != nil && seg.touchedInBatch {
				bDiff, hDiff, dDiff, aDiff := st.patchSegmentInPlace(seg, work, snap)
				bindsChanged = bindsChanged || bDiff
				hitsChanged = hitsChanged || hDiff
				dropsChanged = dropsChanged || dDiff
				accessChanged = accessChanged || aDiff
			}
		}
		if len(st.oldOrderScratch) > prefixLen {
			for _, id := range st.oldOrderScratch[prefixLen:] {
				if seg := st.byID[id]; seg != nil {
					seg.inOrder = false
					seg.endCursorsValid = false
				}
			}
			hitsChanged = hitsChanged || len(snap.Hits) != int(prev.hitEnd)
			dropsChanged = dropsChanged || len(snap.DropTargets) != int(prev.dropEnd)
			accessChanged = accessChanged || len(snap.AccessNodes) != int(prev.accessEnd)
			bindsChanged = bindsChanged || len(snap.ChannelBinds) != int(prev.bindEnd)
		}
		if len(work.Items) > int(prev.itemEnd) {
			clear(work.Items[prev.itemEnd:])
			clear(work.Bounds[prev.itemEnd:])
		}
		work.Transforms = work.Transforms[:prev.xfEnd]
		if int(prev.xfEnd) <= len(snap.TransformNodes) {
			snap.TransformNodes = snap.TransformNodes[:prev.xfEnd]
		}
		work.Clips = work.Clips[:prev.clipEnd]
		work.Params = work.Params[:prev.paramEnd]
		work.Glyphs = work.Glyphs[:prev.glyphEnd]
		work.Brushes = work.Brushes[:prev.brushEnd]
		work.GradStops = work.GradStops[:prev.stopEnd]
		work.CustomBindings = work.CustomBindings[:prev.customBindEnd]
		work.Items = work.Items[:prev.itemEnd]
		work.Bounds = work.Bounds[:prev.itemEnd]
		work.Spans = work.Spans[:prev.spanEnd]
		work.LayerOps = work.LayerOps[:prev.layerOpEnd]
		work.CurveShapes = work.CurveShapes[:prev.curveShapeEnd]
		work.CurveSegs = work.CurveSegs[:prev.curveSegEnd]
		work.CurveBands = work.CurveBands[:prev.curveBandEnd]
		work.CurveIndices = work.CurveIndices[:prev.curveIdxEnd]
		work.Anchors = work.Anchors[:prev.anchorEnd]
		work.CompositorLayers = work.CompositorLayers[:prev.compEnd]
		work.OverlayLayers = work.OverlayLayers[:prev.overlayEnd]
		work.SceneFlags = prev.endSceneFlags
		curSpan = prev.endCurSpan
		if int(curSpan) < len(work.Spans) {
			work.Spans[curSpan].ItemCount = uint32(len(work.Items)) - work.Spans[curSpan].FirstItem
		}
		snap.Hits = snap.Hits[:prev.hitEnd]
		snap.DropTargets = snap.DropTargets[:prev.dropEnd]
		snap.ChannelBinds = snap.ChannelBinds[:prev.bindEnd]
		snap.AccessNodes = snap.AccessNodes[:prev.accessEnd]
		if int(prev.accessEnd) <= len(snap.AccessGeos) {
			snap.AccessGeos = snap.AccessGeos[:prev.accessEnd]
		}
		if int(prev.layerGeoEnd) <= len(snap.LayerGeos) {
			snap.LayerGeos = snap.LayerGeos[:prev.layerGeoEnd]
		}
		snap.Viewports = snap.Viewports[:prev.vpEnd]
		snap.DriverOverlays = snap.DriverOverlays[:prev.drvOvEnd]
		snap.DevItemToNode = snap.DevItemToNode[:prev.devNodeEnd]
	}

	for _, id := range st.order[prefixLen:] {
		seg := st.byID[id]
		if seg == nil {
			continue
		}
		seg.inOrder = true
		seg.xfOff = uint16(len(work.Transforms))
		seg.clipOff = int32(len(work.Clips))
		seg.paramStartPool = uint32(len(work.Params))
		seg.glyphStartPool = uint32(len(work.Glyphs))
		seg.stopStartPool = uint32(len(work.GradStops))
		seg.itemStart = uint32(len(work.Items))
		seg.layerOpOff = uint32(len(work.LayerOps))
		seg.hitStart = uint32(len(snap.Hits))
		seg.dropStart = uint32(len(snap.DropTargets))
		seg.bindStart = uint32(len(snap.ChannelBinds))

		if seg.globalBaseXF >= uint16(len(work.Transforms)) {
			seg.globalBaseXF = 0
		}
		if seg.globalBaseClip >= int32(len(work.Clips)) {
			seg.globalBaseClip = scene.ClipNone
		}
		seg.offsetXF = 0
		effBaseXF := seg.globalBaseXF
		if seg.offsetX != 0 || seg.offsetY != 0 {
			seg.offsetXF = uint16(len(work.Transforms))
			offNode := TransformNode{
				Parent:  seg.globalBaseXF,
				Local2D: scene.Transform2D{1, 0, 0, 1, seg.offsetX, seg.offsetY},
			}
			parGPU := work.Transforms[seg.globalBaseXF]
			work.Transforms = append(work.Transforms, ComposeTransformGPU(parGPU, offNode, work.Scale, false))
			snap.TransformNodes = append(snap.TransformNodes, offNode)
			seg.xfOff = uint16(len(work.Transforms))
			effBaseXF = seg.offsetXF
		}

		if len(seg.transforms) > 0 {
			xfBase := len(work.Transforms)
			work.Transforms = append(work.Transforms, seg.transforms...)
			if len(seg.xfNodes) == len(seg.transforms) {
				snap.TransformNodes = append(snap.TransformNodes, seg.xfNodes...)
			} else {
				for _, xf := range seg.transforms {
					snap.TransformNodes = append(snap.TransformNodes, TransformNodeFromGPU(xf, false))
				}
			}
			for i := xfBase; i < len(work.Transforms); i++ {
				n := &snap.TransformNodes[i]
				n.Parent = rebaseSegXF(n.Parent, seg.baseXF, effBaseXF, seg.xfOff, seg.xfStart)
				if n.Parent != 0 && int(n.Parent) < len(work.Transforms) {
					work.Transforms[i] = ComposeTransformGPU(work.Transforms[n.Parent], *n, work.Scale, false)
				}
			}
		}
		if len(seg.clips) > 0 {
			cBase := len(work.Clips)
			work.Clips = append(work.Clips, seg.clips...)
			for i := cBase; i < len(work.Clips); i++ {
				work.Clips[i].ParentIdx = rebaseSegClip(work.Clips[i].ParentIdx, seg.baseClip, seg.globalBaseClip, seg.clipOff, seg.clipStart)
				work.Clips[i].XFIdx = uint32(rebaseSegXF(uint16(work.Clips[i].XFIdx), seg.baseXF, effBaseXF, seg.xfOff, seg.xfStart))
			}
		}

		pSlack := len(seg.params)
		if seg.needsHeadroom && pSlack > 0 {
			pSlack = max(pSlack*2, pSlack+2)
		}
		seg.paramCap = uint32(pSlack)
		work.Params = append(work.Params, seg.params...)
		for i := len(seg.params); i < pSlack; i++ {
			work.Params = append(work.Params, scene.ParamEntry{})
		}

		sSlack := len(seg.gradStops)
		if seg.needsHeadroom && sSlack > 0 {
			sSlack = max(sSlack*2, sSlack+4)
		}
		seg.stopCap = uint32(sSlack)
		work.GradStops = append(work.GradStops, seg.gradStops...)
		for i := len(seg.gradStops); i < sSlack; i++ {
			work.GradStops = append(work.GradStops, scene.GradientStopGPU{})
		}

		seg.customBindOff = 0
		if len(seg.customBindings) > 0 {
			if len(work.CustomBindings) == 0 {
				work.CustomBindings = append(work.CustomBindings, scene.CustomTexBinding{})
			}
			seg.customBindOff = uint16(len(work.CustomBindings))
			work.CustomBindings = append(work.CustomBindings, seg.customBindings...)
		}

		bSlack := len(seg.brushes)
		if seg.needsHeadroom && bSlack > 0 {
			bSlack = max(bSlack*2, bSlack+2)
		}
		seg.brushCap = uint32(bSlack)
		if len(seg.brushes) > 0 && len(work.Brushes) == 0 {
			work.Brushes = append(work.Brushes, scene.BrushGPU{})
		}
		seg.brushStartPool = uint32(len(work.Brushes))
		if len(seg.brushes) > 0 {
			bBase := len(work.Brushes)
			work.Brushes = append(work.Brushes, seg.brushes...)
			for i := bBase; i < len(work.Brushes); i++ {
				if work.Brushes[i].Flags&scene.BrushFlagMultiStop != 0 && len(seg.gradStops) > 0 {
					oldStop := uint32((work.Brushes[i].Flags >> 8) & 0xFFFF)
					work.Brushes[i].Flags = scene.PackMultiStopBrushFlags(work.Brushes[i].Flags, uint16(seg.stopStartPool+(oldStop-seg.stopStart)), uint8(work.Brushes[i].Flags>>24))
				}
			}
		}
		for i := len(seg.brushes); i < bSlack; i++ {
			work.Brushes = append(work.Brushes, scene.BrushGPU{})
		}

		gSlack := len(seg.glyphs)
		if seg.needsHeadroom && gSlack > 0 {
			gSlack = max(gSlack*2, gSlack+32)
		}
		seg.glyphCap = uint32(gSlack)
		if len(seg.metrics) > 0 {
			if cap(st.metricRemap) < len(seg.metrics) {
				st.metricRemap = make([]uint16, len(seg.metrics))
			} else {
				st.metricRemap = st.metricRemap[:len(seg.metrics)]
			}
			for i, m := range seg.metrics {
				st.metricRemap[i] = st.internMetric(work, m)
			}
		}
		if len(seg.glyphs) > 0 {
			gBase := len(work.Glyphs)
			work.Glyphs = append(work.Glyphs, seg.glyphs...)
			for i := gBase; i < len(work.Glyphs); i++ {
				if int(work.Glyphs[i].MetricIdx) < len(st.metricRemap) {
					work.Glyphs[i].MetricIdx = st.metricRemap[work.Glyphs[i].MetricIdx]
				}
			}
		}
		for i := len(seg.glyphs); i < gSlack; i++ {
			work.Glyphs = append(work.Glyphs, scene.GlyphInst{})
		}

		iSlack := len(seg.items)
		if seg.needsHeadroom && iSlack > 0 {
			iSlack = max(iSlack*2, iSlack+2)
		}
		seg.activeSpan = curSpan
		seg.curveShapeOff = 0
		if len(seg.curveShapes) > 0 {
			st.curveVersion++
			if len(work.CurveShapes) == 0 {
				work.CurveShapes = append(work.CurveShapes, scene.CurveShapeGPU{})
			}
			shOff := uint32(len(work.CurveShapes))
			segOff := uint32(len(work.CurveSegs))
			bandOff := uint32(len(work.CurveBands))
			idxOff := uint32(len(work.CurveIndices))
			seg.curveShapeOff = shOff
			work.CurveSegs = append(work.CurveSegs, seg.curveSegs...)
			for _, ci := range seg.curveIdxs {
				work.CurveIndices = append(work.CurveIndices, segOff+(ci-seg.curveSegStart))
			}
			for _, cb := range seg.curveBands {
				work.CurveBands = append(work.CurveBands, scene.CurveBandGPU{
					Start: idxOff + (cb.Start - seg.curveIndexStart),
					Count: cb.Count,
				})
			}
			for _, sh := range seg.curveShapes {
				sh.SegStart = segOff + (sh.SegStart - seg.curveSegStart)
				sh.HBandStart = bandOff + (sh.HBandStart - seg.curveBandStart)
				sh.VBandStart = bandOff + (sh.VBandStart - seg.curveBandStart)
				work.CurveShapes = append(work.CurveShapes, sh)
			}
		}

		hasMultiSpan := len(seg.spans) > 0 || len(seg.layerOps) > 0
		spanOff := uint32(len(work.Spans))
		seg.itemCap = uint32(iSlack)
		if len(seg.items) > 0 {
			iBase := len(work.Items)
			work.Items = append(work.Items, seg.items...)
			work.Bounds = append(work.Bounds, seg.bounds...)
			st.rebaseItemsRange(work.Items[iBase:iBase+len(seg.items)], work.Bounds[iBase:iBase+len(seg.items)], seg, effBaseXF, seg.globalBaseClip, curSpan, spanOff, 0, hasMultiSpan)
		}
		for i := len(seg.items); i < iSlack; i++ {
			work.Items = append(work.Items, scene.Item{})
			work.Bounds = append(work.Bounds, scene.CullBounds{})
		}
		if seg.hasImages {
			work.SceneFlags |= scene.SceneFlagHasImages
		}
		if seg.hasCustom {
			work.SceneFlags |= scene.SceneFlagHasCustom
		}

		if hasMultiSpan {
			opOff := int32(len(work.LayerOps))
			work.Spans = append(work.Spans, seg.spans...)
			for i := int(spanOff); i < len(work.Spans); i++ {
				sp := &work.Spans[i]
				sp.FirstItem = seg.itemStart + (sp.FirstItem - seg.itemStartOrig)
				if sp.LayerOpIdx >= 0 {
					sp.LayerOpIdx = opOff + (sp.LayerOpIdx - seg.layerOpStart)
				}
			}
			if int(spanOff) < len(work.Spans) && int(curSpan) < int(spanOff) && work.Spans[spanOff].FirstItem >= work.Spans[curSpan].FirstItem {
				work.Spans[curSpan].ItemCount = work.Spans[spanOff].FirstItem - work.Spans[curSpan].FirstItem
			}
			work.LayerOps = append(work.LayerOps, seg.layerOps...)
			for i := int(opOff); i < len(work.LayerOps); i++ {
				op := &work.LayerOps[i]
				op.SpanIdx = spanOff + (op.SpanIdx - uint32(seg.spanStart))
			}
			if len(work.Spans) > 0 {
				curSpan = uint32(len(work.Spans) - 1)
				if uint32(len(work.Items)) >= work.Spans[curSpan].FirstItem {
					work.Spans[curSpan].ItemCount = uint32(len(work.Items)) - work.Spans[curSpan].FirstItem
				}
			}
		} else if int(curSpan) < len(work.Spans) {
			work.Spans[curSpan].ItemCount = uint32(len(work.Items)) - work.Spans[curSpan].FirstItem
		}

		if seg.devOn && len(seg.devNodes) == len(seg.items) {
			for len(snap.DevItemToNode) < int(seg.itemStart) {
				snap.DevItemToNode = append(snap.DevItemToNode, 0)
			}
			snap.DevItemToNode = append(snap.DevItemToNode, seg.devNodes...)
			for i := len(seg.items); i < iSlack; i++ {
				snap.DevItemToNode = append(snap.DevItemToNode, 0)
			}
		}

		if len(seg.anchors) > 0 {
			aBase := len(work.Anchors)
			work.Anchors = append(work.Anchors, seg.anchors...)
			for i := aBase; i < len(work.Anchors); i++ {
				work.Anchors[i].XFIdx = rebaseSegXF(work.Anchors[i].XFIdx, seg.baseXF, effBaseXF, seg.xfOff, seg.xfStart)
				work.Anchors[i].ClipIdx = rebaseSegClip(work.Anchors[i].ClipIdx, seg.baseClip, seg.globalBaseClip, seg.clipOff, seg.clipStart)
			}
		}

		seg.hitCount = uint32(len(seg.hits))
		if len(seg.hits) > 0 {
			hBase := len(snap.Hits)
			snap.Hits = append(snap.Hits, seg.hits...)
			for i := hBase; i < len(snap.Hits); i++ {
				snap.Hits[i].XFIdx = rebaseSegXF(snap.Hits[i].XFIdx, seg.baseXF, effBaseXF, seg.xfOff, seg.xfStart)
				snap.Hits[i].ClipIdx = rebaseSegClip(snap.Hits[i].ClipIdx, seg.baseClip, seg.globalBaseClip, seg.clipOff, seg.clipStart)
			}
		}

		seg.dropCount = uint32(len(seg.dropTargets))
		if len(seg.dropTargets) > 0 {
			snap.DropTargets = append(snap.DropTargets, seg.dropTargets...)
		}

		seg.bindCount = uint32(len(seg.binds))
		if len(seg.binds) > 0 {
			bBase := len(snap.ChannelBinds)
			snap.ChannelBinds = append(snap.ChannelBinds, seg.binds...)
			for i := bBase; i < len(snap.ChannelBinds); i++ {
				rebaseSegBind(&snap.ChannelBinds[i], seg)
			}
		}

		seg.accessStart = uint32(len(snap.AccessNodes))
		seg.accessCount = uint32(len(seg.access))
		snap.AccessNodes = append(snap.AccessNodes, seg.access...)
		if len(seg.accessGeos) == len(seg.access) && len(seg.access) > 0 {
			gBase := len(snap.AccessGeos)
			snap.AccessGeos = append(snap.AccessGeos, seg.accessGeos...)
			for i := gBase; i < len(snap.AccessGeos); i++ {
				snap.AccessGeos[i].XFIdx = rebaseSegXF(snap.AccessGeos[i].XFIdx, seg.baseXF, effBaseXF, seg.xfOff, seg.xfStart)
			}
		} else if len(seg.access) > 0 {
			for _, an := range seg.access {
				snap.AccessGeos = append(snap.AccessGeos, AccessGeo{NodeID: an.ID, XFIdx: effBaseXF, Local: an.Bounds})
			}
		}
		if len(seg.layerGeos) > 0 {
			lgBase := len(snap.LayerGeos)
			snap.LayerGeos = append(snap.LayerGeos, seg.layerGeos...)
			for i := lgBase; i < len(snap.LayerGeos); i++ {
				snap.LayerGeos[i].OpIdx = seg.layerOpOff + uint32(int32(snap.LayerGeos[i].OpIdx)-seg.layerOpStart)
				snap.LayerGeos[i].XFIdx = rebaseSegXF(snap.LayerGeos[i].XFIdx, seg.baseXF, effBaseXF, seg.xfOff, seg.xfStart)
			}
		}
		seg.vpStart = uint32(len(snap.Viewports))
		seg.vpCount = uint32(len(seg.viewports))
		snap.Viewports = append(snap.Viewports, seg.viewports...)
		work.CompositorLayers = append(work.CompositorLayers, seg.comps...)
		work.OverlayLayers = append(work.OverlayLayers, seg.overlays...)
		snap.DriverOverlays = append(snap.DriverOverlays, seg.drvOv...)

		seg.endSceneFlags = work.SceneFlags
		seg.endCurSpan = curSpan
		seg.xfEnd = uint32(len(work.Transforms))
		seg.clipEnd = uint32(len(work.Clips))
		seg.paramEnd = uint32(len(work.Params))
		seg.glyphEnd = uint32(len(work.Glyphs))
		seg.brushEnd = uint32(len(work.Brushes))
		seg.stopEnd = uint32(len(work.GradStops))
		seg.customBindEnd = uint32(len(work.CustomBindings))
		seg.itemEnd = uint32(len(work.Items))
		seg.spanEnd = uint32(len(work.Spans))
		seg.layerOpEnd = uint32(len(work.LayerOps))
		seg.curveShapeEnd = uint32(len(work.CurveShapes))
		seg.curveSegEnd = uint32(len(work.CurveSegs))
		seg.curveBandEnd = uint32(len(work.CurveBands))
		seg.curveIdxEnd = uint32(len(work.CurveIndices))
		seg.anchorEnd = uint32(len(work.Anchors))
		seg.hitEnd = uint32(len(snap.Hits))
		seg.dropEnd = uint32(len(snap.DropTargets))
		seg.bindEnd = uint32(len(snap.ChannelBinds))
		seg.accessEnd = uint32(len(snap.AccessNodes))
		seg.layerGeoEnd = uint32(len(snap.LayerGeos))
		seg.vpEnd = uint32(len(snap.Viewports))
		seg.compEnd = uint32(len(work.CompositorLayers))
		seg.overlayEnd = uint32(len(work.OverlayLayers))
		seg.drvOvEnd = uint32(len(snap.DriverOverlays))
		seg.devNodeEnd = uint32(len(snap.DevItemToNode))
		seg.endCursorsValid = true
		if batch != nil && !batch.FullReplace && batch.HasExplicitDamage && !batch.FullDamage && (!seg.wasInOrderBefore || seg.tailMoved) {
			st.recordLocalRangeDamage(work, seg.itemStart, seg.itemEnd)
		}
	}

	if len(work.Spans) > 0 && len(work.LayerOps) == 0 {
		work.Spans[0].ItemCount = uint32(len(work.Items))
	}
	if prefixLen > 0 && prev != nil {
		st.sharedCurveOff = 0
		if st.hasCurveTable && len(st.curveShapes) > 1 {
			for i := 0; i < int(prev.itemEnd) && i < len(work.Items); i++ {
				k, _, aux := scene.UnpackItemKind(work.Items[i].Kind)
				if k == scene.KindCurve && aux == 1 && prevSharedCurveOff > 0 {
					curID := math.Float32bits(work.Items[i].Param[0])
					if curID > uint32(prevSharedCurveOff) {
						work.Items[i].Param[0] = math.Float32frombits(curID - uint32(prevSharedCurveOff))
					}
				}
			}
			st.sharedCurveOff = mergeCurveTable(work, st.curveShapes, st.curveSegs, st.curveBands, st.curveIndices)
		}
		if len(work.Items) < prevItemLen || len(work.Glyphs) < prevGlyphLen || len(work.Params) < prevParamLen || len(work.CustomBindings) < prevCustomBindLen {
			work.FullPoolDirty = true
		}
		if n := len(work.Items) - int(prev.itemEnd); n > 0 {
			work.DirtyItemRanges = append(work.DirtyItemRanges, scene.PoolRange{Start: prev.itemEnd, Count: uint32(n)})
		}
		if n := len(work.Glyphs) - int(prev.glyphEnd); n > 0 {
			work.DirtyGlyphRanges = append(work.DirtyGlyphRanges, scene.PoolRange{Start: prev.glyphEnd, Count: uint32(n)})
		}
		if n := len(work.Params) - int(prev.paramEnd); n > 0 {
			work.DirtyParamRanges = append(work.DirtyParamRanges, scene.PoolRange{Start: prev.paramEnd, Count: uint32(n)})
		}
		if len(snap.Hits) > int(prev.hitEnd) {
			hitsChanged = true
		}
		if len(snap.DropTargets) > int(prev.dropEnd) {
			dropsChanged = true
		}
		if len(snap.AccessNodes) > int(prev.accessEnd) {
			accessChanged = true
		}
		if len(snap.ChannelBinds) > int(prev.bindEnd) {
			bindsChanged = true
		}
	} else {
		hitsChanged = len(snap.Hits) > 0
		dropsChanged = len(snap.DropTargets) > 0
		accessChanged = len(snap.AccessNodes) > 0
		bindsChanged = len(snap.ChannelBinds) > 0
	}

	st.version++
	work.StoreVersion = st.version
	work.CurveVersion = st.curveVersion
	work.MetricVersion = st.metricVersion
	work.BrushVersion = st.brushVersion

	if dirty != nil {
		if batch == nil || !batch.HasExplicitDamage || batch.FullDamage || !st.dirtyApplied {
			dirty.MarkFull()
		} else {
			for _, dr := range batch.DamageRects {
				dirty.MarkRect(dr)
			}
		}
		st.dirtyApplied = true
	}
	if hitIdx != nil && (prefixLen == 0 || hitsChanged) {
		hitIdx.Load(snap.Hits)
	}
	if access != nil && (prefixLen == 0 || accessChanged) {
		st.rebuildAccess(snap, access)
	}
	return bindsChanged, hitsChanged, dropsChanged, accessChanged
}

func (st *SceneStore) rebuildAccess(snap *FrameSnapshot, access *AccessSync) {
	access.Reset()
	for _, an := range snap.AccessNodes {
		access.Upsert(an)
	}
	for _, g := range snap.AccessGeos {
		access.UpsertGeo(g)
	}
	if snap.AccessFocus != 0 || len(snap.AccessNodes) > 0 {
		access.SetFocus(snap.AccessFocus)
	}
}

func mergeCurveTable(sc *scene.GPUScene, shapes []scene.CurveShapeGPU, segs []scene.CurveSegGPU, bands []scene.CurveBandGPU, indices []uint32) uint16 {
	if len(shapes) <= 1 {
		return 0
	}
	if len(sc.CurveShapes) == 0 {
		sc.CurveShapes = append(sc.CurveShapes, shapes...)
		sc.CurveSegs = append(sc.CurveSegs, segs...)
		sc.CurveBands = append(sc.CurveBands, bands...)
		sc.CurveIndices = append(sc.CurveIndices, indices...)
		return 0
	}
	shapeOff := uint16(len(sc.CurveShapes) - 1)
	segOff := uint32(len(sc.CurveSegs))
	bandOff := uint32(len(sc.CurveBands))
	idxOff := uint32(len(sc.CurveIndices))
	for _, sh := range shapes[1:] {
		sh.SegStart += segOff
		sh.HBandStart += bandOff
		sh.VBandStart += bandOff
		sc.CurveShapes = append(sc.CurveShapes, sh)
	}
	sc.CurveSegs = append(sc.CurveSegs, segs...)
	for _, b := range bands {
		b.Start += idxOff
		sc.CurveBands = append(sc.CurveBands, b)
	}
	sc.CurveIndices = append(sc.CurveIndices, indices...)
	for i := range sc.Items {
		k, _, aux := scene.UnpackItemKind(sc.Items[i].Kind)
		if k == scene.KindCurve && aux == 1 && shapeOff > 0 {
			curID := math.Float32bits(sc.Items[i].Param[0])
			sc.Items[i].Param[0] = math.Float32frombits(curID + uint32(shapeOff))
		}
	}
	return shapeOff
}

func dropTargetDescEqual(a, b *DropTargetDesc) bool {
	return a.NodeID == b.NodeID && a.Gen == b.Gen && slices.Equal(a.AcceptFormats, b.AcceptFormats)
}

func hitRegionDiff(a, b *hit.Region) bool {
	return a.NodeID != b.NodeID ||
		a.Gen != b.Gen ||
		a.XFIdx != b.XFIdx ||
		a.ClipIdx != b.ClipIdx ||
		a.Bounds != b.Bounds ||
		a.HitSlop != b.HitSlop ||
		a.Radii != b.Radii ||
		a.Cursor != b.Cursor ||
		a.Flags != b.Flags ||
		a.ZOrder != b.ZOrder ||
		a.Order != b.Order ||
		a.ScrollChX != b.ScrollChX ||
		a.ScrollChY != b.ScrollChY ||
		a.HasHandler != b.HasHandler ||
		(a.CustomHit != nil) != (b.CustomHit != nil) ||
		b.CustomHit != nil
}

// CommitFromSnapshot populates a FullReplace CommitBatch from a complete FrameSnapshot.
func CommitFromSnapshot(b *CommitBatch, snap *FrameSnapshot, segID SegmentID) {
	if b == nil || snap == nil {
		return
	}
	sc := &snap.Scene
	b.Reset()
	b.Gen = snap.SnapGen
	b.LayoutWidth = sc.LayoutWidth
	b.LayoutHeight = sc.LayoutHeight
	b.Scale = sc.Scale
	b.ClearColor = sc.ClearColor
	b.Opaque = snap.Opaque
	b.HasExplicitDamage = snap.HasExplicitDamage
	b.FullDamage = snap.FullDamage || !snap.HasExplicitDamage
	b.FullReplace = true
	b.HasAccessFocus = snap.AccessFocus != 0 || len(snap.AccessNodes) > 0
	b.AccessFocus = snap.AccessFocus
	b.Resources = snap.Resources
	b.DamageRects = append(b.DamageRects, snap.DamageRects...)
	if len(sc.Transforms) > 0 || len(sc.Clips) > 0 {
		b.HasSharedXFs = true
		b.Transforms = append(b.Transforms, sc.Transforms...)
		b.TransformNodes = append(b.TransformNodes, snap.TransformNodes...)
		b.Clips = append(b.Clips, sc.Clips...)
	}
	if len(sc.CurveShapes) > 1 {
		b.HasCurveTable = true
		b.CurveShapes = append(b.CurveShapes, sc.CurveShapes...)
		b.CurveBands = append(b.CurveBands, sc.CurveBands...)
		b.CurveIndices = append(b.CurveIndices, sc.CurveIndices...)
		b.CurveSegs = append(b.CurveSegs, sc.CurveSegs...)
	}
	d := b.AcquireDelta(segID)
	d.BaseXF = 0
	d.BaseClip = scene.ClipNone
	d.XFStart = uint16(len(sc.Transforms))
	d.ClipStart = int32(len(sc.Clips))
	d.Items = append(d.Items, sc.Items...)
	d.Bounds = append(d.Bounds, sc.Bounds...)
	if len(sc.Params) > 1 {
		d.ParamStart = 1
		d.Params = append(d.Params, sc.Params[1:]...)
	}
	d.Glyphs = append(d.Glyphs, sc.Glyphs...)
	d.GlyphMetrics = append(d.GlyphMetrics, sc.GlyphMetrics...)
	d.Brushes = append(d.Brushes, sc.Brushes...)
	d.GradStops = append(d.GradStops, sc.GradStops...)
	if len(sc.CustomBindings) > 1 {
		d.CustomBindStart = 1
		d.CustomBindings = append(d.CustomBindings, sc.CustomBindings[1:]...)
	}
	if len(sc.Spans) > 1 {
		d.SpanStart = 1
		d.Spans = append(d.Spans, sc.Spans[1:]...)
	}
	d.LayerOps = append(d.LayerOps, sc.LayerOps...)
	d.HasLayerOp = len(d.LayerOps) > 0 || len(d.Spans) > 0
	d.Hits = append(d.Hits, snap.Hits...)
	d.DropTargets = append(d.DropTargets, snap.DropTargets...)
	d.ChannelBinds = append(d.ChannelBinds, snap.ChannelBinds...)
	d.AccessNodes = append(d.AccessNodes, snap.AccessNodes...)
	d.AccessGeos = append(d.AccessGeos, snap.AccessGeos...)
	d.LayerGeos = append(d.LayerGeos, snap.LayerGeos...)
	d.Anchors = append(d.Anchors, sc.Anchors...)
	d.Viewports = append(d.Viewports, snap.Viewports...)
	d.CompositorLayers = append(d.CompositorLayers, sc.CompositorLayers...)
	d.OverlayLayers = append(d.OverlayLayers, sc.OverlayLayers...)
	d.DriverOverlays = append(d.DriverOverlays, snap.DriverOverlays...)
	if len(snap.DevItemToNode) > 0 {
		d.DevOn = true
		d.DevItemToNode = append(d.DevItemToNode, snap.DevItemToNode...)
	}
	for i := range d.Items {
		k, _, _ := scene.UnpackItemKind(d.Items[i].Kind)
		if k == scene.KindImage {
			d.HasImages = true
		} else if k == scene.KindCustom {
			d.HasCustom = true
		}
	}
}
