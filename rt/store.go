package rt

import (
	"slices"

	"github.com/ekesti/etch/gfx/geom"
	"github.com/ekesti/etch/gfx/gpu"
	"github.com/ekesti/etch/gfx/scene"
	"github.com/ekesti/etch/rt/hit"
	"github.com/ekesti/etch/sys/input"
)

// SegmentID identifies a persistent segment owned by L1's SceneStore.
type SegmentID uint64

// OrderEntry references an ordered segment in a CommitBatch with inherited
// parent transform and clip slots.
type OrderEntry struct {
	ID       SegmentID
	BaseXF   uint16
	BaseClip int32
}

// segPayload holds the canonical segment-local scene primitives and metadata shared
// identically between SegmentDelta (encode staging) and storeSeg (L1 persistent store).
type segPayload struct {
	OriginX, OriginY float32
	BaseXF           uint16
	BaseClip         int32
	ParamStart       uint32
	GlyphStart       uint32
	BrushStart       uint32
	StopStart        uint32
	ItemStart        uint32
	CustomBindStart  uint16
	SpanStart        int32
	LayerOpStart     int32
	HasImages        bool
	HasCustom        bool
	DevOn            bool
	HasLayerOp       bool

	Items          []scene.Item
	Bounds         []scene.CullBounds
	Params         []scene.ParamEntry
	Glyphs         []scene.GlyphInst
	GlyphMetrics   []scene.GlyphMetric
	Brushes        []scene.BrushGPU
	GradStops      []scene.GradientStopGPU
	CustomBindings []scene.CustomTexBinding
	Spans          []scene.SpanDesc
	LayerOps       []scene.LayerOp
	Hits           []hit.Region
	DropTargets    []DropTargetDesc
	ChannelBinds   []ChannelBind
	AccessNodes    []input.AccessNode
	AccessGeos     []AccessGeo
	LayerGeos      []LayerGeo
	Anchors        []scene.AnchorDesc
	Viewports      []ViewportWindow
	DevItemToNode  []uint64
}

func (p *segPayload) reset() {
	*p = segPayload{
		BaseClip:       scene.ClipNone,
		Items:          p.Items[:0],
		Bounds:         p.Bounds[:0],
		Params:         p.Params[:0],
		Glyphs:         p.Glyphs[:0],
		GlyphMetrics:   p.GlyphMetrics[:0],
		Brushes:        p.Brushes[:0],
		GradStops:      p.GradStops[:0],
		CustomBindings: p.CustomBindings[:0],
		Spans:          p.Spans[:0],
		LayerOps:       p.LayerOps[:0],
		Hits:           p.Hits[:0],
		DropTargets:    p.DropTargets[:0],
		ChannelBinds:   p.ChannelBinds[:0],
		AccessNodes:    p.AccessNodes[:0],
		AccessGeos:     p.AccessGeos[:0],
		LayerGeos:      p.LayerGeos[:0],
		Anchors:        p.Anchors[:0],
		Viewports:      p.Viewports[:0],
		DevItemToNode:  p.DevItemToNode[:0],
	}
}

// SegmentDelta carries incremental scene primitives, binds, hits, and accessibility
// records for one SegmentID committed synchronously into SceneStore.
type SegmentDelta struct {
	ID         SegmentID
	Dynamic    bool
	Standalone bool
	segPayload
	LocalDamage []geom.RectF
}

func (d *SegmentDelta) Reset() {
	d.ID = 0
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
	HasSharedXFs      bool
	HasCurveTable     bool
	HasOSLayers       bool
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

	// Frame-level OS promotion layers when HasOSLayers is true.
	CompositorLayers []scene.CompositorLayer
	OverlayLayers    []scene.OverlayLayer
	DriverOverlays   []scene.DriverOverlayLayer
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
	b.HasSharedXFs = false
	b.HasCurveTable = false
	b.HasOSLayers = false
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
	b.CompositorLayers = b.CompositorLayers[:0]
	b.OverlayLayers = b.OverlayLayers[:0]
	b.DriverOverlays = b.DriverOverlays[:0]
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

	customBindOff   uint16
	activeSpan      uint32
	inOrder         bool
	touchedInBatch  bool
	canPrefixPatch  bool
	endCursorsValid bool
	endSceneFlags   uint8
	endCurSpan      uint32
	paramEnd        uint32
	glyphEnd        uint32
	brushEnd        uint32
	stopEnd         uint32
	customBindEnd   uint32
	itemEnd         uint32
	spanEnd         uint32
	layerOpEnd      uint32
	anchorEnd       uint32
	hitEnd          uint32
	dropEnd         uint32
	bindEnd         uint32
	accessEnd       uint32
	layerGeoEnd     uint32
	vpEnd           uint32
	devNodeEnd      uint32

	// Live pool coordinates in materialized SceneMeta / GPUScene.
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

// takeFromDelta transfers d's encoded payload into s in O(1) by swapping slice headers,
// returning s's previous backing slices into d so CommitBatch.Reset reuses their capacities.
func (s *storeSeg) takeFromDelta(d *SegmentDelta) {
	s.segPayload, d.segPayload = d.segPayload, s.segPayload
	if d.Dynamic {
		s.needsHeadroom = true
	}
}

// SceneStore is the L1-owned persistent retained segment store.
// It applies L2 CommitBatch deltas in-place into GPUScene pools when capacities fit,
// emitting minimal Dirty*Ranges for L0 partial UMA sync, and deterministically
// re-materializes ordered pools when segments reorder, insert, delete, or overflow.
type SceneStore struct {
	version          uint64
	curveVersion     uint64
	metricVersion    uint64
	brushVersion     uint64
	byID             map[SegmentID]*storeSeg
	order            []SegmentID
	oldOrderScratch  []SegmentID
	freeSegs         []*storeSeg
	metricMap        map[scene.GlyphMetric]uint16
	metricRemap      []uint16
	sharedXFs        []scene.TransformGPU
	sharedXFNodes    []TransformNode
	sharedClips      []scene.ClipNode
	curveShapes      []scene.CurveShapeGPU
	curveBands       []scene.CurveBandGPU
	curveIndices     []uint32
	curveSegs        []scene.CurveSegGPU
	curveTableEpoch  uint64
	hasCurveTable    bool
	compositorLayers []scene.CompositorLayer
	overlayLayers    []scene.OverlayLayer
	driverOverlays   []scene.DriverOverlayLayer
	layoutW          float32
	layoutH          float32
	scale            float32
	clearColor       [4]float32
	opaque           bool
	accessFocus      uint64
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

// Apply merges batch into SceneStore, patching work and meta in-place when possible
// or re-materializing ordered pools when layout order, resources, or segment capacities change.
func (st *SceneStore) Apply(batch *CommitBatch, work *scene.GPUScene, meta *SceneMeta, hitIdx *hit.Index, access *AccessSync, dirty *DirtyGrid) CommitResult {
	return st.ApplyBatch(batch, work, meta, hitIdx, access, dirty, false)
}

// ApplyBatch merges batch into SceneStore; when accumulate is true, previously recorded
// Dirty*Ranges, FullPoolDirty, and pendingLocalDmg from earlier batches in the same frame are preserved.
func (st *SceneStore) ApplyBatch(batch *CommitBatch, work *scene.GPUScene, meta *SceneMeta, hitIdx *hit.Index, access *AccessSync, dirty *DirtyGrid, accumulate bool) CommitResult {
	var res CommitResult
	if batch == nil || work == nil || meta == nil {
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
				if oe.ID != st.order[i] || seg == nil || oe.BaseXF != seg.globalBaseXF || oe.BaseClip != seg.globalBaseClip {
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
	if !sharedSame && work.StoreVersion != 0 && !batch.FullDamage && batch.HasExplicitDamage && batch.HasSharedXFs {
		st.recordSharedXFDamage(work, meta, batch)
	}
	if batch.HasSharedXFs {
		if !sharedSame {
			st.sharedXFs, batch.Transforms = batch.Transforms, st.sharedXFs[:0]
			st.sharedXFNodes, batch.TransformNodes = batch.TransformNodes, st.sharedXFNodes[:0]
			st.sharedClips, batch.Clips = batch.Clips, st.sharedClips[:0]
		}
	} else if batch.FullReplace {
		st.sharedXFs = st.sharedXFs[:0]
		st.sharedXFNodes = st.sharedXFNodes[:0]
		st.sharedClips = st.sharedClips[:0]
	}
	if batch.HasOSLayers {
		st.compositorLayers, batch.CompositorLayers = batch.CompositorLayers, st.compositorLayers[:0]
		st.overlayLayers, batch.OverlayLayers = batch.OverlayLayers, st.overlayLayers[:0]
		st.driverOverlays, batch.DriverOverlays = batch.DriverOverlays, st.driverOverlays[:0]
	} else if batch.FullReplace {
		st.compositorLayers = st.compositorLayers[:0]
		st.overlayLayers = st.overlayLayers[:0]
		st.driverOverlays = st.driverOverlays[:0]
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
	}

	if batch.FullReplace {
		st.resetAll()
		for i := range batch.Deltas {
			d := &batch.Deltas[i]
			if d.ID == 0 {
				continue
			}
			seg := st.allocSeg(d.ID)
			seg.takeFromDelta(d)
			st.byID[d.ID] = seg
		}
		if len(batch.Order) > 0 {
			for _, oe := range batch.Order {
				if seg := st.byID[oe.ID]; seg != nil {
					seg.globalBaseXF, seg.globalBaseClip = oe.BaseXF, oe.BaseClip
					st.order = append(st.order, oe.ID)
				}
			}
		} else {
			for i := range batch.Deltas {
				d := &batch.Deltas[i]
				if d.ID != 0 {
					if seg := st.byID[d.ID]; seg != nil {
						seg.globalBaseXF, seg.globalBaseClip = seg.BaseXF, seg.BaseClip
					}
					st.order = append(st.order, d.ID)
				}
			}
		}
		st.materializeFrom(0, batch.Gen, work, meta, hitIdx, access, false, batch.HasAccessFocus, false)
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
		seg.takeFromDelta(d)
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
					if seg == nil || !seg.inOrder || !seg.endCursorsValid ||
						oe.BaseXF != seg.globalBaseXF || oe.BaseClip != seg.globalBaseClip ||
						(seg.touchedInBatch && !seg.canPrefixPatch) {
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
					seg.tailMoved = oe.BaseXF != seg.globalBaseXF || oe.BaseClip != seg.globalBaseClip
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
		bindsDiff, hitsDiff, dropsDiff, accessDiff := st.materializeFrom(prefixLen, batch.Gen, work, meta, hitIdx, access, explicitLocalDmg, batch.HasAccessFocus, accumulate)
		st.applyBatchDirty(dirty, batch, true)
		st.recordDeltaLocalDamage(batch)
		st.clearBatchSegFlags(batch, true)
		res.AnyChange = true
		res.FullMaterialize = prefixLen == 0
		res.StructuralBindsDiff = prefixLen == 0 || bindsDiff || len(st.order) != len(st.oldOrderScratch) || len(st.order) > prefixLen
		res.HitsChanged = hitsDiff || (prefixLen == 0 && len(meta.Hits) > 0) || hitsChanged || len(st.order) != len(st.oldOrderScratch)
		res.DropTargetsChanged = dropsDiff || prefixLen == 0 || dropsChanged || len(st.order) != len(st.oldOrderScratch)
		res.AccessChanged = accessDiff || (prefixLen == 0 && len(meta.AccessNodes) > 0) || accessChanged || len(st.order) != len(st.oldOrderScratch)
		return res
	}
	st.clearBatchSegFlags(batch, false)

	// In-place patch fast path: mutate only dirty segment slot ranges.
	if !accumulate {
		work.DirtyItemRanges = work.DirtyItemRanges[:0]
		work.DirtyGlyphRanges = work.DirtyGlyphRanges[:0]
		work.FullPoolDirty = false
		work.Patches = work.Patches[:0]
	}
	meta.SnapGen = batch.Gen
	work.SnapGen = batch.Gen
	work.LayoutWidth = st.layoutW
	work.LayoutHeight = st.layoutH
	work.Scale = max(st.scale, 1)
	hitsChanged = false
	dropsChanged = false
	bindsChanged = false
	if batch.HasOSLayers {
		work.CompositorLayers = append(work.CompositorLayers[:0], st.compositorLayers...)
		work.OverlayLayers = append(work.OverlayLayers[:0], st.overlayLayers...)
		meta.DriverOverlays = append(meta.DriverOverlays[:0], st.driverOverlays...)
	}
	if batch.HasAccessFocus && meta.AccessFocus != st.accessFocus {
		meta.AccessFocus = st.accessFocus
		accessChanged = true
	}

	for i := range batch.Deltas {
		d := &batch.Deltas[i]
		if d.ID == 0 {
			continue
		}
		seg := st.byID[d.ID]
		if seg == nil || !seg.inOrder {
			continue
		}
		bindsDiff, hitsDiff, dropsDiff, accessDiff := st.patchSegmentInPlace(seg, work, meta)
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
		hitIdx.Load(meta.Hits)
	}
	if accessChanged && access != nil {
		st.rebuildAccess(meta, access)
	}
	res.AnyChange = len(batch.Deltas) > 0 || batch.FullDamage || batch.HasOSLayers
	st.recordDeltaLocalDamage(batch)
	res.StructuralBindsDiff = bindsChanged
	res.HitsChanged = hitsChanged
	res.DropTargetsChanged = dropsChanged
	res.AccessChanged = accessChanged
	return res
}

func (st *SceneStore) clearBatchSegFlags(batch *CommitBatch, clearOrderFlags bool) {
	for i := range batch.Deltas {
		if seg := st.byID[batch.Deltas[i].ID]; seg != nil {
			seg.touchedInBatch = false
			seg.canPrefixPatch = false
		}
	}
	if !clearOrderFlags {
		return
	}
	for _, list := range [2][]SegmentID{st.oldOrderScratch, st.order} {
		for _, id := range list {
			if seg := st.byID[id]; seg != nil {
				seg.inNewOrder = false
				seg.tailMoved = false
				seg.sharedMoved = false
				seg.wasInOrderBefore = false
			}
		}
	}
}

func (st *SceneStore) rebuildAccess(meta *SceneMeta, access *AccessSync) {
	access.Sync(meta.AccessNodes, meta.AccessGeos, meta.AccessFocus)
}
