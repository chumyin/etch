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

// segPayload holds the canonical segment-local scene primitives and metadata shared
// identically between SegmentDelta (encode staging) and storeSeg (L1 persistent store).
type segPayload struct {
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
	HasImages        bool
	HasCustom        bool
	DevOn            bool
	CanShift         bool
	HasLayerOp       bool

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
}

func (p *segPayload) reset() {
	*p = segPayload{
		BaseClip:         scene.ClipNone,
		Items:            p.Items[:0],
		Bounds:           p.Bounds[:0],
		Params:           p.Params[:0],
		Transforms:       p.Transforms[:0],
		TransformNodes:   p.TransformNodes[:0],
		Clips:            p.Clips[:0],
		Glyphs:           p.Glyphs[:0],
		GlyphMetrics:     p.GlyphMetrics[:0],
		Brushes:          p.Brushes[:0],
		GradStops:        p.GradStops[:0],
		CustomBindings:   p.CustomBindings[:0],
		CurveShapes:      p.CurveShapes[:0],
		CurveBands:       p.CurveBands[:0],
		CurveIndices:     p.CurveIndices[:0],
		CurveSegs:        p.CurveSegs[:0],
		Spans:            p.Spans[:0],
		LayerOps:         p.LayerOps[:0],
		Hits:             p.Hits[:0],
		DropTargets:      p.DropTargets[:0],
		ChannelBinds:     p.ChannelBinds[:0],
		AccessNodes:      p.AccessNodes[:0],
		AccessGeos:       p.AccessGeos[:0],
		LayerGeos:        p.LayerGeos[:0],
		Anchors:          p.Anchors[:0],
		Viewports:        p.Viewports[:0],
		CompositorLayers: p.CompositorLayers[:0],
		OverlayLayers:    p.OverlayLayers[:0],
		DriverOverlays:   p.DriverOverlays[:0],
		DevItemToNode:    p.DevItemToNode[:0],
	}
}

func (p *segPayload) copyFrom(src *segPayload) {
	p.OriginX, p.OriginY = src.OriginX, src.OriginY
	p.BaseXF, p.BaseClip = src.BaseXF, src.BaseClip
	p.XFStart, p.ClipStart = src.XFStart, src.ClipStart
	p.ParamStart, p.GlyphStart = src.ParamStart, src.GlyphStart
	p.BrushStart, p.StopStart, p.ItemStart = src.BrushStart, src.StopStart, src.ItemStart
	p.CustomBindStart = src.CustomBindStart
	p.CurveShapeStart, p.CurveBandStart = src.CurveShapeStart, src.CurveBandStart
	p.CurveIndexStart, p.CurveSegStart = src.CurveIndexStart, src.CurveSegStart
	p.SpanStart, p.LayerOpStart = src.SpanStart, src.LayerOpStart
	p.HasImages, p.HasCustom, p.DevOn = src.HasImages, src.HasCustom, src.DevOn
	p.CanShift, p.HasLayerOp = src.CanShift && len(src.Brushes) == 0, src.HasLayerOp

	p.Items = append(p.Items[:0], src.Items...)
	p.Bounds = append(p.Bounds[:0], src.Bounds...)
	p.Params = append(p.Params[:0], src.Params...)
	p.Transforms = append(p.Transforms[:0], src.Transforms...)
	p.TransformNodes = append(p.TransformNodes[:0], src.TransformNodes...)
	p.Clips = append(p.Clips[:0], src.Clips...)
	p.Glyphs = append(p.Glyphs[:0], src.Glyphs...)
	p.GlyphMetrics = append(p.GlyphMetrics[:0], src.GlyphMetrics...)
	p.Brushes = append(p.Brushes[:0], src.Brushes...)
	p.GradStops = append(p.GradStops[:0], src.GradStops...)
	p.CustomBindings = append(p.CustomBindings[:0], src.CustomBindings...)
	p.CurveShapes = append(p.CurveShapes[:0], src.CurveShapes...)
	p.CurveBands = append(p.CurveBands[:0], src.CurveBands...)
	p.CurveIndices = append(p.CurveIndices[:0], src.CurveIndices...)
	p.CurveSegs = append(p.CurveSegs[:0], src.CurveSegs...)
	p.Spans = append(p.Spans[:0], src.Spans...)
	p.LayerOps = append(p.LayerOps[:0], src.LayerOps...)
	p.Hits = append(p.Hits[:0], src.Hits...)
	p.DropTargets = append(p.DropTargets[:0], src.DropTargets...)
	p.ChannelBinds = append(p.ChannelBinds[:0], src.ChannelBinds...)
	p.AccessNodes = append(p.AccessNodes[:0], src.AccessNodes...)
	p.AccessGeos = append(p.AccessGeos[:0], src.AccessGeos...)
	p.LayerGeos = append(p.LayerGeos[:0], src.LayerGeos...)
	p.Anchors = append(p.Anchors[:0], src.Anchors...)
	p.Viewports = append(p.Viewports[:0], src.Viewports...)
	p.CompositorLayers = append(p.CompositorLayers[:0], src.CompositorLayers...)
	p.OverlayLayers = append(p.OverlayLayers[:0], src.OverlayLayers...)
	p.DriverOverlays = append(p.DriverOverlays[:0], src.DriverOverlays...)
	p.DevItemToNode = append(p.DevItemToNode[:0], src.DevItemToNode...)
}

// SegmentDelta carries incremental scene primitives, binds, hits, and accessibility
// records for one SegmentID committed synchronously into SceneStore.
type SegmentDelta struct {
	ID          SegmentID
	Delete      bool
	Dynamic     bool
	Standalone  bool
	segPayload
	LocalDamage []geom.RectF
}

func (d *SegmentDelta) Reset() {
	d.ID = 0
	d.Delete = false
	d.Dynamic = false
	d.Standalone = false
	d.segPayload.reset()
	d.LocalDamage = d.LocalDamage[:0]
}

// CommitBatch is a reusable synchronous L2->L1 commit transaction owning segment deltas
// and optional frame order replacement.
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
	id SegmentID
	segPayload

	offsetX, offsetY float32
	offsetXF         uint16
	customBindOff    uint16
	curveShapeOff    uint32
	activeSpan       uint32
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
	itemStart, itemCap       uint32
	layerOpOff               uint32
	glyphStartPool           uint32
	glyphCap                 uint32
	paramStartPool           uint32
	paramCap                 uint32
	brushStartPool           uint32
	brushCap                 uint32
	stopStartPool            uint32
	stopCap                  uint32
	xfOff                    uint16
	clipOff                  int32
	globalBaseXF             uint16
	globalBaseClip           int32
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
	sharedMoved              bool
	wasInOrderBefore         bool
}

func (s *storeSeg) copyFromDelta(d *SegmentDelta) {
	s.segPayload.copyFrom(&d.segPayload)
	if d.Dynamic {
		s.needsHeadroom = true
	}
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
	dirtyApplied     bool
	pendingLocalDmg  []localDamageRec
	pendingWorldDmg  []geom.RectF
	xfDirtyScratch   []bool
	clipDirtyScratch []bool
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
		seg.segPayload.reset()
		p := seg.segPayload
		*seg = storeSeg{id: id, segPayload: p}
		return seg
	}
	return &storeSeg{id: id, segPayload: segPayload{BaseClip: scene.ClipNone}}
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
	if !sharedSame && work.StoreVersion != 0 && !batch.FullDamage && batch.HasExplicitDamage && batch.HasSharedXFs {
		st.recordSharedXFDamage(work, snap, batch)
	}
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
	if !sharedSame && work.StoreVersion != 0 && !batch.FullDamage && batch.HasExplicitDamage && batch.HasSharedXFs {
		st.recordSharedXFDamage(work, snap, batch)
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
		st.materializeFrom(0, batch.Gen, work, snap, hitIdx, access, false, batch.HasAccessFocus, false)
		st.applyBatchDirty(dirty, batch, true)
		st.recordDeltaLocalDamage(batch)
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
			if len(seg.AccessNodes) != len(d.AccessNodes) {
				accessChanged = true
			}
			if len(seg.Hits) > 0 || len(d.Hits) > 0 {
				hitsChanged = true
			}
			if len(seg.DropTargets) > 0 || len(d.DropTargets) > 0 {
				dropsChanged = true
			}
			if len(seg.ChannelBinds) > 0 || len(d.ChannelBinds) > 0 {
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
		explicitLocalDmg := !batch.FullReplace && batch.HasExplicitDamage && !batch.FullDamage
		bindsDiff, hitsDiff, dropsDiff, accessDiff := st.materializeFrom(prefixLen, batch.Gen, work, snap, hitIdx, access, explicitLocalDmg, batch.HasAccessFocus, accumulate)
		st.applyBatchDirty(dirty, batch, true)
		st.recordDeltaLocalDamage(batch)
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
				seg.sharedMoved = false
				seg.wasInOrderBefore = false
			}
		}
		for _, id := range st.order {
			if seg := st.byID[id]; seg != nil {
				seg.inNewOrder = false
				seg.tailMoved = false
				seg.sharedMoved = false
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

	st.applyBatchDirty(dirty, batch, false)
	if hitsChanged && hitIdx != nil {
		hitIdx.Load(snap.Hits)
	}
	if accessChanged && access != nil {
		st.rebuildAccess(snap, access)
	}
	res.AnyChange = len(batch.Deltas) > 0 || batch.FullDamage
	st.recordDeltaLocalDamage(batch)
	res.StructuralBindsDiff = bindsChanged
	res.HitsChanged = hitsChanged
	res.DropTargetsChanged = dropsChanged
	res.AccessChanged = accessChanged
	return res
}

func (st *SceneStore) applyBatchDirty(dirty *DirtyGrid, batch *CommitBatch, trackFirst bool) {
	if dirty == nil || batch == nil {
		return
	}
	if !batch.HasExplicitDamage || batch.FullDamage || (trackFirst && !st.dirtyApplied) {
		dirty.MarkFull()
	} else {
		for _, dr := range batch.DamageRects {
			dirty.MarkRect(dr)
		}
	}
	if trackFirst {
		st.dirtyApplied = true
	}
}

func (st *SceneStore) recordDeltaLocalDamage(batch *CommitBatch) {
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
			st.pendingLocalDmg = append(st.pendingLocalDmg, localDamageRec{xfIdx: xfIdx, rect: lr})
		}
	}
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

// FlushLocalDamage projects L1-derived item damage and queued L2 LocalDamage through live transforms into dirty.
func (st *SceneStore) FlushLocalDamage(work *scene.GPUScene, dirty *DirtyGrid) {
	if st == nil || work == nil || dirty == nil {
		return
	}
	for _, wr := range st.pendingWorldDmg {
		if wr.W > 0 && wr.H > 0 {
			dirty.MarkRect(wr)
		}
	}
	for _, rec := range st.pendingLocalDmg {
		lr := rec.rect
		if lr.W <= 0 || lr.H <= 0 {
			continue
		}
		if int(rec.xfIdx) < len(work.Transforms) {
			if sr, ok := scene.ProjectRectH(work.Transforms[rec.xfIdx], lr); ok {
				dirty.MarkRect(sr)
			}
			continue
		}
		dirty.MarkRect(lr)
	}
	st.pendingWorldDmg = st.pendingWorldDmg[:0]
	st.pendingLocalDmg = st.pendingLocalDmg[:0]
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
	glyphsChanged = !slices.Equal(seg.Glyphs, d.Glyphs) || !slices.Equal(seg.GlyphMetrics, d.GlyphMetrics)
	paramsDiff := (len(seg.Params) > 0 || len(d.Params) > 0) && !slices.Equal(seg.Params, d.Params)
	brushesDiff := (len(seg.Brushes) > 0 || len(d.Brushes) > 0 || len(seg.GradStops) > 0 || len(d.GradStops) > 0) &&
		(!slices.Equal(seg.Brushes, d.Brushes) || !slices.Equal(seg.GradStops, d.GradStops))
	xfsDiff := (len(seg.Transforms) > 0 || len(d.Transforms) > 0) && !slices.Equal(seg.Transforms, d.Transforms)
	clipsDiff := (len(seg.Clips) > 0 || len(d.Clips) > 0) && !slices.Equal(seg.Clips, d.Clips)

	itemPayloadDiff := func(it *scene.Item) bool {
		kind, pid, _ := scene.UnpackItemKind(it.Kind)
		return (glyphsChanged && (kind == scene.KindGlyphRun || kind == scene.KindGlyph)) ||
			(brushesDiff && kind == scene.KindGradient) ||
			(paramsDiff && pid != 0)
	}
	itemXFsOrClipsDiff := func(oi, ni *scene.Item) bool {
		if xfsDiff {
			oxf, _ := scene.UnpackXFFlags(oi.XFFlags)
			nxf, _ := scene.UnpackXFFlags(ni.XFFlags)
			if (oxf != seg.BaseXF && oxf >= seg.XFStart) || (nxf != d.BaseXF && nxf >= d.XFStart) {
				return true
			}
		}
		if clipsDiff {
			if (oi.ClipIdx != seg.BaseClip && oi.ClipIdx >= seg.ClipStart) || (ni.ClipIdx != d.BaseClip && ni.ClipIdx >= d.ClipStart) {
				return true
			}
		}
		return false
	}
	effBaseXF := segEffectiveBaseXF(seg)
	resolveOldXF := func(xfFlags uint32) uint16 {
		raw, _ := scene.UnpackXFFlags(xfFlags)
		return rebaseSegXF(raw, seg.BaseXF, effBaseXF, seg.xfOff, seg.XFStart)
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

	oldN, newN := len(seg.Items), len(d.Items)
	if oldN == newN && oldN == len(seg.Bounds) && newN == len(d.Bounds) {
		for i := range oldN {
			oi, ni := &seg.Items[i], &d.Items[i]
			ob, nb := &seg.Bounds[i], &d.Bounds[i]
			pDiff := itemPayloadDiff(ni)
			if *oi == *ni && *ob == *nb && !pDiff {
				if itemXFsOrClipsDiff(oi, ni) {
					addOldWorldDmg(resolveOldXF(oi.XFFlags), cullBoundsRect(ob))
					addDmg(resolveNewXF(ni.XFFlags), cullBoundsRect(nb))
				}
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
	for prefix < oldN && prefix < newN && prefix < len(seg.Bounds) && prefix < len(d.Bounds) &&
		seg.Items[prefix] == d.Items[prefix] && seg.Bounds[prefix] == d.Bounds[prefix] && !itemPayloadDiff(&d.Items[prefix]) {
		prefix++
	}
	oldEnd, newEnd := oldN, newN
	for oldEnd > prefix && newEnd > prefix && oldEnd-1 < len(seg.Bounds) && newEnd-1 < len(d.Bounds) &&
		seg.Items[oldEnd-1] == d.Items[newEnd-1] && seg.Bounds[oldEnd-1] == d.Bounds[newEnd-1] && !itemPayloadDiff(&d.Items[newEnd-1]) {
		oldEnd--
		newEnd--
	}
	for i := prefix; i < oldEnd && i < len(seg.Bounds); i++ {
		addOldWorldDmg(resolveOldXF(seg.Items[i].XFFlags), cullBoundsRect(&seg.Bounds[i]))
	}
	for i := prefix; i < newEnd && i < len(d.Bounds); i++ {
		addDmg(resolveNewXF(d.Items[i].XFFlags), cullBoundsRect(&d.Bounds[i]))
	}
	return itemsChanged, glyphsChanged
}

func (st *SceneStore) canPatchInPlace(seg *storeSeg, d *SegmentDelta) bool {
	if !seg.inOrder ||
		seg.DevOn != d.DevOn ||
		len(d.Items) > int(seg.itemCap) ||
		len(d.Glyphs) > int(seg.glyphCap) ||
		len(d.Params) > int(seg.paramCap) ||
		len(d.Brushes) > int(seg.brushCap) ||
		len(d.GradStops) > int(seg.stopCap) ||
		len(d.CustomBindings) != len(seg.CustomBindings) ||
		len(d.CurveShapes) != len(seg.CurveShapes) ||
		len(d.CurveSegs) != len(seg.CurveSegs) ||
		len(d.Transforms) != len(seg.Transforms) ||
		len(d.Clips) != len(seg.Clips) ||
		len(d.LayerOps) != len(seg.LayerOps) ||
		len(d.Spans) != len(seg.Spans) ||
		len(d.ChannelBinds) != int(seg.bindCount) ||
		len(d.Hits) != int(seg.hitCount) ||
		len(d.DropTargets) != int(seg.dropCount) ||
		len(d.AccessNodes) != int(seg.accessCount) ||
		!slices.Equal(d.Anchors, seg.Anchors) ||
		len(d.Viewports) != int(seg.vpCount) ||
		!slices.Equal(d.CompositorLayers, seg.CompositorLayers) ||
		!slices.Equal(d.OverlayLayers, seg.OverlayLayers) ||
		len(d.DriverOverlays) > 0 || len(seg.DriverOverlays) > 0 ||
		seg.HasLayerOp || d.HasLayerOp ||
		len(d.Transforms) > 0 || len(d.Clips) > 0 {
		return false
	}
	return (d.Standalone || d.BaseXF == seg.BaseXF || d.BaseXF == seg.globalBaseXF) &&
		(d.Standalone || d.BaseClip == seg.BaseClip || d.BaseClip == seg.globalBaseClip)
}

func (st *SceneStore) patchSegmentInPlace(seg *storeSeg, work *scene.GPUScene, snap *FrameSnapshot) (bindsChanged, hitsChanged, dropsChanged, accessChanged bool) {
	if n := len(seg.Params); n > 0 && int(seg.paramStartPool)+n <= len(work.Params) {
		copy(work.Params[seg.paramStartPool:seg.paramStartPool+uint32(n)], seg.Params)
		work.DirtyParamRanges = append(work.DirtyParamRanges, scene.PoolRange{Start: seg.paramStartPool, Count: uint32(n)})
	}
	if n := len(seg.GradStops); n > 0 && int(seg.stopStartPool)+n <= len(work.GradStops) {
		copy(work.GradStops[seg.stopStartPool:seg.stopStartPool+uint32(n)], seg.GradStops)
		st.brushVersion++
	}
	if n := len(seg.CustomBindings); n > 0 && int(seg.customBindOff)+n <= len(work.CustomBindings) {
		dstCB := work.CustomBindings[seg.customBindOff : seg.customBindOff+uint16(n)]
		if !slices.Equal(dstCB, seg.CustomBindings) {
			copy(dstCB, seg.CustomBindings)
			work.FullPoolDirty = true
		}
	}
	if n := len(seg.Brushes); n > 0 && int(seg.brushStartPool)+n <= len(work.Brushes) {
		dst := work.Brushes[seg.brushStartPool : seg.brushStartPool+uint32(n)]
		copy(dst, seg.Brushes)
		for i := range dst {
			if dst[i].Flags&scene.BrushFlagMultiStop != 0 && len(seg.GradStops) > 0 {
				oldStop := uint32((dst[i].Flags >> 8) & 0xFFFF)
				dst[i].Flags = scene.PackMultiStopBrushFlags(dst[i].Flags, uint16(seg.stopStartPool+(oldStop-seg.StopStart)), uint8(dst[i].Flags>>24))
			}
		}
		st.brushVersion++
	}

	if seg.glyphsChanged && len(seg.Glyphs) > 0 && int(seg.glyphStartPool)+len(seg.Glyphs) <= len(work.Glyphs) {
		if len(seg.GlyphMetrics) > 0 {
			if cap(st.metricRemap) < len(seg.GlyphMetrics) {
				st.metricRemap = make([]uint16, len(seg.GlyphMetrics))
			} else {
				st.metricRemap = st.metricRemap[:len(seg.GlyphMetrics)]
			}
			for i, m := range seg.GlyphMetrics {
				st.metricRemap[i] = st.internMetric(work, m)
			}
		}
		dst := work.Glyphs[seg.glyphStartPool : seg.glyphStartPool+uint32(len(seg.Glyphs))]
		copy(dst, seg.Glyphs)
		for i := range dst {
			if int(dst[i].MetricIdx) < len(st.metricRemap) {
				dst[i].MetricIdx = st.metricRemap[dst[i].MetricIdx]
			}
		}
		work.DirtyGlyphRanges = append(work.DirtyGlyphRanges, scene.PoolRange{Start: seg.glyphStartPool, Count: uint32(len(seg.Glyphs))})
	}

	if seg.itemCap > 0 && seg.itemsChanged && int(seg.itemStart+seg.itemCap) <= len(work.Items) {
		n := len(seg.Items)
		dstItems := work.Items[seg.itemStart : seg.itemStart+seg.itemCap]
		dstBounds := work.Bounds[seg.itemStart : seg.itemStart+seg.itemCap]
		if n > 0 {
			copy(dstItems[:n], seg.Items)
			copy(dstBounds[:n], seg.Bounds)
			st.rebaseItemsRange(dstItems[:n], dstBounds[:n], seg, segEffectiveBaseXF(seg), seg.globalBaseClip, seg.activeSpan, 0, st.sharedCurveOff, false)
		}
		if n < int(seg.itemCap) {
			clear(dstItems[n:])
			clear(dstBounds[n:])
		}
		if seg.HasImages {
			work.SceneFlags |= scene.SceneFlagHasImages
		}
		if seg.HasCustom {
			work.SceneFlags |= scene.SceneFlagHasCustom
		}
		work.DirtyItemRanges = append(work.DirtyItemRanges, scene.PoolRange{Start: seg.itemStart, Count: seg.itemCap})
	}
	if seg.itemCap > 0 && seg.DevOn && len(seg.DevItemToNode) == len(seg.Items) && int(seg.itemStart+seg.itemCap) <= len(snap.DevItemToNode) {
		n := len(seg.Items)
		dstDev := snap.DevItemToNode[seg.itemStart : seg.itemStart+seg.itemCap]
		if n > 0 && (seg.itemsChanged || !slices.Equal(dstDev[:n], seg.DevItemToNode)) {
			copy(dstDev[:n], seg.DevItemToNode)
		}
		if n < int(seg.itemCap) && seg.itemsChanged {
			clear(dstDev[n:])
		}
	}

	if seg.hitCount > 0 && int(seg.hitStart+seg.hitCount) <= len(snap.Hits) {
		dstH := snap.Hits[seg.hitStart : seg.hitStart+seg.hitCount]
		effBaseXF := segEffectiveBaseXF(seg)
		for i := range seg.Hits {
			h := seg.Hits[i]
			h.XFIdx = rebaseSegXF(h.XFIdx, seg.BaseXF, effBaseXF, seg.xfOff, seg.XFStart)
			h.ClipIdx = rebaseSegClip(h.ClipIdx, seg.BaseClip, seg.globalBaseClip, seg.clipOff, seg.ClipStart)
			if hitRegionDiff(&dstH[i], &h) {
				hitsChanged = true
			}
			dstH[i] = h
		}
	}
	if seg.dropCount > 0 && int(seg.dropStart+seg.dropCount) <= len(snap.DropTargets) {
		dstD := snap.DropTargets[seg.dropStart : seg.dropStart+seg.dropCount]
		for i := range seg.DropTargets {
			dt := seg.DropTargets[i]
			if !dropTargetDescEqual(&dstD[i], &dt) {
				dropsChanged = true
			}
			dstD[i] = dt
		}
	}

	if seg.bindCount > 0 && int(seg.bindStart+seg.bindCount) <= len(snap.ChannelBinds) {
		dstB := snap.ChannelBinds[seg.bindStart : seg.bindStart+seg.bindCount]
		for i := range seg.ChannelBinds {
			cb := seg.ChannelBinds[i]
			rebaseSegBind(&cb, seg)
			if dstB[i] != cb {
				dstB[i] = cb
				bindsChanged = true
			}
		}
	}
	if seg.accessCount > 0 && int(seg.accessStart+seg.accessCount) <= len(snap.AccessNodes) {
		dstA := snap.AccessNodes[seg.accessStart : seg.accessStart+seg.accessCount]
		for i := range seg.AccessNodes {
			if !dstA[i].Equal(seg.AccessNodes[i]) {
				dstA[i] = seg.AccessNodes[i]
				accessChanged = true
			}
		}
		if len(seg.AccessGeos) == len(seg.AccessNodes) && int(seg.accessStart+seg.accessCount) <= len(snap.AccessGeos) {
			dstG := snap.AccessGeos[seg.accessStart : seg.accessStart+seg.accessCount]
			effBaseXF := segEffectiveBaseXF(seg)
			for i := range seg.AccessGeos {
				g := seg.AccessGeos[i]
				g.XFIdx = rebaseSegXF(g.XFIdx, seg.BaseXF, effBaseXF, seg.xfOff, seg.XFStart)
				if dstG[i] != g {
					dstG[i] = g
					accessChanged = true
				}
			}
		}
	}
	if seg.vpCount > 0 && int(seg.vpStart+seg.vpCount) <= len(snap.Viewports) {
		copy(snap.Viewports[seg.vpStart:seg.vpStart+seg.vpCount], seg.Viewports)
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

func (st *SceneStore) recordSharedXFDamage(work *scene.GPUScene, snap *FrameSnapshot, batch *CommitBatch) {
	nWF := len(work.Transforms)
	if nWF == 0 {
		return
	}
	if cap(st.xfDirtyScratch) < nWF {
		st.xfDirtyScratch = make([]bool, nWF)
	} else {
		st.xfDirtyScratch = st.xfDirtyScratch[:nWF]
		clear(st.xfDirtyScratch)
	}
	anyXFDirty := false
	limitXF := min(len(st.sharedXFs), len(batch.Transforms))
	hasNodeCmp := len(st.sharedXFNodes) == len(st.sharedXFs) && len(batch.TransformNodes) == len(batch.Transforms)
	for i := 0; i < limitXF && i < nWF; i++ {
		if st.sharedXFs[i] != batch.Transforms[i] || (hasNodeCmp && st.sharedXFNodes[i] != batch.TransformNodes[i]) {
			st.xfDirtyScratch[i] = true
			anyXFDirty = true
		}
	}
	for i := limitXF; i < len(st.sharedXFs) && i < nWF; i++ {
		st.xfDirtyScratch[i] = true
		anyXFDirty = true
	}
	for i := 1; i < len(snap.TransformNodes) && i < nWF; i++ {
		if par := int(snap.TransformNodes[i].Parent); par < nWF && st.xfDirtyScratch[par] {
			st.xfDirtyScratch[i] = true
			anyXFDirty = true
		}
	}

	nClips := len(work.Clips)
	if cap(st.clipDirtyScratch) < nClips {
		st.clipDirtyScratch = make([]bool, nClips)
	} else {
		st.clipDirtyScratch = st.clipDirtyScratch[:nClips]
		clear(st.clipDirtyScratch)
	}
	anyClipDirty := false
	for i := 0; i < len(st.sharedClips) && i < nClips; i++ {
		if i >= len(batch.Clips) || st.sharedClips[i] != batch.Clips[i] {
			st.clipDirtyScratch[i] = true
			anyClipDirty = true
		}
	}
	for i := 0; i < nClips; i++ {
		c := work.Clips[i]
		if (c.ParentIdx >= 0 && int(c.ParentIdx) < nClips && st.clipDirtyScratch[c.ParentIdx]) ||
			(int(c.XFIdx) < nWF && st.xfDirtyScratch[c.XFIdx]) {
			st.clipDirtyScratch[i] = true
			anyClipDirty = true
		}
	}
	if !anyXFDirty && !anyClipDirty {
		return
	}

	for _, id := range st.order {
		seg := st.byID[id]
		if seg == nil || !seg.inOrder {
			continue
		}
		hit := (int(seg.globalBaseXF) < nWF && st.xfDirtyScratch[seg.globalBaseXF]) ||
			(seg.offsetXF != 0 && int(seg.offsetXF) < nWF && st.xfDirtyScratch[seg.offsetXF]) ||
			(seg.globalBaseClip >= 0 && int(seg.globalBaseClip) < nClips && st.clipDirtyScratch[seg.globalBaseClip])
		if !hit {
			lim := min(int(seg.itemEnd), len(work.Items))
			for i := int(seg.itemStart); i < lim; i++ {
				xf, _ := scene.UnpackXFFlags(work.Items[i].XFFlags)
				cl := work.Items[i].ClipIdx
				if (int(xf) < nWF && st.xfDirtyScratch[xf]) || (cl >= 0 && int(cl) < nClips && st.clipDirtyScratch[cl]) {
					hit = true
					break
				}
			}
		}
		if hit {
			st.recordWorkRangeDamage(work, seg.itemStart, seg.itemEnd)
			seg.sharedMoved = true
		}
	}
}

func rebaseSegBind(cb *ChannelBind, seg *storeSeg) {
	effBaseXF := segEffectiveBaseXF(seg)
	// Domain 1: ItemSlot for any item-targeting bind.
	switch cb.TargetKind {
	case TargetParamColor, TargetBorderColor, TargetRectSize:
		if len(seg.Items) > 0 && cb.ItemSlot >= seg.ItemStart {
			cb.ItemSlot = seg.itemStart + (cb.ItemSlot - seg.ItemStart)
		}
	}
	// Domain 2: TargetSlot & companion pool slots by target domain.
	switch cb.TargetKind {
	case TargetParamColor, TargetParamScalar:
		if cb.TargetSlot != 0 && len(seg.Params) > 0 && cb.TargetSlot >= seg.ParamStart {
			cb.TargetSlot = seg.paramStartPool + (cb.TargetSlot - seg.ParamStart)
		}
		if cb.BaseParamID != 0 && len(seg.Params) > 0 && uint32(cb.BaseParamID) >= seg.ParamStart {
			cb.BaseParamID = scene.ParamID(seg.paramStartPool + (uint32(cb.BaseParamID) - seg.ParamStart))
		}
	case TargetTransform2D, TargetTransform3D:
		cb.TargetSlot = uint32(rebaseSegXF(uint16(cb.TargetSlot), seg.BaseXF, effBaseXF, seg.xfOff, seg.XFStart))
	case TargetClipRect, TargetClipRadii:
		cb.TargetSlot = uint32(rebaseSegClip(int32(cb.TargetSlot), seg.BaseClip, seg.globalBaseClip, seg.clipOff, seg.ClipStart))
	case TargetLayerOpacity:
		if len(seg.LayerOps) > 0 && int32(cb.TargetSlot) >= seg.LayerOpStart {
			cb.TargetSlot = uint32(int32(seg.layerOpOff) + (int32(cb.TargetSlot) - seg.LayerOpStart))
		}
	}
	// Domain 3: Optional ParentXF transform reference on any bind.
	if cb.ParentXF != 0 {
		cb.ParentXF = rebaseSegXF(cb.ParentXF, seg.BaseXF, effBaseXF, seg.xfOff, seg.XFStart)
	}
}

func (st *SceneStore) rebaseItemsRange(items []scene.Item, bounds []scene.CullBounds, seg *storeSeg, effBaseXF uint16, globalBaseClip int32, curSpan, spanOff uint32, sharedCurveOff uint16, hasMultiSpan bool) {
	for i := range items {
		it, bd := &items[i], &bounds[i]
		origSpan := bd.SpanID
		oldXF, fl := scene.UnpackXFFlags(it.XFFlags)
		newXF := rebaseSegXF(oldXF, seg.BaseXF, effBaseXF, seg.xfOff, seg.XFStart)
		newXFFlags := scene.PackXFFlags(newXF, fl)
		it.XFFlags = newXFFlags
		it.ClipIdx = rebaseSegClip(it.ClipIdx, seg.BaseClip, globalBaseClip, seg.clipOff, seg.ClipStart)
		bd.XFFlags = newXFFlags
		if !hasMultiSpan || int32(origSpan) < seg.SpanStart {
			bd.SpanID = curSpan
		} else {
			bd.SpanID = spanOff + (origSpan - uint32(seg.SpanStart))
		}

		kind, pid, aux := scene.UnpackItemKind(it.Kind)
		if kind == scene.KindGlyphRun {
			oldG := math.Float32bits(it.Param[0])
			newG := seg.glyphStartPool + (oldG - seg.GlyphStart)
			it.Param[0] = math.Float32frombits(newG)
			it.Geom[2] = float32(newG)
		} else if kind == scene.KindGradient {
			if pid != 0 && fl&scene.FlagParamColor == 0 && len(seg.Brushes) > 0 && uint32(pid) >= seg.BrushStart {
				pid = scene.ParamID(seg.brushStartPool + (uint32(pid) - seg.BrushStart))
			}
		} else if kind == scene.KindCustom && len(seg.CustomBindings) > 0 {
			matID, bindID := scene.UnpackCustomRef(bd.PSOBucket)
			if bindID != 0 && bindID >= seg.CustomBindStart {
				bindID = seg.customBindOff + (bindID - seg.CustomBindStart)
				bd.PSOBucket = scene.PackCustomRef(matID, bindID)
			}
		} else if kind == scene.KindCurve {
			if aux == 0 && len(seg.CurveShapes) > 0 {
				oldSID := math.Float32bits(it.Param[0])
				if oldSID >= seg.CurveShapeStart {
					it.Param[0] = math.Float32frombits(seg.curveShapeOff + (oldSID - seg.CurveShapeStart))
				}
			} else if aux == 1 && sharedCurveOff > 0 {
				oldSID := math.Float32bits(it.Param[0])
				it.Param[0] = math.Float32frombits(oldSID + uint32(sharedCurveOff))
			}
		}
		if kind != scene.KindImage && (kind != scene.KindGradient || fl&scene.FlagParamColor != 0) && pid != 0 && len(seg.Params) > 0 && uint32(pid) >= seg.ParamStart {
			pid = scene.ParamID(seg.paramStartPool + (uint32(pid) - seg.ParamStart))
		}
		it.Kind = scene.PackItemKind(kind, pid, aux)
	}
}

func (st *SceneStore) materializeFrom(prefixLen int, gen uint64, work *scene.GPUScene, snap *FrameSnapshot, hitIdx *hit.Index, access *AccessSync, explicitLocalDmg, hasAccessFocus, accumulate bool) (bindsChanged, hitsChanged, dropsChanged, accessChanged bool) {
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
		for _, id := range st.oldOrderScratch[prefixLen:] {
			if seg := st.byID[id]; seg != nil {
				seg.wasInOrderBefore = true
				if explicitLocalDmg && (!seg.inNewOrder || seg.tailMoved) {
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
		if hasAccessFocus && snap.AccessFocus != st.accessFocus {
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

		if len(seg.Transforms) > 0 {
			xfBase := len(work.Transforms)
			work.Transforms = append(work.Transforms, seg.Transforms...)
			if len(seg.TransformNodes) == len(seg.Transforms) {
				snap.TransformNodes = append(snap.TransformNodes, seg.TransformNodes...)
			} else {
				for _, xf := range seg.Transforms {
					snap.TransformNodes = append(snap.TransformNodes, TransformNodeFromGPU(xf, false))
				}
			}
			for i := xfBase; i < len(work.Transforms); i++ {
				n := &snap.TransformNodes[i]
				n.Parent = rebaseSegXF(n.Parent, seg.BaseXF, effBaseXF, seg.xfOff, seg.XFStart)
				if n.Parent != 0 && int(n.Parent) < len(work.Transforms) {
					work.Transforms[i] = ComposeTransformGPU(work.Transforms[n.Parent], *n, work.Scale, false)
				}
			}
		}
		if len(seg.Clips) > 0 {
			cBase := len(work.Clips)
			work.Clips = append(work.Clips, seg.Clips...)
			for i := cBase; i < len(work.Clips); i++ {
				work.Clips[i].ParentIdx = rebaseSegClip(work.Clips[i].ParentIdx, seg.BaseClip, seg.globalBaseClip, seg.clipOff, seg.ClipStart)
				work.Clips[i].XFIdx = uint32(rebaseSegXF(uint16(work.Clips[i].XFIdx), seg.BaseXF, effBaseXF, seg.xfOff, seg.XFStart))
			}
		}

		pSlack := len(seg.Params)
		if seg.needsHeadroom && pSlack > 0 {
			pSlack = max(pSlack*2, pSlack+2)
		}
		seg.paramCap = uint32(pSlack)
		work.Params = append(work.Params, seg.Params...)
		for i := len(seg.Params); i < pSlack; i++ {
			work.Params = append(work.Params, scene.ParamEntry{})
		}

		sSlack := len(seg.GradStops)
		if seg.needsHeadroom && sSlack > 0 {
			sSlack = max(sSlack*2, sSlack+4)
		}
		seg.stopCap = uint32(sSlack)
		work.GradStops = append(work.GradStops, seg.GradStops...)
		for i := len(seg.GradStops); i < sSlack; i++ {
			work.GradStops = append(work.GradStops, scene.GradientStopGPU{})
		}

		seg.customBindOff = 0
		if len(seg.CustomBindings) > 0 {
			if len(work.CustomBindings) == 0 {
				work.CustomBindings = append(work.CustomBindings, scene.CustomTexBinding{})
			}
			seg.customBindOff = uint16(len(work.CustomBindings))
			work.CustomBindings = append(work.CustomBindings, seg.CustomBindings...)
		}

		bSlack := len(seg.Brushes)
		if seg.needsHeadroom && bSlack > 0 {
			bSlack = max(bSlack*2, bSlack+2)
		}
		seg.brushCap = uint32(bSlack)
		if len(seg.Brushes) > 0 && len(work.Brushes) == 0 {
			work.Brushes = append(work.Brushes, scene.BrushGPU{})
		}
		seg.brushStartPool = uint32(len(work.Brushes))
		if len(seg.Brushes) > 0 {
			bBase := len(work.Brushes)
			work.Brushes = append(work.Brushes, seg.Brushes...)
			for i := bBase; i < len(work.Brushes); i++ {
				if work.Brushes[i].Flags&scene.BrushFlagMultiStop != 0 && len(seg.GradStops) > 0 {
					oldStop := uint32((work.Brushes[i].Flags >> 8) & 0xFFFF)
					work.Brushes[i].Flags = scene.PackMultiStopBrushFlags(work.Brushes[i].Flags, uint16(seg.stopStartPool+(oldStop-seg.StopStart)), uint8(work.Brushes[i].Flags>>24))
				}
			}
		}
		for i := len(seg.Brushes); i < bSlack; i++ {
			work.Brushes = append(work.Brushes, scene.BrushGPU{})
		}

		gSlack := len(seg.Glyphs)
		if seg.needsHeadroom && gSlack > 0 {
			gSlack = max(gSlack*2, gSlack+32)
		}
		seg.glyphCap = uint32(gSlack)
		if len(seg.GlyphMetrics) > 0 {
			if cap(st.metricRemap) < len(seg.GlyphMetrics) {
				st.metricRemap = make([]uint16, len(seg.GlyphMetrics))
			} else {
				st.metricRemap = st.metricRemap[:len(seg.GlyphMetrics)]
			}
			for i, m := range seg.GlyphMetrics {
				st.metricRemap[i] = st.internMetric(work, m)
			}
		}
		if len(seg.Glyphs) > 0 {
			gBase := len(work.Glyphs)
			work.Glyphs = append(work.Glyphs, seg.Glyphs...)
			for i := gBase; i < len(work.Glyphs); i++ {
				if int(work.Glyphs[i].MetricIdx) < len(st.metricRemap) {
					work.Glyphs[i].MetricIdx = st.metricRemap[work.Glyphs[i].MetricIdx]
				}
			}
		}
		for i := len(seg.Glyphs); i < gSlack; i++ {
			work.Glyphs = append(work.Glyphs, scene.GlyphInst{})
		}

		iSlack := len(seg.Items)
		if seg.needsHeadroom && iSlack > 0 {
			iSlack = max(iSlack*2, iSlack+2)
		}
		seg.activeSpan = curSpan
		seg.curveShapeOff = 0
		if len(seg.CurveShapes) > 0 {
			st.curveVersion++
			if len(work.CurveShapes) == 0 {
				work.CurveShapes = append(work.CurveShapes, scene.CurveShapeGPU{})
			}
			shOff := uint32(len(work.CurveShapes))
			segOff := uint32(len(work.CurveSegs))
			bandOff := uint32(len(work.CurveBands))
			idxOff := uint32(len(work.CurveIndices))
			seg.curveShapeOff = shOff
			work.CurveSegs = append(work.CurveSegs, seg.CurveSegs...)
			for _, ci := range seg.CurveIndices {
				work.CurveIndices = append(work.CurveIndices, segOff+(ci-seg.CurveSegStart))
			}
			for _, cb := range seg.CurveBands {
				work.CurveBands = append(work.CurveBands, scene.CurveBandGPU{
					Start: idxOff + (cb.Start - seg.CurveIndexStart),
					Count: cb.Count,
				})
			}
			for _, sh := range seg.CurveShapes {
				sh.SegStart = segOff + (sh.SegStart - seg.CurveSegStart)
				sh.HBandStart = bandOff + (sh.HBandStart - seg.CurveBandStart)
				sh.VBandStart = bandOff + (sh.VBandStart - seg.CurveBandStart)
				work.CurveShapes = append(work.CurveShapes, sh)
			}
		}

		hasMultiSpan := len(seg.Spans) > 0 || len(seg.LayerOps) > 0
		spanOff := uint32(len(work.Spans))
		seg.itemCap = uint32(iSlack)
		if len(seg.Items) > 0 {
			iBase := len(work.Items)
			work.Items = append(work.Items, seg.Items...)
			work.Bounds = append(work.Bounds, seg.Bounds...)
			st.rebaseItemsRange(work.Items[iBase:iBase+len(seg.Items)], work.Bounds[iBase:iBase+len(seg.Items)], seg, effBaseXF, seg.globalBaseClip, curSpan, spanOff, 0, hasMultiSpan)
		}
		for i := len(seg.Items); i < iSlack; i++ {
			work.Items = append(work.Items, scene.Item{})
			work.Bounds = append(work.Bounds, scene.CullBounds{})
		}
		if seg.HasImages {
			work.SceneFlags |= scene.SceneFlagHasImages
		}
		if seg.HasCustom {
			work.SceneFlags |= scene.SceneFlagHasCustom
		}

		if hasMultiSpan {
			opOff := int32(len(work.LayerOps))
			work.Spans = append(work.Spans, seg.Spans...)
			for i := int(spanOff); i < len(work.Spans); i++ {
				sp := &work.Spans[i]
				sp.FirstItem = seg.itemStart + (sp.FirstItem - seg.ItemStart)
				if sp.LayerOpIdx >= 0 {
					sp.LayerOpIdx = opOff + (sp.LayerOpIdx - seg.LayerOpStart)
				}
			}
			if int(spanOff) < len(work.Spans) && int(curSpan) < int(spanOff) && work.Spans[spanOff].FirstItem >= work.Spans[curSpan].FirstItem {
				work.Spans[curSpan].ItemCount = work.Spans[spanOff].FirstItem - work.Spans[curSpan].FirstItem
			}
			work.LayerOps = append(work.LayerOps, seg.LayerOps...)
			for i := int(opOff); i < len(work.LayerOps); i++ {
				op := &work.LayerOps[i]
				op.SpanIdx = spanOff + (op.SpanIdx - uint32(seg.SpanStart))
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

		if seg.DevOn && len(seg.DevItemToNode) == len(seg.Items) {
			for len(snap.DevItemToNode) < int(seg.itemStart) {
				snap.DevItemToNode = append(snap.DevItemToNode, 0)
			}
			snap.DevItemToNode = append(snap.DevItemToNode, seg.DevItemToNode...)
			for i := len(seg.Items); i < iSlack; i++ {
				snap.DevItemToNode = append(snap.DevItemToNode, 0)
			}
		}

		if len(seg.Anchors) > 0 {
			aBase := len(work.Anchors)
			work.Anchors = append(work.Anchors, seg.Anchors...)
			for i := aBase; i < len(work.Anchors); i++ {
				work.Anchors[i].XFIdx = rebaseSegXF(work.Anchors[i].XFIdx, seg.BaseXF, effBaseXF, seg.xfOff, seg.XFStart)
				work.Anchors[i].ClipIdx = rebaseSegClip(work.Anchors[i].ClipIdx, seg.BaseClip, seg.globalBaseClip, seg.clipOff, seg.ClipStart)
			}
		}

		seg.hitCount = uint32(len(seg.Hits))
		if len(seg.Hits) > 0 {
			hBase := len(snap.Hits)
			snap.Hits = append(snap.Hits, seg.Hits...)
			for i := hBase; i < len(snap.Hits); i++ {
				snap.Hits[i].XFIdx = rebaseSegXF(snap.Hits[i].XFIdx, seg.BaseXF, effBaseXF, seg.xfOff, seg.XFStart)
				snap.Hits[i].ClipIdx = rebaseSegClip(snap.Hits[i].ClipIdx, seg.BaseClip, seg.globalBaseClip, seg.clipOff, seg.ClipStart)
			}
		}

		seg.dropCount = uint32(len(seg.DropTargets))
		if len(seg.DropTargets) > 0 {
			snap.DropTargets = append(snap.DropTargets, seg.DropTargets...)
		}

		seg.bindCount = uint32(len(seg.ChannelBinds))
		if len(seg.ChannelBinds) > 0 {
			bBase := len(snap.ChannelBinds)
			snap.ChannelBinds = append(snap.ChannelBinds, seg.ChannelBinds...)
			for i := bBase; i < len(snap.ChannelBinds); i++ {
				rebaseSegBind(&snap.ChannelBinds[i], seg)
			}
		}

		seg.accessStart = uint32(len(snap.AccessNodes))
		seg.accessCount = uint32(len(seg.AccessNodes))
		snap.AccessNodes = append(snap.AccessNodes, seg.AccessNodes...)
		if len(seg.AccessGeos) == len(seg.AccessNodes) && len(seg.AccessNodes) > 0 {
			gBase := len(snap.AccessGeos)
			snap.AccessGeos = append(snap.AccessGeos, seg.AccessGeos...)
			for i := gBase; i < len(snap.AccessGeos); i++ {
				snap.AccessGeos[i].XFIdx = rebaseSegXF(snap.AccessGeos[i].XFIdx, seg.BaseXF, effBaseXF, seg.xfOff, seg.XFStart)
			}
		} else if len(seg.AccessNodes) > 0 {
			for _, an := range seg.AccessNodes {
				snap.AccessGeos = append(snap.AccessGeos, AccessGeo{NodeID: an.ID, XFIdx: effBaseXF, Local: an.Bounds})
			}
		}
		if len(seg.LayerGeos) > 0 {
			lgBase := len(snap.LayerGeos)
			snap.LayerGeos = append(snap.LayerGeos, seg.LayerGeos...)
			for i := lgBase; i < len(snap.LayerGeos); i++ {
				snap.LayerGeos[i].OpIdx = seg.layerOpOff + uint32(int32(snap.LayerGeos[i].OpIdx)-seg.LayerOpStart)
				snap.LayerGeos[i].XFIdx = rebaseSegXF(snap.LayerGeos[i].XFIdx, seg.BaseXF, effBaseXF, seg.xfOff, seg.XFStart)
			}
		}
		seg.vpStart = uint32(len(snap.Viewports))
		seg.vpCount = uint32(len(seg.Viewports))
		snap.Viewports = append(snap.Viewports, seg.Viewports...)
		work.CompositorLayers = append(work.CompositorLayers, seg.CompositorLayers...)
		work.OverlayLayers = append(work.OverlayLayers, seg.OverlayLayers...)
		snap.DriverOverlays = append(snap.DriverOverlays, seg.DriverOverlays...)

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
		if explicitLocalDmg && (!seg.wasInOrderBefore || seg.tailMoved || seg.sharedMoved) {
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
